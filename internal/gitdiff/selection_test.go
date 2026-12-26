package gitdiff

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"prereviewcal/internal/config"
)

func TestReadNavSelectionPrimitives(t *testing.T) {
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
		full := filepath.Join(repo, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("t1 - One.navobj", "OBJECT Table 1 One\n{\n  // v0\n}\n")
	write("t2 - Two.navobj", "OBJECT Table 2 Two\n{\n  // v0\n}\n")
	write("readme.md", "not an object\n")
	run("add", "-A")
	run("commit", "-m", "base")
	common := run("rev-parse", "HEAD")

	run("switch", "-c", "feature")
	write("t1 - One.navobj", "OBJECT Table 1 One\n{\n  // feature\n}\n")
	run("add", "-A")
	run("commit", "-m", "feature")
	head := run("rev-parse", "HEAD")

	run("switch", "master")
	write("t4 - Four.navobj", "OBJECT Table 4 Four\n{\n  // master\n}\n")
	run("add", "-A")
	run("commit", "-m", "master ahead")
	baseTip := run("rev-parse", "HEAD")
	run("switch", "feature")

	write("t3 - Three.navobj", "OBJECT Table 3 Three\n{\n  // untracked\n}\n")
	write("ignored.navobj", "OBJECT Table 9 Ignored\n{\n}\n")
	write(".gitignore", "ignored.navobj\n")
	write("notes.txt", "ignored by naming\n")
	if err := os.Remove(filepath.Join(repo, "t2 - Two.navobj")); err != nil {
		t.Fatal(err)
	}
	indexBefore, err := os.ReadFile(filepath.Join(repo, ".git", "index"))
	if err != nil {
		t.Fatal(err)
	}

	naming := config.Default().FileNaming
	naming.Template = "{prefix}{id} - {name}.navobj"
	identity, err := ReadNavIdentity(context.Background(), repo, "master")
	if err != nil {
		t.Fatalf("ReadNavIdentity: %v", err)
	}
	raw, err := ReadNavGit(context.Background(), repo, "master", naming)
	if err != nil {
		t.Fatalf("ReadNavGit: %v", err)
	}
	if identity.Root != raw.Root || identity.CommonDir != raw.CommonDir || identity.Branch != raw.Branch ||
		identity.HeadSHA != head || identity.BaseTipSHA != baseTip || identity.MergeBaseSHA != common {
		t.Fatalf("identity = %+v, raw metadata = %+v", identity, raw)
	}

	paths, err := ListNavWorktreePaths(context.Background(), raw.Root, naming)
	if err != nil {
		t.Fatalf("ListNavWorktreePaths: %v", err)
	}
	wantPaths := []string{"t1 - One.navobj", "t2 - Two.navobj", "t3 - Three.navobj"}
	if !reflect.DeepEqual(paths, wantPaths) {
		t.Fatalf("worktree paths = %v, want %v", paths, wantPaths)
	}

	deleted, err := ListNavWorktreeDeleted(context.Background(), raw.Root)
	if err != nil {
		t.Fatalf("ListNavWorktreeDeleted: %v", err)
	}
	if !deleted["t2 - Two.navobj"] || len(deleted) != 1 {
		t.Fatalf("deleted = %v", deleted)
	}

	changed, err := ListNavChangedPaths(context.Background(), raw.Root, common, naming)
	if err != nil {
		t.Fatalf("ListNavChangedPaths: %v", err)
	}
	wantChangedPaths := []string{"t1 - One.navobj", "t2 - Two.navobj", "t3 - Three.navobj"}
	if !reflect.DeepEqual(changed, wantChangedPaths) {
		t.Fatalf("changed paths = %v, want %v", changed, wantChangedPaths)
	}

	baseFiles, err := ListNavTreeFiles(context.Background(), raw.Root, baseTip, naming)
	if err != nil {
		t.Fatalf("ListNavTreeFiles: %v", err)
	}
	if len(baseFiles) != 3 {
		t.Fatalf("base tree files = %+v", baseFiles)
	}
	wantBasePaths := []string{"t1 - One.navobj", "t2 - Two.navobj", "t4 - Four.navobj"}
	for i, file := range baseFiles {
		if file.Path != wantBasePaths[i] || len(file.OID) != 40 || !isNavHexSHA(file.OID) {
			t.Fatalf("base tree[%d] = %+v, want path %q with hex oid", i, file, wantBasePaths[i])
		}
	}

	blobs := NewNavBlobReader(context.Background(), raw.Root)
	defer blobs.Close()
	var fourOID string
	for _, file := range baseFiles {
		if file.Path == "t4 - Four.navobj" {
			fourOID = file.OID
		}
	}
	data, err := blobs.Read(fourOID)
	if err != nil {
		t.Fatalf("blob read: %v", err)
	}
	if !bytes.Contains(data, []byte("// master")) {
		t.Fatalf("base blob = %q", data)
	}

	reader := NewNavWorktreeReader(raw.Root)
	fileData, ok, err := reader.Read("t1 - One.navobj")
	if err != nil || !ok || !bytes.Contains(fileData, []byte("// feature")) {
		t.Fatalf("worktree read = %q ok=%v err=%v", fileData, ok, err)
	}
	if _, ok, err := reader.Read("missing.navobj"); err != nil || ok {
		t.Fatalf("missing worktree read ok=%v err=%v", ok, err)
	}
	if _, _, err := reader.Read("../outside.navobj"); err == nil {
		t.Fatal("worktree reader accepted traversal path")
	}

	indexAfter, err := os.ReadFile(filepath.Join(repo, ".git", "index"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(indexBefore, indexAfter) {
		t.Fatal("selection primitives modified the git index")
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ReadNavIdentity(ctx, repo, "master"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled identity error = %v", err)
	}
	if _, err := ListNavWorktreePaths(ctx, raw.Root, naming); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled worktree paths error = %v", err)
	}
	if _, err := ListNavTreeFiles(ctx, raw.Root, baseTip, naming); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled tree files error = %v", err)
	}
	if _, err := ListNavChangedPaths(ctx, raw.Root, common, naming); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled changed paths error = %v", err)
	}
	if _, err := ReadNavIdentity(context.Background(), repo, "--help"); err == nil {
		t.Fatal("ReadNavIdentity accepted invalid ref")
	}
}

func TestReadNavTreeFilesRejectsSymlinkEntry(t *testing.T) {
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
	run("config", "commit.gpgsign", "false")
	if err := os.WriteFile(filepath.Join(repo, "t1 - One.navobj"), []byte("OBJECT Table 1 One\n{\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", "-A")
	run("commit", "-m", "base")
	cmd := exec.Command("git", "hash-object", "-w", "--stdin")
	cmd.Dir = repo
	cmd.Stdin = strings.NewReader("../outside.navobj")
	oidOut, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	run("update-index", "--add", "--cacheinfo", "120000,"+strings.TrimSpace(string(oidOut))+",t9 - Nine.navobj")
	run("commit", "-m", "symlink")
	naming := config.Default().FileNaming
	naming.Template = "{prefix}{id} - {name}.navobj"
	if _, err := ListNavTreeFiles(context.Background(), repo, "HEAD", naming); err == nil || !strings.Contains(strings.ToLower(err.Error()), "mode 120000") {
		t.Fatalf("ListNavTreeFiles symlink error = %v", err)
	}
}
