package rules

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/objectfile"
)

const cal073Header = `OBJECT Codeunit 50073 CAL073 IsHandled Reset
{
  OBJECT-PROPERTIES
  {
    Date=18.12.26;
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
      CustomerL@1000 : Record 18;
      CondL@1001 : Boolean;

`

const cal073Footer = `    BEGIN
    END.
  }
}
`

func cal073Wrap(code string) string {
	return cal073Header + code + cal073Footer
}

func cal073Config() *config.Config {
	return config.Default()
}

func cal073ConfigSuffix(suffix string) *config.Config {
	cfg := config.Default()
	rc := cfg.Rules[config.RuleParamSuffix]
	rc.Suffix = suffix
	cfg.Rules[config.RuleParamSuffix] = rc
	return cfg
}

// cal073Run parses src and runs CAL073 with the given cfg (default when nil
// is not allowed here; pass cal073Config()) and fscope (full file when nil).
func cal073Run(t *testing.T, src string, cfg *config.Config, fscope *diffscope.FileScope) []Diagnostic {
	t.Helper()
	obj, err := objectfile.Parse([]byte(src))
	if err != nil {
		t.Fatalf("objectfile.Parse: %v", err)
	}
	if fscope == nil {
		fscope = diffscope.FullFileScope()
	}
	return cal073Diags(runIsHandledResetCheck(obj, cfg, fscope))
}

func cal073Diags(diags []Diagnostic) []Diagnostic {
	var out []Diagnostic
	for _, d := range diags {
		if d.Rule == config.RuleIsHandledReset {
			out = append(out, d)
		}
	}
	return out
}

// expectOneCAL073 asserts exactly one CAL073 warning: exact rule, line of
// needle, byte span text, SeverityWarning, Fixed=false, and ENU/RUS messages
// naming wantParam / wantProc.
func expectOneCAL073(t *testing.T, src string, diags []Diagnostic, needle, wantSpan, wantParam, wantProc string) {
	t.Helper()
	if len(diags) != 1 {
		t.Fatalf("expected exactly 1 CAL073 diagnostic, got %d: %+v", len(diags), diags)
	}
	d := diags[0]
	if d.Rule != "CAL073" {
		t.Errorf("CAL073 rule = %q, want CAL073", d.Rule)
	}
	if want := mustLineOf(t, src, needle); d.Line != want {
		t.Errorf("CAL073 line = %d, want %d (line of %q)", d.Line, want, needle)
	}
	if d.Severity != SeverityWarning || d.Fixed {
		t.Errorf("CAL073 must be an unfixed warning, got %+v", d)
	}
	if d.Start < 0 || d.End < d.Start || d.End > len(src) {
		t.Fatalf("CAL073 span [%d,%d) out of range for %+v", d.Start, d.End, d)
	}
	if got := src[d.Start:d.End]; got != wantSpan {
		t.Errorf("CAL073 span text = %q, want %q (span [%d,%d))", got, wantSpan, d.Start, d.End)
	}
	if d.MessageKey != i18n.MsgCAL073IsHandledReset {
		t.Errorf("CAL073 MessageKey = %q, want %q", d.MessageKey, i18n.MsgCAL073IsHandledReset)
	}
	wantMsg := fmt.Sprintf("do not reset VAR handled parameter '%s' in event subscriber '%s' (LC0071)", wantParam, wantProc)
	if d.Message != wantMsg {
		t.Errorf("CAL073 message = %q, want %q", d.Message, wantMsg)
	}
	wantRUS := fmt.Sprintf("не сбрасывайте VAR параметр-флаг '%s' в подписчике событий '%s' (LC0071)", wantParam, wantProc)
	if rus := d.LocalizedMessage("rus"); rus != wantRUS {
		t.Errorf("CAL073 RUS message = %q, want %q", rus, wantRUS)
	}
}

func expectNoCAL073(t *testing.T, diags []Diagnostic) {
	t.Helper()
	if len(diags) != 0 {
		t.Errorf("expected 0 CAL073 diagnostics, got %+v", diags)
	}
}

// cal073Subscriber builds a source with a single [EventSubscriber] procedure
// named procName taking the given parameter list, optional local VAR block
// ("" for none), and the statements in body.
func cal073Subscriber(procName, params, locals, body string) string {
	var b strings.Builder
	b.WriteString("    [EventSubscriber(Codeunit,50073,OnAfterCalc)]\n")
	b.WriteString("    LOCAL PROCEDURE " + procName + "(" + params + ");\n")
	if locals != "" {
		b.WriteString("    VAR\n" + locals)
	}
	b.WriteString("    BEGIN\n")
	b.WriteString(body)
	b.WriteString("    END;\n\n")
	return cal073Wrap(b.String())
}

func TestCAL073DirectAssignFalse(t *testing.T) {
	src := cal073Subscriber("OnSubscriber@1", "VAR IsHandled@1000 : Boolean", "",
		"      IsHandled := FALSE;\n")
	expectOneCAL073(t, src, cal073Run(t, src, cal073Config(), nil),
		"IsHandled := FALSE;", "IsHandled := FALSE", "IsHandled", "OnSubscriber")
}

func TestCAL073HandledNameVariants(t *testing.T) {
	for _, tc := range []struct{ param, stmt, span, wantParam string }{
		{"VAR Handled@1000 : Boolean", "Handled := FALSE;", "Handled := FALSE", "Handled"},
		{"VAR CustomHandled@1000 : Boolean", "CustomHandled := FALSE;", "CustomHandled := FALSE", "CustomHandled"},
	} {
		src := cal073Subscriber("OnSubscriber@1", tc.param, "", "      "+tc.stmt+"\n")
		expectOneCAL073(t, src, cal073Run(t, src, cal073Config(), nil),
			tc.stmt, tc.span, tc.wantParam, "OnSubscriber")
	}
}

func TestCAL073ParamSuffixDefaultAndCustom(t *testing.T) {
	// Default ParamSuffix "P": IsHandledP matches.
	src := cal073Subscriber("OnSubscriber@1", "VAR IsHandledP@1000 : Boolean", "",
		"      IsHandledP := FALSE;\n")
	expectOneCAL073(t, src, cal073Run(t, src, cal073Config(), nil),
		"IsHandledP := FALSE;", "IsHandledP := FALSE", "IsHandledP", "OnSubscriber")

	// Custom ParamSuffix "X": IsHandledX matches.
	srcX := cal073Subscriber("OnSubscriber@1", "VAR IsHandledX@1000 : Boolean", "",
		"      IsHandledX := FALSE;\n")
	expectOneCAL073(t, srcX, cal073Run(t, srcX, cal073ConfigSuffix("X"), nil),
		"IsHandledX := FALSE;", "IsHandledX := FALSE", "IsHandledX", "OnSubscriber")

	// With suffix "X", IsHandledP is not a handled flag any more.
	expectNoCAL073(t, cal073Run(t, src, cal073ConfigSuffix("X"), nil))
}

func TestCAL073ClearParam(t *testing.T) {
	src := cal073Subscriber("OnSubscriber@1", "VAR IsHandled@1000 : Boolean", "",
		"      CLEAR(IsHandled);\n")
	expectOneCAL073(t, src, cal073Run(t, src, cal073Config(), nil),
		"CLEAR(IsHandled);", "CLEAR(IsHandled)", "IsHandled", "OnSubscriber")
}

func TestCAL073CaseInsensitivity(t *testing.T) {
	src := cal073Subscriber("OnSubscriber@1", "VAR IsHandled@1000 : Boolean", "",
		"      ishandled := false;\n")
	expectOneCAL073(t, src, cal073Run(t, src, cal073Config(), nil),
		"ishandled := false;", "ishandled := false", "IsHandled", "OnSubscriber")

	srcClear := cal073Subscriber("OnSubscriber@1", "VAR IsHandled@1000 : Boolean", "",
		"      clear(ishandled);\n")
	expectOneCAL073(t, srcClear, cal073Run(t, srcClear, cal073Config(), nil),
		"clear(ishandled);", "clear(ishandled)", "IsHandled", "OnSubscriber")
}

func TestCAL073AssignBeforeEndWithoutSemi(t *testing.T) {
	src := cal073Wrap("    [EventSubscriber(Codeunit,50073,OnAfterCalc)]\n" +
		"    LOCAL PROCEDURE OnSubscriber@1(VAR IsHandled@1000 : Boolean);\n" +
		"    BEGIN\n" +
		"      IsHandled := FALSE\n" +
		"    END;\n\n")
	expectOneCAL073(t, src, cal073Run(t, src, cal073Config(), nil),
		"IsHandled := FALSE", "IsHandled := FALSE", "IsHandled", "OnSubscriber")
}

func TestCAL073AssignBeforeElseWithoutSemi(t *testing.T) {
	src := cal073Subscriber("OnSubscriber@1", "VAR IsHandled@1000 : Boolean", "",
		"      IF CondL THEN\n        IsHandled := FALSE\n      ELSE\n        IsHandled := TRUE;\n")
	expectOneCAL073(t, src, cal073Run(t, src, cal073Config(), nil),
		"IsHandled := FALSE", "IsHandled := FALSE", "IsHandled", "OnSubscriber")
}

func TestCAL073CyrillicByteSpan(t *testing.T) {
	src := cal073Subscriber("OnSubscriber@1", "VAR IsHandled@1000 : Boolean", "",
		"      CondL := TRUE; // итого за отчётный период, сумма с НДС\n      IsHandled := FALSE;\n")
	diags := cal073Run(t, src, cal073Config(), nil)
	expectOneCAL073(t, src, diags, "IsHandled := FALSE;", "IsHandled := FALSE", "IsHandled", "OnSubscriber")
	wantStart := strings.Index(src, "IsHandled := FALSE")
	if diags[0].Start != wantStart {
		t.Errorf("CAL073 Start = %d, want byte offset %d", diags[0].Start, wantStart)
	}
	if diags[0].End != wantStart+len("IsHandled := FALSE") {
		t.Errorf("CAL073 End = %d, want %d", diags[0].End, wantStart+len("IsHandled := FALSE"))
	}
}

func TestCAL073NonResettingStatementsIgnored(t *testing.T) {
	for _, stmt := range []string{
		"IsHandled := TRUE;",
		"IsHandled := IsHandled OR CondL;",
		"IsHandled := FALSE OR CondL;",
		"IsHandled := FALSE AND CondL;",
		"IsHandled := CheckSomething();",
		"IsHandled := NOT CondL;",
	} {
		src := cal073Subscriber("OnSubscriber@1", "VAR IsHandled@1000 : Boolean", "",
			"      "+stmt+"\n")
		expectNoCAL073(t, cal073Run(t, src, cal073Config(), nil))
	}
}

func TestCAL073SameNamedFieldIgnored(t *testing.T) {
	for _, stmt := range []string{
		"Rec.IsHandled := FALSE;",
		"CustomerL.IsHandled := FALSE;",
		"CLEAR(Rec.IsHandled);",
		"CLEAR(CustomerL.IsHandled);",
	} {
		src := cal073Subscriber("OnSubscriber@1", "VAR IsHandled@1000 : Boolean", "",
			"      "+stmt+"\n")
		expectNoCAL073(t, cal073Run(t, src, cal073Config(), nil))
	}
}

func TestCAL073UnqualifiedInsideWithIgnored(t *testing.T) {
	src := cal073Subscriber("OnSubscriber@1", "VAR IsHandled@1000 : Boolean", "",
		"      WITH CustomerL DO BEGIN\n        IsHandled := FALSE;\n      END;\n")
	expectNoCAL073(t, cal073Run(t, src, cal073Config(), nil))

	srcClear := cal073Subscriber("OnSubscriber@1", "VAR IsHandled@1000 : Boolean", "",
		"      WITH CustomerL DO BEGIN\n        CLEAR(IsHandled);\n      END;\n")
	expectNoCAL073(t, cal073Run(t, srcClear, cal073Config(), nil))
}

func TestCAL073LocalVarIgnored(t *testing.T) {
	src := cal073Subscriber("OnSubscriber@1", "VAR IsHandled@1000 : Boolean",
		"      IsHandledL@1001 : Boolean;\n",
		"      IsHandledL := FALSE;\n")
	expectNoCAL073(t, cal073Run(t, src, cal073Config(), nil))
}

func TestCAL073ParamShadowedByLocalIgnored(t *testing.T) {
	src := cal073Subscriber("OnSubscriber@1", "VAR IsHandled@1000 : Boolean",
		"      IsHandled@1001 : Boolean;\n",
		"      IsHandled := FALSE;\n")
	expectNoCAL073(t, cal073Run(t, src, cal073Config(), nil))
}

func TestCAL073NonVarParamIgnored(t *testing.T) {
	src := cal073Subscriber("OnSubscriber@1", "IsHandled@1000 : Boolean", "",
		"      IsHandled := FALSE;\n")
	expectNoCAL073(t, cal073Run(t, src, cal073Config(), nil))
}

func TestCAL073ClearShadowedIgnored(t *testing.T) {
	src := cal073Subscriber("OnSubscriber@1", "VAR IsHandled@1000 : Boolean",
		"      Clear@1001 : Boolean;\n",
		"      CLEAR(IsHandled);\n")
	expectNoCAL073(t, cal073Run(t, src, cal073Config(), nil))
}

func TestCAL073PublishersIgnored(t *testing.T) {
	for _, attr := range []string{"Integration", "Business", "IntegrationEvent(false,false)", "BusinessEvent(false,false)"} {
		src := cal073Wrap("    [" + attr + "]\n" +
			"    LOCAL PROCEDURE OnPublish@1(VAR IsHandled@1000 : Boolean);\n" +
			"    BEGIN\n" +
			"      IsHandled := FALSE;\n" +
			"    END;\n\n")
		expectNoCAL073(t, cal073Run(t, src, cal073Config(), nil))
	}
}

func TestCAL073OrdinaryProcedureIgnored(t *testing.T) {
	src := cal073Wrap("    LOCAL PROCEDURE Plain@1(VAR IsHandled@1000 : Boolean);\n" +
		"    BEGIN\n" +
		"      IsHandled := FALSE;\n" +
		"    END;\n\n")
	expectNoCAL073(t, cal073Run(t, src, cal073Config(), nil))
}

func TestCAL073ReadOnly(t *testing.T) {
	src := cal073Subscriber("OnSubscriber@1", "VAR IsHandled@1000 : Boolean", "",
		"      IsHandled := FALSE;\n      CLEAR(IsHandled);\n")
	obj, err := objectfile.Parse([]byte(src))
	if err != nil {
		t.Fatalf("objectfile.Parse: %v", err)
	}
	diags := runIsHandledResetCheck(obj, cal073Config(), diffscope.FullFileScope())
	if len(cal073Diags(diags)) != 2 {
		t.Fatalf("expected 2 CAL073 diagnostics, got %+v", diags)
	}
	for _, d := range diags {
		if d.Fixed {
			t.Errorf("CAL073 must never fix, got %+v", d)
		}
	}
	if !bytes.Equal([]byte(obj.Raw), []byte(src)) {
		t.Errorf("CAL073 must not modify parsed source bytes")
	}
}

func TestCAL073DiffModes(t *testing.T) {
	var filler strings.Builder
	for i := 0; i < 55; i++ {
		fmt.Fprintf(&filler, "      CondL := NOT CondL; // filler %d\n", i)
	}
	proc := func(extra string) string {
		return "    [EventSubscriber(Codeunit,50073,OnAfterCalc)]\n" +
			"    LOCAL PROCEDURE OnSubscriber@1(VAR IsHandled@1000 : Boolean);\n" +
			"    BEGIN\n" +
			"      IsHandled := FALSE;\n" +
			extra +
			filler.String() +
			"    END;\n\n"
	}
	base := cal073Wrap(proc(""))
	curr := cal073Wrap(proc("      CLEAR(IsHandled);\n"))

	cfg := cal073Config()
	obj, err := objectfile.Parse([]byte(curr))
	if err != nil {
		t.Fatalf("objectfile.Parse: %v", err)
	}
	fscope, err := diffscope.Build([]byte(base), []byte(curr), cfg.Diff.MaxOldFunctionLines)
	if err != nil {
		t.Fatalf("diffscope.Build: %v", err)
	}
	us := fscope.ProcScope(procDeclOf(t, curr, "OnSubscriber"))
	if us.Mode != diffscope.ModePartial {
		t.Fatalf("expected ModePartial for the big procedure, got %v", us.Mode)
	}
	diags := cal073Diags(runIsHandledResetCheck(obj, cfg, fscope))
	if len(diags) != 1 {
		t.Fatalf("ModePartial: expected exactly 1 CAL073 (changed line only), got %+v", diags)
	}
	expectOneCAL073(t, curr, diags, "CLEAR(IsHandled);", "CLEAR(IsHandled)", "IsHandled", "OnSubscriber")

	// ModeSkip: identical base/current — untouched procedure is not scanned.
	skipScope, err := diffscope.Build([]byte(base), []byte(base), cfg.Diff.MaxOldFunctionLines)
	if err != nil {
		t.Fatalf("diffscope.Build: %v", err)
	}
	objBase, err := objectfile.Parse([]byte(base))
	if err != nil {
		t.Fatalf("objectfile.Parse: %v", err)
	}
	expectNoCAL073(t, cal073Diags(runIsHandledResetCheck(objBase, cfg, skipScope)))
}

func TestCAL073NilSafety(t *testing.T) {
	if diags := runIsHandledResetCheck(nil, nil, nil); len(diags) != 0 {
		t.Errorf("nil object must yield no diagnostics, got %+v", diags)
	}
	// nil cfg (default ParamSuffix "P") and nil fscope must not panic and
	// must still flag IsHandledP.
	src := cal073Subscriber("OnSubscriber@1", "VAR IsHandledP@1000 : Boolean", "",
		"      IsHandledP := FALSE;\n")
	obj, err := objectfile.Parse([]byte(src))
	if err != nil {
		t.Fatalf("objectfile.Parse: %v", err)
	}
	diags := cal073Diags(runIsHandledResetCheck(obj, nil, nil))
	if len(diags) != 1 {
		t.Fatalf("nil cfg/fscope: expected 1 CAL073, got %+v", diags)
	}
	expectOneCAL073(t, src, diags, "IsHandledP := FALSE;", "IsHandledP := FALSE", "IsHandledP", "OnSubscriber")
}
