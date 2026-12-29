package lsp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ripside/internal/config"
)

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestLoadConfigFileParsesConfigAndLSP(t *testing.T) {
	root := t.TempDir()
	cfgPath := filepath.Join(root, ".ripside.json")
	writeTestFile(t, cfgPath, `{
		"language": "enu",
		"symbolsDir": "symbols",
		"lsp": {"showFormatDiagnostics": true},
		"rules": {"CAL001": {"enabled": false}}
	}`)
	docPath := filepath.Join(root, "TEST", "nested", "doc.txt")
	writeTestFile(t, docPath, "x")

	loaded, err := LoadConfigFile(root, docPath)
	if err != nil {
		t.Fatalf("LoadConfigFile: %v", err)
	}
	if loaded.ConfigDir != root {
		t.Fatalf("ConfigDir = %q, want %q", loaded.ConfigDir, root)
	}
	if loaded.Config.LanguageValue() != config.LanguageENU {
		t.Fatalf("language = %q, want enu", loaded.Config.LanguageValue())
	}
	if loaded.Config.SymbolsDir != filepath.Join(root, "symbols") {
		t.Fatalf("SymbolsDir = %q, want %q", loaded.Config.SymbolsDir, filepath.Join(root, "symbols"))
	}
	if !loaded.LSP.ShowFormatDiagnostics {
		t.Fatal("LSP.ShowFormatDiagnostics = false, want true")
	}
	if loaded.Config.IsRuleEnabled(config.RuleUnusedLocalVar) {
		t.Fatal("CAL001 should be disabled from config")
	}
	matchPath := MatchPathForFile(docPath, loaded.ConfigDir)
	if matchPath != "TEST/nested/doc.txt" {
		t.Fatalf("MatchPathForFile = %q, want TEST/nested/doc.txt", matchPath)
	}
	if loaded.Config.ForFile(matchPath).IsRuleEnabled(config.RuleLocalVarSuffix) {
		t.Fatal("CAL010 should be excluded for TEST/ path")
	}
}

func TestLoadConfigFileSearchUpwardFromDocument(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, ".ripside.json"), `{"language":"enu"}`)
	docPath := filepath.Join(root, "a", "b", "c.txt")
	writeTestFile(t, docPath, "x")

	loaded, err := LoadConfigFile("", docPath)
	if err != nil {
		t.Fatalf("LoadConfigFile: %v", err)
	}
	if loaded.ConfigDir != root || loaded.Config.LanguageValue() != config.LanguageENU {
		t.Fatalf("loaded = %+v (dir %q)", loaded, loaded.ConfigDir)
	}
	if loaded.LSP.ShowFormatDiagnostics {
		t.Fatal("ShowFormatDiagnostics should default to false")
	}
}

func TestLoadConfigFileWorkspaceRootTakesPrecedence(t *testing.T) {
	rootA := t.TempDir()
	rootB := t.TempDir()
	writeTestFile(t, filepath.Join(rootA, ".ripside.json"), `{"language":"enu","lsp":{"showFormatDiagnostics":true}}`)
	writeTestFile(t, filepath.Join(rootB, ".ripside.json"), `{"language":"rus"}`)
	docPath := filepath.Join(rootB, "obj.txt")
	writeTestFile(t, docPath, "x")

	loaded, err := LoadConfigFile(rootA, docPath)
	if err != nil {
		t.Fatalf("LoadConfigFile: %v", err)
	}
	if loaded.ConfigDir != rootA || loaded.Config.LanguageValue() != config.LanguageENU || !loaded.LSP.ShowFormatDiagnostics {
		t.Fatalf("workspace root config not used: %+v dir=%q", loaded, loaded.ConfigDir)
	}
}

func TestLoadConfigFileAcceptsFileURIWorkspaceRoot(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, ".ripside.json"), `{"language":"enu"}`)
	loaded, err := LoadConfigFile(PathToFileURI(root), "")
	if err != nil {
		t.Fatalf("LoadConfigFile: %v", err)
	}
	if loaded.ConfigDir != root || loaded.Config.LanguageValue() != config.LanguageENU {
		t.Fatalf("loaded = %+v dir=%q", loaded, loaded.ConfigDir)
	}
}

func TestLoadConfigFileFallsBackToLegacyProjectName(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, ".prereviewcal.json"), `{"language":"enu"}`)
	docPath := filepath.Join(root, "sub", "obj.txt")
	writeTestFile(t, docPath, "x")

	loaded, err := LoadConfigFile(root, docPath)
	if err != nil {
		t.Fatalf("LoadConfigFile: %v", err)
	}
	if loaded.ConfigDir != root || loaded.Config.LanguageValue() != config.LanguageENU {
		t.Fatalf("legacy .prereviewcal.json not used: %+v dir=%q", loaded, loaded.ConfigDir)
	}
}

func TestLoadConfigFilePrefersRipSideNameOverLegacyInSameDir(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, ".ripside.json"), `{"language":"enu"}`)
	writeTestFile(t, filepath.Join(root, ".prereviewcal.json"), `{"language":"rus"}`)
	docPath := filepath.Join(root, "obj.txt")
	writeTestFile(t, docPath, "x")

	loaded, err := LoadConfigFile(root, docPath)
	if err != nil {
		t.Fatalf("LoadConfigFile: %v", err)
	}
	if loaded.ConfigDir != root || loaded.Config.LanguageValue() != config.LanguageENU {
		t.Fatalf(".ripside.json must win over .prereviewcal.json: %+v dir=%q", loaded, loaded.ConfigDir)
	}
}

func TestLoadConfigFileNearestDirectoryWinsOverParentWithLegacyName(t *testing.T) {
	root := t.TempDir()
	nested := filepath.Join(root, "nested")
	writeTestFile(t, filepath.Join(root, ".ripside.json"), `{"language":"rus"}`)
	writeTestFile(t, filepath.Join(nested, ".prereviewcal.json"), `{"language":"enu"}`)
	docPath := filepath.Join(nested, "obj.txt")
	writeTestFile(t, docPath, "x")

	loaded, err := LoadConfigFile(root, docPath)
	if err != nil {
		t.Fatalf("LoadConfigFile: %v", err)
	}
	if loaded.ConfigDir != nested || loaded.Config.LanguageValue() != config.LanguageENU {
		t.Fatalf("nearest legacy config not used: %+v dir=%q", loaded, loaded.ConfigDir)
	}
}

func TestLoadConfigFileDefaultsWhenMissing(t *testing.T) {
	root := t.TempDir()
	docPath := filepath.Join(root, "sub", "obj.txt")
	writeTestFile(t, docPath, "x")
	loaded, err := LoadConfigFile(root, docPath)
	if err != nil {
		t.Fatalf("LoadConfigFile: %v", err)
	}
	if loaded.Config == nil || loaded.ConfigDir != "" {
		t.Fatalf("loaded = %+v", loaded)
	}
	if loaded.LSP != config.DefaultLSP() {
		t.Fatalf("LSP = %+v, want default", loaded.LSP)
	}
	if loaded.Config.LanguageValue() != config.LanguageRUS {
		t.Fatalf("language = %q, want default rus", loaded.Config.LanguageValue())
	}
}

func TestLoadConfigFileErrors(t *testing.T) {
	t.Run("invalid local settings preserve project rules and disable NAV", func(t *testing.T) {
		root := t.TempDir()
		writeTestFile(t, filepath.Join(root, ".ripside.json"), `{"rules":{"CAL005":{"enabled":false}}}`)
		writeTestFile(t, filepath.Join(root, config.LocalFileName), `{"finsql":{"database":"private","compileOnSave":true},"lsp":{"fixScope":"bad"}}`)
		loaded, err := LoadConfigFile(root, "")
		if err != nil || loaded.localErr == nil || loaded.Config.IsRuleEnabled(config.RuleNoWith) ||
			loaded.Config.Finsql.Database != "" || loaded.Config.Finsql.CompileOnSave {
			t.Fatalf("invalid local settings changed project behavior: %+v, %v", loaded, err)
		}
	})
	t.Run("invalid config json", func(t *testing.T) {
		root := t.TempDir()
		writeTestFile(t, filepath.Join(root, ".ripside.json"), `{`)
		if _, err := LoadConfigFile(root, ""); err == nil {
			t.Fatal("expected error for invalid config JSON")
		}
	})
	t.Run("invalid lsp section", func(t *testing.T) {
		root := t.TempDir()
		writeTestFile(t, filepath.Join(root, ".ripside.json"), `{"lsp":{"showFormatDiagnostics":"yes"}}`)
		if _, err := LoadConfigFile(root, ""); err == nil {
			t.Fatal("expected error for invalid lsp section")
		}
	})
}

func TestEffectiveConfigDisablesWorkspaceScope(t *testing.T) {
	base := config.Default()
	cfg := EffectiveConfig(base, "")
	for _, meta := range config.AllRuleMeta() {
		enabled := cfg.IsRuleEnabled(meta.ID)
		if meta.Scope == config.ScopeWorkspace {
			if enabled {
				t.Errorf("%s (%s) must be disabled in LSP baseline", meta.ID, meta.Scope)
			}
			continue
		}
		if !enabled {
			t.Errorf("%s (%s) must stay enabled", meta.ID, meta.Scope)
		}
	}
	// The input config must not be mutated.
	for _, meta := range config.AllRuleMeta() {
		if meta.Scope == config.ScopeWorkspace && !base.IsRuleEnabled(meta.ID) {
			t.Errorf("input config mutated: %s disabled", meta.ID)
		}
	}
}

func TestEffectiveConfigAppliesPerFileExclusion(t *testing.T) {
	base := config.Default()
	cfg := EffectiveConfig(base, "TEST/c50100 - Test.txt")
	if cfg.IsRuleEnabled(config.RuleLocalVarSuffix) {
		t.Fatal("CAL010 must be disabled for TEST/ path")
	}
	if cfg.IsRuleEnabled(config.RuleParamSuffix) {
		t.Fatal("CAL011 must be disabled for TEST/ path")
	}
	if !cfg.IsRuleEnabled(config.RuleUnusedLocalVar) {
		t.Fatal("CAL001 must stay enabled for TEST/ path")
	}
	if !base.IsRuleEnabled(config.RuleLocalVarSuffix) {
		t.Fatal("input config mutated")
	}
}

func TestMatchPathForFile(t *testing.T) {
	root := t.TempDir()
	inside := filepath.Join(root, "sub", "obj.txt")
	if got := MatchPathForFile(inside, root); got != "sub/obj.txt" {
		t.Fatalf("inside = %q, want sub/obj.txt", got)
	}
	outside := filepath.Join(t.TempDir(), "other", "obj.txt")
	got := MatchPathForFile(outside, root)
	if !strings.Contains(got, "/") || strings.Contains(got, `\`) {
		t.Fatalf("outside = %q, want slash path", got)
	}
	if got := MatchPathForFile("", root); got != "" {
		t.Fatalf("empty = %q, want empty", got)
	}
}

func TestPathWithinDir(t *testing.T) {
	root := t.TempDir()
	str := filepath.Join(root, "STR")
	str2 := filepath.Join(root, "STR2")
	nested := filepath.Join(str, "Store", "TEST", "c50001.txt")
	cases := []struct {
		name   string
		base   string
		target string
		want   bool
	}{
		{"same dir", str, str, true},
		{"nested file", str, nested, true},
		{"sibling prefix", str, str2, false},
		{"sibling prefix target file", str, filepath.Join(str2, "file.txt"), false},
		{"parent is outside child", filepath.Join(str, "Store"), str, false},
		{"unrelated", t.TempDir(), nested, false},
		{"empty base", "", str, false},
		{"empty target", str, "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := pathWithinDir(tc.base, tc.target); got != tc.want {
				t.Fatalf("pathWithinDir(%q, %q) = %t, want %t", tc.base, tc.target, got, tc.want)
			}
		})
	}
}

func TestLoadConfigFileNestedConfigBeatsWorkspaceRootConfig(t *testing.T) {
	parent := t.TempDir()
	str := filepath.Join(parent, "STR")
	writeTestFile(t, filepath.Join(parent, ".ripside.json"), `{"language":"rus"}`)
	writeTestFile(t, filepath.Join(parent, config.LocalFileName), `{"finsql":{"database":"parent"},"lsp":{"fixScope":"file"}}`)
	writeTestFile(t, filepath.Join(str, ".ripside.json"), `{"language":"enu","symbolsDir":"Store"}`)
	nestedDoc := filepath.Join(str, "Store", "TEST", "c50001 - Test Holding.txt")
	writeTestFile(t, nestedDoc, "x")

	loaded, err := LoadConfigFile(parent, nestedDoc)
	if err != nil {
		t.Fatalf("LoadConfigFile: %v", err)
	}
	if loaded.ConfigDir != str {
		t.Fatalf("ConfigDir = %q, want nested config dir %q", loaded.ConfigDir, str)
	}
	if loaded.Config.Finsql.Database != "" || loaded.LSP.EffectiveFixScope() != "diff" {
		t.Fatal("nested project inherited parent developer settings")
	}
	if loaded.Config.LanguageValue() != config.LanguageENU {
		t.Fatalf("language = %q, want enu", loaded.Config.LanguageValue())
	}
	if loaded.Config.SymbolsDir != filepath.Join(str, "Store") {
		t.Fatalf("SymbolsDir = %q, want %q", loaded.Config.SymbolsDir, filepath.Join(str, "Store"))
	}

	parentDoc := filepath.Join(parent, "obj.txt")
	writeTestFile(t, parentDoc, "x")
	loadedParent, err := LoadConfigFile(parent, parentDoc)
	if err != nil {
		t.Fatalf("LoadConfigFile parent doc: %v", err)
	}
	if loadedParent.ConfigDir != parent || loadedParent.Config.LanguageValue() != config.LanguageRUS {
		t.Fatalf("parent doc config = dir %q lang %q, want root config", loadedParent.ConfigDir, loadedParent.Config.LanguageValue())
	}
	if loadedParent.Config.Finsql.Database != "parent" || loadedParent.LSP.EffectiveFixScope() != "file" {
		t.Fatal("missing developer settings for parent project")
	}
}

func TestLocalLSPTemplateOverridesProjectAndClient(t *testing.T) {
	root := t.TempDir()
	doc := filepath.Join(root, "obj.txt")
	local := filepath.Join(root, config.LocalFileName)
	writeTestFile(t, filepath.Join(root, ".ripside.json"), `{
		"lsp":{"hideGetInlayHints":true,"formatOnType":false,"formatGroupThreshold":8}
	}`)
	template, err := os.ReadFile(filepath.Join("..", "..", ".ripside.local.example.json"))
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, local, string(template))
	var srv *Server
	c := startServer(t, func(s *Server) { srv = s })
	initializeServer(t, c, []string{"utf-16"}, root, map[string]any{
		"showFormatDiagnostics": true, "fixScope": "file", "formatGroupThreshold": 2,
	})
	resolve := func() config.LSPConfig {
		t.Helper()
		loaded, err := srv.ResolveConfig(doc)
		if err != nil || loaded.localErr != nil || loaded.LSP != loaded.Config.LSP {
			t.Fatalf("ResolveConfig = %+v, %v", loaded, err)
		}
		return loaded.LSP
	}
	defaults := config.DefaultLSP()
	got := resolve()
	if got.ShowFormatDiagnostics != defaults.ShowFormatDiagnostics || got.HideGetInlayHints != defaults.HideGetInlayHints ||
		got.FixScope != defaults.EffectiveFixScope() || got.FormatOnType == nil || *got.FormatOnType != defaults.EffectiveFormatOnType() ||
		got.FormatGroupThreshold == nil || *got.FormatGroupThreshold != defaults.EffectiveFormatGroupThreshold() {
		t.Fatalf("template must explicitly restore all defaults, got %+v", got)
	}

	// Omitted fields inherit client and project values. Zero remains explicit.
	writeTestFile(t, local, `{"lsp":{"formatGroupThreshold":0}}`)
	got = resolve()
	if !got.ShowFormatDiagnostics || !got.HideGetInlayHints || got.FixScope != "file" ||
		got.EffectiveFormatOnType() || got.EffectiveFormatGroupThreshold() != 0 {
		t.Fatalf("partial local override = %+v", got)
	}
	if err := os.Remove(local); err != nil {
		t.Fatal(err)
	}
	if got := resolve().EffectiveFormatGroupThreshold(); got != 2 {
		t.Fatalf("threshold after deleting local config = %d, want client value 2", got)
	}
	c.shutdown(2)
	c.notify("exit", nil)
	if code := c.waitExit(); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
}

func resolvedFormatGroupThreshold(t *testing.T, configJSON string, initOptions any) int {
	t.Helper()
	root := t.TempDir()
	if configJSON != "" {
		writeTestFile(t, filepath.Join(root, ".ripside.json"), configJSON)
	}
	docPath := filepath.Join(root, "obj.txt")
	writeTestFile(t, docPath, "x")

	var srv *Server
	c := startServer(t, func(s *Server) { srv = s })
	initializeServer(t, c, []string{"utf-16"}, root, initOptions)
	loaded, err := srv.ResolveConfig(docPath)
	if err != nil {
		t.Fatalf("ResolveConfig: %v", err)
	}
	c.shutdown(2)
	c.notify("exit", nil)
	if code := c.waitExit(); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	return loaded.LSP.EffectiveFormatGroupThreshold()
}

func TestFormatGroupThresholdInitializationOptionsPriority(t *testing.T) {
	cases := []struct {
		name        string
		configJSON  string
		initOptions any
		want        int
	}{
		{"no config and no init uses default", "", nil, 5},
		{"config file value without init", `{"lsp":{"formatGroupThreshold":4}}`, nil, 4},
		{"config file zero disables", `{"lsp":{"formatGroupThreshold":0}}`, nil, 0},
		{"init zero overrides config", `{"lsp":{"formatGroupThreshold":4}}`, map[string]any{"formatGroupThreshold": 0}, 0},
		{"init top level overrides config", `{"lsp":{"formatGroupThreshold":4}}`, map[string]any{"formatGroupThreshold": 3}, 3},
		{"init nested lsp overrides config", `{"lsp":{"formatGroupThreshold":4}}`, map[string]any{"lsp": map[string]any{"formatGroupThreshold": 7}}, 7},
		{"init without field keeps config", `{"lsp":{"formatGroupThreshold":4}}`, map[string]any{"fixScope": "file"}, 4},
		{"init without field uses default", "", map[string]any{"fixScope": "file"}, 5},
		{"negative init ignored", `{"lsp":{"formatGroupThreshold":2}}`, map[string]any{"formatGroupThreshold": -5}, 2},
		{"negative nested init ignored", `{"lsp":{"formatGroupThreshold":2}}`, map[string]any{"lsp": map[string]any{"formatGroupThreshold": -1}}, 2},
		{"invalid type init ignored", `{"lsp":{"formatGroupThreshold":2}}`, map[string]any{"formatGroupThreshold": "five"}, 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := resolvedFormatGroupThreshold(t, tc.configJSON, tc.initOptions); got != tc.want {
				t.Fatalf("resolved threshold = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestParseInitFormatGroupThreshold(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want int
	}{
		{"empty", "", -1},
		{"null", "null", -1},
		{"no field", `{}`, -1},
		{"explicit zero", `{"formatGroupThreshold":0}`, 0},
		{"top level", `{"formatGroupThreshold":3}`, 3},
		{"nested lsp", `{"lsp":{"formatGroupThreshold":7}}`, 7},
		{"nested null", `{"lsp":{"formatGroupThreshold":null}}`, -1},
		{"negative ignored", `{"formatGroupThreshold":-5}`, -1},
		{"string ignored", `{"formatGroupThreshold":"five"}`, -1},
		{"invalid json ignored", `{`, -1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := parseInitFormatGroupThreshold(json.RawMessage(tc.raw))
			if tc.want < 0 {
				if got != nil {
					t.Fatalf("parseInitFormatGroupThreshold(%q) = %d, want nil", tc.raw, *got)
				}
				return
			}
			if got == nil || *got != tc.want {
				t.Fatalf("parseInitFormatGroupThreshold(%q) = %v, want %d", tc.raw, got, tc.want)
			}
		})
	}
}

func TestLSPDiagnosticRelatedInformationJSON(t *testing.T) {
	plain, err := json.Marshal(LSPDiagnostic{Message: "plain"})
	if err != nil {
		t.Fatalf("marshal plain diagnostic: %v", err)
	}
	if strings.Contains(string(plain), "relatedInformation") {
		t.Fatalf("empty RelatedInformation must be omitted: %s", plain)
	}

	data, err := json.Marshal(LSPDiagnostic{
		Message: "group",
		RelatedInformation: []DiagnosticRelatedInformation{{
			Location: Location{URI: "file:///doc.txt"},
			Message:  "first",
		}},
	})
	if err != nil {
		t.Fatalf("marshal grouped diagnostic: %v", err)
	}
	var got struct {
		RelatedInformation []struct {
			Location struct {
				URI string `json:"uri"`
			} `json:"location"`
			Message string `json:"message"`
		} `json:"relatedInformation"`
	}
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("unmarshal grouped diagnostic: %v", err)
	}
	if len(got.RelatedInformation) != 1 {
		t.Fatalf("relatedInformation = %s, want 1 entry", data)
	}
	entry := got.RelatedInformation[0]
	if entry.Location.URI != "file:///doc.txt" || entry.Message != "first" {
		t.Fatalf("relatedInformation[0] = %+v, want uri file:///doc.txt and message first", entry)
	}
}
