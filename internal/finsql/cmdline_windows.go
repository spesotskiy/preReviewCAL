//go:build windows

package finsql

import (
	"os/exec"
	"strings"
	"syscall"
)

// applyRawCommandLine passes the finsql comma-separated argument string
// verbatim on the Windows command line so finsql.exe (and quoted paths with
// spaces) sees the documented syntax instead of Go's per-argument escaping.
func applyRawCommandLine(cmd *exec.Cmd, exe, argString string) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CmdLine: quoteWindowsExecutable(exe) + " " + argString,
	}
}

func quoteWindowsExecutable(exe string) string {
	if exe != "" && !strings.ContainsAny(exe, " \t\"") {
		return exe
	}
	return `"` + strings.ReplaceAll(exe, `"`, `\"`) + `"`
}
