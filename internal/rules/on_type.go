package rules

import (
	"sort"
	"strings"
	"unicode/utf8"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/config"
	"prereviewcal/internal/objectfile"
)

// FormatOnType computes minimal, non-overlapping byte-span TextEdits (in
// BOM-stripped obj.Raw coordinates, sorted in ascending Start order) for a
// single typed character ch at 0-based byte offset in obj.Raw (the cursor
// position immediately AFTER ch has already been inserted into obj.Raw).
func FormatOnType(obj *objectfile.ObjectFile, offset int, ch string, cfg *config.Config, ws *objectfile.WorkspaceIndex) []TextEdit {
	if obj == nil || offset < 0 || offset > len(obj.Raw) || ch == "" {
		return nil
	}
	if cfg == nil {
		cfg = config.Default()
	}
	switch ch {
	case " ", "(", ")", ".", ",", ":":
		return formatOnTypeToken(obj, offset, ch, cfg, ws)
	case ";":
		return formatOnTypeSemicolon(obj, offset, cfg, ws)
	case "\n":
		return formatOnTypeNewline(obj, offset, cfg, ws)
	default:
		return nil
	}
}

type onTypeAreaKind int

const (
	areaNone onTypeAreaKind = iota
	areaBody
	areaVars
	areaHeader
)

type onTypeArea struct {
	kind              onTypeAreaKind
	rawStart          int // absolute offset in obj.Raw of the working slice
	rawEnd            int
	baseIndent        int
	firstLineNoIndent bool
	scope             *localScope
	osym              *objectSymbols
	nameRanges        [][2]int // absolute [start,end) of procedure/parameter/return names (header only)
}

func locateAreaAt(obj *objectfile.ObjectFile, offset int) *onTypeArea {
	if a := locateTriggerAreaAt(obj, offset); a != nil {
		return a
	}
	return locateCodeAreaAt(obj, offset)
}

func locateTriggerAreaAt(obj *objectfile.ObjectFile, offset int) *onTypeArea {
	for i := range obj.Triggers {
		tr := &obj.Triggers[i]
		if offset < tr.StartOffset || offset > tr.EndOffset {
			continue
		}
		td := obj.ParseTrigger(*tr)
		bodyStartAbs, bodyEndAbs := -1, -1
		bodyFirstLineNoIndent := td.LocalVars == nil
		if td.BodyStart >= 0 && td.BodyEnd > td.BodyStart {
			bodySliceStartRel := td.BodyStart
			if td.LocalVars != nil {
				if ls := lineStartPos(tr.Raw, td.BodyStart); ls >= td.LocalVars.EndOffset {
					bodySliceStartRel = ls
				}
			}
			bodyStartAbs = tr.StartOffset + bodySliceStartRel
			bodyEndAbs = tr.StartOffset + td.BodyEnd
		}

		if bodyStartAbs >= 0 && offset >= bodyStartAbs && offset <= bodyEndAbs {
			var cs *cal.CodeSection
			if obj.Code != nil {
				cs = obj.CodeSection()
			}
			osym := buildObjectSymbols(obj, cs)
			return &onTypeArea{
				kind:              areaBody,
				rawStart:          bodyStartAbs,
				rawEnd:            bodyEndAbs,
				baseIndent:        tr.BaseIndent,
				firstLineNoIndent: bodyFirstLineNoIndent,
				scope:             buildLocalScope(nil, nil, td.LocalVars, osym),
				osym:              osym,
			}
		}

		if td.LocalVars != nil {
			varStartAbs := tr.StartOffset + td.LocalVars.StartOffset
			varEndAbs := tr.StartOffset + td.LocalVars.EndOffset
			if bodyStartAbs >= 0 && bodyStartAbs > varEndAbs {
				varEndAbs = bodyStartAbs
			}
			if offset >= varStartAbs && offset <= varEndAbs {
				return &onTypeArea{
					kind:              areaVars,
					rawStart:          varStartAbs,
					rawEnd:            varEndAbs,
					baseIndent:        tr.BaseIndent,
					firstLineNoIndent: true,
				}
			}
		}
		return nil
	}
	return locateUnclosedTriggerAreaAt(obj, offset)
}

// locateUnclosedTriggerAreaAt is a fallback for embedded triggers that are
// still being typed and therefore have no matching END yet. objectfile.Parse
// only records complete triggers, so without this search on-type formatting
// would stop working as soon as the user opens a nested BEGIN inside a trigger.
func locateUnclosedTriggerAreaAt(obj *objectfile.ObjectFile, offset int) *onTypeArea {
	if obj == nil || offset < 0 || offset > len(obj.Raw) {
		return nil
	}
	raw := obj.Raw
	for si := range obj.Sections {
		sec := obj.Sections[si]
		if !isTriggerFallbackSection(sec.Name) {
			continue
		}
		if offset < sec.BodyStart || offset > sec.BodyEnd {
			continue
		}
		limit := offset
		if limit > len(raw) {
			limit = len(raw)
		}
		segmentHasEqual := false
		for i := sec.BodyStart; i < limit; {
			ch := raw[i]
			switch ch {
			case '\'':
				i = skipOnTypeSingleQuoted(raw, i+1, limit)
				continue
			case '"':
				i = skipOnTypeDoubleQuoted(raw, i+1, limit)
				continue
			case '/':
				if i+1 < limit && raw[i+1] == '/' {
					i += 2
					for i < limit && raw[i] != '\n' && raw[i] != '\r' {
						i++
					}
					continue
				}
			case '[':
				i = skipOnTypeBracket(raw, i, limit)
				continue
			case ';', '}':
				segmentHasEqual = false
				i++
				continue
			case '{':
				segmentHasEqual = false
				if isOnTypeStructuredRecordBrace(raw, i, limit) {
					i++
					continue
				}
				i = skipOnTypeBlockComment(raw, i, limit)
				continue
			case '=':
				segmentHasEqual = true
				i++
				continue
			}
			if (ch == 'O' || ch == 'o') && !segmentHasEqual &&
				(i == sec.BodyStart || isOnTypeTriggerBoundary(raw[i-1])) {
				if trigStart, after, ok := matchOnTypeTriggerStart(raw, i, limit); ok {
					trigEnd := scanOnTypeTriggerSafeEnd(raw, trigStart, sec.BodyEnd)
					if trigEnd < trigStart {
						trigEnd = trigStart
					}
					if trigEnd > len(raw) {
						trigEnd = len(raw)
					}
					frag := raw[trigStart:trigEnd]
					td := cal.ParseTrigger(frag)
					if area := buildOnTypeAreaFromTriggerFrag(obj, trigStart, frag, td, offset); area != nil {
						return area
					}
					// Skip a complete trigger body so braces, comments, and strings
					// inside it cannot confuse the property scan.
					skipTo := trigStart
					if td != nil {
						if td.BodyStart >= 0 && td.BodyEnd > td.BodyStart {
							skipTo = trigStart + td.BodyEnd
						} else if td.LocalVars != nil && td.LocalVars.EndOffset > 0 {
							skipTo = trigStart + td.LocalVars.EndOffset
						}
					}
					if skipTo > limit {
						skipTo = limit
					}
					if skipTo > i {
						i = skipTo
						segmentHasEqual = false
						continue
					}
					if after > i {
						i = after
						continue
					}
				}
			}
			i++
		}
	}
	return nil
}

func isTriggerFallbackSection(name string) bool {
	switch name {
	case "PROPERTIES", "FIELDS", "CONTROLS", "DATASET", "ELEMENTS", "MENUNODES":
		return true
	}
	return false
}

func isOnTypeTriggerBoundary(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == ';' || b == '{'
}

func skipOnTypeSingleQuoted(raw string, i, limit int) int {
	for i < limit {
		if raw[i] == '\'' {
			if i+1 < limit && raw[i+1] == '\'' {
				i += 2
				continue
			}
			return i + 1
		}
		if raw[i] == '\n' {
			return i
		}
		i++
	}
	return i
}

func skipOnTypeDoubleQuoted(raw string, i, limit int) int {
	for i < limit {
		if raw[i] == '"' {
			if i+1 < limit && raw[i+1] == '"' {
				i += 2
				continue
			}
			return i + 1
		}
		if raw[i] == '\n' {
			return i
		}
		i++
	}
	return i
}

func skipOnTypeBracket(raw string, i, limit int) int {
	depth := 0
	for i < limit {
		switch raw[i] {
		case '\'':
			i = skipOnTypeSingleQuoted(raw, i+1, limit)
			continue
		case '"':
			i = skipOnTypeDoubleQuoted(raw, i+1, limit)
			continue
		case '[':
			depth++
		case ']':
			depth--
			if depth <= 0 {
				return i + 1
			}
		}
		i++
	}
	return i
}

func isOnTypeStructuredRecordBrace(raw string, bracePos, limit int) bool {
	j := bracePos + 1
	for j < limit && (raw[j] == ' ' || raw[j] == '\t' || raw[j] == '\r' || raw[j] == '\n') {
		j++
	}
	if j >= limit {
		return false
	}
	if (raw[j] >= '0' && raw[j] <= '9') || raw[j] == '[' {
		return true
	}
	k := j
	for k < limit && isOnTypeIdentPart(raw[k]) {
		k++
	}
	if k == j {
		return false
	}
	switch strings.ToUpper(raw[j:k]) {
	case "PROPERTIES", "CONTROLS", "FIELDS", "KEYS", "FIELDGROUPS", "DATASET", "ELEMENTS", "MENUNODES", "LABELS", "REQUESTPAGE":
		return true
	}
	return false
}

func skipOnTypeBlockComment(raw string, start, limit int) int {
	depth := 0
	i := start
	for i < limit {
		switch raw[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth <= 0 {
				return i + 1
			}
		}
		i++
	}
	return i
}

// matchOnTypeTriggerStart matches "On<Ident>[ \t]*=[ \t\r\n]*(VAR|BEGIN)" at
// start and returns the offset of VAR/BEGIN together with the offset right
// after that keyword.
func matchOnTypeTriggerStart(raw string, start, limit int) (trigStart, after int, ok bool) {
	j := start
	for j < limit && isOnTypeIdentPart(raw[j]) {
		j++
	}
	name := raw[start:j]
	if len(name) < 3 || !strings.EqualFold(name[:2], "On") {
		return 0, 0, false
	}
	k := j
	for k < limit && (raw[k] == ' ' || raw[k] == '\t') {
		k++
	}
	if k >= limit || raw[k] != '=' {
		return 0, 0, false
	}
	k++
	for k < limit && (raw[k] == ' ' || raw[k] == '\t' || raw[k] == '\r' || raw[k] == '\n') {
		k++
	}
	ws := k
	for k < limit && isOnTypeIdentPart(raw[k]) {
		k++
	}
	word := raw[ws:k]
	if !strings.EqualFold(word, "VAR") && !strings.EqualFold(word, "BEGIN") {
		return 0, 0, false
	}
	return ws, k, true
}

func isOnTypeIdentPart(b byte) bool {
	if b >= utf8.RuneSelf {
		return true
	}
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') ||
		(b >= '0' && b <= '9') || b == '_'
}

// scanOnTypeTriggerSafeEnd returns the end of the current record fragment
// starting at trigStart. A closing '}' outside C/AL strings/comments ends the
// record (or the PROPERTIES section); otherwise secBodyEnd bounds the scan.
func scanOnTypeTriggerSafeEnd(raw string, trigStart, secBodyEnd int) int {
	limit := secBodyEnd
	if limit > len(raw) {
		limit = len(raw)
	}
	i := trigStart
	for i < limit {
		switch raw[i] {
		case '\'':
			i = skipOnTypeSingleQuoted(raw, i+1, limit)
		case '"':
			i = skipOnTypeDoubleQuoted(raw, i+1, limit)
		case '/':
			if i+1 < limit && raw[i+1] == '/' {
				i += 2
				for i < limit && raw[i] != '\n' {
					i++
				}
			} else {
				i++
			}
		case '{':
			depth := 1
			i++
			for i < limit && depth > 0 {
				switch raw[i] {
				case '{':
					depth++
				case '}':
					depth--
				}
				i++
			}
		case '}':
			return i
		default:
			i++
		}
	}
	return limit
}

func buildOnTypeAreaFromTriggerFrag(obj *objectfile.ObjectFile, trigStart int, frag string, td *cal.TriggerDecl, offset int) *onTypeArea {
	if obj == nil || td == nil {
		return nil
	}
	baseIndent := utf8.RuneCountInString(obj.Raw[lineStartPos(obj.Raw, trigStart):trigStart])
	bodyStartAbs, bodyEndAbs := -1, -1
	bodyFirstLineNoIndent := td.LocalVars == nil
	if td.BodyStart >= 0 && td.BodyEnd > td.BodyStart {
		bodySliceStartRel := td.BodyStart
		if td.LocalVars != nil {
			if ls := lineStartPos(frag, td.BodyStart); ls >= td.LocalVars.EndOffset {
				bodySliceStartRel = ls
			}
		}
		bodyStartAbs = trigStart + bodySliceStartRel
		bodyEndAbs = trigStart + td.BodyEnd
	}
	if bodyStartAbs >= 0 && offset >= bodyStartAbs && offset <= bodyEndAbs {
		var cs *cal.CodeSection
		if obj.Code != nil {
			cs = obj.CodeSection()
		}
		osym := buildObjectSymbols(obj, cs)
		return &onTypeArea{
			kind:              areaBody,
			rawStart:          bodyStartAbs,
			rawEnd:            bodyEndAbs,
			baseIndent:        baseIndent,
			firstLineNoIndent: bodyFirstLineNoIndent,
			scope:             buildLocalScope(nil, nil, td.LocalVars, osym),
			osym:              osym,
		}
	}
	if td.LocalVars != nil {
		varStartAbs := trigStart + td.LocalVars.StartOffset
		varEndAbs := trigStart + td.LocalVars.EndOffset
		if bodyStartAbs >= 0 && bodyStartAbs > varEndAbs {
			varEndAbs = bodyStartAbs
		}
		if offset >= varStartAbs && offset <= varEndAbs {
			return &onTypeArea{
				kind:              areaVars,
				rawStart:          varStartAbs,
				rawEnd:            varEndAbs,
				baseIndent:        baseIndent,
				firstLineNoIndent: true,
			}
		}
	}
	return nil
}

func locateCodeAreaAt(obj *objectfile.ObjectFile, offset int) *onTypeArea {
	if obj.Code == nil {
		return nil
	}
	cb := obj.Code
	if offset < cb.StartOffset || offset > cb.EndOffset {
		return nil
	}
	cs := obj.CodeSection()
	if cs == nil {
		return nil
	}
	rel := offset - cb.StartOffset
	if cs.DocStart >= 0 && rel >= cs.DocStart && rel <= cs.DocEnd {
		return nil
	}

	proc := procAtRel(cs, rel)
	if proc != nil {
		bodyStartAbs, bodyEndAbs := -1, -1
		if proc.BodyStart >= 0 && proc.BodyEnd > proc.BodyStart {
			bodyStartAbs = cb.StartOffset + lineStartPos(cb.Raw, proc.BodyStart)
			bodyEndAbs = cb.StartOffset + proc.BodyEnd
		}
		if bodyStartAbs >= 0 && offset >= bodyStartAbs && offset <= bodyEndAbs {
			osym := buildObjectSymbols(obj, cs)
			return &onTypeArea{
				kind:              areaBody,
				rawStart:          bodyStartAbs,
				rawEnd:            bodyEndAbs,
				baseIndent:        4,
				firstLineNoIndent: false,
				scope:             buildLocalScope(proc.Params, proc.ReturnVar, proc.LocalVars, osym),
				osym:              osym,
			}
		}

		if proc.LocalVars != nil {
			varStartAbs := cb.StartOffset + proc.LocalVars.StartOffset
			varEndRel := proc.LocalVars.EndOffset
			if proc.BodyStart >= 0 {
				if ls := lineStartPos(cb.Raw, proc.BodyStart); ls > varEndRel {
					varEndRel = ls
				}
			} else if proc.EndOffset > varEndRel {
				varEndRel = proc.EndOffset
			}
			varEndAbs := cb.StartOffset + varEndRel
			if offset >= varStartAbs && offset <= varEndAbs {
				return &onTypeArea{
					kind:              areaVars,
					rawStart:          varStartAbs,
					rawEnd:            varEndAbs,
					baseIndent:        4,
					firstLineNoIndent: false,
				}
			}
		}

		if proc.HeaderStart >= 0 && proc.HeaderEnd > proc.HeaderStart {
			headerStartAbs := cb.StartOffset + proc.HeaderStart
			headerEndAbs := cb.StartOffset + proc.HeaderEnd
			if offset >= headerStartAbs && offset <= headerEndAbs {
				ranges := make([][2]int, 0, len(proc.Params)+2)
				if proc.NameStart >= 0 && proc.NameEnd > proc.NameStart {
					ranges = append(ranges, [2]int{cb.StartOffset + proc.NameStart, cb.StartOffset + proc.NameEnd})
				}
				if proc.ReturnVar != nil && proc.ReturnVar.NameStart >= 0 && proc.ReturnVar.NameEnd > proc.ReturnVar.NameStart {
					ranges = append(ranges, [2]int{cb.StartOffset + proc.ReturnVar.NameStart, cb.StartOffset + proc.ReturnVar.NameEnd})
				}
				for _, p := range proc.Params {
					if p.NameStart >= 0 && p.NameEnd > p.NameStart {
						ranges = append(ranges, [2]int{cb.StartOffset + p.NameStart, cb.StartOffset + p.NameEnd})
					}
				}
				return &onTypeArea{
					kind:              areaHeader,
					rawStart:          headerStartAbs,
					rawEnd:            headerEndAbs,
					baseIndent:        4,
					firstLineNoIndent: false,
					nameRanges:        ranges,
				}
			}
		}
	}

	if cs.GlobalVars != nil {
		varStartAbs := cb.StartOffset + cs.GlobalVars.StartOffset
		regionEndRel := len(cb.Raw)
		if len(cs.Procedures) > 0 && cs.Procedures[0].StartOffset < regionEndRel {
			regionEndRel = cs.Procedures[0].StartOffset
		}
		if cs.DocStart >= 0 {
			if dl := lineStartPos(cb.Raw, cs.DocStart); dl < regionEndRel {
				regionEndRel = dl
			}
		}
		if regionEndRel < cs.GlobalVars.EndOffset {
			regionEndRel = cs.GlobalVars.EndOffset
		}
		varEndAbs := cb.StartOffset + regionEndRel
		if offset >= varStartAbs && offset <= varEndAbs {
			return &onTypeArea{
				kind:              areaVars,
				rawStart:          varStartAbs,
				rawEnd:            varEndAbs,
				baseIndent:        4,
				firstLineNoIndent: false,
			}
		}
	}
	return nil
}

// procAtRel returns the procedure whose span contains rel (an offset relative
// to the CODE section body), or nil.
func procAtRel(cs *cal.CodeSection, rel int) *cal.ProcDecl {
	idx := sort.Search(len(cs.Procedures), func(i int) bool {
		return cs.Procedures[i].EndOffset >= rel
	})
	if idx < len(cs.Procedures) {
		p := cs.Procedures[idx]
		if rel >= p.StartOffset && rel <= p.EndOffset {
			return p
		}
	}
	return nil
}

// --- Mode A: token triggers ---

func formatOnTypeToken(obj *objectfile.ObjectFile, offset int, ch string, cfg *config.Config, ws *objectfile.WorkspaceIndex) []TextEdit {
	triggerStart := offset - len(ch)
	if triggerStart < 0 || obj.Raw[triggerStart:offset] != ch {
		return nil
	}
	if ch == " " && onTypeSpaceAfterHeaderKeywordInVarBlock(obj, offset) {
		return nil
	}
	area := locateAreaAt(obj, offset)
	if area == nil {
		return formatOnTypeIncompleteHeaderToken(obj, offset, ch, cfg)
	}
	switch area.kind {
	case areaBody:
		if triggerStart < area.rawStart || offset > area.rawEnd {
			return nil
		}
		return formatOnTypeTokenInBody(obj, area, triggerStart, ch, cfg, ws)
	case areaVars:
		if triggerStart < area.rawStart || offset > area.rawEnd {
			return nil
		}
		return formatOnTypeTokenInVars(obj, area, triggerStart, cfg)
	case areaHeader:
		if triggerStart < area.rawStart || offset > area.rawEnd {
			return nil
		}
		return formatOnTypeTokenInHeader(obj, area, triggerStart, cfg)
	}
	return nil
}

func formatOnTypeTokenInBody(obj *objectfile.ObjectFile, area *onTypeArea, triggerStart int, ch string, cfg *config.Config, ws *objectfile.WorkspaceIndex) []TextEdit {
	body := obj.Raw[area.rawStart:area.rawEnd]
	tokens := cal.Lex(body)
	relTrigger := triggerStart - area.rawStart

	if i := tokenAtOffset(tokens, relTrigger); i >= 0 {
		switch tokens[i].Kind {
		case cal.TokString, cal.TokLineComment, cal.TokBlockComment:
			return nil
		}
	}
	tokIdx := tokenEndingAt(tokens, relTrigger)
	if tokIdx < 0 {
		return nil
	}
	tok := tokens[tokIdx]
	if tok.Kind != cal.TokIdent && tok.Kind != cal.TokQuotedIdent {
		return nil
	}

	var ed *textEdit
	if cfg.IsRuleEnabled(config.RuleKeywordCasing) && tok.Kind == cal.TokIdent {
		ed = keywordCasingEditForToken(tokens, tokIdx, ch, area.scope, area.osym, obj, ws)
	}
	if ed == nil && cfg.IsRuleEnabled(config.RuleIdentifierCasing) {
		ed = identifierCasingEditForToken(tokens, tokIdx, area.scope)
	}
	indent := firstTokenLineIndent(body, tokens, tok, area, cfg)
	if ed == nil {
		if indent == "" {
			return nil
		}
		return []TextEdit{{Start: area.rawStart + tok.Start, End: area.rawStart + tok.Start, NewText: indent}}
	}
	return []TextEdit{{
		Start:   area.rawStart + tok.Start,
		End:     area.rawStart + tok.End,
		NewText: indent + ed.newText,
	}}
}

// firstTokenLineIndent returns the CAL030 indentation for tok when it is the
// first token typed on a line that starts at column 0. Lines with leading
// whitespace or with another token before tok are left alone, so "" is returned.
func firstTokenLineIndent(body string, tokens []cal.Token, tok cal.Token, area *onTypeArea, cfg *config.Config) string {
	if !cfg.IsRuleEnabled(config.RuleIndentation) {
		return ""
	}
	if tok.Start != strings.LastIndexByte(body[:tok.Start], '\n')+1 {
		return ""
	}
	if tok.Line == 1 && area.firstLineNoIndent {
		return ""
	}
	var toks []cal.Token
	if strings.IndexByte(body, '{') != -1 {
		toks = tokens
	}
	markerRE, _ := cfg.Comments.Patterns()
	res, _ := indentCodeBodyWithTokens(body, toks, area.baseIndent, cfg.IndentSize(), area.firstLineNoIndent, map[int]bool{tok.Line: true}, markerRE)
	resLines := splitLinesKeepEOL(res)
	if tok.Line < 1 || tok.Line > len(resLines) {
		return ""
	}
	resText, _ := splitLineEOL(resLines[tok.Line-1])
	return strings.Repeat(" ", countLeadingSpaces(resText))
}

func keywordCasingEditForToken(tokens []cal.Token, i int, ch string, scope *localScope, osym *objectSymbols, obj *objectfile.ObjectFile, ws *objectfile.WorkspaceIndex) *textEdit {
	tok := tokens[i]
	if tok.Kind != cal.TokIdent {
		return nil
	}
	prev := cal.PrevCode(tokens, i-1)
	next := cal.NextCode(tokens, i+1)

	if prev != -1 && tokens[prev].Kind == cal.TokScope {
		return nil
	}
	if prev != -1 && tokens[prev].Kind == cal.TokDot {
		recvIdx := cal.PrevCode(tokens, prev-1)
		if isInteropVarDecl(chainRootVar(tokens, recvIdx, scope)) {
			return nil
		}
		if next != -1 && tokens[next].Kind == cal.TokLParen {
			if baseType, subtypeID, ok := directReceiverInfo(tokens, recvIdx, scope, osym); ok {
				customProc := false
				if schema := lookupObjectSchema(obj, ws, baseType, subtypeID); schema != nil && schema.HasProc(tok.Text) {
					customProc = true
				}
				if !customProc && cal.IsBuiltinMethodForType(baseType, tok.Text) {
					upper := strings.ToUpper(tok.Text)
					if tok.Text != upper {
						return &textEdit{start: tok.Start, end: tok.End, newText: upper}
					}
				}
			}
			return nil
		}
		if ch == ":" || ch == "." {
			return nil
		}
		if next != -1 {
			switch tokens[next].Kind {
			case cal.TokDot, cal.TokAssign, cal.TokPlusAssign, cal.TokMinusAssign, cal.TokMulAssign, cal.TokDivAssign, cal.TokColon:
				return nil
			}
		}
		if baseType, subtypeID, ok := directReceiverInfo(tokens, recvIdx, scope, osym); ok {
			if cal.IsZeroArgMethodForType(baseType, tok.Text) {
				if schema := lookupObjectSchema(obj, ws, baseType, subtypeID); schema != nil &&
					(schema.HasProc(tok.Text) || schema.HasField(tok.Text)) {
					return nil
				}
				upper := strings.ToUpper(tok.Text)
				if tok.Text != upper {
					return &textEdit{start: tok.Start, end: tok.End, newText: upper}
				}
			}
		}
		return nil
	}

	upper := strings.ToUpper(tok.Text)
	if cal.IsStatementKeyword(tok.Text) {
		if tok.Text != upper {
			return &textEdit{start: tok.Start, end: tok.End, newText: upper}
		}
		return nil
	}
	if next != -1 {
		switch tokens[next].Kind {
		case cal.TokAssign, cal.TokPlusAssign, cal.TokMinusAssign, cal.TokMulAssign, cal.TokDivAssign:
			return nil
		}
	}
	if ch == ":" {
		return nil
	}
	if scope.knownNameAt(tokens, i) {
		return nil
	}
	if !pascalCaseBuiltinObjects[upper] && cal.IsGlobalBuiltin(tok.Text) {
		if (next != -1 && tokens[next].Kind == cal.TokLParen) || cal.IsZeroArgGlobalBuiltin(tok.Text) {
			if tok.Text != upper {
				return &textEdit{start: tok.Start, end: tok.End, newText: upper}
			}
		}
	}
	return nil
}

// applyZeroArgDotMethodsOnLines uppercases uncalled zero-argument built-in
// dot methods (e.g. "cust.findfirst;" or "IF cust.isempty THEN") on the given
// lines, using the same receiver/type/schema guards as keywordCasingEditForToken.
func applyZeroArgDotMethodsOnLines(body string, changedLines map[int]bool, scope *localScope, osym *objectSymbols, obj *objectfile.ObjectFile, ws *objectfile.WorkspaceIndex) (string, bool) {
	tokens := cal.Lex(body)
	var edits []textEdit
	for i, tok := range tokens {
		if tok.Kind != cal.TokIdent {
			continue
		}
		if changedLines != nil && !changedLines[tok.Line] {
			continue
		}
		prev := cal.PrevCode(tokens, i-1)
		if prev == -1 || tokens[prev].Kind != cal.TokDot {
			continue
		}
		recvIdx := cal.PrevCode(tokens, prev-1)
		if isInteropVarDecl(chainRootVar(tokens, recvIdx, scope)) {
			continue
		}
		next := cal.NextCode(tokens, i+1)
		if next != -1 {
			switch tokens[next].Kind {
			case cal.TokLParen, cal.TokDot, cal.TokAssign, cal.TokPlusAssign, cal.TokMinusAssign, cal.TokMulAssign, cal.TokDivAssign, cal.TokColon:
				continue
			}
		}
		baseType, subtypeID, ok := directReceiverInfo(tokens, recvIdx, scope, osym)
		if !ok || !cal.IsZeroArgMethodForType(baseType, tok.Text) {
			continue
		}
		if schema := lookupObjectSchema(obj, ws, baseType, subtypeID); schema != nil &&
			(schema.HasProc(tok.Text) || schema.HasField(tok.Text)) {
			continue
		}
		upper := strings.ToUpper(tok.Text)
		if tok.Text != upper {
			edits = append(edits, textEdit{start: tok.Start, end: tok.End, newText: upper})
		}
	}
	if len(edits) == 0 {
		return body, false
	}
	res := applyTextEdits(body, edits)
	return res, res != body
}

func identifierCasingEditForToken(tokens []cal.Token, i int, scope *localScope) *textEdit {
	tok := tokens[i]
	if tok.Kind != cal.TokIdent && tok.Kind != cal.TokQuotedIdent {
		return nil
	}
	fieldArgs := recordFieldArgumentTokens(tokens, scope)
	if fieldArgs[i] || isMemberAccess(tokens, i) {
		return nil
	}
	if tok.Kind == cal.TokIdent && cal.IsStatementKeyword(tok.Text) {
		return nil
	}
	curName := tok.IdentName()
	if expected, ok := scope.canonicalNameAt(tokens, i); ok && curName != expected {
		return &textEdit{
			start:   tok.Start,
			end:     tok.End,
			newText: cal.FormatIdent(expected, tok.Kind == cal.TokQuotedIdent),
		}
	}
	return nil
}

func formatOnTypeTokenInHeader(obj *objectfile.ObjectFile, area *onTypeArea, triggerStart int, cfg *config.Config) []TextEdit {
	if !cfg.IsRuleEnabled(config.RuleKeywordCasing) {
		return nil
	}
	header := obj.Raw[area.rawStart:area.rawEnd]
	tokens := cal.Lex(header)
	relTrigger := triggerStart - area.rawStart

	if i := tokenAtOffset(tokens, relTrigger); i >= 0 {
		switch tokens[i].Kind {
		case cal.TokString, cal.TokLineComment, cal.TokBlockComment:
			return nil
		}
	}
	tokIdx := tokenEndingAt(tokens, relTrigger)
	if tokIdx < 0 {
		return nil
	}
	tok := tokens[tokIdx]
	if tok.Kind != cal.TokIdent {
		return nil
	}
	absStart, absEnd := area.rawStart+tok.Start, area.rawStart+tok.End
	for _, r := range area.nameRanges {
		if absStart == r[0] || absEnd == r[1] {
			return nil
		}
	}
	next := cal.NextCode(tokens, tokIdx+1)
	if next != -1 {
		if tokens[next].Kind == cal.TokColon || tokens[next].Kind == cal.TokAt {
			return nil
		}
	}
	if isMemberAccess(tokens, tokIdx) {
		return nil
	}
	if !cal.IsDeclKeyword(tok.Text) {
		return nil
	}
	upper := strings.ToUpper(tok.Text)
	if tok.Text == upper {
		return nil
	}
	return []TextEdit{{Start: absStart, End: absEnd, NewText: upper}}
}

func formatOnTypeTokenInVars(obj *objectfile.ObjectFile, area *onTypeArea, triggerStart int, cfg *config.Config) []TextEdit {
	s := obj.Raw[area.rawStart:area.rawEnd]
	tokens := cal.Lex(s)
	pos := triggerStart - area.rawStart
	if i := tokenAtOffset(tokens, pos); i >= 0 {
		switch tokens[i].Kind {
		case cal.TokString, cal.TokLineComment, cal.TokBlockComment:
			return nil
		}
	}
	tokIdx := tokenEndingAt(tokens, pos)
	if tokIdx < 0 {
		return nil
	}
	fullTok := tokens[tokIdx]
	if fullTok.Kind != cal.TokIdent {
		return nil
	}

	lines := splitLinesKeepEOL(s)
	lineNo := fullTok.Line
	if lineNo < 1 || lineNo > len(lines) {
		return nil
	}
	lineStart := 0
	for i := 0; i < lineNo-1; i++ {
		lineStart += len(lines[i])
	}
	line := lines[lineNo-1]
	lineText, _ := splitLineEOL(line)
	lineTokens := cal.Lex(lineText)
	linePos := pos - lineStart
	lineTokIdx := tokenEndingAt(lineTokens, linePos)
	if lineTokIdx < 0 {
		return nil
	}
	ltok := lineTokens[lineTokIdx]
	if ltok.Kind != cal.TokIdent {
		return nil
	}

	// Standalone VAR header line: only the VAR word itself.
	var codeToks []cal.Token
	for _, t := range lineTokens {
		if t.IsTrivia() || t.Kind == cal.TokEOF {
			continue
		}
		codeToks = append(codeToks, t)
	}
	if len(codeToks) == 1 && codeToks[0].IsWord("VAR") && codeToks[0].Start == ltok.Start {
		newText := ltok.Text
		if cfg.IsRuleEnabled(config.RuleKeywordCasing) {
			newText = strings.ToUpper(ltok.Text)
		}
		indent := ""
		if ltok.Start == 0 && cfg.IsRuleEnabled(config.RuleIndentation) && area.baseIndent > 0 && !(lineNo == 1 && area.firstLineNoIndent) {
			indent = strings.Repeat(" ", area.baseIndent)
		}
		if newText == ltok.Text && indent == "" {
			return nil
		}
		start := area.rawStart + lineStart + ltok.Start
		if newText == ltok.Text {
			return []TextEdit{{Start: start, End: start, NewText: indent}}
		}
		return []TextEdit{{Start: start, End: area.rawStart + lineStart + ltok.End, NewText: indent + newText}}
	}

	if !cfg.IsRuleEnabled(config.RuleKeywordCasing) {
		return nil
	}

	// Declaration line: only uppercase declaration keywords AFTER ':'.
	hasColonBefore := false
	for _, t := range lineTokens {
		if t.Kind == cal.TokColon && t.End <= ltok.Start {
			hasColonBefore = true
			break
		}
	}
	if !hasColonBefore {
		return nil
	}
	if isMemberAccess(lineTokens, lineTokIdx) {
		return nil
	}
	next := cal.NextCode(lineTokens, lineTokIdx+1)
	if next != -1 && lineTokens[next].Kind == cal.TokAt {
		return nil
	}
	if !cal.IsDeclKeyword(ltok.Text) {
		return nil
	}
	upper := strings.ToUpper(ltok.Text)
	if ltok.Text == upper {
		return nil
	}
	return []TextEdit{{Start: area.rawStart + lineStart + ltok.Start, End: area.rawStart + lineStart + ltok.End, NewText: upper}}
}

// --- Mode B: semicolon trigger ---

func formatOnTypeSemicolon(obj *objectfile.ObjectFile, offset int, cfg *config.Config, ws *objectfile.WorkspaceIndex) []TextEdit {
	if offset <= 0 || offset > len(obj.Raw) || obj.Raw[offset-1] != ';' {
		return nil
	}
	semiPos := offset - 1
	area := locateAreaAt(obj, offset)
	if area == nil {
		return nil
	}
	switch area.kind {
	case areaBody:
		if semiPos < area.rawStart || offset > area.rawEnd {
			return nil
		}
		return formatSemicolonInBody(obj, area, semiPos, offset, cfg, ws)
	case areaVars:
		if semiPos < area.rawStart || offset > area.rawEnd {
			return nil
		}
		return formatSemicolonInVars(obj, area, semiPos, offset, cfg)
	default:
		return nil
	}
}

func formatSemicolonInBody(obj *objectfile.ObjectFile, area *onTypeArea, semiPos, offset int, cfg *config.Config, ws *objectfile.WorkspaceIndex) []TextEdit {
	body := obj.Raw[area.rawStart:area.rawEnd]
	tokens := cal.Lex(body)
	relSemi := semiPos - area.rawStart
	idx := -1
	for i := range tokens {
		if tokens[i].Kind == cal.TokSemi && tokens[i].Start <= relSemi && relSemi < tokens[i].End {
			idx = i
			break
		}
	}
	if idx < 0 {
		return nil
	}
	targetLine := tokens[idx].Line
	if targetLine < 1 {
		return nil
	}

	cur := body
	changedLines := map[int]bool{targetLine: true}

	if cfg.IsRuleEnabled(config.RuleKeywordCasing) {
		if next, changed := applyKeywordCasingForObjectWithTokens(cur, nil, changedLines, area.scope, area.osym, obj, ws); changed {
			cur = next
		}
		if next, changed := applyZeroArgDotMethodsOnLines(cur, changedLines, area.scope, area.osym, obj, ws); changed {
			cur = next
		}
	}
	if cfg.IsRuleEnabled(config.RuleIdentifierCasing) {
		if edits, _ := fixIdentifierCasingEdits(cur, area.scope, changedLines, obj, area.rawStart, false); len(edits) > 0 {
			cur = applyTextEdits(cur, edits)
		}
	}
	if cfg.IsRuleEnabled(config.RuleBlankLinesAndSemicols) {
		if next, changed := collapseDuplicateSemicolonsOnLine(cur, targetLine); changed {
			cur = next
		}
	}
	if cfg.IsRuleEnabled(config.RuleSpacing) {
		var toks []cal.Token
		if strings.IndexByte(cur, '{') != -1 {
			toks = cal.Lex(cur)
		}
		if next, changed := applySpacingWithTokens(cur, toks, changedLines); changed {
			cur = next
		}
	}
	if cfg.IsRuleEnabled(config.RuleIndentation) {
		var toks []cal.Token
		if strings.IndexByte(cur, '{') != -1 {
			toks = cal.Lex(cur)
		}
		markerRE, _ := cfg.Comments.Patterns()
		if next, changed := indentCodeBodyWithTokens(cur, toks, area.baseIndent, cfg.IndentSize(), area.firstLineNoIndent, changedLines, markerRE); changed {
			cur = next
		}
	}
	if cur == body {
		return nil
	}
	return lineTextEdits(area.rawStart, body, cur, targetLine)
}

func collapseDuplicateSemicolonsOnLine(body string, targetLine int) (string, bool) {
	tokens := cal.Lex(body)
	var edits []textEdit
	for i := 0; i < len(tokens); i++ {
		if tokens[i].Kind != cal.TokSemi || tokens[i].Line != targetLine {
			continue
		}
		next := cal.NextCode(tokens, i+1)
		if next == -1 || tokens[next].Kind != cal.TokSemi || tokens[next].Line != targetLine {
			continue
		}
		hasComment := false
		for k := i + 1; k < next; k++ {
			if tokens[k].IsComment() {
				hasComment = true
				break
			}
		}
		if !hasComment {
			edits = append(edits, textEdit{start: tokens[i].End, end: tokens[next].End, newText: ""})
		}
	}
	if len(edits) == 0 {
		return body, false
	}
	res := applyTextEdits(body, edits)
	return res, res != body
}

func formatSemicolonInVars(obj *objectfile.ObjectFile, area *onTypeArea, semiPos, offset int, cfg *config.Config) []TextEdit {
	s := obj.Raw[area.rawStart:area.rawEnd]
	tokens := cal.Lex(s)
	relSemi := semiPos - area.rawStart
	idx := -1
	for i := range tokens {
		if tokens[i].Kind == cal.TokSemi && tokens[i].Start <= relSemi && relSemi < tokens[i].End {
			idx = i
			break
		}
	}
	if idx < 0 {
		return nil
	}
	lines := splitLinesKeepEOL(s)
	lineNo := tokens[idx].Line
	if lineNo < 1 || lineNo > len(lines) {
		return nil
	}
	lineIdx := lineNo - 1
	lineStart := 0
	for i := 0; i < lineIdx; i++ {
		lineStart += len(lines[i])
	}
	line := lines[lineIdx]
	text, _ := splitLineEOL(line)
	trimmed := strings.TrimSpace(text)
	if trimmed == "" || strings.HasPrefix(trimmed, "'") {
		return nil
	}
	lineTokens := cal.Lex(text)
	hasColon := false
	for _, t := range lineTokens {
		if t.Kind == cal.TokColon {
			hasColon = true
			break
		}
	}
	if !hasColon {
		return nil
	}
	newText := formatVarDeclLine(text, cfg, area, lineIdx)
	if newText == text {
		return nil
	}
	if ed, ok := diffLineEdit(area.rawStart+lineStart, text, newText); ok {
		return []TextEdit{ed}
	}
	return nil
}

func formatVarDeclLine(text string, cfg *config.Config, area *onTypeArea, lineIdx int) string {
	cur := text
	if cfg.IsRuleEnabled(config.RuleKeywordCasing) {
		cur = uppercaseDeclKeywordsAfterColon(cur)
	}
	if cfg.IsRuleEnabled(config.RuleSpacing) {
		cur = strings.TrimRight(cur, " \t")
	}
	if cfg.IsRuleEnabled(config.RuleIndentation) {
		trimmed := strings.TrimSpace(cur)
		if lineIdx == 0 && area.firstLineNoIndent {
			cur = trimmed
		} else {
			cur = strings.Repeat(" ", area.baseIndent+cfg.IndentSize()) + trimmed
		}
	}
	return cur
}

func uppercaseDeclKeywordsAfterColon(text string) string {
	tokens := cal.Lex(text)
	colonIdx := -1
	for i, tok := range tokens {
		if tok.Kind == cal.TokColon {
			colonIdx = i
			break
		}
	}
	if colonIdx < 0 {
		return text
	}
	var edits []textEdit
	for i := colonIdx + 1; i < len(tokens); i++ {
		tok := tokens[i]
		if tok.Kind != cal.TokIdent {
			continue
		}
		if isMemberAccess(tokens, i) {
			continue
		}
		next := cal.NextCode(tokens, i+1)
		if next != -1 && tokens[next].Kind == cal.TokAt {
			continue
		}
		if !cal.IsDeclKeyword(tok.Text) {
			continue
		}
		upper := strings.ToUpper(tok.Text)
		if tok.Text != upper {
			edits = append(edits, textEdit{start: tok.Start, end: tok.End, newText: upper})
		}
	}
	if len(edits) == 0 {
		return text
	}
	return applyTextEdits(text, edits)
}

// --- Mode C: newline trigger ---

func formatOnTypeNewline(obj *objectfile.ObjectFile, offset int, cfg *config.Config, ws *objectfile.WorkspaceIndex) []TextEdit {
	if offset <= 0 || offset > len(obj.Raw) {
		return nil
	}
	if edits, handled := formatNewlineAfterProcedureHeader(obj, offset, cfg); handled {
		return edits
	}
	if edits := formatNewlineInsertProcVar(obj, offset, cfg); edits != nil {
		return edits
	}
	area := locateAreaAt(obj, offset)
	if area == nil {
		return nil
	}
	switch area.kind {
	case areaBody:
		return formatNewlineInBody(obj, area, offset, cfg, ws)
	case areaVars:
		return formatNewlineInVars(obj, area, offset, cfg)
	default:
		return nil
	}
}

// formatNewlineAfterProcedureHeader inserts BEGIN ... END; when Enter is
// pressed at the end of a completed procedure/event header in CODE that has no
// local VAR section or body yet. When the procedure already has a body, it
// returns handled=false so formatNewlineInsertProcVar can offer an empty VAR
// section instead.
func formatNewlineAfterProcedureHeader(obj *objectfile.ObjectFile, offset int, cfg *config.Config) ([]TextEdit, bool) {
	if obj == nil || obj.Code == nil {
		return nil, false
	}
	cb := obj.Code
	if offset < cb.StartOffset || offset > cb.EndOffset {
		return nil, false
	}
	raw := cb.Raw
	rel := offset - cb.StartOffset
	if rel <= 0 || rel > len(raw) {
		return nil, false
	}

	curLineStartRel := lineStartPos(raw, rel)
	if curLineStartRel <= 0 || raw[curLineStartRel-1] != '\n' {
		return nil, false
	}
	curLineTextEndRel := len(raw)
	curLineEndRel := len(raw)
	if nl := strings.IndexByte(raw[curLineStartRel:], '\n'); nl >= 0 {
		nlIdx := curLineStartRel + nl
		curLineTextEndRel = nlIdx
		if curLineTextEndRel > curLineStartRel && raw[curLineTextEndRel-1] == '\r' {
			curLineTextEndRel--
		}
		curLineEndRel = nlIdx + 1
	}
	if rel > curLineTextEndRel {
		return nil, false
	}
	if strings.TrimSpace(raw[curLineStartRel:curLineTextEndRel]) != "" {
		return nil, false
	}

	prevLineEndWithEOL := curLineStartRel - 1
	prevLineStartRel := lineStartPos(raw, prevLineEndWithEOL)
	prevLineTextEndRel := prevLineEndWithEOL
	if prevLineTextEndRel > prevLineStartRel && raw[prevLineTextEndRel-1] == '\r' {
		prevLineTextEndRel--
	}
	if prevLineTextEndRel <= prevLineStartRel {
		return nil, false
	}

	cs := obj.CodeSection()
	if cs == nil {
		return nil, false
	}
	if onTypeCodeRelProtected(cs, raw, rel) || onTypeCodeRelProtected(cs, raw, prevLineTextEndRel) {
		return nil, false
	}
	if onTypeLineInVarBlock(cs, raw, prevLineStartRel) || onTypeInsideUnclosedHeader(cs, raw, prevLineTextEndRel) {
		return nil, false
	}

	idx := sort.Search(len(cs.Procedures), func(i int) bool {
		return cs.Procedures[i].StartOffset > prevLineTextEndRel
	}) - 1
	if idx < 0 {
		return nil, false
	}
	proc := cs.Procedures[idx]
	if proc == nil || proc.HeaderStart < 0 || proc.HeaderStart > prevLineTextEndRel {
		return nil, false
	}
	if proc.HeaderEnd > 0 && proc.HeaderEnd <= prevLineStartRel {
		return nil, false
	}

	headerStartRel := proc.HeaderStart
	headerTokens := cal.Lex(raw[headerStartRel:prevLineTextEndRel])
	hasSemi, lastCodeEndInSlice, ok := validateOnTypeProcedureHeader(headerTokens)
	if !ok {
		return nil, false
	}
	lastCodeEndRel := headerStartRel + lastCodeEndInSlice
	if lastCodeEndRel <= prevLineStartRel || lastCodeEndRel > prevLineTextEndRel {
		return nil, false
	}
	if hasSemi && proc.HeaderEnd > 0 && lastCodeEndRel != proc.HeaderEnd {
		return nil, false
	}

	insertBody, nextDecl := onTypeProcedureBodyInsertion(raw, rel)
	if !insertBody {
		return nil, false
	}

	prevText := raw[prevLineStartRel:prevLineTextEndRel]
	newPrev := prevText
	if cfg.IsRuleEnabled(config.RuleKeywordCasing) {
		newPrev = uppercaseProcedureHeaderKeywords(newPrev, prevLineStartRel, proc)
	}
	if !hasSemi {
		pos := lastCodeEndRel - prevLineStartRel
		if pos >= 0 && pos <= len(newPrev) {
			newPrev = newPrev[:pos] + ";" + newPrev[pos:]
		}
	}
	if cfg.IsRuleEnabled(config.RuleIndentation) && proc.HeaderStart >= prevLineStartRel && proc.HeaderStart < prevLineTextEndRel {
		newPrev = strings.Repeat(" ", 4) + strings.TrimLeft(newPrev, " \t")
	}

	prevLineEOL := raw[prevLineTextEndRel:curLineStartRel]
	eol := onTypeNewlineEOL(obj.Raw, prevLineEOL, cfg)
	baseIndent := strings.Repeat(" ", 4)
	bodyIndent := strings.Repeat(" ", 4+cfg.IndentSize())

	var edits []TextEdit
	endLine := baseIndent + "END;" + eol
	if cfg.IsRuleEnabled(config.RuleBlankLinesAndSemicols) {
		if idx > 0 {
			if pos, ok := procedureSeparatorPos(raw, cs.Procedures[idx-1], proc); ok {
				at := cb.StartOffset + pos
				edits = append(edits, TextEdit{Start: at, End: at, NewText: eol})
			}
		}
		if nextDecl >= curLineEndRel && strings.Trim(raw[curLineEndRel:nextDecl], " \t") == "" {
			endLine += eol
		}
	}
	if newPrev != prevText {
		if ed, ok := diffLineEdit(cb.StartOffset+prevLineStartRel, prevText, newPrev); ok {
			edits = append(edits, ed)
		}
	}
	curLineStartAbs := cb.StartOffset + curLineStartRel
	curLineTextEndAbs := cb.StartOffset + curLineTextEndRel
	curLineEndAbs := cb.StartOffset + curLineEndRel
	if curLineEndRel > curLineTextEndRel {
		edits = append(edits,
			TextEdit{Start: curLineStartAbs, End: curLineTextEndAbs, NewText: baseIndent + "BEGIN" + eol + bodyIndent},
			TextEdit{Start: curLineEndAbs, End: curLineEndAbs, NewText: endLine},
		)
	} else {
		edits = append(edits, TextEdit{
			Start:   curLineStartAbs,
			End:     curLineTextEndAbs,
			NewText: baseIndent + "BEGIN" + eol + bodyIndent + eol + baseIndent + "END;",
		})
	}
	return edits, true
}

// onTypeCodeRelProtected reports whether rel lies inside a procedure body,
// local/global VAR block, or the trailing Documentation trigger.
func onTypeCodeRelProtected(cs *cal.CodeSection, raw string, rel int) bool {
	if cs == nil || rel < 0 || rel > len(raw) {
		return true
	}
	if cs.DocStart >= 0 {
		docEnd := cs.DocEnd
		if docEnd < cs.DocStart {
			docEnd = len(raw)
		}
		if rel >= cs.DocStart && rel <= docEnd {
			return true
		}
	}
	if cs.GlobalVars != nil {
		regionEnd := len(raw)
		if len(cs.Procedures) > 0 && cs.Procedures[0].StartOffset < regionEnd {
			regionEnd = cs.Procedures[0].StartOffset
		}
		if cs.DocStart >= 0 {
			if dl := lineStartPos(raw, cs.DocStart); dl < regionEnd {
				regionEnd = dl
			}
		}
		if regionEnd < cs.GlobalVars.EndOffset {
			regionEnd = cs.GlobalVars.EndOffset
		}
		if rel >= cs.GlobalVars.StartOffset && rel <= regionEnd {
			return true
		}
	}
	for _, p := range cs.Procedures {
		if p == nil {
			continue
		}
		if p.BodyStart >= 0 && p.BodyEnd > p.BodyStart {
			bs := lineStartPos(raw, p.BodyStart)
			if rel >= bs && rel <= p.BodyEnd {
				return true
			}
		}
		if p.LocalVars != nil {
			if rel >= p.LocalVars.StartOffset && rel <= p.LocalVars.EndOffset {
				return true
			}
		}
	}
	return false
}

// onTypeSpaceAfterHeaderKeywordInVarBlock reports whether the space at offset
// follows a LOCAL/PROCEDURE word on a line inside a VAR block. The parser can
// treat such a word as the start of a spurious procedure header, so this guard
// keeps header keyword formatting out of VAR declarations.
func onTypeSpaceAfterHeaderKeywordInVarBlock(obj *objectfile.ObjectFile, offset int) bool {
	if obj == nil || obj.Code == nil {
		return false
	}
	cb := obj.Code
	if offset < cb.StartOffset || offset > cb.EndOffset {
		return false
	}
	raw := cb.Raw
	rel := offset - cb.StartOffset
	if rel <= 0 || rel > len(raw) || raw[rel-1] != ' ' {
		return false
	}
	lineStartRel := lineStartPos(raw, rel)
	linePrefix := raw[lineStartRel:rel]
	tokens := cal.Lex(linePrefix)
	tokIdx := tokenEndingAt(tokens, len(linePrefix)-1)
	if tokIdx < 0 {
		return false
	}
	tok := tokens[tokIdx]
	if tok.Kind != cal.TokIdent {
		return false
	}
	if !strings.EqualFold(tok.Text, "LOCAL") && !strings.EqualFold(tok.Text, "PROCEDURE") {
		return false
	}
	cs := obj.CodeSection()
	if cs == nil {
		return false
	}
	return onTypeLineInVarBlock(cs, raw, lineStartRel)
}

// onTypeLineInVarBlock reports whether the line starting at lineStartRel is
// indented inside a global or local VAR block.
func onTypeLineInVarBlock(cs *cal.CodeSection, raw string, lineStartRel int) bool {
	if cs == nil || lineStartRel <= 0 || lineStartRel > len(raw) {
		return false
	}
	latest := -1
	consider := func(start int) {
		if start >= 0 && start < lineStartRel && start > latest {
			latest = start
		}
	}
	if cs.GlobalVars != nil {
		consider(cs.GlobalVars.StartOffset)
	}
	for _, p := range cs.Procedures {
		if p != nil && p.LocalVars != nil {
			consider(p.LocalVars.StartOffset)
		}
	}
	if latest < 0 {
		return false
	}
	varLineStart := lineStartPos(raw, latest)
	varIndent := countLeadingSpaces(raw[varLineStart:])
	tokenIndent := countLeadingSpaces(raw[lineStartRel:])
	if tokenIndent <= varIndent {
		return false
	}
	pos := lineEndPos(raw, latest)
	for pos < lineStartRel {
		next := lineEndPos(raw, pos)
		text, _ := splitLineEOL(raw[pos:next])
		if strings.TrimSpace(text) != "" && countLeadingSpaces(text) <= varIndent {
			toks := cal.Lex(text)
			if idx := cal.NextCode(toks, 0); idx != -1 {
				t := toks[idx]
				if t.Kind == cal.TokLBracket || (t.Kind == cal.TokIdent &&
					(t.IsWord("BEGIN") || t.IsWord("PROCEDURE") || t.IsWord("LOCAL") || t.IsWord("EVENT"))) {
					return false
				}
			}
		}
		if next <= pos {
			break
		}
		pos = next
	}
	return true
}

// onTypeInsideUnclosedHeader reports whether posRel lies inside the unclosed
// parameter list of an earlier procedure header.
func onTypeInsideUnclosedHeader(cs *cal.CodeSection, raw string, posRel int) bool {
	if cs == nil || posRel <= 0 || posRel > len(raw) {
		return false
	}
	for _, p := range cs.Procedures {
		if p == nil || p.HeaderStart < 0 || p.HeaderStart >= posRel || p.HeaderEnd != 0 {
			continue
		}
		depth := 0
		for _, t := range cal.Lex(raw[p.HeaderStart:posRel]) {
			if t.IsTrivia() || t.Kind == cal.TokEOF {
				continue
			}
			switch t.Kind {
			case cal.TokLParen:
				depth++
			case cal.TokRParen:
				if depth > 0 {
					depth--
				}
			}
		}
		if depth > 0 {
			return true
		}
	}
	return false
}

// validateOnTypeProcedureHeader checks that tokens form a complete procedure
// or event header (balanced parameter list, optional complete return type) and
// returns whether it ends with ';' and the end offset of its last code token.
func validateOnTypeProcedureHeader(tokens []cal.Token) (hasSemi bool, lastCodeEnd int, ok bool) {
	code := make([]cal.Token, 0, len(tokens))
	for _, t := range tokens {
		if t.IsTrivia() || t.Kind == cal.TokEOF {
			continue
		}
		code = append(code, t)
	}
	if len(code) == 0 {
		return false, 0, false
	}
	i := 0
	first := code[0]
	if first.Kind != cal.TokIdent {
		return false, 0, false
	}
	isEvent := false
	switch strings.ToUpper(first.Text) {
	case "LOCAL":
		i++
		if i >= len(code) || code[i].Kind != cal.TokIdent || !strings.EqualFold(code[i].Text, "PROCEDURE") {
			return false, 0, false
		}
		i++
	case "PROCEDURE":
		i++
	case "EVENT":
		isEvent = true
		i++
	default:
		return false, 0, false
	}
	if isEvent {
		nameStart := i
		for i < len(code) && code[i].Kind != cal.TokLParen && code[i].Kind != cal.TokSemi {
			switch code[i].Kind {
			case cal.TokIdent, cal.TokQuotedIdent, cal.TokNumber, cal.TokAt, cal.TokScope, cal.TokDot:
			default:
				return false, 0, false
			}
			i++
		}
		if i == nameStart || i >= len(code) || code[i].Kind != cal.TokLParen {
			return false, 0, false
		}
	} else {
		if i >= len(code) || (code[i].Kind != cal.TokIdent && code[i].Kind != cal.TokQuotedIdent) {
			return false, 0, false
		}
		i++
		if i < len(code) && code[i].Kind == cal.TokAt {
			i++
			if i >= len(code) || code[i].Kind != cal.TokNumber {
				return false, 0, false
			}
			i++
		}
		if i >= len(code) || code[i].Kind != cal.TokLParen {
			return false, 0, false
		}
	}

	depth := 0
	rparen := -1
	for j := i; j < len(code); j++ {
		switch code[j].Kind {
		case cal.TokLParen:
			depth++
		case cal.TokRParen:
			depth--
			if depth == 0 {
				rparen = j
			}
		}
		if rparen >= 0 {
			break
		}
	}
	if rparen < 0 {
		return false, 0, false
	}
	i = rparen + 1
	lastIdx := rparen
	if i >= len(code) {
		return false, code[lastIdx].End, true
	}
	if code[i].Kind == cal.TokSemi {
		if i != len(code)-1 {
			return false, 0, false
		}
		return true, code[i].End, true
	}
	if code[i].Kind == cal.TokIdent || code[i].Kind == cal.TokQuotedIdent {
		i++
		if i < len(code) && code[i].Kind == cal.TokAt {
			i++
			if i >= len(code) || code[i].Kind != cal.TokNumber {
				return false, 0, false
			}
			i++
		}
	}
	if i >= len(code) || code[i].Kind != cal.TokColon {
		return false, 0, false
	}
	i++
	if i >= len(code) || code[i].Kind == cal.TokSemi {
		return false, 0, false
	}
	for i < len(code) {
		if code[i].Kind == cal.TokSemi {
			if i != len(code)-1 {
				return false, 0, false
			}
			hasSemi = true
			lastIdx = i
			break
		}
		lastIdx = i
		i++
	}
	return hasSemi, code[lastIdx].End, true
}

// onTypeProcedureBodyInsertion reports whether a body is missing and the
// offset of the next declaration, if any. A header missing its semicolon
// can absorb the next declaration in the parser, so use the tokens here.
func onTypeProcedureBodyInsertion(raw string, rel int) (insert bool, nextDecl int) {
	if rel < 0 || rel > len(raw) {
		return false, -1
	}
	tokens := cal.Lex(raw[rel:])
	first := cal.NextCode(tokens, 0)
	if first == -1 {
		return true, -1
	}
	tok := tokens[first]
	if tok.Kind == cal.TokLBracket || tok.IsWord("PROCEDURE") || tok.IsWord("LOCAL") || tok.IsWord("EVENT") {
		return true, rel + tok.Start
	}
	// BEGIN ... END. is the documentation trigger.
	if tok.IsWord("BEGIN") {
		if end := findOnTypeMatchingEnd(tokens, first); end >= 0 {
			after := cal.NextCode(tokens, end+1)
			return after != -1 && tokens[after].Kind == cal.TokDot, -1
		}
	}
	return false, -1
}

func findOnTypeMatchingEnd(tokens []cal.Token, beginIdx int) int {
	depth := 0
	for i := beginIdx; i < len(tokens); i++ {
		t := tokens[i]
		if t.IsTrivia() || t.Kind == cal.TokEOF || t.Kind != cal.TokIdent {
			continue
		}
		switch strings.ToUpper(t.Text) {
		case "BEGIN", "CASE":
			depth++
		case "END":
			depth--
			if depth == 0 {
				return i
			}
			if depth < 0 {
				return -1
			}
		}
	}
	return -1
}

func onTypeNewlineEOL(raw, prevLineEOL string, cfg *config.Config) string {
	if prevLineEOL == "\r\n" || strings.Contains(raw, "\r\n") {
		return "\r\n"
	}
	if cfg != nil {
		switch strings.ToLower(cfg.LineEnding) {
		case "lf":
			return "\n"
		case "crlf":
			return "\r\n"
		}
	}
	if strings.Contains(raw, "\n") {
		return "\n"
	}
	return "\r\n"
}

func uppercaseProcedureHeaderKeywords(prevText string, prevLineStartRel int, proc *cal.ProcDecl) string {
	var names [][2]int
	if proc.NameStart >= 0 && proc.NameEnd > proc.NameStart {
		names = append(names, [2]int{proc.NameStart, proc.NameEnd})
	}
	if proc.ReturnVar != nil && proc.ReturnVar.NameStart >= 0 && proc.ReturnVar.NameEnd > proc.ReturnVar.NameStart {
		names = append(names, [2]int{proc.ReturnVar.NameStart, proc.ReturnVar.NameEnd})
	}
	for _, p := range proc.Params {
		if p != nil && p.NameStart >= 0 && p.NameEnd > p.NameStart {
			names = append(names, [2]int{p.NameStart, p.NameEnd})
		}
	}
	tokens := cal.Lex(prevText)
	var edits []textEdit
	for i, tok := range tokens {
		if tok.Kind != cal.TokIdent {
			continue
		}
		absStart := prevLineStartRel + tok.Start
		absEnd := prevLineStartRel + tok.End
		protected := false
		for _, r := range names {
			if absStart < r[1] && absEnd > r[0] {
				protected = true
				break
			}
		}
		if protected {
			continue
		}
		if next := cal.NextCode(tokens, i+1); next != -1 && tokens[next].Kind == cal.TokAt {
			continue
		}
		if !isOnTypeHeaderKeyword(tok.Text) {
			continue
		}
		upper := strings.ToUpper(tok.Text)
		if tok.Text != upper {
			edits = append(edits, textEdit{start: tok.Start, end: tok.End, newText: upper})
		}
	}
	if len(edits) == 0 {
		return prevText
	}
	return applyTextEdits(prevText, edits)
}

func isOnTypeHeaderKeyword(s string) bool {
	switch strings.ToUpper(s) {
	case "LOCAL", "PROCEDURE", "EVENT", "VAR", "TEMPORARY", "ARRAY", "OF":
		return true
	}
	return false
}

// formatOnTypeIncompleteHeaderToken handles space after a leading LOCAL or
// PROCEDURE keyword on a top-level CODE line before the header semicolon has
// been typed (so the parser has no completed header area yet).
func formatOnTypeIncompleteHeaderToken(obj *objectfile.ObjectFile, offset int, ch string, cfg *config.Config) []TextEdit {
	if ch != " " || obj == nil || obj.Code == nil {
		return nil
	}
	cb := obj.Code
	if offset < cb.StartOffset || offset > cb.EndOffset {
		return nil
	}
	raw := cb.Raw
	rel := offset - cb.StartOffset
	if rel <= 0 || rel > len(raw) || raw[rel-1] != ' ' {
		return nil
	}
	lineStartRel := lineStartPos(raw, rel)
	linePrefix := raw[lineStartRel:rel]
	tokens := cal.Lex(linePrefix)
	tokIdx := tokenEndingAt(tokens, len(linePrefix)-1)
	if tokIdx < 0 {
		return nil
	}
	tok := tokens[tokIdx]
	if tok.Kind != cal.TokIdent {
		return nil
	}
	word := strings.ToUpper(tok.Text)
	if word != "LOCAL" && word != "PROCEDURE" {
		return nil
	}
	cs := obj.CodeSection()
	if cs == nil {
		return nil
	}
	if onTypeCodeRelProtected(cs, raw, rel) {
		return nil
	}
	tokenStartRel := lineStartRel + tok.Start
	if onTypeLineInVarBlock(cs, raw, lineStartRel) || onTypeInsideUnclosedHeader(cs, raw, tokenStartRel) {
		return nil
	}
	idx := sort.Search(len(cs.Procedures), func(i int) bool {
		return cs.Procedures[i].StartOffset > tokenStartRel
	}) - 1
	if idx < 0 {
		return nil
	}
	proc := cs.Procedures[idx]
	if proc == nil || proc.HeaderEnd != 0 || proc.HeaderStart < 0 {
		return nil
	}
	if proc.HeaderStart < lineStartRel || proc.HeaderStart >= rel {
		return nil
	}
	leadingLocalIdx := -1
	if tokenStartRel == proc.HeaderStart {
		// Leading keyword at the start of the header.
	} else if word == "PROCEDURE" && proc.IsLocal {
		between := raw[proc.HeaderStart:tokenStartRel]
		btoks := cal.Lex(between)
		codeCount := 0
		for _, t := range btoks {
			if t.IsTrivia() || t.Kind == cal.TokEOF {
				continue
			}
			codeCount++
			if t.Kind != cal.TokIdent || !strings.EqualFold(t.Text, "LOCAL") {
				return nil
			}
		}
		if codeCount != 1 {
			return nil
		}
		for i, t := range tokens {
			if t.Kind == cal.TokIdent && strings.EqualFold(t.Text, "LOCAL") {
				leadingLocalIdx = i
				break
			}
		}
	} else {
		return nil
	}

	cur := linePrefix
	var edits []textEdit
	if cfg.IsRuleEnabled(config.RuleKeywordCasing) {
		if leadingLocalIdx >= 0 {
			lt := tokens[leadingLocalIdx]
			upper := strings.ToUpper(lt.Text)
			if lt.Text != upper {
				edits = append(edits, textEdit{start: lt.Start, end: lt.End, newText: upper})
			}
		}
		upper := strings.ToUpper(tok.Text)
		if tok.Text != upper {
			edits = append(edits, textEdit{start: tok.Start, end: tok.End, newText: upper})
		}
	}
	if len(edits) > 0 {
		cur = applyTextEdits(cur, edits)
	}
	if cfg.IsRuleEnabled(config.RuleIndentation) && lineStartRel == proc.HeaderStart {
		cur = strings.Repeat(" ", 4) + strings.TrimLeft(cur, " \t")
	}
	if cur == linePrefix {
		return nil
	}
	if ed, ok := diffLineEdit(cb.StartOffset+lineStartRel, linePrefix, cur); ok {
		return []TextEdit{ed}
	}
	return nil
}

// formatNewlineInsertProcVar adds an empty VAR section to a procedure that has
// a BEGIN but no local VAR section yet. It applies when Enter is typed between
// the header line and BEGIN, with the cursor either on the blank line below the
// header or on the BEGIN line before the keyword. The blank line is replaced
// with "VAR" and a blank declaration line, so the cursor ends on that line.
func formatNewlineInsertProcVar(obj *objectfile.ObjectFile, offset int, cfg *config.Config) []TextEdit {
	cb := obj.Code
	if cb == nil || offset < cb.StartOffset || offset > cb.EndOffset {
		return nil
	}
	cs := obj.CodeSection()
	if cs == nil {
		return nil
	}
	rel := offset - cb.StartOffset
	if cs.DocStart >= 0 && rel >= cs.DocStart && rel <= cs.DocEnd {
		return nil
	}
	proc := procAtRel(cs, rel)
	if proc == nil || proc.LocalVars != nil ||
		proc.HeaderStart < 0 || proc.HeaderEnd <= proc.HeaderStart ||
		proc.BodyStart < 0 || proc.BodyEnd <= proc.BodyStart {
		return nil
	}

	raw := cb.Raw
	// A body ending with END. is the Documentation trigger swallowed by the
	// parser for a headerless-body procedure, not a real procedure body.
	if proc.BodyEnd <= len(raw) {
		afterBody := cal.Lex(raw[proc.BodyEnd:])
		if first := cal.NextCode(afterBody, 0); first != -1 && afterBody[first].Kind == cal.TokDot {
			return nil
		}
	}
	nl := strings.IndexByte(raw[proc.HeaderEnd:], '\n')
	if nl < 0 {
		return nil
	}
	headerLineEnd := proc.HeaderEnd + nl + 1
	bodyLineStart := lineStartPos(raw, proc.BodyStart)
	if bodyLineStart < headerLineEnd || strings.TrimSpace(raw[headerLineEnd:bodyLineStart]) != "" ||
		strings.TrimSpace(raw[bodyLineStart:proc.BodyStart]) != "" {
		return nil
	}

	var lineStart int
	if rel < bodyLineStart {
		lineStart = lineStartPos(raw, rel)
		if lineStart < headerLineEnd {
			return nil
		}
	} else {
		if rel > proc.BodyStart || bodyLineStart == headerLineEnd {
			return nil
		}
		lineStart = lineStartPos(raw, bodyLineStart-1)
	}
	lineEnd := lineTextEnd(raw, lineStart)
	if strings.TrimSpace(raw[lineStart:lineEnd]) != "" {
		return nil
	}

	eol := obj.LineEnding
	if eol == "" {
		eol = "\n"
		if strings.Contains(obj.Raw, "\r\n") {
			eol = "\r\n"
		}
	}
	indent := strings.Repeat(" ", procVarIndentWidth(raw, proc))
	newText := indent + "VAR" + eol + indent + strings.Repeat(" ", cfg.IndentSize())
	return []TextEdit{{Start: cb.StartOffset + lineStart, End: cb.StartOffset + lineEnd, NewText: newText}}
}

// procVarIndentWidth returns the indentation of the procedure header line, or
// of the BEGIN line when the header is not indented, falling back to 4.
func procVarIndentWidth(raw string, proc *cal.ProcDecl) int {
	for _, pos := range []int{proc.HeaderStart, proc.BodyStart} {
		start := lineStartPos(raw, pos)
		w := 0
		for start+w < len(raw) && raw[start+w] == ' ' {
			w++
		}
		if w > 0 {
			return w
		}
	}
	return 4
}

// lineTextEnd returns the end of the line starting at start, excluding its
// line break.
func lineTextEnd(s string, start int) int {
	end := len(s)
	if i := strings.IndexByte(s[start:], '\n'); i >= 0 {
		end = start + i
	}
	if end > start && s[end-1] == '\r' {
		end--
	}
	return end
}

func formatNewlineInBody(obj *objectfile.ObjectFile, area *onTypeArea, offset int, cfg *config.Config, ws *objectfile.WorkspaceIndex) []TextEdit {
	body := obj.Raw[area.rawStart:area.rawEnd]
	rel := offset - area.rawStart
	if rel < 0 || rel > len(body) {
		return nil
	}
	lines := splitLinesKeepEOL(body)
	totalLines := len(lines)
	if totalLines == 0 {
		return nil
	}
	lineIdx := strings.Count(body[:rel], "\n")
	curLine := lineIdx + 1
	prevLine := curLine - 1
	if prevLine < 1 || curLine > totalLines {
		return nil
	}
	lineStart := lineStartPos(body, rel)
	if lineStart <= 0 || body[lineStart-1] != '\n' {
		return nil
	}

	tokens := cal.Lex(body)
	if newlineContextProtected(tokens, prevLine, curLine) {
		return nil
	}

	oldBody := body
	cur := body
	prevChanged := map[int]bool{prevLine: true}

	if cfg.IsRuleEnabled(config.RuleKeywordCasing) {
		if next, changed := applyKeywordCasingForObjectWithTokens(cur, nil, prevChanged, area.scope, area.osym, obj, ws); changed {
			cur = next
		}
		if next, changed := applyZeroArgDotMethodsOnLines(cur, prevChanged, area.scope, area.osym, obj, ws); changed {
			cur = next
		}
	}
	if cfg.IsRuleEnabled(config.RuleIdentifierCasing) {
		if edits, _ := fixIdentifierCasingEdits(cur, area.scope, prevChanged, obj, area.rawStart, false); len(edits) > 0 {
			cur = applyTextEdits(cur, edits)
		}
	}
	if cfg.IsRuleEnabled(config.RuleSpacing) {
		var toks []cal.Token
		if strings.IndexByte(cur, '{') != -1 {
			toks = cal.Lex(cur)
		}
		if next, changed := applySpacingWithTokens(cur, toks, prevChanged); changed {
			cur = next
		}
	}
	if cfg.IsRuleEnabled(config.RuleIndentation) {
		var toks []cal.Token
		if strings.IndexByte(cur, '{') != -1 {
			toks = cal.Lex(cur)
		}
		markerRE, _ := cfg.Comments.Patterns()
		if next, changed := indentCodeBodyWithTokens(cur, toks, area.baseIndent, cfg.IndentSize(), area.firstLineNoIndent, prevChanged, markerRE); changed {
			cur = next
		}
	}

	if cfg.IsRuleEnabled(config.RuleIndentation) {
		curLines := splitLinesKeepEOL(cur)
		if curLine <= len(curLines) {
			curText, curEOL := splitLineEOL(curLines[curLine-1])
			indentSize := cfg.IndentSize()
			markerRE, _ := cfg.Comments.Patterns()
			if strings.TrimSpace(curText) == "" {
				probe := "// __cal_indent_probe__"
				probedBody := replaceLineTextKeepEOL(cur, curLine, probe)
				var toks []cal.Token
				if strings.IndexByte(probedBody, '{') != -1 {
					toks = cal.Lex(probedBody)
				}
				res, _ := indentCodeBodyWithTokens(probedBody, toks, area.baseIndent, indentSize, area.firstLineNoIndent, map[int]bool{curLine: true}, markerRE)
				resLines := splitLinesKeepEOL(res)
				expected := 0
				if curLine <= len(resLines) {
					resText, _ := splitLineEOL(resLines[curLine-1])
					expected = countLeadingSpaces(resText)
				}
				desired := strings.Repeat(" ", expected)
				if desired != curText {
					cur = replaceLineTextKeepEOL(cur, curLine, desired)
				}
				_ = curEOL
			} else {
				var toks []cal.Token
				if strings.IndexByte(cur, '{') != -1 {
					toks = cal.Lex(cur)
				}
				if next, changed := indentCodeBodyWithTokens(cur, toks, area.baseIndent, indentSize, area.firstLineNoIndent, map[int]bool{curLine: true}, markerRE); changed {
					cur = next
				}
			}
		}
	}

	if cur == oldBody {
		return nil
	}
	linesToCheck := []int{prevLine}
	if curLine != prevLine {
		linesToCheck = append(linesToCheck, curLine)
	}
	return lineTextEdits(area.rawStart, oldBody, cur, linesToCheck...)
}

func newlineContextProtected(tokens []cal.Token, prevLine, curLine int) bool {
	protected := blockCommentLineSetFromTokens(tokens)
	if protected == nil {
		protected = make(map[int]bool)
	}
	for _, tok := range tokens {
		switch tok.Kind {
		case cal.TokBlockComment, cal.TokString, cal.TokQuotedIdent:
			if strings.IndexByte(tok.Text, '\n') >= 0 {
				last := tok.Line + strings.Count(tok.Text, "\n")
				for ln := tok.Line; ln <= last; ln++ {
					protected[ln-1] = true
				}
			}
		}
	}
	if protected[prevLine-1] || protected[curLine-1] {
		return true
	}
	prevHasCode := false
	prevHasLineComment := false
	for _, tok := range tokens {
		if tok.Line != prevLine {
			continue
		}
		if tok.Kind == cal.TokLineComment {
			prevHasLineComment = true
			continue
		}
		if tok.Kind == cal.TokString && !strings.HasSuffix(tok.Text, "'") {
			return true
		}
		if tok.Kind == cal.TokQuotedIdent && !strings.HasSuffix(tok.Text, `"`) {
			return true
		}
		if !tok.IsTrivia() && tok.Kind != cal.TokEOF {
			prevHasCode = true
		}
	}
	if prevHasLineComment && !prevHasCode {
		return true
	}
	return false
}

func formatNewlineInVars(obj *objectfile.ObjectFile, area *onTypeArea, offset int, cfg *config.Config) []TextEdit {
	s := obj.Raw[area.rawStart:area.rawEnd]
	rel := offset - area.rawStart
	if rel < 0 || rel > len(s) {
		return nil
	}
	lines := splitLinesKeepEOL(s)
	totalLines := len(lines)
	if totalLines == 0 {
		return nil
	}
	lineIdx := strings.Count(s[:rel], "\n")
	curLine := lineIdx + 1
	prevLine := curLine - 1
	if prevLine < 1 || curLine > totalLines {
		return nil
	}
	lineStart := lineStartPos(s, rel)
	if lineStart <= 0 || s[lineStart-1] != '\n' {
		return nil
	}
	tokens := cal.Lex(s)
	if newlineContextProtected(tokens, prevLine, curLine) {
		return nil
	}

	prevIdx := prevLine - 1
	lineStartOff := 0
	for i := 0; i < prevIdx; i++ {
		lineStartOff += len(lines[i])
	}
	prevRaw := lines[prevIdx]
	prevText, prevEOL := splitLineEOL(prevRaw)
	trimmed := strings.TrimSpace(prevText)

	newPrevText := prevText
	prevKind := 0 // 0 none, 1 VAR, 2 declaration
	prevLineTokens := cal.Lex(prevText)
	isVarHeader := false
	if trimmed != "" {
		codeToks := 0
		var firstCode cal.Token
		for _, t := range prevLineTokens {
			if t.IsTrivia() || t.Kind == cal.TokEOF {
				continue
			}
			if codeToks == 0 {
				firstCode = t
			}
			codeToks++
		}
		if codeToks == 1 && firstCode.IsWord("VAR") {
			isVarHeader = true
		}
	}
	if isVarHeader {
		prevKind = 1
		t := prevText
		if cfg.IsRuleEnabled(config.RuleKeywordCasing) {
			t = uppercaseDeclKeywords(t)
		}
		if cfg.IsRuleEnabled(config.RuleSpacing) {
			t = strings.TrimRight(t, " \t")
		}
		if cfg.IsRuleEnabled(config.RuleIndentation) {
			tr := strings.TrimSpace(t)
			if prevIdx == 0 && area.firstLineNoIndent {
				t = tr
			} else {
				t = strings.Repeat(" ", area.baseIndent) + tr
			}
		}
		newPrevText = t
	} else if trimmed != "" && !strings.HasPrefix(trimmed, "'") {
		hasColon := false
		for _, t := range prevLineTokens {
			if t.Kind == cal.TokColon {
				hasColon = true
				break
			}
		}
		if hasColon {
			prevKind = 2
			newPrevText = formatVarDeclLine(prevText, cfg, area, prevIdx)
		}
	}
	if prevKind == 0 {
		return nil
	}

	newS := s
	newPrevLine := newPrevText + prevEOL
	if newPrevLine != prevRaw {
		ls := splitLinesKeepEOL(s)
		ls[prevIdx] = newPrevLine
		newS = strings.Join(ls, "")
	}

	curIdx := curLine - 1
	linesNow := splitLinesKeepEOL(newS)
	if curIdx < len(linesNow) {
		curText, curEOL := splitLineEOL(linesNow[curIdx])
		if cfg.IsRuleEnabled(config.RuleIndentation) && strings.TrimSpace(curText) == "" {
			indentSize := cfg.IndentSize()
			desired := area.baseIndent + indentSize
			if prevKind == 2 && varDeclContinuesTextConst(newPrevText) {
				desired = area.baseIndent + indentSize*2
			}
			newCur := strings.Repeat(" ", desired) + curEOL
			if linesNow[curIdx] != newCur {
				ls := append([]string(nil), linesNow...)
				ls[curIdx] = newCur
				newS = strings.Join(ls, "")
			}
		}
	}

	if newS == s {
		return nil
	}
	return lineTextEdits(area.rawStart, s, newS, prevLine, curLine)
}

func varDeclContinuesTextConst(text string) bool {
	t := strings.TrimSpace(text)
	if t == "" {
		return false
	}
	if strings.HasSuffix(t, "+") || strings.HasSuffix(t, "'") {
		return true
	}
	if strings.Contains(strings.ToLower(t), "textconst") {
		if !strings.HasSuffix(t, ";") {
			return true
		}
		if unclosedSingleQuote(t) {
			return true
		}
	}
	return false
}

func unclosedSingleQuote(s string) bool {
	in := false
	for i := 0; i < len(s); i++ {
		if s[i] != '\'' {
			continue
		}
		if in && i+1 < len(s) && s[i+1] == '\'' {
			i++
			continue
		}
		in = !in
	}
	return in
}

// --- token and line helpers ---

func tokenAtOffset(tokens []cal.Token, pos int) int {
	if pos < 0 || len(tokens) == 0 {
		return -1
	}
	i := sort.Search(len(tokens), func(i int) bool { return tokens[i].End > pos })
	if i < len(tokens) && tokens[i].Start <= pos && pos < tokens[i].End {
		return i
	}
	return -1
}

func tokenEndingAt(tokens []cal.Token, pos int) int {
	if pos <= 0 || len(tokens) == 0 {
		return -1
	}
	i := sort.Search(len(tokens), func(i int) bool { return tokens[i].Start >= pos })
	if i > 0 && tokens[i-1].End == pos {
		return i - 1
	}
	return -1
}

func replaceLineTextKeepEOL(body string, lineNo int, newText string) string {
	lines := splitLinesKeepEOL(body)
	if lineNo < 1 || lineNo > len(lines) {
		return body
	}
	_, eol := splitLineEOL(lines[lineNo-1])
	lines[lineNo-1] = newText + eol
	return strings.Join(lines, "")
}

func lineTextEdits(absStart int, oldBody, newBody string, lineNos ...int) []TextEdit {
	oldLines := splitLinesKeepEOL(oldBody)
	newLines := splitLinesKeepEOL(newBody)
	if len(oldLines) != len(newLines) {
		return nil
	}
	starts := make([]int, len(oldLines))
	off := 0
	for i, l := range oldLines {
		starts[i] = off
		off += len(l)
	}
	seen := make(map[int]bool, len(lineNos))
	sorted := make([]int, 0, len(lineNos))
	for _, ln := range lineNos {
		if ln < 1 || ln > len(oldLines) || seen[ln] {
			continue
		}
		seen[ln] = true
		sorted = append(sorted, ln)
	}
	sort.Ints(sorted)
	var edits []TextEdit
	for _, ln := range sorted {
		if oldLines[ln-1] == newLines[ln-1] {
			continue
		}
		oldText, oldEOL := splitLineEOL(oldLines[ln-1])
		newText, newEOL := splitLineEOL(newLines[ln-1])
		lineAbs := absStart + starts[ln-1]
		if oldEOL == newEOL {
			if oldText == newText {
				continue
			}
			if ed, ok := diffLineEdit(lineAbs, oldText, newText); ok {
				edits = append(edits, ed)
			}
			continue
		}
		edits = append(edits, TextEdit{Start: lineAbs, End: lineAbs + len(oldLines[ln-1]), NewText: newLines[ln-1]})
	}
	if len(edits) == 0 {
		return nil
	}
	return edits
}

func diffLineEdit(lineAbs int, oldLine, newLine string) (TextEdit, bool) {
	if oldLine == newLine {
		return TextEdit{}, false
	}
	prefix := 0
	for prefix < len(oldLine) && prefix < len(newLine) && oldLine[prefix] == newLine[prefix] {
		prefix++
	}
	for prefix > 0 && (!runeBoundary(oldLine, prefix) || !runeBoundary(newLine, prefix)) {
		prefix--
	}
	suffix := 0
	for suffix < len(oldLine)-prefix && suffix < len(newLine)-prefix &&
		oldLine[len(oldLine)-1-suffix] == newLine[len(newLine)-1-suffix] {
		suffix++
	}
	oldEnd := len(oldLine) - suffix
	newEnd := len(newLine) - suffix
	for suffix > 0 && (!runeBoundary(oldLine, oldEnd) || !runeBoundary(newLine, newEnd)) {
		suffix--
		oldEnd = len(oldLine) - suffix
		newEnd = len(newLine) - suffix
	}
	return TextEdit{
		Start:   lineAbs + prefix,
		End:     lineAbs + oldEnd,
		NewText: newLine[prefix:newEnd],
	}, true
}

func runeBoundary(s string, i int) bool {
	if i <= 0 || i >= len(s) {
		return true
	}
	return utf8.RuneStart(s[i])
}
