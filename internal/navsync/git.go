package navsync

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"prereviewcal/internal/config"
	"prereviewcal/internal/finsql"
	"prereviewcal/internal/gitdiff"
	"prereviewcal/internal/objectfile"
)

// gitCommand runs a read-only git query without optional index refreshes and
// without credential prompts, so NAV Sync never blocks on or rewrites the
// repository while inspecting it.
func gitCommand(ctx context.Context, dir string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0")
	return cmd
}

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
	BaseRef      string
	BaseFullRef  string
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
		BaseRef:      raw.BaseRef,
		BaseFullRef:  raw.BaseFullRef,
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
		key, name, included, err := parseGitObjectFile(file.Path, file.Data, naming)
		if err != nil {
			return nil, err
		}
		if !included {
			continue
		}
		if prev, exists := out[key]; exists {
			return nil, fmt.Errorf("duplicate NAV object %s %d in %s and %s", key.Type, key.ID, prev.Path, file.Path)
		}
		out[key] = GitFile{Path: file.Path, Text: string(file.Data), Name: name}
	}
	return out, nil
}

// parseGitObjectFile validates one NAV object file path/header pair and returns
// its key. included is false only for a non-object file whose name does not
// match the configured naming template and whose content has no OBJECT line.
func parseGitObjectFile(filePath string, data []byte, naming config.FileNamingConfig) (key finsql.ObjectKey, name string, included bool, err error) {
	objType, id, name, ok := objectfile.ParseHeader(data)
	baseName := path.Base(filePath)
	parsedType, parsedID, _, parsed := naming.ParseFilename(baseName)
	if !ok && !strings.HasPrefix(strings.TrimSpace(string(data)), "OBJECT ") && !parsed {
		return finsql.ObjectKey{}, "", false, nil
	}
	if !ok || objType == "" || id <= 0 || strings.TrimSpace(name) == "" {
		return finsql.ObjectKey{}, "", false, fmt.Errorf("%s: invalid NAV object header", filePath)
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return finsql.ObjectKey{}, "", false, fmt.Errorf("%s: invalid object name %q", filePath, name)
		}
	}
	if parsed {
		if !strings.EqualFold(parsedType, objType) || parsedID != id {
			return finsql.ObjectKey{}, "", false, fmt.Errorf("%s: filename names %s %d but header is %s %d", filePath, parsedType, parsedID, objType, id)
		}
		expected := filepath.Base(naming.FormatFilename(objType, id, name))
		if !strings.EqualFold(baseName, expected) {
			return finsql.ObjectKey{}, "", false, fmt.Errorf("%s: filename conflicts with object header %s %d %q", filePath, objType, id, name)
		}
	}
	return finsql.ObjectKey{Type: objType, ID: id}, name, true, nil
}

func changedGitKeys(current, mergeBase map[finsql.ObjectKey]GitFile) []finsql.ObjectKey {
	changed := make(map[finsql.ObjectKey]struct{})
	for key, cur := range current {
		old, ok := mergeBase[key]
		if !ok || textChanged(old.Text, cur.Text) {
			changed[key] = struct{}{}
		}
	}
	for key := range mergeBase {
		if _, ok := current[key]; !ok {
			changed[key] = struct{}{}
		}
	}
	return sortedObjectKeys(changed)
}
