package lsp

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/rules"
)

func formatGroupSpacingProc(name string, id int, value string) string {
	return fmt.Sprintf("    PROCEDURE %s@%d();\n    VAR\n      IntL@1000 : Integer;\n    BEGIN\n      IntL:=%s;\n    END;\n\n", name, id, value)
}

func formatGroupIndentProc(name string, id int) string {
	return fmt.Sprintf("    PROCEDURE %s@%d();\n    VAR\n      IntL@1000 : Integer;\n    BEGIN\n        IntL := 1;\n    END;\n\n", name, id)
}

func formatGroupUnit(procs ...string) string {
	return "OBJECT Codeunit 50500 Format Group\n{\n  CODE\n  {\n" + strings.Join(procs, "") + "    BEGIN\n    END.\n  }\n}\n"
}

// formatGroupSpacingDoc builds a codeunit with n procedures, each with a
// CAL032 spacing issue on its assignment line. Body lines are 8+7*i.
func formatGroupSpacingDoc(n int) string {
	procs := make([]string, 0, n)
	for i := 1; i <= n; i++ {
		procs = append(procs, formatGroupSpacingProc(fmt.Sprintf("Proc%02d", i), i, strconv.Itoa(i)))
	}
	return formatGroupUnit(procs...)
}

// formatGroupMixedDoc has 5 CAL032-only procedures followed by 5 CAL030-only
// procedures, so both rules reach the default threshold with distinct ranges.
func formatGroupMixedDoc() string {
	procs := make([]string, 0, 10)
	for i := 1; i <= 5; i++ {
		procs = append(procs, formatGroupSpacingProc(fmt.Sprintf("Spacing%02d", i), i, strconv.Itoa(i)))
	}
	for i := 6; i <= 10; i++ {
		procs = append(procs, formatGroupIndentProc(fmt.Sprintf("Indent%02d", i), i))
	}
	return formatGroupUnit(procs...)
}

// formatGroupOverlongDoc has 5 CAL030 indentation findings plus one
// non-fixable CAL030 line-too-long warning on a long comment line.
func formatGroupOverlongDoc() string {
	procs := make([]string, 0, 6)
	for i := 1; i <= 5; i++ {
		procs = append(procs, formatGroupIndentProc(fmt.Sprintf("Indent%02d", i), i))
	}
	longComment := "      // " + strings.Repeat("x", 140) + "\n"
	longProc := "    PROCEDURE Long@6();\n    BEGIN\n" + longComment + "    END;\n\n"
	return formatGroupUnit(append(procs, longProc)...)
}

func formatGroupUnusedDoc(n int) string {
	procs := make([]string, 0, n)
	for i := 1; i <= n; i++ {
		procs = append(procs, fmt.Sprintf("    PROCEDURE Proc%02d@%d();\n    VAR\n      IntL@1000 : Integer;\n      UnusedL@1001 : Text[50];\n    BEGIN\n      IntL := 1;\n    END;\n\n", i, i))
	}
	return formatGroupUnit(procs...)
}

func formatGroupShowServer(t *testing.T, uri, text string, cfg *config.Config) *Server {
	t.Helper()
	if cfg.LSP.ShowFormatDiagnostics != true {
		cfg.LSP.ShowFormatDiagnostics = true
	}
	return diffScopeTestServer(t, uri, text, lspConfigLoaderFor(cfg))
}

func formatGroupDiagsByCode(diags []LSPDiagnostic, code string) []LSPDiagnostic {
	var out []LSPDiagnostic
	for _, d := range diags {
		if d.Code == code {
			out = append(out, d)
		}
	}
	return out
}

func formatGroupLineRange(doc string, line int) Range {
	lines := strings.Split(doc, "\n")
	return Range{
		Start: Position{Line: line, Character: 0},
		End:   Position{Line: line, Character: len(lines[line])},
	}
}

func formatGroupLineContaining(doc, marker string) int {
	for i, line := range strings.Split(doc, "\n") {
		if strings.Contains(line, marker) {
			return i
		}
	}
	return -1
}

func formatGroupCodeAction(t *testing.T, s *Server, uri string, rng Range, only []string, diags []LSPDiagnostic) []CodeAction {
	t.Helper()
	params := CodeActionParams{
		TextDocument: TextDocumentIdentifier{URI: uri},
		Range:        rng,
		Context:      CodeActionContext{Only: only, Diagnostics: diags},
	}
	data, err := json.Marshal(params)
	if err != nil {
		t.Fatalf("marshal codeAction params: %v", err)
	}
	res, err := s.handleCodeAction(context.Background(), data)
	if err != nil {
		t.Fatalf("handleCodeAction: %v", err)
	}
	actions, ok := res.([]CodeAction)
	if !ok {
		t.Fatalf("codeAction result = %T, want []CodeAction", res)
	}
	return actions
}

func formatGroupActionsByCode(actions []CodeAction, code string) []CodeAction {
	var out []CodeAction
	for _, a := range actions {
		for _, d := range a.Diagnostics {
			if d.Code == code {
				out = append(out, a)
				break
			}
		}
	}
	return out
}

func assertNoFormatQuickFixes(t *testing.T, actions []CodeAction) {
	t.Helper()
	for _, a := range actions {
		for _, d := range a.Diagnostics {
			if _, ok := config.LookupRuleMeta(d.Code); ok && d.Code >= "CAL030" && d.Code <= "CAL034" {
				t.Fatalf("unexpected format Quick Fix: %+v", a)
			}
		}
		for _, code := range []string{"CAL030", "CAL031", "CAL032", "CAL033", "CAL034"} {
			if strings.Contains(a.Title, code) {
				t.Fatalf("unexpected format Quick Fix title %q: %+v", a.Title, a)
			}
		}
	}
}

func TestFormatGroupThresholdsDefaultCustomAndDisabled(t *testing.T) {
	t.Run("default below threshold", func(t *testing.T) {
		doc := formatGroupSpacingDoc(4)
		uri := "file:///C:/work/format-group-4.txt"
		s := formatGroupShowServer(t, uri, doc, config.Default())
		snap, _ := s.DocumentSnapshot(uri)
		diags := s.computeDiagnostics(snap, s.resolveLoadedConfig(snap), PositionEncodingUTF16)
		cal032 := formatGroupDiagsByCode(diags, config.RuleSpacing)
		if len(cal032) != 4 {
			t.Fatalf("CAL032 diagnostics = %d, want 4 individual diagnostics", len(cal032))
		}
		for i, d := range cal032 {
			if len(d.RelatedInformation) != 0 {
				t.Fatalf("individual CAL032[%d] has relatedInformation: %+v", i, d)
			}
			wantLine := 8 + 7*i
			if d.Range != formatGroupLineRange(doc, wantLine) {
				t.Fatalf("CAL032[%d] range = %+v, want line %d", i, d.Range, wantLine)
			}
		}
	})

	t.Run("default at threshold groups", func(t *testing.T) {
		doc := formatGroupSpacingDoc(5)
		uri := "file:///C:/work/format-group-5.txt"
		s := formatGroupShowServer(t, uri, doc, config.Default())
		snap, _ := s.DocumentSnapshot(uri)
		diags := s.computeDiagnostics(snap, s.resolveLoadedConfig(snap), PositionEncodingUTF16)
		cal032 := formatGroupDiagsByCode(diags, config.RuleSpacing)
		if len(cal032) != 1 {
			t.Fatalf("CAL032 diagnostics = %d, want 1 grouped diagnostic", len(cal032))
		}
		d := cal032[0]
		wantRange := formatGroupLineRange(doc, 8)
		if d.Range != wantRange {
			t.Fatalf("grouped range = %+v, want first finding line 8 %+v", d.Range, wantRange)
		}
		if len(d.RelatedInformation) != 5 {
			t.Fatalf("grouped relatedInformation = %d, want 5", len(d.RelatedInformation))
		}
		if !strings.Contains(d.Message, "(5)") {
			t.Fatalf("grouped message = %q, want count (5)", d.Message)
		}
		for i, ri := range d.RelatedInformation {
			wantLine := 8 + 7*i
			if ri.Location.URI != uri {
				t.Fatalf("related[%d] URI = %q, want %q", i, ri.Location.URI, uri)
			}
			if ri.Location.Range != formatGroupLineRange(doc, wantLine) {
				t.Fatalf("related[%d] range = %+v, want line %d %+v", i, ri.Location.Range, wantLine, formatGroupLineRange(doc, wantLine))
			}
			if ri.Message == "" {
				t.Fatalf("related[%d] has empty message", i)
			}
		}
		if d.Source != "prereviewcal" || d.Code != config.RuleSpacing {
			t.Fatalf("grouped diagnostic code/source = %q/%q", d.Code, d.Source)
		}
	})

	customCases := []struct {
		name       string
		configJSON string
		initOpts   any
	}{
		{
			name:       "custom threshold via config file",
			configJSON: `{"lsp":{"showFormatDiagnostics":true,"formatGroupThreshold":2}}`,
			initOpts:   nil,
		},
		{
			name:       "custom threshold via initializationOptions",
			configJSON: `{}`,
			initOpts:   map[string]any{"showFormatDiagnostics": true, "formatGroupThreshold": 2},
		},
	}
	for _, tc := range customCases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeTestFile(t, root+"/.prereviewcal.json", tc.configJSON)
			doc := formatGroupSpacingDoc(2)
			uri := PathToFileURI(root + "/c50500 - Format Group.txt")
			c := startServer(t, nil)
			initializeServer(t, c, []string{"utf-16"}, root, tc.initOpts)
			c.notify("textDocument/didOpen", map[string]any{
				"textDocument": map[string]any{"uri": uri, "languageId": "cal", "version": 1, "text": doc},
			})
			p := recvPublish(t, c)
			cal032 := formatGroupDiagsByCode(p.Diagnostics, config.RuleSpacing)
			if len(cal032) != 1 || len(cal032[0].RelatedInformation) != 2 || !strings.Contains(cal032[0].Message, "(2)") {
				t.Fatalf("threshold=2 CAL032 diagnostics = %+v, want one grouped (2) with 2 related", cal032)
			}
			c.shutdown(2)
			c.notify("exit", nil)
			if code := c.waitExit(); code != 0 {
				t.Fatalf("exit code = %d, want 0", code)
			}
		})
	}

	t.Run("threshold zero disables grouping", func(t *testing.T) {
		root := t.TempDir()
		writeTestFile(t, root+"/.prereviewcal.json", `{"lsp":{"showFormatDiagnostics":true,"formatGroupThreshold":0}}`)
		doc := formatGroupSpacingDoc(6)
		uri := PathToFileURI(root + "/c50500 - Format Group.txt")
		c := startServer(t, nil)
		initializeServer(t, c, []string{"utf-16"}, root, nil)
		c.notify("textDocument/didOpen", map[string]any{
			"textDocument": map[string]any{"uri": uri, "languageId": "cal", "version": 1, "text": doc},
		})
		p := recvPublish(t, c)
		cal032 := formatGroupDiagsByCode(p.Diagnostics, config.RuleSpacing)
		if len(cal032) != 6 {
			t.Fatalf("threshold=0 CAL032 diagnostics = %d, want 6 individual", len(cal032))
		}
		for i, d := range cal032 {
			if len(d.RelatedInformation) != 0 {
				t.Fatalf("threshold=0 CAL032[%d] unexpectedly grouped: %+v", i, d)
			}
		}
		c.shutdown(2)
		c.notify("exit", nil)
		if code := c.waitExit(); code != 0 {
			t.Fatalf("exit code = %d, want 0", code)
		}
	})

	t.Run("rules grouped separately", func(t *testing.T) {
		doc := formatGroupMixedDoc()
		uri := "file:///C:/work/format-group-mixed.txt"
		s := formatGroupShowServer(t, uri, doc, config.Default())
		snap, _ := s.DocumentSnapshot(uri)
		diags := s.computeDiagnostics(snap, s.resolveLoadedConfig(snap), PositionEncodingUTF16)
		cal030 := formatGroupDiagsByCode(diags, config.RuleIndentation)
		cal032 := formatGroupDiagsByCode(diags, config.RuleSpacing)
		if len(cal030) != 1 || len(cal032) != 1 {
			t.Fatalf("mixed format diagnostics CAL030=%d CAL032=%d, want 1 summary each", len(cal030), len(cal032))
		}
		if len(cal030[0].RelatedInformation) != 5 || len(cal032[0].RelatedInformation) != 5 {
			t.Fatalf("related lengths CAL030=%d CAL032=%d, want 5 each", len(cal030[0].RelatedInformation), len(cal032[0].RelatedInformation))
		}
		if !strings.Contains(cal030[0].Message, "(5)") || !strings.Contains(cal032[0].Message, "(5)") {
			t.Fatalf("summary messages = %q / %q, want (5) in both", cal030[0].Message, cal032[0].Message)
		}
		for i, ri := range cal032[0].RelatedInformation {
			want := formatGroupLineRange(doc, 8+7*i)
			if ri.Location.Range != want {
				t.Fatalf("CAL032 related[%d] = %+v, want %+v", i, ri.Location.Range, want)
			}
		}
		for i, ri := range cal030[0].RelatedInformation {
			// Indentation-only procedures start after the 5 spacing procedures.
			want := formatGroupLineRange(doc, 8+7*(i+5))
			if ri.Location.Range != want {
				t.Fatalf("CAL030 related[%d] = %+v, want %+v", i, ri.Location.Range, want)
			}
		}
		// Summaries are ordered in canonical AllRuleCodes order (CAL030 then CAL032).
		idx030, idx032 := -1, -1
		for i, d := range diags {
			if len(d.RelatedInformation) == 0 {
				continue
			}
			switch d.Code {
			case config.RuleIndentation:
				idx030 = i
			case config.RuleSpacing:
				idx032 = i
			}
		}
		if idx030 < 0 || idx032 < 0 || idx030 > idx032 {
			t.Fatalf("summary order CAL030=%d CAL032=%d, want CAL030 before CAL032", idx030, idx032)
		}
	})
}

func TestFormatGroupRelatedInfoOrderAndTailLimit(t *testing.T) {
	const count = 55
	doc := formatGroupSpacingDoc(count)
	uri := "file:///C:/work/format-group-55.txt"
	s := formatGroupShowServer(t, uri, doc, config.Default())
	snap, _ := s.DocumentSnapshot(uri)
	diags := s.computeDiagnostics(snap, s.resolveLoadedConfig(snap), PositionEncodingUTF16)
	cal032 := formatGroupDiagsByCode(diags, config.RuleSpacing)
	if len(cal032) != 1 {
		t.Fatalf("CAL032 diagnostics = %d, want 1 grouped", len(cal032))
	}
	d := cal032[0]
	wantMsg := i18n.Format("rus", i18n.UILSPFormatGroupCAL032, count)
	if d.Message != wantMsg {
		t.Fatalf("grouped message = %q, want %q", d.Message, wantMsg)
	}
	if len(d.RelatedInformation) != maxFormatGroupRelatedInfo+1 {
		t.Fatalf("relatedInformation = %d, want %d (50 + tail)", len(d.RelatedInformation), maxFormatGroupRelatedInfo+1)
	}
	for i := 0; i < maxFormatGroupRelatedInfo; i++ {
		ri := d.RelatedInformation[i]
		want := formatGroupLineRange(doc, 8+7*i)
		if ri.Location.URI != uri || ri.Location.Range != want {
			t.Fatalf("related[%d] = %q %+v, want %q %+v", i, ri.Location.URI, ri.Location.Range, uri, want)
		}
	}
	tail := d.RelatedInformation[maxFormatGroupRelatedInfo]
	lastRange := formatGroupLineRange(doc, 8+7*(count-1))
	if tail.Location.URI != uri || tail.Location.Range != lastRange {
		t.Fatalf("tail location = %q %+v, want last finding %q %+v", tail.Location.URI, tail.Location.Range, uri, lastRange)
	}
	wantTail := i18n.Format("rus", i18n.UILSPFormatGroupMore, count-maxFormatGroupRelatedInfo)
	if tail.Message != wantTail || tail.Message != "...и ещё 5" {
		t.Fatalf("tail message = %q, want %q", tail.Message, wantTail)
	}
}

func TestFormatGroupLocalizationRusAndEnu(t *testing.T) {
	tests := []struct {
		lang      string
		summary   string
		diffTitle string
		fileTitle string
	}{
		{
			lang:      config.LanguageRUS,
			summary:   "некорректные пробелы/интервалы (5)",
			diffTitle: "Исправить CAL032 в изменённых процедурах",
			fileTitle: "Исправить все CAL032 во всём файле",
		},
		{
			lang:      config.LanguageENU,
			summary:   "incorrect spacing (5)",
			diffTitle: "Fix CAL032 in changed procedures",
			fileTitle: "Fix all CAL032 in file",
		},
	}
	for _, tc := range tests {
		t.Run(tc.lang, func(t *testing.T) {
			cfg := config.Default()
			cfg.Language = tc.lang
			cfg.LSP.ShowFormatDiagnostics = true
			doc := formatGroupSpacingDoc(5)
			changed := strings.Replace(doc, "IntL:=5;", "IntL:=50;", 1)
			uri := "file:///C:/work/format-group-loc.txt"
			s := formatGroupShowServer(t, uri, doc, cfg)
			changeDiffScopeDoc(t, s, uri, changed, 2)
			snap, _ := s.DocumentSnapshot(uri)
			diags := s.computeDiagnostics(snap, s.resolveLoadedConfig(snap), PositionEncodingUTF16)
			cal032 := formatGroupDiagsByCode(diags, config.RuleSpacing)
			if len(cal032) != 1 || cal032[0].Message != tc.summary {
				t.Fatalf("summary diagnostics = %+v, want message %q", cal032, tc.summary)
			}
			actions := formatGroupActionsByCode(
				formatGroupCodeAction(t, s, uri, diffScopeFullRange(), []string{CodeActionKindQuickFix}, nil),
				config.RuleSpacing,
			)
			byTitle := make(map[string]CodeAction, len(actions))
			for _, a := range actions {
				byTitle[a.Title] = a
			}
			if _, ok := byTitle[tc.diffTitle]; !ok {
				t.Fatalf("missing diff Quick Fix title %q in %+v", tc.diffTitle, actions)
			}
			if _, ok := byTitle[tc.fileTitle]; !ok {
				t.Fatalf("missing file Quick Fix title %q in %+v", tc.fileTitle, actions)
			}
		})
	}
}

func TestFormatGroupNegativeCases(t *testing.T) {
	t.Run("showFormatDiagnostics false hides diagnostics and quick fixes", func(t *testing.T) {
		doc := formatGroupSpacingDoc(6)
		uri := "file:///C:/work/format-group-hidden.txt"
		s := diffScopeTestServer(t, uri, doc, lspConfigLoaderFor(config.Default()))
		snap, _ := s.DocumentSnapshot(uri)
		diags := s.computeDiagnostics(snap, s.resolveLoadedConfig(snap), PositionEncodingUTF16)
		if len(formatGroupDiagsByCode(diags, config.RuleSpacing)) != 0 {
			t.Fatalf("showFormatDiagnostics=false published CAL032: %+v", diags)
		}
		actions := formatGroupCodeAction(t, s, uri, diffScopeFullRange(), []string{CodeActionKindQuickFix}, nil)
		assertNoFormatQuickFixes(t, actions)
	})

	t.Run("non-fixable CAL030 warning is not grouped and gets no auto fix", func(t *testing.T) {
		doc := formatGroupOverlongDoc()
		warnLine := formatGroupLineContaining(doc, "// xxx")
		if warnLine < 0 {
			t.Fatal("test setup: long comment line not found")
		}
		cfg := config.Default()
		cfg.Language = config.LanguageENU
		cfg.LSP.ShowFormatDiagnostics = true
		uri := "file:///C:/work/format-group-overlong.txt"
		s := formatGroupShowServer(t, uri, doc, cfg)
		snap, _ := s.DocumentSnapshot(uri)
		diags := s.computeDiagnostics(snap, s.resolveLoadedConfig(snap), PositionEncodingUTF16)
		cal030 := formatGroupDiagsByCode(diags, config.RuleIndentation)
		var summary *LSPDiagnostic
		var warning *LSPDiagnostic
		for i := range cal030 {
			d := cal030[i]
			if len(d.RelatedInformation) > 0 {
				summary = &d
				continue
			}
			if d.Range.Start.Line == warnLine {
				warning = &d
			}
		}
		if summary == nil {
			t.Fatalf("missing grouped CAL030 summary in %+v", cal030)
		}
		if warning == nil {
			t.Fatalf("missing individual CAL030 warning at line %d in %+v", warnLine, cal030)
		}
		if len(summary.RelatedInformation) != 5 {
			t.Fatalf("CAL030 summary related = %d, want 5 (warning must be excluded)", len(summary.RelatedInformation))
		}
		if !strings.Contains(summary.Message, "(5)") {
			t.Fatalf("CAL030 summary message = %q, want (5)", summary.Message)
		}
		if warning.Range != formatGroupLineRange(doc, warnLine) {
			t.Fatalf("warning range = %+v, want its own line %d", warning.Range, warnLine)
		}
		for i, ri := range summary.RelatedInformation {
			if ri.Location.Range.Start.Line == warnLine {
				t.Fatalf("non-fixable warning leaked into summary relatedInformation[%d]: %+v", i, ri)
			}
		}
		actions := formatGroupCodeAction(t, s, uri, warning.Range, []string{CodeActionKindQuickFix}, []LSPDiagnostic{*warning})
		assertNoFormatQuickFixes(t, actions)
	})

	t.Run("non-format CAL001 diagnostics are never grouped", func(t *testing.T) {
		doc := formatGroupUnusedDoc(6)
		uri := "file:///C:/work/format-group-cal001.txt"
		s := formatGroupShowServer(t, uri, doc, config.Default())
		snap, _ := s.DocumentSnapshot(uri)
		diags := s.computeDiagnostics(snap, s.resolveLoadedConfig(snap), PositionEncodingUTF16)
		cal001 := formatGroupDiagsByCode(diags, config.RuleUnusedLocalVar)
		if len(cal001) != 6 {
			t.Fatalf("CAL001 diagnostics = %d, want 6 individual diagnostics", len(cal001))
		}
		for i, d := range cal001 {
			if len(d.RelatedInformation) != 0 {
				t.Fatalf("CAL001[%d] must not be grouped: %+v", i, d)
			}
		}
	})
}

func TestFormatQuickFixContextDiagnosticsFiltering(t *testing.T) {
	doc := formatGroupMixedDoc()
	uri := "file:///C:/work/format-group-context.txt"
	s := formatGroupShowServer(t, uri, doc, config.Default())
	snap, _ := s.DocumentSnapshot(uri)
	diags := s.computeDiagnostics(snap, s.resolveLoadedConfig(snap), PositionEncodingUTF16)
	cal030 := formatGroupDiagsByCode(diags, config.RuleIndentation)
	cal032 := formatGroupDiagsByCode(diags, config.RuleSpacing)
	if len(cal030) != 1 || len(cal032) != 1 {
		t.Fatalf("test setup: want grouped CAL030 and CAL032, got %d/%d", len(cal030), len(cal032))
	}
	grouped032 := cal032[0]

	actions := formatGroupCodeAction(t, s, uri, grouped032.Range, []string{CodeActionKindQuickFix}, []LSPDiagnostic{grouped032})
	by032 := formatGroupActionsByCode(actions, config.RuleSpacing)
	if len(by032) == 0 {
		t.Fatalf("no CAL032 Quick Fix for context grouped CAL032: %+v", actions)
	}
	if len(formatGroupActionsByCode(actions, config.RuleIndentation)) != 0 {
		t.Fatalf("context grouped CAL032 leaked CAL030 fixes: %+v", actions)
	}
	for _, a := range by032 {
		if len(a.Diagnostics) != 1 || !reflect.DeepEqual(a.Diagnostics[0], grouped032) {
			t.Fatalf("CAL032 Quick Fix diagnostics = %+v, want exact published %+v", a.Diagnostics, grouped032)
		}
	}

	cal001Context := LSPDiagnostic{
		Range:    grouped032.Range,
		Severity: DiagnosticSeverityInformation,
		Code:     config.RuleUnusedLocalVar,
		Source:   "prereviewcal",
		Message:  "unused",
	}
	noFormat := formatGroupCodeAction(t, s, uri, grouped032.Range, []string{CodeActionKindQuickFix}, []LSPDiagnostic{cal001Context})
	assertNoFormatQuickFixes(t, noFormat)

	// Summaries of different rules sit on their own first findings, so a
	// whole-file request is needed to reach both.
	all := formatGroupCodeAction(t, s, uri, diffScopeFullRange(), []string{CodeActionKindQuickFix}, nil)
	if len(formatGroupActionsByCode(all, config.RuleSpacing)) == 0 || len(formatGroupActionsByCode(all, config.RuleIndentation)) == 0 {
		t.Fatalf("empty context must offer both CAL030 and CAL032 fixes: %+v", all)
	}
}

// TestFormatGroupSummaryNotOnObjectHeader guards the finsql regression: the
// grouped CAL032 summary must not share the OBJECT header range, otherwise a
// finsql diagnostic on that line exposes the "Fix all CAL032" Quick Fix.
func TestFormatGroupSummaryNotOnObjectHeader(t *testing.T) {
	doc := formatGroupSpacingDoc(5)
	uri := "file:///C:/work/format-group-header.txt"
	s := formatGroupShowServer(t, uri, doc, config.Default())
	snap, _ := s.DocumentSnapshot(uri)
	diags := s.computeDiagnostics(snap, s.resolveLoadedConfig(snap), PositionEncodingUTF16)
	cal032 := formatGroupDiagsByCode(diags, config.RuleSpacing)
	if len(cal032) != 1 {
		t.Fatalf("CAL032 diagnostics = %d, want 1 grouped", len(cal032))
	}
	headerRange := formatGroupLineRange(doc, 0)
	if cal032[0].Range == headerRange {
		t.Fatalf("grouped CAL032 anchored on OBJECT header: %+v", cal032[0])
	}

	headerCursor := Range{Start: Position{Line: 0, Character: 0}, End: Position{Line: 0, Character: 0}}
	finsqlDiag := LSPDiagnostic{
		Range:    headerRange,
		Severity: DiagnosticSeverityError,
		Source:   "finsql",
		Message:  "Compilation error: [23462105] A value or an expression was expected.",
	}
	withFinsql := formatGroupCodeAction(t, s, uri, headerCursor, []string{CodeActionKindQuickFix}, []LSPDiagnostic{finsqlDiag})
	assertNoFormatQuickFixes(t, withFinsql)
	if len(withFinsql) != 0 {
		t.Fatalf("finsql context on OBJECT header returned actions: %+v", withFinsql)
	}
	noContext := formatGroupCodeAction(t, s, uri, headerCursor, []string{CodeActionKindQuickFix}, nil)
	assertNoFormatQuickFixes(t, noContext)
	if len(noContext) != 0 {
		t.Fatalf("empty context on OBJECT header returned actions: %+v", noContext)
	}
}

// TestFormatGroupSummaryRangeQuickFixFixesAllFindings checks the positive path:
// requesting Quick Fix on the grouped summary range still offers the full-file
// CAL032 fix, and applying it resolves every finding.
func TestFormatGroupSummaryRangeQuickFixFixesAllFindings(t *testing.T) {
	doc := formatGroupSpacingDoc(5)
	uri := "file:///C:/work/format-group-summary-fix.txt"
	s := formatGroupShowServer(t, uri, doc, config.Default())
	snap, _ := s.DocumentSnapshot(uri)
	diags := s.computeDiagnostics(snap, s.resolveLoadedConfig(snap), PositionEncodingUTF16)
	cal032 := formatGroupDiagsByCode(diags, config.RuleSpacing)
	if len(cal032) != 1 {
		t.Fatalf("CAL032 diagnostics = %d, want 1 grouped", len(cal032))
	}
	summary := cal032[0]

	actions := formatGroupActionsByCode(
		formatGroupCodeAction(t, s, uri, summary.Range, []string{CodeActionKindQuickFix}, []LSPDiagnostic{summary}),
		config.RuleSpacing,
	)
	if len(actions) != 1 || actions[0].Title != "Исправить все CAL032 во всём файле" || actions[0].Edit == nil {
		t.Fatalf("summary range CAL032 actions = %+v, want one full-file action", actions)
	}
	applied := applyLSPEdits(t, doc, actions[0].Edit.Changes[uri], PositionEncodingUTF16)
	for i := 1; i <= 5; i++ {
		want := fmt.Sprintf("IntL := %d;", i)
		if !strings.Contains(applied, want) {
			t.Fatalf("applied text missing %q:\n%s", want, applied)
		}
	}
	if strings.Contains(applied, "IntL:=") {
		t.Fatalf("full-file fix from summary range left CAL032:\n%s", applied)
	}
}

func TestFormatQuickFixExcludedFromOnlyFixAll(t *testing.T) {
	doc := formatGroupSpacingDoc(6)
	uri := "file:///C:/work/format-group-fixall.txt"
	s := formatGroupShowServer(t, uri, doc, config.Default())
	actions := formatGroupCodeAction(t, s, uri, diffScopeFullRange(), []string{CodeActionKindSourceFixAllPreReviewCAL}, nil)
	if len(formatGroupActionsByCode(actions, config.RuleSpacing)) != 0 {
		t.Fatalf("only=[source.fixAll.prereviewcal] returned format Quick Fix: %+v", actions)
	}
	for _, a := range actions {
		if a.Kind == CodeActionKindQuickFix {
			t.Fatalf("only=[source.fixAll.prereviewcal] returned Quick Fix kind: %+v", a)
		}
	}
}

func TestFormatQuickFixUnchangedFileFullOnlyAndIdempotent(t *testing.T) {
	doc := formatGroupSpacingDoc(6)
	uri := "file:///C:/work/format-group-unchanged.txt"
	s := formatGroupShowServer(t, uri, doc, config.Default())
	actions := formatGroupActionsByCode(
		formatGroupCodeAction(t, s, uri, diffScopeFullRange(), []string{CodeActionKindQuickFix}, nil),
		config.RuleSpacing,
	)
	if len(actions) != 1 {
		t.Fatalf("unchanged file CAL032 Quick Fixes = %+v, want only full-file", actions)
	}
	action := actions[0]
	if action.Title != "Исправить все CAL032 во всём файле" {
		t.Fatalf("action title = %q, want full-file title", action.Title)
	}
	if action.Kind != CodeActionKindQuickFix || !action.IsPreferred || action.Edit == nil {
		t.Fatalf("full-file action = %+v, want preferred Quick Fix with edits", action)
	}
	applied := applyLSPEdits(t, doc, action.Edit.Changes[uri], PositionEncodingUTF16)
	for i := 1; i <= 6; i++ {
		want := fmt.Sprintf("IntL := %d;", i)
		if !strings.Contains(applied, want) {
			t.Fatalf("applied text missing %q:\n%s", want, applied)
		}
	}
	if strings.Contains(applied, "IntL:=") {
		t.Fatalf("applied full-file fix left CAL032:\n%s", applied)
	}
	changeDiffScopeDoc(t, s, uri, applied, 2)
	snap, _ := s.DocumentSnapshot(uri)
	diags := s.computeDiagnostics(snap, s.resolveLoadedConfig(snap), PositionEncodingUTF16)
	if len(formatGroupDiagsByCode(diags, config.RuleSpacing)) != 0 {
		t.Fatalf("CAL032 still reported after full-file fix: %+v", diags)
	}
	again := formatGroupActionsByCode(
		formatGroupCodeAction(t, s, uri, diffScopeFullRange(), []string{CodeActionKindQuickFix}, nil),
		config.RuleSpacing,
	)
	if len(again) != 0 {
		t.Fatalf("second codeAction after full-file fix = %+v, want none", again)
	}
}

func TestFormatQuickFixDiffAndFullFileChangedFile(t *testing.T) {
	doc := formatGroupSpacingDoc(6)
	changed := strings.Replace(doc, "IntL:=6;", "IntL:=60;", 1)
	uri := "file:///C:/work/format-group-changed.txt"
	s := formatGroupShowServer(t, uri, doc, config.Default())
	changeDiffScopeDoc(t, s, uri, changed, 2)

	snap, _ := s.DocumentSnapshot(uri)
	diags := s.computeDiagnostics(snap, s.resolveLoadedConfig(snap), PositionEncodingUTF16)
	cal032 := formatGroupDiagsByCode(diags, config.RuleSpacing)
	if len(cal032) != 1 || len(cal032[0].RelatedInformation) != 6 || !strings.Contains(cal032[0].Message, "(6)") {
		t.Fatalf("changed file CAL032 diagnostics = %+v, want grouped (6)", cal032)
	}

	actions := formatGroupActionsByCode(
		formatGroupCodeAction(t, s, uri, diffScopeFullRange(), []string{CodeActionKindQuickFix}, nil),
		config.RuleSpacing,
	)
	if len(actions) != 2 {
		t.Fatalf("changed file CAL032 Quick Fixes = %+v, want diff and full-file", actions)
	}
	var diffAction, fullAction CodeAction
	for _, a := range actions {
		switch a.Title {
		case "Исправить CAL032 в изменённых процедурах":
			diffAction = a
		case "Исправить все CAL032 во всём файле":
			fullAction = a
		default:
			t.Fatalf("unexpected CAL032 Quick Fix title %q", a.Title)
		}
	}
	if diffAction.Title == "" || fullAction.Title == "" {
		t.Fatalf("missing diff/full action: %+v", actions)
	}
	if !diffAction.IsPreferred || fullAction.IsPreferred {
		t.Fatalf("default fixScope=diff preference diff=%v full=%v, want true/false", diffAction.IsPreferred, fullAction.IsPreferred)
	}
	for _, a := range []CodeAction{diffAction, fullAction} {
		if a.Edit == nil || len(a.Diagnostics) != 1 || !reflect.DeepEqual(a.Diagnostics[0], cal032[0]) {
			t.Fatalf("action %q diagnostics = %+v, want exact published summary", a.Title, a.Diagnostics)
		}
	}

	gotDiff := applyLSPEdits(t, changed, diffAction.Edit.Changes[uri], PositionEncodingUTF16)
	wantDiff := strings.Replace(changed, "IntL:=60;", "IntL := 60;", 1)
	if gotDiff != wantDiff {
		t.Fatalf("diff Quick Fix changed wrong procedures:\n--- got ---\n%s\n--- want ---\n%s", gotDiff, wantDiff)
	}
	if strings.Count(gotDiff, "IntL:=") != 5 {
		t.Fatalf("diff Quick Fix must leave the other 5 procedures untouched:\n%s", gotDiff)
	}

	changeDiffScopeDoc(t, s, uri, gotDiff, 3)
	snap, _ = s.DocumentSnapshot(uri)
	diags = s.computeDiagnostics(snap, s.resolveLoadedConfig(snap), PositionEncodingUTF16)
	cal032 = formatGroupDiagsByCode(diags, config.RuleSpacing)
	if len(cal032) != 1 || len(cal032[0].RelatedInformation) != 5 || !strings.Contains(cal032[0].Message, "(5)") {
		t.Fatalf("after diff fix CAL032 diagnostics = %+v, want grouped (5)", cal032)
	}
	afterDiffActions := formatGroupActionsByCode(
		formatGroupCodeAction(t, s, uri, diffScopeFullRange(), []string{CodeActionKindQuickFix}, nil),
		config.RuleSpacing,
	)
	if len(afterDiffActions) != 1 || afterDiffActions[0].Title != "Исправить все CAL032 во всём файле" {
		t.Fatalf("after diff fix CAL032 actions = %+v, want only full-file (clean diff)", afterDiffActions)
	}
	if !afterDiffActions[0].IsPreferred {
		t.Fatalf("full-file action must be preferred when no diff action exists")
	}

	gotFull := applyLSPEdits(t, changed, fullAction.Edit.Changes[uri], PositionEncodingUTF16)
	wantFull := changed
	for _, pair := range [][2]string{
		{"IntL:=1;", "IntL := 1;"}, {"IntL:=2;", "IntL := 2;"},
		{"IntL:=3;", "IntL := 3;"}, {"IntL:=4;", "IntL := 4;"},
		{"IntL:=5;", "IntL := 5;"}, {"IntL:=60;", "IntL := 60;"},
	} {
		wantFull = strings.Replace(wantFull, pair[0], pair[1], 1)
	}
	if gotFull != wantFull {
		t.Fatalf("full-file Quick Fix mismatch:\n--- got ---\n%s\n--- want ---\n%s", gotFull, wantFull)
	}
	if strings.Contains(gotFull, "IntL:=") {
		t.Fatalf("full-file Quick Fix left CAL032:\n%s", gotFull)
	}
}

func TestFormatQuickFixSingleRuleIsolation(t *testing.T) {
	doc := formatGroupUnit(
		"    PROCEDURE Broken@1();\n    VAR\n      IntL@1000 : Integer;\n    BEGIN\n        IntL:=1;\n    END;\n\n",
	)
	uri := "file:///C:/work/format-group-isolation.txt"
	s := formatGroupShowServer(t, uri, doc, config.Default())
	snap, _ := s.DocumentSnapshot(uri)
	diags := s.computeDiagnostics(snap, s.resolveLoadedConfig(snap), PositionEncodingUTF16)
	cal032 := formatGroupDiagsByCode(diags, config.RuleSpacing)
	cal030 := formatGroupDiagsByCode(diags, config.RuleIndentation)
	if len(cal032) != 1 || len(cal030) != 1 {
		t.Fatalf("setup diagnostics CAL030=%d CAL032=%d, want one each", len(cal030), len(cal032))
	}
	actions := formatGroupActionsByCode(
		formatGroupCodeAction(t, s, uri, cal032[0].Range, []string{CodeActionKindQuickFix}, []LSPDiagnostic{cal032[0]}),
		config.RuleSpacing,
	)
	if len(actions) != 1 || actions[0].Edit == nil {
		t.Fatalf("CAL032 Quick Fix actions = %+v, want one full-file action", actions)
	}
	actions030 := formatGroupActionsByCode(
		formatGroupCodeAction(t, s, uri, cal032[0].Range, []string{CodeActionKindQuickFix}, []LSPDiagnostic{cal032[0]}),
		config.RuleIndentation,
	)
	if len(actions030) != 0 {
		t.Fatalf("context CAL032 leaked CAL030 Quick Fix: %+v", actions030)
	}
	applied := applyLSPEdits(t, doc, actions[0].Edit.Changes[uri], PositionEncodingUTF16)
	want := strings.Replace(doc, "        IntL:=1;", "        IntL := 1;", 1)
	if applied != want {
		t.Fatalf("CAL032-only fix changed indentation or missed spacing:\n--- got ---\n%s\n--- want ---\n%s", applied, want)
	}
	changeDiffScopeDoc(t, s, uri, applied, 2)
	snap, _ = s.DocumentSnapshot(uri)
	diags = s.computeDiagnostics(snap, s.resolveLoadedConfig(snap), PositionEncodingUTF16)
	if len(formatGroupDiagsByCode(diags, config.RuleSpacing)) != 0 {
		t.Fatalf("CAL032 still present after CAL032-only fix: %+v", diags)
	}
	if len(formatGroupDiagsByCode(diags, config.RuleIndentation)) == 0 {
		t.Fatalf("CAL030 indentation must remain after CAL032-only fix: %+v", diags)
	}
}

func TestConvertDiagnosticsPreservesNoGrouping(t *testing.T) {
	text := "OBJECT Codeunit 50501 No Group\n{\n  CODE\n  {\n  }\n}\n"
	raw := make([]rules.Diagnostic, 0, 6)
	for i := 0; i < 6; i++ {
		raw = append(raw, rules.Diagnostic{
			Rule:       config.RuleSpacing,
			Severity:   rules.SeverityInfo,
			Line:       i + 1,
			Start:      -1,
			End:        -1,
			Message:    "normalized spacing",
			MessageKey: i18n.MsgCAL032NormalizedSpacing,
			Fixed:      true,
		})
	}
	cfg := config.Default()
	cfg.Language = config.LanguageENU
	cfg.LSP.ShowFormatDiagnostics = true
	public := ConvertDiagnostics(text, raw, cfg, PositionEncodingUTF16, true)
	if len(public) != 6 {
		t.Fatalf("ConvertDiagnostics grouped diagnostics: %d, want 6 individual", len(public))
	}
	for i, d := range public {
		if len(d.RelatedInformation) != 0 {
			t.Fatalf("ConvertDiagnostics[%d] has relatedInformation: %+v", i, d)
		}
	}
	grouped := convertDiagnosticsForURI("file:///C:/work/no-group.txt", text, raw, cfg, PositionEncodingUTF16, true, 5, false)
	cal032 := formatGroupDiagsByCode(grouped, config.RuleSpacing)
	if len(cal032) != 1 || len(cal032[0].RelatedInformation) != 6 {
		t.Fatalf("convertDiagnosticsForURI grouped = %+v, want one summary with 6 related", grouped)
	}
}
