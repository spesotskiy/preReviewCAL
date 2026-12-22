package rules

import (
	"bytes"
	"strings"
	"testing"

	"prereviewcal/internal/config"
)

func TestEngineCAL015AndCAL070FixAndAnalyzeModes(t *testing.T) {
	src := strings.Join([]string{
		"OBJECT Table 50996 Engine Wave5",
		"{",
		"  OBJECT-PROPERTIES",
		"  {",
		"    Date=18.12.26;",
		"    Time=12:00:00;",
		"    Modified=Yes;",
		"    Version List=TEST;",
		"  }",
		"  PROPERTIES",
		"  {",
		"  }",
		"  FIELDS",
		"  {",
		"    { 1   ;   ;PK                  ;Code20         }",
		"    { 20  ;   ;Balance             ;Decimal        ;FieldClass=FlowField;SumByField=PK }",
		"  }",
		"  KEYS",
		"  {",
		"    {    ;PK                                      ;Clustered=Yes }",
		"  }",
		"  CODE",
		"  {",
		"    PROCEDURE Work@1();",
		"    VAR",
		"      IntL@1000 : Integer;",
		"      CustL@1001 : Record 50996;",
		"    BEGIN",
		"      IntL := 1;",
		"      CustL.Balance := 0;",
		"    END;",
		"",
		"    BEGIN",
		"    END.",
		"  }",
		"}",
		"",
	}, "\r\n")

	// With autoFix off, CAL015 is informational and CAL070 remains a warning.
	cfg := config.AllDisabled()
	cfg.SetRuleEnabled(config.RuleLocalVarOrder, true)
	cfg.SetRuleEnabled(config.RuleFlowFieldAssign, true)
	res, err := Process([]byte(src), cfg, nil)
	if err != nil {
		t.Fatalf("Process default: %v", err)
	}
	if res.Changed {
		t.Errorf("expected Changed=false when CAL015 autoFix=false")
	}
	var got15, got70 int
	for _, d := range res.Diagnostics {
		switch d.Rule {
		case config.RuleLocalVarOrder:
			got15++
			if d.Fixed || d.Severity != SeverityInfo || !d.HasRange() {
				t.Errorf("CAL015 default diag = %+v", d)
			}
		case config.RuleFlowFieldAssign:
			got70++
			if d.Fixed || d.Severity != SeverityWarning || !d.HasRange() {
				t.Errorf("CAL070 diag = %+v", d)
			}
		}
	}
	if got15 != 1 || got70 != 1 {
		t.Fatalf("got CAL015=%d CAL070=%d, want 1 and 1", got15, got70)
	}

	// With autoFix on, both Quick Fix and Fix All must match ModeFix.
	yes := true
	rc := cfg.Rules[config.RuleLocalVarOrder]
	rc.AutoFix = &yes
	cfg.Rules[config.RuleLocalVarOrder] = rc

	analyzeRes, err := ProcessWithOptions([]byte(src), cfg, nil, ProcessOptions{Mode: ModeAnalyze})
	if err != nil {
		t.Fatalf("ProcessWithOptions ModeAnalyze: %v", err)
	}
	if analyzeRes.Changed || !bytes.Equal(analyzeRes.Output, []byte(src)) {
		t.Fatalf("ModeAnalyze mutated output")
	}
	var cal015FixEdits []TextEdit
	for _, d := range analyzeRes.Diagnostics {
		if d.Rule == config.RuleLocalVarOrder {
			if d.Fixed || d.Severity != SeverityInfo || !d.HasRange() {
				t.Errorf("CAL015 ModeAnalyze diag = %+v", d)
			}
			if len(d.Fixes) != 1 {
				t.Fatalf("CAL015 ModeAnalyze with autoFix=true: got %d fixes, want 1", len(d.Fixes))
			}
			cal015FixEdits = d.Fixes[0].Edits
		}
		if d.Rule == config.RuleFlowFieldAssign && len(d.Fixes) != 0 {
			t.Errorf("CAL070 is read-only and must not attach Fixes: %+v", d.Fixes)
		}
	}
	edits := CollectFixAllEdits(len(src), analyzeRes.Diagnostics)
	if len(edits) != 1 || len(cal015FixEdits) != 1 || edits[0] != cal015FixEdits[0] {
		t.Fatalf("Fix All edits = %+v, want the CAL015 fix %+v", edits, cal015FixEdits)
	}

	fixRes, err := Process([]byte(src), cfg, nil)
	if err != nil {
		t.Fatalf("Process autoFix=true: %v", err)
	}
	if !fixRes.Changed {
		t.Fatalf("expected CAL015 autoFix=true to change file")
	}
	applied := ApplyTextEditsBytes([]byte(src), cal015FixEdits)
	if !bytes.Equal(applied, fixRes.Output) {
		t.Errorf("CAL015 ModeAnalyze Fix output differs from ModeFix output")
	}
}
