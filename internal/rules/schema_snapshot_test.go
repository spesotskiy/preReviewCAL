package rules

import (
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/objectfile"
)

func TestProcessDoesNotReplacePreparedSchema(t *testing.T) {
	cfg := config.Default()
	selected := []byte("OBJECT Table 50200 Snapshot\n{\n  FIELDS\n  {\n    { 1 ; ; Selected ; Text20 }\n  }\n}\n")
	workerInput := []byte("OBJECT Table 50200 Snapshot\n{\n  FIELDS\n  {\n    { 1 ; ; WorkerVersion ; Text20 }\n  }\n}\n")
	ws, err := objectfile.PrepareWorkspaceIndex(cfg.FileNaming, [][]byte{selected}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Process(workerInput, cfg, ws); err != nil {
		t.Fatal(err)
	}
	schema := ws.LookupTable(50200)
	if schema == nil || !schema.HasField("Selected") || schema.HasField("WorkerVersion") {
		t.Fatalf("processing changed the frozen schema: %+v", schema)
	}
}
