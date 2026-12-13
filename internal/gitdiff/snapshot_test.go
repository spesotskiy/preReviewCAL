package gitdiff

import (
	"os/exec"
	"strings"
	"testing"
)

func TestResolveCommitRangePinsHeadAndUsesMergeBase(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	root := t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	commit := func(message string) {
		t.Helper()
		run("-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "--allow-empty", "-m", message)
	}
	run("init", "-b", "main")
	commit("common")
	common := run("rev-parse", "HEAD")
	run("branch", "feature")
	commit("target change")
	run("switch", "feature")
	commit("source change")
	head := run("rev-parse", "HEAD")
	snapshot, err := resolveCommitRange(root, "main", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.BaseSHA != common || snapshot.HeadSHA != head {
		t.Fatalf("snapshot = %+v, want %s..%s", snapshot, common, head)
	}
	if _, err := resolveCommitRange(root, "main", "no-such-head"); err == nil {
		t.Fatal("invalid head unexpectedly resolved")
	}
}
