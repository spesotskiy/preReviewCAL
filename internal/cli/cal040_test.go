package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// copyFixture copies testdata/cases/<case>/... files into dstDir.
func copyFixture(t *testing.T, relDir, dstDir string) {
	t.Helper()
	src := filepath.Join(repoRootForTest(t), "testdata", "cases", relDir)
	entries, err := os.ReadDir(src)
	if err != nil {
		t.Fatalf("read fixture dir %s: %v", src, err)
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".txt") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(src, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dstDir, e.Name()), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func initTestRepo(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	runGitCmd(t, repo, "init", "-b", "main")
	runGitCmd(t, repo, "config", "user.email", "dev@example.com")
	runGitCmd(t, repo, "config", "user.name", "NAV Dev")
	runGitCmd(t, repo, "config", "core.autocrlf", "false")
	writeFile(t, filepath.Join(repo, ".prereviewcal.json"), `{
  "rules": { "CAL005": { "enabled": false } },
  "uniqueness": { "objectIDRanges": { "Table": "50000-59999" }, "onConflict": "error" }
}
`)
	writeFile(t, filepath.Join(repo, "README.txt"), "objects repo\n")
	runGitCmd(t, repo, "add", ".")
	runGitCmd(t, repo, "commit", "-m", "base")
	return repo
}

// cal040_object_id_dup: two incoming NEW objects claiming Table 50050.
// fix must renumber the second one (path order) to max+1 and rename its file.
func TestCAL040ObjectIDDuplicateRenumber(t *testing.T) {
	repo := initTestRepo(t)
	copyFixture(t, filepath.Join("cal040_object_id_dup", "input"), repo)

	var stdout, stderr bytes.Buffer
	code := Run([]string{"fix", "--git-base", "HEAD", "--repo", repo}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("fix exit code = %d, want 0 (stdout=%s stderr=%s)", code, stdout.String(), stderr.String())
	}
	out := stdout.String()
	// Default output language is rus: renumber/rename status lines are Russian.
	if !strings.Contains(out, "перенумерован") && !strings.Contains(out, "переименован") {
		t.Fatalf("expected rename output, got:\n%s", out)
	}

	// Alpha (path-sorted first) keeps 50050.
	alpha := readFile(t, filepath.Join(repo, "t50050 - Incoming Alpha.txt"))
	if !strings.Contains(alpha, "OBJECT Table 50050 Incoming Alpha") {
		t.Fatalf("Alpha must keep ID 50050, got header:\n%s", firstLine(alpha))
	}
	// Beta renumbered to 50051 + renamed.
	if _, err := os.Stat(filepath.Join(repo, "t50050 - Incoming Beta.txt")); err == nil {
		t.Fatalf("old Beta file must be renamed away")
	}
	beta := readFile(t, filepath.Join(repo, "t50051 - Incoming Beta.txt"))
	if !strings.HasPrefix(beta, "OBJECT Table 50051 Incoming Beta") {
		t.Fatalf("Beta must be renumbered to 50051, got header:\n%s", firstLine(beta))
	}
	if !strings.Contains(out, "CAL040") {
		t.Fatalf("expected CAL040 diagnostics, got:\n%s", out)
	}
}

func TestCAL040NavobjTemplateReservesEditedIDsAndKeepOtherTypes(t *testing.T) {
	repo := initTestRepo(t)
	writeFile(t, filepath.Join(repo, ".prereviewcal.json"), `{
  "rules": { "CAL005": { "enabled": false } },
  "fileNaming": { "template": "{prefix}{id} - {name}.navobj" },
  "uniqueness": { "objectIDRanges": { "Table": "50000-59999" }, "onConflict": "error" }
}
`)
	copyFixture(t, filepath.Join("cal040_object_id_dup", "input"), repo)
	alphaTxt := filepath.Join(repo, "t50050 - Incoming Alpha.txt")
	betaTxt := filepath.Join(repo, "t50050 - Incoming Beta.txt")
	alpha := filepath.Join(repo, "t50050 - Incoming Alpha.navobj")
	if err := os.Rename(alphaTxt, alpha); err != nil {
		t.Fatal(err)
	}
	gamma := filepath.Join(repo, "t50051 - Existing Gamma.navobj")
	writeFile(t, gamma, strings.Replace(readFile(t, alpha), "50050 Incoming Alpha", "50051 Existing Gamma", 1))
	runGitCmd(t, repo, "add", filepath.Base(alpha), filepath.Base(gamma))
	runGitCmd(t, repo, "commit", "-m", "two existing tables")

	source := strings.Replace(readFile(t, betaTxt), "    END.", "      PAGE.RUN(50050);\n      MESSAGE('PAGE.RUN(50050)');\n    END.", 1)
	ignoredCal := filepath.Join(repo, "t50050 - Incoming Beta.cal")
	backup := filepath.Join(repo, "t50050 - Incoming Beta.navobj.bak")
	writeFile(t, ignoredCal, source)
	writeFile(t, backup, source)
	edited := strings.Replace(readFile(t, gamma), "Version List=TEST;", "Version List=MERGE;", 1)
	writeFile(t, gamma, edited)
	if err := os.Remove(betaTxt); err != nil {
		t.Fatal(err)
	}
	oldPath := filepath.Join(repo, "t50050 - Incoming Beta.navobj")
	newPath := filepath.Join(repo, "t50052 - Incoming Beta.navobj")
	writeFile(t, oldPath, source)
	want := strings.Replace(source, "Table 50050", "Table 50052", 1)
	for i := 0; i < 2; i++ {
		var out, stderr bytes.Buffer
		if code := Run([]string{"fix", "--git-base", "HEAD", "--only", "CAL040", "--repo", repo}, &out, &stderr); code != 0 {
			t.Fatalf("run %d exit %d, stdout=%s stderr=%s", i, code, &out, &stderr)
		}
		if got := readFile(t, newPath); got != want || readFile(t, gamma) != edited {
			t.Fatalf("unexpected edits on run %d: %s", i, got)
		}
		if _, err := os.Stat(oldPath); !os.IsNotExist(err) {
			t.Fatalf("old path still present: %v", err)
		}
		if readFile(t, ignoredCal) != source || readFile(t, backup) != source {
			t.Fatalf("ignored .cal or backup file changed on run %d", i)
		}
		if i == 1 && out.Len() != 0 {
			t.Fatalf("second run should have no changes: %s", &out)
		}
	}
}

func TestCAL040DefaultExtensionIgnoresNonTxtObjects(t *testing.T) {
	repo := initTestRepo(t)
	copyFixture(t, filepath.Join("cal040_baseline_immutable", "baseline"), repo)
	runGitCmd(t, repo, "add", ".")
	runGitCmd(t, repo, "commit", "-m", "priority baseline")
	source := readFile(t, filepath.Join(repoRootForTest(t), "testdata", "cases", "cal040_baseline_immutable", "input", "t50050 - Incoming Beta.txt"))
	ignored := map[string]string{
		"t50050 - Incoming Beta.cal":     source,
		"t50050 - Incoming Beta.navobj":  source,
		"t50050 - Incoming Beta.txt.bak": source,
		"t50051 - Incoming Beta.txt.bak": source,
	}
	for name, content := range ignored {
		writeFile(t, filepath.Join(repo, name), content)
	}
	var out, stderr bytes.Buffer
	if code := Run([]string{"fix", "--git-base", "HEAD", "--priority-ref", "HEAD", "--only", "CAL040", "--repo", repo}, &out, &stderr); code != 0 {
		t.Fatalf("negative fix exit %d, stdout=%s stderr=%s", code, &out, &stderr)
	}
	if out.Len() != 0 {
		t.Fatalf("wrong extensions produced changes: %s", &out)
	}
	for name, want := range ignored {
		if got := readFile(t, filepath.Join(repo, name)); got != want {
			t.Fatalf("ignored file %s was modified", name)
		}
	}
	if _, err := os.Stat(filepath.Join(repo, "t50051 - Incoming Beta.txt")); !os.IsNotExist(err) {
		t.Fatalf("wrong extension input created a .txt rename destination: %v", err)
	}
}

func TestCAL040ConflictBlocksOtherRenames(t *testing.T) {
	repo := initTestRepo(t)
	copyFixture(t, filepath.Join("cal040_conflict", "input"), repo)
	runGitCmd(t, repo, "add", ".")
	runGitCmd(t, repo, "commit", "-m", "existing conflict")
	for _, name := range []string{"t50060 - Existing Alpha.txt", "t50060 - Existing Beta.txt"} {
		p := filepath.Join(repo, name)
		writeFile(t, p, strings.Replace(readFile(t, p), "Version List=TEST;", "Version List=MERGE;", 1))
	}
	copyFixture(t, filepath.Join("cal040_object_id_dup", "input"), repo)
	beta := filepath.Join(repo, "t50050 - Incoming Beta.txt")
	before := readFile(t, beta)
	for _, preview := range []bool{true, false} {
		args := []string{"fix", "--git-base", "HEAD", "--only", "CAL040", "--repo", repo, "--language", "enu"}
		if preview {
			args = append(args, "--diff")
		}
		var stdout, stderr bytes.Buffer
		code := Run(args, &stdout, &stderr)
		if code != 1 || !strings.Contains(stdout.String()+stderr.String(), "CONFLICT") {
			t.Fatalf("exit %d, stdout=%s stderr=%s", code, &stdout, &stderr)
		}
		if preview && stdout.Len() != 0 {
			t.Fatalf("partial patch on conflict: %s", &stdout)
		}
		if readFile(t, beta) != before {
			t.Fatal("conflicting plan changed another object")
		}
		if _, err := os.Stat(filepath.Join(repo, "t50061 - Incoming Beta.txt")); !os.IsNotExist(err) {
			t.Fatalf("unexpected rename destination: %v", err)
		}
	}
}

func TestCAL040PreviewIsApplicableRenamePatch(t *testing.T) {
	repo, fixed := initTestRepo(t), initTestRepo(t)
	fixture := filepath.Join("cal040_object_id_dup", "input")
	copyFixture(t, fixture, repo)
	copyFixture(t, fixture, fixed)
	const oldName = "t50050 - Incoming Beta.txt"
	const newName = "t50051 - Incoming Beta.txt"
	before := readFile(t, filepath.Join(repo, oldName))
	var stdout, stderr bytes.Buffer
	if code := Run([]string{"fix", "--diff", "--git-diff", "--repo", repo}, &stdout, &stderr); code != 0 {
		t.Fatalf("preview exit=%d stderr=%s", code, &stderr)
	}
	if !strings.Contains(stderr.String(), "[CAL040]") || strings.Contains(stdout.String(), "[CAL040]") {
		t.Fatalf("diagnostic and patch streams mixed: stdout=%s stderr=%s", &stdout, &stderr)
	}
	if got := readFile(t, filepath.Join(repo, oldName)); got != before {
		t.Fatal("preview changed input")
	}
	p := filepath.Join(t.TempDir(), "rename.patch")
	writeFile(t, p, stdout.String())
	runGitCmd(t, repo, "apply", "--check", p)
	runGitCmd(t, repo, "apply", p)
	if _, err := os.Stat(filepath.Join(repo, oldName)); !os.IsNotExist(err) {
		t.Fatalf("patch left source path in place: %v", err)
	}
	if code := Run([]string{"fix", "--git-diff", "--repo", fixed}, &stdout, &stderr); code != 0 {
		t.Fatalf("fix exit=%d stderr=%s", code, &stderr)
	}
	for _, name := range []string{"t50050 - Incoming Alpha.txt", newName} {
		if readFile(t, filepath.Join(repo, name)) != readFile(t, filepath.Join(fixed, name)) {
			t.Fatalf("applied patch differs from fix for %s", name)
		}
	}
}

// cal040_baseline_immutable: an ID present in the --priority-ref tree is never
// changed; the incoming duplicate gets renumbered instead.
func TestCAL040PriorityBaselineImmutable(t *testing.T) {
	repo := initTestRepo(t)
	copyFixture(t, filepath.Join("cal040_baseline_immutable", "baseline"), repo)
	runGitCmd(t, repo, "add", ".")
	runGitCmd(t, repo, "commit", "-m", "priority baseline")
	priorityAlpha := readFile(t, filepath.Join(repo, "t50050 - Priority Alpha.txt"))

	copyFixture(t, filepath.Join("cal040_baseline_immutable", "input"), repo)

	var stdout, stderr bytes.Buffer
	code := Run([]string{"check", "--git-base", "HEAD", "--priority-ref", "HEAD", "--repo", repo}, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("check exit code = %d, want 1 (stdout=%s stderr=%s)", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), "перенумеровать в 50051") {
		t.Fatalf("expected renumber-to-50051 report, got:\n%s", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	code = Run([]string{"fix", "--git-base", "HEAD", "--priority-ref", "HEAD", "--repo", repo}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("fix exit code = %d, want 0 (stdout=%s stderr=%s)", code, stdout.String(), stderr.String())
	}

	// Baseline object untouched, byte-for-byte.
	after := readFile(t, filepath.Join(repo, "t50050 - Priority Alpha.txt"))
	if after != priorityAlpha {
		t.Fatalf("baseline object must be immutable, changed:\n%s", after)
	}
	beta := readFile(t, filepath.Join(repo, "t50051 - Incoming Beta.txt"))
	if !strings.HasPrefix(beta, "OBJECT Table 50051 Incoming Beta") {
		t.Fatalf("incoming duplicate must be renumbered to 50051, got:\n%s", firstLine(beta))
	}
	if _, err := os.Stat(filepath.Join(repo, "t50050 - Incoming Beta.txt")); err == nil {
		t.Fatalf("old Beta path must be renamed away")
	}
}

// cal040_conflict: two incoming EDITS (modified existing objects) claiming the
// same ID - not auto-resolvable, check must exit 1 with a CONFLICT diagnostic.
func TestCAL040DuplicateConflict(t *testing.T) {
	repo := initTestRepo(t)
	copyFixture(t, filepath.Join("cal040_conflict", "input"), repo)
	runGitCmd(t, repo, "add", ".")
	runGitCmd(t, repo, "commit", "-m", "merge brought duplicate ids")

	// Modify both files (simulating edits landing on both merged objects).
	for _, name := range []string{"t50060 - Existing Alpha.txt", "t50060 - Existing Beta.txt"} {
		p := filepath.Join(repo, name)
		content := readFile(t, p)
		writeFile(t, p, strings.Replace(content, "Version List=TEST;", "Version List=MERGE;", 1))
	}

	var stdout, stderr bytes.Buffer
	code := Run([]string{"check", "--git-base", "HEAD", "--repo", repo}, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("check exit code = %d, want 1 (stdout=%s stderr=%s)", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), "КОНФЛИКТ, разрешите вручную") {
		t.Fatalf("expected CONFLICT diagnostic, got:\n%s", stdout.String())
	}
	if !strings.Contains(stdout.String(), "[CAL040]") {
		t.Fatalf("expected CAL040 rule tag, got:\n%s", stdout.String())
	}

	// fix must not renumber modified shipped objects either (onConflict=error).
	stdout.Reset()
	stderr.Reset()
	code = Run([]string{"fix", "--git-base", "HEAD", "--repo", repo}, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("fix with unresolvable conflict exit code = %d, want 1 (stdout=%s)", code, stdout.String())
	}
	if _, err := os.Stat(filepath.Join(repo, "t50061 - Existing Beta.txt")); err == nil {
		t.Fatalf("conflicting modified object must NOT be silently renumbered")
	}
}

// A modified existing object whose ID equals its own priority-ref ID is not a
// duplicate: the merge-into-TEST workflow must not flag every edited file.
func TestCAL040ModifiedSamePathNoConflict(t *testing.T) {
	repo := initTestRepo(t)
	copyFixture(t, filepath.Join("cal040_baseline_immutable", "baseline"), repo)
	runGitCmd(t, repo, "add", ".")
	runGitCmd(t, repo, "commit", "-m", "priority baseline")

	// Edit the shipped object without touching its ID.
	p := filepath.Join(repo, "t50050 - Priority Alpha.txt")
	writeFile(t, p, strings.Replace(readFile(t, p), "Version List=TEST;", "Version List=MERGE;", 1))

	var stdout, stderr bytes.Buffer
	code := Run([]string{"check", "--git-base", "HEAD", "--priority-ref", "HEAD", "--repo", repo}, &stdout, &stderr)
	if strings.Contains(stdout.String(), "КОНФЛИКТ") {
		t.Fatalf("own baseline claim must not be a conflict, got:\n%s", stdout.String())
	}
	if code != 0 {
		t.Fatalf("check exit code = %d, want 0 (stdout=%s stderr=%s)", code, stdout.String(), stderr.String())
	}
}

func TestCAL040UnavailablePriorityRefPreventsFix(t *testing.T) {
	repo := initTestRepo(t)
	copyFixture(t, filepath.Join("cal040_baseline_immutable", "input"), repo)
	path := filepath.Join(repo, "t50050 - Incoming Beta.txt")
	before := readFile(t, path)

	var stdout, stderr bytes.Buffer
	code := Run([]string{"check", "--git-base", "HEAD", "--priority-ref", "no-such-priority-ref", "--repo", repo}, &stdout, &stderr)
	if code != 2 || strings.Contains(stdout.String(), "needs fix") || !strings.Contains(stderr.String(), "priority ref") {
		t.Fatalf("check exit=%d stdout=%q stderr=%q; expected operational failure", code, stdout.String(), stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	code = Run([]string{"fix", "--git-base", "HEAD", "--priority-ref", "no-such-priority-ref", "--repo", repo}, &stdout, &stderr)
	if code != 2 {
		t.Fatalf("fix exit=%d, want 2 (stdout=%s stderr=%s)", code, stdout.String(), stderr.String())
	}
	if got := readFile(t, path); got != before {
		t.Fatalf("unavailable priority ref permitted rewrite:\n%s", got)
	}
}

func TestCAL040RenameCollisionDoesNotOverwriteDestination(t *testing.T) {
	repo := initTestRepo(t)
	copyFixture(t, filepath.Join("cal040_baseline_immutable", "baseline"), repo)
	runGitCmd(t, repo, "add", ".")
	runGitCmd(t, repo, "commit", "-m", "priority baseline")
	copyFixture(t, filepath.Join("cal040_baseline_immutable", "input"), repo)

	destination := filepath.Join(repo, "t50051 - Incoming Beta.txt")
	const sentinel = "pre-existing destination must survive\n"
	writeFile(t, destination, sentinel)
	var stdout, stderr bytes.Buffer
	code := Run([]string{"fix", "--git-base", "HEAD", "--priority-ref", "HEAD", "--repo", repo}, &stdout, &stderr)
	if code != 2 || !strings.Contains(stderr.String(), "write error") {
		t.Fatalf("fix exit=%d stdout=%q stderr=%q; want collision failure", code, stdout.String(), stderr.String())
	}
	if got := readFile(t, destination); got != sentinel {
		t.Fatalf("CAL040 overwrote existing destination: %q", got)
	}
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}
