package workspace

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/rules"
)

const acceptanceTableID = 50990
const acceptanceCU_ID = 50991
const acceptanceField = "MyCode"

func tableSource(id int, tableName, fieldName string, length int) string {
	return fmt.Sprintf("OBJECT Table %d %s\n{\n  FIELDS\n  {\n    { 1 ; ; %s ; Code[%d] }\n  }\n  KEYS\n  {\n    { ;%s ;Clustered=Yes }\n  }\n  CODE\n  {\n    BEGIN\n    END.\n  }\n}\n",
		id, tableName, fieldName, length, fieldName)
}

func codeunitSource(id, tableID int, fieldName string) string {
	return fmt.Sprintf("OBJECT Codeunit %d Trunc Test\n{\n  CODE\n  {\n    PROCEDURE TestAssign@1();\n    VAR\n      Rec%d@1000 : Record %d;\n    BEGIN\n      Rec%d.%s := '123456789012345';\n    END;\n\n    BEGIN\n    END.\n  }\n}\n",
		id, tableID, tableID, tableID, fieldName)
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func hasObjectKey(keys []ObjectKey, objectType string, id int) bool {
	want := ObjectKey{Type: CanonicalObjectType(objectType), ID: id}
	for _, k := range keys {
		if k == want {
			return true
		}
	}
	return false
}

func containsString(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

func cal059Count(t *testing.T, src []byte, cfg *config.Config, snap *Snapshot) int {
	t.Helper()
	res, err := rules.ProcessWithOptions(src, cfg, snap.WorkspaceIndex(), rules.ProcessOptions{Mode: rules.ModeAnalyze})
	if err != nil {
		t.Fatalf("ProcessWithOptions: %v", err)
	}
	n := 0
	for _, d := range res.Diagnostics {
		if d.Rule == config.RuleStringTruncation {
			n++
		}
	}
	return n
}

// Key E8.1 acceptance test: an unsaved edit shrinking a field in one open
// table buffer must affect CAL059 in another open object, while old snapshots
// keep producing their original result and closing without saving reverts to
// the disk version.
func TestE81AcceptanceUnsavedTableOverlayAffectsCAL059(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Default()
	tablePath := filepath.Join(dir, "t50990 - My Table.txt")
	cuPath := filepath.Join(dir, "c50991 - Trunc Test.txt")
	tableDisk := tableSource(acceptanceTableID, "My Table", acceptanceField, 20)
	cuDisk := codeunitSource(acceptanceCU_ID, acceptanceTableID, acceptanceField)
	writeFile(t, tablePath, tableDisk)
	writeFile(t, cuPath, cuDisk)

	const tableURI = "file:///acceptance/t50990.txt"
	const cuURI = "file:///acceptance/c50991.txt"

	store := NewStore(cfg.FileNaming)
	snap1, err := store.LoadDirs(dir)
	if err != nil {
		t.Fatalf("LoadDirs: %v", err)
	}
	cuBytes := []byte(cuDisk)

	// 1. Disk-only snapshot: the 15-char literal fits Code[20].
	if n := cal059Count(t, cuBytes, cfg, snap1); n != 0 {
		t.Fatalf("snap1 CAL059 count = %d, want 0", n)
	}

	// Open the codeunit buffer as an overlay so it is an open dependent URI.
	if _, _ = store.SetOverlay(cuURI, cuPath, cuDisk); store.Snapshot().Symbols("Codeunit", acceptanceCU_ID) == nil {
		t.Fatal("codeunit overlay not parsed")
	}

	// 2. Open unsaved table buffer shrinking MyCode to Code[10].
	snap2, changed := store.SetOverlay(tableURI, tablePath, tableSource(acceptanceTableID, "My Table", acceptanceField, 10))
	if !hasObjectKey(changed, "Table", acceptanceTableID) {
		t.Fatalf("SetOverlay changed keys = %v, want Table %d", changed, acceptanceTableID)
	}
	dependents := snap2.DependentOpenURIs(changed...)
	if !containsString(dependents, cuURI) {
		t.Fatalf("DependentOpenURIs(%v) = %v, want %s", changed, dependents, cuURI)
	}
	if !containsString(snap2.OpenURIs(), cuURI) || !containsString(snap2.OpenURIs(), tableURI) {
		t.Fatalf("OpenURIs = %v, want %s and %s", snap2.OpenURIs(), cuURI, tableURI)
	}

	// 3. New snapshot: CAL059 now fires on the codeunit.
	if n := cal059Count(t, cuBytes, cfg, snap2); n != 1 {
		t.Fatalf("snap2 CAL059 count = %d, want 1", n)
	}
	if tf := snap2.TableSchema(acceptanceTableID).Field(acceptanceField); tf == nil || tf.Length != 10 {
		t.Fatalf("snap2 MyCode field = %+v, want length 10", tf)
	}

	// 4. Old snapshot still produces the previous result.
	if n := cal059Count(t, cuBytes, cfg, snap1); n != 0 {
		t.Fatalf("old snap1 CAL059 count = %d after overlay, want 0", n)
	}
	if tf := snap1.TableSchema(acceptanceTableID).Field(acceptanceField); tf == nil || tf.Length != 20 {
		t.Fatalf("snap1 MyCode field = %+v, want length 20", tf)
	}

	// 5. Close the table overlay without saving: disk version returns.
	snap3, changed3 := store.RemoveOverlay(tableURI)
	if !hasObjectKey(changed3, "Table", acceptanceTableID) {
		t.Fatalf("RemoveOverlay changed keys = %v, want Table %d", changed3, acceptanceTableID)
	}
	if n := cal059Count(t, cuBytes, cfg, snap3); n != 0 {
		t.Fatalf("snap3 CAL059 count = %d after close, want 0", n)
	}
	if tf := snap3.TableSchema(acceptanceTableID).Field(acceptanceField); tf == nil || tf.Length != 20 {
		t.Fatalf("snap3 MyCode field = %+v, want length 20", tf)
	}
	if snap3.Symbols("Table", acceptanceTableID) != snap1.Symbols("Table", acceptanceTableID) {
		t.Fatal("closing overlay should reuse unchanged disk Symbols pointer")
	}
	if snap3.Version() <= snap2.Version() || snap2.Version() <= snap1.Version() {
		t.Fatalf("versions not monotonic: %d %d %d", snap1.Version(), snap2.Version(), snap3.Version())
	}
}

func TestStoreDiskChangedDeletedAndSnapshotImmutability(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Default()
	tablePath := filepath.Join(dir, "t50990 - My Table.txt")
	otherTablePath := filepath.Join(dir, "t50989 - Other.txt")
	cuPath := filepath.Join(dir, "c50991 - Trunc Test.txt")
	writeFile(t, tablePath, tableSource(acceptanceTableID, "My Table", acceptanceField, 20))
	writeFile(t, otherTablePath, tableSource(50989, "Other", "OtherCode", 7))
	writeFile(t, cuPath, codeunitSource(acceptanceCU_ID, acceptanceTableID, acceptanceField))
	cuBytes := []byte(codeunitSource(acceptanceCU_ID, acceptanceTableID, acceptanceField))

	store := NewStore(cfg.FileNaming)
	snap1, err := store.LoadDirs(dir)
	if err != nil {
		t.Fatal(err)
	}
	tableSym1 := snap1.Symbols("Table", acceptanceTableID)
	otherSym1 := snap1.Symbols("Table", 50989)
	cuSym1 := snap1.Symbols("Codeunit", acceptanceCU_ID)

	// Modify table 50990 on disk (Code[20] -> Code[10]) and notify.
	writeFile(t, tablePath, tableSource(acceptanceTableID, "My Table", acceptanceField, 10))
	snap2, changed := store.NotifyFileChanged(tablePath)
	if !hasObjectKey(changed, "Table", acceptanceTableID) {
		t.Fatalf("NotifyFileChanged changed = %v, want Table %d", changed, acceptanceTableID)
	}
	if snap2.Symbols("Table", acceptanceTableID) == tableSym1 {
		t.Fatal("changed table should have a new Symbols pointer")
	}
	if snap2.Symbols("Table", 50989) != otherSym1 {
		t.Fatal("unchanged table Symbols pointer was not reused")
	}
	if snap2.Symbols("Codeunit", acceptanceCU_ID) != cuSym1 {
		t.Fatal("unchanged codeunit Symbols pointer was not reused")
	}
	if n := cal059Count(t, cuBytes, cfg, snap2); n != 1 {
		t.Fatalf("snap2 CAL059 = %d, want 1", n)
	}
	// Old snapshot's lazy WorkspaceIndex has never been built yet; it must
	// read the snapshot's captured bytes, not the changed disk file.
	if idx := snap1.WorkspaceIndex(); idx == nil {
		t.Fatal("snap1 WorkspaceIndex = nil")
	} else if ts := idx.LookupTable(acceptanceTableID); ts == nil || ts.Field(acceptanceField).Length != 20 {
		t.Fatalf("old snapshot WorkspaceIndex saw disk change: %+v", ts)
	}
	if n := cal059Count(t, cuBytes, cfg, snap1); n != 0 {
		t.Fatalf("old snap1 CAL059 = %d after disk change, want 0", n)
	}

	// Delete the table file and notify.
	if err := os.Remove(tablePath); err != nil {
		t.Fatal(err)
	}
	snap3, changedDel := store.NotifyFileDeleted(tablePath)
	if !hasObjectKey(changedDel, "Table", acceptanceTableID) {
		t.Fatalf("NotifyFileDeleted changed = %v, want Table %d", changedDel, acceptanceTableID)
	}
	if snap3.Symbols("Table", acceptanceTableID) != nil || snap3.TableSchema(acceptanceTableID) != nil {
		t.Fatal("deleted table should be absent from new snapshot")
	}
	if snap3.WorkspaceIndex().LookupTable(acceptanceTableID) != nil {
		t.Fatal("deleted table should be absent from new WorkspaceIndex")
	}
	if snap3.Symbols("Table", 50989) != otherSym1 || snap3.Symbols("Codeunit", acceptanceCU_ID) != cuSym1 {
		t.Fatal("deletion did not reuse unchanged Symbols pointers")
	}
	// snap2's WorkspaceIndex was cached earlier; still resolves length 10 even
	// though the disk file is now deleted.
	if ts := snap2.WorkspaceIndex().LookupTable(acceptanceTableID); ts == nil || ts.Field(acceptanceField).Length != 10 {
		t.Fatalf("snap2 WorkspaceIndex after delete = %+v", ts)
	}

	// Restore the file and notify again.
	writeFile(t, tablePath, tableSource(acceptanceTableID, "My Table", acceptanceField, 20))
	snap4, changedRestore := store.NotifyFileChanged(tablePath)
	if !hasObjectKey(changedRestore, "Table", acceptanceTableID) {
		t.Fatalf("restore changed = %v", changedRestore)
	}
	if syms := snap4.Symbols("Table", acceptanceTableID); syms == nil {
		t.Fatal("restored table missing")
	}
}

func TestWorkspaceDiscoversTemplateExtensionOnColdAndWarmLoad(t *testing.T) {
	dir, cache := t.TempDir(), t.TempDir()
	naming := navobjFileNaming()
	writeFile(t, filepath.Join(dir, "t36 - Customer.NAVOBJ"), tableSource(36, "Customer", "No", 20))
	writeFile(t, filepath.Join(dir, "custom vendor.navobj"), tableSource(37, "Vendor", "No", 10))
	writeFile(t, filepath.Join(dir, "t38 - Backup.navobj.bak"), tableSource(38, "Backup", "No", 5))
	writeFile(t, filepath.Join(dir, "t39 - Legacy.txt"), tableSource(39, "Legacy Txt", "No", 5))
	writeFile(t, filepath.Join(dir, "t40 - Legacy.cal"), tableSource(40, "Legacy Cal", "No", 5))
	for _, mode := range []string{"uncached", "cold", "warm"} {
		st := NewStore(naming)
		cachedLoadParseCount.Store(0)
		var snap *Snapshot
		var err error
		if mode == "uncached" {
			snap, err = st.LoadDirs(dir)
		} else {
			snap, err = st.LoadDirsCached(cache, dir)
		}
		if err != nil {
			t.Fatal(err)
		}
		switch mode {
		case "cold":
			if got := cachedLoadParseCount.Load(); got != 2 {
				t.Fatalf("cold parse count = %d, want 2", got)
			}
		case "warm":
			if got := cachedLoadParseCount.Load(); got != 0 {
				t.Fatalf("warm parse count = %d, want 0", got)
			}
		}
		if len(snap.Entries()) != 2 || snap.Entry("Table", 36) == nil || snap.Entry("Table", 37) == nil {
			t.Fatalf("%s: unexpected entries %v", mode, snap.Entries())
		}
		for _, id := range []int{38, 39, 40} {
			if snap.Entry("Table", id) != nil || snap.WorkspaceIndex().LookupTable(id) != nil {
				t.Fatalf("%s: negative extension object Table %d was discovered", mode, id)
			}
		}
		if got := snap.SearchSymbols("t36", 10); len(got) != 1 || got[0].Name != "Table 36 Customer" {
			t.Fatalf("%s: search t36 = %+v", mode, got)
		}
		if got := snap.SearchSymbols("t37", 10); len(got) != 1 || got[0].Name != "Table 37 Vendor" {
			t.Fatalf("%s: search t37 = %+v", mode, got)
		}
	}
}

func TestStoreLoadDirsOrderAmbiguityAndOverlayPrecedence(t *testing.T) {
	dirA := t.TempDir()
	dirB := t.TempDir()
	cfg := config.Default()
	pathA := filepath.Join(dirA, "t50990 - Winner.txt")
	pathB := filepath.Join(dirB, "t50990 - Winner.txt")
	writeFile(t, pathA, tableSource(acceptanceTableID, "Winner A", acceptanceField, 20))
	writeFile(t, pathB, tableSource(acceptanceTableID, "Winner B", acceptanceField, 10))

	store := NewStore(cfg.FileNaming)
	snap, err := store.LoadDirs(dirA, dirB)
	if err != nil {
		t.Fatal(err)
	}
	syms := snap.Symbols("Table", acceptanceTableID)
	if syms == nil || syms.ObjectName != "Winner A" || syms.Schema.Field(acceptanceField).Length != 20 {
		t.Fatalf("earlier dir should win: %+v", syms)
	}
	if !snap.AmbiguousID("Table", acceptanceTableID) || !snap.AmbiguousID("table", acceptanceTableID) {
		t.Fatal("duplicate disk files must mark ID ambiguous")
	}
	if !snap.WorkspaceIndex().AmbiguousID("Table", acceptanceTableID) {
		t.Fatal("WorkspaceIndex should also report ambiguous ID")
	}
	if ts := snap.WorkspaceIndex().LookupTable(acceptanceTableID); ts == nil || ts.Field(acceptanceField).Length != 20 {
		t.Fatalf("WorkspaceIndex wrong winner: %+v", ts)
	}

	// A single overlay overrides disk ambiguity and takes effect.
	const uri = "file:///overlay/t50990.txt"
	snapOverlay, changed := store.SetOverlay(uri, pathA, tableSource(acceptanceTableID, "Overlay", acceptanceField, 5))
	if len(snapOverlay.diskAll) != 2 || &snap.diskAll[0] != &snapOverlay.diskAll[0] {
		t.Fatal("an overlay edit should reuse the sorted disk inventory")
	}
	if !hasObjectKey(changed, "Table", acceptanceTableID) {
		t.Fatalf("overlay changed = %v", changed)
	}
	if snapOverlay.AmbiguousID("Table", acceptanceTableID) {
		t.Fatal("single overlay should resolve ambiguity")
	}
	if snapOverlay.WorkspaceIndex().AmbiguousID("Table", acceptanceTableID) {
		t.Fatal("WorkspaceIndex with overlay should not report ambiguity")
	}
	if ts := snapOverlay.WorkspaceIndex().LookupTable(acceptanceTableID); ts == nil || ts.Field(acceptanceField).Length != 5 {
		t.Fatalf("WorkspaceIndex did not apply overlay: %+v", ts)
	}
	if ts := snap.WorkspaceIndex().LookupTable(acceptanceTableID); ts == nil || ts.Field(acceptanceField).Length != 20 {
		t.Fatalf("old snapshot changed after overlay: %+v", ts)
	}

	// Remove overlay: duplicate disk ambiguity returns.
	snapBack, _ := store.RemoveOverlay(uri)
	if !snapBack.AmbiguousID("Table", acceptanceTableID) {
		t.Fatal("ambiguity should return after overlay removal")
	}
	if ts := snapBack.WorkspaceIndex().LookupTable(acceptanceTableID); ts == nil || ts.Field(acceptanceField).Length != 20 {
		t.Fatalf("disk winner should return: %+v", ts)
	}

	// Remove the second directory's duplicate so the same-directory duplicate
	// scenario starts unambiguous.
	if err := os.Remove(pathB); err != nil {
		t.Fatal(err)
	}
	snapSingle, _ := store.NotifyFileDeleted(pathB)
	if len(snapSingle.diskAll) != 1 || len(snapOverlay.diskAll) != 2 || snapOverlay.diskAll[1].Path != pathB {
		t.Fatal("disk deletion must publish a new inventory without changing old snapshots")
	}
	if snapSingle.AmbiguousID("Table", acceptanceTableID) {
		t.Fatal("ambiguity should clear after dirB duplicate deletion")
	}

	// Add a lexicographically later duplicate in the same directory: earlier
	// path still wins, ambiguity becomes true.
	dupPath := filepath.Join(dirA, "z50990 - Dup.txt")
	writeFile(t, dupPath, tableSource(acceptanceTableID, "Dup A", acceptanceField, 7))
	snapDup, changedDup := store.NotifyFileChanged(dupPath)
	if !hasObjectKey(changedDup, "Table", acceptanceTableID) {
		t.Fatalf("duplicate add changed = %v", changedDup)
	}
	if !snapDup.AmbiguousID("Table", acceptanceTableID) {
		t.Fatal("same-dir duplicate should be ambiguous")
	}
	if syms := snapDup.Symbols("Table", acceptanceTableID); syms == nil || syms.ObjectName != "Winner A" {
		t.Fatalf("earlier relative path should win: %+v", syms)
	}
	if ts := snapDup.WorkspaceIndex().LookupTable(acceptanceTableID); ts == nil || ts.Field(acceptanceField).Length != 20 {
		t.Fatalf("WorkspaceIndex duplicate winner wrong: %+v", ts)
	}

	snapDedup, _ := store.NotifyFileDeleted(dupPath)
	if snapDedup.AmbiguousID("Table", acceptanceTableID) {
		t.Fatal("ambiguity should clear after duplicate deletion")
	}
	if ts := snapDedup.WorkspaceIndex().LookupTable(acceptanceTableID); ts == nil || ts.Field(acceptanceField).Length != 20 {
		t.Fatalf("winner after duplicate removal wrong: %+v", ts)
	}
}

func TestStoreOverlayKeyChangeUnparseableAndDuplicateOverlay(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Default()
	tablePath := filepath.Join(dir, "t50990 - My Table.txt")
	diskText := tableSource(acceptanceTableID, "My Table", acceptanceField, 20)
	writeFile(t, tablePath, diskText)
	store := NewStore(cfg.FileNaming)
	snap1, err := store.LoadDirs(dir)
	if err != nil {
		t.Fatal(err)
	}
	const uri1 = "file:///overlay/one.txt"
	const uri2 = "file:///overlay/two.txt"

	// First override the disk table with an overlay carrying the same key.
	snapSameKey, changedSame := store.SetOverlay(uri1, tablePath, tableSource(acceptanceTableID, "Overlay Initial", acceptanceField, 12))
	if !hasObjectKey(changedSame, "Table", acceptanceTableID) {
		t.Fatalf("same-key overlay changed = %v", changedSame)
	}
	if syms := snapSameKey.Symbols("Table", acceptanceTableID); syms == nil || syms.Schema.Field(acceptanceField).Length != 12 {
		t.Fatalf("same-key overlay missing: %+v", syms)
	}

	// Object ID changes in the overlay: old overlay key reverts to disk, new
	// key added.
	renamed := tableSource(50000, "Renamed Table", "NewField", 15)
	snap2, changed := store.SetOverlay(uri1, tablePath, renamed)
	if !hasObjectKey(changed, "Table", acceptanceTableID) || !hasObjectKey(changed, "Table", 50000) {
		t.Fatalf("key-change affected = %v, want old and new keys", changed)
	}
	if syms := snapSameKey.Symbols("Table", acceptanceTableID); syms == nil || syms.Schema.Field(acceptanceField).Length != 12 {
		t.Fatalf("old snapshot lost same-key overlay: %+v", syms)
	}
	if snap2.Symbols("Table", 50000) == nil {
		t.Fatal("new overlay key missing")
	}
	if old := snap2.Symbols("Table", acceptanceTableID); old == nil || old.Schema.Field(acceptanceField).Length != 20 {
		t.Fatalf("disk fallback for old key missing: %+v", old)
	}
	if ts := snap2.WorkspaceIndex().LookupTable(50000); ts == nil || ts.Field("NewField").Length != 15 {
		t.Fatalf("WorkspaceIndex new key = %+v", ts)
	}
	if ts := snap2.WorkspaceIndex().LookupTable(acceptanceTableID); ts == nil || ts.Field(acceptanceField).Length != 20 {
		t.Fatalf("WorkspaceIndex old disk key = %+v", ts)
	}

	// Unparseable overlay text: register overlay without panicking, drop old
	// overlay key, keep other entries and old snapshots intact.
	snap3, changed3 := store.SetOverlay(uri1, tablePath, "not a NAV object {")
	if !hasObjectKey(changed3, "Table", 50000) {
		t.Fatalf("unparseable overlay changed = %v, want Table 50000 removed", changed3)
	}
	if snap3.Symbols("Table", 50000) != nil {
		t.Fatal("removed overlay key should be gone")
	}
	if snap3.WorkspaceIndex().LookupTable(50000) != nil {
		t.Fatal("removed overlay key should be gone from WorkspaceIndex")
	}
	if old := snap3.Symbols("Table", acceptanceTableID); old == nil || old.Schema.Field(acceptanceField).Length != 20 {
		t.Fatalf("disk entry corrupted by unparseable overlay: %+v", old)
	}
	if !containsString(snap3.OpenURIs(), uri1) {
		t.Fatalf("unparseable overlay must stay open: %v", snap3.OpenURIs())
	}
	if snap2.Symbols("Table", 50000) == nil {
		t.Fatal("old snapshot lost overlay entry after invalid edit")
	}
	if ts := snap2.WorkspaceIndex().LookupTable(50000); ts == nil || ts.Field("NewField").Length != 15 {
		t.Fatalf("old snapshot WorkspaceIndex changed: %+v", ts)
	}

	// Valid overlay with the same key as disk, then a second overlay for the
	// same key: duplicate overlays are ambiguous, first URI wins.
	snap4, _ := store.SetOverlay(uri1, tablePath, tableSource(acceptanceTableID, "Overlay One", acceptanceField, 12))
	if syms := snap4.Symbols("Table", acceptanceTableID); syms == nil || syms.ObjectName != "Overlay One" {
		t.Fatalf("snap4 overlay missing: %+v", syms)
	}
	snap5, _ := store.SetOverlay(uri2, tablePath, tableSource(acceptanceTableID, "Overlay Two", acceptanceField, 3))
	if !snap5.AmbiguousID("Table", acceptanceTableID) {
		t.Fatal("duplicate overlays should be ambiguous")
	}
	if syms := snap5.Symbols("Table", acceptanceTableID); syms == nil || syms.ObjectName != "Overlay One" {
		t.Fatalf("lexicographically first overlay URI should win: %+v", syms)
	}
	snap6, _ := store.RemoveOverlay(uri1)
	if snap6.AmbiguousID("Table", acceptanceTableID) || snap6.Symbols("Table", acceptanceTableID).ObjectName != "Overlay Two" {
		t.Fatalf("after removing first overlay wrong winner/ambiguity: %+v", snap6.Symbols("Table", acceptanceTableID))
	}
	snap7, _ := store.RemoveOverlay(uri2)
	if snap7.Symbols("Table", acceptanceTableID) != snap1.Symbols("Table", acceptanceTableID) {
		t.Fatal("after closing all overlays disk entry should be reused")
	}
	if len(snap7.OpenURIs()) != 0 {
		t.Fatalf("OpenURIs after closing all = %v", snap7.OpenURIs())
	}
}

func TestDependentOpenURIsSortedAndFiltered(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Default()
	tablePath := filepath.Join(dir, "t50990 - My Table.txt")
	cuPath := filepath.Join(dir, "c50991 - Trunc Test.txt")
	otherPath := filepath.Join(dir, "t50992 - Other.txt")
	writeFile(t, tablePath, tableSource(acceptanceTableID, "My Table", acceptanceField, 20))
	writeFile(t, cuPath, codeunitSource(acceptanceCU_ID, acceptanceTableID, acceptanceField))
	writeFile(t, otherPath, tableSource(50992, "Other", "OtherCode", 4))

	store := NewStore(cfg.FileNaming)
	if _, err := store.LoadDirs(dir); err != nil {
		t.Fatal(err)
	}
	const cuURI = "file:///deps/cu.txt"
	const tableURI = "file:///deps/table.txt"
	const otherURI = "file:///deps/other.txt"
	_, _ = store.SetOverlay(cuURI, cuPath, codeunitSource(acceptanceCU_ID, acceptanceTableID, acceptanceField))
	_, _ = store.SetOverlay(otherURI, otherPath, tableSource(50992, "Other", "OtherCode", 4))
	snap, changed := store.SetOverlay(tableURI, tablePath, tableSource(acceptanceTableID, "My Table", acceptanceField, 10))
	if !hasObjectKey(changed, "Table", acceptanceTableID) {
		t.Fatalf("changed = %v", changed)
	}
	deps := snap.DependentOpenURIs(ObjectKey{Type: "table", ID: acceptanceTableID})
	want := []string{cuURI, tableURI}
	if len(deps) != len(want) || deps[0] != want[0] || deps[1] != want[1] {
		t.Fatalf("DependentOpenURIs = %v, want %v", deps, want)
	}
	if containsString(deps, otherURI) {
		t.Fatalf("unrelated open URI included: %v", deps)
	}
	// Own-key change makes the open codeunit a dependent even without a table
	// change.
	depsOwn := snap.DependentOpenURIs(ObjectKey{Type: "Codeunit", ID: acceptanceCU_ID})
	if len(depsOwn) != 1 || depsOwn[0] != cuURI {
		t.Fatalf("DependentOpenURIs own key = %v, want [%s]", depsOwn, cuURI)
	}
	// OpenURIs are sorted deterministically.
	uris := snap.OpenURIs()
	if len(uris) != 3 || uris[0] != cuURI || uris[1] != otherURI || uris[2] != tableURI {
		t.Fatalf("OpenURIs = %v", uris)
	}
	// AllSymbols deterministic order: Codeunit before Table, then table IDs.
	all := snap.AllSymbols()
	if len(all) != 3 {
		t.Fatalf("AllSymbols len = %d, want 3", len(all))
	}
	if all[0].ObjectType != "Codeunit" || all[1].ObjectType != "Table" || all[2].ObjectType != "Table" ||
		all[1].ObjectID != acceptanceTableID || all[2].ObjectID != 50992 {
		t.Fatalf("AllSymbols order = %+v", all)
	}
}

func TestSnapshotConcurrentReadsAndWrites(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Default()
	tablePath := filepath.Join(dir, "t50990 - My Table.txt")
	cuPath := filepath.Join(dir, "c50991 - Trunc Test.txt")
	writeFile(t, tablePath, tableSource(acceptanceTableID, "My Table", acceptanceField, 20))
	writeFile(t, cuPath, codeunitSource(acceptanceCU_ID, acceptanceTableID, acceptanceField))

	store := NewStore(cfg.FileNaming)
	snapBase, err := store.LoadDirs(dir)
	if err != nil {
		t.Fatal(err)
	}
	snapTableOverlay, _ := store.SetOverlay("file:///race/table.txt", tablePath, tableSource(acceptanceTableID, "My Table", acceptanceField, 10))
	snapClosed, _ := store.RemoveOverlay("file:///race/table.txt")
	snapCU, _ := store.SetOverlay("file:///race/cu.txt", cuPath, codeunitSource(acceptanceCU_ID, acceptanceTableID, acceptanceField))

	snapshots := []*Snapshot{snapBase, snapTableOverlay, snapClosed, snapCU}
	expectedLen := []int{20, 10, 20, 20}

	var mu sync.Mutex
	var errs []string
	report := func(format string, args ...any) {
		mu.Lock()
		errs = append(errs, fmt.Sprintf(format, args...))
		mu.Unlock()
	}

	start := make(chan struct{})
	var wg sync.WaitGroup

	for r := 0; r < 8; r++ {
		wg.Add(1)
		go func(r int) {
			defer wg.Done()
			<-start
			for i := 0; i < 40; i++ {
				idx := (r + i) % len(snapshots)
				snap := snapshots[idx]
				if snap.Version() == 0 {
					report("reader %d: snapshot %d version 0", r, idx)
				}
				syms := snap.Symbols("Table", acceptanceTableID)
				if syms == nil {
					report("reader %d: snapshot %d missing table symbols", r, idx)
					continue
				}
				ts := snap.TableSchema(acceptanceTableID)
				if ts == nil {
					report("reader %d: snapshot %d missing table schema", r, idx)
					continue
				}
				if f := ts.Field(acceptanceField); f == nil || f.Length != expectedLen[idx] {
					report("reader %d: snapshot %d field = %+v, want length %d", r, idx, f, expectedLen[idx])
				}
				ws := snap.WorkspaceIndex()
				if ws == nil {
					report("reader %d: snapshot %d nil WorkspaceIndex", r, idx)
					continue
				}
				if wts := ws.LookupTable(acceptanceTableID); wts == nil {
					report("reader %d: snapshot %d workspace lookup nil", r, idx)
				} else if f := wts.Field(acceptanceField); f == nil || f.Length != expectedLen[idx] {
					report("reader %d: snapshot %d workspace field = %+v, want length %d", r, idx, f, expectedLen[idx])
				}
				_ = snap.AllSymbols()
				_ = snap.OpenURIs()
				_ = snap.DependentOpenURIs(ObjectKey{Type: "Table", ID: acceptanceTableID})
				_ = snap.AmbiguousID("Table", acceptanceTableID)
			}
		}(r)
	}

	// Writer 1: overlay churn (codeunit edit + add/remove extra table overlay).
	wg.Add(1)
	go func() {
		defer wg.Done()
		<-start
		const extraURI = "file:///race/extra.txt"
		extraPath := filepath.Join(dir, "t50988 - Extra.txt")
		for i := 0; i < 30; i++ {
			switch i % 3 {
			case 0:
				store.SetOverlay("file:///race/cu.txt", cuPath, codeunitSource(acceptanceCU_ID, acceptanceTableID, acceptanceField))
			case 1:
				store.SetOverlay(extraURI, extraPath, tableSource(50988, "Extra", "F", 5))
			case 2:
				store.RemoveOverlay(extraURI)
			}
			if store.Snapshot() == nil {
				report("writer1: snapshot became nil")
			}
		}
	}()

	// Writer 2: disk file changes and deletions notified incrementally.
	wg.Add(1)
	go func() {
		defer wg.Done()
		<-start
		for i := 0; i < 20; i++ {
			length := 20
			if i%2 == 1 {
				length = 10
			}
			if err := os.WriteFile(tablePath, []byte(tableSource(acceptanceTableID, "My Table", acceptanceField, length)), 0o644); err != nil {
				report("writer2: write: %v", err)
				return
			}
			store.NotifyFileChanged(tablePath)
			if i%5 == 4 {
				store.NotifyFileDeleted(tablePath)
				writeFile(t, tablePath, tableSource(acceptanceTableID, "My Table", acceptanceField, 20))
				store.NotifyFileChanged(tablePath)
			}
			if store.Snapshot() == nil {
				report("writer2: snapshot became nil")
			}
		}
	}()

	close(start)
	wg.Wait()

	mu.Lock()
	defer mu.Unlock()
	if len(errs) > 0 {
		t.Fatalf("concurrent errors:\n%s", strings.Join(errs, "\n"))
	}

	// The fixed old snapshots still return their construction-time data.
	for idx, snap := range snapshots {
		if f := snap.TableSchema(acceptanceTableID).Field(acceptanceField); f == nil || f.Length != expectedLen[idx] {
			t.Fatalf("snapshot %d after concurrency: field = %+v, want length %d", idx, f, expectedLen[idx])
		}
	}
}
