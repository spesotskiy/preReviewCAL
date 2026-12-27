package navsync

import (
	"context"
	"fmt"
	"path"
	"sort"
	"strings"

	"prereviewcal/internal/config"
	"prereviewcal/internal/finsql"
	"prereviewcal/internal/gitdiff"
)

// ReadIdentity resolves only the pinned repository metadata of a NAV Sync
// snapshot. It performs no worktree file or Git tree traversal.
func ReadIdentity(ctx context.Context, workspace, baseRef string) (GitSnapshot, error) {
	meta, err := gitdiff.ReadNavIdentity(ctx, workspace, baseRef)
	if err != nil {
		return GitSnapshot{}, err
	}
	return GitSnapshot{
		Root:         meta.Root,
		CommonDir:    meta.CommonDir,
		Branch:       meta.Branch,
		HeadSHA:      meta.HeadSHA,
		BaseRef:      meta.BaseRef,
		BaseFullRef:  meta.BaseFullRef,
		BaseTipSHA:   meta.BaseTipSHA,
		MergeBaseSHA: meta.MergeBaseSHA,
	}, nil
}

// ReadSelection has the same contract as ReadGit, but Current and Base contain
// only changed keys plus extra keys. Unchanged files and Git blobs are not
// read; Changed is still computed exactly as in ReadGit.
func ReadSelection(ctx context.Context, workspace, baseRef string, naming config.FileNamingConfig, extra []finsql.ObjectKey) (GitSnapshot, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return GitSnapshot{}, err
	}
	meta, err := gitdiff.ReadNavIdentity(ctx, workspace, baseRef)
	if err != nil {
		return GitSnapshot{}, err
	}
	return readSelection(ctx, meta, naming, extra)
}

type navParsedFile struct {
	key      finsql.ObjectKey
	name     string
	data     []byte
	included bool
}

type navTreeSelection struct {
	naming config.FileNamingConfig
	blobs  *gitdiff.BlobReader
	byKey  map[finsql.ObjectKey][]string
	byPath map[string]string
	parsed map[string]navParsedFile
}

type navWorktreeSelection struct {
	byKey map[finsql.ObjectKey][]string
}

func addIndexedKey(byKey map[finsql.ObjectKey][]string, key finsql.ObjectKey, filePath string) error {
	if prev := byKey[key]; len(prev) > 0 {
		return fmt.Errorf("duplicate NAV object %s %d in %s and %s", key.Type, key.ID, prev[0], filePath)
	}
	byKey[key] = []string{filePath}
	return nil
}

func buildNavWorktreeSelection(ctx context.Context, wt *gitdiff.NavWorktreeReader, paths []string, deleted map[string]bool, naming config.FileNamingConfig) (*navWorktreeSelection, error) {
	idx := &navWorktreeSelection{byKey: make(map[finsql.ObjectKey][]string, len(paths))}
	for _, rel := range paths {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if deleted[rel] {
			continue
		}
		if parsedType, parsedID, _, parsed := naming.ParseFilename(path.Base(rel)); parsed {
			key := finsql.ObjectKey{Type: parsedType, ID: parsedID}
			if err := addIndexedKey(idx.byKey, key, rel); err != nil {
				return nil, err
			}
			continue
		}
		data, ok, err := wt.Read(rel)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		key, _, included, err := parseGitObjectFile(rel, data, naming)
		if err != nil {
			return nil, err
		}
		if !included {
			continue
		}
		if err := addIndexedKey(idx.byKey, key, rel); err != nil {
			return nil, err
		}
	}
	return idx, nil
}

func buildNavTreeSelection(ctx context.Context, blobs *gitdiff.BlobReader, entries []gitdiff.NavTreeFile, naming config.FileNamingConfig) (*navTreeSelection, error) {
	idx := &navTreeSelection{
		naming: naming,
		blobs:  blobs,
		byKey:  make(map[finsql.ObjectKey][]string, len(entries)),
		byPath: make(map[string]string, len(entries)),
		parsed: make(map[string]navParsedFile),
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		idx.byPath[entry.Path] = entry.OID
		if parsedType, parsedID, _, parsed := naming.ParseFilename(path.Base(entry.Path)); parsed {
			key := finsql.ObjectKey{Type: parsedType, ID: parsedID}
			if err := addIndexedKey(idx.byKey, key, entry.Path); err != nil {
				return nil, err
			}
			continue
		}
		pf, err := idx.readParsed(entry.Path)
		if err != nil {
			return nil, err
		}
		if !pf.included {
			continue
		}
		if err := addIndexedKey(idx.byKey, pf.key, entry.Path); err != nil {
			return nil, err
		}
	}
	return idx, nil
}

func (t *navTreeSelection) readParsed(rel string) (navParsedFile, error) {
	if pf, ok := t.parsed[rel]; ok {
		return pf, nil
	}
	oid, ok := t.byPath[rel]
	if !ok {
		return navParsedFile{}, fmt.Errorf("%s: missing from git tree", rel)
	}
	data, err := t.blobs.Read(oid)
	if err != nil {
		return navParsedFile{}, fmt.Errorf("read blob %s for %s: %w", oid, rel, err)
	}
	key, name, included, err := parseGitObjectFile(rel, data, t.naming)
	if err != nil {
		return navParsedFile{}, err
	}
	pf := navParsedFile{key: key, name: name, data: data, included: included}
	t.parsed[rel] = pf
	return pf, nil
}

func readSelection(ctx context.Context, meta gitdiff.NavGitIdentity, naming config.FileNamingConfig, extra []finsql.ObjectKey) (GitSnapshot, error) {
	paths, err := gitdiff.ListNavWorktreePaths(ctx, meta.Root, naming)
	if err != nil {
		return GitSnapshot{}, err
	}
	deleted, err := gitdiff.ListNavWorktreeDeleted(ctx, meta.Root)
	if err != nil {
		return GitSnapshot{}, err
	}
	wt := gitdiff.NewNavWorktreeReader(meta.Root)
	worktreeIdx, err := buildNavWorktreeSelection(ctx, wt, paths, deleted, naming)
	if err != nil {
		return GitSnapshot{}, fmt.Errorf("current worktree: %w", err)
	}

	blobs := gitdiff.NewNavBlobReader(ctx, meta.Root)
	defer blobs.Close()
	baseEntries, err := gitdiff.ListNavTreeFiles(ctx, meta.Root, meta.BaseTipSHA, naming)
	if err != nil {
		return GitSnapshot{}, fmt.Errorf("read base tree %s: %w", meta.BaseTipSHA, err)
	}
	baseIdx, err := buildNavTreeSelection(ctx, blobs, baseEntries, naming)
	if err != nil {
		return GitSnapshot{}, fmt.Errorf("base tree: %w", err)
	}
	mergeIdx := baseIdx
	if meta.BaseTipSHA != meta.MergeBaseSHA {
		mergeEntries, err := gitdiff.ListNavTreeFiles(ctx, meta.Root, meta.MergeBaseSHA, naming)
		if err != nil {
			return GitSnapshot{}, fmt.Errorf("read merge-base tree %s: %w", meta.MergeBaseSHA, err)
		}
		mergeIdx, err = buildNavTreeSelection(ctx, blobs, mergeEntries, naming)
		if err != nil {
			return GitSnapshot{}, fmt.Errorf("merge-base tree: %w", err)
		}
	}

	changedPaths, err := gitdiff.ListNavChangedPaths(ctx, meta.Root, meta.MergeBaseSHA, naming)
	if err != nil {
		return GitSnapshot{}, err
	}
	currentChanged := make(map[finsql.ObjectKey]GitFile)
	mergeChanged := make(map[finsql.ObjectKey]GitFile)
	for _, rel := range changedPaths {
		if err := ctx.Err(); err != nil {
			return GitSnapshot{}, err
		}
		data, ok, err := wt.Read(rel)
		if err != nil {
			return GitSnapshot{}, fmt.Errorf("current worktree: %w", err)
		}
		if ok {
			key, name, included, err := parseGitObjectFile(rel, data, naming)
			if err != nil {
				return GitSnapshot{}, fmt.Errorf("current worktree: %w", err)
			}
			if included {
				if prev, exists := currentChanged[key]; exists {
					return GitSnapshot{}, fmt.Errorf("duplicate NAV object %s %d in %s and %s", key.Type, key.ID, prev.Path, rel)
				}
				currentChanged[key] = GitFile{Path: rel, Text: string(data), Name: name}
			}
		}
		if _, exists := mergeIdx.byPath[rel]; exists {
			pf, err := mergeIdx.readParsed(rel)
			if err != nil {
				return GitSnapshot{}, fmt.Errorf("merge-base tree: %w", err)
			}
			if pf.included {
				if prev, exists := mergeChanged[pf.key]; exists {
					return GitSnapshot{}, fmt.Errorf("duplicate NAV object %s %d in %s and %s", pf.key.Type, pf.key.ID, prev.Path, rel)
				}
				mergeChanged[pf.key] = GitFile{Path: rel, Text: string(pf.data), Name: pf.name}
			}
		}
	}

	changedSet := make(map[finsql.ObjectKey]struct{})
	for key, cur := range currentChanged {
		old, ok := mergeChanged[key]
		if !ok || textChanged(old.Text, cur.Text) {
			changedSet[key] = struct{}{}
		}
	}
	for key := range mergeChanged {
		if _, ok := currentChanged[key]; !ok {
			changedSet[key] = struct{}{}
		}
	}
	changed := sortedObjectKeys(changedSet)

	selected := make(map[finsql.ObjectKey]struct{}, len(changed)+len(extra))
	for _, key := range changed {
		selected[key] = struct{}{}
	}
	for _, key := range extra {
		selected[key] = struct{}{}
	}
	keys := sortedObjectKeys(selected)
	current := make(map[finsql.ObjectKey]GitFile, len(keys))
	base := make(map[finsql.ObjectKey]GitFile, len(keys))
	for _, key := range keys {
		if err := ctx.Err(); err != nil {
			return GitSnapshot{}, err
		}
		if file, ok := currentChanged[key]; ok {
			current[key] = file
		} else if found := worktreeIdx.byKey[key]; len(found) > 0 {
			rel := found[0]
			data, ok, err := wt.Read(rel)
			if err != nil {
				return GitSnapshot{}, fmt.Errorf("current worktree: %w", err)
			}
			if ok {
				parsedKey, name, included, err := parseGitObjectFile(rel, data, naming)
				if err != nil {
					return GitSnapshot{}, fmt.Errorf("current worktree: %w", err)
				}
				if included && parsedKey == key {
					current[key] = GitFile{Path: rel, Text: string(data), Name: name}
				}
			}
		}
		if found := baseIdx.byKey[key]; len(found) > 0 {
			rel := found[0]
			pf, err := baseIdx.readParsed(rel)
			if err != nil {
				return GitSnapshot{}, fmt.Errorf("base tree: %w", err)
			}
			if pf.included && pf.key == key {
				base[key] = GitFile{Path: rel, Text: string(pf.data), Name: pf.name}
			}
		}
	}

	return GitSnapshot{
		Root:         meta.Root,
		CommonDir:    meta.CommonDir,
		Branch:       meta.Branch,
		HeadSHA:      meta.HeadSHA,
		BaseRef:      meta.BaseRef,
		BaseFullRef:  meta.BaseFullRef,
		BaseTipSHA:   meta.BaseTipSHA,
		MergeBaseSHA: meta.MergeBaseSHA,
		Current:      current,
		Base:         base,
		Changed:      changed,
	}, nil
}

func sortedObjectKeys(keys map[finsql.ObjectKey]struct{}) []finsql.ObjectKey {
	out := make([]finsql.ObjectKey, 0, len(keys))
	for key := range keys {
		out = append(out, key)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Type != out[j].Type {
			return out[i].Type < out[j].Type
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func textChanged(a, b string) bool {
	return a != b && strings.ReplaceAll(a, "\r\n", "\n") != strings.ReplaceAll(b, "\r\n", "\n")
}
