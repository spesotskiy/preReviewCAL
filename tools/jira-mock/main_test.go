package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const mockTestToken = "lab-token"

const mockIssuesFile = `{
  "nav-1": "Legacy summary",
  "NAV-10001": {"summary": "Closed task", "status": "Closed", "resolution": "Done"},
  "NAV-20400": {"summary": "Cancelled task", "status": "Cancelled", "resolution": "Won't Do"},
  "NAV-30000": {"summary": "No status given"}
}`

// issueBody mirrors the Jira issue JSON fields checked by these tests.
type issueBody struct {
	Key    string `json:"key"`
	Fields struct {
		Summary string `json:"summary"`
		Status  struct {
			Name           string `json:"name"`
			StatusCategory struct {
				Key string `json:"key"`
			} `json:"statusCategory"`
		} `json:"status"`
		Resolution *struct {
			Name string `json:"name"`
		} `json:"resolution"`
	} `json:"fields"`
}

func writeIssuesFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "issues.json")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func doRequest(t *testing.T, h http.Handler, method, target, token, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func decodeIssue(t *testing.T, rec *httptest.ResponseRecorder) issueBody {
	t.Helper()
	var body issueBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode issue body %q: %v", rec.Body.String(), err)
	}
	return body
}

func TestLoadIssuesFileAcceptsBothFormats(t *testing.T) {
	store := newIssueStore(writeIssuesFile(t, mockIssuesFile))

	cases := map[string]issueRecord{
		"NAV-1":     {Summary: "Legacy summary", Status: "In Progress"},
		"NAV-10001": {Summary: "Closed task", Status: "Closed", Resolution: "Done"},
		"NAV-20400": {Summary: "Cancelled task", Status: "Cancelled", Resolution: "Won't Do"},
		"NAV-30000": {Summary: "No status given", Status: "In Progress"},
	}
	for key, want := range cases {
		got, ok := store.get(key)
		if !ok {
			t.Fatalf("%s missing after load", key)
		}
		if got != want {
			t.Fatalf("%s = %+v, want %+v", key, got, want)
		}
	}
	if _, ok := store.get("NAV-45678"); ok {
		t.Fatal("issues file must replace built-in defaults")
	}
}

func TestExampleIssuesFileLoads(t *testing.T) {
	store := newIssueStore("issues.example.json")
	if got, _ := store.get("NAV-20400"); got != (issueRecord{Summary: "Оптимизация расчёта остатков по складам", Status: "Cancelled", Resolution: "Won't Do"}) {
		t.Fatalf("issues.example.json NAV-20400 = %+v", got)
	}
	if got, _ := store.get("NAV-45678"); got.Status != "In Progress" || got.Resolution != "" {
		t.Fatalf("issues.example.json NAV-45678 = %+v", got)
	}
	if got, _ := store.get("NAV-10001"); got.Status != "Closed" || got.Resolution != "Done" {
		t.Fatalf("issues.example.json NAV-10001 = %+v", got)
	}
}

func TestLoadIssuesFileInvalidKeepsDefaults(t *testing.T) {
	store := newIssueStore(writeIssuesFile(t, `{"NAV-1": 42}`))
	if _, ok := store.get("NAV-45678"); !ok {
		t.Fatal("invalid issues file must leave built-in defaults in place")
	}
	if _, ok := store.get("NAV-1"); ok {
		t.Fatal("invalid issues file must not partially load entries")
	}
}

func TestIssueEndpointReturnsStatusFields(t *testing.T) {
	store := newIssueStore(writeIssuesFile(t, mockIssuesFile))
	h := newHandler(store, mockTestToken)

	for _, path := range []string{"/rest/api/2/issue/NAV-10001", "/rest/api/3/issue/nav-10001"} {
		rec := doRequest(t, h, http.MethodGet, path, mockTestToken, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s: status %d, body %s", path, rec.Code, rec.Body.String())
		}
		body := decodeIssue(t, rec)
		if body.Key != "NAV-10001" || body.Fields.Summary != "Closed task" {
			t.Fatalf("GET %s: unexpected identity %+v", path, body)
		}
		if body.Fields.Status.Name != "Closed" || body.Fields.Status.StatusCategory.Key != "done" {
			t.Fatalf("GET %s: unexpected status %+v", path, body.Fields.Status)
		}
		if body.Fields.Resolution == nil || body.Fields.Resolution.Name != "Done" {
			t.Fatalf("GET %s: unexpected resolution %+v", path, body.Fields.Resolution)
		}
	}

	rec := doRequest(t, h, http.MethodGet, "/rest/api/2/issue/NAV-30000", mockTestToken, "")
	body := decodeIssue(t, rec)
	if body.Fields.Status.Name != "In Progress" || body.Fields.Status.StatusCategory.Key != "indeterminate" {
		t.Fatalf("object without status must default to In Progress, got %+v", body.Fields.Status)
	}
	if !strings.Contains(rec.Body.String(), `"resolution":null`) {
		t.Fatalf("empty resolution must be JSON null, body %s", rec.Body.String())
	}
}

func TestIssueEndpointStatusCodes(t *testing.T) {
	store := newIssueStore(writeIssuesFile(t, mockIssuesFile))
	h := newHandler(store, mockTestToken)

	if rec := doRequest(t, h, http.MethodGet, "/rest/api/2/issue/NAV-99999", mockTestToken, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown issue: status %d, want 404", rec.Code)
	}
	if rec := doRequest(t, h, http.MethodGet, "/rest/api/2/issue/NAV-10001", "wrong-token", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong token: status %d, want 401", rec.Code)
	}
	if rec := doRequest(t, h, http.MethodGet, "/rest/api/2/issue/NAV-10001", "", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("missing token: status %d, want 401", rec.Code)
	}
	if rec := doRequest(t, h, http.MethodPost, "/rest/api/2/issue/NAV-10001", mockTestToken, ""); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST issue: status %d, want 405", rec.Code)
	}

	open := newHandler(store, "")
	if rec := doRequest(t, open, http.MethodGet, "/rest/api/2/issue/NAV-10001", "", ""); rec.Code != http.StatusOK {
		t.Fatalf("empty token disables auth: status %d, want 200", rec.Code)
	}
}

func TestSearchEndpointBatchLookup(t *testing.T) {
	store := newIssueStore(writeIssuesFile(t, mockIssuesFile))
	h := newHandler(store, mockTestToken)

	const jql = "key in (NAV-10001,NAV-30000,NAV-99999)"
	body := `{"jql":"` + jql + `","fields":["summary","status","resolution"],"maxResults":100,"startAt":0,"validateQuery":false}`
	for _, path := range []string{"/rest/api/2/search", "/rest/api/3/search"} {
		rec := doRequest(t, h, http.MethodPost, path, mockTestToken, body)
		if rec.Code != http.StatusOK {
			t.Fatalf("POST %s: status %d, body %s", path, rec.Code, rec.Body.String())
		}
		var resp struct {
			StartAt    int         `json:"startAt"`
			MaxResults int         `json:"maxResults"`
			Total      int         `json:"total"`
			Issues     []issueBody `json:"issues"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode search response: %v", err)
		}
		if resp.StartAt != 0 || resp.MaxResults != 100 || resp.Total != 2 || len(resp.Issues) != 2 {
			t.Fatalf("POST %s: unexpected envelope %+v", path, resp)
		}
		if resp.Issues[0].Key != "NAV-10001" || resp.Issues[1].Key != "NAV-30000" {
			t.Fatalf("POST %s: unexpected issue order %q, %q", path, resp.Issues[0].Key, resp.Issues[1].Key)
		}
		closed := resp.Issues[0].Fields
		if closed.Status.Name != "Closed" || closed.Status.StatusCategory.Key != "done" || closed.Resolution == nil || closed.Resolution.Name != "Done" {
			t.Fatalf("POST %s: unexpected closed issue fields %+v", path, closed)
		}
		open := resp.Issues[1].Fields
		if open.Status.Name != "In Progress" || open.Status.StatusCategory.Key != "indeterminate" || open.Resolution != nil {
			t.Fatalf("POST %s: unexpected open issue fields %+v", path, open)
		}
	}
}

func TestSearchEndpointValidateQueryModes(t *testing.T) {
	store := newIssueStore(writeIssuesFile(t, mockIssuesFile))
	h := newHandler(store, mockTestToken)

	const jql = `"jql":"key in (NAV-10001,NAV-99999)"`
	lenient := map[string]string{
		"absent": `{` + jql + `}`,
		"false":  `{` + jql + `,"validateQuery":false}`,
		"none":   `{` + jql + `,"validateQuery":"none"}`,
	}
	for name, body := range lenient {
		rec := doRequest(t, h, http.MethodPost, "/rest/api/2/search", mockTestToken, body)
		if rec.Code != http.StatusOK {
			t.Fatalf("validateQuery %s: status %d, want 200", name, rec.Code)
		}
		var resp struct {
			Total  int         `json:"total"`
			Issues []issueBody `json:"issues"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		if resp.Total != 1 || len(resp.Issues) != 1 || resp.Issues[0].Key != "NAV-10001" {
			t.Fatalf("validateQuery %s: unexpected result %+v", name, resp)
		}
	}

	strict := `{` + jql + `,"validateQuery":true}`
	rec := doRequest(t, h, http.MethodPost, "/rest/api/2/search", mockTestToken, strict)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "NAV-99999") {
		t.Fatalf("validateQuery true with unknown key: status %d body %s, want 400 naming NAV-99999", rec.Code, rec.Body.String())
	}
}

func TestSearchEndpointPaginationAndErrors(t *testing.T) {
	store := newIssueStore(writeIssuesFile(t, mockIssuesFile))
	h := newHandler(store, mockTestToken)

	rec := doRequest(t, h, http.MethodPost, "/rest/api/2/search", mockTestToken,
		`{"jql":"key in (NAV-10001,NAV-30000)","startAt":1,"maxResults":1}`)
	var resp struct {
		StartAt int         `json:"startAt"`
		Total   int         `json:"total"`
		Issues  []issueBody `json:"issues"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusOK || resp.StartAt != 1 || resp.Total != 2 || len(resp.Issues) != 1 || resp.Issues[0].Key != "NAV-30000" {
		t.Fatalf("second page: status %d, resp %+v", rec.Code, resp)
	}

	if rec := doRequest(t, h, http.MethodPost, "/rest/api/2/search", mockTestToken, `{"jql":"project = NAV"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("unsupported JQL: status %d, want 400", rec.Code)
	}
	if rec := doRequest(t, h, http.MethodPost, "/rest/api/2/search", mockTestToken, `{"jql":"key in ()"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("empty key list: status %d, want 400", rec.Code)
	}
	if rec := doRequest(t, h, http.MethodPost, "/rest/api/2/search", mockTestToken, `not json`); rec.Code != http.StatusBadRequest {
		t.Fatalf("malformed body: status %d, want 400", rec.Code)
	}
	if rec := doRequest(t, h, http.MethodPost, "/rest/api/2/search", "wrong-token", `{"jql":"key in (NAV-1)"}`); rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong token: status %d, want 401", rec.Code)
	}
	if rec := doRequest(t, h, http.MethodGet, "/rest/api/2/search", mockTestToken, ""); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET search: status %d, want 405", rec.Code)
	}
}

func TestPutMockIssueSupportsStatusAndResolution(t *testing.T) {
	store := newIssueStore("")
	h := newHandler(store, mockTestToken)

	rec := doRequest(t, h, http.MethodPut, "/mock/issues/nav-20400", "",
		`{"summary":"Optimization","status":"Closed","resolution":"Done"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT with status: %d %s", rec.Code, rec.Body.String())
	}
	var put map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &put); err != nil {
		t.Fatal(err)
	}
	if want := map[string]string{"key": "NAV-20400", "summary": "Optimization", "status": "Closed", "resolution": "Done"}; !reflect.DeepEqual(put, want) {
		t.Fatalf("PUT response = %v, want %v", put, want)
	}

	got := decodeIssue(t, doRequest(t, h, http.MethodGet, "/rest/api/2/issue/NAV-20400", mockTestToken, ""))
	if got.Fields.Status.Name != "Closed" || got.Fields.Status.StatusCategory.Key != "done" || got.Fields.Resolution == nil || got.Fields.Resolution.Name != "Done" {
		t.Fatalf("GET after PUT: %+v", got.Fields)
	}

	// Summary-only update keeps the existing status and resolution (legacy body).
	if rec := doRequest(t, h, http.MethodPut, "/mock/issues/NAV-20400", "", `{"summary":"Renamed"}`); rec.Code != http.StatusOK {
		t.Fatalf("legacy PUT: %d", rec.Code)
	}
	got = decodeIssue(t, doRequest(t, h, http.MethodGet, "/rest/api/2/issue/NAV-20400", mockTestToken, ""))
	if got.Fields.Summary != "Renamed" || got.Fields.Status.Name != "Closed" || got.Fields.Resolution == nil || got.Fields.Resolution.Name != "Done" {
		t.Fatalf("legacy PUT must keep status, got %+v", got.Fields)
	}

	// Explicit empty resolution clears it, and the issue reopens.
	if rec := doRequest(t, h, http.MethodPut, "/mock/issues/NAV-20400", "", `{"status":"In Progress","resolution":""}`); rec.Code != http.StatusOK {
		t.Fatalf("reopen PUT: %d", rec.Code)
	}
	reopened := doRequest(t, h, http.MethodGet, "/rest/api/2/issue/NAV-20400", mockTestToken, "")
	if !strings.Contains(reopened.Body.String(), `"resolution":null`) || decodeIssue(t, reopened).Fields.Status.Name != "In Progress" {
		t.Fatalf("reopened issue must have null resolution and In Progress, body %s", reopened.Body.String())
	}

	snapshot := doRequest(t, h, http.MethodGet, "/mock/issues", "", "")
	var all map[string]issueRecord
	if err := json.Unmarshal(snapshot.Body.Bytes(), &all); err != nil {
		t.Fatal(err)
	}
	if all["NAV-20400"] != (issueRecord{Summary: "Renamed", Status: "In Progress"}) {
		t.Fatalf("snapshot entry = %+v", all["NAV-20400"])
	}
}

func TestPutMockIssueRejectsInvalidBodies(t *testing.T) {
	store := newIssueStore("")
	h := newHandler(store, mockTestToken)
	before, ok := store.get("NAV-10001")
	if !ok {
		t.Fatal("NAV-10001 must exist in built-in defaults")
	}

	cases := []struct {
		name   string
		method string
		path   string
		body   string
	}{
		{name: "empty summary", method: http.MethodPut, path: "/mock/issues/NAV-10001", body: `{"summary":"   "}`},
		{name: "empty status", method: http.MethodPut, path: "/mock/issues/NAV-10001", body: `{"status":"  "}`},
		{name: "new issue without summary", method: http.MethodPut, path: "/mock/issues/NAV-77777", body: `{"status":"Closed"}`},
		{name: "malformed json", method: http.MethodPut, path: "/mock/issues/NAV-10001", body: `{"summary":`},
		{name: "wrong method", method: http.MethodPost, path: "/mock/issues/NAV-10001", body: `{"summary":"x"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if rec := doRequest(t, h, tc.method, tc.path, "", tc.body); rec.Code != http.StatusBadRequest {
				t.Fatalf("status %d, want 400", rec.Code)
			}
		})
	}
	if _, ok := store.get("NAV-77777"); ok {
		t.Fatal("rejected PUT must not create an issue")
	}
	if after, _ := store.get("NAV-10001"); after != before {
		t.Fatalf("rejected PUT modified NAV-10001: before %+v, after %+v", before, after)
	}
}
