package rules

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/objectfile"
)

const cal025Globals = `    VAR
      CustomerL@1000 : Record 18;
      TargetL@1001 : Record 50250;
      CodeunitL@1002 : Codeunit 80;
      DotNetL@1003 : DotNet StringBuilder;
      RefL@1004 : RecordRef;
      TxtL@1005 : Text[250];
      RequiredErr@1006 : TextConst 'ENU=Field %1 is required;RUS=Поле %1 обязательно';
      InfoMsg@1007 : TextConst 'ENU=Table %1;RUS=Таблица %1';
      Qst@1008 : TextConst 'ENU=Continue %1?;RUS=Продолжить %1?';

`

func cal025Codeunit(stmts string) string {
	return "OBJECT Codeunit 50251 CAL025 Fixture\n" +
		"{\n  OBJECT-PROPERTIES\n  {\n    Date=01.12.26;\n  }\n  PROPERTIES\n  {\n  }\n  CODE\n  {\n" +
		cal025Globals +
		"    PROCEDURE Check@1(Name@1000 : Text[50]);\n    BEGIN\n      " + stmts + "\n    END;\n\n" +
		"    BEGIN\n    END.\n  }\n}\n"
}

// cal025Table builds a Table 50250 whose Check procedure runs stmts. extra is
// inserted as additional CODE members before the trailing BEGIN/END.
func cal025Table(stmts, extra string) string {
	return "OBJECT Table 50250 CAL025 Table\n" +
		"{\n  OBJECT-PROPERTIES\n  {\n    Date=01.12.26;\n  }\n  PROPERTIES\n  {\n  }\n" +
		"  FIELDS\n  {\n    { 1   ;   ;No                  ;Code20         }\n    { 2   ;   ;Name                ;Text50         }\n  }\n" +
		"  KEYS\n  {\n    {    ;No                                      ;Clustered=Yes }\n  }\n" +
		"  CODE\n  {\n" + cal025Globals +
		"    PROCEDURE Check@1(Name@1000 : Text[50]);\n    BEGIN\n      " + stmts + "\n    END;\n\n" +
		extra +
		"    BEGIN\n    END.\n  }\n}\n"
}

// cal025TargetTable is a workspace table 50250 that declares public FieldName
// and TableName procedures.
const cal025TargetTable = `OBJECT Table 50250 CAL025 Target
{
  OBJECT-PROPERTIES
  {
    Date=01.12.26;
  }
  PROPERTIES
  {
  }
  FIELDS
  {
    { 1   ;   ;No                  ;Code20         }
  }
  KEYS
  {
    {    ;No                                      ;Clustered=Yes }
  }
  CODE
  {
    PROCEDURE FieldName@1(Field@1000 : Text[30]);
    BEGIN
    END;

    PROCEDURE TableName@2();
    BEGIN
    END;

    BEGIN
    END.
  }
}
`

func cal025Workspace(t *testing.T) *objectfile.WorkspaceIndex {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "t50250 - CAL025 Target.txt"), []byte(cal025TargetTable), 0o644); err != nil {
		t.Fatal(err)
	}
	return objectfile.NewWorkspaceIndex(dir, config.Default().FileNaming)
}

// cal025Fix runs fixMessageCaptions over every analysed body of src and returns
// the rewritten source, the diagnostics and the number of SpanEdits.
func cal025Fix(t *testing.T, src string, fix bool, ws *objectfile.WorkspaceIndex) (string, []Diagnostic, int) {
	t.Helper()
	obj, err := objectfile.Parse([]byte(src))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	cache := analyzeRecordBodies(obj, ws, diffscope.FullFileScope())
	var edits []objectfile.SpanEdit
	var diags []Diagnostic
	for i := range cache {
		e, d := fixMessageCaptions(&cache[i], fix)
		edits = append(edits, e...)
		diags = append(diags, d...)
	}
	return string(obj.ApplyEdits(edits)), diags, len(edits)
}

type cal025Case struct {
	name, in, out string
	table         bool
	method        string
	key, fixedKey string
	label         string
}

func cal025Source(c cal025Case, in string) string {
	if c.table {
		return cal025Table(in, "")
	}
	return cal025Codeunit(in)
}

var cal025Positive = []cal025Case{
	{
		name: "error field name", method: "FIELDNAME",
		in:  `ERROR(RequiredErr, CustomerL.FIELDNAME(Name));`,
		out: `ERROR(RequiredErr, CustomerL.FIELDCAPTION(Name));`,
		key: i18n.MsgCAL025FieldName, fixedKey: i18n.MsgCAL025FieldNameFixed,
		label: "CustomerL.FIELDNAME()",
	},
	{
		name: "message table name with parens", method: "TABLENAME",
		in:  `MESSAGE(InfoMsg, CustomerL.TABLENAME());`,
		out: `MESSAGE(InfoMsg, CustomerL.TABLECAPTION());`,
		key: i18n.MsgCAL025TableName, fixedKey: i18n.MsgCAL025TableNameFixed,
		label: "CustomerL.TABLENAME()",
	},
	{
		name: "message table name without parens", method: "TABLENAME",
		in:  `MESSAGE(InfoMsg, CustomerL.TABLENAME);`,
		out: `MESSAGE(InfoMsg, CustomerL.TABLECAPTION);`,
		key: i18n.MsgCAL025TableName, fixedKey: i18n.MsgCAL025TableNameFixed,
		label: "CustomerL.TABLENAME()",
	},
	{
		name: "quoted field argument", method: "FIELDNAME",
		in:  `ERROR(RequiredErr, CustomerL.FIELDNAME("Search Name"));`,
		out: `ERROR(RequiredErr, CustomerL.FIELDCAPTION("Search Name"));`,
		key: i18n.MsgCAL025FieldName, fixedKey: i18n.MsgCAL025FieldNameFixed,
		label: "CustomerL.FIELDNAME()",
	},
	{
		name: "spacing and receiver kept", method: "FIELDNAME",
		in:  `ERROR( RequiredErr , CustomerL . FIELDNAME ( Name ) );`,
		out: `ERROR( RequiredErr , CustomerL . FIELDCAPTION ( Name ) );`,
		key: i18n.MsgCAL025FieldName, fixedKey: i18n.MsgCAL025FieldNameFixed,
		label: "CustomerL.FIELDNAME()",
	},
	{
		name: "confirm value argument keeps default", method: "FIELDNAME",
		in:  `IF CONFIRM(Qst, FALSE, CustomerL.FIELDNAME("No.")) THEN EXIT;`,
		out: `IF CONFIRM(Qst, FALSE, CustomerL.FIELDCAPTION("No.")) THEN EXIT;`,
		key: i18n.MsgCAL025FieldName, fixedKey: i18n.MsgCAL025FieldNameFixed,
		label: "CustomerL.FIELDNAME()",
	},
	{
		name: "confirm table name value", method: "TABLENAME",
		in:  `IF CONFIRM(Qst, TRUE, CustomerL.TABLENAME()) THEN EXIT;`,
		out: `IF CONFIRM(Qst, TRUE, CustomerL.TABLECAPTION()) THEN EXIT;`,
		key: i18n.MsgCAL025TableName, fixedKey: i18n.MsgCAL025TableNameFixed,
		label: "CustomerL.TABLENAME()",
	},
	{
		name: "table implicit rec field", table: true, method: "FIELDNAME",
		in:  `ERROR(RequiredErr, FIELDNAME(Name));`,
		out: `ERROR(RequiredErr, FIELDCAPTION(Name));`,
		key: i18n.MsgCAL025FieldName, fixedKey: i18n.MsgCAL025FieldNameFixed,
		label: "FIELDNAME()",
	},
	{
		name: "table explicit rec table name", table: true, method: "TABLENAME",
		in:  `MESSAGE(InfoMsg, Rec.TABLENAME());`,
		out: `MESSAGE(InfoMsg, Rec.TABLECAPTION());`,
		key: i18n.MsgCAL025TableName, fixedKey: i18n.MsgCAL025TableNameFixed,
		label: "Rec.TABLENAME()",
	},
	{
		name: "table implicit table name", table: true, method: "TABLENAME",
		in:  `MESSAGE(InfoMsg, TABLENAME);`,
		out: `MESSAGE(InfoMsg, TABLECAPTION);`,
		key: i18n.MsgCAL025TableName, fixedKey: i18n.MsgCAL025TableNameFixed,
		label: "TABLENAME()",
	},
	{
		name: "table xrec field", table: true, method: "FIELDNAME",
		in:  `ERROR(RequiredErr, xRec.FIELDNAME(Name));`,
		out: `ERROR(RequiredErr, xRec.FIELDCAPTION(Name));`,
		key: i18n.MsgCAL025FieldName, fixedKey: i18n.MsgCAL025FieldNameFixed,
		label: "xRec.FIELDNAME()",
	},
}

var cal025Negative = []struct {
	name, stmt string
	table      bool
}{
	{name: "confirm format argument", stmt: `IF CONFIRM(CustomerL.FIELDNAME(Name), FALSE) THEN EXIT;`},
	{name: "confirm default table name", stmt: `IF CONFIRM(Qst, CustomerL.TABLENAME()) THEN EXIT;`},
	{name: "confirm default field name", stmt: `IF CONFIRM(Qst, CustomerL.FIELDNAME(Name)) THEN EXIT;`},
	{name: "nested uppercase", stmt: `ERROR(RequiredErr, UPPERCASE(CustomerL.FIELDNAME(Name)));`},
	{name: "nested strsubstno", stmt: `ERROR(RequiredErr, STRSUBSTNO('%1', CustomerL.FIELDNAME(Name)));`},
	{name: "concatenation", stmt: `ERROR(RequiredErr, CustomerL.FIELDNAME(Name) + ' ');`},
	{name: "dialog open", stmt: `Dialog.OPEN('#1###', CustomerL.FIELDNAME(Name));`},
	{name: "strsubstno outside builtin", stmt: `TxtL := STRSUBSTNO('%1', CustomerL.FIELDNAME(Name));`},
	{name: "log helper", stmt: `LogHelper.Write(CustomerL.FIELDNAME(Name));`},
	{name: "assignment", stmt: `TxtL := CustomerL.FIELDNAME(Name);`},
	{name: "codeunit receiver", stmt: `ERROR(RequiredErr, CodeunitL.FIELDNAME(Name));`},
	{name: "dotnet receiver", stmt: `ERROR(RequiredErr, DotNetL.FIELDNAME(Name));`},
	{name: "recordref receiver", stmt: `ERROR(RequiredErr, RefL.TABLENAME());`},
	{name: "unknown receiver", stmt: `ERROR(RequiredErr, UnknownL.FIELDNAME(Name));`},
	{name: "chained receiver", stmt: `ERROR(RequiredErr, CustomerL.Sub.FIELDNAME(Name));`},
	{name: "call result receiver", stmt: `ERROR(RequiredErr, GetRec().FIELDNAME(Name));`},
	{name: "empty field argument", stmt: `ERROR(RequiredErr, CustomerL.FIELDNAME());`},
	{name: "two field arguments", stmt: `ERROR(RequiredErr, CustomerL.FIELDNAME(Name, Name));`},
	{name: "table name with argument", stmt: `MESSAGE(InfoMsg, CustomerL.TABLENAME(Name));`},
	{name: "member error", stmt: `Helper.ERROR(RequiredErr, CustomerL.FIELDNAME(Name));`},
	{name: "unqualified in codeunit", stmt: `ERROR(RequiredErr, FIELDNAME(Name));`},
	{name: "unqualified table name in codeunit", stmt: `MESSAGE(InfoMsg, TABLENAME);`},
	{name: "ambiguous with unqualified", stmt: `WITH CustomerL DO ERROR(RequiredErr, FIELDNAME(Name));`},
	{name: "ambiguous with qualified", stmt: `WITH CustomerL DO ERROR(RequiredErr, CustomerL.FIELDNAME(Name));`},
	{name: "single argument builtin", stmt: `ERROR(CustomerL.FIELDNAME(Name));`},
	{name: "table ambiguous with", table: true, stmt: `WITH Rec DO ERROR(RequiredErr, FIELDNAME(Name));`},
	{name: "table local procedure via rec", table: true, stmt: `ERROR(RequiredErr, Rec.FIELDNAME(Name));`},
	{name: "table local procedure unqualified", table: true, stmt: `MESSAGE(InfoMsg, TABLENAME);`},
}

const cal025LocalProcs = "    LOCAL PROCEDURE FieldName@2(Field@1000 : Text[30]);\n    BEGIN\n    END;\n\n" +
	"    LOCAL PROCEDURE TableName@3();\n    BEGIN\n    END;\n\n"

func TestCAL025FixesExact(t *testing.T) {
	for _, c := range cal025Positive {
		t.Run(c.name, func(t *testing.T) {
			src := cal025Source(c, c.in)
			want := cal025Source(c, c.out)
			line := mustLineOf(t, src, c.in)

			got, diags, edits := cal025Fix(t, src, true, nil)
			if got != want {
				t.Fatalf("fixed output mismatch\n got: %q\nwant: %q", got, want)
			}
			if edits != 1 || len(diags) != 1 {
				t.Fatalf("want one edit and one diagnostic, got %d edits and %+v", edits, diags)
			}
			d := diags[0]
			if d.Rule != config.RuleFieldCaption || d.Line != line || !d.Fixed || d.Severity != SeverityInfo {
				t.Fatalf("unexpected fix diagnostic: %+v (want line %d)", d, line)
			}
			off := strings.Index(src, c.in) + strings.Index(c.in, c.method)
			if d.Start != off || d.End != off+len(c.method) || src[d.Start:d.End] != c.method {
				t.Fatalf("span [%d,%d) = %q, want method token at %d", d.Start, d.End, src[d.Start:d.End], off)
			}
			if d.MessageKey != c.fixedKey || d.ProblemKey != c.key {
				t.Fatalf("keys = %q/%q, want %q/%q", d.MessageKey, d.ProblemKey, c.fixedKey, c.key)
			}
			if d.Message != i18n.FormatENU(c.fixedKey, c.label) {
				t.Fatalf("message %q, want %q", d.Message, i18n.FormatENU(c.fixedKey, c.label))
			}
			if d.ProblemMessage(i18n.LangENU) != i18n.FormatProblemENU(c.key, c.label) {
				t.Fatalf("problem message %q", d.ProblemMessage(i18n.LangENU))
			}
		})
	}
}

func TestCAL025CheckModeWarningsOnly(t *testing.T) {
	for _, c := range cal025Positive {
		t.Run(c.name, func(t *testing.T) {
			src := cal025Source(c, c.in)
			got, diags, edits := cal025Fix(t, src, false, nil)
			if got != src || edits != 0 {
				t.Fatalf("check mode must not edit; edits=%d output changed=%v", edits, got != src)
			}
			if len(diags) != 1 {
				t.Fatalf("want one warning, got %+v", diags)
			}
			d := diags[0]
			off := strings.Index(src, c.in) + strings.Index(c.in, c.method)
			if d.Rule != config.RuleFieldCaption || d.Severity != SeverityWarning || d.Fixed || d.Line != mustLineOf(t, src, c.in) {
				t.Fatalf("unexpected check diagnostic: %+v", d)
			}
			if d.Start != off || d.End != off+len(c.method) {
				t.Fatalf("check span [%d,%d), want method token at %d", d.Start, d.End, off)
			}
			if d.MessageKey != c.key || d.Message != i18n.FormatENU(c.key, c.label) {
				t.Fatalf("check message %q (key %q), want key %q", d.Message, d.MessageKey, c.key)
			}
			if d.LocalizedMessage(i18n.LangRUS) == d.Message {
				t.Fatalf("RUS message must differ from ENU: %q", d.Message)
			}
		})
	}
}

func TestCAL025RussianProblemMessage(t *testing.T) {
	src := cal025Codeunit(`ERROR(RequiredErr, CustomerL.TABLENAME());`)
	_, diags, _ := cal025Fix(t, src, true, nil)
	want := i18n.FormatProblemRUS(i18n.MsgCAL025TableName, "CustomerL.TABLENAME()")
	if len(diags) != 1 || diags[0].ProblemMessage(i18n.LangRUS) != want {
		t.Fatalf("RUS problem %+v, want %q", diags, want)
	}
	if !strings.Contains(want, "TABLECAPTION") {
		t.Fatalf("RUS problem must name the replacement: %q", want)
	}
}

func TestCAL025MultipleValueArguments(t *testing.T) {
	src := cal025Codeunit(`IF CONFIRM(Qst, FALSE, CustomerL.FIELDNAME("No."), CustomerL.TABLENAME()) THEN EXIT;`)
	want := cal025Codeunit(`IF CONFIRM(Qst, FALSE, CustomerL.FIELDCAPTION("No."), CustomerL.TABLECAPTION()) THEN EXIT;`)
	got, diags, edits := cal025Fix(t, src, true, nil)
	if got != want || edits != 2 || len(diags) != 2 {
		t.Fatalf("want both value arguments replaced; edits=%d diags=%d\n got: %q\nwant: %q", edits, len(diags), got, want)
	}
	gotCheck, checkDiags, checkEdits := cal025Fix(t, src, false, nil)
	if gotCheck != src || checkEdits != 0 || len(checkDiags) != 2 {
		t.Fatalf("check mode: edits=%d diags=%d changed=%v", checkEdits, len(checkDiags), gotCheck != src)
	}
}

func TestCAL025EOLPreservedAndIdempotent(t *testing.T) {
	for _, c := range cal025Positive {
		t.Run(c.name, func(t *testing.T) {
			lf := cal025Source(c, c.in)
			for _, eol := range []string{"\n", "\r\n"} {
				src := strings.ReplaceAll(lf, "\n", eol)
				want := strings.ReplaceAll(cal025Source(c, c.out), "\n", eol)
				once, _, _ := cal025Fix(t, src, true, nil)
				if once != want {
					t.Fatalf("eol %q: fixed output mismatch\n got: %q\nwant: %q", eol, once, want)
				}
				if strings.Count(once, "\n") != strings.Count(src, "\n") || strings.Count(once, "\r\n") != strings.Count(src, "\r\n") {
					t.Fatalf("eol %q: line endings were not preserved", eol)
				}
				again, diags, edits := cal025Fix(t, once, true, nil)
				if again != once || edits != 0 || len(diags) != 0 {
					t.Fatalf("eol %q: second pass must be a no-op; edits=%d diags=%+v", eol, edits, diags)
				}
			}
		})
	}
}

func TestCAL025ChainAfterCAL023(t *testing.T) {
	src := cal025Codeunit(`ERROR(STRSUBSTNO(RequiredErr, CustomerL.FIELDNAME(Name)));`)
	afterCAL023, _, _ := cal023Fix(t, src, true)
	if want := cal025Codeunit(`ERROR(RequiredErr, CustomerL.FIELDNAME(Name));`); afterCAL023 != want {
		t.Fatalf("CAL023 output %q, want %q", afterCAL023, want)
	}
	got, diags, _ := cal025Fix(t, afterCAL023, true, nil)
	if want := cal025Codeunit(`ERROR(RequiredErr, CustomerL.FIELDCAPTION(Name));`); got != want || len(diags) != 1 {
		t.Fatalf("CAL023 then CAL025 = %q (diags %d), want %q", got, len(diags), want)
	}
}

func TestCAL025NegativeShapesUntouched(t *testing.T) {
	for _, c := range cal025Negative {
		t.Run(c.name, func(t *testing.T) {
			src := cal025Codeunit(c.stmt)
			if c.table {
				src = cal025Table(c.stmt, cal025LocalProcs)
			}
			for _, fix := range []bool{true, false} {
				got, diags, edits := cal025Fix(t, src, fix, nil)
				if got != src || edits != 0 || len(diags) != 0 {
					t.Fatalf("fix=%v: shape must be left alone; edits=%d diags=%+v", fix, edits, diags)
				}
			}
		})
	}
}

func TestCAL025AnalyzeMatchesFix(t *testing.T) {
	src := cal025Codeunit(`ERROR(RequiredErr, CustomerL.FIELDNAME(Name));` + "\n      " +
		`MESSAGE(InfoMsg, CustomerL.TABLENAME());`)
	obj, err := objectfile.Parse([]byte(src))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	cache := analyzeRecordBodies(obj, nil, diffscope.FullFileScope())

	for i := range cache {
		for _, d := range fixMessageCaptionsAnalyze(&cache[i], false) {
			if d.Fixes != nil || d.Fixed || d.Severity != SeverityWarning {
				t.Fatalf("check analyze diagnostic must carry no fix: %+v", d)
			}
		}
	}

	var textEdits []TextEdit
	var analyzeDiags []Diagnostic
	for i := range cache {
		for _, d := range fixMessageCaptionsAnalyze(&cache[i], true) {
			if len(d.Fixes) != 1 || d.Fixed {
				t.Fatalf("fix analyze diagnostic must carry one proposal, unfixed: %+v", d)
			}
			textEdits = append(textEdits, d.Fixes[0].Edits...)
			analyzeDiags = append(analyzeDiags, d)
		}
	}
	if len(analyzeDiags) != 2 {
		t.Fatalf("want two analyze diagnostics, got %d", len(analyzeDiags))
	}

	var fixEdits []objectfile.SpanEdit
	for i := range cache {
		e, _ := fixMessageCaptions(&cache[i], true)
		fixEdits = append(fixEdits, e...)
	}
	fromModeFix := string(obj.ApplyEdits(fixEdits))
	fromAnalyze := string(ApplyTextEditsBytes([]byte(src), textEdits))
	if fromAnalyze != fromModeFix {
		t.Fatalf("analyze fixes differ from ModeFix\n analyze: %q\n modefix: %q", fromAnalyze, fromModeFix)
	}

	edits, diags := runMessageCaptionsRule(obj, nil, nil, diffscope.FullFileScope(), true)
	if got := string(obj.ApplyEdits(edits)); got != fromModeFix || len(diags) != 2 {
		t.Fatalf("runMessageCaptionsRule mismatch: %d diags, output %q", len(diags), got)
	}
	if none, _ := runMessageCaptionsRule(obj, nil, nil, diffscope.FullFileScope(), false); len(none) != 0 {
		t.Fatalf("autoFix=false must not return edits, got %d", len(none))
	}
}

func TestCAL025DiffScopeModePartialOnlyChangedLines(t *testing.T) {
	base := cal025Codeunit(`ERROR(RequiredErr, CustomerL.FIELDNAME(Name));` + "\n      " +
		`MESSAGE(InfoMsg, CustomerL.TABLENAME());`)
	curr := cal025Codeunit(`ERROR(RequiredErr, CustomerL.FIELDNAME(Name));` + "\n      " +
		`MESSAGE(InfoMsg, CustomerL.TABLENAME());` + "\n      " +
		`ERROR(InfoMsg, CustomerL.FIELDNAME(Name));`)
	fs, err := diffscope.Build([]byte(base), []byte(curr), 1)
	if err != nil {
		t.Fatalf("diffscope.Build: %v", err)
	}
	obj, err := objectfile.Parse([]byte(curr))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	cache := analyzeRecordBodies(obj, nil, fs)
	if len(cache) != 1 || cache[0].changedLines == nil {
		t.Fatalf("want one ModePartial body with changed lines, got %d", len(cache))
	}
	edits, diags := cache.apply(func(b *recordBodyAnalysis) ([]objectfile.SpanEdit, []Diagnostic) {
		return fixMessageCaptions(b, true)
	})
	got := string(obj.ApplyEdits(edits))
	want := strings.Replace(curr, "ERROR(InfoMsg, CustomerL.FIELDNAME(Name));", "ERROR(InfoMsg, CustomerL.FIELDCAPTION(Name));", 1)
	if got != want {
		t.Fatalf("only the changed line may be rewritten\n got: %q\nwant: %q", got, want)
	}
	if len(diags) != 1 || diags[0].Line != mustLineOf(t, curr, "ERROR(InfoMsg, CustomerL.FIELDNAME") {
		t.Fatalf("want one diagnostic on the changed line, got %+v", diags)
	}
}

func TestCAL025ModeSkipNotAnalysed(t *testing.T) {
	src := cal025Codeunit(`ERROR(RequiredErr, CustomerL.FIELDNAME(Name));`)
	obj, err := objectfile.Parse([]byte(src))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	fs, err := diffscope.Build([]byte(src), []byte(src), 1)
	if err != nil {
		t.Fatalf("diffscope.Build: %v", err)
	}
	if cache := analyzeRecordBodies(obj, nil, fs); len(cache) != 0 {
		t.Fatalf("ModeSkip bodies must not be analysed, got %d", len(cache))
	}
	if edits, diags := runMessageCaptionsRule(obj, nil, nil, fs, true); len(edits) != 0 || len(diags) != 0 {
		t.Fatalf("ModeSkip must not produce findings: edits=%d diags=%+v", len(edits), diags)
	}
	if _, diags, _ := cal025Fix(t, src, true, nil); len(diags) != 1 {
		t.Fatalf("control: full scope must report the call, got %+v", diags)
	}
}

func TestCAL025NilSafety(t *testing.T) {
	if edits, diags := fixMessageCaptions(nil, true); edits != nil || diags != nil {
		t.Fatalf("nil body must yield nothing")
	}
	if diags := fixMessageCaptionsAnalyze(nil, true); diags != nil {
		t.Fatalf("nil analyze body must yield nothing")
	}
	if edits, diags := fixMessageCaptions(&recordBodyAnalysis{}, true); edits != nil || diags != nil {
		t.Fatalf("body without object must yield nothing")
	}
	if edits, diags := runMessageCaptionsRule(nil, nil, nil, nil, true); edits != nil || diags != nil {
		t.Fatalf("nil object must yield nothing")
	}
	obj, err := objectfile.Parse([]byte(cal025Codeunit(`ERROR(RequiredErr, CustomerL.FIELDNAME(Name));`)))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if _, diags := runMessageCaptionsRule(obj, nil, nil, nil, false); len(diags) != 1 {
		t.Fatalf("nil diff scope must analyse the full file, got %+v", diags)
	}
}

func TestCAL025UserProcedureOnTargetSchemaSkipped(t *testing.T) {
	src := cal025Codeunit(
		`ERROR(RequiredErr, TargetL.FIELDNAME(Name));` + "\n      " +
			`MESSAGE(InfoMsg, TargetL.TABLENAME());` + "\n      " +
			`MESSAGE(InfoMsg, CustomerL.TABLENAME());`)
	want := cal025Codeunit(
		`ERROR(RequiredErr, TargetL.FIELDNAME(Name));` + "\n      " +
			`MESSAGE(InfoMsg, TargetL.TABLENAME());` + "\n      " +
			`MESSAGE(InfoMsg, CustomerL.TABLECAPTION());`)
	got, diags, edits := cal025Fix(t, src, true, cal025Workspace(t))
	if got != want || edits != 1 || len(diags) != 1 {
		t.Fatalf("user procedures must be kept; edits=%d diags=%+v\n got: %q\nwant: %q", edits, diags, got, want)
	}
	if got, _, _ := cal025Fix(t, src, false, cal025Workspace(t)); got != src {
		t.Fatalf("check mode must not edit")
	}
}

func TestCAL025SelfTableLocalProcedureSkipped(t *testing.T) {
	src := cal025Table(`ERROR(RequiredErr, Rec.FIELDNAME(Name));`, cal025LocalProcs)
	if got, diags, _ := cal025Fix(t, src, true, nil); got != src || len(diags) != 0 {
		t.Fatalf("local procedure FieldName of the own table must be kept; diags=%+v", diags)
	}
	src = cal025Table(`MESSAGE(InfoMsg, Rec.TABLENAME());`, cal025LocalProcs)
	if got, diags, _ := cal025Fix(t, src, true, nil); got != src || len(diags) != 0 {
		t.Fatalf("local procedure TableName of the own table must be kept; diags=%+v", diags)
	}
	plain := cal025Table(`MESSAGE(InfoMsg, Rec.TABLENAME());`, "")
	want := cal025Table(`MESSAGE(InfoMsg, Rec.TABLECAPTION());`, "")
	if got, _, _ := cal025Fix(t, plain, true, nil); got != want {
		t.Fatalf("control without procedure: got %q", got)
	}
}
