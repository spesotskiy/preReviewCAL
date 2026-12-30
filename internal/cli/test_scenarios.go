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

	"ripside/internal/config"
	"ripside/internal/gitdiff"
	"ripside/internal/navsync"
	"ripside/internal/testscenarios"
)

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

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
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
		}
		if err := enc.Encode(out); err != nil {
			fmt.Fprintf(stderr, "error writing json output: %v\n", err)
			return 1
		}
		return 0
	}

	if *idFilterFlag {
		if codeunitFilter != "" {
			fmt.Fprintln(stdout, codeunitFilter)
		}
		return 0
	}
	writeTestScenariosText(stdout, res, codeunitFilter, *tagsOnlyFlag)
	return 0
}
