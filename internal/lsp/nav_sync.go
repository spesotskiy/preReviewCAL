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

	"prereviewcal/internal/config"
	"prereviewcal/internal/finsql"
	"prereviewcal/internal/gitdiff"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/navsync"
)

const (
	RequestNavSyncStatus    = "prereviewcal/navSync/status"
	RequestNavSyncList      = "prereviewcal/navSync/list"
	RequestNavSyncDiff      = "prereviewcal/navSync/diff"
	RequestNavSyncPlan      = "prereviewcal/navSync/plan"
	RequestNavSyncApply     = "prereviewcal/navSync/apply"
	RequestNavSyncOperation = "prereviewcal/navSync/operation"
	RequestNavSyncHistory   = "prereviewcal/navSync/history"
	RequestNavSyncBaseRefs  = "prereviewcal/navSync/baseRefs"
)

type navSyncParams struct {
	WorkspaceURI string            `json:"workspaceUri"`
	Request      *navsync.Request  `json:"request,omitempty"`
	Key          *finsql.ObjectKey `json:"key,omitempty"`
	PlanID       string            `json:"planId,omitempty"`
	BaseRef      string            `json:"baseRef,omitempty"`
	AutoBase     bool              `json:"autoBase,omitempty"`
	Limit        int               `json:"limit,omitempty"`
	DirtyURIs    []string          `json:"dirtyUris,omitempty"`
}

type navSyncService interface {
	StatusWith(context.Context, navsync.Base) (navsync.Status, error)
	List(context.Context, navsync.Request) (navsync.Plan, error)
	DiffObjectWith(context.Context, finsql.ObjectKey, navsync.Base) (navsync.Diff, error)
	Plan(context.Context, navsync.Request) (navsync.Plan, error)
	Apply(context.Context, string) (navsync.Result, error)
	Operation(string) (navsync.Result, error)
	History(int) ([]navsync.Result, error)
}

type navSyncServiceFactory func(navsync.Options) (navSyncService, error)

// NavSyncController exposes the editor-independent NAV Sync service over
// JSON-RPC. Every request resolves its workspace root from workspaceUri and
// never depends on an open document.
type NavSyncController struct {
	srv         *Server
	factory     navSyncServiceFactory
	mu          sync.Mutex
	progressSeq int
}

func NewNavSyncController(srv *Server) *NavSyncController {
	return &NavSyncController{
		srv: srv,
		factory: func(opts navsync.Options) (navSyncService, error) {
			return navsync.New(opts)
		},
	}
}

func (s *Server) registerNavSync() {
	s.HandleRequest(RequestNavSyncStatus, s.navSync.handleStatus)
	s.HandleRequest(RequestNavSyncList, s.navSync.handleList)
	s.HandleRequest(RequestNavSyncDiff, s.navSync.handleDiff)
	s.HandleRequest(RequestNavSyncPlan, s.navSync.handlePlan)
	s.HandleRequest(RequestNavSyncApply, s.navSync.handleApply)
	s.HandleRequest(RequestNavSyncOperation, s.navSync.handleOperation)
	s.HandleRequest(RequestNavSyncHistory, s.navSync.handleHistory)
	s.HandleRequest(RequestNavSyncBaseRefs, s.navSync.handleBaseRefs)
}

type navSyncContext struct {
	root   string
	cfg    *config.Config
	lang   string
	params navSyncParams
}

func navSyncError(lang, code string) *ResponseError {
	code = strings.ToUpper(strings.TrimSpace(code))
	return &ResponseError{
		Code:    CodeInvalidParams,
		Message: i18n.NavSyncMessage(lang, code),
		Data:    map[string]string{"code": code},
	}
}

func navSyncFail(ctx context.Context, err error, lang string) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) {
		return err
	}
	if errors.Is(err, context.DeadlineExceeded) {
		if ctx != nil && ctx.Err() != nil {
			return err
		}
		// An inner timeout without request cancellation is a localized
		// service error, not a raw internal error.
		return navSyncError(lang, i18n.NavSyncCodeUnknown)
	}
	code := i18n.NavSyncCodeUnknown
	var ne *navsync.Error
	if errors.As(err, &ne) {
		code = ne.Code
	}
	return navSyncError(lang, code)
}

func navSyncLocalPath(uri string) (string, bool) {
	raw := strings.TrimSpace(uri)
	if raw == "" {
		return "", false
	}
	if len(raw) >= 5 && strings.EqualFold(raw[:5], "file:") {
		p, ok := FileURIToPath(raw)
		if !ok {
			return "", false
		}
		raw = p
	}
	if !filepath.IsAbs(raw) {
		return "", false
	}
	abs, err := filepath.Abs(raw)
	if err != nil {
		return "", false
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", false
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.IsDir() {
		return "", false
	}
	return filepath.Clean(resolved), true
}

func (s *Server) navSyncAllowedRoots() []string {
	s.mu.Lock()
	roots := append([]string(nil), s.workspaceFolders...)
	if s.workspaceRoot != "" {
		roots = append(roots, s.workspaceRoot)
	}
	s.mu.Unlock()
	seen := map[string]bool{}
	out := make([]string, 0, len(roots))
	for _, root := range roots {
		if strings.TrimSpace(root) == "" {
			continue
		}
		abs, err := filepath.Abs(root)
		if err != nil {
			continue
		}
		if resolved, err := filepath.EvalSymlinks(abs); err == nil {
			abs = resolved
		}
		abs = filepath.Clean(abs)
		key := normalizedPathKey(abs)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, abs)
	}
	return out
}

func (c *NavSyncController) fallbackLanguage() string {
	s := c.srv
	s.mu.Lock()
	roots := append([]string(nil), s.workspaceFolders...)
	if s.workspaceRoot != "" {
		roots = append(roots, s.workspaceRoot)
	}
	s.mu.Unlock()
	for _, root := range roots {
		// Only a root with an actual config file counts; a default config
		// must not short-circuit the search on roots[0].
		if loaded, err := s.ResolveConfig(root); err == nil && loaded.Config != nil && loaded.ConfigDir != "" {
			return loaded.Config.LanguageValue()
		}
	}
	return config.DefaultLanguage
}

func (c *NavSyncController) prepare(params json.RawMessage) (navSyncContext, error) {
	fallback := c.fallbackLanguage()
	var p navSyncParams
	trimmed := strings.TrimSpace(string(params))
	if trimmed != "" && trimmed != "null" {
		if err := json.Unmarshal(params, &p); err != nil {
			return navSyncContext{}, navSyncError(fallback, i18n.NavSyncCodeInvalidRequest)
		}
	}
	if strings.TrimSpace(p.WorkspaceURI) == "" {
		return navSyncContext{}, navSyncError(fallback, i18n.NavSyncCodeInvalidRequest)
	}
	target, ok := navSyncLocalPath(p.WorkspaceURI)
	if !ok {
		return navSyncContext{}, navSyncError(fallback, i18n.NavSyncCodeInvalidRequest)
	}
	allowed := false
	for _, root := range c.srv.navSyncAllowedRoots() {
		if navSyncPathKey(root) == navSyncPathKey(target) {
			allowed = true
			break
		}
	}
	if !allowed {
		return navSyncContext{}, navSyncError(fallback, i18n.NavSyncCodeAccessDenied)
	}
	root, err := gitdiff.RepoRoot(target)
	if err != nil {
		return navSyncContext{}, navSyncError(fallback, i18n.NavSyncCodeInvalidGit)
	}
	root, err = filepath.Abs(root)
	if err != nil {
		return navSyncContext{}, navSyncError(fallback, i18n.NavSyncCodeInvalidGit)
	}
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		root = resolved
	}
	root = filepath.Clean(root)
	if navSyncPathKey(root) != navSyncPathKey(target) {
		return navSyncContext{}, navSyncError(fallback, i18n.NavSyncCodeAccessDenied)
	}
	loaded, err := c.srv.ResolveConfig(target)
	if err != nil || (loaded.ConfigDir != "" && navSyncPathKey(loaded.ConfigDir) != navSyncPathKey(root)) {
		return navSyncContext{}, navSyncError(fallback, i18n.NavSyncCodeInvalidConfig)
	}
	cfg := loaded.Config
	if cfg == nil {
		cfg = config.Default()
	}
	return navSyncContext{root: root, cfg: cfg, lang: cfg.LanguageValue(), params: p}, nil
}

func navSyncPathKey(p string) string {
	if p == "" {
		return ""
	}
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	if resolved, err := filepath.EvalSymlinks(p); err == nil {
		p = resolved
	} else if os.IsNotExist(err) {
		// New export targets may not exist yet. Resolve aliases in the
		// existing parent so dirty buffers still match the destination.
		if parent := filepath.Dir(p); parent != p {
			p = filepath.Join(navSyncPathKey(parent), filepath.Base(p))
		}
	}
	return normalizedPathKey(filepath.Clean(p))
}

func navSyncTextEqual(a, b string) bool {
	norm := func(s string) string {
		s = strings.TrimPrefix(s, "\uFEFF")
		return strings.ReplaceAll(s, "\r\n", "\n")
	}
	return norm(a) == norm(b)
}

func (c *NavSyncController) makeGuard(dirtyURIs []string) func(string) error {
	dirty := map[string]bool{}
	for _, raw := range dirtyURIs {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		p := raw
		if len(raw) >= 5 && strings.EqualFold(raw[:5], "file:") {
			decoded, ok := FileURIToPath(raw)
			if !ok {
				continue
			}
			p = decoded
		} else if strings.Contains(raw, "://") {
			continue
		}
		if key := navSyncPathKey(p); key != "" {
			dirty[key] = true
		}
	}
	return func(path string) error {
		key := navSyncPathKey(path)
		if key == "" {
			return errors.New("invalid path")
		}
		if dirty[key] {
			return errors.New("dirty document")
		}
		for _, snap := range c.srv.Documents().snapshots() {
			if snap.Path == "" || navSyncPathKey(snap.Path) != key {
				continue
			}
			data, err := os.ReadFile(path)
			if err != nil || !navSyncTextEqual(snap.Text, string(data)) {
				return errors.New("unsaved document")
			}
		}
		return nil
	}
}

func (c *NavSyncController) nextProgressToken() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.progressSeq++
	return fmt.Sprintf("prereviewcal/navsync/%d", c.progressSeq)
}

func (c *NavSyncController) call(ctx context.Context, rc navSyncContext, title string, withProgress bool, applyID string, fn func(navSyncService) (any, error)) (any, error) {
	var progress *Progress
	if withProgress {
		progress = c.srv.BeginProgress(c.nextProgressToken(), title, filepath.Base(rc.root))
	}
	endMsg := ""
	defer func() {
		if progress == nil {
			return
		}
		if ctx.Err() != nil {
			endMsg = "cancelled"
		} else if endMsg == "" {
			endMsg = "failed"
		}
		progress.End(endMsg)
	}()
	opts := navsync.Options{
		Workspace: rc.root,
		Config:    rc.cfg,
		Owner:     "vscode",
		Access:    navsync.Full,
		Guard:     c.makeGuard(rc.params.DirtyURIs),
		Progress: func(done, total int, key finsql.ObjectKey, step string) {
			if progress == nil {
				return
			}
			pct := 0
			if total > 0 {
				pct = done * 100 / total
				if pct < 0 {
					pct = 0
				}
				if pct > 100 {
					pct = 100
				}
			}
			progress.Report(fmt.Sprintf("%s %s %d", step, key.Type, key.ID), &pct)
		},
	}
	if applyID != "" {
		id := applyID
		opts.Authorize = func(plan navsync.Plan) bool { return plan.PlanID == id }
	}
	svc, err := c.factory(opts)
	if err != nil {
		return nil, navSyncFail(ctx, err, rc.lang)
	}
	result, err := fn(svc)
	if err != nil {
		return nil, navSyncFail(ctx, err, rc.lang)
	}
	endMsg = "done"
	return result, nil
}

// navSyncValidPlanID reports whether s has the persisted plan id shape:
// 32 lowercase hex characters.
func navSyncValidPlanID(s string) bool {
	if len(s) != 32 {
		return false
	}
	for _, r := range s {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

func navSyncValidKey(k finsql.ObjectKey) bool {
	t, ok := finsql.NAVIntFromObjectType(k.Type)
	if !ok || k.ID <= 0 {
		return false
	}
	name, ok := finsql.ObjectTypeFromNAVInt(t)
	return ok && name == k.Type
}

// navSyncBase merges the top-level baseRef and autoBase fields with the ones of
// a request. An explicit ref in the request wins over the top-level one. autoBase
// ignores navSync.baseRef, so combining it with any explicit ref is rejected.
func navSyncBase(rc navSyncContext, req *navsync.Request) (navsync.Base, error) {
	b := navsync.Base{Ref: rc.params.BaseRef, Auto: rc.params.AutoBase}
	if req != nil {
		if req.BaseRef != "" {
			b.Ref = req.BaseRef
		}
		b.Auto = b.Auto || req.AutoBase
	}
	if b.Auto && b.Ref != "" {
		return navsync.Base{}, navSyncError(rc.lang, i18n.NavSyncCodeInvalidRequest)
	}
	return b, nil
}

func (c *NavSyncController) handleStatus(ctx context.Context, params json.RawMessage) (any, error) {
	rc, err := c.prepare(params)
	if err != nil {
		return nil, err
	}
	base, err := navSyncBase(rc, nil)
	if err != nil {
		return nil, err
	}
	return c.call(ctx, rc, "", false, "", func(svc navSyncService) (any, error) {
		return svc.StatusWith(ctx, base)
	})
}

// handleBaseRefs lists the selectable bases from Git refs alone. It must not
// open the NAV database or create the NAV Sync store, so it bypasses c.call.
func (c *NavSyncController) handleBaseRefs(ctx context.Context, params json.RawMessage) (any, error) {
	rc, err := c.prepare(params)
	if err != nil {
		return nil, err
	}
	refs, err := navsync.ListBaseRefs(ctx, rc.root, strings.TrimSpace(rc.cfg.NavSync.BaseRef))
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, navSyncError(rc.lang, i18n.NavSyncCodeInvalidGit)
	}
	return refs, nil
}

func (c *NavSyncController) requestParams(rc navSyncContext) (navsync.Request, error) {
	if rc.params.Request == nil {
		return navsync.Request{}, navSyncError(rc.lang, i18n.NavSyncCodeInvalidRequest)
	}
	req := *rc.params.Request
	b, err := navSyncBase(rc, &req)
	if err != nil {
		return navsync.Request{}, err
	}
	req.BaseRef, req.AutoBase = b.Ref, b.Auto
	return req, nil
}

func (c *NavSyncController) handleList(ctx context.Context, params json.RawMessage) (any, error) {
	rc, err := c.prepare(params)
	if err != nil {
		return nil, err
	}
	req, err := c.requestParams(rc)
	if err != nil {
		return nil, err
	}
	return c.call(ctx, rc, "NAV Sync: list", true, "", func(svc navSyncService) (any, error) {
		return svc.List(ctx, req)
	})
}

func (c *NavSyncController) handlePlan(ctx context.Context, params json.RawMessage) (any, error) {
	rc, err := c.prepare(params)
	if err != nil {
		return nil, err
	}
	req, err := c.requestParams(rc)
	if err != nil {
		return nil, err
	}
	return c.call(ctx, rc, "NAV Sync: plan", true, "", func(svc navSyncService) (any, error) {
		return svc.Plan(ctx, req)
	})
}

func (c *NavSyncController) handleDiff(ctx context.Context, params json.RawMessage) (any, error) {
	rc, err := c.prepare(params)
	if err != nil {
		return nil, err
	}
	if rc.params.Key == nil || !navSyncValidKey(*rc.params.Key) {
		return nil, navSyncError(rc.lang, i18n.NavSyncCodeInvalidRequest)
	}
	key := *rc.params.Key
	base, err := navSyncBase(rc, nil)
	if err != nil {
		return nil, err
	}
	return c.call(ctx, rc, "NAV Sync: diff", true, "", func(svc navSyncService) (any, error) {
		return svc.DiffObjectWith(ctx, key, base)
	})
}

func (c *NavSyncController) handleApply(ctx context.Context, params json.RawMessage) (any, error) {
	rc, err := c.prepare(params)
	if err != nil {
		return nil, err
	}
	planID := strings.TrimSpace(rc.params.PlanID)
	if planID == "" {
		return nil, navSyncError(rc.lang, i18n.NavSyncCodeInvalidRequest)
	}
	if !navSyncValidPlanID(planID) {
		return nil, navSyncError(rc.lang, i18n.NavSyncCodeNotFound)
	}
	return c.call(ctx, rc, "NAV Sync: apply", true, planID, func(svc navSyncService) (any, error) {
		res, err := svc.Apply(ctx, planID)
		if err != nil {
			return nil, err
		}
		c.afterApply(rc, res)
		return res, nil
	})
}

func (c *NavSyncController) handleOperation(ctx context.Context, params json.RawMessage) (any, error) {
	rc, err := c.prepare(params)
	if err != nil {
		return nil, err
	}
	planID := strings.TrimSpace(rc.params.PlanID)
	if planID == "" {
		return nil, navSyncError(rc.lang, i18n.NavSyncCodeInvalidRequest)
	}
	return c.call(ctx, rc, "", false, "", func(svc navSyncService) (any, error) {
		return svc.Operation(planID)
	})
}

func (c *NavSyncController) handleHistory(ctx context.Context, params json.RawMessage) (any, error) {
	rc, err := c.prepare(params)
	if err != nil {
		return nil, err
	}
	if rc.params.Limit < 0 {
		return nil, navSyncError(rc.lang, i18n.NavSyncCodeInvalidRequest)
	}
	return c.call(ctx, rc, "", false, "", func(svc navSyncService) (any, error) {
		return svc.History(rc.params.Limit)
	})
}

func navSyncStepMatches(root string, step navsync.Step, snap DocumentSnapshot) bool {
	// Git can report the long workspace path while the editor uses an 8.3
	// alias. Check containment and equality in the same canonical form.
	docPath := navSyncPathKey(snap.Path)
	if !pathWithinDir(navSyncPathKey(root), docPath) {
		return false
	}
	if step.Path != "" {
		return navSyncPathKey(filepath.Join(root, filepath.FromSlash(step.Path))) == docPath
	}
	if navSyncValidKey(step.Key) && snap.Text != "" {
		if objType, objID, ok := parseFinsqlHeader(snap.Text); ok {
			if key, ok := canonicalNavObjectKey(objType, objID); ok && key == step.Key {
				return true
			}
		}
	}
	return false
}

func (c *NavSyncController) afterApply(rc navSyncContext, res navsync.Result) {
	snaps := c.srv.Documents().snapshots()
	if c.srv.navStatus != nil {
		// Always invalidate the DB status cache, even with no open
		// documents, so a reopen within the TTL cannot serve stale
		// pre-apply metadata.
		c.srv.navStatus.ResetAndRefresh(snaps)
	}
	if c.srv.finsql == nil {
		return
	}
	if len(snaps) == 0 {
		return
	}
	enc := c.srv.PositionEncoding()
	pending := map[string][]LSPDiagnostic{}
	touched := map[string]bool{}
	for _, step := range res.Steps {
		if step.Action == "export" {
			continue
		}
		for _, snap := range snaps {
			if !navSyncStepMatches(rc.root, step, snap) {
				continue
			}
			key := CanonicalURI(snap.URI)
			touched[key] = true
			if _, ok := pending[key]; !ok {
				pending[key] = []LSPDiagnostic{}
			}
			// Restore diagnostics belong to the base text, not to the open
			// worktree buffer; keep them in the operation report only.
			if step.Action == "restore" {
				continue
			}
			pending[key] = append(pending[key], convertFinsqlDiagnostics(snap, enc, step.Diagnostics)...)
		}
	}
	for key := range touched {
		snap, ok := c.srv.Documents().Get(key)
		if !ok {
			continue
		}
		c.srv.finsql.PublishDiagnostics(snap.URI, pending[key])
	}
}
