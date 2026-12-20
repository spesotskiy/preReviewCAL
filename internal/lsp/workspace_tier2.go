package lsp

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"path/filepath"
	"strings"
	"time"

	"prereviewcal/internal/config"
	"prereviewcal/internal/rules"
	"prereviewcal/internal/workspace"
)

// DefaultTier2Debounce is the idle delay before running workspace-scoped
// (Tier-2) diagnostics after buffer edits (E8.1).
const DefaultTier2Debounce = 1500 * time.Millisecond

// FileChangeType values for workspace/didChangeWatchedFiles (LSP 3.17).
const (
	FileChangeTypeCreated = 1
	FileChangeTypeChanged = 2
	FileChangeTypeDeleted = 3
)

// FileEvent describes one file change reported by workspace/didChangeWatchedFiles.
type FileEvent struct {
	URI  string `json:"uri"`
	Type int    `json:"type"`
}

// DidChangeWatchedFilesParams is the params of workspace/didChangeWatchedFiles.
type DidChangeWatchedFilesParams struct {
	Changes []FileEvent `json:"changes"`
}

func (s *Server) registerWorkspaceHandlers() {
	s.HandleNotification("workspace/didChangeWatchedFiles", s.handleDidChangeWatchedFiles)
}

// WorkspaceStore returns the server's workspace snapshot store (nil when no
// workspace has been initialized).
func (s *Server) WorkspaceStore() *workspace.Store {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.workspaceStore
}

// SetWorkspaceStore installs a workspace store (intended for tests and custom
// server setups).
func (s *Server) SetWorkspaceStore(st *workspace.Store) {
	s.mu.Lock()
	s.workspaceStore = st
	s.workspaceConfig = nil
	s.mu.Unlock()
}

// SetTier2Debounce configures the idle debounce delay for Tier-2 workspace
// diagnostics. Setting 0 runs Tier-2 immediately (useful for deterministic tests).
func (s *Server) SetTier2Debounce(d time.Duration) {
	s.tier2Scheduler.setDebounce(d)
}

// initWorkspace creates and loads the workspace store for root (plus any
// configured symbolsDir fallback). If a store was already explicitly installed
// via SetWorkspaceStore, it is preserved.
func (s *Server) initWorkspace(root string) {
	s.loadWorkspace(root, nil)
}

func (s *Server) loadWorkspace(root string, snaps []DocumentSnapshot) {
	s.mu.Lock()
	prev, settings := s.workspaceStore, s.workspaceConfig
	s.mu.Unlock()
	if prev != nil && settings == nil {
		// Explicitly supplied store has its own inventory.
		return
	}
	loaded, err := s.ResolveConfig(root)
	if err != nil || loaded.Config == nil {
		loaded = LoadedConfig{Config: config.Default(), LSP: config.DefaultLSP()}
	}
	naming := loaded.Config.FileNaming
	next := &workspaceSettings{root: root, symbolsDir: loaded.Config.SymbolsDir, configDir: loaded.ConfigDir,
		template: naming.Template, prefixes: maps.Clone(naming.TypePrefixes)}
	if settings.equal(next) {
		return
	}
	dirs := []string{root}
	if loaded.Config.SymbolsDir != "" && loaded.Config.SymbolsDir != root {
		dirs = append(dirs, loaded.Config.SymbolsDir)
	}
	st := workspace.NewStore(loaded.Config.FileNaming)
	cacheDir := filepath.Join(root, ".prereviewcal", "cache")
	if _, err := st.LoadDirsCached(cacheDir, dirs...); err != nil {
		s.log.Debug("lsp workspace load failed", "root", root, "err", err)
	}
	for _, snap := range snaps {
		st.SetOverlay(CanonicalURI(snap.URI), snap.Path, snap.Text)
	}
	s.mu.Lock()
	if s.workspaceStore != prev {
		s.mu.Unlock()
		return
	}
	s.workspaceStore = st
	s.workspaceConfig = next
	s.mu.Unlock()
	if s.finsql != nil {
		baseDir := loaded.ConfigDir
		if baseDir == "" {
			baseDir = root
		}
		s.finsql.StartWatch(filepath.Join(baseDir, ".prereviewcal", "compile"), 0)
	}
}

func (s *Server) onWorkspaceOverlayChanged(key string, snap DocumentSnapshot, saved bool) {
	st := s.WorkspaceStore()
	if st == nil {
		return
	}
	wsSnap, changed := st.SetOverlay(key, snap.Path, snap.Text)
	// A file watcher may never fire. Refresh the disk fallback for didClose
	// while the open buffer still has priority.
	if saved && st.IsObjectFile(snap.Path) {
		var diskChanged []workspace.ObjectKey
		wsSnap, diskChanged = st.NotifyFileChanged(snap.Path)
		changed = append(changed, diskChanged...)
	}
	targets := map[string]bool{key: true}
	for _, depURI := range wsSnap.DependentOpenURIs(changed...) {
		targets[CanonicalURI(depURI)] = true
	}
	for targetKey := range targets {
		s.scheduleTier2ForURI(targetKey, wsSnap, saved)
	}
}

func (s *Server) onWorkspaceOverlayClosed(key string) {
	st := s.WorkspaceStore()
	if st == nil {
		return
	}
	wsSnap, changed := st.RemoveOverlay(key)
	for _, depURI := range wsSnap.DependentOpenURIs(changed...) {
		depKey := CanonicalURI(depURI)
		if depKey == key {
			continue
		}
		// Closing an unsaved buffer reverts its schema to disk: update
		// dependent open documents immediately so stale diagnostics disappear.
		s.scheduleTier2ForURI(depKey, wsSnap, true)
	}
}

func (s *Server) handleDidChangeWatchedFiles(ctx context.Context, params json.RawMessage) error {
	var p DidChangeWatchedFilesParams
	if err := json.Unmarshal(params, &p); err != nil {
		return fmt.Errorf("invalid didChangeWatchedFiles params: %w", err)
	}
	st := s.WorkspaceStore()
	var lastSnap *workspace.Snapshot
	var allChanged []workspace.ObjectKey
	configChanged := false
	for _, ev := range p.Changes {
		path, ok := FileURIToPath(ev.URI)
		if !ok || path == "" {
			continue
		}
		if strings.EqualFold(filepath.Base(path), configFileName) {
			if !configChanged && s.isConfigEventRelevant(path) {
				configChanged = true
			}
			continue
		}
		// A project may use {type}{id}.json for its source files too.
		if s.finsql != nil && ev.Type != FileChangeTypeDeleted && finsqlResultNameRe.MatchString(filepath.Base(path)) {
			s.finsql.HandleWatchedFile(path)
		}
		if st == nil || !st.IsObjectFile(path) {
			continue
		}
		var snap *workspace.Snapshot
		var changed []workspace.ObjectKey
		if ev.Type == FileChangeTypeDeleted {
			snap, changed = st.NotifyFileDeleted(path)
		} else {
			snap, changed = st.NotifyFileChanged(path)
		}
		if snap != nil {
			lastSnap = snap
		}
		allChanged = append(allChanged, changed...)
	}
	if configChanged {
		s.reloadConfigForWatchedFiles(ctx)
		return nil
	}
	if lastSnap == nil || len(allChanged) == 0 {
		return nil
	}
	for _, depURI := range lastSnap.DependentOpenURIs(allChanged...) {
		s.scheduleTier2ForURI(CanonicalURI(depURI), lastSnap, false)
	}
	return nil
}

func (s *Server) scheduleTier2ForURI(key string, wsSnap *workspace.Snapshot, immediate bool) {
	docSnap, ok := s.documents.Get(key)
	if !ok || wsSnap == nil {
		return
	}
	run := func(ctx context.Context, gen uint64) {
		s.runTier2(ctx, docSnap, wsSnap, gen)
	}
	if immediate {
		s.tier2Scheduler.runImmediate(key, run)
		return
	}
	s.tier2Scheduler.schedule(key, run)
}

// WorkspaceOnlyConfig returns a per-file config that enables ONLY rules with
// RuleMeta.Scope == ScopeWorkspace that are enabled in cfg (respecting
// per-file excludePattern). Used by Tier-2 analysis so Tier-1 and Tier-2 never
// emit duplicate diagnostics.
func WorkspaceOnlyConfig(cfg *config.Config, matchPath string) *config.Config {
	if cfg == nil {
		cfg = config.Default()
	}
	base := cfg.ForFile(matchPath)
	out := *base
	out.Rules = make(map[string]config.RuleConfig, len(base.Rules))
	for code, rc := range base.Rules {
		out.Rules[code] = rc
	}
	for _, meta := range config.AllRuleMeta() {
		if meta.Scope == config.ScopeWorkspace {
			continue
		}
		rc, ok := out.Rules[meta.ID]
		if !ok {
			continue
		}
		disabled := false
		rc.Enabled = &disabled
		out.Rules[meta.ID] = rc
	}
	return &out
}

func (s *Server) runTier2(ctx context.Context, docSnap DocumentSnapshot, wsSnap *workspace.Snapshot, gen uint64) {
	if ctx.Err() != nil || wsSnap == nil {
		return
	}
	cur, ok := s.documents.Get(docSnap.URI)
	if !ok || cur.Version != docSnap.Version || cur.Text != docSnap.Text {
		return
	}
	loaded := s.resolveLoadedConfig(docSnap)
	cfg := loaded.Config
	if cfg == nil {
		cfg = config.Default()
	}
	matchPath := MatchPathForFile(docSnap.Path, loaded.ConfigDir)
	wsCfg := WorkspaceOnlyConfig(cfg, matchPath)
	if cfg.IsRuleEnabledForFile(config.RuleTempPrefix, matchPath) && rules.TempPrefixMayNeedWorkspace(docSnap.Text) {
		wsCfg.SetRuleEnabled(config.RuleTempPrefix, true)
	}
	res, err := rules.ProcessWithOptions(
		[]byte(docSnap.Text),
		wsCfg,
		wsSnap.WorkspaceIndex(),
		rules.ProcessOptions{Mode: rules.ModeAnalyze, FilePath: matchPath},
	)
	if err != nil || ctx.Err() != nil {
		return
	}
	s.setTier2Result(ctx, gen, docSnap.URI, docSnap.Version, res.Diagnostics, wsCfg, loaded.LSP.ShowFormatDiagnostics)
}
