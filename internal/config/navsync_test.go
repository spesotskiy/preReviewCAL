package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func navSyncJSON(t *testing.T, sections map[string]any) []byte {
	t.Helper()
	wrapped := map[string]any{}
	if sections != nil {
		wrapped["navSync"] = sections
	}
	data, err := json.Marshal(wrapped)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestNavSyncExportDirRejectsWindowsAliases(t *testing.T) {
	for _, dir := range []string{
		".git", ".GIT", ".git.", ".git ", "src/.git.", "src/.git/hooks", "a/CON", "NUL", "src/nul.txt",
		"objects/COM1.bak", "lpt9", "trailing.", "src/trailing./x", "src/trailing /x", "bad*name", "bad?name", "bad|name",
	} {
		if err := (NavSyncConfig{ExportDir: dir}).Validate(); err == nil {
			t.Errorf("ExportDir %q accepted, want rejection", dir)
		}
	}
	for _, dir := range []string{".github", "objects/codeunits", "src/CONFIG", "COM10", "src/.gitignore", "./src/objects/"} {
		if err := (NavSyncConfig{ExportDir: dir}).Validate(); err != nil {
			t.Errorf("ExportDir %q rejected: %v", dir, err)
		}
	}
}

func TestEffectiveFieldsAreDecoupled(t *testing.T) {
	c := NavSyncConfig{BaseRef: "origin/release", ExportDir: "../escape"}
	if got := c.EffectiveBaseRef(); got != "origin/release" {
		t.Errorf("EffectiveBaseRef() = %q, want the valid BaseRef despite invalid ExportDir", got)
	}
	if got := c.EffectiveExportDir(); got != DefaultNavSyncExportDir {
		t.Errorf("EffectiveExportDir() = %q, want default for invalid ExportDir", got)
	}
	c = NavSyncConfig{BaseRef: "-bad", ExportDir: "objects/codeunits"}
	if got := c.EffectiveExportDir(); got != "objects/codeunits" {
		t.Errorf("EffectiveExportDir() = %q, want the valid ExportDir despite invalid BaseRef", got)
	}
	if got := c.EffectiveBaseRef(); got != DefaultNavSyncBaseRef {
		t.Errorf("EffectiveBaseRef() = %q, want default for invalid BaseRef", got)
	}
}

func TestNavSyncDefaults(t *testing.T) {
	want := NavSyncConfig{BaseRef: "", ExportDir: ".", DatabaseAlias: ""}
	if got := DefaultNavSync(); got != want {
		t.Errorf("DefaultNavSync() = %+v, want %+v", got, want)
	}
	if got := Default().NavSync; got != want {
		t.Errorf("Default().NavSync = %+v, want %+v", got, want)
	}
	if got := (NavSyncConfig{}).EffectiveBaseRef(); got != "" {
		t.Errorf("zero EffectiveBaseRef() = %q, want %q", got, "")
	}
	if got := (NavSyncConfig{}).EffectiveExportDir(); got != "." {
		t.Errorf("zero EffectiveExportDir() = %q, want %q", got, ".")
	}

	data, err := json.Marshal(Default())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"navSync":{"baseRef":"","exportDir":"."}`) {
		t.Errorf("marshaled Default() missing navSync defaults: %s", data)
	}
}

func TestNavSyncParseRoundTripAndLoad(t *testing.T) {
	raw := navSyncJSON(t, map[string]any{
		"baseRef":       "origin/master",
		"exportDir":     "./src/objects/",
		"databaseAlias": "shared-dev_1",
	})
	cfg, err := Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	want := NavSyncConfig{BaseRef: "origin/master", ExportDir: "src/objects"}
	if cfg.NavSync != want {
		t.Fatalf("Parse NavSync = %+v, want %+v", cfg.NavSync, want)
	}

	// Marshal -> Parse round-trip preserves the normalized values.
	marshaled, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	again, err := Parse(marshaled)
	if err != nil {
		t.Fatal(err)
	}
	if again.NavSync != want {
		t.Errorf("round-trip NavSync = %+v, want %+v", again.NavSync, want)
	}

	// Load round-trip through a real file.
	path := filepath.Join(t.TempDir(), ".prereviewcal.json")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.NavSync != want {
		t.Errorf("Load NavSync = %+v, want %+v", loaded.NavSync, want)
	}
}

func TestNavSyncMissingSectionKeepsDefaultsAndExistingKeys(t *testing.T) {
	cfg, err := Parse([]byte(`{"encoding":"utf-8","language":"enu","rules":{"CAL005":{"enabled":false}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.NavSync != DefaultNavSync() {
		t.Errorf("NavSync without section = %+v, want defaults %+v", cfg.NavSync, DefaultNavSync())
	}
	if cfg.Encoding != "utf-8" || cfg.Language != LanguageENU {
		t.Errorf("existing keys changed: encoding=%q language=%q", cfg.Encoding, cfg.Language)
	}
	if cfg.IsRuleEnabled(RuleNoWith) {
		t.Error("CAL005 override lost when navSync section is absent")
	}

	// An explicit null section also keeps the defaults.
	cfg, err = Parse([]byte(`{"navSync":null}`))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.NavSync != DefaultNavSync() {
		t.Errorf("NavSync with null section = %+v, want defaults", cfg.NavSync)
	}
}

func TestNavSyncExplicitEmptyFallsBackToDefaults(t *testing.T) {
	cfg, err := Parse([]byte(`{"navSync":{"baseRef":"","exportDir":"","databaseAlias":""}}`))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.NavSync != DefaultNavSync() {
		t.Errorf("NavSync with empty fields = %+v, want defaults %+v", cfg.NavSync, DefaultNavSync())
	}
}

func TestNavSyncPartialSectionsMergeOnDefaults(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want NavSyncConfig
	}{
		{"only baseRef", `{"navSync":{"baseRef":"develop"}}`,
			NavSyncConfig{BaseRef: "develop", ExportDir: ".", DatabaseAlias: ""}},
		{"project alias ignored", `{"navSync":{"databaseAlias":"prod"}}`, DefaultNavSync()},
		{"windows separators normalized", `{"navSync":{"exportDir":"src\\objects"}}`,
			NavSyncConfig{BaseRef: "", ExportDir: "src/objects", DatabaseAlias: ""}},
		{"dot segments cleaned", `{"navSync":{"exportDir":"./a/./b/"}}`,
			NavSyncConfig{BaseRef: "", ExportDir: "a/b", DatabaseAlias: ""}},
		{"full ref and trimmed values", `{"navSync":{"baseRef":" refs/heads/release-1 ","exportDir":" objects "}}`,
			NavSyncConfig{BaseRef: "refs/heads/release-1", ExportDir: "objects", DatabaseAlias: ""}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := Parse([]byte(tc.raw))
			if err != nil {
				t.Fatal(err)
			}
			if cfg.NavSync != tc.want {
				t.Errorf("NavSync = %+v, want %+v", cfg.NavSync, tc.want)
			}
		})
	}
}

func TestNavSyncInvalidValuesRejected(t *testing.T) {
	cases := []struct {
		name   string
		nav    map[string]any
		errHas string
	}{
		// BaseRef: option-like, traversal-like and malformed refs.
		{"baseRef leading dash", map[string]any{"baseRef": "-evil"}, "navSync.baseRef"},
		{"baseRef double dot", map[string]any{"baseRef": "a..b"}, "navSync.baseRef"},
		{"baseRef reflog syntax", map[string]any{"baseRef": "a@{1}"}, "navSync.baseRef"},
		{"baseRef whitespace", map[string]any{"baseRef": "a b"}, "navSync.baseRef"},
		{"baseRef leading slash", map[string]any{"baseRef": "/master"}, "navSync.baseRef"},
		{"baseRef trailing slash", map[string]any{"baseRef": "master/"}, "navSync.baseRef"},
		{"baseRef empty component", map[string]any{"baseRef": "a//b"}, "navSync.baseRef"},
		{"baseRef dot component", map[string]any{"baseRef": ".hidden/x"}, "navSync.baseRef"},
		{"baseRef lock suffix", map[string]any{"baseRef": "master.lock"}, "navSync.baseRef"},
		{"baseRef colon", map[string]any{"baseRef": "a:b"}, "navSync.baseRef"},
		{"baseRef backslash", map[string]any{"baseRef": `a\b`}, "navSync.baseRef"},
		{"baseRef bare at", map[string]any{"baseRef": "@"}, "navSync.baseRef"},
		// ExportDir: traversal and absolute/UNC/drive paths, both OS styles.
		{"exportDir parent traversal", map[string]any{"exportDir": "../outside"}, "navSync.exportDir"},
		{"exportDir nested traversal", map[string]any{"exportDir": "a/../../outside"}, "navSync.exportDir"},
		{"exportDir windows traversal", map[string]any{"exportDir": `..\outside`}, "navSync.exportDir"},
		{"exportDir inner dotdot", map[string]any{"exportDir": "a/../b"}, "navSync.exportDir"},
		{"exportDir unix absolute", map[string]any{"exportDir": "/abs/path"}, "navSync.exportDir"},
		{"exportDir windows drive absolute", map[string]any{"exportDir": `C:\exports`}, "navSync.exportDir"},
		{"exportDir windows drive relative", map[string]any{"exportDir": "C:exports"}, "navSync.exportDir"},
		{"exportDir windows UNC", map[string]any{"exportDir": `\\server\share`}, "navSync.exportDir"},
		{"exportDir windows rooted", map[string]any{"exportDir": `\exports`}, "navSync.exportDir"},
		// DatabaseAlias: separators, spaces and malformed tokens.
		{"alias with space", map[string]any{"databaseAlias": "bad alias"}, "navSync.databaseAlias"},
		{"alias with slash", map[string]any{"databaseAlias": "a/b"}, "navSync.databaseAlias"},
		{"alias with backslash", map[string]any{"databaseAlias": `a\b`}, "navSync.databaseAlias"},
		{"alias with colon", map[string]any{"databaseAlias": "alias:1"}, "navSync.databaseAlias"},
		{"alias leading dash", map[string]any{"databaseAlias": "-alias"}, "navSync.databaseAlias"},
		{"alias trailing dot", map[string]any{"databaseAlias": "alias."}, "navSync.databaseAlias"},
		{"alias double dot", map[string]any{"databaseAlias": "a..b"}, "navSync.databaseAlias"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw := navSyncJSON(t, tc.nav)
			if _, localOnly := tc.nav["databaseAlias"]; !localOnly {
				if cfg, err := Parse(raw); cfg != nil || err == nil || !strings.Contains(err.Error(), tc.errHas) {
					t.Fatalf("expected project validation error for %s, got %v", tc.errHas, err)
				}
			}
			cfg := Default()
			err := cfg.applyLocal(raw)
			if err == nil {
				t.Fatalf("applyLocal(%v) succeeded with cfg %+v, want error", tc.nav, cfg)
			}
			if !strings.Contains(err.Error(), tc.errHas) {
				t.Errorf("error %q does not mention %q", err, tc.errHas)
			}
		})
	}
}

func TestNavSyncStandaloneMergeAndValidate(t *testing.T) {
	// Zero config is valid (defaults apply) and normalizes on merge.
	if err := (NavSyncConfig{}).Validate(); err != nil {
		t.Errorf("zero NavSyncConfig.Validate() = %v, want nil", err)
	}
	got, err := ParseNavSync([]byte(`{"baseRef":"develop"}`))
	if err != nil {
		t.Fatal(err)
	}
	if got != (NavSyncConfig{BaseRef: "develop", ExportDir: "."}) {
		t.Errorf("ParseNavSync = %+v", got)
	}
	if _, err := MergeNavSync(DefaultNavSync(), []byte(`{"exportDir":"../x"}`)); err == nil {
		t.Error("MergeNavSync accepted traversal exportDir")
	}
	if err := (NavSyncConfig{BaseRef: "a..b"}).Validate(); err == nil {
		t.Error("Validate accepted malformed baseRef")
	}
	if err := (NavSyncConfig{ExportDir: `C:\x`}).Validate(); err == nil {
		t.Error("Validate accepted absolute exportDir")
	}
	if err := (NavSyncConfig{DatabaseAlias: "bad alias"}).Validate(); err == nil {
		t.Error("Validate accepted malformed databaseAlias")
	}
	// Merging must not mutate the base value.
	base := DefaultNavSync()
	if _, err := MergeNavSync(base, []byte(`{"baseRef":"other"}`)); err != nil {
		t.Fatal(err)
	}
	if base != DefaultNavSync() {
		t.Errorf("MergeNavSync mutated base: %+v", base)
	}
	// A failed Parse must not poison subsequent defaults.
	if _, err := Parse([]byte(`{"navSync":{"exportDir":"../x"}}`)); err == nil {
		t.Fatal("expected error")
	}
	if Default().NavSync != DefaultNavSync() {
		t.Error("Default() changed after a failed Parse")
	}
}
