package lsp

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"prereviewcal/internal/objectfile"
	"prereviewcal/internal/rules"
	"prereviewcal/internal/workspace"
)

// parsedDoc is the layer-1 parse result for one document version or text.
// It is immutable after construction. Parsing it never runs semantic.Bind and
// never fills semCache, so lightweight handlers such as onTypeFormatting can
// reuse the same parsed *objectfile.ObjectFile as navigation and hover.
type parsedDoc struct {
	URI      string
	Version  int
	Text     string
	BOM      int
	Raw      string
	Head     []byte
	Obj      *objectfile.ObjectFile
	ParseErr error
}

// tier2DocEntry holds the Tier-2 workspace-scoped incremental analysis state
// for one URI. It owns a separate rules.AnalyzeCache that is never shared with
// Tier-1: Tier-1 always runs with ws == nil, while Tier-2 runs with a workspace
// index and must be invalidated whenever the workspace snapshot changes.
type tier2DocEntry struct {
	mu sync.Mutex

	rules *rules.AnalyzeCache

	wsSnap        *workspace.Snapshot
	wsVersion     uint64
	schemaVersion uint64
}

// docCache is the single per-Server document cache. It groups the parsed
// document layer, semantic bind layer, Tier-1 and Tier-2 incremental analysis
// entries, and the latest diagnostics state. All maps belong to one Server;
// there are no package-global document caches.
//
// Lock ordering:
//   - analysisMu -> scheduler.mu -> documents.mu (existing invariant)
//   - docMu is a leaf lock: never call documents.Get, analysisMu.Lock,
//     objectfile.Parse, semantic.Bind or rules.ProcessWithOptions while it is
//     held. It is also never acquired while semMu is held.
//   - incDocEntry.mu and tier2DocEntry.mu serialize analysis for one document
//     and are never held while acquiring analysisMu.
type docCache struct {
	// analysisMu guards analysis, the latest Tier-1/Tier-2 diagnostics state
	// used by the scheduler and code actions.
	analysisMu sync.Mutex
	analysis   map[string]*analysisState

	// semMu guards semCache, the layer-2 semantic bind cache.
	semMu    sync.Mutex
	semCache map[string]*docSemantic

	// docMu guards parsed, inc, tier2 and epoch.
	docMu  sync.Mutex
	parsed map[string]*parsedDoc
	inc    map[string]*incDocEntry
	tier2  map[string]*tier2DocEntry
	epoch  atomic.Uint64

	parseHookMu sync.Mutex
	parseHook   func(uri string)

	// parseCount counts real objectfile.Parse calls made by docCache.
	parseCount atomic.Int64
}

func newDocCache() *docCache {
	return &docCache{
		analysis: make(map[string]*analysisState),
		semCache: make(map[string]*docSemantic),
		parsed:   make(map[string]*parsedDoc),
		inc:      make(map[string]*incDocEntry),
		tier2:    make(map[string]*tier2DocEntry),
	}
}

// parseDocText is the single objectfile.Parse call site in internal/lsp
// production code. It strips a UTF-8 BOM and the report layout tail before
// parsing, matching the offsets used by docSemantic.
func parseDocText(uri string, version int, text string) *parsedDoc {
	bom := 0
	raw := text
	if strings.HasPrefix(raw, "\xef\xbb\xbf") {
		bom = 3
		raw = raw[3:]
	}
	head, _ := objectfile.SplitRawLayoutTail([]byte(raw))
	obj, err := objectfile.Parse(head)
	return &parsedDoc{
		URI:      uri,
		Version:  version,
		Text:     text,
		BOM:      bom,
		Raw:      raw,
		Head:     head,
		Obj:      obj,
		ParseErr: err,
	}
}

// parseDocumentText parses text through the single docCache parse path and
// records the parse in the per-Server counter, optional test hook and debug log.
func (s *Server) parseDocumentText(uri string, version int, text string) *parsedDoc {
	start := time.Now()
	doc := parseDocText(uri, version, text)
	if s == nil || s.docCache == nil {
		return doc
	}
	n := s.docCache.parseCount.Add(1)
	s.docCache.parseHookMu.Lock()
	hook := s.docCache.parseHook
	s.docCache.parseHookMu.Unlock()
	if hook != nil {
		hook(CanonicalURI(uri))
	}
	if s.log != nil && s.log.Enabled(context.Background(), slog.LevelDebug) {
		s.log.Debug("lsp document parsed",
			"uri", uri,
			"version", version,
			"bytes", len(doc.Head),
			"bom", doc.BOM,
			"parseCount", n,
			"duration", time.Since(start),
			"err", doc.ParseErr,
		)
	}
	return doc
}

// SetParseHook installs an optional callback invoked after each real parse in
// docCache. It is intended for deterministic cache-reuse tests.
func (s *Server) SetParseHook(fn func(uri string)) {
	if s == nil || s.docCache == nil {
		return
	}
	s.docCache.parseHookMu.Lock()
	s.docCache.parseHook = fn
	s.docCache.parseHookMu.Unlock()
}

// ParseCount returns the number of real objectfile.Parse calls performed by
// docCache on s.
func (s *Server) ParseCount() int64 {
	if s == nil || s.docCache == nil {
		return 0
	}
	return s.docCache.parseCount.Load()
}

func (s *Server) cachedParsedDoc(key string, version int, text string) *parsedDoc {
	if s == nil || s.docCache == nil {
		return nil
	}
	s.docCache.docMu.Lock()
	defer s.docCache.docMu.Unlock()
	if p := s.docCache.parsed[key]; p != nil && p.Version == version && p.Text == text {
		return p
	}
	return nil
}

// parsedDocForSnapshot returns the cached parsed document for snap, parsing
// once per (version, text). It never runs semantic.Bind.
func (s *Server) parsedDocForSnapshot(snap DocumentSnapshot) (*parsedDoc, bool) {
	if s == nil || s.docCache == nil {
		return nil, false
	}
	key := CanonicalURI(snap.URI)
	if p := s.cachedParsedDoc(key, snap.Version, snap.Text); p != nil {
		return p, true
	}
	epoch := s.docCache.epoch.Load()
	doc := s.parseDocumentText(snap.URI, snap.Version, snap.Text)
	s.docCache.docMu.Lock()
	if s.docCache.parsed == nil {
		s.docCache.parsed = make(map[string]*parsedDoc)
	}
	if s.docCache.epoch.Load() == epoch {
		if existing := s.docCache.parsed[key]; existing != nil && existing.Version == doc.Version && existing.Text == doc.Text {
			doc = existing
		} else {
			s.docCache.parsed[key] = doc
		}
	}
	s.docCache.docMu.Unlock()
	return doc, true
}

// parsedDocForURI returns the cached parsed document for the open document at
// uri. Returns (nil, false) when the document is not open.
func (s *Server) parsedDocForURI(uri string) (*parsedDoc, bool) {
	if s == nil || s.documents == nil || s.docCache == nil {
		return nil, false
	}
	snap, ok := s.documents.Get(uri)
	if !ok {
		return nil, false
	}
	return s.parsedDocForSnapshot(snap)
}

// parsedDocForEntry resolves a workspace entry parse. Open overlay entries with
// matching text reuse the layer-1 parsedDoc of the open document; disk entries
// parse through the same single parse path without retaining a per-entry cache.
func (s *Server) parsedDocForEntry(e *workspace.Entry) (*parsedDoc, bool) {
	if e == nil || len(e.Raw) == 0 {
		return nil, false
	}
	text := string(e.Raw)
	if e.URI != "" && s != nil && s.docCache != nil {
		if doc, ok := s.parsedDocForURI(e.URI); ok && doc != nil && doc.Text == text {
			return doc, true
		}
	}
	if s == nil || s.docCache == nil {
		return parsedDocForRaw(e.URI, text)
	}
	return s.parseDocumentText(e.URI, 0, text), true
}

// parsedDocForRaw parses raw workspace text without a Server cache, used by
// pure helpers and tests that have no Server context.
func parsedDocForRaw(uri string, text string) (*parsedDoc, bool) {
	if text == "" {
		return nil, false
	}
	return parseDocText(uri, 0, text), true
}

// parsedEntryForDoc uses the owning Server when the docSemantic came from one,
// falling back to the standalone parse path for synthetic test documents.
func parsedEntryForDoc(doc *docSemantic, e *workspace.Entry) (*parsedDoc, bool) {
	if doc != nil && doc.srv != nil {
		return doc.srv.parsedDocForEntry(e)
	}
	if e == nil || len(e.Raw) == 0 {
		return nil, false
	}
	return parsedDocForRaw(e.URI, string(e.Raw))
}

// incCacheFor returns (creating if needed) the Tier-1 incremental cache entry
// for one canonical URI on s.
func incCacheFor(s *Server, key string) *incDocEntry {
	if s == nil {
		return &incDocEntry{rules: rules.NewAnalyzeCache()}
	}
	return s.incCacheFor(key)
}

func (s *Server) incCacheFor(key string) *incDocEntry {
	s.docCache.docMu.Lock()
	defer s.docCache.docMu.Unlock()
	if s.docCache.inc == nil {
		s.docCache.inc = make(map[string]*incDocEntry)
	}
	e := s.docCache.inc[key]
	if e == nil {
		e = &incDocEntry{rules: rules.NewAnalyzeCache()}
		s.docCache.inc[key] = e
	}
	return e
}

// tier2CacheFor returns (creating if needed) the Tier-2 incremental cache entry
// for one canonical URI on s.
func (s *Server) tier2CacheFor(key string) *tier2DocEntry {
	s.docCache.docMu.Lock()
	defer s.docCache.docMu.Unlock()
	if s.docCache.tier2 == nil {
		s.docCache.tier2 = make(map[string]*tier2DocEntry)
	}
	e := s.docCache.tier2[key]
	if e == nil {
		e = &tier2DocEntry{rules: rules.NewAnalyzeCache()}
		s.docCache.tier2[key] = e
	}
	return e
}

// dropIncrementalCache evicts the per-document incremental analysis entries
// (Tier-1 and Tier-2) for key.
func (s *Server) dropIncrementalCache(key string) {
	if s == nil || s.docCache == nil {
		return
	}
	s.docCache.docMu.Lock()
	delete(s.docCache.inc, key)
	delete(s.docCache.tier2, key)
	s.docCache.docMu.Unlock()
}

// dropDocCacheForURI evicts every cached layer for key: parsed document,
// semantic doc, Tier-1/Tier-2 incremental analysis and diagnostics state.
func (s *Server) dropDocCacheForURI(key string) {
	if s == nil || s.docCache == nil {
		return
	}
	s.docCache.docMu.Lock()
	delete(s.docCache.parsed, key)
	delete(s.docCache.inc, key)
	delete(s.docCache.tier2, key)
	s.docCache.epoch.Add(1)
	s.docCache.docMu.Unlock()
	s.dropSemanticCache(key)
	s.analysisMu.Lock()
	delete(s.analysis, key)
	s.analysisMu.Unlock()
}

// clearIncrementalCaches drops all cached document state owned by s when Serve
// exits or a test tears a server down, preventing map retention if a client
// disconnects without didClose.
func (s *Server) clearIncrementalCaches() {
	if s == nil || s.docCache == nil {
		return
	}
	s.docCache.docMu.Lock()
	s.docCache.parsed = make(map[string]*parsedDoc)
	s.docCache.inc = make(map[string]*incDocEntry)
	s.docCache.tier2 = make(map[string]*tier2DocEntry)
	s.docCache.epoch.Add(1)
	s.docCache.docMu.Unlock()

	s.semMu.Lock()
	s.docCache.semCache = make(map[string]*docSemantic)
	s.semMu.Unlock()

	s.analysisMu.Lock()
	s.docCache.analysis = make(map[string]*analysisState)
	s.analysisMu.Unlock()
}
