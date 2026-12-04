package rules

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/config"
	"prereviewcal/internal/objectfile"
)

// Prereview bugs #3, task 1: CAL033/CAL020 must be receiver-type-aware.
// User procedures named like built-in methods of OTHER object types
// (Codeunit.Count, Table.Update, ...) must not be uppercased or parenthesized.

func typeAwareScope() *localScope {
	s := &localScope{vars: map[string]*cal.VarDecl{}}
	add := func(name, baseType string, subtypeID int) {
		s.vars[strings.ToLower(name)] = &cal.VarDecl{Name: name, BaseType: baseType, SubtypeID: subtypeID}
	}
	add("TelemetryData", "Codeunit", 50100)
	add("TELRecordToListen", "Record", 50101)
	add("SalesHeader", "Record", 36)
	add("MyCodeunit", "Codeunit", 80)
	add("xRec", "Record", 36)
	add("SomeHelperRec", "Record", 36)
	add("MyDialog", "Dialog", 0)
	add("MyQuery", "Query", 50000)
	add("SyncBuf", "Record", 50910)
	add("MyPage", "Page", 50912)
	return s
}

func typeAwareOsym() *objectSymbols {
	return &objectSymbols{
		globals:   map[string]*cal.VarDecl{},
		procs:     map[string]*cal.ProcDecl{},
		dataItems: map[string]int{},
		ownFields: map[string]string{},
	}
}

func TestKeywordCasingTypeAware(t *testing.T) {
	scope := typeAwareScope()
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "Codeunit procedure Count is not Record.COUNT",
			in:   "EXIT(TelemetryData.Count());",
			want: "EXIT(TelemetryData.Count());",
		},
		{
			name: "Record procedure Update is not Page.UPDATE",
			in:   "TELRecordToListen.Update(RecID, Enable);",
			want: "TELRecordToListen.Update(RecID, Enable);",
		},
		{
			name: "record method findset still uppercased",
			in:   "SalesHeader.findset();",
			want: "SalesHeader.FINDSET();",
		},
		{
			name: "record method count still uppercased",
			in:   "SalesHeader.count();",
			want: "SalesHeader.COUNT();",
		},
		{
			name: "xRec modify still uppercased",
			in:   "xRec.modify(FALSE);",
			want: "xRec.MODIFY(FALSE);",
		},
		{
			name: "codeunit run uppercased",
			in:   "MyCodeunit.run();",
			want: "MyCodeunit.RUN();",
		},
		{
			name: "CurrPage.update is a real Page builtin",
			in:   "CurrPage.update(FALSE);",
			want: "CurrPage.UPDATE(FALSE);",
		},
		{
			name: "chain via call result untouched",
			in:   "SomeHelperRec.GetHelper().Count();",
			want: "SomeHelperRec.GetHelper().Count();",
		},
		{
			name: "chain via member access untouched",
			in:   "SomeHelperRec.SomeRef.Close();",
			want: "SomeHelperRec.SomeRef.Close();",
		},
		{
			name: "dialog builtin update uppercased",
			in:   "MyDialog.update('%1', 1);",
			want: "MyDialog.UPDATE('%1', 1);",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, _ := applyKeywordCasing(tc.in, nil, scope, typeAwareOsym(), nil)
			if got != tc.want {
				t.Fatalf("applyKeywordCasing():\n got: %q\nwant: %q", got, tc.want)
			}
		})
	}
}

func TestCallParensTypeAware(t *testing.T) {
	scope := typeAwareScope()
	osym := typeAwareOsym()
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "table field Update in IF condition gets no ()",
			in:   "IF SalesHeader.Update THEN\n  EXIT(TRUE);",
			want: "IF SalesHeader.Update THEN\n  EXIT(TRUE);",
		},
		{
			name: "table field Update in assignment RHS gets no ()",
			in:   "Flag := TELRecordToListen.Update;",
			want: "Flag := TELRecordToListen.Update;",
		},
		{
			name: "record zero-arg method at statement start gets ()",
			in:   "SalesHeader.reset;",
			want: "SalesHeader.reset();",
		},
		{
			name: "record zero-arg method in statement gets ()",
			in:   "BEGIN\n  SalesHeader.reset;\nEND;",
			want: "BEGIN\n  SalesHeader.reset();\nEND;",
		},
		{
			name: "Dialog.Close zero-arg builtin gets ()",
			in:   "BEGIN\n  MyDialog.Close;\nEND;",
			want: "BEGIN\n  MyDialog.Close();\nEND;",
		},
		{
			name: "Query.Read zero-arg builtin gets ()",
			in:   "BEGIN\n  MyQuery.Read;\nEND;",
			want: "BEGIN\n  MyQuery.Read();\nEND;",
		},
		{
			name: "record Update field is not Page.UPDATE zero-arg",
			in:   "IF TELRecordToListen.Update THEN\n  EXIT(TRUE);",
			want: "IF TELRecordToListen.Update THEN\n  EXIT(TRUE);",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			obj := &objectfile.ObjectFile{Raw: tc.in}
			got, _ := fixCallParensInBody(tc.in, scope, osym, nil, obj, 0)
			if got != tc.want {
				t.Fatalf("fixCallParensInBody():\n got: %q\nwant: %q", got, tc.want)
			}
		})
	}
}

// A public procedure on the subtype object that shadows a built-in method name
// must not be uppercased when the workspace schema is known.
func TestKeywordCasingUserProcShadowedByBuiltinName(t *testing.T) {
	tmp := t.TempDir()
	tableSrc := "OBJECT Table 50910 Sync Buffer\n" +
		"{\n" +
		"  FIELDS\n" +
		"  {\n" +
		"    { 1   ;   ;Code                ;Code20         }\n" +
		"  }\n" +
		"  CODE\n" +
		"  {\n" +
		"    PROCEDURE Find@50000(CodeP@1000 : Code[20]);\n" +
		"    BEGIN\n" +
		"    END;\n" +
		"\n" +
		"    BEGIN\n" +
		"    END.\n" +
		"  }\n" +
		"}\n"
	if err := os.WriteFile(filepath.Join(tmp, "t50910 - Sync Buffer.txt"), []byte(tableSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	ws := objectfile.NewWorkspaceIndex(tmp, cfg.FileNaming)
	scope := typeAwareScope()
	in := "SyncBuf.find(Code);"

	got, _ := applyKeywordCasing(in, nil, scope, typeAwareOsym(), ws)
	if got != in {
		t.Errorf("user procedure SyncBuf.Find must stay as-is with schema known, got %q", got)
	}

	got2, _ := applyKeywordCasing(in, nil, scope, typeAwareOsym(), nil)
	if got2 != "SyncBuf.FIND(Code);" {
		t.Errorf("without workspace schema the Record builtin FIND is expected, got %q", got2)
	}
}

// End-to-end: the exact samples from the bug report must survive Process().
func TestTypeAwareMethodsEndToEnd(t *testing.T) {
	src := `OBJECT Codeunit 50911 Telemetry Listener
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
    VAR
      TelemetryData@1000 : Codeunit 50100;
      TELRecordToListen@1001 : Record 50101;
      SalesHeader@1002 : Record 36;
      MyCodeunit@1003 : Codeunit 80;

    PROCEDURE FlushCount@1();
    VAR
      RecIDL@1000 : RecordId;
      EnableL@1001 : Boolean;
    BEGIN
      EXIT(TelemetryData.Count());
      TELRecordToListen.Update(RecIDL, EnableL);
      IF SalesHeader.Update THEN
        SalesHeader.findset();
      SalesHeader.count();
      MyCodeunit.run();
    END;

    BEGIN
    END.
  }
}
`
	_, out := processTestObject(t, src)

	if strings.Contains(out, "TelemetryData.COUNT()") {
		t.Errorf("Codeunit.Count must not become COUNT:\n%s", out)
	}
	if strings.Contains(out, "TELRecordToListen.UPDATE(") {
		t.Errorf("Record.Update must not become UPDATE:\n%s", out)
	}
	if strings.Contains(out, "SalesHeader.Update()") {
		t.Errorf("table field Update must not get ():\n%s", out)
	}
	if !strings.Contains(out, "IF SalesHeader.Update THEN") {
		t.Errorf("field access IF SalesHeader.Update THEN must stay:\n%s", out)
	}
	if !strings.Contains(out, "SalesHeader.FINDSET()") || !strings.Contains(out, "SalesHeader.COUNT()") {
		t.Errorf("real record methods must be uppercased:\n%s", out)
	}
	if !strings.Contains(out, "MyCodeunit.RUN();") {
		t.Errorf("Codeunit.RUN must be uppercased:\n%s", out)
	}

	res2, _ := processTestObject(t, out)
	if res2.Changed {
		t.Errorf("second Process must be idempotent, got:\n%s", string(res2.Output))
	}
}

// End-to-end: receiver type from an unknown chain result stays untouched.
func TestTypeAwareChainEndToEnd(t *testing.T) {
	src := `OBJECT Codeunit 50913 Chain Guard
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
    VAR
      SomeRec@1000 : Record 36;

    PROCEDURE Total@1();
    BEGIN
      SomeRec.GetHelper().count();
    END;

    BEGIN
    END.
  }
}
`
	_, out := processTestObject(t, src)
	if strings.Contains(out, ".COUNT()") {
		t.Errorf("chain result Count must not be uppercased:\n%s", out)
	}
}
