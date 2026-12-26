package lsp

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/objectfile"
	"prereviewcal/internal/semantic"
	"prereviewcal/internal/workspace"
)

// renameMaxNameLen is the NAV 2017 identifier length limit (CAL013/CAL014).
const renameMaxNameLen = 30

const renameBOM = "\xef\xbb\xbf"

func (s *Server) registerRename() {
	s.HandleRequest("textDocument/prepareRename", s.handlePrepareRename)
	s.HandleRequest("textDocument/rename", s.handleRename)
}

// renameTarget is the resolved symbol plus the identifier span (Raw byte
// offsets) under the cursor.
type renameTarget struct {
	sym        *semantic.Symbol
	start, end int
}

// renameSpan is one identifier occurrence to rewrite in BOM-stripped offsets.
type renameSpan struct {
	start, end int
	text       string
}

// renameFile holds the edits for one document. rng converts BOM-stripped
// offsets to LSP ranges in that document's text.
type renameFile struct {
	uri   string
	src   string
	rng   func(start, end int) Range
	spans []renameSpan
}

func (s *Server) handlePrepareRename(_ context.Context, params json.RawMessage) (any, error) {
	var p PrepareRenameParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, &ResponseError{Code: CodeInvalidParams, Message: "invalid prepareRename params: " + err.Error()}
	}
	doc, rerr := s.renameDocument(p.TextDocument.URI)
	if rerr != nil {
		return nil, rerr
	}
	tgt, reason := renameResolveAt(doc, doc.OffsetAt(p.Position))
	if reason != "" {
		return nil, &ResponseError{Code: CodeInvalidParams, Message: reason}
	}
	if tgt.sym == nil {
		return nil, nil
	}
	return &PrepareRenameResult{
		Range:       doc.RangeForSpan(tgt.start, tgt.end),
		Placeholder: tgt.sym.Name,
	}, nil
}

func (s *Server) handleRename(_ context.Context, params json.RawMessage) (any, error) {
	var p RenameParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, &ResponseError{Code: CodeInvalidParams, Message: "invalid rename params: " + err.Error()}
	}
	doc, rerr := s.renameDocument(p.TextDocument.URI)
	if rerr != nil {
		return nil, rerr
	}
	tgt, reason := renameResolveAt(doc, doc.OffsetAt(p.Position))
	if reason != "" {
		return nil, &ResponseError{Code: CodeInvalidParams, Message: reason}
	}
	if tgt.sym == nil {
		return nil, &ResponseError{Code: CodeInvalidParams, Message: "rename: position is not a renameable C/AL symbol"}
	}
	logical, reason := renameLogicalName(p.NewName)
	if reason == "" {
		reason = renameReservedReason(logical, tgt.sym, doc.Model.Symbols.ObjectType)
	}
	if reason == "" {
		reason = renameConflict(doc.Model, tgt, logical)
	}
	if reason != "" {
		return nil, &ResponseError{Code: CodeInvalidParams, Message: "rename: " + reason}
	}

	newText := cal.FormatIdent(logical, false)
	files := []renameFile{{
		uri:   doc.URI,
		src:   doc.Raw,
		rng:   doc.RangeForSpan,
		spans: renameOwnSpans(doc.Model, tgt.sym, newText),
	}}
	if tgt.sym.Kind == semantic.SymProcedure && !tgt.sym.IsLocal {
		files = append(files, renameWorkspaceFiles(doc, tgt.sym, newText)...)
	}
	changes, rerr := renameChanges(files)
	if rerr != nil {
		return nil, rerr
	}
	return &WorkspaceEdit{Changes: changes}, nil
}

func (s *Server) renameDocument(uri string) (*docSemantic, *ResponseError) {
	doc, ok := s.semanticForURI(uri)
	if !ok {
		return nil, &ResponseError{Code: CodeInvalidParams, Message: "document is not open: " + uri}
	}
	if doc.Model == nil {
		return nil, &ResponseError{Code: CodeInvalidParams, Message: "document has no valid OBJECT header: " + uri}
	}
	return doc, nil
}

// renameResolveAt returns the renameable symbol at offset. A non-empty reason
// rejects a known symbol with a user-facing message; a nil symbol without a
// reason means there is nothing renameable at offset.
func renameResolveAt(doc *docSemantic, offset int) (renameTarget, string) {
	m := doc.Model
	if p := renameEventProcAt(m, offset); p != nil {
		return renameTarget{}, fmt.Sprintf("event procedure %s cannot be renamed; NAV wires events by name", p.Name)
	}
	if sym := m.DeclarationAt(offset); sym != nil {
		return renameClassify(sym, sym.NameStart, sym.NameEnd)
	}
	if ref := m.ReferenceAt(offset); ref != nil {
		if ref.Symbol == nil {
			return renameTarget{}, ""
		}
		return renameClassify(ref.Symbol, ref.Start, ref.End)
	}
	if name := renameTriggerNameAt(m, doc.Raw, offset); name != "" {
		return renameTarget{}, fmt.Sprintf("system trigger %s cannot be renamed", name)
	}
	return renameTarget{}, ""
}

// renameTriggerNameAt reports the trigger name at offset when it heads a
// trigger property (Name=BEGIN ...). Trigger units begin at their BEGIN token,
// so the header name sits just before the unit range.
func renameTriggerNameAt(m *semantic.Model, raw string, offset int) string {
	start, end := renameWordBounds(raw, offset)
	if start == end {
		return ""
	}
	word := raw[start:end]
	for _, u := range m.Units {
		if u.Kind != semantic.UnitTrigger || !strings.EqualFold(u.Name, word) || u.Start < end {
			continue
		}
		if strings.TrimSpace(raw[end:u.Start]) == "=" {
			return u.Name
		}
	}
	return ""
}

func renameClassify(sym *semantic.Symbol, start, end int) (renameTarget, string) {
	if start < 0 || end <= start {
		return renameTarget{}, ""
	}
	tgt := renameTarget{sym: sym, start: start, end: end}
	switch sym.Kind {
	case semantic.SymGlobalVar, semantic.SymLocalVar, semantic.SymParam, semantic.SymReturnVar:
		return tgt, ""
	case semantic.SymProcedure:
		if sym.IsExternal {
			return renameTarget{}, fmt.Sprintf("procedure %s is declared in another object; rename it from its declaring object", sym.Name)
		}
		if p := sym.Proc; p != nil && (p.IsEvent || p.IsEventSubscriber() || p.IsEventPublisher()) {
			return renameTarget{}, fmt.Sprintf("event procedure %s cannot be renamed; NAV wires events by name", sym.Name)
		}
		return tgt, ""
	case semantic.SymField:
		if sym.IsExternal {
			return renameTarget{}, fmt.Sprintf("field %s belongs to another table and cannot be renamed here", sym.Name)
		}
		return renameTarget{}, fmt.Sprintf("table field %s cannot be renamed", sym.Name)
	case semantic.SymDataItem:
		return renameTarget{}, fmt.Sprintf("DataItem %s cannot be renamed", sym.Name)
	case semantic.SymImplicitRecord, semantic.SymSystemObject:
		return renameTarget{}, fmt.Sprintf("%s is a system object and cannot be renamed", sym.Name)
	}
	return renameTarget{}, ""
}

func renameEventProcAt(m *semantic.Model, offset int) *cal.ProcDecl {
	if m == nil || m.Obj == nil {
		return nil
	}
	base := 0
	if m.Obj.Code != nil {
		base = m.Obj.Code.StartOffset
	}
	for _, u := range m.Units {
		p := u.Proc
		if p != nil && p.IsEvent && base+p.NameStart <= offset && offset < base+p.NameEnd {
			return p
		}
	}
	return nil
}

func renameWordBounds(raw string, offset int) (int, int) {
	if offset < 0 || offset > len(raw) {
		return 0, 0
	}
	start := offset
	for start > 0 {
		r, size := utf8.DecodeLastRuneInString(raw[:start])
		if !cal.IsIdentPartRune(r) {
			break
		}
		start -= size
	}
	end := offset
	for end < len(raw) {
		r, size := utf8.DecodeRuneInString(raw[end:])
		if !cal.IsIdentPartRune(r) {
			break
		}
		end += size
	}
	return start, end
}

// renameLogicalName validates the raw newName and returns the logical NAV
// identifier (outer double quotes removed).
func renameLogicalName(newName string) (string, string) {
	if !utf8.ValidString(newName) {
		return "", "new name is not valid UTF-8"
	}
	for _, r := range newName {
		if unicode.IsControl(r) {
			return "", "new name must not contain control characters"
		}
	}
	if strings.TrimSpace(newName) == "" {
		return "", "new name must not be empty"
	}
	if newName != strings.TrimSpace(newName) {
		return "", "new name must not start or end with whitespace"
	}
	logical := newName
	if strings.HasPrefix(newName, `"`) || strings.HasSuffix(newName, `"`) {
		if len(newName) < 2 || !strings.HasPrefix(newName, `"`) || !strings.HasSuffix(newName, `"`) {
			return "", "new name has unbalanced double quotes"
		}
		logical = newName[1 : len(newName)-1]
	}
	if strings.Contains(logical, `"`) {
		return "", "new name must not contain double quotes"
	}
	if logical == "" {
		return "", "new name must not be empty"
	}
	if logical != strings.TrimSpace(logical) {
		return "", "new name must not start or end with whitespace"
	}
	if n := utf8.RuneCountInString(logical); n > renameMaxNameLen {
		return "", fmt.Sprintf("new name has %d characters; NAV 2017 allows at most %d", n, renameMaxNameLen)
	}
	return logical, ""
}

var renameSystemObjectNames = map[string]bool{
	"REC": true, "XREC": true, "CURRPAGE": true, "CURRREPORT": true, "CURRXMLPORT": true,
	"CODEUNIT": true, "PAGE": true, "REPORT": true, "XMLPORT": true, "QUERY": true,
	"FORM": true, "FILE": true, "DIALOG": true,
}

func renameReservedReason(logical string, sym *semantic.Symbol, objectType string) string {
	switch {
	case cal.IsStatementKeyword(logical), cal.IsDeclKeyword(logical):
		return fmt.Sprintf("%s is a C/AL keyword", logical)
	case renameSystemObjectNames[strings.ToUpper(logical)]:
		return fmt.Sprintf("%s is a system object name", logical)
	case cal.IsGlobalBuiltin(logical), cal.IsZeroArgGlobalBuiltin(logical), cal.IsSystemTriggerName(logical):
		return fmt.Sprintf("%s is a built-in name", logical)
	case sym.Kind == semantic.SymProcedure && objectType == "Table" && cal.IsRecordMethod(logical):
		return fmt.Sprintf("%s is a record method and cannot name a procedure on a table", logical)
	}
	return ""
}

// renameConflict checks that renaming tgt to logical neither collides with an
// existing declaration nor changes which declaration an existing identifier
// resolves to.
func renameConflict(m *semantic.Model, tgt renameTarget, logical string) string {
	sym := tgt.sym
	switch sym.Kind {
	case semantic.SymLocalVar, semantic.SymParam, semantic.SymReturnVar:
		unit := renameOwnerUnit(sym)
		if unit == nil {
			return "the declaring procedure could not be resolved"
		}
		for _, d := range unit.Decls {
			if d != sym && strings.EqualFold(d.Name, logical) {
				return fmt.Sprintf("%s is already declared in procedure %s", d.Name, unit.Name)
			}
		}
		if msg := renameClashRefs([]*semantic.Unit{unit}, sym, logical); msg != "" {
			return msg
		}
		return renameWithConflict(unit, sym, logical)
	}
	if msg := renameObjectNameConflict(m, sym, logical); msg != "" {
		return msg
	}
	for _, u := range m.Units {
		if !renameUnitCallsUnqualified(u, sym) {
			continue
		}
		for _, d := range u.Decls {
			if strings.EqualFold(d.Name, logical) {
				return fmt.Sprintf("%s would shadow the reference to %s in %s", d.Name, sym.Name, u.Name)
			}
		}
	}
	return renameClashRefs(m.Units, sym, logical)
}

func renameOwnerUnit(sym *semantic.Symbol) *semantic.Unit {
	if sym == nil || sym.Scope == nil {
		return nil
	}
	return sym.Scope.Unit
}

func renameObjectNameConflict(m *semantic.Model, sym *semantic.Symbol, logical string) string {
	for _, g := range m.Symbols.Globals {
		if g != sym && strings.EqualFold(g.Name, logical) {
			return fmt.Sprintf("global variable %s already exists", g.Name)
		}
	}
	for _, d := range m.Symbols.DataItems {
		if d != sym && strings.EqualFold(d.Name, logical) {
			return fmt.Sprintf("DataItem %s already exists", d.Name)
		}
	}
	for _, f := range m.Symbols.OwnFields {
		if f != sym && strings.EqualFold(f.Name, logical) {
			return fmt.Sprintf("table field %s already exists", f.Name)
		}
	}
	for _, u := range m.Units {
		if u.Kind == semantic.UnitProcedure && u.Proc != nil && u.Proc != sym.Proc && strings.EqualFold(u.Proc.Name, logical) {
			return fmt.Sprintf("procedure %s already exists", u.Proc.Name)
		}
	}
	return ""
}

// renameClashRefs rejects an unqualified identifier named logical that would
// start binding to the renamed symbol. References already bound to a variable
// declared in their own unit keep resolving to that variable and are allowed.
func renameClashRefs(units []*semantic.Unit, sym *semantic.Symbol, logical string) string {
	for _, u := range units {
		for _, r := range u.References {
			if r.Symbol == sym || r.Receiver != nil || !strings.EqualFold(r.Name, logical) {
				continue
			}
			if r.Symbol != nil && renameIsVarKind(r.Symbol.Kind) && renameOwnerUnit(r.Symbol) == u {
				continue
			}
			return fmt.Sprintf("%s is already used in procedure %s and would capture that reference", r.Name, u.Name)
		}
	}
	return ""
}

func renameIsVarKind(k semantic.SymbolKind) bool {
	return k == semantic.SymLocalVar || k == semantic.SymParam || k == semantic.SymReturnVar
}

func renameUnitCallsUnqualified(u *semantic.Unit, sym *semantic.Symbol) bool {
	for _, r := range u.References {
		if r.Symbol == sym && r.Receiver == nil {
			return true
		}
	}
	return false
}

// renameWithConflict rejects a local rename when a WITH block could make the
// new name ambiguous with a record field or method.
func renameWithConflict(unit *semantic.Unit, sym *semantic.Symbol, logical string) string {
	for _, ws := range unit.WithScopes {
		w := ws.With
		if w == nil || w.Schema == nil {
			continue
		}
		if w.Schema.HasField(logical) || w.Schema.HasProc(logical) {
			return fmt.Sprintf("WITH %s declares %s; the renamed variable would be ambiguous", w.Name, logical)
		}
	}
	for _, r := range unit.References {
		if r.Symbol != sym {
			continue
		}
		for cur := r.Scope; cur != nil && cur != unit.Scope; cur = cur.Parent {
			if cur.Kind == semantic.ScopeWith && cur.With != nil && cur.With.Schema == nil {
				return fmt.Sprintf("%s is used inside WITH on a record of unknown type; the rename cannot be verified", sym.Name)
			}
		}
	}
	return ""
}

// renameOwnSpans collects the declaration and every reference bound to sym in
// the open document. Public procedures also match in-file member calls on the
// same object.
func renameOwnSpans(m *semantic.Model, sym *semantic.Symbol, newText string) []renameSpan {
	var spans []renameSpan
	if sym.NameStart >= 0 && sym.NameEnd > sym.NameStart {
		spans = append(spans, renameSpan{start: sym.NameStart, end: sym.NameEnd, text: newText})
	}
	public := sym.Kind == semantic.SymProcedure && !sym.IsLocal
	objType, objID := m.Symbols.ObjectType, m.Symbols.ObjectID
	for _, r := range m.References {
		if r.Symbol == sym || (public && renameExternalProcRef(r.Symbol, objType, objID, sym.Lower)) {
			spans = append(spans, renameSpan{start: r.Start, end: r.End, text: newText})
		}
	}
	return spans
}

// renameWorkspaceFiles binds every other workspace object that calls the
// public procedure sym through a member access on its exact object identity.
func renameWorkspaceFiles(doc *docSemantic, sym *semantic.Symbol, newText string) []renameFile {
	if doc.WS == nil {
		return nil
	}
	obj := doc.Model.Obj
	var files []renameFile
	for _, e := range doc.WS.Entries() {
		if e == nil || len(e.Raw) == 0 || renameIsSameObject(e, doc) {
			continue
		}
		if !strings.Contains(strings.ToLower(string(e.Raw)), sym.Lower) {
			continue
		}
		m := renameBindEntry(doc, e, doc.WSIdx)
		if m == nil {
			continue
		}
		var spans []renameSpan
		for _, r := range m.References {
			if renameExternalProcRef(r.Symbol, obj.ObjectType, obj.ObjectID, sym.Lower) {
				spans = append(spans, renameSpan{start: r.Start, end: r.End, text: newText})
			}
		}
		if len(spans) == 0 {
			continue
		}
		files = append(files, renameEntryFile(e, spans, doc.Encoding))
	}
	return files
}

func renameExternalProcRef(sym *semantic.Symbol, objectType string, objectID int, lower string) bool {
	return sym != nil && sym.Kind == semantic.SymProcedure && sym.IsExternal && sym.Owner != nil &&
		sym.Owner.TableID == objectID && strings.EqualFold(sym.Owner.ObjectType, objectType) && sym.Lower == lower
}

func renameIsSameObject(e *workspace.Entry, doc *docSemantic) bool {
	obj := doc.Model.Obj
	if e.Key.ID == obj.ObjectID && strings.EqualFold(e.Key.Type, obj.ObjectType) {
		return true
	}
	uri := renameEntryURI(e)
	return uri != "" && CanonicalURI(uri) == CanonicalURI(doc.URI)
}

func renameEntryURI(e *workspace.Entry) string {
	if e.URI == "" && e.Path != "" {
		return PathToFileURI(e.Path)
	}
	return e.URI
}

// renameBindRaw parses and binds one workspace object the same way the open
// document is bound, so offsets are relative to the BOM-stripped layout head.
func renameBindRaw(raw []byte, wsIdx *objectfile.WorkspaceIndex) *semantic.Model {
	parsed, ok := parsedDocForRaw("", string(raw))
	if !ok || parsed.ParseErr != nil || parsed.Obj == nil {
		return nil
	}
	return semantic.Bind(parsed.Obj, wsIdx)
}

// renameBindEntry binds a workspace entry, reusing the parsed-document cache
// for open overlay entries.
func renameBindEntry(doc *docSemantic, e *workspace.Entry, wsIdx *objectfile.WorkspaceIndex) *semantic.Model {
	parsed, ok := parsedEntryForDoc(doc, e)
	if !ok || parsed == nil || parsed.ParseErr != nil || parsed.Obj == nil {
		return nil
	}
	return semantic.Bind(parsed.Obj, wsIdx)
}

func renameEntryFile(e *workspace.Entry, spans []renameSpan, enc PositionEncoding) renameFile {
	text := string(e.Raw)
	bom := 0
	if strings.HasPrefix(text, renameBOM) {
		bom = len(renameBOM)
	}
	conv := NewConverter(text, enc)
	return renameFile{
		uri:   renameEntryURI(e),
		src:   text[bom:],
		spans: spans,
		rng: func(start, end int) Range {
			return Range{
				Start: conv.OffsetToPosition(start + bom),
				End:   conv.OffsetToPosition(end + bom),
			}
		},
	}
}

// renameChanges turns the collected spans into sorted, non-overlapping
// TextEdits per document. Spans that already hold the target text are dropped,
// so a zero-op rename yields no changes.
func renameChanges(files []renameFile) (map[string][]TextEdit, *ResponseError) {
	changes := make(map[string][]TextEdit)
	for _, f := range files {
		sort.SliceStable(f.spans, func(i, j int) bool { return f.spans[i].start < f.spans[j].start })
		var edits []TextEdit
		prevEnd := -1
		for i, sp := range f.spans {
			if i > 0 && sp == f.spans[i-1] {
				continue
			}
			if sp.start < 0 || sp.start < prevEnd || sp.end < sp.start || sp.end > len(f.src) {
				return nil, &ResponseError{Code: CodeInternalError, Message: "rename: inconsistent edit span in " + f.uri}
			}
			prevEnd = sp.end
			if f.src[sp.start:sp.end] == sp.text {
				continue
			}
			edits = append(edits, TextEdit{Range: f.rng(sp.start, sp.end), NewText: sp.text})
		}
		if len(edits) > 0 {
			changes[f.uri] = edits
		}
	}
	return changes, nil
}
