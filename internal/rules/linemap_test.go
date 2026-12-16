package rules

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"prereviewcal/internal/config"
)

func TestAlignSpanLinesLargeBlocksUsesMatchingAnchors(t *testing.T) {
	// Index zero is unused. Even after a deletion, 501 * 500 exceeds the
	// small-block limit. The offset models an earlier pass deleting lines.
	oldLines := make([]string, 502)
	oldMap := make([]int, len(oldLines))
	for i := 1; i < len(oldLines); i++ {
		oldLines[i] = fmt.Sprintf("line %03d", i)
		oldMap[i] = i + 3
	}
	tests := []struct {
		name       string
		newLines   []string
		wantByLine map[int]int // new line -> line before this edit
	}{
		{
			name:       "insertion",
			newLines:   slices.Insert(slices.Clone(oldLines), 250, "inserted"),
			wantByLine: map[int]int{1: 1, 249: 249, 250: 249, 251: 250, 252: 251, 502: 501},
		},
		{
			name:       "deletion",
			newLines:   slices.Delete(slices.Clone(oldLines), 250, 251),
			wantByLine: map[int]int{1: 1, 249: 249, 250: 251, 251: 252, 500: 501},
		},
		{
			name:       "insertion and deletion with zero net shift",
			newLines:   slices.Delete(slices.Insert(slices.Clone(oldLines), 100, "inserted"), 401, 402),
			wantByLine: map[int]int{1: 1, 100: 99, 101: 100, 102: 101, 400: 399, 401: 401, 402: 402, 501: 501},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := make([]int, len(tt.newLines))
			alignSpanLines(oldLines, tt.newLines, 1, len(oldLines)-1, 1, len(tt.newLines)-1, oldMap, got)
			for line, prev := range tt.wantByLine {
				if got[line] != oldMap[prev] {
					t.Errorf("mapped line %d = %d, want %d", line, got[line], oldMap[prev])
				}
			}
		})
	}
}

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

func TestOriginalLineMappingMultipleReformattedLinesDoNotClump(t *testing.T) {
	src := strings.Join([]string{
		"OBJECT Codeunit 50998 MultiLineMap Test",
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
		"    PROCEDURE CheckCustomers@1(CustFilter@1000 : Text[30]) : Integer;",
		"    VAR",
		"      UnusedVar@1001 : Integer;",
		"      Customer@1002 : Record 18;",
		"      DueDate@1003 : Date;",
		"      MsgTxt@1004 : TextConst 'ENU=Found %1 for %2;RUS=Найдено %1 для %2';",
		"      Count@1005 : Integer;",
		"    BEGIN",
		"      // OldCount := 0;",
		"      Customer.SETRANGE(\"No.\",'A..Z');",
		"      DueDate := CALCDATE('1M',WORKDATE);",
		"      IF Customer.FINDFIRST THEN",
		"        REPEAT",
		"          Count += 1;",
		"        UNTIL Customer.NEXT = 0;",
		"      MESSAGE(MsgTxt,Count);",
		"      EXIT(Count);",
		"      Count := 0;",
		"    END;",
		"    BEGIN",
		"    END.",
		"  }",
		"}",
	}, "\r\n") + "\r\n"

	origLines := strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n")
	lineOf := func(sub string) int {
		for i, l := range origLines {
			if strings.Contains(l, sub) {
				return i + 1
			}
		}
		t.Fatalf("substring %q not found in source", sub)
		return 0
	}

	cfg := config.Default()
	cfg.SetRuleEnabled(config.RuleNoWith, false)

	res, err := Process([]byte(src), cfg, nil)
	if err != nil {
		t.Fatalf("Process failed: %v", err)
	}

	wantByRule := map[string]int{
		config.RuleSetRangeFilter:     lineOf("SETRANGE"),
		config.RuleCalcDateFormula:    lineOf("CALCDATE"),
		config.RuleRecordAccess:       lineOf("FINDFIRST"),
		config.RuleStringPlaceholders: lineOf("MESSAGE(MsgTxt"),
		config.RuleUnreachableCode:    lineOf("      Count := 0;"),
	}

	seen := make(map[string]bool)
	for _, d := range res.Diagnostics {
		want, ok := wantByRule[d.Rule]
		if !ok {
			continue
		}
		seen[d.Rule] = true
		if d.SourceLine() != want {
			t.Errorf("rule %s SourceLine() = %d, want exact original line %d (post-fix Line=%d, msg=%q)",
				d.Rule, d.SourceLine(), want, d.Line, d.Message)
		}
	}
	for rule := range wantByRule {
		if !seen[rule] {
			t.Errorf("expected diagnostic for rule %s", rule)
		}
	}
}

func TestFormattingPassDiagnosticsPointToActualChangedLines(t *testing.T) {
	src := strings.Join([]string{
		"OBJECT Codeunit 50997 FormatLineNumbers",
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
		"    PROCEDURE Demo@1();",
		"    VAR",
		"      UnusedL@1000 : Integer;",
		"      CountL@1001 : Integer;",
		"    BEGIN",
		"      // OldCountL := 0;",
		"      CountL := 1;",
		"      MESSAGE('%1',CountL);",
		"    END;",
		"    BEGIN",
		"    END.",
		"  }",
		"}",
	}, "\r\n") + "\r\n"

	origLines := strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n")
	lineOf := func(sub string) int {
		for i, l := range origLines {
			if strings.Contains(l, sub) {
				return i + 1
			}
		}
		t.Fatalf("substring %q not found", sub)
		return 0
	}

	cfg := config.Default()
	cfg.SetRuleEnabled(config.RuleNoWith, false)
	res, err := Process([]byte(src), cfg, nil)
	if err != nil {
		t.Fatalf("Process failed: %v", err)
	}

	wantCommentLine := lineOf("// OldCountL := 0;")
	wantSpacingLine := lineOf("MESSAGE('%1',CountL);")
	gotComment, gotSpacing := 0, 0
	for _, d := range res.Diagnostics {
		switch d.Rule {
		case config.RuleCommentedCode:
			gotComment = d.SourceLine()
		case config.RuleSpacing:
			gotSpacing = d.SourceLine()
		}
	}
	if gotComment != wantCommentLine {
		t.Errorf("CAL035 SourceLine() = %d, want %d (not BEGIN line %d)", gotComment, wantCommentLine, lineOf("    BEGIN"))
	}
	if gotSpacing != wantSpacingLine {
		t.Errorf("CAL032 SourceLine() = %d, want %d (not BEGIN line %d)", gotSpacing, wantSpacingLine, lineOf("    BEGIN"))
	}
}
