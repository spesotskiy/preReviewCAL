package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/navsync"
)

type navTestEnvelope struct {
	SchemaVersion int             `json:"schemaVersion"`
	Command       string          `json:"command"`
	OK            bool            `json:"ok"`
	Data          json.RawMessage `json:"data"`
	Error         *struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func navTestGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return string(out)
}

func navTestObject(objType string, id int, name, body string) string {
	return fmt.Sprintf("OBJECT %s %d %s\n{\n  // %s\n}\n", objType, id, name, body)
}

// navTestRepo builds a committed temp Git repo (master == HEAD) whose config
// names a fake NAV database. Status/history/not-found paths never query NAV.
func navTestRepo(t *testing.T) (repo, objectRel, objectText, headSHA string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	t.Setenv("PREREVIEWCAL_NAV_DATA_DIR", filepath.Join(t.TempDir(), "navdata"))
	repo = t.TempDir()
	navTestGit(t, repo, "init", "-b", "master")
	navTestGit(t, repo, "config", "user.name", "NAV CLI Test")
	navTestGit(t, repo, "config", "user.email", "navcli@example.com")
	navTestGit(t, repo, "config", "core.autocrlf", "false")
	navTestGit(t, repo, "config", "commit.gpgsign", "false")

	objectRel = config.Default().FileNaming.FormatFilename("Codeunit", 50010, "Demo")
	objectText = navTestObject("Codeunit", 50010, "Demo", "master")
	if err := os.WriteFile(filepath.Join(repo, filepath.FromSlash(objectRel)), []byte(objectText), 0o644); err != nil {
		t.Fatal(err)
	}
	cfgText := `{"language":"enu","finsql":{"servername":"test-server","database":"TESTDB","synchronizeschemachanges":"yes"}}`
	if err := os.WriteFile(filepath.Join(repo, ".prereviewcal.json"), []byte(cfgText), 0o644); err != nil {
		t.Fatal(err)
	}
	navTestGit(t, repo, "add", "-A")
	navTestGit(t, repo, "commit", "-m", "base")
	headSHA = strings.TrimSpace(navTestGit(t, repo, "rev-parse", "HEAD"))
	return repo, objectRel, objectText, headSHA
}

func navTestRun(args ...string) (int, string, string) {
	var stdout, stderr bytes.Buffer
	code := Run(append([]string{"nav"}, args...), &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func TestNavStatusAutoBaseRef(t *testing.T) {
	repo, _, _, _ := navTestRepo(t)
	navTestGit(t, repo, "branch", "-m", "main")
	code, stdout, stderr := navTestRun("status", "--workspace", repo, "--json")
	if code != 0 || !strings.Contains(stdout, `"baseRef":"main"`) {
		t.Fatalf("exit=%d stdout=%s stderr=%s", code, stdout, stderr)
	}
	navTestGit(t, repo, "branch", "-m", "topic")
	code, stdout, stderr = navTestRun("status", "--workspace", repo, "--json")
	env := navTestDecode(t, stdout)
	if code != 2 || env.Error == nil || env.Error.Code != "BASE_REF_UNAVAILABLE" || !strings.Contains(env.Error.Message, "navSync.baseRef") {
		t.Fatalf("exit=%d stdout=%s stderr=%s", code, stdout, stderr)
	}
}

// navTestDecode asserts stdout holds exactly one JSON value and no extra lines.
func navTestDecode(t *testing.T, stdout string) navTestEnvelope {
	t.Helper()
	if trimmed := strings.TrimSpace(stdout); strings.Contains(trimmed, "\n") {
		t.Fatalf("stdout must be a single-line JSON envelope, got:\n%s", stdout)
	}
	dec := json.NewDecoder(strings.NewReader(stdout))
	var env navTestEnvelope
	if err := dec.Decode(&env); err != nil {
		t.Fatalf("decode stdout JSON: %v\n%s", err, stdout)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		t.Fatalf("stdout must contain exactly one JSON structure, extra decode err=%v", err)
	}
	return env
}

func navTestCanonical(t *testing.T, path string) string {
	t.Helper()
	abs, err := filepath.Abs(path)
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Clean(resolved)
}

func navTestAssertUnchanged(t *testing.T, repo, objectRel, objectText string) {
	t.Helper()
	if porcelain := navTestGit(t, repo, "status", "--porcelain"); porcelain != "" {
		t.Fatalf("repo changed:\n%s", porcelain)
	}
	data, err := os.ReadFile(filepath.Join(repo, filepath.FromSlash(objectRel)))
	if err != nil || string(data) != objectText {
		t.Fatalf("object file changed: %q, %v", data, err)
	}
}

func TestNavStatusJSONWithoutNAV(t *testing.T) {
	repo, objectRel, objectText, headSHA := navTestRepo(t)

	code, stdout, stderr := navTestRun("status", "--workspace", repo, "--json")
	if code != 0 {
		t.Fatalf("exit = %d, want 0 (stderr=%s stdout=%s)", code, stderr, stdout)
	}
	if stderr != "" {
		t.Fatalf("stderr = %q, want empty", stderr)
	}
	env := navTestDecode(t, stdout)
	if env.SchemaVersion != 1 || env.Command != "status" || !env.OK || env.Error != nil {
		t.Fatalf("envelope = %+v", env)
	}
	var data map[string]any
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"schemaVersion": float64(1),
		"workspace":     navTestCanonical(t, repo),
		"server":        "test-server",
		"database":      "TESTDB",
		"branch":        "master",
		"dbBranch":      "unknown",
		"baseRef":       "master",
		"baseTipSHA":    headSHA,
		"headSHA":       headSHA,
		"revision":      float64(0),
	}
	if len(data) != len(want) {
		t.Fatalf("status data = %v, want exactly %v", data, want)
	}
	for k, v := range want {
		if data[k] != v {
			t.Errorf("data[%s] = %v, want %v", k, data[k], v)
		}
	}
	navTestAssertUnchanged(t, repo, objectRel, objectText)

	// Text mode stays human-readable on stdout and agrees on the database.
	code, stdout, stderr = navTestRun("status", "--workspace", repo)
	if code != 0 || !strings.Contains(stdout, "database=TESTDB") || !strings.Contains(stdout, "branch=master") {
		t.Fatalf("text status: exit=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	navTestAssertUnchanged(t, repo, objectRel, objectText)
}

func TestNavHistoryEmptyJSON(t *testing.T) {
	repo, objectRel, objectText, _ := navTestRepo(t)

	code, stdout, stderr := navTestRun("history", "--workspace", repo, "--json", "--limit", "5")
	if code != 0 {
		t.Fatalf("exit = %d, want 0 (stderr=%s stdout=%s)", code, stderr, stdout)
	}
	env := navTestDecode(t, stdout)
	if env.SchemaVersion != 1 || env.Command != "history" || !env.OK || env.Error != nil {
		t.Fatalf("envelope = %+v", env)
	}
	if !strings.Contains(string(env.Data), `"items":[]`) {
		t.Fatalf("data = %s, want empty items array", env.Data)
	}
	navTestAssertUnchanged(t, repo, objectRel, objectText)
}

func TestNavNegativePathsWithoutNAV(t *testing.T) {
	repo, objectRel, objectText, _ := navTestRepo(t)
	dataDir := os.Getenv("PREREVIEWCAL_NAV_DATA_DIR")
	planID := strings.Repeat("a", 32)
	ws := []string{"--workspace", repo}

	// Apply without --yes is refused before the service/storage is created.
	code, stdout, stderr := navTestRun(append([]string{"apply", "--plan-id", planID, "--json"}, ws...)...)
	env := navTestDecode(t, stdout)
	if code != 3 || env.OK || env.Error == nil || env.Error.Code != "APPROVAL_REQUIRED" {
		t.Fatalf("apply without --yes: exit=%d env=%+v stderr=%s", code, env, stderr)
	}
	if !strings.Contains(stderr, "APPROVAL_REQUIRED") {
		t.Fatalf("stderr must carry the diagnostic code, got %q", stderr)
	}
	if _, err := os.Stat(dataDir); !os.IsNotExist(err) {
		t.Fatalf("apply without --yes must not create NAV Sync storage (stat err=%v)", err)
	}
	navTestAssertUnchanged(t, repo, objectRel, objectText)

	cases := []struct {
		name    string
		args    []string
		exit    int
		code    string
		command string
		detail  string
	}{
		{"empty selection", []string{"plan", "--mode", "importBranch", "--json"}, 2, "INVALID_REQUEST", "plan", "--all-eligible"},
		{"selection conflict", []string{"plan", "--mode", "importBranch", "--all-eligible", "--object", "Codeunit:50010", "--json"}, 2, "INVALID_REQUEST", "plan", "mutually exclusive"},
		{"invalid mode", []string{"plan", "--mode", "bogus", "--all-eligible", "--json"}, 2, "INVALID_REQUEST", "plan", "invalid mode"},
		{"invalid object", []string{"plan", "--mode", "importBranch", "--object", "Codeunit:abc", "--json"}, 2, "INVALID_REQUEST", "plan", "invalid object"},
		{"duplicate object", []string{"plan", "--mode", "importBranch", "--object", "Codeunit:50010", "--object", "codeunit:50010", "--json"}, 2, "INVALID_REQUEST", "plan", "duplicate"},
		{"resolve outside selection", []string{"plan", "--mode", "importBranch", "--object", "Codeunit:50010", "--resolve", "Page:50011", "--json"}, 2, "INVALID_REQUEST", "plan", "--resolve"},
		{"modified bad value", []string{"plan", "--mode", "importBranch", "--object", "Codeunit:50010", "--modified", "maybe", "--json"}, 2, "INVALID_REQUEST", "plan", "maybe"},
		{"modified not applicable", []string{"plan", "--mode", "restoreBase", "--object", "Codeunit:50010", "--modified", "yes", "--json"}, 2, "INVALID_REQUEST", "plan", "--modified"},
		{"backup id required", []string{"plan", "--mode", "restoreBackup", "--all-eligible", "--json"}, 2, "INVALID_REQUEST", "plan", "--backup-id"},
		{"diff needs one object", []string{"diff", "--json"}, 2, "INVALID_REQUEST", "diff", "exactly one"},
		{"status positional", []string{"status", "--language", "enu", "extra", "--json"}, 2, "INVALID_REQUEST", "status", "positional"},
		{"status mode inapplicable", []string{"status", "--mode", "importBranch", "--json"}, 2, "INVALID_REQUEST", "status", "--mode"},
		{"malformed plan id", []string{"show-plan", "--plan-id", "XYZ", "--json"}, 2, "INVALID_REQUEST", "show-plan", "invalid value"},
		{"unknown command", []string{"bogus", "--json"}, 2, "INVALID_REQUEST", "bogus", ""},
		{"operation not found", []string{"operation", "--operation-id", planID, "--json"}, 2, "NOT_FOUND", "operation", ""},
		{"negative limit", []string{"history", "--limit", "-1", "--json"}, 2, "INVALID_REQUEST", "history", "--limit"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			args := append(append([]string{}, tc.args...), ws...)
			code, stdout, stderr := navTestRun(args...)
			env := navTestDecode(t, stdout)
			if code != tc.exit {
				t.Fatalf("exit = %d, want %d (stderr=%s stdout=%s)", code, tc.exit, stderr, stdout)
			}
			if env.SchemaVersion != 1 || env.Command != tc.command || env.OK || env.Error == nil {
				t.Fatalf("envelope = %+v, want command=%s ok=false with error", env, tc.command)
			}
			if env.Error.Code != tc.code {
				t.Fatalf("error.code = %q, want %q (message=%q)", env.Error.Code, tc.code, env.Error.Message)
			}
			if env.Error.Message == "" {
				t.Fatal("error.message must be localized and non-empty")
			}
			if tc.detail != "" && !strings.Contains(env.Error.Message, tc.detail) {
				t.Fatalf("error.message = %q, want substring %q", env.Error.Message, tc.detail)
			}
			if !strings.Contains(stderr, tc.code) {
				t.Fatalf("stderr %q must carry code %s", stderr, tc.code)
			}
			navTestAssertUnchanged(t, repo, objectRel, objectText)
		})
	}
}

func TestNavStatusRejectsNonRepositoryWorkspace(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PREREVIEWCAL_NAV_DATA_DIR", filepath.Join(t.TempDir(), "navdata"))
	cfgText := `{"language":"enu","finsql":{"servername":"test-server","database":"TESTDB"}}`
	if err := os.WriteFile(filepath.Join(dir, ".prereviewcal.json"), []byte(cfgText), 0o644); err != nil {
		t.Fatal(err)
	}

	code, stdout, stderr := navTestRun("status", "--workspace", dir, "--json")
	env := navTestDecode(t, stdout)
	if code != 2 || env.OK || env.Error == nil || env.Error.Code != "INVALID_GIT" {
		t.Fatalf("exit=%d env=%+v stderr=%s, want 2 INVALID_GIT", code, env, stderr)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Fatalf("non-repo workspace must stay untouched, entries=%v", entries)
	}
}

func TestNavListBackupIDAndExportByIDValidation(t *testing.T) {
	validID := strings.Repeat("a", 32)

	// Unit level: a valid restoreBackup list request carries the backup id.
	opts := &navOpts{mode: navsync.Backup, backupID: validID}
	req, _, _, failure := navValidate("list", opts, map[string]bool{"backup-id": true}, "enu")
	if failure != nil {
		t.Fatalf("list restoreBackup with valid --backup-id rejected: %+v", failure)
	}
	if req.Mode != navsync.Backup || req.BackupID != validID {
		t.Fatalf("list request = %+v, want mode=%s backupID=%s", req, navsync.Backup, validID)
	}

	repo, objectRel, objectText, _ := navTestRepo(t)
	dataDir := os.Getenv("PREREVIEWCAL_NAV_DATA_DIR")
	ws := []string{"--workspace", repo}

	cases := []struct {
		name   string
		args   []string
		detail string
	}{
		{"restoreBackup missing backup-id", []string{"list", "--mode", "restoreBackup", "--json"}, "--backup-id"},
		{"restoreBackup invalid backup-id", []string{"list", "--mode", "restoreBackup", "--backup-id", "XYZ", "--json"}, "XYZ"},
		{"backup-id on importBranch list", []string{"list", "--mode", "importBranch", "--backup-id", validID, "--json"}, "not applicable to mode importBranch"},
		{"exportById without object", []string{"list", "--mode", "exportById", "--json"}, "--object"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, stdout, stderr := navTestRun(append(append([]string{}, tc.args...), ws...)...)
			env := navTestDecode(t, stdout)
			if code != 2 || env.Error == nil || env.Error.Code != "INVALID_REQUEST" {
				t.Fatalf("exit=%d env=%+v stderr=%s, want 2 INVALID_REQUEST", code, env, stderr)
			}
			if !strings.Contains(env.Error.Message, tc.detail) {
				t.Fatalf("error.message = %q, want substring %q", env.Error.Message, tc.detail)
			}
			if _, err := os.Stat(dataDir); !os.IsNotExist(err) {
				t.Fatalf("validation failure must not create NAV Sync storage (stat err=%v)", err)
			}
			navTestAssertUnchanged(t, repo, objectRel, objectText)
		})
	}
}

func TestNavJSONAndLanguageScanners(t *testing.T) {
	jsonCases := []struct {
		name string
		args []string
		want bool
	}{
		{"plain", []string{"--json"}, true},
		{"single dash", []string{"-json"}, true},
		{"last wins false", []string{"--json", "--json=false"}, false},
		{"last wins true", []string{"--json=false", "--json"}, true},
		{"explicit true", []string{"--json=true"}, true},
		{"explicit zero", []string{"--json=0"}, false},
		{"invalid bool", []string{"--json=maybe"}, false},
		{"value of base-ref is not a flag", []string{"--base-ref", "--json"}, false},
		{"value of workspace is not a flag", []string{"--workspace", "--json"}, false},
		{"equals value then flag", []string{"--base-ref=--json", "--json"}, true},
		{"stops at terminator", []string{"--", "--json"}, false},
		{"json after positional", []string{"extra", "--json"}, true},
	}
	for _, tc := range jsonCases {
		t.Run("json/"+tc.name, func(t *testing.T) {
			if got := navJSONRequested(tc.args); got != tc.want {
				t.Fatalf("navJSONRequested(%v) = %v, want %v", tc.args, got, tc.want)
			}
		})
	}

	langCases := []struct {
		name string
		args []string
		want string
	}{
		{"plain", []string{"--language", "rus"}, "rus"},
		{"last wins", []string{"--language", "rus", "--language", "enu"}, "enu"},
		{"equals form", []string{"--language=rus"}, "rus"},
		{"value of base-ref skipped", []string{"--base-ref", "--language", "enu"}, "rus"},
		{"stops at terminator", []string{"--", "--language", "enu"}, "rus"},
		{"invalid last falls back", []string{"--language", "enu", "--language", "bogus"}, "rus"},
	}
	for _, tc := range langCases {
		t.Run("language/"+tc.name, func(t *testing.T) {
			if got := navProvisionalLanguage(tc.args); got != tc.want {
				t.Fatalf("navProvisionalLanguage(%v) = %q, want %q", tc.args, got, tc.want)
			}
		})
	}
}

func TestNavJSONLastWinsIntegration(t *testing.T) {
	repo, _, _, _ := navTestRepo(t)

	code, stdout, stderr := navTestRun("status", "--workspace", repo, "--json", "--json=false")
	if code != 0 {
		t.Fatalf("exit=%d want 0 (stderr=%s stdout=%s)", code, stderr, stdout)
	}
	if trimmed := strings.TrimSpace(stdout); strings.HasPrefix(trimmed, "{") || !strings.Contains(trimmed, "database=TESTDB") {
		t.Fatalf("stdout = %q, want text status (not JSON)", stdout)
	}

	code, stdout, stderr = navTestRun("status", "--workspace", repo, "--json=false", "--json")
	if code != 0 {
		t.Fatalf("exit=%d want 0 (stderr=%s stdout=%s)", code, stderr, stdout)
	}
	env := navTestDecode(t, stdout)
	if !env.OK || env.Command != "status" {
		t.Fatalf("envelope = %+v, want ok status", env)
	}
}

func TestNavConfigLoadErrorDetailSurfaces(t *testing.T) {
	repo, _, _, _ := navTestRepo(t)
	if err := os.WriteFile(filepath.Join(repo, ".prereviewcal.json"), []byte("{broken json"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr := navTestRun("status", "--workspace", repo, "--json")
	env := navTestDecode(t, stdout)
	if code != 2 || env.Error == nil || env.Error.Code != "INVALID_CONFIG" {
		t.Fatalf("exit=%d env=%+v stderr=%s, want 2 INVALID_CONFIG", code, env, stderr)
	}
	if !strings.Contains(env.Error.Message, "invalid character") {
		t.Fatalf("error.message = %q, want config.Load detail containing %q", env.Error.Message, "invalid character")
	}
}

func TestNavRussianInapplicableFlagWording(t *testing.T) {
	repo, _, _, _ := navTestRepo(t)
	cfgText := `{"language":"rus","finsql":{"servername":"test-server","database":"TESTDB"}}`
	if err := os.WriteFile(filepath.Join(repo, ".prereviewcal.json"), []byte(cfgText), 0o644); err != nil {
		t.Fatal(err)
	}

	code, _, stderr := navTestRun("status", "--workspace", repo, "--language", "rus", "--mode", "importBranch")
	if code != 2 {
		t.Fatalf("exit=%d want 2 (stderr=%s)", code, stderr)
	}
	if !strings.Contains(stderr, "неприменим к команде status") {
		t.Fatalf("stderr = %q, want Russian command wording", stderr)
	}
	if strings.Contains(stderr, "command") {
		t.Fatalf("stderr = %q, must not contain English %q", stderr, "command")
	}

	code, _, stderr = navTestRun("plan", "--workspace", repo, "--language", "rus", "--mode", "restoreBase", "--object", "Codeunit:50010", "--modified", "yes")
	if code != 2 {
		t.Fatalf("exit=%d want 2 (stderr=%s)", code, stderr)
	}
	if !strings.Contains(stderr, "неприменим к режиму restoreBase") {
		t.Fatalf("stderr = %q, want Russian mode wording", stderr)
	}
	if strings.Contains(stderr, " mode ") {
		t.Fatalf("stderr = %q, must not contain English %q", stderr, "mode")
	}
}
