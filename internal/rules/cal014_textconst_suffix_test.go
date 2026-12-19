package rules

import (
	"fmt"
	"strings"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/objectfile"
)

func runTextConstSuffixRule(obj *objectfile.ObjectFile, cfg *config.Config, fs *diffscope.FileScope) ([]objectfile.SpanEdit, []Diagnostic) {
	return runTextConstSuffixRuleMode(obj, cfg, nil, fs, nil, false)
}

func runTextConstSuffixRuleAnalyze(obj *objectfile.ObjectFile, cfg *config.Config, fs *diffscope.FileScope) []Diagnostic {
	_, ds := runTextConstSuffixRuleMode(obj, cfg, nil, fs, nil, true)
	return ds
}

func cal014Cfg(autoFix bool) *config.Config {
	cfg := config.Default()
	v := autoFix
	rc := cfg.Rules[config.RuleTextConstSuffix]
	rc.AutoFix = &v
	cfg.Rules[config.RuleTextConstSuffix] = rc
	return cfg
}

func cal014Codeunit(code string) string {
	return fmt.Sprintf(`OBJECT Codeunit 50160 CAL014 Suffix
{
  OBJECT-PROPERTIES
  {
    Date=19.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
%s    BEGIN
    END.
  }
}
`, code)
}

// cal014Body wraps one procedure with a global Text001 TextConst. locals goes
// into the procedure VAR block, stmts into its BEGIN block.
func cal014Body(locals, stmts string) string {
	proc := "    PROCEDURE Check@1(Qty@1000 : Integer);\n"
	if locals != "" {
		proc += "    VAR\n" + locals
	}
	return "    VAR\n      Text001@1000 : TextConst 'ENU=Value %1;RUS=Value %1';\n\n" +
		proc + "    BEGIN\n" + stmts + "    END;\n\n"
}

func cal014Parse(t *testing.T, src string) *objectfile.ObjectFile {
	t.Helper()
	obj, err := objectfile.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	return obj
}

// cal014Run applies CAL014 once and returns the edited text, the SpanEdits and
// the diagnostics. SpanEdits are validated before applying.
func cal014Run(t *testing.T, src string, autoFix bool, fs *diffscope.FileScope) (string, []objectfile.SpanEdit, []Diagnostic) {
	t.Helper()
	obj := cal014Parse(t, src)
	edits, diags := runTextConstSuffixRule(obj, cal014Cfg(autoFix), fs)
	assertValidSpanEdits(t, obj.Raw, edits)
	return string(obj.ApplyEdits(edits)), edits, diags
}

func cal014Line(src, marker string) int {
	idx := strings.Index(src, marker)
	if idx < 0 {
		panic("cal014Line: marker not found: " + marker)
	}
	return strings.Count(src[:idx], "\n") + 1
}

func cal014WantText(t *testing.T, got, want string) {
	t.Helper()
	if got != want {
		t.Fatalf("output mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", got, want)
	}
}

func cal014WantDiag(t *testing.T, d Diagnostic, sev Severity, line int, fixed bool, key string) {
	t.Helper()
	if d.Rule != config.RuleTextConstSuffix || d.Severity != sev || d.Line != line || d.Fixed != fixed || d.MessageKey != key {
		t.Fatalf("diag = %+v, want rule CAL014 severity %s line %d fixed %t key %s", d, sev, line, fixed, key)
	}
}

// cal014AssertNoop demands identical text and no edits or diagnostics in both modes.
func cal014AssertNoop(t *testing.T, src string, fs *diffscope.FileScope) {
	t.Helper()
	for _, autoFix := range []bool{true, false} {
		got, edits, diags := cal014Run(t, src, autoFix, fs)
		cal014WantText(t, got, src)
		if len(edits) != 0 || len(diags) != 0 {
			t.Fatalf("autoFix=%t: want silence, edits=%+v diags=%+v", autoFix, edits, diags)
		}
	}
}

const cal014ExactIn = `    VAR
      Text001@1000 : TextConst 'ENU=Not found;RUS=Не найдено';
      Text002@1001 : TextConst 'ENU=Continue?;RUS=Продолжить?';

    PROCEDURE Check@1(CustNo@1000 : Code[20]);
    VAR
      CustL@1001 : Record 18;
    BEGIN
      IF NOT CustL.GET(CustNo) THEN
        ERROR(Text001);
      IF CONFIRM(Text002, FALSE) THEN
        CustL.DELETE;
    END;

`

const cal014ExactOut = `    VAR
      Text001Err@1000 : TextConst 'ENU=Not found;RUS=Не найдено';
      Text002Qst@1001 : TextConst 'ENU=Continue?;RUS=Продолжить?';

    PROCEDURE Check@1(CustNo@1000 : Code[20]);
    VAR
      CustL@1001 : Record 18;
    BEGIN
      IF NOT CustL.GET(CustNo) THEN
        ERROR(Text001Err);
      IF CONFIRM(Text002Qst, FALSE) THEN
        CustL.DELETE;
    END;

`

func TestCAL014RenamesByRoleWithExactFixesAndMessages(t *testing.T) {
	src := cal014Codeunit(cal014ExactIn)
	want := cal014Codeunit(cal014ExactOut)
	got, edits, diags := cal014Run(t, src, true, diffscope.FullFileScope())
	cal014WantText(t, got, want)
	if len(edits) != 4 {
		t.Fatalf("want 4 SpanEdits (2 declarations + 2 uses), got %d: %+v", len(edits), edits)
	}
	if len(diags) != 2 {
		t.Fatalf("want 2 diagnostics, got %d: %+v", len(diags), diags)
	}
	d1, d2 := diags[0], diags[1]
	cal014WantDiag(t, d1, SeverityInfo, cal014Line(src, "Text001@1000"), true, i18n.MsgCAL014Renamed)
	cal014WantDiag(t, d2, SeverityInfo, cal014Line(src, "Text002@1001"), true, i18n.MsgCAL014Renamed)
	if span := src[d1.Start:d1.End]; span != "Text001" {
		t.Fatalf("d1 span = %q, want the declaration name Text001", span)
	}
	if span := src[d2.Start:d2.End]; span != "Text002" {
		t.Fatalf("d2 span = %q, want the declaration name Text002", span)
	}
	if want := "TextConst 'Text001' renamed to 'Text001Err' for ERROR text: all references updated"; d1.Message != want {
		t.Errorf("Message = %q, want %q", d1.Message, want)
	}
	if want := "TextConst 'Text002' renamed to 'Text002Qst' for CONFIRM text: all references updated"; d2.Message != want {
		t.Errorf("Message(d2) = %q, want %q", d2.Message, want)
	}
	if want := "TextConst 'Text001' переименован в 'Text001Err' для текста ERROR: все ссылки обновлены"; d1.LocalizedMessage(i18n.LangRUS) != want {
		t.Errorf("LocalizedMessage(rus) = %q, want %q", d1.LocalizedMessage(i18n.LangRUS), want)
	}
	if want := "TextConst 'Text001' is used only as ERROR text and should be renamed to 'Text001Err'"; d1.ProblemMessage(i18n.LangENU) != want {
		t.Errorf("ProblemMessage(enu) = %q, want %q", d1.ProblemMessage(i18n.LangENU), want)
	}
	if want := "TextConst 'Text001' используется только как текст для ERROR и должен быть переименован в 'Text001Err'"; d1.ProblemMessage(i18n.LangRUS) != want {
		t.Errorf("ProblemMessage(rus) = %q, want %q", d1.ProblemMessage(i18n.LangRUS), want)
	}

	again, edits2, diags2 := cal014Run(t, got, true, diffscope.FullFileScope())
	cal014WantText(t, again, got)
	if len(edits2) != 0 || len(diags2) != 0 {
		t.Fatalf("second run must be silent, edits=%+v diags=%+v", edits2, diags2)
	}
}

func TestCAL014WarnsWithoutAutoFixAndWithNilConfig(t *testing.T) {
	src := cal014Codeunit(cal014ExactIn)
	got, edits, diags := cal014Run(t, src, false, diffscope.FullFileScope())
	cal014WantText(t, got, src)
	if len(edits) != 0 {
		t.Fatalf("warning mode must produce 0 edits, got %+v", edits)
	}
	if len(diags) != 2 {
		t.Fatalf("want 2 warnings, got %d: %+v", len(diags), diags)
	}
	cal014WantDiag(t, diags[0], SeverityWarning, cal014Line(src, "Text001@1000"), false, i18n.MsgCAL014SuffixMissing)
	cal014WantDiag(t, diags[1], SeverityWarning, cal014Line(src, "Text002@1001"), false, i18n.MsgCAL014SuffixMissing)
	if d := diags[0]; src[d.Start:d.End] != "Text001" {
		t.Fatalf("warning span = %q, want Text001", src[d.Start:d.End])
	}
	if want := "TextConst 'Text001' is used only as ERROR text and should be renamed to 'Text001Err'"; diags[0].Message != want {
		t.Errorf("Message = %q, want %q", diags[0].Message, want)
	}
	if want := "TextConst 'Text002' используется только как текст для CONFIRM и должен быть переименован в 'Text002Qst'"; diags[1].LocalizedMessage(i18n.LangRUS) != want {
		t.Errorf("LocalizedMessage(rus) = %q, want %q", diags[1].LocalizedMessage(i18n.LangRUS), want)
	}

	obj := cal014Parse(t, src)
	nilEdits, nilDiags := runTextConstSuffixRule(obj, nil, nil)
	if len(nilEdits) != 0 || len(nilDiags) != 2 {
		t.Fatalf("nil config must only warn: edits=%+v diags=%+v", nilEdits, nilDiags)
	}
}

func TestCAL014RoleSuffixByCall(t *testing.T) {
	cases := []struct {
		name, locals, stmts, suffix string
	}{
		{"ERROR", "", "      ERROR(Text001);\n", "Err"},
		{"FIELDERROR text is second argument", "", "      FIELDERROR(Qty, Text001);\n", "Err"},
		{"CONFIRM question", "", "      IF CONFIRM(Text001, FALSE) THEN;\n", "Qst"},
		{"MESSAGE", "", "      MESSAGE(Text001, Qty);\n", "Msg"},
		{"STRMENU", "", "      IF STRMENU(Text001, 1) = 0 THEN;\n", "Msg"},
		{"ERROR wraps STRSUBSTNO", "", "      ERROR(STRSUBSTNO(Text001, Qty));\n", "Err"},
		{"CONFIRM wraps STRSUBSTNO", "", "      IF CONFIRM(STRSUBSTNO(Text001, Qty), FALSE) THEN;\n", "Qst"},
		{"MESSAGE wraps STRSUBSTNO", "", "      MESSAGE(STRSUBSTNO(Text001, Qty));\n", "Msg"},
		{"STRMENU wraps STRSUBSTNO", "", "      IF STRMENU(STRSUBSTNO(Text001, Qty), 1) = 0 THEN;\n", "Msg"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := cal014Codeunit(cal014Body(tc.locals, tc.stmts))
			want := strings.ReplaceAll(src, "Text001", "Text001"+tc.suffix)
			got, edits, diags := cal014Run(t, src, true, diffscope.FullFileScope())
			cal014WantText(t, got, want)
			if n := strings.Count(src, "Text001"); len(edits) != n {
				t.Fatalf("want %d SpanEdits (declaration + uses), got %d", n, len(edits))
			}
			if len(diags) != 1 {
				t.Fatalf("want 1 diagnostic, got %+v", diags)
			}
			cal014WantDiag(t, diags[0], SeverityInfo, cal014Line(src, "Text001@1000"), true, i18n.MsgCAL014Renamed)
		})
	}
}

func TestCAL014NegativesAreSilent(t *testing.T) {
	cases := map[string]string{
		"mixed roles ERROR and MESSAGE": cal014Body("", "      ERROR(Text001);\n      MESSAGE(Text001, Qty);\n"),
		"assigned to a variable": cal014Body("      TxtL@1001 : Text250;\n",
			"      TxtL := Text001;\n"),
		"concatenation in a call": cal014Body("", "      ERROR(Text001 + 'x');\n"),
		"value argument of MESSAGE": cal014Body("",
			"      MESSAGE('Count %1', Text001);\n"),
		"argument of an unknown function": cal014Body("      TxtL@1001 : Text250;\n",
			"      TxtL := FORMAT(Text001);\n"),
		"unknown function wraps the use": cal014Body("", "      ERROR(MyText(Text001));\n"),
		"standalone STRSUBSTNO has no role": cal014Body("      TxtL@1001 : Text250;\n",
			"      TxtL := STRSUBSTNO(Text001, Qty);\n"),
		"standalone STRSUBSTNO may reach ERROR through a variable": cal014Body("      TxtL@1001 : Text250;\n",
			"      TxtL := STRSUBSTNO(Text001, Qty);\n      ERROR(TxtL);\n"),
		"comparison operand": cal014Body("", "      IF Qty = Text001 THEN;\n"),
		"WITH may hide a field": cal014Body("      CustL@1002 : Record 18;\n",
			"      WITH CustL DO\n        ERROR(Text001);\n"),
		"quoted identifier use": cal014Body("", "      ERROR(\"Text001\");\n"),
		"only comment and string mention the name": cal014Body("      TxtL@1001 : Text250;\n",
			"      // ERROR(Text001);\n      TxtL := 'Text001 text';\n"),
	}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			cal014AssertNoop(t, cal014Codeunit(src), diffscope.FullFileScope())
		})
	}
}

func TestCAL014NameRulesAreSilent(t *testing.T) {
	cases := map[string]string{
		"name already ends with Msg": `    VAR
      Text001Msg@1000 : TextConst 'ENU=Done;RUS=Готово';

    PROCEDURE Check@1();
    BEGIN
      MESSAGE(Text001Msg);
    END;

`,
		"name ends with a different role": `    VAR
      ConfirmErr@1000 : TextConst 'ENU=Sure?;RUS=Уверены?';

    PROCEDURE Check@1();
    BEGIN
      IF CONFIRM(ConfirmErr, FALSE) THEN;
    END;

`,
		"new name would exceed 30 characters": `    VAR
      ThisTextConstNameIsVeryLongX@1000 : TextConst 'ENU=Value;RUS=Значение';

    PROCEDURE Check@1();
    BEGIN
      ERROR(ThisTextConstNameIsVeryLongX);
    END;

`,
		"new name collides with a local variable": `    VAR
      Text001@1000 : TextConst 'ENU=Value %1;RUS=Value %1';

    PROCEDURE Check@1(Qty@1000 : Integer);
    VAR
      Text001Err@1001 : Integer;
    BEGIN
      ERROR(Text001);
    END;

`,
		"new name collides with a procedure": `    VAR
      Text001@1000 : TextConst 'ENU=Value %1;RUS=Value %1';

    PROCEDURE Check@1(Qty@1000 : Integer);
    BEGIN
      ERROR(Text001);
    END;

    PROCEDURE Text001Err@2();
    BEGIN
    END;

`,
		"declaration is not a TextConst": `    VAR
      Text001@1000 : Integer;

    PROCEDURE Check@1();
    BEGIN
      ERROR(Text001);
    END;

`,
	}
	for name, code := range cases {
		t.Run(name, func(t *testing.T) {
			cal014AssertNoop(t, cal014Codeunit(code), diffscope.FullFileScope())
		})
	}
}

func TestCAL014NameLengthLimitBoundary(t *testing.T) {
	const base27 = "ThisTextConstNameIsVeryLong"
	if len(base27) != 27 {
		t.Fatalf("fixture base must be 27 characters, got %d", len(base27))
	}
	src := cal014Codeunit(fmt.Sprintf(`    VAR
      %[1]s@1000 : TextConst 'ENU=Value;RUS=Значение';

    PROCEDURE Check@1();
    BEGIN
      ERROR(%[1]s);
    END;

`, base27))
	want := cal014Codeunit(fmt.Sprintf(`    VAR
      %[1]sErr@1000 : TextConst 'ENU=Value;RUS=Значение';

    PROCEDURE Check@1();
    BEGIN
      ERROR(%[1]sErr);
    END;

`, base27))
	got, edits, diags := cal014Run(t, src, true, diffscope.FullFileScope())
	cal014WantText(t, got, want)
	if len(edits) != 2 || len(diags) != 1 {
		t.Fatalf("30-character name must be renamed: edits=%+v diags=%+v", edits, diags)
	}
}

func TestCAL014ShadowedUsesAreNotRenamed(t *testing.T) {
	src := cal014Codeunit(`    VAR
      Text001@1000 : TextConst 'ENU=Not found;RUS=Не найдено';

    PROCEDURE Local@1(Text001@1000 : Text[30]);
    BEGIN
      ERROR(Text001);
    END;

    PROCEDURE Global@2();
    BEGIN
      ERROR(Text001);
    END;

`)
	want := cal014Codeunit(`    VAR
      Text001Err@1000 : TextConst 'ENU=Not found;RUS=Не найдено';

    PROCEDURE Local@1(Text001@1000 : Text[30]);
    BEGIN
      ERROR(Text001);
    END;

    PROCEDURE Global@2();
    BEGIN
      ERROR(Text001Err);
    END;

`)
	got, edits, diags := cal014Run(t, src, true, diffscope.FullFileScope())
	cal014WantText(t, got, want)
	if len(edits) != 2 || len(diags) != 1 {
		t.Fatalf("want 2 edits (declaration + Global use) and 1 diagnostic, edits=%+v diags=%+v", edits, diags)
	}
}

func TestCAL014OnlyShadowedUsesMeansNoRename(t *testing.T) {
	cal014AssertNoop(t, cal014Codeunit(`    VAR
      Text001@1000 : TextConst 'ENU=Not found;RUS=Не найдено';

    PROCEDURE Local@1(Text001@1000 : Text[30]);
    BEGIN
      ERROR(Text001);
    END;

`), diffscope.FullFileScope())
}

func TestCAL014TriggerUsesAreRenamed(t *testing.T) {
	src := `OBJECT Table 50162 CAL014 Trigger
{
  OBJECT-PROPERTIES
  {
    Date=19.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  FIELDS
  {
    { 1; ; Code Field; Code20; OnValidate=BEGIN
                                                IF Code = '' THEN
                                                  ERROR(Text001);
                                              END; }
  }
  CODE
  {
    VAR
      Text001@1000 : TextConst 'ENU=Code is empty;RUS=Код пуст';

    BEGIN
    END.
  }
}
`
	want := strings.ReplaceAll(src, "Text001", "Text001Err")
	got, edits, diags := cal014Run(t, src, true, diffscope.FullFileScope())
	cal014WantText(t, got, want)
	if len(edits) != 2 || len(diags) != 1 {
		t.Fatalf("want 2 edits (trigger use + declaration), got edits=%+v diags=%+v", edits, diags)
	}
}

func TestCAL014ExternalReferenceBlocksOnlyThatName(t *testing.T) {
	obj := cal014Parse(t, cal014Codeunit(cal014ExactIn))
	obj.ExternalRefs["text001"] = true
	edits, diags := runTextConstSuffixRule(obj, cal014Cfg(true), diffscope.FullFileScope())
	if len(edits) != 2 || len(diags) != 1 {
		t.Fatalf("Text001 is referenced externally: only Text002 may change, edits=%+v diags=%+v", edits, diags)
	}
	if diags[0].Message != "TextConst 'Text002' renamed to 'Text002Qst' for CONFIRM text: all references updated" {
		t.Fatalf("unexpected diagnostic %q", diags[0].Message)
	}

	objNew := cal014Parse(t, cal014Codeunit(cal014ExactIn))
	objNew.ExternalRefs["text001err"] = true
	edits, diags = runTextConstSuffixRule(objNew, cal014Cfg(true), diffscope.FullFileScope())
	if len(edits) != 2 || len(diags) != 1 || !strings.Contains(diags[0].Message, "Text002") {
		t.Fatalf("new name Text001Err is already referenced: only Text002 may change, edits=%+v diags=%+v", edits, diags)
	}
}

func TestCAL014DiffModeScopes(t *testing.T) {
	const decl = "    VAR\n      Text001@1000 : TextConst 'ENU=Not found;RUS=Не найдено';\n\n"
	existing := "    PROCEDURE Existing@1();\n    BEGIN\n    END;\n\n"
	added := "    PROCEDURE Added@2();\n    BEGIN\n      ERROR(Text001);\n    END;\n\n"

	t.Run("new declaration and new use are renamed", func(t *testing.T) {
		base := cal014Codeunit(existing)
		cur := cal014Codeunit(decl + existing + added)
		fs, err := diffscope.Build([]byte(base), []byte(cur), 0)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		obj := cal014Parse(t, cur)
		if us := fs.ProcScope(obj.CodeSection().Procedures[1]); us.Mode != diffscope.ModeFull {
			t.Fatalf("precondition: Added must be ModeFull, got %v", us.Mode)
		}
		want := cal014Codeunit(strings.NewReplacer(
			"Text001@1000", "Text001Err@1000",
			"ERROR(Text001);", "ERROR(Text001Err);").Replace(decl + existing + added))
		got, edits, diags := cal014Run(t, cur, true, fs)
		cal014WantText(t, got, want)
		if len(edits) != 2 || len(diags) != 1 {
			t.Fatalf("want 2 edits and 1 diagnostic, edits=%+v diags=%+v", edits, diags)
		}
	})

	t.Run("unchanged declaration blocks a new use", func(t *testing.T) {
		base := cal014Codeunit(decl + existing)
		cur := cal014Codeunit(decl + existing + added)
		fs, err := diffscope.Build([]byte(base), []byte(cur), 0)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		cal014AssertNoop(t, cur, fs)
	})

	t.Run("ModeSkip use blocks a changed declaration", func(t *testing.T) {
		base := cal014Codeunit(decl + "    PROCEDURE Existing@1();\n    BEGIN\n      ERROR(Text001);\n    END;\n\n")
		cur := cal014Codeunit("    VAR\n      Text001@1000 : TextConst 'ENU=Not found;RUS=Значение';\n\n" +
			"    PROCEDURE Existing@1();\n    BEGIN\n      ERROR(Text001);\n    END;\n\n")
		fs, err := diffscope.Build([]byte(base), []byte(cur), 0)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		obj := cal014Parse(t, cur)
		if us := fs.ProcScope(obj.CodeSection().Procedures[0]); us.Mode != diffscope.ModeSkip {
			t.Fatalf("precondition: untouched Existing must be ModeSkip, got %v", us.Mode)
		}
		cal014AssertNoop(t, cur, fs)
	})
}

const cal014PartialBase = `    PROCEDURE Big@1();
    VAR
      IntL@1000 : Integer;
    BEGIN
      IntL := 1;
      IntL := 2;
      IntL := 3;
      IntL := 4;
      IntL := 5;
      IntL := 6;
    END;

`

func TestCAL014ModePartialDiffScope(t *testing.T) {
	const decl = "    VAR\n      Text001@1000 : TextConst 'ENU=Not found;RUS=Не найдено';\n\n"

	t.Run("changed use line in a partial unit is renamed", func(t *testing.T) {
		base := cal014Codeunit(cal014PartialBase)
		cur := cal014Codeunit(decl + strings.Replace(cal014PartialBase,
			"      IntL := 6;\n", "      ERROR(Text001);\n      IntL := 6;\n", 1))
		fs, err := diffscope.Build([]byte(base), []byte(cur), 3)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		obj := cal014Parse(t, cur)
		if us := fs.ProcScope(obj.CodeSection().Procedures[0]); us.Mode != diffscope.ModePartial {
			t.Fatalf("precondition: Big must be ModePartial, got %v", us.Mode)
		}
		want := cal014Codeunit(strings.NewReplacer(
			"Text001@1000", "Text001Err@1000",
			"ERROR(Text001);", "ERROR(Text001Err);").Replace(decl + strings.Replace(cal014PartialBase,
			"      IntL := 6;\n", "      ERROR(Text001);\n      IntL := 6;\n", 1)))
		got, edits, diags := cal014Run(t, cur, true, fs)
		cal014WantText(t, got, want)
		if len(edits) != 2 || len(diags) != 1 {
			t.Fatalf("want 2 edits and 1 diagnostic, edits=%+v diags=%+v", edits, diags)
		}
	})

	t.Run("unchanged use line in a partial unit blocks", func(t *testing.T) {
		base := cal014Codeunit("    PROCEDURE Big@1();\n    VAR\n      IntL@1000 : Integer;\n    BEGIN\n" +
			"      ERROR(Text001);\n      IntL := 2;\n      IntL := 3;\n      IntL := 4;\n      IntL := 5;\n      IntL := 6;\n    END;\n\n")
		cur := cal014Codeunit("    VAR\n      Text001@1000 : TextConst 'ENU=Not found;RUS=Значение';\n\n" +
			"    PROCEDURE Big@1();\n    VAR\n      IntL@1000 : Integer;\n    BEGIN\n" +
			"      ERROR(Text001);\n      IntL := 2;\n      IntL := 3;\n      IntL := 4;\n      IntL := 5;\n      IntL := 7;\n    END;\n\n")
		fs, err := diffscope.Build([]byte(base), []byte(cur), 3)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		obj := cal014Parse(t, cur)
		if us := fs.ProcScope(obj.CodeSection().Procedures[0]); us.Mode != diffscope.ModePartial {
			t.Fatalf("precondition: Big must be ModePartial, got %v", us.Mode)
		}
		cal014AssertNoop(t, cur, fs)
	})
}

func TestCAL014AnalyzeFixesAreAtomicAndMatchFixMode(t *testing.T) {
	src := cal014Codeunit(cal014ExactIn)
	obj := cal014Parse(t, src)
	diags := runTextConstSuffixRuleAnalyze(obj, cal014Cfg(true), diffscope.FullFileScope())
	if len(diags) != 2 {
		t.Fatalf("want 2 analysis diagnostics, got %+v", diags)
	}
	var all []TextEdit
	for _, d := range diags {
		if d.Fixed || d.Severity != SeverityWarning || len(d.Fixes) != 1 {
			t.Fatalf("analysis diagnostic must be an unfixed warning with one Fix: %+v", d)
		}
		if n := len(d.Fixes[0].Edits); n != 2 {
			t.Fatalf("Fix must cover the declaration and its single use atomically, got %d edits", n)
		}
		all = append(all, d.Fixes[0].Edits...)
	}
	cal014WantText(t, string(ApplyTextEditsBytes([]byte(src), all)), cal014Codeunit(cal014ExactOut))
	if string(obj.Raw) != src {
		t.Fatalf("analysis must not mutate the object")
	}

	for _, d := range runTextConstSuffixRuleAnalyze(obj, cal014Cfg(false), diffscope.FullFileScope()) {
		if d.Fixes != nil || d.Severity != SeverityWarning {
			t.Fatalf("without autoFix the analysis must carry no Fix: %+v", d)
		}
	}
}

func TestCAL014PreservesCRLFAndIsIdempotent(t *testing.T) {
	src := strings.ReplaceAll(cal014Codeunit(cal014ExactIn), "\n", "\r\n")
	want := strings.ReplaceAll(cal014Codeunit(cal014ExactOut), "\n", "\r\n")
	got, edits, diags := cal014Run(t, src, true, diffscope.FullFileScope())
	cal014WantText(t, got, want)
	if len(edits) != 4 || len(diags) != 2 {
		t.Fatalf("want 4 edits and 2 diagnostics (CRLF), edits=%+v diags=%+v", edits, diags)
	}
	if strings.Contains(strings.ReplaceAll(got, "\r\n", ""), "\n") {
		t.Fatalf("output contains a lone LF after CRLF rewrite:\n%q", got)
	}
	if n := strings.Count(got, "\r\n"); n != strings.Count(src, "\r\n") {
		t.Fatalf("CRLF count changed: got %d, want %d", n, strings.Count(src, "\r\n"))
	}
	if span := src[diags[0].Start:diags[0].End]; span != "Text001" {
		t.Fatalf("CRLF span = %q, want Text001", span)
	}
	again, edits2, diags2 := cal014Run(t, got, true, diffscope.FullFileScope())
	cal014WantText(t, again, got)
	if len(edits2) != 0 || len(diags2) != 0 {
		t.Fatalf("second CRLF run must be silent, edits=%+v diags=%+v", edits2, diags2)
	}
}

func TestCAL014SkipsNamesAlreadyCarryingCAL006Suffix(t *testing.T) {
	src := cal014Codeunit(`    VAR
      TextConst1Msg@1000 : TextConst 'ENU=Done %1;RUS=Готово %1';

    PROCEDURE Check@1(Qty@1000 : Integer);
    BEGIN
      MESSAGE(TextConst1Msg, Qty);
    END;

`)
	cal014AssertNoop(t, src, diffscope.FullFileScope())
}

func TestCAL014ClassificationIsSharedWithCAL006(t *testing.T) {
	for _, fn := range []string{"ERROR", "FIELDERROR", "CONFIRM", "MESSAGE", "STRSUBSTNO", "STRMENU", "UPDATE", "SHOW", "FORMAT"} {
		suffix, known := textConstCallSuffix(fn)
		got := detectTextConstSuffix([]*tcFrame{{fn: fn}})
		if known && got != suffix {
			t.Errorf("%s: CAL006 suffix %q differs from shared policy %q", fn, got, suffix)
		}
		if !known && got != "Msg" {
			t.Errorf("%s: unknown callee must default to Msg in CAL006, got %q", fn, got)
		}
	}
}

func TestCAL014RunAfterCAL006LeavesLiftedConstantsAlone(t *testing.T) {
	src := cal014Codeunit(`    PROCEDURE Check@1();
    BEGIN
      ERROR('Not found here');
    END;

`)
	obj := cal014Parse(t, src)
	cfg := config.Default()
	edits, _ := runHardcodedTextConstRule(obj, cfg, diffscope.FullFileScope())
	lifted := string(obj.ApplyEdits(edits))
	if !strings.Contains(lifted, "TextConst1Err@") {
		t.Fatalf("CAL006 must lift the literal to TextConst1Err:\n%s", lifted)
	}
	cal014AssertNoop(t, lifted, diffscope.FullFileScope())
}
