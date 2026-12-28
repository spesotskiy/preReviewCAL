package navsync

import (
	"context"
	"path/filepath"
	"sort"

	"prereviewcal/internal/config"
	"prereviewcal/internal/i18n"
)

// CheckPaths returns sorted unique slash-relative paths of existing regular
// NAV object files changed on the branch relative to the selected base. It
// does not require finsql configuration and never queries NAV, takes a lock,
// or writes to disk.
func CheckPaths(ctx context.Context, workspace string, cfg *config.Config, base Base) ([]string, error) {
	ctx = normalizeContext(ctx)
	if cfg == nil || workspace == "" {
		return nil, codedError(i18n.DefaultLang, i18n.NavSyncCodeInvalidRequest)
	}
	lang := cfg.LanguageValue()
	if cfg.NavSync.Validate() != nil {
		return nil, codedError(lang, i18n.NavSyncCodeInvalidConfig)
	}
	if ctx.Err() != nil {
		return nil, codedError(lang, i18n.NavSyncCodeCancelled)
	}
	root, err := resolveWorkspaceRoot(workspace, lang)
	if err != nil {
		return nil, err
	}
	s := &Service{
		opts:   Options{Workspace: root, Config: cfg},
		lang:   lang,
		root:   root,
		naming: cfg.FileNaming,
		paths:  newPathChecker(root),
	}
	id, err := s.identity(ctx, base)
	if err != nil {
		return nil, err
	}
	ic := s.newItemContext(ctx, id, nil)
	if err := ic.loadBranch(); err != nil {
		return nil, err
	}
	if ctx.Err() != nil {
		return nil, s.fail(i18n.NavSyncCodeCancelled)
	}
	paths := make([]string, 0, len(ic.branch))
	seen := make(map[string]bool, len(ic.branch))
	for _, it := range ic.branch {
		if ctx.Err() != nil {
			return nil, s.fail(i18n.NavSyncCodeCancelled)
		}
		if !it.fileExists {
			continue
		}
		rel := filepath.ToSlash(it.Item.Path)
		if !s.paths.safePath(rel) || seen[rel] {
			continue
		}
		seen[rel] = true
		paths = append(paths, rel)
	}
	sort.Strings(paths)
	return paths, nil
}
