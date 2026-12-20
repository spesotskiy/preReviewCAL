package workspace

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"prereviewcal/internal/config"
)

func TestLoadDirsCachedCreatesGitIgnoreInPreReviewCALDir(t *testing.T) {
	root := t.TempDir()
	objPath := filepath.Join(root, "c50100 - Demo.txt")
	if err := os.WriteFile(objPath, []byte("OBJECT Codeunit 50100 Demo\r\n{\r\n  CODE\r\n  {\r\n    BEGIN\r\n    END.\r\n  }\r\n}\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cacheDir := filepath.Join(root, ".prereviewcal", "cache")
	st := NewStore(config.Default().FileNaming)
	if _, err := st.LoadDirsCached(cacheDir, root); err != nil {
		t.Fatalf("LoadDirsCached failed: %v", err)
	}

	if _, err := os.Stat(filepath.Join(cacheDir, indexCacheFileName)); err != nil {
		t.Fatalf("expected index.gob to exist: %v", err)
	}
	giPath := filepath.Join(root, ".prereviewcal", ".gitignore")
	data, err := os.ReadFile(giPath)
	if err != nil {
		t.Fatalf("expected %s to exist: %v", giPath, err)
	}
	if !strings.Contains(string(data), "\n*\n") {
		t.Fatalf("unexpected .gitignore content: %q", string(data))
	}

	// Verify with real git that .prereviewcal/cache/index.gob and .prereviewcal/.gitignore are ignored.
	if gitExe, err := exec.LookPath("git"); err == nil {
		runGit := func(args ...string) string {
			t.Helper()
			cmd := exec.Command(gitExe, args...)
			cmd.Dir = root
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("git %v failed: %v\n%s", args, err, out)
			}
			return string(out)
		}
		runGit("init", "-q")
		status := runGit("status", "--porcelain", "--untracked-files=all")
		if strings.Contains(status, ".prereviewcal") {
			t.Fatalf("git status still reports .prereviewcal entries:\n%s", status)
		}
		if !strings.Contains(status, "c50100 - Demo.txt") {
			t.Fatalf("expected source object to remain visible in git status:\n%s", status)
		}
	}
}

func TestLoadDirsCachedBackfillsGitIgnoreOnWarmHit(t *testing.T) {
	root := t.TempDir()
	objPath := filepath.Join(root, "c50100 - Demo.txt")
	if err := os.WriteFile(objPath, []byte("OBJECT Codeunit 50100 Demo\r\n{\r\n  CODE\r\n  {\r\n    BEGIN\r\n    END.\r\n  }\r\n}\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cacheDir := filepath.Join(root, ".prereviewcal", "cache")
	st := NewStore(config.Default().FileNaming)
	if _, err := st.LoadDirsCached(cacheDir, root); err != nil {
		t.Fatalf("first LoadDirsCached failed: %v", err)
	}

	// Simulate an existing index.gob created before auto-.gitignore existed.
	giPath := filepath.Join(root, ".prereviewcal", ".gitignore")
	if err := os.Remove(giPath); err != nil {
		t.Fatalf("remove .gitignore: %v", err)
	}

	st2 := NewStore(config.Default().FileNaming)
	if _, err := st2.LoadDirsCached(cacheDir, root); err != nil {
		t.Fatalf("second LoadDirsCached failed: %v", err)
	}
	if _, err := os.Stat(giPath); err != nil {
		t.Fatalf("expected warm cache load to backfill %s: %v", giPath, err)
	}
}

func TestLoadDirsCachedPreservesCustomGitIgnoreAndHandlesCustomCacheDir(t *testing.T) {
	root := t.TempDir()
	objPath := filepath.Join(root, "c50100 - Demo.txt")
	if err := os.WriteFile(objPath, []byte("OBJECT Codeunit 50100 Demo\r\n{\r\n  CODE\r\n  {\r\n    BEGIN\r\n    END.\r\n  }\r\n}\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	customDir := filepath.Join(root, "my-cache")
	if err := os.MkdirAll(customDir, 0o755); err != nil {
		t.Fatal(err)
	}
	giPath := filepath.Join(customDir, ".gitignore")
	custom := "# custom\nindex.gob\n"
	if err := os.WriteFile(giPath, []byte(custom), 0o644); err != nil {
		t.Fatal(err)
	}

	st := NewStore(config.Default().FileNaming)
	if _, err := st.LoadDirsCached(customDir, root); err != nil {
		t.Fatalf("LoadDirsCached failed: %v", err)
	}
	got, err := os.ReadFile(giPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != custom {
		t.Fatalf("existing .gitignore was modified: got %q, want %q", string(got), custom)
	}

	// Fresh custom cacheDir without existing .gitignore creates <customDir>/.gitignore.
	freshDir := filepath.Join(root, "fresh-cache")
	st2 := NewStore(config.Default().FileNaming)
	if _, err := st2.LoadDirsCached(freshDir, root); err != nil {
		t.Fatalf("LoadDirsCached fresh failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(freshDir, ".gitignore")); err != nil {
		t.Fatalf("expected .gitignore in custom cache dir: %v", err)
	}
}
