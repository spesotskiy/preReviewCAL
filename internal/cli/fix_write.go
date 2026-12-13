package cli

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
)

// writeFileSafely replaces an existing regular file using a temporary file, or
// creates a new file without replacing an existing destination.
func writeFileSafely(path string, data []byte, replace bool) error {
	dir := filepath.Dir(path)
	mode := os.FileMode(0o644)
	if info, err := os.Lstat(path); err == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return fmt.Errorf("refusing to replace unsuitable path")
		}
		if !replace {
			return os.ErrExist
		}
		mode = info.Mode().Perm()
	} else if !os.IsNotExist(err) {
		return err
	} else if replace {
		return fmt.Errorf("refusing to replace missing file")
	}

	f, err := os.CreateTemp(dir, ".prereviewcal-*")
	if err != nil {
		return err
	}
	temp := f.Name()
	defer os.Remove(temp)
	if err := f.Chmod(mode); err != nil {
		_ = f.Close()
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if !replace {
		// A hard link provides portable no-replace creation semantics.
		if err := os.Link(temp, path); err != nil {
			return err
		}
		return nil
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return fmt.Errorf("refusing to replace unsuitable path")
	}
	return os.Rename(temp, path)
}

func preserveWorktreeEOL(output, staged, worktree []byte) []byte {
	if !bytes.Equal(staged, worktree) && bytes.Contains(worktree, []byte("\r\n")) {
		output = bytes.ReplaceAll(output, []byte("\r\n"), []byte("\n"))
		return bytes.ReplaceAll(output, []byte("\n"), []byte("\r\n"))
	}
	return output
}
