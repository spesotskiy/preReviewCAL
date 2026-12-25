package rules

import (
	"strings"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/objectfile"
	"prereviewcal/internal/semantic"
)

const cal080CustomerTableSrc = `OBJECT Table 18 Customer
{
  PROPERTIES
  {
  }
  FIELDS
  {
    { 1   ;   ;No.                 ;Code20         }
    { 2   ;   ;Name                ;Text50         }
    { 3   ;   ;Blocked             ;Option         ;OptionString=Yes,No }
    { 4   ;   ;Balance             ;Decimal        }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`

const cal080HelperCodeunitSrc = `OBJECT Codeunit 50100 HelperCU
{
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE DoWork@1();
    BEGIN
    END;

    LOCAL PROCEDURE Secret@2();
    BEGIN
    END;

    BEGIN
    END.
  }
}
`

func cal080Workspace(t *testing.T) *objectfile.WorkspaceIndex {
	t.Helper()
	ws := objectfile.NewWorkspaceIndex("", config.Default().FileNaming)
	for _, src := range []string{cal080CustomerTableSrc, cal080HelperCodeunitSrc} {
		obj, err := objectfile.Parse([]byte(src))
		if err != nil {
			t.Fatalf("parse workspace fixture: %v", err)
		}
		ws.RegisterObject(obj)
	}
	return ws
}

func cal080Run(t *testing.T, src string, ws *objectfile.WorkspaceIndex, fscope *diffscope.FileScope) []Diagnostic {
	t.Helper()
	obj, err := objectfile.Parse([]byte(src))
	if err != nil {
		t.Fatalf("objectfile.Parse: %v", err)
	}
	model := semantic.Bind(obj, ws)
	before := obj.Raw
	diags := runUnresolvedIdentCheck(model, obj, ws, fscope)
	if obj.Raw != before {
		t.Errorf("runUnresolvedIdentCheck must not modify the parsed source")
	}
	return diags
}

func cal080LineOf(t *testing.T, src, needle string) int {
	t.Helper()
	idx := strings.Index(src, needle)
	if idx < 0 {
		t.Fatalf("needle %q not found", needle)
	}
	return strings.Count(src[:idx], "\n") + 1
}

func cal080ExpectSingle(t *testing.T, src string, diags []Diagnostic, span, wantKey, wantENU, wantRUS string) Diagnostic {
	t.Helper()
	if len(diags) != 1 {
		t.Fatalf("expected exactly 1 CAL080 diagnostic, got %d: %+v", len(diags), diags)
	}
	d := diags[0]
	if d.Rule != config.RuleUnresolvedIdent {
		t.Errorf("Rule = %q, want %q", d.Rule, config.RuleUnresolvedIdent)
	}
	if d.Severity != SeverityError || d.Fixed {
		t.Errorf("want unfixed SeverityError, got %+v", d)
	}
	wantLine := cal080LineOf(t, src, span)
	if d.Line != wantLine {
		t.Errorf("Line = %d, want %d (line of %q)", d.Line, wantLine, span)
	}
	wantStart := strings.Index(src, span)
	if wantStart < 0 {
		t.Fatalf("span %q not found in source", span)
	}
	if d.Start != wantStart || d.End != wantStart+len(span) {
		t.Errorf("span = [%d,%d) %q, want [%d,%d) %q",
			d.Start, d.End, safeSlice(src, d.Start, d.End), wantStart, wantStart+len(span), span)
	}
	if d.MessageKey != wantKey {
		t.Errorf("MessageKey = %q, want %q", d.MessageKey, wantKey)
	}
	if d.Message != wantENU {
		t.Errorf("Message = %q, want %q", d.Message, wantENU)
	}
	if got := d.LocalizedMessage(i18n.LangENU); got != wantENU {
		t.Errorf("LocalizedMessage(enu) = %q, want %q", got, wantENU)
	}
	if got := d.LocalizedMessage(i18n.LangRUS); got != wantRUS {
		t.Errorf("LocalizedMessage(rus) = %q, want %q", got, wantRUS)
	}
	return d
}

func safeSlice(s string, start, end int) string {
	if start < 0 || end < start || end > len(s) {
		return "<invalid>"
	}
	return s[start:end]
}

func cal080ExpectNone(t *testing.T, diags []Diagnostic) {
	t.Helper()
	if len(diags) != 0 {
		t.Errorf("expected 0 CAL080 diagnostics, got %d: %+v", len(diags), diags)
	}
}

const cal080UnknownIdentSrc = `OBJECT Codeunit 50110 CAL080 Unknown Ident
{
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE TestUnknown@1();
    BEGIN
      UnknownVar := 1;
    END;

    BEGIN
    END.
  }
}
`

func TestCAL080UnknownIdentifier(t *testing.T) {
	diags := cal080Run(t, cal080UnknownIdentSrc, cal080Workspace(t), nil)
	cal080ExpectSingle(t, cal080UnknownIdentSrc, diags,
		"UnknownVar", i18n.MsgCAL080UnknownIdent,
		"unknown identifier 'UnknownVar'",
		"неизвестный идентификатор 'UnknownVar'")
}

const cal080UnknownMemberSrc = `OBJECT Codeunit 50111 CAL080 Unknown Member
{
  PROPERTIES
  {
  }
  CODE
  {
    VAR
      Cust@1000 : Record 18;
    PROCEDURE TestMember@1();
    BEGIN
      Cust.NoSuchField := 'X';
    END;

    BEGIN
    END.
  }
}
`

func TestCAL080UnknownFieldOnKnownTable(t *testing.T) {
	diags := cal080Run(t, cal080UnknownMemberSrc, cal080Workspace(t), nil)
	cal080ExpectSingle(t, cal080UnknownMemberSrc, diags,
		"NoSuchField", i18n.MsgCAL080UnknownMember,
		"unknown member 'NoSuchField' on Table 18 (Customer)",
		"неизвестный член 'NoSuchField' у Table 18 (Customer)")
}

const cal080UnknownCodeunitProcSrc = `OBJECT Codeunit 50112 CAL080 Unknown Codeunit Proc
{
  PROPERTIES
  {
  }
  CODE
  {
    VAR
      HelperCU@1000 : Codeunit 50100;
    PROCEDURE TestProc@1();
    BEGIN
      HelperCU.NoSuchProc();
    END;

    BEGIN
    END.
  }
}
`

func TestCAL080UnknownCodeunitProcedure(t *testing.T) {
	diags := cal080Run(t, cal080UnknownCodeunitProcSrc, cal080Workspace(t), nil)
	cal080ExpectSingle(t, cal080UnknownCodeunitProcSrc, diags,
		"NoSuchProc", i18n.MsgCAL080UnknownMember,
		"unknown member 'NoSuchProc' on Codeunit 50100 (HelperCU)",
		"неизвестный член 'NoSuchProc' у Codeunit 50100 (HelperCU)")
}

const cal080LocalProcCallSrc = `OBJECT Codeunit 50113 CAL080 Local Proc Call
{
  PROPERTIES
  {
  }
  CODE
  {
    VAR
      HelperCU@1000 : Codeunit 50100;
    PROCEDURE TestLocal@1();
    BEGIN
      HelperCU.Secret();
    END;

    BEGIN
    END.
  }
}
`

func TestCAL080LocalProcedureCalledExternally(t *testing.T) {
	diags := cal080Run(t, cal080LocalProcCallSrc, cal080Workspace(t), nil)
	cal080ExpectSingle(t, cal080LocalProcCallSrc, diags,
		"Secret", i18n.MsgCAL080LocalProcCall,
		"procedure 'Secret' is LOCAL in Codeunit 50100 (HelperCU) and cannot be called externally",
		"процедура 'Secret' является LOCAL в Codeunit 50100 (HelperCU) и не может вызываться извне")
}

const cal080UnknownOptionSrc = `OBJECT Codeunit 50114 CAL080 Unknown Option
{
  PROPERTIES
  {
  }
  CODE
  {
    VAR
      Cust@1000 : Record 18;
    PROCEDURE TestOption@1();
    BEGIN
      Cust.Blocked := Cust.Blocked::Yes;
      Cust.Blocked := Cust.Blocked::NonExistent;
    END;

    BEGIN
    END.
  }
}
`

func TestCAL080UnknownOptionValue(t *testing.T) {
	diags := cal080Run(t, cal080UnknownOptionSrc, cal080Workspace(t), nil)
	cal080ExpectSingle(t, cal080UnknownOptionSrc, diags,
		"NonExistent", i18n.MsgCAL080UnknownOption,
		"unknown option value 'NonExistent'",
		"неизвестное значение option 'NonExistent'")
}

func TestCAL080DiffModes(t *testing.T) {
	t.Run("ModeSkip yields nothing", func(t *testing.T) {
		fscope, err := diffscope.Build([]byte(cal080UnknownIdentSrc), []byte(cal080UnknownIdentSrc), 2)
		if err != nil {
			t.Fatalf("diffscope.Build: %v", err)
		}
		diags := cal080Run(t, cal080UnknownIdentSrc, cal080Workspace(t), fscope)
		cal080ExpectNone(t, diags)
	})

	t.Run("ModePartial reports only changed line", func(t *testing.T) {
		base := `OBJECT Codeunit 50115 CAL080 Diff Partial
{
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE Work@1();
    BEGIN
      StillUnknown := 1;
      KeepAL := 2;
      KeepBL := 3;
      KeepCL := 4;
    END;

    BEGIN
    END.
  }
}
`
		curr := strings.Replace(base, "      KeepAL := 2;", "      NewUnknown := 2;", 1)
		if curr == base {
			t.Fatal("failed to build modified fixture")
		}
		// maxOldFuncLines=2 forces the large-enough old body into ModePartial.
		fscope, err := diffscope.Build([]byte(base), []byte(curr), 2)
		if err != nil {
			t.Fatalf("diffscope.Build: %v", err)
		}
		stillLine := cal080LineOf(t, curr, "StillUnknown")
		newLine := cal080LineOf(t, curr, "NewUnknown")
		if fscope.LineChanged(stillLine) || !fscope.LineChanged(newLine) {
			t.Fatalf("unexpected diff lines: still=%v new=%v", fscope.LineChanged(stillLine), fscope.LineChanged(newLine))
		}
		diags := cal080Run(t, curr, cal080Workspace(t), fscope)
		cal080ExpectSingle(t, curr, diags,
			"NewUnknown", i18n.MsgCAL080UnknownIdent,
			"unknown identifier 'NewUnknown'",
			"неизвестный идентификатор 'NewUnknown'")
	})
}

func TestCAL080VirtualTablesKnownWithoutWorkspace(t *testing.T) {
	src := `OBJECT Codeunit 50116 CAL080 Virtual Tables
{
  PROPERTIES
  {
  }
  CODE
  {
    VAR
      Integer@1000 : Record 2000000026;
      Date@1001 : Record 2000000007;
      Object@1002 : Record 2000000001;
    PROCEDURE Check@1();
    BEGIN
      Integer.Number := 1;
      Date."Period Start" := 0D;
      Object.Type := Object.Type::Codeunit;
    END;

    BEGIN
    END.
  }
}
`
	diags := cal080Run(t, src, nil, nil)
	cal080ExpectNone(t, diags)
}

func TestCAL080CurrFieldNoInTableTrigger(t *testing.T) {
	src := `OBJECT Table 50117 CAL080 CurrFieldNo
{
  FIELDS
  {
    { 1   ;   ;No.                 ;Code20         ;OnValidate=BEGIN
                                                              CurrFieldNo := 1;
                                                            END }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`
	diags := cal080Run(t, src, nil, nil)
	cal080ExpectNone(t, diags)
}

func TestCAL080DynamicTypesAndUnknownWith(t *testing.T) {
	src := `OBJECT Codeunit 50118 CAL080 Dynamic
{
  PROPERTIES
  {
  }
  CODE
  {
    VAR
      DotNetVar@1000 : DotNet;
      AutomationVar@1001 : Automation;
      VariantVar@1002 : Variant;
      UnknownRec@1003 : Record 99999;
    PROCEDURE Check@1();
    BEGIN
      DotNetVar.AnyMethod().SubProp;
      AutomationVar.AnyMethod;
      VariantVar.Anything;
      WITH UnknownRec DO
        SomeField := 1;
    END;

    BEGIN
    END.
  }
}
`
	diags := cal080Run(t, src, nil, nil)
	cal080ExpectNone(t, diags)
}

func TestCAL080RecordMethodFieldArguments(t *testing.T) {
	src := `OBJECT Codeunit 50119 CAL080 Record Args
{
  PROPERTIES
  {
  }
  CODE
  {
    VAR
      Cust@1000 : Record 18;
    PROCEDURE Check@1();
    BEGIN
      Cust.SETRANGE("No.", '10000');
      Cust.VALIDATE(Name, 'X');
      Cust.CALCFIELDS(Balance);
    END;

    BEGIN
    END.
  }
}
`
	diags := cal080Run(t, src, cal080Workspace(t), nil)
	cal080ExpectNone(t, diags)
}

func TestCAL080XMLportAndReportMetadata(t *testing.T) {
	ws := cal080Workspace(t)

	t.Run("XMLport VariableName", func(t *testing.T) {
		src := `OBJECT XMLport 50120 CAL080 Export
{
  PROPERTIES
  {
  }
  ELEMENTS
  {
    { [{11111111-1111-1111-1111-111111111111}];  ;Root ;Element ;Text }
    { [{22222222-2222-2222-2222-222222222222}];1 ;Customer ;Element ;Table ;
      VariableName=CustRec;
      SourceTable=Table18; }
  }
  CODE
  {
    PROCEDURE Check@1();
    BEGIN
      CustRec."No." := 'X';
    END;

    BEGIN
    END.
  }
}
`
		diags := cal080Run(t, src, ws, nil)
		cal080ExpectNone(t, diags)
	})

	t.Run("Report labels and data items", func(t *testing.T) {
		src := `OBJECT Report 50121 CAL080 Labels
{
  PROPERTIES
  {
  }
  DATASET
  {
    { 1 ; ;CustLbl ;DataItem ;DataItemTable=Table18 }
  }
  LABELS
  {
    { 1 ;CustomerLbl ;CaptionML=[ENU=Customer] }
  }
  CODE
  {
    PROCEDURE Check@1();
    BEGIN
      CustLbl."No." := 'X';
      MESSAGE('%1', CustomerLbl);
    END;

    BEGIN
    END.
  }
}
`
		diags := cal080Run(t, src, ws, nil)
		cal080ExpectNone(t, diags)
	})
}

func TestCAL080PageControlsAndSystemQualifiers(t *testing.T) {
	src := `OBJECT Page 50122 CAL080 Sales Page
{
  PROPERTIES
  {
    SourceTable=Table18;
  }
  CONTROLS
  {
    { 1   ;0   ;Container ;Name=ContentArea;ContainerType=ContentArea }
    { 4   ;0   ;Part      ;Name=SalesLines;PagePartID=Page46 }
  }
  CODE
  {
    PROCEDURE Check@1();
    BEGIN
      CurrPage.SalesLines.PAGE.Refresh();
      CODEUNIT::"Sales-Post";
      DATABASE::Customer;
      TEXTENCODING::UTF8;
    END;

    BEGIN
    END.
  }
}
`
	diags := cal080Run(t, src, cal080Workspace(t), nil)
	cal080ExpectNone(t, diags)
}

func TestCAL080UnindexedSourceTableSkipped(t *testing.T) {
	t.Run("Page", func(t *testing.T) {
		src := `OBJECT Page 50123 CAL080 SourceTable No WS
{
  PROPERTIES
  {
    SourceTable=Table18;
  }
  CODE
  {
    PROCEDURE Check@1();
    BEGIN
      No := 'X';
    END;

    BEGIN
    END.
  }
}
`
		diags := cal080Run(t, src, nil, nil)
		cal080ExpectNone(t, diags)
	})

	t.Run("Codeunit", func(t *testing.T) {
		src := `OBJECT Codeunit 50124 CAL080 SourceTable No WS
{
  PROPERTIES
  {
    SourceTable=Table18;
  }
  CODE
  {
    PROCEDURE Check@1();
    BEGIN
      No := 'X';
    END;

    BEGIN
    END.
  }
}
`
		diags := cal080Run(t, src, nil, nil)
		cal080ExpectNone(t, diags)
	})
}

func TestCAL080OwnLocalProcedureAllowed(t *testing.T) {
	src := `OBJECT Codeunit 50125 CAL080 Own Local
{
  PROPERTIES
  {
  }
  CODE
  {
    LOCAL PROCEDURE Secret@1();
    BEGIN
    END;

    PROCEDURE CallIt@2();
    BEGIN
      Secret();
    END;

    BEGIN
    END.
  }
}
`
	diags := cal080Run(t, src, nil, nil)
	cal080ExpectNone(t, diags)
}

func TestCAL080NilSafety(t *testing.T) {
	if diags := runUnresolvedIdentCheck(nil, nil, nil, nil); diags != nil {
		t.Fatalf("nil model/object must yield nil diagnostics, got %+v", diags)
	}
	obj, err := objectfile.Parse([]byte(cal080UnknownIdentSrc))
	if err != nil {
		t.Fatalf("objectfile.Parse: %v", err)
	}
	if diags := runUnresolvedIdentCheck(nil, obj, nil, nil); diags != nil {
		t.Fatalf("nil model must yield nil diagnostics, got %+v", diags)
	}
	model := semantic.Bind(obj, nil)
	if diags := runUnresolvedIdentCheck(model, nil, nil, nil); diags != nil {
		t.Fatalf("nil object must yield nil diagnostics, got %+v", diags)
	}
	// nil fscope means full-file mode and still reports.
	diags := runUnresolvedIdentCheck(model, obj, nil, nil)
	cal080ExpectSingle(t, cal080UnknownIdentSrc, diags,
		"UnknownVar", i18n.MsgCAL080UnknownIdent,
		"unknown identifier 'UnknownVar'",
		"неизвестный идентификатор 'UnknownVar'")
}
