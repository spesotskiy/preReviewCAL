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
		name    string
		cfgLang string // "" -> no "language" key in config at all
		cliArgs []string
		wantRUS bool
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

const problemVsFixObject = `OBJECT Codeunit 50941 Problem Vs Fix
{
  OBJECT-PROPERTIES
  {
    Date=01.01.25;
    Time=12:00:00;
  }
  PROPERTIES
  {
    OnRun=BEGIN
          END;

  }
  CODE
  {
    VAR
      GlobalUsed@1000 : Integer;

    PROCEDURE RunDemo@1();
    VAR
      MsgTxt@1000 : TextConst 'ENU=Hello;RUS=Privet';
      UnusedVar@1001 : Integer;
      Count@1002 : Integer;
    BEGIN
      Count := 1;
      GlobalUsed := Count;
      MESSAGE(MsgTxt);
    END;

    BEGIN
    END.
  }
}
`

func TestCLIProblemVsFixWordingAndStatusTags(t *testing.T) {
	tmp := t.TempDir()
	symDir := filepath.Join(tmp, "symbols")
	if err := os.MkdirAll(symDir, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(tmp, "c50941 - Problem Vs Fix.txt")
	writeDirty := func() {
		if err := os.WriteFile(target, []byte(problemVsFixObject), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	type expectation struct {
		lang           string
		langArgs       []string
		fixableTag     string
		fixedTag       string
		problemSubstrs []string
		appliedSubstrs []string
	}
	cases := []expectation{
		{
			lang:       "rus",
			langArgs:   nil,
			fixableTag: "(автоисправление)",
			fixedTag:   "(исправлено)",
			problemSubstrs: []string{
				"обнаружена неиспользуемая переменная 'UnusedVar'",
				"локальная TextConst 'MsgTxt' должна быть в глобальном VAR",
				"локальная переменная 'Count' не имеет суффикса 'L' (переименовать в 'CountL')",
			},
			appliedSubstrs: []string{
				"удалена неиспользуемая переменная 'UnusedVar'",
				"локальный TextConst 'MsgTxt' перемещён в глобальный VAR",
				"локальная переменная 'Count' переименована в 'CountL'",
			},
		},
		{
			lang:       "enu",
			langArgs:   []string{"--language", "enu"},
			fixableTag: "(fixable)",
			fixedTag:   "(fixed)",
			problemSubstrs: []string{
				"unused variable 'UnusedVar'",
				"local TextConst 'MsgTxt' must be declared in global VAR",
				"local variable 'Count' is missing suffix 'L' (rename to 'CountL')",
			},
			appliedSubstrs: []string{
				"removed unused variable 'UnusedVar'",
				"moved local TextConst 'MsgTxt' to global VAR",
				"renamed local variable 'Count' to 'CountL'",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.lang, func(t *testing.T) {
			// 1. check --verbose: must show present-tense problem wording & fixable tag.
			writeDirty()
			var stdout, stderr bytes.Buffer
			args := append([]string{"check", "--verbose", "--symbols-dir", symDir}, tc.langArgs...)
			code := Run(append(args, target), &stdout, &stderr)
			if code != 1 {
				t.Fatalf("check exit=%d want 1 (stderr=%s)", code, stderr.String())
			}
			checkOut := stdout.String()
			if !strings.Contains(checkOut, tc.fixableTag) || strings.Contains(checkOut, tc.fixedTag) {
				t.Fatalf("check must use %q and not %q, got:\n%s", tc.fixableTag, tc.fixedTag, checkOut)
			}
			for _, sub := range tc.problemSubstrs {
				want := tc.fixableTag + " " + sub
				if !strings.Contains(checkOut, want) {
					t.Fatalf("check output missing %q, got:\n%s", want, checkOut)
				}
			}
			for _, sub := range tc.appliedSubstrs {
				if strings.Contains(checkOut, sub) {
					t.Fatalf("check output must not contain past-tense %q, got:\n%s", sub, checkOut)
				}
			}

			// 2. fix --diff --verbose (dry-run): behaves like check (files untouched).
			writeDirty()
			stdout.Reset()
			stderr.Reset()
			args = append([]string{"fix", "--diff", "--verbose", "--symbols-dir", symDir}, tc.langArgs...)
			code = Run(append(args, target), &stdout, &stderr)
			if code != 0 {
				t.Fatalf("fix --diff exit=%d want 0 (stderr=%s)", code, stderr.String())
			}
			diffOut := stderr.String()
			if !strings.Contains(diffOut, tc.fixableTag) || strings.Contains(diffOut, tc.fixedTag) {
				t.Fatalf("fix --diff must use %q and not %q, got:\n%s", tc.fixableTag, tc.fixedTag, diffOut)
			}
			if !strings.HasPrefix(stdout.String(), "--- ") || strings.Contains(stdout.String(), tc.fixableTag) {
				t.Fatalf("fix --diff stdout must be patch-only, got:\n%s", stdout.String())
			}
			for _, sub := range tc.problemSubstrs {
				want := tc.fixableTag + " " + sub
				if !strings.Contains(diffOut, want) {
					t.Fatalf("fix --diff output missing %q, got:\n%s", want, diffOut)
				}
			}

			// 3. fix --verbose (applied): must show past-tense applied wording & fixed tag.
			writeDirty()
			stdout.Reset()
			stderr.Reset()
			args = append([]string{"fix", "--verbose", "--symbols-dir", symDir}, tc.langArgs...)
			code = Run(append(args, target), &stdout, &stderr)
			if code != 0 {
				t.Fatalf("fix exit=%d want 0 (stderr=%s)", code, stderr.String())
			}
			fixOut := stdout.String()
			if !strings.Contains(fixOut, tc.fixedTag) || strings.Contains(fixOut, tc.fixableTag) {
				t.Fatalf("fix must use %q and not %q, got:\n%s", tc.fixedTag, tc.fixableTag, fixOut)
			}
			for _, sub := range tc.appliedSubstrs {
				want := tc.fixedTag + " " + sub
				if !strings.Contains(fixOut, want) {
					t.Fatalf("fix output missing %q, got:\n%s", want, fixOut)
				}
			}
			for _, sub := range tc.problemSubstrs {
				bad := tc.fixedTag + " " + sub
				if strings.Contains(fixOut, bad) {
					t.Fatalf("fix output must not contain pre-fix wording %q, got:\n%s", bad, fixOut)
				}
			}
		})
	}
}

// ============================================================================
// --only / --skip rule filtering for 'fix' and 'check'.
// ============================================================================

// onlySkipDirtyObject violates CAL001 (unused local var UnusedCalcL) and
// CAL033 (lowercase declaration/statement keywords var/begin/end/if/then) at
// the same time. Variables already carry the L/P suffixes so CAL002/CAL003
// stay silent, keeping the assertions tight.
const onlySkipDirtyObject = `OBJECT Codeunit 50061 Only Skip Filter
{
  OBJECT-PROPERTIES
  {
    Date=12.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    procedure FilterThing@1(ValueP@1000 : Integer);
    var
      UnusedCalcL@1001 : Integer;
      ResultL@1002 : Integer;
    begin
      ResultL := ValueP + 1;
      if ResultL > 1024 then
        ResultL := 1024;
    end;

    BEGIN
    END.
  }
}
`

// assertCAL033FixedCAL001Intact checks that the keywords were uppercased
// (CAL033 applied) while the unused local variable survived (CAL001 NOT run).
func assertCAL033FixedCAL001Intact(t *testing.T, content, ctx string) {
	t.Helper()
	for _, kw := range []string{"begin", "end;", "var\n", " if ", " then"} {
		if strings.Contains(content, kw) {
			t.Fatalf("%s: CAL033 keyword %q must have been uppercased, got:\n%s", ctx, kw, content)
		}
	}
	if !strings.Contains(content, "    BEGIN\n") || !strings.Contains(content, "    END;") {
		t.Fatalf("%s: expected uppercase BEGIN/END in procedure body, got:\n%s", ctx, content)
	}
	if !strings.Contains(content, "UnusedCalcL@1001 : Integer;") {
		t.Fatalf("%s: CAL001 must NOT have removed the unused local variable, got:\n%s", ctx, content)
	}
}

// fix --only CAL033 on the default config (CAL005 enabled!) without
// --symbols-dir: the filter must disable CAL005 before the symbols-dir gate.
func TestCLIFixOnlySkipsSymbolsDirRequirement(t *testing.T) {
	tmp := t.TempDir()
	target := filepath.Join(tmp, "c50061 - Only Skip Filter.txt")
	writeFile(t, target, onlySkipDirtyObject)

	var stdout, stderr bytes.Buffer
	code := Run([]string{"fix", "--only", "CAL033", target}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("fix --only CAL033 exit=%d want 0 (stderr=%s)", code, stderr.String())
	}
	if strings.Contains(stderr.String(), "--symbols-dir") {
		t.Fatalf("--only CAL033 must not require --symbols-dir (stderr=%s)", stderr.String())
	}
	assertCAL033FixedCAL001Intact(t, readFile(t, target), "fix --only CAL033")
}

// fix --skip CAL005,CAL001 without --symbols-dir: same invariant for --skip.
func TestCLIFixSkipWithoutSymbolsDir(t *testing.T) {
	tmp := t.TempDir()
	target := filepath.Join(tmp, "c50061 - Only Skip Filter.txt")
	writeFile(t, target, onlySkipDirtyObject)

	var stdout, stderr bytes.Buffer
	code := Run([]string{"fix", "--skip", "CAL005,CAL001", target}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("fix --skip CAL005,CAL001 exit=%d want 0 (stderr=%s)", code, stderr.String())
	}
	if strings.Contains(stderr.String(), "--symbols-dir") {
		t.Fatalf("--skip CAL005 must not require --symbols-dir (stderr=%s)", stderr.String())
	}
	assertCAL033FixedCAL001Intact(t, readFile(t, target), "fix --skip CAL005,CAL001")
}

func TestCLICheckOnlySkipRuleFilter(t *testing.T) {
	tmp := t.TempDir()
	target := filepath.Join(tmp, "c50061 - Only Skip Filter.txt")

	// 1. check --only CAL001: reports CAL001, never CAL033; no --symbols-dir needed.
	writeFile(t, target, onlySkipDirtyObject)
	var stdout, stderr bytes.Buffer
	code := Run([]string{"check", "--verbose", "--only", "CAL001", target}, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("check --only CAL001 exit=%d want 1 (stdout=%s stderr=%s)", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), "CAL001") {
		t.Fatalf("check --only CAL001 must report CAL001, got stdout:\n%s", stdout.String())
	}
	if strings.Contains(stdout.String(), "CAL033") {
		t.Fatalf("check --only CAL001 must not mention CAL033, got stdout:\n%s", stdout.String())
	}

	// 2. check --skip CAL001,CAL005: reports CAL033, never CAL001.
	stdout.Reset()
	stderr.Reset()
	code = Run([]string{"check", "--verbose", "--skip", "CAL001,CAL005", target}, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("check --skip CAL001,CAL005 exit=%d want 1 (stdout=%s stderr=%s)", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), "CAL033") {
		t.Fatalf("check --skip CAL001,CAL005 must report CAL033, got stdout:\n%s", stdout.String())
	}
	if strings.Contains(stdout.String(), "CAL001") {
		t.Fatalf("check --skip CAL001,CAL005 must not mention CAL001, got stdout:\n%s", stdout.String())
	}

	// 3. Clean case: after fix --only CAL033 the file's ONLY remaining problem
	// is CAL001, so check --only CAL033 must pass with exit code 0.
	writeFile(t, target, onlySkipDirtyObject)
	stdout.Reset()
	stderr.Reset()
	if code = Run([]string{"fix", "--only", "CAL033", target}, &stdout, &stderr); code != 0 {
		t.Fatalf("fix --only CAL033 exit=%d want 0 (stderr=%s)", code, stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	if code = Run([]string{"check", "--verbose", "--only", "CAL033", target}, &stdout, &stderr); code != 0 {
		t.Fatalf("check --only CAL033 on CAL001-only-dirty file exit=%d want 0 (stdout=%s stderr=%s)", code, stdout.String(), stderr.String())
	}
}

// Rule codes are matched case-insensitively with surrounding whitespace
// ignored in the comma-separated list.
func TestCLIFixOnlyCaseAndSpaceInsensitive(t *testing.T) {
	tmp := t.TempDir()
	target := filepath.Join(tmp, "c50061 - Only Skip Filter.txt")
	writeFile(t, target, onlySkipDirtyObject)

	var stdout, stderr bytes.Buffer
	code := Run([]string{"fix", "--only", " cal033 , cal032 ", target}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("fix --only ' cal033 , cal032 ' exit=%d want 0 (stderr=%s)", code, stderr.String())
	}
	assertCAL033FixedCAL001Intact(t, readFile(t, target), "fix --only ' cal033 , cal032 '")
}

func TestCLIRuleFilterErrors(t *testing.T) {
	cases := []struct {
		name    string
		flagArg []string
		wantErr string
	}{
		{"unknown only", []string{"--only", "CAL999"}, `unknown rule code "CAL999"`},
		{"unknown skip", []string{"--skip", "BADCODE"}, `unknown rule code "BADCODE"`},
		{"only with skip", []string{"--only", "CAL001", "--skip", "CAL033"}, "--only and --skip cannot be used together"},
		{"empty only list", []string{"--only", " , "}, "--only requires at least one rule code"},
		{"empty skip list", []string{"--skip", "   "}, "--skip requires at least one rule code"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tmp := t.TempDir()
			target := filepath.Join(tmp, "c50061 - Only Skip Filter.txt")
			writeFile(t, target, onlySkipDirtyObject)

			args := append([]string{"fix"}, tc.flagArg...)
			var stdout, stderr bytes.Buffer
			if code := Run(append(args, target), &stdout, &stderr); code != 2 {
				t.Fatalf("exit=%d want 2 (stderr=%s)", code, stderr.String())
			}
			if !strings.Contains(stderr.String(), tc.wantErr) {
				t.Fatalf("stderr must contain %q, got:\n%s", tc.wantErr, stderr.String())
			}
			if got := readFile(t, target); got != onlySkipDirtyObject {
				t.Fatalf("error path must not touch files on disk, got:\n%s", got)
			}
		})
	}
}

// The filter also applies in git modes: fix --staged --only CAL033 and
// fix --git-diff --skip CAL005,CAL001 must work without any --symbols-dir.
func TestCLIRuleFilterGitModes(t *testing.T) {
	repo := t.TempDir()
	runGitCmd(t, repo, "init", "-b", "main")
	runGitCmd(t, repo, "config", "user.email", "dev@example.com")
	runGitCmd(t, repo, "config", "user.name", "NAV Dev")
	runGitCmd(t, repo, "config", "core.autocrlf", "false")
	writeFile(t, filepath.Join(repo, "README.md"), "# objects\n")
	runGitCmd(t, repo, "add", ".")
	runGitCmd(t, repo, "commit", "-m", "base commit")

	target := filepath.Join(repo, "c50061 - Only Skip Filter.txt")

	// 1. Staged new file, --only CAL033: keywords fixed, unused var kept.
	writeFile(t, target, onlySkipDirtyObject)
	runGitCmd(t, repo, "add", ".")
	var stdout, stderr bytes.Buffer
	if code := Run([]string{"fix", "--staged", "--only", "CAL033", "--repo", repo}, &stdout, &stderr); code != 0 {
		t.Fatalf("fix --staged --only CAL033 exit=%d want 0 (stderr=%s)", code, stderr.String())
	}
	if strings.Contains(stderr.String(), "--symbols-dir") {
		t.Fatalf("--staged --only must not require --symbols-dir (stderr=%s)", stderr.String())
	}
	assertCAL033FixedCAL001Intact(t, readFile(t, target), "fix --staged --only CAL033")

	runGitCmd(t, repo, "add", ".")
	runGitCmd(t, repo, "commit", "-m", "commit filtered fix")

	// 2. Worktree modification of the (already committed) procedure,
	// --skip CAL005,CAL001: CAL033 fixes the lowercase keywords again,
	// CAL001 stays disabled so the unused variable survives.
	writeFile(t, target, onlySkipDirtyObject)
	stdout.Reset()
	stderr.Reset()
	if code := Run([]string{"fix", "--git-diff", "--skip", "CAL005,CAL001", "--repo", repo}, &stdout, &stderr); code != 0 {
		t.Fatalf("fix --git-diff --skip CAL005,CAL001 exit=%d want 0 (stderr=%s)", code, stderr.String())
	}
	if strings.Contains(stderr.String(), "--symbols-dir") {
		t.Fatalf("--git-diff --skip CAL005 must not require --symbols-dir (stderr=%s)", stderr.String())
	}
	assertCAL033FixedCAL001Intact(t, readFile(t, target), "fix --git-diff --skip CAL005,CAL001")
}
