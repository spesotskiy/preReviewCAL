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
	"prereviewcal/internal/rules"
	"prereviewcal/internal/semantic"
)

// registerInlayHints wires textDocument/inlayHint.
func (s *Server) registerInlayHints() {
	s.HandleRequest("textDocument/inlayHint", s.handleInlayHint)
}

func (s *Server) handleInlayHint(ctx context.Context, params json.RawMessage) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var p InlayHintParams
	if trimmed := strings.TrimSpace(string(params)); trimmed != "" && trimmed != "null" {
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, &ResponseError{Code: CodeInvalidParams, Message: "invalid inlayHint params: " + err.Error()}
		}
	}
	if p.TextDocument.URI == "" {
		return []InlayHint{}, nil
	}
	doc, ok := s.semanticForURI(p.TextDocument.URI)
	if !ok || doc == nil || doc.Model == nil {
		return []InlayHint{}, nil
	}
	reqStart := doc.OffsetAt(p.Range.Start)
	reqEnd := doc.OffsetAt(p.Range.End)
	if reqEnd < reqStart {
		reqEnd = reqStart
	}
	hints := []InlayHint{}
	inRange := func(off int) bool {
		return off >= reqStart && off <= reqEnd
	}

	var getConfigLoaded, hideGetHints bool
	for _, ref := range doc.Model.References {
		if ref == nil {
			continue
		}
		if ref.Lower == "get" && ref.Builtin && ref.Start <= reqEnd && ref.Unit != nil && ref.Unit.BodyEnd >= reqStart {
			if !getConfigLoaded {
				loaded, _ := s.ResolveConfig(doc.Path)
				hideGetHints = loaded.LSP.HideGetInlayHints
				getConfigLoaded = true
			}
			if !hideGetHints {
				hints = appendGetHints(hints, doc, ref, inRange)
			}
			continue
		}
		// Parameter-name hints for resolved procedure calls.
		if params := inlayParamsForRef(doc, ref); params != nil {
			args, ok := inlayParseCallArgs(doc.Raw, ref.End)
			if ok {
				for i, arg := range args {
					if i >= len(params) || arg.first < 0 {
						continue
					}
					off := arg.first
					if !inRange(off) {
						continue
					}
					prm := params[i]
					if inlayArgIsSingleIdent(doc.Raw, arg, prm.Name) {
						continue
					}
					label := prm.Name + ":"
					if prm.IsVar {
						label = "VAR " + label
					}
					hints = append(hints, InlayHint{
						Position:     doc.Conv.OffsetToPosition(off + doc.BOM),
						Label:        label,
						Kind:         InlayHintKindParameter,
						PaddingRight: true,
					})
				}
			}
		}
		// Option numeric-value hints.
		if ref.Role == semantic.RefOptionMember {
			if idx, ok := inlayOptionIndex(doc, ref); ok && inRange(ref.End) {
				hints = append(hints, InlayHint{
					Position:    doc.Conv.OffsetToPosition(ref.End + doc.BOM),
					Label:       fmt.Sprintf("(%d)", idx),
					Kind:        InlayHintKindType,
					PaddingLeft: true,
				})
			}
		}
	}

	sort.SliceStable(hints, func(i, j int) bool {
		a, b := hints[i].Position, hints[j].Position
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		return a.Character < b.Character
	})
	if hints == nil {
		hints = []InlayHint{}
	}
	return hints, nil
}

func appendGetHints(hints []InlayHint, doc *docSemantic, ref *semantic.Reference, inRange func(int) bool) []InlayHint {
	key, ok := recordGetKey(ref)
	if !ok {
		return hints
	}
	tokens := ref.Unit.Significant
	idx := sort.Search(len(tokens), func(i int) bool { return tokens[i].Start >= ref.Start })
	if ranges := getArgumentRanges(tokens, idx); len(ranges) == 1 && recordIDGetArgument(doc, tokens, ranges[0]) {
		return hints
	}
	for i, off := range getArgumentOffsets(tokens, idx) {
		if i >= len(key.fields) || off < 0 || !inRange(off) {
			continue
		}
		hints = append(hints, InlayHint{
			Position:     doc.Conv.OffsetToPosition(off + doc.BOM),
			Label:        cleanIdent(key.fields[i].Name) + ":",
			Kind:         InlayHintKindParameter,
			PaddingRight: true,
		})
	}
	return hints
}

// recordIDGetArgument reports whether the GET argument tokens[r[0]:r[1]] is a
// RecordID value. Record.GET(RecordID) takes no primary-key field names, so
// such a call must not show the key-field hint on its argument.
func recordIDGetArgument(doc *docSemantic, tokens []cal.Token, r [2]int) bool {
	if doc.Model == nil || r[0] >= r[1] {
		return false
	}
	off := tokens[r[0]].Start
	ctx := rules.RecordIDArgContext{
		Obj:     doc.Model.Obj,
		WS:      doc.Model.WS,
		Scope:   doc.Model.ScopeAt(off),
		Symbols: doc.Model.Symbols,
	}
	if with := doc.Model.WithAt(off); with != nil {
		ctx.WithActive = with.Active
		ctx.WithSchema = with.Schema
	}
	return ctx.IsRecordIDArg(tokens, r[0], r[1])
}

type inlayParam struct {
	Name  string
	IsVar bool
}

// inlayParamsForRef resolves the parameter list for a procedure-call
// reference, supporting own-object procedures and external procedures
// resolved through the workspace snapshot schema.
func inlayParamsForRef(doc *docSemantic, ref *semantic.Reference) []inlayParam {
	if doc == nil || doc.Model == nil || ref == nil || ref.Symbol == nil {
		return nil
	}
	if ref.Symbol.Kind != semantic.SymProcedure {
		return nil
	}
	lower := ref.Lower
	if lower == "" {
		lower = strings.ToLower(ref.Name)
	}
	if ref.Symbol.IsExternal && ref.Symbol.Owner != nil {
		if sig, ok := ref.Symbol.Owner.ProcSignatures[lower]; ok {
			out := make([]inlayParam, 0, len(sig.Params))
			for _, p := range sig.Params {
				out = append(out, inlayParam{Name: p.Name, IsVar: p.IsVar})
			}
			return out
		}
		return nil
	}
	if doc.Model.Symbols != nil {
		if sig := doc.Model.Symbols.ProcSignatures[lower]; sig != nil {
			out := make([]inlayParam, 0, len(sig.Params))
			for _, p := range sig.Params {
				out = append(out, inlayParam{Name: p.Name, IsVar: p.IsVar})
			}
			return out
		}
	}
	return nil
}

type inlayArg struct {
	start int // segment start (byte offset in Raw)
	end   int // segment end, exclusive (comma or closing paren)
	first int // first non-trivia token offset, -1 when empty
}

// inlaySkipTrivia advances past whitespace and C/AL comments ({ nested }, //).
func inlaySkipTrivia(raw string, i int) int {
	for i < len(raw) {
		c := raw[i]
		if c == ' ' || c == '\t' || c == '\r' || c == '\n' {
			i++
			continue
		}
		if c == '/' && i+1 < len(raw) && raw[i+1] == '/' {
			for i < len(raw) && raw[i] != '\n' {
				i++
			}
			continue
		}
		if c == '{' {
			i = inlaySkipBlockComment(raw, i)
			continue
		}
		break
	}
	return i
}

func inlaySkipBlockComment(raw string, i int) int {
	// raw[i] == '{'
	depth := 0
	for i < len(raw) {
		switch raw[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i + 1
			}
		}
		i++
	}
	return i
}

// inlaySkipQuoted advances past a single-quoted string at i (” is an escaped
// quote) or returns i+1 for an unterminated string on the same construct.
func inlaySkipQuoted(raw string, i int, quote byte) int {
	i++ // opening quote
	for i < len(raw) {
		if raw[i] == quote {
			if i+1 < len(raw) && raw[i+1] == quote {
				i += 2
				continue
			}
			return i + 1
		}
		i++
	}
	return i
}

// inlayParseCallArgs parses the argument list starting at or after offset
// after (the end of a call reference). It respects nested parentheses,
// brackets, string literals, quoted identifiers and comments, so commas
// inside nested calls do not split outer arguments.
func inlayParseCallArgs(raw string, after int) ([]inlayArg, bool) {
	i := inlaySkipTrivia(raw, after)
	if i >= len(raw) || raw[i] != '(' {
		return nil, false
	}
	i++
	var args []inlayArg
	segStart := i
	paren := 1
	bracket := 0
	flush := func(end int) {
		first := inlaySkipTrivia(raw, segStart)
		if first >= end {
			args = append(args, inlayArg{start: segStart, end: end, first: -1})
		} else {
			args = append(args, inlayArg{start: segStart, end: end, first: first})
		}
	}
	for i < len(raw) {
		c := raw[i]
		switch {
		case c == '\'':
			i = inlaySkipQuoted(raw, i, '\'')
			continue
		case c == '"':
			i = inlaySkipQuoted(raw, i, '"')
			continue
		case c == '/' && i+1 < len(raw) && raw[i+1] == '/':
			for i < len(raw) && raw[i] != '\n' {
				i++
			}
			continue
		case c == '{':
			i = inlaySkipBlockComment(raw, i)
			continue
		case c == '(':
			paren++
		case c == ')':
			paren--
			if paren == 0 {
				flush(i)
				return args, true
			}
		case c == '[':
			bracket++
		case c == ']':
			if bracket > 0 {
				bracket--
			}
		case c == ',' && paren == 1 && bracket == 0:
			flush(i)
			segStart = i + 1
		}
		i++
	}
	return nil, false
}

func inlayIsIdentStartByte(raw string, i int) bool {
	if i >= len(raw) {
		return false
	}
	c := raw[i]
	if c == '"' {
		return true
	}
	if c == '_' || (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') {
		return true
	}
	if c >= 0x80 {
		r, _ := utf8.DecodeRuneInString(raw[i:])
		return unicode.IsLetter(r)
	}
	return false
}

func inlayIsIdentByte(raw string, i int) bool {
	if i >= len(raw) {
		return false
	}
	c := raw[i]
	if c == '_' || (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') {
		return true
	}
	if c >= 0x80 {
		r, _ := utf8.DecodeRuneInString(raw[i:])
		return unicode.IsLetter(r) || unicode.IsDigit(r)
	}
	return false
}

// inlayArgIsSingleIdent reports whether the argument consists of exactly one
// identifier (quoted or unquoted) equal to paramName case-insensitively.
func inlayArgIsSingleIdent(raw string, arg inlayArg, paramName string) bool {
	if arg.first < 0 {
		return false
	}
	i := arg.first
	var name string
	if raw[i] == '"' {
		end := inlaySkipQuoted(raw, i, '"')
		if end > len(raw) || end-1 > i {
			name = strings.ReplaceAll(raw[i+1:end-1], `""`, `"`)
		}
		i = end
	} else {
		if !inlayIsIdentStartByte(raw, i) {
			return false
		}
		start := i
		for i < arg.end && inlayIsIdentByte(raw, i) {
			_, size := utf8.DecodeRuneInString(raw[i:])
			if size <= 0 {
				size = 1
			}
			i += size
		}
		name = raw[start:i]
	}
	if !strings.EqualFold(name, paramName) {
		return false
	}
	rest := inlaySkipTrivia(raw, i)
	return rest >= arg.end
}

// inlayOptionIndex finds the 0-based ordinal of ref's option value.
func inlayOptionIndex(doc *docSemantic, ref *semantic.Reference) (int, bool) {
	vals := inlayOptionValues(doc, ref)
	for i, v := range vals {
		if strings.EqualFold(strings.TrimSpace(v), ref.Name) {
			return i, true
		}
	}
	return 0, false
}

// inlayOptionValues gathers the option values for an option-member reference.
// Blank leading entries (",Open,Released") are preserved by re-parsing the
// OptionString property from the raw field declaration when possible,
// because the schema FieldOptions projection drops empty values.
func inlayOptionValues(doc *docSemantic, ref *semantic.Reference) []string {
	fieldName := inlayOptionFieldName(doc.Raw, ref)
	if fieldName != "" {
		if vals, ok := inlayOptionValuesFromRaw(doc.Raw, fieldName); ok && len(vals) > 0 {
			return vals
		}
		// External table field: re-parse the owning table entry in the
		// workspace snapshot to preserve blank entries.
		if doc.WS != nil {
			tableID := 0
			if ref.Type.Schema != nil {
				tableID = ref.Type.Schema.TableID
			} else if ref.Receiver != nil && ref.Receiver.Schema != nil {
				tableID = ref.Receiver.Schema.TableID
			}
			if tableID > 0 {
				if entry := doc.WS.Entry("Table", tableID); entry != nil && len(entry.Raw) > 0 {
					raw := strings.TrimPrefix(string(entry.Raw), "\xef\xbb\xbf")
					if vals, ok := inlayOptionValuesFromRaw(raw, fieldName); ok && len(vals) > 0 {
						return vals
					}
				}
			}
		}
	}
	if len(ref.Type.OptionValues) > 0 {
		return ref.Type.OptionValues
	}
	if ref.Symbol != nil {
		if ref.Symbol.OptionSymbol != nil && len(ref.Symbol.OptionSymbol.Type.OptionValues) > 0 {
			return ref.Symbol.OptionSymbol.Type.OptionValues
		}
		if len(ref.Symbol.Type.OptionValues) > 0 {
			return ref.Symbol.Type.OptionValues
		}
	}
	// Local/global Option variables carry their values in the declaration
	// type text (e.g. "Option Open,Released").
	if vals := inlayOptionValuesFromVarDecl(doc, fieldName); len(vals) > 0 {
		return vals
	}
	// TableSchema.FieldOptions fallbacks keyed by the owning field name.
	candidates := []string{}
	if fieldName != "" {
		candidates = append(candidates, fieldName)
	}
	if ref.Type.FieldName != "" {
		candidates = append(candidates, ref.Type.FieldName)
	}
	if ref.Symbol != nil && ref.Symbol.OptionSymbol != nil && ref.Symbol.OptionSymbol.Name != "" {
		candidates = append(candidates, ref.Symbol.OptionSymbol.Name)
	}
	for _, cand := range candidates {
		lower := strings.ToLower(cand)
		if ref.Type.Schema != nil && ref.Type.Schema.FieldOptions != nil {
			if vals, ok := ref.Type.Schema.FieldOptions[lower]; ok && len(vals) > 0 {
				return vals
			}
		}
		if ref.Receiver != nil && ref.Receiver.Schema != nil && ref.Receiver.Schema.FieldOptions != nil {
			if vals, ok := ref.Receiver.Schema.FieldOptions[lower]; ok && len(vals) > 0 {
				return vals
			}
		}
		if doc.Model != nil && doc.Model.Symbols != nil {
			if vals, ok := doc.Model.Symbols.FieldOptions[lower]; ok && len(vals) > 0 {
				return vals
			}
			if doc.Model.Symbols.ObjectSchema != nil && doc.Model.Symbols.ObjectSchema.FieldOptions != nil {
				if vals, ok := doc.Model.Symbols.ObjectSchema.FieldOptions[lower]; ok && len(vals) > 0 {
					return vals
				}
			}
		}
	}
	return nil
}

// inlayOptionValuesFromVarDecl returns the values declared on an
// Option-typed variable declaration named fieldName, if any.
func inlayOptionValuesFromVarDecl(doc *docSemantic, fieldName string) []string {
	if doc == nil || doc.Model == nil || fieldName == "" {
		return nil
	}
	check := func(sym *semantic.Symbol) []string {
		if sym == nil || !strings.EqualFold(sym.Name, fieldName) || sym.Decl == nil {
			return nil
		}
		text := strings.TrimSpace(sym.Decl.TypeText)
		if len(text) < len("Option") || !strings.EqualFold(text[:len("Option")], "Option") {
			return nil
		}
		rest := strings.TrimSpace(text[len("Option"):])
		if rest == "" {
			return nil
		}
		return inlaySplitOptionStringPreserve(rest)
	}
	if doc.Model.Symbols != nil {
		for _, sym := range doc.Model.Symbols.Globals {
			if vals := check(sym); vals != nil {
				return vals
			}
		}
	}
	for _, unit := range doc.Model.Units {
		if unit == nil {
			continue
		}
		for _, sym := range unit.Decls {
			if vals := check(sym); vals != nil {
				return vals
			}
		}
	}
	return nil
}

// inlayOptionFieldName extracts the field identifier immediately before the
// "::" preceding ref.Start (e.g. Status in Status::Released or
// Rec.Status::Released).
func inlayOptionFieldName(raw string, ref *semantic.Reference) string {
	if ref.Start <= 0 || ref.Start > len(raw) {
		return ""
	}
	i := ref.Start
	// Skip trivia backwards (whitespace only; comments before :: are rare).
	for i > 0 && (raw[i-1] == ' ' || raw[i-1] == '\t' || raw[i-1] == '\r' || raw[i-1] == '\n') {
		i--
	}
	// Expect "::".
	if i < 2 || raw[i-2] != ':' || raw[i-1] != ':' {
		return ""
	}
	i -= 2
	for i > 0 && (raw[i-1] == ' ' || raw[i-1] == '\t' || raw[i-1] == '\r' || raw[i-1] == '\n') {
		i--
	}
	if i <= 0 {
		return ""
	}
	if raw[i-1] == '"' {
		// Quoted identifier: scan backwards for the opening quote. Escaped
		// quotes are doubled, so an opening quote is one not preceded by '"'.
		end := i
		for j := end - 2; j >= 0; j-- {
			if raw[j] == '"' && (j == 0 || raw[j-1] != '"') {
				name := strings.ReplaceAll(raw[j+1:end-1], `""`, `"`)
				return name
			}
		}
		return ""
	}
	end := i
	for i > 0 && inlayIsIdentByte(raw, i-1) {
		// Move one rune backwards.
		_, size := utf8.DecodeLastRuneInString(raw[:i])
		if size <= 0 {
			size = 1
		}
		i -= size
	}
	if i == end {
		return ""
	}
	return raw[i:end]
}

// inlayOptionValuesFromRaw re-parses OptionString=<values> for fieldName
// from the FIELDS section of a raw object text, preserving blank entries
// and commas inside double-quoted values.
func inlayOptionValuesFromRaw(raw, fieldName string) ([]string, bool) {
	lowerRaw := strings.ToLower(raw)
	for search := 0; ; {
		idx := strings.Index(lowerRaw[search:], "optionstring")
		if idx < 0 {
			return nil, false
		}
		pos := search + idx
		search = pos + len("optionstring")
		// Field name from the enclosing {...} entry.
		entryStart := strings.LastIndex(raw[:pos], "{")
		if entryStart < 0 {
			continue
		}
		entryEnd := strings.Index(raw[pos:], "}")
		if entryEnd < 0 {
			continue
		}
		entryEnd += pos
		entry := raw[entryStart : entryEnd+1]
		parts := inlaySplitSemicolon(entry)
		if len(parts) < 3 {
			continue
		}
		name := strings.TrimSpace(parts[2])
		name = strings.Trim(name, `"`)
		if !strings.EqualFold(name, fieldName) {
			continue
		}
		// Value starts after '=' following OptionString.
		eq := strings.Index(raw[pos:entryEnd], "=")
		if eq < 0 {
			continue
		}
		value := raw[pos+eq+1 : entryEnd]
		// Trim a trailing ';' handled by entryEnd being at '}', value
		// may end with ';' from the last property.
		value = strings.TrimRight(value, "; \t\r\n")
		// If another property follows OptionString, it was introduced by
		// a ';' outside quotes after the value; entries in practice put
		// OptionString last or before a following property. Cut at the
		// first top-level ';' that is followed by a property pattern.
		value = inlayOptionValueUpToNextProperty(value)
		return inlaySplitOptionStringPreserve(value), true
	}
}

// inlaySplitSemicolon splits a FIELDS entry body on ';' outside double
// quotes (field names may be quoted).
func inlaySplitSemicolon(s string) []string {
	var out []string
	var cur strings.Builder
	inQuote := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if inQuote {
			cur.WriteByte(c)
			if c == '"' {
				if i+1 < len(s) && s[i+1] == '"' {
					cur.WriteByte(s[i+1])
					i++
					continue
				}
				inQuote = false
			}
			continue
		}
		switch c {
		case '"':
			inQuote = true
			cur.WriteByte(c)
		case ';':
			out = append(out, cur.String())
			cur.Reset()
		default:
			cur.WriteByte(c)
		}
	}
	out = append(out, cur.String())
	return out
}

// inlayOptionValueUpToNextProperty cuts a raw OptionString value at a
// top-level ';' that starts a following property (Foo=...), keeping the
// value itself intact.
func inlayOptionValueUpToNextProperty(value string) string {
	inQuote := false
	for i := 0; i < len(value); i++ {
		c := value[i]
		if inQuote {
			if c == '"' {
				if i+1 < len(value) && value[i+1] == '"' {
					i++
					continue
				}
				inQuote = false
			}
			continue
		}
		if c == '"' {
			inQuote = true
			continue
		}
		if c == ';' {
			rest := strings.TrimSpace(value[i+1:])
			// A following property looks like Word= or Word<space>=.
			if j := strings.IndexAny(rest, "= \t"); j > 0 {
				head := rest[:j]
				if inlayIsPropertyHead(head) {
					return value[:i]
				}
			}
		}
	}
	return value
}

func inlayIsPropertyHead(s string) bool {
	for _, r := range s {
		if !(unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_') {
			return false
		}
	}
	return len(s) > 0
}

// inlaySplitOptionStringPreserve splits an OptionString value on top-level
// commas, preserving empty entries (leading/trailing/consecutive commas)
// and removing double quotes around quoted values.
func inlaySplitOptionStringPreserve(s string) []string {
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
