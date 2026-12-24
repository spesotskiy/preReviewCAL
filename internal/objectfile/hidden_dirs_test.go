package objectfile

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"prereviewcal/internal/config"
)

func hiddenDirTable(id int, name, pkFields string) string {
	return fmt.Sprintf(`OBJECT Table %d %s
{
  FIELDS
  {
    { 1   ;   ;Code                ;Code20         }
    { 2   ;   ;Name                ;Text50         }
  }
  KEYS
  {
    {    ;%s ;Clustered=Yes }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`, id, name, pkFields)
}

func writeHiddenDirTable(t *testing.T, path string, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestSymbolsDirSourcesSkipsHiddenDirectories(t *testing.T) {
	root := t.TempDir()
	writeHiddenDirTable(t, filepath.Join(root, ".cline", "temp", "123", "ref", "NAV", "t50070 - Holding Division.txt"),
		hiddenDirTable(50070, "Holding Division", "Code,Name"))
	writeHiddenDirTable(t, filepath.Join(root, ".git", "objects", "t50070 - Holding Division.txt"),
		hiddenDirTable(50070, "Holding Division", "Code,Name"))
	winner := filepath.Join(root, "NAV", "t50070 - Holding Division.txt")
	writeHiddenDirTable(t, winner, hiddenDirTable(50070, "Holding Division", "Code"))

	naming := config.Default().FileNaming
	sources := SymbolsDirSources(root, naming)
	if len(sources) != 1 || sources[0].Path != winner || sources[0].duplicate {
		t.Fatalf("SymbolsDirSources = %+v, want only %s without duplicate flag", sources, winner)
	}
	idx, err := PrepareWorkspaceIndex(naming, nil, sources)
	if err != nil {
		t.Fatal(err)
	}
	if idx.AmbiguousID("Table", 50070) {
		t.Fatal("Table 50070 must not be ambiguous")
	}
	ts := idx.LookupTable(50070)
	if ts == nil || len(ts.PrimaryKey) != 1 || ts.PrimaryKey[0] != "Code" {
		t.Fatalf("LookupTable(50070).PrimaryKey = %+v, want [Code]", ts)
	}
}

func TestSymbolsDirSourcesHiddenNamedRootAndDottedFolders(t *testing.T) {
	root := filepath.Join(t.TempDir(), ".dot-root")
	winner := filepath.Join(root, "NAV", "t50070 - Holding Division.txt")
	writeHiddenDirTable(t, winner, hiddenDirTable(50070, "Holding Division", "Code"))
	writeHiddenDirTable(t, filepath.Join(root, ".cline", "t50070 - Holding Division.txt"),
		hiddenDirTable(50070, "Holding Division", "Code,Name"))
	dotted := filepath.Join(root, "v1.0", "t50073 - Dotted Version.txt")
	writeHiddenDirTable(t, dotted, hiddenDirTable(50073, "Dotted Version", "Code"))

	sources := SymbolsDirSources(root, config.Default().FileNaming)
	if len(sources) != 2 {
		t.Fatalf("SymbolsDirSources returned %d sources, want 2: %+v", len(sources), sources)
	}
	if sources[0].Path != winner || sources[0].duplicate {
		t.Fatalf("sources[0] = %+v, want %s without duplicate flag", sources[0], winner)
	}
	if sources[1].Path != dotted || sources[1].duplicate {
		t.Fatalf("sources[1] = %+v, want %s without duplicate flag", sources[1], dotted)
	}
}
