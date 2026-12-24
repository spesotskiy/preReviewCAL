package rules

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"prereviewcal/internal/config"
	"prereviewcal/internal/objectfile"
)

func formatWithWrap(body string, maxLen int) (string, []Diagnostic) {
	return formatWithWrapAt(body, maxLen, 4)
}

// formatWithWrapAt runs the formatting pipeline for a code block whose primary
// BEGIN sits at baseIndent (line length limit is measured from BEGIN + 2).
func formatWithWrapAt(body string, maxLen, baseIndent int) (string, []Diagnostic) {
	cur := body
	if next, changed := applyBeginPlacement(cur, "\r\n", nil, maxLen, baseIndent, 2); changed {
		cur = next
	}
	if next, changed := applySpacing(cur, nil); changed {
		cur = next
	}
	if next, changed := applyIndentation(cur, baseIndent, 2, false); changed {
		cur = next
	}
	wrapped := false
	if next, changed := formatInLists(cur, "\r\n", maxLen, baseIndent, 2, nil, maxLen > 0); changed {
		cur = next
		wrapped = true
	}
	if maxLen > 0 {
		if next, changed := wrapLongLines(cur, "\r\n", maxLen, baseIndent, 2, nil); changed {
			cur = next
			wrapped = true
		}
		// Match production: explode any IN [...] still overlong after assignment wrap.
		if next, changed := formatInLists(cur, "\r\n", maxLen, baseIndent, 2, nil, false); changed {
			cur = next
			wrapped = true
		}
	}
	if wrapped {
		if next, changed := applyBeginPlacement(cur, "\r\n", nil, maxLen, baseIndent, 2); changed {
			cur = next
		}
		if next, changed := applySpacing(cur, nil); changed {
			cur = next
		}
		if next, changed := applyIndentation(cur, baseIndent, 2, false); changed {
			cur = next
		}
	}
	obj := &objectfile.ObjectFile{Raw: cur}
	diags := checkOverlongLines(cur, maxLen, baseIndent, 2, nil, obj, 0)
	return cur, diags
}

// Task 4.2: already-multiline function calls keep '(' at end of line and shift
// continuation lines by +2; overlong single-line calls wrap after '(' and pack args <= maxLen.
func TestWrapAndIndentMultilineCalls(t *testing.T) {
	// 1. Existing multiline calls with unshifted continuation lines get +2 indent.
	inExisting := strings.Join([]string{
		"    BEGIN",
		"      CreateMockWebSetupJsonViaSOAP(",
		"      GTDApiMgt.GetGTDSelectionAPI(), GetWebServiceName(), SOAPUrl, 'Selection');",
		"",
		"      Assert.AreEqual(",
		"      FORMAT(SalesHeader.\"Document Date\", 0, '<Year4>-<Month,2>-<Day,2>'),",
		"      HeaderDict.GetValueAsText('Posting Date'), 'Posting Date');",
		"    END;",
	}, "\r\n") + "\r\n"

	wantExisting := strings.Join([]string{
		"    BEGIN",
		"      CreateMockWebSetupJsonViaSOAP(",
		"        GTDApiMgt.GetGTDSelectionAPI(), GetWebServiceName(), SOAPUrl, 'Selection');",
		"",
		"      Assert.AreEqual(",
		"        FORMAT(SalesHeader.\"Document Date\", 0, '<Year4>-<Month,2>-<Day,2>'),",
		"        HeaderDict.GetValueAsText('Posting Date'), 'Posting Date');",
		"    END;",
	}, "\r\n") + "\r\n"

	got, diags := formatWithWrap(inExisting, 132)
	if got != wantExisting {
		t.Fatalf("existing multiline calls mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", got, wantExisting)
	}
	if len(diags) != 0 {
		t.Errorf("expected no warnings, got %+v", diags)
	}
	// Idempotency.
	got2, _ := formatWithWrap(got, 132)
	if got2 != got {
		t.Fatalf("multiline calls not idempotent:\n%s", got2)
	}

	// 2. Single-line call exceeding 132 chars wraps after '(' and packs args within 132 chars.
	inLong := strings.Join([]string{
		"    BEGIN",
		"      Assert.AreEqual(FORMAT(SalesHeader.\"Document Date\", 0, '<Year4>-<Month,2>-<Day,2>'), HeaderDict.GetValueAsText('Posting Date'), 'Posting Date');",
		"      ERROR(InternetPaidOrderFieldCannotBeChangedErr, FIELDCAPTION(\"Sell-to Customer No.\"), SalesHeader.\"No.\", SalesHeader.\"Bill-to Customer No.\");",
		"    END;",
	}, "\r\n") + "\r\n"

	gotLong, diagsLong := formatWithWrap(inLong, 132)
	if len(diagsLong) != 0 {
		t.Errorf("expected all wrapped lines <= 132 with no warnings, got %+v\n%s", diagsLong, gotLong)
	}
	wantAssert := "      Assert.AreEqual(\r\n" +
		"        FORMAT(SalesHeader.\"Document Date\", 0, '<Year4>-<Month,2>-<Day,2>'), HeaderDict.GetValueAsText('Posting Date'), 'Posting Date');"
	if !strings.Contains(gotLong, wantAssert) {
		t.Fatalf("wrapped Assert.AreEqual mismatch:\n%s", gotLong)
	}
	if !strings.Contains(gotLong, "      ERROR(\r\n        InternetPaidOrderFieldCannotBeChangedErr,") {
		t.Fatalf("wrapped ERROR call mismatch:\n%s", gotLong)
	}
	for _, l := range strings.Split(gotLong, "\r\n") {
		// 132 chars measured from the primary BEGIN + 2 (baseIndent 4 + 2 = 6).
		if codeBlockRuneLen(l, 6) > 132 {
			t.Errorf("line still exceeds 132 chars from BEGIN + 2 (%d): %q", codeBlockRuneLen(l, 6), l)
		}
	}
	gotLong2, _ := formatWithWrap(gotLong, 132)
	if gotLong2 != gotLong {
		t.Fatalf("wrapped calls not idempotent:\n--- PASS 1 ---\n%s\n--- PASS 2 ---\n%s", gotLong, gotLong2)
	}
}

// Task 4.3: multiline assignments shift continuation lines by +2; long single-line
// assignments wrap after ':=' and after binary operators.
func TestWrapAndIndentMultilineAssignments(t *testing.T) {
	inExisting := strings.Join([]string{
		"    BEGIN",
		"      EnableGTDReselection :=",
		"      (Rec.Функциональность = Rec.Функциональность::МежОфис) OR",
		"      (Rec.\"Document SubType\" = Rec.\"Document SubType\"::External);",
		"      NextStmt();",
		"    END;",
	}, "\r\n") + "\r\n"

	wantExisting := strings.Join([]string{
		"    BEGIN",
		"      EnableGTDReselection :=",
		"        (Rec.Функциональность = Rec.Функциональность::МежОфис) OR",
		"        (Rec.\"Document SubType\" = Rec.\"Document SubType\"::External);",
		"      NextStmt();",
		"    END;",
	}, "\r\n") + "\r\n"

	got, diags := formatWithWrap(inExisting, 132)
	if got != wantExisting {
		t.Fatalf("existing multiline assignment mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", got, wantExisting)
	}
	if len(diags) != 0 {
		t.Errorf("expected no warnings, got %+v", diags)
	}

	// Single-line assignment > 132 chars whose RHS exceeds 132 chars wraps after ':=' and after 'OR'.
	inLong := strings.Join([]string{
		"    BEGIN",
		"      EnableGTDReselection := (Rec.Функциональность = Rec.Функциональность::МежОфис) OR (Rec.\"Document SubType\" = Rec.\"Document SubType\"::External) OR (Rec.\"Document Type\" = Rec.\"Document Type\"::Order);",
		"    END;",
	}, "\r\n") + "\r\n"
	wantLong := strings.Join([]string{
		"    BEGIN",
		"      EnableGTDReselection :=",
		"        (Rec.Функциональность = Rec.Функциональность::МежОфис) OR (Rec.\"Document SubType\" = Rec.\"Document SubType\"::External) OR",
		"        (Rec.\"Document Type\" = Rec.\"Document Type\"::Order);",
		"    END;",
	}, "\r\n") + "\r\n"
	gotLong, diagsLong := formatWithWrap(inLong, 132)
	if len(diagsLong) != 0 {
		t.Errorf("expected no warnings after wrapping assignment, got %+v\n%s", diagsLong, gotLong)
	}
	if gotLong != wantLong {
		t.Fatalf("wrapped assignment mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", gotLong, wantLong)
	}
	gotLong2, _ := formatWithWrap(gotLong, 132)
	if gotLong2 != gotLong {
		t.Fatalf("wrapped assignment not idempotent:\n%s", gotLong2)
	}
}

// Task 4.4: single-line IN [...] <= 132 stays single-line; multiline (even with leading comma)
// or > 132 chars splits one element per line with '[' at +2, items at +3, ']' on last element,
// and THEN on its own line under IF.
func TestFormatInListsSingleMultilineAndLong(t *testing.T) {
	in := strings.Join([]string{
		"    BEGIN",
		"      IF Value IN [Value1, Value2, Value3] THEN",
		"        DoShort();",
		"",
		"      IF GetCurrFieldNo IN [FIELDNO(\"Location Code\"), 0",
		"         , FIELDNO(\"Sell-to Customer No.\"), FIELDNO(\"Salesperson Code\")] // LCG AL STR119 17.09.2008",
		"      THEN",
		"        DoMultiline();",
		"",
		"      IF VeryLongFieldIdentifier IN [FIELDNO(\"Location Code\"), FIELDNO(\"Sell-to Customer No.\"), FIELDNO(\"Salesperson Code\"), FIELDNO(\"Responsibility Center\")] THEN",
		"        DoLong();",
		"    END;",
	}, "\r\n") + "\r\n"

	want := strings.Join([]string{
		"    BEGIN",
		"      IF Value IN [Value1, Value2, Value3] THEN",
		"        DoShort();",
		"",
		"      IF GetCurrFieldNo IN",
		"        [FIELDNO(\"Location Code\"),",
		"         0,",
		"         FIELDNO(\"Sell-to Customer No.\"),",
		"         FIELDNO(\"Salesperson Code\")] // LCG AL STR119 17.09.2008",
		"      THEN",
		"        DoMultiline();",
		"",
		"      IF VeryLongFieldIdentifier IN",
		"        [FIELDNO(\"Location Code\"),",
		"         FIELDNO(\"Sell-to Customer No.\"),",
		"         FIELDNO(\"Salesperson Code\"),",
		"         FIELDNO(\"Responsibility Center\")]",
		"      THEN",
		"        DoLong();",
		"    END;",
	}, "\r\n") + "\r\n"

	got, diags := formatWithWrap(in, 132)
	if got != want {
		t.Fatalf("IN [...] formatting mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", got, want)
	}
	if len(diags) != 0 {
		t.Errorf("expected no warnings, got %+v", diags)
	}
	// Idempotency.
	got2, _ := formatWithWrap(got, 132)
	if got2 != got {
		t.Fatalf("IN [...] formatting not idempotent:\n--- PASS 1 ---\n%s\n--- PASS 2 ---\n%s", got, got2)
	}
}

// Task 4.1: unsplittable lines > 132 chars (long string literal or long comment)
// stay intact without corrupting syntax and produce a SeverityWarning diagnostic.
func TestOverlongUnsplittableLineEmitsWarning(t *testing.T) {
	longStr := strings.Repeat("А", 140)
	longComment := "// " + strings.Repeat("x", 140)
	in := strings.Join([]string{
		"    BEGIN",
		"      " + longComment,
		"      MESSAGE('" + longStr + "');",
		"    END;",
	}, "\r\n") + "\r\n"

	got, diags := formatWithWrap(in, 132)
	if !strings.Contains(got, longStr) {
		t.Fatalf("long string literal must never be broken:\n%s", got)
	}
	if !strings.Contains(got, longComment) {
		t.Fatalf("long comment must never be broken:\n%s", got)
	}
	warnCount := 0
	for _, d := range diags {
		if d.Severity == SeverityWarning && !d.Fixed && strings.Contains(d.Message, "132-character limit") {
			warnCount++
		}
	}
	if warnCount != 2 {
		t.Fatalf("expected 2 overlong-line warnings (comment + string literal), got %d: %+v", warnCount, diags)
	}
}

// Task 4.1: UTF-8 Cyrillic lines that are <= 132 runes (even if > 132 UTF-8 bytes)
// must NOT be falsely wrapped or warned.
func TestLineLengthMeasuredInRunesNotBytes(t *testing.T) {
	// 80 Cyrillic chars = 160 UTF-8 bytes, but only 80 runes (< 132).
	cyr := strings.Repeat("Ж", 80)
	in := "    BEGIN\r\n      MESSAGE('" + cyr + "');\r\n    END;\r\n"
	got, diags := formatWithWrap(in, 132)
	if got != in {
		t.Fatalf("80-rune Cyrillic line must not be wrapped:\n%s", got)
	}
	if len(diags) != 0 {
		t.Fatalf("80-rune Cyrillic line must not warn, got %+v", diags)
	}
}

// Task 4.1 + CAL005 end-to-end: a line that becomes > 132 chars AFTER WITH expansion
// (like "_Subject := COPYSTR(STRSUBSTNO(..., _ProjectDepartmentDictionary.\"Document Type\", ...))")
// must be wrapped automatically to <= 132 chars and be idempotent on a second run.
func TestPostWithExpansionLongLineWrappedEndToEnd(t *testing.T) {
	tmp := t.TempDir()
	tableSrc := `OBJECT Table 50900 Project Department Dictionary
{
  FIELDS
  {
    { 1   ;   ;Document Type       ;Option         }
    { 2   ;   ;No.                 ;Code20         }
    { 3   ;   ;Offer Status        ;Option         }
    { 4   ;   ;Customer No.        ;Code20         }
    { 5   ;   ;Project Name        ;Text100        }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`
	if err := os.WriteFile(filepath.Join(tmp, "t50900 - Project Department Dictionary.txt"), []byte(tableSrc), 0o644); err != nil {
		t.Fatal(err)
	}

	cuSrc := `OBJECT Codeunit 50901 Post With Wrap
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
    PROCEDURE BuildSubject@1(_ProjectDepartmentDictionaryP@1000 : Record 50900) _Subject : Text[250];
    BEGIN
      WITH _ProjectDepartmentDictionaryP DO
        _Subject := COPYSTR(STRSUBSTNO('%1 %2 - %3, %4, %5', "Document Type", "No.", "Offer Status", "Customer No.", "Project Name"), 1, 250);
    END;

    BEGIN
    END.
  }
}
`
	cfg := config.Default()
	ws := objectfile.NewWorkspaceIndex(tmp, cfg.FileNaming)
	res1, err := Process([]byte(cuSrc), cfg, ws)
	if err != nil {
		t.Fatalf("Process failed: %v", err)
	}
	out1 := string(res1.Output)

	if strings.Contains(out1, "WITH ") {
		t.Fatalf("WITH must be expanded:\n%s", out1)
	}
	if !strings.Contains(out1, `_ProjectDepartmentDictionaryP."Document Type"`) {
		t.Fatalf("expected WITH fields prefixed:\n%s", out1)
	}
	// Every line in the procedure body must now fit within 132 chars from BEGIN + 2!
	for idx, l := range strings.Split(out1, "\n") {
		l = strings.TrimRight(l, "\r")
		if codeBlockRuneLen(l, 6) > 132 {
			t.Errorf("line %d still exceeds 132 chars from BEGIN + 2 (%d): %q\nfull output:\n%s", idx+1, codeBlockRuneLen(l, 6), l, out1)
		}
	}
	for _, d := range res1.Diagnostics {
		if d.Severity == SeverityWarning && !d.Fixed {
			t.Errorf("unexpected unfixed warning after post-WITH wrapping: %+v", d)
		}
	}

	// Idempotency check.
	res2, err := Process(res1.Output, cfg, ws)
	if err != nil {
		t.Fatalf("second Process failed: %v", err)
	}
	if res2.Changed {
		t.Fatalf("post-WITH wrapped output is not idempotent!\n--- PASS 1 ---\n%s\n--- PASS 2 ---\n%s", out1, string(res2.Output))
	}
}

// Task 4.1: long IF condition (> 132 chars) wraps on AND/OR and puts THEN BEGIN under IF.
func TestWrapLongIfCondition(t *testing.T) {
	in := strings.Join([]string{
		"    BEGIN",
		"      IF (SalesHeader.\"Document Type\" = SalesHeader.\"Document Type\"::Order) AND (SalesHeader.\"Document SubType\" = SalesHeader.\"Document SubType\"::External) THEN BEGIN",
		"        DoWork();",
		"      END;",
		"    END;",
	}, "\r\n") + "\r\n"

	want := strings.Join([]string{
		"    BEGIN",
		"      IF (SalesHeader.\"Document Type\" = SalesHeader.\"Document Type\"::Order) AND",
		"         (SalesHeader.\"Document SubType\" = SalesHeader.\"Document SubType\"::External)",
		"      THEN BEGIN",
		"        DoWork();",
		"      END;",
		"    END;",
	}, "\r\n") + "\r\n"

	got, diags := formatWithWrap(in, 132)
	if got != want {
		t.Fatalf("long IF condition wrap mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", got, want)
	}
	if len(diags) != 0 {
		t.Errorf("expected no warnings, got %+v", diags)
	}
	got2, _ := formatWithWrap(got, 132)
	if got2 != got {
		t.Fatalf("long IF condition wrap not idempotent:\n%s", got2)
	}
}

// Bugs-3 task 3: a long assignment must break after the earliest top-level ':='
// FIRST (RHS at +2); only if the RHS line still exceeds the limit does the call
// break after '(' at +4. Never break after '(' on the line that still holds ':='.
func TestWrapAssignmentBreaksOnAssignOpBeforeCallParens(t *testing.T) {
	docNoLine := `"Doc. No. Occurrence" := ArchiveManagement.GetNextOccurrenceNo(36 {DATABASE::"Sales Header"}, "Document Type", "No.");`

	// 1. maxLen = 80: RHS at +2 still exceeds the limit -> also break after '(' at +4.
	in := strings.Join([]string{
		"    BEGIN",
		"      " + docNoLine,
		"    END;",
	}, "\r\n") + "\r\n"
	want := strings.Join([]string{
		"    BEGIN",
		"      \"Doc. No. Occurrence\" :=",
		"        ArchiveManagement.GetNextOccurrenceNo(",
		"          36 {DATABASE::\"Sales Header\"}, \"Document Type\", \"No.\");",
		"    END;",
	}, "\r\n") + "\r\n"

	got, diags := formatWithWrap(in, 80)
	if got != want {
		t.Fatalf("assignment wrap at maxLen=80 mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", got, want)
	}
	if len(diags) != 0 {
		t.Errorf("expected no warnings, got %+v", diags)
	}
	got2, _ := formatWithWrap(got, 80)
	if got2 != got {
		t.Fatalf("maxLen=80 assignment wrap not idempotent:\n--- PASS 1 ---\n%s\n--- PASS 2 ---\n%s", got, got2)
	}

	// 2. maxLen = 132: line over the limit but RHS fits at +2 after breaking on
	// the assign op -> stay in 2 lines, do NOT needlessly split '('.
	inFit := strings.Join([]string{
		"    BEGIN",
		"      TelemarkSelectionHeader.\"Document No. Occurrence\" := ArchiveManagement.GetNextOccurrenceNo(36 {DATABASE::\"Sales Header\"}, \"Document Type\", \"No.\");",
		"    END;",
	}, "\r\n") + "\r\n"
	if codeBlockRuneLen("      TelemarkSelectionHeader.\"Document No. Occurrence\" := ArchiveManagement.GetNextOccurrenceNo(36 {DATABASE::\"Sales Header\"}, \"Document Type\", \"No.\");", 6) <= 132 {
		t.Fatalf("precondition: line must exceed 132 chars from BEGIN + 2")
	}
	gotFit, diagsFit := formatWithWrap(inFit, 132)
	wantFit := strings.Join([]string{
		"    BEGIN",
		"      TelemarkSelectionHeader.\"Document No. Occurrence\" :=",
		"        ArchiveManagement.GetNextOccurrenceNo(36 {DATABASE::\"Sales Header\"}, \"Document Type\", \"No.\");",
		"    END;",
	}, "\r\n") + "\r\n"
	if gotFit != wantFit {
		t.Fatalf("assignment wrap at maxLen=132 mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", gotFit, wantFit)
	}
	if len(diagsFit) != 0 {
		t.Errorf("expected no warnings at maxLen=132, got %+v", diagsFit)
	}
	gotFit2, _ := formatWithWrap(gotFit, 132)
	if gotFit2 != gotFit {
		t.Fatalf("maxLen=132 assignment wrap not idempotent:\n%s", gotFit2)
	}
}

// Bugs-3 task 3: compound assignment operators ('+=', '-=', '*=', '/=') must break
// the same way as ':=' (earliest top-level assignment operator first).
func TestWrapCompoundAssignmentBreaksOnAssignOp(t *testing.T) {
	// RHS fits at +2 -> 2 lines only.
	in := strings.Join([]string{
		"    BEGIN",
		"      ChangeLogEntryTmpL.\"Total Occurrence Amount\" += TelemarkSelectionMgt.CalcSum(\"Document Type\", \"No.\");",
		"    END;",
	}, "\r\n") + "\r\n"
	want := strings.Join([]string{
		"    BEGIN",
		"      ChangeLogEntryTmpL.\"Total Occurrence Amount\" +=",
		"        TelemarkSelectionMgt.CalcSum(\"Document Type\", \"No.\");",
		"    END;",
	}, "\r\n") + "\r\n"

	got, diags := formatWithWrap(in, 80)
	if got != want {
		t.Fatalf("compound assignment wrap mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", got, want)
	}
	if len(diags) != 0 {
		t.Errorf("expected no warnings, got %+v", diags)
	}
	got2, _ := formatWithWrap(got, 80)
	if got2 != got {
		t.Fatalf("compound assignment wrap not idempotent:\n--- PASS 1 ---\n%s\n--- PASS 2 ---\n%s", got, got2)
	}

	// Deep indentation with an overlong RHS forces the +4 '(' break too.
	inDeep := strings.Join([]string{
		"    BEGIN",
		"      IF Cond THEN BEGIN",
		"        IF Cond2 THEN BEGIN",
		"          TotalAmount += ArchiveManagement.GetNextOccurrenceNo(36 {DATABASE::\"Sales Header\"}, \"Document Type\", \"No.\");",
		"        END;",
		"      END;",
		"    END;",
	}, "\r\n") + "\r\n"
	wantDeep := strings.Join([]string{
		"    BEGIN",
		"      IF Cond THEN BEGIN",
		"        IF Cond2 THEN BEGIN",
		"          TotalAmount +=",
		"            ArchiveManagement.GetNextOccurrenceNo(",
		"              36 {DATABASE::\"Sales Header\"}, \"Document Type\", \"No.\");",
		"        END;",
		"      END;",
		"    END;",
	}, "\r\n") + "\r\n"

	gotDeep, diagsDeep := formatWithWrap(inDeep, 80)
	if gotDeep != wantDeep {
		t.Fatalf("deep compound assignment wrap mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", gotDeep, wantDeep)
	}
	if len(diagsDeep) != 0 {
		t.Errorf("expected no warnings for deep compound assignment, got %+v", diagsDeep)
	}
	gotDeep2, _ := formatWithWrap(gotDeep, 80)
	if gotDeep2 != gotDeep {
		t.Fatalf("deep compound assignment wrap not idempotent:\n--- PASS 1 ---\n%s\n--- PASS 2 ---\n%s", gotDeep, gotDeep2)
	}
}

// Bugs-3 task 4: a single-line IF/WHILE condition followed by THEN BEGIN / DO BEGIN on
// the next line must NOT be joined when the joined line would exceed the limit measured
// from the primary BEGIN + 2; THEN BEGIN stays on its own line directly under IF, and the
// result is idempotent.
func TestNoJoinWhenIfThenBeginExceedsMaxLen(t *testing.T) {
	cond := `IF CREATEDATETIME(_TelemarkSelectionHeader."Starting Date", _TelemarkSelectionHeader."Starting Time") < CURRENTDATETIME()`
	// Nested indent (10 spaces): the condition alone fits, joined with " THEN BEGIN" does not.
	if codeBlockRuneLen("          "+cond, 6) > 132 {
		t.Fatalf("precondition: single-line condition must fit within the limit, got %d", codeBlockRuneLen("          "+cond, 6))
	}
	if codeBlockRuneLen("          "+cond+" THEN BEGIN", 6) <= 132 {
		t.Fatalf("precondition: joined line must exceed the limit, got %d", codeBlockRuneLen("          "+cond+" THEN BEGIN", 6))
	}
	in := strings.Join([]string{
		"    BEGIN",
		"      IF Cond1 THEN BEGIN",
		"        IF Cond2 THEN BEGIN",
		"          " + cond,
		"          THEN BEGIN",
		"            DoWork();",
		"          END;",
		"        END;",
		"      END;",
		"    END;",
	}, "\r\n") + "\r\n"

	got, diags := formatWithWrap(in, 132)
	if got != in {
		t.Fatalf("overlong IF...THEN BEGIN must stay 2 lines and never be mangled:\n--- GOT ---\n%s", got)
	}
	if len(diags) != 0 {
		t.Errorf("expected no warnings, got %+v", diags)
	}
	got2, _ := formatWithWrap(got, 132)
	if got2 != got {
		t.Fatalf("unjoined IF...THEN BEGIN not idempotent:\n--- PASS 1 ---\n%s\n--- PASS 2 ---\n%s", got, got2)
	}
}

// Bugs-3 task 4: a long IF condition with a function call but no AND/OR wraps after '('
// with THEN BEGIN placed on its own line directly under IF (never glued to the last
// wrapped argument line), and the result is idempotent.
func TestWrapIfFuncCallConditionMovesThenBeginToOwnLine(t *testing.T) {
	in := strings.Join([]string{
		"    BEGIN",
		"      IF NOT _SalesHeader.GET(_SalesHeader.\"Document Type\"::Order, TelemarkSelectionLine.\"No.\") THEN BEGIN",
		"        DoWork();",
		"      END;",
		"    END;",
	}, "\r\n") + "\r\n"
	want := strings.Join([]string{
		"    BEGIN",
		"      IF NOT _SalesHeader.GET(",
		"         _SalesHeader.\"Document Type\"::Order, TelemarkSelectionLine.\"No.\")",
		"      THEN BEGIN",
		"        DoWork();",
		"      END;",
		"    END;",
	}, "\r\n") + "\r\n"

	got, diags := formatWithWrap(in, 80)
	if got != want {
		t.Fatalf("long IF func-call condition wrap mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", got, want)
	}
	if len(diags) != 0 {
		t.Errorf("expected no warnings, got %+v", diags)
	}
	got2, _ := formatWithWrap(got, 80)
	if got2 != got {
		t.Fatalf("IF func-call condition wrap not idempotent:\n--- PASS 1 ---\n%s\n--- PASS 2 ---\n%s", got, got2)
	}
}

// Bugs-3 task 4: WHILE equivalent — long condition with a function call and no AND/OR
// wraps after '(' with DO BEGIN on its own line under WHILE, idempotent.
func TestWrapWhileFuncCallConditionMovesDoBeginToOwnLine(t *testing.T) {
	in := strings.Join([]string{
		"    BEGIN",
		"      WHILE NOT _SalesHeader.GET(_SalesHeader.\"Document Type\"::Order, TelemarkSelectionLine.\"No.\") DO BEGIN",
		"        DoWork();",
		"      END;",
		"    END;",
	}, "\r\n") + "\r\n"
	want := strings.Join([]string{
		"    BEGIN",
		"      WHILE NOT _SalesHeader.GET(",
		"            _SalesHeader.\"Document Type\"::Order, TelemarkSelectionLine.\"No.\")",
		"      DO BEGIN",
		"        DoWork();",
		"      END;",
		"    END;",
	}, "\r\n") + "\r\n"

	got, diags := formatWithWrap(in, 80)
	if got != want {
		t.Fatalf("long WHILE func-call condition wrap mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", got, want)
	}
	if len(diags) != 0 {
		t.Errorf("expected no warnings, got %+v", diags)
	}
	got2, _ := formatWithWrap(got, 80)
	if got2 != got {
		t.Fatalf("WHILE func-call condition wrap not idempotent:\n--- PASS 1 ---\n%s\n--- PASS 2 ---\n%s", got, got2)
	}
}

// Bugs-3 task 4: through the full Process() pipeline wrapped multiline IF/WHILE
// conditions keep their indentation (+3 for IF, +6 for WHILE argument lines) with
// THEN BEGIN / DO BEGIN directly under IF/WHILE, and a second Process() pass is a no-op.
func TestMultilineIfWhileWrapEndToEndIdempotent(t *testing.T) {
	src := `OBJECT Codeunit 50047 Multiline IF Wrap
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
      _TelemarkSelectionHeaderL@1000 : Record 36;
      _SalesHeaderL@1001 : Record 36;
      TelemarkSelectionLineL@1002 : Record 36;
      CountL@1003 : Integer;
    BEGIN
      WHILE CountL < 10 DO BEGIN
        IF CREATEDATETIME(_TelemarkSelectionHeaderL."Starting Date", _TelemarkSelectionHeaderL."Starting Time") < CURRENTDATETIME() THEN BEGIN
          DoA();
          DoA2();
        END;
        IF NOT _SalesHeaderL.GET(_SalesHeaderL."Document Type"::Order, TelemarkSelectionLineL."No.") THEN BEGIN
          DoB();
          DoB2();
        END;
      END;
    END;

    BEGIN
    END.
  }
}
`
	cfg := config.Default()
	cfg.MaxLineLength = 80
	root := repoRoot(t)
	ws := objectfile.NewWorkspaceIndex(filepath.Join(root, "testdata", "symbols"), cfg.FileNaming)
	res1, err := Process([]byte(src), cfg, ws)
	if err != nil {
		t.Fatalf("Process failed: %v", err)
	}
	out1 := string(res1.Output)

	wantBlocks := []string{
		"        IF CREATEDATETIME(\n" +
			"           _TelemarkSelectionHeaderL.\"Starting Date\",\n" +
			"           _TelemarkSelectionHeaderL.\"Starting Time\") < CURRENTDATETIME()\n" +
			"        THEN BEGIN",
		"        IF NOT _SalesHeaderL.GET(\n" +
			"           _SalesHeaderL.\"Document Type\"::Order, TelemarkSelectionLineL.\"No.\")\n" +
			"        THEN BEGIN",
		"      WHILE CountL < 10 DO BEGIN",
	}
	for _, sub := range wantBlocks {
		if !strings.Contains(out1, sub) {
			t.Fatalf("expected block not found:\n--- WANT ---\n%s\n--- GOT ---\n%s", sub, out1)
		}
	}
	for idx, l := range strings.Split(out1, "\n") {
		l = strings.TrimRight(l, "\r")
		if codeBlockRuneLen(l, 6) > 80 {
			t.Errorf("line %d still exceeds 80 chars from BEGIN + 2 (%d): %q", idx+1, codeBlockRuneLen(l, 6), l)
		}
	}
	for _, d := range res1.Diagnostics {
		if d.Severity == SeverityWarning && !d.Fixed && strings.Contains(d.Message, "-character limit") {
			t.Errorf("unexpected overlong-line warning: %+v", d)
		}
	}

	res2, err := Process(res1.Output, cfg, ws)
	if err != nil {
		t.Fatalf("second Process failed: %v", err)
	}
	if res2.Changed {
		t.Fatalf("multiline IF/WHILE wrap not idempotent through Process():\n--- PASS 1 ---\n%s\n--- PASS 2 ---\n%s", out1, string(res2.Output))
	}
}

// Bugs-3 task 2: table FIELDS trigger (OnValidate=BEGIN, BaseIndent >= 62) whose
// statement line is > 132 chars ABSOLUTE in the .txt but <= 132 chars from the
// primary BEGIN + 2 must NOT be falsely wrapped and must NOT warn.
func TestTableFieldTriggerLineLengthMeasuredFromPrimaryBeginPlusTwo(t *testing.T) {
	tmp := t.TempDir()
	ifCode := `IF Cust."Customer Type" <> Cust."Customer Type"::Natural_Person THEN BEGIN`
	fieldHead := "    { 1   ;   ;Customer Type       ;Option        ;OnValidate=BEGIN"
	baseIndent := strings.Index(fieldHead, "BEGIN")
	if baseIndent < 62 {
		t.Fatalf("precondition: trigger BaseIndent must be >= 62, got %d", baseIndent)
	}
	codeOrigin := baseIndent + 2
	ifAbsLen := utf8.RuneCountInString(strings.Repeat(" ", codeOrigin) + ifCode)
	if ifAbsLen <= 132 {
		t.Fatalf("precondition: IF line absolute length must exceed 132 (old false-wrap trigger), got %d", ifAbsLen)
	}
	if codeBlockRuneLen(ifCode, 0) > 132 {
		t.Fatalf("precondition: IF line must fit within 132 from BEGIN + 2, got %d", codeBlockRuneLen(ifCode, 0))
	}

	src := strings.Join([]string{
		"OBJECT Table 50903 Line Origin Table",
		"{",
		"  OBJECT-PROPERTIES",
		"  {",
		"    Date=05.12.26;",
		"    Time=12:00:00;",
		"    Modified=Yes;",
		"    Version List=TEST;",
		"  }",
		"  PROPERTIES",
		"  {",
		"  }",
		"  FIELDS",
		"  {",
		fieldHead,
		strings.Repeat(" ", codeOrigin) + ifCode,
		strings.Repeat(" ", codeOrigin+2) + "ERROR('Wrong customer type.');",
		strings.Repeat(" ", codeOrigin+2) + "ERROR('Contact Citi support.');",
		strings.Repeat(" ", codeOrigin) + "END;",
		strings.Repeat(" ", baseIndent) + "END;",
		"    }",
		"  }",
		"  CODE",
		"  {",
		"    BEGIN",
		"    END.",
		"  }",
		"}",
	}, "\r\n") + "\r\n"

	cfg := config.Default()
	ws := objectfile.NewWorkspaceIndex(tmp, cfg.FileNaming)
	if err := os.WriteFile(filepath.Join(tmp, "t50903 - Line Origin Table.txt"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}

	res1, err := Process([]byte(src), cfg, ws)
	if err != nil {
		t.Fatalf("Process failed: %v", err)
	}
	out1 := string(res1.Output)

	if !strings.Contains(out1, strings.Repeat(" ", codeOrigin)+ifCode) {
		t.Fatalf("short (from BEGIN + 2) trigger line must stay unwrapped:\n%s", out1)
	}
	for _, d := range res1.Diagnostics {
		if d.Rule == config.RuleUnreachableCode {
			// Two consecutive ERROR statements are intentional here (they keep
			// BEGIN holding two statements so it is not unwrapped); CAL058 flagging
			// the second as unreachable is out of scope for this line-length test.
			continue
		}
		if d.Severity == SeverityWarning && !d.Fixed {
			t.Errorf("unexpected unfixed warning: %+v", d)
		}
	}

	res2, err := Process(res1.Output, cfg, ws)
	if err != nil {
		t.Fatalf("second Process failed: %v", err)
	}
	if res2.Changed {
		t.Fatalf("table trigger formatting not idempotent:\n--- PASS 1 ---\n%s\n--- PASS 2 ---\n%s", out1, string(res2.Output))
	}
}

// Bugs-3 task 2: a table FIELDS trigger line that GENUINELY exceeds 132 chars from
// the primary BEGIN + 2 must still be wrapped cleanly with no warnings.
func TestTableFieldTriggerGenuinelyOverlongLineWrapped(t *testing.T) {
	tmp := t.TempDir()
	longCode := `DoSetup(Cust."Customer No.", Cust."Contact E-Mail", Cust."Phone No.", Cust."Mobile Phone No.", Cust."Company Name", Cust."Telemarketing Code", Cust."Address");`
	if utf8.RuneCountInString(longCode) <= 132 {
		t.Fatalf("precondition: statement must exceed 132 chars from BEGIN + 2, got %d", utf8.RuneCountInString(longCode))
	}
	fieldHead := "    { 1   ;   ;Customer Type       ;Option        ;OnValidate=BEGIN"
	baseIndent := strings.Index(fieldHead, "BEGIN")
	codeOrigin := baseIndent + 2

	src := strings.Join([]string{
		"OBJECT Table 50904 Line Origin Wrap",
		"{",
		"  OBJECT-PROPERTIES",
		"  {",
		"    Date=05.12.26;",
		"    Time=12:00:00;",
		"    Modified=Yes;",
		"    Version List=TEST;",
		"  }",
		"  PROPERTIES",
		"  {",
		"  }",
		"  FIELDS",
		"  {",
		fieldHead,
		strings.Repeat(" ", codeOrigin) + longCode,
		strings.Repeat(" ", baseIndent) + "END;",
		"    }",
		"  }",
		"  CODE",
		"  {",
		"    BEGIN",
		"    END.",
		"  }",
		"}",
	}, "\r\n") + "\r\n"

	cfg := config.Default()
	ws := objectfile.NewWorkspaceIndex(tmp, cfg.FileNaming)
	if err := os.WriteFile(filepath.Join(tmp, "t50904 - Line Origin Wrap.txt"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}

	res1, err := Process([]byte(src), cfg, ws)
	if err != nil {
		t.Fatalf("Process failed: %v", err)
	}
	out1 := string(res1.Output)
	if strings.Contains(out1, strings.Repeat(" ", codeOrigin)+longCode) {
		t.Fatalf("overlong (from BEGIN + 2) statement must be wrapped:\n%s", out1)
	}
	wrappedAny := false
	for _, l := range strings.Split(out1, "\r\n") {
		if codeBlockRuneLen(l, codeOrigin) > 132 {
			t.Errorf("wrapped line still exceeds 132 chars from BEGIN + 2 (%d): %q", codeBlockRuneLen(l, codeOrigin), l)
		}
		if strings.HasPrefix(l, strings.Repeat(" ", codeOrigin)) && !strings.Contains(l, "OnValidate") && strings.TrimSpace(l) != "" {
			wrappedAny = true
		}
	}
	if !wrappedAny {
		t.Fatalf("expected wrapped continuation lines at statement indent:\n%s", out1)
	}
	for _, d := range res1.Diagnostics {
		if d.Severity == SeverityWarning && !d.Fixed {
			t.Errorf("unexpected unfixed warning after wrapping overlong table trigger line: %+v", d)
		}
	}

	res2, err := Process(res1.Output, cfg, ws)
	if err != nil {
		t.Fatalf("second Process failed: %v", err)
	}
	if res2.Changed {
		t.Fatalf("wrapped table trigger output not idempotent:\n--- PASS 1 ---\n%s\n--- PASS 2 ---\n%s", out1, string(res2.Output))
	}
}

// Bugs-3 task 2: CODE procedure boundary — exactly 132 runes after 6 spaces
// (138 absolute in the .txt) must NOT be wrapped or warned; 133 runes after
// 6 spaces (139 absolute) must be wrapped.
func TestCodeProcedureLineLengthBoundaryFromBeginPlusTwo(t *testing.T) {
	// "ERROR(ErrMsg, " = 14 runes + payload + ");" = 2 runes.
	fitCode := "ERROR(ErrMsg, " + strings.Repeat("a", 116) + ");"
	overCode := "ERROR(ErrMsg, " + strings.Repeat("a", 117) + ");"
	if utf8.RuneCountInString(fitCode) != 132 || utf8.RuneCountInString(overCode) != 133 {
		t.Fatalf("precondition: payload sizes must yield exactly 132/133 code runes, got %d/%d",
			utf8.RuneCountInString(fitCode), utf8.RuneCountInString(overCode))
	}

	inFit := "    BEGIN\r\n      " + fitCode + "\r\n    END;\r\n"
	if utf8.RuneCountInString("      "+fitCode) != 138 {
		t.Fatalf("precondition: fitting line must be 138 chars absolute in the .txt")
	}
	gotFit, diagsFit := formatWithWrap(inFit, 132)
	if gotFit != inFit {
		t.Fatalf("132-rune line from BEGIN + 2 (138 absolute) must NOT be wrapped:\n%s", gotFit)
	}
	if len(diagsFit) != 0 {
		t.Fatalf("132-rune line from BEGIN + 2 must NOT warn, got %+v", diagsFit)
	}

	inOver := "    BEGIN\r\n      " + overCode + "\r\n    END;\r\n"
	if utf8.RuneCountInString("      "+overCode) != 139 {
		t.Fatalf("precondition: overlong line must be 139 chars absolute in the .txt")
	}
	gotOver, diagsOver := formatWithWrap(inOver, 132)
	if gotOver == inOver {
		t.Fatalf("133-rune line from BEGIN + 2 (139 absolute) must be wrapped:\n%s", gotOver)
	}
	if len(diagsOver) != 0 {
		t.Fatalf("wrapped 133-rune line must not warn, got %+v", diagsOver)
	}
	for _, l := range strings.Split(gotOver, "\r\n") {
		if codeBlockRuneLen(l, 6) > 132 {
			t.Errorf("wrapped line still exceeds 132 chars from BEGIN + 2 (%d): %q", codeBlockRuneLen(l, 6), l)
		}
	}
	gotOver2, _ := formatWithWrap(gotOver, 132)
	if gotOver2 != gotOver {
		t.Fatalf("wrapped overlong line not idempotent:\n%s", gotOver2)
	}
}

// Bugs-3 task 6: the overlong-line check runs as the FINAL read-only pass on the
// fully transformed file, so the [CAL030] warning must point at the EXACT 1-based
// line in res.Output even when earlier passes added/removed lines above it:
// CAL006 promotes hardcoded strings into global TextConst (adds VAR lines),
// CAL035 removes 10+ commented-out code lines, CAL030 wraps long calls above,
// and Pass 9 removes an unreferenced comment-only LOCAL PROCEDURE above.
func TestOverlongLineFinalPassCodeUnitExactLineNumber(t *testing.T) {
	tmp := t.TempDir()

	longComment := "// this telemetry session cleanup note explains why historic session rows are archived monthly by the compliance retention job before year end"
	if codeBlockRuneLen("      "+longComment, 6) <= 132 {
		t.Fatalf("precondition: comment must exceed 132 chars from BEGIN + 2, got %d", codeBlockRuneLen("      "+longComment, 6))
	}

	lines := []string{
		"OBJECT Codeunit 50905 Exact Line Numbers Code",
		"{",
		"  OBJECT-PROPERTIES",
		"  {",
		"    Date=05.12.26;",
		"    Time=12:00:00;",
		"    Modified=Yes;",
		"    Version List=TEST;",
		"  }",
		"  PROPERTIES",
		"  {",
		"  }",
		"  CODE",
		"  {",
		"    LOCAL PROCEDURE DeadCommentedProc@100();",
		"    BEGIN",
		"      // OldFilterL := 'ABC';",
		"      // DoLegacyCleanup();",
		"    END;",
		"",
		"    PROCEDURE Main@1();",
		"    VAR",
		"      TotalCounterL@1000 : Integer;",
		"    BEGIN",
		"      ERROR('Please verify the customer ledger entry posting setup before continuing');",
		"      MESSAGE('The sales document batch was processed successfully for all selected rows');",
		"      IF CONFIRM('Do you want to continue with the next batch of customer entries?', TRUE) THEN",
		"        TotalCounterL := 0;",
	}
	for i := 1; i <= 11; i++ {
		lines = append(lines, fmt.Sprintf("      // CleanedUpOldCodeStep%02dL := 0;", i))
	}
	lines = append(lines,
		"      TelemetryBatchMgt.ApplyRetentionPoliciesForAllOpenEntries(TelemarketingSelectionCodeL, SalesHeaderNumberL, SalesHeaderPostingDateL, OldDocumentNoOccurrenceL);",
		"      TelemetryBatchMgt.CollectSessionTelemetryEntriesForCompanyAndPeriod(TelemarketingCompanyInfoNameL, TelemarkStartDateL, TelemarkEndDateL, SessionLoginUserIDL);",
		"      "+longComment,
		"    END;",
		"",
		"    BEGIN",
		"    END.",
		"  }",
		"}",
	)
	src := strings.Join(lines, "\r\n") + "\r\n"

	cfg := config.Default()
	ws := objectfile.NewWorkspaceIndex(tmp, cfg.FileNaming)
	if err := os.WriteFile(filepath.Join(tmp, "c50905 - Exact Line Numbers Code.txt"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := Process([]byte(src), cfg, ws)
	if err != nil {
		t.Fatalf("Process failed: %v", err)
	}
	out := string(res.Output)

	// Preconditions: the pipeline really moved lines above the warned comment.
	if strings.Contains(out, "DeadCommentedProc") {
		t.Fatalf("unreferenced comment-only LOCAL PROCEDURE must be removed by Pass 9:\n%s", out)
	}
	if !strings.Contains(out, "TextConst1Err") || !strings.Contains(out, "TextConst2Msg") {
		t.Fatalf("CAL006 must promote hardcoded strings to global TextConst:\n%s", out)
	}
	if strings.Contains(out, "CleanedUpOldCodeStep01L") {
		t.Fatalf("CAL035 must remove the commented-out code lines:\n%s", out)
	}
	if strings.Contains(out, "ApplyRetentionPoliciesForAllOpenEntries(TelemarketingSelectionCodeL") {
		t.Fatalf("CAL030 must wrap the long telemetry call:\n%s", out)
	}

	warnLines := map[int]string{}
	var warned []Diagnostic
	for _, d := range res.Diagnostics {
		if d.Rule == config.RuleIndentation && d.Severity == SeverityWarning && !d.Fixed {
			warned = append(warned, d)
		}
	}
	if len(warned) != 1 {
		t.Fatalf("expected exactly one unfixed [CAL030] overlong warning, got %+v\n%s", warned, out)
	}
	d := warned[0]
	diagLines := strings.Split(string(res.Output), "\n")
	if d.Line < 1 || d.Line > len(diagLines) {
		t.Fatalf("warning line %d out of range (%d lines):\n%s", d.Line, len(diagLines), out)
	}
	target := strings.TrimRight(diagLines[d.Line-1], "\r")
	if want := "      " + longComment; target != want {
		t.Fatalf("warning line %d must be the overlong comment line:\n GOT  %q\n WANT %q", d.Line, target, want)
	}
	warnLines[d.Line] = target

	var maxLenP, charsP int
	if _, err := fmt.Sscanf(d.Message, "line exceeds %d-character limit (%d chars)", &maxLenP, &charsP); err != nil {
		t.Fatalf("cannot parse warning message %q: %v", d.Message, err)
	}
	if maxLenP != 132 {
		t.Fatalf("warning must reference the 132-char limit, got %d", maxLenP)
	}
	if n := codeBlockRuneLen(target, 6); n != charsP {
		t.Fatalf("message chars=%d but codeBlockRuneLen(target, 6)=%d for %q", charsP, n, target)
	}

	res2, err := Process(res.Output, cfg, ws)
	if err != nil {
		t.Fatalf("second Process failed: %v", err)
	}
	if res2.Changed {
		t.Fatalf("final output not idempotent:\n%s", string(res2.Output))
	}
	var warned2 []Diagnostic
	for _, dd := range res2.Diagnostics {
		if dd.Rule == config.RuleIndentation && dd.Severity == SeverityWarning && !dd.Fixed {
			warned2 = append(warned2, dd)
		}
	}
	if len(warned2) != 1 || warned2[0].Line != d.Line {
		t.Fatalf("second run must repeat the exact warning: %+v", warned2)
	}
}

// Bugs-3 task 6: for an embedded FIELDS table trigger the [CAL030] overlong-line
// warning must carry the exact 1-based line in res.Output, even though Pass 9
// removes an empty trigger above it (line shift) and the trigger body starts on
// the property line itself ("OnValidate=BEGIN").
func TestOverlongLineFinalPassTableTriggerExactLineNumber(t *testing.T) {
	tmp := t.TempDir()

	longComment := "// this retention note documents why validated customer entries stay queued for telemetry export until the compliance archive job completes"
	fieldHead1 := "    { 1   ;   ;Zero Flag         ;Boolean        ;OnValidate=BEGIN"
	fieldHead2 := "    { 2   ;   ;Retention Flag    ;Boolean        ;OnValidate=BEGIN"
	baseIndent2 := strings.Index(fieldHead2, "BEGIN")
	if baseIndent2 < 40 {
		t.Fatalf("precondition: trigger BaseIndent must be >= 40, got %d", baseIndent2)
	}
	codeOrigin2 := baseIndent2 + 2
	if codeBlockRuneLen(strings.Repeat(" ", codeOrigin2)+longComment, codeOrigin2) <= 132 {
		t.Fatalf("precondition: comment must exceed 132 chars from BEGIN + 2, got %d",
			codeBlockRuneLen(strings.Repeat(" ", codeOrigin2)+longComment, codeOrigin2))
	}

	src := strings.Join([]string{
		"OBJECT Table 50906 Exact Line Trigger",
		"{",
		"  OBJECT-PROPERTIES",
		"  {",
		"    Date=05.12.26;",
		"    Time=12:00:00;",
		"    Modified=Yes;",
		"    Version List=TEST;",
		"  }",
		"  PROPERTIES",
		"  {",
		"  }",
		"  FIELDS",
		"  {",
		fieldHead1,
		strings.Repeat(" ", strings.Index(fieldHead1, "BEGIN")) + "END;",
		"    }",
		fieldHead2,
		strings.Repeat(" ", codeOrigin2) + longComment,
		strings.Repeat(" ", baseIndent2) + "END;",
		"    }",
		"  }",
		"  CODE",
		"  {",
		"    BEGIN",
		"    END.",
		"  }",
		"}",
	}, "\r\n") + "\r\n"

	cfg := config.Default()
	ws := objectfile.NewWorkspaceIndex(tmp, cfg.FileNaming)
	if err := os.WriteFile(filepath.Join(tmp, "t50906 - Exact Line Trigger.txt"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := Process([]byte(src), cfg, ws)
	if err != nil {
		t.Fatalf("Process failed: %v", err)
	}
	out := string(res.Output)

	if n := strings.Count(out, "OnValidate"); n != 1 {
		t.Fatalf("the empty field trigger must be removed, leaving exactly one OnValidate (got %d):\n%s", n, out)
	}
	foundCommentOnly := false
	for _, d := range res.Diagnostics {
		if strings.Contains(d.Message, "contains only comments") {
			foundCommentOnly = true
		}
	}
	if !foundCommentOnly {
		t.Fatalf("comment-only trigger must produce a warning:\n%+v", res.Diagnostics)
	}

	var warned []Diagnostic
	for _, d := range res.Diagnostics {
		if d.Rule == config.RuleIndentation && d.Severity == SeverityWarning && !d.Fixed {
			warned = append(warned, d)
		}
	}
	if len(warned) != 1 {
		t.Fatalf("expected exactly one unfixed [CAL030] overlong warning, got %+v\n%s", warned, out)
	}
	d := warned[0]
	diagLines := strings.Split(string(res.Output), "\n")
	if d.Line < 1 || d.Line > len(diagLines) {
		t.Fatalf("warning line %d out of range (%d lines):\n%s", d.Line, len(diagLines), out)
	}
	target := strings.TrimRight(diagLines[d.Line-1], "\r")
	if !strings.Contains(target, "retention note documents") {
		t.Fatalf("warning line %d must be the overlong comment line, got %q:\n%s", d.Line, target, out)
	}
	headIdx := strings.Index(target, "BEGIN")
	if headIdx < 0 {
		if hi := strings.Index(out, "OnValidate=BEGIN"); hi >= 0 {
			lineStart := strings.LastIndex(out[:hi], "\n") + 1
			headIdx = strings.Index(out[lineStart:], "BEGIN")
		}
	}
	if headIdx < 0 {
		t.Fatalf("cannot locate BEGIN indent in output:\n%s", out)
	}
	var maxLenP, charsP int
	if _, err := fmt.Sscanf(d.Message, "line exceeds %d-character limit (%d chars)", &maxLenP, &charsP); err != nil {
		t.Fatalf("cannot parse warning message %q: %v", d.Message, err)
	}
	if n := codeBlockRuneLen(target, headIdx+2); n != charsP {
		t.Fatalf("message chars=%d but codeBlockRuneLen(target, %d)=%d for %q", charsP, headIdx+2, n, target)
	}

	res2, err := Process(res.Output, cfg, ws)
	if err != nil {
		t.Fatalf("second Process failed: %v", err)
	}
	if res2.Changed {
		t.Fatalf("table trigger output not idempotent:\n%s", string(res2.Output))
	}
}

// Bugs-3 task 6: in diff mode (ModePartial) overlong-line warnings must also hit
// the exact final line: only NEW overlong lines warn, wrapped new lines above
// shift the warned line, and old untouched overlong lines stay silent.
func TestOverlongLineFinalPassDiffModeExactLineNumbers(t *testing.T) {
	tmp := t.TempDir()

	longComment := "// this diff telemetry retention note explains why queued session rows stay archived until the monthly compliance cleanup job completes"
	if codeBlockRuneLen("      "+longComment, 6) <= 132 {
		t.Fatalf("precondition: comment must exceed 132 chars from BEGIN + 2, got %d", codeBlockRuneLen("      "+longComment, 6))
	}

	baseLines := []string{
		"OBJECT Codeunit 50907 Exact Diff Lines",
		"{",
		"  OBJECT-PROPERTIES",
		"  {",
		"    Date=05.12.26;",
		"    Time=12:00:00;",
		"    Modified=Yes;",
		"    Version List=TEST;",
		"  }",
		"  PROPERTIES",
		"  {",
		"  }",
		"  CODE",
		"  {",
		"    PROCEDURE SyncAll@10();",
		"    VAR",
		"      TelemetryCounterL@1000 : Integer;",
		"    BEGIN",
		"      TelemetryCounterL := 0;",
		"      TelemetryCounterL := TelemetryCounterL + 1;",
		"      SaveBatchRunResult(TelemetryCounterL);",
		"    END;",
		"",
		"    PROCEDURE SaveBatchRunResult@11(CounterP@1000 : Integer);",
		"    BEGIN",
		"      // archived batch results are never rewritten by the incremental sync worker",
		"    END;",
		"",
		"    BEGIN",
		"    END.",
		"  }",
		"}",
	}
	base := strings.Join(baseLines, "\r\n") + "\r\n"

	currLines := []string{
		"OBJECT Codeunit 50907 Exact Diff Lines",
		"{",
		"  OBJECT-PROPERTIES",
		"  {",
		"    Date=05.12.26;",
		"    Time=12:00:00;",
		"    Modified=Yes;",
		"    Version List=TEST;",
		"  }",
		"  PROPERTIES",
		"  {",
		"  }",
		"  CODE",
		"  {",
		"    PROCEDURE SyncAll@10();",
		"    VAR",
		"      TelemetryCounterL@1000 : Integer;",
		"    BEGIN",
		"      TelemetryBatchMgt.ApplyRetentionPoliciesForAllOpenEntries(TelemarketingSelectionCodeL, SalesHeaderNumberL, SalesHeaderPostingDateL, OldDocumentNoOccurrenceL);",
		"      "+longComment,
		"      TelemetryCounterL := 0;",
		"      TelemetryCounterL := TelemetryCounterL + 1;",
		"      SaveBatchRunResult(TelemetryCounterL);",
		"    END;",
		"",
		"    PROCEDURE SaveBatchRunResult@11(CounterP@1000 : Integer);",
		"    BEGIN",
		"      // archived batch results are never rewritten by the incremental sync worker",
		"    END;",
		"",
		"    BEGIN",
		"    END.",
		"  }",
		"}",
	}
	curr := strings.Join(currLines, "\r\n") + "\r\n"

	cfg := config.Default()
	cfg.Diff.MaxOldFunctionLines = 2
	ws := objectfile.NewWorkspaceIndex(tmp, cfg.FileNaming)
	if err := os.WriteFile(filepath.Join(tmp, "c50907 - Exact Diff Lines.txt"), []byte(curr), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := ProcessDiff([]byte(base), []byte(curr), cfg, ws)
	if err != nil {
		t.Fatalf("ProcessDiff failed: %v", err)
	}
	out := string(res.Output)

	var warned []Diagnostic
	for _, d := range res.Diagnostics {
		if d.Rule == config.RuleIndentation && d.Severity == SeverityWarning && !d.Fixed {
			warned = append(warned, d)
		}
	}
	if len(warned) != 1 {
		t.Fatalf("expected exactly one unfixed [CAL030] overlong warning in diff mode, got %+v\n%s", warned, out)
	}
	d := warned[0]
	diagLines := strings.Split(string(res.Output), "\n")
	if d.Line < 1 || d.Line > len(diagLines) {
		t.Fatalf("warning line %d out of range (%d lines):\n%s", d.Line, len(diagLines), out)
	}
	target := strings.TrimRight(diagLines[d.Line-1], "\r")
	if want := "      " + longComment; target != want {
		t.Fatalf("warning line %d must be the inserted overlong comment line:\n GOT  %q\n WANT %q", d.Line, target, want)
	}
	var maxLenP, charsP int
	if _, err := fmt.Sscanf(d.Message, "line exceeds %d-character limit (%d chars)", &maxLenP, &charsP); err != nil {
		t.Fatalf("cannot parse warning message %q: %v", d.Message, err)
	}
	if n := codeBlockRuneLen(target, 6); n != charsP {
		t.Fatalf("message chars=%d but codeBlockRuneLen(target, 6)=%d for %q", charsP, n, target)
	}
}

// Regression test: IF (JobRouteLineL.Status IN [...]) THEN BEGIN after >10 earlier
// redundant paren pairs in the same procedure must strip the redundant outer parens,
// wrap the IN list one element per line, and place THEN BEGIN on its own line under IF.
func TestParenthesizedLongIfInListEndToEnd(t *testing.T) {
	var bodyLines []string
	for i := 1; i <= 12; i++ {
		bodyLines = append(bodyLines, fmt.Sprintf("      IF (CountL = %d) THEN", i))
		bodyLines = append(bodyLines, fmt.Sprintf("        CountL += %d;", i))
	}
	bodyLines = append(bodyLines,
		"      IF (JobRouteLineL.Status IN [JobRouteLineL.Status::Planning,JobRouteLineL.Status::Quote,JobRouteLineL.Status::Preplanned,JobRouteLineL.Status::Completed]) THEN BEGIN",
		"        CountL += 1;",
		"        CountL += 2;",
		"      END;",
	)

	src := "OBJECT Codeunit 50908 Parenthesized IN List\r\n" +
		"{\r\n" +
		"  OBJECT-PROPERTIES\r\n" +
		"  {\r\n" +
		"    Date=10.12.26;\r\n" +
		"    Time=12:00:00;\r\n" +
		"    Modified=Yes;\r\n" +
		"    Version List=TEST;\r\n" +
		"  }\r\n" +
		"  PROPERTIES\r\n" +
		"  {\r\n" +
		"  }\r\n" +
		"  CODE\r\n" +
		"  {\r\n" +
		"    PROCEDURE CheckStatus@1();\r\n" +
		"    VAR\r\n" +
		"      JobRouteLineL@1000 : Record 36;\r\n" +
		"      CountL@1001 : Integer;\r\n" +
		"    BEGIN\r\n" +
		strings.Join(bodyLines, "\r\n") + "\r\n" +
		"    END;\r\n" +
		"\r\n" +
		"    BEGIN\r\n" +
		"    END.\r\n" +
		"  }\r\n" +
		"}\r\n"

	cfg := config.Default()
	ws := testWorkspace(t)
	res1, err := Process([]byte(src), cfg, ws)
	if err != nil {
		t.Fatalf("Process failed: %v", err)
	}
	out1 := string(res1.Output)

	wantBlock := strings.Join([]string{
		"      IF JobRouteLineL.Status IN",
		"        [JobRouteLineL.Status::Planning,",
		"         JobRouteLineL.Status::Quote,",
		"         JobRouteLineL.Status::Preplanned,",
		"         JobRouteLineL.Status::Completed]",
		"      THEN BEGIN",
		"        CountL += 1;",
		"        CountL += 2;",
		"      END;",
	}, "\r\n")
	if !strings.Contains(out1, wantBlock) {
		t.Fatalf("parenthesized long IF IN [...] mismatch:\n--- WANT ---\n%s\n--- GOT ---\n%s", wantBlock, out1)
	}
	if strings.Contains(out1, "IF (CountL = 12)") {
		t.Fatalf("earlier redundant parens past the 10th pair were not removed:\n%s", out1)
	}

	res2, err := Process(res1.Output, cfg, ws)
	if err != nil {
		t.Fatalf("second Process failed: %v", err)
	}
	if res2.Changed {
		t.Fatalf("output not idempotent:\n--- PASS 1 ---\n%s\n--- PASS 2 ---\n%s", out1, string(res2.Output))
	}
}

// When parentheses around an overlong IN [...] list must stay (e.g. NOT (... IN [...]),
// (...) AND (... IN [...]), or CAL021 disabled), formatInLists + applyBeginPlacement must
// still move THEN BEGIN / DO BEGIN onto its own line directly under IF / WHILE in one pass.
func TestFormatInListsWithSurroundingParensMovesThenBeginToOwnLine(t *testing.T) {
	in := strings.Join([]string{
		"    BEGIN",
		"      IF NOT (JobRouteLineL.Status IN [JobRouteLineL.Status::Planning, JobRouteLineL.Status::Quote, JobRouteLineL.Status::Preplanned, JobRouteLineL.Status::Completed]) THEN BEGIN",
		"        DoA();",
		"        DoB();",
		"      END;",
		"",
		"      IF (FlagL) AND (JobRouteLineL.Status IN [JobRouteLineL.Status::Planning, JobRouteLineL.Status::Quote, JobRouteLineL.Status::Preplanned, JobRouteLineL.Status::Completed]) THEN BEGIN",
		"        DoA();",
		"        DoB();",
		"      END;",
		"",
		"      IF (JobRouteLineL.Status IN [JobRouteLineL.Status::Planning, JobRouteLineL.Status::Quote, JobRouteLineL.Status::Preplanned, JobRouteLineL.Status::Completed]) AND (FlagL) THEN BEGIN",
		"        DoA();",
		"        DoB();",
		"      END;",
		"    END;",
	}, "\r\n") + "\r\n"

	want := strings.Join([]string{
		"    BEGIN",
		"      IF NOT (JobRouteLineL.Status IN",
		"        [JobRouteLineL.Status::Planning,",
		"         JobRouteLineL.Status::Quote,",
		"         JobRouteLineL.Status::Preplanned,",
		"         JobRouteLineL.Status::Completed])",
		"      THEN BEGIN",
		"        DoA();",
		"        DoB();",
		"      END;",
		"",
		"      IF (FlagL) AND (JobRouteLineL.Status IN",
		"        [JobRouteLineL.Status::Planning,",
		"         JobRouteLineL.Status::Quote,",
		"         JobRouteLineL.Status::Preplanned,",
		"         JobRouteLineL.Status::Completed])",
		"      THEN BEGIN",
		"        DoA();",
		"        DoB();",
		"      END;",
		"",
		"      IF (JobRouteLineL.Status IN",
		"        [JobRouteLineL.Status::Planning,",
		"         JobRouteLineL.Status::Quote,",
		"         JobRouteLineL.Status::Preplanned,",
		"         JobRouteLineL.Status::Completed]) AND (FlagL)",
		"      THEN BEGIN",
		"        DoA();",
		"        DoB();",
		"      END;",
		"    END;",
	}, "\r\n") + "\r\n"

	got, diags := formatWithWrap(in, 132)
	if got != want {
		t.Fatalf("parenthesized IN [...] formatting mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", got, want)
	}
	if len(diags) != 0 {
		t.Errorf("expected no warnings, got %+v", diags)
	}
	got2, _ := formatWithWrap(got, 132)
	if got2 != got {
		t.Fatalf("parenthesized IN [...] formatting not idempotent:\n--- PASS 1 ---\n%s\n--- PASS 2 ---\n%s", got, got2)
	}
}

// Long single-line assignment ("> maxLen") must wrap AFTER the assignment operator
// (":=", "+=", "-=", "*=", "/=") FIRST, then split the RHS on top-level logical
// operators (AND/OR/XOR), keeping each boolean condition -- including a single-line
// IN [...] -- intact on its own line whenever possible. A trailing '//' comment must
// never re-push the final line back over maxLen.
//
// This is the exact NAV-46614 reproduction: formatInLists previously exploded the
// IN [...] before wrapLongLines ran (shortening line 1 under maxLen so the assignment
// never broke after ':='), and packChunks ignored the trailing comment so the last
// line blew past the limit.
func TestWrapLongAssignmentBreaksAfterAssignAndKeepsConditionsIntact(t *testing.T) {
	in := strings.Join([]string{
		"    BEGIN",
		"      SkipValidateStatusReasonCodeL := FA46614L AND (FishTmpL.Код2 = '') AND (JobRouteLineL.Status IN [JobRouteLineL.Status::Returned,JobRouteLineL.Status::Rejected]);// LCG DY NAV-46614 23.07.2026",
		"    END;",
	}, "\r\n") + "\r\n"

	want := strings.Join([]string{
		"    BEGIN",
		"      SkipValidateStatusReasonCodeL :=",
		"        FA46614L AND (FishTmpL.Код2 = '') AND",
		"        (JobRouteLineL.Status IN [JobRouteLineL.Status::Returned, JobRouteLineL.Status::Rejected]); // LCG DY NAV-46614 23.07.2026",
		"    END;",
	}, "\r\n") + "\r\n"

	got, diags := formatWithWrap(in, 132)
	if got != want {
		t.Fatalf("long assignment wrap mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", got, want)
	}
	if len(diags) != 0 {
		t.Errorf("expected no warnings, got %+v", diags)
	}
	for _, l := range strings.Split(got, "\r\n") {
		if n := codeBlockRuneLen(l, 6); n > 132 {
			t.Errorf("line still exceeds 132 chars from BEGIN + 2 (%d): %q", n, l)
		}
	}
	got2, _ := formatWithWrap(got, 132)
	if got2 != got {
		t.Fatalf("long assignment wrap not idempotent:\n--- PASS 1 ---\n%s\n--- PASS 2 ---\n%s", got, got2)
	}

	// Nested block: same structure shifted by +2 at each level.
	inNested := strings.Join([]string{
		"    BEGIN",
		"      IF Cond THEN BEGIN",
		"        SkipValidateStatusReasonCodeL := FA46614L AND (FishTmpL.Код2 = '') AND (JobRouteLineL.Status IN [JobRouteLineL.Status::Returned,JobRouteLineL.Status::Rejected]);// LCG DY NAV-46614 23.07.2026",
		"      END;",
		"    END;",
	}, "\r\n") + "\r\n"
	wantNested := strings.Join([]string{
		"    BEGIN",
		"      IF Cond THEN BEGIN",
		"        SkipValidateStatusReasonCodeL :=",
		"          FA46614L AND (FishTmpL.Код2 = '') AND",
		"          (JobRouteLineL.Status IN [JobRouteLineL.Status::Returned, JobRouteLineL.Status::Rejected]); // LCG DY NAV-46614 23.07.2026",
		"      END;",
		"    END;",
	}, "\r\n") + "\r\n"
	gotNested, diagsNested := formatWithWrap(inNested, 132)
	if gotNested != wantNested {
		t.Fatalf("nested long assignment wrap mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", gotNested, wantNested)
	}
	if len(diagsNested) != 0 {
		t.Errorf("nested: expected no warnings, got %+v", diagsNested)
	}
	gotNested2, _ := formatWithWrap(gotNested, 132)
	if gotNested2 != gotNested {
		t.Fatalf("nested long assignment wrap not idempotent:\n%s", gotNested2)
	}

	// Compound assignment operators wrap the same way (break after '+=' first).
	inCompound := strings.Join([]string{
		"    BEGIN",
		"      CounterFlagL += FA46614L AND (FishTmpL.Код2 = '') AND (JobRouteLineL.Status IN [JobRouteLineL.Status::Returned,JobRouteLineL.Status::Rejected]);// LCG DY NAV-46614 23.07.2026",
		"    END;",
	}, "\r\n") + "\r\n"
	gotCompound, diagsCompound := formatWithWrap(inCompound, 132)
	if !strings.HasPrefix(strings.Split(gotCompound, "\r\n")[1], "      CounterFlagL +=") {
		t.Fatalf("compound assignment must break after '+=':\n%s", gotCompound)
	}
	if !strings.Contains(gotCompound, "        FA46614L AND (FishTmpL.Код2 = '') AND\r\n") {
		t.Fatalf("compound assignment RHS must split on top-level AND:\n%s", gotCompound)
	}
	if len(diagsCompound) != 0 {
		t.Errorf("compound: expected no warnings, got %+v", diagsCompound)
	}
	gotCompound2, _ := formatWithWrap(gotCompound, 132)
	if gotCompound2 != gotCompound {
		t.Fatalf("compound assignment wrap not idempotent:\n%s", gotCompound2)
	}
}

// Requirement #2: an IN [...] clause that is STILL longer than maxLen even after the
// assignment wraps after ':=' and 'AND' must be exploded one element per line
// (formatInLists re-runs after wrapLongLines), while the ':=' and 'AND' breaks happen
// first. Result must be fully within maxLen and idempotent.
func TestWrapLongAssignmentExplodesStillOverlongInList(t *testing.T) {
	in := strings.Join([]string{
		"    BEGIN",
		"      SkipL := AAAAAND11111L AND (VeryLongRecordName.VeryLongFieldCode IN [VeryLongRecordName.VeryLongFieldCode::ValueOneAlpha, VeryLongRecordName.VeryLongFieldCode::ValueTwoBravo, VeryLongRecordName.VeryLongFieldCode::ValueThreeCharlie, VeryLongRecordName.VeryLongFieldCode::ValueFourDelta]);",
		"    END;",
	}, "\r\n") + "\r\n"

	if codeBlockRuneLen("        (VeryLongRecordName.VeryLongFieldCode IN [VeryLongRecordName.VeryLongFieldCode::ValueOneAlpha, VeryLongRecordName.VeryLongFieldCode::ValueTwoBravo, VeryLongRecordName.VeryLongFieldCode::ValueThreeCharlie, VeryLongRecordName.VeryLongFieldCode::ValueFourDelta]);", 6) <= 132 {
		t.Fatalf("precondition: IN [...] condition line must exceed 132 chars from BEGIN + 2")
	}

	want := strings.Join([]string{
		"    BEGIN",
		"      SkipL :=",
		"        AAAAAND11111L AND",
		"        (VeryLongRecordName.VeryLongFieldCode IN",
		"          [VeryLongRecordName.VeryLongFieldCode::ValueOneAlpha,",
		"           VeryLongRecordName.VeryLongFieldCode::ValueTwoBravo,",
		"           VeryLongRecordName.VeryLongFieldCode::ValueThreeCharlie,",
		"           VeryLongRecordName.VeryLongFieldCode::ValueFourDelta]);",
		"    END;",
	}, "\r\n") + "\r\n"

	got, diags := formatWithWrap(in, 132)
	if got != want {
		t.Fatalf("overlong IN [...] after assignment wrap mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", got, want)
	}
	if len(diags) != 0 {
		t.Errorf("expected no warnings, got %+v", diags)
	}
	for _, l := range strings.Split(got, "\r\n") {
		if n := codeBlockRuneLen(l, 6); n > 132 {
			t.Errorf("line still exceeds 132 chars from BEGIN + 2 (%d): %q", n, l)
		}
	}
	if !strings.HasPrefix(strings.Split(got, "\r\n")[1], "      SkipL :=") {
		t.Fatalf("assignment must break after ':=' first:\n%s", got)
	}
	got2, _ := formatWithWrap(got, 132)
	if got2 != got {
		t.Fatalf("overlong IN [...] assignment wrap not idempotent:\n--- PASS 1 ---\n%s\n--- PASS 2 ---\n%s", got, got2)
	}
}

// Requirement #3: when the assignment's code fits within maxLen but a trailing '//'
// comment pushes the whole line over the limit, the assignment still wraps after ':='
// so every resulting line (comment included) is within maxLen with zero warnings. A
// short statement glued to an unbreakably huge comment must be left intact rather than
// mangled into still-overlong fragments.
func TestWrapAssignmentTrailingCommentOverflow(t *testing.T) {
	comment := "// " + strings.Repeat("x", 100)
	in := strings.Join([]string{
		"    BEGIN",
		"      StatusValidationFlagComputedL := TotalAmountL; " + comment,
		"    END;",
	}, "\r\n") + "\r\n"
	if codeBlockRuneLen("      StatusValidationFlagComputedL := TotalAmountL;", 6) > 132 {
		t.Fatalf("precondition: code portion must fit within 132 chars from BEGIN + 2")
	}
	if codeBlockRuneLen("      StatusValidationFlagComputedL := TotalAmountL; "+comment, 6) <= 132 {
		t.Fatalf("precondition: full line with comment must exceed 132 chars from BEGIN + 2")
	}

	want := strings.Join([]string{
		"    BEGIN",
		"      StatusValidationFlagComputedL :=",
		"        TotalAmountL; " + comment,
		"    END;",
	}, "\r\n") + "\r\n"

	got, diags := formatWithWrap(in, 132)
	if got != want {
		t.Fatalf("trailing-comment overflow wrap mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", got, want)
	}
	if len(diags) != 0 {
		t.Errorf("expected no warnings after wrapping trailing comment, got %+v", diags)
	}
	for _, l := range strings.Split(got, "\r\n") {
		if n := codeBlockRuneLen(l, 6); n > 132 {
			t.Errorf("wrapped line still exceeds 132 chars from BEGIN + 2 (%d): %q", n, l)
		}
	}
	got2, _ := formatWithWrap(got, 132)
	if got2 != got {
		t.Fatalf("trailing-comment overflow wrap not idempotent:\n%s", got2)
	}

	huge := "// " + strings.Repeat("z", 150)
	inShort := strings.Join([]string{
		"    BEGIN",
		"      TotalL := AlphaBetaGammaDeltaEpsilonZetaEtaThetaIotaKappaL; " + huge,
		"    END;",
	}, "\r\n") + "\r\n"
	gotShort, _ := formatWithWrap(inShort, 132)
	if gotShort != inShort {
		t.Fatalf("short code with an unbreakable huge comment must stay intact:\n--- GOT ---\n%s", gotShort)
	}
}

// Requirement #4: an already-multiline IN [...] inside an assignment continues to be
// normalized one element per line and stays idempotent (the deferral only affects
// single-line IN [...] clauses on an overlong assignment line).
func TestMultilineInListInsideAssignmentStaysFormatted(t *testing.T) {
	in := strings.Join([]string{
		"    BEGIN",
		"      FlagL := (Rec.Status = Rec.Status::Open) AND (Rec.Kind IN [Rec.Kind::A,",
		"         Rec.Kind::B, Rec.Kind::C]);",
		"    END;",
	}, "\r\n") + "\r\n"

	want := strings.Join([]string{
		"    BEGIN",
		"      FlagL := (Rec.Status = Rec.Status::Open) AND (Rec.Kind IN",
		"        [Rec.Kind::A,",
		"         Rec.Kind::B,",
		"         Rec.Kind::C]);",
		"    END;",
	}, "\r\n") + "\r\n"

	got, diags := formatWithWrap(in, 132)
	if got != want {
		t.Fatalf("multiline IN [...] inside assignment mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", got, want)
	}
	if len(diags) != 0 {
		t.Errorf("expected no warnings, got %+v", diags)
	}
	got2, _ := formatWithWrap(got, 132)
	if got2 != got {
		t.Fatalf("multiline IN [...] inside assignment not idempotent:\n--- PASS 1 ---\n%s\n--- PASS 2 ---\n%s", got, got2)
	}
}

// End-to-end: the full Process() pipeline formats the NAV-46614 reproduction (with
// unspaced commas and a glued '//' comment) into the expected wrapped assignment,
// produces zero unfixed warnings, and is idempotent on a second run.
func TestLongAssignmentInListEndToEndProcess(t *testing.T) {
	src := "OBJECT Codeunit 50909 Assign Wrap IN\r\n" +
		"{\r\n" +
		"  OBJECT-PROPERTIES\r\n" +
		"  {\r\n" +
		"    Date=10.12.26;\r\n" +
		"    Time=12:00:00;\r\n" +
		"    Modified=Yes;\r\n" +
		"    Version List=TEST;\r\n" +
		"  }\r\n" +
		"  PROPERTIES\r\n" +
		"  {\r\n" +
		"  }\r\n" +
		"  CODE\r\n" +
		"  {\r\n" +
		"    PROCEDURE CheckSkip@1();\r\n" +
		"    VAR\r\n" +
		"      JobRouteLineL@1000 : Record 36;\r\n" +
		"      FishTmpL@1003 : TEMPORARY Record 36;\r\n" +
		"      SkipValidateStatusReasonCodeL@1001 : Boolean;\r\n" +
		"      FA46614L@1002 : Boolean;\r\n" +
		"    BEGIN\r\n" +
		"      SkipValidateStatusReasonCodeL := FA46614L AND (FishTmpL.Код2 = '') AND (JobRouteLineL.Status IN [JobRouteLineL.Status::Returned,JobRouteLineL.Status::Rejected]);// LCG DY NAV-46614 23.07.2026\r\n" +
		"    END;\r\n" +
		"\r\n" +
		"    BEGIN\r\n" +
		"    END.\r\n" +
		"  }\r\n" +
		"}\r\n"

	cfg := config.Default()
	ws := testWorkspace(t)
	res1, err := Process([]byte(src), cfg, ws)
	if err != nil {
		t.Fatalf("Process failed: %v", err)
	}
	out1 := string(res1.Output)

	wantBlock := strings.Join([]string{
		"      SkipValidateStatusReasonCodeL :=",
		"        FA46614L AND (FishTmpL.Код2 = '') AND",
		"        (JobRouteLineL.Status IN [JobRouteLineL.Status::Returned, JobRouteLineL.Status::Rejected]); // LCG DY NAV-46614 23.07.2026",
	}, "\r\n")
	if !strings.Contains(out1, wantBlock) {
		t.Fatalf("Process assignment wrap block mismatch:\n--- WANT ---\n%s\n--- GOT ---\n%s", wantBlock, out1)
	}
	for _, l := range strings.Split(out1, "\r\n") {
		if n := codeBlockRuneLen(l, 6); n > 132 {
			t.Errorf("output line exceeds 132 chars from BEGIN + 2 (%d): %q", n, l)
		}
	}
	for _, d := range res1.Diagnostics {
		if d.Severity == SeverityWarning && !d.Fixed {
			t.Errorf("unexpected unfixed warning: %+v", d)
		}
	}
	res2, err := Process(res1.Output, cfg, ws)
	if err != nil {
		t.Fatalf("second Process failed: %v", err)
	}
	if res2.Changed {
		t.Fatalf("Process output not idempotent:\n--- PASS 1 ---\n%s\n--- PASS 2 ---\n%s", out1, string(res2.Output))
	}
}
