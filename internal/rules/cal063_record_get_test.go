package rules

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/objectfile"
)

func cal063Config() *config.Config {
	cfg := config.AllDisabled()
	cfg.SetRuleEnabled(config.RuleRecordGetArgs, true)
	return cfg
}

// Composite-PK table (Option + Code20) and singleton Setup table (single
// Code10 PK) registered into the workspace index for the tests; t32 (single
// Integer PK) comes from testdata/symbols.
const cal063SalesHeaderTable = `OBJECT Table 36 Sales Header
{
  OBJECT-PROPERTIES
  {
    Date=09.12.26;
    Time=10:00:00;
    Modified=Yes;
    Version List=NAVW110.00;
  }
  PROPERTIES
  {
  }
  FIELDS
  {
    { 1   ;   ;Document Type       ;Option        ;OptionString=Quote,Order,Invoice,Credit Memo }
    { 2   ;   ;No.                 ;Code20        }
    { 3   ;   ;Customer No.        ;Code20        }
  }
  KEYS
  {
    {    ;Document Type,No.                        ;Clustered=Yes }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`

const cal063SetupTable = `OBJECT Table 50097 CAL063 Setup
{
  OBJECT-PROPERTIES
  {
    Date=09.12.26;
    Time=10:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  FIELDS
  {
    { 1   ;   ;Primary Key         ;Code10        }
    { 2   ;   ;Value               ;Integer       }
  }
  KEYS
  {
    {    ;Primary Key                              ;Clustered=Yes }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`

func cal063Workspace(t *testing.T) *objectfile.WorkspaceIndex {
	t.Helper()
	root := repoRoot(t)
	ws := objectfile.NewWorkspaceIndex(filepath.Join(root, "testdata", "symbols"), config.Default().FileNaming)
	for _, src := range []string{cal063SalesHeaderTable, cal063SetupTable} {
		obj, err := objectfile.Parse([]byte(src))
		if err != nil {
			t.Fatalf("parse helper table: %v", err)
		}
		ws.RegisterObject(obj)
	}
	return ws
}

func processCAL063Only(t *testing.T, src string) *Result {
	t.Helper()
	res, err := Process([]byte(src), cal063Config(), cal063Workspace(t))
	if err != nil {
		t.Fatalf("Process failed: %v", err)
	}
	return res
}

func cal063Diags(diags []Diagnostic) []Diagnostic {
	var out []Diagnostic
	for _, d := range diags {
		if d.Rule == config.RuleRecordGetArgs {
			out = append(out, d)
		}
	}
	return out
}

// expectCAL063Msg asserts an unfixed CAL063 warning with the exact message at line.
func expectCAL063Msg(t *testing.T, res *Result, line int, want string) {
	t.Helper()
	for _, d := range cal063Diags(res.Diagnostics) {
		if d.Line == line && d.Message == want {
			if d.Severity != SeverityWarning || d.Fixed {
				t.Errorf("diagnostic at line %d must be SeverityWarning with Fixed=false, got %+v", line, d)
			}
			return
		}
	}
	t.Errorf("expected CAL063 warning %q at line %d, got %+v", want, line, cal063Diags(res.Diagnostics))
}

func expectNoCAL063At(t *testing.T, res *Result, line int) {
	t.Helper()
	for _, d := range cal063Diags(res.Diagnostics) {
		if d.Line == line {
			t.Errorf("unexpected CAL063 diagnostic at line %d: %+v", line, d)
		}
	}
}

func countMsg(table string, want, got int, pkDesc string) string {
	return fmt.Sprintf("GET() on table '%s' expects %d primary key argument(s) (%s), got %d (LC0075)",
		table, want, pkDesc, got)
}

func typeMsg(n int, pkField, table, argType, wantType string) string {
	return fmt.Sprintf("GET() argument %d for primary key field '%s' on table '%s' has incompatible type %s (expected %s) (LC0075)",
		n, pkField, table, argType, wantType)
}

func lenMsg(n int, pkField, table string, argLen, maxLen int) string {
	return fmt.Sprintf("GET() argument %d for primary key field '%s' on table '%s' exceeds the declared length: %d characters > %d (LC0075)",
		n, pkField, table, argLen, maxLen)
}

const cal063PositiveObject = `OBJECT Codeunit 50063 Record GET Args
{
  OBJECT-PROPERTIES
  {
    Date=09.12.26;
    Time=10:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    VAR
      SalesHeader@1000 : Record 36;
      ItemLedgEntry@1001 : Record 32;
      SetupL@1002 : Record 50097;
      UnknownL@1003 : Record 99999;
      RegexHelper@1004 : DotNet "System.Text.RegularExpressions.Regex";
      DocTypeL@1005 : Option;
      CustNoL@1006 : Code20;

    PROCEDURE Violations@1();
    BEGIN
      SalesHeader.GET(1);
      SalesHeader.GET(1, 'SO-001', 10000);
      SalesHeader.GET('SO-001', 1);
      SalesHeader.GET(1, '123456789012345678901');
      ItemLedgEntry.GET();
      ItemLedgEntry.GET('ABC');
    END;

    PROCEDURE OkCases@2();
    BEGIN
      SalesHeader.GET(SalesHeader."Document Type"::Order, 'SO-001');
      SalesHeader.GET(1, 'SO-001');
      SalesHeader.GET(DocTypeL, CustNoL);
      ItemLedgEntry.GET(100);
      ItemLedgEntry.GET(-5);
      ItemLedgEntry.GET(10000);
      SetupL.GET();
      SetupL.GET('X');
      UnknownL.GET(1, 2, 3);
      RegexHelper.Get('a', 'b');
      SalesHeader.GET(GetDocTypeL(), 'SO-001');
    END;

    LOCAL PROCEDURE GetDocTypeL@3() : Option;
    BEGIN
      EXIT(SalesHeader."Document Type"::Quote);
    END;

    BEGIN
    END.
  }
}
`

func TestCAL063CountAndTypeViolations(t *testing.T) {
	res := processCAL063Only(t, cal063PositiveObject)
	diags := cal063Diags(res.Diagnostics)
	if len(diags) != 7 {
		t.Fatalf("expected 7 CAL063 diagnostics, got %d: %+v", len(diags), diags)
	}
	expectCAL063Msg(t, res, mustLineOf(t, cal063PositiveObject, `SalesHeader.GET(1);`),
		countMsg("Sales Header", 2, 1, "Document Type, No."))
	expectCAL063Msg(t, res, mustLineOf(t, cal063PositiveObject, `SalesHeader.GET(1, 'SO-001', 10000);`),
		countMsg("Sales Header", 2, 3, "Document Type, No."))
	expectCAL063Msg(t, res, mustLineOf(t, cal063PositiveObject, `SalesHeader.GET('SO-001', 1);`),
		typeMsg(1, "Document Type", "Sales Header", "Text", "Option"))
	expectCAL063Msg(t, res, mustLineOf(t, cal063PositiveObject, `SalesHeader.GET('SO-001', 1);`),
		typeMsg(2, "No.", "Sales Header", "Integer", "Code"))
	expectCAL063Msg(t, res, mustLineOf(t, cal063PositiveObject, `SalesHeader.GET(1, '123456789012345678901');`),
		lenMsg(2, "No.", "Sales Header", 21, 20))
	expectCAL063Msg(t, res, mustLineOf(t, cal063PositiveObject, `ItemLedgEntry.GET();`),
		countMsg("Item Ledger Entry", 1, 0, "Entry No."))
	expectCAL063Msg(t, res, mustLineOf(t, cal063PositiveObject, `ItemLedgEntry.GET('ABC');`),
		typeMsg(1, "Entry No.", "Item Ledger Entry", "Text", "Integer"))
	if res.Changed {
		t.Errorf("CAL063 is check-only, output bytes must not change")
	}
}

const cal063TableObject = `OBJECT Table 50064 CAL063 Unqualified GET
{
  OBJECT-PROPERTIES
  {
    Date=09.12.26;
    Time=10:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
    OnInsert=BEGIN
               IF GET('ABC') THEN
               BEGIN
               END;
               GET(10000);
               WITH Rec DO GET('ABC');
             END;

  }
  FIELDS
  {
    { 1   ;   ;Entry No.           ;Integer       }
    { 2   ;   ;Name                ;Code20        }
  }
  KEYS
  {
    {    ;Entry No.                                ;Clustered=Yes }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`

func TestCAL063UnqualifiedInTableNoWorkspace(t *testing.T) {
	// ws == nil: the schema is resolved from the object itself.
	res, err := Process([]byte(cal063TableObject), cal063Config(), nil)
	if err != nil {
		t.Fatalf("Process failed: %v", err)
	}
	diags := cal063Diags(res.Diagnostics)
	if len(diags) != 2 {
		t.Fatalf("expected exactly 2 CAL063 diagnostics, got %+v", diags)
	}
	expectCAL063Msg(t, res, mustLineOf(t, cal063TableObject, `IF GET('ABC') THEN`),
		typeMsg(1, "Entry No.", "CAL063 Unqualified GET", "Text", "Integer"))
	expectCAL063Msg(t, res, mustLineOf(t, cal063TableObject, `WITH Rec DO GET('ABC');`),
		typeMsg(1, "Entry No.", "CAL063 Unqualified GET", "Text", "Integer"))
	expectNoCAL063At(t, res, mustLineOf(t, cal063TableObject, `GET(10000);`))
	if res.Changed {
		t.Errorf("CAL063 is check-only, output bytes must not change")
	}
}

func TestCAL063ConfigDisabled(t *testing.T) {
	root := repoRoot(t)
	cfg := config.Default()
	cfg.SetRuleEnabled(config.RuleRecordGetArgs, false)
	res, err := Process([]byte(cal063PositiveObject), cfg, objectfile.NewWorkspaceIndex(filepath.Join(root, "testdata", "symbols"), cfg.FileNaming))
	if err != nil {
		t.Fatalf("Process failed: %v", err)
	}
	if diags := cal063Diags(res.Diagnostics); len(diags) != 0 {
		t.Errorf("disabled CAL063 must not report, got %+v", diags)
	}
}

func TestCAL063DefaultPipelineCheckOnly(t *testing.T) {
	res, _ := processTestObject(t, cal063PositiveObject)
	diags := cal063Diags(res.Diagnostics)
	// In the default pipeline only Record 32 (Item Ledger Entry) has a schema
	// in testdata/symbols, so exactly its two violations must be reported.
	if len(diags) != 2 {
		t.Fatalf("expected 2 CAL063 diagnostics through the default pipeline, got %+v", diags)
	}
	for _, d := range diags {
		if d.Fixed || d.Severity != SeverityWarning {
			t.Errorf("CAL063 diagnostic must be an unfixed warning: %+v", d)
		}
	}
}

func TestCAL063DiffModes(t *testing.T) {
	filler := strings.Repeat("      CounterL := CounterL + 1;\n", 52)

	base := `OBJECT Codeunit 50065 CAL063 Diff
{
  OBJECT-PROPERTIES
  {
    Date=09.12.26;
    Time=10:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
    OnInsert=BEGIN
               SalesHeader.GET(1, 'X', 2);
             END;

  }
  CODE
  {
    VAR
      SalesHeader@1000 : Record 36;
      ItemLedgEntry@1001 : Record 32;

    PROCEDURE UntouchedProc@1;
    BEGIN
      SalesHeader.GET(1, 2, 3);
    END;

    PROCEDURE ChangedSmallProc@2(ValueP@1000 : Integer);
    VAR
      CounterL@1001 : Integer;
    BEGIN
      CounterL := ValueP;
      ItemLedgEntry.GET();
    END;

    PROCEDURE LargeOldProc@3(ValueP@1000 : Integer);
    VAR
      CounterL@1001 : Integer;
    BEGIN
      CounterL := ValueP;
` + filler + `      SalesHeader.GET('SO-001');
    END;

    BEGIN
    END.
  }
}
`

	modified := strings.Replace(base, `      CounterL := ValueP;
      ItemLedgEntry.GET();`,
		`      CounterL := ValueP + 1;
      ItemLedgEntry.GET();`, 1)
	modified = strings.Replace(modified, `      SalesHeader.GET('SO-001');`,
		`      SalesHeader.GET('SO-001');
      SalesHeader.GET(2);`, 1)

	cfg := cal063Config()
	res, err := ProcessDiff([]byte(base), []byte(modified), cfg, cal063Workspace(t))
	if err != nil {
		t.Fatalf("ProcessDiff failed: %v", err)
	}
	diags := cal063Diags(res.Diagnostics)

	// ModeSkip: the unchanged OnInsert trigger and the untouched procedure.
	if containsLine(diags, mustLineOf(t, modified, `SalesHeader.GET(1, 'X', 2);`)) {
		t.Errorf("ModeSkip trigger must not be reported")
	}
	if containsLine(diags, mustLineOf(t, modified, `      SalesHeader.GET(1, 2, 3);`)) {
		t.Errorf("ModeSkip unit (UntouchedProc) must not be reported")
	}
	// ModeFull: whole changed small procedure is scanned.
	expectCAL063Msg(t, res, mustLineOf(t, modified, `ItemLedgEntry.GET();`),
		countMsg("Item Ledger Entry", 1, 0, "Entry No."))
	// ModePartial: only the changed added line in the large old procedure.
	if !containsLine(diags, mustLineOf(t, modified, `SalesHeader.GET(2);`)) {
		t.Errorf("ModePartial must report the changed GET(2) line, got %+v", diags)
	}
	if containsLine(diags, mustLineOf(t, modified, `      SalesHeader.GET('SO-001');`)) {
		t.Errorf("ModePartial must not report the unchanged 'GET('SO-001')' line")
	}
	if res.Changed {
		t.Errorf("CAL063 is check-only, output bytes must not change in diff mode")
	}

	// Full-file mode scans everything.
	fullRes := processCAL063Only(t, base)
	if n := len(cal063Diags(fullRes.Diagnostics)); n != 4 {
		t.Errorf("expected 4 CAL063 diagnostics in full-file mode, got %d: %+v", n, cal063Diags(fullRes.Diagnostics))
	}
}

func TestCAL063RecordRefAndCodeunitReceiversIgnored(t *testing.T) {
	src := `OBJECT Codeunit 50066 CAL063 Receivers
{
  OBJECT-PROPERTIES
  {
    Date=09.12.26;
    Time=10:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    VAR
      RecRefL@1000 : RecordRef;
      SomeCodeunitL@1001 : Codeunit 80;

    PROCEDURE NotRecords@1;
    BEGIN
      RecRefL.GET(17, 5);
      SomeCodeunitL.RUN(1);
      ChainedL:;
    END;

    BEGIN
    END.
  }
}
`
	// ChainedL does not exist; drop the placeholder statement.
	src = strings.Replace(src, "      ChainedL:;\n", "", 1)
	res := processCAL063Only(t, src)
	if diags := cal063Diags(res.Diagnostics); len(diags) != 0 {
		t.Errorf("non-Record receivers must never be flagged, got %+v", diags)
	}
}

func TestCAL063UnknownWithSchemaSkipsBareGet(t *testing.T) {
	// A surviving WITH block (CAL005 disabled here) rebinds bare GET calls.
	src := `OBJECT Table 50067 CAL063 With Block
{
  OBJECT-PROPERTIES
  {
    Date=09.12.26;
    Time=10:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  FIELDS
  {
    { 1   ;   ;Entry No.           ;Integer       }
    { 2   ;   ;Name                ;Code20        }
  }
  KEYS
  {
    {    ;Entry No.                                ;Clustered=Yes }
  }
  CODE
  {
    VAR
      OtherL@1000 : Record 32;

    PROCEDURE WithGet@1;
    BEGIN
      WITH OtherL DO
        IF GET('ABC') THEN
        BEGIN
        END;
    END;

    BEGIN
    END.
  }
}
`
	res, err := Process([]byte(src), cal063Config(), nil)
	if err != nil {
		t.Fatalf("Process failed: %v", err)
	}
	if diags := cal063Diags(res.Diagnostics); len(diags) != 0 {
		t.Errorf("unqualified GET with an unknown WITH schema must not be flagged, got %+v", diags)
	}
}

// Composite-PK table from the user report, a RecordID-carrying link table, a
// single-PK table and a helper codeunit returning RecordID / Code[20].
const cal063ScriptsForServicesTable = `OBJECT Table 50070 Scripts For Services
{
  OBJECT-PROPERTIES
  {
    Date=09.12.26;
    Time=10:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  FIELDS
  {
    { 1   ;   ;Job No.             ;Code20        }
    { 2   ;   ;Citilink Staff Department;Code20   }
    { 3   ;   ;Script Text         ;Text250       }
  }
  KEYS
  {
    {    ;Job No.,Citilink Staff Department        ;Clustered=Yes }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`

const cal063SingleKeyTable = `OBJECT Table 50071 CAL063 Single Key
{
  OBJECT-PROPERTIES
  {
    Date=09.12.26;
    Time=10:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  FIELDS
  {
    { 1   ;   ;No.                 ;Code20        }
  }
  KEYS
  {
    {    ;No.                                      ;Clustered=Yes }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`

const cal063RecordLinkTable = `OBJECT Table 50072 CAL063 Record Link
{
  OBJECT-PROPERTIES
  {
    Date=09.12.26;
    Time=10:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  FIELDS
  {
    { 1   ;   ;Link ID             ;Integer       }
    { 2   ;   ;Record ID           ;RecordID      }
  }
  KEYS
  {
    {    ;Link ID                                  ;Clustered=Yes }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`

const cal063HelperCodeunit = `OBJECT Codeunit 50073 CAL063 Helper
{
  OBJECT-PROPERTIES
  {
    Date=09.12.26;
    Time=10:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE GetRecID@1() : RecordID;
    BEGIN
    END;

    PROCEDURE GetCode@2() : Code[20];
    BEGIN
    END;

    BEGIN
    END.
  }
}
`

const cal063RecordIDArgsObject = `OBJECT Codeunit 50075 CAL063 RecordID Args
{
  OBJECT-PROPERTIES
  {
    Date=09.12.26;
    Time=10:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    VAR
      ScriptsForServicesL@1000 : Record 50070;
      TempScriptsForServicesTmpL@1001 : TEMPORARY Record 50070;
      RecRefL@1002 : RecordRef;
      RecIDL@1003 : RecordID;
      RecIDArrL@1004 : ARRAY [10] OF RecordID;
      RecLinkL@1005 : Record 50072;
      HelperCU@1006 : Codeunit 50073;
      SinglePKRec@1007 : Record 50071;
      OtherRec@1008 : Record 50071;
      JobNoL@1009 : Code[20];
      CodeL@1010 : Code[20];
      DotNetL@1011 : DotNet "System.Text.RegularExpressions.Regex";

    PROCEDURE OkRecordID@1();
    BEGIN
      ScriptsForServicesL.GET(TempScriptsForServicesTmpL.RECORDID);
      ScriptsForServicesL.GET(TempScriptsForServicesTmpL.RECORDID());
      ScriptsForServicesL.GET(RecRefL.RECORDID);
      ScriptsForServicesL.GET(RecRefL.RECORDID());
      ScriptsForServicesL.GET(RecIDL);
      ScriptsForServicesL.GET(RecIDArrL[1]);
      ScriptsForServicesL.GET(RecLinkL."Record ID");
      ScriptsForServicesL.GET(GetRecID());
      ScriptsForServicesL.GET(HelperCU.GetRecID());
      SinglePKRec.GET(OtherRec.RECORDID);
      SinglePKRec.GET(RecIDL);
    END;

    PROCEDURE OkWithRecordID@2();
    BEGIN
      WITH TempScriptsForServicesTmpL DO
        ScriptsForServicesL.GET(RECORDID);
      WITH TempScriptsForServicesTmpL DO
        ScriptsForServicesL.GET(RECORDID());
    END;

    PROCEDURE BadArgs@3();
    BEGIN
      ScriptsForServicesL.GET(JobNoL);
      ScriptsForServicesL.GET(TempScriptsForServicesTmpL."Job No.");
      SinglePKRec.GET(OtherRec.RECORDID, CodeL);
      ScriptsForServicesL.GET(HelperCU.GetCode());
      ScriptsForServicesL.GET(DotNetL.RECORDID);
      ScriptsForServicesL.GET(TempScriptsForServicesTmpL);
    END;

    LOCAL PROCEDURE GetRecID@4() : RecordID;
    BEGIN
    END;

    BEGIN
    END.
  }
}
`

const cal063OwnRecRecordIDTable = `OBJECT Table 50076 CAL063 RecordID Own
{
  OBJECT-PROPERTIES
  {
    Date=09.12.26;
    Time=10:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  FIELDS
  {
    { 1   ;   ;Entry No.           ;Integer       }
    { 2   ;   ;Scripts Ref         ;RecordID      }
  }
  KEYS
  {
    {    ;Entry No.                                ;Clustered=Yes }
  }
  CODE
  {
    VAR
      ScriptsForServicesL@1000 : Record 50070;

    PROCEDURE OwnRec@1();
    BEGIN
      ScriptsForServicesL.GET(RECORDID);
      ScriptsForServicesL.GET(RECORDID());
      ScriptsForServicesL.GET("Scripts Ref");
    END;

    BEGIN
    END.
  }
}
`

// cal063WorkspaceWith extends the standard CAL063 workspace with extra objects.
func cal063WorkspaceWith(t *testing.T, sources ...string) *objectfile.WorkspaceIndex {
	t.Helper()
	ws := cal063Workspace(t)
	for _, src := range sources {
		obj, err := objectfile.Parse([]byte(src))
		if err != nil {
			t.Fatalf("parse helper object: %v", err)
		}
		ws.RegisterObject(obj)
	}
	return ws
}

func TestCAL063RecordIDOverloadAccepted(t *testing.T) {
	ws := cal063WorkspaceWith(t, cal063ScriptsForServicesTable, cal063SingleKeyTable, cal063RecordLinkTable, cal063HelperCodeunit)
	src := cal063RecordIDArgsObject
	res, err := Process([]byte(src), cal063Config(), ws)
	if err != nil {
		t.Fatalf("Process failed: %v", err)
	}

	const pk2 = "Job No., Citilink Staff Department"
	const pk1 = "No."
	if diags := cal063Diags(res.Diagnostics); len(diags) != 6 {
		t.Fatalf("expected exactly the 6 invalid GET calls in BadArgs, got %d: %+v", len(diags), diags)
	}
	for _, line := range []string{
		"ScriptsForServicesL.GET(TempScriptsForServicesTmpL.RECORDID);",
		"ScriptsForServicesL.GET(TempScriptsForServicesTmpL.RECORDID());",
		"ScriptsForServicesL.GET(RecRefL.RECORDID);",
		"ScriptsForServicesL.GET(RecRefL.RECORDID());",
		"ScriptsForServicesL.GET(RecIDL);",
		"ScriptsForServicesL.GET(RecIDArrL[1]);",
		"ScriptsForServicesL.GET(RecLinkL.\"Record ID\");",
		"ScriptsForServicesL.GET(GetRecID());",
		"ScriptsForServicesL.GET(HelperCU.GetRecID());",
		"SinglePKRec.GET(OtherRec.RECORDID);",
		"SinglePKRec.GET(RecIDL);",
		"ScriptsForServicesL.GET(RECORDID);",
		"ScriptsForServicesL.GET(RECORDID());",
	} {
		expectNoCAL063At(t, res, mustLineOf(t, src, line))
	}
	expectCAL063Msg(t, res, mustLineOf(t, src, "ScriptsForServicesL.GET(JobNoL);"),
		countMsg("Scripts For Services", 2, 1, pk2))
	expectCAL063Msg(t, res, mustLineOf(t, src, `ScriptsForServicesL.GET(TempScriptsForServicesTmpL."Job No.");`),
		countMsg("Scripts For Services", 2, 1, pk2))
	expectCAL063Msg(t, res, mustLineOf(t, src, "SinglePKRec.GET(OtherRec.RECORDID, CodeL);"),
		countMsg("CAL063 Single Key", 1, 2, pk1))
	expectCAL063Msg(t, res, mustLineOf(t, src, "ScriptsForServicesL.GET(HelperCU.GetCode());"),
		countMsg("Scripts For Services", 2, 1, pk2))
	expectCAL063Msg(t, res, mustLineOf(t, src, "ScriptsForServicesL.GET(DotNetL.RECORDID);"),
		countMsg("Scripts For Services", 2, 1, pk2))
	expectCAL063Msg(t, res, mustLineOf(t, src, "ScriptsForServicesL.GET(TempScriptsForServicesTmpL);"),
		countMsg("Scripts For Services", 2, 1, pk2))
}

func TestCAL063RecordIDUnqualifiedOnOwnRec(t *testing.T) {
	ws := cal063WorkspaceWith(t, cal063ScriptsForServicesTable)
	res, err := Process([]byte(cal063OwnRecRecordIDTable), cal063Config(), ws)
	if err != nil {
		t.Fatalf("Process failed: %v", err)
	}
	if diags := cal063Diags(res.Diagnostics); len(diags) != 0 {
		t.Errorf("bare RECORDID and RecordID own field on an own Rec must not be flagged, got %+v", diags)
	}
}

func TestCAL063RecordIDTypeMismatchInMultiArgGet(t *testing.T) {
	const vatPostingSetupTable = `OBJECT Table 325 VAT Posting Setup
{
  FIELDS
  {
    { 1   ;   ;VAT Bus. Posting Group ;Code10      }
    { 2   ;   ;VAT Prod. Posting Group;Code10      }
  }
  KEYS
  {
    {    ;VAT Bus. Posting Group,VAT Prod. Posting Group ;Clustered=Yes }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`
	const compositeRecordIDKeyTable = `OBJECT Table 50077 CAL063 RecordID Composite Key
{
  FIELDS
  {
    { 1   ;   ;Entry No.           ;Integer       }
    { 2   ;   ;Target Ref          ;RecordID      }
  }
  KEYS
  {
    {    ;Entry No.,Target Ref                     ;Clustered=Yes }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`
	const src = `OBJECT Codeunit 50078 CAL063 Multi Arg RecordID
{
  CODE
  {
    VAR
      VATPostingSetup@1000 : Record 325;
      Vend@1001 : Record 50071;
      RecIDL@1002 : RecordID;
      RecLinkL@1003 : Record 50072;
      CompRef@1004 : Record 50077;

    PROCEDURE Run@1();
    BEGIN
      VATPostingSetup.GET(Vend.RECORDID, Vend.RECORDID);
      VATPostingSetup.GET('', Vend.RECORDID);
      VATPostingSetup.GET(RecIDL, 'NORM');
      VATPostingSetup.GET('DOM', RecLinkL."Record ID");
      VATPostingSetup.GET(Vend.RECORDID);
      CompRef.GET(1, Vend.RECORDID);
      CompRef.GET(1, RecIDL);
    END;

    BEGIN
    END.
  }
}
`
	ws := cal063WorkspaceWith(t, vatPostingSetupTable, cal063SingleKeyTable, cal063RecordLinkTable, compositeRecordIDKeyTable)
	res, err := Process([]byte(src), cal063Config(), ws)
	if err != nil {
		t.Fatalf("Process failed: %v", err)
	}

	diags := cal063Diags(res.Diagnostics)
	if len(diags) != 5 {
		t.Fatalf("expected 5 CAL063 type-mismatch diagnostics, got %d: %+v", len(diags), diags)
	}
	lineBoth := mustLineOf(t, src, "VATPostingSetup.GET(Vend.RECORDID, Vend.RECORDID);")
	expectCAL063Msg(t, res, lineBoth, typeMsg(1, "VAT Bus. Posting Group", "VAT Posting Setup", "RecordID", "Code"))
	expectCAL063Msg(t, res, lineBoth, typeMsg(2, "VAT Prod. Posting Group", "VAT Posting Setup", "RecordID", "Code"))
	expectCAL063Msg(t, res, mustLineOf(t, src, "VATPostingSetup.GET('', Vend.RECORDID);"),
		typeMsg(2, "VAT Prod. Posting Group", "VAT Posting Setup", "RecordID", "Code"))
	expectCAL063Msg(t, res, mustLineOf(t, src, "VATPostingSetup.GET(RecIDL, 'NORM');"),
		typeMsg(1, "VAT Bus. Posting Group", "VAT Posting Setup", "RecordID", "Code"))
	expectCAL063Msg(t, res, mustLineOf(t, src, `VATPostingSetup.GET('DOM', RecLinkL."Record ID");`),
		typeMsg(2, "VAT Prod. Posting Group", "VAT Posting Setup", "RecordID", "Code"))

	// Single-arg Record.GET(RecordID) overload and composite PK with an actual RecordID field stay valid.
	expectNoCAL063At(t, res, mustLineOf(t, src, "VATPostingSetup.GET(Vend.RECORDID);"))
	expectNoCAL063At(t, res, mustLineOf(t, src, "CompRef.GET(1, Vend.RECORDID);"))
	expectNoCAL063At(t, res, mustLineOf(t, src, "CompRef.GET(1, RecIDL);"))
}
