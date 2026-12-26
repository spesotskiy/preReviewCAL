//go:build windows

package navsync

import (
	"errors"
	"io/fs"
	"syscall"
)

// errorSharingViolation is ERROR_SHARING_VIOLATION: another process holds the
// destination open without FILE_SHARE_DELETE.
const errorSharingViolation = syscall.Errno(32)

func retryableRenameError(err error) bool {
	return errors.Is(err, fs.ErrPermission) || errors.Is(err, errorSharingViolation)
}
