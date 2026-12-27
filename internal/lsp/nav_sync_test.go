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
	"strings"
	"sync"
	"testing"
	"time"

	"prereviewcal/internal/config"
	"prereviewcal/internal/finsql"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/navlock"
	"prereviewcal/internal/navsync"
)

func navSyncGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return string(out)
}

func navSyncRepo(t *testing.T, lang string) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	navSyncGit(t, dir, "init", "-b", "master")
	navSyncGit(t, dir, "config", "user.name", "NAV Sync Test")
	navSyncGit(t, dir, "config", "user.email", "navsync@example.com")
	navSyncGit(t, dir, "config", "core.autocrlf", "false")
	navSyncGit(t, dir, "config", "commit.gpgsign", "false")
	cfg := fmt.Sprintf(`{"language":%q,"finsql":{"servername":"nav-sql.local","database":"NAV_TEST"}}`, lang)
	if err := os.WriteFile(filepath.Join(dir, ".prereviewcal.json"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	navSyncGit(t, dir, "add", "-A")
	navSyncGit(t, dir, "commit", "-m", "base")
	navSyncGit(t, dir, "switch", "-c", "feature")
	return dir
}

func navSyncCanonical(t *testing.T, p string) string {
	t.Helper()
	abs, err := filepath.Abs(p)
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Clean(resolved)
}

func navSyncWriteFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func navSyncObject(typ string, id int, name string) string {
	return fmt.Sprintf("OBJECT %s %d %s\n{\n  // %s\n}\n", typ, id, name, name)
}

type navSyncFake struct {
	mu          sync.Mutex
	opts        navsync.Options
	calls       []string
	lastRequest navsync.Request
	lastKey     finsql.ObjectKey
	lastRef     string
	lastBase    navsync.Base
	lastPlanID  string
	lastLimit   int
	status      navsync.Status
	plan        navsync.Plan
	diff        navsync.Diff
	result      navsync.Result
	history     []navsync.Result
	err         error
	onStatus    func(context.Context) error
	onList      func(context.Context, navsync.Request) error
	onDiff      func(context.Context, finsql.ObjectKey, string) error
	onPlan      func(context.Context, navsync.Request) error
	onApply     func(context.Context, string) error
}

func (f *navSyncFake) record(name string, set func()) {
	f.mu.Lock()
	f.calls = append(f.calls, name)
	if set != nil {
		set()
	}
	f.mu.Unlock()
}

func (f *navSyncFake) StatusWith(ctx context.Context, b navsync.Base) (navsync.Status, error) {
	f.record("status", func() { f.lastBase = b })
	if f.onStatus != nil {
		if err := f.onStatus(ctx); err != nil {
			return navsync.Status{}, err
		}
	}
	if f.err != nil {
		return navsync.Status{}, f.err
	}
	return f.status, nil
}

func (f *navSyncFake) List(ctx context.Context, r navsync.Request) (navsync.Plan, error) {
	f.record("list", func() { f.lastRequest = r })
	if f.onList != nil {
		if err := f.onList(ctx, r); err != nil {
			return navsync.Plan{}, err
		}
	}
	if f.err != nil {
		return navsync.Plan{}, f.err
	}
	return f.plan, nil
}

func (f *navSyncFake) DiffObjectWith(ctx context.Context, k finsql.ObjectKey, b navsync.Base) (navsync.Diff, error) {
	f.record("diff", func() { f.lastKey, f.lastRef, f.lastBase = k, b.Ref, b })
	if f.onDiff != nil {
		if err := f.onDiff(ctx, k, b.Ref); err != nil {
			return navsync.Diff{}, err
		}
	}
	if f.err != nil {
		return navsync.Diff{}, f.err
	}
	return f.diff, nil
}

func (f *navSyncFake) Plan(ctx context.Context, r navsync.Request) (navsync.Plan, error) {
	f.record("plan", func() { f.lastRequest = r })
	if f.onPlan != nil {
		if err := f.onPlan(ctx, r); err != nil {
			return navsync.Plan{}, err
		}
	}
	if f.err != nil {
		return navsync.Plan{}, f.err
	}
	return f.plan, nil
}

func (f *navSyncFake) Apply(ctx context.Context, id string) (navsync.Result, error) {
	f.record("apply", func() { f.lastPlanID = id })
	if f.onApply != nil {
		if err := f.onApply(ctx, id); err != nil {
			return navsync.Result{}, err
		}
	}
	if f.err != nil {
		return navsync.Result{}, f.err
	}
	return f.result, nil
}

func (f *navSyncFake) Operation(id string) (navsync.Result, error) {
	f.record("operation", func() { f.lastPlanID = id })
	if f.err != nil {
		return navsync.Result{}, f.err
	}
	return f.result, nil
}

func (f *navSyncFake) History(limit int) ([]navsync.Result, error) {
	f.record("history", func() { f.lastLimit = limit })
	if f.err != nil {
		return nil, f.err
	}
	return f.history, nil
}

func (f *navSyncFake) callsCopy() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

func (f *navSyncFake) requestCopy() navsync.Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.lastRequest
}

func (f *navSyncFake) baseCopy() navsync.Base {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.lastBase
}

func (f *navSyncFake) snapshot() (finsql.ObjectKey, string, string, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.lastKey, f.lastRef, f.lastPlanID, f.lastLimit
}

type navSyncFakeFactory struct {
	mu         sync.Mutex
	make       func() *navSyncFake
	factoryErr error
	services   []*navSyncFake
}

func (ff *navSyncFakeFactory) factory(opts navsync.Options) (navSyncService, error) {
	if ff.factoryErr != nil {
		return nil, ff.factoryErr
	}
	f := &navSyncFake{}
	if ff.make != nil {
		f = ff.make()
	}
	f.opts = opts
	ff.mu.Lock()
	ff.services = append(ff.services, f)
	ff.mu.Unlock()
	return f, nil
}

func (ff *navSyncFakeFactory) last(t *testing.T) *navSyncFake {
	t.Helper()
	ff.mu.Lock()
	defer ff.mu.Unlock()
	if len(ff.services) == 0 {
		t.Fatal("navsync service was not created")
	}
	return ff.services[len(ff.services)-1]
}

func (ff *navSyncFakeFactory) count() int {
	ff.mu.Lock()
	defer ff.mu.Unlock()
	return len(ff.services)
}

func initNavSyncClient(t *testing.T, c *testClient, root string, progress bool) {
	t.Helper()
	caps := map[string]any{}
	if progress {
		caps["window"] = map[string]any{"workDoneProgress": true}
	}
	c.request(1, "initialize", map[string]any{
		"rootUri":      PathToFileURI(root),
		"capabilities": caps,
	})
	m := c.recv()
	if m.Error != nil {
		t.Fatalf("initialize failed: %+v", m.Error)
	}
	c.notify("initialized", map[string]any{})
}

func navSyncCall(t *testing.T, c *testClient, id int, method string, params any) (clientMessage, []clientMessage) {
	t.Helper()
	wantID := string(mustJSON(t, id))
	c.request(id, method, params)
	var side []clientMessage
	for {
		m := c.recv()
		if string(m.ID) == wantID {
			return m, side
		}
		side = append(side, m)
	}
}

func navSyncDecode[T any](t *testing.T, m clientMessage) T {
	t.Helper()
	if m.Error != nil {
		t.Fatalf("unexpected error: %+v", m.Error)
	}
	var out T
	if err := json.Unmarshal(m.Result, &out); err != nil {
		t.Fatalf("decode result %s: %v", m.Result, err)
	}
	return out
}

func expectNavSyncError(t *testing.T, m clientMessage, code, lang string) {
	t.Helper()
	if m.Error == nil {
		t.Fatalf("expected navsync error %s, got result %s", code, m.Result)
	}
	if m.Error.Code != CodeInvalidParams {
		t.Fatalf("error code = %d, want %d", m.Error.Code, CodeInvalidParams)
	}
	wantMsg := i18n.NavSyncMessage(lang, code)
	if m.Error.Message != wantMsg {
		t.Fatalf("error message = %q, want %q", m.Error.Message, wantMsg)
	}
	data, ok := m.Error.Data.(map[string]any)
	if !ok || data["code"] != code {
		t.Fatalf("error data = %#v, want code %q", m.Error.Data, code)
	}
}

func TestNavSyncJSONRPCRequests(t *testing.T) {
	root := navSyncRepo(t, "enu")
	canon := navSyncCanonical(t, root)
	ff := &navSyncFakeFactory{make: func() *navSyncFake {
		return &navSyncFake{
			status:  navsync.Status{SchemaVersion: 1, Workspace: "ws", Server: "srv", Database: "NAV_TEST", Branch: "feature", DBBranch: "master", BaseRef: "master"},
			plan:    navsync.Plan{PlanID: "plan-1", CanApply: true, Actions: []navsync.Action{{Key: finsql.ObjectKey{Type: "Codeunit", ID: 50000}, Action: "import", Selected: true}}},
			diff:    navsync.Diff{Key: finsql.ObjectKey{Type: "Codeunit", ID: 50000}, Path: "c50000 - Demo.txt", File: "file", DB: "db", Base: "base"},
			result:  navsync.Result{SchemaVersion: 1, OperationID: "op-1", PlanID: "plan-1", Status: "succeeded", Succeeded: 1},
			history: []navsync.Result{{SchemaVersion: 1, OperationID: "op-1", PlanID: "plan-1", Status: "succeeded"}},
		}
	}}
	c := startServer(t, func(s *Server) { s.navSync.factory = ff.factory })
	initNavSyncClient(t, c, root, false)
	ws := PathToFileURI(root)

	m, _ := navSyncCall(t, c, 10, RequestNavSyncStatus, map[string]any{"workspaceUri": ws})
	st := navSyncDecode[navsync.Status](t, m)
	if st.DBBranch != "master" || st.Branch != "feature" || st.Database != "NAV_TEST" {
		t.Fatalf("status = %+v", st)
	}
	f := ff.last(t)
	if f.opts.Workspace != canon || f.opts.Owner != "vscode" || f.opts.Access != navsync.Full ||
		f.opts.Guard == nil || f.opts.Progress == nil || f.opts.Authorize != nil ||
		f.opts.Config == nil || f.opts.Config.Finsql.Database != "NAV_TEST" || f.opts.Config.LanguageValue() != "enu" {
		t.Fatalf("status options = %+v", f.opts)
	}

	req := navsync.Request{Mode: navsync.Import, AllEligible: true}
	m, _ = navSyncCall(t, c, 11, RequestNavSyncList, map[string]any{"workspaceUri": ws, "request": req})
	plan := navSyncDecode[navsync.Plan](t, m)
	if plan.PlanID != "plan-1" || len(plan.Actions) != 1 {
		t.Fatalf("list plan = %+v", plan)
	}
	f = ff.last(t)
	if got := f.requestCopy(); got.Mode != navsync.Import || !got.AllEligible {
		t.Fatalf("list request = %+v, want importBranch allEligible", got)
	}
	if f.opts.Authorize != nil {
		t.Fatal("list must not receive Authorize")
	}

	key := finsql.ObjectKey{Type: "Codeunit", ID: 50000}
	m, _ = navSyncCall(t, c, 12, RequestNavSyncDiff, map[string]any{"workspaceUri": ws, "key": key, "baseRef": "origin/master"})
	diff := navSyncDecode[navsync.Diff](t, m)
	if diff.Key != key || diff.File != "file" || diff.DB != "db" || diff.Base != "base" {
		t.Fatalf("diff = %+v", diff)
	}
	f = ff.last(t)
	if k, ref, _, _ := f.snapshot(); k != key || ref != "origin/master" {
		t.Fatalf("diff args = %+v/%q", k, ref)
	}

	compareReq := navsync.Request{Mode: navsync.Compare, AllEligible: true}
	m, _ = navSyncCall(t, c, 13, RequestNavSyncPlan, map[string]any{"workspaceUri": ws, "request": compareReq})
	_ = navSyncDecode[navsync.Plan](t, m)
	f = ff.last(t)
	if got := f.requestCopy(); got.Mode != navsync.Compare || !got.AllEligible {
		t.Fatalf("compare request = %+v", got)
	}
	if calls := f.callsCopy(); len(calls) != 1 || calls[0] != "plan" {
		t.Fatalf("compare calls = %v, want only plan", calls)
	}

	mod := false
	importReq := navsync.Request{Mode: navsync.Import, AllEligible: true, Modified: &mod}
	m, _ = navSyncCall(t, c, 14, RequestNavSyncPlan, map[string]any{"workspaceUri": ws, "request": importReq})
	_ = navSyncDecode[navsync.Plan](t, m)
	f = ff.last(t)
	if got := f.requestCopy(); got.Mode != navsync.Import || !got.AllEligible || got.Modified == nil || *got.Modified {
		t.Fatalf("import plan request = %+v", got)
	}

	planID := strings.Repeat("a", 32)
	m, _ = navSyncCall(t, c, 15, RequestNavSyncApply, map[string]any{"workspaceUri": ws, "planId": planID})
	res := navSyncDecode[navsync.Result](t, m)
	if res.OperationID != "op-1" || res.PlanID != "plan-1" || res.Status != "succeeded" {
		t.Fatalf("apply result = %+v", res)
	}
	f = ff.last(t)
	if f.opts.Authorize == nil {
		t.Fatal("apply must receive Authorize")
	}
	if !f.opts.Authorize(navsync.Plan{PlanID: planID}) || f.opts.Authorize(navsync.Plan{PlanID: strings.Repeat("b", 32)}) {
		t.Fatal("Authorize must accept only the requested plan")
	}
	if _, _, id, _ := f.snapshot(); id != planID {
		t.Fatalf("apply planId = %q, want %q", id, planID)
	}

	m, _ = navSyncCall(t, c, 16, RequestNavSyncOperation, map[string]any{"workspaceUri": ws, "planId": planID})
	res = navSyncDecode[navsync.Result](t, m)
	if res.OperationID != "op-1" {
		t.Fatalf("operation result = %+v", res)
	}
	if _, _, id, _ := ff.last(t).snapshot(); id != planID {
		t.Fatalf("operation planId = %q", id)
	}

	m, _ = navSyncCall(t, c, 17, RequestNavSyncHistory, map[string]any{"workspaceUri": ws, "limit": 5})
	hist := navSyncDecode[[]navsync.Result](t, m)
	if len(hist) != 1 || hist[0].OperationID != "op-1" {
		t.Fatalf("history = %+v", hist)
	}
	if _, _, _, limit := ff.last(t).snapshot(); limit != 5 {
		t.Fatalf("history limit = %d, want 5", limit)
	}
	shutdownNavTestClient(t, c)
}

func TestNavSyncErrorsOtherRootUnknownPlanAndInvalid(t *testing.T) {
	root := navSyncRepo(t, "enu")
	other := navSyncRepo(t, "enu")
	factoryErr := &navsync.Error{Code: i18n.NavSyncCodeNotFound, Message: "raw"}
	ff := &navSyncFakeFactory{make: func() *navSyncFake {
		return &navSyncFake{err: factoryErr}
	}}
	c := startServer(t, func(s *Server) { s.navSync.factory = ff.factory })
	initNavSyncClient(t, c, root, false)
	ws := PathToFileURI(root)

	m, _ := navSyncCall(t, c, 20, RequestNavSyncStatus, map[string]any{"workspaceUri": PathToFileURI(other)})
	expectNavSyncError(t, m, i18n.NavSyncCodeAccessDenied, "enu")
	if ff.count() != 0 {
		t.Fatalf("outside workspace created %d services, want 0", ff.count())
	}

	for i, params := range []map[string]any{
		{},
		{"workspaceUri": ws},
		{"workspaceUri": ws, "key": map[string]any{"type": "Nope", "id": 1}},
		{"workspaceUri": ws, "limit": -1},
		{"workspaceUri": ws, "planId": ""},
	} {
		method := RequestNavSyncStatus
		if i == 1 {
			method = RequestNavSyncPlan
		} else if i == 2 {
			method = RequestNavSyncDiff
		} else if i == 3 {
			method = RequestNavSyncHistory
		} else if i == 4 {
			method = RequestNavSyncApply
		}
		m, _ = navSyncCall(t, c, 21+i, method, params)
		expectNavSyncError(t, m, i18n.NavSyncCodeInvalidRequest, "enu")
	}

	planID := strings.Repeat("c", 32)
	m, _ = navSyncCall(t, c, 30, RequestNavSyncApply, map[string]any{"workspaceUri": ws, "planId": planID})
	expectNavSyncError(t, m, i18n.NavSyncCodeNotFound, "enu")
	if ff.count() != 1 {
		t.Fatalf("apply service count = %d, want 1", ff.count())
	}
	m, _ = navSyncCall(t, c, 31, RequestNavSyncOperation, map[string]any{"workspaceUri": ws, "planId": "missing"})
	expectNavSyncError(t, m, i18n.NavSyncCodeNotFound, "enu")
	shutdownNavTestClient(t, c)
}

func TestNavSyncDiagnosticsRespectWorktree(t *testing.T) {
	root, other := t.TempDir(), t.TempDir()
	step := navsync.Step{Key: finsql.ObjectKey{Type: "Codeunit", ID: 50100}, Path: "obj.txt"}
	doc := DocumentSnapshot{Text: finsqlTestObject, Path: filepath.Join(other, step.Path)}
	if navSyncStepMatches(root, step, doc) {
		t.Fatal("diagnostics crossed workspace boundary")
	}
	doc.Path = filepath.Join(root, "other.txt")
	if navSyncStepMatches(root, step, doc) {
		t.Fatal("ignored explicit path")
	}
	doc.Path = filepath.Join(root, step.Path)
	if !navSyncStepMatches(root, step, doc) {
		t.Fatal("expected target document")
	}
}

func TestNavSyncGuardDirtyAndOpenDocuments(t *testing.T) {
	root := navSyncRepo(t, "enu")
	ws := PathToFileURI(root)
	affected := filepath.Join(root, "c50000 - Demo.txt")
	unrelated := filepath.Join(root, "c50001 - Other.txt")
	disk := navSyncObject("Codeunit", 50000, "Demo")
	unrelatedDisk := navSyncObject("Codeunit", 50001, "Other")
	navSyncWriteFile(t, affected, disk)
	navSyncWriteFile(t, unrelated, unrelatedDisk)

	ff := &navSyncFakeFactory{make: func() *navSyncFake {
		f := &navSyncFake{}
		f.onList = func(_ context.Context, _ navsync.Request) error {
			if err := f.opts.Guard(affected); err != nil {
				return &navsync.Error{Code: i18n.NavSyncCodeUnsavedDocument, Message: "raw"}
			}
			return nil
		}
		return f
	}}
	c := startServer(t, func(s *Server) { s.navSync.factory = ff.factory })
	initNavSyncClient(t, c, root, false)
	req := navsync.Request{Mode: navsync.Import, AllEligible: true}
	list := func(id int, dirty []string) clientMessage {
		params := map[string]any{"workspaceUri": ws, "request": req}
		if dirty != nil {
			params["dirtyUris"] = dirty
		}
		m, _ := navSyncCall(t, c, id, RequestNavSyncList, params)
		return m
	}

	m := list(40, []string{PathToFileURI(affected)})
	expectNavSyncError(t, m, i18n.NavSyncCodeUnsavedDocument, "enu")

	m = list(41, nil)
	if m.Error != nil {
		t.Fatalf("clean closed file rejected: %+v", m.Error)
	}

	uri := PathToFileURI(affected)
	sendDidOpen(t, c, uri, disk+"// unsaved")
	m = list(42, nil)
	expectNavSyncError(t, m, i18n.NavSyncCodeUnsavedDocument, "enu")

	c.notify("textDocument/didClose", DidCloseTextDocumentParams{TextDocument: TextDocumentIdentifier{URI: uri}})
	sendDidOpen(t, c, uri, "\uFEFF"+strings.ReplaceAll(disk, "\n", "\r\n"))
	m = list(43, nil)
	if m.Error != nil {
		t.Fatalf("CRLF/BOM equivalent buffer rejected: %+v", m.Error)
	}

	otherURI := PathToFileURI(unrelated)
	sendDidOpen(t, c, otherURI, unrelatedDisk+"// dirty")
	m = list(44, nil)
	if m.Error != nil {
		t.Fatalf("unrelated dirty document blocked affected file: %+v", m.Error)
	}

	c.notify("textDocument/didClose", DidCloseTextDocumentParams{TextDocument: TextDocumentIdentifier{URI: uri}})
	c.notify("textDocument/didClose", DidCloseTextDocumentParams{TextDocument: TextDocumentIdentifier{URI: otherURI}})
	m = list(45, []string{PathToFileURI(unrelated)})
	if m.Error != nil {
		t.Fatalf("unrelated dirtyUri blocked affected file: %+v", m.Error)
	}
	shutdownNavTestClient(t, c)
}

func TestNavSyncProgressAndCancellation(t *testing.T) {
	root := navSyncRepo(t, "enu")
	ws := PathToFileURI(root)

	t.Run("progress", func(t *testing.T) {
		ff := &navSyncFakeFactory{make: func() *navSyncFake {
			f := &navSyncFake{plan: navsync.Plan{PlanID: "p1"}}
			f.onPlan = func(_ context.Context, _ navsync.Request) error {
				f.opts.Progress(1, 2, finsql.ObjectKey{Type: "Codeunit", ID: 50000}, "plan")
				return nil
			}
			return f
		}}
		c := startServer(t, func(s *Server) { s.navSync.factory = ff.factory })
		initNavSyncClient(t, c, root, true)
		c.request(50, RequestNavSyncPlan, map[string]any{
			"workspaceUri": ws,
			"request":      navsync.Request{Mode: navsync.Import, AllEligible: true},
		})
		token, begin := recvProgress(t, c)
		if begin["kind"] != "begin" || begin["title"] != "NAV Sync: plan" {
			t.Fatalf("begin = %v", begin)
		}
		reportToken, report := recvProgress(t, c)
		if reportToken != token || report["kind"] != "report" || report["percentage"] != float64(50) || !strings.Contains(fmt.Sprint(report["message"]), "plan Codeunit 50000") {
			t.Fatalf("report = token %v value %v", reportToken, report)
		}
		endToken, end := recvProgress(t, c)
		if endToken != token || end["kind"] != "end" || end["message"] != "done" {
			t.Fatalf("end = token %v value %v", endToken, end)
		}
		m := c.recv()
		if string(m.ID) != "50" || m.Error != nil {
			t.Fatalf("plan response = id %s error %+v result %s", m.ID, m.Error, m.Result)
		}
		shutdownNavTestClient(t, c)
	})

	t.Run("cancel", func(t *testing.T) {
		started := make(chan struct{})
		ff := &navSyncFakeFactory{make: func() *navSyncFake {
			f := &navSyncFake{}
			f.onPlan = func(ctx context.Context, _ navsync.Request) error {
				close(started)
				<-ctx.Done()
				return ctx.Err()
			}
			return f
		}}
		c := startServer(t, func(s *Server) { s.navSync.factory = ff.factory })
		initNavSyncClient(t, c, root, true)
		c.request(51, RequestNavSyncPlan, map[string]any{
			"workspaceUri": ws,
			"request":      navsync.Request{Mode: navsync.Import, AllEligible: true},
		})
		_, begin := recvProgress(t, c)
		if begin["kind"] != "begin" {
			t.Fatalf("begin = %v", begin)
		}
		select {
		case <-started:
		case <-time.After(waitTimeout):
			t.Fatal("plan handler did not start")
		}
		c.notify("$/cancelRequest", map[string]any{"id": 51})
		var sawEnd bool
		for {
			m := c.recv()
			if m.Method == "$/progress" {
				var params struct {
					Value map[string]any `json:"value"`
				}
				if err := json.Unmarshal(m.Params, &params); err != nil {
					t.Fatal(err)
				}
				if params.Value["kind"] == "end" {
					if params.Value["message"] != "cancelled" {
						t.Fatalf("progress end = %v", params.Value)
					}
					sawEnd = true
				}
				continue
			}
			if string(m.ID) == "51" {
				if m.Error == nil || m.Error.Code != CodeRequestCancelled {
					t.Fatalf("cancel response = %+v", m.Error)
				}
				break
			}
		}
		if !sawEnd {
			t.Fatal("cancel did not end progress")
		}
		m, _ := navSyncCall(t, c, 52, RequestNavSyncStatus, map[string]any{"workspaceUri": ws})
		_ = navSyncDecode[navsync.Status](t, m)
		shutdownNavTestClient(t, c)
	})
}

func navSyncPublishedDiagnostics(t *testing.T, msgs []clientMessage, uri string) ([]LSPDiagnostic, bool) {
	t.Helper()
	var out []LSPDiagnostic
	found := false
	for _, m := range msgs {
		if m.Method != "textDocument/publishDiagnostics" {
			continue
		}
		var p PublishDiagnosticsParams
		if err := json.Unmarshal(m.Params, &p); err != nil {
			t.Fatal(err)
		}
		if CanonicalURI(p.URI) != CanonicalURI(uri) {
			continue
		}
		out = p.Diagnostics
		found = true
	}
	return out, found
}

func TestNavSyncApplyRefreshesStatusesAndProblems(t *testing.T) {
	root := navSyncRepo(t, "enu")
	restorePath := filepath.Join(root, "c50000 - Demo.txt")
	importPath := filepath.Join(root, "c50002 - Import.txt")
	otherPath := filepath.Join(root, "c50001 - Other.txt")
	restoreText := navSyncObject("Codeunit", 50000, "Demo")
	importText := navSyncObject("Codeunit", 50002, "Import")
	otherText := navSyncObject("Codeunit", 50001, "Other")
	navSyncWriteFile(t, restorePath, restoreText)
	navSyncWriteFile(t, importPath, importText)
	navSyncWriteFile(t, otherPath, otherText)

	planID := strings.Repeat("d", 32)
	result := navsync.Result{
		SchemaVersion: 1, OperationID: planID, PlanID: planID, Status: "needsReview", Succeeded: 0, Failed: 2,
		Steps: []navsync.Step{
			{
				Key: finsql.ObjectKey{Type: "Codeunit", ID: 50000}, Path: "c50000 - Demo.txt", Action: "restore",
				Compile: "failed", Diagnostics: []finsql.Diagnostic{{Message: "base restore error", Severity: "error", Line: 999, Start: -1, End: -1}},
			},
			{
				Key: finsql.ObjectKey{Type: "Codeunit", ID: 50002}, Path: "c50002 - Import.txt", Action: "import",
				Import: "ok", Compile: "failed", Diagnostics: []finsql.Diagnostic{{Message: "import compile error", Severity: "error", Line: 2, Start: -1, End: -1}},
			},
		},
	}
	ff := &navSyncFakeFactory{make: func() *navSyncFake {
		return &navSyncFake{result: result}
	}}

	var mu sync.Mutex
	rowVersion, dbDate := "0001", "2026-01-01"
	query := func(context.Context, config.FinsqlConfig) (map[finsql.ObjectKey]finsql.ObjectStatus, error) {
		mu.Lock()
		defer mu.Unlock()
		out := map[finsql.ObjectKey]finsql.ObjectStatus{}
		for i, id := range []int{50000, 50001, 50002} {
			out[finsql.ObjectKey{Type: "Codeunit", ID: id}] = finsql.ObjectStatus{
				Type: "Codeunit", ID: id, Name: "Obj", Compiled: true, RowVersion: rowVersion, Date: dbDate, Time: fmt.Sprintf("10:0%d:00", i),
			}
		}
		return out, nil
	}
	export := func(_ context.Context, _ config.FinsqlConfig, _, _, _ string, id int) (string, error) {
		switch id {
		case 50000:
			return restoreText, nil
		case 50002:
			return importText, nil
		default:
			return otherText, nil
		}
	}
	c, srv := startNavTestServer(t, root, configuredTestFinsql(), func(s *Server) {
		s.navSync.factory = ff.factory
		s.navStatus.SetQueryFunc(query)
		s.navStatus.SetExportFunc(export)
	})
	initNavTestClient(t, c, root, false)
	restoreURI := PathToFileURI(restorePath)
	importURI := PathToFileURI(importPath)
	otherURI := PathToFileURI(otherPath)
	for _, doc := range []struct{ uri, text string }{{restoreURI, restoreText}, {importURI, importText}, {otherURI, otherText}} {
		sendDidOpen(t, c, doc.uri, doc.text)
	}
	allInitial := func(msgs []clientMessage, seen map[string]bool) {
		for _, m := range msgs {
			if m.Method != NotificationNavObjectStatus {
				continue
			}
			var n NavObjectStatusNotification
			if json.Unmarshal(m.Params, &n) == nil && n.DBDate == "2026-01-01" {
				seen[CanonicalURI(n.URI)] = true
			}
		}
	}
	seen := map[string]bool{}
	for len(seen) < 3 {
		m := c.recv()
		allInitial([]clientMessage{m}, seen)
	}

	mu.Lock()
	rowVersion, dbDate = "0002", "2026-01-02"
	mu.Unlock()

	resp, side := navSyncCall(t, c, 60, RequestNavSyncApply, map[string]any{"workspaceUri": PathToFileURI(root), "planId": planID})
	res := navSyncDecode[navsync.Result](t, resp)
	if res.OperationID != planID || res.Status != "needsReview" || len(res.Steps) != 2 {
		t.Fatalf("apply result = %+v", res)
	}
	srv.navStatus.WaitIdle()
	updated := map[string]bool{}
	collectStatuses := func(msgs []clientMessage) {
		for _, m := range msgs {
			if m.Method != NotificationNavObjectStatus {
				continue
			}
			var n NavObjectStatusNotification
			if json.Unmarshal(m.Params, &n) == nil && n.DBDate == "2026-01-02" {
				updated[CanonicalURI(n.URI)] = true
			}
		}
	}
	collectStatuses(side)
	for len(updated) < 3 {
		m := c.recv()
		collectStatuses([]clientMessage{m})
	}

	restoreDiags, restorePublished := navSyncPublishedDiagnostics(t, side, restoreURI)
	if !restorePublished {
		t.Fatal("restore document diagnostics were not refreshed")
	}
	for _, d := range restoreDiags {
		if strings.Contains(d.Message, "base restore error") || (d.Source == "finsql" && d.Range.Start.Line >= 100) {
			t.Fatalf("restore diagnostic leaked false coordinates: %+v", d)
		}
	}
	importDiags, importPublished := navSyncPublishedDiagnostics(t, side, importURI)
	if !importPublished {
		t.Fatal("import document diagnostics were not refreshed")
	}
	found := false
	for _, d := range importDiags {
		if d.Source == "finsql" && d.Message == "Compilation error: import compile error" && d.Range.Start.Line == 1 {
			found = true
		}
	}
	if !found {
		t.Fatalf("import diagnostics = %+v, want mapped compile error on line 1", importDiags)
	}
	otherDiags, _ := navSyncPublishedDiagnostics(t, side, otherURI)
	for _, d := range otherDiags {
		if strings.Contains(d.Message, "base restore error") || strings.Contains(d.Message, "import compile error") {
			t.Fatalf("unrelated document received foreign diagnostic: %+v", d)
		}
	}
	for _, uri := range []string{restoreURI, importURI, otherURI} {
		if !updated[CanonicalURI(uri)] {
			t.Fatalf("status was not refreshed for %s; updated=%v", uri, updated)
		}
	}
	shutdownNavTestClient(t, c)
}

func navSyncCommonDir(t *testing.T, root string) string {
	t.Helper()
	common := strings.TrimSpace(navSyncGit(t, root, "rev-parse", "--git-common-dir"))
	if !filepath.IsAbs(common) {
		common = filepath.Join(root, common)
	}
	resolved, err := filepath.EvalSymlinks(common)
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Clean(resolved)
}

func writeNavSyncState(t *testing.T, root string, fin config.FinsqlConfig, branches ...string) {
	t.Helper()
	dir, err := navlock.DataDir()
	if err != nil {
		t.Fatal(err)
	}
	common := navSyncCommonDir(t, root)
	objects := map[string]any{}
	for i, branch := range branches {
		k := finsql.ObjectKey{Type: "Codeunit", ID: 50100 + i}
		objects[fmt.Sprintf("%s-%d", k.Type, k.ID)] = map[string]any{
			"Key": k, "Branch": branch, "Repository": common, "Worktree": root,
			"Commit": strings.Repeat("0", 40), "Source": "import",
			"DBHash": "", "RowVersion": "0001", "Modified": false, "Compiled": true,
		}
	}
	data, err := json.Marshal(map[string]any{
		"Version": 1, "Revision": 1, "Active": "",
		"Objects": objects, "Pairs": map[string]any{},
	})
	if err != nil {
		t.Fatal(err)
	}
	storeDir := filepath.Join(dir, navlock.DatabaseID(fin))
	if err := os.MkdirAll(storeDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(storeDir, "state.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func waitNavSyncShowMessage(t *testing.T, c *testClient) (int, string) {
	t.Helper()
	for {
		m := c.recv()
		if m.Method != "window/showMessage" {
			continue
		}
		var p struct {
			Type    int    `json:"type"`
			Message string `json:"message"`
		}
		if err := json.Unmarshal(m.Params, &p); err != nil {
			t.Fatal(err)
		}
		return p.Type, p.Message
	}
}

func TestNavSyncCompileOnSaveSuppressedOnMixedOrOtherBranch(t *testing.T) {
	fake := buildFakeFinsql(t)
	for _, tc := range []struct {
		name     string
		branches []string
	}{
		{"other branch", []string{"other"}},
		{"mixed", []string{"feature", "other"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			isolateNavLockDataDir(t)
			root := navSyncRepo(t, "enu")
			path := filepath.Join(root, "Codeunit50100.txt")
			navSyncWriteFile(t, path, finsqlTestObject)
			tmp := t.TempDir()
			scenarioPath := filepath.Join(tmp, "scenario.json")
			eventLog := filepath.Join(tmp, "events.log")
			writeFinsqlScenario(t, scenarioPath, finsqlFakeScenario{})
			t.Setenv("PREREVIEWCAL_FINSQL", fake)
			t.Setenv("FINSQL_FAKE_SCENARIO", scenarioPath)
			t.Setenv("FINSQL_FAKE_EVENTLOG", eventLog)

			fin := configuredTestFinsql()
			fin.CompileOnSave = true
			c, _ := startNavTestServer(t, root, fin, func(s *Server) {
				s.navStatus.SetQueryFunc(func(context.Context, config.FinsqlConfig) (map[finsql.ObjectKey]finsql.ObjectStatus, error) {
					return map[finsql.ObjectKey]finsql.ObjectStatus{}, nil
				})
			})
			initNavTestClient(t, c, root, false)
			writeNavSyncState(t, root, fin, tc.branches...)
			uri := PathToFileURI(path)
			sendDidOpen(t, c, uri, finsqlTestObject)
			c.notify("textDocument/didSave", DidSaveTextDocumentParams{TextDocument: TextDocumentIdentifier{URI: uri}})
			kind, msg := waitNavSyncShowMessage(t, c)
			if kind != DiagnosticSeverityWarning {
				t.Fatalf("warning type = %d, want %d", kind, DiagnosticSeverityWarning)
			}
			if want := i18n.Format(config.DefaultLanguage, i18n.MsgNavSyncSaveBlocked); msg != want {
				t.Fatalf("warning message = %q, want %q", msg, want)
			}
			if data, err := os.ReadFile(eventLog); err == nil && strings.Contains(string(data), "start importobjects") {
				t.Fatalf("compileOnSave ran despite deployment mismatch: %s", data)
			}
			if got, err := os.ReadFile(path); err != nil || string(got) != finsqlTestObject {
				t.Fatalf("disk changed after suppressed compileOnSave: %q %v", got, err)
			}
			shutdownNavTestClient(t, c)
		})
	}
}

func TestNavSyncCompileOnSaveRechecksAfterNavLockWait(t *testing.T) {
	isolateNavLockDataDir(t)
	fake := buildFakeFinsql(t)
	root := navSyncRepo(t, "enu")
	path := filepath.Join(root, "Codeunit50100.txt")
	navSyncWriteFile(t, path, finsqlTestObject)
	tmp := t.TempDir()
	scenarioPath := filepath.Join(tmp, "scenario.json")
	eventLog := filepath.Join(tmp, "events.log")
	writeFinsqlScenario(t, scenarioPath, finsqlFakeScenario{})
	t.Setenv("PREREVIEWCAL_FINSQL", fake)
	t.Setenv("FINSQL_FAKE_SCENARIO", scenarioPath)
	t.Setenv("FINSQL_FAKE_EVENTLOG", eventLog)

	fin := configuredTestFinsql()
	fin.CompileOnSave = true
	fin.TimeoutSeconds = 10
	c, _ := startNavTestServer(t, root, fin, func(s *Server) {
		s.navStatus.SetQueryFunc(func(context.Context, config.FinsqlConfig) (map[finsql.ObjectKey]finsql.ObjectStatus, error) {
			return map[finsql.ObjectKey]finsql.ObjectStatus{}, nil
		})
	})
	initNavSyncClient(t, c, root, true)
	writeNavSyncState(t, root, fin, "feature")
	helperCfg := fin
	helperCfg.TimeoutSeconds = 30
	helper := startLSPLockHelper(t, helperCfg, root, root)
	defer helper.stop()

	uri := PathToFileURI(path)
	sendDidOpen(t, c, uri, finsqlTestObject)
	c.notify("textDocument/didSave", DidSaveTextDocumentParams{TextDocument: TextDocumentIdentifier{URI: uri}})
	var compileToken any
	for compileToken == nil {
		m := c.recv()
		if m.Method != "$/progress" {
			continue
		}
		var params struct {
			Token any            `json:"token"`
			Value map[string]any `json:"value"`
		}
		if err := json.Unmarshal(m.Params, &params); err != nil {
			t.Fatal(err)
		}
		if params.Value["kind"] == "begin" && params.Value["title"] == finsqlCompileTitle {
			compileToken = params.Token
		}
	}
	writeNavSyncState(t, root, fin, "other")
	helper.stop()
	var sawEnd, sawWarning bool
	for !(sawEnd && sawWarning) {
		m := c.recv()
		switch m.Method {
		case "$/progress":
			var params struct {
				Token any            `json:"token"`
				Value map[string]any `json:"value"`
			}
			if err := json.Unmarshal(m.Params, &params); err != nil {
				t.Fatal(err)
			}
			if params.Token == compileToken && params.Value["kind"] == "end" {
				if params.Value["message"] != "cancelled" {
					t.Fatalf("progress end = %v", params.Value)
				}
				sawEnd = true
			}
		case "window/showMessage":
			var p struct {
				Type int `json:"type"`
			}
			if err := json.Unmarshal(m.Params, &p); err != nil {
				t.Fatal(err)
			}
			if p.Type != DiagnosticSeverityWarning {
				t.Fatalf("warning type = %d", p.Type)
			}
			sawWarning = true
		}
	}
	if data, err := os.ReadFile(eventLog); err == nil && strings.Contains(string(data), "start importobjects") {
		t.Fatalf("compileOnSave ran after deployment changed while waiting for lock: %s", data)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != finsqlTestObject {
		t.Fatalf("disk changed after suppressed compileOnSave: %q %v", got, err)
	}
	shutdownNavTestClient(t, c)
}

func TestNavSyncCompileOnSaveUnchangedWithoutHistory(t *testing.T) {
	isolateNavLockDataDir(t)
	fake := buildFakeFinsql(t)
	root := navSyncRepo(t, "enu")
	path := filepath.Join(root, "Codeunit50100.txt")
	navSyncWriteFile(t, path, finsqlTestObject)
	tmp := t.TempDir()
	scenarioPath := filepath.Join(tmp, "scenario.json")
	eventLog := filepath.Join(tmp, "events.log")
	writeFinsqlScenario(t, scenarioPath, finsqlFakeScenario{})
	t.Setenv("PREREVIEWCAL_FINSQL", fake)
	t.Setenv("FINSQL_FAKE_SCENARIO", scenarioPath)
	t.Setenv("FINSQL_FAKE_EVENTLOG", eventLog)

	fin := configuredTestFinsql()
	fin.CompileOnSave = true
	query := func(context.Context, config.FinsqlConfig) (map[finsql.ObjectKey]finsql.ObjectStatus, error) {
		return map[finsql.ObjectKey]finsql.ObjectStatus{
			{Type: "Codeunit", ID: 50100}: {Type: "Codeunit", ID: 50100, Compiled: true, RowVersion: "0001"},
		}, nil
	}
	c, srv := startNavTestServer(t, root, fin, func(s *Server) {
		s.navStatus.SetQueryFunc(query)
		s.navStatus.SetExportFunc(func(context.Context, config.FinsqlConfig, string, string, string, int) (string, error) {
			return finsqlAutoExportEdited, nil
		})
	})
	initNavTestClient(t, c, root, false)
	uri := PathToFileURI(path)
	sendDidOpen(t, c, uri, finsqlTestObject)
	c.notify("textDocument/didSave", DidSaveTextDocumentParams{TextDocument: TextDocumentIdentifier{URI: uri}})
	_, seen := waitForNavStatus(t, c, func(n NavObjectStatusNotification) bool {
		return CanonicalURI(n.URI) == CanonicalURI(uri) && n.SyncState == "match"
	})
	for _, m := range seen {
		if m.Method == "window/showMessage" {
			t.Fatalf("unexpected deployment warning without history: %s", m.Params)
		}
	}
	srv.navStatus.WaitIdle()
	data, err := os.ReadFile(path)
	if err != nil || string(data) != finsqlAutoExportEdited {
		t.Fatalf("disk after auto-export = %q (%v), want edited export", data, err)
	}
	if data, err := os.ReadFile(eventLog); err != nil || !strings.Contains(string(data), "start importobjects") {
		t.Fatalf("compileOnSave did not run without history: %q %v", data, err)
	}
	shutdownNavTestClient(t, c)
}

func TestNavSyncAfterApplyInvalidatesCacheWithNoOpenDocuments(t *testing.T) {
	root := t.TempDir()
	fin := configuredTestFinsql()
	srv := newFinsqlTestServer(t, root, fin)
	t.Cleanup(srv.navStatus.Stop)

	srv.navStatus.mu.Lock()
	srv.navStatus.dbCaches["db"] = &navDBCache{hasData: true, objects: map[finsql.ObjectKey]finsql.ObjectStatus{}}
	srv.navStatus.docStates["file:///x"] = &navDocState{}
	srv.navStatus.mu.Unlock()

	ctrl := NewNavSyncController(srv)
	ctrl.afterApply(navSyncContext{root: root}, navsync.Result{})

	srv.navStatus.mu.Lock()
	defer srv.navStatus.mu.Unlock()
	if len(srv.navStatus.dbCaches) != 0 {
		t.Fatalf("dbCaches = %v, want invalidated even with 0 open documents", srv.navStatus.dbCaches)
	}
	if len(srv.navStatus.docStates) != 0 {
		t.Fatalf("docStates = %v, want cleared even with 0 open documents", srv.navStatus.docStates)
	}
}

func TestNavSyncHandleApplyRejectsMalformedPlanIDFast(t *testing.T) {
	root := navSyncRepo(t, "enu")
	ff := &navSyncFakeFactory{make: func() *navSyncFake {
		return &navSyncFake{result: navsync.Result{Status: "succeeded"}}
	}}
	c := startServer(t, func(s *Server) { s.navSync.factory = ff.factory })
	initNavSyncClient(t, c, root, true)
	ws := PathToFileURI(root)

	for i, bad := range []string{"missing", strings.Repeat("A", 32), strings.Repeat("g", 32), strings.Repeat("a", 31)} {
		m, _ := navSyncCall(t, c, 70+i, RequestNavSyncApply, map[string]any{"workspaceUri": ws, "planId": bad})
		expectNavSyncError(t, m, i18n.NavSyncCodeNotFound, "enu")
	}
	if ff.count() != 0 {
		t.Fatalf("malformed planId created %d services, want 0 (must fail before Apply/navlock)", ff.count())
	}
	shutdownNavTestClient(t, c)
}

func TestNavSyncFallbackLanguageSearchesAllRoots(t *testing.T) {
	root0 := t.TempDir() // no .prereviewcal.json
	root1 := t.TempDir() // only this root has a config file
	if err := os.WriteFile(filepath.Join(root1, ".prereviewcal.json"), []byte(`{"language":"rus"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	srv := NewServer(io.Discard, nil)
	srv.mu.Lock()
	srv.workspaceFolders = []string{root0, root1}
	srv.workspaceRoot = ""
	srv.mu.Unlock()
	t.Cleanup(srv.navStatus.Stop)
	t.Cleanup(srv.finsql.Stop)

	ctrl := NewNavSyncController(srv)
	if got := ctrl.fallbackLanguage(); got != config.LanguageRUS {
		t.Fatalf("fallbackLanguage = %q, want %q (from roots[1])", got, config.LanguageRUS)
	}
}

func TestNavSyncFailMapsInnerDeadlineToLocalized(t *testing.T) {
	err := navSyncFail(context.Background(), context.DeadlineExceeded, "rus")
	var rerr *ResponseError
	if !errors.As(err, &rerr) {
		t.Fatalf("navSyncFail deadline = %T %v, want *ResponseError", err, err)
	}
	if rerr.Code != CodeInvalidParams {
		t.Fatalf("code = %d, want %d", rerr.Code, CodeInvalidParams)
	}
	if want := i18n.NavSyncMessage("rus", i18n.NavSyncCodeUnknown); rerr.Message != want {
		t.Fatalf("message = %q, want %q", rerr.Message, want)
	}
	if got := navSyncFail(context.Background(), context.Canceled, "rus"); got != context.Canceled {
		t.Fatalf("navSyncFail canceled = %v, want raw context.Canceled", got)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got := navSyncFail(ctx, context.DeadlineExceeded, "rus"); got != context.DeadlineExceeded {
		t.Fatalf("navSyncFail deadline with cancelled ctx = %v, want raw DeadlineExceeded", got)
	}
}
