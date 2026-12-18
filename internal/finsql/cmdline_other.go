//go:build !windows

package finsql

import "os/exec"

// applyRawCommandLine is a no-op outside Windows; exec.CommandContext already
// passes argString as one argument.
func applyRawCommandLine(cmd *exec.Cmd, exe, argString string) {}
