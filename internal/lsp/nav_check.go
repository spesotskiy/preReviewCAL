package lsp

import (
	"context"
	"encoding/json"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"

	"prereviewcal/internal/i18n"
	"prereviewcal/internal/navsync"
	"prereviewcal/internal/rules"
	"prereviewcal/internal/workspace"
)

type navCheckResult struct {
	Checked     int    `json:"checked"`
	Diagnostics int    `json:"diagnostics"`
	Errors      int    `json:"errors"`
	Message     string `json:"message"`
}

// Only the last successful batch owns diagnostics for closed files. Open
// documents always belong to the live LSP pipeline.
type navCheckState struct {
	closed map[string]bool
}

type navCheckFile struct {
	uri   string
	open  *DocumentSnapshot
	diags []LSPDiagnostic
}

func (s *Server) handleNavSyncCheck(ctx context.Context, params json.RawMessage) (any, error) {
	var p NavSyncStatusParams
	if err := decodeNavSyncParams(params, &p); err != nil {
		return nil, err
	}
	root, cfg, err := s.navSyncWorkspace(p.WorkspaceURI)
	if err != nil {
		return nil, err
	}
	key := normalizedPathKey(root)
	lang := cfg.LanguageValue()
	s.analysisMu.Lock()
	run := &navCheckState{}
	if prev := s.navChecks[key]; prev != nil {
		run.closed = prev.closed
	}
	s.navChecks[key] = run
	s.analysisMu.Unlock()

	paths, err := navsync.CheckPaths(ctx, root, cfg, navsync.Base{Ref: p.BaseRef, Auto: p.AutoBase})
	if err != nil {
		return nil, navSyncResponseError(err)
	}
	dir, err := os.OpenRoot(root)
	if err != nil {
		return nil, navSyncFail(lang, i18n.NavSyncCodeAccessDenied)
	}
	defer dir.Close()
	enc := s.PositionEncoding()
	files := make([]navCheckFile, 0, len(paths))
	indices := make(map[*workspace.Store]*workspace.Snapshot)
	for _, rel := range paths {
		if ctx.Err() != nil {
			return nil, navSyncResponseError(ctx.Err())
		}
		path := filepath.Join(root, filepath.FromSlash(rel))
		if owner := s.workspaceFolderForPath(path); owner != "" && normalizedPathKey(owner) != key {
			continue
		}
		loaded, err := s.ResolveConfig(path)
		if err != nil {
			return nil, navSyncFail(lang, i18n.NavSyncCodeInvalidConfig)
		}
		store := s.workspaceStoreForPathWithConfig(path, &loaded)
		if store == nil {
			return nil, navSyncFail(lang, i18n.NavSyncCodeInvalidConfig)
		}
		if indices[store] == nil {
			indices[store] = store.Snapshot()
		}
		file, err := s.checkNavFile(dir, rel, path, loaded, indices[store], enc)
		if err != nil {
			s.log.Debug("navSync check failed", "path", path, "err", err)
			return nil, &ResponseError{Code: CodeInternalError, Message: i18n.Format(lang, "navsync.check.failed", rel)}
		}
		files = append(files, file)
	}

	return s.publishNavCheck(ctx, key, run, lang, files, indices)
}

func (s *Server) publishNavCheck(ctx context.Context, key string, run *navCheckState, lang string,
	files []navCheckFile, indices map[*workspace.Store]*workspace.Snapshot,
) (navCheckResult, error) {
	// Validate before publishing anything. A cancelled or superseded check
	// must not clear results from another run or overwrite newer edits.
	s.analysisMu.Lock()
	defer s.analysisMu.Unlock()
	if ctx.Err() != nil || s.navChecks[key] != run {
		return navCheckResult{}, navSyncResponseError(context.Canceled)
	}
	for store, snapshot := range indices {
		if store.Snapshot() != snapshot {
			return navCheckResult{}, &ResponseError{Code: CodeInternalError, Message: i18n.Format(lang, "navsync.check.stale")}
		}
	}
	for _, f := range files {
		cur, open := s.documents.Get(f.uri)
		if open != (f.open != nil) || (open && !cur.sameRevision(*f.open)) {
			return navCheckResult{}, &ResponseError{Code: CodeInternalError, Message: i18n.Format(lang, "navsync.check.stale")}
		}
	}

	result := navCheckResult{Checked: len(files)}
	next := make(map[string]bool)
	for _, f := range files {
		result.Diagnostics += len(f.diags)
		for _, d := range f.diags {
			if d.Severity == DiagnosticSeverityError {
				result.Errors++
			}
		}
		if f.open != nil {
			s.publishDiagnosticsNow(f.uri, &f.open.Version, combineLSPDiagnostics(f.diags, s.finsqlDiagnosticsFor(f.uri)))
		} else if len(f.diags) > 0 {
			s.publishDiagnosticsNow(f.uri, nil, f.diags)
			next[f.uri] = true
		}
	}
	for uri := range run.closed {
		if !next[uri] {
			s.clearClosedNavDiagnostic(uri)
		}
	}
	run.closed = next
	result.Message = i18n.Format(lang, "navsync.check.summary", result.Checked, result.Diagnostics, result.Errors)
	if result.Checked == 0 {
		result.Message = i18n.Format(lang, "navsync.check.empty")
	}
	return result, nil
}

// Caller holds analysisMu. didOpen transfers ownership to live diagnostics.
func (s *Server) clearClosedNavDiagnostic(uri string) {
	if _, open := s.documents.Get(uri); !open {
		s.publishDiagnosticsNow(uri, nil, nil)
	}
}

// Drop obsolete disk findings without erasing diagnostics owned by an editor.
func (s *Server) forgetNavChecks(removed map[string]bool, changes []FileEvent) {
	s.analysisMu.Lock()
	defer s.analysisMu.Unlock()
	for key, run := range s.navChecks {
		if removed[key] {
			for uri := range run.closed {
				s.clearClosedNavDiagnostic(uri)
			}
			delete(s.navChecks, key)
			continue
		}
		for _, change := range changes {
			uri := CanonicalURI(change.URI)
			if run.closed[uri] {
				delete(run.closed, uri)
				s.clearClosedNavDiagnostic(uri)
			}
		}
	}
}

// Run all enabled rules in one read-only pass. Never insert disk documents
// into the editor's incremental caches or trigger save/compile handlers.
func (s *Server) checkNavFile(dir *os.Root, rel, path string, loaded LoadedConfig, ws *workspace.Snapshot, enc PositionEncoding) (navCheckFile, error) {
	uri := PathToFileURI(path)
	f := navCheckFile{uri: uri}
	snap, open := s.documents.Get(uri)
	if open {
		f.uri, f.open = snap.URI, &snap
	} else {
		data, err := fs.ReadFile(dir.FS(), rel)
		if err != nil {
			return f, err
		}
		snap = DocumentSnapshot{URI: uri, Path: path, Text: strings.TrimPrefix(string(data), "\uFEFF")}
	}
	f.diags = syntaxDiagnosticsForSnapshot(snap, enc)
	cfg := *loaded.Config
	cfg.Rules = maps.Clone(cfg.Rules)
	configureDiagnosticRules(&cfg, loaded.LSP.ShowFormatDiagnostics)
	res, err := rules.ProcessWithOptions([]byte(snap.Text), &cfg, ws.WorkspaceIndex(), rules.ProcessOptions{
		Mode: rules.ModeAnalyze, FilePath: MatchPathForFile(path, loaded.ConfigDir),
	})
	if err != nil {
		if len(f.diags) > 0 {
			return f, nil
		}
		return f, err
	}
	diags := convertDiagnosticsForURI(f.uri, snap.Text, res.Diagnostics, &cfg, enc,
		loaded.LSP.ShowFormatDiagnostics, loaded.LSP.EffectiveFormatGroupThreshold(), true)
	f.diags = append(f.diags, diags...)
	return f, nil
}
