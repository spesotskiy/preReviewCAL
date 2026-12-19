package workspace

import (
	"sort"
	"sync"

	"prereviewcal/internal/config"
	"prereviewcal/internal/objectfile"
)

// Entry is one immutable object record inside a Snapshot. Raw contains the
// exact bytes of the object (editor buffer for overlays, file bytes for disk
// entries) so later reads through an old snapshot never touch live disk files.
type Entry struct {
	Key         ObjectKey
	Path        string
	URI         string
	FromOverlay bool
	Symbols     *objectfile.ObjectSymbols
	Raw         []byte
}

// Snapshot is an immutable view of the workspace at one generation. Every
// field is populated at construction and never mutated afterwards, so any
// number of goroutines may read a Snapshot concurrently without locking.
type Snapshot struct {
	version   uint64
	naming    config.FileNamingConfig
	entries   map[ObjectKey]*Entry
	ambiguous map[ObjectKey]bool
	openURIs  []string

	// openOverlayEntries holds valid parsed entries for open buffers, sorted
	// by URI (one per valid open overlay).
	openOverlayEntries []*Entry
	// overlayAll and diskAll are the immutable input inventories used to build
	// the cached WorkspaceIndex. diskAll is ordered winner-first per key.
	overlayAll []*Entry
	diskAll    []*Entry

	indexOnce sync.Once
	index     *objectfile.WorkspaceIndex
}

// Version returns the monotonically increasing snapshot generation.
func (s *Snapshot) Version() uint64 {
	if s == nil {
		return 0
	}
	return s.version
}

// Symbols returns the extended symbols of the winning entry for objectType/id,
// or nil when no such object is present in the snapshot.
func (s *Snapshot) Symbols(objectType string, id int) *objectfile.ObjectSymbols {
	if s == nil || id <= 0 {
		return nil
	}
	key := canonicalObjectKey(ObjectKey{Type: objectType, ID: id})
	entry := s.entries[key]
	if entry == nil {
		return nil
	}
	return entry.Symbols
}

// Entry returns the winning immutable entry for objectType/id, or nil.
func (s *Snapshot) Entry(objectType string, id int) *Entry {
	if s == nil || id <= 0 {
		return nil
	}
	key := canonicalObjectKey(ObjectKey{Type: objectType, ID: id})
	return s.entries[key]
}

// TableSchema returns the schema for a Table ID, or nil when unavailable.
func (s *Snapshot) TableSchema(tableID int) *objectfile.TableSchema {
	syms := s.Symbols("Table", tableID)
	if syms == nil {
		return nil
	}
	return syms.Schema
}

// AllSymbols returns all winning object symbols in deterministic (type, ID)
// order.
func (s *Snapshot) AllSymbols() []*objectfile.ObjectSymbols {
	if s == nil || len(s.entries) == 0 {
		return nil
	}
	keys := make([]ObjectKey, 0, len(s.entries))
	for k := range s.entries {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return compareObjectKeys(keys[i], keys[j]) < 0 })
	out := make([]*objectfile.ObjectSymbols, 0, len(keys))
	for _, k := range keys {
		if entry := s.entries[k]; entry != nil && entry.Symbols != nil {
			out = append(out, entry.Symbols)
		}
	}
	return out
}

// Entries returns all winning immutable entries in deterministic (type, ID)
// order.
func (s *Snapshot) Entries() []*Entry {
	if s == nil || len(s.entries) == 0 {
		return nil
	}
	keys := make([]ObjectKey, 0, len(s.entries))
	for k := range s.entries {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return compareObjectKeys(keys[i], keys[j]) < 0 })
	out := make([]*Entry, 0, len(keys))
	for _, k := range keys {
		if entry := s.entries[k]; entry != nil {
			out = append(out, entry)
		}
	}
	return out
}

// AmbiguousID reports whether objectType/id has more than one competing source
// (duplicate disk files or duplicate overlays) in this snapshot.
func (s *Snapshot) AmbiguousID(objectType string, id int) bool {
	if s == nil || id <= 0 {
		return false
	}
	key := canonicalObjectKey(ObjectKey{Type: objectType, ID: id})
	return s.ambiguous[key]
}

// OpenURIs returns the sorted URIs of all currently open editor buffers,
// including buffers whose text is not currently parseable.
func (s *Snapshot) OpenURIs() []string {
	if s == nil || len(s.openURIs) == 0 {
		return nil
	}
	out := make([]string, len(s.openURIs))
	copy(out, s.openURIs)
	return out
}

// WorkspaceIndex returns a frozen WorkspaceIndex built from this snapshot's
// immutable entries. The index is constructed at most once and cached on the
// Snapshot. Lazy disk sources read the captured snapshot bytes, never live disk
// files, so an old snapshot keeps producing its original results.
func (s *Snapshot) WorkspaceIndex() *objectfile.WorkspaceIndex {
	if s == nil {
		return nil
	}
	s.indexOnce.Do(func() {
		inputs := make([][]byte, 0, len(s.overlayAll))
		for _, entry := range s.overlayAll {
			if entry == nil || len(entry.Raw) == 0 {
				continue
			}
			inputs = append(inputs, entry.Raw)
		}
		sources := make([]objectfile.SchemaSource, 0, len(s.diskAll))
		for _, e := range s.diskAll {
			if e == nil {
				continue
			}
			entry := e
			objectName := ""
			if entry.Symbols != nil {
				objectName = entry.Symbols.ObjectName
			}
			sources = append(sources, objectfile.SchemaSource{
				ObjectType: entry.Key.Type,
				ID:         entry.Key.ID,
				Name:       objectName,
				Path:       entry.Path,
				Read: func() ([]byte, error) {
					return entry.Raw, nil
				},
			})
		}
		idx, err := objectfile.PrepareWorkspaceIndex(s.naming, inputs, sources)
		if err != nil {
			// Snapshot entries were validated before inclusion, so this should
			// never happen. Fall back defensively to the disk inventory.
			idx, _ = objectfile.PrepareWorkspaceIndex(s.naming, nil, sources)
			if idx == nil {
				idx = objectfile.NewWorkspaceIndex("", s.naming)
			}
		}
		s.index = idx
	})
	return s.index
}
