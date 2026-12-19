package lsp

import (
	"strings"

	"prereviewcal/internal/objectfile"
	"prereviewcal/internal/semantic"
	"prereviewcal/internal/syntax"
	"prereviewcal/internal/workspace"
)

// docSemantic holds the immutable parsed syntax tree, ObjectFile, and semantic
// Model for one open document version + workspace snapshot generation.
// All byte offsets in Raw, Tree, Obj and Model are 0-based UTF-8 byte offsets
// into Raw (with any leading UTF-8 BOM stripped); BOM records the stripped
// prefix length (0 or 3) so OffsetAt / RangeForSpan convert cleanly to and from
// LSP positions on Text.
type docSemantic struct {
	URI       string
	Path      string
	Version   int
	WSVersion uint64
	Encoding  PositionEncoding
	BOM       int
	Text      string
	Raw       string
	Tree      *syntax.Tree
	Obj       *objectfile.ObjectFile
	Model     *semantic.Model
	WS        *workspace.Snapshot
	WSIdx     *objectfile.WorkspaceIndex
	Conv      *Converter
}

// OffsetAt converts an LSP Position in Text to a 0-based byte offset in Raw.
func (d *docSemantic) OffsetAt(pos Position) int {
	if d == nil || d.Conv == nil {
		return 0
	}
	off := d.Conv.PositionToOffset(pos) - d.BOM
	if off < 0 {
		return 0
	}
	if off > len(d.Raw) {
		return len(d.Raw)
	}
	return off
}

// RangeForSpan converts a half-open byte span [start, end) in Raw to an LSP
// Range in Text using the negotiated PositionEncoding.
func (d *docSemantic) RangeForSpan(start, end int) Range {
	if d == nil || d.Conv == nil {
		return Range{}
	}
	if start < 0 {
		start = 0
	}
	if end < start {
		end = start
	}
	if start > len(d.Raw) {
		start = len(d.Raw)
	}
	if end > len(d.Raw) {
		end = len(d.Raw)
	}
	return Range{
		Start: d.Conv.OffsetToPosition(start + d.BOM),
		End:   d.Conv.OffsetToPosition(end + d.BOM),
	}
}

// LocationForSpan builds an LSP Location in the current document for Raw span
// [start, end).
func (d *docSemantic) LocationForSpan(start, end int) Location {
	if d == nil {
		return Location{}
	}
	return Location{
		URI:   d.URI,
		Range: d.RangeForSpan(start, end),
	}
}

// LocationForEntry builds an LSP Location inside a workspace Entry whose
// byte span [start, end) is in BOM-stripped ObjectFile.Raw coordinates.
func (d *docSemantic) LocationForEntry(entry *workspace.Entry, start, end int) Location {
	if entry == nil {
		return Location{}
	}
	uri := entry.URI
	if uri == "" && entry.Path != "" {
		uri = PathToFileURI(entry.Path)
	}
	enc := PositionEncodingUTF16
	if d != nil && d.Encoding != "" {
		enc = d.Encoding
	}
	raw := string(entry.Raw)
	bom := 0
	if strings.HasPrefix(raw, "\xef\xbb\xbf") {
		bom = 3
	}
	conv := NewConverter(raw, enc)
	s := start + bom
	e := end + bom
	if s < 0 {
		s = 0
	}
	if e < s {
		e = s
	}
	if s > len(raw) {
		s = len(raw)
	}
	if e > len(raw) {
		e = len(raw)
	}
	return Location{
		URI: uri,
		Range: Range{
			Start: conv.OffsetToPosition(s),
			End:   conv.OffsetToPosition(e),
		},
	}
}

// semanticForURI returns a cached or freshly bound docSemantic for the open
// document at uri. Returns (nil, false) if the document is not open.
func (s *Server) semanticForURI(uri string) (*docSemantic, bool) {
	snap, ok := s.documents.Get(uri)
	if !ok {
		return nil, false
	}
	enc := s.PositionEncoding()
	var wsSnap *workspace.Snapshot
	var wsVersion uint64
	if st := s.WorkspaceStore(); st != nil {
		wsSnap = st.Snapshot()
		if wsSnap != nil {
			wsVersion = wsSnap.Version()
		}
	}
	key := CanonicalURI(snap.URI)

	s.semMu.Lock()
	cached := s.semCache[key]
	s.semMu.Unlock()
	if cached != nil &&
		cached.Version == snap.Version &&
		cached.Text == snap.Text &&
		cached.WSVersion == wsVersion &&
		cached.Encoding == enc {
		return cached, true
	}

	bom := 0
	raw := snap.Text
	if strings.HasPrefix(raw, "\xef\xbb\xbf") {
		bom = 3
		raw = raw[3:]
	}
	head, _ := objectfile.SplitRawLayoutTail([]byte(raw))
	tree := syntax.Parse(head)
	obj, _ := objectfile.Parse(head)
	var wsIdx *objectfile.WorkspaceIndex
	if wsSnap != nil {
		wsIdx = wsSnap.WorkspaceIndex()
	}
	var model *semantic.Model
	if obj != nil {
		model = semantic.BindTree(tree, obj, wsIdx)
		// Pre-warm lazy element IDs while doc is still unshared so concurrent
		// LSP requests can read doc.Obj safely without data races.
		_ = obj.AllElementIDs()
	}

	doc := &docSemantic{
		URI:       snap.URI,
		Path:      snap.Path,
		Version:   snap.Version,
		WSVersion: wsVersion,
		Encoding:  enc,
		BOM:       bom,
		Text:      snap.Text,
		Raw:       raw,
		Tree:      tree,
		Obj:       obj,
		Model:     model,
		WS:        wsSnap,
		WSIdx:     wsIdx,
		Conv:      snap.Converter(enc),
	}

	s.semMu.Lock()
	if s.semCache == nil {
		s.semCache = make(map[string]*docSemantic)
	}
	s.semCache[key] = doc
	s.semMu.Unlock()
	return doc, true
}

func (s *Server) dropSemanticCache(key string) {
	s.semMu.Lock()
	delete(s.semCache, key)
	s.semMu.Unlock()
}
