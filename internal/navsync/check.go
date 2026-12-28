package navsync

import (
	"context"
	"os"
	"path/filepath"

	"prereviewcal/internal/config"
	"prereviewcal/internal/gitdiff"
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
	// Check files before grouping by object ID: both sides of a duplicate ID
	// can contain errors, and a deleted path must not mask a renamed file.
	files, err := gitdiff.ListNavBranchFiles(ctx, root, id.MergeBaseSHA, s.naming)
	if err != nil {
		return nil, s.gitFailure(ctx, err)
	}
	paths := make([]string, 0, len(files))
	for _, rel := range files {
		if ctx.Err() != nil {
			return nil, s.fail(i18n.NavSyncCodeCancelled)
		}
		if !s.paths.safePath(rel) {
			continue
		}
		info, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel)))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil || !info.Mode().IsRegular() {
			return nil, s.fail(i18n.NavSyncCodeAccessDenied)
		}
		_, _, ok, err := identifyBranchFile(ctx, root, id, rel, s.naming)
		if err != nil {
			return nil, s.gitFailure(ctx, err)
		}
		if ok {
			paths = append(paths, rel)
		}
	}
	return paths, nil
}
