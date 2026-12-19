package cli

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"prereviewcal/internal/config"
)

// checkOutput is the destination of 'check --output'. Report bytes stream into
// a temporary file beside the destination, which replaces it only when the run
// exits 0 or 1. The destination is verified against every input and the config
// file before anything is created, so an input can never be truncated or
// replaced by its own report.
type checkOutput struct {
	path string
	dest string
	info os.FileInfo
	tmp  *os.File
	buf  *bufio.Writer
	err  error
}

func newCheckOutput(path string) (*checkOutput, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	o := &checkOutput{path: abs}
	o.dest, o.info, err = o.destination()
	return o, err
}

// protect checks the actual inputs selected by discovery, including aliases.
func (o *checkOutput) protect(input string) error {
	if input == "" {
		return nil
	}
	abs, err := filepath.Abs(input)
	if err != nil {
		return err
	}
	if samePath(abs, o.path) || samePath(abs, o.dest) {
		return o.collision(input)
	}
	if o.info != nil {
		if st, err := os.Stat(input); err == nil && os.SameFile(o.info, st) {
			return o.collision(input)
		}
	}
	return nil
}

// A pinned Git symbols directory may be absent on disk. When the report
// already exists, also check for aliases of local schema files.
func (o *checkOutput) protectSymbols(dir string, naming config.FileNamingConfig) error {
	if dir == "" || o.info == nil {
		return nil
	}
	return filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if !d.IsDir() && naming.IsObjectFile(path) {
			return o.protect(path)
		}
		return nil
	})
}

// destination resolves a symbolic link at the output path, so a report written
// through a link still lands on the file it points to.
func (o *checkOutput) destination() (string, os.FileInfo, error) {
	info, err := os.Lstat(o.path)
	if os.IsNotExist(err) {
		return o.path, nil, nil
	}
	if err != nil {
		return "", nil, err
	}
	dest := o.path
	if info.Mode()&os.ModeSymlink != 0 {
		if dest, err = filepath.EvalSymlinks(o.path); err != nil {
			return "", nil, err
		}
		if info, err = os.Stat(dest); err != nil {
			return "", nil, err
		}
	}
	if !info.Mode().IsRegular() {
		return "", nil, fmt.Errorf("output %q is not a regular file", o.path)
	}
	return dest, info, nil
}

func (o *checkOutput) collision(input string) error {
	return fmt.Errorf("--output %q would overwrite input %q; refusing to replace it (no files were written)", o.path, input)
}

func (o *checkOutput) Write(p []byte) (int, error) {
	if err := o.open(); err != nil {
		return 0, err
	}
	return o.buf.Write(p)
}

func (o *checkOutput) open() error {
	if o.err != nil || o.tmp != nil {
		return o.err
	}
	o.err = o.create()
	return o.err
}

func (o *checkOutput) create() error {
	dir := filepath.Dir(o.dest)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("creating output directory: %w", err)
	}
	mode := os.FileMode(0o644)
	if o.info != nil {
		mode = o.info.Mode().Perm()
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(o.dest)+".*.tmp")
	if err != nil {
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
		return err
	}
	o.tmp = tmp
	o.buf = bufio.NewWriterSize(tmp, 64<<10)
	return nil
}

// Commit publishes the report over the destination. It also creates an empty
// report when nothing was written.
func (o *checkOutput) Commit() error {
	if err := o.open(); err != nil {
		return err
	}
	buf, tmp := o.buf, o.tmp
	name := tmp.Name()
	o.buf, o.tmp = nil, nil
	err := buf.Flush()
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		// Do not replace a different file created during the analysis.
		dest, now, statErr := o.destination()
		switch {
		case statErr != nil:
			err = statErr
		case !samePath(o.dest, dest) || (o.info == nil) != (now == nil) || (now != nil && !os.SameFile(o.info, now)):
			err = fmt.Errorf("output destination changed during analysis")
		default:
			err = os.Rename(name, o.dest)
		}
	}
	if err != nil {
		_ = os.Remove(name)
	}
	return err
}

// Discard removes the temporary report and leaves the destination untouched.
func (o *checkOutput) Discard() {
	if o.tmp != nil {
		name := o.tmp.Name()
		_ = o.tmp.Close()
		_ = os.Remove(name)
	}
	o.buf, o.tmp = nil, nil
}

// finish publishes the report for exit codes 0 and 1 and discards it otherwise,
// so a failed run leaves the previous report in place.
func (o *checkOutput) finish(code int, stderr io.Writer) int {
	if code != 0 && code != 1 {
		o.Discard()
		return code
	}
	if err := o.Commit(); err != nil {
		fmt.Fprintf(stderr, "error writing output %q: %v\n", o.path, err)
		return 2
	}
	return code
}

func samePath(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}
