package rules

import (
	"strings"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/objectfile"
)

func runCommentRules(body string, changed map[int]bool) (string, []Diagnostic) {
	cfg := config.Default()
	obj := &objectfile.ObjectFile{Raw: body}
	return applyCommentRules(body, changed, cfg, obj, 0)
}

func TestCommentsStandaloneBlockRemovedInlineKept(t *testing.T) {
	in := "BEGIN\r\n" +
		"  { legacy note }\r\n" + // standalone single-line block -> removed
		"  IF FlagL THEN\r\n" +
		"    Do(FALSE {OzonOnly});\r\n" + // inline block -> kept untouched
		"  {\r\n" +
		"    multi\r\n" +
		"    line\r\n" +
		"  }\r\n" + // standalone multi-line block -> removed
		"END;\r\n"
	want := "BEGIN\r\n" +
		"  IF FlagL THEN\r\n" +
		"    Do(FALSE {OzonOnly});\r\n" +
		"END;\r\n"
	got, diags := runCommentRules(in, nil)
	if got != want {
		t.Fatalf("block comments\n got: %q\nwant: %q", got, want)
	}
	if !hasDiag(diags, SeverityInfo, "removed 1 commented-out") && !hasDiag(diags, SeverityInfo, "standalone block comment") {
		t.Errorf("expected block removal diagnostic, got %+v", diags)
	}
}

func TestCommentsCodeLinesRemovedExplanatoryKept(t *testing.T) {
	in := "BEGIN\r\n" +
		"  // OldVal := 1;\r\n" + // removed (:=)
		"  // DoCleanup();\r\n" + // removed (call line, ;)
		"  // IF Cond THEN\r\n" + // removed (keyword start)
		"  // EXIT;\r\n" + // removed (trailing ;)
		"  // Total per line\r\n" + // kept
		"  // CAL020: zero-arg calls including TODAY() get ()\r\n" + // kept
		"  Do(); // trailing commented := 1;\r\n" + // kept (not pure comment line)
		"END;\r\n"
	want := "BEGIN\r\n" +
		"  // Total per line\r\n" +
		"  // CAL020: zero-arg calls including TODAY() get ()\r\n" +
		"  Do(); // trailing commented := 1;\r\n" +
		"END;\r\n"
	got, diags := runCommentRules(in, nil)
	if got != want {
		t.Fatalf("commented code\n got: %q\nwant: %q", got, want)
	}
	if !hasDiag(diags, SeverityInfo, "removed 4 commented-out code line(s)") {
		t.Errorf("expected count-4 diagnostic, got %+v", diags)
	}
}

func TestCommentsKeepPrefixProtection(t *testing.T) {
	in := "BEGIN\r\n" +
		"  // - keep: Old := 1;\r\n" + // protected by keepCommentPrefix despite :=
		"  //- keep too;\r\n" +
		"  // Removed := 2;\r\n" +
		"END;\r\n"
	want := "BEGIN\r\n" +
		"  // - keep: Old := 1;\r\n" +
		"  //- keep too;\r\n" +
		"END;\r\n"
	got, _ := runCommentRules(in, nil)
	if got != want {
		t.Fatalf("keep prefix\n got: %q\nwant: %q", got, want)
	}
}

func TestCommentsMarkerPairEmpty(t *testing.T) {
	in := "BEGIN\r\n" +
		"  // LCG PSY NAV-46641 23.11.2026 <<\r\n" +
		"  // OldCode := 1;\r\n" +
		"  { dead block }\r\n" +
		"  // LCG PSY NAV-46641 23.11.2026 >>\r\n" +
		"  Do();\r\n" +
		"END;\r\n"
	want := "BEGIN\r\n" +
		"  Do();\r\n" +
		"END;\r\n"
	got, diags := runCommentRules(in, nil)
	if got != want {
		t.Fatalf("empty marker pair\n got: %q\nwant: %q", got, want)
	}
	if !hasDiag(diags, SeverityInfo, "empty code-marker pair") {
		t.Errorf("expected pair removal diagnostic, got %+v", diags)
	}
}

func TestCommentsMarkerPairWithCodeKept(t *testing.T) {
	in := "BEGIN\r\n" +
		"  // LCG PSY NAV-46638 27.10.2026 <<\r\n" +
		"  Active();\r\n" +
		"  // LCG PSY NAV-46638 27.10.2026 >>\r\n" +
		"END;\r\n"
	got, _ := runCommentRules(in, nil)
	if got != in {
		t.Fatalf("marker pair with live code must stay:\n got: %q", got)
	}
}

func TestCommentsMarkerPairWithProtectedCommentKept(t *testing.T) {
	in := "BEGIN\r\n" +
		"  // LCG IR STR14758 20.08.2020 <<\r\n" +
		"  // - why this stays\r\n" +
		"  // LCG IR STR14758 20.08.2020 >>\r\n" +
		"END;\r\n"
	got, _ := runCommentRules(in, nil)
	if got != in {
		t.Fatalf("protected comment must keep the marker pair:\n got: %q", got)
	}
}

func TestCommentsUnmatchedMarkersKept(t *testing.T) {
	in := "BEGIN\r\n" +
		"  // LCG AL STR119 17.09.2008\r\n" + // no direction
		"  // LCG PSY NAV-1 01.01.2020 <<\r\n" + // never closed
		"  Run();\r\n" +
		"END;\r\n"
	got, _ := runCommentRules(in, nil)
	if got != in {
		t.Fatalf("unmatched markers must be kept:\n got: %q", got)
	}
}

func TestCommentsInnerNestedTagLinesRemovedTask5A(t *testing.T) {
	in := "BEGIN\r\n" +
		"  // VALIDATE(\"Task ID\", 0);//STR13513\r\n" + // removed: nested tag after call
		"  // SalesHeaderExt.MODIFY(FALSE);\r\n" + // removed: method call line
		"  //IF SalesHeaderExt.GET(\"Document Type\", \"No.\") THEN BEGIN //STR13513\r\n" + // removed: IF..THEN + nested tag
		"  // SalesHeaderExt.MODIFY(TRUE); //STR13513 ANTONB 18.05.2020 SalesHeaderExt. переносится в rec\r\n" + // removed: call + nested tag note
		"  //END;\r\n" + // removed: END;
		"  //IF (_CustFilter = '')\r\n" + // removed: multi-line IF condition
		"  //THEN SQLBigText.ADDTEXT('  ,@CustomerNo = '''' ')\r\n" + // removed: THEN + call
		"  // https://example.com/a;\r\n" + // kept: URL, not code
		"  // if we want to explain something\r\n" + // kept: prose
		"  // then we continue with next step\r\n" + // kept: prose
		"  // - VALIDATE(\"Task ID\", 0);//STR13513\r\n" + // kept: keepCommentPrefix
		"END;\r\n"
	want := "BEGIN\r\n" +
		"  // https://example.com/a;\r\n" +
		"  // if we want to explain something\r\n" +
		"  // then we continue with next step\r\n" +
		"  // - VALIDATE(\"Task ID\", 0);//STR13513\r\n" +
		"END;\r\n"
	got, diags := runCommentRules(in, nil)
	if got != want {
		t.Fatalf("task 5A commented code\n got: %q\nwant: %q", got, want)
	}
	if !hasDiag(diags, SeverityInfo, "removed 7 commented-out code line(s)") {
		t.Errorf("expected count-7 diagnostic, got %+v", diags)
	}
	// Idempotency: second run changes nothing and stays silent.
	again, diags2 := runCommentRules(got, nil)
	if again != want {
		t.Fatalf("task 5A not idempotent:\n got: %q", again)
	}
	if len(diags2) != 0 {
		t.Errorf("second task 5A run must be silent, got %+v", diags2)
	}
}

func TestCommentsTask5APartialModeGate(t *testing.T) {
	in := "BEGIN\r\n" +
		"  // VALIDATE(\"Task ID\", 0);//STR13513\r\n" + // line 2 changed -> removed
		"  //IF (_CustFilter = '')\r\n" + // line 3 unchanged -> kept
		"  //THEN SQLBigText.ADDTEXT('  ,@CustomerNo = '''' ')\r\n" + // line 4 changed -> removed
		"END;\r\n"
	changed := map[int]bool{2: true, 4: true}
	got, _ := runCommentRules(in, changed)
	if strings.Contains(got, "VALIDATE(\"Task ID\"") || strings.Contains(got, "THEN SQLBigText") {
		t.Errorf("changed commented code must be removed:\n%s", got)
	}
	if !strings.Contains(got, "//IF (_CustFilter = '')") {
		t.Errorf("unchanged commented code must stay in partial mode:\n%s", got)
	}
}

func TestStripInnerLineComment(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{`VALIDATE("Task ID", 0);//STR13513`, `VALIDATE("Task ID", 0);`},
		{`SalesHeaderExt.MODIFY(TRUE); //STR13513 ANTONB 18.05.2020`, `SalesHeaderExt.MODIFY(TRUE);`},
		{`Do('a // b'); //tag`, `Do('a // b');`},             // "//" inside quotes ignored
		{`Do("a // b"); //tag`, `Do("a // b");`},             // "//" inside quotes ignored
		{`Do('it''s ok'); //tag`, `Do('it''s ok');`},         // '' escape inside quotes
		{`https://example.com/a;`, `https://example.com/a;`}, // URL preserved
		{`see http://x; // note`, `see http://x;`},           // URL kept, later tag cut
		{`no comment here`, `no comment here`},               // untouched
	} {
		if got := stripInnerLineComment(tc.in); got != tc.want {
			t.Errorf("stripInnerLineComment(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestCommentsChangedLinesGate(t *testing.T) {
	in := "BEGIN\r\n" +
		"  // Old := 1;\r\n" + // line 2 unchanged -> kept
		"  // New := 2;\r\n" + // line 3 changed -> removed
		"END;\r\n"
	changed := map[int]bool{1: true, 3: true, 4: true}
	got, _ := runCommentRules(in, changed)
	if !strings.Contains(got, "// Old := 1;") {
		t.Errorf("unchanged old comment must stay:\n%s", got)
	}
	if strings.Contains(got, "// New := 2;") {
		t.Errorf("changed commented code must be removed:\n%s", got)
	}
}

func TestCommentsIdempotent(t *testing.T) {
	in := "BEGIN\r\n" +
		"  { note }\r\n" +
		"  // Gone := 1;\r\n" +
		"  // LCG PSY NAV-46641 23.11.2026 <<\r\n" +
		"  // Doomed();\r\n" +
		"  // LCG PSY NAV-46641 23.11.2026 >>\r\n" +
		"  Keep();\r\n" +
		"END;\r\n"
	first, _ := runCommentRules(in, nil)
	if first == in {
		t.Fatalf("first run must remove dead comments/markers, got unchanged input:\n%q", first)
	}
	second, diags2 := runCommentRules(first, nil)
	if second != first {
		t.Fatalf("not idempotent:\nfirst:  %q\nsecond: %q", first, second)
	}
	if len(diags2) != 0 {
		t.Errorf("second run must be silent, got %+v", diags2)
	}
}

// Task 6.3 rule 1: content inside {...} is never re-indented / re-spaced,
// even when the block shares lines with code (inline) or CAL035 is off.
func TestBlockContentNeverRetouched(t *testing.T) {
	body := "BEGIN\r\n" +
		"  X := 1 { inline block\r\n" +
		"        with   := messy;   spacing\r\n" +
		"        };\r\n" +
		"      Do();\r\n" +
		"END;\r\n"

	indented, _ := applyIndentation(body, 0, 2, true)
	for _, frag := range []string{"        with   := messy;   spacing", "        };"} {
		if !strings.Contains(indented, frag) {
			t.Errorf("block interior was re-indented, missing %q in:\n%s", frag, indented)
		}
	}
	// Review fix 1: line immediately AFTER the block comment must still be formatted!
	if !strings.Contains(indented, "\r\n  Do();\r\n") {
		t.Errorf("code line after block comment must be re-indented, got:\n%s", indented)
	}
	spaced, _ := applySpacing(body, nil)
	if !strings.Contains(spaced, "with   := messy;   spacing") {
		t.Errorf("block interior was re-spaced:\n%s", spaced)
	}
	blanks, _ := applyBlankLinesAndSemicolons(body, nil)
	if !strings.Contains(blanks, "with   := messy;   spacing") {
		t.Errorf("block interior damaged by blank-line pass:\n%s", blanks)
	}
}

// Review fix 1: inline {...} on a BEGIN line must NOT skip indentation/spacing
// for that line or for the code line immediately following it.
func TestInlineBlockCommentDoesNotBreakFollowingLineFormatting(t *testing.T) {
	body := "BEGIN\r\n" +
		"      IF CodeP>0 { inline } THEN BEGIN\r\n" +
		"  TotalL:=CodeP;\r\n" +
		"      END;\r\n" +
		"END;\r\n"
	spaced, _ := applySpacing(body, nil)
	indented, _ := applyIndentation(spaced, 0, 2, true)
	want := "BEGIN\r\n" +
		"  IF CodeP > 0 { inline } THEN BEGIN\r\n" +
		"    TotalL := CodeP;\r\n" +
		"  END;\r\n" +
		"END;\r\n"
	if indented != want {
		t.Fatalf("inline block comment broke formatting:\n got: %q\nwant: %q", indented, want)
	}
}

// Review fix 6: a directionless single-line marker ("// LCG ...") must NOT
// close an earlier "<<" marker with the same tag; remapped changedLines must
// accurately allow removing an empty pair after earlier lines are deleted.
func TestDirectionlessMarkerDoesNotCloseOpenPair(t *testing.T) {
	in := "BEGIN\r\n" +
		"  // LCG AL STR119 17.09.2008 <<\r\n" +
		"  // LCG AL STR119 17.09.2008\r\n" +
		"  Run();\r\n" +
		"END;\r\n"
	got, _ := runCommentRules(in, nil)
	if got != in {
		t.Fatalf("directionless marker must not close << pair:\n got: %q\nwant: %q", got, in)
	}
}

func TestEmptyMarkerPairAfterEarlierDeletionInPartialMode(t *testing.T) {
	in := "BEGIN\r\n" +
		"  // RemovedBefore := 1;\r\n" + // line 2 (changed, removed)
		"  // LCG PSY NAV-99 01.01.2026 <<\r\n" + // line 3 (changed)
		"  // DeadInside := 2;\r\n" + // line 4 (changed, removed)
		"  // LCG PSY NAV-99 01.01.2026 >>\r\n" + // line 5 (changed)
		"  Keep();\r\n" +
		"END;\r\n"
	changed := map[int]bool{2: true, 3: true, 4: true, 5: true}
	got, _ := runCommentRules(in, changed)
	want := "BEGIN\r\n" +
		"  Keep();\r\n" +
		"END;\r\n"
	if got != want {
		t.Fatalf("remapped changedLines failed to remove empty pair:\n got: %q\nwant: %q", got, want)
	}
}

// Review fix 4: marker pair wrapping an empty CASE must be removed in a single
// pass (idempotent), not only on a second run.
func TestMarkerPairWrappingEmptyCaseRemovedInSinglePass(t *testing.T) {
	src := `OBJECT Codeunit 50041 Marker Empty Case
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
    PROCEDURE Run@1(X@1000 : Integer);
    BEGIN
      // LCG PSY NAV-46641 23.11.2026 <<
      CASE X OF
        1: ;
      END;
      // LCG PSY NAV-46641 23.11.2026 >>
      MESSAGE('%1', X);
    END;

    BEGIN
    END.
  }
}
`
	res1, out1 := processTestObject(t, src)
	if strings.Contains(out1, "NAV-46641") || strings.Contains(out1, "CASE") {
		t.Errorf("empty CASE and surrounding markers must be removed on first run:\n%s", out1)
	}
	res2, err := Process(res1.Output, config.Default(), testWorkspace(t))
	if err != nil {
		t.Fatal(err)
	}
	if res2.Changed {
		t.Errorf("second pass must be idempotent, got diff:\n%s", string(res2.Output))
	}
}

func TestCommentsDisabledKeepsEverything(t *testing.T) {
	cfg, err := config.Parse([]byte(`{"rules":{"CAL035":{"enabled":false}}}`))
	if err != nil {
		t.Fatal(err)
	}
	res, err := Process([]byte(commentFixtureObject), cfg, testWorkspace(t))
	if err != nil {
		t.Fatal(err)
	}
	o := string(res.Output)
	if !strings.Contains(o, "// Deprecated := 1;") || !strings.Contains(o, "{ old vendor note }") {
		t.Errorf("with CAL035 disabled comments must survive:\n%s", o)
	}
}

const commentFixtureObject = `OBJECT Codeunit 50039 Comments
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
    PROCEDURE Run@1(CodeP@1000 : Integer);
    VAR
      TotalL@1001 : Integer;
    BEGIN
      { old vendor note }
      // Deprecated := 1;
      // - keep this explanation
      // LCG PSY NAV-46641 23.11.2026 <<
      // RemovedCall();
      // LCG PSY NAV-46641 23.11.2026 >>
      IF CodeP > 0 { inline } THEN
        TotalL := CodeP;
      MESSAGE('%1', TotalL);
    END;

    BEGIN
    END.
  }
}
`

func TestCommentsEndToEnd(t *testing.T) {
	_, out := processTestObject(t, commentFixtureObject)

	if strings.Contains(out, "old vendor note") {
		t.Errorf("standalone block must be removed:\n%s", out)
	}
	if strings.Contains(out, "Deprecated :=") || strings.Contains(out, "RemovedCall") {
		t.Errorf("commented code must be removed:\n%s", out)
	}
	if strings.Contains(out, "NAV-46641") {
		t.Errorf("empty marker pair must be removed:\n%s", out)
	}
	if !strings.Contains(out, "// - keep this explanation") {
		t.Errorf("protected comment must survive:\n%s", out)
	}
	if !strings.Contains(out, "CodeP > 0 { inline }") {
		t.Errorf("inline block must survive untouched:\n%s", out)
	}
	// Pipeline still formats everything else.
	if !strings.Contains(out, "IF CodeP > 0 { inline } THEN") {
		t.Errorf("unexpected formatting:\n%s", out)
	}
}
