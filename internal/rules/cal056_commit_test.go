package rules

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/objectfile"
)

const cal056Header = `OBJECT Codeunit 50560 Cal056 Commit Comment
{
  OBJECT-PROPERTIES
  {
    Date=01.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
`

const cal056Footer = `
    BEGIN
    END.
  }
}
`

// cal056Config returns a config with ONLY CAL056 enabled (read-only check).
func cal056Config() *config.Config {
	cfg := config.AllDisabled()
	cfg.SetRuleEnabled(config.RuleCommitComment, true)
	return cfg
}

// runCal056 processes a CODE-section body fragment as a full Codeunit file and
// verifies the check is read-only (bytes unchanged), returning the result.
func runCal056(t *testing.T, content string) *Result {
	t.Helper()
	src := cal056Header + content + cal056Footer
	res, err := Process([]byte(src), cal056Config(), nil)
	if err != nil {
		t.Fatalf("Process: %v", err)
	}
	if res.Changed || !bytes.Equal(res.Output, []byte(src)) {
		t.Fatalf("CAL056 must not modify file bytes:\n--- GOT ---\n%s", res.Output)
	}
	return res
}

// lineOfNth returns the 1-based line of the nth (1-based) occurrence of substr in src.
func lineOfNth(t *testing.T, src, substr string, nth int) int {
	t.Helper()
	pos := -1
	for c := 0; c < nth; c++ {
		rel := strings.Index(src[pos+1:], substr)
		if rel < 0 {
			t.Fatalf("occurrence %d of %q not found", nth, substr)
		}
		pos += 1 + rel
	}
	return strings.Count(src[:pos], "\n") + 1
}

func wantCal056At(t *testing.T, res *Result, src, substr string, nth int) *Diagnostic {
	t.Helper()
	d := findDiag(res.Diagnostics, config.RuleCommitComment, "COMMIT() must have a leading or trailing explanatory comment (LC0002)")
	if d == nil {
		t.Fatalf("expected CAL056 warning, got %+v", res.Diagnostics)
	}
	if d.Severity != SeverityWarning || d.Fixed {
		t.Fatalf("CAL056 diagnostic must be an unfixed warning, got %+v", d)
	}
	if want := lineOfNth(t, src, substr, nth); d.Line != want {
		t.Fatalf("CAL056 line = %d, want %d (diags %+v)", d.Line, want, res.Diagnostics)
	}
	return d
}

func TestCal056BareCommitWarns(t *testing.T) {
	content := `    PROCEDURE DoA@1();
    BEGIN
      COMMIT;
    END;

    PROCEDURE DoB@2();
    BEGIN
      COMMIT();
    END;
`
	res := runCal056(t, content)
	if n := countDiag(res.Diagnostics, config.RuleCommitComment); n != 2 {
		t.Fatalf("expected 2 CAL056 warnings, got %d: %+v", n, res.Diagnostics)
	}
	src := cal056Header + content + cal056Footer
	for _, d := range res.Diagnostics {
		if d.Rule != config.RuleCommitComment {
			continue
		}
		ln := d.Line
		if ln != lineOfNth(t, src, "COMMIT;", 1) && ln != lineOfNth(t, src, "COMMIT();", 1) {
			t.Fatalf("unexpected CAL056 line %d (want lines of COMMIT; / COMMIT();)", ln)
		}
	}
}

func TestCal056CaseInsensitive(t *testing.T) {
	content := `    PROCEDURE DoLower@3();
    BEGIN
      commit;
      Commit();
    END;
`
	res := runCal056(t, content)
	if n := countDiag(res.Diagnostics, config.RuleCommitComment); n != 2 {
		t.Fatalf("expected 2 CAL056 warnings for lowercase calls, got %d: %+v", n, res.Diagnostics)
	}
}

func TestCal056TrailingCommentOK(t *testing.T) {
	content := `    PROCEDURE DoA@1();
    BEGIN
      COMMIT(); // Commit before web service call
    END;

    PROCEDURE DoB@2();
    BEGIN
      COMMIT(); { Save batch progress }
    END;
`
	res := runCal056(t, content)
	if n := countDiag(res.Diagnostics, config.RuleCommitComment); n != 0 {
		t.Fatalf("trailing explanatory comments must justify COMMIT, got %+v", res.Diagnostics)
	}
}

func TestCal056LeadingCommentOK(t *testing.T) {
	content := `    PROCEDURE DoA@1();
    BEGIN
      // Ensure invoice is saved before external call
      COMMIT();
    END;

    PROCEDURE DoB@2();
    BEGIN
      { Save batch
        progress }
      COMMIT();
    END;

    PROCEDURE DoC@3();
    BEGIN
      { Save batch progress } COMMIT();
    END;
`
	res := runCal056(t, content)
	if n := countDiag(res.Diagnostics, config.RuleCommitComment); n != 0 {
		t.Fatalf("leading explanatory comments must justify COMMIT, got %+v", res.Diagnostics)
	}
}

func TestCal056MarkerSeparatedLeadingCommentOK(t *testing.T) {
	content := `    PROCEDURE DoA@1();
    BEGIN
      // Ensure invoice is saved before external call
      // LCG PSY NAV-12345 01.01.2026 <<
      COMMIT();
    END;

    PROCEDURE DoB@2();
    BEGIN
      // LCG PSY NAV-12345 01.01.2026 <<
      // Save before the long-running external call
      // LCG PSY NAV-12345 01.01.2026 >>
      COMMIT();
    END;
`
	res := runCal056(t, content)
	if n := countDiag(res.Diagnostics, config.RuleCommitComment); n != 0 {
		t.Fatalf("explanatory comment separated by a marker must justify COMMIT, got %+v", res.Diagnostics)
	}
}

func TestCal056MarkerOnlyWarns(t *testing.T) {
	content := `    PROCEDURE DoA@1();
    BEGIN
      // LCG PSY NAV-12345 01.01.2026 <<
      COMMIT();
    END;

    PROCEDURE DoB@2();
    BEGIN
      COMMIT(); // LCG PSY NAV-12345 01.01.2026
    END;
`
	res := runCal056(t, content)
	if n := countDiag(res.Diagnostics, config.RuleCommitComment); n != 2 {
		t.Fatalf("pure change markers are not explanations, want 2 warnings, got %d: %+v", n, res.Diagnostics)
	}
	src := cal056Header + content + cal056Footer
	for _, d := range res.Diagnostics {
		if d.Line != lineOfNth(t, src, "COMMIT();", 1) && d.Line != lineOfNth(t, src, "COMMIT(); // LCG PSY NAV-12345 01.01.2026", 1) {
			t.Fatalf("unexpected CAL056 line %d (diags %+v)", d.Line, res.Diagnostics)
		}
	}
}

func TestCal056BlankLineBetweenCommentAndCommitWarns(t *testing.T) {
	content := `    PROCEDURE DoA@1();
    BEGIN
      // Ensure invoice is saved before external call

      COMMIT();
    END;
`
	res := runCal056(t, content)
	if n := countDiag(res.Diagnostics, config.RuleCommitComment); n != 1 {
		t.Fatalf("blank line must break justification, got %+v", res.Diagnostics)
	}
	src := cal056Header + content + cal056Footer
	wantCal056At(t, res, src, "COMMIT();", 1)
}

func TestCal056EmptyAndCodeCommentsWarn(t *testing.T) {
	content := `    PROCEDURE DoA@1();
    BEGIN
      //
      COMMIT();
    END;

    PROCEDURE DoB@2();
    BEGIN
      {}
      COMMIT();
    END;

    PROCEDURE DoC@3();
    BEGIN
      COMMIT(); //
    END;

    PROCEDURE DoD@4();
    BEGIN
      COMMIT(); {}
    END;
`
	res := runCal056(t, content)
	if n := countDiag(res.Diagnostics, config.RuleCommitComment); n != 4 {
		t.Fatalf("empty leading and trailing comments must not justify COMMIT, got %+v", res.Diagnostics)
	}
}

func TestCal056MemberAndScopedCallsIgnored(t *testing.T) {
	content := `    PROCEDURE UseMember@1();
    BEGIN
      Tx.Commit();
      SomeCodeunit::Commit();
    END;
`
	res := runCal056(t, content)
	if n := countDiag(res.Diagnostics, config.RuleCommitComment); n != 0 {
		t.Fatalf("qualified Commit() calls must be ignored, got %+v", res.Diagnostics)
	}
}

func TestCal056DeclaredCommitIgnored(t *testing.T) {
	content := `    PROCEDURE Shadow@1(Commit@1000 : Boolean);
    VAR
      Commit2@1001 : Boolean;
    BEGIN
      Commit;
      Commit := TRUE;
      Commit2 := Commit;
    END;
`
	res := runCal056(t, content)
	if n := countDiag(res.Diagnostics, config.RuleCommitComment); n != 0 {
		t.Fatalf("'commit' declared in scope must be ignored, got %+v", res.Diagnostics)
	}
}

func TestCal056StringAndCommentTextIgnored(t *testing.T) {
	content := `    PROCEDURE Texts@1();
    BEGIN
      Message('Please run COMMIT(); manually');
      // COMMIT();
      { COMMIT(); }
      DoSomething(); // trailing COMMIT();
    END;
`
	res := runCal056(t, content)
	if n := countDiag(res.Diagnostics, config.RuleCommitComment); n != 0 {
		t.Fatalf("COMMIT inside strings/comments must be ignored, got %+v", res.Diagnostics)
	}
}

func TestCal056NonCallFormsIgnored(t *testing.T) {
	content := `    PROCEDURE NotCalls@1();
    BEGIN
      IF COMMIT THEN
        DoA();
      X := COMMIT;
      COMMIT(5);
    END;
`
	res := runCal056(t, content)
	if n := countDiag(res.Diagnostics, config.RuleCommitComment); n != 0 {
		t.Fatalf("only bare COMMIT; / COMMIT(); call statements are checked, got %+v", res.Diagnostics)
	}
}

func TestCal056TriggerAndProcedure(t *testing.T) {
	src := `OBJECT Table 50561 Cal056 Trigger Commit
{
  OBJECT-PROPERTIES
  {
    Date=01.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
    OnInsert=BEGIN
               COMMIT;
             END;
  }
  FIELDS
  {
    { 1   ;   ;Name              ;Code20         }
  }
  CODE
  {
    PROCEDURE DoWork@1();
    BEGIN
      // Ensure state is saved before the external call
      COMMIT();
      COMMIT();
    END;

    BEGIN
    END.
  }
}
`
	res, err := Process([]byte(src), cal056Config(), nil)
	if err != nil {
		t.Fatalf("Process: %v", err)
	}
	if res.Changed || !bytes.Equal(res.Output, []byte(src)) {
		t.Fatalf("CAL056 must not modify file bytes")
	}
	got := map[int]bool{}
	for _, d := range res.Diagnostics {
		if d.Rule == config.RuleCommitComment {
			got[d.Line] = true
		}
	}
	wantTrigger := lineOfNth(t, src, "COMMIT;", 1)
	wantProc := lineOfNth(t, src, "      COMMIT();\n", 2)
	if len(got) != 2 || !got[wantTrigger] || !got[wantProc] {
		t.Fatalf("expected CAL056 warnings on trigger COMMIT; (line %d) and second procedure COMMIT(); (line %d), got %+v",
			wantTrigger, wantProc, res.Diagnostics)
	}
}

func TestCal056ConfigDisabled(t *testing.T) {
	content := `    PROCEDURE DoA@1();
    BEGIN
      COMMIT();
    END;
`
	src := cal056Header + content + cal056Footer
	res, err := Process([]byte(src), config.AllDisabled(), nil)
	if err != nil {
		t.Fatalf("Process: %v", err)
	}
	if res.Changed || !bytes.Equal(res.Output, []byte(src)) {
		t.Fatalf("disabled rules must not modify bytes")
	}
	if n := countDiag(res.Diagnostics, config.RuleCommitComment); n != 0 {
		t.Fatalf("CAL056 disabled must emit nothing, got %+v", res.Diagnostics)
	}
	// Default() enables CAL056.
	def, err := Process([]byte(src), config.Default(), nil)
	if err != nil {
		t.Fatalf("Process (default): %v", err)
	}
	if n := countDiag(def.Diagnostics, config.RuleCommitComment); n != 1 {
		t.Fatalf("CAL056 must be enabled by default, got %+v", def.Diagnostics)
	}
}

func TestCal056DiffModeSkip(t *testing.T) {
	content := `    PROCEDURE DoA@1();
    BEGIN
      COMMIT();
    END;
`
	src := cal056Header + content + cal056Footer
	res, err := ProcessDiff([]byte(src), []byte(src), cal056Config(), nil)
	if err != nil {
		t.Fatalf("ProcessDiff: %v", err)
	}
	if res.Changed {
		t.Fatalf("identical diff must not change bytes")
	}
	if n := countDiag(res.Diagnostics, config.RuleCommitComment); n != 0 {
		t.Fatalf("untouched procedures (ModeSkip) must not be reported, got %+v", res.Diagnostics)
	}
}

func TestCal056DiffModeFull(t *testing.T) {
	base := cal056Header + `    PROCEDURE DoA@1();
    BEGIN
      X := 1;
    END;
` + cal056Footer
	curr := cal056Header + `    PROCEDURE DoA@1();
    BEGIN
      X := 1;
      COMMIT();
    END;
` + cal056Footer
	res, err := ProcessDiff([]byte(base), []byte(curr), cal056Config(), nil)
	if err != nil {
		t.Fatalf("ProcessDiff: %v", err)
	}
	if res.Changed {
		t.Fatalf("CAL056 must be read-only in diff mode too")
	}
	if n := countDiag(res.Diagnostics, config.RuleCommitComment); n != 1 {
		t.Fatalf("touched small procedure (ModeFull) must report all COMMITs, got %+v", res.Diagnostics)
	}
	wantCal056At(t, res, curr, "COMMIT();", 1)
}

// ModeFull: a pre-existing unjustified COMMIT inside a touched (small)
// procedure is reported even though its own line is unchanged.
func TestCal056DiffModeFullReportsUnchangedCommit(t *testing.T) {
	base := cal056Header + `    PROCEDURE DoA@1();
    BEGIN
      COMMIT();
    END;
` + cal056Footer
	curr := cal056Header + `    PROCEDURE DoA@1();
    BEGIN
      COMMIT();
      X := 2;
    END;
` + cal056Footer
	res, err := ProcessDiff([]byte(base), []byte(curr), cal056Config(), nil)
	if err != nil {
		t.Fatalf("ProcessDiff: %v", err)
	}
	if n := countDiag(res.Diagnostics, config.RuleCommitComment); n != 1 {
		t.Fatalf("ModeFull must scan the whole touched procedure, got %+v", res.Diagnostics)
	}
	wantCal056At(t, res, curr, "COMMIT();", 1)
}

func TestCal056DiffModePartial(t *testing.T) {
	var oldLines strings.Builder
	for i := 0; i < 60; i++ {
		fmt.Fprintf(&oldLines, "      X := X + %d;\n", i)
	}
	// Pre-existing unjustified COMMIT deep in the old body.
	baseProc := "      COMMIT();\n"
	base := cal056Header + "    PROCEDURE Big@1();\n    BEGIN\n" + baseProc + oldLines.String() + `    END;
` + cal056Footer
	curr := cal056Header + "    PROCEDURE Big@1();\n    BEGIN\n" + baseProc + oldLines.String() + `      COMMIT();
    END;
` + cal056Footer

	cfg := cal056Config()
	fscope, err := diffscope.Build([]byte(base), []byte(curr), cfg.Diff.MaxOldFunctionLines)
	if err != nil {
		t.Fatalf("diffscope.Build: %v", err)
	}
	us := fscope.ProcScope(procDeclOf(t, curr, "Big"))
	if us.Mode != diffscope.ModePartial {
		t.Fatalf("expected ModePartial for the big procedure, got %v", us.Mode)
	}

	res, err := ProcessDiff([]byte(base), []byte(curr), cfg, nil)
	if err != nil {
		t.Fatalf("ProcessDiff: %v", err)
	}
	if res.Changed {
		t.Fatalf("CAL056 must be read-only in diff mode too")
	}
	if n := countDiag(res.Diagnostics, config.RuleCommitComment); n != 1 {
		t.Fatalf("ModePartial must report only changed lines, got %+v", res.Diagnostics)
	}
	wantCal056At(t, res, curr, "      COMMIT();\n    END;", 1)
}

// Mixed-case statement and call forms are reported with their exact token span.
func TestCal056MixedCaseExactSpan(t *testing.T) {
	content := `    PROCEDURE MixedStmt@1();
    BEGIN
      Commit;
    END;

    PROCEDURE MixedCall@2();
    BEGIN
      cOmMiT();
    END;
`
	res := runCal056(t, content)
	src := cal056Header + content + cal056Footer
	if n := countDiag(res.Diagnostics, config.RuleCommitComment); n != 2 {
		t.Fatalf("expected 2 CAL056 warnings for mixed-case COMMIT, got %d: %+v", n, res.Diagnostics)
	}
	cases := []struct{ stmt, span string }{
		{"Commit;", "Commit"},
		{"cOmMiT();", "cOmMiT"},
	}
	var got []Diagnostic
	for _, d := range res.Diagnostics {
		if d.Rule == config.RuleCommitComment {
			got = append(got, d)
		}
	}
	for i, c := range cases {
		d := got[i]
		if d.Severity != SeverityWarning || d.Fixed {
			t.Errorf("%q: must be an unfixed warning, got %+v", c.stmt, d)
		}
		if want := lineOfNth(t, src, c.stmt, 1); d.Line != want {
			t.Errorf("%q: line = %d, want %d", c.stmt, d.Line, want)
		}
		start := strings.Index(src, c.stmt)
		if d.Start != start || d.End != start+len(c.span) {
			t.Errorf("%q: span = [%d,%d), want [%d,%d)", c.stmt, d.Start, d.End, start, start+len(c.span))
		}
		if txt := src[d.Start:d.End]; txt != c.span {
			t.Errorf("%q: span text = %q, want %q", c.stmt, txt, c.span)
		}
	}
}

// Lowercase text, comments and longer identifiers that merely contain the word
// "commit" are never call statements.
func TestCal056CommitSubstringsIgnored(t *testing.T) {
	content := `    PROCEDURE Texts@1();
    BEGIN
      Message('commit');
      // commit
      { commit }
      CommitDate := 1;
      Tx.commit;
    END;
`
	res := runCal056(t, content)
	if n := countDiag(res.Diagnostics, config.RuleCommitComment); n != 0 {
		t.Fatalf("'commit' inside text, comments or identifiers must not be reported, got %+v", res.Diagnostics)
	}
}

// A local variable named Commit shadows the built-in only in its own procedure.
func TestCal056LocalVarShadowIsPerProcedure(t *testing.T) {
	content := `    PROCEDURE Shadowed@1();
    VAR
      Commit@1000 : Boolean;
    BEGIN
      Commit;
    END;

    PROCEDURE NotShadowed@2();
    BEGIN
      COMMIT;
    END;
`
	res := runCal056(t, content)
	if n := countDiag(res.Diagnostics, config.RuleCommitComment); n != 1 {
		t.Fatalf("expected exactly 1 CAL056 warning (only the unshadowed COMMIT), got %+v", res.Diagnostics)
	}
	src := cal056Header + content + cal056Footer
	wantCal056At(t, res, src, "COMMIT;", 1)
}

// procDeclOf locates a CODE procedure by name in a parsed object file.
func procDeclOf(t *testing.T, src, name string) *cal.ProcDecl {
	t.Helper()
	obj, err := objectfile.Parse([]byte(src))
	if err != nil {
		t.Fatalf("objectfile.Parse: %v", err)
	}
	cs := cal.ParseCodeSection(obj.Code.Raw)
	for _, p := range cs.Procedures {
		if strings.EqualFold(p.Name, name) {
			return p
		}
	}
	t.Fatalf("procedure %q not found", name)
	return nil
}
