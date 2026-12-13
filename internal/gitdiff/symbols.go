package gitdiff

import (
	"fmt"
	"path/filepath"
	"strings"

	"prereviewcal/internal/config"
	"prereviewcal/internal/objectfile"
)

// SymbolsDirSources returns schema sources pinned to the staged index or
// commit-range head when dir is inside the repository. A nil result means the
// directory is external and should be read from disk as an explicit fallback.
func SymbolsDirSources(root, dir string, mode Mode, snapshot Snapshot, naming config.FileNamingConfig) ([]objectfile.SchemaSource, bool, error) {
	if dir == "" {
		return nil, false, nil
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, false, err
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return nil, false, err
	}
	rel, err := filepath.Rel(absRoot, absDir)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return nil, false, nil
	}
	prefix := filepath.ToSlash(rel)
	if prefix == "." {
		prefix = ""
	} else {
		prefix += "/"
	}

	type entry struct{ path, oid string }
	var entries []entry
	switch mode {
	case ModeStaged:
		out, e := runGit(root, "ls-files", "--stage", "-z", "--", filepath.ToSlash(rel))
		if e != nil {
			return nil, true, e
		}
		for _, record := range strings.Split(string(out), "\x00") {
			if record == "" {
				continue
			}
			tab := strings.IndexByte(record, '\t')
			if tab < 0 {
				continue
			}
			meta, path := record[:tab], record[tab+1:]
			var modeText, oid, stage string
			if _, e := fmt.Sscanf(meta, "%s %s %s", &modeText, &oid, &stage); e != nil || stage != "0" || (modeText != "100644" && modeText != "100755") {
				continue
			}
			if strings.HasPrefix(path, prefix) {
				entries = append(entries, entry{path, oid})
			}
		}
	case ModeCommitRange:
		if snapshot.HeadSHA == "" {
			return nil, true, fmt.Errorf("commit-range head snapshot is unavailable")
		}
		out, e := runGit(root, "ls-tree", "-r", "-z", snapshot.HeadSHA, "--", filepath.ToSlash(rel))
		if e != nil {
			return nil, true, e
		}
		for _, record := range strings.Split(string(out), "\x00") {
			if record == "" {
				continue
			}
			tab := strings.IndexByte(record, '\t')
			if tab < 0 {
				continue
			}
			var modeText, kind, oid string
			if _, e := fmt.Sscanf(record[:tab], "%s %s %s", &modeText, &kind, &oid); e != nil || kind != "blob" || (modeText != "100644" && modeText != "100755") {
				continue
			}
			path := record[tab+1:]
			if strings.HasPrefix(path, prefix) {
				entries = append(entries, entry{path, oid})
			}
		}
	default:
		// Worktree mode has no immutable schema snapshot; use local sources.
		return nil, false, nil
	}
	var sources []objectfile.SchemaSource
	for _, e := range entries {
		if !strings.EqualFold(filepath.Ext(e.path), ".txt") {
			continue
		}
		objType, id, _, ok := naming.ParseFilename(filepath.Base(e.path))
		if !ok || id <= 0 {
			continue
		}
		oid := e.oid
		sources = append(sources, objectfile.SchemaSource{
			ObjectType: objType, ID: id, Path: e.path,
			Read: func() ([]byte, error) { return runGit(root, "cat-file", "blob", oid) },
		})
	}
	return sources, true, nil
}
