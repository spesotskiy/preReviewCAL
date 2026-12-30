package testscenarios

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"ripside/internal/config"
)

type cacheEntry struct {
	modTime time.Time
	size    int64
	file    *CodeunitFile // nil when the file is not a test codeunit
}

// Index caches parsed test codeunits discovered under a root directory.
// It is safe for concurrent use.
type Index struct {
	mu       sync.RWMutex
	reg      *Registry
	naming   config.FileNamingConfig
	entries  map[string]*cacheEntry
	overlays map[string]*CodeunitFile // presence with nil value hides a non-test/disk file
}

// NewIndex creates an empty index using reg (or DefaultRegistry when nil) and
// naming (or the default file naming config when its template is empty).
func NewIndex(reg *Registry, naming config.FileNamingConfig) *Index {
	if reg == nil {
		reg = DefaultRegistry()
	}
	if strings.TrimSpace(naming.Template) == "" {
		naming = config.Default().FileNaming
	}
	return &Index{
		reg:      reg,
		naming:   naming,
		entries:  make(map[string]*cacheEntry),
		overlays: make(map[string]*CodeunitFile),
	}
}

func pathKey(p string) string {
	if p == "" {
		return ""
	}
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	p = filepath.Clean(p)
	if runtime.GOOS == "windows" {
		p = strings.ToLower(p)
	}
	return p
}

func isSkippedDir(name string) bool {
	if name == "node_modules" || strings.EqualFold(name, "node_modules") {
		return true
	}
	return len(name) > 1 && name[0] == '.' && name != ".."
}

type parsedResult struct {
	file *CodeunitFile
}

// ScanDir walks root recursively and refreshes the cache of test codeunits.
// Unchanged files are reused without reading or parsing them again.
func (idx *Index) ScanDir(ctx context.Context, root string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	rootAbs := root
	if abs, err := filepath.Abs(root); err == nil {
		rootAbs = abs
	}

	type metaFile struct {
		key     string
		path    string
		modTime time.Time
		size    int64
	}
	var files []metaFile
	seen := make(map[string]bool)
	walkRoot := filepath.Clean(root)
	absWalkRoot := filepath.Clean(rootAbs)
	err := filepath.WalkDir(rootAbs, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if cerr := ctx.Err(); cerr != nil {
			return cerr
		}
		if d.IsDir() {
			cleanPath := filepath.Clean(path)
			if cleanPath != absWalkRoot && cleanPath != walkRoot && isSkippedDir(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if !idx.naming.IsObjectFile(path) {
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil || info == nil || info.IsDir() {
			return nil
		}
		key := pathKey(path)
		if key == "" || seen[key] {
			return nil
		}
		seen[key] = true
		files = append(files, metaFile{
			key:     key,
			path:    path,
			modTime: info.ModTime(),
			size:    info.Size(),
		})
		return nil
	})
	if err != nil {
		return err
	}
	if cerr := ctx.Err(); cerr != nil {
		return cerr
	}

	idx.mu.RLock()
	oldEntries := idx.entries
	idx.mu.RUnlock()

	newEntries := make(map[string]*cacheEntry, len(files))
	var tasks []metaFile
	for _, f := range files {
		if old, ok := oldEntries[f.key]; ok && old != nil &&
			old.modTime.Equal(f.modTime) && old.size == f.size {
			newEntries[f.key] = old
			continue
		}
		tasks = append(tasks, f)
	}

	if len(tasks) > 0 {
		workers := runtime.GOMAXPROCS(0)
		if workers < 1 {
			workers = 1
		}
		if workers > len(tasks) {
			workers = len(tasks)
		}
		results := make([]parsedResult, len(tasks))
		var next int64
		var wg sync.WaitGroup
		for w := 0; w < workers; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for {
					if ctx.Err() != nil {
						return
					}
					i := int(atomic.AddInt64(&next, 1)) - 1
					if i >= len(tasks) {
						return
					}
					task := tasks[i]
					raw, rerr := os.ReadFile(task.path)
					if rerr != nil {
						if ctx.Err() != nil {
							return
						}
						results[i] = parsedResult{}
						continue
					}
					cf, ok, perr := ParseFile(idx.reg, rootAbs, task.path, raw)
					if ctx.Err() != nil {
						return
					}
					if perr != nil || !ok {
						results[i] = parsedResult{}
						continue
					}
					results[i] = parsedResult{file: cf}
				}
			}()
		}
		wg.Wait()
		if cerr := ctx.Err(); cerr != nil {
			return cerr
		}
		for i, task := range tasks {
			newEntries[task.key] = &cacheEntry{
				modTime: task.modTime,
				size:    task.size,
				file:    results[i].file,
			}
		}
	}

	idx.mu.Lock()
	idx.entries = newEntries
	idx.mu.Unlock()
	return nil
}

// SetOverlay parses raw as the current content of absPath and makes it take
// precedence over the cached on-disk state until ClearOverlay is called.
func (idx *Index) SetOverlay(root, absPath string, raw []byte) error {
	cf, ok, err := ParseFile(idx.reg, root, absPath, raw)
	if err != nil {
		return err
	}
	key := pathKey(absPath)
	idx.mu.Lock()
	defer idx.mu.Unlock()
	if !ok {
		idx.overlays[key] = nil
		return nil
	}
	idx.overlays[key] = cf
	return nil
}

// ClearOverlay removes the in-memory overlay for absPath.
func (idx *Index) ClearOverlay(absPath string) {
	key := pathKey(absPath)
	idx.mu.Lock()
	delete(idx.overlays, key)
	idx.mu.Unlock()
}

func (idx *Index) visibleFilesLocked() []*CodeunitFile {
	out := make([]*CodeunitFile, 0, len(idx.entries)+len(idx.overlays))
	for key, entry := range idx.entries {
		if overlay, ok := idx.overlays[key]; ok {
			if overlay != nil {
				out = append(out, overlay)
			}
			continue
		}
		if entry != nil && entry.file != nil {
			out = append(out, entry.file)
		}
	}
	for key, overlay := range idx.overlays {
		if _, ok := idx.entries[key]; ok {
			continue
		}
		if overlay != nil {
			out = append(out, overlay)
		}
	}
	return out
}

// Tests returns all currently visible test scenarios in deterministic order.
func (idx *Index) Tests() []TestScenario {
	idx.mu.RLock()
	files := idx.visibleFilesLocked()
	idx.mu.RUnlock()

	var tests []TestScenario
	for _, f := range files {
		tests = append(tests, f.Tests...)
	}
	sortScenarios(tests)
	return tests
}

// Query evaluates q against the currently indexed tests.
func (idx *Index) Query(q Query) (QueryResult, error) {
	idx.mu.RLock()
	files := idx.visibleFilesLocked()
	idx.mu.RUnlock()

	var tests []TestScenario
	for _, f := range files {
		tests = append(tests, f.Tests...)
	}
	return Evaluate(tests, idx.reg.Formats(), q)
}
