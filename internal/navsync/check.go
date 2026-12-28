package navsync

import (
	"context"
	"os"
	"path/filepath"

	"prereviewcal/internal/config"
	"prereviewcal/internal/gitdiff"
	"prereviewcal/internal/i18n"
)

// CheckSelection holds the changed worktree object paths to check and the
// merge-base snapshots for all affected object paths. Before keys are
// slash-relative paths present in the merge-base, including deleted paths and
// old sides of renames; paths absent from the merge-base are omitted.
type CheckSelection struct {
	Paths  []string
	Before map[string][]byte
}

// CheckPaths returns sorted unique slash-relative paths of existing regular
// NAV object files changed on the branch relative to the selected base. It
// does not require finsql configuration and never queries NAV, takes a lock,
// or writes to disk.
func CheckPaths(ctx context.Context, workspace string, cfg *config.Config, base Base) ([]string, error) {
	selection, err := selectForCheck(ctx, workspace, cfg, base, false)
	if err != nil {
		return nil, err
	}
	return selection.Paths, nil
}

// SelectForCheck returns the paths CheckPaths would return together with the
// merge-base blob snapshots of affected object paths. It reads only affected
// blobs from Git and never queries NAV, takes a lock, or writes to disk.
func SelectForCheck(ctx context.Context, workspace string, cfg *config.Config, base Base) (CheckSelection, error) {
	return selectForCheck(ctx, workspace, cfg, base, true)
}

func selectForCheck(ctx context.Context, workspace string, cfg *config.Config, base Base, withBefore bool) (CheckSelection, error) {
	ctx = normalizeContext(ctx)
	if cfg == nil || workspace == "" {
		return CheckSelection{}, codedError(i18n.DefaultLang, i18n.NavSyncCodeInvalidRequest)
	}
	lang := cfg.LanguageValue()
	if cfg.NavSync.Validate() != nil {
		return CheckSelection{}, codedError(lang, i18n.NavSyncCodeInvalidConfig)
	}
	if ctx.Err() != nil {
		return CheckSelection{}, codedError(lang, i18n.NavSyncCodeCancelled)
	}
	root, err := resolveWorkspaceRoot(workspace, lang)
	if err != nil {
		return CheckSelection{}, err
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
		return CheckSelection{}, err
	}
	// Check files before grouping by object ID: both sides of a duplicate ID
	// can contain errors, and a deleted path must not mask a renamed file.
	files, err := gitdiff.ListNavBranchFiles(ctx, root, id.MergeBaseSHA, s.naming)
	if err != nil {
		return CheckSelection{}, s.gitFailure(ctx, err)
	}
	paths := make([]string, 0, len(files))
	var affected []string
	for _, rel := range files {
		if ctx.Err() != nil {
			return CheckSelection{}, s.fail(i18n.NavSyncCodeCancelled)
		}
		if !s.paths.safePath(rel) {
			continue
		}
		if withBefore {
			affected = append(affected, rel)
		}
		info, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel)))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil || !info.Mode().IsRegular() {
			return CheckSelection{}, s.fail(i18n.NavSyncCodeAccessDenied)
		}
		_, _, ok, err := identifyBranchFile(ctx, root, id, rel, s.naming)
		if err != nil {
			return CheckSelection{}, s.gitFailure(ctx, err)
		}
		if ok {
			paths = append(paths, rel)
		}
	}
	selection := CheckSelection{Paths: paths}
	if withBefore {
		before, err := gitdiff.ReadNavBaseBlobs(ctx, root, id.MergeBaseSHA, affected)
		if err != nil {
			return CheckSelection{}, s.gitFailure(ctx, err)
		}
		selection.Before = before
	}
	return selection, nil
}
