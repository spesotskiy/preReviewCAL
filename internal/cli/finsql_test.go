package cli

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"prereviewcal/internal/codec"
	"prereviewcal/internal/config"
	"prereviewcal/internal/finsql"
	"prereviewcal/internal/navlock"
)

func TestFinsqlLockHelperProcess(t *testing.T) {
	if os.Getenv("CLI_NAVLOCK_HELPER") != "1" {
		return
	}
	var cfg config.FinsqlConfig
	if err := json.Unmarshal([]byte(os.Getenv("CLI_NAVLOCK_HELPER_CFG")), &cfg); err != nil {
		os.Exit(2)
	}
	release, err := navlock.Acquire(context.Background(), cfg, os.Getenv("CLI_NAVLOCK_HELPER_WORKTREE"))
	if err != nil {
		os.Exit(2)
	}
	defer release()
	if err := os.WriteFile(os.Getenv("CLI_NAVLOCK_HELPER_READY"), []byte("ready"), 0o600); err != nil {
		os.Exit(2)
	}
	for {
		time.Sleep(time.Hour)
	}
}

func startFinsqlLockHelper(t *testing.T, cfg config.FinsqlConfig, worktree, dir string) *exec.Cmd {
	t.Helper()
	payload, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ready := filepath.Join(t.TempDir(), "ready")
	cmd := exec.Command(os.Args[0], "-test.run=^TestFinsqlLockHelperProcess$")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"CLI_NAVLOCK_HELPER=1",
		"CLI_NAVLOCK_HELPER_CFG="+string(payload),
		"CLI_NAVLOCK_HELPER_WORKTREE="+worktree,
		"CLI_NAVLOCK_HELPER_READY="+ready,
	)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("start lock helper: %v", err)
	}
	t.Cleanup(func() { stopFinsqlLockHelper(cmd) })
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(ready); err == nil {
			return cmd
		}
		if time.Now().After(deadline) {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			t.Fatalf("lock helper did not become ready: stderr=%s", stderr.String())
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func stopFinsqlLockHelper(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
}

func buildFakeFinsqlCLI(t *testing.T) string {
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

type cliFakeScenario struct {
	CompileLogPath       string `json:"compile_log_path,omitempty"`
	CompileNavResultPath string `json:"compile_nav_result_path,omitempty"`
	ExportSourcePath     string `json:"export_source_path,omitempty"`
	ExportNavResultPath  string `json:"export_nav_result_path,omitempty"`
}

type cliCaptured struct {
	Command string            `json:"command"`
	Params  map[string]string `json:"params"`
	FileHex string            `json:"file_hex"`
}

const cliSampleObject = `OBJECT Codeunit 50100 Sales Helper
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

func cliFixturePath(t *testing.T, name string) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(wd, "..", "..", "testdata", "finsql", name)
}

func writeCLIScenario(t *testing.T, path string, sc cliFakeScenario) {
	t.Helper()
	data, err := json.Marshal(sc)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func readCLICaptures(t *testing.T, path string) []cliCaptured {
	t.Helper()
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var out []cliCaptured
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var c cliCaptured
		if err := json.Unmarshal([]byte(line), &c); err != nil {
			t.Fatalf("parse capture %q: %v", line, err)
		}
		out = append(out, c)
	}
	return out
}

func writeCLIConfig(t *testing.T, dir, extra string) string {
	t.Helper()
	cfgPath := filepath.Join(dir, ".prereviewcal.json")
	content := `{
  "language": "rus",
  "fileNaming": {
    "template": "{prefix}{id} - {name}.txt"
  },
  "finsql": {
    "servername": ".",
    "database": "Demo Database NAV (10-0)",
    "navservername": "NAVSERVER",
    "navserverinstance": "DynamicsNAV100",
    "navservermanagementport": 7045,
    "synchronizeschemachanges": "yes",
    "encoding": "cp866",
    "timeoutSeconds": 30
  }
}` + extra
	if err := os.WriteFile(cfgPath, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return cfgPath
}

func TestFinsqlCLI(t *testing.T) {
	t.Setenv("PREREVIEWCAL_NAV_DATA_DIR", t.TempDir())
	fakeExe := buildFakeFinsqlCLI(t)

	t.Run("help_and_usage_errors", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		if code := runFinsqlCommand([]string{"--help"}, &stdout, &stderr); code != 0 {
			t.Fatalf("--help exit code = %d", code)
		}
		for _, want := range []string{"finsql import", "finsql compile", "finsql export", "--finsql-path", "--filter", "--out-dir", "--timeout", "--language", "--config"} {
			if !strings.Contains(stdout.String(), want) {
				t.Fatalf("help missing %q:\n%s", want, stdout.String())
			}
		}
		stdout.Reset()
		stderr.Reset()
		if code := runFinsqlCommand([]string{"compile", "--help"}, &stdout, &stderr); code != 0 {
			t.Fatalf("compile --help exit code = %d", code)
		}
		stdout.Reset()
		stderr.Reset()
		if code := runFinsqlCommand(nil, &stdout, &stderr); code != 2 {
			t.Fatalf("no args exit code = %d, want 2", code)
		}
		if code := runFinsqlCommand([]string{"bogus"}, &stdout, &stderr); code != 2 {
			t.Fatalf("unknown command exit code = %d, want 2", code)
		}
		if code := runFinsqlCommand([]string{"compile"}, &stdout, &stderr); code != 2 {
			t.Fatalf("compile without file exit code = %d, want 2", code)
		}
		if code := runFinsqlCommand([]string{"export"}, &stdout, &stderr); code != 2 {
			t.Fatalf("export without filter exit code = %d, want 2", code)
		}
		if code := runFinsqlCommand([]string{"compile", "--timeout", "-1", "x.txt"}, &stdout, &stderr); code != 2 {
			t.Fatalf("negative timeout exit code = %d, want 2", code)
		}
	})

	t.Run("validate_all_extensions_before_import", func(t *testing.T) {
		tmp := t.TempDir()
		cfg := writeCLIConfig(t, tmp, "")
		writeFile(t, cfg, strings.Replace(readFile(t, cfg), "{name}.txt", "{name}.navobj", 1))
		first := filepath.Join(tmp, "c1 - One.NAVOBJ")
		writeFile(t, first, cliSampleObject)
		capture := filepath.Join(tmp, "capture.jsonl")
		t.Setenv("PREREVIEWCAL_FINSQL", fakeExe)
		t.Setenv("FINSQL_FAKE_CAPTURE", capture)
		for _, sub := range []string{"import", "compile"} {
			for _, bad := range []string{"two.cal", "two.txt", "two.navobj.bak"} {
				var out, stderr bytes.Buffer
				code := runFinsqlCommand([]string{sub, first, bad}, &out, &stderr)
				if code != 2 || !strings.Contains(stderr.String(), bad+": expected .navobj") {
					t.Fatalf("%s: exit %d, stderr=%s", sub, code, &stderr)
				}
			}
		}
		if len(readCLICaptures(t, capture)) != 0 {
			t.Fatal("finsql ran for a rejected batch")
		}
	})

	t.Run("compile_autodiscover_config_and_language_override", func(t *testing.T) {
		tmp := t.TempDir()
		writeCLIConfig(t, tmp, "")
		workFile := filepath.Join(tmp, "c50100 - Sales Helper.txt")
		if err := os.WriteFile(workFile, []byte(cliSampleObject), 0o644); err != nil {
			t.Fatal(err)
		}
		scenarioPath := filepath.Join(tmp, "scenario.json")
		capturePath := filepath.Join(tmp, "capture.jsonl")
		writeCLIScenario(t, scenarioPath, cliFakeScenario{})
		t.Setenv("FINSQL_FAKE_SCENARIO", scenarioPath)
		t.Setenv("FINSQL_FAKE_CAPTURE", capturePath)
		t.Setenv("PREREVIEWCAL_FINSQL", fakeExe)

		var stdout, stderr bytes.Buffer
		code := runFinsqlCommand([]string{"compile", "--language", "enu", workFile}, &stdout, &stderr)
		if code != 0 {
			t.Fatalf("compile exit code = %d, stdout=%s stderr=%s", code, stdout.String(), stderr.String())
		}
		if !strings.Contains(stdout.String(), "OK Codeunit 50100") {
			t.Fatalf("stdout = %q", stdout.String())
		}
		resultPath := filepath.Join(tmp, ".prereviewcal", "compile", "Codeunit50100.json")
		data, err := os.ReadFile(resultPath)
		if err != nil {
			t.Fatalf("read result JSON: %v", err)
		}
		var result struct {
			OK          bool  `json:"ok"`
			Diagnostics []any `json:"diagnostics"`
		}
		if err := json.Unmarshal(data, &result); err != nil {
			t.Fatalf("unmarshal result JSON: %v", err)
		}
		if !result.OK || len(result.Diagnostics) != 0 {
			t.Fatalf("result JSON = %+v", result)
		}

		caps := readCLICaptures(t, capturePath)
		if len(caps) != 2 || caps[0].Command != "importobjects" || caps[1].Command != "compileobjects" {
			t.Fatalf("captures = %+v", caps)
		}
		if caps[0].Params["servername"] != "." || caps[0].Params["database"] != "Demo Database NAV (10-0)" || caps[0].Params["navservername"] != "NAVSERVER" {
			t.Fatalf("import params = %+v", caps[0].Params)
		}
		if caps[1].Params["filter"] != "Type=Codeunit;ID=50100" {
			t.Fatalf("compile filter = %q", caps[1].Params["filter"])
		}
		raw, err := hex.DecodeString(caps[0].FileHex)
		if err != nil {
			t.Fatal(err)
		}
		decoded, err := codec.Decode(raw, "cp866")
		if err != nil {
			t.Fatal(err)
		}
		// --language enu changes the default dateFormat to MM/dd/yy.
		dateRe := regexp.MustCompile(`Date=\d{2}/\d{2}/\d{2};`)
		if !dateRe.MatchString(decoded) {
			t.Fatalf("expected enu date format MM/dd/yy in temp file:\n%s", decoded)
		}
		timeRe := regexp.MustCompile(`Time=\d{2}:\d{2}:\d{2};`)
		if !timeRe.MatchString(decoded) || !strings.Contains(decoded, "Modified=Yes;") {
			t.Fatalf("time/Modified not injected:\n%s", decoded)
		}
	})

	t.Run("compile_failure_and_recovery_exit_codes", func(t *testing.T) {
		tmp := t.TempDir()
		cfgPath := writeCLIConfig(t, tmp, "")
		workFile := filepath.Join(tmp, "c50100 - Sales Helper.txt")
		if err := os.WriteFile(workFile, []byte(cliSampleObject), 0o644); err != nil {
			t.Fatal(err)
		}
		scenarioPath := filepath.Join(tmp, "scenario.json")
		capturePath := filepath.Join(tmp, "capture.jsonl")
		writeCLIScenario(t, scenarioPath, cliFakeScenario{
			CompileLogPath:       cliFixturePath(t, "enu_compile_error.log"),
			CompileNavResultPath: cliFixturePath(t, "navcommandresult_failure_enu.txt"),
		})
		t.Setenv("FINSQL_FAKE_SCENARIO", scenarioPath)
		t.Setenv("FINSQL_FAKE_CAPTURE", capturePath)
		t.Setenv("PREREVIEWCAL_FINSQL", fakeExe)

		var stdout, stderr bytes.Buffer
		code := runFinsqlCommand([]string{"compile", "--config", cfgPath, workFile}, &stdout, &stderr)
		if code != 1 {
			t.Fatalf("compile failure exit code = %d, want 1 (stderr=%s)", code, stderr.String())
		}
		if !strings.Contains(stdout.String(), "FAILED Codeunit 50100") {
			t.Fatalf("stdout = %q", stdout.String())
		}
		if !strings.Contains(stderr.String(), "error:") || !strings.Contains(stderr.String(), "Undefined variable 'ItemNo'") {
			t.Fatalf("stderr = %q", stderr.String())
		}
		resultPath := filepath.Join(tmp, ".prereviewcal", "compile", "Codeunit50100.json")
		data, _ := os.ReadFile(resultPath)
		var result struct {
			OK          bool  `json:"ok"`
			ExitCode    int   `json:"exitCode"`
			Diagnostics []any `json:"diagnostics"`
		}
		if err := json.Unmarshal(data, &result); err != nil {
			t.Fatalf("unmarshal result: %v", err)
		}
		if result.OK || result.ExitCode != 0 || len(result.Diagnostics) != 2 {
			t.Fatalf("failure result JSON = %+v", result)
		}

		writeCLIScenario(t, scenarioPath, cliFakeScenario{})
		stdout.Reset()
		stderr.Reset()
		code = runFinsqlCommand([]string{"compile", "--config", cfgPath, workFile}, &stdout, &stderr)
		if code != 0 {
			t.Fatalf("recovery compile exit code = %d, stdout=%s stderr=%s", code, stdout.String(), stderr.String())
		}
		data, _ = os.ReadFile(resultPath)
		if err := json.Unmarshal(data, &result); err != nil {
			t.Fatalf("unmarshal recovery result: %v", err)
		}
		if !result.OK || len(result.Diagnostics) != 0 {
			t.Fatalf("recovery result JSON = %+v", result)
		}
	})

	t.Run("compile_unrepresentable_returns_1", func(t *testing.T) {
		tmp := t.TempDir()
		cfgPath := writeCLIConfig(t, tmp, "")
		workFile := filepath.Join(tmp, "c50100 - Sales Helper.txt")
		content := strings.Replace(cliSampleObject, "MESSAGE('Привет');", "MESSAGE('Price €');", 1)
		if err := os.WriteFile(workFile, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		scenarioPath := filepath.Join(tmp, "scenario.json")
		capturePath := filepath.Join(tmp, "capture.jsonl")
		writeCLIScenario(t, scenarioPath, cliFakeScenario{})
		t.Setenv("FINSQL_FAKE_SCENARIO", scenarioPath)
		t.Setenv("FINSQL_FAKE_CAPTURE", capturePath)
		t.Setenv("PREREVIEWCAL_FINSQL", fakeExe)

		var stdout, stderr bytes.Buffer
		code := runFinsqlCommand([]string{"compile", "--config", cfgPath, workFile}, &stdout, &stderr)
		if code != 1 {
			t.Fatalf("exit code = %d, want 1 (stderr=%s)", code, stderr.String())
		}
		if !strings.Contains(stderr.String(), "€") || !strings.Contains(stderr.String(), "cp866") {
			t.Fatalf("stderr = %q", stderr.String())
		}
		if caps := readCLICaptures(t, capturePath); len(caps) != 0 {
			t.Fatalf("finsql must not be invoked, captures = %+v", caps)
		}
	})

	t.Run("export_uses_config_file_naming_and_cleans", func(t *testing.T) {
		tmp := t.TempDir()
		cfgPath := writeCLIConfig(t, tmp, "")
		// Customize fileNaming.template via a second config file to test FileNamingConfig usage.
		customCfg := filepath.Join(tmp, "custom.json")
		customContent := `{
  "fileNaming": {
    "template": "obj_{prefix}_{id}_{name}.navobj"
  },
  "finsql": {
    "servername": ".",
    "database": "Demo",
    "encoding": "cp866"
  }
}`
		if err := os.WriteFile(customCfg, []byte(customContent), 0o644); err != nil {
			t.Fatal(err)
		}
		_ = cfgPath

		exportSrc := filepath.Join(tmp, "export_cp866.txt")
		exportText := strings.Replace(cliSampleObject, "    Date=01.01.25;", "    Date=19.12.26;", 1)
		exportText = strings.Replace(exportText, "    Time=01:02:03;", "    Time=14:05:06;", 1)
		encoded, unrep, err := codec.Encode(exportText, "cp866")
		if err != nil || len(unrep) > 0 {
			t.Fatalf("encode export source: err=%v unrep=%+v", err, unrep)
		}
		if err := os.WriteFile(exportSrc, encoded, 0o644); err != nil {
			t.Fatal(err)
		}
		scenarioPath := filepath.Join(tmp, "scenario.json")
		capturePath := filepath.Join(tmp, "capture.jsonl")
		writeCLIScenario(t, scenarioPath, cliFakeScenario{ExportSourcePath: exportSrc})
		t.Setenv("FINSQL_FAKE_SCENARIO", scenarioPath)
		t.Setenv("FINSQL_FAKE_CAPTURE", capturePath)
		t.Setenv("PREREVIEWCAL_FINSQL", fakeExe)

		outDir := filepath.Join(tmp, "out")
		var stdout, stderr bytes.Buffer
		code := runFinsqlCommand([]string{"export", "--config", customCfg, "--out-dir", outDir, "--filter", "Type=Codeunit;ID=50100"}, &stdout, &stderr)
		if code != 0 {
			t.Fatalf("export exit code = %d, stdout=%s stderr=%s", code, stdout.String(), stderr.String())
		}
		expectedName := "obj_c_50100_Sales Helper.navobj"
		exportedPath := filepath.Join(outDir, expectedName)
		data, err := os.ReadFile(exportedPath)
		if err != nil {
			t.Fatalf("read exported file: %v", err)
		}
		text := string(data)
		if strings.Contains(text, "Modified=") || !strings.Contains(text, "Date=;") || !strings.Contains(text, "Time=;") {
			t.Fatalf("exported OBJECT-PROPERTIES not cleaned:\n%s", text)
		}
		if !strings.Contains(text, "Version List=NAVW17.00;") || !strings.Contains(text, "Привет") {
			t.Fatalf("exported content lost data:\n%s", text)
		}
		if !strings.Contains(stdout.String(), exportedPath) {
			t.Fatalf("stdout = %q, want exported path %q", stdout.String(), exportedPath)
		}
		caps := readCLICaptures(t, capturePath)
		if len(caps) != 1 || caps[0].Command != "exportobjects" || caps[0].Params["filter"] != "Type=Codeunit;ID=50100" {
			t.Fatalf("export captures = %+v", caps)
		}
	})

	t.Run("finsql_path_flag_and_invalid_config", func(t *testing.T) {
		tmp := t.TempDir()
		cfgPath := writeCLIConfig(t, tmp, "")
		workFile := filepath.Join(tmp, "c50100 - Sales Helper.txt")
		if err := os.WriteFile(workFile, []byte(cliSampleObject), 0o644); err != nil {
			t.Fatal(err)
		}
		scenarioPath := filepath.Join(tmp, "scenario.json")
		capturePath := filepath.Join(tmp, "capture.jsonl")
		writeCLIScenario(t, scenarioPath, cliFakeScenario{})
		t.Setenv("FINSQL_FAKE_SCENARIO", scenarioPath)
		t.Setenv("FINSQL_FAKE_CAPTURE", capturePath)
		t.Setenv("PREREVIEWCAL_FINSQL", "")

		var stdout, stderr bytes.Buffer
		code := runFinsqlCommand([]string{"compile", "--config", cfgPath, "--finsql-path", fakeExe, "--timeout", "20", workFile}, &stdout, &stderr)
		if code != 0 {
			t.Fatalf("--finsql-path compile exit code = %d, stderr=%s", code, stderr.String())
		}
		if caps := readCLICaptures(t, capturePath); len(caps) != 2 {
			t.Fatalf("expected 2 invocations via --finsql-path, got %+v", caps)
		}

		badCfg := filepath.Join(tmp, "bad.json")
		if err := os.WriteFile(badCfg, []byte(`{"finsql":{"encoding":"latin1"}}`), 0o644); err != nil {
			t.Fatal(err)
		}
		stdout.Reset()
		stderr.Reset()
		code = runFinsqlCommand([]string{"compile", "--config", badCfg, workFile}, &stdout, &stderr)
		if code != 2 {
			t.Fatalf("invalid finsql config exit code = %d, want 2", code)
		}
		if !strings.Contains(stderr.String(), "encoding") {
			t.Fatalf("stderr = %q", stderr.String())
		}
	})

	t.Run("config_defaults_without_config_file", func(t *testing.T) {
		// Verify loadFinsqlCLIConfig returns Finsql defaults when no config exists.
		tmp := t.TempDir()
		root, fin, baseDir, err := loadFinsqlCLIConfig("", tmp)
		if err != nil {
			t.Fatalf("loadFinsqlCLIConfig: %v", err)
		}
		if root.LanguageValue() != config.DefaultLanguage {
			t.Fatalf("root language = %q", root.LanguageValue())
		}
		if fin.EffectiveEncoding() != "cp866" || !fin.NTAuthenticationEnabled() {
			t.Fatalf("finsql defaults = %+v", fin)
		}
		if baseDir == "" {
			t.Fatalf("baseDir must not be empty")
		}
	})
}

func cliNavlockTestConfig(server, database string) config.FinsqlConfig {
	fin := config.DefaultFinsql()
	fin.ServerName = server
	fin.Database = database
	fin.TimeoutSeconds = 30
	return fin
}

func cliCanonicalForTest(t *testing.T, path string) string {
	t.Helper()
	abs, err := filepath.Abs(path)
	if err != nil {
		t.Fatal(err)
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		return resolved
	}
	return abs
}

func TestFinsqlCLINavLock(t *testing.T) {
	t.Setenv("PREREVIEWCAL_NAV_DATA_DIR", t.TempDir())
	fakeExe := buildFakeFinsqlCLI(t)

	t.Run("compile_waits_for_database_lock", func(t *testing.T) {
		tmp := t.TempDir()
		cfgPath := writeCLIConfig(t, tmp, "")
		workFile := filepath.Join(tmp, "c50100 - Sales Helper.txt")
		if err := os.WriteFile(workFile, []byte(cliSampleObject), 0o644); err != nil {
			t.Fatal(err)
		}
		scenarioPath := filepath.Join(tmp, "scenario.json")
		capturePath := filepath.Join(tmp, "capture.jsonl")
		writeCLIScenario(t, scenarioPath, cliFakeScenario{})
		t.Setenv("FINSQL_FAKE_SCENARIO", scenarioPath)
		t.Setenv("FINSQL_FAKE_CAPTURE", capturePath)
		t.Setenv("PREREVIEWCAL_FINSQL", fakeExe)

		helperCfg := cliNavlockTestConfig(".", "Demo Database NAV (10-0)")
		helper := startFinsqlLockHelper(t, helperCfg, tmp, tmp)
		_ = helper

		var stdout, stderr bytes.Buffer
		code := runFinsqlCommand([]string{"compile", "--config", cfgPath, "--timeout", "1", workFile}, &stdout, &stderr)
		if code != 2 {
			t.Fatalf("compile exit code = %d, want 2 (stderr=%s)", code, stderr.String())
		}
		wantErr := fmt.Sprintf("error acquiring finsql lock: navlock: database lock %s: %v", navlock.DatabaseID(helperCfg), navlock.ErrTimeout)
		if strings.TrimSpace(stderr.String()) != wantErr {
			t.Fatalf("stderr = %q, want %q", stderr.String(), wantErr)
		}
		if stdout.Len() != 0 {
			t.Fatalf("stdout = %q, want empty", stdout.String())
		}
		if caps := readCLICaptures(t, capturePath); len(caps) != 0 {
			t.Fatalf("finsql ran while the database lock was held: %+v", caps)
		}

		stopFinsqlLockHelper(helper)
		stdout.Reset()
		stderr.Reset()
		code = runFinsqlCommand([]string{"compile", "--config", cfgPath, "--timeout", "1", workFile}, &stdout, &stderr)
		if code != 0 {
			t.Fatalf("compile after release exit code = %d, stderr=%s", code, stderr.String())
		}
		if caps := readCLICaptures(t, capturePath); len(caps) != 2 || caps[0].Command != "importobjects" || caps[1].Command != "compileobjects" {
			t.Fatalf("captures after release = %+v", caps)
		}
	})

	t.Run("export_waits_for_shared_output_folder", func(t *testing.T) {
		tmp := t.TempDir()
		outDir := filepath.Join(tmp, "shared-out")
		if err := os.MkdirAll(outDir, 0o755); err != nil {
			t.Fatal(err)
		}
		cfgPath := writeCLIConfig(t, tmp, "")
		cfgContent := strings.Replace(readFile(t, cfgPath), `"Demo Database NAV (10-0)"`, `"CLI_EXPORT_OTHER_DB"`, 1)
		if err := os.WriteFile(cfgPath, []byte(cfgContent), 0o644); err != nil {
			t.Fatal(err)
		}
		scenarioPath := filepath.Join(tmp, "scenario.json")
		capturePath := filepath.Join(tmp, "capture.jsonl")
		writeCLIScenario(t, scenarioPath, cliFakeScenario{})
		t.Setenv("FINSQL_FAKE_SCENARIO", scenarioPath)
		t.Setenv("FINSQL_FAKE_CAPTURE", capturePath)
		t.Setenv("PREREVIEWCAL_FINSQL", fakeExe)

		helperCfg := cliNavlockTestConfig(".", "CLI_EXPORT_HELD_DB")
		helper := startFinsqlLockHelper(t, helperCfg, outDir, tmp)
		_ = helper

		var stdout, stderr bytes.Buffer
		code := runFinsqlCommand([]string{"export", "--config", cfgPath, "--out-dir", outDir, "--timeout", "1", "--filter", "Type=Codeunit;ID=50100"}, &stdout, &stderr)
		if code != 2 {
			t.Fatalf("export exit code = %d, want 2 (stderr=%s)", code, stderr.String())
		}
		wantErr := fmt.Sprintf("error acquiring finsql lock: navlock: worktree lock %s: %v", cliCanonicalForTest(t, outDir), navlock.ErrTimeout)
		if strings.TrimSpace(stderr.String()) != wantErr {
			t.Fatalf("stderr = %q, want %q", stderr.String(), wantErr)
		}
		if caps := readCLICaptures(t, capturePath); len(caps) != 0 {
			t.Fatalf("finsql export ran while the worktree lock was held: %+v", caps)
		}
	})

	t.Run("compile_without_database_config", func(t *testing.T) {
		tmp := t.TempDir()
		cfgPath := filepath.Join(tmp, ".prereviewcal.json")
		if err := os.WriteFile(cfgPath, []byte(`{"language":"rus","finsql":{"encoding":"cp866","timeoutSeconds":30}}`), 0o644); err != nil {
			t.Fatal(err)
		}
		workFile := filepath.Join(tmp, "c50100 - Sales Helper.txt")
		if err := os.WriteFile(workFile, []byte(cliSampleObject), 0o644); err != nil {
			t.Fatal(err)
		}
		scenarioPath := filepath.Join(tmp, "scenario.json")
		capturePath := filepath.Join(tmp, "capture.jsonl")
		writeCLIScenario(t, scenarioPath, cliFakeScenario{})
		t.Setenv("FINSQL_FAKE_SCENARIO", scenarioPath)
		t.Setenv("FINSQL_FAKE_CAPTURE", capturePath)
		t.Setenv("PREREVIEWCAL_FINSQL", fakeExe)

		var stdout, stderr bytes.Buffer
		code := runFinsqlCommand([]string{"compile", "--config", cfgPath, workFile}, &stdout, &stderr)
		if code != 0 {
			t.Fatalf("compile without database exit code = %d, stdout=%s stderr=%s", code, stdout.String(), stderr.String())
		}
		if caps := readCLICaptures(t, capturePath); len(caps) != 2 {
			t.Fatalf("captures = %+v, want import and compile", caps)
		}
	})
}

func TestCLIFinsqlNeverRan(t *testing.T) {
	cases := []struct {
		name string
		res  finsql.Result
		err  error
		want bool
	}{
		{"unrepresentable encoding", finsql.Result{OK: false}, nil, true},
		{"successful run", finsql.Result{OK: true}, nil, false},
		{"failed run with command result", finsql.Result{OK: false, CommandResult: "The command failed."}, nil, false},
		{"prelaunch error", finsql.Result{OK: false}, errors.New("missing binary"), true},
		{"cancelled error", finsql.Result{OK: false}, context.Canceled, false},
		{"deadline error", finsql.Result{OK: false}, context.DeadlineExceeded, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := finsqlNeverRan(tc.res, tc.err); got != tc.want {
				t.Fatalf("finsqlNeverRan(%+v, %v) = %v, want %v", tc.res, tc.err, got, tc.want)
			}
		})
	}
}

// seedCLINavSyncState writes a NAV Sync state.json with one tracked object
// for the CLI test database ("." / "Demo Database NAV (10-0)") and returns
// the state file path.
func seedCLINavSyncState(t *testing.T, fin config.FinsqlConfig) string {
	t.Helper()
	dir := filepath.Join(os.Getenv("PREREVIEWCAL_NAV_DATA_DIR"), navlock.DatabaseID(fin))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	key := finsql.ObjectKey{Type: "Codeunit", ID: 50100}
	state := map[string]any{
		"Version": 1, "Revision": 1, "Active": "",
		"Objects": map[string]any{
			"Codeunit-50100": map[string]any{
				"Key": key, "Branch": "master", "Repository": "repo", "Worktree": "repo",
				"Commit": strings.Repeat("0", 40), "Source": "import",
				"DBHash": "abc", "RowVersion": "0001", "Modified": false, "Compiled": true,
			},
		},
		"Pairs": map[string]any{},
	}
	data, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "state.json")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func readCLINavSyncRecord(t *testing.T, path string) (rowVersion, source string) {
	t.Helper()
	data, err := os.ReadFile(path)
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

func cliInvalidateTestFin() config.FinsqlConfig {
	fin := config.DefaultFinsql()
	fin.ServerName = "."
	fin.Database = "Demo Database NAV (10-0)"
	fin.TimeoutSeconds = 30
	return fin
}

func TestFinsqlCLIInvalidateSkippedWhenNeverRan(t *testing.T) {
	fakeExe := buildFakeFinsqlCLI(t)

	setupState := func(t *testing.T) string {
		t.Helper()
		t.Setenv("PREREVIEWCAL_NAV_DATA_DIR", t.TempDir())
		return seedCLINavSyncState(t, cliInvalidateTestFin())
	}

	t.Run("unrepresentable encoding does not invalidate", func(t *testing.T) {
		statePath := setupState(t)
		tmp := t.TempDir()
		cfgPath := writeCLIConfig(t, tmp, "")
		workFile := filepath.Join(tmp, "c50100 - Sales Helper.txt")
		content := strings.Replace(cliSampleObject, "MESSAGE('Привет');", "MESSAGE('Price €');", 1)
		if err := os.WriteFile(workFile, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		scenarioPath := filepath.Join(tmp, "scenario.json")
		capturePath := filepath.Join(tmp, "capture.jsonl")
		writeCLIScenario(t, scenarioPath, cliFakeScenario{})
		t.Setenv("FINSQL_FAKE_SCENARIO", scenarioPath)
		t.Setenv("FINSQL_FAKE_CAPTURE", capturePath)
		t.Setenv("PREREVIEWCAL_FINSQL", fakeExe)

		var stdout, stderr bytes.Buffer
		code := runFinsqlCommand([]string{"compile", "--config", cfgPath, workFile}, &stdout, &stderr)
		if code != 1 {
			t.Fatalf("exit=%d want 1 (stderr=%s stdout=%s)", code, stderr.String(), stdout.String())
		}
		if caps := readCLICaptures(t, capturePath); len(caps) != 0 {
			t.Fatalf("finsql must not be invoked, captures=%+v", caps)
		}
		rv, source := readCLINavSyncRecord(t, statePath)
		if rv != "0001" || source != "import" {
			t.Fatalf("state = rowVersion %q source %q, want 0001/import (unchanged)", rv, source)
		}
	})

	t.Run("actual finsql failure does invalidate", func(t *testing.T) {
		statePath := setupState(t)
		tmp := t.TempDir()
		cfgPath := writeCLIConfig(t, tmp, "")
		workFile := filepath.Join(tmp, "c50100 - Sales Helper.txt")
		if err := os.WriteFile(workFile, []byte(cliSampleObject), 0o644); err != nil {
			t.Fatal(err)
		}
		scenarioPath := filepath.Join(tmp, "scenario.json")
		capturePath := filepath.Join(tmp, "capture.jsonl")
		writeCLIScenario(t, scenarioPath, cliFakeScenario{
			CompileLogPath:       cliFixturePath(t, "enu_compile_error.log"),
			CompileNavResultPath: cliFixturePath(t, "navcommandresult_failure_enu.txt"),
		})
		t.Setenv("FINSQL_FAKE_SCENARIO", scenarioPath)
		t.Setenv("FINSQL_FAKE_CAPTURE", capturePath)
		t.Setenv("PREREVIEWCAL_FINSQL", fakeExe)

		var stdout, stderr bytes.Buffer
		code := runFinsqlCommand([]string{"compile", "--config", cfgPath, workFile}, &stdout, &stderr)
		if code != 1 {
			t.Fatalf("exit=%d want 1 (stderr=%s stdout=%s)", code, stderr.String(), stdout.String())
		}
		if caps := readCLICaptures(t, capturePath); len(caps) != 2 {
			t.Fatalf("captures=%+v, want import+compile", caps)
		}
		rv, source := readCLINavSyncRecord(t, statePath)
		if rv != "" || source != "external" {
			t.Fatalf("state = rowVersion %q source %q, want empty/external", rv, source)
		}
	})

	t.Run("run error is not masked by invalidate failure", func(t *testing.T) {
		statePath := setupState(t)
		// Corrupt the state so any Invalidate call would fail.
		if err := os.WriteFile(statePath, []byte("{invalid json"), 0o600); err != nil {
			t.Fatal(err)
		}
		tmp := t.TempDir()
		cfgPath := writeCLIConfig(t, tmp, "")
		workFile := filepath.Join(tmp, "c50100 - Sales Helper.txt")
		if err := os.WriteFile(workFile, []byte(cliSampleObject), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PREREVIEWCAL_FINSQL", filepath.Join(tmp, "no-such-finsql.exe"))

		var stdout, stderr bytes.Buffer
		code := runFinsqlCommand([]string{"compile", "--config", cfgPath, workFile}, &stdout, &stderr)
		if code != 2 {
			t.Fatalf("exit=%d want 2 (stderr=%s stdout=%s)", code, stderr.String(), stdout.String())
		}
		if !strings.Contains(stderr.String(), "error: "+workFile+":") {
			t.Fatalf("stderr = %q, want original run error for %s", stderr.String(), workFile)
		}
		if strings.Contains(stderr.String(), "invalid character") {
			t.Fatalf("stderr = %q, run error masked by Invalidate failure", stderr.String())
		}
	})
}
