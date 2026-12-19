package objectfile

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"prereviewcal/internal/config"
)

func objectNaming(template string) config.FileNamingConfig {
	naming := config.Default().FileNaming
	naming.Template = template
	return naming
}

func namedSchemaTable(id int, name, field string) []byte {
	return []byte(fmt.Sprintf("OBJECT Table %d %s\n{\n  FIELDS\n  {\n    { 1 ; ; %s ; Text20 }\n  }\n}\n", id, name, field))
}

func writeObjectFile(t *testing.T, dir, name string, content []byte) {
	t.Helper()
	path := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, content, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestWorkspaceIndexTemplateExtensionAndHeaderIdentity(t *testing.T) {
	dir := t.TempDir()
	naming := objectNaming("{prefix}{id} - {name}.navobj")

	writeObjectFile(t, dir, "t50101 - Standard.NAVOBJ", namedSchemaTable(50101, "Standard Table", "Standard Field"))
	writeObjectFile(t, dir, "not following template.navobj", namedSchemaTable(50102, "Header Table", "Header Field"))
	writeObjectFile(t, dir, "t50103 - Legacy Txt.txt", namedSchemaTable(50103, "Legacy Txt", "Txt Field"))
	writeObjectFile(t, dir, "t50104 - Legacy Cal.cal", namedSchemaTable(50104, "Legacy Cal", "Cal Field"))
	writeObjectFile(t, dir, "t50105 - Backup.navobj.bak", namedSchemaTable(50105, "Backup Table", "Backup Field"))
	writeObjectFile(t, dir, "t50106 - Mixed Txt.TxT", namedSchemaTable(50106, "Mixed Txt", "Mixed Txt Field"))
	writeObjectFile(t, dir, "t50107 - Mixed Cal.CaL", namedSchemaTable(50107, "Mixed Cal", "Mixed Cal Field"))
	writeObjectFile(t, dir, "broken object.navobj", []byte("not a NAV object"))
	writeObjectFile(t, dir, "t50109 - Service.json", namedSchemaTable(50109, "Service JSON", "JSON Field"))

	sources := SymbolsDirSources(dir, naming)
	if len(sources) != 2 {
		t.Fatalf("SymbolsDirSources len = %d, want 2: %+v", len(sources), sources)
	}
	sourceByID := make(map[int]SchemaSource, len(sources))
	for _, source := range sources {
		sourceByID[source.ID] = source
	}
	for id, wantPath := range map[int]string{
		50101: "t50101 - Standard.NAVOBJ",
		50102: "not following template.navobj",
	} {
		source, ok := sourceByID[id]
		if !ok || source.ObjectType != "Table" || filepath.Base(source.Path) != wantPath || source.Read == nil {
			t.Fatalf("source %d = %+v, want Table %s", id, source, wantPath)
		}
	}

	idx := NewWorkspaceIndex(dir, naming)
	if schema := idx.LookupTable(50101); schema == nil || !schema.HasField("Standard Field") {
		t.Fatalf("LookupTable(50101) = %+v", schema)
	}
	if schema := idx.LookupTable(50102); schema == nil || !schema.HasField("Header Field") || schema.TableName != "Header Table" {
		t.Fatalf("LookupTable(50102) = %+v, want header-indexed nonstandard file", schema)
	}
	for _, id := range []int{50103, 50104, 50105, 50106, 50107, 50108, 50109} {
		if schema := idx.LookupTable(id); schema != nil {
			t.Fatalf("LookupTable(%d) = %+v, want nil for non-template extension/invalid file", id, schema)
		}
	}

	objects := idx.ListObjects()
	if len(objects) != 2 {
		t.Fatalf("ListObjects len = %d, want 2: %+v", len(objects), objects)
	}
	objectIDs := make(map[int]string, len(objects))
	for _, obj := range objects {
		if obj.ObjectType != "Table" {
			t.Fatalf("ListObjects entry = %+v, want Table", obj)
		}
		objectIDs[obj.ID] = filepath.Base(obj.Path)
	}
	if objectIDs[50101] != "t50101 - Standard.NAVOBJ" || objectIDs[50102] != "not following template.navobj" {
		t.Fatalf("ListObjects IDs = %v", objectIDs)
	}
}

func TestWorkspaceIndexNonstandardDuplicateOrderAndTableNameByHeader(t *testing.T) {
	dir := t.TempDir()
	naming := objectNaming("{prefix}{id} - {name}.navobj")
	writeObjectFile(t, dir, "z/custom name.navobj", namedSchemaTable(50130, "Duplicate Target", "Later Field"))
	writeObjectFile(t, dir, "a/custom name.navobj", namedSchemaTable(50130, "Duplicate Target", "Earlier Field"))
	writeObjectFile(t, dir, "odd file.navobj", namedSchemaTable(50107, "Custom Target", "Code"))
	writeObjectFile(t, dir, "shared one.navobj", namedSchemaTable(50131, "Shared Name", "Field One"))
	writeObjectFile(t, dir, "shared two.navobj", namedSchemaTable(50132, "Shared Name", "Field Two"))

	idx := NewWorkspaceIndex(dir, naming)
	if len(idx.loaded) != 0 {
		t.Fatalf("fresh index unexpectedly loaded %d entries", len(idx.loaded))
	}
	names := idx.tableNameIndex()
	if len(idx.loaded) != 0 {
		t.Fatalf("tableNameIndex must not load object files, loaded=%d", len(idx.loaded))
	}
	if names["custom target"] != 50107 {
		t.Fatalf("header-derived table name = %d, want 50107 (map=%v)", names["custom target"], names)
	}
	if names["duplicate target"] != 50130 {
		t.Fatalf("same-ID duplicate header table name = %d, want 50130 (map=%v)", names["duplicate target"], names)
	}
	if _, ok := names["shared name"]; ok {
		t.Fatalf("ambiguous header-backed table name must be omitted, map=%v", names)
	}
	if !idx.AmbiguousID("Table", 50130) {
		t.Fatal("duplicate nonstandard-name files should mark Table 50130 ambiguous")
	}
	got := idx.LookupTable(50130)
	if got == nil || !got.HasField("Earlier Field") || got.HasField("Later Field") {
		t.Fatalf("lexically first nonstandard path should win: %+v", got)
	}
	if lookup := idx.TableNameLookup(); lookup("Custom Target") != 50107 {
		t.Fatalf("TableNameLookup(Custom Target) = %d, want 50107", lookup("Custom Target"))
	}
}
