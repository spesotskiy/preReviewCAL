package navsync

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/finsql"
)

func navsyncNaming() config.FileNamingConfig {
	naming := config.Default().FileNaming
	naming.Template = "{prefix}{id} - {name}.navobj"
	return naming
}

func navsyncGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return string(out)
}

func navsyncGitError(dir string, args ...string) error {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("git %s: %w\n%s", strings.Join(args, " "), err, out)
	}
	return nil
}

func navsyncInitRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	navsyncGit(t, dir, "init", "-b", "master")
	navsyncGit(t, dir, "config", "user.name", "NAV Sync Test")
	navsyncGit(t, dir, "config", "user.email", "navsync@example.com")
	navsyncGit(t, dir, "config", "core.autocrlf", "false")
	// Git for Windows expands short TEMP aliases before creating loose
	// objects. Nested subtest names can then push paths past MAX_PATH.
	navsyncGit(t, dir, "config", "core.longpaths", "true")
	navsyncGit(t, dir, "config", "commit.gpgsign", "false")
	return dir
}

func navsyncObject(objType string, id int, name, body string) string {
	return fmt.Sprintf("OBJECT %s %d %s\n{\n  // %s\n}\n", objType, id, name, body)
}

func navsyncWriteFile(t *testing.T, root, rel, content string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func navsyncCommitAll(t *testing.T, dir, message string) string {
	t.Helper()
	navsyncGit(t, dir, "add", "-A")
	navsyncGit(t, dir, "commit", "-m", message)
	return strings.TrimSpace(navsyncGit(t, dir, "rev-parse", "HEAD"))
}

func navsyncCanonical(t *testing.T, p string) string {
	t.Helper()
	abs, err := filepath.Abs(p)
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Clean(resolved)
}

func navsyncKey(objType string, id int) finsql.ObjectKey {
	return finsql.ObjectKey{Type: objType, ID: id}
}

func navsyncAssertMap(t *testing.T, label string, got, want map[finsql.ObjectKey]GitFile) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s len = %d, want %d\ngot=%v\nwant=%v", label, len(got), len(want), got, want)
	}
	for key, expected := range want {
		actual, ok := got[key]
		if !ok {
			t.Fatalf("%s missing key %v; got=%v", label, key, got)
		}
		if actual != expected {
			t.Fatalf("%s[%v] = %+v, want %+v", label, key, actual, expected)
		}
	}
}

func TestReadGitSnapshotWithDirtyIndexDeletionRenameAndMasterAhead(t *testing.T) {
	repo := navsyncInitRepo(t)
	naming := navsyncNaming()

	tableBase0 := navsyncObject("Table", 50000, "Base Table", "v0")
	shared0 := navsyncObject("Codeunit", 50010, "Shared Helper", "v0")
	sharedStaged := navsyncObject("Codeunit", 50010, "Shared Helper", "feature staged")
	sharedWorking := navsyncObject("Codeunit", 50010, "Shared Helper", "feature working")
	delete0 := navsyncObject("Codeunit", 50020, "Delete Me", "v0")
	rename0 := navsyncObject("Page", 50030, "Rename Me", "v0")
	masterAhead0 := navsyncObject("Table", 50040, "Master Ahead", "v0")
	renameMod0 := navsyncObject("Table", 50090, "Rename Modified", "v0")
	renameMod1 := navsyncObject("Table", 50090, "Rename Modified", "renamed and edited")
	idOld := navsyncObject("Codeunit", 50100, "ID Old", "v0")

	fTableBase := naming.FormatFilename("Table", 50000, "Base Table")
	fShared := naming.FormatFilename("Codeunit", 50010, "Shared Helper")
	fDelete := naming.FormatFilename("Codeunit", 50020, "Delete Me")
	fRename := naming.FormatFilename("Page", 50030, "Rename Me")
	fMasterAhead := naming.FormatFilename("Table", 50040, "Master Ahead")
	fRenameMod := naming.FormatFilename("Table", 50090, "Rename Modified")
	fIDOld := naming.FormatFilename("Codeunit", 50100, "ID Old")

	navsyncWriteFile(t, repo, fTableBase, tableBase0)
	navsyncWriteFile(t, repo, fShared, shared0)
	navsyncWriteFile(t, repo, fDelete, delete0)
	navsyncWriteFile(t, repo, fRename, rename0)
	navsyncWriteFile(t, repo, fMasterAhead, masterAhead0)
	navsyncWriteFile(t, repo, fRenameMod, renameMod0)
	navsyncWriteFile(t, repo, fIDOld, idOld)
	commonSHA := navsyncCommitAll(t, repo, "initial")

	navsyncGit(t, repo, "switch", "-c", "feature/orders")
	tableBase1 := navsyncObject("Table", 50000, "Base Table", "feature commit")
	sharedFeature := navsyncObject("Codeunit", 50010, "Shared Helper", "feature commit")
	pageNew := navsyncObject("Page", 50070, "Feature Committed", "new on feature")
	fPageNew := naming.FormatFilename("Page", 50070, "Feature Committed")
	navsyncWriteFile(t, repo, fTableBase, tableBase1)
	navsyncWriteFile(t, repo, fShared, sharedFeature)
	navsyncWriteFile(t, repo, fPageNew, pageNew)
	featureHead := navsyncCommitAll(t, repo, "feature commit")

	// Advance master after the feature branch diverged.
	navsyncGit(t, repo, "switch", "master")
	sharedMaster := navsyncObject("Codeunit", 50010, "Shared Helper", "master version")
	masterAhead1 := navsyncObject("Table", 50040, "Master Ahead", "master version")
	masterAdded := navsyncObject("Table", 50060, "Master Added", "new on master")
	fMasterAdded := naming.FormatFilename("Table", 50060, "Master Added")
	navsyncWriteFile(t, repo, fShared, sharedMaster)
	navsyncWriteFile(t, repo, fMasterAhead, masterAhead1)
	navsyncWriteFile(t, repo, fMasterAdded, masterAdded)
	masterSHA := navsyncCommitAll(t, repo, "master ahead")

	navsyncGit(t, repo, "switch", "feature/orders")

	// Staged followed by unstaged edit: saved worktree text must win.
	navsyncWriteFile(t, repo, fShared, sharedStaged)
	navsyncGit(t, repo, "add", "--", fShared)
	navsyncWriteFile(t, repo, fShared, sharedWorking)

	// Untracked new object.
	untracked := navsyncObject("Table", 50080, "Untracked New", "untracked")
	fUntracked := naming.FormatFilename("Table", 50080, "Untracked New")
	navsyncWriteFile(t, repo, fUntracked, untracked)

	// Deleted tracked object.
	if err := os.Remove(filepath.Join(repo, filepath.FromSlash(fDelete))); err != nil {
		t.Fatal(err)
	}

	// Pure path rename with equal text: must not appear in Changed.
	if err := os.MkdirAll(filepath.Join(repo, "moved"), 0o755); err != nil {
		t.Fatal(err)
	}
	navsyncGit(t, repo, "mv", "--", fRename, "moved/"+fRename)

	// Rename with edited text: key is changed.
	if err := os.MkdirAll(filepath.Join(repo, "renamed"), 0o755); err != nil {
		t.Fatal(err)
	}
	navsyncGit(t, repo, "mv", "--", fRenameMod, "renamed/"+fRenameMod)
	navsyncWriteFile(t, repo, "renamed/"+fRenameMod, renameMod1)

	// ID change: old key deleted, new key created.
	idNew := navsyncObject("Codeunit", 50101, "ID New", "new id")
	fIDNew := naming.FormatFilename("Codeunit", 50101, "ID New")
	navsyncGit(t, repo, "mv", "--", fIDOld, fIDNew)
	navsyncWriteFile(t, repo, fIDNew, idNew)

	indexPath := filepath.Join(repo, ".git", "index")
	indexBefore, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}

	snap, err := ReadGit(context.Background(), repo, "", naming)
	if err != nil {
		t.Fatalf("ReadGit: %v", err)
	}
	indexAfter, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(indexBefore, indexAfter) {
		t.Fatal("ReadGit modified the git index")
	}
	if got, err := os.ReadFile(filepath.Join(repo, filepath.FromSlash(fShared))); err != nil || string(got) != sharedWorking {
		t.Fatalf("worktree file changed after ReadGit: %q, %v", got, err)
	}
	if got := navsyncGit(t, repo, "show", ":"+fShared); got != sharedStaged {
		t.Fatalf("staged blob changed: %q, want %q", got, sharedStaged)
	}

	root := navsyncCanonical(t, repo)
	if snap.Root != root {
		t.Fatalf("Root = %q, want %q", snap.Root, root)
	}
	commonDir := navsyncCanonical(t, filepath.Join(repo, ".git"))
	if snap.CommonDir != commonDir {
		t.Fatalf("CommonDir = %q, want %q", snap.CommonDir, commonDir)
	}
	if snap.Branch != "feature/orders" {
		t.Fatalf("Branch = %q, want feature/orders", snap.Branch)
	}
	if snap.HeadSHA != featureHead {
		t.Fatalf("HeadSHA = %q, want %q", snap.HeadSHA, featureHead)
	}
	if snap.BaseTipSHA != masterSHA {
		t.Fatalf("BaseTipSHA = %q, want %q", snap.BaseTipSHA, masterSHA)
	}
	if snap.MergeBaseSHA != commonSHA {
		t.Fatalf("MergeBaseSHA = %q, want %q", snap.MergeBaseSHA, commonSHA)
	}

	wantCurrent := map[finsql.ObjectKey]GitFile{
		navsyncKey("Table", 50000):    {Path: fTableBase, Text: tableBase1, Name: "Base Table"},
		navsyncKey("Codeunit", 50010): {Path: fShared, Text: sharedWorking, Name: "Shared Helper"},
		navsyncKey("Page", 50030):     {Path: "moved/" + fRename, Text: rename0, Name: "Rename Me"},
		navsyncKey("Table", 50040):    {Path: fMasterAhead, Text: masterAhead0, Name: "Master Ahead"},
		navsyncKey("Page", 50070):     {Path: fPageNew, Text: pageNew, Name: "Feature Committed"},
		navsyncKey("Table", 50080):    {Path: fUntracked, Text: untracked, Name: "Untracked New"},
		navsyncKey("Table", 50090):    {Path: "renamed/" + fRenameMod, Text: renameMod1, Name: "Rename Modified"},
		navsyncKey("Codeunit", 50101): {Path: fIDNew, Text: idNew, Name: "ID New"},
	}
	navsyncAssertMap(t, "Current", snap.Current, wantCurrent)

	wantBase := map[finsql.ObjectKey]GitFile{
		navsyncKey("Table", 50000):    {Path: fTableBase, Text: tableBase0, Name: "Base Table"},
		navsyncKey("Codeunit", 50010): {Path: fShared, Text: sharedMaster, Name: "Shared Helper"},
		navsyncKey("Codeunit", 50020): {Path: fDelete, Text: delete0, Name: "Delete Me"},
		navsyncKey("Page", 50030):     {Path: fRename, Text: rename0, Name: "Rename Me"},
		navsyncKey("Table", 50040):    {Path: fMasterAhead, Text: masterAhead1, Name: "Master Ahead"},
		navsyncKey("Table", 50060):    {Path: fMasterAdded, Text: masterAdded, Name: "Master Added"},
		navsyncKey("Table", 50090):    {Path: fRenameMod, Text: renameMod0, Name: "Rename Modified"},
		navsyncKey("Codeunit", 50100): {Path: fIDOld, Text: idOld, Name: "ID Old"},
	}
	navsyncAssertMap(t, "Base", snap.Base, wantBase)

	wantChanged := []finsql.ObjectKey{
		navsyncKey("Codeunit", 50010),
		navsyncKey("Codeunit", 50020),
		navsyncKey("Codeunit", 50100),
		navsyncKey("Codeunit", 50101),
		navsyncKey("Page", 50070),
		navsyncKey("Table", 50000),
		navsyncKey("Table", 50080),
		navsyncKey("Table", 50090),
	}
	if !reflect.DeepEqual(snap.Changed, wantChanged) {
		t.Fatalf("Changed = %v, want %v", snap.Changed, wantChanged)
	}
}

func TestReadGitLinkedWorktreeBranchSwitchAndDetachedHead(t *testing.T) {
	mainRepo := navsyncInitRepo(t)
	naming := navsyncNaming()

	fBase := naming.FormatFilename("Table", 50001, "Base")
	base0 := navsyncObject("Table", 50001, "Base", "v0")
	navsyncWriteFile(t, mainRepo, fBase, base0)
	commonSHA := navsyncCommitAll(t, mainRepo, "initial")

	navsyncGit(t, mainRepo, "switch", "-c", "feature/orders")
	fFeature := naming.FormatFilename("Codeunit", 50002, "Feature")
	featureText := navsyncObject("Codeunit", 50002, "Feature", "feature commit")
	navsyncWriteFile(t, mainRepo, fFeature, featureText)
	featureSHA := navsyncCommitAll(t, mainRepo, "feature commit")

	navsyncGit(t, mainRepo, "switch", "master")
	wtParent := t.TempDir()
	wtDir := filepath.Join(wtParent, "linked-wt")
	navsyncGit(t, mainRepo, "worktree", "add", wtDir, "feature/orders")

	fMasterNew := naming.FormatFilename("Table", 50003, "Master New")
	masterNew := navsyncObject("Table", 50003, "Master New", "new on master")
	base1 := navsyncObject("Table", 50001, "Base", "master v1")
	navsyncWriteFile(t, mainRepo, fBase, base1)
	navsyncWriteFile(t, mainRepo, fMasterNew, masterNew)
	masterSHA := navsyncCommitAll(t, mainRepo, "master ahead")

	fUntracked := naming.FormatFilename("Table", 50004, "Untracked")
	untracked := navsyncObject("Table", 50004, "Untracked", "in linked worktree")
	navsyncWriteFile(t, wtDir, fUntracked, untracked)

	linkedSnap, err := ReadGit(context.Background(), wtDir, "", naming)
	if err != nil {
		t.Fatalf("ReadGit linked: %v", err)
	}
	if linkedSnap.Root != navsyncCanonical(t, wtDir) {
		t.Fatalf("linked Root = %q, want %q", linkedSnap.Root, navsyncCanonical(t, wtDir))
	}
	commonDir := navsyncCanonical(t, filepath.Join(mainRepo, ".git"))
	if linkedSnap.CommonDir != commonDir {
		t.Fatalf("linked CommonDir = %q, want %q", linkedSnap.CommonDir, commonDir)
	}
	if linkedSnap.Branch != "feature/orders" || linkedSnap.HeadSHA != featureSHA || linkedSnap.BaseTipSHA != masterSHA || linkedSnap.MergeBaseSHA != commonSHA {
		t.Fatalf("linked metadata = %+v", linkedSnap)
	}
	navsyncAssertMap(t, "linked Current", linkedSnap.Current, map[finsql.ObjectKey]GitFile{
		navsyncKey("Table", 50001):    {Path: fBase, Text: base0, Name: "Base"},
		navsyncKey("Codeunit", 50002): {Path: fFeature, Text: featureText, Name: "Feature"},
		navsyncKey("Table", 50004):    {Path: fUntracked, Text: untracked, Name: "Untracked"},
	})
	navsyncAssertMap(t, "linked Base", linkedSnap.Base, map[finsql.ObjectKey]GitFile{
		navsyncKey("Table", 50001): {Path: fBase, Text: base1, Name: "Base"},
		navsyncKey("Table", 50003): {Path: fMasterNew, Text: masterNew, Name: "Master New"},
	})
	wantLinkedChanged := []finsql.ObjectKey{navsyncKey("Codeunit", 50002), navsyncKey("Table", 50004)}
	if !reflect.DeepEqual(linkedSnap.Changed, wantLinkedChanged) {
		t.Fatalf("linked Changed = %v, want %v", linkedSnap.Changed, wantLinkedChanged)
	}

	mainSnap, err := ReadGit(context.Background(), mainRepo, "", naming)
	if err != nil {
		t.Fatalf("ReadGit main: %v", err)
	}
	if mainSnap.Root != navsyncCanonical(t, mainRepo) || mainSnap.CommonDir != commonDir {
		t.Fatalf("main root/common = %q/%q", mainSnap.Root, mainSnap.CommonDir)
	}
	if mainSnap.Branch != "master" || mainSnap.HeadSHA != masterSHA || mainSnap.BaseTipSHA != masterSHA || mainSnap.MergeBaseSHA != masterSHA {
		t.Fatalf("main metadata = %+v", mainSnap)
	}
	if len(mainSnap.Changed) != 0 {
		t.Fatalf("main Changed = %v, want empty", mainSnap.Changed)
	}

	// Same linked worktree after deleting untracked file and detaching HEAD.
	if err := os.Remove(filepath.Join(wtDir, filepath.FromSlash(fUntracked))); err != nil {
		t.Fatal(err)
	}
	navsyncGit(t, wtDir, "switch", "--detach", masterSHA)
	detached, err := ReadGit(context.Background(), wtDir, "", naming)
	if err != nil {
		t.Fatalf("ReadGit detached: %v", err)
	}
	if detached.Branch != "" {
		t.Fatalf("detached Branch = %q, want empty", detached.Branch)
	}
	if detached.HeadSHA != masterSHA || detached.BaseTipSHA != masterSHA || detached.MergeBaseSHA != masterSHA {
		t.Fatalf("detached metadata = %+v", detached)
	}
	if len(detached.Changed) != 0 {
		t.Fatalf("detached Changed = %v, want empty", detached.Changed)
	}
	navsyncAssertMap(t, "detached Current", detached.Current, map[finsql.ObjectKey]GitFile{
		navsyncKey("Table", 50001): {Path: fBase, Text: base1, Name: "Base"},
		navsyncKey("Table", 50003): {Path: fMasterNew, Text: masterNew, Name: "Master New"},
	})

	// Switch from detached HEAD to a new branch in the same folder.
	navsyncGit(t, wtDir, "switch", "-c", "feature/orders2", featureSHA)
	switched, err := ReadGit(context.Background(), wtDir, "", naming)
	if err != nil {
		t.Fatalf("ReadGit switched: %v", err)
	}
	if switched.Branch != "feature/orders2" || switched.HeadSHA != featureSHA {
		t.Fatalf("switched metadata = %+v", switched)
	}
	wantSwitchedChanged := []finsql.ObjectKey{navsyncKey("Codeunit", 50002)}
	if !reflect.DeepEqual(switched.Changed, wantSwitchedChanged) {
		t.Fatalf("switched Changed = %v, want %v", switched.Changed, wantSwitchedChanged)
	}
}

func TestReadGitNoFalseChangesFromMasterAdvancePureRenameAndRevertedEdit(t *testing.T) {
	repo := navsyncInitRepo(t)
	naming := navsyncNaming()

	fBase := naming.FormatFilename("Table", 50001, "Base")
	fHelper := naming.FormatFilename("Codeunit", 50002, "Helper")
	base0 := navsyncObject("Table", 50001, "Base", "v0")
	helper0 := navsyncObject("Codeunit", 50002, "Helper", "v0")
	navsyncWriteFile(t, repo, fBase, base0)
	navsyncWriteFile(t, repo, fHelper, helper0)
	commonSHA := navsyncCommitAll(t, repo, "common")

	navsyncGit(t, repo, "switch", "-c", "feature/orders")
	navsyncGit(t, repo, "switch", "master")
	baseMaster := navsyncObject("Table", 50001, "Base", "master only")
	fNew := naming.FormatFilename("Table", 50003, "New")
	newObj := navsyncObject("Table", 50003, "New", "master new")
	navsyncWriteFile(t, repo, fBase, baseMaster)
	navsyncWriteFile(t, repo, fNew, newObj)
	masterSHA := navsyncCommitAll(t, repo, "master advanced")
	navsyncGit(t, repo, "switch", "feature/orders")

	// Pure path rename with identical text is not a change.
	if err := os.MkdirAll(filepath.Join(repo, "nested"), 0o755); err != nil {
		t.Fatal(err)
	}
	navsyncGit(t, repo, "mv", "--", fHelper, "nested/"+fHelper)

	// Stage an edit, then return the saved worktree file to the merge-base text.
	baseTemp := navsyncObject("Table", 50001, "Base", "staged only")
	navsyncWriteFile(t, repo, fBase, baseTemp)
	navsyncGit(t, repo, "add", "--", fBase)
	navsyncWriteFile(t, repo, fBase, base0)

	snap, err := ReadGit(context.Background(), repo, "", naming)
	if err != nil {
		t.Fatalf("ReadGit: %v", err)
	}
	if snap.HeadSHA != commonSHA || snap.BaseTipSHA != masterSHA || snap.MergeBaseSHA != commonSHA {
		t.Fatalf("metadata = head:%s base:%s merge:%s", snap.HeadSHA, snap.BaseTipSHA, snap.MergeBaseSHA)
	}
	if len(snap.Changed) != 0 {
		t.Fatalf("Changed = %v, want no false changes", snap.Changed)
	}
	navsyncAssertMap(t, "Current", snap.Current, map[finsql.ObjectKey]GitFile{
		navsyncKey("Table", 50001):    {Path: fBase, Text: base0, Name: "Base"},
		navsyncKey("Codeunit", 50002): {Path: "nested/" + fHelper, Text: helper0, Name: "Helper"},
	})
	navsyncAssertMap(t, "Base", snap.Base, map[finsql.ObjectKey]GitFile{
		navsyncKey("Table", 50001):    {Path: fBase, Text: baseMaster, Name: "Base"},
		navsyncKey("Codeunit", 50002): {Path: fHelper, Text: helper0, Name: "Helper"},
		navsyncKey("Table", 50003):    {Path: fNew, Text: newObj, Name: "New"},
	})
}

func TestReadGitRejectsInvalidRefsAndUnrelatedHistoryWithoutFallback(t *testing.T) {
	repo := navsyncInitRepo(t)
	naming := navsyncNaming()
	navsyncWriteFile(t, repo, naming.FormatFilename("Table", 50001, "Base"), navsyncObject("Table", 50001, "Base", "v0"))
	navsyncCommitAll(t, repo, "master")

	for _, ref := range []string{
		"--help", "-master", "master..HEAD", "master~1", "master^{commit}",
		" master", "master ", "bad ref", "/master", "master/", "foo.lock",
		"a@{1}", "foo\\bar", "foo:bar", "foo?bar", "foo*bar", ".hidden",
	} {
		if _, err := ReadGit(context.Background(), repo, ref, naming); err == nil {
			t.Fatalf("invalid base ref %q was accepted", ref)
		}
	}
	if _, err := ReadGit(context.Background(), repo, "refs/heads/no-such", naming); err == nil {
		t.Fatal("missing base ref was accepted")
	}

	navsyncGit(t, repo, "checkout", "--orphan", "unrelated")
	navsyncGit(t, repo, "rm", "-rf", "--", ".")
	navsyncWriteFile(t, repo, naming.FormatFilename("Codeunit", 50100, "Orphan"), navsyncObject("Codeunit", 50100, "Orphan", "orphan"))
	navsyncCommitAll(t, repo, "unrelated root")
	if _, err := ReadGit(context.Background(), repo, "master", naming); err == nil {
		t.Fatal("unrelated history unexpectedly fell back to base tip")
	} else if !strings.Contains(strings.ToLower(err.Error()), "common ancestor") {
		t.Fatalf("unrelated history error = %v, want no common ancestor", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ReadGit(ctx, repo, "master", naming); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled ReadGit error = %v, want context.Canceled", err)
	}
}

func TestReadGitRejectsUnresolvedMerge(t *testing.T) {
	repo := navsyncInitRepo(t)
	naming := navsyncNaming()
	f := naming.FormatFilename("Codeunit", 50010, "Conflict")
	navsyncWriteFile(t, repo, f, navsyncObject("Codeunit", 50010, "Conflict", "base"))
	navsyncCommitAll(t, repo, "base")

	navsyncGit(t, repo, "switch", "-c", "feature")
	navsyncWriteFile(t, repo, f, navsyncObject("Codeunit", 50010, "Conflict", "feature"))
	navsyncCommitAll(t, repo, "feature")

	navsyncGit(t, repo, "switch", "master")
	navsyncWriteFile(t, repo, f, navsyncObject("Codeunit", 50010, "Conflict", "master"))
	navsyncCommitAll(t, repo, "master")

	if err := navsyncGitError(repo, "merge", "feature"); err == nil {
		t.Fatal("merge unexpectedly succeeded")
	}
	if out := strings.TrimSpace(navsyncGit(t, repo, "ls-files", "--unmerged")); out == "" {
		t.Fatal("merge left no unmerged entries")
	}
	if _, err := ReadGit(context.Background(), repo, "", naming); err == nil {
		t.Fatal("ReadGit accepted unresolved merge index")
	} else if !strings.Contains(strings.ToLower(err.Error()), "unresolved") {
		t.Fatalf("unresolved merge error = %v", err)
	}
}

func TestReadGitRejectsDuplicateAndInvalidObjectFiles(t *testing.T) {
	naming := navsyncNaming()
	cases := []struct {
		name    string
		setup   func(t *testing.T, repo string)
		wantErr string
	}{
		{
			name: "duplicate key in worktree",
			setup: func(t *testing.T, repo string) {
				navsyncWriteFile(t, repo, naming.FormatFilename("Table", 50000, "Base"), navsyncObject("Table", 50000, "Base", "v0"))
				navsyncCommitAll(t, repo, "base")
				navsyncWriteFile(t, repo, "custom.navobj", navsyncObject("Table", 50000, "Other Name", "duplicate"))
			},
			wantErr: "duplicate",
		},
		{
			name: "invalid header",
			setup: func(t *testing.T, repo string) {
				navsyncWriteFile(t, repo, naming.FormatFilename("Table", 50000, "Base"), "not a NAV object\n")
				navsyncCommitAll(t, repo, "bad")
			},
			wantErr: "invalid NAV object header",
		},
		{
			name: "filename name conflicts with header",
			setup: func(t *testing.T, repo string) {
				navsyncWriteFile(t, repo, naming.FormatFilename("Table", 50000, "Expected"), navsyncObject("Table", 50000, "Actual", "v0"))
				navsyncCommitAll(t, repo, "conflict")
			},
			wantErr: "conflicts",
		},
		{
			name: "filename key conflicts with header",
			setup: func(t *testing.T, repo string) {
				navsyncWriteFile(t, repo, naming.FormatFilename("Table", 50000, "Base"), navsyncObject("Table", 50001, "Base", "v0"))
				navsyncCommitAll(t, repo, "conflict")
			},
			wantErr: "filename names",
		},
		{
			name: "empty object name",
			setup: func(t *testing.T, repo string) {
				navsyncWriteFile(t, repo, naming.FormatFilename("Table", 50000, "Base"), "OBJECT Table 50000   \n{\n}\n")
				navsyncCommitAll(t, repo, "bad")
			},
			wantErr: "invalid NAV object header",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := navsyncInitRepo(t)
			tc.setup(t, repo)
			_, err := ReadGit(context.Background(), repo, "", naming)
			if err == nil {
				t.Fatal("ReadGit accepted invalid object files")
			}
			if !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(tc.wantErr)) {
				t.Fatalf("error = %v, want substring %q", err, tc.wantErr)
			}
		})
	}
}

func TestReadGitRejectsSymlinkTreeEntry(t *testing.T) {
	repo := navsyncInitRepo(t)
	naming := navsyncNaming()
	navsyncWriteFile(t, repo, naming.FormatFilename("Table", 50000, "Base"), navsyncObject("Table", 50000, "Base", "v0"))
	navsyncCommitAll(t, repo, "base")

	cmd := exec.Command("git", "hash-object", "-w", "--stdin")
	cmd.Dir = repo
	cmd.Stdin = strings.NewReader("../outside.navobj")
	oidOut, err := cmd.Output()
	if err != nil {
		t.Fatalf("git hash-object: %v", err)
	}
	oid := strings.TrimSpace(string(oidOut))
	linkPath := naming.FormatFilename("Table", 50009, "Secret")
	navsyncGit(t, repo, "update-index", "--add", "--cacheinfo", "120000,"+oid+","+linkPath)
	navsyncGit(t, repo, "commit", "-m", "symlink entry")

	if _, err := ReadGit(context.Background(), repo, "", naming); err == nil {
		t.Fatal("ReadGit accepted a symlink git tree entry")
	} else if !strings.Contains(strings.ToLower(err.Error()), "mode 120000") {
		t.Fatalf("symlink tree error = %v", err)
	}
}

func TestReadGitRejectsSymlinkObjectFile(t *testing.T) {
	repo := navsyncInitRepo(t)
	naming := navsyncNaming()
	navsyncWriteFile(t, repo, naming.FormatFilename("Table", 50000, "Base"), navsyncObject("Table", 50000, "Base", "v0"))
	navsyncCommitAll(t, repo, "base")

	outsideDir := t.TempDir()
	outside := filepath.Join(outsideDir, naming.FormatFilename("Table", 50009, "Secret"))
	if err := os.WriteFile(outside, []byte(navsyncObject("Table", 50009, "Secret", "outside")), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(repo, naming.FormatFilename("Table", 50009, "Secret"))
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if _, err := ReadGit(context.Background(), repo, "", naming); err == nil {
		t.Fatal("ReadGit followed symlink object file")
	} else if !strings.Contains(strings.ToLower(err.Error()), "symlink") {
		t.Fatalf("symlink error = %v", err)
	}
}
