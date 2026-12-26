package navmcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
	"unicode/utf8"

	"prereviewcal/internal/finsql"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/navsync"
)

const codeOverwriteDenied = "OVERWRITE_DENIED"

// fileWriteModes are the plan modes that replace every existing worktree file
// they touch. restoreBackup is not here: it replaces only its export targets,
// which are guarded by path, so DB-only restores are not blocked.
var fileWriteModes = map[string]bool{
	navsync.Export:     true,
	navsync.Changed:    true,
	navsync.ExportByID: true,
}

var errOverwriteDenied = errors.New("replacing an existing file is not allowed")

// host connects the protocol layer to navsync.Service. NAV operations run one
// at a time through sem; the fields after sem are only touched while holding it.
type host struct {
	t         trust
	core      core
	approvals approvalStore
	sem       chan struct{}
	notify    func(method string, params any)

	// guardAll vetoes every existing target. guardPaths vetoes only the listed
	// pathKey values. Both are set by withMode for one operation.
	guardAll   bool
	guardPaths map[string]bool
	progressTo json.RawMessage
	progressN  int
}

// guard is the navsync file guard. It vetoes replacing an existing file when the
// operation writes that file, unless the trusted launch option allows overwrites.
func (h *host) guard(path string) error {
	if h.t.allowOverwrite || !pathTaken(path) {
		return nil
	}
	if h.guardAll || h.guardPaths[pathKey(path)] {
		return errOverwriteDenied
	}
	return nil
}

func (h *host) authorize(p navsync.Plan) bool {
	return h.approvals.allows(p, time.Now())
}

func (h *host) progress(done, total int, k finsql.ObjectKey, step string) {
	if len(h.progressTo) == 0 || h.notify == nil {
		return
	}
	h.progressN++
	h.notify("notifications/progress", map[string]any{
		"progressToken": h.progressTo,
		"progress":      h.progressN,
		"message":       fmt.Sprintf("%s %s %d (%d/%d)", step, k.Type, k.ID, done+1, total),
	})
}

// exclusive runs fn while holding the NAV operation slot. A caller that is
// cancelled while waiting gives up without starting the operation.
func (h *host) exclusive(ctx context.Context, token json.RawMessage, fn func() error) error {
	select {
	case h.sem <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-h.sem }()
	h.progressTo, h.progressN = token, 0
	defer func() { h.progressTo = nil }()
	return fn()
}

// withMode sets the write guard for one operation while fn runs. The mode
// decides whether every existing target is vetoed; paths lists the extra
// targets that are vetoed (the export targets of a restoreBackup).
func (h *host) withMode(mode string, paths map[string]bool, fn func() error) error {
	prevAll, prevPaths := h.guardAll, h.guardPaths
	h.guardAll, h.guardPaths = fileWriteModes[mode], paths
	defer func() { h.guardAll, h.guardPaths = prevAll, prevPaths }()
	return fn()
}

// exportPaths returns the guard keys of the workspace files at the relative
// slash paths rel.
func (h *host) exportPaths(rel []string) map[string]bool {
	set := make(map[string]bool, len(rel))
	for _, p := range rel {
		if p != "" {
			set[pathKey(filepath.Join(h.t.workspace, filepath.FromSlash(p)))] = true
		}
	}
	return set
}

// backupTargets collects the export targets of a backup operation. Only these
// files may be replaced by restoreBackup; the other restored objects are DB-only.
func (h *host) backupTargets(backupID string) map[string]bool {
	op, err := h.core.Operation(backupID)
	if err != nil {
		return nil
	}
	var rel []string
	for _, s := range op.Steps {
		if s.Action == "export" {
			rel = append(rel, s.Path)
		}
	}
	return h.exportPaths(rel)
}

// applyTargets collects the export targets of a saved plan for the lock-time guard.
func (h *host) applyTargets(p navsync.Plan) map[string]bool {
	var rel []string
	for _, a := range p.Actions {
		if a.Action == "export" {
			rel = append(rel, a.Path)
		}
	}
	return h.exportPaths(rel)
}

type toolError struct {
	code, msg string
}

func (e *toolError) Error() string { return e.code + ": " + e.msg }

func (h *host) toolErr(code, key string, args ...any) error {
	return &toolError{code: code, msg: i18n.Format(h.t.lang, key, args...)}
}

// codeErr is a tool error whose text is the standard message of a NAV Sync code.
func (h *host) codeErr(code string) error {
	return &toolError{code: code, msg: i18n.NavSyncMessage(h.t.lang, code)}
}

func (h *host) invalid(key string, args ...any) error {
	return h.toolErr(i18n.NavSyncCodeInvalidRequest, key, args...)
}

// call runs a tool under the operation slot and wraps the outcome as an MCP
// tool result. Failures are tool execution errors, so the agent can correct them.
func (h *host) call(ctx context.Context, t *tool, args, token json.RawMessage) map[string]any {
	var v any
	err := h.exclusive(ctx, token, func() error {
		var e error
		v, e = t.run(ctx, h, args)
		return e
	})
	if err != nil {
		return h.failure(err)
	}
	text, _ := json.Marshal(v)
	return map[string]any{
		"content":           []map[string]any{{"type": "text", "text": string(text)}},
		"structuredContent": v,
		"isError":           false,
	}
}

func (h *host) failure(err error) map[string]any {
	var te *toolError
	if errors.As(err, &te) {
		return failureResult(te.code, te.msg)
	}
	var ne *navsync.Error
	if errors.As(err, &ne) {
		return failureResult(ne.Code, ne.Message)
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return failureResult(i18n.NavSyncCodeCancelled, i18n.NavSyncMessage(h.t.lang, i18n.NavSyncCodeCancelled))
	}
	return failureResult("INTERNAL", i18n.Format(h.t.lang, i18n.MsgNavMCPInternal))
}

func failureResult(code, msg string) map[string]any {
	return map[string]any{
		"content":           []map[string]any{{"type": "text", "text": code + ": " + msg}},
		"structuredContent": map[string]any{"code": code, "message": msg},
		"isError":           true,
	}
}

// pathTaken reports whether a file or other entry already exists at p. Any
// lookup error other than "not exist" counts as taken, so it fails closed.
func pathTaken(p string) bool {
	_, err := os.Lstat(p)
	return err == nil || !os.IsNotExist(err)
}

func (h *host) workspacePathTaken(rel string) bool {
	return pathTaken(filepath.Join(h.t.workspace, filepath.FromSlash(rel)))
}

// validID accepts exactly the 32-character lowercase hex identifiers that
// navsync issues for plans and operations.
func validID(s string) bool {
	if len(s) != 32 {
		return false
	}
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// clipText cuts s to at most n bytes on a rune boundary and reports whether it did.
func clipText(s string, n int) (string, bool) {
	if len(s) <= n {
		return s, false
	}
	cut := n
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut], true
}
