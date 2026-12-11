package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// cliSuffixObject violates CAL010 (Total -> TotalL), CAL011 (ItemNo/Qty ->
// ItemNoP/QtyP) and the unrelated rules CAL001 (unused local) and CAL033
// (keyword casing).
const cliSuffixObject = `OBJECT Codeunit %ID% %NAME%
{
  OBJECT-PROPERTIES
  {
    Date=21.11.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    procedure Process@1(ItemNo@1000 : Code[20];Qty@1001 : Decimal);
    var
      Total@1002 : Decimal;
      Unused@1003 : Integer;
    begin
      total := qty;
      message('%1 %2', itemno, total);
    end;

    BEGIN
    END.
  }
}
`

// suffixObject renders the dirty codeunit with a given numeric ID and name, so
// the NAV/ and TEST/ copies never collide under CAL040.
func suffixObject(id int, name string) string {
	return strings.NewReplacer("%ID%", strconv.Itoa(id), "%NAME%", name).Replace(cliSuffixObject)
}

// writeSuffixSymbolsDir copies the Table 32 symbol object used by CAL005.
func writeSuffixSymbolsDir(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	tabBytes, err := os.ReadFile(filepath.Join(repoRootForTest(t), "testdata", "symbols", "t32 - Item Ledger Entry.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "t32 - Item Ledger Entry.txt"), tabBytes, 0o644); err != nil {
		t.Fatal(err)
	}
}

// writeSuffixPair writes the dirty codeunit as NAV/c50100 - Prod Obj.txt and
// TEST/c50150 - Test Obj.txt (distinct object IDs) and returns both paths.
func writeSuffixPair(t *testing.T, root string) (navFile, testFile string) {
	t.Helper()
	navFile = filepath.Join(root, "NAV", "c50100 - Prod Obj.txt")
	testFile = filepath.Join(root, "TEST", "c50150 - Test Obj.txt")
	contents := map[string]string{
		navFile:  suffixObject(50100, "Prod Obj"),
		testFile: suffixObject(50150, "Test Obj"),
	}
	for _, path := range []string{navFile, testFile} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(contents[path]), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return navFile, testFile
}

// assertSuffixes verifies CAL010/CAL011 ran (or was skipped) while unrelated
// rules still applied.
func assertSuffixes(t *testing.T, path string, wantSuffixes bool) {
	t.Helper()
	got := readFile(t, path)
	hasLocal := strings.Contains(got, "TotalL@1002")
	hasParams := strings.Contains(got, "ItemNoP@1000") && strings.Contains(got, "QtyP@1001")
	if wantSuffixes {
		if !hasLocal || !hasParams {
			t.Fatalf("expected CAL010/CAL011 fixes in %s:\n%s", path, got)
		}
	} else if hasLocal || hasParams {
		t.Fatalf("expected NO CAL010/CAL011 fixes in %s:\n%s", path, got)
	}
	if !strings.Contains(got, "PROCEDURE Process@1") {
		t.Fatalf("CAL033 must still run in %s:\n%s", path, got)
	}
	if strings.Contains(got, "Unused@1003") {
		t.Fatalf("CAL001 must still remove the unused local in %s:\n%s", path, got)
	}
}

// Full-file mode with built-in defaults (no .prereviewcal.json): TEST/ objects
// skip the suffix rules, NAV/ objects stay enforced.
func TestSuffixExcludeCLIFullFileDefaults(t *testing.T) {
	tmp := t.TempDir()
	symbolsDir := filepath.Join(tmp, "symbols")
	writeSuffixSymbolsDir(t, symbolsDir)
	navFile, testFile := writeSuffixPair(t, tmp)

	navPath := filepath.Join(tmp, "NAV")
	testPath := filepath.Join(tmp, "TEST")

	var stdout, stderr bytes.Buffer
	code := Run([]string{"check", "--verbose", "--symbols-dir", symbolsDir, navPath, testPath}, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("check exit=%d want 1 (stdout=%s stderr=%s)", code, stdout.String(), stderr.String())
	}
	out := filepath.ToSlash(stdout.String())
	if !strings.Contains(out, "NAV/c50100 - Prod Obj.txt") || !strings.Contains(out, "TEST/c50150 - Test Obj.txt") {
		t.Fatalf("check must report both files, got:\n%s", out)
	}
	if suffixRulesReported(out, "TEST/c50150") {
		t.Errorf("TEST/ file must not report CAL010/CAL011:\n%s", out)
	}
	if !suffixRulesReported(out, "NAV/c50100") {
		t.Errorf("NAV/ file must report CAL010/CAL011:\n%s", out)
	}

	stdout.Reset()
	stderr.Reset()
	code = Run([]string{"fix", "--symbols-dir", symbolsDir, navPath, testPath}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("fix exit=%d want 0 (stdout=%s stderr=%s)", code, stdout.String(), stderr.String())
	}
	assertSuffixes(t, navFile, true)
	assertSuffixes(t, testFile, false)

	// Both files are clean now: CAL010/CAL011 fixes in NAV/ are already applied.
	stdout.Reset()
	stderr.Reset()
	code = Run([]string{"check", "--symbols-dir", symbolsDir, navPath, testPath}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("check after fix exit=%d want 0 (stdout=%s stderr=%s)", code, stdout.String(), stderr.String())
	}
}

// suffixRulesReported reports whether the CLI output attributes a CAL010 or
// CAL011 diagnostic to a file whose path contains pathFragment.
func suffixRulesReported(output, pathFragment string) bool {
	for _, line := range strings.Split(output, "\n") {
		if !strings.HasPrefix(line, pathFragment) && !strings.Contains(line, pathFragment) {
			continue
		}
		if strings.Contains(line, "[CAL010]") || strings.Contains(line, "[CAL011]") {
			return true
		}
	}
	return false
}

// A discovered .prereviewcal.json anchors path matching to its own directory,
// and an explicit "excludePattern": "" re-enables the rules for TEST/.
func TestSuffixExcludeCLIFullFileConfig(t *testing.T) {
	t.Run("config with the TEST/ exclusion", func(t *testing.T) {
		root := t.TempDir()
		symbolsDir := filepath.Join(root, "symbols")
		writeSuffixSymbolsDir(t, symbolsDir)
		navFile, testFile := writeSuffixPair(t, root)
		cfg := `{
  "symbolsDir": "symbols",
  "rules": {
    "CAL010": { "enabled": true, "suffix": "L", "excludePattern": "(?i)(^|/)TEST/" },
    "CAL011": { "enabled": true, "suffix": "P", "excludePattern": "(?i)(^|/)TEST/" }
  }
}
`
		if err := os.WriteFile(filepath.Join(root, ".prereviewcal.json"), []byte(cfg), 0o644); err != nil {
			t.Fatal(err)
		}

		var stdout, stderr bytes.Buffer
		code := Run([]string{"fix", root}, &stdout, &stderr)
		if code != 0 {
			t.Fatalf("fix exit=%d want 0 (stdout=%s stderr=%s)", code, stdout.String(), stderr.String())
		}
		assertSuffixes(t, navFile, true)
		assertSuffixes(t, testFile, false)
	})

	t.Run("config clearing excludePattern", func(t *testing.T) {
		root := t.TempDir()
		symbolsDir := filepath.Join(root, "symbols")
		writeSuffixSymbolsDir(t, symbolsDir)
		navFile, testFile := writeSuffixPair(t, root)
		cfg := `{
  "symbolsDir": "symbols",
  "rules": {
    "CAL010": { "excludePattern": "" },
    "CAL011": { "excludePattern": "" }
  }
}
`
		if err := os.WriteFile(filepath.Join(root, ".prereviewcal.json"), []byte(cfg), 0o644); err != nil {
			t.Fatal(err)
		}

		var stdout, stderr bytes.Buffer
		code := Run([]string{"fix", "--config", filepath.Join(root, ".prereviewcal.json"), root}, &stdout, &stderr)
		if code != 0 {
			t.Fatalf("fix exit=%d want 0 (stdout=%s stderr=%s)", code, stdout.String(), stderr.String())
		}
		// Clearing the pattern re-enables both rules for TEST/.
		assertSuffixes(t, navFile, true)
		assertSuffixes(t, testFile, true)
	})

	// A config outside the object tree cannot produce config-relative paths, so
	// matching falls back to the path as given.
	t.Run("config outside the tree", func(t *testing.T) {
		root := t.TempDir()
		symbolsDir := filepath.Join(root, "symbols")
		writeSuffixSymbolsDir(t, symbolsDir)
		navFile, testFile := writeSuffixPair(t, root)
		outside := t.TempDir()
		cfgPath := filepath.Join(outside, "custom.json")
		cfg := `{
  "symbolsDir": "` + filepath.ToSlash(symbolsDir) + `",
  "rules": {
    "CAL010": { "excludePattern": "(^|/)Tests?/" },
    "CAL011": { "excludePattern": "(^|/)Tests?/" }
  }
}
`
		if err := os.WriteFile(cfgPath, []byte(cfg), 0o644); err != nil {
			t.Fatal(err)
		}

		var stdout, stderr bytes.Buffer
		code := Run([]string{"fix", "--config", cfgPath, root}, &stdout, &stderr)
		if code != 0 {
			t.Fatalf("fix exit=%d want 0 (stdout=%s stderr=%s)", code, stdout.String(), stderr.String())
		}
		// Neither NAV/ nor TEST/ matches the case-sensitive Tests?/ pattern.
		assertSuffixes(t, navFile, true)
		assertSuffixes(t, testFile, true)
	})
}

// Git diff modes (--staged and --git-base) must skip CAL010/CAL011 for TEST/
// files by their repo-relative path and keep enforcing them for NAV/.
func TestSuffixExcludeCLIGitModes(t *testing.T) {
	tmp := t.TempDir()
	symbolsDir := filepath.Join(tmp, "symbols")
	writeSuffixSymbolsDir(t, symbolsDir)

	repo := filepath.Join(tmp, "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".prereviewcal.json"), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("git", "init", "-b", "main")
	cmd.Dir = repo
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	runGitCmd(t, repo, "config", "user.email", "dev@example.com")
	runGitCmd(t, repo, "config", "user.name", "NAV Dev")
	runGitCmd(t, repo, "config", "core.autocrlf", "false")
	runGitCmd(t, repo, "add", ".")
	runGitCmd(t, repo, "commit", "-m", "baseline")
	runGitCmd(t, repo, "checkout", "-b", "feature/suffix-exclude")

	// Staged new objects under NAV/ and TEST/.
	repoNav, repoTest := writeSuffixPair(t, repo)
	runGitCmd(t, repo, "add", ".")

	// 1. check --staged: diagnostics only for the NAV/ file.
	var stdout, stderr bytes.Buffer
	code := Run([]string{"check", "--staged", "--symbols-dir", symbolsDir, "--repo", repo}, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("check --staged exit=%d want 1 (stdout=%s stderr=%s)", code, stdout.String(), stderr.String())
	}
	out := filepath.ToSlash(stdout.String())
	if suffixRulesReported(out, "TEST/c50150 - Test Obj.txt") {
		t.Errorf("TEST/ file must not report CAL010/CAL011:\n%s", out)
	}
	if !suffixRulesReported(out, "NAV/c50100 - Prod Obj.txt") {
		t.Errorf("NAV/ file must report CAL010/CAL011:\n%s", out)
	}
	if readFile(t, repoNav) != suffixObject(50100, "Prod Obj") || readFile(t, repoTest) != suffixObject(50150, "Test Obj") {
		t.Fatalf("check must not modify the working tree")
	}

	// 2. Structured JSON report (also used by gitlab-review): the TEST/ file is
	// clean, the NAV/ file needs fixes.
	stdout.Reset()
	stderr.Reset()
	code = Run([]string{"check", "--staged", "--format", "json", "--symbols-dir", symbolsDir, "--repo", repo}, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("check --format json exit=%d want 1 (stderr=%s)", code, stderr.String())
	}
	var rep struct {
		Files    []json.RawMessage `json:"files"`
		Findings []struct {
			File string `json:"file"`
			Rule string `json:"rule"`
		} `json:"findings"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &rep); err != nil {
		t.Fatalf("decode json report: %v\n%s", err, stdout.String())
	}
	navSeen, testSeen := false, false
	for _, f := range rep.Findings {
		if f.Rule != "CAL010" && f.Rule != "CAL011" {
			continue
		}
		if strings.Contains(filepath.ToSlash(f.File), "TEST/") {
			t.Errorf("TEST/ file must have no CAL010/CAL011 findings: %+v", f)
		}
		if strings.Contains(filepath.ToSlash(f.File), "NAV/") {
			navSeen = true
		}
	}
	for _, raw := range rep.Files {
		var fs struct {
			File     string `json:"file"`
			FixCount int    `json:"fixCount"`
		}
		if err := json.Unmarshal(raw, &fs); err != nil {
			t.Fatal(err)
		}
		// Non-suffix rules (CAL001 / CAL033 / ...) still produce fixes for both files.
		if fs.FixCount == 0 {
			t.Errorf("expected other rule fixes for %s: %+v", fs.File, fs)
		}
		if strings.Contains(fs.File, "TEST/c50150") {
			testSeen = true
		}
	}
	if !navSeen || !testSeen {
		t.Fatalf("report must cover NAV/ findings and the TEST/ file: %s", stdout.String())
	}

	// 3. fix --staged writes cleaned files to disk: NAV/ suffixed, TEST/ untouched.
	stdout.Reset()
	stderr.Reset()
	code = Run([]string{"fix", "--staged", "--symbols-dir", symbolsDir, "--repo", repo}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("fix --staged exit=%d want 0 (stdout=%s stderr=%s)", code, stdout.String(), stderr.String())
	}
	assertSuffixes(t, repoNav, true)
	assertSuffixes(t, repoTest, false)

	// 4. Pre-review polish against a base ref: re-dirty both files, commit and
	// fix the branch diff.
	runGitCmd(t, repo, "add", ".")
	runGitCmd(t, repo, "commit", "-m", "polished")
	writeSuffixPair(t, repo)
	runGitCmd(t, repo, "add", ".")
	runGitCmd(t, repo, "commit", "-m", "dirty again")

	stdout.Reset()
	stderr.Reset()
	code = Run([]string{"fix", "--git-base", "main", "--symbols-dir", symbolsDir, "--repo", repo}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("fix --git-base exit=%d want 0 (stdout=%s stderr=%s)", code, stdout.String(), stderr.String())
	}
	assertSuffixes(t, repoNav, true)
	assertSuffixes(t, repoTest, false)
}
