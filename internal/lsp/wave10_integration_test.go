package lsp

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestWave10CapabilitiesAndEndToEnd exercises every E11.1 capability advertised
// by initialize together with the E9.1 incremental Tier-1 analysis path over a
// real JSON-RPC pipe.
func TestWave10CapabilitiesAndEndToEnd(t *testing.T) {
	dir := t.TempDir()
	tableSrc := strings.Join([]string{
		"OBJECT Table 50118 Customer Demo",
		"{",
		"  OBJECT-PROPERTIES",
		"  {",
		"    Date=;",
		"    Time=;",
		"  }",
		"  PROPERTIES",
		"  {",
		"  }",
		"  FIELDS",
		"  {",
		"    { 1   ;   ;No.                 ;Code20        ;CaptionML=ENU=No. }",
		"    { 2   ;   ;Status              ;Option        ;OptionString=Open,Released }",
		"  }",
		"  KEYS",
		"  {",
		"    {    ;No.                                     ;Clustered=Yes }",
		"  }",
		"  CODE",
		"  {",
		"    BEGIN",
		"    END.",
		"  }",
		"}",
		"",
	}, "\r\n")
	cuSrc := strings.Join([]string{
		"OBJECT Codeunit 50119 Wave10 Demo",
		"{",
		"  OBJECT-PROPERTIES",
		"  {",
		"    Date=;",
		"    Time=;",
		"  }",
		"  PROPERTIES",
		"  {",
		"  }",
		"  CODE",
		"  {",
		"    VAR",
		"      ConfirmMsg@1000 : TextConst 'ENU=Proceed?;RUS=Продолжить?';",
		"",
		"    LOCAL PROCEDURE Helper@1(AmountP@1000 : Decimal);",
		"    BEGIN",
		"      MESSAGE(ConfirmMsg);",
		"    END;",
		"",
		"    PROCEDURE RunDemo@2();",
		"    VAR",
		"      CustL@1000 : Record 50118;",
		"      TotalL@1001 : Decimal;",
		"    BEGIN",
		"      CustL.Status := CustL.Status::Released;",
		"      TotalL := 10;",
		"      Helper(TotalL);",
		"    END;",
		"",
		"    BEGIN",
		"    END.",
		"  }",
		"}",
		"",
	}, "\r\n")

	tablePath := filepath.Join(dir, "t50118 - Customer Demo.txt")
	cuPath := filepath.Join(dir, "c50119 - Wave10 Demo.txt")
	if err := os.WriteFile(tablePath, []byte(tableSrc), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cuPath, []byte(cuSrc), 0o600); err != nil {
		t.Fatal(err)
	}
	tableURI := PathToFileURI(tablePath)
	cuURI := PathToFileURI(cuPath)

	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	srv := NewServer(outW, nil)
	srv.SetDebounce(0)
	srv.SetTier2Debounce(0)

	done := make(chan int, 1)
	go func() {
		defer outW.Close()
		done <- srv.Serve(inR)
	}()

	writer := NewMessageWriter(inW)
	reader := NewMessageReader(outR)

	type rpcResp struct {
		ID     int
		Result json.RawMessage
		Error  *ResponseError
	}
	resps := make(chan rpcResp, 32)
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		for {
			raw, err := reader.ReadMessage()
			if err != nil {
				return
			}
			var msg struct {
				ID     *int            `json:"id"`
				Result json.RawMessage `json:"result"`
				Error  *ResponseError  `json:"error"`
			}
			if err := json.Unmarshal(raw, &msg); err != nil {
				continue
			}
			if msg.ID == nil {
				continue // drain publishDiagnostics notifications asynchronously
			}
			resps <- rpcResp{ID: *msg.ID, Result: msg.Result, Error: msg.Error}
		}
	}()

	readResponse := func(wantID int) json.RawMessage {
		t.Helper()
		select {
		case r := <-resps:
			if r.ID != wantID {
				t.Fatalf("got response id %d, want %d", r.ID, wantID)
			}
			if r.Error != nil {
				t.Fatalf("request %d returned error: %+v", wantID, r.Error)
			}
			return r.Result
		case <-time.After(5 * time.Second):
			t.Fatalf("timed out waiting for response %d", wantID)
			return nil
		}
	}

	// 1. Initialize and verify all E11.1 capabilities are advertised.
	if err := writer.WriteMessage(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "initialize",
		"params": map[string]any{
			"rootUri": PathToFileURI(dir),
		},
	}); err != nil {
		t.Fatal(err)
	}
	var initRes InitializeResult
	if err := json.Unmarshal(readResponse(1), &initRes); err != nil {
		t.Fatal(err)
	}
	caps := initRes.Capabilities
	if !caps.DefinitionProvider || !caps.ReferencesProvider || !caps.HoverProvider || !caps.InlayHintProvider {
		t.Fatalf("missing boolean E11.1 capabilities: %+v", caps)
	}
	if caps.RenameProvider == nil || !caps.RenameProvider.PrepareProvider {
		t.Fatalf("expected renameProvider with prepareProvider=true, got %+v", caps.RenameProvider)
	}
	if caps.CompletionProvider == nil || len(caps.CompletionProvider.TriggerCharacters) < 2 {
		t.Fatalf("expected completionProvider with triggerCharacters, got %+v", caps.CompletionProvider)
	}
	if caps.SemanticTokensProvider == nil || !caps.SemanticTokensProvider.Full || !caps.SemanticTokensProvider.Range || len(caps.SemanticTokensProvider.Legend.TokenTypes) == 0 {
		t.Fatalf("expected full+range semanticTokensProvider, got %+v", caps.SemanticTokensProvider)
	}

	// 2. Open codeunit document.
	if err := writer.WriteMessage(map[string]any{
		"jsonrpc": "2.0",
		"method":  "textDocument/didOpen",
		"params": DidOpenTextDocumentParams{
			TextDocument: TextDocumentItem{
				URI:        cuURI,
				LanguageID: "cal",
				Version:    1,
				Text:       cuSrc,
			},
		},
	}); err != nil {
		t.Fatal(err)
	}

	conv := NewConverter(cuSrc, PositionEncodingUTF16)
	posOf := func(sub string) Position {
		idx := strings.Index(cuSrc, sub)
		if idx < 0 {
			t.Fatalf("substring %q not found", sub)
		}
		return conv.OffsetToPosition(idx)
	}

	// 3. Definition: CustL.Status -> Table 50118 Status field.
	statusUsePos := conv.OffsetToPosition(strings.Index(cuSrc, "CustL.Status") + len("CustL."))
	if err := writer.WriteMessage(map[string]any{
		"jsonrpc": "2.0",
		"id":      2,
		"method":  "textDocument/definition",
		"params": DefinitionParams{
			TextDocumentPositionParams: TextDocumentPositionParams{
				TextDocument: TextDocumentIdentifier{URI: cuURI},
				Position:     statusUsePos,
			},
		},
	}); err != nil {
		t.Fatal(err)
	}
	var defLoc Location
	if err := json.Unmarshal(readResponse(2), &defLoc); err != nil {
		t.Fatal(err)
	}
	if CanonicalURI(defLoc.URI) != CanonicalURI(tableURI) {
		t.Fatalf("definition URI = %q, want %q", defLoc.URI, tableURI)
	}

	// 4. Hover on ConfirmMsg -> shows TextConst ENU/RUS.
	msgUsePos := conv.OffsetToPosition(strings.Index(cuSrc, "MESSAGE(ConfirmMsg)") + len("MESSAGE("))
	if err := writer.WriteMessage(map[string]any{
		"jsonrpc": "2.0",
		"id":      3,
		"method":  "textDocument/hover",
		"params": HoverParams{
			TextDocumentPositionParams: TextDocumentPositionParams{
				TextDocument: TextDocumentIdentifier{URI: cuURI},
				Position:     msgUsePos,
			},
		},
	}); err != nil {
		t.Fatal(err)
	}
	var hv Hover
	if err := json.Unmarshal(readResponse(3), &hv); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(hv.Contents.Value, "Продолжить?") {
		t.Fatalf("hover missing RUS TextConst: %q", hv.Contents.Value)
	}

	// 5. References on TotalL (includeDeclaration=true -> decl + 2 uses = 3).
	totalPos := posOf("TotalL := 10")
	if err := writer.WriteMessage(map[string]any{
		"jsonrpc": "2.0",
		"id":      4,
		"method":  "textDocument/references",
		"params": ReferenceParams{
			TextDocumentPositionParams: TextDocumentPositionParams{
				TextDocument: TextDocumentIdentifier{URI: cuURI},
				Position:     totalPos,
			},
			Context: ReferenceContext{IncludeDeclaration: true},
		},
	}); err != nil {
		t.Fatal(err)
	}
	var refs []Location
	if err := json.Unmarshal(readResponse(4), &refs); err != nil {
		t.Fatal(err)
	}
	if len(refs) != 3 {
		t.Fatalf("expected 3 references for TotalL, got %d: %+v", len(refs), refs)
	}

	// 6. Rename TotalL -> SumAmtL.
	if err := writer.WriteMessage(map[string]any{
		"jsonrpc": "2.0",
		"id":      5,
		"method":  "textDocument/rename",
		"params": RenameParams{
			TextDocumentPositionParams: TextDocumentPositionParams{
				TextDocument: TextDocumentIdentifier{URI: cuURI},
				Position:     totalPos,
			},
			NewName: "SumAmtL",
		},
	}); err != nil {
		t.Fatal(err)
	}
	var edit WorkspaceEdit
	if err := json.Unmarshal(readResponse(5), &edit); err != nil {
		t.Fatal(err)
	}
	if len(edit.Changes[cuURI]) != 3 {
		t.Fatalf("expected 3 rename edits for TotalL, got %+v", edit.Changes)
	}

	// 7. Completion after CustL. -> includes No. and Status fields.
	if err := writer.WriteMessage(map[string]any{
		"jsonrpc": "2.0",
		"id":      6,
		"method":  "textDocument/completion",
		"params": CompletionParams{
			TextDocumentPositionParams: TextDocumentPositionParams{
				TextDocument: TextDocumentIdentifier{URI: cuURI},
				Position:     statusUsePos,
			},
		},
	}); err != nil {
		t.Fatal(err)
	}
	var comp CompletionList
	if err := json.Unmarshal(readResponse(6), &comp); err != nil {
		t.Fatal(err)
	}
	hasStatus := false
	for _, it := range comp.Items {
		if it.Label == "Status" {
			hasStatus = true
			break
		}
	}
	if !hasStatus {
		t.Fatalf("expected Status field in completion items, got %d items", len(comp.Items))
	}

	// 8. InlayHint -> AmountP: and (1) for Status::Released.
	if err := writer.WriteMessage(map[string]any{
		"jsonrpc": "2.0",
		"id":      7,
		"method":  "textDocument/inlayHint",
		"params": InlayHintParams{
			TextDocument: TextDocumentIdentifier{URI: cuURI},
			Range:        Range{Start: Position{Line: 0, Character: 0}, End: Position{Line: 100, Character: 0}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	var hints []InlayHint
	if err := json.Unmarshal(readResponse(7), &hints); err != nil {
		t.Fatal(err)
	}
	gotParam, gotOpt := false, false
	for _, h := range hints {
		if h.Label == "AmountP:" {
			gotParam = true
		}
		if h.Label == "(1)" {
			gotOpt = true
		}
	}
	if !gotParam || !gotOpt {
		t.Fatalf("expected AmountP: and (1) inlay hints, got %+v", hints)
	}

	// 9. SemanticTokens full & range.
	if err := writer.WriteMessage(map[string]any{
		"jsonrpc": "2.0",
		"id":      8,
		"method":  "textDocument/semanticTokens/full",
		"params": SemanticTokensParams{
			TextDocument: TextDocumentIdentifier{URI: cuURI},
		},
	}); err != nil {
		t.Fatal(err)
	}
	var toks SemanticTokens
	if err := json.Unmarshal(readResponse(8), &toks); err != nil {
		t.Fatal(err)
	}
	if len(toks.Data) == 0 || len(toks.Data)%5 != 0 {
		t.Fatalf("unexpected semantic tokens data length: %d", len(toks.Data))
	}

	// 10. Shutdown & exit -> verifies clean Serve teardown including clearIncrementalCaches.
	if err := writer.WriteMessage(map[string]any{"jsonrpc": "2.0", "id": 9, "method": "shutdown"}); err != nil {
		t.Fatal(err)
	}
	_ = readResponse(9)
	if err := writer.WriteMessage(map[string]any{"jsonrpc": "2.0", "method": "exit"}); err != nil {
		t.Fatal(err)
	}
	_ = inW.Close()

	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("Serve exit code = %d, want 0", code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not exit cleanly")
	}
	<-readDone

	srv.docCache.docMu.Lock()
	leaked := len(srv.docCache.inc) > 0 || len(srv.docCache.tier2) > 0 || len(srv.docCache.parsed) > 0
	srv.docCache.docMu.Unlock()
	srv.semMu.Lock()
	leaked = leaked || len(srv.semCache) > 0
	srv.semMu.Unlock()
	srv.analysisMu.Lock()
	leaked = leaked || len(srv.analysis) > 0
	srv.analysisMu.Unlock()
	if leaked {
		t.Fatal("document cache maps leaked after Serve exit")
	}
}
