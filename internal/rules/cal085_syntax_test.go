package rules

import (
	"bytes"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/objectfile"
)

const cal085UnclosedBegin = `OBJECT Codeunit 50000 Probe
{
  CODE
  {
    PROCEDURE Foo@1();
    BEGIN
      X := 1;
  }
}
`

const cal085UnclosedString = `OBJECT Codeunit 50000 Probe
{
  CODE
  {
    PROCEDURE Foo@1();
    BEGIN
      Msg := 'hello;
    END;

    BEGIN
    END.
  }
}
`

const cal085MissingSemicolon = `OBJECT Codeunit 50000 Probe
{
  CODE
  {
    PROCEDURE Foo@1();
    BEGIN
      X := 1
      Y := 2;
    END;

    BEGIN
    END.
  }
}
`

const cal085UnclosedIndex = `OBJECT Codeunit 50000 Probe
{
  CODE
  {
    VAR
      Arr@1000 : ARRAY [5] OF Integer;

    PROCEDURE Foo@1();
    BEGIN
      Arr[1 := 2;
    END;

    BEGIN
    END.
  }
}
`

const cal085ValidCodeunit = `OBJECT Codeunit 50085 CAL085 Valid
{
  OBJECT-PROPERTIES
  {
    Date=26.12.26;
    Time=12:00:00;
    Version List=TEST;
  }
  PROPERTIES
  {
    OnRun=BEGIN
          END;

  }
  CODE
  {
    VAR
      Arr@1000 : ARRAY [2,3] OF Integer;
      Rec@1001 : Record 18;
      Flag@1002 : Boolean;
      Items@1003 : DotNet "'mscorlib'.System.Collections.ArrayList";
      Item@1004 : DotNet "'mscorlib'.System.Object";

    PROCEDURE Test@1();
    BEGIN
      IF Flag THEN;
      Arr[1,2] := 5;
      FOR Rec.Field := 1 TO 10 DO;
      FOREACH Item IN Items DO;
    END;

    BEGIN
    END.
  }
}
`

const cal085ValidReport = `OBJECT Report 50086 CAL085 Report
{
  OBJECT-PROPERTIES
  {
    Date=26.12.26;
    Time=12:00:00;
  }
  PROPERTIES
  {
  }
  DATASET
  {
  }
  REQUESTPAGE
  {
  }
  RDLDATA
  {
  }
}
`

const cal085ValidXMLport = `OBJECT XMLport 50087 CAL085 XML
{
  OBJECT-PROPERTIES
  {
    Date=26.12.26;
    Time=12:00:00;
  }
  PROPERTIES
  {
  }
  ELEMENTS
  {
  }
  EVENTS
  {
    Export::OnAfterGetRecord=BEGIN
                              END;

  }
}
`

const cal085ValidPage = `OBJECT Page 50088 CAL085 Page
{
  OBJECT-PROPERTIES
  {
    Date=26.12.26;
    Time=12:00:00;
  }
  PROPERTIES
  {
    SourceTable=Table18;
    PageType=Card;
    ActionList=ACTIONS
    {
      { 1       ;0   ;ActionContainer;
                      ActionContainerType=ActionItems }
      { 2       ;1   ;Action    ;
                      Name=Foo;
                      OnAction=BEGIN
                                 MESSAGE('x');
                               END;
                                }
    }
  }
  CONTROLS
  {
  }
}
`

func cal085Run(t *testing.T, src string, fscope *diffscope.FileScope) []Diagnostic {
	t.Helper()
	obj, err := objectfile.Parse([]byte(src))
	if err != nil {
		t.Fatalf("objectfile.Parse: %v", err)
	}
	return runSyntaxCheck(obj, []byte(src), fscope)
}

// expectOneCAL085 asserts exactly one CAL085 error: rule, severity, Fixed=false,
// line, byte span text, MessageKey and the ENU/RUS renderings.
func expectOneCAL085(t *testing.T, src string, diags []Diagnostic, wantLine int, wantSpan, wantMsg string) {
	t.Helper()
	if len(diags) != 1 {
		t.Fatalf("expected exactly 1 CAL085 diagnostic, got %d: %+v", len(diags), diags)
	}
	d := diags[0]
	if d.Rule != "CAL085" {
		t.Errorf("rule = %q, want CAL085", d.Rule)
	}
	if d.Severity != SeverityError || d.Fixed {
		t.Errorf("CAL085 must be an unfixed error, got severity=%q fixed=%v", d.Severity, d.Fixed)
	}
	if d.Line != wantLine {
		t.Errorf("line = %d, want %d", d.Line, wantLine)
	}
	if d.Start < 0 || d.End < d.Start || d.End > len(src) {
		t.Fatalf("span [%d,%d) out of range for %+v", d.Start, d.End, d)
	}
	if got := src[d.Start:d.End]; got != wantSpan {
		t.Errorf("span text = %q, want %q (span [%d,%d))", got, wantSpan, d.Start, d.End)
	}
	if d.MessageKey != i18n.MsgCAL085SyntaxError {
		t.Errorf("MessageKey = %q, want %q", d.MessageKey, i18n.MsgCAL085SyntaxError)
	}
	if want := "syntax error: " + wantMsg; d.LocalizedMessage(i18n.LangENU) != want || d.Message != want {
		t.Errorf("ENU message = %q (Message %q), want %q", d.LocalizedMessage(i18n.LangENU), d.Message, want)
	}
	if want := "синтаксическая ошибка: " + wantMsg; d.LocalizedMessage(i18n.LangRUS) != want {
		t.Errorf("RUS message = %q, want %q", d.LocalizedMessage(i18n.LangRUS), want)
	}
}

func TestCAL085UnclosedBeginWithoutEnd(t *testing.T) {
	diags := cal085Run(t, cal085UnclosedBegin, nil)
	expectOneCAL085(t, cal085UnclosedBegin, diags, 7, ";", "missing 'END'")
}

func TestCAL085UnclosedStringLiteral(t *testing.T) {
	diags := cal085Run(t, cal085UnclosedString, nil)
	expectOneCAL085(t, cal085UnclosedString, diags, 7, "'hello;", "unclosed string literal")
}

func TestCAL085MissingSemicolonAfterStatement(t *testing.T) {
	diags := cal085Run(t, cal085MissingSemicolon, nil)
	expectOneCAL085(t, cal085MissingSemicolon, diags, 8, "Y", "missing ';' after statement")
}

func TestCAL085UnclosedIndexBracket(t *testing.T) {
	diags := cal085Run(t, cal085UnclosedIndex, nil)
	expectOneCAL085(t, cal085UnclosedIndex, diags, 10, "[", "missing ']' to close index expression")
}

func TestCAL085DiffScopeFiltersUntouchedErrors(t *testing.T) {
	base := `OBJECT Codeunit 50000 Probe
{
  CODE
  {
    PROCEDURE Old@1();
    BEGIN
      Msg := 'hello;
    END;

    PROCEDURE New@2();
    BEGIN
      X := 1;
    END;

    BEGIN
    END.
  }
}
`
	curr := `OBJECT Codeunit 50000 Probe
{
  CODE
  {
    PROCEDURE Old@1();
    BEGIN
      Msg := 'hello;
    END;

    PROCEDURE New@2();
    BEGIN
      Arr[1 := 2;
    END;

    BEGIN
    END.
  }
}
`
	maxOld := config.Default().Diff.MaxOldFunctionLines
	obj, err := objectfile.Parse([]byte(curr))
	if err != nil {
		t.Fatalf("objectfile.Parse: %v", err)
	}

	fscope, err := diffscope.Build([]byte(base), []byte(curr), maxOld)
	if err != nil {
		t.Fatalf("diffscope.Build: %v", err)
	}
	diags := runSyntaxCheck(obj, []byte(curr), fscope)
	expectOneCAL085(t, curr, diags, 12, "[", "missing ']' to close index expression")

	unchanged, err := diffscope.Build([]byte(base), []byte(base), maxOld)
	if err != nil {
		t.Fatalf("diffscope.Build(base, base): %v", err)
	}
	baseObj, err := objectfile.Parse([]byte(base))
	if err != nil {
		t.Fatalf("objectfile.Parse(base): %v", err)
	}
	if got := runSyntaxCheck(baseObj, []byte(base), unchanged); len(got) != 0 {
		t.Errorf("untouched broken procedure must be filtered out, got %+v", got)
	}

	if got := runSyntaxCheck(obj, []byte(curr), nil); len(got) != 2 {
		t.Errorf("full-file scope must report both errors, got %d: %+v", len(got), got)
	}
}

func TestCAL085UTF8BOMKeepsObjectCoordinates(t *testing.T) {
	plain := cal085UnclosedString
	withBOM := append([]byte{0xEF, 0xBB, 0xBF}, []byte(plain)...)

	obj, err := objectfile.Parse(withBOM)
	if err != nil {
		t.Fatalf("objectfile.Parse(BOM): %v", err)
	}
	if !obj.HadBOM || obj.Raw != plain {
		t.Fatalf("expected BOM-free obj.Raw with HadBOM, got HadBOM=%v", obj.HadBOM)
	}

	want := cal085Run(t, plain, nil)
	expectOneCAL085(t, obj.Raw, want, 7, "'hello;", "unclosed string literal")

	withObj := runSyntaxCheck(obj, withBOM, nil)
	withoutObj := runSyntaxCheck(nil, withBOM, nil)
	for name, got := range map[string][]Diagnostic{"with obj": withObj, "without obj": withoutObj} {
		if len(got) != 1 {
			t.Fatalf("%s: expected 1 diagnostic, got %+v", name, got)
		}
		d := got[0]
		if d.Line != want[0].Line || d.Start != want[0].Start || d.End != want[0].End {
			t.Errorf("%s: got line=%d span=[%d,%d), want line=%d span=[%d,%d)", name,
				d.Line, d.Start, d.End, want[0].Line, want[0].Start, want[0].End)
		}
		if got := obj.Raw[d.Start:d.End]; got != "'hello;" {
			t.Errorf("%s: span text in obj.Raw = %q, want %q", name, got, "'hello;")
		}
	}
}

func TestCAL085ValidObjectsProduceNoDiagnostics(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{"codeunit with IF THEN, multidim array, FOR and FOREACH", cal085ValidCodeunit},
		{"report with empty RDLDATA", cal085ValidReport},
		{"xmlport with empty EVENTS and empty OnAfterGetRecord", cal085ValidXMLport},
		{"page with ActionList=ACTIONS", cal085ValidPage},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if diags := cal085Run(t, tc.src, nil); len(diags) != 0 {
				t.Errorf("expected no CAL085 diagnostics, got %+v", diags)
			}
		})
	}
}

func TestCAL085EmptyInputAndRawNotMutated(t *testing.T) {
	if got := runSyntaxCheck(nil, nil, nil); got != nil {
		t.Errorf("empty input must return nil, got %+v", got)
	}
	raw := append([]byte{0xEF, 0xBB, 0xBF}, []byte(cal085UnclosedString)...)
	before := append([]byte(nil), raw...)
	runSyntaxCheck(nil, raw, nil)
	if !bytes.Equal(raw, before) {
		t.Errorf("runSyntaxCheck mutated raw input")
	}
}
