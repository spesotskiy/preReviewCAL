package rules

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/objectfile"
)

func analyzeCold(t *testing.T, src string, cfg *config.Config, ws *objectfile.WorkspaceIndex) *Result {
	t.Helper()
	res, err := ProcessWithOptions([]byte(src), cfg, ws, ProcessOptions{Mode: ModeAnalyze})
	if err != nil {
		t.Fatalf("cold ModeAnalyze: %v", err)
	}
	return res
}

func analyzeCached(t *testing.T, src string, cfg *config.Config, ws *objectfile.WorkspaceIndex, cache *AnalyzeCache, schema uint64) *Result {
	t.Helper()
	res, err := ProcessWithOptions([]byte(src), cfg, ws, ProcessOptions{
		Mode: ModeAnalyze, AnalyzeCache: cache, SchemaVersion: schema,
	})
	if err != nil {
		t.Fatalf("cached ModeAnalyze: %v", err)
	}
	if res.Changed || !reflect.DeepEqual(res.Output, []byte(src)) {
		t.Fatalf("cached ModeAnalyze must return immutable input")
	}
	return res
}

func requireAnalyzeParity(t *testing.T, label, src string, cfg *config.Config, ws *objectfile.WorkspaceIndex, cache *AnalyzeCache, schema uint64) *Result {
	t.Helper()
	got := analyzeCached(t, src, cfg, ws, cache, schema)
	want := analyzeCold(t, src, cfg, ws)
	if !reflect.DeepEqual(got.Diagnostics, want.Diagnostics) {
		t.Fatalf("%s: diagnostics parity mismatch (got %d, want %d)\n%s",
			label, len(got.Diagnostics), len(want.Diagnostics), firstDiagDiff(got.Diagnostics, want.Diagnostics))
	}
	for i := range got.Diagnostics {
		if got.Diagnostics[i].Fixed {
			t.Fatalf("%s: diagnostic %d has Fixed=true", label, i)
		}
	}
	return got
}

func firstDiagDiff(a, b []Diagnostic) string {
	n := len(a)
	if len(b) < n {
		n = len(b)
	}
	for i := 0; i < n; i++ {
		if !reflect.DeepEqual(a[i], b[i]) {
			return "first difference at index " + cacheUnitIndex(i) + ":\n got: " + diagString(a[i]) + "\nwant: " + diagString(b[i])
		}
	}
	return "length mismatch: got " + cacheUnitIndex(len(a)) + " want " + cacheUnitIndex(len(b))
}

func diagString(d Diagnostic) string {
	return d.Rule + " sev=" + string(d.Severity) + " line=" + cacheUnitIndex(d.Line) +
		" orig=" + cacheUnitIndex(d.OriginalLine) + " span=" + cacheUnitIndex(d.Start) + ":" + cacheUnitIndex(d.End) +
		" fixed=" + boolString(d.Fixed) + " key=" + d.MessageKey + " msg=" + d.Message +
		" fixes=" + cacheUnitIndex(len(d.Fixes))
}

func boolString(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

// mutateProcBody finds the Nth procedure marker and replaces old with new in
// the text starting at that marker.
func mutateProc(text, procName, old, new string) string {
	idx := strings.Index(text, "procedure "+procName+"@")
	if idx < 0 {
		panic("procedure not found: " + procName)
	}
	rel := strings.Index(text[idx:], old)
	if rel < 0 {
		panic("fragment not found in " + procName + ": " + old)
	}
	start := idx + rel
	return text[:start] + new + text[start+len(old):]
}

func TestAnalyzeCacheSingleProcedureEditParityAndCacheHit(t *testing.T) {
	base := string(generateLargeCodeunit(60))
	cfg := config.Default()
	ws := scaleWorkspace(t)
	cache := NewAnalyzeCache()

	requireAnalyzeParity(t, "cold", base, cfg, ws, cache, 0)
	units := 61 // 60 procedures + OnRun trigger
	st0 := cache.Stats()
	if st0.FullAnalyses != 1 || st0.FastPathHits != 0 || st0.UnitAnalyses != units || st0.UnitsReused != 0 {
		t.Fatalf("cold stats = %+v, want FullAnalyses=1 UnitAnalyses=%d", st0, units)
	}

	edited := mutateProc(base, "Process30", "usedglobal:=1;;", "usedglobal:=7;;")
	requireAnalyzeParity(t, "same-line edit", edited, cfg, ws, cache, 0)
	st1 := cache.Stats()
	if st1.FullAnalyses != 1 || st1.FastPathHits != 1 {
		t.Fatalf("fast-path stats = %+v, want FullAnalyses=1 FastPathHits=1", st1)
	}
	if delta := st1.UnitAnalyses - st0.UnitAnalyses; delta != 1 {
		t.Fatalf("analysis analyzed %d units, want only the 1 changed unit", delta)
	}
	if delta := st1.UnitsReused - st0.UnitsReused; delta != units-1 {
		t.Fatalf("reused %d units, want %d unchanged units", delta, units-1)
	}
	info := cache.LastFastPathInfo()
	if !info.Used || info.ChangedUnits != 1 || !info.SingleChangedProcedure || info.ChangedProcedureRaw == "" {
		t.Fatalf("fast path info = %+v", info)
	}
}

func TestAnalyzeCacheLineAddDeleteShiftsDiagnosticsAndFixes(t *testing.T) {
	base := string(generateLargeCodeunit(40))
	cfg := config.Default()
	ws := scaleWorkspace(t)
	cache := NewAnalyzeCache()
	requireAnalyzeParity(t, "base", base, cfg, ws, cache, 0)

	// Insert several lines inside Process10; every later procedure's lines and
	// byte offsets (and Fixes edits) must shift identically to cold analysis.
	added := mutateProc(base, "Process10", "      usedglobal:=1;;\r\n",
		"      usedglobal:=1;;\r\n      {\r\n        temporary comment\r\n      }\r\n      // moved down\r\n")
	if strings.Count(added, "\n") <= strings.Count(base, "\n") {
		t.Fatal("test setup: expected added lines")
	}
	got := requireAnalyzeParity(t, "add lines", added, cfg, ws, cache, 0)
	if cache.Stats().FastPathHits != 1 {
		t.Fatalf("line-addition edit should use the incremental fast path: %+v", cache.Stats())
	}
	hasFixes := false
	hasDownstream := false
	proc60Idx := strings.Index(added, "procedure Process20@")
	for _, d := range got.Diagnostics {
		if len(d.Fixes) > 0 {
			hasFixes = true
			if d.Start > proc60Idx {
				hasDownstream = true
			}
		}
	}
	if !hasFixes || !hasDownstream {
		t.Fatalf("expected shifted downstream Fixes; hasFixes=%v hasDownstream=%v", hasFixes, hasDownstream)
	}

	// Delete multiple lines from an early procedure in the edited document.
	deleted := mutateProc(added, "Process5", "      usedglobal:=1;;\r\n\r\n\r\n", "")
	if strings.Count(deleted, "\n") >= strings.Count(added, "\n") {
		t.Fatal("test setup: expected deleted lines")
	}
	requireAnalyzeParity(t, "delete lines", deleted, cfg, ws, cache, 0)
	if cache.Stats().FastPathHits != 2 || cache.Stats().FullAnalyses != 1 {
		t.Fatalf("expected second fast path hit: %+v", cache.Stats())
	}
}

func TestAnalyzeCacheGlobalVarInvalidation(t *testing.T) {
	base := string(generateLargeCodeunit(10))
	cfg := config.Default()
	ws := scaleWorkspace(t)
	cache := NewAnalyzeCache()
	requireAnalyzeParity(t, "base", base, cfg, ws, cache, 0)
	st0 := cache.Stats()

	// Add an unused global and use it from one procedure: skeleton changes so
	// the cache must invalidate and recompute CAL002/CAL012/unit diagnostics.
	withGlobal := strings.Replace(base,
		"      UsedGlobal@1001 : Integer;\r\n",
		"      UsedGlobal@1001 : Integer;\r\n      FreshGlobal@1002 : Integer;\r\n", 1)
	withGlobal = mutateProc(withGlobal, "Process3", "usedglobal:=1;;", "freshglobal:=1;usedglobal:=1;;")
	got := requireAnalyzeParity(t, "add global + use", withGlobal, cfg, ws, cache, 0)
	if cache.Stats().FullAnalyses != st0.FullAnalyses+1 {
		t.Fatalf("global VAR change must invalidate to full analysis: %+v", cache.Stats())
	}
	foundFresh := false
	for _, d := range got.Diagnostics {
		if d.Rule == config.RuleUnusedGlobalVar && strings.Contains(d.Message, "FreshGlobal") {
			foundFresh = true
		}
	}
	if foundFresh {
		t.Fatal("FreshGlobal is used in Process3 and must not be reported unused")
	}

	// Remove the use again: FreshGlobal becomes unused (CAL002 diagnostic).
	withoutUse := mutateProc(withGlobal, "Process3", "freshglobal:=1;usedglobal:=1;;", "usedglobal:=1;;")
	got = requireAnalyzeParity(t, "remove global use", withoutUse, cfg, ws, cache, 0)
	foundFresh = false
	for _, d := range got.Diagnostics {
		if d.Rule == config.RuleUnusedGlobalVar && strings.Contains(d.Message, "FreshGlobal") {
			foundFresh = true
		}
	}
	if !foundFresh {
		t.Fatal("FreshGlobal should be reported unused after removing its only use")
	}

	// Rename global UsedGlobal -> RenamedGlobal: all body references become
	// unresolved but parity must remain exact.
	renamed := strings.Replace(withoutUse, "UsedGlobal@1001", "RenamedGlobal@1001", 1)
	requireAnalyzeParity(t, "rename global", renamed, cfg, ws, cache, 0)
}

func TestAnalyzeCacheAddRemoveProcedureInvalidation(t *testing.T) {
	base := string(generateLargeCodeunit(8))
	cfg := config.Default()
	ws := scaleWorkspace(t)
	cache := NewAnalyzeCache()
	requireAnalyzeParity(t, "base", base, cfg, ws, cache, 0)
	st0 := cache.Stats()

	extra := `    procedure AddedProc@999(ExtraP@1000 : Integer) Result : Decimal;
    var
      ExtraLocal@1001 : Integer;
    begin
      extras := 'used text value';
      exit(extraLocal);
    end;

`
	added := strings.Replace(base, "    procedure Process1@", extra+"    procedure Process1@", 1)
	requireAnalyzeParity(t, "add procedure", added, cfg, ws, cache, 0)
	if cache.Stats().FullAnalyses != st0.FullAnalyses+1 {
		t.Fatalf("adding a procedure must invalidate the cache: %+v", cache.Stats())
	}
	st1 := cache.Stats()

	// Remove the last procedure block (Process8).
	start := strings.Index(added, "    procedure Process8@")
	end := strings.Index(added[start:], "    BEGIN\r\n")
	if start < 0 || end < 0 {
		t.Fatal("Process8 block not found")
	}
	// Find the end of the procedure's final `    end;\r\n\r\n`.
	tail := added[start:]
	endMarker := strings.Index(tail, "    end;\r\n\r\n")
	if endMarker < 0 {
		t.Fatal("Process8 end not found")
	}
	endAbs := start + endMarker + len("    end;\r\n\r\n")
	without := added[:start] + added[endAbs:]
	requireAnalyzeParity(t, "remove procedure", without, cfg, ws, cache, 0)
	if cache.Stats().FullAnalyses != st1.FullAnalyses+1 {
		t.Fatalf("removing a procedure must invalidate the cache: %+v", cache.Stats())
	}
}

func TestAnalyzeCacheEmbeddedTriggerEdits(t *testing.T) {
	// Codeunit PROPERTIES OnRun trigger.
	base := string(generateLargeCodeunit(8))
	cfg := config.Default()
	ws := scaleWorkspace(t)
	cache := NewAnalyzeCache()
	requireAnalyzeParity(t, "codeunit trigger base", base, cfg, ws, cache, 0)

	edited := strings.Replace(base,
		"            rundate:=today;\r\n",
		"            rundate:=today;\r\n            unusedrunvar:=0;\r\n            // extra line\r\n", 1)
	requireAnalyzeParity(t, "codeunit OnRun edit", edited, cfg, ws, cache, 0)
	if cache.Stats().FastPathHits != 1 {
		t.Fatalf("trigger body edit should hit fast path: %+v", cache.Stats())
	}

	// Table field OnValidate trigger.
	tbl := string(generateLargeTable(6))
	cache2 := NewAnalyzeCache()
	requireAnalyzeParity(t, "table base", tbl, cfg, ws, cache2, 0)
	tblEdited := strings.Replace(tbl,
		"trigdate2:=today;;\r\n",
		"trigdate2:=today;\r\n                                                                 trigtotal2:=trigtotal2+2;\r\n", 1)
	if tblEdited == tbl {
		t.Fatal("test setup: trigger fragment not found")
	}
	requireAnalyzeParity(t, "table OnValidate edit", tblEdited, cfg, ws, cache2, 0)
	if cache2.Stats().FastPathHits != 1 {
		t.Fatalf("table trigger edit should hit fast path: %+v", cache2.Stats())
	}
}

func TestAnalyzeCacheConfigAndSchemaInvalidation(t *testing.T) {
	base := string(generateLargeCodeunit(10))
	ws := scaleWorkspace(t)
	cache := NewAnalyzeCache()
	cfg1 := config.Default()
	requireAnalyzeParity(t, "base", base, cfg1, ws, cache, 0)
	st0 := cache.Stats()

	cfg2 := config.Default()
	cfg2.SetRuleEnabled(config.RuleUnusedLocalVar, false)
	requireAnalyzeParity(t, "disable CAL001", base, cfg2, ws, cache, 0)
	if cache.Stats().FullAnalyses != st0.FullAnalyses+1 {
		t.Fatalf("config change must invalidate cache: %+v", cache.Stats())
	}

	cfg3 := config.Default()
	on := true
	rc := cfg3.Rules[config.RuleLocalVarOrder]
	rc.AutoFix = &on
	cfg3.Rules[config.RuleLocalVarOrder] = rc
	requireAnalyzeParity(t, "enable CAL015 autoFix", base, cfg3, ws, cache, 0)
	if cache.Stats().FullAnalyses != st0.FullAnalyses+2 {
		t.Fatalf("autoFix change must invalidate cache: %+v", cache.Stats())
	}

	// Schema version bump with the same body edit must force full analysis.
	cfg := config.Default()
	cache2 := NewAnalyzeCache()
	requireAnalyzeParity(t, "schema base", base, cfg, ws, cache2, 1)
	edited := mutateProc(base, "Process5", "usedglobal:=1;;", "usedglobal:=2;;")
	requireAnalyzeParity(t, "same schema fast", edited, cfg, ws, cache2, 1)
	if cache2.Stats().FastPathHits != 1 {
		t.Fatalf("expected fast path before schema bump: %+v", cache2.Stats())
	}
	requireAnalyzeParity(t, "schema bump", edited, cfg, ws, cache2, 2)
	if cache2.Stats().FullAnalyses != 2 || cache2.Stats().FastPathHits != 1 {
		t.Fatalf("schema bump must invalidate to full analysis: %+v", cache2.Stats())
	}
}

func TestAnalyzeCacheBOMCRLFAndLFParity(t *testing.T) {
	crlf := string(generateLargeCodeunit(12))
	lf := strings.ReplaceAll(crlf, "\r\n", "\n")
	cfg := config.Default()
	ws := scaleWorkspace(t)

	cases := []struct {
		name string
		src  string
		old  string
		new  string
	}{
		{"crlf", crlf, "usedglobal:=1;;", "usedglobal:=4;;\r\n      // note"},
		{"bom+crlf", "\xef\xbb\xbf" + crlf, "usedglobal:=1;;", "usedglobal:=4;;\r\n      // note"},
		{"lf", lf, "usedglobal:=1;;", "usedglobal:=4;;\n      // note"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cache := NewAnalyzeCache()
			got := requireAnalyzeParity(t, tc.name+" base", tc.src, cfg, ws, cache, 0)
			if len(got.Diagnostics) == 0 {
				t.Fatal("expected diagnostics")
			}
			edited := mutateProc(tc.src, "Process6", tc.old, tc.new)
			requireAnalyzeParity(t, tc.name+" edit", edited, cfg, ws, cache, 0)
			if cache.Stats().FastPathHits != 1 {
				t.Fatalf("%s edit did not hit fast path: %+v", tc.name, cache.Stats())
			}
		})
	}
}

func TestAnalyzeCacheMultiUnitEditParity(t *testing.T) {
	base := string(generateLargeCodeunit(20))
	cfg := config.Default()
	ws := scaleWorkspace(t)
	cache := NewAnalyzeCache()
	requireAnalyzeParity(t, "base", base, cfg, ws, cache, 0)

	edited := mutateProc(base, "Process4", "usedglobal:=1;;\r\n", "usedglobal:=1;;\r\n      // one\r\n      // two\r\n")
	edited = mutateProc(edited, "Process12", "usedglobal:=1;;", "usedglobal:=9;;")
	requireAnalyzeParity(t, "multi-unit edit", edited, cfg, ws, cache, 0)
	st := cache.Stats()
	if st.FastPathHits != 1 {
		t.Fatalf("expected multi-unit edit fast path: %+v", st)
	}
	if delta := st.UnitAnalyses - 21; delta != 2 {
		t.Fatalf("multi-unit fast path analyzed %d units, want 2 (stats %+v)", delta, st)
	}
}

func TestAnalyzeCacheUnparseableAndNilCacheFallback(t *testing.T) {
	base := string(generateLargeCodeunit(5))
	cfg := config.Default()
	ws := scaleWorkspace(t)
	cache := NewAnalyzeCache()
	requireAnalyzeParity(t, "base", base, cfg, ws, cache, 0)

	broken := "not a NAV object at all"
	if _, err := ProcessWithOptions([]byte(broken), cfg, ws, ProcessOptions{Mode: ModeAnalyze, AnalyzeCache: cache}); err == nil {
		t.Fatal("expected error for unparseable document")
	}
	// Cache must not be poisoned by the failed parse.
	requireAnalyzeParity(t, "recovered base", base, cfg, ws, cache, 0)
	if cache.Stats().FullAnalyses != 3 {
		t.Fatalf("expected full recompute after unparseable buffer: %+v", cache.Stats())
	}

	// Nil AnalyzeCache must behave exactly like cold ModeAnalyze.
	got, err := ProcessWithOptions([]byte(base), cfg, ws, ProcessOptions{Mode: ModeAnalyze})
	if err != nil {
		t.Fatal(err)
	}
	want := analyzeCold(t, base, cfg, ws)
	if !reflect.DeepEqual(got.Diagnostics, want.Diagnostics) || !reflect.DeepEqual(got.Output, want.Output) || got.Changed != want.Changed {
		t.Fatalf("nil-cache ModeAnalyze differs from cold: %s", firstDiagDiff(got.Diagnostics, want.Diagnostics))
	}
}

func TestAnalyzeCacheBodyStringLiteralFallbackParity(t *testing.T) {
	base := string(generateLargeCodeunit(8))
	cfg := config.Default()
	ws := scaleWorkspace(t)
	cache := NewAnalyzeCache()
	requireAnalyzeParity(t, "base", base, cfg, ws, cache, 0)

	// Introduce a liftable hardcoded string: CAL006 is object-scoped, so the
	// cache must fall back to a full recompute and still match cold exactly.
	edited := mutateProc(base, "Process4", "usedglobal:=1;;",
		"usedglobal:=1;; message('Hello world from body');")
	got := requireAnalyzeParity(t, "CAL006 string edit", edited, cfg, ws, cache, 0)
	foundCAL006 := false
	for _, d := range got.Diagnostics {
		if d.Rule == config.RuleHardcodedTextConst {
			foundCAL006 = true
		}
	}
	if !foundCAL006 {
		t.Fatal("expected CAL006 diagnostic after adding a hardcoded message")
	}
}

func TestAnalyzeCacheLocalProcedureFastPathParity(t *testing.T) {
	src := `OBJECT Codeunit 50121 Local Proc Cache
{
  CODE
  {
    VAR
      UsedGlobal@1000 : Integer;

    LOCAL PROCEDURE Helper@1();
    BEGIN
      UsedGlobal := 1;
    END;

    PROCEDURE Caller@2();
    BEGIN
      Helper();
    END;
  }
}
`
	cfg := config.Default()
	ws := scaleWorkspace(t)
	cache := NewAnalyzeCache()
	requireAnalyzeParity(t, "base", src, cfg, ws, cache, 0)
	st0 := cache.Stats()

	edited := strings.Replace(src, "UsedGlobal := 1;", "UsedGlobal := 2; // edit", 1)
	requireAnalyzeParity(t, "edit called local proc", edited, cfg, ws, cache, 0)
	st1 := cache.Stats()
	if st1.FastPathHits != 1 || st1.FullAnalyses != 1 {
		t.Fatalf("expected local procedure body edit to use fast path: %+v", st1)
	}
	if st1.UnitAnalyses-st0.UnitAnalyses != 1 {
		t.Fatalf("expected one unit analyzed, got %d", st1.UnitAnalyses-st0.UnitAnalyses)
	}

	// Removing the call to Helper changes CAL057 (unused local proc) on the
	// declaration in another unit; the cached reference sets must catch it.
	removedCall := strings.Replace(edited, "      Helper();", "      // no call", 1)
	got := requireAnalyzeParity(t, "remove local call", removedCall, cfg, ws, cache, 0)
	if !hasRuleDiag(got.Diagnostics, config.RuleUnusedLocalProc) {
		t.Fatal("expected CAL057 after removing the only call to LOCAL Helper")
	}
}

func hasRuleDiag(diags []Diagnostic, rule string) bool {
	for _, d := range diags {
		if d.Rule == rule {
			return true
		}
	}
	return false
}

func TestAnalyzeCacheFixtureParity(t *testing.T) {
	cfg := config.Default()
	ws := scaleWorkspace(t)
	cases := []struct {
		name string
		path string
		old  string
		new  string
	}{
		{
			name: "codeunit procedure body",
			path: filepath.Join("..", "..", "testdata", "cases", "all_rules_codeunit", "input", "c50100 - All Rules Combined.txt"),
			old:  "usedglobal:=1;;",
			new:  "usedglobal:=2;;\r\n      // shifted line",
		},
		{
			name: "table field trigger",
			path: filepath.Join("..", "..", "testdata", "cases", "all_rules_table", "input", "t50101 - Custom Entry.txt"),
			old:  `setrange("Item No.",Rec."Item No.");`,
			new:  `setrange("Item No.",Rec."Item No.");\r\n                                                                 Rec.Quantity:=0;`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data, err := os.ReadFile(tc.path)
			if err != nil {
				t.Fatal(err)
			}
			base := string(data)
			cache := NewAnalyzeCache()
			requireAnalyzeParity(t, tc.name+" base", base, cfg, ws, cache, 0)
			edited := strings.Replace(base, tc.old, tc.new, 1)
			if edited == base {
				t.Fatal("fixture fragment not found")
			}
			requireAnalyzeParity(t, tc.name+" edit", edited, cfg, ws, cache, 0)
		})
	}
}

func TestAnalyzeCacheGlobalTextConstFallbackParity(t *testing.T) {
	src := `OBJECT Codeunit 50120 TextConst Cache
{
  CODE
  {
    VAR
      Text001@1000 : TextConst 'ENU=Hello;RUS=Привет';

    PROCEDURE Use@1();
    BEGIN
      ERROR(Text001);
    END;
  }
}
`
	cfg := config.Default()
	ws := scaleWorkspace(t)
	cache := NewAnalyzeCache()
	requireAnalyzeParity(t, "base", src, cfg, ws, cache, 0)
	edited := strings.Replace(src, "ERROR(Text001);", "MESSAGE(Text001);", 1)
	requireAnalyzeParity(t, "role edit", edited, cfg, ws, cache, 0)
}
