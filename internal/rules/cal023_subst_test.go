package rules

import (
	"strings"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/objectfile"
)

const cal023Globals = `    VAR
      ErrTxt@1000 : TextConst 'ENU=Customer %1 not found;RUS=Клиент %1 не найден';
      QstTxt@1001 : TextConst 'ENU=Delete %1 and %2?;RUS=Удалить %1 и %2?';
      BadTxt@1002 : TextConst 'ENU=Only %1;RUS=Без подстановки';
      RusBadTxt@1003 : TextConst 'ENU=Only %1;RUS=Только %2';
      Text016@1004 : TextConst '@@@={Locked};ENU=%1\\ %2 %3 %4;RUS=%1\\ %2 %3 %4';

`

func cal023Object(stmts string) string {
	return "OBJECT Codeunit 50231 CAL023 Fixture\n" +
		"{\n  OBJECT-PROPERTIES\n  {\n    Date=01.12.26;\n  }\n  PROPERTIES\n  {\n  }\n  CODE\n  {\n" +
		cal023Globals +
		"    PROCEDURE Check@1(x@1000 : Integer);\n    BEGIN\n      " + stmts + "\n    END;\n\n" +
		"    BEGIN\n    END.\n  }\n}\n"
}

// cal023Fix runs fixStrSubstNo over every analysed body of src and returns the
// rewritten source, the diagnostics and the number of SpanEdits.
func cal023Fix(t *testing.T, src string, fix bool) (string, []Diagnostic, int) {
	t.Helper()
	obj, err := objectfile.Parse([]byte(src))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	cache := analyzeRecordBodies(obj, nil, diffscope.FullFileScope())
	var edits []objectfile.SpanEdit
	var diags []Diagnostic
	for i := range cache {
		e, d := fixStrSubstNo(&cache[i], fix)
		edits = append(edits, e...)
		diags = append(diags, d...)
	}
	return string(obj.ApplyEdits(edits)), diags, len(edits)
}

type cal023Case struct {
	name, in, out string
	key, fixedKey string
	args          []any
}

var cal023Positive = []cal023Case{
	{
		name: "error literal",
		in:   `ERROR(STRSUBSTNO('Value %1 is bad', x));`,
		out:  `ERROR('Value %1 is bad', x);`,
		key:  i18n.MsgCAL023StrSubstNoBuiltin, fixedKey: i18n.MsgCAL023StrSubstNoBuiltinFixed,
		args: []any{"ERROR", "'Value %1 is bad'"},
	},
	{
		name: "error textconst",
		in:   `ERROR(STRSUBSTNO(ErrTxt, x));`,
		out:  `ERROR(ErrTxt, x);`,
		key:  i18n.MsgCAL023StrSubstNoBuiltin, fixedKey: i18n.MsgCAL023StrSubstNoBuiltinFixed,
		args: []any{"ERROR", "ErrTxt"},
	},
	{
		name: "message two values",
		in:   `MESSAGE(STRSUBSTNO(QstTxt, x, 2));`,
		out:  `MESSAGE(QstTxt, x, 2);`,
		key:  i18n.MsgCAL023StrSubstNoBuiltin, fixedKey: i18n.MsgCAL023StrSubstNoBuiltinFixed,
		args: []any{"MESSAGE", "QstTxt"},
	},
	{
		name: "confirm false default",
		in:   `IF CONFIRM(STRSUBSTNO(QstTxt, x, 2), FALSE) THEN EXIT;`,
		out:  `IF CONFIRM(QstTxt, FALSE, x, 2) THEN EXIT;`,
		key:  i18n.MsgCAL023StrSubstNoConfirm, fixedKey: i18n.MsgCAL023StrSubstNoConfirmFixed,
		args: []any{"QstTxt", "FALSE"},
	},
	{
		name: "confirm true literal default",
		in:   `CONFIRM(STRSUBSTNO('Go %1?', x), TRUE);`,
		out:  `CONFIRM('Go %1?', TRUE, x);`,
		key:  i18n.MsgCAL023StrSubstNoConfirm, fixedKey: i18n.MsgCAL023StrSubstNoConfirmFixed,
		args: []any{"'Go %1?'", "TRUE"},
	},
	{
		name: "error keeps inner spacing",
		in:   `ERROR(STRSUBSTNO( 'A %1 %1', x ));`,
		out:  `ERROR( 'A %1 %1', x );`,
		key:  i18n.MsgCAL023StrSubstNoBuiltin, fixedKey: i18n.MsgCAL023StrSubstNoBuiltinFixed,
		args: []any{"ERROR", "'A %1 %1'"},
	},
}

var cal023Negative = []struct{ name, stmt string }{
	{"placeholder gap", `ERROR(STRSUBSTNO('Value %1 and %2', x));`},
	{"hash in format", `ERROR(STRSUBSTNO('Value #1 %1', x));`},
	{"textconst language without placeholder", `ERROR(STRSUBSTNO(BadTxt, x));`},
	{"textconst other language wrong placeholder", `ERROR(STRSUBSTNO(RusBadTxt, x));`},
	{"comment inside call", `ERROR(STRSUBSTNO('Value %1', x { note }));`},
	{"confirm non-literal default", `CONFIRM(STRSUBSTNO(QstTxt, x, 2), Flag);`},
	{"extra argument on builtin", `ERROR(STRSUBSTNO('Value %1', x), y);`},
	{"concatenated format", `ERROR(STRSUBSTNO('Value %1', x) + 'z');`},
	{"member call not builtin", `Helper.ERROR(STRSUBSTNO('Value %1', x));`},
	{"no value arguments", `ERROR(STRSUBSTNO('Plain text'));`},
	{"undeclared format variable", `ERROR(STRSUBSTNO(TxtL, x));`},
}

func TestCAL023StrSubstNoFixesExact(t *testing.T) {
	for _, c := range cal023Positive {
		t.Run(c.name, func(t *testing.T) {
			src := cal023Object(c.in)
			want := cal023Object(c.out)
			line := mustLineOf(t, src, c.in)

			got, diags, edits := cal023Fix(t, src, true)
			if got != want {
				t.Fatalf("fixed output mismatch\n got: %q\nwant: %q", got, want)
			}
			if edits == 0 || len(diags) != 1 {
				t.Fatalf("want edits and one diagnostic, got %d edits and %+v", edits, diags)
			}
			d := diags[0]
			if d.Rule != config.RuleStrSubstNo || d.Line != line || !d.Fixed || d.Severity != SeverityInfo {
				t.Fatalf("unexpected fix diagnostic: %+v (want line %d)", d, line)
			}
			if d.MessageKey != c.fixedKey || d.ProblemKey != c.key {
				t.Fatalf("keys = %q/%q, want %q/%q", d.MessageKey, d.ProblemKey, c.fixedKey, c.key)
			}
			if d.Message != i18n.FormatENU(c.fixedKey, c.args...) {
				t.Fatalf("message %q, want %q", d.Message, i18n.FormatENU(c.fixedKey, c.args...))
			}
			if d.ProblemMessage(i18n.LangENU) != i18n.FormatProblemENU(c.key, c.args...) {
				t.Fatalf("problem message %q", d.ProblemMessage(i18n.LangENU))
			}
		})
	}
}

func TestCAL023CheckModeWarningsOnly(t *testing.T) {
	for _, c := range cal023Positive {
		t.Run(c.name, func(t *testing.T) {
			src := cal023Object(c.in)
			got, diags, edits := cal023Fix(t, src, false)
			if got != src || edits != 0 {
				t.Fatalf("check mode must not edit; edits=%d output changed=%v", edits, got != src)
			}
			if len(diags) != 1 {
				t.Fatalf("want one warning, got %+v", diags)
			}
			d := diags[0]
			if d.Rule != config.RuleStrSubstNo || d.Severity != SeverityWarning || d.Fixed || d.Line != mustLineOf(t, src, c.in) {
				t.Fatalf("unexpected check diagnostic: %+v", d)
			}
			if d.MessageKey != c.key || d.Message != i18n.FormatENU(c.key, c.args...) {
				t.Fatalf("check message %q (key %q), want key %q", d.Message, d.MessageKey, c.key)
			}
			if d.LocalizedMessage(i18n.LangRUS) == d.Message {
				t.Fatalf("RUS message must differ from ENU: %q", d.Message)
			}
		})
	}
}

func TestCAL023RussianCheckMessage(t *testing.T) {
	_, diags, _ := cal023Fix(t, cal023Object(`ERROR(STRSUBSTNO(ErrTxt, x));`), false)
	want := `STRSUBSTNO избыточен в ERROR(STRSUBSTNO(ErrTxt, ...)): передайте текст формата и его аргументы напрямую (AA0231)`
	if len(diags) != 1 || diags[0].LocalizedMessage(i18n.LangRUS) != want {
		t.Fatalf("RUS message %+v, want %q", diags, want)
	}
}

func TestCAL023IdempotentSecondPass(t *testing.T) {
	for _, c := range cal023Positive {
		t.Run(c.name, func(t *testing.T) {
			once, _, _ := cal023Fix(t, cal023Object(c.in), true)
			again, diags, edits := cal023Fix(t, once, true)
			if again != once || edits != 0 || len(diags) != 0 {
				t.Fatalf("second pass must be a no-op; edits=%d diags=%+v", edits, diags)
			}
		})
	}
}

func TestCAL023DiffScopeOnlyChangedLines(t *testing.T) {
	src := "OBJECT Codeunit 50231 CAL023 Diff\n" +
		"{\n  OBJECT-PROPERTIES\n  {\n    Date=01.12.26;\n  }\n  PROPERTIES\n  {\n  }\n  CODE\n  {\n" +
		"    PROCEDURE A@1();\n    BEGIN\n      ERROR(STRSUBSTNO('A %1', x));\n    END;\n\n" +
		"    PROCEDURE B@2();\n    BEGIN\n      ERROR(STRSUBSTNO('B %1', x));\n    END;\n\n" +
		"    BEGIN\n    END.\n  }\n}\n"
	obj, err := objectfile.Parse([]byte(src))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	cache := analyzeRecordBodies(obj, nil, diffscope.FullFileScope())
	if len(cache) != 2 {
		t.Fatalf("want 2 bodies, got %d", len(cache))
	}
	var bLine int
	for _, tok := range cache[1].tokens {
		if tok.IsWord("ERROR") {
			bLine = tok.Line
		}
	}
	cache[0].changedLines = map[int]bool{}
	cache[1].changedLines = map[int]bool{bLine: true}

	var edits []objectfile.SpanEdit
	var diags []Diagnostic
	for i := range cache {
		e, d := fixStrSubstNo(&cache[i], true)
		edits = append(edits, e...)
		diags = append(diags, d...)
	}
	got := string(obj.ApplyEdits(edits))
	want := src
	want = replaceOnce(t, want, "ERROR(STRSUBSTNO('B %1', x));", "ERROR('B %1', x);")
	if got != want {
		t.Fatalf("only the changed procedure may be rewritten\n got: %q\nwant: %q", got, want)
	}
	if len(diags) != 1 || diags[0].Line != mustLineOf(t, src, "STRSUBSTNO('B %1'") {
		t.Fatalf("want one diagnostic on B, got %+v", diags)
	}
}

func TestCAL023NegativeShapesUntouched(t *testing.T) {
	for _, c := range cal023Negative {
		t.Run(c.name, func(t *testing.T) {
			src := cal023Object(c.stmt)
			for _, fix := range []bool{true, false} {
				got, diags, edits := cal023Fix(t, src, fix)
				if got != src || edits != 0 || len(diags) != 0 {
					t.Fatalf("fix=%v: shape must be left alone; edits=%d diags=%+v", fix, edits, diags)
				}
			}
		})
	}
}

func TestCAL023ShadowedBuiltinUntouched(t *testing.T) {
	src := "OBJECT Codeunit 50231 CAL023 Shadow\n" +
		"{\n  OBJECT-PROPERTIES\n  {\n    Date=01.12.26;\n  }\n  PROPERTIES\n  {\n  }\n  CODE\n  {\n" +
		"    PROCEDURE Message@2(Txt@1000 : Text);\n    BEGIN\n    END;\n\n" +
		"    PROCEDURE Check@1(x@1000 : Integer);\n    BEGIN\n      MESSAGE(STRSUBSTNO('Value %1', x));\n    END;\n\n" +
		"    BEGIN\n    END.\n  }\n}\n"
	got, diags, edits := cal023Fix(t, src, true)
	if got != src || edits != 0 || len(diags) != 0 {
		t.Fatalf("a procedure named Message shadows the builtin; edits=%d diags=%+v", edits, diags)
	}
}

func TestCAL023NoBodiesNoDiagnostics(t *testing.T) {
	src := "OBJECT Codeunit 50231 CAL023 Empty\n{\n  OBJECT-PROPERTIES\n  {\n    Date=01.12.26;\n  }\n  PROPERTIES\n  {\n  }\n  CODE\n  {\n    BEGIN\n    END.\n  }\n}\n"
	got, diags, edits := cal023Fix(t, src, true)
	if got != src || edits != 0 || len(diags) != 0 {
		t.Fatalf("empty object must produce nothing; edits=%d diags=%+v", edits, diags)
	}
}

func replaceOnce(t *testing.T, s, old, new string) string {
	t.Helper()
	if n := strings.Count(s, old); n != 1 {
		t.Fatalf("expected exactly one %q, found %d", old, n)
	}
	return strings.Replace(s, old, new, 1)
}

func TestCAL023MultilineFormattingAndQuickFix(t *testing.T) {
	cases := []struct {
		name string
		in   string
		out  string
	}{
		{
			name: "c8 error strsubstno own line",
			in: "ERROR(\n" +
				"        STRSUBSTNO(\n" +
				"          Text016,\n" +
				"          MessageLine,\n" +
				"          Text017,\n" +
				"          STRSUBSTNO(Text018,AccSchedLine.\"Row No.\",AccSchedLine.\"Line No.\",AccSchedLine.Totaling),\n" +
				"          STRSUBSTNO(Text019,ColumnLayout.\"Column No.\",ColumnLayout.\"Line No.\",ColumnLayout.Formula)));",
			out: "ERROR(\n" +
				"        Text016,\n" +
				"        MessageLine,\n" +
				"        Text017,\n" +
				"        STRSUBSTNO(Text018,AccSchedLine.\"Row No.\",AccSchedLine.\"Line No.\",AccSchedLine.Totaling),\n" +
				"        STRSUBSTNO(Text019,ColumnLayout.\"Column No.\",ColumnLayout.\"Line No.\",ColumnLayout.Formula));",
		},
		{
			name: "error with nested wrapped argument keeps relative indent",
			in: "ERROR(\n" +
				"        STRSUBSTNO(\n" +
				"          QstTxt,\n" +
				"          STRSUBSTNO(\n" +
				"            ErrTxt,\n" +
				"            x),\n" +
				"          y));",
			out: "ERROR(\n" +
				"        QstTxt,\n" +
				"        STRSUBSTNO(\n" +
				"          ErrTxt,\n" +
				"          x),\n" +
				"        y);",
		},
		{
			name: "error strsubstno on same line as outer call",
			in: "ERROR(STRSUBSTNO(\n" +
				"        QstTxt,\n" +
				"        x,\n" +
				"        y));",
			out: "ERROR(\n" +
				"        QstTxt,\n" +
				"        x,\n" +
				"        y);",
		},
		{
			name: "error strsubstno with format on same line dedents continuation",
			in: "ERROR(\n" +
				"        STRSUBSTNO(QstTxt,\n" +
				"          x,\n" +
				"          y));",
			out: "ERROR(\n" +
				"        QstTxt,\n" +
				"        x,\n" +
				"        y);",
		},
		{
			name: "closing paren alone on its own line",
			in: "ERROR(\n" +
				"        STRSUBSTNO(\n" +
				"          QstTxt,\n" +
				"          x,\n" +
				"          y\n" +
				"        )\n" +
				"      );",
			out: "ERROR(\n" +
				"        QstTxt,\n" +
				"        x,\n" +
				"        y\n" +
				"      );",
		},
		{
			name: "closing double paren on its own line aligns with outer call",
			in: "ERROR(\n" +
				"        STRSUBSTNO(\n" +
				"          QstTxt,\n" +
				"          x,\n" +
				"          y\n" +
				"        ));",
			out: "ERROR(\n" +
				"        QstTxt,\n" +
				"        x,\n" +
				"        y\n" +
				"      );",
		},
		{
			name: "multiline confirm reindents moved args",
			in: "IF CONFIRM(\n" +
				"           STRSUBSTNO(\n" +
				"             QstTxt,\n" +
				"             x,\n" +
				"             y),\n" +
				"           FALSE)\n" +
				"      THEN\n" +
				"        EXIT;",
			out: "IF CONFIRM(\n" +
				"           QstTxt,\n" +
				"           FALSE,\n" +
				"           x,\n" +
				"           y)\n" +
				"      THEN\n" +
				"        EXIT;",
		},
		{
			name: "multiline confirm with closing paren on own line",
			in: "IF CONFIRM(\n" +
				"           STRSUBSTNO(\n" +
				"             QstTxt,\n" +
				"             x,\n" +
				"             y\n" +
				"           ),\n" +
				"           FALSE)\n" +
				"      THEN\n" +
				"        EXIT;",
			out: "IF CONFIRM(\n" +
				"           QstTxt,\n" +
				"           FALSE,\n" +
				"           x,\n" +
				"           y)\n" +
				"      THEN\n" +
				"        EXIT;",
		},
	}

	for _, eol := range []struct {
		name string
		sep  string
	}{
		{"LF", "\n"},
		{"CRLF", "\r\n"},
	} {
		for _, tc := range cases {
			t.Run(eol.name+"/"+tc.name, func(t *testing.T) {
				src := strings.ReplaceAll(cal023Object(tc.in), "\n", eol.sep)
				want := strings.ReplaceAll(cal023Object(tc.out), "\n", eol.sep)

				// 1. Direct CLI fix path.
				got, diags, edits := cal023Fix(t, src, true)
				if got != want {
					t.Fatalf("fix output mismatch\n got:\n%s\nwant:\n%s", got, want)
				}
				if edits == 0 || len(diags) != 1 {
					t.Fatalf("want edits and 1 diagnostic, got %d edits and %+v", edits, diags)
				}

				// 2. Second pass is idempotent.
				again, diags2, edits2 := cal023Fix(t, got, true)
				if again != got || edits2 != 0 || len(diags2) != 0 {
					t.Fatalf("second pass must be no-op; edits=%d diags=%+v", edits2, diags2)
				}

				// 3. ModeAnalyze (LSP quick-fix) produces strictly non-overlapping
				// ascending edits that yield the exact same output.
				cfg := onlyRuleConfig(config.RuleStrSubstNo)
				res, err := ProcessWithOptions([]byte(src), cfg, nil, ProcessOptions{Mode: ModeAnalyze})
				if err != nil {
					t.Fatalf("ModeAnalyze: %v", err)
				}
				var fixDiag *Diagnostic
				for i := range res.Diagnostics {
					if res.Diagnostics[i].Rule == config.RuleStrSubstNo {
						fixDiag = &res.Diagnostics[i]
						break
					}
				}
				if fixDiag == nil || len(fixDiag.Fixes) != 1 {
					t.Fatalf("want 1 CAL023 fix in ModeAnalyze, got %+v", res.Diagnostics)
				}
				spanEdits := make([]objectfile.SpanEdit, 0, len(fixDiag.Fixes[0].Edits))
				prevEnd := -1
				for _, ed := range fixDiag.Fixes[0].Edits {
					if ed.Start < prevEnd || ed.End < ed.Start {
						t.Fatalf("edits must be non-overlapping and ascending: %+v", fixDiag.Fixes[0].Edits)
					}
					prevEnd = ed.End
					spanEdits = append(spanEdits, objectfile.SpanEdit{Start: ed.Start, End: ed.End, NewText: ed.NewText})
				}
				obj, err := objectfile.Parse([]byte(src))
				if err != nil {
					t.Fatalf("parse: %v", err)
				}
				if quickGot := string(obj.ApplyEdits(spanEdits)); quickGot != want {
					t.Fatalf("quick-fix output mismatch\n got:\n%s\nwant:\n%s", quickGot, want)
				}
			})
		}
	}
}
