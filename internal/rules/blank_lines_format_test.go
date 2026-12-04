package rules

import (
	"regexp"
	"strings"
	"testing"

	"prereviewcal/internal/config"
)

// Task 5B: blank lines immediately after BEGIN and immediately before END
// are removed entirely (all of them), while regular single blank lines
// between statements stay intact.
func TestBlankLinesAfterBeginBeforeEndRemoved(t *testing.T) {
	for _, tc := range []struct{ name, in, want string }{
		{
			name: "standalone BEGIN and final END",
			in:   "BEGIN\r\n\r\n  DoA();\r\n\r\nEND;\r\n",
			want: "BEGIN\r\n  DoA();\r\nEND;\r\n",
		},
		{
			name: "IF THEN BEGIN and END",
			in:   "BEGIN\r\n  IF CondL THEN BEGIN\r\n\r\n    DoA();\r\n\r\n  END;\r\nEND;\r\n",
			want: "BEGIN\r\n  IF CondL THEN BEGIN\r\n    DoA();\r\n  END;\r\nEND;\r\n",
		},
		{
			name: "all blanks of a multi-blank run after BEGIN",
			in:   "BEGIN\r\n\r\n\r\n  DoA();\r\nEND;\r\n",
			want: "BEGIN\r\n  DoA();\r\nEND;\r\n",
		},
		{
			name: "all blanks of a multi-blank run before END",
			in:   "BEGIN\r\n  DoA();\r\n\r\n\r\nEND;\r\n",
			want: "BEGIN\r\n  DoA();\r\nEND;\r\n",
		},
		{
			name: "empty block",
			in:   "BEGIN\r\n\r\nEND;\r\n",
			want: "BEGIN\r\nEND;\r\n",
		},
		{
			name: "END ELSE boundary",
			in:   "BEGIN\r\n  IF CondL THEN BEGIN\r\n    DoA();\r\n\r\n  END ELSE\r\n    DoB();\r\nEND;\r\n",
			want: "BEGIN\r\n  IF CondL THEN BEGIN\r\n    DoA();\r\n  END ELSE\r\n    DoB();\r\nEND;\r\n",
		},
		{
			name: "BEGIN with trailing line comment",
			in:   "BEGIN\r\n  IF CondL THEN BEGIN // LCG PSY NAV-1 01.01.2026\r\n\r\n    DoA();\r\n  END;\r\nEND;\r\n",
			want: "BEGIN\r\n  IF CondL THEN BEGIN // LCG PSY NAV-1 01.01.2026\r\n    DoA();\r\n  END;\r\nEND;\r\n",
		},
		{
			name: "CASE arm BEGIN and regular blank between arms kept",
			in:   "BEGIN\r\n  CASE StatusP OF\r\n    201:\r\n      BEGIN\r\n\r\n        DoA();\r\n      END;\r\n\r\n    202:\r\n      DoB();\r\n  END;\r\nEND;\r\n",
			want: "BEGIN\r\n  CASE StatusP OF\r\n    201:\r\n      BEGIN\r\n        DoA();\r\n      END;\r\n\r\n    202:\r\n      DoB();\r\n  END;\r\nEND;\r\n",
		},
		{
			name: "blank after comment line inside BEGIN stays",
			in:   "BEGIN\r\n  // note\r\n\r\n  DoA();\r\nEND;\r\n",
			want: "BEGIN\r\n  // note\r\n\r\n  DoA();\r\nEND;\r\n",
		},
		{
			name: "blank before comment line before END stays",
			in:   "BEGIN\r\n  DoA();\r\n\r\n  // tail note\r\nEND;\r\n",
			want: "BEGIN\r\n  DoA();\r\n\r\n  // tail note\r\nEND;\r\n",
		},
		{
			name: "regular blank between statements stays",
			in:   "BEGIN\r\n  DoA();\r\n\r\n  DoB();\r\nEND;\r\n",
			want: "BEGIN\r\n  DoA();\r\n\r\n  DoB();\r\nEND;\r\n",
		},
	} {
		got, changed := applyBlankLinesAndSemicolons(tc.in, nil)
		if got != tc.want {
			t.Errorf("%s\n got: %q\nwant: %q", tc.name, got, tc.want)
		}
		if changed != (got != tc.in) {
			t.Errorf("%s: changed flag %v inconsistent with output", tc.name, changed)
		}
		again, changed2 := applyBlankLinesAndSemicolons(got, nil)
		if again != got || changed2 {
			t.Errorf("%s: not idempotent:\n pass1: %q\n pass2: %q", tc.name, got, again)
		}
	}
}

// Task 5B: blank lines inside {...} block comments are never touched.
func TestBlankLinesInsideBlockCommentKept(t *testing.T) {
	in := "BEGIN\r\n" +
		"  DoA();\r\n" +
		"{\r\n" +
		"  note\r\n" +
		"\r\n" +
		"  more note\r\n" +
		"}\r\n" +
		"  DoB();\r\n" +
		"END;\r\n"
	got, changed := applyBlankLinesAndSemicolons(in, nil)
	if got != in || changed {
		t.Fatalf("blank line inside block comment must stay:\n got: %q", got)
	}
}

// Task 5B: in partial mode untouched blank lines at BEGIN/END boundaries stay.
func TestBlankLinesBoundaryPartialModeGate(t *testing.T) {
	in := "BEGIN\r\n\r\n  DoA();\r\n\r\nEND;\r\n"

	// Only the code line changed: both boundary blank lines stay untouched.
	if got, changed := applyBlankLinesAndSemicolons(in, map[int]bool{3: true}); got != in || changed {
		t.Errorf("untouched boundary blanks must stay in partial mode:\n got: %q", got)
	}

	// After-BEGIN blank changed -> removed; before-END blank unchanged -> kept.
	if got, _ := applyBlankLinesAndSemicolons(in, map[int]bool{2: true}); got != "BEGIN\r\n  DoA();\r\n\r\nEND;\r\n" {
		t.Errorf("changed after-BEGIN blank must be removed:\n got: %q", got)
	}

	// Before-END blank changed -> removed; after-BEGIN blank unchanged -> kept.
	if got, _ := applyBlankLinesAndSemicolons(in, map[int]bool{4: true}); got != "BEGIN\r\n\r\n  DoA();\r\nEND;\r\n" {
		t.Errorf("changed before-END blank must be removed:\n got: %q", got)
	}

	// Both boundary blanks changed -> both removed.
	if got, _ := applyBlankLinesAndSemicolons(in, map[int]bool{2: true, 4: true}); got != "BEGIN\r\n  DoA();\r\nEND;\r\n" {
		t.Errorf("changed boundary blanks must be removed:\n got: %q", got)
	}
}

// Task 5B bug report item 10 end-to-end: after CAL035 removes the {...} block
// right after a CASE arm BEGIN, no blank line may remain directly after BEGIN;
// the blank before END; is removed too and the second Process pass is a no-op.
func TestBlankLinesAfterCommentRemovalEndToEnd(t *testing.T) {
	src := `OBJECT Codeunit 50049 Blank Lines Begin End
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
      TelemarkSelectionLineL@1001 : Record 50901;
      _SalesHeaderL@1002 : Record 36;
    BEGIN
      CASE TelemarkSelectionLineL.Source OF
        TelemarkSelectionLineL.Source::UnpostedDoc:
          BEGIN
            { адаптация под непроваренные документы }

            IF NOT _SalesHeaderL.GET(_SalesHeaderL."Document Type"::Order, TelemarkSelectionLineL."No.") THEN
              ERROR('');
            TelemarkSelectionLineL.RESET();

          END;
      END;
    END;

    BEGIN
    END.
  }
}
`
	res1, out := processTestObject(t, src)
	if res1.Changed == false {
		t.Fatalf("expected formatting changes, got:\n%s", out)
	}
	if strings.Contains(out, "адаптация") {
		t.Errorf("CAL035 must remove the standalone block comment:\n%s", out)
	}
	want := "          BEGIN\n" +
		"            IF NOT _SalesHeaderL.GET(_SalesHeaderL.\"Document Type\"::Order, TelemarkSelectionLineL.\"No.\") THEN\n" +
		"              ERROR('');\n" +
		"            TelemarkSelectionLineL.RESET();\n" +
		"          END;"
	if !strings.Contains(out, want) {
		t.Errorf("blank lines after BEGIN / before END; must be removed:\n--- WANT ---\n%s\n--- GOT ---\n%s", want, out)
	}
	for _, bad := range []string{"BEGIN\n\n", "\n\n          END;", "\n\n      END;", "\n\n    END;"} {
		if strings.Contains(out, bad) {
			t.Errorf("blank line left at BEGIN/END boundary (%q):\n%s", bad, out)
		}
	}

	res2, out2 := processTestObject(t, out)
	if res2.Changed {
		t.Fatalf("not idempotent:\n--- PASS 1 ---\n%s\n--- PASS 2 ---\n%s", out, out2)
	}
}

// Task 5B: with CAL034 disabled the boundary blanks must survive.
func TestBlankLinesBoundaryRuleDisabled(t *testing.T) {
	cfg, err := config.Parse([]byte(`{"rules":{"CAL034":{"enabled":false}}}`))
	if err != nil {
		t.Fatal(err)
	}
	res, err := Process([]byte(blankLinesToggleFixture), cfg, testWorkspace(t))
	if err != nil {
		t.Fatal(err)
	}
	out := string(res.Output)
	if !regexp.MustCompile(`BEGIN\n[ \t]*\n`).MatchString(out) || !regexp.MustCompile(`\n[ \t]*\n[ \t]*END;`).MatchString(out) {
		t.Errorf("CAL034 disabled must keep boundary blanks:\n%s", out)
	}
}

const blankLinesToggleFixture = `OBJECT Codeunit 50050 Blank Lines Toggle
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
    BEGIN
      BEGIN

        DoA();

      END;
    END;

    BEGIN
    END.
  }
}
`
