package lsp

import (
	"context"
	"encoding/json"
	"sort"
	"strings"

	"prereviewcal/internal/config"
	"prereviewcal/internal/linediff"
	"prereviewcal/internal/objectfile"
	"prereviewcal/internal/rules"
)

// FormattingOptions is the LSP FormattingOptions object. C/AL layout comes from
// the format rules in .prereviewcal.json, so these values are accepted but do
// not change the result.
type FormattingOptions struct {
	TabSize                int   `json:"tabSize"`
	InsertSpaces           bool  `json:"insertSpaces"`
	TrimTrailingWhitespace *bool `json:"trimTrailingWhitespace,omitempty"`
	InsertFinalNewline     *bool `json:"insertFinalNewline,omitempty"`
	TrimFinalNewlines      *bool `json:"trimFinalNewlines,omitempty"`
}

// DocumentFormattingParams is the params of textDocument/formatting.
type DocumentFormattingParams struct {
	TextDocument TextDocumentIdentifier `json:"textDocument"`
	Options      FormattingOptions      `json:"options"`
}

// DocumentRangeFormattingParams is the params of textDocument/rangeFormatting.
type DocumentRangeFormattingParams struct {
	TextDocument TextDocumentIdentifier `json:"textDocument"`
	Range        Range                  `json:"range"`
	Options      FormattingOptions      `json:"options"`
}

// FormattingTextEdit is an LSP TextEdit. All ranges refer to the document as it
// was before the request, and the edits are returned in ascending order without
// overlaps.
type FormattingTextEdit struct {
	Range   Range  `json:"range"`
	NewText string `json:"newText"`
}

// formattingSpan is a half-open byte range that covers whole lines.
type formattingSpan struct {
	start, end int
}

// formattingPiece replaces old lines [oldStart, oldEnd) with new lines
// [newStart, newEnd). owner is 0 for text outside the selected units and i+1
// for text inside span i.
type formattingPiece struct {
	oldStart, oldEnd int
	newStart, newEnd int
	owner            int
}

// registerFormatting wires textDocument/formatting and textDocument/rangeFormatting.
func (s *Server) registerFormatting() {
	s.HandleRequest("textDocument/formatting", s.handleFormatting)
	s.HandleRequest("textDocument/rangeFormatting", s.handleRangeFormatting)
}

func (s *Server) handleFormatting(ctx context.Context, params json.RawMessage) (any, error) {
	var p DocumentFormattingParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, invalidFormattingParams(err)
	}
	return s.computeFormatting(ctx, p.TextDocument.URI, nil)
}

func (s *Server) handleRangeFormatting(ctx context.Context, params json.RawMessage) (any, error) {
	var p DocumentRangeFormattingParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, invalidFormattingParams(err)
	}
	return s.computeFormatting(ctx, p.TextDocument.URI, &p.Range)
}

func invalidFormattingParams(err error) *ResponseError {
	return &ResponseError{Code: CodeInvalidParams, Message: "invalid formatting params: " + err.Error()}
}

// computeFormatting returns the edits that format the open document uri. A nil
// rng respects fixScope; otherwise only the procedures and triggers
// that intersect rng are changed. Documents that are not open, cannot be
// parsed or need no change yield an empty, non-nil slice.
func (s *Server) computeFormatting(ctx context.Context, uri string, rng *Range) ([]FormattingTextEdit, error) {
	if uri == "" {
		return nil, &ResponseError{Code: CodeInvalidParams, Message: "invalid formatting params: missing textDocument.uri"}
	}
	edits := []FormattingTextEdit{}
	snap, ok := s.DocumentSnapshot(uri)
	if !ok {
		return edits, nil
	}
	loaded, err := s.ResolveConfig(snap.Path)
	if err != nil {
		s.log.Debug("lsp formatting config load failed, using defaults", "uri", snap.URI, "err", err)
		loaded = LoadedConfig{Config: config.Default(), LSP: config.DefaultLSP()}
	}
	matchPath := MatchPathForFile(snap.Path, loaded.ConfigDir)
	conv := snap.Converter(s.PositionEncoding())

	var spans []formattingSpan
	if rng != nil {
		start := conv.PositionToOffset(rng.Start)
		end := conv.PositionToOffset(rng.End)
		if end < start {
			return edits, nil
		}
		units, ok := s.formattingUnitsForSnapshot(snap)
		if !ok {
			return edits, nil
		}
		for _, u := range units {
			if formattingIntersects(u, start, end) {
				spans = append(spans, u)
			}
		}
		if len(spans) == 0 {
			return edits, nil
		}
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}
	cfg := formattingConfig(loaded.Config, matchPath)
	// Separators lie between units, outside an explicit Format Selection.
	opts := rules.ProcessOptions{Mode: rules.ModeFix, FilePath: matchPath, SeparateProcedures: rng == nil}
	var res *rules.Result
	if rng == nil && loaded.LSP.EffectiveFixScope() == config.LSPFixScopeDiff {
		if !snap.hasComparableChanges() {
			return edits, nil
		}
		opts.RequireBaseline = true
		res, err = rules.ProcessDiffWithOptions([]byte(snap.savedText), []byte(snap.Text), cfg, nil, opts)
	} else {
		res, err = rules.ProcessWithOptions([]byte(snap.Text), cfg, nil, opts)
	}
	if err != nil {
		s.log.Debug("lsp formatting skipped for unparseable document", "uri", snap.URI, "err", err)
		return edits, nil
	}
	if !res.Changed {
		return edits, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	out, ok := formattingLineEdits(snap.Text, string(res.Output), spans, conv)
	if !ok {
		s.log.Error("lsp formatting edits failed verification", "uri", snap.URI)
		return edits, nil
	}
	cur, exists := s.DocumentSnapshot(uri)
	if !exists || !cur.sameRevision(snap) {
		return edits, nil
	}
	return out, nil
}

// formattingConfig returns the configuration used for formatting: the format
// rules (CategoryFormat) that are enabled for matchPath. Every other rule,
// including cleanup rules such as CAL035, is disabled so that formatting never
// removes code. Rule options are preserved.
func formattingConfig(cfg *config.Config, matchPath string) *config.Config {
	if cfg == nil {
		cfg = config.Default()
	}
	base := cfg.ForFile(matchPath)
	out := *base
	out.Rules = make(map[string]config.RuleConfig, len(base.Rules)+len(config.AllRuleMeta()))
	for code, rc := range base.Rules {
		out.Rules[code] = rc
	}
	disable := func(code string) {
		rc := out.Rules[code]
		disabled := false
		rc.Enabled = &disabled
		out.Rules[code] = rc
	}
	for code := range base.Rules {
		if meta, ok := config.LookupRuleMeta(code); !ok || meta.Category != config.CategoryFormat {
			disable(code)
		}
	}
	for _, meta := range config.AllRuleMeta() {
		if meta.Category != config.CategoryFormat {
			disable(meta.ID)
		}
	}
	return &out
}

// formattingUnitsForSnapshot returns the whole-line spans of the CODE
// procedures and embedded triggers of snap, reusing the shared parsed-document
// cache instead of reparsing the document.
func (s *Server) formattingUnitsForSnapshot(snap DocumentSnapshot) ([]formattingSpan, bool) {
	parsed, ok := s.parsedDocForSnapshot(snap)
	if !ok || parsed == nil || parsed.ParseErr != nil || parsed.Obj == nil {
		return nil, false
	}
	return formattingSpansForObj(snap.Text, parsed.BOM, parsed.Obj), true
}

// formattingUnits returns the whole-line spans of the CODE procedures and the
// embedded triggers of text. ok is false when text does not parse as an object.
func formattingUnits(text string) ([]formattingSpan, bool) {
	parsed, ok := parsedDocForRaw("", text)
	if !ok || parsed.ParseErr != nil || parsed.Obj == nil {
		return nil, false
	}
	return formattingSpansForObj(text, parsed.BOM, parsed.Obj), true
}

func formattingSpansForObj(text string, bom int, obj *objectfile.ObjectFile) []formattingSpan {
	var spans []formattingSpan
	add := func(start, end int) {
		if start < 0 || end <= start || end > len(text) {
			return
		}
		spans = append(spans, formattingLineSpan(text, start, end))
	}
	if obj.Code != nil {
		if cs := obj.CodeSection(); cs != nil {
			codeBase := bom + obj.Code.StartOffset
			for _, proc := range cs.Procedures {
				add(codeBase+proc.StartOffset, codeBase+proc.EndOffset)
			}
		}
	}
	for _, tr := range obj.Triggers {
		add(bom+tr.StartOffset, bom+tr.EndOffset)
	}
	return spans
}

// formattingLineSpan widens [start, end) to whole lines, including the
// terminator of the last line.
func formattingLineSpan(text string, start, end int) formattingSpan {
	if i := strings.LastIndexByte(text[:start], '\n'); i >= 0 {
		start = i + 1
	} else {
		start = 0
	}
	if i := strings.IndexByte(text[end-1:], '\n'); i >= 0 {
		end += i
	} else {
		end = len(text)
	}
	return formattingSpan{start: start, end: end}
}

// formattingIntersects reports whether span meets the byte range [start, end).
// An empty range (a caret) meets the span that contains it.
func formattingIntersects(span formattingSpan, start, end int) bool {
	if start == end {
		return span.start <= start && start < span.end
	}
	return start < span.end && span.start < end
}

// formattingLineOffsets returns the byte offset of every line start in text,
// followed by len(text). Lines keep their terminators.
func formattingLineOffsets(text string) []int {
	offs := []int{0}
	for pos := 0; pos < len(text); {
		if i := strings.IndexByte(text[pos:], '\n'); i >= 0 {
			pos += i + 1
		} else {
			pos = len(text)
		}
		offs = append(offs, pos)
	}
	return offs
}

// formattingLines splits text into lines that keep their terminators.
func formattingLines(text string, offs []int) []string {
	lines := make([]string, len(offs)-1)
	for i := range lines {
		lines[i] = text[offs[i]:offs[i+1]]
	}
	return lines
}

// formattingLineEdits returns the minimal line-level edits that turn oldText
// into newText. When spans is nil every change is kept; otherwise only changes
// inside spans are kept. ok is false when all changes together do not
// reproduce newText, which the caller treats as a failed formatting run.
func formattingLineEdits(oldText, newText string, spans []formattingSpan, conv *Converter) ([]FormattingTextEdit, bool) {
	oldOff := formattingLineOffsets(oldText)
	newOff := formattingLineOffsets(newText)
	owner := make([]int, len(oldOff)-1)
	for i, sp := range spans {
		lo := sort.SearchInts(oldOff, sp.start)
		hi := sort.SearchInts(oldOff, sp.end)
		for l := lo; l < hi; l++ {
			owner[l] = i + 1
		}
	}
	ops := linediff.Diff(formattingLines(oldText, oldOff), formattingLines(newText, newOff))

	ownerAt := func(line int) int {
		if line < len(owner) {
			return owner[line]
		}
		return 0
	}
	var pieces []formattingPiece
	open := false
	oi, ni := 0, 0
	for _, op := range ops {
		if op.Kind == ' ' {
			open = false
			oi++
			ni++
			continue
		}
		var o int
		switch {
		case op.Kind == '-':
			o = ownerAt(oi)
		case open:
			// An insertion stays with the deletion or insertion before it.
			o = pieces[len(pieces)-1].owner
		default:
			o = ownerAt(oi)
		}
		if !open || (op.Kind == '-' && pieces[len(pieces)-1].owner != o) {
			pieces = append(pieces, formattingPiece{oldStart: oi, oldEnd: oi, newStart: ni, newEnd: ni, owner: o})
			open = true
		}
		p := &pieces[len(pieces)-1]
		if op.Kind == '-' {
			oi++
			p.oldEnd = oi
		} else {
			ni++
			p.newEnd = ni
		}
	}

	var check strings.Builder
	prev := 0
	for _, p := range pieces {
		check.WriteString(oldText[prev:oldOff[p.oldStart]])
		check.WriteString(newText[newOff[p.newStart]:newOff[p.newEnd]])
		prev = oldOff[p.oldEnd]
	}
	check.WriteString(oldText[prev:])
	if check.String() != newText {
		return nil, false
	}

	edits := []FormattingTextEdit{}
	lastEnd := -1
	for _, p := range pieces {
		if spans != nil && p.owner == 0 {
			continue
		}
		newChunk := newText[newOff[p.newStart]:newOff[p.newEnd]]
		if n := len(edits); n > 0 && lastEnd == p.oldStart {
			edits[n-1].NewText += newChunk
			edits[n-1].Range.End = conv.OffsetToPosition(oldOff[p.oldEnd])
		} else {
			edits = append(edits, FormattingTextEdit{
				Range: Range{
					Start: conv.OffsetToPosition(oldOff[p.oldStart]),
					End:   conv.OffsetToPosition(oldOff[p.oldEnd]),
				},
				NewText: newChunk,
			})
		}
		lastEnd = p.oldEnd
	}
	return edits, true
}
