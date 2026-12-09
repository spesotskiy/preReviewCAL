package rules

import (
	"strings"
	"testing"

	"prereviewcal/internal/config"
)

// cal051Fixture wraps statements into a minimal codeunit with the given global
// VAR declarations (already indented block lines) and procedure locals.
func cal051Fixture(globalVars, localVars string, stmts []string) string {
	var b strings.Builder
	b.WriteString("OBJECT Codeunit 50051 CalcDate Formula Test\n")
	b.WriteString("{\n  OBJECT-PROPERTIES\n  {\n    Date=21.11.26;\n    Time=12:00:00;\n    Modified=Yes;\n    Version List=TEST;\n  }\n  PROPERTIES\n  {\n  }\n  CODE\n  {\n")
	if globalVars != "" {
		b.WriteString("    VAR\n")
		for _, v := range strings.Split(strings.TrimRight(globalVars, "\n"), "\n") {
			b.WriteString("      " + v + "\n")
		}
		b.WriteString("\n")
	}
	b.WriteString("    PROCEDURE DoCalc@1();\n")
	if localVars != "" {
		b.WriteString("    VAR\n")
		for _, v := range strings.Split(strings.TrimRight(localVars, "\n"), "\n") {
			b.WriteString("      " + v + "\n")
		}
	}
	b.WriteString("    BEGIN\n")
	for _, s := range stmts {
		b.WriteString("      " + s + "\n")
	}
	b.WriteString("    END;\n\n    BEGIN\n    END.\n  }\n}\n")
	return b.String()
}

func cal051OnlyConfig() *config.Config {
	cfg := config.AllDisabled()
	cfg.SetRuleEnabled(config.RuleCalcDateFormula, true)
	return cfg
}

func cal051Diags(diags []Diagnostic) []Diagnostic {
	var res []Diagnostic
	for _, d := range diags {
		if d.Rule == config.RuleCalcDateFormula {
			res = append(res, d)
		}
	}
	return res
}

func cal051Run(t *testing.T, src string, cfg *config.Config) *Result {
	t.Helper()
	res, err := Process([]byte(src), cfg, nil)
	if err != nil {
		t.Fatalf("Process: %v", err)
	}
	return res
}

func lineOfSrc(t *testing.T, src, needle string) int {
	t.Helper()
	i := strings.Index(src, needle)
	if i < 0 {
		t.Fatalf("needle %q not found in:\n%s", needle, src)
	}
	return strings.Count(src[:i], "\n") + 1
}

func TestCAL051StringLiterals(t *testing.T) {
	cases := []struct {
		arg  string
		warn bool
	}{
		{`'1M'`, true},
		{`'-1D'`, true},
		{`'CM'`, true},
		{`'CM+1D'`, true},
		{`'<1M>+2D'`, true},
		{`'0D'`, true},
		{`'+15 days'`, true},
		{`'<1M>'`, false},
		{`'<-1D>'`, false},
		{`'<-CY>'`, false},
		{`'<CM+1D>'`, false},
		{`'<1M>+<2D>'`, false},
		{`''`, false},
	}
	for _, tc := range cases {
		src := cal051Fixture("", "ResL@1000 : Date;",
			[]string{"ResL := CALCDATE(" + tc.arg + ", TODAY());"})
		res := cal051Run(t, src, cal051OnlyConfig())
		diags := cal051Diags(res.Diagnostics)
		if tc.warn && len(diags) != 1 {
			t.Errorf("CALCDATE(%s): expected 1 warning, got %+v", tc.arg, diags)
			continue
		}
		if !tc.warn && len(diags) != 0 {
			t.Errorf("CALCDATE(%s): expected no warning, got %+v", tc.arg, diags)
			continue
		}
		if len(diags) == 1 {
			d := diags[0]
			if d.Severity != SeverityWarning || d.Fixed {
				t.Errorf("CALCDATE(%s): want unfixed warning, got %+v", tc.arg, d)
			}
			for _, frag := range []string{"CALCDATE", "<", "AA0462"} {
				if !strings.Contains(d.Message, frag) {
					t.Errorf("CALCDATE(%s): message %q missing %q", tc.arg, d.Message, frag)
				}
			}
			if want := lineOfSrc(t, src, "CALCDATE("+tc.arg); d.Line != want {
				t.Errorf("CALCDATE(%s): line %d, want %d", tc.arg, d.Line, want)
			}
		}
		if res.Changed {
			t.Errorf("CALCDATE(%s): check-only rule must not modify the file", tc.arg)
		}
	}
}

func TestCAL051StrSubstNo(t *testing.T) {
	src := cal051Fixture("", "DaysL@1000 : Integer;\nResL@1001 : Date;",
		[]string{
			`ResL := CALCDATE(STRSUBSTNO('+%1D', DaysL), TODAY());`,
			`ResL := CALCDATE(STRSUBSTNO('<+%1D>', DaysL), TODAY());`,
			`ResL := CALCDATE(STRSUBSTNO('%1', DaysL), TODAY());`,
		})
	res := cal051Run(t, src, cal051OnlyConfig())
	diags := cal051Diags(res.Diagnostics)
	if len(diags) != 2 {
		t.Fatalf("expected warnings on lines 1 and 3 only, got %+v", diags)
	}
	want1 := lineOfSrc(t, src, "STRSUBSTNO('+%1D'")
	want3 := lineOfSrc(t, src, "STRSUBSTNO('%1'")
	if diags[0].Line != want1 || diags[1].Line != want3 {
		t.Errorf("unexpected lines: %+v (want %d, %d)", diags, want1, want3)
	}
	if !strings.Contains(diags[0].Message, "STRSUBSTNO") || !strings.Contains(diags[0].Message, "CALCDATE") {
		t.Errorf("message must name CALCDATE and STRSUBSTNO: %q", diags[0].Message)
	}
	if res.Changed {
		t.Errorf("CAL051 must not modify the file")
	}
}

func TestCAL051Variables(t *testing.T) {
	src := cal051Fixture(
		"BadTC@1000 : TextConst 'ENU=1M;RUS=<1M>';\n"+
			"GoodTC@1001 : TextConst 'ENU=<1M>;RUS=<1M>';\n"+
			"SysTC@1002 : TextConst '@@@=1M;ENU=<1W>';\n"+
			"PlainTC@1003 : TextConst ENU='2W',RUS='<2W>';\n"+
			"FormulaL@1004 : DateFormula;\n"+
			"TextL@1005 : Text[50];",
		"ResL@1000 : Date;",
		[]string{
			"ResL := CALCDATE(BadTC, TODAY());",
			"ResL := CALCDATE(GoodTC, TODAY());",
			"ResL := CALCDATE(SysTC, TODAY());",
			"ResL := CALCDATE(PlainTC, TODAY());",
			"ResL := CALCDATE(FormulaL, TODAY());",
			"ResL := CALCDATE(TextL, TODAY());",
		})
	res := cal051Run(t, src, cal051OnlyConfig())
	diags := cal051Diags(res.Diagnostics)
	if len(diags) != 2 {
		t.Fatalf("expected exactly BadTC + PlainTC warnings, got %+v", diags)
	}
	if !strings.Contains(diags[0].Message, "BadTC") || !strings.Contains(diags[0].Message, "1M") {
		t.Errorf("first warning must name the offending TextConst value: %q", diags[0].Message)
	}
	if !strings.Contains(diags[1].Message, "PlainTC") || !strings.Contains(diags[1].Message, "2W") {
		t.Errorf("per-language TextConst form must be parsed: %q", diags[1].Message)
	}
	if diags[0].Line != lineOfSrc(t, src, "CALCDATE(BadTC") ||
		diags[1].Line != lineOfSrc(t, src, "CALCDATE(PlainTC") {
		t.Errorf("unexpected lines: %+v", diags)
	}
	if res.Changed {
		t.Errorf("CAL051 must not modify the file")
	}
}

func TestCAL051TriggerAndProcAndMemberCall(t *testing.T) {
	src := cal051Fixture("", "ResL@1000 : Date;\nMgtL@1001 : Codeunit 50050;",
		[]string{
			"MgtL.CALCDATE('1M', TODAY());",
			`ResL := MgtL.StrSubstNo('+%1D', 5);`,
			"ResL := CALCDATE('1M', MgtL.CalcDate('9M'));",
		})
	res := cal051Run(t, src, cal051OnlyConfig())
	diags := cal051Diags(res.Diagnostics)
	if len(diags) != 1 {
		t.Fatalf("member calls must be ignored, only unqualified CALCDATE warns: %+v", diags)
	}
	if diags[0].Line != lineOfSrc(t, src, "CALCDATE('1M', MgtL") {
		t.Errorf("unexpected line: %+v", diags[0])
	}
	// Inner member call '9M' argument: Obj.Method() is not the builtin, ignored.
	if strings.Contains(diags[0].Message, "9M") {
		t.Errorf("member call argument must not be inspected: %q", diags[0].Message)
	}
}

func TestCAL051TableTriggerAndCodeProc(t *testing.T) {
	src := `OBJECT Table 50051 CalcDate Trigger Test
{
  OBJECT-PROPERTIES
  {
    Date=21.11.26;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  FIELDS
  {
    { 1   ;   ;Entry No.           ;Integer        }
    { 2   ;   ;Due Date            ;Date            ;OnValidate=VAR
                                                                     TrigResL@1000 : Date;
                                                                   BEGIN
                                                                     TrigResL := CALCDATE('1M', TODAY());
                                                                   END;
                                                    CaptionML=ENU=Due Date }
  }
  CODE
  {
    PROCEDURE ComputeDue@1(DateL@1000 : Date);
    BEGIN
      DateL := CALCDATE('CM', TODAY());
      DateL := CALCDATE('<CM>', TODAY());
    END;

    BEGIN
    END.
  }
}
`
	res := cal051Run(t, src, cal051OnlyConfig())
	diags := cal051Diags(res.Diagnostics)
	if len(diags) != 2 {
		t.Fatalf("expected warnings in embedded OnValidate trigger + CODE proc, got %+v", diags)
	}
	if diags[0].Line != lineOfSrc(t, src, "TrigResL := CALCDATE('1M'") {
		t.Errorf("trigger warning line: %+v", diags[0])
	}
	if diags[1].Line != lineOfSrc(t, src, "CALCDATE('CM'") {
		t.Errorf("procedure warning line: %+v", diags[1])
	}
	if res.Changed {
		t.Errorf("CAL051 must not modify the file")
	}
}

func TestCAL051ConfigDisabled(t *testing.T) {
	src := cal051Fixture("", "ResL@1000 : Date;",
		[]string{"ResL := CALCDATE('1M', TODAY());"})

	cfg := config.Default()
	cfg.SetRuleEnabled(config.RuleCalcDateFormula, false)
	res := cal051Run(t, src, cfg)
	if len(cal051Diags(res.Diagnostics)) != 0 {
		t.Fatalf("disabled rule must not report: %+v", res.Diagnostics)
	}

	// Enabled by default in Default() config.
	resOn := cal051Run(t, src, config.Default())
	if len(cal051Diags(resOn.Diagnostics)) != 1 {
		t.Fatalf("CAL051 must be enabled by default: %+v", resOn.Diagnostics)
	}
}

func TestCAL051DiffModes(t *testing.T) {
	base := cal051Fixture("", "ResL@1000 : Date;",
		[]string{
			"ResL := CALCDATE('1M', TODAY());",
			"ResL := CALCDATE('2M', TODAY());",
			"ResL := CALCDATE('3M', TODAY());",
		})
	// Replace the second line with a new invalid formula and add a new valid one.
	mod := strings.Replace(base, "CALCDATE('2M'", "CALCDATE('9M'", 1)
	mod = strings.Replace(mod, "ResL := CALCDATE('9M', TODAY());",
		"ResL := CALCDATE('9M', TODAY());\n      ResL := CALCDATE('<4M>', TODAY());", 1)

	// ModeFull (diff, function within the line limit): the whole touched
	// procedure is re-checked -> all three invalid formulas warn.
	cfg := cal051OnlyConfig()
	cfg.Diff.MaxOldFunctionLines = 10
	res := cal051RunDiff(t, base, mod, cfg)
	diags := cal051Diags(res.Diagnostics)
	if len(diags) != 3 ||
		diags[0].Line != lineOfSrc(t, mod, "CALCDATE('1M'") ||
		diags[1].Line != lineOfSrc(t, mod, "CALCDATE('9M'") ||
		diags[2].Line != lineOfSrc(t, mod, "CALCDATE('3M'") {
		t.Fatalf("diff ModeFull: expected warnings on '1M', '9M' and '3M', got %+v", diags)
	}
	if res.Changed {
		t.Fatalf("CAL051 must not modify the file")
	}

	// ModePartial: only diff-changed lines report, old violations stay silent.
	cfgP := cal051OnlyConfig()
	cfgP.Diff.MaxOldFunctionLines = 1 // base body (3 stmt lines + BEGIN/END) > 1 -> Partial
	resP := cal051RunDiff(t, base, mod, cfgP)
	diagsP := cal051Diags(resP.Diagnostics)
	if len(diagsP) != 1 || diagsP[0].Line != lineOfSrc(t, mod, "CALCDATE('9M'") {
		t.Fatalf("diff ModePartial: expected only the changed-line warning, got %+v", diagsP)
	}

	// ModeSkip: untouched file part in diff -> no diagnostics at all.
	resS := cal051RunDiff(t, base, base, cfg)
	if len(cal051Diags(resS.Diagnostics)) != 0 {
		t.Fatalf("diff ModeSkip: expected no warnings for an untouched procedure, got %+v", resS.Diagnostics)
	}
	if resS.Changed {
		t.Fatalf("CAL051 must not modify the file")
	}
}

func cal051RunDiff(t *testing.T, base, mod string, cfg *config.Config) *Result {
	t.Helper()
	res, err := ProcessDiff([]byte(base), []byte(mod), cfg, nil)
	if err != nil {
		t.Fatalf("ProcessDiff: %v", err)
	}
	return res
}

func TestCAL051FormulaViolatesHelper(t *testing.T) {
	invalid := []string{"1M", "-1D", "CM", "CM+1D", "<1M>+2D", "0D", "+15 days", "%1", " ", "1M"}
	for _, s := range invalid {
		if !calcDateFormulaViolates(s, false) {
			t.Errorf("calcDateFormulaViolates(%q): want violation", s)
		}
	}
	valid := []string{"", "<1M>", "<-1D>", "<-CY>", "<CM+1D>", "<1M>+<2D>", "<DW-1>"}
	for _, s := range valid {
		if calcDateFormulaViolates(s, false) {
			t.Errorf("calcDateFormulaViolates(%q): want valid", s)
		}
	}
	// Placeholder digits outside brackets are tolerated only for STRSUBSTNO formats.
	// Non-empty without any <...> pair always violates, even placeholder-only.
	if !calcDateFormulaViolates("+%1", true) {
		t.Errorf("placeholder-only format '+%%1' without brackets: want violation")
	}
	if calcDateFormulaViolates("<%1>", true) || calcDateFormulaViolates("<1M>+%2", true) {
		t.Errorf("placeholder digits outside <...> must be tolerated with ignorePlaceholders")
	}
	if !calcDateFormulaViolates("<1M>+2", true) {
		t.Errorf("non-placeholder digit outside <...> must violate")
	}
	if !calcDateFormulaViolates("+%1D", true) {
		t.Errorf("STRSUBSTNO format '+%%1D' must violate (letter outside <...>)")
	}
}

func TestCAL051TextConstLanguageValues(t *testing.T) {
	vals := textConstLanguageValues(`TextConst 'ENU=<1M>;RUS=1M'`)
	if len(vals) != 2 || vals[0] != "<1M>" || vals[1] != "1M" {
		t.Errorf("quoted-body form: got %q", vals)
	}
	vals = textConstLanguageValues(`TextConst ENU='2W',RUS='<2W>'`)
	if len(vals) != 2 || vals[0] != "2W" || vals[1] != "<2W>" {
		t.Errorf("per-language form: got %q", vals)
	}
	vals = textConstLanguageValues(`TextConst '@@@=sys msg;ENU="a;b"'`)
	if len(vals) != 1 || vals[0] != "a;b" {
		t.Errorf("@@@ segment must be skipped, quoted value unescaped: got %q", vals)
	}
}

func TestCAL051ShadowedNameIgnored(t *testing.T) {
	// A local variable named CalcDate shadows the builtin: never warn.
	src := cal051Fixture("", "CalcDate@1000 : Text[10];\nResL@1001 : Date;",
		[]string{"ResL := CALCDATE('1M', TODAY());"})
	res := cal051Run(t, src, cal051OnlyConfig())
	if len(cal051Diags(res.Diagnostics)) != 0 {
		t.Fatalf("shadowed CalcDate must not warn: %+v", res.Diagnostics)
	}
}
