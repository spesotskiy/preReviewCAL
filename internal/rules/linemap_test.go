package rules

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/objectfile"
)

func applySpanEdits(raw string, edits []objectfile.SpanEdit) string {
	obj := &objectfile.ObjectFile{Raw: raw}
	return string(obj.ApplyEdits(edits))
}

func mustIndex(t *testing.T, s, sub string) int {
	t.Helper()
	i := strings.Index(s, sub)
	if i < 0 {
		t.Fatalf("substring %q not found", sub)
	}
	return i
}

func makeCRLFSource(lines int) string {
	var b strings.Builder
	for i := 1; i <= lines; i++ {
		fmt.Fprintf(&b, "line %03d value-%03d\r\n", i, i)
	}
	return b.String()
}

// remapLinesReference is the full-file splitRawLines implementation used to
// verify parity of the localized remapLines path.
func remapLinesReference(oldRaw, newRaw string, edits []objectfile.SpanEdit, oldMap []int) []int {
	if len(edits) == 0 {
		return oldMap
	}
	sorted := make([]objectfile.SpanEdit, len(edits))
	copy(sorted, edits)
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].Start < sorted[j].Start
	})

	oldLines := splitRawLines(oldRaw)
	newLines := splitRawLines(newRaw)
	newMap := make([]int, len(newLines))

	oldCursor := 0
	oldLine := 1
	newLine := 1

	for _, ed := range sorted {
		if ed.Start < oldCursor {
			continue
		}
		unchangedNL := countNewlinesStr(oldRaw[oldCursor:ed.Start])
		for k := 0; k < unchangedNL; k++ {
			if newLine < len(newMap) {
				newMap[newLine] = lookupOrigLine(oldMap, oldLine)
			}
			oldLine++
			newLine++
		}
		oldSpanNL := countNewlinesStr(oldRaw[ed.Start:ed.End])
		newSpanNL := countNewlinesStr(ed.NewText)
		deletesWholeLines := oldSpanNL > 0 && ed.NewText == "" && ed.Start == lineStartByte(oldRaw, ed.Start)
		if !deletesWholeLines && newLine < len(newMap) && newMap[newLine] == 0 {
			newMap[newLine] = lookupOrigLine(oldMap, oldLine)
		}

		oldEndLine := oldLine + oldSpanNL
		newEndLine := newLine + newSpanNL

		if newSpanNL > 0 {
			if oldSpanNL == 0 {
				orig := lookupOrigLine(oldMap, oldLine)
				for l := newLine; l <= newEndLine && l < len(newMap); l++ {
					newMap[l] = orig
				}
			} else {
				alignSpanLines(oldLines, newLines, oldLine, oldEndLine, newLine, newEndLine, oldMap, newMap)
			}
		}

		oldLine = oldEndLine
		newLine = newEndLine
		oldCursor = ed.End
	}

	remNL := countNewlinesStr(oldRaw[oldCursor:])
	for k := 0; k <= remNL && newLine < len(newMap); k++ {
		if newMap[newLine] == 0 {
			newMap[newLine] = lookupOrigLine(oldMap, oldLine)
		}
		oldLine++
		newLine++
	}

	last := 1
	for i := 1; i < len(newMap); i++ {
		if newMap[i] == 0 {
			newMap[i] = last
		} else {
			last = newMap[i]
		}
	}
	return newMap
}

func TestRemapLinesFastPathNoNewlines(t *testing.T) {
	oldRaw := makeCRLFSource(300)
	oldMap := identityLineMap([]byte(oldRaw))
	for i := 1; i < len(oldMap); i++ {
		oldMap[i] = oldMap[i]*3 + 5
	}

	p10 := mustIndex(t, oldRaw, "line 010")
	p50 := mustIndex(t, oldRaw, "value-050")
	p250 := mustIndex(t, oldRaw, "value-250")
	edits := []objectfile.SpanEdit{
		{Start: p250, End: p250 + len("value-250"), NewText: ""},
		{Start: p10, End: p10, NewText: "X"},
		{Start: p50, End: p50 + len("value-050"), NewText: "VALUE-050"},
	}
	newRaw := applySpanEdits(oldRaw, edits)

	got := remapLines(oldRaw, newRaw, edits, oldMap)
	want := remapLinesReference(oldRaw, newRaw, edits, oldMap)
	if !slices.Equal(got, want) {
		t.Fatalf("fast-path mismatch:\n got=%v\nwant=%v", got, want)
	}
	if !slices.Equal(got, oldMap) {
		t.Fatalf("fast path changed line map: got=%v old=%v", got, oldMap)
	}
	if len(got) > 0 && &got[0] != &oldMap[0] {
		t.Fatal("fast path copied oldMap instead of returning it directly")
	}

	var sink []int
	allocs := testing.AllocsPerRun(100, func() {
		sink = remapLines(oldRaw, newRaw, edits, oldMap)
	})
	if allocs != 0 {
		t.Fatalf("single-line fast path allocs = %v, want 0", allocs)
	}
	if !slices.Equal(sink, oldMap) {
		t.Fatalf("fast-path result mismatch: got=%v old=%v", sink, oldMap)
	}

	emptyAllocs := testing.AllocsPerRun(100, func() {
		sink = remapLines(oldRaw, oldRaw, nil, oldMap)
	})
	if emptyAllocs != 0 {
		t.Fatalf("empty-edits fast path allocs = %v, want 0", emptyAllocs)
	}
	if !slices.Equal(sink, oldMap) {
		t.Fatalf("empty-edits result mismatch: got=%v old=%v", sink, oldMap)
	}
}

func TestRemapLinesReferenceParity(t *testing.T) {
	base := makeCRLFSource(300)
	small := "alpha\r\nbeta\r\ngamma\r\ndelta\r\n"
	noTrailing := "line1\nline2\nline3"

	tests := []struct {
		name   string
		oldRaw string
		edits  []objectfile.SpanEdit
	}{
		{
			name:   "single-line CRLF edits",
			oldRaw: base,
			edits: []objectfile.SpanEdit{
				{Start: mustIndex(t, base, "value-299"), End: mustIndex(t, base, "value-299") + len("value-299"), NewText: "done"},
				{Start: mustIndex(t, base, "value-001"), End: mustIndex(t, base, "value-001") + len("value-001"), NewText: ""},
				{Start: mustIndex(t, base, "value-123"), End: mustIndex(t, base, "value-123"), NewText: "prefix-"},
			},
		},
		{
			name:   "multi-line alignment mid-line CRLF",
			oldRaw: base,
			edits: []objectfile.SpanEdit{
				{
					Start:   mustIndex(t, base, "value-150"),
					End:     mustIndex(t, base, "value-152") + len("value-152"),
					NewText: "VALUE-150\r\nline 151 updated\r\nline 152 VALUE-152",
				},
			},
		},
		{
			name:   "pure expansion 0 to 2 lines",
			oldRaw: base,
			edits: func() []objectfile.SpanEdit {
				p := mustIndex(t, base, "value-100") + len("value-100")
				return []objectfile.SpanEdit{{
					Start:   p,
					End:     p,
					NewText: "\r\nline 100a inserted\r\nline 100b inserted",
				}}
			}(),
		},
		{
			name:   "pure deletion 2 lines to 0",
			oldRaw: base,
			edits: []objectfile.SpanEdit{
				{
					Start:   mustIndex(t, base, "value-200"),
					End:     mustIndex(t, base, "value-202") + len("value-202"),
					NewText: "",
				},
			},
		},
		{
			name:   "mixed multi-line insert and delete",
			oldRaw: base,
			edits: []objectfile.SpanEdit{
				{
					Start:   mustIndex(t, base, "value-040"),
					End:     mustIndex(t, base, "value-041") + len("value-041"),
					NewText: "VALUE-040\r\ninserted A\r\ninserted B\r\nline 041 VALUE-041\r\ninserted C",
				},
			},
		},
		{
			name:   "multiple disjoint unsorted edits",
			oldRaw: base,
			edits: []objectfile.SpanEdit{
				{
					Start:   mustIndex(t, base, "value-260"),
					End:     mustIndex(t, base, "value-260") + len("value-260"),
					NewText: "VALUE260",
				},
				{
					Start:   mustIndex(t, base, "value-080"),
					End:     mustIndex(t, base, "value-082") + len("value-082"),
					NewText: "VALUE-080\r\nline 081 rewritten\r\ninserted after 081\r\nline 082 VALUE-082",
				},
				{
					Start:   mustIndex(t, base, "value-010"),
					End:     mustIndex(t, base, "value-010") + len("value-010"),
					NewText: "VALUE010",
				},
			},
		},
		{
			name:   "overlapping edits skip second",
			oldRaw: small,
			edits: []objectfile.SpanEdit{
				{Start: 0, End: len("alpha\r\n"), NewText: "ALPHA\r\n"},
				{Start: 2, End: mustIndex(t, small, "gamma") + len("gamma"), NewText: "BETA\r\nGAMMA\r\n"},
				{Start: mustIndex(t, small, "delta"), End: mustIndex(t, small, "delta") + len("delta"), NewText: "DELTA"},
			},
		},
		{
			name:   "empty input and empty edits",
			oldRaw: "",
			edits:  nil,
		},
		{
			name:   "empty input multi-line insertion",
			oldRaw: "",
			edits: []objectfile.SpanEdit{
				{Start: 0, End: 0, NewText: "first\r\nsecond"},
			},
		},
		{
			name:   "insertion at start with newlines",
			oldRaw: small,
			edits: []objectfile.SpanEdit{
				{Start: 0, End: 0, NewText: "head\r\n"},
			},
		},
		{
			name:   "replacement through trailing newline at EOF",
			oldRaw: "a\r\nb\r\nc\r\n",
			edits: []objectfile.SpanEdit{
				{Start: 3, End: len("a\r\nb\r\nc\r\n"), NewText: "B\r\nC"},
			},
		},
		{
			name:   "LF no trailing newline multi-line edit",
			oldRaw: noTrailing,
			edits: []objectfile.SpanEdit{
				{Start: 2, End: 11, NewText: "NE1\nNE2A\nNE2B"},
			},
		},
		{
			name:   "append newline and line at EOF",
			oldRaw: "line1\nline2",
			edits: []objectfile.SpanEdit{
				{Start: len("line1\nline2"), End: len("line1\nline2"), NewText: "\nline3"},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			newRaw := applySpanEdits(tt.oldRaw, tt.edits)
			oldMap := identityLineMap([]byte(tt.oldRaw))
			for i := 1; i < len(oldMap); i++ {
				oldMap[i] = oldMap[i]*3 + 5
			}

			got := remapLines(tt.oldRaw, newRaw, tt.edits, oldMap)
			want := remapLinesReference(tt.oldRaw, newRaw, tt.edits, oldMap)
			if !slices.Equal(got, want) {
				t.Fatalf("remapLines mismatch:\n got=%v\nwant=%v\nold=%q\nnew=%q\nedits=%+v",
					got, want, tt.oldRaw, newRaw, tt.edits)
			}
			for line := 0; line <= len(want)+3; line++ {
				if g, w := lookupOrigLine(got, line), lookupOrigLine(want, line); g != w {
					t.Fatalf("lookupOrigLine(%d) = %d, want %d", line, g, w)
				}
			}
		})
	}
}

func normLineForAlignReference(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == ' ' || c == '\t' || c == '\r' {
			continue
		}
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		b.WriteByte(c)
	}
	return strings.ReplaceAll(b.String(), "()", "")
}

func TestNormLineForAlignParity(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "empty parens with space", in: "( )", want: ""},
		{name: "empty parens with tabs and CR", in: "\t(\t)\r", want: ""},
		{name: "call suffix empty parens", in: "foo( )", want: "foo"},
		{name: "nested parens single pass", in: "(( ))", want: "()"},
		{name: "multiple empty paren pairs", in: "a()b()", want: "ab"},
		{name: "non-empty parens preserved", in: "FUNC(x)", want: "func(x)"},
		{name: "condition parens preserved", in: "IF (a) THEN", want: "if(a)then"},
		{name: "nested double parens", in: "(())", want: "()"},
		{name: "nested triple parens", in: "((()))", want: "(())"},
		{name: "trailing open paren", in: "()(", want: "("},
		{name: "paren call then empty parens", in: "(a)()", want: "(a)"},
		{name: "whitespace and CR around empty parens", in: "  Foo\t(\r)", want: "foo"},
		{name: "only whitespace", in: " \t\r", want: ""},
		{name: "plain text lowercased", in: "Begin", want: "begin"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := normLineForAlign(tt.in)
			want := normLineForAlignReference(tt.in)
			if got != want {
				t.Errorf("normLineForAlign(%q) = %q, reference = %q", tt.in, got, want)
			}
			if want != tt.want {
				t.Errorf("reference expectation mismatch for %q: reference = %q, want = %q", tt.in, want, tt.want)
			}
			if got != tt.want {
				t.Errorf("normLineForAlign(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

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

// joinLines terminates every line with nl, including the last one.
func joinLines(nl string, lines ...string) string {
	var b strings.Builder
	for _, l := range lines {
		b.WriteString(l)
		b.WriteString(nl)
	}
	return b.String()
}

// lineSpanBytes returns the byte range of lines[from:to] (0-based, half-open)
// when every line is terminated by nl, so the span covers whole lines.
func lineSpanBytes(lines []string, nl string, from, to int) (int, int) {
	start := 0
	for _, l := range lines[:from] {
		start += len(l) + len(nl)
	}
	end := start
	for _, l := range lines[from:to] {
		end += len(l) + len(nl)
	}
	return start, end
}

// assertRemap checks remapLines against an explicit 1-based expected map and
// requires the localized implementation to agree with the full-file reference.
func assertRemap(t *testing.T, oldRaw string, edits []objectfile.SpanEdit, want []int) {
	t.Helper()
	oldMap := identityLineMap([]byte(oldRaw))
	newRaw := applySpanEdits(oldRaw, edits)
	got := remapLines(oldRaw, newRaw, edits, oldMap)
	if !slices.Equal(got, want) {
		t.Fatalf("remapLines = %v, want %v\nold=%q\nnew=%q\nedits=%+v", got, want, oldRaw, newRaw, edits)
	}
	if ref := remapLinesReference(oldRaw, newRaw, edits, oldMap); !slices.Equal(got, ref) {
		t.Fatalf("remapLines = %v, reference = %v", got, ref)
	}
}

func TestRemapLinesWholeLineDeletionMapsSurvivingLine(t *testing.T) {
	for _, nl := range []string{"\r\n", "\n"} {
		t.Run(fmt.Sprintf("%q", nl), func(t *testing.T) {
			lines := []string{"l1", "l2", "l3", "l4"}
			s, e := lineSpanBytes(lines, nl, 1, 2)
			assertRemap(t, joinLines(nl, lines...), []objectfile.SpanEdit{{Start: s, End: e}}, []int{0, 1, 3, 4, 5})
		})
	}
}

func TestRemapLinesTwoAdjacentWholeLineDeletions(t *testing.T) {
	for _, nl := range []string{"\r\n", "\n"} {
		t.Run(fmt.Sprintf("%q", nl), func(t *testing.T) {
			lines := []string{"l1", "l2", "l3", "l4", "l5"}
			s1, e1 := lineSpanBytes(lines, nl, 1, 2)
			s2, e2 := lineSpanBytes(lines, nl, 2, 3)
			if e1 != s2 {
				t.Fatalf("edits not adjacent: first ends at %d, second starts at %d", e1, s2)
			}
			edits := []objectfile.SpanEdit{{Start: s1, End: e1}, {Start: s2, End: e2}}
			assertRemap(t, joinLines(nl, lines...), edits, []int{0, 1, 4, 5, 6})
		})
	}
}

func TestRemapLinesWholeLineDeletionAtEOF(t *testing.T) {
	for _, nl := range []string{"\r\n", "\n"} {
		t.Run(fmt.Sprintf("trailing %q", nl), func(t *testing.T) {
			lines := []string{"l1", "l2", "l3"}
			s, e := lineSpanBytes(lines, nl, 2, 3)
			assertRemap(t, joinLines(nl, lines...), []objectfile.SpanEdit{{Start: s, End: e}}, []int{0, 1, 2, 4})
		})
	}

	t.Run("without trailing newline", func(t *testing.T) {
		oldRaw := "l1\r\nl2\r\nl3"
		s := mustIndex(t, oldRaw, "l2")
		assertRemap(t, oldRaw, []objectfile.SpanEdit{{Start: s, End: len(oldRaw)}}, []int{0, 1, 3})
	})

	t.Run("first and only line", func(t *testing.T) {
		assertRemap(t, "l1\r\nl2\r\nl3\r\n", []objectfile.SpanEdit{{Start: 0, End: 4}}, []int{0, 2, 3, 4})
		assertRemap(t, "l1\r\n", []objectfile.SpanEdit{{Start: 0, End: 4}}, []int{0, 2})
	})
}

func TestRemapLinesWholeLineDeletionFollowedByReplacement(t *testing.T) {
	lines := []string{"l1", "l2", "l3", "l4"}
	oldRaw := joinLines("\r\n", lines...)
	s1, e1 := lineSpanBytes(lines, "\r\n", 1, 2)
	s2 := e1

	t.Run("single-line replacement on surviving line", func(t *testing.T) {
		edits := []objectfile.SpanEdit{
			{Start: s1, End: e1},
			{Start: s2, End: s2 + len("l3"), NewText: "L3X"},
		}
		assertRemap(t, oldRaw, edits, []int{0, 1, 3, 4, 5})
	})

	t.Run("multi-line replacement starting on surviving line", func(t *testing.T) {
		edits := []objectfile.SpanEdit{
			{Start: s1, End: e1},
			{Start: s2, End: s2 + len("l3\r\nl4"), NewText: "L3\r\nL4"},
		}
		assertRemap(t, oldRaw, edits, []int{0, 1, 3, 4, 5})
	})
}

func TestRemapLinesPureMultiLineJoinKeepsFirstLine(t *testing.T) {
	lines := []string{"a", "b", "c", "d"}
	oldRaw := joinLines("\r\n", lines...)
	s := mustIndex(t, oldRaw, "b")
	e := mustIndex(t, oldRaw, "c") + len("c")
	assertRemap(t, oldRaw, []objectfile.SpanEdit{{Start: s, End: e, NewText: "BC"}}, []int{0, 1, 2, 4, 5})
}

func TestRemapLinesMidLineDeletionSpanningNewlineKeepsPrefixLine(t *testing.T) {
	oldRaw := joinLines("\r\n", "l1", "l2", "l3")
	s := mustIndex(t, oldRaw, "2")
	e := mustIndex(t, oldRaw, "l3") + len("l3")
	// "l" survives on new line 2 and keeps old line 2; old line 3 is consumed.
	assertRemap(t, oldRaw, []objectfile.SpanEdit{{Start: s, End: e}}, []int{0, 1, 2, 4})
}

func TestRemapLinesSingleLineEditsKeepZeroAllocFastPath(t *testing.T) {
	oldRaw := joinLines("\r\n", "alpha beta", "gamma delta", "epsilon")
	oldMap := identityLineMap([]byte(oldRaw))
	edits := []objectfile.SpanEdit{
		{Start: mustIndex(t, oldRaw, "alpha"), End: mustIndex(t, oldRaw, "alpha") + len("alpha"), NewText: "ALPHA"},
		{Start: mustIndex(t, oldRaw, "beta"), End: mustIndex(t, oldRaw, "beta") + len("beta"), NewText: ""},
		{Start: mustIndex(t, oldRaw, "delta"), End: mustIndex(t, oldRaw, "delta") + len("delta"), NewText: "DELTA"},
		{Start: mustIndex(t, oldRaw, "epsilon"), End: mustIndex(t, oldRaw, "epsilon"), NewText: "X"},
	}
	newRaw := applySpanEdits(oldRaw, edits)

	got := remapLines(oldRaw, newRaw, edits, oldMap)
	if !slices.Equal(got, oldMap) || &got[0] != &oldMap[0] {
		t.Fatalf("single-line edits did not return oldMap: got=%v old=%v", got, oldMap)
	}

	var sink []int
	allocs := testing.AllocsPerRun(100, func() {
		sink = remapLines(oldRaw, newRaw, edits, oldMap)
	})
	if allocs != 0 {
		t.Fatalf("single-line fast path allocs = %v, want 0", allocs)
	}
	if !slices.Equal(sink, oldMap) {
		t.Fatalf("fast-path result mismatch: got=%v old=%v", sink, oldMap)
	}
}

func TestRemapLinesMultiLineReplacementAlignsLines(t *testing.T) {
	oldRaw := joinLines("\r\n", "a", "b", "c", "d")
	s := mustIndex(t, oldRaw, "b")
	e := mustIndex(t, oldRaw, "c") + len("c")

	t.Run("inserted line attaches to preceding line", func(t *testing.T) {
		assertRemap(t, oldRaw, []objectfile.SpanEdit{{Start: s, End: e, NewText: "B\r\nX\r\nC"}}, []int{0, 1, 2, 2, 3, 4, 5})
	})
	t.Run("content-only change keeps one-to-one mapping", func(t *testing.T) {
		assertRemap(t, oldRaw, []objectfile.SpanEdit{{Start: s, End: e, NewText: "b\r\nC"}}, []int{0, 1, 2, 3, 4, 5})
	})
}

// firstQuotedName returns the first 'quoted' identifier in a diagnostic message.
func firstQuotedName(msg string) string {
	i := strings.IndexByte(msg, '\'')
	if i < 0 {
		return ""
	}
	j := strings.IndexByte(msg[i+1:], '\'')
	if j < 0 {
		return ""
	}
	return msg[i+1 : i+1+j]
}

func TestProcessDiffLargeCodeunitOriginalLinesAfterWholeLineDeletions(t *testing.T) {
	cfg := config.Default()
	ws := scaleWorkspace(t)
	base := generateLargeCodeunit(50)
	current := generateMutatedLargeCodeunit(50)
	res, err := ProcessDiff(base, current, cfg, ws)
	if err != nil {
		t.Fatalf("ProcessDiff failed: %v", err)
	}

	lines := strings.Split(string(current), "\r\n")
	lineOf := func(sub string) int {
		t.Helper()
		for i, l := range lines {
			if strings.Contains(l, sub) {
				return i + 1
			}
		}
		t.Fatalf("substring %q not found in current input", sub)
		return 0
	}
	if got := lineOf("ConfirmMsg50@1005 :"); got != 1548 {
		t.Fatalf("ConfirmMsg50 declaration is at line %d in current, want 1548", got)
	}
	if got := lineOf("TotalQty50@1006 :"); got != 1549 {
		t.Fatalf("TotalQty50 declaration is at line %d in current, want 1549", got)
	}

	// Each expectation must be reported at the exact 1-based line of the
	// original input. Lines after CAL001/CAL004 deletions must not shift.
	expectations := []struct {
		rule, msg, anchor string
	}{
		{config.RuleUnusedLocalVar, "'UnusedLocal50'", "UnusedLocal50@1004"},
		{config.RuleLocalTextConst, "'ConfirmMsg50'", "ConfirmMsg50@1005 :"},
		{config.RuleLocalVarSuffix, "'ItemLedgEntry50'", "ItemLedgEntry50@1003"},
		{config.RuleLocalVarSuffix, "'TotalQty50'", "TotalQty50@1006 :"},
		{config.RuleUnusedParam, "'UnusedParam50'", "procedure Process50@50("},
		{config.RuleNoWith, "itemledgentry50", "with itemledgentry50 do begin"},
		{config.RuleIdentifierCasing, "'confirmmsg50'", "if confirm(confirmmsg50"},
		{config.RuleBlankLinesAndSemicols, "", "usedglobal:=50;;"},
		{config.RuleRedundantParens, "", "if (itemno50='') then"},
		{config.RuleRedundantParens, "", "if ((totalqty50>0) and"},
		{config.RuleRedundantParens, "", "result:=(totalqty50);"},
	}
	for _, want := range expectations {
		wantLine := lineOf(want.anchor)
		found := false
		for _, d := range res.Diagnostics {
			if d.Rule == want.rule && strings.Contains(d.Message, want.msg) && d.SourceLine() == wantLine {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("no %s diagnostic (message contains %q) with SourceLine()=%d (%s)", want.rule, want.msg, wantLine, want.anchor)
		}
	}

	// Every diagnostic that names a declaration must point at a line
	// declaring that name in the original input.
	for _, d := range res.Diagnostics {
		switch d.Rule {
		case config.RuleUnusedLocalVar, config.RuleUnusedParam, config.RuleLocalTextConst, config.RuleLocalVarSuffix, config.RuleParamSuffix:
		default:
			continue
		}
		name := firstQuotedName(d.Message)
		if name == "" {
			continue
		}
		if d.SourceLine() < 1 || d.SourceLine() > len(lines) {
			t.Errorf("%s %q SourceLine()=%d out of range", d.Rule, name, d.SourceLine())
			continue
		}
		src := strings.ToLower(lines[d.SourceLine()-1])
		if !strings.Contains(src, strings.ToLower(name)) {
			t.Errorf("%s %q SourceLine()=%d points at %q", d.Rule, name, d.SourceLine(), strings.TrimSpace(lines[d.SourceLine()-1]))
		}
	}
}
