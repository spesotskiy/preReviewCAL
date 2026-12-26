package syntax

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"prereviewcal/internal/textpos"
)

type scanMode int

const (
	modeMeta scanMode = iota
	modeCode
)

type parser struct {
	raw            string
	mode           scanMode
	allowMultiline bool

	// Cursor: pos is the scan start for the next not-yet-cached token. When
	// hasCur is true, cur is the cached next significant token and pos is just
	// after it; lookStart is where scanning for cur (including its leading
	// trivia) began.
	pos           int
	hasCur        bool
	cur           Token
	lookStart     int
	pendingTrivia []Token
	triviaBuf     []Token

	toks      []Token
	diags     []SyntaxDiagnostic
	diagSeen  map[diagKey]bool
	lineIndex *textpos.LineIndex
	unclosed  []Token
}

type diagKey struct {
	start int
	end   int
	msg   string
}

type nodeMark struct {
	tok   int
	start int
}

// Parse parses input into a lossless concrete syntax tree. It never fails and
// never panics; every input byte is present in Tree.Root.Tokens.
func Parse(input []byte) *Tree {
	raw := string(input)
	p := &parser{raw: raw, mode: modeMeta, toks: make([]Token, 0, initialTokenCapacity(raw))}
	t := &Tree{Raw: raw, HadBOM: strings.HasPrefix(raw, "\xef\xbb\xbf")}
	if t.HadBOM && len(raw) >= 3 {
		p.toks = append(p.toks, Token{Kind: TokBOM, Start: 0, End: 3, Text: raw[:3]})
		p.pos = 3
	}

	p.mode = modeMeta
	var children []*Node
	for {
		p.flushTrivia()
		tok := p.peek()
		if tok.Kind == TokEOF {
			break
		}
		if tok.IsWord("OBJECT") {
			if obj := p.parseObject(); obj != nil {
				children = append(children, obj)
			}
			continue
		}
		if errNode := p.parseTopLevelError(); errNode != nil {
			children = append(children, errNode)
		}
	}

	p.finishAll()
	p.attachTriviaLinks()
	root := &Node{Kind: KindFile, Start: 0, End: len(raw), Text: raw, Children: children, Tokens: p.toks}
	for _, ut := range p.unclosed {
		errNode := &Node{
			Kind:   KindError,
			Start:  ut.Start,
			End:    ut.End,
			Text:   p.raw[ut.Start:ut.End],
			Name:   unclosedLabel(ut),
			Tokens: []Token{ut},
		}
		attachNode(root, errNode)
	}
	t.Root = root
	t.Diagnostics = p.diags
	t.lineIndex = p.lineIndex
	return t
}

// Each report layout occupies a single raw token regardless of its size.
// Only adjust the allocation hint. Parse still sees the entire file, including
// missing sentinels and any sections following the first layout.
func initialTokenCapacity(raw string) int {
	reserve := len(raw)/3 + 16
	const space = " \t\r\n"
	header := strings.TrimLeft(strings.TrimPrefix(raw, "\xef\xbb\xbf"), space)
	if !hasFoldPrefix(header, "OBJECT") || !hasFoldPrefix(strings.TrimLeft(header[len("OBJECT"):], space), "Report") {
		return reserve
	}
	for rest := raw; len(rest) > 0; {
		_, rest, _ = strings.Cut(rest, "\n")
		line := strings.TrimLeft(rest, " \t")
		for _, name := range [...]string{"RDLDATA", "WORDLAYOUT"} {
			if !hasFoldPrefix(line, name) {
				continue
			}
			body := strings.TrimLeft(line[len(name):], space)
			for strings.HasPrefix(body, "//") {
				_, body, _ = strings.Cut(body, "\n")
				body = strings.TrimLeft(body, space)
			}
			if strings.HasPrefix(body, "{") {
				return min(reserve, (len(raw)-len(body))/3+32)
			}
		}
	}
	return reserve
}

func attachNode(root, child *Node) {
	if root == nil || child == nil {
		return
	}
	cur := root
	for {
		var next *Node
		for _, c := range cur.Children {
			if c != nil && c.Start <= child.Start && child.End <= c.End && !(c.Start == child.Start && c.End == child.End) &&
				!(c.Start == c.End) {
				next = c
				break
			}
		}
		if next == nil {
			break
		}
		cur = next
	}
	cur.Children = append(cur.Children, child)
}

func unclosedLabel(t Token) string {
	switch t.Kind {
	case TokString:
		return "unclosed string"
	case TokQuotedIdent:
		return "unclosed quoted identifier"
	case TokBlockComment:
		return "unclosed block comment"
	case TokBracketValue:
		return "unclosed bracket value"
	default:
		return "unclosed token"
	}
}

func unclosedMessage(t Token) string {
	switch t.Kind {
	case TokString:
		return "unclosed string literal"
	case TokQuotedIdent:
		return "unclosed quoted identifier"
	case TokBlockComment:
		return "unclosed block comment"
	case TokBracketValue:
		return "unclosed bracket value"
	default:
		return "unclosed token"
	}
}

func (p *parser) addDiag(start, end int, msg string) {
	n := len(p.raw)
	if start < 0 {
		start = 0
	}
	if end > n {
		end = n
	}
	if start > n {
		start = n
	}
	if end < start {
		end = start
	}
	if start == end {
		if start < n {
			end = start + 1
		} else if n > 0 {
			start = n - 1
			end = n
		}
	}
	if p.diagSeen == nil {
		p.diagSeen = make(map[diagKey]bool)
	}
	k := diagKey{start: start, end: end, msg: msg}
	if p.diagSeen[k] {
		return
	}
	p.diagSeen[k] = true
	if p.lineIndex == nil {
		p.lineIndex = textpos.NewLineIndex(p.raw)
	}
	p.diags = append(p.diags, SyntaxDiagnostic{
		Start:   start,
		End:     end,
		Line:    p.lineIndex.Line1Based(start),
		Message: msg,
		Code:    DiagCodeSyntax,
	})
}

// scanTokenAt scans one lossless token (including trivia) starting at pos.
func scanTokenAt(src string, pos int, mode scanMode, allowMulti bool) Token {
	n := len(src)
	if pos < 0 || pos >= n {
		return Token{Kind: TokEOF, Start: pos, End: pos}
	}
	i := pos
	ch := src[i]
	mk := func(kind TokenKind, end int, unclosed bool) Token {
		return Token{Kind: kind, Start: i, End: end, Text: src[i:end], Unclosed: unclosed}
	}

	if ch == '\r' && i+1 < n && src[i+1] == '\n' {
		return mk(TokNewline, i+2, false)
	}
	if ch == '\n' {
		return mk(TokNewline, i+1, false)
	}
	if ch == ' ' || ch == '\t' {
		j := i + 1
		for j < n && (src[j] == ' ' || src[j] == '\t') {
			j++
		}
		return mk(TokWhitespace, j, false)
	}
	if ch == '/' && i+1 < n && src[i+1] == '/' {
		j := i + 2
		for j < n && src[j] != '\n' && src[j] != '\r' {
			j++
		}
		return mk(TokLineComment, j, false)
	}
	if ch == '{' {
		if mode == modeMeta {
			return mk(TokLBrace, i+1, false)
		}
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
		return mk(TokBlockComment, j, depth > 0)
	}
	if ch == '}' {
		return mk(TokRBrace, i+1, false)
	}
	if mode == modeMeta && ch == '[' {
		j := i + 1
		depth := 1
		closed := false
		for j < n {
			c := src[j]
			if c == '"' {
				// Double-quoted segments inside NAV ML bracket values ([ENU=" ,Total"])
				// only quote up to a matching '"' on the same line; an unmatched '"'
				// in a localized tooltip must not swallow the closing ']'.
				if end := scanLineQuotedEnd(src, j, '"'); end > j {
					j = end
					continue
				}
			}
			if c == '[' {
				depth++
			} else if c == ']' {
				depth--
				if depth == 0 {
					j++
					closed = true
					break
				}
			}
			j++
		}
		if !closed {
			j = n
		}
		return mk(TokBracketValue, j, !closed)
	}
	if ch == '\'' || ch == '"' {
		kind := TokString
		if ch == '"' {
			kind = TokQuotedIdent
		}
		j := i + 1
		closed := false
		for j < n {
			c := src[j]
			if c == ch {
				if j+1 < n && src[j+1] == ch {
					j += 2
					continue
				}
				j++
				closed = true
				break
			}
			if !allowMulti && (c == '\n' || c == '\r') {
				break
			}
			j++
		}
		return mk(kind, j, !closed)
	}
	if ch >= '0' && ch <= '9' {
		j := i + 1
		for j < n && src[j] >= '0' && src[j] <= '9' {
			j++
		}
		if j < n && src[j] == '.' && j+1 < n && src[j+1] >= '0' && src[j+1] <= '9' {
			j++
			for j < n && src[j] >= '0' && src[j] <= '9' {
				j++
			}
		}
		if j+1 < n && (src[j] == 'D' || src[j] == 'd') && (src[j+1] == 'T' || src[j+1] == 't') && !isIdentPartAt(src, j+2) {
			j += 2
		} else if j < n && (src[j] == 'D' || src[j] == 'd' || src[j] == 'T' || src[j] == 't' || src[j] == 'L' || src[j] == 'l') && !isIdentPartAt(src, j+1) {
			j++
		}
		return mk(TokNumber, j, false)
	}
	if ch < utf8.RuneSelf && asciiIdentStart[ch] {
		if mode == modeMeta && (ch == 'O' || ch == 'o') && hasFoldPrefix(src[i:], "OBJECT-PROPERTIES") {
			end := i + len("OBJECT-PROPERTIES")
			if end >= n || !isIdentPartAt(src, end) {
				return mk(TokIdent, end, false)
			}
		}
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
		return mk(TokIdent, j, false)
	}
	if ch >= utf8.RuneSelf {
		r, size := utf8.DecodeRuneInString(src[i:])
		if r != utf8.RuneError || size > 1 {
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
				return mk(TokIdent, j, false)
			}
			return mk(TokOther, i+size, false)
		}
		return mk(TokOther, i+size, false)
	}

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
			return mk(kind, i+2, false)
		}
	}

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
	return mk(kind, i+1, false)
}

func scanQuotedEnd(src string, start int, quote byte, allowMulti bool) int {
	n := len(src)
	j := start + 1
	for j < n {
		c := src[j]
		if c == quote {
			if j+1 < n && src[j+1] == quote {
				j += 2
				continue
			}
			return j + 1
		}
		if !allowMulti && (c == '\n' || c == '\r') {
			return j
		}
		j++
	}
	return n
}

// scanLineQuotedEnd scans a single-line quote starting at start and returns the
// byte offset just past its matching closing quote, or start when no closing
// quote appears on the same line.
func scanLineQuotedEnd(src string, start int, quote byte) int {
	n := len(src)
	j := start + 1
	for j < n {
		c := src[j]
		if c == quote {
			if j+1 < n && src[j+1] == quote {
				j += 2
				continue
			}
			return j + 1
		}
		if c == '\n' || c == '\r' {
			return start
		}
		j++
	}
	return start
}

var (
	asciiIdentStart [128]bool
	asciiIdentPart  [128]bool
)

func init() {
	for c := 'a'; c <= 'z'; c++ {
		asciiIdentStart[c] = true
		asciiIdentPart[c] = true
	}
	for c := 'A'; c <= 'Z'; c++ {
		asciiIdentStart[c] = true
		asciiIdentPart[c] = true
	}
	asciiIdentStart['_'] = true
	asciiIdentPart['_'] = true
	for c := '0'; c <= '9'; c++ {
		asciiIdentPart[c] = true
	}
}

func isIdentStartRune(r rune) bool {
	return unicode.IsLetter(r) || r == '_'
}

func isIdentPartRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_'
}

func isIdentPartAt(s string, idx int) bool {
	if idx >= len(s) {
		return false
	}
	r, _ := utf8.DecodeRuneInString(s[idx:])
	return isIdentPartRune(r)
}

func hasFoldPrefix(s, prefix string) bool {
	if len(s) < len(prefix) {
		return false
	}
	return strings.EqualFold(s[:len(prefix)], prefix)
}

func (p *parser) peek() Token {
	if p.hasCur {
		return p.cur
	}
	p.lookStart = p.pos
	scanPos := p.pos
	p.triviaBuf = p.triviaBuf[:0]
	for scanPos < len(p.raw) {
		tok := scanTokenAt(p.raw, scanPos, p.mode, p.allowMultiline)
		if tok.Kind == TokEOF {
			break
		}
		if tok.IsTrivia() {
			p.triviaBuf = append(p.triviaBuf, tok)
			scanPos = tok.End
			continue
		}
		if len(p.triviaBuf) > 0 {
			p.pendingTrivia = p.triviaBuf
		} else {
			p.pendingTrivia = nil
		}
		p.cur = tok
		p.hasCur = true
		p.pos = tok.End
		return tok
	}
	if len(p.triviaBuf) > 0 {
		p.pendingTrivia = p.triviaBuf
	} else {
		p.pendingTrivia = nil
	}
	p.cur = Token{Kind: TokEOF, Start: len(p.raw), End: len(p.raw)}
	p.hasCur = true
	p.pos = len(p.raw)
	return p.cur
}

func (p *parser) emitTrivia(t Token) {
	if t.Unclosed {
		p.addDiag(t.Start, t.End, unclosedMessage(t))
		p.unclosed = append(p.unclosed, t)
	}
	p.toks = append(p.toks, t)
}

func (p *parser) flushTrivia() {
	p.peek()
	if len(p.pendingTrivia) > 0 {
		for _, t := range p.pendingTrivia {
			p.emitTrivia(t)
		}
		p.pendingTrivia = nil
		if p.hasCur {
			if p.cur.Kind == TokEOF {
				p.lookStart = len(p.raw)
			} else {
				p.lookStart = p.cur.Start
			}
		}
	}
}

func (p *parser) consume() Token {
	tok := p.peek()
	if len(p.pendingTrivia) > 0 {
		for _, t := range p.pendingTrivia {
			p.emitTrivia(t)
		}
		p.pendingTrivia = nil
	}
	if tok.Kind == TokEOF {
		return tok
	}
	if tok.Unclosed {
		p.addDiag(tok.Start, tok.End, unclosedMessage(tok))
		p.unclosed = append(p.unclosed, tok)
	}
	p.toks = append(p.toks, tok)
	p.hasCur = false
	return tok
}

func (p *parser) setMode(m scanMode) {
	if p.mode == m {
		return
	}
	p.mode = m
	if p.hasCur {
		p.pos = p.lookStart
		p.hasCur = false
		p.pendingTrivia = nil
	}
}

func (p *parser) setAllowMultiline(v bool) {
	if p.allowMultiline == v {
		return
	}
	p.allowMultiline = v
	if p.hasCur {
		p.pos = p.lookStart
		p.hasCur = false
		p.pendingTrivia = nil
	}
}

func (p *parser) finishAll() {
	p.flushTrivia()
	end := 0
	if len(p.toks) > 0 {
		end = p.toks[len(p.toks)-1].End
	}
	if end < len(p.raw) {
		p.toks = append(p.toks, Token{Kind: TokRaw, Start: end, End: len(p.raw), Text: p.raw[end:]})
	}
}

func (p *parser) attachTriviaLinks() {
	toks := p.toks
	for i := range toks {
		if toks[i].IsTrivia() {
			continue
		}
		j := i
		for j > 0 && toks[j-1].IsTrivia() {
			j--
		}
		if j < i {
			toks[i].Leading = toks[j:i]
		}
		k := i + 1
		for k < len(toks) && toks[k].IsTrivia() {
			k++
		}
		if k > i+1 {
			toks[i].Trailing = toks[i+1 : k]
		}
	}
}

func (p *parser) pendingHasNewline() bool {
	for _, t := range p.pendingTrivia {
		if t.Kind == TokNewline {
			return true
		}
	}
	return false
}

func (p *parser) curAtLineStart() bool {
	if p.pendingHasNewline() {
		return true
	}
	if len(p.toks) == 0 {
		return true
	}
	if len(p.toks) == 1 && p.toks[0].Kind == TokBOM {
		return true
	}
	return false
}

func (p *parser) nextTokenAfter(pos int) (Token, bool) {
	for pos < len(p.raw) {
		tok := scanTokenAt(p.raw, pos, p.mode, p.allowMultiline)
		if tok.Kind == TokEOF {
			return tok, false
		}
		if tok.IsTrivia() {
			pos = tok.End
			continue
		}
		return tok, true
	}
	return Token{Kind: TokEOF, Start: len(p.raw), End: len(p.raw)}, false
}

func (p *parser) markNode() nodeMark {
	p.flushTrivia()
	tok := p.peek()
	start := len(p.raw)
	if tok.Kind != TokEOF {
		start = tok.Start
	}
	return nodeMark{tok: len(p.toks), start: start}
}

func (p *parser) finishNode(kind Kind, mark nodeMark, name string, children ...*Node) *Node {
	end := mark.start
	if len(p.toks) > mark.tok {
		end = p.toks[len(p.toks)-1].End
	}
	var toks []Token
	if mark.tok <= len(p.toks) {
		toks = p.toks[mark.tok:len(p.toks):len(p.toks)]
	}
	text := ""
	if mark.start >= 0 && end >= mark.start && end <= len(p.raw) {
		text = p.raw[mark.start:end]
	}
	var kids []*Node
	for _, c := range children {
		if c != nil {
			kids = append(kids, c)
		}
	}
	return &Node{Kind: kind, Start: mark.start, End: end, Text: text, Name: name, Children: kids, Tokens: toks}
}

func (p *parser) missingNode(pos int, expected string) *Node {
	if pos < 0 {
		pos = 0
	}
	if pos > len(p.raw) {
		pos = len(p.raw)
	}
	return &Node{Kind: KindMissing, Start: pos, End: pos, Name: expected}
}

func (p *parser) diagMissing(pos int, msg string) {
	p.addDiag(pos, pos, msg)
}

// blockMissingAnchor computes the diagnostic span and zero-length missing-node
// offset for an unclosed block/CASE/REPEAT. It anchors to the last consumed
// significant token inside the construct (preferring a same-line "END;" pair
// when present) so the error highlights the closing line of the unclosed
// procedure/trigger instead of jumping onto the following PROCEDURE, '}' or EOF.
func (p *parser) blockMissingAnchor(mark nodeMark, fallbackPos int) (diagStart, diagEnd, missingPos int) {
	lastIdx := -1
	for i := len(p.toks) - 1; i >= mark.tok; i-- {
		if !p.toks[i].IsTrivia() {
			lastIdx = i
			break
		}
	}
	if lastIdx < 0 {
		return fallbackPos, fallbackPos, fallbackPos
	}
	last := p.toks[lastIdx]
	if last.Kind == TokSemi {
		for j := lastIdx - 1; j >= mark.tok; j-- {
			if p.toks[j].IsTrivia() {
				continue
			}
			if p.toks[j].IsWord("END") {
				sameLine := true
				for k := p.toks[j].End; k < last.Start; k++ {
					if p.raw[k] == '\n' || p.raw[k] == '\r' {
						sameLine = false
						break
					}
				}
				if sameLine {
					return p.toks[j].Start, last.End, last.End
				}
			}
			break
		}
	}
	return last.Start, last.End, last.End
}

func (p *parser) emitMissingBlockClose(mark nodeMark, fallbackPos int, expected, msg string) *Node {
	start, end, pos := p.blockMissingAnchor(mark, fallbackPos)
	p.addDiag(start, end, msg)
	return p.missingNode(pos, expected)
}

func (p *parser) errorNodeForLastToken(tok Token) *Node {
	if len(p.toks) == 0 {
		return &Node{Kind: KindError, Start: tok.Start, End: tok.End, Text: tok.Text, Tokens: []Token{tok}}
	}
	last := p.toks[len(p.toks)-1]
	// Find the token itself at the end of p.toks (trivia may precede it).
	idx := len(p.toks) - 1
	for idx > 0 && p.toks[idx].Start != tok.Start {
		idx--
	}
	return &Node{Kind: KindError, Start: last.Start, End: last.End, Text: last.Text, Tokens: p.toks[idx : idx+1 : idx+1]}
}

// ---------------------------------------------------------------------------
// Object / section structure
// ---------------------------------------------------------------------------

var sectionNameSet = map[string]bool{
	"OBJECT-PROPERTIES": true,
	"PROPERTIES":        true,
	"FIELDS":            true,
	"KEYS":              true,
	"FIELDGROUPS":       true,
	"CONTROLS":          true,
	"DATASET":           true,
	"REQUESTPAGE":       true,
	"LABELS":            true,
	"ELEMENTS":          true,
	"EVENTS":            true,
	"ACTIONS":           true,
	"MENUNODES":         true,
	"MENUS":             true,
	"CODE":              true,
	"RDLDATA":           true,
	"WORDLAYOUT":        true,
}

func isSectionNameToken(tok Token) bool {
	if tok.Kind != TokIdent {
		return false
	}
	return sectionNameSet[strings.ToUpper(tok.Text)]
}

var objectTypeSet = map[string]bool{
	"TABLE":     true,
	"FORM":      true,
	"REPORT":    true,
	"DATAPORT":  true,
	"CODEUNIT":  true,
	"XMLPORT":   true,
	"MENUSUITE": true,
	"PAGE":      true,
	"QUERY":     true,
}

// isSectionHeaderStart reports whether tok starts a real section header
// (`SECTION {`) rather than being a bare identifier that happens to share a
// section name inside code or a property value (for example `Code;`,
// `Code(...)`, `Code := ...`, `Code.Field`, `Code[1]` or `FieldGroup=...`).
// The lookahead deliberately scans in metadata mode so a `{` on the following
// line is still recognized even when the current parser mode is code (where
// `{` normally begins a comment).
func (p *parser) isSectionHeaderStart(tok Token) bool {
	if !isSectionNameToken(tok) {
		return false
	}
	nxt, ok := nextTokenFrom(p.raw, tok.End, modeMeta, false)
	return ok && nxt.Kind == TokLBrace
}

// isObjectHeaderStart reports whether tok is an OBJECT keyword followed by a
// valid object type, rather than an `Object` identifier used in code or a
// CalcFormula (`Object.GET`, `Object.TESTFIELD`, `Object :=`, `Object Type=...`).
func (p *parser) isObjectHeaderStart(tok Token) bool {
	if !tok.IsWord("OBJECT") {
		return false
	}
	nxt, ok := nextTokenFrom(p.raw, tok.End, modeMeta, false)
	return ok && nxt.Kind == TokIdent && objectTypeSet[strings.ToUpper(nxt.Text)]
}

func isNestedSectionName(tok Token) bool {
	if tok.Kind != TokIdent {
		return false
	}
	up := strings.ToUpper(tok.Text)
	switch up {
	case "CODE", "RDLDATA", "WORDLAYOUT", "OBJECT-PROPERTIES":
		return false
	}
	return sectionNameSet[up]
}

func (p *parser) parseTopLevelError() *Node {
	mark := p.markNode()
	tok := p.peek()
	p.addDiag(tok.Start, tok.End, "expected 'OBJECT' at top level")
	p.consume()
	for {
		cur := p.peek()
		if cur.Kind == TokEOF || p.isObjectHeaderStart(cur) || p.pendingHasNewline() {
			break
		}
		if cur.Kind == TokRBrace || cur.Kind == TokLBrace {
			break
		}
		p.consume()
	}
	return p.finishNode(KindError, mark, "expected OBJECT")
}

func (p *parser) parseObject() *Node {
	objMark := p.markNode()
	headerMark := p.markNode()
	p.consume() // OBJECT

	objType := ""
	objID := ""
	objName := ""

	cur := p.peek()
	if p.pendingHasNewline() || cur.Kind == TokEOF || cur.Kind == TokLBrace || cur.Kind == TokRBrace {
		p.diagMissing(cur.Start, "expected object type after 'OBJECT'")
	} else {
		tt := p.consume()
		objType = tt.Text
	}

	cur = p.peek()
	if p.pendingHasNewline() || cur.Kind == TokEOF || cur.Kind == TokLBrace || cur.Kind == TokRBrace {
		p.diagMissing(cur.Start, "expected object ID")
	} else if cur.Kind == TokNumber {
		it := p.consume()
		objID = it.Text
	} else if cur.Kind == TokIdent || cur.Kind == TokQuotedIdent {
		// Missing ID: leave the token for the object name.
		p.diagMissing(cur.Start, "expected object ID")
	} else {
		it := p.consume()
		objID = it.Text
		p.addDiag(it.Start, it.End, "invalid object ID")
	}

	nameStart := -1
	nameEnd := -1
	for {
		cur = p.peek()
		if cur.Kind == TokEOF || cur.Kind == TokLBrace || cur.Kind == TokRBrace {
			break
		}
		if p.pendingHasNewline() {
			break
		}
		nt := p.consume()
		if nameStart < 0 {
			nameStart = nt.Start
		}
		nameEnd = nt.End
	}
	if nameStart >= 0 {
		objName = strings.TrimSpace(p.raw[nameStart:nameEnd])
	} else {
		p.diagMissing(cur.Start, "expected object name")
	}
	header := p.finishNode(KindObjectHeader, headerMark, objName)
	_ = objID
	children := []*Node{header}
	if objName == "" {
		objName = objType
	}

	p.flushTrivia()
	cur = p.peek()
	if cur.Kind == TokLBrace {
		p.consume()
	} else {
		p.diagMissing(cur.Start, "expected '{' to open object body")
		children = append(children, p.missingNode(cur.Start, "{"))
	}

	for {
		p.flushTrivia()
		cur = p.peek()
		if cur.Kind == TokEOF {
			p.diagMissing(len(p.raw), "missing '}' to close object")
			children = append(children, p.missingNode(len(p.raw), "}"))
			break
		}
		if cur.Kind == TokRBrace {
			p.consume()
			break
		}
		if cur.IsWord("OBJECT") && p.isObjectHeaderStart(cur) && p.curAtLineStart() {
			p.addDiag(cur.Start, cur.End, "missing '}' to close object")
			children = append(children, p.missingNode(cur.Start, "}"))
			break
		}
		if p.isSectionHeaderStart(cur) {
			sec := p.parseSection()
			if sec != nil {
				children = append(children, sec)
			}
			continue
		}
		if errNode := p.parseObjectErrorLine(); errNode != nil {
			children = append(children, errNode)
		}
	}
	return p.finishNode(KindObject, objMark, objName, children...)
}

func (p *parser) parseObjectErrorLine() *Node {
	mark := p.markNode()
	tok := p.peek()
	p.addDiag(tok.Start, tok.End, "unexpected token in object")
	if tok.Kind != TokEOF {
		p.consume()
	}
	for {
		cur := p.peek()
		if cur.Kind == TokEOF || cur.Kind == TokRBrace || cur.Kind == TokLBrace || p.isObjectHeaderStart(cur) || p.isSectionHeaderStart(cur) || p.pendingHasNewline() {
			break
		}
		p.consume()
	}
	return p.finishNode(KindError, mark, "unexpected token")
}

func (p *parser) parseSection() *Node {
	mark := p.markNode()
	nameTok := p.consume()
	name := strings.ToUpper(nameTok.Text)
	var children []*Node

	p.flushTrivia()
	cur := p.peek()
	if cur.Kind != TokLBrace {
		p.diagMissing(cur.Start, "expected '{' after section "+name)
		children = append(children, p.missingNode(cur.Start, "{"))
		return p.finishNode(KindSection, mark, name, children...)
	}
	p.consume() // {

	switch name {
	case "RDLDATA", "WORDLAYOUT":
		p.setMode(modeMeta)
		if rn := p.parseRawLayout(name); rn != nil {
			children = append(children, rn)
		}
		if miss := p.closeSection(name); miss != nil {
			children = append(children, miss)
		}
	case "CODE":
		p.setMode(modeCode)
		children = append(children, p.parseCodeContents()...)
		if miss := p.closeSection(name); miss != nil {
			children = append(children, miss)
		}
		p.setMode(modeMeta)
	default:
		p.setMode(modeMeta)
		p.parseMetadataContents(name, &children)
		if miss := p.closeSection(name); miss != nil {
			children = append(children, miss)
		}
	}
	return p.finishNode(KindSection, mark, name, children...)
}

func (p *parser) closeSection(name string) *Node {
	p.flushTrivia()
	cur := p.peek()
	if cur.Kind == TokRBrace {
		p.consume()
		return nil
	}
	if cur.Kind == TokEOF {
		p.diagMissing(len(p.raw), "missing '}' to close section "+name)
		return p.missingNode(len(p.raw), "}")
	}
	p.addDiag(cur.Start, cur.End, "missing '}' to close section "+name)
	return p.missingNode(cur.Start, "}")
}

func (p *parser) parseRawLayout(name string) *Node {
	sentinel := "END_OF_RDLDATA"
	if name == "WORDLAYOUT" {
		sentinel = "END_OF_WORDLAYOUT"
	}
	rawStart := p.pos
	rawEnd, found := findRawSentinelEnd(p.raw, rawStart, sentinel)
	if !found {
		if closePos, ok := emptyRawLayoutClose(p.raw, rawStart); ok {
			rawEnd = closePos
		} else {
			rawEnd = len(p.raw)
			p.diagMissing(len(p.raw), "missing "+sentinel)
		}
	}
	if rawEnd < rawStart {
		rawEnd = rawStart
	}
	tok := Token{Kind: TokRaw, Start: rawStart, End: rawEnd, Text: p.raw[rawStart:rawEnd]}
	if rawEnd > rawStart {
		p.toks = append(p.toks, tok)
	}
	// Reset cursor past the opaque slice.
	p.pos = rawEnd
	p.hasCur = false
	p.pendingTrivia = nil
	var toks []Token
	if rawEnd > rawStart {
		toks = p.toks[len(p.toks)-1 : len(p.toks)]
	}
	text := ""
	if rawEnd >= rawStart && rawEnd <= len(p.raw) {
		text = p.raw[rawStart:rawEnd]
	}
	return &Node{Kind: KindRawLayout, Start: rawStart, End: rawEnd, Text: text, Name: name, Tokens: toks}
}

// emptyRawLayoutClose reports whether the raw layout body starting at start is
// empty (only spaces, tabs and line breaks) and returns the offset of the
// closing section '}'. NAV exports an unused RDLDATA/WORDLAYOUT section as
// `{ }` without an END_OF_* sentinel.
func emptyRawLayoutClose(raw string, start int) (int, bool) {
	i := start
	for i < len(raw) {
		switch raw[i] {
		case ' ', '\t', '\r', '\n':
			i++
			continue
		case '}':
			return i, true
		default:
			return 0, false
		}
	}
	return 0, false
}

func findRawSentinelEnd(raw string, start int, sentinel string) (int, bool) {
	pos := start
	n := len(raw)
	// Start at the beginning of the next line after the opening brace line.
	if ls := lineStartOfRaw(raw, pos); ls < n {
		le := nextLineEndRaw(raw, pos)
		// If pos is right after '{' and the rest of that line is empty, move to next line.
		if strings.TrimSpace(raw[pos:le]) == "" {
			pos = le
		} else {
			_ = ls
		}
	}
	for pos < n {
		le := nextLineEndRaw(raw, pos)
		if strings.TrimSpace(raw[pos:le]) == sentinel {
			return le, true
		}
		pos = le
	}
	return n, false
}

// ---------------------------------------------------------------------------
// Metadata sections (PROPERTIES, FIELDS, CONTROLS, ...)
// ---------------------------------------------------------------------------

var knownPropertyNames = map[string]bool{
	"captionml": true, "caption": true, "description": true,
	"tablerelation": true, "calcformula": true, "optionstring": true,
	"optioncaptionml": true, "fieldclass": true, "editable": true,
	"visible": true, "enabled": true, "hidevalue": true, "styleexpr": true,
	"sourceexpr": true, "quickentry": true, "showmandatory": true,
	"captionclass": true, "datatype": true, "initvalue": true,
	"containerType": true, "groupType": true, "pagefield": true,
	"permissions": true, "subtype": true, "datasource": true,
	"dataitemtable": true, "dataitemlink": true, "variableName": true,
	"sourcefield": true, "indentation": true, "sourceTable": true,
	"date": true, "time": true, "modified": true, "version list": true,
	"trigger": true, "string": true, "minvalue": true, "maxvalue": true,
}

func isKnownPropertyName(name string) bool {
	low := strings.ToLower(name)
	if knownPropertyNames[low] {
		return true
	}
	return isTriggerName(name)
}

func isTriggerName(name string) bool {
	low := strings.ToLower(strings.TrimSpace(name))
	if i := strings.Index(low, "::"); i >= 0 {
		dir := strings.TrimSpace(low[:i])
		if dir != "export" && dir != "import" {
			return false
		}
		low = strings.TrimSpace(low[i+2:])
	}
	return len(low) > 2 && strings.HasPrefix(low, "on")
}

func (p *parser) parseMetadataContents(sectionName string, children *[]*Node) {
	for {
		tok := p.peek()
		if tok.Kind == TokEOF || tok.Kind == TokRBrace {
			return
		}
		if tok.Kind == TokSemi {
			p.consume()
			continue
		}
		if tok.Kind == TokLBrace {
			if ent := p.parseEntry(sectionName); ent != nil {
				*children = append(*children, ent)
			}
			continue
		}
		if p.isSectionHeaderStart(tok) && p.curAtLineStart() {
			if sectionName == "REQUESTPAGE" && isNestedSectionName(tok) {
				if sec := p.parseSection(); sec != nil {
					*children = append(*children, sec)
				}
				continue
			}
			return
		}
		if p.isObjectHeaderStart(tok) && p.curAtLineStart() {
			return
		}
		if item := p.parseMetaItem(sectionName); item != nil {
			*children = append(*children, item)
			continue
		}
		// Safety net to guarantee progress.
		mark := p.markNode()
		p.addDiag(tok.Start, tok.End, "unexpected token in section "+sectionName)
		p.consume()
		*children = append(*children, p.finishNode(KindError, mark, "unexpected token"))
	}
}

func (p *parser) findEqOnLine() bool {
	cur := p.peek()
	if cur.Kind == TokEOF {
		return false
	}
	pos := cur.Start
	for pos < len(p.raw) {
		tok := scanTokenAt(p.raw, pos, p.mode, p.allowMultiline)
		if tok.Kind == TokEOF {
			return false
		}
		if tok.IsTrivia() {
			if tok.Kind == TokNewline {
				return false
			}
			pos = tok.End
			continue
		}
		if tok.Kind == TokEQ {
			return true
		}
		if tok.Kind == TokSemi || tok.Kind == TokRBrace || tok.Kind == TokLBrace {
			return false
		}
		pos = tok.End
	}
	return false
}

func (p *parser) parseMetaItem(sectionName string) *Node {
	if !p.findEqOnLine() {
		mark := p.markNode()
		cur := p.peek()
		p.addDiag(cur.Start, cur.End, "expected property or trigger")
		consumeLine(p)
		return p.finishNode(KindError, mark, "expected property or trigger")
	}
	mark := p.markNode()
	first := p.peek()
	nameStart := first.Start
	nameEnd := first.End
	var prev Token
	for {
		tok := p.peek()
		if tok.Kind == TokEQ || tok.Kind == TokEOF || tok.Kind == TokSemi || tok.Kind == TokRBrace || tok.Kind == TokLBrace {
			break
		}
		if prev.Kind != 0 && p.pendingHasNewline() {
			break
		}
		prev = p.consume()
		nameEnd = prev.End
	}
	cur := p.peek()
	if cur.Kind != TokEQ {
		p.addDiag(nameStart, nameEnd, "expected '=' in property")
		return p.finishNode(KindError, mark, strings.TrimSpace(p.raw[nameStart:nameEnd]))
	}
	p.consume() // '='
	name := strings.TrimSpace(p.raw[nameStart:nameEnd])
	if isTriggerName(name) {
		node, _ := p.parseTriggerNode(mark, name)
		return node
	}
	node, _ := p.parsePropertyValue(mark, name, false, sectionName)
	return node
}

type propStatus int

const (
	propStopped propStatus = iota
	propConsumedSemi
	propMissingSemi
)

func (p *parser) parseTriggerNode(mark nodeMark, name string) (*Node, bool) {
	p.setMode(modeCode)
	var children []*Node
	p.flushTrivia()
	tok := p.peek()
	if tok.IsWord("VAR") {
		if vs := p.parseVarSection("VAR"); vs != nil {
			children = append(children, vs)
		}
	}
	tok = p.peek()
	if tok.IsWord("BEGIN") {
		if blk := p.parseBlock("", false); blk != nil {
			children = append(children, blk)
		}
	} else {
		pos := len(p.raw)
		if tok.Kind != TokEOF {
			pos = tok.Start
		}
		p.diagMissing(pos, "expected 'BEGIN' in trigger "+name)
		children = append(children, p.missingNode(pos, "BEGIN"))
	}
	consumedSemi := false
	next := p.peek()
	if next.Kind == TokSemi {
		p.consume()
		consumedSemi = true
	} else if next.Kind != TokEOF && next.Kind != TokRBrace {
		p.addDiag(next.Start, next.End, "missing ';' after trigger "+name)
		children = append(children, p.missingNode(next.Start, ";"))
	}
	p.setMode(modeMeta)
	return p.finishNode(KindTrigger, mark, name, children...), consumedSemi
}

// startsActionsSectionValue reports whether the property value that starts at
// the current token is `ACTIONS { ... }` (e.g. ActionList=ACTIONS { ... }).
func (p *parser) startsActionsSectionValue() bool {
	tok := p.peek()
	if !tok.IsWord("ACTIONS") {
		return false
	}
	nxt, ok := p.nextTokenAfter(tok.End)
	return ok && nxt.Kind == TokLBrace
}

func (p *parser) parsePropertyValue(mark nodeMark, name string, entryMode bool, sectionName string) (*Node, propStatus) {
	if strings.EqualFold(sectionName, "OBJECT-PROPERTIES") && strings.EqualFold(name, "Version List") {
		return p.parseVersionListValue(mark, name)
	}
	if strings.EqualFold(name, "Description") {
		return p.parseDescriptionValue(mark, name)
	}
	if p.startsActionsSectionValue() {
		var children []*Node
		if sec := p.parseSection(); sec != nil {
			children = append(children, sec)
		}
		status := propStopped
		if p.peek().Kind == TokSemi {
			p.consume()
			status = propConsumedSemi
		}
		return p.finishNode(KindProperty, mark, name, children...), status
	}
	var children []*Node
	parenDepth := 0
	consumedValue := false
	prevTok := Token{}
	status := propStopped
	for {
		tok := p.peek()
		if tok.Kind == TokEOF {
			break
		}
		if parenDepth == 0 {
			if tok.Kind == TokSemi {
				p.consume()
				status = propConsumedSemi
				break
			}
			if tok.Kind == TokRBrace {
				break
			}
			if tok.Kind == TokLBrace {
				if p.curAtLineStart() {
					break
				}
				if !entryMode && p.curAtLineStart() {
					break
				}
			}
			if !consumedValue && p.curAtLineStart() && tok.Kind == TokIdent && (isKnownPropertyName(tok.Text) || isTriggerName(tok.Text)) {
				if nxt, ok := p.nextTokenAfter(tok.End); ok && nxt.Kind == TokEQ {
					// The property has an empty value and the next property
					// begins on the following line without a ';'.
					break
				}
			}
			if consumedValue && p.curAtLineStart() && (p.isSectionHeaderStart(tok) || p.isObjectHeaderStart(tok)) {
				break
			}
			if consumedValue && p.curAtLineStart() && tok.Kind == TokIdent && prevTok.Kind != TokEQ && prevTok.Kind != TokAssign && prevTok.Kind != TokComma && prevTok.Kind != TokLParen && isKnownPropertyName(tok.Text) {
				if nxt, ok := p.nextTokenAfter(tok.End); ok && nxt.Kind == TokEQ {
					p.addDiag(tok.Start, tok.End, "missing ';' before property "+tok.Text)
					children = append(children, p.missingNode(tok.Start, ";"))
					status = propMissingSemi
					break
				}
			}
		} else if tok.Kind == TokRBrace {
			break
		}
		tok = p.consume()
		consumedValue = true
		prevTok = tok
		if tok.Kind == TokLParen {
			parenDepth++
		} else if tok.Kind == TokRParen && parenDepth > 0 {
			parenDepth--
		}
	}
	if !consumedValue {
		// NAV 2017 exports cleared properties such as `Permissions=;` and
		// `ToolTipML=;` as an empty value before `;` or `}`. Those are valid.
		if status != propConsumedSemi && p.peek().Kind != TokRBrace {
			tok := p.peek()
			pos := len(p.raw)
			if tok.Kind != TokEOF {
				pos = tok.Start
			}
			p.diagMissing(pos, "expected property value after '='")
			children = append(children, p.missingNode(pos, "value"))
		}
	}
	return p.finishNode(KindProperty, mark, name, children...), status
}

// parseDescriptionValue parses the free-text Description property. Unlike
// C/AL code and most other properties, Description is unquoted English text
// that can contain unescaped apostrophes (e.g. "User's Yammer login ...").
// Scanning it as raw text until ';' or '}' avoids lexing those apostrophes as
// unclosed C/AL string literals.
func (p *parser) parseDescriptionValue(mark nodeMark, name string) (*Node, propStatus) {
	if p.hasCur {
		p.pos = p.lookStart
		p.hasCur = false
		p.pendingTrivia = nil
	}
	var children []*Node
	start := p.pos
	if start > len(p.raw) {
		start = len(p.raw)
	}
	const (
		descStopEOF = iota
		descStopSemi
		descStopRBrace
		descStopNextProp
	)
	stop := descStopEOF
	nextName := ""
	i := start
	for i < len(p.raw) {
		c := p.raw[i]
		if c == ';' {
			stop = descStopSemi
			break
		}
		if c == '}' {
			stop = descStopRBrace
			break
		}
		if c == '\r' || c == '\n' {
			j := i
			if c == '\r' && j+1 < len(p.raw) && p.raw[j+1] == '\n' {
				j += 2
			} else {
				j++
			}
			for j < len(p.raw) && (p.raw[j] == ' ' || p.raw[j] == '\t') {
				j++
			}
			if nm, ok := p.propertyNameAtLineStart(j); ok {
				stop = descStopNextProp
				nextName = nm
				break
			}
		}
		i++
	}
	valueEnd := i
	if valueEnd < start {
		valueEnd = start
	}
	if valueEnd > start {
		p.toks = append(p.toks, Token{Kind: TokRaw, Start: start, End: valueEnd, Text: p.raw[start:valueEnd]})
	}
	p.pos = valueEnd
	p.hasCur = false
	p.pendingTrivia = nil
	hasValue := strings.TrimSpace(p.raw[start:valueEnd]) != ""
	status := propStopped
	switch stop {
	case descStopSemi:
		p.consume()
		status = propConsumedSemi
	case descStopRBrace:
		// Leave '}' for the caller.
	case descStopNextProp:
		nxt, _ := nextTokenFrom(p.raw, valueEnd, p.mode, p.allowMultiline)
		if !hasValue {
			p.diagMissing(nxt.Start, "expected property value after '='")
			children = append(children, p.missingNode(nxt.Start, "value"))
		} else {
			p.addDiag(nxt.Start, nxt.End, "missing ';' before property "+nextName)
			children = append(children, p.missingNode(nxt.Start, ";"))
			status = propMissingSemi
		}
	default:
		if !hasValue {
			pos := len(p.raw)
			p.diagMissing(pos, "expected property value after '='")
			children = append(children, p.missingNode(pos, "value"))
		}
	}
	return p.finishNode(KindProperty, mark, name, children...), status
}

// parseVersionListValue consumes an OBJECT-PROPERTIES Version List value as
// opaque plain text up to the trailing ';' on the line (or the closing '}' of
// a single-line OBJECT-PROPERTIES { ... } block), so brackets, braces, quotes,
// comments and semicolons inside the value never break section parsing or
// trigger false syntax diagnostics.
func (p *parser) parseVersionListValue(mark nodeMark, name string) (*Node, propStatus) {
	if p.hasCur {
		p.pos = p.lookStart
		p.hasCur = false
		p.pendingTrivia = nil
	}
	start := p.pos
	if start > len(p.raw) {
		start = len(p.raw)
	}
	lineEnd := start
	for lineEnd < len(p.raw) && p.raw[lineEnd] != '\r' && p.raw[lineEnd] != '\n' {
		lineEnd++
	}
	trimmedEnd := lineEnd
	for trimmedEnd > start && (p.raw[trimmedEnd-1] == ' ' || p.raw[trimmedEnd-1] == '\t') {
		trimmedEnd--
	}
	// Single-line `OBJECT-PROPERTIES { ... Version List=X; }`: leave the final
	// '}' for closeSection.
	lineStart := lineStartOfRaw(p.raw, start)
	if trimmedEnd > start && p.raw[trimmedEnd-1] == '}' && strings.IndexByte(p.raw[lineStart:start], '{') >= 0 {
		trimmedEnd--
		for trimmedEnd > start && (p.raw[trimmedEnd-1] == ' ' || p.raw[trimmedEnd-1] == '\t') {
			trimmedEnd--
		}
	}
	hasSemi := trimmedEnd > start && p.raw[trimmedEnd-1] == ';'
	valueEnd := trimmedEnd
	if hasSemi {
		valueEnd--
	}
	if valueEnd > start {
		p.toks = append(p.toks, Token{Kind: TokRaw, Start: start, End: valueEnd, Text: p.raw[start:valueEnd]})
	}
	p.pos = valueEnd
	p.hasCur = false
	p.pendingTrivia = nil
	status := propStopped
	if hasSemi {
		p.consume()
		status = propConsumedSemi
	}
	return p.finishNode(KindProperty, mark, name), status
}

// propertyNameAtLineStart reports whether the tokens at pos begin a known
// property or direction-prefixed trigger assignment (`Name=`).
func (p *parser) propertyNameAtLineStart(pos int) (string, bool) {
	tok, ok := nextTokenFrom(p.raw, pos, p.mode, p.allowMultiline)
	if !ok || tok.Kind != TokIdent {
		return "", false
	}
	name := tok.Text
	end := tok.End
	if strings.EqualFold(name, "Export") || strings.EqualFold(name, "Import") {
		scope, ok := nextTokenFrom(p.raw, end, p.mode, p.allowMultiline)
		if !ok || scope.Kind != TokScope || strings.ContainsAny(p.raw[end:scope.Start], "\r\n") {
			return "", false
		}
		member, ok := nextTokenFrom(p.raw, scope.End, p.mode, p.allowMultiline)
		if !ok || member.Kind != TokIdent || strings.ContainsAny(p.raw[scope.End:member.Start], "\r\n") {
			return "", false
		}
		name = strings.TrimSpace(p.raw[tok.Start:member.End])
		end = member.End
	}
	eq, ok := nextTokenFrom(p.raw, end, p.mode, p.allowMultiline)
	if !ok || eq.Kind != TokEQ || strings.ContainsAny(p.raw[end:eq.Start], "\r\n") {
		return "", false
	}
	if !isKnownPropertyName(name) && !isTriggerName(name) {
		return "", false
	}
	return name, true
}

// ---------------------------------------------------------------------------
// Metadata entries: { col ; col ; Property=Value; OnXxx=VAR ... END; }
// ---------------------------------------------------------------------------

type colStatus int

const (
	colStopped colStatus = iota
	colConsumedSep
	colMissingSemi
)

func (p *parser) parseEntry(sectionName string) *Node {
	mark := p.markNode()
	p.consume() // '{'
	var children []*Node
	colIndex := 0
	col3HasContent := false
	for {
		tok := p.peek()
		if tok.Kind == TokEOF {
			p.diagMissing(len(p.raw), "missing '}' to close entry")
			children = append(children, p.missingNode(len(p.raw), "}"))
			break
		}
		if tok.Kind == TokRBrace {
			p.consume()
			break
		}
		if tok.Kind == TokSemi {
			p.consume()
			colIndex++
			continue
		}
		if p.curAtLineStart() && (tok.Kind == TokLBrace || p.isSectionHeaderStart(tok) || p.isObjectHeaderStart(tok)) {
			p.addDiag(tok.Start, tok.End, "missing '}' to close entry")
			children = append(children, p.missingNode(tok.Start, "}"))
			break
		}
		if sectionName == "FIELDS" && colIndex == 3 {
			col3HasContent = true
		}
		status := p.parseEntryColumn(sectionName, &children, tok)
		switch status {
		case colConsumedSep:
			colIndex++
		case colMissingSemi:
			colIndex++
		default:
			// If nothing was consumed, force progress.
			if cur := p.peek(); cur.Start == tok.Start && cur.End == tok.End {
				p.addDiag(cur.Start, cur.End, "unexpected token in entry")
				p.consume()
			}
		}
	}
	if sectionName == "FIELDS" && !col3HasContent {
		pos := mark.start
		if cur := p.peek(); cur.Kind != TokEOF {
			pos = cur.Start
		}
		p.addDiag(pos, pos, "missing ';' between FIELDS entry columns")
		children = append(children, p.missingNode(pos, ";"))
	}
	return p.finishNode(KindEntry, mark, "", children...)
}

// entryLeadingAssignment reports whether first starts a property/trigger
// assignment inside an entry: either `Name=`, or a direction-prefixed XMLport
// trigger such as `Export::OnAfterGetRecord=` / `Import::OnAfterAssignField=`.
func (p *parser) entryLeadingAssignment(first Token) (string, bool) {
	if first.Kind != TokIdent {
		return "", false
	}
	if nxt, ok := p.nextTokenAfter(first.End); ok && nxt.Kind == TokEQ {
		return first.Text, true
	}
	if strings.EqualFold(first.Text, "Export") || strings.EqualFold(first.Text, "Import") {
		scope, ok := nextTokenFrom(p.raw, first.End, p.mode, p.allowMultiline)
		if !ok || scope.Kind != TokScope {
			return "", false
		}
		member, ok := nextTokenFrom(p.raw, scope.End, p.mode, p.allowMultiline)
		if !ok || member.Kind != TokIdent {
			return "", false
		}
		eq, ok := nextTokenFrom(p.raw, member.End, p.mode, p.allowMultiline)
		if !ok || eq.Kind != TokEQ {
			return "", false
		}
		return strings.TrimSpace(p.raw[first.Start:member.End]), true
	}
	return "", false
}

func (p *parser) parseEntryColumn(sectionName string, children *[]*Node, first Token) colStatus {
	if first.Kind == TokIdent {
		if name, ok := p.entryLeadingAssignment(first); ok {
			mark := p.markNode()
			for {
				t := p.peek()
				if t.Kind == TokEOF || t.Kind == TokSemi || t.Kind == TokRBrace {
					break
				}
				p.consume()
				if t.Kind == TokEQ {
					break
				}
			}
			if isTriggerName(name) {
				node, consumedSemi := p.parseTriggerNode(mark, name)
				if node != nil {
					*children = append(*children, node)
				}
				if consumedSemi {
					return colConsumedSep
				}
				return colStopped
			}
			node, st := p.parsePropertyValue(mark, name, true, sectionName)
			if node != nil {
				*children = append(*children, node)
			}
			switch st {
			case propConsumedSemi:
				return colConsumedSep
			case propMissingSemi:
				return colMissingSemi
			default:
				return colStopped
			}
		}
	}

	prev := Token{}
	consumedAny := false
	for {
		tok := p.peek()
		if tok.Kind == TokEOF || tok.Kind == TokRBrace {
			return colStopped
		}
		if tok.Kind == TokSemi {
			p.consume()
			return colConsumedSep
		}
		if p.curAtLineStart() && (tok.Kind == TokLBrace || p.isSectionHeaderStart(tok) || p.isObjectHeaderStart(tok)) {
			return colStopped
		}
		if consumedAny && p.curAtLineStart() && tok.Kind == TokIdent && prev.Kind != TokEQ && prev.Kind != TokAssign && prev.Kind != TokComma && prev.Kind != TokLParen {
			if isKnownPropertyName(tok.Text) || isTriggerName(tok.Text) {
				if nxt, ok := p.nextTokenAfter(tok.End); ok && nxt.Kind == TokEQ {
					p.addDiag(tok.Start, tok.End, "missing ';' before "+tok.Text)
					*children = append(*children, p.missingNode(tok.Start, ";"))
					return colMissingSemi
				}
			}
		}
		if !consumedAny && tok.Kind == TokSemi {
			p.consume()
			return colConsumedSep
		}
		prev = p.consume()
		consumedAny = true
	}
}

// ---------------------------------------------------------------------------
// CODE section and C/AL statements
// ---------------------------------------------------------------------------

func (p *parser) parseCodeContents() []*Node {
	var children []*Node
	for {
		p.flushTrivia()
		tok := p.peek()
		if tok.Kind == TokEOF || tok.Kind == TokRBrace {
			return children
		}
		if p.curAtLineStart() && (p.isSectionHeaderStart(tok) || p.isObjectHeaderStart(tok)) {
			return children
		}
		if tok.Kind == TokSemi {
			m := p.markNode()
			p.consume()
			children = append(children, p.finishNode(KindEmptyStmt, m, ""))
			continue
		}
		if tok.IsWord("VAR") {
			if n := p.parseVarSection("VAR"); n != nil {
				children = append(children, n)
			}
			continue
		}
		if tok.IsWord("BEGIN") {
			if n := p.parseDocumentationBlock(); n != nil {
				children = append(children, n)
			}
			continue
		}
		if tok.Kind == TokLBracket || tok.IsWord("LOCAL") || tok.IsWord("PROCEDURE") || tok.IsWord("EVENT") {
			if n := p.parseProcDecl(); n != nil {
				children = append(children, n)
			}
			continue
		}
		if errNode := p.parseCodeTopLevelError(); errNode != nil {
			children = append(children, errNode)
		}
	}
}

func (p *parser) parseCodeTopLevelError() *Node {
	mark := p.markNode()
	tok := p.peek()
	p.addDiag(tok.Start, tok.End, "unexpected token in CODE section")
	p.consume()
	for {
		cur := p.peek()
		if cur.Kind == TokEOF || cur.Kind == TokRBrace || p.pendingHasNewline() {
			break
		}
		if cur.IsWord("VAR") || cur.IsWord("BEGIN") || cur.IsWord("PROCEDURE") || cur.IsWord("LOCAL") || cur.IsWord("EVENT") || cur.Kind == TokLBracket {
			break
		}
		p.consume()
	}
	return p.finishNode(KindError, mark, "unexpected token")
}

func (p *parser) parseDocumentationBlock() *Node {
	return p.parseBlock("Documentation", true)
}

func (p *parser) parseVarSection(name string) *Node {
	mark := p.markNode()
	// VAR token.
	p.consume()
	var children []*Node
	for {
		tok := p.peek()
		if tok.Kind == TokEOF || tok.Kind == TokRBrace {
			break
		}
		if tok.IsWord("BEGIN") || tok.IsWord("PROCEDURE") || tok.IsWord("LOCAL") || tok.IsWord("EVENT") || (tok.Kind == TokLBracket && p.curAtLineStart()) {
			break
		}
		if tok.IsWord("VAR") {
			// Consecutive VAR is accepted as a new section; let caller handle? Treat as stop.
			break
		}
		if tok.Kind == TokSemi {
			p.consume()
			continue
		}
		if t := p.parseVarDecl(); t != nil {
			children = append(children, t)
		} else {
			// Force progress on an unexpected token.
			markErr := p.markNode()
			cur := p.peek()
			p.addDiag(cur.Start, cur.End, "unexpected token in VAR section")
			p.consume()
			children = append(children, p.finishNode(KindError, markErr, "unexpected token"))
		}
	}
	return p.finishNode(KindVarSection, mark, name, children...)
}

func (p *parser) parseVarDecl() *Node {
	tok := p.peek()
	if tok.Kind != TokIdent && tok.Kind != TokQuotedIdent {
		return nil
	}
	mark := p.markNode()
	nameTok := p.consume()
	name := nameTok.IdentName()
	var children []*Node

	cur := p.peek()
	if cur.Kind == TokAt {
		p.consume()
		if p.peek().Kind == TokNumber {
			p.consume()
		} else {
			p.diagMissing(p.peek().Start, "expected numeric ID after '@'")
			children = append(children, p.missingNode(p.peek().Start, "number"))
		}
	}
	cur = p.peek()
	if cur.Kind != TokColon {
		p.addDiag(cur.Start, cur.End, "expected ':' in variable declaration")
		children = append(children, p.missingNode(cur.Start, ":"))
		// Recover to ';' or declaration anchor on this line.
		for {
			c := p.peek()
			if c.Kind == TokEOF || c.Kind == TokSemi || p.pendingHasNewline() || c.IsWord("BEGIN") || c.Kind == TokRBrace {
				break
			}
			p.consume()
		}
		if p.peek().Kind == TokSemi {
			p.consume()
		}
		return p.finishNode(KindVarDecl, mark, name, children...)
	}
	p.consume() // ':'

	allowMulti := false
	typeCount := 0
	for {
		cur = p.peek()
		if cur.Kind == TokEOF || cur.Kind == TokRBrace {
			p.diagMissing(cur.Start, "missing ';' in variable declaration")
			children = append(children, p.missingNode(cur.Start, ";"))
			break
		}
		if cur.Kind == TokSemi {
			p.consume()
			break
		}
		if cur.IsWord("BEGIN") || cur.IsWord("PROCEDURE") || cur.IsWord("LOCAL") || cur.IsWord("EVENT") || (cur.Kind == TokLBracket && p.curAtLineStart()) {
			p.diagMissing(cur.Start, "missing ';' in variable declaration")
			children = append(children, p.missingNode(cur.Start, ";"))
			break
		}
		if p.pendingHasNewline() && typeCount > 0 && looksLikeVarDeclStart(p.raw, cur, p.mode, p.allowMultiline) {
			p.diagMissing(cur.Start, "missing ';' between variable declarations")
			children = append(children, p.missingNode(cur.Start, ";"))
			break
		}
		cur = p.consume()
		typeCount++
		if cur.IsWord("TextConst") {
			allowMulti = true
			p.setAllowMultiline(true)
		}
	}
	if allowMulti {
		p.setAllowMultiline(false)
	}
	return p.finishNode(KindVarDecl, mark, name, children...)
}

func looksLikeVarDeclStart(raw string, cur Token, mode scanMode, allowMulti bool) bool {
	if cur.Kind != TokIdent && cur.Kind != TokQuotedIdent {
		return false
	}
	pos := cur.End
	next, ok := nextTokenFrom(raw, pos, mode, allowMulti)
	if !ok {
		return false
	}
	if next.Kind == TokAt {
		next2, ok2 := nextTokenFrom(raw, next.End, mode, allowMulti)
		if !ok2 || next2.Kind != TokNumber {
			return false
		}
		next, ok = nextTokenFrom(raw, next2.End, mode, allowMulti)
		if !ok {
			return false
		}
	}
	return next.Kind == TokColon
}

func nextTokenFrom(raw string, pos int, mode scanMode, allowMulti bool) (Token, bool) {
	for pos < len(raw) {
		tok := scanTokenAt(raw, pos, mode, allowMulti)
		if tok.Kind == TokEOF {
			return tok, false
		}
		if tok.IsTrivia() {
			pos = tok.End
			continue
		}
		return tok, true
	}
	return Token{Kind: TokEOF, Start: len(raw), End: len(raw)}, false
}

func (p *parser) parseAttribute() *Node {
	mark := p.markNode()
	p.consume() // '['
	depth := 1
	name := ""
	first := true
	for {
		tok := p.peek()
		if tok.Kind == TokEOF {
			p.diagMissing(len(p.raw), "missing ']' to close attribute")
			return p.finishNode(KindAttribute, mark, name, p.missingNode(len(p.raw), "]"))
		}
		if tok.Kind == TokRBracket {
			p.consume()
			depth--
			if depth == 0 {
				break
			}
			continue
		}
		if tok.Kind == TokLBracket {
			p.consume()
			depth++
			first = false
			continue
		}
		if depth == 1 && p.curAtLineStart() && (tok.IsWord("PROCEDURE") || tok.IsWord("LOCAL") || tok.IsWord("EVENT") || tok.Kind == TokRBrace) {
			p.diagMissing(tok.Start, "missing ']' to close attribute")
			return p.finishNode(KindAttribute, mark, name, p.missingNode(tok.Start, "]"))
		}
		tok = p.consume()
		if first && (tok.Kind == TokIdent || tok.Kind == TokQuotedIdent) {
			name = tok.IdentName()
			first = false
		} else {
			first = false
		}
	}
	return p.finishNode(KindAttribute, mark, name)
}

func (p *parser) parseProcDecl() *Node {
	mark := p.markNode()
	var children []*Node
	for p.peek().Kind == TokLBracket {
		if attr := p.parseAttribute(); attr != nil {
			children = append(children, attr)
		}
	}
	tok := p.peek()
	isLocal := false
	isEvent := false
	if tok.IsWord("LOCAL") {
		isLocal = true
		p.consume()
		tok = p.peek()
	}
	if tok.IsWord("EVENT") {
		isEvent = true
		p.consume()
	} else if tok.IsWord("PROCEDURE") {
		p.consume()
	} else {
		pos := len(p.raw)
		if tok.Kind != TokEOF {
			pos = tok.Start
		}
		p.diagMissing(pos, "expected PROCEDURE or EVENT")
		children = append(children, p.missingNode(pos, "PROCEDURE"))
		// Wrap whatever followed attributes as an error node with the attrs as children.
		return p.finishNode(KindError, mark, "", children...)
	}
	_ = isLocal

	name := ""
	rawName := ""
	if isEvent {
		start := -1
		end := -1
		for {
			tok = p.peek()
			if tok.Kind == TokEOF || tok.Kind == TokSemi || tok.Kind == TokLParen || tok.Kind == TokRBrace {
				break
			}
			if tok.Kind == TokIdent && (tok.IsWord("BEGIN") || tok.IsWord("VAR") || tok.IsWord("PROCEDURE") || tok.IsWord("LOCAL")) && p.pendingHasNewline() {
				break
			}
			ct := p.consume()
			if start < 0 {
				start = ct.Start
			}
			end = ct.End
		}
		if start >= 0 {
			rawName = strings.TrimSpace(p.raw[start:end])
			name = rawName
		} else {
			pos := len(p.raw)
			if tok.Kind != TokEOF {
				pos = tok.Start
			}
			p.diagMissing(pos, "expected event name")
			children = append(children, p.missingNode(pos, "name"))
		}
	} else {
		tok = p.peek()
		if tok.Kind == TokIdent || tok.Kind == TokQuotedIdent {
			nt := p.consume()
			rawName = nt.Text
			name = nt.IdentName()
			if p.peek().Kind == TokAt {
				p.consume()
				if p.peek().Kind == TokNumber {
					p.consume()
				} else {
					p.diagMissing(p.peek().Start, "expected numeric ID after '@'")
					children = append(children, p.missingNode(p.peek().Start, "number"))
				}
			}
		} else {
			pos := len(p.raw)
			if tok.Kind != TokEOF {
				pos = tok.Start
			}
			p.diagMissing(pos, "expected procedure name")
			children = append(children, p.missingNode(pos, "name"))
		}
	}
	if rawName == "" {
		name = ""
	}

	if p.peek().Kind == TokLParen {
		if pl := p.parseParamList(); pl != nil {
			children = append(children, pl)
		}
	} else {
		tok = p.peek()
		if tok.Kind == TokSemi || tok.Kind == TokColon || (tok.Kind == TokIdent && !p.pendingHasNewline()) {
			pos := tok.Start
			p.diagMissing(pos, "expected '(' after procedure name")
			children = append(children, p.missingNode(pos, "("))
		}
	}

	// Optional return specification: Result : Type; or : Type;
	for {
		tok = p.peek()
		if tok.Kind == TokEOF || tok.Kind == TokSemi || tok.Kind == TokRBrace {
			break
		}
		if tok.IsWord("VAR") || tok.IsWord("BEGIN") || tok.IsWord("PROCEDURE") || tok.IsWord("LOCAL") || tok.IsWord("EVENT") || tok.Kind == TokLBracket {
			if p.curAtLineStart() {
				break
			}
		}
		if p.pendingHasNewline() && (tok.IsWord("PROCEDURE") || tok.IsWord("LOCAL") || tok.IsWord("EVENT") || tok.IsWord("BEGIN") || tok.IsWord("VAR")) {
			break
		}
		p.consume()
	}
	tok = p.peek()
	if tok.Kind == TokSemi {
		p.consume()
	} else {
		pos := len(p.raw)
		if tok.Kind != TokEOF {
			pos = tok.Start
		}
		p.diagMissing(pos, "missing ';' after procedure header")
		children = append(children, p.missingNode(pos, ";"))
	}

	if p.peek().IsWord("VAR") {
		if vs := p.parseVarSection("VAR"); vs != nil {
			children = append(children, vs)
		}
	}

	tok = p.peek()
	if tok.IsWord("BEGIN") {
		if blk := p.parseBlock("", false); blk != nil {
			children = append(children, blk)
		}
	} else if tok.Kind != TokEOF && tok.Kind != TokRBrace {
		// Missing body: recover at next procedure/section anchor when possible.
		if tok.IsWord("PROCEDURE") || tok.IsWord("LOCAL") || tok.IsWord("EVENT") || tok.Kind == TokLBracket {
			p.diagMissing(tok.Start, "expected BEGIN for procedure body")
			children = append(children, p.missingNode(tok.Start, "BEGIN"))
		} else {
			p.diagMissing(tok.Start, "expected BEGIN for procedure body")
			children = append(children, p.missingNode(tok.Start, "BEGIN"))
		}
	}
	if p.peek().Kind == TokSemi {
		p.consume()
	}
	return p.finishNode(KindProcDecl, mark, name, children...)
}

func (p *parser) parseParamList() *Node {
	mark := p.markNode()
	p.consume() // '('
	var children []*Node
	for {
		tok := p.peek()
		if tok.Kind == TokEOF {
			p.diagMissing(len(p.raw), "missing ')' to close parameter list")
			children = append(children, p.missingNode(len(p.raw), ")"))
			break
		}
		if tok.Kind == TokRParen {
			p.consume()
			break
		}
		if tok.Kind == TokSemi {
			p.consume()
			continue
		}
		if tok.Kind == TokRBrace || (p.curAtLineStart() && (tok.IsWord("BEGIN") || tok.IsWord("PROCEDURE") || tok.IsWord("LOCAL") || tok.IsWord("EVENT") || tok.Kind == TokLBracket || p.isSectionHeaderStart(tok) || p.isObjectHeaderStart(tok))) {
			p.diagMissing(tok.Start, "missing ')' to close parameter list")
			children = append(children, p.missingNode(tok.Start, ")"))
			break
		}
		if param := p.parseParam(); param != nil {
			children = append(children, param)
		} else {
			cur := p.peek()
			p.addDiag(cur.Start, cur.End, "unexpected token in parameter list")
			p.consume()
		}
	}
	return p.finishNode(KindParamList, mark, "", children...)
}

func (p *parser) paramMissingSemi(tok Token) bool {
	// Look ahead past the param to see if a ';' or ')' exists before a line break.
	// If the current line contains ': type' followed by another line starting a
	// declaration, treat it as a missing ';' only when the previous param ended
	// on a line before the current one (the caller already checked newline).
	pos := tok.End
	nxt, ok := nextTokenFrom(p.raw, pos, p.mode, p.allowMultiline)
	if !ok {
		return false
	}
	if nxt.Kind == TokAt {
		nxt2, ok2 := nextTokenFrom(p.raw, nxt.End, p.mode, p.allowMultiline)
		if !ok2 || nxt2.Kind != TokNumber {
			return false
		}
		nxt, ok = nextTokenFrom(p.raw, nxt2.End, p.mode, p.allowMultiline)
		if !ok {
			return false
		}
	}
	if nxt.Kind != TokColon {
		return false
	}
	// Check whether the previous non-trivia token was ';' or '('.
	return true
}

func (p *parser) parseParam() *Node {
	tok := p.peek()
	if tok.Kind != TokIdent && tok.Kind != TokQuotedIdent && !tok.IsWord("VAR") {
		return nil
	}
	if tok.IsWord("VAR") {
		// Only treat VAR as modifier when followed by a parameter name.
		if nxt, ok := p.nextTokenAfter(tok.End); ok && (nxt.Kind == TokIdent || nxt.Kind == TokQuotedIdent) {
			// continue
		} else {
			return nil
		}
	}
	mark := p.markNode()
	var children []*Node
	if p.peek().IsWord("VAR") {
		p.consume()
	}
	tok = p.peek()
	name := ""
	if tok.Kind == TokIdent || tok.Kind == TokQuotedIdent {
		nt := p.consume()
		name = nt.IdentName()
	} else {
		pos := tok.Start
		p.diagMissing(pos, "expected parameter name")
		children = append(children, p.missingNode(pos, "name"))
	}
	if p.peek().Kind == TokAt {
		p.consume()
		if p.peek().Kind == TokNumber {
			p.consume()
		} else {
			p.diagMissing(p.peek().Start, "expected numeric ID after '@'")
			children = append(children, p.missingNode(p.peek().Start, "number"))
		}
	}
	cur := p.peek()
	if cur.Kind == TokColon {
		p.consume()
		depthParen, depthBracket := 0, 0
		for {
			t := p.peek()
			if t.Kind == TokEOF {
				p.diagMissing(len(p.raw), "missing ';' or ')' in parameter list")
				children = append(children, p.missingNode(len(p.raw), ";"))
				break
			}
			if depthParen == 0 && depthBracket == 0 {
				if t.Kind == TokSemi || t.Kind == TokRParen {
					break
				}
				if t.Kind == TokRBrace {
					break
				}
				if p.pendingHasNewline() && (t.Kind == TokIdent || t.Kind == TokQuotedIdent) && p.paramMissingSemi(t) {
					p.diagMissing(t.Start, "missing ';' between parameters")
					children = append(children, p.missingNode(t.Start, ";"))
					break
				}
			}
			t = p.consume()
			switch t.Kind {
			case TokLParen:
				depthParen++
			case TokRParen:
				if depthParen > 0 {
					depthParen--
				}
			case TokLBracket:
				depthBracket++
			case TokRBracket:
				if depthBracket > 0 {
					depthBracket--
				}
			}
		}
	}
	return p.finishNode(KindParam, mark, name, children...)
}

// ---------------------------------------------------------------------------
// Statements
// ---------------------------------------------------------------------------

func (p *parser) parseBlock(name string, docPunct bool) *Node {
	mark := p.markNode()
	p.consume() // BEGIN
	var children []*Node
	for {
		tok := p.peek()
		if tok.Kind == TokEOF {
			children = append(children, p.emitMissingBlockClose(mark, len(p.raw), "END", "missing 'END'"))
			break
		}
		if tok.Kind == TokRBrace {
			children = append(children, p.emitMissingBlockClose(mark, tok.Start, "END", "missing 'END'"))
			break
		}
		if tok.IsWord("END") {
			p.consume()
			break
		}
		if tok.Kind == TokSemi {
			m := p.markNode()
			p.consume()
			children = append(children, p.finishNode(KindEmptyStmt, m, ""))
			continue
		}
		if p.curAtLineStart() && (tok.IsWord("PROCEDURE") || tok.IsWord("LOCAL") || tok.IsWord("EVENT") || tok.Kind == TokLBracket || p.isSectionHeaderStart(tok) || p.isObjectHeaderStart(tok)) {
			children = append(children, p.emitMissingBlockClose(mark, tok.Start, "END", "missing 'END'"))
			break
		}
		stmt, consumedSemi := p.parseStatement()
		if stmt != nil {
			children = append(children, stmt)
		} else {
			// Unexpected token at statement position: consume one token to recover.
			cur := p.peek()
			if cur.Kind == TokEOF || cur.Kind == TokRBrace || cur.IsWord("END") {
				break
			}
			if cur.Start == mark.start && cur.Kind == TokRBrace {
				break
			}
			m := p.markNode()
			p.addDiag(cur.Start, cur.End, "unexpected token in block")
			p.consume()
			children = append(children, p.finishNode(KindError, m, "unexpected token"))
			continue
		}
		if !consumedSemi {
			nxt := p.peek()
			if nxt.Kind != TokEOF && nxt.Kind != TokRBrace && nxt.Kind != TokSemi && !nxt.IsWord("END") && !nxt.IsWord("ELSE") && !nxt.IsWord("UNTIL") && !nxt.IsWord("OF") {
				if p.curAtLineStart() && (nxt.IsWord("PROCEDURE") || nxt.IsWord("LOCAL") || nxt.IsWord("EVENT") || nxt.Kind == TokLBracket || p.isSectionHeaderStart(nxt) || p.isObjectHeaderStart(nxt)) {
					// Unclosed block recovery will handle this on the next iteration.
					continue
				}
				p.addDiag(nxt.Start, nxt.End, "missing ';' after statement")
				children = append(children, p.missingNode(nxt.Start, ";"))
			}
		}
	}
	if docPunct {
		if t := p.peek(); t.Kind == TokDot || t.Kind == TokSemi {
			p.consume()
		}
	}
	return p.finishNode(KindBlock, mark, name, children...)
}

func (p *parser) parseStatement() (*Node, bool) {
	tok := p.peek()
	if tok.Kind == TokEOF || tok.Kind == TokRBrace {
		return nil, false
	}
	if tok.Kind == TokSemi {
		// An empty statement is a valid body for IF/ELSE/WHILE/FOR/WITH.
		// Consume its ';' so the caller sees a consumed statement terminator.
		mark := p.markNode()
		p.consume()
		return p.finishNode(KindEmptyStmt, mark, ""), true
	}
	if tok.Kind == TokIdent && isExprStopWord(tok.Text) && !tok.IsWord("EXIT") && !tok.IsWord("ASSERTERROR") && !tok.IsWord("IF") && !tok.IsWord("CASE") && !tok.IsWord("REPEAT") && !tok.IsWord("WHILE") && !tok.IsWord("FOR") && !tok.IsWord("FOREACH") && !tok.IsWord("WITH") && !tok.IsWord("BEGIN") {
		return nil, false
	}
	var node *Node
	bodyConsumedSemi := false
	switch {
	case tok.IsWord("BEGIN"):
		node = p.parseBlock("", false)
	case tok.IsWord("IF"):
		node, bodyConsumedSemi = p.parseIfStmt()
	case tok.IsWord("CASE"):
		node = p.parseCaseStmt()
	case tok.IsWord("REPEAT"):
		node = p.parseRepeatStmt()
	case tok.IsWord("WHILE"):
		node, bodyConsumedSemi = p.parseWhileStmt()
	case tok.IsWord("FOR"):
		node, bodyConsumedSemi = p.parseForStmt()
	case tok.IsWord("FOREACH"):
		node, bodyConsumedSemi = p.parseForEachStmt()
	case tok.IsWord("WITH"):
		node, bodyConsumedSemi = p.parseWithStmt()
	case tok.IsWord("EXIT"):
		node = p.parseExitStmt()
	case tok.IsWord("ASSERTERROR"):
		node, bodyConsumedSemi = p.parseAssertErrorStmt()
	default:
		// parseExpr leaves delimiters to its caller. A stray delimiter
		// cannot start a statement: return control to block/loop recovery
		// instead of repeatedly allocating a zero-width expression.
		if isExprBoundaryToken(tok) && tok.Kind != TokSemi && !isAssignOp(tok.Kind) {
			return nil, false
		}
		node = p.parseSimpleStmt()
	}
	if bodyConsumedSemi {
		return node, true
	}
	consumedSemi := false
	if p.peek().Kind == TokSemi {
		p.consume()
		consumedSemi = true
	}
	return node, consumedSemi
}

func (p *parser) parseSimpleStmt() *Node {
	mark := p.markNode()
	left := p.parseExpr()
	tok := p.peek()
	if isAssignOp(tok.Kind) {
		op := p.consume()
		var children []*Node
		children = append(children, left)
		if canStartExpr(p.peek()) {
			right := p.parseExpr()
			children = append(children, right)
		} else {
			p.addDiag(op.Start, op.End, "expected expression after assignment operator")
			pos := len(p.raw)
			if n := p.peek(); n.Kind != TokEOF {
				pos = n.Start
			}
			children = append(children, p.missingNode(pos, "expression"))
		}
		return p.finishNode(KindAssignStmt, mark, "", children...)
	}
	return p.finishNode(KindCallStmt, mark, "", left)
}

func isAssignOp(k TokenKind) bool {
	return k == TokAssign || k == TokPlusAssign || k == TokMinusAssign || k == TokMulAssign || k == TokDivAssign
}

// parseClauseBody parses the single statement body after THEN, ELSE, or DO.
// In C/AL (as in Pascal), an empty statement requires no ';' immediately before
// END, ELSE, or UNTIL (for example `IF Codeunit.RUN() THEN` at the end of a
// BEGIN..END block, or `IF Cond THEN ELSE Fallback();`). Any other non-statement
// token (such as ')', '}', EOF, or a new PROCEDURE) still reports a missing
// statement diagnostic.
func (p *parser) parseClauseBody(afterKeyword string) (*Node, bool) {
	if body, semi := p.parseStatement(); body != nil {
		return body, semi
	}
	n := p.peek()
	if n.IsWord("END") || n.IsWord("ELSE") || n.IsWord("UNTIL") {
		pos := n.Start
		if len(p.toks) > 0 {
			pos = p.toks[len(p.toks)-1].End
		}
		return &Node{Kind: KindEmptyStmt, Start: pos, End: pos}, false
	}
	pos := len(p.raw)
	if n.Kind != TokEOF {
		pos = n.Start
	}
	p.diagMissing(pos, "expected statement after "+afterKeyword)
	return p.missingNode(pos, "statement"), false
}

func (p *parser) parseIfStmt() (*Node, bool) {
	mark := p.markNode()
	p.consume() // IF
	var children []*Node
	children = append(children, p.parseExpr())
	tok := p.peek()
	if tok.IsWord("THEN") {
		p.consume()
	} else {
		pos := len(p.raw)
		if tok.Kind != TokEOF {
			pos = tok.Start
		}
		p.diagMissing(pos, "expected 'THEN' in IF statement")
		children = append(children, p.missingNode(pos, "THEN"))
	}
	body, bodySemi := p.parseClauseBody("THEN")
	children = append(children, body)
	consumedSemi := bodySemi
	if !consumedSemi && p.peek().IsWord("ELSE") {
		p.consume()
		alt, altSemi := p.parseClauseBody("ELSE")
		children = append(children, alt)
		consumedSemi = altSemi
	}
	return p.finishNode(KindIfStmt, mark, "", children...), consumedSemi
}

func (p *parser) parseRepeatStmt() *Node {
	mark := p.markNode()
	p.consume() // REPEAT
	var children []*Node
	for {
		tok := p.peek()
		if tok.Kind == TokEOF || tok.Kind == TokRBrace {
			children = append(children, p.emitMissingBlockClose(mark, tok.Start, "UNTIL", "missing 'UNTIL' in REPEAT statement"))
			return p.finishNode(KindRepeatStmt, mark, "", children...)
		}
		if tok.IsWord("UNTIL") {
			p.consume()
			children = append(children, p.parseExpr())
			break
		}
		if tok.IsWord("END") {
			p.diagMissing(tok.Start, "missing 'UNTIL' in REPEAT statement")
			children = append(children, p.missingNode(tok.Start, "UNTIL"))
			break
		}
		if p.curAtLineStart() && (tok.IsWord("PROCEDURE") || tok.IsWord("LOCAL") || tok.IsWord("EVENT") || tok.Kind == TokLBracket || p.isSectionHeaderStart(tok) || p.isObjectHeaderStart(tok)) {
			children = append(children, p.emitMissingBlockClose(mark, tok.Start, "UNTIL", "missing 'UNTIL' in REPEAT statement"))
			break
		}
		if tok.Kind == TokSemi {
			m := p.markNode()
			p.consume()
			children = append(children, p.finishNode(KindEmptyStmt, m, ""))
			continue
		}
		stmt, consumedSemi := p.parseStatement()
		if stmt == nil {
			cur := p.peek()
			p.addDiag(cur.Start, cur.End, "unexpected token in REPEAT")
			p.consume()
			continue
		}
		children = append(children, stmt)
		if !consumedSemi {
			nxt := p.peek()
			if nxt.Kind != TokSemi && !nxt.IsWord("UNTIL") && !nxt.IsWord("END") && nxt.Kind != TokRBrace && nxt.Kind != TokEOF && !(p.curAtLineStart() && (nxt.IsWord("PROCEDURE") || nxt.IsWord("LOCAL") || nxt.IsWord("EVENT"))) {
				p.addDiag(nxt.Start, nxt.End, "missing ';' after statement")
				children = append(children, p.missingNode(nxt.Start, ";"))
			}
		} else if p.peek().Kind == TokSemi {
			// Let the next iteration consume extra ';' as an empty statement.
		}
	}
	return p.finishNode(KindRepeatStmt, mark, "", children...)
}

func (p *parser) parseWhileStmt() (*Node, bool) {
	mark := p.markNode()
	p.consume() // WHILE
	var children []*Node
	children = append(children, p.parseExpr())
	if p.peek().IsWord("DO") {
		p.consume()
	} else {
		pos := len(p.raw)
		if n := p.peek(); n.Kind != TokEOF {
			pos = n.Start
		}
		p.diagMissing(pos, "expected 'DO' in WHILE statement")
		children = append(children, p.missingNode(pos, "DO"))
	}
	body, bodySemi := p.parseClauseBody("DO")
	children = append(children, body)
	return p.finishNode(KindWhileStmt, mark, "", children...), bodySemi
}

// parseForLoopVar consumes the loop variable lvalue after FOR: an identifier
// or quoted identifier followed by a chain of `.Field` / `."Field"` members
// and `[idx, ...]` indexes. It stops before `:=`, TO, DOWNTO, DO and other
// statement delimiters.
func (p *parser) parseForLoopVar() {
	p.consume() // identifier / quoted identifier
	var scratch []*Node
	for {
		tok := p.peek()
		if tok.Kind == TokDot {
			dot := p.consume()
			next := p.peek()
			if (next.Kind == TokIdent || next.Kind == TokQuotedIdent) && !(next.Kind == TokIdent && isMemberStopWord(next.Text)) {
				p.consume()
				continue
			}
			if (next.Kind == TokIdent || next.Kind == TokQuotedIdent) && next.Start == dot.End {
				p.consume()
				continue
			}
			p.addDiag(dot.Start, dot.End, "expected member name after '.'")
			return
		}
		if tok.Kind == TokLBracket {
			p.parseIndexSuffix(&scratch)
			continue
		}
		return
	}
}

func (p *parser) parseForStmt() (*Node, bool) {
	mark := p.markNode()
	p.consume() // FOR
	var children []*Node
	tok := p.peek()
	if tok.Kind == TokIdent || tok.Kind == TokQuotedIdent {
		p.parseForLoopVar()
	} else {
		p.diagMissing(tok.Start, "expected loop variable after FOR")
		children = append(children, p.missingNode(tok.Start, "variable"))
	}
	if p.peek().Kind == TokAssign {
		p.consume()
	} else {
		n := p.peek()
		p.diagMissing(n.Start, "expected ':=' in FOR statement")
		children = append(children, p.missingNode(n.Start, ":="))
	}
	children = append(children, p.parseExpr())
	tok = p.peek()
	if tok.IsWord("TO") || tok.IsWord("DOWNTO") {
		p.consume()
	} else {
		p.diagMissing(tok.Start, "expected TO or DOWNTO in FOR statement")
		children = append(children, p.missingNode(tok.Start, "TO"))
	}
	children = append(children, p.parseExpr())
	if p.peek().IsWord("DO") {
		p.consume()
	} else {
		n := p.peek()
		p.diagMissing(n.Start, "expected DO in FOR statement")
		children = append(children, p.missingNode(n.Start, "DO"))
	}
	body, bodySemi := p.parseClauseBody("DO")
	children = append(children, body)
	return p.finishNode(KindForStmt, mark, "", children...), bodySemi
}

func (p *parser) parseForEachStmt() (*Node, bool) {
	mark := p.markNode()
	p.consume() // FOREACH
	var children []*Node
	tok := p.peek()
	if tok.Kind == TokIdent || tok.Kind == TokQuotedIdent {
		p.parseForLoopVar()
	} else {
		p.diagMissing(tok.Start, "expected loop variable after FOREACH")
		children = append(children, p.missingNode(tok.Start, "variable"))
	}
	if p.peek().IsWord("IN") {
		p.consume()
	} else {
		n := p.peek()
		p.diagMissing(n.Start, "expected 'IN' in FOREACH statement")
		children = append(children, p.missingNode(n.Start, "IN"))
	}
	children = append(children, p.parseExpr())
	if p.peek().IsWord("DO") {
		p.consume()
	} else {
		n := p.peek()
		p.diagMissing(n.Start, "expected 'DO' in FOREACH statement")
		children = append(children, p.missingNode(n.Start, "DO"))
	}
	body, bodySemi := p.parseClauseBody("DO")
	children = append(children, body)
	return p.finishNode(KindForStmt, mark, "", children...), bodySemi
}

func (p *parser) parseWithStmt() (*Node, bool) {
	mark := p.markNode()
	p.consume() // WITH
	var children []*Node
	children = append(children, p.parseExpr())
	if p.peek().IsWord("DO") {
		p.consume()
	} else {
		n := p.peek()
		pos := len(p.raw)
		if n.Kind != TokEOF {
			pos = n.Start
		}
		p.diagMissing(pos, "expected 'DO' in WITH statement")
		children = append(children, p.missingNode(pos, "DO"))
	}
	body, bodySemi := p.parseClauseBody("DO")
	children = append(children, body)
	return p.finishNode(KindWithStmt, mark, "", children...), bodySemi
}

func (p *parser) parseExitStmt() *Node {
	mark := p.markNode()
	p.consume() // EXIT
	var children []*Node
	if p.peek().Kind == TokLParen {
		open := p.consume()
		if p.peek().Kind == TokRParen {
			p.consume()
		} else {
			for {
				children = append(children, p.parseExpr())
				tok := p.peek()
				if tok.Kind == TokComma {
					p.consume()
					continue
				}
				if tok.Kind == TokRParen {
					p.consume()
					break
				}
				if tok.Kind == TokEOF || isExprBoundaryToken(tok) || (tok.Kind == TokIdent && isExprStopWord(tok.Text)) {
					p.addDiag(open.Start, open.End, "missing ')' to close EXIT arguments")
					children = append(children, p.missingNode(tok.Start, ")"))
					break
				}
				pos := tok.Start
				p.addDiag(pos, pos, "expected ',' or ')'")
				p.consume()
			}
		}
	}
	return p.finishNode(KindExitStmt, mark, "", children...)
}

func (p *parser) parseAssertErrorStmt() (*Node, bool) {
	mark := p.markNode()
	p.consume() // ASSERTERROR
	body, bodySemi := p.parseStatement()
	if body == nil {
		pos := len(p.raw)
		if n := p.peek(); n.Kind != TokEOF {
			pos = n.Start
		}
		p.diagMissing(pos, "expected statement after ASSERTERROR")
		body = p.missingNode(pos, "statement")
	}
	return p.finishNode(KindAssertErrorStmt, mark, "", body), bodySemi
}

func (p *parser) parseCaseStmt() *Node {
	mark := p.markNode()
	p.consume() // CASE
	var children []*Node
	children = append(children, p.parseExpr())
	tok := p.peek()
	if tok.IsWord("OF") {
		p.consume()
	} else {
		pos := len(p.raw)
		if tok.Kind != TokEOF {
			pos = tok.Start
		}
		p.diagMissing(pos, "expected 'OF' in CASE statement")
		children = append(children, p.missingNode(pos, "OF"))
	}
	for {
		tok = p.peek()
		if tok.Kind == TokEOF || tok.Kind == TokRBrace {
			children = append(children, p.emitMissingBlockClose(mark, tok.Start, "END", "missing 'END' in CASE statement"))
			break
		}
		if tok.IsWord("END") {
			p.consume()
			break
		}
		if p.curAtLineStart() && (tok.IsWord("PROCEDURE") || tok.IsWord("LOCAL") || tok.IsWord("EVENT") || tok.Kind == TokLBracket || p.isSectionHeaderStart(tok) || p.isObjectHeaderStart(tok)) {
			children = append(children, p.emitMissingBlockClose(mark, tok.Start, "END", "missing 'END' in CASE statement"))
			break
		}
		if tok.IsWord("ELSE") {
			p.consume()
			// The ELSE branch of a CASE statement may contain a sequence of
			// statements without BEGIN/END (e.g. several calls followed by
			// EXIT), so parse until the closing END of the CASE.
			for {
				n := p.peek()
				if n.Kind == TokEOF || n.Kind == TokRBrace || n.IsWord("END") || n.IsWord("ELSE") {
					break
				}
				if p.curAtLineStart() && (n.IsWord("PROCEDURE") || n.IsWord("LOCAL") || n.IsWord("EVENT") || n.Kind == TokLBracket || p.isSectionHeaderStart(n) || p.isObjectHeaderStart(n)) {
					break
				}
				if n.Kind == TokSemi {
					m := p.markNode()
					p.consume()
					children = append(children, p.finishNode(KindEmptyStmt, m, ""))
					continue
				}
				stmt, consumedSemi := p.parseStatement()
				if stmt == nil {
					cur := p.peek()
					if cur.Kind == TokEOF || cur.Kind == TokRBrace || cur.IsWord("END") {
						break
					}
					m := p.markNode()
					p.addDiag(cur.Start, cur.End, "unexpected token in block")
					p.consume()
					children = append(children, p.finishNode(KindError, m, "unexpected token"))
					continue
				}
				children = append(children, stmt)
				if !consumedSemi {
					nxt := p.peek()
					if nxt.Kind != TokEOF && nxt.Kind != TokRBrace && nxt.Kind != TokSemi && !nxt.IsWord("END") && !nxt.IsWord("ELSE") && !nxt.IsWord("UNTIL") && !nxt.IsWord("OF") {
						if p.curAtLineStart() && (nxt.IsWord("PROCEDURE") || nxt.IsWord("LOCAL") || nxt.IsWord("EVENT") || nxt.Kind == TokLBracket || p.isSectionHeaderStart(nxt) || p.isObjectHeaderStart(nxt)) {
							continue
						}
						p.addDiag(nxt.Start, nxt.End, "missing ';' after statement")
						children = append(children, p.missingNode(nxt.Start, ";"))
					}
				}
			}
			continue
		}
		if tok.Kind == TokSemi {
			p.consume()
			continue
		}
		// One or more comma-separated labels followed by ':'.
		labelStart := tok.Start
		for {
			children = append(children, p.parseExpr())
			n := p.peek()
			if n.Kind == TokComma {
				p.consume()
				continue
			}
			break
		}
		n := p.peek()
		if n.Kind == TokColon {
			p.consume()
		} else {
			p.diagMissing(n.Start, "expected ':' after CASE label")
			children = append(children, p.missingNode(n.Start, ":"))
			// Avoid runaway: if the token did not move, consume it.
			if p.peek().Start == tok.Start && p.peek().Kind == tok.Kind {
				p.consume()
				continue
			}
		}
		// Optional arm statement, mostly terminated by ';'.
		n = p.peek()
		if n.Kind == TokSemi {
			m := p.markNode()
			p.consume()
			children = append(children, p.finishNode(KindEmptyStmt, m, ""))
			continue
		}
		if n.IsWord("END") || n.IsWord("ELSE") || n.Kind == TokEOF || n.Kind == TokRBrace {
			_ = labelStart
			continue
		}
		stmt, consumedSemi := p.parseStatement()
		if stmt != nil {
			children = append(children, stmt)
		}
		if !consumedSemi {
			if n2 := p.peek(); n2.Kind == TokSemi {
				p.consume()
			} else if n2.Kind == TokEOF || n2.IsWord("END") || n2.IsWord("ELSE") || n2.Kind == TokRBrace {
				// ok
			} else if n2.Kind == TokIdent && (isCaseLabelCandidate(n2) || true) {
				// Missing ';' after arm statement before the next label.
				p.addDiag(n2.Start, n2.End, "missing ';' after CASE arm")
				children = append(children, p.missingNode(n2.Start, ";"))
			}
		}
	}
	return p.finishNode(KindCaseStmt, mark, "", children...)
}

func isCaseLabelCandidate(tok Token) bool {
	return tok.Kind != TokEOF
}

// ---------------------------------------------------------------------------
// Expressions
// ---------------------------------------------------------------------------

func (p *parser) parseExpr() *Node {
	mark := p.markNode()
	var children []*Node
	if !canStartExpr(p.peek()) {
		tok := p.peek()
		pos := len(p.raw)
		if tok.Kind != TokEOF {
			pos = tok.Start
		}
		p.diagMissing(pos, "expected expression")
		children = append(children, p.missingNode(pos, "expression"))
		if tok.Kind != TokEOF && !isExprBoundaryToken(tok) && !(tok.Kind == TokIdent && isExprStopWord(tok.Text)) {
			et := p.consume()
			children = append(children, p.errorNodeForLastToken(et))
		}
		return p.finishNode(KindExpr, mark, "", children...)
	}
	p.parseExprTerm(&children)
	for {
		tok := p.peek()
		if tok.Kind == TokEOF || isExprBoundaryToken(tok) {
			break
		}
		if tok.Kind == TokIdent {
			if isExprStopWord(tok.Text) {
				break
			}
			if isBinaryOpWord(tok.Text) {
				op := p.consume()
				if canStartExpr(p.peek()) {
					p.parseExprTerm(&children)
				} else {
					p.addDiag(op.Start, op.End, "expected expression after '"+op.Text+"'")
					pos := len(p.raw)
					if n := p.peek(); n.Kind != TokEOF {
						pos = n.Start
					}
					children = append(children, p.missingNode(pos, "expression"))
				}
				continue
			}
			break
		}
		if isBinaryOpKind(tok.Kind) {
			op := p.consume()
			if canStartExpr(p.peek()) {
				p.parseExprTerm(&children)
			} else {
				p.addDiag(op.Start, op.End, "expected expression after '"+op.Text+"'")
				pos := len(p.raw)
				if n := p.peek(); n.Kind != TokEOF {
					pos = n.Start
				}
				children = append(children, p.missingNode(pos, "expression"))
			}
			continue
		}
		break
	}
	return p.finishNode(KindExpr, mark, "", children...)
}

func (p *parser) parseExprTerm(children *[]*Node) {
	tok := p.peek()
	if tok.Kind == TokIdent && tok.IsWord("NOT") {
		p.consume()
		if canStartExpr(p.peek()) {
			p.parseExprTerm(children)
		} else {
			p.diagMissing(p.peek().Start, "expected expression after 'NOT'")
			*children = append(*children, p.missingNode(p.peek().Start, "expression"))
		}
		return
	}
	if tok.Kind == TokPlus || tok.Kind == TokMinus {
		op := p.consume()
		if canStartExpr(p.peek()) {
			p.parseExprTerm(children)
		} else {
			p.addDiag(op.Start, op.End, "expected expression after '"+op.Text+"'")
			*children = append(*children, p.missingNode(op.End, "expression"))
		}
		return
	}
	if !p.parsePrimary(children) {
		return
	}
	// Postfix chain: .member, (args), [index], ::member
	for {
		tok = p.peek()
		if tok.Kind == TokDot {
			dot := p.consume()
			next := p.peek()
			if (next.Kind == TokIdent || next.Kind == TokQuotedIdent) && !(next.Kind == TokIdent && isMemberStopWord(next.Text)) {
				p.consume()
				continue
			}
			// If the member touches the dot directly, accept even keyword-like names.
			if (next.Kind == TokIdent || next.Kind == TokQuotedIdent) && next.Start == dot.End {
				p.consume()
				continue
			}
			p.addDiag(dot.Start, dot.End, "expected member name after '.'")
			*children = append(*children, p.missingNode(dot.End, "member name"))
			return
		}
		if tok.Kind == TokLParen {
			p.parseCallArgs(children)
			continue
		}
		if tok.Kind == TokLBracket {
			p.parseIndexSuffix(children)
			continue
		}
		if tok.Kind == TokScope {
			p.consume()
			next := p.peek()
			if next.Kind == TokIdent || next.Kind == TokQuotedIdent {
				p.consume()
			} else {
				p.diagMissing(next.Start, "expected member name after '::'")
				*children = append(*children, p.missingNode(next.Start, "member name"))
				return
			}
			continue
		}
		break
	}
}

// parseIndexSuffix parses a postfix `[e1, e2, ...]` index expression. C/AL
// arrays may be multi-dimensional, so the index list is comma-separated like
// an array literal. The `missing ']'` diagnostic is only emitted when the
// closing bracket is genuinely absent; empty or malformed elements are
// diagnosed by parseExpr as `expected expression`.
func (p *parser) parseIndexSuffix(children *[]*Node) {
	open := p.consume() // '['
	for {
		*children = append(*children, p.parseExpr())
		cl := p.peek()
		if cl.Kind == TokComma {
			p.consume()
			continue
		}
		if cl.Kind == TokRBracket {
			p.consume()
			return
		}
		p.addDiag(open.Start, open.End, "missing ']' to close index expression")
		*children = append(*children, p.missingNode(cl.Start, "]"))
		return
	}
}

func (p *parser) parsePrimary(children *[]*Node) bool {
	tok := p.peek()
	switch tok.Kind {
	case TokIdent, TokQuotedIdent, TokString, TokNumber:
		t := p.consume()
		if t.Unclosed {
			*children = append(*children, p.errorNodeForLastToken(t))
		}
		return true
	case TokLParen:
		open := p.consume()
		if p.peek().Kind == TokRParen {
			p.consume()
			return true
		}
		*children = append(*children, p.parseExpr())
		cl := p.peek()
		if cl.Kind == TokRParen {
			p.consume()
		} else {
			p.addDiag(open.Start, open.End, "missing ')' to close parenthesized expression")
			*children = append(*children, p.missingNode(cl.Start, ")"))
		}
		return true
	case TokLBracket:
		open := p.consume()
		if p.peek().Kind == TokRBracket {
			p.consume()
			return true
		}
		for {
			*children = append(*children, p.parseExpr())
			n := p.peek()
			if n.Kind == TokComma {
				p.consume()
				continue
			}
			if n.Kind == TokRBracket {
				p.consume()
				return true
			}
			p.addDiag(open.Start, open.End, "missing ']' to close array literal")
			*children = append(*children, p.missingNode(n.Start, "]"))
			return true
		}
	default:
		pos := len(p.raw)
		if tok.Kind != TokEOF {
			pos = tok.Start
		}
		p.diagMissing(pos, "expected expression")
		*children = append(*children, p.missingNode(pos, "expression"))
		if tok.Kind != TokEOF && !isExprBoundaryToken(tok) && !(tok.Kind == TokIdent && isExprStopWord(tok.Text)) {
			et := p.consume()
			*children = append(*children, p.errorNodeForLastToken(et))
		}
		return false
	}
}

func (p *parser) parseCallArgs(children *[]*Node) {
	open := p.consume() // '('
	if p.peek().Kind == TokRParen {
		p.consume()
		return
	}
	for {
		tok := p.peek()
		if tok.Kind == TokRParen {
			p.consume()
			return
		}
		if tok.Kind == TokComma {
			// Keep the following argument inside the same call.
			p.diagMissing(tok.Start, "expected expression")
			*children = append(*children, p.missingNode(tok.Start, "expression"))
			p.consume()
			continue
		}
		if tok.Kind == TokEOF || isExprBoundaryToken(tok) || (tok.Kind == TokIdent && isExprStopWord(tok.Text)) {
			p.addDiag(open.Start, open.End, "missing ')' to close argument list")
			*children = append(*children, p.missingNode(tok.Start, ")"))
			return
		}
		*children = append(*children, p.parseExpr())
		n := p.peek()
		if n.Kind == TokComma {
			p.consume()
			continue
		}
		if n.Kind == TokRParen {
			p.consume()
			return
		}
		if n.Kind == TokEOF || isExprBoundaryToken(n) || (n.Kind == TokIdent && isExprStopWord(n.Text)) {
			p.addDiag(open.Start, open.End, "missing ')' to close argument list")
			*children = append(*children, p.missingNode(n.Start, ")"))
			return
		}
		p.addDiag(n.Start, n.End, "expected ',' or ')' in argument list")
		p.consume()
	}
}

func canStartExpr(tok Token) bool {
	switch tok.Kind {
	case TokIdent:
		return !isExprStopWord(tok.Text)
	case TokQuotedIdent, TokString, TokNumber, TokLParen, TokLBracket:
		return true
	case TokPlus, TokMinus:
		return true
	}
	return false
}

func isExprBoundaryToken(tok Token) bool {
	switch tok.Kind {
	case TokEOF, TokSemi, TokComma, TokRParen, TokRBracket, TokColon, TokRBrace,
		TokAssign, TokPlusAssign, TokMinusAssign, TokMulAssign, TokDivAssign,
		TokDot, TokScope:
		return true
	}
	return false
}

func isBinaryOpKind(k TokenKind) bool {
	switch k {
	case TokEQ, TokNE, TokLT, TokGT, TokLE, TokGE, TokRange, TokPlus, TokMinus, TokStar, TokSlash:
		return true
	}
	return false
}

func isBinaryOpWord(word string) bool {
	switch strings.ToUpper(word) {
	case "AND", "OR", "XOR", "IN", "DIV", "MOD":
		return true
	}
	return false
}

var exprStopWords = map[string]bool{
	"THEN": true, "ELSE": true, "DO": true, "OF": true, "TO": true,
	"DOWNTO": true, "UNTIL": true, "END": true, "BEGIN": true,
	"REPEAT": true, "WHILE": true, "FOR": true, "FOREACH": true, "WITH": true,
	"IF": true, "CASE": true, "EXIT": true, "ASSERTERROR": true, "PROCEDURE": true,
	"LOCAL": true, "EVENT": true, "RDLDATA": true,
	"WORDLAYOUT": true, "VAR": true,
}

func isExprStopWord(word string) bool {
	return exprStopWords[strings.ToUpper(word)]
}

var memberStopWords = map[string]bool{
	"END": true, "THEN": true, "ELSE": true, "DO": true, "OF": true,
	"TO": true, "DOWNTO": true, "UNTIL": true, "BEGIN": true,
	"PROCEDURE": true, "LOCAL": true, "EVENT": true, "OBJECT": true,
	"VAR": true, "REPEAT": true, "WHILE": true, "FOR": true, "FOREACH": true, "IF": true,
	"CASE": true, "EXIT": true, "ASSERTERROR": true, "WITH": true,
}

func isMemberStopWord(word string) bool {
	return memberStopWords[strings.ToUpper(word)]
}

func consumeLine(p *parser) {
	// Consume at least one token and continue while the next token is on the
	// same line and is not a structural delimiter.
	if p.peek().Kind != TokEOF {
		p.consume()
	}
	for {
		cur := p.peek()
		if cur.Kind == TokEOF || cur.Kind == TokRBrace || cur.Kind == TokLBrace || p.pendingHasNewline() {
			return
		}
		p.consume()
	}
}

// line/file offset helpers (kept local so the parser has no dependency on
// objectfile).
func lineStartOfRaw(s string, pos int) int {
	if pos <= 0 {
		return 0
	}
	if pos > len(s) {
		pos = len(s)
	}
	idx := strings.LastIndexByte(s[:pos], '\n')
	if idx == -1 {
		return 0
	}
	return idx + 1
}

func nextLineEndRaw(s string, pos int) int {
	if pos >= len(s) {
		return len(s)
	}
	idx := strings.IndexByte(s[pos:], '\n')
	if idx == -1 {
		return len(s)
	}
	return pos + idx + 1
}
