package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	"prereviewcal/internal/config"
	"prereviewcal/internal/gitdiff"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/navmcp"
	"prereviewcal/internal/objectfile"
	"prereviewcal/internal/report"
	"prereviewcal/internal/rules"
	"prereviewcal/internal/uniqueness"
	"prereviewcal/internal/version"
)

// Run executes the CLI with the given arguments and returns a process exit code.
func Run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printUsage(stderr)
		return 2
	}

	cmd := args[0]
	switch cmd {
	case "version", "--version", "-v":
		fmt.Fprintln(stdout, version.String())
		return 0
	case "fix", "check":
		return runCommand(cmd, args[1:], stdout, stderr)
	case "gitlab-review":
		return runGitLabReview(args[1:], stdout, stderr)
	case "lsp":
		return runLSPCommand(args[1:], os.Stdin, stdout, stderr)
	case "zed":
		return runZedCommand(args[1:], stdout, stderr)
	case "finsql":
		return runFinsqlCommand(args[1:], stdout, stderr)
	case "nav":
		return runNavCommand(args[1:], stdout, stderr)
	case "mcp":
		return navmcp.Run(context.Background(), args[1:], os.Stdin, stdout, stderr)
	case "rule-stats":
		return runRuleStatsCommand(args[1:], stdout, stderr)
	case "-h", "--help", "help":
		printUsage(stdout)
		return 0
	default:
		fmt.Fprintf(stderr, "unknown command: %q\n\n", cmd)
		printUsage(stderr)
		return 2
	}
}

func printUsage(w io.Writer) {
	fmt.Fprintln(w, "PreReviewCAL - C/AL (NAV 2017) code cleaner & formatter")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "Usage:")
	fmt.Fprintln(w, "  prereviewcal fix [flags] [file-or-dir ...]")
	fmt.Fprintln(w, "  prereviewcal check [flags] [file-or-dir ...]")
	fmt.Fprintln(w, "  prereviewcal gitlab-review [flags] [file-or-dir ...]")
	fmt.Fprintln(w, "  prereviewcal lsp [flags]")
	fmt.Fprintln(w, "  prereviewcal zed [--write] [project-directory]")
	fmt.Fprintln(w, "  prereviewcal finsql <import|compile|export> [flags] [args ...]")
	fmt.Fprintln(w, "  prereviewcal nav <status|list|diff|plan|apply|operation|history|show-plan> [flags]")
	fmt.Fprintln(w, "  prereviewcal mcp --workspace <root> --config <trusted.json> [--access readOnly|export|write|full] [--allow-overwrite] [--approve-plan <id>]")
	fmt.Fprintln(w, "  prereviewcal rule-stats [flags] (--mr <a.json,b.json> ... | <report-or-dir> ...)")
	fmt.Fprintln(w, "  prereviewcal version (or --version)")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "Flags:")
	fmt.Fprintln(w, "  --config <path>             Path to .prereviewcal.json configuration file")
	fmt.Fprintln(w, "  --diff                      Print unified diff (with 'fix', dry-run without writing files)")
	fmt.Fprintln(w, "  --format <fmt>              Output format for 'check': text (default), json, codequality")
	fmt.Fprintln(w, "  --output <path>             Write 'check' output to file instead of stdout")
	fmt.Fprintln(w, "  --symbols-dir <dir>         Directory with NAV object files matching fileNaming.template (schemas for WITH/CAL005);")
	fmt.Fprintln(w, "                              REQUIRED when rule CAL005 is enabled (or set \"symbolsDir\" in config)")
	fmt.Fprintln(w, "  --verbose                   Print all applied fixes in addition to warnings")
	fmt.Fprintln(w, "  --language <lang>           Output language for terminal reports and GitLab comments: rus (default), enu")
	fmt.Fprintln(w, "  --only <codes>              Comma-separated rule codes to run exclusively (e.g. CAL001,CAL032)")
	fmt.Fprintln(w, "  --skip <codes>              Comma-separated rule codes to skip (e.g. CAL005,CAL010)")
	fmt.Fprintln(w, "  --profile                   Print per-pass pipeline timing summary to stderr ('check', 'fix')")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "Git Diff Scope Flags:")
	fmt.Fprintln(w, "  --staged                    Compare staged changes against HEAD (pre-commit dev mode)")
	fmt.Fprintln(w, "  --git-diff                  Compare working tree against HEAD")
	fmt.Fprintln(w, "  --git-base <ref>            Compare against base ref/commit (e.g. origin/main for pre-review / MR)")
	fmt.Fprintln(w, "  --git-head <ref>            Head ref/commit for CI/CD MR 'check' (with --git-base)")
	fmt.Fprintln(w, "  --priority-ref <ref>        CAL040: git ref with immutable numeric object IDs (e.g. origin/TEST);")
	fmt.Fprintln(w, "                              duplicates in changed files are renumbered + files renamed")
	fmt.Fprintln(w, "  --repo <dir>                Git repository directory (defaults to target path or CWD)")
	fmt.Fprintln(w, "  --max-old-func-lines <N>    Max body lines of modified old function/trigger to refactor as a whole (0 = unlimited)")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "GitLab Review:")
	fmt.Fprintln(w, "  Run 'prereviewcal gitlab-review --help' for GitLab MR review & sync options.")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "NAV Sync:")
	fmt.Fprintln(w, "  Run 'prereviewcal nav --help' for NAV Sync status, plans and saved-plan application.")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "Rule Stats:")
	fmt.Fprintln(w, "  Run 'prereviewcal rule-stats --help' for MR rule usefulness statistics from check JSON reports.")
}

func runCommand(cmd string, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	fs.SetOutput(stderr)

	configPath := fs.String("config", "", "path to config JSON")
	showDiff := fs.Bool("diff", false, "print unified diff")
	formatFlag := fs.String("format", "text", "output format for 'check': text, json, codequality")
	outputPath := fs.String("output", "", "write 'check' output to file instead of stdout")
	symbolsDir := fs.String("symbols-dir", "", "directory containing NAV object files matching the configured extension")
	verbose := fs.Bool("verbose", false, "print all fixed diagnostics")
	langFlag := fs.String("language", "", "output language: rus (default) or enu")
	onlyRules := fs.String("only", "", "comma-separated rule codes to run exclusively (e.g. CAL001,CAL032)")
	skipRules := fs.String("skip", "", "comma-separated rule codes to skip (e.g. CAL005,CAL010)")
	profileFlag := fs.Bool("profile", false, "print per-pass pipeline timing summary to stderr")

	staged := fs.Bool("staged", false, "compare staged changes against HEAD")
	gitDiffFlag := fs.Bool("git-diff", false, "compare working tree against HEAD")
	gitBase := fs.String("git-base", "", "base git ref/commit for diff mode")
	gitHead := fs.String("git-head", "", "head git ref/commit for CI/CD check mode")
	priorityRef := fs.String("priority-ref", "", "git ref whose numeric object IDs are immutable (CAL040); duplicates in changed files are renumbered (default: current repo files excluding changed ones)")
	repoDir := fs.String("repo", "", "git repository directory")
	maxOldFuncLines := fs.Int("max-old-func-lines", -1, "max body lines of touched old function/trigger to refactor wholly (0 = unlimited)")

	if err := fs.Parse(args); err != nil {
		return 2
	}
	targets := fs.Args()

	outFormat := strings.ToLower(strings.TrimSpace(*formatFlag))
	switch outFormat {
	case "", "text":
		outFormat = "text"
	case "json", "codequality":
		if cmd != "check" {
			fmt.Fprintf(stderr, "error: --format %s is only supported with 'check'\n", outFormat)
			return 2
		}
	default:
		fmt.Fprintf(stderr, "error: unknown --format %q (expected text, json, or codequality)\n", *formatFlag)
		return 2
	}

	isGitMode := *staged || *gitDiffFlag || *gitBase != "" || *gitHead != ""

	if *gitHead != "" && cmd == "fix" {
		fmt.Fprintln(stderr, "error: --git-head can only be used with 'check' (cannot write fixes into a git commit)")
		return 2
	}
	if *maxOldFuncLines < -1 {
		fmt.Fprintf(stderr, "error: --max-old-func-lines must be >= 0, got %d\n", *maxOldFuncLines)
		return 2
	}

	if !isGitMode && len(targets) == 0 {
		fmt.Fprintln(stderr, "error: at least one file or directory path is required (or use --staged / --git-base / --git-diff)")
		printUsage(stderr)
		return 2
	}

	configSearchDir := "."
	if *repoDir != "" {
		configSearchDir = *repoDir
	} else if len(targets) > 0 {
		configSearchDir = targets[0]
	}

	cfg, configDir, configFile, err := loadConfigFile(*configPath, configSearchDir)
	if err != nil {
		fmt.Fprintf(stderr, "error loading config: %v\n", err)
		return 2
	}

	// --only / --skip rule filtering must be applied BEFORE the CAL005
	// --symbols-dir requirement below: filtering CAL005 out of the active rule
	// set legitimately removes the symbols-dir requirement for that run.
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
	if *maxOldFuncLines >= 0 {
		cfg.Diff.MaxOldFunctionLines = *maxOldFuncLines
	}

	// Task 1.3: --symbols-dir (or config "symbolsDir") is strictly required when CAL005 is enabled.
	symDir := *symbolsDir
	if symDir == "" {
		symDir = cfg.SymbolsDir
	}
	if cfg.IsRuleEnabled(config.RuleNoWith) && symDir == "" {
		fmt.Fprintf(stderr, "error: --symbols-dir is required when rule CAL005 (no-with) is enabled: WITH elimination needs trusted table/object schemas. Pass --symbols-dir <dir> with NAV object %s files (or set \"symbolsDir\" in .prereviewcal.json, or disable CAL005).\n", cfg.FileNaming.Extension())
		return 2
	}
	if info, statErr := os.Stat(symDir); symDir != "" && !isGitMode && (statErr != nil || !info.IsDir()) {
		fmt.Fprintf(stderr, "error: --symbols-dir %q is not a directory\n", symDir)
		return 2
	}

	outWriter := stdout
	var out *checkOutput
	if *outputPath != "" {
		if cmd != "check" {
			fmt.Fprintln(stderr, "error: --output is only supported with 'check'")
			return 2
		}
		out, err = newCheckOutput(*outputPath)
		if err != nil {
			fmt.Fprintf(stderr, "error: --output %q: %v\n", *outputPath, err)
			return 2
		}
		if err := out.protect(configFile); err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 2
		}
		if err := out.protectSymbols(symDir, cfg.FileNaming); err != nil {
			fmt.Fprintln(stderr, err)
			return 2
		}
		outWriter = out
	}

	var code int
	if isGitMode {
		code = runGitDiffMode(cmd, cfg, gitRunParams{
			staged:      *staged,
			gitBase:     *gitBase,
			gitHead:     *gitHead,
			priorityRef: *priorityRef,
			repoDir:     *repoDir,
			symbolsDir:  symDir,
			showDiff:    *showDiff,
			verbose:     *verbose,
			format:      outFormat,
			targets:     targets,
			output:      out,
			profile:     *profileFlag,
		}, outWriter, stderr)
	} else {
		code = runFullFileMode(cmd, cfg, configDir, symDir, *showDiff, *verbose, outFormat, targets, outWriter, stderr, out, *profileFlag)
	}
	if out != nil {
		return out.finish(code, stderr)
	}
	return code
}

type gitRunParams struct {
	staged      bool
	gitBase     string
	gitHead     string
	priorityRef string
	repoDir     string
	symbolsDir  string
	showDiff    bool
	verbose     bool
	format      string
	targets     []string
	output      *checkOutput
	profile     bool
}

func emitStructuredReport(w io.Writer, format string, rep *report.Report) error {
	switch format {
	case "json":
		return report.WriteJSON(w, rep)
	case "codequality":
		return report.WriteCodeQualityJSON(w, rep)
	default:
		return fmt.Errorf("unsupported report format %q", format)
	}
}

func runGitDiffMode(cmd string, cfg *config.Config, p gitRunParams, stdout, stderr io.Writer) int {
	structured := p.format != "" && p.format != "text"
	applied := cmd == "fix" && !p.showDiff
	analysis, err := analyzeGit(cfg, p, applied, applied || p.showDiff && !structured)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	if p.profile {
		defer analysis.collectProfile().write(stderr, cfg.LanguageValue())
	}
	if p.output != nil {
		for _, tf := range analysis.targets {
			if err := p.output.protect(tf.DiskPath); err != nil {
				fmt.Fprintln(stderr, err)
				return 2
			}
		}
		if err := protectExplicitFileTargets(p.output, p.targets); err != nil {
			fmt.Fprintln(stderr, err)
			return 2
		}
	}
	if structured {
		rep, hasIssues, failed := analysis.buildReport(cfg, stderr)
		if failed {
			return 2
		}
		if err := emitStructuredReport(stdout, p.format, rep); err != nil {
			fmt.Fprintf(stderr, "error writing %s report: %v\n", p.format, err)
			return 2
		}
		if hasIssues {
			return 1
		}
		return 0
	}

	lang := cfg.LanguageValue()
	diagnostics := stdout
	if p.showDiff {
		diagnostics = stderr
	}

	conflicts := analysis.conflicts()
	// Never publish a partial patch or write a subset of a conflicting plan.
	if len(conflicts) != 0 {
		applied = false
	}
	for _, c := range conflicts {
		fmt.Fprintf(diagnostics, "%s: %s\n", c.RelPath,
			i18n.Format(lang, i18n.UICLIDiagLine, c.Line, config.RuleNumericIDUniqueness,
				i18n.Format(lang, i18n.UICLIStatusError), c.LocalizedMessage(lang)))
	}

	hasIssues := false
	errorCount := 0

	for i, tf := range analysis.targets {
		o := analysis.outcomes[i]
		renum := o.renum
		if o.err != nil {
			fmt.Fprintf(stderr, "%s: parse error: %v\n", tf.RelPath, o.err)
			errorCount++
			continue
		}
		res := o.res

		hasIssues = hasIssues || checkHasIssues(res)
		writeFileDiagnostics(diagnostics, tf.RelPath, lang, res, cmd == "check", applied, p.verbose)

		if res.Changed {
			filename := ""
			if renum != nil {
				filename = renum.NewFileName
			}
			if p.showDiff && len(conflicts) == 0 {
				renamedPath, err := renamedObjectPath(tf.RelPath, filename)
				if err != nil {
					fmt.Fprintf(stderr, "%s: %v\n", tf.RelPath, err)
					errorCount++
					continue
				}
				fmt.Fprint(stdout, unifiedDiffPaths(tf.RelPath, renamedPath, tf.Current, res.Output))
			}
			if applied {
				outPath, err := renamedObjectPath(tf.DiskPath, filename)
				if err == nil {
					err = applyGitFix(tf, outPath, res.Output, analysis.opts.Mode == gitdiff.ModeStaged, strings.EqualFold(cfg.LineEnding, "preserve"))
				}
				if err != nil {
					fmt.Fprintf(stderr, "%s: write error: %v\n", tf.RelPath, err)
					errorCount++
					continue
				}
				if outPath != tf.DiskPath {
					fmt.Fprintln(stdout, i18n.Format(lang, i18n.UICLIRenamed, tf.RelPath, filepath.ToSlash(filepath.Base(outPath))))
				}
				fmt.Fprintln(stdout, i18n.Format(lang, i18n.UICLIFixed, filepath.ToSlash(outPath)))
			} else if cmd == "check" && !p.showDiff {
				if renum != nil {
					fmt.Fprintln(stdout, i18n.Format(lang, i18n.UICLINeedsFixCAL040, tf.RelPath, renum.NewID, renum.NewFileName))
				} else {
					fmt.Fprintln(stdout, i18n.Format(lang, i18n.UICLINeedsFix, tf.RelPath))
				}
			}
		}
	}

	if errorCount > 0 {
		return 2
	}
	if len(conflicts) > 0 || cmd == "check" && hasIssues {
		return 1
	}
	return 0
}

func resolveGitDiffOptions(p gitRunParams) gitdiff.Options {
	opts := gitdiff.Options{
		RepoDir: p.repoDir,
		BaseRef: p.gitBase,
		HeadRef: p.gitHead,
	}
	switch {
	case p.gitHead != "":
		opts.Mode = gitdiff.ModeCommitRange
		if opts.BaseRef == "" {
			opts.BaseRef = "HEAD~1"
		}
	case p.staged:
		opts.Mode = gitdiff.ModeStaged
		opts.BaseRef = "HEAD"
	default:
		opts.Mode = gitdiff.ModeWorktree
		if opts.BaseRef == "" {
			opts.BaseRef = "HEAD"
		}
	}
	return opts
}

func buildUniquenessPlan(cfg *config.Config, root, priorityOverride string, snapshot gitdiff.Snapshot, mode gitdiff.Mode, targetFiles []gitdiff.TargetFile) (*uniqueness.Plan, error) {
	priorityRef := priorityOverride
	if priorityRef == "" {
		priorityRef = cfg.Uniqueness.PrioritySource
	}
	changedSet := make(map[string]bool, len(targetFiles))
	for _, tf := range targetFiles {
		changedSet[strings.ToLower(tf.RelPath)] = true
	}
	var baseline []uniqueness.BaselineObject
	if priorityRef != "" {
		bl, err := uniqueness.BaselineFromGitRef(root, priorityRef, cfg.FileNaming)
		if err != nil {
			return nil, fmt.Errorf("uniqueness priority ref %q unavailable: %w", priorityRef, err)
		}
		baseline = bl
	} else if mode == gitdiff.ModeCommitRange && snapshot.HeadSHA != "" {
		bl, err := uniqueness.BaselineFromGitRefExcluding(root, snapshot.HeadSHA, cfg.FileNaming, changedSet)
		if err != nil {
			return nil, fmt.Errorf("uniqueness head snapshot %q unavailable: %w", snapshot.HeadSHA, err)
		}
		baseline = bl
	} else {
		var err error
		baseline, err = uniqueness.BaselineFromWorktree(root, cfg.FileNaming, changedSet)
		if err != nil {
			return nil, err
		}
	}
	var incoming []uniqueness.Incoming
	for _, tf := range targetFiles {
		objType, id, name, ok := objectfile.ParseHeader(tf.Current)
		if !ok {
			continue
		}
		incoming = append(incoming, uniqueness.Incoming{
			RelPath:    tf.RelPath,
			ObjectType: objType,
			ID:         id,
			ObjectName: name,
			IsNew:      len(tf.Base) == 0,
			HeaderLine: 1,
		})
	}
	return uniqueness.BuildPlan(cfg, baseline, incoming), nil
}

func runFullFileMode(cmd string, cfg *config.Config, configDir, symbolsDir string, showDiff, verbose bool, outFormat string, targets []string, stdout, stderr io.Writer, out *checkOutput, collectProfile bool) int {
	structured := outFormat != "" && outFormat != "text"
	lang := cfg.LanguageValue()
	var profile *profileSummary
	if collectProfile {
		profile = newProfileSummary()
		defer profile.write(stderr, lang)
	}
	files, err := collectObjectFiles(targets, cfg.FileNaming)
	if err != nil {
		fmt.Fprintf(stderr, "error scanning targets: %v\n", err)
		return 2
	}
	if out != nil {
		for _, file := range files {
			if err := out.protect(file); err != nil {
				fmt.Fprintln(stderr, err)
				return 2
			}
		}
		if err := protectExplicitFileTargets(out, targets); err != nil {
			fmt.Fprintln(stderr, err)
			return 2
		}
	}
	if len(files) == 0 {
		if structured {
			rb := report.NewBuilder(cfg, "", "")
			if err := emitStructuredReport(stdout, outFormat, rb.Build()); err != nil {
				fmt.Fprintf(stderr, "error writing %s report: %v\n", outFormat, err)
				return 2
			}
			return 0
		}
		fmt.Fprintln(stderr, i18n.Format(lang, i18n.UICLINoObjectFiles, cfg.FileNaming.Extension()))
		return 0
	}

	type fileOutcome struct {
		data      []byte
		res       *rules.Result
		patchPath string
		diffText  string
		readErr   error
		parseErr  error
	}
	outcomes := make([]fileOutcome, len(files))
	patchRoots := make(map[string]string)
	for i, path := range files {
		data, err := os.ReadFile(path)
		if err != nil {
			outcomes[i] = fileOutcome{readErr: err}
			continue
		}
		outcomes[i].data = data
		if showDiff && !structured {
			outcomes[i].patchPath = relativePatchPath(path, configDir, patchRoots)
		}
	}
	overlayOrder := make([]int, 0, len(files))
	for i := range files {
		if outcomes[i].readErr == nil {
			overlayOrder = append(overlayOrder, i)
		}
	}
	sort.SliceStable(overlayOrder, func(i, j int) bool {
		return filepath.ToSlash(files[overlayOrder[i]]) < filepath.ToSlash(files[overlayOrder[j]])
	})
	var overlayInputs [][]byte
	for _, i := range overlayOrder {
		if isSchemaInput(outcomes[i].data) {
			overlayInputs = append(overlayInputs, outcomes[i].data)
		}
	}
	ws, err := prepareDiskWorkspace(cfg.FileNaming, symbolsDir, overlayInputs)
	if err != nil {
		fmt.Fprintf(stderr, "error preparing schema snapshot: %v\n", err)
		return 2
	}
	processParallel(len(files), func(i int) {
		if outcomes[i].readErr != nil {
			return
		}
		path, data := files[i], outcomes[i].data
		res, err := rules.ProcessWithOptions(data, cfg, ws, rules.ProcessOptions{FilePath: resolveMatchPath(path, configDir), CollectProfile: collectProfile})
		if err != nil {
			outcomes[i].parseErr = err
			return
		}
		var diffText string
		if res.Changed {
			if showDiff && !structured {
				diffText = UnifiedDiff(outcomes[i].patchPath, data, res.Output)
			}
			if cmd != "fix" || showDiff || structured {
				res.Output = nil
			}
		} else {
			res.Output = nil
		}
		outcomes[i].res, outcomes[i].diffText = res, diffText
	})
	if profile != nil {
		for _, o := range outcomes {
			if o.res != nil {
				profile.add(o.res.Profile)
			}
		}
	}

	hasIssues := false
	errorCount := 0

	var rb *report.Builder
	if structured {
		rb = report.NewBuilder(cfg, "", "")
	}

	applied := cmd == "fix" && !showDiff
	diagnostics := stdout
	if showDiff && !structured {
		diagnostics = stderr
	}
	for i, path := range files {
		o := outcomes[i]
		if o.readErr != nil {
			fmt.Fprintf(stderr, "%s: read error: %v\n", path, o.readErr)
			errorCount++
			continue
		}
		if o.parseErr != nil {
			fmt.Fprintf(stderr, "%s: parse error: %v\n", path, o.parseErr)
			errorCount++
			continue
		}
		res := o.res
		hasIssues = hasIssues || checkHasIssues(res)

		if structured {
			rb.AddFile(path, o.data, res, nil)
			continue
		}

		writeFileDiagnostics(diagnostics, path, lang, res, cmd == "check", applied, verbose)

		if res.Changed {
			if showDiff {
				fmt.Fprint(stdout, o.diffText)
			}
			if cmd == "fix" && !showDiff {
				err := verifyWorkingFile(path, o.data)
				if err == nil {
					err = writeFileSafely(path, res.Output, true)
				}
				if err != nil {
					fmt.Fprintf(stderr, "%s: write error: %v\n", path, err)
					errorCount++
					continue
				}
				fmt.Fprintln(stdout, i18n.Format(lang, i18n.UICLIFixed, path))
			} else if cmd == "check" && !showDiff {
				fmt.Fprintln(stdout, i18n.Format(lang, i18n.UICLINeedsFix, path))
			}
		}
	}

	if errorCount > 0 {
		return 2
	}
	if structured {
		if err := emitStructuredReport(stdout, outFormat, rb.Build()); err != nil {
			fmt.Fprintf(stderr, "error writing %s report: %v\n", outFormat, err)
			return 2
		}
	}
	if cmd == "check" && hasIssues {
		return 1
	}
	return 0
}

func relativePatchPath(path, configDir string, repoRoots map[string]string) string {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return filepath.Base(path)
	}
	dir := filepath.Dir(absolute)
	root, seen := repoRoots[dir]
	if !seen {
		root, _ = gitdiff.RepoRoot(dir)
		repoRoots[dir] = root
	}
	if display := resolveMatchPath(absolute, root); !filepath.IsAbs(display) {
		return display
	}
	cwd, _ := os.Getwd()
	if display := resolveMatchPath(absolute, cwd); !filepath.IsAbs(display) {
		return display
	}
	if display := resolveMatchPath(absolute, configDir); !filepath.IsAbs(display) {
		return display
	}
	return filepath.Base(absolute)
}

func processParallel(n int, fn func(i int)) {
	if n <= 1 {
		for i := 0; i < n; i++ {
			fn(i)
		}
		return
	}
	workers := runtime.NumCPU()
	if workers > n {
		workers = n
	}
	if workers < 1 {
		workers = 1
	}
	var next atomic.Int64
	var wg sync.WaitGroup
	wg.Add(workers)
	for w := 0; w < workers; w++ {
		go func() {
			defer wg.Done()
			for {
				idx := int(next.Add(1) - 1)
				if idx >= n {
					return
				}
				fn(idx)
			}
		}()
	}
	wg.Wait()
}

func loadConfig(explicit string, firstTarget string) (*config.Config, string, error) {
	cfg, dir, _, err := loadConfigFile(explicit, firstTarget)
	return cfg, dir, err
}

// loadConfigFile is loadConfig that also returns the loaded config file path
// ("" when built-in defaults are used).
func loadConfigFile(explicit string, firstTarget string) (*config.Config, string, string, error) {
	path := explicit
	if path == "" {
		path = projectConfigPath(firstTarget)
	}
	if path == "" {
		if _, err := os.Stat(".prereviewcal.json"); err != nil {
			return config.Default(), "", "", nil
		}
		path = ".prereviewcal.json"
	}
	cfg, err := config.Load(path)
	if err != nil {
		return nil, "", "", err
	}
	dir := configDirFor(path)
	resolveSymbolsDir(cfg, dir)
	return cfg, dir, path, nil
}

// projectConfigPath looks only in the target and its ancestors. Generating
// settings for a different project must never inherit the caller's config.
func projectConfigPath(firstTarget string) string {
	searchDir := firstTarget
	if info, err := os.Stat(searchDir); err == nil && !info.IsDir() {
		searchDir = filepath.Dir(searchDir)
	}
	if abs, err := filepath.Abs(searchDir); err == nil {
		dir := abs
		for {
			candidate := filepath.Join(dir, ".prereviewcal.json")
			if _, err := os.Stat(candidate); err == nil {
				return candidate
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	return ""
}

// configDirFor returns the absolute directory containing a config file path.
func configDirFor(configPath string) string {
	dir := filepath.Dir(configPath)
	if abs, err := filepath.Abs(dir); err == nil {
		return abs
	}
	return dir
}

// resolveMatchPath maps an object file path to the path used for per-file rule
// exclusions. When the config was loaded from a file, paths are made relative
// to that file's directory (so patterns like "(?i)(^|/)TEST/" work no matter
// where the tool is invoked from); paths outside the config tree fall back to a
// cleaned slash path. An empty configDir (built-in defaults) always uses the
// path as given.
func resolveMatchPath(filePath, configDir string) string {
	if configDir != "" {
		if abs, err := filepath.Abs(filePath); err == nil {
			if rel, ok := relWithin(configDir, abs); ok {
				return rel
			}
			// Retry after resolving symlinks and Windows 8.3 short paths (e.g. RUNNER~1).
			if canonBase, err := filepath.EvalSymlinks(configDir); err == nil {
				if canonTarget, err := filepath.EvalSymlinks(abs); err == nil {
					if rel, ok := relWithin(canonBase, canonTarget); ok {
						return rel
					}
				}
			}
		}
	}
	return filepath.ToSlash(filepath.Clean(filePath))
}

func relWithin(base, target string) (string, bool) {
	rel, err := filepath.Rel(base, target)
	if err != nil || rel == "" || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return filepath.ToSlash(rel), true
}

// resolveSymbolsDir makes a relative "symbolsDir" config value absolute against
// the directory of the config file that defined it (review fix item 6).
func resolveSymbolsDir(cfg *config.Config, baseDir string) {
	if cfg == nil || cfg.SymbolsDir == "" || filepath.IsAbs(cfg.SymbolsDir) {
		return
	}
	if abs, err := filepath.Abs(filepath.Join(baseDir, cfg.SymbolsDir)); err == nil {
		cfg.SymbolsDir = abs
	}
}

func collectObjectFiles(targets []string, naming config.FileNamingConfig) ([]string, error) {
	var files []string
	seen := make(map[string]bool)

	for _, t := range targets {
		info, err := os.Stat(t)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			if naming.IsObjectFile(t) && !seen[t] {
				seen[t] = true
				files = append(files, t)
			}
			continue
		}
		err = filepath.WalkDir(t, func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			if naming.IsObjectFile(d.Name()) {
				if !seen[path] {
					seen[path] = true
					files = append(files, path)
				}
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return files, nil
}

// protectExplicitFileTargets keeps an explicit file target safe from --output
// even when its extension is not selected for analysis.
func protectExplicitFileTargets(out *checkOutput, targets []string) error {
	for _, target := range targets {
		if info, err := os.Stat(target); err == nil && !info.IsDir() {
			if err := out.protect(target); err != nil {
				return err
			}
		}
	}
	return nil
}
