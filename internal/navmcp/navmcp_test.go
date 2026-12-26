package navmcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"prereviewcal/internal/finsql"
	"prereviewcal/internal/navsync"
)

const (
	initReq    = `{"jsonrpc":"2.0","id":"i","method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`
	initDone   = `{"jsonrpc":"2.0","method":"notifications/initialized"}`
	planA      = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	planB      = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	modernMeta = `"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}`
)

// readNames are the tools every access level lists.
var readNames = []string{
	"nav_get_status", "nav_list_branch_changes", "nav_list_modified", "nav_list_uncompiled",
	"nav_get_object", "nav_diff_object", "nav_compare_branch", "nav_get_operation",
	"nav_get_diagnostics", "nav_get_history", "nav_plan_sync",
}

// fakeCore replaces the NAV database and filesystem-facing core for protocol tests.
// Real core behavior is covered by run_test.go on a temporary Git repository.
type fakeCore struct {
	mu      sync.Mutex
	calls   []string
	plans   map[string]navsync.Plan
	ops     map[string]navsync.Result
	list    navsync.Plan
	result  navsync.Result
	history []navsync.Result
	diff    navsync.Diff

	applyErr error
	opErr    error
	onPlan   func(context.Context) error
	onApply  func(context.Context) error
}

var _ core = (*fakeCore)(nil)

func (f *fakeCore) record(call string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, call)
}

func (f *fakeCore) count(prefix string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if strings.HasPrefix(c, prefix) {
			n++
		}
	}
	return n
}

func (f *fakeCore) Status(context.Context) (navsync.Status, error) {
	f.record("Status")
	return navsync.Status{SchemaVersion: 1, Branch: "feature", BaseRef: "master", Database: "NAV"}, nil
}

func (f *fakeCore) List(_ context.Context, r navsync.Request) (navsync.Plan, error) {
	f.record("List:" + r.Mode)
	return f.list, nil
}

func (f *fakeCore) Plan(ctx context.Context, r navsync.Request) (navsync.Plan, error) {
	f.record("Plan:" + r.Mode)
	if f.onPlan != nil {
		if err := f.onPlan(ctx); err != nil {
			return navsync.Plan{}, err
		}
	}
	return f.list, nil
}

func (f *fakeCore) Apply(ctx context.Context, id string) (navsync.Result, error) {
	f.record("Apply:" + id)
	if f.onApply != nil {
		if err := f.onApply(ctx); err != nil {
			return navsync.Result{}, err
		}
	}
	return f.result, f.applyErr
}

func (f *fakeCore) GetPlan(id string) (navsync.Plan, error) {
	f.record("GetPlan:" + id)
	p, ok := f.plans[id]
	if !ok {
		return navsync.Plan{}, &navsync.Error{Code: "NOT_FOUND", Message: "not found"}
	}
	return p, nil
}

func (f *fakeCore) Operation(id string) (navsync.Result, error) {
	f.record("Operation:" + id)
	if f.opErr != nil {
		return navsync.Result{}, f.opErr
	}
	if r, ok := f.ops[id]; ok {
		return r, nil
	}
	return navsync.Result{}, &navsync.Error{Code: "NOT_FOUND", Message: "not found"}
}

func (f *fakeCore) History(int) ([]navsync.Result, error) {
	f.record("History")
	return f.history, nil
}

func (f *fakeCore) DiffObject(_ context.Context, k finsql.ObjectKey, _ string) (navsync.Diff, error) {
	f.record("DiffObject")
	d := f.diff
	d.Key = k
	return d, nil
}

// testHost builds a host around core with a temporary workspace and overwrite denied.
func testHost(t *testing.T, access navsync.Access, c core) *host {
	t.Helper()
	return &host{
		t:         trust{lang: "enu", workspace: t.TempDir(), access: access},
		core:      c,
		approvals: approvalStore{dir: t.TempDir()},
		sem:       make(chan struct{}, 1),
	}
}

// session sends the lines to serve and returns every message the server wrote.
func session(t *testing.T, h *host, lines ...string) []map[string]any {
	t.Helper()
	var out bytes.Buffer
	if err := serve(context.Background(), h, strings.NewReader(strings.Join(lines, "\n")+"\n"), &out); err != nil {
		t.Fatal(err)
	}
	return decodeAll(t, out.Bytes())
}

func decodeAll(t *testing.T, data []byte) []map[string]any {
	t.Helper()
	var msgs []map[string]any
	for _, line := range bytes.Split(bytes.TrimSpace(data), []byte("\n")) {
		if len(line) == 0 {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal(line, &m); err != nil {
			t.Fatalf("output line is not JSON %q: %v", line, err)
		}
		if m["jsonrpc"] != "2.0" {
			t.Fatalf("missing jsonrpc 2.0 in %q", line)
		}
		msgs = append(msgs, m)
	}
	return msgs
}

func response(t *testing.T, msgs []map[string]any, id string) map[string]any {
	t.Helper()
	for _, m := range msgs {
		if m["id"] == id {
			return m
		}
	}
	t.Fatalf("no response for id %q in %v", id, msgs)
	return nil
}

// toolResult returns structuredContent and isError of a tools/call response.
func toolResult(t *testing.T, msgs []map[string]any, id string) (map[string]any, bool) {
	t.Helper()
	res, ok := response(t, msgs, id)["result"].(map[string]any)
	if !ok {
		t.Fatalf("response %q has no result: %v", id, msgs)
	}
	sc, _ := res["structuredContent"].(map[string]any)
	return sc, res["isError"] == true
}

func call(id, name, args string) string {
	return fmt.Sprintf(`{"jsonrpc":"2.0","id":%q,"method":"tools/call","params":{"name":%q,"arguments":%s}}`, id, name, args)
}

func toolNames(t *testing.T, msgs []map[string]any, id string) []string {
	t.Helper()
	res := response(t, msgs, id)["result"].(map[string]any)
	var names []string
	for _, tool := range res["tools"].([]any) {
		names = append(names, tool.(map[string]any)["name"].(string))
	}
	return names
}

func TestToolVisibilityFollowsAccess(t *testing.T) {
	want := map[navsync.Access][]string{
		navsync.ReadOnly:     readNames,
		navsync.ExportAccess: append(append([]string{}, readNames...), "nav_apply_plan"),
		navsync.WriteAccess:  append(append([]string{}, readNames...), "nav_apply_plan", "nav_compile"),
		navsync.Full:         append(append([]string{}, readNames...), "nav_apply_plan", "nav_compile"),
	}
	for access, names := range want {
		h := testHost(t, access, &fakeCore{})
		msgs := session(t, h, initReq, initDone, `{"jsonrpc":"2.0","id":"l","method":"tools/list"}`)
		got := toolNames(t, msgs, "l")
		if fmt.Sprint(got) != fmt.Sprint(names) {
			t.Errorf("access %v: tools %v, want %v", access, got, names)
		}
	}
}

func TestLegacyHandshakeOrder(t *testing.T) {
	h := testHost(t, navsync.ReadOnly, &fakeCore{})
	msgs := session(t, h, `{"jsonrpc":"2.0","id":"l","method":"tools/list"}`)
	if e := response(t, msgs, "l")["error"].(map[string]any); e["code"] != float64(errInvalidReq) {
		t.Fatalf("tools/list before initialize: %v", e)
	}

	h = testHost(t, navsync.ReadOnly, &fakeCore{})
	msgs = session(t, h,
		`{"jsonrpc":"2.0","id":"i","method":"initialize","params":{"protocolVersion":"1900-01-01"}}`,
		`{"jsonrpc":"2.0","id":"i2","method":"initialize","params":{"protocolVersion":"2025-11-25"}}`,
		`{"jsonrpc":"2.0","id":"l","method":"tools/list"}`,
		initDone,
		`{"jsonrpc":"2.0","id":"l2","method":"tools/list"}`,
	)
	if got := response(t, msgs, "i")["result"].(map[string]any)["protocolVersion"]; got != legacyVersion {
		t.Fatalf("unsupported request must get the supported version, got %v", got)
	}
	if response(t, msgs, "i2")["error"] == nil {
		t.Fatal("second initialize must fail")
	}
	if response(t, msgs, "l")["error"] == nil {
		t.Fatal("tools/list before notifications/initialized must fail")
	}
	if len(toolNames(t, msgs, "l2")) == 0 {
		t.Fatal("tools/list after initialized must succeed")
	}
}

func TestModernRevisionIsStateless(t *testing.T) {
	h := testHost(t, navsync.ReadOnly, &fakeCore{})
	msgs := session(t, h,
		`{"jsonrpc":"2.0","id":"d","method":"server/discover","params":{}}`,
		`{"jsonrpc":"2.0","id":"l","method":"tools/list","params":{`+modernMeta+`}}`,
		`{"jsonrpc":"2.0","id":"p","method":"ping"}`,
		`{"jsonrpc":"2.0","id":"v","method":"tools/list","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"1900-01-01","io.modelcontextprotocol/clientCapabilities":{}}}}`,
		`{"jsonrpc":"2.0","id":"c","method":"tools/list","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28"}}}`,
	)
	disc := response(t, msgs, "d")["result"].(map[string]any)
	if fmt.Sprint(disc["supportedVersions"]) != "[2026-07-28]" || disc["resultType"] != "complete" {
		t.Fatalf("discover: %v", disc)
	}
	list := response(t, msgs, "l")["result"].(map[string]any)
	if list["resultType"] != "complete" || list["_meta"] == nil {
		t.Fatalf("modern tools/list must carry resultType and serverInfo: %v", list)
	}
	if len(toolNames(t, msgs, "l")) != len(readNames) {
		t.Fatal("modern tools/list does not match readOnly tools")
	}
	if res := response(t, msgs, "p")["result"]; fmt.Sprint(res) != "map[]" {
		t.Fatalf("ping result %v", res)
	}
	verr := response(t, msgs, "v")["error"].(map[string]any)
	data := verr["data"].(map[string]any)
	if verr["code"] != float64(errUnsupported) || fmt.Sprint(data["supported"]) != "[2026-07-28]" || data["requested"] != "1900-01-01" {
		t.Fatalf("unsupported version error: %v", verr)
	}
	if response(t, msgs, "c")["error"].(map[string]any)["code"] != float64(errInvalidParam) {
		t.Fatal("missing clientCapabilities must be invalid params")
	}
}

func TestProtocolErrors(t *testing.T) {
	h := testHost(t, navsync.ReadOnly, &fakeCore{})
	msgs := session(t, h, initReq, initDone,
		`{bad json`,
		`[{"jsonrpc":"2.0","id":1,"method":"ping"}]`,
		`{"jsonrpc":"2.0","id":"m","method":"resources/read"}`,
		call("h", "nav_apply_plan", `{"planId":"`+planA+`"}`),
		`{"jsonrpc":"2.0","id":null,"method":"ping"}`,
	)
	var noID []float64
	for _, m := range msgs {
		if m["id"] == nil {
			noID = append(noID, m["error"].(map[string]any)["code"].(float64))
		}
	}
	if fmt.Sprint(noID) != fmt.Sprint([]float64{errParse, errInvalidReq, errInvalidReq}) {
		t.Fatalf("errors without request id: %v", noID)
	}
	if e := response(t, msgs, "m")["error"].(map[string]any); e["code"] != float64(errNoMethod) {
		t.Fatalf("unknown method: %v", e)
	}
	if e := response(t, msgs, "h")["error"].(map[string]any); e["code"] != float64(errInvalidParam) {
		t.Fatalf("tool above access level must be unknown: %v", e)
	}
}

func TestCancelledCallGetsNoResponse(t *testing.T) {
	started := make(chan struct{}, 1)
	f := &fakeCore{onPlan: func(ctx context.Context) error {
		started <- struct{}{}
		<-ctx.Done()
		return ctx.Err()
	}}
	h := testHost(t, navsync.ReadOnly, f)
	pr, pw := io.Pipe()
	var out bytes.Buffer
	done := make(chan error, 1)
	go func() { done <- serve(context.Background(), h, pr, &out) }()
	write := func(s string) {
		if _, err := fmt.Fprintln(pw, s); err != nil {
			t.Error(err)
		}
	}
	write(initReq)
	write(initDone)
	write(call("c1", "nav_plan_sync", `{"mode":"importBranch","allEligible":true}`))
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("tool call did not start")
	}
	write(`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":"c1","reason":"test"}}`)
	write(`{"jsonrpc":"2.0","id":"p1","method":"ping"}`)
	pw.Close()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	msgs := decodeAll(t, out.Bytes())
	pinged := false
	for _, m := range msgs {
		if m["id"] == "c1" {
			t.Fatalf("cancelled call was answered: %v", m)
		}
		pinged = pinged || m["id"] == "p1"
	}
	if !pinged {
		t.Fatal("ping was not answered while a call was running")
	}
}

func TestProgressNotificationsUseToken(t *testing.T) {
	f := &fakeCore{}
	h := testHost(t, navsync.ReadOnly, f)
	key := finsql.ObjectKey{Type: "Codeunit", ID: 50000}
	f.onPlan = func(context.Context) error {
		h.progress(0, 2, key, "plan")
		h.progress(1, 2, key, "plan")
		return nil
	}
	msgs := session(t, h, initReq, initDone,
		`{"jsonrpc":"2.0","id":"g","method":"tools/call","params":{"name":"nav_plan_sync","arguments":{"mode":"importBranch","allEligible":true},"_meta":{"progressToken":"tok"}}}`)
	var progress []float64
	for _, m := range msgs {
		if m["method"] != "notifications/progress" {
			continue
		}
		params := m["params"].(map[string]any)
		if params["progressToken"] != "tok" {
			t.Fatalf("progress without request token: %v", m)
		}
		progress = append(progress, params["progress"].(float64))
	}
	if fmt.Sprint(progress) != "[1 2]" {
		t.Fatalf("progress values %v", progress)
	}
	response(t, msgs, "g")
}

func TestUnknownFieldsAreRejectedBeforeCore(t *testing.T) {
	f := &fakeCore{plans: map[string]navsync.Plan{planA: {PlanID: planA}}}
	h := testHost(t, navsync.Full, f)
	msgs := session(t, h, initReq, initDone,
		call("a", "nav_apply_plan", `{"planId":"`+planA+`","approved":true}`),
		call("b", "nav_plan_sync", `{"mode":"importBranch","allEligible":true,"finsqlPath":"C:\\evil.exe"}`),
		call("c", "nav_plan_sync", `{"mode":"runSql","allEligible":true}`),
		call("d", "nav_get_status", `{"sql":"DROP"}`),
		call("e", "nav_compile", `{"planId":"`+planA+`","command":"finsql"}`),
	)
	for _, id := range []string{"a", "b", "c", "d", "e"} {
		sc, isErr := toolResult(t, msgs, id)
		if !isErr || sc["code"] != "INVALID_REQUEST" {
			t.Errorf("call %s: want INVALID_REQUEST error, got %v", id, sc)
		}
	}
	if n := f.count("Apply") + f.count("Plan:") + f.count("GetPlan"); n != 0 {
		t.Fatalf("core was called %d times for rejected arguments: %v", n, f.calls)
	}
}

func TestCompileAndApplyKindGates(t *testing.T) {
	f := &fakeCore{plans: map[string]navsync.Plan{
		planA: {PlanID: planA, Request: navsync.Request{Mode: navsync.Import}, CanApply: true},
		planB: {PlanID: planB, Request: navsync.Request{Mode: navsync.Compile}, CanApply: true},
	}}
	h := testHost(t, navsync.Full, f)
	msgs := session(t, h, initReq, initDone,
		call("c1", "nav_compile", `{"planId":"`+planA+`"}`),
		call("a1", "nav_apply_plan", `{"planId":"`+planB+`"}`),
	)
	if sc, isErr := toolResult(t, msgs, "c1"); !isErr || sc["code"] != "INVALID_REQUEST" {
		t.Fatalf("nav_compile accepted a non-compile plan: %v", sc)
	}
	if sc, isErr := toolResult(t, msgs, "a1"); !isErr || sc["code"] != "INVALID_REQUEST" {
		t.Fatalf("nav_apply_plan accepted a compile plan: %v", sc)
	}
	if f.count("Apply") != 0 {
		t.Fatal("apply ran for a wrong plan kind")
	}
}

func TestPlanViewCountsAndPaging(t *testing.T) {
	var actions []navsync.Action
	for i := 1; i <= 5; i++ {
		actions = append(actions, navsync.Action{Key: finsql.ObjectKey{Type: "Codeunit", ID: i}, Action: "import", Code: "MATCH"})
	}
	f := &fakeCore{list: navsync.Plan{Request: navsync.Request{Mode: navsync.Export}, Actions: actions}}
	h := testHost(t, navsync.ReadOnly, f)
	msgs := session(t, h, initReq, initDone,
		call("p1", "nav_list_modified", `{"limit":2}`),
		call("p2", "nav_list_modified", `{"cursor":"4","limit":2}`),
		call("p3", "nav_list_modified", `{"limit":501}`),
		call("p4", "nav_list_modified", `{"cursor":"x"}`),
		call("p5", "nav_list_modified", `{"cursor":"6"}`),
	)
	first, _ := toolResult(t, msgs, "p1")
	if first["total"] != float64(5) || len(first["actions"].([]any)) != 2 || first["nextCursor"] != "2" {
		t.Fatalf("first page: %v", first)
	}
	if first["counts"].(map[string]any)["MATCH"] != float64(5) {
		t.Fatalf("counts must cover the whole plan: %v", first["counts"])
	}
	last, _ := toolResult(t, msgs, "p2")
	if len(last["actions"].([]any)) != 1 || last["nextCursor"] != nil {
		t.Fatalf("last page: %v", last)
	}
	for _, id := range []string{"p3", "p4", "p5"} {
		if _, isErr := toolResult(t, msgs, id); !isErr {
			t.Errorf("bad page request %s accepted", id)
		}
	}
}
