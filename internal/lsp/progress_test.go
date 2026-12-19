package lsp

import (
	"encoding/json"
	"path/filepath"
	"testing"
)

func initializeWithWindowCapabilities(t *testing.T, c *testClient, encodings []string, workDoneProgress *bool) InitializeResult {
	t.Helper()
	caps := map[string]any{}
	if encodings != nil {
		caps["general"] = map[string]any{"positionEncodings": encodings}
	}
	if workDoneProgress != nil {
		caps["window"] = map[string]any{"workDoneProgress": *workDoneProgress}
	}
	c.request(1, "initialize", map[string]any{
		"clientInfo":   map[string]any{"name": "test-client"},
		"capabilities": caps,
	})
	m := c.recv()
	if m.Error != nil {
		t.Fatalf("initialize failed: %+v", m.Error)
	}
	var res InitializeResult
	if err := json.Unmarshal(m.Result, &res); err != nil {
		t.Fatalf("decode initialize result: %v", err)
	}
	c.notify("initialized", map[string]any{})
	return res
}

func boolPtrForTest(v bool) *bool { return &v }

func recvProgress(t *testing.T, c *testClient) (token any, value map[string]any) {
	t.Helper()
	m := c.recv()
	if m.Method != "$/progress" {
		t.Fatalf("notification method = %q, want $/progress", m.Method)
	}
	var params struct {
		Token any            `json:"token"`
		Value map[string]any `json:"value"`
	}
	if err := json.Unmarshal(m.Params, &params); err != nil {
		t.Fatalf("decode $/progress params: %v (raw %s)", err, m.Params)
	}
	return params.Token, params.Value
}

func TestProgressNegotiatedEmitsBeginReportEnd(t *testing.T) {
	var srv *Server
	c := startServer(t, func(s *Server) { srv = s })
	res := initializeWithWindowCapabilities(t, c, []string{"utf-16"}, boolPtrForTest(true))
	if res.Capabilities.CodeActionProvider == nil {
		t.Fatal("initialize must advertise codeActionProvider")
	}
	if !srv.WorkDoneProgressSupported() {
		t.Fatal("workDoneProgress should be negotiated true")
	}

	p := srv.BeginProgress("tok-1", "Analyzing", "start")
	pct := 40
	p.Report("half", &pct)
	p.End("done")
	p.End("ignored duplicate") // idempotent

	token, begin := recvProgress(t, c)
	if token != "tok-1" || begin["kind"] != "begin" || begin["title"] != "Analyzing" || begin["message"] != "start" {
		t.Fatalf("begin token=%v value=%v", token, begin)
	}
	token, report := recvProgress(t, c)
	if token != "tok-1" || report["kind"] != "report" || report["message"] != "half" || report["percentage"] != float64(40) {
		t.Fatalf("report token=%v value=%v", token, report)
	}
	token, end := recvProgress(t, c)
	if token != "tok-1" || end["kind"] != "end" || end["message"] != "done" {
		t.Fatalf("end token=%v value=%v", token, end)
	}

	// The duplicate End must not emit anything: shutdown response comes next.
	c.shutdown(2)
	c.notify("exit", nil)
	if code := c.waitExit(); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
}

func TestProgressNotNegotiatedSendsNothing(t *testing.T) {
	tests := []struct {
		name     string
		workDone *bool
	}{
		{"window omitted", nil},
		{"workDoneProgress false", boolPtrForTest(false)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var srv *Server
			c := startServer(t, func(s *Server) { srv = s })
			initializeWithWindowCapabilities(t, c, nil, tt.workDone)
			if srv.WorkDoneProgressSupported() {
				t.Fatal("workDoneProgress should be disabled")
			}
			p := srv.BeginProgress("tok", "title", "msg")
			p.Report("half", nil)
			p.End("done")
			p.End("again")
			// If any $/progress notification was sent, shutdown would read it
			// instead of the shutdown response and fail.
			c.shutdown(2)
			c.notify("exit", nil)
			if code := c.waitExit(); code != 0 {
				t.Fatalf("exit code = %d, want 0", code)
			}
		})
	}
}

func TestProgressForceEnabledHelperEmits(t *testing.T) {
	var srv *Server
	c := startServer(t, func(s *Server) { srv = s })
	initializeWithWindowCapabilities(t, c, nil, boolPtrForTest(false))
	srv.SetWorkDoneProgress(true)
	if !srv.WorkDoneProgressSupported() {
		t.Fatal("SetWorkDoneProgress(true) did not force-enable progress")
	}
	p := srv.BeginProgress(7, "Forced", "")
	p.End("done")

	token, begin := recvProgress(t, c)
	if token != float64(7) || begin["kind"] != "begin" || begin["title"] != "Forced" {
		t.Fatalf("begin token=%v value=%v", token, begin)
	}
	token, end := recvProgress(t, c)
	if token != float64(7) || end["kind"] != "end" || end["message"] != "done" {
		t.Fatalf("end token=%v value=%v", token, end)
	}
	c.shutdown(2)
	c.notify("exit", nil)
	if code := c.waitExit(); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
}

func TestTier1AnalysisEmitsProgressWhenNegotiated(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, ".prereviewcal.json"), `{}`)
	c := startServer(t, nil)
	initializeWithWindowCapabilities(t, c, []string{"utf-16"}, boolPtrForTest(true))
	uri := PathToFileURI(filepath.Join(root, "c50110 - Demo.txt"))
	c.notify("textDocument/didOpen", map[string]any{
		"textDocument": map[string]any{
			"uri": uri, "languageId": "cal", "version": 1, "text": incrementalDoc,
		},
	})

	seen := map[string]bool{}
	for !(seen["begin"] && seen["report"] && seen["end"] && seen["publish"]) {
		m := c.recv()
		switch m.Method {
		case "$/progress":
			var params struct {
				Token any            `json:"token"`
				Value map[string]any `json:"value"`
			}
			if err := json.Unmarshal(m.Params, &params); err != nil {
				t.Fatalf("decode progress: %v", err)
			}
			if params.Token == nil || params.Token == "" {
				t.Fatalf("progress missing token: %s", m.Params)
			}
			kind, _ := params.Value["kind"].(string)
			if kind != "begin" && kind != "report" && kind != "end" {
				t.Fatalf("unexpected progress kind %q", kind)
			}
			seen[kind] = true
		case "textDocument/publishDiagnostics":
			seen["publish"] = true
		default:
			t.Fatalf("unexpected notification %q", m.Method)
		}
	}

	c.shutdown(2)
	c.notify("exit", nil)
	if code := c.waitExit(); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
}
