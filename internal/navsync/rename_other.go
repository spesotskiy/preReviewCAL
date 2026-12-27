//go:build !windows

package navsync

import (
	"errors"
	"io/fs"
)

func retryableRenameError(err error) bool {
	return errors.Is(err, fs.ErrPermission)
}
