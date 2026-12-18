package cal

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

// AttrDecl represents a C/AL procedure attribute such as [EventSubscriber(...)].
type AttrDecl struct {
	Name        string
	Raw         string
	StartOffset int
	EndOffset   int
}

// VarDecl represents a variable, parameter, or return value declaration.
type VarDecl struct {
	Name         string
	RawName      string
	ID           string
	IsQuoted     bool
	IsVarParam   bool // VAR modifier on procedure parameter
	IsTemporary  bool
	IsWithEvents bool
	IsInDataSet  bool
	IsTextConst  bool
	BaseType     string // e.g. Record, Codeunit, Integer, TextConst, DotNet...
	SubtypeID    int    // e.g. 32 for Record 32
	TypeText     string
	NameStart    int    // exact byte offset of identifier token in source
	NameEnd      int    // exact byte end offset of identifier token in source
	StartOffset  int    // start of declaration (line start for VAR decls, param start for params)
	EndOffset    int    // end of declaration (after trailing newline for VAR decls, before ';' or ')' for params)
	DeclText     string // trimmed declaration text (e.g. "MyVar@1000 : Integer;")
}

// VarSection represents a VAR ... block (global, procedure-local, or trigger-local).
type VarSection struct {
	StartOffset int // start of the "VAR" line
	EndOffset   int // end of last VarDecl (or end of VAR line if empty)
	VarWordPos  int // byte offset of "VAR"
	Decls       []*VarDecl
}

// ProcDecl represents a PROCEDURE / LOCAL PROCEDURE / EVENT declaration in CODE section.
type ProcDecl struct {
	Attributes  []AttrDecl
	IsLocal     bool
	IsEvent     bool
	Name        string
	RawName     string
	ID          string
	NameStart   int
	NameEnd     int
	Params      []*VarDecl
	ReturnVar   *VarDecl
	LocalVars   *VarSection
	HeaderStart int
	HeaderEnd   int
	BodyStart   int // byte offset of BEGIN
	BodyEnd     int // byte offset right after END;
	StartOffset int
	EndOffset   int
}

// HasAttribute reports whether the procedure has an attribute matching name (case-insensitive).
func (p *ProcDecl) HasAttribute(name string) bool {
	for _, a := range p.Attributes {
		if strings.EqualFold(a.Name, name) {
			return true
		}
	}
	return false
}

// IsEventSubscriber reports whether the procedure is an event subscriber.
func (p *ProcDecl) IsEventSubscriber() bool {
	return p.HasAttribute("EventSubscriber")
}

// IsEventPublisher reports whether the procedure publishes events.
// NAV 2017 uses [Integration] / [Integration(...)] and [Business] / [Business(...)],
// AL uses [IntegrationEvent] and [BusinessEvent] (task 1.4). Case-insensitive.
func (p *ProcDecl) IsEventPublisher() bool {
	return p.HasAttribute("Integration") || p.HasAttribute("Business") ||
		p.HasAttribute("IntegrationEvent") || p.HasAttribute("BusinessEvent")
}

// HasHandlerOrTestAttribute reports whether the procedure is a test method
// ([Test]) or a handler ([MessageHandler], [ConfirmHandler], [ModalPageHandler],
// [PageHandler], [ReportHandler], [RequestPageHandler], [StrMenuHandler],
// [HyperlinkHandler], [SendNotificationHandler], [RecallNotificationHandler],
// [FilterPageHandler], ...). Case-insensitive.
func (p *ProcDecl) HasHandlerOrTestAttribute() bool {
	for _, a := range p.Attributes {
		lower := strings.ToLower(a.Name)
		if lower == "test" || strings.HasSuffix(lower, "handler") {
			return true
		}
	}
	return false
}

// CodeSection is the parsed structure of a NAV object's CODE section body.
type CodeSection struct {
	Raw        string
	GlobalVars *VarSection
	Procedures []*ProcDecl
	DocStart   int // byte offset of documentation BEGIN ... END. (-1 if none)
	DocEnd     int
}

// TriggerDecl is the parsed structure of an embedded C/AL trigger (OnRun, OnValidate, etc.).
type TriggerDecl struct {
	Raw       string
	LocalVars *VarSection
	BodyStart int
	BodyEnd   int
}

// ParseCodeSection parses the body of a NAV CODE section.
// It streams the raw source and skips procedure bodies with a raw byte scanner,
// so only headers, attributes, and VAR sections are tokenized.
func ParseCodeSection(raw string) *CodeSection {
	cs := &CodeSection{
		Raw:      raw,
		DocStart: -1,
		DocEnd:   -1,
	}
	pos := skipTrivia(raw, 0)
	if pos >= len(raw) {
		return cs
	}

	var b codeBuf
	first, _, _ := scanTokenAt(raw, pos)

	// Optional global VAR section at top of CODE.
	if first.IsWord("VAR") {
		b.reset(raw, pos)
		vs, nextIdx := parseVarSection(raw, &b, 0)
		cs.GlobalVars = vs
		pos = skipTrivia(raw, b.indexStart(nextIdx))
	}

	// Parse attributes, procedures/events, and trailing Documentation BEGIN ... END.
	for pos < len(raw) {
		var attrs []AttrDecl
		procStart := lineStartOf(raw, pos)

		// Collect attributes: [AttrName] or [AttrName(...)]
		for pos < len(raw) {
			tok, _, _ := scanTokenAt(raw, pos)
			if tok.Kind != TokLBracket {
				break
			}
			b.reset(raw, pos)
			attr, nextIdx := parseAttribute(raw, &b, 0)
			attrs = append(attrs, attr)
			pos = skipTrivia(raw, b.indexStart(nextIdx))
		}
		if pos >= len(raw) {
			break
		}

		tok, _, _ := scanTokenAt(raw, pos)

		// Documentation trigger: BEGIN ... END.
		if tok.IsWord("BEGIN") {
			cs.DocStart = tok.Start
			if endEnd, ok := scanMatchingEndRaw(raw, tok.Start); ok {
				endOff := endEnd
				// Include trailing '.' (or ';')
				if nextAfter, _, has := nextCodeToken(raw, endEnd); has && (nextAfter.Kind == TokDot || nextAfter.Kind == TokSemi) {
					endOff = nextAfter.End
				}
				cs.DocEnd = endOff
			} else {
				cs.DocEnd = len(raw)
			}
			break
		}

		// Procedure / LOCAL PROCEDURE / EVENT
		if tok.IsWord("LOCAL") || tok.IsWord("PROCEDURE") || tok.IsWord("EVENT") {
			b.reset(raw, pos)
			proc, nextPos := parseProcedure(raw, &b, 0, attrs, procStart)
			if proc != nil {
				cs.Procedures = append(cs.Procedures, proc)
			}
			if nextPos <= pos {
				// Defensive progress guarantee for malformed input.
				_, end, _ := scanTokenAt(raw, pos)
				nextPos = end
			}
			pos = skipTrivia(raw, nextPos)
			continue
		}

		// Unexpected token: advance safely to avoid infinite loop.
		_, end, ok := scanTokenAt(raw, pos)
		if !ok || end <= pos {
			break
		}
		pos = skipTrivia(raw, end)
	}

	return cs
}

// ParseTrigger parses an embedded trigger body (starting at VAR or BEGIN).
func ParseTrigger(raw string) *TriggerDecl {
	td := &TriggerDecl{
		Raw:       raw,
		BodyStart: -1,
		BodyEnd:   -1,
	}
	pos := skipTrivia(raw, 0)
	if pos >= len(raw) {
		return td
	}

	var b codeBuf
	first, _, _ := scanTokenAt(raw, pos)
	if first.IsWord("VAR") {
		b.reset(raw, pos)
		vs, nextIdx := parseVarSection(raw, &b, 0)
		td.LocalVars = vs
		pos = skipTrivia(raw, b.indexStart(nextIdx))
	}

	if pos >= len(raw) {
		return td
	}
	tok, _, _ := scanTokenAt(raw, pos)
	if tok.IsWord("BEGIN") {
		td.BodyStart = tok.Start
		if endEnd, ok := scanMatchingEndRaw(raw, tok.Start); ok {
			endOff := endEnd
			if nextAfter, _, has := nextCodeToken(raw, endEnd); has && nextAfter.Kind == TokSemi {
				endOff = nextAfter.End
			}
			td.BodyEnd = endOff
		} else {
			td.BodyEnd = len(raw)
		}
	}

	return td
}

// codeBuf is a reusable lazy stream of non-trivia tokens from raw. It only
// tokenizes as far as callers ask for, allowing procedure bodies to be skipped
// without lexing or buffering their tokens.
type codeBuf struct {
	raw  string
	pos  int
	toks []Token
}

func (b *codeBuf) reset(raw string, pos int) {
	b.raw = raw
	b.pos = pos
	b.toks = b.toks[:0]
}

func (b *codeBuf) ensure(idx int) bool {
	if idx < 0 {
		return false
	}
	for len(b.toks) <= idx {
		tok, next, ok := nextCodeToken(b.raw, b.pos)
		if !ok {
			b.pos = len(b.raw)
			return false
		}
		b.pos = next
		b.toks = append(b.toks, tok)
	}
	return true
}

func (b *codeBuf) at(idx int) (Token, bool) {
	if !b.ensure(idx) {
		return Token{}, false
	}
	return b.toks[idx], true
}

func (b *codeBuf) nextCode(idx int) int {
	if b.ensure(idx) {
		return idx
	}
	return -1
}

func (b *codeBuf) lastIndex() int {
	for b.ensure(len(b.toks)) {
	}
	return len(b.toks) - 1
}

func (b *codeBuf) indexStart(idx int) int {
	if idx < 0 || !b.ensure(idx) {
		return len(b.raw)
	}
	return b.toks[idx].Start
}

// skipTrivia advances past whitespace, newlines, line comments, and nested
// block comments, mirroring the trivia tokens produced by Lex.
func skipTrivia(raw string, pos int) int {
	n := len(raw)
	for pos < n {
		switch raw[pos] {
		case ' ', '\t', '\n':
			pos++
		case '\r':
			if pos+1 < n && raw[pos+1] == '\n' {
				pos += 2
			} else {
				return pos
			}
		case '/':
			if pos+1 < n && raw[pos+1] == '/' {
				pos += 2
				for pos < n && raw[pos] != '\n' && raw[pos] != '\r' {
					pos++
				}
			} else {
				return pos
			}
		case '{':
			depth := 1
			pos++
			for pos < n && depth > 0 {
				if raw[pos] == '{' {
					depth++
				} else if raw[pos] == '}' {
					depth--
				}
				pos++
			}
		default:
			return pos
		}
	}
	return pos
}

// nextCodeToken returns the next non-trivia token at or after pos and the byte
// position immediately after it.
func nextCodeToken(raw string, pos int) (Token, int, bool) {
	pos = skipTrivia(raw, pos)
	if pos >= len(raw) {
		return Token{}, pos, false
	}
	return scanTokenAt(raw, pos)
}

func makeToken(kind TokenKind, src string, start, end int) Token {
	return Token{Kind: kind, Text: src[start:end], Start: start, End: end}
}

// scanTokenAt scans one token starting at start, mirroring Lex's tokenization
// rules without allocating line/column metadata. Trivia tokens are returned to
// the caller as well; use nextCodeToken to skip them.
func scanTokenAt(src string, start int) (Token, int, bool) {
	n := len(src)
	if start < 0 || start >= n {
		return Token{}, start, false
	}
	i := start
	ch := src[i]

	// Newline (\r\n or \n)
	if ch == '\r' && i+1 < n && src[i+1] == '\n' {
		return makeToken(TokNewline, src, start, i+2), i + 2, true
	}
	if ch == '\n' {
		return makeToken(TokNewline, src, start, i+1), i + 1, true
	}

	// Horizontal whitespace
	if ch == ' ' || ch == '\t' {
		j := i + 1
		for j < n && (src[j] == ' ' || src[j] == '\t') {
			j++
		}
		return makeToken(TokWhitespace, src, start, j), j, true
	}

	// Fast ASCII identifier path
	if ch < utf8.RuneSelf && asciiIdentStart[ch] {
		j := i + 1
		for j < n && src[j] < utf8.RuneSelf && asciiIdentPart[src[j]] {
			j++
		}
		if j < n && src[j] >= utf8.RuneSelf {
			for j < n {
				if src[j] < utf8.RuneSelf {
					if asciiIdentPart[src[j]] {
						j++
						continue
					}
					break
				}
				r2, sz2 := utf8.DecodeRuneInString(src[j:])
				if isIdentPartRune(r2) {
					j += sz2
				} else {
					break
				}
			}
		}
		return makeToken(TokIdent, src, start, j), j, true
	}

	// Line comment //
	if ch == '/' && i+1 < n && src[i+1] == '/' {
		j := i + 2
		for j < n && src[j] != '\n' && src[j] != '\r' {
			j++
		}
		return makeToken(TokLineComment, src, start, j), j, true
	}

	// Block comment { ... } (supports nested braces in C/AL)
	if ch == '{' {
		j := i + 1
		depth := 1
		for j < n && depth > 0 {
			if src[j] == '{' {
				depth++
			} else if src[j] == '}' {
				depth--
			}
			j++
		}
		return makeToken(TokBlockComment, src, start, j), j, true
	}

	// String literal '...' (doubled '' escapes quote)
	if ch == '\'' {
		j := i + 1
		for j < n {
			if src[j] == '\'' {
				if j+1 < n && src[j+1] == '\'' {
					j += 2
					continue
				}
				j++
				break
			}
			if src[j] == '\n' {
				break
			}
			j++
		}
		return makeToken(TokString, src, start, j), j, true
	}

	// Quoted identifier "..." (doubled "" escapes quote)
	if ch == '"' {
		j := i + 1
		for j < n {
			if src[j] == '"' {
				if j+1 < n && src[j+1] == '"' {
					j += 2
					continue
				}
				j++
				break
			}
			if src[j] == '\n' {
				break
			}
			j++
		}
		return makeToken(TokQuotedIdent, src, start, j), j, true
	}

	// Number / Date / Time / DateTime literal
	if ch >= '0' && ch <= '9' {
		j := i + 1
		for j < n && src[j] >= '0' && src[j] <= '9' {
			j++
		}
		// Decimal part (avoid consuming '..' range operator)
		if j < n && src[j] == '.' && (j+1 >= n || src[j+1] != '.') && (j+1 < n && src[j+1] >= '0' && src[j+1] <= '9') {
			j++
			for j < n && src[j] >= '0' && src[j] <= '9' {
				j++
			}
		}
		// Optional C/AL literal suffix: DT, D, T, L
		if j+1 < n && (src[j] == 'D' || src[j] == 'd') && (src[j+1] == 'T' || src[j+1] == 't') && !isIdentPartByte(src, j+2) {
			j += 2
		} else if j < n && (src[j] == 'D' || src[j] == 'd' || src[j] == 'T' || src[j] == 't' || src[j] == 'L' || src[j] == 'l') && !isIdentPartByte(src, j+1) {
			j++
		}
		return makeToken(TokNumber, src, start, j), j, true
	}

	// Non-ASCII identifier
	if ch >= utf8.RuneSelf {
		r, size := utf8.DecodeRuneInString(src[i:])
		if isIdentStartRune(r) {
			j := i + size
			for j < n {
				if src[j] < utf8.RuneSelf {
					if asciiIdentPart[src[j]] {
						j++
						continue
					}
					break
				}
				r2, sz2 := utf8.DecodeRuneInString(src[j:])
				if isIdentPartRune(r2) {
					j += sz2
				} else {
					break
				}
			}
			return makeToken(TokIdent, src, start, j), j, true
		}
		return makeToken(TokOther, src, start, i+size), i + size, true
	}

	// Two-char operators
	if i+1 < n {
		var kind TokenKind
		switch ch {
		case ':':
			if src[i+1] == '=' {
				kind = TokAssign
			} else if src[i+1] == ':' {
				kind = TokScope
			}
		case '+':
			if src[i+1] == '=' {
				kind = TokPlusAssign
			}
		case '-':
			if src[i+1] == '=' {
				kind = TokMinusAssign
			}
		case '*':
			if src[i+1] == '=' {
				kind = TokMulAssign
			}
		case '/':
			if src[i+1] == '=' {
				kind = TokDivAssign
			}
		case '<':
			if src[i+1] == '>' {
				kind = TokNE
			} else if src[i+1] == '=' {
				kind = TokLE
			}
		case '>':
			if src[i+1] == '=' {
				kind = TokGE
			}
		case '.':
			if src[i+1] == '.' {
				kind = TokRange
			}
		}
		if kind != 0 {
			return makeToken(kind, src, start, i+2), i + 2, true
		}
	}

	// Single-char ASCII operators & punctuation
	var kind TokenKind
	switch ch {
	case '=':
		kind = TokEQ
	case '<':
		kind = TokLT
	case '>':
		kind = TokGT
	case '+':
		kind = TokPlus
	case '-':
		kind = TokMinus
	case '*':
		kind = TokStar
	case '/':
		kind = TokSlash
	case '.':
		kind = TokDot
	case ',':
		kind = TokComma
	case ';':
		kind = TokSemi
	case ':':
		kind = TokColon
	case '@':
		kind = TokAt
	case '(':
		kind = TokLParen
	case ')':
		kind = TokRParen
	case '[':
		kind = TokLBracket
	case ']':
		kind = TokRBracket
	default:
		kind = TokOther
	}
	return makeToken(kind, src, start, i+1), i + 1, true
}

// scanMatchingEndRaw finds the byte offset just after the END token matching
// the BEGIN at beginStart. It mirrors scanMatchingEnd's depth rules exactly
// (BEGIN/CASE increment, END decrements; strings, quoted identifiers, line
// comments, and nested block comments are skipped) without allocating tokens.
func scanMatchingEndRaw(raw string, beginStart int) (int, bool) {
	depth := 0
	n := len(raw)
	i := beginStart
	for i < n {
		ch := raw[i]
		if ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r' {
			i++
			continue
		}
		if ch < utf8.RuneSelf && asciiIdentStart[ch] {
			start := i
			i++
			for i < n && raw[i] < utf8.RuneSelf && asciiIdentPart[raw[i]] {
				i++
			}
			if i < n && raw[i] >= utf8.RuneSelf {
				for i < n {
					if raw[i] < utf8.RuneSelf {
						if asciiIdentPart[raw[i]] {
							i++
							continue
						}
						break
					}
					r2, sz2 := utf8.DecodeRuneInString(raw[i:])
					if isIdentPartRune(r2) {
						i += sz2
					} else {
						break
					}
				}
			}
			word := raw[start:i]
			if strings.EqualFold(word, "BEGIN") || strings.EqualFold(word, "CASE") {
				depth++
			} else if strings.EqualFold(word, "END") {
				depth--
				if depth == 0 {
					return i, true
				}
			}
			continue
		}
		if ch >= utf8.RuneSelf {
			r, size := utf8.DecodeRuneInString(raw[i:])
			if isIdentStartRune(r) {
				start := i
				i += size
				for i < n {
					if raw[i] < utf8.RuneSelf {
						if asciiIdentPart[raw[i]] {
							i++
							continue
						}
						break
					}
					r2, sz2 := utf8.DecodeRuneInString(raw[i:])
					if isIdentPartRune(r2) {
						i += sz2
					} else {
						break
					}
				}
				word := raw[start:i]
				if strings.EqualFold(word, "BEGIN") || strings.EqualFold(word, "CASE") {
					depth++
				} else if strings.EqualFold(word, "END") {
					depth--
					if depth == 0 {
						return i, true
					}
				}
				continue
			}
			i += size
			continue
		}
		if ch == '\'' || ch == '"' {
			quote := ch
			i++
			for i < n {
				if raw[i] == quote {
					if i+1 < n && raw[i+1] == quote {
						i += 2
						continue
					}
					i++
					break
				}
				if raw[i] == '\n' {
					break
				}
				i++
			}
			continue
		}
		if ch == '{' {
			commentDepth := 1
			i++
			for i < n && commentDepth > 0 {
				if raw[i] == '{' {
					commentDepth++
				} else if raw[i] == '}' {
					commentDepth--
				}
				i++
			}
			continue
		}
		if ch == '/' && i+1 < n && raw[i+1] == '/' {
			i += 2
			for i < n && raw[i] != '\n' && raw[i] != '\r' {
				i++
			}
			continue
		}
		// Numbers and punctuation cannot contain keyword identifiers.
		i++
	}
	return 0, false
}

func parseAttribute(raw string, b *codeBuf, lbracketIdx int) (AttrDecl, int) {
	first, _ := b.at(lbracketIdx)
	start := first.Start
	depth := 0
	name := ""
	i := lbracketIdx
	for {
		tok, ok := b.at(i)
		if !ok {
			return AttrDecl{Name: name, Raw: raw[start:], StartOffset: start, EndOffset: len(raw)}, -1
		}
		if tok.Kind == TokLBracket {
			depth++
			if depth == 1 {
				nIdx := b.nextCode(i + 1)
				if nTok, ok := b.at(nIdx); ok && (nTok.Kind == TokIdent || nTok.Kind == TokQuotedIdent) {
					name = nTok.IdentName()
				}
			}
		} else if tok.Kind == TokRBracket {
			depth--
			if depth == 0 {
				end := tok.End
				return AttrDecl{
					Name:        name,
					Raw:         raw[start:end],
					StartOffset: start,
					EndOffset:   end,
				}, i + 1
			}
		}
		i++
	}
}

func parseProcedure(raw string, b *codeBuf, idx int, attrs []AttrDecl, procStart int) (*ProcDecl, int) {
	first, _ := b.at(idx)
	p := &ProcDecl{
		Attributes:  attrs,
		HeaderStart: first.Start,
		StartOffset: procStart,
		BodyStart:   -1,
		BodyEnd:     -1,
	}

	i := idx
	if first.IsWord("LOCAL") {
		p.IsLocal = true
		i = b.nextCode(i + 1)
	}
	if i == -1 {
		return p, len(raw)
	}
	tok, _ := b.at(i)
	if tok.IsWord("EVENT") {
		p.IsEvent = true
		i = b.nextCode(i + 1)
	} else if tok.IsWord("PROCEDURE") {
		i = b.nextCode(i + 1)
	}
	if i == -1 {
		return p, len(raw)
	}
	tok, _ = b.at(i)

	// Procedure name (for EVENT it can be Var@ID::EventName@ID)
	if p.IsEvent {
		// Scan until '('
		nameStart := tok.Start
		lastEnd := tok.End
		for i != -1 {
			cur, ok := b.at(i)
			if !ok {
				break
			}
			if cur.Kind == TokLParen || cur.Kind == TokSemi {
				break
			}
			lastEnd = cur.End
			i = b.nextCode(i + 1)
		}
		p.RawName = strings.TrimSpace(raw[nameStart:lastEnd])
		p.Name = p.RawName
		p.NameStart = nameStart
		p.NameEnd = lastEnd
	} else if tok.Kind == TokIdent || tok.Kind == TokQuotedIdent {
		p.RawName = tok.Text
		p.Name = tok.IdentName()
		p.NameStart = tok.Start
		p.NameEnd = tok.End
		i = b.nextCode(i + 1)
		if i != -1 {
			if at, ok := b.at(i); ok && at.Kind == TokAt {
				idIdx := b.nextCode(i + 1)
				if idIdx != -1 {
					if idTok, ok := b.at(idIdx); ok && idTok.Kind == TokNumber {
						p.ID = idTok.Text
						i = b.nextCode(idIdx + 1)
					}
				}
			}
		}
	}

	// Parameter list (...)
	if i != -1 {
		if lp, ok := b.at(i); ok && lp.Kind == TokLParen {
			rpIdx := findMatchingParen(b, i)
			if rpIdx > i {
				p.Params = parseParamList(raw, b, i+1, rpIdx)
				i = b.nextCode(rpIdx + 1)
			} else {
				i = b.nextCode(i + 1)
			}
		}
	}

	// Optional return value: [ReturnName] : ReturnType;
	if i != -1 {
		if cur, ok := b.at(i); ok && cur.Kind != TokSemi {
			if cur.Kind == TokColon {
				// Unnamed return type: ": Boolean;"
				i = scanUntilSemi(b, i)
			} else if cur.Kind == TokIdent || cur.Kind == TokQuotedIdent {
				// Named return variable: "Result : Boolean;"
				rv := &VarDecl{
					Name:        cur.IdentName(),
					RawName:     cur.Text,
					IsQuoted:    cur.Kind == TokQuotedIdent,
					NameStart:   cur.Start,
					NameEnd:     cur.End,
					StartOffset: cur.Start,
				}
				next := b.nextCode(i + 1)
				if next != -1 {
					if at, ok := b.at(next); ok && at.Kind == TokAt {
						idIdx := b.nextCode(next + 1)
						if idIdx != -1 {
							if idTok, ok := b.at(idIdx); ok && idTok.Kind == TokNumber {
								rv.ID = idTok.Text
								next = b.nextCode(idIdx + 1)
							}
						}
					}
				}
				if next != -1 {
					if colon, ok := b.at(next); ok && colon.Kind == TokColon {
						semiIdx := scanUntilSemi(b, next)
						if semiIdx > next {
							if semiTok, ok := b.at(semiIdx); ok {
								typeText := strings.TrimSpace(raw[colon.End:semiTok.Start])
								populateVarType(rv, typeText)
								rv.EndOffset = semiTok.Start
								rv.DeclText = strings.TrimSpace(raw[rv.StartOffset:rv.EndOffset])
							}
						}
						p.ReturnVar = rv
						i = semiIdx
					} else {
						i = scanUntilSemi(b, i)
					}
				} else {
					i = scanUntilSemi(b, i)
				}
			} else {
				i = scanUntilSemi(b, i)
			}
		}
	}

	if i != -1 {
		if cur, ok := b.at(i); ok && cur.Kind == TokSemi {
			p.HeaderEnd = cur.End
			i = b.nextCode(i + 1)
		}
	}

	// Optional local VAR section
	if i != -1 {
		if cur, ok := b.at(i); ok && cur.IsWord("VAR") {
			vs, nextIdx := parseVarSection(raw, b, i)
			p.LocalVars = vs
			i = nextIdx
		}
	}

	// Procedure body BEGIN ... END;
	if i != -1 {
		if cur, ok := b.at(i); ok && cur.IsWord("BEGIN") {
			p.BodyStart = cur.Start
			if endEnd, ok := scanMatchingEndRaw(raw, cur.Start); ok {
				endOff := endEnd
				resumePos := len(raw)
				if nextTok, _, has := nextCodeToken(raw, endEnd); has {
					resumePos = nextTok.Start
					if nextTok.Kind == TokSemi {
						endOff = nextTok.End
						resumePos = nextTok.End
					}
				}
				p.BodyEnd = endOff
				p.EndOffset = lineEndAfter(raw, endOff)
				return p, resumePos
			}
			p.BodyEnd = len(raw)
			p.EndOffset = len(raw)
			return p, len(raw)
		}
	}

	p.EndOffset = p.HeaderEnd
	if i == -1 {
		return p, len(raw)
	}
	if cur, ok := b.at(i); ok {
		return p, cur.Start
	}
	return p, len(raw)
}

func parseParamList(raw string, b *codeBuf, startIdx, rpIdx int) []*VarDecl {
	var params []*VarDecl
	i := b.nextCode(startIdx)
	for i != -1 && i < rpIdx {
		first, ok := b.at(i)
		if !ok {
			break
		}
		paramStart := first.Start
		isVar := false
		if first.IsWord("VAR") {
			isVar = true
			i = b.nextCode(i + 1)
			if i == -1 || i >= rpIdx {
				break
			}
			first, ok = b.at(i)
			if !ok {
				break
			}
		}

		if first.Kind != TokIdent && first.Kind != TokQuotedIdent {
			// Skip to next ';'
			for i < rpIdx {
				tok, ok := b.at(i)
				if !ok || tok.Kind == TokSemi {
					break
				}
				i++
			}
			i = b.nextCode(i + 1)
			continue
		}

		vd := &VarDecl{
			Name:        first.IdentName(),
			RawName:     first.Text,
			IsQuoted:    first.Kind == TokQuotedIdent,
			IsVarParam:  isVar,
			NameStart:   first.Start,
			NameEnd:     first.End,
			StartOffset: paramStart,
		}
		i = b.nextCode(i + 1)
		if i != -1 && i < rpIdx {
			if at, ok := b.at(i); ok && at.Kind == TokAt {
				idIdx := b.nextCode(i + 1)
				if idIdx != -1 && idIdx < rpIdx {
					if idTok, ok := b.at(idIdx); ok && idTok.Kind == TokNumber {
						vd.ID = idTok.Text
						i = b.nextCode(idIdx + 1)
					}
				}
			}
		}

		if i != -1 && i < rpIdx {
			if colon, ok := b.at(i); ok && colon.Kind == TokColon {
				typeStart := colon.End
				semiIdx := findSemiBefore(b, i+1, rpIdx)
				typeEnd := 0
				if rp, ok := b.at(rpIdx); ok {
					typeEnd = rp.Start
				}
				if semiIdx != -1 {
					if semiTok, ok := b.at(semiIdx); ok {
						typeEnd = semiTok.Start
					}
				}
				typeText := strings.TrimSpace(raw[typeStart:typeEnd])
				populateVarType(vd, typeText)
				vd.EndOffset = typeEnd
				vd.DeclText = strings.TrimSpace(raw[paramStart:typeEnd])
				params = append(params, vd)

				if semiIdx != -1 {
					i = b.nextCode(semiIdx + 1)
				} else {
					break
				}
			} else {
				break
			}
		} else {
			break
		}
	}
	return params
}

func parseVarSection(raw string, b *codeBuf, varIdx int) (*VarSection, int) {
	varTok, _ := b.at(varIdx)
	vs := &VarSection{
		StartOffset: lineStartOf(raw, varTok.Start),
		VarWordPos:  varTok.Start,
		EndOffset:   lineEndAfter(raw, varTok.End),
	}

	i := b.nextCode(varIdx + 1)
	for i != -1 {
		tok, ok := b.at(i)
		if !ok {
			break
		}
		// Stop when we reach BEGIN, PROCEDURE, LOCAL, EVENT, or an attribute '['.
		if tok.IsWord("BEGIN") || tok.IsWord("PROCEDURE") || tok.IsWord("LOCAL") || tok.IsWord("EVENT") || tok.Kind == TokLBracket {
			break
		}
		if tok.Kind != TokIdent && tok.Kind != TokQuotedIdent {
			break
		}

		declLineStart := lineStartOf(raw, tok.Start)
		vd := &VarDecl{
			Name:        tok.IdentName(),
			RawName:     tok.Text,
			IsQuoted:    tok.Kind == TokQuotedIdent,
			NameStart:   tok.Start,
			NameEnd:     tok.End,
			StartOffset: declLineStart,
		}

		j := b.nextCode(i + 1)
		if j != -1 {
			if at, ok := b.at(j); ok && at.Kind == TokAt {
				idIdx := b.nextCode(j + 1)
				if idIdx != -1 {
					if idTok, ok := b.at(idIdx); ok && idTok.Kind == TokNumber {
						vd.ID = idTok.Text
						j = b.nextCode(idIdx + 1)
					}
				}
			}
		}
		if j == -1 {
			break
		}
		colon, ok := b.at(j)
		if !ok || colon.Kind != TokColon {
			break
		}

		typeStart := colon.End
		// Scan until ';' at paren/bracket depth 0.
		// Special handling for TextConst that may wrap quotes across lines.
		semiIdx := scanVarDeclSemi(raw, b, j+1)
		if semiIdx == -1 {
			break
		}
		semiTok, ok := b.at(semiIdx)
		if !ok {
			break
		}

		typeText := strings.TrimSpace(raw[typeStart:semiTok.Start])
		populateVarType(vd, typeText)
		vd.DeclText = strings.TrimSpace(raw[tok.Start:semiTok.End])
		vd.EndOffset = lineEndAfter(raw, semiTok.End)
		vs.Decls = append(vs.Decls, vd)
		vs.EndOffset = vd.EndOffset

		i = b.nextCode(semiIdx + 1)
	}

	return vs, i
}

// scanVarDeclSemi finds the terminating ';' of a VAR declaration.
func scanVarDeclSemi(raw string, b *codeBuf, startIdx int) int {
	// Check if this is a TextConst declaration (could have multi-line wrapped string).
	firstType := b.nextCode(startIdx)
	if firstType != -1 {
		if ft, ok := b.at(firstType); ok && ft.IsWord("TextConst") {
			// Scan raw bytes from after TextConst tracking single-quoted strings across newlines!
			pos := ft.End
			inStr := false
			for pos < len(raw) {
				ch := raw[pos]
				if ch == '\'' {
					if inStr {
						if pos+1 < len(raw) && raw[pos+1] == '\'' {
							pos += 2
							continue
						}
						inStr = false
					} else {
						inStr = true
					}
					pos++
					continue
				}
				if !inStr && ch == ';' {
					// Find the token starting at pos.
					for k := firstType + 1; ; k++ {
						tok, ok := b.at(k)
						if !ok {
							break
						}
						if tok.Start == pos && tok.Kind == TokSemi {
							return k
						}
						if tok.Start > pos {
							break
						}
					}
					break
				}
				pos++
			}
		}
	}

	pDepth := 0
	bDepth := 0
	for k := startIdx; ; k++ {
		tok, ok := b.at(k)
		if !ok {
			break
		}
		switch tok.Kind {
		case TokLParen:
			pDepth++
		case TokRParen:
			if pDepth > 0 {
				pDepth--
			}
		case TokLBracket:
			bDepth++
		case TokRBracket:
			if bDepth > 0 {
				bDepth--
			}
		case TokSemi:
			if pDepth == 0 && bDepth == 0 {
				return k
			}
		}
	}
	return -1
}

func populateVarType(vd *VarDecl, typeText string) {
	vd.TypeText = typeText
	// Stream the small type expression instead of calling Lex(typeText) so
	// parsing declarations does not allocate token slices for every variable.
	baseChosen := false
	wantSubtype := false
	skipArray := false
	pos := 0
	for pos < len(typeText) {
		tok, next, ok := nextCodeToken(typeText, pos)
		if !ok {
			break
		}
		pos = next

		word := ""
		if tok.Kind == TokIdent {
			switch {
			case strings.EqualFold(tok.Text, "TEMPORARY"):
				vd.IsTemporary = true
			case strings.EqualFold(tok.Text, "WITHEVENTS"):
				vd.IsWithEvents = true
			case strings.EqualFold(tok.Text, "INDATASET"):
				vd.IsInDataSet = true
			case strings.EqualFold(tok.Text, "TEXTCONST"):
				vd.IsTextConst = true
			}
			word = tok.Text
		} else if tok.Kind == TokNumber {
			word = tok.Text
		} else {
			continue
		}

		if baseChosen {
			if wantSubtype {
				if id, err := strconv.Atoi(word); err == nil {
					vd.SubtypeID = id
				}
				wantSubtype = false
			}
			continue
		}
		if skipArray {
			if strings.EqualFold(word, "OF") {
				skipArray = false
			}
			continue
		}
		if strings.EqualFold(word, "ARRAY") {
			skipArray = true
			continue
		}
		if strings.EqualFold(word, "TEMPORARY") {
			continue
		}
		vd.BaseType = word
		baseChosen = true
		wantSubtype = true
	}
}

func findMatchingParen(b *codeBuf, lpIdx int) int {
	depth := 0
	for i := lpIdx; ; i++ {
		tok, ok := b.at(i)
		if !ok {
			return -1
		}
		if tok.Kind == TokLParen {
			depth++
		} else if tok.Kind == TokRParen {
			depth--
			if depth == 0 {
				return i
			}
		}
	}
}

func findSemiBefore(b *codeBuf, startIdx, endIdx int) int {
	pDepth := 0
	bDepth := 0
	for i := startIdx; i < endIdx; i++ {
		tok, ok := b.at(i)
		if !ok {
			break
		}
		switch tok.Kind {
		case TokLParen:
			pDepth++
		case TokRParen:
			if pDepth > 0 {
				pDepth--
			}
		case TokLBracket:
			bDepth++
		case TokRBracket:
			if bDepth > 0 {
				bDepth--
			}
		case TokSemi:
			if pDepth == 0 && bDepth == 0 {
				return i
			}
		}
	}
	return -1
}

func scanUntilSemi(b *codeBuf, startIdx int) int {
	for i := startIdx; ; i++ {
		tok, ok := b.at(i)
		if !ok {
			return b.lastIndex()
		}
		if tok.Kind == TokSemi {
			return i
		}
	}
}

// NormalizeSignature produces a comparison form of C/AL source text: comments and
// layout are dropped, all tokens are single-spaced, "@<number>" object-ID suffixes
// are removed and identifiers/keywords are lowercased. String literals are kept
// case-sensitively unless lowerStrings is true (procedure body comparison per CAL041
// normalizes casing completely, declaration comparison keeps TextConst payloads).
func NormalizeSignature(raw string, lowerStrings bool) string {
	var b strings.Builder
	prevAt := false
	for _, t := range Lex(raw) {
		if t.IsTrivia() || t.Kind == TokEOF {
			continue
		}
		if t.Kind == TokAt {
			prevAt = true
			continue
		}
		if prevAt {
			prevAt = false
			if t.Kind == TokNumber {
				continue
			}
		}
		text := t.Text
		if t.Kind != TokString || lowerStrings {
			text = strings.ToLower(text)
		}
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(text)
	}
	return b.String()
}

func lineStartOf(s string, pos int) int {
	if pos <= 0 {
		return 0
	}
	idx := strings.LastIndexByte(s[:pos], '\n')
	if idx == -1 {
		return 0
	}
	return idx + 1
}

func lineEndAfter(s string, pos int) int {
	if pos >= len(s) {
		return len(s)
	}
	idx := strings.IndexByte(s[pos:], '\n')
	if idx == -1 {
		return len(s)
	}
	return pos + idx + 1
}
