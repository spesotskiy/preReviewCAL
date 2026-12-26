package lsp

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"prereviewcal/internal/config"
	"prereviewcal/internal/finsql"
)

const navReloadCodeLensRefresh = "workspace/codeLens/refresh"

// navReloadFixture is a fake NAV backend. Each document is bound to a database
// through its file base name, so one test can mix databases, a disabled
// document, and a document that changes database mid-query.
type navReloadFixture struct {
	mu        sync.Mutex
	fins      map[string]config.FinsqlConfig
	dbObjects map[string]map[finsql.ObjectKey]finsql.ObjectStatus
	dbErr     map[string]error
	queries   map[string]int
	exported  []int
	onQuery   func(dbKey string)
}

func newNavReloadFixture() *navReloadFixture {
	return &navReloadFixture{
		fins:      make(map[string]config.FinsqlConfig),
		dbObjects: make(map[string]map[finsql.ObjectKey]finsql.ObjectStatus),
		dbErr:     make(map[string]error),
		queries:   make(map[string]int),
	}
}

func navReloadDB(server, database string) config.FinsqlConfig {
	fin := configuredTestFinsql()
	fin.ServerName = server
	fin.Database = database
	return fin
}

func navReloadStatus(id int, rowVersion string) finsql.ObjectStatus {
	return finsql.ObjectStatus{Type: "Codeunit", ID: id, Compiled: true, RowVersion: rowVersion}
}

func (fx *navReloadFixture) setConfig(fileName string, fin config.FinsqlConfig) {
	fx.mu.Lock()
	fx.fins[fileName] = fin
	fx.mu.Unlock()
}

func (fx *navReloadFixture) setDB(fin config.FinsqlConfig, statuses ...finsql.ObjectStatus) {
	objs := make(map[finsql.ObjectKey]finsql.ObjectStatus, len(statuses))
	for _, st := range statuses {
		objs[finsql.ObjectKey{Type: st.Type, ID: st.ID}] = st
	}
	fx.mu.Lock()
	fx.dbObjects[navDBKey(fin)] = objs
	fx.mu.Unlock()
}

func (fx *navReloadFixture) failDB(fin config.FinsqlConfig, err error) {
	fx.mu.Lock()
	fx.dbErr[navDBKey(fin)] = err
	fx.mu.Unlock()
}

// blockFirstQuery makes the first query for dbKey signal entered and then wait
// for release, so a test can change the world while the query is in flight.
func (fx *navReloadFixture) blockFirstQuery(dbKey string) (entered, release chan struct{}) {
	entered = make(chan struct{})
	release = make(chan struct{})
	var once sync.Once
	fx.mu.Lock()
	fx.onQuery = func(key string) {
		if key == dbKey {
			once.Do(func() {
				close(entered)
				<-release
			})
		}
	}
	fx.mu.Unlock()
	return entered, release
}

func (fx *navReloadFixture) loadConfig(_, docPath string) (LoadedConfig, error) {
	fx.mu.Lock()
	fin, ok := fx.fins[filepath.Base(docPath)]
	fx.mu.Unlock()
	if !ok {
		fin = config.DefaultFinsql()
	}
	cfg := config.Default()
	cfg.Finsql = fin
	return LoadedConfig{Config: cfg, LSP: config.DefaultLSP()}, nil
}

func (fx *navReloadFixture) query(_ context.Context, cfg config.FinsqlConfig) (map[finsql.ObjectKey]finsql.ObjectStatus, error) {
	key := navDBKey(cfg)
	fx.mu.Lock()
	fx.queries[key]++
	onQuery := fx.onQuery
	fx.mu.Unlock()
	if onQuery != nil {
		onQuery(key)
	}
	fx.mu.Lock()
	defer fx.mu.Unlock()
	if err := fx.dbErr[key]; err != nil {
		return nil, err
	}
	return fx.dbObjects[key], nil
}

func (fx *navReloadFixture) export(_ context.Context, _ config.FinsqlConfig, _, _, _ string, objID int) (string, error) {
	fx.mu.Lock()
	fx.exported = append(fx.exported, objID)
	fx.mu.Unlock()
	if objID == 12 {
		return navTestCU12, nil
	}
	return navTestCU13, nil
}

func (fx *navReloadFixture) queryCount(fin config.FinsqlConfig) int {
	fx.mu.Lock()
	defer fx.mu.Unlock()
	return fx.queries[navDBKey(fin)]
}

func (fx *navReloadFixture) totalQueries() int {
	fx.mu.Lock()
	defer fx.mu.Unlock()
	total := 0
	for _, n := range fx.queries {
		total += n
	}
	return total
}

func (fx *navReloadFixture) exportedIDs() []int {
	fx.mu.Lock()
	defer fx.mu.Unlock()
	return append([]int(nil), fx.exported...)
}

// startNavReloadFixture starts a server backed by fx. Documents are opened
// directly in the store, so no didOpen-driven refresh competes with the reset.
func startNavReloadFixture(t *testing.T, root string, fx *navReloadFixture) (*testClient, *Server) {
	t.Helper()
	c, srv := startNavTestServer(t, root, config.DefaultFinsql(), func(s *Server) {
		s.SetConfigLoader(fx.loadConfig)
		s.navStatus.SetQueryFunc(fx.query)
		s.navStatus.SetExportFunc(fx.export)
	})
	initNavTestClient(t, c, root, true)
	return c, srv
}

func openNavReloadDoc(srv *Server, root, fileName, text string) string {
	uri := PathToFileURI(filepath.Join(root, fileName))
	srv.Documents().Open(uri, "cal", 1, text)
	return uri
}

// resetNavReload runs ResetAndRefresh over all open documents and returns the
// client messages sent before the shutdown response.
func resetNavReload(t *testing.T, c *testClient, srv *Server) []clientMessage {
	t.Helper()
	srv.navStatus.ResetAndRefresh(srv.Documents().snapshots())
	return finishNavReload(t, c, srv)
}

// finishNavReload waits for background work, then shuts the server down and
// returns every message received before the shutdown response. Messages are
// read only after the work has finished, so each test must keep its total
// message count below the client receive buffer.
func finishNavReload(t *testing.T, c *testClient, srv *Server) []clientMessage {
	t.Helper()
	srv.navStatus.WaitIdle()
	c.request(9999, "shutdown", nil)
	var msgs []clientMessage
	for {
		m := c.recv()
		if string(m.ID) == "9999" {
			break
		}
		msgs = append(msgs, m)
	}
	c.notify("exit", nil)
	if code := c.waitExit(); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	return msgs
}

func waitNavReloadSignal(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(waitTimeout):
		t.Fatal("timed out waiting for background query")
	}
}

func navReloadStatuses(t *testing.T, msgs []clientMessage) map[string][]NavObjectStatusNotification {
	t.Helper()
	byURI := make(map[string][]NavObjectStatusNotification)
	for _, m := range msgs {
		if m.Method != NotificationNavObjectStatus {
			continue
		}
		var n NavObjectStatusNotification
		if err := json.Unmarshal(m.Params, &n); err != nil {
			t.Fatalf("unmarshal navObjectStatus: %v", err)
		}
		key := CanonicalURI(n.URI)
		byURI[key] = append(byURI[key], n)
	}
	return byURI
}

func navReloadRefreshCount(msgs []clientMessage) int {
	n := 0
	for _, m := range msgs {
		if m.Method == navReloadCodeLensRefresh {
			n++
		}
	}
	return n
}

func wantNavReloadStatus(t *testing.T, byURI map[string][]NavObjectStatusNotification, uri, state string) NavObjectStatusNotification {
	t.Helper()
	list := byURI[CanonicalURI(uri)]
	if len(list) != 1 {
		t.Fatalf("%s: got %d status notifications, want exactly 1: %+v", uri, len(list), list)
	}
	if list[0].State != state {
		t.Fatalf("%s: state = %q, want %q", uri, list[0].State, state)
	}
	return list[0]
}

func TestNavReloadQueriesEachDatabaseOnceAndNotifiesEachDocumentOnce(t *testing.T) {
	root := t.TempDir()
	fx := newNavReloadFixture()
	finA := navReloadDB("nav-a", "NAV_A")
	finB := navReloadDB("nav-b", "NAV_B")
	fx.setConfig("Codeunit12.txt", finA)
	fx.setConfig("Codeunit13.txt", finA)
	fx.setConfig("Codeunit13B.txt", finB)
	fx.setDB(finA, navReloadStatus(12, "A012"), navReloadStatus(13, "A013"))
	fx.setDB(finB, navReloadStatus(13, "B013"))
	c, srv := startNavReloadFixture(t, root, fx)

	cuA1 := openNavReloadDoc(srv, root, "Codeunit12.txt", navTestCU12)
	cuA2 := openNavReloadDoc(srv, root, "Codeunit13.txt", navTestCU13)
	cuB1 := openNavReloadDoc(srv, root, "Codeunit13B.txt", navTestCU13)
	disabled := openNavReloadDoc(srv, root, "Disabled.txt", navTestCU13)
	plain := openNavReloadDoc(srv, root, "Plain.txt", "just plain text\n")

	msgs := resetNavReload(t, c, srv)

	if got := fx.queryCount(finA); got != 1 {
		t.Fatalf("queries for DB A = %d, want 1", got)
	}
	if got := fx.queryCount(finB); got != 1 {
		t.Fatalf("queries for DB B = %d, want 1", got)
	}
	if got := navReloadRefreshCount(msgs); got != 1 {
		t.Fatalf("codeLens refreshes = %d, want 1", got)
	}
	if got := fx.exportedIDs(); len(got) != 0 {
		t.Fatalf("exports = %v, want none since no document is active", got)
	}

	byURI := navReloadStatuses(t, msgs)
	if len(byURI) != 5 {
		t.Fatalf("notified documents = %d, want 5", len(byURI))
	}
	for _, uri := range []string{cuA1, cuA2, cuB1} {
		n := wantNavReloadStatus(t, byURI, uri, "ok")
		if !n.Configured || n.SyncState != "unknown" {
			t.Fatalf("%s: notification = %+v, want configured with unknown syncState", uri, n)
		}
	}
	for _, uri := range []string{disabled, plain} {
		n := wantNavReloadStatus(t, byURI, uri, "offline")
		if n.Configured {
			t.Fatalf("%s: notification = %+v, want Configured=false", uri, n)
		}
	}
}

func TestNavReloadOfflineDatabaseNotifiesEachDocumentOnce(t *testing.T) {
	root := t.TempDir()
	fx := newNavReloadFixture()
	finA := navReloadDB("nav-a", "NAV_A")
	finB := navReloadDB("nav-b", "NAV_B")
	fx.setConfig("Codeunit12.txt", finA)
	fx.setConfig("Codeunit13.txt", finB)
	fx.setConfig("Codeunit13C.txt", finB)
	fx.setDB(finA, navReloadStatus(12, "A012"))
	fx.failDB(finB, errors.New("sql unreachable"))
	c, srv := startNavReloadFixture(t, root, fx)

	cuA := openNavReloadDoc(srv, root, "Codeunit12.txt", navTestCU12)
	cuB1 := openNavReloadDoc(srv, root, "Codeunit13.txt", navTestCU13)
	cuB2 := openNavReloadDoc(srv, root, "Codeunit13C.txt", navTestCU13)

	msgs := resetNavReload(t, c, srv)

	if got := fx.queryCount(finB); got != 1 {
		t.Fatalf("queries for offline DB B = %d, want 1", got)
	}
	if got := navReloadRefreshCount(msgs); got != 1 {
		t.Fatalf("codeLens refreshes = %d, want 1", got)
	}
	byURI := navReloadStatuses(t, msgs)
	wantNavReloadStatus(t, byURI, cuA, "ok")
	for _, uri := range []string{cuB1, cuB2} {
		n := wantNavReloadStatus(t, byURI, uri, "offline")
		if !n.Configured || !strings.Contains(n.Error, "sql unreachable") {
			t.Fatalf("%s: offline notification = %+v, want configured with sql error", uri, n)
		}
	}
}

func TestNavReloadEmptyDocumentSetOnlyRefreshesCodeLens(t *testing.T) {
	root := t.TempDir()
	fx := newNavReloadFixture()
	c, srv := startNavReloadFixture(t, root, fx)

	msgs := resetNavReload(t, c, srv)

	if got := fx.totalQueries(); got != 0 {
		t.Fatalf("queries = %d, want 0", got)
	}
	if got := len(navReloadStatuses(t, msgs)); got != 0 {
		t.Fatalf("notified documents = %d, want 0", got)
	}
	if got := navReloadRefreshCount(msgs); got != 1 {
		t.Fatalf("codeLens refreshes = %d, want 1", got)
	}
}

func TestNavReloadSkipsDocumentClosedDuringQuery(t *testing.T) {
	root := t.TempDir()
	fx := newNavReloadFixture()
	finA := navReloadDB("nav-a", "NAV_A")
	fx.setConfig("Codeunit12.txt", finA)
	fx.setConfig("Codeunit13.txt", finA)
	fx.setDB(finA, navReloadStatus(12, "A012"), navReloadStatus(13, "A013"))
	c, srv := startNavReloadFixture(t, root, fx)

	cuA1 := openNavReloadDoc(srv, root, "Codeunit12.txt", navTestCU12)
	cuA2 := openNavReloadDoc(srv, root, "Codeunit13.txt", navTestCU13)
	entered, release := fx.blockFirstQuery(navDBKey(finA))

	srv.navStatus.ResetAndRefresh(srv.Documents().snapshots())
	waitNavReloadSignal(t, entered)
	srv.Documents().Close(cuA2)
	srv.navStatus.OnDidClose(CanonicalURI(cuA2))
	close(release)
	msgs := finishNavReload(t, c, srv)

	if got := fx.queryCount(finA); got != 1 {
		t.Fatalf("queries for DB A = %d, want 1", got)
	}
	if got := navReloadRefreshCount(msgs); got != 1 {
		t.Fatalf("codeLens refreshes = %d, want 1", got)
	}
	byURI := navReloadStatuses(t, msgs)
	wantNavReloadStatus(t, byURI, cuA1, "ok")
	if got := byURI[CanonicalURI(cuA2)]; len(got) != 0 {
		t.Fatalf("closed document got notifications: %+v", got)
	}
	if _, ok := srv.navStatus.CachedStatus(cuA2); ok {
		t.Fatal("closed document has a cached status after reset")
	}
}

func TestNavReloadSkipsDocumentMovedToOtherDatabaseDuringQuery(t *testing.T) {
	root := t.TempDir()
	fx := newNavReloadFixture()
	finA := navReloadDB("nav-a", "NAV_A")
	finC := navReloadDB("nav-c", "NAV_C")
	fx.setConfig("Codeunit12.txt", finA)
	fx.setConfig("Codeunit13.txt", finA)
	fx.setDB(finA, navReloadStatus(12, "A012"), navReloadStatus(13, "A013"))
	c, srv := startNavReloadFixture(t, root, fx)

	cuA1 := openNavReloadDoc(srv, root, "Codeunit12.txt", navTestCU12)
	cuA2 := openNavReloadDoc(srv, root, "Codeunit13.txt", navTestCU13)
	entered, release := fx.blockFirstQuery(navDBKey(finA))

	srv.navStatus.ResetAndRefresh(srv.Documents().snapshots())
	waitNavReloadSignal(t, entered)
	fx.setConfig("Codeunit12.txt", finC)
	close(release)
	msgs := finishNavReload(t, c, srv)

	if got := fx.queryCount(finA); got != 1 {
		t.Fatalf("queries for DB A = %d, want 1", got)
	}
	if got := fx.queryCount(finC); got != 0 {
		t.Fatalf("queries for DB C = %d, want 0 (no reset group)", got)
	}
	if got := navReloadRefreshCount(msgs); got != 1 {
		t.Fatalf("codeLens refreshes = %d, want 1", got)
	}
	byURI := navReloadStatuses(t, msgs)
	wantNavReloadStatus(t, byURI, cuA2, "ok")
	if got := byURI[CanonicalURI(cuA1)]; len(got) != 0 {
		t.Fatalf("document moved to another database got notifications: %+v", got)
	}
	if _, ok := srv.navStatus.CachedStatus(cuA1); ok {
		t.Fatal("document moved to another database has a cached status")
	}
}

func TestNavReloadLazyExportOnlyForActiveDocument(t *testing.T) {
	root := t.TempDir()
	fx := newNavReloadFixture()
	finA := navReloadDB("nav-a", "NAV_A")
	fx.setConfig("Codeunit12.txt", finA)
	fx.setConfig("Codeunit13.txt", finA)
	fx.setDB(finA, navReloadStatus(12, "A012"), navReloadStatus(13, "A013"))
	c, srv := startNavReloadFixture(t, root, fx)

	cuA1 := openNavReloadDoc(srv, root, "Codeunit12.txt", navTestCU12)
	cuA2 := openNavReloadDoc(srv, root, "Codeunit13.txt", navTestCU13)
	srv.navStatus.mu.Lock()
	srv.navStatus.activeURI = CanonicalURI(cuA1)
	srv.navStatus.mu.Unlock()

	msgs := resetNavReload(t, c, srv)

	if got := fx.exportedIDs(); len(got) != 1 || got[0] != 12 {
		t.Fatalf("exported object IDs = %v, want [12]", got)
	}
	byURI := navReloadStatuses(t, msgs)
	active := byURI[CanonicalURI(cuA1)]
	if len(active) != 2 || active[0].SyncState != "checking" || active[1].SyncState != "match" {
		t.Fatalf("active document notifications = %+v, want checking then match", active)
	}
	idle := wantNavReloadStatus(t, byURI, cuA2, "ok")
	if idle.SyncState != "unknown" {
		t.Fatalf("idle document syncState = %q, want unknown", idle.SyncState)
	}
}
