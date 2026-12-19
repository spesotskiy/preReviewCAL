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
