package objectfile

import (
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"prereviewcal/internal/config"
)

func schemaTable(id int, field string) []byte {
	return []byte("OBJECT Table " + itoa(id) + " Snapshot\n{\n  FIELDS\n  {\n    { 1 ; ; " + field + " ; Text20 }\n  }\n}\n")
}

func itoa(n int) string {
	const digits = "0123456789"
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = digits[n%10]
		n /= 10
	}
	return string(buf[i:])
}

func TestPreparedWorkspaceOverlayPrecedenceAndImmutability(t *testing.T) {
	cfg := config.Default()
	idx, err := PrepareWorkspaceIndex(cfg.FileNaming, [][]byte{schemaTable(50123, "Selected Field")}, []SchemaSource{{
		ObjectType: "Table", ID: 50123,
		Read: func() ([]byte, error) { return schemaTable(50123, "Fallback Field"), nil },
	}})
	if err != nil {
		t.Fatal(err)
	}
	// Schema lookup is complete before this target (or any other target) is processed.
	initial := idx.LookupTable(50123)
	if initial == nil || !initial.HasField("Selected Field") {
		t.Fatalf("prepared overlay unavailable before processing: %+v", initial)
	}
	if initial.HasField("Fallback Field") {
		t.Fatal("fallback unexpectedly took precedence over selected overlay")
	}
	otherVersion, err := Parse(schemaTable(50123, "Worker Version"))
	if err != nil {
		t.Fatal(err)
	}
	idx.RegisterObject(otherVersion) // frozen worker registration must be a no-op
	if got := idx.LookupTable(50123); got != initial || !got.HasField("Selected Field") || got.HasField("Worker Version") {
		t.Fatalf("worker changed frozen schema: %+v", got)
	}
}

func TestPreparedWorkspaceDuplicateOrderIsDeterministic(t *testing.T) {
	cfg := config.Default()
	first := schemaTable(50124, "First")
	second := schemaTable(50124, "Second")
	idx, err := PrepareWorkspaceIndex(cfg.FileNaming, [][]byte{first, second}, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := idx.LookupTable(50124)
	if got == nil || !got.HasField("First") || got.HasField("Second") {
		t.Fatalf("first overlay should win duplicate key: %+v", got)
	}

	var reads atomic.Int32
	idx, err = PrepareWorkspaceIndex(cfg.FileNaming, nil, []SchemaSource{
		{ObjectType: "Table", ID: 50125, Read: func() ([]byte, error) { reads.Add(1); return schemaTable(50125, "Source First"), nil }},
		{ObjectType: "Table", ID: 50125, Read: func() ([]byte, error) { return schemaTable(50125, "Source Second"), nil }},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got = idx.LookupTable(50125); got == nil || !got.HasField("Source First") || got.HasField("Source Second") || reads.Load() != 1 {
		t.Fatalf("first source should win and load once: schema=%+v reads=%d", got, reads.Load())
	}
}

func TestPreparedWorkspaceMissingAndInvalidSources(t *testing.T) {
	cfg := config.Default()
	idx, err := PrepareWorkspaceIndex(cfg.FileNaming, nil, []SchemaSource{
		{ObjectType: "Table", ID: 50126, Read: func() ([]byte, error) { return nil, os.ErrNotExist }},
		{ObjectType: "Table", ID: 50127, Read: func() ([]byte, error) { return []byte("not an object"), nil }},
		{ObjectType: "Table", ID: 50128, Read: func() ([]byte, error) { return schemaTable(99999, "Wrong ID"), nil }},
		{ObjectType: "Table", ID: 50129, Read: func() ([]byte, error) { return nil, errors.New("blob unavailable") }},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []int{50126, 50127, 50128, 50129} {
		if got := idx.LookupTable(id); got != nil {
			t.Errorf("invalid source for table %d yielded schema %+v", id, got)
		}
	}
	if _, err := PrepareWorkspaceIndex(cfg.FileNaming, [][]byte{[]byte("bad overlay")}, nil); err == nil {
		t.Fatal("invalid overlay should fail preparation")
	}
}

func TestSymbolsDirSourcesDuplicatePathOrder(t *testing.T) {
	dir := t.TempDir()
	for name, field := range map[string]string{
		"z\\t50130 - Duplicate.txt": "Later",
		"a\\t50130 - Duplicate.txt": "Earlier",
	} {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, schemaTable(50130, field), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cfg := config.Default()
	idx, err := PrepareWorkspaceIndex(cfg.FileNaming, nil, SymbolsDirSources(dir, cfg.FileNaming))
	if err != nil {
		t.Fatal(err)
	}
	got := idx.LookupTable(50130)
	if got == nil || !got.HasField("Earlier") || got.HasField("Later") {
		t.Fatalf("lexically first symbols path should win: %+v", got)
	}
}
