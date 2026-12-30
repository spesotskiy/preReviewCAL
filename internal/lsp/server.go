// Package lsp implements a Language Server Protocol 3.17 server over
// JSON-RPC 2.0 with stdio framing. Protocol traffic goes to the writer
// given to NewServer; diagnostics go only to the slog.Logger, never to the
// protocol stream.
//
// Notifications are handled on the read loop, in arrival order. Requests
// run in their own goroutines so that $/cancelRequest can interrupt them.
package lsp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"

	"ripside/internal/config"
	"ripside/internal/navsync"
	"ripside/internal/version"
	"ripside/internal/workspace"
)

const serverName = "ripside"

// RequestHandler handles a request. A returned *ResponseError is sent
// as is, other errors become InternalError, and a request cancelled
// through $/cancelRequest gets RequestCancelled whatever it returns.
type RequestHandler func(ctx context.Context, params json.RawMessage) (any, error)

// NotificationHandler handles a notification. Errors are only logged.
type NotificationHandler func(ctx context.Context, params json.RawMessage) error

type lifecycle int

const (
	stateNew lifecycle = iota
	stateActive
	stateShutdown
)

type inflight struct {
	cancel context.CancelFunc
}

// Server is an LSP server bound to one protocol stream. Register handlers
// before calling Serve.
type Server struct {
	out           *MessageWriter
	log           *slog.Logger
	requests      map[string]RequestHandler
	notifications map[string]NotificationHandler

	// documents holds the open editor buffers.
	documents *DocumentStore

	// scheduler debounces didChange Tier-1 analysis and tracks in-flight runs.
	scheduler *diagnosticScheduler
	// tier2Scheduler debounces idle Tier-2 (workspace-scope) analysis.
	tier2Scheduler *diagnosticScheduler
	// finsql manages NAV finsql.exe compilation and result watching (E12.2).
	finsql *FinsqlController
	// navStatus tracks read-only NAV DB object status and diff cache.
	navStatus *NavStatusController
	// navSyncFactory builds the NAV Sync service of a request; nil uses navsync.New.
	navSyncFactory navSyncServiceFactory
	// navSyncCache holds exported NAV objects shared by all NAV Sync requests.
	navSyncCache *navsync.ExportCache
	// navSyncWarmCtx is cancelled on shutdown and stops background warms.
	navSyncWarmCtx    context.Context
	navSyncWarmCancel context.CancelFunc
	// navSyncWarming marks the workspace roots with a background warm in flight.
	navSyncWarming map[string]bool
	// navChecks tracks closed-document diagnostics per root under analysisMu.
	navChecks map[string]*navCheckState
	// testScenarios holds the test-scenario index of each workspace root.
	testScenarios *testScenarioCache
	// testRunnerFactory builds the NAV test runner of one request; nil uses navtest.NewRunner.
	testRunnerFactory navTestRunnerFactory
	// testRunLocks serializes NAV test runs per database (see testRunDBKey).
	testRunLocks map[string]chan struct{}

	// docCache is the single per-document cache (parsed layer, semantic bind
	// layer, Tier-1/Tier-2 incremental analysis and diagnostics state).
	*docCache

	// state is touched only by the Serve read loop.
	state lifecycle
	wg    sync.WaitGroup

	mu               sync.Mutex
	encoding         PositionEncoding
	pending          map[string]*inflight
	configLoader     ConfigLoader
	workspaceRoot    string
	workspaceFolders []string
	workspaces       map[string]*workspaceEntry
	folderRoots      map[string]string
	overlayStores    map[string]*workspace.Store
	clientSettings   clientSettings
	workDoneProgress bool
	stopped          bool
	analyzeHook      func(context.Context, DocumentSnapshot) error
	onTier1Complete  func(DocumentSnapshot)
	workspaceStore   *workspace.Store
	workspaceConfig  *workspaceSettings
	explicitStore    bool
}

// NewServer returns a server that writes protocol messages to stdout and
// logs to logger. A nil logger discards logs. The default document sync
// handlers (didOpen, didChange, didSave, didClose) are registered.
func NewServer(stdout io.Writer, logger *slog.Logger) *Server {
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	warmCtx, warmCancel := context.WithCancel(context.Background())
	s := &Server{
		out:               NewMessageWriter(stdout),
		log:               logger,
		requests:          make(map[string]RequestHandler),
		notifications:     make(map[string]NotificationHandler),
		documents:         NewDocumentStore(),
		scheduler:         newDiagnosticScheduler(DefaultTier1Debounce),
		tier2Scheduler:    newDiagnosticScheduler(DefaultTier2Debounce),
		docCache:          newDocCache(),
		navSyncCache:      navsync.NewExportCache(512),
		navSyncWarmCtx:    warmCtx,
		navSyncWarmCancel: warmCancel,
		navSyncWarming:    make(map[string]bool),
		navChecks:         make(map[string]*navCheckState),
		testScenarios:     newTestScenarioCache(),
		testRunLocks:      make(map[string]chan struct{}),
		encoding:          PositionEncodingUTF16,
		pending:           make(map[string]*inflight),
		workspaces:        make(map[string]*workspaceEntry),
		folderRoots:       make(map[string]string),
		overlayStores:     make(map[string]*workspace.Store),
	}
	s.finsql = NewFinsqlController(s, s.publishFinsqlDiagnostics)
	s.navStatus = NewNavStatusController(s)
	s.registerDocumentSync()
	s.registerFormatting()
	s.registerOnTypeFormatting()
	s.registerDocumentSymbols()
	s.registerWorkspaceSymbols()
	s.registerWorkspaceHandlers()
	s.registerNavigation()
	s.registerHover()
	s.HandleRequest("textDocument/signatureHelp", s.handleSignatureHelp)
	s.registerRename()
	s.registerCompletion()
	s.registerInlayHints()
	s.registerSemanticTokens()
	s.HandleRequest("textDocument/codeAction", s.handleCodeAction)
	s.HandleNotification(NotificationNavFocus, s.handleNavFocus)
	s.HandleRequest(RequestNavExportObject, s.handleNavExportObject)
	s.registerNavSync()
	s.registerGitLabMR()
	s.registerTestScenarios()
	s.registerTestRun()
	s.HandleRequest("workspace/executeCommand", s.handleExecuteCommand)
	return s
}

// HandleRequest registers the handler for a request method.
func (s *Server) HandleRequest(method string, h RequestHandler) {
	s.requests[method] = h
}

// HandleNotification registers the handler for a notification method.
func (s *Server) HandleNotification(method string, h NotificationHandler) {
	s.notifications[method] = h
}

// Documents returns the server's in-memory document store. It is intended
// for diagnostics, formatting and code-action handlers built on top of the
// document sync layer.
func (s *Server) Documents() *DocumentStore {
	return s.documents
}

// DocumentSnapshot returns the current snapshot of the open document at uri.
func (s *Server) DocumentSnapshot(uri string) (DocumentSnapshot, bool) {
	return s.documents.Get(uri)
}

// SetConfigLoader installs the configuration loader used for documents. A
// nil loader restores the default file-based loader.
func (s *Server) SetConfigLoader(loader ConfigLoader) {
	s.mu.Lock()
	s.configLoader = loader
	s.mu.Unlock()
}

// WorkspaceRoot returns the first workspace folder resolved in initialize (or
// set with SetWorkspaceRoot). It is kept for callers that predate multi-root.
func (s *Server) WorkspaceRoot() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.workspaceRoot
}

// SetWorkspaceRoot overrides the workspace root used for config discovery and
// treats it as the single workspace folder.
func (s *Server) SetWorkspaceRoot(root string) {
	s.mu.Lock()
	s.workspaceRoot = root
	if root != "" {
		s.workspaceFolders = []string{root}
	} else {
		s.workspaceFolders = nil
	}
	s.folderRoots = make(map[string]string)
	s.mu.Unlock()
}

// PositionEncoding returns the encoding agreed in initialize.
// Before initialize it is UTF-16.
func (s *Server) PositionEncoding() PositionEncoding {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.encoding
}

// Notify sends a notification to the client. It is safe for concurrent use.
func (s *Server) Notify(method string, params any) error {
	return s.out.WriteMessage(notification{JSONRPC: jsonrpcVersion, Method: method, Params: params})
}

// Serve reads messages from in until the exit notification, end of input,
// or a fatal framing error. It waits for in-flight requests, then returns
// the process exit code: 0 after shutdown, 1 otherwise.
func (s *Server) Serve(in io.Reader) int {
	ctx, cancel := context.WithCancel(context.Background())
	defer func() {
		s.mu.Lock()
		s.stopped = true
		s.mu.Unlock()
		cancel()
		s.navSyncWarmCancel()
		s.scheduler.stop()
		s.tier2Scheduler.stop()
		if s.navStatus != nil {
			s.navStatus.Stop()
		}
		if s.finsql != nil {
			s.finsql.Stop()
		}
		s.clearIncrementalCaches()
		s.wg.Wait()
	}()

	reader := NewMessageReader(in)
	for {
		body, err := reader.ReadMessage()
		switch {
		case err == nil:
		case isEOF(err):
			s.log.Info("lsp input closed")
			return s.exitCode()
		case errors.Is(err, ErrMessageTooLarge):
			s.log.Error("lsp message rejected", "err", err)
			s.writeError(nil, CodeInvalidRequest, err.Error(), nil)
			continue
		default:
			s.log.Error("lsp framing error, stopping", "err", err)
			s.writeError(nil, CodeParseError, err.Error(), nil)
			return 1
		}
		if s.handle(ctx, body) {
			s.log.Info("lsp exit")
			return s.exitCode()
		}
	}
}

func (s *Server) exitCode() int {
	if s.state == stateShutdown {
		return 0
	}
	return 1
}

// handle processes one message and reports whether the server must exit.
func (s *Server) handle(ctx context.Context, body []byte) (exit bool) {
	if !json.Valid(body) {
		s.writeError(nil, CodeParseError, "parse error", nil)
		return false
	}
	if trimmed := bytes.TrimLeft(body, " \t\r\n"); len(trimmed) > 0 && trimmed[0] == '[' {
		s.writeError(nil, CodeInvalidRequest, "batch requests are not supported", nil)
		return false
	}
	var msg incomingMessage
	if err := json.Unmarshal(body, &msg); err != nil || msg.JSONRPC != jsonrpcVersion {
		s.writeError(nil, CodeInvalidRequest, "invalid JSON-RPC 2.0 message", nil)
		return false
	}
	if msg.Method == "" {
		// Responses to server-initiated requests are not expected; ignore them.
		if len(msg.Result) == 0 && len(msg.Error) == 0 {
			s.writeError(nil, CodeInvalidRequest, "missing method", nil)
		}
		return false
	}
	if len(msg.ID) == 0 {
		return s.handleNotification(ctx, msg)
	}
	s.handleRequest(ctx, msg)
	return false
}

func (s *Server) handleNotification(ctx context.Context, msg incomingMessage) (exit bool) {
	switch msg.Method {
	case "exit":
		if s.state != stateShutdown {
			s.log.Warn("lsp exit without shutdown")
		}
		return true
	case "initialized":
		return false
	case "$/cancelRequest":
		s.cancelRequest(msg.Params)
		return false
	}
	if s.state != stateActive {
		s.log.Debug("lsp notification dropped", "method", msg.Method)
		return false
	}
	h := s.notifications[msg.Method]
	if h == nil {
		s.log.Debug("lsp unknown notification ignored", "method", msg.Method)
		return false
	}
	if _, err := s.guard(msg.Method, func() (any, error) {
		return nil, h(ctx, msg.Params)
	}); err != nil {
		s.log.Error("lsp notification failed", "method", msg.Method, "err", err)
	}
	return false
}

func (s *Server) handleRequest(ctx context.Context, msg incomingMessage) {
	if _, ok := requestKey(msg.ID); !ok {
		s.writeError(nil, CodeInvalidRequest, "invalid request id", nil)
		return
	}
	switch {
	case s.state == stateNew && msg.Method != "initialize":
		s.writeError(msg.ID, CodeServerNotInitialized, "server not initialized", nil)
	case s.state == stateShutdown:
		s.writeError(msg.ID, CodeInvalidRequest, "server is shut down", nil)
	case msg.Method == "initialize":
		s.initialize(msg)
	case msg.Method == "shutdown":
		s.state = stateShutdown
		s.log.Info("lsp shutdown")
		s.writeResult(msg.ID, nil)
	default:
		h := s.requests[msg.Method]
		if h == nil {
			s.writeError(msg.ID, CodeMethodNotFound, "method not found: "+msg.Method, nil)
			return
		}
		s.dispatch(ctx, msg, h)
	}
}

func (s *Server) initialize(msg incomingMessage) {
	if s.state != stateNew {
		s.writeError(msg.ID, CodeInvalidRequest, "server already initialized", nil)
		return
	}
	var params InitializeParams
	if trimmed := bytes.TrimSpace(msg.Params); len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null")) {
		if err := json.Unmarshal(trimmed, &params); err != nil {
			s.writeError(msg.ID, CodeInvalidParams, "invalid initialize params: "+err.Error(), nil)
			return
		}
	}
	encoding := negotiatePositionEncoding(params.Capabilities)
	root := resolveWorkspaceRoot(params)
	folders := resolveWorkspaceFolders(params)
	showFormat := parseInitShowFormat(params.InitializationOptions)
	fixScope := parseInitFixScope(params.InitializationOptions)
	formatGroupThreshold := parseInitFormatGroupThreshold(params.InitializationOptions)
	workDoneProgress := params.Capabilities.Window != nil && params.Capabilities.Window.WorkDoneProgress

	s.mu.Lock()
	s.encoding = encoding
	if len(folders) > 0 {
		s.workspaceFolders = folders
		s.workspaceRoot = folders[0]
		root = folders[0]
	} else if root != "" {
		s.workspaceRoot = root
		if len(s.workspaceFolders) == 0 {
			s.workspaceFolders = []string{root}
			folders = []string{root}
		}
	}
	if showFormat != nil {
		s.clientSettings.showFormat = showFormat
	}
	if fixScope != nil {
		s.clientSettings.fixScope = fixScope
	}
	if formatGroupThreshold != nil {
		s.clientSettings.formatGroupThreshold = formatGroupThreshold
	}
	s.workDoneProgress = workDoneProgress
	explicit := s.explicitStore
	s.mu.Unlock()
	if !explicit && len(folders) > 0 {
		s.initWorkspaces(folders)
	}
	s.syncFinsqlWatchDirs()
	s.state = stateActive
	s.log.Info("lsp initialize", "client", params.ClientInfo.Name, "positionEncoding", string(encoding), "workspaceRoot", root, "workspaceFolders", len(folders))

	s.writeResult(msg.ID, InitializeResult{
		Capabilities: ServerCapabilities{
			PositionEncoding: encoding,
			TextDocumentSync: &TextDocumentSyncOptions{
				OpenClose: true,
				Change:    TextDocumentSyncKindIncremental,
				Save:      &SaveOptions{IncludeText: true},
			},
			CodeActionProvider: &CodeActionOptions{
				CodeActionKinds: []string{
					CodeActionKindQuickFix,
					CodeActionKindRefactorExtract,
					CodeActionKindSourceFixAllRipSide,
					CodeActionKindFinsqlCompile,
				},
			},
			DocumentFormattingProvider:      true,
			DocumentRangeFormattingProvider: true,
			DocumentOnTypeFormattingProvider: &DocumentOnTypeFormattingOptions{
				FirstTriggerCharacter: "\n",
				MoreTriggerCharacter:  []string{";", " ", "(", ")", ".", ",", ":"},
			},
			DocumentSymbolProvider:  true,
			WorkspaceSymbolProvider: true,
			DefinitionProvider:      true,
			ReferencesProvider:      true,
			HoverProvider:           true,
			RenameProvider:          &RenameOptions{PrepareProvider: true},
			CompletionProvider: &CompletionOptions{
				TriggerCharacters: []string{".", ":", ";", "["},
			},
			SignatureHelpProvider: &SignatureHelpOptions{
				TriggerCharacters:   []string{"(", ","},
				RetriggerCharacters: []string{")"},
			},
			InlayHintProvider: true,
			SemanticTokensProvider: &SemanticTokensOptions{
				Legend: DefaultSemanticTokensLegend(),
				Full:   true,
				Range:  true,
			},
			ExecuteCommandProvider: &ExecuteCommandOptions{
				Commands: []string{CommandFinsqlCompile, CommandNavRefreshStatus, CommandNavExportToFile},
			},
			Workspace: &WorkspaceServerCapabilities{
				WorkspaceFolders: &WorkspaceFoldersServerCapabilities{
					Supported:           true,
					ChangeNotifications: true,
				},
			},
		},
		ServerInfo: &ServerInfo{Name: serverName, Version: version.Version},
	})
}

// resolveWorkspaceFolders returns all deduplicated workspace folder paths.
// workspaceFolders wins over rootUri; when absent it falls back to the legacy
// single-root resolution.
func resolveWorkspaceFolders(params InitializeParams) []string {
	if len(params.WorkspaceFolders) > 0 {
		out := make([]string, 0, len(params.WorkspaceFolders))
		seen := make(map[string]bool, len(params.WorkspaceFolders))
		for _, wf := range params.WorkspaceFolders {
			if wf.URI == "" {
				continue
			}
			p, ok := FileURIToPath(wf.URI)
			if !ok || p == "" {
				continue
			}
			key := normalizedPathKey(p)
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, p)
		}
		return out
	}
	if root := resolveWorkspaceRoot(params); root != "" {
		return []string{root}
	}
	return nil
}

func resolveWorkspaceRoot(params InitializeParams) string {
	if params.RootURI != "" {
		if p, ok := FileURIToPath(params.RootURI); ok {
			return p
		}
	}
	for _, wf := range params.WorkspaceFolders {
		if wf.URI == "" {
			continue
		}
		if p, ok := FileURIToPath(wf.URI); ok {
			return p
		}
	}
	if params.RootPath != "" {
		// A Windows client may talk to a POSIX server. As for rootUri,
		// preserve absolute drive and UNC paths instead of prepending cwd.
		p := params.RootPath
		if (len(p) >= 3 && isASCIIAlpha(p[0]) && p[1] == ':' && (p[2] == '/' || p[2] == '\\')) || strings.HasPrefix(p, `\\`) {
			if root, ok := FileURIToPath(PathToFileURI(p)); ok {
				return root
			}
		}
		if abs, err := filepath.Abs(p); err == nil {
			return abs
		}
		return params.RootPath
	}
	return ""
}

func parseInitShowFormat(raw json.RawMessage) *bool {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	var opts struct {
		ShowFormatDiagnostics *bool `json:"showFormatDiagnostics"`
		LSP                   *struct {
			ShowFormatDiagnostics *bool `json:"showFormatDiagnostics"`
		} `json:"lsp"`
	}
	if err := json.Unmarshal(trimmed, &opts); err != nil {
		return nil
	}
	v := opts.ShowFormatDiagnostics
	if v == nil && opts.LSP != nil {
		v = opts.LSP.ShowFormatDiagnostics
	}
	if v == nil {
		return nil
	}
	b := *v
	return &b
}

func parseInitFixScope(raw json.RawMessage) *string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	var opts struct {
		FixScope *string `json:"fixScope"`
		LSP      *struct {
			FixScope *string `json:"fixScope"`
		} `json:"lsp"`
	}
	if err := json.Unmarshal(trimmed, &opts); err != nil {
		return nil
	}
	v := opts.FixScope
	if v == nil && opts.LSP != nil {
		v = opts.LSP.FixScope
	}
	if v == nil {
		return nil
	}
	scope := strings.ToLower(strings.TrimSpace(*v))
	switch scope {
	case "":
		return &scope
	case config.LSPFixScopeDiff, config.LSPFixScopeFile:
		return &scope
	default:
		return nil
	}
}

// parseInitFormatGroupThreshold reads formatGroupThreshold from
// initializationOptions (top level or under "lsp"). Missing, null, invalid or
// negative values yield nil so that .ripside.json stays in effect; 0 is a
// valid override that disables grouping.
func parseInitFormatGroupThreshold(raw json.RawMessage) *int {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	var opts struct {
		FormatGroupThreshold *int `json:"formatGroupThreshold"`
		LSP                  *struct {
			FormatGroupThreshold *int `json:"formatGroupThreshold"`
		} `json:"lsp"`
	}
	if err := json.Unmarshal(trimmed, &opts); err != nil {
		return nil
	}
	v := opts.FormatGroupThreshold
	if v == nil && opts.LSP != nil {
		v = opts.LSP.FormatGroupThreshold
	}
	if v == nil || *v < 0 {
		return nil
	}
	n := *v
	return &n
}

// negotiatePositionEncoding picks UTF-8 when the client offers it and
// UTF-16 otherwise, which is the LSP default.
func negotiatePositionEncoding(caps ClientCapabilities) PositionEncoding {
	if caps.General != nil {
		for _, enc := range caps.General.PositionEncodings {
			if enc == string(PositionEncodingUTF8) {
				return PositionEncodingUTF8
			}
		}
	}
	return PositionEncodingUTF16
}

func (s *Server) dispatch(base context.Context, msg incomingMessage, h RequestHandler) {
	key, _ := requestKey(msg.ID)
	ctx, cancel := context.WithCancel(base)
	call := &inflight{cancel: cancel}

	s.mu.Lock()
	s.pending[key] = call
	s.mu.Unlock()

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		result, err := s.guard(msg.Method, func() (any, error) {
			return h(ctx, msg.Params)
		})
		cancelled := ctx.Err() != nil || errors.Is(err, context.Canceled)
		cancel()

		s.mu.Lock()
		if s.pending[key] == call {
			delete(s.pending, key)
		}
		s.mu.Unlock()

		var rerr *ResponseError
		switch {
		case cancelled:
			s.writeError(msg.ID, CodeRequestCancelled, "request cancelled", nil)
		case errors.As(err, &rerr):
			s.writeError(msg.ID, rerr.Code, rerr.Message, rerr.Data)
		case err != nil:
			s.writeError(msg.ID, CodeInternalError, err.Error(), nil)
		default:
			s.writeResult(msg.ID, result)
		}
	}()
}

// cancelRequest cancels the pending request with the ID in params.
// Unknown IDs are ignored.
func (s *Server) cancelRequest(params json.RawMessage) {
	var p CancelParams
	if err := json.Unmarshal(params, &p); err != nil {
		s.log.Debug("lsp invalid $/cancelRequest", "err", err)
		return
	}
	key, ok := requestKey(p.ID)
	if !ok {
		return
	}
	s.mu.Lock()
	call := s.pending[key]
	s.mu.Unlock()
	if call != nil {
		call.cancel()
	}
}

// guard runs fn and turns a panic into an error, so one bad handler
// cannot take the server down.
func (s *Server) guard(method string, fn func() (any, error)) (result any, err error) {
	defer func() {
		if r := recover(); r != nil {
			s.log.Error("lsp handler panicked", "method", method, "panic", r, "stack", string(debug.Stack()))
			result, err = nil, errors.New("internal error")
		}
	}()
	return fn()
}

// requestKey maps a JSON-RPC id (number or string) to a map key, so that
// numerically equal ids such as 1 and 1.0 match. ok is false for ids of
// any other type.
func requestKey(raw json.RawMessage) (key string, ok bool) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return "", false
	}
	switch x := v.(type) {
	case string:
		return "s:" + x, true
	case json.Number:
		f, err := x.Float64()
		if err != nil {
			return "", false
		}
		return "n:" + strconv.FormatFloat(f, 'g', -1, 64), true
	case nil:
		return "null", true
	}
	return "", false
}

func (s *Server) writeResult(id json.RawMessage, result any) {
	s.send(successResponse{JSONRPC: jsonrpcVersion, ID: id, Result: result})
}

func (s *Server) writeError(id json.RawMessage, code int, message string, data any) {
	s.send(errorResponse{JSONRPC: jsonrpcVersion, ID: id, Error: &ResponseError{Code: code, Message: message, Data: data}})
}

func (s *Server) handleExecuteCommand(ctx context.Context, params json.RawMessage) (any, error) {
	var p ExecuteCommandParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, &ResponseError{Code: CodeInvalidParams, Message: "invalid executeCommand params: " + err.Error()}
	}
	switch p.Command {
	case CommandFinsqlCompile:
		return s.finsql.HandleExecuteCommand(ctx, params)
	case CommandNavRefreshStatus:
		if s.navStatus == nil {
			return nil, nil
		}
		return s.navStatus.HandleRefreshCommand(ctx, p.Arguments)
	case CommandNavExportToFile:
		if s.navStatus == nil {
			return nil, &ResponseError{Code: CodeInternalError, Message: "NAV status controller is unavailable"}
		}
		return s.navStatus.HandleExportToFileCommand(ctx, p.Arguments)
	default:
		return nil, &ResponseError{Code: CodeInvalidParams, Message: "unknown command: " + p.Command}
	}
}

func (s *Server) send(msg any) {
	if err := s.out.WriteMessage(msg); err != nil {
		s.log.Error("lsp write failed", "err", err)
	}
}
