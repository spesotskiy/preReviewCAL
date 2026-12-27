package gitdiff

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"strings"
	"sync"
)

// ErrBlobMissing is returned when git cat-file --batch reports an object missing.
var ErrBlobMissing = errors.New("git blob missing")

// BlobReader serializes requests to a persistent git cat-file --batch process.
type BlobReader struct {
	dir    string
	ctx    context.Context
	mu     sync.Mutex
	cmd    *exec.Cmd
	in     io.WriteCloser
	out    *bufio.Reader
	errOut strings.Builder
	closed bool
}

func NewBlobReader(dir string) *BlobReader { return &BlobReader{dir: dir} }

func (r *BlobReader) Read(spec string) ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil, fmt.Errorf("git blob reader is closed")
	}
	if spec == "" || strings.ContainsAny(spec, "\r\n") {
		return nil, fmt.Errorf("invalid git object spec")
	}
	if r.cmd == nil {
		var cmd *exec.Cmd
		if r.ctx != nil {
			cmd = navGitCommand(r.ctx, r.dir, "cat-file", "--batch")
		} else {
			cmd = exec.Command("git", "cat-file", "--batch")
		}
		cmd.Dir = r.dir
		in, err := cmd.StdinPipe()
		if err != nil {
			return nil, err
		}
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			return nil, err
		}
		cmd.Stderr = &r.errOut
		if err = cmd.Start(); err != nil {
			return nil, err
		}
		r.cmd, r.in, r.out = cmd, in, bufio.NewReader(stdout)
	}
	if _, err := io.WriteString(r.in, spec+"\n"); err != nil {
		return nil, r.fail(err)
	}
	line, err := r.out.ReadString('\n')
	if err != nil {
		return nil, r.fail(err)
	}
	line = strings.TrimSuffix(line, "\n")
	if strings.HasSuffix(line, " missing") {
		return nil, fmt.Errorf("%w: %s", ErrBlobMissing, line)
	}
	if strings.HasSuffix(line, " ambiguous") {
		return nil, fmt.Errorf("git cat-file %s", line)
	}
	fields := strings.Fields(line)
	if len(fields) != 3 {
		return nil, r.fail(fmt.Errorf("unexpected cat-file response %q", line))
	}
	size, err := strconv.ParseInt(fields[2], 10, 64)
	if err != nil || size < 0 {
		return nil, r.fail(fmt.Errorf("invalid cat-file size %q", fields[2]))
	}
	data := make([]byte, size)
	if _, err := io.ReadFull(r.out, data); err != nil {
		return nil, r.fail(err)
	}
	end, err := r.out.ReadByte()
	if err != nil || end != '\n' {
		return nil, r.fail(fmt.Errorf("invalid cat-file blob terminator"))
	}
	if fields[1] != "blob" {
		return nil, fmt.Errorf("git cat-file %s: expected blob, got %s", spec, fields[1])
	}
	return data, nil
}

func (r *BlobReader) fail(err error) error {
	_ = r.in.Close()
	_ = r.cmd.Wait()
	r.closed = true
	return fmt.Errorf("git cat-file --batch: %w (%s)", err, strings.TrimSpace(r.errOut.String()))
}

func (r *BlobReader) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil
	}
	r.closed = true
	if r.cmd == nil {
		return nil
	}
	_ = r.in.Close()
	err := r.cmd.Wait()
	if err != nil {
		return fmt.Errorf("git cat-file --batch: %w (%s)", err, strings.TrimSpace(r.errOut.String()))
	}
	return nil
}
