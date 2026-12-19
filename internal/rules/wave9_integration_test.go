package rules

import (
	"strings"
	"testing"

	"prereviewcal/internal/config"
)

// Exercise declaration lookup across consecutive edits and on the immutable
// analysis snapshot. The parameter shadows a global of a different type.
func TestWave9ScopedRecordAcrossPasses(t *testing.T) {
	src := cal052CodeunitSrc(`    VAR
      Row@1000 : Integer;
      Keep@1001 : Integer;
      Orphan@1002 : Integer;

    PROCEDURE CountRows@1(Row@10 : Record 32);
    VAR
      UnusedL@11 : Integer;
    BEGIN
      WITH Row DO BEGIN
        IF COUNT() = 0 THEN
          Keep := 1;
      END;
    END;

    PROCEDURE Reset@2();
    BEGIN
      Row := 0;
    END;

`)
	cfg := config.AllDisabled()
	yes := true
	for _, code := range []string{"CAL001", "CAL002", "CAL005", "CAL052"} {
		cfg.Rules[code] = config.RuleConfig{Enabled: &yes, AutoFix: &yes}
	}
	ws := testWorkspace(t)
	got, err := Process([]byte(src), cfg, ws)
	if err != nil {
		t.Fatal(err)
	}
	out := string(got.Output)
	for _, needle := range []string{"Row@1000 : Integer;", "Row@10 : Record 32", "Keep@1001 : Integer;", "IF Row.ISEMPTY() THEN", "Keep := 1;", "Row := 0;"} {
		if strings.Count(out, needle) != 1 {
			t.Fatalf("missing or duplicated %q in %s", needle, out)
		}
	}
	lines := map[string]string{"CAL001": "UnusedL@", "CAL002": "Orphan@", "CAL005": "WITH Row", "CAL052": "IF COUNT"}
	if len(got.Diagnostics) != len(lines) || strings.Contains(out, "UnusedL") || strings.Contains(out, "Orphan") || strings.Contains(out, "WITH Row") {
		t.Fatalf("result: %s %+v", out, got.Diagnostics)
	}
	for _, d := range got.Diagnostics {
		needle, ok := lines[d.Rule]
		if !ok || !d.Fixed || d.SourceLine() != lineOfSrc(t, src, needle) {
			t.Fatalf("unexpected diagnostic: %+v", d)
		}
		delete(lines, d.Rule)
	}
	again, err := Process(got.Output, cfg, ws)
	if err != nil || again.Changed || len(again.Diagnostics) != 0 {
		t.Fatalf("second pass: %+v %v", again, err)
	}
	analysis, err := ProcessWithOptions([]byte(src), cfg, ws, ProcessOptions{Mode: ModeAnalyze})
	if err != nil || analysis.Changed || string(analysis.Output) != src || len(analysis.Diagnostics) != 4 {
		t.Fatalf("analysis: %+v %v", analysis, err)
	}
	for _, d := range analysis.Diagnostics {
		if d.Fixed {
			t.Fatalf("analysis applied %s", d.Rule)
		}
	}
}

func TestWave9CAL014QuotedAtomicRename(t *testing.T) {
	src := strings.ReplaceAll(cal014Codeunit(cal014Body("", "      ERROR(Text001);\n      ERROR(STRSUBSTNO(Text001,Qty));\n")), "Text001", `"Text ""A"""`)
	want := strings.ReplaceAll(src, `"Text ""A"""`, `"Text ""A""Err"`)
	cfg := config.AllDisabled()
	cfg.SetRuleEnabled("CAL014", true)
	if cfg.AutoFixEnabled("CAL014") {
		t.Fatal("CAL014 must be opt-in")
	}
	r, err := Process([]byte(src), cfg, nil)
	if err != nil || r.Changed || len(r.Diagnostics) != 1 || r.Diagnostics[0].Fixed {
		t.Fatalf("default: %+v %v", r, err)
	}
	cfg.Rules["CAL014"] = cal014Cfg(true).Rules["CAL014"]
	r, err = Process([]byte(src), cfg, nil)
	if err != nil || string(r.Output) != want || len(r.Diagnostics) != 1 || !r.Diagnostics[0].Fixed {
		t.Fatalf("fix: %s %+v %v", r.Output, r.Diagnostics, err)
	}
	a, err := ProcessWithOptions([]byte(src), cfg, nil, ProcessOptions{Mode: ModeAnalyze})
	if err != nil || a.Changed || len(a.Diagnostics) != 1 || len(a.Diagnostics[0].Fixes) != 1 {
		t.Fatalf("analysis: %+v %v", a, err)
	}
	edits := a.Diagnostics[0].Fixes[0].Edits
	if len(edits) != 3 || string(ApplyTextEditsBytes(a.Output, edits)) != want || len(CollectFixAllEdits(len(src), a.Diagnostics)) != 0 {
		t.Fatalf("non-atomic rename or unsafe fixAll: %+v", edits)
	}
}

func TestWave9CAL014ImplicitSchema(t *testing.T) {
	src := strings.Replace(cal014Codeunit(cal014Body("", "      ERROR(Text001);\n")), "OBJECT Codeunit", "OBJECT Page", 1)
	src = strings.Replace(src, "  PROPERTIES\n  {", "  PROPERTIES\n  {\n    SourceTable=Table50991;", 1)
	cfg := config.AllDisabled()
	cfg.Rules["CAL014"] = cal014Cfg(true).Rules["CAL014"]
	a, err := ProcessWithOptions([]byte(src), cfg, nil, ProcessOptions{Mode: ModeAnalyze})
	if err != nil || len(a.Diagnostics) != 1 || len(a.Diagnostics[0].Fixes) != 0 {
		t.Fatalf("unknown SourceTable: %+v %v", a, err)
	}
	for _, field := range []string{"Text001", "Text001Err", "Other"} {
		ws := testWorkspace(t)
		table := cal014Parse(t, "OBJECT Table 50991 T\n{\n  FIELDS\n  {\n    { 1; ;"+field+";Integer }\n  }\n}\n")
		ws.RegisterTable(table)
		if !ws.LookupTable(50991).HasField(field) {
			t.Fatalf("bad fixture for field %s", field)
		}
		r, err := Process([]byte(src), cfg, ws)
		want := src
		if field == "Other" {
			want = strings.ReplaceAll(src, "Text001", "Text001Err")
		}
		if err != nil || string(r.Output) != want {
			t.Fatalf("field %s: %s %v", field, r.Output, err)
		}
	}
}

func TestWave9CAL014RejectsAmbiguousCalls(t *testing.T) {
	for _, call := range []string{"ERROR(STRSUBSTNO(Text001, Qty) + 'extra');", "ERROR('extra' + STRSUBSTNO(Text001, Qty));", "UPDATE(Text001);", "SHOW(Text001);", "GetObj().ERROR(Text001);", "Rows[1].ERROR(Text001);", `"ERROR"(Text001);`} {
		cal014AssertNoop(t, cal014Codeunit(cal014Body("", "      "+call+"\n")), nil)
	}
	src := cal014Codeunit(cal014Body("", "      ERROR(Text001);\n") + "    PROCEDURE ERROR@2(T@1 : Text);\n    BEGIN\n    END;\n")
	cal014AssertNoop(t, src, nil)
}
