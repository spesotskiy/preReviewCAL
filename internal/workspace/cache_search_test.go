package workspace

import (
	"encoding/gob"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"prereviewcal/internal/config"
)

func salesPostSource(extraProc string) string {
	var b strings.Builder
	b.WriteString("OBJECT Codeunit 80 Sales-Post\n{\n  CODE\n  {\n")
	b.WriteString("    PROCEDURE RunWithCheck@1();\n    BEGIN\n    END;\n\n")
	b.WriteString("    PROCEDURE CalcAmount@2();\n    VAR\n      X@1000 : Integer;\n    BEGIN\n    END;\n\n")
	b.WriteString("    PROCEDURE Post@3();\n    BEGIN\n    END;\n\n")
	if extraProc != "" {
		b.WriteString(extraProc)
		b.WriteString("\n")
	}
	b.WriteString("    BEGIN\n    END.\n  }\n}\n")
	return b.String()
}

func minimalObjectSource(objectType string, id int, name string) string {
	return fmt.Sprintf("OBJECT %s %d %s\n{\n  CODE\n  {\n    BEGIN\n    END.\n  }\n}\n", objectType, id, name)
}

// writeSearchFixture writes the search fixture objects into dir and returns a
// loaded store/snapshot.
func writeSearchFixture(t *testing.T, dir string) (*Store, *Snapshot) {
	t.Helper()
	writeFile(t, filepath.Join(dir, "t36 - Sales Header.txt"), tableSource(36, "Sales Header", "No", 20))
	writeFile(t, filepath.Join(dir, "t37 - Sales Line.txt"), tableSource(37, "Sales Line", "No", 20))
	writeFile(t, filepath.Join(dir, "t39 - Sales Header Archive.txt"), tableSource(39, "Sales Header Archive", "No", 20))
	writeFile(t, filepath.Join(dir, "c80 - Sales-Post.txt"), salesPostSource(""))
	writeFile(t, filepath.Join(dir, "p42 - Sales List.txt"), minimalObjectSource("Page", 42, "Sales List"))
	writeFile(t, filepath.Join(dir, "r206 - Sales Report.txt"), minimalObjectSource("Report", 206, "Sales Report"))
	writeFile(t, filepath.Join(dir, "x50000 - Sales Export.txt"), minimalObjectSource("XMLport", 50000, "Sales Export"))
	writeFile(t, filepath.Join(dir, "q100 - Sales Query.txt"), minimalObjectSource("Query", 100, "Sales Query"))
	writeFile(t, filepath.Join(dir, "f1 - Sales Form.txt"), minimalObjectSource("Form", 1, "Sales Form"))
	writeFile(t, filepath.Join(dir, "d1 - Sales Dataport.txt"), minimalObjectSource("Dataport", 1, "Sales Dataport"))
	writeFile(t, filepath.Join(dir, "m10 - Sales Menu.txt"), minimalObjectSource("MenuSuite", 10, "Sales Menu"))

	st := NewStore(config.Default().FileNaming)
	snap, err := st.LoadDirs(dir)
	if err != nil {
		t.Fatalf("LoadDirs: %v", err)
	}
	if len(snap.Entries()) != 11 {
		t.Fatalf("fixture entries = %d, want 11", len(snap.Entries()))
	}
	return st, snap
}

func firstMatch(t *testing.T, snap *Snapshot, query string) SymbolMatch {
	t.Helper()
	matches := snap.SearchSymbols(query, 0)
	if len(matches) == 0 {
		t.Fatalf("SearchSymbols(%q) returned no matches", query)
	}
	return matches[0]
}

func TestSearchSymbolsShorthands(t *testing.T) {
	_, snap := writeSearchFixture(t, t.TempDir())

	cases := []struct {
		query string
		typ   string
		id    int
		name  string
	}{
		{"t36", "Table", 36, "Table 36 Sales Header"},
		{"T36", "Table", 36, "Table 36 Sales Header"},
		{"cu80", "Codeunit", 80, "Codeunit 80 Sales-Post"},
		{"c80", "Codeunit", 80, "Codeunit 80 Sales-Post"},
		{"p42", "Page", 42, "Page 42 Sales List"},
		{"r206", "Report", 206, "Report 206 Sales Report"},
		{"x50000", "XMLport", 50000, "XMLport 50000 Sales Export"},
		{"q100", "Query", 100, "Query 100 Sales Query"},
		{"f1", "Form", 1, "Form 1 Sales Form"},
		{"d1", "Dataport", 1, "Dataport 1 Sales Dataport"},
		{"m10", "MenuSuite", 10, "MenuSuite 10 Sales Menu"},
		{"table 36", "Table", 36, "Table 36 Sales Header"},
		{"codeunit80", "Codeunit", 80, "Codeunit 80 Sales-Post"},
		{"36", "Table", 36, "Table 36 Sales Header"},
		{"Sales Header", "Table", 36, "Table 36 Sales Header"},
	}
	for _, tc := range cases {
		m := firstMatch(t, snap, tc.query)
		if m.ObjectType != tc.typ || m.ObjectID != tc.id || m.Name != tc.name || m.Kind != "object" {
			t.Errorf("query %q: got %+v, want %s %d %q", tc.query, m, tc.typ, tc.id, tc.name)
		}
		if m.Score < symbolScoreExactName {
			t.Errorf("query %q: score = %d, want >= %d", tc.query, m.Score, symbolScoreExactName)
		}
		if m.Line != 1 || m.Start != 0 || m.End <= m.Start {
			t.Errorf("query %q: header range line=%d start=%d end=%d, want line 1 header span", tc.query, m.Line, m.Start, m.End)
		}
		if m.Path == "" {
			t.Errorf("query %q: empty Path", tc.query)
		}
	}
}

func TestSearchSymbolsCustomNamingPrefix(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "t36 - Sales Header.txt"), tableSource(36, "Sales Header", "No", 20))

	naming := config.FileNamingConfig{
		Template: "{prefix}{id} - {name}.txt",
		TypePrefixes: map[string]string{
			"Table": "tab", "Page": "p", "Report": "r", "Codeunit": "cu",
			"XMLport": "x", "Query": "q", "MenuSuite": "m", "Form": "f", "Dataport": "d",
		},
	}
	st := NewStore(naming)
	snap, err := st.LoadDirs(dir)
	if err != nil {
		t.Fatal(err)
	}
	m := firstMatch(t, snap, "tab36")
	if m.ObjectType != "Table" || m.ObjectID != 36 {
		t.Fatalf("custom prefix tab36: got %+v, want Table 36", m)
	}
}

func TestSearchSymbolsRankingAndProcedures(t *testing.T) {
	_, snap := writeSearchFixture(t, t.TempDir())

	// Exact name outranks prefix ("Sales Header Archive" starts with query).
	exact := snap.SearchSymbols("Sales Header", 0)
	if len(exact) < 2 || exact[0].ObjectID != 36 || exact[1].ObjectID != 39 {
		t.Fatalf("Sales Header ranking = %+v, want Table 36 (exact) before Table 39 (prefix)", exact)
	}
	if !(exact[0].Score > exact[1].Score) {
		t.Fatalf("exact score %d should exceed prefix score %d", exact[0].Score, exact[1].Score)
	}

	// Prefix outranks substring: "Sales" is a prefix of several names.
	prefix := snap.SearchSymbols("sales", 0)
	if len(prefix) == 0 || prefix[0].Score < symbolScorePrefix {
		t.Fatalf("sales prefix ranking = %+v, want top score >= %d", prefix, symbolScorePrefix)
	}

	// Public procedure by exact name.
	proc := firstMatch(t, snap, "RunWithCheck")
	if proc.Kind != "procedure" || proc.ObjectType != "Codeunit" || proc.ObjectID != 80 {
		t.Fatalf("RunWithCheck: got %+v, want procedure in Codeunit 80", proc)
	}
	if proc.ContainerName != "Codeunit 80 Sales-Post" {
		t.Fatalf("RunWithCheck container = %q, want %q", proc.ContainerName, "Codeunit 80 Sales-Post")
	}
	if !strings.HasSuffix(proc.Name, ".RunWithCheck") && proc.Name != "RunWithCheck" {
		t.Fatalf("RunWithCheck name = %q, want dotted or bare proc name", proc.Name)
	}
	if proc.Line <= 1 || proc.Start >= proc.End {
		t.Fatalf("RunWithCheck range line=%d [%d,%d), want line > 1 with span", proc.Line, proc.Start, proc.End)
	}

	// Dotted ObjectName.ProcName query.
	dotted := firstMatch(t, snap, "Sales-Post.RunWithCheck")
	if dotted.Kind != "procedure" || !strings.HasSuffix(dotted.Name, "RunWithCheck") {
		t.Fatalf("dotted query: got %+v, want RunWithCheck procedure", dotted)
	}

	// Exact public procedure "Post" outranks the Codeunit 80 object whose name
	// merely contains "Post".
	post := firstMatch(t, snap, "Post")
	if post.Kind != "procedure" || !strings.HasSuffix(post.Name, ".Post") {
		t.Fatalf("Post: got %+v, want exact Post procedure first", post)
	}

	// Substring procedure query.
	if m := firstMatch(t, snap, "CalcAmount"); m.Kind != "procedure" {
		t.Fatalf("CalcAmount: got %+v, want procedure", m)
	}
	if m := firstMatch(t, snap, "alcAmou"); m.Kind != "procedure" || !strings.Contains(strings.ToLower(m.Name), "calcamount") {
		t.Fatalf("substring alcAmou: got %+v, want CalcAmount procedure", m)
	}

	// Deterministic: repeated searches return identical order.
	a := snap.SearchSymbols("sales", 0)
	b := snap.SearchSymbols("sales", 0)
	if len(a) != len(b) {
		t.Fatalf("nondeterministic result lengths %d vs %d", len(a), len(b))
	}
	for i := range a {
		if a[i] != b[i] {
			t.Fatalf("nondeterministic result at %d: %+v vs %+v", i, a[i], b[i])
		}
	}

	// No matches.
	if got := snap.SearchSymbols("zzzz-no-such-symbol", 0); len(got) != 0 {
		t.Fatalf("no-match query returned %+v, want empty", got)
	}
}

func TestSearchSymbolsEmptyQueryAndLimit(t *testing.T) {
	_, snap := writeSearchFixture(t, t.TempDir())

	all := snap.SearchSymbols("", 0)
	if len(all) != 11 {
		t.Fatalf("empty query len = %d, want 11 objects", len(all))
	}
	for _, m := range all {
		if m.Kind != "object" {
			t.Fatalf("empty query returned non-object %+v", m)
		}
	}
	// Deterministic (type, ID) order: Codeunit 80 first alphabetically.
	if all[0].ObjectType != "Codeunit" || all[0].ObjectID != 80 {
		t.Fatalf("empty query first = %+v, want Codeunit 80 (deterministic order)", all[0])
	}

	limited := snap.SearchSymbols("", 3)
	if len(limited) != 3 {
		t.Fatalf("empty query limit 3 len = %d", len(limited))
	}
	limitedQ := snap.SearchSymbols("sales", 2)
	if len(limitedQ) != 2 {
		t.Fatalf("sales limit 2 len = %d", len(limitedQ))
	}
}

func TestSearchSymbolsReflectsOverlay(t *testing.T) {
	dir := t.TempDir()
	st, snap := writeSearchFixture(t, dir)
	cuPath := filepath.Join(dir, "c80 - Sales-Post.txt")

	if got := snap.SearchSymbols("NewUnsavedProc", 0); len(got) != 0 {
		t.Fatalf("before overlay: got %+v, want no NewUnsavedProc", got)
	}

	extra := "    PROCEDURE NewUnsavedProc@9();\n    BEGIN\n    END;\n"
	overlaySnap, _ := st.SetOverlay("file:///overlay/c80.txt", cuPath, salesPostSource(extra))
	m := firstMatch(t, overlaySnap, "NewUnsavedProc")
	if m.Kind != "procedure" || m.ObjectType != "Codeunit" || m.ObjectID != 80 {
		t.Fatalf("overlay proc: got %+v, want Codeunit 80 procedure", m)
	}
	if m.URI != "file:///overlay/c80.txt" {
		t.Fatalf("overlay proc URI = %q, want overlay URI", m.URI)
	}
	// Old snapshot must not see the unsaved procedure.
	if got := snap.SearchSymbols("NewUnsavedProc", 0); len(got) != 0 {
		t.Fatalf("old snapshot saw overlay proc: %+v", got)
	}
}

func writeCacheFixture(t *testing.T, dir string) (tablePath, cuPath string) {
	t.Helper()
	tablePath = filepath.Join(dir, "t36 - Sales Header.txt")
	cuPath = filepath.Join(dir, "c80 - Sales-Post.txt")
	writeFile(t, tablePath, tableSource(36, "Sales Header", "No", 20))
	writeFile(t, filepath.Join(dir, "t37 - Sales Line.txt"), tableSource(37, "Sales Line", "No", 20))
	writeFile(t, cuPath, salesPostSource(""))
	return tablePath, cuPath
}

func loadCached(t *testing.T, cacheDir, dir string) *Snapshot {
	t.Helper()
	st := NewStore(config.Default().FileNaming)
	snap, err := st.LoadDirsCached(cacheDir, dir)
	if err != nil {
		t.Fatalf("LoadDirsCached: %v", err)
	}
	if snap == nil {
		t.Fatal("LoadDirsCached returned nil snapshot")
	}
	return snap
}

func TestLoadDirsCachedColdWarmAndWorkspaceIndex(t *testing.T) {
	dir := t.TempDir()
	writeCacheFixture(t, dir)
	cacheDir := filepath.Join(t.TempDir(), "cache")

	cachedLoadParseCount.Store(0)
	cold := loadCached(t, cacheDir, dir)
	if got := cachedLoadParseCount.Load(); got != 3 {
		t.Fatalf("cold parse count = %d, want 3", got)
	}
	if _, err := os.Stat(filepath.Join(cacheDir, indexCacheFileName)); err != nil {
		t.Fatalf("cache file not created: %v", err)
	}
	if ts := cold.TableSchema(36); ts == nil || ts.Field("No") == nil || ts.Field("No").Length != 20 {
		t.Fatalf("cold TableSchema(36) = %+v, want No Code[20]", ts)
	}
	if cold.Symbols("Codeunit", 80) == nil || len(cold.Symbols("Codeunit", 80).PublicProcs) != 3 {
		t.Fatalf("cold CU80 symbols = %+v, want 3 public procs", cold.Symbols("Codeunit", 80))
	}

	// Warm: no re-parsing, WorkspaceIndex still resolves via retained Raw.
	cachedLoadParseCount.Store(0)
	warm := loadCached(t, cacheDir, dir)
	if got := cachedLoadParseCount.Load(); got != 0 {
		t.Fatalf("warm parse count = %d, want 0 (cache hit)", got)
	}
	idx := warm.WorkspaceIndex()
	if idx == nil {
		t.Fatal("warm WorkspaceIndex = nil")
	}
	if ts := idx.LookupTable(36); ts == nil || ts.Field("No") == nil || ts.Field("No").Length != 20 {
		t.Fatalf("warm WorkspaceIndex Table 36 = %+v, want No Code[20]", ts)
	}
	if ts := idx.LookupObject("Codeunit", 80); ts == nil || !ts.HasProc("RunWithCheck") {
		t.Fatalf("warm WorkspaceIndex CU80 = %+v, want HasProc(RunWithCheck)", ts)
	}
	// Search works on the warm snapshot too.
	if m := firstMatch(t, warm, "cu80"); m.ObjectID != 80 {
		t.Fatalf("warm search cu80 = %+v", m)
	}
}

func TestLoadDirsCachedMtimeOnlyHashReuse(t *testing.T) {
	dir := t.TempDir()
	tablePath, _ := writeCacheFixture(t, dir)
	cacheDir := filepath.Join(t.TempDir(), "cache")
	loadCached(t, cacheDir, dir)

	// Touch mtime only: hash matches, so no re-parse.
	bump := time.Now().Add(5 * time.Second)
	if err := os.Chtimes(tablePath, bump, bump); err != nil {
		t.Fatal(err)
	}
	cachedLoadParseCount.Store(0)
	snap := loadCached(t, cacheDir, dir)
	if got := cachedLoadParseCount.Load(); got != 0 {
		t.Fatalf("mtime-only parse count = %d, want 0 (hash reuse)", got)
	}
	if ts := snap.TableSchema(36); ts == nil || ts.Field("No").Length != 20 {
		t.Fatalf("mtime-only schema = %+v", ts)
	}
}

func TestLoadDirsCachedModifiedFileInvalidatesOnlyThatFile(t *testing.T) {
	dir := t.TempDir()
	tablePath, _ := writeCacheFixture(t, dir)
	cacheDir := filepath.Join(t.TempDir(), "cache")
	loadCached(t, cacheDir, dir)

	// Same-size content change Code[20] -> Code[99], with bumped mtime.
	writeFile(t, tablePath, tableSource(36, "Sales Header", "No", 99))
	bump := time.Now().Add(5 * time.Second)
	if err := os.Chtimes(tablePath, bump, bump); err != nil {
		t.Fatal(err)
	}

	cachedLoadParseCount.Store(0)
	snap := loadCached(t, cacheDir, dir)
	if got := cachedLoadParseCount.Load(); got != 1 {
		t.Fatalf("modified parse count = %d, want 1 (only changed file)", got)
	}
	if ts := snap.TableSchema(36); ts == nil || ts.Field("No") == nil || ts.Field("No").Length != 99 {
		t.Fatalf("modified schema = %+v, want No Code[99]", ts)
	}
	if ts := snap.WorkspaceIndex().LookupTable(36); ts == nil || ts.Field("No").Length != 99 {
		t.Fatalf("modified WorkspaceIndex schema = %+v, want Code[99]", ts)
	}
}

func TestLoadDirsCachedDeletedFileRemoved(t *testing.T) {
	dir := t.TempDir()
	writeCacheFixture(t, dir)
	cacheDir := filepath.Join(t.TempDir(), "cache")
	loadCached(t, cacheDir, dir)

	if err := os.Remove(filepath.Join(dir, "t37 - Sales Line.txt")); err != nil {
		t.Fatal(err)
	}
	cachedLoadParseCount.Store(0)
	snap := loadCached(t, cacheDir, dir)
	if got := cachedLoadParseCount.Load(); got != 0 {
		t.Fatalf("deleted-file parse count = %d, want 0", got)
	}
	if snap.Symbols("Table", 37) != nil {
		t.Fatal("deleted Table 37 should be absent after warm load")
	}
	if snap.Symbols("Table", 36) == nil {
		t.Fatal("Table 36 should remain after warm load")
	}
}

func TestLoadDirsCachedCorruptAndWrongVersionCacheRebuild(t *testing.T) {
	dir := t.TempDir()
	writeCacheFixture(t, dir)
	cacheDir := filepath.Join(t.TempDir(), "cache")
	loadCached(t, cacheDir, dir)
	cacheFile := filepath.Join(cacheDir, indexCacheFileName)

	// Corrupt cache: silently rebuild, never fail.
	if err := os.WriteFile(cacheFile, []byte("not a gob stream at all"), 0o644); err != nil {
		t.Fatal(err)
	}
	cachedLoadParseCount.Store(0)
	snap := loadCached(t, cacheDir, dir)
	if got := cachedLoadParseCount.Load(); got != 3 {
		t.Fatalf("corrupt-cache parse count = %d, want 3 (cold rebuild)", got)
	}
	if snap.Symbols("Table", 36) == nil {
		t.Fatal("corrupt rebuild lost Table 36")
	}

	// Wrong-version cache: also rebuild cleanly.
	f, err := os.Create(cacheFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := gob.NewEncoder(f).Encode(&indexCacheFile{Version: 999}); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	cachedLoadParseCount.Store(0)
	snap = loadCached(t, cacheDir, dir)
	if got := cachedLoadParseCount.Load(); got != 3 {
		t.Fatalf("wrong-version parse count = %d, want 3 (cold rebuild)", got)
	}
	if snap.Symbols("Table", 36) == nil {
		t.Fatal("wrong-version rebuild lost Table 36")
	}

	// After the rebuilds the cache is valid again: next load is a warm hit.
	cachedLoadParseCount.Store(0)
	loadCached(t, cacheDir, dir)
	if got := cachedLoadParseCount.Load(); got != 0 {
		t.Fatalf("post-rebuild warm parse count = %d, want 0", got)
	}
}

func generateBenchObjects(dir string, n int) error {
	for i := 0; i < n; i++ {
		id := 50000 + i
		var content string
		if i%5 == 0 {
			content = minimalObjectSource("Codeunit", id, fmt.Sprintf("Bench CU %d", i))
		} else {
			content = tableSource(id, fmt.Sprintf("Bench Table %d", i), "No", 20)
		}
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("obj%05d.txt", i)), []byte(content), 0o644); err != nil {
			return err
		}
	}
	return nil
}

func BenchmarkWorkspaceColdStart5000(b *testing.B) {
	dir := b.TempDir()
	if err := generateBenchObjects(dir, 5000); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for n := 0; n < b.N; n++ {
		cacheDir := filepath.Join(b.TempDir(), "cache")
		st := NewStore(config.Default().FileNaming)
		snap, err := st.LoadDirsCached(cacheDir, dir)
		if err != nil {
			b.Fatal(err)
		}
		if len(snap.Entries()) != 5000 {
			b.Fatalf("cold entries = %d, want 5000", len(snap.Entries()))
		}
	}
}

func BenchmarkWorkspaceWarmStart5000(b *testing.B) {
	dir := b.TempDir()
	if err := generateBenchObjects(dir, 5000); err != nil {
		b.Fatal(err)
	}
	cacheDir := filepath.Join(b.TempDir(), "cache")
	seed := NewStore(config.Default().FileNaming)
	if _, err := seed.LoadDirsCached(cacheDir, dir); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for n := 0; n < b.N; n++ {
		st := NewStore(config.Default().FileNaming)
		snap, err := st.LoadDirsCached(cacheDir, dir)
		if err != nil {
			b.Fatal(err)
		}
		if len(snap.Entries()) != 5000 {
			b.Fatalf("warm entries = %d, want 5000", len(snap.Entries()))
		}
	}
}
