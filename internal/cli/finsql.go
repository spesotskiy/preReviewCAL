package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"prereviewcal/internal/config"
	"prereviewcal/internal/finsql"
	"prereviewcal/internal/navlock"
	"prereviewcal/internal/navsync"
)

// runFinsqlCommand implements `prereviewcal finsql import|compile|export`.
// It is kept in its own file so cli.go can wire the subcommand separately.
func runFinsqlCommand(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printFinsqlUsage(stderr)
		return 2
	}
	sub := args[0]
	switch sub {
	case "-h", "--help", "help":
		printFinsqlUsage(stdout)
		return 0
	case "import", "compile", "export":
	default:
		fmt.Fprintf(stderr, "unknown finsql command: %q\n\n", sub)
		printFinsqlUsage(stderr)
		return 2
	}

	subArgs := args[1:]
	for _, a := range subArgs {
		if a == "-h" || a == "--help" {
			printFinsqlUsage(stdout)
			return 0
		}
	}

	fs := flag.NewFlagSet("finsql "+sub, flag.ContinueOnError)
	fs.SetOutput(stderr)
	configPath := fs.String("config", "", "path to .prereviewcal.json")
	filterFlag := fs.String("filter", "", "NAV object filter (export: e.g. Type=Codeunit;ID=50100)")
	outDir := fs.String("out-dir", ".", "output directory for exported object files")
	timeoutSeconds := fs.Int("timeout", 0, "operation timeout in seconds (0 = config/default)")
	finsqlPath := fs.String("finsql-path", "", "path to finsql.exe (overrides finsql.path; PREREVIEWCAL_FINSQL overrides both)")
	langFlag := fs.String("language", "", "language for dateFormat defaults: rus or enu")
	if err := fs.Parse(subArgs); err != nil {
		if err == flag.ErrHelp {
			printFinsqlUsage(stdout)
			return 0
		}
		return 2
	}
	positional := fs.Args()

	if *timeoutSeconds < 0 {
		fmt.Fprintf(stderr, "error: --timeout must be >= 0, got %d\n", *timeoutSeconds)
		return 2
	}
	if sub == "import" || sub == "compile" {
		if len(positional) == 0 {
			fmt.Fprintf(stderr, "error: finsql %s requires at least one object file\n", sub)
			return 2
		}
	} else if sub == "export" {
		if *filterFlag == "" && len(positional) == 0 {
			fmt.Fprintln(stderr, "error: finsql export requires a filter (--filter or positional argument, e.g. Type=Codeunit;ID=50100)")
			return 2
		}
	}

	searchDir := "."
	if sub == "import" || sub == "compile" {
		searchDir = positional[0]
	} else if *outDir != "" {
		searchDir = *outDir
	}
	rootCfg, finCfg, baseDir, err := loadFinsqlCLIConfig(*configPath, searchDir)
	if err != nil {
		fmt.Fprintf(stderr, "error loading config: %v\n", err)
		return 2
	}
	if sub == "import" || sub == "compile" {
		// Validate the entire batch before the first database operation.
		for _, file := range positional {
			if !rootCfg.FileNaming.IsObjectFile(file) {
				fmt.Fprintf(stderr, "error: %s: expected %s from fileNaming.template\n", file, rootCfg.FileNaming.Extension())
				return 2
			}
		}
	}
	if *finsqlPath != "" {
		finCfg.Path = *finsqlPath
	}
	if *timeoutSeconds > 0 {
		finCfg.TimeoutSeconds = *timeoutSeconds
	}
	lang := rootCfg.LanguageValue()
	if *langFlag != "" {
		norm, ok := config.NormalizeLanguage(*langFlag)
		if !ok {
			fmt.Fprintf(stderr, "error: --language must be %q or %q, got %q\n", config.LanguageRUS, config.LanguageENU, *langFlag)
			return 2
		}
		lang = norm
	}
	if err := finCfg.Validate(); err != nil {
		fmt.Fprintf(stderr, "error loading finsql config: %v\n", err)
		return 2
	}

	ctx := context.Background()
	// Acquire the NAV locks once for the whole command so a multi-file batch
	// and all finsql invocations inside it are protected as one operation.
	worktree := baseDir
	if sub == "export" {
		worktree = *outDir
		if strings.TrimSpace(worktree) == "" {
			worktree = "."
		}
	}
	release, err := navlock.Acquire(ctx, navlock.Profile(finCfg, rootCfg.NavSync), worktree)
	if err != nil {
		fmt.Fprintf(stderr, "error acquiring finsql lock: %v\n", err)
		return 2
	}
	defer release()

	resultDir := filepath.Join(baseDir, ".prereviewcal", "compile")
	runner := finsql.NewRunner(finCfg,
		finsql.WithLanguage(lang),
		finsql.WithResultDir(resultDir),
	)

	switch sub {
	case "import", "compile":
		exitCode := 0
		for _, file := range positional {
			var res finsql.Result
			var runErr error
			if sub == "compile" {
				res, runErr = runner.CompileFile(ctx, file)
			} else {
				res, runErr = runner.ImportFile(ctx, file)
			}
			var invalidateErr error
			if res.ObjectID > 0 && !finsqlNeverRan(res, runErr) {
				invalidateErr = navsync.Invalidate(rootCfg, finsql.ObjectKey{Type: res.ObjectType, ID: res.ObjectID})
			}
			// Report the original run error first so an Invalidate failure
			// never masks it.
			if runErr != nil {
				fmt.Fprintf(stderr, "error: %s: %v\n", file, runErr)
				return 2
			}
			if invalidateErr != nil {
				fmt.Fprintln(stderr, invalidateErr)
				return 2
			}
			printFinsqlResult(stdout, stderr, res)
			if !res.OK {
				exitCode = 1
			}
		}
		return exitCode
	case "export":
		filter := *filterFlag
		if filter == "" && len(positional) > 0 {
			filter = positional[0]
		}
		res, runErr := runner.ExportObjects(ctx, filter, *outDir, rootCfg.FileNaming)
		if runErr != nil {
			fmt.Fprintf(stderr, "error: finsql export: %v\n", runErr)
			return 2
		}
		for _, d := range res.Diagnostics {
			printFinsqlDiagnostic(stderr, "finsql export", d)
		}
		if !res.OK {
			fmt.Fprintln(stderr, "finsql export failed")
			return 1
		}
		for _, f := range res.Files {
			fmt.Fprintf(stdout, "exported %s %d %s\n", f.ObjectType, f.ObjectID, f.FilePath)
		}
		return 0
	}
	return 2
}

// finsqlNeverRan reports whether finsql.exe clearly never ran, so NAV Sync
// tracking state must not be invalidated: an unrepresentable-encoding result
// (runErr == nil, not OK, no exit code or command result) or a pre-launch
// error such as a missing binary or password (runErr != nil with no exit
// code or command result, and not a cancellation).
func finsqlNeverRan(res finsql.Result, runErr error) bool {
	if res.ExitCode != 0 || res.CommandResult != "" {
		return false
	}
	if runErr == nil {
		return !res.OK
	}
	return !errors.Is(runErr, context.Canceled) && !errors.Is(runErr, context.DeadlineExceeded)
}

func printFinsqlResult(stdout, stderr io.Writer, res finsql.Result) {
	if res.OK {
		fmt.Fprintf(stdout, "OK %s %d %s\n", res.ObjectType, res.ObjectID, res.FilePath)
	} else {
		fmt.Fprintf(stdout, "FAILED %s %d %s\n", res.ObjectType, res.ObjectID, res.FilePath)
	}
	for _, d := range res.Diagnostics {
		printFinsqlDiagnostic(stderr, res.FilePath, d)
	}
}

func printFinsqlDiagnostic(w io.Writer, fallbackFile string, d finsql.Diagnostic) {
	file := fallbackFile
	if file == "" {
		file = "finsql"
	}
	if d.Line > 0 {
		fmt.Fprintf(w, "%s:%d: %s: %s\n", file, d.Line, d.Severity, d.Message)
	} else {
		fmt.Fprintf(w, "%s: %s: %s\n", file, d.Severity, d.Message)
	}
}

func printFinsqlUsage(w io.Writer) {
	fmt.Fprintln(w, "Usage:")
	fmt.Fprintln(w, "  prereviewcal finsql import [flags] <object-file ...>")
	fmt.Fprintln(w, "  prereviewcal finsql compile [flags] <object-file ...>")
	fmt.Fprintln(w, "  prereviewcal finsql export [flags] <filter>")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "Flags:")
	fmt.Fprintln(w, "  --config <path>        Path to .prereviewcal.json (default: auto-discover upward)")
	fmt.Fprintln(w, "  --filter <filter>      NAV object filter for export (also accepted as positional)")
	fmt.Fprintln(w, "  --out-dir <dir>        Output directory for exported objects (default: .)")
	fmt.Fprintln(w, "  --timeout <seconds>    Operation timeout override (0 = finsql.timeoutSeconds/default 300)")
	fmt.Fprintln(w, "  --finsql-path <path>   Path to finsql.exe (PREREVIEWCAL_FINSQL overrides it)")
	fmt.Fprintln(w, "  --language <lang>      Language for dateFormat defaults: rus or enu")
}

func loadFinsqlCLIConfig(explicit, searchDir string) (*config.Config, config.FinsqlConfig, string, error) {
	configPath := explicit
	if configPath == "" {
		configPath = discoverConfigFile(searchDir)
	}
	if configPath == "" {
		root := config.Default()
		fin := config.DefaultFinsql()
		baseDir, _ := os.Getwd()
		if abs, err := filepath.Abs(baseDir); err == nil {
			baseDir = abs
		}
		return root, fin, baseDir, nil
	}
	root, err := config.Load(configPath)
	if err != nil {
		return nil, config.FinsqlConfig{}, "", err
	}
	dir := filepath.Dir(configPath)
	absDir, err := filepath.Abs(dir)
	if err == nil {
		dir = absDir
	}
	return root, root.Finsql, dir, nil
}

func discoverConfigFile(target string) string {
	searchDir := target
	if searchDir == "" {
		searchDir = "."
	}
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
	if _, err := os.Stat(".prereviewcal.json"); err == nil {
		return ".prereviewcal.json"
	}
	return ""
}
