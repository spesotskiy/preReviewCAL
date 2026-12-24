package workspace

import (
	"bufio"
	"encoding/gob"
	"hash/fnv"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	"prereviewcal/internal/config"
)

// indexCacheVersion is the on-disk gob cache schema version. Caches with any
// other version are silently ignored and rebuilt.
const indexCacheVersion = 2

const indexCacheFileName = "index.gob"

// cachedLoadParseCount counts files actually parsed during LoadDirsCached.
// It exists so tests (and diagnostics) can verify warm-cache hits; it is not
// part of the production contract.
var cachedLoadParseCount atomic.Int64

// indexCacheFile is the gob root stored in <cacheDir>/index.gob.
type indexCacheFile struct {
	Version int
	Files   []*cachedFileEntry
}

// cachedFileEntry is one cached disk file. Entry retains the full Raw bytes
// because Snapshot.WorkspaceIndex lazily re-parses entry.Raw for disk sources
// (see snapshot.go); dropping Raw would make a warm-loaded snapshot's
// WorkspaceIndex silently lose schemas. Symbols is reused without re-parsing
// when (size, mtime) or the content hash matches.
//
// A NonObject entry is a marker for a successfully read file that does not
// parse as a C/AL object (e.g. a notes file stored next to real objects). It
// carries only the file stamp and content hash — never the file bytes — so
// repeat loads neither re-parse the file nor rewrite index.gob just because
// such a file exists. Adding the field is gob-compatible with existing v2
// caches (absent field decodes as false), so the version stays 2; a v2 cache
// without markers is rebuilt once and then becomes stable.
type cachedFileEntry struct {
	PathKey     string
	Path        string
	DirIndex    int
	RelPath     string
	Size        int64
	ModTimeNano int64
	Hash        uint64 // FNV-1a 64-bit of the file bytes
	Entry       *Entry
	NonObject   bool // Entry is nil; Hash/Size/ModTimeNano identify the skipped file
}

type cachedDiscovery struct {
	path      string
	pathKey   string
	dirIndex  int
	relPath   string
	size      int64
	modTimeNs int64
}

// LoadDirsCached behaves like LoadDirs (same file discovery and precedence)
// but additionally persists a gob index cache at <cacheDir>/index.gob and can
// reuse it on later loads. A file whose size and mtime match its cache entry
// is reused without reading its bytes; when only mtime differs, the bytes are
// read and compared by hash before re-parsing. A missing, corrupt, truncated,
// or wrong-version cache is silently ignored and rebuilt; cache failures
// never fail the load. Files are parsed concurrently with a
// GOMAXPROCS-sized worker pool. An empty cacheDir disables persistence.
func (st *Store) LoadDirsCached(cacheDir string, dirs ...string) (*Snapshot, error) {
	st.mu.Lock()
	defer st.mu.Unlock()

	st.dirs = append([]string(nil), dirs...)
	files := discoverCachedFiles(st.naming, dirs)
	cacheByKey := loadIndexCache(cacheDir)
	staleCache := false
	for pk, ce := range cacheByKey {
		if ce == nil || !st.naming.IsObjectFile(ce.Path) {
			delete(cacheByKey, pk)
			staleCache = true
		}
	}

	results := make([]*diskRecord, len(files))
	cacheOut := make([]*cachedFileEntry, len(files))
	reparsedFlags := make([]bool, len(files))
	// Persisting is needed whenever anything was (re)parsed, deleted, or its
	// stamp changed; a pure fast-stat warm hit leaves the cache file untouched.
	dirty := staleCache || len(cacheByKey) != len(files)

	workers := runtime.GOMAXPROCS(0)
	if workers < 1 {
		workers = 1
	}
	if workers > len(files) {
		workers = len(files)
	}
	if workers <= 1 {
		for i := range files {
			rec, ce, reparsed := resolveCachedFile(files[i], cacheByKey)
			results[i] = rec
			cacheOut[i] = ce
			reparsedFlags[i] = reparsed
		}
	} else {
		jobs := make(chan int)
		var wg sync.WaitGroup
		for w := 0; w < workers; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := range jobs {
					rec, ce, reparsed := resolveCachedFile(files[i], cacheByKey)
					// Each worker writes a distinct index, so no locking needed.
					results[i] = rec
					cacheOut[i] = ce
					reparsedFlags[i] = reparsed
				}
			}()
		}
		for i := range files {
			jobs <- i
		}
		close(jobs)
		wg.Wait()
	}
	for _, r := range reparsedFlags {
		dirty = dirty || r
	}

	disks := make(map[string]*diskRecord, len(results))
	for i, rec := range results {
		if rec == nil {
			continue
		}
		disks[files[i].pathKey] = rec
	}
	st.diskFiles = disks

	if cacheDir != "" {
		if dirty {
			entries := make([]*cachedFileEntry, 0, len(cacheOut))
			for _, ce := range cacheOut {
				if ce != nil {
					entries = append(entries, ce)
				}
			}
			// Cache write failures must never fail the load.
			_ = writeIndexCache(cacheDir, &indexCacheFile{Version: indexCacheVersion, Files: entries})
		} else if len(cacheByKey) > 0 {
			// Backfill .gitignore for existing caches created before auto-ignore existed.
			ensureCacheGitIgnore(cacheDir)
		}
	}

	snap, _ := st.rebuildLocked()
	return snap, nil
}

// discoverCachedFiles walks each directory once, taking size/mtime from the
// directory entry (d.Info() reuses the metadata WalkDir already fetched, so
// no per-file os.Stat is needed). Within a directory files are ordered by
// slash-normalized relative path — exactly the order collectObjectFiles
// produced — and directories are processed in argument order, so the first
// occurrence of a path wins.
func discoverCachedFiles(naming config.FileNamingConfig, dirs []string) []cachedDiscovery {
	var out []cachedDiscovery
	seen := make(map[string]bool)
	for di, dir := range dirs {
		if strings.TrimSpace(dir) == "" {
			continue
		}
		var local []cachedDiscovery
		_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if d != nil && d.IsDir() && path != dir && isHiddenDirName(d.Name()) {
				return filepath.SkipDir
			}
			if err != nil || d == nil || d.IsDir() {
				return nil
			}
			if !naming.IsObjectFile(d.Name()) {
				return nil
			}
			var info fs.FileInfo
			if d.Type()&fs.ModeSymlink != 0 {
				info, err = os.Stat(path)
			} else {
				info, err = d.Info()
			}
			if err != nil || info == nil || info.IsDir() {
				return nil
			}
			local = append(local, cachedDiscovery{
				path:      path,
				dirIndex:  di,
				relPath:   relToDir(dir, path),
				size:      info.Size(),
				modTimeNs: info.ModTime().UnixNano(),
			})
			return nil
		})
		sort.Slice(local, func(i, j int) bool {
			return local[i].relPath < local[j].relPath
		})
		for _, f := range local {
			pk := pathKey(f.path)
			if pk == "" || seen[pk] {
				continue
			}
			seen[pk] = true
			f.pathKey = pk
			out = append(out, f)
		}
	}
	return out
}

// resolveCachedFile returns the disk record for one discovered file, its
// cache entry for persistence, and whether the file was re-parsed (or its
// stamp refreshed) so the caller knows the cache must be rewritten.
func resolveCachedFile(f cachedDiscovery, cacheByKey map[string]*cachedFileEntry) (*diskRecord, *cachedFileEntry, bool) {
	ce := cacheByKey[f.pathKey]
	valid := ce != nil && ce.Size == f.size && cachedEntryValid(ce)
	if valid && ce.ModTimeNano == f.modTimeNs {
		rec, current := restoreCachedFile(f, ce)
		return rec, current, false
	}
	data, err := os.ReadFile(f.path)
	if err != nil {
		// Read failures must be retried, never cached as non-objects.
		return nil, nil, false
	}
	if valid && hashFileBytes(data) == ce.Hash {
		rec, current := restoreCachedFile(f, ce)
		return rec, current, true
	}
	return parseCachedFile(f, data)
}

func restoreCachedFile(f cachedDiscovery, ce *cachedFileEntry) (*diskRecord, *cachedFileEntry) {
	entry := shallowCachedEntry(ce.Entry, f.path)
	return newDiskRecord(f, entry), newCachedEntry(f, ce.Hash, entry)
}

func parseCachedFile(f cachedDiscovery, data []byte) (*diskRecord, *cachedFileEntry, bool) {
	cachedLoadParseCount.Add(1)
	entry, _ := parseEntryData(f.path, "", false, data)
	return newDiskRecord(f, entry), newCachedEntry(f, hashFileBytes(data), entry), true
}

func newDiskRecord(f cachedDiscovery, entry *Entry) *diskRecord {
	if entry == nil {
		return nil
	}
	return &diskRecord{path: f.path, dirIndex: f.dirIndex, relPath: f.relPath, entry: entry}
}

func newCachedEntry(f cachedDiscovery, hash uint64, entry *Entry) *cachedFileEntry {
	return &cachedFileEntry{
		PathKey:     f.pathKey,
		Path:        f.path,
		DirIndex:    f.dirIndex,
		RelPath:     f.relPath,
		Size:        f.size,
		ModTimeNano: f.modTimeNs,
		Hash:        hash,
		Entry:       entry,
		NonObject:   entry == nil,
	}
}

// shallowCachedEntry copies a cached entry, correcting the path for the
// currently discovered file while sharing the immutable Symbols and Raw.
func shallowCachedEntry(cached *Entry, path string) *Entry {
	if cached == nil {
		return nil
	}
	cp := *cached
	cp.Path = path
	cp.URI = ""
	cp.FromOverlay = false
	return &cp
}

func cachedEntryValid(ce *cachedFileEntry) bool {
	if ce == nil {
		return false
	}
	if ce.NonObject {
		return ce.Entry == nil && ce.Hash != 0
	}
	if ce.Entry == nil || ce.Entry.Symbols == nil {
		return false
	}
	if ce.Entry.Key.ID <= 0 || strings.TrimSpace(ce.Entry.Key.Type) == "" {
		return false
	}
	if ce.Entry.Symbols.ObjectID != ce.Entry.Key.ID {
		return false
	}
	return CanonicalObjectType(ce.Entry.Symbols.ObjectType) == ce.Entry.Key.Type
}

func hashFileBytes(data []byte) uint64 {
	h := fnv.New64a()
	_, _ = h.Write(data)
	return h.Sum64()
}

func loadIndexCache(cacheDir string) map[string]*cachedFileEntry {
	out := make(map[string]*cachedFileEntry)
	if strings.TrimSpace(cacheDir) == "" {
		return out
	}
	f, err := os.Open(filepath.Join(cacheDir, indexCacheFileName))
	if err != nil {
		return out
	}
	defer f.Close()
	var decoded indexCacheFile
	if err := gob.NewDecoder(bufio.NewReaderSize(f, 256*1024)).Decode(&decoded); err != nil {
		return out
	}
	if decoded.Version != indexCacheVersion {
		return out
	}
	for _, ce := range decoded.Files {
		if ce == nil {
			continue
		}
		pk := ce.PathKey
		if pk == "" {
			pk = pathKey(ce.Path)
		}
		if pk == "" {
			continue
		}
		ce.PathKey = pk
		out[pk] = ce
	}
	return out
}

const cacheGitIgnoreContent = "# Created by PreReviewCAL automatically.\n*\n"

// ensureCacheGitIgnore creates a self-ignoring .gitignore (containing "*") in
// the .prereviewcal runtime directory (when cacheDir is <root>/.prereviewcal/<sub...>)
// or in cacheDir itself otherwise. Existing .gitignore files are never overwritten,
// and errors are ignored so cache operations never fail.
func ensureCacheGitIgnore(cacheDir string) {
	clean := filepath.Clean(strings.TrimSpace(cacheDir))
	if clean == "" || clean == "." {
		return
	}
	targetDir := clean
	if parent := filepath.Dir(clean); filepath.Base(parent) == ".prereviewcal" {
		targetDir = parent
	}
	path := filepath.Join(targetDir, ".gitignore")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	_, _ = f.WriteString(cacheGitIgnoreContent)
	_ = f.Close()
}

func writeIndexCache(cacheDir string, cache *indexCacheFile) error {
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		return err
	}
	ensureCacheGitIgnore(cacheDir)
	tmp, err := os.CreateTemp(cacheDir, "index-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	bw := bufio.NewWriterSize(tmp, 256*1024)
	if err := gob.NewEncoder(bw).Encode(cache); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := bw.Flush(); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	dest := filepath.Join(cacheDir, indexCacheFileName)
	if err := os.Rename(tmpName, dest); err != nil {
		// Windows rename-over-existing fallback.
		_ = os.Remove(dest)
		if err2 := os.Rename(tmpName, dest); err2 != nil {
			_ = os.Remove(tmpName)
			return err2
		}
	}
	return nil
}
