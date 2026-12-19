package workspace

import (
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
	"time"

	"prereviewcal/internal/config"
)

func entryKeys(snap *Snapshot) []ObjectKey {
	entries := snap.Entries()
	keys := make([]ObjectKey, len(entries))
	for i, e := range entries {
		keys[i] = e.Key
	}
	sort.Slice(keys, func(i, j int) bool {
		return compareObjectKeys(keys[i], keys[j]) < 0
	})
	return keys
}

func TestDiscoverCachedFilesDeterministicOrderAndDedup(t *testing.T) {
	dir1 := t.TempDir()
	dir2 := t.TempDir()
	sub := filepath.Join(dir1, "sub")

	writeFile(t, filepath.Join(dir1, "zeta.txt"), tableSource(901, "Zeta", "No", 20))
	writeFile(t, filepath.Join(dir1, "alpha.txt"), tableSource(902, "Alpha", "No", 20))
	writeFile(t, filepath.Join(sub, "mid.txt"), tableSource(903, "Mid", "No", 20))
	writeFile(t, filepath.Join(dir1, "notes.md"), "# not an object file\n")
	writeFile(t, filepath.Join(dir2, "beta.txt"), tableSource(904, "Beta", "No", 20))
	writeFile(t, filepath.Join(dir2, "alpha.txt"), tableSource(905, "Alpha Two", "No", 20))

	// collectObjectFiles: deterministic relative-path order within one dir.
	wantCollected := []string{
		filepath.Join(dir1, "alpha.txt"),
		filepath.Join(sub, "mid.txt"),
		filepath.Join(dir1, "zeta.txt"),
	}
	if got := collectObjectFiles(dir1, config.Default().FileNaming); !reflect.DeepEqual(got, wantCollected) {
		t.Fatalf("collectObjectFiles(dir1) = %v, want %v", got, wantCollected)
	}

	// dirs[2] (sub) re-discovers mid.txt, dirs[4] repeats dir1 wholesale:
	// both must lose to the first occurrence. The empty string at dirs[1]
	// is skipped but still consumes a dir index, so dir2 has index 3.
	dirs := []string{dir1, "", sub, dir2, dir1}
	got := discoverCachedFiles(config.Default().FileNaming, dirs)

	type wantEntry struct {
		path     string
		dirIndex int
		relPath  string
	}
	want := []wantEntry{
		{filepath.Join(dir1, "alpha.txt"), 0, "alpha.txt"},
		{filepath.Join(sub, "mid.txt"), 0, "sub/mid.txt"},
		{filepath.Join(dir1, "zeta.txt"), 0, "zeta.txt"},
		{filepath.Join(dir2, "alpha.txt"), 3, "alpha.txt"},
		{filepath.Join(dir2, "beta.txt"), 3, "beta.txt"},
	}
	if len(got) != len(want) {
		t.Fatalf("discoverCachedFiles returned %d files, want %d: %+v", len(got), len(want), got)
	}
	for i, w := range want {
		f := got[i]
		if f.path != w.path || f.dirIndex != w.dirIndex || f.relPath != w.relPath {
			t.Errorf("entry %d = {path:%q dirIndex:%d relPath:%q}, want {path:%q dirIndex:%d relPath:%q}",
				i, f.path, f.dirIndex, f.relPath, w.path, w.dirIndex, w.relPath)
		}
		if f.pathKey != pathKey(w.path) {
			t.Errorf("entry %d pathKey = %q, want %q", i, f.pathKey, pathKey(w.path))
		}
		info, err := os.Stat(w.path)
		if err != nil {
			t.Fatalf("stat %q: %v", w.path, err)
		}
		if f.size != info.Size() {
			t.Errorf("entry %d size = %d, want %d", i, f.size, info.Size())
		}
		if f.modTimeNs != info.ModTime().UnixNano() {
			t.Errorf("entry %d modTimeNs = %d, want %d", i, f.modTimeNs, info.ModTime().UnixNano())
		}
	}
	for _, f := range got {
		if f.relPath == "notes.md" {
			t.Fatalf("non-object file notes.md was discovered: %+v", f)
		}
	}
}

func TestLoadDirsCachedBufferedGobRoundTrip(t *testing.T) {
	dir := t.TempDir()
	writeCacheFixture(t, dir)
	cacheDir := filepath.Join(t.TempDir(), "cache")
	indexPath := filepath.Join(cacheDir, indexCacheFileName)

	cachedLoadParseCount.Store(0)
	cold := loadCached(t, cacheDir, dir)
	if got := cachedLoadParseCount.Load(); got != 3 {
		t.Fatalf("cold parse count = %d, want 3", got)
	}
	// Build the expected key set from the cold snapshot itself (canonical
	// type casing is an implementation detail of the snapshot).
	wantKeys := entryKeys(cold)
	if len(wantKeys) != 3 {
		t.Fatalf("cold entries = %d (%v), want 3", len(wantKeys), wantKeys)
	}
	if ts := cold.TableSchema(36); ts == nil || ts.Field("No") == nil || ts.Field("No").Length != 20 {
		t.Fatalf("cold TableSchema(36) = %+v, want No Code[20]", ts)
	}
	if info, err := os.Stat(indexPath); err != nil || info.Size() == 0 {
		t.Fatalf("cold index.gob missing/empty: info=%v err=%v", info, err)
	}
	// The buffered writer must have produced a fully decodable cache.
	if decoded := loadIndexCache(cacheDir); len(decoded) != 3 {
		t.Fatalf("decoded cache entries = %d, want 3", len(decoded))
	}

	// Stamp the cache in the past: a warm hit must not rewrite it.
	past := time.Unix(1000000000, 0)
	if err := os.Chtimes(indexPath, past, past); err != nil {
		t.Fatal(err)
	}

	cachedLoadParseCount.Store(0)
	warm := loadCached(t, cacheDir, dir)
	if got := cachedLoadParseCount.Load(); got != 0 {
		t.Fatalf("warm parse count = %d, want 0 (buffered gob cache hit)", got)
	}
	if got := entryKeys(warm); !reflect.DeepEqual(got, wantKeys) {
		t.Fatalf("warm keys = %v, want %v", got, wantKeys)
	}
	if ts := warm.TableSchema(36); ts == nil || ts.Field("No") == nil || ts.Field("No").Length != 20 {
		t.Fatalf("warm TableSchema(36) = %+v, want No Code[20]", ts)
	}
	if info, err := os.Stat(indexPath); err != nil || !info.ModTime().Equal(past) {
		t.Fatalf("warm load rewrote index.gob: info=%v err=%v", info, err)
	}
}

func TestLoadDirsCachedTruncatedIndexRebuilds(t *testing.T) {
	dir := t.TempDir()
	writeCacheFixture(t, dir)
	cacheDir := filepath.Join(t.TempDir(), "cache")
	indexPath := filepath.Join(cacheDir, indexCacheFileName)

	cachedLoadParseCount.Store(0)
	loadCached(t, cacheDir, dir)
	if got := cachedLoadParseCount.Load(); got != 3 {
		t.Fatalf("seed parse count = %d, want 3", got)
	}

	// Truncate the gob stream mid-record: decode must fail cleanly and the
	// load must rebuild from source files rather than failing or losing data.
	data, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) < 4 {
		t.Fatalf("index.gob unexpectedly small: %d bytes", len(data))
	}
	if err := os.WriteFile(indexPath, data[:len(data)/2], 0o644); err != nil {
		t.Fatal(err)
	}

	cachedLoadParseCount.Store(0)
	snap := loadCached(t, cacheDir, dir)
	if got := cachedLoadParseCount.Load(); got != 3 {
		t.Fatalf("truncated-cache parse count = %d, want 3 (clean rebuild)", got)
	}
	if len(snap.Entries()) != 3 {
		t.Fatalf("rebuild entries = %d, want 3", len(snap.Entries()))
	}
	if ts := snap.TableSchema(36); ts == nil || ts.Field("No") == nil || ts.Field("No").Length != 20 {
		t.Fatalf("rebuild TableSchema(36) = %+v, want No Code[20]", ts)
	}

	// The rebuild wrote a fresh, valid cache: next load is a warm hit.
	cachedLoadParseCount.Store(0)
	warm := loadCached(t, cacheDir, dir)
	if got := cachedLoadParseCount.Load(); got != 0 {
		t.Fatalf("post-rebuild warm parse count = %d, want 0", got)
	}
	if len(warm.Entries()) != 3 {
		t.Fatalf("post-rebuild entries = %d, want 3", len(warm.Entries()))
	}
}
