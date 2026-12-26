package objectfile

import (
	"os"
	"strings"
	"sync"

	"prereviewcal/internal/config"
)

// TableSchema holds field and public procedure metadata for a NAV object
// (used for strict WITH resolution in CAL005 and schema-aware checks CAL059-CAL063).
type TableSchema struct {
	TableID        int // object ID of the table/codeunit/page/... the schema belongs to
	ObjectType     string
	TableName      string
	Fields         map[string]string        // lowercased field name -> canonical field name
	FieldDefs      map[string]*TableField   // lowercased field name -> full field metadata
	FieldsByID     map[int]*TableField      // field ID -> full field metadata
	PrimaryKey     []string                 // primary key field names in declared order
	FieldOptions    map[string][]string          // lowercased field name -> OptionString values
	ProcSignatures  map[string]ProcSignature     // public procedures only, keyed by lowercased name
	Procs           map[string]string            // lowercased public procedure name -> canonical name
	LocalProcs      map[string]bool              // lowercased LOCAL non-event procedure names
	EventPublishers map[string]EventPublisherInfo // lowercased [Integration]/[Business] publishers (incl. LOCAL)
	IsVirtual       bool                         // true for built-in NAV virtual/system tables (>= 2000000000)
}

// HasField reports whether the table declares a field with the given name (case-insensitive).
func (ts *TableSchema) HasField(name string) bool {
	if ts == nil {
		return false
	}
	_, ok := ts.Fields[strings.ToLower(name)]
	return ok
}

// Field returns the full TableField metadata for name (case-insensitive), or nil.
func (ts *TableSchema) Field(name string) *TableField {
	if ts == nil {
		return nil
	}
	return ts.FieldDefs[strings.ToLower(name)]
}

// FieldByID returns the full TableField metadata for a numeric field ID, or nil.
func (ts *TableSchema) FieldByID(id int) *TableField {
	if ts == nil {
		return nil
	}
	return ts.FieldsByID[id]
}

// PrimaryKeyFields resolves PrimaryKey names to TableField pointers in PK order.
// Returns nil if PrimaryKey is empty or any key field cannot be resolved.
func (ts *TableSchema) PrimaryKeyFields() []*TableField {
	if ts == nil || len(ts.PrimaryKey) == 0 {
		return nil
	}
	out := make([]*TableField, 0, len(ts.PrimaryKey))
	for _, name := range ts.PrimaryKey {
		f := ts.Field(name)
		if f == nil {
			return nil
		}
		out = append(out, f)
	}
	return out
}

// HasProc reports whether the object declares a public procedure with the given name.
func (ts *TableSchema) HasProc(name string) bool {
	if ts == nil {
		return false
	}
	_, ok := ts.Procs[strings.ToLower(name)]
	return ok
}

type schemaKey struct {
	objectType string
	id         int
}

// WorkspaceIndex lazily indexes NAV object files (tables and other objects) in a
// directory using FileNamingConfig: tables provide field schemas, all objects
// provide their public procedure lists (task 1.3).
type WorkspaceIndex struct {
	naming      config.FileNamingConfig
	mu          sync.RWMutex
	byKey       map[schemaKey]*TableSchema
	byPath      map[schemaKey]string
	headerNames map[schemaKey]string
	sources     map[schemaKey]SchemaSource
	sourceLoads map[schemaKey]*sourceLoad
	loaded      map[schemaKey]bool
	frozen      bool
	ambiguous   map[schemaKey]bool
	// A prepared workspace has a fixed inventory shared by all objects.
	tableNamesOnce sync.Once
	tableNames     map[string]int
}

// NewWorkspaceIndex scans dir recursively for object files with the source
// extension of the configured FileNamingConfig.
func NewWorkspaceIndex(dir string, naming config.FileNamingConfig) *WorkspaceIndex {
	idx := &WorkspaceIndex{
		naming:      naming,
		ambiguous:   make(map[schemaKey]bool),
		byKey:       make(map[schemaKey]*TableSchema),
		byPath:      make(map[schemaKey]string),
		headerNames: make(map[schemaKey]string),
		sources:     make(map[schemaKey]SchemaSource),
		sourceLoads: make(map[schemaKey]*sourceLoad),
		loaded:      make(map[schemaKey]bool),
	}
	for _, source := range SymbolsDirSources(dir, naming) {
		key := schemaKey{indexType(source.ObjectType), source.ID}
		idx.byPath[key] = source.Path
		if source.Name != "" {
			idx.headerNames[key] = source.Name
		}
		if source.duplicate {
			idx.ambiguous[key] = true
		}
	}
	return idx
}

func indexType(objectType string) string {
	switch strings.ToLower(objectType) {
	case "record":
		return "Table"
	case "port":
		return "XMLport"
	}
	return canonicalType(objectType)
}

// IndexedObject describes one file discovered by WorkspaceIndex scanning.
type IndexedObject struct {
	ObjectType string
	ID         int
	Path       string
}

// ListObjects returns all (type, id, path) triples discovered while scanning the
// objects directory (used by CAL040 to build the baseline ID set).
func (idx *WorkspaceIndex) ListObjects() []IndexedObject {
	if idx == nil {
		return nil
	}
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	out := make([]IndexedObject, 0, len(idx.byPath))
	for k, path := range idx.byPath {
		out = append(out, IndexedObject{ObjectType: k.objectType, ID: k.id, Path: path})
	}
	return out
}

// SchemaFromObject builds a TableSchema directly from a parsed ObjectFile
// (fields + primary key + public, non-local procedures). Used for the object
// being processed itself and for lazily loaded workspace objects. The result
// is built once per ObjectFile and is safe for concurrent use.
func SchemaFromObject(obj *ObjectFile) *TableSchema {
	if obj == nil {
		return nil
	}
	obj.schemaOnce.Do(func() {
		obj.schema = buildSchemaFromObject(obj)
	})
	return obj.schema
}

func buildSchemaFromObject(obj *ObjectFile) *TableSchema {
	fields := make(map[string]string, len(obj.TableFields))
	fieldDefs := make(map[string]*TableField, len(obj.TableFields))
	fieldsByID := make(map[int]*TableField, len(obj.TableFields))
	for i := range obj.TableFields {
		f := obj.TableFields[i]
		fc := f
		lower := strings.ToLower(f.Name)
		fields[lower] = f.Name
		fieldDefs[lower] = &fc
		fieldsByID[f.ID] = &fc
	}
	var pk []string
	if len(obj.PrimaryKey) > 0 {
		pk = append([]string(nil), obj.PrimaryKey...)
	}
	procs := make(map[string]string)
	signatures := make(map[string]ProcSignature)
	if obj.Code != nil {
		cs := obj.CodeSection()
		for _, p := range cs.Procedures {
			if p.IsLocal || p.IsEvent || p.Name == "" {
				continue
			}
			key := strings.ToLower(p.Name)
			procs[key] = p.Name
			signatures[key] = obj.procSignature(p)
		}
	}
	ts := &TableSchema{
		TableID:         obj.ObjectID,
		ObjectType:      obj.ObjectType,
		TableName:       obj.ObjectName,
		Fields:          fields,
		FieldDefs:       fieldDefs,
		FieldsByID:      fieldsByID,
		PrimaryKey:      pk,
		Procs:           procs,
		ProcSignatures:  signatures,
		LocalProcs:      ExtractLocalProcNames(obj),
		EventPublishers: ExtractEventPublishersMap(obj),
		FieldOptions:    extractFieldOptions(obj),
	}
	return ts
}

// RegisterObject registers a parsed ObjectFile directly into the index
// (any object type: fields for tables, public procedures for everything).
func (idx *WorkspaceIndex) RegisterObject(obj *ObjectFile) {
	if idx == nil || idx.frozen || obj == nil {
		return
	}
	key := schemaKey{indexType(obj.ObjectType), obj.ObjectID}
	ts := SchemaFromObject(obj)
	idx.mu.Lock()
	if old := idx.byKey[key]; old != nil && !strings.EqualFold(old.TableName, ts.TableName) {
		idx.ambiguous[key] = true
	}
	idx.byKey[key] = ts
	idx.loaded[key] = true
	idx.mu.Unlock()
}

// RegisterTable registers a parsed Table ObjectFile directly into the index.
func (idx *WorkspaceIndex) RegisterTable(obj *ObjectFile) {
	if obj == nil || !strings.EqualFold(obj.ObjectType, "Table") {
		return
	}
	idx.RegisterObject(obj)
}

// LookupTable returns the TableSchema for tableID, parsing its file lazily if indexed.
func (idx *WorkspaceIndex) LookupTable(tableID int) *TableSchema {
	return idx.LookupObject("Table", tableID)
}

// LookupObject returns the schema for an object type + ID (Record subtype ID maps
// to "Table"), parsing its file lazily if indexed. Base type names such as
// "Record", "Codeunit", "Page" are accepted case-insensitively.
func (idx *WorkspaceIndex) LookupObject(objectType string, id int) *TableSchema {
	if idx == nil || id <= 0 || objectType == "" {
		return nil
	}
	key := schemaKey{indexType(objectType), id}

	idx.mu.RLock()
	if idx.loaded[key] {
		ts := idx.byKey[key]
		idx.mu.RUnlock()
		return ts
	}
	path, ok := idx.byPath[key]
	source := idx.sources[key]
	load := idx.sourceLoads[key]
	idx.mu.RUnlock()

	if load != nil {
		load.once.Do(func() {
			data, err := source.Read()
			if err == nil {
				load.schema = schemaFromSource(data, key)
			}
		})
		return load.schema
	}
	if !ok {
		if key.objectType == "Table" {
			if vt := LookupVirtualTable(id); vt != nil {
				return vt
			}
		}
		if !idx.frozen {
			idx.cacheMissing(key)
		}
		return nil
	}

	data, err := os.ReadFile(path)
	if err != nil {
		idx.cacheMissing(key)
		return nil
	}
	head, _ := SplitRawLayoutTail(data)
	obj, err := Parse(head)
	if err != nil {
		idx.cacheMissing(key)
		return nil
	}
	ts := SchemaFromObject(obj)

	idx.mu.Lock()
	if !idx.loaded[key] {
		idx.byKey[key] = ts
		idx.loaded[key] = true
	} else {
		ts = idx.byKey[key]
	}
	idx.mu.Unlock()
	return ts
}

func (idx *WorkspaceIndex) cacheMissing(key schemaKey) {
	idx.mu.Lock()
	idx.loaded[key] = true
	idx.mu.Unlock()
}

// AmbiguousID distinguishes a deterministic lookup winner from a safe
// target for source rewrites. Overlays still take priority over fallbacks.
func (idx *WorkspaceIndex) AmbiguousID(objectType string, id int) bool {
	if idx == nil {
		return false
	}
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	return idx.ambiguous[schemaKey{indexType(objectType), id}]
}
