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
}

type finsqlRun struct {
	cancel context.CancelFunc
	done   chan struct{}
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
		srv:           srv,
		onDiagnostics: onDiagnostics,
		ctx:           ctx,
		cancel:        cancel,
		opSem:         make(chan struct{}, 1),
		runs:          make(map[string]*finsqlRun),
		objectURI:     make(map[string]string),
		diags:         make(map[string][]LSPDiagnostic),
		seen:          make(map[string]fileSignature),
	}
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
// finsql.compileOnSave is enabled and the document is a NAV object.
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
	if _, err := c.CompileURI(snap.URI); err != nil {
		c.srv.log.Debug("lsp finsql compile on save skipped", "uri", snap.URI, "err", err)
	}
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
	objType, objID, ok := parseFinsqlHeader(snap.Text)
	if !ok {
		return nil, &ResponseError{Code: CodeInvalidParams, Message: "document has no valid OBJECT header: " + uri}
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
	c.mu.Unlock()

	if prev != nil {
		prev.cancel()
	}
	go func() {
		defer c.wg.Done()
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
		c.runCompile(ctx, prev, snap, objType, objID, out)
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

// runCompile executes one queued compilation.
func (c *FinsqlController) runCompile(ctx context.Context, prev *finsqlRun, snap DocumentSnapshot, objType string, objID int, out chan<- finsql.Result) {
	if prev != nil {
		select {
		case <-prev.done:
		case <-ctx.Done():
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
	res, err := c.compileDocument(ctx, snap, objType, objID)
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
	if res.OK {
		progress.End("compiled")
	} else {
		progress.End("failed")
	}
	out <- res
	if c.srv != nil && c.srv.navStatus != nil {
		c.srv.navStatus.OnFinsqlCompleted(snap.URI)
	}
}

func (c *FinsqlController) compileDocument(ctx context.Context, snap DocumentSnapshot, objType string, objID int) (finsql.Result, error) {
	loaded, err := c.srv.ResolveConfig(snap.Path)
	if err != nil {
		return finsql.Result{}, fmt.Errorf("load configuration: %w", err)
	}
	cfg := loaded.Config
	if cfg == nil {
		cfg = config.Default()
	}
	baseDir := finsqlBaseDir(loaded.ConfigDir, c.srv.workspaceFolderForPathOrDefault(snap.Path), snap.Path)
	if baseDir == "" {
		return finsql.Result{}, errors.New("cannot determine the directory for finsql results")
	}
	if snap.Path != "" && !cfg.FileNaming.IsObjectFile(snap.Path) {
		return finsql.Result{}, fmt.Errorf("%s: expected %s from fileNaming.template", snap.Path, cfg.FileNaming.Extension())
	}
	source, cleanup, err := finsqlSourceFile(snap, objType, objID, cfg.FileNaming.Extension())
	if err != nil {
		return finsql.Result{}, err
	}
	defer cleanup()

	resultDir := filepath.Join(baseDir, ".prereviewcal", "compile")
	runner := finsql.NewRunner(cfg.Finsql,
		finsql.WithLanguage(cfg.LanguageValue()),
		finsql.WithResultDir(resultDir),
		finsql.WithWorkingDir(baseDir),
	)
	res, err := runner.CompileFile(ctx, source)
	if err == nil {
		c.recordResultFile(finsql.ResultPath(resultDir, objType, objID))
	}
	return res, err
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

func (c *FinsqlController) publishDiagnostics(uri string, diags []LSPDiagnostic) {
	c.mu.Lock()
	c.diags[CanonicalURI(uri)] = copyDiagnostics(diags)
	c.mu.Unlock()
	if c.onDiagnostics != nil {
		c.onDiagnostics(uri, copyDiagnostics(diags))
	}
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
