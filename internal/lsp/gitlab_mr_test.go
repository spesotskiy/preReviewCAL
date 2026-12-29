package lsp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"prereviewcal/internal/gitlab"
)

func TestLSPGitLabMRPreviewAndCreate(t *testing.T) {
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

	jiraSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/rest/api/2/issue/NAV-777" && r.Header.Get("Authorization") == "Bearer jira-tok" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"key":"NAV-777","fields":{"summary":"Новый отчёт по продажам"}}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer jiraSrv.Close()

	var createdDesc, createdTitle string
	glSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.EscapedPath() == "/api/v4/projects/corp%2Fnav/merge_requests" {
			var body struct {
				Title       string `json:"title"`
				Description string `json:"description"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			createdTitle = body.Title
			createdDesc = body.Description
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"iid":99,"title":"` + body.Title + `","web_url":"http://localhost:8080/corp/nav/-/merge_requests/99"}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer glSrv.Close()

	runGit("init", "-b", "master")
	runGit("remote", "add", "origin", "http://localhost:8080/corp/nav.git")
	if err := os.WriteFile(filepath.Join(repo, ".prereviewcal.json"), []byte(`{
		"language": "rus",
		"gitlab": {"baseUrl": "`+glSrv.URL+`"},
		"jira": {"baseUrl": "`+jiraSrv.URL+`"}
	}`), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit("add", ".prereviewcal.json")
	runGit("commit", "-m", "init")

	runGit("checkout", "-b", "feature/NAV-777")
	cu := `OBJECT Codeunit 50200 Sales Report Helper
{
  PROPERTIES {}
  CODE
  {
    PROCEDURE Build@1();
    BEGIN
    END;
    BEGIN
    END.
  }
}
`
	if err := os.WriteFile(filepath.Join(repo, "c50200 - Sales Report Helper.txt"), []byte(cu), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", ".")
	runGit("commit", "-m", "add helper")

	t.Setenv("JIRA_TOKEN", "jira-tok")
	t.Setenv("PREREVIEWCAL_GITLAB_TOKEN", "gl-tok")

	srv := NewServer(nil, nil)
	srv.workspaceRoot = repo
	srv.workspaceFolders = []string{repo}

	rawPreview, err := srv.handleGitLabMRPreview(context.Background(), json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("handleGitLabMRPreview failed: %v", err)
	}
	prep, ok := rawPreview.(*gitlab.PreparedMR)
	if !ok {
		t.Fatalf("unexpected preview type: %T", rawPreview)
	}
	if prep.Title != "NAV-777 : Новый отчёт по продажам" {
		t.Fatalf("unexpected preview title: %q", prep.Title)
	}
	if !strings.Contains(prep.Description, "Codeunit 50200 `Sales Report Helper`") {
		t.Fatalf("unexpected preview description:\n%s", prep.Description)
	}

	createParams, _ := json.Marshal(GitLabMRCreateParams{
		Title:       prep.Title,
		Description: prep.Description + "\nCustom note.\n",
	})
	rawCreate, err := srv.handleGitLabMRCreate(context.Background(), createParams)
	if err != nil {
		t.Fatalf("handleGitLabMRCreate failed: %v", err)
	}
	res, ok := rawCreate.(GitLabMRCreateResult)
	if !ok || res.IID != 99 || res.Updated {
		t.Fatalf("unexpected create result: %#v", rawCreate)
	}
	if createdTitle != prep.Title || !strings.Contains(createdDesc, "Custom note.") {
		t.Fatalf("edited description not sent to GitLab: title=%q desc=%q", createdTitle, createdDesc)
	}
}
