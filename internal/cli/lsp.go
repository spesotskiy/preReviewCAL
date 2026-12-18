package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"

	"prereviewcal/internal/lsp"
)

// runLSPCommand serves the LSP protocol on stdin/stdout and returns the
// process exit code. Logs go to stderr, or to the file given by --log;
// stdout carries only protocol messages.
func runLSPCommand(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if stdout == nil {
		stdout = os.Stdout
	}
	if stderr == nil {
		stderr = io.Discard
	}
	if stdin == nil {
		stdin = os.Stdin
	}

	fs := flag.NewFlagSet("lsp", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	logPath := fs.String("log", "", "append server logs to this file instead of stderr")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			printLSPUsage(stdout)
			return 0
		}
		fmt.Fprintf(stderr, "error: %v\n", err)
		fmt.Fprintln(stderr, "run 'prereviewcal lsp --help' for usage")
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "error: unexpected argument %q\n", fs.Arg(0))
		fmt.Fprintln(stderr, "run 'prereviewcal lsp --help' for usage")
		return 2
	}

	logOut := stderr
	if *logPath != "" {
		f, err := os.OpenFile(*logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if err != nil {
			fmt.Fprintf(stderr, "error: open log file: %v\n", err)
			return 1
		}
		defer f.Close()
		logOut = f
	}
	logger := slog.New(slog.NewTextHandler(logOut, &slog.HandlerOptions{Level: slog.LevelInfo}))

	return lsp.NewServer(stdout, logger).Serve(stdin)
}

func printLSPUsage(w io.Writer) {
	fmt.Fprintln(w, "Usage:")
	fmt.Fprintln(w, "  prereviewcal lsp [flags]")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "Run the C/AL language server over stdio (LSP 3.17, JSON-RPC 2.0).")
	fmt.Fprintln(w, "Protocol messages are written to stdout; logs go to stderr or to --log.")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "Flags:")
	fmt.Fprintln(w, "  --log <path>                Append server logs to this file instead of stderr")
	fmt.Fprintln(w, "  -h, --help                  Show this help")
}
