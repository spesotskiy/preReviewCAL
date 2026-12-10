package rules

import (
	"strings"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/objectfile"
)

// cal058Codeunit wraps a procedure body (already indented, starting with
// "BEGIN") into a minimal Codeunit and returns the full file text.
func cal058Codeunit(procName string, body string) string {
	var b strings.Builder
	b.WriteString("OBJECT Codeunit 50800 CAL058 Fixture\r\n{\r\n")
	b.WriteString("  OBJECT-PROPERTIES\r\n  {\r\n    Date=01.01.26;\r\n    Time=12:00:00;\r\n    Modified=Yes;\r\n    Version List=TEST;\r\n  }\r\n")
	b.WriteString("  PROPERTIES\r\n  {\r\n  }\r\n")
	b.WriteString("  CODE\r\n  {\r\n")
	b.WriteString("    PROCEDURE " + procName + "@1();\r\n    VAR\r\n      SomeVar@1000 : Integer;\r\n      TextVar@1001 : Text[50];\r\n")
	b.WriteString("    BEGIN\r\n")
	b.WriteString(body)
	b.WriteString("    END;\r\n")
	b.WriteString("\r\n    BEGIN\r\n    END.\r\n  }\r\n}\r\n")
	return b.String()
}

// cal058Diags runs the read-only check directly on the final text.
func cal058Diags(t *testing.T, src string, cfg *config.Config) []Diagnostic {
	t.Helper()
	if cfg == nil {
		cfg = config.Default()
	}
	obj, err := objectfile.Parse([]byte(src))
	if err != nil {
		t.Fatalf("objectfile.Parse: %v", err)
	}
	return runUnreachableCodeCheck(obj, cfg, diffscope.FullFileScope())
}

func cal058Unreachable(diags []Diagnostic) []Diagnostic {
	var out []Diagnostic
	for _, d := range diags {
		if d.Rule == config.RuleUnreachableCode {
			out = append(out, d)
		}
	}
	return out
}

func TestCal058WarnsAfterExitInBeginEnd(t *testing.T) {
	body := "      EXIT;\r\n      SomeVar := 1;\r\n      TextVar := 'x';\r\n"
	diags := cal058Unreachable(cal058Diags(t, cal058Codeunit("DoA", body), nil))
	if len(diags) != 1 {
		t.Fatalf("expected exactly one CAL058 warning (no spam over the dead tail), got %+v", diags)
	}
	d := diags[0]
	if d.Severity != SeverityWarning || d.Fixed {
		t.Fatalf("diagnostic must be an unfixed warning: %+v", d)
	}
	if !strings.Contains(d.Message, "unreachable code detected after EXIT (AA0136)") {
		t.Fatalf("unexpected message: %q", d.Message)
	}
	lines := strings.Split(cal058Codeunit("DoA", body), "\n")
	target := strings.TrimRight(lines[d.Line-1], "\r")
	if !strings.Contains(target, "SomeVar := 1") {
		t.Fatalf("warning must be on the first unreachable statement line, got line %d: %q", d.Line, target)
	}
}

func TestCal058WarnsAfterExitWithArgAndError(t *testing.T) {
	src := cal058Codeunit("DoB", "      EXIT(TRUE);\r\n      SomeVar := 1;\r\n")
	if got := cal058Unreachable(cal058Diags(t, src, nil)); len(got) != 1 || !strings.Contains(got[0].Message, "after EXIT") {
		t.Fatalf("EXIT(TRUE) tail: want 1 EXIT warning, got %+v", got)
	}
	// ERROR(...) builtin terminates as well (fixture has no var named Error).
	src = cal058Codeunit("DoC", "      ERROR('boom');\r\n      SomeVar := 1;\r\n")
	if got := cal058Unreachable(cal058Diags(t, src, nil)); len(got) != 1 || !strings.Contains(got[0].Message, "after ERROR") {
		t.Fatalf("ERROR tail: want 1 ERROR warning, got %+v", got)
	}
}

func TestCal058WarnsInsideIfThenBeginEnd(t *testing.T) {
	body := "      IF SomeVar > 0 THEN BEGIN\r\n        EXIT;\r\n        TextVar := 'dead';\r\n      END;\r\n      SomeVar := 2;\r\n"
	diags := cal058Unreachable(cal058Diags(t, cal058Codeunit("DoD", body), nil))
	if len(diags) != 1 {
		t.Fatalf("want exactly one warning (inside the THEN block only), got %+v", diags)
	}
	lines := strings.Split(cal058Codeunit("DoD", body), "\n")
	target := strings.TrimRight(lines[diags[0].Line-1], "\r")
	if !strings.Contains(target, "TextVar := 'dead'") {
		t.Fatalf("warning must hit 'TextVar := dead' line, got %q", target)
	}
}

func TestCal058IfBothBranchesTerminate(t *testing.T) {
	body := "      IF SomeVar > 0 THEN\r\n        EXIT(TRUE)\r\n      ELSE\r\n        EXIT(FALSE);\r\n      SomeVar := 1;\r\n"
	diags := cal058Unreachable(cal058Diags(t, cal058Codeunit("DoE", body), nil))
	if len(diags) != 1 {
		t.Fatalf("IF/ELSE both-EXIT must make the tail unreachable, got %+v", diags)
	}
	lines := strings.Split(cal058Codeunit("DoE", body), "\n")
	if target := strings.TrimRight(lines[diags[0].Line-1], "\r"); !strings.Contains(target, "SomeVar := 1") {
		t.Fatalf("warning line mismatch: %q", target)
	}
}

func TestCal058RepeatUntilDeadTail(t *testing.T) {
	body := "      REPEAT\r\n        SomeVar := SomeVar + 1;\r\n        EXIT;\r\n        TextVar := 'dead';\r\n      UNTIL SomeVar > 10;\r\n"
	diags := cal058Unreachable(cal058Diags(t, cal058Codeunit("DoF", body), nil))
	if len(diags) != 1 {
		t.Fatalf("want one warning inside the REPEAT body, got %+v", diags)
	}
	lines := strings.Split(cal058Codeunit("DoF", body), "\n")
	if target := strings.TrimRight(lines[diags[0].Line-1], "\r"); !strings.Contains(target, "TextVar := 'dead'") {
		t.Fatalf("warning must hit the statement after EXIT in the REPEAT body, got %q", target)
	}
	// REPEAT body terminating before UNTIL makes everything after the loop dead too.
	body = "      REPEAT\r\n        EXIT;\r\n      UNTIL SomeVar > 10;\r\n      SomeVar := 1;\r\n"
	diags = cal058Unreachable(cal058Diags(t, cal058Codeunit("DoG", body), nil))
	if len(diags) != 1 {
		t.Fatalf("dead code after a terminating REPEAT must be reported once, got %+v", diags)
	}
}

func TestCal058NoWarnWhenIfHasNoElse(t *testing.T) {
	body := "      IF SomeVar > 0 THEN\r\n        EXIT;\r\n      SomeVar := 1;\r\n"
	if got := cal058Unreachable(cal058Diags(t, cal058Codeunit("DoH", body), nil)); len(got) != 0 {
		t.Fatalf("IF without ELSE never terminates; tail must stay reachable, got %+v", got)
	}
}

func TestCal058NoWarnWhenIfThenBlockDoesNotAlwaysExit(t *testing.T) {
	body := "      IF SomeVar > 0 THEN BEGIN\r\n        SomeVar := 5;\r\n        EXIT;\r\n      END;\r\n      SomeVar := 1;\r\n"
	if got := cal058Unreachable(cal058Diags(t, cal058Codeunit("DoI", body), nil)); len(got) != 0 {
		t.Fatalf("tail after a non-ELSE IF is reachable, got %+v", got)
	}
}

func TestCal058NoWarnCaseArms(t *testing.T) {
	// Simple numeric arms.
	body := "      CASE SomeVar OF\r\n        1: EXIT;\r\n        2: TextVar := 'ok';\r\n      END;\r\n      SomeVar := 1;\r\n"
	if got := cal058Unreachable(cal058Diags(t, cal058Codeunit("DoJ", body), nil)); len(got) != 0 {
		t.Fatalf("CASE arms are independent; no dead code expected, got %+v", got)
	}
	// Option::Value labels must not be confused with the arm ':' separator.
	body = "      CASE SomeVar OF\r\n        1..5: EXIT;\r\n        6, 7: TextVar := 'ok';\r\n      ELSE\r\n        DoElse();\r\n      END;\r\n"
	if got := cal058Unreachable(cal058Diags(t, cal058Codeunit("DoK", body), nil)); len(got) != 0 {
		t.Fatalf("CASE ranges/lists/ELSE must parse without warnings, got %+v", got)
	}
	// Dead code INSIDE an arm block is still reported (once).
	body = "      CASE SomeVar OF\r\n        1: BEGIN\r\n             EXIT;\r\n             TextVar := 'dead';\r\n           END;\r\n      END;\r\n"
	if got := cal058Unreachable(cal058Diags(t, cal058Codeunit("DoL", body), nil)); len(got) != 1 {
		t.Fatalf("dead code inside a CASE arm block must be reported once, got %+v", got)
	}
}

func TestCal058OptionScopeLabels(t *testing.T) {
	// Option-typed selector requires a VAR in the fixture: build a custom file.
	src := strings.Replace(cal058Codeunit("DoM", "      CASE Sel OF\r\n        Sel::A: EXIT;\r\n        Sel::B, Sel::C: TextVar := 'ok';\r\n      END;\r\n"),
		"      TextVar@1001 : Text[50];\r\n", "      TextVar@1001 : Text[50];\r\n      Sel@1002 : Option A,B,C;\r\n", 1)
	if got := cal058Unreachable(cal058Diags(t, src, nil)); len(got) != 0 {
		t.Fatalf("Opt::Val arm labels must not break CASE parsing, got %+v", got)
	}
}

func TestCal058CommentsAndEmptyStatementsNotFlagged(t *testing.T) {
	body := "      EXIT;\r\n      // just a note\r\n      { block comment }\r\n      ;\r\n"
	if got := cal058Unreachable(cal058Diags(t, cal058Codeunit("DoN", body), nil)); len(got) != 0 {
		t.Fatalf("comments and bare ';' after EXIT are not unreachable code, got %+v", got)
	}
}

func TestCal058ErrorShadowingAndMemberAccess(t *testing.T) {
	// Qualified call is not the builtin.
	body := "      Obj.Error('x');\r\n      SomeVar := 1;\r\n"
	if got := cal058Unreachable(cal058Diags(t, cal058Codeunit("DoO", body), nil)); len(got) != 0 {
		t.Fatalf("Obj.Error is a member access, not the builtin, got %+v", got)
	}
	// A variable named Error shadows the builtin in this unit.
	src := strings.Replace(cal058Codeunit("DoP", "      Error := 'x';\r\n      SomeVar := 1;\r\n"),
		"      TextVar@1001 : Text[50];\r\n", "      TextVar@1001 : Text[50];\r\n      Error@1002 : Text[50];\r\n", 1)
	if got := cal058Unreachable(cal058Diags(t, src, nil)); len(got) != 0 {
		t.Fatalf("assignment to a shadowing variable must not terminate, got %+v", got)
	}
	// Not followed by '(' -> not a call.
	body = "      SomeVar := 1;\r\n"
	if got := cal058Unreachable(cal058Diags(t, cal058Codeunit("DoQ", body), nil)); len(got) != 0 {
		t.Fatalf("plain code must be silent, got %+v", got)
	}
}

func TestCal058LoopsAndWith(t *testing.T) {
	// FOR/WHILE bodies never make the tail dead, but dead code inside the
	// single-statement body (a BEGIN block) is reported.
	body := "      FOR SomeVar := 1 TO 10 DO BEGIN\r\n        EXIT;\r\n        TextVar := 'dead';\r\n      END;\r\n      SomeVar := 1;\r\n"
	got := cal058Unreachable(cal058Diags(t, cal058Codeunit("DoR", body), nil))
	if len(got) != 1 {
		t.Fatalf("FOR body dead tail reported once, tail after FOR reachable, got %+v", got)
	}
	body = "      WHILE SomeVar > 0 DO\r\n        EXIT;\r\n      SomeVar := 1;\r\n"
	if got := cal058Unreachable(cal058Diags(t, cal058Codeunit("DoS", body), nil)); len(got) != 0 {
		t.Fatalf("WHILE may execute 0 times: no dead code, got %+v", got)
	}
	// WITH DO executes its body exactly once -> inherits termination.
	body = "      WITH Rec DO\r\n        EXIT;\r\n      SomeVar := 1;\r\n"
	withSrc := cal058Codeunit("DoT", body)
	got = cal058Unreachable(cal058Diags(t, withSrc, nil))
	if len(got) != 1 {
		t.Fatalf("WITH DO with terminating body must warn once on dead tail, got %+v", got)
	}
	withLines := strings.Split(withSrc, "\n")
	if target := strings.TrimRight(withLines[got[0].Line-1], "\r"); !strings.Contains(target, "SomeVar := 1") {
		t.Fatalf("WITH DO dead tail line mismatch: got line %d (%q)", got[0].Line, target)
	}
}

func TestCal058NestedAndUnparseable(t *testing.T) {
	// Nested BEGIN blocks: one warning per dead tail at each nesting level that
	// is reached by the analysis.
	body := "      EXIT;\r\n      BEGIN\r\n        SomeVar := 1;\r\n      END;\r\n"
	if got := cal058Unreachable(cal058Diags(t, cal058Codeunit("DoU", body), nil)); len(got) != 1 {
		t.Fatalf("dead tail after top-level EXIT reported once (no recursion into dead block), got %+v", got)
	}
	// Malformed tail must not panic nor guess: unbalanced BEGIN is skipped.
	body = "      DoA();\r\n      BEGIN\r\n      SomeVar := 1;\r\n"
	if got := cal058Unreachable(cal058Diags(t, cal058Codeunit("DoV", body), nil)); len(got) != 0 {
		t.Fatalf("unbalanced BEGIN must stay silent, got %+v", got)
	}
}

func TestCal058TriggerBody(t *testing.T) {
	src := "OBJECT Table 50801 CAL058 Trigger\r\n{\r\n  OBJECT-PROPERTIES\r\n  {\r\n    Date=01.01.26;\r\n    Time=12:00:00;\r\n    Modified=Yes;\r\n    Version List=TEST;\r\n  }\r\n" +
		"  PROPERTIES\r\n  {\r\n  }\r\n  FIELDS\r\n  {\r\n    {\r\n      FIELD(1; Name; Code[20])\r\n      {\r\n        OnValidate=BEGIN\r\n                      EXIT;\r\n                      Name := 'x';\r\n                    END;\r\n      }\r\n    }\r\n  }\r\n  CODE\r\n  {\r\n  }\r\n}\r\n"
	obj, err := objectfile.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	got := cal058Unreachable(runUnreachableCodeCheck(obj, config.Default(), diffscope.FullFileScope()))
	if len(got) != 1 {
		t.Fatalf("trigger dead code must be reported, got %+v", got)
	}
	lines := strings.Split(src, "\n")
	target := strings.TrimRight(lines[got[0].Line-1], "\r")
	if !strings.Contains(target, "Name := 'x'") {
		t.Fatalf("warning line mismatch: %q", target)
	}
}

func TestCal058RuleDisabled(t *testing.T) {
	body := "      EXIT;\r\n      SomeVar := 1;\r\n"
	cfg := config.Default()
	cfg.SetRuleEnabled(config.RuleUnreachableCode, false)
	if got := cal058Unreachable(cal058Diags(t, cal058Codeunit("DoW", body), cfg)); len(got) != 0 {
		t.Fatalf("disabled rule must be silent, got %+v", got)
	}
}

func TestCal058DiffModes(t *testing.T) {
	proc := func(body string) string {
		return "    PROCEDURE Big@1();\r\n    VAR\r\n      I@1000 : Integer;\r\n      J@1001 : Integer;\r\n    BEGIN\r\n" + body + "    END;\r\n"
	}
	header := "OBJECT Codeunit 50802 CAL058 Diff\r\n{\r\n  OBJECT-PROPERTIES\r\n  {\r\n    Date=01.01.26;\r\n    Time=12:00:00;\r\n    Modified=Yes;\r\n    Version List=TEST;\r\n  }\r\n  PROPERTIES\r\n  {\r\n  }\r\n  CODE\r\n  {\r\n"
	footer := "\r\n    BEGIN\r\n    END.\r\n  }\r\n}\r\n"

	oldBody := ""
	for i := 0; i < 60; i++ { // long untouched procedure
		oldBody += "      I := I + 1;\r\n"
	}
	base := header + proc(oldBody) + footer

	// ModeSkip: untouched large procedure (with pre-existing dead code in the
	// base!) is never inspected.
	baseWithDead := header + proc(oldBody+"      EXIT;\r\n      I := I + 1;\r\n") + footer
	fs, err := diffscope.Build([]byte(baseWithDead), []byte(baseWithDead), 2)
	if err != nil {
		t.Fatal(err)
	}
	obj, err := objectfile.Parse([]byte(baseWithDead))
	if err != nil {
		t.Fatal(err)
	}
	if got := cal058Unreachable(runUnreachableCodeCheck(obj, config.Default(), fs)); len(got) != 0 {
		t.Fatalf("ModeSkip units must not be inspected, got %+v", got)
	}

	// ModePartial: big procedure with one changed line -> only warnings on
	// changed lines.
	modified := strings.Replace(base, "    BEGIN\r\n      I := I + 1;\r\n", "    BEGIN\r\n      I := I + 1;\r\n      EXIT;\r\n      J := 2;\r\n", 1)
	fs, err = diffscope.Build([]byte(base), []byte(modified), 2)
	if err != nil {
		t.Fatal(err)
	}
	// The touched unit must be ModePartial with maxOldFunctionLines=2 and many
	// unchanged lines.
	obj, err = objectfile.Parse([]byte(modified))
	if err != nil {
		t.Fatal(err)
	}
	got := cal058Unreachable(runUnreachableCodeCheck(obj, config.Default(), fs))
	if len(got) != 1 {
		t.Fatalf("partial mode must report exactly 1 warning on changed dead line, got %+v", got)
	}
	d := got[0]
	modLines := strings.Split(modified, "\n")
	if d.Line < 1 || d.Line > len(modLines) {
		t.Fatalf("warning line %d out of bounds (1..%d)", d.Line, len(modLines))
	}
	lineText := strings.TrimRight(modLines[d.Line-1], "\r")
	if !strings.Contains(lineText, "J := 2") {
		t.Fatalf("partial-mode warning must be on the changed dead line 'J := 2', got line %d: %q", d.Line, lineText)
	}

	// ModeFull (default full-file scope) reports (covered above) and Process
	// keeps bytes untouched.
	// CAL058 alone in the pipeline must not touch any byte.
	onlyCal058 := config.AllDisabled()
	onlyCal058.SetRuleEnabled(config.RuleUnreachableCode, true)
	res, err := Process([]byte(baseWithDead), onlyCal058, nil)
	if err != nil {
		t.Fatalf("Process: %v", err)
	}
	if res.Changed {
		t.Fatalf("CAL058 is check-only: res.Changed must stay false")
	}
	found := false
	for _, d := range res.Diagnostics {
		if d.Rule == config.RuleUnreachableCode && !d.Fixed && d.Severity == SeverityWarning {
			found = true
		}
	}
	if !found {
		t.Fatalf("full-file ModeFull dead code must warn through the engine pipeline, got %+v", res.Diagnostics)
	}
}

func TestCal058ConfigWiring(t *testing.T) {
	cfg := config.Default()
	if !cfg.IsRuleEnabled(config.RuleUnreachableCode) {
		t.Fatalf("CAL058 must be enabled by default")
	}
	cfgOff := config.AllDisabled()
	if cfgOff.IsRuleEnabled(config.RuleUnreachableCode) {
		t.Fatalf("AllDisabled must disable CAL058")
	}
	found := false
	for _, c := range config.AllRuleCodes {
		if c == config.RuleUnreachableCode {
			found = true
		}
	}
	if !found {
		t.Fatalf("CAL058 missing from AllRuleCodes")
	}
}
