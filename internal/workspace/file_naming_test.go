package workspace

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"prereviewcal/internal/config"
)

const navobjTemplate = "{prefix}{id} - {name}.navobj"

func navobjFileNaming() config.FileNamingConfig {
	naming := config.Default().FileNaming
	naming.Template = navobjTemplate
	return naming
}

func txtFileNaming() config.FileNamingConfig {
	naming := config.Default().FileNaming
	naming.Template = "{prefix}{id} - {name}.txt"
	return naming
}

func TestWorkspaceFileNamingColdHotCacheAndExtensionChange(t *testing.T) {
	dir := t.TempDir()
	cacheDir := filepath.Join(t.TempDir(), "cache")
	namingNav := navobjFileNaming()

	writeFile(t, filepath.Join(dir, "t36 - Sales Header.navobj"), tableSource(36, "Sales Header", "No", 20))
	writeFile(t, filepath.Join(dir, "custom vendor name.navobj"), tableSource(37, "Vendor", "No", 10))
	writeFile(t, filepath.Join(dir, "mixed case.NAVOBJ"), tableSource(38, "Mixed Case", "No", 5))
	writeFile(t, filepath.Join(dir, "t39 - Legacy Txt.txt"), tableSource(39, "Legacy Txt", "No", 3))
	writeFile(t, filepath.Join(dir, "t40 - Legacy Cal.cal"), tableSource(40, "Legacy Cal", "No", 4))
	writeFile(t, filepath.Join(dir, "t41 - Backup.navobj.bak"), tableSource(41, "Backup", "No", 2))

	// Cold load parses only files with the effective template extension; .txt,
	// .cal and backup files are ignored.
	cachedLoadParseCount.Store(0)
	coldStore := NewStore(namingNav)
	cold, err := coldStore.LoadDirsCached(cacheDir, dir)
	if err != nil {
		t.Fatalf("LoadDirsCached cold: %v", err)
	}
	if got := cachedLoadParseCount.Load(); got != 3 {
		t.Fatalf("cold parse count = %d, want 3", got)
	}
	assertNavobjSnapshots(t, cold, coldStore)

	indexPath := filepath.Join(cacheDir, indexCacheFileName)
	entries := loadIndexCache(cacheDir)
	if len(entries) != 3 {
		t.Fatalf("cold cache entries = %d, want 3", len(entries))
	}
	for _, ce := range entries {
		if !strings.EqualFold(filepath.Ext(ce.Path), ".navobj") {
			t.Fatalf("cold cache contains non-.navobj file %q", ce.Path)
		}
	}
	info, err := os.Stat(indexPath)
	if err != nil || info.Size() == 0 {
		t.Fatalf("cold cache missing/empty: info=%v err=%v", info, err)
	}

	// Hot load reuses the cache without parsing or rewriting it.
	past := time.Unix(1000000000, 0)
	if err := os.Chtimes(indexPath, past, past); err != nil {
		t.Fatal(err)
	}
	cachedLoadParseCount.Store(0)
	hotStore := NewStore(namingNav)
	hot, err := hotStore.LoadDirsCached(cacheDir, dir)
	if err != nil {
		t.Fatalf("LoadDirsCached hot: %v", err)
	}
	if got := cachedLoadParseCount.Load(); got != 0 {
		t.Fatalf("hot parse count = %d, want 0", got)
	}
	assertNavobjSnapshots(t, hot, hotStore)
	if info, err := os.Stat(indexPath); err != nil || !info.ModTime().Equal(past) {
		t.Fatalf("hot load rewrote index.gob: info=%v err=%v", info, err)
	}

	// Switching the template extension must not leak previously cached .navobj
	// objects: only the .txt object is discovered and the cache is rewritten.
	txtNaming := txtFileNaming()
	cachedLoadParseCount.Store(0)
	txtStore := NewStore(txtNaming)
	txtSnap, err := txtStore.LoadDirsCached(cacheDir, dir)
	if err != nil {
		t.Fatalf("LoadDirsCached txt: %v", err)
	}
	if got := cachedLoadParseCount.Load(); got != 1 {
		t.Fatalf("txt parse count = %d, want 1", got)
	}
	if entries := txtSnap.Entries(); len(entries) != 1 || entries[0].Key != (ObjectKey{Type: "Table", ID: 39}) {
		t.Fatalf("txt snapshot entries = %v, want only Table 39", entries)
	}
	for _, id := range []int{36, 37, 38, 40, 41} {
		if txtSnap.Entry("Table", id) != nil {
			t.Fatalf("txt snapshot leaked Table %d", id)
		}
	}
	if entries := loadIndexCache(cacheDir); len(entries) != 1 {
		t.Fatalf("txt cache entries = %d, want 1", len(entries))
	} else {
		for _, ce := range entries {
			if !strings.EqualFold(filepath.Ext(ce.Path), ".txt") {
				t.Fatalf("txt cache contains non-.txt file %q", ce.Path)
			}
		}
	}
	cachedLoadParseCount.Store(0)
	txtHot, err := txtStore.LoadDirsCached(cacheDir, dir)
	if err != nil {
		t.Fatalf("LoadDirsCached txt hot: %v", err)
	}
	if got := cachedLoadParseCount.Load(); got != 0 {
		t.Fatalf("txt hot parse count = %d, want 0", got)
	}
	if entries := txtHot.Entries(); len(entries) != 1 || entries[0].Key != (ObjectKey{Type: "Table", ID: 39}) {
		t.Fatalf("txt hot entries = %v, want only Table 39", entries)
	}

	// Switching to .cal likewise contains only the .cal object.
	calNaming := config.Default().FileNaming
	calNaming.Template = "{prefix}{id} - {name}.cal"
	cachedLoadParseCount.Store(0)
	calStore := NewStore(calNaming)
	calSnap, err := calStore.LoadDirsCached(cacheDir, dir)
	if err != nil {
		t.Fatalf("LoadDirsCached cal: %v", err)
	}
	if got := cachedLoadParseCount.Load(); got != 1 {
		t.Fatalf("cal parse count = %d, want 1", got)
	}
	if entries := calSnap.Entries(); len(entries) != 1 || entries[0].Key != (ObjectKey{Type: "Table", ID: 40}) {
		t.Fatalf("cal snapshot entries = %v, want only Table 40", entries)
	}

	// Switching back to .navobj rebuilds from .navobj files only; the cached
	// .cal object must not leak into the new snapshot.
	cachedLoadParseCount.Store(0)
	backStore := NewStore(namingNav)
	back, err := backStore.LoadDirsCached(cacheDir, dir)
	if err != nil {
		t.Fatalf("LoadDirsCached navobj back: %v", err)
	}
	if got := cachedLoadParseCount.Load(); got != 3 {
		t.Fatalf("back parse count = %d, want 3", got)
	}
	if back.Entry("Table", 40) != nil || back.Entry("Table", 39) != nil {
		t.Fatalf("navobj snapshot leaked legacy objects: %v", back.Entries())
	}
	assertNavobjSnapshots(t, back, backStore)
}

func assertNavobjSnapshots(t *testing.T, snap *Snapshot, store *Store) {
	t.Helper()
	entries := snap.Entries()
	if len(entries) != 3 {
		t.Fatalf("snapshot entries = %v, want 3", entries)
	}
	want := map[int]struct {
		name   string
		length int
	}{
		36: {"Sales Header", 20},
		37: {"Vendor", 10},
		38: {"Mixed Case", 5},
	}
	for id, wantObj := range want {
		syms := snap.Symbols("Table", id)
		if syms == nil || syms.ObjectName != wantObj.name {
			t.Fatalf("Table %d symbols = %+v, want name %q", id, syms, wantObj.name)
		}
		ts := snap.TableSchema(id)
		if ts == nil || ts.Field("No") == nil || ts.Field("No").Length != wantObj.length {
			t.Fatalf("Table %d schema = %+v, want No Code[%d]", id, ts, wantObj.length)
		}
		if idx := snap.WorkspaceIndex(); idx == nil {
			t.Fatal("WorkspaceIndex = nil")
		} else if wts := idx.LookupTable(id); wts == nil || wts.Field("No") == nil || wts.Field("No").Length != wantObj.length {
			t.Fatalf("WorkspaceIndex Table %d = %+v", id, wts)
		}
	}
	for _, id := range []int{39, 40, 41} {
		if snap.Entry("Table", id) != nil {
			t.Fatalf("negative-extension file Table %d was discovered", id)
		}
		if snap.WorkspaceIndex().LookupTable(id) != nil {
			t.Fatalf("negative-extension file Table %d is in WorkspaceIndex", id)
		}
	}
	if store != nil {
		if store.IsObjectFile("x.NAVOBJ") != true || store.IsObjectFile("x.txt") || store.IsObjectFile("x.cal") || store.IsObjectFile("x.navobj.bak") {
			t.Fatal("Store.IsObjectFile does not follow the effective template extension")
		}
	}
}

func TestWorkspaceNotifyRespectsTemplateExtension(t *testing.T) {
	dir := t.TempDir()
	naming := navobjFileNaming()
	writeFile(t, filepath.Join(dir, "t36 - Main.navobj"), tableSource(36, "Main", "No", 20))
	writeFile(t, filepath.Join(dir, "t39 - Legacy.txt"), tableSource(39, "Legacy Txt", "No", 5))

	store := NewStore(naming)
	snap, err := store.LoadDirs(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Entries()) != 1 || snap.Entry("Table", 36) == nil {
		t.Fatalf("initial entries = %v, want only Table 36", snap.Entries())
	}
	version := snap.Version()

	// New .txt and .cal objects are ignored by refresh paths.
	txtPath := filepath.Join(dir, "t40 - New Txt.txt")
	writeFile(t, txtPath, tableSource(40, "New Txt", "No", 6))
	next, changed := store.NotifyFileChanged(txtPath)
	if len(changed) != 0 || next != snap || next.Entry("Table", 40) != nil {
		t.Fatalf("NotifyFileChanged(.txt) changed=%v entries=%v", changed, next.Entries())
	}
	calPath := filepath.Join(dir, "t41 - New Cal.cal")
	writeFile(t, calPath, tableSource(41, "New Cal", "No", 7))
	next, changed = store.NotifyFileChanged(calPath)
	if len(changed) != 0 || next != snap || next.Entry("Table", 41) != nil {
		t.Fatalf("NotifyFileChanged(.cal) changed=%v entries=%v", changed, next.Entries())
	}
	backupPath := filepath.Join(dir, "t42 - Backup.navobj.bak")
	writeFile(t, backupPath, tableSource(42, "Backup", "No", 8))
	next, changed = store.NotifyFileChanged(backupPath)
	if len(changed) != 0 || next != snap || next.Entry("Table", 42) != nil {
		t.Fatalf("NotifyFileChanged(.bak) changed=%v entries=%v", changed, next.Entries())
	}
	if snap.Version() != version {
		t.Fatalf("ignored refresh bumped version %d -> %d", version, snap.Version())
	}

	// Mixed-case .NAVOBJ with a nonstandard filename is accepted by header.
	newPath := filepath.Join(dir, "not a standard name.NAVOBJ")
	writeFile(t, newPath, tableSource(43, "Header Named", "No", 9))
	next, changed = store.NotifyFileChanged(newPath)
	if !hasObjectKey(changed, "Table", 43) || next.Version() != version+1 {
		t.Fatalf("NotifyFileChanged(.NAVOBJ) changed=%v version=%d", changed, next.Version())
	}
	if syms := next.Symbols("Table", 43); syms == nil || syms.ObjectName != "Header Named" {
		t.Fatalf("Table 43 symbols = %+v", syms)
	}
	current := next

	// Updating and deleting a non-object extension file never affects the snapshot.
	writeFile(t, txtPath, tableSource(40, "Updated Txt", "No", 60))
	next, changed = store.NotifyFileChanged(txtPath)
	if len(changed) != 0 || next != current {
		t.Fatalf("NotifyFileChanged(.txt update) changed=%v", changed)
	}
	if err := os.Remove(txtPath); err != nil {
		t.Fatal(err)
	}
	next, changed = store.NotifyFileDeleted(txtPath)
	if len(changed) != 0 || next != current {
		t.Fatalf("NotifyFileDeleted(.txt) changed=%v", changed)
	}
	if next.Entry("Table", 36) == nil || next.Entry("Table", 43) == nil {
		t.Fatalf("ignored .txt notification altered entries: %v", next.Entries())
	}

	// Deleting a matching-extension file still removes it.
	if err := os.Remove(newPath); err != nil {
		t.Fatal(err)
	}
	next, changed = store.NotifyFileDeleted(newPath)
	if !hasObjectKey(changed, "Table", 43) || next.Entry("Table", 43) != nil {
		t.Fatalf("NotifyFileDeleted(.NAVOBJ) changed=%v entries=%v", changed, next.Entries())
	}
	if next.Entry("Table", 36) == nil {
		t.Fatal("deleting Table 43 removed unrelated Table 36")
	}
}

func TestWorkspaceOverlayWorksRegardlessOfTemplateExtension(t *testing.T) {
	dir := t.TempDir()
	naming := navobjFileNaming()
	writeFile(t, filepath.Join(dir, "t50990 - My Table.navobj"), tableSource(acceptanceTableID, "My Table", acceptanceField, 20))
	writeFile(t, filepath.Join(dir, "t50989 - Legacy.txt"), tableSource(50989, "Legacy", "No", 20))

	store := NewStore(naming)
	snap, err := store.LoadDirs(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Entries()) != 1 || snap.Entry("Table", acceptanceTableID) == nil {
		t.Fatalf("disk entries = %v, want only Table %d", snap.Entries(), acceptanceTableID)
	}

	// Explicit editor overlays are accepted even when their path extension is
	// not the template extension; they are not disk discovery.
	cuPath := filepath.Join(dir, "c50991 - Trunc Test.txt")
	cuURI := "file:///overlay/c50991.txt"
	cuText := codeunitSource(acceptanceCU_ID, acceptanceTableID, acceptanceField)
	overlaySnap, changed := store.SetOverlay(cuURI, cuPath, cuText)
	if !hasObjectKey(changed, "Codeunit", acceptanceCU_ID) {
		t.Fatalf("SetOverlay(.txt codeunit) changed = %v", changed)
	}
	if overlaySnap.Symbols("Codeunit", acceptanceCU_ID) == nil {
		t.Fatal("explicit .txt codeunit overlay missing")
	}
	if n := cal059Count(t, []byte(cuText), config.Default(), overlaySnap); n != 0 {
		t.Fatalf("CAL059 against disk table = %d, want 0", n)
	}

	tablePath := filepath.Join(dir, "t50990 - My Table.navobj")
	tableURI := "file:///overlay/table.navobj"
	shrinkSnap, _ := store.SetOverlay(tableURI, tablePath, tableSource(acceptanceTableID, "My Table", acceptanceField, 10))
	if n := cal059Count(t, []byte(cuText), config.Default(), shrinkSnap); n != 1 {
		t.Fatalf("CAL059 against overlay table = %d, want 1", n)
	}

	closedSnap, _ := store.RemoveOverlay(tableURI)
	if n := cal059Count(t, []byte(cuText), config.Default(), closedSnap); n != 0 {
		t.Fatalf("CAL059 after closing table overlay = %d, want 0", n)
	}
	if closedSnap.Symbols("Codeunit", acceptanceCU_ID) == nil {
		t.Fatal("explicit .txt codeunit overlay disappeared after closing table overlay")
	}
}

func TestWorkspaceIndexResolvesHeaderNamesForNonstandardFiles(t *testing.T) {
	dir := t.TempDir()
	naming := navobjFileNaming()
	writeFile(t, filepath.Join(dir, "unexpected name.navobj"), tableSource(50107, "Custom Target", "Code", 20))
	writeFile(t, filepath.Join(dir, "t50108 - Filename Target.navobj"), tableSource(50108, "Header Target", "Code", 20))

	store := NewStore(naming)
	snap, err := store.LoadDirs(dir)
	if err != nil {
		t.Fatal(err)
	}
	idx := snap.WorkspaceIndex()
	if idx == nil {
		t.Fatal("WorkspaceIndex = nil")
	}
	lookup := idx.TableNameLookup()
	if got := lookup("Custom Target"); got != 50107 {
		t.Fatalf("TableNameLookup(Custom Target) = %d, want 50107", got)
	}
	if got := lookup("Filename Target"); got != 50108 {
		t.Fatalf("TableNameLookup(Filename Target) = %d, want 50108", got)
	}
	if ts := idx.LookupTable(50107); ts == nil || !ts.HasField("Code") {
		t.Fatalf("LookupTable(50107) = %+v", ts)
	}
}
