// Command jira-mock is a lightweight mock Jira Server / Data Center REST API
// for local testing of PreReviewCAL's gitlab-mr title resolution and branch audits.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"
)

// defaultStatus is used for issues that do not specify a status.
const defaultStatus = "In Progress"

// defaultMaxResults matches the Jira search default when maxResults is omitted.
const defaultMaxResults = 50

// issueRecord is the state of one mock issue. Its JSON form matches the
// extended issues.json entry format.
type issueRecord struct {
	Summary    string `json:"summary"`
	Status     string `json:"status"`
	Resolution string `json:"resolution"`
}

// normalizeRecord trims fields and applies the default status.
func normalizeRecord(rec issueRecord) issueRecord {
	rec.Summary = strings.TrimSpace(rec.Summary)
	rec.Status = strings.TrimSpace(rec.Status)
	rec.Resolution = strings.TrimSpace(rec.Resolution)
	if rec.Status == "" {
		rec.Status = defaultStatus
	}
	return rec
}

// parseIssueEntry accepts either a plain summary string (legacy format, status
// defaults to "In Progress") or an object with summary, status and resolution.
func parseIssueEntry(raw json.RawMessage) (issueRecord, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) > 0 && trimmed[0] == '"' {
		var summary string
		if err := json.Unmarshal(trimmed, &summary); err != nil {
			return issueRecord{}, err
		}
		return normalizeRecord(issueRecord{Summary: summary}), nil
	}
	var rec issueRecord
	if err := json.Unmarshal(trimmed, &rec); err != nil {
		return issueRecord{}, err
	}
	return normalizeRecord(rec), nil
}

type issueStore struct {
	mu       sync.RWMutex
	filePath string
	modTime  time.Time
	issues   map[string]issueRecord
}

func normalizeKey(key string) string {
	return strings.ToUpper(strings.TrimSpace(key))
}

func newIssueStore(filePath string) *issueStore {
	s := &issueStore{
		filePath: filePath,
		issues: map[string]issueRecord{
			"NAV-45678": normalizeRecord(issueRecord{Summary: "Проверка кредитного лимита при проведении заказа"}),
			"NAV-10001": normalizeRecord(issueRecord{Summary: "Тестовая задача для отладки PreReviewCAL MR"}),
		},
	}
	if filePath != "" {
		if err := s.reloadIfChanged(); err != nil {
			log.Printf("warning: could not load %s (%v); using built-in defaults", filePath, err)
		}
	}
	return s
}

func (s *issueStore) reloadIfChanged() error {
	info, err := os.Stat(s.filePath)
	if err != nil {
		return err
	}
	s.mu.RLock()
	same := !info.ModTime().After(s.modTime)
	s.mu.RUnlock()
	if same {
		return nil
	}
	data, err := os.ReadFile(s.filePath)
	if err != nil {
		return err
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(data, &m); err != nil {
		return err
	}
	normalized := make(map[string]issueRecord, len(m))
	for k, v := range m {
		rec, err := parseIssueEntry(v)
		if err != nil {
			return fmt.Errorf("issue %s: %w", k, err)
		}
		normalized[normalizeKey(k)] = rec
	}
	s.mu.Lock()
	s.issues = normalized
	s.modTime = info.ModTime()
	s.mu.Unlock()
	return nil
}

func (s *issueStore) get(key string) (issueRecord, bool) {
	if s.filePath != "" {
		_ = s.reloadIfChanged()
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	rec, ok := s.issues[normalizeKey(key)]
	return rec, ok
}

// update applies fn to the current record under the write lock and stores the result.
// fn receives the existing record and whether it exists; returning an error leaves the store unchanged.
func (s *issueStore) update(key string, fn func(current issueRecord, exists bool) (issueRecord, error)) (issueRecord, error) {
	if s.filePath != "" {
		_ = s.reloadIfChanged()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	k := normalizeKey(key)
	current, exists := s.issues[k]
	next, err := fn(current, exists)
	if err != nil {
		return issueRecord{}, err
	}
	next = normalizeRecord(next)
	s.issues[k] = next
	return next, nil
}

func (s *issueStore) snapshot() map[string]issueRecord {
	if s.filePath != "" {
		_ = s.reloadIfChanged()
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[string]issueRecord, len(s.issues))
	for k, v := range s.issues {
		out[k] = v
	}
	return out
}

// statusCategoryKey maps a status name to the Jira status category key.
func statusCategoryKey(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "to do", "open", "backlog", "new":
		return "new"
	case "done", "closed", "resolved", "cancelled", "canceled", "rejected":
		return "done"
	}
	return "indeterminate"
}

// issueResponse builds the Jira issue JSON with the fields used by PreReviewCAL.
func issueResponse(key string, rec issueRecord) map[string]any {
	var resolution any
	if rec.Resolution != "" {
		resolution = map[string]string{"name": rec.Resolution}
	}
	return map[string]any{
		"key": normalizeKey(key),
		"fields": map[string]any{
			"summary": rec.Summary,
			"status": map[string]any{
				"name":           rec.Status,
				"statusCategory": map[string]string{"key": statusCategoryKey(rec.Status)},
			},
			"resolution": resolution,
		},
	}
}

// keyInJQLRE matches the "key in (...)" clause the search endpoint understands.
var keyInJQLRE = regexp.MustCompile(`(?i)^\s*key\s+in\s*\((.*)\)\s*$`)

// parseKeyJQL returns the unique upper-cased keys of a "key in (A,B,...)" clause.
func parseKeyJQL(jql string) ([]string, error) {
	m := keyInJQLRE.FindStringSubmatch(jql)
	if m == nil {
		return nil, fmt.Errorf("unsupported JQL %q: expected key in (KEY-1,KEY-2)", jql)
	}
	var keys []string
	seen := make(map[string]bool)
	for _, part := range strings.Split(m[1], ",") {
		key := normalizeKey(strings.Trim(strings.TrimSpace(part), `"'`))
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		keys = append(keys, key)
	}
	if len(keys) == 0 {
		return nil, fmt.Errorf("unsupported JQL %q: key list is empty", jql)
	}
	return keys, nil
}

func writeJiraError(w http.ResponseWriter, code int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string][]string{"errorMessages": {message}})
}

func authorized(r *http.Request, expectedToken string) bool {
	return expectedToken == "" || r.Header.Get("Authorization") == "Bearer "+expectedToken
}

// newHandler builds the HTTP handler for the mock. An empty expectedToken disables the Bearer check.
func newHandler(store *issueStore, expectedToken string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok\n"))
	})

	handleIssue := func(w http.ResponseWriter, r *http.Request, prefix string) {
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if !authorized(r, expectedToken) {
			writeJiraError(w, http.StatusUnauthorized, "Unauthorized: invalid Bearer token")
			return
		}
		key := strings.Trim(strings.TrimPrefix(r.URL.Path, prefix), "/")
		if key == "" || strings.Contains(key, "/") {
			writeJiraError(w, http.StatusNotFound, "Issue Does Not Exist")
			return
		}
		rec, ok := store.get(key)
		if !ok {
			writeJiraError(w, http.StatusNotFound, fmt.Sprintf("Issue %s Does Not Exist", normalizeKey(key)))
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(issueResponse(key, rec))
	}

	mux.HandleFunc("/rest/api/2/issue/", func(w http.ResponseWriter, r *http.Request) {
		handleIssue(w, r, "/rest/api/2/issue/")
	})
	mux.HandleFunc("/rest/api/3/issue/", func(w http.ResponseWriter, r *http.Request) {
		handleIssue(w, r, "/rest/api/3/issue/")
	})

	handleSearch := func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if !authorized(r, expectedToken) {
			writeJiraError(w, http.StatusUnauthorized, "Unauthorized: invalid Bearer token")
			return
		}
		var body struct {
			JQL           string          `json:"jql"`
			StartAt       int             `json:"startAt"`
			MaxResults    int             `json:"maxResults"`
			ValidateQuery json.RawMessage `json:"validateQuery"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJiraError(w, http.StatusBadRequest, "invalid search body: "+err.Error())
			return
		}
		keys, err := parseKeyJQL(body.JQL)
		if err != nil {
			writeJiraError(w, http.StatusBadRequest, err.Error())
			return
		}
		strictValidation := bytes.Equal(bytes.TrimSpace(body.ValidateQuery), []byte("true"))

		type found struct {
			key string
			rec issueRecord
		}
		var matches []found
		for _, key := range keys {
			rec, ok := store.get(key)
			if !ok {
				if strictValidation {
					writeJiraError(w, http.StatusBadRequest, fmt.Sprintf("Error in the JQL Query: Issue does not exist: %s", key))
					return
				}
				continue
			}
			matches = append(matches, found{key: key, rec: rec})
		}

		maxResults := body.MaxResults
		if maxResults <= 0 {
			maxResults = defaultMaxResults
		}
		startAt := max(body.StartAt, 0)
		start := min(startAt, len(matches))
		end := min(start+maxResults, len(matches))
		issues := make([]map[string]any, 0, end-start)
		for _, m := range matches[start:end] {
			issues = append(issues, issueResponse(m.key, m.rec))
		}

		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"startAt":    startAt,
			"maxResults": maxResults,
			"total":      len(matches),
			"issues":     issues,
		})
	}
	mux.HandleFunc("/rest/api/2/search", handleSearch)
	mux.HandleFunc("/rest/api/3/search", handleSearch)

	// Convenience admin endpoints for local testing.
	mux.HandleFunc("/mock/issues", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(store.snapshot())
	})
	mux.HandleFunc("/mock/issues/", func(w http.ResponseWriter, r *http.Request) {
		key := strings.Trim(strings.TrimPrefix(r.URL.Path, "/mock/issues/"), "/")
		if key == "" || r.Method != http.MethodPut {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var body struct {
			Summary    *string `json:"summary"`
			Status     *string `json:"status"`
			Resolution *string `json:"resolution"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		rec, err := store.update(key, func(current issueRecord, exists bool) (issueRecord, error) {
			next := current
			if body.Summary != nil {
				next.Summary = strings.TrimSpace(*body.Summary)
				if next.Summary == "" {
					return issueRecord{}, fmt.Errorf("summary must not be empty")
				}
			} else if !exists {
				return issueRecord{}, fmt.Errorf("summary is required for a new issue")
			}
			if body.Status != nil {
				next.Status = strings.TrimSpace(*body.Status)
				if next.Status == "" {
					return issueRecord{}, fmt.Errorf("status must not be empty")
				}
			}
			if body.Resolution != nil {
				next.Resolution = strings.TrimSpace(*body.Resolution)
			}
			return next, nil
		})
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(map[string]string{
			"key":        normalizeKey(key),
			"summary":    rec.Summary,
			"status":     rec.Status,
			"resolution": rec.Resolution,
		})
	})

	return mux
}

func main() {
	addr := flag.String("addr", envOr("JIRA_MOCK_ADDR", ":8090"), "listen address")
	token := flag.String("token", envOr("JIRA_MOCK_TOKEN", "jira-lab-token"), "expected Bearer token (empty disables auth check)")
	issuesFile := flag.String("issues", envOr("JIRA_MOCK_ISSUES", ""), "optional JSON file mapping issue keys to summaries or {summary,status,resolution} objects")
	flag.Parse()

	store := newIssueStore(*issuesFile)
	expectedToken := strings.TrimSpace(*token)

	log.Printf("jira-mock listening on %s (auth=%t, issues=%q)", *addr, expectedToken != "", *issuesFile)
	if err := http.ListenAndServe(*addr, newHandler(store, expectedToken)); err != nil {
		log.Fatal(err)
	}
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}
