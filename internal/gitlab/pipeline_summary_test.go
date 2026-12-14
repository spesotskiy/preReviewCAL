package gitlab

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/report"
)

func TestPrepareSummaryNotificationNewAndLocalized(t *testing.T) {
	for _, tc := range []struct {
		name, lang, want string
		review           config.ReviewConfig
	}{
		{name: "english failed", lang: "enu", want: "review failed"},
		{name: "russian warning", lang: "rus", want: "проверка пройдена с предупреждениями", review: warningReview()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rep := &report.Report{Summary: report.ReportSummary{FilesChecked: 3}}
			res := &SyncResult{ActiveErrors: 1}
			if tc.name == "english failed" {
				rep.Findings = []report.Finding{{Severity: "error"}}
			} else {
				res.ActiveErrors = 0
				res.ActiveWarnings = 1
			}
			final, reset := prepareSummaryNotification("summary\n"+SummaryMarker+"\n<!-- prereviewcal:summary-ack fps=abc -->",
				nil, nil, SyncOptions{NotifyUser: "Reviewer", Language: tc.lang, Review: tc.review}, "123", rep, res)
			if reset != "" || res.PipelineSummary == "" || !strings.Contains(final, "@Reviewer · PreReviewCAL · `pipeline #123`") ||
				!strings.Contains(final, tc.want) || !strings.Contains(final, SummaryMarker) ||
				!strings.Contains(final, "summary-ack fps=abc") || !strings.Contains(final, pipelineSummaryMarker("123")) {
				t.Fatalf("unexpected notification result:\nfinal=%s\nreset=%s\nresult=%+v", final, reset, res)
			}
		})
	}
}

func TestPrepareSummaryNotificationSameAndDifferentUser(t *testing.T) {
	old := "@ReviewER · PreReviewCAL · `pipeline #4` · **review passed**\n\nold summary\n" +
		SummaryMarker + "\n" + pipelineSummaryMarker("4")
	rep := &report.Report{}
	t.Run("same login resets old active mention", func(t *testing.T) {
		res := &SyncResult{}
		final, reset := prepareSummaryNotification("new summary\n"+SummaryMarker, &existingSummary{body: old},
			nil, SyncOptions{NotifyUser: "reviewer"}, "5", rep, res)
		if reset == "" || strings.Contains(reset, "@ReviewER") || !strings.Contains(reset, "old summary") ||
			!strings.Contains(reset, pipelineSummaryMarker("4")) {
			t.Fatalf("reset body did not safely remove the old mention: %q", reset)
		}
		if !strings.Contains(final, "@reviewer") || !strings.Contains(final, pipelineSummaryMarker("4")) ||
			!strings.Contains(final, pipelineSummaryMarker("5")) || res.PipelineSummary == "" {
			t.Fatalf("new notification or old marker missing: %q, result=%+v", final, res)
		}
	})
	t.Run("different login needs no reset", func(t *testing.T) {
		res := &SyncResult{}
		final, reset := prepareSummaryNotification("new summary\n"+SummaryMarker, &existingSummary{body: old},
			nil, SyncOptions{NotifyUser: "other"}, "5", rep, res)
		if reset != "" || !strings.Contains(final, "@other") || strings.Contains(final, "@ReviewER") {
			t.Fatalf("unexpected different-user behavior: final=%q reset=%q", final, reset)
		}
	})
}

func TestPrepareSummaryNotificationDedupRetryAndLegacyMarkers(t *testing.T) {
	rep := &report.Report{}
	opts := SyncOptions{NotifyUser: "reviewer"}
	res := &SyncResult{}
	body1, _ := prepareSummaryNotification("summary\n"+SummaryMarker, nil, nil, opts, "1", rep, res)
	res = &SyncResult{}
	body2, reset := prepareSummaryNotification("updated summary\n"+SummaryMarker,
		&existingSummary{body: body1}, nil, opts, "2", rep, res)
	if reset == "" || !strings.Contains(body2, pipelineSummaryMarker("1")) ||
		!strings.Contains(body2, pipelineSummaryMarker("2")) || !strings.Contains(body2, "`pipeline #2`") {
		t.Fatalf("second ID did not preserve first ID/reset old mention: body=%q reset=%q", body2, reset)
	}
	// An old retry arrives after a newer pipeline has already edited the sticky
	// note: it must not replace the newer row or issue another reset.
	res = &SyncResult{}
	retry, reset := prepareSummaryNotification("retry summary\n"+SummaryMarker,
		&existingSummary{body: body2}, nil, opts, "1", rep, res)
	if reset != "" || res.PipelineSummary != "" || !strings.Contains(retry, "`pipeline #2`") ||
		!strings.Contains(retry, pipelineSummaryMarker("1")) || !strings.Contains(retry, pipelineSummaryMarker("2")) {
		t.Fatalf("retry changed the existing notification: body=%q reset=%q result=%+v", retry, reset, res)
	}

	res = &SyncResult{}
	legacy, reset := prepareSummaryNotification("summary\n"+SummaryMarker, nil,
		[]Note{{Body: "@reviewer PreReviewCAL — **review passed** · `pipeline #9`\n\nFiles checked: 1\n\n" + pipelineSummaryMarker("9")}}, opts, "9", rep, res)
	if reset != "" || res.PipelineSummary != "" || !strings.Contains(legacy, pipelineSummaryMarker("9")) {
		t.Fatalf("legacy note ID was not deduplicated: %q, result=%+v", legacy, res)
	}
	_, _ = prepareSummaryNotification("summary\n"+SummaryMarker, nil,
		[]Note{{Body: "a user quoted " + pipelineSummaryMarker("10")}}, opts, "10", rep, res)
	if !strings.Contains(res.PipelineSummary, "@reviewer") {
		t.Fatal("an unrelated comment should not suppress notifications")
	}
}

func TestPrepareSummaryNotificationDisabledAndInterruptedReset(t *testing.T) {
	rep := &report.Report{}
	old := "@reviewer · PreReviewCAL · `pipeline #1` · **review passed**\n\nold summary\n" +
		SummaryMarker + "\n" + pipelineSummaryMarker("1")
	t.Run("disabled retains IDs without adding mention", func(t *testing.T) {
		res := &SyncResult{PipelineSummary: "stale"}
		final, reset := prepareSummaryNotification("fresh summary\n"+SummaryMarker,
			&existingSummary{body: old}, nil, SyncOptions{}, "2", rep, res)
		if reset != "" || strings.Contains(final, "@reviewer") || strings.Contains(final, pipelineSummaryMarker("2")) ||
			!strings.Contains(final, pipelineSummaryMarker("1")) || res.PipelineSummary != "" {
			t.Fatalf("disabled notification was not clean: %q reset=%q result=%+v", final, reset, res)
		}
	})
	t.Run("retry completes a reset interrupted before final PUT", func(t *testing.T) {
		res := &SyncResult{}
		first, reset := prepareSummaryNotification("fresh summary\n"+SummaryMarker,
			&existingSummary{body: old}, nil, SyncOptions{NotifyUser: "reviewer"}, "2", rep, res)
		if reset == "" || !strings.Contains(first, pipelineSummaryMarker("2")) {
			t.Fatalf("expected first attempt to request reset and create final notification")
		}
		// GitLab reflects only the reset body, where the new ID is intentionally
		// absent. The retry can safely publish it without another reset.
		res = &SyncResult{}
		retried, reset := prepareSummaryNotification("fresh summary\n"+SummaryMarker,
			&existingSummary{body: reset}, nil, SyncOptions{NotifyUser: "reviewer"}, "2", rep, res)
		if reset != "" || res.PipelineSummary == "" || !strings.Contains(retried, "@reviewer") ||
			!strings.Contains(retried, pipelineSummaryMarker("1")) || !strings.Contains(retried, pipelineSummaryMarker("2")) {
			t.Fatalf("interrupted reset did not recover: body=%q reset=%q result=%+v", retried, reset, res)
		}
	})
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

func warningReview() config.ReviewConfig {
	review := config.Default().Review
	review.WarnExitCode = 10
	return review
}

func TestPipelineBulkPublishErrorReturned(t *testing.T) {
	mock, srv := newMockGitLabServer(t)
	mock.diffs = relocMRDiff()
	mock.bulkPublishStatus = http.StatusInternalServerError
	_, err := SyncMR(context.Background(), relocClient(t, srv), relocReport(relocFinding(2, "a1")), SyncOptions{
		ProjectID: "99", MRIID: 42, Review: config.Default().Review, NotifyUser: "reviewer", PipelineID: "9",
	})
	if err == nil || !strings.Contains(err.Error(), "bulk publish") || mock.bulkPublishCalls != 1 || len(mock.notes) != 0 || len(mock.createdTopLevel) != 0 {
		t.Fatalf("failed publish should not notify: %v, notes=%v", err, mock.notes)
	}
}
