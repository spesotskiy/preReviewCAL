package workspace

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	"prereviewcal/internal/config"
	"prereviewcal/internal/objectfile"
)

type diskRecord struct {
	path     string
	dirIndex int
	relPath  string
	entry    *Entry
}

type overlayRecord struct {
	key   string
	uri   string
	path  string
	text  string
	entry *Entry // nil while the overlay text is not parseable
}

// Store is the thread-safe owner of the current Snapshot. Mutating methods
// build a new immutable Snapshot (copy-on-write over unchanged Entry pointers)
// and atomically publish it.
type Store struct {
	mu        sync.Mutex
	naming    config.FileNamingConfig
	dirs      []string
	diskFiles map[string]*diskRecord
	overlays  map[string]*overlayRecord
	snap      atomic.Pointer[Snapshot]
}

// NewStore creates a workspace store that parses object files according to
// naming. The initial snapshot is empty (version 0) until LoadDirs runs.
func NewStore(naming config.FileNamingConfig) *Store {
	if strings.TrimSpace(naming.Template) == "" {
		def := config.Default().FileNaming
		naming.Template = def.Template
		if len(naming.TypePrefixes) == 0 {
			naming.TypePrefixes = def.TypePrefixes
		}
	}
	st := &Store{
		naming:    naming,
		diskFiles: make(map[string]*diskRecord),
		overlays:  make(map[string]*overlayRecord),
	}
	st.snap.Store(&Snapshot{
		version:   0,
		naming:    naming,
		entries:   make(map[ObjectKey]*Entry),
		ambiguous: make(map[ObjectKey]bool),
	})
	return st
}

// Snapshot returns the currently published immutable snapshot.
func (st *Store) Snapshot() *Snapshot {
	if st == nil {
		return nil
	}
	return st.snap.Load()
}

// IsObjectFile reports whether path has the source extension of the store's
// effective file-naming template (case-insensitive).
func (st *Store) IsObjectFile(path string) bool {
	if st == nil {
		return false
	}
	return st.naming.IsObjectFile(path)
}

// LoadDirs walks object files recursively across dirs in the given order and
// builds the initial snapshot. Files are visited deterministically (sorted by
// slash-normalized relative path within each directory); when the same object
// key appears more than once, the earlier directory wins and the key is marked
// ambiguous.
func (st *Store) LoadDirs(dirs ...string) (*Snapshot, error) {
	st.mu.Lock()
	defer st.mu.Unlock()

	st.dirs = append([]string(nil), dirs...)
	disks := make(map[string]*diskRecord)
	for di, dir := range dirs {
		if strings.TrimSpace(dir) == "" {
			continue
		}
		for _, path := range collectObjectFiles(dir, st.naming) {
			pk := pathKey(path)
			if pk == "" {
				continue
			}
			if _, exists := disks[pk]; exists {
				continue
			}
			data, err := os.ReadFile(path)
			if err != nil {
				continue
			}
			entry, ok := parseEntryData(path, "", false, data)
			if !ok {
				continue
			}
			disks[pk] = &diskRecord{
				path:     path,
				dirIndex: di,
				relPath:  relToDir(dir, path),
				entry:    entry,
			}
		}
	}
	st.diskFiles = disks
	snap, _ := st.rebuildLocked()
	return snap, nil
}

// SetOverlay registers or updates an open editor buffer overlay. The overlay
// takes precedence over any disk version with the same object key. Unparseable
// text keeps the overlay registered (it appears in OpenURIs) without touching
// other entries; if an earlier version of this overlay had a valid key, that
// key is removed so disk fallback (if any) re-emerges.
func (st *Store) SetOverlay(uri, path, text string) (*Snapshot, []ObjectKey) {
	st.mu.Lock()
	defer st.mu.Unlock()

	mapKey := overlayMapKey(uri, path)
	old := st.overlays[mapKey]
	raw := []byte(text)

	var entry *Entry
	if old != nil && old.entry != nil && old.entry.URI == uri && old.entry.Path == path &&
		bytes.Equal(old.entry.Raw, raw) {
		entry = old.entry
	} else if parsed, ok := parseEntryData(path, uri, true, raw); ok {
		if old != nil && old.entry != nil && old.entry.URI == uri && old.entry.Path == path &&
			bytes.Equal(old.entry.Raw, parsed.Raw) {
			entry = old.entry
		} else {
			entry = parsed
		}
	}

	st.overlays[mapKey] = &overlayRecord{
		key:   mapKey,
		uri:   uri,
		path:  path,
		text:  text,
		entry: entry,
	}

	var touched []ObjectKey
	if old != nil && old.entry != nil {
		touched = append(touched, old.entry.Key)
	}
	if entry != nil {
		touched = append(touched, entry.Key)
	}
	return st.publishLocked(false, touched...)
}

// RemoveOverlay closes an open editor buffer so the disk version (if any)
// takes effect again in the new snapshot.
func (st *Store) RemoveOverlay(uri string) (*Snapshot, []ObjectKey) {
	st.mu.Lock()
	defer st.mu.Unlock()

	rec := st.overlays[uri]
	if rec == nil {
		for _, r := range st.overlays {
			if r.uri == uri {
				rec = r
				break
			}
		}
	}
	if rec == nil {
		return st.snap.Load(), nil
	}
	delete(st.overlays, rec.key)
	if rec.entry != nil {
		return st.publishLocked(false, rec.entry.Key)
	}
	return st.publishLocked(false)
}

// NotifyFileChanged incrementally reloads one watched object file (new, modified
// or unreadable) into a new snapshot, reusing every unaffected Entry pointer.
func (st *Store) NotifyFileChanged(path string) (*Snapshot, []ObjectKey) {
	st.mu.Lock()
	defer st.mu.Unlock()

	if !st.naming.IsObjectFile(path) {
		return st.snap.Load(), nil
	}
	if dirIndex, relPath := st.locateLocked(path); dirIndex < len(st.dirs) && hasHiddenDirSegment(relPath) {
		return st.snap.Load(), nil
	}
	pk := pathKey(path)
	old := st.diskFiles[pk]
	data, err := os.ReadFile(path)
	if err != nil {
		if old == nil {
			return st.snap.Load(), nil
		}
		delete(st.diskFiles, pk)
		return st.rebuildLocked(old.entry.Key)
	}
	entry, ok := parseEntryData(path, "", false, data)
	if !ok {
		if old == nil {
			return st.snap.Load(), nil
		}
		delete(st.diskFiles, pk)
		return st.rebuildLocked(old.entry.Key)
	}
	if old != nil && old.entry != nil && old.entry.Path == entry.Path &&
		bytes.Equal(old.entry.Raw, entry.Raw) {
		entry = old.entry
	}
	dirIndex, relPath := st.locateLocked(path)
	rec := old
	if rec == nil {
		rec = &diskRecord{}
	}
	rec.path = path
	rec.dirIndex = dirIndex
	rec.relPath = relPath
	rec.entry = entry
	st.diskFiles[pk] = rec

	var touched []ObjectKey
	if old != nil && old.entry != nil {
		touched = append(touched, old.entry.Key)
	}
	touched = append(touched, entry.Key)
	return st.rebuildLocked(touched...)
}

// TracksPath reports whether path lies inside one of the loaded directories
// and outside their hidden subdirectories, i.e. whether a disk event for it can
// change this store. It does not check the file extension or existence.
func (st *Store) TracksPath(path string) bool {
	if st == nil || strings.TrimSpace(path) == "" {
		return false
	}
	st.mu.Lock()
	defer st.mu.Unlock()

	if len(st.dirs) == 0 {
		return false
	}
	dirIndex, relPath := st.locateLocked(path)
	return dirIndex < len(st.dirs) && !hasHiddenDirSegment(relPath)
}

// NotifyFileDeleted removes a watched disk file from the workspace; duplicate
// fallbacks for the same object key (if any) take over and ambiguity is
// recalculated.
func (st *Store) NotifyFileDeleted(path string) (*Snapshot, []ObjectKey) {
	st.mu.Lock()
	defer st.mu.Unlock()

	if !st.naming.IsObjectFile(path) {
		return st.snap.Load(), nil
	}
	pk := pathKey(path)
	old := st.diskFiles[pk]
	if old == nil {
		return st.snap.Load(), nil
	}
	delete(st.diskFiles, pk)
	return st.rebuildLocked(old.entry.Key)
}

// sortedDiskEntriesLocked orders immutable entries winner-first for each key.
// Only disk changes can change this order. Overlays reuse the previous slice.
func (st *Store) sortedDiskEntriesLocked() []*Entry {
	diskRecs := make([]*diskRecord, 0, len(st.diskFiles))
	for _, rec := range st.diskFiles {
		if rec != nil && rec.entry != nil {
			diskRecs = append(diskRecs, rec)
		}
	}
	sort.Slice(diskRecs, func(i, j int) bool {
		if c := compareObjectKeys(diskRecs[i].entry.Key, diskRecs[j].entry.Key); c != 0 {
			return c < 0
		}
		if diskRecs[i].dirIndex != diskRecs[j].dirIndex {
			return diskRecs[i].dirIndex < diskRecs[j].dirIndex
		}
		if diskRecs[i].relPath != diskRecs[j].relPath {
			return diskRecs[i].relPath < diskRecs[j].relPath
		}
		return diskRecs[i].path < diskRecs[j].path
	})
	diskAll := make([]*Entry, 0, len(diskRecs))
	for _, rec := range diskRecs {
		diskAll = append(diskAll, rec.entry)
	}
	return diskAll
}

// rebuildLocked publishes the result of a disk change or bulk load.
func (st *Store) rebuildLocked(touched ...ObjectKey) (*Snapshot, []ObjectKey) {
	return st.publishLocked(true, touched...)
}

// publishLocked builds an immutable snapshot and returns affected object keys.
// For a single overlay edit only its previous and current keys can change.
func (st *Store) publishLocked(diskChanged bool, touched ...ObjectKey) (*Snapshot, []ObjectKey) {
	prev := st.snap.Load()

	ovs := make([]*overlayRecord, 0, len(st.overlays))
	for _, rec := range st.overlays {
		ovs = append(ovs, rec)
	}
	sort.Slice(ovs, func(i, j int) bool {
		if ovs[i].uri != ovs[j].uri {
			return ovs[i].uri < ovs[j].uri
		}
		if ovs[i].path != ovs[j].path {
			return ovs[i].path < ovs[j].path
		}
		return ovs[i].key < ovs[j].key
	})

	uriSeen := make(map[string]bool)
	var openURIs []string
	var overlayAll []*Entry
	overlayByKey := make(map[ObjectKey][]*overlayRecord)
	for _, rec := range ovs {
		if !uriSeen[rec.uri] {
			uriSeen[rec.uri] = true
			openURIs = append(openURIs, rec.uri)
		}
		if rec.entry == nil {
			continue
		}
		overlayAll = append(overlayAll, rec.entry)
		overlayByKey[rec.entry.Key] = append(overlayByKey[rec.entry.Key], rec)
	}
	sort.Strings(openURIs)

	var diskAll []*Entry
	if diskChanged || prev == nil {
		diskAll = st.sortedDiskEntriesLocked()
	} else {
		diskAll = prev.diskAll
	}
	entries := make(map[ObjectKey]*Entry, len(diskAll)+len(overlayByKey))
	ambiguous := make(map[ObjectKey]bool)
	for _, entry := range diskAll {
		if entries[entry.Key] != nil {
			ambiguous[entry.Key] = true
			continue
		}
		entries[entry.Key] = entry
	}
	for key, recs := range overlayByKey {
		if len(recs) == 0 {
			continue
		}
		entries[key] = recs[0].entry
		if len(recs) > 1 {
			ambiguous[key] = true
		} else {
			// A single overlay deterministically overrides disk duplicates.
			delete(ambiguous, key)
		}
	}

	version := uint64(1)
	if prev != nil {
		version = prev.version + 1
	}
	next := &Snapshot{
		version:            version,
		naming:             st.naming,
		entries:            entries,
		ambiguous:          ambiguous,
		openURIs:           openURIs,
		openOverlayEntries: overlayAll,
		overlayAll:         overlayAll,
		diskAll:            diskAll,
	}

	changed := make(map[ObjectKey]bool)
	for _, k := range touched {
		k = canonicalObjectKey(k)
		if k.Type != "" && k.ID > 0 {
			changed[k] = true
		}
	}
	if diskChanged && prev != nil {
		for key, oldEntry := range prev.entries {
			newEntry, ok := entries[key]
			if !ok || newEntry != oldEntry || prev.ambiguous[key] != ambiguous[key] {
				changed[key] = true
			}
		}
		for key := range entries {
			if _, ok := prev.entries[key]; !ok {
				changed[key] = true
			}
		}
		for key := range ambiguous {
			if !prev.ambiguous[key] {
				changed[key] = true
			}
		}
	} else if prev == nil {
		for key := range entries {
			changed[key] = true
		}
	}

	st.snap.Store(next)
	affected := make([]ObjectKey, 0, len(changed))
	for key := range changed {
		affected = append(affected, key)
	}
	sort.Slice(affected, func(i, j int) bool {
		return compareObjectKeys(affected[i], affected[j]) < 0
	})
	return next, affected
}

func parseEntryData(path, uri string, fromOverlay bool, data []byte) (*Entry, bool) {
	raw := make([]byte, len(data))
	copy(raw, data)
	head, _ := objectfile.SplitRawLayoutTail(raw)
	obj, err := objectfile.Parse(head)
	if err != nil || obj == nil || obj.ObjectID <= 0 || strings.TrimSpace(obj.ObjectType) == "" {
		return nil, false
	}
	key := ObjectKey{Type: CanonicalObjectType(obj.ObjectType), ID: obj.ObjectID}
	syms := objectfile.ExtractObjectSymbols(obj)
	if syms == nil {
		return nil, false
	}
	return &Entry{
		Key:         key,
		Path:        path,
		URI:         uri,
		FromOverlay: fromOverlay,
		Symbols:     syms,
		Raw:         raw,
	}, true
}

func collectObjectFiles(dir string, naming config.FileNamingConfig) []string {
	type pathWithRel struct {
		path string
		rel  string
	}
	var found []pathWithRel
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if d != nil && d.IsDir() && path != dir && isHiddenDirName(d.Name()) {
			return filepath.SkipDir
		}
		if err != nil || d == nil {
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if naming.IsObjectFile(d.Name()) {
			rel, _ := filepath.Rel(dir, path)
			found = append(found, pathWithRel{path: path, rel: filepath.ToSlash(rel)})
		}
		return nil
	})
	sort.Slice(found, func(i, j int) bool {
		return found[i].rel < found[j].rel
	})
	if len(found) == 0 {
		return nil
	}
	paths := make([]string, len(found))
	for i := range found {
		paths[i] = found[i].path
	}
	return paths
}

func relToDir(dir, path string) string {
	if rel, err := filepath.Rel(dir, path); err == nil {
		return filepath.ToSlash(rel)
	}
	return filepath.ToSlash(filepath.Base(path))
}

// locateLocked returns the deterministic precedence (directory index, relative
// path) for a disk path. Files outside all loaded dirs sort after them.
func (st *Store) locateLocked(path string) (int, string) {
	abs := normAbs(path)
	for i, dir := range st.dirs {
		if strings.TrimSpace(dir) == "" {
			continue
		}
		from, to := normAbs(dir), abs
		if runtime.GOOS == "windows" {
			from = strings.ToLower(from)
			to = strings.ToLower(to)
		}
		rel, err := filepath.Rel(from, to)
		if err == nil && rel != "." && rel != ".." &&
			!strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel) {
			return i, filepath.ToSlash(rel)
		}
	}
	return len(st.dirs), filepath.ToSlash(filepath.Base(abs))
}

// hasHiddenDirSegment reports whether any directory segment of a slash-separated
// relative path (the file name itself excluded) is a hidden directory.
func hasHiddenDirSegment(relPath string) bool {
	segments := strings.Split(filepath.ToSlash(relPath), "/")
	for _, seg := range segments[:len(segments)-1] {
		if isHiddenDirName(seg) {
			return true
		}
	}
	return false
}

// isHiddenDirName reports whether a directory name marks a hidden or tooling
// directory (.git, .cline, .vscode, ...). "." and ".." are not hidden.
func isHiddenDirName(name string) bool {
	return len(name) > 1 && name[0] == '.' && name != ".."
}

func overlayMapKey(uri, path string) string {
	if uri != "" {
		return uri
	}
	return "\x00path:" + pathKey(path)
}

func normAbs(p string) string {
	if p == "" {
		return ""
	}
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	return filepath.Clean(p)
}

func pathKey(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	p = normAbs(p)
	if runtime.GOOS == "windows" {
		p = strings.ToLower(p)
	}
	return p
}
