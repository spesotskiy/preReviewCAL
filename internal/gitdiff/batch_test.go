package gitdiff

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func initTestGitRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	repo := t.TempDir()
	for _, args := range [][]string{
		{"init", "-q"},
		{"config", "user.email", "test@example.com"},
		{"config", "user.name", "Test User"},
		{"config", "core.autocrlf", "false"},
	} {
		if _, err := runGit(repo, args...); err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
	}
	return repo
}

func TestBlobReaderBatchAndLifecycle(t *testing.T) {
	repo := initTestGitRepo(t)
	files := map[string][]byte{
		"empty.txt":                  {},
		"crlf.txt":                   []byte("line1\r\nline2\r\n"),
		"binary.bin":                 {0x00, 0x01, 0x0a, 0xff, 0x0d, 0x0a},
		"dir with space/объект.txt":  []byte("OBJECT Table 50100 Test\r\n"),
	}
	for rel, content := range files {
		full := filepath.Join(repo, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, content, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := runGit(repo, "add", "."); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(repo, "commit", "-m", "initial"); err != nil {
		t.Fatal(err)
	}
	headOut, err := runGit(repo, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	head := strings.TrimSpace(string(headOut))

	reader := NewBlobReader(repo)
	defer reader.Close()

	// Missing and non-blob objects must return errors without breaking the stream.
	if _, err := reader.Read(head + ":does-not-exist.txt"); err == nil {
		t.Fatal("expected error for missing blob")
	}
	if _, err := reader.Read(head); err == nil || !strings.Contains(err.Error(), "expected blob") {
		t.Fatalf("expected non-blob error for commit spec, got %v", err)
	}

	// Sequential reads across empty, CRLF, binary, and non-ASCII/spaced paths.
	for rel, want := range files {
		got, err := reader.Read(head + ":" + rel)
		if err != nil {
			t.Fatalf("Read(%q): %v", rel, err)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("Read(%q) = %x, want %x", rel, got, want)
		}
	}

	// Concurrent reads across multiple goroutines must stay serialized and exact.
	var wg sync.WaitGroup
	errs := make(chan error, 32)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for rel, want := range files {
				got, err := reader.Read(head + ":" + rel)
				if err != nil {
					errs <- err
					return
				}
				if !bytes.Equal(got, want) {
					errs <- fmt.Errorf("Read(%q) = %x, want %x", rel, got, want)
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent Read failed: %v", err)
	}

	// Close is idempotent and rejects subsequent reads.
	if err := reader.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := reader.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if _, err := reader.Read(head + ":crlf.txt"); err == nil {
		t.Fatal("expected error after Close")
	}
}

func TestStagedObjectIDsBatchAndUnmerged(t *testing.T) {
	repo := initTestGitRepo(t)
	aPath := "a.txt"
	bPath := "sub dir/b file.txt"
	if err := os.MkdirAll(filepath.Join(repo, "sub dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, aPath), []byte("base-a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, bPath), []byte("base-b\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(repo, "add", "."); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(repo, "commit", "-m", "base"); err != nil {
		t.Fatal(err)
	}

	oids, err := stagedObjectIDs(repo, []string{aPath, bPath, "missing.txt"})
	if err != nil {
		t.Fatalf("stagedObjectIDs: %v", err)
	}
	if oids[aPath] == "" || oids[bPath] == "" {
		t.Fatalf("expected non-empty OIDs for staged files, got %+v", oids)
	}
	if oids["missing.txt"] != "" {
		t.Fatalf("expected empty OID for missing path, got %q", oids["missing.txt"])
	}

	// Create a real merge conflict on a.txt (unmerged stages 1/2/3, no stage 0).
	if _, err := runGit(repo, "checkout", "-b", "branch-b"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, aPath), []byte("branch-b\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(repo, "commit", "-am", "branch-b"); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(repo, "checkout", "-"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, aPath), []byte("branch-a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(repo, "commit", "-am", "branch-a"); err != nil {
		t.Fatal(err)
	}
	_, _ = runGit(repo, "merge", "branch-b") // expected conflict

	conflictOIDs, err := stagedObjectIDs(repo, []string{aPath, bPath})
	if err != nil {
		t.Fatalf("stagedObjectIDs during conflict: %v", err)
	}
	if conflictOIDs[aPath] != "" {
		t.Fatalf("unmerged conflicted path must not return stage-0 OID, got %q", conflictOIDs[aPath])
	}
	if conflictOIDs[bPath] == "" {
		t.Fatalf("clean path %q must still resolve during conflict on another file", bPath)
	}
}
