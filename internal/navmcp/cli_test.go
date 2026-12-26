package navmcp

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"prereviewcal/internal/i18n"
)

func TestHelpPrintsUsageAndExitsOK(t *testing.T) {
	want := i18n.Format(i18n.DefaultLang, i18n.MsgNavMCPUsage)
	for _, arg := range []string{"--help", "-h"} {
		var out, errb bytes.Buffer
		if code := Run(context.Background(), []string{arg}, strings.NewReader(""), &out, &errb); code != ExitOK {
			t.Fatalf("%s: exit %d, want %d; stderr %q", arg, code, ExitOK, errb.String())
		}
		if strings.TrimSpace(out.String()) != want {
			t.Fatalf("%s printed %q, want the usage text", arg, out.String())
		}
	}
}

func TestApprovePlanEmptyIsUsageAndNeverServes(t *testing.T) {
	for _, args := range [][]string{{"--approve-plan", ""}, {"--approve-plan="}} {
		var out, errb bytes.Buffer
		in := strings.NewReader(initReq + "\n" + initDone + "\n")
		if code := Run(context.Background(), args, in, &out, &errb); code != ExitUsage {
			t.Fatalf("%q: exit %d, want %d", args, code, ExitUsage)
		}
		if out.Len() != 0 {
			t.Fatalf("%q started the protocol: %q", args, out.String())
		}
	}
}

func TestParseArgsRejectsMalformedLaunches(t *testing.T) {
	id := planA
	cases := map[string][]string{
		"duplicate flag":            {"--workspace", "a", "--workspace", "b"},
		"duplicate in equals form":  {"--workspace=a", "--workspace", "b"},
		"approve with access":       {"--approve-plan", id, "--access", "full"},
		"approve with overwrite":    {"--approve-plan", id, "--allow-overwrite"},
		"missing value before flag": {"--workspace", "--config", "x"},
		"missing trailing value":    {"--config"},
		"switch with a value":       {"--allow-overwrite=yes"},
		"help with a value":         {"--help=x"},
		"unknown positional":        {"full"},
	}
	for name, args := range cases {
		if _, err := parseArgs(args); exitCodeOf(err) != ExitUsage {
			t.Errorf("%s: %q accepted (err %v)", name, args, err)
		}
	}
}

func TestParseArgsAcceptsEqualsSyntax(t *testing.T) {
	l, err := parseArgs([]string{"--workspace=/ws", "--config", "/cfg.json", "--access=write", "--allow-overwrite"})
	if err != nil {
		t.Fatal(err)
	}
	if l.workspace != "/ws" || l.configPath != "/cfg.json" || l.access != "write" || !l.allowOverwrite || l.approvePlanSet || l.help {
		t.Fatalf("parsed %+v", l)
	}
	l, err = parseArgs([]string{"--approve-plan=" + planA, "--workspace", "/ws"})
	if err != nil || !l.approvePlanSet || l.approvePlan != planA {
		t.Fatalf("approve-plan: %+v, %v", l, err)
	}
}

func TestRunAcceptsEqualsSyntax(t *testing.T) {
	isolateState(t)
	repo := gitRepo(t)
	cfg := trustedConfig(t, t.TempDir(), fakeFinsql(t))
	in := strings.Join([]string{initReq, initDone, `{"jsonrpc":"2.0","id":"l","method":"tools/list"}`}, "\n") + "\n"
	var out, errb bytes.Buffer
	if code := Run(context.Background(), []string{"--workspace=" + repo, "--config=" + cfg}, strings.NewReader(in), &out, &errb); code != ExitOK {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	if names := toolNames(t, decodeAll(t, out.Bytes()), "l"); len(names) != len(readNames) {
		t.Fatalf("tools %v", names)
	}
}

func TestRunRefusesWindowsDevicePaths(t *testing.T) {
	isolateState(t)
	repo := gitRepo(t)
	fin := fakeFinsql(t)
	cfg := trustedConfig(t, t.TempDir(), fin)
	deviceCfg := trustedConfig(t, t.TempDir(), `\\?\`+fin)
	cases := map[string][]string{
		"extended-length workspace":     {"--workspace", `\\?\` + repo, "--config", cfg},
		"extended-length configuration": {"--workspace", repo, "--config", `\\?\` + cfg},
		"device namespace workspace":    {"--workspace", `\\.\` + repo, "--config", cfg},
		"extended-length finsql path":   {"--workspace", repo, "--config", deviceCfg},
	}
	for name, args := range cases {
		var out, errb bytes.Buffer
		if code := Run(context.Background(), args, strings.NewReader(""), &out, &errb); code != ExitUsage {
			t.Errorf("%s: exit %d, want %d; stderr %q", name, code, ExitUsage, errb.String())
		}
		if out.Len() != 0 {
			t.Errorf("%s: protocol output %q", name, out.String())
		}
	}
}

func TestDevicePathDetection(t *testing.T) {
	for _, p := range []string{`\\?\C:\ws`, `//?/C:/ws`, `\\.\C:`, `\??\C:\ws`} {
		if !devicePath(p) {
			t.Errorf("%q not detected", p)
		}
	}
	for _, p := range []string{`C:\ws`, `\\server\share\ws`, `/home/ws`} {
		if devicePath(p) {
			t.Errorf("%q detected as a device path", p)
		}
	}
}

// linkDir makes link name target. Symbolic links usually need a privilege that
// Windows does not grant by default, so a directory junction is the fallback.
func linkDir(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err == nil {
		return
	}
	if runtime.GOOS == "windows" {
		out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput()
		if err == nil {
			return
		}
		t.Logf("mklink /J: %v: %s", err, out)
	}
	t.Skip("this system cannot create directory links")
}

func TestInsideDirComparesResolvedPaths(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	sub := filepath.Join(root, "sub")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	cases := map[string]struct {
		path string
		want bool
	}{
		"root itself":              {root, true},
		"subdirectory":             {sub, true},
		"missing below root":       {filepath.Join(sub, "missing"), true},
		"sibling sharing a prefix": {root + "x", false},
		"parent of root":           {filepath.Dir(root), false},
		"unrelated directory":      {outside, false},
	}
	for name, c := range cases {
		if got := insideDir(root, c.path); got != c.want {
			t.Errorf("%s: insideDir = %v, want %v", name, got, c.want)
		}
	}
	if runtime.GOOS == "windows" && !insideDir(root, strings.ToUpper(root)) {
		t.Error("a case-changed spelling of the root is not the root")
	}
	link := filepath.Join(outside, "link")
	linkDir(t, sub, link)
	if !insideDir(root, link) {
		t.Error("a link that leads into the root must count as inside")
	}
}
