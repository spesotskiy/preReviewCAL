package cli

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"ripside/internal/gitlab"
)

func TestGitLabReviewNotifyUserEnvFallbackAndPrecedence(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	writeFile(t, cfgPath, `{}`)
	reportPath := filepath.Join(dir, "report.json")
	writeFile(t, reportPath, `{"version":"1","summary":{"filesChecked":1},"findings":[
		{"file":"a.txt","line":1,"rule":"CAL030","severity":"info","placement":"summary",
		"message":"indent","messages":{"enu":"indent"},"fingerprint":"abcd"}]}`)

	const mrPath = "/api/v4/projects/7/merge_requests/15"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("PRIVATE-TOKEN") != "tok" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		enc := json.NewEncoder(w)
		switch r.Method + " " + r.URL.Path {
		case "GET " + mrPath:
			_ = enc.Encode(gitlab.MergeRequest{IID: 15})
		case "GET " + mrPath + "/diffs", "GET " + mrPath + "/discussions", "GET " + mrPath + "/notes":
			_, _ = w.Write([]byte("[]"))
		default:
			t.Errorf("unexpected API call: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cases := []struct {
		name     string
		primary  string
		legacy   string
		wantUser string
	}{
		{name: "primary only", primary: "primaryuser", wantUser: "primaryuser"},
		{name: "legacy fallback", legacy: "legacyuser", wantUser: "legacyuser"},
		{name: "primary wins over legacy", primary: "primaryuser", legacy: "legacyuser", wantUser: "primaryuser"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("RIPSIDE_NOTIFY_USER", tc.primary)
			t.Setenv("PREREVIEWCAL_NOTIFY_USER", tc.legacy)
			t.Setenv("CI_PIPELINE_ID", "55")
			var out, errBuf bytes.Buffer
			code := Run([]string{
				"gitlab-review", "--config", cfgPath, "--report", reportPath,
				"--gitlab-url", srv.URL, "--token", "tok", "--project-id", "7", "--mr-iid", "15",
				"--dry-run", "--language", "enu",
			}, &out, &errBuf)
			if code != 0 {
				t.Fatalf("gitlab-review exit = %d, want 0; stdout=%s stderr=%s", code, out.String(), errBuf.String())
			}
			want := "@" + tc.wantUser + " · ripSide · `pipeline #55`"
			if !strings.Contains(out.String(), want) {
				t.Fatalf("dry-run summary missing %q:\n%s", want, out.String())
			}
			for _, other := range []string{"primaryuser", "legacyuser"} {
				if other != tc.wantUser && strings.Contains(out.String(), "@"+other) {
					t.Fatalf("unexpected mention @%s in output:\n%s", other, out.String())
				}
			}
		})
	}
}

func TestGitLabReviewTokenEnvFallbackAndPrecedence(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	writeFile(t, cfgPath, `{"review":{"postSummaryWhenClean":false}}`)
	reportPath := filepath.Join(dir, "report.json")
	writeFile(t, reportPath, `{"version":"1","baseSha":"b","headSha":"h","summary":{"filesChecked":0}}`)

	cases := []struct {
		name     string
		primary  string
		legacy   string
		fallback string
		want     string
	}{
		{name: "primary only", primary: "primary-token", want: "primary-token"},
		{name: "legacy fallback", legacy: "legacy-token", want: "legacy-token"},
		{name: "gitlab token fallback", fallback: "gitlab-token", want: "gitlab-token"},
		{name: "primary wins over legacy and gitlab", primary: "primary-token", legacy: "legacy-token", fallback: "gitlab-token", want: "primary-token"},
		{name: "legacy wins over gitlab", legacy: "legacy-token", fallback: "gitlab-token", want: "legacy-token"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("RIPSIDE_GITLAB_TOKEN", tc.primary)
			t.Setenv("PREREVIEWCAL_GITLAB_TOKEN", tc.legacy)
			t.Setenv("GITLAB_TOKEN", tc.fallback)
			t.Setenv("RIPSIDE_NOTIFY_USER", "")
			t.Setenv("PREREVIEWCAL_NOTIFY_USER", "")

			var mu sync.Mutex
			var seenToken string
			const mrPath = "/api/v4/projects/7/merge_requests/15"
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				seenToken = r.Header.Get("PRIVATE-TOKEN")
				mu.Unlock()
				if r.Header.Get("PRIVATE-TOKEN") != tc.want {
					http.Error(w, "unauthorized", http.StatusUnauthorized)
					return
				}
				enc := json.NewEncoder(w)
				switch r.Method + " " + r.URL.Path {
				case "GET " + mrPath:
					_ = enc.Encode(gitlab.MergeRequest{
						IID:      15,
						DiffRefs: gitlab.DiffRefs{BaseSHA: "b", StartSHA: "s", HeadSHA: "h"},
					})
				case "GET " + mrPath + "/diffs", "GET " + mrPath + "/discussions", "GET " + mrPath + "/notes":
					_, _ = w.Write([]byte("[]"))
				default:
					t.Errorf("unexpected API call: %s %s", r.Method, r.URL.Path)
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			defer srv.Close()

			var out, errBuf bytes.Buffer
			code := Run([]string{
				"gitlab-review", "--config", cfgPath, "--report", reportPath,
				"--gitlab-url", srv.URL, "--project-id", "7", "--mr-iid", "15",
			}, &out, &errBuf)
			if code != 0 {
				t.Fatalf("gitlab-review exit = %d, want 0; stdout=%s stderr=%s", code, out.String(), errBuf.String())
			}
			mu.Lock()
			gotToken := seenToken
			mu.Unlock()
			if gotToken != tc.want {
				t.Fatalf("PRIVATE-TOKEN = %q, want %q", gotToken, tc.want)
			}
		})
	}
}
