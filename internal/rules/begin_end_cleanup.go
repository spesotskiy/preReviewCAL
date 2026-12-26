package rules

import (
	"strings"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/config"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/objectfile"
)

// Task 5C (bugs #3, item 12): remove unnecessary BEGIN ... END; wrappers that
// contain exactly ONE statement (simple or compound) inside CASE arms, CASE
// ELSE, IF THEN / ELSE, and FOR/WHILE/WITH DO bodies.
//
//	WorkMode::"Load Cust 2GIS": BEGIN LoadFromLine := 2; END;
//	->
//	WorkMode::"Load Cust 2GIS": LoadFromLine := 2;
//
// The outermost procedure/trigger body BEGIN ... END. and standalone blocks are
// never touched. C/AL syntax safety guards (dangling ELSE, `IF ... THEN;`,
// boundary semicolons) keep the result valid. Runs iteratively (up to 10
// passes) so nested single-statement blocks unwrap in one Process() call, and
// reports under CAL031 (begin-placement). In diff ModePartial only blocks fully
// located on changed lines are unwrapped.

// stmtParse is the result of parsing one C/AL statement at token level.
type stmtParse struct {
	lastCode    int  // index of the statement's last code token (incl. consumed ';')
	end         int  // token index where the next statement parsing resumes from
	unmatchedIf bool // statement is (or ends with) an IF without its own ELSE
	empty       bool // statement consists only of ';'
	ok          bool
}

func nextCodeBefore(tokens []cal.Token, idx, limit int) int {
	if idx >= limit {
		return -1
	}
	j := cal.NextCode(tokens, idx)
	if j == -1 || j >= limit {
		return -1
	}
	return j
}

// isStructWord reports whether tokens[i] is the given keyword and not a member
// access like X.BEGIN.
func isStructWord(tokens []cal.Token, i int, word string) bool {
	return i >= 0 && i < len(tokens) && tokens[i].IsWord(word) && !isMemberAccess(tokens, i)
}

// matchBlockEnd returns the index of the code token that closes the block
// opened at openIdx (BEGIN/CASE -> END, REPEAT -> UNTIL), or -1.
func matchBlockEnd(tokens []cal.Token, openIdx int) int {
	depth := 0
	for i := openIdx + 1; i < len(tokens); i++ {
		t := tokens[i]
		if t.IsTrivia() {
			continue
		}
		if isMemberAccess(tokens, i) {
			continue
		}
		switch {
		case t.IsWord("BEGIN") || t.IsWord("CASE") || t.IsWord("REPEAT"):
			depth++
		case t.IsWord("END") || t.IsWord("UNTIL"):
			if depth == 0 {
				return i
			}
			depth--
		}
	}
	return -1
}

// findCondCloserLimited locates THEN/DO for a condition starting after start,
// bounded by limit. Returns -1 when a statement boundary token comes first.
func findCondCloserLimited(tokens []cal.Token, start, limit int, word string) int {
	p, b := 0, 0
	for i := start; i < limit && i < len(tokens); i++ {
		t := tokens[i]
		if t.IsTrivia() {
			continue
		}
		switch t.Kind {
		case cal.TokLParen:
			p++
			continue
		case cal.TokRParen:
			if p > 0 {
				p--
			}
			continue
		case cal.TokLBracket:
			b++
			continue
		case cal.TokRBracket:
			if b > 0 {
				b--
			}
			continue
		}
		if p != 0 || b != 0 {
			continue
		}
		if isMemberAccess(tokens, i) {
			continue
		}
		if t.IsWord(word) {
			return i
		}
		if t.Kind == cal.TokSemi || t.IsWord("END") || t.IsWord("ELSE") || t.IsWord("UNTIL") {
			return -1
		}
	}
	return -1
}

// parseSimpleStatement parses one simple statement (no leading control keyword):
// scans code tokens at paren/bracket depth 0 until ';' (consumed, plus any
// consecutive extra ';' - CAL034 collapses those later), END, ELSE, UNTIL, ':'
// or the limit.
func parseSimpleStatement(tokens []cal.Token, start, limit int) stmtParse {
	p, b := 0, 0
	last := -1
	stop := -1
	i := start
scan:
	for ; i < limit && i < len(tokens); i++ {
		t := tokens[i]
		if t.IsTrivia() {
			continue
		}
		switch t.Kind {
		case cal.TokLParen:
			p++
			continue
		case cal.TokRParen:
			if p > 0 {
				p--
			}
			last = i
			continue
		case cal.TokLBracket:
			b++
			continue
		case cal.TokRBracket:
			if b > 0 {
				b--
			}
			last = i
			continue
		}
		if p == 0 && b == 0 {
			if t.Kind == cal.TokSemi || t.Kind == cal.TokColon {
				stop = i
				break scan
			}
			if !isMemberAccess(tokens, i) && (t.IsWord("END") || t.IsWord("ELSE") || t.IsWord("UNTIL")) {
				stop = i
				break scan
			}
		}
		last = i
	}
	if stop == -1 {
		// Ran out without a terminator: complete only when at least one token.
		if last == -1 {
			return stmtParse{end: start}
		}
		return stmtParse{lastCode: last, end: last + 1, ok: true}
	}
	if tokens[stop].Kind == cal.TokColon {
		if last == -1 {
			return stmtParse{end: start}
		}
		return stmtParse{lastCode: last, end: stop, ok: true}
	}
	if tokens[stop].Kind == cal.TokSemi {
		// Consume the ';' plus any consecutive extra ';'.
		lastSemi := stop
		for {
			nn := nextCodeBefore(tokens, lastSemi+1, limit)
			if nn != -1 && tokens[nn].Kind == cal.TokSemi {
				lastSemi = nn
				continue
			}
			break
		}
		return stmtParse{
			lastCode: lastSemi,
			end:      lastSemi + 1,
			empty:    last == -1,
			ok:       true,
		}
	}
	// END / ELSE / UNTIL boundary terminator.
	if last == -1 {
		return stmtParse{end: start}
	}
	return stmtParse{lastCode: last, end: stop, ok: true}
}

// finishClosedBlock attaches the closing block token (END/UNTIL-owned) and
// consumes any trailing consecutive ';'.
func finishClosedBlock(tokens []cal.Token, closeIdx, limit int) stmtParse {
	last := closeIdx
	i := closeIdx
	for {
		nn := nextCodeBefore(tokens, i+1, limit)
		if nn != -1 && tokens[nn].Kind == cal.TokSemi {
			last = nn
			i = nn
			continue
		}
		break
	}
	return stmtParse{lastCode: last, end: last + 1, ok: true}
}

// parseOneStatement parses exactly one C/AL statement starting at the code
// token start (must be < limit) without crossing limit.
func parseOneStatement(tokens []cal.Token, start, limit int) stmtParse {
	if start < 0 || start >= limit || start >= len(tokens) {
		return stmtParse{end: start}
	}
	switch {
	case isStructWord(tokens, start, "BEGIN") || isStructWord(tokens, start, "CASE"):
		e := matchBlockEnd(tokens, start)
		if e == -1 || e >= limit {
			return stmtParse{end: start}
		}
		return finishClosedBlock(tokens, e, limit)
	case isStructWord(tokens, start, "REPEAT"):
		u := matchBlockEnd(tokens, start)
		if u == -1 || u >= limit || !tokens[u].IsWord("UNTIL") {
			return stmtParse{end: start}
		}
		cond := parseSimpleStatement(tokens, u+1, limit)
		if !cond.ok || cond.empty {
			return stmtParse{end: start}
		}
		return cond
	case isStructWord(tokens, start, "IF"):
		thenIdx := findCondCloserLimited(tokens, start+1, limit, "THEN")
		if thenIdx == -1 {
			return stmtParse{end: start}
		}
		nxt := nextCodeBefore(tokens, thenIdx+1, limit)
		if nxt != -1 && tokens[nxt].Kind == cal.TokSemi {
			// IF Cond THEN; behaves as an IF without an ELSE (bugs-3 task 4).
			last := nxt
			for {
				nn := nextCodeBefore(tokens, last+1, limit)
				if nn != -1 && tokens[nn].Kind == cal.TokSemi {
					last = nn
					continue
				}
				break
			}
			return stmtParse{lastCode: last, end: last + 1, unmatchedIf: true, ok: true}
		}
		if nxt == -1 {
			return stmtParse{end: start}
		}
		thenSt := parseOneStatement(tokens, nxt, limit)
		if !thenSt.ok {
			return stmtParse{end: start}
		}
		el := nextCodeBefore(tokens, thenSt.end, limit)
		if el != -1 && isStructWord(tokens, el, "ELSE") {
			eb := nextCodeBefore(tokens, el+1, limit)
			if eb == -1 {
				return stmtParse{end: start}
			}
			elseSt := parseOneStatement(tokens, eb, limit)
			if !elseSt.ok {
				return stmtParse{end: start}
			}
			return stmtParse{lastCode: elseSt.lastCode, end: elseSt.end, unmatchedIf: elseSt.unmatchedIf, ok: true}
		}
		return stmtParse{lastCode: thenSt.lastCode, end: thenSt.end, unmatchedIf: true, ok: true}
	case isStructWord(tokens, start, "FOR") || isStructWord(tokens, start, "WHILE") || isStructWord(tokens, start, "WITH"):
		doIdx := findCondCloserLimited(tokens, start+1, limit, "DO")
		if doIdx == -1 {
			return stmtParse{end: start}
		}
		bStart := nextCodeBefore(tokens, doIdx+1, limit)
		if bStart == -1 {
			return stmtParse{end: start}
		}
		body := parseOneStatement(tokens, bStart, limit)
		if !body.ok {
			return stmtParse{end: start}
		}
		return stmtParse{lastCode: body.lastCode, end: body.end, unmatchedIf: body.unmatchedIf, ok: true}
	case isStructWord(tokens, start, "ASSERTERROR"):
		bStart := nextCodeBefore(tokens, start+1, limit)
		if bStart == -1 {
			return stmtParse{end: start}
		}
		body := parseOneStatement(tokens, bStart, limit)
		if !body.ok {
			return stmtParse{end: start}
		}
		return stmtParse{lastCode: body.lastCode, end: body.end, unmatchedIf: body.unmatchedIf, ok: true}
	default:
		return parseSimpleStatement(tokens, start, limit)
	}
}

// blockSingleStatement parses the statement list inside BEGIN..END and returns
// the sole statement when the block contains exactly one non-empty statement.
// Comments between statements are allowed (they are trivia).
func blockSingleStatement(tokens []cal.Token, beginIdx, endIdx int) (stmtParse, bool) {
	var stmts []stmtParse
	i := nextCodeBefore(tokens, beginIdx+1, endIdx)
	for i != -1 {
		st := parseOneStatement(tokens, i, endIdx)
		if !st.ok || st.end <= i {
			return stmtParse{}, false
		}
		stmts = append(stmts, st)
		if len(stmts) > 1 {
			return stmtParse{}, false
		}
		i = nextCodeBefore(tokens, st.end, endIdx)
	}
	if len(stmts) != 1 || stmts[0].empty {
		return stmtParse{}, false
	}
	return stmts[0], true
}

// beginEndCandidate is one eligible BEGIN ... END block found in a pass.
type beginEndCandidate struct {
	beginIdx int
	endIdx   int
	afterEnd int // ';' / ELSE after END, or -1
	stmt     stmtParse
	gateTo   int // last token index the ModePartial gate must cover
}

// trailingSemiRun returns the first token index of the consecutive ';' run
// ending at st.lastCode (all code, no comments in between), or -1 when the
// statement does not end with ';'.
func trailingSemiRun(tokens []cal.Token, st stmtParse) int {
	if tokens[st.lastCode].Kind != cal.TokSemi {
		return -1
	}
	first := st.lastCode
	for {
		prev := cal.PrevCode(tokens, first-1)
		if prev == -1 || prev < 0 || tokens[prev].Kind != cal.TokSemi {
			return first
		}
		// Do not fuse runs separated by comments.
		hasComment := false
		for k := prev + 1; k < first; k++ {
			if tokens[k].IsComment() {
				hasComment = true
				break
			}
		}
		if hasComment {
			return first
		}
		first = prev
	}
}

// groupRemovalEdit builds the byte-range edit removing code tokens
// [gFrom..gTo] from body, preserving every comment and applying the
// clean-line rules of task 5C (whole-line removal when the line holds nothing
// else - absorbing blank lines that sat inside the block right after BEGIN /
// right before END -, horizontal space collapsing, ELSE left at line start).
func groupRemovalEdit(body string, tokens []cal.Token, gFrom, gTo int, removed map[int]bool, elseIdx int,
	absorbBlankAfter, absorbBlankBefore bool, blankGuard int) textEdit {
	lineStart := lineStartPos(body, tokens[gFrom].Start)
	tokStart := tokens[gFrom].Start

	// Walk back over horizontal whitespace before the group.
	dStart := tokStart
	for dStart > lineStart && (body[dStart-1] == ' ' || body[dStart-1] == '\t') {
		dStart--
	}
	hasKeptBefore := dStart > lineStart
	// When the token directly before the group is itself removed in this block
	// (e.g. a ';' deleted right before END), keep the separating space.
	if hasKeptBefore {
		if prev := cal.PrevCode(tokens, gFrom-1); prev != -1 && removed[prev] &&
			tokens[prev].Line == tokens[gFrom].Line && tokens[prev].End >= dStart {
			dStart = tokStart
		}
	}

	// Look for kept code or comments after the group on the same line.
	lineEnd := lineEndPos(body, tokStart)
	keptAfter := false
	for k := gTo + 1; k < len(tokens); k++ {
		t := tokens[k]
		if t.Start >= lineEnd {
			break
		}
		if t.IsTrivia() {
			if t.IsComment() {
				keptAfter = true
				break
			}
			continue
		}
		if !removed[k] {
			keptAfter = true
			break
		}
	}

	dEnd := tokens[gTo].End
	// "END ELSE" on one line: remove END plus the horizontal space after it so
	// ELSE starts the line.
	if elseIdx != -1 && elseIdx > gTo && tokens[elseIdx].Line == tokens[gFrom].Line {
		gapOK := true
		for k := gTo + 1; k < elseIdx; k++ {
			if tokens[k].Kind != cal.TokWhitespace {
				gapOK = false
				break
			}
		}
		if gapOK {
			dEnd = tokens[elseIdx].Start
		}
	}

	if !hasKeptBefore && !keptAfter {
		// Sole code token on the line with no comment -> remove the whole line.
		wholeEnd := lineEnd
		if wholeEnd < len(body) && body[wholeEnd-1] != '\n' {
			wholeEnd = len(body)
		}
		if absorbBlankAfter {
			// Blank lines directly after BEGIN were inside the block: remove them too.
			for wholeEnd < len(body) {
				nle := lineEndPos(body, wholeEnd)
				if strings.TrimSpace(body[wholeEnd:nle]) != "" {
					break
				}
				wholeEnd = nle
			}
		}
		if absorbBlankBefore {
			// Blank lines directly before END (after the statement) were inside the block.
			for lineStart > 0 && lineStart > blankGuard {
				plStart := lineStartPos(body, lineStart-1)
				if plStart >= lineStart || plStart < blankGuard {
					break
				}
				if strings.TrimSpace(body[plStart:lineStart]) != "" {
					break
				}
				lineStart = plStart
			}
		}
		return textEdit{start: lineStart, end: wholeEnd}
	}
	if !hasKeptBefore {
		// Keep the line indentation; the comment left on the line is realigned
		// by the indentation pass.
		dStart = tokStart
	}
	return textEdit{start: dStart, end: dEnd}
}

func overlaps(a, b beginEndCandidate) bool {
	return a.beginIdx <= b.gateTo && b.beginIdx <= a.gateTo
}

func candidateSpanTokens(c beginEndCandidate) int {
	return c.gateTo - c.beginIdx
}

// removeUnnecessaryBeginEnd implements task 5C. Returns the rewritten body and
// diagnostics (lines are relative to fileBaseOffset in obj).
func removeUnnecessaryBeginEnd(body string, changedLines map[int]bool, obj *objectfile.ObjectFile, fileBaseOffset int) (string, []Diagnostic) {
	return removeUnnecessaryBeginEndWithTokens(body, nil, changedLines, obj, fileBaseOffset)
}

// containsWordFoldASCII reports whether s contains word using ASCII
// case-insensitive matching (used for allocation-free lexing guards).
func containsWordFoldASCII(s, word string) bool {
	n := len(word)
	if n == 0 {
		return true
	}
	limit := len(s) - n
	for i := 0; i <= limit; i++ {
		j := 0
		for ; j < n; j++ {
			c := s[i+j]
			if c >= 'A' && c <= 'Z' {
				c += 'a' - 'A'
			}
			w := word[j]
			if w >= 'A' && w <= 'Z' {
				w += 'a' - 'A'
			}
			if c != w {
				break
			}
		}
		if j == n {
			return true
		}
	}
	return false
}

// hasPotentialBeginEndCandidate reports whether tokens contain any BEGIN word
// that could possibly be an eligible (THEN/ELSE/DO/':' preceded) block. The
// outermost body BEGIN (the first code token) is never eligible, so a body
// whose only BEGIN is that outermost one can return immediately without case
// classification or candidate parsing. Fragments such as
// "IF X THEN BEGIN Y := 1; END;" keep their single eligible BEGIN because it is
// not the first code token.
func hasPotentialBeginEndCandidate(tokens []cal.Token) bool {
	firstCode := -1
	beginCount := 0
	firstCodeIsBegin := false
	hasPotential := false
	for i := range tokens {
		if tokens[i].IsTrivia() || tokens[i].Kind == cal.TokEOF {
			continue
		}
		if firstCode == -1 {
			firstCode = i
		}
		if !isStructWord(tokens, i, "BEGIN") {
			continue
		}
		beginCount++
		if i == firstCode {
			firstCodeIsBegin = true
		}
		if hasPotential {
			continue
		}
		prev := cal.PrevCode(tokens, i-1)
		if prev == -1 || isMemberAccess(tokens, prev) {
			continue
		}
		if isStructWord(tokens, prev, "THEN") || isStructWord(tokens, prev, "ELSE") ||
			isStructWord(tokens, prev, "DO") || tokens[prev].Kind == cal.TokColon {
			hasPotential = true
		}
	}
	if beginCount == 0 {
		return false
	}
	if beginCount == 1 && firstCodeIsBegin {
		return false
	}
	return hasPotential
}

// removeUnnecessaryBeginEndWithTokens is removeUnnecessaryBeginEnd accepting a
// caller-provided token slice for the initial body (nil falls back to cal.Lex).
// The token slice is never mutated; it is only reused on pass 0.
func removeUnnecessaryBeginEndWithTokens(body string, initTokens []cal.Token, changedLines map[int]bool, obj *objectfile.ObjectFile, fileBaseOffset int) (string, []Diagnostic) {
	return removeUnnecessaryBeginEndWithCache(body, initTokens, changedLines, obj, fileBaseOffset, nil)
}

// removeUnnecessaryBeginEndWithCache is removeUnnecessaryBeginEndWithTokens
// reusing tokens from the shared unitBodyCache on the initial and follow-up
// passes (nil cache falls back to cal.Lex).
func removeUnnecessaryBeginEndWithCache(body string, initTokens []cal.Token, changedLines map[int]bool, obj *objectfile.ObjectFile, fileBaseOffset int, cache *unitBodyCache) (string, []Diagnostic) {
	cur := body
	var diags []Diagnostic

	for pass := 0; pass < 10; pass++ {
		if !containsWordFoldASCII(cur, "BEGIN") {
			break
		}
		var tokens []cal.Token
		if pass == 0 && initTokens != nil {
			tokens = initTokens
		} else {
			tokens = cache.tokensFor(cur)
		}
		if !hasPotentialBeginEndCandidate(tokens) {
			break
		}
		caseColons, caseElses := classifyCaseTokens(tokens)

		var cands []beginEndCandidate
		for i := 0; i < len(tokens); i++ {
			if !isStructWord(tokens, i, "BEGIN") {
				continue
			}
			prevIdx := cal.PrevCode(tokens, i-1)
			if prevIdx == -1 || isMemberAccess(tokens, prevIdx) {
				continue
			}
			eligible := isStructWord(tokens, prevIdx, "THEN") || isStructWord(tokens, prevIdx, "ELSE") ||
				isStructWord(tokens, prevIdx, "DO") || caseColons[prevIdx]
			if !eligible {
				continue
			}
			endIdx := matchBlockEnd(tokens, i)
			if endIdx == -1 {
				continue
			}
			st, single := blockSingleStatement(tokens, i, endIdx)
			if !single {
				continue
			}

			afterEnd := cal.NextCode(tokens, endIdx+1)
			afterEndElse := false
			afterEndSemi := false
			gateTo := endIdx
			if afterEnd != -1 {
				if isStructWord(tokens, afterEnd, "ELSE") {
					afterEndElse = true
				} else if tokens[afterEnd].Kind == cal.TokSemi {
					afterEndSemi = true
					gateTo = afterEnd
				}
			}

			// Mandatory C/AL syntax safety guards.
			if afterEndElse {
				// Dangling ELSE: an inner IF without ELSE must keep its BEGIN..END.
				if st.unmatchedIf {
					continue
				}
				// "IF ... THEN;" followed by ELSE: deleting the ';' would create
				// "THEN ELSE", keeping it is invalid too -> never unwrap.
				if tokens[st.lastCode].Kind == cal.TokSemi {
					pt := cal.PrevCode(tokens, st.lastCode-1)
					if pt != -1 && isStructWord(tokens, pt, "THEN") {
						continue
					}
				}
			} else if afterEndSemi {
				afterSemi := cal.NextCode(tokens, afterEnd+1)
				if afterSemi != -1 && caseElses[afterSemi] && st.unmatchedIf {
					continue
				}
			}

			// Diff mode: only unwrap when the whole block lies on changed lines.
			if !tokensChangedOK(tokens, i, gateTo, changedLines) {
				continue
			}

			cands = append(cands, beginEndCandidate{
				beginIdx: i,
				endIdx:   endIdx,
				afterEnd: afterEnd,
				stmt:     st,
				gateTo:   gateTo,
			})
		}

		if len(cands) == 0 {
			break
		}

		// Innermost first so nested single-statement blocks unwrap bottom-up.
		for a := 1; a < len(cands); a++ {
			for b := a; b > 0 && candidateSpanTokens(cands[b]) < candidateSpanTokens(cands[b-1]); b-- {
				cands[b], cands[b-1] = cands[b-1], cands[b]
			}
		}

		var accepted []beginEndCandidate
		for _, c := range cands {
			conflict := false
			for _, a := range accepted {
				if overlaps(a, c) {
					conflict = true
					break
				}
			}
			if !conflict {
				accepted = append(accepted, c)
			}
		}

		var edits []textEdit
		passDiags := make([]Diagnostic, 0, len(accepted))
		for _, c := range accepted {
			removed := map[int]bool{c.beginIdx: true, c.endIdx: true}
			elseIdx := -1

			afterEnd := c.afterEnd
			endGroupTo := c.endIdx
			if afterEnd != -1 && tokens[afterEnd].IsWord("ELSE") {
				elseIdx = afterEnd
				// Semicolon before ELSE is invalid once END is gone: remove the
				// trailing ';' run of the inner statement.
				if run := trailingSemiRun(tokens, c.stmt); run != -1 {
					for k := run; k <= c.stmt.lastCode; k++ {
						removed[k] = true
					}
					// Comments inside the run would break contiguity: only remove
					// the run when no comment separates the semicolons.
					edits = append(edits, groupRemovalEdit(cur, tokens, run, c.stmt.lastCode, removed, -1, false, false, 0))
				}
			} else if afterEnd != -1 && tokens[afterEnd].Kind == cal.TokSemi {
				endGroupTo = afterEnd
				removed[afterEnd] = true
				if tokens[c.stmt.lastCode].Kind != cal.TokSemi {
					// "BEGIN DoA() END;" -> the statement keeps a terminator:
					// attach ';' right after its last code token.
					edits = append(edits, textEdit{start: tokens[c.stmt.lastCode].End, end: tokens[c.stmt.lastCode].End, newText: ";"})
				}
				// END followed by ';' - ELSE may still follow on a later line? No:
				// kind B never eats trailing space into ELSE.
			}

			endGuard := tokens[c.stmt.lastCode].End
			if endGroupTo == c.endIdx {
				// Remove END and the following ';' separately when a comment sits
				// between them (never drop it).
				edits = append(edits, groupRemovalEdit(cur, tokens, c.endIdx, endGroupTo, removed, elseIdx, false, true, endGuard))
			} else {
				hasCommentGap := false
				for k := c.endIdx + 1; k < endGroupTo; k++ {
					if tokens[k].IsComment() {
						hasCommentGap = true
						break
					}
				}
				if hasCommentGap {
					edits = append(edits, groupRemovalEdit(cur, tokens, c.endIdx, c.endIdx, removed, elseIdx, false, true, endGuard))
					edits = append(edits, groupRemovalEdit(cur, tokens, endGroupTo, endGroupTo, removed, -1, false, false, 0))
				} else {
					edits = append(edits, groupRemovalEdit(cur, tokens, c.endIdx, endGroupTo, removed, elseIdx, false, true, endGuard))
				}
			}
			edits = append(edits, groupRemovalEdit(cur, tokens, c.beginIdx, c.beginIdx, removed, -1, true, false, 0))

			passDiags = append(passDiags, newDiag(config.RuleBeginPlacement, SeverityInfo,
				obj.LineOfOffset(fileBaseOffset)+tokens[c.beginIdx].Line-1, true,
				i18n.MsgCAL031RemovedBeginEnd))
		}

		next := applyTextEdits(cur, edits)
		if next == cur {
			break
		}
		cur = next
		diags = append(diags, passDiags...)
	}

	return cur, diags
}
