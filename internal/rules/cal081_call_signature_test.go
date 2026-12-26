package rules

import (
	"fmt"
	"strings"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/objectfile"
	"prereviewcal/internal/semantic"
)

const cal081OtherSrc = `OBJECT Codeunit 50200 CAL081 Other
{
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE PubOne@1(A@1000 : Integer);
    BEGIN
    END;

    PROCEDURE PubVoid@2(C@1000 : Integer);
    BEGIN
    END;

    PROCEDURE PubTwo@4(A@1000 : Integer;B@1001 : Integer);
    BEGIN
    END;

    LOCAL PROCEDURE Hidden@3(E@1000 : Integer);
    BEGIN
    END;

    BEGIN
    END.
  }
}
`

// cal081Procs declares the globals and callee procedures shared by the
// single-object tests. Run (appended by cal081Src) hosts the statements under
// test.
const cal081Procs = `    VAR
      RecItemG@1000 : Record 27;
      RecCustG@1001 : Record 18;
      CodeG@1002 : Code[20];
      TextG@1003 : Text[50];
      IntG@1004 : Integer;
      DateG@1005 : Date;
      BoolG@1006 : Boolean;
      VarG@1007 : Variant;
      DnG@1008 : DotNet "'mscorlib'.System.Object";
      OtherG@1009 : Codeunit 50200;
      ArrG@1010 : ARRAY [5] OF Integer;
      OptG@1011 : 'Alpha,Beta';

    PROCEDURE TakeInt@1(A@1000 : Integer);
    BEGIN
    END;

    PROCEDURE TakeTwo@2(A@1000 : Integer;B@1001 : Integer);
    BEGIN
    END;

    PROCEDURE TakeText@3(T@1000 : Text);
    BEGIN
    END;

    PROCEDURE TakeDec@4(D@1000 : Decimal);
    BEGIN
    END;

    PROCEDURE TakeInteger@5(I@1000 : Integer);
    BEGIN
    END;

    PROCEDURE TakeBool@6(B@1000 : Boolean);
    BEGIN
    END;

    PROCEDURE TakeVar@7(V@1000 : Variant);
    BEGIN
    END;

    PROCEDURE TakeVarInt@8(VAR I@1000 : Integer);
    BEGIN
    END;

    PROCEDURE TakeRec@9(VAR R@1000 : Record 18);
    BEGIN
    END;

    PROCEDURE TakeDn@10(D@1000 : DotNet "'mscorlib'.System.Object");
    BEGIN
    END;

    PROCEDURE VoidProc@11(X@1000 : Integer);
    BEGIN
    END;

    PROCEDURE GetBool@12(X@1000 : Integer) : Boolean;
    BEGIN
      EXIT(X > 0);
    END;

    PROCEDURE GetResult@13(X@1000 : Integer) Result : Boolean;
    BEGIN
      Result := X > 0;
    END;

    PROCEDURE Evaluate@14(A@1000 : Integer;B@1001 : Integer;C@1002 : Integer;D@1003 : Integer);
    BEGIN
    END;

`

// cal081Src wraps extra procedures and the body of Run into a Codeunit object.
func cal081Src(extra, body string) string {
	return "OBJECT Codeunit 50100 CAL081 Test\n{\n  PROPERTIES\n  {\n  }\n  CODE\n  {\n" +
		cal081Procs + extra +
		"    PROCEDURE Run@50();\n    VAR\n      LocalI@1000 : Integer;\n    BEGIN\n" + body + "\n    END;\n\n" +
		"    BEGIN\n    END.\n  }\n}\n"
}

func cal081Workspace(t *testing.T) *objectfile.WorkspaceIndex {
	t.Helper()
	ws := objectfile.NewWorkspaceIndex("", config.Default().FileNaming)
	obj, err := objectfile.Parse([]byte(cal081OtherSrc))
	if err != nil {
		t.Fatalf("parse other codeunit: %v", err)
	}
	ws.RegisterObject(obj)
	return ws
}

func cal081Run(t *testing.T, src string, ws *objectfile.WorkspaceIndex, fscope *diffscope.FileScope) []Diagnostic {
	t.Helper()
	obj, err := objectfile.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	model := semantic.Bind(obj, ws)
	return runCallSignatureCheck(model, obj, ws, fscope)
}

type cal081Want struct {
	key    string
	needle string // unique source text that contains span
	span   string // exact source text covered by the diagnostic
	enu    string
	rus    string
}

// cal081Check asserts diags match wants one-to-one, in order, including rule,
// severity, fixed flag, line, byte range, message key and ENU/RUS rendering.
func cal081Check(t *testing.T, src string, diags []Diagnostic, wants ...cal081Want) {
	t.Helper()
	if len(diags) != len(wants) {
		t.Fatalf("got %d diagnostics, want %d: %+v", len(diags), len(wants), diags)
	}
	for i, w := range wants {
		d := diags[i]
		idx := strings.Index(src, w.needle)
		if idx < 0 {
			t.Fatalf("needle %q not found", w.needle)
		}
		off := strings.Index(w.needle, w.span)
		if off < 0 {
			t.Fatalf("span %q not inside needle %q", w.span, w.needle)
		}
		start := idx + off
		end := start + len(w.span)
		line := strings.Count(src[:start], "\n") + 1
		if d.Rule != config.RuleCallSignature {
			t.Errorf("[%d] Rule = %q, want %q", i, d.Rule, config.RuleCallSignature)
		}
		if d.Severity != SeverityError {
			t.Errorf("[%d] Severity = %q, want %q", i, d.Severity, SeverityError)
		}
		if d.Fixed {
			t.Errorf("[%d] Fixed = true, want false", i)
		}
		if d.Line != line {
			t.Errorf("[%d] Line = %d, want %d", i, d.Line, line)
		}
		if d.Start != start || d.End != end {
			t.Errorf("[%d] range = [%d,%d) %q, want [%d,%d) %q", i, d.Start, d.End, src[max(0, d.Start):max(0, d.End)], start, end, w.span)
		}
		if d.MessageKey != w.key {
			t.Errorf("[%d] MessageKey = %q, want %q", i, d.MessageKey, w.key)
		}
		if got := d.LocalizedMessage("enu"); got != w.enu {
			t.Errorf("[%d] ENU = %q, want %q", i, got, w.enu)
		}
		if got := d.LocalizedMessage("rus"); got != w.rus {
			t.Errorf("[%d] RUS = %q, want %q", i, got, w.rus)
		}
	}
}

func cal081NoDiags(t *testing.T, diags []Diagnostic) {
	t.Helper()
	if len(diags) != 0 {
		t.Fatalf("expected 0 diagnostics, got %d: %+v", len(diags), diags)
	}
}

func TestCAL081ArgCount(t *testing.T) {
	body := "      TakeInt(1, 2);\n      TakeTwo(1);\n      TakeInt;\n      OtherG.PubOne(1, 2);\n      OtherG.PubOne;"
	src := cal081Src("", body)
	diags := cal081Run(t, src, cal081Workspace(t), nil)
	cal081Check(t, src, diags,
		cal081Want{
			key: "rule.cal081.arg-count", needle: "TakeInt(1, 2)", span: "TakeInt(1, 2)",
			enu: "procedure 'TakeInt' expects 1 argument(s), got 2",
			rus: "процедура 'TakeInt' ожидает аргументов: 1, передано: 2",
		},
		cal081Want{
			key: "rule.cal081.arg-count", needle: "TakeTwo(1)", span: "TakeTwo(1)",
			enu: "procedure 'TakeTwo' expects 2 argument(s), got 1",
			rus: "процедура 'TakeTwo' ожидает аргументов: 2, передано: 1",
		},
		cal081Want{
			key: "rule.cal081.arg-count", needle: "TakeInt;", span: "TakeInt",
			enu: "procedure 'TakeInt' expects 1 argument(s), got 0",
			rus: "процедура 'TakeInt' ожидает аргументов: 1, передано: 0",
		},
		cal081Want{
			key: "rule.cal081.arg-count", needle: "OtherG.PubOne(1, 2)", span: "PubOne(1, 2)",
			enu: "procedure 'PubOne' expects 1 argument(s), got 2",
			rus: "процедура 'PubOne' ожидает аргументов: 1, передано: 2",
		},
		cal081Want{
			key: "rule.cal081.arg-count", needle: "OtherG.PubOne;", span: "PubOne",
			enu: "procedure 'PubOne' expects 1 argument(s), got 0",
			rus: "процедура 'PubOne' ожидает аргументов: 1, передано: 0",
		},
	)
}

func TestCAL081ArgCountNonPublicWorkspaceProcNotChecked(t *testing.T) {
	src := cal081Src("", "      OtherG.Hidden(1, 2);")
	cal081NoDiags(t, cal081Run(t, src, cal081Workspace(t), nil))
}

func TestCAL081VarArgNotAssignable(t *testing.T) {
	body := "      TakeVarInt(123);\n      TakeVarInt('abc');\n      TakeVarInt(IntG + 1);\n      TakeVarInt(GetBool(1));\n      TakeVarInt(OptG::Alpha);"
	src := cal081Src("", body)
	diags := cal081Run(t, src, nil, nil)
	const enuTpl = "argument 1 ('%s') of procedure 'TakeVarInt' is passed by VAR and must be a variable or field"
	const rusTpl = "аргумент 1 ('%s') процедуры 'TakeVarInt' передаётся по VAR и должен быть переменной или полем"
	mk := func(needle, span string) cal081Want {
		return cal081Want{
			key: "rule.cal081.var-arg-not-assignable", needle: needle, span: span,
			enu: strings.ReplaceAll(enuTpl, "%s", span),
			rus: strings.ReplaceAll(rusTpl, "%s", span),
		}
	}
	cal081Check(t, src, diags,
		mk("TakeVarInt(123)", "123"),
		mk("TakeVarInt('abc')", "'abc'"),
		mk("TakeVarInt(IntG + 1)", "IntG + 1"),
		mk("TakeVarInt(GetBool(1))", "GetBool(1)"),
		mk("TakeVarInt(OptG::Alpha)", "OptG::Alpha"),
	)
}

func TestCAL081ArgTypeMismatch(t *testing.T) {
	body := "      TakeInt(DateG);\n      TakeBool(TextG);\n      TakeRec(RecItemG);"
	src := cal081Src("", body)
	diags := cal081Run(t, src, nil, nil)
	cal081Check(t, src, diags,
		cal081Want{
			key: "rule.cal081.arg-type-mismatch", needle: "TakeInt(DateG)", span: "DateG",
			enu: "argument 1 ('DateG') of procedure 'TakeInt' has incompatible type Date (expected Integer)",
			rus: "аргумент 1 ('DateG') процедуры 'TakeInt' имеет несовместимый тип Date (ожидается Integer)",
		},
		cal081Want{
			key: "rule.cal081.arg-type-mismatch", needle: "TakeBool(TextG)", span: "TextG",
			enu: "argument 1 ('TextG') of procedure 'TakeBool' has incompatible type Text (expected Boolean)",
			rus: "аргумент 1 ('TextG') процедуры 'TakeBool' имеет несовместимый тип Text (ожидается Boolean)",
		},
		cal081Want{
			key: "rule.cal081.arg-type-mismatch", needle: "TakeRec(RecItemG)", span: "RecItemG",
			enu: "argument 1 ('RecItemG') of procedure 'TakeRec' has incompatible type Record 27 (expected Record 18)",
			rus: "аргумент 1 ('RecItemG') процедуры 'TakeRec' имеет несовместимый тип Record 27 (ожидается Record 18)",
		},
	)
}

func TestCAL081VoidInExpr(t *testing.T) {
	extra := "    PROCEDURE ExitVoid@61() : Boolean;\n    BEGIN\n      EXIT(VoidProc(1));\n    END;\n\n"
	body := "      IntG := VoidProc(1);\n" +
		"      IF VoidProc(1) THEN\n        IntG := 2;\n" +
		"      TakeInt(VoidProc(1));\n" +
		"      IntG := OtherG.PubVoid(1);"
	src := cal081Src(extra, body)
	diags := cal081Run(t, src, cal081Workspace(t), nil)
	voidWant := func(needle, span, name string) cal081Want {
		return cal081Want{
			key: "rule.cal081.void-in-expr", needle: needle, span: span,
			enu: "procedure '" + name + "' does not return a value and cannot be used in an expression",
			rus: "процедура '" + name + "' не возвращает значение и не может использоваться в выражении",
		}
	}
	cal081Check(t, src, diags,
		voidWant("EXIT(VoidProc(1))", "VoidProc(1)", "VoidProc"),
		voidWant("IntG := VoidProc(1)", "VoidProc(1)", "VoidProc"),
		voidWant("IF VoidProc(1) THEN", "VoidProc(1)", "VoidProc"),
		voidWant("TakeInt(VoidProc(1))", "VoidProc(1)", "VoidProc"),
		voidWant("IntG := OtherG.PubVoid(1)", "OtherG.PubVoid(1)", "PubVoid"),
	)
}

func TestCAL081VoidAsStatementNoDiag(t *testing.T) {
	body := "      VoidProc(1);\n" +
		"      IF BoolG THEN VoidProc(1) ELSE VoidProc(2);\n" +
		"      IF BoolG THEN\n        VoidProc(1);\n" +
		"      WHILE BoolG DO VoidProc(1);\n" +
		"      CASE IntG OF\n        1: VoidProc(1);\n      END;\n" +
		"      OtherG.PubVoid(1);"
	cal081NoDiags(t, cal081Run(t, cal081Src("", body), cal081Workspace(t), nil))
}

func TestCAL081CompatibleArgsNoDiag(t *testing.T) {
	body := "      TakeText(CodeG);\n" +
		"      TakeText(TextG);\n" +
		"      TakeDec(IntG);\n" +
		"      TakeInteger(OptG);\n" +
		"      TakeVar(VarG);\n" +
		"      TakeVar('abc');\n" +
		"      TakeDn(DnG);\n" +
		"      TakeInt(IntG);"
	cal081NoDiags(t, cal081Run(t, cal081Src("", body), cal081Workspace(t), nil))
}

func TestCAL081VarArgsAssignableNoDiag(t *testing.T) {
	body := "      TakeVarInt(IntG);\n" +
		"      TakeVarInt(LocalI);\n" +
		"      TakeVarInt(ArrG[1]);\n" +
		"      TakeVarInt(RecItemG.Quantity);"
	cal081NoDiags(t, cal081Run(t, cal081Src("", body), nil, nil))
}

func TestCAL081ReturnValueInExprNoDiag(t *testing.T) {
	body := "      BoolG := GetBool(1);\n" +
		"      BoolG := GetResult(1);\n" +
		"      IF GetBool(1) THEN\n        IntG := 1;\n" +
		"      IF GetResult(2) AND GetBool(3) THEN\n        IntG := 2;\n" +
		"      TakeBool(GetResult(1));"
	cal081NoDiags(t, cal081Run(t, cal081Src("", body), nil, nil))
}

func TestCAL081SystemEvaluateNoDiag(t *testing.T) {
	body := "      Evaluate(IntG, TextG);\n" +
		"      IF Evaluate(IntG, TextG) THEN\n        IntG := 1;\n" +
		"      Evaluate(IntG, IntG, IntG, IntG);"
	cal081NoDiags(t, cal081Run(t, cal081Src("", body), nil, nil))
}

func TestCAL081DiffScopeSkipAndFull(t *testing.T) {
	untouched := "    PROCEDURE Untouched@60();\n    BEGIN\n      TakeInt(1, 2);\n    END;\n\n"
	base := cal081Src(untouched, "      IntG := 1;\n      IntG := 2;")
	curr := cal081Src(untouched, "      IntG := 1;\n      IntG := 2;\n      TakeInt(DateG);")
	fscope, err := diffscope.Build([]byte(base), []byte(curr), 100)
	if err != nil {
		t.Fatalf("diffscope.Build: %v", err)
	}
	diags := cal081Run(t, curr, nil, fscope)
	cal081Check(t, curr, diags,
		cal081Want{
			key: "rule.cal081.arg-type-mismatch", needle: "TakeInt(DateG)", span: "DateG",
			enu: "argument 1 ('DateG') of procedure 'TakeInt' has incompatible type Date (expected Integer)",
			rus: "аргумент 1 ('DateG') процедуры 'TakeInt' имеет несовместимый тип Date (ожидается Integer)",
		},
	)

	skip, err := diffscope.Build([]byte(curr), []byte(curr), 100)
	if err != nil {
		t.Fatalf("diffscope.Build identical: %v", err)
	}
	cal081NoDiags(t, cal081Run(t, curr, nil, skip))
}

func TestCAL081DiffScopePartialChangedLinesOnly(t *testing.T) {
	base := cal081Src("", "      TakeInt(1, 2);\n      IntG := 1;\n      IntG := 2;\n      IntG := 3;\n      IntG := 4;")
	curr := cal081Src("", "      TakeInt(1, 2);\n      IntG := 1;\n      IntG := 2;\n      TakeInt(DateG);\n      IntG := 3;\n      IntG := 4;")
	fscope, err := diffscope.Build([]byte(base), []byte(curr), 2)
	if err != nil {
		t.Fatalf("diffscope.Build: %v", err)
	}
	diags := cal081Run(t, curr, nil, fscope)
	cal081Check(t, curr, diags,
		cal081Want{
			key: "rule.cal081.arg-type-mismatch", needle: "TakeInt(DateG)", span: "DateG",
			enu: "argument 1 ('DateG') of procedure 'TakeInt' has incompatible type Date (expected Integer)",
			rus: "аргумент 1 ('DateG') процедуры 'TakeInt' имеет несовместимый тип Date (ожидается Integer)",
		},
	)
}

// cal081MissingProcs declares callees with three parameters, a VAR second
// parameter, a function with a return value and a parameterless procedure.
const cal081MissingProcs = `    PROCEDURE TakeThree@70(A@1000 : Integer;B@1001 : Integer;C@1002 : Integer);
    BEGIN
    END;

    PROCEDURE TakeMixed@71(A@1000 : Integer;VAR B@1001 : Integer);
    BEGIN
    END;

    PROCEDURE Pair@72(A@1000 : Integer;B@1001 : Integer) : Integer;
    BEGIN
      EXIT(A + B);
    END;

    PROCEDURE NoArgs@73();
    BEGIN
    END;

`

func cal081MissingWant(needle, span, proc string, k int, param string) cal081Want {
	return cal081Want{
		key: "rule.cal081.missing-arg", needle: needle, span: span,
		enu: fmt.Sprintf("call to procedure '%s' is missing argument #%d '%s'", proc, k, param),
		rus: fmt.Sprintf("В вызове процедуры '%s' пропущен аргумент №%d '%s'", proc, k, param),
	}
}

func TestCAL081MissingArgPurchaseCheckNumberOfLinesLimit(t *testing.T) {
	src := "OBJECT Codeunit 50100 CAL081 Test\n{\n  PROPERTIES\n  {\n  }\n  CODE\n  {\n" +
		"    VAR\n      PurchHdrG@1000 : Record 38;\n\n" +
		"    PROCEDURE PurchaseCheckNumberOfLinesLimit@9(PurchaseHeader@1001 : Record 38;VAR TempSalesLine@1002 : TEMPORARY Record 37) : Boolean;\n    BEGIN\n      EXIT(TRUE);\n    END;\n\n" +
		"    PROCEDURE Run@50();\n    BEGIN\n      PurchaseCheckNumberOfLinesLimit(PurchHdrG,);\n    END;\n\n" +
		"    BEGIN\n    END.\n  }\n}\n"
	cal081Check(t, src, cal081Run(t, src, nil, nil),
		cal081Want{
			key: "rule.cal081.missing-arg", needle: "PurchaseCheckNumberOfLinesLimit(PurchHdrG,)", span: ",",
			enu: "call to procedure 'PurchaseCheckNumberOfLinesLimit' is missing argument #2 'TempSalesLine'",
			rus: "В вызове процедуры 'PurchaseCheckNumberOfLinesLimit' пропущен аргумент №2 'TempSalesLine'",
		},
	)
}

func TestCAL081MissingArgPositions(t *testing.T) {
	body := "      TakeTwo(,1);\n      TakeThree(2,,3);\n      TakeTwo(4,);"
	src := cal081Src(cal081MissingProcs, body)
	cal081Check(t, src, cal081Run(t, src, nil, nil),
		cal081MissingWant("TakeTwo(,1)", ",", "TakeTwo", 1, "A"),
		cal081MissingWant("TakeThree(2,,3)", ",", "TakeThree", 2, "B"),
		cal081MissingWant("TakeTwo(4,)", ",", "TakeTwo", 2, "B"),
	)
}

func TestCAL081MissingArgConsecutiveUseDistinctCommas(t *testing.T) {
	src := cal081Src(cal081MissingProcs, "      TakeThree(,,5);\n      TakeThree(5,,);")
	cal081Check(t, src, cal081Run(t, src, nil, nil),
		cal081MissingWant("TakeThree(,,5)", ",", "TakeThree", 1, "A"),
		cal081MissingWant(",5)", ",", "TakeThree", 2, "B"),
		cal081MissingWant("TakeThree(5,,)", ",", "TakeThree", 2, "B"),
		cal081MissingWant(",);", ",", "TakeThree", 3, "C"),
	)
}

func TestCAL081MissingArgAllOmittedSharesComma(t *testing.T) {
	src := cal081Src("", "      TakeTwo(,);")
	cal081Check(t, src, cal081Run(t, src, nil, nil),
		cal081MissingWant("TakeTwo(,)", ",", "TakeTwo", 1, "A"),
		cal081MissingWant("TakeTwo(,)", ",", "TakeTwo", 2, "B"),
	)
}

func TestCAL081MissingArgWhitespaceAndComments(t *testing.T) {
	body := "      TakeTwo( IntG ,  );\n      TakeTwo(IntG, { note } );"
	src := cal081Src("", body)
	cal081Check(t, src, cal081Run(t, src, nil, nil),
		cal081MissingWant("TakeTwo( IntG ,  )", ",", "TakeTwo", 2, "B"),
		cal081MissingWant("TakeTwo(IntG, { note } )", ",", "TakeTwo", 2, "B"),
	)
}

func TestCAL081MissingArgOtherObjectProc(t *testing.T) {
	body := "      OtherG.PubTwo(,IntG);\n      OtherG.PubTwo(IntG,);"
	src := cal081Src("", body)
	cal081Check(t, src, cal081Run(t, src, cal081Workspace(t), nil),
		cal081MissingWant("OtherG.PubTwo(,IntG)", ",", "PubTwo", 1, "A"),
		cal081MissingWant("OtherG.PubTwo(IntG,)", ",", "PubTwo", 2, "B"),
	)
}

func TestCAL081MissingArgWrongCountNoDuplicate(t *testing.T) {
	body := "      TakeTwo(,,);\n      TakeInt(,);\n      TakeInt();"
	src := cal081Src("", body)
	cal081Check(t, src, cal081Run(t, src, nil, nil),
		cal081Want{
			key: "rule.cal081.arg-count", needle: "TakeTwo(,,)", span: "TakeTwo(,,)",
			enu: "procedure 'TakeTwo' expects 2 argument(s), got 3",
			rus: "процедура 'TakeTwo' ожидает аргументов: 2, передано: 3",
		},
		cal081Want{
			key: "rule.cal081.arg-count", needle: "TakeInt(,);", span: "TakeInt(,)",
			enu: "procedure 'TakeInt' expects 1 argument(s), got 2",
			rus: "процедура 'TakeInt' ожидает аргументов: 1, передано: 2",
		},
		cal081Want{
			key: "rule.cal081.arg-count", needle: "TakeInt();", span: "TakeInt()",
			enu: "procedure 'TakeInt' expects 1 argument(s), got 0",
			rus: "процедура 'TakeInt' ожидает аргументов: 1, передано: 0",
		},
	)
}

func TestCAL081MissingArgKeepsOtherArgChecks(t *testing.T) {
	body := "      TakeMixed(,123);\n      TakeTwo(,DateG);"
	src := cal081Src(cal081MissingProcs, body)
	cal081Check(t, src, cal081Run(t, src, nil, nil),
		cal081MissingWant("TakeMixed(,123)", ",", "TakeMixed", 1, "A"),
		cal081Want{
			key: "rule.cal081.var-arg-not-assignable", needle: "TakeMixed(,123)", span: "123",
			enu: "argument 2 ('123') of procedure 'TakeMixed' is passed by VAR and must be a variable or field",
			rus: "аргумент 2 ('123') процедуры 'TakeMixed' передаётся по VAR и должен быть переменной или полем",
		},
		cal081MissingWant("TakeTwo(,DateG)", ",", "TakeTwo", 1, "A"),
		cal081Want{
			key: "rule.cal081.arg-type-mismatch", needle: "TakeTwo(,DateG)", span: "DateG",
			enu: "argument 2 ('DateG') of procedure 'TakeTwo' has incompatible type Date (expected Integer)",
			rus: "аргумент 2 ('DateG') процедуры 'TakeTwo' имеет несовместимый тип Date (ожидается Integer)",
		},
	)
}

func TestCAL081MissingArgNestedCallCommas(t *testing.T) {
	body := "      TakeTwo(Pair(IntG,),IntG);\n      TakeTwo(Pair(IntG, IntG),);"
	src := cal081Src(cal081MissingProcs, body)
	cal081Check(t, src, cal081Run(t, src, nil, nil),
		cal081MissingWant("Pair(IntG,),IntG)", ",", "Pair", 2, "B"),
		cal081MissingWant("IntG),)", ",", "TakeTwo", 2, "B"),
	)
}

func TestCAL081ValidCallsNoMissingArgDiag(t *testing.T) {
	body := "      TakeTwo(Pair(IntG, IntG), IntG);\n" +
		"      TakeTwo( IntG , IntG );\n" +
		"      TakeTwo({ note }IntG, IntG);\n" +
		"      NoArgs();\n" +
		"      TakeMixed(IntG, LocalI);"
	cal081NoDiags(t, cal081Run(t, cal081Src(cal081MissingProcs, body), nil, nil))
}

func TestCAL081NilInputs(t *testing.T) {
	obj, err := objectfile.Parse([]byte(cal081Src("", "      TakeInt(1, 2);")))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if got := runCallSignatureCheck(nil, obj, nil, nil); got != nil {
		t.Fatalf("nil model: got %+v, want nil", got)
	}
	model := semantic.Bind(obj, nil)
	if got := runCallSignatureCheck(model, nil, nil, nil); got != nil {
		t.Fatalf("nil obj: got %+v, want nil", got)
	}
}
