package lsp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"ripside/internal/config"
	"ripside/internal/navtest"
	"ripside/internal/testscenarios"
)

// fakeTestRunner replaces navtest.Runner. It records the requests, tracks how
// many runs overlap and holds a run open while its database gate is closed.
type fakeTestRunner struct {
	result navtest.RunResult
	err    error
	// gates holds one channel per database name. A run for that database
	// blocks until the channel is closed or its context ends.
	gates map[string]chan struct{}

	started     chan string
	calls       atomic.Int32
	inFlight    atomic.Int32
	maxInFlight atomic.Int32

	mu   sync.Mutex
	reqs []navtest.RunRequest
}

func newFakeTestRunner(gates map[string]chan struct{}) *fakeTestRunner {
	return &fakeTestRunner{gates: gates, started: make(chan string, 16)}
}

func (f *fakeTestRunner) Run(ctx context.Context, req navtest.RunRequest) (navtest.RunResult, error) {
	n := f.inFlight.Add(1)
	defer f.inFlight.Add(-1)
	for {
		m := f.maxInFlight.Load()
		if n <= m || f.maxInFlight.CompareAndSwap(m, n) {
			break
		}
	}
	f.calls.Add(1)
	f.mu.Lock()
	f.reqs = append(f.reqs, req)
	f.mu.Unlock()
	f.started <- req.Config.Database
	if gate := f.gates[req.Config.Database]; gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return navtest.RunResult{}, ctx.Err()
		}
	}
	if f.err != nil {
		return navtest.RunResult{}, f.err
	}
	return f.result, nil
}

func (f *fakeTestRunner) requests() []navtest.RunRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]navtest.RunRequest(nil), f.reqs...)
}

// writeTestRunWorkspace writes a project whose local file configures the NAV
// database. An empty serverName or database leaves that setting out.
func writeTestRunWorkspace(t *testing.T, root, serverName, database string) {
	t.Helper()
	writeTestFile(t, filepath.Join(root, config.ProjectFileName), `{}`)
	finsql := map[string]any{
		"navserverinstance": "DynamicsNAV",
		"clientPath":        `C:\NAV\Microsoft.Dynamics.Nav.Client.exe`,
	}
	if serverName != "" {
		finsql["servername"] = serverName
	}
	if database != "" {
		finsql["database"] = database
	}
	data, err := json.Marshal(map[string]any{"finsql": finsql})
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(root, config.LocalFileName), string(data))
}

func testRunTargets() []navtest.TestTarget {
	return []navtest.TestTarget{{CodeunitID: 134000, MethodName: "TestOrder"}}
}

// testRunCall sends one ripside/testRun request and decodes a successful result.
func testRunCall(t *testing.T, c *testClient, id int, params TestRunParams) (TestRunResult, *ResponseError) {
	t.Helper()
	raw, _, rerr := navSyncCall(t, c, id, RequestTestRun, params)
	if rerr != nil {
		return TestRunResult{}, rerr
	}
	var res TestRunResult
	if err := json.Unmarshal(raw, &res); err != nil {
		t.Fatalf("decode testRun result %s: %v", raw, err)
	}
	return res, nil
}

// collectTestRunResponses reads n responses of any order, skipping notifications.
func collectTestRunResponses(t *testing.T, c *testClient, n int) map[string]clientMessage {
	t.Helper()
	got := make(map[string]clientMessage, n)
	for len(got) < n {
		m := c.recv()
		if len(m.ID) == 0 {
			continue
		}
		got[string(m.ID)] = m
	}
	return got
}

func waitTestRunStarted(t *testing.T, fake *fakeTestRunner) string {
	t.Helper()
	select {
	case db := <-fake.started:
		return db
	case <-time.After(waitTimeout):
		t.Fatal("timed out waiting for the test runner to start")
	}
	return ""
}

// waitRequestsPending waits until n requests are registered with the server,
// so that a following $/cancelRequest is guaranteed to find them.
func waitRequestsPending(t *testing.T, s *Server, n int) {
	t.Helper()
	deadline := time.Now().Add(waitTimeout)
	for {
		s.mu.Lock()
		count := len(s.pending)
		s.mu.Unlock()
		if count >= n {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("pending requests = %d, want %d", count, n)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestRunEnrichesResultsWithFileURIs(t *testing.T) {
	root := t.TempDir()
	writeTestRunWorkspace(t, root, "SQLSRV", "DB_A")
	cu134000 := filepath.Join(root, "COD134000 - Sales Test.txt")
	writeTestFile(t, cu134000, tsTestCodeunit(134000, "Sales Test", "", "TestOrder"))
	cu134001 := filepath.Join(root, "COD134001 - Extra Test.txt")
	writeTestFile(t, cu134001, tsTestCodeunit(134001, "Extra Test", "", "TestExtra"))
	table36 := filepath.Join(root, "TAB36 - Sales Header.txt")
	writeTestFile(t, table36, holdingTableOneFieldPK(36, "Sales Header"))

	fake := newFakeTestRunner(nil)
	fake.result = navtest.RunResult{
		OK:             false,
		TestRunNo:      7,
		Company:        "CRONUS",
		Database:       "DB_A",
		ServerInstance: "DynamicsNAV",
		RunnerCodeunit: 130402,
		CodeunitIDs:    []int{134000},
		CodeunitFilter: "134000",
		Summary: navtest.RunSummary{
			Total: 2, Passed: 1, Failed: 1, ExtraExecuted: 1, DurationMs: 42,
		},
		Results: []navtest.TestOutcome{
			{CodeunitID: 134000, MethodName: "TestOrder", Status: navtest.StatusPassed, Requested: true},
			{
				CodeunitID: 134000, MethodName: "TestFailing", Status: navtest.StatusFailed, Requested: true,
				ErrorMessage: "Amount mismatch",
				CallStackFrames: []navtest.CallStackFrame{
					{ObjectType: "Codeunit", ObjectID: 134000, Procedure: "TestFailing", Line: 12, Raw: `"Sales Test"(Codeunit 134000).TestFailing line 12`},
					{ObjectType: "Table", ObjectID: 36, Procedure: "OnInsert", Line: 5, Raw: `"Sales Header"(Table 36).OnInsert line 5`},
				},
			},
		},
		ExtraResults: []navtest.TestOutcome{
			{CodeunitID: 134001, MethodName: "TestExtra", Status: navtest.StatusPassed},
		},
		ClientExitCode: 0,
	}

	c := startServer(t, func(s *Server) {
		s.testRunnerFactory = func() navTestRunner { return fake }
	})
	initializeMultiRootServer(t, c, nil, root, []string{root})

	res, rerr := testRunCall(t, c, 2, TestRunParams{
		WorkspaceURI:   PathToFileURI(root),
		Targets:        []navtest.TestTarget{{CodeunitID: 134000, MethodName: "TestOrder"}, {CodeunitID: 134000, MethodName: "TestFailing"}},
		TimeoutSeconds: 90,
	})
	if rerr != nil {
		t.Fatalf("testRun error: %+v", rerr)
	}

	if res.OK {
		t.Fatal("OK = true, want false for a failed test")
	}
	if res.Summary != fake.result.Summary {
		t.Fatalf("summary = %+v, want %+v", res.Summary, fake.result.Summary)
	}
	if res.Workspace != root || res.WorkspaceURI != PathToFileURI(root) {
		t.Fatalf("workspace = %q (%q), want %q (%q)", res.Workspace, res.WorkspaceURI, root, PathToFileURI(root))
	}
	if res.Database != "DB_A" || res.Company != "CRONUS" || res.TestRunNo != 7 {
		t.Fatalf("run metadata = %+v", res)
	}
	if len(res.Results) != 2 || len(res.ExtraResults) != 1 {
		t.Fatalf("results = %d, extra = %d, want 2 and 1", len(res.Results), len(res.ExtraResults))
	}
	if res.Results[0].URI != PathToFileURI(cu134000) || res.Results[0].Path != "COD134000 - Sales Test.txt" {
		t.Fatalf("results[0] = path %q uri %q", res.Results[0].Path, res.Results[0].URI)
	}
	frames := res.Results[1].CallStackFrames
	if len(frames) != 2 {
		t.Fatalf("callStackFrames = %d, want 2", len(frames))
	}
	if frames[0].URI != PathToFileURI(cu134000) || frames[0].Path != "COD134000 - Sales Test.txt" {
		t.Fatalf("frame[0] of Codeunit 134000 = path %q uri %q", frames[0].Path, frames[0].URI)
	}
	if frames[1].URI != PathToFileURI(table36) || frames[1].Path != "TAB36 - Sales Header.txt" {
		t.Fatalf("frame[1] of Table 36 = path %q uri %q", frames[1].Path, frames[1].URI)
	}
	if res.ExtraResults[0].URI != PathToFileURI(cu134001) {
		t.Fatalf("extraResults[0].uri = %q, want %q", res.ExtraResults[0].URI, PathToFileURI(cu134001))
	}

	reqs := fake.requests()
	if len(reqs) != 1 {
		t.Fatalf("runner calls = %d, want 1", len(reqs))
	}
	got := reqs[0]
	if got.Config.ServerName != "SQLSRV" || got.Config.Database != "DB_A" || got.Config.NavServerInstance != "DynamicsNAV" {
		t.Fatalf("RunRequest.Config = %+v, want values from .ripside.local.json", got.Config)
	}
	if got.Timeout != 90*time.Second || len(got.Targets) != 2 {
		t.Fatalf("RunRequest timeout %v targets %d", got.Timeout, len(got.Targets))
	}
}

func TestRunRejectsInvalidParams(t *testing.T) {
	root := t.TempDir()
	writeTestRunWorkspace(t, root, "SQLSRV", "DB_A")
	noServer := t.TempDir()
	writeTestRunWorkspace(t, noServer, "", "DB_A")
	noDatabase := t.TempDir()
	writeTestRunWorkspace(t, noDatabase, "SQLSRV", "")

	fake := newFakeTestRunner(nil)
	c := startServer(t, func(s *Server) {
		s.testRunnerFactory = func() navTestRunner { return fake }
	})
	initializeMultiRootServer(t, c, nil, root, []string{root, noServer, noDatabase})

	rootURI := PathToFileURI(root)
	cases := []struct {
		name   string
		params TestRunParams
	}{
		{"empty targets", TestRunParams{WorkspaceURI: rootURI, Targets: []navtest.TestTarget{}}},
		{"zero codeunit id", TestRunParams{WorkspaceURI: rootURI, Targets: []navtest.TestTarget{{CodeunitID: 0, MethodName: "Test"}}}},
		{"empty method name", TestRunParams{WorkspaceURI: rootURI, Targets: []navtest.TestTarget{{CodeunitID: 134000, MethodName: ""}}}},
		{"negative timeout", TestRunParams{WorkspaceURI: rootURI, Targets: testRunTargets(), TimeoutSeconds: -5}},
		{"missing servername", TestRunParams{WorkspaceURI: PathToFileURI(noServer), Targets: testRunTargets()}},
		{"missing database", TestRunParams{WorkspaceURI: PathToFileURI(noDatabase), Targets: testRunTargets()}},
		{"unknown workspace", TestRunParams{WorkspaceURI: PathToFileURI(filepath.Join(t.TempDir(), "unknown")), Targets: testRunTargets()}},
	}
	for i, tc := range cases {
		_, rerr := testRunCall(t, c, 100+i, tc.params)
		if rerr == nil || rerr.Code != CodeInvalidParams {
			t.Fatalf("%s: error = %+v, want CodeInvalidParams", tc.name, rerr)
		}
	}
	if n := fake.calls.Load(); n != 0 {
		t.Fatalf("runner was called %d times for invalid params", n)
	}
}

func TestRunReportsClientFailureAsResultAndRunnerErrorAsInternal(t *testing.T) {
	root := t.TempDir()
	writeTestRunWorkspace(t, root, "SQLSRV", "DB_A")

	t.Run("client error", func(t *testing.T) {
		fake := newFakeTestRunner(nil)
		fake.result = navtest.RunResult{
			OK:             false,
			Error:          "Microsoft.Dynamics.Nav.Types.NavPermissionException: Permission denied",
			ClientExitCode: 1,
			ClientOutput:   "Error : Permission denied",
		}
		c := startServer(t, func(s *Server) {
			s.testRunnerFactory = func() navTestRunner { return fake }
		})
		initializeMultiRootServer(t, c, nil, root, []string{root})

		c.request(2, RequestTestRun, TestRunParams{WorkspaceURI: PathToFileURI(root), Targets: testRunTargets()})
		m := c.recv()
		if m.Error != nil {
			t.Fatalf("client error must not be a JSON-RPC error: %+v", m.Error)
		}
		var res TestRunResult
		if err := json.Unmarshal(m.Result, &res); err != nil {
			t.Fatal(err)
		}
		if res.OK || !strings.Contains(res.Error, "NavPermissionException") || res.ClientExitCode != 1 {
			t.Fatalf("result = %+v, want OK false with the client error", res)
		}
		if !strings.Contains(string(m.Result), `"codeunitIds":[]`) || !strings.Contains(string(m.Result), `"results":[]`) {
			t.Fatalf("empty lists must be [] in %s", m.Result)
		}
	})

	t.Run("runner error", func(t *testing.T) {
		fake := newFakeTestRunner(nil)
		fake.err = errors.New("sql: login failed")
		c := startServer(t, func(s *Server) {
			s.testRunnerFactory = func() navTestRunner { return fake }
		})
		initializeMultiRootServer(t, c, nil, root, []string{root})

		_, rerr := testRunCall(t, c, 2, TestRunParams{WorkspaceURI: PathToFileURI(root), Targets: testRunTargets()})
		if rerr == nil || rerr.Code != CodeInternalError || !strings.Contains(rerr.Message, "sql: login failed") {
			t.Fatalf("error = %+v, want CodeInternalError with the SQL error", rerr)
		}
	})
}

func TestRunSerializesRunsPerDatabase(t *testing.T) {
	root := t.TempDir()
	writeTestRunWorkspace(t, root, "SQLSRV", "DB_A")
	gate := make(chan struct{})
	fake := newFakeTestRunner(map[string]chan struct{}{"DB_A": gate})
	var srv *Server
	c := startServer(t, func(s *Server) {
		srv = s
		s.testRunnerFactory = func() navTestRunner { return fake }
	})
	initializeMultiRootServer(t, c, nil, root, []string{root})
	params := TestRunParams{WorkspaceURI: PathToFileURI(root), Targets: testRunTargets()}

	c.request(10, RequestTestRun, params)
	waitTestRunStarted(t, fake)
	c.request(11, RequestTestRun, params)
	waitRequestsPending(t, srv, 2)
	time.Sleep(100 * time.Millisecond)
	if n := len(fake.started); n != 0 {
		t.Fatal("second run started while the first holds the database lock")
	}
	close(gate)

	got := collectTestRunResponses(t, c, 2)
	for _, id := range []string{"10", "11"} {
		if m := got[id]; m.Error != nil {
			t.Fatalf("run %s error: %+v", id, m.Error)
		}
	}
	if max := fake.maxInFlight.Load(); max != 1 {
		t.Fatalf("max concurrent runs = %d, want 1", max)
	}
	if n := fake.calls.Load(); n != 2 {
		t.Fatalf("runner calls = %d, want 2", n)
	}
}

func TestRunCancelledWaitingRequestReturnsWithoutRunning(t *testing.T) {
	root := t.TempDir()
	writeTestRunWorkspace(t, root, "SQLSRV", "DB_A")
	gate := make(chan struct{})
	fake := newFakeTestRunner(map[string]chan struct{}{"DB_A": gate})
	var srv *Server
	c := startServer(t, func(s *Server) {
		srv = s
		s.testRunnerFactory = func() navTestRunner { return fake }
	})
	initializeMultiRootServer(t, c, nil, root, []string{root})
	params := TestRunParams{WorkspaceURI: PathToFileURI(root), Targets: testRunTargets()}

	c.request(10, RequestTestRun, params)
	waitTestRunStarted(t, fake)
	c.request(11, RequestTestRun, params)
	waitRequestsPending(t, srv, 2)
	c.notify("$/cancelRequest", map[string]any{"id": 11})

	got := collectTestRunResponses(t, c, 1)
	m, ok := got["11"]
	if !ok || m.Error == nil || m.Error.Code != CodeRequestCancelled {
		t.Fatalf("cancelled waiting request = %+v, want CodeRequestCancelled", got)
	}
	if n := fake.calls.Load(); n != 1 {
		t.Fatalf("runner calls = %d, want 1: the cancelled request must not run", n)
	}

	close(gate)
	got = collectTestRunResponses(t, c, 1)
	if m := got["10"]; m.Error != nil {
		t.Fatalf("first run error: %+v", m.Error)
	}
}

func TestRunDifferentDatabasesDoNotBlockEachOther(t *testing.T) {
	rootA := t.TempDir()
	writeTestRunWorkspace(t, rootA, "SQLSRV", "DB_A")
	rootB := t.TempDir()
	writeTestRunWorkspace(t, rootB, "SQLSRV", "DB_B")
	gateA := make(chan struct{})
	fake := newFakeTestRunner(map[string]chan struct{}{"DB_A": gateA})
	c := startServer(t, func(s *Server) {
		s.testRunnerFactory = func() navTestRunner { return fake }
	})
	initializeMultiRootServer(t, c, nil, rootA, []string{rootA, rootB})

	c.request(20, RequestTestRun, TestRunParams{WorkspaceURI: PathToFileURI(rootA), Targets: testRunTargets()})
	waitTestRunStarted(t, fake)
	c.request(21, RequestTestRun, TestRunParams{WorkspaceURI: PathToFileURI(rootB), Targets: testRunTargets()})

	got := collectTestRunResponses(t, c, 1)
	if m, ok := got["21"]; !ok || m.Error != nil {
		t.Fatalf("DB_B run while DB_A is held = %+v, want success", got)
	}
	close(gateA)
	got = collectTestRunResponses(t, c, 1)
	if m, ok := got["20"]; !ok || m.Error != nil {
		t.Fatalf("DB_A run = %+v, want success", got)
	}

	dbs := map[string]bool{}
	for _, req := range fake.requests() {
		dbs[req.Config.Database] = true
	}
	if !dbs["DB_A"] || !dbs["DB_B"] {
		t.Fatalf("runs used databases %v, want DB_A and DB_B with their own configs", dbs)
	}
}

func TestRunObjectsFallBackToTestScenarioIndex(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "COD134000 - Sales Test.txt")
	writeTestFile(t, path, tsTestCodeunit(134000, "Sales Test", "", "TestOrder"))
	idx := testscenarios.NewIndex(nil, config.Default().FileNaming)
	if err := idx.ScanDir(context.Background(), root); err != nil {
		t.Fatal(err)
	}

	s := NewServer(io.Discard, nil)
	s.testScenarios.entry(root).index = idx
	ref, ok := s.collectTestRunObjects(root)[testRunKey("Codeunit", 134000)]
	if !ok {
		t.Fatal("Codeunit 134000 from the test index is missing")
	}
	if ref.path != "COD134000 - Sales Test.txt" || ref.uri != PathToFileURI(path) {
		t.Fatalf("ref = %+v, want relative path and file URI", ref)
	}
}
