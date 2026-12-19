package lsp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWave8CapabilitiesSyntaxWorkspaceSymbolAndCompileAction(t *testing.T) {
	dir := t.TempDir()
	cu := strings.Join([]string{
		"OBJECT Codeunit 80 Sales-Post",
		"{",
		"  OBJECT-PROPERTIES",
		"  {",
		"    Date=;",
		"    Time=;",
		"    Version List=TEST;",
		"  }",
		"  PROPERTIES",
		"  {",
		"  }",
		"  CODE",
		"  {",
		"    PROCEDURE RunWithCheck@1();",
		"    BEGIN",
		"    END;",
		"",
		"    BEGIN",
		"    END.",
		"  }",
		"}",
		"",
	}, "\r\n")
	cuPath := filepath.Join(dir, "c80 - Sales-Post.txt")
	if err := os.WriteFile(cuPath, []byte(cu), 0o644); err != nil {
		t.Fatalf("write cu: %v", err)
	}

	c := startServer(t, func(s *Server) {
		s.SetDebounce(0)
	})
	initRes := initializeServer(t, c, []string{"utf-8"}, dir, nil)
	if !initRes.Capabilities.WorkspaceSymbolProvider {
		t.Fatalf("expected WorkspaceSymbolProvider=true")
	}
	if initRes.Capabilities.ExecuteCommandProvider == nil || len(initRes.Capabilities.ExecuteCommandProvider.Commands) == 0 {
		t.Fatalf("expected ExecuteCommandProvider with %s", CommandFinsqlCompile)
	}

	// 1. workspace/symbol resolves cu80 and RunWithCheck from cached workspace store.
	c.request(2, "workspace/symbol", WorkspaceSymbolParams{Query: "cu80"})
	m := c.recv()
	if m.Error != nil {
		t.Fatalf("workspace/symbol error: %+v", m.Error)
	}
	var syms []SymbolInformation
	if err := json.Unmarshal(m.Result, &syms); err != nil {
		t.Fatalf("decode workspace/symbol: %v", err)
	}
	if len(syms) == 0 || !strings.Contains(syms[0].Name, "Sales-Post") {
		t.Fatalf("workspace/symbol(cu80) = %+v, want Sales-Post", syms)
	}

	// 2. Open document and request codeAction on line 0: must include "Compile in NAV".
	uri := PathToFileURI(cuPath)
	c.notify("textDocument/didOpen", DidOpenTextDocumentParams{
		TextDocument: TextDocumentItem{URI: uri, LanguageID: "cal", Version: 1, Text: cu},
	})
	_ = waitPublishForURI(t, c, uri)

	c.request(3, "textDocument/codeAction", CodeActionParams{
		TextDocument: TextDocumentIdentifier{URI: uri},
		Range:        Range{Start: Position{Line: 0, Character: 0}, End: Position{Line: 0, Character: 10}},
		Context:      CodeActionContext{Only: []string{CodeActionKindFinsqlCompile}},
	})
	m = c.recv()
	if m.Error != nil {
		t.Fatalf("codeAction error: %+v", m.Error)
	}
	var actions []CodeAction
	if err := json.Unmarshal(m.Result, &actions); err != nil {
		t.Fatalf("decode codeAction: %v", err)
	}
	if len(actions) != 1 || actions[0].Command == nil || actions[0].Command.Command != CommandFinsqlCompile {
		t.Fatalf("expected Compile in NAV code action on OBJECT line, got %+v", actions)
	}

	// 3. Broken FIELDS line immediately publishes a SYNTAX error diagnostic (E10.1).
	brokenTable := strings.Join([]string{
		"OBJECT Table 50123 Broken Fields",
		"{",
		"  FIELDS",
		"  {",
		"    { 1   ;   ;PK ;Code20",
		"  }",
		"  CODE",
		"  {",
		"    BEGIN",
		"    END.",
		"  }",
		"}",
		"",
	}, "\r\n")
	tURI := PathToFileURI(filepath.Join(dir, "t50123 - Broken Fields.txt"))
	c.notify("textDocument/didOpen", DidOpenTextDocumentParams{
		TextDocument: TextDocumentItem{URI: tURI, LanguageID: "cal", Version: 1, Text: brokenTable},
	})
	p := waitPublishForURI(t, c, tURI)
	if !hasCode(p.Diagnostics, "SYNTAX") {
		t.Fatalf("expected instant SYNTAX diagnostic on broken FIELDS line, got %+v", p.Diagnostics)
	}
}
