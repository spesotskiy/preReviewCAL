package cli

import (
	"bytes"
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
	"prereviewcal/internal/objectfile"
	"prereviewcal/internal/report"
	"prereviewcal/internal/rules"
	"prereviewcal/internal/uniqueness"
)

// Run executes the CLI with the given arguments and returns a process exit code.
func Run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printUsage(stderr)
		return 2
	}

	cmd := args[0]
	switch cmd {
	case "fix", "check":
		return runCommand(cmd, args[1:], stdout, stderr)
	case "gitlab-review":
		return runGitLabReview(args[1:], stdout, stderr)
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
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "Flags:")
	fmt.Fprintln(w, "  --config <path>             Path to .prereviewcal.json configuration file")
	fmt.Fprintln(w, "  --diff                      Print unified diff (with 'fix', dry-run without writing files)")
	fmt.Fprintln(w, "  --format <fmt>              Output format for 'check': text (default), json, codequality")
	fmt.Fprintln(w, "  --output <path>             Write 'check' output to file instead of stdout")
	fmt.Fprintln(w, "  --symbols-dir <dir>         Directory with NAV object .txt files (schemas for WITH/CAL005);")
	fmt.Fprintln(w, "                              REQUIRED when rule CAL005 is enabled (or set \"symbolsDir\" in config)")
	fmt.Fprintln(w, "  --verbose                   Print all applied fixes in addition to warnings")
	fmt.Fprintln(w, "  --language <lang>           Output language for terminal reports and GitLab comments: rus (default), enu")
	fmt.Fprintln(w, "  --only <codes>              Comma-separated rule codes to run exclusively (e.g. CAL001,CAL032)")
	fmt.Fprintln(w, "  --skip <codes>              Comma-separated rule codes to skip (e.g. CAL005,CAL010)")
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
}

func runCommand(cmd string, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	fs.SetOutput(stderr)

	configPath := fs.String("config", "", "path to config JSON")
	showDiff := fs.Bool("diff", false, "print unified diff")
	formatFlag := fs.String("format", "text", "output format for 'check': text, json, codequality")
	outputPath := fs.String("output", "", "write 'check' output to file instead of stdout")
	symbolsDir := fs.String("symbols-dir", "", "directory containing NAV table .txt files")
	verbose := fs.Bool("verbose", false, "print all fixed diagnostics")
	langFlag := fs.String("language", "", "output language: rus (default) or enu")
	onlyRules := fs.String("only", "", "comma-separated rule codes to run exclusively (e.g. CAL001,CAL032)")
	skipRules := fs.String("skip", "", "comma-separated rule codes to skip (e.g. CAL005,CAL010)")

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

	cfg, configDir, err := loadConfig(*configPath, configSearchDir)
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
		fmt.Fprintln(stderr, "error: --symbols-dir is required when rule CAL005 (no-with) is enabled: WITH elimination needs trusted table/object schemas. Pass --symbols-dir <dir> with NAV object .txt files (or set \"symbolsDir\" in .prereviewcal.json, or disable CAL005).")
		return 2
	}
	if info, statErr := os.Stat(symDir); symDir != "" && !isGitMode && (statErr != nil || !info.IsDir()) {
		fmt.Fprintf(stderr, "error: --symbols-dir %q is not a directory\n", symDir)
		return 2
	}

	outWriter := stdout
	if *outputPath != "" {
		if cmd != "check" {
			fmt.Fprintln(stderr, "error: --output is only supported with 'check'")
			return 2
		}
		if dir := filepath.Dir(*outputPath); dir != "" && dir != "." {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				fmt.Fprintf(stderr, "error creating output directory: %v\n", err)
				return 2
			}
		}
		f, err := os.Create(*outputPath)
		if err != nil {
			fmt.Fprintf(stderr, "error creating output file %q: %v\n", *outputPath, err)
			return 2
		}
		defer f.Close()
		outWriter = f
	}

	if isGitMode {
		return runGitDiffMode(cmd, cfg, gitRunParams{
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
		}, outWriter, stderr)
	}

	return runFullFileMode(cmd, cfg, configDir, symDir, *showDiff, *verbose, outFormat, targets, outWriter, stderr)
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
	if structured {
		rep, errCount, conflictCount, changedCount, warningCount := collectGitDiffReport(cfg, p, stderr)
		if errCount > 0 {
			return 2
		}
		if err := emitStructuredReport(stdout, p.format, rep); err != nil {
			fmt.Fprintf(stderr, "error writing %s report: %v\n", p.format, err)
			return 2
		}
		if conflictCount > 0 || changedCount > 0 || warningCount > 0 {
			return 1
		}
		return 0
	}

	opts := resolveGitDiffOptions(p)
	lang := cfg.LanguageValue()
	diagnostics := stdout
	if p.showDiff {
		diagnostics = stderr
	}

	targetFiles, root, snapshot, err := gitdiff.CollectTargets(opts, p.targets, cmd == "fix" && !p.showDiff)
	if err != nil {
		fmt.Fprintf(stderr, "git diff error: %v\n", err)
		return 2
	}
	if len(targetFiles) == 0 {
		return 0
	}
	if cmd == "fix" && !p.showDiff && opts.Mode == gitdiff.ModeStaged {
		if err := gitdiff.ValidateStagedWorktree(root, targetFiles); err != nil {
			fmt.Fprintf(stderr, "staged fix preflight failed: %v\n", err)
			return 2
		}
	}

	ws, err := prepareGitWorkspace(cfg, root, p.symbolsDir, opts.Mode, snapshot, targetFiles)
	if err != nil {
		fmt.Fprintf(stderr, "error preparing schema snapshot: %v\n", err)
		return 2
	}

	// CAL040: build the cross-file object-ID uniqueness plan. The priority-ref
	// tree (or, without it, the repo files excluding diff-changed ones) is
	// immutable; duplicate IDs among incoming changed files are renumbered.
	var plan *uniqueness.Plan
	conflictCount := 0
	if cfg.IsRuleEnabled(config.RuleNumericIDUniqueness) {
		var planErr error
		plan, planErr = buildUniquenessPlan(cfg, root, p.priorityRef, snapshot, opts.Mode, targetFiles)
		if planErr != nil {
			fmt.Fprintf(stderr, "error building CAL040 uniqueness baseline: %v\n", planErr)
			return 2
		}
		for _, c := range plan.Conflicts {
			fmt.Fprintf(diagnostics, "%s: %s\n", c.RelPath,
				i18n.Format(lang, i18n.UICLIDiagLine, c.Line, config.RuleNumericIDUniqueness,
					i18n.Format(lang, i18n.UICLIStatusError), c.LocalizedMessage(lang)))
			conflictCount++
		}
	}

	type diffOutcome struct {
		renum    *uniqueness.Action
		res      *rules.Result
		diffText string
		err      error
	}
	outcomes := make([]diffOutcome, len(targetFiles))
	processParallel(len(targetFiles), func(i int) {
		tf := targetFiles[i]
		renum := plan.ActionFor(tf.RelPath)
		res, err := rules.ProcessDiffWithOptions(tf.Base, tf.Current, cfg, ws, rules.ProcessOptions{FilePath: tf.RelPath, Renumber: renum})
		var diffText string
		if err == nil && res.Changed {
			if p.showDiff {
				diffText = UnifiedDiff(tf.RelPath, tf.Current, res.Output)
			}
			if cmd != "fix" || p.showDiff {
				res.Output = nil
			}
		}
		outcomes[i] = diffOutcome{renum: renum, res: res, diffText: diffText, err: err}
	})
	if cmd == "fix" && !p.showDiff && opts.Mode == gitdiff.ModeStaged {
		if err := gitdiff.ValidateStagedWorktree(root, targetFiles); err != nil {
			fmt.Fprintf(stderr, "staged fix preflight failed: %v\n", err)
			return 2
		}
	}

	changedCount := 0
	warningCount := 0
	errorCount := 0

	applied := cmd == "fix" && !p.showDiff
	formatDiag := func(d rules.Diagnostic) string {
		if applied {
			return d.Format(lang)
		}
		return d.FormatProblem(lang)
	}

	for i, tf := range targetFiles {
		o := outcomes[i]
		renum := o.renum
		if o.err != nil {
			fmt.Fprintf(stderr, "%s: parse error: %v\n", tf.RelPath, o.err)
			errorCount++
			continue
		}
		res := o.res

		for _, d := range res.Diagnostics {
			if !d.Fixed {
				warningCount++
				fmt.Fprintf(diagnostics, "%s: %s\n", tf.RelPath, formatDiag(d))
			} else if d.Severity == rules.SeverityWarning || p.verbose || cmd == "check" || d.Rule == config.RuleNumericIDUniqueness {
				// Fixed warnings (and CAL040 renumbers, which also rename files)
				// stay visible without --verbose but do not affect the exit code.
				fmt.Fprintf(diagnostics, "%s: %s\n", tf.RelPath, formatDiag(d))
			}
		}

		if res.Changed {
			changedCount++
			if p.showDiff {
				fmt.Fprint(stdout, o.diffText)
			}
			if cmd == "fix" && !p.showDiff {
				if opts.Mode == gitdiff.ModeStaged {
					current, err := os.ReadFile(tf.DiskPath)
					if err != nil || !bytes.Equal(current, tf.Worktree) {
						if err == nil {
							err = fmt.Errorf("working file changed while preparing staged fix")
						}
						fmt.Fprintf(stderr, "%s: write error: %v (no write performed)\n", tf.RelPath, err)
						errorCount++
						continue
					}
				}
				outPath := tf.DiskPath
				if renum != nil && renum.NewFileName != "" {
					outPath = filepath.Join(filepath.Dir(tf.DiskPath), renum.NewFileName)
				}
				output := res.Output
				if opts.Mode == gitdiff.ModeStaged && strings.EqualFold(cfg.LineEnding, "preserve") {
					output = preserveWorktreeEOL(output, tf.Current, tf.Worktree)
				}
				if err := writeFileSafely(outPath, output, outPath == tf.DiskPath); err != nil {
					fmt.Fprintf(stderr, "%s: write error: %v\n", tf.RelPath, err)
					errorCount++
					continue
				}
				if outPath != tf.DiskPath {
					if opts.Mode == gitdiff.ModeStaged {
						current, readErr := os.ReadFile(tf.DiskPath)
						if readErr != nil || !bytes.Equal(current, tf.Worktree) {
							if readErr == nil {
								readErr = fmt.Errorf("working file changed before CAL040 source removal")
							}
							fmt.Fprintf(stderr, "%s: remove after CAL040 rename: %v\n", tf.RelPath, readErr)
							if rollbackErr := os.Remove(outPath); rollbackErr != nil {
								fmt.Fprintf(stderr, "%s: rollback new CAL040 destination %s: %v\n", tf.RelPath, outPath, rollbackErr)
							}
							errorCount++
							continue
						}
					}
					if err := os.Remove(tf.DiskPath); err != nil {
						fmt.Fprintf(stderr, "%s: remove after CAL040 rename: %v\n", tf.RelPath, err)
						if rollbackErr := os.Remove(outPath); rollbackErr != nil {
							fmt.Fprintf(stderr, "%s: rollback new CAL040 destination %s: %v\n", tf.RelPath, outPath, rollbackErr)
						}
						errorCount++
						continue
					} else {
						fmt.Fprintln(stdout, i18n.Format(lang, i18n.UICLIRenamed, tf.RelPath, filepath.ToSlash(filepath.Base(outPath))))
					}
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
	if conflictCount > 0 {
		return 1
	}
	if cmd == "check" && (changedCount > 0 || warningCount > 0) {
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
		baseline = uniqueness.BaselineFromWorktree(root, cfg.FileNaming, changedSet)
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

func collectGitDiffReport(cfg *config.Config, p gitRunParams, stderr io.Writer) (rep *report.Report, errorCount, conflictCount, changedCount, warningCount int) {
	opts := resolveGitDiffOptions(p)
	targetFiles, root, snapshot, err := gitdiff.CollectTargets(opts, p.targets, false)
	if err != nil {
		fmt.Fprintf(stderr, "git diff error: %v\n", err)
		return nil, 1, 0, 0, 0
	}

	rb := report.NewBuilder(cfg, opts.BaseRef, opts.HeadRef)
	if snapshot.HeadSHA != "" {
		rb.SetSnapshot(snapshot.BaseSHA, snapshot.HeadSHA)
	}
	if len(targetFiles) == 0 {
		return rb.Build(), 0, 0, 0, 0
	}

	ws, prepErr := prepareGitWorkspace(cfg, root, p.symbolsDir, opts.Mode, snapshot, targetFiles)
	if prepErr != nil {
		fmt.Fprintf(stderr, "error preparing schema snapshot: %v\n", prepErr)
		return nil, 1, 0, 0, 0
	}

	byRelPath := make(map[string][]byte, len(targetFiles))
	for _, tf := range targetFiles {
		byRelPath[strings.ToLower(filepath.ToSlash(tf.RelPath))] = tf.Current
	}

	var plan *uniqueness.Plan
	if cfg.IsRuleEnabled(config.RuleNumericIDUniqueness) {
		var planErr error
		plan, planErr = buildUniquenessPlan(cfg, root, p.priorityRef, snapshot, opts.Mode, targetFiles)
		if planErr != nil {
			fmt.Fprintf(stderr, "error building CAL040 uniqueness baseline: %v\n", planErr)
			return nil, 1, 0, 0, 0
		}
		for _, c := range plan.Conflicts {
			src := byRelPath[strings.ToLower(filepath.ToSlash(c.RelPath))]
			rb.AddConflict(c, src)
			conflictCount++
		}
	}

	type diffOutcome struct {
		renum *uniqueness.Action
		res   *rules.Result
		err   error
	}
	outcomes := make([]diffOutcome, len(targetFiles))
	processParallel(len(targetFiles), func(i int) {
		tf := targetFiles[i]
		renum := plan.ActionFor(tf.RelPath)
		res, err := rules.ProcessDiffWithOptions(tf.Base, tf.Current, cfg, ws, rules.ProcessOptions{FilePath: tf.RelPath, Renumber: renum})
		if err == nil && res != nil {
			res.Output = nil
		}
		outcomes[i] = diffOutcome{renum: renum, res: res, err: err}
	})

	for i, tf := range targetFiles {
		o := outcomes[i]
		if o.err != nil {
			fmt.Fprintf(stderr, "%s: parse error: %v\n", tf.RelPath, o.err)
			errorCount++
			continue
		}
		for _, d := range o.res.Diagnostics {
			if !d.Fixed {
				warningCount++
			}
		}
		if o.res.Changed {
			changedCount++
		}
		rb.AddFile(tf.RelPath, tf.Current, o.res, o.renum)
	}

	return rb.Build(), errorCount, conflictCount, changedCount, warningCount
}

func runFullFileMode(cmd string, cfg *config.Config, configDir, symbolsDir string, showDiff, verbose bool, outFormat string, targets []string, stdout, stderr io.Writer) int {
	structured := outFormat != "" && outFormat != "text"
	lang := cfg.LanguageValue()
	files, err := collectTxtFiles(targets)
	if err != nil {
		fmt.Fprintf(stderr, "error scanning targets: %v\n", err)
		return 2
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
		fmt.Fprintln(stderr, i18n.Format(lang, i18n.UICLINoTxtFiles))
		return 0
	}

	type fileOutcome struct {
		source   []byte
		data     []byte
		res      *rules.Result
		diffText string
		readErr  error
		parseErr error
	}
	outcomes := make([]fileOutcome, len(files))
	for i, path := range files {
		data, err := os.ReadFile(path)
		if err != nil {
			outcomes[i] = fileOutcome{readErr: err}
			continue
		}
		outcomes[i].data = data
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
		head, _ := objectfile.SplitRawLayoutTail(outcomes[i].data)
		if _, parseErr := objectfile.Parse(head); parseErr == nil {
			overlayInputs = append(overlayInputs, outcomes[i].data)
		}
	}
	ws, err := objectfile.PrepareWorkspaceIndex(cfg.FileNaming, overlayInputs, objectfile.SymbolsDirSources(symbolsDir, cfg.FileNaming))
	if err != nil {
		fmt.Fprintf(stderr, "error preparing schema snapshot: %v\n", err)
		return 2
	}
	processParallel(len(files), func(i int) {
		if outcomes[i].readErr != nil {
			return
		}
		path, data := files[i], outcomes[i].data
		res, err := rules.ProcessWithOptions(data, cfg, ws, rules.ProcessOptions{FilePath: resolveMatchPath(path, configDir)})
		if err != nil {
			outcomes[i].parseErr = err
			return
		}
		var diffText string
		if res.Changed {
			if showDiff && !structured {
				diffText = UnifiedDiff(relativePatchPath(path, configDir), data, res.Output)
			}
			if cmd != "fix" || showDiff || structured {
				res.Output = nil
			}
		} else {
			res.Output = nil
		}
		var src []byte
		if structured {
			src = data
		}
		outcomes[i].source, outcomes[i].res, outcomes[i].diffText = src, res, diffText
	})

	changedCount := 0
	warningCount := 0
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
	formatDiag := func(d rules.Diagnostic) string {
		if applied {
			return d.Format(lang)
		}
		return d.FormatProblem(lang)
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

		if structured {
			for _, d := range res.Diagnostics {
				if !d.Fixed {
					warningCount++
				}
			}
			if res.Changed {
				changedCount++
			}
			rb.AddFile(path, o.source, res, nil)
			continue
		}

		for _, d := range res.Diagnostics {
			if !d.Fixed {
				warningCount++
				fmt.Fprintf(diagnostics, "%s: %s\n", path, formatDiag(d))
			} else if d.Severity == rules.SeverityWarning || verbose || cmd == "check" || d.Rule == config.RuleNumericIDUniqueness {
				// Fixed warnings (and CAL040 renumbers) stay visible without --verbose
				// but do not affect the exit code.
				fmt.Fprintf(diagnostics, "%s: %s\n", path, formatDiag(d))
			}
		}

		if res.Changed {
			changedCount++
			if showDiff {
				fmt.Fprint(stdout, o.diffText)
			}
			if cmd == "fix" && !showDiff {
				if err := writeFileSafely(path, res.Output, true); err != nil {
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
	if cmd == "check" && (changedCount > 0 || warningCount > 0) {
		return 1
	}
	return 0
}

func relativePatchPath(path, configDir string) string {
	display := resolveMatchPath(path, configDir)
	if filepath.IsAbs(display) {
		if cwd, err := os.Getwd(); err == nil {
			if rel, err := filepath.Rel(cwd, display); err == nil {
				display = rel
			}
		}
	}
	return filepath.ToSlash(display)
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
	if explicit != "" {
		cfg, err := config.Load(explicit)
		if err != nil {
			return nil, "", err
		}
		dir := configDirFor(explicit)
		resolveSymbolsDir(cfg, dir)
		return cfg, dir, nil
	}
	// Auto-discover .prereviewcal.json from target directory upward, then CWD.
	searchDir := firstTarget
	if info, err := os.Stat(searchDir); err == nil && !info.IsDir() {
		searchDir = filepath.Dir(searchDir)
	}
	if abs, err := filepath.Abs(searchDir); err == nil {
		dir := abs
		for {
			candidate := filepath.Join(dir, ".prereviewcal.json")
			if _, err := os.Stat(candidate); err == nil {
				cfg, err := config.Load(candidate)
				if err != nil {
					return nil, "", err
				}
				resolveSymbolsDir(cfg, dir)
				return cfg, dir, nil
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	if _, err := os.Stat(".prereviewcal.json"); err == nil {
		cfg, err := config.Load(".prereviewcal.json")
		if err != nil {
			return nil, "", err
		}
		dir := configDirFor(".prereviewcal.json")
		resolveSymbolsDir(cfg, dir)
		return cfg, dir, nil
	}
	return config.Default(), "", nil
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
			if rel, err := filepath.Rel(configDir, abs); err == nil && rel != "" && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				return filepath.ToSlash(rel)
			}
		}
	}
	return filepath.ToSlash(filepath.Clean(filePath))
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

func collectTxtFiles(targets []string) ([]string, error) {
	var files []string
	seen := make(map[string]bool)

	for _, t := range targets {
		info, err := os.Stat(t)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			if !seen[t] {
				seen[t] = true
				files = append(files, t)
			}
			continue
		}
		err = filepath.WalkDir(t, func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			if strings.EqualFold(filepath.Ext(d.Name()), ".txt") {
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
