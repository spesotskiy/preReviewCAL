package lsp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"prereviewcal/internal/config"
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
	cfgPath := filepath.Join(root, ".prereviewcal.json")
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
	writeTestFile(t, filepath.Join(root, ".prereviewcal.json"), `{"language":"enu"}`)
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
	writeTestFile(t, filepath.Join(rootA, ".prereviewcal.json"), `{"language":"enu","lsp":{"showFormatDiagnostics":true}}`)
	writeTestFile(t, filepath.Join(rootB, ".prereviewcal.json"), `{"language":"rus"}`)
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
	writeTestFile(t, filepath.Join(root, ".prereviewcal.json"), `{"language":"enu"}`)
	loaded, err := LoadConfigFile(PathToFileURI(root), "")
	if err != nil {
		t.Fatalf("LoadConfigFile: %v", err)
	}
	if loaded.ConfigDir != root || loaded.Config.LanguageValue() != config.LanguageENU {
		t.Fatalf("loaded = %+v dir=%q", loaded, loaded.ConfigDir)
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
	t.Run("invalid config json", func(t *testing.T) {
		root := t.TempDir()
		writeTestFile(t, filepath.Join(root, ".prereviewcal.json"), `{`)
		if _, err := LoadConfigFile(root, ""); err == nil {
			t.Fatal("expected error for invalid config JSON")
		}
	})
	t.Run("invalid lsp section", func(t *testing.T) {
		root := t.TempDir()
		writeTestFile(t, filepath.Join(root, ".prereviewcal.json"), `{"lsp":{"showFormatDiagnostics":"yes"}}`)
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
	writeTestFile(t, filepath.Join(parent, ".prereviewcal.json"), `{"language":"rus"}`)
	writeTestFile(t, filepath.Join(str, ".prereviewcal.json"), `{"language":"enu","symbolsDir":"Store"}`)
	nestedDoc := filepath.Join(str, "Store", "TEST", "c50001 - Test Holding.txt")
	writeTestFile(t, nestedDoc, "x")

	loaded, err := LoadConfigFile(parent, nestedDoc)
	if err != nil {
		t.Fatalf("LoadConfigFile: %v", err)
	}
	if loaded.ConfigDir != str {
		t.Fatalf("ConfigDir = %q, want nested config dir %q", loaded.ConfigDir, str)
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
}
