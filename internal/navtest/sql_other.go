//go:build !windows

package navtest

import (
	"context"

	"ripside/internal/config"
)

type unsupportedSQLStore struct{}

func defaultSQLStore() SQLStore {
	return unsupportedSQLStore{}
}

func (unsupportedSQLStore) ResolveCompany(ctx context.Context, cfg config.FinsqlConfig) (string, error) {
	return "", ErrUnsupportedPlatform
}

func (unsupportedSQLStore) PrepareEnabledCodeunits(ctx context.Context, cfg config.FinsqlConfig, company string, codeunitIDs []int) (int, []int, error) {
	return 0, nil, ErrUnsupportedPlatform
}

func (unsupportedSQLStore) RestoreEnabledCodeunits(ctx context.Context, cfg config.FinsqlConfig, company string, backup []int) error {
	return ErrUnsupportedPlatform
}

func (unsupportedSQLStore) ReadTestResults(ctx context.Context, cfg config.FinsqlConfig, company string, afterRunNo int) ([]RawTestResult, error) {
	return nil, ErrUnsupportedPlatform
}
