// Command jira-mock is a lightweight mock Jira Server / Data Center REST API
// for local testing of PreReviewCAL's gitlab-mr title resolution.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

type issueStore struct {
	mu       sync.RWMutex
	filePath string
	modTime  time.Time
	issues   map[string]string
}

func newIssueStore(filePath string) *issueStore {
	s := &issueStore{
		filePath: filePath,
		issues: map[string]string{
			"NAV-45678": "Проверка кредитного лимита при проведении заказа",
			"NAV-10001": "Тестовая задача для отладки PreReviewCAL MR",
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
	var m map[string]string
	if err := json.Unmarshal(data, &m); err != nil {
		return err
	}
	normalized := make(map[string]string, len(m))
	for k, v := range m {
		normalized[strings.ToUpper(strings.TrimSpace(k))] = strings.TrimSpace(v)
	}
	s.mu.Lock()
	s.issues = normalized
	s.modTime = info.ModTime()
	s.mu.Unlock()
	return nil
}

func (s *issueStore) get(key string) (string, bool) {
	if s.filePath != "" {
		_ = s.reloadIfChanged()
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	v, ok := s.issues[strings.ToUpper(strings.TrimSpace(key))]
	return v, ok
}

func (s *issueStore) set(key, summary string) {
	s.mu.Lock()
	s.issues[strings.ToUpper(strings.TrimSpace(key))] = strings.TrimSpace(summary)
	s.mu.Unlock()
}

func (s *issueStore) snapshot() map[string]string {
	if s.filePath != "" {
		_ = s.reloadIfChanged()
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[string]string, len(s.issues))
	for k, v := range s.issues {
		out[k] = v
	}
	return out
}

func main() {
	addr := flag.String("addr", envOr("JIRA_MOCK_ADDR", ":8090"), "listen address")
	token := flag.String("token", envOr("JIRA_MOCK_TOKEN", "jira-lab-token"), "expected Bearer token (empty disables auth check)")
	issuesFile := flag.String("issues", envOr("JIRA_MOCK_ISSUES", ""), "optional JSON file mapping issue keys to summaries")
	flag.Parse()

	store := newIssueStore(*issuesFile)
	expectedToken := strings.TrimSpace(*token)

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
		if expectedToken != "" {
			if r.Header.Get("Authorization") != "Bearer "+expectedToken {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"errorMessages":["Unauthorized: invalid Bearer token"]}`))
				return
			}
		}
		key := strings.Trim(strings.TrimPrefix(r.URL.Path, prefix), "/")
		if key == "" || strings.Contains(key, "/") {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"errorMessages":["Issue Does Not Exist"]}`))
			return
		}
		summary, ok := store.get(key)
		if !ok {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			_, _ = fmt.Fprintf(w, `{"errorMessages":["Issue %s Does Not Exist"]}`, key)
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"key": strings.ToUpper(key),
			"fields": map[string]string{
				"summary": summary,
			},
		})
	}

	mux.HandleFunc("/rest/api/2/issue/", func(w http.ResponseWriter, r *http.Request) {
		handleIssue(w, r, "/rest/api/2/issue/")
	})
	mux.HandleFunc("/rest/api/3/issue/", func(w http.ResponseWriter, r *http.Request) {
		handleIssue(w, r, "/rest/api/3/issue/")
	})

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
			Summary string `json:"summary"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || strings.TrimSpace(body.Summary) == "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		store.set(key, body.Summary)
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(map[string]string{
			"key":     strings.ToUpper(key),
			"summary": strings.TrimSpace(body.Summary),
		})
	})

	log.Printf("jira-mock listening on %s (auth=%t, issues=%q)", *addr, expectedToken != "", *issuesFile)
	if err := http.ListenAndServe(*addr, mux); err != nil {
		log.Fatal(err)
	}
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}
