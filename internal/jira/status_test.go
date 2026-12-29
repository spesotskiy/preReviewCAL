package jira

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

const testToken = "pat-secret"

const statusGETFields = "summary,status,resolution"

type fakeIssue struct {
	Summary    string
	Status     string
	Category   string
	Resolution string
}

// fakeJira is an in-memory Jira Server stub for status tests. Its configuration
// fields must be set before startFakeJira is called.
type fakeJira struct {
	t      *testing.T
	issues map[string]fakeIssue

	strictJQL  bool           // unknown keys inside key in (...) make search return 400
	searchCode int            // when non-zero, every search request fails with this status
	getFail    map[string]int // per-key GET failure status
	pageSize   int            // when > 0, search returns at most pageSize issues per response
	delay      time.Duration  // artificial latency for GET requests

	mu           sync.Mutex
	requests     int
	searches     []searchRequest
	gets         []string
	inFlight     int
	peakInFlight int
}

type fakeStats struct {
	requests int
	searches []searchRequest
	gets     []string
	peak     int
}

func (f *fakeJira) stats() fakeStats {
	f.mu.Lock()
	defer f.mu.Unlock()
	return fakeStats{
		requests: f.requests,
		searches: slices.Clone(f.searches),
		gets:     slices.Clone(f.gets),
		peak:     f.peakInFlight,
	}
}

func (f *fakeJira) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.requests++
	f.mu.Unlock()

	if r.Header.Get("Authorization") != "Bearer "+testToken {
		writeJSON(w, http.StatusUnauthorized, errBody("Unauthorized"))
		return
	}
	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/rest/api/2/search":
		f.handleSearch(w, r)
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/rest/api/2/issue/"):
		f.handleIssue(w, r)
	default:
		writeJSON(w, http.StatusNotFound, errBody("not found: "+r.URL.Path))
	}
}

func (f *fakeJira) handleSearch(w http.ResponseWriter, r *http.Request) {
	var body searchRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		f.t.Errorf("decode search body: %v", err)
		writeJSON(w, http.StatusBadRequest, errBody("bad body"))
		return
	}
	f.mu.Lock()
	f.searches = append(f.searches, body)
	f.mu.Unlock()

	if f.searchCode != 0 {
		writeJSON(w, f.searchCode, errBody("forced search failure"))
		return
	}
	var matched []string
	for _, k := range parseJQLKeys(f.t, body.JQL) {
		if _, ok := f.issues[k]; ok {
			matched = append(matched, k)
			continue
		}
		if f.strictJQL {
			writeJSON(w, http.StatusBadRequest, errBody("Error in the JQL Query: Issue does not exist: "+k))
			return
		}
	}
	start := min(body.StartAt, len(matched))
	end := len(matched)
	if f.pageSize > 0 {
		end = min(start+f.pageSize, len(matched))
	}
	page := make([]map[string]any, 0, end-start)
	for _, k := range matched[start:end] {
		page = append(page, issueJSON(k, f.issues[k]))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"startAt":    body.StartAt,
		"maxResults": body.MaxResults,
		"total":      len(matched),
		"issues":     page,
	})
}

func (f *fakeJira) handleIssue(w http.ResponseWriter, r *http.Request) {
	key := strings.TrimPrefix(r.URL.Path, "/rest/api/2/issue/")
	if got := r.URL.Query().Get("fields"); got != statusGETFields {
		f.t.Errorf("GET %s: fields = %q, want %q", key, got, statusGETFields)
	}

	f.mu.Lock()
	f.gets = append(f.gets, key)
	f.inFlight++
	f.peakInFlight = max(f.peakInFlight, f.inFlight)
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		f.inFlight--
		f.mu.Unlock()
	}()

	if f.delay > 0 {
		time.Sleep(f.delay)
	}
	if code, ok := f.getFail[key]; ok {
		writeJSON(w, code, errBody("forced issue failure"))
		return
	}
	iss, ok := f.issues[key]
	if !ok {
		writeJSON(w, http.StatusNotFound, errBody("Issue Does Not Exist"))
		return
	}
	writeJSON(w, http.StatusOK, issueJSON(key, iss))
}

func issueJSON(key string, iss fakeIssue) map[string]any {
	var resolution any
	if iss.Resolution != "" {
		resolution = map[string]any{"name": iss.Resolution}
	}
	return map[string]any{
		"key": key,
		"fields": map[string]any{
			"summary": iss.Summary,
			"status": map[string]any{
				"name":           iss.Status,
				"statusCategory": map[string]any{"key": iss.Category},
			},
			"resolution": resolution,
		},
	}
}

// parseJQLKeys extracts keys from a "key in (A,B,C)" clause produced by buildKeyJQL.
func parseJQLKeys(t *testing.T, jql string) []string {
	t.Helper()
	const prefix = "key in ("
	if !strings.HasPrefix(jql, prefix) || !strings.HasSuffix(jql, ")") {
		t.Errorf("unexpected JQL %q", jql)
		return nil
	}
	return strings.Split(jql[len(prefix):len(jql)-1], ",")
}

func errBody(msg string) map[string]any {
	return map[string]any{"errorMessages": []string{msg}}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func startFakeJira(t *testing.T, f *fakeJira) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return srv
}

func newTestClient(t *testing.T, srv *httptest.Server, token string) *Client {
	t.Helper()
	client, err := NewClient(ClientOptions{BaseURL: srv.URL, Token: token, HTTPClient: srv.Client()})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	return client
}

func TestGetIssueStatusParsesFields(t *testing.T) {
	f := &fakeJira{t: t, issues: map[string]fakeIssue{
		"NAV-10001": {Summary: "Test task", Status: "Closed", Category: "done", Resolution: "Done"},
		"NAV-45678": {Summary: "Credit check", Status: "In Progress", Category: "indeterminate"},
	}}
	srv := startFakeJira(t, f)
	client := newTestClient(t, srv, testToken)

	closed, err := client.GetIssueStatus(context.Background(), "nav-10001")
	if err != nil {
		t.Fatalf("GetIssueStatus: %v", err)
	}
	wantClosed := IssueStatus{Key: "NAV-10001", Summary: "Test task", Status: "Closed", StatusCategory: "done", Resolution: "Done", Found: true}
	if closed != wantClosed {
		t.Fatalf("closed issue = %+v, want %+v", closed, wantClosed)
	}

	open, err := client.GetIssueStatus(context.Background(), "NAV-45678")
	if err != nil {
		t.Fatalf("GetIssueStatus: %v", err)
	}
	wantOpen := IssueStatus{Key: "NAV-45678", Summary: "Credit check", Status: "In Progress", StatusCategory: "indeterminate", Found: true}
	if open != wantOpen {
		t.Fatalf("open issue with null resolution = %+v, want %+v", open, wantOpen)
	}

	if gets := f.stats().gets; !reflect.DeepEqual(gets, []string{"NAV-10001", "NAV-45678"}) {
		t.Fatalf("GET paths = %v", gets)
	}
}

func TestGetIssueStatusNotFoundIsNotAnError(t *testing.T) {
	f := &fakeJira{t: t, issues: map[string]fakeIssue{}}
	srv := startFakeJira(t, f)
	client := newTestClient(t, srv, testToken)

	st, err := client.GetIssueStatus(context.Background(), "nav-99999")
	if err != nil {
		t.Fatalf("404 must not be an error, got %v", err)
	}
	if want := (IssueStatus{Key: "NAV-99999", Found: false}); st != want {
		t.Fatalf("got %+v, want %+v", st, want)
	}
}

func TestGetIssueStatusReturnsAPIErrorForFailures(t *testing.T) {
	cases := []struct {
		name    string
		token   string
		getFail map[string]int
		code    int
	}{
		{name: "unauthorized", token: "wrong-token", code: http.StatusUnauthorized},
		{name: "forbidden", token: testToken, getFail: map[string]int{"NAV-1": http.StatusForbidden}, code: http.StatusForbidden},
		{name: "server error", token: testToken, getFail: map[string]int{"NAV-1": http.StatusInternalServerError}, code: http.StatusInternalServerError},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeJira{t: t, issues: map[string]fakeIssue{"NAV-1": {Summary: "s", Status: "To Do", Category: "new"}}, getFail: tc.getFail}
			srv := startFakeJira(t, f)
			client := newTestClient(t, srv, tc.token)

			_, err := client.GetIssueStatus(context.Background(), "NAV-1")
			var apiErr *APIError
			if !errors.As(err, &apiErr) || apiErr.StatusCode != tc.code {
				t.Fatalf("expected *APIError with HTTP %d, got %v", tc.code, err)
			}
		})
	}
}

func TestGetIssueStatusesBatchesSearchRequests(t *testing.T) {
	const total = 120
	const missingFrom = 116
	issues := map[string]fakeIssue{}
	keys := make([]string, 0, total)
	for i := 1; i <= total; i++ {
		key := fmt.Sprintf("NAV-%d", i)
		keys = append(keys, key)
		if i >= missingFrom {
			continue
		}
		summary := "Summary " + key
		switch i % 3 {
		case 0:
			issues[key] = fakeIssue{Summary: summary, Status: "Closed", Category: "done", Resolution: "Done"}
		case 1:
			issues[key] = fakeIssue{Summary: summary, Status: "In Progress", Category: "indeterminate"}
		default:
			issues[key] = fakeIssue{Summary: summary, Status: "To Do", Category: "new"}
		}
	}
	f := &fakeJira{t: t, issues: issues}
	srv := startFakeJira(t, f)
	client := newTestClient(t, srv, testToken)

	got, err := client.GetIssueStatuses(context.Background(), keys)
	if err != nil {
		t.Fatalf("GetIssueStatuses: %v", err)
	}
	if len(got) != total {
		t.Fatalf("map has %d entries, want %d", len(got), total)
	}

	stats := f.stats()
	wantBatchSizes := []int{50, 50, 20}
	if len(stats.searches) != len(wantBatchSizes) {
		t.Fatalf("search requests = %d, want %d", len(stats.searches), len(wantBatchSizes))
	}
	for i, body := range stats.searches {
		if n := strings.Count(body.JQL, ",") + 1; n != wantBatchSizes[i] {
			t.Fatalf("batch %d has %d keys, want %d", i, n, wantBatchSizes[i])
		}
	}
	if len(stats.gets) != 0 {
		t.Fatalf("successful batch search must not issue per-key GET, got %v", stats.gets)
	}

	if want := (IssueStatus{Key: "NAV-1", Summary: "Summary NAV-1", Status: "In Progress", StatusCategory: "indeterminate", Found: true}); got["NAV-1"] != want {
		t.Fatalf("NAV-1 = %+v, want %+v", got["NAV-1"], want)
	}
	if want := (IssueStatus{Key: "NAV-3", Summary: "Summary NAV-3", Status: "Closed", StatusCategory: "done", Resolution: "Done", Found: true}); got["NAV-3"] != want {
		t.Fatalf("NAV-3 = %+v, want %+v", got["NAV-3"], want)
	}
	if want := (IssueStatus{Key: "NAV-2", Summary: "Summary NAV-2", Status: "To Do", StatusCategory: "new", Found: true}); got["NAV-2"] != want {
		t.Fatalf("NAV-2 = %+v, want %+v", got["NAV-2"], want)
	}
	for i := missingFrom; i <= total; i++ {
		key := fmt.Sprintf("NAV-%d", i)
		if want := (IssueStatus{Key: key, Found: false}); got[key] != want {
			t.Fatalf("%s = %+v, want not found", key, got[key])
		}
	}
}

func TestGetIssueStatusesSearchRequestShapeAndNormalization(t *testing.T) {
	f := &fakeJira{t: t, issues: map[string]fakeIssue{
		"NAV-1": {Summary: "one", Status: "To Do", Category: "new"},
		"NAV-2": {Summary: "two", Status: "Done", Category: "done", Resolution: "Fixed"},
	}}
	srv := startFakeJira(t, f)
	client := newTestClient(t, srv, testToken)

	got, err := client.GetIssueStatuses(context.Background(), []string{"nav-2", " NAV-1 ", "NAV-2", "", "   ", "nav-1"})
	if err != nil {
		t.Fatalf("GetIssueStatuses: %v", err)
	}
	if len(got) != 2 || !got["NAV-1"].Found || !got["NAV-2"].Found {
		t.Fatalf("unexpected map: %+v", got)
	}

	stats := f.stats()
	if len(stats.searches) != 1 {
		t.Fatalf("search requests = %d, want 1", len(stats.searches))
	}
	body := stats.searches[0]
	if body.JQL != "key in (NAV-1,NAV-2)" {
		t.Fatalf("JQL = %q", body.JQL)
	}
	if !reflect.DeepEqual(body.Fields, []string{"summary", "status", "resolution"}) {
		t.Fatalf("fields = %v", body.Fields)
	}
	if body.MaxResults != 100 || body.StartAt != 0 || body.ValidateQuery {
		t.Fatalf("unexpected paging/validation in body: %+v", body)
	}
}

func TestGetIssueStatusesEmptyInputMakesNoRequests(t *testing.T) {
	cases := map[string][]string{
		"nil":    nil,
		"blank":  {""},
		"spaces": {"  ", "\t", ""},
	}
	for name, keys := range cases {
		t.Run(name, func(t *testing.T) {
			f := &fakeJira{t: t, issues: map[string]fakeIssue{}}
			srv := startFakeJira(t, f)
			client := newTestClient(t, srv, testToken)

			got, err := client.GetIssueStatuses(context.Background(), keys)
			if err != nil {
				t.Fatalf("GetIssueStatuses: %v", err)
			}
			if got == nil || len(got) != 0 {
				t.Fatalf("want empty non-nil map, got %#v", got)
			}
			if n := f.stats().requests; n != 0 {
				t.Fatalf("expected no HTTP requests, got %d", n)
			}
		})
	}
}

func TestGetIssueStatusesFollowsSearchPagination(t *testing.T) {
	issues := map[string]fakeIssue{}
	keys := []string{"NAV-1", "NAV-2", "NAV-3", "NAV-4", "NAV-5"}
	for _, k := range keys {
		issues[k] = fakeIssue{Summary: "s", Status: "To Do", Category: "new"}
	}
	f := &fakeJira{t: t, issues: issues, pageSize: 2}
	srv := startFakeJira(t, f)
	client := newTestClient(t, srv, testToken)

	got, err := client.GetIssueStatuses(context.Background(), keys)
	if err != nil {
		t.Fatalf("GetIssueStatuses: %v", err)
	}
	for _, k := range keys {
		if !got[k].Found {
			t.Fatalf("%s not found after pagination: %+v", k, got[k])
		}
	}
	stats := f.stats()
	var starts []int
	for _, s := range stats.searches {
		starts = append(starts, s.StartAt)
	}
	if want := []int{0, 2, 4}; !reflect.DeepEqual(starts, want) {
		t.Fatalf("search startAt sequence = %v, want %v", starts, want)
	}
}

func TestGetIssueStatusesFallsBackToPerKeyOn400(t *testing.T) {
	f := &fakeJira{t: t, strictJQL: true, issues: map[string]fakeIssue{
		"NAV-1": {Summary: "one", Status: "Closed", Category: "done", Resolution: "Done"},
		"NAV-2": {Summary: "two", Status: "In Progress", Category: "indeterminate"},
	}}
	srv := startFakeJira(t, f)
	client := newTestClient(t, srv, testToken)

	got, err := client.GetIssueStatuses(context.Background(), []string{"NAV-1", "NAV-2", "NAV-99999"})
	if err != nil {
		t.Fatalf("strict search 400 must fall back without error, got %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("map has %d entries, want 3", len(got))
	}
	if want := (IssueStatus{Key: "NAV-1", Summary: "one", Status: "Closed", StatusCategory: "done", Resolution: "Done", Found: true}); got["NAV-1"] != want {
		t.Fatalf("NAV-1 = %+v, want %+v", got["NAV-1"], want)
	}
	if !got["NAV-2"].Found || got["NAV-2"].Status != "In Progress" {
		t.Fatalf("NAV-2 = %+v", got["NAV-2"])
	}
	if want := (IssueStatus{Key: "NAV-99999", Found: false}); got["NAV-99999"] != want {
		t.Fatalf("NAV-99999 = %+v, want %+v", got["NAV-99999"], want)
	}

	stats := f.stats()
	if len(stats.searches) != 1 {
		t.Fatalf("expected one rejected search attempt, got %d", len(stats.searches))
	}
	gets := slices.Clone(stats.gets)
	slices.Sort(gets)
	if want := []string{"NAV-1", "NAV-2", "NAV-99999"}; !reflect.DeepEqual(gets, want) {
		t.Fatalf("fallback GET paths = %v, want %v", gets, want)
	}
}

func TestGetIssueStatusesFallsBackOn404And405(t *testing.T) {
	for _, code := range []int{http.StatusNotFound, http.StatusMethodNotAllowed} {
		t.Run(fmt.Sprintf("HTTP %d", code), func(t *testing.T) {
			f := &fakeJira{t: t, searchCode: code, issues: map[string]fakeIssue{
				"NAV-1": {Summary: "one", Status: "In Progress", Category: "indeterminate"},
				"NAV-2": {Summary: "two", Status: "To Do", Category: "new"},
			}}
			srv := startFakeJira(t, f)
			client := newTestClient(t, srv, testToken)

			got, err := client.GetIssueStatuses(context.Background(), []string{"NAV-2", "NAV-1"})
			if err != nil {
				t.Fatalf("HTTP %d from search must fall back, got %v", code, err)
			}
			if !got["NAV-1"].Found || got["NAV-1"].Status != "In Progress" || !got["NAV-2"].Found || got["NAV-2"].Status != "To Do" {
				t.Fatalf("unexpected fallback result: %+v", got)
			}
			if n := len(f.stats().gets); n != 2 {
				t.Fatalf("fallback GET count = %d, want 2", n)
			}
		})
	}
}

func TestGetIssueStatusesDoesNotFallBackOnAuthOrServerErrors(t *testing.T) {
	cases := []struct {
		name      string
		token     string
		searchErr int
		code      int
	}{
		{name: "401 bad token", token: "wrong-token", code: http.StatusUnauthorized},
		{name: "401 from search", token: testToken, searchErr: http.StatusUnauthorized, code: http.StatusUnauthorized},
		{name: "403 from search", token: testToken, searchErr: http.StatusForbidden, code: http.StatusForbidden},
		{name: "500 from search", token: testToken, searchErr: http.StatusInternalServerError, code: http.StatusInternalServerError},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeJira{t: t, searchCode: tc.searchErr, issues: map[string]fakeIssue{
				"NAV-1": {Summary: "one", Status: "To Do", Category: "new"},
			}}
			srv := startFakeJira(t, f)
			client := newTestClient(t, srv, tc.token)

			got, err := client.GetIssueStatuses(context.Background(), []string{"NAV-1"})
			var apiErr *APIError
			if !errors.As(err, &apiErr) || apiErr.StatusCode != tc.code {
				t.Fatalf("expected *APIError with HTTP %d, got %v", tc.code, err)
			}
			if got != nil {
				t.Fatalf("expected nil result on error, got %+v", got)
			}
			if n := len(f.stats().gets); n != 0 {
				t.Fatalf("error must not trigger per-key fallback, got %d GET requests", n)
			}
		})
	}
}

func TestGetIssueStatusesFallbackStopsOnAuthError(t *testing.T) {
	f := &fakeJira{t: t, searchCode: http.StatusBadRequest, getFail: map[string]int{"NAV-2": http.StatusUnauthorized}, issues: map[string]fakeIssue{
		"NAV-1": {Summary: "one", Status: "To Do", Category: "new"},
		"NAV-2": {Summary: "two", Status: "To Do", Category: "new"},
		"NAV-3": {Summary: "three", Status: "To Do", Category: "new"},
	}}
	srv := startFakeJira(t, f)
	client := newTestClient(t, srv, testToken)

	_, err := client.GetIssueStatuses(context.Background(), []string{"NAV-1", "NAV-2", "NAV-3"})
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected *APIError 401 from fallback, got %v", err)
	}
}

func TestGetIssueStatusesFallbackRunsWithBoundedConcurrency(t *testing.T) {
	issues := map[string]fakeIssue{}
	var keys []string
	for i := 1; i <= 12; i++ {
		key := fmt.Sprintf("NAV-%d", i)
		keys = append(keys, key)
		issues[key] = fakeIssue{Summary: "s", Status: "To Do", Category: "new"}
	}
	f := &fakeJira{t: t, searchCode: http.StatusBadRequest, delay: 30 * time.Millisecond, issues: issues}
	srv := startFakeJira(t, f)
	client := newTestClient(t, srv, testToken)

	got, err := client.GetIssueStatuses(context.Background(), keys)
	if err != nil {
		t.Fatalf("GetIssueStatuses: %v", err)
	}
	for _, k := range keys {
		if !got[k].Found {
			t.Fatalf("%s not found: %+v", k, got[k])
		}
	}
	stats := f.stats()
	if len(stats.gets) != len(keys) {
		t.Fatalf("GET count = %d, want %d", len(stats.gets), len(keys))
	}
	if stats.peak > statusFallbackWorkers {
		t.Fatalf("peak concurrency = %d, want <= %d", stats.peak, statusFallbackWorkers)
	}
	if stats.peak < 2 {
		t.Fatalf("peak concurrency = %d, fallback should run in parallel", stats.peak)
	}
}

func TestGetIssueStatusesHonorsCanceledContext(t *testing.T) {
	f := &fakeJira{t: t, issues: map[string]fakeIssue{"NAV-1": {Summary: "s", Status: "To Do", Category: "new"}}}
	srv := startFakeJira(t, f)
	client := newTestClient(t, srv, testToken)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := client.GetIssueStatuses(ctx, []string{"NAV-1"})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
}

func TestBuildKeyJQLEscapesUnsafeKeys(t *testing.T) {
	got := buildKeyJQL([]string{"NAV-1", `A"B\C`, "X) OR (Y=1"})
	want := `key in (NAV-1,"A\"B\\C","X) OR (Y=1")`
	if got != want {
		t.Fatalf("buildKeyJQL = %s, want %s", got, want)
	}
}

func TestExtractIssueKeysDefaultPattern(t *testing.T) {
	cases := []struct {
		name string
		text string
		want []string
	}{
		{"plain key", "NAV-12345", []string{"NAV-12345"}},
		{"lowercase key is upper-cased", "nav-42", []string{"NAV-42"}},
		{"multiple keys keep first-seen order and dedupe", "fix NAV-1 and NAV-2, again NAV-1, then nav-2", []string{"NAV-1", "NAV-2"}},
		{"longer project prefix with digit", "ERP-42 then PROJ2-99", []string{"ERP-42", "PROJ2-99"}},
		{"bracketed key", "[NAV-100] fix totals", []string{"NAV-100"}},
		{"merge commit message", "Merge branch 'feature/NAV-200' into TEST", []string{"NAV-200"}},
		{"no keys", "Refactor the parser", nil},
		{"empty text", "", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assertIssueKeys(t, ExtractIssueKeys(tc.text, nil), tc.want)
		})
	}
}

func TestExtractIssueKeysSkipsTechnicalIdentifiers(t *testing.T) {
	technical := []string{
		"UTF-8", "UTF-16", "SHA-256", "CP-866", "CP-1251", "WIN-1251",
		"ISO-8601", "RFC-3339", "TLS-1", "HTTP-2", "HTTPS-2", "MD-5", "SSL-3",
		"AES-256", "RSA-2048", "SQL-92", "NAV10-1", "CU-1",
	}
	for _, id := range technical {
		t.Run(id, func(t *testing.T) {
			assertIssueKeys(t, ExtractIssueKeys("encoded as "+id, nil), nil)
		})
	}

	mixed := "fix NAV-7 (encoded UTF-8, digest SHA-256, TLS-1.2)"
	assertIssueKeys(t, ExtractIssueKeys(mixed, nil), []string{"NAV-7"})
}

func TestExtractIssueKeysCustomPattern(t *testing.T) {
	t.Run("word-bounded pattern ignores other projects", func(t *testing.T) {
		re := regexp.MustCompile(`\bNAV-\d+\b`)
		assertIssueKeys(t, ExtractIssueKeys("ERP-123 NAV-45 nav-46", re), []string{"NAV-45"})
	})

	t.Run("capturing group selects the key", func(t *testing.T) {
		re := regexp.MustCompile(`task:(\w+-\d+)`)
		text := "task:nav-42 and task:NAV-42 plus task:ERP-7 and bare NAV-9"
		assertIssueKeys(t, ExtractIssueKeys(text, re), []string{"NAV-42", "ERP-7"})
	})

	t.Run("without group the whole match is used", func(t *testing.T) {
		re := regexp.MustCompile(`ERP-\d+`)
		assertIssueKeys(t, ExtractIssueKeys("ERP-1 ERP-1 ERP-2", re), []string{"ERP-1", "ERP-2"})
	})

	t.Run("custom pattern has no denylist", func(t *testing.T) {
		re := regexp.MustCompile(`UTF-\d+`)
		assertIssueKeys(t, ExtractIssueKeys("UTF-8", re), []string{"UTF-8"})
	})

	t.Run("no match yields empty result", func(t *testing.T) {
		re := regexp.MustCompile(`NOPE-\d+`)
		assertIssueKeys(t, ExtractIssueKeys("NAV-1", re), nil)
	})
}

// assertIssueKeys compares extracted keys with want. An empty want requires a
// non-nil empty slice.
func assertIssueKeys(t *testing.T, got, want []string) {
	t.Helper()
	if len(want) == 0 {
		if got == nil || len(got) != 0 {
			t.Fatalf("got %#v, want empty slice", got)
		}
		return
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
}
