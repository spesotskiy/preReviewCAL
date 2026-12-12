package gitlab

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/report"
)

type mockGitLabServer struct {
	mu               sync.Mutex
	mr               MergeRequest
	diffs            []MRDiff
	discussions      []Discussion
	notes            []Note
	rejectInlineLine map[int]bool // simulate GitLab HTTP 400 on specific new_line
	nextNoteID       int
	nextDiscID       int

	createdDiscussions []createdDiscReq
	resolvedDiscIDs    []string
	reopenedDiscIDs    []string
	updatedDiscNotes   map[int]string
	deletedNotes       []string
	createdNotes       []string
	updatedNotes       map[int]string
}

type createdDiscReq struct {
	Body     string       `json:"body"`
	Position NotePosition `json:"position"`
}

func newMockGitLabServer(t *testing.T) (*mockGitLabServer, *httptest.Server) {
	t.Helper()
	m := &mockGitLabServer{
		mr: MergeRequest{
			IID:          42,
			Title:        "Test MR",
			TargetBranch: "main",
			SourceBranch: "feature/test",
			SHA:          "head111122223333",
			WebURL:       "https://gitlab.local/team/nav/-/merge_requests/42",
			DiffRefs: DiffRefs{
				BaseSHA:  "base0000",
				StartSHA: "start000",
				HeadSHA:  "head111122223333",
			},
		},
		nextNoteID:       100,
		nextDiscID:       1,
		rejectInlineLine: make(map[int]bool),
		updatedDiscNotes: make(map[int]string),
		updatedNotes:     make(map[int]string),
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("PRIVATE-TOKEN") != "test-secret-token" {
			http.Error(w, `{"message":"401 Unauthorized"}`, http.StatusUnauthorized)
			return
		}
		m.mu.Lock()
		defer m.mu.Unlock()

		path := r.URL.Path
		switch {
		case r.Method == http.MethodGet && path == "/api/v4/projects/99/merge_requests/42":
			_ = json.NewEncoder(w).Encode(m.mr)
			return
		case r.Method == http.MethodGet && path == "/api/v4/projects/99/merge_requests/42/diffs":
			_ = json.NewEncoder(w).Encode(m.diffs)
			return
		case r.Method == http.MethodGet && path == "/api/v4/projects/99/merge_requests/42/discussions":
			_ = json.NewEncoder(w).Encode(m.discussions)
			return
		case r.Method == http.MethodPost && path == "/api/v4/projects/99/merge_requests/42/discussions":
			var req createdDiscReq
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			if m.rejectInlineLine[req.Position.NewLine] {
				http.Error(w, `{"message":"400 Bad request - line_code can't be blank"}`, http.StatusBadRequest)
				return
			}
			m.createdDiscussions = append(m.createdDiscussions, req)
			m.nextNoteID++
			m.nextDiscID++
			disc := Discussion{
				ID: fmt.Sprintf("disc-%d", m.nextDiscID),
				Notes: []Note{
					{
						ID:         m.nextNoteID,
						Body:       req.Body,
						Resolvable: true,
						Position:   &req.Position,
					},
				},
			}
			m.discussions = append(m.discussions, disc)
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(disc)
			return
		case r.Method == http.MethodPut && strings.Contains(path, "/discussions/") && strings.Contains(path, "/notes/"):
			var req struct {
				Body string `json:"body"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			rest := strings.TrimPrefix(path, "/api/v4/projects/99/merge_requests/42/discussions/")
			idx := strings.LastIndex(rest, "/notes/")
			discID, noteIDStr := rest[:idx], rest[idx+len("/notes/"):]
			noteID, _ := strconv.Atoi(noteIDStr)
			m.updatedDiscNotes[noteID] = req.Body
			for i := range m.discussions {
				if m.discussions[i].ID == discID {
					for j := range m.discussions[i].Notes {
						if m.discussions[i].Notes[j].ID == noteID {
							m.discussions[i].Notes[j].Body = req.Body
						}
					}
				}
			}
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(Note{ID: noteID, Body: req.Body})
			return
		case r.Method == http.MethodPut && strings.HasPrefix(path, "/api/v4/projects/99/merge_requests/42/discussions/"):
			var req struct {
				Resolved bool `json:"resolved"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			discID := strings.TrimPrefix(path, "/api/v4/projects/99/merge_requests/42/discussions/")
			if req.Resolved {
				m.resolvedDiscIDs = append(m.resolvedDiscIDs, discID)
			} else {
				m.reopenedDiscIDs = append(m.reopenedDiscIDs, discID)
			}
			for i := range m.discussions {
				if m.discussions[i].ID == discID {
					for j := range m.discussions[i].Notes {
						m.discussions[i].Notes[j].Resolved = req.Resolved
					}
				}
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{}`))
			return
		case r.Method == http.MethodDelete && strings.Contains(path, "/discussions/") && strings.Contains(path, "/notes/"):
			m.deletedNotes = append(m.deletedNotes, path)
			// Emulate GitLab: drop the note and the whole thread once empty.
			rest := strings.TrimPrefix(path, "/api/v4/projects/99/merge_requests/42/discussions/")
			idx := strings.LastIndex(rest, "/notes/")
			discID, noteIDStr := rest[:idx], rest[idx+len("/notes/"):]
			noteID, _ := strconv.Atoi(noteIDStr)
			for i := range m.discussions {
				if m.discussions[i].ID != discID {
					continue
				}
				var kept []Note
				for _, n := range m.discussions[i].Notes {
					if n.ID != noteID {
						kept = append(kept, n)
					}
				}
				if len(kept) == 0 {
					m.discussions = append(m.discussions[:i], m.discussions[i+1:]...)
				} else {
					m.discussions[i].Notes = kept
				}
				break
			}
			w.WriteHeader(http.StatusNoContent)
			return
		case r.Method == http.MethodGet && path == "/api/v4/projects/99/merge_requests/42/notes":
			_ = json.NewEncoder(w).Encode(m.notes)
			return
		case r.Method == http.MethodPost && path == "/api/v4/projects/99/merge_requests/42/notes":
			var req struct {
				Body string `json:"body"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			m.nextNoteID++
			n := Note{ID: m.nextNoteID, Body: req.Body}
			m.notes = append(m.notes, n)
			m.createdNotes = append(m.createdNotes, req.Body)
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(n)
			return
		case r.Method == http.MethodPut && strings.HasPrefix(path, "/api/v4/projects/99/merge_requests/42/notes/"):
			var req struct {
				Body string `json:"body"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			var noteID int
			_, _ = fmt.Sscanf(strings.TrimPrefix(path, "/api/v4/projects/99/merge_requests/42/notes/"), "%d", &noteID)
			m.updatedNotes[noteID] = req.Body
			for i := range m.notes {
				if m.notes[i].ID == noteID {
					m.notes[i].Body = req.Body
				}
			}
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(Note{ID: noteID, Body: req.Body})
			return
		default:
			http.Error(w, "not found: "+r.Method+" "+path, http.StatusNotFound)
		}
	})

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return m, srv
}

func TestDiffMapParsesAddedAndContextLines(t *testing.T) {
	diffs := []MRDiff{
		{
			OldPath: "objects/c50001.txt",
			NewPath: "objects/c50001.txt",
			Diff: strings.Join([]string{
				"@@ -10,4 +10,5 @@",
				" context line 10",
				"-deleted old 11",
				"+added new 11",
				"+added new 12",
				" context line 13",
			}, "\n"),
		},
	}
	dm := BuildDiffMap(diffs)

	pos10, ok := dm.Lookup("objects/c50001.txt", 10)
	if !ok || pos10.Added || pos10.OldLine != 10 || pos10.NewLine != 10 {
		t.Fatalf("line 10 context = (%+v, %v), want old=10 new=10 added=false", pos10, ok)
	}
	pos11, ok := dm.Lookup("objects/c50001.txt", 11)
	if !ok || !pos11.Added || pos11.OldLine != 0 || pos11.NewLine != 11 {
		t.Fatalf("line 11 added = (%+v, %v), want old=0 new=11 added=true", pos11, ok)
	}
	pos13, ok := dm.Lookup("objects/c50001.txt", 13)
	if !ok || pos13.Added || pos13.OldLine != 12 || pos13.NewLine != 13 {
		t.Fatalf("line 13 context = (%+v, %v), want old=12 new=13 added=false", pos13, ok)
	}
	if _, ok := dm.Lookup("objects/c50001.txt", 99); ok {
		t.Fatal("line 99 should not be in diff map")
	}
}

func TestSyncMRFirstRunCapDemotionAndFallback(t *testing.T) {
	mock, srv := newMockGitLabServer(t)
	mock.diffs = []MRDiff{
		{
			OldPath: "objects/c50001.txt",
			NewPath: "objects/c50001.txt",
			Diff: strings.Join([]string{
				"@@ -10,4 +10,6 @@",
				" context 10",
				"+added 11",
				"+added 12",
				" context 13",
				"+added 14",
				" context 15",
			}, "\n"),
		},
	}
	// Simulate GitLab rejecting line 12 with HTTP 400.
	mock.rejectInlineLine[12] = true

	client, err := NewClient(ClientOptions{
		BaseURL: srv.URL,
		Token:   "test-secret-token",
	})
	if err != nil {
		t.Fatalf("NewClient failed: %v", err)
	}

	rep := &report.Report{
		Version: report.SchemaVersion,
		Summary: report.ReportSummary{FilesChecked: 1},
		Findings: []report.Finding{
			// Error on added line 11 -> inline #1
			{File: "objects/c50001.txt", Line: 11, Rule: "CAL040", Severity: "error", Placement: config.PlacementInline, Message: "dup ID", Fingerprint: "aaaa000000000001"},
			// Warning on line 12 -> rejected by GitLab 400 -> demoted fallback (does not consume cap)
			{File: "objects/c50001.txt", Line: 12, Rule: "CAL053", Severity: "warning", Placement: config.PlacementInline, Message: "bad SETRANGE", Fingerprint: "aaaa000000000002"},
			// Warning on context line 13 -> inline #2 (cap=2, OldLine=11)
			{File: "objects/c50001.txt", Line: 13, Rule: "CAL058", Severity: "warning", Placement: config.PlacementInline, Message: "unreachable", Fingerprint: "aaaa000000000003"},
			// Warning on added line 14 -> overflow beyond maxInlineComments=2 -> demoted overflow
			{File: "objects/c50001.txt", Line: 14, Rule: "CAL060", Severity: "warning", Placement: config.PlacementInline, Message: "bad CALCFIELDS", Fingerprint: "aaaa000000000004"},
			// Warning outside diff (line 99) -> demoted outside-diff
			{File: "objects/c50001.txt", Line: 99, Rule: "CAL052", Severity: "warning", Placement: config.PlacementInline, Message: "use ISEMPTY", Fingerprint: "aaaa000000000005"},
			// Summary formatting issue (fixable)
			{File: "objects/c50001.txt", Line: 13, Rule: "CAL030", Severity: "info", Placement: config.PlacementSummary, Message: "bad indent", Fixable: true, Fingerprint: "aaaa000000000006"},
			// Ignored issue -> excluded everywhere
			{File: "objects/c50001.txt", Line: 13, Rule: "CAL056", Severity: "warning", Placement: config.PlacementIgnore, Message: "commit comment", Fingerprint: "aaaa000000000007"},
		},
	}

	reviewCfg := config.Default().Review
	reviewCfg.MaxInlineComments = 2

	res, err := SyncMR(context.Background(), client, rep, SyncOptions{
		ProjectID: "99",
		MRIID:     42,
		Review:    reviewCfg,
	})
	if err != nil {
		t.Fatalf("SyncMR failed: %v", err)
	}

	if res.InlineCreated != 2 {
		t.Fatalf("InlineCreated = %d, want 2", res.InlineCreated)
	}
	if res.DemotedFallback != 1 || res.DemotedOverflow != 1 || res.DemotedOutside != 1 {
		t.Fatalf("unexpected demotions: fallback=%d overflow=%d outside=%d", res.DemotedFallback, res.DemotedOverflow, res.DemotedOutside)
	}
	if res.SummaryAction != "created" {
		t.Fatalf("SummaryAction = %q, want created", res.SummaryAction)
	}

	// Verify context line 13 included OldLine=11 (10 -> 10, 11..12 added, 13 -> old 11).
	var foundContext bool
	for _, cd := range mock.createdDiscussions {
		if cd.Position.NewLine == 13 {
			foundContext = true
			if cd.Position.OldLine != 11 {
				t.Fatalf("context line 13 OldLine = %d, want 11", cd.Position.OldLine)
			}
		}
		if cd.Position.NewLine == 11 && cd.Position.OldLine != 0 {
			t.Fatalf("added line 11 should omit OldLine, got %d", cd.Position.OldLine)
		}
	}
	if !foundContext {
		t.Fatal("expected inline discussion on context line 13")
	}

	// Verify summary body includes sticky marker, severity breakdown, fix hint, demoted table, and collapsed style list.
	if !strings.Contains(res.SummaryBody, SummaryMarker) {
		t.Fatal("summary missing sticky marker")
	}
	if !strings.Contains(res.SummaryBody, "🔴 ошибок: **1** · 🟡 предупреждений: **4** · 🔵 инфо: **1**") {
		t.Fatalf("summary missing severity breakdown line, got:\n%s", res.SummaryBody)
	}
	if !strings.Contains(res.SummaryBody, "prereviewcal fix --git-base origin/main") {
		t.Fatal("summary missing auto-fix command")
	}
	if !strings.Contains(res.SummaryBody, "CAL053") || !strings.Contains(res.SummaryBody, "CAL060") || !strings.Contains(res.SummaryBody, "CAL052") {
		t.Fatal("summary missing demoted inline findings")
	}
	if !strings.Contains(res.SummaryBody, "<details>") || !strings.Contains(res.SummaryBody, "CAL030") {
		t.Fatal("summary missing collapsible style section")
	}
	if strings.Contains(res.SummaryBody, "CAL056") {
		t.Fatal("ignored rule CAL056 must not appear in summary")
	}
}

func TestSyncMRIdempotentUpdateResolveAndHumanSuppression(t *testing.T) {
	mock, srv := newMockGitLabServer(t)
	mock.diffs = []MRDiff{
		{
			OldPath: "objects/c50001.txt",
			NewPath: "objects/c50001.txt",
			Diff:    "@@ -1,1 +1,4 @@\n line1\n+line2\n+line3\n+line4\n",
		},
	}
	// Pre-populate MR with existing bot threads and an existing sticky summary note.
	mock.discussions = []Discussion{
		{
			// Still active & open -> must be kept untouched (no duplicate)
			ID: "disc-keep",
			Notes: []Note{
				{ID: 10, Body: "issue A\n<!-- prereviewcal:inline fp=1111111111111111 -->", Resolvable: true, Resolved: false},
			},
		},
		{
			// Still active in code, but manually resolved by developer -> must NOT reopen
			ID: "disc-suppressed",
			Notes: []Note{
				{ID: 20, Body: "issue B\n<!-- prereviewcal:inline fp=2222222222222222 -->", Resolvable: true, Resolved: true},
				{ID: 21, Body: "Intentional here, safe.", Resolved: true},
			},
		},
		{
			// Fixed in code, no human replies -> auto-resolved (or deleted in delete-empty)
			ID: "disc-fixed-empty",
			Notes: []Note{
				{ID: 30, Body: "issue C\n<!-- prereviewcal:inline fp=3333333333333333 -->", Resolvable: true, Resolved: false},
			},
		},
		{
			// Fixed in code, has human reply -> always resolved (never deleted!)
			ID: "disc-fixed-with-reply",
			Notes: []Note{
				{ID: 40, Body: "issue D\n<!-- prereviewcal:inline fp=4444444444444444 -->", Resolvable: true, Resolved: false},
				{ID: 41, Body: "Good catch, fixing now!"},
			},
		},
		{
			// Non-bot human discussion -> must never be touched
			ID: "disc-human",
			Notes: []Note{
				{ID: 50, Body: "Can we rename this procedure?", Resolvable: true, Resolved: false},
			},
		},
	}
	mock.notes = []Note{
		{ID: 77, Body: "old summary\n" + SummaryMarker},
	}

	client, err := NewClient(ClientOptions{BaseURL: srv.URL, Token: "test-secret-token"})
	if err != nil {
		t.Fatalf("NewClient failed: %v", err)
	}

	rep := &report.Report{
		Version: report.SchemaVersion,
		Summary: report.ReportSummary{FilesChecked: 1},
		Findings: []report.Finding{
			// Kept open
			{File: "objects/c50001.txt", Line: 2, Rule: "CAL053", Severity: "warning", Placement: config.PlacementInline, Message: "issue A", Fingerprint: "1111111111111111"},
			// Human-resolved (suppressed)
			{File: "objects/c50001.txt", Line: 3, Rule: "CAL058", Severity: "warning", Placement: config.PlacementInline, Message: "issue B", Fingerprint: "2222222222222222"},
			// Brand new issue -> created
			{File: "objects/c50001.txt", Line: 4, Rule: "CAL062", Severity: "warning", Placement: config.PlacementInline, Message: "issue E", Fingerprint: "5555555555555555"},
		},
	}

	reviewCfg := config.Default().Review
	reviewCfg.ResolvedPolicy = config.ResolvedPolicyDeleteEmpty

	res, err := SyncMR(context.Background(), client, rep, SyncOptions{
		ProjectID: "99",
		MRIID:     42,
		Review:    reviewCfg,
	})
	if err != nil {
		t.Fatalf("SyncMR failed: %v", err)
	}

	if res.InlineKept != 1 || res.InlineSuppressed != 1 || res.InlineCreated != 1 {
		t.Fatalf("unexpected sync counts: kept=%d suppressed=%d created=%d", res.InlineKept, res.InlineSuppressed, res.InlineCreated)
	}
	if res.InlineDeleted != 1 || res.InlineResolved != 1 {
		t.Fatalf("expected 1 deleted (empty fixed) and 1 resolved (human-replied fixed), got deleted=%d resolved=%d", res.InlineDeleted, res.InlineResolved)
	}
	if len(mock.deletedNotes) != 1 || !strings.Contains(mock.deletedNotes[0], "/discussions/disc-fixed-empty/notes/30") {
		t.Fatalf("unexpected deletedNotes: %+v", mock.deletedNotes)
	}
	if len(mock.resolvedDiscIDs) != 1 || mock.resolvedDiscIDs[0] != "disc-fixed-with-reply" {
		t.Fatalf("unexpected resolvedDiscIDs: %+v", mock.resolvedDiscIDs)
	}
	if res.SummaryAction != "updated" {
		t.Fatalf("SummaryAction = %q, want updated", res.SummaryAction)
	}
	if _, ok := mock.updatedNotes[77]; !ok {
		t.Fatal("expected existing sticky note #77 to be updated in place")
	}
	if len(mock.createdNotes) != 0 {
		t.Fatalf("must not create a second summary note, got %d", len(mock.createdNotes))
	}
}

func TestSyncMRDryRunAndCleanSkip(t *testing.T) {
	mock, srv := newMockGitLabServer(t)
	mock.diffs = []MRDiff{
		{OldPath: "a.txt", NewPath: "a.txt", Diff: "@@ -1,1 +1,2 @@\n line1\n+line2\n"},
	}

	client, err := NewClient(ClientOptions{BaseURL: srv.URL, Token: "test-secret-token"})
	if err != nil {
		t.Fatalf("NewClient failed: %v", err)
	}

	// 1. Clean MR with postSummaryWhenClean=false and no existing summary -> skipped.
	postClean := false
	reviewCfg := config.Default().Review
	reviewCfg.PostSummaryWhenClean = &postClean

	cleanRep := &report.Report{Version: report.SchemaVersion, Summary: report.ReportSummary{FilesChecked: 1}}
	res, err := SyncMR(context.Background(), client, cleanRep, SyncOptions{
		ProjectID: "99",
		MRIID:     42,
		Review:    reviewCfg,
	})
	if err != nil {
		t.Fatalf("SyncMR clean failed: %v", err)
	}
	if res.SummaryAction != "skipped" || len(mock.createdNotes) != 0 {
		t.Fatalf("expected skipped clean summary, got action=%q createdNotes=%d", res.SummaryAction, len(mock.createdNotes))
	}

	// 2. DryRun with an inline issue -> zero mutating API calls.
	repWithIssue := &report.Report{
		Version: report.SchemaVersion,
		Summary: report.ReportSummary{FilesChecked: 1},
		Findings: []report.Finding{
			{File: "a.txt", Line: 2, Rule: "CAL053", Severity: "warning", Placement: config.PlacementInline, Message: "bad", Fingerprint: "9999999999999999"},
		},
	}
	dryRes, err := SyncMR(context.Background(), client, repWithIssue, SyncOptions{
		ProjectID: "99",
		MRIID:     42,
		Review:    config.Default().Review,
		DryRun:    true,
	})
	if err != nil {
		t.Fatalf("SyncMR dry-run failed: %v", err)
	}
	if dryRes.InlineCreated != 1 || dryRes.SummaryAction != "dry-run" {
		t.Fatalf("unexpected dry-run result: %+v", dryRes)
	}
	if len(mock.createdDiscussions) != 0 || len(mock.createdNotes) != 0 {
		t.Fatal("dry-run must not perform any mutating HTTP requests")
	}
}

func TestSyncMRLanguageRUSAndENU(t *testing.T) {
	// Distinct localized texts for the same findings so body language can be asserted.
	const (
		inlineRUS = "дубликат ID уже занят"
		inlineENU = "duplicate ID already claimed"
		styleRUS  = "некорректный отступ"
		styleENU  = "bad indentation"
	)
	messages := func(r, e string) map[string]string { return map[string]string{"rus": r, "enu": e} }

	// run performs one full SyncMR against a fresh mock for the given language.
	run := func(lang string) (*SyncResult, []string) {
		t.Helper()
		mock, srv := newMockGitLabServer(t)
		mock.diffs = []MRDiff{
			{OldPath: "objects/c50001.txt", NewPath: "objects/c50001.txt",
				Diff: "@@ -1,1 +1,4 @@\n line1\n+line2\n+line3\n+line4\n"},
		}
		client, err := NewClient(ClientOptions{BaseURL: srv.URL, Token: "test-secret-token"})
		if err != nil {
			t.Fatalf("NewClient failed: %v", err)
		}
		rep := &report.Report{
			Version:  report.SchemaVersion,
			Language: lang,
			Summary:  report.ReportSummary{FilesChecked: 1},
			Findings: []report.Finding{
				// Error on added line 2 -> inline created (cap=1), fixable.
				{File: "objects/c50001.txt", Line: 2, Rule: "CAL040", Severity: "error", Placement: config.PlacementInline,
					Message: inlineRUS, Messages: messages(inlineRUS, inlineENU), Fixable: true, Fingerprint: "cccc000000000001"},
				// Warning on added line 3 -> exceeds cap -> demoted overflow.
				{File: "objects/c50001.txt", Line: 3, Rule: "CAL053", Severity: "warning", Placement: config.PlacementInline,
					Message: inlineRUS, Messages: messages(inlineRUS, inlineENU), Fingerprint: "cccc000000000002"},
				// Warning outside the diff (line 99) -> demoted outside-diff.
				{File: "objects/c50001.txt", Line: 99, Rule: "CAL058", Severity: "warning", Placement: config.PlacementInline,
					Message: inlineRUS, Messages: messages(inlineRUS, inlineENU), Fingerprint: "cccc000000000003"},
				// Fixable summary-tier finding.
				{File: "objects/c50001.txt", Line: 4, Rule: "CAL030", Severity: "info", Placement: config.PlacementSummary,
					Message: styleRUS, Messages: messages(styleRUS, styleENU), Fixable: true, Fingerprint: "cccc000000000004"},
			},
		}
		reviewCfg := config.Default().Review
		reviewCfg.MaxInlineComments = 1

		res, err := SyncMR(context.Background(), client, rep, SyncOptions{
			ProjectID: "99",
			MRIID:     42,
			Review:    reviewCfg,
			Language:  lang,
		})
		if err != nil {
			t.Fatalf("SyncMR(language=%q) failed: %v", lang, err)
		}
		if res.InlineCreated != 1 || res.DemotedOverflow != 1 || res.DemotedOutside != 1 {
			t.Fatalf("language=%q unexpected counts: created=%d overflow=%d outside=%d",
				lang, res.InlineCreated, res.DemotedOverflow, res.DemotedOutside)
		}
		var inlineBodies []string
		for _, cd := range mock.createdDiscussions {
			inlineBodies = append(inlineBodies, cd.Body)
		}
		return res, inlineBodies
	}

	// inlineFPs extracts the hidden fingerprint markers (must stay stable).
	inlineFPs := func(bodies []string) []string {
		var fps []string
		for _, body := range bodies {
			m := inlineMarkerRE.FindStringSubmatch(body)
			if m == nil {
				t.Fatalf("inline body lost the fingerprint marker: %q", body)
			}
			fps = append(fps, m[0])
		}
		return fps
	}

	rusRes, rusInline := run("rus")
	emptyRes, _ := run("")
	enuRes, enuInline := run("enu")

	// Empty language defaults to Russian output.
	if rusRes.SummaryBody != emptyRes.SummaryBody {
		t.Fatal("Language=\"\" must render the same summary as Language=\"rus\"")
	}

	// Hidden markers must be identical across languages.
	if rusRes.SummaryBody == enuRes.SummaryBody {
		t.Fatal("rus and enu summary bodies must differ")
	}
	if !strings.Contains(rusRes.SummaryBody, SummaryMarker) || !strings.Contains(enuRes.SummaryBody, SummaryMarker) {
		t.Fatal("summary marker missing in localized output")
	}
	rusFPs, enuFPs := inlineFPs(rusInline), inlineFPs(enuInline)
	if len(rusFPs) != 1 || len(enuFPs) != 1 || rusFPs[0] != enuFPs[0] {
		t.Fatalf("inline fp markers differ across languages: %v vs %v", rusFPs, enuFPs)
	}

	// Russian output.
	for _, want := range []string{
		"### ❌ PreReviewCAL — найдены критические замечания",
		"#### Важные замечания (не привязаны к строкам diff: 2)",
		"| Файл | Строка | Правило | Уровень | Причина | Описание |",
		"| Строка | Правило | Уровень | Автофикс | Описание |",
		"вне diff", "лимит inline", "да",
		"предупреждение",
		inlineRUS, styleRUS,
		"проверено файлов: **1**",
		"prereviewcal fix --git-base origin/main",
	} {
		if !strings.Contains(rusRes.SummaryBody, want) {
			t.Fatalf("rus summary missing %q:\n%s", want, rusRes.SummaryBody)
		}
	}
	if !strings.Contains(rusInline[0], inlineRUS) ||
		!strings.Contains(rusInline[0], "_Может быть исправлено автоматически через `prereviewcal fix`._") ||
		!strings.Contains(rusInline[0], "ошибка") {
		t.Fatalf("rus inline body not localized: %q", rusInline[0])
	}

	// English output.
	for _, want := range []string{
		"### ❌ PreReviewCAL — critical issues found",
		"#### Important findings (not attached to diff lines: 2)",
		"| File | Line | Rule | Severity | Reason | Description |",
		"| Line | Rule | Severity | Auto-fix | Description |",
		"outside diff", "inline limit", "yes",
		"warning",
		inlineENU, styleENU,
		"files checked: **1**",
		"prereviewcal fix --git-base origin/main",
	} {
		if !strings.Contains(enuRes.SummaryBody, want) {
			t.Fatalf("enu summary missing %q:\n%s", want, enuRes.SummaryBody)
		}
	}
	if !strings.Contains(enuInline[0], inlineENU) ||
		!strings.Contains(enuInline[0], "_Can be fixed automatically with `prereviewcal fix`._") ||
		!strings.Contains(enuInline[0], "error") {
		t.Fatalf("enu inline body not localized: %q", enuInline[0])
	}

	// Cross-language leakage checks.
	for _, forbidden := range []string{inlineRUS, styleRUS, "вне diff", "лимит inline", "да", "предупреждение"} {
		if strings.Contains(enuRes.SummaryBody, forbidden) || strings.Contains(enuInline[0], forbidden) {
			t.Fatalf("english output must not contain russian fragment %q", forbidden)
		}
	}
	for _, forbidden := range []string{inlineENU, styleENU, "outside diff", "inline limit", "yes", "warning"} {
		if strings.Contains(rusRes.SummaryBody, forbidden) || strings.Contains(rusInline[0], forbidden) {
			t.Fatalf("russian output must not contain english fragment %q", forbidden)
		}
	}
	// The fixable style row shows "да"/"yes" only in its own language.
	if strings.Contains(rusRes.SummaryBody, "| yes |") || !strings.Contains(rusRes.SummaryBody, "| да |") {
		t.Fatalf("rus auto-fix column not localized:\n%s", rusRes.SummaryBody)
	}
	if !strings.Contains(enuRes.SummaryBody, "| yes |") {
		t.Fatalf("enu auto-fix column missing:\n%s", enuRes.SummaryBody)
	}
}

// ---------------------------------------------------------------------------
// Relocation of stale/drifted open inline threads.
// ---------------------------------------------------------------------------

const relocFile = "objects/c50001.txt"

// relocMRDiff is the shared MR diff fixture: lines 2..5 are added, so inline
// findings may legally attach to any of them on the current head SHA.
func relocMRDiff() []MRDiff {
	return []MRDiff{
		{
			OldPath: relocFile,
			NewPath: relocFile,
			Diff: strings.Join([]string{
				"@@ -1,1 +1,5 @@",
				" line1",
				"+line2",
				"+line3",
				"+line4",
				"+line5",
			}, "\n"),
		},
	}
}

// relocThread builds an open/closed bot inline discussion anchored to the
// given (newPath, newLine, headSHA) position, optionally with human replies.
func relocThread(id string, noteID int, fp, newPath string, newLine int, headSHA string, resolved bool, replies ...Note) Discussion {
	root := Note{
		ID:         noteID,
		Body:       fmt.Sprintf("issue\n<!-- prereviewcal:inline fp=%s -->", fp),
		Resolvable: true,
		Resolved:   resolved,
		Position: &NotePosition{
			BaseSHA:      "base0000",
			StartSHA:     "start000",
			HeadSHA:      headSHA,
			PositionType: "text",
			NewPath:      newPath,
			NewLine:      newLine,
		},
	}
	return Discussion{ID: id, Notes: append([]Note{root}, replies...)}
}

func relocReport(findings ...report.Finding) *report.Report {
	return &report.Report{
		Version:  report.SchemaVersion,
		Summary:  report.ReportSummary{FilesChecked: 1},
		Findings: findings,
	}
}

func relocFinding(line int, fp string) report.Finding {
	return report.Finding{
		File: relocFile, Line: line, Rule: "CAL053", Severity: "warning",
		Placement: config.PlacementInline, Message: "bad SETRANGE", Fingerprint: fp,
	}
}

func relocClient(t *testing.T, srv *httptest.Server) *Client {
	t.Helper()
	client, err := NewClient(ClientOptions{BaseURL: srv.URL, Token: "test-secret-token"})
	if err != nil {
		t.Fatalf("NewClient failed: %v", err)
	}
	return client
}

func TestSyncMRRelocatesThreadMovedToOtherLine(t *testing.T) {
	mock, srv := newMockGitLabServer(t)
	mock.diffs = relocMRDiff()
	// Open bot thread stuck on the OLD position (line 2, stale head SHA) while
	// the developer moved the code to line 5.
	mock.discussions = []Discussion{
		relocThread("disc-moved", 10, "7777777777777701", relocFile, 2, "old0000000000000000", false),
	}
	client := relocClient(t, srv)

	rep := relocReport(relocFinding(5, "7777777777777701"))
	reviewCfg := config.Default().Review
	reviewCfg.ResolvedPolicy = config.ResolvedPolicyDeleteEmpty
	runSync := func(phase string) *SyncResult {
		t.Helper()
		res, err := SyncMR(context.Background(), client, rep, SyncOptions{
			ProjectID: "99", MRIID: 42, Review: reviewCfg,
		})
		if err != nil {
			t.Fatalf("%s: SyncMR failed: %v", phase, err)
		}
		return res
	}

	res := runSync("relocate run")
	if res.InlineRelocated != 1 || res.InlineKept != 0 || res.InlineCreated != 0 {
		t.Fatalf("run 1: relocated=%d kept=%d created=%d, want 1/0/0", res.InlineRelocated, res.InlineKept, res.InlineCreated)
	}
	if len(mock.createdDiscussions) != 1 {
		t.Fatalf("expected exactly 1 new inline discussion, got %d", len(mock.createdDiscussions))
	}
	nd := mock.createdDiscussions[0]
	if nd.Position.NewLine != 5 || nd.Position.HeadSHA != mock.mr.DiffRefs.HeadSHA {
		t.Fatalf("relocated thread at (line %d, sha %q), want (5, %q)", nd.Position.NewLine, nd.Position.HeadSHA, mock.mr.DiffRefs.HeadSHA)
	}
	if !strings.Contains(nd.Body, "fp=7777777777777701") {
		t.Fatalf("relocated thread must reuse the fingerprint marker, got: %q", nd.Body)
	}
	if len(mock.deletedNotes) != 1 || !strings.Contains(mock.deletedNotes[0], "/discussions/disc-moved/notes/10") {
		t.Fatalf("stale bot-only thread must be deleted, deletedNotes=%v", mock.deletedNotes)
	}
	if len(mock.resolvedDiscIDs) != 0 {
		t.Fatalf("bot-only stale thread must be deleted, not resolved: %v", mock.resolvedDiscIDs)
	}

	// Idempotency: the relocated thread is now anchored to the current head SHA
	// and correct line -> the second run keeps it untouched.
	res2 := runSync("second run")
	if res2.InlineKept != 1 || res2.InlineRelocated != 0 || res2.InlineCreated != 0 {
		t.Fatalf("run 2: kept=%d relocated=%d created=%d, want 1/0/0", res2.InlineKept, res2.InlineRelocated, res2.InlineCreated)
	}
	if len(mock.createdDiscussions) != 1 || len(mock.deletedNotes) != 1 || len(mock.resolvedDiscIDs) != 0 {
		t.Fatalf("run 2 must not touch threads: created=%d deleted=%v resolved=%v",
			len(mock.createdDiscussions), mock.deletedNotes, mock.resolvedDiscIDs)
	}
}

func TestSyncMRRelocatesThreadWithStaleHeadSHA(t *testing.T) {
	mock, srv := newMockGitLabServer(t)
	mock.diffs = relocMRDiff()
	// Same new_line, but GitLab could not rebase the thread: head_sha is stale,
	// so the thread shows an outdated diff snapshot -> relocate to current head.
	mock.discussions = []Discussion{
		relocThread("disc-old-sha", 12, "7777777777777702", relocFile, 4, "stale111111111111", false),
	}
	client := relocClient(t, srv)

	rep := relocReport(relocFinding(4, "7777777777777702"))
	res, err := SyncMR(context.Background(), client, rep, SyncOptions{
		ProjectID: "99", MRIID: 42, Review: config.Default().Review,
	})
	if err != nil {
		t.Fatalf("SyncMR failed: %v", err)
	}
	if res.InlineRelocated != 1 || res.InlineKept != 0 {
		t.Fatalf("relocated=%d kept=%d, want 1/0", res.InlineRelocated, res.InlineKept)
	}
	if len(mock.createdDiscussions) != 1 {
		t.Fatalf("expected 1 relocated discussion, got %d", len(mock.createdDiscussions))
	}
	if nd := mock.createdDiscussions[0]; nd.Position.NewLine != 4 || nd.Position.HeadSHA != mock.mr.DiffRefs.HeadSHA {
		t.Fatalf("relocated thread at (line %d, sha %q), want (4, %q)", nd.Position.NewLine, nd.Position.HeadSHA, mock.mr.DiffRefs.HeadSHA)
	}
	if len(mock.deletedNotes) != 1 || !strings.Contains(mock.deletedNotes[0], "/discussions/disc-old-sha/notes/12") {
		t.Fatalf("outdated bot-only thread must be deleted, got %v", mock.deletedNotes)
	}
}

func TestSyncMRRelocationResolvesHumanRepliedThreadAndKeptOnRerun(t *testing.T) {
	mock, srv := newMockGitLabServer(t)
	mock.diffs = relocMRDiff()
	// Stale thread that carries a human conversation: must be RESOLVED (never
	// deleted) while the fresh thread continues at the new line.
	mock.discussions = []Discussion{
		relocThread("disc-talked", 10, "7777777777777703", relocFile, 2, "old0000000000000000", false,
			Note{ID: 11, Body: "Thanks, moved the block already."}),
	}
	client := relocClient(t, srv)

	rep := relocReport(relocFinding(5, "7777777777777703"))
	res, err := SyncMR(context.Background(), client, rep, SyncOptions{
		ProjectID: "99", MRIID: 42, Review: config.Default().Review,
	})
	if err != nil {
		t.Fatalf("SyncMR failed: %v", err)
	}
	if res.InlineRelocated != 1 || res.InlineKept != 0 {
		t.Fatalf("run 1: relocated=%d kept=%d, want 1/0", res.InlineRelocated, res.InlineKept)
	}
	if len(mock.deletedNotes) != 0 {
		t.Fatalf("thread with human replies must never be deleted, got %v", mock.deletedNotes)
	}
	if len(mock.resolvedDiscIDs) != 1 || mock.resolvedDiscIDs[0] != "disc-talked" {
		t.Fatalf("expected disc-talked resolved, got %v", mock.resolvedDiscIDs)
	}
	if len(mock.createdDiscussions) != 1 || mock.createdDiscussions[0].Position.NewLine != 5 {
		t.Fatalf("fresh thread must be created at line 5, got %+v", mock.createdDiscussions)
	}

	// Second run: existingByFP sees BOTH the resolved old thread and the open
	// relocated thread; the open one must be selected as kept (not misread as
	// human-suppressed).
	res2, err := SyncMR(context.Background(), client, rep, SyncOptions{
		ProjectID: "99", MRIID: 42, Review: config.Default().Review,
	})
	if err != nil {
		t.Fatalf("SyncMR rerun failed: %v", err)
	}
	if res2.InlineKept != 1 || res2.InlineSuppressed != 0 || res2.InlineRelocated != 0 || res2.InlineCreated != 0 {
		t.Fatalf("run 2: kept=%d suppressed=%d relocated=%d created=%d, want 1/0/0/0",
			res2.InlineKept, res2.InlineSuppressed, res2.InlineRelocated, res2.InlineCreated)
	}
	if len(mock.createdDiscussions) != 1 || len(mock.resolvedDiscIDs) != 1 {
		t.Fatalf("run 2 must not touch threads: created=%d resolved=%v", len(mock.createdDiscussions), mock.resolvedDiscIDs)
	}
}

func TestSyncMRHumanResolvedThreadWithMovedLineStaysSuppressed(t *testing.T) {
	mock, srv := newMockGitLabServer(t)
	mock.diffs = relocMRDiff()
	// A human resolved the thread; even though the line moved afterwards, the
	// finding must stay suppressed and never reopened or recreated.
	mock.discussions = []Discussion{
		relocThread("disc-resolved", 20, "7777777777777704", relocFile, 2, "old0000000000000000", true,
			Note{ID: 21, Body: "Intentional here, safe.", Resolved: true}),
	}
	client := relocClient(t, srv)

	rep := relocReport(relocFinding(5, "7777777777777704"))
	res, err := SyncMR(context.Background(), client, rep, SyncOptions{
		ProjectID: "99", MRIID: 42, Review: config.Default().Review,
	})
	if err != nil {
		t.Fatalf("SyncMR failed: %v", err)
	}
	if res.InlineSuppressed != 1 || res.InlineKept != 0 || res.InlineRelocated != 0 || res.InlineCreated != 0 {
		t.Fatalf("suppressed=%d kept=%d relocated=%d created=%d, want 1/0/0/0",
			res.InlineSuppressed, res.InlineKept, res.InlineRelocated, res.InlineCreated)
	}
	if len(mock.createdDiscussions) != 0 {
		t.Fatalf("human-resolved thread must never be recreated, got %+v", mock.createdDiscussions)
	}
	if len(mock.deletedNotes) != 0 || len(mock.resolvedDiscIDs) != 0 {
		t.Fatalf("human-resolved thread must not be touched: deleted=%v resolved=%v", mock.deletedNotes, mock.resolvedDiscIDs)
	}
}

func TestSyncMRUpToDateAndPositionlessThreadsUntouched(t *testing.T) {
	mock, srv := newMockGitLabServer(t)
	mock.diffs = relocMRDiff()
	mock.discussions = []Discussion{
		// GitLab already rebased this thread: current head SHA + correct line.
		relocThread("disc-current", 30, "7777777777777705", relocFile, 3, mock.mr.DiffRefs.HeadSHA, false),
		// Legacy bot thread without position metadata -> trusted, never relocated.
		{
			ID: "disc-legacy",
			Notes: []Note{
				{ID: 31, Body: "issue\n<!-- prereviewcal:inline fp=7777777777777706 -->", Resolvable: true, Resolved: false},
			},
		},
	}
	client := relocClient(t, srv)

	rep := relocReport(
		relocFinding(3, "7777777777777705"),
		relocFinding(4, "7777777777777706"),
	)
	res, err := SyncMR(context.Background(), client, rep, SyncOptions{
		ProjectID: "99", MRIID: 42, Review: config.Default().Review,
	})
	if err != nil {
		t.Fatalf("SyncMR failed: %v", err)
	}
	if res.InlineKept != 2 || res.InlineRelocated != 0 || res.InlineCreated != 0 {
		t.Fatalf("kept=%d relocated=%d created=%d, want 2/0/0", res.InlineKept, res.InlineRelocated, res.InlineCreated)
	}
	if len(mock.createdDiscussions) != 0 || len(mock.deletedNotes) != 0 || len(mock.resolvedDiscIDs) != 0 {
		t.Fatalf("up-to-date threads must not be touched: created=%d deleted=%v resolved=%v",
			len(mock.createdDiscussions), mock.deletedNotes, mock.resolvedDiscIDs)
	}
}

func TestSyncMRDryRunRelocationPerformsNoMutatingCalls(t *testing.T) {
	mock, srv := newMockGitLabServer(t)
	mock.diffs = relocMRDiff()
	mock.discussions = []Discussion{
		relocThread("disc-dry", 10, "7777777777777707", relocFile, 2, "old0000000000000000", false),
	}
	client := relocClient(t, srv)

	rep := relocReport(relocFinding(5, "7777777777777707"))
	res, err := SyncMR(context.Background(), client, rep, SyncOptions{
		ProjectID: "99", MRIID: 42, Review: config.Default().Review, DryRun: true,
	})
	if err != nil {
		t.Fatalf("SyncMR dry-run failed: %v", err)
	}
	if res.InlineRelocated != 1 || res.InlineKept != 0 {
		t.Fatalf("dry-run: relocated=%d kept=%d, want 1/0", res.InlineRelocated, res.InlineKept)
	}
	if res.SummaryAction != "dry-run" {
		t.Fatalf("SummaryAction = %q, want dry-run", res.SummaryAction)
	}
	if len(mock.createdDiscussions) != 0 || len(mock.deletedNotes) != 0 || len(mock.resolvedDiscIDs) != 0 {
		t.Fatalf("dry-run must not mutate discussions: created=%d deleted=%v resolved=%v",
			len(mock.createdDiscussions), mock.deletedNotes, mock.resolvedDiscIDs)
	}
	if len(mock.createdNotes) != 0 || len(mock.updatedNotes) != 0 {
		t.Fatalf("dry-run must not touch notes: created=%d updated=%v", len(mock.createdNotes), mock.updatedNotes)
	}
	// The relocated thread must count as an active open inline thread in the summary.
	if !strings.Contains(res.SummaryBody, "inline-тредов: **1**") {
		t.Fatalf("summary must count relocated thread as open inline:\n%s", res.SummaryBody)
	}
}

func TestSyncMRRelocationKeepPolicyLeavesOldThreadUntouched(t *testing.T) {
	mock, srv := newMockGitLabServer(t)
	mock.diffs = relocMRDiff()
	mock.discussions = []Discussion{
		relocThread("disc-keep-old", 10, "7777777777777708", relocFile, 2, "old0000000000000000", false),
	}
	client := relocClient(t, srv)

	rep := relocReport(relocFinding(5, "7777777777777708"))
	reviewCfg := config.Default().Review
	reviewCfg.ResolvedPolicy = config.ResolvedPolicyKeep

	res, err := SyncMR(context.Background(), client, rep, SyncOptions{
		ProjectID: "99", MRIID: 42, Review: reviewCfg,
	})
	if err != nil {
		t.Fatalf("SyncMR failed: %v", err)
	}
	if res.InlineRelocated != 1 || len(mock.createdDiscussions) != 1 {
		t.Fatalf("relocated=%d created=%d, want 1/1", res.InlineRelocated, len(mock.createdDiscussions))
	}
	if len(mock.deletedNotes) != 0 || len(mock.resolvedDiscIDs) != 0 {
		t.Fatalf("keep policy must leave the old thread untouched: deleted=%v resolved=%v",
			mock.deletedNotes, mock.resolvedDiscIDs)
	}

	// Rerun with both (stale-old + fresh) threads open for the same fp: the
	// fresh thread is preferred -> kept, no second relocation.
	res2, err := SyncMR(context.Background(), client, rep, SyncOptions{
		ProjectID: "99", MRIID: 42, Review: reviewCfg,
	})
	if err != nil {
		t.Fatalf("SyncMR rerun failed: %v", err)
	}
	if res2.InlineKept != 1 || res2.InlineRelocated != 0 || len(mock.createdDiscussions) != 1 {
		t.Fatalf("run 2: kept=%d relocated=%d created=%d, want 1/0/1",
			res2.InlineKept, res2.InlineRelocated, len(mock.createdDiscussions))
	}
}

func TestSyncMRRelocationOverCapDemotesAndRetiresOldThread(t *testing.T) {
	mock, srv := newMockGitLabServer(t)
	mock.diffs = relocMRDiff()
	mock.discussions = []Discussion{
		// Fresh open thread consumes the only cap slot (kept first by line order).
		relocThread("disc-fresh", 10, "7777777777777709", relocFile, 2, mock.mr.DiffRefs.HeadSHA, false),
		// Stale thread for a finding moved to line 5 -> no cap budget left.
		relocThread("disc-stale", 12, "777777777777770A", relocFile, 2, "old0000000000000000", false),
	}
	client := relocClient(t, srv)

	rep := relocReport(
		relocFinding(2, "7777777777777709"),
		relocFinding(5, "777777777777770a"),
	)
	reviewCfg := config.Default().Review
	reviewCfg.MaxInlineComments = 1

	res, err := SyncMR(context.Background(), client, rep, SyncOptions{
		ProjectID: "99", MRIID: 42, Review: reviewCfg,
	})
	if err != nil {
		t.Fatalf("SyncMR failed: %v", err)
	}
	if res.InlineKept != 1 || res.InlineRelocated != 0 || res.DemotedOverflow != 1 {
		t.Fatalf("kept=%d relocated=%d overflow=%d, want 1/0/1", res.InlineKept, res.InlineRelocated, res.DemotedOverflow)
	}
	if len(mock.createdDiscussions) != 0 {
		t.Fatalf("over-cap finding must not create a thread, got %+v", mock.createdDiscussions)
	}
	if len(mock.deletedNotes) != 1 || !strings.Contains(mock.deletedNotes[0], "/discussions/disc-stale/notes/12") {
		t.Fatalf("stale thread of demoted finding must be retired, got %v", mock.deletedNotes)
	}
}

func TestSyncMRRelocationHTTP400FallsBackToSummaryAndRetiresOldThread(t *testing.T) {
	mock, srv := newMockGitLabServer(t)
	mock.diffs = relocMRDiff()
	// GitLab rejects the fresh position (e.g. truncated diff) with HTTP 400.
	mock.rejectInlineLine[5] = true
	mock.discussions = []Discussion{
		relocThread("disc-reject", 10, "777777777777770B", relocFile, 2, "old0000000000000000", false),
	}
	client := relocClient(t, srv)

	rep := relocReport(relocFinding(5, "777777777777770b"))
	res, err := SyncMR(context.Background(), client, rep, SyncOptions{
		ProjectID: "99", MRIID: 42, Review: config.Default().Review,
	})
	if err != nil {
		t.Fatalf("SyncMR must not abort on GitLab 400: %v", err)
	}
	if res.InlineRelocated != 0 || res.DemotedFallback != 1 || res.InlineCreated != 0 {
		t.Fatalf("relocated=%d fallback=%d created=%d, want 0/1/0", res.InlineRelocated, res.DemotedFallback, res.InlineCreated)
	}
	if len(mock.createdDiscussions) != 0 {
		t.Fatalf("400-rejected position must not register a thread, got %+v", mock.createdDiscussions)
	}
	if len(mock.deletedNotes) != 1 || !strings.Contains(mock.deletedNotes[0], "/discussions/disc-reject/notes/10") {
		t.Fatalf("stale thread must be retired after 400 fallback, got %v", mock.deletedNotes)
	}
}

func TestSyncMRRelocationOutsideDiffDemotesAndRetiresOldThread(t *testing.T) {
	mock, srv := newMockGitLabServer(t)
	mock.diffs = relocMRDiff()
	mock.discussions = []Discussion{
		relocThread("disc-outside", 10, "777777777777770C", relocFile, 2, "old0000000000000000", false),
	}
	client := relocClient(t, srv)

	// The finding moved entirely outside the MR diff (line 99).
	rep := relocReport(relocFinding(99, "777777777777770c"))
	res, err := SyncMR(context.Background(), client, rep, SyncOptions{
		ProjectID: "99", MRIID: 42, Review: config.Default().Review,
	})
	if err != nil {
		t.Fatalf("SyncMR failed: %v", err)
	}
	if res.InlineRelocated != 0 || res.DemotedOutside != 1 {
		t.Fatalf("relocated=%d outside=%d, want 0/1", res.InlineRelocated, res.DemotedOutside)
	}
	if len(mock.createdDiscussions) != 0 {
		t.Fatalf("outside-diff finding must not create a thread, got %+v", mock.createdDiscussions)
	}
	if len(mock.deletedNotes) != 1 || !strings.Contains(mock.deletedNotes[0], "/discussions/disc-outside/notes/10") {
		t.Fatalf("stale thread must be retired when demoted outside diff, got %v", mock.deletedNotes)
	}
}

func TestSyncMRSeverityEscalationReopensResolvedFreshThread(t *testing.T) {
	mock, srv := newMockGitLabServer(t)
	mock.diffs = relocMRDiff()
	// Legacy resolved thread (no sev= in marker, warning inferred from badge) on current head_sha & line 5.
	mock.discussions = []Discussion{
		{
			ID: "disc-legacy-warn",
			Notes: []Note{
				{
					ID:         10,
					Body:       "🟡 **[CAL063]** `warning` — GET() expects 1 arg\n\n<!-- prereviewcal:inline fp=8888888888888801 -->",
					Resolvable: true,
					Resolved:   true,
					Position: &NotePosition{
						NewPath: relocFile,
						NewLine: 5,
						HeadSHA: mock.mr.DiffRefs.HeadSHA,
					},
				},
			},
		},
	}
	client := relocClient(t, srv)

	// Rule CAL063 was upgraded to severity=error in config.
	f := relocFinding(5, "8888888888888801")
	f.Rule = "CAL063"
	f.Severity = "error"
	rep := relocReport(f)

	res, err := SyncMR(context.Background(), client, rep, SyncOptions{
		ProjectID: "99", MRIID: 42, Review: config.Default().Review, Language: "enu",
	})
	if err != nil {
		t.Fatalf("SyncMR failed: %v", err)
	}
	if res.InlineRelocated != 1 || res.InlineSuppressed != 0 {
		t.Fatalf("escalated resolved thread: relocated=%d suppressed=%d, want 1/0", res.InlineRelocated, res.InlineSuppressed)
	}
	if len(mock.reopenedDiscIDs) != 1 || mock.reopenedDiscIDs[0] != "disc-legacy-warn" {
		t.Fatalf("expected disc-legacy-warn to be reopened, got reopened=%v", mock.reopenedDiscIDs)
	}
	upd, ok := mock.updatedDiscNotes[10]
	if !ok || !strings.Contains(upd, "🔴") || !strings.Contains(upd, "sev=error") {
		t.Fatalf("expected note #10 body updated to error + sev=error, got %q (ok=%v)", upd, ok)
	}

	// Second run on same error severity: kept open without extra updates.
	mock.reopenedDiscIDs = nil
	mock.updatedDiscNotes = make(map[int]string)
	res2, err := SyncMR(context.Background(), client, rep, SyncOptions{
		ProjectID: "99", MRIID: 42, Review: config.Default().Review, Language: "enu",
	})
	if err != nil {
		t.Fatalf("second SyncMR failed: %v", err)
	}
	if res2.InlineKept != 1 || res2.InlineRelocated != 0 || len(mock.updatedDiscNotes) != 0 {
		t.Fatalf("second run should keep cleanly: kept=%d relocated=%d updates=%d", res2.InlineKept, res2.InlineRelocated, len(mock.updatedDiscNotes))
	}

	// If developer resolves it again NOW that it is sev=error, it must stay suppressed.
	mock.discussions[0].Notes[0].Resolved = true
	res3, err := SyncMR(context.Background(), client, rep, SyncOptions{
		ProjectID: "99", MRIID: 42, Review: config.Default().Review, Language: "enu",
	})
	if err != nil {
		t.Fatalf("third SyncMR failed: %v", err)
	}
	if res3.InlineSuppressed != 1 || res3.InlineRelocated != 0 || len(mock.reopenedDiscIDs) != 0 {
		t.Fatalf("re-resolved error thread must stay suppressed: suppressed=%d relocated=%d reopened=%v", res3.InlineSuppressed, res3.InlineRelocated, mock.reopenedDiscIDs)
	}
}

func TestSyncMRSeverityEscalationOnStaleResolvedThreadCreatesFresh(t *testing.T) {
	mock, srv := newMockGitLabServer(t)
	mock.diffs = relocMRDiff()
	mock.discussions = []Discussion{
		{
			ID: "disc-old-resolved",
			Notes: []Note{
				{
					ID:         10,
					Body:       "🟡 **[CAL063]** `warning` — old\n\n<!-- prereviewcal:inline fp=8888888888888802 sev=warning -->",
					Resolvable: true,
					Resolved:   true,
					Position: &NotePosition{
						NewPath: relocFile,
						NewLine: 2,
						HeadSHA: "old0000000000000000",
					},
				},
			},
		},
	}
	client := relocClient(t, srv)

	f := relocFinding(5, "8888888888888802")
	f.Rule = "CAL063"
	f.Severity = "error"
	res, err := SyncMR(context.Background(), client, relocReport(f), SyncOptions{
		ProjectID: "99", MRIID: 42, Review: config.Default().Review, Language: "enu",
	})
	if err != nil {
		t.Fatalf("SyncMR failed: %v", err)
	}
	if res.InlineRelocated != 1 || len(mock.createdDiscussions) != 1 {
		t.Fatalf("expected 1 fresh escalated thread created, got relocated=%d created=%d", res.InlineRelocated, len(mock.createdDiscussions))
	}
	if mock.createdDiscussions[0].Position.NewLine != 5 || !strings.Contains(mock.createdDiscussions[0].Body, "sev=error") {
		t.Fatalf("unexpected fresh escalated discussion: %+v", mock.createdDiscussions[0])
	}
	if len(mock.deletedNotes) != 0 {
		t.Fatalf("historical resolved thread must not be deleted, got deleted=%v", mock.deletedNotes)
	}
}

func TestSyncMRSeverityDowngradeUpdatesResolvedBodyWithoutReopening(t *testing.T) {
	mock, srv := newMockGitLabServer(t)
	mock.diffs = relocMRDiff()
	mock.discussions = []Discussion{
		{
			ID: "disc-resolved-err",
			Notes: []Note{
				{
					ID:         10,
					Body:       "🔴 **[CAL063]** `error` — old\n\n<!-- prereviewcal:inline fp=8888888888888803 sev=error -->",
					Resolvable: true,
					Resolved:   true,
					Position: &NotePosition{
						NewPath: relocFile,
						NewLine: 5,
						HeadSHA: mock.mr.DiffRefs.HeadSHA,
					},
				},
			},
		},
	}
	client := relocClient(t, srv)

	f := relocFinding(5, "8888888888888803")
	f.Rule = "CAL063"
	f.Severity = "warning"
	res, err := SyncMR(context.Background(), client, relocReport(f), SyncOptions{
		ProjectID: "99", MRIID: 42, Review: config.Default().Review, Language: "enu",
	})
	if err != nil {
		t.Fatalf("SyncMR failed: %v", err)
	}
	if res.InlineSuppressed != 1 || len(mock.reopenedDiscIDs) != 0 {
		t.Fatalf("downgraded resolved thread must stay resolved: suppressed=%d reopened=%v", res.InlineSuppressed, mock.reopenedDiscIDs)
	}
	upd, ok := mock.updatedDiscNotes[10]
	if !ok || !strings.Contains(upd, "🟡") || !strings.Contains(upd, "sev=warning") {
		t.Fatalf("expected note #10 body updated to warning + sev=warning, got %q (ok=%v)", upd, ok)
	}
}

func TestSyncMRSeverityChangeUpdatesOpenThreadInPlace(t *testing.T) {
	mock, srv := newMockGitLabServer(t)
	mock.diffs = relocMRDiff()
	mock.discussions = []Discussion{
		{
			ID: "disc-open-warn",
			Notes: []Note{
				{
					ID:         10,
					Body:       "🟡 **[CAL053]** `warning` — old\n\n<!-- prereviewcal:inline fp=8888888888888804 sev=warning -->",
					Resolvable: true,
					Resolved:   false,
					Position: &NotePosition{
						NewPath: relocFile,
						NewLine: 5,
						HeadSHA: mock.mr.DiffRefs.HeadSHA,
					},
				},
			},
		},
	}
	client := relocClient(t, srv)

	f := relocFinding(5, "8888888888888804")
	f.Severity = "error"
	res, err := SyncMR(context.Background(), client, relocReport(f), SyncOptions{
		ProjectID: "99", MRIID: 42, Review: config.Default().Review, Language: "enu",
	})
	if err != nil {
		t.Fatalf("SyncMR failed: %v", err)
	}
	if res.InlineKept != 1 || res.InlineRelocated != 0 || len(mock.createdDiscussions) != 0 {
		t.Fatalf("open fresh thread should update in place: kept=%d relocated=%d created=%d", res.InlineKept, res.InlineRelocated, len(mock.createdDiscussions))
	}
	upd, ok := mock.updatedDiscNotes[10]
	if !ok || !strings.Contains(upd, "🔴") || !strings.Contains(upd, "sev=error") {
		t.Fatalf("expected open note #10 updated to error + sev=error, got %q (ok=%v)", upd, ok)
	}
}
