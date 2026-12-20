package rules

import (
	"path/filepath"
	"strings"
	"testing"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/config"
	"prereviewcal/internal/objectfile"
)

func conflictScope() *localScope {
	return &localScope{vars: map[string]*cal.VarDecl{
		"time":       {Name: "Time", BaseType: "Time"},
		"counter":    {Name: "Counter", BaseType: "Integer"},
		"strsubstno": {Name: "StrSubstNo", BaseType: "Text"},
	}}
}

// Task 1.5 #1: CAL033 must never uppercase declared variables (Time vs TIME()),
// and must never uppercase the left side of ':='.
func TestKeywordCasingDeclaredNameGuard(t *testing.T) {
	scope := conflictScope()
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "declared Time on LHS stays as-is",
			in:   "Time := DT2TIME(ValueP);",
			want: "Time := DT2TIME(ValueP);",
		},
		{
			name: "declared Time as RHS reference stays as-is",
			in:   "MESSAGE('%1', Time);",
			want: "MESSAGE('%1', Time);",
		},
		{
			name: "declared StrSubstNo (builtin name) stays as-is",
			in:   "Counter := StrSubstNo('%1', 1);",
			want: "Counter := StrSubstNo('%1', 1);",
		},
		{
			name: "assignment LHS without scope is not uppercased",
			in:   "time := 5;",
			want: "time := 5;",
		},
		{
			name: "undeclared zero-arg builtin still uppercased",
			in:   "X := today;",
			want: "X := TODAY;",
		},
		{
			name: "undeclared builtin call still uppercased",
			in:   "X := userid;",
			want: "X := USERID;",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, _ := applyKeywordCasing(tc.in, nil, scope, nil, nil)
			if got != tc.want {
				t.Fatalf("applyKeywordCasing():\n got: %q\nwant: %q", got, tc.want)
			}
		})
	}
	// Without scope the declared-var guard must not apply (only the ':=' guard).
	got, _ := applyKeywordCasing("MESSAGE('%1', Time);", nil, nil, nil, nil)
	if got != "MESSAGE('%1', TIME);" {
		t.Errorf("without scope, undeclared Time is still treated as builtin, got %q", got)
	}
}

func processTestObject(t *testing.T, src string) (*Result, string) {
	t.Helper()
	root := repoRoot(t)
	cfg := config.Default()
	ws := objectfile.NewWorkspaceIndex(filepath.Join(root, "testdata", "symbols"), cfg.FileNaming)
	res, err := Process([]byte(src), cfg, ws)
	if err != nil {
		t.Fatalf("Process failed: %v", err)
	}
	return res, string(res.Output)
}

func hasWarningMentioning(diags []Diagnostic, substr string) bool {
	for _, d := range diags {
		if d.Severity == SeverityWarning && strings.Contains(d.Message, substr) {
			return true
		}
	}
	return false
}

// Task 1.5 #2: Return Value named Time collides with TIME() -> renamed TimeL,
// with a warning; the reported bug "Time := DT2TIME(...)" -> "TIME := ..." must not happen.
func TestReturnVarBuiltinConflictRename(t *testing.T) {
	src := `OBJECT Codeunit 50025 Return Conflict
{
  OBJECT-PROPERTIES
  {
    Date=28.11.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE GetValueAsTime@1(Value@1000 : DateTime) Time : Time;
    BEGIN
      Time := DT2TIME(Value);
      MESSAGE('%1', Time);
    END;

    BEGIN
    END.
  }
}
`
	res, out := processTestObject(t, src)

	if !strings.Contains(out, ") TimeL : Time;") {
		t.Errorf("expected Return Value renamed to TimeL (type Time untouched), got:\n%s", out)
	}
	if !strings.Contains(out, "TimeL := DT2TIME(ValueP);") {
		t.Errorf("expected body reference renamed, got:\n%s", out)
	}
	if strings.Contains(out, "TIME :=") {
		t.Errorf("regression: assignment was uppercased to TIME :=\n%s", out)
	}
	if !hasWarningMentioning(res.Diagnostics, "Return Value 'Time'") {
		t.Errorf("expected warning about Return Value rename, got %+v", res.Diagnostics)
	}
}

// Task 1.5 #2: a global variable colliding with a system function is renamed with 'G'
// in the declaration and in all procedure bodies, with a warning.
func TestGlobalBuiltinConflictRename(t *testing.T) {
	src := `OBJECT Codeunit 50026 Global Conflict
{
  OBJECT-PROPERTIES
  {
    Date=28.11.26;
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
      WorkDate@1000 : Date;

    PROCEDURE TouchGlobal@1(ValueP@1000 : Code[10]);
    BEGIN
      IF WorkDate = 0D THEN
        WorkDate := TODAY();
      MESSAGE('%1 %2', WorkDate, ValueP);
    END;

    PROCEDURE ReadGlobal@2();
    BEGIN
      EXIT(WorkDate <> 0D);
    END;

    BEGIN
    END.
  }
}
`
	res, out := processTestObject(t, src)

	if !strings.Contains(out, "WorkDateG@1000 : Date;") {
		t.Errorf("expected global renamed to WorkDateG, got:\n%s", out)
	}
	if strings.Contains(out, "WorkDate ") || strings.Contains(out, "WorkDate;") || strings.Contains(out, "WorkDate =") {
		t.Errorf("expected no old global references left, got:\n%s", out)
	}
	if !strings.Contains(out, "IF WorkDateG = 0D THEN") {
		t.Errorf("expected renamed reference in body 1, got:\n%s", out)
	}
	if !strings.Contains(out, "EXIT(WorkDateG <> 0D);") {
		t.Errorf("expected renamed reference in body 2, got:\n%s", out)
	}
	if !hasWarningMentioning(res.Diagnostics, "renamed global variable 'WorkDate' to 'WorkDateG'") {
		t.Errorf("expected warning about global rename, got %+v", res.Diagnostics)
	}
}

// Task 1.5: when the colliding global is shadowed by a local/param, it must NOT be
// renamed automatically — warning only.
func TestGlobalBuiltinConflictShadowedWarnsOnly(t *testing.T) {
	src := `OBJECT Codeunit 50027 Shadowed Conflict
{
  OBJECT-PROPERTIES
  {
    Date=28.11.26;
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
      WorkDate@1000 : Date;

    PROCEDURE ShadowedByLocal@1();
    VAR
      WorkDate@1000 : Date;
    BEGIN
      WorkDate := TODAY();
    END;

    PROCEDURE ReadGlobal@2();
    BEGIN
      MESSAGE('%1', WorkDate);
    END;

    BEGIN
    END.
  }
}
`
	res, out := processTestObject(t, src)

	if strings.Contains(out, "WorkDateG") {
		t.Errorf("shadowed global must not be auto-renamed, got:\n%s", out)
	}
	if !strings.Contains(out, "WorkDateL@1000 : Date;") {
		t.Errorf("expected shadowing local renamed to WorkDateL by CAL010, got:\n%s", out)
	}
	if !hasWarningMentioning(res.Diagnostics, "shadowed by a procedure or a local/parameter declaration") {
		t.Errorf("expected warning about shadowed global, got %+v", res.Diagnostics)
	}
}

// Task 1.5 #3: when the collision-safe new name for a colliding Return Value is
// already occupied, no rename happens — warning only, and CAL033 must still
// protect the usages from being uppercased.
func TestReturnVarBuiltinConflictCollisionWarnsOnly(t *testing.T) {
	src := `OBJECT Codeunit 50028 Return Collision
{
  OBJECT-PROPERTIES
  {
    Date=28.11.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE GetValueAsTime@1(Value@1000 : DateTime) Time : Time;
    VAR
      TimeL@1001 : Integer;
    BEGIN
      Time := DT2TIME(Value);
      TimeL := 1;
    END;

    BEGIN
    END.
  }
}
`
	res, out := processTestObject(t, src)

	if !strings.Contains(out, "Time : Time;") {
		t.Errorf("Return Value 'Time' must stay (TimeL occupied by local), got:\n%s", out)
	}
	if strings.Contains(out, "TIME :=") {
		t.Errorf("CAL033 must not uppercase declared Return Value, got:\n%s", out)
	}
	if !hasWarningMentioning(res.Diagnostics, "'TimeL' is already in use") {
		t.Errorf("expected collision warning for Return Value rename, got %+v", res.Diagnostics)
	}
	// The local TimeL must remain intact.
	if !strings.Contains(out, "TimeL@1001 : Integer;") || !strings.Contains(out, "TimeL := 1;") {
		t.Errorf("local TimeL must be untouched, got:\n%s", out)
	}
}

func TestProcBuiltinCollisionAndArityDisambiguation(t *testing.T) {
	src := `OBJECT Codeunit 10 Type Helper
{
  OBJECT-PROPERTIES
  {
    Date=10.01.22;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE Evaluate@3(VAR Variable@1000 : Variant;String@1001 : Text;Format@1002 : Text;CultureName@1003 : Text) : Boolean;
    BEGIN
      EXIT(TRUE);
    END;

    LOCAL PROCEDURE TryEvaluateDateTime@41();
    VAR
      EvaluatedTimeL@1008 : Time;
      MyVarL@1009 : Variant;
      DecL@1010 : Decimal;
      TxtL@1011 : Text;
    BEGIN
      IF NOT EVALUATE(
           EvaluatedTimeL,
           STRSUBSTNO(
             '%1:%2:%3.%4',
             1,
             2,
             3,
             4))
      THEN
        EXIT;
      IF NOT evaluate(DecL, TxtL) THEN
        EXIT;
      IF evaluate(MyVarL, TxtL, '', '') THEN
        EXIT;
    END;

    BEGIN
    END.
  }
}
`
	cfg := onlyRuleConfig(config.RuleIdentifierCasing, config.RuleKeywordCasing)
	res, err := Process([]byte(src), cfg, nil)
	if err != nil {
		t.Fatalf("Process: %v", err)
	}
	out := string(res.Output)

	// 2-arg EVALUATE must NOT be renamed to Evaluate; lowercase 2-arg evaluate is uppercased by CAL033.
	if !strings.Contains(out, "IF NOT EVALUATE(\n") {
		t.Fatalf("2-arg EVALUATE must stay uppercase builtin:\n%s", out)
	}
	if !strings.Contains(out, "IF NOT EVALUATE(DecL, TxtL) THEN") {
		t.Fatalf("lowercase 2-arg evaluate must be uppercased as builtin EVALUATE:\n%s", out)
	}
	// 4-arg evaluate matches PROCEDURE Evaluate -> CAL012 adjusts casing to Evaluate.
	if !strings.Contains(out, "IF Evaluate(MyVarL, TxtL, '', '') THEN") {
		t.Fatalf("4-arg evaluate must be adjusted to Evaluate by CAL012:\n%s", out)
	}

	// Procedure declaration line (line 12) must emit a CAL012 warning about colliding with EVALUATE,
	// and must NOT emit CAL012 casing diagnostics on the 2-arg EVALUATE calls.
	var procWarn, casingFix int
	for _, d := range res.Diagnostics {
		if d.Rule != config.RuleIdentifierCasing {
			continue
		}
		if d.Severity == SeverityWarning && !d.Fixed && strings.Contains(d.Message, "procedure 'Evaluate' collides with system function 'EVALUATE'") {
			procWarn++
			if d.Line != 12 {
				t.Errorf("proc collision warning line = %d, want 12", d.Line)
			}
			if !d.HasRange() || src[d.Start:d.End] != "Evaluate" {
				t.Errorf("proc collision warning span = [%d,%d) (%q), want Evaluate", d.Start, d.End, src[d.Start:d.End])
			}
		} else if d.Fixed && strings.Contains(d.Message, "'evaluate' -> 'Evaluate'") {
			casingFix++
		} else {
			t.Errorf("unexpected CAL012 diagnostic: %+v", d)
		}
	}
	if procWarn != 1 {
		t.Fatalf("proc collision warnings = %d, want 1; diags=%+v", procWarn, res.Diagnostics)
	}
	if casingFix != 1 {
		t.Fatalf("CAL012 casing fixes = %d, want 1 (only the 4-arg call); diags=%+v", casingFix, res.Diagnostics)
	}

	// ModeAnalyze parity: exact same warning on line 12 and 1 casing diagnostic on the 4-arg call.
	analyzeRes, err := ProcessWithOptions([]byte(src), cfg, nil, ProcessOptions{Mode: ModeAnalyze})
	if err != nil {
		t.Fatalf("ProcessWithOptions(ModeAnalyze): %v", err)
	}
	var aWarn, aCasing int
	for _, d := range analyzeRes.Diagnostics {
		if d.Rule != config.RuleIdentifierCasing {
			continue
		}
		if d.Severity == SeverityWarning && !d.Fixed && strings.Contains(d.Message, "procedure 'Evaluate' collides with system function 'EVALUATE'") {
			aWarn++
		} else if strings.Contains(d.Message, "'evaluate' -> 'Evaluate'") {
			aCasing++
		} else {
			t.Errorf("unexpected ModeAnalyze CAL012 diagnostic: %+v", d)
		}
	}
	if aWarn != 1 || aCasing != 1 {
		t.Fatalf("ModeAnalyze CAL012 counts = (warn=%d, casing=%d), want (1, 1); diags=%+v", aWarn, aCasing, analyzeRes.Diagnostics)
	}
}

func TestProcBuiltinCollisionTypeAndVarDisambiguation(t *testing.T) {
	src := `OBJECT Codeunit 50311 Type Disambiguation
{
  OBJECT-PROPERTIES
  {
    Date=10.01.22;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE Evaluate@1(A@1000 : Integer;B@1001 : Integer) : Boolean;
    BEGIN
      EXIT(A = B);
    END;

    PROCEDURE Format@2(VAR X@1000 : Integer;Y@1001 : Text) : Text;
    BEGIN
      EXIT(Y);
    END;

    LOCAL PROCEDURE Run@3(Format@1000 : Text);
    VAR
      MyDateL@1001 : Date;
      IntAL@1002 : Integer;
      IntBL@1003 : Integer;
      TxtL@1004 : Text;
    BEGIN
      IF EVALUATE(MyDateL, '01.01.26') THEN
        EXIT;
      IF evaluate(IntAL, IntBL) THEN
        EXIT;
      TxtL := FORMAT(123, 'a');
      TxtL := format(IntAL, Format);
      TxtL := FORMAT(IntAL);
    END;

    BEGIN
    END.
  }
}
`
	cfg := onlyRuleConfig(config.RuleIdentifierCasing)
	res, err := Process([]byte(src), cfg, nil)
	if err != nil {
		t.Fatalf("Process: %v", err)
	}
	out := string(res.Output)

	// Incompatible argument types (Date/Text vs Integer/Integer) -> stays EVALUATE.
	if !strings.Contains(out, "IF EVALUATE(MyDateL, '01.01.26') THEN") {
		t.Fatalf("type-mismatched EVALUATE must stay untouched:\n%s", out)
	}
	// Compatible types (Integer, Integer) -> adjusted to Evaluate.
	if !strings.Contains(out, "IF Evaluate(IntAL, IntBL) THEN") {
		t.Fatalf("type-matched evaluate must be adjusted to Evaluate:\n%s", out)
	}
	// Literal 123 passed to VAR X -> cannot match PROCEDURE Format -> stays FORMAT.
	if !strings.Contains(out, "TxtL := FORMAT(123, 'a');") {
		t.Fatalf("VAR-incompatible FORMAT(123, 'a') must stay untouched:\n%s", out)
	}
	// Assignable IntAL + Text Format param -> matches PROCEDURE Format -> adjusted to Format.
	if !strings.Contains(out, "TxtL := Format(IntAL, Format);") {
		t.Fatalf("VAR-compatible format(IntAL, Format) must be adjusted to Format:\n%s", out)
	}
	// Parameter Format : Text must NOT cause 1-arg builtin FORMAT(IntAL) to be renamed to Format(IntAL).
	if !strings.Contains(out, "TxtL := FORMAT(IntAL);") {
		t.Fatalf("1-arg builtin FORMAT(IntAL) must not be lowercased by parameter Format:\n%s", out)
	}
}
