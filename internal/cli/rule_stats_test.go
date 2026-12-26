package cli

import (
	"bytes"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"prereviewcal/internal/report"
)

// rsWriteReport writes a check-style JSON report with the given findings and
// the given analyzed files.
func rsWriteReport(t *testing.T, path string, files []string, findings ...report.Finding) {
	t.Helper()
	rep := report.Report{Version: report.SchemaVersion, Findings: findings}
	for _, f := range files {
		rep.Files = append(rep.Files, report.FileSummary{File: f})
	}
	var buf bytes.Buffer
	if err := report.WriteJSON(&buf, &rep); err != nil {
		t.Fatal(err)
	}
	coWriteFile(t, path, buf.Bytes())
}

// rsSnapshots writes a three-snapshot MR history into dir and returns the paths.
//
//	snapshot 1: A CAL001 f.txt:10, B CAL020 f.txt:20, C CAL001 g.txt:5
//	snapshot 2: A kept, B fixed, C out of diff (g.txt gone), D CAL001 f.txt:30 new
//	snapshot 3: A shifted to A' f.txt:12, D kept
//
// Expected per rule: CAL001 total 4, shifted 1, out-of-diff 1, remaining 2;
// CAL020 total 1, fixed 1.
func rsSnapshots(t *testing.T, dir string) []string {
	t.Helper()
	a := report.Finding{File: "f.txt", Line: 10, Rule: "CAL001", Severity: "warning", Message: "unused", CodeSnippet: "SNIP-A", Fingerprint: "fa"}
	b := report.Finding{File: "f.txt", Line: 20, Rule: "CAL020", Severity: "warning", Message: "parens", CodeSnippet: "SNIP-B", Fingerprint: "fb"}
	c := report.Finding{File: "g.txt", Line: 5, Rule: "CAL001", Severity: "warning", Message: "unused2", CodeSnippet: "SNIP-C", Fingerprint: "fc"}
	d := report.Finding{File: "f.txt", Line: 30, Rule: "CAL001", Severity: "warning", Message: "unused3", CodeSnippet: "SNIP-D", Fingerprint: "fd"}
	shifted := report.Finding{File: "f.txt", Line: 12, Rule: "CAL001", Severity: "warning", Message: "unused", CodeSnippet: "SNIP-A", Fingerprint: "fa2"}

	paths := []string{
		filepath.Join(dir, "s1.json"),
		filepath.Join(dir, "s2.json"),
		filepath.Join(dir, "s3.json"),
	}
	rsWriteReport(t, paths[0], []string{"f.txt", "g.txt"}, a, b, c)
	rsWriteReport(t, paths[1], []string{"f.txt"}, a, d)
	rsWriteReport(t, paths[2], []string{"f.txt"}, shifted, d)
	return paths
}

func rsDecodeStats(t *testing.T, data []byte) report.MRStatsReport {
	t.Helper()
	var stats report.MRStatsReport
	if err := json.Unmarshal(data, &stats); err != nil {
		t.Fatalf("stdout is not valid MRStatsReport JSON: %v\n%s", err, data)
	}
	return stats
}

func TestRuleStatsPositionalMarkdown(t *testing.T) {
	dir := t.TempDir()
	paths := rsSnapshots(t, dir)

	code, stdout, stderr := coRun(append([]string{"rule-stats"}, paths...)...)
	if code != 0 {
		t.Fatalf("rule-stats exit code = %d, want 0 (stderr=%s)", code, stderr)
	}
	out := string(stdout)
	for _, row := range []string{
		"| CAL001 | 4 | 0 | 1 | 0 | 1 | 2 | 0.0% |",
		"| CAL020 | 1 | 1 | 0 | 0 | 0 | 0 | 100.0% |",
		"| **Total** | 5 | 1 | 1 | 0 | 1 | 2 | 33.3% |",
	} {
		if !strings.Contains(out, row) {
			t.Fatalf("markdown missing row %q:\n%s", row, out)
		}
	}
}

func TestRuleStatsPositionalJSON(t *testing.T) {
	dir := t.TempDir()
	paths := rsSnapshots(t, dir)

	code, stdout, stderr := coRun(append([]string{"rule-stats", "--format", "json"}, paths...)...)
	if code != 0 {
		t.Fatalf("rule-stats --format json exit code = %d, want 0 (stderr=%s)", code, stderr)
	}
	stats := rsDecodeStats(t, stdout)
	s := stats.Summary
	if s.MRCount != 1 || s.SnapshotCount != 3 {
		t.Fatalf("summary counts = %+v, want MRCount 1 SnapshotCount 3", s)
	}
	if s.TotalIntroduced != 5 || s.ResolvedFixed != 1 || s.ResolvedShifted != 1 || s.ResolvedOutOfDiff != 1 || s.ResolvedRenamed != 0 || s.Remaining != 2 {
		t.Fatalf("summary = %+v", s)
	}
	if math.Abs(s.FixRate-1.0/3.0) > 1e-9 {
		t.Fatalf("summary FixRate = %v, want 1/3", s.FixRate)
	}
	if len(stats.Rules) != 2 || stats.Rules[0].Rule != "CAL001" || stats.Rules[1].Rule != "CAL020" {
		t.Fatalf("rules = %+v, want CAL001 then CAL020", stats.Rules)
	}
	if r := stats.Rules[0]; r.ResolvedShifted != 1 || r.ResolvedOutOfDiff != 1 || r.Remaining != 2 || r.FixRate != 0 {
		t.Fatalf("CAL001 = %+v", r)
	}
	if r := stats.Rules[1]; r.ResolvedFixed != 1 || r.FixRate != 1 {
		t.Fatalf("CAL020 = %+v", r)
	}
}

func TestRuleStatsRepeatedMRFlag(t *testing.T) {
	dir := t.TempDir()
	paths := rsSnapshots(t, dir)
	single := filepath.Join(dir, "single.json")
	rsWriteReport(t, single, []string{"f.txt"}, report.Finding{File: "f.txt", Line: 1, Rule: "CAL001", Message: "m", Fingerprint: "x"})

	code, stdout, stderr := coRun("rule-stats", "--format", "json",
		"--mr", strings.Join(paths[:2], ","),
		"--mr", " "+paths[2]+", "+single)
	if code != 0 {
		t.Fatalf("repeated --mr exit code = %d, want 0 (stderr=%s)", code, stderr)
	}
	stats := rsDecodeStats(t, stdout)
	if stats.Summary.MRCount != 2 || stats.Summary.SnapshotCount != 4 {
		t.Fatalf("summary = %+v, want MRCount 2 SnapshotCount 4", stats.Summary)
	}
}

func TestRuleStatsDirectoryWithOutput(t *testing.T) {
	dir := t.TempDir()
	reports := filepath.Join(dir, "reports")
	paths := rsSnapshots(t, reports)
	// Lexicographic order must decide the sequence: rename into sortable names
	// and add a non-JSON file that must be ignored.
	for i, src := range paths {
		dst := filepath.Join(reports, string(rune('a'+i))+".json")
		if err := os.Rename(src, dst); err != nil {
			t.Fatal(err)
		}
	}
	coWriteFile(t, filepath.Join(reports, "notes.txt"), []byte("not a report"))
	out := filepath.Join(dir, "stats.json")

	code, stdout, stderr := coRun("rule-stats", "--format", "json", "--output", out, reports)
	if code != 0 {
		t.Fatalf("rule-stats directory exit code = %d, want 0 (stderr=%s)", code, stderr)
	}
	if len(stdout) != 0 {
		t.Fatalf("--output must keep stdout empty, got:\n%s", stdout)
	}
	stats := rsDecodeStats(t, coMustRead(t, out))
	if stats.Summary.SnapshotCount != 3 || stats.Summary.ResolvedFixed != 1 || stats.Summary.Remaining != 2 {
		t.Fatalf("directory stats = %+v", stats.Summary)
	}
}

func TestRuleStatsErrors(t *testing.T) {
	dir := t.TempDir()
	paths := rsSnapshots(t, dir)
	bad := filepath.Join(dir, "bad.json")
	coWriteFile(t, bad, []byte("{not json"))
	empty := filepath.Join(dir, "empty")
	if err := os.MkdirAll(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(dir, "missing.json")

	cases := []struct {
		name    string
		args    []string
		wantErr string
	}{
		{"no arguments", []string{"rule-stats", "--language", "enu"}, "no reports given"},
		{"invalid json", []string{"rule-stats", "--language", "enu", bad}, "invalid report"},
		{"unknown format", []string{"rule-stats", "--language", "enu", "--format", "xml", paths[0]}, "unknown --format"},
		{"missing file", []string{"rule-stats", "--language", "enu", missing}, "cannot read"},
		{"empty directory", []string{"rule-stats", "--language", "enu", empty}, "no *.json reports"},
		{"mr with positional", []string{"rule-stats", "--language", "enu", "--mr", paths[0], paths[1]}, "cannot be combined"},
		{"empty mr", []string{"rule-stats", "--language", "enu", "--mr", ","}, "lists no report files"},
		{"bad language", []string{"rule-stats", "--language", "de", paths[0]}, "--language must be"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, stdout, stderr := coRun(tc.args...)
			if code != 2 {
				t.Fatalf("exit code = %d, want 2 (stdout=%s stderr=%s)", code, stdout, stderr)
			}
			if len(stdout) != 0 {
				t.Fatalf("errors must not write stdout, got:\n%s", stdout)
			}
			if !strings.Contains(string(stderr), tc.wantErr) {
				t.Fatalf("stderr = %q, want substring %q", stderr, tc.wantErr)
			}
		})
	}
}

func TestRuleStatsErrorsLocalized(t *testing.T) {
	code, _, stderr := coRun("rule-stats", "--language", "enu")
	if code != 2 || !strings.Contains(string(stderr), "no reports given") {
		t.Fatalf("enu error: code=%d stderr=%q", code, stderr)
	}
	code, _, stderr = coRun("rule-stats")
	if code != 2 || !strings.Contains(string(stderr), "не указаны отчёты") {
		t.Fatalf("default-language error: code=%d stderr=%q", code, stderr)
	}
}
