//go:build windows

package navtest

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"syscall"
)

type windowsClientExecutor struct{}

func defaultClientExecutor() ClientExecutor {
	return windowsClientExecutor{}
}

func (windowsClientExecutor) Run(ctx context.Context, clientPath string, args []string) (ClientRunOutput, error) {
	cmd := exec.CommandContext(ctx, clientPath, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	out := ClientRunOutput{
		Stdout: stdout.String(),
		Stderr: stderr.String(),
	}
	if err != nil {
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			out.ExitCode = exitErr.ExitCode()
			return out, nil
		}
		return out, err
	}
	return out, nil
}
