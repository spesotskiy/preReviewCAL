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
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/report"
)

type mockGitLabServer struct {
	mu                    sync.Mutex
	mr                    MergeRequest
	mrGetCount            int
	changeRefsOnMRGet     int
	updateDiffRefsOnMRGet int
	diffs                 []MRDiff
	discussions           []Discussion
	notes                 []Note
	rejectInlineLine      map[int]bool // simulate GitLab HTTP 400 on /discussions and HTTP 422 on /draft_notes
	nextNoteID            int
	nextDiscID            int

	// Draft Notes API state (new GitLab). draftAPIStatus != 0 simulates an old
	// GitLab that answers every draft_notes route with 404/405.
	draftNotes        []DraftNote  // pending drafts (GET /draft_notes)
	ownDraftIDs       map[int]bool // drafts created by the client: only they get bulk-published
	nextDraftID       int
	draftAPIStatus    int
	bulkPublishCalls  int
	bulkPublishStatus int
	bulkDraftIDs      []int
	deletedDraftIDs   []int
	createdDraftNotes []string

	createdDiscussions []createdDiscReq // inline threads (directly created or materialized from drafts)
	createdTopLevel    []string         // position-less resolvable discussions (sticky summary)
	resolvedDiscIDs    []string
	reopenedDiscIDs    []string
	updatedDiscNotes   map[int]string
	summaryEdits       []string
	failSummaryEdit    int
	deletedNotes       []string
	createdNotes       []string
	updatedNotes       map[int]string
	mutatingCalls      []string // every POST/PUT/DELETE seen: "METHOD /path" (order-sensitive)
}

type createdDiscReq struct {
	Body     string       `json:"body"`
	Position NotePosition `json:"position"`
}

const mockMRBase = "/api/v4/projects/99/merge_requests/42"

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
		nextDraftID:      900,
		ownDraftIDs:      make(map[int]bool),
		rejectInlineLine: make(map[int]bool),
		updatedDiscNotes: make(map[int]string),
		updatedNotes:     make(map[int]string),
	}

	// materializeLocked appends a fresh discussion thread (root note resolvable).
	materializeLocked := func(body string, pos *NotePosition) Discussion {
		m.nextNoteID++
		m.nextDiscID++
		disc := Discussion{
			ID: fmt.Sprintf("disc-%d", m.nextDiscID),
			Notes: []Note{
				{
					ID:         m.nextNoteID,
					Body:       body,
					Resolvable: true,
					Position:   pos,
				},
			},
		}
		m.discussions = append(m.discussions, disc)
		return disc
	}
	draftAPIError := func(w http.ResponseWriter, status int) {
		http.Error(w, `{"message":"404 Draft Notes Not Found"}`, status)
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
		if r.Method == http.MethodPost || r.Method == http.MethodPut || r.Method == http.MethodDelete {
			m.mutatingCalls = append(m.mutatingCalls, r.Method+" "+path)
		}
		switch {
		case r.Method == http.MethodGet && path == mockMRBase:
			m.mrGetCount++
			if m.updateDiffRefsOnMRGet > 0 && m.mrGetCount >= m.updateDiffRefsOnMRGet {
				m.mr.DiffRefs.HeadSHA = m.mr.SHA
			}
			if m.changeRefsOnMRGet > 0 && m.mrGetCount == m.changeRefsOnMRGet {
				m.mr.DiffRefs.HeadSHA = "pushed0000000001"
				m.mr.SHA = m.mr.DiffRefs.HeadSHA
			}
			_ = json.NewEncoder(w).Encode(m.mr)
			return
		case r.Method == http.MethodGet && path == mockMRBase+"/diffs":
			_ = json.NewEncoder(w).Encode(m.diffs)
			return
		case r.Method == http.MethodGet && path == mockMRBase+"/discussions":
			_ = json.NewEncoder(w).Encode(m.discussions)
			return
		case r.Method == http.MethodPost && path == mockMRBase+"/discussions":
			var req struct {
				Body     string        `json:"body"`
				Position *NotePosition `json:"position"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			if req.Position == nil {
				// Top-level resolvable discussion (sticky summary, Resolve button).
				disc := materializeLocked(req.Body, nil)
				m.createdTopLevel = append(m.createdTopLevel, req.Body)
				w.WriteHeader(http.StatusCreated)
				_ = json.NewEncoder(w).Encode(disc)
				return
			}
			if m.rejectInlineLine[req.Position.NewLine] {
				http.Error(w, `{"message":"400 Bad request - line_code can't be blank"}`, http.StatusBadRequest)
				return
			}
			m.createdDiscussions = append(m.createdDiscussions, createdDiscReq{Body: req.Body, Position: *req.Position})
			disc := materializeLocked(req.Body, req.Position)
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(disc)
			return
		case r.Method == http.MethodGet && path == mockMRBase+"/draft_notes":
			if m.draftAPIStatus != 0 {
				draftAPIError(w, m.draftAPIStatus)
				return
			}
			_ = json.NewEncoder(w).Encode(m.draftNotes)
			return
		case r.Method == http.MethodPost && path == mockMRBase+"/draft_notes/bulk_publish":
			if m.draftAPIStatus != 0 {
				draftAPIError(w, m.draftAPIStatus)
				return
			}
			m.bulkPublishCalls++
			if m.bulkPublishStatus != 0 {
				http.Error(w, "publish failure", m.bulkPublishStatus)
				return
			}
			if r.ContentLength > 0 {
				var req struct {
					Note string `json:"note"`
					IDs  []int  `json:"ids"`
				}
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					http.Error(w, err.Error(), http.StatusBadRequest)
					return
				}
				m.bulkDraftIDs = req.IDs
				if req.Note != "" {
					m.nextNoteID++
					m.notes = append(m.notes, Note{ID: m.nextNoteID, Body: req.Note})
				}
			}
			var stillPending []DraftNote
			for _, d := range m.draftNotes {
				if !m.ownDraftIDs[d.ID] {
					// GitLab bulk-publishes only the current user's drafts.
					stillPending = append(stillPending, d)
					continue
				}
				materializeLocked(d.Note, d.Position)
				if d.Position != nil {
					m.createdDiscussions = append(m.createdDiscussions, createdDiscReq{Body: d.Note, Position: *d.Position})
				} else {
					m.createdDiscussions = append(m.createdDiscussions, createdDiscReq{Body: d.Note})
				}
			}
			m.draftNotes = stillPending
			w.WriteHeader(http.StatusNoContent)
			return
		case r.Method == http.MethodPost && path == mockMRBase+"/draft_notes":
			if m.draftAPIStatus != 0 {
				draftAPIError(w, m.draftAPIStatus)
				return
			}
			var req struct {
				Note     string        `json:"note"`
				Position *NotePosition `json:"position"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			if req.Position != nil && m.rejectInlineLine[req.Position.NewLine] {
				http.Error(w, `{"message":"422 Unprocessable Entity: position invalid"}`, http.StatusUnprocessableEntity)
				return
			}
			m.nextDraftID++
			dn := DraftNote{ID: m.nextDraftID, Note: req.Note, Position: req.Position}
			m.draftNotes = append(m.draftNotes, dn)
			m.ownDraftIDs[dn.ID] = true
			m.createdDraftNotes = append(m.createdDraftNotes, req.Note)
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(dn)
			return
		case r.Method == http.MethodDelete && strings.HasPrefix(path, mockMRBase+"/draft_notes/"):
			if m.draftAPIStatus != 0 {
				draftAPIError(w, m.draftAPIStatus)
				return
			}
			var id int
			_, _ = fmt.Sscanf(strings.TrimPrefix(path, mockMRBase+"/draft_notes/"), "%d", &id)
			var kept []DraftNote
			for _, d := range m.draftNotes {
				if d.ID != id {
					kept = append(kept, d)
				}
			}
			m.draftNotes = kept
			m.deletedDraftIDs = append(m.deletedDraftIDs, id)
			w.WriteHeader(http.StatusNoContent)
			return
		case r.Method == http.MethodPut && strings.Contains(path, "/discussions/") && strings.Contains(path, "/notes/"):
			var req struct {
				Body string `json:"body"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			rest := strings.TrimPrefix(path, mockMRBase+"/discussions/")
			idx := strings.LastIndex(rest, "/notes/")
			discID, noteIDStr := rest[:idx], rest[idx+len("/notes/"):]
			noteID, _ := strconv.Atoi(noteIDStr)
			if strings.Contains(req.Body, SummaryMarker) {
				m.summaryEdits = append(m.summaryEdits, req.Body)
				if len(m.summaryEdits) == m.failSummaryEdit {
					http.Error(w, "summary edit failed", http.StatusInternalServerError)
					return
				}
			}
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
		case r.Method == http.MethodPut && strings.HasPrefix(path, mockMRBase+"/discussions/"):
			var req struct {
				Resolved bool `json:"resolved"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			discID := strings.TrimPrefix(path, mockMRBase+"/discussions/")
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
			rest := strings.TrimPrefix(path, mockMRBase+"/discussions/")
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
		case r.Method == http.MethodGet && path == mockMRBase+"/notes":
			_ = json.NewEncoder(w).Encode(m.notes)
			return
		case r.Method == http.MethodPost && path == mockMRBase+"/notes":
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
		case r.Method == http.MethodPut && strings.HasPrefix(path, mockMRBase+"/notes/"):
			var req struct {
				Body string `json:"body"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			var noteID int
			_, _ = fmt.Sscanf(strings.TrimPrefix(path, mockMRBase+"/notes/"), "%d", &noteID)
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

	// Check the compact heading and the footer after the per-file tables.
	if !strings.Contains(res.SummaryBody, SummaryMarker) {
		t.Fatal("summary missing sticky marker")
	}
	if !strings.Contains(res.SummaryBody, "### ❌ PreReviewCAL — найдены критические замечания · всего замечаний: 6 (🔴 1 🟡 4 🔵 1)") {
		t.Fatalf("summary missing compact title with severity counts, got:\n%s", res.SummaryBody)
	}
	if strings.Contains(res.SummaryBody, "🔴 ошибок:") || strings.Contains(res.SummaryBody, "📌 Перейти") {
		t.Fatalf("summary contains separate severity line or legend:\n%s", res.SummaryBody)
	}
	if strings.Index(res.SummaryBody, "prereviewcal fix --git-base origin/main") < strings.LastIndex(res.SummaryBody, "</details>") ||
		strings.Index(res.SummaryBody, "prereviewcal fix --git-base origin/main") > strings.Index(res.SummaryBody, SummaryMarker) {
		t.Fatalf("fix instructions must follow file details and precede hidden markers:\n%s", res.SummaryBody)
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
	if len(mock.mutatingCalls) != 0 {
		t.Fatalf("dry-run performed mutating calls: %v", mock.mutatingCalls)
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
		"### ❌ PreReviewCAL — найдены критические замечания · всего замечаний: 4 (🔴 1 🟡 2 🔵 1)",
		"#### Замечания по файлам:\n\n<details>",
		"| Строка | Правило | Описание |\n| ---: | --- | --- |",
		"| 3 | `CAL053`🟡 |",
		"вне diff", "лимит inline", "🔧",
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
		"### ❌ PreReviewCAL — critical issues found · total findings: 4 (🔴 1 🟡 2 🔵 1)",
		"#### Findings by file:\n\n<details>",
		"| Line | Rule | Description |\n| ---: | --- | --- |",
		"| 3 | `CAL053`🟡 |",
		"outside diff", "inline limit", "🔧",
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
	// Auto-fix is language-independent and appears as a wrench beside severity.
	if !strings.Contains(rusRes.SummaryBody, "`CAL030`🔵🔧") ||
		!strings.Contains(enuRes.SummaryBody, "`CAL030`🔵🔧") {
		t.Fatalf("fixable finding must carry the wrench in both languages")
	}
}

func TestRenderSummaryStyleSeverityCounts(t *testing.T) {
	findings := []report.Finding{
		{File: "a.txt", Line: 1, Rule: "CAL001", Severity: "ERROR"},
		{File: "a.txt", Line: 2, Rule: "CAL002", Severity: "Warning"},
		{File: "a.txt", Line: 3, Rule: "CAL003", Severity: "info"},
		{File: "b.txt", Line: 1, Rule: "CAL004", Severity: "warning"},
		{File: "b.txt", Line: 2, Rule: "CAL005", Severity: ""},
		{File: "c.txt", Line: 1, Rule: "CAL006", Severity: "INFO"},
	}
	demoted := []demotedFinding{{
		finding: report.Finding{File: "outside.txt", Severity: "error"},
		reason:  "outside diff",
	}}
	rep := &report.Report{
		Summary:  report.ReportSummary{FilesChecked: 4},
		Findings: append([]report.Finding{demoted[0].finding}, findings...),
	}
	want := map[string][]string{
		"rus": {
			"### ❌ PreReviewCAL — найдены критические замечания · всего замечаний: 7 (🔴 2 🟡 2 🔵 3)",
			"#### Замечания по файлам:\n\n<details>",
			"<summary><code>a.txt</code> (🔴 1 🟡 1 🔵 1)</summary>",
			"<summary><code>b.txt</code> (🟡 1 🔵 1)</summary>",
			"<summary><code>c.txt</code> (🔵 1)</summary>",
		},
		"enu": {
			"### ❌ PreReviewCAL — critical issues found · total findings: 7 (🔴 2 🟡 2 🔵 3)",
			"#### Findings by file:\n\n<details>",
			"<summary><code>a.txt</code> (🔴 1 🟡 1 🔵 1)</summary>",
			"<summary><code>b.txt</code> (🟡 1 🔵 1)</summary>",
			"<summary><code>c.txt</code> (🔵 1)</summary>",
		},
	}
	for lang, expected := range want {
		t.Run(lang, func(t *testing.T) {
			body := renderSummaryBody(
				rep,
				nil,
				&SyncResult{},
				demoted,
				findings,
				lang,
				nil,
				false,
			)
			for _, text := range expected {
				if !strings.Contains(body, text) {
					t.Errorf("summary missing %q:\n%s", text, body)
				}
			}
			if strings.Count(body, "outside.txt") != 1 {
				t.Errorf("demoted finding should appear once in its file section:\n%s", body)
			}
		})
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
	// The relocated thread must be staged as a DRAFT note and published in the
	// batch, not created as a direct discussion.
	if mock.bulkPublishCalls != 1 {
		t.Fatalf("bulkPublishCalls=%d, want 1 (relocation published via draft notes batch)", mock.bulkPublishCalls)
	}
	if res.InlineDraftsPublished != 1 {
		t.Fatalf("InlineDraftsPublished=%d, want 1", res.InlineDraftsPublished)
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
	// Safety order: the ghost thread may only be retired AFTER bulk_publish
	// materialized the replacement (a failed publish must never lose it).
	publishAt, deleteAt := -1, -1
	for i, call := range mock.mutatingCalls {
		switch {
		case call == "POST "+mockMRBase+"/draft_notes/bulk_publish" && publishAt < 0:
			publishAt = i
		case strings.HasPrefix(call, "DELETE ") && strings.Contains(call, "/discussions/disc-moved/notes/10") && deleteAt < 0:
			deleteAt = i
		}
	}
	if publishAt < 0 || deleteAt < 0 || publishAt > deleteAt {
		t.Fatalf("ghost thread retired after publish expected: publishAt=%d deleteAt=%d calls=%v", publishAt, deleteAt, mock.mutatingCalls)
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
	if mock.bulkPublishCalls != 1 || res2.InlineDraftsPublished != 0 {
		t.Fatalf("run 2 must not publish drafts: bulkPublishCalls=%d staged=%d, want 1/0",
			mock.bulkPublishCalls, res2.InlineDraftsPublished)
	}
}

// TestSyncMRKeepsThreadOnUnchangedLineWithNewHeadSHA proves the anti-churn
// rule: a new head SHA alone must NEVER relocate an open thread whose file and
// line are unchanged — GitLab keeps re-rendering the anchored diff context on
// every push, so recreating the thread would only re-notify participants.
func TestSyncMRKeepsThreadOnUnchangedLineWithNewHeadSHA(t *testing.T) {
	mock, srv := newMockGitLabServer(t)
	mock.diffs = relocMRDiff()
	// Same new_path + new_line, only head_sha of the position got outdated.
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
	if res.InlineKept != 1 {
		t.Fatalf("kept=%d, want 1", res.InlineKept)
	}
	if res.InlineRelocated != 0 || res.InlineCreated != 0 {
		t.Fatalf("relocated=%d created=%d, want 0/0", res.InlineRelocated, res.InlineCreated)
	}
	if res.InlineDraftsPublished != 0 {
		t.Fatalf("InlineDraftsPublished=%d, want 0", res.InlineDraftsPublished)
	}
	// Zero mutating calls for inline threads: nothing staged/published, deleted,
	// resolved or updated in place.
	if mock.bulkPublishCalls != 0 {
		t.Fatalf("bulkPublishCalls=%d, want 0", mock.bulkPublishCalls)
	}
	if len(mock.createdDiscussions) != 0 {
		t.Fatalf("no inline thread may be recreated, got %+v", mock.createdDiscussions)
	}
	if len(mock.deletedNotes) != 0 || len(mock.resolvedDiscIDs) != 0 || len(mock.reopenedDiscIDs) != 0 {
		t.Fatalf("kept thread must be untouched: deleted=%v resolved=%v reopened=%v",
			mock.deletedNotes, mock.resolvedDiscIDs, mock.reopenedDiscIDs)
	}
	if _, ok := mock.updatedDiscNotes[12]; ok {
		t.Fatal("kept thread with unchanged severity must not be rewritten")
	}
	// The only allowed mutation is the top-level summary discussion.
	for _, call := range mock.mutatingCalls {
		if call != "POST "+mockMRBase+"/discussions" {
			t.Fatalf("unexpected mutating call: %s", call)
		}
	}
	if len(mock.createdTopLevel) != 1 {
		t.Fatalf("expected exactly 1 top-level summary discussion, got %d", len(mock.createdTopLevel))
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
	// Leftover bot drafts must also stay untouched in dry-run (no probe).
	mock.draftNotes = []DraftNote{
		{ID: 901, Note: "pending bot draft\n<!-- prereviewcal:inline fp=77777777777777ZZ sev=warning -->"},
	}
	client := relocClient(t, srv)

	rep := relocReport(
		relocFinding(5, "7777777777777707"),
		relocFinding(4, "77777777777777F1"), // brand new -> planned inline create
	)
	res, err := SyncMR(context.Background(), client, rep, SyncOptions{
		ProjectID: "99", MRIID: 42, Review: config.Default().Review, DryRun: true,
	})
	if err != nil {
		t.Fatalf("SyncMR dry-run failed: %v", err)
	}
	if res.InlineRelocated != 1 || res.InlineKept != 0 {
		t.Fatalf("dry-run: relocated=%d kept=%d, want 1/0", res.InlineRelocated, res.InlineKept)
	}
	if res.InlineCreated != 1 || res.InlineDraftsPublished != 0 {
		t.Fatalf("dry-run: created=%d draftsPublished=%d, want 1/0", res.InlineCreated, res.InlineDraftsPublished)
	}
	if res.SummaryAction != "dry-run" {
		t.Fatalf("SummaryAction = %q, want dry-run", res.SummaryAction)
	}
	if len(mock.createdDiscussions) != 0 || len(mock.deletedNotes) != 0 || len(mock.resolvedDiscIDs) != 0 {
		t.Fatalf("dry-run must not mutate discussions: created=%d deleted=%v resolved=%v",
			len(mock.createdDiscussions), mock.deletedNotes, mock.resolvedDiscIDs)
	}
	if len(mock.createdNotes) != 0 || len(mock.updatedNotes) != 0 || len(mock.updatedDiscNotes) != 0 {
		t.Fatalf("dry-run must not touch notes/discussion notes: created=%d updated=%v discUpdated=%v",
			len(mock.createdNotes), mock.updatedNotes, mock.updatedDiscNotes)
	}
	// The strongest invariant: the server saw not a single POST/PUT/DELETE.
	if len(mock.mutatingCalls) != 0 {
		t.Fatalf("dry-run performed mutating calls: %v", mock.mutatingCalls)
	}
	if mock.bulkPublishCalls != 0 || len(mock.deletedDraftIDs) != 0 || len(mock.createdDraftNotes) != 0 {
		t.Fatalf("dry-run must not use the Draft Notes API: bulk=%d deleted=%v created=%v",
			mock.bulkPublishCalls, mock.deletedDraftIDs, mock.createdDraftNotes)
	}
	if len(mock.draftNotes) != 1 || mock.draftNotes[0].ID != 901 {
		t.Fatalf("dry-run must leave pending drafts untouched: %+v", mock.draftNotes)
	}
	// The relocated thread must count as an active open inline thread in the summary.
	if !strings.Contains(res.SummaryBody, "прикреплено к коду: **2** (открыто: **2**)") {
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
	if res2.InlineKept != 1 || res2.InlineRelocated != 0 {
		t.Fatalf("second run should keep cleanly: kept=%d relocated=%d", res2.InlineKept, res2.InlineRelocated)
	}
	if _, ok := mock.updatedDiscNotes[10]; ok {
		t.Fatalf("second run must not rewrite the inline note #10 again")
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
	if res3.ActiveErrors != 1 || res3.SuppressedFingerprints[strings.ToLower(rep.Findings[0].Fingerprint)] {
		t.Fatalf("resolved error must stay active and unsuppressed: activeErrors=%d suppressed=%v", res3.ActiveErrors, res3.SuppressedFingerprints)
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

// ---------------------------------------------------------------------------
// Batch inline publishing via GitLab Draft Notes + resolvable summary ack.
// ---------------------------------------------------------------------------

// resetMockMutations clears all recorded mutating-call bookkeeping (but keeps
// the discussion/note state) so consecutive SyncMR runs are asserted cleanly.
func resetMockMutations(m *mockGitLabServer) {
	m.mutatingCalls = nil
	m.createdDiscussions = nil
	m.createdTopLevel = nil
	m.resolvedDiscIDs = nil
	m.reopenedDiscIDs = nil
	m.updatedDiscNotes = make(map[int]string)
	m.deletedNotes = nil
	m.createdNotes = nil
	m.updatedNotes = make(map[int]string)
	m.bulkPublishCalls = 0
	m.deletedDraftIDs = nil
	m.createdDraftNotes = nil
	m.draftNotes = nil
}

// findSummaryDisc locates the sticky summary discussion inside the mock state.
func findSummaryDisc(t *testing.T, m *mockGitLabServer) (id string, noteID int, resolved, resolvable bool) {
	t.Helper()
	for _, d := range m.discussions {
		if len(d.Notes) == 0 || d.Notes[0].System {
			continue
		}
		if strings.Contains(d.Notes[0].Body, SummaryMarker) {
			n := d.Notes[0]
			return d.ID, n.ID, n.Resolved, n.Resolvable
		}
	}
	t.Fatal("sticky summary discussion not found on the mock MR")
	return "", 0, false, false
}

// wantAckFPs asserts the hidden summary ack marker lists exactly want fps.
func wantAckFPs(t *testing.T, body, want string) {
	t.Helper()
	m := summaryAckRE.FindStringSubmatch(body)
	if m == nil {
		t.Fatalf("summary body lacks the ack marker:\n%s", body)
	}
	if m[1] != want {
		t.Fatalf("ack marker = %q, want %q\nbody:\n%s", m[1], want, body)
	}
}

func summaryWarnFinding(line int, fp string) report.Finding {
	return report.Finding{
		File: relocFile, Line: line, Rule: "CAL030", Severity: "warning",
		Placement: config.PlacementSummary, Message: "bad indent", Fingerprint: fp,
	}
}

// TestSyncMRBatchPublishesInlineThreadsAsDraftNotes proves N new inline threads
// cost exactly ONE bulk_publish call.
func TestSyncMRBatchPublishesInlineThreadsAsDraftNotes(t *testing.T) {
	mock, srv := newMockGitLabServer(t)
	mock.diffs = relocMRDiff()
	client := relocClient(t, srv)

	rep := relocReport(
		relocFinding(2, "beef000000000001"),
		relocFinding(3, "beef000000000002"),
		relocFinding(4, "beef000000000003"),
		relocFinding(5, "beef000000000004"),
	)
	res, err := SyncMR(context.Background(), client, rep, SyncOptions{
		ProjectID: "99", MRIID: 42, Review: config.Default().Review, Language: "enu",
	})
	if err != nil {
		t.Fatalf("SyncMR failed: %v", err)
	}
	if res.InlineCreated != 4 || res.InlineDraftsPublished != 4 {
		t.Fatalf("InlineCreated=%d InlineDraftsPublished=%d, want 4/4", res.InlineCreated, res.InlineDraftsPublished)
	}
	if mock.bulkPublishCalls != 1 {
		t.Fatalf("bulkPublishCalls=%d, want exactly 1 for 4 inline threads", mock.bulkPublishCalls)
	}
	if len(mock.createdDraftNotes) != 4 {
		t.Fatalf("createdDraftNotes=%d, want 4 staged drafts", len(mock.createdDraftNotes))
	}
	if len(mock.draftNotes) != 0 {
		t.Fatalf("own drafts must be published away, left %+v", mock.draftNotes)
	}
	if len(mock.createdDiscussions) != 4 {
		t.Fatalf("materialized inline threads=%d, want 4", len(mock.createdDiscussions))
	}
	for i, cd := range mock.createdDiscussions {
		if !strings.Contains(cd.Body, "prereviewcal:inline") {
			t.Fatalf("materialized thread %d lost the inline marker: %q", i, cd.Body)
		}
		if cd.Position.HeadSHA != mock.mr.DiffRefs.HeadSHA || cd.Position.NewLine < 2 || cd.Position.NewLine > 5 {
			t.Fatalf("materialized thread %d has bad position %+v", i, cd.Position)
		}
	}
	// Inline threads must NOT bypass the batch: the only direct POST /discussions
	// is the top-level resolvable summary.
	postDisc := 0
	for _, call := range mock.mutatingCalls {
		if call == "POST "+mockMRBase+"/discussions" {
			postDisc++
		}
	}
	if postDisc != 1 {
		t.Fatalf("POST /discussions calls=%d, want 1 (summary only; inline went via drafts)", postDisc)
	}
}

// TestSyncMRDraftCleanupDeletesOnlyBotDrafts proves the safety sweep: unfinished
// BOT drafts from crashed runs are discarded before staging, foreign human
// drafts are never deleted nor bulk-published.
func TestSyncMRDraftCleanupDeletesOnlyBotDrafts(t *testing.T) {
	mock, srv := newMockGitLabServer(t)
	mock.diffs = relocMRDiff()
	mock.draftNotes = []DraftNote{
		{ID: 901, Note: "old bot draft\n<!-- prereviewcal:inline fp=cafe000000000001 sev=warning -->",
			Position: &NotePosition{NewPath: relocFile, NewLine: 3, PositionType: "text"}},
		{ID: 902, Note: "old bot summary draft\n" + SummaryMarker},
		{ID: 903, Note: "colleague WIP draft — do not touch me"},
	}
	client := relocClient(t, srv)

	res, err := SyncMR(context.Background(), client, relocReport(relocFinding(2, "cafe000000000009")), SyncOptions{
		ProjectID: "99", MRIID: 42, Review: config.Default().Review, Language: "enu",
	})
	if err != nil {
		t.Fatalf("SyncMR failed: %v", err)
	}
	if res.InlineCreated != 1 || res.InlineDraftsPublished != 1 || mock.bulkPublishCalls != 1 {
		t.Fatalf("created=%d published=%d bulk=%d, want 1/1/1", res.InlineCreated, res.InlineDraftsPublished, mock.bulkPublishCalls)
	}
	// Exactly the two stale BOT drafts are removed (inline marker or summary marker).
	if len(mock.deletedDraftIDs) != 2 || mock.deletedDraftIDs[0] != 901 || mock.deletedDraftIDs[1] != 902 {
		t.Fatalf("deletedDraftIDs=%v, want [901 902]", mock.deletedDraftIDs)
	}
	// The foreign human draft is never deleted and never published.
	if len(mock.draftNotes) != 1 || mock.draftNotes[0].ID != 903 {
		t.Fatalf("foreign draft must stay pending, got %+v", mock.draftNotes)
	}
	for _, d := range mock.discussions {
		if len(d.Notes) > 0 && strings.Contains(d.Notes[0].Body, "colleague WIP") {
			t.Fatal("human draft must never be materialized into a discussion")
		}
	}
}

// TestSyncMRDraftNotesFallbackOnOldGitLab proves transparent degradation when
// the Draft Notes API answers 404/405: threads are created directly and the
// summary falls back to the legacy plain note.
func TestSyncMRDraftNotesFallbackOnOldGitLab(t *testing.T) {
	for _, status := range []int{http.StatusNotFound, http.StatusMethodNotAllowed} {
		status := status
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			mock, srv := newMockGitLabServer(t)
			mock.diffs = relocMRDiff()
			mock.draftAPIStatus = status
			client := relocClient(t, srv)

			rep := relocReport(
				relocFinding(2, "face000000000001"),
				relocFinding(3, "face000000000002"),
			)
			res, err := SyncMR(context.Background(), client, rep, SyncOptions{
				ProjectID: "99", MRIID: 42, Review: config.Default().Review, Language: "enu",
			})
			if err != nil {
				t.Fatalf("SyncMR failed: %v", err)
			}
			if res.InlineCreated != 2 {
				t.Fatalf("InlineCreated=%d, want 2", res.InlineCreated)
			}
			if res.InlineDraftsPublished != 0 || mock.bulkPublishCalls != 0 {
				t.Fatalf("fallback must not use drafts: published=%d bulk=%d", res.InlineDraftsPublished, mock.bulkPublishCalls)
			}
			if len(mock.createdDraftNotes) != 0 || len(mock.deletedDraftIDs) != 0 {
				t.Fatalf("no draft POST/DELETE expected: created=%v deleted=%v", mock.createdDraftNotes, mock.deletedDraftIDs)
			}
			for _, call := range mock.mutatingCalls {
				if strings.Contains(call, "/draft_notes") {
					t.Fatalf("no mutating draft_notes call may happen after the 404/405 probe: %v", mock.mutatingCalls)
				}
			}
			// Both threads went straight to POST /discussions WITH diff positions.
			if len(mock.createdDiscussions) != 2 {
				t.Fatalf("direct inline discussions=%d, want 2", len(mock.createdDiscussions))
			}
			for _, cd := range mock.createdDiscussions {
				if cd.Position.NewLine == 0 || cd.Position.HeadSHA != mock.mr.DiffRefs.HeadSHA {
					t.Fatalf("direct discussion lost its diff position: %+v", cd.Position)
				}
			}
			// Old server -> the summary stays a legacy plain note (POST /notes).
			if len(mock.createdNotes) != 1 || !strings.Contains(mock.createdNotes[0], SummaryMarker) {
				t.Fatalf("expected legacy sticky summary note, createdNotes=%v", mock.createdNotes)
			}
			if len(mock.createdTopLevel) != 0 {
				t.Fatalf("no top-level discussion expected on old GitLab, got %v", mock.createdTopLevel)
			}
		})
	}
}

// TestSyncMRDraftNoteHTTP422DemotesWithoutAborting proves a rejected draft
// (GitLab 422 on POST /draft_notes) demotes that finding to the summary like
// the old 400 fallback, while the rest of the batch still publishes fine.
func TestSyncMRDraftNoteHTTP422DemotesWithoutAborting(t *testing.T) {
	mock, srv := newMockGitLabServer(t)
	mock.diffs = relocMRDiff()
	mock.rejectInlineLine[3] = true // POST /draft_notes answers 422 for this line
	client := relocClient(t, srv)

	rep := relocReport(
		relocFinding(2, "d0cc000000000001"),
		relocFinding(3, "d0cc000000000002"),
	)
	res, err := SyncMR(context.Background(), client, rep, SyncOptions{
		ProjectID: "99", MRIID: 42, Review: config.Default().Review, Language: "enu",
	})
	if err != nil {
		t.Fatalf("SyncMR must not abort on draft-note 422: %v", err)
	}
	if res.InlineCreated != 1 || res.DemotedFallback != 1 {
		t.Fatalf("created=%d fallback=%d, want 1/1", res.InlineCreated, res.DemotedFallback)
	}
	if mock.bulkPublishCalls != 1 || res.InlineDraftsPublished != 1 {
		t.Fatalf("bulk=%d published=%d, want 1/1", mock.bulkPublishCalls, res.InlineDraftsPublished)
	}
	if len(mock.createdDraftNotes) != 1 {
		t.Fatalf("the 422-rejected draft must not be stored, createdDraftNotes=%v", mock.createdDraftNotes)
	}
	// Both positions were attempted through the draft API.
	draftPosts := 0
	for _, call := range mock.mutatingCalls {
		if call == "POST "+mockMRBase+"/draft_notes" {
			draftPosts++
		}
	}
	if draftPosts != 2 {
		t.Fatalf("draft POST attempts=%d, want 2 (calls=%v)", draftPosts, mock.mutatingCalls)
	}
	// The rejected finding lands in the summary with the diff-position reason.
	if !strings.Contains(res.SummaryBody, "diff position") {
		t.Fatalf("rejected finding must show the diff-position reason:\n%s", res.SummaryBody)
	}
}

// TestSyncMRSummaryResolveSuppressesWarnings walks the full acknowledgment
// lifecycle: post -> human resolves everything -> identical push is fully
// suppressed and stays resolved -> fixing one warning shrinks the ack set ->
// a NEW warning auto-reopens the summary discussion.
func TestSyncMRSummaryResolveSuppressesWarnings(t *testing.T) {
	mock, srv := newMockGitLabServer(t)
	mock.diffs = relocMRDiff()
	client := relocClient(t, srv)

	// 5 inline-tier warnings (cap 3 -> 2 demoted overflow) + 2 summary-tier ones.
	base := []report.Finding{
		relocFinding(1, "aa11000000000001"),
		relocFinding(2, "aa11000000000002"),
		relocFinding(3, "aa11000000000003"),
		relocFinding(4, "aa11000000000004"),
		relocFinding(5, "aa11000000000005"),
		summaryWarnFinding(9, "bb22000000000001"),
		summaryWarnFinding(10, "bb22000000000002"),
	}
	reviewCfg := config.Default().Review
	reviewCfg.MaxInlineComments = 3
	run := func(phase string, findings []report.Finding) *SyncResult {
		t.Helper()
		res, err := SyncMR(context.Background(), client, relocReport(findings...), SyncOptions{
			ProjectID: "99", MRIID: 42, Review: reviewCfg, Language: "enu",
		})
		if err != nil {
			t.Fatalf("%s: SyncMR failed: %v", phase, err)
		}
		return res
	}

	// -- Run 1: fresh MR -> 3 inline threads via ONE draft batch + resolvable summary.
	res1 := run("run 1", base)
	if res1.InlineCreated != 3 || res1.DemotedOverflow != 2 || res1.InlineDraftsPublished != 3 {
		t.Fatalf("run 1: created=%d overflow=%d published=%d, want 3/2/3",
			res1.InlineCreated, res1.DemotedOverflow, res1.InlineDraftsPublished)
	}
	if mock.bulkPublishCalls != 1 {
		t.Fatalf("run 1: bulkPublishCalls=%d, want 1", mock.bulkPublishCalls)
	}
	if res1.SummarySuppressed != 0 || res1.ActiveWarnings != 7 || res1.ActiveErrors != 0 {
		t.Fatalf("run 1: suppressed=%d active=%d/%d, want 0/7/0",
			res1.SummarySuppressed, res1.ActiveWarnings, res1.ActiveErrors)
	}
	if res1.SummaryAction != "created" || len(mock.createdTopLevel) != 1 {
		t.Fatalf("run 1: summary=%q topLevelDisc=%d, want created/1", res1.SummaryAction, len(mock.createdTopLevel))
	}
	sumID, sumNoteID, sumResolved, sumResolvable := findSummaryDisc(t, mock)
	if sumResolved || !sumResolvable {
		t.Fatalf("run 1: summary must be created OPEN + resolvable (Resolve button), got resolved=%v resolvable=%v",
			sumResolved, sumResolvable)
	}
	wantAckFPs(t, res1.SummaryBody, "aa11000000000004,aa11000000000005,bb22000000000001,bb22000000000002")

	// -- A human resolves all three inline threads AND the summary discussion.
	for i := range mock.discussions {
		for j := range mock.discussions[i].Notes {
			if mock.discussions[i].Notes[j].Resolvable {
				mock.discussions[i].Notes[j].Resolved = true
			}
		}
	}
	resetMockMutations(mock)

	// -- Run 2: identical report -> nothing recreated, summary stays resolved.
	res2 := run("run 2", base)
	if res2.InlineSuppressed != 3 || res2.SummarySuppressed != 4 {
		t.Fatalf("run 2: inlineSuppressed=%d summarySuppressed=%d, want 3/4",
			res2.InlineSuppressed, res2.SummarySuppressed)
	}
	if res2.InlineCreated != 0 || res2.InlineRelocated != 0 || res2.InlineKept != 0 {
		t.Fatalf("run 2: created/relocated/kept=%d/%d/%d, want 0/0/0 (ack-suppressed demotions must not leak into inline threads)",
			res2.InlineCreated, res2.InlineRelocated, res2.InlineKept)
	}
	if mock.bulkPublishCalls != 0 || res2.InlineDraftsPublished != 0 || len(mock.createdDiscussions) != 0 {
		t.Fatalf("run 2: no thread may be staged/created: bulk=%d published=%d created=%d",
			mock.bulkPublishCalls, res2.InlineDraftsPublished, len(mock.createdDiscussions))
	}
	if len(mock.reopenedDiscIDs) != 0 || len(mock.resolvedDiscIDs) != 0 {
		t.Fatalf("run 2: resolved summary must stay untouched: reopened=%v resolved=%v",
			mock.reopenedDiscIDs, mock.resolvedDiscIDs)
	}
	if res2.ActiveWarnings != 0 || res2.ActiveErrors != 0 {
		t.Fatalf("run 2: active warnings/errors=%d/%d, want 0/0", res2.ActiveWarnings, res2.ActiveErrors)
	}
	if res2.SummaryAction != "updated" {
		t.Fatalf("run 2: SummaryAction=%q, want updated", res2.SummaryAction)
	}
	wantBanner := i18n.Format("enu", i18n.UIGitLabSummarySuppressedBanner, 4)
	if !strings.Contains(res2.SummaryBody, wantBanner) {
		t.Fatalf("run 2: suppressed banner missing from body:\n%s", res2.SummaryBody)
	}
	if !strings.Contains(res2.SummaryBody, i18n.Format("enu", i18n.UIGitLabMetaTriage, 0, 7, 3, 0)) {
		t.Fatalf("run 2: meta line must count all suppressed findings and closed pins:\n%s", res2.SummaryBody)
	}
	if !strings.Contains(res2.SummaryBody, i18n.Format("enu", i18n.UIGitLabSummaryAllSuppressed, 7)) ||
		strings.Contains(res2.SummaryBody, "issues found:") {
		t.Fatalf("run 2: summary header should report all findings suppressed:\n%s", res2.SummaryBody)
	}
	postedBody, ok := mock.updatedDiscNotes[sumNoteID]
	if !ok {
		t.Fatalf("run 2: summary note %d was not updated, updates=%v", sumNoteID, mock.updatedDiscNotes)
	}
	if !strings.Contains(postedBody, wantBanner) {
		t.Fatalf("run 2: posted summary body must show the suppressed banner:\n%s", postedBody)
	}
	wantAckFPs(t, postedBody, "aa11000000000004,aa11000000000005,bb22000000000001,bb22000000000002")
	if _, _, resolvedNow, _ := findSummaryDisc(t, mock); !resolvedNow {
		t.Fatal("run 2: summary discussion must remain resolved")
	}

	// -- Run 3: one acknowledged warning got FIXED -> still resolved; the ack
	// set drops it so a future regression counts as NEW again.
	resetMockMutations(mock)
	fixed := append(append([]report.Finding{}, base[:4]...), base[5:]...)
	res3 := run("run 3", fixed)
	if res3.InlineSuppressed != 3 || res3.SummarySuppressed != 3 {
		t.Fatalf("run 3: suppressed=%d/%d, want 3/3", res3.InlineSuppressed, res3.SummarySuppressed)
	}
	if res3.ActiveWarnings != 0 || res3.ActiveErrors != 0 {
		t.Fatalf("run 3: active=%d/%d, want 0/0", res3.ActiveWarnings, res3.ActiveErrors)
	}
	if len(mock.reopenedDiscIDs) != 0 {
		t.Fatalf("run 3: a FIXED warning must not reopen the summary: %v", mock.reopenedDiscIDs)
	}
	if _, _, resolvedNow, _ := findSummaryDisc(t, mock); !resolvedNow {
		t.Fatal("run 3: summary must remain resolved")
	}
	wantAckFPs(t, mock.updatedDiscNotes[sumNoteID], "aa11000000000004,bb22000000000001,bb22000000000002")
	if strings.Contains(mock.updatedDiscNotes[sumNoteID], "aa11000000000005") {
		t.Fatal("run 3: fingerprint of the fixed warning must drop out of the ack marker")
	}

	// -- Run 4: one NEW warning appears -> the summary reopens automatically.
	resetMockMutations(mock)
	withNew := append(append([]report.Finding{}, fixed...), summaryWarnFinding(11, "cc33000000000009"))
	res4 := run("run 4", withNew)
	if len(mock.reopenedDiscIDs) != 1 || mock.reopenedDiscIDs[0] != sumID {
		t.Fatalf("run 4: new warning must reopen the summary, reopened=%v (sumID=%s)", mock.reopenedDiscIDs, sumID)
	}
	if res4.ActiveWarnings != 1 || res4.ActiveErrors != 0 {
		t.Fatalf("run 4: active=%d/%d, want 1/0", res4.ActiveWarnings, res4.ActiveErrors)
	}
	if res4.SummarySuppressed != 3 {
		t.Fatalf("run 4: SummarySuppressed=%d, want 3", res4.SummarySuppressed)
	}
	if res4.InlineCreated != 0 || mock.bulkPublishCalls != 0 {
		t.Fatalf("run 4: still no new inline threads: created=%d bulk=%d", res4.InlineCreated, mock.bulkPublishCalls)
	}
	if _, _, resolvedNow, _ := findSummaryDisc(t, mock); resolvedNow {
		t.Fatal("run 4: summary discussion must be reopened")
	}
	// Reopened -> the ack marker lists ALL current non-error findings again, so
	// one further Resolve click acknowledges the whole visible batch.
	wantAckFPs(t, mock.updatedDiscNotes[sumNoteID],
		"aa11000000000004,bb22000000000001,bb22000000000002,cc33000000000009")
	// The suppressed-banner is only shown while the summary STAYS resolved.
	if strings.Contains(res4.SummaryBody, i18n.Format("enu", i18n.UIGitLabSummarySuppressedBanner, 3)) {
		t.Fatal("run 4: reopened summary must not claim suppression via the resolved banner")
	}
}

// TestSyncMRSummaryResolveNeverSuppressesErrors proves the negative case: even
// when the ack marker lists an error fingerprint (older buggy marker or copied
// body), errors reopen the resolved summary and keep counting as active.
func TestSyncMRSummaryResolveNeverSuppressesErrors(t *testing.T) {
	mock, srv := newMockGitLabServer(t)
	mock.diffs = relocMRDiff()
	// Human resolved the sticky summary discussion; its ack marker wrongly
	// contains both the warning AND an error fingerprint.
	mock.discussions = []Discussion{
		{
			ID: "sum-ack",
			Notes: []Note{
				{ID: 77, Resolvable: true, Resolved: true,
					Body: "stale summary\n" + SummaryMarker +
						"\n<!-- prereviewcal:summary-ack fps=dd44000000000001,dd44000000000002 -->"},
			},
		},
	}
	client := relocClient(t, srv)

	ackedWarn := summaryWarnFinding(9, "dd44000000000001")
	ackedErr := report.Finding{File: relocFile, Line: 10, Rule: "CAL040", Severity: "error",
		Placement: config.PlacementSummary, Message: "duplicate ID", Fingerprint: "dd44000000000002"}
	demotedErr := report.Finding{File: relocFile, Line: 99, Rule: "CAL042", Severity: "error",
		Placement: config.PlacementInline, Message: "broken reference", Fingerprint: "dd44000000000003"}

	res, err := SyncMR(context.Background(), client, relocReport(ackedWarn, ackedErr, demotedErr), SyncOptions{
		ProjectID: "99", MRIID: 42, Review: config.Default().Review, Language: "enu",
	})
	if err != nil {
		t.Fatalf("SyncMR failed: %v", err)
	}
	if res.SummarySuppressed != 1 {
		t.Fatalf("SummarySuppressed=%d, want 1 (only the acknowledged warning)", res.SummarySuppressed)
	}
	if res.ActiveErrors != 2 || res.ActiveWarnings != 0 {
		t.Fatalf("active errors/warnings=%d/%d, want 2/0 (errors never suppressed)", res.ActiveErrors, res.ActiveWarnings)
	}
	if len(mock.reopenedDiscIDs) != 1 || mock.reopenedDiscIDs[0] != "sum-ack" {
		t.Fatalf("errors must reopen the resolved summary, reopened=%v", mock.reopenedDiscIDs)
	}
	if res.DemotedOutside != 1 {
		t.Fatalf("DemotedOutside=%d, want 1 (error outside diff stays demoted but visible)", res.DemotedOutside)
	}
	body, ok := mock.updatedDiscNotes[77]
	if !ok {
		t.Fatalf("expected the summary discussion note to be refreshed, updates=%v", mock.updatedDiscNotes)
	}
	if !strings.Contains(body, SummaryMarker) {
		t.Fatal("the sticky SummaryMarker must survive the reopen update")
	}
	// Error fingerprints must never live inside the ack marker.
	wantAckFPs(t, body, "dd44000000000001")
	if strings.Contains(body, "fps=dd44000000000002") || strings.Contains(body, ",dd44000000000002") ||
		strings.Contains(body, ",dd44000000000003") {
		t.Fatalf("error findings leaked into the ack marker:\n%s", body)
	}
}

// TestSyncMRSummaryRendersEveryDemotedFindingInUnifiedFileSection proves all
// findings remain visible in the single per-file summary table.
func TestSyncMRSummaryRendersEveryDemotedFindingInUnifiedFileSection(t *testing.T) {
	outsideFinding := func(i int) report.Finding {
		return report.Finding{
			File: relocFile, Line: 90 + i, Rule: "CAL053", Severity: "warning",
			Placement: config.PlacementInline, Message: "bad SETRANGE",
			Fingerprint: fmt.Sprintf("ee5500000000000%d", i),
		}
	}
	summaryBodyFor := func(count int) *SyncResult {
		t.Helper()
		mock, srv := newMockGitLabServer(t)
		mock.diffs = relocMRDiff()
		client := relocClient(t, srv)
		var findings []report.Finding
		for i := 1; i <= count; i++ {
			findings = append(findings, outsideFinding(i))
		}
		res, err := SyncMR(context.Background(), client, relocReport(findings...), SyncOptions{
			ProjectID: "99", MRIID: 42, Review: config.Default().Review, Language: "enu",
		})
		if err != nil {
			t.Fatalf("SyncMR failed: %v", err)
		}
		if res.DemotedOutside != count || res.InlineCreated != 0 {
			t.Fatalf("demoted=%d created=%d, want %d/0", res.DemotedOutside, res.InlineCreated, count)
		}
		return res
	}

	// More than five findings remain in the unified per-file table.
	res6 := summaryBodyFor(6)
	if strings.Count(res6.SummaryBody, "<details>") != 1 || strings.Count(res6.SummaryBody, "</details>") != 1 {
		t.Fatalf("unified summary must not render a separate demoted expander:\n%s", res6.SummaryBody)
	}
	if strings.Count(res6.SummaryBody, "bad SETRANGE") != 6 || !strings.Contains(res6.SummaryBody, "not attached: outside diff") {
		t.Fatalf("unified table must contain each finding and its demotion reason:\n%s", res6.SummaryBody)
	}
	if res6.ActiveWarnings != 6 {
		t.Fatalf("ActiveWarnings=%d, want 6", res6.ActiveWarnings)
	}

	// Five findings likewise remain visible.
	res5 := summaryBodyFor(5)
	if strings.Count(res5.SummaryBody, "bad SETRANGE") != 5 || strings.Count(res5.SummaryBody, "<details>") != 1 {
		t.Fatalf("5 demoted findings must share one table:\n%s", res5.SummaryBody)
	}
	if !strings.Contains(res5.SummaryBody, "| Line | Rule | Description |") {
		t.Fatal("unified table header missing")
	}
}
