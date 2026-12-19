package rules

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"prereviewcal/internal/config"
)

func TestEngineCAL025CAL023ChainAndCAL073Modes(t *testing.T) {
	src := strings.Join([]string{
		"OBJECT Codeunit 50998 Engine Wave6",
		"{",
		"  OBJECT-PROPERTIES",
		"  {",
		"    Date=19.12.26;",
		"    Time=12:00:00;",
		"    Modified=Yes;",
		"    Version List=TEST;",
		"  }",
		"  PROPERTIES",
		"  {",
		"  }",
		"  CODE",
		"  {",
		"    VAR",
		"      RequiredErr@1000 : TextConst 'ENU=Missing %1;RUS=Нет %1';",
		"",
		"    [EventSubscriber(Codeunit,50010,OnBeforePost)]",
		"    LOCAL PROCEDURE HandleBeforePost@1(VAR IsHandled@1000 : Boolean);",
		"    VAR",
		"      CustomerL@1001 : Record 18;",
		"    BEGIN",
		"      IsHandled := FALSE;",
		"      ERROR(STRSUBSTNO(RequiredErr, CustomerL.FIELDNAME(Name)));",
		"    END;",
		"",
		"    BEGIN",
		"    END.",
		"  }",
		"}",
		"",
	}, "\r\n")

	// 1. CAL023 + CAL025 (autoFix=true) + CAL073 in ModeFix:
	//    CAL023 unwraps STRSUBSTNO, then CAL025 rewrites FIELDNAME -> FIELDCAPTION,
	//    and CAL073 warns on IsHandled := FALSE without modifying it.
	cfg := config.AllDisabled()
	cfg.SetRuleEnabled(config.RuleStrSubstNo, true)
	cfg.SetRuleEnabled(config.RuleFieldCaption, true)
	cfg.SetRuleEnabled(config.RuleIsHandledReset, true)
	yes := true
	rc := cfg.Rules[config.RuleFieldCaption]
	rc.AutoFix = &yes
	cfg.Rules[config.RuleFieldCaption] = rc

	res, err := Process([]byte(src), cfg, nil)
	if err != nil {
		t.Fatalf("Process: %v", err)
	}
	if !res.Changed {
		t.Fatalf("expected CAL023+CAL025 to modify output")
	}
	outStr := string(res.Output)
	if !strings.Contains(outStr, "ERROR(RequiredErr, CustomerL.FIELDCAPTION(Name));") {
		t.Errorf("expected unwrapped FIELDCAPTION call, got:\n%s", outStr)
	}
	var got25, got73 int
	for _, d := range res.Diagnostics {
		switch d.Rule {
		case config.RuleFieldCaption:
			got25++
			if !d.Fixed {
				t.Errorf("CAL025 autoFix=true should set Fixed=true: %+v", d)
			}
		case config.RuleIsHandledReset:
			got73++
			if d.Fixed || d.Severity != SeverityWarning || !d.HasRange() {
				t.Errorf("CAL073 diag = %+v", d)
			}
		}
	}
	if got25 != 1 || got73 != 1 {
		t.Fatalf("got CAL025=%d CAL073=%d, want 1 and 1", got25, got73)
	}

	// Second pass must be idempotent (0 changes).
	res2, err := Process(res.Output, cfg, nil)
	if err != nil {
		t.Fatalf("second Process: %v", err)
	}
	if res2.Changed {
		t.Errorf("expected idempotent second pass")
	}

	// 2. ModeAnalyze with direct ERROR(RequiredErr, CustomerL.FIELDNAME(Name)):
	//    CAL025 with autoFix=true attaches Fix (and CollectFixAllEdits accepts it),
	//    while CAL073 never attaches Fixes.
	directSrc := strings.Replace(src,
		"ERROR(STRSUBSTNO(RequiredErr, CustomerL.FIELDNAME(Name)));",
		"ERROR(RequiredErr, CustomerL.FIELDNAME(Name));", 1)
	analyzeRes, err := ProcessWithOptions([]byte(directSrc), cfg, nil, ProcessOptions{Mode: ModeAnalyze})
	if err != nil {
		t.Fatalf("ProcessWithOptions ModeAnalyze: %v", err)
	}
	if analyzeRes.Changed || !bytes.Equal(analyzeRes.Output, []byte(directSrc)) {
		t.Fatalf("ModeAnalyze mutated output")
	}
	fixAll := CollectFixAllEdits(len(directSrc), analyzeRes.Diagnostics)
	if len(fixAll) != 1 {
		t.Fatalf("CollectFixAllEdits = %d edits, want 1 (CAL025)", len(fixAll))
	}
	applied := string(ApplyTextEditsBytes([]byte(directSrc), fixAll))
	if !strings.Contains(applied, "ERROR(RequiredErr, CustomerL.FIELDCAPTION(Name));") {
		t.Errorf("applying CAL025 ModeAnalyze Fix did not produce FIELDCAPTION:\n%s", applied)
	}
	for _, d := range analyzeRes.Diagnostics {
		if d.Rule == config.RuleIsHandledReset && len(d.Fixes) != 0 {
			t.Errorf("CAL073 is read-only and must not attach Fixes")
		}
	}
}

func TestEngineCAL073ModePartialAfterLineShift(t *testing.T) {
	// Big subscriber (>50 lines) where CAL001 deletes an unused local var above
	// the body (shifting lines in Pass 10) while only one line in the body changed.
	var filler strings.Builder
	for i := 0; i < 55; i++ {
		fmt.Fprintf(&filler, "      CntL := CntL + %d;\r\n", i)
	}
	base := strings.Join([]string{
		"OBJECT Codeunit 50999 CAL073 LineShift",
		"{",
		"  OBJECT-PROPERTIES",
		"  {",
		"    Date=19.12.26;",
		"    Time=12:00:00;",
		"    Modified=Yes;",
		"    Version List=TEST;",
		"  }",
		"  PROPERTIES",
		"  {",
		"  }",
		"  CODE",
		"  {",
		"    [EventSubscriber(Codeunit,50010,OnBeforePost)]",
		"    LOCAL PROCEDURE BigSub@1(VAR IsHandled@1000 : Boolean);",
		"    VAR",
		"      UnusedL@1001 : Integer;",
		"      CntL@1002 : Integer;",
		"    BEGIN",
		"      IsHandled := FALSE;",
		filler.String() + "    END;",
		"",
		"    BEGIN",
		"    END.",
		"  }",
		"}",
		"",
	}, "\r\n")
	curr := strings.Replace(base, "      CntL := CntL + 54;\r\n", "      CLEAR(IsHandled);\r\n", 1)

	cfg := config.AllDisabled()
	cfg.SetRuleEnabled(config.RuleUnusedLocalVar, true)
	cfg.SetRuleEnabled(config.RuleIsHandledReset, true)

	res, err := ProcessDiff([]byte(base), []byte(curr), cfg, nil)
	if err != nil {
		t.Fatalf("ProcessDiff: %v", err)
	}
	var got73 []Diagnostic
	for _, d := range res.Diagnostics {
		if d.Rule == config.RuleIsHandledReset {
			got73 = append(got73, d)
		}
	}
	if len(got73) != 1 {
		t.Fatalf("ModePartial after line shift: got %d CAL073 diags (%+v), want 1 (only changed CLEAR line)", len(got73), got73)
	}
	if !strings.Contains(curr[got73[0].Start:got73[0].End], "CLEAR") {
		t.Errorf("unexpected CAL073 span: %q", curr[got73[0].Start:got73[0].End])
	}
}
