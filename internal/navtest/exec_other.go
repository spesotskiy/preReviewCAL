//go:build !windows

package navtest

import "context"

type unsupportedClientExecutor struct{}

func defaultClientExecutor() ClientExecutor {
	return unsupportedClientExecutor{}
}

func (unsupportedClientExecutor) Run(ctx context.Context, clientPath string, args []string) (ClientRunOutput, error) {
	return ClientRunOutput{}, ErrUnsupportedPlatform
}
