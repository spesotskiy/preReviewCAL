package lsp

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"prereviewcal/internal/config"
	"prereviewcal/internal/finsql"
	"prereviewcal/internal/navlock"
)

const (
	CommandNavRefreshStatus     = "prereviewcal.nav.refreshStatus"
	CommandNavExportToFile      = "prereviewcal.nav.exportToFile"
	RequestNavExportObject      = "prereviewcal/navExportObject"
	NotificationNavObjectStatus = "prereviewcal/navObjectStatus"
	NotificationNavFocus        = "prereviewcal/navFocus"

	DefaultNavStatusTTL      = 15 * time.Second
	DefaultNavOfflineBackoff = 60 * time.Second

	navStatusCacheFileName = "nav-status-cache.json"
	navStatusCacheVersion  = 2
)

// NavObjectStatusNotification is the payload of prereviewcal/navObjectStatus.
type NavObjectStatusNotification struct {
	URI         string `json:"uri"`
	Configured  bool   `json:"configured"`
	State       string `json:"state"` // "ok" | "uncompiled" | "not_in_db" | "offline" | "loading"
	ObjectType  string `json:"objectType,omitempty"`
	ObjectID    int    `json:"objectId,omitempty"`
	Compiled    *bool  `json:"compiled,omitempty"`
	Modified    *bool  `json:"modified,omitempty"`
	Locked      *bool  `json:"locked,omitempty"`
	LockedBy    string `json:"lockedBy,omitempty"`
	VersionList string `json:"versionList,omitempty"`
	DBDate      string `json:"dbDate,omitempty"`
	DBTime      string `json:"dbTime,omitempty"`
	SyncState   string `json:"syncState,omitempty"` // "match" | "diff" | "checking" | "unknown"
	Error       string `json:"error,omitempty"`
	CheckedAt   string `json:"checkedAt,omitempty"` // RFC3339
}

// NavFocusParams is the params of prereviewcal/navFocus.
type NavFocusParams struct {
	URI string `json:"uri"`
}

// NavExportObjectParams is the params of prereviewcal/navExportObject.
type NavExportObjectParams struct {
	URI string `json:"uri"`
}

// NavExportObjectResult is the result of prereviewcal/navExportObject and
// workspace/executeCommand for CommandNavExportToFile.
type NavExportObjectResult struct {
	URI        string `json:"uri"`
	ObjectType string `json:"objectType"`
	ObjectID   int    `json:"objectId"`
	Text       string `json:"text"`
	Hash       string `json:"hash"`
	RowVersion string `json:"rowVersion,omitempty"`
	Written    bool   `json:"written,omitempty"`
}

// NavStatusQueryFunc reads object metadata from a NAV SQL Server database.
type NavStatusQueryFunc func(ctx context.Context, cfg config.FinsqlConfig) (map[finsql.ObjectKey]finsql.ObjectStatus, error)

// NavObjectExportFunc exports a single NAV object as cleaned UTF-8 C/AL text.
type NavObjectExportFunc func(ctx context.Context, cfg config.FinsqlConfig, lang, baseDir, objType string, objID int) (string, error)

// navPostCompileExport is the exportobjects result of a compileOnSave. It lets
// the status controller cache the DB hash without a second export.
type navPostCompileExport struct {
	objKey      finsql.ObjectKey
	dbHash      string
	wroteToDisk bool
	compileSnap DocumentSnapshot
}

type navDBFlight struct {
	done chan struct{}
}

type navDBCache struct {
	objects   map[finsql.ObjectKey]finsql.ObjectStatus
	fetchedAt time.Time
	hasData   bool
	lastErr   string
	failedAt  time.Time
	inFlight  *navDBFlight
}

type navDBResult struct {
	objects   map[finsql.ObjectKey]finsql.ObjectStatus
	checkedAt time.Time
	offline   bool
	errMsg    string
}

type navHashKey struct {
	dbKey      string
	objType    string
	objID      int
	rowVersion string
}

type navDocTarget struct {
	lockCfg     config.FinsqlConfig
	uri         string
	key         string
	baseDir     string
	cfg         config.FinsqlConfig
	lang        string
	dbKey       string
	objKey      finsql.ObjectKey
	validObject bool
	configured  bool
}

type navDocState struct {
	uri          string
	baseDir      string
	dbKey        string
	objKey       finsql.ObjectKey
	status       *finsql.ObjectStatus
	hasDBResult  bool
	offline      bool
	notification NavObjectStatusNotification
	hasNotified  bool
}

type navResetGroup struct {
	dbKey string
	cfg   config.FinsqlConfig
	uris  []string
}

type navDiskCache struct {
	Version int               `json:"version"`
	Hashes  map[string]string `json:"hashes"`
}

// NavStatusController manages read-only NAV SQL object status queries,
// per-database TTL/backoff caching, rowversion-keyed normalized export hash
// caching, lazy background object export, and status notifications.
type NavStatusController struct {
	srv *Server

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
	diskMu sync.Mutex

	mu             sync.Mutex
	idleCond       *sync.Cond
	activeTasks    int
	stopped        bool
	ttl            time.Duration
	offlineBackoff time.Duration
	now            func() time.Time
	queryFn        NavStatusQueryFunc
	exportFn       NavObjectExportFunc

	activeURI    string
	dbCaches     map[string]*navDBCache
	hashes       map[navHashKey]string
	dirHashes    map[string]map[navHashKey]string
	loadedDirs   map[string]bool
	exportErrors map[navHashKey]string
	docStates    map[string]*navDocState

	exportCancel context.CancelFunc
	exportKey    navHashKey
	exportURI    string
	exportGen    uint64
	exportActive bool
}

// NewNavStatusController returns a controller bound to srv.
func NewNavStatusController(srv *Server) *NavStatusController {
	ctx, cancel := context.WithCancel(context.Background())
	c := &NavStatusController{
		srv:            srv,
		ctx:            ctx,
		cancel:         cancel,
		ttl:            DefaultNavStatusTTL,
		offlineBackoff: DefaultNavOfflineBackoff,
		now:            time.Now,
		queryFn:        finsql.QueryObjectStatuses,
		exportFn:       defaultNavObjectExport,
		dbCaches:       make(map[string]*navDBCache),
		hashes:         make(map[navHashKey]string),
		dirHashes:      make(map[string]map[navHashKey]string),
		loadedDirs:     make(map[string]bool),
		exportErrors:   make(map[navHashKey]string),
		docStates:      make(map[string]*navDocState),
	}
	c.idleCond = sync.NewCond(&c.mu)
	return c
}

func defaultNavObjectExport(ctx context.Context, cfg config.FinsqlConfig, lang, baseDir, objType string, objID int) (string, error) {
	opts := []finsql.Option{finsql.WithLanguage(lang)}
	if strings.TrimSpace(baseDir) != "" {
		opts = append(opts, finsql.WithWorkingDir(baseDir))
		opts = append(opts, finsql.WithResultDir(filepath.Join(baseDir, ".prereviewcal", "compile")))
	}
	runner := finsql.NewRunner(cfg, opts...)
	return runner.ExportObject(ctx, objType, objID)
}

// SetQueryFunc overrides the SQL status query function (for tests).
func (c *NavStatusController) SetQueryFunc(fn NavStatusQueryFunc) {
	c.mu.Lock()
	if fn == nil {
		c.queryFn = finsql.QueryObjectStatuses
	} else {
		c.queryFn = fn
	}
	c.mu.Unlock()
}

// SetExportFunc overrides the object export function (for tests).
func (c *NavStatusController) SetExportFunc(fn NavObjectExportFunc) {
	c.mu.Lock()
	if fn == nil {
		c.exportFn = defaultNavObjectExport
	} else {
		c.exportFn = fn
	}
	c.mu.Unlock()
}

// exportFunc returns the current object export function.
func (c *NavStatusController) exportFunc() NavObjectExportFunc {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.exportFn == nil {
		return defaultNavObjectExport
	}
	return c.exportFn
}

// SetClock overrides the clock used for TTL, backoff, and checkedAt (for tests).
func (c *NavStatusController) SetClock(now func() time.Time) {
	c.mu.Lock()
	if now == nil {
		c.now = time.Now
	} else {
		c.now = now
	}
	c.mu.Unlock()
}

// SetTTL overrides the per-database status cache TTL (for tests).
func (c *NavStatusController) SetTTL(d time.Duration) {
	c.mu.Lock()
	c.ttl = d
	c.mu.Unlock()
}

// SetOfflineBackoff overrides the backoff after a failed SQL query (for tests).
func (c *NavStatusController) SetOfflineBackoff(d time.Duration) {
	c.mu.Lock()
	c.offlineBackoff = d
	c.mu.Unlock()
}

// WaitIdle waits for all background refreshes and exports to complete without
// racing against concurrent task spawns (unlike sync.WaitGroup.Wait).
func (c *NavStatusController) WaitIdle() {
	c.mu.Lock()
	for c.activeTasks > 0 {
		c.idleCond.Wait()
	}
	c.mu.Unlock()
}

func (c *NavStatusController) taskDone() {
	c.mu.Lock()
	c.activeTasks--
	if c.activeTasks == 0 {
		c.idleCond.Broadcast()
	}
	c.mu.Unlock()
	c.wg.Done()
}

// Stop cancels all background work and waits for goroutines to finish.
func (c *NavStatusController) Stop() {
	c.mu.Lock()
	c.stopped = true
	cancelExport := c.exportCancel
	c.exportCancel = nil
	c.exportActive = false
	c.exportURI = ""
	c.mu.Unlock()

	if cancelExport != nil {
		cancelExport()
	}
	c.cancel()
	c.wg.Wait()
}

func (c *NavStatusController) isStopped() bool {
	c.mu.Lock()
	stopped := c.stopped
	c.mu.Unlock()
	return stopped
}

func navDBConfigured(cfg config.FinsqlConfig) bool {
	return strings.TrimSpace(cfg.ServerName) != "" && strings.TrimSpace(cfg.Database) != ""
}

func navDBKey(cfg config.FinsqlConfig) string {
	return strings.ToLower(strings.TrimSpace(cfg.ServerName)) + "\x00" + strings.ToLower(strings.TrimSpace(cfg.Database))
}

func canonicalNavObjectKey(objType string, objID int) (finsql.ObjectKey, bool) {
	id, ok := finsql.NAVIntFromObjectType(objType)
	if !ok || objID <= 0 {
		return finsql.ObjectKey{}, false
	}
	canon, ok := finsql.ObjectTypeFromNAVInt(id)
	if !ok {
		return finsql.ObjectKey{}, false
	}
	return finsql.ObjectKey{Type: canon, ID: objID}, true
}

func normalizeRowVersion(rv string) string {
	return strings.ToUpper(strings.TrimSpace(rv))
}

func navDiskHashKey(k navHashKey) string {
	b, _ := json.Marshal([]any{k.dbKey, k.objType, k.objID, k.rowVersion})
	return string(b)
}

func parseNavDiskHashKey(raw string) (navHashKey, bool) {
	var parts []json.RawMessage
	if err := json.Unmarshal([]byte(raw), &parts); err != nil || len(parts) != 4 {
		return navHashKey{}, false
	}
	var dbKey, objType, rv string
	var objID int
	if err := json.Unmarshal(parts[0], &dbKey); err != nil {
		return navHashKey{}, false
	}
	if err := json.Unmarshal(parts[1], &objType); err != nil {
		return navHashKey{}, false
	}
	if err := json.Unmarshal(parts[2], &objID); err != nil {
		return navHashKey{}, false
	}
	if err := json.Unmarshal(parts[3], &rv); err != nil {
		return navHashKey{}, false
	}
	okKey, ok := canonicalNavObjectKey(objType, objID)
	if !ok || dbKey == "" || normalizeRowVersion(rv) == "" {
		return navHashKey{}, false
	}
	return navHashKey{
		dbKey:      dbKey,
		objType:    okKey.Type,
		objID:      okKey.ID,
		rowVersion: normalizeRowVersion(rv),
	}, true
}

func (c *NavStatusController) resolveDocTarget(snap DocumentSnapshot) navDocTarget {
	key := CanonicalURI(snap.URI)
	objType, objID, ok := parseFinsqlHeader(snap.Text)
	if !ok {
		return navDocTarget{uri: snap.URI, key: key}
	}
	objKey, ok := canonicalNavObjectKey(objType, objID)
	if !ok {
		return navDocTarget{uri: snap.URI, key: key}
	}
	loaded := c.srv.resolveLoadedConfig(snap)
	cfg := config.DefaultFinsql()
	lang := config.DefaultLanguage
	if loaded.Config != nil {
		cfg = loaded.Config.Finsql
		lang = loaded.Config.LanguageValue()
	}
	if !navDBConfigured(cfg) {
		return navDocTarget{
			uri:         snap.URI,
			key:         key,
			objKey:      objKey,
			validObject: true,
			configured:  false,
		}
	}
	baseDir := finsqlBaseDir(loaded.ConfigDir, c.srv.workspaceFolderForPathOrDefault(snap.Path), snap.Path)
	return navDocTarget{
		uri:         snap.URI,
		key:         key,
		baseDir:     baseDir,
		cfg:         cfg,
		lockCfg:     navlock.Profile(cfg, loaded.Config.NavSync),
		lang:        lang,
		dbKey:       navDBKey(cfg),
		objKey:      objKey,
		validObject: true,
		configured:  true,
	}
}

func (c *NavStatusController) spawn(fn func()) bool {
	c.mu.Lock()
	if c.stopped {
		c.mu.Unlock()
		return false
	}
	c.activeTasks++
	c.wg.Add(1)
	c.mu.Unlock()
	go func() {
		defer c.taskDone()
		fn()
	}()
	return true
}

// OnDidOpen schedules a non-blocking status refresh for a newly opened document.
func (c *NavStatusController) OnDidOpen(snap DocumentSnapshot) {
	if c.isStopped() {
		return
	}
	target := c.resolveDocTarget(snap)
	if !target.validObject || !target.configured {
		return
	}
	c.spawn(func() {
		c.refreshDocument(c.ctx, snap.URI, false, false)
	})
}

// OnDidChange updates syncState strictly from the in-memory rowversion hash
// cache without touching SQL Server or finsql.exe.
func (c *NavStatusController) OnDidChange(snap DocumentSnapshot) {
	if c.isStopped() {
		return
	}
	key := CanonicalURI(snap.URI)
	objType, objID, validHeader := parseFinsqlHeader(snap.Text)
	var objKey finsql.ObjectKey
	if validHeader {
		objKey, validHeader = canonicalNavObjectKey(objType, objID)
	}

	c.mu.Lock()
	state := c.docStates[key]
	if state == nil {
		c.mu.Unlock()
		return
	}
	if !validHeader || state.objKey != objKey {
		delete(c.docStates, key)
		c.mu.Unlock()
		return
	}
	if !state.hasDBResult || state.offline || state.status == nil {
		c.mu.Unlock()
		return
	}
	rv := normalizeRowVersion(state.status.RowVersion)
	if rv == "" {
		c.mu.Unlock()
		return
	}
	hKey := navHashKey{
		dbKey:      state.dbKey,
		objType:    state.objKey.Type,
		objID:      state.objKey.ID,
		rowVersion: rv,
	}
	dbHash, hasHash := c.hashes[hKey]
	prev := state.notification
	c.mu.Unlock()

	if !hasHash {
		return
	}
	repoHash, err := finsql.NormalizedObjectHash(snap.Text)
	newSync := "unknown"
	if err == nil {
		if repoHash == dbHash {
			newSync = "match"
		} else {
			newSync = "diff"
		}
	}
	if prev.SyncState == newSync {
		return
	}
	prev.SyncState = newSync
	prev.URI = snap.URI

	c.mu.Lock()
	if cur := c.docStates[key]; cur != nil && cur.objKey == objKey && cur.status != nil && normalizeRowVersion(cur.status.RowVersion) == rv {
		cur.uri = snap.URI
		cur.notification = prev
		cur.hasNotified = true
	} else {
		c.mu.Unlock()
		return
	}
	stopped := c.stopped
	c.mu.Unlock()

	if stopped {
		return
	}
	c.notifyStatus(prev)
}

// OnDidClose clears the active document state and cancels its pending export.
func (c *NavStatusController) OnDidClose(uriKey string) {
	c.mu.Lock()
	delete(c.docStates, uriKey)
	var cancelExport context.CancelFunc
	if c.activeURI == uriKey {
		c.activeURI = ""
	}
	if c.exportActive && c.exportURI == uriKey {
		cancelExport = c.exportCancel
		c.exportCancel = nil
		c.exportActive = false
		c.exportURI = ""
	}
	c.mu.Unlock()

	if cancelExport != nil {
		cancelExport()
	}
}

// OnFocus records uri as the active document and schedules a non-blocking
// status refresh (and lazy export if its rowversion hash is not yet cached).
func (c *NavStatusController) OnFocus(uri string) {
	if c.isStopped() || strings.TrimSpace(uri) == "" {
		return
	}
	key := CanonicalURI(uri)
	c.mu.Lock()
	var cancelExport context.CancelFunc
	if c.exportActive && c.exportURI != key {
		cancelExport = c.exportCancel
		c.exportCancel = nil
		c.exportActive = false
		c.exportURI = ""
	}
	c.activeURI = key
	c.mu.Unlock()

	if cancelExport != nil {
		cancelExport()
	}

	snap, ok := c.srv.Documents().Get(uri)
	if !ok {
		return
	}
	target := c.resolveDocTarget(snap)
	if !target.validObject || !target.configured {
		return
	}
	c.spawn(func() {
		c.refreshDocument(c.ctx, snap.URI, false, false)
	})
}

// OnFinsqlCompleted triggers an asynchronous forced SQL refresh after a
// finsql compile finishes or an external result JSON file is loaded.
func (c *NavStatusController) OnFinsqlCompleted(uri string) {
	c.OnFinsqlCompletedWithExport(uri, nil)
}

// OnFinsqlCompletedWithExport is OnFinsqlCompleted for a compileOnSave that
// also exported the object. postExport, when non-nil, supplies the DB hash
// for the refreshed rowversion, so no lazy export is started.
func (c *NavStatusController) OnFinsqlCompletedWithExport(uri string, postExport *navPostCompileExport) {
	if c.isStopped() || strings.TrimSpace(uri) == "" {
		return
	}
	snap, ok := c.srv.Documents().Get(uri)
	if !ok {
		return
	}
	target := c.resolveDocTarget(snap)
	if !target.validObject || !target.configured {
		return
	}
	c.spawn(func() {
		c.refreshAfterFinsql(c.ctx, snap.URI, postExport)
	})
}

// refreshAfterFinsql force-refreshes the SQL status of uri and publishes it to
// the open documents of the same database.
func (c *NavStatusController) refreshAfterFinsql(ctx context.Context, uri string, postExport *navPostCompileExport) {
	snap, ok := c.srv.Documents().Get(uri)
	if !ok {
		return
	}
	target := c.resolveDocTarget(snap)
	if !target.validObject || !target.configured {
		return
	}
	c.clearExportErrorsForObject(target.dbKey, target.objKey)
	dbRes, err := c.fetchDBStatus(ctx, target.dbKey, target.cfg, true)
	if err != nil {
		return
	}
	c.cacheCompiledExport(target, postExport, dbRes)
	c.publishForDB(target.dbKey, target.key, false, dbRes, postExport)
}

// cacheCompiledExport stores the export hash of a compileOnSave under the
// rowversion that the compilation left in the database.
func (c *NavStatusController) cacheCompiledExport(target navDocTarget, postExport *navPostCompileExport, dbRes navDBResult) {
	if postExport == nil || postExport.dbHash == "" || postExport.objKey != target.objKey || dbRes.offline {
		return
	}
	st, found := dbRes.objects[target.objKey]
	if !found {
		return
	}
	rv := normalizeRowVersion(st.RowVersion)
	if rv == "" {
		return
	}
	c.saveHash(target.baseDir, navHashKey{
		dbKey:      target.dbKey,
		objType:    target.objKey.Type,
		objID:      target.objKey.ID,
		rowVersion: rv,
	}, postExport.dbHash)
}

// ResetAndRefresh clears cached DB statuses and re-evaluates open documents
// after .prereviewcal.json configuration reloads. Documents are grouped by
// database so each navDBKey is queried once; each open document then gets one
// status notification.
func (c *NavStatusController) ResetAndRefresh(snaps []DocumentSnapshot) {
	c.mu.Lock()
	c.dbCaches = make(map[string]*navDBCache)
	c.exportErrors = make(map[navHashKey]string)
	c.docStates = make(map[string]*navDocState)
	cancelExport := c.exportCancel
	c.exportCancel = nil
	c.exportActive = false
	c.exportURI = ""
	c.mu.Unlock()

	if cancelExport != nil {
		cancelExport()
	}
	if c.isStopped() {
		return
	}

	var groups []*navResetGroup
	groupByDB := make(map[string]*navResetGroup)
	for _, snap := range snaps {
		target := c.resolveDocTarget(snap)
		if !target.validObject || !target.configured {
			c.notifyStatus(NavObjectStatusNotification{
				URI:        snap.URI,
				Configured: false,
				State:      "offline",
			})
			continue
		}
		g := groupByDB[target.dbKey]
		if g == nil {
			g = &navResetGroup{dbKey: target.dbKey, cfg: target.cfg}
			groupByDB[target.dbKey] = g
			groups = append(groups, g)
		}
		g.uris = append(g.uris, snap.URI)
	}

	if len(groups) == 0 {
		return
	}
	c.spawn(func() {
		for _, g := range groups {
			dbRes, err := c.fetchDBStatus(c.ctx, g.dbKey, g.cfg, true)
			if err != nil {
				return
			}
			// Recheck only this group's documents after the SQL round trip.
			// A document may have closed or switched databases in the meantime.
			for _, uri := range g.uris {
				if c.ctx.Err() != nil {
					return
				}
				snap, ok := c.srv.Documents().Get(uri)
				if !ok {
					continue
				}
				target := c.resolveDocTarget(snap)
				if target.configured && target.dbKey == g.dbKey {
					c.evaluateAndPublish(target, snap, dbRes, false)
				}
			}
		}
	})
}

// CachedStatus returns the last published notification for uri, if any.
func (c *NavStatusController) CachedStatus(uri string) (NavObjectStatusNotification, bool) {
	key := CanonicalURI(uri)
	c.mu.Lock()
	defer c.mu.Unlock()
	state := c.docStates[key]
	if state == nil || !state.hasNotified {
		return NavObjectStatusNotification{}, false
	}
	return state.notification, true
}

// HandleRefreshCommand handles workspace/executeCommand for
// CommandNavRefreshStatus. It accepts an optional document URI argument (as a
// string or {"uri": "..."}); when omitted it uses the active document URI.
func (c *NavStatusController) HandleRefreshCommand(ctx context.Context, args []json.RawMessage) (any, error) {
	uri, err := navCommandURI(args, "refreshStatus")
	if err != nil {
		return nil, &ResponseError{Code: CodeInvalidParams, Message: err.Error()}
	}
	if uri == "" {
		c.mu.Lock()
		uri = c.activeURI
		c.mu.Unlock()
	}
	if uri == "" {
		return nil, nil
	}
	if err := c.refreshDocument(ctx, uri, true, true); err != nil {
		return nil, err
	}
	return nil, nil
}

// HandleExportToFileCommand handles workspace/executeCommand for
// CommandNavExportToFile. It accepts a document URI argument (as a string or
// {"uri": "..."}) and writes the exported object atomically to disk.
func (c *NavStatusController) HandleExportToFileCommand(ctx context.Context, args []json.RawMessage) (any, error) {
	uri, err := navCommandURI(args, "exportToFile")
	if err != nil {
		return nil, &ResponseError{Code: CodeInvalidParams, Message: err.Error()}
	}
	if uri == "" {
		return nil, &ResponseError{Code: CodeInvalidParams, Message: "exportToFile: missing uri"}
	}
	return c.ExportObjectForURI(ctx, uri, true)
}

// ExportObjectForURI exports the NAV object corresponding to the open document
// at uri. When writeToDisk is true, the cleaned UTF-8 object text is written
// atomically to snap.Path and syncState is immediately updated to "match" for
// the cached rowVersion without triggering didSave compilation.
func (c *NavStatusController) ExportObjectForURI(ctx context.Context, uri string, writeToDisk bool) (NavExportObjectResult, error) {
	if ctx == nil {
		ctx = c.ctx
	}
	snap, ok := c.srv.Documents().Get(uri)
	if !ok {
		return NavExportObjectResult{}, &ResponseError{Code: CodeInvalidParams, Message: "document is not open: " + uri}
	}
	target := c.resolveDocTarget(snap)
	if !target.validObject {
		return NavExportObjectResult{}, &ResponseError{Code: CodeInvalidParams, Message: "document has no valid OBJECT header: " + uri}
	}
	if !target.configured {
		return NavExportObjectResult{}, &ResponseError{Code: CodeInvalidParams, Message: "NAV database is not configured in finsql settings"}
	}
	if writeToDisk && strings.TrimSpace(snap.Path) == "" {
		return NavExportObjectResult{}, &ResponseError{Code: CodeInvalidParams, Message: "document has no file path on disk: " + uri}
	}

	release, err := c.srv.finsql.AcquireOpSem(ctx)
	if err != nil {
		return NavExportObjectResult{}, err
	}
	defer release()

	// Lock the database for the whole export and the worktree when the
	// operation replaces the document on disk.
	worktree := ""
	if writeToDisk {
		worktree = navLockWorktree(target.baseDir, snap.Path)
	}
	releaseLock, err := navlock.Acquire(ctx, target.lockCfg, worktree)
	if err != nil {
		return NavExportObjectResult{}, &ResponseError{Code: CodeInternalError, Message: err.Error()}
	}
	defer releaseLock()

	c.mu.Lock()
	exportFn := c.exportFn
	c.mu.Unlock()

	exported, err := exportFn(ctx, target.cfg, target.lang, target.baseDir, target.objKey.Type, target.objKey.ID)
	if err != nil {
		return NavExportObjectResult{}, &ResponseError{Code: CodeInternalError, Message: err.Error()}
	}
	dbHash, err := finsql.NormalizedObjectHash(exported)
	if err != nil {
		return NavExportObjectResult{}, &ResponseError{Code: CodeInternalError, Message: err.Error()}
	}

	if writeToDisk {
		if err := writeFileAtomic(snap.Path, []byte(exported)); err != nil {
			return NavExportObjectResult{}, &ResponseError{Code: CodeInternalError, Message: err.Error()}
		}
		c.srv.finsql.ClearAutoExportGuard(target.key)
	}

	var rv string
	c.mu.Lock()
	if st := c.docStates[target.key]; st != nil && !st.offline && st.status != nil && st.objKey == target.objKey {
		rv = normalizeRowVersion(st.status.RowVersion)
	}
	if rv == "" {
		if entry := c.dbCaches[target.dbKey]; entry != nil && entry.hasData {
			if st, found := entry.objects[target.objKey]; found {
				rv = normalizeRowVersion(st.RowVersion)
			}
		}
	}
	c.mu.Unlock()

	if rv != "" {
		hashKey := navHashKey{
			dbKey:      target.dbKey,
			objType:    target.objKey.Type,
			objID:      target.objKey.ID,
			rowVersion: rv,
		}
		c.saveHash(target.baseDir, hashKey, dbHash)
		if writeToDisk {
			c.publishMatchSync(target, snap.URI, hashKey)
		} else {
			c.publishUpdatedSync(target, hashKey, dbHash)
		}
	}

	return NavExportObjectResult{
		URI:        snap.URI,
		ObjectType: target.objKey.Type,
		ObjectID:   target.objKey.ID,
		Text:       exported,
		Hash:       dbHash,
		RowVersion: rv,
		Written:    writeToDisk,
	}, nil
}

func (c *NavStatusController) publishMatchSync(target navDocTarget, uri string, hashKey navHashKey) {
	c.mu.Lock()
	if c.stopped {
		c.mu.Unlock()
		return
	}
	state := c.docStates[target.key]
	if state == nil || state.offline || state.status == nil ||
		state.objKey != target.objKey ||
		normalizeRowVersion(state.status.RowVersion) != hashKey.rowVersion {
		c.mu.Unlock()
		return
	}
	notif := state.notification
	notif.URI = uri
	notif.SyncState = "match"
	state.notification = notif
	state.hasNotified = true
	c.mu.Unlock()

	c.notifyStatus(notif)
}

func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".prereviewcal-export-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = os.Remove(tmpName)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		cleanup()
		return err
	}
	return nil
}

func navCommandURI(args []json.RawMessage, command string) (string, error) {
	if len(args) == 0 {
		return "", nil
	}
	trimmed := strings.TrimSpace(string(args[0]))
	if trimmed == "" || trimmed == "null" {
		return "", nil
	}
	var uri string
	if err := json.Unmarshal(args[0], &uri); err == nil {
		return strings.TrimSpace(uri), nil
	}
	var obj struct {
		URI string `json:"uri"`
	}
	if err := json.Unmarshal(args[0], &obj); err != nil {
		return "", fmt.Errorf("%s command argument must be a URI string or {\"uri\": ...}", command)
	}
	return strings.TrimSpace(obj.URI), nil
}

func (c *NavStatusController) refreshDocument(ctx context.Context, uri string, force bool, allowExportForTarget bool) error {
	if ctx == nil {
		ctx = c.ctx
	}
	snap, ok := c.srv.Documents().Get(uri)
	if !ok {
		return nil
	}
	target := c.resolveDocTarget(snap)
	if !target.validObject || !target.configured {
		return nil
	}

	if force {
		c.clearExportErrorsForObject(target.dbKey, target.objKey)
	}

	dbRes, err := c.fetchDBStatus(ctx, target.dbKey, target.cfg, force)
	if err != nil {
		return err
	}

	if force {
		c.publishForDB(target.dbKey, target.key, allowExportForTarget, dbRes, nil)
		return nil
	}
	c.evaluateAndPublish(target, snap, dbRes, allowExportForTarget)
	return nil
}

func (c *NavStatusController) clearExportErrorsForObject(dbKey string, objKey finsql.ObjectKey) {
	c.mu.Lock()
	for k := range c.exportErrors {
		if k.dbKey == dbKey && k.objType == objKey.Type && k.objID == objKey.ID {
			delete(c.exportErrors, k)
		}
	}
	c.mu.Unlock()
}

func (c *NavStatusController) fetchDBStatus(ctx context.Context, dbKey string, cfg config.FinsqlConfig, force bool) (navDBResult, error) {
	for {
		c.mu.Lock()
		if c.stopped {
			c.mu.Unlock()
			return navDBResult{}, c.ctx.Err()
		}
		entry := c.dbCaches[dbKey]
		if entry == nil {
			entry = &navDBCache{}
			c.dbCaches[dbKey] = entry
		}
		if entry.inFlight != nil {
			flight := entry.inFlight
			c.mu.Unlock()
			select {
			case <-flight.done:
			case <-ctx.Done():
				return navDBResult{}, ctx.Err()
			case <-c.ctx.Done():
				return navDBResult{}, c.ctx.Err()
			}
			c.mu.Lock()
			res, ok := navDBResultFromCacheLocked(entry)
			c.mu.Unlock()
			if ok {
				return res, nil
			}
			// Flight was cancelled without populating cache; retry or abort if stopped.
			if c.ctx.Err() != nil {
				return navDBResult{}, c.ctx.Err()
			}
			continue
		}

		now := c.now()
		if !force {
			if entry.lastErr != "" && now.Sub(entry.failedAt) < c.offlineBackoff {
				res := navDBResult{
					checkedAt: entry.failedAt,
					offline:   true,
					errMsg:    entry.lastErr,
				}
				c.mu.Unlock()
				return res, nil
			}
			if entry.hasData && now.Sub(entry.fetchedAt) < c.ttl {
				res := navDBResult{
					objects:   entry.objects,
					checkedAt: entry.fetchedAt,
				}
				c.mu.Unlock()
				return res, nil
			}
		}

		flight := &navDBFlight{done: make(chan struct{})}
		entry.inFlight = flight
		queryFn := c.queryFn
		c.mu.Unlock()

		// Use the controller context so cancelling one caller does not poison
		// other single-flight waiters.
		objects, err := queryFn(c.ctx, cfg)
		if err != nil {
			if c.ctx.Err() != nil {
				c.mu.Lock()
				if entry.inFlight == flight {
					entry.inFlight = nil
				}
				close(flight.done)
				c.mu.Unlock()
				return navDBResult{}, c.ctx.Err()
			}
			now = c.now()
			c.mu.Lock()
			entry.lastErr = err.Error()
			entry.failedAt = now
			entry.hasData = false
			entry.objects = nil
			if entry.inFlight == flight {
				entry.inFlight = nil
			}
			close(flight.done)
			c.mu.Unlock()
			return navDBResult{
				checkedAt: now,
				offline:   true,
				errMsg:    err.Error(),
			}, nil
		}

		normalized := normalizeStatusMap(objects)
		now = c.now()
		c.mu.Lock()
		entry.objects = normalized
		entry.hasData = true
		entry.fetchedAt = now
		entry.lastErr = ""
		entry.failedAt = time.Time{}
		if entry.inFlight == flight {
			entry.inFlight = nil
		}
		close(flight.done)
		c.mu.Unlock()
		return navDBResult{
			objects:   normalized,
			checkedAt: now,
		}, nil
	}
}

func navDBResultFromCacheLocked(entry *navDBCache) (navDBResult, bool) {
	if entry.lastErr != "" {
		return navDBResult{
			checkedAt: entry.failedAt,
			offline:   true,
			errMsg:    entry.lastErr,
		}, true
	}
	if entry.hasData {
		return navDBResult{
			objects:   entry.objects,
			checkedAt: entry.fetchedAt,
		}, true
	}
	return navDBResult{}, false
}

func normalizeStatusMap(in map[finsql.ObjectKey]finsql.ObjectStatus) map[finsql.ObjectKey]finsql.ObjectStatus {
	out := make(map[finsql.ObjectKey]finsql.ObjectStatus, len(in))
	for k, st := range in {
		canonKey, ok := canonicalNavObjectKey(k.Type, k.ID)
		if !ok {
			continue
		}
		st.Type = canonKey.Type
		st.ID = canonKey.ID
		st.RowVersion = normalizeRowVersion(st.RowVersion)
		out[canonKey] = st
	}
	return out
}

// publishForDB evaluates the open documents bound to dbKey against dbRes and
// reports whether any notification was published. Documents are read after the
// query returns, so documents closed or moved to another database meanwhile are
// skipped. postExport applies only to the document targetKey.
func (c *NavStatusController) publishForDB(dbKey, targetKey string, allowExportForTarget bool, dbRes navDBResult, postExport *navPostCompileExport) bool {
	published := false
	snaps := c.srv.Documents().snapshots()
	for _, snap := range snaps {
		if c.isStopped() {
			return published
		}
		target := c.resolveDocTarget(snap)
		if !target.validObject || !target.configured || target.dbKey != dbKey {
			continue
		}
		allowExport := allowExportForTarget && target.key == targetKey
		var post *navPostCompileExport
		if target.key == targetKey {
			post = postExport
		}
		if c.evaluateAndPublishAfterExport(target, snap, dbRes, allowExport, post) {
			published = true
		}
	}
	return published
}

// navDocOpenLocked reports whether uri is still open. Callers hold c.mu;
// DocumentStore never calls back into the controller, so this lock order is safe.
func (c *NavStatusController) navDocOpenLocked(uri string) bool {
	_, ok := c.srv.Documents().Get(uri)
	return ok
}

// evaluateAndPublish publishes the status of one document and reports whether a
// notification was sent.
func (c *NavStatusController) evaluateAndPublish(target navDocTarget, snap DocumentSnapshot, dbRes navDBResult, allowExportForTarget bool) bool {
	return c.evaluateAndPublishAfterExport(target, snap, dbRes, allowExportForTarget, nil)
}

// evaluateAndPublishAfterExport is evaluateAndPublish for a document whose
// compileOnSave export may be pending in postExport. When that export wrote the
// DB text to disk and the buffer still holds the compiled text, the document is
// reported as "match" before the editor reloads the file.
func (c *NavStatusController) evaluateAndPublishAfterExport(target navDocTarget, snap DocumentSnapshot, dbRes navDBResult, allowExportForTarget bool, postExport *navPostCompileExport) bool {
	if c.isStopped() {
		return false
	}
	c.ensureDiskCacheLoaded(target.baseDir)

	var (
		statusPtr   *finsql.ObjectStatus
		notif       NavObjectStatusNotification
		hashKey     navHashKey
		spawnExport bool
		prevCancel  context.CancelFunc
		expCtx      context.Context
		expCancel   context.CancelFunc
		expGen      uint64
		exportFn    NavObjectExportFunc
	)

	checkedAt := ""
	if !dbRes.checkedAt.IsZero() {
		checkedAt = dbRes.checkedAt.UTC().Format(time.RFC3339)
	}

	if dbRes.offline {
		notif = NavObjectStatusNotification{
			URI:        snap.URI,
			Configured: true,
			State:      "offline",
			ObjectType: target.objKey.Type,
			ObjectID:   target.objKey.ID,
			Error:      dbRes.errMsg,
			CheckedAt:  checkedAt,
		}
		c.mu.Lock()
		if c.stopped || !c.navDocOpenLocked(snap.URI) {
			c.mu.Unlock()
			return false
		}
		c.docStates[target.key] = &navDocState{
			uri:          snap.URI,
			baseDir:      target.baseDir,
			dbKey:        target.dbKey,
			objKey:       target.objKey,
			status:       nil,
			hasDBResult:  true,
			offline:      true,
			notification: notif,
			hasNotified:  true,
		}
		c.mu.Unlock()
	} else if st, found := dbRes.objects[target.objKey]; !found {
		notif = NavObjectStatusNotification{
			URI:        snap.URI,
			Configured: true,
			State:      "not_in_db",
			ObjectType: target.objKey.Type,
			ObjectID:   target.objKey.ID,
			CheckedAt:  checkedAt,
		}
		c.mu.Lock()
		if c.stopped || !c.navDocOpenLocked(snap.URI) {
			c.mu.Unlock()
			return false
		}
		c.docStates[target.key] = &navDocState{
			uri:          snap.URI,
			baseDir:      target.baseDir,
			dbKey:        target.dbKey,
			objKey:       target.objKey,
			status:       nil,
			hasDBResult:  true,
			offline:      false,
			notification: notif,
			hasNotified:  true,
		}
		c.mu.Unlock()
	} else {
		stCopy := st
		statusPtr = &stCopy
		compiled := st.Compiled
		modified := st.Modified
		locked := st.Locked
		state := "ok"
		if !st.Compiled {
			state = "uncompiled"
		}

		rv := normalizeRowVersion(st.RowVersion)
		hashKey = navHashKey{
			dbKey:      target.dbKey,
			objType:    target.objKey.Type,
			objID:      target.objKey.ID,
			rowVersion: rv,
		}
		repoHash, repoHashErr := finsql.NormalizedObjectHash(snap.Text)

		// Atomically inspect hash/error/in-flight export state, update docStates,
		// and claim the export slot so concurrent didOpen/navFocus goroutines
		// never launch duplicate exports or regress SyncState to "checking".
		c.mu.Lock()
		if c.stopped || !c.navDocOpenLocked(snap.URI) {
			c.mu.Unlock()
			return false
		}
		isActive := c.activeURI == target.key || allowExportForTarget
		dbHash, hasHash := "", false
		hasErr := false
		if rv != "" {
			dbHash, hasHash = c.hashes[hashKey]
			_, hasErr = c.exportErrors[hashKey]
		}

		syncState := "unknown"
		if hasHash {
			if postExport != nil && postExport.wroteToDisk && postExport.objKey == target.objKey &&
				snap.Version == postExport.compileSnap.Version && snap.Text == postExport.compileSnap.Text {
				syncState = "match"
			} else if repoHashErr == nil {
				if repoHash == dbHash {
					syncState = "match"
				} else {
					syncState = "diff"
				}
			}
		} else if isActive && rv != "" && !hasErr {
			syncState = "checking"
			if !(c.exportActive && c.exportKey == hashKey && c.exportURI == target.key) {
				prevCancel = c.exportCancel
				expCtx, expCancel = context.WithCancel(c.ctx)
				c.exportGen++
				expGen = c.exportGen
				c.exportCancel = expCancel
				c.exportKey = hashKey
				c.exportURI = target.key
				c.exportActive = true
				exportFn = c.exportFn
				c.activeTasks++
				c.wg.Add(1)
				spawnExport = true
			}
		}

		notif = NavObjectStatusNotification{
			URI:         snap.URI,
			Configured:  true,
			State:       state,
			ObjectType:  target.objKey.Type,
			ObjectID:    target.objKey.ID,
			Compiled:    &compiled,
			Modified:    &modified,
			Locked:      &locked,
			LockedBy:    st.LockedBy,
			VersionList: st.VersionList,
			DBDate:      st.Date,
			DBTime:      st.Time,
			SyncState:   syncState,
			CheckedAt:   checkedAt,
		}
		c.docStates[target.key] = &navDocState{
			uri:          snap.URI,
			baseDir:      target.baseDir,
			dbKey:        target.dbKey,
			objKey:       target.objKey,
			status:       statusPtr,
			hasDBResult:  true,
			offline:      false,
			notification: notif,
			hasNotified:  true,
		}
		c.mu.Unlock()
	}

	if prevCancel != nil {
		prevCancel()
	}

	c.notifyStatus(notif)

	if spawnExport {
		c.runLazyExport(expCtx, expCancel, expGen, exportFn, target, hashKey)
	}
	return true
}

func (c *NavStatusController) runLazyExport(expCtx context.Context, cancel context.CancelFunc, gen uint64, exportFn NavObjectExportFunc, target navDocTarget, hashKey navHashKey) {
	go func() {
		defer c.taskDone()
		var completed bool
		defer func() {
			cancel()
			c.mu.Lock()
			if c.exportGen == gen {
				c.exportCancel = nil
				c.exportActive = false
				c.exportURI = ""
			}
			var resetNotif *NavObjectStatusNotification
			if !completed && !c.stopped {
				if st := c.docStates[target.key]; st != nil &&
					st.status != nil &&
					st.objKey == target.objKey &&
					normalizeRowVersion(st.status.RowVersion) == hashKey.rowVersion &&
					st.notification.SyncState == "checking" {
					notif := st.notification
					notif.SyncState = "unknown"
					st.notification = notif
					resetNotif = &notif
				}
			}
			c.mu.Unlock()
			if resetNotif != nil {
				c.notifyStatus(*resetNotif)
			}
		}()

		release, err := c.srv.finsql.AcquireOpSem(expCtx)
		if err != nil {
			return
		}
		defer release()

		// Serialize with NAV Sync/CLI/MCP writers, following the same
		// opSem -> navlock order as ExportObjectForURI and compileDocument.
		lockCfg := target.lockCfg
		if lockCfg.ServerName == "" && lockCfg.Database == "" {
			lockCfg = target.cfg
		}
		releaseLock, err := navlock.Acquire(expCtx, lockCfg, "")
		if err != nil {
			return
		}
		defer releaseLock()

		if expCtx.Err() != nil {
			return
		}
		exported, err := exportFn(expCtx, target.cfg, target.lang, target.baseDir, target.objKey.Type, target.objKey.ID)
		if expCtx.Err() != nil {
			return
		}
		if err != nil {
			completed = true
			c.handleExportFailure(target, hashKey, err)
			return
		}
		dbHash, err := finsql.NormalizedObjectHash(exported)
		if err != nil {
			completed = true
			c.handleExportFailure(target, hashKey, err)
			return
		}

		completed = true
		c.saveHash(target.baseDir, hashKey, dbHash)
		c.publishUpdatedSync(target, hashKey, dbHash)
	}()
}

func (c *NavStatusController) handleExportFailure(target navDocTarget, hashKey navHashKey, err error) {
	c.srv.log.Debug("lsp nav object export failed", "object", fmt.Sprintf("%s %d", target.objKey.Type, target.objKey.ID), "err", err)

	c.mu.Lock()
	if c.stopped {
		c.mu.Unlock()
		return
	}
	c.exportErrors[hashKey] = err.Error()
	state := c.docStates[target.key]
	if state == nil || state.offline || state.status == nil ||
		state.objKey != target.objKey ||
		normalizeRowVersion(state.status.RowVersion) != hashKey.rowVersion {
		c.mu.Unlock()
		return
	}
	notif := state.notification
	notif.SyncState = "unknown"
	state.notification = notif
	state.hasNotified = true
	c.mu.Unlock()

	c.notifyStatus(notif)
}

func (c *NavStatusController) publishUpdatedSync(target navDocTarget, hashKey navHashKey, dbHash string) {
	snap, ok := c.srv.Documents().Get(target.uri)
	if !ok {
		return
	}
	syncState := "unknown"
	if repoHash, err := finsql.NormalizedObjectHash(snap.Text); err == nil {
		if repoHash == dbHash {
			syncState = "match"
		} else {
			syncState = "diff"
		}
	}

	c.mu.Lock()
	if c.stopped {
		c.mu.Unlock()
		return
	}
	state := c.docStates[target.key]
	if state == nil || state.offline || state.status == nil ||
		state.objKey != target.objKey ||
		normalizeRowVersion(state.status.RowVersion) != hashKey.rowVersion {
		c.mu.Unlock()
		return
	}
	notif := state.notification
	notif.URI = snap.URI
	notif.SyncState = syncState
	state.notification = notif
	state.hasNotified = true
	c.mu.Unlock()

	c.notifyStatus(notif)
}

func (c *NavStatusController) notifyStatus(notif NavObjectStatusNotification) {
	if c.isStopped() {
		return
	}
	if err := c.srv.Notify(NotificationNavObjectStatus, notif); err != nil {
		c.srv.log.Error("lsp nav status notification failed", "uri", notif.URI, "err", err)
	}
}

func navStatusCachePath(baseDir string) string {
	return filepath.Join(baseDir, ".prereviewcal", navStatusCacheFileName)
}

func (c *NavStatusController) ensureDiskCacheLoaded(baseDir string) {
	if strings.TrimSpace(baseDir) == "" {
		return
	}
	norm := normalizedPathKey(baseDir)
	c.mu.Lock()
	if c.loadedDirs[norm] {
		c.mu.Unlock()
		return
	}
	c.mu.Unlock()

	c.diskMu.Lock()
	defer c.diskMu.Unlock()

	c.mu.Lock()
	if c.loadedDirs[norm] {
		c.mu.Unlock()
		return
	}
	c.mu.Unlock()

	entries := readNavDiskCache(baseDir, c.srv.log)

	c.mu.Lock()
	c.loadedDirs[norm] = true
	if len(entries) > 0 {
		if c.dirHashes[norm] == nil {
			c.dirHashes[norm] = make(map[navHashKey]string, len(entries))
		}
		for k, h := range entries {
			if _, exists := c.hashes[k]; !exists {
				c.hashes[k] = h
			}
			if _, exists := c.dirHashes[norm][k]; !exists {
				c.dirHashes[norm][k] = h
			}
		}
	}
	c.mu.Unlock()
}

func (c *NavStatusController) saveHash(baseDir string, k navHashKey, hash string) {
	c.ensureDiskCacheLoaded(baseDir)

	norm := normalizedPathKey(baseDir)
	c.mu.Lock()
	delete(c.exportErrors, k)
	c.hashes[k] = hash
	if strings.TrimSpace(baseDir) != "" {
		if c.dirHashes[norm] == nil {
			c.dirHashes[norm] = make(map[navHashKey]string)
		}
		c.dirHashes[norm][k] = hash
		c.loadedDirs[norm] = true
	}
	c.mu.Unlock()

	if strings.TrimSpace(baseDir) == "" {
		return
	}

	c.diskMu.Lock()
	defer c.diskMu.Unlock()

	c.mu.Lock()
	snapshot := make(map[string]string, len(c.dirHashes[norm]))
	for hk, hv := range c.dirHashes[norm] {
		snapshot[navDiskHashKey(hk)] = hv
	}
	c.mu.Unlock()

	if err := writeNavDiskCache(baseDir, snapshot); err != nil {
		c.srv.log.Debug("lsp nav status cache write failed", "baseDir", baseDir, "err", err)
	}
}

func readNavDiskCache(baseDir string, log *slog.Logger) map[navHashKey]string {
	path := navStatusCachePath(baseDir)
	data, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) && log != nil {
			log.Debug("lsp nav status cache read failed", "path", path, "err", err)
		}
		return nil
	}
	var dc navDiskCache
	if err := json.Unmarshal(data, &dc); err != nil {
		if log != nil {
			log.Debug("lsp nav status cache parse failed", "path", path, "err", err)
		}
		return nil
	}
	if dc.Version != navStatusCacheVersion || len(dc.Hashes) == 0 {
		return nil
	}
	out := make(map[navHashKey]string, len(dc.Hashes))
	for rawKey, hash := range dc.Hashes {
		k, ok := parseNavDiskHashKey(rawKey)
		if !ok || strings.TrimSpace(hash) == "" {
			continue
		}
		out[k] = hash
	}
	return out
}

func writeNavDiskCache(baseDir string, hashes map[string]string) error {
	dir := filepath.Join(baseDir, ".prereviewcal")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	payload, err := json.MarshalIndent(navDiskCache{
		Version: navStatusCacheVersion,
		Hashes:  hashes,
	}, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "nav-status-cache-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(payload); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	target := navStatusCachePath(baseDir)
	if err := os.Rename(tmpName, target); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

func (s *Server) handleNavFocus(_ context.Context, params json.RawMessage) error {
	var p NavFocusParams
	if err := json.Unmarshal(params, &p); err != nil {
		return fmt.Errorf("invalid navFocus params: %w", err)
	}
	if p.URI == "" {
		return fmt.Errorf("navFocus: missing uri")
	}
	if s.navStatus != nil {
		s.navStatus.OnFocus(p.URI)
	}
	return nil
}

func (s *Server) handleNavExportObject(ctx context.Context, params json.RawMessage) (any, error) {
	var p NavExportObjectParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, &ResponseError{Code: CodeInvalidParams, Message: "invalid navExportObject params: " + err.Error()}
	}
	p.URI = strings.TrimSpace(p.URI)
	if p.URI == "" {
		return nil, &ResponseError{Code: CodeInvalidParams, Message: "navExportObject: missing uri"}
	}
	if s.navStatus == nil {
		return nil, &ResponseError{Code: CodeInternalError, Message: "NAV status controller is unavailable"}
	}
	return s.navStatus.ExportObjectForURI(ctx, p.URI, false)
}
