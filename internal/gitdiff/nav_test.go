package gitdiff

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"prereviewcal/internal/config"
)

func TestValidateNavBaseRef(t *testing.T) {
	for _, valid := range []string{"master", "origin/master", "refs/heads/feature/orders", "release-1.2"} {
		if err := validateNavBaseRef(valid); err != nil {
			t.Fatalf("validateNavBaseRef(%q) = %v, want valid", valid, err)
		}
	}
	for _, invalid := range []string{"", "--help", "-x", "a..b", "a~1", "a^2", "a:b", "a b", "/a", "a/", "a//b", ".a", "a.lock", "a@{0}", "a\\b", "@"} {
		if err := validateNavBaseRef(invalid); err == nil {
			t.Fatalf("validateNavBaseRef(%q) unexpectedly valid", invalid)
		}
	}
}

// irregularInfo mimics what Go reports for an NTFS directory junction.
type irregularInfo struct{ os.FileInfo }

func (irregularInfo) Mode() os.FileMode { return os.ModeIrregular | os.ModeDir }

func TestCheckNavWorktreeEntryRejectsIrregularEntries(t *testing.T) {
	if err := checkNavWorktreeEntry("objects/junction", irregularInfo{}); err == nil {
		t.Fatal("irregular junction accepted")
	}
	if err := checkNavWorktreeEntry("objects/link", symlinkInfo{}); err == nil {
		t.Fatal("symlink accepted")
	}
}

type symlinkInfo struct{ os.FileInfo }

func (symlinkInfo) Mode() os.FileMode { return os.ModeSymlink }

func TestReadNavGitRawSnapshot(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	repo := t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
		}
		return strings.TrimSpace(string(out))
	}
	run("init", "-b", "master")
	run("config", "user.name", "NAV Sync Test")
	run("config", "user.email", "navsync@example.com")
	run("config", "core.autocrlf", "false")
	run("config", "commit.gpgsign", "false")
	write := func(rel, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(repo, rel), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("t1 - One.navobj", "OBJECT Table 1 One\n{\n}\n")
	run("add", "-A")
	run("commit", "-m", "base")
	common := run("rev-parse", "HEAD")
	run("switch", "-c", "feature")
	write("t2 - Two.navobj", "OBJECT Table 2 Two\n{\n}\n")
	run("add", "-A")
	run("commit", "-m", "feature")
	head := run("rev-parse", "HEAD")

	naming := config.Default().FileNaming
	naming.Template = "{prefix}{id} - {name}.navobj"
	snap, err := ReadNavGit(context.Background(), repo, "master", naming)
	if err != nil {
		t.Fatalf("ReadNavGit: %v", err)
	}
	if snap.Branch != "feature" || snap.HeadSHA != head || snap.BaseTipSHA != common || snap.MergeBaseSHA != common {
		t.Fatalf("metadata = %+v", snap)
	}
	if len(snap.Current) != 2 || len(snap.Base) != 1 || len(snap.MergeBase) != 1 {
		t.Fatalf("raw files = current:%d base:%d merge:%d", len(snap.Current), len(snap.Base), len(snap.MergeBase))
	}
	if snap.Current[0].Path != "t1 - One.navobj" || snap.Current[1].Path != "t2 - Two.navobj" {
		t.Fatalf("current paths = %q, %q", snap.Current[0].Path, snap.Current[1].Path)
	}
	if string(snap.Base[0].Data) != "OBJECT Table 1 One\n{\n}\n" {
		t.Fatalf("base data = %q", snap.Base[0].Data)
	}
	if snap.Root == "" || snap.CommonDir == "" || !filepath.IsAbs(snap.Root) || !filepath.IsAbs(snap.CommonDir) {
		t.Fatalf("root/common = %q/%q", snap.Root, snap.CommonDir)
	}
	// A persisted picker selection must stop working when the branch is
	// deleted, even if Git can resolve a tag with the exact same spelling.
	for _, ref := range []string{"refs/heads/topic", "refs/remotes/origin/topic"} {
		run("update-ref", ref, common)
		run("tag", ref, head)
		got, err := readNavMeta(context.Background(), repo, ref)
		if err != nil || got.BaseTipSHA != common || got.BaseFullRef != ref {
			t.Fatalf("selected %q: %+v, %v", ref, got, err)
		}
		run("update-ref", "-d", ref)
		if _, err := readNavMeta(context.Background(), repo, ref); !errors.Is(err, ErrNavBaseRef) {
			t.Fatalf("deleted branch %q: got %v, want ErrNavBaseRef", ref, err)
		}
	}
}
