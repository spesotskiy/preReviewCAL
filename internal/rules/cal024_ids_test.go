package rules

import (
	"strconv"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/objectfile"
)

const cal024Globals = `    VAR
      RecRef@1000 : RecordRef;
      Helper@1001 : Codeunit 80;
      Cust@1002 : Record 18;

`

func cal024Object(stmts string) string {
	return "OBJECT Codeunit 50241 CAL024 Fixture\n" +
		"{\n  OBJECT-PROPERTIES\n  {\n    Date=01.12.26;\n  }\n  PROPERTIES\n  {\n  }\n  CODE\n  {\n" +
		cal024Globals +
		"    PROCEDURE Check@1(x@1000 : Integer);\n    BEGIN\n      " + stmts + "\n    END;\n\n" +
		"    BEGIN\n    END.\n  }\n}\n"
}

func cal024Stub(objectType string, id int, name string) string {
	return "OBJECT " + objectType + " " + strconv.Itoa(id) + " " + name + "\n" +
		"{\n  OBJECT-PROPERTIES\n  {\n    Date=01.12.26;\n  }\n  PROPERTIES\n  {\n  }\n  CODE\n  {\n    BEGIN\n    END.\n  }\n}\n"
}

// cal024Workspace registers the objects the positive fixtures resolve against.
func cal024Workspace(t *testing.T) *objectfile.WorkspaceIndex {
	t.Helper()
	ws := objectfile.NewWorkspaceIndex("", config.Default().FileNaming)
	stubs := []struct {
		objectType, name string
		id               int
	}{
		{"Codeunit", "Sales-Post", 80},
		{"Table", "Customer", 18},
		{"Table", "Sales Header", 36},
		{"Page", "Customer Card", 21},
		{"Report", "Sales Report", 206},
		{"XMLport", "Export Data", 5010},
	}
	for _, s := range stubs {
		obj, err := objectfile.Parse([]byte(cal024Stub(s.objectType, s.id, s.name)))
		if err != nil {
			t.Fatalf("parse stub %s %d: %v", s.objectType, s.id, err)
		}
		ws.RegisterObject(obj)
	}
	return ws
}

// cal024Fix runs fixObjectIDs over every analysed body of src and returns the
// rewritten source, the diagnostics and the number of SpanEdits.
func cal024Fix(t *testing.T, src string, ws *objectfile.WorkspaceIndex, fix bool) (string, []Diagnostic, int) {
	t.Helper()
	obj, err := objectfile.Parse([]byte(src))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	cache := analyzeRecordBodies(obj, ws, diffscope.FullFileScope())
	var edits []objectfile.SpanEdit
	var diags []Diagnostic
	for i := range cache {
		e, d := fixObjectIDs(&cache[i], fix)
		edits = append(edits, e...)
		diags = append(diags, d...)
	}
	return string(obj.ApplyEdits(edits)), diags, len(edits)
}

type cal024Case struct {
	name, in, out string
	fixedMsg      string
	checkMsg      string
}

var cal024Positive = []cal024Case{
	{
		name:     "codeunit run literal",
		in:       `CODEUNIT.RUN(80, Cust);`,
		out:      `CODEUNIT.RUN(CODEUNIT::"Sales-Post", Cust);`,
		fixedMsg: `numeric object ID 80 in CODEUNIT.RUN() replaced by CODEUNIT::"Sales-Post" (LC0012)`,
		checkMsg: `numeric object ID 80 in CODEUNIT.RUN() should be replaced by CODEUNIT::"Sales-Post" (LC0012)`,
	},
	{
		name:     "page runmodal",
		in:       `PAGE.RUNMODAL(21);`,
		out:      `PAGE.RUNMODAL(PAGE::"Customer Card");`,
		fixedMsg: `numeric object ID 21 in PAGE.RUNMODAL() replaced by PAGE::"Customer Card" (LC0012)`,
		checkMsg: `numeric object ID 21 in PAGE.RUNMODAL() should be replaced by PAGE::"Customer Card" (LC0012)`,
	},
	{
		name:     "report run",
		in:       `REPORT.RUN(206);`,
		out:      `REPORT.RUN(REPORT::"Sales Report");`,
		fixedMsg: `numeric object ID 206 in REPORT.RUN() replaced by REPORT::"Sales Report" (LC0012)`,
		checkMsg: `numeric object ID 206 in REPORT.RUN() should be replaced by REPORT::"Sales Report" (LC0012)`,
	},
	{
		name:     "xmlport run",
		in:       `XMLPORT.RUN(5010);`,
		out:      `XMLPORT.RUN(XMLPORT::"Export Data");`,
		fixedMsg: `numeric object ID 5010 in XMLPORT.RUN() replaced by XMLPORT::"Export Data" (LC0012)`,
		checkMsg: `numeric object ID 5010 in XMLPORT.RUN() should be replaced by XMLPORT::"Export Data" (LC0012)`,
	},
	{
		name:     "recordref open table bare name",
		in:       `RecRef.OPEN(18);`,
		out:      `RecRef.OPEN(DATABASE::Customer);`,
		fixedMsg: `numeric object ID 18 in RecRef.OPEN() replaced by DATABASE::Customer (LC0012)`,
		checkMsg: `numeric object ID 18 in RecRef.OPEN() should be replaced by DATABASE::Customer (LC0012)`,
	},
	{
		name:     "recordref open table quoted name",
		in:       `RecRef.OPEN(36, TRUE);`,
		out:      `RecRef.OPEN(DATABASE::"Sales Header", TRUE);`,
		fixedMsg: `numeric object ID 36 in RecRef.OPEN() replaced by DATABASE::"Sales Header" (LC0012)`,
		checkMsg: `numeric object ID 36 in RecRef.OPEN() should be replaced by DATABASE::"Sales Header" (LC0012)`,
	},
}

func TestCAL024ObjectIDFixesExact(t *testing.T) {
	ws := cal024Workspace(t)
	for _, c := range cal024Positive {
		t.Run(c.name, func(t *testing.T) {
			src := cal024Object(c.in)
			want := cal024Object(c.out)
			line := mustLineOf(t, src, c.in)

			got, diags, edits := cal024Fix(t, src, ws, true)
			if got != want {
				t.Fatalf("fixed output mismatch\n got: %q\nwant: %q", got, want)
			}
			if edits != 1 || len(diags) != 1 {
				t.Fatalf("want one edit and one diagnostic, got %d edits and %+v", edits, diags)
			}
			d := diags[0]
			if d.Rule != config.RuleObjectID || d.Line != line || !d.Fixed || d.Severity != SeverityInfo {
				t.Fatalf("unexpected fix diagnostic: %+v (want line %d)", d, line)
			}
			if d.MessageKey != i18n.MsgCAL024ObjectIDFixed || d.ProblemKey != i18n.MsgCAL024ObjectID {
				t.Fatalf("keys = %q/%q", d.MessageKey, d.ProblemKey)
			}
			if d.Message != c.fixedMsg {
				t.Fatalf("message\n got: %q\nwant: %q", d.Message, c.fixedMsg)
			}
			if d.ProblemMessage(i18n.LangENU) != c.checkMsg {
				t.Fatalf("problem message\n got: %q\nwant: %q", d.ProblemMessage(i18n.LangENU), c.checkMsg)
			}
		})
	}
}

func TestCAL024CheckModeWarningsOnly(t *testing.T) {
	ws := cal024Workspace(t)
	for _, c := range cal024Positive {
		t.Run(c.name, func(t *testing.T) {
			src := cal024Object(c.in)
			got, diags, edits := cal024Fix(t, src, ws, false)
			if got != src || edits != 0 {
				t.Fatalf("check mode must not edit; edits=%d output changed=%v", edits, got != src)
			}
			if len(diags) != 1 {
				t.Fatalf("want one warning, got %+v", diags)
			}
			d := diags[0]
			if d.Rule != config.RuleObjectID || d.Severity != SeverityWarning || d.Fixed || d.Line != mustLineOf(t, src, c.in) {
				t.Fatalf("unexpected check diagnostic: %+v", d)
			}
			if d.MessageKey != i18n.MsgCAL024ObjectID || d.Message != c.checkMsg {
				t.Fatalf("check message %q (key %q), want %q", d.Message, d.MessageKey, c.checkMsg)
			}
			if d.LocalizedMessage(i18n.LangRUS) == d.Message {
				t.Fatalf("RUS message must differ from ENU: %q", d.Message)
			}
		})
	}
}

func TestCAL024RussianCheckMessage(t *testing.T) {
	ws := cal024Workspace(t)
	_, diags, _ := cal024Fix(t, cal024Object(`CODEUNIT.RUN(80, Cust);`), ws, false)
	want := `числовой ID объекта 80 в CODEUNIT.RUN() следует заменить на CODEUNIT::"Sales-Post" (LC0012)`
	if len(diags) != 1 || diags[0].LocalizedMessage(i18n.LangRUS) != want {
		t.Fatalf("RUS message %+v, want %q", diags, want)
	}
}

func TestCAL024MultipleCallsLines(t *testing.T) {
	ws := cal024Workspace(t)
	stmts := "CODEUNIT.RUN(80, Cust);\n      Helper.RUN(80);\n      PAGE.RUNMODAL(21);"
	src := cal024Object(stmts)
	want := cal024Object("CODEUNIT.RUN(CODEUNIT::\"Sales-Post\", Cust);\n      Helper.RUN(80);\n      PAGE.RUNMODAL(PAGE::\"Customer Card\");")

	got, diags, edits := cal024Fix(t, src, ws, true)
	if got != want || edits != 2 {
		t.Fatalf("want two IDs rewritten and the instance call kept; edits=%d\n got: %q\nwant: %q", edits, got, want)
	}
	if len(diags) != 2 {
		t.Fatalf("want two diagnostics, got %+v", diags)
	}
	if diags[0].Line != mustLineOf(t, src, "CODEUNIT.RUN(80") || diags[1].Line != mustLineOf(t, src, "PAGE.RUNMODAL(21") {
		t.Fatalf("diagnostic lines %d/%d", diags[0].Line, diags[1].Line)
	}
}

func TestCAL024SelfReferenceResolvesWithoutWorkspace(t *testing.T) {
	src := cal024Object(`CODEUNIT.RUN(50241);`)
	want := cal024Object(`CODEUNIT.RUN(CODEUNIT::"CAL024 Fixture");`)
	got, diags, edits := cal024Fix(t, src, nil, true)
	if got != want || edits != 1 || len(diags) != 1 {
		t.Fatalf("self reference must resolve from the checked object; edits=%d diags=%+v\n got: %q", edits, diags, got)
	}
	if diags[0].Message != `numeric object ID 50241 in CODEUNIT.RUN() replaced by CODEUNIT::"CAL024 Fixture" (LC0012)` {
		t.Fatalf("message %q", diags[0].Message)
	}
}

var cal024Negative = []struct{ name, stmt string }{
	{"already named reference", `CODEUNIT.RUN(CODEUNIT::"Sales-Post", Cust);`},
	{"arithmetic first argument", `CODEUNIT.RUN(40 + 40, Cust);`},
	{"unresolved object ID", `CODEUNIT.RUN(99999, Cust);`},
	{"zero object ID", `CODEUNIT.RUN(0);`},
	{"decimal first argument", `CODEUNIT.RUN(80.0, Cust);`},
	{"no arguments", `PAGE.RUNMODAL();`},
	{"instance codeunit run", `Helper.RUN(80);`},
	{"quoted receiver", `"CODEUNIT".RUN(80);`},
	{"non-run method", `PAGE.SETTABLEVIEW(21);`},
	{"open on record variable", `Cust.OPEN(18);`},
	{"member call on builtin", `Cust.PAGE.RUNMODAL(21);`},
}

func TestCAL024NegativeShapesUntouched(t *testing.T) {
	ws := cal024Workspace(t)
	for _, c := range cal024Negative {
		t.Run(c.name, func(t *testing.T) {
			src := cal024Object(c.stmt)
			for _, fix := range []bool{true, false} {
				got, diags, edits := cal024Fix(t, src, ws, fix)
				if got != src || edits != 0 || len(diags) != 0 {
					t.Fatalf("fix=%v: shape must be left alone; edits=%d diags=%+v", fix, edits, diags)
				}
			}
		})
	}
}

func TestCAL024ShadowedReceiverUntouched(t *testing.T) {
	ws := cal024Workspace(t)
	src := "OBJECT Codeunit 50241 CAL024 Shadow\n" +
		"{\n  OBJECT-PROPERTIES\n  {\n    Date=01.12.26;\n  }\n  PROPERTIES\n  {\n  }\n  CODE\n  {\n" +
		"    VAR\n      Page@1000 : Record 21;\n\n" +
		"    PROCEDURE Check@1();\n    BEGIN\n      Page.RUNMODAL(21);\n    END;\n\n" +
		"    BEGIN\n    END.\n  }\n}\n"
	got, diags, edits := cal024Fix(t, src, ws, true)
	if got != src || edits != 0 || len(diags) != 0 {
		t.Fatalf("a variable named Page shadows the builtin; edits=%d diags=%+v", edits, diags)
	}
}

func TestCAL024DiffScopeOnlyChangedLines(t *testing.T) {
	ws := cal024Workspace(t)
	src := "OBJECT Codeunit 50241 CAL024 Diff\n" +
		"{\n  OBJECT-PROPERTIES\n  {\n    Date=01.12.26;\n  }\n  PROPERTIES\n  {\n  }\n  CODE\n  {\n" +
		"    VAR\n      Cust@1000 : Record 18;\n\n" +
		"    PROCEDURE A@1();\n    BEGIN\n      CODEUNIT.RUN(80, Cust);\n    END;\n\n" +
		"    PROCEDURE B@2();\n    BEGIN\n      CODEUNIT.RUN(80, Cust);\n    END;\n\n" +
		"    BEGIN\n    END.\n  }\n}\n"
	obj, err := objectfile.Parse([]byte(src))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	cache := analyzeRecordBodies(obj, ws, diffscope.FullFileScope())
	if len(cache) != 2 {
		t.Fatalf("want 2 bodies, got %d", len(cache))
	}
	var bLine int
	for _, tok := range cache[1].tokens {
		if tok.IsWord("CODEUNIT") {
			bLine = tok.Line
		}
	}
	cache[0].changedLines = map[int]bool{}
	cache[1].changedLines = map[int]bool{bLine: true}

	var edits []objectfile.SpanEdit
	var diags []Diagnostic
	for i := range cache {
		e, d := fixObjectIDs(&cache[i], true)
		edits = append(edits, e...)
		diags = append(diags, d...)
	}
	got := string(obj.ApplyEdits(edits))
	want := replaceOnce(t, src,
		"PROCEDURE B@2();\n    BEGIN\n      CODEUNIT.RUN(80, Cust);",
		"PROCEDURE B@2();\n    BEGIN\n      CODEUNIT.RUN(CODEUNIT::\"Sales-Post\", Cust);")
	if got != want {
		t.Fatalf("only the changed procedure may be rewritten\n got: %q\nwant: %q", got, want)
	}
	if len(diags) != 1 || diags[0].Line != mustLineOf(t, src, "PROCEDURE B@2();")+2 {
		t.Fatalf("want one diagnostic on B, got %+v", diags)
	}
}

func TestCAL024IdempotentSecondPass(t *testing.T) {
	ws := cal024Workspace(t)
	for _, c := range cal024Positive {
		t.Run(c.name, func(t *testing.T) {
			once, _, _ := cal024Fix(t, cal024Object(c.in), ws, true)
			again, diags, edits := cal024Fix(t, once, ws, true)
			if again != once || edits != 0 || len(diags) != 0 {
				t.Fatalf("second pass must be a no-op; edits=%d diags=%+v", edits, diags)
			}
		})
	}
}

func TestCAL024EmptyObjectNoDiagnostics(t *testing.T) {
	ws := cal024Workspace(t)
	src := "OBJECT Codeunit 50241 CAL024 Empty\n{\n  OBJECT-PROPERTIES\n  {\n    Date=01.12.26;\n  }\n  PROPERTIES\n  {\n  }\n  CODE\n  {\n    BEGIN\n    END.\n  }\n}\n"
	got, diags, edits := cal024Fix(t, src, ws, true)
	if got != src || edits != 0 || len(diags) != 0 {
		t.Fatalf("empty object must produce nothing; edits=%d diags=%+v", edits, diags)
	}
}

func TestCAL024AmbiguousIDAndReservedName(t *testing.T) {
	ws, err := objectfile.PrepareWorkspaceIndex(config.Default().FileNaming, [][]byte{
		[]byte(cal024Stub("Codeunit", 80, "Sales-Post")),
		[]byte(cal024Stub("Codeunit", 80, "Another Object")),
		[]byte(cal024Stub("Page", 21, "BEGIN")),
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	src := cal024Object("CODEUNIT.RUN(80, Cust); PAGE.RUN(21);")
	got, ds, n := cal024Fix(t, src, ws, true)
	want := cal024Object(`CODEUNIT.RUN(80, Cust); PAGE.RUN(PAGE::"BEGIN");`)
	if got != want || n != 1 || len(ds) != 1 || ds[0].Rule != "CAL024" || !ds[0].Fixed {
		t.Fatalf("%s %+v", got, ds)
	}
}

func TestCAL024UnresolvedWith(t *testing.T) {
	src := cal024Object("WITH Cust DO PAGE.RUN(21);")
	if got, ds, n := cal024Fix(t, src, cal024Workspace(t), true); got != src || n != 0 || len(ds) != 0 {
		t.Fatalf("%s %+v", got, ds)
	}
}
