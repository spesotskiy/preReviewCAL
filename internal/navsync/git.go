package navsync

import (
	"context"
	"fmt"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"prereviewcal/internal/config"
	"prereviewcal/internal/finsql"
	"prereviewcal/internal/gitdiff"
	"prereviewcal/internal/objectfile"
)

// GitFile is one NAV object file from a Git worktree or tree snapshot.
// Path is relative to the Git root and uses forward slashes; Text is the
// exact file content; Name is the object name from the OBJECT header.
type GitFile struct {
	Path string
	Text string
	Name string
}

// GitSnapshot is a read-only view of the current worktree compared with a
// pinned base tip and its merge-base with HEAD.
type GitSnapshot struct {
	Root         string
	CommonDir    string
	Branch       string
	HeadSHA      string
	BaseTipSHA   string
	MergeBaseSHA string
	Current      map[finsql.ObjectKey]GitFile
	Base         map[finsql.ObjectKey]GitFile
	Changed      []finsql.ObjectKey
}

// ReadGit reads the current worktree, the base ref tip and the merge-base into
// object-keyed maps. Changed contains stable, unique keys whose saved worktree
// content differs from the merge-base, including both sides of deletions and
// ID changes; a pure path rename with identical text is not a change.
func ReadGit(ctx context.Context, workspace, baseRef string, naming config.FileNamingConfig) (GitSnapshot, error) {
	raw, err := gitdiff.ReadNavGit(ctx, workspace, baseRef, naming)
	if err != nil {
		return GitSnapshot{}, err
	}
	current, err := indexGitFiles(raw.Current, naming)
	if err != nil {
		return GitSnapshot{}, fmt.Errorf("current worktree: %w", err)
	}
	base, err := indexGitFiles(raw.Base, naming)
	if err != nil {
		return GitSnapshot{}, fmt.Errorf("base tree: %w", err)
	}
	mergeBase := base
	if raw.MergeBaseSHA != raw.BaseTipSHA {
		mergeBase, err = indexGitFiles(raw.MergeBase, naming)
	}
	if err != nil {
		return GitSnapshot{}, fmt.Errorf("merge-base tree: %w", err)
	}
	return GitSnapshot{
		Root:         raw.Root,
		CommonDir:    raw.CommonDir,
		Branch:       raw.Branch,
		HeadSHA:      raw.HeadSHA,
		BaseTipSHA:   raw.BaseTipSHA,
		MergeBaseSHA: raw.MergeBaseSHA,
		Current:      current,
		Base:         base,
		Changed:      changedGitKeys(current, mergeBase),
	}, nil
}

func indexGitFiles(files []gitdiff.NavGitFile, naming config.FileNamingConfig) (map[finsql.ObjectKey]GitFile, error) {
	sorted := append([]gitdiff.NavGitFile(nil), files...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Path < sorted[j].Path })

	out := make(map[finsql.ObjectKey]GitFile, len(sorted))
	for _, file := range sorted {
		objType, id, name, ok := objectfile.ParseHeader(file.Data)
		if !ok && !strings.HasPrefix(strings.TrimSpace(string(file.Data)), "OBJECT ") {
			if _, _, _, parsed := naming.ParseFilename(path.Base(file.Path)); !parsed {
				continue
			}
		}
		if !ok || objType == "" || id <= 0 || strings.TrimSpace(name) == "" {
			return nil, fmt.Errorf("%s: invalid NAV object header", file.Path)
		}
		for _, r := range name {
			if r < 0x20 || r == 0x7f {
				return nil, fmt.Errorf("%s: invalid object name %q", file.Path, name)
			}
		}
		baseName := path.Base(file.Path)
		if parsedType, parsedID, _, parsed := naming.ParseFilename(baseName); parsed {
			if !strings.EqualFold(parsedType, objType) || parsedID != id {
				return nil, fmt.Errorf("%s: filename names %s %d but header is %s %d", file.Path, parsedType, parsedID, objType, id)
			}
			expected := filepath.Base(naming.FormatFilename(objType, id, name))
			if !strings.EqualFold(baseName, expected) {
				return nil, fmt.Errorf("%s: filename conflicts with object header %s %d %q", file.Path, objType, id, name)
			}
		}
		key := finsql.ObjectKey{Type: objType, ID: id}
		if prev, exists := out[key]; exists {
			return nil, fmt.Errorf("duplicate NAV object %s %d in %s and %s", key.Type, key.ID, prev.Path, file.Path)
		}
		out[key] = GitFile{Path: file.Path, Text: string(file.Data), Name: name}
	}
	return out, nil
}

func changedGitKeys(current, mergeBase map[finsql.ObjectKey]GitFile) []finsql.ObjectKey {
	changed := make(map[finsql.ObjectKey]struct{})
	for key, cur := range current {
		old, ok := mergeBase[key]
		if !ok || (old.Text != cur.Text && strings.ReplaceAll(old.Text, "\r\n", "\n") != strings.ReplaceAll(cur.Text, "\r\n", "\n")) {
			changed[key] = struct{}{}
		}
	}
	for key := range mergeBase {
		if _, ok := current[key]; !ok {
			changed[key] = struct{}{}
		}
	}
	out := make([]finsql.ObjectKey, 0, len(changed))
	for key := range changed {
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
