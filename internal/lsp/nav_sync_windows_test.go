package lsp

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"prereviewcal/internal/finsql"
	"prereviewcal/internal/navsync"
)

func TestNavSyncDiagnosticsWithShortWorkspacePath(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "Workspace with a long name")
	other := filepath.Join(dir, "Another workspace")
	step := navsync.Step{Key: finsql.ObjectKey{Type: "Codeunit", ID: 50100}, Path: "obj.txt"}
	for _, path := range []string{root, other} {
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
		navSyncWriteFile(t, filepath.Join(path, step.Path), finsqlTestObject)
	}
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	long, err := syscall.UTF16PtrFromString(root)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]uint16, len(root)+1)
	n, err := syscall.GetShortPathName(long, &buf[0], uint32(len(buf)))
	if err != nil || n == 0 || int(n) >= len(buf) {
		t.Fatalf("GetShortPathName: length %d, error %v", n, err)
	}
	short := syscall.UTF16ToString(buf[:n])
	if strings.EqualFold(short, root) {
		t.Skip("8.3 paths are disabled on this volume")
	}
	// A new export may have neither a file nor its parent directory yet.
	if navSyncPathKey(filepath.Join(short, "new", "obj.txt")) != navSyncPathKey(filepath.Join(root, "new", "obj.txt")) {
		t.Fatal("new export target did not match the short path of a dirty document")
	}
	doc := DocumentSnapshot{Text: finsqlTestObject, Path: filepath.Join(short, step.Path)}
	for _, path := range []string{step.Path, ""} {
		step.Path = path
		if !navSyncStepMatches(root, step, doc) {
			t.Fatalf("missed short document path for step %q", path)
		}
		if navSyncStepMatches(other, step, doc) {
			t.Fatalf("matched a document in another worktree for step %q", path)
		}
	}
}
