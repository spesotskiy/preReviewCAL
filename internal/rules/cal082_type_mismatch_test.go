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

func cal082Codeunit(vars, procs string) string {
	return "OBJECT Codeunit 50182 CAL082 Type Mismatch\n" +
		"{\n" +
		"  OBJECT-PROPERTIES\n" +
		"  {\n" +
		"    Date=26.12.26;\n" +
		"    Time=12:00:00;\n" +
		"    Modified=Yes;\n" +
		"    Version List=TEST;\n" +
		"  }\n" +
		"  PROPERTIES\n" +
		"  {\n" +
		"  }\n" +
		"  CODE\n" +
		"  {\n" +
		"    VAR\n" +
		vars + "\n" +
		procs + "\n" +
		"    BEGIN\n" +
		"    END.\n" +
		"  }\n" +
		"}\n"
}

func cal082Run(t *testing.T, src string, ws *objectfile.WorkspaceIndex, fscope *diffscope.FileScope) []Diagnostic {
	t.Helper()
	obj, err := objectfile.Parse([]byte(src))
	if err != nil {
		t.Fatalf("objectfile.Parse: %v", err)
	}
	model := semantic.Bind(obj, ws)
	if fscope == nil {
		fscope = diffscope.FullFileScope()
	}
	return runTypeMismatchCheck(model, obj, ws, fscope)
}

func cal082FindNeedle(t *testing.T, src, needle string) int {
	t.Helper()
	idx := strings.LastIndex(src, needle)
	if idx < 0 {
		t.Fatalf("needle %q not found in source", needle)
	}
	return idx
}

func cal082SafeSlice(src string, start, end int) string {
	if start < 0 || end < start || end > len(src) {
		return "<invalid span>"
	}
	return src[start:end]
}

func cal082AssertDiag(t *testing.T, src string, d Diagnostic, needle, key, wantENU, wantRUS string) {
	t.Helper()
	if d.Rule != config.RuleTypeMismatch {
		t.Errorf("Rule = %q, want %q", d.Rule, config.RuleTypeMismatch)
	}
	if d.Severity != SeverityError || d.Fixed {
		t.Errorf("severity/fixed = %q/%v, want error/false", d.Severity, d.Fixed)
	}
	idx := cal082FindNeedle(t, src, needle)
	wantStart, wantEnd := idx, idx+len(needle)
	if d.Start != wantStart || d.End != wantEnd {
		t.Errorf("span = [%d,%d) %q, want [%d,%d) %q",
			d.Start, d.End, cal082SafeSlice(src, d.Start, d.End), wantStart, wantEnd, needle)
	}
	wantLine := 1 + strings.Count(src[:idx], "\n")
	if d.Line != wantLine {
		t.Errorf("Line = %d, want %d (needle %q)", d.Line, wantLine, needle)
	}
	if d.MessageKey != key {
		t.Errorf("MessageKey = %q, want %q", d.MessageKey, key)
	}
	if d.Message != wantENU {
		t.Errorf("Message = %q, want %q", d.Message, wantENU)
	}
	if got := d.LocalizedMessage(i18n.LangENU); got != wantENU {
		t.Errorf("ENU message = %q, want %q", got, wantENU)
	}
	if got := d.LocalizedMessage(i18n.LangRUS); got != wantRUS {
		t.Errorf("RUS message = %q, want %q", got, wantRUS)
	}
}

func cal082ExpectNone(t *testing.T, diags []Diagnostic) {
	t.Helper()
	if len(diags) != 0 {
		t.Fatalf("expected 0 CAL082 diagnostics, got %d: %+v", len(diags), diags)
	}
}

func TestCAL082AssignmentMismatch(t *testing.T) {
	src := cal082Codeunit(
		"      IntVar@1000 : Integer;\n"+
			"      BoolVar@1001 : Boolean;\n"+
			"      DateVar@1002 : Date;\n"+
			"      CustRec@1003 : Record 18;\n"+
			"      ItemRec@1004 : Record 27;",
		"    PROCEDURE Test@1();\n"+
			"    BEGIN\n"+
			"      IntVar := 'abc';\n"+
			"      BoolVar := 1;\n"+
			"      DateVar := 123;\n"+
			"      CustRec := ItemRec;\n"+
			"    END;",
	)
	diags := cal082Run(t, src, nil, nil)
	if len(diags) != 4 {
		t.Fatalf("expected 4 diagnostics, got %d: %+v", len(diags), diags)
	}
	cal082AssertDiag(t, src, diags[0], "IntVar := 'abc'", i18n.MsgCAL082AssignMismatch,
		"cannot assign Text to Integer",
		"нельзя присвоить Text переменной типа Integer")
	cal082AssertDiag(t, src, diags[1], "BoolVar := 1", i18n.MsgCAL082AssignMismatch,
		"cannot assign Integer to Boolean",
		"нельзя присвоить Integer переменной типа Boolean")
	cal082AssertDiag(t, src, diags[2], "DateVar := 123", i18n.MsgCAL082AssignMismatch,
		"cannot assign Integer to Date",
		"нельзя присвоить Integer переменной типа Date")
	cal082AssertDiag(t, src, diags[3], "CustRec := ItemRec", i18n.MsgCAL082AssignMismatch,
		"cannot assign Record 27 to Record 18",
		"нельзя присвоить Record 27 переменной типа Record 18")
}

func TestCAL082CompoundAssignments(t *testing.T) {
	src := cal082Codeunit(
		"      TextVar@1000 : Text;\n"+
			"      CodeVar@1001 : Code;\n"+
			"      BoolVar@1002 : Boolean;\n"+
			"      DateVar@1003 : Date;\n"+
			"      IntVar@1004 : Integer;\n"+
			"      DecVar@1005 : Decimal;\n"+
			"      DurVar@1006 : Duration;\n"+
			"      DurVar2@1007 : Duration;",
		"    PROCEDURE Test@1();\n"+
			"    BEGIN\n"+
			"      TextVar += 1;\n"+
			"      TextVar -= 'a';\n"+
			"      BoolVar *= TRUE;\n"+
			"      CodeVar /= 'a';\n"+
			"      DateVar += 5;\n"+
			"      DateVar -= 5;\n"+
			"      IntVar += 1;\n"+
			"      DecVar *= 2;\n"+
			"      DecVar /= 2;\n"+
			"      DurVar -= DurVar2;\n"+
			"      TextVar += 'a';\n"+
			"    END;",
	)
	diags := cal082Run(t, src, nil, nil)
	if len(diags) != 4 {
		t.Fatalf("expected 4 diagnostics, got %d: %+v", len(diags), diags)
	}
	cal082AssertDiag(t, src, diags[0], "TextVar += 1", i18n.MsgCAL082AssignMismatch,
		"cannot assign Integer to Text",
		"нельзя присвоить Integer переменной типа Text")
	cal082AssertDiag(t, src, diags[1], "TextVar -= 'a'", i18n.MsgCAL082AssignMismatch,
		"cannot assign Text to Text",
		"нельзя присвоить Text переменной типа Text")
	cal082AssertDiag(t, src, diags[2], "BoolVar *= TRUE", i18n.MsgCAL082AssignMismatch,
		"cannot assign Boolean to Boolean",
		"нельзя присвоить Boolean переменной типа Boolean")
	cal082AssertDiag(t, src, diags[3], "CodeVar /= 'a'", i18n.MsgCAL082AssignMismatch,
		"cannot assign Text to Code",
		"нельзя присвоить Text переменной типа Code")
}

func TestCAL082ConditionNotBoolean(t *testing.T) {
	src := cal082Codeunit(
		"      IfInt@1000 : Integer;\n"+
			"      WhileText@1001 : Text;\n"+
			"      UntilInt@1002 : Integer;\n"+
			"      IntVar@1003 : Integer;",
		"    PROCEDURE Test@1();\n"+
			"    BEGIN\n"+
			"      IF IfInt THEN\n"+
			"        IntVar := 1;\n"+
			"      WHILE WhileText DO\n"+
			"        IntVar := 1;\n"+
			"      REPEAT\n"+
			"        IntVar := 1;\n"+
			"      UNTIL UntilInt;\n"+
			"    END;",
	)
	diags := cal082Run(t, src, nil, nil)
	if len(diags) != 3 {
		t.Fatalf("expected 3 diagnostics, got %d: %+v", len(diags), diags)
	}
	cal082AssertDiag(t, src, diags[0], "IfInt", i18n.MsgCAL082ConditionNotBool,
		"IF condition must be Boolean, got Integer",
		"условие IF должно быть типа Boolean, получен Integer")
	cal082AssertDiag(t, src, diags[1], "WhileText", i18n.MsgCAL082ConditionNotBool,
		"WHILE condition must be Boolean, got Text",
		"условие WHILE должно быть типа Boolean, получен Text")
	cal082AssertDiag(t, src, diags[2], "UntilInt", i18n.MsgCAL082ConditionNotBool,
		"UNTIL condition must be Boolean, got Integer",
		"условие UNTIL должно быть типа Boolean, получен Integer")
}

func TestCAL082ExitChecks(t *testing.T) {
	src := cal082Codeunit(
		"      IntVar@1000 : Integer;",
		"    PROCEDURE VoidProc@1();\n"+
			"    BEGIN\n"+
			"      EXIT(123);\n"+
			"    END;\n"+
			"\n"+
			"    PROCEDURE IntProc@2() : Integer;\n"+
			"    BEGIN\n"+
			"      EXIT('abc');\n"+
			"    END;",
	)
	diags := cal082Run(t, src, nil, nil)
	if len(diags) != 2 {
		t.Fatalf("expected 2 diagnostics, got %d: %+v", len(diags), diags)
	}
	cal082AssertDiag(t, src, diags[0], "EXIT(123)", i18n.MsgCAL082ExitNoReturn,
		"EXIT with a value in procedure 'VoidProc' that has no return type",
		"EXIT со значением в процедуре 'VoidProc', не имеющей типа возврата")
	cal082AssertDiag(t, src, diags[1], "EXIT('abc')", i18n.MsgCAL082ExitTypeMismatch,
		"EXIT value type Text is incompatible with return type Integer of procedure 'IntProc'",
		"тип значения EXIT Text несовместим с типом возврата Integer процедуры 'IntProc'")
}

func TestCAL082ForLoop(t *testing.T) {
	src := cal082Codeunit(
		"      TextVar@1000 : Text;\n"+
			"      IntVar@1001 : Integer;",
		"    PROCEDURE Test@1();\n"+
			"    BEGIN\n"+
			"      FOR TextVar := 1 TO 10 DO\n"+
			"        IntVar := 1;\n"+
			"      FOR IntVar := 'a' TO 'z' DO\n"+
			"        IntVar := 1;\n"+
			"    END;",
	)
	diags := cal082Run(t, src, nil, nil)
	if len(diags) != 3 {
		t.Fatalf("expected 3 diagnostics, got %d: %+v", len(diags), diags)
	}
	cal082AssertDiag(t, src, diags[0], "TextVar", i18n.MsgCAL082ForVarType,
		"FOR loop variable cannot have type Text",
		"переменная цикла FOR не может иметь тип Text")
	cal082AssertDiag(t, src, diags[1], "'a'", i18n.MsgCAL082ForBoundType,
		"FOR loop bound type Text is incompatible with loop variable type Integer",
		"тип границы цикла FOR Text несовместим с типом переменной цикла Integer")
	cal082AssertDiag(t, src, diags[2], "'z'", i18n.MsgCAL082ForBoundType,
		"FOR loop bound type Text is incompatible with loop variable type Integer",
		"тип границы цикла FOR Text несовместим с типом переменной цикла Integer")
}

func TestCAL082DiffScopeSkipAndPartial(t *testing.T) {
	t.Run("ModeSkip", func(t *testing.T) {
		src := cal082Codeunit(
			"      IntVar@1000 : Integer;",
			"    PROCEDURE Test@1();\n"+
				"    BEGIN\n"+
				"      IntVar := 'abc';\n"+
				"    END;",
		)
		fscope, err := diffscope.Build([]byte(src), []byte(src), 0)
		if err != nil {
			t.Fatalf("diffscope.Build: %v", err)
		}
		cal082ExpectNone(t, cal082Run(t, src, nil, fscope))
	})

	t.Run("ModePartial", func(t *testing.T) {
		base := cal082Codeunit(
			"      IntVar@1000 : Integer;\n"+
				"      DateVar@1001 : Date;",
			"    PROCEDURE Big@1();\n"+
				"    BEGIN\n"+
				"      DateVar := 1;\n"+
				"      IntVar := 2;\n"+
				"      IntVar := 3;\n"+
				"      IntVar := 4;\n"+
				"      IntVar := 5;\n"+
				"    END;",
		)
		curr := cal082Codeunit(
			"      IntVar@1000 : Integer;\n"+
				"      DateVar@1001 : Date;",
			"    PROCEDURE Big@1();\n"+
				"    BEGIN\n"+
				"      DateVar := 1;\n"+
				"      IntVar := 'abc';\n"+
				"      IntVar := 3;\n"+
				"      IntVar := 4;\n"+
				"      IntVar := 5;\n"+
				"    END;",
		)
		fscope, err := diffscope.Build([]byte(base), []byte(curr), 3)
		if err != nil {
			t.Fatalf("diffscope.Build: %v", err)
		}
		obj, err := objectfile.Parse([]byte(curr))
		if err != nil {
			t.Fatalf("objectfile.Parse: %v", err)
		}
		cs := obj.CodeSection()
		if cs == nil || len(cs.Procedures) != 1 {
			t.Fatalf("expected one procedure, got %+v", cs)
		}
		if mode := fscope.ProcScope(cs.Procedures[0]).Mode; mode != diffscope.ModePartial {
			t.Fatalf("expected ModePartial for Big, got %v", mode)
		}
		diags := cal082Run(t, curr, nil, fscope)
		if len(diags) != 1 {
			t.Fatalf("expected 1 diagnostic in ModePartial, got %d: %+v", len(diags), diags)
		}
		cal082AssertDiag(t, curr, diags[0], "IntVar := 'abc'", i18n.MsgCAL082AssignMismatch,
			"cannot assign Text to Integer",
			"нельзя присвоить Text переменной типа Integer")
	})
}

func TestCAL082NoFalsePositivesNumericStringDate(t *testing.T) {
	src := cal082Codeunit(
		"      IntVar@1000 : Integer;\n"+
			"      DecVar@1001 : Decimal;\n"+
			"      CodeVar@1002 : Code;\n"+
			"      TextVar@1003 : Text;\n"+
			"      OptVar@1004 : Option;\n"+
			"      CharVar@1005 : Char;\n"+
			"      DateVar@1006 : Date;\n"+
			"      Date1@1007 : Date;\n"+
			"      Date2@1008 : Date;\n"+
			"      DateTime1@1009 : DateTime;\n"+
			"      DateTime2@1010 : DateTime;\n"+
			"      DurVar@1011 : Duration;",
		"    PROCEDURE Test@1();\n"+
			"    BEGIN\n"+
			"      DecVar := IntVar;\n"+
			"      CodeVar := TextVar;\n"+
			"      OptVar := 0;\n"+
			"      IntVar := OptVar;\n"+
			"      CharVar := TextVar[1];\n"+
			"      IntVar := Date2 - Date1;\n"+
			"      DateVar := Date1 + 5;\n"+
			"      DurVar := DateTime2 - DateTime1;\n"+
			"    END;",
	)
	cal082ExpectNone(t, cal082Run(t, src, nil, nil))
}

func TestCAL082NoFalsePositivesConditions(t *testing.T) {
	src := "OBJECT Table 50182 CAL082 Conditions\n" +
		"{\n" +
		"  PROPERTIES\n" +
		"  {\n" +
		"  }\n" +
		"  FIELDS\n" +
		"  {\n" +
		"    { 1 ; ;No. ;Code20 }\n" +
		"  }\n" +
		"  KEYS\n" +
		"  {\n" +
		"    { ;No. ;Clustered=Yes }\n" +
		"  }\n" +
		"  CODE\n" +
		"  {\n" +
		"    VAR\n" +
		"      IntVar@1000 : Integer;\n" +
		"      VariantVar@1001 : Variant;\n" +
		"    PROCEDURE Test@1();\n" +
		"    BEGIN\n" +
		"      IF Rec.FINDSET() THEN\n" +
		"        IntVar := 1;\n" +
		"      IF A = B THEN\n" +
		"        IntVar := 1;\n" +
		"      IF VariantVar THEN\n" +
		"        IntVar := 1;\n" +
		"    END;\n" +
		"    BEGIN\n" +
		"    END.\n" +
		"  }\n" +
		"}\n"
	cal082ExpectNone(t, cal082Run(t, src, nil, nil))
}

func TestCAL082NoFalsePositivesExitAndTriggers(t *testing.T) {
	src := cal082Codeunit(
		"      IntVar@1000 : Integer;",
		"    PROCEDURE WithResult@1() Result : Boolean;\n"+
			"    BEGIN\n"+
			"      EXIT;\n"+
			"    END;\n"+
			"\n"+
			"    PROCEDURE WithResultValue@2() Result : Boolean;\n"+
			"    BEGIN\n"+
			"      EXIT(TRUE);\n"+
			"    END;",
	)
	cal082ExpectNone(t, cal082Run(t, src, nil, nil))

	page := "OBJECT Page 50182 CAL082 Trigger Page\n" +
		"{\n" +
		"  PROPERTIES\n" +
		"  {\n" +
		"    SourceTable=Table18;\n" +
		"    OnInsert=BEGIN\n" +
		"               EXIT(TRUE);\n" +
		"             END;\n" +
		"  }\n" +
		"  CODE\n" +
		"  {\n" +
		"    BEGIN\n" +
		"    END.\n" +
		"  }\n" +
		"}\n"
	cal082ExpectNone(t, cal082Run(t, page, nil, nil))
}

func TestCAL082NoFalsePositivesForLoops(t *testing.T) {
	src := "OBJECT Table 50182 CAL082 For Loops\n" +
		"{\n" +
		"  PROPERTIES\n" +
		"  {\n" +
		"  }\n" +
		"  FIELDS\n" +
		"  {\n" +
		"    { 1 ; ;No. ;Code20 }\n" +
		"    { 2 ; ;Type ;Option ;OptionString=A,B }\n" +
		"  }\n" +
		"  KEYS\n" +
		"  {\n" +
		"    { ;No. ;Clustered=Yes }\n" +
		"  }\n" +
		"  CODE\n" +
		"  {\n" +
		"    VAR\n" +
		"      DateVar@1000 : Date;\n" +
		"      StartDate@1001 : Date;\n" +
		"      EndDate@1002 : Date;\n" +
		"    PROCEDURE Test@1();\n" +
		"    BEGIN\n" +
		"      FOR Rec.Type := Rec.Type::A TO Rec.Type::B DO\n" +
		"        DateVar := StartDate;\n" +
		"      FOR DateVar := StartDate TO EndDate DO\n" +
		"        DateVar := StartDate;\n" +
		"    END;\n" +
		"    BEGIN\n" +
		"    END.\n" +
		"  }\n" +
		"}\n"
	cal082ExpectNone(t, cal082Run(t, src, nil, nil))
}

func TestCAL082NoFalsePositivesWildcards(t *testing.T) {
	src := cal082Codeunit(
		"      VariantVar@1000 : Variant;\n"+
			"      DotNetVar@1001 : DotNet;\n"+
			"      CustRec@1002 : Record 18;\n"+
			"      IntVar@1003 : Integer;",
		"    PROCEDURE Test@1();\n"+
			"    BEGIN\n"+
			"      VariantVar := CustRec;\n"+
			"      DotNetVar := Something;\n"+
			"      DotNetVar := IntVar;\n"+
			"      IF VariantVar THEN\n"+
			"        IntVar := 1;\n"+
			"    END;",
	)
	cal082ExpectNone(t, cal082Run(t, src, nil, nil))
}

func TestCAL082NilSafetyAndReadOnly(t *testing.T) {
	if diags := runTypeMismatchCheck(nil, nil, nil, nil); len(diags) != 0 {
		t.Fatalf("nil model/object must yield no diagnostics, got %+v", diags)
	}
	src := cal082Codeunit(
		"      IntVar@1000 : Integer;",
		"    PROCEDURE Test@1();\n"+
			"    BEGIN\n"+
			"      IntVar := 'abc';\n"+
			"    END;",
	)
	obj, err := objectfile.Parse([]byte(src))
	if err != nil {
		t.Fatalf("objectfile.Parse: %v", err)
	}
	model := semantic.Bind(obj, nil)
	diags := runTypeMismatchCheck(model, obj, nil, nil)
	if len(diags) != 1 {
		t.Fatalf("expected 1 diagnostic, got %d: %+v", len(diags), diags)
	}
	if diags[0].Fixed {
		t.Errorf("CAL082 must never fix, got %+v", diags[0])
	}
	if obj.Raw != src {
		t.Errorf("CAL082 must not modify parsed source bytes")
	}
	if diags := runTypeMismatchCheck(model, nil, nil, nil); len(diags) != 0 {
		t.Fatalf("nil object must yield no diagnostics, got %+v", diags)
	}
	if diags := runTypeMismatchCheck(nil, obj, nil, nil); len(diags) != 0 {
		t.Fatalf("nil model must yield no diagnostics, got %+v", diags)
	}
}
