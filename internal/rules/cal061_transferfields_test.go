package rules

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/objectfile"
)

// cal061Fixture wraps statements into a minimal codeunit with the given global
// VAR declarations and procedure locals (same shape as cal051Fixture).
func cal061Fixture(globalVars, localVars string, stmts []string) string {
	var b strings.Builder
	b.WriteString("OBJECT Codeunit 50615 CAL061 TransferFields Test\n")
	b.WriteString("{\n  OBJECT-PROPERTIES\n  {\n    Date=10.12.26;\n    Time=12:00:00;\n    Modified=Yes;\n    Version List=TEST;\n  }\n  PROPERTIES\n  {\n  }\n  CODE\n  {\n")
	if globalVars != "" {
		b.WriteString("    VAR\n")
		for _, v := range strings.Split(strings.TrimRight(globalVars, "\n"), "\n") {
			b.WriteString("      " + v + "\n")
		}
		b.WriteString("\n")
	}
	b.WriteString("    PROCEDURE DoTransfer@1();\n")
	if localVars != "" {
		b.WriteString("    VAR\n")
		for _, v := range strings.Split(strings.TrimRight(localVars, "\n"), "\n") {
			b.WriteString("      " + v + "\n")
		}
	}
	b.WriteString("    BEGIN\n")
	for _, s := range stmts {
		b.WriteString("      " + s + "\n")
	}
	b.WriteString("    END;\n\n    BEGIN\n    END.\n  }\n}\n")
	return b.String()
}

func cal061OnlyConfig() *config.Config {
	cfg := config.AllDisabled()
	cfg.SetRuleEnabled(config.RuleTransferFields, true)
	return cfg
}

type cal061Table struct {
	id     int
	name   string
	fields []string
}

func cal061TableFile(tb cal061Table) string {
	var b strings.Builder
	fmt.Fprintf(&b, "OBJECT Table %d %s\n", tb.id, tb.name)
	b.WriteString("{\n  OBJECT-PROPERTIES\n  {\n    Date=10.12.26;\n    Modified=Yes;\n    Version List=TEST;\n  }\n  PROPERTIES\n  {\n  }\n  FIELDS\n  {\n")
	for _, f := range tb.fields {
		b.WriteString("    " + f + "\n")
	}
	b.WriteString("  }\n  CODE\n  {\n    BEGIN\n    END.\n  }\n}\n")
	return b.String()
}

func cal061WS(t *testing.T, cfg *config.Config, tables ...cal061Table) *objectfile.WorkspaceIndex {
	t.Helper()
	dir := t.TempDir()
	for _, tb := range tables {
		fn := filepath.Join(dir, fmt.Sprintf("t%d - %s.txt", tb.id, tb.name))
		if err := os.WriteFile(fn, []byte(cal061TableFile(tb)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return objectfile.NewWorkspaceIndex(dir, cfg.FileNaming)
}

func cal061Diags(diags []Diagnostic) []Diagnostic {
	var res []Diagnostic
	for _, d := range diags {
		if d.Rule == config.RuleTransferFields {
			res = append(res, d)
		}
	}
	return res
}

func cal061Run(t *testing.T, src string, cfg *config.Config, ws *objectfile.WorkspaceIndex) *Result {
	t.Helper()
	res, err := Process([]byte(src), cfg, ws)
	if err != nil {
		t.Fatalf("Process: %v", err)
	}
	return res
}

func cal061RunDiff(t *testing.T, base, mod string, cfg *config.Config, ws *objectfile.WorkspaceIndex) *Result {
	t.Helper()
	res, err := ProcessDiff([]byte(base), []byte(mod), cfg, ws)
	if err != nil {
		t.Fatalf("ProcessDiff: %v", err)
	}
	return res
}

// --- compatible tables -------------------------------------------------------

func TestCAL061CompatibleTablesSilent(t *testing.T) {
	cfg := cal061OnlyConfig()
	ws := cal061WS(t, cfg,
		cal061Table{50620, "CAL061Src", []string{
			"{ 1   ;   ;No                  ;Code20         }",
			"{ 2   ;   ;Name                ;Text50         }",
			"{ 3   ;   ;Amount              ;Decimal        }",
			"{ 4   ;No ;DisabledFld         ;Code20         }",
			"{ 5   ;   ;TotalQty            ;Decimal        ;FieldClass=FlowField }",
			"{ 6   ;   ;FFFilter            ;Code20         ;FieldClass=FlowFilter }",
			"{ 7   ;   ;OnlySrc             ;Text30         }",
		}},
		cal061Table{50621, "CAL061Dst", []string{
			"{ 1   ;   ;Code                ;Text50         }",
			"{ 2   ;   ;Name                ;Text50         }",
			"{ 3   ;   ;Amount              ;Decimal        }",
			"{ 4   ;   ;DisabledFld         ;Option         }",
			"{ 5   ;   ;TotalQty            ;Option         }",
			"{ 6   ;   ;FFFilter            ;Integer        }",
			"{ 8   ;   ;OnlyDst             ;Date           }",
		}},
	)
	src := cal061Fixture(
		"DstL@1000 : Record 50621;\nSrcL@1001 : Record 50620;",
		"",
		[]string{
			"DstL.TRANSFERFIELDS(SrcL);",
			"DstL.TRANSFERFIELDS(SrcL, TRUE);",
		})
	res := cal061Run(t, src, cfg, ws)
	if diags := cal061Diags(res.Diagnostics); len(diags) != 0 {
		t.Fatalf("compatible schema must not warn (disabled/FlowField/FlowFilter/non-overlapping IDs skipped), got %+v", diags)
	}
	if res.Changed {
		t.Fatalf("CAL061 must not modify the file")
	}
}

// --- type mismatch -----------------------------------------------------------

var cal061MismatchSrc = cal061Table{50630, "CAL061TypeSrc", []string{
	"{ 1   ;   ;No                  ;Integer        }",
	"{ 2   ;   ;CodeValue           ;Code20         }",
}}
var cal061MismatchDst = cal061Table{50631, "CAL061TypeDst", []string{
	"{ 1   ;   ;No                  ;Option         }",
	"{ 2   ;   ;CodeValue           ;Decimal        }",
}}

func TestCAL061TypeMismatchWarns(t *testing.T) {
	cfg := cal061OnlyConfig()
	ws := cal061WS(t, cfg, cal061MismatchSrc, cal061MismatchDst)
	src := cal061Fixture(
		"DstL@1000 : Record 50631;\nSrcL@1001 : Record 50630;",
		"",
		[]string{"DstL.TRANSFERFIELDS(SrcL, TRUE);"})
	res := cal061Run(t, src, cfg, ws)
	diags := cal061Diags(res.Diagnostics)
	if len(diags) != 2 {
		t.Fatalf("expected 2 type-mismatch warnings, got %+v", diags)
	}
	line := lineOfSrc(t, src, "DstL.TRANSFERFIELDS(SrcL")
	for i, want := range []struct {
		id   int
		frag []string
	}{
		{1, []string{"field ID 1", "type mismatch", "'CAL061TypeSrc.No' (Integer)", "'CAL061TypeDst.No' (Option)", "(LC0044)"}},
		{2, []string{"field ID 2", "type mismatch", "'CAL061TypeSrc.CodeValue' (Code20)", "'CAL061TypeDst.CodeValue' (Decimal)", "(LC0044)"}},
	} {
		d := diags[i]
		if d.Severity != SeverityWarning || d.Fixed {
			t.Errorf("diag %d: want unfixed warning, got %+v", want.id, d)
		}
		if d.Line != line {
			t.Errorf("diag %d: line %d, want %d", want.id, d.Line, line)
		}
		for _, frag := range want.frag {
			if !strings.Contains(d.Message, frag) {
				t.Errorf("diag %d: message %q missing %q", want.id, d.Message, frag)
			}
		}
	}
	if res.Changed {
		t.Fatalf("CAL061 must not modify the file")
	}
}

// --- string length truncation --------------------------------------------------

func TestCAL061LengthTruncationWarns(t *testing.T) {
	cfg := cal061OnlyConfig()
	ws := cal061WS(t, cfg,
		cal061Table{50640, "CAL061LenSrc", []string{
			"{ 1   ;   ;Name                ;Text100        }",
			"{ 2   ;   ;Code                ;Code20         }",
			"{ 3   ;   ;Big                 ;Text           }",
			"{ 4   ;   ;Wide                ;Text50         }",
			"{ 5   ;   ;Same                ;Text80         }",
			"{ 6   ;   ;CodeToText          ;Code10         }",
		}},
		cal061Table{50641, "CAL061LenDst", []string{
			"{ 1   ;   ;Name                ;Text50         }",
			"{ 2   ;   ;Code                ;Code10         }",
			"{ 3   ;   ;Big                 ;Text50         }",
			"{ 4   ;   ;Wide                ;Text100        }",
			"{ 5   ;   ;Same                ;Text80         }",
			"{ 6   ;   ;CodeToText          ;Text20         }",
		}},
	)
	src := cal061Fixture(
		"DstL@1000 : Record 50641;\nSrcL@1001 : Record 50640;",
		"",
		[]string{"DstL.TRANSFERFIELDS(SrcL);"})
	res := cal061Run(t, src, cfg, ws)
	diags := cal061Diags(res.Diagnostics)
	if len(diags) != 3 {
		t.Fatalf("expected length warnings on IDs 1..3 only, got %+v", diags)
	}
	for i, wantID := range []int{1, 2, 3} {
		d := diags[i]
		if !strings.Contains(d.Message, fmt.Sprintf("field ID %d length mismatch", wantID)) ||
			!strings.Contains(d.Message, "is larger than") || !strings.Contains(d.Message, "(LC0044)") {
			t.Errorf("diag %d: unexpected message %q", wantID, d.Message)
		}
	}
	if res.Changed {
		t.Fatalf("CAL061 must not modify the file")
	}
}

// --- same table / receiver forms ----------------------------------------------

func TestCAL061SameTableSkipped(t *testing.T) {
	cfg := cal061OnlyConfig()
	ws := cal061WS(t, cfg, cal061MismatchSrc)
	src := cal061Fixture(
		"Rec1L@1000 : Record 50630;\nRec2L@1001 : Record 50630;",
		"",
		[]string{"Rec1L.TRANSFERFIELDS(Rec2L);"})
	res := cal061Run(t, src, cfg, ws)
	if diags := cal061Diags(res.Diagnostics); len(diags) != 0 {
		t.Fatalf("same-table TRANSFERFIELDS is always compatible, got %+v", diags)
	}
}

func TestCAL061UnqualifiedInTableObject(t *testing.T) {
	cfg := cal061OnlyConfig()
	ws := cal061WS(t, cfg, cal061MismatchSrc)
	src := `OBJECT Table 50631 CAL061TypeDst
{
  OBJECT-PROPERTIES
  {
    Date=10.12.26;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  FIELDS
  {
    { 1   ;   ;No                  ;Option         ;OnValidate=BEGIN
                                                                    xRec.TRANSFERFIELDS(SrcL);
                                                                  END;
    }
    { 2   ;   ;CodeValue           ;Decimal        }
  }
  CODE
  {
    VAR
      SrcL@1000 : Record 50630;
      TempL@1001 : Record 50631;

    PROCEDURE DoTransfer@1();
    BEGIN
      TRANSFERFIELDS(SrcL);
    END;

    PROCEDURE WithScope@2();
    BEGIN
      WITH TempL DO
        TRANSFERFIELDS(SrcL);
    END;

    BEGIN
    END.
  }
}
`
	res := cal061Run(t, src, cfg, ws)
	diags := cal061Diags(res.Diagnostics)
	// All three calls warn (trigger, implicit Rec, and the lexically scoped
	// WITH destination), each with both mismatching field IDs.
	if len(diags) != 6 {
		t.Fatalf("expected 6 warnings (3 calls x 2 field IDs), got %+v", diags)
	}
	if diags[0].Line != lineOfSrc(t, src, "xRec.TRANSFERFIELDS") {
		t.Errorf("trigger warning line: %+v", diags[0])
	}
	if diags[2].Line != lineOfSrc(t, src, "      TRANSFERFIELDS(SrcL);") {
		t.Errorf("unqualified call line: %+v", diags[2])
	}
	if diags[4].Line != lineOfSrc(t, src, "        TRANSFERFIELDS(SrcL);") {
		t.Errorf("WITH-scoped call line: %+v", diags[4])
	}
	for _, d := range diags {
		if !strings.Contains(d.Message, "CAL061TypeSrc") || !strings.Contains(d.Message, "CAL061TypeDst") {
			t.Errorf("message must name both tables: %q", d.Message)
		}
	}
	if res.Changed {
		t.Fatalf("CAL061 must not modify the file")
	}
}

func TestCAL061IndexedArrayArgument(t *testing.T) {
	cfg := cal061OnlyConfig()
	ws := cal061WS(t, cfg, cal061MismatchSrc, cal061MismatchDst)
	src := cal061Fixture(
		"DstL@1000 : Record 50631;\nSrcArrL@1001 : ARRAY [10] OF Record 50630;",
		"",
		[]string{"DstL.TRANSFERFIELDS(SrcArrL[1]);"})
	res := cal061Run(t, src, cfg, ws)
	diags := cal061Diags(res.Diagnostics)
	if len(diags) != 2 {
		t.Fatalf("indexed Record array element must resolve, got %+v", diags)
	}
	if diags[0].Line != lineOfSrc(t, src, "TRANSFERFIELDS(SrcArrL[1])") {
		t.Errorf("unexpected line: %+v", diags[0])
	}
}

func TestCAL061UnresolvableFormsSkipped(t *testing.T) {
	cfg := cal061OnlyConfig()
	ws := cal061WS(t, cfg, cal061MismatchSrc, cal061MismatchDst)
	src := cal061Fixture(
		"DstL@1000 : Record 50631;\nSrcL@1001 : Record 50630;\nTextVarL@1002 : Text[10];\nIntVarL@1003 : Integer;\nMgtL@1004 : Codeunit 50600;",
		"",
		[]string{
			"TRANSFERFIELDS(SrcL);",               // codeunit without own Rec
			"TextVarL.TRANSFERFIELDS(SrcL);",      // receiver is not a Record
			"DstL.TRANSFERFIELDS(IntVarL);",       // argument is not a Record
			"DstL.TRANSFERFIELDS(TextVarL);",      // argument is not a Record
			"MgtL.DstL.TRANSFERFIELDS(SrcL);",     // chained receiver: unknown
			"DstL.TRANSFERFIELDS(SrcL.\"No\");",   // member expression argument
			"DstL.TRANSFERFIELDS(MgtL.GetSrc());", // call result argument
			"DstL.TRANSFERFIELDS();",              // no argument
		})
	res := cal061Run(t, src, cfg, ws)
	if diags := cal061Diags(res.Diagnostics); len(diags) != 0 {
		t.Fatalf("unresolvable receivers/arguments must be skipped, got %+v", diags)
	}
	if res.Changed {
		t.Fatalf("CAL061 must not modify the file")
	}
}

func TestCAL061MissingSchemaSkipped(t *testing.T) {
	cfg := cal061OnlyConfig()
	ws := cal061WS(t, cfg, cal061MismatchSrc, cal061MismatchDst)
	src := cal061Fixture(
		"DstL@1000 : Record 50631;\nSrcL@1001 : Record 50630;\nU1L@1002 : Record 99998;\nU2L@1003 : Record 99999;",
		"",
		[]string{
			"U1L.TRANSFERFIELDS(U2L);",  // both schemas missing
			"U1L.TRANSFERFIELDS(SrcL);", // destination schema missing
			"DstL.TRANSFERFIELDS(U2L);", // source schema missing
		})
	res := cal061Run(t, src, cfg, ws)
	if diags := cal061Diags(res.Diagnostics); len(diags) != 0 {
		t.Fatalf("missing schemas must be skipped silently, got %+v", diags)
	}
	if res.Changed {
		t.Fatalf("CAL061 must not modify the file")
	}
}

// --- config & diff modes -------------------------------------------------------

func TestCAL061ConfigDisabled(t *testing.T) {
	cfg := cal061OnlyConfig()
	ws := cal061WS(t, cfg, cal061MismatchSrc, cal061MismatchDst)
	src := cal061Fixture(
		"DstL@1000 : Record 50631;\nSrcL@1001 : Record 50630;",
		"",
		[]string{"DstL.TRANSFERFIELDS(SrcL);"})

	disabled := config.Default()
	disabled.SetRuleEnabled(config.RuleTransferFields, false)
	res := cal061Run(t, src, disabled, ws)
	if len(cal061Diags(res.Diagnostics)) != 0 {
		t.Fatalf("disabled rule must not report: %+v", res.Diagnostics)
	}

	// Enabled by default in Default() config.
	resOn := cal061Run(t, src, config.Default(), ws)
	if len(cal061Diags(resOn.Diagnostics)) != 2 {
		t.Fatalf("CAL061 must be enabled by default: %+v", resOn.Diagnostics)
	}
}

func TestCAL061DefaultPipelineWired(t *testing.T) {
	cfg := config.Default()
	ws := cal061WS(t, cfg, cal061MismatchSrc, cal061MismatchDst)
	src := cal061Fixture(
		"DstL@1000 : Record 50631;\nSrcL@1001 : Record 50630;",
		"",
		[]string{"DstL.TRANSFERFIELDS(SrcL);"})
	res := cal061Run(t, src, cfg, ws)
	diags := cal061Diags(res.Diagnostics)
	if len(diags) != 2 || !res.HasWarnings() {
		t.Fatalf("CAL061 must run in the default Pass 10 pipeline, got %+v", res.Diagnostics)
	}
	if !strings.Contains(string(res.Output), "TRANSFERFIELDS(SrcL)") {
		t.Fatalf("check-only rule must leave the call intact:\n%s", res.Output)
	}
}

func TestCAL061DiffModes(t *testing.T) {
	globals := "DstL@1000 : Record 50631;\nSrcL@1001 : Record 50630;\nSrcL2@1002 : Record 50630;"
	base := cal061Fixture(globals, "", []string{
		"DstL.TRANSFERFIELDS(SrcL);",
		"DstL.TRANSFERFIELDS(SrcL2);",
		"DstL.TRANSFERFIELDS(SrcL);",
	})
	mod := strings.Replace(base, "DstL.TRANSFERFIELDS(SrcL2);", "DstL.TRANSFERFIELDS(SrcL3);", 1)
	mod = strings.Replace(mod, "SrcL2@1002 : Record 50630;",
		"SrcL2@1002 : Record 50630;\n      SrcL3@1003 : Record 50630;", 1)

	// ModeFull (touched procedure under the line limit): all three calls warn.
	cfgF := cal061OnlyConfig()
	cfgF.Diff.MaxOldFunctionLines = 10
	wsF := cal061WS(t, cfgF, cal061MismatchSrc, cal061MismatchDst)
	res := cal061RunDiff(t, base, mod, cfgF, wsF)
	diags := cal061Diags(res.Diagnostics)
	if len(diags) != 6 {
		t.Fatalf("diff ModeFull: expected 6 warnings (3 calls x 2 field IDs), got %+v", diags)
	}
	wantA := lineOfSrc(t, mod, "DstL.TRANSFERFIELDS(SrcL);")
	wantB := lineOfSrc(t, mod, "TRANSFERFIELDS(SrcL3)")
	if diags[0].Line != wantA || diags[1].Line != wantA ||
		diags[2].Line != wantB || diags[3].Line != wantB {
		t.Errorf("diff ModeFull unexpected lines: %+v (want A=%d, B=%d)", diags, wantA, wantB)
	}
	if diags[4].Line <= wantB || diags[4].Line != diags[5].Line {
		t.Errorf("diff ModeFull: last call group must warn on the third statement line: %+v", diags)
	}
	if res.Changed {
		t.Fatalf("CAL061 must not modify the file")
	}

	// ModePartial: only diff-changed TRANSFERFIELDS lines report.
	cfgP := cal061OnlyConfig()
	cfgP.Diff.MaxOldFunctionLines = 1 // base body (3 stmts + BEGIN/END) > 1 -> Partial
	wsP := cal061WS(t, cfgP, cal061MismatchSrc, cal061MismatchDst)
	resP := cal061RunDiff(t, base, mod, cfgP, wsP)
	diagsP := cal061Diags(resP.Diagnostics)
	if len(diagsP) != 2 {
		t.Fatalf("diff ModePartial: expected warnings for the changed line only, got %+v", diagsP)
	}
	for _, d := range diagsP {
		if d.Line != wantB {
			t.Errorf("diff ModePartial: line %d, want %d", d.Line, wantB)
		}
	}

	// ModeSkip: untouched procedure -> no diagnostics at all.
	resS := cal061RunDiff(t, base, base, cfgF, wsF)
	if len(cal061Diags(resS.Diagnostics)) != 0 {
		t.Fatalf("diff ModeSkip: expected no warnings for an untouched procedure, got %+v", resS.Diagnostics)
	}
	if resS.Changed {
		t.Fatalf("CAL061 must not modify the file")
	}
}
