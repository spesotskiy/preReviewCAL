package jira

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestExtractIssueKey(t *testing.T) {
	cases := []struct {
		branch string
		want   string
	}{
		{"feature/NAV-45678", "NAV-45678"},
		{"refs/heads/feature/NAV-45678", "NAV-45678"},
		{"FEATURE/nav-123", "NAV-123"},
		{"feature/NAV_2-99-extra-slug", "NAV_2-99"},
		{"bugfix/NAV-45678", ""},
		{"main", ""},
		{"feature/no-number", ""},
	}
	for _, tc := range cases {
		if got := ExtractIssueKey(tc.branch); got != tc.want {
			t.Errorf("ExtractIssueKey(%q) = %q, want %q", tc.branch, got, tc.want)
		}
	}
}

func TestFormatMRTitle(t *testing.T) {
	if got := FormatMRTitle("NAV_DEV", "NAV-45678", "Credit check"); got != "[NAV_DEV] NAV-45678 : Credit check" {
		t.Fatalf("with alias: got %q", got)
	}
	if got := FormatMRTitle("", "NAV-45678", "Credit check"); got != "NAV-45678 : Credit check" {
		t.Fatalf("without alias: got %q", got)
	}
	if got := ApplyDraftPrefix("[NAV_DEV] NAV-45678 : Credit check", true); got != "Draft: [NAV_DEV] NAV-45678 : Credit check" {
		t.Fatalf("draft prefix: got %q", got)
	}
	if got := ApplyDraftPrefix("Draft: already", true); got != "Draft: already" {
		t.Fatalf("idempotent draft prefix: got %q", got)
	}
}

func TestResolveMRTitleWithMockServer(t *testing.T) {
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		if gotAuth != "Bearer secret-pat" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"errorMessages":["Unauthorized"]}`))
			return
		}
		if r.URL.Path == "/rest/api/2/issue/NAV-45678" && r.URL.Query().Get("fields") == "summary" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"key":"NAV-45678","fields":{"summary":"Проверка кредитного лимита"}}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"errorMessages":["Issue Does Not Exist"]}`))
	}))
	defer srv.Close()

	// Success with databaseAlias.
	res := ResolveMRTitle(context.Background(), TitleResolveOptions{
		Branch:        "feature/NAV-45678",
		DatabaseAlias: "NAV_DEV",
		BaseURL:       srv.URL,
		Token:         "secret-pat",
		HTTPClient:    srv.Client(),
	})
	if !res.FromJira || res.Warning != "" || res.Title != "[NAV_DEV] NAV-45678 : Проверка кредитного лимита" {
		t.Fatalf("unexpected resolved result: %+v", res)
	}
	if gotAuth != "Bearer secret-pat" {
		t.Fatalf("unexpected Authorization header: %q", gotAuth)
	}

	// Success without databaseAlias omits brackets.
	res = ResolveMRTitle(context.Background(), TitleResolveOptions{
		Branch:     "feature/NAV-45678",
		BaseURL:    srv.URL,
		Token:      "secret-pat",
		HTTPClient: srv.Client(),
	})
	if !res.FromJira || res.Title != "NAV-45678 : Проверка кредитного лимита" {
		t.Fatalf("unexpected no-alias result: %+v", res)
	}

	// 404 falls back softly to branch name.
	res = ResolveMRTitle(context.Background(), TitleResolveOptions{
		Branch:        "feature/NAV-99999",
		DatabaseAlias: "NAV_DEV",
		BaseURL:       srv.URL,
		Token:         "secret-pat",
		HTTPClient:    srv.Client(),
	})
	if res.FromJira || res.Title != "feature/NAV-99999" || !strings.Contains(res.Warning, "404") {
		t.Fatalf("expected 404 soft fallback, got %+v", res)
	}

	// Missing token falls back softly to branch name.
	res = ResolveMRTitle(context.Background(), TitleResolveOptions{
		Branch:  "feature/NAV-45678",
		BaseURL: srv.URL,
	})
	if res.FromJira || res.Title != "feature/NAV-45678" || !strings.Contains(res.Warning, "JIRA_TOKEN") {
		t.Fatalf("expected missing-token fallback, got %+v", res)
	}

	// Non-matching branch falls back softly to branch name.
	res = ResolveMRTitle(context.Background(), TitleResolveOptions{
		Branch:  "hotfix/quick-fix",
		BaseURL: srv.URL,
		Token:   "secret-pat",
	})
	if res.FromJira || res.Title != "hotfix/quick-fix" || res.Warning == "" {
		t.Fatalf("expected branch fallback, got %+v", res)
	}
}
