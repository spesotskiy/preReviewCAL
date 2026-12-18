package rules

import (
	"fmt"
	"strings"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/objectfile"
)

func cal055Object(code string) string {
	return "OBJECT Codeunit 50055 CAL055 Events\n" +
		"{\n" +
		"  OBJECT-PROPERTIES\n" +
		"  {\n" +
		"    Date=28.11.26;\n" +
		"    Time=12:00:00;\n" +
		"    Modified=Yes;\n" +
		"    Version List=TEST;\n" +
		"  }\n" +
		"  PROPERTIES\n" +
		"  {\n" +
		"  }\n" +
		"  CODE\n" +
		"  {\n" +
		code +
		"    BEGIN\n" +
		"    END.\n" +
		"  }\n" +
		"}\n"
}

// cal055Config enables only CAL055 plus the extra rule codes.
func cal055Config(extra ...string) *config.Config {
	cfg := config.AllDisabled()
	cfg.SetRuleEnabled(config.RuleEventSignature, true)
	for _, code := range extra {
		cfg.SetRuleEnabled(code, true)
	}
	return cfg
}

// runCAL055 runs the CAL055 pass alone on src without a line map and returns
// its diagnostics and the edited file text.
func runCAL055(t *testing.T, cfg *config.Config, src string, fscope *diffscope.FileScope) ([]Diagnostic, string) {
	t.Helper()
	obj, err := objectfile.Parse([]byte(src))
	if err != nil {
		t.Fatalf("objectfile.Parse: %v", err)
	}
	edits, diags := runEventSignatureRule(obj, cfg, fscope, nil)
	return diags, string(obj.ApplyEdits(edits))
}

func cal055Diags(diags []Diagnostic) []Diagnostic {
	var out []Diagnostic
	for _, d := range diags {
		if d.Rule == config.RuleEventSignature {
			out = append(out, d)
		}
	}
	return out
}

// cal055LineOf returns the 1-based line of the first line containing substr.
func cal055LineOf(t *testing.T, src, substr string) int {
	t.Helper()
	for i, line := range strings.Split(src, "\n") {
		if strings.Contains(line, substr) {
			return i + 1
		}
	}
	t.Fatalf("substring %q not found in source", substr)
	return 0
}

func cal055CRLF(s string) string {
	return strings.ReplaceAll(s, "\n", "\r\n")
}

// wantFixedSubscriber checks an applied AA0207 diagnostic for procedure name.
func wantFixedSubscriber(t *testing.T, d Diagnostic, name string, line int) {
	t.Helper()
	if d.Rule != config.RuleEventSignature || d.Severity != SeverityInfo || !d.Fixed {
		t.Errorf("want fixed info CAL055 diagnostic, got %+v", d)
	}
	if d.Line != line {
		t.Errorf("Line = %d, want %d", d.Line, line)
	}
	if want := "declared event subscriber procedure '" + name + "' as LOCAL (AA0207)"; d.Message != want {
		t.Errorf("Message = %q, want %q", d.Message, want)
	}
	if want := "процедура — подписчик событий '" + name + "' объявлена как LOCAL (AA0207)"; d.LocalizedMessage("rus") != want {
		t.Errorf("LocalizedMessage(rus) = %q, want %q", d.LocalizedMessage("rus"), want)
	}
	if want := "event subscriber procedure '" + name + "' must be declared LOCAL (AA0207)"; d.ProblemMessage("enu") != want {
		t.Errorf("ProblemMessage(enu) = %q, want %q", d.ProblemMessage("enu"), want)
	}
	if want := "процедуру — подписчик событий '" + name + "' необходимо объявить как LOCAL (AA0207)"; d.ProblemMessage("rus") != want {
		t.Errorf("ProblemMessage(rus) = %q, want %q", d.ProblemMessage("rus"), want)
	}
}

// wantHandledWarning checks an unfixed LC0073 diagnostic for param in publisher.
func wantHandledWarning(t *testing.T, d Diagnostic, param, publisher string, line int) {
	t.Helper()
	if d.Rule != config.RuleEventSignature || d.Severity != SeverityWarning || d.Fixed {
		t.Errorf("want unfixed warning CAL055 diagnostic, got %+v", d)
	}
	if d.Line != line {
		t.Errorf("Line = %d, want %d", d.Line, line)
	}
	wantMsg := "handled parameter '" + param + "' in event publisher '" + publisher + "' must be passed by VAR (LC0073)"
	if d.Message != wantMsg {
		t.Errorf("Message = %q, want %q", d.Message, wantMsg)
	}
	wantRUS := "параметр-флаг '" + param + "' в издателе событий '" + publisher + "' должен передаваться через VAR (LC0073)"
	if d.LocalizedMessage("rus") != wantRUS {
		t.Errorf("LocalizedMessage(rus) = %q, want %q", d.LocalizedMessage("rus"), wantRUS)
	}
	if d.ProblemMessage("enu") != wantMsg {
		t.Errorf("ProblemMessage(enu) = %q, want %q", d.ProblemMessage("enu"), wantMsg)
	}
	if d.ProblemMessage("rus") != wantRUS {
		t.Errorf("ProblemMessage(rus) = %q, want %q", d.ProblemMessage("rus"), wantRUS)
	}
}

func TestCAL055AutoFixSubscriberLocal(t *testing.T) {
	src := cal055Object(
		"    [EventSubscriber(Codeunit,50055,OnMockAPIResponse,'',false,false)]\n" +
			"    PROCEDURE OnMockAPIResponse@10(CustomerNo@1000 : Code[20]);\n" +
			"    BEGIN\n" +
			"      MESSAGE('%1', CustomerNo);\n" +
			"    END;\n")
	want := cal055Object(
		"    [EventSubscriber(Codeunit,50055,OnMockAPIResponse,'',false,false)]\n" +
			"    LOCAL PROCEDURE OnMockAPIResponse@10(CustomerNo@1000 : Code[20]);\n" +
			"    BEGIN\n" +
			"      MESSAGE('%1', CustomerNo);\n" +
			"    END;\n")
	line := cal055LineOf(t, src, "PROCEDURE OnMockAPIResponse")

	res, err := Process([]byte(src), cal055Config(), nil)
	if err != nil {
		t.Fatalf("Process: %v", err)
	}
	if !res.Changed {
		t.Errorf("Changed = false, want true")
	}
	if string(res.Output) != want {
		t.Errorf("output mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", res.Output, want)
	}
	if len(res.Diagnostics) != 1 {
		t.Fatalf("expected exactly 1 diagnostic, got %d: %v", len(res.Diagnostics), res.Diagnostics)
	}
	d := res.Diagnostics[0]
	wantFixedSubscriber(t, d, "OnMockAPIResponse", line)
	if d.OriginalLine != line {
		t.Errorf("OriginalLine = %d, want %d", d.OriginalLine, line)
	}
	if res.HasWarnings() {
		t.Errorf("applied AA0207 fix must not count as a warning")
	}
	if got, want := d.Format("enu"), fmt.Sprintf("line %d: [CAL055] (fixed) declared event subscriber procedure 'OnMockAPIResponse' as LOCAL (AA0207)", line); got != want {
		t.Errorf("Format(enu) = %q, want %q", got, want)
	}
	if got, want := d.Format("rus"), fmt.Sprintf("строка %d: [CAL055] (исправлено) процедура — подписчик событий 'OnMockAPIResponse' объявлена как LOCAL (AA0207)", line); got != want {
		t.Errorf("Format(rus) = %q, want %q", got, want)
	}
	if got, want := d.FormatProblem("enu"), fmt.Sprintf("line %d: [CAL055] (fixable) event subscriber procedure 'OnMockAPIResponse' must be declared LOCAL (AA0207)", line); got != want {
		t.Errorf("FormatProblem(enu) = %q, want %q", got, want)
	}
	if got, want := d.FormatProblem("rus"), fmt.Sprintf("строка %d: [CAL055] (автоисправление) процедуру — подписчик событий 'OnMockAPIResponse' необходимо объявить как LOCAL (AA0207)", line); got != want {
		t.Errorf("FormatProblem(rus) = %q, want %q", got, want)
	}
}

func TestCAL055AutoFixMultipleSubscribersOnePass(t *testing.T) {
	src := cal055Object(
		"    [EventSubscriber(Codeunit,50055,OnAfterCalc)]\n" +
			"    PROCEDURE SubA@10(CustomerNo@1000 : Code[20]);\n" +
			"    BEGIN\n" +
			"      MESSAGE('%1', CustomerNo);\n" +
			"    END;\n" +
			"\n" +
			"    [EventSubscriber(Codeunit,50055,OnAfterPost)]\n" +
			"    LOCAL PROCEDURE SubLocal@11(CustomerNo@1000 : Code[20]);\n" +
			"    BEGIN\n" +
			"      MESSAGE('%1', CustomerNo);\n" +
			"    END;\n" +
			"\n" +
			"    [EventSubscriber(Codeunit,50055,OnAfterPost)]\n" +
			"    PROCEDURE SubB@12();\n" +
			"    BEGIN\n" +
			"    END;\n" +
			"\n" +
			"    PROCEDURE RegularProc@13(AmountP@1000 : Decimal);\n" +
			"    BEGIN\n" +
			"      MESSAGE('%1', AmountP);\n" +
			"    END;\n")
	want := cal055Object(
		"    [EventSubscriber(Codeunit,50055,OnAfterCalc)]\n" +
			"    LOCAL PROCEDURE SubA@10(CustomerNo@1000 : Code[20]);\n" +
			"    BEGIN\n" +
			"      MESSAGE('%1', CustomerNo);\n" +
			"    END;\n" +
			"\n" +
			"    [EventSubscriber(Codeunit,50055,OnAfterPost)]\n" +
			"    LOCAL PROCEDURE SubLocal@11(CustomerNo@1000 : Code[20]);\n" +
			"    BEGIN\n" +
			"      MESSAGE('%1', CustomerNo);\n" +
			"    END;\n" +
			"\n" +
			"    [EventSubscriber(Codeunit,50055,OnAfterPost)]\n" +
			"    LOCAL PROCEDURE SubB@12();\n" +
			"    BEGIN\n" +
			"    END;\n" +
			"\n" +
			"    PROCEDURE RegularProc@13(AmountP@1000 : Decimal);\n" +
			"    BEGIN\n" +
			"      MESSAGE('%1', AmountP);\n" +
			"    END;\n")

	res, err := Process([]byte(src), cal055Config(), nil)
	if err != nil {
		t.Fatalf("Process: %v", err)
	}
	if string(res.Output) != want {
		t.Errorf("output mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", res.Output, want)
	}
	diags := cal055Diags(res.Diagnostics)
	if len(diags) != 2 || len(res.Diagnostics) != 2 {
		t.Fatalf("expected exactly 2 CAL055 diagnostics, got %d (total %d): %v", len(diags), len(res.Diagnostics), res.Diagnostics)
	}
	wantFixedSubscriber(t, diags[0], "SubA", cal055LineOf(t, src, "PROCEDURE SubA"))
	wantFixedSubscriber(t, diags[1], "SubB", cal055LineOf(t, src, "PROCEDURE SubB"))
}

func TestCAL055AutoFixFormattingEdgeCases(t *testing.T) {
	const body = "    BEGIN\n    END;\n"
	const attr = "    [EventSubscriber(Codeunit,50055,OnAfterCalc)]\n"
	cases := []struct {
		name  string
		proc  string
		code  string
		want  string
		extra []string
		crlf  bool
	}{
		{
			name:  "lowercase keyword with CAL033 enabled",
			proc:  "SubLower",
			code:  attr + "    procedure SubLower@10();\n" + body,
			want:  attr + "    LOCAL PROCEDURE SubLower@10();\n" + body,
			extra: []string{config.RuleKeywordCasing},
		},
		{
			name: "lowercase keyword with CAL033 disabled",
			proc: "SubLower",
			code: attr + "    procedure SubLower@10();\n" + body,
			want: attr + "    LOCAL procedure SubLower@10();\n" + body,
		},
		{
			name: "attribute and PROCEDURE on one line",
			proc: "SubOneLine",
			code: "    [EventSubscriber(Codeunit,50055,OnAfterCalc)] PROCEDURE SubOneLine@10();\n" + body,
			want: "    [EventSubscriber(Codeunit,50055,OnAfterCalc)] LOCAL PROCEDURE SubOneLine@10();\n" + body,
		},
		{
			name: "comment between attribute and PROCEDURE",
			proc: "SubComment",
			code: attr + "    // binds OnAfterCalc\n    PROCEDURE SubComment@10();\n" + body,
			want: attr + "    // binds OnAfterCalc\n    LOCAL PROCEDURE SubComment@10();\n" + body,
		},
		{
			name: "several attributes",
			proc: "SubMulti",
			code: "    [TryFunction]\n" + attr + "    PROCEDURE SubMulti@10();\n" + body,
			want: "    [TryFunction]\n" + attr + "    LOCAL PROCEDURE SubMulti@10();\n" + body,
		},
		{
			name: "CRLF line endings preserved",
			proc: "SubCrlf",
			code: attr + "    PROCEDURE SubCrlf@10(CustomerNo@1000 : Code[20]);\n" + body,
			want: attr + "    LOCAL PROCEDURE SubCrlf@10(CustomerNo@1000 : Code[20]);\n" + body,
			crlf: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := cal055Object(tc.code)
			want := cal055Object(tc.want)
			if tc.crlf {
				src = cal055CRLF(src)
				want = cal055CRLF(want)
			}
			line := cal055LineOf(t, src, tc.proc+"@")

			res, err := Process([]byte(src), cal055Config(tc.extra...), nil)
			if err != nil {
				t.Fatalf("Process: %v", err)
			}
			if !res.Changed {
				t.Errorf("Changed = false, want true")
			}
			if string(res.Output) != want {
				t.Errorf("output mismatch:\n--- GOT ---\n%q\n--- WANT ---\n%q", res.Output, want)
			}
			diags := cal055Diags(res.Diagnostics)
			if len(diags) != 1 {
				t.Fatalf("expected exactly 1 CAL055 diagnostic, got %d: %v", len(diags), res.Diagnostics)
			}
			wantFixedSubscriber(t, diags[0], tc.proc, line)
			if diags[0].OriginalLine != line {
				t.Errorf("OriginalLine = %d, want %d", diags[0].OriginalLine, line)
			}

			res2, err := Process(res.Output, cal055Config(tc.extra...), nil)
			if err != nil {
				t.Fatalf("Process (second run): %v", err)
			}
			if res2.Changed || string(res2.Output) != string(res.Output) {
				t.Errorf("second run must be a no-op, Changed=%v", res2.Changed)
			}
			if n := len(cal055Diags(res2.Diagnostics)); n != 0 {
				t.Errorf("second run must report no CAL055, got %v", cal055Diags(res2.Diagnostics))
			}
		})
	}
}

func TestCAL055EmptySubscriberSurvivesPasses(t *testing.T) {
	src := cal055Object(
		"    [EventSubscriber(Codeunit,50055,OnAfterCalc)]\n" +
			"    PROCEDURE EmptySub@10(CustomerNo@1000 : Code[20]);\n" +
			"    BEGIN\n" +
			"    END;\n")
	want := cal055Object(
		"    [EventSubscriber(Codeunit,50055,OnAfterCalc)]\n" +
			"    LOCAL PROCEDURE EmptySub@10(CustomerNo@1000 : Code[20]);\n" +
			"    BEGIN\n" +
			"    END;\n")
	cfg := cal055Config(config.RuleUnusedLocalVar, config.RuleUnusedLocalProc)

	res, err := Process([]byte(src), cfg, nil)
	if err != nil {
		t.Fatalf("Process: %v", err)
	}
	if string(res.Output) != want {
		t.Errorf("first run output mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", res.Output, want)
	}
	if len(res.Diagnostics) != 1 {
		t.Fatalf("first run: expected only the CAL055 fix, got %v", res.Diagnostics)
	}
	wantFixedSubscriber(t, res.Diagnostics[0], "EmptySub", cal055LineOf(t, src, "PROCEDURE EmptySub"))

	res2, err := Process(res.Output, cfg, nil)
	if err != nil {
		t.Fatalf("Process (second run): %v", err)
	}
	if res2.Changed || string(res2.Output) != want {
		t.Errorf("second run must be a no-op, Changed=%v output:\n%s", res2.Changed, res2.Output)
	}
	if len(res2.Diagnostics) != 0 {
		t.Errorf("second run must report nothing (no CAL001/CAL057/CAL055), got %v", res2.Diagnostics)
	}
}

func TestCAL055StrictIdempotency(t *testing.T) {
	src := cal055Object(
		"    [EventSubscriber(Codeunit,50055,OnAfterCalc)]\n" +
			"    PROCEDURE SubA@10(CustomerNo@1000 : Code[20]);\n" +
			"    BEGIN\n" +
			"      MESSAGE('%1', CustomerNo);\n" +
			"    END;\n" +
			"\n" +
			"    [Integration]\n" +
			"    LOCAL PROCEDURE OnIntegration@11(VAR IsHandled@1000 : Boolean);\n" +
			"    BEGIN\n" +
			"    END;\n")
	cfg := cal055Config(config.RuleUnusedLocalVar, config.RuleUnusedLocalProc, config.RuleKeywordCasing)

	res, err := Process([]byte(src), cfg, nil)
	if err != nil {
		t.Fatalf("Process: %v", err)
	}
	if !res.Changed {
		t.Fatalf("first run: Changed = false, want true")
	}
	if len(cal055Diags(res.Diagnostics)) != 1 || !cal055Diags(res.Diagnostics)[0].Fixed {
		t.Fatalf("first run: expected exactly one applied CAL055 fix, got %v", res.Diagnostics)
	}

	res2, err := Process(res.Output, cfg, nil)
	if err != nil {
		t.Fatalf("Process (second run): %v", err)
	}
	if res2.Changed {
		t.Errorf("second run: Changed = true, want false")
	}
	if string(res2.Output) != string(res.Output) {
		t.Errorf("second run output must be byte-identical to first run output")
	}
	if n := len(cal055Diags(res2.Diagnostics)); n != 0 {
		t.Errorf("second run: expected 0 CAL055 diagnostics, got %v", cal055Diags(res2.Diagnostics))
	}
}

func TestCAL055WiredInDefaultPipeline(t *testing.T) {
	src := cal055Object(
		"    [EventSubscriber(Codeunit,50055,OnMockAPIResponse,'',false,false)]\n" +
			"    PROCEDURE OnMockAPIResponse@10(CustomerNo@1000 : Code[20]);\n" +
			"    BEGIN\n" +
			"      MESSAGE('%1', CustomerNo);\n" +
			"    END;\n")

	res, err := Process([]byte(src), config.Default(), nil)
	if err != nil {
		t.Fatalf("Process(default): %v", err)
	}
	if !strings.Contains(string(res.Output), "    LOCAL PROCEDURE OnMockAPIResponse@10(") {
		t.Errorf("default pipeline must insert LOCAL, got:\n%s", res.Output)
	}
	if n := len(cal055Diags(res.Diagnostics)); n != 1 || !cal055Diags(res.Diagnostics)[0].Fixed {
		t.Errorf("default pipeline: expected one applied CAL055 fix, got %v", cal055Diags(res.Diagnostics))
	}

	res2, err := Process(res.Output, config.Default(), nil)
	if err != nil {
		t.Fatalf("Process(default, second run): %v", err)
	}
	if n := len(cal055Diags(res2.Diagnostics)); n != 0 {
		t.Errorf("default pipeline second run: expected 0 CAL055 diagnostics, got %v", cal055Diags(res2.Diagnostics))
	}
}

func TestCAL055MixedSubscriberFixAndHandledWarning(t *testing.T) {
	src := cal055Object(
		"    [EventSubscriber(Codeunit,50055,OnAfterCalc)]\n" +
			"    PROCEDURE SubMixed@10(CustomerNo@1000 : Code[20]);\n" +
			"    BEGIN\n" +
			"      MESSAGE('%1', CustomerNo);\n" +
			"    END;\n" +
			"\n" +
			"    [Business]\n" +
			"    LOCAL PROCEDURE OnBusinessEvent@11(IsHandled@1000 : Boolean);\n" +
			"    BEGIN\n" +
			"    END;\n")
	want := cal055Object(
		"    [EventSubscriber(Codeunit,50055,OnAfterCalc)]\n" +
			"    LOCAL PROCEDURE SubMixed@10(CustomerNo@1000 : Code[20]);\n" +
			"    BEGIN\n" +
			"      MESSAGE('%1', CustomerNo);\n" +
			"    END;\n" +
			"\n" +
			"    [Business]\n" +
			"    LOCAL PROCEDURE OnBusinessEvent@11(IsHandled@1000 : Boolean);\n" +
			"    BEGIN\n" +
			"    END;\n")
	subLine := cal055LineOf(t, src, "PROCEDURE SubMixed")
	pubLine := cal055LineOf(t, src, "OnBusinessEvent@11")

	res, err := Process([]byte(src), cal055Config(), nil)
	if err != nil {
		t.Fatalf("Process: %v", err)
	}
	if string(res.Output) != want {
		t.Errorf("output mismatch (IsHandled must stay untouched):\n--- GOT ---\n%s\n--- WANT ---\n%s", res.Output, want)
	}
	if len(res.Diagnostics) != 2 {
		t.Fatalf("expected 2 CAL055 diagnostics, got %d: %v", len(res.Diagnostics), res.Diagnostics)
	}
	wantFixedSubscriber(t, res.Diagnostics[0], "SubMixed", subLine)
	wantHandledWarning(t, res.Diagnostics[1], "IsHandled", "OnBusinessEvent", pubLine)
	if !res.HasWarnings() {
		t.Errorf("unfixed LC0073 warning must count as a warning")
	}

	res2, err := Process(res.Output, cal055Config(), nil)
	if err != nil {
		t.Fatalf("Process (second run): %v", err)
	}
	if res2.Changed || string(res2.Output) != want {
		t.Errorf("second run must not edit the file, Changed=%v", res2.Changed)
	}
	if len(res2.Diagnostics) != 1 {
		t.Fatalf("second run: expected only the persistent LC0073 warning, got %v", res2.Diagnostics)
	}
	wantHandledWarning(t, res2.Diagnostics[0], "IsHandled", "OnBusinessEvent", pubLine)
}

func TestCAL055PublisherHandledMustBeVAR(t *testing.T) {
	src := cal055Object(
		"    [Integration]\n" +
			"    LOCAL PROCEDURE OnIntegrationEvent@10(VAR IsHandled@1000 : Boolean);\n" +
			"    BEGIN\n" +
			"    END;\n" +
			"\n" +
			"    [Business]\n" +
			"    LOCAL PROCEDURE OnBusinessEvent@11(IsHandled@1000 : Boolean);\n" +
			"    BEGIN\n" +
			"    END;\n" +
			"\n" +
			"    [IntegrationEvent(false, false)]\n" +
			"    LOCAL PROCEDURE OnAlIntegration@12(VAR Handled@1000 : Boolean; OtherP@1001 : Code[20]);\n" +
			"    BEGIN\n" +
			"    END;\n" +
			"\n" +
			"    [BusinessEvent(true)]\n" +
			"    LOCAL PROCEDURE OnAlBusiness@13(Handled@1000 : Boolean);\n" +
			"    BEGIN\n" +
			"    END;\n" +
			"\n" +
			"    [Integration]\n" +
			"    LOCAL PROCEDURE OnTypedEvents@14(IsHandledP@1000 : Boolean; VAR HandledL@1001 : Boolean; HandledBy@1002 : Code[50]; HandledDate@1003 : Date; SkipCheck@1004 : Boolean);\n" +
			"    BEGIN\n" +
			"    END;\n" +
			"\n" +
			"    PROCEDURE RegularProc@15(VAR IsHandled@1000 : Boolean; OtherHandled@1001 : Boolean);\n" +
			"    BEGIN\n" +
			"      IF OtherHandled THEN\n" +
			"        IsHandled := TRUE;\n" +
			"    END;\n")
	diags, out := runCAL055(t, cal055Config(), src, diffscope.FullFileScope())
	if out != src {
		t.Errorf("LC0073 must never edit the file")
	}
	if len(diags) != 3 {
		t.Fatalf("expected exactly 3 LC0073 diagnostics, got %d: %v", len(diags), diags)
	}
	wantHandledWarning(t, diags[0], "IsHandled", "OnBusinessEvent", cal055LineOf(t, src, "OnBusinessEvent@11"))
	wantHandledWarning(t, diags[1], "Handled", "OnAlBusiness", cal055LineOf(t, src, "OnAlBusiness@13"))
	wantHandledWarning(t, diags[2], "IsHandledP", "OnTypedEvents", cal055LineOf(t, src, "OnTypedEvents@14"))
}

func TestCAL055PublisherWarningOnlyReadOnly(t *testing.T) {
	src := cal055Object(
		"    [Integration]\n" +
			"    LOCAL PROCEDURE OnIntegration@11(IsHandled@1000 : Boolean);\n" +
			"    BEGIN\n" +
			"    END;\n")
	line := cal055LineOf(t, src, "OnIntegration@11")

	edits, _ := runEventSignatureRule(mustParseCAL055(t, src), cal055Config(), diffscope.FullFileScope(), nil)
	if len(edits) != 0 {
		t.Errorf("LC0073 must produce no SpanEdits, got %+v", edits)
	}

	res, err := Process([]byte(src), cal055Config(), nil)
	if err != nil {
		t.Fatalf("Process: %v", err)
	}
	if res.Changed {
		t.Errorf("Changed = true, want false")
	}
	if string(res.Output) != src {
		t.Errorf("output must be byte-identical to input")
	}
	if len(res.Diagnostics) != 1 {
		t.Fatalf("expected exactly 1 diagnostic, got %v", res.Diagnostics)
	}
	wantHandledWarning(t, res.Diagnostics[0], "IsHandled", "OnIntegration", line)
	if res.Diagnostics[0].OriginalLine != line {
		t.Errorf("OriginalLine = %d, want %d", res.Diagnostics[0].OriginalLine, line)
	}
	if !res.HasWarnings() {
		t.Errorf("unfixed LC0073 must count as a warning")
	}
}

func mustParseCAL055(t *testing.T, src string) *objectfile.ObjectFile {
	t.Helper()
	obj, err := objectfile.Parse([]byte(src))
	if err != nil {
		t.Fatalf("objectfile.Parse: %v", err)
	}
	return obj
}

func TestCAL055NoFalsePositives(t *testing.T) {
	cases := []struct {
		name string
		code string
	}{
		{
			name: "subscriber already LOCAL",
			code: "    [EventSubscriber(Codeunit,50055,OnAfterCalc)]\n" +
				"    LOCAL PROCEDURE SubLocal@10(CustomerNo@1000 : Code[20]);\n" +
				"    BEGIN\n" +
				"      MESSAGE('%1', CustomerNo);\n" +
				"    END;\n",
		},
		{
			name: "regular global procedure without attributes",
			code: "    PROCEDURE RegularProc@10(AmountP@1000 : Decimal);\n" +
				"    BEGIN\n" +
				"      MESSAGE('%1', AmountP);\n" +
				"    END;\n",
		},
		{
			name: "event publishers with VAR handled flags and no LOCAL",
			code: "    [Integration]\n" +
				"    PROCEDURE OnIntegration@10(VAR IsHandled@1000 : Boolean);\n" +
				"    BEGIN\n" +
				"    END;\n" +
				"\n" +
				"    [Business]\n" +
				"    PROCEDURE OnBusiness@11(VAR IsHandled@1000 : Boolean);\n" +
				"    BEGIN\n" +
				"    END;\n" +
				"\n" +
				"    [IntegrationEvent(false, false)]\n" +
				"    PROCEDURE OnAlIntegration@12(VAR Handled@1000 : Boolean);\n" +
				"    BEGIN\n" +
				"    END;\n" +
				"\n" +
				"    [BusinessEvent(true)]\n" +
				"    PROCEDURE OnAlBusiness@13(VAR Handled@1000 : Boolean);\n" +
				"    BEGIN\n" +
				"    END;\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := cal055Object(tc.code)
			res, err := Process([]byte(src), cal055Config(), nil)
			if err != nil {
				t.Fatalf("Process: %v", err)
			}
			if res.Changed || string(res.Output) != src {
				t.Errorf("must not edit the file, Changed=%v", res.Changed)
			}
			if n := len(cal055Diags(res.Diagnostics)); n != 0 {
				t.Errorf("expected 0 CAL055 diagnostics, got %v", cal055Diags(res.Diagnostics))
			}
		})
	}
}

func TestCAL055DisabledViaConfig(t *testing.T) {
	src := cal055Object(
		"    [EventSubscriber(Codeunit,50055,OnAfterCalc)]\n" +
			"    PROCEDURE SubNotLocal@10(CustomerNo@1000 : Code[20]);\n" +
			"    BEGIN\n" +
			"      MESSAGE('%1', CustomerNo);\n" +
			"    END;\n" +
			"\n" +
			"    [Integration]\n" +
			"    LOCAL PROCEDURE OnIntegration@11(IsHandled@1000 : Boolean);\n" +
			"    BEGIN\n" +
			"    END;\n")
	cfg := cal055Config()
	cfg.SetRuleEnabled(config.RuleEventSignature, false)

	edits, diags := runEventSignatureRule(mustParseCAL055(t, src), cfg, diffscope.FullFileScope(), nil)
	if len(edits) != 0 || len(diags) != 0 {
		t.Errorf("disabled CAL055 must not edit or report, got edits=%v diags=%v", edits, diags)
	}

	res, err := Process([]byte(src), cfg, nil)
	if err != nil {
		t.Fatalf("Process: %v", err)
	}
	if res.Changed || string(res.Output) != src {
		t.Errorf("disabled CAL055 must not edit the file")
	}
	if n := len(cal055Diags(res.Diagnostics)); n != 0 {
		t.Errorf("disabled CAL055 must not report, got %v", cal055Diags(res.Diagnostics))
	}
}

func TestCAL055DiffModes(t *testing.T) {
	const procBlock = "    [EventSubscriber(Codeunit,50055,OnAfterCalc)]\n" +
		"    PROCEDURE SubNotLocal@10(CustomerNo@1000 : Code[20]);\n" +
		"    BEGIN\n" +
		"      MESSAGE('%1', CustomerNo);\n" +
		"      MESSAGE('%1', CustomerNo);\n" +
		"      MESSAGE('%1', CustomerNo);\n" +
		"    END;\n"
	const otherProc = "    PROCEDURE RegularProc@12(AmountP@1000 : Decimal);\n" +
		"    BEGIN\n" +
		"      MESSAGE('%1', AmountP);\n" +
		"    END;\n"

	base := cal055Object(procBlock + "\n" + otherProc)

	t.Run("ModeSkip", func(t *testing.T) {
		curr := cal055Object(procBlock + "\n" +
			strings.Replace(otherProc, "'%1', AmountP", "'%2', AmountP", 1))
		fscope, err := diffscope.Build([]byte(base), []byte(curr), 1)
		if err != nil {
			t.Fatalf("diffscope.Build: %v", err)
		}
		diags, out := runCAL055(t, cal055Config(), curr, fscope)
		if len(diags) != 0 {
			t.Errorf("ModeSkip: untouched procedure must not report, got %v", diags)
		}
		if out != curr {
			t.Errorf("ModeSkip: untouched procedure must not be edited")
		}
	})

	t.Run("ModeFull_new_procedure", func(t *testing.T) {
		curr := cal055Object(procBlock + "\n" + otherProc)
		want := cal055Object(strings.Replace(procBlock, "    PROCEDURE SubNotLocal", "    LOCAL PROCEDURE SubNotLocal", 1) + "\n" + otherProc)
		fscope, err := diffscope.Build([]byte(cal055Object(otherProc)), []byte(curr), 1)
		if err != nil {
			t.Fatalf("diffscope.Build: %v", err)
		}
		diags, out := runCAL055(t, cal055Config(), curr, fscope)
		if out != want {
			t.Errorf("ModeFull: output mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", out, want)
		}
		if len(diags) != 1 {
			t.Fatalf("ModeFull: expected 1 diagnostic, got %d: %v", len(diags), diags)
		}
		wantFixedSubscriber(t, diags[0], "SubNotLocal", cal055LineOf(t, curr, "PROCEDURE SubNotLocal"))
	})

	t.Run("ModePartial_body_only", func(t *testing.T) {
		// Large existing procedure: only a body line changed (maxOldFunctionLines=1
		// forces ModePartial). Header untouched -> no report and no edit.
		curr := cal055Object(
			"    [EventSubscriber(Codeunit,50055,OnAfterCalc)]\n" +
				"    PROCEDURE SubNotLocal@10(CustomerNo@1000 : Code[20]);\n" +
				"    BEGIN\n" +
				"      MESSAGE('%1', CustomerNo);\n" +
				"      MESSAGE('%X', CustomerNo);\n" +
				"      MESSAGE('%1', CustomerNo);\n" +
				"    END;\n" +
				"\n" + otherProc)
		fscope, err := diffscope.Build([]byte(base), []byte(curr), 1)
		if err != nil {
			t.Fatalf("diffscope.Build: %v", err)
		}
		diags, out := runCAL055(t, cal055Config(), curr, fscope)
		if len(diags) != 0 {
			t.Errorf("ModePartial body-only: must not report, got %v", diags)
		}
		if out != curr {
			t.Errorf("ModePartial body-only: must not be edited")
		}
	})

	t.Run("ModePartial_header_changed", func(t *testing.T) {
		// Same large procedure, but the parameter type in the header changed
		// -> reportable and auto-fixed.
		curr := cal055Object(
			"    [EventSubscriber(Codeunit,50055,OnAfterCalc)]\n" +
				"    PROCEDURE SubNotLocal@10(CustomerNo@1000 : Code[30]);\n" +
				"    BEGIN\n" +
				"      MESSAGE('%1', CustomerNo);\n" +
				"      MESSAGE('%1', CustomerNo);\n" +
				"      MESSAGE('%1', CustomerNo);\n" +
				"    END;\n" +
				"\n" + otherProc)
		want := cal055Object(
			"    [EventSubscriber(Codeunit,50055,OnAfterCalc)]\n" +
				"    LOCAL PROCEDURE SubNotLocal@10(CustomerNo@1000 : Code[30]);\n" +
				"    BEGIN\n" +
				"      MESSAGE('%1', CustomerNo);\n" +
				"      MESSAGE('%1', CustomerNo);\n" +
				"      MESSAGE('%1', CustomerNo);\n" +
				"    END;\n" +
				"\n" + otherProc)
		fscope, err := diffscope.Build([]byte(base), []byte(curr), 1)
		if err != nil {
			t.Fatalf("diffscope.Build: %v", err)
		}
		diags, out := runCAL055(t, cal055Config(), curr, fscope)
		if out != want {
			t.Errorf("ModePartial header-changed: output mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", out, want)
		}
		if len(diags) != 1 {
			t.Fatalf("ModePartial header-changed: expected 1 diagnostic, got %d: %v", len(diags), diags)
		}
		wantFixedSubscriber(t, diags[0], "SubNotLocal", cal055LineOf(t, curr, "PROCEDURE SubNotLocal"))
	})
}

// TestCAL055DiffLineMapAfterEarlierShift checks that the diff-scope lookup maps
// lines through lineMap: CAL001 removes two lines above the subscriber before
// CAL055 runs, so its header is at a different line in the current buffer than
// in the input, yet it must still be reported and fixed.
func TestCAL055DiffLineMapAfterEarlierShift(t *testing.T) {
	base := cal055Object(
		"    PROCEDURE RegularProc@12(AmountP@1000 : Decimal);\n" +
			"    BEGIN\n" +
			"      MESSAGE('%1', AmountP);\n" +
			"    END;\n" +
			"\n" +
			"    [EventSubscriber(Codeunit,50055,OnAfterCalc)]\n" +
			"    PROCEDURE SubShift@10(CustomerNo@1000 : Code[20]);\n" +
			"    BEGIN\n" +
			"      MESSAGE('%1', CustomerNo);\n" +
			"      MESSAGE('%1', CustomerNo);\n" +
			"    END;\n")
	curr := cal055Object(
		"    PROCEDURE RegularProc@12(AmountP@1000 : Decimal);\n" +
			"    VAR\n" +
			"      UnusedTmp@1001 : Integer;\n" +
			"    BEGIN\n" +
			"      MESSAGE('%1', AmountP);\n" +
			"    END;\n" +
			"\n" +
			"    [EventSubscriber(Codeunit,50055,OnAfterCalc)]\n" +
			"    PROCEDURE SubShift@10(CustomerNo@1000 : Code[30]);\n" +
			"    BEGIN\n" +
			"      MESSAGE('%1', CustomerNo);\n" +
			"      MESSAGE('%1', CustomerNo);\n" +
			"    END;\n")
	want := cal055Object(
		"    PROCEDURE RegularProc@12(AmountP@1000 : Decimal);\n" +
			"    BEGIN\n" +
			"      MESSAGE('%1', AmountP);\n" +
			"    END;\n" +
			"\n" +
			"    [EventSubscriber(Codeunit,50055,OnAfterCalc)]\n" +
			"    LOCAL PROCEDURE SubShift@10(CustomerNo@1000 : Code[30]);\n" +
			"    BEGIN\n" +
			"      MESSAGE('%1', CustomerNo);\n" +
			"      MESSAGE('%1', CustomerNo);\n" +
			"    END;\n")

	cfg := cal055Config(config.RuleUnusedLocalVar)
	cfg.Diff.MaxOldFunctionLines = 1
	res, err := ProcessDiff([]byte(base), []byte(curr), cfg, nil)
	if err != nil {
		t.Fatalf("ProcessDiff: %v", err)
	}
	if string(res.Output) != want {
		t.Errorf("output mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", res.Output, want)
	}
	diags := cal055Diags(res.Diagnostics)
	if len(diags) != 1 {
		t.Fatalf("expected exactly 1 CAL055 diagnostic, got %d: %v", len(diags), res.Diagnostics)
	}
	d := diags[0]
	wantFixedSubscriber(t, d, "SubShift", cal055LineOf(t, want, "PROCEDURE SubShift"))
	if got, wantOrig := d.OriginalLine, cal055LineOf(t, curr, "PROCEDURE SubShift"); got != wantOrig {
		t.Errorf("OriginalLine = %d, want %d (input line)", got, wantOrig)
	}
}

func TestCAL055HeaderStartsWithProcedure(t *testing.T) {
	cases := []struct {
		code  string
		start int
		want  bool
	}{
		{"PROCEDURE Sub@1();", 0, true},
		{"procedure Sub@1();", 0, true},
		{"  Procedure Sub@1();", 2, true},
		{"PROCEDURE", 0, true},
		{"PROCEDUREX Sub@1();", 0, false},
		{"PROCEDURE_X Sub@1();", 0, false},
		{"LOCAL PROCEDURE Sub@1();", 0, false},
		{"EVENT Sub@1();", 0, false},
		{"PROC Sub@1();", 0, false},
		{"PROCEDURE Sub@1();", -1, false},
		{"PROCEDURE Sub@1();", 100, false},
	}
	for _, tc := range cases {
		if got := headerStartsWithProcedure(tc.code, tc.start); got != tc.want {
			t.Errorf("headerStartsWithProcedure(%q, %d) = %v, want %v", tc.code, tc.start, got, tc.want)
		}
	}
}
