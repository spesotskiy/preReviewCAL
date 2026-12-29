package gitlab

import (
	"context"
	"strings"
	"testing"

	"ripside/internal/config"
	"ripside/internal/report"
)

func TestSyncMRLegacyPreReviewCALMarkersCompatible(t *testing.T) {
	mock, srv := newMockGitLabServer(t)
	mock.diffs = relocMRDiff()

	legacyInline := relocThread("legacy-inline", 10, "7777777777777701", relocFile, 2, mock.mr.DiffRefs.HeadSHA, false)
	legacyInline.Notes[0].Body = "issue\n<!-- prereviewcal:inline fp=7777777777777701 -->"
	legacySummary := Discussion{
		ID: "legacy-summary",
		Notes: []Note{{
			ID:         77,
			Resolvable: true,
			Resolved:   true,
			Body: "old summary\n<!-- prereviewcal:summary -->\n" +
				"<!-- prereviewcal:summary-ack fps=7777777777777702 -->",
		}},
	}
	mock.discussions = []Discussion{legacyInline, legacySummary}
	mock.draftNotes = []DraftNote{
		{ID: 901, Note: "old draft\n<!-- prereviewcal:inline fp=77777777777777AA sev=warning -->"},
		{ID: 902, Note: "old summary draft\n<!-- prereviewcal:summary -->"},
		{ID: 903, Note: "human draft"},
		{ID: 904, Note: "foreign draft\n<!-- other:inline fp=77777777777777BB sev=warning -->"},
	}
	client := relocClient(t, srv)

	rep := relocReport(
		relocFinding(2, "7777777777777701"),
		summaryWarnFinding(9, "7777777777777702"),
		relocFinding(4, "7777777777777703"),
	)
	res, err := SyncMR(context.Background(), client, rep, SyncOptions{
		ProjectID: "99", MRIID: 42, Review: config.Default().Review, Language: "enu",
	})
	if err != nil {
		t.Fatalf("SyncMR failed: %v", err)
	}

	if res.InlineKept != 1 || res.InlineCreated != 1 || res.InlineRelocated != 0 {
		t.Fatalf("kept=%d created=%d relocated=%d, want 1/1/0", res.InlineKept, res.InlineCreated, res.InlineRelocated)
	}
	if res.SummarySuppressed != 1 || res.ActiveWarnings != 2 {
		t.Fatalf("SummarySuppressed=%d ActiveWarnings=%d, want 1/2", res.SummarySuppressed, res.ActiveWarnings)
	}
	if res.SummaryAction != "updated" {
		t.Fatalf("SummaryAction = %q, want updated (legacy summary must be updated in place)", res.SummaryAction)
	}
	if len(mock.createdTopLevel) != 0 || len(mock.createdNotes) != 0 {
		t.Fatalf("legacy summary must not create a duplicate: topLevel=%d notes=%d", len(mock.createdTopLevel), len(mock.createdNotes))
	}

	// The legacy inline thread is recognized, so exactly one thread for that
	// fingerprint exists and no duplicate inline discussion was created for it.
	legacyFPDiscussions := 0
	for _, d := range mock.discussions {
		if len(d.Notes) > 0 && strings.Contains(d.Notes[0].Body, "fp=7777777777777701") {
			legacyFPDiscussions++
		}
	}
	if legacyFPDiscussions != 1 {
		t.Fatalf("discussions for legacy fingerprint = %d, want 1", legacyFPDiscussions)
	}

	// Only the genuinely new finding is posted, and it carries the new marker.
	if len(mock.createdDiscussions) != 1 {
		t.Fatalf("created inline discussions = %d, want 1: %+v", len(mock.createdDiscussions), mock.createdDiscussions)
	}
	if body := mock.createdDiscussions[0].Body; !strings.Contains(body, "<!-- ripside:inline fp=7777777777777703 sev=warning -->") ||
		strings.Contains(body, "prereviewcal:") {
		t.Fatalf("new inline body must use ripside marker only: %q", body)
	}

	// Legacy bot drafts are cleaned up; the human and foreign drafts stay.
	if len(mock.deletedDraftIDs) != 2 || mock.deletedDraftIDs[0] != 901 || mock.deletedDraftIDs[1] != 902 {
		t.Fatalf("deletedDraftIDs = %v, want [901 902]", mock.deletedDraftIDs)
	}
	if len(mock.draftNotes) != 2 {
		t.Fatalf("remaining drafts = %+v, want human (903) and foreign (904)", mock.draftNotes)
	}

	// The updated summary switches to the new marker and ack format while
	// preserving the legacy acknowledged fingerprint.
	updated, ok := mock.updatedDiscNotes[77]
	if !ok {
		t.Fatalf("legacy summary note #77 was not updated; updated=%v", mock.updatedDiscNotes)
	}
	if !strings.Contains(updated, SummaryMarker) || strings.Contains(updated, "<!-- prereviewcal:summary -->") {
		t.Fatalf("updated summary must use ripside summary marker:\n%s", updated)
	}
	if !strings.Contains(updated, "<!-- ripside:summary-ack fps=7777777777777702 -->") {
		t.Fatalf("updated summary must carry the new ack marker with the legacy acknowledged fp:\n%s", updated)
	}
}

func TestPrepareSummaryNotificationLegacyPreReviewCALPipelineMarkers(t *testing.T) {
	rep := &report.Report{}
	opts := SyncOptions{NotifyUser: "reviewer"}

	oldBody := "@ReviewER · PreReviewCAL · `pipeline #7` · **review passed**\n\n" +
		"old summary\n<!-- prereviewcal:summary -->\n<!-- prereviewcal:pipeline id=7 -->"
	res := &SyncResult{}
	final, reset := prepareSummaryNotification("new summary\n"+SummaryMarker,
		&existingSummary{body: oldBody}, nil, opts, "7", rep, res)
	if reset != "" || res.PipelineSummary != "" {
		t.Fatalf("same pipeline id in legacy marker must be deduplicated: reset=%q result=%+v", reset, res)
	}
	if !strings.Contains(final, pipelineSummaryMarker("7")) || !strings.Contains(final, SummaryMarker) {
		t.Fatalf("new summary must keep the pipeline id with the new marker:\n%s", final)
	}

	res = &SyncResult{}
	final, reset = prepareSummaryNotification("new summary\n"+SummaryMarker,
		&existingSummary{body: oldBody}, nil, opts, "8", rep, res)
	if reset == "" || res.PipelineSummary == "" {
		t.Fatalf("new pipeline id must notify: reset=%q result=%+v", reset, res)
	}
	if !strings.Contains(final, "@reviewer · ripSide · `pipeline #8`") ||
		strings.Contains(final, "· PreReviewCAL ·") {
		t.Fatalf("new notification must use the ripSide service line:\n%s", final)
	}
	if !strings.Contains(final, pipelineSummaryMarker("7")) || !strings.Contains(final, pipelineSummaryMarker("8")) {
		t.Fatalf("both pipeline ids must be kept with the new marker:\n%s", final)
	}
	if strings.Contains(final, legacyPipelineSummaryMarker("7")) {
		t.Fatalf("legacy pipeline marker must be rewritten to the new marker:\n%s", final)
	}

	// Legacy standalone notification note is deduplicated for the same id.
	res = &SyncResult{}
	legacyNote := Note{Body: "@reviewer PreReviewCAL — **review passed** · `pipeline #9`\n\nFiles checked: 1\n\n" +
		legacyPipelineSummaryMarker("9")}
	legacy, reset := prepareSummaryNotification("new summary\n"+SummaryMarker, nil,
		[]Note{legacyNote}, opts, "9", rep, res)
	if reset != "" || res.PipelineSummary != "" || !strings.Contains(legacy, pipelineSummaryMarker("9")) {
		t.Fatalf("legacy standalone note must be deduplicated: body=%q reset=%q result=%+v", legacy, reset, res)
	}
}

func TestForeignHTMLCommentIsNotRipSideMarker(t *testing.T) {
	for _, body := range []string{
		"text\n<!-- other:inline fp=abcdef0123456789 sev=warning -->",
		"text\n<!-- ripside:unknown fp=abcdef0123456789 -->",
		"text\n<!-- ripside:inline-not fp=abcdef0123456789 -->",
		"text\n<!-- prereviewcal:note -->",
	} {
		d := Discussion{ID: "foreign", Notes: []Note{{ID: 1, Body: body}}}
		if bt, ok := parseBotThread(d); ok {
			t.Errorf("foreign comment %q must not be parsed as a bot thread: %+v", body, bt)
		}
	}
	foreignSummary := []Discussion{{
		ID:    "foreign-summary",
		Notes: []Note{{ID: 1, Body: "summary\n<!-- other:summary -->"}},
	}}
	if got := findExistingSummary(foreignSummary, []Note{{ID: 2, Body: "note\n<!-- other:summary -->"}}); got != nil {
		t.Fatalf("foreign summary comment must not be recognized: %+v", got)
	}
	if got := parseSummaryAckFPs("<!-- other:summary-ack fps=abcdef0123456789 -->"); got != nil {
		t.Fatalf("foreign summary-ack comment must not be recognized: %v", got)
	}
}
