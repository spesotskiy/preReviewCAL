package rules

import (
	"strings"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/objectfile"
)

// onlyCAL057Config returns a config with every rule disabled except CAL057,
// proving the rule itself is check-only.
func onlyCAL057Config() *config.Config {
	cfg := config.AllDisabled()
	cfg.SetRuleEnabled(config.RuleUnusedLocalProc, true)
	return cfg
}

func cal057Diagnostics(diags []Diagnostic) []Diagnostic {
	var out []Diagnostic
	for _, d := range diags {
		if d.Rule == config.RuleUnusedLocalProc {
			out = append(out, d)
		}
	}
	return out
}

func warnCountFor(diags []Diagnostic, procName string) int {
	n := 0
	for _, d := range diags {
		if d.Rule == config.RuleUnusedLocalProc && strings.Contains(d.Message, "'"+procName+"'") {
			n++
		}
	}
	return n
}

const cal057DeadProcCU = `OBJECT Codeunit 50071 CAL057 Dead Local
{
  OBJECT-PROPERTIES
  {
    Date=28.11.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE Main@1();
    BEGIN
      MESSAGE('main');
    END;

    LOCAL PROCEDURE DeadHelper@2();
    BEGIN
      MESSAGE('never invoked');
    END;

    BEGIN
    END.
  }
}
`

// An unreferenced non-empty LOCAL PROCEDURE warns and the file stays untouched.
func TestCAL057UnusedLocalProcedureWarnsFileUnmodified(t *testing.T) {
	ws := testWorkspace(t)
	res, err := Process([]byte(cal057DeadProcCU), onlyCAL057Config(), ws)
	if err != nil {
		t.Fatal(err)
	}
	if res.Changed {
		t.Errorf("CAL057 must never modify the file, got:\n%s", string(res.Output))
	}
	diags := cal057Diagnostics(res.Diagnostics)
	if len(diags) != 1 {
		t.Fatalf("expected exactly one CAL057 diagnostic, got %v", diags)
	}
	d := diags[0]
	if d.Severity != SeverityWarning || d.Fixed {
		t.Errorf("expected unfixed warning, got %+v", d)
	}
	wantMsg := "local procedure 'DeadHelper' is declared but never used (AA0228)"
	if d.Message != wantMsg {
		t.Errorf("message = %q, want %q", d.Message, wantMsg)
	}
	wantLine := 0
	for i, line := range strings.Split(cal057DeadProcCU, "\n") {
		if strings.Contains(line, "LOCAL PROCEDURE DeadHelper") {
			wantLine = i + 1
			break
		}
	}
	if wantLine == 0 || d.Line != wantLine {
		t.Errorf("diagnostic line = %d, want %d", d.Line, wantLine)
	}
}

// Used LOCAL PROCEDUREs stay silent: called from another procedure, from an
// embedded trigger, via a qualified Rec.-call, and via Page ExternalRefs.
func TestCAL057UsedLocalProceduresSilent(t *testing.T) {
	ws := testWorkspace(t)

	t.Run("called from another procedure", func(t *testing.T) {
		src := `OBJECT Codeunit 50072 CAL057 Called
{
  OBJECT-PROPERTIES
  {
    Date=28.11.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE Main@1();
    BEGIN
      Helper();
    END;

    LOCAL PROCEDURE Helper@2();
    VAR
      XL@1000 : Integer;
    BEGIN
      XL := 1;
      MESSAGE('%1', XL);
    END;

    BEGIN
    END.
  }
}
`
		res, err := Process([]byte(src), onlyCAL057Config(), ws)
		if err != nil {
			t.Fatal(err)
		}
		if diags := cal057Diagnostics(res.Diagnostics); len(diags) != 0 {
			t.Errorf("referenced local procedure must not warn: %v", diags)
		}
	})

	t.Run("table embedded triggers and Rec qualification", func(t *testing.T) {
		src := `OBJECT Table 50073 CAL057 Trig Refs
{
  OBJECT-PROPERTIES
  {
    Date=28.11.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
    OnInsert=BEGIN
               TrigHelper;
             END;
  }
  FIELDS
  {
    { 1   ;   ;Entry No.           ;Integer        ;OnValidate=BEGIN
                                                        Rec.QualHelper;
                                                      END;
                                      }
  }
  CODE
  {
    LOCAL PROCEDURE TrigHelper@1();
    BEGIN
      MESSAGE('from OnInsert');
    END;

    LOCAL PROCEDURE QualHelper@2();
    BEGIN
      MESSAGE('qualified');
    END;

    BEGIN
    END.
  }
}
`
		res, err := Process([]byte(src), onlyCAL057Config(), ws)
		if err != nil {
			t.Fatal(err)
		}
		if diags := cal057Diagnostics(res.Diagnostics); len(diags) != 0 {
			t.Errorf("trigger-referenced local procedures must not warn: %v", diags)
		}
	})

	t.Run("page ExternalRefs", func(t *testing.T) {
		src := `OBJECT Page 50074 CAL057 Page Refs
{
  OBJECT-PROPERTIES
  {
    Date=28.11.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
    SourceTable=Table32;
  }
  CONTROLS
  {
    { 1   ;0   ;Container ;
                ContainerType=ContentArea }

    { 2   ;1   ;Field     ;
                SourceExpr=CalcDiscount }
  }
  CODE
  {
    LOCAL PROCEDURE CalcDiscount@1();
    BEGIN
      MESSAGE('expr');
    END;

    BEGIN
    END.
  }
}
`
		res, err := Process([]byte(src), onlyCAL057Config(), ws)
		if err != nil {
			t.Fatal(err)
		}
		if diags := cal057Diagnostics(res.Diagnostics); len(diags) != 0 {
			t.Errorf("ExternalRefs-referenced local procedure must not warn: %v", diags)
		}
	})
}

// A dead LOCAL PROCEDURE whose only call site is its own body (self-recursion)
// is still unused and must be warned.
func TestCAL057SelfRecursiveWarns(t *testing.T) {
	src := `OBJECT Codeunit 50075 CAL057 Self Recursive
{
  OBJECT-PROPERTIES
  {
    Date=28.11.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE Main@1();
    BEGIN
      MESSAGE('main');
    END;

    LOCAL PROCEDURE Loopy@2(NP@1000 : Integer) Result : Integer;
    BEGIN
      IF NP <= 0 THEN
        EXIT(0);
      EXIT(Loopy(NP - 1) + 1);
    END;

    BEGIN
    END.
  }
}
`
	res, err := Process([]byte(src), onlyCAL057Config(), testWorkspace(t))
	if err != nil {
		t.Fatal(err)
	}
	if res.Changed {
		t.Errorf("CAL057 must not modify the file:\n%s", string(res.Output))
	}
	if warnCountFor(res.Diagnostics, "Loopy") != 1 {
		t.Errorf("self-recursive unused procedure must warn, got %v", cal057Diagnostics(res.Diagnostics))
	}
	if warnCountFor(res.Diagnostics, "Main") != 0 {
		t.Errorf("global procedure must never warn:\n%v", res.Diagnostics)
	}
}

// Exclusions: event publishers/subscribers, [Test]/handler attributes, EVENT
// declarations and system trigger names are never flagged.
func TestCAL057ExclusionsSilent(t *testing.T) {
	src := `OBJECT Codeunit 50076 CAL057 Exclusions
{
  OBJECT-PROPERTIES
  {
    Date=28.11.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    [Integration]
    LOCAL PROCEDURE OnAfterCalc@10(XP@1000 : Integer);
    BEGIN
      MESSAGE('%1', XP);
    END;

    [Business]
    LOCAL PROCEDURE OnBeforePost@11(YP@1000 : Integer);
    BEGIN
      MESSAGE('%1', YP);
    END;

    [EventSubscriber(Codeunit,50076,OnAfterCalc)]
    LOCAL PROCEDURE HandleSub@12(XP@1000 : Integer);
    BEGIN
      MESSAGE('%1', XP);
    END;

    [Test]
    LOCAL PROCEDURE TestThing@13();
    BEGIN
      MESSAGE('assert');
    END;

    [MessageHandler]
    LOCAL PROCEDURE MsgEmptyHandler@14(VAR Msg@1000 : Text[1024]);
    BEGIN
      Msg := '';
    END;

    EVENT MyEvent@1002();

    LOCAL PROCEDURE OnRun@15();
    BEGIN
      MESSAGE('system trigger');
    END;

    BEGIN
    END.
  }
}
`
	res, err := Process([]byte(src), onlyCAL057Config(), testWorkspace(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"OnAfterCalc", "OnBeforePost", "HandleSub", "TestThing", "MsgEmptyHandler", "OnRun"} {
		if warnCountFor(res.Diagnostics, name) != 0 {
			t.Errorf("excluded procedure '%s' must not warn:\n%v", name, res.Diagnostics)
		}
	}
	if diags := cal057Diagnostics(res.Diagnostics); len(diags) != 0 {
		t.Errorf("no CAL057 diagnostics expected, got %v", diags)
	}
}

// Interaction with CAL001: with CAL001 enabled, an unreferenced empty LOCAL
// PROCEDURE is removed in pass 9 and CAL057 does not duplicate the report; with
// CAL001 disabled, CAL057 warns on the same procedure instead.
func TestCAL057CAL001Interaction(t *testing.T) {
	src := `OBJECT Codeunit 50077 CAL057 Vs CAL001
{
  OBJECT-PROPERTIES
  {
    Date=28.11.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE Main@1();
    BEGIN
      MESSAGE('main');
    END;

    LOCAL PROCEDURE EmptyDead@2();
    BEGIN
    END;

    BEGIN
    END.
  }
}
`
	ws := testWorkspace(t)

	t.Run("CAL001 removes, no duplicate warning", func(t *testing.T) {
		res, err := Process([]byte(src), config.Default(), ws)
		if err != nil {
			t.Fatal(err)
		}
		out := string(res.Output)
		if strings.Contains(out, "EmptyDead") {
			t.Errorf("CAL001 must still remove the empty unreferenced procedure:\n%s", out)
		}
		if warnCountFor(res.Diagnostics, "EmptyDead") != 0 {
			t.Errorf("removed procedure must not trigger a CAL057 warning:\n%v", res.Diagnostics)
		}
	})

	t.Run("CAL001 disabled, CAL057 warns on the empty procedure", func(t *testing.T) {
		cfg := onlyCAL057Config()
		res, err := Process([]byte(src), cfg, ws)
		if err != nil {
			t.Fatal(err)
		}
		if res.Changed {
			t.Errorf("CAL057-only run must not modify the file:\n%s", string(res.Output))
		}
		if warnCountFor(res.Diagnostics, "EmptyDead") != 1 {
			t.Errorf("expected CAL057 warning on unreferenced empty local procedure, got %v", cal057Diagnostics(res.Diagnostics))
		}
	})
}

// A disabled rule reports nothing at all.
func TestCAL057DisabledNoWarning(t *testing.T) {
	res, err := Process([]byte(cal057DeadProcCU), config.AllDisabled(), testWorkspace(t))
	if err != nil {
		t.Fatal(err)
	}
	if res.Changed {
		t.Errorf("all-disabled run must be lossless:\n%s", string(res.Output))
	}
	if diags := cal057Diagnostics(res.Diagnostics); len(diags) != 0 {
		t.Errorf("disabled CAL057 must not report: %v", diags)
	}
}

// Diff mode: an untouched legacy unused LOCAL PROCEDURE (ModeSkip) is not
// flagged, while a newly added unused one is.
func TestCAL057DiffModeScope(t *testing.T) {
	ws := testWorkspace(t)

	modified := `OBJECT Codeunit 50078 CAL057 Diff Scope
{
  OBJECT-PROPERTIES
  {
    Date=28.11.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE Main@1();
    BEGIN
      MESSAGE('v2');
    END;

    LOCAL PROCEDURE OldDead@2();
    BEGIN
      MESSAGE('legacy dead logic');
    END;

    LOCAL PROCEDURE NewDead@3();
    BEGIN
      MESSAGE('fresh dead logic');
    END;

    BEGIN
    END.
  }
}
`
	base := strings.Replace(modified, "MESSAGE('v2')", "MESSAGE('v1')", 1)
	base = strings.Replace(base, `
    LOCAL PROCEDURE NewDead@3();
    BEGIN
      MESSAGE('fresh dead logic');
    END;
`, "", 1)

	res, err := ProcessDiff([]byte(base), []byte(modified), config.Default(), ws)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(res.Output), "LOCAL PROCEDURE OldDead") {
		t.Errorf("untouched local procedure must stay in diff mode:\n%s", string(res.Output))
	}
	if warnCountFor(res.Diagnostics, "OldDead") != 0 {
		t.Errorf("untouched (ModeSkip) unused local procedure must not warn in diff mode:\n%v", res.Diagnostics)
	}
	if warnCountFor(res.Diagnostics, "NewDead") != 1 {
		t.Errorf("newly added unused local procedure must warn in diff mode:\n%v", cal057Diagnostics(res.Diagnostics))
	}
}

// Diff mode: the only unused LOCAL PROCEDURE is untouched (ModeSkip) while a
// public procedure is changed (ModeFull). Nothing may be reported.
func TestCAL057DiffOnlySkippedLocalNoDiagnostics(t *testing.T) {
	base := `OBJECT Codeunit 50079 CAL057 Skip Only Local
{
  OBJECT-PROPERTIES
  {
    Date=28.11.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE Main@1();
    BEGIN
      MESSAGE('v1');
    END;

    LOCAL PROCEDURE OldDead@2();
    BEGIN
      MESSAGE('legacy dead logic');
    END;

    BEGIN
    END.
  }
}
`
	modified := strings.Replace(base, "MESSAGE('v1')", "MESSAGE('v2')", 1)
	cfg := onlyCAL057Config()
	fscope, err := diffscope.Build([]byte(base), []byte(modified), cfg.Diff.MaxOldFunctionLines)
	if err != nil {
		t.Fatal(err)
	}
	if m := fscope.ProcScope(procDeclOf(t, modified, "OldDead")).Mode; m != diffscope.ModeSkip {
		t.Fatalf("untouched LOCAL procedure must be ModeSkip, got %v", m)
	}
	if m := fscope.ProcScope(procDeclOf(t, modified, "Main")).Mode; m != diffscope.ModeFull {
		t.Fatalf("changed public procedure must be ModeFull, got %v", m)
	}
	res, err := ProcessDiff([]byte(base), []byte(modified), cfg, testWorkspace(t))
	if err != nil {
		t.Fatal(err)
	}
	if diags := cal057Diagnostics(res.Diagnostics); len(diags) != 0 {
		t.Errorf("skipped unused LOCAL procedure must not warn, got %v", diags)
	}
}

// The reference-scan fast path: a file has candidates only while some LOCAL
// procedure is in a ModeFull unit.
func TestCAL057CandidatePredicate(t *testing.T) {
	obj, err := objectfile.Parse([]byte(cal057DeadProcCU))
	if err != nil {
		t.Fatal(err)
	}
	procs := obj.CodeSection().Procedures
	if !hasCAL057Candidate(procs, diffscope.FullFileScope()) {
		t.Error("full scope: unused LOCAL DeadHelper must be a candidate")
	}
	identical, err := diffscope.Build([]byte(cal057DeadProcCU), []byte(cal057DeadProcCU), config.Default().Diff.MaxOldFunctionLines)
	if err != nil {
		t.Fatal(err)
	}
	if hasCAL057Candidate(procs, identical) {
		t.Error("identical diff: every procedure is ModeSkip, so there must be no candidate")
	}
}

// Exact span and message key of the CAL057 warning on the procedure name.
func TestCAL057ExactSpanAndKey(t *testing.T) {
	res, err := Process([]byte(cal057DeadProcCU), onlyCAL057Config(), testWorkspace(t))
	if err != nil {
		t.Fatal(err)
	}
	diags := cal057Diagnostics(res.Diagnostics)
	if len(diags) != 1 {
		t.Fatalf("expected exactly one CAL057 diagnostic, got %v", diags)
	}
	d := diags[0]
	if d.Rule != config.RuleUnusedLocalProc || d.MessageKey != i18n.MsgCAL057UnusedLocalProc {
		t.Errorf("rule/key = %q/%q, want %q/%q", d.Rule, d.MessageKey, config.RuleUnusedLocalProc, i18n.MsgCAL057UnusedLocalProc)
	}
	wantStart := strings.Index(cal057DeadProcCU, "DeadHelper@2")
	if d.Start != wantStart || d.End != wantStart+len("DeadHelper") {
		t.Errorf("span = [%d,%d), want [%d,%d)", d.Start, d.End, wantStart, wantStart+len("DeadHelper"))
	}
	if got := cal057DeadProcCU[d.Start:d.End]; got != "DeadHelper" {
		t.Errorf("span text = %q, want %q", got, "DeadHelper")
	}
}

// A LOCAL procedure called only by another unused LOCAL procedure counts as
// referenced; only the outer, unreferenced one is reported.
func TestCAL057ChainOnlyOuterWarns(t *testing.T) {
	src := `OBJECT Codeunit 50080 CAL057 Chain
{
  OBJECT-PROPERTIES
  {
    Date=28.11.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE Main@1();
    BEGIN
      MESSAGE('main');
    END;

    LOCAL PROCEDURE Inner@2();
    BEGIN
      MESSAGE('inner');
    END;

    LOCAL PROCEDURE Outer@3();
    BEGIN
      Inner();
    END;

    BEGIN
    END.
  }
}
`
	res, err := Process([]byte(src), onlyCAL057Config(), testWorkspace(t))
	if err != nil {
		t.Fatal(err)
	}
	if warnCountFor(res.Diagnostics, "Outer") != 1 {
		t.Errorf("unreferenced outer local procedure must warn, got %v", cal057Diagnostics(res.Diagnostics))
	}
	if warnCountFor(res.Diagnostics, "Inner") != 0 {
		t.Errorf("local procedure called from another procedure must not warn, got %v", cal057Diagnostics(res.Diagnostics))
	}
}

// Without any candidate LOCAL procedure (only an event subscriber is LOCAL),
// the rule stays silent.
func TestCAL057OnlySubscriberLocalSilent(t *testing.T) {
	src := `OBJECT Codeunit 50081 CAL057 Only Subscriber
{
  OBJECT-PROPERTIES
  {
    Date=28.11.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE Main@1();
    BEGIN
      MESSAGE('main');
    END;

    [EventSubscriber(Codeunit,50076,OnAfterCalc)]
    LOCAL PROCEDURE HandleSub@2(XP@1000 : Integer);
    BEGIN
      MESSAGE('%1', XP);
    END;

    BEGIN
    END.
  }
}
`
	res, err := Process([]byte(src), onlyCAL057Config(), testWorkspace(t))
	if err != nil {
		t.Fatal(err)
	}
	if diags := cal057Diagnostics(res.Diagnostics); len(diags) != 0 {
		t.Errorf("event subscriber must not warn, got %v", diags)
	}
}
