package lsp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"prereviewcal/internal/config"
	"prereviewcal/internal/workspace"
)

const docCacheTestCodeunit = "OBJECT Codeunit 50150 Cache Document\r\n" +
	"{\r\n" +
	"  CODE\r\n" +
	"  {\r\n" +
	"    PROCEDURE Run@1();\r\n" +
	"    VAR\r\n" +
	"      Value@1000 : Integer;\r\n" +
	"    BEGIN\r\n" +
	"      Value := 1;\r\n" +
	"    END;\r\n" +
	"\r\n" +
	"    BEGIN\r\n" +
	"    END.\r\n" +
	"  }\r\n" +
	"}\r\n"

func newDocCacheTestServer(t *testing.T, st *workspace.Store, loader ConfigLoader) (*Server, *bytes.Buffer) {
	t.Helper()
	out := &bytes.Buffer{}
	s := NewServer(out, nil)
	s.state = stateActive
	s.mu.Lock()
	s.encoding = PositionEncodingUTF16
	s.mu.Unlock()
	if loader == nil {
		loader = func(_, _ string) (LoadedConfig, error) {
			return LoadedConfig{Config: config.Default(), LSP: config.DefaultLSP()}, nil
		}
	}
	s.SetConfigLoader(loader)
	s.SetDebounce(time.Hour)
	s.SetTier2Debounce(time.Hour)
	if st != nil {
		s.SetWorkspaceStore(st)
	}
	t.Cleanup(func() {
		s.scheduler.stop()
		s.tier2Scheduler.stop()
		if s.finsql != nil {
			s.finsql.Stop()
		}
		s.clearIncrementalCaches()
	})
	return s, out
}

func docCacheNotify(t *testing.T, s *Server, method string, params any) {
	t.Helper()
	raw, err := json.Marshal(params)
	if err != nil {
		t.Fatalf("marshal %s params: %v", method, err)
	}
	h := s.notifications[method]
	if h == nil {
		t.Fatalf("notification handler %q is not registered", method)
	}
	if err := h(context.Background(), raw); err != nil {
		t.Fatalf("%s: %v", method, err)
	}
}

func docCacheRequest(t *testing.T, s *Server, method string, params any) any {
	t.Helper()
	raw, err := json.Marshal(params)
	if err != nil {
		t.Fatalf("marshal %s params: %v", method, err)
	}
	h := s.requests[method]
	if h == nil {
		t.Fatalf("request handler %q is not registered", method)
	}
	res, err := h(context.Background(), raw)
	if err != nil {
		t.Fatalf("%s: %v", method, err)
	}
	return res
}

func docCacheOpen(t *testing.T, s *Server, uri, text string, version int) {
	t.Helper()
	docCacheNotify(t, s, "textDocument/didOpen", DidOpenTextDocumentParams{
		TextDocument: TextDocumentItem{URI: uri, LanguageID: "cal", Version: version, Text: text},
	})
}

func docCacheChange(t *testing.T, s *Server, uri, text string, version int) {
	t.Helper()
	docCacheNotify(t, s, "textDocument/didChange", DidChangeTextDocumentParams{
		TextDocument:   VersionedTextDocumentIdentifier{URI: uri, Version: version},
		ContentChanges: []TextDocumentContentChangeEvent{{Text: text}},
	})
}

func docCacheClose(t *testing.T, s *Server, uri string) {
	t.Helper()
	docCacheNotify(t, s, "textDocument/didClose", DidCloseTextDocumentParams{
		TextDocument: TextDocumentIdentifier{URI: uri},
	})
}

func docCacheCheckEmpty(t *testing.T, s *Server, stage string) {
	t.Helper()
	s.docCache.docMu.Lock()
	parsed, inc, tier2 := len(s.docCache.parsed), len(s.docCache.inc), len(s.docCache.tier2)
	s.docCache.docMu.Unlock()
	s.semMu.Lock()
	sem := len(s.semCache)
	s.semMu.Unlock()
	s.analysisMu.Lock()
	analysis := len(s.analysis)
	s.analysisMu.Unlock()
	if parsed != 0 || inc != 0 || tier2 != 0 || sem != 0 || analysis != 0 {
		t.Fatalf("%s: docCache not empty: parsed=%d inc=%d tier2=%d sem=%d analysis=%d",
			stage, parsed, inc, tier2, sem, analysis)
	}
}

func docCacheHasTier1Code(s *Server, key, code string) bool {
	s.analysisMu.Lock()
	defer s.analysisMu.Unlock()
	if st := s.analysis[key]; st != nil {
		return hasCode(st.tier1LSP, code)
	}
	return false
}

func docCacheHasTier2Code(s *Server, key, code string) bool {
	s.analysisMu.Lock()
	defer s.analysisMu.Unlock()
	if st := s.analysis[key]; st != nil {
		return hasCode(st.tier2LSP, code)
	}
	return false
}

func TestDocCacheParsesOncePerDocumentVersion(t *testing.T) {
	s, _ := newDocCacheTestServer(t, nil, nil)
	uri := "file:///C:/work/c50150 - Cache Document.txt"
	docCacheOpen(t, s, uri, docCacheTestCodeunit, 1)

	if got := s.ParseCount(); got != 0 {
		t.Fatalf("ParseCount after didOpen = %d, want 0 (Tier-1 must not fill docCache.parsed)", got)
	}
	var hooked []string
	s.SetParseHook(func(uri string) { hooked = append(hooked, uri) })

	pos := Position{Line: 8, Character: 10}
	td := TextDocumentIdentifier{URI: uri}
	options := FormattingOptions{TabSize: 2, InsertSpaces: true}

	if doc, ok := s.semanticForURI(uri); !ok || doc == nil || doc.Obj == nil {
		t.Fatalf("semanticForURI failed: ok=%v doc=%v", ok, doc)
	}
	if got := s.ParseCount(); got != 1 {
		t.Fatalf("ParseCount after semanticForURI = %d, want 1", got)
	}

	docCacheRequest(t, s, "textDocument/hover", HoverParams{TextDocumentPositionParams: TextDocumentPositionParams{TextDocument: td, Position: pos}})
	docCacheRequest(t, s, "textDocument/definition", DefinitionParams{TextDocumentPositionParams: TextDocumentPositionParams{TextDocument: td, Position: pos}})
	docCacheRequest(t, s, "textDocument/references", ReferenceParams{
		TextDocumentPositionParams: TextDocumentPositionParams{TextDocument: td, Position: pos},
		Context:                    ReferenceContext{IncludeDeclaration: true},
	})
	docCacheRequest(t, s, "textDocument/documentSymbol", DocumentSymbolParams{TextDocument: td})
	docCacheRequest(t, s, "textDocument/formatting", DocumentFormattingParams{TextDocument: td, Options: options})
	docCacheRequest(t, s, "textDocument/rangeFormatting", DocumentRangeFormattingParams{
		TextDocument: td,
		Range:        Range{Start: Position{Line: 0, Character: 0}, End: Position{Line: 14, Character: 1}},
		Options:      options,
	})
	docCacheRequest(t, s, "textDocument/onTypeFormatting", DocumentOnTypeFormattingParams{
		TextDocument: td, Position: pos, Ch: " ", Options: options,
	})

	if got := s.ParseCount(); got != 1 {
		t.Fatalf("ParseCount after all same-version handlers = %d, want exactly 1", got)
	}
	if len(hooked) != 1 || hooked[0] != CanonicalURI(uri) {
		t.Fatalf("parse hook calls = %v, want one for %s", hooked, CanonicalURI(uri))
	}

	updated := strings.Replace(docCacheTestCodeunit, "Value := 1;", "Value := 2;", 1)
	docCacheChange(t, s, uri, updated, 2)
	if doc, ok := s.semanticForURI(uri); !ok || doc == nil || doc.Version != 2 {
		t.Fatalf("semanticForURI after didChange failed: ok=%v doc=%v", ok, doc)
	}
	if got := s.ParseCount(); got != 2 {
		t.Fatalf("ParseCount after didChange + semantic request = %d, want 2", got)
	}
	if len(hooked) != 2 {
		t.Fatalf("parse hook calls after new version = %d, want 2", len(hooked))
	}
}

func TestDocCacheOnTypeFormattingDoesNotFillSemanticCache(t *testing.T) {
	s, _ := newDocCacheTestServer(t, nil, nil)
	uri := "file:///C:/work/c50150 - Cache OnType.txt"
	docCacheOpen(t, s, uri, docCacheTestCodeunit, 1)

	td := TextDocumentIdentifier{URI: uri}
	docCacheRequest(t, s, "textDocument/onTypeFormatting", DocumentOnTypeFormattingParams{
		TextDocument: td,
		Position:     Position{Line: 8, Character: 10},
		Ch:           " ",
		Options:      FormattingOptions{TabSize: 2, InsertSpaces: true},
	})

	if got := s.ParseCount(); got != 1 {
		t.Fatalf("ParseCount after onTypeFormatting = %d, want 1", got)
	}
	key := CanonicalURI(uri)
	s.docCache.docMu.Lock()
	parsed := s.docCache.parsed[key]
	s.docCache.docMu.Unlock()
	if parsed == nil || parsed.Obj == nil {
		t.Fatal("onTypeFormatting did not populate docCache.parsed")
	}
	s.semMu.Lock()
	n := len(s.semCache)
	s.semMu.Unlock()
	if n != 0 {
		t.Fatalf("semCache has %d entries after onTypeFormatting, want 0", n)
	}
}

const docCacheTableSrc = `OBJECT Table 18 Customer
{
  PROPERTIES
  {
  }
  FIELDS
  {
    { 1   ;   ;No.                 ;Code20         }
    { 2   ;   ;Name                ;Text50         }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`

const docCacheTableNoNameSrc = `OBJECT Table 18 Customer
{
  PROPERTIES
  {
  }
  FIELDS
  {
    { 1   ;   ;No.                 ;Code20         }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`

const docCacheTier2CodeunitSrc = `OBJECT Codeunit 50151 Cache Tier2
{
  PROPERTIES
  {
  }
  CODE
  {
    VAR
      Cust@1000 : Record 18;
    PROCEDURE Check@1();
    BEGIN
      Cust.Name := 'X';
    END;

    BEGIN
    END.
  }
}
`

func TestTier2CacheIsolationAndWorkspaceInvalidation(t *testing.T) {
	dir := t.TempDir()
	tablePath := filepath.Join(dir, "t18 - Customer.txt")
	cuPath := filepath.Join(dir, "c50151 - Cache Tier2.txt")
	if err := os.WriteFile(tablePath, []byte(docCacheTableSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cuPath, []byte(docCacheTier2CodeunitSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	st := workspace.NewStore(config.Default().FileNaming)
	if _, err := st.LoadDirs(dir); err != nil {
		t.Fatalf("LoadDirs: %v", err)
	}

	s, out := newDocCacheTestServer(t, st, onlyRulesConfigLoader(config.RuleUnresolvedIdent))
	cuURI := PathToFileURI(cuPath)
	tableURI := PathToFileURI(tablePath)
	cuKey := CanonicalURI(cuURI)

	docCacheOpen(t, s, cuURI, docCacheTier2CodeunitSrc, 1)
	docCacheOpen(t, s, tableURI, docCacheTableSrc, 1)

	if docCacheHasTier1Code(s, cuKey, config.RuleUnresolvedIdent) {
		t.Fatal("Tier-1 must never emit workspace-scoped CAL080")
	}

	cuSnap, ok := s.DocumentSnapshot(cuURI)
	if !ok {
		t.Fatal("codeunit snapshot missing")
	}
	tableSnap, ok := s.DocumentSnapshot(tableURI)
	if !ok {
		t.Fatal("table snapshot missing")
	}

	incEntry := incCacheFor(s, cuKey)
	t2Entry := s.tier2CacheFor(cuKey)
	if incEntry == nil || incEntry.rules == nil || t2Entry == nil || t2Entry.rules == nil {
		t.Fatal("missing Tier-1/Tier-2 cache entries")
	}
	if incEntry.rules == t2Entry.rules {
		t.Fatal("Tier-1 and Tier-2 must not share an AnalyzeCache")
	}

	// Initial workspace snapshot: Customer.Name exists, so no CAL080.
	s.runTier2(context.Background(), cuSnap, st.Snapshot(), 0)
	if docCacheHasTier2Code(s, cuKey, config.RuleUnresolvedIdent) {
		t.Fatal("unexpected CAL080 with valid table field")
	}
	t2Entry.mu.Lock()
	ver0 := t2Entry.schemaVersion
	t2Entry.mu.Unlock()
	if ver0 == 0 {
		t.Fatal("tier2 schemaVersion was not initialized")
	}

	// Remove the table field directly in workspace.Store: Tier-2 must observe
	// the new wsSnap and publish CAL080 instead of serving stale cached units.
	wsSnap2, changed := st.SetOverlay(CanonicalURI(tableSnap.URI), tableSnap.Path, docCacheTableNoNameSrc)
	if len(changed) == 0 {
		t.Fatal("table overlay update reported no changed objects")
	}
	out.Reset()
	s.runTier2(context.Background(), cuSnap, wsSnap2, 0)
	if !docCacheHasTier2Code(s, cuKey, config.RuleUnresolvedIdent) {
		t.Fatal("Tier-2 did not publish CAL080 after removing table field")
	}
	if !strings.Contains(out.String(), config.RuleUnresolvedIdent) {
		t.Fatalf("published diagnostics do not contain CAL080 after table edit: %s", out.String())
	}
	t2Entry.mu.Lock()
	ver1 := t2Entry.schemaVersion
	t2Entry.mu.Unlock()
	if ver1 <= ver0 {
		t.Fatalf("tier2 schemaVersion did not advance after workspace change: %d -> %d", ver0, ver1)
	}
	if docCacheHasTier1Code(s, cuKey, config.RuleUnresolvedIdent) {
		t.Fatal("Tier-1 cache leaked workspace-scoped CAL080")
	}

	// Restore the field: Tier-2 must invalidate its cache again and clear CAL080.
	wsSnap3, _ := st.SetOverlay(CanonicalURI(tableSnap.URI), tableSnap.Path, docCacheTableSrc)
	out.Reset()
	s.runTier2(context.Background(), cuSnap, wsSnap3, 0)
	if docCacheHasTier2Code(s, cuKey, config.RuleUnresolvedIdent) {
		t.Fatal("Tier-2 kept stale CAL080 after restoring table field")
	}
	if strings.Contains(out.String(), config.RuleUnresolvedIdent) {
		t.Fatalf("republished stale CAL080 after restoring table field: %s", out.String())
	}
	t2Entry.mu.Lock()
	ver2 := t2Entry.schemaVersion
	t2Entry.mu.Unlock()
	if ver2 <= ver1 {
		t.Fatalf("tier2 schemaVersion did not advance after restore: %d -> %d", ver1, ver2)
	}
}

func TestDocCacheDidCloseAndClearReleaseAllMaps(t *testing.T) {
	s, _ := newDocCacheTestServer(t, nil, nil)
	uri := "file:///C:/work/c50150 - Cache Leak.txt"
	docCacheOpen(t, s, uri, docCacheTestCodeunit, 1)
	if doc, ok := s.semanticForURI(uri); !ok || doc == nil {
		t.Fatal("semanticForURI failed")
	}
	docCacheRequest(t, s, "textDocument/hover", HoverParams{TextDocumentPositionParams: TextDocumentPositionParams{
		TextDocument: TextDocumentIdentifier{URI: uri},
		Position:     Position{Line: 8, Character: 10},
	}})

	docCacheClose(t, s, uri)
	docCacheCheckEmpty(t, s, "didClose")

	// clearIncrementalCaches (called on Serve teardown) must also clear every
	// document cache map even without didClose.
	docCacheOpen(t, s, uri, docCacheTestCodeunit, 1)
	if doc, ok := s.semanticForURI(uri); !ok || doc == nil {
		t.Fatal("semanticForURI after reopen failed")
	}
	docCacheRequest(t, s, "textDocument/documentSymbol", DocumentSymbolParams{TextDocument: TextDocumentIdentifier{URI: uri}})
	s.clearIncrementalCaches()
	docCacheCheckEmpty(t, s, "clearIncrementalCaches")
}

func docCacheStressNotify(s *Server, method string, params any) {
	raw, err := json.Marshal(params)
	if err != nil {
		return
	}
	if h := s.notifications[method]; h != nil {
		_ = h(context.Background(), raw)
	}
}

func docCacheStressRequest(s *Server, method string, params any) {
	raw, err := json.Marshal(params)
	if err != nil {
		return
	}
	if h := s.requests[method]; h != nil {
		_, _ = h(context.Background(), raw)
	}
}

func TestDocCacheConcurrentStress(t *testing.T) {
	dir := t.TempDir()
	tablePath := filepath.Join(dir, "t18 - Customer.txt")
	if err := os.WriteFile(tablePath, []byte(docCacheTableSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	const workers = 16
	uris := make([]string, workers)
	for i := 0; i < workers; i++ {
		name := fmt.Sprintf("c%d - Stress %d.txt", 50200+i, i)
		src := strings.Replace(docCacheTier2CodeunitSrc,
			"OBJECT Codeunit 50151 Cache Tier2",
			fmt.Sprintf("OBJECT Codeunit %d Stress %d", 50200+i, i), 1)
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		uris[i] = PathToFileURI(path)
	}
	st := workspace.NewStore(config.Default().FileNaming)
	if _, err := st.LoadDirs(dir); err != nil {
		t.Fatalf("LoadDirs: %v", err)
	}

	s, _ := newDocCacheTestServer(t, st, onlyRulesConfigLoader(
		config.RuleUnresolvedIdent, config.RuleUnusedLocalVar, config.RuleCallSignature))
	s.SetDebounce(0)
	s.SetTier2Debounce(0)

	tableURI := PathToFileURI(tablePath)
	options := FormattingOptions{TabSize: 2, InsertSpaces: true}
	pos := Position{Line: 8, Character: 10}

	callOps := func(uri string) {
		td := TextDocumentIdentifier{URI: uri}
		docCacheStressRequest(s, "textDocument/hover", HoverParams{TextDocumentPositionParams: TextDocumentPositionParams{TextDocument: td, Position: pos}})
		docCacheStressRequest(s, "textDocument/completion", CompletionParams{TextDocumentPositionParams: TextDocumentPositionParams{TextDocument: td, Position: pos}})
		docCacheStressRequest(s, "textDocument/definition", DefinitionParams{TextDocumentPositionParams: TextDocumentPositionParams{TextDocument: td, Position: pos}})
		docCacheStressRequest(s, "textDocument/documentSymbol", DocumentSymbolParams{TextDocument: td})
		docCacheStressRequest(s, "textDocument/rangeFormatting", DocumentRangeFormattingParams{
			TextDocument: td,
			Range:        Range{Start: Position{Line: 0, Character: 0}, End: Position{Line: 14, Character: 1}},
			Options:      options,
		})
		docCacheStressRequest(s, "textDocument/onTypeFormatting", DocumentOnTypeFormattingParams{
			TextDocument: td, Position: pos, Ch: " ", Options: options,
		})
	}

	var wg sync.WaitGroup

	// 16 document workers: didOpen/didChange/didClose plus every LSP reader.
	for i := 0; i < workers; i++ {
		uri := uris[i]
		wg.Add(1)
		go func() {
			defer wg.Done()
			docCacheStressNotify(s, "textDocument/didOpen", DidOpenTextDocumentParams{
				TextDocument: TextDocumentItem{URI: uri, LanguageID: "cal", Version: 1, Text: docCacheTier2CodeunitSrc},
			})
			ver := 1
			for iter := 0; iter < 4; iter++ {
				if iter == 2 {
					docCacheStressNotify(s, "textDocument/didClose", DidCloseTextDocumentParams{
						TextDocument: TextDocumentIdentifier{URI: uri},
					})
					docCacheStressNotify(s, "textDocument/didOpen", DidOpenTextDocumentParams{
						TextDocument: TextDocumentItem{URI: uri, LanguageID: "cal", Version: 1, Text: docCacheTier2CodeunitSrc},
					})
					ver = 1
				}
				ver++
				text := strings.Replace(docCacheTier2CodeunitSrc, "Cust.Name := 'X';",
					fmt.Sprintf("Cust.Name := '%d';", iter), 1)
				docCacheStressNotify(s, "textDocument/didChange", DidChangeTextDocumentParams{
					TextDocument:   VersionedTextDocumentIdentifier{URI: uri, Version: ver},
					ContentChanges: []TextDocumentContentChangeEvent{{Text: text}},
				})
				callOps(uri)
			}
			docCacheStressNotify(s, "textDocument/didClose", DidCloseTextDocumentParams{
				TextDocument: TextDocumentIdentifier{URI: uri},
			})
		}()
	}

	// Dedicated table editor toggles the shared schema concurrently so Tier-2
	// runs repeatedly with new workspace snapshots.
	wg.Add(1)
	go func() {
		defer wg.Done()
		docCacheStressNotify(s, "textDocument/didOpen", DidOpenTextDocumentParams{
			TextDocument: TextDocumentItem{URI: tableURI, LanguageID: "cal", Version: 1, Text: docCacheTableSrc},
		})
		ver := 1
		for iter := 0; iter < 8; iter++ {
			ver++
			text := docCacheTableSrc
			if iter%2 == 0 {
				text = docCacheTableNoNameSrc
			}
			docCacheStressNotify(s, "textDocument/didChange", DidChangeTextDocumentParams{
				TextDocument:   VersionedTextDocumentIdentifier{URI: tableURI, Version: ver},
				ContentChanges: []TextDocumentContentChangeEvent{{Text: text}},
			})
			docCacheStressRequest(s, "textDocument/documentSymbol", DocumentSymbolParams{TextDocument: TextDocumentIdentifier{URI: tableURI}})
		}
		docCacheStressNotify(s, "textDocument/didClose", DidCloseTextDocumentParams{
			TextDocument: TextDocumentIdentifier{URI: tableURI},
		})
	}()

	// Two shared readers continuously request semantic/parse-backed handlers on
	// all worker URIs while they are mutated and closed.
	for r := 0; r < 2; r++ {
		wg.Add(1)
		go func(offset int) {
			defer wg.Done()
			for iter := 0; iter < 12; iter++ {
				uri := uris[(offset+iter)%workers]
				if _, ok := s.semanticForURI(uri); ok {
					callOps(uri)
				}
			}
		}(r * workers / 2)
	}

	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(60 * time.Second):
		t.Fatal("concurrent docCache stress timed out")
	}
}
