package cli

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"strings"

	"prereviewcal/internal/config"
	"prereviewcal/internal/gitlab"
)

func runGitLabMR(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("gitlab-mr", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		printGitLabMRUsage(stderr)
	}

	configPath := fs.String("config", "", "path to .prereviewcal.json configuration file")
	repoDir := fs.String("repo", "", "git repository directory (default: current directory)")
	langFlag := fs.String("language", "", "output language: rus (default) or enu")

	sourceBranch := fs.String("source", "", "source branch name (default: current Git branch)")
	targetBranch := fs.String("target", "", "target branch name in GitLab (default: navSync.baseRef or auto-detected base)")
	baseRef := fs.String("base", "", "base git ref for diff comparison (default: --target / navSync.baseRef / auto-detected base)")
	autoBase := fs.Bool("auto-base", false, "ignore configured navSync.baseRef and auto-detect target branch")

	titleFlag := fs.String("title", "", "explicit MR title (overrides Jira title resolution)")
	draft := fs.Bool("draft", false, "mark MR as Draft")
	dryRun := fs.Bool("dry-run", false, "prepare and print MR title and description without calling GitLab")
	preview := fs.Bool("preview", false, "alias for --dry-run")
	update := fs.Bool("update", false, "update an existing open MR for the same source/target branches")
	push := fs.Bool("push", false, "push source branch to origin before creating the MR")
	removeSource := fs.Bool("remove-source-branch", false, "request GitLab to delete the source branch when merged")
	formatFlag := fs.String("format", "text", "output format: text (default) or json")

	gitlabURL := fs.String("gitlab-url", "", "GitLab server URL (overrides gitlab.baseUrl and git remote origin)")
	projectID := fs.String("project-id", "", "GitLab project ID or URL path (overrides gitlab.projectId and git remote origin)")
	token := fs.String("token", "", "GitLab Personal/Project Access Token with 'api' scope (default: $PREREVIEWCAL_GITLAB_TOKEN or $GITLAB_TOKEN)")
	insecure := fs.Bool("insecure", false, "skip TLS verification for GitLab and Jira requests")

	jiraURL := fs.String("jira-url", "", "Jira Server/DC base URL (overrides $JIRA_URL and jira.baseUrl)")
	jiraToken := fs.String("jira-token", "", "Jira Bearer token (default: $JIRA_TOKEN)")
	noJira := fs.Bool("no-jira", false, "skip Jira lookup and use branch name as fallback title")

	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}

	outFormat := strings.ToLower(strings.TrimSpace(*formatFlag))
	if outFormat != "text" && outFormat != "json" {
		fmt.Fprintf(stderr, "error: --format must be \"text\" or \"json\", got %q\n", *formatFlag)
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
	if cfgPath != "" {
		merged, localErr := cfg.WithLocal(cfgDir)
		if localErr != nil {
			fmt.Fprintf(stderr, "error loading local config: %v\n", localErr)
			return 2
		}
		cfg = merged
	} else {
		merged, localErr := cfg.WithLocal(searchDir)
		if localErr != nil {
			fmt.Fprintf(stderr, "error loading local config: %v\n", localErr)
			return 2
		}
		cfg = merged
	}

	if *langFlag != "" {
		norm, ok := config.NormalizeLanguage(*langFlag)
		if !ok {
			fmt.Fprintf(stderr, "error: --language must be %q or %q, got %q\n", config.LanguageRUS, config.LanguageENU, *langFlag)
			return 2
		}
		cfg.Language = norm
	}

	params := gitlab.PrepareMRParams{
		RepoDir:        searchDir,
		Config:         cfg,
		SourceBranch:   *sourceBranch,
		TargetBranch:   *targetBranch,
		BaseRef:        *baseRef,
		AutoBase:       *autoBase,
		Title:          *titleFlag,
		Draft:          *draft,
		Language:       cfg.LanguageValue(),
		GitLabURL:      *gitlabURL,
		ProjectID:      *projectID,
		GitLabToken:    *token,
		GitLabInsecure: *insecure,
		JiraURL:        *jiraURL,
		JiraToken:      *jiraToken,
		JiraInsecure:   *insecure,
		SkipJira:       *noJira,
	}

	ctx := context.Background()
	prep, err := gitlab.PrepareMR(ctx, params)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 2
	}

	if *dryRun || *preview {
		if outFormat == "json" {
			enc := json.NewEncoder(stdout)
			enc.SetIndent("", "  ")
			if err := enc.Encode(prep); err != nil {
				fmt.Fprintf(stderr, "error encoding json: %v\n", err)
				return 2
			}
			return 0
		}
		for _, w := range prep.Warnings {
			fmt.Fprintf(stderr, "warning: %s\n", w)
		}
		fmt.Fprintf(stdout, "Branch:  %s -> %s\n", prep.SourceBranch, prep.TargetBranch)
		fmt.Fprintf(stdout, "Title:   %s\n", prep.Title)
		if prep.GitLabURL != "" || prep.ProjectID != "" {
			fmt.Fprintf(stdout, "GitLab:  %s (%s)\n", prep.GitLabURL, prep.ProjectID)
		}
		fmt.Fprintln(stdout, "")
		fmt.Fprint(stdout, prep.Description)
		return 0
	}

	for _, w := range prep.Warnings {
		fmt.Fprintf(stderr, "warning: %s\n", w)
	}

	res, err := gitlab.PublishMR(ctx, params, prep, gitlab.PublishMROptions{
		UpdateExisting:     *update,
		Push:               *push,
		RemoveSourceBranch: *removeSource,
		Draft:              *draft,
	})
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}

	if outFormat == "json" {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		payload := struct {
			Prepared *gitlab.PreparedMR      `json:"prepared"`
			Result   *gitlab.PublishMRResult `json:"result"`
		}{Prepared: prep, Result: res}
		if err := enc.Encode(payload); err != nil {
			fmt.Fprintf(stderr, "error encoding json: %v\n", err)
			return 2
		}
		return 0
	}

	action := "Created"
	if res.Updated {
		action = "Updated"
	}
	fmt.Fprintf(stdout, "%s MR !%d: %s\n", action, res.MR.IID, res.MR.Title)
	if res.MR.WebURL != "" {
		fmt.Fprintf(stdout, "URL: %s\n", res.MR.WebURL)
	}
	return 0
}

func printGitLabMRUsage(w io.Writer) {
	fmt.Fprintln(w, "Usage: prereviewcal gitlab-mr [flags]")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "Generate a concise C/AL change summary for the current branch and create (or update) a GitLab Merge Request.")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "Branch & Description Flags:")
	fmt.Fprintln(w, "  --source <branch>        Source branch (default: current Git branch)")
	fmt.Fprintln(w, "  --target <branch>        Target branch in GitLab (default: navSync.baseRef or auto-detected base)")
	fmt.Fprintln(w, "  --base <ref>             Base git ref for diff analysis (default: --target / navSync.baseRef / auto-base)")
	fmt.Fprintln(w, "  --auto-base              Ignore navSync.baseRef and auto-detect target branch")
	fmt.Fprintln(w, "  --title <text>           Explicit MR title (overrides Jira title lookup)")
	fmt.Fprintln(w, "  --draft                  Mark MR as Draft")
	fmt.Fprintln(w, "  --dry-run, --preview     Print generated MR title and description without calling GitLab")
	fmt.Fprintln(w, "  --update                 Update an existing open MR for the same source/target branches")
	fmt.Fprintln(w, "  --push                   Push current branch to origin before creating the MR")
	fmt.Fprintln(w, "  --remove-source-branch   Delete source branch when MR is merged")
	fmt.Fprintln(w, "  --language <rus|enu>     Description language (default: config language / rus)")
	fmt.Fprintln(w, "  --format <text|json>     Output format (default: text)")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "GitLab & Jira Connection Flags:")
	fmt.Fprintln(w, "  --gitlab-url <url>       GitLab URL (default: $PREREVIEWCAL_GITLAB_URL, gitlab.baseUrl, or git remote origin)")
	fmt.Fprintln(w, "  --project-id <id|path>   GitLab project ID or path (default: $CI_PROJECT_ID, gitlab.projectId, or origin)")
	fmt.Fprintln(w, "  --token <token>          GitLab API token (default: $PREREVIEWCAL_GITLAB_TOKEN or $GITLAB_TOKEN)")
	fmt.Fprintln(w, "  --jira-url <url>         Jira Server/DC URL (default: $JIRA_URL or jira.baseUrl)")
	fmt.Fprintln(w, "  --jira-token <token>     Jira Bearer token (default: $JIRA_TOKEN)")
	fmt.Fprintln(w, "  --no-jira                Skip Jira lookup and fall back to branch name")
	fmt.Fprintln(w, "  --insecure               Skip TLS verification for self-signed certificates")
	fmt.Fprintln(w, "  --repo <dir>             Git repository directory (default: current directory)")
	fmt.Fprintln(w, "  --config <path>          Path to .prereviewcal.json configuration file")
}
