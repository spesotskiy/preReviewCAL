package config

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// LSPConfig configures the language server behavior.
type LSPConfig struct {
	// ShowFormatDiagnostics enables publishing diagnostics produced by
	// CategoryFormat rules (CAL030-CAL034). Formatting diagnostics are hidden
	// by default; cleanup rules such as CAL035 remain visible either way.
	ShowFormatDiagnostics bool `json:"showFormatDiagnostics"`
}

// DefaultLSP returns the default language server configuration.
func DefaultLSP() LSPConfig {
	return LSPConfig{}
}

// MergeLSP merges a partial JSON lsp configuration on top of base. Omitted
// fields keep their base values; an explicit true/false overrides the base.
// An empty or JSON null payload returns base unchanged.
func MergeLSP(base LSPConfig, data []byte) (LSPConfig, error) {
	cfg := base
	if trimmed := bytes.TrimSpace(data); len(trimmed) > 0 && string(trimmed) != "null" {
		var raw struct {
			ShowFormatDiagnostics *bool `json:"showFormatDiagnostics"`
		}
		if err := json.Unmarshal(trimmed, &raw); err != nil {
			return LSPConfig{}, fmt.Errorf("parse lsp config: %w", err)
		}
		if raw.ShowFormatDiagnostics != nil {
			cfg.ShowFormatDiagnostics = *raw.ShowFormatDiagnostics
		}
	}
	return cfg, nil
}

// ParseLSP parses a standalone lsp JSON object on top of DefaultLSP().
func ParseLSP(data []byte) (LSPConfig, error) {
	return MergeLSP(DefaultLSP(), data)
}
