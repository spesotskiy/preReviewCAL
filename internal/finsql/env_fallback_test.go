package finsql

import (
	"path/filepath"
	"strings"
	"testing"

	"ripside/internal/config"
)

func TestResolveFinsqlPathEnvFallbackAndPrecedence(t *testing.T) {
	t.Setenv("RIPSIDE_FINSQL", "")
	t.Setenv("PREREVIEWCAL_FINSQL", "")

	if _, err := NewRunner(config.DefaultFinsql()).resolveFinsqlPath(); err == nil || !strings.Contains(err.Error(), "RIPSIDE_FINSQL") {
		t.Fatalf("missing finsql path error = %v, want mention of RIPSIDE_FINSQL", err)
	}

	cfg := config.DefaultFinsql()
	cfg.Path = `C:\config\finsql.exe`
	runner := NewRunner(cfg)

	// Configured path wins when no environment override is set.
	if got, err := runner.resolveFinsqlPath(); err != nil || got != cfg.Path {
		t.Fatalf("resolveFinsqlPath configured = %q, %v; want %q", got, err, cfg.Path)
	}

	// Legacy env overrides config and is used as a fallback.
	t.Setenv("PREREVIEWCAL_FINSQL", `C:\legacy\finsql.exe`)
	if got, err := runner.resolveFinsqlPath(); err != nil || got != `C:\legacy\finsql.exe` {
		t.Fatalf("resolveFinsqlPath legacy env = %q, %v; want legacy path", got, err)
	}

	// Primary env takes precedence over legacy.
	t.Setenv("RIPSIDE_FINSQL", `C:\primary\finsql.exe`)
	if got, err := runner.resolveFinsqlPath(); err != nil || got != `C:\primary\finsql.exe` {
		t.Fatalf("resolveFinsqlPath primary env = %q, %v; want primary path", got, err)
	}
}

func TestNewRunnerDefaultResultDir(t *testing.T) {
	runner := NewRunner(config.DefaultFinsql())
	want := filepath.Join(config.RuntimeDirName, "compile")
	if runner.resultDir != want {
		t.Fatalf("default resultDir = %q, want %q", runner.resultDir, want)
	}
}

func TestNewScratchDirUsesRipSidePrefix(t *testing.T) {
	dir, cleanup, err := newScratchDir()
	if err != nil {
		t.Fatalf("newScratchDir: %v", err)
	}
	defer cleanup()
	if base := filepath.Base(dir); !strings.HasPrefix(base, "ripside-finsql-") {
		t.Fatalf("scratch dir base = %q, want ripside-finsql-* prefix", base)
	}
}
