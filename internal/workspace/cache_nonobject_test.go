package workspace

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLoadDirsCachedNonObject(t *testing.T) {
	dir, cache := t.TempDir(), t.TempDir()
	naming := navobjFileNaming()
	path := filepath.Join(dir, "notes.navobj")
	ignoredTxt := filepath.Join(dir, "ignored.txt")
	index := filepath.Join(cache, indexCacheFileName)
	writeFile(t, filepath.Join(dir, "c80 - Sales-Post.navobj"), salesPostSource(""))
	const notes = "free-form notes 1"
	writeFile(t, path, notes)
	writeFile(t, ignoredTxt, notes)

	// Each change should be persisted once. Stamp the cache in the past to
	// detect any unexpected rewrites, even on coarse timestamp filesystems.
	past := time.Unix(1000000000, 0)
	check := func(parses int64, object bool, files int) {
		t.Helper()
		for i, want := range []int64{parses, 0} {
			cachedLoadParseCount.Store(0)
			st := NewStore(naming)
			snap, err := st.LoadDirsCached(cache, dir)
			if err != nil {
				t.Fatalf("LoadDirsCached: %v", err)
			}
			if got := cachedLoadParseCount.Load(); got != want {
				t.Fatalf("parsed %d files, want %d", got, want)
			}
			count := 1
			if object {
				count++
			}
			if len(snap.Entries()) != count || (snap.Symbols("Table", 36) != nil) != object {
				t.Fatalf("unexpected entries %v, want Table 36 present = %v", snap.Entries(), object)
			}
			if m := firstMatch(t, snap, "RunWithCheck"); m.Kind != "procedure" || m.ObjectID != 80 {
				t.Fatalf("lost valid symbol: %+v", m)
			}
			if i == 0 {
				if err := os.Chtimes(index, past, past); err != nil {
					t.Fatal(err)
				}
			}
		}
		if got := loadIndexCache(cache); len(got) != files {
			t.Fatalf("cached %d files, want %d", len(got), files)
		}
		if marker := loadIndexCache(cache)[pathKey(ignoredTxt)]; marker != nil {
			t.Fatalf("ignored .txt file was cached: %+v", marker)
		}
		if info, err := os.Stat(index); err != nil || !info.ModTime().Equal(past) {
			t.Fatalf("warm load rewrote index.gob: %v, %v", info, err)
		}
	}
	check(2, false, 2)
	raw, err := os.ReadFile(index)
	if err != nil || bytes.Contains(raw, []byte(notes)) {
		t.Fatalf("expected a cache without notes content, err = %v", err)
	}
	marker := loadIndexCache(cache)[pathKey(path)]
	if marker == nil || !marker.NonObject || marker.Entry != nil || marker.Hash != hashFileBytes([]byte(notes)) {
		t.Fatalf("invalid non-object marker: %+v", marker)
	}

	// Simulate a legacy cache containing only successful parses.
	entries := loadIndexCache(cache)
	delete(entries, pathKey(path))
	legacy := &indexCacheFile{Version: indexCacheVersion}
	for _, ce := range entries {
		legacy.Files = append(legacy.Files, ce)
	}
	if err := writeIndexCache(cache, legacy); err != nil {
		t.Fatal(err)
	}
	check(1, false, 2)
	marker.Hash = 0
	legacy.Files = append(legacy.Files, marker)
	if err := writeIndexCache(cache, legacy); err != nil {
		t.Fatal(err)
	}
	check(1, false, 2)

	// Touch without changing the contents, then change them at equal size.
	if err := os.Chtimes(path, past, past); err != nil {
		t.Fatal(err)
	}
	check(0, false, 2)
	writeFile(t, path, "free-form notes 2")
	check(1, false, 2)
	writeFile(t, path, tableSource(36, "New Table", "No", 20))
	check(1, true, 2)
	writeFile(t, path, notes)
	check(1, false, 2)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	check(0, false, 1)
}
