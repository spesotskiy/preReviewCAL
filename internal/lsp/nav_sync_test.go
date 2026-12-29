package lsp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"prereviewcal/internal/config"
	"prereviewcal/internal/finsql"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/navsync"
)

var navSyncMethods = []string{
	RequestNavSyncStatus,
	RequestNavSyncBaseRefs,
	RequestNavSyncSummary,
	RequestNavSyncCheck,
	RequestNavSyncList,
	RequestNavSyncRun,
	RequestNavSyncDiff,
}

// navSyncStub replaces the NAV Sync service. It records what the handlers pass
// in and returns canned results, so the adapter is tested without NAV.
type navSyncStub struct {
	opts    navsync.Options
	calls   int
	base    navsync.Base
	list    navsync.ListRequest
	run     navsync.RunRequest
	diffKey finsql.ObjectKey
	err     error

	status  navsync.Status
	summary navsync.SummaryResult
	listRes navsync.ListResult
	diffRes navsync.Diff
	runRes  navsync.RunResult

	// warmMu guards the warm fields: WarmModifiedCache runs on its own goroutine.
	warmMu       sync.Mutex
	warmCalls    int
	warmCanceled bool
	warmRes      int
	warmErr      error
	// warmStarted, when set, receives one value per WarmModifiedCache call.
	warmStarted chan struct{}
	// warmRelease, when set, holds WarmModifiedCache until it is closed or its ctx ends.
	warmRelease chan struct{}
}

func (n *navSyncStub) WarmModifiedCache(ctx context.Context, _ navsync.Base, _ int) (int, error) {
	n.warmMu.Lock()
	n.warmCalls++
	started, release, res, err := n.warmStarted, n.warmRelease, n.warmRes, n.warmErr
	n.warmMu.Unlock()
	if started != nil {
		started <- struct{}{}
	}
	if release != nil {
		select {
		case <-release:
		case <-ctx.Done():
			n.warmMu.Lock()
			n.warmCanceled = true
			n.warmMu.Unlock()
			return 0, ctx.Err()
		}
	}
	return res, err
}

func (n *navSyncStub) warmCount() int {
	n.warmMu.Lock()
	defer n.warmMu.Unlock()
	return n.warmCalls
}

func (n *navSyncStub) Status(_ context.Context, base navsync.Base) (navsync.Status, error) {
	n.calls++
	n.base = base
	return n.status, n.err
}

func (n *navSyncStub) Summary(_ context.Context, base navsync.Base) (navsync.SummaryResult, error) {
	n.calls++
	n.base = base
	return n.summary, n.err
}

func (n *navSyncStub) List(_ context.Context, req navsync.ListRequest) (navsync.ListResult, error) {
	n.calls++
	n.list = req
	return n.listRes, n.err
}

func (n *navSyncStub) DiffObject(_ context.Context, key finsql.ObjectKey, base navsync.Base) (navsync.Diff, error) {
	n.calls++
	n.diffKey, n.base = key, base
	return n.diffRes, n.err
}

func (n *navSyncStub) Run(_ context.Context, req navsync.RunRequest) (navsync.RunResult, error) {
	n.calls++
	n.run = req
	return n.runRes, n.err
}

// startNavSyncServer starts a server whose NAV Sync service is stub. The
// configuration leaves finsql unset, so no test can reach the NAV database.
func startNavSyncServer(t *testing.T, stub *navSyncStub, nav config.NavSyncConfig) (*testClient, *Server) {
	t.Helper()
	var srv *Server
	c := startServer(t, func(s *Server) {
		srv = s
		s.SetConfigLoader(func(_, _ string) (LoadedConfig, error) {
			cfg := config.Default()
			cfg.Finsql = config.DefaultFinsql()
			cfg.NavSync = nav
			return LoadedConfig{Config: cfg, LSP: config.DefaultLSP()}, nil
		})
		s.navSyncFactory = func(opts navsync.Options) (navSyncService, error) {
			stub.opts = opts
			return stub, nil
		}
	})
	return c, srv
}

// navSyncCall sends one request and returns its result, the notifications
// received before it, and its error.
func navSyncCall(t *testing.T, c *testClient, id int, method string, params any) (json.RawMessage, []clientMessage, *ResponseError) {
	t.Helper()
	c.request(id, method, params)
	wantID := string(mustJSON(t, id))
	var side []clientMessage
	for {
		m := c.recv()
		if string(m.ID) != wantID {
			side = append(side, m)
			continue
		}
		if m.Error != nil {
			return nil, side, m.Error
		}
		return m.Result, side, nil
	}
}

func requireNavSyncResult(t *testing.T, raw json.RawMessage, want any) {
	t.Helper()
	var got, exp any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("decode result %s: %v", raw, err)
	}
	data := mustJSON(t, want)
	if err := json.Unmarshal(data, &exp); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, exp) {
		t.Fatalf("result = %s, want %s", raw, data)
	}
}

func requireNavSyncError(t *testing.T, got *ResponseError, code int, dataCode string) {
	t.Helper()
	if got == nil {
		t.Fatalf("expected error code %d, got a result", code)
	}
	if got.Code != code {
		t.Fatalf("error code = %d (%s), want %d", got.Code, got.Message, code)
	}
	if dataCode == "" {
		if got.Data != nil {
			t.Fatalf("error data = %+v, want none", got.Data)
		}
		return
	}
	data, ok := got.Data.(map[string]any)
	if !ok || data["code"] != dataCode {
		t.Fatalf("error data = %+v, want code %q", got.Data, dataCode)
	}
}

func navSyncPublishes(t *testing.T, side []clientMessage, uri string) []PublishDiagnosticsParams {
	t.Helper()
	var out []PublishDiagnosticsParams
	for _, m := range side {
		if m.Method != "textDocument/publishDiagnostics" {
			continue
		}
		var p PublishDiagnosticsParams
		if err := json.Unmarshal(m.Params, &p); err != nil {
			t.Fatalf("decode publishDiagnostics: %v", err)
		}
		if CanonicalURI(p.URI) == CanonicalURI(uri) {
			out = append(out, p)
		}
	}
	return out
}

func initNavSyncRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	repo := t.TempDir()
	runGitInDir(t, repo, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitInDir(t, repo, "add", "README.md")
	runGitInDir(t, repo, "commit", "-qm", "base")
	runGitInDir(t, repo, "branch", "feature")
	return repo
}

func TestNavSyncMethodsRegistered(t *testing.T) {
	srv := NewServer(io.Discard, nil)
	for _, method := range navSyncMethods {
		if srv.requests[method] == nil {
			t.Errorf("%s is not registered", method)
		}
	}
}

func TestNavSyncStatusAndSummaryForwardParamsAndPayloads(t *testing.T) {
	root := t.TempDir()
	stub := &navSyncStub{
		status: navsync.Status{Workspace: root, Server: "nav", Database: "NAV", Branch: "feature", BaseRef: "main", BaseTipSHA: "b1", HeadSHA: "h1"},
		summary: navsync.SummaryResult{
			Status:        navsync.Status{Workspace: root, Branch: "feature"},
			BranchChanges: []navsync.Item{{Key: finsql.ObjectKey{Type: "Table", ID: 18}, Name: "Customer", Action: "import", Selectable: true}},
		},
	}
	c, _ := startNavSyncServer(t, stub, config.DefaultNavSync())
	initNavTestClient(t, c, root, false)

	raw, _, rerr := navSyncCall(t, c, 2, RequestNavSyncStatus, map[string]any{"baseRef": "release"})
	if rerr != nil {
		t.Fatalf("status error: %+v", rerr)
	}
	if stub.base != (navsync.Base{Ref: "release"}) {
		t.Fatalf("status base = %+v, want baseRef release", stub.base)
	}
	if normalizedPathKey(stub.opts.Workspace) != normalizedPathKey(root) || stub.opts.Config == nil || stub.opts.Guard == nil {
		t.Fatalf("options = workspace %q, config %v, guard %v", stub.opts.Workspace, stub.opts.Config != nil, stub.opts.Guard != nil)
	}
	requireNavSyncResult(t, raw, stub.status)

	if _, _, rerr := navSyncCall(t, c, 3, RequestNavSyncStatus, map[string]any{"autoBase": true}); rerr != nil {
		t.Fatalf("status autoBase error: %+v", rerr)
	}
	if stub.base != (navsync.Base{Auto: true}) {
		t.Fatalf("status base = %+v, want autoBase", stub.base)
	}

	raw, _, rerr = navSyncCall(t, c, 4, RequestNavSyncSummary, nil)
	if rerr != nil {
		t.Fatalf("summary error: %+v", rerr)
	}
	if stub.base != (navsync.Base{}) {
		t.Fatalf("summary base = %+v, want zero base for null params", stub.base)
	}
	requireNavSyncResult(t, raw, stub.summary)

	shutdownNavTestClient(t, c)
}

func TestNavSyncListDiffAndRunForwardParams(t *testing.T) {
	root := t.TempDir()
	stub := &navSyncStub{
		listRes: navsync.ListResult{Mode: navsync.ModeExportByID, Items: []navsync.Item{{Key: finsql.ObjectKey{Type: "Codeunit", ID: 50}, Action: "export", Selectable: true}}},
		diffRes: navsync.Diff{Key: finsql.ObjectKey{Type: "Table", ID: 18}, File: "file", DB: "db", Base: "base"},
		runRes:  navsync.RunResult{Status: "succeeded", Mode: navsync.ModeExportByID, Succeeded: 1, Steps: []navsync.Step{{Key: finsql.ObjectKey{Type: "Codeunit", ID: 50}, Action: "export", OK: true}}},
	}
	c, _ := startNavSyncServer(t, stub, config.DefaultNavSync())
	initNavTestClient(t, c, root, false)
	codeunit := finsql.ObjectKey{Type: "Codeunit", ID: 50}

	raw, _, rerr := navSyncCall(t, c, 2, RequestNavSyncList, map[string]any{
		"mode": navsync.ModeExportByID, "baseRef": "release", "keys": []finsql.ObjectKey{codeunit},
	})
	if rerr != nil {
		t.Fatalf("list error: %+v", rerr)
	}
	wantList := navsync.ListRequest{Mode: navsync.ModeExportByID, Base: navsync.Base{Ref: "release"}, Keys: []finsql.ObjectKey{codeunit}}
	if !reflect.DeepEqual(stub.list, wantList) {
		t.Fatalf("list request = %+v, want %+v", stub.list, wantList)
	}
	requireNavSyncResult(t, raw, stub.listRes)

	raw, _, rerr = navSyncCall(t, c, 3, RequestNavSyncDiff, map[string]any{
		"key": map[string]any{"type": "Table", "id": 18}, "autoBase": true,
	})
	if rerr != nil {
		t.Fatalf("diff error: %+v", rerr)
	}
	if stub.diffKey != (finsql.ObjectKey{Type: "Table", ID: 18}) || stub.base != (navsync.Base{Auto: true}) {
		t.Fatalf("diff key = %+v base = %+v", stub.diffKey, stub.base)
	}
	requireNavSyncResult(t, raw, stub.diffRes)

	raw, _, rerr = navSyncCall(t, c, 4, RequestNavSyncRun, map[string]any{
		"mode": navsync.ModeExport, "baseRef": "x", "keys": []finsql.ObjectKey{codeunit}, "modified": false, "compile": true,
	})
	if rerr != nil {
		t.Fatalf("run error: %+v", rerr)
	}
	wantRun := navsync.RunRequest{
		Mode: navsync.ModeExport, Base: navsync.Base{Ref: "x"}, Keys: []finsql.ObjectKey{codeunit},
		Modified: boolPtr(false), Compile: boolPtr(true),
	}
	if !reflect.DeepEqual(stub.run, wantRun) {
		t.Fatalf("run request = %+v, want %+v", stub.run, wantRun)
	}
	requireNavSyncResult(t, raw, stub.runRes)

	if _, _, rerr := navSyncCall(t, c, 5, RequestNavSyncRun, map[string]any{"mode": navsync.ModeImport, "all": true}); rerr != nil {
		t.Fatalf("run all error: %+v", rerr)
	}
	if !stub.run.All || stub.run.Keys != nil || stub.run.Modified != nil || stub.run.Compile != nil {
		t.Fatalf("run all request = %+v", stub.run)
	}

	shutdownNavTestClient(t, c)
}

func TestNavSyncBaseRefsWorksOnRealRepoWithoutFinsql(t *testing.T) {
	repo := initNavSyncRepo(t)
	want := navsync.BaseRefs{
		ConfiguredRef: "",
		AutoRef:       "main",
		Branches: []navsync.BaseRefOption{
			{Ref: "refs/heads/feature", Name: "feature"},
			{Ref: "refs/heads/main", Name: "main"},
		},
	}
	stub := &navSyncStub{}
	c, _ := startNavSyncServer(t, stub, config.DefaultNavSync())
	initNavTestClient(t, c, repo, false)

	raw, _, rerr := navSyncCall(t, c, 2, RequestNavSyncBaseRefs, nil)
	if rerr != nil {
		t.Fatalf("baseRefs error: %+v", rerr)
	}
	requireNavSyncResult(t, raw, want)
	if stub.calls != 0 {
		t.Fatalf("baseRefs built a NAV Sync service (%d calls)", stub.calls)
	}
	shutdownNavTestClient(t, c)

	c, _ = startNavSyncServer(t, stub, config.NavSyncConfig{BaseRef: "feature"})
	initNavTestClient(t, c, repo, false)
	raw, _, rerr = navSyncCall(t, c, 2, RequestNavSyncBaseRefs, map[string]any{})
	if rerr != nil {
		t.Fatalf("baseRefs with configured ref error: %+v", rerr)
	}
	want.ConfiguredRef = "feature"
	requireNavSyncResult(t, raw, want)
	shutdownNavTestClient(t, c)
}

func TestNavSyncBaseRefsOutsideGitMapsInvalidGit(t *testing.T) {
	c, _ := startNavSyncServer(t, &navSyncStub{}, config.DefaultNavSync())
	initNavTestClient(t, c, t.TempDir(), false)
	_, _, rerr := navSyncCall(t, c, 2, RequestNavSyncBaseRefs, nil)
	requireNavSyncError(t, rerr, CodeInternalError, i18n.NavSyncCodeInvalidGit)
	shutdownNavTestClient(t, c)
}

func TestNavSyncWorkspaceResolution(t *testing.T) {
	root := t.TempDir()
	other := t.TempDir()
	stub := &navSyncStub{}

	c, _ := startNavSyncServer(t, stub, config.DefaultNavSync())
	c.initialize(nil)
	_, _, rerr := navSyncCall(t, c, 2, RequestNavSyncStatus, nil)
	requireNavSyncError(t, rerr, CodeInvalidParams, i18n.NavSyncCodeInvalidRequest)
	if stub.calls != 0 {
		t.Fatalf("service built without a workspace (%d calls)", stub.calls)
	}
	shutdownNavTestClient(t, c)

	c, _ = startNavSyncServer(t, stub, config.DefaultNavSync())
	initNavTestClient(t, c, root, false)
	for i, uri := range []string{PathToFileURI(other), "not a file uri"} {
		_, _, rerr := navSyncCall(t, c, 10+i, RequestNavSyncStatus, map[string]any{"workspaceUri": uri})
		requireNavSyncError(t, rerr, CodeInvalidParams, i18n.NavSyncCodeInvalidRequest)
	}
	if stub.calls != 0 {
		t.Fatalf("service built for a rejected workspace (%d calls)", stub.calls)
	}
	if _, _, rerr := navSyncCall(t, c, 20, RequestNavSyncSummary, map[string]any{"workspaceUri": PathToFileURI(root)}); rerr != nil {
		t.Fatalf("registered workspaceUri rejected: %+v", rerr)
	}
	if normalizedPathKey(stub.opts.Workspace) != normalizedPathKey(root) {
		t.Fatalf("workspace = %q, want %q", stub.opts.Workspace, root)
	}
	shutdownNavTestClient(t, c)
}

func TestNavSyncRejectsInvalidParamsBeforeService(t *testing.T) {
	root := t.TempDir()
	stub := &navSyncStub{}
	c, _ := startNavSyncServer(t, stub, config.DefaultNavSync())
	initNavTestClient(t, c, root, false)

	bodies := []json.RawMessage{json.RawMessage(`[1]`), json.RawMessage(`{"noSuchField":true}`)}
	id := 2
	for _, method := range navSyncMethods {
		for _, body := range bodies {
			_, _, rerr := navSyncCall(t, c, id, method, body)
			requireNavSyncError(t, rerr, CodeInvalidParams, "")
			id++
		}
	}
	if stub.calls != 0 {
		t.Fatalf("service called for invalid params (%d calls)", stub.calls)
	}
	shutdownNavTestClient(t, c)
}

func TestNavSyncErrorMapping(t *testing.T) {
	root := t.TempDir()
	cases := []struct {
		name     string
		err      error
		code     int
		dataCode string
	}{
		{"invalid request", &navsync.Error{Code: i18n.NavSyncCodeInvalidRequest, Message: "bad"}, CodeInvalidParams, i18n.NavSyncCodeInvalidRequest},
		{"cancelled", &navsync.Error{Code: i18n.NavSyncCodeCancelled, Message: "stop"}, CodeRequestCancelled, i18n.NavSyncCodeCancelled},
		{"base ref", &navsync.Error{Code: i18n.NavSyncCodeBaseRef, Message: "no ref"}, CodeInternalError, i18n.NavSyncCodeBaseRef},
		{"db busy", &navsync.Error{Code: i18n.NavSyncCodeDBBusy, Message: "busy"}, CodeInternalError, i18n.NavSyncCodeDBBusy},
		{"wrapped db busy", fmt.Errorf("lock: %w", &navsync.Error{Code: i18n.NavSyncCodeDBBusy, Message: "busy"}), CodeInternalError, i18n.NavSyncCodeDBBusy},
		{"context canceled", context.Canceled, CodeRequestCancelled, ""},
		{"plain error", errors.New("boom"), CodeInternalError, ""},
	}
	methods := []struct {
		method string
		params any
	}{
		{RequestNavSyncStatus, nil},
		{RequestNavSyncSummary, nil},
		{RequestNavSyncList, map[string]any{"mode": navsync.ModeImport}},
		{RequestNavSyncRun, map[string]any{"mode": navsync.ModeImport, "all": true}},
		{RequestNavSyncDiff, map[string]any{"key": map[string]any{"type": "Table", "id": 18}}},
	}

	stub := &navSyncStub{}
	c, _ := startNavSyncServer(t, stub, config.DefaultNavSync())
	initNavTestClient(t, c, root, false)
	id := 2
	for _, m := range methods {
		for _, tc := range cases {
			t.Run(m.method+"/"+tc.name, func(t *testing.T) {
				stub.err = tc.err
				_, _, rerr := navSyncCall(t, c, id, m.method, m.params)
				id++
				requireNavSyncError(t, rerr, tc.code, tc.dataCode)
				var navErr *navsync.Error
				if errors.As(tc.err, &navErr) && rerr.Message != navErr.Message {
					t.Fatalf("message = %q, want %q", rerr.Message, navErr.Message)
				}
			})
		}
	}
	stub.err = nil
	shutdownNavTestClient(t, c)
}

func TestNavSyncRealServiceInvalidConfigMapsCode(t *testing.T) {
	root := t.TempDir()
	c := startServer(t, func(s *Server) {
		s.SetConfigLoader(func(_, _ string) (LoadedConfig, error) {
			return LoadedConfig{Config: config.Default(), LSP: config.DefaultLSP()}, nil
		})
	})
	initNavTestClient(t, c, root, false)
	_, _, rerr := navSyncCall(t, c, 2, RequestNavSyncStatus, nil)
	requireNavSyncError(t, rerr, CodeInternalError, i18n.NavSyncCodeInvalidConfig)
	if rerr.Message == "" {
		t.Fatal("expected a localized message")
	}
	shutdownNavTestClient(t, c)
}

func TestNavSyncGuardFlagsOnlyUnsavedOpenBuffers(t *testing.T) {
	srv := NewServer(io.Discard, nil)
	path := filepath.Join(t.TempDir(), "Codeunit50.txt")
	text := "OBJECT Codeunit 50 Sample\n{\n}\n"
	openFinsqlDoc(t, srv, path, text)
	uri := PathToFileURI(path)
	guard := srv.navSyncGuard()

	if err := guard(path); err != nil {
		t.Fatalf("clean open buffer flagged: %v", err)
	}
	if _, err := srv.Documents().Change(uri, 2, []TextDocumentContentChangeEvent{{Text: text + "// edit\n"}}, PositionEncodingUTF16); err != nil {
		t.Fatal(err)
	}
	if err := guard(path); err == nil {
		t.Fatal("dirty buffer passed the guard")
	}
	if runtime.GOOS == "windows" {
		if err := guard(strings.ToUpper(path)); err == nil {
			t.Fatal("case-variant path of a dirty buffer passed the guard")
		}
	}
	if _, ok := srv.Documents().Save(uri, nil); !ok {
		t.Fatal("save did not find the document")
	}
	if err := guard(path); err != nil {
		t.Fatalf("saved buffer flagged: %v", err)
	}
	if err := guard(filepath.Join(t.TempDir(), "Table18.txt")); err != nil {
		t.Fatalf("unopened file flagged: %v", err)
	}
}

func TestNavSyncRunRefreshesFinsqlDiagnosticsOfOpenDocuments(t *testing.T) {
	root := t.TempDir()
	stub := &navSyncStub{}
	c, srv := startNavSyncServer(t, stub, config.DefaultNavSync())
	initNavTestClient(t, c, root, false)

	openedPath := filepath.Join(root, "Codeunit50.txt")
	openFinsqlDoc(t, srv, openedPath, "OBJECT Codeunit 50 Sample\n{\n}\n")
	uri := PathToFileURI(openedPath)
	closedRel := "Table18.txt"
	key := finsql.ObjectKey{Type: "Codeunit", ID: 50}

	stub.runRes = navsync.RunResult{
		Status: "partial", Failed: 1,
		Steps: []navsync.Step{
			{Key: key, Path: "Codeunit50.txt", Action: "import", OK: false, Code: i18n.NavSyncCodeCompileFailed,
				Diagnostics: []finsql.Diagnostic{{Message: "Syntax error", Severity: "error", Line: 1, Start: -1, End: -1}}},
			{Key: finsql.ObjectKey{Type: "Table", ID: 18}, Path: closedRel, Action: "import", OK: false,
				Diagnostics: []finsql.Diagnostic{{Message: "Not open", Severity: "error", Line: 1, Start: -1, End: -1}}},
		},
	}
	_, side, rerr := navSyncCall(t, c, 2, RequestNavSyncRun, map[string]any{"mode": navsync.ModeImport, "all": true})
	if rerr != nil {
		t.Fatalf("run error: %+v", rerr)
	}
	pubs := navSyncPublishes(t, side, uri)
	if len(pubs) != 1 || len(pubs[0].Diagnostics) != 1 {
		t.Fatalf("publishes for open document = %+v, want one diagnostic", pubs)
	}
	if d := pubs[0].Diagnostics[0]; d.Source != finsqlSource || d.Message != "Compilation error: Syntax error" {
		t.Fatalf("diagnostic = %+v", d)
	}
	closedPubs := navSyncPublishes(t, side, PathToFileURI(filepath.Join(root, closedRel)))
	if len(closedPubs) != 0 {
		t.Fatalf("closed document was published: %+v", closedPubs)
	}

	stub.runRes = navsync.RunResult{
		Status: "succeeded", Succeeded: 1,
		Steps: []navsync.Step{{Key: key, Path: "Codeunit50.txt", Action: "import", OK: true}},
	}
	_, side, rerr = navSyncCall(t, c, 3, RequestNavSyncRun, map[string]any{"mode": navsync.ModeImport, "all": true})
	if rerr != nil {
		t.Fatalf("second run error: %+v", rerr)
	}
	pubs = navSyncPublishes(t, side, uri)
	if len(pubs) != 1 || len(pubs[0].Diagnostics) != 0 {
		t.Fatalf("stale finsql diagnostics not cleared: %+v", pubs)
	}
	shutdownNavTestClient(t, c)
}

// shutdownNavSyncDrain shuts the server down and returns the messages sent
// before exit. Serve returns only after background warms finish, so the result
// includes any navSyncUpdated notification they sent.
func shutdownNavSyncDrain(t *testing.T, c *testClient) []clientMessage {
	t.Helper()
	c.request(9999, "shutdown", nil)
	var side []clientMessage
	for {
		m := c.recv()
		if string(m.ID) == "9999" {
			break
		}
		side = append(side, m)
	}
	c.notify("exit", nil)
	if code := c.waitExit(); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	for m := range c.msgs {
		side = append(side, m)
	}
	return side
}

func navSyncUpdates(t *testing.T, side []clientMessage) []NavSyncUpdatedNotification {
	t.Helper()
	var out []NavSyncUpdatedNotification
	for _, m := range side {
		if m.Method != NotificationNavSyncUpdated {
			continue
		}
		var p NavSyncUpdatedNotification
		if err := json.Unmarshal(m.Params, &p); err != nil {
			t.Fatalf("decode navSyncUpdated: %v", err)
		}
		out = append(out, p)
	}
	return out
}

func waitNavSyncSignal(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(waitTimeout):
		t.Fatal("timed out waiting for the background warm")
	}
}

func navSyncIntPtr(v int) *int { return &v }

// uncachedNavSyncItems returns n modified existing objects without a cached
// changed-line count.
func uncachedNavSyncItems(n int) []navsync.Item {
	items := make([]navsync.Item, 0, n)
	for i := 0; i < n; i++ {
		id := 50 + i
		items = append(items, navsync.Item{
			Key:        finsql.ObjectKey{Type: "Codeunit", ID: id},
			Name:       fmt.Sprintf("Sample%d", id),
			Path:       fmt.Sprintf("Codeunit%d.txt", id),
			Action:     "export",
			Selectable: true,
		})
	}
	return items
}

func TestNavSyncRequestsShareExportCache(t *testing.T) {
	root := t.TempDir()
	stub := &navSyncStub{}
	c, srv := startNavSyncServer(t, stub, config.DefaultNavSync())
	initNavTestClient(t, c, root, false)

	if _, _, rerr := navSyncCall(t, c, 2, RequestNavSyncSummary, nil); rerr != nil {
		t.Fatalf("first summary error: %+v", rerr)
	}
	first := stub.opts.Cache
	if _, _, rerr := navSyncCall(t, c, 3, RequestNavSyncDiff, map[string]any{
		"key": map[string]any{"type": "Table", "id": 18},
	}); rerr != nil {
		t.Fatalf("diff error: %+v", rerr)
	}
	second := stub.opts.Cache
	if first == nil || first != second || first != srv.navSyncCache {
		t.Fatalf("export cache = %p then %p, want one shared server cache %p", first, second, srv.navSyncCache)
	}
	shutdownNavTestClient(t, c)
}

func TestNavSyncSummaryReturnsBeforeWarmAndNotifies(t *testing.T) {
	root := t.TempDir()
	stub := &navSyncStub{
		summary:     navsync.SummaryResult{Modified: uncachedNavSyncItems(2)},
		warmRes:     2,
		warmStarted: make(chan struct{}, 1),
		warmRelease: make(chan struct{}),
	}
	c, _ := startNavSyncServer(t, stub, config.DefaultNavSync())
	initNavTestClient(t, c, root, false)

	raw, _, rerr := navSyncCall(t, c, 2, RequestNavSyncSummary, nil)
	if rerr != nil {
		t.Fatalf("summary error: %+v", rerr)
	}
	requireNavSyncResult(t, raw, stub.summary)
	waitNavSyncSignal(t, stub.warmStarted)

	close(stub.warmRelease)
	m := c.recv()
	if m.Method != NotificationNavSyncUpdated {
		t.Fatalf("message method = %q, want %q", m.Method, NotificationNavSyncUpdated)
	}
	var p NavSyncUpdatedNotification
	if err := json.Unmarshal(m.Params, &p); err != nil {
		t.Fatalf("decode navSyncUpdated: %v", err)
	}
	if p.WorkspaceURI != PathToFileURI(root) {
		t.Fatalf("workspaceUri = %q, want %q", p.WorkspaceURI, PathToFileURI(root))
	}

	side := shutdownNavSyncDrain(t, c)
	if updates := navSyncUpdates(t, side); len(updates) != 0 {
		t.Fatalf("extra navSyncUpdated notifications: %+v", updates)
	}
	if n := stub.warmCount(); n != 1 {
		t.Fatalf("WarmModifiedCache calls = %d, want 1", n)
	}
}

func TestNavSyncWarmIsDeduplicatedPerRoot(t *testing.T) {
	root := t.TempDir()
	stub := &navSyncStub{
		summary:     navsync.SummaryResult{Modified: uncachedNavSyncItems(1)},
		warmRes:     2,
		warmStarted: make(chan struct{}, 4),
		warmRelease: make(chan struct{}),
	}
	c, _ := startNavSyncServer(t, stub, config.DefaultNavSync())
	initNavTestClient(t, c, root, false)

	if _, _, rerr := navSyncCall(t, c, 2, RequestNavSyncSummary, nil); rerr != nil {
		t.Fatalf("first summary error: %+v", rerr)
	}
	waitNavSyncSignal(t, stub.warmStarted)
	if _, _, rerr := navSyncCall(t, c, 3, RequestNavSyncSummary, nil); rerr != nil {
		t.Fatalf("second summary error: %+v", rerr)
	}

	close(stub.warmRelease)
	side := shutdownNavSyncDrain(t, c)
	if updates := navSyncUpdates(t, side); len(updates) != 1 {
		t.Fatalf("navSyncUpdated notifications = %d, want 1", len(updates))
	}
	if n := stub.warmCount(); n != 1 {
		t.Fatalf("WarmModifiedCache calls = %d, want 1 for one root", n)
	}
}

func TestNavSyncWarmNotScheduledWithoutUncachedItems(t *testing.T) {
	cases := []struct {
		name     string
		modified []navsync.Item
	}{
		{"all changed lines cached", []navsync.Item{
			{Key: finsql.ObjectKey{Type: "Codeunit", ID: 50}, Path: "Codeunit50.txt", ChangedLines: navSyncIntPtr(3)},
		}},
		{"new objects only", []navsync.Item{
			{Key: finsql.ObjectKey{Type: "Codeunit", ID: 51}, Path: "Codeunit51.txt", Warning: i18n.NavSyncCodeNewObject},
		}},
		{"no path", []navsync.Item{
			{Key: finsql.ObjectKey{Type: "Codeunit", ID: 52}},
		}},
		{"over the warm limit", uncachedNavSyncItems(DefaultNavSyncWarmLimit + 1)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stub := &navSyncStub{summary: navsync.SummaryResult{Modified: tc.modified}, warmRes: 2}
			c, _ := startNavSyncServer(t, stub, config.DefaultNavSync())
			initNavTestClient(t, c, t.TempDir(), false)
			if _, _, rerr := navSyncCall(t, c, 2, RequestNavSyncSummary, nil); rerr != nil {
				t.Fatalf("summary error: %+v", rerr)
			}
			side := shutdownNavSyncDrain(t, c)
			if updates := navSyncUpdates(t, side); len(updates) != 0 {
				t.Fatalf("navSyncUpdated notifications = %+v, want none", updates)
			}
			if n := stub.warmCount(); n != 0 {
				t.Fatalf("WarmModifiedCache calls = %d, want 0", n)
			}
		})
	}
}

func TestNavSyncWarmFailureSendsNoNotification(t *testing.T) {
	cases := []struct {
		name string
		res  int
		err  error
	}{
		{"nothing warmed", 0, nil},
		{"export failed", 0, errors.New("export failed")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stub := &navSyncStub{
				summary: navsync.SummaryResult{Modified: uncachedNavSyncItems(1)},
				warmRes: tc.res,
				warmErr: tc.err,
			}
			c, _ := startNavSyncServer(t, stub, config.DefaultNavSync())
			initNavTestClient(t, c, t.TempDir(), false)
			if _, _, rerr := navSyncCall(t, c, 2, RequestNavSyncSummary, nil); rerr != nil {
				t.Fatalf("summary error: %+v", rerr)
			}
			side := shutdownNavSyncDrain(t, c)
			if updates := navSyncUpdates(t, side); len(updates) != 0 {
				t.Fatalf("navSyncUpdated notifications = %+v, want none", updates)
			}
			if n := stub.warmCount(); n != 1 {
				t.Fatalf("WarmModifiedCache calls = %d, want 1", n)
			}
		})
	}
}

func TestNavSyncWarmStopsOnShutdown(t *testing.T) {
	root := t.TempDir()
	stub := &navSyncStub{
		summary:     navsync.SummaryResult{Modified: uncachedNavSyncItems(1)},
		warmRes:     2,
		warmStarted: make(chan struct{}, 1),
		warmRelease: make(chan struct{}),
	}
	c, _ := startNavSyncServer(t, stub, config.DefaultNavSync())
	initNavTestClient(t, c, root, false)

	if _, _, rerr := navSyncCall(t, c, 2, RequestNavSyncSummary, nil); rerr != nil {
		t.Fatalf("summary error: %+v", rerr)
	}
	waitNavSyncSignal(t, stub.warmStarted)

	side := shutdownNavSyncDrain(t, c)
	if updates := navSyncUpdates(t, side); len(updates) != 0 {
		t.Fatalf("navSyncUpdated notifications = %+v, want none after shutdown", updates)
	}
	stub.warmMu.Lock()
	canceled := stub.warmCanceled
	stub.warmMu.Unlock()
	if !canceled {
		t.Fatal("blocked warm was not cancelled by shutdown")
	}
}
