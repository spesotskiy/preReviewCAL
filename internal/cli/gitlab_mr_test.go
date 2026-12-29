package cli

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestGitLabMRCLIDryRunAndCreate(t *testing.T) {
	repo := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test",
			"GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test",
			"GIT_COMMITTER_EMAIL=test@example.com",
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, out)
		}
	}

	runGit("init", "-b", "master")
	runGit("remote", "add", "origin", "http://localhost:8080/team/nav.git")

	jiraSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/rest/api/2/issue/NAV-45678" && r.Header.Get("Authorization") == "Bearer test-jira-token" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"key":"NAV-45678","fields":{"summary":"Проверка лимита"}}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer jiraSrv.Close()

	var receivedTitle, receivedDesc string
	glSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.EscapedPath() == "/api/v4/projects/team%2Fnav/merge_requests" {
			var body struct {
				Title       string `json:"title"`
				Description string `json:"description"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			receivedTitle = body.Title
			receivedDesc = body.Description
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"iid":42,"title":"` + body.Title + `","web_url":"http://localhost:8080/team/nav/-/merge_requests/42"}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer glSrv.Close()

	if err := os.WriteFile(filepath.Join(repo, ".prereviewcal.json"), []byte(`{
		"language": "rus",
		"gitlab": { "baseUrl": "`+glSrv.URL+`" },
		"jira": { "baseUrl": "`+jiraSrv.URL+`" }
	}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".prereviewcal.local.json"), []byte(`{
		"navSync": { "databaseAlias": "NAV_DEV" }
	}`), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit("add", ".prereviewcal.json")
	runGit("commit", "-m", "base")

	runGit("checkout", "-b", "feature/NAV-45678")
	cu := `OBJECT Codeunit 50100 Credit Helper
{
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE Check@1();
    BEGIN
    END;

    BEGIN
    END.
  }
}
`
	if err := os.WriteFile(filepath.Join(repo, "c50100 - Credit Helper.txt"), []byte(cu), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", "c50100 - Credit Helper.txt")
	runGit("commit", "-m", "add codeunit")

	t.Setenv("JIRA_TOKEN", "test-jira-token")
	t.Setenv("PREREVIEWCAL_GITLAB_TOKEN", "test-gl-token")

	// 1. Dry-run preview
	var stdout, stderr bytes.Buffer
	code := Run([]string{"gitlab-mr", "--repo", repo, "--dry-run"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("dry-run exited %d: %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "Title:   [NAV_DEV] NAV-45678 : Проверка лимита") {
		t.Fatalf("unexpected dry-run stdout:\n%s", stdout.String())
	}
	if !strings.Contains(stdout.String(), "`Check` _(публичный интерфейс)_") {
		t.Fatalf("missing public interface marker in stdout:\n%s", stdout.String())
	}

	// 2. Create MR via API
	stdout.Reset()
	stderr.Reset()
	code = Run([]string{"gitlab-mr", "--repo", repo}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("create exited %d: %s", code, stderr.String())
	}
	if receivedTitle != "[NAV_DEV] NAV-45678 : Проверка лимита" {
		t.Fatalf("unexpected created title: %q", receivedTitle)
	}
	if !strings.Contains(receivedDesc, "Codeunit 50100 `Credit Helper`") {
		t.Fatalf("unexpected created desc:\n%s", receivedDesc)
	}
	if !strings.Contains(stdout.String(), "Created MR !42") {
		t.Fatalf("unexpected stdout:\n%s", stdout.String())
	}
}
