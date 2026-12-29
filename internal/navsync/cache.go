package navsync

import (
	"strings"
	"sync"

	"prereviewcal/internal/finsql"
	"prereviewcal/internal/linediff"
)

const defaultExportCacheEntries = 512

type exportCacheKey struct {
	dbKey      string
	key        finsql.ObjectKey
	rowVersion string
}

// ExportCache is a bounded, thread-safe in-memory cache of exported NAV
// objects keyed by database identity, object key and SQL RowVersion. A new
// RowVersion for an object is a cache miss, so stale exports are never reused.
type ExportCache struct {
	mu      sync.Mutex
	max     int
	entries map[exportCacheKey]string
	order   []exportCacheKey
}

// NewExportCache creates a cache holding at most maxEntries entries. Values
// <= 0 select the default capacity.
func NewExportCache(maxEntries int) *ExportCache {
	if maxEntries <= 0 {
		maxEntries = defaultExportCacheEntries
	}
	return &ExportCache{
		max:     maxEntries,
		entries: make(map[exportCacheKey]string, maxEntries),
	}
}

// Get returns the cached export for key at rowVersion. An empty rowVersion is
// never cached and always misses.
func (c *ExportCache) Get(dbKey string, key finsql.ObjectKey, rowVersion string) (string, bool) {
	if c == nil || rowVersion == "" {
		return "", false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	text, ok := c.entries[exportCacheKey{dbKey: dbKey, key: key, rowVersion: rowVersion}]
	return text, ok
}

// Put stores the exported text for key at rowVersion, evicting the oldest
// entry when the cache is full. An empty rowVersion is ignored.
func (c *ExportCache) Put(dbKey string, key finsql.ObjectKey, rowVersion, text string) {
	if c == nil || rowVersion == "" {
		return
	}
	entryKey := exportCacheKey{dbKey: dbKey, key: key, rowVersion: rowVersion}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = make(map[exportCacheKey]string)
	}
	if _, exists := c.entries[entryKey]; exists {
		c.entries[entryKey] = text
		return
	}
	limit := c.max
	if limit <= 0 {
		limit = defaultExportCacheEntries
	}
	for len(c.entries) >= limit && len(c.order) > 0 {
		oldest := c.order[0]
		c.order = c.order[1:]
		delete(c.entries, oldest)
	}
	c.entries[entryKey] = text
	c.order = append(c.order, entryKey)
}

// CountChangedLines returns the number of changed lines between a and b. Line
// endings are normalized so CRLF/LF differences do not count. Each contiguous
// change hunk contributes max(deleted, added) lines.
func CountChangedLines(a, b string) int {
	if a == b {
		return 0
	}
	normA := normalizeLineEndings(a)
	normB := normalizeLineEndings(b)
	if normA == normB {
		return 0
	}
	edits := linediff.Diff(strings.Split(normA, "\n"), strings.Split(normB, "\n"))
	total := 0
	deleted, added := 0, 0
	flush := func() {
		if deleted > added {
			total += deleted
		} else {
			total += added
		}
		deleted, added = 0, 0
	}
	for _, e := range edits {
		switch e.Kind {
		case '-':
			deleted++
		case '+':
			added++
		default:
			if deleted > 0 || added > 0 {
				flush()
			}
		}
	}
	if deleted > 0 || added > 0 {
		flush()
	}
	return total
}

func normalizeLineEndings(s string) string {
	if !strings.ContainsRune(s, '\r') {
		return s
	}
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.ReplaceAll(s, "\r", "\n")
}
