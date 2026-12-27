package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLocalSettingsAreIsolatedFromProject(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".prereviewcal.json")
	local := filepath.Join(dir, LocalFileName)
	write := func(name, data string) {
		t.Helper()
		if err := os.WriteFile(name, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(path, `{
		"finsql":{"path":"shared.exe","servername":"shared","database":"shared","compileOnSave":true},
		"navSync":{"databaseAlias":"shared","baseRef":"main","exportDir":"src"},
		"lsp":{"showFormatDiagnostics":true,"fixScope":"file"},
		"rules":{"CAL005":{"enabled":false}},
		"review":{"failOn":"any"}
	}`)
	cfg, err := LoadWithLocal(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Finsql.Path != "" || cfg.Finsql.ServerName != "" || cfg.Finsql.Database != "" ||
		cfg.Finsql.CompileOnSave || cfg.NavSync.DatabaseAlias != "" {
		t.Fatal("project selected a database or enabled compilation")
	}
	write(local, `{
		"finsql":{"path":"private.exe","servername":"localhost","database":"private_db"},
		"navSync":{"databaseAlias":"private_alias","baseRef":"feature"},
		"lsp":{"showFormatDiagnostics":false},
		"rules":{"CAL005":{"enabled":true}},
		"review":{"failOn":"never"},
		"fileNaming":{"template":"{id}.foo"}
	}`)
	cfg, err = LoadWithLocal(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Finsql.Path != "private.exe" || cfg.Finsql.Database != "private_db" ||
		cfg.Finsql.CompileOnSave || cfg.NavSync != (NavSyncConfig{"feature", "src", "private_alias"}) {
		t.Fatalf("unexpected settings: %+v %+v", cfg.Finsql, cfg.NavSync)
	}
	if cfg.LSP.ShowFormatDiagnostics || cfg.LSP.FixScope != "file" ||
		cfg.IsRuleEnabled(RuleNoWith) || cfg.Review.FailOn != FailOnAny || cfg.FileNaming.Extension() != ".txt" {
		t.Fatal("local overrides changed project policy or lost inherited settings")
	}
	data, err := json.Marshal(cfg)
	if err != nil || strings.Contains(string(data), "private") || strings.Contains(string(data), `"finsql"`) {
		t.Fatalf("project serialization must omit the personal connection: %v", err)
	}
	for _, invalid := range []string{`{`, `{"finsql":{"timeoutSeconds":-1}}`, `{"navSync":{"databaseAlias":"bad alias"}}`, `{"lsp":{"fixScope":"bad"}}`} {
		write(local, invalid)
		if _, err := LoadWithLocal(path); err == nil || !strings.Contains(err.Error(), LocalFileName) {
			t.Fatalf("expected local config error for %s, got %v", invalid, err)
		}
		if _, err := Load(path); err != nil {
			t.Fatalf("project load read the local file: %v", err)
		}
	}
}
