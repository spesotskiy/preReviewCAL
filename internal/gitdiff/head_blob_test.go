package gitdiff

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestReadHeadBlobTrackedFileUsesHEADBytes(t *testing.T) {
	repo := initTestGitRepo(t)
	rel := "c50100 - Test Object.txt"
	full := filepath.Join(repo, rel)
	headBytes := []byte("OBJECT Codeunit 50100 Base\r\n{\r\n  CODE\r\n  {\r\n    BEGIN\r\n    END.\r\n  }\r\n}\r\n")
	if err := os.WriteFile(full, headBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(repo, "add", rel); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(repo, "commit", "-m", "base"); err != nil {
		t.Fatal(err)
	}
	// Modify the working copy: ReadHeadBlob must still return HEAD bytes.
	if err := os.WriteFile(full, []byte("working copy edit\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, ok, err := ReadHeadBlob(full)
	if err != nil {
		t.Fatalf("ReadHeadBlob: %v", err)
	}
	if !ok {
		t.Fatal("ReadHeadBlob ok = false for tracked file")
	}
	if !bytes.Equal(got, headBytes) {
		t.Fatalf("ReadHeadBlob bytes = %q, want %q", got, headBytes)
	}
}

func TestReadHeadBlobUntrackedFile(t *testing.T) {
	repo := initTestGitRepo(t)
	// Create a commit so HEAD exists, then leave the new file untracked.
	committed := filepath.Join(repo, "committed.txt")
	if err := os.WriteFile(committed, []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(repo, "add", "committed.txt"); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(repo, "commit", "-m", "base"); err != nil {
		t.Fatal(err)
	}
	untracked := filepath.Join(repo, "new object.txt")
	if err := os.WriteFile(untracked, []byte("new\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, ok, err := ReadHeadBlob(untracked)
	if err != nil || ok || got != nil {
		t.Fatalf("ReadHeadBlob(untracked) = (%q, %v, %v), want (nil, false, nil)", got, ok, err)
	}
}

func TestReadHeadBlobOutsideRepository(t *testing.T) {
	dir := t.TempDir()
	if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
		t.Skip("temporary directory unexpectedly contains .git")
	}
	path := filepath.Join(dir, "outside.txt")
	if err := os.WriteFile(path, []byte("outside\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, ok, err := ReadHeadBlob(path)
	if err != nil || ok || got != nil {
		t.Fatalf("ReadHeadBlob(outside repo) = (%q, %v, %v), want (nil, false, nil)", got, ok, err)
	}
	if got, ok, err := ReadHeadBlob(""); err != nil || ok || got != nil {
		t.Fatalf("ReadHeadBlob(empty) = (%q, %v, %v), want (nil, false, nil)", got, ok, err)
	}
	missingDir := filepath.Join(dir, "no-such-dir", "file.txt")
	if got, ok, err := ReadHeadBlob(missingDir); err != nil || ok || got != nil {
		t.Fatalf("ReadHeadBlob(missing dir) = (%q, %v, %v), want (nil, false, nil)", got, ok, err)
	}
}

func TestReadHeadBlobRepositoryWithoutCommits(t *testing.T) {
	repo := initTestGitRepo(t)
	path := filepath.Join(repo, "untracked.txt")
	if err := os.WriteFile(path, []byte("no commits yet\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, ok, err := ReadHeadBlob(path)
	if err != nil || ok || got != nil {
		t.Fatalf("ReadHeadBlob(no HEAD) = (%q, %v, %v), want (nil, false, nil)", got, ok, err)
	}
}
