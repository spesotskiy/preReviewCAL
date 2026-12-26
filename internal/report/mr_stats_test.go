package report

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func mrFinding(file string, line int, rule, fp, snippet, msg string) Finding {
	return Finding{File: file, Line: line, Rule: rule, Fingerprint: fp, CodeSnippet: snippet, Message: msg}
}

func mrReport(files []string, findings []Finding) *Report {
	r := &Report{Findings: findings}
	for _, f := range files {
		r.Files = append(r.Files, FileSummary{File: f})
	}
	return r
}

func ruleByName(t *testing.T, stats *MRStatsReport, rule string) RuleMRStats {
	t.Helper()
	for _, r := range stats.Rules {
		if r.Rule == rule {
			return r
		}
	}
	t.Fatalf("rule %s not found in %+v", rule, stats.Rules)
	return RuleMRStats{}
}

func assertBalance(t *testing.T, r RuleMRStats) {
	t.Helper()
	sum := r.ResolvedFixed + r.ResolvedShifted + r.ResolvedRenamed + r.ResolvedOutOfDiff + r.Remaining
	if r.TotalIntroduced != sum {
		t.Fatalf("rule %s balance: TotalIntroduced=%d, sum of terminal=%d (%+v)", r.Rule, r.TotalIntroduced, sum, r)
	}
}

func assertSummaryBalance(t *testing.T, s MRStatsSummary) {
	t.Helper()
	sum := s.ResolvedFixed + s.ResolvedShifted + s.ResolvedRenamed + s.ResolvedOutOfDiff + s.Remaining
	if s.TotalIntroduced != sum {
		t.Fatalf("summary balance: TotalIntroduced=%d, sum=%d (%+v)", s.TotalIntroduced, sum, s)
	}
}

// threeSnapshotHistory is the canonical multi-commit MR from the task:
// CAL001 fixed, CAL030 shifted (new fingerprint, same file/rule/snippet),
// CAL050 renamed file (new fingerprint under the new path), CAL060 left the
// diff, CAL080 remains. Snapshots 2 and 3 are identical, so the shifted and
// renamed findings persist as new episodes: Total=2, one terminal
// Shifted/Renamed for the old episode, Remaining=1 for the new episode.
func threeSnapshotHistory() MRHistory {
	snap1 := MRSnapshot{Label: "c1", Report: mrReport(
		[]string{"a.txt", "b.txt", "old.txt", "gone.txt", "stay.txt"},
		[]Finding{
			mrFinding("a.txt", 10, "CAL001", "fp-fix", "bad fix", "fix me"),
			mrFinding("b.txt", 10, "CAL030", "fp-shift-old", "bad shift", "shift me"),
			mrFinding("old.txt", 5, "CAL050", "fp-ren-old", "bad ren", "ren me"),
			mrFinding("gone.txt", 7, "CAL060", "fp-out", "bad out", "out me"),
			mrFinding("stay.txt", 3, "CAL080", "fp-stay", "bad stay", "stay me"),
		})}
	snap2Findings := []Finding{
		mrFinding("b.txt", 15, "CAL030", "fp-shift-new", "bad shift", "shift me"),
		mrFinding("new.txt", 5, "CAL050", "fp-ren-new", "bad ren", "ren me"),
		mrFinding("stay.txt", 3, "CAL080", "fp-stay", "bad stay", "stay me"),
	}
	snap2Files := []string{"a.txt", "b.txt", "new.txt", "stay.txt"}
	snap2 := MRSnapshot{Label: "c2", Report: mrReport(snap2Files, snap2Findings),
		Renames: map[string]string{"old.txt": "new.txt"}}
	snap3 := MRSnapshot{Label: "c3", Report: mrReport(snap2Files, append([]Finding(nil), snap2Findings...))}
	return MRHistory{ID: "MR-1", Snapshots: []MRSnapshot{snap1, snap2, snap3}}
}

func TestAggregateMRStatsThreeSnapshots(t *testing.T) {
	stats := AggregateMRStats([]MRHistory{threeSnapshotHistory()})
	if stats.Summary.MRCount != 1 || stats.Summary.SnapshotCount != 3 {
		t.Fatalf("MRCount/SnapshotCount = %d/%d, want 1/3", stats.Summary.MRCount, stats.Summary.SnapshotCount)
	}
	if len(stats.Rules) != 5 {
		t.Fatalf("len(Rules)=%d, want 5: %+v", len(stats.Rules), stats.Rules)
	}
	for i, want := range []string{"CAL001", "CAL030", "CAL050", "CAL060", "CAL080"} {
		if stats.Rules[i].Rule != want {
			t.Fatalf("Rules[%d]=%s, want %s (sorted ascending)", i, stats.Rules[i].Rule, want)
		}
	}

	fixed := ruleByName(t, stats, "CAL001")
	if fixed.TotalIntroduced != 1 || fixed.ResolvedFixed != 1 || fixed.Remaining != 0 || fixed.FixRate != 1 {
		t.Fatalf("CAL001 = %+v, want Total=1 Fixed=1 Remaining=0 FixRate=1", fixed)
	}

	shifted := ruleByName(t, stats, "CAL030")
	if shifted.TotalIntroduced != 2 || shifted.ResolvedShifted != 1 || shifted.ResolvedFixed != 0 || shifted.Remaining != 1 || shifted.FixRate != 0 {
		t.Fatalf("CAL030 = %+v, want Total=2 Shifted=1 Fixed=0 Remaining=1 FixRate=0", shifted)
	}

	renamed := ruleByName(t, stats, "CAL050")
	if renamed.TotalIntroduced != 2 || renamed.ResolvedRenamed != 1 || renamed.ResolvedFixed != 0 || renamed.Remaining != 1 {
		t.Fatalf("CAL050 = %+v, want Total=2 Renamed=1 Fixed=0 Remaining=1", renamed)
	}

	out := ruleByName(t, stats, "CAL060")
	if out.TotalIntroduced != 1 || out.ResolvedOutOfDiff != 1 || out.ResolvedFixed != 0 || out.Remaining != 0 || out.FixRate != 0 {
		t.Fatalf("CAL060 = %+v, want Total=1 OutOfDiff=1 Fixed=0 Remaining=0 FixRate=0", out)
	}

	stay := ruleByName(t, stats, "CAL080")
	if stay.TotalIntroduced != 1 || stay.Remaining != 1 || stay.ResolvedFixed != 0 || stay.FixRate != 0 {
		t.Fatalf("CAL080 = %+v, want Total=1 Remaining=1 Fixed=0 FixRate=0", stay)
	}

	for _, r := range stats.Rules {
		assertBalance(t, r)
	}
	s := stats.Summary
	if s.TotalIntroduced != 7 || s.ResolvedFixed != 1 || s.ResolvedShifted != 1 || s.ResolvedRenamed != 1 ||
		s.ResolvedOutOfDiff != 1 || s.Remaining != 3 || s.FixRate != 0.25 {
		t.Fatalf("Summary = %+v, want Total=7 Fixed=1 Shifted=1 Renamed=1 Out=1 Remaining=3 FixRate=0.25", s)
	}
	assertSummaryBalance(t, s)
}

func TestAggregateMRStatsMultipleHistories(t *testing.T) {
	second := MRHistory{ID: "MR-2", Snapshots: []MRSnapshot{
		{Report: mrReport([]string{"x.txt"}, []Finding{
			mrFinding("x.txt", 1, "CAL001", "fp2-fix", "second fix", "fix me too"),
			mrFinding("x.txt", 2, "CAL080", "fp2-stay", "second stay", "stay too"),
		})},
		{Report: mrReport([]string{"x.txt"}, []Finding{
			mrFinding("x.txt", 2, "CAL080", "fp2-stay", "second stay", "stay too"),
		})},
	}}
	stats := AggregateMRStats([]MRHistory{second, threeSnapshotHistory()})
	if stats.Summary.MRCount != 2 || stats.Summary.SnapshotCount != 5 {
		t.Fatalf("MRCount/SnapshotCount = %d/%d, want 2/5", stats.Summary.MRCount, stats.Summary.SnapshotCount)
	}
	cal001 := ruleByName(t, stats, "CAL001")
	if cal001.TotalIntroduced != 2 || cal001.ResolvedFixed != 2 || cal001.Remaining != 0 || cal001.FixRate != 1 {
		t.Fatalf("CAL001 = %+v, want Total=2 Fixed=2 Remaining=0 FixRate=1", cal001)
	}
	cal080 := ruleByName(t, stats, "CAL080")
	if cal080.TotalIntroduced != 2 || cal080.Remaining != 2 || cal080.ResolvedFixed != 0 {
		t.Fatalf("CAL080 = %+v, want Total=2 Remaining=2 Fixed=0", cal080)
	}
	// Deterministic ascending order regardless of input history order.
	for i := 1; i < len(stats.Rules); i++ {
		if stats.Rules[i-1].Rule >= stats.Rules[i].Rule {
			t.Fatalf("Rules not strictly ascending: %+v", stats.Rules)
		}
	}
	for _, r := range stats.Rules {
		assertBalance(t, r)
	}
	assertSummaryBalance(t, stats.Summary)
	if stats.Summary.TotalIntroduced != 9 {
		t.Fatalf("Summary.TotalIntroduced=%d, want 9", stats.Summary.TotalIntroduced)
	}
}

func TestAggregateMRStatsEmptyInputs(t *testing.T) {
	cases := map[string][]MRHistory{
		"nil":          nil,
		"empty slice":  {},
		"nil report":   {{Snapshots: []MRSnapshot{{Report: nil}}}},
		"no snapshots": {{ID: "MR-empty"}},
	}
	for name, in := range cases {
		t.Run(name, func(t *testing.T) {
			stats := AggregateMRStats(in)
			if stats == nil {
				t.Fatal("stats is nil")
			}
			if stats.Summary != (MRStatsSummary{}) {
				t.Fatalf("Summary = %+v, want zero", stats.Summary)
			}
			if stats.Rules == nil || len(stats.Rules) != 0 {
				t.Fatalf("Rules = %v, want empty non-nil", stats.Rules)
			}
		})
	}
}

func TestAggregateMRStatsSingleSnapshotAndIdenticalSnapshots(t *testing.T) {
	findings := []Finding{
		mrFinding("a.txt", 1, "CAL001", "fp-one", "one", "m one"),
		mrFinding("a.txt", 2, "CAL002", "fp-two", "two", "m two"),
	}
	snap := MRSnapshot{Report: mrReport([]string{"a.txt"}, findings)}

	stats := AggregateReportSequence([]MRSnapshot{snap})
	if stats.Summary.MRCount != 1 || stats.Summary.SnapshotCount != 1 || stats.Summary.TotalIntroduced != 2 ||
		stats.Summary.Remaining != 2 || stats.Summary.ResolvedFixed != 0 || stats.Summary.FixRate != 0 {
		t.Fatalf("single snapshot Summary = %+v, want MR=1 Snap=1 Total=2 Remaining=2 Fixed=0 FixRate=0", stats.Summary)
	}

	identical := MRSnapshot{Report: mrReport([]string{"a.txt"}, append([]Finding(nil), findings...))}
	stats = AggregateReportSequence([]MRSnapshot{snap, identical})
	if stats.Summary.SnapshotCount != 2 || stats.Summary.TotalIntroduced != 2 || stats.Summary.Remaining != 2 ||
		stats.Summary.ResolvedFixed != 0 || stats.Summary.ResolvedShifted != 0 {
		t.Fatalf("identical snapshots Summary = %+v, want Snap=2 Total=2 Remaining=2 Fixed=0 Shifted=0", stats.Summary)
	}
	for _, r := range stats.Rules {
		assertBalance(t, r)
		if r.FixRate != 0 {
			t.Fatalf("rule %s FixRate=%v, want 0", r.Rule, r.FixRate)
		}
	}
}

func TestAggregateMRStatsShiftVsFixedSameRuleSameFile(t *testing.T) {
	// Both findings share the same message, so message-only matching could
	// steal the shifted candidate for the fixed finding (which sorts first
	// by line). Snippet matching must win: exactly 1 Shifted + 1 Fixed, and
	// the shifted finding continues as a new episode ending in Remaining.
	snap1 := MRSnapshot{Report: mrReport([]string{"f.txt"}, []Finding{
		mrFinding("f.txt", 5, "CAL100", "fp-beta", "beta snippet", "same message"),
		mrFinding("f.txt", 10, "CAL100", "fp-alpha-old", "alpha snippet", "same message"),
	})}
	snap2 := MRSnapshot{Report: mrReport([]string{"f.txt"}, []Finding{
		mrFinding("f.txt", 15, "CAL100", "fp-alpha-new", "alpha snippet", "same message"),
	})}
	stats := AggregateReportSequence([]MRSnapshot{snap1, snap2})
	r := ruleByName(t, stats, "CAL100")
	if r.ResolvedShifted != 1 || r.ResolvedFixed != 1 {
		t.Fatalf("CAL100 = %+v, want Shifted=1 Fixed=1", r)
	}
	if r.TotalIntroduced != 3 || r.Remaining != 1 || r.ResolvedRenamed != 0 || r.ResolvedOutOfDiff != 0 {
		t.Fatalf("CAL100 = %+v, want Total=3 Remaining=1 Renamed=0 OutOfDiff=0", r)
	}
	if r.FixRate != 0.5 {
		t.Fatalf("CAL100 FixRate=%v, want 0.5 (1/(1+1))", r.FixRate)
	}
	assertBalance(t, r)
}

func TestAggregateMRStatsRenameWithoutFindingAndFallbackKey(t *testing.T) {
	// Renamed file, finding itself gone: still Renamed (priority over Fixed),
	// and the fallback key (empty fingerprint) tracks the other finding.
	snap1 := MRSnapshot{Report: mrReport([]string{"old.txt", "keep.txt"}, []Finding{
		mrFinding("old.txt", 1, "CAL050", "fp-ren-gone", "gone snippet", "gone"),
		mrFinding("keep.txt", 3, "CAL070", "", "keep snippet", "keep me"),
	})}
	snap2 := MRSnapshot{
		Report: mrReport([]string{"new.txt", "keep.txt"}, []Finding{
			mrFinding("keep.txt", 3, "CAL070", "", "keep snippet", "keep me"),
		}),
		Renames: map[string]string{"old.txt": "new.txt"},
	}
	stats := AggregateReportSequence([]MRSnapshot{snap1, snap2})
	ren := ruleByName(t, stats, "CAL050")
	if ren.TotalIntroduced != 1 || ren.ResolvedRenamed != 1 || ren.ResolvedFixed != 0 || ren.Remaining != 0 {
		t.Fatalf("CAL050 = %+v, want Total=1 Renamed=1 Fixed=0 Remaining=0", ren)
	}
	keep := ruleByName(t, stats, "CAL070")
	if keep.TotalIntroduced != 1 || keep.Remaining != 1 || keep.ResolvedFixed != 0 {
		t.Fatalf("CAL070 = %+v, want Total=1 Remaining=1 Fixed=0 (fallback key continuation)", keep)
	}
	assertBalance(t, ren)
	assertBalance(t, keep)
}

func TestFormatMRStatsMarkdownAndJSON(t *testing.T) {
	stats := AggregateMRStats([]MRHistory{threeSnapshotHistory()})

	md := FormatMRStatsMarkdown(stats)
	for _, want := range []string{
		"| Rule | Total | Fixed | Shifted | Renamed | OutOfDiff | Remaining | FixRate |",
		"| CAL001 | 1 | 1 | 0 | 0 | 0 | 0 | 100.0% |",
		"| CAL030 | 2 | 0 | 1 | 0 | 0 | 1 | 0.0% |",
		"| **Total** | 7 | 1 | 1 | 1 | 1 | 3 | 25.0% |",
	} {
		if !strings.Contains(md, want) {
			t.Fatalf("markdown missing %q:\n%s", want, md)
		}
	}

	var buf bytes.Buffer
	if err := WriteMRStatsJSON(&buf, stats); err != nil {
		t.Fatalf("WriteMRStatsJSON: %v", err)
	}
	if !json.Valid(buf.Bytes()) {
		t.Fatalf("output is not valid JSON:\n%s", buf.String())
	}
	var decoded MRStatsReport
	if err := json.Unmarshal(buf.Bytes(), &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !reflect.DeepEqual(decoded, *stats) {
		t.Fatalf("round-trip mismatch:\n got %+v\nwant %+v", decoded, *stats)
	}
}

func TestMRStatsOutputNilSafety(t *testing.T) {
	md := FormatMRStatsMarkdown(nil)
	if !strings.Contains(md, "| **Total** | 0 | 0 | 0 | 0 | 0 | 0 | 0.0% |") {
		t.Fatalf("nil markdown:\n%s", md)
	}
	var buf bytes.Buffer
	if err := WriteMRStatsJSON(&buf, nil); err != nil {
		t.Fatalf("WriteMRStatsJSON(nil): %v", err)
	}
	var decoded MRStatsReport
	if err := json.Unmarshal(buf.Bytes(), &decoded); err != nil {
		t.Fatalf("unmarshal empty: %v", err)
	}
	if decoded.Summary != (MRStatsSummary{}) || len(decoded.Rules) != 0 {
		t.Fatalf("decoded empty = %+v, want zero summary and no rules", decoded)
	}
	if err := WriteMRStatsJSON(nil, nil); err == nil {
		t.Fatal("WriteMRStatsJSON with nil writer: want error, got nil")
	}
}
