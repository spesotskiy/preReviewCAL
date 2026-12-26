package lsp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"prereviewcal/internal/config"
	"prereviewcal/internal/finsql"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/navlock"
	"prereviewcal/internal/navsync"
	"prereviewcal/internal/textpos"
)

// CommandFinsqlCompile is the workspace/executeCommand identifier that
// compiles the NAV object of a document with finsql.exe.
const CommandFinsqlCompile = "prereviewcal.finsql.compile"

// CodeActionKindFinsqlCompile is the kind of the "Compile in NAV" code action.
const CodeActionKindFinsqlCompile = "source.compile.prereviewcal"

// DefaultFinsqlWatchInterval is the polling interval of StartWatch when the
// caller passes a non-positive interval.
const DefaultFinsqlWatchInterval = 500 * time.Millisecond

// DefaultFinsqlAutoExportEchoWindow is how long after an auto-export write a
// didSave that echoes the written text is ignored.
const DefaultFinsqlAutoExportEchoWindow = 5 * time.Second

const (
	finsqlCompileTitle = "Compile in NAV"
	finsqlSource       = "finsql"
)

var (
	finsqlHeaderRe     = regexp.MustCompile(`^OBJECT\s+(Table|Form|Report|Dataport|Codeunit|XMLport|MenuSuite|Page|Query)\s+(\d+)\s+(.+)$`)
	finsqlResultNameRe = regexp.MustCompile(`(?i)^(Table|Form|Report|Dataport|Codeunit|XMLport|MenuSuite|Page|Query)\d+\.json$`)
)

// LSPCommand is the LSP Command attached to a code action.
type LSPCommand struct {
	Title     string `json:"title"`
	Command   string `json:"command"`
	Arguments []any  `json:"arguments,omitempty"`
}

// ExecuteCommandParams is the params of workspace/executeCommand.
type ExecuteCommandParams struct {
	Command   string            `json:"command"`
	Arguments []json.RawMessage `json:"arguments,omitempty"`
}

// FinsqlCompileAction returns the "Compile in NAV" code action for snap. It
// is offered only when snap starts with a valid OBJECT header on line 0 and
// reqRange overlaps that header line.
func FinsqlCompileAction(snap DocumentSnapshot, reqRange Range, enc PositionEncoding) (title, kind string, cmd LSPCommand, ok bool) {
	if _, _, valid := parseFinsqlHeader(snap.Text); !valid {
		return "", "", LSPCommand{}, false
	}
	idx := snap.LineIndex()
	conv := snap.Converter(enc)
	headerRange := Range{
		Start: conv.OffsetToPosition(idx.LineStart(0)),
		End:   conv.OffsetToPosition(idx.LineEnd(0)),
	}
	if !rangesOverlap(headerRange, reqRange) {
		return "", "", LSPCommand{}, false
	}
	return finsqlCompileTitle, CodeActionKindFinsqlCompile, LSPCommand{
		Title:     finsqlCompileTitle,
		Command:   CommandFinsqlCompile,
		Arguments: []any{snap.URI},
	}, true
}

// parseFinsqlHeader parses the OBJECT header on the first line of text.
func parseFinsqlHeader(text string) (objectType string, objectID int, ok bool) {
	line := text
	if i := strings.IndexByte(line, '\n'); i >= 0 {
		line = line[:i]
	}
	line = strings.TrimSpace(strings.TrimPrefix(line, "\uFEFF"))
	m := finsqlHeaderRe.FindStringSubmatch(line)
	if m == nil {
		return "", 0, false
	}
	id, err := strconv.Atoi(m[2])
	if err != nil {
		return "", 0, false
	}
	return m[1], id, true
}

func finsqlObjectKey(objectType string, objectID int) string {
	return objectType + strconv.Itoa(objectID)
}

// FinsqlController runs finsql compilations for the LSP server and publishes
// their diagnostics with Source "finsql". At most one compilation per NAV
// object runs at a time, and finsql operations never overlap.
type FinsqlController struct {
	srv           *Server
	onDiagnostics func(uri string, diags []LSPDiagnostic)

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
	// compiles tracks only the compilation goroutines, so tests can wait for
	// them while the result watcher keeps running.
	compiles sync.WaitGroup
	// opSem serializes finsql operations because NAV locks the database.
	opSem chan struct{}
	// pubMu orders result application and publication across compilations
	// and watcher reloads.
	pubMu sync.Mutex

	mu          sync.Mutex
	stopped     bool
	runs        map[string]*finsqlRun
	objectURI   map[string]string
	diags       map[string][]LSPDiagnostic
	seen        map[string]fileSignature
	watchCancel context.CancelFunc
	progressSeq int
	// now and echoWindow drive the echo suppression of autoExportGuards.
	now        func() time.Time
	echoWindow time.Duration
	// autoExportGuards holds, per document URI, the state of the last
	// auto-export write. It breaks save/compile/export loops.
	autoExportGuards map[string]autoExportGuard
}

type finsqlRun struct {
	cancel context.CancelFunc
	done   chan struct{}
}

// autoExportGuard records one auto-export write of a document. sourceHash is
// the normalized saved text and exportedHash the normalized text written to
// disk. echoPending allows one didSave that echoes exportedHash within
// echoWindow after wroteAt.
type autoExportGuard struct {
	sourceHash   string
	exportedHash string
	wroteAt      time.Time
	echoPending  bool
}

// finsqlCompileEnv is the configuration of one compilation, reused by the
// export that follows a compileOnSave.
type finsqlCompileEnv struct {
	cfg     config.FinsqlConfig
	lang    string
	baseDir string
}

type fileSignature struct {
	modNano int64
	size    int64
}

func signatureOf(info os.FileInfo) fileSignature {
	return fileSignature{modNano: info.ModTime().UnixNano(), size: info.Size()}
}

// NewFinsqlController returns a controller for srv. onDiagnostics receives the
// finsql diagnostics of each affected document; an empty slice clears them.
func NewFinsqlController(srv *Server, onDiagnostics func(uri string, diags []LSPDiagnostic)) *FinsqlController {
	ctx, cancel := context.WithCancel(context.Background())
	return &FinsqlController{
		srv:              srv,
		onDiagnostics:    onDiagnostics,
		ctx:              ctx,
		cancel:           cancel,
		opSem:            make(chan struct{}, 1),
		runs:             make(map[string]*finsqlRun),
		objectURI:        make(map[string]string),
		diags:            make(map[string][]LSPDiagnostic),
		seen:             make(map[string]fileSignature),
		now:              time.Now,
		echoWindow:       DefaultFinsqlAutoExportEchoWindow,
		autoExportGuards: make(map[string]autoExportGuard),
	}
}

// SetClock overrides the clock of the auto-export echo window (for tests).
func (c *FinsqlController) SetClock(now func() time.Time) {
	c.mu.Lock()
	if now == nil {
		c.now = time.Now
	} else {
		c.now = now
	}
	c.mu.Unlock()
}

// HandleExecuteCommand handles workspace/executeCommand. The argument of
// CommandFinsqlCompile is the document URI, either as a string or as an
// object {"uri": "..."}. The compilation runs asynchronously.
func (c *FinsqlController) HandleExecuteCommand(_ context.Context, params json.RawMessage) (any, error) {
	var p ExecuteCommandParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, &ResponseError{Code: CodeInvalidParams, Message: "invalid executeCommand params: " + err.Error()}
	}
	if p.Command != CommandFinsqlCompile {
		return nil, &ResponseError{Code: CodeInvalidParams, Message: "unknown command: " + p.Command}
	}
	uri, err := finsqlCommandURI(p.Arguments)
	if err != nil {
		return nil, &ResponseError{Code: CodeInvalidParams, Message: err.Error()}
	}
	if _, err := c.CompileURI(uri); err != nil {
		return nil, err
	}
	return nil, nil
}

func finsqlCommandURI(args []json.RawMessage) (string, error) {
	if len(args) == 0 {
		return "", errors.New("compile command requires a document URI argument")
	}
	var uri string
	if err := json.Unmarshal(args[0], &uri); err == nil && uri != "" {
		return uri, nil
	}
	var obj struct {
		URI string `json:"uri"`
	}
	if err := json.Unmarshal(args[0], &obj); err != nil || obj.URI == "" {
		return "", errors.New("compile command argument must be a URI string or {\"uri\": ...}")
	}
	return obj.URI, nil
}

// OnDidSave queues a compilation of the saved document when
// finsql.compileOnSave is enabled and the document is a NAV object. A save that
// only echoes the text of the last auto-export is not compiled again.
func (c *FinsqlController) OnDidSave(snap DocumentSnapshot) {
	loaded, err := c.srv.ResolveConfig(snap.Path)
	if err != nil {
		c.srv.log.Debug("lsp finsql config load failed", "uri", snap.URI, "err", err)
		return
	}
	if loaded.Config == nil || !loaded.Config.Finsql.CompileOnSave {
		return
	}
	if _, _, ok := parseFinsqlHeader(snap.Text); !ok {
		return
	}
	if c.consumeAutoExportEcho(snap) {
		c.srv.log.Debug("lsp finsql compile on save skipped for auto-export echo", "uri", snap.URI)
		return
	}
	// The NAV Sync branch check runs git and must not block the LSP read
	// loop; runCompile performs it asynchronously before taking navlock.
	if _, err := c.startCompile(snap, true); err != nil {
		c.srv.log.Debug("lsp finsql compile on save skipped", "uri", snap.URI, "err", err)
	}
}

var errNavSyncCompileBlocked = errors.New("compileOnSave suppressed by NAV Sync deployment state")

// navSyncSaveBlocked checks the last confirmed deployment branch without
// reading the full Git snapshot. No history preserves the old compileOnSave
// behavior; a mixed database or another branch suppresses automatic writes.
func (c *FinsqlController) navSyncSaveBlocked(snap DocumentSnapshot, cfg *config.Config, warn bool) bool {
	if c.srv == nil || cfg == nil {
		return false
	}
	// Resolve the repository from the document itself first: a file from an
	// external worktree or a nested repository must be checked against its
	// own branch, never against an unrelated workspace folder.
	workspace := ""
	if snap.Path != "" {
		workspace = filepath.Dir(snap.Path)
	}
	if strings.TrimSpace(workspace) == "" {
		workspace = c.srv.workspaceFolderForPath(snap.Path)
	}
	if strings.TrimSpace(workspace) == "" {
		return false
	}
	branch, dbBranch, err := navsync.DeploymentBranch(workspace, cfg)
	if err != nil {
		c.srv.log.Warn("lsp navsync deployment check failed", "uri", snap.URI, "err", err)
		dbBranch = "mixed"
	}
	if dbBranch == "" || dbBranch == "unknown" {
		return false
	}
	if dbBranch != "mixed" && branch != "" && dbBranch == branch {
		return false
	}
	c.srv.log.Warn("lsp navsync compile on save suppressed", "uri", snap.URI, "branch", branch, "dbBranch", dbBranch)
	if warn {
		msg := i18n.Format(cfg.LanguageValue(), i18n.MsgNavSyncSaveBlocked)
		if err := c.srv.Notify("window/showMessage", map[string]any{
			"type":    DiagnosticSeverityWarning,
			"message": msg,
		}); err != nil {
			c.srv.log.Error("lsp navsync warning failed", "uri", snap.URI, "err", err)
		}
	}
	return true
}

// CompileURI starts an asynchronous compilation of the open NAV object at uri.
// A compilation of the same object that is still pending or running is
// cancelled. The returned channel receives the result once, or is closed
// without a value when the compilation is cancelled or the controller stops.
func (c *FinsqlController) CompileURI(uri string) (<-chan finsql.Result, error) {
	snap, ok := c.srv.Documents().Get(uri)
	if !ok {
		return nil, &ResponseError{Code: CodeInvalidParams, Message: "document is not open: " + uri}
	}
	return c.startCompile(snap, false)
}

// startCompile queues a compilation of snap. Only compilations started by a
// save (fromSave) may write the export back to disk.
func (c *FinsqlController) startCompile(snap DocumentSnapshot, fromSave bool) (<-chan finsql.Result, error) {
	objType, objID, ok := parseFinsqlHeader(snap.Text)
	if !ok {
		return nil, &ResponseError{Code: CodeInvalidParams, Message: "document has no valid OBJECT header: " + snap.URI}
	}
	key := finsqlObjectKey(objType, objID)
	out := make(chan finsql.Result, 1)

	c.mu.Lock()
	if c.stopped {
		c.mu.Unlock()
		return nil, errors.New("finsql controller is stopped")
	}
	prev := c.runs[key]
	ctx, cancel := context.WithCancel(c.ctx)
	run := &finsqlRun{cancel: cancel, done: make(chan struct{})}
	c.runs[key] = run
	c.objectURI[key] = CanonicalURI(snap.URI)
	c.wg.Add(1)
	c.compiles.Add(1)
	c.mu.Unlock()

	if prev != nil {
		prev.cancel()
	}
	go func() {
		defer c.wg.Done()
		defer c.compiles.Done()
		defer close(run.done)
		defer close(out)
		defer func() {
			c.mu.Lock()
			if c.runs[key] == run {
				delete(c.runs, key)
			}
			c.mu.Unlock()
			cancel()
		}()
		c.runCompile(ctx, prev, snap, objType, objID, fromSave, out)
	}()
	return out, nil
}

// AcquireOpSem acquires the shared finsql operation semaphore so background
// exports never overlap with compile or import operations.
func (c *FinsqlController) AcquireOpSem(ctx context.Context) (func(), error) {
	if ctx == nil {
		ctx = context.Background()
	}
	select {
	case c.opSem <- struct{}{}:
		if c.ctx.Err() != nil {
			<-c.opSem
			return nil, c.ctx.Err()
		}
		var once sync.Once
		return func() {
			once.Do(func() { <-c.opSem })
		}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-c.ctx.Done():
		return nil, c.ctx.Err()
	}
}

// runCompile executes one queued compilation. fromSave marks a compileOnSave,
// after which a successful compilation is exported and the export may replace
// the saved file.
func (c *FinsqlController) runCompile(ctx context.Context, prev *finsqlRun, snap DocumentSnapshot, objType string, objID int, fromSave bool, out chan<- finsql.Result) {
	if prev != nil {
		select {
		case <-prev.done:
		case <-ctx.Done():
			return
		}
	}
	if fromSave {
		// Pre-lock branch check, moved off the LSP read loop. The same check
		// runs again under navlock inside compileDocument.
		if loaded, err := c.srv.ResolveConfig(snap.Path); err == nil && loaded.Config != nil &&
			c.navSyncSaveBlocked(snap, loaded.Config, true) {
			return
		}
	}
	select {
	case c.opSem <- struct{}{}:
	case <-ctx.Done():
		return
	}
	defer func() { <-c.opSem }()

	progress := c.srv.BeginProgress(c.nextProgressToken(), finsqlCompileTitle, fmt.Sprintf("%s %d", objType, objID))
	progress.Report("running finsql", nil)
	res, env, release, err := c.compileDocument(ctx, snap, objType, objID, fromSave)
	if release != nil {
		defer release()
	}
	if errors.Is(err, errNavSyncCompileBlocked) {
		progress.End("cancelled")
		return
	}
	if ctx.Err() != nil {
		progress.End("cancelled")
		return
	}
	if err != nil {
		res = finsqlErrorResult(objType, objID, err)
	}
	if !c.applyResult(ctx, snap, res) {
		progress.End("cancelled")
		return
	}
	var post *navPostCompileExport
	if fromSave && err == nil && res.OK && snap.Path != "" {
		var cancelled bool
		post, cancelled = c.exportAfterSave(ctx, progress, snap, env, objType, objID)
		if cancelled {
			progress.End("cancelled")
			return
		}
	}
	if res.OK {
		progress.End("compiled")
	} else {
		progress.End("failed")
	}
	out <- res
	if c.srv != nil && c.srv.navStatus != nil {
		if post != nil {
			c.srv.navStatus.OnFinsqlCompletedWithExport(snap.URI, post)
		} else {
			c.srv.navStatus.OnFinsqlCompleted(snap.URI)
		}
	}
}

// compileDocument runs one compilation and returns the NAV lock release
// function for the caller, which keeps the lock through the compileOnSave
// auto-export as part of the same operation.
func (c *FinsqlController) compileDocument(ctx context.Context, snap DocumentSnapshot, objType string, objID int, fromSave bool) (finsql.Result, finsqlCompileEnv, func(), error) {
	loaded, err := c.srv.ResolveConfig(snap.Path)
	if err != nil {
		return finsql.Result{}, finsqlCompileEnv{}, nil, fmt.Errorf("load configuration: %w", err)
	}
	cfg := loaded.Config
	if cfg == nil {
		cfg = config.Default()
	}
	baseDir := finsqlBaseDir(loaded.ConfigDir, c.srv.workspaceFolderForPathOrDefault(snap.Path), snap.Path)
	if baseDir == "" {
		return finsql.Result{}, finsqlCompileEnv{}, nil, errors.New("cannot determine the directory for finsql results")
	}
	if snap.Path != "" && !cfg.FileNaming.IsObjectFile(snap.Path) {
		return finsql.Result{}, finsqlCompileEnv{}, nil, fmt.Errorf("%s: expected %s from fileNaming.template", snap.Path, cfg.FileNaming.Extension())
	}
	source, cleanup, err := finsqlSourceFile(snap, objType, objID, cfg.FileNaming.Extension())
	if err != nil {
		return finsql.Result{}, finsqlCompileEnv{}, nil, err
	}
	defer cleanup()

	release, err := navlock.Acquire(ctx, navlock.Profile(cfg.Finsql, cfg.NavSync), navLockWorktree(baseDir, snap.Path))
	if err != nil {
		return finsql.Result{}, finsqlCompileEnv{}, nil, err
	}
	if fromSave && c.navSyncSaveBlocked(snap, cfg, true) {
		release()
		return finsql.Result{}, finsqlCompileEnv{}, nil, errNavSyncCompileBlocked
	}

	resultDir := filepath.Join(baseDir, ".prereviewcal", "compile")
	runner := finsql.NewRunner(cfg.Finsql,
		finsql.WithLanguage(cfg.LanguageValue()),
		finsql.WithResultDir(resultDir),
		finsql.WithWorkingDir(baseDir),
	)
	res, err := runner.CompileFile(ctx, source)
	if !finsqlNeverRan(res, err) {
		if e := navsync.Invalidate(cfg, finsql.ObjectKey{Type: objType, ID: objID}); e != nil {
			c.srv.log.Warn("lsp navsync invalidation failed", "err", e)
		}
	}
	if err == nil {
		c.recordResultFile(finsql.ResultPath(resultDir, objType, objID))
	}
	env := finsqlCompileEnv{cfg: cfg.Finsql, lang: cfg.LanguageValue(), baseDir: baseDir}
	return res, env, release, err
}

// finsqlNeverRan reports whether finsql.exe clearly never ran, so NAV Sync
// tracking state must not be invalidated: an unrepresentable-encoding result
// (runErr == nil, not OK, no exit code or command result) or a pre-launch
// error such as a missing binary or password (runErr != nil with no exit
// code or command result, and not a cancellation).
func finsqlNeverRan(res finsql.Result, runErr error) bool {
	if res.ExitCode != 0 || res.CommandResult != "" {
		return false
	}
	if runErr == nil {
		return !res.OK
	}
	return !errors.Is(runErr, context.Canceled) && !errors.Is(runErr, context.DeadlineExceeded)
}

// navLockWorktree returns the path passed to navlock for an operation on the
// workspace baseDir and, when the workspace is unknown, the document folder.
func navLockWorktree(baseDir, docPath string) string {
	if strings.TrimSpace(baseDir) != "" {
		return baseDir
	}
	if strings.TrimSpace(docPath) != "" {
		return filepath.Dir(docPath)
	}
	return ""
}

func finsqlBaseDir(configDir, workspaceRoot, docPath string) string {
	switch {
	case configDir != "":
		return configDir
	case workspaceRoot != "":
		return workspaceRoot
	case docPath != "":
		return filepath.Dir(docPath)
	}
	return ""
}

// finsqlSourceFile returns a path holding the text of snap for finsql. The
// document file is used when its content equals the buffer; otherwise the
// buffer is written to a temporary file that cleanup removes.
func finsqlSourceFile(snap DocumentSnapshot, objType string, objID int, extension string) (string, func(), error) {
	noop := func() {}
	if snap.Path != "" {
		if data, err := os.ReadFile(snap.Path); err == nil && string(data) == snap.Text {
			return snap.Path, noop, nil
		}
	}
	dir, err := os.MkdirTemp("", "prereviewcal-finsql-src-*")
	if err != nil {
		return "", noop, fmt.Errorf("create temporary source directory: %w", err)
	}
	path := filepath.Join(dir, fmt.Sprintf("%s%d%s", objType, objID, extension))
	if err := os.WriteFile(path, []byte(snap.Text), 0o600); err != nil {
		_ = os.RemoveAll(dir)
		return "", noop, fmt.Errorf("write temporary source file: %w", err)
	}
	return path, func() { _ = os.RemoveAll(dir) }, nil
}

func finsqlErrorResult(objType string, objID int, err error) finsql.Result {
	return finsql.Result{
		ObjectType: objType,
		ObjectID:   objID,
		OK:         false,
		Diagnostics: []finsql.Diagnostic{{
			Message:  err.Error(),
			Severity: "error",
			Line:     0,
			Start:    -1,
			End:      -1,
		}},
	}
}

// applyResult stores and publishes the diagnostics of res for snap. It reports
// false, without publishing, when ctx was cancelled.
func (c *FinsqlController) applyResult(ctx context.Context, snap DocumentSnapshot, res finsql.Result) bool {
	c.pubMu.Lock()
	defer c.pubMu.Unlock()
	if ctx.Err() != nil {
		return false
	}
	c.publishDiagnostics(snap.URI, convertFinsqlDiagnostics(snap, c.srv.PositionEncoding(), res.Diagnostics))
	return true
}

// PublishDiagnostics stores and publishes diagnostics under pubMu, so external
// callers (NAV Sync apply) cannot race compile result application.
func (c *FinsqlController) PublishDiagnostics(uri string, diags []LSPDiagnostic) {
	c.pubMu.Lock()
	defer c.pubMu.Unlock()
	c.publishDiagnostics(uri, diags)
}

func (c *FinsqlController) publishDiagnostics(uri string, diags []LSPDiagnostic) {
	c.mu.Lock()
	c.diags[CanonicalURI(uri)] = copyDiagnostics(diags)
	c.mu.Unlock()
	if c.onDiagnostics != nil {
		c.onDiagnostics(uri, copyDiagnostics(diags))
	}
}

// exportAfterSave runs exportobjects after a successful compileOnSave. When the
// export differs from the saved text, it replaces the file at snap.Path with
// the export, but only while the document and the file still hold snap.Text.
// It returns the export for the NAV status controller, or nil when no export
// was obtained. cancelled reports that ctx ended, in which case nothing is
// written.
func (c *FinsqlController) exportAfterSave(ctx context.Context, progress *Progress, snap DocumentSnapshot, env finsqlCompileEnv, objType string, objID int) (post *navPostCompileExport, cancelled bool) {
	if !c.documentUnchanged(snap) {
		return nil, false
	}
	objKey, ok := canonicalNavObjectKey(objType, objID)
	if !ok {
		return nil, false
	}
	progress.Report("syncing from NAV", nil)
	exported, err := c.navExportFunc()(ctx, env.cfg, env.lang, env.baseDir, objType, objID)
	if ctx.Err() != nil {
		return nil, true
	}
	if err != nil {
		c.srv.log.Debug("lsp finsql auto-export failed", "uri", snap.URI, "err", err)
		return nil, false
	}
	dbHash, err := finsql.NormalizedObjectHash(exported)
	if err != nil {
		c.srv.log.Debug("lsp finsql auto-export hash failed", "uri", snap.URI, "err", err)
		return nil, false
	}
	repoHash, err := finsql.NormalizedObjectHash(snap.Text)
	if err != nil {
		c.srv.log.Debug("lsp finsql auto-export hash failed", "uri", snap.URI, "err", err)
		return nil, false
	}
	post = &navPostCompileExport{objKey: objKey, dbHash: dbHash, compileSnap: snap}
	if repoHash == dbHash {
		return post, false
	}
	key := CanonicalURI(snap.URI)
	if c.autoExportOscillating(key, repoHash, dbHash) {
		c.srv.log.Debug("lsp finsql auto-export skipped by oscillation guard", "uri", snap.URI)
		return post, false
	}
	if ctx.Err() != nil {
		return nil, true
	}
	if !c.documentUnchanged(snap) || !savedFileMatches(snap) {
		c.srv.log.Debug("lsp finsql auto-export skipped after concurrent edit", "uri", snap.URI)
		return post, false
	}
	if err := writeFileAtomic(snap.Path, []byte(exported)); err != nil {
		c.srv.log.Debug("lsp finsql auto-export write failed", "uri", snap.URI, "err", err)
		return post, false
	}
	post.wroteToDisk = true
	c.srv.Documents().MarkSavedText(snap.URI, snap.Version, snap.Text, exported)
	c.recordAutoExportWrite(key, repoHash, dbHash)
	return post, false
}

// documentUnchanged reports whether the document at snap.URI is still open with
// the revision of snap.
func (c *FinsqlController) documentUnchanged(snap DocumentSnapshot) bool {
	cur, open := c.srv.Documents().Get(snap.URI)
	return open && cur.sameRevision(snap)
}

// savedFileMatches reports whether the file at snap.Path still holds snap.Text.
// A leading UTF-8 byte order mark is ignored on both sides.
func savedFileMatches(snap DocumentSnapshot) bool {
	if snap.Path == "" {
		return false
	}
	data, err := os.ReadFile(snap.Path)
	if err != nil {
		return false
	}
	return strings.TrimPrefix(string(data), "\uFEFF") == strings.TrimPrefix(snap.Text, "\uFEFF")
}

func (c *FinsqlController) navExportFunc() NavObjectExportFunc {
	if c.srv != nil && c.srv.navStatus != nil {
		return c.srv.navStatus.exportFunc()
	}
	return defaultNavObjectExport
}

// consumeAutoExportEcho reports whether snap is the editor echo of the text
// written by the last auto-export and, if so, consumes that one-shot echo.
func (c *FinsqlController) consumeAutoExportEcho(snap DocumentSnapshot) bool {
	repoHash, err := finsql.NormalizedObjectHash(snap.Text)
	if err != nil {
		return false
	}
	key := CanonicalURI(snap.URI)
	c.mu.Lock()
	defer c.mu.Unlock()
	guard, ok := c.autoExportGuards[key]
	if !ok || !guard.echoPending || repoHash != guard.exportedHash {
		return false
	}
	if c.now().Sub(guard.wroteAt) > c.echoWindow {
		return false
	}
	guard.echoPending = false
	c.autoExportGuards[key] = guard
	return true
}

// autoExportOscillating reports whether the text with hash repoHash was already
// exported to exportedHash and written. Writing again would repeat a
// formatter/C/SIDE cycle.
func (c *FinsqlController) autoExportOscillating(key, repoHash, exportedHash string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	guard, ok := c.autoExportGuards[key]
	return ok && guard.sourceHash == repoHash && guard.exportedHash == exportedHash
}

func (c *FinsqlController) recordAutoExportWrite(key, sourceHash, exportedHash string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.autoExportGuards[key] = autoExportGuard{
		sourceHash:   sourceHash,
		exportedHash: exportedHash,
		wroteAt:      c.now(),
		echoPending:  true,
	}
}

// ClearAutoExportGuard forgets the auto-export write state of the document at
// uri, so the next compileOnSave may export again.
func (c *FinsqlController) ClearAutoExportGuard(uri string) {
	c.mu.Lock()
	delete(c.autoExportGuards, CanonicalURI(uri))
	c.mu.Unlock()
}

// OnDidChange drops the auto-export guard of a document once its buffer differs
// from both the exported text and the source text. Buffers equal to either are
// kept: the editor reloads the exported text, or a formatter reverts the source.
func (c *FinsqlController) OnDidChange(snap DocumentSnapshot) {
	key := CanonicalURI(snap.URI)
	c.mu.Lock()
	_, guarded := c.autoExportGuards[key]
	c.mu.Unlock()
	if !guarded {
		return
	}
	curHash, err := finsql.NormalizedObjectHash(snap.Text)
	if err != nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	guard, ok := c.autoExportGuards[key]
	if ok && curHash != guard.exportedHash && curHash != guard.sourceHash {
		delete(c.autoExportGuards, key)
	}
}

// OnDidClose forgets the auto-export guard of a closed document.
func (c *FinsqlController) OnDidClose(uriKey string) {
	c.ClearAutoExportGuard(uriKey)
}

// LoadResultFile reads one <Type><ID>.json compile result, stores its finsql
// diagnostics and publishes them. ok is false when the file is not a result
// file or its target document cannot be determined.
func (c *FinsqlController) LoadResultFile(path string) (uri string, diags []LSPDiagnostic, ok bool) {
	c.pubMu.Lock()
	uri, diags, ok = c.loadResultFileLocked(path)
	c.pubMu.Unlock()
	if ok && c.srv != nil && c.srv.navStatus != nil {
		c.srv.navStatus.OnFinsqlCompleted(uri)
	}
	return uri, diags, ok
}

func (c *FinsqlController) loadResultFileLocked(path string) (string, []LSPDiagnostic, bool) {
	if !finsqlResultNameRe.MatchString(filepath.Base(path)) {
		return "", nil, false
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", nil, false
	}
	c.setSignature(path, signatureOf(info))
	data, err := os.ReadFile(path)
	if err != nil {
		return "", nil, false
	}
	var res finsql.Result
	if err := json.Unmarshal(data, &res); err != nil {
		return "", nil, false
	}
	snap, ok := c.resultTarget(res)
	if !ok {
		return "", nil, false
	}
	diags := convertFinsqlDiagnostics(snap, c.srv.PositionEncoding(), res.Diagnostics)
	c.publishDiagnostics(snap.URI, diags)
	return snap.URI, copyDiagnostics(diags), true
}

// resultTarget finds the document a result belongs to: first by its file
// path, then by the last object URI this controller compiled. Results of
// temporary source copies name a deleted path, so the object lookup covers them.
func (c *FinsqlController) resultTarget(res finsql.Result) (DocumentSnapshot, bool) {
	if res.FilePath != "" {
		uri := PathToFileURI(res.FilePath)
		if snap, open := c.srv.Documents().Get(uri); open {
			return snap, true
		}
		if _, err := os.Stat(res.FilePath); err == nil {
			return c.documentSnapshot(uri), true
		}
	}
	c.mu.Lock()
	uri, known := c.objectURI[finsqlObjectKey(res.ObjectType, res.ObjectID)]
	c.mu.Unlock()
	if known {
		return c.documentSnapshot(uri), true
	}
	return DocumentSnapshot{}, false
}

// documentSnapshot returns the open document at uri or, for a closed file, a
// snapshot whose text is read from disk.
func (c *FinsqlController) documentSnapshot(uri string) DocumentSnapshot {
	if snap, ok := c.srv.Documents().Get(uri); ok {
		return snap
	}
	snap := DocumentSnapshot{URI: uri}
	if p, ok := FileURIToPath(uri); ok {
		snap.Path = p
		if data, err := os.ReadFile(p); err == nil {
			snap.Text = strings.TrimPrefix(string(data), "\uFEFF")
		}
	}
	return snap
}

func (c *FinsqlController) setSignature(path string, sig fileSignature) {
	c.mu.Lock()
	c.seen[path] = sig
	c.mu.Unlock()
}

// recordResultFile marks the current state of a result file written by this
// controller as already published, so the watcher does not reload it.
func (c *FinsqlController) recordResultFile(path string) {
	if info, err := os.Stat(path); err == nil {
		c.setSignature(path, signatureOf(info))
	}
}

// StartWatch polls compileDir for <Type><ID>.json results, so compilations run
// outside the server (for example by Zed or VS Code tasks) are published too.
// A file is reloaded when its modification time or size changes. A later call
// replaces the previous watcher. Stop ends the watcher.
func (c *FinsqlController) StartWatch(compileDir string, interval time.Duration) {
	if compileDir == "" {
		c.StartWatchDirs(nil, interval)
		return
	}
	c.StartWatchDirs([]string{compileDir}, interval)
}

// StartWatchDirs polls every dir in dirs for <Type><ID>.json results. A later
// call replaces the previous watchers; an empty list stops watching.
func (c *FinsqlController) StartWatchDirs(dirs []string, interval time.Duration) {
	if interval <= 0 {
		interval = DefaultFinsqlWatchInterval
	}
	unique := make([]string, 0, len(dirs))
	seen := make(map[string]bool, len(dirs))
	for _, dir := range dirs {
		if strings.TrimSpace(dir) == "" {
			continue
		}
		key := normalizedPathKey(dir)
		if seen[key] {
			continue
		}
		seen[key] = true
		unique = append(unique, dir)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stopped {
		return
	}
	if c.watchCancel != nil {
		c.watchCancel()
		c.watchCancel = nil
	}
	if len(unique) == 0 {
		return
	}
	ctx, cancel := context.WithCancel(c.ctx)
	c.watchCancel = cancel
	c.wg.Add(1)
	go c.watchDirs(ctx, unique, interval)
}

func (c *FinsqlController) watchDirs(ctx context.Context, dirs []string, interval time.Duration) {
	defer c.wg.Done()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		for _, dir := range dirs {
			if ctx.Err() != nil {
				return
			}
			c.scanResults(dir)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (c *FinsqlController) scanResults(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() || !finsqlResultNameRe.MatchString(e.Name()) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		path := filepath.Join(dir, e.Name())
		sig := signatureOf(info)
		c.mu.Lock()
		prev, known := c.seen[path]
		c.mu.Unlock()
		if known && prev == sig {
			continue
		}
		c.LoadResultFile(path)
	}
}

// HandleWatchedFile reloads one result file at once, for
// workspace/didChangeWatchedFiles notifications.
func (c *FinsqlController) HandleWatchedFile(path string) {
	c.LoadResultFile(path)
}

// DiagnosticsForURI returns a copy of the current finsql diagnostics of uri.
func (c *FinsqlController) DiagnosticsForURI(uri string) []LSPDiagnostic {
	c.mu.Lock()
	defer c.mu.Unlock()
	return copyDiagnostics(c.diags[CanonicalURI(uri)])
}

// Stop cancels all pending and running compilations and the watcher, and
// waits until their goroutines have exited. Calls after Stop return errors or
// do nothing.
func (c *FinsqlController) Stop() {
	c.mu.Lock()
	c.stopped = true
	c.mu.Unlock()
	c.cancel()
	c.wg.Wait()
}

func (c *FinsqlController) nextProgressToken() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.progressSeq++
	return fmt.Sprintf("prereviewcal.finsql.%d", c.progressSeq)
}

func copyDiagnostics(in []LSPDiagnostic) []LSPDiagnostic {
	out := make([]LSPDiagnostic, len(in))
	copy(out, in)
	return out
}

func convertFinsqlDiagnostics(snap DocumentSnapshot, enc PositionEncoding, diags []finsql.Diagnostic) []LSPDiagnostic {
	conv := snap.Converter(enc)
	idx := snap.LineIndex()
	textLen := len(snap.Text)
	out := make([]LSPDiagnostic, 0, len(diags))
	for _, d := range diags {
		out = append(out, LSPDiagnostic{
			Range:    finsqlDiagnosticRange(d, conv, idx, textLen),
			Severity: finsqlSeverity(d.Severity),
			Source:   finsqlSource,
			Message:  finsqlMessage(d),
		})
	}
	return out
}

// finsqlDiagnosticRange uses the byte offsets when they are valid, then the
// 1-based line, and otherwise the first line.
func finsqlDiagnosticRange(d finsql.Diagnostic, conv *Converter, idx *textpos.LineIndex, textLen int) Range {
	if d.Start >= 0 && d.Start <= textLen {
		if d.End > d.Start && d.End <= textLen {
			return Range{Start: conv.OffsetToPosition(d.Start), End: conv.OffsetToPosition(d.End)}
		}
		return finsqlLineRange(idx.LineOfOffset(d.Start), conv, idx)
	}
	return finsqlLineRange(d.Line-1, conv, idx)
}

func finsqlLineRange(line int, conv *Converter, idx *textpos.LineIndex) Range {
	return Range{
		Start: conv.OffsetToPosition(idx.LineStart(line)),
		End:   conv.OffsetToPosition(idx.LineEnd(line)),
	}
}

func finsqlSeverity(sev string) int {
	switch strings.ToLower(strings.TrimSpace(sev)) {
	case "warning":
		return DiagnosticSeverityWarning
	case "info", "information":
		return DiagnosticSeverityInformation
	case "hint":
		return DiagnosticSeverityHint
	default:
		return DiagnosticSeverityError
	}
}

// finsqlMessage prefixes the finsql text with its severity so it stands apart
// from static analysis findings in the Problems panel. A text that already
// starts with the prefix is returned unchanged.
func finsqlMessage(d finsql.Diagnostic) string {
	prefix := "Compilation error: "
	if strings.EqualFold(strings.TrimSpace(d.Severity), "warning") {
		prefix = "Compilation warning: "
	}
	msg := strings.TrimSpace(d.Message)
	if msg == "" {
		msg = "finsql reported an error"
	}
	lower := strings.ToLower(msg)
	if strings.HasPrefix(lower, "compilation error") || strings.HasPrefix(lower, "compilation warning") {
		return msg
	}
	return prefix + msg
}
