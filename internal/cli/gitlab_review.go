package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"ripside/internal/config"
	"ripside/internal/gitlab"
	"ripside/internal/i18n"
	"ripside/internal/report"
)

func runGitLabReview(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("gitlab-review", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		printGitLabReviewUsage(stderr)
	}

	configPath := fs.String("config", "", "path to .ripside.json configuration file")
	reportPath := fs.String("report", "", "use pre-generated JSON report from 'check --format json' instead of running analysis")

	gitBase := fs.String("git-base", "", "base git ref/commit (default: $CI_MERGE_REQUEST_DIFF_BASE_SHA or origin/$CI_MERGE_REQUEST_TARGET_BRANCH_NAME)")
	gitHead := fs.String("git-head", "", "head git ref/commit (default: $CI_MERGE_REQUEST_SOURCE_BRANCH_SHA, $CI_COMMIT_SHA or HEAD)")
	symbolsDir := fs.String("symbols-dir", "", "directory with NAV object files matching the configured extension (required when CAL005 is enabled)")
	onlyRules := fs.String("only", "", "comma-separated rule codes to run exclusively (e.g. CAL001,CAL032)")
	skipRules := fs.String("skip", "", "comma-separated rule codes to skip (e.g. CAL005,CAL010)")
	priorityRef := fs.String("priority-ref", "", "CAL040 priority git ref with immutable object IDs")
	repoDir := fs.String("repo", "", "git repository directory")
	maxOldFuncLines := fs.Int("max-old-func-lines", -1, "override diff.maxOldFunctionLines (0 = unlimited)")
	langFlag := fs.String("language", "", "output language: rus (default) or enu")

	gitlabURL := fs.String("gitlab-url", "", "GitLab server or API v4 URL (default: $CI_API_V4_URL or $CI_SERVER_URL)")
	token := fs.String("token", "", "GitLab Project/Personal Access Token with 'api' scope (default: $RIPSIDE_GITLAB_TOKEN, $PREREVIEWCAL_GITLAB_TOKEN, or $GITLAB_TOKEN)")
	projectID := fs.String("project-id", "", "GitLab project ID or URL path (default: $CI_PROJECT_ID)")
	mrIID := fs.Int("mr-iid", 0, "GitLab Merge Request IID (default: $CI_MERGE_REQUEST_IID)")
	notifyUser := fs.String("notify-user", config.Getenv("RIPSIDE_NOTIFY_USER", "PREREVIEWCAL_NOTIFY_USER"), "mention one GitLab username in a summary per CI_PIPELINE_ID")

	failOn := fs.String("fail-on", "", "exit code 1 policy: error, inline, any, never (overrides config review.failOn)")
	warnExitCode := fs.Int("warn-exit-code", -1, "custom exit code (3..125, e.g. 10; 0 disables) when non-ignored findings exist without failing (overrides config review.warnExitCode)")
	maxInline := fs.Int("max-inline", -1, "override review.maxInlineComments (0 = unlimited)")
	resolvedPolicy := fs.String("resolved-policy", "", "override review.resolvedPolicy: auto-resolve, delete-empty, keep")

	jsonOut := fs.String("json-out", "", "also save structured JSON report to this file")
	codeQualityOut := fs.String("codequality-out", "", "also save GitLab Code Quality JSON report to this file")
	dryRun := fs.Bool("dry-run", false, "fetch MR state and print planned sync without posting/modifying comments")
	insecure := fs.Bool("insecure", false, "skip TLS certificate verification for self-signed GitLab instances")

	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	targets := fs.Args()
	if *reportPath != "" && (*onlyRules != "" || *skipRules != "") {
		fmt.Fprintln(stderr, "error: --only and --skip cannot be used with --report")
		return 2
	}

	if *maxOldFuncLines < -1 {
		fmt.Fprintf(stderr, "error: --max-old-func-lines must be >= 0, got %d\n", *maxOldFuncLines)
		return 2
	}
	if *maxInline < -1 {
		fmt.Fprintf(stderr, "error: --max-inline must be >= 0, got %d\n", *maxInline)
		return 2
	}
	if *warnExitCode != -1 && !config.ValidWarnExitCode(*warnExitCode) {
		fmt.Fprintf(stderr, "error: --warn-exit-code must be 0 or between 3 and 125, got %d\n", *warnExitCode)
		return 2
	}

	configSearchDir := "."
	if *repoDir != "" {
		configSearchDir = *repoDir
	} else if len(targets) > 0 {
		configSearchDir = targets[0]
	}
	cfg, _, err := loadConfig(*configPath, configSearchDir)
	if err != nil {
		fmt.Fprintf(stderr, "error loading config: %v\n", err)
		return 2
	}
	onlyList := config.ParseRuleList(*onlyRules)
	if *onlyRules != "" && len(onlyList) == 0 {
		fmt.Fprintln(stderr, "error: --only requires at least one rule code")
		return 2
	}
	skipList := config.ParseRuleList(*skipRules)
	if *skipRules != "" && len(skipList) == 0 {
		fmt.Fprintln(stderr, "error: --skip requires at least one rule code")
		return 2
	}
	if err := cfg.ApplyRuleFilter(onlyList, skipList); err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 2
	}
	if *langFlag != "" {
		norm, ok := config.NormalizeLanguage(*langFlag)
		if !ok {
			fmt.Fprintf(stderr, "error: --language must be %q or %q, got %q\n", config.LanguageRUS, config.LanguageENU, *langFlag)
			return 2
		}
		cfg.Language = norm
	}
	lang := cfg.LanguageValue()
	if *maxOldFuncLines >= 0 {
		cfg.Diff.MaxOldFunctionLines = *maxOldFuncLines
	}

	reviewCfg := cfg.Review
	if *maxInline >= 0 {
		reviewCfg.MaxInlineComments = *maxInline
	}
	if *resolvedPolicy != "" {
		switch strings.ToLower(strings.TrimSpace(*resolvedPolicy)) {
		case config.ResolvedPolicyAutoResolve, config.ResolvedPolicyDeleteEmpty, config.ResolvedPolicyKeep:
			reviewCfg.ResolvedPolicy = strings.ToLower(strings.TrimSpace(*resolvedPolicy))
		default:
			fmt.Fprintf(stderr, "error: --resolved-policy must be auto-resolve, delete-empty, or keep, got %q\n", *resolvedPolicy)
			return 2
		}
	}
	if *failOn != "" {
		switch strings.ToLower(strings.TrimSpace(*failOn)) {
		case config.FailOnError, config.FailOnInline, config.FailOnAny, config.FailOnNever:
			reviewCfg.FailOn = strings.ToLower(strings.TrimSpace(*failOn))
		default:
			fmt.Fprintf(stderr, "error: --fail-on must be error, inline, any, or never, got %q\n", *failOn)
			return 2
		}
	}
	if *warnExitCode >= 0 {
		reviewCfg.WarnExitCode = *warnExitCode
	}

	// Resolve GitLab connection settings from flags or standard GitLab CI variables.
	resolvedURL := firstNonEmpty(*gitlabURL, os.Getenv("CI_API_V4_URL"), os.Getenv("CI_SERVER_URL"))
	resolvedToken := firstNonEmpty(*token, config.Getenv("RIPSIDE_GITLAB_TOKEN", "PREREVIEWCAL_GITLAB_TOKEN"), os.Getenv("GITLAB_TOKEN"))
	resolvedProject := firstNonEmpty(*projectID, os.Getenv("CI_PROJECT_ID"))
	resolvedMRIID := *mrIID
	if resolvedMRIID == 0 {
		if envIID := strings.TrimSpace(os.Getenv("CI_MERGE_REQUEST_IID")); envIID != "" {
			n, convErr := strconv.Atoi(envIID)
			if convErr != nil || n <= 0 {
				fmt.Fprintf(stderr, "error: invalid CI_MERGE_REQUEST_IID %q\n", envIID)
				return 2
			}
			resolvedMRIID = n
		}
	}
	if resolvedProject == "" {
		fmt.Fprintln(stderr, "error: --project-id (or $CI_PROJECT_ID) is required")
		return 2
	}
	if resolvedMRIID <= 0 {
		fmt.Fprintln(stderr, "error: --mr-iid (or $CI_MERGE_REQUEST_IID) is required")
		return 2
	}
	login := strings.TrimPrefix(strings.TrimSpace(*notifyUser), "@")
	if login == "" && strings.TrimSpace(*notifyUser) != "" {
		fmt.Fprintln(stderr, "error: --notify-user requires a GitLab username")
		return 2
	}

	client, err := gitlab.NewClient(gitlab.ClientOptions{
		BaseURL:            resolvedURL,
		Token:              resolvedToken,
		InsecureSkipVerify: *insecure,
	})
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 2
	}

	// 1. Obtain the structured report (either from --report file or live git diff analysis).
	var rep *report.Report
	if *reportPath != "" {
		raw, readErr := os.ReadFile(*reportPath)
		if readErr != nil {
			fmt.Fprintf(stderr, "error reading report %q: %v\n", *reportPath, readErr)
			return 2
		}
		rep, err = report.ParseJSON(raw)
		if err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 2
		}
	} else {
		symDir := *symbolsDir
		if symDir == "" {
			symDir = cfg.SymbolsDir
		}
		if cfg.IsRuleEnabled(config.RuleNoWith) && symDir == "" {
			fmt.Fprintln(stderr, "error: --symbols-dir is required when rule CAL005 (no-with) is enabled (or disable CAL005 / pass --report)")
			return 2
		}
		baseRef := *gitBase
		if baseRef == "" {
			baseRef = firstNonEmpty(os.Getenv("CI_MERGE_REQUEST_DIFF_BASE_SHA"))
			if baseRef == "" {
				if targetBranch := strings.TrimSpace(os.Getenv("CI_MERGE_REQUEST_TARGET_BRANCH_NAME")); targetBranch != "" {
					baseRef = "origin/" + targetBranch
				}
			}
		}
		if baseRef == "" {
			fmt.Fprintln(stderr, "error: --git-base is required (or run in a GitLab MR pipeline with $CI_MERGE_REQUEST_DIFF_BASE_SHA / $CI_MERGE_REQUEST_TARGET_BRANCH_NAME)")
			return 2
		}
		headRef := firstNonEmpty(*gitHead, os.Getenv("CI_MERGE_REQUEST_SOURCE_BRANCH_SHA"), os.Getenv("CI_COMMIT_SHA"), "HEAD")

		analysis, err := analyzeGit(cfg, gitRunParams{
			gitBase:     baseRef,
			gitHead:     headRef,
			priorityRef: *priorityRef,
			repoDir:     *repoDir,
			symbolsDir:  symDir,
			targets:     targets,
		}, false, false)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 2
		}
		var failed bool
		rep, _, failed = analysis.buildReport(cfg, stderr)
		if failed {
			return 2
		}
	}

	// 2. Optionally save JSON / Code Quality artifacts before syncing.
	if *jsonOut != "" {
		if err := writeReportFile(*jsonOut, "json", lang, rep); err != nil {
			fmt.Fprintf(stderr, "error writing --json-out %q: %v\n", *jsonOut, err)
			return 2
		}
	}
	if *codeQualityOut != "" {
		if err := writeReportFile(*codeQualityOut, "codequality", lang, rep); err != nil {
			fmt.Fprintf(stderr, "error writing --codequality-out %q: %v\n", *codeQualityOut, err)
			return 2
		}
	}

	// 3. Synchronize findings with GitLab MR.
	syncRes, err := gitlab.SyncMR(context.Background(), client, rep, gitlab.SyncOptions{
		ProjectID:       resolvedProject,
		MRIID:           resolvedMRIID,
		NotifyUser:      login,
		PipelineID:      strings.TrimSpace(os.Getenv("CI_PIPELINE_ID")),
		Review:          reviewCfg,
		Language:        lang,
		DryRun:          *dryRun,
		RequireSnapshot: !*dryRun,
	})
	if err != nil {
		fmt.Fprintf(stderr, "gitlab sync error: %v\n", err)
		return 2
	}

	modeLabel := i18n.Format(lang, i18n.UICLIGitLabReviewModeSynced)
	if *dryRun {
		modeLabel = i18n.Format(lang, i18n.UICLIGitLabReviewModeDryRun)
	}
	summaryActionLabel := syncRes.SummaryAction
	switch syncRes.SummaryAction {
	case "created":
		summaryActionLabel = i18n.Format(lang, i18n.UICLIGitLabSummaryActionCreated)
	case "updated":
		summaryActionLabel = i18n.Format(lang, i18n.UICLIGitLabSummaryActionUpdated)
	case "skipped":
		summaryActionLabel = i18n.Format(lang, i18n.UICLIGitLabSummaryActionSkipped)
	case "dry-run":
		summaryActionLabel = i18n.Format(lang, i18n.UICLIGitLabSummaryActionDryRun)
	}
	fmt.Fprintln(stdout, i18n.Format(lang, i18n.UICLIGitLabReviewSummary,
		modeLabel, resolvedMRIID, rep.Summary.Total-rep.Summary.Ignored,
		syncRes.InlineCreated, syncRes.InlineRelocated, syncRes.InlineKept, syncRes.InlineResolved, syncRes.InlineDeleted,
		syncRes.InlineSuppressed+syncRes.SummarySuppressed, syncRes.DemotedOutside+syncRes.DemotedOverflow+syncRes.DemotedFallback,
		summaryActionLabel))

	if *dryRun && syncRes.SummaryBody != "" {
		fmt.Fprintln(stdout, "")
		fmt.Fprintln(stdout, syncRes.SummaryBody)
	} else if login != "" {
		if syncRes.PipelineSummary == "" {
			fmt.Fprintln(stdout, i18n.Format(lang, i18n.UICLIPipelineAlreadyPosted))
		} else {
			fmt.Fprintln(stdout, syncRes.PipelineSummary)
		}
	}

	return syncRes.ReviewExitCode(rep, reviewCfg)
}

// writeReportFile saves rep to path in "json" or "codequality" format. Code
// Quality descriptions are rendered in lang even when the report was generated
// with a different Language (e.g. --report review.json + --language enu).
func writeReportFile(path, format, lang string, rep *report.Report) error {
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	if format == "codequality" {
		return report.WriteCodeQualityJSONForLanguage(f, rep, lang)
	}
	return emitStructuredReport(f, format, rep)
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

func printGitLabReviewUsage(w io.Writer) {
	fmt.Fprintln(w, "Usage:")
	fmt.Fprintln(w, "  rs gitlab-review [flags] [file-or-dir ...]")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "Runs C/AL diff review (or reads --report JSON) and idempotently syncs")
	fmt.Fprintln(w, "inline diff discussions + a single sticky summary note to a GitLab MR.")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "GitLab API Flags:")
	fmt.Fprintln(w, "  --gitlab-url <url>          GitLab server or API v4 URL (env: CI_API_V4_URL, CI_SERVER_URL)")
	fmt.Fprintln(w, "  --token <token>             Project/Personal Access Token with 'api' scope (env: RIPSIDE_GITLAB_TOKEN, PREREVIEWCAL_GITLAB_TOKEN, GITLAB_TOKEN)")
	fmt.Fprintln(w, "  --project-id <id>           GitLab project ID or namespace/path (env: CI_PROJECT_ID)")
	fmt.Fprintln(w, "  --mr-iid <iid>              Merge Request IID (env: CI_MERGE_REQUEST_IID)")
	fmt.Fprintln(w, "  --notify-user <username>    Mention one GitLab user in a per-file review summary per CI_PIPELINE_ID")
	fmt.Fprintln(w, "                              (env: RIPSIDE_NOTIFY_USER, PREREVIEWCAL_NOTIFY_USER; disabled by default)")
	fmt.Fprintln(w, "  --insecure                  Skip TLS certificate verification")
	fmt.Fprintln(w, "  --dry-run                   Fetch MR state and preview actions without posting comments")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "Review & Analysis Flags:")
	fmt.Fprintln(w, "  --config <path>             Path to .ripside.json")
	fmt.Fprintln(w, "  --language <lang>           Output language for GitLab comments and terminal summary: rus (default), enu")
	fmt.Fprintln(w, "  --report <path>             Use JSON from 'check --git-base <ref> --git-head <ref> --format json'")
	fmt.Fprintln(w, "  --git-base <ref>            Base git ref/commit (env: CI_MERGE_REQUEST_DIFF_BASE_SHA or origin/$CI_MERGE_REQUEST_TARGET_BRANCH_NAME)")
	fmt.Fprintln(w, "  --git-head <ref>            Head git ref/commit (env: CI_MERGE_REQUEST_SOURCE_BRANCH_SHA, CI_COMMIT_SHA, or HEAD)")
	fmt.Fprintln(w, "  --symbols-dir <dir>         Directory with NAV object files matching the configured extension (for CAL005)")
	fmt.Fprintln(w, "  --only <codes>              Run only comma-separated rule codes (e.g. CAL001,CAL032)")
	fmt.Fprintln(w, "  --skip <codes>              Skip comma-separated rule codes (e.g. CAL005,CAL010)")
	fmt.Fprintln(w, "  --priority-ref <ref>        CAL040 immutable baseline git ref")
	fmt.Fprintln(w, "  --repo <dir>                Git repository directory")
	fmt.Fprintln(w, "  --max-old-func-lines <N>    Override diff.maxOldFunctionLines")
	fmt.Fprintln(w, "  --max-inline <N>            Override review.maxInlineComments (0 = unlimited)")
	fmt.Fprintln(w, "  --resolved-policy <mode>    Override review.resolvedPolicy: auto-resolve, delete-empty, keep")
	fmt.Fprintln(w, "  --fail-on <policy>          Exit code 1 policy: error (default), inline, any, never")
	fmt.Fprintln(w, "  --warn-exit-code <N>        Exit code (3..125, e.g. 10; 0 disables) when findings exist without failing (for GitLab allow_failure.exit_codes)")
	fmt.Fprintln(w, "  --json-out <path>           Also write JSON report to file")
	fmt.Fprintln(w, "  --codequality-out <path>    Also write GitLab Code Quality JSON report to file")
}
