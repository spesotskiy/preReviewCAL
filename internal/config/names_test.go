package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFindProjectConfigInDirPrecedenceAndFallback(t *testing.T) {
	emptyDir := t.TempDir()
	if got, ok := FindProjectConfigInDir(emptyDir); ok || got != "" {
		t.Fatalf("empty dir = (%q, %v), want (\"\", false)", got, ok)
	}

	// Legacy-only directory falls back to .prereviewcal.json.
	legacyDir := t.TempDir()
	legacyPath := filepath.Join(legacyDir, LegacyProjectFileName)
	if err := os.WriteFile(legacyPath, []byte(`{}`), 0644); err != nil {
		t.Fatal(err)
	}
	if got, ok := FindProjectConfigInDir(legacyDir); !ok || got != legacyPath {
		t.Fatalf("legacy dir = (%q, %v), want (%q, true)", got, ok, legacyPath)
	}

	// When both exist, .ripside.json takes precedence.
	bothDir := t.TempDir()
	bothPrimary := filepath.Join(bothDir, ProjectFileName)
	bothLegacy := filepath.Join(bothDir, LegacyProjectFileName)
	if err := os.WriteFile(bothLegacy, []byte(`{}`), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bothPrimary, []byte(`{}`), 0644); err != nil {
		t.Fatal(err)
	}
	if got, ok := FindProjectConfigInDir(bothDir); !ok || got != bothPrimary {
		t.Fatalf("both dir = (%q, %v), want (%q, true)", got, ok, bothPrimary)
	}

	// Directory with the same name as config file must not match.
	subDir := t.TempDir()
	if err := os.Mkdir(filepath.Join(subDir, ProjectFileName), 0755); err != nil {
		t.Fatal(err)
	}
	if got, ok := FindProjectConfigInDir(subDir); ok || got != "" {
		t.Fatalf("directory named %s = (%q, %v), want (\"\", false)", ProjectFileName, got, ok)
	}
}

func TestWithLocalFallbackAndPrecedence(t *testing.T) {
	// Legacy-only local file is loaded as fallback.
	legacyDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(legacyDir, LegacyLocalFileName), []byte(`{"finsql":{"database":"LEGACY_DB"}}`), 0644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Default().WithLocal(legacyDir)
	if err != nil {
		t.Fatalf("WithLocal(legacy) error: %v", err)
	}
	if cfg.Finsql.Database != "LEGACY_DB" {
		t.Fatalf("WithLocal(legacy) database = %q, want LEGACY_DB", cfg.Finsql.Database)
	}

	// When both exist, .ripside.local.json wins.
	bothDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(bothDir, LegacyLocalFileName), []byte(`{"finsql":{"database":"LEGACY_DB"}}`), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bothDir, LocalFileName), []byte(`{"finsql":{"database":"RIPSIDE_DB"}}`), 0644); err != nil {
		t.Fatal(err)
	}
	cfg, err = Default().WithLocal(bothDir)
	if err != nil {
		t.Fatalf("WithLocal(both) error: %v", err)
	}
	if cfg.Finsql.Database != "RIPSIDE_DB" {
		t.Fatalf("WithLocal(both) database = %q, want RIPSIDE_DB", cfg.Finsql.Database)
	}

	// Invalid primary local file must fail instead of falling back to legacy.
	invalidDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(invalidDir, LegacyLocalFileName), []byte(`{"finsql":{"database":"LEGACY_DB"}}`), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(invalidDir, LocalFileName), []byte(`{invalid`), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := Default().WithLocal(invalidDir); err == nil {
		t.Fatalf("WithLocal(invalid primary) unexpectedly succeeded")
	}
}

func TestPasswordFromEnvFallbackAndPrecedence(t *testing.T) {
	t.Setenv(FinsqlPasswordEnv, "")
	t.Setenv(LegacyFinsqlPasswordEnv, "legacy-secret")
	if got := (FinsqlConfig{}).PasswordFromEnv(); got != "legacy-secret" {
		t.Fatalf("PasswordFromEnv(legacy) = %q, want legacy-secret", got)
	}

	t.Setenv(FinsqlPasswordEnv, "primary-secret")
	if got := (FinsqlConfig{}).PasswordFromEnv(); got != "primary-secret" {
		t.Fatalf("PasswordFromEnv(primary) = %q, want primary-secret", got)
	}
}

func TestIsObjectFileExcludesBothConfigFiles(t *testing.T) {
	fn := FileNamingConfig{Template: "{prefix}{id}.json"}
	if fn.IsObjectFile(".ripside.json") {
		t.Fatal("IsObjectFile(.ripside.json) = true, want false")
	}
	if fn.IsObjectFile(".prereviewcal.json") {
		t.Fatal("IsObjectFile(.prereviewcal.json) = true, want false")
	}
	if !fn.IsObjectFile("c50000.json") {
		t.Fatal("IsObjectFile(c50000.json) = false, want true")
	}
}
