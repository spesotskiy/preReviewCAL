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

	"prereviewcal/internal/config"
	"prereviewcal/internal/jira"
	"prereviewcal/internal/testaudit"
)

type jiraStatusAdapter struct {
	baseURL  string
	token    string
	insecure bool
}

func (a *jiraStatusAdapter) GetIssueStatuses(ctx context.Context, keys []string) (map[string]testaudit.IssueInfo, error) {
	if strings.TrimSpace(a.baseURL) == "" {
		return nil, fmt.Errorf("jira base URL is required (set jira.baseUrl in .prereviewcal.json, $JIRA_URL, or --jira-url)")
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

	configPath := fs.String("config", "", "path to .prereviewcal.json configuration file")
	repoDir := fs.String("repo", "", "git repository directory (default: current directory)")
	langFlag := fs.String("language", "", "output language: rus (default) or enu")

	masterRef := fs.String("master", "origin/master", "master reference to compare against")
	testRef := fs.String("test", "origin/TEST", "test branch reference to audit")
	issueFilter := fs.String("issue", "", "filter report to files touched by a specific Jira issue key (e.g. NAV-12345)")
	formatFlag := fs.String("format", "text", "output format: text (default), markdown (md), or json")
	outputPath := fs.String("output", "", "write report to file instead of stdout")

	jiraURLFlag := fs.String("jira-url", "", "Jira Server/DC base URL (overrides $JIRA_URL and jira.baseUrl)")
	jiraTokenFlag := fs.String("jira-token", "", "Jira Bearer token (default: $JIRA_TOKEN)")
	insecureFlag := fs.Bool("insecure", false, "skip TLS verification for Jira requests")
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

	report, err := testaudit.Audit(context.Background(), testaudit.Options{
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
	fmt.Fprintln(w, "Usage: prereviewcal test-audit [flags] [path ...]")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "Audit differences between master and TEST branches using per-file blob-match")
	fmt.Fprintln(w, "boundaries and Jira issue statuses, classifying files into 5 buckets:")
	fmt.Fprintln(w, "  behind_master, safe_to_reset, in_progress, mixed, unknown.")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "Flags:")
	fmt.Fprintln(w, "  --master <ref>               Master git ref (default: origin/master)")
	fmt.Fprintln(w, "  --test <ref>                 TEST git ref to audit (default: origin/TEST)")
	fmt.Fprintln(w, "  --issue <KEY>                Filter report to files touched by one Jira issue (e.g. NAV-12345)")
	fmt.Fprintln(w, "  --format <fmt>               Output format: text (default), markdown (md), json")
	fmt.Fprintln(w, "  --output <path>              Write report to file instead of stdout")
	fmt.Fprintln(w, "  --language <rus|enu>         Report language (default: config language / rus)")
	fmt.Fprintln(w, "  --jira-url <url>             Jira Server/DC URL (default: $JIRA_URL or jira.baseUrl)")
	fmt.Fprintln(w, "  --jira-token <token>         Jira Bearer token (default: $JIRA_TOKEN)")
	fmt.Fprintln(w, "  --insecure                   Skip TLS verification for self-signed certificates")
	fmt.Fprintln(w, "  --issue-pattern <regex>      Custom regex for Jira issue keys (default: jira.issueKeyPattern or built-in)")
	fmt.Fprintln(w, "  --inactive-statuses <csv>    Comma-separated inactive Jira status names (overrides config/defaults)")
	fmt.Fprintln(w, "  --repo <dir>                 Git repository directory (default: current directory)")
	fmt.Fprintln(w, "  --config <path>              Path to .prereviewcal.json configuration file")
}
