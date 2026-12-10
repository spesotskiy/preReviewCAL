package cli

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"

	"prereviewcal/internal/config"
	"prereviewcal/internal/gitdiff"
	"prereviewcal/internal/objectfile"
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
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "Flags:")
	fmt.Fprintln(w, "  --config <path>             Path to .prereviewcal.json configuration file")
	fmt.Fprintln(w, "  --diff                      Print unified diff (with 'fix', dry-run without writing files)")
	fmt.Fprintln(w, "  --symbols-dir <dir>         Directory with NAV object .txt files (schemas for WITH/CAL005);")
	fmt.Fprintln(w, "                              REQUIRED when rule CAL005 is enabled (or set \"symbolsDir\" in config)")
	fmt.Fprintln(w, "  --verbose                   Print all applied fixes in addition to warnings")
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
}

func runCommand(cmd string, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	fs.SetOutput(stderr)

	configPath := fs.String("config", "", "path to config JSON")
	showDiff := fs.Bool("diff", false, "print unified diff")
	symbolsDir := fs.String("symbols-dir", "", "directory containing NAV table .txt files")
	verbose := fs.Bool("verbose", false, "print all fixed diagnostics")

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

	cfg, err := loadConfig(*configPath, configSearchDir)
	if err != nil {
		fmt.Fprintf(stderr, "error loading config: %v\n", err)
		return 2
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
	if info, statErr := os.Stat(symDir); symDir != "" && (statErr != nil || !info.IsDir()) {
		fmt.Fprintf(stderr, "error: --symbols-dir %q is not a directory\n", symDir)
		return 2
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
			targets:     targets,
		}, stdout, stderr)
	}

	return runFullFileMode(cmd, cfg, symDir, *showDiff, *verbose, targets, stdout, stderr)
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
	targets     []string
}

func runGitDiffMode(cmd string, cfg *config.Config, p gitRunParams, stdout, stderr io.Writer) int {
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

	readStagedBlob := cmd == "check" && opts.Mode == gitdiff.ModeStaged
	targetFiles, root, err := gitdiff.CollectTargets(opts, p.targets, readStagedBlob)
	if err != nil {
		fmt.Fprintf(stderr, "git diff error: %v\n", err)
		return 2
	}
	if len(targetFiles) == 0 {
		return 0
	}

	ws := objectfile.NewWorkspaceIndex(p.symbolsDir, cfg.FileNaming)

	// CAL040: build the cross-file object-ID uniqueness plan. The priority-ref
	// tree (or, without it, the repo files excluding diff-changed ones) is
	// immutable; duplicate IDs among incoming changed files are renumbered.
	var plan *uniqueness.Plan
	conflictCount := 0
	if cfg.IsRuleEnabled(config.RuleNumericIDUniqueness) {
		priorityRef := p.priorityRef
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
				fmt.Fprintf(stderr, "warning: uniqueness priority ref %q unavailable: %v\n", priorityRef, err)
			} else {
				baseline = bl
			}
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
		plan = uniqueness.BuildPlan(cfg, baseline, incoming)
		for _, c := range plan.Conflicts {
			fmt.Fprintf(stdout, "%s: line %d: [CAL040] (error) %s\n", c.RelPath, c.Line, c.Message)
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
		res, err := rules.ProcessDiffWithUniqueness(tf.Base, tf.Current, cfg, ws, renum)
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

	changedCount := 0
	warningCount := 0
	errorCount := 0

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
				fmt.Fprintf(stdout, "%s: %s\n", tf.RelPath, d.String())
			} else if d.Severity == rules.SeverityWarning || p.verbose || cmd == "check" || d.Rule == config.RuleNumericIDUniqueness {
				// Fixed warnings (and CAL040 renumbers, which also rename files)
				// stay visible without --verbose but do not affect the exit code.
				fmt.Fprintf(stdout, "%s: %s\n", tf.RelPath, d.String())
			}
		}

		if res.Changed {
			changedCount++
			if p.showDiff {
				fmt.Fprint(stdout, o.diffText)
			}
			if cmd == "fix" && !p.showDiff {
				outPath := tf.DiskPath
				if renum != nil && renum.NewFileName != "" {
					outPath = filepath.Join(filepath.Dir(tf.DiskPath), renum.NewFileName)
				}
				if err := os.WriteFile(outPath, res.Output, 0o644); err != nil {
					fmt.Fprintf(stderr, "%s: write error: %v\n", tf.RelPath, err)
					errorCount++
					continue
				}
				if outPath != tf.DiskPath {
					if err := os.Remove(tf.DiskPath); err != nil {
						fmt.Fprintf(stderr, "%s: remove after CAL040 rename: %v\n", tf.RelPath, err)
					} else {
						fmt.Fprintf(stdout, "renamed %s -> %s\n", tf.RelPath, filepath.ToSlash(filepath.Base(outPath)))
					}
				}
				fmt.Fprintf(stdout, "fixed %s\n", filepath.ToSlash(outPath))
			} else if cmd == "check" && !p.showDiff {
				if renum != nil {
					fmt.Fprintf(stdout, "needs fix: %s (CAL040: renumber to %d, rename to %s)\n", tf.RelPath, renum.NewID, renum.NewFileName)
				} else {
					fmt.Fprintf(stdout, "needs fix: %s\n", tf.RelPath)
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

func runFullFileMode(cmd string, cfg *config.Config, symbolsDir string, showDiff, verbose bool, targets []string, stdout, stderr io.Writer) int {
	files, err := collectTxtFiles(targets)
	if err != nil {
		fmt.Fprintf(stderr, "error scanning targets: %v\n", err)
		return 2
	}
	if len(files) == 0 {
		fmt.Fprintln(stderr, "no .txt files found")
		return 0
	}

	ws := objectfile.NewWorkspaceIndex(symbolsDir, cfg.FileNaming)

	type fileOutcome struct {
		res      *rules.Result
		diffText string
		readErr  error
		parseErr error
	}
	outcomes := make([]fileOutcome, len(files))
	processParallel(len(files), func(i int) {
		path := files[i]
		data, err := os.ReadFile(path)
		if err != nil {
			outcomes[i] = fileOutcome{readErr: err}
			return
		}
		res, err := rules.Process(data, cfg, ws)
		if err != nil {
			outcomes[i] = fileOutcome{parseErr: err}
			return
		}
		var diffText string
		if res.Changed {
			if showDiff {
				diffText = UnifiedDiff(path, data, res.Output)
			}
			if cmd != "fix" || showDiff {
				res.Output = nil
			}
		} else {
			res.Output = nil
		}
		outcomes[i] = fileOutcome{res: res, diffText: diffText}
	})

	changedCount := 0
	warningCount := 0
	errorCount := 0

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

		for _, d := range res.Diagnostics {
			if !d.Fixed {
				warningCount++
				fmt.Fprintf(stdout, "%s: %s\n", path, d.String())
			} else if d.Severity == rules.SeverityWarning || verbose || d.Rule == config.RuleNumericIDUniqueness {
				// Fixed warnings (and CAL040 renumbers) stay visible without --verbose
				// but do not affect the exit code.
				fmt.Fprintf(stdout, "%s: %s\n", path, d.String())
			}
		}

		if res.Changed {
			changedCount++
			if showDiff {
				fmt.Fprint(stdout, o.diffText)
			}
			if cmd == "fix" && !showDiff {
				if err := os.WriteFile(path, res.Output, 0o644); err != nil {
					fmt.Fprintf(stderr, "%s: write error: %v\n", path, err)
					errorCount++
					continue
				}
				fmt.Fprintf(stdout, "fixed %s\n", path)
			} else if cmd == "check" && !showDiff {
				fmt.Fprintf(stdout, "needs fix: %s\n", path)
			}
		}
	}

	if errorCount > 0 {
		return 2
	}
	if cmd == "check" && (changedCount > 0 || warningCount > 0) {
		return 1
	}
	return 0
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

func loadConfig(explicit string, firstTarget string) (*config.Config, error) {
	if explicit != "" {
		cfg, err := config.Load(explicit)
		if err != nil {
			return nil, err
		}
		resolveSymbolsDir(cfg, filepath.Dir(explicit))
		return cfg, nil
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
					return nil, err
				}
				resolveSymbolsDir(cfg, dir)
				return cfg, nil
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
			return nil, err
		}
		resolveSymbolsDir(cfg, ".")
		return cfg, nil
	}
	return config.Default(), nil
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
