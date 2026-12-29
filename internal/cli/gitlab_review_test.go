package cli

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ripside/internal/config"
	"ripside/internal/gitlab"
	"ripside/internal/report"
)

func TestCLICheckFormatJSONAndCodeQuality(t *testing.T) {
	tmp := t.TempDir()
	src := strings.Join([]string{
		"OBJECT Codeunit 50910 JSON Format Test",
		"{",
		"  OBJECT-PROPERTIES",
		"  {",
		"    Date=01.01.26;",
		"    Time=12:00:00;",
		"    Version List=TEST;",
		"  }",
		"  PROPERTIES",
		"  {",
		"  }",
		"  CODE",
		"  {",
		"    PROCEDURE RunTest@1();",
		"    VAR",
		"      UnusedL@1000 : Integer;",
		"      ItemL@1001 : Record 27;",
		"    BEGIN",
		"      ItemL.SETRANGE(\"No.\", 'A..Z');",
		"    END;",
		"    BEGIN",
		"    END.",
		"  }",
		"}",
	}, "\r\n") + "\r\n"

	cfgPath := filepath.Join(tmp, ".ripside.json")
	if err := os.WriteFile(cfgPath, []byte(`{
		"rules": {
			"CAL005": { "enabled": false },
			"CAL053": { "enabled": true, "placement": "inline" },
			"CAL001": { "enabled": true, "placement": "summary" }
		}
	}`), 0o644); err != nil {
		t.Fatal(err)
	}

	target := filepath.Join(tmp, "c50910 - JSON Format Test.txt")
	if err := os.WriteFile(target, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. --format json to stdout
	var stdout, stderr bytes.Buffer
	code := Run([]string{"check", "--config", cfgPath, "--format", "json", target}, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("check --format json exit=%d, want 1 (stderr=%s)", code, stderr.String())
	}
	rep, err := report.ParseJSON(stdout.Bytes())
	if err != nil {
		t.Fatalf("invalid JSON output: %v\nstdout=%s", err, stdout.String())
	}
	if rep.Version != report.SchemaVersion {
		t.Fatalf("version = %q, want %q", rep.Version, report.SchemaVersion)
	}
	if rep.Summary.FilesChecked != 1 || rep.Summary.Inline == 0 || rep.Summary.Summary == 0 {
		t.Fatalf("unexpected report summary: %+v", rep.Summary)
	}

	var cal053 *report.Finding
	for i := range rep.Findings {
		if rep.Findings[i].Rule == config.RuleSetRangeFilter {
			cal053 = &rep.Findings[i]
		}
	}
	if cal053 == nil {
		t.Fatalf("expected CAL053 finding in JSON report, got %+v", rep.Findings)
	}
	if cal053.Line != 19 {
		t.Fatalf("CAL053 original Line = %d, want 19 (even though CAL001 deleted line 16)", cal053.Line)
	}
	if cal053.Placement != config.PlacementInline || cal053.Fingerprint == "" {
		t.Fatalf("unexpected CAL053 finding metadata: %+v", cal053)
	}

	// 2. --format codequality to --output file
	cqPath := filepath.Join(tmp, "out", "gl-code-quality-report.json")
	stdout.Reset()
	stderr.Reset()
	code = Run([]string{"check", "--config", cfgPath, "--format", "codequality", "--output", cqPath, target}, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("check --format codequality exit=%d, want 1 (stderr=%s)", code, stderr.String())
	}
	if stdout.Len() != 0 {
		t.Fatalf("expected empty stdout when --output is set, got %q", stdout.String())
	}
	cqBytes, err := os.ReadFile(cqPath)
	if err != nil {
		t.Fatalf("read codequality output: %v", err)
	}
	var cq []report.CodeQualityIssue
	if err := json.Unmarshal(cqBytes, &cq); err != nil {
		t.Fatalf("invalid codequality JSON: %v", err)
	}
	if len(cq) == 0 {
		t.Fatal("expected non-empty codequality JSON array")
	}

	// 3. Reject --format json on 'fix'
	stdout.Reset()
	stderr.Reset()
	code = Run([]string{"fix", "--config", cfgPath, "--format", "json", target}, &stdout, &stderr)
	if code != 2 {
		t.Fatalf("fix --format json exit=%d, want 2", code)
	}
}

func TestCLIGitLabReviewFromReport(t *testing.T) {
	t.Setenv("RIPSIDE_NOTIFY_USER", "")
	t.Setenv("PREREVIEWCAL_NOTIFY_USER", "")
	tmp := t.TempDir()

	// Write a pre-generated JSON report.
	rep := &report.Report{
		Version: report.SchemaVersion,
		BaseSHA: "b1",
		HeadSHA: "h1",
		Summary: report.ReportSummary{FilesChecked: 1, Total: 2, Warnings: 1, Info: 1, Inline: 1, Summary: 1, Fixable: 1},
		Findings: []report.Finding{
			{
				File:        "objects/c50910.txt",
				Line:        19,
				Rule:        config.RuleSetRangeFilter,
				Severity:    "warning",
				Placement:   config.PlacementInline,
				Message:     "use SETFILTER",
				Fingerprint: "abcdef0123456789",
			},
			{
				File:        "objects/c50910.txt",
				Line:        16,
				Rule:        config.RuleUnusedLocalVar,
				Severity:    "info",
				Placement:   config.PlacementSummary,
				Message:     "unused var",
				Fixable:     true,
				Fingerprint: "1111222233334444",
			},
		},
	}
	repFile := filepath.Join(tmp, "review.json")
	var buf bytes.Buffer
	if err := report.WriteJSON(&buf, rep); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(repFile, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	inlinePosts := 0
	notePosts := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("PRIVATE-TOKEN") != "tok-123" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/7/merge_requests/15":
			_ = json.NewEncoder(w).Encode(gitlab.MergeRequest{
				IID:          15,
				TargetBranch: "main",
				DiffRefs:     gitlab.DiffRefs{BaseSHA: "b1", StartSHA: "s1", HeadSHA: "h1"},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/7/merge_requests/15/diffs":
			_ = json.NewEncoder(w).Encode([]gitlab.MRDiff{
				{OldPath: "objects/c50910.txt", NewPath: "objects/c50910.txt", Diff: "@@ -18,1 +18,2 @@\n line18\n+line19\n"},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/7/merge_requests/15/discussions":
			_, _ = w.Write([]byte(`[]`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/7/merge_requests/15/notes":
			_, _ = w.Write([]byte(`[]`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v4/projects/7/merge_requests/15/discussions":
			inlinePosts++
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"d1","notes":[]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v4/projects/7/merge_requests/15/notes":
			notePosts++
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":99,"body":"ok"}`))
		default:
			http.Error(w, "unexpected "+r.Method+" "+r.URL.Path, http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cqOut := filepath.Join(tmp, "gl-code-quality-report.json")
	var stdout, stderr bytes.Buffer

	// Default fail-on is "error": only warnings exist -> exit code 0!
	code := Run([]string{
		"gitlab-review",
		"--report", repFile,
		"--gitlab-url", srv.URL,
		"--token", "tok-123",
		"--project-id", "7",
		"--mr-iid", "15",
		"--codequality-out", cqOut,
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("gitlab-review (fail-on=error) exit=%d, want 0 (stdout=%s stderr=%s)", code, stdout.String(), stderr.String())
	}
	if inlinePosts != 1 || notePosts != 1 {
		t.Fatalf("inlinePosts=%d notePosts=%d, want 1 and 1", inlinePosts, notePosts)
	}
	if _, err := os.Stat(cqOut); err != nil {
		t.Fatalf("expected codequality-out file to be created: %v", err)
	}

	// With --fail-on inline -> exit code 1 because CAL053 is inline!
	stdout.Reset()
	stderr.Reset()
	code = Run([]string{
		"gitlab-review",
		"--report", repFile,
		"--gitlab-url", srv.URL,
		"--token", "tok-123",
		"--project-id", "7",
		"--mr-iid", "15",
		"--fail-on", "inline",
		"--dry-run",
	}, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("gitlab-review (--fail-on inline --dry-run) exit=%d, want 1 (stderr=%s)", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "dry-run") {
		t.Fatalf("expected dry-run summary in stdout, got: %s", stdout.String())
	}

	// With --fail-on error --warn-exit-code 10: warnings only -> returns 10 (yellow warning in GitLab CI).
	stdout.Reset()
	stderr.Reset()
	code = Run([]string{
		"gitlab-review",
		"--report", repFile,
		"--gitlab-url", srv.URL,
		"--token", "tok-123",
		"--project-id", "7",
		"--mr-iid", "15",
		"--fail-on", "error",
		"--warn-exit-code", "10",
		"--dry-run",
	}, &stdout, &stderr)
	if code != 10 {
		t.Fatalf("gitlab-review (--warn-exit-code 10 with warnings) exit=%d, want 10 (stderr=%s)", code, stderr.String())
	}

	// With --warn-exit-code 10 on a clean report (0 findings) -> returns 0 (green).
	cleanFile := filepath.Join(tmp, "clean.json")
	var cleanBuf bytes.Buffer
	if err := report.WriteJSON(&cleanBuf, &report.Report{Version: report.SchemaVersion}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cleanFile, cleanBuf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	code = Run([]string{
		"gitlab-review",
		"--report", cleanFile,
		"--gitlab-url", srv.URL,
		"--token", "tok-123",
		"--project-id", "7",
		"--mr-iid", "15",
		"--fail-on", "error",
		"--warn-exit-code", "10",
		"--dry-run",
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("gitlab-review (--warn-exit-code 10 on clean report) exit=%d, want 0 (stderr=%s)", code, stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	code = Run([]string{
		"gitlab-review", "--report", cleanFile, "--gitlab-url", srv.URL,
		"--token", "tok-123", "--project-id", "7", "--mr-iid", "15",
	}, &stdout, &stderr)
	if code != 2 || !strings.Contains(stderr.String(), "missing analyzed commit SHAs") {
		t.Fatalf("publishing legacy report: exit=%d stdout=%s stderr=%s", code, &stdout, &stderr)
	}
	if inlinePosts != 1 || notePosts != 1 {
		t.Fatalf("legacy report changed notes: inline=%d summary=%d", inlinePosts, notePosts)
	}

	// Invalid --warn-exit-code (e.g. 2) must exit 2.
	stdout.Reset()
	stderr.Reset()
	code = Run([]string{
		"gitlab-review",
		"--report", cleanFile,
		"--gitlab-url", srv.URL,
		"--token", "tok-123",
		"--project-id", "7",
		"--mr-iid", "15",
		"--warn-exit-code", "2",
		"--dry-run",
	}, &stdout, &stderr)
	if code != 2 {
		t.Fatalf("gitlab-review (--warn-exit-code 2) exit=%d, want 2", code)
	}
}

func TestCLIGitLabReviewRuleFilterValidation(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := Run([]string{"gitlab-review", "--report", "review.json", "--only", "CAL053"}, &stdout, &stderr)
	if code != 2 || !strings.Contains(stderr.String(), "--only and --skip cannot be used with --report") {
		t.Fatalf("--report with --only: exit=%d stderr=%q", code, stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	code = Run([]string{"gitlab-review", "--only", "CAL999"}, &stdout, &stderr)
	if code != 2 || !strings.Contains(stderr.String(), "unknown rule code") {
		t.Fatalf("unknown --only code: exit=%d stderr=%q", code, stderr.String())
	}
}

func TestCLIGitLabReviewLiveGitDiff(t *testing.T) {
	t.Setenv("RIPSIDE_NOTIFY_USER", "")
	t.Setenv("PREREVIEWCAL_NOTIFY_USER", "")
	repo := t.TempDir()
	runGitCmd(t, repo, "init", "-b", "main")
	runGitCmd(t, repo, "config", "user.email", "dev@example.com")
	runGitCmd(t, repo, "config", "user.name", "NAV Dev")
	runGitCmd(t, repo, "config", "core.autocrlf", "false")

	writeFile(t, filepath.Join(repo, ".ripside.json"), `{
		"rules": {
			"CAL005": { "enabled": false }
		}
	}`)
	baseObj := strings.Join([]string{
		"OBJECT Codeunit 50920 Live Review",
		"{",
		"  OBJECT-PROPERTIES",
		"  {",
		"    Date=01.01.26;",
		"    Time=12:00:00;",
		"    Version List=TEST;",
		"  }",
		"  PROPERTIES",
		"  {",
		"  }",
		"  CODE",
		"  {",
		"    PROCEDURE RunTest@1();",
		"    VAR",
		"      ItemL@1001 : Record 27;",
		"    BEGIN",
		"      ItemL.SETRANGE(\"No.\", '1000');",
		"    END;",
		"    BEGIN",
		"    END.",
		"  }",
		"}",
	}, "\r\n") + "\r\n"
	writeFile(t, filepath.Join(repo, "c50920 - Live Review.txt"), baseObj)
	runGitCmd(t, repo, "add", ".")
	runGitCmd(t, repo, "commit", "-m", "base")
	baseSHA := strings.TrimSpace(runGitCmd(t, repo, "rev-parse", "HEAD"))

	// Clean diff with --format json must still output valid JSON with 0 findings.
	var stdout, stderr bytes.Buffer
	code := Run([]string{"check", "--repo", repo, "--git-base", baseSHA, "--git-head", baseSHA, "--format", "json"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("clean git check --format json exit=%d, want 0 (stderr=%s)", code, stderr.String())
	}
	emptyRep, err := report.ParseJSON(stdout.Bytes())
	if err != nil {
		t.Fatalf("empty git diff produced invalid JSON: %v\nstdout=%s", err, stdout.String())
	}
	if emptyRep.Summary.Total != 0 || emptyRep.Summary.FilesChecked != 0 {
		t.Fatalf("expected empty summary, got %+v", emptyRep.Summary)
	}
	if emptyRep.BaseSHA != baseSHA || emptyRep.HeadSHA != baseSHA {
		t.Fatalf("empty report lost snapshot metadata: %+v", emptyRep)
	}

	// Commit 2 on feature branch: add unused var (summary) + bad SETRANGE (inline).
	runGitCmd(t, repo, "checkout", "-b", "feature/mr")
	headObj := strings.Replace(baseObj,
		"      ItemL@1001 : Record 27;\r\n    BEGIN\r\n      ItemL.SETRANGE(\"No.\", '1000');",
		"      UnusedL@1000 : Integer;\r\n      ItemL@1001 : Record 27;\r\n    BEGIN\r\n      ItemL.SETRANGE(\"No.\", 'A..Z');",
		1)
	writeFile(t, filepath.Join(repo, "c50920 - Live Review.txt"), headObj)
	runGitCmd(t, repo, "add", ".")
	runGitCmd(t, repo, "commit", "-m", "mr change")
	headSHA := strings.TrimSpace(runGitCmd(t, repo, "rev-parse", "HEAD"))

	// Even a malformed personal file must not affect GitLab review.
	writeFile(t, filepath.Join(repo, config.LocalFileName), "{")

	// Mock GitLab server with diff matching the commit change.
	diffOut := runGitCmd(t, repo, "diff", "-U3", baseSHA, headSHA, "--", "c50920 - Live Review.txt")
	var createdInline []struct {
		Body     string              `json:"body"`
		Position gitlab.NotePosition `json:"position"`
	}
	var createdNote string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/12/merge_requests/3":
			_ = json.NewEncoder(w).Encode(gitlab.MergeRequest{
				IID:          3,
				TargetBranch: "main",
				DiffRefs:     gitlab.DiffRefs{BaseSHA: baseSHA, StartSHA: baseSHA, HeadSHA: headSHA},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/12/merge_requests/3/diffs":
			_ = json.NewEncoder(w).Encode([]gitlab.MRDiff{
				{OldPath: "c50920 - Live Review.txt", NewPath: "c50920 - Live Review.txt", Diff: diffOut},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/12/merge_requests/3/discussions":
			_, _ = w.Write([]byte(`[]`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/12/merge_requests/3/notes":
			_, _ = w.Write([]byte(`[]`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v4/projects/12/merge_requests/3/discussions":
			var req struct {
				Body     string              `json:"body"`
				Position gitlab.NotePosition `json:"position"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			createdInline = append(createdInline, req)
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"d1","notes":[]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v4/projects/12/merge_requests/3/notes":
			var req struct {
				Body string `json:"body"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			createdNote = req.Body
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":55,"body":"ok"}`))
		default:
			http.Error(w, "unexpected "+r.Method+" "+r.URL.Path, http.StatusNotFound)
		}
	}))
	defer srv.Close()

	stdout.Reset()
	stderr.Reset()
	code = Run([]string{
		"gitlab-review",
		"--repo", repo,
		"--git-base", baseSHA,
		"--git-head", headSHA,
		"--gitlab-url", srv.URL,
		"--token", "tok",
		"--project-id", "12",
		"--mr-iid", "3",
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("live gitlab-review exit=%d, want 0 (stdout=%s stderr=%s)", code, stdout.String(), stderr.String())
	}
	if len(createdInline) != 1 {
		t.Fatalf("expected 1 inline discussion (CAL053), got %d: %+v", len(createdInline), createdInline)
	}
	if createdInline[0].Position.NewLine != 19 {
		t.Fatalf("inline discussion NewLine = %d, want 19 (exact committed line in MR diff)", createdInline[0].Position.NewLine)
	}
	if !strings.Contains(createdNote, "CAL001") || !strings.Contains(createdNote, gitlab.SummaryMarker) {
		t.Fatalf("expected CAL001 in sticky summary note, got:\n%s", createdNote)
	}
}

// Wave 3: gitlab-review --language / config "language" localize posted inline
// discussions, the sticky summary note, the terminal stdout summary, and
// --codequality-out descriptions — including when --report was pre-generated
// with the OTHER language.
func TestCLIGitLabReviewLanguageRUSAndENU(t *testing.T) {
	t.Setenv("RIPSIDE_NOTIFY_USER", "")
	t.Setenv("PREREVIEWCAL_NOTIFY_USER", "")
	repo := t.TempDir()
	runGitCmd(t, repo, "init", "-b", "main")
	runGitCmd(t, repo, "config", "user.email", "dev@example.com")
	runGitCmd(t, repo, "config", "user.name", "NAV Dev")
	runGitCmd(t, repo, "config", "core.autocrlf", "false")

	writeFile(t, filepath.Join(repo, ".ripside.json"), `{
		"rules": {
			"CAL005": { "enabled": false }
		}
	}`)
	objName := "c50925 - Lang Review.txt"
	baseObj := strings.Join([]string{
		"OBJECT Codeunit 50925 Lang Review",
		"{",
		"  OBJECT-PROPERTIES",
		"  {",
		"    Date=01.01.26;",
		"    Time=12:00:00;",
		"    Version List=TEST;",
		"  }",
		"  PROPERTIES",
		"  {",
		"  }",
		"  CODE",
		"  {",
		"    PROCEDURE RunTest@1();",
		"    VAR",
		"      ItemL@1001 : Record 27;",
		"    BEGIN",
		"      ItemL.SETRANGE(\"No.\", '1000');",
		"    END;",
		"    BEGIN",
		"    END.",
		"  }",
		"}",
	}, "\r\n") + "\r\n"
	writeFile(t, filepath.Join(repo, objName), baseObj)
	runGitCmd(t, repo, "add", ".")
	runGitCmd(t, repo, "commit", "-m", "base")
	baseSHA := strings.TrimSpace(runGitCmd(t, repo, "rev-parse", "HEAD"))

	runGitCmd(t, repo, "checkout", "-b", "feature/lang")
	headObj := strings.Replace(baseObj,
		"      ItemL@1001 : Record 27;\r\n    BEGIN\r\n      ItemL.SETRANGE(\"No.\", '1000');",
		"      UnusedL@1000 : Integer;\r\n      ItemL@1001 : Record 27;\r\n    BEGIN\r\n      ItemL.SETRANGE(\"No.\", 'A..Z');",
		1)
	writeFile(t, filepath.Join(repo, objName), headObj)
	runGitCmd(t, repo, "add", ".")
	runGitCmd(t, repo, "commit", "-m", "mr change")
	headSHA := strings.TrimSpace(runGitCmd(t, repo, "rev-parse", "HEAD"))
	diffOut := runGitCmd(t, repo, "diff", "-U3", baseSHA, headSHA, "--", objName)

	// Mock GitLab server; `cur` captures POSTed bodies for the phase in flight.
	type capture struct {
		inlineBodies []string
		noteBody     string
	}
	var cur *capture
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/21/merge_requests/5":
			_ = json.NewEncoder(w).Encode(gitlab.MergeRequest{
				IID:          5,
				TargetBranch: "main",
				DiffRefs:     gitlab.DiffRefs{BaseSHA: baseSHA, StartSHA: baseSHA, HeadSHA: headSHA},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/21/merge_requests/5/diffs":
			_ = json.NewEncoder(w).Encode([]gitlab.MRDiff{
				{OldPath: objName, NewPath: objName, Diff: diffOut},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/21/merge_requests/5/discussions":
			_, _ = w.Write([]byte(`[]`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/21/merge_requests/5/notes":
			_, _ = w.Write([]byte(`[]`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v4/projects/21/merge_requests/5/discussions":
			var req struct {
				Body string `json:"body"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			cur.inlineBodies = append(cur.inlineBodies, req.Body)
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"d1","notes":[]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v4/projects/21/merge_requests/5/notes":
			var req struct {
				Body string `json:"body"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			cur.noteBody = req.Body
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":7,"body":"ok"}`))
		default:
			http.Error(w, "unexpected "+r.Method+" "+r.URL.Path, http.StatusNotFound)
		}
	}))
	defer srv.Close()

	baseArgs := []string{
		"--gitlab-url", srv.URL,
		"--token", "tok",
		"--project-id", "21",
		"--mr-iid", "5",
	}
	liveArgs := []string{"gitlab-review", "--repo", repo, "--git-base", baseSHA, "--git-head", headSHA}
	liveArgs = append(liveArgs, baseArgs...)

	assertLang := func(phase, stdoutStr, wantInline, wantNote, wantStdout string) {
		t.Helper()
		if len(cur.inlineBodies) != 1 {
			t.Fatalf("%s: expected 1 inline discussion, got %d: %+v", phase, len(cur.inlineBodies), cur.inlineBodies)
		}
		if !strings.Contains(cur.inlineBodies[0], wantInline) {
			t.Fatalf("%s: inline body must contain %q, got:\n%s", phase, wantInline, cur.inlineBodies[0])
		}
		if !strings.Contains(cur.noteBody, wantNote) {
			t.Fatalf("%s: sticky note must contain %q, got:\n%s", phase, wantNote, cur.noteBody)
		}
		if !strings.Contains(stdoutStr, wantStdout) {
			t.Fatalf("%s: stdout summary must contain %q, got:\n%s", phase, wantStdout, stdoutStr)
		}
	}

	// 1. Live run with no flags: defaults to Russian everywhere.
	cur = &capture{}
	var stdout, stderr bytes.Buffer
	code := Run(liveArgs, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("live rus gitlab-review exit=%d, want 0 (stdout=%s stderr=%s)", code, stdout.String(), stderr.String())
	}
	assertLang("live-rus", stdout.String(),
		"оператор фильтра", "найдено замечаний",
		"gitlab-review (синхронизировано): MR !5")
	if !strings.Contains(stdout.String(), "замечаний:") || !strings.Contains(stdout.String(), "перемещено=0") || !strings.Contains(stdout.String(), "сводка=создана") {
		t.Fatalf("expected Russian stdout summary, got:\n%s", stdout.String())
	}

	// 2. Live run with --language enu: English comments + English stdout.
	cur = &capture{}
	stdout.Reset()
	stderr.Reset()
	enuArgs := append(append([]string{}, liveArgs...), "--language", "enu")
	code = Run(enuArgs, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("live enu gitlab-review exit=%d, want 0 (stdout=%s stderr=%s)", code, stdout.String(), stderr.String())
	}
	assertLang("live-enu", stdout.String(),
		"filter operator", "issues found",
		"gitlab-review (synced): MR !5")
	if !strings.Contains(stdout.String(), "findings=") || !strings.Contains(stdout.String(), "relocated=0") || !strings.Contains(stdout.String(), "summary=created") {
		t.Fatalf("expected English stdout summary, got:\n%s", stdout.String())
	}

	// 3. Pre-generated rus review.json + --language enu: English GitLab
	//    comments AND English Code Quality descriptions despite the report.
	outDir := t.TempDir()
	repFile := filepath.Join(outDir, "review.json")
	stdout.Reset()
	stderr.Reset()
	code = Run([]string{
		"check", "--repo", repo,
		"--git-base", baseSHA, "--git-head", headSHA,
		"--format", "json", "--output", repFile,
	}, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("check --format json exit=%d, want 1 (stderr=%s)", code, stderr.String())
	}
	repBytes, err := os.ReadFile(repFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(repBytes), "оператор фильтра") {
		t.Fatalf("review.json must carry Russian messages by default, got:\n%s", string(repBytes))
	}

	reportArgs := []string{"gitlab-review", "--report", repFile}
	reportArgs = append(reportArgs, baseArgs...)

	cqFile := filepath.Join(outDir, "gl-code-quality-report.json")
	cur = &capture{}
	stdout.Reset()
	stderr.Reset()
	code = Run(append(append([]string{}, reportArgs...), "--language", "enu", "--codequality-out", cqFile), &stdout, &stderr)
	if code != 0 {
		t.Fatalf("report enu gitlab-review exit=%d, want 0 (stdout=%s stderr=%s)", code, stdout.String(), stderr.String())
	}
	assertLang("report-enu", stdout.String(),
		"filter operator", "issues found",
		"gitlab-review (synced): MR !5")
	cqBytes, err := os.ReadFile(cqFile)
	if err != nil {
		t.Fatalf("read codequality-out: %v", err)
	}
	var cq []report.CodeQualityIssue
	if err := json.Unmarshal(cqBytes, &cq); err != nil {
		t.Fatalf("invalid codequality JSON: %v\n%s", err, string(cqBytes))
	}
	if len(cq) == 0 {
		t.Fatal("expected non-empty codequality JSON")
	}
	cqStr := string(cqBytes)
	if !strings.Contains(cqStr, "filter operator") || strings.Contains(cqStr, "оператор фильтра") {
		t.Fatalf("codequality descriptions must be English, got:\n%s", cqStr)
	}

	// 4. Invalid --language aborts with exit code 2 before touching GitLab.
	stdout.Reset()
	stderr.Reset()
	code = Run(append(append([]string{}, reportArgs...), "--language", "bogus"), &stdout, &stderr)
	if code != 2 {
		t.Fatalf("gitlab-review --language bogus exit=%d, want 2 (stderr=%s)", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), `--language must be "rus" or "enu"`) {
		t.Fatalf("expected --language error, got stderr=%s", stderr.String())
	}
}

func TestCLIGitLabReviewBatchPublishAndSuppressExitCode(t *testing.T) {
	t.Setenv("RIPSIDE_NOTIFY_USER", "")
	t.Setenv("PREREVIEWCAL_NOTIFY_USER", "")
	tmp := t.TempDir()

	writeRep := func(name string, rep *report.Report) string {
		p := filepath.Join(tmp, name)
		var buf bytes.Buffer
		if err := report.WriteJSON(&buf, rep); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, buf.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}

	baseRep := &report.Report{
		Version: report.SchemaVersion,
		BaseSHA: "b1",
		HeadSHA: "head-v1",
		Summary: report.ReportSummary{FilesChecked: 1, Total: 3, Warnings: 2, Info: 1, Inline: 2, Summary: 1, Fixable: 1},
		Findings: []report.Finding{
			{
				File:        "objects/c50930.txt",
				Line:        19,
				Rule:        config.RuleSetRangeFilter,
				Severity:    "warning",
				Placement:   config.PlacementInline,
				Message:     "use SETFILTER #1",
				Fingerprint: "aaaa000000000001",
			},
			{
				File:        "objects/c50930.txt",
				Line:        20,
				Rule:        config.RuleCalcDateFormula,
				Severity:    "warning",
				Placement:   config.PlacementInline,
				Message:     "angle brackets needed",
				Fingerprint: "aaaa000000000002",
			},
			{
				File:        "objects/c50930.txt",
				Line:        16,
				Rule:        config.RuleUnusedLocalVar,
				Severity:    "info",
				Placement:   config.PlacementSummary,
				Message:     "unused var",
				Fixable:     true,
				Fingerprint: "bbbb000000000001",
			},
		},
	}
	repFile := writeRep("base.json", baseRep)

	// Stateful modern GitLab mock supporting Draft Notes + resolvable summary discussion.
	headSHA := "head-v1"
	var discussions []gitlab.Discussion
	var drafts []gitlab.DraftNote
	nextID := 100
	bulkPublishCalls := 0
	topLevelDiscPosts := 0

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		switch {
		case r.Method == http.MethodGet && p == "/api/v4/projects/7/merge_requests/15":
			_ = json.NewEncoder(w).Encode(gitlab.MergeRequest{
				IID:          15,
				TargetBranch: "main",
				DiffRefs:     gitlab.DiffRefs{BaseSHA: "b1", StartSHA: "s1", HeadSHA: headSHA},
			})
		case r.Method == http.MethodGet && p == "/api/v4/projects/7/merge_requests/15/diffs":
			_ = json.NewEncoder(w).Encode([]gitlab.MRDiff{
				{OldPath: "objects/c50930.txt", NewPath: "objects/c50930.txt", Diff: "@@ -18,1 +18,3 @@\n line18\n+line19\n+line20\n"},
			})
		case r.Method == http.MethodGet && p == "/api/v4/projects/7/merge_requests/15/discussions":
			_ = json.NewEncoder(w).Encode(discussions)
		case r.Method == http.MethodGet && p == "/api/v4/projects/7/merge_requests/15/notes":
			_, _ = w.Write([]byte(`[]`))
		case r.Method == http.MethodGet && p == "/api/v4/projects/7/merge_requests/15/draft_notes":
			_ = json.NewEncoder(w).Encode(drafts)
		case r.Method == http.MethodPost && p == "/api/v4/projects/7/merge_requests/15/draft_notes":
			var req struct {
				Note     string               `json:"note"`
				Position *gitlab.NotePosition `json:"position,omitempty"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			nextID++
			d := gitlab.DraftNote{ID: nextID, Note: req.Note, Position: req.Position}
			drafts = append(drafts, d)
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(d)
		case r.Method == http.MethodPost && p == "/api/v4/projects/7/merge_requests/15/draft_notes/bulk_publish":
			bulkPublishCalls++
			for _, d := range drafts {
				nextID++
				discussions = append(discussions, gitlab.Discussion{
					ID: "disc-inline-" + string(rune('a'+len(discussions))),
					Notes: []gitlab.Note{
						{ID: nextID, Body: d.Note, Resolvable: true, Position: d.Position},
					},
				})
			}
			drafts = nil
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && p == "/api/v4/projects/7/merge_requests/15/discussions":
			var req struct {
				Body     string               `json:"body"`
				Position *gitlab.NotePosition `json:"position,omitempty"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req.Position == nil {
				topLevelDiscPosts++
			}
			nextID++
			disc := gitlab.Discussion{
				ID: "disc-summary",
				Notes: []gitlab.Note{
					{ID: nextID, Body: req.Body, Resolvable: true, Position: req.Position},
				},
			}
			discussions = append(discussions, disc)
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(disc)
		case r.Method == http.MethodPut && strings.Contains(p, "/discussions/") && strings.Contains(p, "/notes/"):
			var req struct {
				Body string `json:"body"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			for i := range discussions {
				if strings.Contains(p, "/discussions/"+discussions[i].ID+"/notes/") {
					discussions[i].Notes[0].Body = req.Body
				}
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{}`))
		case r.Method == http.MethodPut && strings.HasPrefix(p, "/api/v4/projects/7/merge_requests/15/discussions/"):
			var req struct {
				Resolved bool `json:"resolved"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			discID := strings.TrimPrefix(p, "/api/v4/projects/7/merge_requests/15/discussions/")
			for i := range discussions {
				if discussions[i].ID == discID {
					discussions[i].Notes[0].Resolved = req.Resolved
				}
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{}`))
		default:
			http.Error(w, "unexpected "+r.Method+" "+p, http.StatusNotFound)
		}
	}))
	defer srv.Close()

	runReview := func(file string) (int, string, string) {
		var stdout, stderr bytes.Buffer
		code := Run([]string{
			"gitlab-review",
			"--report", file,
			"--gitlab-url", srv.URL,
			"--token", "tok-123",
			"--project-id", "7",
			"--mr-iid", "15",
			"--language", "enu",
			"--fail-on", "error",
			"--warn-exit-code", "10",
		}, &stdout, &stderr)
		return code, stdout.String(), stderr.String()
	}

	// Run 1: 2 inline warnings staged & published in ONE bulk_publish + 1 resolvable summary -> exit 10 (yellow).
	code, out, errOut := runReview(repFile)
	if code != 10 {
		t.Fatalf("run 1 exit=%d, want 10 (stdout=%s stderr=%s)", code, out, errOut)
	}
	if bulkPublishCalls != 1 || topLevelDiscPosts != 1 {
		t.Fatalf("run 1: bulkPublishCalls=%d topLevelDiscPosts=%d, want 1 and 1", bulkPublishCalls, topLevelDiscPosts)
	}

	// A stale report must not touch the review after a new push.
	headSHA = "head-v2"
	code, out, errOut = runReview(repFile)
	if code != 2 || !strings.Contains(errOut, "does not match current MR diff refs") {
		t.Fatalf("stale report exit=%d, want snapshot error (stdout=%s stderr=%s)", code, out, errOut)
	}
	if bulkPublishCalls != 1 || topLevelDiscPosts != 1 {
		t.Fatalf("stale report changed the review: bulk publishes=%d, summary posts=%d", bulkPublishCalls, topLevelDiscPosts)
	}

	// Run 2: fresh report on the new commit, unchanged lines -> keep threads, still exit 10.
	baseRep.HeadSHA = headSHA
	repFile = writeRep("current.json", baseRep)
	code, out, errOut = runReview(repFile)
	if code != 10 {
		t.Fatalf("run 2 exit=%d, want 10 (stdout=%s stderr=%s)", code, out, errOut)
	}
	if bulkPublishCalls != 1 {
		t.Fatalf("run 2 must keep unchanged-line threads without republishing: bulkPublishCalls=%d", bulkPublishCalls)
	}

	// Run 3: developer resolves all inline warning threads AND resolves the summary discussion -> exit 0 (green)!
	for i := range discussions {
		discussions[i].Notes[0].Resolved = true
	}
	code, out, errOut = runReview(repFile)
	if code != 0 {
		t.Fatalf("run 3 (all warnings suppressed) exit=%d, want 0 (stdout=%s stderr=%s)", code, out, errOut)
	}
	// Suppressed warnings must also clear --fail-on inline and --fail-on any.
	for _, policy := range []string{config.FailOnInline, config.FailOnAny} {
		var stdout, stderr bytes.Buffer
		pCode := Run([]string{
			"gitlab-review",
			"--report", repFile,
			"--gitlab-url", srv.URL,
			"--token", "tok-123",
			"--project-id", "7",
			"--mr-iid", "15",
			"--language", "enu",
			"--fail-on", policy,
			"--warn-exit-code", "10",
		}, &stdout, &stderr)
		if pCode != 0 {
			t.Fatalf("run 3 (--fail-on %s with all warnings suppressed) exit=%d, want 0 (stdout=%s stderr=%s)", policy, pCode, stdout.String(), stderr.String())
		}
	}
	if bulkPublishCalls != 1 {
		t.Fatalf("run 3 must not publish new threads: bulkPublishCalls=%d", bulkPublishCalls)
	}
	if !strings.Contains(out, "suppressed=3") {
		t.Fatalf("run 3 stdout must report suppressed=3, got:\n%s", out)
	}

	// Run 4: a brand-new summary warning appears -> summary reopens -> exit 10 again.
	newWarnRep := *baseRep
	newWarnRep.Findings = append(append([]report.Finding{}, baseRep.Findings...), report.Finding{
		File:        "objects/c50930.txt",
		Line:        17,
		Rule:        config.RuleCommentedCode,
		Severity:    "warning",
		Placement:   config.PlacementSummary,
		Message:     "new commented code",
		Fingerprint: "bbbb000000000002",
	})
	newWarnRep.Summary.Total = 4
	newWarnFile := writeRep("new_warn.json", &newWarnRep)
	code, out, errOut = runReview(newWarnFile)
	if code != 10 {
		t.Fatalf("run 4 (new unsuppressed warning) exit=%d, want 10 (stdout=%s stderr=%s)", code, out, errOut)
	}

	// Run 5: error finding arrives while summary is resolved -> failOn=error returns exit 1 (red).
	for i := range discussions {
		discussions[i].Notes[0].Resolved = true
	}
	errRep := *baseRep
	errRep.Findings = append(append([]report.Finding{}, baseRep.Findings...), report.Finding{
		File:        "objects/c50930.txt",
		Line:        18,
		Rule:        config.RuleDuplicateName,
		Severity:    "error",
		Placement:   config.PlacementSummary,
		Message:     "duplicate name conflict",
		Fingerprint: "eeee000000000001",
	})
	errRep.Summary.Total = 4
	errRep.Summary.Errors = 1
	errFile := writeRep("error.json", &errRep)
	code, out, errOut = runReview(errFile)
	if code != 1 {
		t.Fatalf("run 5 (error with resolved summary) exit=%d, want 1 (stdout=%s stderr=%s)", code, out, errOut)
	}
}

func TestCLIGitLabReviewOnlyAndSkipRuleFilters(t *testing.T) {
	repo := t.TempDir()
	runGitCmd(t, repo, "init", "-b", "main")
	runGitCmd(t, repo, "config", "user.email", "dev@example.com")
	runGitCmd(t, repo, "config", "user.name", "NAV Dev")
	runGitCmd(t, repo, "config", "core.autocrlf", "false")

	// Default config keeps CAL005 enabled (normally requires --symbols-dir).
	writeFile(t, filepath.Join(repo, ".ripside.json"), `{}`)
	objName := "c50940 - Filter Review.txt"
	baseObj := strings.Join([]string{
		"OBJECT Codeunit 50940 Filter Review",
		"{",
		"  CODE",
		"  {",
		"    PROCEDURE RunTest@1();",
		"    VAR",
		"      ItemL@1001 : Record 27;",
		"    BEGIN",
		"      ItemL.SETRANGE(\"No.\", '1000');",
		"    END;",
		"    BEGIN",
		"    END.",
		"  }",
		"}",
	}, "\r\n") + "\r\n"
	writeFile(t, filepath.Join(repo, objName), baseObj)
	runGitCmd(t, repo, "add", ".")
	runGitCmd(t, repo, "commit", "-m", "base")
	baseSHA := strings.TrimSpace(runGitCmd(t, repo, "rev-parse", "HEAD"))

	runGitCmd(t, repo, "checkout", "-b", "feature/filter")
	headObj := strings.Replace(baseObj,
		"      ItemL@1001 : Record 27;\r\n    BEGIN\r\n      ItemL.SETRANGE(\"No.\", '1000');",
		"      UnusedL@1000 : Integer;\r\n      ItemL@1001 : Record 27;\r\n    BEGIN\r\n      ItemL.SETRANGE(\"No.\", 'A..Z');",
		1)
	writeFile(t, filepath.Join(repo, objName), headObj)
	runGitCmd(t, repo, "add", ".")
	runGitCmd(t, repo, "commit", "-m", "mr change")
	headSHA := strings.TrimSpace(runGitCmd(t, repo, "rev-parse", "HEAD"))
	diffOut := runGitCmd(t, repo, "diff", "-U3", baseSHA, headSHA, "--", objName)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/30/merge_requests/9":
			_ = json.NewEncoder(w).Encode(gitlab.MergeRequest{
				IID: 9, TargetBranch: "main", SHA: headSHA,
				DiffRefs: gitlab.DiffRefs{BaseSHA: baseSHA, StartSHA: baseSHA, HeadSHA: headSHA},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/30/merge_requests/9/diffs":
			_ = json.NewEncoder(w).Encode([]gitlab.MRDiff{{OldPath: objName, NewPath: objName, Diff: diffOut}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/30/merge_requests/9/discussions":
			_, _ = w.Write([]byte(`[]`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/30/merge_requests/9/notes":
			_, _ = w.Write([]byte(`[]`))
		default:
			http.Error(w, "unexpected "+r.Method+" "+r.URL.Path, http.StatusNotFound)
		}
	}))
	defer srv.Close()

	// --skip CAL005 bypasses the --symbols-dir requirement; --only CAL053 runs only CAL053.
	jsonOut := filepath.Join(t.TempDir(), "filtered.json")
	var stdout, stderr bytes.Buffer
	code := Run([]string{
		"gitlab-review",
		"--repo", repo,
		"--git-base", baseSHA,
		"--git-head", headSHA,
		"--only", "CAL053",
		"--dry-run",
		"--json-out", jsonOut,
		"--gitlab-url", srv.URL,
		"--token", "tok",
		"--project-id", "30",
		"--mr-iid", "9",
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("gitlab-review --only CAL053 exit=%d, want 0 (stdout=%s stderr=%s)", code, stdout.String(), stderr.String())
	}
	raw, err := os.ReadFile(jsonOut)
	if err != nil {
		t.Fatal(err)
	}
	rep, err := report.ParseJSON(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Findings) != 1 || rep.Findings[0].Rule != config.RuleSetRangeFilter {
		t.Fatalf("expected only CAL053 finding, got %+v", rep.Findings)
	}

	stdout.Reset()
	stderr.Reset()
	code = Run([]string{
		"gitlab-review",
		"--repo", repo,
		"--git-base", baseSHA,
		"--git-head", headSHA,
		"--skip", "CAL005",
		"--dry-run",
		"--gitlab-url", srv.URL,
		"--token", "tok",
		"--project-id", "30",
		"--mr-iid", "9",
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("gitlab-review --skip CAL005 without --symbols-dir exit=%d, want 0 (stdout=%s stderr=%s)", code, stdout.String(), stderr.String())
	}
}
