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

const cal082UnitOuterTableSrc = `OBJECT Table 50172 CAL082 Outer
{
  PROPERTIES
  {
  }
  FIELDS
  {
    { 1 ; ;Value ;Integer }
    { 2 ; ;OuterOnly ;Text20 }
  }
  KEYS
  {
    { ;Value ;Clustered=Yes }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`

const cal082UnitInnerTableSrc = `OBJECT Table 50173 CAL082 Inner
{
  PROPERTIES
  {
  }
  FIELDS
  {
    { 1 ; ;Value ;Text30 }
    { 2 ; ;InnerOnly ;Date }
    { 3 ; ;Count ;Integer }
    { 4 ; ;Flag ;Integer }
  }
  KEYS
  {
    { ;Value ;Clustered=Yes }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`

func cal082UnitWorkspace(t *testing.T, sources ...string) *objectfile.WorkspaceIndex {
	t.Helper()
	raw := make([][]byte, len(sources))
	for i, src := range sources {
		raw[i] = []byte(src)
	}
	ws, err := objectfile.PrepareWorkspaceIndex(config.Default().FileNaming, raw, nil)
	if err != nil {
		t.Fatalf("PrepareWorkspaceIndex: %v", err)
	}
	return ws
}

func cal082UnitBind(t *testing.T, src string) (*objectfile.ObjectFile, *semantic.Model, *objectfile.WorkspaceIndex) {
	t.Helper()
	ws := cal082UnitWorkspace(t, cal082UnitOuterTableSrc, cal082UnitInnerTableSrc, src)
	obj, err := objectfile.Parse([]byte(src))
	if err != nil {
		t.Fatalf("objectfile.Parse: %v", err)
	}
	return obj, semantic.Bind(obj, ws), ws
}

func TestCAL082NestedWithExactTypesAndPositions(t *testing.T) {
	src := cal082Codeunit(
		"      OuterRec@1000 : Record 50172;\n"+
			"      InnerRec@1001 : Record 50173;\n"+
			"      IntVar@1002 : Integer;",
		"    PROCEDURE Test@1();\n"+
			"    VAR\n"+
			"      Flag@1003 : Boolean;\n"+
			"    BEGIN\n"+
			"      WITH OuterRec DO BEGIN\n"+
			"        OuterOnly := 123;\n"+
			"        Value := 'abc';\n"+
			"        WITH InnerRec DO BEGIN\n"+
			"          Value := 123;\n"+
			"          InnerOnly := 'x';\n"+
			"          Flag := 1;\n"+
			"          OuterOnly := 456;\n"+
			"          Value := Count + 1;\n"+
			"        END;\n"+
			"        Value := 5;\n"+
			"        OuterOnly := 'ok';\n"+
			"      END;\n"+
			"      IntVar := 'bad';\n"+
			"      IntVar := 42;\n"+
			"    END;",
	)
	obj, model, ws := cal082UnitBind(t, src)
	diags := runTypeMismatchCheck(model, obj, ws, diffscope.FullFileScope())
	if len(diags) != 8 {
		t.Fatalf("expected 8 CAL082 diagnostics, got %d: %+v", len(diags), diags)
	}
	cal082AssertDiag(t, src, diags[0], "OuterOnly := 123", i18n.MsgCAL082AssignMismatch,
		"cannot assign Integer to Text",
		"нельзя присвоить Integer переменной типа Text")
	cal082AssertDiag(t, src, diags[1], "Value := 'abc'", i18n.MsgCAL082AssignMismatch,
		"cannot assign Text to Integer",
		"нельзя присвоить Text переменной типа Integer")
	cal082AssertDiag(t, src, diags[2], "Value := 123", i18n.MsgCAL082AssignMismatch,
		"cannot assign Integer to Text",
		"нельзя присвоить Integer переменной типа Text")
	cal082AssertDiag(t, src, diags[3], "InnerOnly := 'x'", i18n.MsgCAL082AssignMismatch,
		"cannot assign Text to Date",
		"нельзя присвоить Text переменной типа Date")
	cal082AssertDiag(t, src, diags[4], "Flag := 1", i18n.MsgCAL082AssignMismatch,
		"cannot assign Integer to Boolean",
		"нельзя присвоить Integer переменной типа Boolean")
	cal082AssertDiag(t, src, diags[5], "OuterOnly := 456", i18n.MsgCAL082AssignMismatch,
		"cannot assign Integer to Text",
		"нельзя присвоить Integer переменной типа Text")
	cal082AssertDiag(t, src, diags[6], "Value := Count + 1", i18n.MsgCAL082AssignMismatch,
		"cannot assign Integer to Text",
		"нельзя присвоить Integer переменной типа Text")
	cal082AssertDiag(t, src, diags[7], "IntVar := 'bad'", i18n.MsgCAL082AssignMismatch,
		"cannot assign Text to Integer",
		"нельзя присвоить Text переменной типа Integer")
}

func TestCAL082NestedWithValidCasesNoFalsePositives(t *testing.T) {
	t.Run("nested with assignments", func(t *testing.T) {
		src := cal082Codeunit(
			"      OuterRec@1000 : Record 50172;\n"+
				"      InnerRec@1001 : Record 50173;",
			"    PROCEDURE ValidWith@1();\n"+
				"    BEGIN\n"+
				"      WITH OuterRec DO BEGIN\n"+
				"        Value := 7;\n"+
				"        OuterOnly := 'ok';\n"+
				"        WITH InnerRec DO BEGIN\n"+
				"          Value := 'inner';\n"+
				"          InnerOnly := 20260101D;\n"+
				"          Count := 1;\n"+
				"        END;\n"+
				"        Value := 8;\n"+
				"      END;\n"+
				"    END;",
		)
		cal082ExpectNone(t, cal082Run(t, src, cal082UnitWorkspace(t, cal082UnitOuterTableSrc, cal082UnitInnerTableSrc), nil))
	})

	t.Run("shadowed local variable", func(t *testing.T) {
		src := cal082Codeunit(
			"      InnerRec@1000 : Record 50173;",
			"    PROCEDURE ValidShadow@1();\n"+
				"    VAR\n"+
				"      Flag@1003 : Boolean;\n"+
				"    BEGIN\n"+
				"      WITH InnerRec DO BEGIN\n"+
				"        Flag := TRUE;\n"+
				"        IF NOT Flag THEN\n"+
				"          Value := 'ok';\n"+
				"      END;\n"+
				"    END;",
		)
		cal082ExpectNone(t, cal082Run(t, src, cal082UnitWorkspace(t, cal082UnitOuterTableSrc, cal082UnitInnerTableSrc), nil))
	})

	t.Run("conditions for bounds and exit", func(t *testing.T) {
		src := cal082Codeunit(
			"      OuterRec@1000 : Record 50172;\n"+
				"      InnerRec@1001 : Record 50173;",
			"    PROCEDURE ValidControl@1() : Integer;\n"+
				"    BEGIN\n"+
				"      WITH OuterRec DO BEGIN\n"+
				"        IF Value = 1 THEN\n"+
				"          EXIT(Value);\n"+
				"        WITH InnerRec DO\n"+
				"          FOR Count := 1 TO 10 DO\n"+
				"            Value := 'ok';\n"+
				"      END;\n"+
				"    END;",
		)
		cal082ExpectNone(t, cal082Run(t, src, cal082UnitWorkspace(t, cal082UnitOuterTableSrc, cal082UnitInnerTableSrc), nil))
	})
}

func TestCAL082UsesUnitTokensAndWithScopesWithoutRescanning(t *testing.T) {
	t.Run("stripped model scopes", func(t *testing.T) {
		src := cal082Codeunit(
			"      OuterRec@1000 : Record 50172;\n"+
				"      InnerRec@1001 : Record 50173;",
			"    PROCEDURE Test@1();\n"+
				"    BEGIN\n"+
				"      WITH OuterRec DO BEGIN\n"+
				"        WITH InnerRec DO BEGIN\n"+
				"          Value := 123;\n"+
				"          Value := Count + 1;\n"+
				"        END;\n"+
				"      END;\n"+
				"    END;",
		)
		obj, model, ws := cal082UnitBind(t, src)
		innerPos := strings.Index(src, "Value := 123;")
		if innerPos < 0 {
			t.Fatal("inner assignment not found")
		}
		model.Scopes = nil
		if model.ScopeAt(innerPos) != model.Globals {
			t.Fatalf("stripped ScopeAt(%d) should return Globals for test setup", innerPos)
		}
		diags := runTypeMismatchCheck(model, obj, ws, diffscope.FullFileScope())
		if len(diags) != 2 {
			t.Fatalf("expected 2 CAL082 diagnostics without model scope lookup, got %d: %+v", len(diags), diags)
		}
		cal082AssertDiag(t, src, diags[0], "Value := 123", i18n.MsgCAL082AssignMismatch,
			"cannot assign Integer to Text",
			"нельзя присвоить Integer переменной типа Text")
		cal082AssertDiag(t, src, diags[1], "Value := Count + 1", i18n.MsgCAL082AssignMismatch,
			"cannot assign Integer to Text",
			"нельзя присвоить Integer переменной типа Text")
	})
}
