package lsp

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/objectfile"
)

// SymbolKind is an LSP DocumentSymbol kind (SymbolKind enum).
type SymbolKind int

const (
	SymbolKindModule    SymbolKind = 2
	SymbolKindNamespace SymbolKind = 3
	SymbolKindClass     SymbolKind = 5
	SymbolKindMethod    SymbolKind = 6
	SymbolKindProperty  SymbolKind = 7
	SymbolKindField     SymbolKind = 8
	SymbolKindVariable  SymbolKind = 13
	SymbolKindConstant  SymbolKind = 14
	SymbolKindKey       SymbolKind = 20
	SymbolKindEvent     SymbolKind = 24
)

// DocumentSymbolParams is the params of textDocument/documentSymbol.
type DocumentSymbolParams struct {
	TextDocument TextDocumentIdentifier `json:"textDocument"`
}

// DocumentSymbol is one node of the hierarchical documentSymbol result.
type DocumentSymbol struct {
	Name           string           `json:"name"`
	Detail         string           `json:"detail,omitempty"`
	Kind           SymbolKind       `json:"kind"`
	Range          Range            `json:"range"`
	SelectionRange Range            `json:"selectionRange"`
	Children       []DocumentSymbol `json:"children,omitempty"`
}

// registerDocumentSymbols wires the textDocument/documentSymbol handler.
func (s *Server) registerDocumentSymbols() {
	s.HandleRequest("textDocument/documentSymbol", s.handleDocumentSymbol)
}

func (s *Server) handleDocumentSymbol(ctx context.Context, params json.RawMessage) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var p DocumentSymbolParams
	if trimmed := strings.TrimSpace(string(params)); trimmed != "" && trimmed != "null" {
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, &ResponseError{Code: CodeInvalidParams, Message: "invalid documentSymbol params: " + err.Error()}
		}
	}
	if p.TextDocument.URI == "" {
		return nil, &ResponseError{Code: CodeInvalidParams, Message: "documentSymbol: missing textDocument.uri"}
	}
	snap, ok := s.documents.Get(p.TextDocument.URI)
	if !ok {
		return []DocumentSymbol{}, nil
	}
	parsed, ok := s.parsedDocForSnapshot(snap)
	if !ok || parsed == nil || parsed.ParseErr != nil || parsed.Obj == nil {
		return []DocumentSymbol{}, nil
	}
	return buildDocumentSymbolsFromObj(snap.Text, parsed.BOM, parsed.Obj, s.PositionEncoding()), nil
}

// BuildDocumentSymbols builds the documentSymbol hierarchy for one NAV 2017
// C/AL object text. Unparseable text yields an empty, non-nil slice.
// Positions honour enc; byte offsets coming from objectfile (which strips a
// UTF-8 BOM) are shifted back by the BOM width before conversion.
func BuildDocumentSymbols(text string, enc PositionEncoding) []DocumentSymbol {
	parsed, ok := parsedDocForRaw("", text)
	if !ok || parsed.ParseErr != nil || parsed.Obj == nil {
		return []DocumentSymbol{}
	}
	return buildDocumentSymbolsFromObj(text, parsed.BOM, parsed.Obj, enc)
}

func buildDocumentSymbolsFromObj(text string, bom int, obj *objectfile.ObjectFile, enc PositionEncoding) []DocumentSymbol {
	b := &symbolBuilder{
		obj:  obj,
		conv: NewConverter(text, enc),
		bom:  bom,
	}
	root := b.rootSymbol(text)
	for _, sec := range obj.Sections {
		if sec.Name == "RDLDATA" || sec.Name == "WORDLAYOUT" {
			// Raw layout tails are split off before parsing; a non-trailing
			// raw section would be an opaque XML blob, not an outline node.
			continue
		}
		root.Children = append(root.Children, b.sectionSymbol(sec))
	}
	clampDocumentSymbol(&root)
	if root.Children == nil {
		root.Children = []DocumentSymbol{}
	}
	return []DocumentSymbol{root}
}

type symbolBuilder struct {
	obj  *objectfile.ObjectFile
	conv *Converter
	bom  int // byte width of a UTF-8 BOM in the original text (0 or 3)
}

// rng converts stripped-objectfile byte offsets to an LSP Range.
func (b *symbolBuilder) rng(start, end int) Range {
	return Range{
		Start: b.conv.OffsetToPosition(start + b.bom),
		End:   b.conv.OffsetToPosition(end + b.bom),
	}
}

func (b *symbolBuilder) make(name, detail string, kind SymbolKind, start, end, selStart, selEnd int) DocumentSymbol {
	if end < start {
		end = start
	}
	if selEnd < selStart {
		selEnd = selStart
	}
	return DocumentSymbol{
		Name:           name,
		Detail:         detail,
		Kind:           kind,
		Range:          b.rng(start, end),
		SelectionRange: b.rng(selStart, selEnd),
	}
}

func clampPosition(pos, lo, hi Position) Position {
	if posLess(pos, lo) {
		return lo
	}
	if posLess(hi, pos) {
		return hi
	}
	return pos
}

func posLess(a, b Position) bool {
	if a.Line != b.Line {
		return a.Line < b.Line
	}
	return a.Character < b.Character
}

// clampDocumentSymbol defensively enforces, recursively, the LSP invariant
// Range.Start <= SelectionRange.Start <= SelectionRange.End <= Range.End.
func clampDocumentSymbol(sym *DocumentSymbol) {
	if posLess(sym.Range.End, sym.Range.Start) {
		sym.Range.End = sym.Range.Start
	}
	sym.SelectionRange.Start = clampPosition(sym.SelectionRange.Start, sym.Range.Start, sym.Range.End)
	sym.SelectionRange.End = clampPosition(sym.SelectionRange.End, sym.Range.Start, sym.Range.End)
	if posLess(sym.SelectionRange.End, sym.SelectionRange.Start) {
		sym.SelectionRange.End = sym.SelectionRange.Start
	}
	for i := range sym.Children {
		clampDocumentSymbol(&sym.Children[i])
	}
}

func (b *symbolBuilder) rootSymbol(text string) DocumentSymbol {
	name := strings.TrimSpace(fmt.Sprintf("%s %d %s", b.obj.ObjectType, b.obj.ObjectID, b.obj.ObjectName))
	// Selection is the OBJECT header line in the stripped text.
	selStart, selEnd := 0, 0
	raw := b.obj.Raw
	for pos := 0; pos < len(raw); {
		lineEnd := nextLineEndStr(raw, pos)
		line := strings.TrimRight(raw[pos:lineEnd], "\r\n")
		if strings.TrimSpace(line) != "" {
			selStart = pos
			selEnd = pos + len(line)
			break
		}
		pos = lineEnd
	}
	sym := DocumentSymbol{
		Name:           name,
		Kind:           SymbolKindClass,
		Range:          b.rng(0, len(b.obj.Raw)),
		SelectionRange: b.rng(selStart, selEnd),
	}
	// Include a split-off raw layout tail in the root range.
	if len(b.obj.Raw)+b.bom < len(text) {
		sym.Range = Range{Start: sym.Range.Start, End: b.conv.OffsetToPosition(len(text))}
	}
	return sym
}

func nextLineEndStr(s string, pos int) int {
	if pos >= len(s) {
		return len(s)
	}
	if idx := strings.IndexByte(s[pos:], '\n'); idx >= 0 {
		return pos + idx + 1
	}
	return len(s)
}

func (b *symbolBuilder) sectionSymbol(sec objectfile.Section) DocumentSymbol {
	selStart, selEnd := sec.StartOffset, sec.StartOffset+len(sec.Name)
	if lineEnd := nextLineEndStr(b.obj.Raw, sec.StartOffset); lineEnd > sec.StartOffset {
		line := b.obj.Raw[sec.StartOffset:lineEnd]
		if idx := strings.Index(line, sec.Name); idx >= 0 {
			selStart = sec.StartOffset + idx
			selEnd = selStart + len(sec.Name)
		}
	}
	sym := b.make(sec.Name, "", SymbolKindNamespace, sec.StartOffset, sec.EndOffset, selStart, selEnd)
	switch sec.Name {
	case "FIELDS":
		sym.Children = b.fieldSymbols(sec)
	case "KEYS":
		sym.Children = b.keySymbols(sec)
		sym.Children = append(sym.Children, b.sectionTriggerSymbols(sec)...)
	case "CODE":
		sym.Children = b.codeSymbols()
	default:
		sym.Children = b.sectionTriggerSymbols(sec)
	}
	return sym
}

// triggerNameStart returns the stripped offset of an embedded trigger's
// "OnXxx" name, which sits immediately before '=' and the VAR/BEGIN body.
func triggerNameStart(raw string, tr objectfile.TriggerBlock) int {
	cand := tr.StartOffset - len(tr.Name) - 1
	if cand >= 0 && tr.StartOffset <= len(raw) &&
		raw[cand:tr.StartOffset-1] == tr.Name && raw[tr.StartOffset-1] == '=' {
		return cand
	}
	return tr.StartOffset
}

func (b *symbolBuilder) triggerSymbol(tr objectfile.TriggerBlock) DocumentSymbol {
	nameStart := triggerNameStart(b.obj.Raw, tr)
	detail := tr.SectionName
	return b.make(tr.Name, detail, SymbolKindEvent, nameStart, tr.EndOffset, nameStart, nameStart+len(tr.Name))
}

func (b *symbolBuilder) triggersInSection(sec objectfile.Section) []objectfile.TriggerBlock {
	var out []objectfile.TriggerBlock
	for _, tr := range b.obj.Triggers {
		if tr.StartOffset >= sec.BodyStart && tr.StartOffset < sec.BodyEnd {
			out = append(out, tr)
		}
	}
	return out
}

func (b *symbolBuilder) sectionTriggerSymbols(sec objectfile.Section) []DocumentSymbol {
	var out []DocumentSymbol
	for _, tr := range b.triggersInSection(sec) {
		out = append(out, b.triggerSymbol(tr))
	}
	return out
}

// --- entry extraction helpers (mirroring objectfile's private scanners) ---

type braceEntry struct {
	outerStart, outerEnd int // relative to section body; outerEnd is after '}'
	innerStart           int // after '{'
}

type partSpan struct {
	text  string
	start int // relative to entry inner text
}

func maskedSectionBody(obj *objectfile.ObjectFile, sec objectfile.Section) string {
	body := obj.Raw[sec.BodyStart:sec.BodyEnd]
	if len(obj.Triggers) == 0 {
		return body
	}
	buf := []byte(body)
	for _, tr := range obj.Triggers {
		s := tr.StartOffset - sec.BodyStart
		e := tr.EndOffset - sec.BodyStart
		if e <= 0 || s >= len(buf) {
			continue
		}
		if s < 0 {
			s = 0
		}
		if e > len(buf) {
			e = len(buf)
		}
		for k := s; k < e; k++ {
			if buf[k] != '\n' && buf[k] != '\r' {
				buf[k] = ' '
			}
		}
	}
	return string(buf)
}

func extractBraceEntries(body string) []braceEntry {
	var entries []braceEntry
	n := len(body)
	i := 0
	for i < n {
		if body[i] != '{' {
			i++
			continue
		}
		outerStart := i
		start := i + 1
		depth := 1
		inSingle := false
		inDouble := false
		bracketDepth := 0
		i++
		for i < n && depth > 0 {
			ch := body[i]
			if inSingle {
				if ch == '\'' {
					if i+1 < n && body[i+1] == '\'' {
						i += 2
						continue
					}
					inSingle = false
				}
				i++
				continue
			}
			if inDouble {
				if ch == '"' {
					if i+1 < n && body[i+1] == '"' {
						i += 2
						continue
					}
					inDouble = false
				}
				i++
				continue
			}
			switch ch {
			case '\'':
				inSingle = true
			case '"':
				inDouble = true
			case '[':
				bracketDepth++
			case ']':
				if bracketDepth > 0 {
					bracketDepth--
				}
			case '{':
				if bracketDepth == 0 {
					depth++
				}
			case '}':
				if bracketDepth == 0 {
					depth--
					if depth == 0 {
						entries = append(entries, braceEntry{outerStart: outerStart, outerEnd: i + 1, innerStart: start})
					}
				}
			}
			i++
		}
	}
	return entries
}

func splitEntryParts(entry string) []partSpan {
	var parts []partSpan
	n := len(entry)
	start := 0
	inSingle := false
	inDouble := false
	bracketDepth := 0
	parenDepth := 0
	for i := 0; i < n; i++ {
		ch := entry[i]
		if inSingle {
			if ch == '\'' {
				if i+1 < n && entry[i+1] == '\'' {
					i++
					continue
				}
				inSingle = false
			}
			continue
		}
		if inDouble {
			if ch == '"' {
				if i+1 < n && entry[i+1] == '"' {
					i++
					continue
				}
				inDouble = false
			}
			continue
		}
		switch ch {
		case '\'':
			inSingle = true
		case '"':
			inDouble = true
		case '[':
			bracketDepth++
		case ']':
			if bracketDepth > 0 {
				bracketDepth--
			}
		case '(':
			parenDepth++
		case ')':
			if parenDepth > 0 {
				parenDepth--
			}
		case ';':
			if bracketDepth == 0 && parenDepth == 0 {
				parts = append(parts, partSpan{text: entry[start:i], start: start})
				start = i + 1
			}
		}
	}
	parts = append(parts, partSpan{text: entry[start:], start: start})
	return parts
}

func trimmedSpan(part partSpan, base int) (string, int, int) {
	trimmed := strings.TrimSpace(part.text)
	lead := len(part.text) - len(strings.TrimLeft(part.text, " \t\r\n"))
	s := base + part.start + lead
	return trimmed, s, s + len(trimmed)
}

func cleanIdent(name string) string {
	name = strings.TrimSpace(name)
	if len(name) >= 2 && name[0] == '"' && name[len(name)-1] == '"' {
		return strings.ReplaceAll(name[1:len(name)-1], `""`, `"`)
	}
	return name
}

func (b *symbolBuilder) fieldSymbols(sec objectfile.Section) []DocumentSymbol {
	body := maskedSectionBody(b.obj, sec)
	entries := extractBraceEntries(body)
	triggers := b.triggersInSection(sec)
	consumed := make([]bool, len(triggers))
	var out []DocumentSymbol
	fieldIdx := 0
	for _, e := range entries {
		inner := body[e.innerStart : e.outerEnd-1]
		parts := splitEntryParts(inner)
		if len(parts) < 4 {
			continue
		}
		id, err := strconv.Atoi(strings.TrimSpace(parts[0].text))
		if err != nil {
			continue
		}
		rawName := strings.TrimSpace(parts[2].text)
		if rawName == "" {
			continue
		}
		entryStart := sec.BodyStart + e.outerStart
		entryEnd := sec.BodyStart + e.outerEnd
		_, nameSelStart, nameSelEnd := trimmedSpan(parts[2], sec.BodyStart+e.innerStart)
		name := cleanIdent(rawName)
		detail := ""
		// Prefer the authoritative TableField parsed by objectfile.
		var tf *objectfile.TableField
		for i := fieldIdx; i < len(b.obj.TableFields); i++ {
			if b.obj.TableFields[i].ID == id && cleanIdent(b.obj.TableFields[i].Name) == name {
				tf = &b.obj.TableFields[i]
				fieldIdx = i + 1
				break
			}
		}
		if tf == nil {
			for i := range b.obj.TableFields {
				if b.obj.TableFields[i].ID == id {
					tf = &b.obj.TableFields[i]
					break
				}
			}
		}
		if tf != nil {
			if tf.Name != "" {
				name = cleanIdent(tf.Name)
			}
			detail = fieldDetail(*tf)
		} else {
			detail = fmt.Sprintf("#%d %s", id, strings.TrimSpace(parts[3].text))
			for _, p := range parts[4:] {
				if eq := strings.IndexByte(p.text, '='); eq >= 0 && strings.EqualFold(strings.TrimSpace(p.text[:eq]), "FieldClass") {
					if fc := strings.TrimSpace(p.text[eq+1:]); fc != "" && !strings.EqualFold(fc, "Normal") {
						detail += " (" + fc + ")"
					}
				}
			}
		}
		sym := b.make(name, detail, SymbolKindField, entryStart, entryEnd, nameSelStart, nameSelEnd)
		for ti, tr := range triggers {
			if consumed[ti] {
				continue
			}
			ns := triggerNameStart(b.obj.Raw, tr)
			if tr.StartOffset >= entryStart && tr.StartOffset < entryEnd || ns >= entryStart && ns < entryEnd {
				sym.Children = append(sym.Children, b.triggerSymbol(tr))
				consumed[ti] = true
			}
		}
		out = append(out, sym)
	}
	for ti, tr := range triggers {
		if !consumed[ti] {
			out = append(out, b.triggerSymbol(tr))
		}
	}
	return out
}

func fieldDetail(tf objectfile.TableField) string {
	typ := tf.DataType
	if typ == "" {
		typ = tf.BaseType
	}
	d := fmt.Sprintf("#%d %s", tf.ID, typ)
	if tf.FieldClass != "" && !strings.EqualFold(tf.FieldClass, "Normal") {
		d += " (" + tf.FieldClass + ")"
	}
	return strings.TrimSpace(d)
}

func splitCommaNames(s string) []string {
	var names []string
	start := 0
	inDouble := false
	emit := func(raw string) {
		if n := cleanIdent(raw); n != "" {
			names = append(names, n)
		}
	}
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if inDouble {
			if ch == '"' {
				if i+1 < len(s) && s[i+1] == '"' {
					i++
					continue
				}
				inDouble = false
			}
			continue
		}
		if ch == '"' {
			inDouble = true
		} else if ch == ',' {
			emit(s[start:i])
			start = i + 1
		}
	}
	emit(s[start:])
	return names
}

func (b *symbolBuilder) keySymbols(sec objectfile.Section) []DocumentSymbol {
	body := maskedSectionBody(b.obj, sec)
	entries := extractBraceEntries(body)
	var out []DocumentSymbol
	for idx, e := range entries {
		inner := body[e.innerStart : e.outerEnd-1]
		parts := splitEntryParts(inner)
		entryStart := sec.BodyStart + e.outerStart
		entryEnd := sec.BodyStart + e.outerEnd
		name := fmt.Sprintf("Key %d", idx+1)
		selStart, selEnd := entryStart+1, entryStart+1
		var detailParts []string
		if len(parts) >= 2 {
			if fieldsText, s, en := trimmedSpan(parts[1], sec.BodyStart+e.innerStart); fieldsText != "" {
				if fields := splitCommaNames(fieldsText); len(fields) > 0 {
					name = strings.Join(fields, ", ")
				} else {
					name = fieldsText
				}
				selStart, selEnd = s, en
			}
			for _, p := range parts[2:] {
				if t := strings.TrimSpace(p.text); t != "" {
					detailParts = append(detailParts, t)
				}
			}
		} else if len(parts) == 1 {
			if t := strings.TrimSpace(parts[0].text); t != "" {
				name = "Key " + t
			}
		}
		out = append(out, b.make(name, strings.Join(detailParts, "; "), SymbolKindKey, entryStart, entryEnd, selStart, selEnd))
	}
	return out
}

// --- CODE section ---

func collapseSpace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func (b *symbolBuilder) varSectionSymbol(vs *cal.VarSection, base int) (DocumentSymbol, bool) {
	if vs == nil || len(vs.Decls) == 0 {
		return DocumentSymbol{}, false
	}
	sym := b.make("VAR", "", SymbolKindNamespace, base+vs.StartOffset, base+vs.EndOffset,
		base+vs.VarWordPos, base+vs.VarWordPos+len("VAR"))
	for _, vd := range vs.Decls {
		if vd == nil {
			continue
		}
		name := cleanIdent(vd.Name)
		if name == "" {
			name = cleanIdent(vd.RawName)
		}
		if name == "" {
			continue
		}
		kind := SymbolKindVariable
		if vd.IsTextConst || strings.EqualFold(vd.BaseType, "TextConst") {
			kind = SymbolKindConstant
		}
		selStart, selEnd := vd.NameStart, vd.NameEnd
		if selEnd <= selStart {
			selStart, selEnd = vd.StartOffset, vd.StartOffset+len(vd.RawName)
		}
		// VarDecl EndOffset runs past the line terminator; trim it so the
		// range ends at the declaration text on its own line.
		end := vd.EndOffset
		codeRaw := ""
		if b.obj.Code != nil {
			codeRaw = b.obj.Code.Raw
		}
		for end > vd.StartOffset && end-1 >= 0 && end-1 < len(codeRaw) && (codeRaw[end-1] == '\n' || codeRaw[end-1] == '\r') {
			end--
		}
		sym.Children = append(sym.Children, b.make(name, collapseSpace(vd.TypeText), kind,
			base+vd.StartOffset, base+end, base+selStart, base+selEnd))
	}
	if len(sym.Children) == 0 {
		return DocumentSymbol{}, false
	}
	return sym, true
}

func procDetail(p *cal.ProcDecl) string {
	var parts []string
	if p.IsLocal {
		parts = append(parts, "LOCAL")
	}
	if p.IsEvent {
		parts = append(parts, "EVENT")
	}
	for _, a := range p.Attributes {
		if a.Name != "" {
			parts = append(parts, "["+a.Name+"]")
		}
	}
	if p.ReturnVar != nil {
		if rt := collapseSpace(p.ReturnVar.TypeText); rt != "" {
			parts = append(parts, ": "+rt)
		}
	}
	return strings.Join(parts, " ")
}

func (b *symbolBuilder) codeSymbols() []DocumentSymbol {
	if b.obj.Code == nil {
		return nil
	}
	cs := b.obj.CodeSection()
	if cs == nil {
		return nil
	}
	base := b.obj.Code.StartOffset
	var out []DocumentSymbol
	if vs, ok := b.varSectionSymbol(cs.GlobalVars, base); ok {
		out = append(out, vs)
	}
	for _, proc := range cs.Procedures {
		if proc == nil || proc.Name == "" {
			continue
		}
		kind := SymbolKindMethod
		if proc.IsEventPublisher() || proc.IsEventSubscriber() || proc.IsEvent {
			kind = SymbolKindEvent
		}
		start := proc.StartOffset
		if start <= 0 && proc.HeaderStart > 0 {
			start = proc.HeaderStart
		}
		end := proc.EndOffset
		if end <= start {
			end = proc.HeaderEnd
		}
		if end <= start {
			end = proc.NameEnd
		}
		sym := b.make(cleanIdent(proc.Name), procDetail(proc), kind, base+start, base+end, base+proc.NameStart, base+proc.NameEnd)
		// Local VAR blocks nest under their procedure (this is where e.g. a
		// local TextConst becomes a SymbolKindConstant in the outline).
		if vs, ok := b.varSectionSymbol(proc.LocalVars, base); ok {
			sym.Children = append(sym.Children, vs)
		}
		out = append(out, sym)
	}
	return out
}
