package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"ripside/internal/testscenarios"
)

const testScenariosRipSideFile = `OBJECT Codeunit 130411 Sales Tests
{
  PROPERTIES
  {
    Subtype=Test;
  }
  CODE
  {
    // > Order, Sales
    [Test]
    //# [ORDER-1] Order posting creates invoice
    //## GIVEN - sales order exists
    //## WHEN - post the order
    //## THEN - invoice is created
    PROCEDURE TestOrderPosting();
    BEGIN
    END;
  }
}
`

const testScenariosATDDFile = `OBJECT Codeunit 130412 Purchase Tests
{
  PROPERTIES
  {
    Subtype=Test;
  }
  CODE
  {
    [Test]
    //[FEATURE] Purchase
    //[SCENARIO ORD-2] Purchase order approval
    //[GIVEN] purchase order exists
    //[WHEN] approve the order
    //[THEN] approval is recorded
    PROCEDURE TestPurchaseApproval();
    BEGIN
    END;
  }
}
`

const testScenariosUntaggedFile = `OBJECT Codeunit 130413 Setup Tests
{
  PROPERTIES
  {
    Subtype=Test;
  }
  CODE
  {
    [Test]
    PROCEDURE TestSetupInvoice();
    BEGIN
      // Setup customer fixture
    END;
  }
}
`

func writeTestScenariosFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// writeTestScenariosFixture creates one ripside, one microsoft-atdd and one
// untagged test codeunit under root.
func writeTestScenariosFixture(t *testing.T, root string) {
	t.Helper()
	writeTestScenariosFile(t, filepath.Join(root, "objects", "c130411.txt"), testScenariosRipSideFile)
	writeTestScenariosFile(t, filepath.Join(root, "objects", "c130412.txt"), testScenariosATDDFile)
	writeTestScenariosFile(t, filepath.Join(root, "objects", "c130413.txt"), testScenariosUntaggedFile)
}

func runTestScenariosCLI(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var outBuf, errBuf bytes.Buffer
	code = Run(append([]string{"test-scenarios"}, args...), &outBuf, &errBuf)
	return code, outBuf.String(), errBuf.String()
}

func decodeTestScenariosJSON(t *testing.T, raw string) testScenariosCLIOutput {
	t.Helper()
	var out testScenariosCLIOutput
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatalf("unmarshal json output: %v\nraw:\n%s", err, raw)
	}
	return out
}

func runTestScenariosGit(t *testing.T, dir string, args ...string) string {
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

func TestScenariosJSONTagFilter(t *testing.T) {
	root := t.TempDir()
	writeTestScenariosFixture(t, root)

	code, stdout, stderr := runTestScenariosCLI(t, "--format", "json", "--tag", "Order", "--tag", "Sales", root)
	if code != 0 {
		t.Fatalf("exit code = %d, stderr=%s", code, stderr)
	}
	out := decodeTestScenariosJSON(t, stdout)
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		t.Fatal(err)
	}
	if out.Root != rootAbs {
		t.Errorf("Root = %q, want %q", out.Root, rootAbs)
	}
	if out.CodeunitFilter != "130411" {
		t.Errorf("CodeunitFilter = %q, want %q", out.CodeunitFilter, "130411")
	}
	if len(out.Tests) != 1 {
		t.Fatalf("len(Tests) = %d, want 1; tests=%+v", len(out.Tests), out.Tests)
	}
	got := out.Tests[0]
	if got.CodeunitID != 130411 || got.MethodName != "TestOrderPosting" || got.Format != "ripside" ||
		!got.Documented || got.ScenarioID != "ORDER-1" || got.ScenarioTitle != "Order posting creates invoice" ||
		got.Path != "objects/c130411.txt" {
		t.Errorf("test = %+v", got)
	}
	if !reflect.DeepEqual(got.Features, []string{"Order", "Sales"}) {
		t.Errorf("Features = %#v, want [Order Sales]", got.Features)
	}
	wantCloud := []testscenarios.TagCount{
		{Tag: "Order", Count: 1, Selected: true},
		{Tag: "Sales", Count: 1, Selected: true},
	}
	if !reflect.DeepEqual(out.TagCloud, wantCloud) {
		t.Errorf("TagCloud = %#v, want %#v", out.TagCloud, wantCloud)
	}
	if !reflect.DeepEqual(out.Formats, []string{"ripside", "microsoft-atdd"}) {
		t.Errorf("Formats = %#v, want [ripside microsoft-atdd]", out.Formats)
	}
	wantStats := testscenarios.Stats{
		TotalCodeunits: 3, TotalTests: 3, TaggedTests: 2,
		DocumentedTests: 2, UntaggedTests: 1, MatchedTests: 1, ChangedTests: 0,
	}
	if out.Stats != wantStats {
		t.Errorf("Stats = %+v, want %+v", out.Stats, wantStats)
	}

	// Default query excludes the untagged test; --include-untagged adds it.
	code, stdout, stderr = runTestScenariosCLI(t, "--format", "json", root)
	if code != 0 {
		t.Fatalf("default exit code = %d, stderr=%s", code, stderr)
	}
	out = decodeTestScenariosJSON(t, stdout)
	if len(out.Tests) != 2 || out.CodeunitFilter != "130411|130412" || out.Stats.MatchedTests != 2 {
		t.Fatalf("default: tests=%d filter=%q stats=%+v", len(out.Tests), out.CodeunitFilter, out.Stats)
	}

	code, stdout, stderr = runTestScenariosCLI(t, "--format", "json", "--include-untagged", root)
	if code != 0 {
		t.Fatalf("include-untagged exit code = %d, stderr=%s", code, stderr)
	}
	out = decodeTestScenariosJSON(t, stdout)
	if len(out.Tests) != 3 || out.CodeunitFilter != "130411|130412|130413" || out.Stats.MatchedTests != 3 {
		t.Fatalf("include-untagged: tests=%d filter=%q stats=%+v", len(out.Tests), out.CodeunitFilter, out.Stats)
	}

	// Format filter selects only the microsoft-atdd scenario.
	code, stdout, stderr = runTestScenariosCLI(t, "--format", "json", "--doc-format", "microsoft-atdd", root)
	if code != 0 {
		t.Fatalf("doc-format exit code = %d, stderr=%s", code, stderr)
	}
	out = decodeTestScenariosJSON(t, stdout)
	if len(out.Tests) != 1 || out.Tests[0].CodeunitID != 130412 || out.Tests[0].Format != "microsoft-atdd" {
		t.Fatalf("doc-format tests = %+v", out.Tests)
	}
}

func TestScenariosTextOutput(t *testing.T) {
	root := t.TempDir()
	writeTestScenariosFixture(t, root)

	code, stdout, stderr := runTestScenariosCLI(t, root)
	if code != 0 {
		t.Fatalf("exit code = %d, stderr=%s", code, stderr)
	}
	for _, want := range []string{
		"Tests: 2/3 (documented: 2, tagged: 2, untagged: 1, codeunits: 3)",
		"Tag cloud:",
		"Order (1)",
		"COD130411 TestOrderPosting (objects/c130411.txt:",
		"[ORDER-1] Order posting creates invoice",
		"Tags: Order, Sales",
		"GIVEN: sales order exists",
		"COD130412 TestPurchaseApproval (objects/c130412.txt:",
		"[ORD-2] Purchase order approval",
		"Codeunit filter: 130411|130412",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("output missing %q\noutput:\n%s", want, stdout)
		}
	}
	if strings.Contains(stdout, "TestSetupInvoice") {
		t.Errorf("untagged test must be excluded by default\noutput:\n%s", stdout)
	}

	// Selected tags are marked with * in the cloud.
	code, stdout, stderr = runTestScenariosCLI(t, "--tag", "Order", root)
	if code != 0 {
		t.Fatalf("tag exit code = %d, stderr=%s", code, stderr)
	}
	if !strings.Contains(stdout, "*Order (1)") {
		t.Errorf("selected tag not marked\noutput:\n%s", stdout)
	}

	// --tags-only prints the cloud but no test list / filter line.
	code, stdout, stderr = runTestScenariosCLI(t, "--tags-only", root)
	if code != 0 {
		t.Fatalf("tags-only exit code = %d, stderr=%s", code, stderr)
	}
	if !strings.Contains(stdout, "Tag cloud:") || strings.Contains(stdout, "COD130411") || strings.Contains(stdout, "Codeunit filter:") {
		t.Errorf("tags-only output:\n%s", stdout)
	}

	// --id-filter prints exactly the NAV filter for the matched tests.
	code, stdout, stderr = runTestScenariosCLI(t, "--id-filter", "--tag", "Order", root)
	if code != 0 {
		t.Fatalf("id-filter exit code = %d, stderr=%s", code, stderr)
	}
	if strings.TrimSpace(stdout) != "130411" {
		t.Errorf("id-filter output = %q, want %q", strings.TrimSpace(stdout), "130411")
	}
	code, stdout, stderr = runTestScenariosCLI(t, "--id-filter", root)
	if code != 0 {
		t.Fatalf("id-filter default exit code = %d, stderr=%s", code, stderr)
	}
	if strings.TrimSpace(stdout) != "130411|130412" {
		t.Errorf("id-filter default output = %q, want %q", strings.TrimSpace(stdout), "130411|130412")
	}
}

func TestScenariosCodeunitFindsUntaggedButQueryDoesNot(t *testing.T) {
	root := t.TempDir()
	writeTestScenariosFixture(t, root)

	code, stdout, stderr := runTestScenariosCLI(t, "--format", "json", "--codeunit", "130413", root)
	if code != 0 {
		t.Fatalf("codeunit exit code = %d, stderr=%s", code, stderr)
	}
	out := decodeTestScenariosJSON(t, stdout)
	if len(out.Tests) != 1 || out.Tests[0].CodeunitID != 130413 || out.Tests[0].MethodName != "TestSetupInvoice" || out.Tests[0].Documented {
		t.Fatalf("codeunit filter tests = %+v", out.Tests)
	}
	if out.CodeunitFilter != "130413" {
		t.Errorf("CodeunitFilter = %q, want %q", out.CodeunitFilter, "130413")
	}

	// Text search never matches undocumented tests, even by their name/word.
	code, stdout, stderr = runTestScenariosCLI(t, "--format", "json", "--query", "Setup", root)
	if code != 0 {
		t.Fatalf("query exit code = %d, stderr=%s", code, stderr)
	}
	out = decodeTestScenariosJSON(t, stdout)
	if len(out.Tests) != 0 || out.Stats.MatchedTests != 0 || out.CodeunitFilter != "" {
		t.Fatalf("query Setup must not match the untagged test: tests=%+v stats=%+v filter=%q", out.Tests, out.Stats, out.CodeunitFilter)
	}
}

func TestScenariosChangedOnly(t *testing.T) {
	repo := t.TempDir()
	runTestScenariosGit(t, repo, "init", "-b", "master")
	writeTestScenariosFixture(t, repo)
	runTestScenariosGit(t, repo, "add", ".")
	runTestScenariosGit(t, repo, "commit", "-m", "initial tests")

	runTestScenariosGit(t, repo, "checkout", "-b", "feature")
	changed := strings.Replace(testScenariosRipSideFile, "Order posting creates invoice", "Order posting creates invoice revised", 1)
	writeTestScenariosFile(t, filepath.Join(repo, "objects", "c130411.txt"), changed)
	runTestScenariosGit(t, repo, "add", ".")
	runTestScenariosGit(t, repo, "commit", "-m", "revise order posting scenario")

	code, stdout, stderr := runTestScenariosCLI(t, "--format", "json", "--changed", "--git-base", "master", repo)
	if code != 0 {
		t.Fatalf("exit code = %d, stderr=%s", code, stderr)
	}
	out := decodeTestScenariosJSON(t, stdout)
	if out.Branch != "feature" {
		t.Errorf("Branch = %q, want %q", out.Branch, "feature")
	}
	if out.BaseRef != "master" {
		t.Errorf("BaseRef = %q, want %q", out.BaseRef, "master")
	}
	if len(out.Tests) != 1 || out.Tests[0].CodeunitID != 130411 || !out.Tests[0].ChangedInBranch {
		t.Fatalf("changed tests = %+v", out.Tests)
	}
	if out.Stats.ChangedTests != 1 || out.Stats.MatchedTests != 1 || out.CodeunitFilter != "130411" {
		t.Fatalf("stats/filter = %+v / %q", out.Stats, out.CodeunitFilter)
	}
}

func TestScenariosErrors(t *testing.T) {
	root := t.TempDir()
	writeTestScenariosFixture(t, root)

	// Invalid --codeunit syntax -> 2.
	code, _, stderr := runTestScenariosCLI(t, "--codeunit", "bad..range", root)
	if code != 2 || !strings.Contains(strings.ToLower(stderr), "codeunit") {
		t.Errorf("bad codeunit: code=%d stderr=%q, want 2 with codeunit message", code, stderr)
	}

	// Unknown --format -> 2.
	code, _, stderr = runTestScenariosCLI(t, "--format", "xml", root)
	if code != 2 || !strings.Contains(stderr, "--format") {
		t.Errorf("bad format: code=%d stderr=%q, want 2 with --format message", code, stderr)
	}

	// Too many positional arguments -> 2.
	code, _, stderr = runTestScenariosCLI(t, root, root)
	if code != 2 || stderr == "" {
		t.Errorf("extra args: code=%d stderr=%q, want 2 with message", code, stderr)
	}

	// --changed outside a Git repository -> 1.
	code, _, stderr = runTestScenariosCLI(t, "--changed", root)
	if code != 1 || !strings.Contains(strings.ToLower(stderr), "git") {
		t.Errorf("changed non-git: code=%d stderr=%q, want 1 with git message", code, stderr)
	}

	// Without --changed a non-Git directory degrades gracefully -> 0.
	var stdout string
	code, stdout, stderr = runTestScenariosCLI(t, root)
	if code != 0 {
		t.Errorf("plain non-git: code=%d stderr=%q, want 0", code, stderr)
	}
	if !strings.Contains(stdout, "Tag cloud:") {
		t.Errorf("plain non-git output missing tag cloud:\n%s", stdout)
	}

	// Missing directory -> 1.
	code, _, stderr = runTestScenariosCLI(t, filepath.Join(root, "does-not-exist"))
	if code != 1 || stderr == "" {
		t.Errorf("missing dir: code=%d stderr=%q, want 1 with message", code, stderr)
	}

	// Help -> 0 with usage.
	for _, help := range []string{"-h", "--help"} {
		code, stdout, stderr = runTestScenariosCLI(t, help)
		if code != 0 {
			t.Errorf("%s: code=%d, want 0", help, code)
		}
		if combined := stdout + stderr; !strings.Contains(combined, "Usage:") || !strings.Contains(combined, "rs test-scenarios") {
			t.Errorf("%s: usage not printed:\n%s", help, combined)
		}
	}
}
