package rules

import (
	"bytes"
	"strings"
	"testing"

	"prereviewcal/internal/config"
)

func cal040OnlyConfig() *config.Config {
	cfg := config.AllDisabled()
	cfg.SetRuleEnabled(config.RuleNumericIDUniqueness, true)
	return cfg
}

const cal040PageHeader = `OBJECT Page 50440 CAL040 Trigger Anchors
{
  OBJECT-PROPERTIES
  {
    Date=14.12.26;
  }
  PROPERTIES
  {
    PageType=Card;
    ActionList=ACTIONS
    {
`

const cal040PageFooter = `    }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`

func cal040Action(id, name string) string {
	return `      { ` + id + `;2 ;Action ; Name=` + name + `;
        OnAction=VAR GTDFuncsL@1101495000 : Codeunit 50011;
        BEGIN
          GTDFuncsL.Run();
        END;
      }
`
}

func TestCAL040SiblingActionTriggersHaveIndependentAnchors(t *testing.T) {
	first := cal040Action("1101495032", "ReSelectionGTD")
	second := cal040Action("1101495033", "ReturnSelectedGTD")
	base := cal040PageHeader + first + cal040PageFooter
	merged := cal040PageHeader + first + second + cal040PageFooter

	res, err := ProcessDiff([]byte(base), []byte(merged), cal040OnlyConfig(), nil)
	if err != nil {
		t.Fatalf("ProcessDiff: %v", err)
	}
	if !bytes.Equal(res.Output, []byte(merged)) {
		t.Fatalf("sibling OnAction anchors were incorrectly treated as duplicates:\n--- GOT ---\n%s\n--- WANT ---\n%s", res.Output, merged)
	}
	if n := countDiag(res.Diagnostics, config.RuleNumericIDUniqueness); n != 0 {
		t.Fatalf("expected no CAL040 diagnostics for independent triggers, got %+v", res.Diagnostics)
	}
}

func TestCAL040DuplicateAnchorsWithinTriggerRemainScoped(t *testing.T) {
	first := `      { 1101495032;2 ;Action ; Name=ReSelectionGTD;
        OnAction=VAR GTDFuncsL@1101495000 : Codeunit 50011;
                     MessageTxt@1101495000 : TextConst 'Hello';
        BEGIN
          GTDFuncsL.Run();
        END;
      }
`
	other := cal040Action("1101495033", "ReturnSelectedGTD")
	input := cal040PageHeader + first + other + cal040PageFooter
	wantFirst := strings.Replace(first, "MessageTxt@1101495000", "MessageTxt@1101495001", 1)
	want := cal040PageHeader + wantFirst + other + cal040PageFooter

	res, err := Process([]byte(input), cal040OnlyConfig(), nil)
	if err != nil {
		t.Fatalf("Process: %v", err)
	}
	if !bytes.Equal(res.Output, []byte(want)) {
		t.Fatalf("unexpected CAL040 output:\n--- GOT ---\n%s\n--- WANT ---\n%s", res.Output, want)
	}
	if n := countDiag(res.Diagnostics, config.RuleNumericIDUniqueness); n != 1 {
		t.Fatalf("expected exactly one CAL040 diagnostic, got %+v", res.Diagnostics)
	}
	d := res.Diagnostics[0]
	if d.Line != 14 || d.Message != "duplicate Anchor ID 1101495000 — renumbered to 1101495001" || !d.Fixed {
		t.Fatalf("unexpected CAL040 diagnostic: %+v", d)
	}

	res2, err := Process(res.Output, cal040OnlyConfig(), nil)
	if err != nil {
		t.Fatalf("second Process: %v", err)
	}
	if !bytes.Equal(res2.Output, res.Output) || countDiag(res2.Diagnostics, config.RuleNumericIDUniqueness) != 0 {
		t.Fatalf("CAL040 was not idempotent: output changed=%v diagnostics=%+v", !bytes.Equal(res2.Output, res.Output), res2.Diagnostics)
	}
}

const cal040ProcedureObject = `OBJECT Table 5305 CAL040 Procedure Parameters
{
  CODE
  {
    PROCEDURE CheckSetupDetail@2(OSynchUserSetup1@1002 : Record 5305) : Boolean;
    VAR
      OSynchDependency@1002 : Record 5311;
    BEGIN
      EXIT(TRUE);
    END;

    BEGIN
    END.
  }
}
`

func TestCAL040ProcedureParametersAndLocalsShareScope(t *testing.T) {
	base := strings.Replace(cal040ProcedureObject,
		"OSynchDependency@1002", "OSynchDependency@1003", 1)

	res, err := ProcessDiff([]byte(base), []byte(cal040ProcedureObject), cal040OnlyConfig(), nil)
	if err != nil {
		t.Fatalf("ProcessDiff: %v", err)
	}
	if !bytes.Equal(res.Output, []byte(base)) {
		t.Fatalf("unexpected parameter/local output:\n--- GOT ---\n%s\n--- WANT ---\n%s", res.Output, base)
	}
	if n := countDiag(res.Diagnostics, config.RuleNumericIDUniqueness); n != 1 {
		t.Fatalf("expected exactly one CAL040 diagnostic, got %+v", res.Diagnostics)
	}
	d := res.Diagnostics[0]
	if d.Line != 7 || d.Message != "duplicate Anchor ID 1002 — renumbered to 1003" || !d.Fixed {
		t.Fatalf("unexpected CAL040 diagnostic: %+v", d)
	}
	res2, err := ProcessDiff([]byte(base), res.Output, cal040OnlyConfig(), nil)
	if err != nil {
		t.Fatalf("second ProcessDiff: %v", err)
	}
	if !bytes.Equal(res2.Output, res.Output) || countDiag(res2.Diagnostics, config.RuleNumericIDUniqueness) != 0 {
		t.Fatalf("CAL040 was not idempotent: output changed=%v diagnostics=%+v", !bytes.Equal(res2.Output, res.Output), res2.Diagnostics)
	}
}

func TestCAL040ChangedParameterBeforeUntouchedLocal(t *testing.T) {
	base := strings.Replace(cal040ProcedureObject,
		"OSynchUserSetup1@1002", "OSynchUserSetup1@2002", 1)
	res, err := ProcessDiff([]byte(base), []byte(cal040ProcedureObject), cal040OnlyConfig(), nil)
	if err != nil {
		t.Fatalf("ProcessDiff: %v", err)
	}
	want := strings.Replace(cal040ProcedureObject,
		"OSynchUserSetup1@1002", "OSynchUserSetup1@1003", 1)
	if !bytes.Equal(res.Output, []byte(want)) {
		t.Fatalf("changed parameter should lose to untouched local:\n--- GOT ---\n%s\n--- WANT ---\n%s", res.Output, want)
	}
	if n := countDiag(res.Diagnostics, config.RuleNumericIDUniqueness); n != 1 ||
		res.Diagnostics[0].Line != 5 ||
		res.Diagnostics[0].Message != "duplicate Anchor ID 1002 — renumbered to 1003" {
		t.Fatalf("unexpected CAL040 diagnostics: %+v", res.Diagnostics)
	}
}

func TestCAL040ChangedParametersUseLocalMaximum(t *testing.T) {
	base := strings.Replace(cal040ProcedureObject, "OSynchDependency@1002", "OSynchDependency@1200", 1)
	merged := strings.Replace(base, "Record 5305)", "Record 5305; SecondP@1002 : Integer)", 1)

	res, err := ProcessDiff([]byte(base), []byte(merged), cal040OnlyConfig(), nil)
	if err != nil {
		t.Fatalf("ProcessDiff: %v", err)
	}
	want := strings.Replace(merged, "SecondP@1002", "SecondP@1201", 1)
	if !bytes.Equal(res.Output, []byte(want)) {
		t.Fatalf("unexpected parameter scope output:\n--- GOT ---\n%s\n--- WANT ---\n%s", res.Output, want)
	}
	if got := countDiag(res.Diagnostics, config.RuleNumericIDUniqueness); got != 1 ||
		res.Diagnostics[0].Message != "duplicate Anchor ID 1002 — renumbered to 1201" {
		t.Fatalf("expected max across parameters/locals, got %+v", res.Diagnostics)
	}
}

func TestCAL040ParametersWithoutLocalVars(t *testing.T) {
	// @1002 can also be the procedure ID and a parameter ID in another procedure.
	const input = `OBJECT Table 5305 CAL040 Parameters
{
  CODE
  {
    PROCEDURE First@1002(VAR A@1002 : Integer; B@1002 : Integer; C@1010 : Integer);
    BEGIN
    END;

    PROCEDURE Second@2(D@1002 : Integer);
    BEGIN
    END;

    BEGIN
    END.
  }
}
`
	res, err := Process([]byte(input), cal040OnlyConfig(), nil)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(input, "B@1002", "B@1011", 1)
	if string(res.Output) != want || countDiag(res.Diagnostics, config.RuleNumericIDUniqueness) != 1 {
		t.Fatalf("expected only B@1002 to change to B@1011: %+v\n%s", res.Diagnostics, res.Output)
	}
	res2, err := Process(res.Output, cal040OnlyConfig(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if string(res2.Output) != want || countDiag(res2.Diagnostics, config.RuleNumericIDUniqueness) != 0 {
		t.Fatalf("second pass changed independent declarations: %+v\n%s", res2.Diagnostics, res2.Output)
	}
}

func TestCAL040LeavesUntouchedDuplicateDeclarationsAlone(t *testing.T) {
	base := cal040ProcedureObject
	// Add a changed duplicate while leaving the existing parameter and local
	// lines unchanged; only declarations on changed lines may be edited.
	merged := strings.Replace(base,
		"OSynchDependency@1002 : Record 5311;", "OSynchDependency@1002 : Record 5311;\n      NewDependency@1002 : Record 5311;", 1)
	res, err := ProcessDiff([]byte(base), []byte(merged), cal040OnlyConfig(), nil)
	if err != nil {
		t.Fatalf("ProcessDiff: %v", err)
	}
	want := strings.Replace(merged, "NewDependency@1002", "NewDependency@1003", 1)
	if !bytes.Equal(res.Output, []byte(want)) {
		t.Fatalf("unexpected untouched declaration output:\n--- GOT ---\n%s\n--- WANT ---\n%s", res.Output, want)
	}
}
