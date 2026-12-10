package rules

import (
	"strings"
	"testing"

	"prereviewcal/internal/config"
)

func TestOriginalLineMappingAfterEarlierPassesRemoveLines(t *testing.T) {
	// Unused local variables (removed by CAL001) and commented-out code
	// (removed by CAL035) sit ABOVE the SETRANGE call flagged by Pass 10 CAL053.
	src := strings.Join([]string{
		"OBJECT Codeunit 50999 LineMap Test",
		"{",
		"  OBJECT-PROPERTIES",
		"  {",
		"    Date=01.01.26;",
		"    Time=12:00:00;",
		"    Version List=TEST;",
		"  }",
		"  PROPERTIES",
		"  {",
		"  }",
		"  CODE",
		"  {",
		"    PROCEDURE RunTest@1();",
		"    VAR",
		"      Unused1@1000 : Integer;",
		"      Unused2@1001 : Text;",
		"      Unused3@1002 : Boolean;",
		"      ItemL@1003 : Record 27;",
		"    BEGIN",
		"      // OldCode := 1;",
		"      // AnotherDeadCall();",
		"      ItemL.SETRANGE(\"No.\", 'A..Z');",
		"    END;",
		"    BEGIN",
		"    END.",
		"  }",
		"}",
	}, "\r\n") + "\r\n"

	// Find exact 1-based line number of SETRANGE in original input.
	origLines := strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n")
	wantOrigLine := 0
	for i, l := range origLines {
		if strings.Contains(l, "SETRANGE") {
			wantOrigLine = i + 1
			break
		}
	}
	if wantOrigLine == 0 {
		t.Fatal("failed to find SETRANGE line in test source")
	}

	cfg := config.Default()
	cfg.SetRuleEnabled(config.RuleNoWith, false)

	res, err := Process([]byte(src), cfg, nil)
	if err != nil {
		t.Fatalf("Process failed: %v", err)
	}
	if !res.Changed {
		t.Fatal("expected earlier passes to remove unused vars / commented code")
	}

	var found *Diagnostic
	for i := range res.Diagnostics {
		if res.Diagnostics[i].Rule == config.RuleSetRangeFilter {
			found = &res.Diagnostics[i]
			break
		}
	}
	if found == nil {
		t.Fatalf("expected CAL053 diagnostic, got %+v", res.Diagnostics)
	}
	if found.Line >= wantOrigLine {
		t.Fatalf("expected post-fix Line (%d) to shift upward from original line (%d)", found.Line, wantOrigLine)
	}
	if found.SourceLine() != wantOrigLine {
		t.Fatalf("SourceLine() = %d, want original input line %d (post-fix Line=%d)", found.SourceLine(), wantOrigLine, found.Line)
	}
}
