package rules

import (
	"bytes"
	"strings"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/uniqueness"
)

func cal040RefTestOpts(objType string, oldID, newID int, newName string) ProcessOptions {
	return ProcessOptions{Renumber: &uniqueness.Action{
		ObjectType:  objType,
		OldID:       oldID,
		NewID:       newID,
		NewFileName: newName,
	}}
}

func cal040RefTestProcess(t *testing.T, base, input string, opts ProcessOptions) *Result {
	t.Helper()
	res, err := ProcessDiffWithOptions([]byte(base), []byte(input), cal040OnlyConfig(), nil, opts)
	if err != nil {
		t.Fatalf("ProcessDiffWithOptions: %v", err)
	}
	return res
}

func cal040RefTestLineOf(t *testing.T, src, needle string) int {
	t.Helper()
	idx := strings.Index(src, needle)
	if idx < 0 {
		t.Fatalf("needle %q not found in source", needle)
	}
	return strings.Count(src[:idx], "\n") + 1
}

func TestCAL040TableRenumberIgnoresPageCallsStringsCommentsAndOtherTypes(t *testing.T) {
	input := `OBJECT Table 50050 CAL040 Renumber Table
{
  OBJECT-PROPERTIES
  {
    Date=19.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
    SourceTable=Table50050;
    Page=50050;
  }
  FIELDS
  {
    { 1   ;   ;Ref   ;Code10         ;TableRelation=Table50050 }
    { 2   ;   ;Bad   ;Code10         ;TableRelation=Table 50050 }
  }
  CODE
  {
    BEGIN
      PAGE.RUN(50050);
      MESSAGE('PAGE.RUN(50050)');
      MESSAGE('It''s PAGE.RUN(50050)');
      // PAGE.RUN(50050)
      { PAGE.RUN(50050) }
      "PAGE.RUN(50050)";
      Page.Run(50050);
      Report.Run(50050);
      PAGE . RUN(50050);
      PAGE.RUN (50050);
    END.
  }
}
`
	want := `OBJECT Table 50051 CAL040 Renumber Table
{
  OBJECT-PROPERTIES
  {
    Date=19.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
    SourceTable=Table50051;
    Page=50050;
  }
  FIELDS
  {
    { 1   ;   ;Ref   ;Code10         ;TableRelation=Table50050 }
    { 2   ;   ;Bad   ;Code10         ;TableRelation=Table 50050 }
  }
  CODE
  {
    BEGIN
      PAGE.RUN(50050);
      MESSAGE('PAGE.RUN(50050)');
      MESSAGE('It''s PAGE.RUN(50050)');
      // PAGE.RUN(50050)
      { PAGE.RUN(50050) }
      "PAGE.RUN(50050)";
      Page.Run(50050);
      Report.Run(50050);
      PAGE . RUN(50050);
      PAGE.RUN (50050);
    END.
  }
}
`
	opts := cal040RefTestOpts("Table", 50050, 50051, "t50051 - CAL040 Renumber Table.txt")
	res := cal040RefTestProcess(t, "", input, opts)
	if !res.Changed || !bytes.Equal(res.Output, []byte(want)) {
		t.Fatalf("unexpected Table renumber output:\n--- GOT ---\n%s\n--- WANT ---\n%s", res.Output, want)
	}
	if n := countDiag(res.Diagnostics, config.RuleNumericIDUniqueness); n != 1 {
		t.Fatalf("expected only the header CAL040 diagnostic, got %d: %+v", n, res.Diagnostics)
	}
	d := res.Diagnostics[0]
	if !d.Fixed || d.Severity != SeverityInfo || d.Line != 1 ||
		d.Message != "duplicate Table ID 50050 — renumbered to 50051 (file rename: t50051 - CAL040 Renumber Table.txt)" {
		t.Fatalf("unexpected header diagnostic: %+v", d)
	}

	res2 := cal040RefTestProcess(t, input, string(res.Output), opts)
	if !bytes.Equal(res2.Output, res.Output) || countDiag(res2.Diagnostics, config.RuleNumericIDUniqueness) != 0 {
		t.Fatalf("Table renumber not idempotent: changed=%v diagnostics=%+v", !bytes.Equal(res2.Output, res.Output), res2.Diagnostics)
	}
}

func TestCAL040PageRenumberUpdatesOnlyMatchingReferences(t *testing.T) {
	input := `OBJECT Page 50050 CAL040 Renumber Page
{
  OBJECT-PROPERTIES
  {
    Date=19.12.26;
    Version List=TEST;
  }
  PROPERTIES
  {
    Page=50050;
    PagePartType=50050;
    Caption=Example Page=50050;
    CaptionML=[ENU=Hello;Page=50050;RUS=Страница];
    Report=50050;
    Codeunit=50050;
    SourceTable=Table50050;
    OnOpenPage=BEGIN
      PAGE.RUN(50050);
      { PAGE.RUN(50050) }
    END;
  }
  CODE
  {
    BEGIN
      PAGE.RUN(50050);
      page.runmodal( 50050 );
      page.runmodel(50050);
      Report.Run(50050);
      Codeunit.Run(50050, Rec);
      PAGE.RUN(50051);
      PAGE.RUN(050050);
      PAGE.RUN(50050 + 1);
      MESSAGE('PAGE.RUN(50050)');
      MESSAGE('It''s PAGE.RUN(50050)');
      PAGE.RUN(50050);
      // PAGE.RUN(50050)
      { PAGE.RUN(50050) }
      { outer { PAGE.RUN(50050) } }
      MESSAGE("PAGE.RUN(50050)");
      "Page".Run(50050);
      Page."Run"(50050);
      PAGE . RUN(50050);
      PAGE.RUN(50050` + "\u00a0" + `);
    END.
  }
}
`
	want := `OBJECT Page 50051 CAL040 Renumber Page
{
  OBJECT-PROPERTIES
  {
    Date=19.12.26;
    Version List=TEST;
  }
  PROPERTIES
  {
    Page=50051;
    PagePartType=50051;
    Caption=Example Page=50050;
    CaptionML=[ENU=Hello;Page=50050;RUS=Страница];
    Report=50050;
    Codeunit=50050;
    SourceTable=Table50050;
    OnOpenPage=BEGIN
      PAGE.RUN(50051);
      { PAGE.RUN(50050) }
    END;
  }
  CODE
  {
    BEGIN
      PAGE.RUN(50051);
      page.runmodal( 50051 );
      page.runmodel(50051);
      Report.Run(50050);
      Codeunit.Run(50050, Rec);
      PAGE.RUN(50051);
      PAGE.RUN(050050);
      PAGE.RUN(50050 + 1);
      MESSAGE('PAGE.RUN(50050)');
      MESSAGE('It''s PAGE.RUN(50050)');
      PAGE.RUN(50051);
      // PAGE.RUN(50050)
      { PAGE.RUN(50050) }
      { outer { PAGE.RUN(50050) } }
      MESSAGE("PAGE.RUN(50050)");
      "Page".Run(50050);
      Page."Run"(50050);
      PAGE . RUN(50050);
      PAGE.RUN(50050` + "\u00a0" + `);
    END.
  }
}
`
	opts := cal040RefTestOpts("Page", 50050, 50051, "p50051 - CAL040 Renumber Page.txt")
	res := cal040RefTestProcess(t, "", input, opts)
	if !res.Changed || !bytes.Equal(res.Output, []byte(want)) {
		t.Fatalf("unexpected Page renumber output:\n--- GOT ---\n%s\n--- WANT ---\n%s", res.Output, want)
	}
	if n := countDiag(res.Diagnostics, config.RuleNumericIDUniqueness); n != 1 {
		t.Fatalf("expected only the header CAL040 diagnostic, got %d: %+v", n, res.Diagnostics)
	}

	res2 := cal040RefTestProcess(t, input, string(res.Output), opts)
	if !bytes.Equal(res2.Output, res.Output) || countDiag(res2.Diagnostics, config.RuleNumericIDUniqueness) != 0 {
		t.Fatalf("Page renumber not idempotent: changed=%v diagnostics=%+v", !bytes.Equal(res2.Output, res.Output), res2.Diagnostics)
	}
}

func TestCAL040CodeunitRenumberUpdatesCallsWithExtraArguments(t *testing.T) {
	input := `OBJECT Codeunit 50050 CAL040 Renumber Codeunit
{
  PROPERTIES
  {
    Codeunit=50050;
    Page=50050;
  }
  CODE
  {
    BEGIN
      CODEUNIT.RUN(50050, Rec);
      codeunit.runmodal( 50050 , Rec);
      codeunit.runmodel(50050);
      PAGE.RUN(50050);
      CODEUNIT.RUN(50051, Rec);
      MESSAGE('CODEUNIT.RUN(50050, Rec)');
      // CODEUNIT.RUN(50050, Rec)
    END.
  }
}
`
	want := `OBJECT Codeunit 50051 CAL040 Renumber Codeunit
{
  PROPERTIES
  {
    Codeunit=50051;
    Page=50050;
  }
  CODE
  {
    BEGIN
      CODEUNIT.RUN(50051, Rec);
      codeunit.runmodal( 50051 , Rec);
      codeunit.runmodel(50051);
      PAGE.RUN(50050);
      CODEUNIT.RUN(50051, Rec);
      MESSAGE('CODEUNIT.RUN(50050, Rec)');
      // CODEUNIT.RUN(50050, Rec)
    END.
  }
}
`
	opts := cal040RefTestOpts("Codeunit", 50050, 50051, "c50051 - CAL040 Renumber Codeunit.txt")
	res := cal040RefTestProcess(t, "", input, opts)
	if !res.Changed || !bytes.Equal(res.Output, []byte(want)) {
		t.Fatalf("unexpected Codeunit renumber output:\n--- GOT ---\n%s\n--- WANT ---\n%s", res.Output, want)
	}
	if n := countDiag(res.Diagnostics, config.RuleNumericIDUniqueness); n != 1 {
		t.Fatalf("expected only the header CAL040 diagnostic, got %d: %+v", n, res.Diagnostics)
	}
	res2 := cal040RefTestProcess(t, input, string(res.Output), opts)
	if !bytes.Equal(res2.Output, res.Output) || countDiag(res2.Diagnostics, config.RuleNumericIDUniqueness) != 0 {
		t.Fatalf("Codeunit renumber not idempotent: changed=%v diagnostics=%+v", !bytes.Equal(res2.Output, res.Output), res2.Diagnostics)
	}
}

func TestCAL040TablePropertiesAndStructuralBraces(t *testing.T) {
	input := `OBJECT Table 50050 CAL040 Renumber Table Properties
{
  PROPERTIES
  {
    SourceTable=Table50050;
    sourceTable = Table50050 ;
    DataItemTable=Table50050;
    TableNo=Table50050;
    TableNo=50050;
    TableRelation=50050;
    TableRelation=Table50050;
    TableRelation=IF (Type=CONST(1)) 50050 ELSE 50050;
    TableRelation=50050 WHERE (No.=CONST(1));
    SourceTable=Table 50050;
    SourceTable=Table50050X;
    SourceTable=Table500500;
    SourceTable=Table050050;
    Page=50050;
    Caption='SourceTable=Table50050;''x';
    DataItemTable=Table50050;
    // SourceTable=Table50050;
  }
  FIELDS
  {
    { 1   ;   ;Ref   ;Code10         ;TableRelation=50050 }
    { 2   ;   ;Ref2  ;Code10         ;TableRelation=Table50050 }
  }
}
`
	want := `OBJECT Table 50051 CAL040 Renumber Table Properties
{
  PROPERTIES
  {
    SourceTable=Table50051;
    sourceTable = Table50051 ;
    DataItemTable=Table50051;
    TableNo=Table50051;
    TableNo=50050;
    TableRelation=50050;
    TableRelation=Table50050;
    TableRelation=IF (Type=CONST(1)) 50050 ELSE 50050;
    TableRelation=50050 WHERE (No.=CONST(1));
    SourceTable=Table 50050;
    SourceTable=Table50050X;
    SourceTable=Table500500;
    SourceTable=Table050050;
    Page=50050;
    Caption='SourceTable=Table50050;''x';
    DataItemTable=Table50051;
    // SourceTable=Table50050;
  }
  FIELDS
  {
    { 1   ;   ;Ref   ;Code10         ;TableRelation=50050 }
    { 2   ;   ;Ref2  ;Code10         ;TableRelation=Table50050 }
  }
}
`
	opts := cal040RefTestOpts("Table", 50050, 50051, "t50051 - CAL040 Renumber Table Properties.txt")
	res := cal040RefTestProcess(t, "", input, opts)
	if !res.Changed || !bytes.Equal(res.Output, []byte(want)) {
		t.Fatalf("unexpected Table property output:\n--- GOT ---\n%s\n--- WANT ---\n%s", res.Output, want)
	}
	if n := countDiag(res.Diagnostics, config.RuleNumericIDUniqueness); n != 1 {
		t.Fatalf("expected only the header CAL040 diagnostic, got %d: %+v", n, res.Diagnostics)
	}
	res2 := cal040RefTestProcess(t, input, string(res.Output), opts)
	if !bytes.Equal(res2.Output, res.Output) || countDiag(res2.Diagnostics, config.RuleNumericIDUniqueness) != 0 {
		t.Fatalf("Table property renumber not idempotent: changed=%v diagnostics=%+v", !bytes.Equal(res2.Output, res.Output), res2.Diagnostics)
	}
}

func TestCAL040UntouchedReferenceWarningsExactLineAndMessage(t *testing.T) {
	base := `OBJECT Page 50050 CAL040 Warning Page
{
  OBJECT-PROPERTIES
  {
    Date=19.12.26;
    Version List=TEST;
  }
  PROPERTIES
  {
    Page=50050;
    SourceTable=Table50050;
  }
  CODE
  {
    BEGIN
      PAGE.RUN(50050);
      // PAGE.RUN(50050)
      Report.Run(50050);
    END.
  }
}
`
	merged := strings.Replace(base, "Version List=TEST;", "Version List=MERGE;", 1)
	want := strings.Replace(merged, "OBJECT Page 50050", "OBJECT Page 50051", 1)
	opts := cal040RefTestOpts("Page", 50050, 50051, "p50051 - CAL040 Warning Page.txt")
	res := cal040RefTestProcess(t, base, merged, opts)
	if !bytes.Equal(res.Output, []byte(want)) {
		t.Fatalf("unexpected warning-case output:\n--- GOT ---\n%s\n--- WANT ---\n%s", res.Output, want)
	}
	diags := res.Diagnostics
	if len(diags) != 3 {
		t.Fatalf("expected header + two warnings, got %d: %+v", len(diags), diags)
	}
	if diags[0].Fixed != true || diags[0].Severity != SeverityInfo || diags[0].Line != 1 {
		t.Fatalf("unexpected header diagnostic: %+v", diags[0])
	}
	wantPropLine := cal040RefTestLineOf(t, merged, "Page=50050;")
	wantCallLine := cal040RefTestLineOf(t, merged, "PAGE.RUN(50050);")
	const wantMsg = "reference to Object ID 50050 — outside changed code, update manually (object renumbered to 50051)"
	for i, tc := range []struct {
		line     int
		needle   string
		startIdx int
	}{
		{line: wantPropLine, needle: "50050;", startIdx: strings.Index(merged, "Page=50050;") + len("Page=")},
		{line: wantCallLine, needle: "50050)", startIdx: strings.Index(merged, "PAGE.RUN(50050);") + len("PAGE.RUN(")},
	} {
		d := diags[i+1]
		if d.Rule != config.RuleNumericIDUniqueness || d.Severity != SeverityWarning || d.Fixed ||
			d.Line != tc.line || d.Message != wantMsg {
			t.Fatalf("warning %d mismatch: got %+v, want line=%d msg=%q", i, d, tc.line, wantMsg)
		}
		if d.Start != tc.startIdx || d.End != tc.startIdx+len("50050") || merged[d.Start:d.End] != "50050" {
			t.Fatalf("warning %d span mismatch: got [%d,%d)=%q, want [%d,%d)=50050", i, d.Start, d.End, merged[d.Start:d.End], tc.startIdx, tc.startIdx+len("50050"))
		}
	}

	res2 := cal040RefTestProcess(t, merged, string(res.Output), opts)
	if !bytes.Equal(res2.Output, res.Output) || countDiag(res2.Diagnostics, config.RuleNumericIDUniqueness) != 0 {
		t.Fatalf("warning renumber not idempotent: changed=%v diagnostics=%+v", !bytes.Equal(res2.Output, res.Output), res2.Diagnostics)
	}
}

func TestCAL040RawLayoutSectionsAreNeverRewritten(t *testing.T) {
	input := `OBJECT Report 50050 CAL040 Layout Report
{
  OBJECT-PROPERTIES
  {
    Date=19.12.26;
  }
  PROPERTIES
  {
    Report=50050;
  }
  DATASET
  {
    { 1000; ;Item;DataItem;DataItemTable=Table50050 }
  }
  CODE
  {
    BEGIN
      Report.Run(50050);
    END.
  }
  RDLDATA
  {
    <Report>Report=50050; Page=50050; SourceTable=Table50050; Report.Run(50050)</Report>
    END_OF_RDLDATA
  }
}
`
	want := `OBJECT Report 50051 CAL040 Layout Report
{
  OBJECT-PROPERTIES
  {
    Date=19.12.26;
  }
  PROPERTIES
  {
    Report=50051;
  }
  DATASET
  {
    { 1000; ;Item;DataItem;DataItemTable=Table50050 }
  }
  CODE
  {
    BEGIN
      Report.Run(50051);
    END.
  }
  RDLDATA
  {
    <Report>Report=50050; Page=50050; SourceTable=Table50050; Report.Run(50050)</Report>
    END_OF_RDLDATA
  }
}
`
	opts := cal040RefTestOpts("Report", 50050, 50051, "r50051 - CAL040 Layout Report.txt")
	res := cal040RefTestProcess(t, "", input, opts)
	if !res.Changed || !bytes.Equal(res.Output, []byte(want)) {
		t.Fatalf("unexpected Report raw-layout output:\n--- GOT ---\n%s\n--- WANT ---\n%s", res.Output, want)
	}
	if n := countDiag(res.Diagnostics, config.RuleNumericIDUniqueness); n != 1 {
		t.Fatalf("expected only the header CAL040 diagnostic, got %d: %+v", n, res.Diagnostics)
	}
	res2 := cal040RefTestProcess(t, input, string(res.Output), opts)
	if !bytes.Equal(res2.Output, res.Output) || countDiag(res2.Diagnostics, config.RuleNumericIDUniqueness) != 0 {
		t.Fatalf("Report renumber not idempotent: changed=%v diagnostics=%+v", !bytes.Equal(res2.Output, res.Output), res2.Diagnostics)
	}
}
