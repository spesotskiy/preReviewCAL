package rules

import (
	"bytes"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/objectfile"
)

func cal060Config() *config.Config {
	cfg := config.AllDisabled()
	cfg.SetRuleEnabled(config.RuleCalcFieldsTarget, true)
	return cfg
}

func processCAL060(t *testing.T, src string, withSymbols bool) *Result {
	t.Helper()
	cfg := cal060Config()
	var ws *objectfile.WorkspaceIndex
	if withSymbols {
		ws = objectfile.NewWorkspaceIndex(filepath.Join(repoRoot(t), "testdata", "symbols"), cfg.FileNaming)
	}
	res, err := Process([]byte(src), cfg, ws)
	if err != nil {
		t.Fatalf("Process failed: %v", err)
	}
	return res
}

func cal060Diags(diags []Diagnostic) []Diagnostic {
	var out []Diagnostic
	for _, d := range diags {
		if d.Rule == config.RuleCalcFieldsTarget {
			out = append(out, d)
		}
	}
	return out
}

func expectCAL060At(t *testing.T, res *Result, line int, call, arg, table, fieldClass, typ string) {
	t.Helper()
	want := fmt.Sprintf("%s argument '%s' on table '%s' is neither a FlowField nor a BLOB (FieldClass=%s, Type=%s) (AA0211)",
		call, arg, table, fieldClass, typ)
	for _, d := range cal060Diags(res.Diagnostics) {
		if d.Line == line && d.Message == want {
			if d.Severity != SeverityWarning || d.Fixed {
				t.Errorf("diagnostic at line %d must be SeverityWarning with Fixed=false, got %+v", line, d)
			}
			return
		}
	}
	t.Errorf("expected CAL060 warning %q at line %d, got %+v", want, line, cal060Diags(res.Diagnostics))
}

const ownTable50060 = "CAL060 CalcFields Fixture"

// cal060TableObject exercises qualified (Rec), unqualified (own Rec),
// multi-argument, zero-argument, embedded-trigger and ignored receiver shapes
// against the object's own field schema (works even with ws == nil).
const cal060TableObject = `OBJECT Table 50060 CAL060 CalcFields Fixture
{
  OBJECT-PROPERTIES
  {
    Date=21.11.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  FIELDS
  {
    { 1   ;   ;No.               ;Code20         }
    { 10  ;   ;Quantity          ;Decimal        }
    { 11  ;   ;Amount (LCY)      ;Decimal        ;FieldClass=FlowField }
    { 12  ;   ;Comment           ;BLOB           }
    { 13  ;   ;Date Filter       ;Date           ;FieldClass=FlowFilter;OnValidate=BEGIN
                                                      CALCFIELDS("No.");
                                                    END; }
  }
  KEYS
  {
    {    ;No.                                   ;Clustered=Yes }
  }
  CODE
  {
    VAR
      ItemLedgL@1000 : Record 32;

    PROCEDURE GoodCalls@1;
    BEGIN
      Rec.CALCFIELDS("Amount (LCY)");
      Rec.CALCFIELDS(Comment);
      Rec.CALCFIELDS("Amount (LCY)", Comment);
      Rec.SETAUTOCALCFIELDS("Amount (LCY)");
      Rec.SETAUTOCALCFIELDS();
    END;

    PROCEDURE BadCalls@2;
    BEGIN
      Rec.CALCFIELDS(Quantity);
      Rec.SETAUTOCALCFIELDS("Date Filter");
      Rec.CALCFIELDS(Quantity, "Amount (LCY)", Comment, "Date Filter");
      ItemLedgL.CALCFIELDS(Quantity);
    END;

    PROCEDURE Ignored@3;
    VAR
      CustL@1001 : Record 18;
      RecRefL@1002 : RecordRef;
      SvcL@1003 : DotNet "System.Text.StringBuilder";
      OwnL@1004 : Record 50060;
    BEGIN
      CustL.CALCFIELDS(Name);
      RecRefL.CALCFIELDS(Quantity);
      SvcL.CALCFIELDS(Quantity);
      Codeunit.CALCFIELDS(Quantity);
      CustL.SomeField.CALCFIELDS(Quantity);
      Rec.CALCFIELDS(Rec.Quantity);
      OwnL.CALCFIELDS(NoSuchField);
      WITH OwnL DO
        CALCFIELDS(Quantity);
      // Rec.CALCFIELDS(Quantity); in a comment must not be flagged
    END;

    BEGIN
    END.
  }
}
`

func TestCAL060QualifiedFlowFieldAndBlobOK(t *testing.T) {
	res := processCAL060(t, cal060TableObject, true)
	line := mustLineOf(t, cal060TableObject, `Rec.CALCFIELDS("Amount (LCY)", Comment);`)
	for _, d := range cal060Diags(res.Diagnostics) {
		if d.Line == line {
			t.Errorf("FlowField + BLOB multi-arg call must not warn, got %+v", d)
		}
	}
	if containsLine(cal060Diags(res.Diagnostics), mustLineOf(t, cal060TableObject, `Rec.SETAUTOCALCFIELDS();`)) {
		t.Errorf("zero-arg SETAUTOCALCFIELDS() must not warn")
	}
}

func TestCAL060WarnsNormalAndFlowFilter(t *testing.T) {
	res := processCAL060(t, cal060TableObject, false) // ws == nil: own-table schema still resolves
	diags := cal060Diags(res.Diagnostics)
	if len(diags) != 6 {
		t.Fatalf("expected 6 CAL060 diagnostics without workspace symbols, got %d: %+v", len(diags), diags)
	}
	expectCAL060At(t, res, mustLineOf(t, cal060TableObject, `Rec.CALCFIELDS(Quantity);`),
		"CALCFIELDS", "Quantity", ownTable50060, "Normal", "Decimal")
	expectCAL060At(t, res, mustLineOf(t, cal060TableObject, `Rec.SETAUTOCALCFIELDS("Date Filter");`),
		"SETAUTOCALCFIELDS", "Date Filter", ownTable50060, "FlowFilter", "Date")
	// Unqualified call in the embedded OnValidate trigger.
	expectCAL060At(t, res, mustLineOf(t, cal060TableObject, `CALCFIELDS("No.");`),
		"CALCFIELDS", "No.", ownTable50060, "Normal", "Code20")
	expectCAL060At(t, res, mustLineOf(t, cal060TableObject, `        CALCFIELDS(Quantity);`),
		"CALCFIELDS", "Quantity", ownTable50060, "Normal", "Decimal")
}

func TestCAL060MultiArgMixed(t *testing.T) {
	res := processCAL060(t, cal060TableObject, true)
	line := mustLineOf(t, cal060TableObject, `Rec.CALCFIELDS(Quantity, "Amount (LCY)", Comment, "Date Filter");`)
	var onLine []Diagnostic
	for _, d := range cal060Diags(res.Diagnostics) {
		if d.Line == line {
			onLine = append(onLine, d)
		}
	}
	if len(onLine) != 2 {
		t.Fatalf("multi-arg call must warn exactly on Quantity and 'Date Filter', got %+v", onLine)
	}
	expectCAL060At(t, res, line, "CALCFIELDS", "Quantity", ownTable50060, "Normal", "Decimal")
	expectCAL060At(t, res, line, "CALCFIELDS", "Date Filter", ownTable50060, "FlowFilter", "Date")
}

func TestCAL060UnknownWorkspaceTable(t *testing.T) {
	// With the symbols workspace, the Record 32 receiver resolves and warns;
	// the unknown Record 18 receiver stays silent.
	res := processCAL060(t, cal060TableObject, true)
	diags := cal060Diags(res.Diagnostics)
	if len(diags) != 7 {
		t.Fatalf("expected 7 CAL060 diagnostics with workspace symbols, got %d: %+v", len(diags), diags)
	}
	expectCAL060At(t, res, mustLineOf(t, cal060TableObject, `ItemLedgL.CALCFIELDS(Quantity);`),
		"CALCFIELDS", "Quantity", "Item Ledger Entry", "Normal", "Decimal")
	for _, d := range diags {
		if strings.Contains(d.Message, "'Name'") || strings.Contains(d.Message, "'NoSuchField'") {
			t.Errorf("unknown table/field must never warn: %+v", d)
		}
	}
	expectCAL060At(t, res, mustLineOf(t, cal060TableObject, "        CALCFIELDS(Quantity);"),
		"CALCFIELDS", "Quantity", ownTable50060, "Normal", "Decimal")
}

func TestCAL060IgnoredReceivers(t *testing.T) {
	src := `OBJECT Codeunit 50062 CAL060 Ignored Receivers
{
  OBJECT-PROPERTIES
  {
    Date=21.11.26;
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
      SvcL@1000 : DotNet "System.Text.StringBuilder";
      RecRefL@1001 : RecordRef;

    PROCEDURE NonRecord@1;
    BEGIN
      SvcL.CALCFIELDS(Quantity);
      RecRefL.CALCFIELDS(Quantity);
      CALCFIELDS(Quantity);
      SomeObject.SomeField.SETAUTOCALCFIELDS(Comment);
    END;

    BEGIN
    END.
  }
}
`
	res := processCAL060(t, src, false)
	if diags := cal060Diags(res.Diagnostics); len(diags) != 0 {
		t.Errorf("non-Record / unresolvable receivers must never warn, got %+v", diags)
	}
}

func TestCAL060NonIdentArgScopeAndShadowed(t *testing.T) {
	// Exercise non-identifier expressions starting with a real table field name
	// (e.g. Quantity + 1), scope-qualified calls (SomeObj::CALCFIELDS), and
	// locally shadowed CALCFIELDS names inside a Table object.
	src := `OBJECT Table 50064 CAL060 Edge Cases
{
  OBJECT-PROPERTIES
  {
    Date=21.11.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  FIELDS
  {
    { 1   ;   ;No.               ;Code20         }
    { 10  ;   ;Quantity          ;Decimal        }
  }
  KEYS
  {
    {    ;No.                                   ;Clustered=Yes }
  }
  CODE
  {
    PROCEDURE ExprAndScope@1;
    BEGIN
      Rec.CALCFIELDS(Quantity + 1);
      SomeCU::CALCFIELDS(Quantity);
    END;

    PROCEDURE Shadowed@2;
    VAR
      CALCFIELDS@1000 : Boolean;
    BEGIN
      CALCFIELDS(Quantity);
    END;

    BEGIN
    END.
  }
}
`
	res := processCAL060(t, src, false)
	if diags := cal060Diags(res.Diagnostics); len(diags) != 0 {
		t.Errorf("non-identifier field expressions, scope-qualified calls, and shadowed CALCFIELDS must not warn, got %+v", diags)
	}
}

func TestCAL060ConfigDisabled(t *testing.T) {
	cfg := config.Default()
	cfg.SetRuleEnabled(config.RuleCalcFieldsTarget, false)
	ws := objectfile.NewWorkspaceIndex(filepath.Join(repoRoot(t), "testdata", "symbols"), cfg.FileNaming)
	res, err := Process([]byte(cal060TableObject), cfg, ws)
	if err != nil {
		t.Fatalf("Process failed: %v", err)
	}
	if diags := cal060Diags(res.Diagnostics); len(diags) != 0 {
		t.Errorf("disabled CAL060 must not report, got %+v", diags)
	}
}

func TestCAL060DefaultEnabled(t *testing.T) {
	if !config.Default().IsRuleEnabled(config.RuleCalcFieldsTarget) {
		t.Fatal("CAL060 must be enabled by default")
	}
}

func TestCAL060ReadOnly(t *testing.T) {
	res := processCAL060(t, cal060TableObject, true)
	if res.Changed {
		t.Errorf("CAL060 is check-only, res.Changed must be false")
	}
	if !bytes.Equal(res.Output, []byte(cal060TableObject)) {
		t.Errorf("CAL060 must not modify file bytes")
	}
	if !res.HasWarnings() {
		t.Fatal("expected unfixed CAL060 warnings end-to-end")
	}
}

func TestCAL060DiffModes(t *testing.T) {
	filler := strings.Repeat("      CounterL := CounterL + 1;\n", 52)

	base := `OBJECT Codeunit 50063 CAL060 Diff
{
  OBJECT-PROPERTIES
  {
    Date=21.11.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
    OnRun=BEGIN
            ItemLedgL.CALCFIELDS("Entry No.");
          END;
  }
  CODE
  {
    VAR
      ItemLedgL@1000 : Record 32;

    PROCEDURE UntouchedProc@1;
    BEGIN
      ItemLedgL.CALCFIELDS("Item No.");
    END;

    PROCEDURE ChangedSmallProc@2(ValueP@1000 : Integer);
    VAR
      CounterL@1001 : Integer;
    BEGIN
      CounterL := ValueP;
      ItemLedgL.SETAUTOCALCFIELDS("Item No.");
    END;

    PROCEDURE LargeOldProc@3(ValueP@1000 : Integer);
    VAR
      CounterL@1001 : Integer;
    BEGIN
      CounterL := ValueP;
` + filler + `      ItemLedgL.CALCFIELDS("Posting Date");
    END;

    BEGIN
    END.
  }
}
`

	modified := strings.Replace(base, `      CounterL := ValueP;
      ItemLedgL.SETAUTOCALCFIELDS("Item No.");`,
		`      CounterL := ValueP + 1;
      ItemLedgL.SETAUTOCALCFIELDS("Item No.");`, 1)
	modified = strings.Replace(modified, `      ItemLedgL.CALCFIELDS("Posting Date");`,
		`      ItemLedgL.CALCFIELDS("Document No.");
      ItemLedgL.CALCFIELDS("Posting Date");`, 1)

	cfg := cal060Config()
	ws := objectfile.NewWorkspaceIndex(filepath.Join(repoRoot(t), "testdata", "symbols"), cfg.FileNaming)
	res, err := ProcessDiff([]byte(base), []byte(modified), cfg, ws)
	if err != nil {
		t.Fatalf("ProcessDiff failed: %v", err)
	}
	diags := cal060Diags(res.Diagnostics)
	if len(diags) != 2 {
		t.Fatalf("expected 2 CAL060 diagnostics in diff mode, got %d: %+v", len(diags), diags)
	}
	// ModeSkip: untouched procedure and unchanged trigger are not scanned.
	if containsLine(diags, mustLineOf(t, modified, `ItemLedgL.CALCFIELDS("Item No.");`)) {
		t.Errorf("ModeSkip unit (UntouchedProc) must not be reported")
	}
	if containsLine(diags, mustLineOf(t, modified, `ItemLedgL.CALCFIELDS("Entry No.");`)) {
		t.Errorf("ModeSkip trigger must not be reported")
	}
	// ModeFull: the whole changed small procedure is scanned, incl. unchanged lines.
	expectCAL060At(t, res, mustLineOf(t, modified, `ItemLedgL.SETAUTOCALCFIELDS("Item No.");`),
		"SETAUTOCALCFIELDS", "Item No.", "Item Ledger Entry", "Normal", "Code20")
	// ModePartial: only the changed line of the large old procedure is reported.
	expectCAL060At(t, res, mustLineOf(t, modified, `ItemLedgL.CALCFIELDS("Document No.");`),
		"CALCFIELDS", "Document No.", "Item Ledger Entry", "Normal", "Code20")
	if containsLine(diags, mustLineOf(t, modified, `ItemLedgL.CALCFIELDS("Posting Date");`)) {
		t.Errorf("ModePartial must not report the unchanged 'Posting Date' line")
	}
	if res.Changed {
		t.Errorf("CAL060 is check-only, output bytes must not change in diff mode")
	}

	// Full-file mode: everything, including the skipped units, is scanned.
	full := processCAL060(t, base, true)
	if n := len(cal060Diags(full.Diagnostics)); n != 4 {
		t.Errorf("expected 4 CAL060 diagnostics in full-file mode, got %d: %+v", n, cal060Diags(full.Diagnostics))
	}
}
