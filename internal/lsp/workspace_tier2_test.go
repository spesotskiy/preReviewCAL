package lsp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func waitPublishForURI(t *testing.T, c *testClient, uri string) PublishDiagnosticsParams {
	t.Helper()
	want := CanonicalURI(uri)
	for i := 0; i < 16; i++ {
		p := recvPublish(t, c)
		if CanonicalURI(p.URI) == want {
			return p
		}
	}
	t.Fatalf("did not receive publishDiagnostics for %s", uri)
	return PublishDiagnosticsParams{}
}

func TestTier2UnsavedTableBufferUpdatesDependentCodeunit(t *testing.T) {
	dir := t.TempDir()
	table20 := strings.Join([]string{
		"OBJECT Table 50990 Tier2 Customer",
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
		"  FIELDS",
		"  {",
		"    { 1   ;   ;PK                  ;Code20         }",
		"    { 2   ;   ;MyCode              ;Code20         }",
		"  }",
		"  KEYS",
		"  {",
		"    {    ;PK                                      ;Clustered=Yes }",
		"  }",
		"  CODE",
		"  {",
		"    BEGIN",
		"    END.",
		"  }",
		"}",
		"",
	}, "\r\n")
	table10 := strings.Replace(table20, ";MyCode              ;Code20", ";MyCode              ;Code10", 1)

	cu := strings.Join([]string{
		"OBJECT Codeunit 50991 Tier2 Consumer",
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
		"    PROCEDURE AssignCode@1();",
		"    VAR",
		"      CustL@1000 : Record 50990;",
		"    BEGIN",
		"      CustL.MyCode := '123456789012345';",
		"    END;",
		"",
		"    BEGIN",
		"    END.",
		"  }",
		"}",
		"",
	}, "\r\n")

	tablePath := filepath.Join(dir, "t50990 - Tier2 Customer.txt")
	cuPath := filepath.Join(dir, "c50991 - Tier2 Consumer.txt")
	if err := os.WriteFile(tablePath, []byte(table20), 0o644); err != nil {
		t.Fatalf("write table: %v", err)
	}
	if err := os.WriteFile(cuPath, []byte(cu), 0o644); err != nil {
		t.Fatalf("write cu: %v", err)
	}

	c := startServer(t, func(s *Server) {
		s.SetDebounce(0)
		s.SetTier2Debounce(0)
	})

	initRes := initializeServer(t, c, []string{"utf-8"}, dir, nil)
	if !initRes.Capabilities.DocumentFormattingProvider ||
		!initRes.Capabilities.DocumentRangeFormattingProvider ||
		!initRes.Capabilities.DocumentSymbolProvider ||
		initRes.Capabilities.CodeActionProvider == nil {
		t.Fatalf("missing Wave 7 capabilities in InitializeResult: %+v", initRes.Capabilities)
	}

	cuURI := PathToFileURI(cuPath)
	tableURI := PathToFileURI(tablePath)

	// 1. Open codeunit against disk table (Code20): expect 0 CAL059.
	c.notify("textDocument/didOpen", DidOpenTextDocumentParams{
		TextDocument: TextDocumentItem{URI: cuURI, LanguageID: "cal", Version: 1, Text: cu},
	})
	p1 := waitPublishForURI(t, c, cuURI)
	for _, d := range p1.Diagnostics {
		if d.Code == "CAL059" {
			t.Fatalf("unexpected CAL059 against Code20 disk table: %+v", d)
		}
	}

	// 2. Open unsaved table buffer shrinking MyCode to Code10: dependent codeunit must get CAL059!
	c.notify("textDocument/didOpen", DidOpenTextDocumentParams{
		TextDocument: TextDocumentItem{URI: tableURI, LanguageID: "cal", Version: 1, Text: table10},
	})
	p2 := waitPublishForURI(t, c, cuURI)
	foundCAL059 := false
	for _, d := range p2.Diagnostics {
		if d.Code == "CAL059" {
			foundCAL059 = true
			break
		}
	}
	if !foundCAL059 {
		t.Fatalf("expected CAL059 on dependent codeunit after unsaved table edit, got %+v", p2.Diagnostics)
	}

	// 3. Close unsaved table buffer without saving: dependent codeunit reverts to disk (0 CAL059).
	c.notify("textDocument/didClose", DidCloseTextDocumentParams{
		TextDocument: TextDocumentIdentifier{URI: tableURI},
	})
	pAfterClose := waitPublishForURI(t, c, cuURI)
	for _, d := range pAfterClose.Diagnostics {
		if d.Code == "CAL059" {
			t.Fatalf("expected CAL059 to clear after closing unsaved table buffer, got %+v", d)
		}
	}
}
