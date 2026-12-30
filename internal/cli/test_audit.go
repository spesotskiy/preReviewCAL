package cli

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"

	"ripside/internal/config"
	"ripside/internal/gitlab"
	"ripside/internal/jira"
	"ripside/internal/testaudit"
)

type jiraStatusAdapter struct {
	baseURL  string
	token    string
	insecure bool
}

func (a *jiraStatusAdapter) GetIssueStatuses(ctx context.Context, keys []string) (map[string]testaudit.IssueInfo, error) {
	if strings.TrimSpace(a.baseURL) == "" {
		return nil, fmt.Errorf("jira base URL is required (set jira.baseUrl in .ripside.json, $JIRA_URL, or --jira-url)")
	}
	if strings.TrimSpace(a.token) == "" {
		return nil, fmt.Errorf("jira API token is required (set $JIRA_TOKEN or --jira-token)")
	}
	client, err := jira.NewClient(jira.ClientOptions{
		BaseURL:            a.baseURL,
		Token:              a.token,
		InsecureSkipVerify: a.insecure,
	})
	if err != nil {
		return nil, err
	}
	statuses, err := client.GetIssueStatuses(ctx, keys)
	if err != nil {
		return nil, err
	}
	out := make(map[string]testaudit.IssueInfo, len(statuses))
	for k, st := range statuses {
		out[k] = testaudit.IssueInfo{
			Key:            st.Key,
			Summary:        st.Summary,
			Status:         st.Status,
			StatusCategory: st.StatusCategory,
			Resolution:     st.Resolution,
			Found:          st.Found,
		}
	}
	return out, nil
}

func runTestAudit(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("test-audit", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		printTestAuditUsage(stderr)
	}

	configPath := fs.String("config", "", "path to .ripside.json configuration file")
	repoDir := fs.String("repo", "", "git repository directory (default: current directory)")
	langFlag := fs.String("language", "", "output language: rus (default) or enu")

	masterRef := fs.String("master", "origin/master", "master reference to compare against")
	testRef := fs.String("test", "origin/TEST", "test branch reference to audit")
	issueFilter := fs.String("issue", "", "filter report to files touched by a specific Jira issue key (e.g. NAV-12345)")
	formatFlag := fs.String("format", "text", "output format: text (default), markdown (md), or json")
	outputPath := fs.String("output", "", "write report to file instead of stdout")

	createBranch := fs.String("create-branch", "", "create a local cleanup branch from --test with safe changes (without touching the working tree)")
	forceBranch := fs.Bool("force-branch", false, "allow updating an existing local cleanup branch (uses --force-with-lease on --push)")
	commitMessage := fs.String("commit-message", "", "explicit commit message for the cleanup branch")
	noCheckDeps := fs.Bool("no-check-deps", false, "skip C/AL reverse-dependency verification (CAL080-CAL085) before creating the cleanup branch")

	pushBranch := fs.Bool("push", false, "push the created cleanup branch to origin")
	createMR := fs.Bool("create-mr", false, "create (or update with --update) a GitLab Merge Request from the cleanup branch into --target")
	targetBranch := fs.String("target", "", "target branch for GitLab MR (default: --test without remote prefix)")
	mrTitle := fs.String("mr-title", "", "explicit GitLab MR title (default: first line of cleanup commit message)")
	draftMR := fs.Bool("draft", false, "mark the created GitLab MR as Draft")
	updateMR := fs.Bool("update", false, "update an existing open GitLab MR for the same source/target branches")
	removeSource := fs.Bool("remove-source-branch", false, "request GitLab to delete the cleanup branch when merged")

	gitlabURL := fs.String("gitlab-url", "", "GitLab server URL (overrides gitlab.baseUrl and git remote origin)")
	projectID := fs.String("project-id", "", "GitLab project ID or URL path (overrides gitlab.projectId and git remote origin)")
	gitlabToken := fs.String("token", "", "GitLab Personal/Project Access Token with 'api' scope (default: $GITLAB_TOKEN)")

	jiraURLFlag := fs.String("jira-url", "", "Jira Server/DC base URL (overrides $JIRA_URL and jira.baseUrl)")
	jiraTokenFlag := fs.String("jira-token", "", "Jira Bearer token (default: $JIRA_TOKEN)")
	insecureFlag := fs.Bool("insecure", false, "skip TLS verification for Jira and GitLab requests")
	issuePatternFlag := fs.String("issue-pattern", "", "custom regex for extracting Jira issue keys from commits (overrides jira.issueKeyPattern)")
	inactiveStatusesFlag := fs.String("inactive-statuses", "", "comma-separated Jira status names treated as inactive (overrides jira.inactiveStatuses)")

	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}

	outFormat := strings.ToLower(strings.TrimSpace(*formatFlag))
	switch outFormat {
	case "text", "markdown", "md", "json":
	default:
		fmt.Fprintf(stderr, "error: --format must be \"text\", \"markdown\" (\"md\"), or \"json\", got %q\n", *formatFlag)
		return 2
	}

	branchName := strings.TrimSpace(*createBranch)
	if branchName == "" && (*forceBranch || *pushBranch || *createMR || *draftMR || *updateMR || *removeSource || strings.TrimSpace(*commitMessage) != "" || strings.TrimSpace(*mrTitle) != "" || strings.TrimSpace(*targetBranch) != "") {
		fmt.Fprintln(stderr, "error: branch/MR flags (--force-branch, --commit-message, --push, --create-mr, --draft, --update, --target, --mr-title, --remove-source-branch) require --create-branch <name>")
		return 2
	}

	searchDir := "."
	if strings.TrimSpace(*repoDir) != "" {
		searchDir = *repoDir
	}
	cfg, cfgDir, cfgPath, err := loadConfigFile(*configPath, searchDir)
	if err != nil {
		fmt.Fprintf(stderr, "error loading config: %v\n", err)
		return 2
	}
	localRoot := searchDir
	if cfgPath != "" {
		localRoot = cfgDir
	}
	merged, localErr := cfg.WithLocal(localRoot)
	if localErr != nil {
		fmt.Fprintf(stderr, "error loading local config: %v\n", localErr)
		return 2
	}
	cfg = merged

	if *langFlag != "" {
		norm, ok := config.NormalizeLanguage(*langFlag)
		if !ok {
			fmt.Fprintf(stderr, "error: --language must be %q or %q, got %q\n", config.LanguageRUS, config.LanguageENU, *langFlag)
			return 2
		}
		cfg.Language = norm
	}

	patternStr := strings.TrimSpace(*issuePatternFlag)
	if patternStr == "" {
		patternStr = cfg.Jira.IssueKeyPattern
	}
	var customRE *regexp.Regexp
	if patternStr != "" {
		compiled, err := regexp.Compile(patternStr)
		if err != nil {
			fmt.Fprintf(stderr, "error: invalid --issue-pattern %q: %v\n", patternStr, err)
			return 2
		}
		customRE = compiled
	}

	inactiveStatuses := cfg.Jira.InactiveStatuses
	if strings.TrimSpace(*inactiveStatusesFlag) != "" {
		inactiveStatuses = splitCSVFlag(*inactiveStatusesFlag)
	}

	jiraURL := firstNonEmpty(*jiraURLFlag, os.Getenv("JIRA_URL"), cfg.Jira.BaseURL)
	jiraToken := firstNonEmpty(*jiraTokenFlag, os.Getenv("JIRA_TOKEN"))
	jiraInsecure := *insecureFlag || cfg.Jira.Insecure

	ctx := context.Background()
	report, err := testaudit.Audit(ctx, testaudit.Options{
		RepoDir:          searchDir,
		MasterRef:        *masterRef,
		TestRef:          *testRef,
		Paths:            fs.Args(),
		IssueFilter:      *issueFilter,
		InactiveStatuses: inactiveStatuses,
		Fetcher: &jiraStatusAdapter{
			baseURL:  jiraURL,
			token:    jiraToken,
			insecure: jiraInsecure,
		},
		ExtractKeys: func(text string) []string {
			return jira.ExtractIssueKeys(text, customRE)
		},
	})
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}

	if branchName != "" {
		var blocked []testaudit.BlockedFile
		var excludePaths []string
		checkedDeps := 0

		if !*noCheckDeps {
			resetPaths, deletePaths := testaudit.SelectSafeCandidates(report)
			depRes, depErr := testaudit.CheckCandidateDependencies(ctx, testaudit.DepCheckOptions{
				RepoDir:      searchDir,
				MasterCommit: report.MasterCommit,
				TestCommit:   report.TestCommit,
				ResetPaths:   resetPaths,
				DeletePaths:  deletePaths,
				Config:       cfg,
			})
			if depErr != nil {
				fmt.Fprintf(stderr, "error checking C/AL dependencies: %v\n", depErr)
				return 1
			}
			blocked = depRes.Blocked
			checkedDeps = depRes.CheckedDependents
			for _, b := range blocked {
				excludePaths = append(excludePaths, b.Path)
			}
		}

		branchRes, branchErr := testaudit.CreateCleanupBranch(ctx, report, testaudit.BranchOptions{
			RepoDir:       searchDir,
			BranchName:    branchName,
			Force:         *forceBranch,
			CommitMessage: *commitMessage,
			ExcludePaths:  excludePaths,
		})
		if branchErr != nil {
			fmt.Fprintf(stderr, "error creating cleanup branch: %v\n", branchErr)
			return 1
		}
		branchRes.BlockedFiles = blocked
		branchRes.CheckedDependents = checkedDeps
		report.Branch = branchRes

		if branchRes.CommitHash != "" {
			if *pushBranch {
				if pushErr := testaudit.PushBranch(ctx, searchDir, "origin", branchRes.BranchName, *forceBranch); pushErr != nil {
					fmt.Fprintf(stderr, "error pushing cleanup branch: %v\n", pushErr)
					return 1
				}
				branchRes.Pushed = true
			}

			if *createMR {
				target := strings.TrimSpace(*targetBranch)
				if target == "" {
					target = stripGitRefRemote(report.TestRef)
				}
				title := strings.TrimSpace(*mrTitle)
				if title == "" {
					msg := strings.TrimSpace(*commitMessage)
					if msg == "" {
						msg = testaudit.DefaultBranchCommitMessage(report, branchRes.ResetFiles, branchRes.DeletedFiles)
					}
					title, _, _ = strings.Cut(msg, "\n")
					title = strings.TrimSpace(title)
				}

				var mdBuf bytes.Buffer
				if err := testaudit.Render(&mdBuf, report, "markdown", cfg.LanguageValue()); err != nil {
					fmt.Fprintf(stderr, "error rendering MR markdown description: %v\n", err)
					return 2
				}

				glURL, glProject := gitlab.ResolveGitLabTarget(ctx, searchDir, cfg, *gitlabURL, *projectID)
				mrRes, mrErr := gitlab.PublishMR(ctx, gitlab.PrepareMRParams{
					RepoDir:        searchDir,
					Config:         cfg,
					GitLabURL:      glURL,
					ProjectID:      glProject,
					GitLabToken:    *gitlabToken,
					GitLabInsecure: *insecureFlag,
				}, &gitlab.PreparedMR{
					SourceBranch: branchRes.BranchName,
					TargetBranch: target,
					Title:        title,
					Description:  mdBuf.String(),
					GitLabURL:    glURL,
					ProjectID:    glProject,
				}, gitlab.PublishMROptions{
					UpdateExisting:     *updateMR,
					Push:               false,
					RemoveSourceBranch: *removeSource,
					Draft:              *draftMR,
				})
				if mrErr != nil {
					fmt.Fprintf(stderr, "error publishing GitLab MR: %v\n", mrErr)
					return 1
				}
				branchRes.MergeRequest = &testaudit.MergeRequestResult{
					IID:          mrRes.MR.IID,
					Title:        mrRes.MR.Title,
					WebURL:       mrRes.MR.WebURL,
					TargetBranch: target,
					Updated:      mrRes.Updated,
				}
			}
		}
	}

	var buf bytes.Buffer
	if err := testaudit.Render(&buf, report, outFormat, cfg.LanguageValue()); err != nil {
		fmt.Fprintf(stderr, "error rendering report: %v\n", err)
		return 2
	}

	if strings.TrimSpace(*outputPath) != "" {
		if err := os.WriteFile(*outputPath, buf.Bytes(), 0o644); err != nil {
			fmt.Fprintf(stderr, "error writing report to %s: %v\n", *outputPath, err)
			return 2
		}
		return 0
	}

	_, _ = stdout.Write(buf.Bytes())
	return 0
}

func stripGitRefRemote(ref string) string {
	r := strings.TrimSpace(ref)
	r = strings.TrimPrefix(r, "refs/heads/")
	if tail, ok := strings.CutPrefix(r, "refs/remotes/"); ok {
		if _, branch, ok := strings.Cut(tail, "/"); ok && branch != "" {
			return branch
		}
	}
	if tail, ok := strings.CutPrefix(r, "origin/"); ok && tail != "" {
		return tail
	}
	return r
}

func splitCSVFlag(raw string) []string {
	var out []string
	for _, part := range strings.Split(raw, ",") {
		if s := strings.TrimSpace(part); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func printTestAuditUsage(w io.Writer) {
	fmt.Fprintln(w, "Usage: rs test-audit [flags] [path ...]")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "Audit differences between master and TEST branches using per-file blob-match")
	fmt.Fprintln(w, "boundaries and Jira issue statuses, classifying files into 5 buckets:")
	fmt.Fprintln(w, "  behind_master, safe_to_reset, in_progress, mixed, unknown.")
	fmt.Fprintln(w, "Optionally create a clean Git branch with safe changes, verify C/AL reverse")
	fmt.Fprintln(w, "dependencies, push it, and create/update a GitLab Merge Request.")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "Audit Flags:")
	fmt.Fprintln(w, "  --master <ref>               Master git ref (default: origin/master)")
	fmt.Fprintln(w, "  --test <ref>                 TEST git ref to audit (default: origin/TEST)")
	fmt.Fprintln(w, "  --issue <KEY>                Filter report to files touched by one Jira issue (e.g. NAV-12345)")
	fmt.Fprintln(w, "  --format <fmt>               Output format: text (default), markdown (md), json")
	fmt.Fprintln(w, "  --output <path>              Write report to file instead of stdout")
	fmt.Fprintln(w, "  --language <rus|enu>         Report language (default: config language / rus)")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "Cleanup Branch & GitLab MR Flags:")
	fmt.Fprintln(w, "  --create-branch <name>       Create local cleanup branch from --test without modifying working tree")
	fmt.Fprintln(w, "  --force-branch               Allow updating an existing local branch (and --force-with-lease on --push)")
	fmt.Fprintln(w, "  --commit-message <text>      Custom commit message for the cleanup commit")
	fmt.Fprintln(w, "  --no-check-deps              Skip C/AL reverse-dependency check (CAL080-CAL085)")
	fmt.Fprintln(w, "  --push                       Push the created cleanup branch to origin")
	fmt.Fprintln(w, "  --create-mr                  Create (or update with --update) a GitLab MR with the Markdown report")
	fmt.Fprintln(w, "  --target <branch>            Target branch for GitLab MR (default: --test without remote prefix)")
	fmt.Fprintln(w, "  --mr-title <text>            Explicit GitLab MR title")
	fmt.Fprintln(w, "  --draft                      Mark the GitLab MR as Draft")
	fmt.Fprintln(w, "  --update                     Update an existing open MR for the same source/target branches")
	fmt.Fprintln(w, "  --remove-source-branch       Delete the cleanup branch when MR is merged")
	fmt.Fprintln(w, "  --gitlab-url <url>           GitLab URL (default: $RIPSIDE_GITLAB_URL, gitlab.baseUrl, or origin)")
	fmt.Fprintln(w, "  --project-id <id|path>       GitLab project ID or path (default: $CI_PROJECT_ID, gitlab.projectId, or origin)")
	fmt.Fprintln(w, "  --token <token>              GitLab API token (default: $GITLAB_TOKEN)")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "Jira & Config Flags:")
	fmt.Fprintln(w, "  --jira-url <url>             Jira Server/DC URL (default: $JIRA_URL or jira.baseUrl)")
	fmt.Fprintln(w, "  --jira-token <token>         Jira Bearer token (default: $JIRA_TOKEN)")
	fmt.Fprintln(w, "  --insecure                   Skip TLS verification for self-signed certificates")
	fmt.Fprintln(w, "  --issue-pattern <regex>      Custom regex for Jira issue keys (default: jira.issueKeyPattern or built-in)")
	fmt.Fprintln(w, "  --inactive-statuses <csv>    Comma-separated inactive Jira status names (overrides config/defaults)")
	fmt.Fprintln(w, "  --repo <dir>                 Git repository directory (default: current directory)")
	fmt.Fprintln(w, "  --config <path>              Path to .ripside.json configuration file")
}
