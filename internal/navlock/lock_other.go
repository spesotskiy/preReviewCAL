//go:build !windows && !linux && !darwin && !freebsd && !openbsd && !netbsd && !dragonfly

package navlock

import (
	"errors"
	"os"
)

var errUnsupported = errors.New("navlock: file locking is not supported on this platform")

// lockFileExclusive is unavailable on platforms without a supported flock or
// LockFileEx implementation.
func lockFileExclusive(_ *os.File) error {
	return errUnsupported
}

// unlockFile is unreachable because lockFileExclusive always fails.
func unlockFile(_ *os.File) error {
	return nil
}
