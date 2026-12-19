package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"prereviewcal/internal/lsp"
)

func TestRunLSPCommandHelp(t *testing.T) {
	for _, arg := range []string{"--help", "-h"} {
		t.Run(arg, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if code := runLSPCommand([]string{arg}, strings.NewReader(""), &stdout, &stderr); code != 0 {
				t.Fatalf("exit code = %d, want 0", code)
			}
			if !strings.Contains(stdout.String(), "prereviewcal lsp") {
				t.Fatalf("stdout does not contain usage: %q", stdout.String())
			}
			if stderr.Len() != 0 {
				t.Fatalf("stderr = %q, want empty", stderr.String())
			}
		})
	}
}

func TestRunLSPCommandRejectsBadArguments(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"unknown flag", []string{"--bogus"}, "bogus"},
		{"missing log value", []string{"--log"}, "log"},
		{"unexpected positional", []string{"extra"}, "extra"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := runLSPCommand(tt.args, strings.NewReader(""), &stdout, &stderr)
			if code != 2 {
				t.Fatalf("exit code = %d, want 2", code)
			}
			if !strings.Contains(stderr.String(), tt.want) {
				t.Fatalf("stderr = %q, want mention of %q", stderr.String(), tt.want)
			}
			if stdout.Len() != 0 {
				t.Fatalf("stdout = %q, want empty", stdout.String())
			}
		})
	}
}

func TestRunLSPCommandLogFileKeepsStdoutProtocolOnly(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "lsp.log")
	var stdout, stderr bytes.Buffer

	code := runLSPCommand([]string{"--log", logPath}, lspSession(t), &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want empty when --log is set", stderr.String())
	}

	frames := decodeLSPFrames(t, stdout.Bytes())
	if len(frames) != 2 {
		t.Fatalf("got %d protocol messages on stdout, want 2 (initialize, shutdown)", len(frames))
	}
	result, _ := frames[0]["result"].(map[string]any)
	caps, _ := result["capabilities"].(map[string]any)
	if caps["positionEncoding"] != "utf-8" {
		t.Fatalf("positionEncoding = %v, want utf-8", caps["positionEncoding"])
	}

	logData, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read log file: %v", err)
	}
	if !strings.Contains(string(logData), "lsp initialize") || !strings.Contains(string(logData), "positionEncoding=utf-8") {
		t.Fatalf("log file = %q, want lifecycle entries", logData)
	}
}

func TestRunLSPCommandLogsToStderrByDefault(t *testing.T) {
	var stdout, stderr bytes.Buffer

	if code := runLSPCommand(nil, lspSession(t), &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	if frames := decodeLSPFrames(t, stdout.Bytes()); len(frames) != 2 {
		t.Fatalf("got %d protocol messages on stdout, want 2", len(frames))
	}
	if !strings.Contains(stderr.String(), "lsp initialize") {
		t.Fatalf("stderr = %q, want lifecycle log", stderr.String())
	}
}

func lspSession(t *testing.T) io.Reader {
	t.Helper()
	var in bytes.Buffer
	w := lsp.NewMessageWriter(&in)
	messages := []map[string]any{
		{
			"jsonrpc": "2.0", "id": 1, "method": "initialize",
			"params": map[string]any{
				"clientInfo":   map[string]any{"name": "test-client"},
				"capabilities": map[string]any{"general": map[string]any{"positionEncodings": []string{"utf-16", "utf-8"}}},
			},
		},
		{"jsonrpc": "2.0", "method": "initialized", "params": map[string]any{}},
		{"jsonrpc": "2.0", "id": 2, "method": "shutdown"},
		{"jsonrpc": "2.0", "method": "exit"},
	}
	for _, m := range messages {
		if err := w.WriteMessage(m); err != nil {
			t.Fatalf("write session message: %v", err)
		}
	}
	return &in
}

func decodeLSPFrames(t *testing.T, data []byte) []map[string]any {
	t.Helper()
	r := lsp.NewMessageReader(bytes.NewReader(data))
	var frames []map[string]any
	for {
		body, err := r.ReadMessage()
		if errors.Is(err, io.EOF) {
			return frames
		}
		if err != nil {
			t.Fatalf("stdout is not framed correctly: %v", err)
		}
		var m map[string]any
		if err := json.Unmarshal(body, &m); err != nil {
			t.Fatalf("stdout frame is not JSON: %v", err)
		}
		if m["jsonrpc"] != "2.0" {
			t.Fatalf("stdout frame is not JSON-RPC 2.0: %s", body)
		}
		frames = append(frames, m)
	}
}

func TestRunLSPCommandServesDocumentSyncDiagnostics(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("repo root: %v", err)
	}
	fixturePath := filepath.Join(root, "testdata", "cases", "all_rules_codeunit", "input", "c50100 - All Rules Combined.txt")
	data, err := os.ReadFile(fixturePath)
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	uri := lsp.PathToFileURI(fixturePath)

	var in bytes.Buffer
	w := lsp.NewMessageWriter(&in)
	messages := []map[string]any{
		{
			"jsonrpc": "2.0", "id": 1, "method": "initialize",
			"params": map[string]any{
				"clientInfo":   map[string]any{"name": "test-client"},
				"capabilities": map[string]any{"general": map[string]any{"positionEncodings": []string{"utf-16"}}},
				"rootUri":      lsp.PathToFileURI(root),
			},
		},
		{"jsonrpc": "2.0", "method": "initialized", "params": map[string]any{}},
		{
			"jsonrpc": "2.0", "method": "textDocument/didOpen",
			"params": map[string]any{
				"textDocument": map[string]any{
					"uri":        uri,
					"languageId": "cal",
					"version":    1,
					"text":       string(data),
				},
			},
		},
		{"jsonrpc": "2.0", "id": 2, "method": "shutdown"},
		{"jsonrpc": "2.0", "method": "exit"},
	}
	for _, m := range messages {
		if err := w.WriteMessage(m); err != nil {
			t.Fatalf("write session message: %v", err)
		}
	}

	var stdout, stderr bytes.Buffer
	if code := runLSPCommand(nil, &in, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, want 0 (stderr %s)", code, stderr.String())
	}
	frames := decodeLSPFrames(t, stdout.Bytes())
	var initResult, publish, shutdownResult bool
	for _, frame := range frames {
		if method, ok := frame["method"].(string); ok {
			if method == "textDocument/publishDiagnostics" {
				publish = true
				params, _ := frame["params"].(map[string]any)
				if params["uri"] != uri {
					t.Fatalf("publish uri = %v, want %s", params["uri"], uri)
				}
				diags, ok := params["diagnostics"].([]any)
				if !ok || len(diags) == 0 {
					t.Fatalf("publish diagnostics = %#v, want non-empty array", params["diagnostics"])
				}
			}
			continue
		}
		if frame["id"] == float64(1) {
			initResult = true
			result, _ := frame["result"].(map[string]any)
			caps, _ := result["capabilities"].(map[string]any)
			syncCaps, _ := caps["textDocumentSync"].(map[string]any)
			if syncCaps == nil || syncCaps["openClose"] != true || syncCaps["change"] != float64(2) {
				t.Fatalf("textDocumentSync = %#v, want incremental openClose", caps["textDocumentSync"])
			}
		}
		if frame["id"] == float64(2) {
			if _, ok := frame["result"]; !ok {
				t.Fatalf("shutdown response missing result: %v", frame)
			}
			shutdownResult = true
		}
	}
	if !initResult || !publish || !shutdownResult {
		t.Fatalf("frames = %v (init=%v publish=%v shutdown=%v)", frames, initResult, publish, shutdownResult)
	}
}
