package rules

import (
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

func runCAL055(t *testing.T, src string, fscope *diffscope.FileScope) []Diagnostic {
	t.Helper()
	obj, err := objectfile.Parse([]byte(src))
	if err != nil {
		t.Fatalf("objectfile.Parse: %v", err)
	}
	return runEventSignatureCheck(obj, config.Default(), fscope)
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

func expectCAL055(t *testing.T, diags []Diagnostic, substr string) {
	t.Helper()
	for _, d := range diags {
		if strings.Contains(d.Message, substr) {
			if d.Severity != SeverityWarning || d.Fixed {
				t.Errorf("diagnostic %q must be an unfixed warning, got %+v", substr, d)
			}
			if d.Line < 1 {
				t.Errorf("diagnostic %q has bad line %d", substr, d.Line)
			}
			return
		}
	}
	t.Errorf("expected CAL055 diagnostic containing %q, got %d diagnostics: %v", substr, len(diags), diags)
}

func TestCAL055SubscriberMustBeLocal(t *testing.T) {
	src := cal055Object(
		"    [EventSubscriber(Codeunit,50055,OnAfterCalc)]\n" +
			"    PROCEDURE SubNotLocal@10(CustomerNo@1000 : Code[20]);\n" +
			"    BEGIN\n" +
			"      MESSAGE('%1', CustomerNo);\n" +
			"    END;\n" +
			"\n" +
			"    [EventSubscriber(Codeunit,50055,OnAfterCalc)]\n" +
			"    LOCAL PROCEDURE SubLocal@11(CustomerNo@1000 : Code[20]);\n" +
			"    BEGIN\n" +
			"      MESSAGE('%1', CustomerNo);\n" +
			"    END;\n" +
			"\n" +
			"    PROCEDURE RegularProc@12(AmountP@1000 : Decimal);\n" +
			"    BEGIN\n" +
			"      MESSAGE('%1', AmountP);\n" +
			"    END;\n")
	diags := runCAL055(t, src, diffscope.FullFileScope())
	if len(diags) != 1 {
		t.Fatalf("expected exactly 1 CAL055 diagnostic, got %d: %v", len(diags), diags)
	}
	expectCAL055(t, diags, "event subscriber procedure 'SubNotLocal' must be declared LOCAL (AA0207)")
	if strings.Contains(diags[0].Message, "SubLocal") || strings.Contains(diags[0].Message, "RegularProc") {
		t.Errorf("unexpected target in diagnostic: %v", diags[0])
	}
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
	diags := runCAL055(t, src, diffscope.FullFileScope())
	if len(diags) != 3 {
		t.Fatalf("expected exactly 3 CAL055 diagnostics, got %d: %v", len(diags), diags)
	}
	expectCAL055(t, diags, "handled parameter 'IsHandled' in event publisher 'OnBusinessEvent' must be passed by VAR (LC0073)")
	expectCAL055(t, diags, "handled parameter 'Handled' in event publisher 'OnAlBusiness' must be passed by VAR (LC0073)")
	expectCAL055(t, diags, "handled parameter 'IsHandledP' in event publisher 'OnTypedEvents' must be passed by VAR (LC0073)")
	// 'OtherHandled' is on a regular (non-publisher) procedure: must NOT warn.
	for _, d := range diags {
		if strings.Contains(d.Message, "OtherHandled") {
			t.Errorf("non-publisher procedure parameter must not warn (LC0073): %v", d)
		}
		if strings.Contains(d.Message, "HandledBy") || strings.Contains(d.Message, "HandledDate") || strings.Contains(d.Message, "SkipCheck") {
			t.Errorf("non-handled or non-Boolean parameter must not warn (LC0073): %v", d)
		}
		if strings.Contains(d.Message, "'IsHandled' in event publisher 'OnIntegrationEvent'") ||
			strings.Contains(d.Message, "'Handled' in event publisher 'OnAlIntegration'") ||
			strings.Contains(d.Message, "'HandledL'") {
			t.Errorf("VAR handled flag must not warn (LC0073): %v", d)
		}
	}
}

func TestCAL055DisabledViaConfig(t *testing.T) {
	src := cal055Object(
		"    [EventSubscriber(Codeunit,50055,OnAfterCalc)]\n" +
			"    PROCEDURE SubNotLocal@10(CustomerNo@1000 : Code[20]);\n" +
			"    BEGIN\n" +
			"      MESSAGE('%1', CustomerNo);\n" +
			"    END;\n")
	obj, err := objectfile.Parse([]byte(src))
	if err != nil {
		t.Fatalf("objectfile.Parse: %v", err)
	}
	cfg := config.Default()
	cfg.SetRuleEnabled(config.RuleEventSignature, false)
	if diags := runEventSignatureCheck(obj, cfg, diffscope.FullFileScope()); len(diags) != 0 {
		t.Errorf("disabled CAL055 must not report, got %v", diags)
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
		// SubNotLocal untouched; only the other procedure changed.
		curr := cal055Object(procBlock + "\n" +
			strings.Replace(otherProc, "'%1', AmountP", "'%2', AmountP", 1))
		fscope, err := diffscope.Build([]byte(base), []byte(curr), 1)
		if err != nil {
			t.Fatalf("diffscope.Build: %v", err)
		}
		if diags := runCAL055(t, curr, fscope); len(diags) != 0 {
			t.Errorf("ModeSkip: untouched procedure must not report, got %v", diags)
		}
	})

	t.Run("ModeFull_new_procedure", func(t *testing.T) {
		// SubNotLocal is new in the diff: ModeFull -> always report.
		curr := cal055Object(procBlock + "\n" + otherProc)
		fscope, err := diffscope.Build([]byte(cal055Object(otherProc)), []byte(curr), 1)
		if err != nil {
			t.Fatalf("diffscope.Build: %v", err)
		}
		diags := runCAL055(t, curr, fscope)
		if len(diags) != 1 {
			t.Fatalf("ModeFull: expected 1 diagnostic, got %d: %v", len(diags), diags)
		}
		expectCAL055(t, diags, "(AA0207)")
	})

	t.Run("ModePartial_body_only", func(t *testing.T) {
		// Large existing procedure: only a body line changed (maxOldFunctionLines=1
		// forces ModePartial). Header untouched -> no report.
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
		if diags := runCAL055(t, curr, fscope); len(diags) != 0 {
			t.Errorf("ModePartial body-only: must not report, got %v", diags)
		}
	})

	t.Run("ModePartial_header_changed", func(t *testing.T) {
		// Same large procedure but the header line changed -> report.
		curr := cal055Object(
			"    [EventSubscriber(Codeunit,50055,OnAfterCalc)]\n" +
				"    PROCEDURE SubNotLocal@15(CustomerNo@1000 : Code[20]);\n" +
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
		diags := runCAL055(t, curr, fscope)
		if len(diags) != 1 {
			t.Fatalf("ModePartial header-changed: expected 1 diagnostic, got %d: %v", len(diags), diags)
		}
		expectCAL055(t, diags, "(AA0207)")
	})
}

func TestCAL055ProcessReadOnlyAndWired(t *testing.T) {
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

	// CAL055 only (everything else disabled): strictly check-only, no byte changes.
	cfg := config.AllDisabled()
	cfg.SetRuleEnabled(config.RuleEventSignature, true)
	obj, err := objectfile.Parse([]byte(src))
	if err != nil {
		t.Fatalf("objectfile.Parse: %v", err)
	}
	diags := runEventSignatureCheck(obj, cfg, diffscope.FullFileScope())
	if len(diags) != 2 {
		t.Fatalf("expected 2 CAL055 diagnostics, got %d: %v", len(diags), diags)
	}
	expectCAL055(t, diags, "(AA0207)")
	expectCAL055(t, diags, "(LC0073)")

	res, err := Process([]byte(src), cfg, nil)
	if err != nil {
		t.Fatalf("Process: %v", err)
	}
	if res.Changed {
		t.Errorf("CAL055 must never modify file bytes (Changed=true)")
	}
	if string(res.Output) != src {
		t.Errorf("CAL055 must never modify file bytes (output differs)")
	}
	if d := cal055Diags(res.Diagnostics); len(d) != 2 {
		t.Errorf("Process must surface CAL055 warnings, got %v", d)
	}

	// Default config: rule is enabled by default and wired into the final pass.
	resDef, err := Process([]byte(src), config.Default(), nil)
	if err != nil {
		t.Fatalf("Process(default): %v", err)
	}
	if len(cal055Diags(resDef.Diagnostics)) != 2 {
		t.Errorf("default config must report CAL055, got %v", cal055Diags(resDef.Diagnostics))
	}
}
