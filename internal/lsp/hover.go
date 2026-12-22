package lsp

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/objectfile"
	"prereviewcal/internal/semantic"
)

// registerHover wires the textDocument/hover handler.
func (s *Server) registerHover() {
	s.HandleRequest("textDocument/hover", s.handleHover)
}

func (s *Server) handleHover(ctx context.Context, params json.RawMessage) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var p HoverParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, &ResponseError{Code: CodeInvalidParams, Message: "invalid hover params: " + err.Error()}
	}
	doc, ok := s.semanticForURI(p.TextDocument.URI)
	if !ok || doc == nil || doc.Model == nil {
		return nil, nil
	}
	offset := doc.OffsetAt(p.Position)
	hv := hoverResolveAt(doc, offset)
	if hv == nil {
		return nil, nil
	}
	return hv, nil
}

// hoverResolveAt resolves the hover target at a byte offset in doc.Raw.
func hoverResolveAt(doc *docSemantic, offset int) *Hover {
	if doc == nil || doc.Model == nil {
		return nil
	}
	if hv, handled := hoverKeyFieldAt(doc, offset); handled {
		return hv
	}
	for _, off := range hoverOffsetCandidates(doc.Raw, offset) {
		if sym := doc.Model.DeclarationAt(off); sym != nil {
			if hv := hoverForSymbol(doc, sym, nil); hv != nil {
				return hv
			}
		}
		ref := doc.Model.ReferenceAt(off)
		if key, ok := recordGetKey(ref); ok {
			return hoverMakeHover(doc, key.hover(), ref.Start, ref.End)
		}
		if ref != nil && ref.Symbol != nil {
			if ref.Symbol.Kind == semantic.SymSystemObject {
				if hv := hoverObjectRefAt(doc, off); hv != nil {
					return hv
				}
			}
			if hv := hoverForSymbol(doc, ref.Symbol, ref); hv != nil {
				return hv
			}
		}
		if hv := hoverObjectRefAt(doc, off); hv != nil {
			return hv
		}
	}
	return nil
}

// hoverOffsetCandidates returns the offset to try first, plus the
// end-boundary fallback (cursor just after the token) when applicable.
func hoverOffsetCandidates(raw string, offset int) []int {
	if offset < 0 {
		offset = 0
	}
	if offset > len(raw) {
		offset = len(raw)
	}
	cands := []int{offset}
	if offset == 0 || offset > len(raw) {
		return cands
	}
	atIdent := false
	if offset < len(raw) {
		if raw[offset] == '"' {
			atIdent = true
		} else if r, _ := utf8.DecodeRuneInString(raw[offset:]); hoverIsIdentRune(r) {
			atIdent = true
		}
	}
	if atIdent {
		return cands
	}
	prevRune, prevSize := utf8.DecodeLastRuneInString(raw[:offset])
	if prevSize > 0 && (hoverIsIdentRune(prevRune) || raw[offset-1] == '"') {
		cand := offset - prevSize
		if cand < offset {
			cands = append(cands, cand)
		}
	}
	return cands
}

func hoverIsIdentRune(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r)
}

func hoverForSymbol(doc *docSemantic, sym *semantic.Symbol, ref *semantic.Reference) *Hover {
	if sym == nil {
		return nil
	}
	var value string
	switch sym.Kind {
	case semantic.SymLocalVar, semantic.SymGlobalVar, semantic.SymParam, semantic.SymReturnVar:
		value = hoverFormatVar(doc, sym)
	case semantic.SymField:
		value = hoverFormatField(doc, sym)
	case semantic.SymProcedure:
		value = hoverFormatProc(doc, sym)
	case semantic.SymOptionValue:
		value = hoverFormatOptionValue(doc, sym, ref)
	case semantic.SymImplicitRecord:
		value = hoverFormatRecordLike(doc, sym, "implicit record")
	case semantic.SymDataItem:
		value = hoverFormatRecordLike(doc, sym, "data item")
	case semantic.SymSystemObject:
		value = hoverFormatSystemObject(sym)
	default:
		return nil
	}
	if value == "" {
		return nil
	}
	start, end := -1, -1
	if ref != nil {
		start, end = ref.Start, ref.End
	} else if sym.NameStart >= 0 && sym.NameEnd > sym.NameStart {
		start, end = sym.NameStart, sym.NameEnd
	} else {
		return nil
	}
	return hoverMakeHover(doc, value, start, end)
}

func hoverMakeHover(doc *docSemantic, value string, start, end int) *Hover {
	if value == "" || start < 0 || end <= start {
		return nil
	}
	rng := doc.RangeForSpan(start, end)
	return &Hover{
		Contents: MarkupContent{Kind: MarkupKindMarkdown, Value: value},
		Range:    &rng,
	}
}

func hoverCodeBlock(lines ...string) string {
	var b strings.Builder
	b.WriteString("```cal\n")
	for _, l := range lines {
		b.WriteString(l)
		b.WriteString("\n")
	}
	b.WriteString("```\n")
	return b.String()
}

// --- variable / parameter / return value formatting ---

func hoverVarKindLabel(sym *semantic.Symbol) string {
	switch sym.Kind {
	case semantic.SymGlobalVar:
		return "global var"
	case semantic.SymParam:
		if sym.IsVarParam {
			return "VAR parameter"
		}
		return "parameter"
	case semantic.SymReturnVar:
		return "return value"
	case semantic.SymLocalVar:
		return "local var"
	default:
		return "variable"
	}
}

func hoverIsTextConstSym(sym *semantic.Symbol) bool {
	if sym == nil {
		return false
	}
	if sym.Decl != nil && hoverIsTextConstDecl(sym.Decl) {
		return true
	}
	if strings.EqualFold(sym.Type.BaseType, "TextConst") {
		return true
	}
	return false
}

func hoverIsTextConstDecl(vd *cal.VarDecl) bool {
	if vd == nil {
		return false
	}
	if vd.IsTextConst || strings.EqualFold(vd.BaseType, "TextConst") {
		return true
	}
	tt := strings.TrimSpace(vd.TypeText)
	if len(tt) >= len("TextConst") && strings.EqualFold(tt[:len("TextConst")], "TextConst") {
		rest := tt[len("TextConst"):]
		if rest == "" || rest[0] == ' ' || rest[0] == '\t' || rest[0] == '\'' || rest[0] == '"' {
			return true
		}
	}
	return false
}

// NAV exports an Option list as the entire type literal, optionally after
// ARRAY [...] OF. Match the whole type to exclude quoted TextConst/interop data.
var hoverOptionTypeRE = regexp.MustCompile(`(?i)^(?:(ARRAY\s*\[\s*\d+(?:\s*,\s*\d+)*\s*\]\s*OF)\s*)?(?:Option\s*)?('(?:[^']|'')*')$`)

func hoverVarType(doc *docSemantic, sym *semantic.Symbol) (string, []string) {
	if hoverIsTextConstSym(sym) {
		return "TextConst", nil
	}
	if sym.Decl != nil {
		if m := hoverOptionTypeRE.FindStringSubmatch(strings.TrimSpace(sym.Decl.TypeText)); m != nil {
			typ := "Option"
			if m[1] != "" {
				typ = collapseSpace(m[1]) + " Option"
			}
			return typ, hoverSplitOptionStringPreserve(hoverUnquoteCALString(m[2]))
		}
		return hoverDeclTypeString(doc, sym.Decl), nil
	}
	return hoverTypeString(doc, sym.Type), nil
}

func hoverFormatVar(doc *docSemantic, sym *semantic.Symbol) string {
	typeStr, options := hoverVarType(doc, sym)
	idStr := ""
	if sym.Decl != nil && sym.Decl.ID != "" {
		idStr = "@" + sym.Decl.ID
	}
	prefix := ""
	if sym.IsVarParam {
		prefix = "VAR "
	}
	header := prefix + cal.FormatIdent(sym.Name, false) + idStr + " : " + typeStr
	kind := hoverVarKindLabel(sym)
	var b strings.Builder
	b.WriteString(hoverCodeBlock(header))
	if unit := hoverVarScopeUnit(sym); unit != "" {
		b.WriteString(fmt.Sprintf("**%s** · `%s`\n", kind, unit))
	} else {
		b.WriteString(fmt.Sprintf("**%s**\n", kind))
	}
	if hoverIsTextConstSym(sym) {
		entries := hoverParseTextConstEntries(hoverTextConstSource(doc, sym))
		if len(entries) == 0 && doc != nil && sym.DeclStart >= 0 && sym.DeclStart < len(doc.Raw) {
			// The declaration span may end before a multiline string value;
			// retry with a bounded slice of the following source.
			end := sym.DeclStart + 8192
			if end > len(doc.Raw) {
				end = len(doc.Raw)
			}
			entries = hoverParseTextConstEntries(doc.Raw[sym.DeclStart:end])
		}
		if len(entries) > 0 {
			b.WriteString("\nTextConst entries:\n")
			for _, e := range entries {
				b.WriteString(fmt.Sprintf("- `%s`: %s\n", e.Lang, e.Text))
			}
		}
	} else if len(options) > 0 {
		b.WriteString("\n")
		hoverWriteOptionValues(&b, options)
	}
	return strings.TrimRight(b.String(), "\n")
}

// hoverVarScopeUnit returns the name of the procedure that declares a local
// variable, parameter or return value; empty for globals.
func hoverVarScopeUnit(sym *semantic.Symbol) string {
	switch sym.Kind {
	case semantic.SymLocalVar, semantic.SymParam, semantic.SymReturnVar:
	default:
		return ""
	}
	if sym.Scope == nil || sym.Scope.Unit == nil {
		return ""
	}
	return strings.TrimSpace(sym.Scope.Unit.Name)
}

func hoverTextConstSource(doc *docSemantic, sym *semantic.Symbol) string {
	if doc != nil && sym != nil && sym.DeclStart >= 0 && sym.DeclEnd > sym.DeclStart && sym.DeclEnd <= len(doc.Raw) {
		return doc.Raw[sym.DeclStart:sym.DeclEnd]
	}
	if sym != nil && sym.Decl != nil {
		if sym.Decl.TypeText != "" {
			return sym.Decl.TypeText
		}
		return sym.Decl.DeclText
	}
	return ""
}

type hoverTextConstEntry struct {
	Lang string
	Text string
}

// hoverParseTextConstEntries parses both TextConst forms:
//
//	TextConst 'ENU=...;RUS=...'   (NAV export, entries inside one string)
//	TextConst ENU='...',RUS='...' (pair list)
func hoverParseTextConstEntries(src string) []hoverTextConstEntry {
	if strings.TrimSpace(src) == "" {
		return nil
	}
	toks := hoverSignificantTokens(src)
	start := -1
	for i, t := range toks {
		if t.IsWord("TextConst") {
			start = i
			break
		}
	}
	if start < 0 {
		return nil
	}
	i := start + 1
	if i >= len(toks) {
		return nil
	}
	// Single-string form. Prefer a manual scan of the raw source: the
	// lexer may end an unterminated-at-newline string token early, while
	// TextConst values can legitimately span multiple lines.
	if inner, ok := hoverScanTextConstString(src); ok {
		return hoverParseTextConstStringBody(inner)
	}
	if toks[i].Kind == cal.TokString {
		inner := hoverUnquoteCALString(toks[i].Text)
		return hoverParseTextConstStringBody(inner)
	}
	// Pair-list form: LANG = 'text' [, LANG = 'text'] ...
	var out []hoverTextConstEntry
	for i+2 < len(toks) {
		if toks[i].Kind != cal.TokIdent && toks[i].Kind != cal.TokQuotedIdent {
			break
		}
		if toks[i+1].Kind != cal.TokEQ {
			break
		}
		if toks[i+2].Kind != cal.TokString {
			// Unquoted value: consume up to ',' or ';'.
			j := i + 2
			var sb strings.Builder
			for j < len(toks) && toks[j].Kind != cal.TokComma && toks[j].Kind != cal.TokSemi {
				sb.WriteString(toks[j].Text)
				j++
			}
			out = append(out, hoverTextConstEntry{Lang: toks[i].IdentName(), Text: strings.TrimSpace(sb.String())})
			i = j
		} else {
			out = append(out, hoverTextConstEntry{Lang: toks[i].IdentName(), Text: hoverUnquoteCALString(toks[i+2].Text)})
			i += 3
		}
		if i < len(toks) && (toks[i].Kind == cal.TokComma || toks[i].Kind == cal.TokSemi) {
			i++
			continue
		}
		break
	}
	return out
}

// hoverScanTextConstString finds the TextConst keyword in src and, when a
// single-quoted string follows, scans it (honoring ” escapes and embedded
// newlines) returning the unescaped inner text.
func hoverScanTextConstString(src string) (string, bool) {
	lower := strings.ToLower(src)
	idx := strings.Index(lower, "textconst")
	if idx < 0 {
		return "", false
	}
	rest := src[idx+len("textconst"):]
	rest = strings.TrimLeft(rest, " \t\r\n")
	if len(rest) == 0 || rest[0] != '\'' {
		return "", false
	}
	var sb strings.Builder
	for i := 1; i < len(rest); i++ {
		c := rest[i]
		if c == '\'' {
			if i+1 < len(rest) && rest[i+1] == '\'' {
				sb.WriteByte('\'')
				i++
				continue
			}
			return sb.String(), true
		}
		sb.WriteByte(c)
	}
	return "", false
}

func hoverUnquoteCALString(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && s[0] == '\'' && s[len(s)-1] == '\'' {
		return strings.ReplaceAll(s[1:len(s)-1], "''", "'")
	}
	return s
}

// hoverParseTextConstStringBody parses LANG=value;LANG="quoted;value" bodies.
func hoverParseTextConstStringBody(inner string) []hoverTextConstEntry {
	var out []hoverTextConstEntry
	pos := 0
	n := len(inner)
	for pos < n {
		for pos < n && (inner[pos] == ';' || inner[pos] == ' ' || inner[pos] == '\t' || inner[pos] == '\r' || inner[pos] == '\n') {
			pos++
		}
		if pos >= n {
			break
		}
		eq := strings.IndexByte(inner[pos:], '=')
		if eq < 0 {
			break
		}
		lang := strings.TrimSpace(inner[pos : pos+eq])
		if lang == "" || strings.ContainsAny(lang, ";'\"") {
			break
		}
		pos += eq + 1
		for pos < n && (inner[pos] == ' ' || inner[pos] == '\t') {
			pos++
		}
		var val string
		if pos < n && inner[pos] == '"' {
			var sb strings.Builder
			pos++
			for pos < n {
				c := inner[pos]
				if c == '"' {
					if pos+1 < n && inner[pos+1] == '"' {
						sb.WriteByte('"')
						pos += 2
						continue
					}
					pos++
					break
				}
				sb.WriteByte(c)
				pos++
			}
			val = sb.String()
		} else {
			startVal := pos
			endVal := n
			for j := pos; j < n; j++ {
				if inner[j] == ';' && hoverTextConstNextIsEntry(inner, j+1) {
					endVal = j
					break
				}
			}
			val = strings.TrimSpace(inner[startVal:endVal])
			if strings.Contains(val, "\n") {
				val = strings.Join(strings.Fields(val), " ")
			}
			pos = endVal
		}
		if !strings.HasPrefix(lang, "@@@") {
			out = append(out, hoverTextConstEntry{Lang: lang, Text: val})
		}
	}
	return out
}

// hoverTextConstNextIsEntry reports whether the text after pos looks like
// the start of another LANG= entry (or the end of the string).
func hoverTextConstNextIsEntry(s string, pos int) bool {
	for pos < len(s) && (s[pos] == ' ' || s[pos] == '\t' || s[pos] == '\r' || s[pos] == '\n') {
		pos++
	}
	if pos >= len(s) {
		return true
	}
	for pos < len(s) {
		c := s[pos]
		if c == '=' {
			return pos > 0
		}
		if c == ';' || c == '\'' || c == '"' || c == ',' {
			return false
		}
		pos++
	}
	return false
}

// Inside KEYS only the field under the cursor is a hover target. Do not
// fall back to a preceding identifier on commas or in column padding.
func hoverKeyFieldAt(doc *docSemantic, offset int) (*Hover, bool) {
	if doc.Obj == nil || !strings.EqualFold(doc.Obj.ObjectType, "Table") {
		return nil, false
	}
	sec, ok := compSectionAt(doc.Obj, offset)
	if !ok || !strings.EqualFold(sec.Name, "KEYS") {
		return nil, false
	}
	if sec.BodyStart < 0 || sec.BodyEnd > len(doc.Raw) {
		return nil, true
	}
	body := doc.Raw[sec.BodyStart:sec.BodyEnd]
	pos := offset - sec.BodyStart
	for _, field := range objectfile.ExtractKeyFieldSpans(body) {
		if pos < field.Start || pos >= field.End {
			continue
		}
		syms := doc.Model.Symbols
		sym := syms.LookupOwnField(strings.ToLower(field.Name))
		if sym == nil {
			// FIELDS can retain quotes in the declaration. Normalize only
			// the display copy so the shared semantic model stays unchanged.
			sym = syms.LookupOwnField(strings.ToLower(hoverQuotedName(field.Name)))
			if sym == nil {
				return nil, true
			}
			display := *sym
			display.Name = cleanIdent(sym.Name)
			sym = &display
		}
		return hoverMakeHover(doc, hoverFormatField(doc, sym),
			sec.BodyStart+field.Start, sec.BodyStart+field.End), true
	}
	return nil, true
}

// --- table field formatting ---

func hoverFieldSchema(doc *docSemantic, sym *semantic.Symbol) *objectfile.TableSchema {
	if sym != nil && sym.Owner != nil {
		return sym.Owner
	}
	if sym != nil && sym.Type.Schema != nil {
		return sym.Type.Schema
	}
	if doc != nil && doc.Model != nil && doc.Model.Symbols != nil {
		return doc.Model.Symbols.ObjectSchema
	}
	return nil
}

func hoverSchemaDisplayType(schema *objectfile.TableSchema) string {
	if schema != nil && schema.ObjectType != "" {
		return schema.ObjectType
	}
	return "Table"
}

func hoverFieldTypeString(tf *objectfile.TableField, t semantic.Type) string {
	if tf != nil {
		base := tf.BaseType
		length := tf.Length
		if base == "" {
			base, length = objectfile.ParseFieldDataType(tf.DataType)
		}
		if base != "" {
			if (strings.EqualFold(base, "Code") || strings.EqualFold(base, "Text")) && length > 0 {
				return fmt.Sprintf("%s[%d]", base, length)
			}
			return base
		}
	}
	if t.Known() {
		if (strings.EqualFold(t.BaseType, "Code") || strings.EqualFold(t.BaseType, "Text")) && t.Length > 0 {
			return fmt.Sprintf("%s[%d]", t.BaseType, t.Length)
		}
		return t.BaseType
	}
	return ""
}

func hoverFormatField(doc *docSemantic, sym *semantic.Symbol) string {
	schema := hoverFieldSchema(doc, sym)
	tf := sym.Type.Field
	typeStr := hoverFieldTypeString(tf, sym.Type)
	if typeStr == "" {
		typeStr = hoverTypeString(doc, sym.Type)
	}
	header := cal.FormatIdent(sym.Name, false) + " : " + typeStr
	var b strings.Builder
	b.WriteString(hoverCodeBlock(header))
	ownerDisp := ""
	if schema != nil {
		ownerDisp = hoverObjectDisplay(doc, hoverSchemaDisplayType(schema), schema.TableID, schema.TableName)
	}
	if ownerDisp != "" {
		b.WriteString(fmt.Sprintf("**table field** · `%s`\n", ownerDisp))
	} else {
		b.WriteString("**table field**\n")
	}
	var meta strings.Builder
	if tf != nil && tf.ID > 0 {
		meta.WriteString(fmt.Sprintf("- Field ID: %d\n", tf.ID))
	}
	if tf != nil && tf.FieldClass != "" && !strings.EqualFold(tf.FieldClass, "Normal") {
		meta.WriteString(fmt.Sprintf("- FieldClass: %s\n", tf.FieldClass))
	}
	if vals := hoverOptionListForField(doc, schema, sym); len(vals) > 0 {
		hoverWriteOptionValues(&meta, vals)
	}
	if tf != nil && tf.TableRelation != nil {
		meta.WriteString(fmt.Sprintf("- TableRelation: %s\n", hoverTableRelationString(doc, tf.TableRelation)))
	}
	if meta.Len() > 0 {
		b.WriteString("\n")
		b.WriteString(meta.String())
	}
	return strings.TrimRight(b.String(), "\n")
}

func hoverOptionDisplayValue(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return "(empty)"
	}
	return v
}

// hoverWriteOptionValues writes the shared "- Option values:" block used by
// table fields and Option-typed variables/parameters/return values.
func hoverWriteOptionValues(b *strings.Builder, vals []string) {
	b.WriteString("- Option values:\n")
	for i, v := range vals {
		b.WriteString(fmt.Sprintf("  - `%d = %s`\n", i, hoverOptionDisplayValue(v)))
	}
}

func hoverTableRelationString(doc *docSemantic, rel *objectfile.TableRelation) string {
	if rel == nil {
		return ""
	}
	disp := ""
	switch {
	case rel.TargetTableID > 0:
		disp = hoverObjectDisplay(doc, "Table", rel.TargetTableID, "")
	case rel.TargetTableName != "":
		disp = "Table " + hoverQuotedName(rel.TargetTableName)
	default:
		disp = rel.Raw
	}
	if rel.TargetFieldName != "" && (rel.TargetTableID > 0 || rel.TargetTableName != "") {
		disp += "." + hoverQuotedName(rel.TargetFieldName)
	}
	if rel.Conditional || !rel.Valid {
		if rel.Raw != "" && rel.Raw != disp {
			disp += " (" + rel.Raw + ")"
		}
	}
	return disp
}

// hoverOptionListForField returns option values preserving empty entries
// (reparsed from the raw OptionString when possible).
func hoverOptionListForField(doc *docSemantic, schema *objectfile.TableSchema, sym *semantic.Symbol) []string {
	if vals, ok := hoverRawOptionValues(doc, schema, sym.Name); ok && len(vals) > 0 {
		return vals
	}
	if len(sym.Type.OptionValues) > 0 {
		out := make([]string, len(sym.Type.OptionValues))
		copy(out, sym.Type.OptionValues)
		return out
	}
	if schema != nil && len(schema.FieldOptions) > 0 {
		if vals, ok := schema.FieldOptions[strings.ToLower(sym.Name)]; ok && len(vals) > 0 {
			out := make([]string, len(vals))
			copy(out, vals)
			return out
		}
	}
	return nil
}

func hoverRawOptionValues(doc *docSemantic, schema *objectfile.TableSchema, fieldName string) ([]string, bool) {
	if doc == nil || fieldName == "" {
		return nil, false
	}
	// Own object: parse from the current document object.
	if doc.Obj != nil && schema != nil && doc.Obj.ObjectID == schema.TableID &&
		hoverObjectTypesMatch(doc.Obj.ObjectType, hoverSchemaDisplayType(schema)) {
		return hoverOptionValuesFromObj(doc.Obj, fieldName)
	}
	// External object from the workspace snapshot.
	if doc.WS != nil && schema != nil && schema.TableID > 0 {
		if entry := doc.WS.Entry(hoverSchemaDisplayType(schema), schema.TableID); entry != nil && len(entry.Raw) > 0 {
			head, _ := objectfile.SplitRawLayoutTail(entry.Raw)
			if obj, err := objectfile.Parse(head); err == nil && obj != nil {
				return hoverOptionValuesFromObj(obj, fieldName)
			}
		}
	}
	return nil, false
}

func hoverObjectTypesMatch(a, b string) bool {
	norm := func(s string) string {
		switch strings.ToLower(strings.TrimSpace(s)) {
		case "record":
			return "table"
		case "port":
			return "xmlport"
		default:
			return strings.ToLower(strings.TrimSpace(s))
		}
	}
	return norm(a) == norm(b)
}

func hoverOptionValuesFromObj(obj *objectfile.ObjectFile, fieldName string) ([]string, bool) {
	if obj == nil {
		return nil, false
	}
	for _, sec := range obj.Sections {
		if !strings.EqualFold(sec.Name, "FIELDS") {
			continue
		}
		start, end := sec.BodyStart, sec.BodyEnd
		if start < 0 {
			start = 0
		}
		if end > len(obj.Raw) {
			end = len(obj.Raw)
		}
		if end <= start {
			return nil, false
		}
		body := obj.Raw[start:end]
		for _, e := range extractBraceEntries(body) {
			if e.outerEnd-1 < e.innerStart || e.outerEnd-1 > len(body) {
				continue
			}
			inner := body[e.innerStart : e.outerEnd-1]
			parts := splitEntryParts(inner)
			if len(parts) < 3 {
				continue
			}
			name := cleanIdent(strings.TrimSpace(parts[2].text))
			if !strings.EqualFold(name, fieldName) {
				continue
			}
			for _, p := range parts[3:] {
				prop := p.text
				eq := strings.IndexByte(prop, '=')
				if eq < 0 {
					continue
				}
				if !strings.EqualFold(strings.TrimSpace(prop[:eq]), "OptionString") {
					continue
				}
				return hoverSplitOptionStringPreserve(prop[eq+1:]), true
			}
			return nil, false
		}
	}
	return nil, false
}

// hoverSplitOptionStringPreserve splits an OptionString value on commas
// outside double quotes, keeping empty entries (leading comma included).
func hoverSplitOptionStringPreserve(s string) []string {
	s = strings.TrimSpace(s)
	var out []string
	var cur strings.Builder
	inQuote := false
	emit := func() {
		out = append(out, strings.TrimSpace(cur.String()))
		cur.Reset()
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if inQuote {
			if c == '"' {
				if i+1 < len(s) && s[i+1] == '"' {
					cur.WriteByte('"')
					i++
					continue
				}
				inQuote = false
				continue
			}
			cur.WriteByte(c)
			continue
		}
		switch c {
		case '"':
			inQuote = true
		case ',':
			emit()
		default:
			cur.WriteByte(c)
		}
	}
	emit()
	return out
}

// --- procedure formatting ---

func hoverFormatProc(doc *docSemantic, sym *semantic.Symbol) string {
	sig := hoverProcSignature(doc, sym)
	var b strings.Builder
	b.WriteString(hoverCodeBlock(sig))
	ownerDisp := ""
	if sym.Owner != nil {
		ownerDisp = hoverObjectDisplay(doc, hoverSchemaDisplayType(sym.Owner), sym.Owner.TableID, sym.Owner.TableName)
	} else if doc != nil && doc.Obj != nil {
		ownerDisp = hoverObjectDisplay(doc, doc.Obj.ObjectType, doc.Obj.ObjectID, doc.Obj.ObjectName)
	}
	kind := "procedure"
	if sym.IsLocal {
		kind = "local procedure"
	}
	if ownerDisp != "" {
		b.WriteString(fmt.Sprintf("**%s** · `%s`\n", kind, ownerDisp))
	} else {
		b.WriteString(fmt.Sprintf("**%s**\n", kind))
	}
	return strings.TrimRight(b.String(), "\n")
}

func hoverProcReturnTypeString(doc *docSemantic, sym *semantic.Symbol) string {
	if sym == nil {
		return ""
	}
	if sym.Proc != nil {
		if doc != nil && doc.Model != nil && doc.Model.Symbols != nil {
			if sig := doc.Model.Symbols.ProcSignatures[strings.ToLower(sym.Name)]; sig != nil && sig.ReturnText != "" {
				return hoverEnhanceTypeText(doc, sig.ReturnText)
			}
		}
		if sym.Proc.ReturnVar != nil {
			return hoverDeclTypeString(doc, sym.Proc.ReturnVar)
		}
		return ""
	}
	if sym.Owner != nil {
		if ps, ok := sym.Owner.ProcSignatures[strings.ToLower(sym.Name)]; ok && ps.ReturnType != "" {
			return hoverEnhanceTypeText(doc, ps.ReturnType)
		}
	}
	if sym.Type.Known() {
		return hoverTypeString(doc, sym.Type)
	}
	return ""
}

func hoverProcSignature(doc *docSemantic, sym *semantic.Symbol) string {
	name := cal.FormatIdent(sym.Name, false)
	isLocal := sym.IsLocal
	var params []string
	if sym.Proc != nil {
		isLocal = sym.Proc.IsLocal
		for _, vd := range sym.Proc.Params {
			if vd == nil {
				continue
			}
			p := ""
			if vd.IsVarParam {
				p += "VAR "
			}
			p += cal.FormatIdent(vd.Name, false) + " : " + hoverDeclTypeString(doc, vd)
			params = append(params, p)
		}
	} else if sym.Owner != nil {
		if ps, ok := sym.Owner.ProcSignatures[strings.ToLower(sym.Name)]; ok {
			isLocal = ps.IsLocal
			for _, prm := range ps.Params {
				p := ""
				if prm.IsVar {
					p += "VAR "
				}
				tt := prm.TypeText
				if tt == "" {
					tt = prm.BaseType
					if prm.MaxLen > 0 {
						tt = fmt.Sprintf("%s[%d]", prm.BaseType, prm.MaxLen)
					}
				}
				p += cal.FormatIdent(prm.Name, false) + " : " + hoverEnhanceTypeText(doc, tt)
				params = append(params, p)
			}
		}
	}
	prefix := "PROCEDURE "
	if isLocal {
		prefix = "LOCAL PROCEDURE "
	}
	sig := prefix + name + "(" + strings.Join(params, "; ") + ")"
	if ret := hoverProcReturnTypeString(doc, sym); ret != "" {
		sig += " : " + ret
	}
	return sig
}

// --- option value formatting ---

func hoverFormatOptionValue(doc *docSemantic, sym *semantic.Symbol, ref *semantic.Reference) string {
	fieldName := ""
	var schema *objectfile.TableSchema
	if sym.OptionSymbol != nil {
		fieldName = sym.OptionSymbol.Name
		schema = hoverFieldSchema(doc, sym.OptionSymbol)
	}
	fieldStart := -1
	if ref != nil {
		var prev string
		prev, fieldStart = hoverPrevIdentName(doc.Raw, ref.Start)
		if fieldName == "" {
			fieldName = prev
		}
	}
	if schema == nil && fieldName != "" && fieldStart >= 0 {
		schema = hoverOptionOwnerSchema(doc, fieldName, fieldStart)
	}
	vals := hoverOptionValuesForOption(doc, schema, sym, fieldName)
	idx := -1
	for i, v := range vals {
		if strings.EqualFold(strings.TrimSpace(v), sym.Name) {
			idx = i
			break
		}
	}
	header := cal.FormatIdent(sym.Name, false)
	if fieldName != "" {
		header = cal.FormatIdent(fieldName, false) + "::" + header
	}
	if idx >= 0 {
		header = fmt.Sprintf("%s = %d", header, idx)
	}
	var b strings.Builder
	b.WriteString(hoverCodeBlock(header))
	ownerDisp := ""
	if schema != nil {
		ownerDisp = hoverObjectDisplay(doc, hoverSchemaDisplayType(schema), schema.TableID, schema.TableName)
	}
	if ownerDisp != "" {
		b.WriteString(fmt.Sprintf("**option value** · `%s`\n", ownerDisp))
	} else {
		b.WriteString("**option value**\n")
	}
	if len(vals) > 0 {
		b.WriteString("\nOption values:\n")
		for i, v := range vals {
			b.WriteString(fmt.Sprintf("- `%d = %s`\n", i, hoverOptionDisplayValue(v)))
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

func hoverOptionValuesForOption(doc *docSemantic, schema *objectfile.TableSchema, sym *semantic.Symbol, fieldName string) []string {
	if schema == nil && sym != nil && sym.Type.Schema != nil {
		schema = sym.Type.Schema
	}
	if fieldName != "" {
		if schema == nil && doc != nil && doc.Model != nil && doc.Model.Symbols != nil {
			if own := doc.Model.Symbols.LookupOwnField(strings.ToLower(fieldName)); own != nil {
				schema = hoverFieldSchema(doc, own)
			}
		}
		if vals, ok := hoverRawOptionValues(doc, schema, fieldName); ok && len(vals) > 0 {
			return vals
		}
	}
	if len(sym.Type.OptionValues) > 0 {
		out := make([]string, len(sym.Type.OptionValues))
		copy(out, sym.Type.OptionValues)
		return out
	}
	if schema != nil && fieldName != "" {
		if vals, ok := schema.FieldOptions[strings.ToLower(fieldName)]; ok && len(vals) > 0 {
			out := make([]string, len(vals))
			copy(out, vals)
			return out
		}
	}
	return nil
}

// hoverOptionOwnerSchema returns the table that owns the option field named
// before "::" at fieldStart. A member reference (Rec.Status::X) takes its
// owner from the receiver record, a WITH field from its symbol owner, and an
// unqualified field from the current object.
func hoverOptionOwnerSchema(doc *docSemantic, fieldName string, fieldStart int) *objectfile.TableSchema {
	if doc == nil || doc.Model == nil {
		return nil
	}
	if ref := doc.Model.ReferenceAt(fieldStart); ref != nil && ref.Symbol != nil && ref.Symbol.Kind == semantic.SymField {
		if ref.Receiver != nil && ref.Receiver.Schema != nil {
			return ref.Receiver.Schema
		}
		if ref.Symbol.Owner != nil {
			return ref.Symbol.Owner
		}
	}
	if hoverIsQualifiedAt(doc.Raw, fieldStart) {
		return nil
	}
	if doc.Model.Symbols == nil {
		return nil
	}
	if own := doc.Model.Symbols.LookupOwnField(strings.ToLower(fieldName)); own != nil {
		return hoverFieldSchema(doc, own)
	}
	return nil
}

// hoverIsQualifiedAt reports whether the token starting at pos follows a "." qualifier.
func hoverIsQualifiedAt(raw string, pos int) bool {
	i := pos
	for i > 0 && (raw[i-1] == ' ' || raw[i-1] == '\t' || raw[i-1] == '\r' || raw[i-1] == '\n') {
		i--
	}
	return i > 0 && raw[i-1] == '.'
}

// hoverPrevIdentName reads the identifier token immediately before pos,
// skipping whitespace and a preceding "::" scope operator. It returns the
// identifier and its start offset, or ("", -1) when there is none.
func hoverPrevIdentName(raw string, pos int) (string, int) {
	i := pos
	skipSpace := func() {
		for i > 0 {
			c := raw[i-1]
			if c == ' ' || c == '\t' || c == '\r' || c == '\n' {
				i--
				continue
			}
			break
		}
	}
	skipSpace()
	// Skip "::" if present.
	if i >= 2 && raw[i-2] == ':' && raw[i-1] == ':' {
		i -= 2
		skipSpace()
	}
	if i <= 0 {
		return "", -1
	}
	if raw[i-1] == '"' {
		// Quoted identifier: scan back to the opening quote.
		j := i - 1
		for j > 0 && raw[j-1] != '"' {
			j--
		}
		if j <= 0 {
			return "", -1
		}
		inner := raw[j : i-1]
		return strings.ReplaceAll(inner, `""`, `"`), j - 1
	}
	end := i
	for end > 0 {
		r, size := utf8.DecodeLastRuneInString(raw[:end])
		if !hoverIsIdentRune(r) {
			break
		}
		end -= size
	}
	if end == i {
		return "", -1
	}
	return raw[end:i], end
}

// --- implicit record / data item / system object ---

func hoverFormatRecordLike(doc *docSemantic, sym *semantic.Symbol, label string) string {
	typeStr := hoverTypeString(doc, sym.Type)
	if typeStr == "" && sym.Type.SubtypeID > 0 {
		typeStr = "Record " + strconv.Itoa(sym.Type.SubtypeID)
	}
	header := cal.FormatIdent(sym.Name, false) + " : " + typeStr
	var b strings.Builder
	b.WriteString(hoverCodeBlock(header))
	if doc != nil && doc.Obj != nil && !(hoverObjectTypesMatch(doc.Obj.ObjectType, "Table") && doc.Obj.ObjectID == sym.Type.TableID()) {
		b.WriteString(fmt.Sprintf("**%s** · `%s`\n", label, hoverObjectDisplay(doc, doc.Obj.ObjectType, doc.Obj.ObjectID, doc.Obj.ObjectName)))
	} else {
		b.WriteString(fmt.Sprintf("**%s**\n", label))
	}
	return strings.TrimRight(b.String(), "\n")
}

func hoverFormatSystemObject(sym *semantic.Symbol) string {
	header := cal.FormatIdent(sym.Name, false)
	var b strings.Builder
	b.WriteString(hoverCodeBlock(header))
	if sym.Type.BaseType != "" && !strings.EqualFold(sym.Type.BaseType, sym.Name) {
		b.WriteString(fmt.Sprintf("**system object** · `%s`\n", sym.Type.BaseType))
	} else {
		b.WriteString("**system object**\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// --- type formatting helpers ---

func hoverQuotedName(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}

func hoverObjectDisplay(doc *docSemantic, displayType string, id int, name string) string {
	displayType = strings.TrimSpace(displayType)
	if displayType == "" {
		displayType = "Table"
	}
	if name == "" {
		name = hoverResolveObjectName(doc, displayType, id)
	}
	s := displayType
	if id > 0 {
		s += " " + strconv.Itoa(id)
	}
	if name != "" {
		s += " " + hoverQuotedName(name)
	}
	return strings.TrimSpace(s)
}

func hoverResolveObjectName(doc *docSemantic, objType string, id int) string {
	if doc == nil || id <= 0 {
		return ""
	}
	if doc.Obj != nil && doc.Obj.ObjectID == id && hoverObjectTypesMatch(doc.Obj.ObjectType, objType) {
		return doc.Obj.ObjectName
	}
	alt := hoverAltObjectType(objType)
	if doc.WS != nil {
		for _, cand := range []string{objType, alt} {
			if cand == "" {
				continue
			}
			if syms := doc.WS.Symbols(cand, id); syms != nil && syms.ObjectName != "" {
				return syms.ObjectName
			}
		}
	}
	if doc.WSIdx != nil {
		if schema := doc.WSIdx.LookupObject(objType, id); schema != nil && schema.TableName != "" {
			return schema.TableName
		}
	}
	return ""
}

func hoverAltObjectType(objType string) string {
	switch strings.ToLower(objType) {
	case "record":
		return "Table"
	case "table":
		return "Record"
	case "port":
		return "XMLport"
	case "xmlport":
		return "Port"
	default:
		return ""
	}
}

func hoverCanonicalObjectType(word string) string {
	switch strings.ToLower(word) {
	case "record":
		return "Table"
	case "port":
		return "XMLport"
	case "codeunit":
		return "Codeunit"
	case "page":
		return "Page"
	case "form":
		return "Form"
	case "report":
		return "Report"
	case "query":
		return "Query"
	case "xmlport":
		return "XMLport"
	case "table":
		return "Table"
	default:
		return word
	}
}

func hoverTypeDisplayWord(word string) string {
	switch strings.ToLower(word) {
	case "record":
		return "Record"
	case "codeunit":
		return "Codeunit"
	case "page":
		return "Page"
	case "form":
		return "Form"
	case "report":
		return "Report"
	case "query":
		return "Query"
	case "xmlport":
		return "XMLport"
	case "port":
		return "Port"
	case "table":
		return "Table"
	default:
		return word
	}
}

func hoverIsSchemaTypeWord(word string) bool {
	switch strings.ToLower(word) {
	case "record", "codeunit", "page", "form", "report", "query", "xmlport", "port", "table":
		return true
	}
	return false
}

func hoverTypeString(doc *docSemantic, t semantic.Type) string {
	base := strings.TrimSpace(t.BaseType)
	if base == "" {
		return ""
	}
	var sb strings.Builder
	if t.IsTemporary {
		sb.WriteString("TEMPORARY ")
	}
	switch strings.ToLower(base) {
	case "code", "text":
		sb.WriteString(base)
		if t.Length > 0 {
			sb.WriteString(fmt.Sprintf("[%d]", t.Length))
		}
	case "record", "codeunit", "page", "form", "report", "query", "xmlport", "port", "table":
		sb.WriteString(hoverTypeDisplayWord(base))
		if t.SubtypeID > 0 {
			sb.WriteString(" " + strconv.Itoa(t.SubtypeID))
			name := ""
			if t.Schema != nil && t.Schema.TableID == t.SubtypeID {
				name = t.Schema.TableName
			}
			if name == "" {
				name = hoverResolveObjectName(doc, base, t.SubtypeID)
			}
			if name != "" {
				sb.WriteString(" " + hoverQuotedName(name))
			}
		}
	default:
		sb.WriteString(base)
	}
	return sb.String()
}

func hoverDeclTypeString(doc *docSemantic, vd *cal.VarDecl) string {
	if vd == nil {
		return ""
	}
	if hoverIsTextConstDecl(vd) {
		return "TextConst"
	}
	tt := collapseSpace(vd.TypeText)
	upper := strings.ToUpper(tt)
	if strings.Contains(upper, "ARRAY") || strings.Contains(upper, "DOTNET") || strings.Contains(upper, "AUTOMATION") {
		return hoverEnhanceTypeText(doc, tt)
	}
	t := semantic.TypeFromVarDecl(vd, docObj(doc), docWSIdx(doc))
	if t.Known() {
		if s := hoverTypeString(doc, t); s != "" {
			return s
		}
	}
	return hoverEnhanceTypeText(doc, tt)
}

func docObj(doc *docSemantic) *objectfile.ObjectFile {
	if doc == nil {
		return nil
	}
	return doc.Obj
}

func docWSIdx(doc *docSemantic) *objectfile.WorkspaceIndex {
	if doc == nil {
		return nil
	}
	return doc.WSIdx
}

// hoverEnhanceTypeText normalizes Code20 -> Code[20] and appends a resolved
// quoted object name after "Record 18" style subtypes lacking one.
func hoverEnhanceTypeText(doc *docSemantic, tt string) string {
	tt = collapseSpace(tt)
	if tt == "" {
		return ""
	}
	if parsed, length := objectfile.ParseFieldDataType(tt); length > 0 &&
		(strings.EqualFold(parsed, "Code") || strings.EqualFold(parsed, "Text")) {
		return fmt.Sprintf("%s[%d]", parsed, length)
	}
	toks := hoverSignificantTokens(tt)
	for i, tok := range toks {
		if tok.Kind != cal.TokIdent || !hoverIsSchemaTypeWord(tok.Text) {
			continue
		}
		if i+1 >= len(toks) || toks[i+1].Kind != cal.TokNumber {
			continue
		}
		if i+2 < len(toks) && toks[i+2].Kind == cal.TokQuotedIdent {
			return tt
		}
		id, err := strconv.Atoi(toks[i+1].Text)
		if err != nil || id <= 0 {
			return tt
		}
		name := hoverResolveObjectName(doc, tok.Text, id)
		if name == "" {
			return tt
		}
		end := toks[i+1].End
		return tt[:end] + " " + hoverQuotedName(name) + tt[end:]
	}
	return tt
}

func hoverSignificantTokens(src string) []cal.Token {
	all := cal.Lex(src)
	out := make([]cal.Token, 0, len(all))
	for _, t := range all {
		if t.IsTrivia() || t.Kind == cal.TokEOF {
			continue
		}
		out = append(out, t)
	}
	return out
}

// --- manual object-reference scans (declaration types, CODEUNIT::, properties, OBJECT header) ---

func hoverObjectRefAt(doc *docSemantic, offset int) *Hover {
	if doc == nil {
		return nil
	}
	if hv := hoverDeclTypeObjectAt(doc, offset); hv != nil {
		return hv
	}
	if hv := hoverScopeObjectAt(doc, offset); hv != nil {
		return hv
	}
	if hv := hoverPropertyObjectAt(doc, offset); hv != nil {
		return hv
	}
	if hv := hoverHeaderObjectAt(doc, offset); hv != nil {
		return hv
	}
	return nil
}

func hoverMakeObjectHover(doc *docSemantic, sourceWord, canonType string, id int, name string, start, end int) *Hover {
	disp := hoverObjectDisplay(doc, hoverTypeDisplayWord(sourceWord), id, name)
	canon := hoverObjectDisplay(doc, canonType, id, name)
	var b strings.Builder
	b.WriteString(hoverCodeBlock(disp))
	if canon != disp {
		b.WriteString(fmt.Sprintf("**object reference** · `%s`\n", canon))
	} else {
		b.WriteString("**object reference**\n")
	}
	return hoverMakeHover(doc, strings.TrimRight(b.String(), "\n"), start, end)
}

type hoverDeclSpan struct {
	start, end int
}

func hoverCollectDeclSpans(doc *docSemantic) []hoverDeclSpan {
	var spans []hoverDeclSpan
	if doc == nil || doc.Model == nil {
		return spans
	}
	add := func(start, end int) {
		if start >= 0 && end > start && start < len(doc.Raw) {
			if end > len(doc.Raw) {
				end = len(doc.Raw)
			}
			spans = append(spans, hoverDeclSpan{start: start, end: end})
		}
	}
	if doc.Model.Symbols != nil {
		for _, sym := range doc.Model.Symbols.Globals {
			if sym != nil {
				add(sym.DeclStart, sym.DeclEnd)
			}
		}
	}
	codeBase := 0
	if doc.Obj != nil && doc.Obj.Code != nil {
		codeBase = doc.Obj.Code.StartOffset
	}
	for _, u := range doc.Model.Units {
		if u == nil {
			continue
		}
		for _, sym := range u.Decls {
			if sym != nil {
				add(sym.DeclStart, sym.DeclEnd)
			}
		}
		if u.Proc != nil && u.Proc.ReturnVar != nil {
			rv := u.Proc.ReturnVar
			add(codeBase+rv.StartOffset, codeBase+rv.EndOffset)
		}
	}
	return spans
}

func hoverDeclTypeObjectAt(doc *docSemantic, offset int) *Hover {
	for _, sp := range hoverCollectDeclSpans(doc) {
		if offset < sp.start || offset >= sp.end {
			continue
		}
		text := doc.Raw[sp.start:sp.end]
		toks := hoverSignificantTokens(text)
		for i, tok := range toks {
			if tok.Kind != cal.TokIdent || !hoverIsSchemaTypeWord(tok.Text) {
				continue
			}
			id := 0
			name := ""
			typeTok := tok
			var idTok, nameTok *cal.Token
			if i+1 < len(toks) && toks[i+1].Kind == cal.TokNumber {
				t := toks[i+1]
				idTok = &t
				if v, err := strconv.Atoi(t.Text); err == nil {
					id = v
				}
				if i+2 < len(toks) && toks[i+2].Kind == cal.TokQuotedIdent {
					t2 := toks[i+2]
					nameTok = &t2
					name = t2.IdentName()
				}
			} else if i+1 < len(toks) && toks[i+1].Kind == cal.TokQuotedIdent {
				t := toks[i+1]
				nameTok = &t
				name = t.IdentName()
				id = hoverLookupObjectIDByName(doc, tok.Text, name)
			} else {
				continue
			}
			spans := []*cal.Token{&typeTok}
			if idTok != nil {
				spans = append(spans, idTok)
			}
			if nameTok != nil {
				spans = append(spans, nameTok)
			}
			for _, st := range spans {
				s, e := sp.start+st.Start, sp.start+st.End
				if offset >= s && offset < e {
					return hoverMakeObjectHover(doc, tok.Text, hoverCanonicalObjectType(tok.Text), id, name, s, e)
				}
			}
		}
	}
	return nil
}

func hoverLookupObjectIDByName(doc *docSemantic, objType, name string) int {
	if doc == nil || name == "" {
		return 0
	}
	if doc.WS != nil {
		for _, syms := range doc.WS.AllSymbols() {
			if syms == nil {
				continue
			}
			if strings.EqualFold(syms.ObjectName, name) && hoverObjectTypesMatch(syms.ObjectType, objType) {
				return syms.ObjectID
			}
		}
	}
	if (strings.EqualFold(objType, "Record") || strings.EqualFold(objType, "Table")) && doc.WSIdx != nil {
		if id := doc.WSIdx.TableNameLookup()(name); id > 0 {
			return id
		}
	}
	return 0
}

func hoverLineBounds(raw string, offset int) (int, int) {
	if offset < 0 {
		offset = 0
	}
	if offset > len(raw) {
		offset = len(raw)
	}
	start := strings.LastIndexByte(raw[:offset], '\n') + 1
	end := len(raw)
	if idx := strings.IndexByte(raw[offset:], '\n'); idx >= 0 {
		end = offset + idx
	}
	return start, end
}

var hoverSystemObjectWords = map[string]string{
	"CODEUNIT": "Codeunit",
	"PAGE":     "Page",
	"FORM":     "Form",
	"REPORT":   "Report",
	"XMLPORT":  "XMLport",
	"QUERY":    "Query",
	"TABLE":    "Table",
	"RECORD":   "Table",
}

func hoverScopeObjectAt(doc *docSemantic, offset int) *Hover {
	ls, le := hoverLineBounds(doc.Raw, offset)
	line := doc.Raw[ls:le]
	toks := hoverSignificantTokens(line)
	for i, tok := range toks {
		if tok.Kind != cal.TokScope || i == 0 || i+1 >= len(toks) {
			continue
		}
		prev := toks[i-1]
		if prev.Kind != cal.TokIdent {
			continue
		}
		canon, ok := hoverSystemObjectWords[strings.ToUpper(prev.Text)]
		if !ok {
			continue
		}
		next := toks[i+1]
		if next.Kind != cal.TokNumber && next.Kind != cal.TokQuotedIdent {
			continue
		}
		id := 0
		name := ""
		if next.Kind == cal.TokNumber {
			if v, err := strconv.Atoi(next.Text); err == nil {
				id = v
			}
		} else {
			name = next.IdentName()
			id = hoverLookupObjectIDByName(doc, canon, name)
		}
		nextStart, nextEnd := ls+next.Start, ls+next.End
		// Procedure member after the object constant: CODEUNIT::80.Proc
		if i+3 < len(toks) && toks[i+2].Kind == cal.TokDot &&
			(toks[i+3].Kind == cal.TokIdent || toks[i+3].Kind == cal.TokQuotedIdent) {
			procTok := toks[i+3]
			pStart, pEnd := ls+procTok.Start, ls+procTok.End
			if offset >= pStart && offset < pEnd {
				if schema := hoverSchemaForObjectRef(doc, canon, id, name); schema != nil && schema.HasProc(procTok.IdentName()) {
					procName := procTok.IdentName()
					if c, ok2 := schema.Procs[strings.ToLower(procName)]; ok2 && c != "" {
						procName = c
					}
					sym := &semantic.Symbol{
						Name: procName, Lower: strings.ToLower(procName),
						Kind: semantic.SymProcedure, IsExternal: true, Owner: schema,
					}
					if ps, ok3 := schema.ProcSignatures[strings.ToLower(procName)]; ok3 {
						sym.Type = semantic.ParseTypeText(ps.ReturnType, doc.Obj, doc.WSIdx)
					}
					return hoverMakeHover(doc, hoverFormatProc(doc, sym), pStart, pEnd)
				}
				return nil
			}
		}
		if offset >= nextStart && offset < nextEnd {
			return hoverMakeObjectHover(doc, canon, canon, id, name, nextStart, nextEnd)
		}
		prevStart, prevEnd := ls+prev.Start, ls+prev.End
		if offset >= prevStart && offset < prevEnd {
			srcWord := canon
			if strings.EqualFold(prev.Text, "RECORD") {
				srcWord = "Record"
			}
			return hoverMakeObjectHover(doc, srcWord, canon, id, name, prevStart, prevEnd)
		}
	}
	return nil
}

func hoverSchemaForObjectRef(doc *docSemantic, objType string, id int, name string) *objectfile.TableSchema {
	if doc == nil {
		return nil
	}
	if id > 0 {
		if schema := semantic.LookupObjectSchema(docObj(doc), docWSIdx(doc), objType, id); schema != nil {
			return schema
		}
	}
	if name != "" && doc.WS != nil {
		for _, syms := range doc.WS.AllSymbols() {
			if syms != nil && strings.EqualFold(syms.ObjectName, name) && hoverObjectTypesMatch(syms.ObjectType, objType) {
				return syms.Schema
			}
		}
	}
	if id > 0 && doc.WS != nil {
		if syms := doc.WS.Symbols(objType, id); syms != nil {
			return syms.Schema
		}
	}
	return nil
}

func hoverPropertyObjectAt(doc *docSemantic, offset int) *Hover {
	ls, le := hoverLineBounds(doc.Raw, offset)
	line := doc.Raw[ls:le]
	lower := strings.ToLower(line)
	// SourceTable=36 / TableNo=36
	for _, kw := range []string{"sourcetable", "tableno"} {
		for search := 0; ; {
			idx := strings.Index(lower[search:], kw)
			if idx < 0 {
				break
			}
			idx += search
			pos := idx + len(kw)
			pos = hoverSkipSpaces(line, pos)
			if pos < len(line) && line[pos] == '=' {
				pos++
				pos = hoverSkipSpaces(line, pos)
				if s, e, id, ok := hoverReadDigits(line, pos); ok {
					if offset >= ls+s && offset < ls+e {
						return hoverMakeObjectHover(doc, "Table", "Table", id, "", ls+s, ls+e)
					}
				}
			}
			search = idx + len(kw)
			if search >= len(line) {
				break
			}
		}
	}
	// DataItemTable=Table50100 / DataItemTable=50100 / DataItemTable="Customer"
	for search := 0; ; {
		idx := strings.Index(lower[search:], "dataitemtable")
		if idx < 0 {
			break
		}
		idx += search
		pos := idx + len("dataitemtable")
		pos = hoverSkipSpaces(line, pos)
		if pos < len(line) && line[pos] == '=' {
			pos++
			pos = hoverSkipSpaces(line, pos)
			// Optional "Table" prefix.
			rest := line[pos:]
			if len(rest) > 5 && strings.EqualFold(rest[:5], "Table") {
				after := pos + 5
				if after < len(line) && (line[after] >= '0' && line[after] <= '9' || line[after] == ' ') {
					after = hoverSkipSpaces(line, after)
					if s, e, id, ok := hoverReadDigits(line, after); ok && offset >= ls+s && offset < ls+e {
						return hoverMakeObjectHover(doc, "Table", "Table", id, "", ls+s, ls+e)
					}
				}
			}
			if s, e, id, ok := hoverReadDigits(line, pos); ok && offset >= ls+s && offset < ls+e {
				return hoverMakeObjectHover(doc, "Table", "Table", id, "", ls+s, ls+e)
			}
			if pos < len(line) && line[pos] == '"' {
				end := pos + 1
				for end < len(line) && line[end] != '"' {
					end++
				}
				if end < len(line) {
					end++
					if offset >= ls+pos && offset < ls+end {
						name := strings.ReplaceAll(line[pos+1:end-1], `""`, `"`)
						id := hoverLookupObjectIDByName(doc, "Table", name)
						return hoverMakeObjectHover(doc, "Table", "Table", id, name, ls+pos, ls+end)
					}
				}
			}
		}
		search = idx + len("dataitemtable")
		if search >= len(line) {
			break
		}
	}
	return nil
}

func hoverSkipSpaces(s string, pos int) int {
	for pos < len(s) && (s[pos] == ' ' || s[pos] == '\t') {
		pos++
	}
	return pos
}

func hoverReadDigits(s string, pos int) (int, int, int, bool) {
	start := pos
	for pos < len(s) && s[pos] >= '0' && s[pos] <= '9' {
		pos++
	}
	if pos == start {
		return 0, 0, 0, false
	}
	id, err := strconv.Atoi(s[start:pos])
	if err != nil {
		return 0, 0, 0, false
	}
	return start, pos, id, true
}

func hoverHeaderObjectAt(doc *docSemantic, offset int) *Hover {
	raw := doc.Raw
	// First non-empty line.
	pos := 0
	var lineStart, lineEnd int
	found := false
	for pos <= len(raw) {
		ls := pos
		le := len(raw)
		if idx := strings.IndexByte(raw[pos:], '\n'); idx >= 0 {
			le = pos + idx
		}
		line := strings.TrimRight(raw[ls:le], "\r")
		if strings.TrimSpace(line) != "" {
			lineStart, lineEnd = ls, le
			found = true
			break
		}
		if le >= len(raw) {
			break
		}
		pos = le + 1
	}
	if !found || offset < lineStart || offset >= lineEnd {
		return nil
	}
	line := strings.TrimRight(raw[lineStart:lineEnd], "\r")
	toks := hoverSignificantTokens(line)
	if len(toks) < 3 || !toks[0].IsWord("OBJECT") {
		return nil
	}
	typeTok, idTok := toks[1], toks[2]
	if idTok.Kind != cal.TokNumber {
		return nil
	}
	id, _ := strconv.Atoi(idTok.Text)
	name := ""
	if doc.Obj != nil && doc.Obj.ObjectID == id {
		name = doc.Obj.ObjectName
	}
	objType := typeTok.Text
	if doc.Obj != nil && doc.Obj.ObjectID == id && doc.Obj.ObjectType != "" {
		objType = doc.Obj.ObjectType
	}
	typeStart, typeEnd := lineStart+typeTok.Start, lineStart+typeTok.End
	if offset >= typeStart && offset < typeEnd {
		return hoverMakeObjectHover(doc, objType, hoverCanonicalObjectType(objType), id, name, typeStart, typeEnd)
	}
	idStart, idEnd := lineStart+idTok.Start, lineStart+idTok.End
	if offset >= idStart && offset < idEnd {
		return hoverMakeObjectHover(doc, objType, hoverCanonicalObjectType(objType), id, name, idStart, idEnd)
	}
	if len(toks) > 3 {
		nameStart := lineStart + toks[3].Start
		nameEnd := lineStart + len(strings.TrimRight(line, " \t\r"))
		// Exclude a trailing opening brace on the header line.
		if idx := strings.LastIndexByte(raw[nameStart:lineStart+len(line)], '{'); idx >= 0 {
			trimmedEnd := nameStart + idx
			for trimmedEnd > nameStart && (raw[trimmedEnd-1] == ' ' || raw[trimmedEnd-1] == '\t') {
				trimmedEnd--
			}
			if trimmedEnd > nameStart {
				nameEnd = trimmedEnd
			}
		}
		if offset >= nameStart && offset < nameEnd {
			if name == "" {
				name = strings.TrimSpace(raw[nameStart:nameEnd])
				name = strings.Trim(name, `"`)
			}
			return hoverMakeObjectHover(doc, objType, hoverCanonicalObjectType(objType), id, name, nameStart, nameEnd)
		}
	}
	return nil
}
