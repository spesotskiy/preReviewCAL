package lsp

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"prereviewcal/internal/config"
)

func holdingTableTwoFieldPK(id int, name string) string {
	return fmt.Sprintf(`OBJECT Table %d %s
{
  FIELDS
  {
    { 1 ; ;Code ;Code20 }
    { 2 ; ;SubCode ;Code20 }
  }
  KEYS
  {
    { ;Code,SubCode ;Clustered=Yes }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`, id, name)
}

func holdingTableOneFieldPK(id int, name string) string {
	return fmt.Sprintf(`OBJECT Table %d %s
{
  FIELDS
  {
    { 1 ; ;Code ;Code20 }
  }
  KEYS
  {
    { ;Code ;Clustered=Yes }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`, id, name)
}

func holdingConsumerSource(call string) string {
	return fmt.Sprintf(`OBJECT Codeunit 50001 Test Holding
{
  CODE
  {
    PROCEDURE Run@1();
    VAR
      RecL@1000 : Record 50070;
      CodeL@1001 : Code[20];
    BEGIN
      %s
    END;

    BEGIN
    END.
  }
}
`, call)
}

const (
	holdingSingleCall = "IF RecL.GET(CodeL) THEN;"
	holdingDoubleCall = "IF RecL.GET(CodeL, CodeL) THEN;"
)

func initializeMultiRootServer(t *testing.T, c *testClient, encodings []string, rootURI string, folders []string) InitializeResult {
	t.Helper()
	caps := map[string]any{}
	if encodings != nil {
		caps["general"] = map[string]any{"positionEncodings": encodings}
	}
	params := map[string]any{
		"clientInfo":   map[string]any{"name": "test-client"},
		"capabilities": caps,
	}
	if rootURI != "" {
		params["rootUri"] = PathToFileURI(rootURI)
	}
	if len(folders) > 0 {
		arr := make([]map[string]any, 0, len(folders))
		for i, folder := range folders {
			arr = append(arr, map[string]any{
				"uri":  PathToFileURI(folder),
				"name": fmt.Sprintf("folder%d", i),
			})
		}
		params["workspaceFolders"] = arr
	}
	c.request(1, "initialize", params)
	m := c.recv()
	if m.Error != nil {
		t.Fatalf("initialize failed: %+v", m.Error)
	}
	var res InitializeResult
	if err := json.Unmarshal(m.Result, &res); err != nil {
		t.Fatalf("decode initialize result: %v", err)
	}
	c.notify("initialized", map[string]any{})
	return res
}

func shutdownMultiRootServer(t *testing.T, c *testClient, id int) {
	t.Helper()
	m := navRPC(t, c, id, "shutdown", nil)
	if m.Error != nil || string(m.Result) != "null" {
		t.Fatalf("shutdown = result %s, error %+v", m.Result, m.Error)
	}
	c.notify("exit", nil)
	if code := c.waitExit(); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
}

func waitPublishForVersion(t *testing.T, c *testClient, uri string, version int) PublishDiagnosticsParams {
	t.Helper()
	want := CanonicalURI(uri)
	for i := 0; i < 128; i++ {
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
		if p.Version == nil || *p.Version != version {
			continue
		}
		return p
	}
	t.Fatalf("did not receive publishDiagnostics for %s version %d", uri, version)
	return PublishDiagnosticsParams{}
}

func waitPublishForVersionCode(t *testing.T, c *testClient, uri string, version int, code string) PublishDiagnosticsParams {
	t.Helper()
	want := CanonicalURI(uri)
	for i := 0; i < 128; i++ {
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
		if p.Version == nil || *p.Version != version || !hasCode(p.Diagnostics, code) {
			continue
		}
		return p
	}
	t.Fatalf("did not receive publishDiagnostics for %s version %d with %s", uri, version, code)
	return PublishDiagnosticsParams{}
}

// syncDiagnostics forces a synchronous Tier-2 pass by saving the open document
// and returns the diagnostics published for its current version.
func syncDiagnostics(t *testing.T, c *testClient, id int, uri string, version int) PublishDiagnosticsParams {
	t.Helper()
	c.notify("textDocument/didSave", DidSaveTextDocumentParams{
		TextDocument: TextDocumentIdentifier{URI: uri},
	})
	col := requestCollecting(t, c, id, "workspace/symbol", WorkspaceSymbolParams{Query: "no-such-symbol-sync"})
	p, ok := col.latest[CanonicalURI(uri)]
	if !ok {
		t.Fatalf("no publishDiagnostics for %s after didSave", uri)
	}
	if p.Version == nil || *p.Version != version {
		got := -1
		if p.Version != nil {
			got = *p.Version
		}
		t.Fatalf("publish for %s version = %d, want %d", uri, got, version)
	}
	return p
}

func requestDefinition(t *testing.T, c *testClient, id int, uri string, pos Position) Location {
	t.Helper()
	m := navRPC(t, c, id, "textDocument/definition", TextDocumentPositionParams{
		TextDocument: TextDocumentIdentifier{URI: uri},
		Position:     pos,
	})
	if m.Error != nil {
		t.Fatalf("definition failed: %+v", m.Error)
	}
	if string(m.Result) == "null" {
		t.Fatalf("definition for %s returned null", uri)
	}
	var loc Location
	if err := json.Unmarshal(m.Result, &loc); err != nil {
		t.Fatalf("decode definition %s: %v", m.Result, err)
	}
	return loc
}

func requestHoverAt(t *testing.T, c *testClient, id int, uri string, pos Position) *Hover {
	t.Helper()
	m := navRPC(t, c, id, "textDocument/hover", TextDocumentPositionParams{
		TextDocument: TextDocumentIdentifier{URI: uri},
		Position:     pos,
	})
	if m.Error != nil {
		t.Fatalf("hover failed: %+v", m.Error)
	}
	if string(m.Result) == "null" {
		return nil
	}
	var hv Hover
	if err := json.Unmarshal(m.Result, &hv); err != nil {
		t.Fatalf("decode hover %s: %v", m.Result, err)
	}
	return &hv
}

func requestSignatureAt(t *testing.T, c *testClient, id int, uri string, pos Position) *SignatureHelp {
	t.Helper()
	m := navRPC(t, c, id, "textDocument/signatureHelp", TextDocumentPositionParams{
		TextDocument: TextDocumentIdentifier{URI: uri},
		Position:     pos,
	})
	if m.Error != nil {
		t.Fatalf("signatureHelp failed: %+v", m.Error)
	}
	if string(m.Result) == "null" {
		return nil
	}
	var help SignatureHelp
	if err := json.Unmarshal(m.Result, &help); err != nil {
		t.Fatalf("decode signatureHelp %s: %v", m.Result, err)
	}
	return &help
}

func assertSingleCodePrimaryKey(t *testing.T, c *testClient, uri, text, tableURI string, baseID int) {
	t.Helper()
	def := requestDefinition(t, c, baseID, uri, inlayPos(t, text, "50070", 0))
	if CanonicalURI(def.URI) != CanonicalURI(tableURI) {
		t.Fatalf("definition URI = %q, want %q", def.URI, tableURI)
	}

	hv := requestHoverAt(t, c, baseID+1, uri, inlayPos(t, text, "GET(", 0))
	if hv == nil {
		t.Fatal("hover on GET returned nil")
	}
	for _, want := range []string{
		`Table 50070 "Holding Division"`,
		"| 1 | `Code` | `Code` | 20 |",
	} {
		if !strings.Contains(hv.Contents.Value, want) {
			t.Fatalf("hover missing %q:\n%s", want, hv.Contents.Value)
		}
	}
	for _, bad := range []string{"SubCode", "| 2 |"} {
		if strings.Contains(hv.Contents.Value, bad) {
			t.Fatalf("hover unexpectedly contains %q:\n%s", bad, hv.Contents.Value)
		}
	}

	help := requestSignatureAt(t, c, baseID+2, uri, inlayPosAfter(t, text, "RecL.GET(", 0))
	if help == nil || len(help.Signatures) != 1 {
		t.Fatalf("signatureHelp = %+v", help)
	}
	sig := help.Signatures[0]
	if sig.Label != `GET("Code": Code[20]): Boolean` {
		t.Fatalf("signature label = %q, want single Code primary key", sig.Label)
	}
	if len(sig.Parameters) != 1 || sig.Parameters[0].Label != `"Code": Code[20]` {
		t.Fatalf("signature parameters = %+v, want exactly Code", sig.Parameters)
	}
	if sig.Documentation != `Table 50070 "Holding Division" · Primary key` {
		t.Fatalf("signature documentation = %q", sig.Documentation)
	}
}

// TestMultiRootScenarioUserFolders reproduces the reported multi-root bug:
// clnav holds a 2-field PK table (also hidden under .cline) while STR has its
// own .prereviewcal.json with symbolsDir Store and a 1-field PK table.
func TestMultiRootScenarioUserFolders(t *testing.T) {
	base := t.TempDir()
	clnav := filepath.Join(base, "clnav")
	str := filepath.Join(base, "STR")
	clnavHiddenTable := filepath.Join(clnav, ".cline", "temp", "1794597278822_dz6fh", "ref", "NAV", "t50070 - Holding Division.txt")
	clnavVisibleTable := filepath.Join(clnav, "ref", "t50070 - Holding Division.txt")
	strNavTable := filepath.Join(str, "Store", "NAV", "t50070 - Holding Division.txt")
	strDoc := filepath.Join(str, "Store", "TEST", "c50001 - Test Holding.txt")

	writeTestFile(t, clnavHiddenTable, holdingTableTwoFieldPK(50070, "Holding Division"))
	writeTestFile(t, clnavVisibleTable, holdingTableTwoFieldPK(50070, "Holding Division"))
	writeTestFile(t, filepath.Join(str, ".prereviewcal.json"), `{"symbolsDir":"Store"}`)
	writeTestFile(t, strNavTable, holdingTableOneFieldPK(50070, "Holding Division"))
	singleText := holdingConsumerSource(holdingSingleCall)
	writeTestFile(t, strDoc, singleText)

	var srv *Server
	c := startServer(t, func(s *Server) {
		srv = s
		s.SetDebounce(0)
		s.SetTier2Debounce(0)
	})
	res := initializeMultiRootServer(t, c, []string{"utf-16"}, "", []string{clnav, str})
	if res.Capabilities.Workspace == nil || res.Capabilities.Workspace.WorkspaceFolders == nil ||
		!res.Capabilities.Workspace.WorkspaceFolders.Supported ||
		!res.Capabilities.Workspace.WorkspaceFolders.ChangeNotifications {
		t.Fatalf("workspace folders capability missing: %+v", res.Capabilities.Workspace)
	}
	if got := srv.WorkspaceRoot(); got != clnav {
		t.Fatalf("WorkspaceRoot() = %q, want first folder %q", got, clnav)
	}

	docURI := PathToFileURI(strDoc)
	tableURI := PathToFileURI(strNavTable)
	c.notify("textDocument/didOpen", DidOpenTextDocumentParams{
		TextDocument: TextDocumentItem{URI: docURI, LanguageID: "cal", Version: 1, Text: singleText},
	})
	waitPublishForVersion(t, c, docURI, 1)
	initial := syncDiagnostics(t, c, 2, docURI, 1)
	if hasCode(initial.Diagnostics, config.RuleRecordGetArgs) {
		t.Fatalf("unexpected CAL063 against 1-field PK table: %+v", initial.Diagnostics)
	}

	assertSingleCodePrimaryKey(t, c, docURI, singleText, tableURI, 10)

	st := srv.workspaceStoreForPath(strDoc)
	if st == nil {
		t.Fatal("workspace store for STR document is nil")
	}
	snap := st.Snapshot()
	entry := snap.Entry("Table", 50070)
	if entry == nil || CanonicalURI(PathToFileURI(entry.Path)) != CanonicalURI(tableURI) {
		t.Fatalf("workspace entry for Table 50070 = %+v, want %s", entry, strNavTable)
	}
	if snap.AmbiguousID("Table", 50070) {
		t.Fatal("Table 50070 must not be ambiguous in the STR store")
	}

	doubleText := strings.Replace(singleText, holdingSingleCall, holdingDoubleCall, 1)
	c.notify("textDocument/didChange", DidChangeTextDocumentParams{
		TextDocument:   VersionedTextDocumentIdentifier{URI: docURI, Version: 2},
		ContentChanges: []TextDocumentContentChangeEvent{{Text: doubleText}},
	})
	withCAL063 := waitPublishForVersionCode(t, c, docURI, 2, config.RuleRecordGetArgs)
	diag, ok := findDiag(withCAL063.Diagnostics, config.RuleRecordGetArgs)
	if !ok {
		t.Fatalf("expected CAL063 publish, got %+v", withCAL063.Diagnostics)
	}
	if (!strings.Contains(diag.Message, "ожидает 1") && !strings.Contains(diag.Message, "expects 1")) ||
		!strings.Contains(diag.Message, "(Code)") || strings.Contains(diag.Message, "SubCode") {
		t.Fatalf("CAL063 message = %q, want 1-field PK (Code) expectation", diag.Message)
	}

	c.notify("textDocument/didChange", DidChangeTextDocumentParams{
		TextDocument:   VersionedTextDocumentIdentifier{URI: docURI, Version: 3},
		ContentChanges: []TextDocumentContentChangeEvent{{Text: singleText}},
	})
	reverted := syncDiagnostics(t, c, 20, docURI, 3)
	if hasCode(reverted.Diagnostics, config.RuleRecordGetArgs) {
		t.Fatalf("CAL063 remained after reverting to single-arg GET: %+v", reverted.Diagnostics)
	}

	shutdownMultiRootServer(t, c, 900)
}

// TestConfigBoundaryDoesNotScanAboveConfig ensures a document inside a nested
// project is served only by the nearest config root and its symbolsDir.
func TestConfigBoundaryDoesNotScanAboveConfig(t *testing.T) {
	base := t.TempDir()
	parent := filepath.Join(base, "parent")
	str := filepath.Join(parent, "STR")
	parentTable := filepath.Join(parent, "t50070 - Holding Division.txt")
	strConfig := filepath.Join(str, ".prereviewcal.json")
	strNavTable := filepath.Join(str, "Store", "NAV", "t50070 - Holding Division.txt")
	strDoc := filepath.Join(str, "Store", "TEST", "c50001 - Test Holding.txt")

	writeTestFile(t, parentTable, holdingTableTwoFieldPK(50070, "Holding Division"))
	writeTestFile(t, strConfig, `{"symbolsDir":"Store"}`)
	writeTestFile(t, strNavTable, holdingTableOneFieldPK(50070, "Holding Division"))
	singleText := holdingConsumerSource(holdingSingleCall)
	writeTestFile(t, strDoc, singleText)

	for _, tt := range []struct {
		name   string
		folder string
	}{
		{"workspace folder is parent", parent},
		{"workspace folder is test directory", filepath.Join(str, "Store", "TEST")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var srv *Server
			c := startServer(t, func(s *Server) {
				srv = s
				s.SetDebounce(0)
				s.SetTier2Debounce(0)
			})
			initializeMultiRootServer(t, c, []string{"utf-16"}, "", []string{tt.folder})

			docURI := PathToFileURI(strDoc)
			tableURI := PathToFileURI(strNavTable)
			c.notify("textDocument/didOpen", DidOpenTextDocumentParams{
				TextDocument: TextDocumentItem{URI: docURI, LanguageID: "cal", Version: 1, Text: singleText},
			})
			waitPublishForVersion(t, c, docURI, 1)
			diags := syncDiagnostics(t, c, 2, docURI, 1)
			if hasCode(diags.Diagnostics, config.RuleRecordGetArgs) {
				t.Fatalf("unexpected CAL063 across config boundary: %+v", diags.Diagnostics)
			}
			assertSingleCodePrimaryKey(t, c, docURI, singleText, tableURI, 10)

			st := srv.workspaceStoreForPath(strDoc)
			if st == nil {
				t.Fatal("store for nested config document is nil")
			}
			snap := st.Snapshot()
			entry := snap.Entry("Table", 50070)
			if entry == nil || CanonicalURI(PathToFileURI(entry.Path)) != CanonicalURI(tableURI) {
				t.Fatalf("Table 50070 entry = %+v, want %s", entry, strNavTable)
			}
			if snap.AmbiguousID("Table", 50070) {
				t.Fatal("parent/t50070 must not make nested Table 50070 ambiguous")
			}
			for _, e := range snap.Entries() {
				if CanonicalURI(PathToFileURI(e.Path)) == CanonicalURI(PathToFileURI(parentTable)) {
					t.Fatalf("parent table outside .prereviewcal.json leaked into nested store: %s", e.Path)
				}
			}

			shutdownMultiRootServer(t, c, 900)
		})
	}
}

// TestSymbolsDirExcludesSiblingDumps ensures only STR/Store is scanned when
// symbolsDir points inside the project, ignoring an earlier-sorting Archive.
func TestSymbolsDirExcludesSiblingDumps(t *testing.T) {
	base := t.TempDir()
	str := filepath.Join(base, "STR")
	archiveTable := filepath.Join(str, "Archive", "t50070 - Holding Division.txt")
	navTable := filepath.Join(str, "Store", "NAV", "t50070 - Holding Division.txt")
	docPath := filepath.Join(str, "Store", "TEST", "c50001 - Test Holding.txt")

	writeTestFile(t, filepath.Join(str, ".prereviewcal.json"), `{"symbolsDir":"Store"}`)
	writeTestFile(t, archiveTable, holdingTableTwoFieldPK(50070, "Holding Division"))
	writeTestFile(t, navTable, holdingTableOneFieldPK(50070, "Holding Division"))
	singleText := holdingConsumerSource(holdingSingleCall)
	writeTestFile(t, docPath, singleText)

	var srv *Server
	c := startServer(t, func(s *Server) {
		srv = s
		s.SetDebounce(0)
		s.SetTier2Debounce(0)
	})
	initializeMultiRootServer(t, c, []string{"utf-16"}, "", []string{str})

	docURI := PathToFileURI(docPath)
	tableURI := PathToFileURI(navTable)
	c.notify("textDocument/didOpen", DidOpenTextDocumentParams{
		TextDocument: TextDocumentItem{URI: docURI, LanguageID: "cal", Version: 1, Text: singleText},
	})
	waitPublishForVersion(t, c, docURI, 1)
	diags := syncDiagnostics(t, c, 2, docURI, 1)
	if hasCode(diags.Diagnostics, config.RuleRecordGetArgs) {
		t.Fatalf("unexpected CAL063 from Archive table: %+v", diags.Diagnostics)
	}
	assertSingleCodePrimaryKey(t, c, docURI, singleText, tableURI, 10)

	st := srv.workspaceStoreForPath(docPath)
	if st == nil {
		t.Fatal("store is nil")
	}
	snap := st.Snapshot()
	entry := snap.Entry("Table", 50070)
	if entry == nil || CanonicalURI(PathToFileURI(entry.Path)) != CanonicalURI(tableURI) {
		t.Fatalf("Table 50070 entry = %+v, want %s", entry, navTable)
	}
	if snap.AmbiguousID("Table", 50070) {
		t.Fatal("Archive dump made Table 50070 ambiguous")
	}
	for _, e := range snap.Entries() {
		if CanonicalURI(PathToFileURI(e.Path)) == CanonicalURI(PathToFileURI(archiveTable)) {
			t.Fatalf("Archive table leaked into symbolsDir store: %s", e.Path)
		}
	}

	shutdownMultiRootServer(t, c, 900)
}

type multiRootIsolationFixture struct {
	rootA        string
	rootB        string
	tableA       string
	docA         string
	hiddenTableA string
	tableB       string
	docB         string
	tableOne     string
	tableTwo     string
	docSingle    string
}

func newMultiRootIsolationFixture(t *testing.T) *multiRootIsolationFixture {
	t.Helper()
	base := t.TempDir()
	rootA := filepath.Join(base, "repoA")
	rootB := filepath.Join(base, "repoB")
	f := &multiRootIsolationFixture{
		rootA:        rootA,
		rootB:        rootB,
		tableA:       filepath.Join(rootA, "Symbols", "NAV", "t50070 - Holding Division.txt"),
		docA:         filepath.Join(rootA, "Symbols", "TEST", "c50001 - Test Holding.txt"),
		hiddenTableA: filepath.Join(rootA, ".cline", "temp", "1794597278822_dz6fh", "ref", "NAV", "t50070 - Holding Division.txt"),
		tableB:       filepath.Join(rootB, "ref", "NAV", "t50070 - Holding Division.txt"),
		docB:         filepath.Join(rootB, "TEST", "c50001 - Test Holding.txt"),
		tableOne:     holdingTableOneFieldPK(50070, "Holding Division"),
		tableTwo:     holdingTableTwoFieldPK(50070, "Holding Division"),
		docSingle:    holdingConsumerSource(holdingSingleCall),
	}
	writeTestFile(t, filepath.Join(rootA, ".prereviewcal.json"), `{"language":"enu","symbolsDir":"Symbols"}`)
	writeTestFile(t, f.tableA, f.tableOne)
	writeTestFile(t, f.docA, f.docSingle)
	writeTestFile(t, f.hiddenTableA, f.tableTwo)
	writeTestFile(t, f.tableB, f.tableOne)
	writeTestFile(t, f.docB, f.docSingle)
	return f
}

func startIsolationServer(t *testing.T, f *multiRootIsolationFixture) (*testClient, *Server) {
	t.Helper()
	var srv *Server
	c := startServer(t, func(s *Server) {
		srv = s
		s.SetDebounce(0)
		s.SetTier2Debounce(0)
	})
	initializeMultiRootServer(t, c, []string{"utf-16"}, "", []string{f.rootA, f.rootB})
	return c, srv
}

func TestMultiRootFolderConfigAndStoreIsolation(t *testing.T) {
	f := newMultiRootIsolationFixture(t)
	c, srv := startIsolationServer(t, f)

	loadedA, err := srv.ResolveConfig(f.docA)
	if err != nil {
		t.Fatalf("ResolveConfig docA: %v", err)
	}
	if loadedA.ConfigDir != f.rootA || loadedA.Config.LanguageValue() != config.LanguageENU {
		t.Fatalf("docA config = dir %q lang %q", loadedA.ConfigDir, loadedA.Config.LanguageValue())
	}
	if loadedA.Config.SymbolsDir != filepath.Join(f.rootA, "Symbols") {
		t.Fatalf("docA symbolsDir = %q", loadedA.Config.SymbolsDir)
	}
	loadedB, err := srv.ResolveConfig(f.docB)
	if err != nil {
		t.Fatalf("ResolveConfig docB: %v", err)
	}
	if loadedB.ConfigDir != "" {
		t.Fatalf("docB picked up foreign config dir %q", loadedB.ConfigDir)
	}
	if loadedB.Config.LanguageValue() != config.LanguageRUS {
		t.Fatalf("docB language = %q, want default rus (not repoA enu)", loadedB.Config.LanguageValue())
	}

	storeA := srv.workspaceStoreForPath(f.docA)
	storeB := srv.workspaceStoreForPath(f.docB)
	if storeA == nil || storeB == nil || storeA == storeB {
		t.Fatalf("stores not isolated: A=%p B=%p", storeA, storeB)
	}
	entryA := storeA.Snapshot().Entry("Table", 50070)
	if entryA == nil || CanonicalURI(PathToFileURI(entryA.Path)) != CanonicalURI(PathToFileURI(f.tableA)) {
		t.Fatalf("storeA Table 50070 = %+v, want %s", entryA, f.tableA)
	}
	entryB := storeB.Snapshot().Entry("Table", 50070)
	if entryB == nil || CanonicalURI(PathToFileURI(entryB.Path)) != CanonicalURI(PathToFileURI(f.tableB)) {
		t.Fatalf("storeB Table 50070 = %+v, want %s", entryB, f.tableB)
	}

	shutdownMultiRootServer(t, c, 900)
}

func TestMultiRootOverlayIsolationBetweenFolders(t *testing.T) {
	f := newMultiRootIsolationFixture(t)
	c, srv := startIsolationServer(t, f)
	docAURI := PathToFileURI(f.docA)
	docBURI := PathToFileURI(f.docB)
	tableAURI := PathToFileURI(f.tableA)
	tableBURI := PathToFileURI(f.tableB)

	for _, doc := range []string{f.docA, f.docB} {
		c.notify("textDocument/didOpen", DidOpenTextDocumentParams{
			TextDocument: TextDocumentItem{URI: PathToFileURI(doc), LanguageID: "cal", Version: 1, Text: f.docSingle},
		})
	}
	waitPublishForVersion(t, c, docAURI, 1)
	waitPublishForVersion(t, c, docBURI, 1)
	if p := syncDiagnostics(t, c, 2, docAURI, 1); hasCode(p.Diagnostics, config.RuleRecordGetArgs) {
		t.Fatalf("unexpected CAL063 on docA: %+v", p.Diagnostics)
	}
	if p := syncDiagnostics(t, c, 3, docBURI, 1); hasCode(p.Diagnostics, config.RuleRecordGetArgs) {
		t.Fatalf("unexpected CAL063 on docB: %+v", p.Diagnostics)
	}

	// Unsaved 2-field PK table overlay in repoA breaks only repoA's document.
	c.notify("textDocument/didOpen", DidOpenTextDocumentParams{
		TextDocument: TextDocumentItem{URI: tableAURI, LanguageID: "cal", Version: 1, Text: f.tableTwo},
	})
	waitPublishForVersionCode(t, c, docAURI, 1, config.RuleRecordGetArgs)

	docBDiags := syncDiagnostics(t, c, 10, docBURI, 1)
	if hasCode(docBDiags.Diagnostics, config.RuleRecordGetArgs) {
		t.Fatalf("repoA overlay leaked into repoB doc: %+v", docBDiags.Diagnostics)
	}
	if loc := requestDefinition(t, c, 11, docBURI, inlayPos(t, f.docSingle, "50070", 0)); CanonicalURI(loc.URI) != CanonicalURI(tableBURI) {
		t.Fatalf("definition after repoA overlay = %q, want %q", loc.URI, tableBURI)
	}
	hv := requestHoverAt(t, c, 12, docBURI, inlayPos(t, f.docSingle, "GET(", 0))
	if hv == nil || !strings.Contains(hv.Contents.Value, "| 1 | `Code` | `Code` | 20 |") || strings.Contains(hv.Contents.Value, "SubCode") {
		t.Fatalf("repoB hover changed by repoA overlay: %+v", hv)
	}
	entryB := srv.workspaceStoreForPath(f.docB).Snapshot().Entry("Table", 50070)
	if entryB == nil || CanonicalURI(PathToFileURI(entryB.Path)) != CanonicalURI(tableBURI) {
		t.Fatalf("repoB store changed by repoA overlay: %+v", entryB)
	}

	// Close the repoA overlay without saving, then break repoB's table instead.
	c.notify("textDocument/didClose", DidCloseTextDocumentParams{
		TextDocument: TextDocumentIdentifier{URI: tableAURI},
	})
	c.notify("textDocument/didOpen", DidOpenTextDocumentParams{
		TextDocument: TextDocumentItem{URI: tableBURI, LanguageID: "cal", Version: 1, Text: f.tableTwo},
	})
	waitPublishForVersionCode(t, c, docBURI, 1, config.RuleRecordGetArgs)

	docADiags := syncDiagnostics(t, c, 20, docAURI, 1)
	if hasCode(docADiags.Diagnostics, config.RuleRecordGetArgs) {
		t.Fatalf("repoB overlay leaked into repoA doc: %+v", docADiags.Diagnostics)
	}
	if loc := requestDefinition(t, c, 21, docAURI, inlayPos(t, f.docSingle, "50070", 0)); CanonicalURI(loc.URI) != CanonicalURI(tableAURI) {
		t.Fatalf("definition after repoB overlay = %q, want %q", loc.URI, tableAURI)
	}

	shutdownMultiRootServer(t, c, 900)
}

func TestMultiRootWatchedFilesAndHiddenDumpIsolation(t *testing.T) {
	f := newMultiRootIsolationFixture(t)
	c, srv := startIsolationServer(t, f)
	docAURI := PathToFileURI(f.docA)
	docBURI := PathToFileURI(f.docB)
	tableBURI := PathToFileURI(f.tableB)

	c.notify("textDocument/didOpen", DidOpenTextDocumentParams{
		TextDocument: TextDocumentItem{URI: docAURI, LanguageID: "cal", Version: 1, Text: f.docSingle},
	})
	c.notify("textDocument/didOpen", DidOpenTextDocumentParams{
		TextDocument: TextDocumentItem{URI: docBURI, LanguageID: "cal", Version: 1, Text: f.docSingle},
	})
	waitPublishForVersion(t, c, docAURI, 1)
	waitPublishForVersion(t, c, docBURI, 1)
	if p := syncDiagnostics(t, c, 2, docBURI, 1); hasCode(p.Diagnostics, config.RuleRecordGetArgs) {
		t.Fatalf("unexpected CAL063 on docB before watcher events: %+v", p.Diagnostics)
	}

	writeTestFile(t, f.tableA, f.tableTwo)
	c.notify("workspace/didChangeWatchedFiles", DidChangeWatchedFilesParams{
		Changes: []FileEvent{
			{URI: PathToFileURI(f.tableA), Type: FileChangeTypeChanged},
			{URI: PathToFileURI(f.hiddenTableA), Type: FileChangeTypeChanged},
		},
	})
	waitPublishForVersionCode(t, c, docAURI, 1, config.RuleRecordGetArgs)

	docBDiags := syncDiagnostics(t, c, 10, docBURI, 1)
	if hasCode(docBDiags.Diagnostics, config.RuleRecordGetArgs) {
		t.Fatalf("repoA watcher event or hidden .cline dump leaked into repoB: %+v", docBDiags.Diagnostics)
	}
	if loc := requestDefinition(t, c, 11, docBURI, inlayPos(t, f.docSingle, "50070", 0)); CanonicalURI(loc.URI) != CanonicalURI(tableBURI) {
		t.Fatalf("definition = %q, want %q", loc.URI, tableBURI)
	}
	storeB := srv.workspaceStoreForPath(f.docB)
	if storeB == nil {
		t.Fatal("storeB nil")
	}
	entryB := storeB.Snapshot().Entry("Table", 50070)
	if entryB == nil || CanonicalURI(PathToFileURI(entryB.Path)) != CanonicalURI(tableBURI) {
		t.Fatalf("repoB store entry = %+v, want %s", entryB, f.tableB)
	}

	// The reverse direction: a disk change in repoB must not alter repoA's store.
	writeTestFile(t, f.tableB, f.tableTwo)
	c.notify("workspace/didChangeWatchedFiles", DidChangeWatchedFilesParams{
		Changes: []FileEvent{
			{URI: PathToFileURI(f.tableB), Type: FileChangeTypeChanged},
			{URI: PathToFileURI(f.hiddenTableA), Type: FileChangeTypeChanged},
		},
	})
	waitPublishForVersionCode(t, c, docBURI, 1, config.RuleRecordGetArgs)
	storeA := srv.workspaceStoreForPath(f.docA)
	if storeA == nil {
		t.Fatal("storeA nil")
	}
	entryA := storeA.Snapshot().Entry("Table", 50070)
	if entryA == nil || CanonicalURI(PathToFileURI(entryA.Path)) != CanonicalURI(PathToFileURI(f.tableA)) {
		t.Fatalf("repoA store entry changed by repoB watcher event: %+v", entryA)
	}
	if loc := requestDefinition(t, c, 20, docAURI, inlayPos(t, f.docSingle, "50070", 0)); CanonicalURI(loc.URI) != CanonicalURI(PathToFileURI(f.tableA)) {
		t.Fatalf("repoA definition = %q, want %q", loc.URI, f.tableA)
	}

	shutdownMultiRootServer(t, c, 900)
}

func TestDidChangeWorkspaceFoldersAddsAndRemovesProjects(t *testing.T) {
	base := t.TempDir()
	clnav := filepath.Join(base, "clnav")
	str := filepath.Join(base, "STR")
	clnavTable := filepath.Join(clnav, "ref", "t50070 - Holding Division.txt")
	strNavTable := filepath.Join(str, "Store", "NAV", "t50070 - Holding Division.txt")
	strDoc := filepath.Join(str, "Store", "TEST", "c50001 - Test Holding.txt")

	writeTestFile(t, clnavTable, holdingTableTwoFieldPK(50070, "Holding Division"))
	writeTestFile(t, filepath.Join(str, ".prereviewcal.json"), `{"symbolsDir":"Store"}`)
	writeTestFile(t, strNavTable, holdingTableOneFieldPK(50070, "Holding Division"))
	singleText := holdingConsumerSource(holdingSingleCall)
	writeTestFile(t, strDoc, singleText)

	c := startServer(t, func(s *Server) {
		s.SetDebounce(0)
		s.SetTier2Debounce(0)
	})
	initializeMultiRootServer(t, c, []string{"utf-16"}, "", []string{clnav})

	symbolURIs := func(id int) map[string]bool {
		t.Helper()
		got := queryWorkspaceSymbols(t, c, id, "t50070")
		out := make(map[string]bool, len(got))
		for _, sym := range got {
			out[CanonicalURI(sym.Location.URI)] = true
		}
		return out
	}
	initial := symbolURIs(2)
	if len(initial) != 1 || !initial[CanonicalURI(PathToFileURI(clnavTable))] {
		t.Fatalf("initial workspace symbols = %+v, want only clnav table", initial)
	}

	c.notify("workspace/didChangeWorkspaceFolders", DidChangeWorkspaceFoldersParams{
		Event: WorkspaceFoldersChangeEvent{
			Added: []WorkspaceFolder{{URI: PathToFileURI(str), Name: "STR"}},
		},
	})
	added := symbolURIs(3)
	if len(added) != 2 || !added[CanonicalURI(PathToFileURI(clnavTable))] || !added[CanonicalURI(PathToFileURI(strNavTable))] {
		t.Fatalf("workspace symbols after adding STR = %+v", added)
	}

	docURI := PathToFileURI(strDoc)
	tableURI := PathToFileURI(strNavTable)
	c.notify("textDocument/didOpen", DidOpenTextDocumentParams{
		TextDocument: TextDocumentItem{URI: docURI, LanguageID: "cal", Version: 1, Text: singleText},
	})
	waitPublishForVersion(t, c, docURI, 1)
	diags := syncDiagnostics(t, c, 4, docURI, 1)
	if hasCode(diags.Diagnostics, config.RuleRecordGetArgs) {
		t.Fatalf("unexpected CAL063 after adding STR: %+v", diags.Diagnostics)
	}
	assertSingleCodePrimaryKey(t, c, docURI, singleText, tableURI, 10)

	c.notify("workspace/didChangeWorkspaceFolders", DidChangeWorkspaceFoldersParams{
		Event: WorkspaceFoldersChangeEvent{
			Removed: []WorkspaceFolder{{URI: PathToFileURI(clnav), Name: "clnav"}},
		},
	})
	removed := symbolURIs(5)
	if len(removed) != 1 || !removed[CanonicalURI(PathToFileURI(strNavTable))] {
		t.Fatalf("workspace symbols after removing clnav = %+v, want only STR table", removed)
	}

	shutdownMultiRootServer(t, c, 900)
}

func TestExternalSymbolsDirRemainsAvailable(t *testing.T) {
	base := t.TempDir()
	project := filepath.Join(base, "project")
	external := filepath.Join(base, "external-symbols")
	localTable := filepath.Join(project, "t50990 - Local.txt")
	externalTable := filepath.Join(external, "t50991 - External.txt")
	docPath := filepath.Join(project, "c50992 - Consumer.txt")

	writeTestFile(t, filepath.Join(project, ".prereviewcal.json"), `{"symbolsDir":"../external-symbols"}`)
	writeTestFile(t, localTable, wsSymbolTableSource(50990, "Local"))
	writeTestFile(t, externalTable, wsSymbolTableSource(50991, "External"))
	docText := `OBJECT Codeunit 50992 Consumer
{
  CODE
  {
    PROCEDURE Run@1();
    VAR
      ExtL@1000 : Record 50991;
    BEGIN
      ExtL.GET();
    END;

    BEGIN
    END.
  }
}
`
	writeTestFile(t, docPath, docText)

	var srv *Server
	c := startServer(t, func(s *Server) {
		srv = s
		s.SetDebounce(0)
		s.SetTier2Debounce(0)
	})
	initializeMultiRootServer(t, c, []string{"utf-16"}, "", []string{project})

	for _, tt := range []struct {
		id       int
		query    string
		wantName string
		wantPath string
	}{
		{2, "Local", "Table 50990 Local", localTable},
		{3, "External", "Table 50991 External", externalTable},
	} {
		got := queryWorkspaceSymbols(t, c, tt.id, tt.query)
		if len(got) != 1 || got[0].Name != tt.wantName || CanonicalURI(got[0].Location.URI) != CanonicalURI(PathToFileURI(tt.wantPath)) {
			t.Fatalf("workspace/symbol(%q) = %+v, want %s at %s", tt.query, got, tt.wantName, tt.wantPath)
		}
	}

	st := srv.workspaceStoreForPath(docPath)
	if st == nil {
		t.Fatal("project store is nil")
	}
	snap := st.Snapshot()
	if entry := snap.Entry("Table", 50990); entry == nil || CanonicalURI(PathToFileURI(entry.Path)) != CanonicalURI(PathToFileURI(localTable)) {
		t.Fatalf("project table missing from store: %+v", entry)
	}
	if entry := snap.Entry("Table", 50991); entry == nil || CanonicalURI(PathToFileURI(entry.Path)) != CanonicalURI(PathToFileURI(externalTable)) {
		t.Fatalf("external table missing from store: %+v", entry)
	}

	docURI := PathToFileURI(docPath)
	c.notify("textDocument/didOpen", DidOpenTextDocumentParams{
		TextDocument: TextDocumentItem{URI: docURI, LanguageID: "cal", Version: 1, Text: docText},
	})
	waitPublishForVersion(t, c, docURI, 1)
	loc := requestDefinition(t, c, 10, docURI, inlayPos(t, docText, "50991", 0))
	if CanonicalURI(loc.URI) != CanonicalURI(PathToFileURI(externalTable)) {
		t.Fatalf("definition to external symbolsDir = %q, want %q", loc.URI, externalTable)
	}

	shutdownMultiRootServer(t, c, 900)
}

func TestResolveWorkspaceFoldersDeduplicatesAndFallsBack(t *testing.T) {
	rootA, err := filepath.Abs(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	rootB, err := filepath.Abs(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	params := InitializeParams{
		RootURI: PathToFileURI(filepath.Join(rootB, "ignored-root")),
		WorkspaceFolders: []WorkspaceFolder{
			{URI: PathToFileURI(rootA)},
			{URI: ""},
			{URI: PathToFileURI(rootA)},
			{URI: PathToFileURI(rootB)},
		},
	}
	got := resolveWorkspaceFolders(params)
	if len(got) != 2 || canonicalPathForTest(t, got[0]) != canonicalPathForTest(t, rootA) || canonicalPathForTest(t, got[1]) != canonicalPathForTest(t, rootB) {
		t.Fatalf("resolveWorkspaceFolders = %v, want [%s %s]", got, rootA, rootB)
	}
	fallback := resolveWorkspaceFolders(InitializeParams{RootURI: PathToFileURI(rootA)})
	if len(fallback) != 1 || canonicalPathForTest(t, fallback[0]) != canonicalPathForTest(t, rootA) {
		t.Fatalf("fallback resolveWorkspaceFolders = %v, want [%s]", fallback, rootA)
	}
	if empty := resolveWorkspaceFolders(InitializeParams{}); empty != nil {
		t.Fatalf("empty resolveWorkspaceFolders = %v, want nil", empty)
	}
}

func canonicalPathForTest(t *testing.T, p string) string {
	t.Helper()
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	p = filepath.Clean(p)
	if os.PathSeparator == '\\' {
		p = strings.ToLower(p)
	}
	return p
}
