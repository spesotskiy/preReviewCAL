package lsp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"prereviewcal/internal/config"
	"prereviewcal/internal/finsql"
	"prereviewcal/internal/navlock"
)

func TestLSPNavlockHelperProcess(t *testing.T) {
	if os.Getenv("LSP_NAVLOCK_HELPER") != "1" {
		return
	}
	var cfg config.FinsqlConfig
	if err := json.Unmarshal([]byte(os.Getenv("LSP_NAVLOCK_HELPER_CFG")), &cfg); err != nil {
		os.Exit(2)
	}
	release, err := navlock.Acquire(context.Background(), cfg, os.Getenv("LSP_NAVLOCK_HELPER_WORKTREE"))
	if err != nil {
		os.Exit(2)
	}
	defer release()
	if err := os.WriteFile(os.Getenv("LSP_NAVLOCK_HELPER_READY"), []byte("ready"), 0o600); err != nil {
		os.Exit(2)
	}
	for {
		time.Sleep(time.Hour)
	}
}

type lspLockHelper struct {
	cmd    *exec.Cmd
	ready  string
	stderr bytes.Buffer
	once   sync.Once
}

func (h *lspLockHelper) stop() {
	h.once.Do(func() {
		if h.cmd != nil && h.cmd.Process != nil {
			_ = h.cmd.Process.Kill()
			_ = h.cmd.Wait()
		}
	})
}

func startLSPLockHelper(t *testing.T, cfg config.FinsqlConfig, worktree, dir string) *lspLockHelper {
	t.Helper()
	payload, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ready := filepath.Join(t.TempDir(), "ready")
	cmd := exec.Command(os.Args[0], "-test.run=^TestLSPNavlockHelperProcess$")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"LSP_NAVLOCK_HELPER=1",
		"LSP_NAVLOCK_HELPER_CFG="+string(payload),
		"LSP_NAVLOCK_HELPER_WORKTREE="+worktree,
		"LSP_NAVLOCK_HELPER_READY="+ready,
	)
	h := &lspLockHelper{cmd: cmd, ready: ready}
	cmd.Stderr = &h.stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("start lock helper: %v", err)
	}
	t.Cleanup(h.stop)
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(ready); err == nil {
			return h
		}
		if time.Now().After(deadline) {
			h.stop()
			t.Fatalf("lock helper did not become ready: stderr=%s", h.stderr.String())
		}
		time.Sleep(5 * time.Millisecond)
	}
}

const finsqlTestObject = `OBJECT Codeunit 50100 Sales Helper
{
  OBJECT-PROPERTIES
  {
    Date=01.01.25;
    Time=01:02:03;
    Modified=Yes;
    Version List=NAVW17.00;
  }
  PROPERTIES
  {
    OnRun=BEGIN
      MESSAGE('Привет');
    END;
  }
  CODE
  {
    VAR
      GlobalVar@1000 : Integer;

    PROCEDURE ProcessEntries@1(ItemNo@1000 : Code@20);
    BEGIN
      GlobalVar := 1;
      IF ItemNo = '' THEN
        EXIT;
      MESSAGE('Обработано %1', ItemNo);
    END;
  }
}
`

type finsqlFakeScenario struct {
	CompileLogPath       string `json:"compile_log_path,omitempty"`
	CompileLogText       string `json:"compile_log_text,omitempty"`
	CompileNavResult     string `json:"compile_nav_result,omitempty"`
	CompileNavResultPath string `json:"compile_nav_result_path,omitempty"`
	SleepMs              int    `json:"sleep_ms,omitempty"`
}

type finsqlEvent struct {
	uri   string
	diags []LSPDiagnostic
}

func buildFakeFinsql(t *testing.T) string {
	t.Helper()
	src := filepath.Join("..", "..", "testdata", "finsql", "fake_finsql.go")
	data, err := os.ReadFile(src)
	if err != nil {
		t.Fatalf("read fake finsql source: %v", err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.go"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module fakefinsql\n\ngo 1.24\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	name := "finsql"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	exe := filepath.Join(dir, name)
	cmd := exec.Command("go", "build", "-o", exe, ".")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build fake finsql: %v\n%s", err, out)
	}
	return exe
}

func TestFinsqlMessageSeverityPrefix(t *testing.T) {
	cases := []struct {
		name string
		diag finsql.Diagnostic
		want string
	}{
		{
			name: "error gets prefix",
			diag: finsql.Diagnostic{Message: "[23462105] A value or an expression was expected. For example:", Severity: "error"},
			want: "Compilation error: [23462105] A value or an expression was expected. For example:",
		},
		{
			name: "empty message uses fallback",
			diag: finsql.Diagnostic{Message: "   ", Severity: "error"},
			want: "Compilation error: finsql reported an error",
		},
		{
			name: "warning gets warning prefix",
			diag: finsql.Diagnostic{Message: "Variable is never used", Severity: "Warning"},
			want: "Compilation warning: Variable is never used",
		},
		{
			name: "existing error prefix is not duplicated",
			diag: finsql.Diagnostic{Message: "compilation ERROR: Undefined variable", Severity: "error"},
			want: "compilation ERROR: Undefined variable",
		},
		{
			name: "existing warning prefix is not duplicated",
			diag: finsql.Diagnostic{Message: "Compilation warning: Unused", Severity: "warning"},
			want: "Compilation warning: Unused",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := finsqlMessage(tc.diag); got != tc.want {
				t.Fatalf("finsqlMessage() = %q, want %q", got, tc.want)
			}
		})
	}

	snap := DocumentSnapshot{URI: "file:///C:/work/Codeunit50100.txt", Text: finsqlTestObject}
	out := convertFinsqlDiagnostics(snap, PositionEncodingUTF16, []finsql.Diagnostic{
		{Message: "Undefined variable", Severity: "error", Line: 1, Start: -1, End: -1},
		{Message: "Unused variable", Severity: "warning", Line: 1, Start: -1, End: -1},
	})
	if len(out) != 2 {
		t.Fatalf("convertFinsqlDiagnostics = %d diagnostics, want 2", len(out))
	}
	if out[0].Source != "finsql" || out[0].Message != "Compilation error: Undefined variable" || out[0].Severity != DiagnosticSeverityError {
		t.Fatalf("error diagnostic = %+v, want finsql source, Compilation error prefix, error severity", out[0])
	}
	if out[1].Source != "finsql" || out[1].Message != "Compilation warning: Unused variable" || out[1].Severity != DiagnosticSeverityWarning {
		t.Fatalf("warning diagnostic = %+v, want finsql source, Compilation warning prefix, warning severity", out[1])
	}
}

func finsqlFixture(t *testing.T, name string) string {
	t.Helper()
	abs, err := filepath.Abs(filepath.Join("..", "..", "testdata", "finsql", name))
	if err != nil {
		t.Fatal(err)
	}
	return abs
}

func writeFinsqlScenario(t *testing.T, path string, sc finsqlFakeScenario) {
	t.Helper()
	data, err := json.Marshal(sc)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func configureFinsqlTestServer(srv *Server, root string, fin config.FinsqlConfig) {
	srv.SetWorkspaceRoot(root)
	srv.SetConfigLoader(func(_, _ string) (LoadedConfig, error) {
		cfg := config.Default()
		cfg.Finsql = fin
		return LoadedConfig{Config: cfg, LSP: config.DefaultLSP()}, nil
	})
}

func newFinsqlTestServer(t *testing.T, root string, fin config.FinsqlConfig) *Server {
	t.Helper()
	isolateNavLockDataDir(t)
	srv := NewServer(io.Discard, nil)
	configureFinsqlTestServer(srv, root, fin)
	return srv
}

func openFinsqlDoc(t *testing.T, srv *Server, path, text string) DocumentSnapshot {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return srv.Documents().Open(PathToFileURI(path), "cal", 1, text)
}

func newFinsqlTestController(t *testing.T, srv *Server) (*FinsqlController, <-chan finsqlEvent) {
	t.Helper()
	events := make(chan finsqlEvent, 64)
	ctrl := NewFinsqlController(srv, func(uri string, diags []LSPDiagnostic) {
		events <- finsqlEvent{uri: uri, diags: diags}
	})
	t.Cleanup(ctrl.Stop)
	return ctrl, events
}

func waitFinsqlEvent(t *testing.T, events <-chan finsqlEvent) finsqlEvent {
	t.Helper()
	select {
	case ev := <-events:
		return ev
	case <-time.After(waitTimeout):
		t.Fatal("timed out waiting for finsql diagnostics")
	}
	return finsqlEvent{}
}

func waitForFinsqlLog(t *testing.T, path, want string) {
	t.Helper()
	deadline := time.Now().Add(waitTimeout)
	for {
		data, _ := os.ReadFile(path)
		if strings.Contains(string(data), want) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %q in %s", want, path)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func executeFinsqlParams(t *testing.T, command string, args ...any) json.RawMessage {
	t.Helper()
	data, err := json.Marshal(map[string]any{"command": command, "arguments": args})
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestFinsqlCompileActionOffersCompileOnHeader(t *testing.T) {
	snap := DocumentSnapshot{
		URI:  PathToFileURI(filepath.Join(t.TempDir(), "Codeunit50100.txt")),
		Text: finsqlTestObject,
	}
	header := Range{Start: Position{Line: 0, Character: 3}, End: Position{Line: 0, Character: 3}}
	title, kind, cmd, ok := FinsqlCompileAction(snap, header, PositionEncodingUTF16)
	if !ok {
		t.Fatal("cursor on OBJECT header must offer Compile in NAV")
	}
	if title != "Compile in NAV" || kind != CodeActionKindFinsqlCompile {
		t.Fatalf("title=%q kind=%q", title, kind)
	}
	if cmd.Title != "Compile in NAV" || cmd.Command != CommandFinsqlCompile {
		t.Fatalf("command = %+v", cmd)
	}
	if len(cmd.Arguments) != 1 || cmd.Arguments[0] != snap.URI {
		t.Fatalf("command arguments = %#v, want [%s]", cmd.Arguments, snap.URI)
	}

	if _, _, _, ok := FinsqlCompileAction(snap, Range{Start: Position{0, 0}, End: Position{0, 10}}, PositionEncodingUTF8); !ok {
		t.Fatal("a range covering the header must offer the action")
	}
	body := Range{Start: Position{Line: 4, Character: 4}, End: Position{Line: 4, Character: 10}}
	if _, _, _, ok := FinsqlCompileAction(snap, body, PositionEncodingUTF16); ok {
		t.Fatal("body line must not offer Compile in NAV")
	}
	nextLine := Range{Start: Position{Line: 1, Character: 0}, End: Position{Line: 1, Character: 0}}
	if _, _, _, ok := FinsqlCompileAction(snap, nextLine, PositionEncodingUTF16); ok {
		t.Fatal("line after the header must not offer Compile in NAV")
	}
	invalid := DocumentSnapshot{URI: snap.URI, Text: "CODEUNIT 50100 Broken\n{\n}\n"}
	if _, _, _, ok := FinsqlCompileAction(invalid, header, PositionEncodingUTF16); ok {
		t.Fatal("invalid OBJECT header must not offer Compile in NAV")
	}
}

func TestFinsqlExecuteCommandPublishesAndClearsDiagnostics(t *testing.T) {
	fake := buildFakeFinsql(t)
	root := t.TempDir()
	workFile := filepath.Join(root, "Codeunit50100.txt")
	srv := newFinsqlTestServer(t, root, config.DefaultFinsql())
	snap := openFinsqlDoc(t, srv, workFile, finsqlTestObject)
	ctrl, events := newFinsqlTestController(t, srv)

	scenarioPath := filepath.Join(root, "scenario.json")
	t.Setenv("PREREVIEWCAL_FINSQL", fake)
	t.Setenv("FINSQL_FAKE_SCENARIO", scenarioPath)
	writeFinsqlScenario(t, scenarioPath, finsqlFakeScenario{
		CompileLogPath:       finsqlFixture(t, "enu_compile_error.log"),
		CompileNavResultPath: finsqlFixture(t, "navcommandresult_failure_enu.txt"),
	})

	res, err := ctrl.HandleExecuteCommand(context.Background(), executeFinsqlParams(t, CommandFinsqlCompile, snap.URI))
	if err != nil || res != nil {
		t.Fatalf("HandleExecuteCommand = (%v, %v), want (nil, nil)", res, err)
	}
	ev := waitFinsqlEvent(t, events)
	if ev.uri != snap.URI || len(ev.diags) == 0 {
		t.Fatalf("compile error event = %+v", ev)
	}
	mapsToLine := false
	for _, d := range ev.diags {
		if d.Source != "finsql" || d.Message == "" || d.Range.Start.Line < 0 {
			t.Fatalf("invalid finsql diagnostic: %+v", d)
		}
		if d.Range.Start.Line > 0 {
			mapsToLine = true
		}
	}
	if !mapsToLine {
		t.Fatalf("no finsql diagnostic maps to a source line: %+v", ev.diags)
	}
	if got := ctrl.DiagnosticsForURI(snap.URI); len(got) != len(ev.diags) {
		t.Fatalf("DiagnosticsForURI = %d entries, want %d", len(got), len(ev.diags))
	}

	writeFinsqlScenario(t, scenarioPath, finsqlFakeScenario{})
	objectArg := map[string]string{"uri": snap.URI}
	if _, err := ctrl.HandleExecuteCommand(context.Background(), executeFinsqlParams(t, CommandFinsqlCompile, objectArg)); err != nil {
		t.Fatalf("HandleExecuteCommand with object argument: %v", err)
	}
	ev = waitFinsqlEvent(t, events)
	if ev.uri != snap.URI || len(ev.diags) != 0 {
		t.Fatalf("successful compile must clear finsql diagnostics, got %+v", ev)
	}
	if got := ctrl.DiagnosticsForURI(snap.URI); len(got) != 0 {
		t.Fatalf("stored diagnostics after success = %+v", got)
	}
}

func TestFinsqlExecuteCommandRejectsInvalidRequests(t *testing.T) {
	srv := newFinsqlTestServer(t, t.TempDir(), config.DefaultFinsql())
	ctrl, _ := newFinsqlTestController(t, srv)
	cases := []struct {
		name   string
		params string
	}{
		{"unknown command", `{"command":"other.command","arguments":["file:///x/Codeunit1.txt"]}`},
		{"missing argument", `{"command":"prereviewcal.finsql.compile"}`},
		{"unknown document", `{"command":"prereviewcal.finsql.compile","arguments":["file:///closed/Codeunit1.txt"]}`},
		{"malformed params", `[]`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ctrl.HandleExecuteCommand(context.Background(), json.RawMessage(tc.params)); err == nil {
				t.Fatal("expected an error")
			}
		})
	}
}

func TestFinsqlWatchPublishesExternalResults(t *testing.T) {
	root := t.TempDir()
	workFile := filepath.Join(root, "Codeunit50100.txt")
	compileDir := filepath.Join(root, ".prereviewcal", "compile")
	srv := newFinsqlTestServer(t, root, config.DefaultFinsql())
	snap := openFinsqlDoc(t, srv, workFile, finsqlTestObject)
	ctrl, events := newFinsqlTestController(t, srv)

	failed := finsql.Result{
		ObjectType:    "Codeunit",
		ObjectID:      50100,
		FilePath:      workFile,
		OK:            false,
		CommandResult: "The command failed.",
		Diagnostics: []finsql.Diagnostic{{
			Message:   "Undefined variable 'ItemNo'",
			Severity:  "error",
			Line:      24,
			Start:     -1,
			End:       -1,
			Procedure: "ProcessEntries",
		}},
	}
	resultPath, err := finsql.WriteResult(compileDir, failed)
	if err != nil {
		t.Fatal(err)
	}
	ctrl.StartWatch(compileDir, 5*time.Millisecond)

	ev := waitFinsqlEvent(t, events)
	if ev.uri != snap.URI || len(ev.diags) != 1 || ev.diags[0].Source != "finsql" || !strings.Contains(ev.diags[0].Message, "Undefined variable") {
		t.Fatalf("external failure event = %+v", ev)
	}

	passed := finsql.Result{
		ObjectType:    "Codeunit",
		ObjectID:      50100,
		FilePath:      workFile,
		OK:            true,
		CommandResult: "The command completed successfully.",
		Diagnostics:   []finsql.Diagnostic{},
	}
	if _, err := finsql.WriteResult(compileDir, passed); err != nil {
		t.Fatal(err)
	}
	ev = waitFinsqlEvent(t, events)
	if ev.uri != snap.URI || len(ev.diags) != 0 {
		t.Fatalf("external success event = %+v", ev)
	}
	if got := ctrl.DiagnosticsForURI(snap.URI); len(got) != 0 {
		t.Fatalf("stored diagnostics after external success = %+v", got)
	}

	if _, err := finsql.WriteResult(compileDir, failed); err != nil {
		t.Fatal(err)
	}
	ctrl.HandleWatchedFile(resultPath)
	ev = waitFinsqlEvent(t, events)
	if ev.uri != snap.URI || len(ev.diags) != 1 {
		t.Fatalf("watched-file event = %+v", ev)
	}
}

func TestFinsqlCompileOnSaveCancelsPreviousAndReportsProgress(t *testing.T) {
	fake := buildFakeFinsql(t)
	root := t.TempDir()
	workFile := filepath.Join(root, "Codeunit50100.txt")
	scenarioPath := filepath.Join(root, "scenario.json")
	eventLog := filepath.Join(root, "events.log")
	writeFinsqlScenario(t, scenarioPath, finsqlFakeScenario{SleepMs: 30000})
	t.Setenv("PREREVIEWCAL_FINSQL", fake)
	t.Setenv("FINSQL_FAKE_SCENARIO", scenarioPath)
	t.Setenv("FINSQL_FAKE_EVENTLOG", eventLog)

	fin := config.DefaultFinsql()
	fin.CompileOnSave = true
	var srv *Server
	c := startServer(t, func(s *Server) {
		srv = s
		s.SetWorkDoneProgress(true)
		configureFinsqlTestServer(s, root, fin)
	})
	snap := openFinsqlDoc(t, srv, workFile, finsqlTestObject)
	ctrl, events := newFinsqlTestController(t, srv)

	ctrl.OnDidSave(snap)
	if _, begin := recvProgress(t, c); begin["kind"] != "begin" {
		t.Fatalf("first progress = %v, want begin", begin)
	}
	waitForFinsqlLog(t, eventLog, "start importobjects")

	writeFinsqlScenario(t, scenarioPath, finsqlFakeScenario{})
	if _, err := ctrl.CompileURI(snap.URI); err != nil {
		t.Fatalf("second CompileURI: %v", err)
	}

	var ends []string
	for len(ends) < 2 {
		_, value := recvProgress(t, c)
		if value["kind"] == "end" {
			msg, _ := value["message"].(string)
			ends = append(ends, msg)
		}
	}
	if ends[0] != "cancelled" || ends[1] != "compiled" {
		t.Fatalf("progress end messages = %v, want [cancelled compiled]", ends)
	}
	if ev := waitFinsqlEvent(t, events); ev.uri != snap.URI || len(ev.diags) != 0 {
		t.Fatalf("event after cancelled and successful compile = %+v", ev)
	}
	data, err := os.ReadFile(eventLog)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(data), "start importobjects"); n != 2 {
		t.Fatalf("finsql import started %d times, want 2", n)
	}
	if n := strings.Count(string(data), "end importobjects"); n != 1 {
		t.Fatalf("finsql import finished %d times, want 1 (the cancelled run must be killed)", n)
	}
	if n := strings.Count(string(data), "end compileobjects"); n != 1 {
		t.Fatalf("finsql compile finished %d times, want 1", n)
	}

	stopped := make(chan struct{})
	go func() {
		ctrl.Stop()
		close(stopped)
	}()
	select {
	case <-stopped:
	case <-time.After(waitTimeout):
		t.Fatal("Stop did not return")
	}
	if _, err := ctrl.CompileURI(snap.URI); err == nil {
		t.Fatal("CompileURI after Stop must fail")
	}
}

const finsqlAutoExportRowVersion = "0000000000000050"

// finsqlAutoExportEdited is the export of finsqlTestObject after NAV rewrote a
// line: the same object with different normalized text.
var finsqlAutoExportEdited = strings.Replace(finsqlTestObject, "MESSAGE('Привет');", "MESSAGE('Hello');", 1)

// finsqlAutoExportVolatile differs from finsqlTestObject only in fields that
// NormalizedObjectHash ignores.
var finsqlAutoExportVolatile = strings.NewReplacer(
	"Date=01.01.25;", "Date=05.05.26;",
	"Time=01:02:03;", "Time=09:09:09;",
	"Modified=Yes;", "Modified=No;",
).Replace(finsqlTestObject)

func finsqlAutoExportQuery(_ context.Context, _ config.FinsqlConfig) (map[finsql.ObjectKey]finsql.ObjectStatus, error) {
	return map[finsql.ObjectKey]finsql.ObjectStatus{
		{Type: "Codeunit", ID: 50100}: {
			Type:       "Codeunit",
			ID:         50100,
			Compiled:   true,
			RowVersion: finsqlAutoExportRowVersion,
		},
	}, nil
}

type manualClock struct {
	mu  sync.Mutex
	now time.Time
}

func (m *manualClock) Now() time.Time {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.now
}

func (m *manualClock) Advance(d time.Duration) {
	m.mu.Lock()
	m.now = m.now.Add(d)
	m.mu.Unlock()
}

// autoExportFixture runs compileOnSave for one open NAV object against the fake
// finsql. Its exportobjects calls return exported (or exportErr) after onExport
// has run, and count in exports.
type autoExportFixture struct {
	t         *testing.T
	srv       *Server
	clock     *manualClock
	path      string
	uri       string
	exports   atomic.Int32
	exported  string
	exportErr error
	onExport  func(f *autoExportFixture)
}

func newAutoExportFixture(t *testing.T, compileOnSave bool, saved string, scenario finsqlFakeScenario) *autoExportFixture {
	t.Helper()
	fake := buildFakeFinsql(t)
	root := t.TempDir()
	scenarioPath := filepath.Join(root, "scenario.json")
	writeFinsqlScenario(t, scenarioPath, scenario)
	t.Setenv("PREREVIEWCAL_FINSQL", fake)
	t.Setenv("FINSQL_FAKE_SCENARIO", scenarioPath)

	fin := configuredTestFinsql()
	fin.CompileOnSave = compileOnSave
	srv := newFinsqlTestServer(t, root, fin)
	t.Cleanup(srv.finsql.Stop)
	t.Cleanup(srv.navStatus.Stop)

	f := &autoExportFixture{
		t:        t,
		srv:      srv,
		clock:    &manualClock{now: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)},
		path:     filepath.Join(root, "Codeunit50100.txt"),
		exported: finsqlAutoExportEdited,
	}
	f.uri = PathToFileURI(f.path)
	srv.finsql.SetClock(f.clock.Now)
	srv.navStatus.SetQueryFunc(finsqlAutoExportQuery)
	srv.navStatus.SetExportFunc(func(_ context.Context, _ config.FinsqlConfig, _, _, _ string, _ int) (string, error) {
		f.exports.Add(1)
		if f.onExport != nil {
			f.onExport(f)
		}
		if f.exportErr != nil {
			return "", f.exportErr
		}
		return f.exported, nil
	})
	openFinsqlDoc(t, srv, f.path, saved)
	return f
}

func (f *autoExportFixture) diskText() string {
	f.t.Helper()
	data, err := os.ReadFile(f.path)
	if err != nil {
		f.t.Fatal(err)
	}
	return string(data)
}

func (f *autoExportFixture) writeDisk(text string) {
	f.t.Helper()
	if err := os.WriteFile(f.path, []byte(text), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

// change applies a full-text didChange, as the editor does after a reload or edit.
func (f *autoExportFixture) change(version int, text string) {
	f.t.Helper()
	params := DidChangeTextDocumentParams{
		TextDocument: VersionedTextDocumentIdentifier{URI: f.uri, Version: version},
		ContentChanges: []TextDocumentContentChangeEvent{{
			Text: text,
		}},
	}
	if err := f.srv.handleDidChange(context.Background(), mustJSON(f.t, params)); err != nil {
		f.t.Fatal(err)
	}
}

// save sends didSave for the current buffer; the editor writes the file first.
func (f *autoExportFixture) save() {
	f.t.Helper()
	params := DidSaveTextDocumentParams{TextDocument: TextDocumentIdentifier{URI: f.uri}}
	if err := f.srv.handleDidSave(context.Background(), mustJSON(f.t, params)); err != nil {
		f.t.Fatal(err)
	}
}

// settle waits until every compilation and status task started so far is done.
// Compilations are awaited through compiles because the result watcher, which
// the server starts from its document handlers, never exits before Stop.
func (f *autoExportFixture) settle() {
	f.srv.finsql.compiles.Wait()
	f.srv.navStatus.WaitIdle()
}

func (f *autoExportFixture) syncState() string {
	n, ok := f.srv.navStatus.CachedStatus(f.uri)
	if !ok {
		return ""
	}
	return n.SyncState
}

func TestFinsqlAutoExportOverwritesDiskAfterCompileOnSave(t *testing.T) {
	fake := buildFakeFinsql(t)
	root := t.TempDir()
	scenarioPath := filepath.Join(root, "scenario.json")
	writeFinsqlScenario(t, scenarioPath, finsqlFakeScenario{})
	t.Setenv("PREREVIEWCAL_FINSQL", fake)
	t.Setenv("FINSQL_FAKE_SCENARIO", scenarioPath)

	path := filepath.Join(root, "Codeunit50100.txt")
	uri := PathToFileURI(path)
	if err := os.WriteFile(path, []byte(finsqlTestObject), 0o644); err != nil {
		t.Fatal(err)
	}
	fin := configuredTestFinsql()
	fin.CompileOnSave = true
	var exports atomic.Int32
	c, srv := startNavTestServer(t, root, fin, func(s *Server) {
		s.navStatus.SetQueryFunc(finsqlAutoExportQuery)
		s.navStatus.SetExportFunc(func(_ context.Context, _ config.FinsqlConfig, _, _, _ string, _ int) (string, error) {
			exports.Add(1)
			return finsqlAutoExportEdited, nil
		})
	})
	initNavTestClient(t, c, root, false)
	sendDidOpen(t, c, uri, finsqlTestObject)
	c.notify("textDocument/didSave", DidSaveTextDocumentParams{TextDocument: TextDocumentIdentifier{URI: uri}})

	_, seen := waitForNavStatus(t, c, func(n NavObjectStatusNotification) bool {
		return CanonicalURI(n.URI) == CanonicalURI(uri) && n.SyncState == "match"
	})
	for _, m := range seen {
		if m.Method != NotificationNavObjectStatus {
			continue
		}
		var n NavObjectStatusNotification
		if err := json.Unmarshal(m.Params, &n); err != nil {
			t.Fatal(err)
		}
		if CanonicalURI(n.URI) == CanonicalURI(uri) && n.SyncState == "diff" {
			t.Fatalf("status showed diff before match: %+v", n)
		}
	}
	// The "match" status is published after the export and the write, so the
	// status tasks are the only remaining work. finsql.wg is not awaited here:
	// initialize starts the result watcher, which runs until shutdown.
	srv.navStatus.WaitIdle()

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != finsqlAutoExportEdited {
		t.Fatalf("disk after auto-export = %q, want the exported text", data)
	}
	snap, ok := srv.Documents().Get(uri)
	if !ok || snap.savedText != finsqlAutoExportEdited {
		t.Fatalf("saved text baseline = %q (open %v), want the exported text", snap.savedText, ok)
	}
	if got := exports.Load(); got != 1 {
		t.Fatalf("exportobjects calls = %d, want 1", got)
	}
	dbHash, err := finsql.NormalizedObjectHash(finsqlAutoExportEdited)
	if err != nil {
		t.Fatal(err)
	}
	key := navHashKey{dbKey: navDBKey(fin), objType: "Codeunit", objID: 50100, rowVersion: finsqlAutoExportRowVersion}
	srv.navStatus.mu.Lock()
	cached := srv.navStatus.hashes[key]
	srv.navStatus.mu.Unlock()
	if cached != dbHash {
		t.Fatalf("cached export hash = %q, want %q", cached, dbHash)
	}
	if n, ok := srv.navStatus.CachedStatus(uri); !ok || n.SyncState != "match" {
		t.Fatalf("final status = %+v (found %v), want match", n, ok)
	}
	shutdownNavTestClient(t, c)
}

func TestFinsqlAutoExportKeepsDiskWhenOnlyVolatileFieldsDiffer(t *testing.T) {
	if !finsqlSameHash(t, finsqlTestObject, finsqlAutoExportVolatile) {
		t.Fatal("fixture precondition: volatile export must have the same normalized hash")
	}
	f := newAutoExportFixture(t, true, finsqlTestObject, finsqlFakeScenario{})
	f.exported = finsqlAutoExportVolatile
	past := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := os.Chtimes(f.path, past, past); err != nil {
		t.Fatal(err)
	}

	f.save()
	f.settle()

	if got := f.diskText(); got != finsqlTestObject {
		t.Fatalf("disk was rewritten although hashes match:\n%s", got)
	}
	info, err := os.Stat(f.path)
	if err != nil {
		t.Fatal(err)
	}
	if !info.ModTime().Equal(past) {
		t.Fatalf("file mtime = %v, want untouched %v", info.ModTime(), past)
	}
	if got := f.exports.Load(); got != 1 {
		t.Fatalf("exportobjects calls = %d, want 1", got)
	}
	if got := f.syncState(); got != "match" {
		t.Fatalf("SyncState = %q, want match", got)
	}
}

func TestFinsqlAutoExportSkippedWhenCompileFails(t *testing.T) {
	f := newAutoExportFixture(t, true, finsqlTestObject, finsqlFakeScenario{
		CompileLogPath:       finsqlFixture(t, "enu_compile_error.log"),
		CompileNavResultPath: finsqlFixture(t, "navcommandresult_failure_enu.txt"),
	})

	f.save()
	f.settle()

	if got := f.exports.Load(); got != 0 {
		t.Fatalf("exportobjects calls after failed compile = %d, want 0", got)
	}
	if got := f.diskText(); got != finsqlTestObject {
		t.Fatalf("disk changed after failed compile:\n%s", got)
	}
	if got := f.srv.finsql.DiagnosticsForURI(f.uri); len(got) == 0 {
		t.Fatal("failed compile must keep its finsql diagnostics")
	}
}

func TestFinsqlManualCompileNeverOverwritesDisk(t *testing.T) {
	cases := []struct {
		name          string
		compileOnSave bool
		viaCommand    bool
	}{
		{"command with compileOnSave disabled", false, true},
		{"CompileURI with compileOnSave disabled", false, false},
		{"command with compileOnSave enabled", true, true},
		{"CompileURI with compileOnSave enabled", true, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newAutoExportFixture(t, tc.compileOnSave, finsqlTestObject, finsqlFakeScenario{})
			if tc.viaCommand {
				if _, err := f.srv.finsql.HandleExecuteCommand(context.Background(), executeFinsqlParams(t, CommandFinsqlCompile, f.uri)); err != nil {
					t.Fatal(err)
				}
			} else {
				out, err := f.srv.finsql.CompileURI(f.uri)
				if err != nil {
					t.Fatal(err)
				}
				if res, ok := <-out; !ok || !res.OK {
					t.Fatalf("manual compile result = %+v (open %v), want OK", res, ok)
				}
			}
			f.settle()

			if got := f.diskText(); got != finsqlTestObject {
				t.Fatalf("manual compile overwrote disk:\n%s", got)
			}
			if got := f.exports.Load(); got != 0 {
				t.Fatalf("manual compile exported %d times, want 0", got)
			}
		})
	}
}

func TestFinsqlCompileWaitsForNavLock(t *testing.T) {
	fake := buildFakeFinsql(t)
	root := t.TempDir()
	fin := configuredTestFinsql()
	fin.TimeoutSeconds = 1
	srv := newFinsqlTestServer(t, root, fin)
	snap := openFinsqlDoc(t, srv, filepath.Join(root, "Codeunit50100.txt"), finsqlTestObject)
	ctrl, events := newFinsqlTestController(t, srv)

	scenarioPath := filepath.Join(root, "scenario.json")
	eventLog := filepath.Join(root, "events.log")
	writeFinsqlScenario(t, scenarioPath, finsqlFakeScenario{})
	t.Setenv("PREREVIEWCAL_FINSQL", fake)
	t.Setenv("FINSQL_FAKE_SCENARIO", scenarioPath)
	t.Setenv("FINSQL_FAKE_EVENTLOG", eventLog)

	helperCfg := fin
	helperCfg.TimeoutSeconds = 30
	helper := startLSPLockHelper(t, helperCfg, root, root)
	defer helper.stop()

	out, err := ctrl.CompileURI(snap.URI)
	if err != nil {
		t.Fatalf("CompileURI: %v", err)
	}
	wantErr := fmt.Sprintf("navlock: database lock %s: %v", navlock.DatabaseID(helperCfg), navlock.ErrTimeout)
	var res finsql.Result
	select {
	case got, ok := <-out:
		if !ok {
			t.Fatal("compile channel closed without a result")
		}
		res = got
	case <-time.After(5 * time.Second):
		t.Fatal("compile did not finish while waiting for the NAV lock")
	}
	if res.OK {
		t.Fatalf("compile result = %+v, want failure", res)
	}
	if len(res.Diagnostics) != 1 || res.Diagnostics[0].Message != wantErr {
		t.Fatalf("compile diagnostics = %+v, want one %q", res.Diagnostics, wantErr)
	}
	ev := waitFinsqlEvent(t, events)
	if ev.uri != snap.URI || len(ev.diags) != 1 || ev.diags[0].Message != "Compilation error: "+wantErr {
		t.Fatalf("compile event = %+v, want %q", ev, wantErr)
	}
	if data, err := os.ReadFile(eventLog); err == nil && len(data) != 0 {
		t.Fatalf("finsql ran while the database lock was held: %s", data)
	}
}

func TestFinsqlLoadResultFileNeverOverwritesDisk(t *testing.T) {
	f := newAutoExportFixture(t, true, finsqlTestObject, finsqlFakeScenario{})
	compileDir := filepath.Join(filepath.Dir(f.path), ".prereviewcal", "compile")
	resultPath, err := finsql.WriteResult(compileDir, finsql.Result{
		ObjectType:    "Codeunit",
		ObjectID:      50100,
		FilePath:      f.path,
		OK:            true,
		CommandResult: "The command completed successfully.",
		Diagnostics:   []finsql.Diagnostic{},
	})
	if err != nil {
		t.Fatal(err)
	}

	f.srv.finsql.LoadResultFile(resultPath)
	f.settle()

	if got := f.diskText(); got != finsqlTestObject {
		t.Fatalf("external result overwrote disk:\n%s", got)
	}
	if got := f.exports.Load(); got != 0 {
		t.Fatalf("external result exported %d times, want 0", got)
	}
}

func TestFinsqlAutoExportSkippedOnConcurrentEditorChange(t *testing.T) {
	f := newAutoExportFixture(t, true, finsqlTestObject, finsqlFakeScenario{})
	// The edit must change the normalized text, or the export would be skipped
	// by the hash comparison alone.
	edited := strings.Replace(finsqlTestObject, "MESSAGE('Привет');", "MESSAGE('Ciao');", 1)
	f.onExport = func(f *autoExportFixture) {
		if _, err := f.srv.Documents().Change(f.uri, 2, []TextDocumentContentChangeEvent{{Text: edited}}, PositionEncodingUTF16); err != nil {
			f.t.Errorf("editor change during export: %v", err)
		}
	}

	f.save()
	f.settle()

	if got := f.diskText(); got != finsqlTestObject {
		t.Fatalf("export overwrote disk while the buffer changed:\n%s", got)
	}
	if got := f.exports.Load(); got != 1 {
		t.Fatalf("exportobjects calls = %d, want 1", got)
	}
	if snap, _ := f.srv.Documents().Get(f.uri); snap.Text != edited {
		t.Fatalf("buffer = %q, want the editor's change", snap.Text)
	}
}

func TestFinsqlAutoExportSkippedOnConcurrentDiskChange(t *testing.T) {
	f := newAutoExportFixture(t, true, finsqlTestObject, finsqlFakeScenario{})
	const external = "external edit on disk\n"
	f.onExport = func(f *autoExportFixture) {
		if err := os.WriteFile(f.path, []byte(external), 0o644); err != nil {
			f.t.Errorf("external disk edit: %v", err)
		}
	}

	f.save()
	f.settle()

	if got := f.diskText(); got != external {
		t.Fatalf("export overwrote a concurrent disk edit: %q", got)
	}
	if got := f.exports.Load(); got != 1 {
		t.Fatalf("exportobjects calls = %d, want 1", got)
	}
}

func TestFinsqlAutoExportErrorKeepsCompileResult(t *testing.T) {
	f := newAutoExportFixture(t, true, finsqlTestObject, finsqlFakeScenario{})
	f.exportErr = errors.New("exportobjects failed")

	f.save()
	f.settle()

	if got := f.exports.Load(); got != 1 {
		t.Fatalf("exportobjects calls = %d, want 1", got)
	}
	if got := f.srv.finsql.DiagnosticsForURI(f.uri); len(got) != 0 {
		t.Fatalf("export failure published finsql diagnostics: %+v", got)
	}
	if got := f.diskText(); got != finsqlTestObject {
		t.Fatalf("export failure changed disk:\n%s", got)
	}
}

func TestFinsqlAutoExportEchoSaveLoopGuard(t *testing.T) {
	t.Run("echo within window is suppressed once", func(t *testing.T) {
		f := newAutoExportFixture(t, true, finsqlTestObject, finsqlFakeScenario{})
		f.save()
		f.settle()
		if got := f.diskText(); got != finsqlAutoExportEdited {
			t.Fatalf("auto-export did not write the export: %q", got)
		}

		f.change(2, finsqlAutoExportEdited)
		f.save()
		f.settle()
		if got := f.exports.Load(); got != 1 {
			t.Fatalf("echo didSave compiled again: exportobjects calls = %d, want 1", got)
		}

		f.save()
		f.settle()
		if got := f.exports.Load(); got != 2 {
			t.Fatalf("second save of the same text: exportobjects calls = %d, want 2 (echo is one-shot)", got)
		}
	})

	t.Run("echo after window compiles", func(t *testing.T) {
		f := newAutoExportFixture(t, true, finsqlTestObject, finsqlFakeScenario{})
		f.save()
		f.settle()

		f.clock.Advance(DefaultFinsqlAutoExportEchoWindow + time.Second)
		f.change(2, finsqlAutoExportEdited)
		f.save()
		f.settle()
		if got := f.exports.Load(); got != 2 {
			t.Fatalf("echo after the window: exportobjects calls = %d, want 2", got)
		}
	})
}

func TestFinsqlAutoExportOscillationBreaker(t *testing.T) {
	f := newAutoExportFixture(t, true, finsqlTestObject, finsqlFakeScenario{})

	// Save #1 compiles T_A, NAV exports T_B and the file is rewritten to T_B.
	f.save()
	f.settle()
	if got := f.diskText(); got != finsqlAutoExportEdited {
		t.Fatalf("save #1 disk = %q, want T_B", got)
	}

	// The editor reloads T_B, then a formatter reverts the file to T_A.
	f.change(2, finsqlAutoExportEdited)
	f.writeDisk(finsqlTestObject)
	f.change(3, finsqlTestObject)
	f.save()
	f.settle()

	if got := f.exports.Load(); got != 2 {
		t.Fatalf("save #2 exportobjects calls = %d, want 2", got)
	}
	if got := f.diskText(); got != finsqlTestObject {
		t.Fatalf("oscillation breaker wrote disk: %q, want T_A", got)
	}
	if got := f.syncState(); got != "diff" {
		t.Fatalf("SyncState after oscillation = %q, want diff", got)
	}

	// A genuinely new edit clears the guard, so the next save exports again.
	// Trailing blank lines are normalized away, so the edit changes a code line.
	distinct := strings.Replace(finsqlTestObject, "MESSAGE('Привет');", "MESSAGE('Ciao');", 1)
	f.writeDisk(distinct)
	f.change(4, distinct)
	f.save()
	f.settle()

	if got := f.exports.Load(); got != 3 {
		t.Fatalf("save #3 exportobjects calls = %d, want 3", got)
	}
	if got := f.diskText(); got != finsqlAutoExportEdited {
		t.Fatalf("auto-export after distinct edit disk = %q, want T_B", got)
	}
	if got := f.syncState(); got != "match" {
		t.Fatalf("SyncState after distinct-edit auto-export = %q, want match", got)
	}
}

func finsqlSameHash(t *testing.T, a, b string) bool {
	t.Helper()
	ha, err := finsql.NormalizedObjectHash(a)
	if err != nil {
		t.Fatal(err)
	}
	hb, err := finsql.NormalizedObjectHash(b)
	if err != nil {
		t.Fatal(err)
	}
	return ha == hb
}

func TestFinsqlNeverRan(t *testing.T) {
	cases := []struct {
		name string
		res  finsql.Result
		err  error
		want bool
	}{
		{"unrepresentable encoding", finsql.Result{OK: false}, nil, true},
		{"successful run", finsql.Result{OK: true}, nil, false},
		{"failed run with exit code", finsql.Result{OK: false, ExitCode: 1}, nil, false},
		{"failed run with command result", finsql.Result{OK: false, CommandResult: "The command failed."}, nil, false},
		{"prelaunch error", finsql.Result{OK: false}, errors.New("password required"), true},
		{"prelaunch error with exit code", finsql.Result{OK: false, ExitCode: 2}, errors.New("failed"), false},
		{"cancelled error", finsql.Result{OK: false}, context.Canceled, false},
		{"deadline error", finsql.Result{OK: false}, context.DeadlineExceeded, false},
		{"wrapped cancelled error", finsql.Result{OK: false}, fmt.Errorf("run: %w", context.Canceled), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := finsqlNeverRan(tc.res, tc.err); got != tc.want {
				t.Fatalf("finsqlNeverRan(%+v, %v) = %v, want %v", tc.res, tc.err, got, tc.want)
			}
		})
	}
}

func TestNavSyncSaveBlockedResolvesRepoFromDocument(t *testing.T) {
	t.Run("external worktree on another branch is blocked", func(t *testing.T) {
		isolateNavLockDataDir(t)
		root := navSyncRepo(t, "enu") // branch "feature"
		fin := configuredTestFinsql()
		writeNavSyncState(t, root, fin, "feature")
		cfg := config.Default()
		cfg.Finsql = fin
		srv := newFinsqlTestServer(t, root, fin)

		inRoot := DocumentSnapshot{Path: filepath.Join(root, "Codeunit50100.txt"), Text: finsqlTestObject}
		if srv.finsql.navSyncSaveBlocked(inRoot, cfg, false) {
			t.Fatal("file on the deployment branch must not be blocked")
		}

		wt := filepath.Join(t.TempDir(), "wt-feature-b")
		navSyncGit(t, root, "worktree", "add", "-b", "feature-b", wt)
		external := DocumentSnapshot{Path: filepath.Join(wt, "Codeunit50100.txt"), Text: finsqlTestObject}
		if !srv.finsql.navSyncSaveBlocked(external, cfg, false) {
			t.Fatal("file from external worktree on feature-b must be blocked when DB is on feature")
		}
	})

	t.Run("nested repo in non-git parent is not falsely blocked", func(t *testing.T) {
		isolateNavLockDataDir(t)
		parent := t.TempDir()
		nested := filepath.Join(parent, "nested")
		if err := os.MkdirAll(nested, 0o755); err != nil {
			t.Fatal(err)
		}
		navSyncGit(t, nested, "init", "-b", "feature")
		navSyncGit(t, nested, "config", "user.name", "NAV Sync Test")
		navSyncGit(t, nested, "config", "user.email", "navsync@example.com")
		navSyncGit(t, nested, "config", "commit.gpgsign", "false")
		navSyncWriteFile(t, filepath.Join(nested, "README.md"), "demo\n")
		navSyncGit(t, nested, "add", "-A")
		navSyncGit(t, nested, "commit", "-m", "base")

		fin := configuredTestFinsql()
		writeNavSyncState(t, nested, fin, "feature")
		cfg := config.Default()
		cfg.Finsql = fin
		srv := newFinsqlTestServer(t, parent, fin)

		snap := DocumentSnapshot{Path: filepath.Join(nested, "Codeunit50100.txt"), Text: finsqlTestObject}
		if srv.finsql.navSyncSaveBlocked(snap, cfg, false) {
			t.Fatal("file in nested repo on the deployment branch must not be blocked")
		}
	})
}

func TestFinsqlOnDidSaveReturnsPromptlyAndBlocksAsync(t *testing.T) {
	isolateNavLockDataDir(t)
	root := navSyncRepo(t, "enu")
	fin := configuredTestFinsql()
	fin.CompileOnSave = true
	writeNavSyncState(t, root, fin, "feature")
	wt := filepath.Join(t.TempDir(), "wt-feature-b")
	navSyncGit(t, root, "worktree", "add", "-b", "feature-b", wt)
	wtPath := filepath.Join(wt, "Codeunit50100.txt")
	navSyncWriteFile(t, wtPath, finsqlTestObject)

	srv := newFinsqlTestServer(t, root, fin)
	ctrl, _ := newFinsqlTestController(t, srv)
	snap := DocumentSnapshot{URI: PathToFileURI(wtPath), Path: wtPath, Text: finsqlTestObject}

	start := time.Now()
	ctrl.OnDidSave(snap)
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("OnDidSave blocked for %v, want prompt return (git check must be async)", elapsed)
	}

	done := make(chan struct{})
	go func() {
		ctrl.compiles.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("async compile goroutine did not finish")
	}
	if got := ctrl.DiagnosticsForURI(snap.URI); len(got) != 0 {
		t.Fatalf("blocked compileOnSave published diagnostics: %+v", got)
	}
	if data, err := os.ReadFile(wtPath); err != nil || string(data) != finsqlTestObject {
		t.Fatalf("blocked compileOnSave changed disk: %q, %v", data, err)
	}
}

func navSyncStateRecordForTest(t *testing.T, fin config.FinsqlConfig) (rowVersion, source string) {
	t.Helper()
	dir, err := navlock.DataDir()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, navlock.DatabaseID(fin), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	var st struct {
		Objects map[string]struct {
			RowVersion string
			Source     string
		}
	}
	if err := json.Unmarshal(data, &st); err != nil {
		t.Fatal(err)
	}
	rec := st.Objects["Codeunit-50100"]
	return rec.RowVersion, rec.Source
}

func TestFinsqlInvalidateSkippedWhenNeverRan(t *testing.T) {
	fake := buildFakeFinsql(t)

	runCompile := func(t *testing.T, text string, scenario finsqlFakeScenario) (config.FinsqlConfig, []LSPDiagnostic) {
		t.Helper()
		isolateNavLockDataDir(t)
		root := navSyncRepo(t, "enu")
		fin := configuredTestFinsql()
		writeNavSyncState(t, root, fin, "feature")
		scenarioPath := filepath.Join(root, "scenario.json")
		writeFinsqlScenario(t, scenarioPath, scenario)
		t.Setenv("PREREVIEWCAL_FINSQL", fake)
		t.Setenv("FINSQL_FAKE_SCENARIO", scenarioPath)
		srv := newFinsqlTestServer(t, root, fin)
		ctrl, events := newFinsqlTestController(t, srv)
		snap := openFinsqlDoc(t, srv, filepath.Join(root, "Codeunit50100.txt"), text)
		if _, err := ctrl.CompileURI(snap.URI); err != nil {
			t.Fatal(err)
		}
		ev := waitFinsqlEvent(t, events)
		return fin, ev.diags
	}

	t.Run("unrepresentable encoding does not invalidate", func(t *testing.T) {
		text := strings.Replace(finsqlTestObject, "MESSAGE('Привет');", "MESSAGE('Price €');", 1)
		fin, diags := runCompile(t, text, finsqlFakeScenario{})
		if len(diags) == 0 {
			t.Fatal("expected unrepresentable-encoding diagnostics")
		}
		rv, source := navSyncStateRecordForTest(t, fin)
		if rv != "0001" || source != "import" {
			t.Fatalf("state after pre-launch failure = rowVersion %q source %q, want 0001/import (unchanged)", rv, source)
		}
	})

	t.Run("actual finsql failure does invalidate", func(t *testing.T) {
		fin, diags := runCompile(t, finsqlTestObject, finsqlFakeScenario{
			CompileLogPath:       finsqlFixture(t, "enu_compile_error.log"),
			CompileNavResultPath: finsqlFixture(t, "navcommandresult_failure_enu.txt"),
		})
		if len(diags) == 0 {
			t.Fatal("expected compile failure diagnostics")
		}
		rv, source := navSyncStateRecordForTest(t, fin)
		if rv != "" || source != "external" {
			t.Fatalf("state after actual run = rowVersion %q source %q, want empty/external", rv, source)
		}
	})
}
