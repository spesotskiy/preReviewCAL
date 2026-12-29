package lsp

import (
	"encoding/json"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"ripside/internal/config"
	"ripside/internal/rules"
)

func TestCodeActionCapabilityAndUnopenedDocument(t *testing.T) {
	c := startServer(t, nil)
	res := initializeServer(t, c, []string{"utf-16"}, "", nil)
	provider := res.Capabilities.CodeActionProvider
	if provider == nil {
		t.Fatal("codeActionProvider capability missing")
	}
	wantKinds := []string{CodeActionKindQuickFix, CodeActionKindRefactorExtract, CodeActionKindSourceFixAllRipSide, CodeActionKindFinsqlCompile}
	if len(provider.CodeActionKinds) != len(wantKinds) {
		t.Fatalf("codeActionKinds = %v, want %v", provider.CodeActionKinds, wantKinds)
	}
	for i := range wantKinds {
		if provider.CodeActionKinds[i] != wantKinds[i] {
			t.Fatalf("codeActionKinds = %v, want %v", provider.CodeActionKinds, wantKinds)
		}
	}
	fullRange := Range{Start: Position{Line: 0, Character: 0}, End: Position{Line: 10, Character: 0}}
	actions := requestCodeAction(t, c, 2, "file:///C:/work/not-open.txt", fullRange, nil)
	if len(actions) != 0 {
		t.Fatalf("actions for unopened document = %+v, want empty", actions)
	}
	c.shutdown(3)
	c.notify("exit", nil)
	if code := c.waitExit(); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
}

func onlyRulesConfigLoader(codes ...string) ConfigLoader {
	enabled := make(map[string]bool, len(codes))
	for _, code := range codes {
		enabled[code] = true
	}
	return func(_, _ string) (LoadedConfig, error) {
		cfg := config.Default()
		for _, meta := range config.AllRuleMeta() {
			cfg.SetRuleEnabled(meta.ID, enabled[meta.ID])
		}
		return LoadedConfig{Config: cfg, LSP: config.DefaultLSP()}, nil
	}
}

func requestCodeAction(t *testing.T, c *testClient, id int, uri string, r Range, only []string) []CodeAction {
	t.Helper()
	contextParams := map[string]any{}
	if only != nil {
		contextParams["only"] = only
	}
	c.request(id, "textDocument/codeAction", map[string]any{
		"textDocument": map[string]any{"uri": uri},
		"range": map[string]any{
			"start": map[string]any{"line": r.Start.Line, "character": r.Start.Character},
			"end":   map[string]any{"line": r.End.Line, "character": r.End.Character},
		},
		"context": contextParams,
	})
	wantID := strconv.Itoa(id)
	for {
		m := c.recv()
		if len(m.ID) == 0 {
			continue
		}
		if string(m.ID) != wantID {
			t.Fatalf("codeAction response id = %s, want %s (error %+v)", m.ID, wantID, m.Error)
		}
		if m.Error != nil {
			t.Fatalf("codeAction failed: %+v", m.Error)
		}
		var actions []CodeAction
		if err := json.Unmarshal(m.Result, &actions); err != nil {
			t.Fatalf("decode codeAction result %s: %v", m.Result, err)
		}
		if actions == nil {
			t.Fatalf("codeAction result must be a JSON array, got %s", m.Result)
		}
		return actions
	}
}

func applyLSPEdits(t *testing.T, text string, edits []TextEdit, enc PositionEncoding) string {
	t.Helper()
	conv := NewConverter(text, enc)
	type byteEdit struct {
		start, end int
		newText    string
	}
	bes := make([]byteEdit, 0, len(edits))
	for _, ed := range edits {
		start := conv.PositionToOffset(ed.Range.Start)
		end := conv.PositionToOffset(ed.Range.End)
		if start < 0 || end < start || end > len(text) {
			t.Fatalf("LSP edit out of range: %+v", ed)
		}
		bes = append(bes, byteEdit{start: start, end: end, newText: ed.NewText})
	}
	sort.Slice(bes, func(i, j int) bool {
		if bes[i].start != bes[j].start {
			return bes[i].start > bes[j].start
		}
		return bes[i].end > bes[j].end
	})
	out := text
	for _, be := range bes {
		out = out[:be.start] + be.newText + out[be.end:]
	}
	return out
}

func findActionByKind(actions []CodeAction, kind string) (CodeAction, bool) {
	for _, a := range actions {
		if a.Kind == kind {
			return a, true
		}
	}
	return CodeAction{}, false
}

func findQuickFixByCode(actions []CodeAction, code string) (CodeAction, bool) {
	for _, a := range actions {
		if a.Kind != CodeActionKindQuickFix {
			continue
		}
		for _, d := range a.Diagnostics {
			if d.Code == code {
				return a, true
			}
		}
	}
	return CodeAction{}, false
}

func openCodeActionDoc(t *testing.T, c *testClient, uri, text string) PublishDiagnosticsParams {
	t.Helper()
	c.notify("textDocument/didOpen", map[string]any{
		"textDocument": map[string]any{
			"uri": uri, "languageId": "cal", "version": 1, "text": text,
		},
	})
	return recvPublish(t, c)
}

// editCodeActionDoc simulates a change in the procedure containing before.
func editCodeActionDoc(t *testing.T, c *testClient, uri, text, before, after string) PublishDiagnosticsParams {
	t.Helper()
	base := strings.Replace(text, before, after, 1)
	if base == text {
		t.Fatalf("test setup: %q not found in document", before)
	}
	c.notify("textDocument/didOpen", map[string]any{
		"textDocument": map[string]any{"uri": uri, "languageId": "cal", "version": 0, "text": base},
	})
	recvPublish(t, c)
	c.notify("textDocument/didChange", map[string]any{
		"textDocument":   map[string]any{"uri": uri, "version": 1},
		"contentChanges": []map[string]any{{"text": text}},
	})
	return recvPublish(t, c)
}

const cal020QuickFixDoc = `OBJECT Codeunit 50200 QuickFix
{
  CODE
  {
    PROCEDURE Run@1();
    VAR
      MsgL@1000 : Text[50];
      RecL@1001 : Record 18;
    BEGIN
      MsgL := 'Привет'; RecL.RESET;
    END;
  }
}
`

var cal020QuickFixFixedDoc = strings.Replace(cal020QuickFixDoc, "RecL.RESET;", "RecL.RESET();", 1)

var cal020QuickFixShiftedDoc = strings.Replace(cal020QuickFixDoc, "    BEGIN\n      MsgL", "    BEGIN\n      // moved\n      MsgL", 1)

const cal012QuickFixDoc = `OBJECT Codeunit 50212 QuickFix
{
  CODE
  {
    PROCEDURE Run@1();
    VAR
      XL@1000 : Integer;
    BEGIN
      MESSAGE('Привет'); xl := 1;
    END;
  }
}
`

var cal012QuickFixFixedDoc = strings.Replace(cal012QuickFixDoc, "xl := 1;", "XL := 1;", 1)

const cal001QuickFixDoc = `OBJECT Codeunit 50201 QuickFix
{
  CODE
  {
    PROCEDURE Run@1();
    VAR
      UsedL@1000 : Text[50];
      UnusedL@1001 : Text[50];
    BEGIN
      UsedL := 'Привет';
    END;
  }
}
`

var cal001QuickFixFixedDoc = strings.Replace(cal001QuickFixDoc, "      UnusedL@1001 : Text[50];\n", "", 1)

func TestQuickFixEditsExactForCAL020CAL012CAL001(t *testing.T) {
	fullRange := Range{Start: Position{Line: 0, Character: 0}, End: Position{Line: 100, Character: 0}}
	cases := []struct {
		name     string
		code     string
		doc      string
		fixedDoc string
		want16   Range
		want8    Range
		newText  string
	}{
		{
			name:     "CAL020 call parens with Cyrillic",
			code:     config.RuleCallParens,
			doc:      cal020QuickFixDoc,
			fixedDoc: cal020QuickFixFixedDoc,
			want16: Range{
				Start: Position{Line: 9, Character: 34},
				End:   Position{Line: 9, Character: 34},
			},
			want8: Range{
				Start: Position{Line: 9, Character: 40},
				End:   Position{Line: 9, Character: 40},
			},
			newText: "()",
		},
		{
			name:     "CAL012 casing with Cyrillic",
			code:     config.RuleIdentifierCasing,
			doc:      cal012QuickFixDoc,
			fixedDoc: cal012QuickFixFixedDoc,
			want16: Range{
				Start: Position{Line: 8, Character: 25},
				End:   Position{Line: 8, Character: 27},
			},
			want8: Range{
				Start: Position{Line: 8, Character: 31},
				End:   Position{Line: 8, Character: 33},
			},
			newText: "XL",
		},
		{
			name:     "CAL001 unused local removal",
			code:     config.RuleUnusedLocalVar,
			doc:      cal001QuickFixDoc,
			fixedDoc: cal001QuickFixFixedDoc,
			want16: Range{
				Start: Position{Line: 7, Character: 0},
				End:   Position{Line: 8, Character: 0},
			},
			want8: Range{
				Start: Position{Line: 7, Character: 0},
				End:   Position{Line: 8, Character: 0},
			},
			newText: "",
		},
	}
	for _, tc := range cases {
		for _, encCase := range []struct {
			name      string
			encodings []string
			enc       PositionEncoding
			want      Range
		}{
			{"utf-16", []string{"utf-16"}, PositionEncodingUTF16, tc.want16},
			{"utf-8", []string{"utf-8", "utf-16"}, PositionEncodingUTF8, tc.want8},
		} {
			t.Run(tc.name+"/"+encCase.name, func(t *testing.T) {
				c := startServer(t, func(s *Server) {
					s.SetConfigLoader(onlyRulesConfigLoader(tc.code))
					s.SetDebounce(0)
				})
				initializeServer(t, c, encCase.encodings, "", nil)
				uri := "file:///C:/work/quickfix.txt"
				p := openCodeActionDoc(t, c, uri, tc.doc)
				if !hasCode(p.Diagnostics, tc.code) {
					t.Fatalf("initial diagnostics missing %s: %+v", tc.code, p.Diagnostics)
				}

				actions := requestCodeAction(t, c, 2, uri, fullRange, []string{CodeActionKindQuickFix})
				action, ok := findQuickFixByCode(actions, tc.code)
				if !ok {
					t.Fatalf("no quickfix for %s in %+v", tc.code, actions)
				}
				if action.Title == "" || !action.IsPreferred {
					t.Fatalf("quickfix title=%q isPreferred=%v", action.Title, action.IsPreferred)
				}
				if len(action.Diagnostics) != 1 || action.Diagnostics[0].Code != tc.code {
					t.Fatalf("quickfix diagnostics = %+v", action.Diagnostics)
				}
				if action.Edit == nil {
					t.Fatal("quickfix missing WorkspaceEdit")
				}
				edits := action.Edit.Changes[uri]
				if len(edits) != 1 {
					t.Fatalf("quickfix edits = %+v, want 1 edit", edits)
				}
				wantEdit := TextEdit{Range: encCase.want, NewText: tc.newText}
				if edits[0] != wantEdit {
					t.Fatalf("quickfix edit = %+v, want %+v", edits[0], wantEdit)
				}

				applied := applyLSPEdits(t, tc.doc, edits, encCase.enc)
				if applied != tc.fixedDoc {
					t.Fatalf("applied text mismatch:\n--- got ---\n%s\n--- want ---\n%s", applied, tc.fixedDoc)
				}

				c.notify("textDocument/didChange", map[string]any{
					"textDocument":   map[string]any{"uri": uri, "version": 2},
					"contentChanges": []map[string]any{{"text": applied}},
				})
				p = recvPublish(t, c)
				if p.Version == nil || *p.Version != 2 {
					t.Fatalf("publish after applying edit version = %v, want 2", p.Version)
				}
				if hasCode(p.Diagnostics, tc.code) {
					t.Fatalf("%s still reported after applying quickfix: %+v", tc.code, p.Diagnostics)
				}

				c.shutdown(3)
				c.notify("exit", nil)
				if code := c.waitExit(); code != 0 {
					t.Fatalf("exit code = %d, want 0", code)
				}
			})
		}
	}
}

const fixAllDoc = `OBJECT Codeunit 50230 FixAll
{
  CODE
  {
    PROCEDURE Run@1();
    VAR
      IntL@1000 : Integer;
      CustL@1001 : TEMPORARY Record 18;
      UnusedL@1002 : Text[50];
      BoolL@1003 : Boolean;
      RecL@1004 : Record 18;
    BEGIN
      IntL := 1;
      BoolL := TRUE;
      CustL.Name := 'Cust';
      // OldVal := 1;
      RecL.RESET;
      MESSAGE('%1', IntL);
    END;
  }
}
`

func fixAllAutoFixConfigLoader() ConfigLoader {
	return func(_, _ string) (LoadedConfig, error) {
		cfg := config.Default()
		yes := true
		for _, code := range []string{config.RuleTempPrefix, config.RuleLocalVarOrder} {
			rc := cfg.Rules[code]
			rc.AutoFix = &yes
			cfg.Rules[code] = rc
		}
		return LoadedConfig{Config: cfg, LSP: config.DefaultLSP()}, nil
	}
}

func TestSourceFixAllAppliesSafeFixesAndSkipsOverlappingSort(t *testing.T) {
	fullRange := Range{Start: Position{Line: 0, Character: 0}, End: Position{Line: 100, Character: 0}}
	c := startServer(t, func(s *Server) {
		s.SetConfigLoader(fixAllAutoFixConfigLoader())
		s.SetDebounce(0)
	})
	initializeServer(t, c, []string{"utf-16"}, "", nil)
	uri := "file:///C:/work/fixall.txt"
	p := editCodeActionDoc(t, c, uri, fixAllDoc, "IntL := 1;", "IntL := 0;")
	for _, code := range []string{
		config.RuleCallParens,
		config.RuleUnusedLocalVar,
		config.RuleCommentedCode,
		config.RuleTempPrefix,
		config.RuleLocalVarOrder,
	} {
		if !hasCode(p.Diagnostics, code) {
			t.Fatalf("test setup: missing diagnostic %s in %+v", code, p.Diagnostics)
		}
	}

	// Both rules offer individual fixes before conflicts are resolved.
	quickActions := requestCodeAction(t, c, 2, uri, fullRange, []string{CodeActionKindQuickFix})
	for _, code := range []string{config.RuleTempPrefix, config.RuleLocalVarOrder} {
		if _, ok := findQuickFixByCode(quickActions, code); !ok {
			t.Fatalf("test setup: expected quickfix for %s in %+v", code, quickActions)
		}
	}

	actions := requestCodeAction(t, c, 3, uri, fullRange, []string{CodeActionKindSourceFixAllRipSide})
	if len(actions) != 1 {
		t.Fatalf("source.fixAll actions = %+v, want 1", actions)
	}
	action := actions[0]
	if action.Kind != CodeActionKindSourceFixAllRipSide || action.Title != fixAllTitle {
		t.Fatalf("fixAll action = %+v", action)
	}
	if action.Edit == nil {
		t.Fatal("fixAll action missing WorkspaceEdit")
	}
	edits := action.Edit.Changes[uri]
	if len(edits) == 0 {
		t.Fatal("fixAll action has no edits")
	}
	applied := applyLSPEdits(t, fixAllDoc, edits, PositionEncodingUTF16)

	if !strings.Contains(applied, "RecL.RESET();") {
		t.Fatalf("CAL020 fix missing from fixAll result:\n%s", applied)
	}
	if strings.Contains(applied, "UnusedL@1002") {
		t.Fatalf("CAL001 fix missing from fixAll result:\n%s", applied)
	}
	if strings.Contains(applied, "// OldVal := 1;") {
		t.Fatalf("CAL035 fix missing from fixAll result:\n%s", applied)
	}
	if !strings.Contains(applied, "TempCustL@1001 : TEMPORARY Record 18;") || !strings.Contains(applied, "TempCustL.Name := 'Cust';") {
		t.Fatalf("CAL013 must rename both the declaration and reference:\n%s", applied)
	}
	// Both CAL001 and CAL013 change the VAR block before CAL015 can sort it.
	if strings.Index(applied, "IntL@1000") > strings.Index(applied, "TempCustL@1001") ||
		strings.Index(applied, "IntL@1000") > strings.Index(applied, "RecL@1004") {
		t.Fatalf("CAL015 must be dropped when it overlaps earlier fixes:\n%s", applied)
	}

	c.shutdown(4)
	c.notify("exit", nil)
	if code := c.waitExit(); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
}

const cal015FixAllDoc = `OBJECT Codeunit 50215 FixAll CAL015
{
  CODE
  {
    PROCEDURE Work@1();
    VAR
      IntL@1000 : Integer;
      CustL@1001 : Record 18;
    BEGIN
      IntL := 1;
      CustL.INIT;
    END;
  }
}
`

func TestSourceFixAllCAL015(t *testing.T) {
	for _, autoFix := range []bool{false, true} {
		t.Run("autoFix="+strconv.FormatBool(autoFix), func(t *testing.T) {
			cfg := config.AllDisabled()
			cfg.SetRuleEnabled(config.RuleLocalVarOrder, true)
			rc := cfg.Rules[config.RuleLocalVarOrder]
			rc.AutoFix = &autoFix
			cfg.Rules[config.RuleLocalVarOrder] = rc
			c := startServer(t, func(s *Server) {
				s.SetConfigLoader(lspConfigLoaderFor(cfg))
				s.SetDebounce(0)
			})
			initializeServer(t, c, []string{"utf-16"}, "", nil)
			uri := "file:///C:/work/fixall-cal015.txt"
			p := editCodeActionDoc(t, c, uri, cal015FixAllDoc, "IntL := 1;", "IntL := 0;")
			wantRange := Range{Start: Position{Line: 6, Character: 6}, End: Position{Line: 6, Character: 10}}
			if len(p.Diagnostics) != 1 || p.Diagnostics[0].Code != config.RuleLocalVarOrder ||
				p.Diagnostics[0].Severity != DiagnosticSeverityInformation || p.Diagnostics[0].Range != wantRange {
				t.Fatalf("want one CAL015 information diagnostic on IntL, got %+v", p.Diagnostics)
			}

			fixAll := func(id int) []CodeAction {
				return requestCodeAction(t, c, id, uri, diffScopeFullRange(), []string{CodeActionKindSourceFixAllRipSide})
			}
			actions := fixAll(2)
			if !autoFix {
				if len(actions) != 0 {
					t.Fatalf("autoFix=false must not produce Fix All edits: %+v", actions)
				}
			} else {
				want := TextEdit{
					Range:   Range{Start: Position{Line: 6}, End: Position{Line: 8}},
					NewText: "      CustL@1001 : Record 18;\n      IntL@1000 : Integer;\n",
				}
				if len(actions) != 1 || actions[0].Edit == nil {
					t.Fatalf("expected one Fix All action with edits, got %+v", actions)
				}
				edits := actions[0].Edit.Changes[uri]
				if len(edits) != 1 || edits[0] != want {
					t.Fatalf("CAL015 edits = %+v, want [%+v]", edits, want)
				}
				applied := applyLSPEdits(t, cal015FixAllDoc, edits, PositionEncodingUTF16)
				c.notify("textDocument/didChange", map[string]any{
					"textDocument":   map[string]any{"uri": uri, "version": 2},
					"contentChanges": []map[string]any{{"text": applied}},
				})
				if p := recvPublish(t, c); len(p.Diagnostics) != 0 || len(fixAll(3)) != 0 {
					t.Fatalf("sorted VAR block must be clean: %+v", p.Diagnostics)
				}
			}
			c.shutdown(4)
			c.notify("exit", nil)
			if code := c.waitExit(); code != 0 {
				t.Fatalf("exit code = %d, want 0", code)
			}
		})
	}
}

func TestSourceFixAllExcludesDisabledRules(t *testing.T) {
	loader := func(_, _ string) (LoadedConfig, error) {
		cfg := config.Default()
		disabled := false
		rc := cfg.Rules[config.RuleCallParens]
		rc.Enabled = &disabled
		cfg.Rules[config.RuleCallParens] = rc
		return LoadedConfig{Config: cfg, LSP: config.DefaultLSP()}, nil
	}
	doc := `OBJECT Codeunit 50231 Disabled
{
  CODE
  {
    PROCEDURE Run@1();
    VAR
      XL@1000 : Integer;
    BEGIN
      xl := 1;
      XL := TODAY;
    END;
  }
}
`
	fullRange := Range{Start: Position{Line: 0, Character: 0}, End: Position{Line: 100, Character: 0}}
	c := startServer(t, func(s *Server) {
		s.SetConfigLoader(loader)
		s.SetDebounce(0)
	})
	initializeServer(t, c, []string{"utf-16"}, "", nil)
	uri := "file:///C:/work/fixall-disabled.txt"
	p := editCodeActionDoc(t, c, uri, doc, "xl := 1;", "xl := 0;")
	if !hasCode(p.Diagnostics, config.RuleIdentifierCasing) {
		t.Fatalf("test setup: missing CAL012 in %+v", p.Diagnostics)
	}
	if hasCode(p.Diagnostics, config.RuleCallParens) {
		t.Fatalf("disabled CAL020 must not produce diagnostics: %+v", p.Diagnostics)
	}
	actions := requestCodeAction(t, c, 2, uri, fullRange, []string{CodeActionKindSourceFixAllRipSide})
	if len(actions) != 1 || actions[0].Edit == nil {
		t.Fatalf("fixAll actions = %+v", actions)
	}
	edits := actions[0].Edit.Changes[uri]
	applied := applyLSPEdits(t, doc, edits, PositionEncodingUTF16)
	if !strings.Contains(applied, "XL := 1;") {
		t.Fatalf("CAL012 fix missing from fixAll result:\n%s", applied)
	}
	if strings.Contains(applied, "TODAY()") || !strings.Contains(applied, "XL := TODAY;") {
		t.Fatalf("disabled CAL020 was applied by fixAll:\n%s", applied)
	}
	c.shutdown(3)
	c.notify("exit", nil)
	if code := c.waitExit(); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
}

func TestSourceFixAllDropsOverlappingProposalsAtomically(t *testing.T) {
	fullRange := Range{Start: Position{Line: 0, Character: 0}, End: Position{Line: 100, Character: 0}}
	var srv *Server
	c := startServer(t, func(s *Server) {
		srv = s
		s.SetConfigLoader(onlyRulesConfigLoader())
		s.SetDebounce(0)
	})
	// Use the full-file analysis cache populated by SetTier2Result below.
	initializeServer(t, c, []string{"utf-16"}, "", map[string]any{"fixScope": "file"})
	uri := "file:///C:/work/fixall-overlap.txt"
	openCodeActionDoc(t, c, uri, incrementalDoc)

	raw := []rules.Diagnostic{
		{
			Rule:     config.RuleUnusedLocalVar,
			Severity: rules.SeverityInfo,
			Start:    0,
			End:      6,
			Line:     1,
			Message:  "first",
			Fixes: []rules.Fix{{
				Title: "first fix",
				Edits: []rules.TextEdit{{Start: 5, End: 10, NewText: "AAAAA"}},
			}},
		},
		{
			Rule:     config.RuleUnusedLocalVar,
			Severity: rules.SeverityInfo,
			Start:    0,
			End:      6,
			Line:     1,
			Message:  "second",
			Fixes: []rules.Fix{{
				Title: "second fix",
				Edits: []rules.TextEdit{
					{Start: 8, End: 12, NewText: "BBBB"},
					{Start: 0, End: 2, NewText: "CC"},
				},
			}},
		},
	}
	srv.SetTier2Result(uri, 1, raw, config.Default(), false)
	recvPublish(t, c)

	actions := requestCodeAction(t, c, 2, uri, fullRange, []string{CodeActionKindSourceFixAllRipSide})
	if len(actions) != 1 || actions[0].Edit == nil {
		t.Fatalf("fixAll actions = %+v, want 1", actions)
	}
	edits := actions[0].Edit.Changes[uri]
	if len(edits) != 1 || edits[0].NewText != "AAAAA" {
		t.Fatalf("overlapping proposals were not dropped atomically: %+v", edits)
	}
	applied := applyLSPEdits(t, incrementalDoc, edits, PositionEncodingUTF16)
	want := incrementalDoc[:5] + "AAAAA" + incrementalDoc[10:]
	if applied != want {
		t.Fatalf("applied text mismatch:\n--- got ---\n%s\n--- want ---\n%s", applied, want)
	}
	if strings.Contains(applied, "BBBB") || strings.HasPrefix(applied, "CC") {
		t.Fatalf("rejected proposal edits leaked into applied text:\n%s", applied)
	}
	c.shutdown(3)
	c.notify("exit", nil)
	if code := c.waitExit(); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
}

func TestCodeActionNeverReturnsStaleVersionEdits(t *testing.T) {
	fullRange := Range{Start: Position{Line: 0, Character: 0}, End: Position{Line: 100, Character: 0}}
	c := startServer(t, func(s *Server) {
		s.SetConfigLoader(onlyRulesConfigLoader(config.RuleCallParens))
		s.SetDebounce(5 * time.Second)
	})
	initializeServer(t, c, []string{"utf-16"}, "", nil)
	uri := "file:///C:/work/stale-version.txt"
	p := openCodeActionDoc(t, c, uri, cal020QuickFixDoc)
	if !hasCode(p.Diagnostics, config.RuleCallParens) {
		t.Fatalf("initial diagnostics missing CAL020: %+v", p.Diagnostics)
	}

	v1Actions := requestCodeAction(t, c, 2, uri, fullRange, []string{CodeActionKindQuickFix})
	v1Action, ok := findQuickFixByCode(v1Actions, config.RuleCallParens)
	if !ok || v1Action.Edit == nil {
		t.Fatalf("v1 quickfix missing: %+v", v1Actions)
	}
	v1Edits := v1Action.Edit.Changes[uri]
	if len(v1Edits) != 1 || v1Edits[0].Range.Start.Line != 9 {
		t.Fatalf("v1 edit = %+v, want line 9", v1Edits)
	}

	// didChange to a shifted version of the same issue. The debounced Tier-1
	// run is still pending, so codeAction must compute synchronously for
	// version 2 and never reuse version 1's cached edits (line 9).
	c.notify("textDocument/didChange", map[string]any{
		"textDocument":   map[string]any{"uri": uri, "version": 2},
		"contentChanges": []map[string]any{{"text": cal020QuickFixShiftedDoc}},
	})
	v2Actions := requestCodeAction(t, c, 3, uri, fullRange, []string{CodeActionKindQuickFix})
	v2Action, ok := findQuickFixByCode(v2Actions, config.RuleCallParens)
	if !ok || v2Action.Edit == nil {
		t.Fatalf("v2 quickfix missing: %+v", v2Actions)
	}
	v2Edits := v2Action.Edit.Changes[uri]
	if len(v2Edits) != 1 || v2Edits[0].Range.Start.Line != 10 || v2Edits[0].NewText != "()" {
		t.Fatalf("v2 edit = %+v, want line 10 insertion (no stale v1 edit)", v2Edits)
	}

	// Fixed version 3 must yield no CAL020 quickfix at all.
	c.notify("textDocument/didChange", map[string]any{
		"textDocument":   map[string]any{"uri": uri, "version": 3},
		"contentChanges": []map[string]any{{"text": cal020QuickFixFixedDoc}},
	})
	v3Actions := requestCodeAction(t, c, 4, uri, fullRange, []string{CodeActionKindQuickFix})
	if len(v3Actions) != 0 {
		t.Fatalf("v3 actions = %+v, want none for fixed version", v3Actions)
	}

	c.shutdown(5)
	c.notify("exit", nil)
	if code := c.waitExit(); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
}

func TestCodeActionContextOnlyFiltering(t *testing.T) {
	fullRange := Range{Start: Position{Line: 0, Character: 0}, End: Position{Line: 100, Character: 0}}
	c := startServer(t, func(s *Server) {
		s.SetConfigLoader(onlyRulesConfigLoader(config.RuleCallParens))
		s.SetDebounce(0)
	})
	initializeServer(t, c, []string{"utf-16"}, "", nil)
	uri := "file:///C:/work/only.txt"
	editCodeActionDoc(t, c, uri, cal020QuickFixDoc, "RecL.RESET;", "RecL.INIT;")

	all := requestCodeAction(t, c, 2, uri, fullRange, nil)
	if _, ok := findActionByKind(all, CodeActionKindQuickFix); !ok {
		t.Fatalf("empty only list missing quickfix: %+v", all)
	}
	if _, ok := findActionByKind(all, CodeActionKindSourceFixAllRipSide); !ok {
		t.Fatalf("empty only list missing source.fixAll.ripside: %+v", all)
	}

	onlyQuick := requestCodeAction(t, c, 3, uri, fullRange, []string{CodeActionKindQuickFix})
	if len(onlyQuick) == 0 {
		t.Fatal("only=[quickfix] returned no actions")
	}
	for _, a := range onlyQuick {
		if a.Kind != CodeActionKindQuickFix {
			t.Fatalf("only=[quickfix] returned kind %q", a.Kind)
		}
	}

	onlyFixAll := requestCodeAction(t, c, 4, uri, fullRange, []string{CodeActionKindSourceFixAllRipSide})
	if len(onlyFixAll) != 1 || onlyFixAll[0].Kind != CodeActionKindSourceFixAllRipSide {
		t.Fatalf("only=[source.fixAll.ripside] actions = %+v", onlyFixAll)
	}

	onlyParent := requestCodeAction(t, c, 5, uri, fullRange, []string{CodeActionKindSourceFixAll})
	if len(onlyParent) != 1 || onlyParent[0].Kind != CodeActionKindSourceFixAllRipSide {
		t.Fatalf("only=[source.fixAll] actions = %+v", onlyParent)
	}

	onlyNone := requestCodeAction(t, c, 6, uri, fullRange, []string{"refactor"})
	if len(onlyNone) != 0 {
		t.Fatalf("only=[refactor] actions = %+v, want none", onlyNone)
	}

	// Quickfix actions must intersect the requested range.
	farRange := Range{Start: Position{Line: 0, Character: 0}, End: Position{Line: 0, Character: 5}}
	farActions := requestCodeAction(t, c, 7, uri, farRange, []string{CodeActionKindQuickFix})
	if len(farActions) != 0 {
		t.Fatalf("quickfix actions for unrelated range = %+v, want none", farActions)
	}

	c.shutdown(8)
	c.notify("exit", nil)
	if code := c.waitExit(); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
}

// TestQuickFixFollowsContextDiagnosticSource checks that a per-diagnostic
// Quick Fix is offered only when context.diagnostics carries a ripside
// diagnostic of the same rule, so a finsql diagnostic on the same line never
// exposes it.
func TestQuickFixFollowsContextDiagnosticSource(t *testing.T) {
	uri := "file:///C:/work/context-source.txt"
	s := diffScopeTestServer(t, uri, cal020QuickFixDoc, onlyRulesConfigLoader(config.RuleCallParens))
	snap, _ := s.DocumentSnapshot(uri)
	diags := s.computeDiagnostics(snap, s.resolveLoadedConfig(snap), PositionEncodingUTF16)
	cal020 := formatGroupDiagsByCode(diags, config.RuleCallParens)
	if len(cal020) != 1 {
		t.Fatalf("CAL020 diagnostics = %+v, want one", diags)
	}
	lineRange := formatGroupLineRange(cal020QuickFixDoc, 9)

	finsqlDiag := LSPDiagnostic{
		Range:    lineRange,
		Severity: DiagnosticSeverityError,
		Source:   "finsql",
		Message:  "Compilation error: [23462105] A value or an expression was expected.",
	}
	otherRuleDiag := LSPDiagnostic{
		Range:    lineRange,
		Severity: DiagnosticSeverityInformation,
		Code:     config.RuleUnusedLocalVar,
		Source:   "ripside",
		Message:  "unused",
	}
	ripsideSameRuleDiag := LSPDiagnostic{
		Range:    lineRange,
		Severity: DiagnosticSeverityError,
		Code:     config.RuleCallParens,
		Source:   "ripside",
		Message:  "parens",
	}
	legacySourceDiag := LSPDiagnostic{
		Range:    lineRange,
		Severity: DiagnosticSeverityError,
		Code:     config.RuleCallParens,
		Source:   "prereviewcal",
		Message:  "parens",
	}
	foreignSourceDiag := LSPDiagnostic{
		Range:    lineRange,
		Severity: DiagnosticSeverityError,
		Code:     config.RuleCallParens,
		Source:   "other",
		Message:  "parens",
	}
	cases := []struct {
		name string
		ctx  []LSPDiagnostic
		want bool
	}{
		{name: "empty context", ctx: nil, want: true},
		{name: "own ripside diagnostic", ctx: []LSPDiagnostic{cal020[0]}, want: true},
		{name: "ripside source with same rule", ctx: []LSPDiagnostic{ripsideSameRuleDiag}, want: true},
		{name: "finsql diagnostic only", ctx: []LSPDiagnostic{finsqlDiag}, want: false},
		{name: "other ripside rule", ctx: []LSPDiagnostic{otherRuleDiag}, want: false},
		{name: "legacy prereviewcal source with same rule", ctx: []LSPDiagnostic{legacySourceDiag}, want: false},
		{name: "foreign source with same rule", ctx: []LSPDiagnostic{foreignSourceDiag}, want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			actions := formatGroupCodeAction(t, s, uri, lineRange, []string{CodeActionKindQuickFix}, tc.ctx)
			_, ok := findQuickFixByCode(actions, config.RuleCallParens)
			if ok != tc.want {
				t.Fatalf("CAL020 Quick Fix present = %v, want %v: %+v", ok, tc.want, actions)
			}
			if !tc.want && len(actions) != 0 {
				t.Fatalf("context %q returned Quick Fixes = %+v, want none", tc.name, actions)
			}
		})
	}
}

// The comment before the declaration puts Cyrillic bytes on the insertion line,
// so the UTF-16 and UTF-8 columns differ.
const tempMarkerQuickFixDoc = `OBJECT Codeunit 50240 TempMarker
{
  CODE
  {
    PROCEDURE Run@1();
    VAR
      { Привет } TempBlob@1001 : Record 99008535;
    BEGIN
    END;
  }
}
`

const tempMarkerFixAllDoc = `OBJECT Codeunit 50241 TempMarkerFixAll
{
  CODE
  {
    PROCEDURE Run@1();
    VAR
      CustL@1001 : TEMPORARY Record 18;
      TempBlob@1002 : Record 99008535;
    BEGIN
      CustL.INIT;
    END;
  }
}
`

func tempMarkerConfig(lang string) *config.Config {
	cfg := config.AllDisabled()
	cfg.SetRuleEnabled(config.RuleTempPrefix, true)
	cfg.Language = lang
	return cfg
}

func TestQuickFixAddTemporaryModifierIsManualOnly(t *testing.T) {
	fullRange := Range{Start: Position{Line: 0, Character: 0}, End: Position{Line: 100, Character: 0}}
	titles := map[string]string{
		"rus": "Добавить модификатор TEMPORARY",
		"enu": "Add TEMPORARY modifier",
	}
	const bom = "\ufeff"
	for _, lang := range []string{"rus", "enu"} {
		for _, enc := range []struct {
			name      string
			encodings []string
			posEnc    PositionEncoding
			want      Position
		}{
			{"utf-16", []string{"utf-16"}, PositionEncodingUTF16, Position{Line: 6, Character: 33}},
			{"utf-8", []string{"utf-8", "utf-16"}, PositionEncodingUTF8, Position{Line: 6, Character: 39}},
		} {
			for _, withBOM := range []bool{false, true} {
				name := lang + "/" + enc.name + "/bom=" + strconv.FormatBool(withBOM)
				t.Run(name, func(t *testing.T) {
					prefix := ""
					if withBOM {
						prefix = bom
					}
					doc := prefix + tempMarkerQuickFixDoc
					cfg := tempMarkerConfig(lang)
					c := startServer(t, func(s *Server) {
						s.SetConfigLoader(lspConfigLoaderFor(cfg))
						s.SetDebounce(0)
					})
					initializeServer(t, c, enc.encodings, "", nil)
					uri := "file:///C:/work/temp-marker.txt"
					p := editCodeActionDoc(t, c, uri, doc, "    BEGIN\n    END;", "    BEGIN\n      MESSAGE('x');\n    END;")
					if !hasCode(p.Diagnostics, config.RuleTempPrefix) {
						t.Fatalf("initial diagnostics missing CAL013: %+v", p.Diagnostics)
					}

					actions := requestCodeAction(t, c, 2, uri, fullRange, []string{CodeActionKindQuickFix})
					action, ok := findQuickFixByCode(actions, config.RuleTempPrefix)
					if !ok {
						t.Fatalf("no quickfix for CAL013 in %+v", actions)
					}
					if action.Title != titles[lang] || action.IsPreferred {
						t.Fatalf("quickfix title=%q isPreferred=%v, want %q and false", action.Title, action.IsPreferred, titles[lang])
					}
					if action.Edit == nil {
						t.Fatal("quickfix missing WorkspaceEdit")
					}
					edits := action.Edit.Changes[uri]
					wantEdit := TextEdit{Range: Range{Start: enc.want, End: enc.want}, NewText: "TEMPORARY "}
					if len(edits) != 1 || edits[0] != wantEdit {
						t.Fatalf("quickfix edits = %+v, want [%+v]", edits, wantEdit)
					}
					wantDoc := prefix + strings.Replace(tempMarkerQuickFixDoc, "TempBlob@1001 : Record", "TempBlob@1001 : TEMPORARY Record", 1)
					if applied := applyLSPEdits(t, doc, edits, enc.posEnc); applied != wantDoc {
						t.Fatalf("applied text mismatch:\n--- got ---\n%s\n--- want ---\n%s", applied, wantDoc)
					}

					if fixAll := requestCodeAction(t, c, 3, uri, fullRange, []string{CodeActionKindSourceFixAllRipSide}); len(fixAll) != 0 {
						t.Fatalf("source.fixAll must not offer the manual TEMPORARY fix: %+v", fixAll)
					}

					c.shutdown(4)
					c.notify("exit", nil)
					if code := c.waitExit(); code != 0 {
						t.Fatalf("exit code = %d, want 0", code)
					}
				})
			}
		}
	}
}

func TestSourceFixAllSkipsManualTemporaryModifier(t *testing.T) {
	fullRange := Range{Start: Position{Line: 0, Character: 0}, End: Position{Line: 100, Character: 0}}
	cfg := tempMarkerConfig("enu")
	yes := true
	rc := cfg.Rules[config.RuleTempPrefix]
	rc.AutoFix = &yes
	cfg.Rules[config.RuleTempPrefix] = rc
	c := startServer(t, func(s *Server) {
		s.SetConfigLoader(lspConfigLoaderFor(cfg))
		s.SetDebounce(0)
	})
	initializeServer(t, c, []string{"utf-16"}, "", nil)
	uri := "file:///C:/work/temp-marker-fixall.txt"
	editCodeActionDoc(t, c, uri, tempMarkerFixAllDoc, "CustL.INIT;", "CustL.RESET;")

	actions := requestCodeAction(t, c, 2, uri, fullRange, []string{CodeActionKindSourceFixAllRipSide})
	if len(actions) != 1 || actions[0].Edit == nil {
		t.Fatalf("source.fixAll actions = %+v, want the CustL rename only", actions)
	}
	applied := applyLSPEdits(t, tempMarkerFixAllDoc, actions[0].Edit.Changes[uri], PositionEncodingUTF16)
	if want := strings.ReplaceAll(tempMarkerFixAllDoc, "CustL", "TempCustL"); applied != want {
		t.Fatalf("source.fixAll must rename CustL but not add TEMPORARY:\n--- got ---\n%s\n--- want ---\n%s", applied, want)
	}

	c.shutdown(3)
	c.notify("exit", nil)
	if code := c.waitExit(); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
}
