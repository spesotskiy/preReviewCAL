package rules

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/objectfile"
)

func cal062Config() *config.Config {
	cfg := config.AllDisabled()
	cfg.SetRuleEnabled(config.RuleFlowFilterAssign, true)
	return cfg
}

func processCAL062Only(t *testing.T, src string, ws *objectfile.WorkspaceIndex) *Result {
	t.Helper()
	res, err := Process([]byte(src), cal062Config(), ws)
	if err != nil {
		t.Fatalf("Process failed: %v", err)
	}
	return res
}

func cal062SymbolsWS(t *testing.T) *objectfile.WorkspaceIndex {
	t.Helper()
	return objectfile.NewWorkspaceIndex(filepath.Join(repoRoot(t), "testdata", "symbols"), cal062Config().FileNaming)
}

func cal062Diags(diags []Diagnostic) []Diagnostic {
	var out []Diagnostic
	for _, d := range diags {
		if d.Rule == config.RuleFlowFilterAssign {
			out = append(out, d)
		}
	}
	return out
}

func cal062Message(field, table string) string {
	return fmt.Sprintf("do not assign directly to FlowFilter field '%s' on table '%s'; use SETRANGE or SETFILTER instead (LC0074)", field, table)
}

func expectCAL062At(t *testing.T, res *Result, line int, field, table string) {
	t.Helper()
	want := cal062Message(field, table)
	for _, d := range cal062Diags(res.Diagnostics) {
		if d.Line == line && d.Message == want {
			if d.Severity != SeverityWarning || d.Fixed {
				t.Errorf("diagnostic at line %d must be SeverityWarning with Fixed=false, got %+v", line, d)
			}
			return
		}
	}
	t.Errorf("expected CAL062 warning %q at line %d, got %+v", want, line, cal062Diags(res.Diagnostics))
}

func noCAL062At(t *testing.T, res *Result, src, needle string) {
	t.Helper()
	line := mustLineOf(t, src, needle)
	if containsLine(cal062Diags(res.Diagnostics), line) {
		t.Errorf("CAL062 must not report at line %d (%q)", line, needle)
	}
}

type cal062NoWarn struct {
	src    string
	needle string
}

// ---------------------------------------------------------------------------
// Qualified writes through Record variables (schema from --symbols-dir).
// ---------------------------------------------------------------------------

const cal062CodeunitObject = `OBJECT Codeunit 50962 CAL062 Qualified Writes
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
      LedgerL@1000 : Record 50990;
      UnknownL@1001 : Record 99999;
      DateL@1002 : Date;
      TextL@1003 : Code[20];

    PROCEDURE Writes@1(D1@1004 : Date; D2@1005 : Date);
    BEGIN
      LedgerL."Date Filter" := TODAY();
      LedgerL."Global Dim 1 Filter" += 'A';
      LedgerL.VALIDATE("Date Filter", D1);
      LedgerL.VALIDATE(11, D2);
      UnknownL."Date Filter" := TODAY();
      LedgerL."Item No." := 'X';
      LedgerL.Amount := 5;
      LedgerL.SETRANGE("Date Filter", D1, D2);
      LedgerL.SETFILTER("Date Filter", '..%1', D2);
      DateL := LedgerL."Date Filter";
      TextL := LedgerL.GETFILTER("Global Dim 1 Filter");
      Rec."Date Filter" := TODAY();
    END;

    BEGIN
    END.
  }
}
`

func TestCAL062QualifiedAssignAndValidate(t *testing.T) {
	res := processCAL062Only(t, cal062CodeunitObject, cal062SymbolsWS(t))
	diags := cal062Diags(res.Diagnostics)
	if len(diags) != 4 {
		t.Fatalf("expected 4 CAL062 diagnostics, got %+v", diags)
	}
	expectCAL062At(t, res, mustLineOf(t, cal062CodeunitObject, `LedgerL."Date Filter" := TODAY();`), "Date Filter", "CAL062 FlowFilter Base")
	expectCAL062At(t, res, mustLineOf(t, cal062CodeunitObject, `LedgerL."Global Dim 1 Filter" += 'A';`), "Global Dim 1 Filter", "CAL062 FlowFilter Base")
	expectCAL062At(t, res, mustLineOf(t, cal062CodeunitObject, `LedgerL.VALIDATE("Date Filter", D1);`), "Date Filter", "CAL062 FlowFilter Base")
	expectCAL062At(t, res, mustLineOf(t, cal062CodeunitObject, `LedgerL.VALIDATE(11, D2);`), "Date Filter", "CAL062 FlowFilter Base")

	for _, neg := range []cal062NoWarn{
		{cal062CodeunitObject, `UnknownL."Date Filter" := TODAY();`},                 // unknown table schema
		{cal062CodeunitObject, `LedgerL."Item No." := 'X';`},                         // Normal field
		{cal062CodeunitObject, `LedgerL.Amount := 5;`},                               // FlowField
		{cal062CodeunitObject, `LedgerL.SETRANGE("Date Filter", D1, D2);`},           // the right way
		{cal062CodeunitObject, `LedgerL.SETFILTER("Date Filter", '..%1', D2);`},      // the right way
		{cal062CodeunitObject, `DateL := LedgerL."Date Filter";`},                    // reading
		{cal062CodeunitObject, `TextL := LedgerL.GETFILTER("Global Dim 1 Filter");`}, // reading
		{cal062CodeunitObject, `Rec."Date Filter" := TODAY();`},                      // codeunit has no own Rec
	} {
		noCAL062At(t, res, neg.src, neg.needle)
	}
	if res.Changed {
		t.Errorf("CAL062 is check-only, output bytes must not change")
	}
}

// ---------------------------------------------------------------------------
// Unqualified writes in a Table object (own schema, works even ws == nil).
// ---------------------------------------------------------------------------

const cal062TableObject = `OBJECT Table 50963 CAL062 Own Filters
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
               "Date Filter" := TODAY();
             END;

  }
  FIELDS
  {
    { 1   ;   ;PK                  ;Code20         }
    { 11  ;   ;Date Filter         ;Date           ;FieldClass=FlowFilter }
    { 12  ;   ;DummyFilter         ;Code20         ;FieldClass=FlowFilter }
    { 20  ;   ;Amount              ;Decimal        ;FieldClass=FlowField;SumByField=PK }
    { 21  ;   ;Normal Text         ;Text30         ;OnValidate=BEGIN
                                                    DummyFilter := 'Y';
                                                  END; }
  }
  KEYS
  {
    {    ;PK                                      ;Clustered=Yes }
  }
  CODE
  {
    VAR
      OtherL@1000 : Record 32;

    PROCEDURE Writes@1(DateP@1000 : Date);
    VAR
      DateL@1001 : Date;
      TextL@1002 : Code[20];
    BEGIN
      "Date Filter" := DateP;
      DummyFilter := 'X';
      VALIDATE("Date Filter", DateP);
      Rec."Date Filter" := TODAY();
      WITH Rec DO BEGIN
        "Date Filter" := DateP;
        VALIDATE("Date Filter", DateP);
      END;
      DateL := "Date Filter";
      TextL := GETFILTER("Date Filter");
      "Normal Text" := 'hello';
      Amount := 5;
      OtherL."Posting Date" := TODAY();
    END;

    PROCEDURE ShadowedLocal@2(DateP@1000 : Date);
    VAR
      DummyFilter@1001 : Code[20];
    BEGIN
      DummyFilter := 'not a field write';
    END;

    PROCEDURE WithBlocks@3(DateP@1000 : Date);
    BEGIN
      WITH OtherL DO
      BEGIN
        "Date Filter" := DateP; // other assignment
        VALIDATE("Date Filter", DateP); // other validation
      END;
    END;

    BEGIN
    END.
  }
}
`

func testCAL062TableUnqualified(t *testing.T, ws *objectfile.WorkspaceIndex) {
	t.Helper()
	res := processCAL062Only(t, cal062TableObject, ws)
	diags := cal062Diags(res.Diagnostics)
	if len(diags) != 8 {
		t.Fatalf("expected 8 CAL062 diagnostics, got %+v", diags)
	}
	expectCAL062At(t, res, mustLineOf(t, cal062TableObject, `               "Date Filter" := TODAY();`), "Date Filter", "CAL062 Own Filters")
	expectCAL062At(t, res, mustLineOf(t, cal062TableObject, `DummyFilter := 'Y';`), "DummyFilter", "CAL062 Own Filters")
	expectCAL062At(t, res, mustLineOf(t, cal062TableObject, `      "Date Filter" := DateP;`), "Date Filter", "CAL062 Own Filters")
	expectCAL062At(t, res, mustLineOf(t, cal062TableObject, `      DummyFilter := 'X';`), "DummyFilter", "CAL062 Own Filters")
	expectCAL062At(t, res, mustLineOf(t, cal062TableObject, `VALIDATE("Date Filter", DateP);`), "Date Filter", "CAL062 Own Filters")
	expectCAL062At(t, res, mustLineOf(t, cal062TableObject, `Rec."Date Filter" := TODAY();`), "Date Filter", "CAL062 Own Filters")
	expectCAL062At(t, res, mustLineOf(t, cal062TableObject, `        "Date Filter" := DateP;`), "Date Filter", "CAL062 Own Filters")
	expectCAL062At(t, res, mustLineOf(t, cal062TableObject, `        VALIDATE("Date Filter", DateP);`), "Date Filter", "CAL062 Own Filters")

	for _, neg := range []cal062NoWarn{
		{cal062TableObject, `DateL := "Date Filter";`},             // reading
		{cal062TableObject, `TextL := GETFILTER("Date Filter");`},  // reading
		{cal062TableObject, `"Normal Text" := 'hello';`},           // Normal field
		{cal062TableObject, `Amount := 5;`},                        // FlowField
		{cal062TableObject, `OtherL."Posting Date" := TODAY();`},   // Normal field on other table
		{cal062TableObject, `DummyFilter := 'not a field write';`}, // shadowed by local variable
		{cal062TableObject, `// other assignment`},                 // not a FlowFilter on OtherL
		{cal062TableObject, `// other validation`},
	} {
		noCAL062At(t, res, neg.src, neg.needle)
	}
	if res.Changed {
		t.Errorf("CAL062 is check-only, output bytes must not change")
	}
}

func TestCAL062UnqualifiedInTable(t *testing.T) {
	testCAL062TableUnqualified(t, cal062SymbolsWS(t))
}

func TestCAL062UnqualifiedInTableNilWorkspace(t *testing.T) {
	// The Table resolves its own field schema even without a workspace index.
	testCAL062TableUnqualified(t, nil)
}

// ---------------------------------------------------------------------------
// Config / defaults.
// ---------------------------------------------------------------------------

func TestCAL062ConfigDisabled(t *testing.T) {
	cfg := config.Default()
	cfg.SetRuleEnabled(config.RuleFlowFilterAssign, false)
	res, err := Process([]byte(cal062CodeunitObject), cfg, cal062SymbolsWS(t))
	if err != nil {
		t.Fatalf("Process failed: %v", err)
	}
	if diags := cal062Diags(res.Diagnostics); len(diags) != 0 {
		t.Errorf("disabled CAL062 must not report, got %+v", diags)
	}

	if !config.Default().IsRuleEnabled(config.RuleFlowFilterAssign) {
		t.Errorf("CAL062 must be enabled by default")
	}
	off, err := config.Parse([]byte(`{"rules":{"CAL062":{"enabled":false}}}`))
	if err != nil {
		t.Fatalf("config.Parse failed: %v", err)
	}
	if off.IsRuleEnabled(config.RuleFlowFilterAssign) {
		t.Errorf("CAL062 must be disable-able through JSON config")
	}
	allOff := config.AllDisabled()
	if allOff.IsRuleEnabled(config.RuleFlowFilterAssign) {
		t.Errorf("AllDisabled must disable CAL062")
	}
	found := false
	for _, c := range config.AllRuleCodes {
		if c == config.RuleFlowFilterAssign {
			found = true
		}
	}
	if !found {
		t.Errorf("CAL062 missing from AllRuleCodes")
	}
}

// ---------------------------------------------------------------------------
// Diff modes: ModeSkip / ModePartial / ModeFull scoping.
// ---------------------------------------------------------------------------

func TestCAL062DiffModes(t *testing.T) {
	filler := strings.Repeat("      CounterL := CounterL + 1;\n", 52)

	base := `OBJECT Codeunit 50964 CAL062 Diff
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
    OnRun=BEGIN
            LedgerL.VALIDATE("Date Filter", TODAY());
          END;

  }
  CODE
  {
    VAR
      LedgerL@1000 : Record 50990;

    PROCEDURE UntouchedProc@1;
    BEGIN
      LedgerL."Date Filter" := TODAY();
    END;

    PROCEDURE ChangedSmallProc@2(DateP@1000 : Date);
    VAR
      CounterL@1001 : Integer;
    BEGIN
      CounterL := 0;
      LedgerL."Global Dim 1 Filter" := 'X';
    END;

    PROCEDURE LargeOldProc@3(DateP@1000 : Date);
    VAR
      CounterL@1002 : Integer;
    BEGIN
      CounterL := 0;
` + filler + `      LedgerL.VALIDATE("Date Filter", DateP);
    END;

    BEGIN
    END.
  }
}
`

	modified := strings.Replace(base, `      CounterL := 0;
      LedgerL."Global Dim 1 Filter" := 'X';`,
		`      CounterL := 0 + 1;
      LedgerL."Global Dim 1 Filter" := 'X';`, 1)
	modified = strings.Replace(modified, `      LedgerL.VALIDATE("Date Filter", DateP);`,
		`      LedgerL."Date Filter" := DateP;
      LedgerL.VALIDATE("Date Filter", DateP);`, 1)

	cfg := cal062Config()
	ws := cal062SymbolsWS(t)
	res, err := ProcessDiff([]byte(base), []byte(modified), cfg, ws)
	if err != nil {
		t.Fatalf("ProcessDiff failed: %v", err)
	}

	diags := cal062Diags(res.Diagnostics)
	if len(diags) != 2 {
		t.Fatalf("expected 2 CAL062 diagnostics in diff mode, got %+v", diags)
	}
	// ModeSkip: untouched trigger and untouched procedure are not scanned.
	if containsLine(diags, mustLineOf(t, modified, `LedgerL.VALIDATE("Date Filter", TODAY());`)) {
		t.Errorf("ModeSkip trigger must not be reported")
	}
	if containsLine(diags, mustLineOf(t, modified, `      LedgerL."Date Filter" := TODAY();`)) {
		t.Errorf("ModeSkip unit (UntouchedProc) must not be reported")
	}
	// ModeFull: the whole changed small procedure is scanned, incl. unchanged lines.
	expectCAL062At(t, res, mustLineOf(t, modified, `LedgerL."Global Dim 1 Filter" := 'X';`), "Global Dim 1 Filter", "CAL062 FlowFilter Base")
	// ModePartial: only the newly added large-proc line is reported; the
	// untouched VALIDATE line is not.
	expectCAL062At(t, res, mustLineOf(t, modified, `LedgerL."Date Filter" := DateP;`), "Date Filter", "CAL062 FlowFilter Base")
	if containsLine(diags, mustLineOf(t, modified, `LedgerL.VALIDATE("Date Filter", DateP);`)) {
		t.Errorf("ModePartial must not report unchanged VALIDATE line")
	}
	if res.Changed {
		t.Errorf("CAL062 is check-only, output bytes must not change in diff mode")
	}

	// Full-file mode: every unit, including the diff-skipped ones, is scanned.
	fullRes := processCAL062Only(t, base, ws)
	if n := len(cal062Diags(fullRes.Diagnostics)); n != 4 {
		t.Errorf("expected 4 CAL062 diagnostics in full-file mode, got %d: %+v", n, cal062Diags(fullRes.Diagnostics))
	}
}
