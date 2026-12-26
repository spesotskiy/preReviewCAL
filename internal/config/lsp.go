package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

const (
	// LSPFixScopeDiff limits bulk LSP actions (source.fixAll and whole-document
	// formatting) to units changed since didOpen or the last didSave.
	LSPFixScopeDiff = "diff"
	// LSPFixScopeFile applies bulk LSP actions to the whole file.
	LSPFixScopeFile = "file"
	// DefaultFormatGroupThreshold is the number of auto-fixable CategoryFormat
	// diagnostics of one rule in a file at which they are grouped.
	DefaultFormatGroupThreshold = 5
)

// LSPConfig configures the language server behavior.
type LSPConfig struct {
	// ShowFormatDiagnostics enables publishing diagnostics produced by
	// CategoryFormat rules (CAL030-CAL034). Formatting diagnostics are hidden
	// by default; cleanup rules such as CAL035 remain visible either way.
	ShowFormatDiagnostics bool `json:"showFormatDiagnostics"`
	// HideGetInlayHints suppresses only the primary-key labels at Record.GET calls.
	HideGetInlayHints bool `json:"hideGetInlayHints,omitempty"`
	// FixScope selects the scope of source.fixAll and whole-document
	// formatting: "diff" (default when empty) or "file".
	FixScope string `json:"fixScope,omitempty"`
	// FormatOnType enables textDocument/onTypeFormatting edits when true or nil
	// (default enabled). Set explicitly to false in .prereviewcal.json to disable.
	FormatOnType *bool `json:"formatOnType,omitempty"`
	// FormatGroupThreshold groups auto-fixable CategoryFormat diagnostics of one
	// rule in a file into a single diagnostic with relatedInformation once there
	// are at least this many of them. nil means DefaultFormatGroupThreshold (5);
	// 0 disables grouping.
	FormatGroupThreshold *int `json:"formatGroupThreshold,omitempty"`
}

// DefaultLSP returns the default language server configuration.
func DefaultLSP() LSPConfig {
	return LSPConfig{}
}

// EffectiveFormatOnType reports whether textDocument/onTypeFormatting is enabled.
// It defaults to true when FormatOnType is omitted (nil).
func (c LSPConfig) EffectiveFormatOnType() bool {
	if c.FormatOnType == nil {
		return true
	}
	return *c.FormatOnType
}

// EffectiveFixScope returns the normalized bulk-action scope: "file" when
// explicitly configured, otherwise "diff" (the default).
func (c LSPConfig) EffectiveFixScope() string {
	if strings.EqualFold(strings.TrimSpace(c.FixScope), LSPFixScopeFile) {
		return LSPFixScopeFile
	}
	return LSPFixScopeDiff
}

// EffectiveFormatGroupThreshold returns the grouping threshold: the default (5)
// when unset, 0 when grouping is disabled, otherwise the configured value.
func (c LSPConfig) EffectiveFormatGroupThreshold() int {
	if c.FormatGroupThreshold == nil {
		return DefaultFormatGroupThreshold
	}
	if *c.FormatGroupThreshold <= 0 {
		return 0
	}
	return *c.FormatGroupThreshold
}

// MergeLSP merges a partial JSON lsp configuration on top of base. Omitted
// fields keep their base values; an explicit true/false overrides the base.
// An empty or JSON null payload returns base unchanged.
func MergeLSP(base LSPConfig, data []byte) (LSPConfig, error) {
	cfg := base
	if base.FormatOnType != nil {
		v := *base.FormatOnType
		cfg.FormatOnType = &v
	}
	if base.FormatGroupThreshold != nil {
		v := *base.FormatGroupThreshold
		cfg.FormatGroupThreshold = &v
	}
	if trimmed := bytes.TrimSpace(data); len(trimmed) > 0 && string(trimmed) != "null" {
		var raw struct {
			ShowFormatDiagnostics *bool   `json:"showFormatDiagnostics"`
			HideGetInlayHints     *bool   `json:"hideGetInlayHints"`
			FixScope              *string `json:"fixScope"`
			FormatOnType          *bool   `json:"formatOnType"`
			FormatGroupThreshold  *int    `json:"formatGroupThreshold"`
		}
		if err := json.Unmarshal(trimmed, &raw); err != nil {
			return LSPConfig{}, fmt.Errorf("parse lsp config: %w", err)
		}
		if raw.ShowFormatDiagnostics != nil {
			cfg.ShowFormatDiagnostics = *raw.ShowFormatDiagnostics
		}
		if raw.HideGetInlayHints != nil {
			cfg.HideGetInlayHints = *raw.HideGetInlayHints
		}
		if raw.FormatOnType != nil {
			v := *raw.FormatOnType
			cfg.FormatOnType = &v
		}
		if raw.FixScope != nil {
			scope := strings.ToLower(strings.TrimSpace(*raw.FixScope))
			switch scope {
			case "":
				cfg.FixScope = ""
			case LSPFixScopeDiff, LSPFixScopeFile:
				cfg.FixScope = scope
			default:
				return LSPConfig{}, fmt.Errorf("lsp.fixScope must be %q or %q, got %q", LSPFixScopeDiff, LSPFixScopeFile, *raw.FixScope)
			}
		}
		if raw.FormatGroupThreshold != nil {
			if *raw.FormatGroupThreshold < 0 {
				return LSPConfig{}, fmt.Errorf("lsp.formatGroupThreshold must be >= 0, got %d", *raw.FormatGroupThreshold)
			}
			v := *raw.FormatGroupThreshold
			cfg.FormatGroupThreshold = &v
		}
	}
	return cfg, nil
}

// ParseLSP parses a standalone lsp JSON object on top of DefaultLSP().
func ParseLSP(data []byte) (LSPConfig, error) {
	return MergeLSP(DefaultLSP(), data)
}
