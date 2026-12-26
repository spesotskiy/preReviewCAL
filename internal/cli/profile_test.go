package cli

import (
	"bytes"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"prereviewcal/internal/report"
	"prereviewcal/internal/rules"
)

// profileRow holds the numeric columns of one pass row of the --profile table.
type profileRow struct {
	calls, reparses, diags, edits, cacheHits, cacheMisses int
}

// parseProfileTable extracts the header line and pass rows from stderr written
// with --language enu. It fails the test when no profile table is present.
func parseProfileTable(t *testing.T, stderr []byte) (string, map[string]profileRow) {
	t.Helper()
	lines := strings.Split(strings.TrimRight(string(stderr), "\n"), "\n")
	start := -1
	for i, line := range lines {
		if strings.HasPrefix(line, "profile: files=") {
			start = i
			break
		}
	}
	if start < 0 {
		t.Fatalf("no profile table in stderr:\n%s", stderr)
	}
	rows := make(map[string]profileRow)
	for _, line := range lines[start+1:] {
		fields := strings.Fields(line)
		if len(fields) != 8 || fields[0] == "pass" {
			continue
		}
		var nums [6]int
		for i := range nums {
			n, err := strconv.Atoi(fields[2+i])
			if err != nil {
				t.Fatalf("profile row %q: column %d is not a number: %v", line, i+2, err)
			}
			nums[i] = n
		}
		rows[fields[0]] = profileRow{
			calls: nums[0], reparses: nums[1], diags: nums[2],
			edits: nums[3], cacheHits: nums[4], cacheMisses: nums[5],
		}
	}
	return lines[start], rows
}

// profileObjectSource returns the dirty codeunit fixture under a different
// object ID so several copies can be checked side by side.
func profileObjectSource(id int) []byte {
	return []byte(strings.Replace(coDirtySource, "50920", strconv.Itoa(id), 1))
}

func TestCheckJSONProfileKeepsStdoutValid(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "cfg.json")
	coWriteFile(t, cfg, []byte(coConfigJSON))
	input := filepath.Join(dir, "c50930 - Profile Dirty.txt")
	coWriteFile(t, input, []byte(coDirtySource))

	code, stdout, stderr := coRun("check", "--config", cfg, "--format", "json", "--profile", "--language", "enu", input)
	if code != 1 {
		t.Fatalf("check --format json --profile exit code = %d, want 1 (stderr=%s)", code, stderr)
	}
	rep, err := report.ParseJSON(stdout)
	if err != nil {
		t.Fatalf("stdout must stay valid JSON with --profile: %v\n%s", err, stdout)
	}
	if len(rep.Findings) == 0 {
		t.Fatalf("expected findings in JSON report:\n%s", stdout)
	}
	if bytes.Contains(stdout, []byte("profile:")) {
		t.Fatalf("profile table leaked into stdout:\n%s", stdout)
	}

	header, rows := parseProfileTable(t, stderr)
	if !strings.Contains(header, "files=1 ") {
		t.Fatalf("header = %q, want files=1", header)
	}
	if !strings.Contains(string(stderr), "reparses") {
		t.Fatalf("profile table must have a reparses column:\n%s", stderr)
	}
	if row, ok := rows["CAL001"]; !ok || row.calls == 0 {
		t.Fatalf("expected executed CAL001 pass in profile, rows=%v\n%s", rows, stderr)
	}
}

func TestFixDiffProfileKeepsStdoutDiff(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "cfg.json")
	coWriteFile(t, cfg, []byte(coConfigJSON))
	input := filepath.Join(dir, "c50931 - Profile Diff.txt")
	coWriteFile(t, input, []byte(coDirtySource))

	code, stdout, stderr := coRun("fix", "--config", cfg, "--diff", "--profile", "--language", "enu", input)
	if code != 0 {
		t.Fatalf("fix --diff --profile exit code = %d, want 0 (stderr=%s)", code, stderr)
	}
	if !strings.HasPrefix(string(stdout), "--- ") || !strings.Contains(string(stdout), "\n+++ ") || !strings.Contains(string(stdout), "@@") {
		t.Fatalf("stdout must stay a unified diff with --profile:\n%s", stdout)
	}
	if strings.Contains(string(stdout), "profile:") {
		t.Fatalf("profile table leaked into stdout:\n%s", stdout)
	}
	if _, rows := parseProfileTable(t, stderr); len(rows) == 0 {
		t.Fatalf("expected pass rows in profile table:\n%s", stderr)
	}
	after := coMustRead(t, input)
	if !bytes.Equal(after, []byte(coDirtySource)) {
		t.Fatal("fix --diff must not modify the file")
	}
}

func TestProfileFlagOffByDefault(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "cfg.json")
	coWriteFile(t, cfg, []byte(coConfigJSON))
	input := filepath.Join(dir, "c50932 - Profile Off.txt")
	coWriteFile(t, input, []byte(coDirtySource))

	for _, args := range [][]string{
		{"check", "--config", cfg, "--format", "json", "--language", "enu", input},
		{"check", "--config", cfg, "--language", "enu", input},
		{"fix", "--config", cfg, "--diff", "--language", "enu", input},
	} {
		_, _, stderr := coRun(args...)
		if strings.Contains(string(stderr), "profile:") {
			t.Fatalf("%v: profile table printed without --profile:\n%s", args, stderr)
		}
	}
}

func TestProfileParallelSumsMatchSingleFileRuns(t *testing.T) {
	const copies = 8
	dir := t.TempDir()
	cfg := filepath.Join(dir, "cfg.json")
	coWriteFile(t, cfg, []byte(coConfigJSON))

	single := filepath.Join(dir, "single")
	coWriteFile(t, filepath.Join(single, "c50941 - Profile Single.txt"), profileObjectSource(50941))
	_, _, stderr := coRun("check", "--config", cfg, "--profile", "--language", "enu", single)
	header, want := parseProfileTable(t, stderr)
	if !strings.Contains(header, "files=1 ") {
		t.Fatalf("single run header = %q, want files=1", header)
	}
	if len(want) == 0 {
		t.Fatal("single run executed no passes")
	}

	multi := filepath.Join(dir, "multi")
	for i := 0; i < copies; i++ {
		name := fmt.Sprintf("c5095%d - Profile Parallel.txt", i)
		coWriteFile(t, filepath.Join(multi, name), profileObjectSource(50950+i))
	}
	_, _, stderr = coRun("check", "--config", cfg, "--profile", "--language", "enu", multi)
	header, got := parseProfileTable(t, stderr)
	if want := fmt.Sprintf("files=%d ", copies); !strings.Contains(header, want) {
		t.Fatalf("multi run header = %q, want %s", header, want)
	}
	if len(got) != len(want) {
		t.Fatalf("pass rows: got %d, want %d (rows=%v)", len(got), len(want), got)
	}
	for name, w := range want {
		g, ok := got[name]
		if !ok {
			t.Fatalf("pass %s missing from multi-file profile", name)
		}
		exact := profileRow{
			calls: w.calls * copies, reparses: w.reparses * copies, diags: w.diags * copies,
			edits: w.edits * copies, cacheHits: w.cacheHits * copies, cacheMisses: w.cacheMisses * copies,
		}
		if g != exact {
			t.Fatalf("pass %s: multi-file row %+v, want %d x single %+v = %+v", name, g, copies, w, exact)
		}
	}
}

func TestProfileSummaryAggregatesAndOrders(t *testing.T) {
	s := newProfileSummary()
	s.add(nil)
	s.add(&rules.PipelineProfile{
		Total:        3 * time.Millisecond,
		InitialParse: time.Millisecond,
		Reparses:     1,
		Passes: []rules.PassProfile{
			{Name: "CAL001", RuleIDs: []string{"CAL001"}, Duration: 2 * time.Millisecond, Calls: 1, Diagnostics: 2},
			{Name: "CAL020", Duration: 0, Calls: 0},
			{Name: "CAL030", Duration: 5 * time.Millisecond, Calls: 2, Reparses: 1, Edits: 3, CacheHits: 1},
		},
	})
	s.add(&rules.PipelineProfile{
		Total: 4 * time.Millisecond,
		Passes: []rules.PassProfile{
			{Name: "CAL001", Duration: time.Millisecond, Calls: 1, Diagnostics: 1},
			{Name: "CAL030", Duration: time.Millisecond, Calls: 1, CacheMisses: 2},
		},
	})

	if s.files != 2 || s.total != 7*time.Millisecond || s.initialParse != time.Millisecond || s.reparses != 1 {
		t.Fatalf("totals = files %d total %v initial %v reparses %d", s.files, s.total, s.initialParse, s.reparses)
	}
	rows := s.rows()
	if len(rows) != 2 || rows[0].Name != "CAL030" || rows[1].Name != "CAL001" {
		t.Fatalf("rows = %+v, want CAL030 then CAL001 (CAL020 skipped: Calls==0)", rows)
	}
	want030 := rules.PassProfile{Name: "CAL030", Duration: 6 * time.Millisecond, Calls: 3, Reparses: 1, Edits: 3, CacheHits: 1, CacheMisses: 2}
	if rows[0].Duration != want030.Duration || rows[0].Calls != want030.Calls || rows[0].Reparses != want030.Reparses ||
		rows[0].Edits != want030.Edits || rows[0].CacheHits != want030.CacheHits || rows[0].CacheMisses != want030.CacheMisses {
		t.Fatalf("CAL030 sum = %+v, want %+v", rows[0], want030)
	}
	if rows[1].Duration != 3*time.Millisecond || rows[1].Calls != 2 || rows[1].Diagnostics != 3 {
		t.Fatalf("CAL001 sum = %+v", rows[1])
	}

	var buf bytes.Buffer
	s.write(&buf, "enu")
	if !strings.HasPrefix(buf.String(), "profile: files=2 ") {
		t.Fatalf("write header:\n%s", buf.String())
	}
	if !strings.Contains(buf.String(), "CAL030") || strings.Contains(buf.String(), "CAL020") {
		t.Fatalf("write rows:\n%s", buf.String())
	}
}

func TestProfileDefaultLanguageHeader(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "cfg.json")
	coWriteFile(t, cfg, []byte(coConfigJSON))
	input := filepath.Join(dir, "c50933 - Profile Rus.txt")
	coWriteFile(t, input, []byte(coCleanSource))

	code, _, stderr := coRun("check", "--config", cfg, "--profile", input)
	if code != 0 {
		t.Fatalf("check on clean file exit code = %d, want 0 (stderr=%s)", code, stderr)
	}
	if !strings.Contains(string(stderr), "профиль: файлов=1") {
		t.Fatalf("expected Russian profile header by default:\n%s", stderr)
	}
}
