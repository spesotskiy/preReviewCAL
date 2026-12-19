// Command fake_finsql is a test double for finsql.exe used by unit tests.
// Tests compile it into a temporary executable and point PREREVIEWCAL_FINSQL
// (or finsql.path) at it. Its behaviour is controlled by a JSON scenario file
// named by the FINSQL_FAKE_SCENARIO environment variable; invocations are
// recorded as JSON lines in FINSQL_FAKE_CAPTURE and events in
// FINSQL_FAKE_EVENTLOG.
package main

import (
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type scenario struct {
	ImportLogPath        string `json:"import_log_path"`
	ImportLogText        string `json:"import_log_text"`
	ImportNavResult      string `json:"import_nav_result"`
	ImportNavResultPath  string `json:"import_nav_result_path"`
	CompileLogPath       string `json:"compile_log_path"`
	CompileLogText       string `json:"compile_log_text"`
	CompileNavResult     string `json:"compile_nav_result"`
	CompileNavResultPath string `json:"compile_nav_result_path"`
	ExportSourcePath     string `json:"export_source_path"`
	ExportLogPath        string `json:"export_log_path"`
	ExportLogText        string `json:"export_log_text"`
	ExportNavResult      string `json:"export_nav_result"`
	ExportNavResultPath  string `json:"export_nav_result_path"`
	NavResultInWorkDir   bool   `json:"nav_result_in_work_dir"`
	OmitNavResult        bool   `json:"omit_nav_result"`
	SleepMs              int    `json:"sleep_ms"`
	ExitCode             *int   `json:"exit_code"`
}

type capture struct {
	Args     string            `json:"args"`
	Params   map[string]string `json:"params"`
	Command  string            `json:"command"`
	Cwd      string            `json:"cwd"`
	PID      int               `json:"pid"`
	FilePath string            `json:"file_path,omitempty"`
	FileHex  string            `json:"file_hex,omitempty"`
	LogPath  string            `json:"log_path,omitempty"`
}

const defaultSuccessResult = "[0] [06/12/17 14:36:17] The command completed successfully in '0' seconds."

func main() {
	argsJoined := strings.Join(os.Args[1:], " ")
	params := parseArgs(argsJoined)
	cmd := strings.ToLower(params["command"])
	file := params["file"]
	logfile := params["logfile"]

	sc := scenario{}
	if path := os.Getenv("FINSQL_FAKE_SCENARIO"); path != "" {
		if data, err := os.ReadFile(path); err == nil {
			_ = json.Unmarshal(data, &sc)
		}
	}
	cwd, _ := os.Getwd()

	if ev := os.Getenv("FINSQL_FAKE_EVENTLOG"); ev != "" {
		appendFile(ev, "start "+cmd+" "+file+"\n")
	}
	if sc.SleepMs > 0 {
		time.Sleep(time.Duration(sc.SleepMs) * time.Millisecond)
	}

	var logPath, logText, navLiteral, navPath string
	switch cmd {
	case "importobjects":
		logPath = sc.ImportLogPath
		if sc.ImportLogText != "" {
			logText = sc.ImportLogText
		} else {
			logPath = sc.ImportLogPath
		}
		navLiteral, navPath = sc.ImportNavResult, sc.ImportNavResultPath
	case "compileobjects":
		logPath = sc.CompileLogPath
		logText = sc.CompileLogText
		navLiteral, navPath = sc.CompileNavResult, sc.CompileNavResultPath
	case "exportobjects":
		logPath = sc.ExportLogPath
		logText = sc.ExportLogText
		navLiteral, navPath = sc.ExportNavResult, sc.ExportNavResultPath
		if sc.ExportSourcePath != "" && file != "" {
			if data, err := os.ReadFile(sc.ExportSourcePath); err == nil {
				if dir := filepath.Dir(file); dir != "" {
					_ = os.MkdirAll(dir, 0o755)
				}
				_ = os.WriteFile(file, data, 0o644)
			}
		}
	}

	if logfile != "" {
		content := logText
		if content == "" && logPath != "" {
			if data, err := os.ReadFile(logPath); err == nil {
				content = string(data)
			}
		}
		if content != "" {
			if dir := filepath.Dir(logfile); dir != "" {
				_ = os.MkdirAll(dir, 0o755)
			}
			_ = os.WriteFile(logfile, []byte(content), 0o644)
		}
	}

	if !sc.OmitNavResult {
		navText := navLiteral
		if navText == "" && navPath != "" {
			if data, err := os.ReadFile(navPath); err == nil {
				navText = string(data)
			}
		}
		if navText == "" {
			navText = defaultSuccessResult
		}
		navDir := filepath.Dir(logfile)
		if sc.NavResultInWorkDir || navDir == "" || navDir == "." {
			navDir = cwd
		}
		if navDir != "" {
			_ = os.MkdirAll(navDir, 0o755)
		}
		// Honor the scenario's location explicitly.
		if sc.NavResultInWorkDir {
			navDir = cwd
		}
		_ = os.WriteFile(filepath.Join(navDir, "navcommandresult.txt"), []byte(navText), 0o644)
	}

	record := capture{
		Args:     argsJoined,
		Params:   params,
		Command:  cmd,
		Cwd:      cwd,
		PID:      os.Getpid(),
		FilePath: file,
		LogPath:  logfile,
	}
	if cmd == "importobjects" && file != "" {
		if data, err := os.ReadFile(file); err == nil {
			record.FileHex = hex.EncodeToString(data)
		}
	}
	if capPath := os.Getenv("FINSQL_FAKE_CAPTURE"); capPath != "" {
		if data, err := json.Marshal(record); err == nil {
			appendFile(capPath, string(data)+"\n")
		}
	}

	if ev := os.Getenv("FINSQL_FAKE_EVENTLOG"); ev != "" {
		appendFile(ev, "end "+cmd+" "+file+"\n")
	}
	if sc.ExitCode != nil {
		os.Exit(*sc.ExitCode)
	}
}

func appendFile(path, text string) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.WriteString(text)
}

func parseArgs(s string) map[string]string {
	out := map[string]string{}
	var segments []string
	var cur strings.Builder
	inQuote := false
	escaped := false
	for _, r := range s {
		if escaped {
			cur.WriteRune(r)
			escaped = false
			continue
		}
		if r == '\\' && inQuote {
			escaped = true
			continue
		}
		if r == '"' {
			inQuote = !inQuote
			continue
		}
		if r == ',' && !inQuote {
			segments = append(segments, cur.String())
			cur.Reset()
			continue
		}
		cur.WriteRune(r)
	}
	segments = append(segments, cur.String())
	for _, seg := range segments {
		seg = strings.TrimSpace(seg)
		idx := strings.IndexByte(seg, '=')
		if idx < 0 {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(seg[:idx]))
		val := strings.TrimSpace(seg[idx+1:])
		val = strings.Trim(val, `"`)
		out[key] = val
	}
	return out
}
