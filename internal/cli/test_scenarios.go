package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"ripside/internal/config"
	"ripside/internal/gitdiff"
	"ripside/internal/navsync"
	"ripside/internal/navtest"
	"ripside/internal/testscenarios"
)

// navTestRunner abstracts navtest.Runner execution for test-scenarios --run.
type navTestRunner interface {
	Run(context.Context, navtest.RunRequest) (navtest.RunResult, error)
}

// newNavTestRunner is the injection point replaced by tests so --run can be
// exercised without a real SQL Server or NAV client.
var newNavTestRunner = func() navTestRunner { return navtest.NewRunner(nil, nil) }

// stringSliceFlag collects a repeatable string flag (e.g. --tag Order --tag Sales).
type stringSliceFlag []string

func (s *stringSliceFlag) String() string {
	if s == nil {
		return ""
	}
	return strings.Join(*s, ",")
}

func (s *stringSliceFlag) Set(v string) error {
	*s = append(*s, v)
	return nil
}

// testScenariosCLIOutput is the JSON envelope printed by --format json.
type testScenariosCLIOutput struct {
	Root           string                       `json:"root"`
	Branch         string                       `json:"branch,omitempty"`
	BaseRef        string                       `json:"baseRef,omitempty"`
	CodeunitFilter string                       `json:"codeunitFilter"`
	Tests          []testscenarios.TestScenario `json:"tests"`
	TagCloud       []testscenarios.TagCount     `json:"tagCloud"`
	Formats        []string                     `json:"formats"`
	Stats          testscenarios.Stats          `json:"stats"`
	Run            *navtest.RunResult           `json:"run,omitempty"`
}

func printTestScenariosUsage(w io.Writer) {
	fmt.Fprintln(w, "Usage: rs test-scenarios [flags] [dir]")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "Browse documented NAV test scenarios: tag cloud, tag/codeunit/text filters,")
	fmt.Fprintln(w, "branch-changed tests and a NAV ID filter for running the matched tests.")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "Flags:")
	fmt.Fprintln(w, "  --config <path>        Path to .ripside.json (default: auto-discover from dir)")
	fmt.Fprintln(w, "  --tag <value>          Require tag (repeatable, AND; e.g. --tag Order --tag Sales)")
	fmt.Fprintln(w, "  --codeunit <expr>      NAV ID filter for codeunits (e.g. 134000, 134000..134999, 134000|137082); includes untagged tests")
	fmt.Fprintln(w, "  --query <text>         Text search over documented scenarios")
	fmt.Fprintln(w, "  --doc-format <name>    Filter by documentation format: ripside, microsoft-atdd")
	fmt.Fprintln(w, "  --changed              Only tests changed on the current Git branch")
	fmt.Fprintln(w, "  --git-base <ref>       Base ref for --changed and changedInBranch marking (default: navSync.baseRef or auto-detect)")
	fmt.Fprintln(w, "  --include-untagged     Include untagged tests when no filter is given")
	fmt.Fprintln(w, "  --tags-only            Print only the tag cloud (text format)")
	fmt.Fprintln(w, "  --id-filter            Print only the NAV codeunit ID filter for matched tests (text format)")
	fmt.Fprintln(w, "  --format <fmt>         Output format: text (default), json")
	fmt.Fprintln(w, "  --run                  Run matched tests through the NAV client (Microsoft.Dynamics.Nav.Client.exe -consolemode, runner 130402)")
	fmt.Fprintln(w, "  --timeout <seconds>    Run timeout in seconds (0 = finsql.timeoutSeconds / default 300)")
	fmt.Fprintln(w, "  --company <name>       Override finsql.company from config")
	fmt.Fprintln(w, "  --client <path>        Override finsql.clientPath from config")
	fmt.Fprintln(w, "  --runner-codeunit <id> Override finsql.testRunnerCodeunit (0 = default 130402)")
	fmt.Fprintln(w, "  --language-id <lcid>   Override finsql.testLanguage (0 = default 1033)")
}

// loadTestScenariosConfig loads the explicit config, or discovers one from root
// and its ancestors (never inheriting the caller's CWD config), falling back
// to built-in defaults.
func loadTestScenariosConfig(explicit, root string) (*config.Config, error) {
	path := strings.TrimSpace(explicit)
	if path == "" {
		path = projectConfigPath(root)
	}
	if path == "" {
		return config.Default(), nil
	}
	return config.Load(path)
}

// changedPathsFor builds the lookup keys Evaluate understands for repo-relative
// changed paths: the repo-relative form, the scan-root-relative form and the
// absolute form under the scan root (matching TestScenario.AbsPath).
func changedPathsFor(scanRoot, repoRoot string, paths []string) map[string]bool {
	out := make(map[string]bool, len(paths)*2)
	for _, p := range paths {
		slash := filepath.ToSlash(p)
		out[slash] = true
		absRepo := filepath.Join(repoRoot, filepath.FromSlash(slash))
		out[filepath.ToSlash(absRepo)] = true
		if rel, err := filepath.Rel(scanRoot, absRepo); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			out[filepath.ToSlash(rel)] = true
			out[filepath.ToSlash(filepath.Join(scanRoot, rel))] = true
		}
	}
	return out
}

func buildTestScenariosCodeunitFilter(tests []testscenarios.TestScenario) string {
	items := make([]testscenarios.PackItem, 0, len(tests))
	for _, t := range tests {
		items = append(items, testscenarios.PackItemFromScenario(t))
	}
	return testscenarios.BuildCodeunitFilter(items)
}

func writeTestScenariosText(w io.Writer, res testscenarios.QueryResult, codeunitFilter string, tagsOnly bool) {
	stats := res.Stats
	fmt.Fprintf(w, "Tests: %d/%d (documented: %d, tagged: %d, untagged: %d, codeunits: %d)\n",
		stats.MatchedTests, stats.TotalTests, stats.DocumentedTests, stats.TaggedTests, stats.UntaggedTests, stats.TotalCodeunits)
	fmt.Fprintln(w, "Tag cloud:")
	for _, tc := range res.TagCloud {
		marker := ""
		if tc.Selected {
			marker = "*"
		}
		fmt.Fprintf(w, "%s%s (%d)\n", marker, tc.Tag, tc.Count)
	}
	if tagsOnly {
		return
	}
	for _, t := range res.Tests {
		fmt.Fprintf(w, "COD%d %s (%s:%d)\n", t.CodeunitID, t.MethodName, t.Path, t.MethodLine)
		switch {
		case t.ScenarioID != "" && t.ScenarioTitle != "":
			fmt.Fprintf(w, "  [%s] %s\n", t.ScenarioID, t.ScenarioTitle)
		case t.ScenarioID != "":
			fmt.Fprintf(w, "  [%s]\n", t.ScenarioID)
		case t.ScenarioTitle != "":
			fmt.Fprintf(w, "  %s\n", t.ScenarioTitle)
		}
		if len(t.Features) > 0 {
			fmt.Fprintf(w, "  Tags: %s\n", strings.Join(t.Features, ", "))
		}
		for _, block := range t.Blocks {
			steps := make([]string, 0, len(block.Steps))
			for _, step := range block.Steps {
				if text := strings.TrimSpace(step.Text); text != "" {
					steps = append(steps, text)
				}
			}
			if len(steps) > 0 {
				fmt.Fprintf(w, "  %s: %s\n", strings.ToUpper(block.Kind), strings.Join(steps, "; "))
			}
		}
	}
	if codeunitFilter != "" {
		fmt.Fprintf(w, "Codeunit filter: %s\n", codeunitFilter)
	}
}

// navTestStatusLabel maps a navtest status to its short text label.
func navTestStatusLabel(status string) string {
	switch status {
	case navtest.StatusPassed:
		return "PASS"
	case navtest.StatusFailed:
		return "FAIL"
	case navtest.StatusInconclusive:
		return "INCONCLUSIVE"
	case navtest.StatusIncomplete:
		return "INCOMPLETE"
	case navtest.StatusNotRun:
		return "NOT_RUN"
	default:
		return strings.ToUpper(status)
	}
}

func writeNavTestOutcome(w io.Writer, outcome navtest.TestOutcome) {
	fmt.Fprintf(w, "[%s] COD%d %s (%dms)\n", navTestStatusLabel(outcome.Status), outcome.CodeunitID, outcome.MethodName, outcome.DurationMs)
	if outcome.ErrorMessage != "" {
		fmt.Fprintf(w, "  Error: %s\n", outcome.ErrorMessage)
	}
	if outcome.CallStack != "" {
		for _, line := range strings.Split(outcome.CallStack, "\n") {
			line = strings.TrimRight(line, "\r")
			if line != "" {
				fmt.Fprintf(w, "  %s\n", line)
			}
		}
	}
}

// writeNavTestRunText prints a human-readable summary of a NAV test run.
func writeNavTestRunText(w io.Writer, run navtest.RunResult) {
	fmt.Fprintf(w, "Run #%d (%s / %s, instance: %s, runner: %d, filter: %s)\n",
		run.TestRunNo, run.Database, run.Company, run.ServerInstance, run.RunnerCodeunit, run.CodeunitFilter)
	fmt.Fprintf(w, "Summary: total=%d passed=%d failed=%d inconclusive=%d incomplete=%d not_run=%d duration=%dms",
		run.Summary.Total, run.Summary.Passed, run.Summary.Failed, run.Summary.Inconclusive,
		run.Summary.Incomplete, run.Summary.NotRun, run.Summary.DurationMs)
	if run.Summary.ExtraExecuted > 0 {
		fmt.Fprintf(w, " extra=%d (failed: %d)", run.Summary.ExtraExecuted, run.Summary.ExtraFailed)
	}
	fmt.Fprintln(w)
	if run.Error != "" {
		fmt.Fprintf(w, "Error: %s\n", run.Error)
	}
	for _, outcome := range run.Results {
		writeNavTestOutcome(w, outcome)
	}
	var extraFailed []navtest.TestOutcome
	for _, outcome := range run.ExtraResults {
		if outcome.Status == navtest.StatusFailed {
			extraFailed = append(extraFailed, outcome)
		}
	}
	if len(extraFailed) > 0 {
		fmt.Fprintln(w, "Extra failed tests:")
		for _, outcome := range extraFailed {
			writeNavTestOutcome(w, outcome)
		}
	}
}

func runTestScenarios(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("test-scenarios", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		printTestScenariosUsage(stderr)
	}

	configPath := fs.String("config", "", "path to .ripside.json configuration file")
	var tags stringSliceFlag
	fs.Var(&tags, "tag", "require tag (repeatable, AND)")
	codeunitFlag := fs.String("codeunit", "", "NAV ID filter for codeunits (e.g. 134000, 134000..134999, 134000|137082)")
	queryFlag := fs.String("query", "", "text search over documented scenarios")
	docFormatFlag := fs.String("doc-format", "", "documentation format filter: ripside, microsoft-atdd")
	changedFlag := fs.Bool("changed", false, "only tests changed on the current Git branch")
	gitBaseFlag := fs.String("git-base", "", "base ref for --changed and changedInBranch marking")
	includeUntaggedFlag := fs.Bool("include-untagged", false, "include untagged tests when no filter is given")
	tagsOnlyFlag := fs.Bool("tags-only", false, "print only the tag cloud (text format)")
	idFilterFlag := fs.Bool("id-filter", false, "print only the NAV codeunit ID filter for matched tests (text format)")
	formatFlag := fs.String("format", "text", "output format: text (default), json")
	runFlag := fs.Bool("run", false, "run matched tests through the NAV client (Microsoft.Dynamics.Nav.Client.exe -consolemode, runner codeunit 130402)")
	timeoutFlag := fs.Int("timeout", 0, "run timeout in seconds (0 = finsql.timeoutSeconds / default 300)")
	companyFlag := fs.String("company", "", "override finsql.company from config")
	clientFlag := fs.String("client", "", "override finsql.clientPath from config")
	runnerCodeunitFlag := fs.Int("runner-codeunit", 0, "override finsql.testRunnerCodeunit (0 = default 130402)")
	languageIDFlag := fs.Int("language-id", 0, "override finsql.testLanguage LCID (0 = default 1033)")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	if *timeoutFlag < 0 {
		fmt.Fprintf(stderr, "error: --timeout must be >= 0, got %d\n", *timeoutFlag)
		return 2
	}
	if *runnerCodeunitFlag < 0 {
		fmt.Fprintf(stderr, "error: --runner-codeunit must be >= 0, got %d\n", *runnerCodeunitFlag)
		return 2
	}
	if *languageIDFlag < 0 {
		fmt.Fprintf(stderr, "error: --language-id must be >= 0, got %d\n", *languageIDFlag)
		return 2
	}

	outFormat := strings.ToLower(strings.TrimSpace(*formatFlag))
	switch outFormat {
	case "", "text":
		outFormat = "text"
	case "json":
	default:
		fmt.Fprintf(stderr, "error: unknown --format %q (expected text or json)\n", *formatFlag)
		return 2
	}

	if fs.NArg() > 1 {
		fmt.Fprintf(stderr, "error: test-scenarios accepts at most one [dir] argument, got %d\n", fs.NArg())
		return 2
	}
	root := "."
	if fs.NArg() == 1 {
		root = fs.Arg(0)
	}

	if _, err := testscenarios.ParseIDFilter(*codeunitFlag); err != nil {
		fmt.Fprintf(stderr, "error: invalid --codeunit filter: %v\n", err)
		return 2
	}

	rootAbs, err := filepath.Abs(root)
	if err != nil {
		fmt.Fprintf(stderr, "error: cannot resolve directory %q: %v\n", root, err)
		return 1
	}
	if info, statErr := os.Stat(rootAbs); statErr != nil {
		fmt.Fprintf(stderr, "error: cannot read directory %q: %v\n", root, statErr)
		return 1
	} else if !info.IsDir() {
		fmt.Fprintf(stderr, "error: %q is not a directory\n", root)
		return 1
	}

	cfg, err := loadTestScenariosConfig(*configPath, rootAbs)
	if err != nil {
		fmt.Fprintf(stderr, "error loading config: %v\n", err)
		return 1
	}

	if *runFlag {
		localDir := rootAbs
		resolvedConfigPath := strings.TrimSpace(*configPath)
		if resolvedConfigPath == "" {
			resolvedConfigPath = projectConfigPath(rootAbs)
		}
		if resolvedConfigPath != "" {
			localDir = configDirFor(resolvedConfigPath)
		}
		merged, localErr := cfg.WithLocal(localDir)
		if localErr != nil {
			fmt.Fprintf(stderr, "error loading local config: %v\n", localErr)
			return 1
		}
		cfg = merged
		if strings.TrimSpace(*companyFlag) != "" {
			cfg.Finsql.Company = *companyFlag
		}
		if strings.TrimSpace(*clientFlag) != "" {
			cfg.Finsql.ClientPath = *clientFlag
		}
		if *runnerCodeunitFlag != 0 {
			cfg.Finsql.TestRunnerCodeunit = *runnerCodeunitFlag
		}
		if *languageIDFlag != 0 {
			cfg.Finsql.TestLanguage = *languageIDFlag
		}
	}

	gitBase := strings.TrimSpace(*gitBaseFlag)
	requestedBase := gitBase
	if requestedBase == "" {
		requestedBase = cfg.NavSync.EffectiveBaseRef()
	}
	baseRef := requestedBase
	branch := ""
	var changedPaths map[string]bool

	ctx := context.Background()
	if *changedFlag || gitBase != "" {
		repoRoot := rootAbs
		if rr, rerr := gitdiff.RepoRoot(rootAbs); rerr == nil {
			repoRoot = rr
		}
		selection, serr := navsync.SelectForCheck(ctx, repoRoot, cfg, navsync.Base{Ref: requestedBase, Auto: requestedBase == ""})
		if serr != nil {
			if *changedFlag {
				fmt.Fprintf(stderr, "error: --changed: %v\n", serr)
				return 1
			}
			// Graceful degradation: --git-base without --changed only annotates
			// changedInBranch, so a Git failure must not break the command.
		} else {
			identityRoot := repoRoot
			if id, ierr := gitdiff.ReadNavIdentity(ctx, repoRoot, requestedBase); ierr == nil {
				branch = id.Branch
				if id.BaseRef != "" {
					baseRef = id.BaseRef
				}
				if id.Root != "" {
					identityRoot = id.Root
				}
			}
			changedPaths = changedPathsFor(rootAbs, identityRoot, selection.Paths)
		}
	}

	idx := testscenarios.NewIndex(nil, cfg.FileNaming)
	if err := idx.ScanDir(ctx, rootAbs); err != nil {
		fmt.Fprintf(stderr, "error scanning directory %q: %v\n", root, err)
		return 1
	}

	res, err := idx.Query(testscenarios.Query{
		SelectedTags:    tags,
		CodeunitFilter:  *codeunitFlag,
		TextQuery:       *queryFlag,
		ChangedOnly:     *changedFlag,
		ChangedPaths:    changedPaths,
		Format:          strings.TrimSpace(*docFormatFlag),
		IncludeUntagged: *includeUntaggedFlag,
	})
	if err != nil {
		fmt.Fprintf(stderr, "error: invalid --codeunit filter: %v\n", err)
		return 2
	}
	if res.Tests == nil {
		res.Tests = []testscenarios.TestScenario{}
	}
	if res.TagCloud == nil {
		res.TagCloud = []testscenarios.TagCount{}
	}
	if res.Formats == nil {
		res.Formats = []string{}
	}

	codeunitFilter := buildTestScenariosCodeunitFilter(res.Tests)

	var runResult *navtest.RunResult
	if *runFlag {
		if len(res.Tests) == 0 {
			fmt.Fprintln(stderr, "error: no tests matched the filter to run")
			return 2
		}
		targets := make([]navtest.TestTarget, 0, len(res.Tests))
		for _, t := range res.Tests {
			targets = append(targets, navtest.TestTarget{
				CodeunitID:    t.CodeunitID,
				CodeunitName:  t.CodeunitName,
				MethodName:    t.MethodName,
				Path:          t.Path,
				MethodLine:    t.MethodLine,
				ScenarioID:    t.ScenarioID,
				ScenarioTitle: t.ScenarioTitle,
			})
		}
		timeout := time.Duration(*timeoutFlag) * time.Second
		result, runErr := newNavTestRunner().Run(ctx, navtest.RunRequest{
			Config:  cfg.Finsql,
			Targets: targets,
			Timeout: timeout,
		})
		if runErr != nil {
			fmt.Fprintf(stderr, "error: %v\n", runErr)
			return 1
		}
		if result.Results == nil {
			result.Results = []navtest.TestOutcome{}
		}
		if result.CodeunitIDs == nil {
			result.CodeunitIDs = []int{}
		}
		runResult = &result
	}

	if outFormat == "json" {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		enc.SetEscapeHTML(false)
		out := testScenariosCLIOutput{
			Root:           rootAbs,
			Branch:         branch,
			BaseRef:        baseRef,
			CodeunitFilter: codeunitFilter,
			Tests:          res.Tests,
			TagCloud:       res.TagCloud,
			Formats:        res.Formats,
			Stats:          res.Stats,
			Run:            runResult,
		}
		if err := enc.Encode(out); err != nil {
			fmt.Fprintf(stderr, "error writing json output: %v\n", err)
			return 1
		}
		if runResult != nil && !runResult.OK {
			return 1
		}
		return 0
	}

	if *idFilterFlag && runResult == nil {
		if codeunitFilter != "" {
			fmt.Fprintln(stdout, codeunitFilter)
		}
		return 0
	}
	writeTestScenariosText(stdout, res, codeunitFilter, *tagsOnlyFlag)
	if runResult != nil {
		writeNavTestRunText(stdout, *runResult)
		if !runResult.OK {
			return 1
		}
	}
	return 0
}
