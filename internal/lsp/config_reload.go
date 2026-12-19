package lsp

import (
	"context"
	"maps"
	"path/filepath"
)

const configFileName = ".prereviewcal.json"

// Only these settings affect the disk inventory. Changing a rule should
// refresh diagnostics without scanning the entire workspace.
type workspaceSettings struct {
	root, symbolsDir, template, configDir string
	prefixes                              map[string]string
}

func (a *workspaceSettings) equal(b *workspaceSettings) bool {
	return a != nil && a.root == b.root && a.symbolsDir == b.symbolsDir &&
		a.configDir == b.configDir && a.template == b.template && maps.Equal(a.prefixes, b.prefixes)
}

func (s *Server) isConfigEventRelevant(path string) bool {
	dir := filepath.Dir(path)
	if root := s.WorkspaceRoot(); root != "" {
		if _, ok := relWithin(dir, root); ok {
			return true
		}
	}
	for _, snap := range s.documents.snapshots() {
		if snap.Path != "" {
			if _, ok := relWithin(dir, filepath.Dir(snap.Path)); ok {
				return true
			}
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
		s.dropIncrementalCache(key)
		s.dropSemanticCache(key)
	}
	if root := s.WorkspaceRoot(); root != "" {
		s.loadWorkspace(root, snaps)
	}
	st := s.WorkspaceStore()
	for _, snap := range snaps {
		if ctx.Err() != nil {
			return
		}
		key := CanonicalURI(snap.URI)
		if st != nil {
			s.scheduleTier2ForURI(key, st.Snapshot(), true)
		}
		s.scheduler.runImmediate(key, func(ctx context.Context, gen uint64) {
			s.runTier1(ctx, key, snap, gen)
		})
	}
}
