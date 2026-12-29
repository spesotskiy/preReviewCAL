// Package navlock provides cross-process locks that protect a NAV database and
// a repository worktree from concurrent ripSide operations.
package navlock

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"ripside/internal/config"
)

// dataDirOverrideEnv overrides the shared data directory. It exists for tests
// and isolated installations; when empty os.UserConfigDir is used.
const dataDirOverrideEnv = "RIPSIDE_NAV_DATA_DIR"

// legacyDataDirOverrideEnv is the deprecated override kept as a fallback.
const legacyDataDirOverrideEnv = "PREREVIEWCAL_NAV_DATA_DIR"

const (
	lockPollInitial = 10 * time.Millisecond
	lockPollMax     = 100 * time.Millisecond
)

// ErrTimeout is returned when waiting for a lock exceeds the configured
// finsql timeout.
var ErrTimeout = errors.New("timed out waiting for lock")

// errLockBusy is returned by the platform lock primitive when the lock is held
// by another open file description.
var errLockBusy = errors.New("lock is busy")

// DataDir returns the shared private data directory of NAV Sync:
// os.UserConfigDir()/ripside/navsync/v1. The directory is created with
// owner-only permissions when missing.
func DataDir() (string, error) {
	dir := config.Getenv(dataDirOverrideEnv, legacyDataDirOverrideEnv)
	if dir != "" {
		abs, err := filepath.Abs(dir)
		if err != nil {
			return "", fmt.Errorf("navlock: resolve data dir: %w", err)
		}
		dir = filepath.Clean(abs)
	} else {
		base, err := os.UserConfigDir()
		if err != nil {
			return "", fmt.Errorf("navlock: resolve user config dir: %w", err)
		}
		dir = filepath.Join(base, "ripside", "navsync", "v1")
	}
	if info, err := os.Stat(dir); err == nil {
		if !info.IsDir() {
			return "", fmt.Errorf("navlock: data dir is not a directory: %s", dir)
		}
	} else if !os.IsNotExist(err) {
		return "", fmt.Errorf("navlock: stat data dir: %w", err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("navlock: create data dir: %w", err)
	}
	return dir, nil
}

// Profile maps SQL server aliases only for coordination, never for a connection.
func Profile(f config.FinsqlConfig, sync config.NavSyncConfig) config.FinsqlConfig {
	if alias := strings.TrimSpace(sync.DatabaseAlias); alias != "" {
		f.ServerName = alias
	}
	return f
}

// DatabaseID returns a stable lowercase hex identifier of the configured NAV
// database. It is derived from the normalized SQL server name (including an
// instance suffix when present) and database name, and intentionally ignores
// login data, the branch, paths, and other connection options.
func DatabaseID(cfg config.FinsqlConfig) string {
	server := normalizeDatabasePart(cfg.ServerName)
	database := normalizeDatabasePart(cfg.Database)
	sum := sha256.Sum256([]byte(server + "\x00" + database))
	return hex.EncodeToString(sum[:])
}

func normalizeDatabasePart(value string) string {
	return strings.ToLower(strings.TrimSpace(value))
}

// Acquire obtains the cross-process locks for one NAV operation. It always
// locks the database identified by cfg first and then, when worktree is not
// empty, locks the canonical root of the repository containing worktree (a
// directory inside the repository is accepted; a path outside Git falls back
// to the canonical directory itself). Locks are released in reverse order by
// the returned release function. Releasing more than once is safe.
//
// Waiting respects ctx cancellation and cfg.EffectiveTimeout().
func Acquire(ctx context.Context, cfg config.FinsqlConfig, worktree string) (func(), error) {
	if ctx == nil {
		ctx = context.Background()
	}
	dir, err := DataDir()
	if err != nil {
		return nil, err
	}
	locksDir := filepath.Join(dir, "locks")
	if err := os.MkdirAll(locksDir, 0o700); err != nil {
		return nil, fmt.Errorf("navlock: create lock directory: %w", err)
	}
	deadline := time.Now().Add(cfg.EffectiveTimeout())

	dbID := DatabaseID(cfg)
	dbLock, err := acquireFileLock(ctx, "database", dbID, filepath.Join(locksDir, "database-"+dbID+".lock"), deadline)
	if err != nil {
		return nil, err
	}
	held := []func(){dbLock.release}

	if strings.TrimSpace(worktree) != "" {
		root, err := resolveWorktreeRoot(worktree)
		if err != nil {
			dbLock.release()
			return nil, fmt.Errorf("navlock: resolve worktree %q: %w", worktree, err)
		}
		wtID := sha256Hex(root)
		wtLock, err := acquireFileLock(ctx, "worktree", root, filepath.Join(locksDir, "worktree-"+wtID+".lock"), deadline)
		if err != nil {
			dbLock.release()
			return nil, err
		}
		held = append(held, wtLock.release)
	}

	var once sync.Once
	release := func() {
		once.Do(func() {
			for i := len(held) - 1; i >= 0; i-- {
				held[i]()
			}
		})
	}
	return release, nil
}

func sha256Hex(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

type fileLock struct {
	file *os.File
}

func (l *fileLock) release() {
	if l == nil || l.file == nil {
		return
	}
	_ = unlockFile(l.file)
	_ = l.file.Close()
	l.file = nil
}

func acquireFileLock(ctx context.Context, resource, target, path string, deadline time.Time) (*fileLock, error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("navlock: open %s lock: %w", resource, err)
	}
	delay := lockPollInitial
	for {
		if err := ctx.Err(); err != nil {
			_ = file.Close()
			return nil, fmt.Errorf("navlock: %s lock %s: %w", resource, target, err)
		}
		err := lockFileExclusive(file)
		if err == nil {
			return &fileLock{file: file}, nil
		}
		if !errors.Is(err, errLockBusy) {
			_ = file.Close()
			return nil, fmt.Errorf("navlock: lock %s %s: %w", resource, target, err)
		}
		if !time.Now().Before(deadline) {
			_ = file.Close()
			return nil, fmt.Errorf("navlock: %s lock %s: %w", resource, target, ErrTimeout)
		}
		wait := time.Until(deadline)
		if wait > delay {
			wait = delay
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			_ = file.Close()
			return nil, fmt.Errorf("navlock: %s lock %s: %w", resource, target, ctx.Err())
		case <-timer.C:
		}
		if delay < lockPollMax {
			delay *= 2
			if delay > lockPollMax {
				delay = lockPollMax
			}
		}
	}
}

// resolveWorktreeRoot returns the canonical root of the repository containing
// worktree. When worktree does not belong to a Git repository, the canonical
// path itself is returned so unrelated directories still get distinct locks.
func resolveWorktreeRoot(worktree string) (string, error) {
	abs, err := filepath.Abs(worktree)
	if err != nil {
		return "", err
	}
	if info, statErr := os.Stat(abs); statErr == nil && !info.IsDir() {
		abs = filepath.Dir(abs)
	}
	canon, err := canonicalPath(abs)
	if err != nil {
		return "", err
	}
	for dir := canon; ; {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return canon, nil
}

// canonicalPath resolves symlinks and Windows 8.3 short paths. If the leaf
// does not exist yet, the nearest existing ancestor is resolved and the tail
// is rejoined.
func canonicalPath(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		return resolved, nil
	}
	tail := ""
	cur := abs
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			return abs, nil
		}
		if tail == "" {
			tail = filepath.Base(cur)
		} else {
			tail = filepath.Join(filepath.Base(cur), tail)
		}
		cur = parent
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			return filepath.Join(resolved, tail), nil
		}
	}
}
