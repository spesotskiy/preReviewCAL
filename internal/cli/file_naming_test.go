package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

const navobjConfigJSON = `{
  "rules": { "CAL005": { "enabled": false } },
  "fileNaming": { "template": "{prefix}{id} - {name}.navobj" },
  "uniqueness": { "objectIDRanges": { "Table": "50000-59999" }, "onConflict": "error" }
}
`

func cliDirEntries(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	return names
}

func TestCLICustomExtensionDirectoryAndExplicitDiscovery(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, ".prereviewcal.json")
	writeFile(t, cfg, navobjConfigJSON)
	objs := filepath.Join(dir, "objs")
	if err := os.MkdirAll(objs, 0o755); err != nil {
		t.Fatal(err)
	}
	standard := filepath.Join(objs, "c50920 - Custom Extension.navobj")
	nonstandard := filepath.Join(objs, "copy of object.navobj")
	cal := filepath.Join(objs, "c50920 - Ignored.cal")
	txt := filepath.Join(objs, "c50920 - Ignored.txt")
	backup := filepath.Join(objs, "c50920 - Custom Extension.navobj.bak")
	wrong := filepath.Join(objs, "c50920 - Wrong.nav")
	for _, path := range []string{standard, nonstandard, cal, txt, backup, wrong} {
		writeFile(t, path, coDirtySource)
	}
	before := cliDirEntries(t, objs)

	var stdout, stderr bytes.Buffer
	if code := Run([]string{"fix", "--config", cfg, "--only", "CAL001", objs}, &stdout, &stderr); code != 0 {
		t.Fatalf("directory fix exit=%d stdout=%s stderr=%s", code, &stdout, &stderr)
	}
	for _, path := range []string{standard, nonstandard} {
		if got := readFile(t, path); got == coDirtySource || strings.Contains(got, "UnusedL") {
			t.Fatalf("selected object %s was not fixed:\n%s", filepath.Base(path), got)
		}
	}
	for _, path := range []string{cal, txt, backup, wrong} {
		if got := readFile(t, path); got != coDirtySource {
			t.Fatalf("unconfigured file %s was modified", filepath.Base(path))
		}
	}
	if after := cliDirEntries(t, objs); strings.Join(after, "|") != strings.Join(before, "|") {
		t.Fatalf("directory entries changed: before=%v after=%v", before, after)
	}

	explicitNavobj := filepath.Join(dir, "explicit-object.navobj")
	writeFile(t, explicitNavobj, coDirtySource)
	stdout.Reset()
	stderr.Reset()
	if code := Run([]string{"fix", "--config", cfg, "--only", "CAL001", explicitNavobj}, &stdout, &stderr); code != 0 {
		t.Fatalf("explicit navobj fix exit=%d stdout=%s stderr=%s", code, &stdout, &stderr)
	}
	if got := readFile(t, explicitNavobj); got == coDirtySource || strings.Contains(got, "UnusedL") {
		t.Fatalf("explicit non-standard .navobj object was not fixed:\n%s", got)
	}

	for _, name := range []string{"explicit.cal", "explicit.txt.bak"} {
		explicitWrong := filepath.Join(dir, name)
		writeFile(t, explicitWrong, coDirtySource)
		stdout.Reset()
		stderr.Reset()
		if code := Run([]string{"fix", "--config", cfg, "--only", "CAL001", explicitWrong}, &stdout, &stderr); code != 0 {
			t.Fatalf("explicit wrong extension %s exit=%d stdout=%s stderr=%s", name, code, &stdout, &stderr)
		}
		if got := readFile(t, explicitWrong); got != coDirtySource {
			t.Fatalf("explicit wrong extension %s was modified", name)
		}
		if !strings.Contains(stderr.String(), ".navobj") {
			t.Fatalf("expected localized no-files message naming .navobj, got %q", stderr.String())
		}
	}
}

func TestCLIDefaultExtensionDirectoryAndExplicitDiscovery(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, ".prereviewcal.json")
	writeFile(t, cfg, `{"rules":{"CAL005":{"enabled":false}}}`)
	objs := filepath.Join(dir, "objs")
	if err := os.MkdirAll(objs, 0o755); err != nil {
		t.Fatal(err)
	}
	standard := filepath.Join(objs, "c50920 - Default Extension.txt")
	nonstandard := filepath.Join(objs, "arbitrary name.txt")
	cal := filepath.Join(objs, "c50920 - Ignored.cal")
	navobj := filepath.Join(objs, "c50920 - Ignored.navobj")
	backup := filepath.Join(objs, "c50920 - Default Extension.txt.bak")
	for _, path := range []string{standard, nonstandard, cal, navobj, backup} {
		writeFile(t, path, coDirtySource)
	}
	before := cliDirEntries(t, objs)

	var stdout, stderr bytes.Buffer
	if code := Run([]string{"fix", "--config", cfg, "--only", "CAL001", objs}, &stdout, &stderr); code != 0 {
		t.Fatalf("directory fix exit=%d stdout=%s stderr=%s", code, &stdout, &stderr)
	}
	for _, path := range []string{standard, nonstandard} {
		if got := readFile(t, path); got == coDirtySource || strings.Contains(got, "UnusedL") {
			t.Fatalf("selected object %s was not fixed:\n%s", filepath.Base(path), got)
		}
	}
	for _, path := range []string{cal, navobj, backup} {
		if got := readFile(t, path); got != coDirtySource {
			t.Fatalf("unconfigured file %s was modified", filepath.Base(path))
		}
	}
	if after := cliDirEntries(t, objs); strings.Join(after, "|") != strings.Join(before, "|") {
		t.Fatalf("directory entries changed: before=%v after=%v", before, after)
	}

	explicitCal := filepath.Join(dir, "explicit.cal")
	writeFile(t, explicitCal, coDirtySource)
	stdout.Reset()
	stderr.Reset()
	if code := Run([]string{"fix", "--config", cfg, "--only", "CAL001", explicitCal}, &stdout, &stderr); code != 0 {
		t.Fatalf("explicit .cal fix exit=%d stdout=%s stderr=%s", code, &stdout, &stderr)
	}
	if got := readFile(t, explicitCal); got != coDirtySource {
		t.Fatal("explicit .cal file was modified under default .txt configuration")
	}
	if !strings.Contains(stderr.String(), ".txt") || strings.Contains(stderr.String(), ".cal") {
		t.Fatalf("expected no-files message naming .txt only, got %q", stderr.String())
	}
}

func TestCLINoFilesMessageLocalizedForConfiguredExtension(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, ".prereviewcal.json")
	writeFile(t, cfg, navobjConfigJSON)
	objs := filepath.Join(dir, "objs")
	if err := os.MkdirAll(objs, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(objs, "c50920 - Ignored.cal"), coDirtySource)
	writeFile(t, filepath.Join(objs, "c50920 - Ignored.txt"), coDirtySource)

	for _, language := range []string{"enu", "rus"} {
		var stdout, stderr bytes.Buffer
		if code := Run([]string{"check", "--config", cfg, "--language", language, objs}, &stdout, &stderr); code != 0 {
			t.Fatalf("%s: check exit=%d stdout=%s stderr=%s", language, code, &stdout, &stderr)
		}
		msg := stderr.String()
		if !strings.Contains(msg, ".navobj") || strings.Contains(msg, ".cal") || strings.Contains(msg, ".txt") {
			t.Fatalf("%s: message must name only the configured extension, got %q", language, msg)
		}
	}
}

func TestCAL040NavobjNonstandardBaselineAndRename(t *testing.T) {
	repo := initTestRepo(t)
	writeFile(t, filepath.Join(repo, ".prereviewcal.json"), navobjConfigJSON)
	baselinePath := filepath.Join(repo, "legacy copy.navobj")
	baseline := readFile(t, filepath.Join(repoRootForTest(t), "testdata", "cases", "cal040_baseline_immutable", "baseline", "t50050 - Priority Alpha.txt"))
	writeFile(t, baselinePath, baseline)
	runGitCmd(t, repo, "add", filepath.Base(baselinePath))
	runGitCmd(t, repo, "commit", "-m", "non-standard baseline")

	source := readFile(t, filepath.Join(repoRootForTest(t), "testdata", "cases", "cal040_baseline_immutable", "input", "t50050 - Incoming Beta.txt"))
	incomingPath := filepath.Join(repo, "new duplicate.navobj")
	wrongCal := filepath.Join(repo, "wrong duplicate.cal")
	writeFile(t, incomingPath, source)
	writeFile(t, wrongCal, source)

	var stdout, stderr bytes.Buffer
	if code := Run([]string{"fix", "--git-base", "HEAD", "--priority-ref", "HEAD", "--only", "CAL040", "--repo", repo}, &stdout, &stderr); code != 0 {
		t.Fatalf("fix exit=%d stdout=%s stderr=%s", code, &stdout, &stderr)
	}
	if got := readFile(t, baselinePath); got != baseline {
		t.Fatal("non-standard baseline object was modified")
	}
	if got := readFile(t, wrongCal); got != source {
		t.Fatal("wrong extension duplicate .cal was modified")
	}
	renamed := filepath.Join(repo, "t50051 - Incoming Beta.navobj")
	got := readFile(t, renamed)
	if !strings.HasPrefix(got, "OBJECT Table 50051 Incoming Beta") {
		t.Fatalf("renamed object has wrong header:\n%s", firstLine(got))
	}
	if _, err := os.Stat(incomingPath); !os.IsNotExist(err) {
		t.Fatalf("old non-standard path still present: %v", err)
	}
	if _, err := os.Stat(filepath.Join(repo, "t50051 - Incoming Beta.txt")); !os.IsNotExist(err) {
		t.Fatalf("rename changed the configured extension: %v", err)
	}
}
