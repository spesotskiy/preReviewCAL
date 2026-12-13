package cli

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"prereviewcal/internal/gitdiff"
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

func verifyWorkingFile(path string, expected []byte) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("refusing to edit a non-regular file")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if !bytes.Equal(data, expected) {
		return fmt.Errorf("working file changed while preparing fixes")
	}
	return nil
}

func applyGitFix(target gitdiff.TargetFile, dest string, output []byte, staged, preserveEOL bool) error {
	expected := target.Current
	if staged {
		expected = target.Worktree
		if preserveEOL {
			output = preserveWorktreeEOL(output, target.Current, expected)
		}
	}
	if err := verifyWorkingFile(target.DiskPath, expected); err != nil {
		return err
	}
	replace := dest == target.DiskPath
	if err := writeFileSafely(dest, output, replace); err != nil {
		return err
	}
	if replace {
		return nil
	}

	err := verifyWorkingFile(target.DiskPath, expected)
	if err == nil {
		err = os.Remove(target.DiskPath)
	}
	if err == nil {
		return nil
	}
	err = fmt.Errorf("remove after CAL040 rename: %w", err)
	rollbackErr := verifyWorkingFile(dest, output)
	if rollbackErr == nil {
		rollbackErr = os.Remove(dest)
	}
	if rollbackErr != nil {
		return errors.Join(err, fmt.Errorf("rollback new CAL040 destination %s: %w", dest, rollbackErr))
	}
	return err
}

func renamedObjectPath(path, filename string) (string, error) {
	if filename == "" {
		return path, nil
	}
	if strings.ContainsAny(filename, `/\`) || filepath.VolumeName(filename) != "" || filename == "." || filename == ".." {
		return "", fmt.Errorf("invalid CAL040 destination filename %q", filename)
	}
	return filepath.Join(filepath.Dir(path), filename), nil
}
