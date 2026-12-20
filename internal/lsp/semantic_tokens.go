package lsp

import (
	"context"
	"encoding/json"
	"sort"
	"strings"

	"prereviewcal/internal/semantic"
)

// DefaultSemanticTokensLegend returns the legend advertised by the server.
// Token type indices: parameter=0, variable=1, property=2, function=3,
// method=4, enumMember=5, type=6, keyword=7. Modifier indices:
// declaration=0, readonly=1, defaultLibrary=2, static=3.
func DefaultSemanticTokensLegend() SemanticTokensLegend {
	return SemanticTokensLegend{
		TokenTypes: []string{
			"parameter", "variable", "property", "function",
			"method", "enumMember", "type", "keyword",
		},
		TokenModifiers: []string{
			"declaration", "readonly", "defaultLibrary", "static",
		},
	}
}

// registerSemanticTokens wires textDocument/semanticTokens/full and
// textDocument/semanticTokens/range.
func (s *Server) registerSemanticTokens() {
	s.HandleRequest("textDocument/semanticTokens/full", s.handleSemanticTokensFull)
	s.HandleRequest("textDocument/semanticTokens/range", s.handleSemanticTokensRange)
}

func (s *Server) handleSemanticTokensFull(ctx context.Context, params json.RawMessage) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var p SemanticTokensParams
	if trimmed := strings.TrimSpace(string(params)); trimmed != "" && trimmed != "null" {
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, &ResponseError{Code: CodeInvalidParams, Message: "invalid semanticTokens params: " + err.Error()}
		}
	}
	if p.TextDocument.URI == "" {
		return SemanticTokens{Data: []uint32{}}, nil
	}
	doc, ok := s.semanticForURI(p.TextDocument.URI)
	if !ok || doc == nil || doc.Model == nil {
		return SemanticTokens{Data: []uint32{}}, nil
	}
	return SemanticTokens{Data: semTokEncode(doc, nil)}, nil
}

func (s *Server) handleSemanticTokensRange(ctx context.Context, params json.RawMessage) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var p SemanticTokensRangeParams
	if trimmed := strings.TrimSpace(string(params)); trimmed != "" && trimmed != "null" {
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, &ResponseError{Code: CodeInvalidParams, Message: "invalid semanticTokens/range params: " + err.Error()}
		}
	}
	if p.TextDocument.URI == "" {
		return SemanticTokens{Data: []uint32{}}, nil
	}
	doc, ok := s.semanticForURI(p.TextDocument.URI)
	if !ok || doc == nil || doc.Model == nil {
		return SemanticTokens{Data: []uint32{}}, nil
	}
	reqStart := doc.OffsetAt(p.Range.Start)
	reqEnd := doc.OffsetAt(p.Range.End)
	if reqEnd < reqStart {
		reqEnd = reqStart
	}
	rng := &semTokByteRange{start: reqStart, end: reqEnd}
	return SemanticTokens{Data: semTokEncode(doc, rng)}, nil
}

const (
	semTokTypeParameter  = 0
	semTokTypeVariable   = 1
	semTokTypeProperty   = 2
	semTokTypeFunction   = 3
	semTokTypeMethod     = 4
	semTokTypeEnumMember = 5
	semTokTypeType       = 6
	semTokTypeKeyword    = 7
)

const (
	semTokModDeclaration    = 1 << 0
	semTokModReadonly       = 1 << 1
	semTokModDefaultLibrary = 1 << 2
	semTokModStatic         = 1 << 3
)

type semTokByteRange struct {
	start int
	end   int
}

type semTok struct {
	start int // byte offset in Raw
	end   int
	typ   int
	mods  uint32
}

// semTokEncode collects, converts and delta-encodes tokens for doc.
// A nil rng means full document; otherwise only tokens intersecting the
// byte range (in Raw coordinates) are emitted.
func semTokEncode(doc *docSemantic, rng *semTokByteRange) []uint32 {
	toks := semTokCollect(doc)
	if rng != nil {
		filtered := toks[:0]
		for _, t := range toks {
			if semTokIntersects(t, *rng) {
				filtered = append(filtered, t)
			}
		}
		toks = filtered
	}
	// Convert to LSP positions, skipping invalid or multi-line spans.
	type posTok struct {
		line      int
		startChar int
		endChar   int
		typ       int
		mods      uint32
	}
	var pos []posTok
	for _, t := range toks {
		if t.start < 0 || t.end <= t.start {
			continue
		}
		sp := doc.Conv.OffsetToPosition(t.start + doc.BOM)
		ep := doc.Conv.OffsetToPosition(t.end + doc.BOM)
		if sp.Line != ep.Line {
			continue
		}
		length := ep.Character - sp.Character
		if length <= 0 {
			continue
		}
		pos = append(pos, posTok{line: sp.Line, startChar: sp.Character, endChar: ep.Character, typ: t.typ, mods: t.mods})
	}
	sort.SliceStable(pos, func(i, j int) bool {
		if pos[i].line != pos[j].line {
			return pos[i].line < pos[j].line
		}
		if pos[i].startChar != pos[j].startChar {
			return pos[i].startChar < pos[j].startChar
		}
		return pos[i].endChar < pos[j].endChar
	})
	// Deduplicate identical/overlapping spans on the same line (keep the
	// first, shortest-appearing after sorting by end).
	deduped := pos[:0]
	for _, t := range pos {
		if n := len(deduped); n > 0 {
			last := deduped[n-1]
			if t.line == last.line && t.startChar < last.endChar {
				continue
			}
		}
		deduped = append(deduped, t)
	}
	pos = deduped

	data := []uint32{}
	prevLine, prevChar := 0, 0
	for _, t := range pos {
		deltaLine := t.line - prevLine
		deltaStart := t.startChar
		if deltaLine == 0 {
			deltaStart = t.startChar - prevChar
		}
		length := t.endChar - t.startChar
		data = append(data,
			uint32(deltaLine),
			uint32(deltaStart),
			uint32(length),
			uint32(t.typ),
			t.mods,
		)
		prevLine = t.line
		prevChar = t.startChar
	}
	return data
}

func semTokIntersects(t semTok, rng semTokByteRange) bool {
	if rng.start == rng.end {
		return t.start <= rng.start && rng.start < t.end
	}
	return t.start < rng.end && t.end > rng.start
}

func semTokIsTextConst(sym *semantic.Symbol) bool {
	if sym == nil {
		return false
	}
	if sym.Decl != nil && sym.Decl.IsTextConst {
		return true
	}
	return strings.EqualFold(sym.Type.BaseType, "TextConst")
}

// semTokIsMember reports whether the reference occurrence is a member access
// (preceded by '.'), for both RefMember and RefCall roles: the binder
// rewrites member calls to RefCall, so the dot in Raw is authoritative.
func semTokIsMember(doc *docSemantic, ref *semantic.Reference) bool {
	if ref.Role == semantic.RefMember {
		return true
	}
	if doc == nil || ref.Start <= 0 {
		return false
	}
	i := ref.Start
	for i > 0 {
		c := doc.Raw[i-1]
		if c == ' ' || c == '\t' || c == '\r' || c == '\n' {
			i--
			continue
		}
		break
	}
	return i > 0 && doc.Raw[i-1] == '.'
}

func semTokCollect(doc *docSemantic) []semTok {
	m := doc.Model
	if m == nil || m.Symbols == nil {
		return nil
	}
	var toks []semTok
	add := func(start, end, typ int, mods uint32) {
		if start < 0 || end <= start {
			return
		}
		toks = append(toks, semTok{start: start, end: end, typ: typ, mods: mods})
	}

	// Declarations.
	for _, sym := range m.Symbols.Globals {
		if sym == nil {
			continue
		}
		mods := uint32(semTokModDeclaration | semTokModStatic)
		if semTokIsTextConst(sym) {
			mods |= semTokModReadonly
		}
		add(sym.NameStart, sym.NameEnd, semTokTypeVariable, mods)
	}
	for _, sym := range m.Symbols.Procs {
		if sym == nil {
			continue
		}
		add(sym.NameStart, sym.NameEnd, semTokTypeFunction, semTokModDeclaration)
	}
	for _, sym := range m.Symbols.OwnFields {
		if sym == nil || sym.NameStart < 0 {
			continue
		}
		add(sym.NameStart, sym.NameEnd, semTokTypeProperty, semTokModDeclaration)
	}
	for _, sym := range m.Symbols.DataItems {
		if sym == nil || sym.NameStart < 0 {
			continue
		}
		add(sym.NameStart, sym.NameEnd, semTokTypeVariable, semTokModDeclaration)
	}
	for _, unit := range m.Units {
		if unit == nil {
			continue
		}
		// Procedure declarations (including event procedures, which have
		// no entry in Symbols.Procs). NameStart in ProcDecl is relative
		// to the CODE section start; unit.Start is absolute.
		if unit.Kind == semantic.UnitProcedure && unit.Proc != nil && unit.Proc.Name != "" {
			codeBase := unit.Start - unit.Proc.StartOffset
			add(codeBase+unit.Proc.NameStart, codeBase+unit.Proc.NameEnd, semTokTypeFunction, semTokModDeclaration)
		}
		if unit.Kind == semantic.UnitTrigger {
			// Skip the document symbol fallback to the body on malformed headers.
			if start := triggerNameStart(doc.Raw, unit.Trigger); start < unit.Start {
				add(start, start+len(unit.Name), semTokTypeFunction, semTokModDeclaration)
			}
		}
		for _, sym := range unit.Decls {
			if sym == nil {
				continue
			}
			switch sym.Kind {
			case semantic.SymParam:
				add(sym.NameStart, sym.NameEnd, semTokTypeParameter, semTokModDeclaration)
			case semantic.SymLocalVar, semantic.SymReturnVar:
				add(sym.NameStart, sym.NameEnd, semTokTypeVariable, semTokModDeclaration)
			}
		}
	}

	// References.
	for _, ref := range m.References {
		if ref == nil {
			continue
		}
		if ref.Builtin {
			typ := semTokTypeFunction
			if semTokIsMember(doc, ref) {
				typ = semTokTypeMethod
			}
			add(ref.Start, ref.End, typ, semTokModDefaultLibrary)
			continue
		}
		if ref.Role == semantic.RefOptionMember {
			add(ref.Start, ref.End, semTokTypeEnumMember, 0)
			continue
		}
		sym := ref.Symbol
		if sym == nil {
			continue
		}
		switch sym.Kind {
		case semantic.SymParam:
			add(ref.Start, ref.End, semTokTypeParameter, 0)
		case semantic.SymLocalVar, semantic.SymReturnVar:
			add(ref.Start, ref.End, semTokTypeVariable, 0)
		case semantic.SymGlobalVar:
			mods := uint32(semTokModStatic)
			if semTokIsTextConst(sym) {
				mods |= semTokModReadonly
			}
			add(ref.Start, ref.End, semTokTypeVariable, mods)
		case semantic.SymField:
			add(ref.Start, ref.End, semTokTypeProperty, 0)
		case semantic.SymOptionValue:
			add(ref.Start, ref.End, semTokTypeEnumMember, 0)
		case semantic.SymProcedure:
			typ := semTokTypeFunction
			if semTokIsMember(doc, ref) {
				typ = semTokTypeMethod
			}
			add(ref.Start, ref.End, typ, 0)
		case semantic.SymDataItem:
			add(ref.Start, ref.End, semTokTypeVariable, 0)
		case semantic.SymImplicitRecord, semantic.SymSystemObject:
			add(ref.Start, ref.End, semTokTypeVariable, semTokModDefaultLibrary)
		case semantic.SymBuiltin:
			add(ref.Start, ref.End, semTokTypeFunction, semTokModDefaultLibrary)
		}
	}
	return toks
}
