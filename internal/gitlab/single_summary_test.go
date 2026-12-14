package gitlab

import (
	"context"
	"slices"
	"strings"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/report"
)

func TestOneSummaryAcrossPipelines(t *testing.T) {
	mock, srv := newMockGitLabServer(t)
	mock.diffs = relocMRDiff()
	client := relocClient(t, srv)
	opts := SyncOptions{ProjectID: "99", MRIID: 42, Review: config.Default().Review, NotifyUser: "ivanov", PipelineID: "28", Language: "enu"}
	opts.Review.MaxInlineComments = 2
	rep := relocReport(relocFinding(2, "a1"), relocFinding(3, "b2"), relocFinding(4, "c3"),
		report.Finding{File: "other.txt", Line: 7, Rule: "CAL011", Placement: config.PlacementSummary, Severity: "info", Message: "spacing", Fingerprint: "d4"})
	rep.Findings[0].Severity = "error"
	run := func() *SyncResult {
		t.Helper()
		res, err := SyncMR(context.Background(), client, rep, opts)
		if err != nil {
			t.Fatal(err)
		}
		if len(mock.createdTopLevel) != 1 || len(mock.notes) != 0 || len(mock.createdNotes) != 0 {
			t.Fatalf("unexpected extra summary: discussions=%d notes=%v", len(mock.createdTopLevel), mock.notes)
		}
		if !opts.DryRun && mock.discussions[2].Notes[0].Body != res.SummaryBody {
			t.Fatal("the original discussion must hold the current summary")
		}
		return res
	}

	first := run()
	if first.SummaryBody != first.PipelineSummary || !strings.Contains(first.SummaryBody, "@ivanov") ||
		!slices.Equal(mock.bulkDraftIDs, []int{901, 902}) || mock.bulkPublishCalls != 1 ||
		strings.Count(first.SummaryBody, "[📌](") != 2 || strings.Count(first.SummaryBody, "| `CAL053`") != 3 ||
		!strings.Contains(first.SummaryBody, mock.mr.WebURL+"#note_101") || !strings.Contains(first.SummaryBody, "#note_102") ||
		!strings.Contains(first.SummaryBody, "<details>") || !strings.Contains(first.SummaryBody, "| `CAL011`") {
		t.Fatalf("expected real note links and all four findings in a single discussion:\n%s", first.SummaryBody)
	}
	// Resolving the second inline warning frees a slot for the overflow finding.
	mock.discussions[1].Notes[0].Resolved = true
	opts.PipelineID = "29"
	opts.DryRun = true
	writes := len(mock.mutatingCalls)
	if preview := run(); len(mock.mutatingCalls) != writes || !strings.Contains(preview.SummaryBody, "pipeline #29") {
		t.Fatal("dry run must preview the new mention without resetting the old one")
	}
	opts.DryRun = false
	second := run()
	if len(mock.summaryEdits) != 2 || strings.Contains(mock.summaryEdits[0], "@ivanov") ||
		!strings.Contains(mock.summaryEdits[1], "@ivanov") || second.InlineSuppressed != 1 ||
		strings.Count(second.SummaryBody, "[📌](") != 3 || !strings.Contains(second.SummaryBody, "#note_104") {
		t.Fatalf("expected one renewed mention and three pins:\n%s", second.SummaryBody)
	}
	for _, line := range strings.Split(second.SummaryBody, "\n") {
		if strings.Contains(line, "#note_102") && !strings.Contains(line, "✅") {
			t.Errorf("closed inline must remain visible and marked: %s", line)
		}
	}
	opts.PipelineID, opts.NotifyUser = "30", "petrov"
	third := run()
	if len(mock.summaryEdits) != 3 || !strings.Contains(third.PipelineSummary, "@petrov") || strings.Contains(third.PipelineSummary, "@ivanov") {
		t.Fatal("a different initiator should require only one edit")
	}
	for _, id := range []string{"30", "28"} {
		opts.PipelineID = id
		before := len(mock.summaryEdits)
		if retry := run(); retry.PipelineSummary != "" || retry.SummaryBody != third.SummaryBody || len(mock.summaryEdits)-before > 1 || mock.bulkPublishCalls != 2 {
			t.Fatalf("retry %s refreshed a mention or reverted the sticky summary", id)
		}
	}
}

func TestInterruptedMentionUpdateCanRetry(t *testing.T) {
	mock, srv := newMockGitLabServer(t)
	client := relocClient(t, srv)
	opts := SyncOptions{ProjectID: "99", MRIID: 42, Review: config.Default().Review, NotifyUser: "ivanov", PipelineID: "41"}
	sync := func() (*SyncResult, error) {
		return SyncMR(context.Background(), client, &report.Report{}, opts)
	}
	if _, err := sync(); err != nil {
		t.Fatal(err)
	}
	if !mock.discussions[0].Notes[0].Resolved {
		t.Fatal("clean notification must not leave a blocking thread")
	}
	opts.PipelineID = "42"
	mock.failSummaryEdit = 2
	if _, err := sync(); err == nil {
		t.Fatal("final PUT failure must be surfaced")
	}
	body := mock.discussions[0].Notes[0].Body
	if !strings.Contains(body, SummaryMarker) || strings.Contains(body, "@ivanov") || strings.Contains(body, "pipeline #42") {
		t.Fatalf("reset must retain the old summary without recording pipeline 42: %s", body)
	}
	res, err := sync()
	if err != nil || !strings.Contains(res.PipelineSummary, "@ivanov") || len(mock.summaryEdits) != 3 || len(mock.createdTopLevel) != 1 {
		t.Fatalf("retry did not complete the interrupted notification: %v, edits=%v", err, mock.summaryEdits)
	}
}
