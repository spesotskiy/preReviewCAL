package gitdiff

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"prereviewcal/internal/config"
	"prereviewcal/internal/objectfile"
)

// SymbolsDirSources returns schema sources pinned to the staged index or
// commit-range head when dir is inside the repository. A nil result means the
// directory is external and should be read from disk as an explicit fallback.
func SymbolsDirSources(root, dir string, mode Mode, snapshot Snapshot, naming config.FileNamingConfig) ([]objectfile.SchemaSource, bool, error) {
	return symbolsDirSources(root, dir, mode, snapshot, naming, nil)
}

// SymbolsDirSourcesWithReader uses a caller-owned persistent cat-file reader.
func SymbolsDirSourcesWithReader(root, dir string, mode Mode, snapshot Snapshot, naming config.FileNamingConfig, reader *BlobReader) ([]objectfile.SchemaSource, bool, error) {
	return symbolsDirSources(root, dir, mode, snapshot, naming, reader)
}

func symbolsDirSources(root, dir string, mode Mode, snapshot Snapshot, naming config.FileNamingConfig, reader *BlobReader) ([]objectfile.SchemaSource, bool, error) {
	if dir == "" {
		return nil, false, nil
	}
	absRoot, err := canonicalPath(root)
	if err != nil {
		return nil, false, err
	}
	absDir, err := canonicalPath(dir)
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

	var out []byte
	switch mode {
	case ModeStaged:
		out, err = runGit(root, "--literal-pathspecs", "ls-files", "--stage", "-z", "--", filepath.ToSlash(rel))
	case ModeCommitRange:
		if snapshot.HeadSHA == "" {
			return nil, true, fmt.Errorf("commit-range head snapshot is unavailable")
		}
		out, err = runGit(root, "ls-tree", "-r", "-z", snapshot.HeadSHA, "--", filepath.ToSlash(rel))
	default:
		// Worktree mode has no immutable schema snapshot; use local sources.
		return nil, false, nil
	}
	if err != nil {
		return nil, true, err
	}

	var sources []objectfile.SchemaSource
	hasEntries := false
	for _, record := range strings.Split(string(out), "\x00") {
		meta, path, ok := strings.Cut(record, "\t")
		if !ok || !strings.HasPrefix(path, prefix) {
			continue
		}
		hasEntries = true
		fields := strings.Fields(meta)
		if len(fields) != 3 || (fields[0] != "100644" && fields[0] != "100755") {
			continue
		}
		oid := fields[2]
		if mode == ModeStaged {
			if fields[2] != "0" {
				continue
			}
			oid = fields[1]
		} else if fields[1] != "blob" {
			continue
		}
		if !naming.IsObjectFile(path) {
			continue
		}
		readBlob := func() ([]byte, error) {
			if reader != nil {
				return reader.Read(oid)
			}
			return runGit(root, "cat-file", "blob", oid)
		}
		objType, id, name, ok := naming.ParseFilename(filepath.Base(path))
		var preloaded []byte
		if !ok || id <= 0 {
			// The object header identifies the object even when the filename
			// does not match the configured template.
			data, readErr := readBlob()
			if readErr != nil {
				return nil, true, fmt.Errorf("read schema %s: %w", path, readErr)
			}
			objType, id, name, ok = objectfile.ParseHeader(data)
			if !ok || objType == "" || id <= 0 {
				continue
			}
			preloaded = data
		}
		read := func() ([]byte, error) {
			if preloaded != nil {
				return preloaded, nil
			}
			return readBlob()
		}
		sources = append(sources, objectfile.SchemaSource{
			ObjectType: objType, ID: id, Name: name, Path: path,
			Read: read,
		})
	}
	if !hasEntries {
		if info, err := os.Stat(absDir); err != nil || !info.IsDir() {
			return nil, true, fmt.Errorf("--symbols-dir %q is not a directory in the Git snapshot or worktree", dir)
		}
	}
	return sources, true, nil
}
