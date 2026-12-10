package rules

import (
	"bytes"
	"strings"
	"testing"

	"prereviewcal/internal/config"
)

// cal041Config returns a config with ONLY CAL041 enabled (diff-mode behavior),
// optionally with a renameSuffix option for the rename scenarios.
func cal041Config(t *testing.T, renameSuffix string) *config.Config {
	t.Helper()
	cfg := config.AllDisabled()
	cfg.SetRuleEnabled(config.RuleDuplicateName, true)
	if renameSuffix != "" {
		js := `{"rules":{"CAL041":{"renameSuffix":"` + renameSuffix + `"}}}`
		merged, err := config.Parse([]byte(js))
		if err != nil {
			t.Fatalf("config.Parse: %v", err)
		}
		if merged.DuplicateRenameSuffix() != renameSuffix {
			t.Fatalf("renameSuffix not merged: %+v", merged.Rules[config.RuleDuplicateName])
		}
		rc := cfg.Rules[config.RuleDuplicateName]
		rc.RenameSuffix = renameSuffix
		cfg.Rules[config.RuleDuplicateName] = rc
	}
	return cfg
}

func findDiag(diags []Diagnostic, rule string, wantSub string) *Diagnostic {
	for i := range diags {
		if diags[i].Rule == rule && strings.Contains(diags[i].Message, wantSub) {
			return &diags[i]
		}
	}
	return nil
}

func countDiag(diags []Diagnostic, rule string) int {
	n := 0
	for _, d := range diags {
		if d.Rule == rule {
			n++
		}
	}
	return n
}

const cal041Header = `OBJECT Codeunit 50410 Cal041 Merge Dups
{
  OBJECT-PROPERTIES
  {
    Date=21.11.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=MERGE;
  }
  PROPERTIES
  {
  }
  CODE
  {
`

const cal041Footer = `
    BEGIN
    END.
  }
}
`

// cal041_duplicate_var_identical: both branch copies of the same local VAR
// declaration survive the merge -> the incoming duplicate is removed.
func TestCal041DuplicateVarIdentical(t *testing.T) {
	base := cal041Header + `    PROCEDURE DoWork@1();
    VAR
      Total@1000 : Integer;
    BEGIN
      Total := 1;
    END;
` + cal041Footer

	merged := cal041Header + `    PROCEDURE DoWork@1();
    VAR
      Total@1000 : Integer;
      Buffer@1001 : Text[50];
      Buffer@1002 : Text[50];
    BEGIN
      Total := 1;
      Buffer := 'x';
    END;
` + cal041Footer

	expected := cal041Header + `    PROCEDURE DoWork@1();
    VAR
      Total@1000 : Integer;
      Buffer@1001 : Text[50];
    BEGIN
      Total := 1;
      Buffer := 'x';
    END;
` + cal041Footer

	cfg := cal041Config(t, "")
	res, err := ProcessDiff([]byte(base), []byte(merged), cfg, nil)
	if err != nil {
		t.Fatalf("ProcessDiff: %v", err)
	}
	if !bytes.Equal(res.Output, []byte(expected)) {
		t.Fatalf("CAL041 identical-var output mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", res.Output, expected)
	}
	d := findDiag(res.Diagnostics, config.RuleDuplicateName, "duplicate declaration of 'Buffer' removed (local VAR of procedure 'DoWork')")
	if d == nil || !d.Fixed || d.Severity != SeverityInfo {
		t.Fatalf("expected fixed CAL041 removal diagnostic, got %+v", res.Diagnostics)
	}

	// Idempotent: processing the fixed file again must not change anything.
	res2, err := ProcessDiff([]byte(base), res.Output, cfg, nil)
	if err != nil {
		t.Fatalf("second ProcessDiff: %v", err)
	}
	if res2.Changed {
		t.Fatalf("CAL041 not idempotent:\n%s", res2.Output)
	}
}

// Global VAR copy of a baseline variable (same text, different @ID) is removed too.
func TestCal041DuplicateGlobalVarIdentical(t *testing.T) {
	base := cal041Header + `    VAR
      Shared@1000 : Code[20];

    PROCEDURE Use@1();
    BEGIN
      Shared := 'A';
    END;
` + cal041Footer

	merged := cal041Header + `    VAR
      Shared@1000 : Code[20];
      Shared@1001 : Code[20];

    PROCEDURE Use@1();
    BEGIN
      Shared := 'A';
    END;
` + cal041Footer

	cfg := cal041Config(t, "")
	res, err := ProcessDiff([]byte(base), []byte(merged), cfg, nil)
	if err != nil {
		t.Fatalf("ProcessDiff: %v", err)
	}
	out := string(res.Output)
	if strings.Contains(out, "Shared@1001") {
		t.Fatalf("expected incoming duplicate global removed, got:\n%s", out)
	}
	if findDiag(res.Diagnostics, config.RuleDuplicateName, "duplicate declaration of 'Shared' removed (global VAR)") == nil {
		t.Fatalf("expected CAL041 global removal diagnostic, got %+v", res.Diagnostics)
	}
}

// cal041_duplicate_var_conflict: same name, different types -> error in check,
// file stays byte-identical in fix mode (no renameSuffix configured).
func TestCal041DuplicateVarConflict(t *testing.T) {
	base := cal041Header + `    PROCEDURE DoWork@1();
    VAR
      Total@1000 : Integer;
    BEGIN
      Total := 1;
    END;
` + cal041Footer

	merged := cal041Header + `    PROCEDURE DoWork@1();
    VAR
      Total@1000 : Integer;
      Buffer@1001 : Text[50];
      Buffer@1002 : Integer;
    BEGIN
      Total := 1;
      Buffer := 'x';
    END;
` + cal041Footer

	cfg := cal041Config(t, "")
	res, err := ProcessDiff([]byte(base), []byte(merged), cfg, nil)
	if err != nil {
		t.Fatalf("ProcessDiff: %v", err)
	}
	if res.Changed {
		t.Fatalf("conflicting duplicates must not be auto-fixed without renameSuffix:\n%s", res.Output)
	}
	d := findDiag(res.Diagnostics, config.RuleDuplicateName, "duplicate declaration of 'Buffer' conflicts")
	if d == nil || d.Severity != SeverityError || d.Fixed {
		t.Fatalf("expected CAL041 error diagnostic, got %+v", res.Diagnostics)
	}
	if !strings.Contains(d.Message, "line") {
		t.Fatalf("expected conflict diagnostic to list the other location, got: %s", d.Message)
	}
}

// cal041_duplicate_func_identical_body: the second full copy of a merged
// procedure (same body up to case/whitespace/@ID) is removed entirely.
func TestCal041DuplicateFuncIdenticalBody(t *testing.T) {
	base := cal041Header + `    PROCEDURE DoWork@1();
    BEGIN
      Total := 1;
    END;
` + cal041Footer

	merged := cal041Header + `    PROCEDURE DoWork@1();
    BEGIN
      Helper();
    END;

    PROCEDURE Helper@1000();
    BEGIN
      MESSAGE('Hello');
    END;

    procedure helper@1001();
    begin
      message('hello');
    end;
` + cal041Footer

	expected := cal041Header + `    PROCEDURE DoWork@1();
    BEGIN
      Helper();
    END;

    PROCEDURE Helper@1000();
    BEGIN
      MESSAGE('Hello');
    END;
` + cal041Footer

	cfg := cal041Config(t, "")
	res, err := ProcessDiff([]byte(base), []byte(merged), cfg, nil)
	if err != nil {
		t.Fatalf("ProcessDiff: %v", err)
	}
	if !bytes.Equal(res.Output, []byte(expected)) {
		t.Fatalf("CAL041 identical-func output mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", res.Output, expected)
	}
	if findDiag(res.Diagnostics, config.RuleDuplicateName, "duplicate declaration of 'helper' removed (CODE section)") == nil {
		t.Fatalf("expected CAL041 proc removal diagnostic, got %+v", res.Diagnostics)
	}
}

// cal041_duplicate_func_conflict_renameSuffix: with rules.CAL041.renameSuffix="P"
// the incoming procedure is renamed and call sites inside diff-changed code are
// updated; references in untouched baseline code are kept + warned about.
func TestCal041DuplicateFuncConflictRenameSuffix(t *testing.T) {
	base := cal041Header + `    PROCEDURE RunCalc@2();
    BEGIN
      DoCalc(1);
    END;
` + cal041Footer

	merged := cal041Header + `    PROCEDURE RunCalc@2();
    BEGIN
      DoCalc(1);
    END;

    PROCEDURE DoCalc@1000(Value@1000 : Integer);
    BEGIN
      Value := Value + 1;
    END;

    PROCEDURE DoCalc@1001(Value@1000 : Integer);
    BEGIN
      Value := Value * 2;
    END;

    PROCEDURE Added@3();
    BEGIN
      DoCalc(5);
    END;
` + cal041Footer

	cfg := cal041Config(t, "P")
	res, err := ProcessDiff([]byte(base), []byte(merged), cfg, nil)
	if err != nil {
		t.Fatalf("ProcessDiff: %v", err)
	}
	out := string(res.Output)

	if !strings.Contains(out, "PROCEDURE DoCalcP@1001(Value@1000 : Integer);") {
		t.Errorf("expected incoming duplicate procedure renamed to DoCalcP, got:\n%s", out)
	}
	if !strings.Contains(out, "PROCEDURE DoCalc@1000(Value@1000 : Integer);") {
		t.Errorf("baseline-side procedure must stay intact, got:\n%s", out)
	}
	// Call site in the newly added procedure (diff-changed code) is updated.
	if !strings.Contains(out, "DoCalcP(5);") {
		t.Errorf("expected call in changed code updated to DoCalcP, got:\n%s", out)
	}
	// Call site in the untouched baseline procedure is never rewritten.
	if !strings.Contains(out, "      DoCalc(1);") || strings.Contains(out, "DoCalcP(1);") {
		t.Errorf("untouched baseline code must not be rewritten, got:\n%s", out)
	}
	if findDiag(res.Diagnostics, config.RuleDuplicateName, "renamed to 'DoCalcP'") == nil {
		t.Fatalf("expected CAL041 rename diagnostic, got %+v", res.Diagnostics)
	}
	if findDiag(res.Diagnostics, config.RuleDuplicateName, "outside diff-changed code") == nil {
		t.Fatalf("expected out-of-scope reference warning, got %+v", res.Diagnostics)
	}

	// Idempotent: a second diff-mode run over the fixed file changes nothing.
	res2, err := ProcessDiff([]byte(base), res.Output, cfg, nil)
	if err != nil {
		t.Fatalf("second ProcessDiff: %v", err)
	}
	if res2.Changed {
		t.Fatalf("CAL041 rename not idempotent:\n--- SECOND RUN ---\n%s", res2.Output)
	}
	if countDiag(res2.Diagnostics, config.RuleDuplicateName) != 0 {
		t.Fatalf("unexpected CAL041 diagnostics on second run: %+v", res2.Diagnostics)
	}
}

// With renameSuffix, a conflicting incoming GLOBAL is renamed; references in
// changed code are updated, baseline references are kept and warned about.
func TestCal041DuplicateVarConflictRenameSuffix(t *testing.T) {
	base := cal041Header + `    VAR
      Shared@1000 : Code[20];

    PROCEDURE Use@1();
    BEGIN
      Shared := 'A';
    END;
` + cal041Footer

	merged := cal041Header + `    VAR
      Shared@1000 : Code[20];
      Shared@1001 : Integer;

    PROCEDURE Use@1();
    BEGIN
      Shared := 'A';
    END;

    PROCEDURE Added@2();
    BEGIN
      Shared := 5;
    END;
` + cal041Footer

	cfg := cal041Config(t, "P")
	res, err := ProcessDiff([]byte(base), []byte(merged), cfg, nil)
	if err != nil {
		t.Fatalf("ProcessDiff: %v", err)
	}
	out := string(res.Output)
	if !strings.Contains(out, "SharedP@1001 : Integer;") {
		t.Errorf("expected incoming global renamed to SharedP, got:\n%s", out)
	}
	if !strings.Contains(out, "SharedP := 5;") {
		t.Errorf("expected reference in changed code updated, got:\n%s", out)
	}
	if !strings.Contains(out, "Shared := 'A';") || strings.Contains(out, "SharedP := 'A';") {
		t.Errorf("baseline reference must not be rewritten, got:\n%s", out)
	}
	if findDiag(res.Diagnostics, config.RuleDuplicateName, "outside diff-changed code") == nil {
		t.Fatalf("expected out-of-scope reference warning, got %+v", res.Diagnostics)
	}
}

// cal041_baseline_name_immutable: a duplicate that already exists in the
// untouched baseline version is never reported and never rewritten.
func TestCal041BaselineNameImmutable(t *testing.T) {
	base := cal041Header + `    VAR
      Shared@1000 : Integer;
      Shared@1001 : Integer;

    PROCEDURE Use@1();
    BEGIN
      Shared := 1;
    END;
` + cal041Footer

	// Merge only adds a new, unrelated procedure; the global duplicate is old.
	merged := cal041Header + `    VAR
      Shared@1000 : Integer;
      Shared@1001 : Integer;

    PROCEDURE Use@1();
    BEGIN
      Shared := 1;
    END;

    PROCEDURE AddedNew@2();
    BEGIN
      MESSAGE('hi');
    END;
` + cal041Footer

	cfg := cal041Config(t, "")
	res, err := ProcessDiff([]byte(base), []byte(merged), cfg, nil)
	if err != nil {
		t.Fatalf("ProcessDiff: %v", err)
	}
	if !bytes.Equal(res.Output, []byte(merged)) {
		t.Fatalf("baseline duplicates must stay untouched:\n%s", res.Output)
	}
	if countDiag(res.Diagnostics, config.RuleDuplicateName) != 0 {
		t.Fatalf("expected no CAL041 diagnostics for baseline duplicates, got %+v", res.Diagnostics)
	}

	// Same with renameSuffix configured: still nothing to do.
	res2, err := ProcessDiff([]byte(base), []byte(merged), cal041Config(t, "P"), nil)
	if err != nil {
		t.Fatalf("ProcessDiff(suffix): %v", err)
	}
	if res2.Changed || countDiag(res2.Diagnostics, config.RuleDuplicateName) != 0 {
		t.Fatalf("baseline duplicates must stay untouched even with renameSuffix: %+v", res2.Diagnostics)
	}
}

// Incoming local that shadows a global produces a warning only (rule 4).
func TestCal041ShadowGlobalWarningOnly(t *testing.T) {
	base := cal041Header + `    VAR
      Counter@1000 : Integer;

    PROCEDURE Use@1();
    BEGIN
      Counter := 1;
    END;
` + cal041Footer

	merged := cal041Header + `    VAR
      Counter@1000 : Integer;

    PROCEDURE Use@1();
    BEGIN
      Counter := 1;
    END;

    PROCEDURE Added@2();
    VAR
      Counter@1000 : Integer;
    BEGIN
      Counter := 2;
      Use();
    END;
` + cal041Footer

	cfg := cal041Config(t, "P") // shadowing is NEVER auto-fixed, suffix or not
	res, err := ProcessDiff([]byte(base), []byte(merged), cfg, nil)
	if err != nil {
		t.Fatalf("ProcessDiff: %v", err)
	}
	if res.Changed {
		t.Fatalf("shadowing must not modify the file:\n%s", res.Output)
	}
	d := findDiag(res.Diagnostics, config.RuleDuplicateName, "shadows global variable 'Counter'")
	if d == nil || d.Severity != SeverityWarning || d.Fixed {
		t.Fatalf("expected CAL041 shadow warning, got %+v", res.Diagnostics)
	}
}

// Duplicate locals inside an embedded trigger are handled too.
func TestCal041TriggerDuplicateVar(t *testing.T) {
	base := `OBJECT Table 50411 Cal041 Merge Trig
{
  OBJECT-PROPERTIES
  {
    Date=21.11.26;
  }
  PROPERTIES
  {
  }
  FIELDS
  {
    { 1   ;   ;Code          ;Code[20]        ;OnValidate=VAR
                                                                Buf@1000 : Text[50];
                                                              BEGIN
                                                                Buf := x;
                                                              END;
    }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`
	merged := `OBJECT Table 50411 Cal041 Merge Trig
{
  OBJECT-PROPERTIES
  {
    Date=21.11.26;
  }
  PROPERTIES
  {
  }
  FIELDS
  {
    { 1   ;   ;Code          ;Code[20]        ;OnValidate=VAR
                                                                Buf@1000 : Text[50];
                                                                Buf@1001 : Text[50];
                                                              BEGIN
                                                                Buf := x;
                                                              END;
    }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`
	cfg := cal041Config(t, "")
	res, err := ProcessDiff([]byte(base), []byte(merged), cfg, nil)
	if err != nil {
		t.Fatalf("ProcessDiff: %v", err)
	}
	out := string(res.Output)
	if !strings.Contains(out, "Buf@1000 : Text[50];") || strings.Contains(out, "Buf@1001") {
		t.Fatalf("expected trigger duplicate removed, got:\n%s", out)
	}
	if findDiag(res.Diagnostics, config.RuleDuplicateName, "removed (local VAR of trigger 'OnValidate')") == nil {
		t.Fatalf("expected CAL041 trigger removal diagnostic, got %+v", res.Diagnostics)
	}
}

// CAL041 is silent in full-file mode (no baseline to compare against).
func TestCal041SilentInFullFileMode(t *testing.T) {
	merged := cal041Header + `    PROCEDURE DoWork@1();
    VAR
      Buffer@1001 : Text[50];
      Buffer@1002 : Text[50];
    BEGIN
      Buffer := 'x';
    END;
` + cal041Footer

	cfg := cal041Config(t, "P")
	res, err := Process([]byte(merged), cfg, nil)
	if err != nil {
		t.Fatalf("Process: %v", err)
	}
	if res.Changed || countDiag(res.Diagnostics, config.RuleDuplicateName) != 0 {
		t.Fatalf("CAL041 must be a no-op without diff scope, changed=%v diags=%+v", res.Changed, res.Diagnostics)
	}
}

// Pure duplicate parameter removal: incoming duplicate parameters identical to a
// surviving parameter are removed (covering both trailing-';' and leading-';' cases).
func TestCal041PureDuplicateParamRemoved(t *testing.T) {
	base := cal041Header + `    PROCEDURE Run@1(First@1000 : Integer; Second@1001 : Code[20]);
    BEGIN
      First := 1;
    END;
` + cal041Footer

	// Incoming merge duplicates First (middle, trailing ';') and Second (last, preceding ';').
	merged := cal041Header + `    PROCEDURE Run@1(First@1000 : Integer; First@1002 : Integer; Second@1001 : Code[20]; Second@1003 : Code[20]);
    BEGIN
      First := 1;
    END;
` + cal041Footer

	res, err := ProcessDiff([]byte(base), []byte(merged), cal041Config(t, ""), nil)
	if err != nil {
		t.Fatalf("ProcessDiff: %v", err)
	}
	out := string(res.Output)
	if !strings.Contains(out, "First@1000 : Integer") || strings.Contains(out, "First@1002") {
		t.Fatalf("expected duplicate middle parameter First@1002 removed, got:\n%s", out)
	}
	if !strings.Contains(out, "Second@1001 : Code[20]") || strings.Contains(out, "Second@1003") {
		t.Fatalf("expected duplicate trailing parameter Second@1003 removed, got:\n%s", out)
	}
	if n := countDiag(res.Diagnostics, config.RuleDuplicateName); n != 2 {
		t.Fatalf("expected 2 CAL041 removal diagnostics for duplicate params, got %d: %+v", n, res.Diagnostics)
	}
	if findDiag(res.Diagnostics, config.RuleDuplicateName, "removed (parameters of procedure 'Run')") == nil {
		t.Fatalf("expected parameter removal diagnostic, got %+v", res.Diagnostics)
	}
}

// Global variable conflict rename updates references inside changed embedded triggers
// and warns without rewriting untouched triggers (exercises triggerRegion).
func TestCal041GlobalRenameUpdatesTriggerRefs(t *testing.T) {
	base := `OBJECT Table 50412 Cal041 Global Trigger Ref
{
  OBJECT-PROPERTIES
  {
    Date=21.11.26;
  }
  PROPERTIES
  {
  }
  FIELDS
  {
    { 1   ;   ;Code          ;Code[20]        ;OnValidate=BEGIN
                                                            Shared := 'A';
                                                          END;
    }
    { 2   ;   ;Amount        ;Integer         ;OnValidate=BEGIN
                                                            Amount := 1;
                                                          END;
    }
  }
  CODE
  {
    VAR
      Shared@1000 : Text[50];

    BEGIN
    END.
  }
}
`
	merged := `OBJECT Table 50412 Cal041 Global Trigger Ref
{
  OBJECT-PROPERTIES
  {
    Date=21.11.26;
  }
  PROPERTIES
  {
  }
  FIELDS
  {
    { 1   ;   ;Code          ;Code[20]        ;OnValidate=BEGIN
                                                            Shared := 'A';
                                                          END;
    }
    { 2   ;   ;Amount        ;Integer         ;OnValidate=BEGIN
                                                            Shared := 5;
                                                          END;
    }
  }
  CODE
  {
    VAR
      Shared@1000 : Text[50];
      Shared@1001 : Integer;

    BEGIN
    END.
  }
}
`
	res, err := ProcessDiff([]byte(base), []byte(merged), cal041Config(t, "P"), nil)
	if err != nil {
		t.Fatalf("ProcessDiff: %v", err)
	}
	out := string(res.Output)
	if !strings.Contains(out, "SharedP@1001 : Integer;") {
		t.Fatalf("expected incoming global renamed to SharedP, got:\n%s", out)
	}
	if !strings.Contains(out, "SharedP := 5;") {
		t.Fatalf("expected changed trigger reference updated to SharedP, got:\n%s", out)
	}
	if !strings.Contains(out, "Shared := 'A';") || strings.Contains(out, "SharedP := 'A';") {
		t.Fatalf("untouched baseline trigger reference must not be rewritten, got:\n%s", out)
	}
	if findDiag(res.Diagnostics, config.RuleDuplicateName, "outside diff-changed code") == nil {
		t.Fatalf("expected out-of-scope reference warning for untouched trigger, got %+v", res.Diagnostics)
	}
}
