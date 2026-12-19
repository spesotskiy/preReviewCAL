package cli

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const coDirtySource = "OBJECT Codeunit 50920 Check Output Dirty\r\n" +
	"{\r\n" +
	"  OBJECT-PROPERTIES\r\n" +
	"  {\r\n" +
	"    Date=01.01.26;\r\n" +
	"    Time=12:00:00;\r\n" +
	"    Version List=TEST;\r\n" +
	"  }\r\n" +
	"  PROPERTIES\r\n" +
	"  {\r\n" +
	"  }\r\n" +
	"  CODE\r\n" +
	"  {\r\n" +
	"    PROCEDURE RunTest@1();\r\n" +
	"    VAR\r\n" +
	"      UnusedL@1000 : Integer;\r\n" +
	"      ItemL@1001 : Record 27;\r\n" +
	"    BEGIN\r\n" +
	"      ItemL.SETRANGE(\"No.\", 'A..Z');\r\n" +
	"    END;\r\n" +
	"    BEGIN\r\n" +
	"    END.\r\n" +
	"  }\r\n" +
	"}\r\n"

const coCleanSource = "OBJECT Codeunit 50921 Check Output Clean\r\n" +
	"{\r\n" +
	"  OBJECT-PROPERTIES\r\n" +
	"  {\r\n" +
	"    Date=01.01.26;\r\n" +
	"    Time=12:00:00;\r\n" +
	"    Version List=TEST;\r\n" +
	"  }\r\n" +
	"  PROPERTIES\r\n" +
	"  {\r\n" +
	"  }\r\n" +
	"  CODE\r\n" +
	"  {\r\n" +
	"    BEGIN\r\n" +
	"    END.\r\n" +
	"  }\r\n" +
	"}\r\n"

const coConfigJSON = `{"rules":{"CAL005":{"enabled":false}}}`

const coPrior = "PRIOR REPORT - must survive a failed run\n"

func coWriteFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func coMustRead(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func coRun(args ...string) (int, []byte, []byte) {
	var stdout, stderr bytes.Buffer
	code := Run(args, &stdout, &stderr)
	return code, stdout.Bytes(), stderr.Bytes()
}

func coAssertNoTemp(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".tmp") {
			t.Fatalf("temporary report %q left behind in %s", e.Name(), dir)
		}
	}
}

func coGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=test", "-c", "user.email=test@example.com"}, args...)...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// coGitRepo creates a repository whose committed object is clean; the caller
// then edits the working tree to make it dirty.
func coGitRepo(t *testing.T, dir, name string) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	coGit(t, dir, "init", "-q")
	target := filepath.Join(dir, name)
	coWriteFile(t, target, []byte(coCleanSource))
	coGit(t, dir, "add", "-A")
	coGit(t, dir, "commit", "-q", "-m", "base")
	return target
}

func TestCheckOutputRefusesInputAliases(t *testing.T) {
	aliases := []struct {
		name  string
		alias func(t *testing.T, dir, input string) string
	}{
		{"same path", func(t *testing.T, dir, input string) string { return input }},
		{"relative path", func(t *testing.T, dir, input string) string {
			t.Chdir(dir)
			return filepath.Base(input)
		}},
		{"path through directory", func(t *testing.T, dir, input string) string {
			if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o755); err != nil {
				t.Fatal(err)
			}
			return dir + string(os.PathSeparator) + "sub" + string(os.PathSeparator) + ".." + string(os.PathSeparator) + filepath.Base(input)
		}},
		{"hard link", func(t *testing.T, dir, input string) string {
			link := filepath.Join(dir, "hard.txt")
			if err := os.Link(input, link); err != nil {
				t.Skipf("hard links unavailable: %v", err)
			}
			return link
		}},
		{"symbolic link", func(t *testing.T, dir, input string) string {
			link := filepath.Join(dir, "symlink.txt")
			if err := os.Symlink(input, link); err != nil {
				t.Skipf("symbolic links unavailable: %v", err)
			}
			return link
		}},
		{"case variant", func(t *testing.T, dir, input string) string {
			if runtime.GOOS != "windows" {
				t.Skip("case-insensitive paths only on Windows")
			}
			return filepath.Join(dir, strings.ToUpper(filepath.Base(input)))
		}},
	}
	for _, tc := range aliases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			cfg := filepath.Join(dir, ".prereviewcal.json")
			coWriteFile(t, cfg, []byte(coConfigJSON))
			input := filepath.Join(dir, "c50920 - Check Output Dirty.txt")
			coWriteFile(t, input, []byte(coDirtySource))
			out := tc.alias(t, dir, input)

			code, stdout, stderr := coRun("check", "--config", cfg, "--format", "json", "--output", out, input)
			if code != 2 {
				t.Fatalf("exit = %d, want 2 (stdout=%q stderr=%q)", code, stdout, stderr)
			}
			if !strings.Contains(string(stderr), "would overwrite") {
				t.Fatalf("stderr = %q, want collision message", stderr)
			}
			if len(stdout) != 0 {
				t.Fatalf("stdout = %q, want empty", stdout)
			}
			if got := coMustRead(t, input); !bytes.Equal(got, []byte(coDirtySource)) {
				t.Fatalf("input was modified:\n%q", got)
			}
		})
	}

	t.Run("config file", func(t *testing.T) {
		dir := t.TempDir()
		cfg := filepath.Join(dir, ".prereviewcal.json")
		coWriteFile(t, cfg, []byte(coConfigJSON))
		input := filepath.Join(dir, "c50920 - Check Output Dirty.txt")
		coWriteFile(t, input, []byte(coDirtySource))

		code, _, stderr := coRun("check", "--config", cfg, "--format", "json", "--output", cfg, input)
		if code != 2 || !strings.Contains(string(stderr), "would overwrite") {
			t.Fatalf("exit = %d, want 2 with collision message (stderr=%q)", code, stderr)
		}
		if got := coMustRead(t, cfg); !bytes.Equal(got, []byte(coConfigJSON)) {
			t.Fatalf("config was modified: %q", got)
		}
		if got := coMustRead(t, input); !bytes.Equal(got, []byte(coDirtySource)) {
			t.Fatalf("input was modified: %q", got)
		}
	})

	t.Run("custom extension file as explicit input", func(t *testing.T) {
		dir := t.TempDir()
		cfg := filepath.Join(dir, ".prereviewcal.json")
		coWriteFile(t, cfg, []byte(`{"rules":{"CAL005":{"enabled":false}},"fileNaming":{"template":"{prefix}{id} - {name}.navobj"}}`))
		input := filepath.Join(dir, "c50920 - Check Output Dirty.navobj")
		coWriteFile(t, input, []byte(coDirtySource))

		code, _, stderr := coRun("check", "--config", cfg, "--format", "codequality", "--output", input, input)
		if code != 2 || !strings.Contains(string(stderr), "would overwrite") {
			t.Fatalf("exit = %d, want 2 with collision message (stderr=%q)", code, stderr)
		}
		if got := coMustRead(t, input); !bytes.Equal(got, []byte(coDirtySource)) {
			t.Fatalf("navobj input was modified: %q", got)
		}
	})

	t.Run("cal file as explicit input is never overwritten", func(t *testing.T) {
		dir := t.TempDir()
		cfg := filepath.Join(dir, ".prereviewcal.json")
		coWriteFile(t, cfg, []byte(coConfigJSON))
		calInput := filepath.Join(dir, "c50920 - Check Output Dirty.cal")
		coWriteFile(t, calInput, []byte(coDirtySource))
		backup := filepath.Join(dir, "c50920 - Check Output Dirty.txt.bak")
		coWriteFile(t, backup, []byte(coDirtySource))

		for _, input := range []string{calInput, backup} {
			code, _, stderr := coRun("check", "--config", cfg, "--format", "codequality", "--output", input, input)
			if code != 2 || !strings.Contains(string(stderr), "would overwrite") {
				t.Fatalf("input %s: exit = %d, want 2 with collision message (stderr=%q)", input, code, stderr)
			}
			if got := coMustRead(t, input); !bytes.Equal(got, []byte(coDirtySource)) {
				t.Fatalf("ignored input %s was modified: %q", input, got)
			}
		}
	})

	t.Run("custom extension files inside directory input", func(t *testing.T) {
		dir := t.TempDir()
		cfg := filepath.Join(dir, ".prereviewcal.json")
		coWriteFile(t, cfg, []byte(`{"rules":{"CAL005":{"enabled":false}},"fileNaming":{"template":"{prefix}{id} - {name}.navobj"}}`))
		objs := filepath.Join(dir, "objs")
		navDirty := filepath.Join(objs, "c50920 - Check Output Dirty.navobj")
		navClean := filepath.Join(objs, "c50921 - Check Output Clean.navobj")
		calObj := filepath.Join(objs, "c50920 - Check Output Dirty.cal")
		txtObj := filepath.Join(objs, "c50920 - Check Output Dirty.txt")
		backupObj := filepath.Join(objs, "c50920 - Check Output Dirty.navobj.bak")
		coWriteFile(t, navDirty, []byte(coDirtySource))
		coWriteFile(t, navClean, []byte(coCleanSource))
		coWriteFile(t, calObj, []byte(coDirtySource))
		coWriteFile(t, txtObj, []byte(coDirtySource))
		coWriteFile(t, backupObj, []byte(coDirtySource))

		for _, out := range []string{navDirty, navClean} {
			code, _, stderr := coRun("check", "--config", cfg, "--format", "json", "--output", out, objs)
			if code != 2 || !strings.Contains(string(stderr), "would overwrite") {
				t.Fatalf("output %s: exit = %d, want 2 with collision message (stderr=%q)", out, code, stderr)
			}
		}
		for _, obj := range []string{navDirty, navClean, calObj, txtObj, backupObj} {
			want := []byte(coDirtySource)
			if obj == navClean {
				want = []byte(coCleanSource)
			}
			if got := coMustRead(t, obj); !bytes.Equal(got, want) {
				t.Fatalf("%s was modified: %q", obj, got)
			}
		}
	})

	t.Run("symbols dir file", func(t *testing.T) {
		dir := t.TempDir()
		cfg := filepath.Join(dir, ".prereviewcal.json")
		coWriteFile(t, cfg, []byte(coConfigJSON))
		input := filepath.Join(dir, "c50920 - Check Output Dirty.txt")
		coWriteFile(t, input, []byte(coDirtySource))
		symDir := filepath.Join(dir, "symbols")
		symFile := filepath.Join(symDir, "t32 - Schema.txt")
		coWriteFile(t, symFile, []byte(coCleanSource))

		code, _, stderr := coRun("check", "--config", cfg, "--symbols-dir", symDir, "--format", "json", "--output", symFile, input)
		if code != 2 || !strings.Contains(string(stderr), "would overwrite") {
			t.Fatalf("exit = %d, want 2 with collision message (stderr=%q)", code, stderr)
		}
		if got := coMustRead(t, symFile); !bytes.Equal(got, []byte(coCleanSource)) {
			t.Fatalf("symbols file was modified: %q", got)
		}
	})

	t.Run("symbols dir file with custom extension", func(t *testing.T) {
		dir := t.TempDir()
		cfg := filepath.Join(dir, ".prereviewcal.json")
		coWriteFile(t, cfg, []byte(`{"rules":{"CAL005":{"enabled":false}},"fileNaming":{"template":"{prefix}{id} - {name}.navobj"}}`))
		input := filepath.Join(dir, "c50920 - Check Output Dirty.navobj")
		coWriteFile(t, input, []byte(coDirtySource))
		symDir := filepath.Join(dir, "symbols")
		symFile := filepath.Join(symDir, "t32 - Schema.navobj")
		ignoredSyn := filepath.Join(symDir, "t32 - Schema.cal")
		coWriteFile(t, symFile, []byte(coCleanSource))
		coWriteFile(t, ignoredSyn, []byte(coCleanSource))

		code, _, stderr := coRun("check", "--config", cfg, "--symbols-dir", symDir, "--format", "json", "--output", symFile, input)
		if code != 2 || !strings.Contains(string(stderr), "would overwrite") {
			t.Fatalf("exit = %d, want 2 with collision message (stderr=%q)", code, stderr)
		}
		for _, path := range []string{symFile, ignoredSyn} {
			if got := coMustRead(t, path); !bytes.Equal(got, []byte(coCleanSource)) {
				t.Fatalf("symbols file %s was modified: %q", path, got)
			}
		}
	})
}

func TestCheckOutputKeepsPriorReportOnFailure(t *testing.T) {
	t.Run("missing target", func(t *testing.T) {
		dir := t.TempDir()
		cfg := filepath.Join(dir, ".prereviewcal.json")
		coWriteFile(t, cfg, []byte(coConfigJSON))
		report := filepath.Join(dir, "report.json")
		coWriteFile(t, report, []byte(coPrior))

		code, stdout, _ := coRun("check", "--config", cfg, "--format", "json", "--output", report, filepath.Join(dir, "missing.txt"))
		if code != 2 {
			t.Fatalf("exit = %d, want 2", code)
		}
		if len(stdout) != 0 {
			t.Fatalf("stdout = %q, want empty", stdout)
		}
		if got := coMustRead(t, report); string(got) != coPrior {
			t.Fatalf("prior report replaced after failure: %q", got)
		}
		coAssertNoTemp(t, dir)
	})

	t.Run("analysis error in git mode", func(t *testing.T) {
		dir := t.TempDir()
		repo := filepath.Join(dir, "repo")
		target := coGitRepo(t, repo, "c50921 - Check Output Clean.txt")
		coWriteFile(t, target, []byte(coDirtySource))
		cfg := filepath.Join(dir, "config.json")
		coWriteFile(t, cfg, []byte(coConfigJSON))
		report := filepath.Join(dir, "report.json")
		coWriteFile(t, report, []byte(coPrior))

		code, stdout, stderr := coRun("check", "--config", cfg, "--git-diff", "--git-base", "no-such-ref-xyz", "--repo", repo, "--format", "json", "--output", report)
		if code != 2 || !strings.Contains(string(stderr), "no-such-ref-xyz") {
			t.Fatalf("exit = %d, want 2 from unresolved base (stderr=%q)", code, stderr)
		}
		if len(stdout) != 0 {
			t.Fatalf("stdout = %q, want empty", stdout)
		}
		if got := coMustRead(t, report); string(got) != coPrior {
			t.Fatalf("prior report replaced after failure: %q", got)
		}
		coAssertNoTemp(t, dir)
	})
}

func TestCheckOutputPublishesReportForExitCodes(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, ".prereviewcal.json")
	coWriteFile(t, cfg, []byte(coConfigJSON))
	dirty := filepath.Join(dir, "dirty", "c50920 - Check Output Dirty.txt")
	coWriteFile(t, dirty, []byte(coDirtySource))
	clean := filepath.Join(dir, "clean", "c50921 - Check Output Clean.txt")
	coWriteFile(t, clean, []byte(coCleanSource))

	cases := []struct {
		name     string
		input    string
		format   string
		extra    []string
		wantCode int
	}{
		{"text dirty", dirty, "text", nil, 1},
		{"text clean", clean, "text", nil, 0},
		{"text dirty diff", dirty, "text", []string{"--diff"}, 1},
		{"json dirty", dirty, "json", nil, 1},
		{"json clean", clean, "json", nil, 0},
		{"codequality dirty", dirty, "codequality", nil, 1},
		{"codequality clean", clean, "codequality", nil, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			base := append([]string{"check", "--config", cfg, "--format", tc.format}, tc.extra...)
			wantCode, wantStdout, wantStderr := coRun(append(base, tc.input)...)
			if wantCode != tc.wantCode {
				t.Fatalf("reference exit = %d, want %d (stderr=%q)", wantCode, tc.wantCode, wantStderr)
			}

			report := filepath.Join(t.TempDir(), "report.out")
			coWriteFile(t, report, []byte(coPrior))
			code, stdout, stderr := coRun(append(base, "--output", report, tc.input)...)
			if code != wantCode {
				t.Fatalf("exit = %d, want %d (stderr=%q)", code, wantCode, stderr)
			}
			if len(stdout) != 0 {
				t.Fatalf("stdout = %q, want empty when --output is set", stdout)
			}
			if !bytes.Equal(stderr, wantStderr) {
				t.Fatalf("stderr = %q, want %q", stderr, wantStderr)
			}
			if got := coMustRead(t, report); !bytes.Equal(got, wantStdout) {
				t.Fatalf("report bytes differ from stdout:\n--- GOT ---\n%q\n--- WANT ---\n%q", got, wantStdout)
			}
			coAssertNoTemp(t, filepath.Dir(report))
		})
	}
}

func TestCheckOutputGitTargetsAreProtected(t *testing.T) {
	t.Run("worktree target", func(t *testing.T) {
		dir := t.TempDir()
		repo := filepath.Join(dir, "repo")
		target := coGitRepo(t, repo, "c50921 - Check Output Clean.txt")
		coWriteFile(t, target, []byte(coDirtySource))
		cfg := filepath.Join(dir, "config.json")
		coWriteFile(t, cfg, []byte(coConfigJSON))

		code, stdout, stderr := coRun("check", "--config", cfg, "--git-diff", "--repo", repo, "--format", "json", "--output", target)
		if code != 2 || !strings.Contains(string(stderr), "would overwrite") {
			t.Fatalf("exit = %d, want 2 with collision message (stdout=%q stderr=%q)", code, stdout, stderr)
		}
		if got := coMustRead(t, target); !bytes.Equal(got, []byte(coDirtySource)) {
			t.Fatalf("worktree target was modified: %q", got)
		}
	})

	t.Run("staged target", func(t *testing.T) {
		dir := t.TempDir()
		repo := filepath.Join(dir, "repo")
		target := coGitRepo(t, repo, "c50921 - Check Output Clean.txt")
		coWriteFile(t, target, []byte(coDirtySource))
		coGit(t, repo, "add", "-A")
		cfg := filepath.Join(dir, "config.json")
		coWriteFile(t, cfg, []byte(coConfigJSON))

		code, _, stderr := coRun("check", "--config", cfg, "--staged", "--repo", repo, "--format", "json", "--output", target)
		if code != 2 || !strings.Contains(string(stderr), "would overwrite") {
			t.Fatalf("exit = %d, want 2 with collision message (stderr=%q)", code, stderr)
		}
		if got := coMustRead(t, target); !bytes.Equal(got, []byte(coDirtySource)) {
			t.Fatalf("staged target was modified: %q", got)
		}
	})

	t.Run("directory output", func(t *testing.T) {
		dir := t.TempDir()
		cfg := filepath.Join(dir, ".prereviewcal.json")
		coWriteFile(t, cfg, []byte(coConfigJSON))
		input := filepath.Join(dir, "c50920 - Check Output Dirty.txt")
		coWriteFile(t, input, []byte(coDirtySource))
		outDir := filepath.Join(dir, "reports")
		if err := os.MkdirAll(outDir, 0o755); err != nil {
			t.Fatal(err)
		}

		code, stdout, _ := coRun("check", "--config", cfg, "--format", "json", "--output", outDir, input)
		if code != 2 {
			t.Fatalf("exit = %d, want 2", code)
		}
		if len(stdout) != 0 {
			t.Fatalf("stdout = %q, want empty", stdout)
		}
		entries, err := os.ReadDir(outDir)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 0 {
			t.Fatalf("directory output gained %d entries", len(entries))
		}
	})
}
