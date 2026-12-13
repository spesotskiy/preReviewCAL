package gitdiff

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"prereviewcal/internal/config"
)

func TestSymbolsDirSourcesPinsCommitRangeAndExcludesUntracked(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	root := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.com", "GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.com")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init", "-q")
	dir := filepath.Join(root, "symbols")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "t18 - Customer.txt")
	if err := os.WriteFile(file, []byte("committed"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", ".")
	run("commit", "-qm", "snapshot")
	head, err := runGit(root, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("worktree"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "t19 - Leaked.txt"), []byte("untracked"), 0o644); err != nil {
		t.Fatal(err)
	}
	snapshot := Snapshot{HeadSHA: strings.TrimSpace(string(head))}
	naming := config.Default().FileNaming
	sources, inRepo, err := SymbolsDirSources(root, dir, ModeCommitRange, snapshot, naming)
	if err != nil {
		t.Fatal(err)
	}
	if !inRepo || len(sources) != 1 || sources[0].ID != 18 {
		t.Fatalf("inRepo=%v sources=%+v", inRepo, sources)
	}
	got, err := sources[0].Read()
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "committed" {
		t.Fatalf("read %q from pinned symbol source", got)
	}
	missing := filepath.Join(root, "misspelled")
	if _, _, err := SymbolsDirSources(root, missing, ModeCommitRange, snapshot, naming); err == nil {
		t.Fatal("missing symbols directory was accepted")
	}
}
