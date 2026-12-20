package semantic

import (
	"strings"
	"testing"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/objectfile"
)

func TestCallArgSpans(t *testing.T) {
	cases := []struct {
		name      string
		src       string
		wantArgs  int
		wantParen bool
		wantOK    bool
	}{
		{"bare ident", "EVALUATE + 1", 0, false, true},
		{"zero args", "EVALUATE()", 0, true, true},
		{"two args", "EVALUATE(EvaluatedTime, '12:00:00')", 2, true, true},
		{"nested call and commas", "EVALUATE(EvaluatedTime, STRSUBSTNO('%1:%2:%3.%4', H, M, S, MS))", 2, true, true},
		{"bracket commas", "EVALUATE(Arr[1, 2], Txt, 9)", 3, true, true},
		{"unclosed paren", "EVALUATE(EvaluatedTime, '12:00'", 0, true, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			toks := cal.Lex(tc.src)
			args, hasParens, ok := CallArgSpans(toks, 0)
			if len(args) != tc.wantArgs || hasParens != tc.wantParen || ok != tc.wantOK {
				t.Fatalf("CallArgSpans(%q) = (len=%d, parens=%v, ok=%v), want (%d, %v, %v)",
					tc.src, len(args), hasParens, ok, tc.wantArgs, tc.wantParen, tc.wantOK)
			}
		})
	}
}

func TestTypesCompatibleForParam(t *testing.T) {
	compatible := [][2]Type{
		{{BaseType: "Text"}, {BaseType: "Text"}},
		{{BaseType: "Text"}, {BaseType: "Code"}},
		{{BaseType: "TextConst"}, {BaseType: "Text"}},
		{{BaseType: "Integer"}, {BaseType: "Decimal"}},
		{{BaseType: "Option"}, {BaseType: "Integer"}},
		{{BaseType: "Date"}, {BaseType: "Variant"}},
		{{BaseType: "DotNet"}, {BaseType: "Text"}},
		{{BaseType: "Record", SubtypeID: 18}, {BaseType: "Record", SubtypeID: 18}},
		{{}, {BaseType: "Integer"}},
	}
	for _, pair := range compatible {
		if !TypesCompatibleForParam(pair[0], pair[1]) {
			t.Errorf("TypesCompatibleForParam(%+v, %+v) = false, want true", pair[0], pair[1])
		}
	}

	incompatible := [][2]Type{
		{{BaseType: "Date"}, {BaseType: "Integer"}},
		{{BaseType: "Time"}, {BaseType: "Text"}},
		{{BaseType: "Boolean"}, {BaseType: "Integer"}},
		{{BaseType: "Text"}, {BaseType: "Integer"}},
		{{BaseType: "Record", SubtypeID: 18}, {BaseType: "Record", SubtypeID: 36}},
		{{BaseType: "Record", SubtypeID: 18}, {BaseType: "Text"}},
		{{BaseType: "DateTime"}, {BaseType: "Date"}},
	}
	for _, pair := range incompatible {
		if TypesCompatibleForParam(pair[0], pair[1]) {
			t.Errorf("TypesCompatibleForParam(%+v, %+v) = true, want false", pair[0], pair[1])
		}
	}
}

func TestIsVarArgAssignable(t *testing.T) {
	assignable := []string{"EvaluatedTime", "Rec.Field", `Rec."No."`, "Arr[1]", "Rec.Arr[i].Val"}
	for _, expr := range assignable {
		toks := significantSlice(cal.Lex(expr), 0, len(cal.Lex(expr)))
		if !IsVarArgAssignable(toks) {
			t.Errorf("IsVarArgAssignable(%q) = false, want true", expr)
		}
	}
	notAssignable := []string{"'12:00'", "42", "TRUE", "FALSE", "STRSUBSTNO('%1', X)", "A + B", "NOT Flag", "Status::Open", "(X)"}
	for _, expr := range notAssignable {
		raw := cal.Lex(expr)
		toks := significantSlice(raw, 0, len(raw))
		if IsVarArgAssignable(toks) {
			t.Errorf("IsVarArgAssignable(%q) = true, want false", expr)
		}
	}
}

func TestBindDisambiguatesProcCollidingWithBuiltin(t *testing.T) {
	src := `OBJECT Codeunit 50310 Builtin Proc Collision
{
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE Evaluate@3(VAR Variable@1000 : Variant;String@1001 : Text;Format@1002 : Text;CultureName@1003 : Text) : Boolean;
    BEGIN
      EXIT(TRUE);
    END;

    PROCEDURE Format@4(VAR Num@1000 : Integer;Txt@1001 : Text) : Text;
    BEGIN
      EXIT(Txt);
    END;

    PROCEDURE WorkDate@5(D@1000 : Date) : Date;
    BEGIN
      EXIT(D);
    END;

    LOCAL PROCEDURE Caller@10();
    VAR
      EvaluatedTime@1000 : Time;
      MyVar@1001 : Variant;
      Num@1002 : Integer;
      D@1003 : Date;
      S@1004 : Text;
    BEGIN
      IF NOT EVALUATE(EvaluatedTime, STRSUBSTNO('%1:%2', 12, 0)) THEN
        EXIT;
      IF Evaluate(MyVar, '12:00', '', '') THEN
        EXIT;
      S := FORMAT(123, 'a');
      S := Format(Num, 'a');
      D := WORKDATE;
      D := WorkDate(D);
    END;

    BEGIN
    END.
  }
}
`
	obj, err := objectfile.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	m := Bind(obj, nil)

	refAt := func(needle string) *Reference {
		idx := -1
		for i := 0; i < len(src); i++ {
			if len(src[i:]) >= len(needle) && src[i:i+len(needle)] == needle {
				idx = i
				break
			}
		}
		if idx < 0 {
			t.Fatalf("needle %q not found", needle)
		}
		ref := m.ReferenceAt(idx + 1)
		if ref == nil {
			t.Fatalf("ReferenceAt(%q) = nil", needle)
		}
		return ref
	}

	// 2-arg EVALUATE -> system builtin (not 4-param PROCEDURE Evaluate).
	r := refAt("EVALUATE(EvaluatedTime")
	if !r.Builtin || r.Symbol != nil {
		t.Fatalf("2-arg EVALUATE = (builtin=%v, sym=%+v), want builtin", r.Builtin, r.Symbol)
	}
	if r.Type.BaseType != "Boolean" {
		t.Fatalf("2-arg EVALUATE type = %+v, want Boolean", r.Type)
	}

	// 4-arg Evaluate -> user PROCEDURE Evaluate.
	r = refAt("Evaluate(MyVar")
	if r.Builtin || r.Symbol == nil || r.Symbol.Kind != SymProcedure || r.Symbol.Name != "Evaluate" {
		t.Fatalf("4-arg Evaluate = (builtin=%v, sym=%+v), want PROCEDURE Evaluate", r.Builtin, r.Symbol)
	}

	// 2-arg FORMAT(123, 'a') -> literal 123 cannot bind VAR Num -> system builtin.
	r = refAt("FORMAT(123")
	if !r.Builtin || r.Symbol != nil {
		t.Fatalf("FORMAT(123, 'a') = (builtin=%v, sym=%+v), want builtin", r.Builtin, r.Symbol)
	}

	// 2-arg Format(Num, 'a') -> compatible with PROCEDURE Format.
	r = refAt("Format(Num")
	if r.Builtin || r.Symbol == nil || r.Symbol.Name != "Format" {
		t.Fatalf("Format(Num, 'a') = (builtin=%v, sym=%+v), want PROCEDURE Format", r.Builtin, r.Symbol)
	}

	// Bare WORKDATE -> 0 args != 1 param -> system builtin.
	r = refAt("WORKDATE;")
	if !r.Builtin || r.Symbol != nil {
		t.Fatalf("bare WORKDATE = (builtin=%v, sym=%+v), want builtin", r.Builtin, r.Symbol)
	}

	// 1-arg WorkDate(D) -> user PROCEDURE WorkDate.
	r = refAt("WorkDate(D)")
	if r.Builtin || r.Symbol == nil || r.Symbol.Name != "WorkDate" {
		t.Fatalf("WorkDate(D) = (builtin=%v, sym=%+v), want PROCEDURE WorkDate", r.Builtin, r.Symbol)
	}
}

func TestBuiltinReturnTypesAndBindForNewGlobals(t *testing.T) {
	// Exhaustive builtinReturnType mapping for the new NAV 2017 globals.
	wantTypes := map[string]string{
		"GLOBALLANGUAGE": "Integer", "WINDOWSLANGUAGE": "Integer", "SERVICEINSTANCEID": "Integer",
		"USERSECURITYID": "GUID",
		"VARIANT2DATE":   "Date",
		"VARIANT2TIME":   "Time",
		"ROUNDDATETIME":  "DateTime",
		"TENANTID":       "Text", "CONTEXTURL": "Text", "COMMANDLINE": "Text",
		"OSVERSION": "Text", "GETDEFAULTTABLECONNECTION": "Text", "ENCRYPT": "Text", "DECRYPT": "Text",
		"ISNULL": "Boolean", "ISSERVICETIER": "Boolean", "ISSESSIONACTIVE": "Boolean",
		"CANLOADTYPE": "Boolean", "CREATE": "Boolean", "BINDSUBSCRIPTION": "Boolean",
		"UNBINDSUBSCRIPTION": "Boolean", "HASTABLECONNECTION": "Boolean",
		"ENCRYPTIONENABLED": "Boolean", "ENCRYPTIONKEYEXISTS": "Boolean",
		"GETDOTNETTYPE": "DotNet",
	}
	for name, want := range wantTypes {
		if got := builtinReturnType(name); got.BaseType != want {
			t.Errorf("builtinReturnType(%q) = %+v, want BaseType %q", name, got, want)
		}
		if got := builtinReturnType(strings.ToLower(name)); got.BaseType != want {
			t.Errorf("builtinReturnType(lower(%q)) = %+v, want BaseType %q", name, got, want)
		}
	}

	// Lightweight inference covers both bare zero-arg and call forms.
	inferCases := []struct {
		expr string
		want string
	}{
		{"GLOBALLANGUAGE", "Integer"},
		{"GLOBALLANGUAGE(1033)", "Integer"},
		{"WINDOWSLANGUAGE", "Integer"},
		{"USERSECURITYID", "GUID"},
		{"ISNULL(DotNetVar)", "Boolean"},
		{"ROUNDDATETIME(DTValL, 1000)", "DateTime"},
		{"SERVICEINSTANCEID", "Integer"},
		{"ENCRYPT('a')", "Text"},
	}
	for _, tc := range inferCases {
		raw := cal.Lex(tc.expr)
		toks := significantSlice(raw, 0, len(raw))
		if got := InferSimpleExprType(toks, nil, nil); got.BaseType != tc.want {
			t.Errorf("InferSimpleExprType(%q) = %+v, want BaseType %q", tc.expr, got, tc.want)
		}
	}

	src := `OBJECT Codeunit 50311 New Builtins Test
{
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE DoWork@1();
    VAR
      IntL@1000 : Integer;
      GuidL@1001 : GUID;
      TextL@1002 : Text;
      BoolL@1003 : Boolean;
      DTValL@1004 : DateTime;
      DotNetVar@1005 : Variant;
      GlobalLanguageL@1006 : Integer;
    BEGIN
      IntL := GLOBALLANGUAGE;
      IntL := GLOBALLANGUAGE(1033);
      IntL := WINDOWSLANGUAGE;
      GuidL := USERSECURITYID;
      IntL := SERVICEINSTANCEID;
      BoolL := ISNULL(DotNetVar);
      DTValL := ROUNDDATETIME(DTValL, 1000);
      TextL := ENCRYPT('a');
      GlobalLanguageL := GlobalLanguageL + 1;
    END;

    BEGIN
    END.
  }
}
`
	obj, err := objectfile.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	m := Bind(obj, nil)

	refAt := func(needle string) *Reference {
		idx := strings.Index(src, needle)
		if idx < 0 {
			t.Fatalf("needle %q not found", needle)
		}
		ref := m.ReferenceAt(idx + 1)
		if ref == nil {
			t.Fatalf("ReferenceAt(%q) = nil", needle)
		}
		return ref
	}

	// Bare zero-arg builtins: Builtin=true, Symbol=nil.
	for _, needle := range []string{
		"GLOBALLANGUAGE;", "WINDOWSLANGUAGE;", "USERSECURITYID;", "SERVICEINSTANCEID;",
	} {
		r := refAt(needle)
		if !r.Builtin || r.Symbol != nil {
			t.Errorf("%q = (builtin=%v, sym=%+v), want builtin with nil symbol", needle, r.Builtin, r.Symbol)
		}
	}

	// Call forms: Builtin=true, Symbol=nil, and binder-reported return type.
	callCases := []struct {
		needle string
		want   string
	}{
		{"GLOBALLANGUAGE(1033)", "Integer"},
		{"ISNULL(DotNetVar)", "Boolean"},
		{"ROUNDDATETIME(DTValL", "DateTime"},
		{"ENCRYPT('a')", "Text"},
	}
	for _, tc := range callCases {
		r := refAt(tc.needle)
		if !r.Builtin || r.Symbol != nil {
			t.Errorf("%q = (builtin=%v, sym=%+v), want builtin with nil symbol", tc.needle, r.Builtin, r.Symbol)
		}
		if r.Type.BaseType != tc.want {
			t.Errorf("%q type = %+v, want BaseType %q", tc.needle, r.Type, tc.want)
		}
	}

	// User variable with a similar name must resolve to its symbol, not builtin.
	foundLocal := false
	for _, r := range m.References {
		if r == nil || !strings.EqualFold(r.Name, "GlobalLanguageL") {
			continue
		}
		foundLocal = true
		if r.Builtin {
			t.Errorf("GlobalLanguageL ref = builtin, want user symbol (ref %+v)", r)
		}
		if r.Symbol == nil || r.Symbol.Name != "GlobalLanguageL" {
			t.Errorf("GlobalLanguageL ref symbol = %+v, want GlobalLanguageL", r.Symbol)
		}
		if r.Symbol != nil && r.Type.BaseType != "Integer" {
			t.Errorf("GlobalLanguageL ref type = %+v, want Integer", r.Type)
		}
	}
	if !foundLocal {
		t.Fatal("no GlobalLanguageL references found")
	}
}
