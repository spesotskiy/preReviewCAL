package rules

import (
	"strings"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/objectfile"
)

func runBeginEndCleanup(body string, changed map[int]bool) (string, []Diagnostic) {
	obj := &objectfile.ObjectFile{Raw: body}
	return removeUnnecessaryBeginEnd(body, changed, obj, 0)
}

func assertCleanup(t *testing.T, name, in, want string) {
	t.Helper()
	got, diags := runBeginEndCleanup(in, nil)
	if got != want {
		t.Fatalf("%s:\n--- GOT ---\n%s\n--- WANT ---\n%s", name, got, want)
	}
	if in != want && !hasDiag(diags, SeverityInfo, "removed unnecessary BEGIN") {
		t.Errorf("%s: expected removal diagnostic, got %+v", name, diags)
	}
	for _, d := range diags {
		if d.Rule != config.RuleBeginPlacement || !d.Fixed || d.Severity != SeverityInfo {
			t.Errorf("%s: unexpected diagnostic shape %+v", name, d)
		}
	}
	again, _ := runBeginEndCleanup(got, nil)
	if again != got {
		t.Fatalf("%s not idempotent:\n pass1: %q\n pass2: %q", name, got, again)
	}
}

// Bug report item 12: single-statement BEGIN ... END; inside a named CASE arm.
func TestBeginEndCleanupCaseArmItem12(t *testing.T) {
	in := "BEGIN\r\n" +
		"  CASE WorkMode OF\r\n" +
		"    WorkMode::\"Load Cust 2GIS\": BEGIN LoadFromLine := 2; END;\r\n" +
		"  END;\r\n" +
		"END;\r\n"
	want := "BEGIN\r\n" +
		"  CASE WorkMode OF\r\n" +
		"    WorkMode::\"Load Cust 2GIS\": LoadFromLine := 2;\r\n" +
		"  END;\r\n" +
		"END;\r\n"
	assertCleanup(t, "CASE arm BEGIN", in, want)

	// Without an inner ';' the statement must keep its terminator (item 2b).
	in2 := "BEGIN\r\n" +
		"  CASE WorkMode OF\r\n" +
		"    WorkMode::\"Load Cust 2GIS\": BEGIN LoadFromLine := 2 END;\r\n" +
		"  END;\r\n" +
		"END;\r\n"
	want2 := "BEGIN\r\n" +
		"  CASE WorkMode OF\r\n" +
		"    WorkMode::\"Load Cust 2GIS\": LoadFromLine := 2;\r\n" +
		"  END;\r\n" +
		"END;\r\n"
	assertCleanup(t, "CASE arm BEGIN without ';'", in2, want2)

	// Multi-line arm BEGIN with whole-line removal.
	in3 := "BEGIN\r\n" +
		"  CASE WorkMode OF\r\n" +
		"    WorkMode::\"Load Cust 2GIS\":\r\n" +
		"      BEGIN\r\n" +
		"        LoadFromLine := 2;\r\n" +
		"      END;\r\n" +
		"  END;\r\n" +
		"END;\r\n"
	want3 := "BEGIN\r\n" +
		"  CASE WorkMode OF\r\n" +
		"    WorkMode::\"Load Cust 2GIS\":\r\n" +
		"        LoadFromLine := 2;\r\n" +
		"  END;\r\n" +
		"END;\r\n"
	assertCleanup(t, "CASE arm multi-line BEGIN", in3, want3)
}

// Bug report item 12: BEGIN ... END; inside the CASE ELSE section.
func TestBeginEndCleanupCaseElse(t *testing.T) {
	in := "BEGIN\r\n" +
		"  CASE X OF\r\n" +
		"    1: DoOne();\r\n" +
		"  ELSE\r\n" +
		"    BEGIN\r\n" +
		"      Processed := FALSE;\r\n" +
		"    END;\r\n" +
		"  END;\r\n" +
		"END;\r\n"
	want := "BEGIN\r\n" +
		"  CASE X OF\r\n" +
		"    1: DoOne();\r\n" +
		"  ELSE\r\n" +
		"      Processed := FALSE;\r\n" +
		"  END;\r\n" +
		"END;\r\n"
	assertCleanup(t, "CASE ELSE BEGIN", in, want)
}

// IF ... THEN BEGIN <1 stmt> END; and the ELSE boundary semicolon rules.
func TestBeginEndCleanupIfThen(t *testing.T) {
	in := "BEGIN\r\n" +
		"  IF Cond THEN BEGIN\r\n" +
		"    DoA();\r\n" +
		"  END;\r\n" +
		"END;\r\n"
	want := "BEGIN\r\n" +
		"  IF Cond THEN\r\n" +
		"    DoA();\r\n" +
		"END;\r\n"
	assertCleanup(t, "IF THEN BEGIN single", in, want)

	// ';' before ELSE must be removed (item 2a).
	in2 := "BEGIN\r\n" +
		"  IF Cond THEN BEGIN DoA(); END ELSE DoB();\r\n" +
		"END;\r\n"
	want2 := "BEGIN\r\n" +
		"  IF Cond THEN DoA() ELSE DoB();\r\n" +
		"END;\r\n"
	assertCleanup(t, "IF THEN BEGIN ... END ELSE", in2, want2)

	// Multi-line variant: END line becomes the ELSE line.
	in3 := "BEGIN\r\n" +
		"  IF Cond THEN BEGIN\r\n" +
		"    DoA();\r\n" +
		"  END ELSE\r\n" +
		"    DoB();\r\n" +
		"END;\r\n"
	want3 := "BEGIN\r\n" +
		"  IF Cond THEN\r\n" +
		"    DoA()\r\n" +
		"  ELSE\r\n" +
		"    DoB();\r\n" +
		"END;\r\n"
	assertCleanup(t, "IF THEN BEGIN multi-line ELSE", in3, want3)

	// Inner statement without ';' keeps its terminator (item 2b).
	in4 := "BEGIN\r\n" +
		"  IF Cond THEN BEGIN DoA() END;\r\n" +
		"END;\r\n"
	want4 := "BEGIN\r\n" +
		"  IF Cond THEN DoA();\r\n" +
		"END;\r\n"
	assertCleanup(t, "IF THEN BEGIN without inner ';'", in4, want4)

	// ELSE BEGIN single statement.
	in5 := "BEGIN\r\n" +
		"  IF Cond THEN\r\n" +
		"    DoA()\r\n" +
		"  ELSE BEGIN\r\n" +
		"    DoB();\r\n" +
		"  END;\r\n" +
		"END;\r\n"
	want5 := "BEGIN\r\n" +
		"  IF Cond THEN\r\n" +
		"    DoA()\r\n" +
		"  ELSE\r\n" +
		"    DoB();\r\n" +
		"END;\r\n"
	assertCleanup(t, "ELSE BEGIN single", in5, want5)
}

// FOR / WHILE / WITH ... DO BEGIN <1 stmt> END.
func TestBeginEndCleanupDoLoops(t *testing.T) {
	in := "BEGIN\r\n" +
		"  FOR i := 1 TO 3 DO BEGIN\r\n" +
		"    DoA();\r\n" +
		"  END;\r\n" +
		"  WHILE C DO BEGIN\r\n" +
		"    DoB();\r\n" +
		"  END;\r\n" +
		"  WITH Cust DO BEGIN\r\n" +
		"    FINDSET();\r\n" +
		"  END;\r\n" +
		"END;\r\n"
	want := "BEGIN\r\n" +
		"  FOR i := 1 TO 3 DO\r\n" +
		"    DoA();\r\n" +
		"  WHILE C DO\r\n" +
		"    DoB();\r\n" +
		"  WITH Cust DO\r\n" +
		"    FINDSET();\r\n" +
		"END;\r\n"
	assertCleanup(t, "DO BEGIN single", in, want)
}

// Dangling ELSE protection: an inner IF without ELSE must keep its BEGIN..END
// when an ELSE follows the block.
func TestBeginEndCleanupDanglingElseKept(t *testing.T) {
	kept := []struct{ name, in string }{
		{
			"THEN BEGIN IF THEN END ELSE",
			"BEGIN\r\n  IF A THEN BEGIN\r\n    IF B THEN DoB();\r\n  END ELSE DoElse();\r\nEND;\r\n",
		},
		{
			"outer wraps multi-BEGIN inner",
			"BEGIN\r\n  IF A THEN BEGIN\r\n    IF B THEN BEGIN\r\n      DoB1();\r\n      DoB2();\r\n    END;\r\n  END ELSE DoElse();\r\nEND;\r\n",
		},
		{
			"IF THEN; before ELSE",
			"BEGIN\r\n  IF A THEN BEGIN\r\n    IF B THEN;\r\n  END ELSE DoElse();\r\nEND;\r\n",
		},
		{
			"CASE arm before CASE ELSE",
			"BEGIN\r\n  CASE X OF\r\n    1: BEGIN\r\n         IF B THEN DoB();\r\n       END;\r\n  ELSE\r\n    DoElse();\r\n  END;\r\nEND;\r\n",
		},
	}
	for _, tc := range kept {
		got, diags := runBeginEndCleanup(tc.in, nil)
		if got != tc.in {
			t.Errorf("dangling ELSE must keep BEGIN (%s):\n got: %q", tc.name, got)
		}
		if len(diags) != 0 {
			t.Errorf("dangling ELSE (%s): no diagnostics expected, got %+v", tc.name, diags)
		}
	}
}

// IF ... THEN BEGIN <complete IF..ELSE> END ELSE: unwrapping is safe because
// the inner statement has its own ELSE.
func TestBeginEndCleanupInnerIfElseUnwraps(t *testing.T) {
	in := "BEGIN\r\n" +
		"  IF A THEN BEGIN\r\n" +
		"    IF B THEN\r\n" +
		"      DoB()\r\n" +
		"    ELSE\r\n" +
		"      DoB2();\r\n" +
		"  END ELSE\r\n" +
		"    DoElse();\r\n" +
		"END;\r\n"
	want := "BEGIN\r\n" +
		"  IF A THEN\r\n" +
		"    IF B THEN\r\n" +
		"      DoB()\r\n" +
		"    ELSE\r\n" +
		"      DoB2()\r\n" +
		"  ELSE\r\n" +
		"    DoElse();\r\n" +
		"END;\r\n"
	assertCleanup(t, "inner complete IF..ELSE", in, want)
}

// Comments around the single statement are preserved, BEGIN ... END; removed.
func TestBeginEndCleanupCommentsKept(t *testing.T) {
	in := "BEGIN\r\n" +
		"  IF Cond THEN BEGIN // LCG PSY NAV-123 01.01.2026 <<\r\n" +
		"    DoA();\r\n" +
		"  END; // LCG >>\r\n" +
		"END;\r\n"
	got, _ := runBeginEndCleanup(in, nil)
	if strings.Contains(got, "THEN BEGIN") || strings.Contains(got, "END; //") || strings.Contains(got, "  END;") {
		t.Fatalf("BEGIN ... END; must be removed:\n%s", got)
	}
	for _, want := range []string{"// LCG PSY NAV-123 01.01.2026 <<", "// LCG >>", "DoA();"} {
		if !strings.Contains(got, want) {
			t.Errorf("comment/statement lost (%q):\n%s", want, got)
		}
	}

	// {...} comment on its own line inside the block.
	in2 := "BEGIN\r\n" +
		"  CASE X OF\r\n" +
		"    1: BEGIN\r\n" +
		"      { адаптация }\r\n" +
		"      DoA();\r\n" +
		"    END;\r\n" +
		"  END;\r\n" +
		"END;\r\n"
	want2 := "BEGIN\r\n" +
		"  CASE X OF\r\n" +
		"    1:\r\n" +
		"      { адаптация }\r\n" +
		"      DoA();\r\n" +
		"  END;\r\n" +
		"END;\r\n"
	assertCleanup(t, "block comment inside arm BEGIN", in2, want2)
}

// Multi-statement, empty and non-eligible blocks stay untouched.
func TestBeginEndCleanupKeepsValidBlocks(t *testing.T) {
	in := "BEGIN\r\n" +
		"  IF Cond THEN BEGIN\r\n" +
		"    DoA();\r\n" +
		"    DoB();\r\n" +
		"  END;\r\n" +
		"  IF Empty THEN BEGIN\r\n" +
		"  END;\r\n" +
		"  DoAfter();\r\n" +
		"END;\r\n"
	got, diags := runBeginEndCleanup(in, nil)
	if got != in {
		t.Fatalf("multi-statement / empty blocks must stay:\n got: %q", got)
	}
	if len(diags) != 0 {
		t.Errorf("no diagnostics expected, got %+v", diags)
	}

	// Standalone BEGIN (prev token is the outer BEGIN or ';') is never unwrapped.
	in2 := "BEGIN\r\n" +
		"  BEGIN DoA(); END;\r\n" +
		"  DoX();\r\n" +
		"  BEGIN DoB(); END;\r\n" +
		"END;\r\n"
	got2, _ := runBeginEndCleanup(in2, nil)
	if got2 != in2 {
		t.Fatalf("standalone BEGIN blocks must stay:\n got: %q", got2)
	}

	// Nested BEGIN BEGIN..END END (inner prev is BEGIN): unwrapping proceeds
	// from the outside in and still finishes within one call.
	in3 := "BEGIN\r\n" +
		"  IF C THEN BEGIN BEGIN DoA(); END; END;\r\n" +
		"END;\r\n"
	want3 := "BEGIN\r\n" +
		"  IF C THEN DoA();\r\n" +
		"END;\r\n"
	assertCleanup(t, "nested BEGIN chain", in3, want3)

	in4 := "BEGIN\r\n" +
		"  CASE A OF\r\n" +
		"    1: BEGIN BEGIN DoA(); END; END;\r\n" +
		"  END;\r\n" +
		"END;\r\n"
	want4 := "BEGIN\r\n" +
		"  CASE A OF\r\n" +
		"    1: DoA();\r\n" +
		"  END;\r\n" +
		"END;\r\n"
	assertCleanup(t, "CASE arm BEGIN chain", in4, want4)
}

// Duplicate semicolons inside the block must not count as extra statements.
func TestBeginEndCleanupDuplicateSemicolons(t *testing.T) {
	in := "BEGIN\r\n" +
		"  IF Cond THEN BEGIN DoA();; END;\r\n" +
		"END;\r\n"
	want := "BEGIN\r\n" +
		"  IF Cond THEN DoA();;\r\n" +
		"END;\r\n"
	assertCleanup(t, "duplicate semicolons", in, want)
}

// Compound single statements (REPEAT/CASE/IF inside) unwrap too.
func TestBeginEndCleanupCompoundStatements(t *testing.T) {
	in := "BEGIN\r\n" +
		"  IF C THEN BEGIN\r\n" +
		"    REPEAT DoA(); UNTIL DoneL;\r\n" +
		"  END;\r\n" +
		"  CASE A OF\r\n" +
		"    1: BEGIN\r\n" +
		"      CASE B OF\r\n" +
		"        2: DoX();\r\n" +
		"      END;\r\n" +
		"    END;\r\n" +
		"  END;\r\n" +
		"END;\r\n"
	want := "BEGIN\r\n" +
		"  IF C THEN\r\n" +
		"    REPEAT DoA(); UNTIL DoneL;\r\n" +
		"  CASE A OF\r\n" +
		"    1:\r\n" +
		"      CASE B OF\r\n" +
		"        2: DoX();\r\n" +
		"      END;\r\n" +
		"  END;\r\n" +
		"END;\r\n"
	assertCleanup(t, "compound single statements", in, want)
}

// Diff ModePartial: only blocks fully on changed lines are unwrapped.
func TestBeginEndCleanupPartialGate(t *testing.T) {
	in := "BEGIN\r\n" +
		"  IF A THEN BEGIN\r\n" +
		"    DoA();\r\n" +
		"  END;\r\n" +
		"  IF B THEN BEGIN\r\n" +
		"    DoB();\r\n" +
		"  END;\r\n" +
		"END;\r\n"
	got, _ := runBeginEndCleanup(in, map[int]bool{2: true, 3: true, 4: true})
	if !strings.Contains(got, "IF A THEN\r\n    DoA();") {
		t.Errorf("changed block must be unwrapped:\n%s", got)
	}
	if !strings.Contains(got, "IF B THEN BEGIN\r\n    DoB();\r\n  END;") {
		t.Errorf("untouched block must stay:\n%s", got)
	}
}

// ---------------------------------------------------------------------------
// End-to-end through Process() with idempotency checks.
// ---------------------------------------------------------------------------

func e2eFix(objName string, bodyLines []string) string {
	return "OBJECT Codeunit 50055 Begin End Cleanup\n" +
		"{\n" +
		"  OBJECT-PROPERTIES\n" +
		"  {\n" +
		"    Date=05.12.26;\n" +
		"    Time=12:00:00;\n" +
		"    Modified=Yes;\n" +
		"    Version List=TEST;\n" +
		"  }\n" +
		"  PROPERTIES\n" +
		"  {\n" +
		"  }\n" +
		"  CODE\n" +
		"  {\n" +
		"    PROCEDURE Demo@1();\n" +
		"    VAR\n" +
		"      WorkModeL@1000 : Option;\n" +
		"      LoadFromLineL@1001 : Integer;\n" +
		"    BEGIN\n" +
		strings.Join(bodyLines, "\n") + "\n" +
		"    END;\n" +
		"\n" +
		"    BEGIN\n" +
		"    END.\n" +
		"  }\n" +
		"}\n"
}

func assertE2E(t *testing.T, name, src string, mustContain []string, mustNotContain []string) {
	t.Helper()
	res1, out := processTestObject(t, src)
	if !res1.Changed {
		t.Fatalf("%s: expected changes, got:\n%s", name, out)
	}
	for _, sub := range mustContain {
		if !strings.Contains(out, sub) {
			t.Errorf("%s: expected substring not found:\n--- WANT ---\n%s\n--- GOT ---\n%s", name, sub, out)
		}
	}
	for _, sub := range mustNotContain {
		if strings.Contains(out, sub) {
			t.Errorf("%s: forbidden substring present (%q):\n%s", name, sub, out)
		}
	}
	res2, out2 := processTestObject(t, out)
	if res2.Changed {
		t.Fatalf("%s not idempotent:\n--- PASS 1 ---\n%s\n--- PASS 2 ---\n%s", name, out, out2)
	}
}

// Bug report item 12 end-to-end.
func TestBeginEndCleanupItem12EndToEnd(t *testing.T) {
	src := e2eFix("Item12", []string{
		`      CASE WorkMode OF`,
		`        WorkMode::"Load Cust 2GIS": BEGIN LoadFromLine := 2; END;`,
		`      ELSE BEGIN`,
		`        Processed := FALSE;`,
		`      END;`,
		`      END;`,
	})
	assertE2E(t, "item 12 e2e", src, []string{
		"        WorkMode::\"Load Cust 2GIS\":\n          LoadFromLine := 2;\n",
		"        ELSE\n          Processed := FALSE;\n      END;",
	}, []string{"THEN BEGIN"})
}

// IF ... THEN BEGIN DoA(); END; and the ELSE ';' boundary end-to-end.
func TestBeginEndCleanupIfThenEndToEnd(t *testing.T) {
	src := e2eFix("IfThen", []string{
		`      IF Cond THEN BEGIN`,
		`        DoA();`,
		`      END;`,
		`      IF Cond2 THEN BEGIN`,
		`        DoB();`,
		`      END ELSE`,
		`        DoC();`,
		`      IF Cond3 THEN BEGIN DoD() END;`,
	})
	assertE2E(t, "IF THEN e2e", src, []string{
		"      IF Cond THEN\n        DoA();\n",
		"      IF Cond2 THEN\n        DoB()\n      ELSE\n        DoC();\n",
		"      IF Cond3 THEN\n        DoD();\n",
	}, []string{"THEN BEGIN", "END ELSE"})
}

// Dangling ELSE protection end-to-end: BEGIN ... END must survive.
func TestBeginEndCleanupDanglingElseEndToEnd(t *testing.T) {
	src := e2eFix("Dangling", []string{
		`      IF A THEN BEGIN`,
		`        IF B THEN`,
		`          DoB();`,
		`      END ELSE`,
		`        DoElse();`,
	})
	assertE2E(t, "dangling ELSE e2e", src, []string{
		"      IF A THEN BEGIN\n        IF B THEN\n          DoB();\n      END ELSE\n        DoElse();",
	}, nil)
}

// Safe unwrap when the inner statement has its own ELSE, end-to-end.
func TestBeginEndCleanupInnerElseEndToEnd(t *testing.T) {
	src := e2eFix("InnerElse", []string{
		`      IF A THEN BEGIN`,
		`        IF B THEN`,
		`          DoB()`,
		`        ELSE`,
		`          DoB2();`,
		`      END ELSE`,
		`        DoElse();`,
	})
	assertE2E(t, "inner ELSE e2e", src, []string{
		"      IF A THEN\n        IF B THEN\n          DoB()\n        ELSE\n          DoB2()\n      ELSE\n        DoElse();",
	}, []string{"IF A THEN BEGIN"})
}

// Bug report item 10 end-to-end: {...} removed by CAL035, the CASE arm
// BEGIN ... END; (one compound IF statement) unwrapped by task 5C, the inner
// 3-statement IF ... THEN BEGIN ... END; kept, and no blank line left behind.
func TestBeginEndCleanupItem10EndToEnd(t *testing.T) {
	src := `OBJECT Codeunit 50056 Item10 Begin End
{
  OBJECT-PROPERTIES
  {
    Date=05.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE Demo@1();
    VAR
      TelemarkSelLineL@1000 : Record 50901;
      _SalesHdrL@1001 : Record 36;
      SalesHdrL@1002 : Record 36;
      TotalL@1003 : Integer;
    BEGIN
      CASE TelemarkSelLineL.Source OF
        TelemarkSelLineL.Source::UnpostedDoc:
          BEGIN
            { адаптация под непроваренные документы }

            IF NOT _SalesHdrL.GET(_SalesHdrL."Document Type"::Order, TelemarkSelLineL."No.") THEN BEGIN
              SalesHdrL := _SalesHdrL;
              TotalL += 1;
              DoAdapt();
            END;

          END;
      END;
    END;

    BEGIN
    END.
  }
}
`
	assertE2E(t, "item 10 e2e", src, []string{
		"        TelemarkSelLineL.Source::UnpostedDoc:\n" +
			"          IF NOT _SalesHdrL.GET(_SalesHdrL.\"Document Type\"::Order, TelemarkSelLineL.\"No.\") THEN BEGIN\n" +
			"            SalesHdrL := _SalesHdrL;\n" +
			"            TotalL += 1;\n" +
			"            DoAdapt();\n" +
			"          END;\n" +
			"      END;",
	}, []string{"адаптация", "BEGIN\n\n", "\n\n          END;"})
}

// Multi-statement blocks keep their formatting end-to-end.
func TestBeginEndCleanupMultiStatementEndToEnd(t *testing.T) {
	src := e2eFix("Multi", []string{
		`      CASE WorkMode OF`,
		`        WorkMode::"Load Cust 2GIS": BEGIN`,
		`          LoadFromLine := 2;`,
		`          DoPrep();`,
		`        END;`,
		`      END;`,
	})
	assertE2E(t, "multi-statement e2e", src, []string{
		"        WorkMode::\"Load Cust 2GIS\":\n          BEGIN\n            LoadFromLine := 2;\n            DoPrep();\n          END;",
	}, nil)
}

func TestBeginEndCleanupAssertErrorStatement(t *testing.T) {
	// Dangling ELSE protection must see through prefix ASSERTERROR to an inner
	// unmatched IF so the outer BEGIN..END is preserved.
	dangling := "BEGIN\r\n" +
		"  IF A THEN BEGIN\r\n" +
		"    ASSERTERROR IF B THEN DoB();\r\n" +
		"  END ELSE\r\n" +
		"    DoElse();\r\n" +
		"END;\r\n"
	got, diags := runBeginEndCleanup(dangling, nil)
	if got != dangling || len(diags) != 0 {
		t.Fatalf("dangling ELSE under ASSERTERROR must keep outer BEGIN..END:\n got: %q\n diags: %+v", got, diags)
	}

	// ASSERTERROR BEGIN ... END; itself is treated as one statement inside an
	// outer IF ... THEN BEGIN ... END; while keeping ASSERTERROR's own block.
	in := "BEGIN\r\n" +
		"  IF A THEN BEGIN\r\n" +
		"    ASSERTERROR BEGIN\r\n" +
		"      DoA();\r\n" +
		"      DoB();\r\n" +
		"    END;\r\n" +
		"  END;\r\n" +
		"END;\r\n"
	want := "BEGIN\r\n" +
		"  IF A THEN\r\n" +
		"    ASSERTERROR BEGIN\r\n" +
		"      DoA();\r\n" +
		"      DoB();\r\n" +
		"    END;\r\n" +
		"END;\r\n"
	assertCleanup(t, "outer IF around ASSERTERROR BEGIN..END", in, want)
}
