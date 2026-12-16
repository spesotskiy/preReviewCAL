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

func cal059Config() *config.Config {
	cfg := config.AllDisabled()
	cfg.SetRuleEnabled(config.RuleStringTruncation, true)
	return cfg
}

func processCAL059(t *testing.T, src string, ws *objectfile.WorkspaceIndex) *Result {
	t.Helper()
	res, err := Process([]byte(src), cal059Config(), ws)
	if err != nil {
		t.Fatalf("Process failed: %v", err)
	}
	return res
}

func cal059Diags(diags []Diagnostic) []Diagnostic {
	var out []Diagnostic
	for _, d := range diags {
		if d.Rule == config.RuleStringTruncation {
			out = append(out, d)
		}
	}
	return out
}

func expectCAL059At(t *testing.T, res *Result, line int, want string) {
	t.Helper()
	for _, d := range cal059Diags(res.Diagnostics) {
		if d.Line == line && d.Message == want {
			if d.Severity != SeverityWarning || d.Fixed {
				t.Errorf("diagnostic at line %d must be SeverityWarning with Fixed=false, got %+v", line, d)
			}
			return
		}
	}
	t.Errorf("expected CAL059 warning %q at line %d, got %+v", want, line, cal059Diags(res.Diagnostics))
}

func noCAL059At(t *testing.T, res *Result, line int) {
	t.Helper()
	for _, d := range cal059Diags(res.Diagnostics) {
		if d.Line == line {
			t.Errorf("unexpected CAL059 warning at line %d: %s", line, d.Message)
		}
	}
}

func cal059LenMsg(n, dst int, target string) string {
	return fmt.Sprintf("possible string truncation assigning length %d to '%s' (max length %d); consider COPYSTR (AA0139)", n, target, dst)
}

func cal059UnlimMsg(dst int, target string) string {
	return fmt.Sprintf("possible string truncation assigning unlimited Text to '%s' (max length %d); consider COPYSTR (AA0139)", target, dst)
}

const cal059SchemaTable = `OBJECT Table 50960 CAL059 Schema
{
  OBJECT-PROPERTIES
  {
    Date=09.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  FIELDS
  {
    { 1   ;   ;Code10            ;Code10         }
    { 2   ;   ;Text80            ;Text80         }
    { 3   ;   ;UnlimText         ;Text           }
    { 4   ;   ;Number            ;Integer        }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`

func cal059Workspace(t *testing.T, indexSchema bool) *objectfile.WorkspaceIndex {
	t.Helper()
	dir := t.TempDir()
	if indexSchema {
		if err := os.WriteFile(filepath.Join(dir, "t50960 - CAL059 Schema.txt"), []byte(cal059SchemaTable), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return objectfile.NewWorkspaceIndex(dir, config.Default().FileNaming)
}

// ---------------------------------------------------------------------------
// Variable-to-variable assignments
// ---------------------------------------------------------------------------

func TestCAL059VariableToVariable(t *testing.T) {
	src := `OBJECT Codeunit 50959 CAL059 Vars
{
  OBJECT-PROPERTIES
  {
    Date=09.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE CopyVars@1(Param10P@1000 : Code[10]; WideParamP@1001 : Text[100]);
    VAR
      ShortTextL@1010 : Text[50];
      LongTextL@1011 : Text[100];
      ShortCodeL@1012 : Code[10];
      LongCodeL@1013 : Code[20];
      FreeTextL@1014 : Text;
      IntL@1015 : Integer;
      ArrL@1016 : ARRAY[3] OF Text[20];
    BEGIN
      ShortTextL := LongTextL;             // 100 -> 50 warn
      ShortCodeL := LongCodeL;             // 20 -> 10 warn
      ShortCodeL := WideParamP;            // 100 -> 10 warn
      LongCodeL := ShortCodeL;             // 10 -> 20 OK
      ShortCodeL := FreeTextL;             // unlimited -> 10 warn
      ShortTextL := IntL;                  // non-string source OK
      ArrL[1] := ShortCodeL;               // array target skipped
      ShortCodeL := Param10P;              // 10 -> 10 OK
    END;

    BEGIN
    END.
  }
}
`
	res := processCAL059(t, src, nil)
	diags := cal059Diags(res.Diagnostics)
	if len(diags) != 4 {
		t.Fatalf("expected 4 CAL059 diagnostics, got %+v", diags)
	}
	expectCAL059At(t, res, mustLineOf(t, src, "ShortTextL := LongTextL;"), cal059LenMsg(100, 50, "ShortTextL"))
	expectCAL059At(t, res, mustLineOf(t, src, "ShortCodeL := LongCodeL;"), cal059LenMsg(20, 10, "ShortCodeL"))
	expectCAL059At(t, res, mustLineOf(t, src, "ShortCodeL := WideParamP;"), cal059LenMsg(100, 10, "ShortCodeL"))
	expectCAL059At(t, res, mustLineOf(t, src, "ShortCodeL := FreeTextL;"), cal059UnlimMsg(10, "ShortCodeL"))
	noCAL059At(t, res, mustLineOf(t, src, "LongCodeL := ShortCodeL;"))
	noCAL059At(t, res, mustLineOf(t, src, "ShortTextL := IntL;"))
	noCAL059At(t, res, mustLineOf(t, src, "ArrL[1] := ShortCodeL;"))
	noCAL059At(t, res, mustLineOf(t, src, "ShortCodeL := Param10P;"))
	if res.Changed {
		t.Errorf("CAL059 is check-only, output bytes must not change")
	}
}

// ---------------------------------------------------------------------------
// String literals and concatenations (incl. UTF-8 rune counting)
// ---------------------------------------------------------------------------

func TestCAL059StringLiterals(t *testing.T) {
	src := `OBJECT Codeunit 50959 CAL059 Literals
{
  OBJECT-PROPERTIES
  {
    Date=09.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE Literals@1;
    VAR
      ShortL@1010 : Code[10];
      MidL@1011 : Text[12];
    BEGIN
      ShortL := '0123456789ABC';                 // 13 > 10 warn
      ShortL := '0123456789';                    // 10 = 10 OK
      ShortL := 'ab''cd' + 'efgh''ij' + 'klmnop';// 5+9+6=20 > 10 warn
      MidL := 'Привет, мир!!!';                  // 14 runes (Cyrillic!) > 12 warn
      MidL := 'Привет';                          // 6 runes OK
      MidL := 'abc' + ShortL;                    // unknown operand -> skip
      ShortL := COPYSTR('some text', 1, 5) + 'abcdef'; // function call -> skip
    END;

    BEGIN
    END.
  }
}
`
	res := processCAL059(t, src, nil)
	diags := cal059Diags(res.Diagnostics)
	if len(diags) != 3 {
		t.Fatalf("expected 3 CAL059 diagnostics, got %+v", diags)
	}
	expectCAL059At(t, res, mustLineOf(t, src, "ShortL := '0123456789ABC';"), cal059LenMsg(13, 10, "ShortL"))
	expectCAL059At(t, res, mustLineOf(t, src, "ShortL := 'ab''cd' + 'efgh''ij' + 'klmnop';"), cal059LenMsg(18, 10, "ShortL"))
	expectCAL059At(t, res, mustLineOf(t, src, "MidL := 'Привет, мир!!!';"), cal059LenMsg(14, 12, "MidL"))
	noCAL059At(t, res, mustLineOf(t, src, "ShortL := '0123456789';"))
	noCAL059At(t, res, mustLineOf(t, src, "MidL := 'Привет';"))
	noCAL059At(t, res, mustLineOf(t, src, "MidL := 'abc' + ShortL;"))
	if res.Changed {
		t.Errorf("CAL059 is check-only, output bytes must not change")
	}
}

// ---------------------------------------------------------------------------
// TextConst sources
// ---------------------------------------------------------------------------

func TestCAL059TextConst(t *testing.T) {
	src := `OBJECT Codeunit 50959 CAL059 TextConst
{
  OBJECT-PROPERTIES
  {
    Date=09.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    VAR
      LongTC@1000 : TextConst ENU='0123456789ABCDEFG',RUS='0123';
      AtOnlyTC@1001 : TextConst '@@@=0123456789ABCDEFGHIJKLMNOP;ENU=ok';
      FitTC@1002 : TextConst ENU='fits',RUS='влезе';

    PROCEDURE UseTextConst@1;
    VAR
      ShortL@1010 : Code[10];
    BEGIN
      ShortL := LongTC;    // max language 17 > 10 warn
      ShortL := AtOnlyTC;  // @@@ skipped, ENU 'ok' fits
      ShortL := FitTC;     // max 5 <= 10 OK
    END;

    BEGIN
    END.
  }
}
`
	res := processCAL059(t, src, nil)
	diags := cal059Diags(res.Diagnostics)
	if len(diags) != 1 {
		t.Fatalf("expected 1 CAL059 diagnostic, got %+v", diags)
	}
	expectCAL059At(t, res, mustLineOf(t, src, "ShortL := LongTC;"), cal059LenMsg(17, 10, "ShortL"))
	if res.Changed {
		t.Errorf("CAL059 is check-only, output bytes must not change")
	}
}

// ---------------------------------------------------------------------------
// Record fields via WorkspaceIndex
// ---------------------------------------------------------------------------

func TestCAL059RecordFieldsWithWorkspace(t *testing.T) {
	src := `OBJECT Codeunit 50959 CAL059 Records
{
  OBJECT-PROPERTIES
  {
    Date=09.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE CopyFields@1;
    VAR
      SrcL@1010 : Record 50960;
      DstL@1011 : Record 50960;
      ShortCodeL@1012 : Code[10];
      UnknownL@1013 : Record 99999;
    BEGIN
      ShortCodeL := SrcL.Text80;      // Text80 -> Code[10] warn
      DstL.Code10 := SrcL.Text80;     // Text80 -> Code10 warn
      DstL.Text80 := SrcL.Code10;     // widening OK
      DstL.Code10 := SrcL.UnlimText;  // unlimited Text -> warn
      DstL.Code10 := SrcL.Number;     // Integer source skip
      DstL.Code10 := 'SHORT';         // fits OK
      DstL.Code10 := 'TOOLONGVALUE';  // 11 > 10 warn
      ShortCodeL := UnknownL.Text80;  // unknown table -> skip
      UnknownL.Code10 := SrcL.Text80; // unknown target -> skip
      DstL.VALIDATE(Code10, SrcL.Text80);       // VALIDATE warn
      DstL.VALIDATE(Code10, '0123456789ABC');    // VALIDATE literal warn
      DstL.VALIDATE(Text80, SrcL.Code10);        // widening OK
      DstL.VALIDATE(Code10);                     // 1 arg: skip
    END;

    BEGIN
    END.
  }
}
`
	ws := cal059Workspace(t, true)
	res := processCAL059(t, src, ws)
	diags := cal059Diags(res.Diagnostics)
	if len(diags) != 6 {
		t.Fatalf("expected 6 CAL059 diagnostics, got %+v", diags)
	}
	expectCAL059At(t, res, mustLineOf(t, src, "ShortCodeL := SrcL.Text80;"), cal059LenMsg(80, 10, "ShortCodeL"))
	expectCAL059At(t, res, mustLineOf(t, src, "DstL.Code10 := SrcL.Text80;"), cal059LenMsg(80, 10, "DstL.Code10"))
	expectCAL059At(t, res, mustLineOf(t, src, "DstL.Code10 := SrcL.UnlimText;"), cal059UnlimMsg(10, "DstL.Code10"))
	expectCAL059At(t, res, mustLineOf(t, src, "DstL.Code10 := 'TOOLONGVALUE';"), cal059LenMsg(12, 10, "DstL.Code10"))
	expectCAL059At(t, res, mustLineOf(t, src, "DstL.VALIDATE(Code10, SrcL.Text80);"), cal059LenMsg(80, 10, "DstL.Code10"))
	expectCAL059At(t, res, mustLineOf(t, src, "DstL.VALIDATE(Code10, '0123456789ABC');"), cal059LenMsg(13, 10, "DstL.Code10"))
	noCAL059At(t, res, mustLineOf(t, src, "DstL.Text80 := SrcL.Code10;"))
	noCAL059At(t, res, mustLineOf(t, src, "ShortCodeL := UnknownL.Text80;"))
	noCAL059At(t, res, mustLineOf(t, src, "UnknownL.Code10 := SrcL.Text80;"))
	if res.Changed {
		t.Errorf("CAL059 is check-only, output bytes must not change")
	}
}

func TestCAL059RecordFieldsWithoutWorkspace(t *testing.T) {
	// No --symbols-dir: external Record fields are unknown and skipped, but
	// variables / literals / own-table fields are still checked.
	src := `OBJECT Codeunit 50959 CAL059 No WS
{
  OBJECT-PROPERTIES
  {
    Date=09.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE CopyFields@1;
    VAR
      SrcL@1010 : Record 50960;
      ShortCodeL@1012 : Code[10];
    BEGIN
      ShortCodeL := SrcL.Text80;      // unknown external field -> skip
      ShortCodeL := '0123456789ABC';  // still checks literals -> warn
      SrcL.Code10 := SrcL.Text80;     // unknown schema -> skip
    END;

    BEGIN
    END.
  }
}
`
	ws := cal059Workspace(t, false)
	res := processCAL059(t, src, ws)
	diags := cal059Diags(res.Diagnostics)
	if len(diags) != 1 {
		t.Fatalf("expected 1 CAL059 diagnostic without schema, got %+v", diags)
	}
	expectCAL059At(t, res, mustLineOf(t, src, "ShortCodeL := '0123456789ABC';"), cal059LenMsg(13, 10, "ShortCodeL"))

	// nil ws must not panic either.
	res2 := processCAL059(t, src, nil)
	if len(cal059Diags(res2.Diagnostics)) != 1 {
		t.Errorf("expected the same single diagnostic with ws=nil, got %+v", cal059Diags(res2.Diagnostics))
	}
}

// Own table fields (Table object) work without any workspace index.
func TestCAL059OwnTableFields(t *testing.T) {
	src := `OBJECT Table 50961 CAL059 Own Fields
{
  OBJECT-PROPERTIES
  {
    Date=09.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  FIELDS
  {
    { 1   ;   ;Code10            ;Code10         ;OnValidate=BEGIN
                                                    VALIDATE(Code10, UnlimText);
                                                  END; }
    { 2   ;   ;Text80            ;Text80         }
    { 3   ;   ;UnlimText         ;Text           }
  }
  CODE
  {
    PROCEDURE Fill@1;
    BEGIN
      Code10 := Text80;               // 80 -> 10 warn
      Code10 := '0123456789ABC';      // 13 -> 10 warn
      Text80 := Code10;               // widening OK
      Code10 := UnlimText;            // unlimited -> warn
      VALIDATE(Code10, Text80);       // VALIDATE warn
      VALIDATE(Text80, Code10);       // widening OK
      Rec.VALIDATE(Code10, '0123456789ABCDEF'); // 14 > 10 warn
      Rec.VALIDATE("Code10", Code10); // fits OK
      WITH Rec DO BEGIN
        Code10 := Text80; // outer
        WITH xRec DO
          Code10 := Text80 // inner
      END;
      Code10 := Text80; // after
    END;

    BEGIN
    END.
  }
}
`
	res := processCAL059(t, src, nil)
	diags := cal059Diags(res.Diagnostics)
	if len(diags) != 9 {
		t.Fatalf("expected 9 CAL059 diagnostics on own table fields, got %+v", diags)
	}
	expectCAL059At(t, res, mustLineOf(t, src, "Code10 := Text80;"), cal059LenMsg(80, 10, "Code10"))
	expectCAL059At(t, res, mustLineOf(t, src, "Code10 := '0123456789ABC';"), cal059LenMsg(13, 10, "Code10"))
	expectCAL059At(t, res, mustLineOf(t, src, "Code10 := UnlimText;"), cal059UnlimMsg(10, "Code10"))
	expectCAL059At(t, res, mustLineOf(t, src, "VALIDATE(Code10, Text80);"), cal059LenMsg(80, 10, "Code10"))
	expectCAL059At(t, res, mustLineOf(t, src, "Rec.VALIDATE(Code10, '0123456789ABCDEF');"), cal059LenMsg(16, 10, "Rec.Code10"))
	for _, marker := range []string{"// outer", "// inner", "// after"} {
		expectCAL059At(t, res, mustLineOf(t, src, marker), cal059LenMsg(80, 10, "Code10"))
	}
	// Embedded FIELDS trigger (OnValidate, unlimited Text source):
	expectCAL059At(t, res, mustLineOf(t, src, "VALIDATE(Code10, UnlimText);"), cal059UnlimMsg(10, "Code10"))
	if res.Changed {
		t.Errorf("CAL059 is check-only, output bytes must not change")
	}
}

// ---------------------------------------------------------------------------
// COPYSTR handling
// ---------------------------------------------------------------------------

func TestCAL059CopyStr(t *testing.T) {
	src := `OBJECT Codeunit 50959 CAL059 COPYSTR
{
  OBJECT-PROPERTIES
  {
    Date=09.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE Slice@1;
    VAR
      LongTextL@1010 : Text[250];
      ShortL@1011 : Code[10];
      ExactL@1012 : Code[10];
      N20L@1013 : Code[20];
    BEGIN
      ShortL := COPYSTR(LongTextL, 1, 10);              // exactly 10 -> OK
      ShortL := COPYSTR(LongTextL, 1, MAXSTRLEN(ShortL)); // safe -> OK
      ShortL := COPYSTR(LongTextL, 1, 25);              // 25 > 10 -> warn
      N20L := COPYSTR(LongTextL, 1, 20);                // fits -> OK
      ShortL := COPYSTR(LongTextL, 1, SliceSize);       // unknown bound -> skip
      ShortL := Other.COPYSTR(LongTextL, 1, 99);        // qualified -> skip
    END;

    BEGIN
    END.
  }
}
`
	res := processCAL059(t, src, nil)
	diags := cal059Diags(res.Diagnostics)
	if len(diags) != 1 {
		t.Fatalf("expected 1 CAL059 diagnostic for COPYSTR, got %+v", diags)
	}
	expectCAL059At(t, res, mustLineOf(t, src, "ShortL := COPYSTR(LongTextL, 1, 25);"), cal059LenMsg(25, 10, "ShortL"))
	if res.Changed {
		t.Errorf("CAL059 is check-only, output bytes must not change")
	}
}

// ---------------------------------------------------------------------------
// Unknown function calls and expressions are never flagged
// ---------------------------------------------------------------------------

func TestCAL059UnknownSourcesSkipped(t *testing.T) {
	src := `OBJECT Codeunit 50959 CAL059 Unknown
{
  OBJECT-PROPERTIES
  {
    Date=09.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE Functions@1;
    VAR
      LongTextL@1010 : Text[250];
      ShortL@1011 : Code[10];
      MidL@1012 : Text[12];
    BEGIN
      ShortL := UPPERCASE(LongTextL);
      ShortL := FORMAT(1234567890123);
      ShortL := STRSUBSTNO('%1 and %2', LongTextL, LongTextL);
      ShortL := DELCHR(LongTextL, '=', ' ');
      ShortL := SomeUserFunc(LongTextL);
      ShortL := LongTextL[1] + LongTextL[2];
      MidL := '';
      ShortL := 123;
      // ShortL := LongTextL; in a comment must not be flagged
    END;

    BEGIN
    END.
  }
}
`
	res := processCAL059(t, src, nil)
	if diags := cal059Diags(res.Diagnostics); len(diags) != 0 {
		t.Errorf("expected no CAL059 diagnostics for unknown sources, got %+v", diags)
	}
	if res.Changed {
		t.Errorf("CAL059 is check-only, output bytes must not change")
	}
}

// ---------------------------------------------------------------------------
// Config / wiring / diff modes
// ---------------------------------------------------------------------------

func TestCAL059ConfigDisabled(t *testing.T) {
	src := `OBJECT Codeunit 50959 CAL059 Disabled
{
  OBJECT-PROPERTIES
  {
    Date=09.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE CopyVars@1;
    VAR
      ShortL@1011 : Code[10];
      LongTextL@1010 : Text[250];
    BEGIN
      ShortL := LongTextL;
    END;

    BEGIN
    END.
  }
}
`
	root := repoRoot(t)
	cfg := config.Default()
	cfg.SetRuleEnabled(config.RuleStringTruncation, false)
	ws := objectfile.NewWorkspaceIndex(filepath.Join(root, "testdata", "symbols"), cfg.FileNaming)
	res, err := Process([]byte(src), cfg, ws)
	if err != nil {
		t.Fatalf("Process failed: %v", err)
	}
	if diags := cal059Diags(res.Diagnostics); len(diags) != 0 {
		t.Errorf("disabled CAL059 must not report, got %+v", diags)
	}
}

func TestCAL059DefaultPipelineEnabledAndReadOnly(t *testing.T) {
	src := `OBJECT Codeunit 50958 CAL059 Pipeline
{
  OBJECT-PROPERTIES
  {
    Date=09.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE CopyVars@1;
    VAR
      ShortL@1011 : Code[10];
      LongTextL@1010 : Text[250];
    BEGIN
      ShortL := LongTextL;
    END;

    BEGIN
    END.
  }
}
`
	res, out := processTestObject(t, src)
	diags := cal059Diags(res.Diagnostics)
	if len(diags) != 1 {
		t.Fatalf("expected 1 CAL059 diagnostic through the default pipeline, got %+v", diags)
	}
	if diags[0].Fixed || diags[0].Severity != SeverityWarning {
		t.Errorf("CAL059 diagnostic must be an unfixed warning: %+v", diags[0])
	}
	if res.Changed {
		t.Errorf("already clean file must stay byte-identical, got:\n%s", out)
	}
}

func TestCAL059DiffModes(t *testing.T) {
	filler := strings.Repeat("      CounterL := CounterL + 1;\n", 52)

	base := `OBJECT Codeunit 50957 CAL059 Diff
{
  OBJECT-PROPERTIES
  {
    Date=09.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
    OnInsert=BEGIN
               ShortL := LongTextL; // TRIG
             END;

  }
  CODE
  {
    VAR
      ShortL@1000 : Code[10];
      LongTextL@1001 : Text[250];

    PROCEDURE UntouchedProc@1;
    BEGIN
      ShortL := LongTextL; // UNTOUCHED
    END;

    PROCEDURE ChangedSmallProc@2(ValueP@1000 : Integer);
    VAR
      CounterL@1001 : Integer;
    BEGIN
      CounterL := ValueP;
      ShortL := LongTextL; // SMALL
    END;

    PROCEDURE LargeOldProc@3(ValueP@1000 : Integer);
    VAR
      CounterL@1001 : Integer;
    BEGIN
      CounterL := ValueP;
` + filler + `      ShortL := LongTextL; // OLDLINE
    END;

    BEGIN
    END.
  }
}
`

	modified := strings.Replace(base, "      CounterL := ValueP;\n      ShortL := LongTextL; // SMALL",
		"      CounterL := ValueP + 1;\n      ShortL := LongTextL; // SMALL", 1)
	modified = strings.Replace(modified, "      ShortL := LongTextL; // OLDLINE",
		"      ShortL := LongTextL; // NEWLINE\n      ShortL := LongTextL; // OLDLINE", 1)

	ws := cal059Workspace(t, false)
	res, err := ProcessDiff([]byte(base), []byte(modified), cal059Config(), ws)
	if err != nil {
		t.Fatalf("ProcessDiff failed: %v", err)
	}
	diags := cal059Diags(res.Diagnostics)
	if len(diags) != 2 {
		t.Fatalf("expected 2 CAL059 diagnostics in diff mode, got %+v", diags)
	}
	// ModeSkip: untouched proc and unchanged PROPERTIES trigger are not scanned.
	noCAL059At(t, res, mustLineOf(t, modified, "// UNTOUCHED"))
	noCAL059At(t, res, mustLineOf(t, modified, "// TRIG"))
	// ModeFull: the whole changed small procedure is scanned.
	expectCAL059At(t, res, mustLineOf(t, modified, "// SMALL"), cal059LenMsg(250, 10, "ShortL"))
	// ModePartial: only the changed large-proc line is reported; the untouched
	// OLDLINE inside the same unit is not.
	expectCAL059At(t, res, mustLineOf(t, modified, "// NEWLINE"), cal059LenMsg(250, 10, "ShortL"))
	noCAL059At(t, res, mustLineOf(t, modified, "// OLDLINE"))
	if res.Changed {
		t.Errorf("CAL059 is check-only, output bytes must not change in diff mode")
	}

	// Full-file mode (no diff): everything, including the skipped units, is scanned.
	fullRes := processCAL059(t, base, ws)
	full := cal059Diags(fullRes.Diagnostics)
	if n := len(full); n != 4 {
		t.Errorf("expected 4 CAL059 diagnostics in full-file mode, got %d: %+v", n, full)
	}
	for _, marker := range []string{"// TRIG", "// UNTOUCHED", "// SMALL", "// OLDLINE"} {
		if !containsLine(full, mustLineOf(t, base, marker)) {
			t.Errorf("full-file mode must report %s", marker)
		}
	}
}
