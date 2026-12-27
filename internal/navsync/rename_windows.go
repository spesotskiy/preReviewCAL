//go:build windows

package navsync

import (
	"errors"
	"io/fs"
	"syscall"
)

const (
	errorAccessDenied     = syscall.Errno(5)
	errorSharingViolation = syscall.Errno(32)
	errorLockViolation    = syscall.Errno(33)
)

func retryableRenameError(err error) bool {
	return errors.Is(err, fs.ErrPermission) ||
		errors.Is(err, errorAccessDenied) ||
		errors.Is(err, errorSharingViolation) ||
		errors.Is(err, errorLockViolation)
}
