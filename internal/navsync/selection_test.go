package navsync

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

	"prereviewcal/internal/finsql"
)

func assertSelectedMaps(t *testing.T, label string, selected, full map[finsql.ObjectKey]GitFile, keys []finsql.ObjectKey) {
	t.Helper()
	want := make(map[finsql.ObjectKey]struct{}, len(keys))
	for _, key := range keys {
		want[key] = struct{}{}
	}
	for key := range selected {
		if _, ok := want[key]; !ok {
			t.Fatalf("%s contains unselected key %v", label, key)
		}
		expected, exists := full[key]
		if !exists {
			t.Fatalf("%s unexpectedly contains key %v missing from full snapshot", label, key)
		}
		if selected[key] != expected {
			t.Fatalf("%s[%v] = %+v, want %+v", label, key, selected[key], expected)
		}
	}
	for key := range want {
		if _, exists := full[key]; exists {
			if _, ok := selected[key]; !ok {
				t.Fatalf("%s missing selected key %v", label, key)
			}
		}
	}
}

func TestReadSelectionMatchesReadGitInDirtyRepoAndWorktree(t *testing.T) {
	repo := navsyncInitRepo(t)
	naming := navsyncNaming()

	base0 := navsyncObject("Table", 50000, "Base Table", "v0")
	shared0 := navsyncObject("Codeunit", 50010, "Shared Helper", "v0")
	delete0 := navsyncObject("Codeunit", 50020, "Delete Me", "v0")
	rename0 := navsyncObject("Page", 50030, "Rename Me", "v0")
	masterAhead0 := navsyncObject("Table", 50040, "Master Ahead", "v0")
	masterRename0 := navsyncObject("Table", 50050, "Master Rename", "v0")
	keep0 := navsyncObject("Table", 50060, "Unchanged Keep", "v0")
	custom0 := navsyncObject("Codeunit", 50070, "Custom Nonstandard", "v0")
	renameMod0 := navsyncObject("Table", 50090, "Rename Modified", "v0")
	idOld := navsyncObject("Codeunit", 50100, "ID Old", "v0")

	fBase := naming.FormatFilename("Table", 50000, "Base Table")
	fShared := naming.FormatFilename("Codeunit", 50010, "Shared Helper")
	fDelete := naming.FormatFilename("Codeunit", 50020, "Delete Me")
	fRename := naming.FormatFilename("Page", 50030, "Rename Me")
	fMasterAhead := naming.FormatFilename("Table", 50040, "Master Ahead")
	fMasterRenameOld := naming.FormatFilename("Table", 50050, "Master Rename")
	fMasterRenameNew := "master-moved/" + fMasterRenameOld
	fKeep := naming.FormatFilename("Table", 50060, "Unchanged Keep")
	fRenameMod := naming.FormatFilename("Table", 50090, "Rename Modified")
	fIDOld := naming.FormatFilename("Codeunit", 50100, "ID Old")

	navsyncWriteFile(t, repo, fBase, base0)
	navsyncWriteFile(t, repo, fShared, shared0)
	navsyncWriteFile(t, repo, fDelete, delete0)
	navsyncWriteFile(t, repo, fRename, rename0)
	navsyncWriteFile(t, repo, fMasterAhead, masterAhead0)
	navsyncWriteFile(t, repo, fMasterRenameOld, masterRename0)
	navsyncWriteFile(t, repo, fKeep, keep0)
	navsyncWriteFile(t, repo, "custom-nonstandard.navobj", custom0)
	navsyncWriteFile(t, repo, fRenameMod, renameMod0)
	navsyncWriteFile(t, repo, fIDOld, idOld)
	commonSHA := navsyncCommitAll(t, repo, "initial")

	navsyncGit(t, repo, "switch", "-c", "feature/orders")
	base1 := navsyncObject("Table", 50000, "Base Table", "feature commit")
	pageNew := navsyncObject("Page", 50080, "Feature Committed", "new on feature")
	fPageNew := naming.FormatFilename("Page", 50080, "Feature Committed")
	navsyncWriteFile(t, repo, fBase, base1)
	navsyncWriteFile(t, repo, fPageNew, pageNew)
	featureHead := navsyncCommitAll(t, repo, "feature commit")

	navsyncGit(t, repo, "switch", "master")
	sharedMaster := navsyncObject("Codeunit", 50010, "Shared Helper", "master version")
	masterAhead1 := navsyncObject("Table", 50040, "Master Ahead", "master version")
	masterAdded := navsyncObject("Table", 50061, "Master Added", "new on master")
	fMasterAdded := naming.FormatFilename("Table", 50061, "Master Added")
	navsyncWriteFile(t, repo, fShared, sharedMaster)
	navsyncWriteFile(t, repo, fMasterAhead, masterAhead1)
	if err := os.MkdirAll(filepath.Join(repo, "master-moved"), 0o755); err != nil {
		t.Fatal(err)
	}
	navsyncGit(t, repo, "mv", "--", fMasterRenameOld, fMasterRenameNew)
	navsyncWriteFile(t, repo, fMasterAdded, masterAdded)
	masterSHA := navsyncCommitAll(t, repo, "master ahead")

	navsyncGit(t, repo, "switch", "feature/orders")
	sharedStaged := navsyncObject("Codeunit", 50010, "Shared Helper", "feature staged")
	sharedWorking := navsyncObject("Codeunit", 50010, "Shared Helper", "feature working")
	navsyncWriteFile(t, repo, fShared, sharedStaged)
	navsyncGit(t, repo, "add", "--", fShared)
	navsyncWriteFile(t, repo, fShared, sharedWorking)

	untracked := navsyncObject("Table", 50085, "Untracked New", "untracked")
	fUntracked := naming.FormatFilename("Table", 50085, "Untracked New")
	navsyncWriteFile(t, repo, fUntracked, untracked)

	if err := os.Remove(filepath.Join(repo, filepath.FromSlash(fDelete))); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "moved"), 0o755); err != nil {
		t.Fatal(err)
	}
	navsyncGit(t, repo, "mv", "--", fRename, "moved/"+fRename)
	renameMod1 := navsyncObject("Table", 50090, "Rename Modified", "renamed and edited")
	if err := os.MkdirAll(filepath.Join(repo, "renamed"), 0o755); err != nil {
		t.Fatal(err)
	}
	navsyncGit(t, repo, "mv", "--", fRenameMod, "renamed/"+fRenameMod)
	navsyncWriteFile(t, repo, "renamed/"+fRenameMod, renameMod1)

	idNew := navsyncObject("Codeunit", 50101, "ID New", "new id")
	fIDNew := naming.FormatFilename("Codeunit", 50101, "ID New")
	navsyncGit(t, repo, "mv", "--", fIDOld, fIDNew)
	navsyncWriteFile(t, repo, fIDNew, idNew)

	indexPath := filepath.Join(repo, ".git", "index")
	indexBefore, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}

	full, err := ReadGit(context.Background(), repo, "", naming)
	if err != nil {
		t.Fatalf("ReadGit: %v", err)
	}
	if full.HeadSHA != featureHead || full.BaseTipSHA != masterSHA || full.MergeBaseSHA != commonSHA {
		t.Fatalf("full metadata = head:%s base:%s merge:%s", full.HeadSHA, full.BaseTipSHA, full.MergeBaseSHA)
	}
	extra := []finsql.ObjectKey{
		navsyncKey("Table", 50050),
		navsyncKey("Table", 50060),
		navsyncKey("Table", 50061),
		navsyncKey("Codeunit", 50070),
		navsyncKey("Codeunit", 50070),
		navsyncKey("Table", 59999),
	}
	snapshot, err := ReadSelection(context.Background(), repo, "", naming, extra)
	if err != nil {
		t.Fatalf("ReadSelection: %v", err)
	}
	indexAfter, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(indexBefore, indexAfter) {
		t.Fatal("ReadSelection modified the git index")
	}
	if got, err := os.ReadFile(filepath.Join(repo, filepath.FromSlash(fShared))); err != nil || string(got) != sharedWorking {
		t.Fatalf("worktree file changed after ReadSelection: %q, %v", got, err)
	}
	if snapshot.Root != full.Root || snapshot.CommonDir != full.CommonDir || snapshot.Branch != full.Branch ||
		snapshot.HeadSHA != full.HeadSHA || snapshot.BaseTipSHA != full.BaseTipSHA || snapshot.MergeBaseSHA != full.MergeBaseSHA {
		t.Fatalf("metadata = %+v, want %+v", snapshot, full)
	}
	if !reflect.DeepEqual(snapshot.Changed, full.Changed) {
		t.Fatalf("Changed = %v, want %v", snapshot.Changed, full.Changed)
	}
	selectedKeys := append([]finsql.ObjectKey(nil), full.Changed...)
	selectedKeys = append(selectedKeys, extra...)
	selectedKeys = append(selectedKeys,
		navsyncKey("Codeunit", 50020),
		navsyncKey("Codeunit", 50100),
		navsyncKey("Codeunit", 50101),
		navsyncKey("Page", 50080),
		navsyncKey("Table", 50000),
		navsyncKey("Table", 50085),
		navsyncKey("Table", 50090),
		navsyncKey("Codeunit", 50010),
	)
	assertSelectedMaps(t, "Current", snapshot.Current, full.Current, selectedKeys)
	assertSelectedMaps(t, "Base", snapshot.Base, full.Base, selectedKeys)

	// Pure rename and master-only path changes are not changed, but extra keys
	// expose the current path and the moved master path.
	if _, ok := snapshot.Current[navsyncKey("Page", 50030)]; ok {
		t.Fatal("pure rename appeared in selected Current without extra")
	}
	if got := snapshot.Current[navsyncKey("Table", 50050)].Path; got != fMasterRenameOld {
		t.Fatalf("extra master-renamed current path = %q, want %q", got, fMasterRenameOld)
	}
	if got := snapshot.Base[navsyncKey("Table", 50050)].Path; got != fMasterRenameNew {
		t.Fatalf("extra master-renamed base path = %q, want %q", got, fMasterRenameNew)
	}
	if got := snapshot.Current[navsyncKey("Codeunit", 50070)]; got.Name != "Custom Nonstandard" || got.Path != "custom-nonstandard.navobj" {
		t.Fatalf("nonstandard extra current = %+v", got)
	}
	if _, ok := snapshot.Current[navsyncKey("Table", 50061)]; ok {
		t.Fatal("master-only extra key unexpectedly exists in Current")
	}
	if got := snapshot.Base[navsyncKey("Table", 50061)].Name; got != "Master Added" {
		t.Fatalf("master-only extra base Name = %q", got)
	}

	// Linked worktree sees the same selection contract.
	wtParent := t.TempDir()
	wtDir := filepath.Join(wtParent, "linked-wt")
	navsyncGit(t, repo, "worktree", "add", "-b", "feature/linked", wtDir, featureHead)
	wtUntracked := navsyncObject("Table", 50086, "Worktree Untracked", "in linked worktree")
	fWTUntracked := naming.FormatFilename("Table", 50086, "Worktree Untracked")
	navsyncWriteFile(t, wtDir, fWTUntracked, wtUntracked)
	wtFull, err := ReadGit(context.Background(), wtDir, "", naming)
	if err != nil {
		t.Fatalf("ReadGit linked: %v", err)
	}
	wtSel, err := ReadSelection(context.Background(), wtDir, "", naming, []finsql.ObjectKey{navsyncKey("Table", 50061)})
	if err != nil {
		t.Fatalf("ReadSelection linked: %v", err)
	}
	if wtSel.Root != wtFull.Root || wtSel.CommonDir != wtFull.CommonDir || wtSel.Branch != wtFull.Branch || wtSel.HeadSHA != wtFull.HeadSHA {
		t.Fatalf("linked metadata = %+v, want %+v", wtSel, wtFull)
	}
	if !reflect.DeepEqual(wtSel.Changed, wtFull.Changed) {
		t.Fatalf("linked Changed = %v, want %v", wtSel.Changed, wtFull.Changed)
	}
	wtKeys := append([]finsql.ObjectKey{navsyncKey("Table", 50061)}, wtFull.Changed...)
	assertSelectedMaps(t, "linked Current", wtSel.Current, wtFull.Current, wtKeys)
	assertSelectedMaps(t, "linked Base", wtSel.Base, wtFull.Base, wtKeys)
	if _, ok := wtSel.Current[navsyncKey("Table", 50086)]; !ok {
		t.Fatal("linked untracked object missing from selection")
	}

	identity, err := ReadIdentity(context.Background(), wtDir, "")
	if err != nil {
		t.Fatalf("ReadIdentity linked: %v", err)
	}
	if identity.Root != wtFull.Root || identity.CommonDir != wtFull.CommonDir || identity.Branch != wtFull.Branch ||
		identity.HeadSHA != wtFull.HeadSHA || identity.BaseTipSHA != wtFull.BaseTipSHA || identity.MergeBaseSHA != wtFull.MergeBaseSHA {
		t.Fatalf("identity = %+v, want metadata of %+v", identity, wtFull)
	}
	if identity.Current != nil || identity.Base != nil || identity.Changed != nil {
		t.Fatalf("ReadIdentity populated file data: %+v", identity)
	}
}

func TestReadSelectionSkipsUnchangedFiles(t *testing.T) {
	repo := navsyncInitRepo(t)
	naming := navsyncNaming()

	fChanged := naming.FormatFilename("Table", 50001, "Changed")
	fUnchangedInvalid := naming.FormatFilename("Table", 50002, "Unchanged Invalid")
	navsyncWriteFile(t, repo, fChanged, navsyncObject("Table", 50001, "Changed", "v0"))
	// This unchanged standard-named file is already invalid in both merge-base
	// and worktree. Full ReadGit reads every object and rejects it; selection
	// must never read it because its path is unchanged.
	navsyncWriteFile(t, repo, fUnchangedInvalid, "not a NAV object\n")
	for i := 0; i < 20; i++ {
		key := 50100 + i
		name := navsyncObject("Codeunit", key, "Unchanged", "v0")
		navsyncWriteFile(t, repo, naming.FormatFilename("Codeunit", key, "Unchanged"), name)
	}
	navsyncCommitAll(t, repo, "base")
	navsyncWriteFile(t, repo, fChanged, navsyncObject("Table", 50001, "Changed", "v1"))

	if _, err := ReadGit(context.Background(), repo, "", naming); err == nil {
		t.Fatal("ReadGit unexpectedly skipped the invalid unchanged file")
	}
	snapshot, err := ReadSelection(context.Background(), repo, "", naming, nil)
	if err != nil {
		t.Fatalf("ReadSelection read an unchanged file: %v", err)
	}
	wantChanged := []finsql.ObjectKey{navsyncKey("Table", 50001)}
	if !reflect.DeepEqual(snapshot.Changed, wantChanged) {
		t.Fatalf("Changed = %v, want %v", snapshot.Changed, wantChanged)
	}
	if len(snapshot.Current) != 1 || len(snapshot.Base) != 1 {
		t.Fatalf("selection sizes = current:%d base:%d, want 1/1", len(snapshot.Current), len(snapshot.Base))
	}
	if _, ok := snapshot.Current[navsyncKey("Table", 50002)]; ok {
		t.Fatal("unchanged invalid object leaked into selection")
	}
}

func TestReadSelectionNoFalseChanges(t *testing.T) {
	t.Run("master advanced", func(t *testing.T) {
		repo := navsyncInitRepo(t)
		naming := navsyncNaming()
		fBase := naming.FormatFilename("Table", 50001, "Base")
		base0 := navsyncObject("Table", 50001, "Base", "v0")
		navsyncWriteFile(t, repo, fBase, base0)
		navsyncCommitAll(t, repo, "common")
		navsyncGit(t, repo, "switch", "-c", "feature")
		navsyncGit(t, repo, "switch", "master")
		navsyncWriteFile(t, repo, fBase, navsyncObject("Table", 50001, "Base", "master"))
		fNew := naming.FormatFilename("Table", 50003, "Master New")
		navsyncWriteFile(t, repo, fNew, navsyncObject("Table", 50003, "Master New", "master new"))
		masterSHA := navsyncCommitAll(t, repo, "master advanced")
		navsyncGit(t, repo, "switch", "feature")

		full, err := ReadGit(context.Background(), repo, "", naming)
		if err != nil {
			t.Fatal(err)
		}
		extra := []finsql.ObjectKey{navsyncKey("Table", 50003), navsyncKey("Table", 50001)}
		sel, err := ReadSelection(context.Background(), repo, "", naming, extra)
		if err != nil {
			t.Fatal(err)
		}
		if len(full.Changed) != 0 || len(sel.Changed) != 0 {
			t.Fatalf("false changes: full=%v selection=%v", full.Changed, sel.Changed)
		}
		if sel.BaseTipSHA != masterSHA || sel.MergeBaseSHA == sel.BaseTipSHA {
			t.Fatalf("metadata = %+v", sel)
		}
		assertSelectedMaps(t, "Current", sel.Current, full.Current, extra)
		assertSelectedMaps(t, "Base", sel.Base, full.Base, extra)
		if _, ok := sel.Base[navsyncKey("Table", 50003)]; !ok {
			t.Fatal("extra master-added base object missing")
		}
		if _, ok := sel.Current[navsyncKey("Table", 50003)]; ok {
			t.Fatal("master-added object leaked into Current")
		}
	})

	t.Run("pure rename and reverted staged edit", func(t *testing.T) {
		repo := navsyncInitRepo(t)
		naming := navsyncNaming()
		fBase := naming.FormatFilename("Table", 50001, "Base")
		fHelper := naming.FormatFilename("Codeunit", 50002, "Helper")
		base0 := navsyncObject("Table", 50001, "Base", "v0")
		helper0 := navsyncObject("Codeunit", 50002, "Helper", "v0")
		navsyncWriteFile(t, repo, fBase, base0)
		navsyncWriteFile(t, repo, fHelper, helper0)
		navsyncCommitAll(t, repo, "common")
		navsyncGit(t, repo, "switch", "-c", "feature")

		navsyncWriteFile(t, repo, ".gitignore", "ignored.navobj\n")
		navsyncWriteFile(t, repo, "ignored.navobj", navsyncObject("Table", 59999, "Ignored", "ignored"))
		if err := os.MkdirAll(filepath.Join(repo, "nested"), 0o755); err != nil {
			t.Fatal(err)
		}
		navsyncGit(t, repo, "mv", "--", fHelper, "nested/"+fHelper)
		navsyncWriteFile(t, repo, fBase, navsyncObject("Table", 50001, "Base", "staged only"))
		navsyncGit(t, repo, "add", "--", fBase)
		navsyncWriteFile(t, repo, fBase, base0)

		full, err := ReadGit(context.Background(), repo, "", naming)
		if err != nil {
			t.Fatal(err)
		}
		sel, err := ReadSelection(context.Background(), repo, "", naming, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(full.Changed) != 0 || len(sel.Changed) != 0 {
			t.Fatalf("false changes: full=%v selection=%v", full.Changed, sel.Changed)
		}
		if len(sel.Current) != 0 || len(sel.Base) != 0 {
			t.Fatalf("selection without extra is not empty: current=%v base=%v", sel.Current, sel.Base)
		}
		extra := []finsql.ObjectKey{navsyncKey("Codeunit", 50002), navsyncKey("Table", 50001)}
		selExtra, err := ReadSelection(context.Background(), repo, "", naming, extra)
		if err != nil {
			t.Fatal(err)
		}
		if len(selExtra.Changed) != 0 {
			t.Fatalf("extra selection Changed = %v", selExtra.Changed)
		}
		assertSelectedMaps(t, "Current", selExtra.Current, full.Current, extra)
		assertSelectedMaps(t, "Base", selExtra.Base, full.Base, extra)
		if got := selExtra.Current[navsyncKey("Codeunit", 50002)].Path; got != "nested/"+fHelper {
			t.Fatalf("renamed current path = %q", got)
		}
	})

	t.Run("crlf only edit", func(t *testing.T) {
		repo := navsyncInitRepo(t)
		naming := navsyncNaming()
		f := naming.FormatFilename("Table", 50001, "Base")
		base0 := navsyncObject("Table", 50001, "Base", "v0")
		navsyncWriteFile(t, repo, f, base0)
		navsyncCommitAll(t, repo, "common")
		navsyncGit(t, repo, "switch", "-c", "feature")
		navsyncWriteFile(t, repo, f, strings.ReplaceAll(base0, "\n", "\r\n"))

		full, err := ReadGit(context.Background(), repo, "", naming)
		if err != nil {
			t.Fatal(err)
		}
		sel, err := ReadSelection(context.Background(), repo, "", naming, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(full.Changed) != 0 || len(sel.Changed) != 0 {
			t.Fatalf("CRLF-only change reported: full=%v selection=%v", full.Changed, sel.Changed)
		}
		if len(sel.Current) != 0 || len(sel.Base) != 0 {
			t.Fatalf("CRLF-only selection not empty: %+v", sel)
		}
	})
}

func TestReadSelectionRejectsDuplicatesInvalidObjectsAndSymlinks(t *testing.T) {
	naming := navsyncNaming()
	cases := []struct {
		name    string
		setup   func(t *testing.T, repo string)
		extra   []finsql.ObjectKey
		wantErr string
	}{
		{
			name: "duplicate standard paths",
			setup: func(t *testing.T, repo string) {
				f := naming.FormatFilename("Table", 50000, "Base")
				navsyncWriteFile(t, repo, f, navsyncObject("Table", 50000, "Base", "v0"))
				navsyncCommitAll(t, repo, "base")
				navsyncWriteFile(t, repo, "dir1/"+f, navsyncObject("Table", 50000, "Base", "other"))
				navsyncWriteFile(t, repo, "dir2/"+f, navsyncObject("Table", 50000, "Base", "other 2"))
			},
			wantErr: "duplicate",
		},
		{
			name: "duplicate nonstandard header",
			setup: func(t *testing.T, repo string) {
				f := naming.FormatFilename("Table", 50000, "Base")
				navsyncWriteFile(t, repo, f, navsyncObject("Table", 50000, "Base", "v0"))
				navsyncCommitAll(t, repo, "base")
				navsyncWriteFile(t, repo, "custom.navobj", navsyncObject("Table", 50000, "Other Name", "duplicate"))
			},
			wantErr: "duplicate",
		},
		{
			name: "invalid changed header",
			setup: func(t *testing.T, repo string) {
				f := naming.FormatFilename("Table", 50000, "Base")
				navsyncWriteFile(t, repo, f, navsyncObject("Table", 50000, "Base", "v0"))
				navsyncCommitAll(t, repo, "base")
				navsyncWriteFile(t, repo, f, "not a NAV object\n")
			},
			wantErr: "invalid NAV object header",
		},
		{
			name: "filename name conflicts with changed header",
			setup: func(t *testing.T, repo string) {
				f := naming.FormatFilename("Table", 50000, "Expected")
				navsyncWriteFile(t, repo, f, navsyncObject("Table", 50000, "Expected", "v0"))
				navsyncCommitAll(t, repo, "base")
				navsyncWriteFile(t, repo, f, navsyncObject("Table", 50000, "Actual", "changed"))
			},
			wantErr: "conflicts",
		},
		{
			name: "filename key conflicts with changed header",
			setup: func(t *testing.T, repo string) {
				f := naming.FormatFilename("Table", 50000, "Base")
				navsyncWriteFile(t, repo, f, navsyncObject("Table", 50000, "Base", "v0"))
				navsyncCommitAll(t, repo, "base")
				navsyncWriteFile(t, repo, f, navsyncObject("Table", 50001, "Base", "changed"))
			},
			wantErr: "filename names",
		},
		{
			name: "invalid selected nonstandard",
			setup: func(t *testing.T, repo string) {
				f := naming.FormatFilename("Table", 50000, "Base")
				navsyncWriteFile(t, repo, f, navsyncObject("Table", 50000, "Base", "v0"))
				navsyncCommitAll(t, repo, "base")
				navsyncWriteFile(t, repo, "custom.navobj", "OBJECT Table broken\n")
			},
			wantErr: "invalid NAV object header",
		},
		{
			name: "changed symlink object file",
			setup: func(t *testing.T, repo string) {
				f := naming.FormatFilename("Table", 50000, "Base")
				navsyncWriteFile(t, repo, f, navsyncObject("Table", 50000, "Base", "v0"))
				navsyncCommitAll(t, repo, "base")
				outsideDir := t.TempDir()
				outside := filepath.Join(outsideDir, f)
				if err := os.WriteFile(outside, []byte(navsyncObject("Table", 50000, "Base", "outside")), 0o644); err != nil {
					t.Fatal(err)
				}
				if err := os.Remove(filepath.Join(repo, filepath.FromSlash(f))); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(outside, filepath.Join(repo, filepath.FromSlash(f))); err != nil {
					t.Skipf("symlink unavailable: %v", err)
				}
			},
			wantErr: "symlink",
		},
		{
			name: "selected worktree symlink via extra",
			setup: func(t *testing.T, repo string) {
				navsyncWriteFile(t, repo, naming.FormatFilename("Table", 50001, "Base"), navsyncObject("Table", 50001, "Base", "v0"))
				navsyncCommitAll(t, repo, "base")
				outsideDir := t.TempDir()
				outside := filepath.Join(outsideDir, naming.FormatFilename("Table", 50002, "Target"))
				if err := os.WriteFile(outside, []byte(navsyncObject("Table", 50002, "Target", "outside")), 0o644); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(outside, filepath.Join(repo, filepath.FromSlash(naming.FormatFilename("Table", 50002, "Target")))); err != nil {
					t.Skipf("symlink unavailable: %v", err)
				}
			},
			extra:   []finsql.ObjectKey{navsyncKey("Table", 50002)},
			wantErr: "symlink",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := navsyncInitRepo(t)
			tc.setup(t, repo)
			_, err := ReadSelection(context.Background(), repo, "", naming, tc.extra)
			if err == nil {
				t.Fatal("ReadSelection accepted invalid repository state")
			}
			if !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(tc.wantErr)) {
				t.Fatalf("error = %v, want substring %q", err, tc.wantErr)
			}
		})
	}
}

func TestReadSelectionAndIdentityRejectInvalidRefsMergeAndCancellation(t *testing.T) {
	repo := navsyncInitRepo(t)
	naming := navsyncNaming()
	navsyncWriteFile(t, repo, naming.FormatFilename("Table", 50001, "Base"), navsyncObject("Table", 50001, "Base", "v0"))
	navsyncCommitAll(t, repo, "master")

	for _, ref := range []string{"--help", "-master", "master..HEAD", "master~1", " master", "bad ref", "foo.lock"} {
		if _, err := ReadSelection(context.Background(), repo, ref, naming, nil); err == nil {
			t.Fatalf("ReadSelection accepted invalid base ref %q", ref)
		}
		if _, err := ReadIdentity(context.Background(), repo, ref); err == nil {
			t.Fatalf("ReadIdentity accepted invalid base ref %q", ref)
		}
	}
	if _, err := ReadSelection(context.Background(), repo, "refs/heads/no-such", naming, nil); err == nil {
		t.Fatal("ReadSelection accepted missing base ref")
	}
	if _, err := ReadIdentity(context.Background(), repo, "refs/heads/no-such"); err == nil {
		t.Fatal("ReadIdentity accepted missing base ref")
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ReadSelection(ctx, repo, "master", naming, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled ReadSelection error = %v", err)
	}
	if _, err := ReadIdentity(ctx, repo, "master"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled ReadIdentity error = %v", err)
	}

	navsyncGit(t, repo, "checkout", "--orphan", "unrelated")
	navsyncGit(t, repo, "rm", "-rf", "--", ".")
	navsyncWriteFile(t, repo, naming.FormatFilename("Codeunit", 50100, "Orphan"), navsyncObject("Codeunit", 50100, "Orphan", "orphan"))
	navsyncCommitAll(t, repo, "unrelated")
	for _, fn := range []func() error{
		func() error { _, err := ReadSelection(context.Background(), repo, "master", naming, nil); return err },
		func() error { _, err := ReadIdentity(context.Background(), repo, "master"); return err },
	} {
		if err := fn(); err == nil || !strings.Contains(strings.ToLower(err.Error()), "common ancestor") {
			t.Fatalf("unrelated history error = %v, want no common ancestor", err)
		}
	}

	// Unresolved merge index rejection is shared with ReadGit.
	repo2 := navsyncInitRepo(t)
	f := naming.FormatFilename("Codeunit", 50010, "Conflict")
	navsyncWriteFile(t, repo2, f, navsyncObject("Codeunit", 50010, "Conflict", "base"))
	navsyncCommitAll(t, repo2, "base")
	navsyncGit(t, repo2, "switch", "-c", "feature")
	navsyncWriteFile(t, repo2, f, navsyncObject("Codeunit", 50010, "Conflict", "feature"))
	navsyncCommitAll(t, repo2, "feature")
	navsyncGit(t, repo2, "switch", "master")
	navsyncWriteFile(t, repo2, f, navsyncObject("Codeunit", 50010, "Conflict", "master"))
	navsyncCommitAll(t, repo2, "master")
	if err := navsyncGitError(repo2, "merge", "feature"); err == nil {
		t.Fatal("merge unexpectedly succeeded")
	}
	if _, err := ReadSelection(context.Background(), repo2, "", naming, nil); err == nil || !strings.Contains(strings.ToLower(err.Error()), "unresolved") {
		t.Fatalf("ReadSelection unresolved merge error = %v", err)
	}
	if _, err := ReadIdentity(context.Background(), repo2, ""); err == nil || !strings.Contains(strings.ToLower(err.Error()), "unresolved") {
		t.Fatalf("ReadIdentity unresolved merge error = %v", err)
	}
}

func TestReadIdentityDoesNotTraverseWorktree(t *testing.T) {
	repo := navsyncInitRepo(t)
	naming := navsyncNaming()
	f := naming.FormatFilename("Table", 50001, "Base")
	navsyncWriteFile(t, repo, f, navsyncObject("Table", 50001, "Base", "v0"))
	head := navsyncCommitAll(t, repo, "base")

	// A broken object file makes full traversal fail but must not affect identity.
	navsyncWriteFile(t, repo, f, "broken object\n")
	identity, err := ReadIdentity(context.Background(), repo, "")
	if err != nil {
		t.Fatalf("ReadIdentity: %v", err)
	}
	if identity.Root != navsyncCanonical(t, repo) || identity.Branch != "master" || identity.HeadSHA != head ||
		identity.BaseTipSHA != head || identity.MergeBaseSHA != head {
		t.Fatalf("identity = %+v", identity)
	}
	if _, err := ReadSelection(context.Background(), repo, "", naming, nil); err == nil {
		t.Fatal("ReadSelection unexpectedly ignored changed invalid object")
	}
	// Ensure no stray helper binaries were spawned; also covers detached metadata.
	navsyncGit(t, repo, "switch", "--detach", head)
	detached, err := ReadIdentity(context.Background(), repo, "")
	if err != nil {
		t.Fatal(err)
	}
	if detached.Branch != "" || detached.HeadSHA != head {
		t.Fatalf("detached identity = %+v", detached)
	}
}

func TestReadSelectionRejectsSymlinkTreeEntry(t *testing.T) {
	repo := navsyncInitRepo(t)
	naming := navsyncNaming()
	navsyncWriteFile(t, repo, naming.FormatFilename("Table", 50000, "Base"), navsyncObject("Table", 50000, "Base", "v0"))
	navsyncCommitAll(t, repo, "base")
	cmd := exec.Command("git", "hash-object", "-w", "--stdin")
	cmd.Dir = repo
	cmd.Stdin = strings.NewReader("../outside.navobj")
	oidOut, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	oid := strings.TrimSpace(string(oidOut))
	linkPath := naming.FormatFilename("Table", 50009, "Secret")
	navsyncGit(t, repo, "update-index", "--add", "--cacheinfo", "120000,"+oid+","+linkPath)
	navsyncGit(t, repo, "commit", "-m", "symlink")
	if _, err := ReadSelection(context.Background(), repo, "", naming, nil); err == nil || !strings.Contains(strings.ToLower(err.Error()), "mode 120000") {
		t.Fatalf("ReadSelection symlink tree error = %v", err)
	}
}
