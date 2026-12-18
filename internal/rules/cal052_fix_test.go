package rules

import (
	"strings"
	"testing"

	"prereviewcal/internal/config"
)

func TestCAL052AutoFixComparisons(t *testing.T) {
	cfg := config.AllDisabled()
	on := true
	cfg.Rules[config.RuleRecordAccess] = config.RuleConfig{Enabled: &on, AutoFix: &on}
	for _, tc := range []struct{ before, after string }{
		{"R.COUNT() = 0", "R.ISEMPTY()"},
		{"R.COUNT() <> 0", "NOT R.ISEMPTY()"},
		{"R.COUNT() > 0", "NOT R.ISEMPTY()"},
		{"0 < R.COUNT()", "NOT R.ISEMPTY()"},
		{"0 = R.COUNT()", "R.ISEMPTY()"},
		{"0 <> R.COUNT()", "NOT R.ISEMPTY()"},
		{"(R.COUNT() = 0) AND (R.COUNT() > 0)", "(R.ISEMPTY()) AND (NOT R.ISEMPTY())"},
	} {
		t.Run(tc.before, func(t *testing.T) {
			src := cal052CodeunitSrc("    PROCEDURE Test@1();\n    VAR\n      R@1 : Record 18;\n    BEGIN\n      IF " + tc.before + " THEN EXIT;\n    END;\n")
			want := strings.Replace(src, tc.before, tc.after, 1)
			res, err := Process([]byte(src), cfg, nil)
			if err != nil {
				t.Fatal(err)
			}
			if string(res.Output) != want || len(res.Diagnostics) != strings.Count(tc.before, "COUNT") {
				t.Fatalf("unexpected output %s, %+v", res.Output, res.Diagnostics)
			}
			for _, d := range res.Diagnostics {
				if !d.Fixed || d.Rule != "CAL052" || d.Line != mustLineOf(t, src, tc.before) || d.ProblemMessage("rus") == d.LocalizedMessage("rus") {
					t.Fatalf("bad diagnostic %+v", d)
				}
			}
			again, err := Process(res.Output, cfg, nil)
			if err != nil || string(again.Output) != want || len(again.Diagnostics) != 0 {
				t.Fatalf("second run: %+v, %v", again, err)
			}
		})
	}
}

func TestCAL052GuardedComparisons(t *testing.T) {
	cfg := config.AllDisabled()
	on := true
	cfg.Rules[config.RuleRecordAccess] = config.RuleConfig{Enabled: &on, AutoFix: &on}
	src := cal052CodeunitSrc(`    PROCEDURE A@1();
    VAR
      R@1 : Record 18;
      Helper@2 : Codeunit 80;
    BEGIN
      IF R.COUNT() = 0 + 1 THEN EXIT;
      IF 1 + R.COUNT() > 0 THEN EXIT;
      IF 0 < R.COUNT() - 1 THEN EXIT;
      IF Helper.COUNT() = 0 THEN EXIT;
      IF R.COUNT(2) = 0 THEN EXIT;
      IF R.COUNT() {keep} = 0 THEN EXIT;
      IF R.COUNT() =
        0 THEN EXIT;
      IF R.FINDFIRST() THEN EXIT;
    END;
`)
	res, err := Process([]byte(src), cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	if string(res.Output) != src || len(res.Diagnostics) != 3 {
		t.Fatalf("unsafe changes: %s %+v", res.Output, res.Diagnostics)
	}
	first := mustLineOf(t, src, "{keep}")
	for i, line := range []int{first, first + 1, first + 3} {
		d := res.Diagnostics[i]
		if d.Fixed || d.Rule != "CAL052" || d.Line != line {
			t.Errorf("bad diagnostic: %+v", d)
		}
	}
}

func TestCAL052PartialAutoFix(t *testing.T) {
	cfg := config.AllDisabled()
	on := true
	cfg.Rules[config.RuleRecordAccess] = config.RuleConfig{Enabled: &on, AutoFix: &on}
	cfg.Diff.MaxOldFunctionLines = 2
	base := cal052CleanCU
	src := strings.Replace(base, "TotalQtyL := 0;", "IF ItemLedgEntryL.COUNT() > 0 THEN EXIT;", 1)
	res, err := ProcessDiff([]byte(base), []byte(src), cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	if string(res.Output) != strings.Replace(src, "ItemLedgEntryL.COUNT() > 0", "NOT ItemLedgEntryL.ISEMPTY()", 1) || len(res.Diagnostics) != 1 || !res.Diagnostics[0].Fixed {
		t.Fatalf("partial: %s %+v", res.Output, res.Diagnostics)
	}
}
