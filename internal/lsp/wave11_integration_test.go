package lsp

import (
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"
)

// TestWave11E112EndToEnd exercises all E11.2 C/SIDE replacement actions and
// snippet templates over a real JSON-RPC Serve session:
//   - completion on an empty document (6 NAV object skeletons),
//   - completion inside PROPERTIES (trigger snippet OnRun),
//   - codeAction: assign free @IDs, declare local/global variable, extract
//     string literal to global TextConst.
func TestWave11E112EndToEnd(t *testing.T) {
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
				continue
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

	// 1. Initialize.
	if err := writer.WriteMessage(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "initialize",
		"params":  map[string]any{},
	}); err != nil {
		t.Fatal(err)
	}
	var initRes InitializeResult
	if err := json.Unmarshal(readResponse(1), &initRes); err != nil {
		t.Fatal(err)
	}
	hasExtract := false
	for _, k := range initRes.Capabilities.CodeActionProvider.CodeActionKinds {
		if k == CodeActionKindRefactorExtract {
			hasExtract = true
		}
	}
	if !hasExtract {
		t.Fatalf("expected %q in codeActionKinds, got %v", CodeActionKindRefactorExtract, initRes.Capabilities.CodeActionProvider.CodeActionKinds)
	}

	// 2. Empty file -> object snippet templates via textDocument/completion.
	emptyURI := "file:///C:/work/NewObj.txt"
	if err := writer.WriteMessage(map[string]any{
		"jsonrpc": "2.0",
		"method":  "textDocument/didOpen",
		"params": DidOpenTextDocumentParams{
			TextDocument: TextDocumentItem{URI: emptyURI, LanguageID: "cal", Version: 1, Text: ""},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := writer.WriteMessage(map[string]any{
		"jsonrpc": "2.0",
		"id":      2,
		"method":  "textDocument/completion",
		"params": CompletionParams{
			TextDocumentPositionParams: TextDocumentPositionParams{
				TextDocument: TextDocumentIdentifier{URI: emptyURI},
				Position:     Position{Line: 0, Character: 0},
			},
		},
	}); err != nil {
		t.Fatal(err)
	}
	var emptyComp CompletionList
	if err := json.Unmarshal(readResponse(2), &emptyComp); err != nil {
		t.Fatal(err)
	}
	if len(emptyComp.Items) != 6 {
		t.Fatalf("expected 6 object templates on empty file, got %d", len(emptyComp.Items))
	}

	// 3. Open Codeunit missing @ID, with unresolved variable & string literal, and empty PROPERTIES.
	cuURI := "file:///C:/work/c50120.txt"
	cuSrc := strings.Join([]string{
		"OBJECT Codeunit 50120 Wave11 Demo",
		"{",
		"  OBJECT-PROPERTIES",
		"  {",
		"    Date=;",
		"    Time=;",
		"  }",
		"  PROPERTIES",
		"  {",
		"    ",
		"  }",
		"  CODE",
		"  {",
		"    PROCEDURE RunDemo(AmountP : Decimal);",
		"    BEGIN",
		"      TotalL := 10.5;",
		"      ERROR('Something went wrong');",
		"    END;",
		"",
		"    BEGIN",
		"    END.",
		"  }",
		"}",
		"",
	}, "\r\n")
	if err := writer.WriteMessage(map[string]any{
		"jsonrpc": "2.0",
		"method":  "textDocument/didOpen",
		"params": DidOpenTextDocumentParams{
			TextDocument: TextDocumentItem{URI: cuURI, LanguageID: "cal", Version: 1, Text: cuSrc},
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

	// 4. Completion inside Codeunit PROPERTIES -> offers OnRun trigger snippet.
	propsPos := Position{Line: 9, Character: 4}
	if err := writer.WriteMessage(map[string]any{
		"jsonrpc": "2.0",
		"id":      3,
		"method":  "textDocument/completion",
		"params": CompletionParams{
			TextDocumentPositionParams: TextDocumentPositionParams{
				TextDocument: TextDocumentIdentifier{URI: cuURI},
				Position:     propsPos,
			},
		},
	}); err != nil {
		t.Fatal(err)
	}
	var trigComp CompletionList
	if err := json.Unmarshal(readResponse(3), &trigComp); err != nil {
		t.Fatal(err)
	}
	gotOnRun := false
	for _, it := range trigComp.Items {
		if it.Label == "OnRun" && it.Kind == CompletionItemKindSnippet {
			gotOnRun = true
		}
	}
	if !gotOnRun {
		t.Fatalf("expected OnRun snippet in Codeunit PROPERTIES, got %+v", trigComp.Items)
	}

	// 5. CodeAction on missing @ID + unresolved variable TotalL.
	totalPos := posOf("TotalL := 10.5")
	if err := writer.WriteMessage(map[string]any{
		"jsonrpc": "2.0",
		"id":      4,
		"method":  "textDocument/codeAction",
		"params": CodeActionParams{
			TextDocument: TextDocumentIdentifier{URI: cuURI},
			Range:        Range{Start: totalPos, End: totalPos},
			Context:      CodeActionContext{Only: []string{CodeActionKindQuickFix}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	var varActions []CodeAction
	if err := json.Unmarshal(readResponse(4), &varActions); err != nil {
		t.Fatal(err)
	}
	gotAssignID, gotDeclLocal, gotDeclGlobal := false, false, false
	for _, a := range varActions {
		switch {
		case strings.Contains(a.Title, "@ID"):
			gotAssignID = true
		case (strings.Contains(a.Title, "локальную") || strings.Contains(a.Title, "local")) && strings.Contains(a.Title, "TotalL") && strings.Contains(a.Title, "Decimal"):
			gotDeclLocal = true
		case (strings.Contains(a.Title, "глобальную") || strings.Contains(a.Title, "global")) && strings.Contains(a.Title, "TotalL") && strings.Contains(a.Title, "Decimal"):
			gotDeclGlobal = true
		}
	}
	if !gotAssignID || !gotDeclLocal || !gotDeclGlobal {
		t.Fatalf("expected assign-@ID + declare local/global actions, got %+v", varActions)
	}

	// 6. CodeAction on string literal -> extract to global TextConst (refactor.extract).
	strPos := conv.OffsetToPosition(strings.Index(cuSrc, "'Something went wrong'") + 2)
	if err := writer.WriteMessage(map[string]any{
		"jsonrpc": "2.0",
		"id":      5,
		"method":  "textDocument/codeAction",
		"params": CodeActionParams{
			TextDocument: TextDocumentIdentifier{URI: cuURI},
			Range:        Range{Start: strPos, End: strPos},
			Context:      CodeActionContext{Only: []string{CodeActionKindRefactorExtract}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	var extractActions []CodeAction
	if err := json.Unmarshal(readResponse(5), &extractActions); err != nil {
		t.Fatal(err)
	}
	if len(extractActions) != 1 || extractActions[0].Kind != CodeActionKindRefactorExtract || !strings.Contains(extractActions[0].Title, "TextConst1Err") {
		t.Fatalf("expected single TextConst1Err extract action, got %+v", extractActions)
	}

	// 7. Shutdown & exit.
	if err := writer.WriteMessage(map[string]any{"jsonrpc": "2.0", "id": 6, "method": "shutdown"}); err != nil {
		t.Fatal(err)
	}
	_ = readResponse(6)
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
}
