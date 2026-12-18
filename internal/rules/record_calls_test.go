package rules

import (
	"reflect"
	"strings"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/objectfile"
)

const rcCodeunitPrefix = `OBJECT Codeunit 50922 Record Calls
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
`

const rcCodeunitSuffix = `  }
}
`

const rcTablePrefix = `OBJECT Table 50923 Record Calls Table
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
  FIELDS
  {
`

const rcTableMiddle = `  }
  KEYS
  {
    {    ;No.                                   ;Clustered=Yes }
  }
  CODE
  {
`

func rcCodeunitCode(code string) string {
	return rcCodeunitPrefix + code + rcCodeunitSuffix
}

func rcTableCode(fields, code string) string {
	return rcTablePrefix + fields + rcTableMiddle + code + rcCodeunitSuffix
}

func rcParseBodies(t *testing.T, src string, fscope *diffscope.FileScope) (*objectfile.ObjectFile, recordBodyCache) {
	t.Helper()
	if fscope == nil {
		fscope = diffscope.FullFileScope()
	}
	obj, err := objectfile.Parse([]byte(src))
	if err != nil {
		t.Fatalf("objectfile.Parse: %v", err)
	}
	return obj, analyzeRecordBodies(obj, nil, fscope)
}

func rcRunRunTrigger(bodies recordBodyCache, fix bool) ([]objectfile.SpanEdit, []Diagnostic) {
	var edits []objectfile.SpanEdit
	var diags []Diagnostic
	for i := range bodies {
		e, d := fixRunTrigger(&bodies[i], fix)
		edits = append(edits, e...)
		diags = append(diags, d...)
	}
	return sortAndFilterSpanEdits(edits), diags
}

func rcRunFilterMask(bodies recordBodyCache) []Diagnostic {
	var diags []Diagnostic
	for i := range bodies {
		diags = append(diags, checkFilterMask(&bodies[i])...)
	}
	return diags
}

func rcRunTempTrigger(bodies recordBodyCache) []Diagnostic {
	var diags []Diagnostic
	for i := range bodies {
		diags = append(diags, checkTempTrigger(&bodies[i])...)
	}
	return diags
}

func rcLineOf(t *testing.T, src, needle string) int {
	t.Helper()
	idx := strings.Index(src, needle)
	if idx < 0 {
		t.Fatalf("line containing %q not found", needle)
	}
	return 1 + strings.Count(src[:idx], "\n")
}

func rcAssertEditsEffective(t *testing.T, raw string, edits []objectfile.SpanEdit) {
	t.Helper()
	if len(edits) == 0 {
		t.Fatal("expected edits, got none (no-op guard)")
	}
	for i, ed := range edits {
		if ed.Start < 0 || ed.End < ed.Start || ed.End > len(raw) {
			t.Fatalf("edit %d out of range: %+v", i, ed)
		}
		if ed.End == ed.Start && ed.NewText == "" {
			t.Fatalf("edit %d is an empty insertion (no-op)", i)
		}
		if ed.End > ed.Start && raw[ed.Start:ed.End] == ed.NewText {
			t.Fatalf("edit %d does not change source (no-op): %+v", i, ed)
		}
	}
	obj := &objectfile.ObjectFile{Raw: raw}
	if got := string(obj.ApplyEdits(sortAndFilterSpanEdits(edits))); got == raw {
		t.Fatal("edits produced no output change (no-op)")
	}
}

func rcFindDiagAt(diags []Diagnostic, line int) *Diagnostic {
	for i := range diags {
		if diags[i].Line == line {
			return &diags[i]
		}
	}
	return nil
}

// ---------------------------------------------------------------------------
// CAL022 (AL LC0040)
// ---------------------------------------------------------------------------

const cal022PositiveCode = `    VAR
      CustL@1000 : Record 18;
      DotNetL@1001 : DotNet "System.Text.StringBuilder";

    PROCEDURE Calls@1;
    VAR
      LocalCustL@1002 : Record 18;
    BEGIN
      CustL.INSERT();
      CustL.MODIFY();
      CustL.DELETE();
      CustL.DELETEALL();
      CustL.MODIFYALL("No.", 'X');
      LocalCustL.insert();
      IF CustL.INSERT() THEN
        MESSAGE('nested');
      CustL.MODIFYALL("No.", COPYSTR('ABC', 1, 1));
      WITH CustL DO
      BEGIN
        INSERT();
        MODIFYALL("No.", 'Y');
      END;
    END;

    BEGIN
    END.
`

const cal022PositiveWantCode = `    VAR
      CustL@1000 : Record 18;
      DotNetL@1001 : DotNet "System.Text.StringBuilder";

    PROCEDURE Calls@1;
    VAR
      LocalCustL@1002 : Record 18;
    BEGIN
      CustL.INSERT(FALSE);
      CustL.MODIFY(FALSE);
      CustL.DELETE(FALSE);
      CustL.DELETEALL(FALSE);
      CustL.MODIFYALL("No.", 'X', FALSE);
      LocalCustL.insert(FALSE);
      IF CustL.INSERT(FALSE) THEN
        MESSAGE('nested');
      CustL.MODIFYALL("No.", COPYSTR('ABC', 1, 1), FALSE);
      WITH CustL DO
      BEGIN
        INSERT(FALSE);
        MODIFYALL("No.", 'Y', FALSE);
      END;
    END;

    BEGIN
    END.
`

func TestCAL022RunTriggerFixAndWarnings(t *testing.T) {
	src := rcCodeunitCode(cal022PositiveCode)
	obj, bodies := rcParseBodies(t, src, nil)

	edits, diags := rcRunRunTrigger(bodies, true)
	rcAssertEditsEffective(t, src, edits)
	if len(edits) != 10 || len(diags) != 10 {
		t.Fatalf("want 10 CAL022 edits and diagnostics, got %d edits, %d diags: %+v", len(edits), len(diags), diags)
	}
	wantLines := []int{
		rcLineOf(t, src, "      CustL.INSERT();"),
		rcLineOf(t, src, "      CustL.MODIFY();"),
		rcLineOf(t, src, "      CustL.DELETE();"),
		rcLineOf(t, src, "      CustL.DELETEALL();"),
		rcLineOf(t, src, `      CustL.MODIFYALL("No.", 'X');`),
		rcLineOf(t, src, "      LocalCustL.insert();"),
		rcLineOf(t, src, "      IF CustL.INSERT() THEN"),
		rcLineOf(t, src, "      CustL.MODIFYALL(\"No.\", COPYSTR('ABC', 1, 1));"),
		rcLineOf(t, src, "        INSERT();"),
		rcLineOf(t, src, "        MODIFYALL(\"No.\", 'Y');"),
	}
	for i, line := range wantLines {
		d := diags[i]
		if d.Rule != config.RuleRunTrigger || d.Severity != SeverityInfo || !d.Fixed || d.Line != line {
			t.Errorf("diag[%d] = %+v, want CAL022 info fixed line %d", i, d, line)
		}
	}
	first := rcFindDiagAt(diags, wantLines[0])
	if first == nil {
		t.Fatalf("missing CAL022 diagnostic at line %d", wantLines[0])
	}
	if want := "added explicit RunTrigger=FALSE to CustL.INSERT() (LC0040)"; first.Message != want {
		t.Errorf("Message = %q, want %q", first.Message, want)
	}
	if want := "в вызов CustL.INSERT() добавлен явный параметр RunTrigger=FALSE (LC0040)"; first.LocalizedMessage("rus") != want {
		t.Errorf("LocalizedMessage(rus) = %q, want %q", first.LocalizedMessage("rus"), want)
	}
	if want := "RunTrigger parameter is omitted in CustL.INSERT(); specify FALSE explicitly (LC0040)"; first.ProblemMessage("enu") != want {
		t.Errorf("ProblemMessage(enu) = %q, want %q", first.ProblemMessage("enu"), want)
	}
	if want := "параметр RunTrigger не указан в вызове CustL.INSERT(); укажите FALSE явно (LC0040)"; first.ProblemMessage("rus") != want {
		t.Errorf("ProblemMessage(rus) = %q, want %q", first.ProblemMessage("rus"), want)
	}

	out := string(obj.ApplyEdits(edits))
	if want := rcCodeunitCode(cal022PositiveWantCode); out != want {
		t.Errorf("CAL022 fixed output mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", out, want)
	}

	// Idempotency: the fixed output has explicit FALSE everywhere.
	obj2, bodies2 := rcParseBodies(t, out, nil)
	if edits2, diags2 := rcRunRunTrigger(bodies2, true); len(edits2) != 0 || len(diags2) != 0 {
		t.Errorf("second fix pass must be a no-op, got %d edits, %d diags: %+v", len(edits2), len(diags2), diags2)
	}
	if edits2, diags2 := rcRunRunTrigger(bodies2, false); len(edits2) != 0 || len(diags2) != 0 {
		t.Errorf("warning pass on fixed output must be empty, got %d edits, %d diags", len(edits2), len(diags2))
	}
	if got := string(obj2.ApplyEdits(nil)); got != out {
		t.Errorf("idempotent output changed")
	}

	// fix=false: warning-only diagnostics and no edits.
	_, bodiesWarn := rcParseBodies(t, src, nil)
	editsWarn, diagsWarn := rcRunRunTrigger(bodiesWarn, false)
	if len(editsWarn) != 0 {
		t.Fatalf("fix=false must not return edits, got %+v", editsWarn)
	}
	if len(diagsWarn) != 10 {
		t.Fatalf("fix=false: want 10 warnings, got %d: %+v", len(diagsWarn), diagsWarn)
	}
	for i, d := range diagsWarn {
		if d.Rule != config.RuleRunTrigger || d.Severity != SeverityWarning || d.Fixed || d.Line != wantLines[i] {
			t.Errorf("warning diag[%d] = %+v, want unfixed CAL022 warning line %d", i, d, wantLines[i])
		}
	}
	warnFirst := rcFindDiagAt(diagsWarn, wantLines[0])
	if warnFirst == nil || warnFirst.Message != "RunTrigger parameter is omitted in CustL.INSERT(); specify FALSE explicitly (LC0040)" {
		t.Errorf("fix=false message = %+v", warnFirst)
	}
	if got := string(obj.ApplyEdits(editsWarn)); got != src {
		t.Errorf("fix=false must leave source unchanged")
	}
}

func TestCAL022ExactSpanEdits(t *testing.T) {
	src := rcCodeunitCode(`    PROCEDURE Exact@1;
    VAR
      CustL@1000 : Record 18;
    BEGIN
      CustL.INSERT();
      CustL.MODIFYALL("No.", 'X');
    END;

    BEGIN
    END.
`)
	obj, bodies := rcParseBodies(t, src, nil)
	if len(bodies) != 1 {
		t.Fatalf("expected 1 body, got %d", len(bodies))
	}
	edits, diags := fixRunTrigger(&bodies[0], true)
	call1 := "CustL.INSERT();"
	call2 := `CustL.MODIFYALL("No.", 'X');`
	pos1 := strings.Index(src, call1) + strings.Index(call1, "(") + 1
	pos2 := strings.Index(src, call2) + strings.LastIndex(call2, ")")
	wantEdits := []objectfile.SpanEdit{
		{Start: pos1, End: pos1, NewText: "FALSE"},
		{Start: pos2, End: pos2, NewText: ", FALSE"},
	}
	if !reflect.DeepEqual(edits, wantEdits) {
		t.Fatalf("edits = %+v, want %+v", edits, wantEdits)
	}
	if len(diags) != 2 {
		t.Fatalf("want 2 diagnostics, got %+v", diags)
	}
	wantOut := strings.NewReplacer(
		call1, "CustL.INSERT(FALSE);",
		call2, `CustL.MODIFYALL("No.", 'X', FALSE);`,
	).Replace(src)
	if got := string(obj.ApplyEdits(edits)); got != wantOut {
		t.Errorf("output mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", got, wantOut)
	}
}

func TestCAL022BareAndImplicitRecord(t *testing.T) {
	code := `    PROCEDURE BareCalls@1;
    BEGIN
      INSERT();
      MODIFY();
      DELETE();
      DELETEALL();
      MODIFYALL("No.", 'X');
      Rec.DELETE();
      xRec.MODIFY();
      xRec.INSERT;
      DELETEALL;
    END;

    BEGIN
    END.
`
	src := rcTableCode("    { 1   ;   ;No.               ;Code20         }\n", code)
	obj, bodies := rcParseBodies(t, src, nil)
	edits, diags := rcRunRunTrigger(bodies, true)
	rcAssertEditsEffective(t, src, edits)
	if len(edits) != 9 || len(diags) != 9 {
		t.Fatalf("want 9 bare/implicit Record edits, got %d edits, %d diags: %+v", len(edits), len(diags), diags)
	}
	out := string(obj.ApplyEdits(edits))
	for _, want := range []string{
		"INSERT(FALSE);", "MODIFY(FALSE);", "DELETE(FALSE);", "DELETEALL(FALSE);",
		`MODIFYALL("No.", 'X', FALSE);`, "Rec.DELETE(FALSE);", "xRec.MODIFY(FALSE);", "xRec.INSERT(FALSE);",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("bare/implicit output missing %q:\n%s", want, out)
		}
	}
	_, bodies2 := rcParseBodies(t, out, nil)
	if edits2, diags2 := rcRunRunTrigger(bodies2, true); len(edits2) != 0 || len(diags2) != 0 {
		t.Errorf("bare/implicit second pass must be a no-op, got %d edits, %d diags", len(edits2), len(diags2))
	}
}

func TestCAL022Negatives(t *testing.T) {
	src := rcCodeunitCode(`    PROCEDURE Negatives@1(RunTriggerP@1000 : Boolean);
    VAR
      CustL@1001 : Record 18;
      CustRefL@1002 : RecordRef;
      DotNetL@1003 : DotNet "System.Text.StringBuilder";
      INSERT@1004 : Integer;
    BEGIN
      CustL.INSERT(FALSE);
      CustL.INSERT(TRUE);
      CustL.INSERT(RunTriggerP);
      CustL.MODIFYALL("No.", 'X', FALSE);
      CustRefL.INSERT();
      DotNetL.INSERT();
      CustL.SomeField.INSERT();
      GetCust().INSERT();
      CustL."INSERT"();
      RunTriggerP := CustL.INSERT;
      Rec.INSERT();
      CustL.MODIFYALL("No.");
      CustL.MODIFYALL("No.", 'X', );
      CustL.DELETE( , );
      WITH CustL DO
        INSERT();
      // CustL.INSERT(); in a comment must not be flagged
      { CustL.DELETE(); in a block comment must not be flagged }
      MESSAGE('CustL.MODIFY()');
    END;

    BEGIN
    END.
`)
	obj, bodies := rcParseBodies(t, src, nil)
	edits, diags := rcRunRunTrigger(bodies, true)
	if len(edits) != 0 || len(diags) != 0 {
		t.Errorf("CAL022 negatives must produce nothing, got %d edits %+v, %d diags %+v", len(edits), edits, len(diags), diags)
	}
	if got := string(obj.ApplyEdits(edits)); got != src {
		t.Errorf("CAL022 negatives must not change source")
	}
}

// ---------------------------------------------------------------------------
// CAL068 (AL LC0050)
// ---------------------------------------------------------------------------

func TestCAL068OperatorAndPlaceholder(t *testing.T) {
	src := rcCodeunitCode(`    PROCEDURE FilterMasks@1(SearchP@1000 : Text[50]);
    VAR
      CustL@1001 : Record 18;
    BEGIN
      CustL.SETFILTER("Name", '*%1*', SearchP);
      CustL.SETFILTER("Name", '@%1', SearchP);
      CustL.SETFILTER("Name", '??%1*', SearchP);
      CustL.SETFILTER("Name", '%2*', SearchP, SearchP);
      IF CustL.SETFILTER("Name", '*%10*', SearchP) THEN
        MESSAGE('nested');
      WITH CustL DO
        SETFILTER("Name", '@%1', SearchP);
    END;

    BEGIN
    END.
`)
	obj, bodies := rcParseBodies(t, src, nil)
	diags := rcRunFilterMask(bodies)
	if len(diags) != 6 {
		t.Fatalf("want 6 CAL068 diagnostics, got %d: %+v", len(diags), diags)
	}
	cases := []struct {
		needle string
		op     string
		ph     string
	}{
		{`      CustL.SETFILTER("Name", '*%1*', SearchP);`, "*", "%1"},
		{`      CustL.SETFILTER("Name", '@%1', SearchP);`, "@", "%1"},
		{`      CustL.SETFILTER("Name", '??%1*', SearchP);`, "?", "%1"},
		{`      CustL.SETFILTER("Name", '%2*', SearchP, SearchP);`, "*", "%2"},
		{`      IF CustL.SETFILTER("Name", '*%10*', SearchP) THEN`, "*", "%10"},
		{`        SETFILTER("Name", '@%1', SearchP);`, "@", "%1"},
	}
	for i, tc := range cases {
		line := rcLineOf(t, src, tc.needle)
		wantMsg := i18n.FormatENU(i18n.MsgCAL068OperatorPlaceholder, tc.op, tc.ph)
		d := diags[i]
		if d.Rule != config.RuleFilterMask || d.Severity != SeverityWarning || d.Fixed || d.Line != line || d.Message != wantMsg {
			t.Errorf("diag[%d] = %+v, want CAL068 warning line %d msg %q", i, d, line, wantMsg)
		}
		if d.MessageKey != i18n.MsgCAL068OperatorPlaceholder {
			t.Errorf("diag[%d] key = %q", i, d.MessageKey)
		}
		if d.LocalizedMessage("rus") == d.LocalizedMessage("enu") {
			t.Errorf("diag[%d]: RUS must differ from ENU", i)
		}
	}
	if got := string(obj.ApplyEdits(nil)); got != src {
		t.Errorf("CAL068 is check-only; source must not change")
	}
	// Read-only and idempotent: an unchanged reparse reports the same findings.
	_, bodies2 := rcParseBodies(t, string(obj.Raw), nil)
	if diags2 := rcRunFilterMask(bodies2); len(diags2) != 6 {
		t.Errorf("second CAL068 pass want 6 diagnostics, got %d", len(diags2))
	}
}

func TestCAL068Negatives(t *testing.T) {
	src := rcCodeunitCode(`    PROCEDURE NoFilterMask@1(SearchP@1000 : Text[50]);
    VAR
      CustL@1001 : Record 18;
      CustRefL@1002 : RecordRef;
      DotNetL@1003 : DotNet "System.Text.StringBuilder";
      FilterTextL@1004 : Text;
      SETFILTER@1005 : Code[20];
    BEGIN
      CustL.SETFILTER("Name", '*%1*');
      CustL.SETFILTER("Name", '*%0*', SearchP);
      CustL.SETFILTER("Name", '%1', SearchP);
      CustL.SETFILTER("Name", '*ABC*');
      CustL.SETFILTER("Name", '@abc');
      CustL.SETFILTER("Name", 'ABC%1');
      CustL.SETFILTER("Name", '*%X*');
      CustL.SETFILTER("Name", '*%1*' + SearchP);
      CustL.SETFILTER("Name", FilterTextL, SearchP);
      CustL.SETFILTER("Name", ('*%1*'), SearchP);
      DotNetL.SETFILTER("Name", '*%1*', SearchP);
      CustRefL.SETFILTER("Name", '*%1*', SearchP);
      CustL.SomeField.SETFILTER("Name", '*%1*', SearchP);
      GetCust().SETFILTER("Name", '*%1*', SearchP);
      CustL."SETFILTER"("Name", '*%1*', SearchP);
      SETFILTER("Name", '*%1*', SearchP);
      WITH CustL DO
        SETFILTER("Name", '*%1*', SearchP);
      WITH GetCust() DO
        SETFILTER("Name", '*%1*', SearchP);
      // CustL.SETFILTER("Name", '*%1*', SearchP);
      { CustL.SETFILTER("Name", '@%1', SearchP); }
      MESSAGE('CustL.SETFILTER("Name", "*%1*", SearchP)');
    END;

    BEGIN
    END.
`)
	_, bodies := rcParseBodies(t, src, nil)
	if diags := rcRunFilterMask(bodies); len(diags) != 0 {
		t.Errorf("CAL068 negatives must produce nothing, got %d: %+v", len(diags), diags)
	}
}

// ---------------------------------------------------------------------------
// CAL071 (AL LC0078)
// ---------------------------------------------------------------------------

func TestCAL071TempRunTriggerTrue(t *testing.T) {
	src := rcCodeunitCode(`    VAR
      TempL@1000 : TEMPORARY Record 18;
      Temp2L@1001 : Record 18 TEMPORARY;
      CustL@1002 : Record 18;

    PROCEDURE TempCalls@1(TempP@1003 : TEMPORARY Record 18);
    BEGIN
      TempL.INSERT(TRUE);
      TempL.MODIFY(TRUE);
      TempL.DELETE(TRUE);
      TempL.DELETEALL(TRUE);
      TempL.MODIFYALL("No.", 'X', TRUE);
      Temp2L.INSERT(true);
      TempP.INSERT(TRUE);
      IF Temp2L.DELETE(TRUE) THEN
        MESSAGE('nested');
      WITH TempL DO
      BEGIN
        INSERT(TRUE);
        MODIFYALL("No.", 'Y', TRUE);
      END;
    END;

    BEGIN
    END.
`)
	_, bodies := rcParseBodies(t, src, nil)
	diags := rcRunTempTrigger(bodies)
	if len(diags) != 10 {
		t.Fatalf("want 10 CAL071 diagnostics, got %d: %+v", len(diags), diags)
	}
	cases := []struct {
		needle string
		msg    string
	}{
		{"      TempL.INSERT(TRUE);", "explicit RunTrigger=TRUE on temporary record 'TempL' in TempL.INSERT() runs table triggers; use FALSE (LC0078)"},
		{"      TempL.MODIFY(TRUE);", "explicit RunTrigger=TRUE on temporary record 'TempL' in TempL.MODIFY() runs table triggers; use FALSE (LC0078)"},
		{"      TempL.DELETE(TRUE);", "explicit RunTrigger=TRUE on temporary record 'TempL' in TempL.DELETE() runs table triggers; use FALSE (LC0078)"},
		{"      TempL.DELETEALL(TRUE);", "explicit RunTrigger=TRUE on temporary record 'TempL' in TempL.DELETEALL() runs table triggers; use FALSE (LC0078)"},
		{`      TempL.MODIFYALL("No.", 'X', TRUE);`, "explicit RunTrigger=TRUE on temporary record 'TempL' in TempL.MODIFYALL() runs table triggers; use FALSE (LC0078)"},
		{"      Temp2L.INSERT(true);", "explicit RunTrigger=TRUE on temporary record 'Temp2L' in Temp2L.INSERT() runs table triggers; use FALSE (LC0078)"},
		{"      TempP.INSERT(TRUE);", "explicit RunTrigger=TRUE on temporary record 'TempP' in TempP.INSERT() runs table triggers; use FALSE (LC0078)"},
		{"      IF Temp2L.DELETE(TRUE) THEN", "explicit RunTrigger=TRUE on temporary record 'Temp2L' in Temp2L.DELETE() runs table triggers; use FALSE (LC0078)"},
		{"        INSERT(TRUE);", "explicit RunTrigger=TRUE on temporary record 'TempL' in INSERT() runs table triggers; use FALSE (LC0078)"},
		{`        MODIFYALL("No.", 'Y', TRUE);`, "explicit RunTrigger=TRUE on temporary record 'TempL' in MODIFYALL() runs table triggers; use FALSE (LC0078)"},
	}
	for i, tc := range cases {
		line := rcLineOf(t, src, tc.needle)
		d := diags[i]
		if d.Rule != config.RuleTempTrigger || d.Severity != SeverityWarning || d.Fixed || d.Line != line || d.Message != tc.msg {
			t.Errorf("diag[%d] = %+v, want CAL071 warning line %d msg %q", i, d, line, tc.msg)
		}
		if d.MessageKey != i18n.MsgCAL071TempRunTrigger {
			t.Errorf("diag[%d] key = %q", i, d.MessageKey)
		}
		if d.LocalizedMessage("rus") == d.LocalizedMessage("enu") {
			t.Errorf("diag[%d]: RUS must differ from ENU", i)
		}
	}
	_, bodies2 := rcParseBodies(t, src, nil)
	if diags2 := rcRunTempTrigger(bodies2); len(diags2) != 10 {
		t.Errorf("second CAL071 pass want 10 diagnostics, got %d", len(diags2))
	}
}

func TestCAL071Negatives(t *testing.T) {
	src := rcCodeunitCode(`    PROCEDURE NoTempWarn@1(RunTriggerP@1000 : Boolean);
    VAR
      CustL@1001 : Record 18;
      TempL@1002 : TEMPORARY Record 18;
      TempRefL@1003 : RecordRef;
      DotNetL@1004 : DotNet "System.Text.StringBuilder";
      INSERT@1005 : Integer;
    BEGIN
      CustL.INSERT(TRUE);
      CustL.MODIFY(TRUE);
      CustL.MODIFYALL("No.", 'X', TRUE);
      TempL.INSERT(FALSE);
      TempL.MODIFY();
      TempL.DELETE(RunTriggerP);
      TempL.DELETEALL(FALSE);
      TempL.MODIFYALL("No.", 'X');
      TempL.MODIFYALL("No.", 'X', FALSE);
      TempL.INSERT(TRUE AND RunTriggerP);
      TempL.MODIFY(NOT FALSE);
      TempL.INSERT(TRUE, RunTriggerP);
      TempRefL.INSERT(TRUE);
      DotNetL.INSERT(TRUE);
      TempL."INSERT"(TRUE);
      TempL.INSERT;
      WITH CustL DO
        INSERT(TRUE);
      WITH TempL DO
        INSERT(TRUE);
      WITH GetTemp() DO
        INSERT(TRUE);
      // TempL.INSERT(TRUE);
      { TempL.DELETE(TRUE); }
      MESSAGE('TempL.MODIFY(TRUE)');
    END;

    BEGIN
    END.
`)
	_, bodies := rcParseBodies(t, src, nil)
	if diags := rcRunTempTrigger(bodies); len(diags) != 0 {
		t.Errorf("CAL071 negatives must produce nothing, got %d: %+v", len(diags), diags)
	}
}

// ---------------------------------------------------------------------------
// Diff partial-mode scoping
// ---------------------------------------------------------------------------

func TestRecordCallsDiffPartialSkipsUntouchedLines(t *testing.T) {
	base := rcCodeunitCode(`    PROCEDURE Large@1(SearchP@1000 : Text[50]);
    VAR
      CustL@1001 : Record 18;
      TempL@1002 : TEMPORARY Record 18;
      FillerL@1003 : Integer;
    BEGIN
      CustL.INSERT();
      TempL.MODIFY(TRUE);
      CustL.SETFILTER("Name", '@%1', SearchP);
      FillerL := 1;
      FillerL := 2;
      FillerL := 3;
      FillerL := 4;
      FillerL := 5;
    END;

    BEGIN
    END.
`)
	curr := rcCodeunitCode(`    PROCEDURE Large@1(SearchP@1000 : Text[50]);
    VAR
      CustL@1001 : Record 18;
      TempL@1002 : TEMPORARY Record 18;
      FillerL@1003 : Integer;
    BEGIN
      CustL.INSERT();
      TempL.MODIFY(TRUE);
      CustL.SETFILTER("Name", '@%1', SearchP);
      FillerL := 1; CustL.DELETE();
      FillerL := 2; TempL.DELETE(TRUE);
      FillerL := 3; CustL.SETFILTER("Name", '*%2*', SearchP);
      FillerL := 4;
      FillerL := 5;
    END;

    BEGIN
    END.
`)
	fscope, err := diffscope.Build([]byte(base), []byte(curr), 4)
	if err != nil {
		t.Fatalf("diffscope.Build: %v", err)
	}
	obj, bodies := rcParseBodies(t, curr, fscope)
	if len(bodies) != 1 {
		t.Fatalf("expected 1 ModePartial body, got %d", len(bodies))
	}
	if bodies[0].changedLines == nil {
		t.Fatal("expected ModePartial changedLines")
	}

	changedInsert := rcLineOf(t, curr, "      FillerL := 1; CustL.DELETE();")
	changedTemp := rcLineOf(t, curr, "      FillerL := 2; TempL.DELETE(TRUE);")
	changedFilter := rcLineOf(t, curr, "      FillerL := 3; CustL.SETFILTER(\"Name\", '*%2*', SearchP);")
	untouchedInsertLine := rcLineOf(t, curr, "      CustL.INSERT();")
	untouchedTempLine := rcLineOf(t, curr, "      TempL.MODIFY(TRUE);")
	untouchedFilterLine := rcLineOf(t, curr, "      CustL.SETFILTER(\"Name\", '@%1', SearchP);")

	// CAL022 fix edits only the changed MODIFY line, not the untouched INSERT line
	// even though both are missing RunTrigger.
	edits, diags := rcRunRunTrigger(bodies, true)
	rcAssertEditsEffective(t, curr, edits)
	if len(edits) != 1 || len(diags) != 1 {
		t.Fatalf("CAL022 partial: want 1 edit/1 diag, got %d edits %+v, %d diags %+v", len(edits), edits, len(diags), diags)
	}
	if diags[0].Line != changedInsert || diags[0].Line == untouchedInsertLine || !diags[0].Fixed {
		t.Errorf("CAL022 partial diag = %+v, want changed line %d", diags[0], changedInsert)
	}
	out := string(obj.ApplyEdits(edits))
	if !strings.Contains(out, "      CustL.INSERT();") || !strings.Contains(out, "FillerL := 1; CustL.DELETE(FALSE);") {
		t.Errorf("CAL022 partial output did not edit only the changed line:\n%s", out)
	}
	_, bodiesWarn := rcParseBodies(t, curr, fscope)
	if editsW, diagsW := rcRunRunTrigger(bodiesWarn, false); len(editsW) != 0 || len(diagsW) != 1 || diagsW[0].Line != changedInsert {
		t.Errorf("CAL022 partial warning mode = %d edits, %+v", len(editsW), diagsW)
	}

	// CAL068 only reports the changed filter line.
	fdiags := rcRunFilterMask(bodies)
	if len(fdiags) != 1 || fdiags[0].Line != changedFilter || fdiags[0].Line == untouchedFilterLine {
		t.Errorf("CAL068 partial diags = %+v, want only line %d", fdiags, changedFilter)
	}

	// CAL071 only reports the changed temporary-record line.
	tdiags := rcRunTempTrigger(bodies)
	if len(tdiags) != 1 || tdiags[0].Line != changedTemp || tdiags[0].Line == untouchedTempLine {
		t.Errorf("CAL071 partial diags = %+v, want only line %d", tdiags, changedTemp)
	}
}

// ---------------------------------------------------------------------------
// Empty/clean inputs and no-op guard
// ---------------------------------------------------------------------------

func TestRecordCallsEmptyAndClean(t *testing.T) {
	empty := rcCodeunitCode(`    PROCEDURE Empty@1;
    BEGIN
    END;

    BEGIN
    END.
`)
	obj, bodies := rcParseBodies(t, empty, nil)
	if edits, diags := rcRunRunTrigger(bodies, true); len(edits) != 0 || len(diags) != 0 {
		t.Errorf("empty CAL022 fix must be empty, got %d edits %d diags", len(edits), len(diags))
	}
	if edits, diags := rcRunRunTrigger(bodies, false); len(edits) != 0 || len(diags) != 0 {
		t.Errorf("empty CAL022 warning must be empty, got %d edits %d diags", len(edits), len(diags))
	}
	if diags := rcRunFilterMask(bodies); len(diags) != 0 {
		t.Errorf("empty CAL068 must be empty, got %+v", diags)
	}
	if diags := rcRunTempTrigger(bodies); len(diags) != 0 {
		t.Errorf("empty CAL071 must be empty, got %+v", diags)
	}
	if got := string(obj.ApplyEdits(nil)); got != empty {
		t.Errorf("empty input changed")
	}

	clean := rcCodeunitCode(`    PROCEDURE Clean@1(SearchP@1000 : Text[50]);
    VAR
      CustL@1001 : Record 18;
      TempL@1002 : TEMPORARY Record 18;
    BEGIN
      CustL.INSERT(FALSE);
      CustL.MODIFY(FALSE);
      CustL.DELETE(FALSE);
      CustL.DELETEALL(FALSE);
      CustL.MODIFYALL("No.", 'X', FALSE);
      CustL.SETFILTER("Name", '%1', SearchP);
      TempL.INSERT(FALSE);
      TempL.MODIFY(FALSE);
      TempL.DELETE(FALSE);
      TempL.DELETEALL(FALSE);
      TempL.MODIFYALL("No.", 'X', FALSE);
    END;

    BEGIN
    END.
`)
	_, cleanBodies := rcParseBodies(t, clean, nil)
	if edits, diags := rcRunRunTrigger(cleanBodies, true); len(edits) != 0 || len(diags) != 0 {
		t.Errorf("clean CAL022 fix must be a no-op, got %d edits %d diags", len(edits), len(diags))
	}
	if edits, diags := rcRunRunTrigger(cleanBodies, false); len(edits) != 0 || len(diags) != 0 {
		t.Errorf("clean CAL022 warning must be empty, got %d edits %d diags", len(edits), len(diags))
	}
	if diags := rcRunFilterMask(cleanBodies); len(diags) != 0 {
		t.Errorf("clean CAL068 must be empty, got %+v", diags)
	}
	if diags := rcRunTempTrigger(cleanBodies); len(diags) != 0 {
		t.Errorf("clean CAL071 must be empty, got %+v", diags)
	}
}
