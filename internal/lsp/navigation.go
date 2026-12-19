package lsp

import (
	"context"
	"encoding/json"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/objectfile"
	"prereviewcal/internal/semantic"
	"prereviewcal/internal/workspace"
)

// navObjKey identifies a NAV object by canonical type and numeric ID.
type navObjKey struct {
	objType string
	id      int
}

// navTarget identifies one public procedure or table field across files.
type navTarget struct {
	kind  semantic.SymbolKind
	lower string
	owner navObjKey
}

// navObjectRef names an object by a type keyword followed by an ID or a name.
type navObjectRef struct {
	objType string
	id      int
	name    string
}

var navPropertyTableRe = regexp.MustCompile(`^\s*(?:SourceTable|TableNo)\s*=\s*(?:Table)?(\d+)\s*;`)

// registerNavigation wires textDocument/definition and textDocument/references.
func (s *Server) registerNavigation() {
	s.HandleRequest("textDocument/definition", s.handleDefinition)
	s.HandleRequest("textDocument/references", s.handleReferences)
}

func (s *Server) handleDefinition(ctx context.Context, params json.RawMessage) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var p DefinitionParams
	if trimmed := strings.TrimSpace(string(params)); trimmed != "" && trimmed != "null" {
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, &ResponseError{Code: CodeInvalidParams, Message: "invalid definition params: " + err.Error()}
		}
	}
	doc, ok := s.semanticForURI(p.TextDocument.URI)
	if !ok || doc.Model == nil {
		return nil, nil
	}
	loc, ok := navDefinitionAt(doc, doc.OffsetAt(p.Position))
	if !ok {
		return nil, nil
	}
	return loc, nil
}

func (s *Server) handleReferences(ctx context.Context, params json.RawMessage) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var p ReferenceParams
	if trimmed := strings.TrimSpace(string(params)); trimmed != "" && trimmed != "null" {
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, &ResponseError{Code: CodeInvalidParams, Message: "invalid references params: " + err.Error()}
		}
	}
	doc, ok := s.semanticForURI(p.TextDocument.URI)
	if !ok || doc.Model == nil {
		return []Location{}, nil
	}
	return navReferencesAt(doc, doc.OffsetAt(p.Position), p.Context.IncludeDeclaration), nil
}

// navOffsetCandidates returns the cursor offset and, when the cursor sits just
// after an identifier or quote, the offset of that last byte.
func navOffsetCandidates(raw string, off int) []int {
	if off > 0 && off <= len(raw) && navNameByte(raw[off-1]) {
		return []int{off, off - 1}
	}
	return []int{off}
}

func navNameByte(c byte) bool {
	return c == '_' || c == '"' || c >= 0x80 ||
		(c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func navDefinitionAt(doc *docSemantic, off int) (Location, bool) {
	for _, o := range navOffsetCandidates(doc.Raw, off) {
		if loc, ok := navDefinitionCandidate(doc, o); ok {
			return loc, true
		}
	}
	return Location{}, false
}

func navDefinitionCandidate(doc *docSemantic, off int) (Location, bool) {
	if ref, ok := navObjectRefAt(doc, off); ok {
		if loc, ok := navObjectLocation(doc, ref); ok {
			return loc, true
		}
	}
	if loc, ok := navPropertyTableLocation(doc, off); ok {
		return loc, true
	}
	return navDeclLocation(doc, navSymbolAt(doc, off))
}

func navReferencesAt(doc *docSemantic, off int, includeDecl bool) []Location {
	var sym *semantic.Symbol
	for _, o := range navOffsetCandidates(doc.Raw, off) {
		if sym = navSymbolAt(doc, o); sym != nil {
			break
		}
	}
	if sym == nil {
		return []Location{}
	}
	self := navSelfKey(doc)
	var locs []Location
	switch sym.Kind {
	case semantic.SymLocalVar, semantic.SymParam, semantic.SymReturnVar, semantic.SymGlobalVar, semantic.SymDataItem:
		for _, r := range doc.Model.ReferencesFor(sym) {
			locs = append(locs, doc.LocationForSpan(r.Start, r.End))
		}
	case semantic.SymProcedure, semantic.SymField:
		owner, ok := navOwnerOf(sym, self)
		if !ok {
			return []Location{}
		}
		target := navTarget{kind: sym.Kind, lower: sym.Lower, owner: owner}
		for _, r := range doc.Model.References {
			if navMatches(r.Symbol, self, target) {
				locs = append(locs, doc.LocationForSpan(r.Start, r.End))
			}
		}
		if !(sym.Kind == semantic.SymProcedure && sym.IsLocal) {
			locs = append(locs, navCrossFileRefs(doc, self, target)...)
		}
	default:
		return []Location{}
	}
	if includeDecl {
		if loc, ok := navDeclLocation(doc, sym); ok {
			locs = append(locs, loc)
		}
	}
	return navSortLocations(locs)
}

// navSymbolAt returns the symbol declared or referenced at off, or nil.
func navSymbolAt(doc *docSemantic, off int) *semantic.Symbol {
	if sym := doc.Model.DeclarationAt(off); sym != nil {
		return sym
	}
	if ref := doc.Model.ReferenceAt(off); ref != nil {
		return ref.Symbol
	}
	return nil
}

// navSelfKey identifies the object of the document itself.
func navSelfKey(doc *docSemantic) navObjKey {
	if doc.Obj == nil {
		return navObjKey{}
	}
	return navObjKey{objType: workspace.CanonicalObjectType(doc.Obj.ObjectType), id: doc.Obj.ObjectID}
}

// navOwnerOf returns the object that owns a procedure or field symbol. Own
// symbols belong to self; symbols of other objects carry their schema owner.
func navOwnerOf(sym *semantic.Symbol, self navObjKey) (navObjKey, bool) {
	if sym == nil || (sym.Kind != semantic.SymProcedure && sym.Kind != semantic.SymField) {
		return navObjKey{}, false
	}
	if !sym.IsExternal {
		return self, true
	}
	if sym.Owner == nil {
		return navObjKey{}, false
	}
	return navObjKey{objType: workspace.CanonicalObjectType(sym.Owner.ObjectType), id: sym.Owner.TableID}, true
}

func navMatches(sym *semantic.Symbol, self navObjKey, target navTarget) bool {
	if sym == nil || sym.Kind != target.kind || sym.Lower != target.lower {
		return false
	}
	owner, ok := navOwnerOf(sym, self)
	return ok && owner == target.owner
}

// navCrossFileRefs scans the other workspace objects for references to target.
func navCrossFileRefs(doc *docSemantic, self navObjKey, target navTarget) []Location {
	var out []Location
	for _, e := range doc.WS.Entries() {
		key := navObjKey{objType: e.Key.Type, id: e.Key.ID}
		if key == self || !navMayReference(e, target.lower) {
			continue
		}
		m := navBindEntry(e, doc.WSIdx)
		if m == nil {
			continue
		}
		for _, r := range m.References {
			if navMatches(r.Symbol, key, target) {
				out = append(out, doc.LocationForEntry(e, r.Start, r.End))
			}
		}
	}
	return out
}

// navMayReference is a cheap text prefilter before binding a workspace entry.
func navMayReference(e *workspace.Entry, lower string) bool {
	if strings.Contains(lower, `"`) {
		return true
	}
	return strings.Contains(strings.ToLower(string(e.Raw)), lower)
}

// navBindEntry parses and binds a workspace entry in BOM-stripped coordinates.
func navBindEntry(e *workspace.Entry, idx *objectfile.WorkspaceIndex) *semantic.Model {
	head, _ := objectfile.SplitRawLayoutTail([]byte(navStripBOM(string(e.Raw))))
	obj, err := objectfile.Parse(head)
	if err != nil || obj == nil {
		return nil
	}
	return semantic.Bind(obj, idx)
}

func navStripBOM(s string) string {
	return strings.TrimPrefix(s, "\xef\xbb\xbf")
}

// navDeclLocation returns the declaration span of sym, wherever it lives.
func navDeclLocation(doc *docSemantic, sym *semantic.Symbol) (Location, bool) {
	if sym == nil {
		return Location{}, false
	}
	if sym.IsExternal {
		return navExternalDecl(doc, sym)
	}
	if sym.NameStart < 0 || sym.NameEnd <= sym.NameStart {
		return Location{}, false
	}
	return doc.LocationForSpan(sym.NameStart, sym.NameEnd), true
}

func navExternalDecl(doc *docSemantic, sym *semantic.Symbol) (Location, bool) {
	if sym.Owner == nil || doc.WS == nil {
		return Location{}, false
	}
	entry := doc.WS.Entry(workspace.CanonicalObjectType(sym.Owner.ObjectType), sym.Owner.TableID)
	if entry == nil {
		return Location{}, false
	}
	var decl *semantic.Symbol
	if m := navBindEntry(entry, doc.WSIdx); m != nil && m.Symbols != nil {
		switch sym.Kind {
		case semantic.SymProcedure:
			decl = m.Symbols.LookupProc(sym.Lower)
		case semantic.SymField:
			decl = m.Symbols.LookupOwnField(sym.Lower)
		}
	}
	if decl != nil && decl.NameStart >= 0 && decl.NameEnd > decl.NameStart {
		return doc.LocationForEntry(entry, decl.NameStart, decl.NameEnd), true
	}
	if sym.Kind == semantic.SymProcedure && entry.Symbols != nil && entry.Symbols.Schema != nil {
		if sig, ok := entry.Symbols.Schema.ProcSignatures[sym.Lower]; ok && sig.End > sig.Start {
			return doc.LocationForEntry(entry, sig.Start, sig.End), true
		}
	}
	return Location{}, false
}

// navTypeKeyword maps a C/AL type keyword to its canonical object type.
func navTypeKeyword(word string) string {
	switch strings.ToUpper(word) {
	case "RECORD", "DATABASE":
		return "Table"
	case "CODEUNIT":
		return "Codeunit"
	case "PAGE":
		return "Page"
	case "REPORT":
		return "Report"
	case "XMLPORT":
		return "XMLport"
	case "QUERY":
		return "Query"
	}
	return ""
}

func navIDRef(objType, text string) (navObjectRef, bool) {
	id, err := strconv.Atoi(text)
	if objType == "" || err != nil || id <= 0 {
		return navObjectRef{}, false
	}
	return navObjectRef{objType: objType, id: id}, true
}

func navIsName(t cal.Token) bool {
	return t.Kind == cal.TokIdent || t.Kind == cal.TokQuotedIdent
}

// navObjectRefAt recognises `Record 18`, `Codeunit 80`, `DATABASE::Customer`
// and `CODEUNIT::"Sales-Post"` around the token at off.
func navObjectRefAt(doc *docSemantic, off int) (navObjectRef, bool) {
	toks := navChunkTokens(doc, off)
	i := navTokenAt(toks, off)
	if i < 0 {
		return navObjectRef{}, false
	}
	tok := toks[i]
	if tok.Kind == cal.TokNumber {
		if p := cal.PrevCode(toks, i-1); p >= 0 && toks[p].Kind == cal.TokIdent {
			return navIDRef(navTypeKeyword(toks[p].Text), tok.Text)
		}
		return navObjectRef{}, false
	}
	if tok.Kind == cal.TokIdent {
		if typ := navTypeKeyword(tok.Text); typ != "" {
			n := cal.NextCode(toks, i+1)
			if n >= 0 && toks[n].Kind == cal.TokNumber {
				return navIDRef(typ, toks[n].Text)
			}
			if n >= 0 && toks[n].Kind == cal.TokScope {
				if m := cal.NextCode(toks, n+1); m >= 0 && navIsName(toks[m]) {
					return navObjectRef{objType: typ, name: toks[m].IdentName()}, true
				}
			}
			return navObjectRef{}, false
		}
	}
	if navIsName(tok) {
		if p := cal.PrevCode(toks, i-1); p >= 0 && toks[p].Kind == cal.TokScope {
			if q := cal.PrevCode(toks, p-1); q >= 0 && toks[q].Kind == cal.TokIdent {
				if typ := navTypeKeyword(toks[q].Text); typ != "" {
					return navObjectRef{objType: typ, name: tok.IdentName()}, true
				}
			}
		}
	}
	return navObjectRef{}, false
}

// navChunkTokens lexes the CODE section or the embedded trigger that contains
// off. Token offsets are absolute in doc.Raw.
func navChunkTokens(doc *docSemantic, off int) []cal.Token {
	if c := doc.Obj.Code; c != nil && c.StartOffset <= off && off < c.EndOffset {
		return navLexRange(doc.Raw, c.StartOffset, c.EndOffset)
	}
	for _, tr := range doc.Obj.Triggers {
		if tr.StartOffset <= off && off < tr.EndOffset {
			return navLexRange(doc.Raw, tr.StartOffset, tr.EndOffset)
		}
	}
	return nil
}

func navLexRange(raw string, start, end int) []cal.Token {
	if start < 0 || end > len(raw) || end <= start {
		return nil
	}
	toks := cal.Lex(raw[start:end])
	for i := range toks {
		toks[i].Start += start
		toks[i].End += start
	}
	return toks
}

func navTokenAt(toks []cal.Token, off int) int {
	for i, t := range toks {
		if !t.IsTrivia() && t.Kind != cal.TokEOF && t.Start <= off && off < t.End {
			return i
		}
	}
	return -1
}

// navPropertyTableLocation resolves `SourceTable=Table18;` and `TableNo=36;`
// lines in the PROPERTIES section to the table header.
func navPropertyTableLocation(doc *docSemantic, off int) (Location, bool) {
	inProps := false
	for _, sec := range doc.Obj.Sections {
		if sec.Name == "PROPERTIES" && sec.BodyStart <= off && off < sec.BodyEnd {
			inProps = true
			break
		}
	}
	if !inProps {
		return Location{}, false
	}
	lineStart := strings.LastIndexByte(doc.Raw[:off], '\n') + 1
	lineEnd := len(doc.Raw)
	if i := strings.IndexByte(doc.Raw[off:], '\n'); i >= 0 {
		lineEnd = off + i
	}
	m := navPropertyTableRe.FindStringSubmatch(doc.Raw[lineStart:lineEnd])
	if m == nil {
		return Location{}, false
	}
	ref, ok := navIDRef("Table", m[1])
	if !ok {
		return Location{}, false
	}
	return navObjectLocation(doc, ref)
}

// navObjectLocation returns the OBJECT header of the referenced object.
func navObjectLocation(doc *docSemantic, ref navObjectRef) (Location, bool) {
	self := navSelfKey(doc)
	if ref.name == "" {
		if (navObjKey{objType: ref.objType, id: ref.id}) == self {
			return navOwnHeader(doc), true
		}
		entry := doc.WS.Entry(ref.objType, ref.id)
		if entry == nil {
			return Location{}, false
		}
		return navEntryHeader(doc, entry), true
	}
	if self.objType == ref.objType && strings.EqualFold(doc.Obj.ObjectName, ref.name) {
		return navOwnHeader(doc), true
	}
	for _, e := range doc.WS.Entries() {
		if e.Key.Type == ref.objType && e.Symbols != nil && strings.EqualFold(e.Symbols.ObjectName, ref.name) {
			return navEntryHeader(doc, e), true
		}
	}
	return Location{}, false
}

func navOwnHeader(doc *docSemantic) Location {
	start, end := navHeaderSpan(doc.Raw)
	return doc.LocationForSpan(start, end)
}

func navEntryHeader(doc *docSemantic, e *workspace.Entry) Location {
	start, end := navHeaderSpan(navStripBOM(string(e.Raw)))
	return doc.LocationForEntry(e, start, end)
}

// navHeaderSpan returns the span of the first non-blank line (the OBJECT header).
func navHeaderSpan(text string) (int, int) {
	start := 0
	for start < len(text) && (text[start] == ' ' || text[start] == '\t' || text[start] == '\r' || text[start] == '\n') {
		start++
	}
	end := start
	for end < len(text) && text[end] != '\r' && text[end] != '\n' {
		end++
	}
	return start, end
}

func navSortLocations(locs []Location) []Location {
	out := make([]Location, 0, len(locs))
	seen := make(map[Location]bool, len(locs))
	for _, loc := range locs {
		if !seen[loc] {
			seen[loc] = true
			out = append(out, loc)
		}
	}
	sort.Slice(out, func(i, j int) bool { return navLocationLess(out[i], out[j]) })
	return out
}

func navLocationLess(a, b Location) bool {
	if a.URI != b.URI {
		return a.URI < b.URI
	}
	if a.Range.Start != b.Range.Start {
		return posLess(a.Range.Start, b.Range.Start)
	}
	return posLess(a.Range.End, b.Range.End)
}
