package lsp

import (
	"context"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestIsConfigWatchPath(t *testing.T) {
	dir := t.TempDir()
	cases := []struct {
		name string
		want bool
	}{
		{".ripside.json", true},
		{".ripside.local.json", true},
		{".prereviewcal.json", true},
		{".prereviewcal.local.json", true},
		{"package.json", false},
		{"notes.json", false},
		{".vscode/settings.json", false},
		{".ripside.json.bak", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(dir, filepath.FromSlash(tc.name))
			if got := isConfigWatchPath(path); got != tc.want {
				t.Fatalf("isConfigWatchPath(%q) = %v, want %v", path, got, tc.want)
			}
		})
	}
}

func TestLegacyConfigNamesTriggerReload(t *testing.T) {
	root := t.TempDir()
	cfgPath := filepath.Join(root, ".prereviewcal.json")
	localPath := filepath.Join(root, ".prereviewcal.local.json")
	writeTestFile(t, cfgPath, `{}`)
	docPath := filepath.Join(root, "c50110 - Demo.txt")
	writeTestFile(t, docPath, incrementalDoc)
	uri := PathToFileURI(docPath)
	key := CanonicalURI(uri)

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
		TextDocument: TextDocumentItem{URI: uri, LanguageID: "cal", Version: 3, Text: incrementalDoc},
	})
	initial := requestCollecting(t, c, 2, "workspace/symbol", WorkspaceSymbolParams{Query: "no-such-symbol"})
	pInitial, ok := initial.latest[key]
	if !ok {
		t.Fatal("missing initial publish")
	}
	if !hasCode(pInitial.Diagnostics, "CAL012") {
		t.Fatalf("CAL012 expected with default config: %+v", pInitial.Diagnostics)
	}

	analyses.Store(0)
	writeTestFile(t, cfgPath, `{"rules":{"CAL012":{"enabled":false}}}`)
	notifyWatchedFile(t, c, cfgPath, FileChangeTypeChanged)
	afterProject := requestCollecting(t, c, 3, "workspace/symbol", WorkspaceSymbolParams{Query: "no-such-symbol"})
	if got := analyses.Load(); got != 1 {
		t.Fatalf("Tier-1 analyses after legacy project config change = %d, want 1", got)
	}
	pProject, ok := afterProject.latest[key]
	if !ok {
		t.Fatal("missing publish after legacy project config change")
	}
	if hasCode(pProject.Diagnostics, "CAL012") {
		t.Fatalf("CAL012 still present after legacy project config disabled it: %+v", pProject.Diagnostics)
	}

	analyses.Store(0)
	writeTestFile(t, localPath, `{"lsp":{"showFormatDiagnostics":true}}`)
	notifyWatchedFile(t, c, localPath, FileChangeTypeCreated)
	afterLocal := requestCollecting(t, c, 4, "workspace/symbol", WorkspaceSymbolParams{Query: "no-such-symbol"})
	if got := analyses.Load(); got != 1 {
		t.Fatalf("Tier-1 analyses after legacy local config create = %d, want 1", got)
	}
	loaded, err := srv.ResolveConfig(docPath)
	if err != nil {
		t.Fatalf("ResolveConfig: %v", err)
	}
	if !loaded.LSP.ShowFormatDiagnostics {
		t.Fatalf("legacy local config was not applied after reload: %+v", loaded.LSP)
	}
	pLocal, ok := afterLocal.latest[key]
	if !ok {
		t.Fatal("missing publish after legacy local config create")
	}
	if hasCode(pLocal.Diagnostics, "CAL012") {
		t.Fatalf("project rule disabled by legacy config must stay disabled: %+v", pLocal.Diagnostics)
	}

	c.shutdown(5)
	c.notify("exit", nil)
	if code := c.waitExit(); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
}
