package lsp

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type rpcCollection struct {
	result    json.RawMessage
	latest    map[string]PublishDiagnosticsParams
	publishes []PublishDiagnosticsParams
}

// requestCollecting sends a request and collects every publishDiagnostics
// notification emitted before the response. Because notifications are handled
// in order on the server read loop, all diagnostics triggered by a preceding
// notification are visible before the response arrives.
func requestCollecting(t *testing.T, c *testClient, id int, method string, params any) rpcCollection {
	t.Helper()
	c.request(id, method, params)
	out := rpcCollection{latest: make(map[string]PublishDiagnosticsParams)}
	for {
		m := c.recv()
		if m.Method == "" {
			if m.Error != nil {
				t.Fatalf("%s request failed: %+v", method, m.Error)
			}
			out.result = m.Result
			return out
		}
		if m.Method != "textDocument/publishDiagnostics" {
			continue
		}
		var p PublishDiagnosticsParams
		if err := json.Unmarshal(m.Params, &p); err != nil {
			t.Fatalf("decode publishDiagnostics: %v (%s)", err, m.Params)
		}
		if p.Diagnostics == nil {
			t.Fatalf("publishDiagnostics diagnostics is JSON null: %s", m.Params)
		}
		out.latest[CanonicalURI(p.URI)] = p
		out.publishes = append(out.publishes, p)
	}
}

func decodeSymbols(t *testing.T, raw json.RawMessage, query string) []SymbolInformation {
	t.Helper()
	if string(raw) == "null" {
		t.Fatalf("workspace/symbol %q returned null, want []", query)
	}
	var out []SymbolInformation
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("decode workspace/symbol %q: %v (%s)", query, err, raw)
	}
	return out
}

func queryWorkspaceSymbols(t *testing.T, c *testClient, id int, query string) []SymbolInformation {
	t.Helper()
	col := requestCollecting(t, c, id, "workspace/symbol", WorkspaceSymbolParams{Query: query})
	return decodeSymbols(t, col.result, query)
}

func reloadCodes(diags []LSPDiagnostic) map[string]int {
	out := make(map[string]int)
	for _, d := range diags {
		out[d.Code]++
	}
	return out
}

func reloadAssertVersion(t *testing.T, p PublishDiagnosticsParams, want int) {
	t.Helper()
	if p.Version == nil {
		t.Fatalf("publish for %s has nil version, want %d", p.URI, want)
	}
	if *p.Version != want {
		t.Fatalf("publish for %s version = %d, want %d", p.URI, *p.Version, want)
	}
}

func TestDidSaveThenCloseKeepsSavedWorkspaceSymbol(t *testing.T) {
	dir := t.TempDir()
	const objectID = 50900
	oldText := wsSymbolTableSource(objectID, "Saved Old")
	newText := wsSymbolTableSource(objectID, "Saved New")
	path := filepath.Join(dir, "t50900 - Saved Old.txt")
	writeTestFile(t, path, oldText)

	c := startServer(t, func(s *Server) {
		s.SetDebounce(0)
		s.SetTier2Debounce(time.Hour)
	})
	initializeServer(t, c, []string{"utf-8"}, dir, nil)
	uri := PathToFileURI(path)

	c.notify("textDocument/didOpen", DidOpenTextDocumentParams{
		TextDocument: TextDocumentItem{URI: uri, LanguageID: "cal", Version: 1, Text: oldText},
	})
	c.notify("textDocument/didChange", DidChangeTextDocumentParams{
		TextDocument:   VersionedTextDocumentIdentifier{URI: uri, Version: 2},
		ContentChanges: []TextDocumentContentChangeEvent{{Text: newText}},
	})
	// Simulate a real editor save: bytes hit disk, then didSave is delivered
	// without a workspace/didChangeWatchedFiles notification.
	writeTestFile(t, path, newText)
	c.notify("textDocument/didSave", DidSaveTextDocumentParams{
		TextDocument: TextDocumentIdentifier{URI: uri},
		Text:         &newText,
	})

	got := queryWorkspaceSymbols(t, c, 10, "Saved New")
	if len(got) != 1 || got[0].Name != "Table 50900 Saved New" {
		t.Fatalf("workspace/symbol(Saved New) after save = %+v, want exactly Table 50900 Saved New", got)
	}
	if got[0].Kind != SymbolKindClass {
		t.Fatalf("saved symbol kind = %d, want class", got[0].Kind)
	}
	if old := queryWorkspaceSymbols(t, c, 11, "Saved Old"); len(old) != 0 {
		t.Fatalf("workspace/symbol(Saved Old) after save = %+v, want no old name", old)
	}

	c.notify("textDocument/didClose", DidCloseTextDocumentParams{
		TextDocument: TextDocumentIdentifier{URI: uri},
	})

	// Closing after save must keep the saved disk representation, not revert
	// to the pre-save disk entry.
	afterClose := queryWorkspaceSymbols(t, c, 12, "Saved New")
	if len(afterClose) != 1 || afterClose[0].Name != "Table 50900 Saved New" {
		t.Fatalf("workspace/symbol(Saved New) after save+close = %+v, want saved name", afterClose)
	}
	if old := queryWorkspaceSymbols(t, c, 13, "Saved Old"); len(old) != 0 {
		t.Fatalf("workspace/symbol(Saved Old) after save+close = %+v, want no stale old name", old)
	}

	c.shutdown(14)
	c.notify("exit", nil)
	if code := c.waitExit(); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
}

func TestDidCloseWithoutSaveRevertsWorkspaceSymbol(t *testing.T) {
	dir := t.TempDir()
	const objectID = 50901
	diskText := wsSymbolTableSource(objectID, "Disk Original")
	unsavedText := wsSymbolTableSource(objectID, "Buffer Unsaved")
	path := filepath.Join(dir, "t50901 - Disk Original.txt")
	writeTestFile(t, path, diskText)

	c := startServer(t, func(s *Server) {
		s.SetDebounce(0)
		s.SetTier2Debounce(time.Hour)
	})
	initializeServer(t, c, []string{"utf-8"}, dir, nil)
	uri := PathToFileURI(path)

	c.notify("textDocument/didOpen", DidOpenTextDocumentParams{
		TextDocument: TextDocumentItem{URI: uri, LanguageID: "cal", Version: 1, Text: diskText},
	})
	c.notify("textDocument/didChange", DidChangeTextDocumentParams{
		TextDocument:   VersionedTextDocumentIdentifier{URI: uri, Version: 2},
		ContentChanges: []TextDocumentContentChangeEvent{{Text: unsavedText}},
	})

	// The unsaved overlay wins over the older disk entry.
	got := queryWorkspaceSymbols(t, c, 10, "Buffer Unsaved")
	if len(got) != 1 || got[0].Name != "Table 50901 Buffer Unsaved" {
		t.Fatalf("workspace/symbol while unsaved = %+v, want Buffer Unsaved", got)
	}
	if old := queryWorkspaceSymbols(t, c, 11, "Disk Original"); len(old) != 0 {
		t.Fatalf("workspace/symbol(Disk Original) while unsaved = %+v, want overlay to hide disk", old)
	}

	c.notify("textDocument/didClose", DidCloseTextDocumentParams{
		TextDocument: TextDocumentIdentifier{URI: uri},
	})

	// Closing without a save drops the overlay and restores the old disk name.
	if stale := queryWorkspaceSymbols(t, c, 12, "Buffer Unsaved"); len(stale) != 0 {
		t.Fatalf("workspace/symbol(Buffer Unsaved) after close without save = %+v, want none", stale)
	}
	restored := queryWorkspaceSymbols(t, c, 13, "Disk Original")
	if len(restored) != 1 || restored[0].Name != "Table 50901 Disk Original" {
		t.Fatalf("workspace/symbol(Disk Original) after close without save = %+v, want disk name", restored)
	}

	c.shutdown(14)
	c.notify("exit", nil)
	if code := c.waitExit(); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
}

func TestConfigWatchRecomputesTier1ForAllOpenDocumentsOncePerBatch(t *testing.T) {
	root := t.TempDir()
	cfgPath := filepath.Join(root, ".prereviewcal.json")
	writeTestFile(t, cfgPath, `{}`)

	textA := incrementalDoc
	textB := strings.Replace(strings.Replace(incrementalDoc, "50110", "50111", 1), "Demo", "Demo B", 1)
	pathA := filepath.Join(root, "c50110 - Demo.txt")
	pathB := filepath.Join(root, "c50111 - Demo B.txt")
	uriA := PathToFileURI(pathA)
	uriB := PathToFileURI(pathB)
	keyA := CanonicalURI(uriA)
	keyB := CanonicalURI(uriB)

	var analyses atomic.Int32
	var srv *Server
	c := startServer(t, func(s *Server) {
		srv = s
		s.SetDebounce(0)
		s.SetTier2Debounce(time.Hour)
		s.SetAnalyzerHook(func(context.Context, DocumentSnapshot) error {
			analyses.Add(1)
			return nil
		})
	})
	initializeServer(t, c, []string{"utf-16"}, root, nil)

	c.notify("textDocument/didOpen", DidOpenTextDocumentParams{
		TextDocument: TextDocumentItem{URI: uriA, LanguageID: "cal", Version: 5, Text: textA},
	})
	c.notify("textDocument/didOpen", DidOpenTextDocumentParams{
		TextDocument: TextDocumentItem{URI: uriB, LanguageID: "cal", Version: 9, Text: textB},
	})
	initial := requestCollecting(t, c, 10, "workspace/symbol", WorkspaceSymbolParams{Query: "no-such-symbol"})
	if len(initial.publishes) != 2 {
		t.Fatalf("initial didOpen publishes = %d, want 2", len(initial.publishes))
	}
	pA, ok := initial.latest[keyA]
	if !ok {
		t.Fatalf("missing initial publish for doc A")
	}
	pB, ok := initial.latest[keyB]
	if !ok {
		t.Fatalf("missing initial publish for doc B")
	}
	reloadAssertVersion(t, pA, 5)
	reloadAssertVersion(t, pB, 9)
	initialCountsA := reloadCodes(pA.Diagnostics)
	initialCountsB := reloadCodes(pB.Diagnostics)
	if initialCountsA["CAL012"] == 0 || initialCountsB["CAL012"] == 0 {
		t.Fatalf("expected CAL012 in both initial docs, got A=%v B=%v", initialCountsA, initialCountsB)
	}

	// Batch with duplicate config events must recompute each open document once.
	analyses.Store(0)
	writeTestFile(t, cfgPath, `{"rules":{"CAL012":{"enabled":false}}}`)
	c.notify("workspace/didChangeWatchedFiles", DidChangeWatchedFilesParams{
		Changes: []FileEvent{
			{URI: PathToFileURI(cfgPath), Type: FileChangeTypeChanged},
			{URI: PathToFileURI(cfgPath), Type: FileChangeTypeChanged},
		},
	})
	afterDisable := requestCollecting(t, c, 11, "workspace/symbol", WorkspaceSymbolParams{Query: "no-such-symbol"})
	if got := analyses.Load(); got != 2 {
		t.Fatalf("Tier-1 analyses after config batch = %d, want 2 (one per open document)", got)
	}
	if len(afterDisable.publishes) != 2 {
		t.Fatalf("publishes after config change = %d, want 2 (one per open document)", len(afterDisable.publishes))
	}
	expectedA := maps.Clone(initialCountsA)
	delete(expectedA, "CAL012")
	expectedB := maps.Clone(initialCountsB)
	delete(expectedB, "CAL012")
	for key, wantVersion := range map[string]int{keyA: 5, keyB: 9} {
		p, ok := afterDisable.latest[key]
		if !ok {
			t.Fatalf("missing publish after config change for %s", key)
		}
		reloadAssertVersion(t, p, wantVersion)
		got := reloadCodes(p.Diagnostics)
		want := expectedA
		if key == keyB {
			want = expectedB
		}
		if !maps.Equal(got, want) {
			t.Fatalf("codes after disabling CAL012 for %s = %v, want %v (diagnostics=%+v)", key, got, want, p.Diagnostics)
		}
		if hasCode(p.Diagnostics, "CAL012") {
			t.Fatalf("CAL012 still present after disabling it: %+v", p.Diagnostics)
		}
	}

	// Deleting the config must fall back to defaults without editing documents.
	analyses.Store(0)
	if err := os.Remove(cfgPath); err != nil {
		t.Fatalf("remove config: %v", err)
	}
	c.notify("workspace/didChangeWatchedFiles", DidChangeWatchedFilesParams{
		Changes: []FileEvent{{URI: PathToFileURI(cfgPath), Type: FileChangeTypeDeleted}},
	})
	afterDelete := requestCollecting(t, c, 12, "workspace/symbol", WorkspaceSymbolParams{Query: "no-such-symbol"})
	if got := analyses.Load(); got != 2 {
		t.Fatalf("Tier-1 analyses after config delete = %d, want 2", got)
	}
	if len(afterDelete.publishes) != 2 {
		t.Fatalf("publishes after config delete = %d, want 2", len(afterDelete.publishes))
	}
	for key, wantVersion := range map[string]int{keyA: 5, keyB: 9} {
		p, ok := afterDelete.latest[key]
		if !ok {
			t.Fatalf("missing publish after config delete for %s", key)
		}
		reloadAssertVersion(t, p, wantVersion)
		got := reloadCodes(p.Diagnostics)
		want := initialCountsA
		if key == keyB {
			want = initialCountsB
		}
		if !maps.Equal(got, want) || !hasCode(p.Diagnostics, "CAL012") {
			t.Fatalf("codes after config delete for %s = %v, want restored %v", key, got, want)
		}
	}

	// Creating the config anew must apply it immediately as well.
	analyses.Store(0)
	writeTestFile(t, cfgPath, `{"rules":{"CAL012":{"enabled":false}}}`)
	c.notify("workspace/didChangeWatchedFiles", DidChangeWatchedFilesParams{
		Changes: []FileEvent{{URI: PathToFileURI(cfgPath), Type: FileChangeTypeCreated}},
	})
	afterCreate := requestCollecting(t, c, 13, "workspace/symbol", WorkspaceSymbolParams{Query: "no-such-symbol"})
	if got := analyses.Load(); got != 2 {
		t.Fatalf("Tier-1 analyses after config create = %d, want 2", got)
	}
	if len(afterCreate.publishes) != 2 {
		t.Fatalf("publishes after config create = %d, want 2", len(afterCreate.publishes))
	}
	for key, p := range afterCreate.latest {
		if hasCode(p.Diagnostics, "CAL012") {
			t.Fatalf("CAL012 present after creating disabling config for %s: %+v", key, p.Diagnostics)
		}
	}

	localPath := filepath.Join(root, ".prereviewcal.local.json")
	writeTestFile(t, localPath, `{"lsp":{"showFormatDiagnostics":true},"rules":{"CAL012":{"enabled":true}}}`)
	notifyWatchedFile(t, c, localPath, FileChangeTypeCreated)
	local := requestCollecting(t, c, 130, "workspace/symbol", WorkspaceSymbolParams{Query: "no-such-symbol"})
	if len(local.publishes) != 2 || hasCode(local.latest[keyA].Diagnostics, "CAL012") {
		t.Fatalf("local settings must trigger a reload and retain project rules: %+v", local.publishes)
	}

	// Irrelevant JSON files (not config and not finsql results) must be ignored.
	notesPath := filepath.Join(root, "notes.json")
	settingsPath := filepath.Join(root, ".vscode", "settings.json")
	unrelatedDir := t.TempDir()
	unrelatedCfg := filepath.Join(unrelatedDir, ".prereviewcal.json")
	writeTestFile(t, notesPath, `{"rules":{"CAL012":{"enabled":true}}}`)
	writeTestFile(t, settingsPath, `{"editor.tabSize": 2}`)
	writeTestFile(t, unrelatedCfg, `{"rules":{"CAL012":{"enabled":true}}}`)
	var ignoredAnalyses atomic.Int32
	srv.SetAnalyzerHook(func(context.Context, DocumentSnapshot) error {
		ignoredAnalyses.Add(1)
		return nil
	})
	c.notify("workspace/didChangeWatchedFiles", DidChangeWatchedFilesParams{
		Changes: []FileEvent{
			{URI: PathToFileURI(notesPath), Type: FileChangeTypeChanged},
			{URI: PathToFileURI(settingsPath), Type: FileChangeTypeChanged},
			{URI: PathToFileURI(unrelatedCfg), Type: FileChangeTypeCreated},
		},
	})
	ignored := requestCollecting(t, c, 14, "workspace/symbol", WorkspaceSymbolParams{Query: "no-such-symbol"})
	if len(ignored.publishes) != 0 {
		t.Fatalf("irrelevant JSON triggered publishes: %+v", ignored.publishes)
	}
	if got := ignoredAnalyses.Load(); got != 0 {
		t.Fatalf("irrelevant JSON analyses = %d, want 0", got)
	}

	c.shutdown(15)
	c.notify("exit", nil)
	if code := c.waitExit(); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
}

const reloadTable20 = "OBJECT Table 50990 Reload Customer\r\n{\r\n  OBJECT-PROPERTIES\r\n  {\r\n    Date=;\r\n    Time=;\r\n    Version List=TEST;\r\n  }\r\n  PROPERTIES\r\n  {\r\n  }\r\n  FIELDS\r\n  {\r\n    { 1   ;   ;PK                  ;Code20         }\r\n    { 2   ;   ;MyCode              ;Code20         }\r\n  }\r\n  KEYS\r\n  {\r\n    {    ;PK                                      ;Clustered=Yes }\r\n  }\r\n  CODE\r\n  {\r\n    BEGIN\r\n    END.\r\n  }\r\n}\r\n"

const reloadConsumerCU = "OBJECT Codeunit 50991 Reload Consumer\r\n{\r\n  OBJECT-PROPERTIES\r\n  {\r\n    Date=;\r\n    Time=;\r\n    Version List=TEST;\r\n  }\r\n  PROPERTIES\r\n  {\r\n  }\r\n  CODE\r\n  {\r\n    PROCEDURE AssignCode@1();\r\n    VAR\r\n      CustL@1000 : Record 50990;\r\n    BEGIN\r\n      CustL.MyCode := '123456789012345';\r\n    END;\r\n\r\n    BEGIN\r\n    END.\r\n  }\r\n}\r\n"

func waitPublishForCode(t *testing.T, c *testClient, uri, code string) PublishDiagnosticsParams {
	t.Helper()
	want := CanonicalURI(uri)
	for i := 0; i < 32; i++ {
		m := c.recv()
		if m.Method != "textDocument/publishDiagnostics" {
			continue
		}
		var p PublishDiagnosticsParams
		if err := json.Unmarshal(m.Params, &p); err != nil {
			t.Fatalf("decode publishDiagnostics: %v", err)
		}
		if CanonicalURI(p.URI) != want {
			continue
		}
		if code == "" || hasCode(p.Diagnostics, code) {
			return p
		}
	}
	t.Fatalf("did not receive publish for %s with code %q", uri, code)
	return PublishDiagnosticsParams{}
}

func TestConfigWatchRecomputesTier2AndPreservesOverlays(t *testing.T) {
	root := t.TempDir()
	cfgPath := filepath.Join(root, ".prereviewcal.json")
	writeTestFile(t, cfgPath, `{}`)

	table10 := strings.Replace(reloadTable20, ";MyCode              ;Code20", ";MyCode              ;Code10", 1)
	if table10 == reloadTable20 {
		t.Fatal("failed to build table10 fixture")
	}
	tablePath := filepath.Join(root, "t50990 - Reload Customer.txt")
	cuPath := filepath.Join(root, "c50991 - Reload Consumer.txt")
	writeTestFile(t, tablePath, reloadTable20)
	writeTestFile(t, cuPath, reloadConsumerCU)
	tableURI := PathToFileURI(tablePath)
	cuURI := PathToFileURI(cuPath)
	cuKey := CanonicalURI(cuURI)

	c := startServer(t, func(s *Server) {
		s.SetDebounce(0)
		s.SetTier2Debounce(0)
	})
	initializeServer(t, c, []string{"utf-8"}, root, nil)

	c.notify("textDocument/didOpen", DidOpenTextDocumentParams{
		TextDocument: TextDocumentItem{URI: cuURI, LanguageID: "cal", Version: 4, Text: reloadConsumerCU},
	})
	if p := waitPublishForURI(t, c, cuURI); hasCode(p.Diagnostics, "CAL059") {
		t.Fatalf("unexpected CAL059 against Code20 disk table: %+v", p.Diagnostics)
	}
	// Open an unsaved table buffer shrinking MyCode to Code10.
	c.notify("textDocument/didOpen", DidOpenTextDocumentParams{
		TextDocument: TextDocumentItem{URI: tableURI, LanguageID: "cal", Version: 1, Text: table10},
	})
	pInitial := waitPublishForCode(t, c, cuURI, "CAL059")
	reloadAssertVersion(t, pInitial, 4)

	// A config change that only disables an unrelated rule must keep the table
	// overlay in the rebuilt workspace and keep CAL059 on the dependent doc.
	writeTestFile(t, cfgPath, `{"rules":{"CAL012":{"enabled":false}},"fileNaming":{"typePrefixes":{"Table":"tab"}}}`)
	c.notify("workspace/didChangeWatchedFiles", DidChangeWatchedFilesParams{
		Changes: []FileEvent{{URI: PathToFileURI(cfgPath), Type: FileChangeTypeChanged}},
	})
	afterReload := requestCollecting(t, c, 20, "workspace/symbol", WorkspaceSymbolParams{Query: "no-such-symbol"})
	pCu, ok := afterReload.latest[cuKey]
	if !ok {
		t.Fatalf("missing Tier-2 publish after config change; publishes=%+v", afterReload.publishes)
	}
	reloadAssertVersion(t, pCu, 4)
	if !hasCode(pCu.Diagnostics, "CAL059") {
		t.Fatalf("CAL059 lost after config reload; unsaved table overlay was not preserved: %+v", pCu.Diagnostics)
	}

	// Disabling the workspace rule itself must republish the dependent document
	// without CAL059 while keeping its document version.
	writeTestFile(t, cfgPath, `{"rules":{"CAL059":{"enabled":false}}}`)
	c.notify("workspace/didChangeWatchedFiles", DidChangeWatchedFilesParams{
		Changes: []FileEvent{{URI: PathToFileURI(cfgPath), Type: FileChangeTypeChanged}},
	})
	afterDisable := requestCollecting(t, c, 21, "workspace/symbol", WorkspaceSymbolParams{Query: "no-such-symbol"})
	pCuDisabled, ok := afterDisable.latest[cuKey]
	if !ok {
		t.Fatalf("missing Tier-2 publish after disabling CAL059; publishes=%+v", afterDisable.publishes)
	}
	reloadAssertVersion(t, pCuDisabled, 4)
	if hasCode(pCuDisabled.Diagnostics, "CAL059") {
		t.Fatalf("CAL059 still present after disabling rule: %+v", pCuDisabled.Diagnostics)
	}

	c.shutdown(22)
	c.notify("exit", nil)
	if code := c.waitExit(); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
}

func TestConfigWatchReloadsWorkspaceSymbolsForSymbolsDirAndFileNaming(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "workspace")
	symbolsA := filepath.Join(base, "symbolsA")
	symbolsB := filepath.Join(base, "symbolsB")
	cfgPath := filepath.Join(root, ".prereviewcal.json")
	writeTestFile(t, cfgPath, fmt.Sprintf(`{"symbolsDir":%q}`, filepath.ToSlash(symbolsA)))
	pathA := filepath.Join(symbolsA, "t50990 - Symbols A.txt")
	pathB := filepath.Join(symbolsB, "t50990 - Symbols B.txt")
	writeTestFile(t, pathA, wsSymbolTableSource(50990, "Symbols A"))
	writeTestFile(t, pathB, wsSymbolTableSource(50990, "Symbols B"))

	c := startServer(t, nil)
	initializeServer(t, c, []string{"utf-8"}, root, nil)

	initial := queryWorkspaceSymbols(t, c, 10, "t50990")
	if len(initial) != 1 || initial[0].Name != "Table 50990 Symbols A" {
		t.Fatalf("initial workspace/symbol(t50990) = %+v, want Symbols A", initial)
	}

	writeTestFile(t, cfgPath, fmt.Sprintf(`{
		"symbolsDir": %q,
		"fileNaming": {"typePrefixes": {"Table": "tab"}}
	}`, filepath.ToSlash(symbolsB)))
	c.notify("workspace/didChangeWatchedFiles", DidChangeWatchedFilesParams{
		Changes: []FileEvent{{URI: PathToFileURI(cfgPath), Type: FileChangeTypeChanged}},
	})
	col := requestCollecting(t, c, 11, "workspace/symbol", WorkspaceSymbolParams{Query: "tab50990"})
	got := decodeSymbols(t, col.result, "tab50990")
	if len(got) != 1 || got[0].Name != "Table 50990 Symbols B" {
		t.Fatalf("workspace/symbol(tab50990) after config change = %+v, want Symbols B via custom prefix", got)
	}
	if !strings.Contains(got[0].Location.URI, "symbolsB") {
		t.Fatalf("workspace/symbol location = %q, want file from symbolsB", got[0].Location.URI)
	}
	if stale := queryWorkspaceSymbols(t, c, 12, "Symbols A"); len(stale) != 0 {
		t.Fatalf("old symbolsDir object still present after config change: %+v", stale)
	}

	// Deleting the config reverts to default naming/symbolsDir.
	if err := os.Remove(cfgPath); err != nil {
		t.Fatalf("remove config: %v", err)
	}
	c.notify("workspace/didChangeWatchedFiles", DidChangeWatchedFilesParams{
		Changes: []FileEvent{{URI: PathToFileURI(cfgPath), Type: FileChangeTypeDeleted}},
	})
	afterDelete := requestCollecting(t, c, 13, "workspace/symbol", WorkspaceSymbolParams{Query: "Symbols B"})
	if got := decodeSymbols(t, afterDelete.result, "Symbols B"); len(got) != 0 {
		t.Fatalf("workspace/symbol after deleting config = %+v, want no symbolsDirB object", got)
	}

	c.shutdown(14)
	c.notify("exit", nil)
	if code := c.waitExit(); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
}
