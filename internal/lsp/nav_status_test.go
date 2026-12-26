package lsp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"prereviewcal/internal/config"
	"prereviewcal/internal/finsql"
	"prereviewcal/internal/navlock"
)

const navTestCU12 = `OBJECT Codeunit 12 Gen. Jnl.-Post Line
{
  OBJECT-PROPERTIES
  {
    Date=01.01.25;
    Time=10:00:00;
    Modified=Yes;
    Version List=NAVW110.00;
  }
  PROPERTIES
  {
    OnRun=BEGIN
    END;
  }
  CODE
  {
    BEGIN
    END.
  }
}
`

const navTestCU13 = `OBJECT Codeunit 13 Gen. Jnl.-Post Batch
{
  OBJECT-PROPERTIES
  {
    Date=02.01.25;
    Time=11:00:00;
    Modified=No;
    Version List=NAVW110.00;
  }
  PROPERTIES
  {
    OnRun=BEGIN
      MESSAGE('Hello');
    END;
  }
  CODE
  {
    BEGIN
    END.
  }
}
`

const navTestCU13Modified = `OBJECT Codeunit 13 Gen. Jnl.-Post Batch
{
  OBJECT-PROPERTIES
  {
    Date=02.01.25;
    Time=11:00:00;
    Modified=No;
    Version List=NAVW110.00;
  }
  PROPERTIES
  {
    OnRun=BEGIN
      MESSAGE('Changed');
    END;
  }
  CODE
  {
    BEGIN
    END.
  }
}
`

const navTestCU99 = `OBJECT Codeunit 99 Missing Object
{
  OBJECT-PROPERTIES
  {
    Date=03.01.25;
    Time=12:00:00;
    Modified=No;
    Version List=;
  }
  PROPERTIES
  {
  }
  CODE
  {
    BEGIN
    END.
  }
}
`

func configuredTestFinsql() config.FinsqlConfig {
	fin := config.DefaultFinsql()
	fin.ServerName = "nav-sql.local"
	fin.Database = "NAV2017_TEST"
	fin.NTAuthentication = boolPtr(true)
	return fin
}

func boolPtr(v bool) *bool { return &v }

func isolateNavLockDataDir(t *testing.T) {
	t.Helper()
	if os.Getenv("PREREVIEWCAL_NAV_DATA_DIR") == "" {
		t.Setenv("PREREVIEWCAL_NAV_DATA_DIR", t.TempDir())
	}
}

func startNavTestServer(t *testing.T, root string, fin config.FinsqlConfig, configure func(*Server)) (*testClient, *Server) {
	t.Helper()
	isolateNavLockDataDir(t)
	var srv *Server
	c := startServer(t, func(s *Server) {
		srv = s
		configureFinsqlTestServer(s, root, fin)
		if configure != nil {
			configure(s)
		}
	})
	return c, srv
}

func initNavTestClient(t *testing.T, c *testClient, root string, refreshSupport bool) InitializeResult {
	t.Helper()
	c.request(1, "initialize", map[string]any{
		"rootUri": PathToFileURI(root),
		"capabilities": map[string]any{
			"workspace": map[string]any{
				"codeLens": map[string]any{
					"refreshSupport": refreshSupport,
				},
			},
		},
	})
	resp := c.recv()
	if resp.Error != nil {
		t.Fatalf("initialize error: %+v", resp.Error)
	}
	var res InitializeResult
	if err := json.Unmarshal(resp.Result, &res); err != nil {
		t.Fatalf("unmarshal initialize result: %v", err)
	}
	c.notify("initialized", map[string]any{})
	return res
}

func shutdownNavTestClient(t *testing.T, c *testClient) {
	t.Helper()
	c.request(9999, "shutdown", nil)
	for {
		m := c.recv()
		if string(m.ID) == "9999" {
			break
		}
	}
	c.notify("exit", nil)
	if code := c.waitExit(); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func waitForNavStatus(t *testing.T, c *testClient, match func(NavObjectStatusNotification) bool) (NavObjectStatusNotification, []clientMessage) {
	t.Helper()
	var seen []clientMessage
	for {
		m := c.recv()
		if m.Method == NotificationNavObjectStatus {
			var n NavObjectStatusNotification
			if err := json.Unmarshal(m.Params, &n); err != nil {
				t.Fatalf("unmarshal navObjectStatus: %v", err)
			}
			if match(n) {
				return n, seen
			}
		}
		seen = append(seen, m)
	}
}

func sendDidOpen(t *testing.T, c *testClient, uri, text string) {
	t.Helper()
	c.notify("textDocument/didOpen", DidOpenTextDocumentParams{
		TextDocument: TextDocumentItem{
			URI:        uri,
			LanguageID: "cal",
			Version:    1,
			Text:       text,
		},
	})
}

func sendDidChangeFull(t *testing.T, c *testClient, uri string, version int, text string) {
	t.Helper()
	c.notify("textDocument/didChange", DidChangeTextDocumentParams{
		TextDocument: VersionedTextDocumentIdentifier{URI: uri, Version: version},
		ContentChanges: []TextDocumentContentChangeEvent{{
			Text: text,
		}},
	})
}

func sendExecuteCommand(t *testing.T, c *testClient, id int, command string, args ...any) ([]clientMessage, *ResponseError) {
	t.Helper()
	c.request(id, "workspace/executeCommand", map[string]any{
		"command":   command,
		"arguments": args,
	})
	wantID := string(mustJSON(t, id))
	var side []clientMessage
	for {
		m := c.recv()
		if string(m.ID) == wantID {
			return side, m.Error
		}
		side = append(side, m)
	}
}

func waitForResponse(t *testing.T, c *testClient, id int) (clientMessage, []clientMessage) {
	t.Helper()
	wantID := string(mustJSON(t, id))
	var side []clientMessage
	for {
		m := c.recv()
		if string(m.ID) == wantID {
			return m, side
		}
		side = append(side, m)
	}
}

func assertNoCodeLensRefresh(t *testing.T, msgs []clientMessage) {
	t.Helper()
	for _, m := range msgs {
		if m.Method == codeLensRefreshMethod {
			t.Fatalf("unexpected %s: %+v", codeLensRefreshMethod, m)
		}
	}
}

func TestNavStatusCompiledUncompiledLockedNotInDB(t *testing.T) {
	root := t.TempDir()
	cu12URI := PathToFileURI(filepath.Join(root, "Codeunit12.txt"))
	cu13URI := PathToFileURI(filepath.Join(root, "Codeunit13.txt"))
	cu99URI := PathToFileURI(filepath.Join(root, "Codeunit99.txt"))

	c, srv := startNavTestServer(t, root, configuredTestFinsql(), func(s *Server) {
		s.navStatus.SetQueryFunc(func(ctx context.Context, cfg config.FinsqlConfig) (map[finsql.ObjectKey]finsql.ObjectStatus, error) {
			return map[finsql.ObjectKey]finsql.ObjectStatus{
				{Type: "Codeunit", ID: 12}: {
					Type:        "Codeunit",
					ID:          12,
					Name:        "Gen. Jnl.-Post Line",
					Compiled:    false,
					Modified:    true,
					Locked:      true,
					LockedBy:    `DOMAIN\dev`,
					VersionList: "NAVW110.00",
					Date:        "2025-01-01",
					Time:        "10:00:00",
					RowVersion:  "0000000000000012",
				},
				{Type: "Codeunit", ID: 13}: {
					Type:        "Codeunit",
					ID:          13,
					Name:        "Gen. Jnl.-Post Batch",
					Compiled:    true,
					Modified:    false,
					VersionList: "NAVW110.00",
					RowVersion:  "0000000000000013",
				},
			}, nil
		})
		s.navStatus.SetExportFunc(func(ctx context.Context, cfg config.FinsqlConfig, lang, baseDir, objType string, objID int) (string, error) {
			if objID == 13 {
				return navTestCU13, nil
			}
			return navTestCU12, nil
		})
	})
	initNavTestClient(t, c, root, true)

	// Codeunit 12: uncompiled + modified + locked by DOMAIN\dev.
	sendDidOpen(t, c, cu12URI, navTestCU12)
	c.notify(NotificationNavFocus, NavFocusParams{URI: cu12URI})
	n12, _ := waitForNavStatus(t, c, func(n NavObjectStatusNotification) bool {
		return CanonicalURI(n.URI) == CanonicalURI(cu12URI) && n.SyncState == "match"
	})
	if n12.State != "uncompiled" || n12.Compiled == nil || *n12.Compiled {
		t.Fatalf("CU12 notification = %+v, want uncompiled/false", n12)
	}
	if n12.Modified == nil || !*n12.Modified || n12.Locked == nil || !*n12.Locked || n12.LockedBy != `DOMAIN\dev` {
		t.Fatalf("CU12 metadata mismatch: %+v", n12)
	}

	// Codeunit 13: compiled + match.
	sendDidOpen(t, c, cu13URI, navTestCU13)
	c.notify(NotificationNavFocus, NavFocusParams{URI: cu13URI})
	n13, _ := waitForNavStatus(t, c, func(n NavObjectStatusNotification) bool {
		return CanonicalURI(n.URI) == CanonicalURI(cu13URI) && n.SyncState == "match"
	})
	if n13.State != "ok" || n13.Compiled == nil || !*n13.Compiled {
		t.Fatalf("CU13 notification = %+v, want ok/true", n13)
	}

	// Codeunit 99: absent in DB map.
	sendDidOpen(t, c, cu99URI, navTestCU99)
	n99, _ := waitForNavStatus(t, c, func(n NavObjectStatusNotification) bool {
		return CanonicalURI(n.URI) == CanonicalURI(cu99URI) && n.State == "not_in_db"
	})
	if n99.State != "not_in_db" {
		t.Fatalf("CU99 notification = %+v, want not_in_db", n99)
	}

	srv.navStatus.WaitIdle()
	shutdownNavTestClient(t, c)
}

func TestNavStatusRowVersionCacheLazyExportAndPersistence(t *testing.T) {
	root := t.TempDir()
	cu13URI := PathToFileURI(filepath.Join(root, "Codeunit13.txt"))

	var (
		mu         sync.Mutex
		rowVersion = "0001"
		exportCnt  atomic.Int32
	)
	queryFn := func(ctx context.Context, cfg config.FinsqlConfig) (map[finsql.ObjectKey]finsql.ObjectStatus, error) {
		mu.Lock()
		rv := rowVersion
		mu.Unlock()
		return map[finsql.ObjectKey]finsql.ObjectStatus{
			{Type: "Codeunit", ID: 13}: {
				Type:       "Codeunit",
				ID:         13,
				Compiled:   true,
				RowVersion: rv,
			},
		}, nil
	}
	exportFn := func(ctx context.Context, cfg config.FinsqlConfig, lang, baseDir, objType string, objID int) (string, error) {
		exportCnt.Add(1)
		return navTestCU13, nil
	}

	c, srv := startNavTestServer(t, root, configuredTestFinsql(), func(s *Server) {
		s.navStatus.SetQueryFunc(queryFn)
		s.navStatus.SetExportFunc(exportFn)
	})
	initNavTestClient(t, c, root, true)

	// Open and focus: first export runs once, transitions checking -> match.
	sendDidOpen(t, c, cu13URI, navTestCU13)
	c.notify(NotificationNavFocus, NavFocusParams{URI: cu13URI})

	var sawChecking, sawMatch bool
	for !(sawChecking && sawMatch) {
		n, _ := waitForNavStatus(t, c, func(n NavObjectStatusNotification) bool {
			return CanonicalURI(n.URI) == CanonicalURI(cu13URI) && (n.SyncState == "checking" || n.SyncState == "match")
		})
		if n.SyncState == "checking" {
			sawChecking = true
		}
		if n.SyncState == "match" {
			sawMatch = true
		}
	}
	srv.navStatus.WaitIdle()
	if got := exportCnt.Load(); got != 1 {
		t.Fatalf("export count after initial focus = %d, want 1", got)
	}

	// Edit buffer: must flip immediately to diff without calling exportFn.
	sendDidChangeFull(t, c, cu13URI, 2, navTestCU13Modified)
	nDiff, _ := waitForNavStatus(t, c, func(n NavObjectStatusNotification) bool {
		return CanonicalURI(n.URI) == CanonicalURI(cu13URI) && n.SyncState == "diff"
	})
	if nDiff.State != "ok" || nDiff.SyncState != "diff" {
		t.Fatalf("after edit notification = %+v", nDiff)
	}
	if got := exportCnt.Load(); got != 1 {
		t.Fatalf("export count after didChange = %d, want 1", got)
	}

	// Revert buffer: must flip immediately back to match without calling exportFn.
	sendDidChangeFull(t, c, cu13URI, 3, navTestCU13)
	waitForNavStatus(t, c, func(n NavObjectStatusNotification) bool {
		return CanonicalURI(n.URI) == CanonicalURI(cu13URI) && n.SyncState == "match"
	})
	if got := exportCnt.Load(); got != 1 {
		t.Fatalf("export count after revert = %d, want 1", got)
	}

	// Bump rowVersion in DB mock and invoke forced refresh: exactly 1 new export.
	mu.Lock()
	rowVersion = "0002"
	mu.Unlock()
	if _, err := sendExecuteCommand(t, c, 3, CommandNavRefreshStatus, cu13URI); err != nil {
		t.Fatalf("refreshStatus error: %+v", err)
	}
	srv.navStatus.WaitIdle()
	if got := exportCnt.Load(); got != 2 {
		t.Fatalf("export count after rowVersion bump = %d, want 2", got)
	}

	cacheFile := filepath.Join(root, ".prereviewcal", "nav-status-cache.json")
	if _, err := os.Stat(cacheFile); err != nil {
		t.Fatalf("expected persisted cache file %s: %v", cacheFile, err)
	}
	shutdownNavTestClient(t, c)

	// Second controller with the same baseDir and RowVersion="0002" gets match with 0 exports.
	var secondExports atomic.Int32
	c2, srv2 := startNavTestServer(t, root, configuredTestFinsql(), func(s *Server) {
		s.navStatus.SetQueryFunc(queryFn)
		s.navStatus.SetExportFunc(func(ctx context.Context, cfg config.FinsqlConfig, lang, baseDir, objType string, objID int) (string, error) {
			secondExports.Add(1)
			return navTestCU13, nil
		})
	})
	initNavTestClient(t, c2, root, false)
	sendDidOpen(t, c2, cu13URI, navTestCU13)
	c2.notify(NotificationNavFocus, NavFocusParams{URI: cu13URI})
	nPersisted, _ := waitForNavStatus(t, c2, func(n NavObjectStatusNotification) bool {
		return CanonicalURI(n.URI) == CanonicalURI(cu13URI) && n.SyncState == "match"
	})
	srv2.navStatus.WaitIdle()
	if nPersisted.State != "ok" || nPersisted.SyncState != "match" {
		t.Fatalf("persisted controller notification = %+v", nPersisted)
	}
	if got := secondExports.Load(); got != 0 {
		t.Fatalf("second controller export count = %d, want 0", got)
	}
	shutdownNavTestClient(t, c2)
}

func TestNavStatusTTLOfflineBackoffAndForcedRefresh(t *testing.T) {
	root := t.TempDir()
	cu13URI := PathToFileURI(filepath.Join(root, "Codeunit13.txt"))

	var (
		mu        sync.Mutex
		now       = time.Date(2025, 1, 1, 12, 0, 0, 0, time.UTC)
		shouldErr bool
		queryCnt  atomic.Int32
	)
	clock := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		mu.Lock()
		now = now.Add(d)
		mu.Unlock()
	}

	c, srv := startNavTestServer(t, root, configuredTestFinsql(), func(s *Server) {
		s.navStatus.SetClock(clock)
		s.navStatus.SetTTL(15 * time.Second)
		s.navStatus.SetOfflineBackoff(60 * time.Second)
		s.navStatus.SetQueryFunc(func(ctx context.Context, cfg config.FinsqlConfig) (map[finsql.ObjectKey]finsql.ObjectStatus, error) {
			queryCnt.Add(1)
			mu.Lock()
			fail := shouldErr
			mu.Unlock()
			if fail {
				return nil, errors.New("sql timeout")
			}
			return map[finsql.ObjectKey]finsql.ObjectStatus{
				{Type: "Codeunit", ID: 13}: {
					Type:       "Codeunit",
					ID:         13,
					Compiled:   true,
					RowVersion: "0001",
				},
			}, nil
		})
		s.navStatus.SetExportFunc(func(ctx context.Context, cfg config.FinsqlConfig, lang, baseDir, objType string, objID int) (string, error) {
			return navTestCU13, nil
		})
	})
	initNavTestClient(t, c, root, false)

	// First open triggers SQL #1.
	sendDidOpen(t, c, cu13URI, navTestCU13)
	waitForNavStatus(t, c, func(n NavObjectStatusNotification) bool {
		return n.State == "ok"
	})
	srv.navStatus.WaitIdle()
	if got := queryCnt.Load(); got != 1 {
		t.Fatalf("query count after open = %d, want 1", got)
	}

	// Repeated focus within TTL must reuse cache.
	advance(5 * time.Second)
	c.notify(NotificationNavFocus, NavFocusParams{URI: cu13URI})
	waitForNavStatus(t, c, func(n NavObjectStatusNotification) bool {
		return n.State == "ok"
	})
	srv.navStatus.WaitIdle()
	if got := queryCnt.Load(); got != 1 {
		t.Fatalf("query count within TTL = %d, want 1", got)
	}

	// Advance past TTL and simulate SQL error -> offline backoff.
	advance(20 * time.Second)
	mu.Lock()
	shouldErr = true
	mu.Unlock()
	c.notify(NotificationNavFocus, NavFocusParams{URI: cu13URI})
	nOff, _ := waitForNavStatus(t, c, func(n NavObjectStatusNotification) bool {
		return n.State == "offline"
	})
	srv.navStatus.WaitIdle()
	if !strings.Contains(nOff.Error, "sql timeout") {
		t.Fatalf("offline error = %q, want sql timeout", nOff.Error)
	}
	if got := queryCnt.Load(); got != 2 {
		t.Fatalf("query count after TTL expiry = %d, want 2", got)
	}

	// Repeated focus inside offline backoff must NOT hit SQL again.
	advance(30 * time.Second)
	c.notify(NotificationNavFocus, NavFocusParams{URI: cu13URI})
	waitForNavStatus(t, c, func(n NavObjectStatusNotification) bool {
		return n.State == "offline"
	})
	srv.navStatus.WaitIdle()
	if got := queryCnt.Load(); got != 2 {
		t.Fatalf("query count inside backoff = %d, want 2", got)
	}

	// Forced refresh pierces backoff and recovers to ok.
	mu.Lock()
	shouldErr = false
	mu.Unlock()
	if _, err := sendExecuteCommand(t, c, 2, CommandNavRefreshStatus, cu13URI); err != nil {
		t.Fatalf("refreshStatus error: %+v", err)
	}
	srv.navStatus.WaitIdle()
	if got := queryCnt.Load(); got != 3 {
		t.Fatalf("query count after forced refresh = %d, want 3", got)
	}
	status, ok := srv.navStatus.CachedStatus(cu13URI)
	if !ok || status.State != "ok" {
		t.Fatalf("status after forced recovery = (%+v, %v), want ok", status, ok)
	}
	shutdownNavTestClient(t, c)
}

func TestNavStatusCodeLensRemoved(t *testing.T) {
	root := t.TempDir()
	cu13URI := PathToFileURI(filepath.Join(root, "Codeunit13.txt"))
	c, srv := startNavTestServer(t, root, configuredTestFinsql(), func(s *Server) {
		s.navStatus.SetQueryFunc(func(ctx context.Context, cfg config.FinsqlConfig) (map[finsql.ObjectKey]finsql.ObjectStatus, error) {
			return map[finsql.ObjectKey]finsql.ObjectStatus{
				{Type: "Codeunit", ID: 13}: {Type: "Codeunit", ID: 13, Compiled: true, RowVersion: "0001"},
			}, nil
		})
		s.navStatus.SetExportFunc(func(ctx context.Context, cfg config.FinsqlConfig, lang, baseDir, objType string, objID int) (string, error) {
			return navTestCU13, nil
		})
	})

	// The client declares workspace.codeLens.refreshSupport so the test proves
	// the server ignores it and never advertises or refreshes CodeLens.
	c.request(1, "initialize", map[string]any{
		"rootUri": PathToFileURI(root),
		"capabilities": map[string]any{
			"workspace": map[string]any{
				"codeLens": map[string]any{"refreshSupport": true},
			},
		},
	})
	initResp := c.recv()
	if initResp.Error != nil {
		t.Fatalf("initialize error: %+v", initResp.Error)
	}
	if strings.Contains(string(initResp.Result), "codeLensProvider") {
		t.Fatalf("initialize result advertises codeLensProvider: %s", initResp.Result)
	}
	var initRaw struct {
		Capabilities struct {
			CodeLensProvider json.RawMessage `json:"codeLensProvider"`
		} `json:"capabilities"`
	}
	if err := json.Unmarshal(initResp.Result, &initRaw); err != nil {
		t.Fatalf("unmarshal initialize result: %v", err)
	}
	if len(initRaw.Capabilities.CodeLensProvider) != 0 {
		t.Fatalf("capabilities.codeLensProvider = %s, want nil", initRaw.Capabilities.CodeLensProvider)
	}
	c.notify("initialized", map[string]any{})

	var all []clientMessage
	sendDidOpen(t, c, cu13URI, navTestCU13)
	c.notify(NotificationNavFocus, NavFocusParams{URI: cu13URI})
	_, seen := waitForNavStatus(t, c, func(n NavObjectStatusNotification) bool {
		return CanonicalURI(n.URI) == CanonicalURI(cu13URI) && n.State == "ok" && n.SyncState == "match"
	})
	all = append(all, seen...)
	srv.navStatus.WaitIdle()

	// textDocument/codeLens is no longer registered.
	c.request(2, "textDocument/codeLens", map[string]any{
		"textDocument": map[string]any{"uri": cu13URI},
	})
	codeLensResp, codeLensSide := waitForResponse(t, c, 2)
	all = append(all, codeLensSide...)
	if codeLensResp.Error == nil || codeLensResp.Error.Code != CodeMethodNotFound {
		t.Fatalf("textDocument/codeLens error = %+v, want MethodNotFound (%d)", codeLensResp.Error, CodeMethodNotFound)
	}

	// Status updates, forced refresh and config reload must stay silent about CodeLens.
	side, errResp := sendExecuteCommand(t, c, 3, CommandNavRefreshStatus, cu13URI)
	all = append(all, side...)
	if errResp != nil {
		t.Fatalf("refreshStatus error: %+v", errResp)
	}
	srv.navStatus.WaitIdle()

	srv.navStatus.ResetAndRefresh(srv.Documents().snapshots())
	srv.navStatus.WaitIdle()

	sendDidChangeFull(t, c, cu13URI, 2, navTestCU13Modified)
	c.request(9999, "shutdown", nil)
	for {
		m := c.recv()
		if string(m.ID) == "9999" {
			break
		}
		all = append(all, m)
	}
	c.notify("exit", nil)
	if code := c.waitExit(); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	assertNoCodeLensRefresh(t, all)
}

func TestNavStatusNegativeCases(t *testing.T) {
	t.Run("unconfigured_finsql", func(t *testing.T) {
		root := t.TempDir()
		cu13URI := PathToFileURI(filepath.Join(root, "Codeunit13.txt"))
		var queryCnt, exportCnt atomic.Int32
		c, srv := startNavTestServer(t, root, config.DefaultFinsql(), func(s *Server) {
			s.navStatus.SetQueryFunc(func(ctx context.Context, cfg config.FinsqlConfig) (map[finsql.ObjectKey]finsql.ObjectStatus, error) {
				queryCnt.Add(1)
				return nil, nil
			})
			s.navStatus.SetExportFunc(func(ctx context.Context, cfg config.FinsqlConfig, lang, baseDir, objType string, objID int) (string, error) {
				exportCnt.Add(1)
				return "", nil
			})
		})
		initNavTestClient(t, c, root, true)
		sendDidOpen(t, c, cu13URI, navTestCU13)
		c.notify(NotificationNavFocus, NavFocusParams{URI: cu13URI})
		srv.navStatus.WaitIdle()
		if _, ok := srv.navStatus.CachedStatus(cu13URI); ok {
			t.Fatal("unexpected cached status for unconfigured finsql")
		}
		if queryCnt.Load() != 0 || exportCnt.Load() != 0 {
			t.Fatalf("counts = (query=%d, export=%d), want (0, 0)", queryCnt.Load(), exportCnt.Load())
		}
		shutdownNavTestClient(t, c)
	})

	t.Run("non_nav_text_file", func(t *testing.T) {
		root := t.TempDir()
		txtURI := PathToFileURI(filepath.Join(root, "notes.txt"))
		var queryCnt, exportCnt atomic.Int32
		c, srv := startNavTestServer(t, root, configuredTestFinsql(), func(s *Server) {
			s.navStatus.SetQueryFunc(func(ctx context.Context, cfg config.FinsqlConfig) (map[finsql.ObjectKey]finsql.ObjectStatus, error) {
				queryCnt.Add(1)
				return nil, nil
			})
			s.navStatus.SetExportFunc(func(ctx context.Context, cfg config.FinsqlConfig, lang, baseDir, objType string, objID int) (string, error) {
				exportCnt.Add(1)
				return "", nil
			})
		})
		initNavTestClient(t, c, root, true)
		sendDidOpen(t, c, txtURI, "just some plain text\nwithout OBJECT header\n")
		c.notify(NotificationNavFocus, NavFocusParams{URI: txtURI})
		srv.navStatus.WaitIdle()
		if _, ok := srv.navStatus.CachedStatus(txtURI); ok {
			t.Fatal("unexpected cached status for non-NAV text file")
		}
		if queryCnt.Load() != 0 || exportCnt.Load() != 0 {
			t.Fatalf("counts = (query=%d, export=%d), want (0, 0)", queryCnt.Load(), exportCnt.Load())
		}
		shutdownNavTestClient(t, c)
	})

	t.Run("inactive_document_does_not_export", func(t *testing.T) {
		root := t.TempDir()
		cu12URI := PathToFileURI(filepath.Join(root, "Codeunit12.txt"))
		cu13URI := PathToFileURI(filepath.Join(root, "Codeunit13.txt"))
		var (
			mu         sync.Mutex
			exportedID []int
		)
		c, srv := startNavTestServer(t, root, configuredTestFinsql(), func(s *Server) {
			s.navStatus.SetQueryFunc(func(ctx context.Context, cfg config.FinsqlConfig) (map[finsql.ObjectKey]finsql.ObjectStatus, error) {
				return map[finsql.ObjectKey]finsql.ObjectStatus{
					{Type: "Codeunit", ID: 12}: {Type: "Codeunit", ID: 12, Compiled: true, RowVersion: "0012"},
					{Type: "Codeunit", ID: 13}: {Type: "Codeunit", ID: 13, Compiled: true, RowVersion: "0013"},
				}, nil
			})
			s.navStatus.SetExportFunc(func(ctx context.Context, cfg config.FinsqlConfig, lang, baseDir, objType string, objID int) (string, error) {
				mu.Lock()
				exportedID = append(exportedID, objID)
				mu.Unlock()
				return navTestCU13, nil
			})
		})
		initNavTestClient(t, c, root, false)
		sendDidOpen(t, c, cu13URI, navTestCU13)
		c.notify(NotificationNavFocus, NavFocusParams{URI: cu13URI})
		waitForNavStatus(t, c, func(n NavObjectStatusNotification) bool {
			return CanonicalURI(n.URI) == CanonicalURI(cu13URI) && n.SyncState == "match"
		})
		srv.navStatus.WaitIdle()

		// Open CU12 without navFocus: must receive SQL status, must NOT export CU12.
		sendDidOpen(t, c, cu12URI, navTestCU12)
		n12, _ := waitForNavStatus(t, c, func(n NavObjectStatusNotification) bool {
			return CanonicalURI(n.URI) == CanonicalURI(cu12URI) && n.State == "ok"
		})
		srv.navStatus.WaitIdle()
		if n12.SyncState != "unknown" {
			t.Fatalf("inactive CU12 syncState = %q, want unknown", n12.SyncState)
		}
		mu.Lock()
		gotIDs := append([]int(nil), exportedID...)
		mu.Unlock()
		if len(gotIDs) != 1 || gotIDs[0] != 13 {
			t.Fatalf("exported object IDs = %v, want [13]", gotIDs)
		}
		shutdownNavTestClient(t, c)
	})

	t.Run("export_error_keeps_sql_status_and_no_retry_loop", func(t *testing.T) {
		root := t.TempDir()
		cu12URI := PathToFileURI(filepath.Join(root, "Codeunit12.txt"))
		var exportCnt atomic.Int32
		c, srv := startNavTestServer(t, root, configuredTestFinsql(), func(s *Server) {
			s.navStatus.SetQueryFunc(func(ctx context.Context, cfg config.FinsqlConfig) (map[finsql.ObjectKey]finsql.ObjectStatus, error) {
				return map[finsql.ObjectKey]finsql.ObjectStatus{
					{Type: "Codeunit", ID: 12}: {Type: "Codeunit", ID: 12, Compiled: false, RowVersion: "0012"},
				}, nil
			})
			s.navStatus.SetExportFunc(func(ctx context.Context, cfg config.FinsqlConfig, lang, baseDir, objType string, objID int) (string, error) {
				exportCnt.Add(1)
				return "", errors.New("exportobjects failed")
			})
		})
		initNavTestClient(t, c, root, false)
		waitStatus := func(wantSync string) {
			t.Helper()
			n, _ := waitForNavStatus(t, c, func(n NavObjectStatusNotification) bool {
				return CanonicalURI(n.URI) == CanonicalURI(cu12URI)
			})
			if n.State != "uncompiled" || n.SyncState != wantSync {
				t.Fatalf("status = %q/%q, want uncompiled/%s", n.State, n.SyncState, wantSync)
			}
		}
		// didOpen and a failed export both publish "unknown". Consume the
		// initial status before focus so it cannot satisfy the export check.
		sendDidOpen(t, c, cu12URI, navTestCU12)
		waitStatus("unknown")
		c.notify(NotificationNavFocus, NavFocusParams{URI: cu12URI})
		waitStatus("checking")
		waitStatus("unknown")
		srv.navStatus.WaitIdle()
		if got := exportCnt.Load(); got != 1 {
			t.Fatalf("export count = %d, want 1", got)
		}
		// Focus again with same rowVersion: must not loop export.
		c.notify(NotificationNavFocus, NavFocusParams{URI: cu12URI})
		waitStatus("unknown")
		srv.navStatus.WaitIdle()
		if got := exportCnt.Load(); got != 1 {
			t.Fatalf("export count after repeated focus = %d, want 1", got)
		}
		shutdownNavTestClient(t, c)
	})
}

func TestNavStatusEndToEndJSONRPC(t *testing.T) {
	root := t.TempDir()
	cu13URI := PathToFileURI(filepath.Join(root, "Codeunit13.txt"))

	var (
		mu       sync.Mutex
		compiled = false
		rv       = "A001"
		queryCnt atomic.Int32
		expCnt   atomic.Int32
	)
	c, srv := startNavTestServer(t, root, configuredTestFinsql(), func(s *Server) {
		s.navStatus.SetQueryFunc(func(ctx context.Context, cfg config.FinsqlConfig) (map[finsql.ObjectKey]finsql.ObjectStatus, error) {
			queryCnt.Add(1)
			mu.Lock()
			comp := compiled
			curRV := rv
			mu.Unlock()
			return map[finsql.ObjectKey]finsql.ObjectStatus{
				{Type: "Codeunit", ID: 13}: {
					Type:       "Codeunit",
					ID:         13,
					Compiled:   comp,
					RowVersion: curRV,
				},
			}, nil
		})
		s.navStatus.SetExportFunc(func(ctx context.Context, cfg config.FinsqlConfig, lang, baseDir, objType string, objID int) (string, error) {
			expCnt.Add(1)
			return navTestCU13, nil
		})
	})

	initRes := initNavTestClient(t, c, root, true)
	var hasRefresh, hasCompile bool
	if initRes.Capabilities.ExecuteCommandProvider != nil {
		for _, cmd := range initRes.Capabilities.ExecuteCommandProvider.Commands {
			if cmd == CommandNavRefreshStatus {
				hasRefresh = true
			}
			if cmd == CommandFinsqlCompile {
				hasCompile = true
			}
		}
	}
	if !hasRefresh || !hasCompile {
		t.Fatalf("executeCommandProvider.commands = %+v, want both compile and refresh", initRes.Capabilities.ExecuteCommandProvider)
	}

	sendDidOpen(t, c, cu13URI, navTestCU13)
	c.notify(NotificationNavFocus, NavFocusParams{URI: cu13URI})
	n1, _ := waitForNavStatus(t, c, func(n NavObjectStatusNotification) bool {
		return n.State == "uncompiled" && n.SyncState == "match"
	})
	if n1.ObjectType != "Codeunit" || n1.ObjectID != 13 {
		t.Fatalf("unexpected notification object: %+v", n1)
	}
	srv.navStatus.WaitIdle()
	if status, ok := srv.navStatus.CachedStatus(cu13URI); !ok || status.State != "uncompiled" {
		t.Fatalf("cached status before refresh = (%+v, %v), want uncompiled", status, ok)
	}

	// Simulate object compiled in DB and trigger explicit refreshStatus command.
	mu.Lock()
	compiled = true
	rv = "A002"
	mu.Unlock()
	side, errResp := sendExecuteCommand(t, c, 3, CommandNavRefreshStatus, cu13URI)
	if errResp != nil {
		t.Fatalf("executeCommand refreshStatus error: %+v", errResp)
	}
	srv.navStatus.WaitIdle()

	assertNoCodeLensRefresh(t, side)
	if status, ok := srv.navStatus.CachedStatus(cu13URI); !ok || status.State != "ok" || status.SyncState != "match" {
		t.Fatalf("cached status after refresh = (%+v, %v), want ok/match", status, ok)
	}
	if queryCnt.Load() < 2 || expCnt.Load() != 2 {
		t.Fatalf("counts = (query=%d, export=%d), want query>=2 export=2", queryCnt.Load(), expCnt.Load())
	}

	shutdownNavTestClient(t, c)
}

func sendNavExportRequest(t *testing.T, c *testClient, id int, uri string) (NavExportObjectResult, []clientMessage, *ResponseError) {
	t.Helper()
	c.request(id, RequestNavExportObject, NavExportObjectParams{URI: uri})
	wantID := string(mustJSON(t, id))
	var side []clientMessage
	for {
		m := c.recv()
		if string(m.ID) == wantID {
			if m.Error != nil {
				return NavExportObjectResult{}, side, m.Error
			}
			var res NavExportObjectResult
			if err := json.Unmarshal(m.Result, &res); err != nil {
				t.Fatalf("unmarshal navExportObject result: %v", err)
			}
			return res, side, nil
		}
		side = append(side, m)
	}
}

func sendExecuteCommandResult(t *testing.T, c *testClient, id int, command string, args ...any) (json.RawMessage, []clientMessage, *ResponseError) {
	t.Helper()
	c.request(id, "workspace/executeCommand", map[string]any{
		"command":   command,
		"arguments": args,
	})
	wantID := string(mustJSON(t, id))
	var side []clientMessage
	for {
		m := c.recv()
		if string(m.ID) == wantID {
			return m.Result, side, m.Error
		}
		side = append(side, m)
	}
}

func TestNavExportObjectRequest(t *testing.T) {
	t.Run("diff_buffer_updates_cache_without_writing_disk", func(t *testing.T) {
		root := t.TempDir()
		cu13Path := filepath.Join(root, "Codeunit13.txt")
		if err := os.WriteFile(cu13Path, []byte(navTestCU13Modified), 0o644); err != nil {
			t.Fatal(err)
		}
		cu13URI := PathToFileURI(cu13Path)

		var exportCnt atomic.Int32
		c, srv := startNavTestServer(t, root, configuredTestFinsql(), func(s *Server) {
			s.navStatus.SetQueryFunc(func(ctx context.Context, cfg config.FinsqlConfig) (map[finsql.ObjectKey]finsql.ObjectStatus, error) {
				return map[finsql.ObjectKey]finsql.ObjectStatus{
					{Type: "Codeunit", ID: 13}: {
						Type:       "Codeunit",
						ID:         13,
						Compiled:   true,
						RowVersion: "000A",
					},
				}, nil
			})
			s.navStatus.SetExportFunc(func(ctx context.Context, cfg config.FinsqlConfig, lang, baseDir, objType string, objID int) (string, error) {
				exportCnt.Add(1)
				return navTestCU13, nil
			})
		})
		initNavTestClient(t, c, root, true)

		// Open without navFocus so status is loaded with syncState="unknown" and no background export.
		sendDidOpen(t, c, cu13URI, navTestCU13Modified)
		waitForNavStatus(t, c, func(n NavObjectStatusNotification) bool {
			return CanonicalURI(n.URI) == CanonicalURI(cu13URI) && n.State == "ok" && n.SyncState == "unknown"
		})
		srv.navStatus.WaitIdle()

		res, _, errResp := sendNavExportRequest(t, c, 2, cu13URI)
		if errResp != nil {
			t.Fatalf("navExportObject error: %+v", errResp)
		}
		if res.ObjectType != "Codeunit" || res.ObjectID != 13 || res.Text != navTestCU13 || res.Written {
			t.Fatalf("unexpected export result: %+v", res)
		}
		if len(res.Hash) != 64 {
			t.Fatalf("expected 64-char hash, got %q (len=%d)", res.Hash, len(res.Hash))
		}
		if res.RowVersion != "000A" {
			t.Fatalf("rowVersion = %q, want 000A", res.RowVersion)
		}
		if got := exportCnt.Load(); got != 1 {
			t.Fatalf("export count = %d, want 1", got)
		}

		// File on disk must remain untouched.
		disk, err := os.ReadFile(cu13Path)
		if err != nil {
			t.Fatal(err)
		}
		if string(disk) != navTestCU13Modified {
			t.Fatalf("disk file was modified by navExportObject")
		}

		// syncState must be updated to diff for the differing buffer.
		status, ok := srv.navStatus.CachedStatus(cu13URI)
		if !ok || status.SyncState != "diff" {
			t.Fatalf("cached status = (%+v, %v), want syncState=diff", status, ok)
		}
		// Cache file must contain the rowVersion hash.
		cacheFile := filepath.Join(root, ".prereviewcal", navStatusCacheFileName)
		if _, err := os.Stat(cacheFile); err != nil {
			t.Fatalf("expected persisted cache file %s: %v", cacheFile, err)
		}
		shutdownNavTestClient(t, c)
	})

	t.Run("matching_buffer_sets_match", func(t *testing.T) {
		root := t.TempDir()
		cu13Path := filepath.Join(root, "Codeunit13.txt")
		if err := os.WriteFile(cu13Path, []byte(navTestCU13), 0o644); err != nil {
			t.Fatal(err)
		}
		cu13URI := PathToFileURI(cu13Path)

		c, srv := startNavTestServer(t, root, configuredTestFinsql(), func(s *Server) {
			s.navStatus.SetQueryFunc(func(ctx context.Context, cfg config.FinsqlConfig) (map[finsql.ObjectKey]finsql.ObjectStatus, error) {
				return map[finsql.ObjectKey]finsql.ObjectStatus{
					{Type: "Codeunit", ID: 13}: {
						Type:       "Codeunit",
						ID:         13,
						Compiled:   true,
						RowVersion: "000B",
					},
				}, nil
			})
			s.navStatus.SetExportFunc(func(ctx context.Context, cfg config.FinsqlConfig, lang, baseDir, objType string, objID int) (string, error) {
				return navTestCU13, nil
			})
		})
		initNavTestClient(t, c, root, false)

		sendDidOpen(t, c, cu13URI, navTestCU13)
		waitForNavStatus(t, c, func(n NavObjectStatusNotification) bool {
			return CanonicalURI(n.URI) == CanonicalURI(cu13URI) && n.State == "ok" && n.SyncState == "unknown"
		})
		srv.navStatus.WaitIdle()

		res, _, errResp := sendNavExportRequest(t, c, 2, cu13URI)
		if errResp != nil {
			t.Fatalf("navExportObject error: %+v", errResp)
		}
		if res.Written || len(res.Hash) != 64 || res.RowVersion != "000B" {
			t.Fatalf("unexpected export result: %+v", res)
		}
		status, ok := srv.navStatus.CachedStatus(cu13URI)
		if !ok || status.SyncState != "match" {
			t.Fatalf("cached status = (%+v, %v), want syncState=match", status, ok)
		}
		shutdownNavTestClient(t, c)
	})
}

func TestNavExportToFileCommand(t *testing.T) {
	cases := []struct {
		name string
		arg  func(uri string) any
	}{
		{
			name: "string_uri_arg",
			arg:  func(uri string) any { return uri },
		},
		{
			name: "object_uri_arg",
			arg:  func(uri string) any { return map[string]any{"uri": uri} },
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			cu13Path := filepath.Join(root, "Codeunit13.txt")
			if err := os.WriteFile(cu13Path, []byte(navTestCU13Modified), 0o644); err != nil {
				t.Fatal(err)
			}
			cu13URI := PathToFileURI(cu13Path)

			c, srv := startNavTestServer(t, root, configuredTestFinsql(), func(s *Server) {
				s.navStatus.SetQueryFunc(func(ctx context.Context, cfg config.FinsqlConfig) (map[finsql.ObjectKey]finsql.ObjectStatus, error) {
					return map[finsql.ObjectKey]finsql.ObjectStatus{
						{Type: "Codeunit", ID: 13}: {
							Type:       "Codeunit",
							ID:         13,
							Compiled:   true,
							RowVersion: "00C1",
						},
					}, nil
				})
				s.navStatus.SetExportFunc(func(ctx context.Context, cfg config.FinsqlConfig, lang, baseDir, objType string, objID int) (string, error) {
					return navTestCU13, nil
				})
			})
			initRes := initNavTestClient(t, c, root, true)

			var hasExport bool
			if initRes.Capabilities.ExecuteCommandProvider != nil {
				for _, cmd := range initRes.Capabilities.ExecuteCommandProvider.Commands {
					if cmd == CommandNavExportToFile {
						hasExport = true
					}
				}
			}
			if !hasExport {
				t.Fatalf("executeCommandProvider.commands = %+v, want %s", initRes.Capabilities.ExecuteCommandProvider, CommandNavExportToFile)
			}

			sendDidOpen(t, c, cu13URI, navTestCU13Modified)
			waitForNavStatus(t, c, func(n NavObjectStatusNotification) bool {
				return CanonicalURI(n.URI) == CanonicalURI(cu13URI) && n.State == "ok" && n.SyncState == "unknown"
			})
			srv.navStatus.WaitIdle()

			raw, side, errResp := sendExecuteCommandResult(t, c, 2, CommandNavExportToFile, tc.arg(cu13URI))
			if errResp != nil {
				t.Fatalf("executeCommand exportToFile error: %+v", errResp)
			}
			var res NavExportObjectResult
			if err := json.Unmarshal(raw, &res); err != nil {
				t.Fatalf("unmarshal exportToFile result: %v", err)
			}
			if !res.Written || res.Text != navTestCU13 || res.ObjectType != "Codeunit" || res.ObjectID != 13 || len(res.Hash) != 64 || res.RowVersion != "00C1" {
				t.Fatalf("unexpected exportToFile result: %+v", res)
			}

			disk, err := os.ReadFile(cu13Path)
			if err != nil {
				t.Fatal(err)
			}
			if string(disk) != navTestCU13 {
				t.Fatalf("disk content mismatch after exportToFile")
			}

			var sawMatch bool
			for _, m := range side {
				if m.Method == NotificationNavObjectStatus {
					var n NavObjectStatusNotification
					if err := json.Unmarshal(m.Params, &n); err == nil && CanonicalURI(n.URI) == CanonicalURI(cu13URI) && n.SyncState == "match" {
						sawMatch = true
					}
				}
			}
			if !sawMatch {
				t.Fatal("expected navObjectStatus notification with syncState=match after exportToFile")
			}
			assertNoCodeLensRefresh(t, side)

			cacheFile := filepath.Join(root, ".prereviewcal", navStatusCacheFileName)
			if _, err := os.Stat(cacheFile); err != nil {
				t.Fatalf("expected persisted cache file %s: %v", cacheFile, err)
			}
			shutdownNavTestClient(t, c)
		})
	}
}

func navCanonicalForTest(t *testing.T, path string) string {
	t.Helper()
	abs, err := filepath.Abs(path)
	if err != nil {
		t.Fatal(err)
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		return resolved
	}
	return abs
}

func TestNavExportToFileWaitsForNavLocks(t *testing.T) {
	t.Run("database_lock", func(t *testing.T) {
		root := t.TempDir()
		cu13Path := filepath.Join(root, "Codeunit13.txt")
		if err := os.WriteFile(cu13Path, []byte(navTestCU13Modified), 0o644); err != nil {
			t.Fatal(err)
		}
		cu13URI := PathToFileURI(cu13Path)
		fin := configuredTestFinsql()
		fin.TimeoutSeconds = 1

		var exportCnt atomic.Int32
		c, srv := startNavTestServer(t, root, fin, func(s *Server) {
			s.navStatus.SetQueryFunc(func(ctx context.Context, cfg config.FinsqlConfig) (map[finsql.ObjectKey]finsql.ObjectStatus, error) {
				return map[finsql.ObjectKey]finsql.ObjectStatus{
					{Type: "Codeunit", ID: 13}: {
						Type:       "Codeunit",
						ID:         13,
						Compiled:   true,
						RowVersion: "00D1",
					},
				}, nil
			})
			s.navStatus.SetExportFunc(func(ctx context.Context, cfg config.FinsqlConfig, lang, baseDir, objType string, objID int) (string, error) {
				exportCnt.Add(1)
				return navTestCU13, nil
			})
		})
		initNavTestClient(t, c, root, false)
		sendDidOpen(t, c, cu13URI, navTestCU13Modified)
		waitForNavStatus(t, c, func(n NavObjectStatusNotification) bool {
			return CanonicalURI(n.URI) == CanonicalURI(cu13URI) && n.State == "ok" && n.SyncState == "unknown"
		})
		srv.navStatus.WaitIdle()

		helperCfg := fin
		helperCfg.TimeoutSeconds = 30
		helper := startLSPLockHelper(t, helperCfg, root, root)
		defer helper.stop()

		_, _, errResp := sendExecuteCommandResult(t, c, 2, CommandNavExportToFile, cu13URI)
		wantErr := fmt.Sprintf("navlock: database lock %s: %v", navlock.DatabaseID(helperCfg), navlock.ErrTimeout)
		if errResp == nil || errResp.Code != CodeInternalError || errResp.Message != wantErr {
			t.Fatalf("exportToFile error = %+v, want CodeInternalError %q", errResp, wantErr)
		}
		if got := exportCnt.Load(); got != 0 {
			t.Fatalf("export ran while the database lock was held: %d calls", got)
		}
		disk, err := os.ReadFile(cu13Path)
		if err != nil {
			t.Fatal(err)
		}
		if string(disk) != navTestCU13Modified {
			t.Fatal("disk file was modified while the database lock was held")
		}

		helper.stop()
		raw, _, errResp := sendExecuteCommandResult(t, c, 3, CommandNavExportToFile, cu13URI)
		if errResp != nil {
			t.Fatalf("exportToFile after release error = %+v", errResp)
		}
		var res NavExportObjectResult
		if err := json.Unmarshal(raw, &res); err != nil {
			t.Fatal(err)
		}
		if !res.Written || res.Text != navTestCU13 || exportCnt.Load() != 1 {
			t.Fatalf("exportToFile after release = %+v, exports=%d", res, exportCnt.Load())
		}
		shutdownNavTestClient(t, c)
	})

	t.Run("worktree_lock", func(t *testing.T) {
		root := t.TempDir()
		cu13Path := filepath.Join(root, "Codeunit13.txt")
		if err := os.WriteFile(cu13Path, []byte(navTestCU13Modified), 0o644); err != nil {
			t.Fatal(err)
		}
		cu13URI := PathToFileURI(cu13Path)
		fin := configuredTestFinsql()
		fin.TimeoutSeconds = 1

		var exportCnt atomic.Int32
		c, srv := startNavTestServer(t, root, fin, func(s *Server) {
			s.navStatus.SetQueryFunc(func(ctx context.Context, cfg config.FinsqlConfig) (map[finsql.ObjectKey]finsql.ObjectStatus, error) {
				return map[finsql.ObjectKey]finsql.ObjectStatus{
					{Type: "Codeunit", ID: 13}: {
						Type:       "Codeunit",
						ID:         13,
						Compiled:   true,
						RowVersion: "00D2",
					},
				}, nil
			})
			s.navStatus.SetExportFunc(func(ctx context.Context, cfg config.FinsqlConfig, lang, baseDir, objType string, objID int) (string, error) {
				exportCnt.Add(1)
				return navTestCU13, nil
			})
		})
		initNavTestClient(t, c, root, false)
		sendDidOpen(t, c, cu13URI, navTestCU13Modified)
		waitForNavStatus(t, c, func(n NavObjectStatusNotification) bool {
			return CanonicalURI(n.URI) == CanonicalURI(cu13URI) && n.State == "ok" && n.SyncState == "unknown"
		})
		srv.navStatus.WaitIdle()

		helperCfg := fin
		helperCfg.Database = "OTHER_NAV_DB"
		helperCfg.TimeoutSeconds = 30
		helper := startLSPLockHelper(t, helperCfg, root, root)
		defer helper.stop()

		_, _, errResp := sendExecuteCommandResult(t, c, 2, CommandNavExportToFile, cu13URI)
		wantErr := fmt.Sprintf("navlock: worktree lock %s: %v", navCanonicalForTest(t, root), navlock.ErrTimeout)
		if errResp == nil || errResp.Code != CodeInternalError || errResp.Message != wantErr {
			t.Fatalf("exportToFile error = %+v, want CodeInternalError %q", errResp, wantErr)
		}
		if got := exportCnt.Load(); got != 0 {
			t.Fatalf("export ran while the worktree lock was held: %d calls", got)
		}
		shutdownNavTestClient(t, c)
	})
}

func TestNavExportNegativeCases(t *testing.T) {
	t.Run("unopened_uri", func(t *testing.T) {
		root := t.TempDir()
		unopenedURI := PathToFileURI(filepath.Join(root, "Codeunit13.txt"))
		var exportCnt atomic.Int32
		c, _ := startNavTestServer(t, root, configuredTestFinsql(), func(s *Server) {
			s.navStatus.SetExportFunc(func(ctx context.Context, cfg config.FinsqlConfig, lang, baseDir, objType string, objID int) (string, error) {
				exportCnt.Add(1)
				return navTestCU13, nil
			})
		})
		initNavTestClient(t, c, root, false)

		_, _, errResp := sendNavExportRequest(t, c, 2, unopenedURI)
		if errResp == nil || errResp.Code != CodeInvalidParams {
			t.Fatalf("navExportObject unopened error = %+v, want CodeInvalidParams", errResp)
		}
		_, _, errResp2 := sendExecuteCommandResult(t, c, 3, CommandNavExportToFile, unopenedURI)
		if errResp2 == nil || errResp2.Code != CodeInvalidParams {
			t.Fatalf("exportToFile unopened error = %+v, want CodeInvalidParams", errResp2)
		}
		if exportCnt.Load() != 0 {
			t.Fatalf("export count = %d, want 0", exportCnt.Load())
		}
		shutdownNavTestClient(t, c)
	})

	t.Run("unconfigured_db", func(t *testing.T) {
		root := t.TempDir()
		cu13URI := PathToFileURI(filepath.Join(root, "Codeunit13.txt"))
		var exportCnt atomic.Int32
		c, _ := startNavTestServer(t, root, config.DefaultFinsql(), func(s *Server) {
			s.navStatus.SetExportFunc(func(ctx context.Context, cfg config.FinsqlConfig, lang, baseDir, objType string, objID int) (string, error) {
				exportCnt.Add(1)
				return navTestCU13, nil
			})
		})
		initNavTestClient(t, c, root, false)
		sendDidOpen(t, c, cu13URI, navTestCU13)

		_, _, errResp := sendNavExportRequest(t, c, 2, cu13URI)
		if errResp == nil || errResp.Code != CodeInvalidParams {
			t.Fatalf("navExportObject unconfigured error = %+v, want CodeInvalidParams", errResp)
		}
		_, _, errResp2 := sendExecuteCommandResult(t, c, 3, CommandNavExportToFile, cu13URI)
		if errResp2 == nil || errResp2.Code != CodeInvalidParams {
			t.Fatalf("exportToFile unconfigured error = %+v, want CodeInvalidParams", errResp2)
		}
		if exportCnt.Load() != 0 {
			t.Fatalf("export count = %d, want 0", exportCnt.Load())
		}
		shutdownNavTestClient(t, c)
	})

	t.Run("missing_object_header", func(t *testing.T) {
		root := t.TempDir()
		txtURI := PathToFileURI(filepath.Join(root, "notes.txt"))
		var exportCnt atomic.Int32
		c, _ := startNavTestServer(t, root, configuredTestFinsql(), func(s *Server) {
			s.navStatus.SetExportFunc(func(ctx context.Context, cfg config.FinsqlConfig, lang, baseDir, objType string, objID int) (string, error) {
				exportCnt.Add(1)
				return navTestCU13, nil
			})
		})
		initNavTestClient(t, c, root, false)
		sendDidOpen(t, c, txtURI, "just plain text\n")

		_, _, errResp := sendNavExportRequest(t, c, 2, txtURI)
		if errResp == nil || errResp.Code != CodeInvalidParams {
			t.Fatalf("navExportObject no-header error = %+v, want CodeInvalidParams", errResp)
		}
		_, _, errResp2 := sendExecuteCommandResult(t, c, 3, CommandNavExportToFile, txtURI)
		if errResp2 == nil || errResp2.Code != CodeInvalidParams {
			t.Fatalf("exportToFile no-header error = %+v, want CodeInvalidParams", errResp2)
		}
		if exportCnt.Load() != 0 {
			t.Fatalf("export count = %d, want 0", exportCnt.Load())
		}
		shutdownNavTestClient(t, c)
	})

	t.Run("untitled_document_export_to_file", func(t *testing.T) {
		root := t.TempDir()
		untitledURI := "untitled:Untitled-1"
		var exportCnt atomic.Int32
		c, _ := startNavTestServer(t, root, configuredTestFinsql(), func(s *Server) {
			s.navStatus.SetExportFunc(func(ctx context.Context, cfg config.FinsqlConfig, lang, baseDir, objType string, objID int) (string, error) {
				exportCnt.Add(1)
				return navTestCU13, nil
			})
		})
		initNavTestClient(t, c, root, false)
		sendDidOpen(t, c, untitledURI, navTestCU13)

		_, _, errResp := sendExecuteCommandResult(t, c, 2, CommandNavExportToFile, untitledURI)
		if errResp == nil || errResp.Code != CodeInvalidParams {
			t.Fatalf("exportToFile untitled error = %+v, want CodeInvalidParams", errResp)
		}
		if exportCnt.Load() != 0 {
			t.Fatalf("export count = %d, want 0", exportCnt.Load())
		}
		entries, err := os.ReadDir(root)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 0 {
			t.Fatalf("expected no files created in root, got %v", entries)
		}
		shutdownNavTestClient(t, c)
	})

	t.Run("export_error_leaves_disk_file_intact", func(t *testing.T) {
		root := t.TempDir()
		cu13Path := filepath.Join(root, "Codeunit13.txt")
		original := navTestCU13Modified
		if err := os.WriteFile(cu13Path, []byte(original), 0o644); err != nil {
			t.Fatal(err)
		}
		cu13URI := PathToFileURI(cu13Path)

		c, _ := startNavTestServer(t, root, configuredTestFinsql(), func(s *Server) {
			s.navStatus.SetExportFunc(func(ctx context.Context, cfg config.FinsqlConfig, lang, baseDir, objType string, objID int) (string, error) {
				return "", errors.New("finsql export failed")
			})
		})
		initNavTestClient(t, c, root, false)
		sendDidOpen(t, c, cu13URI, original)

		_, _, errResp := sendExecuteCommandResult(t, c, 2, CommandNavExportToFile, cu13URI)
		if errResp == nil {
			t.Fatal("expected error from exportToFile when exportFn fails")
		}
		if !strings.Contains(errResp.Message, "finsql export failed") {
			t.Fatalf("error message = %q, want finsql export failed", errResp.Message)
		}
		disk, err := os.ReadFile(cu13Path)
		if err != nil {
			t.Fatal(err)
		}
		if string(disk) != original {
			t.Fatalf("disk file was modified after failed exportToFile")
		}
		shutdownNavTestClient(t, c)
	})
}

// startLazyExportForTest claims the export task slot exactly as
// evaluateAndPublishAfterExport does, then starts runLazyExport.
func startLazyExportForTest(t *testing.T, srv *Server, snap DocumentSnapshot, exportFn NavObjectExportFunc) (context.CancelFunc, navHashKey) {
	t.Helper()
	target := srv.navStatus.resolveDocTarget(snap)
	if !target.validObject || !target.configured {
		t.Fatalf("target not configured: %+v", target)
	}
	hashKey := navHashKey{dbKey: target.dbKey, objType: target.objKey.Type, objID: target.objKey.ID, rowVersion: "0001"}
	expCtx, cancel := context.WithCancel(srv.navStatus.ctx)
	c := srv.navStatus
	c.mu.Lock()
	c.exportGen++
	gen := c.exportGen
	c.exportCancel = cancel
	c.exportKey = hashKey
	c.exportURI = target.key
	c.exportActive = true
	c.activeTasks++
	c.wg.Add(1)
	c.mu.Unlock()
	c.runLazyExport(expCtx, cancel, gen, exportFn, target, hashKey)
	return cancel, hashKey
}

func TestNavStatusLazyExportWaitsForNavLock(t *testing.T) {
	t.Run("held_lock_blocks_then_release_allows", func(t *testing.T) {
		isolateNavLockDataDir(t)
		root := t.TempDir()
		fin := configuredTestFinsql()
		fin.TimeoutSeconds = 30
		helper := startLSPLockHelper(t, fin, "", root)
		srv := newFinsqlTestServer(t, root, fin)
		t.Cleanup(srv.navStatus.Stop)
		snap := openFinsqlDoc(t, srv, filepath.Join(root, "Codeunit50100.txt"), finsqlTestObject)
		entered := make(chan struct{}, 1)
		var calls atomic.Int32
		exportFn := func(ctx context.Context, cfg config.FinsqlConfig, lang, baseDir, objType string, objID int) (string, error) {
			calls.Add(1)
			select {
			case entered <- struct{}{}:
			default:
			}
			return finsqlTestObject, nil
		}
		_, hashKey := startLazyExportForTest(t, srv, snap, exportFn)
		select {
		case <-entered:
			t.Fatal("lazy export ran finsql while navlock was held")
		case <-time.After(400 * time.Millisecond):
		}
		if got := calls.Load(); got != 0 {
			t.Fatalf("export calls while locked = %d, want 0", got)
		}
		helper.stop()
		select {
		case <-entered:
		case <-time.After(waitTimeout):
			t.Fatal("lazy export did not run after lock release")
		}
		srv.navStatus.WaitIdle()
		if got := calls.Load(); got != 1 {
			t.Fatalf("export calls after release = %d, want 1", got)
		}
		srv.navStatus.mu.Lock()
		gotHash := srv.navStatus.hashes[hashKey]
		srv.navStatus.mu.Unlock()
		wantHash, err := finsql.NormalizedObjectHash(finsqlTestObject)
		if err != nil {
			t.Fatal(err)
		}
		if gotHash != wantHash {
			t.Fatalf("cached hash = %q, want %q", gotHash, wantHash)
		}
	})

	t.Run("cancel_while_waiting_for_lock", func(t *testing.T) {
		isolateNavLockDataDir(t)
		root := t.TempDir()
		fin := configuredTestFinsql()
		fin.TimeoutSeconds = 30
		helper := startLSPLockHelper(t, fin, "", root)
		defer helper.stop()
		srv := newFinsqlTestServer(t, root, fin)
		t.Cleanup(srv.navStatus.Stop)
		snap := openFinsqlDoc(t, srv, filepath.Join(root, "Codeunit50100.txt"), finsqlTestObject)
		var calls atomic.Int32
		exportFn := func(ctx context.Context, cfg config.FinsqlConfig, lang, baseDir, objType string, objID int) (string, error) {
			calls.Add(1)
			return finsqlTestObject, nil
		}
		cancel, _ := startLazyExportForTest(t, srv, snap, exportFn)
		time.Sleep(200 * time.Millisecond)
		cancel()
		srv.navStatus.WaitIdle()
		if got := calls.Load(); got != 0 {
			t.Fatalf("export calls after cancel = %d, want 0", got)
		}
	})
}
