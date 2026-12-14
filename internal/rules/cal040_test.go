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
