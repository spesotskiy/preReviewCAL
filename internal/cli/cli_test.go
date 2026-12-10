package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func repoRootForTest(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Clean(filepath.Join(wd, "..", ".."))
}

func TestCLIFixCheckAndDiff(t *testing.T) {
	tmp := t.TempDir()
	root := repoRootForTest(t)

	// Copy symbols Table 32 and a dirty Codeunit into tmp.
	tabBytes, err := os.ReadFile(filepath.Join(root, "testdata", "symbols", "t32 - Item Ledger Entry.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "t32 - Item Ledger Entry.txt"), tabBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	inBytes, err := os.ReadFile(filepath.Join(root, "testdata", "cases", "cal005_no_with", "input", "c50005 - No With.txt"))
	if err != nil {
		t.Fatal(err)
	}
	expBytes, err := os.ReadFile(filepath.Join(root, "testdata", "cases", "cal005_no_with", "expected", "c50005 - No With.txt"))
	if err != nil {
		t.Fatal(err)
	}
	targetFile := filepath.Join(tmp, "c50005 - No With.txt")
	if err := os.WriteFile(targetFile, inBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	// Config with CAL005 disabled: --symbols-dir must not be required.
	noWithOffCfg := filepath.Join(tmp, "no-with-off.json")
	if err := os.WriteFile(noWithOffCfg, []byte(`{"rules":{"CAL005":{"enabled":false}}}`), 0o644); err != nil {
		t.Fatal(err)
	}

	// 0. Task 1.3: without --symbols-dir (and without config symbolsDir) CAL005 must refuse to run.
	var stdout, stderr bytes.Buffer
	code := Run([]string{"check", targetFile}, &stdout, &stderr)
	if code != 2 {
		t.Fatalf("check without --symbols-dir exit code = %d, want 2 (stderr=%s)", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "--symbols-dir is required") {
		t.Fatalf("expected clear --symbols-dir error, got stderr=%s", stderr.String())
	}

	// 1. check returns exit code 1 on dirty file.
	stdout.Reset()
	stderr.Reset()
	code = Run([]string{"check", "--symbols-dir", tmp, targetFile}, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("check exit code = %d, want 1 (stdout=%s stderr=%s)", code, stdout.String(), stderr.String())
	}

	// 2. fix --diff prints unified diff without modifying file.
	stdout.Reset()
	stderr.Reset()
	code = Run([]string{"fix", "--symbols-dir", tmp, "--diff", targetFile}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("fix --diff exit code = %d, want 0 (stderr=%s)", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "-      WITH ItemLedgEntryL DO BEGIN") {
		t.Fatalf("expected diff output, got:\n%s", stdout.String())
	}
	afterDryRun, _ := os.ReadFile(targetFile)
	if !bytes.Equal(afterDryRun, inBytes) {
		t.Fatalf("fix --diff must not modify file on disk")
	}

	// 3. fix updates file on disk to match expected.
	stdout.Reset()
	stderr.Reset()
	code = Run([]string{"fix", "--symbols-dir", tmp, targetFile}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("fix exit code = %d, want 0 (stderr=%s)", code, stderr.String())
	}
	afterFix, _ := os.ReadFile(targetFile)
	if !bytes.Equal(afterFix, expBytes) {
		t.Fatalf("fixed file mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", string(afterFix), string(expBytes))
	}

	// 4. check now returns exit code 0!
	stdout.Reset()
	stderr.Reset()
	code = Run([]string{"check", "--symbols-dir", tmp, targetFile}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("check after fix exit code = %d, want 0 (stdout=%s stderr=%s)", code, stdout.String(), stderr.String())
	}

	// 5. CAL005 disabled in config: running WITHOUT --symbols-dir is allowed again.
	stdout.Reset()
	stderr.Reset()
	code = Run([]string{"check", "--config", noWithOffCfg, targetFile}, &stdout, &stderr)
	if code == 2 {
		t.Fatalf("with CAL005 disabled, missing --symbols-dir must not abort (stderr=%s)", stderr.String())
	}
}

const cliConflictObject = `OBJECT Codeunit 50033 CLI Conflict
{
  OBJECT-PROPERTIES
  {
    Date=28.11.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    VAR
      WorkDate@1000 : Date;

    PROCEDURE Touch@1(ValueP@1000 : Code[10]);
    BEGIN
      IF WorkDate = 0D THEN
        WorkDate := TODAY();
      MESSAGE('%1', ValueP);
    END;

    BEGIN
    END.
  }
}
`

// Review fix 4: fixed warnings (conflict renames) must be visible in plain 'fix'
// output without --verbose, and must not change the exit code.
func TestCLIFixedWarningVisible(t *testing.T) {
	tmp := t.TempDir()
	root := repoRootForTest(t)
	tabBytes, err := os.ReadFile(filepath.Join(root, "testdata", "symbols", "t32 - Item Ledger Entry.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "t32 - Item Ledger Entry.txt"), tabBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(tmp, "c50033 - CLI Conflict.txt")
	if err := os.WriteFile(target, []byte(cliConflictObject), 0o644); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	code := Run([]string{"fix", "--symbols-dir", tmp, target}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("fix exit=%d want 0 (stderr=%s)", code, stderr.String())
	}
	// Default output language is rus now: fixed-warning status is localized.
	if !strings.Contains(stdout.String(), "(исправлено, предупреждение)") {
		t.Fatalf("expected visible fixed-warning (rus default), got stdout=%q", stdout.String())
	}
	if !strings.Contains(stdout.String(), "WorkDateG") {
		t.Fatalf("expected rename report, got stdout=%q", stdout.String())
	}

	// --language enu restores the English "(fixed, warn)" rendering.
	if err := os.WriteFile(target, []byte(cliConflictObject), 0o644); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	code = Run([]string{"fix", "--language", "enu", "--symbols-dir", tmp, target}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("fix --language enu exit=%d want 0 (stderr=%s)", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "(fixed, warn)") {
		t.Fatalf("expected visible fixed-warning (enu), got stdout=%q", stdout.String())
	}
}

// Review fix 6: a relative "symbolsDir" in .prereviewcal.json must resolve against
// the config file's directory, not the process CWD.
func TestCLIRelativeConfigSymbolsDir(t *testing.T) {
	tmp := t.TempDir()
	root := repoRootForTest(t)
	objects := filepath.Join(tmp, "objects")
	if err := os.MkdirAll(objects, 0o755); err != nil {
		t.Fatal(err)
	}
	tabBytes, err := os.ReadFile(filepath.Join(root, "testdata", "symbols", "t32 - Item Ledger Entry.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(objects, "t32 - Item Ledger Entry.txt"), tabBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, ".prereviewcal.json"), []byte(`{"symbolsDir":"objects"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	inBytes, err := os.ReadFile(filepath.Join(root, "testdata", "cases", "cal005_no_with", "input", "c50005 - No With.txt"))
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(tmp, "c50005 - No With.txt")
	if err := os.WriteFile(target, inBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	// No --symbols-dir flag: must be satisfied by config symbolsDir (relative).
	var stdout, stderr bytes.Buffer
	code := Run([]string{"fix", target}, &stdout, &stderr)
	if code == 2 {
		t.Fatalf("relative config symbolsDir must satisfy the requirement (stderr=%s)", stderr.String())
	}
	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), `ItemLedgEntryL.SETRANGE("Item No.", ItemNoP);`) {
		t.Fatalf("WITH must be expanded using schemas from the relative config dir, got:\n%s", string(got))
	}
}

const langFlagObject = `OBJECT Codeunit 50930 Language Flag Test
{
  OBJECT-PROPERTIES
  {
    Date=01.01.26;
    Time=12:00:00;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE RunTest@1();
    VAR
      UnusedL@1000 : Integer;
      ItemL@1001 : Record 27;
    BEGIN
      ItemL.SETRANGE("No.", 'A..Z');
    END;
    BEGIN
    END.
  }
}
`

// Wave 3: --language flag + top-level "language" config drive terminal report
// localization (rus is the default now), with the CLI flag overriding config.
func TestCLILanguageFlagAndConfig(t *testing.T) {
	tmp := t.TempDir()
	root := repoRootForTest(t)

	objects := filepath.Join(tmp, "objects")
	if err := os.MkdirAll(objects, 0o755); err != nil {
		t.Fatal(err)
	}
	tabBytes, err := os.ReadFile(filepath.Join(root, "testdata", "symbols", "t32 - Item Ledger Entry.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(objects, "t32 - Item Ledger Entry.txt"), tabBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	target := filepath.Join(tmp, "c50930 - Language Flag Test.txt")
	writeDirty := func() {
		src := strings.ReplaceAll(langFlagObject, "\n", "\r\n")
		if err := os.WriteFile(target, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	scenarios := []struct {
		name     string
		cfgLang  string // "" -> no "language" key in config at all
		cliArgs  []string
		wantRUS  bool
	}{
		{"default_no_config_language", "", nil, true},
		{"config_enu", "enu", nil, false},
		{"cli_enu_overrides_config_rus", "rus", []string{"--language", "enu"}, false},
		{"cli_rus_overrides_config_enu", "enu", []string{"--language", "rus"}, true},
	}
	for _, sc := range scenarios {
		t.Run(sc.name, func(t *testing.T) {
			langJSON := ""
			if sc.cfgLang != "" {
				langJSON = `"language": "` + sc.cfgLang + `", `
			}
			cfgPath := filepath.Join(tmp, ".prereviewcal.json")
			if err := os.WriteFile(cfgPath, []byte(`{`+langJSON+`"symbolsDir": "objects"}`), 0o644); err != nil {
				t.Fatal(err)
			}
			rusEnu := func(rus, enu string) string {
				if sc.wantRUS {
					return rus
				}
				return enu
			}

			// check: localized diagnostic line + "needs fix" status line.
			writeDirty()
			var stdout, stderr bytes.Buffer
			args := append([]string{"check", "--config", cfgPath}, sc.cliArgs...)
			code := Run(append(args, target), &stdout, &stderr)
			if code != 1 {
				t.Fatalf("check exit=%d want 1 (stdout=%s stderr=%s)", code, stdout.String(), stderr.String())
			}
			out := stdout.String()
			if !strings.Contains(out, rusEnu("строка ", "line ")) {
				t.Fatalf("check diagnostics must be %q, got:\n%s", rusEnu("rus", "enu"), out)
			}
			if !strings.Contains(out, rusEnu("требует исправления:", "needs fix:")) {
				t.Fatalf("check needs-fix status must be %q, got:\n%s", rusEnu("rus", "enu"), out)
			}

			// fix: localized "fixed" status line.
			writeDirty()
			stdout.Reset()
			stderr.Reset()
			args = append([]string{"fix", "--config", cfgPath}, sc.cliArgs...)
			code = Run(append(args, target), &stdout, &stderr)
			if code != 0 {
				t.Fatalf("fix exit=%d want 0 (stdout=%s stderr=%s)", code, stdout.String(), stderr.String())
			}
			if !strings.Contains(stdout.String(), rusEnu("исправлен:", "fixed ")) {
				t.Fatalf("fix status must be %q, got:\n%s", rusEnu("rus", "enu"), stdout.String())
			}
		})
	}

	// Invalid --language value aborts with exit code 2.
	var stdout, stderr bytes.Buffer
	code := Run([]string{"check", "--language", "fr", target}, &stdout, &stderr)
	if code != 2 {
		t.Fatalf("check --language fr exit=%d want 2 (stderr=%s)", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), `--language must be "rus" or "enu"`) {
		t.Fatalf("expected --language error, got stderr=%s", stderr.String())
	}
}
