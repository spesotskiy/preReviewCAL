package lsp

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"prereviewcal/internal/config"
	"prereviewcal/internal/finsql"
)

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
