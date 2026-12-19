package lsp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/workspace"
)

func wsSymbolTableSource(id int, name string) string {
	return fmt.Sprintf("OBJECT Table %d %s\n{\n  FIELDS\n  {\n    { 1 ; ; No ; Code[20] }\n  }\n  KEYS\n  {\n    { ;No ;Clustered=Yes }\n  }\n  CODE\n  {\n    BEGIN\n    END.\n  }\n}\n", id, name)
}

const wsSymbolCU80Source = `OBJECT Codeunit 80 Sales-Post
{
  CODE
  {
    PROCEDURE RunWithCheck@1();
    BEGIN
    END;

    PROCEDURE CalcAmount@2();
    BEGIN
    END;

    BEGIN
    END.
  }
}
`

func wsSymbolStore(t *testing.T) *workspace.Store {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"t36 - Sales Header.txt": wsSymbolTableSource(36, "Sales Header"),
		"t37 - Sales Line.txt":   wsSymbolTableSource(37, "Sales Line"),
		"c80 - Sales-Post.txt":   wsSymbolCU80Source,
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	st := workspace.NewStore(config.Default().FileNaming)
	if _, err := st.LoadDirs(dir); err != nil {
		t.Fatal(err)
	}
	return st
}

func wsSymbolRequest(t *testing.T, c *testClient, id int, query string) []SymbolInformation {
	t.Helper()
	c.request(id, "workspace/symbol", map[string]any{"query": query})
	m := c.recv()
	if m.Error != nil {
		t.Fatalf("workspace/symbol %q failed: %+v", query, m.Error)
	}
	if string(m.Result) == "null" {
		t.Fatalf("workspace/symbol %q returned null, want []", query)
	}
	var out []SymbolInformation
	if err := json.Unmarshal(m.Result, &out); err != nil {
		t.Fatalf("workspace/symbol %q decode: %v (%s)", query, err, m.Result)
	}
	return out
}

func TestWorkspaceSymbolOverPipe(t *testing.T) {
	st := wsSymbolStore(t)
	c := startServer(t, func(s *Server) {
		s.registerWorkspaceSymbols()
		s.SetWorkspaceStore(st)
	})
	initializeServer(t, c, []string{"utf-8"}, "", nil)

	// Shorthand t36.
	got := wsSymbolRequest(t, c, 2, "t36")
	if len(got) == 0 || got[0].Name != "Table 36 Sales Header" {
		t.Fatalf("t36: got %+v, want first Table 36 Sales Header", got)
	}
	if got[0].Kind != SymbolKindClass {
		t.Fatalf("t36 kind = %d, want SymbolKindClass (%d)", got[0].Kind, SymbolKindClass)
	}
	if !strings.HasPrefix(got[0].Location.URI, "file:///") || !strings.HasSuffix(got[0].Location.URI, "t36%20-%20Sales%20Header.txt") {
		t.Fatalf("t36 URI = %q, want file URI of the table file", got[0].Location.URI)
	}
	if got[0].Location.Range.Start.Line != 0 {
		t.Fatalf("t36 range start line = %d, want 0 (OBJECT header)", got[0].Location.Range.Start.Line)
	}

	// Object name.
	got = wsSymbolRequest(t, c, 3, "Sales Header")
	if len(got) == 0 || got[0].Name != "Table 36 Sales Header" || got[0].Kind != SymbolKindClass {
		t.Fatalf("Sales Header: got %+v, want Table 36 Sales Header class", got)
	}

	// Public procedure.
	got = wsSymbolRequest(t, c, 4, "RunWithCheck")
	if len(got) == 0 || got[0].Kind != SymbolKindMethod {
		t.Fatalf("RunWithCheck: got %+v, want method first", got)
	}
	if !strings.HasSuffix(got[0].Name, "RunWithCheck") {
		t.Fatalf("RunWithCheck name = %q, want proc name (dotted or bare)", got[0].Name)
	}
	if got[0].ContainerName != "Codeunit 80 Sales-Post" {
		t.Fatalf("RunWithCheck container = %q, want Codeunit 80 Sales-Post", got[0].ContainerName)
	}
	if got[0].Location.Range.Start.Line <= 0 {
		t.Fatalf("RunWithCheck line = %d, want > 0", got[0].Location.Range.Start.Line)
	}

	// No matches: empty array, never null.
	c.request(5, "workspace/symbol", map[string]any{"query": "zzzz-no-such-symbol"})
	m := c.recv()
	if m.Error != nil {
		t.Fatalf("no-match request failed: %+v", m.Error)
	}
	if string(m.Result) != "[]" {
		t.Fatalf("no-match result = %s, want [] (never null)", m.Result)
	}

	c.shutdown(6)
	c.notify("exit", nil)
	if code := c.waitExit(); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
}

func TestWorkspaceSymbolNoStoreReturnsEmpty(t *testing.T) {
	c := startServer(t, func(s *Server) {
		s.registerWorkspaceSymbols()
	})
	initializeServer(t, c, nil, "", nil)

	c.request(2, "workspace/symbol", map[string]any{"query": "t36"})
	m := c.recv()
	if m.Error != nil {
		t.Fatalf("no-store request failed: %+v", m.Error)
	}
	if string(m.Result) != "[]" {
		t.Fatalf("no-store result = %s, want []", m.Result)
	}

	c.shutdown(3)
	c.notify("exit", nil)
	if code := c.waitExit(); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
}

func TestHandleWorkspaceSymbolDirectNoStore(t *testing.T) {
	s := NewServer(discardWriter{}, nil)
	// NewServer does not register workspace/symbol yet (orchestrator wires it);
	// call the handler directly.
	res, err := s.handleWorkspaceSymbol(context.Background(), json.RawMessage(`{"query":"t36"}`))
	if err != nil {
		t.Fatal(err)
	}
	out, ok := res.([]SymbolInformation)
	if !ok || out == nil || len(out) != 0 {
		t.Fatalf("direct no-store result = %#v, want empty non-nil []SymbolInformation", res)
	}
}

type discardWriter struct{}

func (discardWriter) Write(p []byte) (int, error) { return len(p), nil }
