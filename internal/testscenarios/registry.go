package testscenarios

import (
	"strings"
	"sync"
)

// CommentLine is a whole-line C/AL // comment extracted from a source region.
type CommentLine struct {
	Line int    // 1-based line number in the source file
	Raw  string // line without CR/LF, starting with "//"
	Body string // text immediately after "//", preserving spaces
}

// ParsedDoc is the documentation a DocFormatParser recognized in a test.
type ParsedDoc struct {
	Format        string
	Features      []string
	ScenarioID    string
	ScenarioTitle string
	ScenarioLine  int
	Blocks        []GWTBlock
	Matched       bool
}

// DocFormatParser parses one documentation convention (for example ripSide or
// Microsoft ATDD comments).
type DocFormatParser interface {
	Name() string
	ParseCodeunitHeader(comments []CommentLine) (features []string, matched bool)
	ParseTest(comments []CommentLine) ParsedDoc
}

// Registry keeps documentation format parsers in priority order.
type Registry struct {
	mu      sync.RWMutex
	parsers []DocFormatParser
}

// NewRegistry creates a registry with the given parsers in order.
func NewRegistry(parsers ...DocFormatParser) *Registry {
	r := &Registry{}
	for _, p := range parsers {
		r.Register(p)
	}
	return r
}

// DefaultRegistry returns the built-in parser registry.
func DefaultRegistry() *Registry {
	return NewRegistry(NewRipSideParser(), NewMicrosoftATDDParser())
}

// Register adds p, replacing an existing parser with the same (case-insensitive)
// name while preserving its position.
func (r *Registry) Register(p DocFormatParser) {
	if r == nil || p == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for i, existing := range r.parsers {
		if strings.EqualFold(existing.Name(), p.Name()) {
			r.parsers[i] = p
			return
		}
	}
	r.parsers = append(r.parsers, p)
}

// Formats returns the registered parser names in priority order.
func (r *Registry) Formats() []string {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]string, len(r.parsers))
	for i, p := range r.parsers {
		out[i] = p.Name()
	}
	return out
}

func (r *Registry) snapshot() []DocFormatParser {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]DocFormatParser, len(r.parsers))
	copy(out, r.parsers)
	return out
}

// ParseCodeunitHeader tries parsers in order and returns the first match.
func (r *Registry) ParseCodeunitHeader(comments []CommentLine) (format string, features []string, matched bool) {
	for _, p := range r.snapshot() {
		if fs, ok := p.ParseCodeunitHeader(comments); ok {
			return p.Name(), fs, true
		}
	}
	return "", nil, false
}

// ParseTest tries parsers in order and returns the first matched document.
func (r *Registry) ParseTest(comments []CommentLine) ParsedDoc {
	for _, p := range r.snapshot() {
		if doc := p.ParseTest(comments); doc.Matched {
			return doc
		}
	}
	return ParsedDoc{}
}
