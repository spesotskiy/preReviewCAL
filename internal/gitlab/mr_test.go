package gitlab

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

	"prereviewcal/internal/config"
)

func TestParseRemoteURL(t *testing.T) {
	cases := []struct {
		raw     string
		wantURL string
		wantPrj string
		wantOK  bool
	}{
		{"http://localhost:8080/root/nav-demo.git", "http://localhost:8080", "root/nav-demo", true},
		{"https://gitlab.corp.local/erp/nav/objects.git", "https://gitlab.corp.local", "erp/nav/objects", true},
		{"https://oauth2:secret@gitlab.corp.local/erp/nav.git", "https://gitlab.corp.local", "erp/nav", true},
		{"git@gitlab.corp.local:erp/nav/objects.git", "https://gitlab.corp.local", "erp/nav/objects", true},
		{"ssh://git@gitlab.corp.local:2222/erp/nav.git", "https://gitlab.corp.local", "erp/nav", true},
		{"not-a-remote", "", "", false},
	}
	for _, tc := range cases {
		u, p, ok := ParseRemoteURL(tc.raw)
		if ok != tc.wantOK || u != tc.wantURL || p != tc.wantPrj {
			t.Errorf("ParseRemoteURL(%q) = (%q, %q, %v), want (%q, %q, %v)",
				tc.raw, u, p, ok, tc.wantURL, tc.wantPrj, tc.wantOK)
		}
	}
}

func TestPrepareAndPublishMRWorkflow(t *testing.T) {
	repo := t.TempDir()
	run := func(args ...string) {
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

	run("init", "-b", "master")
	run("remote", "add", "origin", "http://localhost:8080/team/nav-demo.git")

	baseObj := `OBJECT Codeunit 50000 Demo Mgt.
{
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE OldProc@1();
    BEGIN
    END;

    BEGIN
    END.
  }
}
`
	if err := os.WriteFile(filepath.Join(repo, "c50000 - Demo Mgt..txt"), []byte(baseObj), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", ".")
	run("commit", "-m", "initial")

	run("checkout", "-b", "feature/NAV-45678")
	updatedObj := `OBJECT Codeunit 50000 Demo Mgt.
{
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE OldProc@1(Flag@1000 : Boolean);
    BEGIN
    END;

    PROCEDURE NewPublic@2();
    BEGIN
    END;

    BEGIN
    END.
  }
}
`
	if err := os.WriteFile(filepath.Join(repo, "c50000 - Demo Mgt..txt"), []byte(updatedObj), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", ".")
	run("commit", "-m", "NAV-45678 changes")

	jiraSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer jira-secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Path == "/rest/api/2/issue/NAV-45678" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"key":"NAV-45678","fields":{"summary":"Доработка кредитного контроля"}}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer jiraSrv.Close()

	var createdPayload CreateMergeRequestRequest
	var updatedPayload UpdateMergeRequestRequest
	created := false
	glSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("PRIVATE-TOKEN") != "gl-secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		p := r.URL.EscapedPath()
		switch {
		case r.Method == http.MethodPost && p == "/api/v4/projects/team%2Fnav-demo/merge_requests":
			if err := json.NewDecoder(r.Body).Decode(&createdPayload); err != nil {
				t.Errorf("decode create payload: %v", err)
			}
			created = true
			_ = json.NewEncoder(w).Encode(MergeRequest{
				IID:          17,
				Title:        createdPayload.Title,
				SourceBranch: createdPayload.SourceBranch,
				TargetBranch: createdPayload.TargetBranch,
				WebURL:       "http://localhost:8080/team/nav-demo/-/merge_requests/17",
			})
		case r.Method == http.MethodGet && p == "/api/v4/projects/team%2Fnav-demo/merge_requests":
			if created {
				_ = json.NewEncoder(w).Encode([]MergeRequest{{IID: 17, SourceBranch: "feature/NAV-45678", TargetBranch: "master"}})
			} else {
				_ = json.NewEncoder(w).Encode([]MergeRequest{})
			}
		case r.Method == http.MethodPut && p == "/api/v4/projects/team%2Fnav-demo/merge_requests/17":
			if err := json.NewDecoder(r.Body).Decode(&updatedPayload); err != nil {
				t.Errorf("decode update payload: %v", err)
			}
			_ = json.NewEncoder(w).Encode(MergeRequest{
				IID:          17,
				Title:        updatedPayload.Title,
				SourceBranch: "feature/NAV-45678",
				TargetBranch: "master",
				WebURL:       "http://localhost:8080/team/nav-demo/-/merge_requests/17",
			})
		default:
			t.Errorf("unexpected GitLab request: %s %s", r.Method, r.URL.String())
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer glSrv.Close()

	cfg := config.Default()
	cfg.NavSync.DatabaseAlias = "NAV_PROD"
	cfg.Jira.BaseURL = jiraSrv.URL

	params := PrepareMRParams{
		RepoDir:          repo,
		Config:           cfg,
		GitLabURL:        glSrv.URL,
		GitLabToken:      "gl-secret",
		JiraToken:        "jira-secret",
		GitLabHTTPClient: glSrv.Client(),
		JiraHTTPClient:   jiraSrv.Client(),
	}
	prep, err := PrepareMR(context.Background(), params)
	if err != nil {
		t.Fatalf("PrepareMR failed: %v", err)
	}
	if prep.Title != "[NAV_PROD] NAV-45678 : Доработка кредитного контроля" {
		t.Fatalf("unexpected title: %q", prep.Title)
	}
	if prep.TargetBranch != "master" || prep.SourceBranch != "feature/NAV-45678" {
		t.Fatalf("unexpected branches: %s -> %s", prep.SourceBranch, prep.TargetBranch)
	}
	if prep.ProjectID != "team/nav-demo" {
		t.Fatalf("expected inferred projectId team/nav-demo, got %q", prep.ProjectID)
	}
	if !strings.Contains(prep.Description, "`NewPublic` _(публичный интерфейс)_") ||
		!strings.Contains(prep.Description, "`OldProc` _(изменена публичная сигнатура)_") {
		t.Fatalf("unexpected description:\n%s", prep.Description)
	}

	res, err := PublishMR(context.Background(), params, prep, PublishMROptions{})
	if err != nil {
		t.Fatalf("PublishMR create failed: %v", err)
	}
	if res.Updated || res.MR.IID != 17 || createdPayload.Title != prep.Title {
		t.Fatalf("unexpected create result: %+v payload=%+v", res, createdPayload)
	}

	res2, err := PublishMR(context.Background(), params, prep, PublishMROptions{
		UpdateExisting: true,
		Draft:          true,
	})
	if err != nil {
		t.Fatalf("PublishMR update failed: %v", err)
	}
	if !res2.Updated || !strings.HasPrefix(updatedPayload.Title, "Draft: [NAV_PROD]") {
		t.Fatalf("unexpected update result: %+v payload=%+v", res2, updatedPayload)
	}
}
