package lsp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"prereviewcal/internal/config"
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

func TestCAL013QuickFixTracksUnsavedTableFields(t *testing.T) {
	const src = `OBJECT Codeunit 50134 Temp Prefix
{
  CODE
  {
    PROCEDURE Run@1();
    VAR
      Other@1 : Record 50133;
      Buffer@2 : TEMPORARY Record 18;
    BEGIN
      WITH Other DO
        Buffer.RESET;
    END;
  }
}
`
	t.Run("WITH", func(t *testing.T) { checkTempPrefixQuickFix(t, src) })
	t.Run("TableNo", func(t *testing.T) {
		implicit := strings.NewReplacer("  CODE", "  PROPERTIES\n  {\n    TableNo=50133;\n  }\n  CODE",
			"      Other@1 : Record 50133;\n", "", "      WITH Other DO\n", "").Replace(src)
		checkTempPrefixQuickFix(t, implicit)
	})
}

func checkTempPrefixQuickFix(t *testing.T, src string) {
	t.Helper()
	const uri = "file:///C:/work/c50134.txt"
	const tableURI = "file:///C:/work/t50133.txt"
	st := inlayStore(t, map[string]string{"t50133 - Inlay Options.txt": inlayOptionSrc})
	c := startServer(t, func(s *Server) {
		s.SetConfigLoader(onlyRulesConfigLoader(config.RuleTempPrefix))
		s.SetWorkspaceStore(st)
		s.SetTier2Debounce(0)
	})
	initializeServer(t, c, []string{"utf-16"}, "", map[string]any{"fixScope": "file"})
	check := func(id int, wantFix bool) {
		t.Helper()
		pub := waitPublishForURI(t, c, uri)
		if len(pub.Diagnostics) != 1 || pub.Diagnostics[0].Code != config.RuleTempPrefix {
			t.Fatalf("expected one CAL013, got %+v", pub.Diagnostics)
		}
		actions := requestCodeAction(t, c, id, uri, pub.Diagnostics[0].Range, []string{CodeActionKindQuickFix, CodeActionKindSourceFixAllPreReviewCAL})
		fix, ok := findQuickFixByCode(actions, config.RuleTempPrefix)
		if ok != wantFix {
			t.Fatalf("want CAL013 fix %t, got %+v for %+v", wantFix, actions, pub.Diagnostics)
		}
		all, hasAll := findActionByKind(actions, CodeActionKindSourceFixAllPreReviewCAL)
		if hasAll != wantFix {
			t.Fatalf("want CAL013 Fix All %t, got %+v", wantFix, actions)
		}
		if ok {
			for _, action := range []CodeAction{fix, all} {
				if got := applyLSPEdits(t, src, action.Edit.Changes[uri], PositionEncodingUTF16); got != strings.ReplaceAll(src, "Buffer", "TempBuffer") {
					t.Fatalf("unexpected CAL013 %s result:\n%s", action.Kind, got)
				}
			}
		}
	}
	openCodeActionDoc(t, c, uri, src)
	check(2, true)
	// A new field on the active record can shadow the proposed local name.
	conflict := strings.Replace(inlayOptionSrc, "; DocStatus ;", "; TempBuffer ;", 1)
	openCodeActionDoc(t, c, tableURI, conflict)
	check(3, false)
	c.notify("textDocument/didClose", DidCloseTextDocumentParams{TextDocument: TextDocumentIdentifier{URI: tableURI}})
	check(4, true)
	c.shutdown(5)
	c.notify("exit", nil)
	if code := c.waitExit(); code != 0 {
		t.Fatalf("exit code = %d", code)
	}
}

func TestCAL081TrailingCommaAfterEdit(t *testing.T) {
	const uri = "file:///C:/work/c57%20-%20Document%20Totals.txt"
	const src = `OBJECT Codeunit 57 Document Totals
{
  CODE
  {
    PROCEDURE PurchaseCheckNumberOfLinesLimit@9(PurchaseHeader@1001 : Record 38;VAR TempSalesLine@1002 : TEMPORARY Record 37) : Boolean;
    BEGIN
    END;

    PROCEDURE Check@10(PurchaseHeader@1001 : Record 38);
    BEGIN
      {проверка} PurchaseCheckNumberOfLinesLimit(PurchaseHeader);
    END;
  }
}
`
	st := inlayStore(t, nil)
	c := startServer(t, func(s *Server) {
		s.SetConfigLoader(onlyRulesConfigLoader(config.RuleCallSignature))
		s.SetWorkspaceStore(st)
		s.SetDebounce(0)
		s.SetTier2Debounce(0)
	})
	initializeServer(t, c, []string{"utf-16"}, "", nil)
	openCodeActionDoc(t, c, uri, src)
	before := waitPublishForURI(t, c, uri)
	if len(before.Diagnostics) != 1 || before.Diagnostics[0].Code != config.RuleCallSignature ||
		!strings.Contains(before.Diagnostics[0].Message, "ожидает аргументов: 2, передано: 1") {
		t.Fatalf("expected argument count error before edit, got %+v", before)
	}

	// Insert a comma before ')' using the editor's UTF-16 coordinates.
	pos := Position{Line: 10, Character: 63}
	c.notify("textDocument/didChange", DidChangeTextDocumentParams{
		TextDocument:   VersionedTextDocumentIdentifier{URI: uri, Version: 2},
		ContentChanges: []TextDocumentContentChangeEvent{{Range: &Range{Start: pos, End: pos}, Text: ","}},
	})
	after := waitPublishForURI(t, c, uri)
	if len(after.Diagnostics) == 0 {
		// Tier 1 can publish before the workspace check finishes.
		after = waitPublishForURI(t, c, uri)
	}
	if after.Version == nil || *after.Version != 2 || len(after.Diagnostics) != 1 {
		t.Fatalf("expected one diagnostic for version 2, got %+v", after)
	}
	d := after.Diagnostics[0]
	want := Range{Start: pos, End: Position{Line: 10, Character: 64}}
	if d.Code != config.RuleCallSignature || d.Severity != DiagnosticSeverityError || d.Range != want ||
		d.Message != "В вызове процедуры 'PurchaseCheckNumberOfLinesLimit' пропущен аргумент №2 'TempSalesLine'" {
		t.Fatalf("expected missing argument error at %+v, got %+v", want, d)
	}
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
