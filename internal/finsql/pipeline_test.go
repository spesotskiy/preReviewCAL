package finsql

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"prereviewcal/internal/codec"
	"prereviewcal/internal/config"
)

func buildFakeFinsql(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(wd, "..", "..", "testdata", "finsql", "fake_finsql.go")
	data, err := os.ReadFile(src)
	if err != nil {
		t.Fatalf("read fake helper source: %v", err)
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

type fakeScenario struct {
	ImportLogPath        string `json:"import_log_path,omitempty"`
	ImportLogText        string `json:"import_log_text,omitempty"`
	ImportNavResult      string `json:"import_nav_result,omitempty"`
	ImportNavResultPath  string `json:"import_nav_result_path,omitempty"`
	CompileLogPath       string `json:"compile_log_path,omitempty"`
	CompileLogText       string `json:"compile_log_text,omitempty"`
	CompileNavResult     string `json:"compile_nav_result,omitempty"`
	CompileNavResultPath string `json:"compile_nav_result_path,omitempty"`
	ExportSourcePath     string `json:"export_source_path,omitempty"`
	ExportLogPath        string `json:"export_log_path,omitempty"`
	ExportLogText        string `json:"export_log_text,omitempty"`
	ExportNavResult      string `json:"export_nav_result,omitempty"`
	ExportNavResultPath  string `json:"export_nav_result_path,omitempty"`
	NavResultInWorkDir   bool   `json:"nav_result_in_work_dir,omitempty"`
	OmitNavResult        bool   `json:"omit_nav_result,omitempty"`
	SleepMs              int    `json:"sleep_ms,omitempty"`
	ExitCode             *int   `json:"exit_code,omitempty"`
}

type capturedInvocation struct {
	Args     string            `json:"args"`
	Params   map[string]string `json:"params"`
	Command  string            `json:"command"`
	FilePath string            `json:"file_path"`
	FileHex  string            `json:"file_hex"`
	LogPath  string            `json:"log_path"`
	Cwd      string            `json:"cwd"`
	PID      int               `json:"pid"`
}

const pipelineSampleObject = `OBJECT Codeunit 50100 Sales Helper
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

func fixturePath(t *testing.T, name string) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(wd, "..", "..", "testdata", "finsql", name)
}

func writeScenario(t *testing.T, path string, sc fakeScenario) {
	t.Helper()
	data, err := json.Marshal(sc)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func readCapturedInvocations(t *testing.T, path string) []capturedInvocation {
	t.Helper()
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var out []capturedInvocation
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var inv capturedInvocation
		if err := json.Unmarshal([]byte(line), &inv); err != nil {
			t.Fatalf("parse capture line %q: %v", line, err)
		}
		out = append(out, inv)
	}
	return out
}

func readResultJSON(t *testing.T, path string) (Result, map[string]any) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read result JSON %s: %v", path, err)
	}
	var typed Result
	if err := json.Unmarshal(data, &typed); err != nil {
		t.Fatalf("unmarshal result JSON: %v\n%s", err, data)
	}
	var generic map[string]any
	if err := json.Unmarshal(data, &generic); err != nil {
		t.Fatalf("unmarshal generic result JSON: %v", err)
	}
	return typed, generic
}

func testFinsqlConfig() config.FinsqlConfig {
	cfg := config.DefaultFinsql()
	cfg.ServerName = `.\NAVDEMO`
	cfg.Database = "Demo Database NAV (10-0)"
	cfg.NavServerName = "NAVSERVER"
	cfg.NavServerInstance = "DynamicsNAV100"
	cfg.NavServerManagementPort = 7045
	cfg.SynchronizeSchemaChanges = "force"
	cfg.TimeoutSeconds = 60
	return cfg
}

func TestFinsqlPipeline(t *testing.T) {
	fakeExe := buildFakeFinsql(t)
	fixedNow := time.Date(2026, 12, 19, 14, 5, 6, 0, time.UTC)

	t.Run("import_and_compile_success", func(t *testing.T) {
		tmp := t.TempDir()
		workFile := filepath.Join(tmp, "c50100 - Sales Helper.txt")
		// UTF-8 with BOM and LF endings: working file must stay untouched.
		workingBytes := append([]byte{0xEF, 0xBB, 0xBF}, []byte(strings.ReplaceAll(pipelineSampleObject, "\r\n", "\n"))...)
		if err := os.WriteFile(workFile, workingBytes, 0o644); err != nil {
			t.Fatal(err)
		}
		scenarioPath := filepath.Join(tmp, "scenario.json")
		capturePath := filepath.Join(tmp, "capture.jsonl")
		writeScenario(t, scenarioPath, fakeScenario{})
		t.Setenv("FINSQL_FAKE_SCENARIO", scenarioPath)
		t.Setenv("FINSQL_FAKE_CAPTURE", capturePath)
		t.Setenv("PREREVIEWCAL_FINSQL", fakeExe)

		cfg := testFinsqlConfig()
		cfg.Path = filepath.Join(tmp, "wrong-path-should-be-overridden-by-env.exe")
		resultDir := filepath.Join(tmp, ".prereviewcal", "compile")
		runner := NewRunner(cfg, WithClock(func() time.Time { return fixedNow }), WithLanguage("rus"), WithResultDir(resultDir), WithWorkingDir(tmp))

		res, err := runner.CompileFile(context.Background(), workFile)
		if err != nil {
			t.Fatalf("CompileFile failed: %v", err)
		}
		if !res.OK || res.ExitCode != 0 {
			t.Fatalf("res not OK: %+v", res)
		}
		if res.ObjectType != "Codeunit" || res.ObjectID != 50100 {
			t.Fatalf("object metadata = %s %d", res.ObjectType, res.ObjectID)
		}
		if len(res.Diagnostics) != 0 {
			t.Fatalf("expected 0 diagnostics, got %+v", res.Diagnostics)
		}
		if res.Timestamp != "2026-12-19T14:05:06Z" {
			t.Fatalf("timestamp = %q", res.Timestamp)
		}
		if !strings.Contains(res.CommandResult, "completed successfully") {
			t.Fatalf("commandResult = %q", res.CommandResult)
		}

		invs := readCapturedInvocations(t, capturePath)
		if len(invs) != 2 {
			t.Fatalf("invocations = %d, want 2: %+v", len(invs), invs)
		}
		imp := invs[0]
		if imp.Command != "importobjects" || imp.Params["command"] != "importobjects" {
			t.Fatalf("first command = %+v", imp)
		}
		if imp.Params["importaction"] != "overwrite" {
			t.Fatalf("importaction = %q", imp.Params["importaction"])
		}
		if imp.Params["servername"] != `.\NAVDEMO` || imp.Params["database"] != "Demo Database NAV (10-0)" {
			t.Fatalf("connection params = %+v", imp.Params)
		}
		if imp.Params["ntauthentication"] != "yes" {
			t.Fatalf("ntauthentication = %q", imp.Params["ntauthentication"])
		}
		if imp.Params["synchronizeschemachanges"] != "force" {
			t.Fatalf("synchronizeschemachanges = %q", imp.Params["synchronizeschemachanges"])
		}
		if imp.Params["navservername"] != "NAVSERVER" || imp.Params["navserverinstance"] != "DynamicsNAV100" || imp.Params["navservermanagementport"] != "7045" {
			t.Fatalf("nav server params = %+v", imp.Params)
		}
		if imp.Params["file"] == "" || imp.Params["file"] == workFile {
			t.Fatalf("import file must be a temp file, got %q", imp.Params["file"])
		}
		if imp.Params["logfile"] == "" {
			t.Fatalf("logfile missing")
		}
		if _, err := os.Stat(imp.Params["file"]); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("temporary import file %q should be cleaned up after operation", imp.Params["file"])
		}

		comp := invs[1]
		if comp.Command != "compileobjects" || comp.Params["filter"] != "Type=Codeunit;ID=50100" {
			t.Fatalf("second command = %+v", comp)
		}
		if comp.Params["logfile"] == "" || comp.Params["database"] != "Demo Database NAV (10-0)" {
			t.Fatalf("compile params = %+v", comp.Params)
		}
		if comp.Params["file"] != "" {
			t.Fatalf("compileobjects should not pass file=: %q", comp.Params["file"])
		}

		encoded, err := hex.DecodeString(imp.FileHex)
		if err != nil {
			t.Fatalf("decode captured hex: %v", err)
		}
		if len(encoded) >= 3 && encoded[0] == 0xEF && encoded[1] == 0xBB && encoded[2] == 0xBF {
			t.Fatalf("temporary import file must not contain UTF-8 BOM")
		}
		decoded, err := codec.Decode(encoded, "cp866")
		if err != nil {
			t.Fatalf("decode temp file as cp866: %v", err)
		}
		if strings.Contains(strings.ReplaceAll(decoded, "\r\n", ""), "\n") {
			t.Fatalf("temporary import file must use CRLF only:\n%s", decoded)
		}
		for _, want := range []string{
			"Date=19.12.26;",
			"Time=14:05:06;",
			"Modified=Yes;",
			"Version List=NAVW17.00;",
			"Привет",
			"Обработано",
		} {
			if !strings.Contains(decoded, want) {
				t.Fatalf("temporary import file missing %q:\n%s", want, decoded)
			}
		}

		after, err := os.ReadFile(workFile)
		if err != nil {
			t.Fatal(err)
		}
		if !bytesEqual(after, workingBytes) {
			t.Fatalf("working file was modified by import")
		}

		resultPath := filepath.Join(resultDir, "Codeunit50100.json")
		typed, generic := readResultJSON(t, resultPath)
		if !typed.OK || typed.ExitCode != 0 || len(typed.Diagnostics) != 0 {
			t.Fatalf("result JSON = %+v", typed)
		}
		if typed.ObjectType != "Codeunit" || typed.ObjectID != 50100 || typed.FilePath == "" || typed.Timestamp == "" || typed.CommandResult == "" {
			t.Fatalf("result JSON missing fields: %+v", typed)
		}
		diagsAny, ok := generic["diagnostics"].([]any)
		if !ok || len(diagsAny) != 0 {
			t.Fatalf("diagnostics must serialize as empty array, got %#v", generic["diagnostics"])
		}
	})

	t.Run("unrepresentable_character_no_finsql_call", func(t *testing.T) {
		tmp := t.TempDir()
		workFile := filepath.Join(tmp, "c50100 - Sales Helper.txt")
		text := strings.ReplaceAll(pipelineSampleObject, "MESSAGE('Привет');", "MESSAGE('Price € and smile 😀');")
		workingBytes := []byte(text)
		if err := os.WriteFile(workFile, workingBytes, 0o644); err != nil {
			t.Fatal(err)
		}
		scenarioPath := filepath.Join(tmp, "scenario.json")
		capturePath := filepath.Join(tmp, "capture.jsonl")
		writeScenario(t, scenarioPath, fakeScenario{})
		t.Setenv("FINSQL_FAKE_SCENARIO", scenarioPath)
		t.Setenv("FINSQL_FAKE_CAPTURE", capturePath)
		t.Setenv("PREREVIEWCAL_FINSQL", fakeExe)

		cfg := testFinsqlConfig()
		resultDir := filepath.Join(tmp, ".prereviewcal", "compile")
		runner := NewRunner(cfg, WithClock(func() time.Time { return fixedNow }), WithLanguage("rus"), WithResultDir(resultDir), WithWorkingDir(tmp))

		res, err := runner.CompileFile(context.Background(), workFile)
		if err != nil {
			t.Fatalf("CompileFile returned error: %v", err)
		}
		if res.OK || res.ExitCode != 0 || res.CommandResult != "" {
			t.Fatalf("unrepresentable result = %+v", res)
		}
		if len(res.Diagnostics) != 2 {
			t.Fatalf("expected diagnostics for euro and emoji, got %+v", res.Diagnostics)
		}
		euroOffset := strings.Index(text, "€")
		for _, d := range res.Diagnostics {
			if d.Severity != "error" {
				t.Fatalf("severity = %q", d.Severity)
			}
			if !strings.Contains(d.Message, "cp866") {
				t.Fatalf("message should mention encoding: %q", d.Message)
			}
		}
		d0 := res.Diagnostics[0]
		if d0.Start != euroOffset || !strings.Contains(d0.Message, "€") || d0.Line != 13 {
			t.Fatalf("euro diagnostic = %+v, want start %d line 13", d0, euroOffset)
		}
		if d0.End <= d0.Start {
			t.Fatalf("euro diagnostic end = %d, start %d", d0.End, d0.Start)
		}
		if invs := readCapturedInvocations(t, capturePath); len(invs) != 0 {
			t.Fatalf("finsql must not be invoked on unrepresentable character, got %+v", invs)
		}
		after, _ := os.ReadFile(workFile)
		if !bytesEqual(after, workingBytes) {
			t.Fatalf("working file must be unchanged")
		}
		typed, generic := readResultJSON(t, filepath.Join(resultDir, "Codeunit50100.json"))
		if typed.OK || len(typed.Diagnostics) != 2 {
			t.Fatalf("result JSON = %+v", typed)
		}
		if diagsAny, ok := generic["diagnostics"].([]any); !ok || len(diagsAny) != 2 {
			t.Fatalf("diagnostics JSON = %#v", generic["diagnostics"])
		}
	})

	t.Run("compile_failure_exit0_then_success", func(t *testing.T) {
		tmp := t.TempDir()
		workFile := filepath.Join(tmp, "c50100 - Sales Helper.txt")
		workingBytes := []byte(pipelineSampleObject)
		if err := os.WriteFile(workFile, workingBytes, 0o644); err != nil {
			t.Fatal(err)
		}
		scenarioPath := filepath.Join(tmp, "scenario.json")
		capturePath := filepath.Join(tmp, "capture.jsonl")
		resultDir := filepath.Join(tmp, ".prereviewcal", "compile")
		writeScenario(t, scenarioPath, fakeScenario{
			CompileLogPath:       fixturePath(t, "enu_compile_error.log"),
			CompileNavResultPath: fixturePath(t, "navcommandresult_failure_enu.txt"),
		})
		t.Setenv("FINSQL_FAKE_SCENARIO", scenarioPath)
		t.Setenv("FINSQL_FAKE_CAPTURE", capturePath)
		t.Setenv("PREREVIEWCAL_FINSQL", fakeExe)

		runner := NewRunner(testFinsqlConfig(), WithClock(func() time.Time { return fixedNow }), WithLanguage("rus"), WithResultDir(resultDir), WithWorkingDir(tmp))
		res, err := runner.CompileFile(context.Background(), workFile)
		if err != nil {
			t.Fatalf("CompileFile failed: %v", err)
		}
		if res.OK {
			t.Fatalf("compile failure must have OK=false: %+v", res)
		}
		if res.ExitCode != 0 {
			t.Fatalf("fake exit code was 0; result exitCode = %d", res.ExitCode)
		}
		if !strings.Contains(res.CommandResult, "The command failed") {
			t.Fatalf("commandResult = %q", res.CommandResult)
		}
		if len(res.Diagnostics) != 2 {
			t.Fatalf("diagnostics = %d, want 2: %+v", len(res.Diagnostics), res.Diagnostics)
		}
		d0 := res.Diagnostics[0]
		if d0.Severity != "error" || d0.Procedure != "ProcessEntries" || d0.Line != 24 || !strings.Contains(d0.Message, "Undefined variable 'ItemNo'") {
			t.Fatalf("first diagnostic = %+v", d0)
		}
		if d0.Start < 0 || d0.End <= d0.Start || d0.Raw == "" {
			t.Fatalf("first diagnostic range/raw missing: %+v", d0)
		}
		d1 := res.Diagnostics[1]
		if d1.Trigger != "OnRun" || d1.Line != 12 || !strings.Contains(d1.Message, "missing semicolon") {
			t.Fatalf("second diagnostic (bound by trigger name) = %+v", d1)
		}

		resultPath := filepath.Join(resultDir, "Codeunit50100.json")
		typed, generic := readResultJSON(t, resultPath)
		if typed.OK || typed.ExitCode != 0 || len(typed.Diagnostics) != 2 {
			t.Fatalf("result JSON = %+v", typed)
		}
		diag0 := generic["diagnostics"].([]any)[0].(map[string]any)
		for _, field := range []string{"message", "severity", "line", "start", "end", "procedure", "trigger", "raw"} {
			if _, ok := diag0[field]; !ok {
				t.Fatalf("diagnostic JSON missing field %q: %#v", field, diag0)
			}
		}

		// Second run with a successful compilation must clear diagnostics and
		// overwrite the result JSON with ok=true and an empty diagnostics array.
		writeScenario(t, scenarioPath, fakeScenario{})
		res2, err := runner.CompileFile(context.Background(), workFile)
		if err != nil {
			t.Fatalf("second CompileFile failed: %v", err)
		}
		if !res2.OK || res2.ExitCode != 0 || res2.Diagnostics == nil || len(res2.Diagnostics) != 0 {
			t.Fatalf("second compile result = %+v", res2)
		}
		typed2, generic2 := readResultJSON(t, resultPath)
		if !typed2.OK || len(typed2.Diagnostics) != 0 {
			t.Fatalf("second result JSON = %+v", typed2)
		}
		if diagsAny, ok := generic2["diagnostics"].([]any); !ok || len(diagsAny) != 0 {
			t.Fatalf("second diagnostics JSON = %#v", generic2["diagnostics"])
		}
		if invs := readCapturedInvocations(t, capturePath); len(invs) != 4 {
			t.Fatalf("expected 4 invocations across two compiles, got %d", len(invs))
		}
	})

	t.Run("compile_log_error_overrides_success_result", func(t *testing.T) {
		tmp := t.TempDir()
		workFile := filepath.Join(tmp, "c50100 - Sales Helper.txt")
		if err := os.WriteFile(workFile, []byte(pipelineSampleObject), 0o644); err != nil {
			t.Fatal(err)
		}
		scenarioPath := filepath.Join(tmp, "scenario.json")
		writeScenario(t, scenarioPath, fakeScenario{
			CompileLogPath: fixturePath(t, "rus_compile_error.log"),
			// default nav result reports [0] success; logfile errors must win.
		})
		t.Setenv("FINSQL_FAKE_SCENARIO", scenarioPath)
		t.Setenv("FINSQL_FAKE_CAPTURE", filepath.Join(tmp, "capture.jsonl"))
		t.Setenv("PREREVIEWCAL_FINSQL", fakeExe)

		runner := NewRunner(testFinsqlConfig(), WithClock(func() time.Time { return fixedNow }), WithLanguage("rus"), WithResultDir(filepath.Join(tmp, "results")), WithWorkingDir(tmp))
		res, err := runner.CompileFile(context.Background(), workFile)
		if err != nil {
			t.Fatalf("CompileFile: %v", err)
		}
		if res.OK {
			t.Fatalf("logfile compile error must yield OK=false even with [0] command result: %+v", res)
		}
		if len(res.Diagnostics) != 2 || !strings.Contains(res.CommandResult, "completed successfully") {
			t.Fatalf("result = %+v", res)
		}
		if res.Diagnostics[0].Procedure != "ProcessEntries" || res.Diagnostics[0].Line != 24 {
			t.Fatalf("RUS inline diagnostic = %+v", res.Diagnostics[0])
		}
		if res.Diagnostics[1].Trigger != "OnRun" || res.Diagnostics[1].Line != 12 {
			t.Fatalf("RUS trigger diagnostic = %+v", res.Diagnostics[1])
		}
	})

	t.Run("export_multi_object_clean_and_naming", func(t *testing.T) {
		tmp := t.TempDir()
		exportSource := filepath.Join(tmp, "export_cp866.txt")
		outDir := filepath.Join(tmp, "out")
		obj1 := strings.Replace(
			strings.Replace(pipelineSampleObject, "OBJECT Codeunit 50100 Sales Helper", "OBJECT Codeunit 50100 Sales Helper", 1),
			"    Version List=NAVW17.00;", "    Version List=NAVW17.00;", 1)
		obj2 := `OBJECT Codeunit 50101 Price Calc
{
  OBJECT-PROPERTIES
  {
    Date=19.12.26;
    Time=14:05:06;
    Modified=Yes;
    Version List=NAVW17.01;
  }
  CODE
  {
    PROCEDURE Calc@1();
    BEGIN
      MESSAGE('Цена');
    END;
  }
}
`
		exportText := obj1 + "\r\n" + obj2
		encodedExport, unrep, err := codec.Encode(exportText, "cp866")
		if err != nil || len(unrep) > 0 {
			t.Fatalf("encode export fixture: err=%v unrep=%+v", err, unrep)
		}
		if err := os.WriteFile(exportSource, encodedExport, 0o644); err != nil {
			t.Fatal(err)
		}
		scenarioPath := filepath.Join(tmp, "scenario.json")
		capturePath := filepath.Join(tmp, "capture.jsonl")
		writeScenario(t, scenarioPath, fakeScenario{ExportSourcePath: exportSource})
		t.Setenv("FINSQL_FAKE_SCENARIO", scenarioPath)
		t.Setenv("FINSQL_FAKE_CAPTURE", capturePath)
		t.Setenv("PREREVIEWCAL_FINSQL", fakeExe)

		naming := config.Default().FileNaming
		runner := NewRunner(testFinsqlConfig(), WithClock(func() time.Time { return fixedNow }), WithLanguage("rus"), WithResultDir(filepath.Join(tmp, "results")), WithWorkingDir(tmp))
		res, err := runner.ExportObjects(context.Background(), "Type=Codeunit;ID=50100..50101", outDir, naming)
		if err != nil {
			t.Fatalf("ExportObjects: %v", err)
		}
		if !res.OK || len(res.Files) != 2 {
			t.Fatalf("export result = %+v", res)
		}
		if len(res.Diagnostics) != 0 {
			t.Fatalf("export diagnostics = %+v", res.Diagnostics)
		}

		invs := readCapturedInvocations(t, capturePath)
		if len(invs) != 1 || invs[0].Command != "exportobjects" {
			t.Fatalf("export invocations = %+v", invs)
		}
		if invs[0].Params["filter"] != "Type=Codeunit;ID=50100..50101" {
			t.Fatalf("export filter = %q", invs[0].Params["filter"])
		}
		if invs[0].Params["file"] == "" || invs[0].Params["logfile"] == "" {
			t.Fatalf("export params = %+v", invs[0].Params)
		}

		expectNames := []string{
			naming.FormatFilename("Codeunit", 50100, "Sales Helper"),
			naming.FormatFilename("Codeunit", 50101, "Price Calc"),
		}
		for i, name := range expectNames {
			path := filepath.Join(outDir, name)
			if res.Files[i].FilePath != path {
				t.Fatalf("files[%d].FilePath = %q, want %q", i, res.Files[i].FilePath, path)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read exported %s: %v", path, err)
			}
			if len(data) >= 3 && data[0] == 0xEF && data[1] == 0xBB && data[2] == 0xBF {
				t.Fatalf("exported %s must not have BOM", path)
			}
			text := string(data)
			if strings.Contains(strings.ReplaceAll(text, "\r\n", ""), "\n") {
				t.Fatalf("exported %s must use CRLF", path)
			}
			if !strings.Contains(text, "    Date=;\r\n") || !strings.Contains(text, "    Time=;\r\n") {
				t.Fatalf("exported %s OBJECT-PROPERTIES not cleaned:\n%s", path, text)
			}
			if strings.Contains(text, "Modified=") {
				t.Fatalf("exported %s still contains Modified line:\n%s", path, text)
			}
		}
		first, _ := os.ReadFile(filepath.Join(outDir, expectNames[0]))
		if !strings.Contains(string(first), "Version List=NAVW17.00;") || !strings.Contains(string(first), "Обработано %1") {
			t.Fatalf("first exported object lost Version List or code:\n%s", first)
		}
		second, _ := os.ReadFile(filepath.Join(outDir, expectNames[1]))
		if !strings.Contains(string(second), "Version List=NAVW17.01;") || !strings.Contains(string(second), "MESSAGE('Цена');") {
			t.Fatalf("second exported object content wrong:\n%s", second)
		}
	})

	t.Run("export_failure_from_navresult", func(t *testing.T) {
		tmp := t.TempDir()
		scenarioPath := filepath.Join(tmp, "scenario.json")
		writeScenario(t, scenarioPath, fakeScenario{
			ExportNavResultPath: fixturePath(t, "navcommandresult_failure_enu.txt"),
		})
		t.Setenv("FINSQL_FAKE_SCENARIO", scenarioPath)
		t.Setenv("FINSQL_FAKE_CAPTURE", filepath.Join(tmp, "capture.jsonl"))
		t.Setenv("PREREVIEWCAL_FINSQL", fakeExe)

		runner := NewRunner(testFinsqlConfig(), WithResultDir(filepath.Join(tmp, "results")), WithWorkingDir(tmp))
		res, err := runner.ExportObjects(context.Background(), "Type=Codeunit;ID=50100", filepath.Join(tmp, "out"), config.Default().FileNaming)
		if err != nil {
			t.Fatalf("ExportObjects: %v", err)
		}
		if res.OK || res.ExitCode != 0 || len(res.Diagnostics) != 1 {
			t.Fatalf("export failure result = %+v", res)
		}
		if !strings.Contains(res.Diagnostics[0].Message, "The command failed") || res.Diagnostics[0].Severity != "error" {
			t.Fatalf("export failure diagnostic = %+v", res.Diagnostics[0])
		}
	})

	t.Run("concurrent_calls_are_serialized", func(t *testing.T) {
		tmp := t.TempDir()
		file1 := filepath.Join(tmp, "c50100 - Sales Helper.txt")
		file2 := filepath.Join(tmp, "c50101 - Price Calc.txt")
		if err := os.WriteFile(file1, []byte(pipelineSampleObject), 0o644); err != nil {
			t.Fatal(err)
		}
		obj2 := strings.Replace(pipelineSampleObject, "OBJECT Codeunit 50100 Sales Helper", "OBJECT Codeunit 50101 Price Calc", 1)
		obj2 = strings.Replace(obj2, "PROCEDURE ProcessEntries@1", "PROCEDURE Calc@1", 1)
		if err := os.WriteFile(file2, []byte(obj2), 0o644); err != nil {
			t.Fatal(err)
		}
		scenarioPath := filepath.Join(tmp, "scenario.json")
		eventPath := filepath.Join(tmp, "events.log")
		writeScenario(t, scenarioPath, fakeScenario{SleepMs: 120})
		t.Setenv("FINSQL_FAKE_SCENARIO", scenarioPath)
		t.Setenv("FINSQL_FAKE_CAPTURE", filepath.Join(tmp, "capture.jsonl"))
		t.Setenv("FINSQL_FAKE_EVENTLOG", eventPath)
		t.Setenv("PREREVIEWCAL_FINSQL", fakeExe)

		runner := NewRunner(testFinsqlConfig(), WithResultDir(filepath.Join(tmp, "results")), WithWorkingDir(tmp))
		var wg sync.WaitGroup
		errs := make([]error, 2)
		results := make([]Result, 2)
		files := []string{file1, file2}
		for i := range files {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				results[i], errs[i] = runner.CompileFile(context.Background(), files[i])
			}(i)
		}
		wg.Wait()
		for i := range files {
			if errs[i] != nil {
				t.Fatalf("goroutine %d error: %v", i, errs[i])
			}
			if !results[i].OK {
				t.Fatalf("goroutine %d result not ok: %+v", i, results[i])
			}
		}
		data, err := os.ReadFile(eventPath)
		if err != nil {
			t.Fatalf("read event log: %v", err)
		}
		var events []string
		for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
			if line != "" {
				events = append(events, line)
			}
		}
		if len(events) != 8 {
			t.Fatalf("events = %d, want 8: %v", len(events), events)
		}
		for i, ev := range events {
			wantPrefix := "end "
			if i%2 == 0 {
				wantPrefix = "start "
			}
			if !strings.HasPrefix(ev, wantPrefix) {
				t.Fatalf("operations interleaved at event %d (%q), all events: %v", i, ev, events)
			}
		}
	})

	t.Run("cancel_kills_child_process", func(t *testing.T) {
		tmp := t.TempDir()
		workFile := filepath.Join(tmp, "c50100 - Sales Helper.txt")
		if err := os.WriteFile(workFile, []byte(pipelineSampleObject), 0o644); err != nil {
			t.Fatal(err)
		}
		scenarioPath := filepath.Join(tmp, "scenario.json")
		writeScenario(t, scenarioPath, fakeScenario{SleepMs: 5000})
		t.Setenv("FINSQL_FAKE_SCENARIO", scenarioPath)
		t.Setenv("FINSQL_FAKE_CAPTURE", filepath.Join(tmp, "capture.jsonl"))
		t.Setenv("PREREVIEWCAL_FINSQL", fakeExe)

		runner := NewRunner(testFinsqlConfig(), WithResultDir(filepath.Join(tmp, "results")), WithWorkingDir(tmp))
		ctx, cancel := context.WithCancel(context.Background())
		type callResult struct {
			res Result
			err error
		}
		done := make(chan callResult, 1)
		go func() {
			res, err := runner.CompileFile(ctx, workFile)
			done <- callResult{res: res, err: err}
		}()
		time.Sleep(150 * time.Millisecond)
		cancel()
		select {
		case got := <-done:
			if got.err == nil || !errors.Is(got.err, context.Canceled) {
				t.Fatalf("expected context.Canceled, got res=%+v err=%v", got.res, got.err)
			}
			if got.res.OK {
				t.Fatalf("canceled result must not be OK: %+v", got.res)
			}
		case <-time.After(4 * time.Second):
			cancel()
			t.Fatalf("CompileFile did not return promptly after context cancellation")
		}
	})

	t.Run("navcommandresult_in_workdir_and_exit_code_ignored", func(t *testing.T) {
		tmp := t.TempDir()
		workFile := filepath.Join(tmp, "c50100 - Sales Helper.txt")
		if err := os.WriteFile(workFile, []byte(pipelineSampleObject), 0o644); err != nil {
			t.Fatal(err)
		}
		two := 2
		scenarioPath := filepath.Join(tmp, "scenario.json")
		// Fake writes navcommandresult.txt to the working directory and exits
		// with code 2 even though the command result says success; the adapter
		// must classify by navcommandresult.txt, not exit code.
		writeScenario(t, scenarioPath, fakeScenario{NavResultInWorkDir: true, ExitCode: &two})
		t.Setenv("FINSQL_FAKE_SCENARIO", scenarioPath)
		t.Setenv("FINSQL_FAKE_CAPTURE", filepath.Join(tmp, "capture.jsonl"))
		t.Setenv("PREREVIEWCAL_FINSQL", fakeExe)

		runner := NewRunner(testFinsqlConfig(), WithResultDir(filepath.Join(tmp, "results")), WithWorkingDir(tmp))
		res, err := runner.ImportFile(context.Background(), workFile)
		if err != nil {
			t.Fatalf("ImportFile: %v", err)
		}
		if !res.OK || res.ExitCode != 2 {
			t.Fatalf("result should succeed by navcommandresult.txt despite exit code 2: %+v", res)
		}
	})

	t.Run("missing_navcommandresult_fails", func(t *testing.T) {
		tmp := t.TempDir()
		workFile := filepath.Join(tmp, "c50100 - Sales Helper.txt")
		if err := os.WriteFile(workFile, []byte(pipelineSampleObject), 0o644); err != nil {
			t.Fatal(err)
		}
		scenarioPath := filepath.Join(tmp, "scenario.json")
		writeScenario(t, scenarioPath, fakeScenario{OmitNavResult: true})
		t.Setenv("FINSQL_FAKE_SCENARIO", scenarioPath)
		t.Setenv("FINSQL_FAKE_CAPTURE", filepath.Join(tmp, "capture.jsonl"))
		t.Setenv("PREREVIEWCAL_FINSQL", fakeExe)

		runner := NewRunner(testFinsqlConfig(), WithResultDir(filepath.Join(tmp, "results")), WithWorkingDir(tmp))
		res, err := runner.ImportFile(context.Background(), workFile)
		if err != nil {
			t.Fatalf("ImportFile: %v", err)
		}
		if res.OK || len(res.Diagnostics) == 0 {
			t.Fatalf("missing navcommandresult.txt must fail: %+v", res)
		}
		if !strings.Contains(res.Diagnostics[0].Message, "navcommandresult.txt") {
			t.Fatalf("diagnostic = %+v", res.Diagnostics[0])
		}
	})

	t.Run("real_nav2017_compile_log_parsed_instead_of_temp_path", func(t *testing.T) {
		tmp := t.TempDir()
		workFile := filepath.Join(tmp, "c50100 - Sales Helper.txt")
		if err := os.WriteFile(workFile, []byte(pipelineSampleObject), 0o644); err != nil {
			t.Fatal(err)
		}
		scenarioPath := filepath.Join(tmp, "scenario.json")
		writeScenario(t, scenarioPath, fakeScenario{
			CompileLogText:   "[23462397] You have specified an unknown variable.\r\rVariabl\r\rDefine the variable under 'Global C/AL symbols'. -- Object: Codeunit 50100 Sales Helper\r\n",
			CompileNavResult: "[1] [25.12.26 16:35:12] The command completed with some errors. See the error log for more information: C:\\Users\\stanp\\AppData\\Local\\Temp\\prereviewcal-finsql-104929883\\compile.log\r\n",
		})
		t.Setenv("FINSQL_FAKE_SCENARIO", scenarioPath)
		t.Setenv("FINSQL_FAKE_CAPTURE", filepath.Join(tmp, "capture.jsonl"))
		t.Setenv("PREREVIEWCAL_FINSQL", fakeExe)

		runner := NewRunner(testFinsqlConfig(), WithClock(func() time.Time { return fixedNow }), WithLanguage("rus"), WithResultDir(filepath.Join(tmp, "results")), WithWorkingDir(tmp))
		res, err := runner.CompileFile(context.Background(), workFile)
		if err != nil {
			t.Fatalf("CompileFile: %v", err)
		}
		if res.OK {
			t.Fatalf("expected compile failure, got OK: %+v", res)
		}
		if len(res.Diagnostics) != 1 {
			t.Fatalf("diagnostics = %d, want 1: %+v", len(res.Diagnostics), res.Diagnostics)
		}
		d := res.Diagnostics[0]
		if d.Severity != "error" || d.Line != 0 {
			t.Fatalf("diagnostic metadata = %+v", d)
		}
		wantMsg := "[23462397] You have specified an unknown variable.\nVariabl\nDefine the variable under 'Global C/AL symbols'."
		if d.Message != wantMsg {
			t.Fatalf("diagnostic message =\n%q\nwant:\n%q", d.Message, wantMsg)
		}
		if strings.Contains(d.Message, "See the error log") || strings.Contains(d.Message, "prereviewcal-finsql-") {
			t.Fatalf("diagnostic must not point to deleted temp log: %q", d.Message)
		}
	})

	t.Run("real_nav2017_import_syntax_log_binds_line", func(t *testing.T) {
		tmp := t.TempDir()
		workFile := filepath.Join(tmp, "c50100 - Sales Helper.txt")
		if err := os.WriteFile(workFile, []byte(pipelineSampleObject), 0o644); err != nil {
			t.Fatal(err)
		}
		scenarioPath := filepath.Join(tmp, "scenario.json")
		writeScenario(t, scenarioPath, fakeScenario{
			ImportLogText:   "[21364758] There is a syntax error in the import on line 8 in position 2 :   BADSECTION.\r\rA '}' (ListEnd) is expected here.\r\n[0] The import stopped at line 8.\r\n",
			ImportNavResult: "[1] [25.12.26 16:35:12] The command completed with some errors. See the error log for more information: C:\\Temp\\prereviewcal-finsql-123\\import.log\r\n",
		})
		t.Setenv("FINSQL_FAKE_SCENARIO", scenarioPath)
		t.Setenv("FINSQL_FAKE_CAPTURE", filepath.Join(tmp, "capture.jsonl"))
		t.Setenv("PREREVIEWCAL_FINSQL", fakeExe)

		runner := NewRunner(testFinsqlConfig(), WithClock(func() time.Time { return fixedNow }), WithLanguage("rus"), WithResultDir(filepath.Join(tmp, "results")), WithWorkingDir(tmp))
		res, err := runner.CompileFile(context.Background(), workFile)
		if err != nil {
			t.Fatalf("CompileFile: %v", err)
		}
		if res.OK {
			t.Fatalf("expected import failure, got OK: %+v", res)
		}
		if len(res.Diagnostics) != 1 {
			t.Fatalf("diagnostics = %d, want 1: %+v", len(res.Diagnostics), res.Diagnostics)
		}
		d := res.Diagnostics[0]
		if d.Line != 8 || d.Start < 0 || d.End <= d.Start {
			t.Fatalf("expected diagnostic bound to line 8 with valid byte range, got %+v", d)
		}
		if !strings.Contains(d.Message, "[21364758]") || !strings.Contains(d.Message, "BADSECTION") {
			t.Fatalf("unexpected import diagnostic message: %q", d.Message)
		}
	})

	t.Run("unrecognized_log_text_used_as_fallback_over_temp_path", func(t *testing.T) {
		tmp := t.TempDir()
		workFile := filepath.Join(tmp, "c50100 - Sales Helper.txt")
		if err := os.WriteFile(workFile, []byte(pipelineSampleObject), 0o644); err != nil {
			t.Fatal(err)
		}
		scenarioPath := filepath.Join(tmp, "scenario.json")
		writeScenario(t, scenarioPath, fakeScenario{
			CompileLogText:   "Unexpected raw failure from NAV\r\rDetails here\r\n",
			CompileNavResult: "[1] [25.12.26 16:35:12] The command completed with some errors. See the error log for more information: C:\\Users\\John.Doe\\AppData\\Local\\Temp\\prereviewcal-finsql-999\\compile.log\r\n",
		})
		t.Setenv("FINSQL_FAKE_SCENARIO", scenarioPath)
		t.Setenv("FINSQL_FAKE_CAPTURE", filepath.Join(tmp, "capture.jsonl"))
		t.Setenv("PREREVIEWCAL_FINSQL", fakeExe)

		runner := NewRunner(testFinsqlConfig(), WithClock(func() time.Time { return fixedNow }), WithLanguage("rus"), WithResultDir(filepath.Join(tmp, "results")), WithWorkingDir(tmp))
		res, err := runner.CompileFile(context.Background(), workFile)
		if err != nil {
			t.Fatalf("CompileFile: %v", err)
		}
		if res.OK || len(res.Diagnostics) != 1 {
			t.Fatalf("expected 1 fallback diagnostic, got %+v", res)
		}
		d := res.Diagnostics[0]
		if d.Message != "Unexpected raw failure from NAV\nDetails here" {
			t.Fatalf("fallback message = %q", d.Message)
		}
		if strings.Contains(d.Message, "See the error log") || strings.Contains(d.Message, "prereviewcal-finsql-") {
			t.Fatalf("fallback message leaked deleted temp path: %q", d.Message)
		}
	})

	t.Run("empty_log_sanitizes_deleted_temp_log_path_in_command_result", func(t *testing.T) {
		tmp := t.TempDir()
		workFile := filepath.Join(tmp, "c50100 - Sales Helper.txt")
		if err := os.WriteFile(workFile, []byte(pipelineSampleObject), 0o644); err != nil {
			t.Fatal(err)
		}
		scenarioPath := filepath.Join(tmp, "scenario.json")
		writeScenario(t, scenarioPath, fakeScenario{
			CompileNavResult: "[1] [25.12.26 16:35:12] The command completed with some errors. See the error log for more information: C:\\Users\\John.Doe\\AppData\\Local\\Temp\\prereviewcal-finsql-999\\compile.log\r\n",
		})
		t.Setenv("FINSQL_FAKE_SCENARIO", scenarioPath)
		t.Setenv("FINSQL_FAKE_CAPTURE", filepath.Join(tmp, "capture.jsonl"))
		t.Setenv("PREREVIEWCAL_FINSQL", fakeExe)

		runner := NewRunner(testFinsqlConfig(), WithClock(func() time.Time { return fixedNow }), WithLanguage("rus"), WithResultDir(filepath.Join(tmp, "results")), WithWorkingDir(tmp))
		res, err := runner.CompileFile(context.Background(), workFile)
		if err != nil {
			t.Fatalf("CompileFile: %v", err)
		}
		if res.OK || len(res.Diagnostics) != 1 {
			t.Fatalf("expected 1 diagnostic, got %+v", res)
		}
		d := res.Diagnostics[0]
		if d.Message != "The command completed with some errors." {
			t.Fatalf("sanitized message = %q, want %q", d.Message, "The command completed with some errors.")
		}
		if strings.Contains(d.Message, "prereviewcal-finsql-") {
			t.Fatalf("sanitized message still contains deleted temp path: %q", d.Message)
		}
	})
}

func bytesEqual(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
