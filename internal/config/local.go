package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// LoadWithLocal reads the optional developer settings beside the selected
// project. Never search ancestors separately for a database connection.
// On a local error, return the unmodified project alongside the error so the
// editor can keep analyzing files without enabling any NAV operations.
func LoadWithLocal(projectPath string) (*Config, error) {
	cfg, err := Load(projectPath)
	if err != nil {
		return nil, err
	}
	return cfg.WithLocal(filepath.Dir(projectPath))
}

// WithLocal applies developer settings last, after any editor overrides.
// It reads .ripside.local.json first and falls back to .prereviewcal.local.json
// when the primary file does not exist. On failure the original settings are
// returned without partial changes.
func (cfg *Config) WithLocal(dir string) (*Config, error) {
	path := filepath.Join(dir, LocalFileName)
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		legacyPath := filepath.Join(dir, LegacyLocalFileName)
		data, err = os.ReadFile(legacyPath)
		if os.IsNotExist(err) {
			return cfg, nil
		}
		if err != nil {
			return cfg, err
		}
		path = legacyPath
	} else if err != nil {
		return cfg, err
	}
	merged := *cfg
	if err := merged.applyLocal(data); err != nil {
		return cfg, fmt.Errorf("%s: %w", path, err)
	}
	return &merged, nil
}

// Keep this allowlist independent of project rules and review policy.
func (c *Config) applyLocal(data []byte) error {
	var raw struct {
		Finsql  json.RawMessage `json:"finsql"`
		NavSync json.RawMessage `json:"navSync"`
		LSP     json.RawMessage `json:"lsp"`
		GitLab  json.RawMessage `json:"gitlab"`
		Jira    json.RawMessage `json:"jira"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	var err error
	if c.Finsql, err = ParseFinsql(raw.Finsql); err != nil {
		return err
	}
	if c.NavSync, err = MergeNavSync(c.NavSync, raw.NavSync); err != nil {
		return err
	}
	if c.LSP, err = MergeLSP(c.LSP, raw.LSP); err != nil {
		return err
	}
	if c.GitLab, err = MergeGitLab(c.GitLab, raw.GitLab); err != nil {
		return err
	}
	c.Jira, err = MergeJira(c.Jira, raw.Jira)
	return err
}
