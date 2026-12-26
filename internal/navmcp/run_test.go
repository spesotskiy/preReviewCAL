package navmcp

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// isolateState points the NAV Sync data directory at a temporary profile and
// clears the environment overrides that Run must refuse. It returns the profile
// directory, which holds the user configuration directory.
func isolateState(t *testing.T) string {
	t.Helper()
	base := t.TempDir()
	t.Setenv("APPDATA", base)
	t.Setenv("XDG_CONFIG_HOME", base)
	t.Setenv("HOME", base)
	t.Setenv("PREREVIEWCAL_FINSQL", "")
	t.Setenv("PREREVIEWCAL_NAV_DATA_DIR", "")
	return base
}

// gitRepo creates a repository whose master branch is the base and whose
// checked-out branch is feature. It returns the repository root.
func gitRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		full := append([]string{"-C", dir, "-c", "user.name=test", "-c", "user.email=test@example.test", "-c", "commit.gpgsign=false", "-c", "init.defaultBranch=master"}, args...)
		if out, err := exec.Command("git", full...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("base\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	git("add", "README.md")
	git("commit", "-q", "-m", "base")
	git("checkout", "-q", "-b", "feature")
	return dir
}

// trustedConfig writes a configuration file with the given finsql path into dir.
func trustedConfig(t *testing.T, dir, finsqlPath string) string {
	t.Helper()
	data, err := json.Marshal(map[string]any{"finsql": map[string]any{"path": finsqlPath, "servername": "sql-test", "database": "NAV_TEST"}})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "prereviewcal.json")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func fakeFinsql(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "finsql.exe")
	if err := os.WriteFile(p, []byte("not executed"), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestRunRefusesUntrustedLaunch(t *testing.T) {
	isolateState(t)
	repo := gitRepo(t)
	fin := fakeFinsql(t)
	cfg := trustedConfig(t, t.TempDir(), fin)
	inRepo := trustedConfig(t, repo, fin)
	sub := filepath.Join(repo, "sub")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	relFinsql := trustedConfig(t, t.TempDir(), "finsql.exe")
	untrustedExe := trustedConfig(t, t.TempDir(), inRepo)
	outside := t.TempDir()

	cases := []struct {
		name string
		env  map[string]string
		args []string
	}{
		{name: "relative workspace", args: []string{"--workspace", "repo", "--config", cfg}},
		{name: "workspace below the repository root", args: []string{"--workspace", sub, "--config", cfg}},
		{name: "not a repository", args: []string{"--workspace", outside, "--config", cfg}},
		{name: "configuration inside the workspace", args: []string{"--workspace", repo, "--config", inRepo}},
		{name: "relative finsql path", args: []string{"--workspace", repo, "--config", relFinsql}},
		{name: "executable inside workspace", args: []string{"--workspace", repo, "--config", untrustedExe}},
		{name: "missing configuration", args: []string{"--workspace", repo, "--config", filepath.Join(outside, "none.json")}},
		{name: "unknown access level", args: []string{"--workspace", repo, "--config", cfg, "--access", "sql"}},
		{name: "unknown flag", args: []string{"--workspace", repo, "--config", cfg, "--finsql", fin}},
		{name: "finsql override by environment", env: map[string]string{"PREREVIEWCAL_FINSQL": filepath.Join(outside, "evil.exe")}, args: []string{"--workspace", repo, "--config", cfg}},
		{name: "data directory override by environment", env: map[string]string{"PREREVIEWCAL_NAV_DATA_DIR": repo}, args: []string{"--workspace", repo, "--config", cfg}},
		{name: "malformed approval id", args: []string{"--workspace", repo, "--config", cfg, "--approve-plan", "../x"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			for k, v := range c.env {
				t.Setenv(k, v)
			}
			var out, errb bytes.Buffer
			code := Run(context.Background(), c.args, strings.NewReader(""), &out, &errb)
			if code != ExitUsage {
				t.Fatalf("exit %d, want %d; stderr %q", code, ExitUsage, errb.String())
			}
			if out.Len() != 0 {
				t.Fatalf("refused launch wrote protocol output: %q", out.String())
			}
			if errb.Len() == 0 {
				t.Fatal("refusal has no message")
			}
		})
	}
}

func TestRunServesRealServiceOverStdio(t *testing.T) {
	isolateState(t)
	repo := gitRepo(t)
	cfg := trustedConfig(t, t.TempDir(), fakeFinsql(t))
	missing := strings.Repeat("0", 32)
	in := strings.Join([]string{
		initReq,
		initDone,
		`{"jsonrpc":"2.0","id":"l","method":"tools/list"}`,
		call("s", "nav_get_status", `{}`),
		call("h", "nav_get_history", `{}`),
		call("o", "nav_get_operation", `{"operationId":"`+missing+`"}`),
		call("x", "nav_apply_plan", `{"planId":"`+missing+`"}`),
	}, "\n") + "\n"
	var out, errb bytes.Buffer
	if code := Run(context.Background(), []string{"--workspace", repo, "--config", cfg}, strings.NewReader(in), &out, &errb); code != ExitOK {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	msgs := decodeAll(t, out.Bytes())

	if names := toolNames(t, msgs, "l"); len(names) != len(readNames) {
		t.Fatalf("read-only session lists %v", names)
	}
	status, isErr := toolResult(t, msgs, "s")
	if isErr || status["branch"] != "feature" || status["baseRef"] != "master" {
		t.Fatalf("status: %v", status)
	}
	history, isErr := toolResult(t, msgs, "h")
	if isErr || len(history["operations"].([]any)) != 0 {
		t.Fatalf("history: %v", history)
	}
	if sc, isErr := toolResult(t, msgs, "o"); !isErr || sc["code"] != "NOT_FOUND" {
		t.Fatalf("unknown operation: %v", sc)
	}
	if e := response(t, msgs, "x")["error"]; e == nil {
		t.Fatal("nav_apply_plan is visible to a read-only session")
	}
}
