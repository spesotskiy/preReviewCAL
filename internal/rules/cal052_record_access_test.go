package rules

import (
	"path/filepath"
	"strings"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/objectfile"
)

func cal052CodeunitSrc(procs string) string {
	return "OBJECT Codeunit 50552 CAL052 Fixture\n" +
		"{\n  OBJECT-PROPERTIES\n  {\n    Date=01.12.26;\n  }\n  PROPERTIES\n  {\n  }\n  CODE\n  {\n" +
		procs + "    BEGIN\n    END.\n  }\n}\n"
}

func cal052Run(t *testing.T, src string) []Diagnostic {
	t.Helper()
	obj, err := objectfile.Parse([]byte(src))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	return analyzeRecordBodies(obj, nil, diffscope.FullFileScope()).check(checkRecordAccessUnit)
}

func cal052With(diags []Diagnostic, substr string) []Diagnostic {
	var out []Diagnostic
	for _, d := range diags {
		if d.Rule == config.RuleRecordAccess && strings.Contains(d.Message, substr) {
			out = append(out, d)
		}
	}
	return out
}

func cal052Count(t *testing.T, diags []Diagnostic, substr string) int {
	t.Helper()
	return len(cal052With(diags, substr))
}

func cal052AssertNone(t *testing.T, diags []Diagnostic, name string) {
	t.Helper()
	if len(diags) != 0 {
		t.Fatalf("%s: expected no CAL052 diagnostics, got %+v", name, diags)
	}
}

// ---------------------------------------------------------------------------
// AA0181: FINDSET / FIND('-') / FIND('+') without NEXT
// ---------------------------------------------------------------------------

func TestCAL052AA0181FINDSETWithoutNext(t *testing.T) {
	src := cal052CodeunitSrc(`    PROCEDURE A@1();
    VAR
      ItemL@1000 : Record 32;
    BEGIN
      ItemL.SETRANGE("Item No.", 'A');
      IF ItemL.FINDSET() THEN
        MESSAGE('%1', ItemL."No.");
    END;

`)
	diags := cal052Run(t, src)
	if n := cal052Count(t, diags, "FINDSET() on 'ItemL' is called without NEXT()"); n != 1 {
		t.Fatalf("expected 1 AA0181 warning, got %d: %+v", n, diags)
	}
	if n := cal052Count(t, diags, "AA0181"); n != 1 {
		t.Fatalf("expected exactly one AA0181-tagged diagnostic, got %d: %+v", n, diags)
	}
	for _, d := range cal052With(diags, "AA0181") {
		if d.Fixed || d.Severity != SeverityWarning {
			t.Errorf("CAL052 must be check-only warning: %+v", d)
		}
		if d.Line <= 0 {
			t.Errorf("bad line number: %+v", d)
		}
	}
}

func TestCAL052AA0181FINDPlusMinus(t *testing.T) {
	src := cal052CodeunitSrc(`    PROCEDURE A@1();
    VAR
      ItemL@1000 : Record 32;
      TotalL@1001 : Decimal;
    BEGIN
      IF ItemL.FIND('-') THEN
        TotalL := ItemL.Quantity;
      IF ItemL.FIND('+') THEN
        TotalL := ItemL."Remaining Quantity";
      ItemL.FIND('=');
    END;

`)
	diags := cal052Run(t, src)
	if n := cal052Count(t, diags, "FIND('-') on 'ItemL' is called without NEXT()"); n != 1 {
		t.Errorf("FIND('-') AA0181: got %d, diags %+v", n, diags)
	}
	if n := cal052Count(t, diags, "FIND('+') on 'ItemL' is called without NEXT()"); n != 1 {
		t.Errorf("FIND('+') AA0181: got %d, diags %+v", n, diags)
	}
	if n := cal052Count(t, diags, "FIND('=')"); n != 0 {
		t.Errorf("FIND('=') must not be an AA0181 target, got %d", n)
	}
}

func TestCAL052AA0181Negatives(t *testing.T) {
	// FINDSET + NEXT loop.
	src := cal052CodeunitSrc(`    PROCEDURE A@1();
    VAR
      ItemL@1000 : Record 32;
      TotalL@1001 : Decimal;
    BEGIN
      IF ItemL.FINDSET() THEN
        REPEAT
          TotalL += ItemL.Quantity;
        UNTIL ItemL.NEXT() = 0;
    END;

`)
	if diags := cal052Run(t, src); len(diags) != 0 {
		t.Fatalf("FINDSET+NEXT must not warn: %+v", diags)
	}

	// VAR parameter record: the callee may iterate it.
	src = cal052CodeunitSrc(`    PROCEDURE A@1(VAR RecL@1000 : Record 32);
    BEGIN
      IF RecL.FINDSET() THEN
        MESSAGE('x');
    END;

`)
	if diags := cal052Run(t, src); len(diags) != 0 {
		t.Fatalf("FINDSET on VAR param must not warn: %+v", diags)
	}

	// Record passed to another procedure.
	src = cal052CodeunitSrc(`    PROCEDURE A@1();
    VAR
      ItemL@1000 : Record 32;
    BEGIN
      IF ItemL.FINDSET() THEN
        IterateL(ItemL);
    END;

`)
	if diags := cal052Run(t, src); len(diags) != 0 {
		t.Fatalf("FINDSET on record passed to a helper must not warn: %+v", diags)
	}

	// GET + FINDSET + NEXT: the FINDSET anchors the iteration.
	src = cal052CodeunitSrc(`    PROCEDURE A@1();
    VAR
      ItemL@1000 : Record 32;
      TotalL@1001 : Decimal;
    BEGIN
      IF ItemL.GET('A') THEN
        TotalL := ItemL.Quantity;
      ItemL.RESET();
      IF ItemL.FINDSET() THEN
        REPEAT
          TotalL += ItemL.Quantity;
        UNTIL ItemL.NEXT() = 0;
    END;

`)
	if diags := cal052Run(t, src); len(diags) != 0 {
		t.Fatalf("GET then RESET+FINDSET+NEXT must not warn: %+v", diags)
	}
}

// ---------------------------------------------------------------------------
// AA0233: GET / FINDFIRST / FINDLAST used with NEXT
// ---------------------------------------------------------------------------

func TestCAL052AA0233FindFirstRepeatUntilNext(t *testing.T) {
	src := cal052CodeunitSrc(`    PROCEDURE A@1();
    VAR
      ItemL@1000 : Record 32;
      TotalL@1001 : Decimal;
    BEGIN
      IF ItemL.FINDFIRST() THEN
        REPEAT
          TotalL += ItemL.Quantity;
        UNTIL ItemL.NEXT() = 0;
    END;

`)
	diags := cal052Run(t, src)
	if n := cal052Count(t, diags, "FINDFIRST() on 'ItemL' should not be used with NEXT()"); n != 1 {
		t.Fatalf("expected 1 AA0233 warning, got %d: %+v", n, diags)
	}
	if n := cal052Count(t, diags, "LC0081"); n != 0 {
		t.Fatalf("record iterated via NEXT: no LC0081 expected, got %+v", diags)
	}
}

func TestCAL052AA0233WhileNextAndGet(t *testing.T) {
	src := cal052CodeunitSrc(`    PROCEDURE A@1();
    VAR
      ItemL@1000 : Record 32;
      TotalL@1001 : Decimal;
    BEGIN
      IF ItemL.GET('A') THEN
        WHILE ItemL.NEXT() <> 0 DO
          TotalL += ItemL.Quantity;
      IF ItemL.FINDLAST() THEN
        REPEAT
          TotalL += ItemL.Quantity;
        UNTIL ItemL.NEXT() = 0;
    END;

`)
	diags := cal052Run(t, src)
	if n := cal052Count(t, diags, "GET() on 'ItemL' should not be used with NEXT()"); n != 1 {
		t.Errorf("GET+NEXT AA0233: got %d, diags %+v", n, diags)
	}
	if n := cal052Count(t, diags, "FINDLAST() on 'ItemL' should not be used with NEXT()"); n != 1 {
		t.Errorf("FINDLAST+NEXT AA0233: got %d, diags %+v", n, diags)
	}
}

func TestCAL052AA0233WarnsOncePerPositioning(t *testing.T) {
	src := cal052CodeunitSrc(`    PROCEDURE A@1();
    VAR
      ItemL@1000 : Record 32;
      TotalL@1001 : Decimal;
    BEGIN
      IF ItemL.FINDFIRST() THEN BEGIN
        REPEAT
          TotalL += ItemL.Quantity;
        UNTIL ItemL.NEXT() = 0;
        IF ItemL.NEXT() = 0 THEN
          MESSAGE('done');
      END;
    END;

`)
	if n := cal052Count(t, cal052Run(t, src), "AA0233"); n != 1 {
		t.Fatalf("one warning per positioning call expected, got %d", n)
	}
}

func TestCAL052AA0233ResetClearsPositioning(t *testing.T) {
	// GET then RESET then NEXT without a new positioning call: no anchor to blame.
	src := cal052CodeunitSrc(`    PROCEDURE A@1();
    VAR
      ItemL@1000 : Record 32;
      TotalL@1001 : Decimal;
    BEGIN
      IF ItemL.GET('A') THEN
        TotalL := ItemL.Quantity;
      ItemL.RESET();
      IF ItemL.NEXT() = 0 THEN
        MESSAGE('none');
    END;

`)
	if n := cal052Count(t, cal052Run(t, src), "AA0233"); n != 0 {
		t.Fatalf("RESET must clear the positioning anchor: %+v", cal052Run(t, src))
	}
}

// ---------------------------------------------------------------------------
// LC0081 case a: COUNT compared with 0
// ---------------------------------------------------------------------------

func TestCAL052LC0081CountZero(t *testing.T) {
	src := cal052CodeunitSrc(`    PROCEDURE A@1();
    VAR
      ItemL@1000 : Record 32;
    BEGIN
      IF ItemL.COUNT() = 0 THEN
        MESSAGE('none');
      IF ItemL.COUNT() <> 0 THEN
        MESSAGE('some');
      IF ItemL.COUNT() > 0 THEN
        MESSAGE('positive');
      IF 0 = ItemL.COUNT() THEN
        MESSAGE('rev-eq');
      IF 0 <> ItemL.COUNT() THEN
        MESSAGE('rev-ne');
      IF 0 < ItemL.COUNT() THEN
        MESSAGE('rev-lt');
      IF ItemL.COUNT = 0 THEN
        MESSAGE('no-parens');
    END;

`)
	diags := cal052Run(t, src)
	if n := cal052Count(t, diags, "use ISEMPTY() instead of COUNT() to check record existence on 'ItemL'"); n != 7 {
		t.Fatalf("expected 7 LC0081 COUNT warnings, got %d: %+v", n, diags)
	}
}

func TestCAL052LC0081CountNegatives(t *testing.T) {
	// COUNT assigned / compared to non-zero; non-Record receivers.
	src := cal052CodeunitSrc(`    PROCEDURE A@1();
    VAR
      ItemL@1000 : Record 32;
      QtyL@1001 : Integer;
      HelperCU@1002 : Codeunit 50553;
    BEGIN
      QtyL := ItemL.COUNT();
      IF ItemL.COUNT() = 5 THEN
        MESSAGE('five');
      IF HelperCU.Count() = 0 THEN
        MESSAGE('codeunit count is not a record');
      IF ItemL.ISEMPTY() THEN
        MESSAGE('ok');
    END;

`)
	if diags := cal052Run(t, src); len(diags) != 0 {
		t.Fatalf("COUNT negatives must not warn: %+v", diags)
	}
}

func TestCAL052LC0081CountUnqualifiedRec(t *testing.T) {
	src := `OBJECT Table 50554 CAL052 Count Rec
{
  OBJECT-PROPERTIES
  {
    Date=01.12.26;
  }
  PROPERTIES
  {
    OnRun=BEGIN
            IF COUNT() = 0 THEN
              MESSAGE('empty');
            IF xRec.COUNT() > 0 THEN
              MESSAGE('old');
          END;
  }
  FIELDS
  {
    { 1   ;   ;No.               ;Code10         }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`
	diags := cal052Run(t, src)
	if n := cal052Count(t, diags, "record existence on 'Rec'"); n != 1 {
		t.Errorf("unqualified COUNT(): got %d, diags %+v", n, diags)
	}
	if n := cal052Count(t, diags, "record existence on 'xRec'"); n != 1 {
		t.Errorf("xRec.COUNT(): got %d, diags %+v", n, diags)
	}
}

// ---------------------------------------------------------------------------
// LC0081 case b: positioning call with unused record
// ---------------------------------------------------------------------------

func TestCAL052LC0081UnusedFindFirst(t *testing.T) {
	src := cal052CodeunitSrc(`    PROCEDURE A@1();
    VAR
      ItemL@1000 : Record 32;
      FlagL@1001 : Boolean;
    BEGIN
      ItemL.SETRANGE("Item No.", 'A');
      IF ItemL.FINDFIRST() THEN
        MESSAGE('Found');
      FlagL := ItemL.FINDLAST();
      IF NOT ItemL.FIND('-') THEN
        MESSAGE('none');
    END;

`)
	diags := cal052Run(t, src)
	if n := cal052Count(t, diags, "use ItemL.ISEMPTY() instead of ItemL.FINDFIRST()"); n != 1 {
		t.Errorf("FINDFIRST unused: got %d, diags %+v", n, diags)
	}
	if n := cal052Count(t, diags, "use ItemL.ISEMPTY() instead of ItemL.FINDLAST()"); n != 1 {
		t.Errorf("FINDLAST assignment context: got %d, diags %+v", n, diags)
	}
	// FIND('-') line: LC0081 fires and AA0181 must NOT double-warn it.
	if n := cal052Count(t, diags, "use ItemL.ISEMPTY() instead of ItemL.FIND()"); n != 1 {
		t.Errorf("FIND('-') unused: got %d, diags %+v", n, diags)
	}
	if n := cal052Count(t, diags, "AA0181"); n != 0 {
		t.Fatalf("AA0181 must not double-warn the LC0081 FIND line: %+v", diags)
	}
	if n := cal052Count(t, diags, "LC0081"); n != 3 {
		t.Fatalf("expected exactly 3 LC0081 warnings, got %d: %+v", n, diags)
	}
}

func TestCAL052LC0081ExitContext(t *testing.T) {
	src := cal052CodeunitSrc(`    PROCEDURE A@1() Found : Boolean;
    VAR
      ItemL@1000 : Record 32;
    BEGIN
      EXIT(ItemL.FINDFIRST());
    END;

`)
	if n := cal052Count(t, cal052Run(t, src), "use ItemL.ISEMPTY() instead of ItemL.FINDFIRST()"); n != 1 {
		t.Fatalf("EXIT(Recv.FINDFIRST()) must warn, got %+v", cal052Run(t, src))
	}
}

func TestCAL052LC0081UnusedNegatives(t *testing.T) {
	// Field read after FINDFIRST (git workflow NewHelper shape).
	src := cal052CodeunitSrc(`    PROCEDURE A@1(ItemNoP@1000 : Code[20]);
    VAR
      LedgL@1001 : Record 32;
    BEGIN
      LedgL.SETRANGE("Item No.", ItemNoP);
      IF LedgL.FINDFIRST() THEN
        MESSAGE('%1', LedgL.Quantity);
    END;

`)
	if diags := cal052Run(t, src); len(diags) != 0 {
		t.Fatalf("FINDFIRST + field read must not warn: %+v", diags)
	}

	// Record passed to a helper procedure.
	src = cal052CodeunitSrc(`    PROCEDURE A@1();
    VAR
      ItemL@1000 : Record 32;
    BEGIN
      IF ItemL.FINDFIRST() THEN
        Show(LedgCopy(ItemL));
    END;

`)
	if diags := cal052Run(t, src); len(diags) != 0 {
		t.Fatalf("FINDFIRST on record passed as argument must not warn: %+v", diags)
	}

	// VAR parameter / global / implicit Rec are never LC0081 (case b) targets.
	src = cal052CodeunitSrc(`    PROCEDURE A@1(VAR ParamL@1000 : Record 32);
    VAR
      GlobalRecG@1001 : Integer;
    BEGIN
      IF ParamL.FINDFIRST() THEN
        MESSAGE('x');
      IF GlobalL.FINDFIRST() THEN
        MESSAGE('y');
    END;

`)
	// Add the global record via the CODE VAR block.
	src = strings.Replace(src, "    PROCEDURE A@1(VAR ParamL@1000 : Record 32);",
		"    VAR\n      GlobalL@1002 : Record 32;\n\n    PROCEDURE A@1(VAR ParamL@1000 : Record 32);", 1)
	if n := cal052Count(t, cal052Run(t, src), "LC0081"); n != 0 {
		t.Fatalf("VAR param / global records must not warn LC0081b: %+v", cal052Run(t, src))
	}

	// Implicit Rec on a Table object: callers/UI may use the loaded record.
	src = `OBJECT Table 50555 CAL052 Rec Pos
{
  OBJECT-PROPERTIES
  {
    Date=01.12.26;
  }
  PROPERTIES
  {
    OnInsert=BEGIN
               IF Rec.FINDFIRST() THEN
                 MESSAGE('x');
             END;
  }
  FIELDS
  {
    { 1   ;   ;No.               ;Code10         }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`
	if n := cal052Count(t, cal052Run(t, src), "LC0081"); n != 0 {
		t.Fatalf("Rec must never be an LC0081b target: %+v", cal052Run(t, src))
	}
}

// ---------------------------------------------------------------------------
// Non-Record receivers must never be treated as records
// ---------------------------------------------------------------------------

func TestCAL052NonRecordReceiversIgnored(t *testing.T) {
	src := cal052CodeunitSrc(`    PROCEDURE A@1();
    VAR
      HelperCU@1000 : Codeunit 50553;
      CustPage@1001 : Page 21;
      OutQ@1002 : Query 50000;
    BEGIN
      IF OutQ.OPEN() THEN
        MESSAGE('opened');
      IF HelperCU.Next() = 0 THEN
        MESSAGE('nav');
      IF CustPage.RunModal() = ACTION::LookupOK THEN
        MESSAGE('ok');
      IF HelperCU.Count() = 0 THEN
        MESSAGE('count');
    END;

`)
	if diags := cal052Run(t, src); len(diags) != 0 {
		t.Fatalf("non-Record receivers must be ignored: %+v", diags)
	}
}

// ---------------------------------------------------------------------------
// Unqualified implicit-Rec calls (and the WITH-block guard)
// ---------------------------------------------------------------------------

func TestCAL052UnqualifiedRec(t *testing.T) {
	src := `OBJECT Page 50556 CAL052 Unqualified
{
  OBJECT-PROPERTIES
  {
    Date=01.12.26;
  }
  PROPERTIES
  {
  }
  CONTROLS
  {
  }
  CODE
  {
    PROCEDURE Refresh@1();
    BEGIN
      FINDSET();
      TotalG := 1;
    END;

    VAR
      TotalG@1000 : Integer;

    BEGIN
    END.
  }
}
`
	diags := cal052Run(t, src)
	if n := cal052Count(t, diags, "FINDSET() on 'Rec' is called without NEXT()"); n != 1 {
		t.Fatalf("unqualified FINDSET on a Page must warn AA0181, got %+v", diags)
	}

	// Same page but the loop navigates: no warning.
	src = strings.Replace(src, "      FINDSET();\n      TotalG := 1;",
		"      IF FINDSET() THEN BEGIN\n        REPEAT\n          TotalG += 1;\n        UNTIL NEXT() = 0;\n      END;", 1)
	if n := cal052Count(t, cal052Run(t, src), "AA0181"); n != 0 {
		t.Fatalf("unqualified FINDSET+NEXT must not warn: %+v", cal052Run(t, src))
	}
}

func TestCAL052UnknownWithSchemaSkipsBareCalls(t *testing.T) {
	src := cal052CodeunitSrc(`    PROCEDURE A@1();
    VAR
      CustL@1000 : Record 18;
    BEGIN
      WITH CustL DO BEGIN
        FINDSET();
        MESSAGE('%1', "No.");
      END;
      IF CustL.FINDSET() THEN
        MESSAGE('qualified');
    END;

`)
	diags := cal052Run(t, src)
	if n := cal052Count(t, diags, "AA0181"); n != 1 {
		t.Fatalf("only the qualified CustL.FINDSET may warn without the table schema, got %+v", diags)
	}
	if n := cal052Count(t, diags, "on 'CustL'"); n != 1 {
		t.Fatalf("warning must be on CustL: %+v", diags)
	}
}

func TestCAL052WithNamedRecord(t *testing.T) {
	cfg := config.AllDisabled()
	cfg.SetRuleEnabled(config.RuleRecordAccess, true)
	ws := testWorkspace(t)
	for _, tc := range []struct {
		name, body, want string
	}{
		{"reset", "WITH RowL DO BEGIN GET(1); RESET(); NEXT(); END;", ""},
		{"same record", "RowL.FINDSET(); WITH RowL DO NEXT();", ""},
		{"other record", "WITH RowL DO FINDSET(); OtherL.NEXT();", "FINDSET() on 'RowL' is called without NEXT()"},
		{"count", "WITH RowL DO IF COUNT() = 0 THEN EXIT;", "check record existence on 'RowL' (LC0081)"},
		{"field read", "WITH RowL DO IF FINDFIRST() THEN MESSAGE('%1', Quantity);", ""},
		{"filter only", "WITH RowL DO BEGIN SETRANGE(Quantity, 1); IF FINDFIRST() THEN EXIT; END;", "use RowL.ISEMPTY() instead of RowL.FINDFIRST()"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := cal061Fixture("", "RowL@1000 : Record 32;\nOtherL@1001 : Record 32;", []string{tc.body})
			res := cal061Run(t, src, cfg, ws)
			if tc.want == "" {
				cal052AssertNone(t, res.Diagnostics, tc.name)
				return
			}
			ds := res.Diagnostics
			if len(ds) != 1 || ds[0].Line != mustLineOf(t, src, tc.body) || !strings.Contains(ds[0].Message, tc.want) {
				t.Fatalf("want %s for RowL, got %+v", tc.want, ds)
			}
		})
	}
}

func TestCAL052WithRecUsesScopedRecordState(t *testing.T) {
	src := `OBJECT Table 50559 CAL052 WITH Rec
{
  OBJECT-PROPERTIES
  {
    Date=01.12.26;
  }
  PROPERTIES
  {
  }
  FIELDS
  {
    { 1   ;   ;No.                 ;Code20         }
  }
  CODE
  {
    PROCEDURE A@1();
    BEGIN
      FINDSET();
      WITH Rec DO
        FINDSET();
      Rec.FINDSET();
    END;

    BEGIN
    END.
  }
}
`
	cfg := config.AllDisabled()
	cfg.SetRuleEnabled(config.RuleRecordAccess, true)
	res, err := Process([]byte(src), cfg, nil)
	if err != nil {
		t.Fatalf("Process: %v", err)
	}
	diags := res.Diagnostics
	warns := cal052With(diags, "FINDSET() on 'Rec' is called without NEXT()")
	if len(warns) != 3 {
		t.Fatalf("WITH Rec and explicit Rec calls must share record attribution, got %+v", diags)
	}
}

// ---------------------------------------------------------------------------
// Pipeline integration: Process / disabled rule / Changed==false
// ---------------------------------------------------------------------------

const cal052CleanCU = `OBJECT Codeunit 50557 CAL052 E2E
{
  OBJECT-PROPERTIES
  {
    Date=01.12.26;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE Iterate@1();
    VAR
      ItemLedgEntryL@1000 : Record 32;
      TotalQtyL@1001 : Decimal;
    BEGIN
      ItemLedgEntryL.SETRANGE("Item No.", 'A');
      IF ItemLedgEntryL.FINDSET() THEN
        REPEAT
          TotalQtyL += ItemLedgEntryL.Quantity;
        UNTIL ItemLedgEntryL.NEXT() = 0;
      IF ItemLedgEntryL.COUNT() = 0 THEN
        TotalQtyL := 0;
    END;

    BEGIN
    END.
  }
}
`

func TestCAL052EndToEndReadOnly(t *testing.T) {
	root := repoRoot(t)
	cfg := config.Default()
	ws := objectfile.NewWorkspaceIndex(filepath.Join(root, "testdata", "symbols"), cfg.FileNaming)

	res, err := Process([]byte(cal052CleanCU), cfg, ws)
	if err != nil {
		t.Fatal(err)
	}
	if res.Changed {
		t.Fatalf("CAL052 must never modify bytes:\n%s", string(res.Output))
	}
	counts := cal052With(res.Diagnostics, "LC0081")
	if len(counts) != 1 {
		t.Fatalf("expected 1 LC0081 COUNT warning, got %+v", res.Diagnostics)
	}
	// The reported line must point at the COUNT line of the output.
	lines := strings.Split(string(res.Output), "\n")
	idx := -1
	for i, l := range lines {
		if strings.Contains(l, "COUNT()") {
			idx = i + 1
		}
	}
	if idx < 0 || counts[0].Line != idx {
		t.Fatalf("LC0081 line mismatch: diag line %d, actual %d", counts[0].Line, idx)
	}
	if !res.HasWarnings() {
		t.Errorf("unfixed CAL052 warning must keep HasWarnings true")
	}

	// Disabled via config: no CAL052 diagnostics at all.
	off := config.Default()
	off.SetRuleEnabled(config.RuleRecordAccess, false)
	resOff, err := Process([]byte(cal052CleanCU), off, ws)
	if err != nil {
		t.Fatal(err)
	}
	if resOff.Changed {
		t.Fatalf("disabled CAL052 must not modify bytes")
	}
	for _, d := range resOff.Diagnostics {
		if d.Rule == config.RuleRecordAccess {
			t.Fatalf("CAL052 disabled but reported: %+v", d)
		}
	}

	// JSON config override.
	jsonOff, err := config.Parse([]byte(`{"rules":{"CAL052":{"enabled":false}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if jsonOff.IsRuleEnabled(config.RuleRecordAccess) {
		t.Fatalf("CAL052 must be disable-able through JSON config")
	}
	if !config.Default().IsRuleEnabled(config.RuleRecordAccess) {
		t.Fatalf("CAL052 must be enabled by default")
	}
}

// ---------------------------------------------------------------------------
// Diff-mode scoping (ModeSkip / ModePartial / ModeFull)
// ---------------------------------------------------------------------------

func cal052ProcBig(seed string) string {
	return `    PROCEDURE Big@1();
    VAR
      ItemL@1000 : Record 32;
      TotalL@1001 : Decimal;
    BEGIN
      ItemL.FINDSET();
      TotalL := 1;
      TotalL := TotalL + 1;
      TotalL := TotalL + 2;
      TotalL := TotalL + 3;
      TotalL := TotalL + 4;
      MESSAGE('%1', TotalL);
    END;

` + seed
}

func TestCAL052DiffModeSkip(t *testing.T) {
	root := repoRoot(t)
	cfg := config.Default()
	cfg.Diff.MaxOldFunctionLines = 4
	ws := objectfile.NewWorkspaceIndex(filepath.Join(root, "testdata", "symbols"), cfg.FileNaming)

	src := cal052CodeunitSrc(cal052ProcBig(""))
	res, err := ProcessDiff([]byte(src), []byte(src), cfg, ws)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range res.Diagnostics {
		if d.Rule == config.RuleRecordAccess {
			t.Fatalf("untouched units (ModeSkip) must be silent: %+v", d)
		}
	}
}

func TestCAL052DiffModePartialAndFull(t *testing.T) {
	root := repoRoot(t)
	cfg := config.Default()
	cfg.Diff.MaxOldFunctionLines = 4
	ws := objectfile.NewWorkspaceIndex(filepath.Join(root, "testdata", "symbols"), cfg.FileNaming)

	base := cal052CodeunitSrc(cal052ProcBig(""))

	// Big@1 is a large old procedure -> ModePartial: only NEW changed lines warn.
	newLine := "      IF ItemL.FINDSET() THEN\n        TotalL := TotalL + 99;\n"
	modified := strings.Replace(base, "      MESSAGE('%1', TotalL);\n    END;",
		newLine+"      MESSAGE('%1', TotalL);\n    END;", 1)
	res, err := ProcessDiff([]byte(base), []byte(modified), cfg, ws)
	if err != nil {
		t.Fatal(err)
	}
	var got []Diagnostic
	for _, d := range res.Diagnostics {
		if d.Rule == config.RuleRecordAccess {
			got = append(got, d)
		}
	}
	if len(got) != 1 {
		t.Fatalf("ModePartial must warn only on changed lines, got %+v", got)
	}
	outLines := strings.Split(string(res.Output), "\n")
	findsetLine := -1
	for i, l := range outLines {
		if strings.Contains(l, "IF ItemL.FINDSET() THEN") {
			findsetLine = i + 1
		}
	}
	if findsetLine < 0 || got[0].Line != findsetLine {
		t.Fatalf("ModePartial warning line %d, expected %d (output:\n%s)", got[0].Line, findsetLine, string(res.Output))
	}

	// A brand-new procedure (ModeFull) warns on every violating line.
	added := cal052CodeunitSrc(cal052ProcBig(`    PROCEDURE Fresh@2();
    VAR
      CustL@1000 : Record 18;
      QtyL@1001 : Integer;
    BEGIN
      IF CustL.FINDSET() THEN
        QtyL := 1;
      IF CustL.COUNT() > 0 THEN
        QtyL := 2;
    END;

`))
	res2, err := ProcessDiff([]byte(base), []byte(added), cfg, ws)
	if err != nil {
		t.Fatal(err)
	}
	var got2 []Diagnostic
	for _, d := range res2.Diagnostics {
		if d.Rule == config.RuleRecordAccess {
			got2 = append(got2, d)
		}
	}
	if len(got2) != 2 {
		t.Fatalf("ModeFull new proc must report AA0181 + LC0081, got %+v", got2)
	}
	// ModeSkip Big@1 violations must not be re-reported in this run either.
	for _, d := range got2 {
		if strings.Contains(d.Message, "'ItemL'") {
			t.Fatalf("untouched Big@1 must stay silent: %+v", d)
		}
	}
}

func TestCAL052ModeFullNoScope(t *testing.T) {
	// Full-file scope (nil diff) reports every violation regardless of size.
	src := cal052CodeunitSrc(cal052ProcBig(""))
	diags := cal052Run(t, src)
	if n := cal052Count(t, diags, "AA0181"); n != 1 {
		t.Fatalf("ModeFull/nil-scope must warn on the old FINDSET: %+v", diags)
	}
}
