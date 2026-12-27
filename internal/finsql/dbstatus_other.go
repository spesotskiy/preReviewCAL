//go:build !windows

package finsql

import (
	"context"

	"prereviewcal/internal/config"
)

func queryObjectStatusesPlatform(ctx context.Context, cfg config.FinsqlConfig, key *ObjectKey) (map[ObjectKey]ObjectStatus, error) {
	return nil, ErrSQLStatusUnsupported
}
