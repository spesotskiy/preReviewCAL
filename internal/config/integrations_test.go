package config

import (
	"os"
	"path/filepath"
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
