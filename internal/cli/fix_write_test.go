package cli

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestWriteFileSafelyPreservesModeAndRejectsCollision(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "object.txt")
	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeFileSafely(path, []byte("new"), true); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != "new" {
		t.Fatalf("replacement = %q, %v", got, err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("replacement mode = %v, %v; want 0600", info, err)
	}

	if err := writeFileSafely(path, []byte("collision"), false); !os.IsExist(err) {
		t.Fatalf("no-replace write error = %v, want os.ErrExist", err)
	}
	got, _ = os.ReadFile(path)
	if string(got) != "new" {
		t.Fatalf("collision changed destination to %q", got)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("temporary file leaked: entries=%v err=%v", entries, err)
	}
}

func TestWriteFileSafelyRejectsSymlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	link := filepath.Join(dir, "link")
	if err := os.WriteFile(target, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if err := writeFileSafely(link, []byte("replace"), true); err == nil {
		t.Fatal("expected symlink replacement to be rejected")
	}
	got, _ := os.ReadFile(target)
	if string(got) != "keep" {
		t.Fatalf("symlink target changed to %q", got)
	}
}
