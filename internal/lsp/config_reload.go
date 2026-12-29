package lsp

import (
	"context"
	"maps"
	"path/filepath"

	"ripside/internal/config"
	"ripside/internal/workspace"
)

// isConfigWatchPath reports whether a watched file is a project or local
// configuration file, current or legacy, and therefore requires a reload.
func isConfigWatchPath(path string) bool {
	return config.IsConfigFile(path)
}

// Only these settings affect the disk inventory. Changing a rule should
// refresh diagnostics without scanning the entire workspace.
type workspaceSettings struct {
	root, symbolsDir, template, configDir string
	prefixes                              map[string]string
}

func (a *workspaceSettings) equal(b *workspaceSettings) bool {
	return a != nil && b != nil && a.root == b.root && a.symbolsDir == b.symbolsDir &&
		a.configDir == b.configDir && a.template == b.template && maps.Equal(a.prefixes, b.prefixes)
}

func (s *Server) isConfigEventRelevant(path string) bool {
	dir := filepath.Dir(path)
	if dir == "" {
		return false
	}
	s.mu.Lock()
	folders := append([]string(nil), s.workspaceFolders...)
	roots := make([]string, 0, len(s.workspaces)*2)
	for _, entry := range s.workspaces {
		if entry == nil {
			continue
		}
		if entry.root != "" {
			roots = append(roots, entry.root)
		}
		if entry.config != nil && entry.config.configDir != "" {
			roots = append(roots, entry.config.configDir)
		}
	}
	root := s.workspaceRoot
	s.mu.Unlock()

	related := func(base string) bool {
		if base == "" {
			return false
		}
		return pathWithinDir(base, dir) || pathWithinDir(dir, base)
	}
	for _, folder := range folders {
		if related(folder) {
			return true
		}
	}
	for _, base := range roots {
		if related(base) {
			return true
		}
	}
	if related(root) {
		return true
	}
	for _, snap := range s.documents.snapshots() {
		if snap.Path == "" {
			continue
		}
		if pathWithinDir(dir, filepath.Dir(snap.Path)) {
			return true
		}
	}
	return false
}

// Cancel work computed with the old settings before refreshing open documents.
// Tier-2 is staged first, so the normal Tier-1 commit publishes both once.
func (s *Server) reloadConfigForWatchedFiles(ctx context.Context) {
	snaps := s.documents.snapshots()
	for _, snap := range snaps {
		key := CanonicalURI(snap.URI)
		s.analysisMu.Lock()
		s.scheduler.cancelURI(key)
		s.tier2Scheduler.cancelURI(key)
		delete(s.analysis, key)
		s.analysisMu.Unlock()
		s.dropDocCacheForURI(key)
	}
	if s.isExplicitStore() {
		s.reloadExplicitStore(snaps)
	} else {
		s.reloadWorkspaceEntries(snaps)
	}
	if s.navStatus != nil {
		s.navStatus.ResetAndRefresh(snaps)
	}
	for _, snap := range snaps {
		if ctx.Err() != nil {
			return
		}
		key := CanonicalURI(snap.URI)
		if st := s.overlayStoreForURI(key); st != nil {
			if wsSnap := st.Snapshot(); wsSnap != nil {
				s.scheduleTier2ForURI(key, wsSnap, true)
			}
		}
		s.scheduler.runImmediate(key, func(ctx context.Context, gen uint64) {
			s.runTier1(ctx, key, snap, gen)
		})
	}
}

func (s *Server) overlayStoreForURI(key string) *workspace.Store {
	s.mu.Lock()
	defer s.mu.Unlock()
	if st := s.overlayStores[key]; st != nil {
		return st
	}
	if s.explicitStore {
		return s.workspaceStore
	}
	return nil
}

func (s *Server) reloadExplicitStore(snaps []DocumentSnapshot) {
	s.mu.Lock()
	st := s.workspaceStore
	s.mu.Unlock()
	if st == nil {
		s.mu.Lock()
		s.overlayStores = make(map[string]*workspace.Store)
		s.mu.Unlock()
		s.syncFinsqlWatchDirs()
		return
	}
	overlay := make(map[string]*workspace.Store, len(snaps))
	for _, snap := range snaps {
		key := CanonicalURI(snap.URI)
		st.SetOverlay(key, snap.Path, snap.Text)
		overlay[key] = st
	}
	s.mu.Lock()
	s.overlayStores = overlay
	s.mu.Unlock()
	s.syncFinsqlWatchDirs()
}

// reloadWorkspaceEntries refreshes project stores from the current config
// files, reusing stores whose inventory settings did not change and preserving
// each open document's unsaved overlay in its own store.
func (s *Server) reloadWorkspaceEntries(snaps []DocumentSnapshot) {
	s.mu.Lock()
	folders := append([]string(nil), s.workspaceFolders...)
	oldWorkspaces := maps.Clone(s.workspaces)
	oldOverlays := maps.Clone(s.overlayStores)
	s.mu.Unlock()

	type rootPlan struct {
		root   string
		loaded LoadedConfig
	}
	plans := make(map[string]*rootPlan)
	order := make([]string, 0)
	addPlan := func(root string, loaded LoadedConfig) string {
		if root == "" {
			return ""
		}
		root = filepath.Clean(root)
		key := normalizedPathKey(root)
		if _, ok := plans[key]; !ok {
			plans[key] = &rootPlan{root: root, loaded: loaded}
			order = append(order, key)
		}
		return key
	}
	folderRoots := make(map[string]string, len(folders))
	for _, folder := range folders {
		if folder == "" {
			continue
		}
		loaded := s.resolveLoadedConfigForPath(folder)
		root := s.projectRootForPath(folder, loaded)
		if root == "" {
			root = folder
		}
		folderRoots[normalizedPathKey(folder)] = root
		addPlan(root, loaded)
	}
	snapRoots := make(map[string]string, len(snaps))
	for _, snap := range snaps {
		loaded := s.resolveLoadedConfigForPath(snap.Path)
		root := s.projectRootForPath(snap.Path, loaded)
		if root == "" {
			continue
		}
		key := addPlan(root, loaded)
		snapRoots[CanonicalURI(snap.URI)] = key
	}
	snapsByRoot := make(map[string][]DocumentSnapshot)
	for _, snap := range snaps {
		if key, ok := snapRoots[CanonicalURI(snap.URI)]; ok {
			snapsByRoot[key] = append(snapsByRoot[key], snap)
		}
	}
	newEntries := make(map[string]*workspaceEntry, len(order))
	for _, key := range order {
		plan := plans[key]
		nextCfg := workspaceSettingsFrom(plan.root, plan.loaded)
		if existing := oldWorkspaces[key]; existing != nil && existing.store != nil && existing.config.equal(nextCfg) {
			keepURIs := make(map[string]bool, len(snapsByRoot[key]))
			for _, snap := range snapsByRoot[key] {
				uriKey := CanonicalURI(snap.URI)
				keepURIs[uriKey] = true
				if oldOverlays[uriKey] != existing.store {
					existing.store.SetOverlay(uriKey, snap.Path, snap.Text)
				}
			}
			for uriKey, prevStore := range oldOverlays {
				if prevStore == existing.store && !keepURIs[uriKey] {
					existing.store.RemoveOverlay(uriKey)
				}
			}
			newEntries[key] = existing
			continue
		}
		st := s.buildWorkspaceStore(plan.root, plan.loaded, snapsByRoot[key])
		newEntries[key] = &workspaceEntry{
			root:   plan.root,
			store:  st,
			config: nextCfg,
		}
	}
	newOverlays := make(map[string]*workspace.Store, len(snaps))
	for _, snap := range snaps {
		key := CanonicalURI(snap.URI)
		if rootKey, ok := snapRoots[key]; ok {
			if entry := newEntries[rootKey]; entry != nil {
				newOverlays[key] = entry.store
			}
		}
	}

	s.mu.Lock()
	if s.explicitStore {
		s.mu.Unlock()
		return
	}
	s.workspaces = newEntries
	s.overlayStores = newOverlays
	s.folderRoots = folderRoots
	s.refreshPrimaryWorkspaceLocked()
	s.mu.Unlock()
	s.syncFinsqlWatchDirs()
}
