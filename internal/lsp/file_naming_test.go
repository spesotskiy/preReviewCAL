package lsp

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"prereviewcal/internal/finsql"
)

func lspNavobjTableSource(id int, name string) string {
	return fmt.Sprintf("OBJECT Table %d %s\n{\n  FIELDS\n  {\n    { 1 ; ; No ; Code[20] }\n  }\n  KEYS\n  {\n    { ;No ;Clustered=Yes }\n  }\n  CODE\n  {\n    BEGIN\n    END.\n  }\n}\n", id, name)
}

func lspNavobjTableSourceWithField(id int, name, field string, length int) string {
	return fmt.Sprintf("OBJECT Table %d %s\n{\n  FIELDS\n  {\n    { 1 ; ; %s ; Code[%d] }\n  }\n  KEYS\n  {\n    { ;%s ;Clustered=Yes }\n  }\n  CODE\n  {\n    BEGIN\n    END.\n  }\n}\n", id, name, field, length, field)
}

func lspNavobjCodeunitSource(id, tableID int, field string) string {
	return fmt.Sprintf("OBJECT Codeunit %d Tier2 Consumer\n{\n  CODE\n  {\n    PROCEDURE AssignCode@1();\n    VAR\n      CustL@1000 : Record %d;\n    BEGIN\n      CustL.%s := '123456789012345';\n    END;\n\n    BEGIN\n    END.\n  }\n}\n", id, tableID, field)
}

func lspSymbolNames(symbols []SymbolInformation) []string {
	names := make([]string, len(symbols))
	for i, symbol := range symbols {
		names[i] = symbol.Name
	}
	sort.Strings(names)
	return names
}

func assertWorkspaceSymbolNames(t *testing.T, c *testClient, id int, query string, want ...string) []SymbolInformation {
	t.Helper()
	sort.Strings(want)
	symbols := queryWorkspaceSymbols(t, c, id, query)
	if got := lspSymbolNames(symbols); strings.Join(got, "\x00") != strings.Join(want, "\x00") {
		t.Fatalf("workspace/symbol(%q) names = %v, want %v (full=%+v)", query, got, want, symbols)
	}
	return symbols
}

func notifyWatchedFile(t *testing.T, c *testClient, path string, changeType int) {
	t.Helper()
	c.notify("workspace/didChangeWatchedFiles", DidChangeWatchedFilesParams{
		Changes: []FileEvent{{URI: PathToFileURI(path), Type: changeType}},
	})
}

func TestWorkspaceTemplateExtensionDiscoveryWatchAndConfigReload(t *testing.T) {
	root := t.TempDir()
	cfgPath := filepath.Join(root, ".prereviewcal.json")
	writeTestFile(t, cfgPath, `{"fileNaming":{"template":"{prefix}{id} - {name}.navobj"}}`)

	standardPath := filepath.Join(root, "t50990 - Navobj Table.navobj")
	upperPath := filepath.Join(root, "t50991 - Upper Table.NAVOBJ")
	nonstandardPath := filepath.Join(root, "nonstandard widget.navobj")
	legacyTxtPath := filepath.Join(root, "t50993 - Legacy Txt.txt")
	legacyCalPath := filepath.Join(root, "t50994 - Legacy Cal.cal")
	backupPath := filepath.Join(root, "t50995 - Backup.navobj.bak")
	writeTestFile(t, standardPath, lspNavobjTableSource(50990, "Navobj Table"))
	writeTestFile(t, upperPath, lspNavobjTableSource(50991, "Upper Table"))
	writeTestFile(t, nonstandardPath, lspNavobjTableSource(50992, "Header Widget"))
	writeTestFile(t, legacyTxtPath, lspNavobjTableSource(50993, "Legacy Txt"))
	writeTestFile(t, legacyCalPath, lspNavobjTableSource(50994, "Legacy Cal"))
	writeTestFile(t, backupPath, lspNavobjTableSource(50995, "Backup Table"))

	c := startServer(t, func(s *Server) {
		s.SetDebounce(0)
		s.SetTier2Debounce(0)
	})
	initializeServer(t, c, []string{"utf-8"}, root, nil)

	initialNames := []string{"Table 50990 Navobj Table", "Table 50991 Upper Table", "Table 50992 Header Widget"}
	all := assertWorkspaceSymbolNames(t, c, 10, "", initialNames...)
	byName := make(map[string]SymbolInformation, len(all))
	for _, sym := range all {
		byName[sym.Name] = sym
	}
	symbolPath, ok := FileURIToPath(byName["Table 50992 Header Widget"].Location.URI)
	if !ok || filepath.Clean(symbolPath) != filepath.Clean(nonstandardPath) {
		t.Fatalf("header-indexed symbol location = %q, want %s", byName["Table 50992 Header Widget"].Location.URI, nonstandardPath)
	}
	assertWorkspaceSymbolNames(t, c, 11, "t50990", "Table 50990 Navobj Table")
	assertWorkspaceSymbolNames(t, c, 12, "t50991", "Table 50991 Upper Table")
	assertWorkspaceSymbolNames(t, c, 13, "t50992", "Table 50992 Header Widget")
	for i, query := range []string{"t50993", "Legacy Txt", "t50994", "Legacy Cal", "t50995", "Backup Table"} {
		assertWorkspaceSymbolNames(t, c, 20+i, query)
	}

	// Watched-file notifications follow the current template extension:
	// .navobj changes apply, .txt/.cal changes are ignored.
	watchedPath := filepath.Join(root, "t50997 - Watched.navobj")
	writeTestFile(t, watchedPath, lspNavobjTableSource(50997, "Watched New"))
	notifyWatchedFile(t, c, watchedPath, FileChangeTypeCreated)
	assertWorkspaceSymbolNames(t, c, 30, "t50997", "Table 50997 Watched New")
	assertWorkspaceSymbolNames(t, c, 31, "", append(append([]string{}, initialNames...), "Table 50997 Watched New")...)

	writeTestFile(t, watchedPath, lspNavobjTableSource(50997, "Watched Renamed"))
	notifyWatchedFile(t, c, watchedPath, FileChangeTypeChanged)
	assertWorkspaceSymbolNames(t, c, 32, "Watched Renamed", "Table 50997 Watched Renamed")
	assertWorkspaceSymbolNames(t, c, 33, "Watched New")

	ignoredTxtPath := filepath.Join(root, "t50998 - Ignored.txt")
	writeTestFile(t, ignoredTxtPath, lspNavobjTableSource(50998, "Ignored Txt"))
	notifyWatchedFile(t, c, ignoredTxtPath, FileChangeTypeCreated)
	writeTestFile(t, ignoredTxtPath, lspNavobjTableSource(50998, "Ignored Txt Updated"))
	notifyWatchedFile(t, c, ignoredTxtPath, FileChangeTypeChanged)
	ignoredCalPath := filepath.Join(root, "t50999 - Ignored.cal")
	writeTestFile(t, ignoredCalPath, lspNavobjTableSource(50999, "Ignored Cal"))
	notifyWatchedFile(t, c, ignoredCalPath, FileChangeTypeCreated)
	assertWorkspaceSymbolNames(t, c, 34, "t50998")
	assertWorkspaceSymbolNames(t, c, 35, "Ignored Txt Updated")
	assertWorkspaceSymbolNames(t, c, 36, "t50999")
	assertWorkspaceSymbolNames(t, c, 37, "", append(append([]string{}, initialNames...), "Table 50997 Watched Renamed")...)

	if err := os.Remove(watchedPath); err != nil {
		t.Fatal(err)
	}
	notifyWatchedFile(t, c, watchedPath, FileChangeTypeDeleted)
	assertWorkspaceSymbolNames(t, c, 38, "Watched Renamed")
	assertWorkspaceSymbolNames(t, c, 39, "", initialNames...)

	// Deleting an ignored .txt path must not disturb the workspace snapshot.
	if err := os.Remove(ignoredTxtPath); err != nil {
		t.Fatal(err)
	}
	notifyWatchedFile(t, c, ignoredTxtPath, FileChangeTypeDeleted)
	assertWorkspaceSymbolNames(t, c, 40, "", initialNames...)

	// Change the configured template to .txt: the cached .navobj inventory
	// must not leak into the reloaded workspace, only the .txt object appears.
	writeTestFile(t, cfgPath, `{"fileNaming":{"template":"{prefix}{id} - {name}.txt"}}`)
	notifyWatchedFile(t, c, cfgPath, FileChangeTypeChanged)
	assertWorkspaceSymbolNames(t, c, 41, "", "Table 50993 Legacy Txt")
	assertWorkspaceSymbolNames(t, c, 42, "t50993", "Table 50993 Legacy Txt")
	for i, query := range []string{"t50990", "t50991", "t50992", "Watched Renamed"} {
		assertWorkspaceSymbolNames(t, c, 50+i, query)
	}

	// New watched events before another config change obey .txt only.
	watchedTxtPath := filepath.Join(root, "t51001 - Watched Txt.txt")
	writeTestFile(t, watchedTxtPath, lspNavobjTableSource(51001, "Watched Txt"))
	notifyWatchedFile(t, c, watchedTxtPath, FileChangeTypeCreated)
	newNavobjPath := filepath.Join(root, "t51002 - Ignored New.navobj")
	writeTestFile(t, newNavobjPath, lspNavobjTableSource(51002, "Ignored New Navobj"))
	notifyWatchedFile(t, c, newNavobjPath, FileChangeTypeCreated)
	assertWorkspaceSymbolNames(t, c, 60, "", "Table 50993 Legacy Txt", "Table 51001 Watched Txt")
	assertWorkspaceSymbolNames(t, c, 61, "t51002")

	// Switching back to .navobj reintroduces only .navobj files, proving stale
	// .txt cache entries do not survive the config change either.
	writeTestFile(t, cfgPath, `{"fileNaming":{"template":"{prefix}{id} - {name}.navobj"}}`)
	notifyWatchedFile(t, c, cfgPath, FileChangeTypeChanged)
	backNames := append(append([]string{}, initialNames...), "Table 51002 Ignored New Navobj")
	assertWorkspaceSymbolNames(t, c, 62, "", backNames...)
	for i, query := range []string{"t50993", "t51001"} {
		assertWorkspaceSymbolNames(t, c, 70+i, query)
	}

	c.shutdown(80)
	c.notify("exit", nil)
	if code := c.waitExit(); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
}

func TestTemplateWorkspaceExplicitOverlaysAcrossExtensions(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, ".prereviewcal.json"), `{"fileNaming":{"template":"{prefix}{id} - {name}.navobj"}}`)
	tablePath := filepath.Join(root, "t50990 - Tier2 Table.navobj")
	writeTestFile(t, tablePath, lspNavobjTableSourceWithField(50990, "Tier2 Customer", "MyCode", 20))

	// The consumer is an explicit editor buffer with a non-template extension;
	// it is still registered as an overlay and can use the disk schema.
	cuPath := filepath.Join(root, "c50991 - Tier2 Consumer.txt")
	cuText := lspNavobjCodeunitSource(50991, 50990, "MyCode")
	tableBufferPath := filepath.Join(root, "t50990 - Tier2 Table.txt")
	table10 := lspNavobjTableSourceWithField(50990, "Tier2 Customer", "MyCode", 10)

	c := startServer(t, func(s *Server) {
		s.SetDebounce(0)
		s.SetTier2Debounce(0)
	})
	initializeServer(t, c, []string{"utf-8"}, root, nil)
	cuURI := PathToFileURI(cuPath)
	tableBufferURI := PathToFileURI(tableBufferPath)

	c.notify("textDocument/didOpen", DidOpenTextDocumentParams{
		TextDocument: TextDocumentItem{URI: cuURI, LanguageID: "cal", Version: 1, Text: cuText},
	})
	if p := waitPublishForURI(t, c, cuURI); hasCode(p.Diagnostics, "CAL059") {
		t.Fatalf("unexpected CAL059 against Code[20] .navobj table: %+v", p.Diagnostics)
	}

	// Opening a non-template-named table buffer must still override the disk
	// table and trigger CAL059 in the dependent codeunit.
	c.notify("textDocument/didOpen", DidOpenTextDocumentParams{
		TextDocument: TextDocumentItem{URI: tableBufferURI, LanguageID: "cal", Version: 1, Text: table10},
	})
	foundCAL059 := false
	for i := 0; i < 16; i++ {
		p := recvPublish(t, c)
		if CanonicalURI(p.URI) != CanonicalURI(cuURI) {
			continue
		}
		if hasCode(p.Diagnostics, "CAL059") {
			foundCAL059 = true
			break
		}
	}
	if !foundCAL059 {
		t.Fatal("expected CAL059 after overriding .navobj table with an explicit .txt buffer")
	}

	// Closing the explicit table buffer falls back to the .navobj disk file.
	c.notify("textDocument/didClose", DidCloseTextDocumentParams{
		TextDocument: TextDocumentIdentifier{URI: tableBufferURI},
	})
	cleared := false
	for i := 0; i < 16; i++ {
		p := recvPublish(t, c)
		if CanonicalURI(p.URI) != CanonicalURI(cuURI) {
			continue
		}
		if !hasCode(p.Diagnostics, "CAL059") {
			cleared = true
			break
		}
	}
	if !cleared {
		t.Fatal("expected CAL059 to clear after closing explicit table buffer")
	}

	c.shutdown(90)
	c.notify("exit", nil)
	if code := c.waitExit(); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
}

func TestWatchedServiceJSONStillHandledWithCustomTemplate(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, ".prereviewcal.json"), `{"fileNaming":{"template":"{prefix}{id} - {name}.navobj"}}`)
	workFile := filepath.Join(root, "Codeunit50100.txt")
	writeTestFile(t, workFile, finsqlTestObject)

	c := startServer(t, func(s *Server) {
		s.SetDebounce(0)
		s.SetTier2Debounce(time.Hour)
	})
	initializeServer(t, c, []string{"utf-8"}, root, nil)
	workURI := PathToFileURI(workFile)
	c.notify("textDocument/didOpen", DidOpenTextDocumentParams{
		TextDocument: TextDocumentItem{URI: workURI, LanguageID: "cal", Version: 1, Text: finsqlTestObject},
	})
	waitPublishForURI(t, c, workURI)

	compileDir := filepath.Join(root, ".prereviewcal", "compile")
	resultPath, err := finsql.WriteResult(compileDir, finsql.Result{
		ObjectType:    "Codeunit",
		ObjectID:      50100,
		FilePath:      workFile,
		OK:            false,
		CommandResult: "The command failed.",
		Diagnostics: []finsql.Diagnostic{{
			Message:  "Undefined variable 'ItemNo'",
			Severity: "error",
			Line:     24,
			Start:    -1,
			End:      -1,
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	notifyWatchedFile(t, c, resultPath, FileChangeTypeChanged)

	found := false
	for i := 0; i < 16; i++ {
		p := recvPublish(t, c)
		if CanonicalURI(p.URI) != CanonicalURI(workURI) {
			continue
		}
		for _, d := range p.Diagnostics {
			if d.Source == "finsql" && strings.Contains(d.Message, "Undefined variable") {
				found = true
			}
		}
		if found {
			break
		}
	}
	if !found {
		t.Fatal("service JSON result was not handled through workspace/didChangeWatchedFiles")
	}

	c.shutdown(91)
	c.notify("exit", nil)
	if code := c.waitExit(); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
}

func TestJSONTemplateWatchRecognizesSourceNamesLikeCompileResults(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, ".prereviewcal.json"), `{"fileNaming":{"template":"{type}{id}.json"}}`)
	c := startServer(t, nil)
	initializeServer(t, c, []string{"utf-8"}, root, nil)
	path := filepath.Join(root, "Table18.json")
	writeTestFile(t, path, lspNavobjTableSource(18, "Customer"))
	notifyWatchedFile(t, c, path, FileChangeTypeCreated)
	assertWorkspaceSymbolNames(t, c, 2, "", "Table 18 Customer")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	notifyWatchedFile(t, c, path, FileChangeTypeDeleted)
	assertWorkspaceSymbolNames(t, c, 3, "")
	c.shutdown(4)
	c.notify("exit", nil)
	if code := c.waitExit(); code != 0 {
		t.Fatalf("exit code = %d", code)
	}
}
