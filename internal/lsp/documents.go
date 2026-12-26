package lsp

import (
	"fmt"
	"sort"
	"strings"
	"sync"

	"prereviewcal/internal/textpos"
)

// DocumentSnapshot is an immutable view of one open document.
type DocumentSnapshot struct {
	URI        string
	Path       string
	LanguageID string
	Version    int
	Text       string
	// savedText is the editor buffer at didOpen or the last didSave.
	// Capture it with Text: a save can advance it without changing Version.
	savedText string
	// Index is the cached line index for Text. It is safe for concurrent use.
	Index *textpos.LineIndex
}

// The NAV parser recovers sections even from truncated objects. Without
// the closing brace, a restored tail could look like all-new procedures.
func (d DocumentSnapshot) hasComparableChanges() bool {
	return d.Text != d.savedText &&
		strings.HasSuffix(strings.TrimSpace(d.savedText), "}") &&
		strings.HasSuffix(strings.TrimSpace(d.Text), "}")
}

func (d DocumentSnapshot) sameRevision(other DocumentSnapshot) bool {
	return d.Version == other.Version && d.Text == other.Text && d.savedText == other.savedText
}

// LineIndex returns the cached line index for the snapshot text.
func (d DocumentSnapshot) LineIndex() *textpos.LineIndex {
	if d.Index != nil {
		return d.Index
	}
	return textpos.NewLineIndex(d.Text)
}

// Converter returns a position converter for the snapshot in encoding.
func (d DocumentSnapshot) Converter(encoding PositionEncoding) *Converter {
	return newConverterWithIndex(d.LineIndex(), encoding)
}

type storedDocument struct {
	uri        string
	path       string
	languageID string
	version    int
	text       string
	savedText  string
	index      *textpos.LineIndex
}

func (d *storedDocument) snapshot() DocumentSnapshot {
	return DocumentSnapshot{
		URI:        d.uri,
		Path:       d.path,
		LanguageID: d.languageID,
		Version:    d.version,
		Text:       d.text,
		savedText:  d.savedText,
		Index:      d.index,
	}
}

// DocumentStore keeps open documents in memory. All methods are safe for
// concurrent use. Map keys are canonical URIs, so Windows drive-letter case
// and percent-escape variations refer to the same document.
type DocumentStore struct {
	mu   sync.RWMutex
	docs map[string]*storedDocument
}

// NewDocumentStore returns an empty document store.
func NewDocumentStore() *DocumentStore {
	return &DocumentStore{docs: make(map[string]*storedDocument)}
}

func (s *DocumentStore) ensureMapLocked() {
	if s.docs == nil {
		s.docs = make(map[string]*storedDocument)
	}
}

// Open stores a document as opened by didOpen, replacing any previous copy.
func (s *DocumentStore) Open(uri, langID string, version int, text string) DocumentSnapshot {
	key := CanonicalURI(uri)
	docPath := ""
	if p, ok := FileURIToPath(uri); ok {
		docPath = p
	}
	doc := &storedDocument{
		uri:        uri,
		path:       docPath,
		languageID: langID,
		version:    version,
		text:       text,
		savedText:  text,
		index:      textpos.NewLineIndex(text),
	}
	snap := doc.snapshot()
	s.mu.Lock()
	s.ensureMapLocked()
	s.docs[key] = doc
	s.mu.Unlock()
	return snap
}

// Change applies contentChanges sequentially to the open document at uri and
// returns the resulting snapshot. Each change sees the text left by the
// previous change. A change with a nil Range replaces the whole text;
// otherwise Range positions are interpreted in enc (unknown encodings fall
// back to UTF-16). Out-of-range positions are clamped. On error the stored
// document is left unchanged.
func (s *DocumentStore) Change(uri string, version int, changes []TextDocumentContentChangeEvent, enc PositionEncoding) (DocumentSnapshot, error) {
	key := CanonicalURI(uri)
	s.mu.Lock()
	defer s.mu.Unlock()
	doc, ok := s.docs[key]
	if !ok {
		return DocumentSnapshot{}, fmt.Errorf("document not open: %s", uri)
	}
	text := doc.text
	for i, change := range changes {
		if change.Range == nil {
			text = change.Text
			continue
		}
		conv := NewConverter(text, enc)
		start := conv.PositionToOffset(change.Range.Start)
		end := conv.PositionToOffset(change.Range.End)
		if start < 0 {
			start = 0
		}
		if end < 0 {
			end = 0
		}
		if start > len(text) {
			start = len(text)
		}
		if end > len(text) {
			end = len(text)
		}
		if start > end {
			return DocumentSnapshot{}, fmt.Errorf("invalid change %d for %s: range start %d after end %d", i, uri, start, end)
		}
		text = text[:start] + change.Text + text[end:]
	}
	doc.text = text
	doc.version = version
	doc.index = textpos.NewLineIndex(text)
	return doc.snapshot(), nil
}

// Save records a didSave notification. When text is non-nil the document
// content is replaced (SaveOptions.IncludeText); otherwise it is unchanged.
// The bool result is false when the document is not open.
func (s *DocumentStore) Save(uri string, text *string) (DocumentSnapshot, bool) {
	key := CanonicalURI(uri)
	s.mu.Lock()
	defer s.mu.Unlock()
	doc, ok := s.docs[key]
	if !ok {
		return DocumentSnapshot{}, false
	}
	if text != nil {
		doc.text = *text
		doc.index = textpos.NewLineIndex(*text)
	}
	doc.savedText = doc.text
	return doc.snapshot(), true
}

// MarkSavedText replaces the saved baseline of the document at uri with
// newSavedText, but only while the document still has expectedVersion and
// expectedText. It reports whether the baseline was replaced.
func (s *DocumentStore) MarkSavedText(uri string, expectedVersion int, expectedText, newSavedText string) bool {
	key := CanonicalURI(uri)
	s.mu.Lock()
	defer s.mu.Unlock()
	doc, ok := s.docs[key]
	if !ok || doc.version != expectedVersion || doc.text != expectedText {
		return false
	}
	doc.savedText = newSavedText
	return true
}

// Close removes the document at uri and reports whether it was open.
func (s *DocumentStore) Close(uri string) bool {
	key := CanonicalURI(uri)
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.docs[key]; !ok {
		return false
	}
	delete(s.docs, key)
	return true
}

// Get returns the current snapshot of the document at uri.
func (s *DocumentStore) Get(uri string) (DocumentSnapshot, bool) {
	key := CanonicalURI(uri)
	s.mu.RLock()
	defer s.mu.RUnlock()
	doc, ok := s.docs[key]
	if !ok {
		return DocumentSnapshot{}, false
	}
	return doc.snapshot(), true
}

// Len returns the number of open documents.
func (s *DocumentStore) Len() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.docs)
}

// snapshots returns immutable snapshots of all open documents in canonical
// URI order. The returned values do not alias the store.
func (s *DocumentStore) snapshots() []DocumentSnapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if len(s.docs) == 0 {
		return nil
	}
	keys := make([]string, 0, len(s.docs))
	for key := range s.docs {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	out := make([]DocumentSnapshot, 0, len(keys))
	for _, key := range keys {
		out = append(out, s.docs[key].snapshot())
	}
	return out
}
