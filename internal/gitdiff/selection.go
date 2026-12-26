package gitdiff

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"prereviewcal/internal/config"
)

// NavTreeFile is one NAV object file entry in a Git tree, without its blob
// content.
type NavTreeFile struct {
	Path string
	OID  string
}

// ReadNavIdentity resolves the repository metadata and pinned revisions without
// listing or reading worktree files or Git trees.
func ReadNavIdentity(ctx context.Context, workspace, baseRef string) (NavGitIdentity, error) {
	return readNavMeta(ctx, workspace, baseRef)
}

// ListNavWorktreePaths lists tracked and non-ignored untracked NAV object file
// paths in sorted order. It does not read file contents or Git blobs.
func ListNavWorktreePaths(ctx context.Context, root string, naming config.FileNamingConfig) ([]string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return listNavWorktreePaths(ctx, root, naming)
}

// ListNavWorktreeDeleted lists tracked paths missing from the worktree. It lets
// callers skip them while indexing paths from the read-only file listing.
func ListNavWorktreeDeleted(ctx context.Context, root string) (map[string]bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	out, err := runNavGit(ctx, root, "ls-files", "-z", "--deleted")
	if err != nil {
		return nil, fmt.Errorf("list deleted worktree files: %w", err)
	}
	deleted := make(map[string]bool)
	for _, rawPath := range strings.Split(string(out), "\x00") {
		if rawPath == "" {
			continue
		}
		if err := validateNavGitPath(rawPath); err != nil {
			return nil, err
		}
		deleted[rawPath] = true
	}
	return deleted, nil
}

// ListNavTreeFiles lists NAV object file entries at commit without reading
// their blob contents. Symlinks and other unsupported tree entries are
// rejected by the underlying tree listing.
func ListNavTreeFiles(ctx context.Context, root, commit string, naming config.FileNamingConfig) ([]NavTreeFile, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	entries, err := listNavTree(ctx, root, commit, naming)
	if err != nil {
		return nil, err
	}
	files := make([]NavTreeFile, len(entries))
	for i, entry := range entries {
		files[i] = NavTreeFile{Path: entry.Path, OID: entry.OID}
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	return files, nil
}

// ListNavChangedPaths returns NAV object paths whose working tree state differs
// from mergeBaseSHA, plus non-ignored untracked object files. Renames are not
// detected, so both the old and new paths are returned.
func ListNavChangedPaths(ctx context.Context, root, mergeBaseSHA string, naming config.FileNamingConfig) ([]string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !isNavHexSHA(mergeBaseSHA) {
		return nil, fmt.Errorf("invalid merge-base commit id %q", mergeBaseSHA)
	}
	diffOut, err := runNavGit(ctx, root, "diff", "-z", "--no-renames", "--name-only", mergeBaseSHA, "--")
	if err != nil {
		return nil, fmt.Errorf("list changed files: %w", err)
	}
	untrackedOut, err := runNavGit(ctx, root, "ls-files", "-z", "--others", "--exclude-standard")
	if err != nil {
		return nil, fmt.Errorf("list untracked files: %w", err)
	}
	seen := make(map[string]bool)
	var paths []string
	add := func(out []byte) error {
		for _, rawPath := range strings.Split(string(out), "\x00") {
			if rawPath == "" {
				continue
			}
			if err := validateNavGitPath(rawPath); err != nil {
				return err
			}
			if !naming.IsObjectFile(rawPath) || seen[rawPath] {
				continue
			}
			seen[rawPath] = true
			paths = append(paths, rawPath)
		}
		return nil
	}
	if err := add(diffOut); err != nil {
		return nil, err
	}
	if err := add(untrackedOut); err != nil {
		return nil, err
	}
	sort.Strings(paths)
	return paths, nil
}

// NavWorktreeReader reads worktree files with the same path and symlink checks
// as ReadNavGit. Safe directory checks are cached across reads.
type NavWorktreeReader struct {
	root     string
	safeDirs map[string]bool
}

// NewNavWorktreeReader creates a reader rooted at a canonical Git worktree.
func NewNavWorktreeReader(root string) *NavWorktreeReader {
	return &NavWorktreeReader{root: root, safeDirs: make(map[string]bool)}
}

// Read reads rel from the worktree. ok is false when the path is missing or is
// replaced by a directory, matching ReadNavGit's file discovery.
func (r *NavWorktreeReader) Read(rel string) ([]byte, bool, error) {
	if err := validateNavGitPath(rel); err != nil {
		return nil, false, err
	}
	return readNavWorktreeFile(r.root, rel, r.safeDirs)
}

// NewNavBlobReader creates a context-aware persistent Git blob reader.
func NewNavBlobReader(ctx context.Context, root string) *BlobReader {
	if ctx == nil {
		ctx = context.Background()
	}
	return &BlobReader{ctx: ctx, dir: root}
}
