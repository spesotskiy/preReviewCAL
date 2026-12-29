package finsql

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWriteResultCreatesGitIgnoreInRipSideDir(t *testing.T) {
	root := t.TempDir()
	compileDir := filepath.Join(root, ".ripside", "compile")
	path, err := WriteResult(compileDir, Result{
		ObjectType: "Codeunit",
		ObjectID:   50100,
		OK:         true,
	})
	if err != nil {
		t.Fatalf("WriteResult failed: %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("expected compile result file: %v", err)
	}
	giPath := filepath.Join(root, ".ripside", ".gitignore")
	data, err := os.ReadFile(giPath)
	if err != nil {
		t.Fatalf("expected %s to exist: %v", giPath, err)
	}
	if got, want := string(data), "# Created by ripSide automatically.\n*\n"; got != want {
		t.Fatalf(".gitignore content = %q, want %q", got, want)
	}

	// Writing to a non-.ripside directory must not create .gitignore in its parent.
	otherDir := filepath.Join(root, "custom", "compile")
	if _, err := WriteResult(otherDir, Result{
		ObjectType: "Codeunit",
		ObjectID:   50101,
		OK:         true,
	}); err != nil {
		t.Fatalf("WriteResult custom dir failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "custom", ".gitignore")); !os.IsNotExist(err) {
		t.Fatalf("unexpected .gitignore created in non-.ripside parent dir")
	}
}
