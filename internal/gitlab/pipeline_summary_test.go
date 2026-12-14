package gitlab

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/report"
)

func TestPipelineSummaryBulkPublishAndRetry(t *testing.T) {
	mock, srv := newMockGitLabServer(t)
	client := relocClient(t, srv)
	mock.diffs = relocMRDiff()
	rep := relocReport(relocFinding(2, "a1"), relocFinding(3, "b2"))
	rep.Findings[0].Severity, rep.Findings[1].Severity = "error", "info"
	rep.Summary.FilesChecked = 3
	opts := SyncOptions{ProjectID: "99", MRIID: 42, Review: config.Default().Review, NotifyUser: "reviewer", PipelineID: "123", Language: "enu"}
	res, err := SyncMR(context.Background(), client, rep, opts)
	if err != nil {
		t.Fatal(err)
	}
	if mock.bulkPublishCalls != 1 || !slices.Equal(mock.bulkDraftIDs, []int{901, 902}) ||
		len(mock.notes) != 1 || len(mock.createdNotes) != 0 || mock.notes[0].Body != res.PipelineSummary {
		t.Fatalf("wanted one bulk with both drafts and summary: calls=%d ids=%v notes=%v", mock.bulkPublishCalls, mock.bulkDraftIDs, mock.notes)
	}
	for _, want := range []string{"@reviewer PreReviewCAL", "review failed", "pipeline #123", "Files checked: 3",
		"Active errors: 1", "Active warnings (including info): 1", "prereviewcal:pipeline id=123"} {
		if !strings.Contains(res.PipelineSummary, want) {
			t.Errorf("summary missing %q: %s", want, res.PipelineSummary)
		}
	}
	res, err = SyncMR(context.Background(), client, rep, opts)
	if err != nil {
		t.Fatal(err)
	}
	if res.PipelineSummary != "" || mock.bulkPublishCalls != 1 || len(mock.notes) != 1 {
		t.Fatalf("retry duplicated summary or inline threads: %+v, notes=%v", res, mock.notes)
	}
	opts.PipelineID = "124"
	res, err = SyncMR(context.Background(), client, rep, opts)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.PipelineSummary, "pipeline #124") || len(mock.createdNotes) != 1 ||
		mock.createdNotes[0] != res.PipelineSummary || res.InlineKept != 2 || mock.bulkPublishCalls != 1 {
		t.Fatalf("new pipeline should post one note without recreating threads: %+v, notes=%v", res, mock.notes)
	}
}

func TestPipelineSummaryWithoutInlineAndLocalizedStatus(t *testing.T) {
	mock, srv := newMockGitLabServer(t)
	client := relocClient(t, srv)
	review := config.Default().Review
	review.WarnExitCode = 10
	rep := &report.Report{
		Summary: report.ReportSummary{FilesChecked: 2},
		Findings: []report.Finding{{
			File: "a.txt", Line: 1, Rule: "CAL030", Severity: "warning",
			Placement: config.PlacementSummary, Message: "style", Fingerprint: "a1",
		}},
	}
	opts := SyncOptions{ProjectID: "99", MRIID: 42, Review: review, NotifyUser: "reviewer", PipelineID: "10", Language: "rus"}
	res, err := SyncMR(context.Background(), client, rep, opts)
	if err != nil {
		t.Fatal(err)
	}
	if mock.bulkPublishCalls != 0 || len(mock.createdNotes) != 1 || mock.createdNotes[0] != res.PipelineSummary ||
		!strings.Contains(res.PipelineSummary, "проверка пройдена с предупреждениями") ||
		!strings.Contains(res.PipelineSummary, "Проверено файлов: 2") {
		t.Fatalf("expected one direct note with localized warning status, got %v", mock.createdNotes)
	}
	mock.discussions[0].Notes[0].Resolved = true
	opts.PipelineID = "11"
	res, err = SyncMR(context.Background(), client, rep, opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(mock.createdNotes) != 2 || !strings.Contains(res.PipelineSummary, "проверка пройдена**") ||
		!strings.Contains(res.PipelineSummary, "Подавлено: 1") || !strings.Contains(res.PipelineSummary, "(включая info): 0") {
		t.Fatalf("acknowledged warning should no longer be active: %s", res.PipelineSummary)
	}
}

func TestPipelineNotificationValidationBeforeRequests(t *testing.T) {
	mock, srv := newMockGitLabServer(t)
	client := relocClient(t, srv)
	for _, tc := range []struct{ user, id string }{
		{"all", "1"}, {"here", "1"}, {"bad\nuser", "1"}, {"valid", "0"}, {"valid", "+1"}, {"valid", "1x"},
	} {
		_, err := SyncMR(context.Background(), client, &report.Report{}, SyncOptions{
			ProjectID: "99", MRIID: 42, NotifyUser: tc.user, PipelineID: tc.id,
		})
		if err == nil || mock.mrGetCount != 0 {
			t.Errorf("NotifyUser=%q PipelineID=%q should be rejected before calling GitLab", tc.user, tc.id)
		}
	}
}

func TestPipelineBulkPublishErrorReturned(t *testing.T) {
	mock, srv := newMockGitLabServer(t)
	mock.diffs = relocMRDiff()
	mock.bulkPublishStatus = http.StatusInternalServerError
	_, err := SyncMR(context.Background(), relocClient(t, srv), relocReport(relocFinding(2, "a1")), SyncOptions{
		ProjectID: "99", MRIID: 42, Review: config.Default().Review, NotifyUser: "reviewer", PipelineID: "9",
	})
	if err == nil || !strings.Contains(err.Error(), "bulk publish") || mock.bulkPublishCalls != 1 || len(mock.notes) != 0 {
		t.Fatalf("expected one failed bulk publish and no standalone note: %v, notes=%v", err, mock.notes)
	}
}
