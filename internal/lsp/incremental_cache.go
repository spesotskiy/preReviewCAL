package lsp

import (
	"strings"
	"sync"

	"prereviewcal/internal/rules"
	"prereviewcal/internal/syntax"
)

// incDocEntry holds the per-document incremental analysis state. The lock
// serializes analysis for one open document; it is never held while acquiring
// the server's analysisMu.
type incDocEntry struct {
	mu sync.Mutex

	rules *rules.AnalyzeCache

	hasPrev        bool
	hadSyntaxDiags bool
}

type incServerEntries struct {
	mu   sync.Mutex
	docs map[string]*incDocEntry
}

var incCaches = struct {
	mu      sync.Mutex
	servers map[*Server]*incServerEntries
}{
	servers: make(map[*Server]*incServerEntries),
}

func incGetServerEntries(s *Server) *incServerEntries {
	incCaches.mu.Lock()
	defer incCaches.mu.Unlock()
	se := incCaches.servers[s]
	if se == nil {
		se = &incServerEntries{docs: make(map[string]*incDocEntry)}
		incCaches.servers[s] = se
	}
	return se
}

// incCacheFor returns (creating if needed) the incremental cache entry for one
// canonical URI on s.
func incCacheFor(s *Server, key string) *incDocEntry {
	se := incGetServerEntries(s)
	se.mu.Lock()
	defer se.mu.Unlock()
	e := se.docs[key]
	if e == nil {
		e = &incDocEntry{rules: rules.NewAnalyzeCache()}
		se.docs[key] = e
	}
	return e
}

// dropIncrementalCache evicts the per-document incremental state for key. When
// the last open URI for a server is closed, the server's cache map entry is
// removed as well.
func (s *Server) dropIncrementalCache(key string) {
	if s == nil {
		return
	}
	incCaches.mu.Lock()
	se := incCaches.servers[s]
	incCaches.mu.Unlock()
	if se == nil {
		return
	}
	se.mu.Lock()
	delete(se.docs, key)
	empty := len(se.docs) == 0
	se.mu.Unlock()
	if !empty {
		return
	}
	incCaches.mu.Lock()
	if incCaches.servers[s] == se {
		se.mu.Lock()
		if len(se.docs) == 0 {
			delete(incCaches.servers, s)
		}
		se.mu.Unlock()
	}
	incCaches.mu.Unlock()
}

// clearIncrementalCaches drops all cached incremental entries owned by s when
// Serve exits, preventing map retention if a client disconnects without didClose.
func (s *Server) clearIncrementalCaches() {
	if s == nil {
		return
	}
	incCaches.mu.Lock()
	delete(incCaches.servers, s)
	incCaches.mu.Unlock()
}

// incSyntaxDiagnostics returns the syntax diagnostics for snap. When the rules
// cache took the single-procedure fast path, the previous document had no
// syntax errors, and a tiny parse of only the edited procedure is clean, the
// full 388 KB CST parse is skipped. Any doubt falls back to the full parser so
// syntax diagnostics stay byte-for-byte identical.
func incSyntaxDiagnostics(entry *incDocEntry, snap DocumentSnapshot, enc PositionEncoding, info rules.FastPathInfo) []LSPDiagnostic {
	if entry != nil && entry.hasPrev && !entry.hadSyntaxDiags &&
		info.Used && info.SingleChangedProcedure && info.ChangedProcedureRaw != "" &&
		incSmallProcedureSyntaxClean(info.ChangedProcedureRaw) {
		entry.hadSyntaxDiags = false
		return []LSPDiagnostic{}
	}
	diags := syntaxDiagnosticsForSnapshot(snap, enc)
	if entry != nil {
		entry.hasPrev = true
		entry.hadSyntaxDiags = len(diags) > 0
	}
	return diags
}

func incSmallProcedureSyntaxClean(procRaw string) bool {
	var b strings.Builder
	b.Grow(len(procRaw) + 96)
	b.WriteString("OBJECT Codeunit 50100 Syntax Probe\r\n{\r\n  CODE\r\n  {\r\n")
	b.WriteString(procRaw)
	if !strings.HasSuffix(procRaw, "\n") {
		b.WriteString("\r\n")
	}
	b.WriteString("    BEGIN\r\n    END.\r\n  }\r\n}\r\n")
	tree := syntax.Parse([]byte(b.String()))
	return tree != nil && len(tree.Diagnostics) == 0
}
