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

	"prereviewcal/internal/testaudit"
)

func runGitForAuditTest(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Dev One",
		"GIT_AUTHOR_EMAIL=dev1@example.com",
		"GIT_COMMITTER_NAME=Dev One",
		"GIT_COMMITTER_EMAIL=dev1@example.com",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func writeAuditFile(t *testing.T, dir, rel, content string) {
	t.Helper()
	full := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func newTestAuditJiraServer(t *testing.T, token string, issues map[string]struct {
	summary string
	status  string
}) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"errorMessages":["Unauthorized"]}`))
			return
		}
		if r.Method == http.MethodPost && r.URL.Path == "/rest/api/2/search" {
			var req struct {
				JQL string `json:"jql"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			// Simulate strict Jira returning 400 when a missing key is present,
			// exercising automatic per-issue fallback in the CLI flow.
			if strings.Contains(req.JQL, "NAV-99999") {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"errorMessages":["An issue with key 'NAV-99999' does not exist"]}`))
				return
			}
			var found []map[string]any
			for k, item := range issues {
				if strings.Contains(req.JQL, k) {
					found = append(found, map[string]any{
						"key": k,
						"fields": map[string]any{
							"summary": item.summary,
							"status":  map[string]any{"name": item.status},
						},
					})
				}
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"startAt":    0,
				"maxResults": 100,
				"total":      len(found),
				"issues":     found,
			})
			return
		}
		if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/rest/api/2/issue/") {
			key := strings.TrimPrefix(r.URL.Path, "/rest/api/2/issue/")
			item, ok := issues[key]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"errorMessages":["Not Found"]}`))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"key": key,
				"fields": map[string]any{
					"summary": item.summary,
					"status":  map[string]any{"name": item.status},
				},
			})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
}

func setupFiveBucketRepo(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	runGitForAuditTest(t, repo, "init", "-b", "master")
	writeAuditFile(t, repo, "objects/behind.txt", "v1\n")
	writeAuditFile(t, repo, "objects/reset.txt", "base\n")
	writeAuditFile(t, repo, "objects/active.txt", "base\n")
	writeAuditFile(t, repo, "objects/mixed.txt", "base\n")
	writeAuditFile(t, repo, "objects/unknown.txt", "base\n")
	runGitForAuditTest(t, repo, "add", ".")
	runGitForAuditTest(t, repo, "commit", "-m", "initial")

	runGitForAuditTest(t, repo, "checkout", "-b", "TEST")

	// reset.txt: first a dirty commit without Jira key, then exact reset to master,
	// then a closed task NAV-100 -> must classify as safe_to_reset (not unknown!).
	writeAuditFile(t, repo, "objects/reset.txt", "dirty hack\n")
	runGitForAuditTest(t, repo, "add", "objects/reset.txt")
	runGitForAuditTest(t, repo, "commit", "-m", "quick temp fix without key")

	writeAuditFile(t, repo, "objects/reset.txt", "base\n")
	runGitForAuditTest(t, repo, "add", "objects/reset.txt")
	runGitForAuditTest(t, repo, "commit", "-m", "restore reset.txt to master")

	writeAuditFile(t, repo, "objects/reset.txt", "nav-100 change\n")
	runGitForAuditTest(t, repo, "add", "objects/reset.txt")
	runGitForAuditTest(t, repo, "commit", "-m", "NAV-100: closed change with UTF-8 note")

	// active.txt: active task NAV-200
	writeAuditFile(t, repo, "objects/active.txt", "nav-200 change\n")
	runGitForAuditTest(t, repo, "add", "objects/active.txt")
	runGitForAuditTest(t, repo, "commit", "-m", "NAV-200: active feature")

	// mixed.txt: closed NAV-100 + active NAV-200
	writeAuditFile(t, repo, "objects/mixed.txt", "step1\n")
	runGitForAuditTest(t, repo, "add", "objects/mixed.txt")
	runGitForAuditTest(t, repo, "commit", "-m", "NAV-100: part 1")
	writeAuditFile(t, repo, "objects/mixed.txt", "step2\n")
	runGitForAuditTest(t, repo, "add", "objects/mixed.txt")
	runGitForAuditTest(t, repo, "commit", "-m", "NAV-200: part 2")

	// unknown.txt: missing Jira key NAV-99999
	writeAuditFile(t, repo, "objects/unknown.txt", "typo change\n")
	runGitForAuditTest(t, repo, "add", "objects/unknown.txt")
	runGitForAuditTest(t, repo, "commit", "-m", "NAV-99999: typo issue")

	// Update behind.txt only on master
	runGitForAuditTest(t, repo, "checkout", "master")
	writeAuditFile(t, repo, "objects/behind.txt", "v2 from master\n")
	runGitForAuditTest(t, repo, "add", "objects/behind.txt")
	runGitForAuditTest(t, repo, "commit", "-m", "master update")

	runGitForAuditTest(t, repo, "checkout", "TEST")
	return repo
}

func TestRunTestAudit_EndToEndFiveBucketsAndIssueFilter(t *testing.T) {
	repo := setupFiveBucketRepo(t)
	srv := newTestAuditJiraServer(t, "secret-token", map[string]struct {
		summary string
		status  string
	}{
		"NAV-100": {summary: "Closed task", status: "Closed"},
		"NAV-200": {summary: "Active task", status: "In Progress"},
	})
	defer srv.Close()

	// Write jira config into .prereviewcal.local.json so CLI picks it up automatically.
	writeAuditFile(t, repo, ".prereviewcal.local.json", `{"jira":{"baseUrl":"`+srv.URL+`"}}`)
	t.Setenv("JIRA_TOKEN", "secret-token")
	t.Setenv("JIRA_URL", "")

	var stdout, stderr bytes.Buffer
	code := Run([]string{
		"test-audit",
		"--repo", repo,
		"--master", "master",
		"--test", "TEST",
		"--format", "json",
		"objects",
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d; stderr=%s", code, stderr.String())
	}

	var rep testaudit.Report
	if err := json.Unmarshal(stdout.Bytes(), &rep); err != nil {
		t.Fatalf("unmarshal report JSON: %v\nraw:\n%s", err, stdout.String())
	}
	if rep.TotalFiles != 5 {
		t.Fatalf("expected 5 files, got %d", rep.TotalFiles)
	}
	if rep.Counts.BehindMaster != 1 || rep.Counts.SafeToReset != 1 || rep.Counts.InProgress != 1 || rep.Counts.Mixed != 1 || rep.Counts.Unknown != 1 {
		t.Fatalf("unexpected bucket counts: %+v", rep.Counts)
	}

	byPath := make(map[string]testaudit.FileReport, len(rep.Files))
	for _, f := range rep.Files {
		byPath[f.Path] = f
	}
	if byPath["objects/behind.txt"].Bucket != testaudit.BucketBehindMaster {
		t.Fatalf("behind.txt: got %s", byPath["objects/behind.txt"].Bucket)
	}
	if byPath["objects/reset.txt"].Bucket != testaudit.BucketSafeToReset {
		t.Fatalf("reset.txt: expected safe_to_reset (UTF-8 ignored & blob reset boundary honored), got %+v", byPath["objects/reset.txt"])
	}
	if byPath["objects/reset.txt"].MatchedMasterCommit == "" {
		t.Fatalf("reset.txt: expected non-empty MatchedMasterCommit")
	}
	if byPath["objects/active.txt"].Bucket != testaudit.BucketInProgress {
		t.Fatalf("active.txt: got %s", byPath["objects/active.txt"].Bucket)
	}
	if byPath["objects/mixed.txt"].Bucket != testaudit.BucketMixed {
		t.Fatalf("mixed.txt: got %s", byPath["objects/mixed.txt"].Bucket)
	}
	if byPath["objects/unknown.txt"].Bucket != testaudit.BucketUnknown {
		t.Fatalf("unknown.txt: got %s", byPath["objects/unknown.txt"].Bucket)
	}

	// Test --issue filter + --output + --format markdown
	outFile := filepath.Join(t.TempDir(), "audit.md")
	stdout.Reset()
	stderr.Reset()
	code = Run([]string{
		"test-audit",
		"--repo", repo,
		"--master", "master",
		"--test", "TEST",
		"--issue", "nav-100",
		"--format", "markdown",
		"--output", outFile,
		"objects",
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("expected exit 0 for issue filter, got %d; stderr=%s", code, stderr.String())
	}
	mdBytes, err := os.ReadFile(outFile)
	if err != nil {
		t.Fatalf("read output file: %v", err)
	}
	md := string(mdBytes)
	if !strings.Contains(md, "objects/reset.txt") || !strings.Contains(md, "objects/mixed.txt") {
		t.Fatalf("expected reset.txt and mixed.txt in NAV-100 report:\n%s", md)
	}
	if strings.Contains(md, "objects/active.txt") || strings.Contains(md, "objects/behind.txt") {
		t.Fatalf("unexpected unrelated files in NAV-100 report:\n%s", md)
	}
}

func TestRunTestAudit_OfflineWhenNoJiraKeysFound(t *testing.T) {
	repo := t.TempDir()
	runGitForAuditTest(t, repo, "init", "-b", "master")
	writeAuditFile(t, repo, "a.txt", "v1\n")
	runGitForAuditTest(t, repo, "add", ".")
	runGitForAuditTest(t, repo, "commit", "-m", "initial")
	runGitForAuditTest(t, repo, "checkout", "-b", "TEST")
	runGitForAuditTest(t, repo, "checkout", "master")
	writeAuditFile(t, repo, "a.txt", "v2\n")
	runGitForAuditTest(t, repo, "add", ".")
	runGitForAuditTest(t, repo, "commit", "-m", "master advance")
	runGitForAuditTest(t, repo, "checkout", "TEST")

	t.Setenv("JIRA_TOKEN", "")
	t.Setenv("JIRA_URL", "")

	var stdout, stderr bytes.Buffer
	code := Run([]string{
		"test-audit",
		"--repo", repo,
		"--master", "master",
		"--test", "TEST",
		"--format", "json",
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("expected exit 0 offline for behind_master only, got %d; stderr=%s", code, stderr.String())
	}
	var rep testaudit.Report
	if err := json.Unmarshal(stdout.Bytes(), &rep); err != nil {
		t.Fatal(err)
	}
	if rep.Counts.BehindMaster != 1 || rep.TotalFiles != 1 {
		t.Fatalf("unexpected report: %+v", rep)
	}
}

func TestRunTestAudit_MissingJiraConfigErrorsClearly(t *testing.T) {
	repo := setupFiveBucketRepo(t)
	t.Setenv("JIRA_TOKEN", "")
	t.Setenv("JIRA_URL", "")

	var stdout, stderr bytes.Buffer
	code := Run([]string{
		"test-audit",
		"--repo", repo,
		"--master", "master",
		"--test", "TEST",
		"objects",
	}, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("expected exit 1 when Jira config missing for commits with keys, got %d", code)
	}
	if !strings.Contains(stderr.String(), "jira base URL is required") {
		t.Fatalf("expected actionable error message, got: %s", stderr.String())
	}
}
