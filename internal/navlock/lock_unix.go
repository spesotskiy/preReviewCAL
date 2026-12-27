//go:build linux || darwin || freebsd || openbsd || netbsd || dragonfly

package navlock

import (
	"errors"
	"os"
	"syscall"
)

// lockFileExclusive tries to acquire an exclusive advisory lock without
// blocking. The kernel releases the lock automatically when the process exits.
func lockFileExclusive(file *os.File) error {
	for {
		err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return nil
		}
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
			return errLockBusy
		}
		return err
	}
}

// unlockFile releases the lock acquired by lockFileExclusive.
func unlockFile(file *os.File) error {
	for {
		err := syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		return err
	}
}
