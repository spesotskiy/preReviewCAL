package rules

import (
	"bytes"
	"fmt"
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

// cmtBody builds a CRLF procedure body with the given lines between BEGIN and END;.
func cmtBody(lines ...string) string {
	var b strings.Builder
	b.WriteString("BEGIN\r\n")
	for _, l := range lines {
		b.WriteString(l + "\r\n")
	}
	b.WriteString("END;\r\n")
	return b.String()
}

func runCommentRulesWith(body string, changed map[int]bool, cfg *config.Config) (string, []Diagnostic) {
	obj := &objectfile.ObjectFile{Raw: body}
	return applyCommentRules(body, changed, cfg, obj, 0)
}

func TestCommentsClassifierRemovesCommentedCode(t *testing.T) {
	code := []string{
		"  // OldVal := 1;",
		"  // NumberArr[2] := SalesHeader.\"Job No.\";",
		"  // IF STRPOS(Rec.\"Package Code\",'*') > 0 THEN BEGIN",
		"  // IF GenJnlLine.Amount <= 0 THEN",
		"  // IF NOT FADeprBook.GET(FA.\"No.\",TaxRegisterSetup.\"Tax Depreciation Book\") THEN",
		"  // ELSE",
		"  // END;",
		"  // END ELSE BEGIN",
		"  // MODIFY;",
		"  // UpdateLineBalance;",
		"  // SetPoints(Direction::Backward);",
		"  // ResourceFindCost.RUN(ResCost);",
		"  // EVALUATE(Type,GetNextParam(ParamString));",
		"  // УдалитьГТД()",
		"  // A.B.C(1, 2)",
		"  // CheckLedgEntry2.SETRANGE(\"Bank Account No.\",GenJnlLine.\"Account No.\")",
		"  // UNTIL Rec.NEXT() = 0",
		"  // IF (_CustFilter = '')",
		"  // THEN SQLBigText.ADDTEXT('  ,@CustomerNo = '''' ')",
		"  // VALIDATE(\"Task ID\", 0);//STR13513",
	}
	in := cmtBody(code...)
	got, diags := runCommentRules(in, nil)
	if want := "BEGIN\r\nEND;\r\n"; got != want {
		t.Fatalf("single-line commented code\n got: %q\nwant: %q", got, want)
	}
	if !hasDiag(diags, SeverityInfo, fmt.Sprintf("removed %d commented-out code line(s)", len(code))) {
		t.Errorf("expected count-%d diagnostic, got %+v", len(code), diags)
	}
}

var commentProseLines = []string{
	"// The OnRunPreview event expects subscriber following template: Result := <Codeunit>.RUN",
	"// If we can't get both entries then the application is not a real application or a date compression might have been done",
	"// If not exists then get the day after the last period of opened fiscal year",
	`// If "Applied Amount" and Difference have the same sign, then this is an overpayment situation.`,
	`// If "Bill-To Customer" is the same and Sales Header exists then do not consider amount in credit limit calculation`,
	"// If comparison used <=, it messes up the calculations",
	"// If the CRM Unit Group contains > 1 Units, fail",
	"// If quote no. is NOT empty that means this sales header came from an existing quote",
	`// "Start Date" passed in needs to be adjusted based on the Deferral Code's Start Date setting;`,
	`// Example of SearchText = "Search string ''";`,
	"// Returns FALSE if CRMSystemuser.FINDFIRST throws an exception, e.g. due to wrong credentials;",
	"// Base the customer config template off the first customer template with currency code '' (LCY);",
	"// IMPORTSTREAM(stream,description, mime-type,filename)",
	"// SORTING(No.) WHERE(No=FILTER(01121212..01454545|31669966),Balance Due=FILTER(>0))",
	"// ID1 (IDentification 1)",
	"// becomes  ((No ge '01121212' and No le '01445544') or No eq '10000') and ((Name eq 'bob') and Name eq 'frank')",
	"// IF (<CAPTIONAREA> = 1) <DIMCAPTIONTYPE>,<DIMCAPTIONREF>",
	"// <DataType>   := [Integer]",
	"// '0' -> Currency Result := Local Currency Code",
	`// NameStartChar ::= ":" | [A-Z] | "_" | [a-z]`,
	"// <PeriodFormula> ::= <signed integer> <formula> | blank",
	"// Deprecated: OldVal := 1;",
	"// LANGUAGE",
	"// file.txt",
	"// v1.2",
	"// Note (see spec",
	"// for details)",
	"// If customer is blocked, skip this check",
	"// Total per line",
	"// CAL020: zero-arg calls including TODAY() get ()",
	"// see manual (v2)",
	"// see manual for details",
	"// total amount (net)",
	"// For backward compatibility",
	"// With this flag enabled",
	"// Case when order is empty",
	"// Begin processing orders",
	"// 'SalesHeader' т.к. переиспользуется JSON структура запроса 'GTD_REVERT'",
}

func TestCommentsClassifierKeepsProseAlone(t *testing.T) {
	for _, line := range commentProseLines {
		in := cmtBody("  " + line)
		got, diags := runCommentRules(in, nil)
		if got != in {
			t.Errorf("prose %q must stay:\n got: %q", line, got)
		}
		if len(diags) != 0 {
			t.Errorf("prose %q must not produce diagnostics, got %+v", line, diags)
		}
	}
}

func TestCommentsClassifierKeepsAdjacentProse(t *testing.T) {
	var lines []string
	for _, line := range commentProseLines {
		lines = append(lines, "  "+line)
	}
	in := cmtBody(lines...)
	got, diags := runCommentRules(in, nil)
	if got != in {
		t.Errorf("adjacent prose run must stay intact:\n got: %s", got)
	}
	if len(diags) != 0 {
		t.Errorf("adjacent prose must not produce diagnostics, got %+v", diags)
	}
}

func TestCommentsClassifierMultiLineStatements(t *testing.T) {
	for _, tc := range []struct {
		name  string
		lines []string
		want  string
		count int
	}{
		{
			name: "multi-line call with explanation",
			lines: []string{
				"  // Keep this explanation",
				"  // SalesLine.SETFILTER(",
				"  // \"Document No.\",",
				"  // '%1|%2',",
				"  // DocNo1,",
				"  // DocNo2);",
				"  Do();",
			},
			want:  "BEGIN\r\n  // Keep this explanation\r\n  Do();\r\nEND;\r\n",
			count: 5,
		},
		{
			name: "multi-line assignment and multi-line IF",
			lines: []string{
				"  // Total :=",
				"  // Amount1 +",
				"  // Amount2;",
				"  // IF (A = 1) AND",
				"  // (B = 2) THEN",
				"  Do();",
			},
			want:  "BEGIN\r\n  Do();\r\nEND;\r\n",
			count: 5,
		},
		{
			name: "marker pair around multi-line call",
			lines: []string{
				"  // LCG PSY NAV-1 01.01.2026 <<",
				"  // SalesLine.SETFILTER(",
				"  // DocNo2);",
				"  // LCG PSY NAV-1 01.01.2026 >>",
				"  Do();",
			},
			want:  "BEGIN\r\n  Do();\r\nEND;\r\n",
			count: 2,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := cmtBody(tc.lines...)
			got, diags := runCommentRules(in, nil)
			if got != tc.want {
				t.Fatalf("got %q\nwant %q", got, tc.want)
			}
			if tc.count > 0 && !hasDiag(diags, SeverityInfo, fmt.Sprintf("removed %d commented-out code line(s)", tc.count)) &&
				!hasDiag(diags, SeverityInfo, "empty code-marker pair") {
				t.Errorf("expected removal diagnostic, got %+v", diags)
			}
			again, diags2 := runCommentRules(got, nil)
			if again != got || len(diags2) != 0 {
				t.Errorf("second run must be a silent no-op, got %q / %+v", again, diags2)
			}
		})
	}
}

func TestCommentsClassifierMultiLinePartialMode(t *testing.T) {
	in := cmtBody(
		"  // SalesLine.SETFILTER(",
		"  // \"Document No.\",",
		"  // DocNo2);",
		"  Do();",
	)
	got, _ := runCommentRules(in, map[int]bool{2: true, 3: true})
	if got != in {
		t.Errorf("multi-line group with an unchanged line must stay:\n got: %q", got)
	}
	got, diags := runCommentRules(in, map[int]bool{2: true, 3: true, 4: true})
	if want := "BEGIN\r\n  Do();\r\nEND;\r\n"; got != want {
		t.Errorf("fully changed multi-line group must go:\n got: %q\nwant: %q", got, want)
	}
	if !hasDiag(diags, SeverityInfo, "removed 3 commented-out code line(s)") {
		t.Errorf("expected count-3 diagnostic, got %+v", diags)
	}
}

func TestCommentsClassifierIdempotentAcrossRemovedLines(t *testing.T) {
	for _, lines := range [][]string{
		{"  // Foo(", "  // LCG PSY NAV-1 01.01.2026 <<", "  // LCG PSY NAV-1 01.01.2026 >>", "  // bar);"},
		{"  // Foo(", "  { note }", "  // bar);"},
	} {
		in := cmtBody(lines...)
		first, _ := runCommentRules(in, nil)
		second, diags2 := runCommentRules(first, nil)
		if second != first || len(diags2) != 0 {
			t.Errorf("second pass must not change %q:\nfirst:  %q\nsecond: %q\ndiags:  %+v", lines, first, second, diags2)
		}
	}
}

func TestCommentsClassifierSelectionByPattern(t *testing.T) {
	custom := config.Default()
	custom.Comments.CommentedCodePattern = "(?i)^TODO-CODE"
	in := cmtBody("  // TODO-CODE Foo();", "  // OldVal := 1;", "  // IF (A = 1)")
	got, diags := runCommentRulesWith(in, nil, custom)
	if want := cmtBody("  // OldVal := 1;", "  // IF (A = 1)"); got != want {
		t.Errorf("custom commentedCodePattern must keep line matching:\n got: %q\nwant: %q", got, want)
	}
	if !hasDiag(diags, SeverityInfo, "removed 1 commented-out code line(s)") {
		t.Errorf("expected count-1 diagnostic, got %+v", diags)
	}

	legacy := config.Default()
	legacy.Comments.CommentedCodePattern = config.LegacyDefaultCommentedCodePattern
	in = cmtBody("  // Deprecated: OldVal := 1;", "  // OldVal := 1;")
	got, _ = runCommentRulesWith(in, nil, legacy)
	if want := cmtBody("  // Deprecated: OldVal := 1;"); got != want {
		t.Errorf("legacy default pattern must use the new classifier:\n got: %q\nwant: %q", got, want)
	}
}

func TestCommentsClassifierSingleLineCodeTable(t *testing.T) {
	for _, line := range []string{
		"OldVal := 1;",
		"IF Cond THEN",
		"DoCleanup();",
		"EXIT;",
		"Rec.FINDFIRST();",
		"УдалитьГТД()",
		"A.B.C(1, 2)",
		"UNTIL Rec.NEXT() = 0",
		"END ELSE BEGIN",
	} {
		in := cmtBody("  // "+line, "  Do();")
		got, diags := runCommentRules(in, nil)
		if want := cmtBody("  Do();"); got != want {
			t.Errorf("commented code %q must be removed:\n got: %q\nwant: %q", line, got, want)
		}
		if len(diags) != 1 || diags[0].Rule != config.RuleCommentedCode || diags[0].Line != 2 ||
			!hasDiag(diags, SeverityInfo, "removed 1 commented-out code line(s)") {
			t.Errorf("commented code %q: want one CAL035 diagnostic on line 2, got %+v", line, diags)
		}
	}
}

func TestCommentsParserVersusCustomPatternExact(t *testing.T) {
	in := cmtBody(
		"  // SalesLine.SETFILTER(",
		"  // \"Document No.\",",
		"  // DocNo2);",
		"  Do();",
		"  // OldVal := 1;",
	)
	got, diags := runCommentRulesWith(in, nil, config.Default())
	if want := "BEGIN\r\n  Do();\r\nEND;\r\n"; got != want {
		t.Errorf("parser must remove the multi-line call and the assignment:\n got: %q\nwant: %q", got, want)
	}
	if len(diags) != 2 || diags[0].Line != 2 || diags[1].Line != 6 ||
		!hasDiag(diags[:1], SeverityInfo, "removed 3 commented-out code line(s)") ||
		!hasDiag(diags[1:], SeverityInfo, "removed 1 commented-out code line(s)") {
		t.Errorf("expected separate diagnostics for the call and assignment, got %+v", diags)
	}

	custom := config.Default()
	custom.Comments.CommentedCodePattern = `(?i)^SalesLine\.SETFILTER\(`
	want := cmtBody("  // \"Document No.\",", "  // DocNo2);", "  Do();", "  // OldVal := 1;")
	got, diags = runCommentRulesWith(in, nil, custom)
	if got != want {
		t.Errorf("custom pattern must match only the line it covers:\n got: %q\nwant: %q", got, want)
	}
	if !hasDiag(diags, SeverityInfo, "removed 1 commented-out code line(s)") {
		t.Errorf("expected count-1 diagnostic, got %+v", diags)
	}
	again, diags2 := runCommentRulesWith(got, nil, custom)
	if again != got || len(diags2) != 0 {
		t.Errorf("second custom pass must be a silent no-op, got %q / %+v", again, diags2)
	}
}

func TestCommentsBuiltinClassifierValuesUseParser(t *testing.T) {
	in := cmtBody("  // SalesLine.SETFILTER(", "  // DocNo2);", "  Do();")
	want := "BEGIN\r\n  Do();\r\nEND;\r\n"
	for _, pattern := range []string{"", config.DefaultCommentedCodePattern, config.LegacyDefaultCommentedCodePattern} {
		cfg := config.Default()
		cfg.Comments.CommentedCodePattern = pattern
		if got, _ := runCommentRulesWith(in, nil, cfg); got != want {
			t.Errorf("built-in commentedCodePattern %.20q must use the parser:\n got: %q\nwant: %q", pattern, got, want)
		}
	}
}

func TestCommentsFalsePositiveGuards(t *testing.T) {
	for _, tc := range []struct {
		name  string
		lines []string
	}{
		{"prose", []string{"  // Total per line", "  // If not exists then get the day after the last period", "  // For backward compatibility"}},
		{"url", []string{"  // See https://intranet.example/Rec.FINDFIRST();", "  // https://example.com/docs/Doc.SETRANGE(No, 1);", "  // Rec.GET(https://example.com/a);"}},
		{"protected", []string{"  // - OldVal := 1;", "  //- DoCleanup();", "  // - IF Cond THEN"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := cmtBody(append(tc.lines, "  Do();")...)
			got, diags := runCommentRules(in, nil)
			if got != in {
				t.Errorf("%s comments must stay:\n got: %q\nwant: %q", tc.name, got, in)
			}
			if len(diags) != 0 {
				t.Errorf("%s comments must not produce diagnostics, got %+v", tc.name, diags)
			}
			again, diags2 := runCommentRules(got, nil)
			if again != got || len(diags2) != 0 {
				t.Errorf("second run must be a silent no-op, got %q / %+v", again, diags2)
			}
		})
	}
}

func TestCommentsInvalidCustomPatternRemovesNothing(t *testing.T) {
	broken := config.Default()
	broken.Comments.CommentedCodePattern = "(["
	in := cmtBody("  // OldVal := 1;", "  // SalesLine.SETFILTER(", "  // DocNo2);", "  Do();")
	got, diags := runCommentRulesWith(in, nil, broken)
	if got != in || len(diags) != 0 {
		t.Errorf("invalid custom pattern must not remove anything:\n got: %q\n%+v", got, diags)
	}
}

const classifierFixtureObject = `OBJECT Codeunit 50042 Comment Classifier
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
      // Keep this explanation
      // SalesLine.SETFILTER(
      // "Document No.",
      // '%1|%2',
      // DocNo1,
      // DocNo2);
      // If not exists then get the day after the last period of opened fiscal year
      // Deprecated: OldVal := 1;
      // Total :=
      // Amount1 +
      // Amount2;
      // IF (<CAPTIONAREA> = 1) <DIMCAPTIONTYPE>,<DIMCAPTIONREF>
      IF CodeP > 0 THEN
        TotalL := CodeP;
      MESSAGE('%1', TotalL);
    END;

    BEGIN
    END.
  }
}
`

func TestCommentsClassifierAnalyzeFixParityAndIdempotency(t *testing.T) {
	ws := testWorkspace(t)
	cfg := config.Default()
	src := []byte(classifierFixtureObject)

	fixRes, err := ProcessWithOptions(src, cfg, ws, ProcessOptions{Mode: ModeFix})
	if err != nil {
		t.Fatalf("ModeFix: %v", err)
	}
	out := string(fixRes.Output)
	for _, frag := range []string{"// Keep this explanation", "// If not exists then get the day", "// Deprecated: OldVal := 1;", "// IF (<CAPTIONAREA> = 1)"} {
		if !strings.Contains(out, frag) {
			t.Errorf("prose or protected comment %q must survive:\n%s", frag, out)
		}
	}
	for _, frag := range []string{"SETFILTER", "DocNo2", "Amount1", "Total :="} {
		if strings.Contains(out, frag) {
			t.Errorf("commented-out code %q must be removed:\n%s", frag, out)
		}
	}

	analysis := analyzeMode(t, src, cfg, ws)
	if !hasDiagForRule(analysis.Diagnostics, config.RuleCommentedCode) {
		t.Fatalf("expected a CAL035 diagnostic in ModeAnalyze, got %+v", analysis.Diagnostics)
	}
	edits := collectFixEditsByRule(analysis.Diagnostics, config.RuleCommentedCode)
	if got := ApplyTextEditsBytes(src, edits); !bytes.Equal(got, fixRes.Output) {
		t.Fatalf("ModeAnalyze fixes differ from ModeFix:\n--- GOT ---\n%s\n--- WANT ---\n%s", got, fixRes.Output)
	}

	second, err := ProcessWithOptions(fixRes.Output, cfg, ws, ProcessOptions{Mode: ModeFix})
	if err != nil {
		t.Fatalf("second ModeFix: %v", err)
	}
	if !bytes.Equal(second.Output, fixRes.Output) {
		t.Errorf("second ModeFix pass must be idempotent:\n%s", second.Output)
	}
	if hasDiagForRule(second.Diagnostics, config.RuleCommentedCode) {
		t.Errorf("second ModeFix pass must be silent for CAL035, got %+v", second.Diagnostics)
	}
}

func TestCAL035BlockMarkerBoundaries(t *testing.T) {
	const open = "{// LCG AL CMN2125 30.05.2016 <<"
	const close = "}// LCG AL CMN2125 30.05.2016 >>"
	block := cmtBody("  "+open, "    // LCG MV KP342 22.12.2006 <<",
		"    DoWork({nested} TRUE);", "    // LCG MV KP342 22.12.2006 >>", "  "+close, "  Active();")
	for _, tc := range []struct {
		name, input string
		changed     map[int]bool
	}{
		{"different tag", strings.Replace(block, close, "}// LCG AL CMN111 30.05.2016 >>", 1), nil},
		{"explanation", strings.Replace(block, close, "} // keep me", 1), nil},
		{"inline before", strings.Replace(block, open, "Active(); "+open, 1), nil},
		{"inline after", strings.Replace(block, close, "} Active();", 1), nil},
		{"missing brace", strings.Replace(block, close, "", 1), nil},
		{"nested unclosed", cmtBody("  {text {nested}"), nil},
		{"marker text before closing brace", cmtBody("  {", "  // LCG AL CMN2125 30.05.2016 << } // text", "  // LCG AL CMN2125 30.05.2016 >>"), nil},
		{"bare CR before live code", cmtBody("  //Old();\rActive();"), nil},
		{"partial", block, map[int]bool{2: true, 3: true, 5: true, 6: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ds := runCommentRules(tc.input, tc.changed)
			if got != tc.input || len(ds) != 0 {
				t.Fatalf("unexpected cleanup %q / %+v", got, ds)
			}
		})
	}
	got, ds := runCommentRules(block, map[int]bool{2: true, 3: true, 4: true, 5: true, 6: true})
	if got != cmtBody("  Active();") || len(ds) != 1 || ds[0].Line != 2 || ds[0].Start != strings.Index(block, open) || ds[0].End != strings.Index(block, close)+len(close) {
		t.Fatalf("want one complete block, got %q / %+v", got, ds)
	}
}

func TestCAL035IndependentMarkerPairsAndBlocks(t *testing.T) {
	const first = "      // LCG AL CMN2125 30.05.2016 "
	const second = "      // LCG MV KP342 22.12.2006 "
	const blockA = "      {LCG MV CMN526 27.01.2006\n        Old();\n      }\n"
	const blockB = "      { second }\n"
	const code = "      //Old();\n"
	const live = "      Active();\n"
	const header = "OBJECT Codeunit 50100 Groups\n{\n  CODE\n  {\n    PROCEDURE A@1();\n    BEGIN\n"
	const footer = "    END;\n  }\n}\n"
	src := header + blockA + blockB + first + "<<\n" + code + first + ">>\n" + live + second + "<<\n" + second + ">>\n" + footer
	cfg := onlyRuleConfig(config.RuleCommentedCode)
	ds := analyzeMode(t, []byte(src), cfg, nil).Diagnostics
	want := [][]string{{blockA}, {blockB}, {code}, {first + "<<\n", first + ">>\n"}, {second + "<<\n", second + ">>\n"}}
	if len(ds) != len(want) {
		t.Fatalf("got %d diagnostics, want %d", len(ds), len(want))
	}
	for i, parts := range want {
		d := ds[i]
		if d.Rule != config.RuleCommentedCode || len(d.Fixes) != 1 || len(d.Fixes[0].Edits) != len(parts) {
			t.Fatalf("diagnostic %d: %+v", i, d)
		}
		expected := src
		for _, part := range parts {
			expected = strings.Replace(expected, part, "", 1)
		}
		if got := string(ApplyTextEditsBytes([]byte(src), d.Fixes[0].Edits)); got != expected {
			t.Fatalf("fix %d: got %q, want %q", i, got, expected)
		}
	}
	got := ApplyTextEditsBytes([]byte(src), CollectFixAllEdits(len(src), ds))
	if string(got) != header+live+footer {
		t.Fatalf("Fix All: %s", got)
	}
	if again := analyzeMode(t, got, cfg, nil).Diagnostics; len(again) != 0 {
		t.Fatalf("second analysis: %+v", again)
	}
}
