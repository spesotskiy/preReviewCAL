package gitlab

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const (
	draftsTestToken   = "draft-test-token"
	draftsProjectName = "99"
	draftsMRIID       = 7
)

// newDraftsClient spins up an httptest.Server backed client for draft-note and
// discussion API tests. The handler must validate method, path and token itself.
func newDraftsClient(t *testing.T, handler http.HandlerFunc) (*Client, *httptest.Server) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	client, err := NewClient(ClientOptions{BaseURL: srv.URL, Token: draftsTestToken})
	if err != nil {
		t.Fatalf("NewClient failed: %v", err)
	}
	return client, srv
}

func draftTestPath(suffix string) string {
	return "/api/v4/projects/" + draftsProjectName + "/merge_requests/7" + suffix
}

func TestListDraftNotesPaginatesAcrossPages(t *testing.T) {
	var pagesSeen []string
	client, _ := newDraftsClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("method = %s, want GET", r.Method)
		}
		if r.Header.Get("PRIVATE-TOKEN") != draftsTestToken {
			t.Errorf("PRIVATE-TOKEN header = %q, want %q", r.Header.Get("PRIVATE-TOKEN"), draftsTestToken)
			http.Error(w, `{"message":"401 Unauthorized"}`, http.StatusUnauthorized)
			return
		}
		if want := draftTestPath("/draft_notes"); r.URL.Path != want {
			t.Errorf("path = %q, want %q", r.URL.Path, want)
		}
		if got := r.URL.Query().Get("per_page"); got != "100" {
			t.Errorf("per_page = %q, want 100", got)
		}
		page := r.URL.Query().Get("page")
		pagesSeen = append(pagesSeen, page)
		w.Header().Set("Content-Type", "application/json")
		if page == "1" {
			w.Header().Set("X-Next-Page", "2")
			_ = json.NewEncoder(w).Encode([]DraftNote{
				{
					ID:   11,
					Note: "**CAL012** (warning) inline draft",
					Position: &NotePosition{
						BaseSHA:      "base0000",
						StartSHA:     "start000",
						HeadSHA:      "head1111",
						PositionType: "text",
						NewPath:      "docs/a.txt",
						NewLine:      42,
					},
				},
			})
			return
		}
		// Final page: empty array, no X-Next-Page header.
		_, _ = w.Write([]byte("[]"))
	})

	drafts, err := client.ListDraftNotes(context.Background(), draftsProjectName, draftsMRIID)
	if err != nil {
		t.Fatalf("ListDraftNotes failed: %v", err)
	}
	if len(pagesSeen) != 2 || pagesSeen[0] != "1" || pagesSeen[1] != "2" {
		t.Fatalf("pages requested = %v, want [1 2]", pagesSeen)
	}
	if len(drafts) != 1 {
		t.Fatalf("got %d drafts, want 1: %+v", len(drafts), drafts)
	}
	d := drafts[0]
	if d.ID != 11 {
		t.Errorf("draft ID = %d, want 11", d.ID)
	}
	if d.Note != "**CAL012** (warning) inline draft" {
		t.Errorf("draft Note = %q", d.Note)
	}
	if d.Position == nil {
		t.Fatal("draft Position = nil, want decoded position")
	}
	pos := d.Position
	if pos.BaseSHA != "base0000" || pos.StartSHA != "start000" || pos.HeadSHA != "head1111" {
		t.Errorf("position SHAs = %+v", pos)
	}
	if pos.NewPath != "docs/a.txt" || pos.NewLine != 42 {
		t.Errorf("position file/line = %s:%d, want docs/a.txt:42", pos.NewPath, pos.NewLine)
	}
}

func TestListDraftNotesEmpty(t *testing.T) {
	requests := 0
	client, _ := newDraftsClient(t, func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.URL.Path != draftTestPath("/draft_notes") {
			t.Errorf("path = %q", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("[]"))
	})

	drafts, err := client.ListDraftNotes(context.Background(), draftsProjectName, draftsMRIID)
	if err != nil {
		t.Fatalf("ListDraftNotes failed: %v", err)
	}
	if len(drafts) != 0 {
		t.Errorf("got %d drafts, want 0", len(drafts))
	}
	if requests != 1 {
		t.Errorf("server saw %d requests, want 1 (pagination must stop on empty page)", requests)
	}
}

func TestCreateDraftNoteWithPosition(t *testing.T) {
	var rawBody string
	client, _ := newDraftsClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method = %s, want POST", r.Method)
		}
		if r.URL.Path != draftTestPath("/draft_notes") {
			t.Errorf("path = %q, want %q", r.URL.Path, draftTestPath("/draft_notes"))
		}
		if r.Header.Get("PRIVATE-TOKEN") != draftsTestToken {
			t.Errorf("missing auth token header")
		}
		b, _ := io.ReadAll(r.Body)
		rawBody = string(b)
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":77,"note":"draft body"}`))
	})

	pos := &NotePosition{
		BaseSHA:      "base0000",
		StartSHA:     "start000",
		HeadSHA:      "head1111",
		PositionType: "text",
		NewPath:      "docs/a.txt",
		NewLine:      10,
	}
	draft, err := client.CreateDraftNote(context.Background(), draftsProjectName, draftsMRIID, "draft body", pos)
	if err != nil {
		t.Fatalf("CreateDraftNote failed: %v", err)
	}
	if draft == nil || draft.ID != 77 || draft.Note != "draft body" {
		t.Fatalf("decoded draft = %+v, want ID 77 / note \"draft body\"", draft)
	}

	var payload map[string]any
	if err := json.Unmarshal([]byte(rawBody), &payload); err != nil {
		t.Fatalf("request body is not valid JSON: %v (%q)", err, rawBody)
	}
	if got, ok := payload["note"]; !ok || got != "draft body" {
		t.Errorf(`payload["note"] = %v (present=%v), want "draft body"`, got, ok)
	}
	if _, ok := payload["body"]; ok {
		t.Errorf(`payload must use "note", not "body": %s`, rawBody)
	}
	posRaw, ok := payload["position"].(map[string]any)
	if !ok {
		t.Fatalf(`payload["position"] missing or not an object: %s`, rawBody)
	}
	for key, want := range map[string]string{
		"base_sha":  "base0000",
		"start_sha": "start000",
		"head_sha":  "head1111",
		"new_path":  "docs/a.txt",
	} {
		if got := posRaw[key]; got != want {
			t.Errorf("position[%q] = %v, want %v", key, got, want)
		}
	}
	if got := posRaw["new_line"]; got != float64(10) {
		t.Errorf("position[new_line] = %v, want 10", got)
	}
}

func TestCreateDraftNoteWithoutPositionOmitsKey(t *testing.T) {
	var rawBody string
	client, _ := newDraftsClient(t, func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		rawBody = string(b)
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":78,"note":"top-level draft"}`))
	})

	draft, err := client.CreateDraftNote(context.Background(), draftsProjectName, draftsMRIID, "top-level draft", nil)
	if err != nil {
		t.Fatalf("CreateDraftNote failed: %v", err)
	}
	if draft.ID != 78 || draft.Position != nil {
		t.Fatalf("decoded draft = %+v", draft)
	}
	if strings.Contains(rawBody, `"position"`) {
		t.Errorf(`raw request body must NOT contain "position": %s`, rawBody)
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(rawBody), &payload); err != nil {
		t.Fatalf("request body is not valid JSON: %v", err)
	}
	if payload["note"] != "top-level draft" {
		t.Errorf(`payload["note"] = %v, want "top-level draft"`, payload["note"])
	}
	if len(payload) != 1 {
		t.Errorf("payload keys = %v, want only [note]", payloadKeys(payload))
	}
}

func payloadKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	return keys
}

func TestCreateDraftNoteAPIErrors(t *testing.T) {
	for _, status := range []int{http.StatusBadRequest, http.StatusNotFound, http.StatusUnprocessableEntity} {
		status := status
		t.Run(http.StatusText(status), func(t *testing.T) {
			client, _ := newDraftsClient(t, func(w http.ResponseWriter, r *http.Request) {
				http.Error(w, `{"message":"boom"}`, status)
			})
			_, err := client.CreateDraftNote(context.Background(), draftsProjectName, draftsMRIID, "x", nil)
			var apiErr *APIError
			if !errors.As(err, &apiErr) {
				t.Fatalf("CreateDraftNote error = %v (%T), want *APIError", err, err)
			}
			if apiErr.StatusCode != status {
				t.Errorf("APIError.StatusCode = %d, want %d", apiErr.StatusCode, status)
			}
		})
	}
}

func TestDeleteDraftNote(t *testing.T) {
	var seenMethod, seenPath string
	client, _ := newDraftsClient(t, func(w http.ResponseWriter, r *http.Request) {
		seenMethod, seenPath = r.Method, r.URL.Path
		w.WriteHeader(http.StatusNoContent)
	})
	if err := client.DeleteDraftNote(context.Background(), draftsProjectName, draftsMRIID, 77); err != nil {
		t.Fatalf("DeleteDraftNote failed: %v", err)
	}
	if seenMethod != http.MethodDelete {
		t.Errorf("method = %s, want DELETE", seenMethod)
	}
	if want := draftTestPath("/draft_notes/77"); seenPath != want {
		t.Errorf("path = %q, want %q", seenPath, want)
	}
}

func TestDeleteDraftNoteAPIError(t *testing.T) {
	client, _ := newDraftsClient(t, func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"message":"404 Draft Note not found"}`, http.StatusNotFound)
	})
	err := client.DeleteDraftNote(context.Background(), draftsProjectName, draftsMRIID, 77)
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("error = %v (%T), want *APIError", err, err)
	}
	if apiErr.StatusCode != http.StatusNotFound {
		t.Errorf("APIError.StatusCode = %d, want 404", apiErr.StatusCode)
	}
}

func TestBulkPublishDraftNotes(t *testing.T) {
	var seenMethod, seenPath string
	var rawBody []byte
	client, _ := newDraftsClient(t, func(w http.ResponseWriter, r *http.Request) {
		seenMethod, seenPath = r.Method, r.URL.Path
		rawBody, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusNoContent) // empty body, 204
	})
	if err := client.BulkPublishDraftNotes(context.Background(), draftsProjectName, draftsMRIID); err != nil {
		t.Fatalf("BulkPublishDraftNotes failed: %v", err)
	}
	if seenMethod != http.MethodPost {
		t.Errorf("method = %s, want POST", seenMethod)
	}
	if want := draftTestPath("/draft_notes/bulk_publish"); seenPath != want {
		t.Errorf("path = %q, want %q", seenPath, want)
	}
	if len(rawBody) != 0 {
		t.Errorf("request body = %q, want empty", rawBody)
	}
}

func TestBulkPublishDraftNotesAPIErrors(t *testing.T) {
	for _, status := range []int{http.StatusNotFound, http.StatusInternalServerError} {
		status := status
		t.Run(http.StatusText(status), func(t *testing.T) {
			client, _ := newDraftsClient(t, func(w http.ResponseWriter, r *http.Request) {
				http.Error(w, `{"message":"nope"}`, status)
			})
			err := client.BulkPublishDraftNotes(context.Background(), draftsProjectName, draftsMRIID)
			var apiErr *APIError
			if !errors.As(err, &apiErr) {
				t.Fatalf("error = %v (%T), want *APIError", err, err)
			}
			if apiErr.StatusCode != status {
				t.Errorf("APIError.StatusCode = %d, want %d", apiErr.StatusCode, status)
			}
		})
	}
}

func TestCreateDiscussionTopLevel(t *testing.T) {
	var rawBody string
	client, _ := newDraftsClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method = %s, want POST", r.Method)
		}
		if want := draftTestPath("/discussions"); r.URL.Path != want {
			t.Errorf("path = %q, want %q", r.URL.Path, want)
		}
		b, _ := io.ReadAll(r.Body)
		rawBody = string(b)
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":"abc123","individual_note":true,"notes":[{"id":9,"body":"summary body","resolvable":true}]}`))
	})

	disc, err := client.CreateDiscussion(context.Background(), draftsProjectName, draftsMRIID, "summary body")
	if err != nil {
		t.Fatalf("CreateDiscussion failed: %v", err)
	}
	if disc.ID != "abc123" || !disc.IndividualNote {
		t.Fatalf("decoded discussion = %+v", disc)
	}
	if len(disc.Notes) != 1 || disc.Notes[0].ID != 9 || disc.Notes[0].Body != "summary body" || !disc.Notes[0].Resolvable {
		t.Fatalf("discussion notes = %+v", disc.Notes)
	}
	if !strings.Contains(rawBody, `"body"`) || !strings.Contains(rawBody, "summary body") {
		t.Errorf(`request body must contain "body":"summary body": %s`, rawBody)
	}
	if strings.Contains(rawBody, `"position"`) {
		t.Errorf(`top-level discussion must NOT send "position": %s`, rawBody)
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(rawBody), &payload); err != nil {
		t.Fatalf("request body is not valid JSON: %v", err)
	}
	if len(payload) != 1 || payload["body"] != "summary body" {
		t.Errorf("payload = %v, want exactly {body}", payload)
	}
}

func TestCreateDiscussionAPIErrors(t *testing.T) {
	for _, status := range []int{http.StatusForbidden, http.StatusInternalServerError} {
		status := status
		t.Run(http.StatusText(status), func(t *testing.T) {
			client, _ := newDraftsClient(t, func(w http.ResponseWriter, r *http.Request) {
				http.Error(w, `{"message":"denied"}`, status)
			})
			disc, err := client.CreateDiscussion(context.Background(), draftsProjectName, draftsMRIID, "x")
			if disc != nil {
				t.Errorf("discussion = %+v, want nil on error", disc)
			}
			var apiErr *APIError
			if !errors.As(err, &apiErr) {
				t.Fatalf("error = %v (%T), want *APIError", err, err)
			}
			if apiErr.StatusCode != status {
				t.Errorf("APIError.StatusCode = %d, want %d", apiErr.StatusCode, status)
			}
		})
	}
}
