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

// Even when postSummaryWhenClean is off, an opt-in mention uses the same
// sticky note. Emulate a legacy server without the draft notes API.
func TestGitLabReviewPipelineMention(t *testing.T) {
	dir := t.TempDir()
	cfg, rep := filepath.Join(dir, "config.json"), filepath.Join(dir, "report.json")
	writeFile(t, cfg, `{"review":{"postSummaryWhenClean":false}}`)
	const mr = "/api/v4/projects/7/merge_requests/15"
	var mu sync.Mutex
	var notes []gitlab.Note
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		enc := json.NewEncoder(w)
		switch r.Method + " " + r.URL.Path {
		case "GET " + mr:
			_ = enc.Encode(gitlab.MergeRequest{IID: 15, DiffRefs: gitlab.DiffRefs{BaseSHA: "b", StartSHA: "s", HeadSHA: "h"}})
		case "GET " + mr + "/diffs", "GET " + mr + "/discussions":
			_, _ = w.Write([]byte(`[]`))
		case "GET " + mr + "/notes":
			_ = enc.Encode(notes)
		case "GET " + mr + "/draft_notes":
			w.WriteHeader(http.StatusNotFound)
		case "POST " + mr + "/notes", "PUT " + mr + "/notes/1":
			var note gitlab.Note
			if err := json.NewDecoder(r.Body).Decode(&note); err != nil {
				t.Error(err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if r.Method == http.MethodPost {
				note.ID = len(notes) + 1
				notes = append(notes, note)
				w.WriteHeader(http.StatusCreated)
			} else {
				note.ID = 1
				notes[0] = note
			}
			_ = enc.Encode(note)
		default:
			t.Errorf("unexpected API call: %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	t.Setenv("RIPSIDE_NOTIFY_USER", "ivanov")
	t.Setenv("PREREVIEWCAL_NOTIFY_USER", "")
	run := func(id string, count, exit int, flags ...string) string {
		t.Helper()
		t.Setenv("CI_PIPELINE_ID", id)
		var out, diagnostics bytes.Buffer
		args := []string{"gitlab-review", "--config", cfg, "--report", rep, "--gitlab-url", srv.URL,
			"--token", "bot-token", "--project-id", "7", "--mr-iid", "15", "--language", "enu"}
		code := Run(append(args, flags...), &out, &diagnostics)
		mu.Lock()
		defer mu.Unlock()
		if code != exit || len(notes) != count {
			t.Fatalf("pipeline %q: exit=%d, notes=%d, want %d/%d: %s %s", id, code, len(notes), exit, count, &out, &diagnostics)
		}
		if count > 0 {
			body := notes[count-1].Body
			if !strings.Contains(body, "pipeline #"+id) ||
				strings.Count(body, "@") != 1 || !strings.Contains(body, gitlab.SummaryMarker) {
				t.Fatalf("expected a single mention in the sticky summary for pipeline %s: %q", id, body)
			}
			if !strings.Contains(out.String(), "already posted") && !strings.Contains(out.String(), body) {
				t.Fatalf("logged summary does not match the published note: %s / %q", &out, body)
			}
		}
		return out.String()
	}
	writeFile(t, rep, `{"version":"1","baseSha":"b","headSha":"h","summary":{"filesChecked":1,"info":1,"total":1},
		"findings":[{"file":"objects/a.txt","line":42,"rule":"CAL030","severity":"info","placement":"summary",
		"message":"fallback","messages":{"enu":"Adjust spacing"},"fixable":true,"fingerprint":"abcd"}]}`)
	out := run("70", 0, 10, "--dry-run", "--warn-exit-code", "10")
	if strings.Count(out, "@ivanov") != 1 || strings.Count(out, gitlab.SummaryMarker) != 1 ||
		!strings.Contains(out, "### ⚠️ ripSide — issues found: 1 (🔵 1)\n") ||
		!strings.Contains(out, "<summary><code>objects/a.txt</code> (🔵 1)") ||
		!strings.Contains(out, "| Line | Rule | Description |") ||
		!strings.Contains(out, "| 42 | `CAL030`🔵🔧 | Adjust spacing |") {
		t.Fatalf("missing localized pipeline details in dry run: %s", out)
	}

	writeFile(t, rep, `{"version":"1","baseSha":"b","headSha":"h","summary":{"filesChecked":2}}`)
	run("", 0, 2)
	run("71", 0, 2, "--notify-user", "@all")
	run("71", 0, 0, "--notify-user=")
	preview := run("71", 0, 0, "--dry-run")
	if !strings.Contains(preview, "@ivanov") || !strings.Contains(preview, "71") {
		t.Fatalf("missing pipeline mention in preview: %s", preview)
	}
	if out := run("71", 1, 0); !strings.Contains(out, "@ivanov") {
		t.Fatalf("missing mention from CI variable: %s", out)
	}
	if out := run("71", 1, 0); !strings.Contains(out, "already posted") {
		t.Fatalf("missing retry diagnostic: %s", out)
	}
	if out := run("72", 1, 0, "--notify-user", "@petrov"); !strings.Contains(out, "@petrov") || strings.Contains(out, "@ivanov") {
		t.Fatalf("flag did not override CI variable: %s", out)
	}
}
