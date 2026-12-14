package gitlab

import (
	"context"
	"strings"
	"testing"
	"time"

	"prereviewcal/internal/config"
	"prereviewcal/internal/report"
)

func TestSyncMRSnapshotGuardRejectsMismatchesAndIncompleteIdentity(t *testing.T) {
	tests := []struct {
		name string
		rep  *report.Report
		opts SyncOptions
	}{
		{
			name: "head mismatch",
			rep:  &report.Report{BaseSHA: "base0000", HeadSHA: "stalehead"},
		},
		{
			name: "base mismatch",
			rep:  &report.Report{BaseSHA: "stalebase", HeadSHA: "head111122223333"},
		},
		{
			name: "partial report identity",
			rep:  &report.Report{BaseSHA: "base0000"},
		},
		{
			name: "required identity missing",
			rep:  &report.Report{},
			opts: SyncOptions{RequireSnapshot: true},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			mock, srv := newMockGitLabServer(t)
			defer srv.Close()
			client, err := NewClient(ClientOptions{BaseURL: srv.URL, Token: "test-secret-token"})
			if err != nil {
				t.Fatal(err)
			}
			tc.opts.ProjectID, tc.opts.MRIID = "99", 42
			_, err = SyncMR(context.Background(), client, tc.rep, tc.opts)
			if err == nil {
				t.Fatal("SyncMR succeeded for an invalid report snapshot")
			}
			if len(mock.mutatingCalls) != 0 {
				t.Fatalf("snapshot rejection made mutating calls: %v", mock.mutatingCalls)
			}
		})
	}

	t.Run("required identity rejects missing MR refs", func(t *testing.T) {
		mock, srv := newMockGitLabServer(t)
		defer srv.Close()
		mock.mr.DiffRefs = DiffRefs{}
		client, err := NewClient(ClientOptions{BaseURL: srv.URL, Token: "test-secret-token"})
		if err != nil {
			t.Fatal(err)
		}
		_, err = SyncMR(context.Background(), client, &report.Report{
			BaseSHA: "base0000", HeadSHA: "head111122223333",
		}, SyncOptions{
			ProjectID: "99", MRIID: 42, RequireSnapshot: true,
			Sleep: func(context.Context, time.Duration) error { return nil },
		})
		if err == nil || !strings.Contains(err.Error(), "diff refs are missing") {
			t.Fatalf("error = %v, want fail-closed missing refs error", err)
		}
		if len(mock.mutatingCalls) != 0 {
			t.Fatalf("missing refs caused mutations: %v", mock.mutatingCalls)
		}
	})

	t.Run("source head moved before diff refs updated", func(t *testing.T) {
		mock, srv := newMockGitLabServer(t)
		defer srv.Close()
		mock.mr.SHA = "newer-source-head"
		client, err := NewClient(ClientOptions{BaseURL: srv.URL, Token: "test-secret-token"})
		if err != nil {
			t.Fatal(err)
		}
		_, err = SyncMR(context.Background(), client, &report.Report{
			BaseSHA: "base0000", HeadSHA: "head111122223333",
		}, SyncOptions{ProjectID: "99", MRIID: 42, RequireSnapshot: true})
		if err == nil || !strings.Contains(err.Error(), "diff refs are not current") {
			t.Fatalf("error = %v, want outdated diff refs error", err)
		}
		if len(mock.mutatingCalls) != 0 {
			t.Fatalf("outdated refs caused mutations: %v", mock.mutatingCalls)
		}
		if mock.mrGetCount != 1 {
			t.Fatalf("stale report triggered %d MR reads, want one (no retry)", mock.mrGetCount)
		}
	})
}

func TestSyncMRSnapshotMatchingReportMutatesNormally(t *testing.T) {
	mock, srv := newMockGitLabServer(t)
	defer srv.Close()
	mock.diffs = []MRDiff{{OldPath: "a.txt", NewPath: "a.txt", Diff: "@@ -1,1 +1,2 @@\n old\n+new\n"}}
	client, err := NewClient(ClientOptions{BaseURL: srv.URL, Token: "test-secret-token"})
	if err != nil {
		t.Fatal(err)
	}
	rep := &report.Report{
		BaseSHA: "base0000", HeadSHA: "head111122223333",
		Findings: []report.Finding{{
			File: "a.txt", Line: 2, Rule: "CAL053", Severity: "warning",
			Placement: config.PlacementInline, Message: "finding", Fingerprint: "aaaaaaaaaaaaaaaa",
		}},
	}
	res, err := SyncMR(context.Background(), client, rep, SyncOptions{
		ProjectID: "99", MRIID: 42, Review: config.Default().Review, RequireSnapshot: true,
	})
	if err != nil {
		t.Fatalf("SyncMR failed for matching snapshot: %v", err)
	}
	if res.InlineCreated != 1 || mock.bulkPublishCalls != 1 || len(mock.mutatingCalls) == 0 {
		t.Fatalf("matching report did not sync normally: result=%+v calls=%v", res, mock.mutatingCalls)
	}
}

func TestSyncMRSnapshotRetriesDiffRefsLag(t *testing.T) {
	mock, srv := newMockGitLabServer(t)
	defer srv.Close()
	mock.mr.DiffRefs.HeadSHA = "old-head"
	mock.updateDiffRefsOnMRGet = 3 // first two reads are stale; third catches up
	mock.diffs = []MRDiff{{OldPath: "a.txt", NewPath: "a.txt", Diff: "@@ -1,1 +1,2 @@\n old\n+new\n"}}
	client, err := NewClient(ClientOptions{BaseURL: srv.URL, Token: "test-secret-token"})
	if err != nil {
		t.Fatal(err)
	}
	rep := &report.Report{
		BaseSHA: "base0000", HeadSHA: "head111122223333",
		Findings: []report.Finding{{
			File: "a.txt", Line: 2, Rule: "CAL053", Severity: "warning",
			Placement: config.PlacementInline, Message: "finding", Fingerprint: "aaaaaaaaaaaaaaaa",
		}},
	}
	res, err := SyncMR(context.Background(), client, rep, SyncOptions{
		ProjectID: "99", MRIID: 42, Review: config.Default().Review, RequireSnapshot: true,
		SnapshotRetryAttempts: 3, Sleep: func(context.Context, time.Duration) error { return nil },
	})
	if err != nil {
		t.Fatalf("SyncMR failed after diff refs caught up: %v", err)
	}
	if mock.mrGetCount != 4 || res.InlineCreated != 1 || len(mock.mutatingCalls) == 0 {
		t.Fatalf("unexpected result/get count: result=%+v gets=%d mutations=%v", res, mock.mrGetCount, mock.mutatingCalls)
	}
}

func TestSyncMRSnapshotLagExhaustionDoesNotMutate(t *testing.T) {
	mock, srv := newMockGitLabServer(t)
	defer srv.Close()
	mock.mr.DiffRefs.HeadSHA = "old-head"
	client, err := NewClient(ClientOptions{BaseURL: srv.URL, Token: "test-secret-token"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = SyncMR(context.Background(), client, &report.Report{
		BaseSHA: "base0000", HeadSHA: "head111122223333",
	}, SyncOptions{
		ProjectID: "99", MRIID: 42, RequireSnapshot: true, SnapshotRetryAttempts: 2,
		Sleep: func(context.Context, time.Duration) error { return nil },
	})
	if err == nil || !strings.Contains(err.Error(), "diff refs are not current") {
		t.Fatalf("error = %v, want outdated diff refs error", err)
	}
	if mock.mrGetCount != 3 || len(mock.mutatingCalls) != 0 {
		t.Fatalf("unexpected GET/mutation count: gets=%d mutations=%v", mock.mrGetCount, mock.mutatingCalls)
	}
}

func TestSyncMRSnapshotRecheckStopsAllMutations(t *testing.T) {
	mock, srv := newMockGitLabServer(t)
	defer srv.Close()
	mock.changeRefsOnMRGet = 2 // initial MR read matches; post-acquisition recheck sees a push.
	mock.discussions = []Discussion{{
		ID:    "old-bot-thread",
		Notes: []Note{{ID: 10, Body: "old finding\n<!-- prereviewcal:inline fp=bbbbbbbbbbbbbbbb -->"}},
	}}
	mock.notes = []Note{{ID: 77, Body: "old summary\n" + SummaryMarker}}
	client, err := NewClient(ClientOptions{BaseURL: srv.URL, Token: "test-secret-token"})
	if err != nil {
		t.Fatal(err)
	}
	rep := &report.Report{BaseSHA: "base0000", HeadSHA: "head111122223333"}
	review := config.Default().Review
	review.ResolvedPolicy = config.ResolvedPolicyDeleteEmpty
	_, err = SyncMR(context.Background(), client, rep, SyncOptions{
		ProjectID: "99", MRIID: 42, Review: review, RequireSnapshot: true,
	})
	if err == nil || !strings.Contains(err.Error(), "snapshot changed during state acquisition") {
		t.Fatalf("error = %v, want changed-snapshot error", err)
	}
	if len(mock.mutatingCalls) != 0 {
		t.Fatalf("changed refs allowed mutations (retirement/summary included): %v", mock.mutatingCalls)
	}
}

func TestSyncMRLegacyReportDryRunRemainsSupported(t *testing.T) {
	mock, srv := newMockGitLabServer(t)
	defer srv.Close()
	mock.diffs = []MRDiff{{OldPath: "a.txt", NewPath: "a.txt", Diff: "@@ -1,1 +1,2 @@\n old\n+new\n"}}
	client, err := NewClient(ClientOptions{BaseURL: srv.URL, Token: "test-secret-token"})
	if err != nil {
		t.Fatal(err)
	}
	rep := &report.Report{Findings: []report.Finding{{
		File: "a.txt", Line: 2, Rule: "CAL053", Severity: "warning",
		Placement: config.PlacementInline, Message: "legacy", Fingerprint: "cccccccccccccccc",
	}}}
	res, err := SyncMR(context.Background(), client, rep, SyncOptions{ProjectID: "99", MRIID: 42, DryRun: true})
	if err != nil {
		t.Fatalf("legacy dry-run failed: %v", err)
	}
	if res.InlineCreated != 1 || len(mock.mutatingCalls) != 0 {
		t.Fatalf("unexpected legacy dry-run: result=%+v calls=%v", res, mock.mutatingCalls)
	}
}
