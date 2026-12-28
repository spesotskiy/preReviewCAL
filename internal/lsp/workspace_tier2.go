package lsp

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"path/filepath"
	"sort"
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

// workspaceEntry is one loaded project workspace, scoped to its config root
// and symbolsDir. Entries are immutable after publication; config reloads
// replace the entry map wholesale.
type workspaceEntry struct {
	root   string
	store  *workspace.Store
	config *workspaceSettings
}

func (s *Server) registerWorkspaceHandlers() {
	s.HandleNotification("workspace/didChangeWatchedFiles", s.handleDidChangeWatchedFiles)
	s.HandleNotification("workspace/didChangeWorkspaceFolders", s.handleDidChangeWorkspaceFolders)
}

// WorkspaceStore returns the server's legacy workspace snapshot store (nil when
// no workspace has been initialized). With multiple roots it is the store of
// the first workspace folder.
func (s *Server) WorkspaceStore() *workspace.Store {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.workspaceStore
}

// SetWorkspaceStore installs a workspace store (intended for tests and custom
// server setups). An explicit store is used for every document regardless of
// folder or config boundaries.
func (s *Server) SetWorkspaceStore(st *workspace.Store) {
	s.mu.Lock()
	s.workspaceStore = st
	s.explicitStore = st != nil
	s.workspaceConfig = nil
	s.mu.Unlock()
}

func (s *Server) isExplicitStore() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.explicitStore
}

// allWorkspaceStores returns every loaded store in deterministic order.
func (s *Server) allWorkspaceStores() []*workspace.Store {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.explicitStore {
		if s.workspaceStore != nil {
			return []*workspace.Store{s.workspaceStore}
		}
		return nil
	}
	keys := make([]string, 0, len(s.workspaces))
	for k := range s.workspaces {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]*workspace.Store, 0, len(keys)+1)
	seen := make(map[*workspace.Store]bool, len(keys)+1)
	for _, k := range keys {
		entry := s.workspaces[k]
		if entry == nil || entry.store == nil || seen[entry.store] {
			continue
		}
		seen[entry.store] = true
		out = append(out, entry.store)
	}
	if s.workspaceStore != nil && !seen[s.workspaceStore] {
		out = append(out, s.workspaceStore)
	}
	return out
}

// SetTier2Debounce configures the idle debounce delay for Tier-2 workspace
// diagnostics. Setting 0 runs Tier-2 immediately (useful for deterministic tests).
func (s *Server) SetTier2Debounce(d time.Duration) {
	s.tier2Scheduler.setDebounce(d)
}

// workspaceFolderForPath returns the longest workspace folder containing
// docPath, or "" when docPath is outside every folder.
func (s *Server) workspaceFolderForPath(docPath string) string {
	if docPath == "" {
		return ""
	}
	s.mu.Lock()
	folders := append([]string(nil), s.workspaceFolders...)
	s.mu.Unlock()
	return longestContainingDir(folders, docPath)
}

func (s *Server) workspaceFolderForPathOrDefault(docPath string) string {
	if folder := s.workspaceFolderForPath(docPath); folder != "" {
		return folder
	}
	return s.WorkspaceRoot()
}

func longestContainingDir(folders []string, docPath string) string {
	best := ""
	bestLen := -1
	for _, folder := range folders {
		if folder == "" || !pathWithinDir(folder, docPath) {
			continue
		}
		n := len(normalizedPathKey(folder))
		if n > bestLen {
			bestLen = n
			best = folder
		}
	}
	return best
}

// projectRootForPath decides the workspace root for docPath. A config directory
// always bounds the scan; otherwise the owning workspace folder is used.
func (s *Server) projectRootForPath(docPath string, loaded LoadedConfig) string {
	if loaded.ConfigDir != "" {
		return loaded.ConfigDir
	}
	if folder := s.workspaceFolderForPath(docPath); folder != "" {
		return folder
	}
	if docPath == "" {
		if root := s.WorkspaceRoot(); root != "" {
			return root
		}
	}
	return ""
}

// workspaceDirsFor returns the directories scanned for a project. A symbolsDir
// inside the project root narrows the scan to just that directory; an external
// symbolsDir is added as a fallback after the project root.
func workspaceDirsFor(root string, loaded LoadedConfig) []string {
	cfg := loaded.Config
	if cfg == nil {
		cfg = config.Default()
	}
	symbolsDir := cfg.SymbolsDir
	if symbolsDir == "" {
		return []string{root}
	}
	if pathWithinDir(root, symbolsDir) {
		return []string{symbolsDir}
	}
	if normalizedPathKey(symbolsDir) == normalizedPathKey(root) {
		return []string{root}
	}
	return []string{root, symbolsDir}
}

func workspaceSettingsFrom(root string, loaded LoadedConfig) *workspaceSettings {
	cfg := loaded.Config
	if cfg == nil {
		cfg = config.Default()
	}
	naming := cfg.FileNaming
	return &workspaceSettings{
		root:       root,
		symbolsDir: cfg.SymbolsDir,
		configDir:  loaded.ConfigDir,
		template:   naming.Template,
		prefixes:   maps.Clone(naming.TypePrefixes),
	}
}

func (s *Server) buildWorkspaceStore(root string, loaded LoadedConfig, snaps []DocumentSnapshot) *workspace.Store {
	cfg := loaded.Config
	if cfg == nil {
		cfg = config.Default()
	}
	dirs := workspaceDirsFor(root, loaded)
	st := workspace.NewStore(cfg.FileNaming)
	cacheDir := filepath.Join(root, ".prereviewcal", "cache")
	if _, err := st.LoadDirsCached(cacheDir, dirs...); err != nil {
		s.log.Debug("lsp workspace load failed", "root", root, "dirs", dirs, "err", err)
	}
	for _, snap := range snaps {
		st.SetOverlay(CanonicalURI(snap.URI), snap.Path, snap.Text)
	}
	return st
}

func (s *Server) maybeSetPrimaryLocked(key string, entry *workspaceEntry) {
	if s.explicitStore || entry == nil {
		return
	}
	if len(s.workspaceFolders) == 0 {
		return
	}
	firstKey := normalizedPathKey(s.workspaceFolders[0])
	if root, ok := s.folderRoots[firstKey]; ok && root != "" && normalizedPathKey(root) == key {
		s.workspaceStore = entry.store
		s.workspaceConfig = entry.config
		return
	}
	if firstKey == key {
		s.workspaceStore = entry.store
		s.workspaceConfig = entry.config
	}
}

// ensureWorkspace returns the loaded entry for root, building and publishing it
// when missing or when the disk-inventory settings changed.
func (s *Server) ensureWorkspace(root string, loaded LoadedConfig, snaps []DocumentSnapshot) *workspaceEntry {
	if root == "" {
		return nil
	}
	root = filepath.Clean(root)
	if loaded.Config == nil {
		loaded.Config = config.Default()
	}
	key := normalizedPathKey(root)
	next := workspaceSettingsFrom(root, loaded)

	s.mu.Lock()
	if s.explicitStore {
		st := s.workspaceStore
		cfg := s.workspaceConfig
		s.mu.Unlock()
		if st == nil {
			return nil
		}
		return &workspaceEntry{root: root, store: st, config: cfg}
	}
	if existing := s.workspaces[key]; existing != nil && existing.config.equal(next) {
		s.mu.Unlock()
		return existing
	}
	s.mu.Unlock()

	st := s.buildWorkspaceStore(root, loaded, snaps)
	entry := &workspaceEntry{root: root, store: st, config: next}

	s.mu.Lock()
	if s.explicitStore {
		s.mu.Unlock()
		return nil
	}
	if cur := s.workspaces[key]; cur != nil && cur.config.equal(next) {
		s.mu.Unlock()
		return cur
	}
	if s.workspaces == nil {
		s.workspaces = make(map[string]*workspaceEntry)
	}
	s.workspaces[key] = entry
	s.maybeSetPrimaryLocked(key, entry)
	s.mu.Unlock()
	s.syncFinsqlWatchDirs()
	return entry
}

// initWorkspaces creates and loads workspace stores for all folders.
func (s *Server) initWorkspaces(folders []string) {
	if s.isExplicitStore() {
		return
	}
	for _, folder := range folders {
		if folder == "" {
			continue
		}
		s.initWorkspaceFolder(folder)
	}
	s.mu.Lock()
	s.refreshPrimaryWorkspaceLocked()
	s.mu.Unlock()
	s.syncFinsqlWatchDirs()
}

func (s *Server) initWorkspaceFolder(folder string) *workspaceEntry {
	if folder == "" {
		return nil
	}
	loaded := s.resolveLoadedConfigForPath(folder)
	root := s.projectRootForPath(folder, loaded)
	if root == "" {
		root = folder
	}
	folderKey := normalizedPathKey(folder)
	s.mu.Lock()
	if s.folderRoots == nil {
		s.folderRoots = make(map[string]string)
	}
	s.folderRoots[folderKey] = root
	s.mu.Unlock()
	return s.ensureWorkspace(root, loaded, nil)
}

func (s *Server) refreshPrimaryWorkspaceLocked() {
	if s.explicitStore {
		return
	}
	if len(s.workspaceFolders) == 0 {
		s.workspaceStore = nil
		s.workspaceConfig = nil
		return
	}
	first := s.workspaceFolders[0]
	firstKey := normalizedPathKey(first)
	root := ""
	if s.folderRoots != nil {
		root = s.folderRoots[firstKey]
	}
	if root == "" {
		root = first
	}
	if entry := s.workspaces[normalizedPathKey(root)]; entry != nil {
		s.workspaceStore = entry.store
		s.workspaceConfig = entry.config
		return
	}
	if entry := s.workspaces[firstKey]; entry != nil {
		s.workspaceStore = entry.store
		s.workspaceConfig = entry.config
		return
	}
	s.workspaceStore = nil
	s.workspaceConfig = nil
}

// workspaceStoreForPath returns the store responsible for docPath, lazily
// loading its project workspace when necessary. An explicit store is returned
// as is for full backward compatibility with injected test stores, without
// loading any configuration.
func (s *Server) workspaceStoreForPath(docPath string) *workspace.Store {
	return s.workspaceStoreForPathWithConfig(docPath, nil)
}

// Pass a request's existing config to avoid a second filesystem lookup.
func (s *Server) workspaceStoreForPathWithConfig(docPath string, loaded *LoadedConfig) *workspace.Store {
	s.mu.Lock()
	if s.explicitStore {
		st := s.workspaceStore
		s.mu.Unlock()
		return st
	}
	s.mu.Unlock()

	if loaded == nil {
		cfg := s.resolveLoadedConfigForPath(docPath)
		loaded = &cfg
	}
	root := s.projectRootForPath(docPath, *loaded)
	if root == "" {
		return nil
	}
	entry := s.ensureWorkspace(root, *loaded, nil)
	if entry == nil {
		return nil
	}
	return entry.store
}

func (s *Server) workspaceWatchDirs() []string {
	s.mu.Lock()
	entries := make([]*workspaceEntry, 0, len(s.workspaces))
	for _, entry := range s.workspaces {
		if entry != nil {
			entries = append(entries, entry)
		}
	}
	s.mu.Unlock()
	seen := make(map[string]bool, len(entries))
	dirs := make([]string, 0, len(entries))
	for _, entry := range entries {
		baseDir := entry.root
		if entry.config != nil && entry.config.configDir != "" {
			baseDir = entry.config.configDir
		}
		if baseDir == "" {
			continue
		}
		compileDir := filepath.Join(baseDir, ".prereviewcal", "compile")
		key := normalizedPathKey(compileDir)
		if seen[key] {
			continue
		}
		seen[key] = true
		dirs = append(dirs, compileDir)
	}
	sort.Strings(dirs)
	return dirs
}

func (s *Server) syncFinsqlWatchDirs() {
	if s.finsql == nil {
		return
	}
	s.finsql.StartWatchDirs(s.workspaceWatchDirs(), 0)
}

func (s *Server) onWorkspaceOverlayChanged(key string, snap DocumentSnapshot, saved bool) {
	st := s.workspaceStoreForPath(snap.Path)
	s.mu.Lock()
	prev := s.overlayStores[key]
	if st != nil {
		if s.overlayStores == nil {
			s.overlayStores = make(map[string]*workspace.Store)
		}
		s.overlayStores[key] = st
	} else {
		delete(s.overlayStores, key)
	}
	explicit := s.explicitStore
	s.mu.Unlock()
	if prev != nil && prev != st {
		prev.RemoveOverlay(key)
	}
	if st == nil {
		return
	}
	wsSnap, changed := st.SetOverlay(key, snap.Path, snap.Text)
	// A file watcher may never fire. Refresh the disk fallback for didClose
	// while the open buffer still has priority.
	if saved && (explicit || st.TracksPath(snap.Path)) && st.IsObjectFile(snap.Path) {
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
	s.mu.Lock()
	st := s.overlayStores[key]
	delete(s.overlayStores, key)
	if st == nil && s.explicitStore {
		st = s.workspaceStore
	}
	s.mu.Unlock()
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

// handleDidChangeWorkspaceFolders updates the multi-root set at runtime:
// added folders load their own workspaces, removed folders drop stores that
// are no longer referenced by a remaining folder or an open document.
func (s *Server) handleDidChangeWorkspaceFolders(_ context.Context, params json.RawMessage) error {
	var p DidChangeWorkspaceFoldersParams
	if err := json.Unmarshal(params, &p); err != nil {
		return fmt.Errorf("invalid didChangeWorkspaceFolders params: %w", err)
	}
	removedKeys := make(map[string]bool)
	for _, wf := range p.Event.Removed {
		if wf.URI == "" {
			continue
		}
		path, ok := FileURIToPath(wf.URI)
		if !ok || path == "" {
			continue
		}
		removedKeys[normalizedPathKey(path)] = true
	}
	added := make([]string, 0, len(p.Event.Added))
	for _, wf := range p.Event.Added {
		if wf.URI == "" {
			continue
		}
		path, ok := FileURIToPath(wf.URI)
		if !ok || path == "" {
			continue
		}
		added = append(added, path)
	}

	s.mu.Lock()
	kept := make([]string, 0, len(s.workspaceFolders)+len(added))
	seen := make(map[string]bool, len(s.workspaceFolders)+len(added))
	for _, folder := range s.workspaceFolders {
		k := normalizedPathKey(folder)
		if removedKeys[k] || seen[k] {
			continue
		}
		seen[k] = true
		kept = append(kept, folder)
	}
	for _, folder := range added {
		k := normalizedPathKey(folder)
		if k == "" || seen[k] {
			continue
		}
		seen[k] = true
		kept = append(kept, folder)
	}
	s.workspaceFolders = kept
	if len(kept) > 0 {
		s.workspaceRoot = kept[0]
	} else {
		s.workspaceRoot = ""
	}
	for k := range removedKeys {
		delete(s.folderRoots, k)
	}
	explicit := s.explicitStore
	s.mu.Unlock()

	s.forgetNavChecks(removedKeys, nil)
	if !explicit {
		for _, folder := range added {
			s.initWorkspaceFolder(folder)
		}
		s.pruneWorkspaceStores()
		s.mu.Lock()
		s.refreshPrimaryWorkspaceLocked()
		s.mu.Unlock()
	}
	s.syncFinsqlWatchDirs()
	return nil
}

func workspaceEntryUsed(entry *workspaceEntry, folders []string, snaps []DocumentSnapshot) bool {
	if entry == nil || entry.root == "" {
		return false
	}
	for _, folder := range folders {
		if folder == "" {
			continue
		}
		if pathWithinDir(folder, entry.root) || pathWithinDir(entry.root, folder) {
			return true
		}
	}
	for _, snap := range snaps {
		if snap.Path == "" {
			continue
		}
		if pathWithinDir(entry.root, snap.Path) || pathWithinDir(filepath.Dir(snap.Path), entry.root) {
			return true
		}
	}
	return false
}

func (s *Server) pruneWorkspaceStores() {
	if s.isExplicitStore() {
		return
	}
	snaps := s.documents.snapshots()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.explicitStore {
		return
	}
	for key, entry := range s.workspaces {
		if entry == nil {
			delete(s.workspaces, key)
			continue
		}
		if workspaceEntryUsed(entry, s.workspaceFolders, snaps) {
			continue
		}
		delete(s.workspaces, key)
		for uri, st := range s.overlayStores {
			if st == entry.store {
				delete(s.overlayStores, uri)
			}
		}
	}
	folderSeen := make(map[string]bool, len(s.workspaceFolders))
	for _, folder := range s.workspaceFolders {
		folderSeen[normalizedPathKey(folder)] = true
	}
	for key := range s.folderRoots {
		if !folderSeen[key] {
			delete(s.folderRoots, key)
		}
	}
	s.refreshPrimaryWorkspaceLocked()
}

func (s *Server) handleDidChangeWatchedFiles(ctx context.Context, params json.RawMessage) error {
	var p DidChangeWatchedFilesParams
	if err := json.Unmarshal(params, &p); err != nil {
		return fmt.Errorf("invalid didChangeWatchedFiles params: %w", err)
	}
	s.forgetNavChecks(nil, p.Changes)
	stores := s.allWorkspaceStores()
	explicit := s.isExplicitStore()
	type storeChanges struct {
		snap    *workspace.Snapshot
		changed []workspace.ObjectKey
	}
	pending := make(map[*workspace.Store]*storeChanges)
	configChanged := false
	for _, ev := range p.Changes {
		path, ok := FileURIToPath(ev.URI)
		if !ok || path == "" {
			continue
		}
		name := filepath.Base(path)
		if strings.EqualFold(name, configFileName) || strings.EqualFold(name, config.LocalFileName) {
			if !configChanged && s.isConfigEventRelevant(path) {
				configChanged = true
			}
			continue
		}
		// A project may use {type}{id}.json for its source files too.
		if s.finsql != nil && ev.Type != FileChangeTypeDeleted && finsqlResultNameRe.MatchString(filepath.Base(path)) {
			s.finsql.HandleWatchedFile(path)
		}
		for _, st := range stores {
			if !((explicit || st.TracksPath(path)) && st.IsObjectFile(path)) {
				continue
			}
			var snap *workspace.Snapshot
			var changed []workspace.ObjectKey
			if ev.Type == FileChangeTypeDeleted {
				snap, changed = st.NotifyFileDeleted(path)
			} else {
				snap, changed = st.NotifyFileChanged(path)
			}
			if snap == nil || len(changed) == 0 {
				continue
			}
			acc := pending[st]
			if acc == nil {
				acc = &storeChanges{}
				pending[st] = acc
			}
			acc.snap = snap
			acc.changed = append(acc.changed, changed...)
		}
	}
	if configChanged {
		s.reloadConfigForWatchedFiles(ctx)
		return nil
	}
	for _, acc := range pending {
		if acc.snap == nil {
			continue
		}
		for _, depURI := range acc.snap.DependentOpenURIs(acc.changed...) {
			s.scheduleTier2ForURI(CanonicalURI(depURI), acc.snap, false)
		}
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
	key := CanonicalURI(docSnap.URI)
	entry := s.tier2CacheFor(key)
	res, err, ok := func() (*rules.Result, error, bool) {
		entry.mu.Lock()
		defer entry.mu.Unlock()
		if ctx.Err() != nil {
			return nil, nil, false
		}
		// A new workspace snapshot invalidates every cached Tier-2 unit result:
		// another table/schema edit can change workspace-scoped diagnostics
		// without changing this document's text.
		if entry.wsSnap != wsSnap || entry.wsVersion != wsSnap.Version() {
			entry.wsSnap = wsSnap
			entry.wsVersion = wsSnap.Version()
			entry.schemaVersion++
		}
		parsed, parsedOK := s.parsedDocForSnapshot(cur)
		if !parsedOK || parsed == nil {
			return nil, nil, false
		}
		// Tier-2 owns a dedicated AnalyzeCache and a schema generation that is
		// strictly separate from Tier-1's ws == nil cache.
		res, err := rules.ProcessWithOptions(
			[]byte(parsed.Text),
			wsCfg,
			wsSnap.WorkspaceIndex(),
			rules.ProcessOptions{
				Mode:          rules.ModeAnalyze,
				FilePath:      matchPath,
				AnalyzeCache:  entry.rules,
				SchemaVersion: entry.schemaVersion,
			},
		)
		if err != nil {
			return nil, err, false
		}
		return res, nil, true
	}()
	if !ok || err != nil || ctx.Err() != nil {
		return
	}
	s.setTier2Result(ctx, gen, docSnap.URI, docSnap.Version, res.Diagnostics, wsCfg, loaded.LSP.ShowFormatDiagnostics)
}
