package rules

import (
	"regexp"
	"strings"
	"unicode/utf8"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/objectfile"
)

// formatTokenCache is a per-call memo of lexed token streams for FormatOnType.
// The on-type paths query the same body, line and fragment slices repeatedly;
// keeping one text-keyed cache per FormatOnType call avoids re-lexing them.
// Returned slices follow the same read-only contract as unitBodyCache: callers
// never mutate tokens or reorder the slice in place.
type formatTokenCache struct {
	tokens map[string][]cal.Token
}

func newFormatTokenCache() *formatTokenCache {
	return &formatTokenCache{tokens: make(map[string][]cal.Token, 16)}
}

func (c *formatTokenCache) lex(text string) []cal.Token {
	if c == nil {
		return cal.Lex(text)
	}
	if toks, ok := c.tokens[text]; ok {
		return toks
	}
	toks := cal.Lex(text)
	if c.tokens == nil {
		c.tokens = make(map[string][]cal.Token, 16)
	}
	c.tokens[text] = toks
	return toks
}

// procedureSeparatorPos returns the end of the END; line when the next
// declaration (including its attributes) starts on the very next line.
// Insert before the line break so edits to either neighbour stay disjoint.
func procedureSeparatorPos(raw string, prev, next *cal.ProcDecl) (int, bool) {
	if prev.BodyEnd <= 0 || prev.EndOffset != next.StartOffset || raw[prev.BodyEnd-1] != ';' {
		return 0, false
	}
	pos := lineTextEnd(raw, prev.BodyEnd)
	// A block comment may span the line break after END;.
	tail := strings.TrimSpace(raw[prev.BodyEnd:pos])
	return pos, tail == "" || strings.HasPrefix(tail, "//")
}

var pascalCaseBuiltinObjects = map[string]bool{
	"REC":         true,
	"XREC":        true,
	"CURRPAGE":    true,
	"CURRREPORT":  true,
	"CURRXMLPORT": true,
	"DATABASE":    true,
	"SYSTEM":      true,
	"DEBUGGER":    true,
	"NAVAPP":      true,
	"PRODUCTNAME": true,
	"SESSION":     true,
}

// keywordCaseOptions carries the editor-specific guards used by FormatOnType.
// The full-file formatter leaves both zero-value so both paths share the same
// lookup rules for dotted methods, builtins, declared names and keywords.
type keywordCaseOptions struct {
	colonTrigger     bool
	dotTrigger       bool
	zeroArgDotMethod bool
}

// keywordCasingReplacementForToken returns the uppercased identifier text when
// CAL033 must rewrite tokens[i], and false when the token is untouched.
func keywordCasingReplacementForToken(tokens []cal.Token, i int, scope *localScope, osym *objectSymbols, obj *objectfile.ObjectFile, ws *objectfile.WorkspaceIndex, opts keywordCaseOptions) (string, bool) {
	tok := tokens[i]
	if tok.Kind != cal.TokIdent {
		return "", false
	}
	prev := cal.PrevCode(tokens, i-1)
	next := cal.NextCode(tokens, i+1)

	if prev != -1 && tokens[prev].Kind == cal.TokScope {
		return "", false
	}
	if prev != -1 && tokens[prev].Kind == cal.TokDot {
		// DotNet/Automation/OCX members are case-sensitive: never touch them (task 1.2).
		recvIdx := cal.PrevCode(tokens, prev-1)
		if isInteropVarDecl(chainRootVar(tokens, recvIdx, scope)) {
			return "", false
		}
		// Uppercase built-in method calls only when the receiver type actually
		// owns that method; user procedures with builtin-like names (e.g. a
		// Codeunit's Count or a Table's Update) must stay untouched (bugs #3 task 1).
		if next != -1 && tokens[next].Kind == cal.TokLParen {
			if baseType, subtypeID, ok := directReceiverInfo(tokens, recvIdx, scope, osym); ok {
				customProc := false
				if schema := lookupObjectSchema(obj, ws, baseType, subtypeID); schema != nil && schema.HasProc(tok.Text) {
					customProc = true
				}
				if !customProc && cal.IsBuiltinMethodForType(baseType, tok.Text) {
					upper := strings.ToUpper(tok.Text)
					if tok.Text != upper {
						return upper, true
					}
				}
			}
			return "", false
		}
		if !opts.zeroArgDotMethod {
			return "", false
		}
		if opts.dotTrigger {
			return "", false
		}
		if next != -1 {
			switch tokens[next].Kind {
			case cal.TokDot, cal.TokAssign, cal.TokPlusAssign, cal.TokMinusAssign, cal.TokMulAssign, cal.TokDivAssign, cal.TokColon:
				return "", false
			}
		}
		if baseType, subtypeID, ok := directReceiverInfo(tokens, recvIdx, scope, osym); ok {
			if cal.IsZeroArgMethodForType(baseType, tok.Text) {
				if schema := lookupObjectSchema(obj, ws, baseType, subtypeID); schema != nil &&
					(schema.HasProc(tok.Text) || schema.HasField(tok.Text)) {
					return "", false
				}
				upper := strings.ToUpper(tok.Text)
				if tok.Text != upper {
					return upper, true
				}
			}
		}
		return "", false
	}

	upper := strings.ToUpper(tok.Text)
	if cal.IsStatementKeyword(tok.Text) {
		if tok.Text != upper {
			return upper, true
		}
		return "", false
	}
	// Task 1.5: the left side of ':='/'+='/'-='/'*='/'/=' is an assignment
	// target, never a builtin call reference; do not uppercase it.
	if next != -1 {
		switch tokens[next].Kind {
		case cal.TokAssign, cal.TokPlusAssign, cal.TokMinusAssign, cal.TokMulAssign, cal.TokDivAssign:
			return "", false
		}
	}
	if opts.colonTrigger {
		return "", false
	}
	// Task 1.5 (review fix 7): never uppercase declared variables/parameters/
	// Return Value, own-table fields, object procedures or DataItems
	// (e.g. field "Time"/UserID on the current Table must stay as declared).
	if scope.knownNameAt(tokens, i) {
		return "", false
	}
	if !pascalCaseBuiltinObjects[upper] && cal.IsGlobalBuiltin(tok.Text) {
		if (next != -1 && tokens[next].Kind == cal.TokLParen) || cal.IsZeroArgGlobalBuiltin(tok.Text) {
			if tok.Text != upper {
				return upper, true
			}
		}
	}
	return "", false
}

func applyKeywordCasing(body string, changedLines map[int]bool, scope *localScope, osym *objectSymbols, ws *objectfile.WorkspaceIndex) (string, bool) {
	return applyKeywordCasingForObject(body, changedLines, scope, osym, nil, ws)
}

func applyKeywordCasingForObject(body string, changedLines map[int]bool, scope *localScope, osym *objectSymbols, obj *objectfile.ObjectFile, ws *objectfile.WorkspaceIndex) (string, bool) {
	return applyKeywordCasingForObjectWithTokens(body, nil, changedLines, scope, osym, obj, ws)
}

func applyKeywordCasingForObjectWithTokens(body string, tokens []cal.Token, changedLines map[int]bool, scope *localScope, osym *objectSymbols, obj *objectfile.ObjectFile, ws *objectfile.WorkspaceIndex) (string, bool) {
	if tokens == nil {
		tokens = cal.Lex(body)
	}
	var edits []textEdit
	for i, tok := range tokens {
		if tok.Kind != cal.TokIdent {
			continue
		}
		if changedLines != nil && !changedLines[tok.Line] {
			continue
		}
		newText, ok := keywordCasingReplacementForToken(tokens, i, scope, osym, obj, ws, keywordCaseOptions{})
		if ok {
			edits = append(edits, textEdit{start: tok.Start, end: tok.End, newText: newText})
		}
	}
	if len(edits) == 0 {
		return body, false
	}
	return applyTextEdits(body, edits), true
}

// declKeywordReplacement returns the uppercase form of the declaration keyword
// at tokens[i], or false when the token is not in a keyword position.
func declKeywordReplacement(tokens []cal.Token, i int, skipColon bool) (string, bool) {
	tok := tokens[i]
	if tok.Kind != cal.TokIdent || isMemberAccess(tokens, i) {
		return "", false
	}
	// Only uppercase declaration keywords when they appear in keyword positions (not variable/proc names before '@').
	next := cal.NextCode(tokens, i+1)
	if next != -1 && tokens[next].Kind == cal.TokAt {
		return "", false
	}
	if skipColon && next != -1 && tokens[next].Kind == cal.TokColon {
		return "", false
	}
	if !cal.IsDeclKeyword(tok.Text) {
		return "", false
	}
	upper := strings.ToUpper(tok.Text)
	if tok.Text == upper {
		return "", false
	}
	return upper, true
}

func uppercaseDeclKeywordsFromTokens(src string, tokens []cal.Token) string {
	var edits []textEdit
	for i := range tokens {
		newText, ok := declKeywordReplacement(tokens, i, false)
		if !ok {
			continue
		}
		edits = append(edits, textEdit{start: tokens[i].Start, end: tokens[i].End, newText: newText})
	}
	return applyTextEdits(src, edits)
}

func uppercaseDeclKeywordsWithCache(src string, cache *formatTokenCache) string {
	return uppercaseDeclKeywordsFromTokens(src, cache.lex(src))
}

func uppercaseDeclKeywords(src string) string {
	return uppercaseDeclKeywordsWithCache(src, nil)
}

// uppercaseDeclKeywordsWithBodyCache reuses tokens from the shared pass cache
// when available (nil falls back to cal.Lex).
func uppercaseDeclKeywordsWithBodyCache(src string, cache *unitBodyCache) string {
	if cache == nil {
		return uppercaseDeclKeywords(src)
	}
	return uppercaseDeclKeywordsFromTokens(src, cache.tokensFor(src))
}

// duplicateSemicolonEdits returns edits that collapse duplicate semicolons
// (";;" / "; ;") outside comments. onlyLine > 0 restricts the collapse to that
// 1-based line (FormatOnType semicolon trigger); changedLines gates diff mode.
func duplicateSemicolonEdits(tokens []cal.Token, changedLines map[int]bool, onlyLine int) []textEdit {
	var edits []textEdit
	for i := 0; i < len(tokens); i++ {
		if tokens[i].Kind != cal.TokSemi {
			continue
		}
		if onlyLine > 0 && tokens[i].Line != onlyLine {
			continue
		}
		if changedLines != nil && !changedLines[tokens[i].Line] {
			continue
		}
		next := cal.NextCode(tokens, i+1)
		if next == -1 || tokens[next].Kind != cal.TokSemi {
			continue
		}
		if onlyLine > 0 && tokens[next].Line != onlyLine {
			continue
		}
		if changedLines != nil && !changedLines[tokens[next].Line] {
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
	return edits
}

type caseScanKind int

const (
	scanBlock caseScanKind = iota
	scanCase
)

type caseScanFrame struct {
	kind    caseScanKind
	seenOf  bool
	inElse  bool
	ifDepth int
}

// classifyCaseTokens identifies CASE arm label ':' tokens and CASE-owned ELSE
// tokens (distinguishing them from IF-owned ELSE tokens inside CASE arms).
func classifyCaseTokens(tokens []cal.Token) (caseColons map[int]bool, caseElses map[int]bool) {
	caseColons = make(map[int]bool)
	caseElses = make(map[int]bool)
	var stack []caseScanFrame
	pDepth, bDepth := 0, 0

	for i, tok := range tokens {
		if tok.IsTrivia() {
			continue
		}
		switch tok.Kind {
		case cal.TokLParen:
			pDepth++
			continue
		case cal.TokRParen:
			if pDepth > 0 {
				pDepth--
			}
			continue
		case cal.TokLBracket:
			bDepth++
			continue
		case cal.TokRBracket:
			if bDepth > 0 {
				bDepth--
			}
			continue
		}
		if pDepth != 0 || bDepth != 0 {
			continue
		}

		if !isMemberAccess(tokens, i) {
			switch {
			case tok.IsWord("CASE"):
				stack = append(stack, caseScanFrame{kind: scanCase})
				continue
			case tok.IsWord("OF"):
				if len(stack) > 0 && stack[len(stack)-1].kind == scanCase && !stack[len(stack)-1].seenOf {
					stack[len(stack)-1].seenOf = true
				}
				continue
			case tok.IsWord("BEGIN") || tok.IsWord("REPEAT"):
				stack = append(stack, caseScanFrame{kind: scanBlock})
				continue
			case tok.IsWord("UNTIL"):
				if len(stack) > 0 && stack[len(stack)-1].kind == scanBlock {
					stack = stack[:len(stack)-1]
				}
				continue
			case tok.IsWord("END"):
				if len(stack) > 0 {
					stack = stack[:len(stack)-1]
				}
				continue
			}
		}

		if len(stack) == 0 || stack[len(stack)-1].kind != scanCase || !stack[len(stack)-1].seenOf {
			continue
		}
		top := &stack[len(stack)-1]
		if !isMemberAccess(tokens, i) && tok.IsWord("IF") {
			if !top.inElse {
				top.ifDepth++
			}
			continue
		}
		if !isMemberAccess(tokens, i) && tok.IsWord("ELSE") {
			if top.inElse {
				continue
			}
			if top.ifDepth > 0 {
				top.ifDepth--
				continue
			}
			caseElses[i] = true
			top.inElse = true
			top.ifDepth = 0
			continue
		}
		if tok.Kind == cal.TokColon {
			if !top.inElse {
				caseColons[i] = true
				top.ifDepth = 0
			}
			continue
		}
		if tok.Kind == cal.TokSemi {
			top.ifDepth = 0
		}
	}
	return caseColons, caseElses
}

// firstNonWhitespaceAfter returns the byte offset of the first non-whitespace
// token after tokIdx on the same line (preserving any inline {...} comment
// attached to the following code token), or tokens[nextIdx].Start.
func firstNonWhitespaceAfter(tokens []cal.Token, tokIdx, nextIdx int) int {
	for k := tokIdx + 1; k < nextIdx; k++ {
		if tokens[k].Kind != cal.TokWhitespace {
			return tokens[k].Start
		}
	}
	return tokens[nextIdx].Start
}

func linesBothChanged(changedLines map[int]bool, lineA, lineB int) bool {
	if changedLines == nil {
		return true
	}
	return changedLines[lineA] && changedLines[lineB]
}

func findConditionCloser(tokens []cal.Token, start int, word string) int {
	pDepth := 0
	bDepth := 0
	for i := start; i < len(tokens); i++ {
		tok := tokens[i]
		if tok.IsTrivia() {
			continue
		}
		switch tok.Kind {
		case cal.TokLParen:
			pDepth++
		case cal.TokRParen:
			if pDepth > 0 {
				pDepth--
			}
		case cal.TokLBracket:
			bDepth++
		case cal.TokRBracket:
			if bDepth > 0 {
				bDepth--
			}
		case cal.TokSemi:
			if pDepth == 0 && bDepth == 0 {
				return -1
			}
		}
		if pDepth == 0 && bDepth == 0 && tok.IsWord(word) && !isMemberAccess(tokens, i) {
			return i
		}
	}
	return -1
}

func hasNewlineBetween(tokens []cal.Token, a, b int) bool {
	for i := a + 1; i < b; i++ {
		if tokens[i].Kind == cal.TokNewline {
			return true
		}
	}
	return false
}

func hasCommentBetween(tokens []cal.Token, a, b int) bool {
	for i := a + 1; i < b; i++ {
		if tokens[i].IsComment() {
			return true
		}
	}
	return false
}

func leadingSpacesOfOffset(s string, offset int) string {
	ls := lineStartPos(s, offset)
	i := ls
	for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	return s[ls:i]
}

// --- CAL032: Spacing ---

func applySpacing(body string, changedLines map[int]bool) (string, bool) {
	return applySpacingWithTokens(body, nil, changedLines)
}

func applySpacingWithTokens(body string, tokens []cal.Token, changedLines map[int]bool) (string, bool) {
	lines := splitLinesKeepEOL(body)
	var protected map[int]bool
	if strings.IndexByte(body, '{') != -1 {
		if tokens != nil {
			protected = blockCommentLineSetFromTokens(tokens)
		} else {
			protected = blockCommentLineSet(body)
		}
	}
	var lineOffsets []int
	if tokens != nil {
		lineOffsets = tokenLineOffsets(tokens, len(lines))
	}
	var out []string
	changed := false

	for idx, line := range lines {
		if protected[idx] {
			// Never re-space content inside {...} block comments (task 6.3).
			out = append(out, line)
			continue
		}
		if changedLines != nil && !changedLines[idx+1] {
			out = append(out, line)
			continue
		}
		text, le := splitLineEOL(line)
		var formatted string
		if tokens != nil {
			formatted = formatLineSpacingWithTokenRange(text, tokens[lineOffsets[idx+1]:lineOffsets[idx+2]])
		} else {
			formatted = formatLineSpacing(text)
		}
		if formatted != text {
			changed = true
		}
		out = append(out, formatted+le)
	}
	return strings.Join(out, ""), changed
}

// tokenLineOffsets returns cumulative token counts per 1-based source line so
// that tokens belonging to line n are tokens[starts[n]:starts[n+1]]. Tokens
// produced by cal.Lex are ordered by non-decreasing line number.
func tokenLineOffsets(tokens []cal.Token, lineCount int) []int {
	starts := make([]int, lineCount+2)
	for i := range tokens {
		ln := tokens[i].Line
		if ln >= 1 && ln <= lineCount {
			starts[ln+1]++
		}
	}
	for ln := 1; ln <= lineCount; ln++ {
		starts[ln+1] += starts[ln]
	}
	return starts
}

// formatLineSpacingWithTokenRange re-spaces one line using tokens already
// lexed from the whole body. Lines containing a multi-line token (a {...}
// block comment) fall back to lexing the isolated line so reconstruction never
// pulls text from adjacent lines.
func formatLineSpacingWithTokenRange(line string, lineTokens []cal.Token) string {
	leadEnd := 0
	for leadEnd < len(line) && (line[leadEnd] == ' ' || line[leadEnd] == '\t') {
		leadEnd++
	}
	lead := line[:leadEnd]
	rest := strings.TrimRight(line[leadEnd:], " \t")
	if rest == "" {
		return ""
	}
	var b strings.Builder
	b.WriteString(lead)
	var prev, prevPrev cal.Token
	count := 0
	for i := range lineTokens {
		t := lineTokens[i]
		if t.Kind == cal.TokWhitespace || t.Kind == cal.TokNewline {
			continue
		}
		if strings.IndexByte(t.Text, '\n') >= 0 {
			return formatLineSpacing(line)
		}
		if count > 0 {
			var pp *cal.Token
			if count >= 2 {
				pp = &prevPrev
			}
			if needsSpaceBetween(pp, prev, t) {
				b.WriteByte(' ')
			}
		}
		b.WriteString(t.Text)
		prevPrev = prev
		prev = t
		count++
	}
	if count == 0 {
		return ""
	}
	return b.String()
}

func formatLineSpacing(line string) string {
	// Keep leading indentation untouched (CAL030 owns indentation).
	leadEnd := 0
	for leadEnd < len(line) && (line[leadEnd] == ' ' || line[leadEnd] == '\t') {
		leadEnd++
	}
	lead := line[:leadEnd]
	rest := strings.TrimRight(line[leadEnd:], " \t")
	if rest == "" {
		return ""
	}

	tokens := cal.Lex(rest)
	// Strip pure whitespace tokens; keep comments and code tokens.
	var items []cal.Token
	for _, t := range tokens {
		if t.Kind == cal.TokWhitespace || t.Kind == cal.TokNewline {
			continue
		}
		items = append(items, t)
	}
	if len(items) == 0 {
		return ""
	}

	var b strings.Builder
	b.WriteString(lead)
	for i, tok := range items {
		if i > 0 {
			prev := items[i-1]
			var prevPrev *cal.Token
			if i >= 2 {
				prevPrev = &items[i-2]
			}
			if needsSpaceBetween(prevPrev, prev, tok) {
				b.WriteByte(' ')
			}
		}
		b.WriteString(tok.Text)
	}
	return b.String()
}

func needsSpaceBetween(prevPrev *cal.Token, prev, curr cal.Token) bool {
	// Task 5 (CAL032): for inline block comments {...}, do NOT insert a space
	// before closing brackets/delimiters (), ], ,, ; or after opening brackets (, [.
	if prev.Kind == cal.TokBlockComment {
		switch curr.Kind {
		case cal.TokComma, cal.TokSemi, cal.TokRParen, cal.TokRBracket:
			return false
		}
	}
	if curr.Kind == cal.TokBlockComment {
		switch prev.Kind {
		case cal.TokLParen, cal.TokLBracket:
			return false
		}
	}

	// Keep a space before/after comments in all other positions.
	if prev.IsComment() || curr.IsComment() {
		return true
	}

	// Never space before: , ; ) ] . .. ::
	switch curr.Kind {
	case cal.TokComma, cal.TokSemi, cal.TokRParen, cal.TokRBracket, cal.TokDot, cal.TokRange, cal.TokScope, cal.TokColon:
		return false
	}

	// Never space after: ( [ . .. ::
	switch prev.Kind {
	case cal.TokLParen, cal.TokLBracket, cal.TokDot, cal.TokRange, cal.TokScope:
		return false
	}

	// Unary + or -: no space between unary sign and its operand!
	if (prev.Kind == cal.TokMinus || prev.Kind == cal.TokPlus) && isUnarySign(prevPrev) {
		return false
	}

	// Before '(': no space for function calls or EXIT(...), space after keywords/operators.
	if curr.Kind == cal.TokLParen {
		if prev.Kind == cal.TokQuotedIdent || prev.Kind == cal.TokRBracket || prev.Kind == cal.TokRParen {
			return false
		}
		if prev.Kind == cal.TokIdent {
			if prev.IsWord("EXIT") || !cal.IsStatementKeyword(prev.Text) {
				return false
			}
			return true
		}
		if prev.Kind == cal.TokComma || isBinaryOpToken(prev.Kind) {
			return true
		}
		return false
	}

	// Before '[': no space for indexing Arr[1], space after IN / ARRAY / operators / keywords.
	if curr.Kind == cal.TokLBracket {
		if prev.Kind == cal.TokIdent && (prev.IsWord("IN") || prev.IsWord("ARRAY") || cal.IsStatementKeyword(prev.Text)) {
			return true
		}
		if isBinaryOpToken(prev.Kind) || prev.Kind == cal.TokComma {
			return true
		}
		return false
	}

	// Space after comma or colon (e.g. CASE label "1: DoOne();")
	if prev.Kind == cal.TokComma || prev.Kind == cal.TokColon {
		return true
	}

	// Space around binary operators (including :=, =, <>, +, -, *, /, etc.)
	if isBinaryOpToken(prev.Kind) || isBinaryOpToken(curr.Kind) {
		return true
	}

	// Space between adjacent words/numbers/strings/closing parens.
	return true
}

func isUnarySign(beforeSign *cal.Token) bool {
	if beforeSign == nil {
		return true
	}
	switch beforeSign.Kind {
	case cal.TokLParen, cal.TokLBracket, cal.TokComma, cal.TokRange, cal.TokColon,
		cal.TokAssign, cal.TokPlusAssign, cal.TokMinusAssign, cal.TokMulAssign, cal.TokDivAssign,
		cal.TokEQ, cal.TokNE, cal.TokLT, cal.TokLE, cal.TokGT, cal.TokGE,
		cal.TokPlus, cal.TokMinus, cal.TokStar, cal.TokSlash:
		return true
	case cal.TokIdent:
		return cal.IsStatementKeyword(beforeSign.Text) && !beforeSign.IsWord("TRUE") && !beforeSign.IsWord("FALSE")
	}
	return false
}

func isBinaryOpToken(k cal.TokenKind) bool {
	switch k {
	case cal.TokAssign, cal.TokPlusAssign, cal.TokMinusAssign, cal.TokMulAssign, cal.TokDivAssign,
		cal.TokEQ, cal.TokNE, cal.TokLT, cal.TokLE, cal.TokGT, cal.TokGE,
		cal.TokPlus, cal.TokMinus, cal.TokStar, cal.TokSlash:
		return true
	}
	return false
}

type indentFrameKind int

const (
	frameBegin indentFrameKind = iota
	frameRepeat
	frameCase
	frameSingleStmt
	frameMultilineCond
	frameParenCont
	frameBracketCont
	frameAssignCont
)

type indentFrame struct {
	kind             indentFrameKind
	indent           int
	bodyIndent       int
	openDepth        int
	fromMultilineIf  bool
	fromCaseArm      bool
	fromElseOpener   bool
	caseHasActiveArm bool
	caseInElse       bool
	afterIn          bool
	// afterInBase records the indent of the line that ended with IN so the
	// following '[' aligns at afterInBase + indentSize (matching formatInLists)
	// even when IN sits on a continuation line rather than on the IF/WHILE line.
	afterInBase int
	// fromChangedOpener marks a body frame opened by a changed line in partial
	// mode (or a multiline-condition frame whose opening line was changed), so
	// its untouched children can be lazily re-indented only when the new wrapper
	// actually left them under-indented.
	fromChangedOpener bool
	// reindentChildren is set lazily once an unchanged child of a changed opener
	// is found under-indented; it then re-indents untouched lines until the frame
	// is popped from the stack.
	reindentChildren bool
	// isRootBody marks the outermost BEGIN of a body starting with BEGIN. It only
	// closes on the body's last code line, so stray inner END lines cannot pull
	// the rest of the body left of BEGIN + indentSize.
	isRootBody bool
}

type markerIndentEntry struct {
	tag    string
	indent int
}

// pushMarkerIndent records the indentation of an opening "<< " code-marker
// line so the matching ">>" line can align with it.
func pushMarkerIndent(stack []markerIndentEntry, tag string, indent int) []markerIndentEntry {
	return append(stack, markerIndentEntry{tag: tag, indent: indent})
}

// popMarkerIndent closes the most recent matching ">>" marker and returns its
// recorded indent, falling back to fallback when no opening marker matches.
func popMarkerIndent(stack []markerIndentEntry, tag string, fallback int) ([]markerIndentEntry, int) {
	for k := len(stack) - 1; k >= 0; k-- {
		if stack[k].tag == tag {
			indent := stack[k].indent
			stack = append(stack[:k], stack[k+1:]...)
			return stack, indent
		}
	}
	return stack, fallback
}

// applyAnchoredIndentation implements Variant A indentation for large existing functions (ModePartial):
// untouched old lines stay verbatim while maintaining a full block-context stack (BEGIN/END, CASE/END,
// REPEAT/UNTIL, multiline conditions, single-statement openers, and paired << / >> code markers) so
// changed lines anchor accurately without leaking outer ELSE/THEN or misindented END lines.
func applyAnchoredIndentation(body string, baseIndent int, indentSize int, firstLineNoIndent bool, changedLines map[int]bool) (string, bool) {
	return indentCodeBody(body, baseIndent, indentSize, firstLineNoIndent, changedLines, defaultCodeMarkerRE)
}

func countLeadingSpaces(line string) int {
	n := 0
	for n < len(line) && line[n] == ' ' {
		n++
	}
	return n
}

func applyIndentation(body string, baseIndent int, indentSize int, firstLineNoIndent bool) (string, bool) {
	return indentCodeBody(body, baseIndent, indentSize, firstLineNoIndent, nil, defaultCodeMarkerRE)
}

// enclosingCaseUnderSingleStmts returns the index of the nearest enclosing frameCase
// if every frame above it is a frameSingleStmt (or it is on top), otherwise -1.
func enclosingCaseUnderSingleStmts(stack []indentFrame) int {
	for i := len(stack) - 1; i >= 0; i-- {
		if stack[i].kind == frameCase {
			return i
		}
		if stack[i].kind != frameSingleStmt {
			return -1
		}
	}
	return -1
}

// indentCodeBody formats indentation for either full mode (changedLines == nil)
// or partial Variant A mode (changedLines != nil, untouched lines stay verbatim
// while still driving the block & code-marker stacks).
func indentCodeBody(body string, baseIndent int, indentSize int, firstLineNoIndent bool, changedLines map[int]bool, markerRE *regexp.Regexp) (string, bool) {
	return indentCodeBodyWithTokens(body, nil, baseIndent, indentSize, firstLineNoIndent, changedLines, markerRE)
}

func indentCodeBodyWithTokens(body string, tokens []cal.Token, baseIndent int, indentSize int, firstLineNoIndent bool, changedLines map[int]bool, markerRE *regexp.Regexp) (string, bool) {
	if indentSize <= 0 {
		indentSize = 2
	}
	if markerRE == nil {
		markerRE = defaultCodeMarkerRE
	}

	lines := splitLinesKeepEOL(body)
	var protected map[int]bool
	if strings.IndexByte(body, '{') != -1 {
		if tokens != nil {
			protected = blockCommentLineSetFromTokens(tokens)
		} else {
			protected = blockCommentLineSet(body)
		}
	}
	// Code-bearing lines reuse the body token stream when provided (avoiding one
	// cal.Lex per line); the first and last code lines identify the body's root
	// BEGIN and final END. Only trivia is dropped, so structural classification
	// matches lexing each trimmed line in isolation.
	lineToks := make([][]cal.Token, len(lines))
	var lineOffsets []int
	if tokens != nil {
		lineOffsets = tokenLineOffsets(tokens, len(lines))
	}
	firstCodeLineIdx, lastCodeLineIdx := -1, -1
	for i, l := range lines {
		if protected[i] {
			continue
		}
		trimmed := strings.TrimSpace(l)
		if trimmed == "" {
			continue
		}
		if tokens != nil {
			lineToks[i] = nonTriviaTokensRange(tokens[lineOffsets[i+1]:lineOffsets[i+2]])
		} else {
			lineToks[i] = nonTriviaTokens(trimmed)
		}
		if len(lineToks[i]) > 0 {
			if firstCodeLineIdx < 0 {
				firstCodeLineIdx = i
			}
			lastCodeLineIdx = i
		}
	}
	// In partial/on-type mode, bodies starting on a trigger property line
	// (firstLineNoIndent) may sit inside legacy FIELDS/CONTROLS indentation that
	// anchors to the property name rather than BEGIN's column; in full mode,
	// enforce the BEGIN + indentSize floor for all bodies starting with BEGIN.
	hasOuterBegin := (!firstLineNoIndent || changedLines == nil) && firstCodeLineIdx >= 0 && lineToks[firstCodeLineIdx][0].IsWord("BEGIN")
	minBodyIndent := baseIndent + indentSize
	closedRootBody := false

	var out []string
	var stack []indentFrame
	var markerStack []markerIndentEntry
	topLevelAnchor := baseIndent
	changed := false

	currentIndent := func() int {
		if len(stack) == 0 {
			return topLevelAnchor
		}
		return stack[len(stack)-1].bodyIndent
	}

	// popSingleStmts pops all contiguous frameSingleStmt and frameAssignCont entries
	// from top of stack, returning the outermost popped opener's indent and whether any frame was popped.
	popSingleStmts := func() (int, bool) {
		outermost := 0
		popped := false
		for len(stack) > 0 && (stack[len(stack)-1].kind == frameSingleStmt || stack[len(stack)-1].kind == frameAssignCont) {
			outermost = stack[len(stack)-1].indent
			stack = stack[:len(stack)-1]
			popped = true
		}
		return outermost, popped
	}

	popAssignCont := func() {
		for len(stack) > 0 && stack[len(stack)-1].kind == frameAssignCont {
			stack = stack[:len(stack)-1]
		}
	}

	popOpenParens := func(closeCount int) {
		for closeCount > 0 && len(stack) > 0 && stack[len(stack)-1].kind == frameParenCont {
			top := &stack[len(stack)-1]
			if top.openDepth > closeCount {
				top.openDepth -= closeCount
				return
			}
			closeCount -= top.openDepth
			stack = stack[:len(stack)-1]
		}
	}

	popOpenBrackets := func(closeCount int) {
		for closeCount > 0 && len(stack) > 0 && stack[len(stack)-1].kind == frameBracketCont {
			top := &stack[len(stack)-1]
			if top.openDepth > closeCount {
				top.openDepth -= closeCount
				return
			}
			closeCount -= top.openDepth
			stack = stack[:len(stack)-1]
		}
	}

	isBodyFrameKind := func(k indentFrameKind) bool {
		switch k {
		case frameSingleStmt, frameBegin, frameRepeat, frameCase, frameBracketCont:
			return true
		}
		return false
	}

	// hasReindentWrapper reports whether any body frame on the stack is
	// currently re-indenting its untouched children.
	hasReindentWrapper := func() bool {
		for i := range stack {
			if stack[i].reindentChildren {
				return true
			}
		}
		return false
	}

	// nearestChangedOpener returns the index of the innermost body frame opened
	// by a changed line whose children have not yet been compared/re-indented.
	nearestChangedOpener := func() int {
		for i := len(stack) - 1; i >= 0; i-- {
			if stack[i].fromChangedOpener && isBodyFrameKind(stack[i].kind) && !stack[i].reindentChildren {
				return i
			}
		}
		return -1
	}

	// activateReindentWrapper activates the nearest changed opener and every
	// enclosing pending changed opener (e.g. two wrappers inserted in a row).
	activateReindentWrapper := func(idx int) {
		for i := 0; i <= idx; i++ {
			if stack[i].fromChangedOpener && isBodyFrameKind(stack[i].kind) {
				stack[i].reindentChildren = true
			}
		}
	}

	// resetChangedOpeners cancels pending lazy re-indentation when the first
	// untouched child is already at or beyond the expected indent.
	resetChangedOpeners := func(idx int) {
		for i := 0; i <= idx; i++ {
			if stack[i].fromChangedOpener && isBodyFrameKind(stack[i].kind) {
				stack[i].fromChangedOpener = false
			}
		}
	}

	// updateSiblingAnchor updates the Variant A sibling anchor of the current
	// enclosing block (only for BEGIN/REPEAT/top-level; never for CASE so CASE
	// labels always stay at CASE + indentSize).
	updateSiblingAnchor := func(ind int) {
		if len(stack) == 0 {
			topLevelAnchor = ind
			return
		}
		top := &stack[len(stack)-1]
		if top.kind == frameBegin || top.kind == frameRepeat {
			// Untouched legacy lines left of BEGIN + indentSize must not drag siblings out of the body.
			if hasOuterBegin && ind < minBodyIndent {
				ind = minBodyIndent
			}
			top.bodyIndent = ind
		}
	}

	for lineIdx, rawLine := range lines {
		if protected[lineIdx] {
			// Never re-indent content inside {...} block comments (task 6.3).
			// However, if a closing '}' on this line is followed by ';' (e.g. "  X := 1 {\n ... \n  };"),
			// that semicolon terminates the enclosing statement/assignment continuation.
			if braceIdx := strings.LastIndexByte(rawLine, '}'); braceIdx >= 0 {
				afterBrace := nonTriviaTokens(strings.TrimSpace(rawLine[braceIdx+1:]))
				if len(afterBrace) > 0 && afterBrace[len(afterBrace)-1].Kind == cal.TokSemi {
					popSingleStmts()
				}
			}
			out = append(out, rawLine)
			continue
		}

		isUnchanged := changedLines != nil && !changedLines[lineIdx+1]
		text, le := splitLineEOL(rawLine)
		trimmed := strings.TrimSpace(text)
		if trimmed == "" {
			if isUnchanged {
				out = append(out, rawLine)
				continue
			}
			if text != "" {
				changed = true
			}
			out = append(out, le)
			continue
		}

		actualIndent := countLeadingSpaces(text)
		if lineIdx == 0 && firstLineNoIndent {
			actualIndent = baseIndent
		}
		codeToks := lineToks[lineIdx]

		// Comment-only line: align paired << / >> code markers (task 2.3),
		// otherwise use currentIndent().
		if len(codeToks) == 0 {
			tag, isOpen, isMarker := parsePairedMarkerLine(trimmed, markerRE)
			if isUnchanged {
				reindentComment := hasReindentWrapper()
				if !reindentComment {
					if idx := nearestChangedOpener(); idx >= 0 {
						if actualIndent < currentIndent() {
							activateReindentWrapper(idx)
							reindentComment = true
						} else {
							resetChangedOpeners(idx)
						}
					}
				}
				if !reindentComment {
					if isMarker {
						if isOpen {
							markerStack = pushMarkerIndent(markerStack, tag, actualIndent)
						} else {
							markerStack, _ = popMarkerIndent(markerStack, tag, 0)
						}
					}
					out = append(out, rawLine)
					continue
				}
			}

			ind := currentIndent()
			if isMarker {
				if isOpen {
					markerStack = pushMarkerIndent(markerStack, tag, ind)
				} else {
					markerStack, ind = popMarkerIndent(markerStack, tag, ind)
				}
			}
			if hasOuterBegin && lineIdx > firstCodeLineIdx && (lineIdx < lastCodeLineIdx || len(stack) > 0) && ind < minBodyIndent {
				ind = minBodyIndent
			}
			var rebuilt string
			if lineIdx == 0 && firstLineNoIndent {
				rebuilt = trimmed
			} else {
				rebuilt = strings.Repeat(" ", ind) + trimmed
			}
			if rebuilt != text {
				changed = true
			}
			out = append(out, rebuilt+le)
			continue
		}

		first := codeToks[0]
		last := codeToks[len(codeToks)-1]
		changedOpener := changedLines != nil && !isUnchanged

		// Determine this line's indentation based on leading keyword/structure.
		lineIndent := currentIndent()
		closedBlockIndent := -1
		closedReindentWrapper := false
		enteredCaseElse := false

		// 1. Handle leading closing/continuation keywords BEFORE computing lineIndent.
		if first.IsWord("END") {
			popSingleStmts()
			if len(stack) > 0 && stack[len(stack)-1].isRootBody && lineIdx < lastCodeLineIdx {
				// A stray END before the body's last code line must not close the root BEGIN.
				lineIndent = minBodyIndent
			} else if len(stack) > 0 && (stack[len(stack)-1].kind == frameBegin || stack[len(stack)-1].kind == frameCase) {
				frame := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				lineIndent = frame.indent
				closedBlockIndent = frame.indent
				closedReindentWrapper = frame.reindentChildren
				if frame.isRootBody {
					closedRootBody = true
				}
			} else if len(stack) == 0 && hasOuterBegin && lineIdx < lastCodeLineIdx {
				lineIndent = minBodyIndent
			} else {
				lineIndent = baseIndent
			}
		} else if first.IsWord("UNTIL") {
			popSingleStmts()
			if len(stack) > 0 && stack[len(stack)-1].kind == frameRepeat {
				frame := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				lineIndent = frame.indent
				closedBlockIndent = frame.indent
				closedReindentWrapper = frame.reindentChildren
			}
		} else if first.IsWord("ELSE") {
			popAssignCont()
			// Task 5C: when the previous ELSE arm is complete, this ELSE closes
			// the enclosing IF; pop the contiguous ELSE-opener single-statement
			// frames so a second ELSE aligns with the outer IF, not the inner.
			for len(stack) > 0 && stack[len(stack)-1].kind == frameSingleStmt &&
				stack[len(stack)-1].fromElseOpener && !stack[len(stack)-1].fromCaseArm {
				stack = stack[:len(stack)-1]
			}
			// Pop pending single-statement IF arm if any; if top is a CASE arm
			// without ';' right before CASE's ELSE, pop it and align ELSE to CASE + indentSize (task 3.2).
			if len(stack) > 0 && stack[len(stack)-1].kind == frameSingleStmt && !stack[len(stack)-1].fromCaseArm {
				frame := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				lineIndent = frame.indent
				closedReindentWrapper = frame.reindentChildren
			} else if caseIdx := enclosingCaseUnderSingleStmts(stack); caseIdx >= 0 && !stack[caseIdx].caseInElse {
				stack = stack[:caseIdx+1]
				stack[caseIdx].caseHasActiveArm = false
				stack[caseIdx].caseInElse = true
				enteredCaseElse = true
				lineIndent = stack[caseIdx].indent + indentSize
			} else {
				lineIndent = currentIndent()
			}
		} else if first.Kind == cal.TokLBracket && len(stack) > 0 &&
			(stack[len(stack)-1].kind == frameMultilineCond || stack[len(stack)-1].kind == frameAssignCont) &&
			stack[len(stack)-1].afterIn {
			// Task 4.4: place '[' at the owning IN line's indent + indentSize (+2),
			// matching formatInLists even when IN is on a continuation line.
			stack[len(stack)-1].afterIn = false
			lineIndent = stack[len(stack)-1].afterInBase + indentSize
		} else if (first.IsWord("THEN") || first.IsWord("DO")) && len(stack) > 0 && stack[len(stack)-1].kind == frameMultilineCond {
			frame := stack[len(stack)-1]
			lineIndent = frame.indent
		} else if first.IsWord("BEGIN") {
			popAssignCont()
			if len(stack) > 0 && stack[len(stack)-1].kind == frameSingleStmt {
				frame := stack[len(stack)-1]
				if frame.fromMultilineIf {
					// BEGIN directly under multiline IF.
					stack = stack[:len(stack)-1]
					lineIndent = frame.indent
					closedReindentWrapper = frame.reindentChildren
				} else {
					// e.g. CASE label followed by BEGIN on next line, or standalone BEGIN
					lineIndent = frame.bodyIndent
				}
			} else if len(stack) == 0 {
				lineIndent = topLevelAnchor
			} else {
				lineIndent = currentIndent()
			}
		} else if isCaseLabelLine(codeToks) {
			popAssignCont()
			if caseIdx := enclosingCaseUnderSingleStmts(stack); caseIdx >= 0 && !stack[caseIdx].caseInElse {
				stack = stack[:caseIdx+1]
				lineIndent = stack[caseIdx].indent + indentSize
			}
		}

		// In partial mode, decide whether an untouched line must follow a newly
		// inserted wrapper (lazily, only if it is actually under-indented).
		reformatUnchanged := false
		if isUnchanged {
			if hasReindentWrapper() || closedReindentWrapper {
				reformatUnchanged = true
			} else if !first.IsWord("END") && !first.IsWord("UNTIL") && !first.IsWord("ELSE") {
				if idx := nearestChangedOpener(); idx >= 0 {
					if actualIndent < lineIndent {
						activateReindentWrapper(idx)
						reformatUnchanged = true
					} else {
						resetChangedOpeners(idx)
					}
				}
			}
		}

		// Emit line (verbatim if unchanged in partial mode; reformatted otherwise).
		if isUnchanged && !reformatUnchanged {
			out = append(out, rawLine)
			// In partial mode, drive subsequent frames from the untouched line's actual indent.
			lineIndent = actualIndent
			// Variant A: update sibling anchor for direct children of BEGIN/REPEAT/top-level.
			// For END/UNTIL use the closed block's opener indent so a misindented legacy END
			// does not drift following siblings.
			if closedBlockIndent >= 0 {
				updateSiblingAnchor(closedBlockIndent)
			} else if !first.IsWord("END") && !first.IsWord("UNTIL") && !first.IsWord("ELSE") {
				updateSiblingAnchor(actualIndent)
			}
		} else {
			isRootOpen := lineIdx == firstCodeLineIdx && first.IsWord("BEGIN")
			isRootClose := lineIdx == lastCodeLineIdx && first.IsWord("END") && closedRootBody
			if hasOuterBegin && !isRootOpen && !isRootClose && lineIndent < minBodyIndent {
				lineIndent = minBodyIndent
			}
			var rebuilt string
			if lineIdx == 0 && firstLineNoIndent {
				rebuilt = trimmed
			} else {
				rebuilt = strings.Repeat(" ", lineIndent) + trimmed
			}
			if rebuilt != text {
				changed = true
			}
			out = append(out, rebuilt+le)
		}

		if enteredCaseElse && len(stack) > 0 && stack[len(stack)-1].kind == frameCase {
			stack[len(stack)-1].bodyIndent = lineIndent + indentSize
		}

		// 2. Update stack state AFTER emitting this line.
		netParens, netBrackets := tokenDelimiterDelta(codeToks)

		// Update open bracket continuation frames (e.g. multiline IN [...] lists, task 4.4).
		if netBrackets < 0 {
			popOpenBrackets(-netBrackets)
		} else if netBrackets > 0 {
			// If this line also opens a multiline IF/WHILE condition (e.g. "IF Value IN [a,"),
			// push frameMultilineCond underneath so THEN/DO still aligns with IF/WHILE after ']'.
			if (first.IsWord("IF") || (first.IsWord("ELSE") && containsWord(codeToks, "IF"))) && !containsWord(codeToks, "THEN") {
				stack = append(stack, indentFrame{
					kind:              frameMultilineCond,
					indent:            lineIndent,
					bodyIndent:        lineIndent + 3,
					fromChangedOpener: changedOpener,
				})
			} else if first.IsWord("WHILE") && !containsWord(codeToks, "DO") {
				stack = append(stack, indentFrame{
					kind:              frameMultilineCond,
					indent:            lineIndent,
					bodyIndent:        lineIndent + 6,
					fromChangedOpener: changedOpener,
				})
			}
			bBody := lineIndent + indentSize
			if first.Kind == cal.TokLBracket {
				bBody = lineIndent + 1
			}
			stack = append(stack, indentFrame{
				kind:              frameBracketCont,
				indent:            lineIndent,
				bodyIndent:        bBody,
				openDepth:         netBrackets,
				fromChangedOpener: changedOpener,
			})
			continue
		}
		if len(stack) > 0 && stack[len(stack)-1].kind == frameBracketCont {
			continue
		}

		// Handle closing of multiline condition when THEN or DO appears on this line.
		inlineOpens, extraEnds, balancedBeginEnd := lineBlockBalance(codeToks)
		if len(stack) > 0 && stack[len(stack)-1].kind == frameMultilineCond {
			if containsWord(codeToks, "THEN") || containsWord(codeToks, "DO") {
				condFrame := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				condFromChanged := condFrame.fromChangedOpener
				if len(inlineOpens) > 0 {
					for _, k := range inlineOpens {
						stack = append(stack, indentFrame{
							kind:              k,
							indent:            condFrame.indent,
							bodyIndent:        condFrame.indent + indentSize,
							fromChangedOpener: condFromChanged,
						})
					}
				} else if last.IsWord("THEN") || last.IsWord("DO") {
					stack = append(stack, indentFrame{
						kind:              frameSingleStmt,
						indent:            condFrame.indent,
						bodyIndent:        condFrame.indent + indentSize,
						fromMultilineIf:   true,
						fromChangedOpener: condFromChanged,
					})
				} else if last.Kind == cal.TokSemi {
					outermost, popped := popSingleStmts()
					if isUnchanged && popped {
						updateSiblingAnchor(outermost)
					}
				}
				continue
			}
			// Still inside multiline condition; keep frameMultilineCond.
			if last.IsWord("IN") {
				stack[len(stack)-1].afterIn = true
				stack[len(stack)-1].afterInBase = lineIndent
			} else {
				stack[len(stack)-1].afterIn = false
			}
			continue
		}

		// Update open paren continuation frames (multiline function calls, task 4.2).
		if netParens < 0 {
			popOpenParens(-netParens)
		} else if netParens > 0 && !first.IsWord("IF") && !first.IsWord("WHILE") {
			stack = append(stack, indentFrame{
				kind:       frameParenCont,
				indent:     lineIndent,
				bodyIndent: lineIndent + indentSize,
				openDepth:  netParens,
			})
			continue
		}
		if len(stack) > 0 && stack[len(stack)-1].kind == frameParenCont {
			continue
		}

		// Pop any inline END tokens (not at index 0) that closed outer blocks on this line.
		for k := 0; k < extraEnds; k++ {
			popSingleStmts()
			if len(stack) > 0 && (stack[len(stack)-1].kind == frameBegin || stack[len(stack)-1].kind == frameCase) &&
				!(stack[len(stack)-1].isRootBody && lineIdx < lastCodeLineIdx) {
				stack = stack[:len(stack)-1]
			}
		}

		// Single-line balanced BEGIN ... END; on the same line (e.g. "BEGIN END;")
		if first.IsWord("BEGIN") && balancedBeginEnd && len(inlineOpens) == 0 && extraEnds == 0 {
			outermost, popped := popSingleStmts()
			if isUnchanged && popped {
				updateSiblingAnchor(outermost)
			}
			continue
		}

		// Leading END followed by ELSE / ELSE BEGIN on same line (e.g. "END ELSE BEGIN" or "END ELSE").
		if first.IsWord("END") {
			endBase := lineIndent
			if isUnchanged && closedBlockIndent >= 0 {
				endBase = closedBlockIndent
			}
			if containsWord(codeToks, "ELSE") {
				if len(inlineOpens) > 0 {
					for _, k := range inlineOpens {
						stack = append(stack, indentFrame{
							kind:              k,
							indent:            endBase,
							bodyIndent:        endBase + indentSize,
							fromChangedOpener: changedOpener,
						})
					}
				} else if last.IsWord("ELSE") {
					stack = append(stack, indentFrame{
						kind:              frameSingleStmt,
						indent:            endBase,
						bodyIndent:        endBase + indentSize,
						fromElseOpener:    true,
						fromChangedOpener: changedOpener,
					})
				} else if containsWord(codeToks, "IF") && !containsWord(codeToks, "THEN") {
					stack = append(stack, indentFrame{
						kind:              frameMultilineCond,
						indent:            endBase,
						bodyIndent:        endBase + 3,
						fromChangedOpener: changedOpener,
					})
				} else if last.IsWord("THEN") {
					stack = append(stack, indentFrame{
						kind:              frameSingleStmt,
						indent:            endBase,
						bodyIndent:        endBase + indentSize,
						fromChangedOpener: changedOpener,
					})
				}
			} else if len(inlineOpens) > 0 {
				for _, k := range inlineOpens {
					stack = append(stack, indentFrame{
						kind:              k,
						indent:            endBase,
						bodyIndent:        endBase + indentSize,
						fromChangedOpener: changedOpener,
					})
				}
			} else if last.Kind == cal.TokSemi {
				outermost, popped := popSingleStmts()
				if isUnchanged && popped {
					updateSiblingAnchor(outermost)
				}
			}
			continue
		}

		// Opening BEGIN / CASE ... OF (including "IF ... THEN BEGIN", "ASSERTERROR BEGIN stmt;", "1: CASE B OF", etc.)
		if len(inlineOpens) > 0 {
			for idx, k := range inlineOpens {
				frame := indentFrame{
					kind:              k,
					indent:            lineIndent,
					bodyIndent:        lineIndent + indentSize,
					fromChangedOpener: changedOpener,
				}
				if idx == 0 && k == frameBegin && len(stack) == 0 && lineIdx == firstCodeLineIdx && hasOuterBegin {
					frame.isRootBody = true
					frame.indent = baseIndent
					frame.bodyIndent = minBodyIndent
				}
				stack = append(stack, frame)
			}
			continue
		}

		// Opening REPEAT (unless closed by UNTIL on the same line)
		if (first.IsWord("REPEAT") || last.IsWord("REPEAT")) && !containsWord(codeToks, "UNTIL") {
			stack = append(stack, indentFrame{
				kind:              frameRepeat,
				indent:            lineIndent,
				bodyIndent:        lineIndent + indentSize,
				fromChangedOpener: changedOpener,
			})
			continue
		}

		// Multiline IF / WHILE condition started on this line (IF without THEN, or WHILE without DO).
		if (first.IsWord("IF") || (first.IsWord("ELSE") && containsWord(codeToks, "IF"))) && !containsWord(codeToks, "THEN") {
			stack = append(stack, indentFrame{
				kind:              frameMultilineCond,
				indent:            lineIndent,
				bodyIndent:        lineIndent + 3,
				afterIn:           last.IsWord("IN"),
				afterInBase:       lineIndent,
				fromChangedOpener: changedOpener,
			})
			continue
		}
		if first.IsWord("WHILE") && !containsWord(codeToks, "DO") {
			stack = append(stack, indentFrame{
				kind:              frameMultilineCond,
				indent:            lineIndent,
				bodyIndent:        lineIndent + 6,
				afterIn:           last.IsWord("IN"),
				afterInBase:       lineIndent,
				fromChangedOpener: changedOpener,
			})
			continue
		}

		// Single-statement openers: line ending with THEN, ELSE, DO, or CASE label ':'
		if enteredCaseElse && last.IsWord("ELSE") {
			// CASE's ELSE body indent is already tracked on the frameCase (bodyIndent = CASE + 4).
			continue
		}
		if last.IsWord("THEN") || last.IsWord("ELSE") || last.IsWord("DO") || last.IsWord("ASSERTERROR") {
			stack = append(stack, indentFrame{
				kind:              frameSingleStmt,
				indent:            lineIndent,
				bodyIndent:        lineIndent + indentSize,
				fromElseOpener:    last.IsWord("ELSE"),
				fromChangedOpener: changedOpener,
			})
			continue
		}
		if len(stack) > 0 && stack[len(stack)-1].kind == frameCase && !stack[len(stack)-1].caseInElse && isCaseLabelLine(codeToks) && last.Kind == cal.TokColon {
			stack = append(stack, indentFrame{
				kind:              frameSingleStmt,
				indent:            lineIndent,
				bodyIndent:        lineIndent + indentSize,
				fromCaseArm:       true,
				fromChangedOpener: changedOpener,
			})
			continue
		}

		// Multiline assignment continuation (task 4.3): assignment without trailing ';'.
		if last.Kind != cal.TokSemi && !first.IsWord("FOR") && hasTopLevelAssign(codeToks) {
			if len(stack) == 0 || stack[len(stack)-1].kind != frameAssignCont {
				stack = append(stack, indentFrame{
					kind:        frameAssignCont,
					indent:      lineIndent,
					bodyIndent:  lineIndent + indentSize,
					afterIn:     last.IsWord("IN"),
					afterInBase: lineIndent,
				})
			}
			continue
		}

		// Statement ended with ';' -> pop any pending single-statement / assignment-continuation frames.
		if last.Kind == cal.TokSemi {
			outermost, popped := popSingleStmts()
			if isUnchanged && popped {
				updateSiblingAnchor(outermost)
			}
		} else if len(stack) > 0 && stack[len(stack)-1].kind == frameAssignCont {
			if last.IsWord("IN") {
				stack[len(stack)-1].afterIn = true
				stack[len(stack)-1].afterInBase = lineIndent
			} else {
				stack[len(stack)-1].afterIn = false
			}
		}
	}

	return strings.Join(out, ""), changed
}

func nonTriviaTokens(line string) []cal.Token {
	return nonTriviaTokensRange(cal.Lex(line))
}

func nonTriviaTokensRange(tokens []cal.Token) []cal.Token {
	var res []cal.Token
	for _, t := range tokens {
		if !t.IsTrivia() {
			res = append(res, t)
		}
	}
	return res
}

func containsWord(toks []cal.Token, word string) bool {
	for i, t := range toks {
		if t.IsWord(word) && (i == 0 || (toks[i-1].Kind != cal.TokDot && toks[i-1].Kind != cal.TokScope)) {
			return true
		}
	}
	return false
}

// lineBlockBalance scans codeToks (skipping a leading END/UNTIL at index 0
// which was already handled before emitting the line) and reports unmatched
// BEGIN/CASE..OF openers, extra inline END closers, and whether at least one
// inline BEGIN..END pair closed on this line.
func lineBlockBalance(codeToks []cal.Token) (opens []indentFrameKind, extraEnds int, balancedBeginEnd bool) {
	hasOf := containsWord(codeToks, "OF")
	for i, t := range codeToks {
		if i == 0 && (t.IsWord("END") || t.IsWord("UNTIL")) {
			continue
		}
		if i > 0 && (codeToks[i-1].Kind == cal.TokDot || codeToks[i-1].Kind == cal.TokScope) {
			continue
		}
		switch {
		case t.IsWord("BEGIN"):
			opens = append(opens, frameBegin)
		case t.IsWord("CASE") && hasOf:
			opens = append(opens, frameCase)
		case t.IsWord("END"):
			if len(opens) > 0 {
				if opens[len(opens)-1] == frameBegin {
					balancedBeginEnd = true
				}
				opens = opens[:len(opens)-1]
			} else {
				extraEnds++
			}
		}
	}
	return opens, extraEnds, balancedBeginEnd
}

// isCaseLabelLine checks whether a line inside CASE ... OF is a case label (contains ':' at depth 0, not ':=' or '::').
func isCaseLabelLine(toks []cal.Token) bool {
	if len(toks) == 0 {
		return false
	}
	if toks[0].IsWord("BEGIN") || toks[0].IsWord("END") || toks[0].IsWord("ELSE") ||
		toks[0].IsWord("IF") || toks[0].IsWord("FOR") || toks[0].IsWord("WHILE") ||
		toks[0].IsWord("REPEAT") || toks[0].IsWord("CASE") || toks[0].IsWord("WITH") ||
		toks[0].IsWord("UNTIL") || toks[0].IsWord("EXIT") || toks[0].IsWord("ASSERTERROR") {
		return false
	}
	pDepth := 0
	bDepth := 0
	for _, t := range toks {
		switch t.Kind {
		case cal.TokLParen:
			pDepth++
		case cal.TokRParen:
			if pDepth > 0 {
				pDepth--
			}
		case cal.TokLBracket:
			bDepth++
		case cal.TokRBracket:
			if bDepth > 0 {
				bDepth--
			}
		case cal.TokColon:
			if pDepth == 0 && bDepth == 0 {
				return true
			}
		}
	}
	return false
}

func tokenDelimiterDelta(toks []cal.Token) (netParens int, netBrackets int) {
	for _, t := range toks {
		switch t.Kind {
		case cal.TokLParen:
			netParens++
		case cal.TokRParen:
			netParens--
		case cal.TokLBracket:
			netBrackets++
		case cal.TokRBracket:
			netBrackets--
		}
	}
	return netParens, netBrackets
}

func hasTopLevelAssign(toks []cal.Token) bool {
	pDepth, bDepth := 0, 0
	for _, t := range toks {
		switch t.Kind {
		case cal.TokLParen:
			pDepth++
		case cal.TokRParen:
			if pDepth > 0 {
				pDepth--
			}
		case cal.TokLBracket:
			bDepth++
		case cal.TokRBracket:
			if bDepth > 0 {
				bDepth--
			}
		case cal.TokAssign, cal.TokPlusAssign, cal.TokMinusAssign, cal.TokMulAssign, cal.TokDivAssign:
			if pDepth == 0 && bDepth == 0 {
				return true
			}
		}
	}
	return false
}

func splitLinesKeepEOL(s string) []string {
	if s == "" {
		return nil
	}
	lines := make([]string, 0, strings.Count(s, "\n")+1)
	start := 0
	for {
		i := strings.IndexByte(s[start:], '\n')
		if i < 0 {
			break
		}
		end := start + i + 1
		lines = append(lines, s[start:end])
		start = end
	}
	if start < len(s) {
		lines = append(lines, s[start:])
	}
	return lines
}

func splitLineEOL(line string) (text string, eol string) {
	if strings.HasSuffix(line, "\r\n") {
		return line[:len(line)-2], "\r\n"
	}
	if strings.HasSuffix(line, "\n") {
		return line[:len(line)-1], "\n"
	}
	return line, ""
}

func lineTextAt(s string, offset int) string {
	ls := lineStartPos(s, offset)
	le := lineEndPos(s, offset)
	text, _ := splitLineEOL(s[ls:le])
	return text
}

// codeOriginOffset returns the column of the primary "BEGIN + 2" origin for a
// code block: baseIndent (the column of the block's first BEGIN) plus indentSize
// (the indentation of the first statement level).
func codeOriginOffset(baseIndent, indentSize int) int {
	if indentSize <= 0 {
		indentSize = 2
	}
	return baseIndent + indentSize
}

// lineEffectiveMaxLen returns the full .txt-line length limit accounting for the
// codeOrigin shift. For line 0 under firstLineNoIndent (the line starts directly
// with "BEGIN") the shift is its own leading-space count.
func lineEffectiveMaxLen(line string, maxLen, codeOrigin int) int {
	if maxLen <= 0 {
		return 0
	}
	shift := codeOrigin
	if lead := countLeadingSpaces(line); lead < shift {
		shift = lead
	}
	return maxLen + shift
}

// codeBlockRuneLen returns the line length measured from the primary BEGIN + 2.
func codeBlockRuneLen(line string, codeOrigin int) int {
	n := utf8.RuneCountInString(line)
	shift := codeOrigin
	if lead := countLeadingSpaces(line); lead < shift {
		shift = lead
	}
	if n <= shift {
		return 0
	}
	return n - shift
}

// bodyHasLineLongerThan is a zero-allocation conservative pre-check for
// wrapLongLines/checkOverlongLines. It reports false only when no line in body
// can possibly exceed maxLen runes measured by codeBlockRuneLen: rune count is
// always <= byte length, and codeBlockRuneLen subtracts the line's leading-space
// shift clamped by codeOrigin. If false, the full slow path with splitLinesKeepEOL
// and blockCommentLineSet is unnecessary.
func bodyHasLineLongerThan(body string, maxLen int, codeOrigin int) bool {
	s := body
	for len(s) > 0 {
		line := s
		hasNL := false
		if i := strings.IndexByte(s, '\n'); i >= 0 {
			line = s[:i]
			s = s[i+1:]
			hasNL = true
		} else {
			s = ""
		}
		if hasNL && len(line) > 0 && line[len(line)-1] == '\r' {
			line = line[:len(line)-1]
		}
		lead := 0
		for lead < len(line) && line[lead] == ' ' {
			lead++
		}
		shift := codeOrigin
		if lead < shift {
			shift = lead
		}
		upper := len(line) - shift
		if upper > maxLen {
			return true
		}
	}
	return false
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
