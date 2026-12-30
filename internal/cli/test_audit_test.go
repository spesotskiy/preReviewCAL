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

	"ripside/internal/testaudit"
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

	// Write jira config into .ripside.local.json so CLI picks it up automatically.
	writeAuditFile(t, repo, ".ripside.local.json", `{"jira":{"baseUrl":"`+srv.URL+`"}}`)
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

func TestRunTestAudit_CreateBranchWithDepsAndGitLabMR(t *testing.T) {
	// Create a bare remote so --push can be tested end-to-end.
	bare := t.TempDir()
	runGitForAuditTest(t, bare, "init", "--bare")

	repo := t.TempDir()
	runGitForAuditTest(t, repo, "init", "-b", "master")
	runGitForAuditTest(t, repo, "config", "user.name", "Dev One")
	runGitForAuditTest(t, repo, "config", "user.email", "dev1@example.com")
	runGitForAuditTest(t, repo, "remote", "add", "origin", bare)

	const svcBase = "OBJECT Codeunit 51000 Cleanup Service\r\n{\r\n  CODE\r\n  {\r\n    PROCEDURE PostEntry@1(EntryNo@1000 : Integer);\r\n    BEGIN\r\n    END;\r\n\r\n    BEGIN\r\n    END.\r\n  }\r\n}\r\n"
	const svcTest = "OBJECT Codeunit 51000 Cleanup Service\r\n{\r\n  CODE\r\n  {\r\n    PROCEDURE PostEntry@1(EntryNo@1000 : Integer;Force@1001 : Boolean);\r\n    BEGIN\r\n    END;\r\n\r\n    BEGIN\r\n    END.\r\n  }\r\n}\r\n"
	const safeBase = "OBJECT Codeunit 51005 Safe Helper\r\n{\r\n  CODE\r\n  {\r\n    BEGIN\r\n    END.\r\n  }\r\n}\r\n"
	const safeTest = "OBJECT Codeunit 51005 Safe Helper\r\n{\r\n  CODE\r\n  {\r\n    BEGIN\r\n      // closed comment\r\n    END.\r\n  }\r\n}\r\n"
	const callerBase = "OBJECT Codeunit 51001 Active Caller\r\n{\r\n  CODE\r\n  {\r\n    VAR\r\n      Svc@1000 : Codeunit 51000;\r\n\r\n    PROCEDURE RunWork@1();\r\n    BEGIN\r\n      Svc.PostEntry(1);\r\n    END;\r\n\r\n    BEGIN\r\n    END.\r\n  }\r\n}\r\n"
	const callerTest = "OBJECT Codeunit 51001 Active Caller\r\n{\r\n  CODE\r\n  {\r\n    VAR\r\n      Svc@1000 : Codeunit 51000;\r\n\r\n    PROCEDURE RunWork@1();\r\n    BEGIN\r\n      Svc.PostEntry(1,TRUE);\r\n    END;\r\n\r\n    BEGIN\r\n    END.\r\n  }\r\n}\r\n"

	writeAuditFile(t, repo, "objects/c51000 - Cleanup Service.txt", svcBase)
	writeAuditFile(t, repo, "objects/c51001 - Active Caller.txt", callerBase)
	writeAuditFile(t, repo, "objects/c51005 - Safe Helper.txt", safeBase)
	runGitForAuditTest(t, repo, "add", ".")
	runGitForAuditTest(t, repo, "commit", "-m", "initial")

	runGitForAuditTest(t, repo, "checkout", "-b", "TEST")
	writeAuditFile(t, repo, "objects/c51000 - Cleanup Service.txt", svcTest)
	writeAuditFile(t, repo, "objects/c51005 - Safe Helper.txt", safeTest)
	runGitForAuditTest(t, repo, "add", ".")
	runGitForAuditTest(t, repo, "commit", "-m", "NAV-100: closed changes to service and safe helper")

	writeAuditFile(t, repo, "objects/c51001 - Active Caller.txt", callerTest)
	runGitForAuditTest(t, repo, "add", ".")
	runGitForAuditTest(t, repo, "commit", "-m", "NAV-200: active caller using 2-arg PostEntry")

	// Leave an uncommitted edit in working tree to verify it is untouched.
	writeAuditFile(t, repo, "objects/c51005 - Safe Helper.txt", safeTest+"// dirty\r\n")

	jiraSrv := newTestAuditJiraServer(t, "jira-tok", map[string]struct {
		summary string
		status  string
	}{
		"NAV-100": {summary: "Closed task", status: "Closed"},
		"NAV-200": {summary: "Active task", status: "In Progress"},
	})
	defer jiraSrv.Close()

	var (
		createdMRs int
		updatedMRs int
		lastTitle  string
		lastDesc   string
		lastTarget string
	)
	glSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("PRIVATE-TOKEN") != "gl-tok" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/merge_requests"):
			var req map[string]any
			_ = json.NewDecoder(r.Body).Decode(&req)
			createdMRs++
			lastTitle, _ = req["title"].(string)
			lastDesc, _ = req["description"].(string)
			lastTarget, _ = req["target_branch"].(string)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"iid":     42,
				"title":   lastTitle,
				"web_url": "https://gitlab.example/team/nav/-/merge_requests/42",
			})
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/merge_requests"):
			if createdMRs == 0 {
				_, _ = w.Write([]byte("[]"))
				return
			}
			_ = json.NewEncoder(w).Encode([]map[string]any{{
				"iid":     42,
				"title":   lastTitle,
				"web_url": "https://gitlab.example/team/nav/-/merge_requests/42",
			}})
		case r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/merge_requests/42"):
			var req map[string]any
			_ = json.NewDecoder(r.Body).Decode(&req)
			updatedMRs++
			lastTitle, _ = req["title"].(string)
			lastDesc, _ = req["description"].(string)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"iid":     42,
				"title":   lastTitle,
				"web_url": "https://gitlab.example/team/nav/-/merge_requests/42",
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer glSrv.Close()

	t.Setenv("JIRA_TOKEN", "jira-tok")
	t.Setenv("JIRA_URL", jiraSrv.URL)
	t.Setenv("GITLAB_TOKEN", "gl-tok")

	var stdout, stderr bytes.Buffer
	code := Run([]string{
		"test-audit",
		"--repo", repo,
		"--master", "master",
		"--test", "TEST",
		"--create-branch", "cleanup/test-run",
		"--push",
		"--create-mr",
		"--draft",
		"--gitlab-url", glSrv.URL,
		"--project-id", "team/nav",
		"--format", "json",
		"objects",
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d; stderr=%s", code, stderr.String())
	}

	var rep testaudit.Report
	if err := json.Unmarshal(stdout.Bytes(), &rep); err != nil {
		t.Fatalf("decode report JSON: %v\n%s", err, stdout.String())
	}
	if rep.Branch == nil || !rep.Branch.Created || !rep.Branch.Pushed || rep.Branch.CommitHash == "" {
		t.Fatalf("expected created & pushed branch, got: %+v", rep.Branch)
	}
	if len(rep.Branch.ResetFiles) != 1 || rep.Branch.ResetFiles[0] != "objects/c51005 - Safe Helper.txt" {
		t.Fatalf("expected only c51005 reset, got: %+v", rep.Branch.ResetFiles)
	}
	if len(rep.Branch.BlockedFiles) != 1 || rep.Branch.BlockedFiles[0].Path != "objects/c51000 - Cleanup Service.txt" {
		t.Fatalf("expected c51000 blocked by CAL081, got: %+v", rep.Branch.BlockedFiles)
	}
	if rep.Branch.MergeRequest == nil || rep.Branch.MergeRequest.IID != 42 || rep.Branch.MergeRequest.Updated {
		t.Fatalf("expected created MR !42, got: %+v", rep.Branch.MergeRequest)
	}
	if createdMRs != 1 || !strings.HasPrefix(lastTitle, "Draft: ") || lastTarget != "TEST" {
		t.Fatalf("unexpected MR payload: created=%d title=%q target=%q", createdMRs, lastTitle, lastTarget)
	}
	if !strings.Contains(lastDesc, "blocked_by_dep") || !strings.Contains(lastDesc, "CAL081") {
		t.Fatalf("expected blocked_by_dep and CAL081 in MR markdown description:\n%s", lastDesc)
	}

	// Verify working tree dirty edit was untouched and remote received the branch.
	dirtyBytes, err := os.ReadFile(filepath.Join(repo, "objects", "c51005 - Safe Helper.txt"))
	if err != nil || !strings.Contains(string(dirtyBytes), "// dirty") {
		t.Fatalf("working tree edit was modified: %q, err=%v", string(dirtyBytes), err)
	}
	remoteSHA := runGitForAuditTest(t, bare, "rev-parse", "refs/heads/cleanup/test-run")
	if remoteSHA != rep.Branch.CommitHash {
		t.Fatalf("remote branch SHA=%s, want %s", remoteSHA, rep.Branch.CommitHash)
	}

	// Second run with --no-check-deps --force-branch --push --create-mr --update:
	// now both c51000 and c51005 are included and existing MR !42 is updated.
	stdout.Reset()
	stderr.Reset()
	code = Run([]string{
		"test-audit",
		"--repo", repo,
		"--master", "master",
		"--test", "TEST",
		"--create-branch", "cleanup/test-run",
		"--force-branch",
		"--no-check-deps",
		"--push",
		"--create-mr",
		"--draft",
		"--update",
		"--gitlab-url", glSrv.URL,
		"--project-id", "team/nav",
		"--format", "json",
		"objects",
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("expected exit 0 on update run, got %d; stderr=%s", code, stderr.String())
	}
	var rep2 testaudit.Report
	if err := json.Unmarshal(stdout.Bytes(), &rep2); err != nil {
		t.Fatal(err)
	}
	if !rep2.Branch.Updated || len(rep2.Branch.ResetFiles) != 2 || len(rep2.Branch.BlockedFiles) != 0 {
		t.Fatalf("expected updated branch with 2 reset files and 0 blocked, got: %+v", rep2.Branch)
	}
	if updatedMRs != 1 || rep2.Branch.MergeRequest == nil || !rep2.Branch.MergeRequest.Updated {
		t.Fatalf("expected MR !42 updated once, got updatedMRs=%d mr=%+v", updatedMRs, rep2.Branch.MergeRequest)
	}
}

func TestRunTestAudit_BranchFlagsRequireCreateBranch(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := Run([]string{"test-audit", "--push"}, &stdout, &stderr)
	if code != 2 {
		t.Fatalf("expected exit 2, got %d", code)
	}
	if !strings.Contains(stderr.String(), "--create-branch") {
		t.Fatalf("expected clear error about --create-branch, got: %s", stderr.String())
	}
}
