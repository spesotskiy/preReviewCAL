package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

// GitLabConfig configures connection settings for GitLab MR operations.
// Tokens are never stored in JSON configs; they come from environment variables
// (GITLAB_TOKEN) or CLI flags.
type GitLabConfig struct {
	// BaseURL is the GitLab server URL (for example "https://gitlab.corp.local").
	// Empty lets MR commands infer the server from git remote origin or CI vars.
	BaseURL string `json:"baseUrl,omitempty"`
	// ProjectID is the numeric project ID or URL path (for example "group/repo").
	// Empty lets MR commands infer the path from git remote origin or CI vars.
	ProjectID string `json:"projectId,omitempty"`
	// Insecure skips TLS verification for self-signed corporate certificates.
	Insecure bool `json:"insecure,omitempty"`
}

// JiraConfig configures connection settings for Jira Server / Data Center.
// The bearer token is read from JIRA_TOKEN (or CLI flag) and is never stored in JSON.
type JiraConfig struct {
	// BaseURL is the Jira server URL (for example "https://jira.corp.local").
	BaseURL string `json:"baseUrl,omitempty"`
	// Insecure skips TLS verification for self-signed corporate certificates.
	Insecure bool `json:"insecure,omitempty"`
	// IssueKeyPattern is an optional regular expression that extracts Jira issue
	// keys from commit messages. A capturing group, when present, selects the key.
	// Empty uses the built-in pattern.
	IssueKeyPattern string `json:"issueKeyPattern,omitempty"`
	// InactiveStatuses lists Jira status names treated as inactive (for example
	// "Closed" or "Cancelled") when auditing a branch. Matching is case-insensitive.
	InactiveStatuses []string `json:"inactiveStatuses,omitempty"`
}

func normalizeHTTPURL(field, raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("%s %q: %w", field, raw, err)
	}
	scheme := strings.ToLower(u.Scheme)
	if (scheme != "http" && scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("%s must be an http(s) URL with a host, got %q", field, raw)
	}
	u.Scheme = scheme
	cleaned := strings.TrimRight(u.String(), "/")
	return cleaned, nil
}

func (c GitLabConfig) normalized() (GitLabConfig, error) {
	baseURL, err := normalizeHTTPURL("gitlab.baseUrl", c.BaseURL)
	if err != nil {
		return GitLabConfig{}, err
	}
	projectID := strings.Trim(strings.TrimSpace(c.ProjectID), "/")
	return GitLabConfig{
		BaseURL:   baseURL,
		ProjectID: projectID,
		Insecure:  c.Insecure,
	}, nil
}

// normalizeStatuses trims names, drops empty entries and removes case-insensitive
// duplicates while keeping the order of first occurrence. It returns nil when nothing remains.
func normalizeStatuses(statuses []string) []string {
	var out []string
	seen := make(map[string]bool, len(statuses))
	for _, s := range statuses {
		trimmed := strings.TrimSpace(s)
		if trimmed == "" {
			continue
		}
		folded := strings.ToLower(trimmed)
		if seen[folded] {
			continue
		}
		seen[folded] = true
		out = append(out, trimmed)
	}
	return out
}

func (c JiraConfig) normalized() (JiraConfig, error) {
	baseURL, err := normalizeHTTPURL("jira.baseUrl", c.BaseURL)
	if err != nil {
		return JiraConfig{}, err
	}
	pattern := strings.TrimSpace(c.IssueKeyPattern)
	if pattern != "" {
		if _, err := regexp.Compile(pattern); err != nil {
			return JiraConfig{}, fmt.Errorf("jira.issueKeyPattern %q is not a valid regular expression: %w", pattern, err)
		}
	}
	return JiraConfig{
		BaseURL:          baseURL,
		Insecure:         c.Insecure,
		IssueKeyPattern:  pattern,
		InactiveStatuses: normalizeStatuses(c.InactiveStatuses),
	}, nil
}

// MergeGitLab merges a partial JSON gitlab object on top of base.
// Omitted fields keep their base values; an explicit empty string clears BaseURL/ProjectID.
func MergeGitLab(base GitLabConfig, data []byte) (GitLabConfig, error) {
	cfg := base
	if trimmed := bytes.TrimSpace(data); len(trimmed) > 0 && string(trimmed) != "null" {
		var raw struct {
			BaseURL   *string `json:"baseUrl"`
			ProjectID *string `json:"projectId"`
			Insecure  *bool   `json:"insecure"`
		}
		if err := json.Unmarshal(trimmed, &raw); err != nil {
			return GitLabConfig{}, fmt.Errorf("parse gitlab config: %w", err)
		}
		if raw.BaseURL != nil {
			cfg.BaseURL = *raw.BaseURL
		}
		if raw.ProjectID != nil {
			cfg.ProjectID = *raw.ProjectID
		}
		if raw.Insecure != nil {
			cfg.Insecure = *raw.Insecure
		}
	}
	return cfg.normalized()
}

// MergeJira merges a partial JSON jira object on top of base.
// Omitted fields keep their base values; an explicit empty string clears BaseURL
// or IssueKeyPattern, and an explicit empty array clears InactiveStatuses.
func MergeJira(base JiraConfig, data []byte) (JiraConfig, error) {
	cfg := base
	if trimmed := bytes.TrimSpace(data); len(trimmed) > 0 && string(trimmed) != "null" {
		var raw struct {
			BaseURL          *string   `json:"baseUrl"`
			Insecure         *bool     `json:"insecure"`
			IssueKeyPattern  *string   `json:"issueKeyPattern"`
			InactiveStatuses *[]string `json:"inactiveStatuses"`
		}
		if err := json.Unmarshal(trimmed, &raw); err != nil {
			return JiraConfig{}, fmt.Errorf("parse jira config: %w", err)
		}
		if raw.BaseURL != nil {
			cfg.BaseURL = *raw.BaseURL
		}
		if raw.Insecure != nil {
			cfg.Insecure = *raw.Insecure
		}
		if raw.IssueKeyPattern != nil {
			cfg.IssueKeyPattern = *raw.IssueKeyPattern
		}
		if raw.InactiveStatuses != nil {
			cfg.InactiveStatuses = *raw.InactiveStatuses
		}
	}
	return cfg.normalized()
}
