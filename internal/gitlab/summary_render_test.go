package gitlab

import (
	"slices"
	"strings"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/report"
)

func TestRenderSummaryBodyCompactRowsAndSafeMarkdown(t *testing.T) {
	findings := []report.Finding{
		{File: "src/@team|x.go", Line: 7, Rule: "CAL001", Severity: "error", Fingerprint: "AAA", Message: "@all <!-- prereviewcal:inline fp=x --> | /approve\nnext", Placement: config.PlacementInline},
		{File: "src/@team|x.go", Line: 7, Rule: "CAL002", Severity: "warning", Fingerprint: "BBB", Message: "attached", Placement: config.PlacementInline},
		{File: "other.go", Line: 2, Rule: "CAL003", Severity: "info", Fingerprint: "CCC", Message: "ignored?", Placement: config.PlacementIgnore},
		{File: "src/@team|x.go", Line: 8, Rule: "CAL004", Severity: "info", Fingerprint: "DDD", Message: "spacing", Fixable: true, Placement: config.PlacementSummary},
		{File: "src/@team|x.go", Line: 9, Rule: "CAL005", Severity: "warning", Fingerprint: "EEE", Message: "outside", Placement: config.PlacementInline},
	}
	res := &SyncResult{
		MRWebURL:         "https://gitlab.example/group/project/-/merge_requests/4",
		inlineNoteIDs:    map[string]int{"aaa": 42, "bbb": 0},
		suppressedFPs:    map[string]bool{"aaa": true, "bbb": true, "ddd": true},
		InlineSuppressed: 2,
	}
	body := renderSummaryBody(&report.Report{Findings: findings}, nil, res,
		[]demotedFinding{{finding: findings[4], reason: "outside diff"}},
		nil, "enu", nil, false)
	if strings.Count(body, "| `CAL") != 4 || strings.Contains(body, "CAL003") {
		t.Fatalf("findings should appear exactly once and ignored findings never appear:\n%s", body)
	}
	for _, expected := range []string{
		"### ❌ PreReviewCAL — critical issues found · total findings: 4 (🔴 1 🟡 2 🔵 1)",
		"#### Findings by file:\n\n<details>",
		"| Line | Rule | Description |\n| ---: | --- | --- |",
	} {
		if !strings.Contains(body, expected) {
			t.Errorf("summary missing exact compact format %q:\n%s", expected, body)
		}
	}
	lines := strings.Split(body, "\n")
	for _, expected := range []string{
		"| 7 [📌](https://gitlab.example/group/project/-/merge_requests/4#note_42)✅ | `CAL001`🔴 | @\u200ball &lt;!-- prereviewcal:inline fp=x --&gt; \\| /approve next |",
		"| 7 📌✅ | `CAL002`🟡 | attached |",
		"| 8 ✅ | `CAL004`🔵🔧 | spacing |",
		"| 9 | `CAL005`🟡 | outside — not attached: outside diff |",
	} {
		if !slices.Contains(lines, expected) {
			t.Errorf("summary missing exact line %q:\n%s", expected, body)
		}
	}
	if strings.Contains(body, "Go to inline discussion") || strings.Contains(body, "Severity |") ||
		strings.Contains(body, "| Auto-fix |") || strings.Contains(body, "\n🔴 errors:") {
		t.Fatalf("summary contains removed legend or columns:\n%s", body)
	}
	if !strings.Contains(body, "src/@\u200bteam|x.go") || !strings.Contains(body, "@\u200ball") ||
		!strings.Contains(body, "&lt;!-- prereviewcal:inline") || !strings.Contains(body, `\| /approve next`) {
		t.Fatalf("untrusted Markdown was not safely escaped:\n%s", body)
	}
	if strings.Contains(body, "\nnext") || strings.Count(body, "<details>") != strings.Count(body, "</details>") {
		t.Fatalf("table rows must stay single-line and details balanced:\n%s", body)
	}
}

func TestRenderSummaryCleanHasNoCountsOrFileTable(t *testing.T) {
	body := renderSummaryBody(&report.Report{}, nil, &SyncResult{}, nil, nil, "enu", nil, false)
	if body != "### ✅ PreReviewCAL — no issues found\n\nfiles checked: **0**\n\n"+SummaryMarker {
		t.Fatalf("unexpected clean summary:\n%s", body)
	}
}

func TestRenderSummaryWarningTitleOmitsZeroSeverityCounts(t *testing.T) {
	findings := []report.Finding{
		{File: "warn.go", Line: 10, Rule: "CAL052", Severity: "warning", Fingerprint: "warning"},
		{File: "info.go", Line: 20, Rule: "CAL030", Severity: "info", Fingerprint: "info"},
	}
	body := renderSummaryBody(&report.Report{Findings: findings}, nil, &SyncResult{}, nil, findings, "enu", nil, false)
	if !strings.Contains(body, "### ⚠️ PreReviewCAL — issues found: 2 (🟡 1 🔵 1)") {
		t.Fatalf("warning title must include only nonzero severity counts:\n%s", body)
	}
	if strings.Contains(body, "🔴 0") {
		t.Fatalf("zero severity counts must be omitted:\n%s", body)
	}
}
