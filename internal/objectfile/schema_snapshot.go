package objectfile

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"sync"

	"prereviewcal/internal/config"
)

type sourceLoad struct {
	once   sync.Once
	schema *TableSchema
}

// SchemaSource identifies an immutable object-file source by parsed object type
// and ID. Read is invoked at most once per source key by a prepared workspace.
// It may read a local path or a pinned Git blob; callers must keep its content
// immutable for the lifetime of the workspace.
type SchemaSource struct {
	ObjectType string
	ID         int
	Name       string // optional object name parsed from the header
	Path       string // optional descriptive path, also used by ListObjects
	Read       func() ([]byte, error)
	duplicate  bool // multiple disk paths with this key
}

// PrepareWorkspaceIndex creates a read-only schema inventory for parallel rule
// processing. overlayInputs are the selected analyzed bytes, parsed and keyed by
// their OBJECT header (never by filename). The first overlay for a key wins.
// Sources are ordered fallbacks; the first source for a duplicate key wins.
// Place preferred Git-blob sources before SymbolsDirSources to choose a Git
// snapshot over the local external symbols directory.
//
// Example:
//
//	ws, err := objectfile.PrepareWorkspaceIndex(naming, analyzedBytes,
//	    append(gitBlobSources, objectfile.SymbolsDirSources(symbolsDir, naming)...))
func PrepareWorkspaceIndex(naming config.FileNamingConfig, overlayInputs [][]byte, sources []SchemaSource) (*WorkspaceIndex, error) {
	idx := NewWorkspaceIndex("", naming)
	idx.frozen = true
	for n, input := range overlayInputs {
		head, _ := SplitRawLayoutTail(input)
		obj, err := Parse(head)
		if err != nil {
			return nil, fmt.Errorf("schema overlay %d: %w", n, err)
		}
		key := schemaKey{indexType(obj.ObjectType), obj.ObjectID}
		if key.id <= 0 {
			return nil, fmt.Errorf("schema overlay %d has invalid object ID %d", n, obj.ObjectID)
		}
		if idx.loaded[key] {
			idx.ambiguous[key] = true
			continue
		}
		idx.byKey[key] = SchemaFromObject(obj)
		idx.byPath[key] = ""
		idx.loaded[key] = true
	}
	for _, source := range sources {
		if source.ID <= 0 || source.ObjectType == "" || source.Read == nil {
			continue
		}
		key := schemaKey{indexType(source.ObjectType), source.ID}
		if idx.loaded[key] {
			continue
		}
		if _, exists := idx.sources[key]; exists {
			idx.ambiguous[key] = true
			continue
		}
		if source.duplicate {
			idx.ambiguous[key] = true
		}
		idx.sources[key] = source
		idx.sourceLoads[key] = &sourceLoad{}
		idx.byPath[key] = source.Path
		if source.Name != "" {
			idx.headerNames[key] = source.Name
		}
	}
	return idx, nil
}

func schemaFromSource(data []byte, want schemaKey) *TableSchema {
	head, _ := SplitRawLayoutTail(data)
	obj, err := Parse(head)
	if err != nil || (schemaKey{indexType(obj.ObjectType), obj.ObjectID}) != want {
		return nil
	}
	return SchemaFromObject(obj)
}

// SymbolsDirSources returns deterministic lazy sources for object files in a
// symbols directory. Candidate files are filtered by the effective template
// extension; objects are keyed by the configured filename template or, for
// nonstandard names, by their OBJECT header. Files sharing an object key are
// ordered by slash-normalized relative path; the lexicographically first file
// is kept.
func SymbolsDirSources(dir string, naming config.FileNamingConfig) []SchemaSource {
	if dir == "" {
		return nil
	}
	var paths []string
	_ = filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if d != nil && d.IsDir() && path != dir && isHiddenDirName(d.Name()) {
			return filepath.SkipDir
		}
		if err != nil || !d.Type().IsRegular() {
			return nil
		}
		if naming.IsObjectFile(d.Name()) {
			paths = append(paths, path)
		}
		return nil
	})
	sort.Slice(paths, func(i, j int) bool {
		ri, _ := filepath.Rel(dir, paths[i])
		rj, _ := filepath.Rel(dir, paths[j])
		return filepath.ToSlash(ri) < filepath.ToSlash(rj)
	})
	var sources []SchemaSource
	seen := make(map[schemaKey]int)
	for _, path := range paths {
		objType, id, name, ok := naming.ParseFilename(filepath.Base(path))
		if !ok || objType == "" || id <= 0 {
			var err error
			objType, id, name, ok, err = ReadHeader(path)
			if err != nil {
				continue
			}
		}
		if !ok || objType == "" || id <= 0 {
			continue
		}
		key := schemaKey{indexType(objType), id}
		if prior, ok := seen[key]; ok {
			sources[prior].duplicate = true
			continue
		}
		seen[key] = len(sources)
		sourcePath := path
		sources = append(sources, SchemaSource{
			ObjectType: objType,
			ID:         id,
			Name:       name,
			Path:       sourcePath,
			Read:       func() ([]byte, error) { return os.ReadFile(sourcePath) },
		})
	}
	return sources
}

// isHiddenDirName reports whether a directory name marks a hidden or tooling
// directory (.git, .cline, .vscode, ...). "." and ".." are not hidden.
func isHiddenDirName(name string) bool {
	return len(name) > 1 && name[0] == '.' && name != ".."
}

// ReadHeader reads only the first line, even for reports with large layouts.
func ReadHeader(path string) (objectType string, id int, name string, ok bool, err error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, "", false, err
	}
	defer f.Close()
	line, partial, err := bufio.NewReader(f).ReadLine()
	if err != nil && err != io.EOF {
		return "", 0, "", false, err
	}
	if partial {
		return "", 0, "", false, nil
	}
	objectType, id, name, ok = ParseHeader(line)
	return objectType, id, name, ok, nil
}
