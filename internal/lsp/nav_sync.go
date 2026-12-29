package lsp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"prereviewcal/internal/config"
	"prereviewcal/internal/finsql"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/navsync"
)

// JSON-RPC methods of the stateless NAV Sync v2 protocol. Each request is
// self-contained: no plan or backup is kept between calls.
const (
	RequestNavSyncStatus   = "prereviewcal/navSyncStatus"
	RequestNavSyncBaseRefs = "prereviewcal/navSyncBaseRefs"
	RequestNavSyncSummary  = "prereviewcal/navSyncSummary"
	RequestNavSyncCheck    = "prereviewcal/navSyncCheck"
	RequestNavSyncList     = "prereviewcal/navSyncList"
	RequestNavSyncRun      = "prereviewcal/navSyncRun"
	RequestNavSyncDiff     = "prereviewcal/navSyncDiff"
)

const (
	// NotificationNavSyncUpdated tells the client that cached NAV Sync
	// changed-line counts became available and the NAV Sync view should refresh.
	NotificationNavSyncUpdated = "prereviewcal/navSyncUpdated"
	// DefaultNavSyncWarmLimit caps how many modified objects one background
	// warm may export. Larger sets are left uncached.
	DefaultNavSyncWarmLimit = 30
)

// NavSyncUpdatedNotification is the parameter payload of NotificationNavSyncUpdated.
type NavSyncUpdatedNotification struct {
	WorkspaceURI string `json:"workspaceUri,omitempty"`
}

// NavSyncStatusParams are the parameters of RequestNavSyncStatus.
type NavSyncStatusParams struct {
	WorkspaceURI string `json:"workspaceUri,omitempty"`
	BaseRef      string `json:"baseRef,omitempty"`
	AutoBase     bool   `json:"autoBase,omitempty"`
}

// NavSyncBaseRefsParams are the parameters of RequestNavSyncBaseRefs.
type NavSyncBaseRefsParams struct {
	WorkspaceURI string `json:"workspaceUri,omitempty"`
}

// NavSyncListParams are the parameters of RequestNavSyncList.
type NavSyncListParams struct {
	WorkspaceURI string             `json:"workspaceUri,omitempty"`
	Mode         string             `json:"mode"`
	BaseRef      string             `json:"baseRef,omitempty"`
	AutoBase     bool               `json:"autoBase,omitempty"`
	Keys         []finsql.ObjectKey `json:"keys,omitempty"`
}

// NavSyncRunParams are the parameters of RequestNavSyncRun.
type NavSyncRunParams struct {
	WorkspaceURI string             `json:"workspaceUri,omitempty"`
	Mode         string             `json:"mode"`
	BaseRef      string             `json:"baseRef,omitempty"`
	AutoBase     bool               `json:"autoBase,omitempty"`
	Keys         []finsql.ObjectKey `json:"keys,omitempty"`
	All          bool               `json:"all,omitempty"`
	Modified     *bool              `json:"modified,omitempty"`
	Compile      *bool              `json:"compile,omitempty"`
}

// NavSyncDiffParams are the parameters of RequestNavSyncDiff.
type NavSyncDiffParams struct {
	WorkspaceURI string           `json:"workspaceUri,omitempty"`
	Key          finsql.ObjectKey `json:"key"`
	BaseRef      string           `json:"baseRef,omitempty"`
	AutoBase     bool             `json:"autoBase,omitempty"`
}

// navSyncService is the part of navsync.Service used by the LSP handlers.
type navSyncService interface {
	Status(ctx context.Context, base navsync.Base) (navsync.Status, error)
	List(ctx context.Context, req navsync.ListRequest) (navsync.ListResult, error)
	Summary(ctx context.Context, base navsync.Base) (navsync.SummaryResult, error)
	DiffObject(ctx context.Context, key finsql.ObjectKey, base navsync.Base) (navsync.Diff, error)
	Run(ctx context.Context, req navsync.RunRequest) (navsync.RunResult, error)
	WarmModifiedCache(ctx context.Context, base navsync.Base, maxObjects int) (int, error)
}

// navSyncServiceFactory builds the service of one request. Server.navSyncFactory
// overrides it in tests; nil selects navsync.New.
type navSyncServiceFactory func(opts navsync.Options) (navSyncService, error)

var errNavSyncUnsavedDocument = errors.New("document has unsaved changes")

func (s *Server) registerNavSync() {
	s.HandleRequest(RequestNavSyncStatus, s.handleNavSyncStatus)
	s.HandleRequest(RequestNavSyncBaseRefs, s.handleNavSyncBaseRefs)
	s.HandleRequest(RequestNavSyncSummary, s.handleNavSyncSummary)
	s.HandleRequest(RequestNavSyncCheck, s.handleNavSyncCheck)
	s.HandleRequest(RequestNavSyncList, s.handleNavSyncList)
	s.HandleRequest(RequestNavSyncRun, s.handleNavSyncRun)
	s.HandleRequest(RequestNavSyncDiff, s.handleNavSyncDiff)
}

func (s *Server) handleNavSyncStatus(ctx context.Context, params json.RawMessage) (any, error) {
	var p NavSyncStatusParams
	if err := decodeNavSyncParams(params, &p); err != nil {
		return nil, err
	}
	_, svc, err := s.navSyncFor(p.WorkspaceURI, nil)
	if err != nil {
		return nil, err
	}
	res, err := svc.Status(ctx, navsync.Base{Ref: p.BaseRef, Auto: p.AutoBase})
	if err != nil {
		return nil, navSyncResponseError(err)
	}
	return res, nil
}

// handleNavSyncBaseRefs reads the branch catalog directly, so it works even
// when finsql or the NAV database is not configured or reachable.
func (s *Server) handleNavSyncBaseRefs(ctx context.Context, params json.RawMessage) (any, error) {
	var p NavSyncBaseRefsParams
	if err := decodeNavSyncParams(params, &p); err != nil {
		return nil, err
	}
	root, cfg, err := s.navSyncWorkspace(p.WorkspaceURI)
	if err != nil {
		return nil, err
	}
	refs, err := navsync.ListBaseRefs(ctx, root, cfg.NavSync.EffectiveBaseRef())
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, navSyncResponseError(err)
		}
		return nil, navSyncFail(cfg.LanguageValue(), i18n.NavSyncCodeInvalidGit)
	}
	return refs, nil
}

func (s *Server) handleNavSyncSummary(ctx context.Context, params json.RawMessage) (any, error) {
	var p NavSyncStatusParams
	if err := decodeNavSyncParams(params, &p); err != nil {
		return nil, err
	}
	root, svc, err := s.navSyncFor(p.WorkspaceURI, nil)
	if err != nil {
		return nil, err
	}
	base := navsync.Base{Ref: p.BaseRef, Auto: p.AutoBase}
	res, err := svc.Summary(ctx, base)
	if err != nil {
		return nil, navSyncResponseError(err)
	}
	needWarm := 0
	for _, item := range res.Modified {
		if item.ChangedLines == nil && item.Warning != i18n.NavSyncCodeNewObject && item.Path != "" {
			needWarm++
		}
	}
	if needWarm > 0 && needWarm <= DefaultNavSyncWarmLimit {
		s.scheduleNavSyncWarm(root, svc, base)
	}
	return res, nil
}

// scheduleNavSyncWarm starts a background export of the modified objects of
// root that lack a cached changed-line count. At most one warm runs per root.
// A successful warm sends NotificationNavSyncUpdated so the client refreshes.
func (s *Server) scheduleNavSyncWarm(root string, svc navSyncService, base navsync.Base) {
	key := normalizedPathKey(root)
	s.mu.Lock()
	if s.stopped || s.navSyncWarming[key] {
		s.mu.Unlock()
		return
	}
	s.navSyncWarming[key] = true
	s.wg.Add(1)
	warmCtx := s.navSyncWarmCtx
	s.mu.Unlock()

	go func() {
		defer s.wg.Done()
		defer func() {
			s.mu.Lock()
			delete(s.navSyncWarming, key)
			s.mu.Unlock()
		}()
		warmed, err := svc.WarmModifiedCache(warmCtx, base, DefaultNavSyncWarmLimit)
		if err != nil || warmed <= 0 || warmCtx.Err() != nil {
			s.log.Debug("lsp navSync warm finished without updates", "root", root, "warmed", warmed, "err", err)
			return
		}
		s.mu.Lock()
		stopped := s.stopped
		s.mu.Unlock()
		if stopped {
			return
		}
		if err := s.Notify(NotificationNavSyncUpdated, NavSyncUpdatedNotification{WorkspaceURI: PathToFileURI(root)}); err != nil {
			s.log.Debug("lsp navSync update notification failed", "root", root, "err", err)
		}
	}()
}

func (s *Server) handleNavSyncList(ctx context.Context, params json.RawMessage) (any, error) {
	var p NavSyncListParams
	if err := decodeNavSyncParams(params, &p); err != nil {
		return nil, err
	}
	_, svc, err := s.navSyncFor(p.WorkspaceURI, nil)
	if err != nil {
		return nil, err
	}
	res, err := svc.List(ctx, navsync.ListRequest{
		Mode: p.Mode,
		Base: navsync.Base{Ref: p.BaseRef, Auto: p.AutoBase},
		Keys: p.Keys,
	})
	if err != nil {
		return nil, navSyncResponseError(err)
	}
	return res, nil
}

func (s *Server) handleNavSyncRun(ctx context.Context, params json.RawMessage) (any, error) {
	var p NavSyncRunParams
	if err := decodeNavSyncParams(params, &p); err != nil {
		return nil, err
	}
	progress := s.BeginProgress(s.finsql.nextProgressToken(), "PreReviewCAL: NAV Sync "+p.Mode, "")
	defer progress.End("")
	root, svc, err := s.navSyncFor(p.WorkspaceURI, func(done, total int, key finsql.ObjectKey, step string) {
		pct := 0
		if total > 0 {
			pct = done * 100 / total
		}
		progress.Report(fmt.Sprintf("%s %s %d", step, key.Type, key.ID), &pct)
	})
	if err != nil {
		return nil, err
	}
	res, err := svc.Run(ctx, navsync.RunRequest{
		Mode:     p.Mode,
		Base:     navsync.Base{Ref: p.BaseRef, Auto: p.AutoBase},
		Keys:     p.Keys,
		All:      p.All,
		Modified: p.Modified,
		Compile:  p.Compile,
	})
	if err != nil {
		return nil, navSyncResponseError(err)
	}
	s.applyNavSyncRunEffects(root, res)
	return res, nil
}

func (s *Server) handleNavSyncDiff(ctx context.Context, params json.RawMessage) (any, error) {
	var p NavSyncDiffParams
	if err := decodeNavSyncParams(params, &p); err != nil {
		return nil, err
	}
	_, svc, err := s.navSyncFor(p.WorkspaceURI, nil)
	if err != nil {
		return nil, err
	}
	res, err := svc.DiffObject(ctx, p.Key, navsync.Base{Ref: p.BaseRef, Auto: p.AutoBase})
	if err != nil {
		return nil, navSyncResponseError(err)
	}
	return res, nil
}

// applyNavSyncRunEffects refreshes finsql diagnostics of the open documents a
// run touched. An empty set clears stale finsql diagnostics. The NAV status
// bar is refreshed after any successful step.
func (s *Server) applyNavSyncRunEffects(root string, res navsync.RunResult) {
	enc := s.PositionEncoding()
	for _, step := range res.Steps {
		if step.Path == "" {
			continue
		}
		uri := PathToFileURI(filepath.Join(root, filepath.FromSlash(step.Path)))
		snap, ok := s.documents.Get(uri)
		if !ok {
			continue
		}
		s.finsql.PublishDiagnostics(snap.URI, convertFinsqlDiagnostics(snap, enc, step.Diagnostics))
	}
	if res.Succeeded > 0 && s.navStatus != nil {
		s.navStatus.ResetAndRefresh(s.documents.snapshots())
	}
}

// navSyncGuard reports errNavSyncUnsavedDocument when the editor holds unsaved
// changes for absPath. The match compares canonical paths, so case and symlink
// differences between the editor path and the Git root do not hide a buffer.
func (s *Server) navSyncGuard() func(absPath string) error {
	return func(absPath string) error {
		for _, snap := range s.documents.snapshots() {
			if snap.Text == snap.savedText || snap.Path == "" {
				continue
			}
			if navSyncCanonicalPath(snap.Path) == navSyncCanonicalPath(absPath) {
				return errNavSyncUnsavedDocument
			}
		}
		return nil
	}
}

func navSyncCanonicalPath(p string) string {
	if real, err := filepath.EvalSymlinks(p); err == nil {
		p = real
	}
	return normalizedPathKey(p)
}

// navSyncFor resolves the workspace, loads its configuration and builds the
// NAV Sync service for one request. It returns the workspace root too.
func (s *Server) navSyncFor(workspaceURI string, progress func(done, total int, key finsql.ObjectKey, step string)) (string, navSyncService, error) {
	root, cfg, err := s.navSyncWorkspace(workspaceURI)
	if err != nil {
		return "", nil, err
	}
	factory := s.navSyncFactory
	if factory == nil {
		factory = defaultNavSyncService
	}
	svc, err := factory(navsync.Options{Workspace: root, Config: cfg, Progress: progress, Guard: s.navSyncGuard(), Cache: s.navSyncCache})
	if err != nil {
		return "", nil, navSyncResponseError(err)
	}
	return root, svc, nil
}

func defaultNavSyncService(opts navsync.Options) (navSyncService, error) {
	svc, err := navsync.New(opts)
	if err != nil {
		return nil, err
	}
	return svc, nil
}

// navSyncWorkspace resolves the workspace root and loads its configuration.
func (s *Server) navSyncWorkspace(workspaceURI string) (string, *config.Config, error) {
	root, err := s.navSyncRoot(workspaceURI)
	if err != nil {
		return "", nil, err
	}
	loaded, err := s.resolveNavConfig(root)
	if err != nil {
		s.log.Debug("lsp navSync config load failed", "root", root, "err", err)
		return "", nil, navSyncFail(i18n.DefaultLang, i18n.NavSyncCodeInvalidConfig)
	}
	return root, loaded.Config, nil
}

// navSyncRoot maps workspaceUri to a registered workspace folder. An empty URI
// selects the primary folder. When no folders are configured, any file URI is
// accepted.
func (s *Server) navSyncRoot(workspaceURI string) (string, error) {
	s.mu.Lock()
	primary := s.workspaceRoot
	folders := append([]string(nil), s.workspaceFolders...)
	s.mu.Unlock()

	uri := strings.TrimSpace(workspaceURI)
	if uri == "" {
		if primary == "" && len(folders) > 0 {
			primary = folders[0]
		}
		if primary == "" {
			return "", navSyncFail(i18n.DefaultLang, i18n.NavSyncCodeInvalidRequest)
		}
		return primary, nil
	}
	p, ok := FileURIToPath(uri)
	if !ok {
		return "", navSyncFail(i18n.DefaultLang, i18n.NavSyncCodeInvalidRequest)
	}
	if len(folders) == 0 {
		return p, nil
	}
	for _, folder := range folders {
		if normalizedPathKey(folder) == normalizedPathKey(p) {
			return folder, nil
		}
	}
	return "", navSyncFail(i18n.DefaultLang, i18n.NavSyncCodeInvalidRequest)
}

// decodeNavSyncParams decodes strictly. Empty and null params leave dst at its
// zero value.
func decodeNavSyncParams(raw json.RawMessage, dst any) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return &ResponseError{Code: CodeInvalidParams, Message: "invalid navSync params: " + err.Error()}
	}
	if _, err := dec.Token(); err != io.EOF {
		return &ResponseError{Code: CodeInvalidParams, Message: "invalid navSync params: unexpected data after object"}
	}
	return nil
}

func navSyncFail(lang, code string) error {
	return navSyncResponseError(&navsync.Error{Code: code, Message: i18n.NavSyncMessage(lang, code)})
}

// navSyncResponseError maps NAV Sync errors to JSON-RPC errors. The stable
// NAV Sync code is kept in Data["code"]. Other errors pass through unchanged.
func navSyncResponseError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return &ResponseError{Code: CodeRequestCancelled, Message: "request cancelled"}
	}
	var navErr *navsync.Error
	if !errors.As(err, &navErr) {
		return err
	}
	code := CodeInternalError
	switch navErr.Code {
	case i18n.NavSyncCodeInvalidRequest:
		code = CodeInvalidParams
	case i18n.NavSyncCodeCancelled:
		code = CodeRequestCancelled
	}
	return &ResponseError{Code: code, Message: navErr.Message, Data: map[string]string{"code": navErr.Code}}
}
