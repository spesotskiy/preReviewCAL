package rules

import (
	"strings"
	"unicode/utf8"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/objectfile"
)

// formatInLists implements task 4.4:
// - If an "IN [...]" expression is already single-line and its line fits within
//   maxLen runes, leave it single-line.
// - If it is already multiline OR its line exceeds maxLen runes, normalize it to
//   one element per line with '[' shifted +indentSize from the owning line,
//   subsequent elements aligned under the first element (+indentSize+1), trailing
//   commas (no leading commas), ']' on the last element, and THEN/DO on its own
//   line directly under IF/WHILE.
func formatInLists(body string, eol string, maxLen int, baseIndent int, indentSize int, changedLines map[int]bool, deferSingleLineAssignment bool) (string, bool) {
	if strings.IndexByte(body, '[') == -1 {
		return body, false
	}
	if indentSize <= 0 {
		indentSize = 2
	}
	codeOrigin := codeOriginOffset(baseIndent, indentSize)
	tokens := cal.Lex(body)
	var edits []textEdit

	for i := 0; i < len(tokens); i++ {
		tok := tokens[i]
		if tok.IsTrivia() || isMemberAccess(tokens, i) || !tok.IsWord("IN") {
			continue
		}
		lbIdx := cal.NextCode(tokens, i+1)
		if lbIdx == -1 || tokens[lbIdx].Kind != cal.TokLBracket {
			continue
		}
		rbIdx := findMatchingBracket(tokens, lbIdx)
		if rbIdx <= lbIdx {
			continue
		}
		if !linesAllChanged(changedLines, tok.Line, tokens[rbIdx].Line) {
			continue
		}

		isMultiline := hasNewlineBetween(tokens, i, rbIdx)
		lineLen := codeBlockRuneLen(lineTextAt(body, tok.Start), codeOrigin)
		if !isMultiline && (maxLen <= 0 || lineLen <= maxLen) {
			continue
		}
		// When deferring, a SINGLE-LINE IN [...] on an overlong ASSIGNMENT line must
		// NOT be exploded here: wrapLongLines should first break the assignment after
		// ':=' (and its logical operators) so each condition stays whole. formatInLists
		// is re-run AFTER wrapLongLines to still normalize any IN [...] that is overlong
		// on its own wrapped line. Already-multiline lists and non-assignment (IF/WHILE)
		// lines are always handled now.
		if deferSingleLineAssignment && !isMultiline && lineLen > maxLen &&
			assignmentOpOnLineBefore(tokens, i) {
			continue
		}

		// Do not rewrite if a '//' line comment exists strictly inside '[...]'.
		hasInnerLineComment := false
		for k := lbIdx + 1; k < rbIdx; k++ {
			if tokens[k].Kind == cal.TokLineComment {
				hasInnerLineComment = true
				break
			}
		}
		if hasInnerLineComment {
			continue
		}

		elems := splitBracketElements(body, tokens, lbIdx, rbIdx)
		if len(elems) == 0 {
			continue
		}
		if len(elems) == 1 && !isMultiline {
			continue
		}

		baseIndent := leadingSpacesOfOffset(body, tok.Start)
		bracketIndent := baseIndent + strings.Repeat(" ", indentSize)
		itemIndent := bracketIndent + " "

		var b strings.Builder
		b.WriteString(eol)
		b.WriteString(bracketIndent)
		b.WriteByte('[')
		for idx, el := range elems {
			if idx > 0 {
				b.WriteString(eol)
				b.WriteString(itemIndent)
			}
			b.WriteString(el)
			if idx < len(elems)-1 {
				b.WriteByte(',')
			}
		}
		b.WriteByte(']')

		replacement := b.String()
		orig := body[tok.End:tokens[rbIdx].End]
		if replacement != orig {
			edits = append(edits, textEdit{
				start:   tok.End,
				end:     tokens[rbIdx].End,
				newText: replacement,
			})
		}

		// If THEN or DO follows ']' on the same line (directly or after closing ')'),
		// move it onto its own line under IF/WHILE.
		lastCond := rbIdx
		afterRB := cal.NextCode(tokens, rbIdx+1)
		for afterRB != -1 && tokens[afterRB].Kind == cal.TokRParen &&
			!hasNewlineBetween(tokens, lastCond, afterRB) && !hasCommentBetween(tokens, lastCond, afterRB) {
			lastCond = afterRB
			afterRB = cal.NextCode(tokens, afterRB+1)
		}
		if afterRB != -1 && (tokens[afterRB].IsWord("THEN") || tokens[afterRB].IsWord("DO")) &&
			!hasNewlineBetween(tokens, lastCond, afterRB) && !hasCommentBetween(tokens, lastCond, afterRB) {
			edits = append(edits, textEdit{
				start:   tokens[lastCond].End,
				end:     tokens[afterRB].Start,
				newText: eol + baseIndent,
			})
		}
	}

	if len(edits) == 0 {
		return body, false
	}
	return applyTextEdits(body, edits), true
}

// assignmentOpOnLineBefore reports whether a top-level assignment operator
// (':=', '+=', '-=', '*=', '/=') appears earlier on the SAME physical line as
// token index i, outside of any parentheses or brackets. It is used to detect an
// overlong single-line assignment so its IN [...] list can be deferred to after
// wrapLongLines instead of being exploded before the assignment wraps.
func assignmentOpOnLineBefore(tokens []cal.Token, i int) bool {
	if i < 0 || i >= len(tokens) {
		return false
	}
	line := tokens[i].Line
	start := i
	for start > 0 && tokens[start-1].Line == line {
		start--
	}
	pDepth, bDepth := 0, 0
	for k := start; k < i; k++ {
		switch tokens[k].Kind {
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

func findMatchingBracket(tokens []cal.Token, lbIdx int) int {
	depth := 0
	for i := lbIdx; i < len(tokens); i++ {
		switch tokens[i].Kind {
		case cal.TokLBracket:
			depth++
		case cal.TokRBracket:
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

// splitBracketElements extracts top-level comma-separated elements inside '[...]',
// normalizing whitespace inside each element and converting leading commas to trailing commas.
func splitBracketElements(body string, tokens []cal.Token, lbIdx, rbIdx int) []string {
	var elems []string
	pDepth, bDepth := 0, 0
	segStart := tokens[lbIdx].End

	flush := func(segEnd int) {
		raw := strings.TrimSpace(body[segStart:segEnd])
		if raw == "" {
			return
		}
		// Collapse multi-line whitespace inside a single element to single spaces,
		// then normalize spacing.
		collapsed := collapseElementWhitespace(raw)
		elems = append(elems, formatLineSpacing(collapsed))
	}

	for i := lbIdx + 1; i < rbIdx; i++ {
		switch tokens[i].Kind {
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
		case cal.TokComma:
			if pDepth == 0 && bDepth == 0 {
				flush(tokens[i].Start)
				segStart = tokens[i].End
			}
		}
	}
	flush(tokens[rbIdx].Start)
	return elems
}

func collapseElementWhitespace(raw string) string {
	toks := cal.Lex(raw)
	var b strings.Builder
	prevWS := false
	for _, t := range toks {
		if t.Kind == cal.TokWhitespace || t.Kind == cal.TokNewline {
			if !prevWS && b.Len() > 0 {
				b.WriteByte(' ')
				prevWS = true
			}
			continue
		}
		b.WriteString(t.Text)
		prevWS = false
	}
	return strings.TrimSpace(b.String())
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

// wrapLongLines implements tasks 4.1-4.3 (and bugs-3 task 2): wraps code lines whose
// length, measured from the primary BEGIN + 2 (baseIndent + indentSize), exceeds maxLen
// runes (function calls ending with '(' and arguments at +indentSize, assignments ':='
// with RHS at +indentSize, long IF/WHILE conditions, and continuation lines).
// Lines inside {...} block comments and untouched lines in partial mode are never touched.
func wrapLongLines(body string, eol string, maxLen int, baseIndent int, indentSize int, changedLines map[int]bool) (string, bool) {
	if maxLen <= 0 {
		return body, false
	}
	if indentSize <= 0 {
		indentSize = 2
	}
	codeOrigin := codeOriginOffset(baseIndent, indentSize)
	if !bodyHasLineLongerThan(body, maxLen, codeOrigin) {
		return body, false
	}

	lines := splitLinesKeepEOL(body)
	protected := blockCommentLineSet(body)
	var out []string
	changed := false

	for idx, rawLine := range lines {
		if protected[idx] || (changedLines != nil && !changedLines[idx+1]) {
			out = append(out, rawLine)
			continue
		}
		text, le := splitLineEOL(rawLine)
		if codeBlockRuneLen(text, codeOrigin) <= maxLen {
			out = append(out, rawLine)
			continue
		}
		lineEOL := le
		if lineEOL == "" {
			lineEOL = eol
		}
		wrapped, didWrap := wrapLineIteratively(text, indentSize, maxLen, codeOrigin, lineEOL)
		if !didWrap {
			out = append(out, rawLine)
			continue
		}
		changed = true
		out = append(out, wrapped+le)
	}

	if !changed {
		return body, false
	}
	return strings.Join(out, ""), true
}

// checkOverlongLines reports SeverityWarning diagnostics for any formatted code line
// still exceeding maxLen runes (measured from the primary BEGIN + 2) after wrapping
// (tasks 4.1 and bugs-3 task 2).
func checkOverlongLines(body string, maxLen int, baseIndent int, indentSize int, changedLines map[int]bool, obj *objectfile.ObjectFile, fileBaseOffset int) []Diagnostic {
	if maxLen <= 0 {
		return nil
	}
	codeOrigin := codeOriginOffset(baseIndent, indentSize)
	if !bodyHasLineLongerThan(body, maxLen, codeOrigin) {
		return nil
	}
	lines := splitLinesKeepEOL(body)
	protected := blockCommentLineSet(body)
	var diags []Diagnostic
	byteOff := 0
	for idx, rawLine := range lines {
		text, _ := splitLineEOL(rawLine)
		if !protected[idx] && (changedLines == nil || changedLines[idx+1]) {
			if n := codeBlockRuneLen(text, codeOrigin); n > maxLen {
				diags = append(diags, newDiag(config.RuleIndentation, SeverityWarning,
					obj.LineOfOffset(fileBaseOffset+byteOff), false,
					i18n.MsgCAL030LineExceedsLimit, maxLen, n))
			}
		}
		byteOff += len(rawLine)
	}
	return diags
}

// runOverlongLineCheck is the final read-only pass (bugs #3 task 6). It runs
// checkOverlongLines over the fully transformed file so the reported [CAL030]
// warning line numbers are exact 1-based positions in the output: obj here is
// parsed from the final `current` buffer, and each body's file offset is stable.
func runOverlongLineCheck(obj *objectfile.ObjectFile, cfg *config.Config, fscope *diffscope.FileScope) []Diagnostic {
	if !cfg.IsRuleEnabled(config.RuleIndentation) {
		return nil
	}
	maxLen := cfg.MaxLineLengthValue()
	if maxLen <= 0 {
		return nil
	}
	var diags []Diagnostic

	// Embedded triggers: body slice start computed identically to formatTrigger.
	for _, tr := range obj.Triggers {
		us := fscope.TriggerScope(tr)
		if us.Mode == diffscope.ModeSkip {
			continue
		}
		td := obj.ParseTrigger(tr)
		if td.BodyStart < 0 || td.BodyEnd <= td.BodyStart {
			continue
		}
		bodySliceStart := td.BodyStart
		if td.LocalVars != nil {
			if ls := lineStartPos(tr.Raw, td.BodyStart); ls >= td.LocalVars.EndOffset {
				bodySliceStart = ls
			}
		}
		body := tr.Raw[bodySliceStart:td.BodyEnd]
		var changedLines map[int]bool
		if us.Mode == diffscope.ModePartial {
			changedLines = us.ChangedBodyLines(body)
		}
		diags = append(diags, checkOverlongLines(body, maxLen, tr.BaseIndent, cfg.IndentSize(), changedLines, obj, tr.StartOffset+bodySliceStart)...)
	}

	// CODE procedures.
	if obj.Code != nil {
		cs := obj.CodeSection()
		for _, proc := range cs.Procedures {
			us := fscope.ProcScope(proc)
			if us.Mode == diffscope.ModeSkip {
				continue
			}
			if proc.BodyStart < 0 || proc.BodyEnd <= proc.BodyStart {
				continue
			}
			bodyLineStart := lineStartPos(obj.Code.Raw, proc.BodyStart)
			body := obj.Code.Raw[bodyLineStart:proc.BodyEnd]
			var changedLines map[int]bool
			if us.Mode == diffscope.ModePartial {
				changedLines = us.ChangedBodyLines(body)
			}
			diags = append(diags, checkOverlongLines(body, maxLen, 4, cfg.IndentSize(), changedLines, obj, obj.Code.StartOffset+bodyLineStart)...)
		}
	}

	return diags
}

func wrapLineIteratively(line string, indentSize int, maxLen int, codeOrigin int, eol string) (string, bool) {
	cur := []string{line}
	anyChanged := false

	for pass := 0; pass < 16; pass++ {
		passChanged := false
		var next []string
		for _, l := range cur {
			// Recompute the effective limit per line so continuation lines and a
			// first-line-without-indent ("OnValidate=BEGIN...") measure accurately
			// from the primary BEGIN + 2 origin.
			effMax := lineEffectiveMaxLen(l, maxLen, codeOrigin)
			if utf8.RuneCountInString(l) <= effMax {
				next = append(next, l)
				continue
			}
			parts, ok := wrapSingleLineOnce(l, indentSize, effMax)
			if !ok || len(parts) <= 1 {
				next = append(next, l)
				continue
			}
			next = append(next, parts...)
			passChanged = true
			anyChanged = true
		}
		cur = next
		if !passChanged {
			break
		}
	}

	if !anyChanged {
		return line, false
	}
	return strings.Join(cur, eol), true
}

// wrapSingleLineOnce performs one safe structural line wrap on a single line
// exceeding maxLen runes. Returns the split lines (without EOL) and true if wrapped.
func wrapSingleLineOnce(line string, indentSize int, maxLen int) ([]string, bool) {
	leadEnd := 0
	for leadEnd < len(line) && (line[leadEnd] == ' ' || line[leadEnd] == '\t') {
		leadEnd++
	}
	lead := line[:leadEnd]
	rest := strings.TrimRight(line[leadEnd:], " \t")
	if rest == "" {
		return nil, false
	}

	codePart, trailingComment := splitTrailingLineComment(rest)
	if codePart == "" {
		// Pure comment line: cannot wrap automatically.
		return nil, false
	}

	trailingLen := 0
	if trailingComment != "" {
		trailingLen = utf8.RuneCountInString(" " + trailingComment)
	}
	leadCodeLen := utf8.RuneCountInString(lead + codePart)

	// If the code portion itself already fits within maxLen and only a trailing
	// '//' comment pushes the line over maxLen, only allow wrapping when doing so
	// brings EVERY resulting line (comment included) within maxLen. Otherwise a
	// short statement glued to a huge comment (e.g. "DoWork(); // <140 chars>")
	// must be left intact instead of mangled into still-overlong pieces.
	onlyForComment := leadCodeLen <= maxLen
	if onlyForComment && trailingLen == 0 {
		return nil, false
	}

	contIndent := lead + strings.Repeat(" ", indentSize)
	origLen := utf8.RuneCountInString(line)

	attachTrailing := func(parts []string) ([]string, bool) {
		if len(parts) <= 1 {
			return nil, false
		}
		if trailingComment != "" {
			parts[len(parts)-1] = parts[len(parts)-1] + " " + trailingComment
		}
		// Require strict progress: first line must be shorter than the original line.
		if utf8.RuneCountInString(parts[0]) >= origLen {
			return nil, false
		}
		// When we only wrap to move a trailing comment off an otherwise-fitting code
		// line, reject any layout that still leaves an overlong line: keep it intact.
		if onlyForComment {
			for _, p := range parts {
				if utf8.RuneCountInString(p) > maxLen {
					return nil, false
				}
			}
		}
		return parts, true
	}

	// Strategy 1: long IF / WHILE condition line (break on AND / OR, move THEN/DO under IF/WHILE).
	if parts, ok := wrapConditionLine(lead, codePart, maxLen, trailingLen); ok {
		return attachTrailing(parts)
	}

	// Strategy 2: long assignment (':=', '+=', '-=', '*=', '/=').
	if parts, ok := wrapAssignmentLine(lead, contIndent, codePart, maxLen, trailingLen); ok {
		return attachTrailing(parts)
	}

	// Strategy 3: function call on this line -> break right after '(' and pack args at +2.
	if parts, ok := wrapFunctionCallLine(lead, contIndent, codePart, maxLen, trailingLen); ok {
		return attachTrailing(parts)
	}

	// Strategy 4: continuation line of an already-multiline call or expression -> break on ',' or binary ops at same lead.
	if parts, ok := wrapContinuationLine(lead, codePart, maxLen, trailingLen); ok {
		return attachTrailing(parts)
	}

	return nil, false
}

// splitTrailingLineComment splits a trailing '//...' comment from codeText (if any).
func splitTrailingLineComment(rest string) (codePart string, comment string) {
	toks := cal.Lex(rest)
	lastNonWS := -1
	for i := len(toks) - 1; i >= 0; i-- {
		if toks[i].Kind != cal.TokWhitespace && toks[i].Kind != cal.TokNewline {
			lastNonWS = i
			break
		}
	}
	if lastNonWS >= 0 && toks[lastNonWS].Kind == cal.TokLineComment {
		return strings.TrimRight(rest[:toks[lastNonWS].Start], " \t"), toks[lastNonWS].Text
	}
	return rest, ""
}

// wrapConditionLine wraps a long IF / WHILE condition line on AND/OR boundaries,
// moving THEN / THEN BEGIN / DO / DO BEGIN to its own line directly under IF/WHILE.
func wrapConditionLine(lead, codePart string, maxLen int, trailingLen int) ([]string, bool) {
	toks := cal.Lex(codePart)
	firstIdx := cal.NextCode(toks, 0)
	if firstIdx == -1 {
		return nil, false
	}
	first := toks[firstIdx]
	isIf := first.IsWord("IF")
	isWhile := first.IsWord("WHILE")
	if !isIf && !isWhile {
		return nil, false
	}

	closerWord := "THEN"
	condContIndent := lead + "   "
	if isWhile {
		closerWord = "DO"
		condContIndent = lead + "      "
	}

	// Find optional trailing THEN [BEGIN] or DO [BEGIN] on this line.
	closerIdx := findConditionCloser(toks, firstIdx+1, closerWord)
	condEnd := len(codePart)
	closerText := ""
	if closerIdx != -1 {
		condEnd = toks[closerIdx].Start
		closerText = strings.TrimSpace(codePart[toks[closerIdx].Start:])
	}
	condSlice := strings.TrimSpace(codePart[:condEnd])

	// Try breaking at top-level AND/OR (depth 0), then depth 1 if none at depth 0.
	// A trailing '//' comment is appended to the FINAL line of the wrapped result:
	// when THEN/DO stays on this line the comment lands on that closer line, so the
	// packed condition chunks need no reservation; otherwise the comment lands on the
	// last packed condition chunk and its length must be reserved here.
	condTrailing := trailingLen
	if closerText != "" {
		condTrailing = 0
	}
	for targetDepth := 0; targetDepth <= 1; targetDepth++ {
		chunks := splitAfterLogicalOps(condSlice, targetDepth)
		if len(chunks) <= 1 {
			continue
		}
		lines := packChunks(lead, condContIndent, chunks, " ", maxLen, condTrailing)
		if closerText != "" {
			lines = append(lines, lead+closerText)
		}
		if len(lines) > 1 {
			return lines, true
		}
	}

	// If no AND/OR break exists, handle the trailing THEN / DO (e.g.
	// IF SomeLongFunc(a, b, c) THEN BEGIN) so wrapSingleLineOnce never falls
	// through to wrapFunctionCallLine with THEN BEGIN glued onto the last line
	// (bugs-3 task 4).
	if closerText != "" {
		if utf8.RuneCountInString(lead+condSlice) <= maxLen {
			return []string{lead + condSlice, lead + closerText}, true
		}
		// The condition itself is overlong: wrap it after '(' (or at top-level
		// binary ops) and always keep THEN / DO on its own line under IF / WHILE.
		if parts, ok := wrapFunctionCallLine(lead, condContIndent, condSlice, maxLen, 0); ok && len(parts) > 1 {
			return append(parts, lead+closerText), true
		}
		if chunks := splitAfterBinaryOps(condSlice, 0); len(chunks) > 1 {
			if lines := packChunks(lead, condContIndent, chunks, " ", maxLen, 0); len(lines) > 1 {
				return append(lines, lead+closerText), true
			}
		}
		// Unbreakable condition (e.g. one long string literal): still detach
		// THEN / DO when that strictly shortens the first line.
		if utf8.RuneCountInString(lead+condSlice) < utf8.RuneCountInString(lead+codePart) {
			return []string{lead + condSlice, lead + closerText}, true
		}
	}
	return nil, false
}

// wrapAssignmentLine wraps a long assignment statement (task 4.3 & post-WITH calls).
func wrapAssignmentLine(lead, contIndent, codePart string, maxLen int, trailingLen int) ([]string, bool) {
	toks := cal.Lex(codePart)
	firstIdx := cal.NextCode(toks, 0)
	if firstIdx == -1 || toks[firstIdx].IsWord("FOR") {
		return nil, false
	}

	// Locate top-level assignment operator.
	assignIdx := -1
	pDepth, bDepth := 0, 0
	for i, t := range toks {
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
				assignIdx = i
			}
		}
		if assignIdx != -1 {
			break
		}
	}
	if assignIdx == -1 {
		return nil, false
	}

	lhs := strings.TrimSpace(codePart[:toks[assignIdx].End])
	rhs := strings.TrimSpace(codePart[toks[assignIdx].End:])
	if rhs == "" {
		return nil, false
	}

	// Case 1: RHS has top-level operators -> break after ':=' and pack RHS clauses
	// at contIndent (task 4.3). Prefer splitting on top-level LOGICAL operators
	// (AND/OR/XOR) so each boolean condition stays whole on a single line whenever
	// possible; only fall back to splitting on arithmetic +/- when no logical break
	// exists. The trailing '//' comment is reserved on the final packed chunk.
	chunks := splitAfterLogicalOps(rhs, 0)
	if len(chunks) <= 1 {
		chunks = splitAfterBinaryOps(rhs, 0)
	}
	if len(chunks) > 1 {
		packed := packChunks(contIndent, contIndent, chunks, " ", maxLen, trailingLen)
		res := make([]string, 0, 1+len(packed))
		res = append(res, lead+lhs)
		res = append(res, packed...)
		return res, true
	}

	// Case 2 (bugs-3 task 3): always break after the earliest top-level assignment
	// operator (':=', '+=', '-=', '*=', '/=') first; an overlong RHS is then wrapped
	// after '(' on the next wrapLineIteratively pass at contIndent + indentSize.

	// Case 3: break after ':=' when that strictly shortens the line.
	if utf8.RuneCountInString(lead+lhs) < utf8.RuneCountInString(lead+codePart) &&
		utf8.RuneCountInString(contIndent+rhs) < utf8.RuneCountInString(lead+codePart) {
		return []string{lead + lhs, contIndent + rhs}, true
	}
	return nil, false
}

// wrapFunctionCallLine breaks a function call right after its opening '(' and packs
// comma-separated arguments onto continuation lines at contIndent (task 4.2).
func wrapFunctionCallLine(lead, contIndent, codePart string, maxLen int, trailingLen int) ([]string, bool) {
	toks := cal.Lex(codePart)
	lpIdx := findOutermostCallLParen(toks)
	if lpIdx == -1 {
		return nil, false
	}
	afterLPIdx := cal.NextCode(toks, lpIdx+1)
	if afterLPIdx == -1 || toks[afterLPIdx].Kind == cal.TokRParen {
		return nil, false // empty () or already ends with '('
	}

	prefix := strings.TrimRight(codePart[:toks[lpIdx].End], " \t")
	argStart := toks[lpIdx].End
	// Skip leading whitespace right after '('.
	for argStart < len(codePart) && (codePart[argStart] == ' ' || codePart[argStart] == '\t') {
		argStart++
	}
	if argStart >= len(codePart) {
		return nil, false
	}

	chunks := splitCallArgsAfterLParen(codePart, toks, lpIdx)
	if len(chunks) == 0 {
		return nil, false
	}

	packed := packChunks(contIndent, contIndent, chunks, " ", maxLen, trailingLen)
	res := make([]string, 0, 1+len(packed))
	res = append(res, lead+prefix)
	res = append(res, packed...)
	return res, true
}

// findOutermostCallLParen locates the first depth-0 '(' belonging to a function/method
// call (or EXIT(...)) that has at least one argument token following it on the line.
func findOutermostCallLParen(toks []cal.Token) int {
	pDepth, bDepth := 0, 0
	for i, t := range toks {
		switch t.Kind {
		case cal.TokLParen:
			if pDepth == 0 && bDepth == 0 {
				prev := cal.PrevCode(toks, i-1)
				if isCallLParen(toks, prev) {
					next := cal.NextCode(toks, i+1)
					if next != -1 && toks[next].Kind != cal.TokRParen {
						return i
					}
				}
			}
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
		}
	}
	return -1
}

// splitCallArgsAfterLParen splits the text after '(' at lpIdx into top-level
// comma-separated argument chunks (keeping each trailing ',' on its chunk and
// keeping any closing ');' attached to the final chunk).
func splitCallArgsAfterLParen(codePart string, toks []cal.Token, lpIdx int) []string {
	var chunks []string
	pDepth, bDepth := 0, 0
	segStart := toks[lpIdx].End
	closedCall := false

	for i := lpIdx + 1; i < len(toks); i++ {
		if closedCall {
			break
		}
		switch toks[i].Kind {
		case cal.TokLParen:
			pDepth++
		case cal.TokRParen:
			if pDepth == 0 {
				closedCall = true
				continue
			}
			pDepth--
		case cal.TokLBracket:
			bDepth++
		case cal.TokRBracket:
			if bDepth > 0 {
				bDepth--
			}
		case cal.TokComma:
			if pDepth == 0 && bDepth == 0 {
				chunk := strings.TrimSpace(codePart[segStart:toks[i].End])
				if chunk != "" {
					chunks = append(chunks, chunk)
				}
				segStart = toks[i].End
			}
		}
	}
	tail := strings.TrimSpace(codePart[segStart:])
	if tail != "" {
		chunks = append(chunks, tail)
	}
	return chunks
}

// wrapContinuationLine wraps an overlong continuation line (e.g. packed arguments
// of an already-multiline call or multiline expression) at top-level ',' or binary ops.
func wrapContinuationLine(lead, codePart string, maxLen int, trailingLen int) ([]string, bool) {
	// 1. Try splitting on top-level commas (before any unmatched closing ')').
	if chunks := splitTopLevelCommas(codePart); len(chunks) > 1 {
		packed := packChunks(lead, lead, chunks, " ", maxLen, trailingLen)
		if len(packed) > 1 {
			return packed, true
		}
	}
	// 2. Try splitting after top-level binary operators (AND/OR/XOR/+/-).
	if chunks := splitAfterBinaryOps(codePart, 0); len(chunks) > 1 {
		packed := packChunks(lead, lead, chunks, " ", maxLen, trailingLen)
		if len(packed) > 1 {
			return packed, true
		}
	}
	return nil, false
}

func splitTopLevelCommas(s string) []string {
	toks := cal.Lex(s)
	var chunks []string
	pDepth, bDepth := 0, 0
	segStart := 0
	for _, t := range toks {
		switch t.Kind {
		case cal.TokLParen:
			pDepth++
		case cal.TokRParen:
			if pDepth == 0 {
				// Reached closing paren of outer call: stop splitting commas after this.
				tail := strings.TrimSpace(s[segStart:])
				if tail != "" {
					chunks = append(chunks, tail)
				}
				return chunks
			}
			pDepth--
		case cal.TokLBracket:
			bDepth++
		case cal.TokRBracket:
			if bDepth > 0 {
				bDepth--
			}
		case cal.TokComma:
			if pDepth == 0 && bDepth == 0 {
				chunk := strings.TrimSpace(s[segStart:t.End])
				if chunk != "" {
					chunks = append(chunks, chunk)
				}
				segStart = t.End
			}
		}
	}
	tail := strings.TrimSpace(s[segStart:])
	if tail != "" {
		chunks = append(chunks, tail)
	}
	return chunks
}

func splitAfterLogicalOps(s string, targetDepth int) []string {
	toks := cal.Lex(s)
	var chunks []string
	pDepth, bDepth := 0, 0
	segStart := 0
	for i, t := range toks {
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
		case cal.TokIdent:
			if pDepth == targetDepth && bDepth == 0 && !isMemberAccess(toks, i) &&
				(t.IsWord("AND") || t.IsWord("OR") || t.IsWord("XOR")) {
				chunk := strings.TrimSpace(s[segStart:t.End])
				if chunk != "" {
					chunks = append(chunks, chunk)
				}
				segStart = t.End
			}
		}
	}
	tail := strings.TrimSpace(s[segStart:])
	if tail != "" {
		chunks = append(chunks, tail)
	}
	return chunks
}

func splitAfterBinaryOps(s string, targetDepth int) []string {
	toks := cal.Lex(s)
	var chunks []string
	pDepth, bDepth := 0, 0
	segStart := 0
	for i, t := range toks {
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
		case cal.TokIdent:
			if pDepth == targetDepth && bDepth == 0 && !isMemberAccess(toks, i) &&
				(t.IsWord("AND") || t.IsWord("OR") || t.IsWord("XOR")) {
				chunk := strings.TrimSpace(s[segStart:t.End])
				if chunk != "" {
					chunks = append(chunks, chunk)
				}
				segStart = t.End
			}
		case cal.TokPlus, cal.TokMinus:
			if pDepth == targetDepth && bDepth == 0 {
				prev := cal.PrevCode(toks, i-1)
				var prevTok *cal.Token
				if prev != -1 {
					prevTok = &toks[prev]
				}
				if !isUnarySign(prevTok) {
					chunk := strings.TrimSpace(s[segStart:t.End])
					if chunk != "" {
						chunks = append(chunks, chunk)
					}
					segStart = t.End
				}
			}
		}
	}
	tail := strings.TrimSpace(s[segStart:])
	if tail != "" {
		chunks = append(chunks, tail)
	}
	return chunks
}

// packChunks greedily packs chunks onto lines not exceeding maxLen runes.
//
// trailingLen is the rune length that a trailing '//' comment (already split off
// from the code) will add to the FINAL produced line (e.g. utf8.RuneCountInString(" "+comment)).
// When the last chunk is considered for the current line, trailingLen is reserved so the
// final chunk + comment still fits within maxLen; this prevents wrapping a line only for
// attachTrailing to push it back over the limit afterwards. Pass 0 when there is no trailing
// comment.
func packChunks(firstIndent, contIndent string, chunks []string, sep string, maxLen int, trailingLen int) []string {
	var lines []string
	sepRunes := utf8.RuneCountInString(sep)

	curIndent := firstIndent
	cur := ""
	curLen := 0

	for idx, ch := range chunks {
		chLen := utf8.RuneCountInString(ch)
		reserve := 0
		if idx == len(chunks)-1 {
			reserve = trailingLen
		}
		if cur == "" {
			cur = curIndent + ch
			curLen = utf8.RuneCountInString(curIndent) + chLen
			continue
		}
		if curLen+sepRunes+chLen+reserve <= maxLen {
			cur += sep + ch
			curLen += sepRunes + chLen
		} else {
			lines = append(lines, cur)
			curIndent = contIndent
			cur = curIndent + ch
			curLen = utf8.RuneCountInString(curIndent) + chLen
		}
	}
	if cur != "" {
		lines = append(lines, cur)
	}
	return lines
}
