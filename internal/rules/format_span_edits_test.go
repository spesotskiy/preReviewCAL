package rules

import (
	"path/filepath"
	"strings"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/objectfile"
)

// formatSpanTestConfig enables only the formatting rules (CAL030-CAL035) so
// Pass 8 (runFormatRules) and the read-only Pass 10 overlong-line check run
// without unrelated refactoring rules changing offsets or identifiers.
func formatSpanTestConfig() *config.Config {
	cfg := config.AllDisabled()
	for _, code := range []string{
		config.RuleIndentation,
		config.RuleBeginPlacement,
		config.RuleSpacing,
		config.RuleKeywordCasing,
		config.RuleBlankLinesAndSemicols,
		config.RuleCommentedCode,
	} {
		cfg.SetRuleEnabled(code, true)
	}
	return cfg
}

func formatSpanTestWorkspace(t *testing.T, cfg *config.Config) *objectfile.WorkspaceIndex {
	t.Helper()
	return objectfile.NewWorkspaceIndex(filepath.Join(repoRoot(t), "testdata", "symbols"), cfg.FileNaming)
}

func runFormatRulesForTest(t *testing.T, src string, cfg *config.Config, fscope *diffscope.FileScope) (*objectfile.ObjectFile, []objectfile.SpanEdit, []Diagnostic) {
	t.Helper()
	obj, err := objectfile.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	edits, diags := runFormatRules(obj, cfg, formatSpanTestWorkspace(t, cfg), fscope)
	return obj, edits, diags
}

// assertValidSpanEdits verifies the granular SpanEdit contract: sorted by Start,
// in bounds, and strictly non-overlapping (adjacent edits are allowed).
func assertValidSpanEdits(t *testing.T, raw string, edits []objectfile.SpanEdit) {
	t.Helper()
	for i, ed := range edits {
		if ed.Start < 0 || ed.End < ed.Start || ed.End > len(raw) {
			t.Fatalf("edit[%d] out of bounds: %+v (raw len %d)", i, ed, len(raw))
		}
		if i > 0 {
			prev := edits[i-1]
			if prev.Start > ed.Start {
				t.Fatalf("edits not sorted by Start: %+v before %+v", prev, ed)
			}
			if prev.End > ed.Start {
				t.Fatalf("edits overlap: %+v and %+v", prev, ed)
			}
		}
	}
}

func rangesOverlap(startA, endA, startB, endB int) bool {
	return startA < endB && startB < endA
}

const spanGranularCodeunit = `OBJECT Codeunit 50100 Span Granular Codeunit
{
  OBJECT-PROPERTIES
  {
    Date=18.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE FirstProc@1(Value@1000 : Integer) Result : Integer;
    VAR
      Temp@1001 : Integer;
    BEGIN
      temp:=value+1;
      RESULT:=temp;
    END;

    PROCEDURE CleanProc@2(Value@1000 : Integer) Result : Integer;
    VAR
      CleanLocal@1001 : Integer;
    BEGIN
      CLEANLOCAL := VALUE + 1;
      RESULT := CLEANLOCAL;
    END;

    PROCEDURE ThirdProc@3(Value@1000 : Integer);
    BEGIN
      MESSAGE('%1',value);
    END;
  }
}
`

const spanGranularCodeunitExpected = `OBJECT Codeunit 50100 Span Granular Codeunit
{
  OBJECT-PROPERTIES
  {
    Date=18.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE FirstProc@1(Value@1000 : Integer) Result : Integer;
    VAR
      Temp@1001 : Integer;
    BEGIN
      temp := value + 1;
      RESULT := temp;
    END;

    PROCEDURE CleanProc@2(Value@1000 : Integer) Result : Integer;
    VAR
      CleanLocal@1001 : Integer;
    BEGIN
      CLEANLOCAL := VALUE + 1;
      RESULT := CLEANLOCAL;
    END;

    PROCEDURE ThirdProc@3(Value@1000 : Integer);
    BEGIN
      MESSAGE('%1', value);
    END;
  }
}
`

// Positive: 3 procedures, only the 1st and 3rd need formatting. The clean middle
// procedure must not be inside any SpanEdit, and no edit may cover all of CODE.
func TestFormatSpanEditsGranularCodeunit(t *testing.T) {
	cfg := formatSpanTestConfig()
	obj, edits, _ := runFormatRulesForTest(t, spanGranularCodeunit, cfg, nil)

	if len(edits) < 2 {
		t.Fatalf("want multiple granular SpanEdits, got %d: %+v", len(edits), edits)
	}
	assertValidSpanEdits(t, obj.Raw, edits)

	if obj.Code == nil {
		t.Fatalf("expected parsed CODE section")
	}
	cs := obj.CodeSection()
	if len(cs.Procedures) != 3 {
		t.Fatalf("want 3 procedures, got %d", len(cs.Procedures))
	}

	codeStart := obj.Code.StartOffset
	codeEnd := obj.Code.EndOffset
	clean := cs.Procedures[1]
	cleanStart := codeStart + clean.StartOffset
	cleanEnd := codeStart + clean.EndOffset
	dirtyRanges := [2][2]int{
		{codeStart + cs.Procedures[0].StartOffset, codeStart + cs.Procedures[0].EndOffset},
		{codeStart + cs.Procedures[2].StartOffset, codeStart + cs.Procedures[2].EndOffset},
	}
	edited := [2]bool{}

	for _, ed := range edits {
		if ed.Start <= codeStart && ed.End >= codeEnd {
			t.Fatalf("SpanEdit %+v covers the whole CODE section", ed)
		}
		if ed.Start < codeStart || ed.End > codeEnd {
			t.Fatalf("SpanEdit %+v is outside CODE section [%d,%d)", ed, codeStart, codeEnd)
		}
		if rangesOverlap(ed.Start, ed.End, cleanStart, cleanEnd) {
			t.Fatalf("clean middle procedure [%d,%d) is covered by edit %+v", cleanStart, cleanEnd, ed)
		}
		container := false
		for i, r := range dirtyRanges {
			if ed.Start >= r[0] && ed.End <= r[1] {
				edited[i] = true
				container = true
			}
		}
		if !container {
			t.Fatalf("SpanEdit %+v is not contained in an edited procedure", ed)
		}
	}
	if !edited[0] || !edited[1] {
		t.Fatalf("want localized edits in both dirty procedures, got edited=%v edits=%+v", edited, edits)
	}

	got := string(obj.ApplyEdits(edits))
	if got != spanGranularCodeunitExpected {
		t.Fatalf("formatted output mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", got, spanGranularCodeunitExpected)
	}
}

// Positive: table trigger with local VAR and BEGIN..END body emits separate edits
// for VAR and body, preserves exact output, and keeps Pass 10 OriginalLine exact
// even when formatting removes a blank line before the diagnostic.
func TestFormatSpanEditsGranularTriggerAndOriginalLine(t *testing.T) {
	const src = `OBJECT Table 50101 Span Trigger Table
{
  OBJECT-PROPERTIES
  {
    Date=18.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
    OnInsert=var
               TriggerVar@1000 : Integer;
             BEGIN

               TriggerVar:=TriggerVar+1;;
               // This deliberately long prose comment is kept on a single line by the formatter and then reported by the final read-only overlong-line check so the test can verify original line mapping across granular trigger edits.
             END;
  }
  FIELDS
  {
    { 1   ;   ;Entry No.           ;Integer        }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`
	const expected = `OBJECT Table 50101 Span Trigger Table
{
  OBJECT-PROPERTIES
  {
    Date=18.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
    OnInsert=VAR
               TriggerVar@1000 : Integer;
             BEGIN
               TriggerVar := TriggerVar + 1;
               // This deliberately long prose comment is kept on a single line by the formatter and then reported by the final read-only overlong-line check so the test can verify original line mapping across granular trigger edits.
             END;
  }
  FIELDS
  {
    { 1   ;   ;Entry No.           ;Integer        }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`

	cfg := formatSpanTestConfig()
	obj, edits, _ := runFormatRulesForTest(t, src, cfg, nil)

	if len(obj.Triggers) != 1 {
		t.Fatalf("want 1 parsed trigger, got %d", len(obj.Triggers))
	}
	tr := obj.Triggers[0]
	td := obj.ParseTrigger(tr)
	if td.LocalVars == nil {
		t.Fatalf("want trigger local VAR section")
	}
	if td.BodyStart < 0 || td.BodyEnd <= td.BodyStart {
		t.Fatalf("want trigger body, got BodyStart=%d BodyEnd=%d", td.BodyStart, td.BodyEnd)
	}
	bodySliceStart := td.BodyStart
	if ls := lineStartPos(tr.Raw, td.BodyStart); ls >= td.LocalVars.EndOffset {
		bodySliceStart = ls
	}
	varStart := tr.StartOffset + td.LocalVars.StartOffset
	varEnd := tr.StartOffset + td.LocalVars.EndOffset
	bodyStart := tr.StartOffset + bodySliceStart
	bodyEnd := tr.StartOffset + td.BodyEnd

	if len(edits) != 2 {
		t.Fatalf("want 2 granular trigger edits (VAR and body), got %d: %+v", len(edits), edits)
	}
	assertValidSpanEdits(t, obj.Raw, edits)

	varEdit, bodyEdit := edits[0], edits[1]
	if varEdit.Start != varStart || varEdit.End != varEnd {
		t.Fatalf("VAR edit mismatch: got [%d,%d), want [%d,%d)", varEdit.Start, varEdit.End, varStart, varEnd)
	}
	if bodyEdit.Start != bodyStart || bodyEdit.End != bodyEnd {
		t.Fatalf("body edit mismatch: got [%d,%d), want [%d,%d)", bodyEdit.Start, bodyEdit.End, bodyStart, bodyEnd)
	}
	for _, ed := range edits {
		if ed.Start < tr.StartOffset || ed.End > tr.EndOffset {
			t.Fatalf("edit %+v is outside trigger [%d,%d)", ed, tr.StartOffset, tr.EndOffset)
		}
		if ed.Start <= varStart && ed.End >= bodyEnd {
			t.Fatalf("edit %+v merges VAR and body into one monolithic edit", ed)
		}
		if ed.NewText == tr.Raw[ed.Start-tr.StartOffset:ed.End-tr.StartOffset] {
			t.Fatalf("edit %+v is a no-op", ed)
		}
	}

	got := string(obj.ApplyEdits(edits))
	if got != expected {
		t.Fatalf("formatted trigger output mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", got, expected)
	}

	// Full pipeline with only formatting rules enabled: Pass 10 overlong-line
	// diagnostic must report output Line 16 and OriginalLine 17 (blank line 15
	// was removed from the trigger body).
	res, err := Process([]byte(src), cfg, formatSpanTestWorkspace(t, cfg))
	if err != nil {
		t.Fatalf("Process failed: %v", err)
	}
	if string(res.Output) != expected {
		t.Fatalf("Process output mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", string(res.Output), expected)
	}
	var overlong []Diagnostic
	for _, d := range res.Diagnostics {
		if d.Rule == config.RuleIndentation && d.Severity == SeverityWarning && !d.Fixed {
			overlong = append(overlong, d)
		}
	}
	if len(overlong) != 1 {
		t.Fatalf("want exactly 1 Pass 10 overlong-line warning, got %d: %+v", len(overlong), overlong)
	}
	if overlong[0].Line != 16 || overlong[0].OriginalLine != 17 {
		t.Fatalf("overlong warning line mapping mismatch: Line=%d OriginalLine=%d, want Line=16 OriginalLine=17",
			overlong[0].Line, overlong[0].OriginalLine)
	}
}

// Negative 1: an already formatted Codeunit yields zero edits and zero diagnostics.
func TestFormatSpanEditsCleanCodeunitHasNoEdits(t *testing.T) {
	const clean = `OBJECT Codeunit 50102 Clean Format Codeunit
{
  OBJECT-PROPERTIES
  {
    Date=18.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE CleanProc@1(Value@1000 : Integer) Result : Integer;
    VAR
      LocalValue@1001 : Integer;
    BEGIN
      LocalValue := Value + 1;
      RESULT := LocalValue;
    END;
  }
}
`
	cfg := config.Default()
	obj, edits, diags := runFormatRulesForTest(t, clean, cfg, nil)
	if len(edits) != 0 {
		t.Fatalf("clean Codeunit must produce 0 SpanEdits, got %+v", edits)
	}
	if len(diags) != 0 {
		t.Fatalf("clean Codeunit must produce 0 diagnostics, got %+v", diags)
	}
	if got := string(obj.ApplyEdits(edits)); got != clean {
		t.Fatalf("clean Codeunit output changed:\n%s", got)
	}
}

// Negative 2: diff mode skips untouched dirty procedures and emits a localized
// edit only inside the modified procedure.
func TestFormatSpanEditsDiffModeSkipsUntouchedDirtyProcedure(t *testing.T) {
	const base = `OBJECT Codeunit 50103 Diff Span Scope
{
  OBJECT-PROPERTIES
  {
    Date=18.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE UntouchedProc@1(Value@1000 : Integer);
    BEGIN
      temp:=value+1;;
    END;

    PROCEDURE ModifiedProc@2(Value@1000 : Integer);
    BEGIN
      MESSAGE('%1', value);
    END;
  }
}
`
	const modified = `OBJECT Codeunit 50103 Diff Span Scope
{
  OBJECT-PROPERTIES
  {
    Date=18.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE UntouchedProc@1(Value@1000 : Integer);
    BEGIN
      temp:=value+1;;
    END;

    PROCEDURE ModifiedProc@2(Value@1000 : Integer);
    BEGIN
      MESSAGE('%1',value);
    END;
  }
}
`
	const expected = `OBJECT Codeunit 50103 Diff Span Scope
{
  OBJECT-PROPERTIES
  {
    Date=18.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE UntouchedProc@1(Value@1000 : Integer);
    BEGIN
      temp:=value+1;;
    END;

    PROCEDURE ModifiedProc@2(Value@1000 : Integer);
    BEGIN
      MESSAGE('%1', value);
    END;
  }
}
`
	cfg := formatSpanTestConfig()
	fscope, err := diffscope.Build([]byte(base), []byte(modified), cfg.Diff.MaxOldFunctionLines)
	if err != nil {
		t.Fatalf("diffscope.Build failed: %v", err)
	}
	obj, edits, _ := runFormatRulesForTest(t, modified, cfg, fscope)

	cs := obj.CodeSection()
	if len(cs.Procedures) != 2 {
		t.Fatalf("want 2 procedures, got %d", len(cs.Procedures))
	}
	if fscope.ProcScope(cs.Procedures[0]).Mode != diffscope.ModeSkip {
		t.Fatalf("untouched procedure was not classified ModeSkip")
	}
	if fscope.ProcScope(cs.Procedures[1]).Mode != diffscope.ModeFull {
		t.Fatalf("modified procedure was not classified ModeFull")
	}

	codeStart := obj.Code.StartOffset
	untouched := cs.Procedures[0]
	untouchedStart := codeStart + untouched.StartOffset
	untouchedEnd := codeStart + untouched.EndOffset
	modifiedStart := codeStart + cs.Procedures[1].StartOffset
	modifiedEnd := codeStart + cs.Procedures[1].EndOffset

	if len(edits) == 0 {
		t.Fatalf("want localized edit in modified procedure, got none")
	}
	assertValidSpanEdits(t, obj.Raw, edits)
	for _, ed := range edits {
		if ed.Start <= obj.Code.StartOffset && ed.End >= obj.Code.EndOffset {
			t.Fatalf("edit %+v covers the whole CODE section", ed)
		}
		if rangesOverlap(ed.Start, ed.End, untouchedStart, untouchedEnd) {
			t.Fatalf("untouched dirty procedure [%d,%d) was edited by %+v", untouchedStart, untouchedEnd, ed)
		}
		if ed.Start < modifiedStart || ed.End > modifiedEnd {
			t.Fatalf("edit %+v is not localized to modified procedure [%d,%d)", ed, modifiedStart, modifiedEnd)
		}
	}
	if len(edits) != 1 {
		t.Fatalf("want exactly 1 localized SpanEdit, got %d: %+v", len(edits), edits)
	}

	got := string(obj.ApplyEdits(edits))
	if got != expected {
		t.Fatalf("diff-mode formatted output mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", got, expected)
	}
	if !strings.Contains(got, "temp:=value+1;;") {
		t.Fatalf("untouched dirty procedure body changed:\n%s", got)
	}
}

// Negative 3: trailing Documentation BEGIN ... END. block stays untouched even
// when the adjacent procedure is formatted.
func TestFormatSpanEditsDocumentationBlockUntouched(t *testing.T) {
	const src = `OBJECT Codeunit 50104 Doc Block Untouched
{
  OBJECT-PROPERTIES
  {
    Date=18.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE DirtyProc@1(Value@1000 : Integer);
    BEGIN
      MESSAGE('%1',value);
    END;

    BEGIN
      lower:=1;;
      MESSAGE('%1',value);
    END.
  }
}
`
	const docBlock = `    BEGIN
      lower:=1;;
      MESSAGE('%1',value);
    END.`
	const expected = `OBJECT Codeunit 50104 Doc Block Untouched
{
  OBJECT-PROPERTIES
  {
    Date=18.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE DirtyProc@1(Value@1000 : Integer);
    BEGIN
      MESSAGE('%1', value);
    END;

    BEGIN
      lower:=1;;
      MESSAGE('%1',value);
    END.
  }
}
`
	cfg := formatSpanTestConfig()
	obj, edits, _ := runFormatRulesForTest(t, src, cfg, nil)
	if len(edits) == 0 {
		t.Fatalf("want edit for dirty procedure, got none")
	}
	assertValidSpanEdits(t, obj.Raw, edits)
	cs := obj.CodeSection()
	if cs.DocStart < 0 || cs.DocEnd <= cs.DocStart {
		t.Fatalf("expected parsed Documentation block, got DocStart=%d DocEnd=%d", cs.DocStart, cs.DocEnd)
	}
	docStart := obj.Code.StartOffset + cs.DocStart
	docEnd := obj.Code.StartOffset + cs.DocEnd
	for _, ed := range edits {
		if rangesOverlap(ed.Start, ed.End, docStart, docEnd) {
			t.Fatalf("Documentation block [%d,%d) is covered by edit %+v", docStart, docEnd, ed)
		}
	}
	got := string(obj.ApplyEdits(edits))
	if got != expected {
		t.Fatalf("formatted output mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", got, expected)
	}
	if !strings.Contains(got, docBlock) {
		t.Fatalf("Documentation block was modified:\n%s", got)
	}
}

// Edge: empty CODE section produces no edits and no diagnostics.
func TestFormatSpanEditsEmptyCodeSection(t *testing.T) {
	const src = `OBJECT Codeunit 50105 Empty Code
{
  OBJECT-PROPERTIES
  {
    Date=18.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
  }
}
`
	cfg := formatSpanTestConfig()
	obj, edits, diags := runFormatRulesForTest(t, src, cfg, nil)
	if obj.Code == nil {
		t.Fatalf("expected parsed CODE section")
	}
	if len(edits) != 0 {
		t.Fatalf("empty CODE section must produce 0 edits, got %+v", edits)
	}
	if len(diags) != 0 {
		t.Fatalf("empty CODE section must produce 0 diagnostics, got %+v", diags)
	}
	res, err := Process([]byte(src), cfg, formatSpanTestWorkspace(t, cfg))
	if err != nil {
		t.Fatalf("Process failed: %v", err)
	}
	if res.Changed || string(res.Output) != src {
		t.Fatalf("empty CODE section must be unchanged, Changed=%v output:\n%s", res.Changed, string(res.Output))
	}
}

// Edge: trigger without a local VAR section emits a single body SpanEdit and
// formats correctly.
func TestFormatSpanEditsTriggerWithoutVar(t *testing.T) {
	const src = `OBJECT Table 50102 Trigger Without Var
{
  OBJECT-PROPERTIES
  {
    Date=18.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
    OnInsert=BEGIN
               TriggerVar := 0;
               TriggerVar := TriggerVar + 1;;
             END;
  }
  FIELDS
  {
    { 1   ;   ;Entry No.           ;Integer        }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`
	const expected = `OBJECT Table 50102 Trigger Without Var
{
  OBJECT-PROPERTIES
  {
    Date=18.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
    OnInsert=BEGIN
               TriggerVar := 0;
               TriggerVar := TriggerVar + 1;
             END;
  }
  FIELDS
  {
    { 1   ;   ;Entry No.           ;Integer        }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`
	cfg := formatSpanTestConfig()
	obj, edits, _ := runFormatRulesForTest(t, src, cfg, nil)
	if len(obj.Triggers) != 1 {
		t.Fatalf("want 1 parsed trigger, got %d", len(obj.Triggers))
	}
	tr := obj.Triggers[0]
	td := obj.ParseTrigger(tr)
	if td.LocalVars != nil {
		t.Fatalf("expected trigger without VAR, got %+v", td.LocalVars)
	}
	if len(edits) != 1 {
		t.Fatalf("want exactly 1 body SpanEdit for trigger without VAR, got %d: %+v", len(edits), edits)
	}
	assertValidSpanEdits(t, obj.Raw, edits)
	ed := edits[0]
	wantStart := tr.StartOffset + td.BodyStart
	wantEnd := tr.StartOffset + td.BodyEnd
	if ed.Start != wantStart || ed.End != wantEnd {
		t.Fatalf("body edit mismatch: got [%d,%d), want [%d,%d)", ed.Start, ed.End, wantStart, wantEnd)
	}
	got := string(obj.ApplyEdits(edits))
	if got != expected {
		t.Fatalf("formatted trigger output mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", got, expected)
	}
}

// Idempotency: the second pass over formatted output yields zero edits and
// diagnostics, and Process reports Changed == false.
func TestFormatSpanEditsIdempotentSecondPass(t *testing.T) {
	cfg := formatSpanTestConfig()
	ws := formatSpanTestWorkspace(t, cfg)

	obj, edits, _ := runFormatRulesForTest(t, spanGranularCodeunit, cfg, nil)
	formatted := obj.ApplyEdits(edits)
	if string(formatted) != spanGranularCodeunitExpected {
		t.Fatalf("first pass output mismatch:\n%s", string(formatted))
	}

	obj2, err := objectfile.Parse(formatted)
	if err != nil {
		t.Fatalf("Parse formatted output failed: %v", err)
	}
	edits2, diags2 := runFormatRules(obj2, cfg, ws, nil)
	if len(edits2) != 0 {
		t.Fatalf("second runFormatRules pass must produce 0 edits, got %+v", edits2)
	}
	if len(diags2) != 0 {
		t.Fatalf("second runFormatRules pass must produce 0 diagnostics, got %+v", diags2)
	}

	res, err := Process([]byte(spanGranularCodeunit), cfg, ws)
	if err != nil {
		t.Fatalf("Process failed: %v", err)
	}
	if string(res.Output) != spanGranularCodeunitExpected {
		t.Fatalf("Process output mismatch:\n%s", string(res.Output))
	}
	res2, err := Process(res.Output, cfg, ws)
	if err != nil {
		t.Fatalf("second Process failed: %v", err)
	}
	if res2.Changed {
		t.Fatalf("second Process run must not change output:\n%s", string(res2.Output))
	}
	if len(res2.Diagnostics) != 0 {
		t.Fatalf("second Process run must produce 0 diagnostics, got %+v", res2.Diagnostics)
	}
}
