package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestGitLabAndJiraConfigMergeAndValidation(t *testing.T) {
	dir := t.TempDir()
	projectPath := filepath.Join(dir, ".prereviewcal.json")
	localPath := filepath.Join(dir, LocalFileName)

	if err := os.WriteFile(projectPath, []byte(`{
		"gitlab": {
			"baseUrl": "https://gitlab.corp.local/",
			"projectId": "/team/nav-repo/"
		},
		"jira": {
			"baseUrl": "https://jira.corp.local/"
		}
	}`), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := LoadWithLocal(projectPath)
	if err != nil {
		t.Fatalf("LoadWithLocal failed: %v", err)
	}
	if cfg.GitLab.BaseURL != "https://gitlab.corp.local" || cfg.GitLab.ProjectID != "team/nav-repo" || cfg.GitLab.Insecure {
		t.Fatalf("unexpected project GitLab config: %+v", cfg.GitLab)
	}
	if cfg.Jira.BaseURL != "https://jira.corp.local" || cfg.Jira.Insecure {
		t.Fatalf("unexpected project Jira config: %+v", cfg.Jira)
	}

	// Local override points to the local stand while preserving projectId.
	if err := os.WriteFile(localPath, []byte(`{
		"gitlab": {
			"baseUrl": "http://localhost:8080/",
			"insecure": true
		},
		"jira": {
			"baseUrl": "http://localhost:8090/"
		}
	}`), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err = LoadWithLocal(projectPath)
	if err != nil {
		t.Fatalf("LoadWithLocal with local override failed: %v", err)
	}
	if cfg.GitLab.BaseURL != "http://localhost:8080" || cfg.GitLab.ProjectID != "team/nav-repo" || !cfg.GitLab.Insecure {
		t.Fatalf("unexpected merged GitLab config: %+v", cfg.GitLab)
	}
	if cfg.Jira.BaseURL != "http://localhost:8090" || cfg.Jira.Insecure {
		t.Fatalf("unexpected merged Jira config: %+v", cfg.Jira)
	}

	for _, bad := range []string{
		`{"gitlab":{"baseUrl":"gitlab.corp.local"}}`,
		`{"gitlab":{"baseUrl":"ftp://gitlab.corp.local"}}`,
		`{"jira":{"baseUrl":"not-a-url"}}`,
	} {
		if _, err := Parse([]byte(bad)); err == nil {
			t.Fatalf("expected error for invalid config %s", bad)
		}
	}

	if err := os.WriteFile(localPath, []byte(`{"jira":{"baseUrl":"bad"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadWithLocal(projectPath); err == nil || !strings.Contains(err.Error(), LocalFileName) {
		t.Fatalf("expected local error, got %v", err)
	}
}

func TestJiraIssueKeyPatternAndInactiveStatusesMerge(t *testing.T) {
	base := JiraConfig{
		BaseURL:          "https://jira.corp.local",
		IssueKeyPattern:  `\bNAV-\d+\b`,
		InactiveStatuses: []string{"Closed"},
	}

	// Omitted fields keep base values.
	cfg, err := MergeJira(base, []byte(`{"insecure":true}`))
	if err != nil {
		t.Fatalf("MergeJira failed: %v", err)
	}
	if cfg.IssueKeyPattern != `\bNAV-\d+\b` || !reflect.DeepEqual(cfg.InactiveStatuses, []string{"Closed"}) || !cfg.Insecure {
		t.Fatalf("omitted fields must keep base values, got %+v", cfg)
	}

	// JSON null is treated as absent.
	cfg, err = MergeJira(base, []byte(`{"issueKeyPattern":null,"inactiveStatuses":null}`))
	if err != nil {
		t.Fatalf("MergeJira with nulls failed: %v", err)
	}
	if cfg.IssueKeyPattern != `\bNAV-\d+\b` || !reflect.DeepEqual(cfg.InactiveStatuses, []string{"Closed"}) {
		t.Fatalf("null fields must keep base values, got %+v", cfg)
	}

	// Empty input keeps base unchanged.
	for _, data := range []string{"", "null", "  "} {
		cfg, err = MergeJira(base, []byte(data))
		if err != nil {
			t.Fatalf("MergeJira(%q) failed: %v", data, err)
		}
		if cfg.IssueKeyPattern != base.IssueKeyPattern || !reflect.DeepEqual(cfg.InactiveStatuses, base.InactiveStatuses) {
			t.Fatalf("MergeJira(%q) must keep base, got %+v", data, cfg)
		}
	}

	// Explicit values are trimmed, and statuses are deduplicated case-insensitively.
	cfg, err = MergeJira(base, []byte(`{
		"issueKeyPattern": "  task:(\\w+-\\d+)  ",
		"inactiveStatuses": [" Closed ", "cancelled", "CLOSED", "", "   ", " Done "]
	}`))
	if err != nil {
		t.Fatalf("MergeJira with explicit values failed: %v", err)
	}
	if cfg.IssueKeyPattern != `task:(\w+-\d+)` {
		t.Fatalf("issueKeyPattern not trimmed: %q", cfg.IssueKeyPattern)
	}
	if want := []string{"Closed", "cancelled", "Done"}; !reflect.DeepEqual(cfg.InactiveStatuses, want) {
		t.Fatalf("inactiveStatuses = %#v, want %#v", cfg.InactiveStatuses, want)
	}

	// Explicit empty string and empty array reset the fields.
	cfg, err = MergeJira(base, []byte(`{"issueKeyPattern":"","inactiveStatuses":[]}`))
	if err != nil {
		t.Fatalf("MergeJira reset failed: %v", err)
	}
	if cfg.IssueKeyPattern != "" || cfg.InactiveStatuses != nil {
		t.Fatalf("explicit reset must clear fields, got %+v", cfg)
	}

	// Statuses that are all blank collapse to nil.
	cfg, err = MergeJira(JiraConfig{}, []byte(`{"inactiveStatuses":["  ",""]}`))
	if err != nil {
		t.Fatalf("MergeJira with blank statuses failed: %v", err)
	}
	if cfg.InactiveStatuses != nil {
		t.Fatalf("blank-only statuses must become nil, got %#v", cfg.InactiveStatuses)
	}
}

func TestJiraIssueKeyPatternRejectsInvalidRegexp(t *testing.T) {
	_, err := MergeJira(JiraConfig{}, []byte(`{"issueKeyPattern":"NAV-(\\d+"}`))
	if err == nil || !strings.Contains(err.Error(), "jira.issueKeyPattern") {
		t.Fatalf("expected jira.issueKeyPattern error for invalid regexp, got %v", err)
	}

	if _, err := Parse([]byte(`{"jira":{"issueKeyPattern":"[unclosed"}}`)); err == nil || !strings.Contains(err.Error(), "jira.issueKeyPattern") {
		t.Fatalf("expected Parse to reject invalid issueKeyPattern, got %v", err)
	}
}

func TestJiraNewFieldsAreOptionalForExistingConfigs(t *testing.T) {
	cfg, err := Parse([]byte(`{"jira":{"baseUrl":"https://jira.corp.local/"}}`))
	if err != nil {
		t.Fatalf("Parse of legacy jira config failed: %v", err)
	}
	if cfg.Jira.BaseURL != "https://jira.corp.local" || cfg.Jira.IssueKeyPattern != "" || cfg.Jira.InactiveStatuses != nil {
		t.Fatalf("legacy jira config must keep new fields empty, got %+v", cfg.Jira)
	}

	cfg, err = Parse([]byte(`{"jira":{"baseUrl":"https://jira.corp.local","issueKeyPattern":"  [A-Z]+-\\d+ ","inactiveStatuses":["Closed"]}}`))
	if err != nil {
		t.Fatalf("Parse with new jira fields failed: %v", err)
	}
	if cfg.Jira.IssueKeyPattern != `[A-Z]+-\d+` || !reflect.DeepEqual(cfg.Jira.InactiveStatuses, []string{"Closed"}) {
		t.Fatalf("unexpected jira fields: %+v", cfg.Jira)
	}
}
