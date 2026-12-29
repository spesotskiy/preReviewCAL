package navsync

import (
	"context"
	"errors"
	"io/fs"
	"os"
	pathpkg "path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"prereviewcal/internal/config"
	"prereviewcal/internal/finsql"
	"prereviewcal/internal/gitdiff"
	"prereviewcal/internal/objectfile"
)

// pathChecker validates relative worktree paths once and caches the resolved
// root and already verified parent directories.
type pathChecker struct {
	root     string
	realRoot string
	mu       sync.Mutex
	safeDirs map[string]bool
}

func newPathChecker(root string) *pathChecker {
	cleanRoot := filepath.Clean(root)
	realRoot, err := filepath.EvalSymlinks(cleanRoot)
	if err != nil {
		realRoot = ""
	} else {
		realRoot = filepath.Clean(realRoot)
	}
	return &pathChecker{
		root:     cleanRoot,
		realRoot: realRoot,
		safeDirs: make(map[string]bool),
	}
}

func (p *pathChecker) safePath(rel string) bool {
	if rel == "" || strings.Contains(rel, ":") || strings.ContainsRune(rel, 0) {
		return false
	}
	slash := filepath.ToSlash(rel)
	if strings.HasPrefix(slash, "/") {
		return false
	}
	native := filepath.FromSlash(slash)
	if filepath.IsAbs(native) || !filepath.IsLocal(native) {
		return false
	}
	parts := strings.Split(slash, "/")
	for _, part := range parts {
		if part == "" || part == "." || part == ".." || !config.ValidNavSyncPathSegment(part) {
			return false
		}
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	if p.root == "" {
		return false
	}
	if p.realRoot == "" {
		resolved, err := filepath.EvalSymlinks(p.root)
		if err != nil {
			return false
		}
		p.realRoot = filepath.Clean(resolved)
	}
	if p.safeDirs == nil {
		p.safeDirs = make(map[string]bool)
	}
	cur := p.root
	deepest := p.root
	var verified []string
	for i, part := range parts {
		cur = filepath.Join(cur, part)
		if i < len(parts)-1 && p.safeDirs[cur] {
			deepest = cur
			continue
		}
		st, err := os.Lstat(cur)
		if errors.Is(err, os.ErrNotExist) {
			break
		}
		if err != nil || st.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 {
			return false
		}
		if i < len(parts)-1 {
			if !st.IsDir() {
				return false
			}
			deepest = cur
			verified = append(verified, cur)
		} else {
			if !st.Mode().IsRegular() {
				return false
			}
			deepest = cur
		}
	}
	realDeepest, err := filepath.EvalSymlinks(deepest)
	if err != nil {
		return false
	}
	inside, err := filepath.Rel(p.realRoot, realDeepest)
	if err != nil || inside == ".." || strings.HasPrefix(inside, ".."+string(filepath.Separator)) || filepath.IsAbs(inside) || (inside != "." && !filepath.IsLocal(inside)) {
		return false
	}
	for _, dir := range verified {
		p.safeDirs[dir] = true
	}
	return true
}

// safePath is the stateless one-shot form of pathChecker.safePath.
func safePath(root, rel string) bool {
	return newPathChecker(root).safePath(rel)
}

func exportFileMode(path string) fs.FileMode {
	if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
		return info.Mode().Perm()
	}
	return 0o644
}

func atomicWrite(path string, data []byte, mode fs.FileMode) error {
	effectiveMode := mode
	if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
		effectiveMode = info.Mode().Perm()
	} else if effectiveMode == 0 {
		effectiveMode = 0o644
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".navsync-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(effectiveMode); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return renameWithRetry(tmpName, path)
}

// renameWithRetry retries a rename that Windows refuses while another process
// holds the destination open (sharing violation) or while it is read-only.
func renameWithRetry(from, to string) error {
	const attempts = 8
	var err error
	for i := 0; i < attempts; i++ {
		if err = os.Rename(from, to); err == nil {
			return nil
		}
		if !retryableRenameError(err) {
			return err
		}
		if info, statErr := os.Stat(to); statErr == nil && info.Mode().Perm()&0o200 == 0 {
			_ = os.Chmod(to, 0o600)
		}
		time.Sleep(time.Duration(i+1) * 15 * time.Millisecond)
	}
	return err
}

// fileEntry is one object file path and its object name.
type fileEntry struct {
	path string
	name string
}

func identifyBranchFile(ctx context.Context, root string, id gitdiff.NavGitIdentity, rel string, naming config.FileNamingConfig) (finsql.ObjectKey, string, bool, error) {
	base := pathpkg.Base(filepath.ToSlash(rel))
	if typ, objID, name, ok := naming.ParseFilename(base); ok {
		if k, ok := CanonicalKey(finsql.ObjectKey{Type: typ, ID: objID}); ok {
			return k, name, true, nil
		}
	}
	if data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel))); err == nil {
		if typ, objID, name, ok := objectfile.ParseHeader(data); ok {
			if k, ok := CanonicalKey(finsql.ObjectKey{Type: typ, ID: objID}); ok {
				return k, name, true, nil
			}
		}
	}
	commits := []string{id.BaseTipSHA}
	if id.MergeBaseSHA != "" && id.MergeBaseSHA != id.BaseTipSHA {
		commits = append(commits, id.MergeBaseSHA)
	}
	for _, commit := range commits {
		blobs, err := gitdiff.ReadNavBaseBlobs(ctx, root, commit, []string{rel})
		if err != nil {
			return finsql.ObjectKey{}, "", false, err
		}
		data, ok := blobs[rel]
		if !ok {
			continue
		}
		if typ, objID, name, ok := objectfile.ParseHeader(data); ok {
			if k, ok := CanonicalKey(finsql.ObjectKey{Type: typ, ID: objID}); ok {
				return k, name, true, nil
			}
		}
	}
	return finsql.ObjectKey{}, "", false, nil
}

func loadBaseIndex(ctx context.Context, root, commit string, naming config.FileNamingConfig) (map[finsql.ObjectKey]fileEntry, error) {
	paths, err := gitdiff.ListNavTreePaths(ctx, root, commit, naming)
	if err != nil {
		return nil, err
	}
	idx := make(map[finsql.ObjectKey]fileEntry, len(paths))
	var unmatched []string
	for _, rel := range paths {
		base := pathpkg.Base(filepath.ToSlash(rel))
		if typ, id, name, ok := naming.ParseFilename(base); ok {
			if k, ok := CanonicalKey(finsql.ObjectKey{Type: typ, ID: id}); ok {
				if _, exists := idx[k]; !exists {
					idx[k] = fileEntry{path: rel, name: name}
				}
				continue
			}
		}
		unmatched = append(unmatched, rel)
	}
	if len(unmatched) == 0 {
		return idx, nil
	}
	blobs, err := gitdiff.ReadNavBaseBlobs(ctx, root, commit, unmatched)
	if err != nil {
		return nil, err
	}
	for _, rel := range unmatched {
		data, ok := blobs[rel]
		if !ok {
			continue
		}
		typ, id, name, ok := objectfile.ParseHeader(data)
		if !ok {
			continue
		}
		k, ok := CanonicalKey(finsql.ObjectKey{Type: typ, ID: id})
		if !ok {
			continue
		}
		if _, exists := idx[k]; !exists {
			idx[k] = fileEntry{path: rel, name: name}
		}
	}
	return idx, nil
}

func loadWorktreeIndex(ctx context.Context, root string, naming config.FileNamingConfig, requireExists bool) (map[finsql.ObjectKey]fileEntry, error) {
	paths, err := gitdiff.ListNavWorktreeFiles(ctx, root, naming)
	if err != nil {
		return nil, err
	}
	idx := make(map[finsql.ObjectKey]fileEntry, len(paths))
	var checker *pathChecker
	for _, rel := range paths {
		base := pathpkg.Base(filepath.ToSlash(rel))
		full := filepath.Join(root, filepath.FromSlash(rel))
		if typ, id, name, ok := naming.ParseFilename(base); ok {
			k, ok := CanonicalKey(finsql.ObjectKey{Type: typ, ID: id})
			if !ok {
				continue
			}
			if requireExists {
				info, statErr := os.Stat(full)
				if statErr != nil || !info.Mode().IsRegular() {
					continue
				}
			}
			if _, exists := idx[k]; !exists {
				idx[k] = fileEntry{path: rel, name: name}
			}
			continue
		}
		// The filename does not match fileNaming, but the object header may
		// still identify the file. Never read links or non-regular files.
		if checker == nil {
			checker = newPathChecker(root)
		}
		if !checker.safePath(rel) {
			continue
		}
		info, statErr := os.Stat(full)
		if statErr != nil || !info.Mode().IsRegular() {
			continue
		}
		data, err := os.ReadFile(full)
		if err != nil {
			continue
		}
		typ, id, name, ok := objectfile.ParseHeader(data)
		if !ok {
			continue
		}
		k, ok := CanonicalKey(finsql.ObjectKey{Type: typ, ID: id})
		if !ok {
			continue
		}
		if _, exists := idx[k]; !exists {
			idx[k] = fileEntry{path: rel, name: name}
		}
	}
	return idx, nil
}
