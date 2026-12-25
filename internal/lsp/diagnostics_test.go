package lsp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"

	"prereviewcal/internal/config"
	"prereviewcal/internal/rules"
)

func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("repo root: %v", err)
	}
	return root
}

func fixturePath(t *testing.T) string {
	t.Helper()
	return filepath.Join(repoRoot(t), "testdata", "cases", "all_rules_codeunit", "input", "c50100 - All Rules Combined.txt")
}

func fixtureText(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(fixturePath(t))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	return string(data)
}

func initializeServer(t *testing.T, c *testClient, encodings []string, root string, initOptions any) InitializeResult {
	t.Helper()
	caps := map[string]any{}
	if encodings != nil {
		caps["general"] = map[string]any{"positionEncodings": encodings}
	}
	params := map[string]any{
		"clientInfo":   map[string]any{"name": "test-client"},
		"capabilities": caps,
	}
	if root != "" {
		params["rootUri"] = PathToFileURI(root)
	}
	if initOptions != nil {
		params["initializationOptions"] = initOptions
	}
	c.request(1, "initialize", params)
	m := c.recv()
	if m.Error != nil {
		t.Fatalf("initialize failed: %+v", m.Error)
	}
	var res InitializeResult
	if err := json.Unmarshal(m.Result, &res); err != nil {
		t.Fatalf("decode initialize result: %v", err)
	}
	c.notify("initialized", map[string]any{})
	return res
}

func recvPublish(t *testing.T, c *testClient) PublishDiagnosticsParams {
	t.Helper()
	m := c.recv()
	if m.Method != "textDocument/publishDiagnostics" {
		t.Fatalf("notification method = %q, want textDocument/publishDiagnostics", m.Method)
	}
	var p PublishDiagnosticsParams
	if err := json.Unmarshal(m.Params, &p); err != nil {
		t.Fatalf("decode publishDiagnostics: %v (raw %s)", err, m.Params)
	}
	if p.Diagnostics == nil {
		t.Fatalf("diagnostics is nil (JSON null): %s", m.Params)
	}
	return p
}

func hasCode(diags []LSPDiagnostic, code string) bool {
	for _, d := range diags {
		if d.Code == code {
			return true
		}
	}
	return false
}

func findDiag(diags []LSPDiagnostic, code string) (LSPDiagnostic, bool) {
	for _, d := range diags {
		if d.Code == code {
			return d, true
		}
	}
	return LSPDiagnostic{}, false
}

func TestEndToEndFixtureDiagnostics(t *testing.T) {
	root := repoRoot(t)
	text := fixtureText(t)
	fixture := fixturePath(t)
	uri := PathToFileURI(fixture)
	workspaceScoped := map[string]bool{
		"CAL005": true, "CAL024": true, "CAL059": true, "CAL060": true,
		"CAL061": true, "CAL062": true, "CAL063": true, "CAL069": true, "CAL070": true,
	}
	tests := []struct {
		name      string
		encodings []string
		want      PositionEncoding
	}{
		{"utf-16", []string{"utf-16"}, PositionEncodingUTF16},
		{"utf-8", []string{"utf-8", "utf-16"}, PositionEncodingUTF8},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := startServer(t, nil)
			res := initializeServer(t, c, tt.encodings, root, nil)
			if res.Capabilities.PositionEncoding != tt.want {
				t.Fatalf("positionEncoding = %q, want %q", res.Capabilities.PositionEncoding, tt.want)
			}
			syncCaps := res.Capabilities.TextDocumentSync
			if syncCaps == nil {
				t.Fatal("textDocumentSync capability missing")
			}
			if !syncCaps.OpenClose || syncCaps.Change != TextDocumentSyncKindIncremental {
				t.Fatalf("textDocumentSync = %+v", syncCaps)
			}
			if syncCaps.Save == nil || !syncCaps.Save.IncludeText {
				t.Fatalf("textDocumentSync.save = %+v, want includeText true", syncCaps.Save)
			}

			c.notify("textDocument/didOpen", map[string]any{
				"textDocument": map[string]any{
					"uri":        uri,
					"languageId": "cal",
					"version":    1,
					"text":       text,
				},
			})
			p := recvPublish(t, c)
			if p.URI != uri {
				t.Fatalf("publish URI = %q, want %q", p.URI, uri)
			}
			if p.Version == nil || *p.Version != 1 {
				t.Fatalf("publish Version = %v, want 1", p.Version)
			}
			if len(p.Diagnostics) == 0 {
				t.Fatal("expected diagnostics for fixture")
			}
			for _, code := range []string{"CAL001", "CAL002", "CAL003", "CAL004", "CAL012", "CAL020", "CAL021"} {
				if !hasCode(p.Diagnostics, code) {
					t.Errorf("missing diagnostic %s", code)
				}
			}
			for _, code := range []string{"CAL030", "CAL031", "CAL032", "CAL033", "CAL034"} {
				if hasCode(p.Diagnostics, code) {
					t.Errorf("format diagnostic %s must be hidden by default", code)
				}
			}
			for code := range workspaceScoped {
				if hasCode(p.Diagnostics, code) {
					t.Errorf("workspace-scoped rule %s must not fire in LSP baseline", code)
				}
			}
			for _, d := range p.Diagnostics {
				if d.Source != "prereviewcal" {
					t.Errorf("%s source = %q, want prereviewcal", d.Code, d.Source)
				}
				if d.Severity < DiagnosticSeverityError || d.Severity > DiagnosticSeverityHint {
					t.Errorf("%s severity = %d", d.Code, d.Severity)
				}
				if d.Code == "CAL001" || d.Code == "CAL002" || d.Code == "CAL003" {
					if len(d.Tags) != 1 || d.Tags[0] != DiagnosticTagUnnecessary {
						t.Errorf("%s tags = %v, want [1]", d.Code, d.Tags)
					}
				}
				if d.Code == "CAL004" || d.Code == "CAL012" || d.Code == "CAL020" {
					if len(d.Tags) != 0 {
						t.Errorf("%s tags = %v, want none", d.Code, d.Tags)
					}
				}
			}
			// Exact range on a line containing Cyrillic (CAL004 ConfirmMsg).
			cal004, ok := findDiag(p.Diagnostics, "CAL004")
			if !ok {
				t.Fatal("missing CAL004")
			}
			wantRange := Range{Start: Position{Line: 30, Character: 6}, End: Position{Line: 30, Character: 16}}
			if cal004.Range != wantRange {
				t.Fatalf("CAL004 range = %+v, want %+v", cal004.Range, wantRange)
			}
			// Default language in the repository config is rus.
			if !strings.Contains(cal004.Message, "TextConst") {
				t.Fatalf("CAL004 message = %q", cal004.Message)
			}
			if !strings.Contains(cal004.Message, "локальная") {
				t.Fatalf("CAL004 message not localized to rus: %q", cal004.Message)
			}

			c.shutdown(2)
			c.notify("exit", nil)
			if code := c.waitExit(); code != 0 {
				t.Fatalf("exit code = %d, want 0", code)
			}
		})
	}
}

func TestCyrillicRangePositionsEndToEnd(t *testing.T) {
	doc := `OBJECT Codeunit 50110 Cyrillic
{
  CODE
  {
    PROCEDURE Foo@1();
    VAR
      XL@1000 : Integer;
    BEGIN
      MESSAGE('Привет'); xl := 1;
    END;
  }
}
`
	// The "xl" token begins after "      MESSAGE('Привет'); ".
	line8 := strings.Split(doc, "\n")[8]
	byteIndex := strings.Index(line8, "xl")
	if byteIndex < 0 {
		t.Fatal("test fixture missing xl")
	}
	utf16Index := len([]rune(line8[:byteIndex]))
	if byteIndex == utf16Index {
		t.Fatal("test fixture must differ between UTF-8 and UTF-16 columns")
	}
	tests := []struct {
		name      string
		encodings []string
		startChar int
	}{
		{"utf-16", []string{"utf-16"}, utf16Index},
		{"utf-8", []string{"utf-8", "utf-16"}, byteIndex},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := startServer(t, func(s *Server) {
				s.SetConfigLoader(func(_, _ string) (LoadedConfig, error) {
					return LoadedConfig{Config: config.Default(), LSP: config.DefaultLSP()}, nil
				})
			})
			initializeServer(t, c, tt.encodings, "", nil)
			uri := "file:///C:/work/cyr.txt"
			c.notify("textDocument/didOpen", map[string]any{
				"textDocument": map[string]any{
					"uri": uri, "languageId": "cal", "version": 1, "text": doc,
				},
			})
			p := recvPublish(t, c)
			d, ok := findDiag(p.Diagnostics, "CAL012")
			if !ok {
				t.Fatalf("missing CAL012 in %+v", p.Diagnostics)
			}
			if d.Range.Start.Line != 8 || d.Range.Start.Character != tt.startChar {
				t.Fatalf("CAL012 range = %+v, want start line 8 char %d", d.Range, tt.startChar)
			}
			if d.Range.End.Line != 8 || d.Range.End.Character != tt.startChar+2 {
				t.Fatalf("CAL012 range = %+v, want end line 8 char %d", d.Range, tt.startChar+2)
			}
			c.shutdown(2)
			c.notify("exit", nil)
			if code := c.waitExit(); code != 0 {
				t.Fatalf("exit code = %d, want 0", code)
			}
		})
	}
}

func TestCAL006FirstLiteralRangeEndToEnd(t *testing.T) {
	doc := `OBJECT Codeunit 50111 Cyrillic Lift
{
  CODE
  {
    VAR
      CompanyNameL@1000 : TextConst 'ENU=Company name;RUS=Название компании';

    PROCEDURE Initialize@1();
    BEGIN
      { Кириллица до литерала } MESSAGE('Initialize the company %1', CompanyNameL);
      MESSAGE('Second company message');
    END;

    BEGIN
    END.
  }
}
`
	const lit = "'Initialize the company %1'"
	lines := strings.Split(doc, "\n")
	wantLine := -1
	for i, l := range lines {
		if strings.Contains(l, lit) {
			wantLine = i
			break
		}
	}
	if wantLine < 0 {
		t.Fatal("fixture literal not found")
	}
	line := lines[wantLine]
	byteStart := strings.Index(line, lit)
	byteEnd := byteStart + len(lit)
	utf16Col := func(s string) int { return len(utf16.Encode([]rune(s))) }
	tests := []struct {
		name      string
		encodings []string
		startChar int
		endChar   int
	}{
		{"utf-16", []string{"utf-16"}, utf16Col(line[:byteStart]), utf16Col(line[:byteEnd])},
		{"utf-8", []string{"utf-8", "utf-16"}, byteStart, byteEnd},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := startServer(t, func(s *Server) {
				s.SetConfigLoader(func(_, _ string) (LoadedConfig, error) {
					return LoadedConfig{Config: config.Default(), LSP: config.DefaultLSP()}, nil
				})
			})
			initializeServer(t, c, tt.encodings, "", nil)
			uri := "file:///C:/work/cal006-span.txt"
			c.notify("textDocument/didOpen", map[string]any{
				"textDocument": map[string]any{
					"uri": uri, "languageId": "cal", "version": 1, "text": doc,
				},
			})
			p := recvPublish(t, c)
			d, ok := findDiag(p.Diagnostics, config.RuleHardcodedTextConst)
			if !ok {
				t.Fatalf("missing CAL006 in %+v", p.Diagnostics)
			}
			want := Range{
				Start: Position{Line: wantLine, Character: tt.startChar},
				End:   Position{Line: wantLine, Character: tt.endChar},
			}
			if d.Range != want {
				t.Fatalf("CAL006 range = %+v, want %+v (literal line %d)", d.Range, want, wantLine)
			}
			c.shutdown(2)
			c.notify("exit", nil)
			if code := c.waitExit(); code != 0 {
				t.Fatalf("exit code = %d, want 0", code)
			}
		})
	}
}

func TestConvertDiagnosticsCyrillicAndFullLineFallback(t *testing.T) {
	text := "Привет мир\nвторая строка\n"
	// "мир" spans bytes [13, 19).
	diag := rules.Diagnostic{
		Rule:     config.RuleIdentifierCasing,
		Severity: rules.SeverityWarning,
		Start:    13,
		End:      19,
		Line:     1,
		Message:  "msg",
	}
	cfg := config.Default()
	got16 := ConvertDiagnostics(text, []rules.Diagnostic{diag}, cfg, PositionEncodingUTF16, false)
	if len(got16) != 1 {
		t.Fatalf("utf16 diags = %+v", got16)
	}
	want16 := Range{Start: Position{Line: 0, Character: 7}, End: Position{Line: 0, Character: 10}}
	if got16[0].Range != want16 {
		t.Fatalf("utf16 range = %+v, want %+v", got16[0].Range, want16)
	}
	got8 := ConvertDiagnostics(text, []rules.Diagnostic{diag}, cfg, PositionEncodingUTF8, false)
	want8 := Range{Start: Position{Line: 0, Character: 13}, End: Position{Line: 0, Character: 19}}
	if len(got8) != 1 || got8[0].Range != want8 {
		t.Fatalf("utf8 range = %+v, want %+v", got8, want8)
	}

	// A diagnostic without a range highlights the whole 1-based line,
	// excluding the line terminator and counted in the negotiated encoding.
	lineDiag := rules.Diagnostic{
		Rule:     config.RuleSpacing,
		Severity: rules.SeverityInfo,
		Start:    -1,
		End:      -1,
		Line:     2,
		Message:  "line",
	}
	fallback16 := ConvertDiagnostics(text, []rules.Diagnostic{lineDiag}, cfg, PositionEncodingUTF16, true)
	if len(fallback16) != 1 {
		t.Fatalf("fallback16 = %+v", fallback16)
	}
	wantLine16 := Range{Start: Position{Line: 1, Character: 0}, End: Position{Line: 1, Character: 13}}
	if fallback16[0].Range != wantLine16 {
		t.Fatalf("fallback16 range = %+v, want %+v", fallback16[0].Range, wantLine16)
	}
	fallback8 := ConvertDiagnostics(text, []rules.Diagnostic{lineDiag}, cfg, PositionEncodingUTF8, true)
	if len(fallback8) != 1 {
		t.Fatalf("fallback8 = %+v", fallback8)
	}
	wantLine8 := Range{Start: Position{Line: 1, Character: 0}, End: Position{Line: 1, Character: 25}}
	if fallback8[0].Range != wantLine8 {
		t.Fatalf("fallback8 range = %+v, want %+v", fallback8[0].Range, wantLine8)
	}

	// Formatting diagnostics are filtered unless explicitly enabled; cleanup
	// diagnostics (CAL035) are never hidden by that filter.
	formatDiag := rules.Diagnostic{Rule: config.RuleSpacing, Severity: rules.SeverityInfo, Start: 0, End: 1, Line: 1, Message: "fmt"}
	cleanupDiag := rules.Diagnostic{Rule: config.RuleCommentedCode, Severity: rules.SeverityInfo, Start: 0, End: 1, Line: 1, Message: "cleanup"}
	if diags := ConvertDiagnostics(text, []rules.Diagnostic{formatDiag, cleanupDiag}, cfg, PositionEncodingUTF16, false); len(diags) != 1 || diags[0].Code != config.RuleCommentedCode {
		t.Fatalf("default filter diags = %+v", diags)
	}
	if diags := ConvertDiagnostics(text, []rules.Diagnostic{formatDiag, cleanupDiag}, cfg, PositionEncodingUTF16, true); len(diags) != 2 {
		t.Fatalf("show format diags = %+v", diags)
	}

	// Workspace-scoped rules are filtered defensively even if present.
	workspaceDiag := rules.Diagnostic{Rule: config.RuleNoWith, Severity: rules.SeverityWarning, Start: 0, End: 1, Line: 1, Message: "with"}
	if diags := ConvertDiagnostics(text, []rules.Diagnostic{workspaceDiag}, cfg, PositionEncodingUTF16, true); len(diags) != 0 {
		t.Fatalf("workspace diag survived: %+v", diags)
	}
}

func TestFormatDiagnosticsConfigAndInitOptions(t *testing.T) {
	text := fixtureText(t)
	tests := []struct {
		name        string
		configJSON  string
		initOptions any
		wantFormat  bool
	}{
		{"default hidden", `{}`, nil, false},
		{"config true", `{"lsp":{"showFormatDiagnostics":true}}`, nil, true},
		{"init true overrides config false", `{"lsp":{"showFormatDiagnostics":false}}`, map[string]any{"showFormatDiagnostics": true}, true},
		{"init false overrides config true", `{"lsp":{"showFormatDiagnostics":true}}`, map[string]any{"showFormatDiagnostics": false}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeTestFile(t, filepath.Join(root, ".prereviewcal.json"), tt.configJSON)
			c := startServer(t, nil)
			initializeServer(t, c, []string{"utf-16"}, root, tt.initOptions)
			uri := PathToFileURI(filepath.Join(root, "c50100 - All Rules Combined.txt"))
			c.notify("textDocument/didOpen", map[string]any{
				"textDocument": map[string]any{
					"uri": uri, "languageId": "cal", "version": 1, "text": text,
				},
			})
			p := recvPublish(t, c)
			formatCodes := []string{"CAL030", "CAL031", "CAL032", "CAL033", "CAL034"}
			found := 0
			for _, code := range formatCodes {
				if hasCode(p.Diagnostics, code) {
					found++
				}
			}
			if tt.wantFormat && found == 0 {
				t.Fatalf("expected format diagnostics with showFormatDiagnostics=true, got %+v", p.Diagnostics)
			}
			if tt.wantFormat && found != len(formatCodes) {
				t.Fatalf("found %d/5 format rule codes", found)
			}
			if !tt.wantFormat && found != 0 {
				t.Fatalf("expected no format diagnostics, found %d", found)
			}
			c.shutdown(2)
			c.notify("exit", nil)
			if code := c.waitExit(); code != 0 {
				t.Fatalf("exit code = %d, want 0", code)
			}
		})
	}
}

func TestCAL035VisibleByDefault(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, ".prereviewcal.json"), `{}`)
	doc := `OBJECT Codeunit 50101 Commented
{
  CODE
  {
    PROCEDURE Foo@1();
    VAR
      XL@1000 : Integer;
    BEGIN
      // XL := 1;
      XL := 2;
    END;
  }
}
`
	c := startServer(t, nil)
	initializeServer(t, c, []string{"utf-16"}, root, nil)
	uri := PathToFileURI(filepath.Join(root, "c50101 - Commented.txt"))
	c.notify("textDocument/didOpen", map[string]any{
		"textDocument": map[string]any{"uri": uri, "languageId": "cal", "version": 1, "text": doc},
	})
	p := recvPublish(t, c)
	d, ok := findDiag(p.Diagnostics, "CAL035")
	if !ok {
		t.Fatalf("CAL035 must be visible by default, got %+v", p.Diagnostics)
	}
	if d.Source != "prereviewcal" {
		t.Fatalf("CAL035 source = %q", d.Source)
	}
	c.shutdown(2)
	c.notify("exit", nil)
	if code := c.waitExit(); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
}

const incrementalDoc = `OBJECT Codeunit 50110 Demo
{
  CODE
  {
    PROCEDURE Foo@1();
    VAR
      XL@1000 : Integer;
    BEGIN
      xl := 1;
    END;
  }
}
`

func TestIncrementalDidChangeFixesWarningAndDidCloseClearsDiagnostics(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, ".prereviewcal.json"), `{}`)
	var srv *Server
	c := startServer(t, func(s *Server) { srv = s })
	initializeServer(t, c, []string{"utf-16"}, root, nil)
	uri := PathToFileURI(filepath.Join(root, "c50110 - Demo.txt"))
	c.notify("textDocument/didOpen", map[string]any{
		"textDocument": map[string]any{"uri": uri, "languageId": "cal", "version": 1, "text": incrementalDoc},
	})
	p := recvPublish(t, c)
	if !hasCode(p.Diagnostics, "CAL012") {
		t.Fatalf("expected CAL012 before fix, got %+v", p.Diagnostics)
	}

	// Incremental edit: lowercase xl -> uppercase XL on line 8.
	c.notify("textDocument/didChange", map[string]any{
		"textDocument": map[string]any{"uri": uri, "version": 2},
		"contentChanges": []map[string]any{{
			"range": map[string]any{
				"start": map[string]any{"line": 8, "character": 6},
				"end":   map[string]any{"line": 8, "character": 8},
			},
			"text": "XL",
		}},
	})
	p = recvPublish(t, c)
	if p.Version == nil || *p.Version != 2 {
		t.Fatalf("publish version = %v, want 2", p.Version)
	}
	if hasCode(p.Diagnostics, "CAL012") {
		t.Fatalf("CAL012 should be fixed after didChange, got %+v", p.Diagnostics)
	}
	snap, ok := srv.DocumentSnapshot(uri)
	if !ok || snap.Version != 2 || !strings.Contains(snap.Text, "XL := 1;") {
		t.Fatalf("snapshot after didChange = %+v, ok=%v", snap, ok)
	}

	// didSave with IncludeText updates the buffer and republishes diagnostics.
	fixed := strings.Replace(incrementalDoc, "xl := 1;", "XL := 1;", 1)
	c.notify("textDocument/didSave", map[string]any{
		"textDocument": map[string]any{"uri": uri},
		"text":         fixed,
	})
	p = recvPublish(t, c)
	if p.Version == nil || *p.Version != 2 {
		t.Fatalf("didSave publish version = %v, want 2", p.Version)
	}

	// didClose publishes an explicit empty JSON array, not null.
	c.notify("textDocument/didClose", map[string]any{
		"textDocument": map[string]any{"uri": uri},
	})
	m := c.recv()
	if m.Method != "textDocument/publishDiagnostics" {
		t.Fatalf("didClose notification method = %q", m.Method)
	}
	raw := string(m.Params)
	if !strings.Contains(raw, `"diagnostics":[]`) {
		t.Fatalf("didClose params = %s, want \"diagnostics\":[]", raw)
	}
	var closed PublishDiagnosticsParams
	if err := json.Unmarshal(m.Params, &closed); err != nil {
		t.Fatalf("decode didClose diagnostics: %v", err)
	}
	if closed.URI != uri || len(closed.Diagnostics) != 0 || closed.Version != nil {
		t.Fatalf("didClose params = %+v", closed)
	}
	if srv.Documents().Len() != 0 {
		t.Fatalf("document store Len = %d, want 0", srv.Documents().Len())
	}

	c.shutdown(2)
	c.notify("exit", nil)
	if code := c.waitExit(); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
}

func TestExcludePatternTESTPathSuppressesSuffixRules(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, ".prereviewcal.json"), `{}`)
	text := fixtureText(t)
	c := startServer(t, nil)
	initializeServer(t, c, []string{"utf-16"}, root, nil)

	testURI := PathToFileURI(filepath.Join(root, "TEST", "c50100 - Test.txt"))
	c.notify("textDocument/didOpen", map[string]any{
		"textDocument": map[string]any{"uri": testURI, "languageId": "cal", "version": 1, "text": text},
	})
	p := recvPublish(t, c)
	if hasCode(p.Diagnostics, "CAL010") || hasCode(p.Diagnostics, "CAL011") {
		t.Fatalf("CAL010/CAL011 must be excluded under TEST/, got %+v", p.Diagnostics)
	}
	if !hasCode(p.Diagnostics, "CAL012") {
		t.Fatalf("other rules must still run under TEST/, got %+v", p.Diagnostics)
	}

	normalURI := PathToFileURI(filepath.Join(root, "src", "c50100 - Normal.txt"))
	c.notify("textDocument/didOpen", map[string]any{
		"textDocument": map[string]any{"uri": normalURI, "languageId": "cal", "version": 1, "text": text},
	})
	p = recvPublish(t, c)
	if !hasCode(p.Diagnostics, "CAL010") || !hasCode(p.Diagnostics, "CAL011") {
		t.Fatalf("CAL010/CAL011 must fire outside TEST/, got %+v", p.Diagnostics)
	}
	c.shutdown(2)
	c.notify("exit", nil)
	if code := c.waitExit(); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
}

func TestUnparseableBufferDoesNotCrashServer(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, ".prereviewcal.json"), `{}`)
	c := startServer(t, nil)
	initializeServer(t, c, []string{"utf-16"}, root, nil)
	uri := PathToFileURI(filepath.Join(root, "c50110 - Demo.txt"))
	c.notify("textDocument/didOpen", map[string]any{
		"textDocument": map[string]any{"uri": uri, "languageId": "cal", "version": 1, "text": incrementalDoc},
	})
	p := recvPublish(t, c)
	if len(p.Diagnostics) == 0 {
		t.Fatal("expected diagnostics for valid buffer")
	}

	broken := "OBJECT Codeunit 50110 Broken\n{\n  CODE\n  {\n    PROCEDURE Foo@1();\n    BEGIN\n      IF"
	c.notify("textDocument/didChange", map[string]any{
		"textDocument":   map[string]any{"uri": uri, "version": 2},
		"contentChanges": []map[string]any{{"text": broken}},
	})
	p = recvPublish(t, c)
	if p.Version == nil || *p.Version != 2 {
		t.Fatalf("broken publish version = %v, want 2", p.Version)
	}
	if len(p.Diagnostics) == 0 || !hasCode(p.Diagnostics, "SYNTAX") {
		t.Fatalf("broken buffer diagnostics = %+v, want instant SYNTAX error (E10.1)", p.Diagnostics)
	}

	// A subsequent valid full-replace edit resumes diagnostics.
	c.notify("textDocument/didChange", map[string]any{
		"textDocument":   map[string]any{"uri": uri, "version": 3},
		"contentChanges": []map[string]any{{"text": incrementalDoc}},
	})
	p = recvPublish(t, c)
	if p.Version == nil || *p.Version != 3 {
		t.Fatalf("resumed publish version = %v, want 3", p.Version)
	}
	if !hasCode(p.Diagnostics, "CAL012") {
		t.Fatalf("diagnostics did not resume after valid edit: %+v", p.Diagnostics)
	}

	c.shutdown(2)
	c.notify("exit", nil)
	if code := c.waitExit(); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
}

func TestProblemMessageLanguage(t *testing.T) {
	text := fixtureText(t)
	fixture := fixturePath(t)
	uri := PathToFileURI(fixture)
	tests := []struct {
		lang string
		want string
	}{
		{config.LanguageRUS, "неиспользуемый параметр"},
		{config.LanguageENU, "unused parameter"},
	}
	for _, tt := range tests {
		t.Run(tt.lang, func(t *testing.T) {
			lang := tt.lang
			c := startServer(t, func(s *Server) {
				s.SetConfigLoader(func(_, _ string) (LoadedConfig, error) {
					cfg := config.Default()
					cfg.Language = lang
					return LoadedConfig{Config: cfg, LSP: config.DefaultLSP()}, nil
				})
			})
			initializeServer(t, c, []string{"utf-16"}, "", nil)
			c.notify("textDocument/didOpen", map[string]any{
				"textDocument": map[string]any{"uri": uri, "languageId": "cal", "version": 1, "text": text},
			})
			p := recvPublish(t, c)
			d, ok := findDiag(p.Diagnostics, "CAL003")
			if !ok {
				t.Fatalf("missing CAL003 in %+v", p.Diagnostics)
			}
			if !strings.Contains(d.Message, tt.want) {
				t.Fatalf("CAL003 %s message = %q, want substring %q", tt.lang, d.Message, tt.want)
			}
			c.shutdown(2)
			c.notify("exit", nil)
			if code := c.waitExit(); code != 0 {
				t.Fatalf("exit code = %d, want 0", code)
			}
		})
	}
}

func TestResolveWorkspaceRoot(t *testing.T) {
	if got := resolveWorkspaceRoot(InitializeParams{RootURI: "file:///C:/work/root"}); got != `C:\work\root` {
		t.Fatalf("rootUri = %q", got)
	}
	if got := resolveWorkspaceRoot(InitializeParams{
		WorkspaceFolders: []WorkspaceFolder{{URI: "file:///C:/work/folder"}},
		RootPath:         `C:\ignored`,
	}); got != `C:\work\folder` {
		t.Fatalf("workspaceFolders = %q", got)
	}
	if got := resolveWorkspaceRoot(InitializeParams{RootPath: `C:\work\rootpath`}); got != `C:\work\rootpath` {
		t.Fatalf("rootPath = %q", got)
	}
	for _, p := range []string{`\\server\share\folder`, `c:/work/a/../folder`, t.TempDir()} {
		want, ok := FileURIToPath(PathToFileURI(p))
		if got := resolveWorkspaceRoot(InitializeParams{RootPath: p}); !ok || got != want {
			t.Fatalf("rootPath %q = %q, want %q", p, got, want)
		}
	}
	if got := resolveWorkspaceRoot(InitializeParams{}); got != "" {
		t.Fatalf("empty = %q", got)
	}
}

func TestSyntaxMissingEndAnchoredOnProcedureClosingEnd(t *testing.T) {
	text := "OBJECT Codeunit 50515 Missing End LSP\r\n" +
		"{\r\n" +
		"  CODE\r\n" +
		"  {\r\n" +
		"    PROCEDURE PostFuturePeriodVacation@1210012(GenJnlLine@1170000000 : Record 81);\r\n" +
		"    VAR\r\n" +
		"      PayrollLedgerEntry@1210000 : Record 17418;\r\n" +
		"    BEGIN\r\n" +
		"      IF GenJnlLine.\"Payroll Ledger Entry No.\" <> 0 THEN BEGIN\r\n" +
		"        PayrollLedgerEntry.GET(GenJnlLine.\"Payroll Ledger Entry No.\");\r\n" +
		"        IF PayrollLedgerEntry.\"Action Start Date\" < PayrollLedgerEntry.\"Period End Date\" THEN BEGIN\r\n" +
		"          PayrollLedgerEntry.\"Future Period Vacation Posted\" := TRUE;\r\n" +
		"          ASSERTERROR BEGIN\r\n" +
		"            PayrollLedgerEntry.MODIFY;\r\n" +
		"        END\r\n" +
		"      END;\r\n" +
		"    END;\r\n" +
		"\r\n" +
		"    PROCEDURE SetPreviewMode@1210017(NewPreviewMode@1210000 : Boolean);\r\n" +
		"    BEGIN\r\n" +
		"    END;\r\n" +
		"\r\n" +
		"    BEGIN\r\n" +
		"    END.\r\n" +
		"  }\r\n" +
		"}\r\n"

	snap := DocumentSnapshot{URI: "file:///tmp/missing_end.txt", Text: text}
	diags := syntaxDiagnosticsForSnapshot(snap, PositionEncodingUTF16)
	d, ok := findDiag(diags, "SYNTAX")
	if !ok {
		t.Fatalf("expected SYNTAX diagnostic, got %+v", diags)
	}
	if d.Message != "missing 'END'" {
		t.Fatalf("message = %q, want %q", d.Message, "missing 'END'")
	}
	// Line 16 (0-based) is "    END;" closing PostFuturePeriodVacation, NOT line 18 ("    PROCEDURE SetPreviewMode...").
	if d.Range.Start.Line != 16 || d.Range.Start.Character != 4 || d.Range.End.Line != 16 || d.Range.End.Character != 8 {
		t.Fatalf("range = %+v, want line 16 chars 4..8 (\"END;\")", d.Range)
	}
}
