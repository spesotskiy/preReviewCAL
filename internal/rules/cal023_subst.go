package rules

import (
	"strings"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/config"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/objectfile"
)

// CAL023 (AL AA0231, auto-fixable): a STRSUBSTNO call used as the format
// argument of ERROR / MESSAGE / CONFIRM is redundant, because those builtins
// take the format text and its values directly:
//
//	ERROR(STRSUBSTNO(ErrTxt, x))        -> ERROR(ErrTxt, x)
//	CONFIRM(STRSUBSTNO(Qst, x), FALSE)  -> CONFIRM(Qst, FALSE, x)
//
// Only a string literal or a TextConst variable is rewritten, and only when
// every language value uses exactly the placeholders %1..%n (n = number of
// values, no '#'). CONFIRM is rewritten only with a TRUE/FALSE default literal,
// so the moved values have no evaluation-order hazard. Only the STRSUBSTNO
// wrapper tokens are edited; the argument text is kept as written. Calls that
// contain a comment are skipped.
//
// With fix == false the rule reports warnings only. With fix == true it returns
// the SpanEdits and SeverityInfo diagnostics with Fixed == true.
func fixStrSubstNo(b *recordBodyAnalysis, fix bool) ([]objectfile.SpanEdit, []Diagnostic) {
	return fixStrSubstNoMode(b, fix, false)
}

// fixStrSubstNoAnalyze is the read-only ModeAnalyze variant of CAL023.
func fixStrSubstNoAnalyze(b *recordBodyAnalysis, fix bool) []Diagnostic {
	_, diags := fixStrSubstNoMode(b, fix, true)
	return diags
}

func fixStrSubstNoMode(b *recordBodyAnalysis, fix bool, analyze bool) ([]objectfile.SpanEdit, []Diagnostic) {
	obj, tokens, scope := b.obj, b.tokens, b.scope
	var edits []objectfile.SpanEdit
	var diags []Diagnostic
	lastEnd := -1

	for i := range tokens {
		tok := &tokens[i]
		if tok.Kind != cal.TokIdent || tok.Start < lastEnd {
			continue
		}
		builtin := strings.ToLower(tok.Text)
		if builtin != "error" && builtin != "message" && builtin != "confirm" {
			continue
		}
		if withContextAt(b.withContexts, i).active || isMemberAccess(tokens, i) || scope.knownName(builtin) || scope.knownName("strsubstno") {
			continue
		}
		lpIdx := cal.NextCode(tokens, i+1)
		if lpIdx == -1 || tokens[lpIdx].Kind != cal.TokLParen {
			continue
		}
		rpIdx := matchCloseParen(tokens, lpIdx)
		if rpIdx <= lpIdx || (b.changedLines != nil && (!b.changedLines[tok.Line] || tok.Line != tokens[rpIdx].Line)) || hasCommentToken(tokens, lpIdx, rpIdx) {
			continue
		}

		args := topLevelArgRanges(tokens, lpIdx, rpIdx)
		wantArgs := 1
		if builtin == "confirm" {
			wantArgs = 2
		}
		if len(args) != wantArgs {
			continue
		}
		call, ok := matchStrSubstNoArg(tokens, args[0][0], args[0][1])
		if !ok || !strSubstNoFormatFits(tokens[call.fmtIdx], scope, call.argc) {
			continue
		}

		base := b.offset
		st, lp, rp := tokens[call.nameIdx], tokens[call.lpIdx], tokens[call.rpIdx]
		fmtTok := tokens[call.fmtIdx]
		line := obj.LineOfOffset(base + tok.Start)
		var key, fixedKey string
		var keyArgs []any
		var occEdits []objectfile.SpanEdit

		if builtin == "confirm" {
			defIdx := strSubstNoBoolIdx(tokens, args[1][0], args[1][1])
			if defIdx == -1 {
				continue
			}
			key, fixedKey = i18n.MsgCAL023StrSubstNoConfirm, i18n.MsgCAL023StrSubstNoConfirmFixed
			keyArgs = []any{fmtTok.Text, tokens[defIdx].Text}
			if fix {
				occEdits = strSubstNoConfirmEdits(obj.Raw, base, st, lp, rp, fmtTok, tokens[defIdx])
				edits = append(edits, occEdits...)
			}
		} else {
			key, fixedKey = i18n.MsgCAL023StrSubstNoBuiltin, i18n.MsgCAL023StrSubstNoBuiltinFixed
			keyArgs = []any{tok.Text, fmtTok.Text}
			if fix {
				occEdits = strSubstNoBuiltinEdits(obj.Raw, base, *tok, st, lp, rp, fmtTok)
				edits = append(edits, occEdits...)
			}
		}

		if fix {
			d := newDiag(config.RuleStrSubstNo, SeverityInfo, line, true, fixedKey, keyArgs...).withProblem(key, keyArgs...).
				withSpan(base+st.Start, base+rp.End)
			if analyze {
				d = attachDiagnosticFix(d, "Remove redundant STRSUBSTNO", spanEditsAsTextEdits(occEdits...)...)
			}
			diags = append(diags, d)
		} else {
			diags = append(diags, newDiag(config.RuleStrSubstNo, SeverityWarning, line, false, key, keyArgs...).
				withSpan(base+st.Start, base+rp.End))
		}
		lastEnd = rp.End
	}
	return edits, diags
}

// strSubstNoCall locates a STRSUBSTNO(format, value...) call that forms a whole
// builtin argument. Indices are token indices into the body.
type strSubstNoCall struct {
	nameIdx int // STRSUBSTNO
	lpIdx   int
	rpIdx   int
	fmtIdx  int // string literal or identifier (TextConst candidate)
	argc    int // value arguments after the format, always >= 1
}

// matchStrSubstNoArg matches the argument token range [start, end) against an
// unqualified STRSUBSTNO(format, value, ...) call with at least one value
// argument and nothing but trivia after its closing parenthesis.
func matchStrSubstNoArg(tokens []cal.Token, start, end int) (strSubstNoCall, bool) {
	first := cal.NextCode(tokens, start)
	if first == -1 || first >= end || !tokens[first].IsWord("STRSUBSTNO") {
		return strSubstNoCall{}, false
	}
	lp := cal.NextCode(tokens, first+1)
	if lp == -1 || lp >= end || tokens[lp].Kind != cal.TokLParen {
		return strSubstNoCall{}, false
	}
	rp := matchCloseParen(tokens, lp)
	if rp <= lp || rp >= end || lastCodeIdx(tokens, rp+1, end) != -1 {
		return strSubstNoCall{}, false
	}
	vals := topLevelArgRanges(tokens, lp, rp)
	if len(vals) < 2 {
		return strSubstNoCall{}, false
	}
	for _, v := range vals[1:] {
		if !hasCodeToken(tokens, v[0], v[1]) {
			return strSubstNoCall{}, false
		}
	}
	fmtIdx := singleCodeIdx(tokens, vals[0][0], vals[0][1])
	if fmtIdx == -1 {
		return strSubstNoCall{}, false
	}
	switch tokens[fmtIdx].Kind {
	case cal.TokString, cal.TokIdent, cal.TokQuotedIdent:
	default:
		return strSubstNoCall{}, false
	}
	return strSubstNoCall{nameIdx: first, lpIdx: lp, rpIdx: rp, fmtIdx: fmtIdx, argc: len(vals) - 1}, true
}

// strSubstNoFormatFits reports whether the format token is a string literal or
// a TextConst variable whose every language value uses exactly %1..%argc.
func strSubstNoFormatFits(tok cal.Token, scope *localScope, argc int) bool {
	if tok.Kind == cal.TokString {
		return strSubstNoTemplateFits(unquoteCALString(tok.Text), argc)
	}
	vd, ok := scope.lookupVar(strings.ToLower(tok.IdentName()))
	if !ok || vd == nil || !vd.IsTextConst {
		return false
	}
	values := textConstLanguageValues(vd.TypeText)
	if len(values) == 0 {
		return false
	}
	for _, v := range values {
		if !strSubstNoTemplateFits(v, argc) {
			return false
		}
	}
	return true
}

// strSubstNoTemplateFits reports whether s has no '#', every '%' is followed by
// a single digit 1..9 (never a longer number) that is at most argc, and every
// placeholder 1..argc occurs at least once.
func strSubstNoTemplateFits(s string, argc int) bool {
	if argc < 1 || strings.ContainsRune(s, '#') {
		return false
	}
	seen := make([]bool, argc+1)
	for i := 0; i < len(s); i++ {
		if s[i] != '%' {
			continue
		}
		if i+1 >= len(s) || s[i+1] < '1' || s[i+1] > '9' {
			return false
		}
		if i+2 < len(s) && s[i+2] >= '0' && s[i+2] <= '9' {
			return false
		}
		n := int(s[i+1] - '0')
		if n > argc {
			return false
		}
		seen[n] = true
		i++
	}
	for n := 1; n <= argc; n++ {
		if !seen[n] {
			return false
		}
	}
	return true
}

// strSubstNoBoolIdx returns the index of a TRUE/FALSE literal occupying the
// token range [start, end), or -1.
func strSubstNoBoolIdx(tokens []cal.Token, start, end int) int {
	idx := singleCodeIdx(tokens, start, end)
	if idx == -1 || tokens[idx].Kind != cal.TokIdent {
		return -1
	}
	if tokens[idx].IsWord("TRUE") || tokens[idx].IsWord("FALSE") {
		return idx
	}
	return -1
}

// singleCodeIdx returns the index of the only non-trivia token in [start, end),
// or -1 when there are zero or several.
func singleCodeIdx(tokens []cal.Token, start, end int) int {
	idx := cal.NextCode(tokens, start)
	if idx == -1 || idx >= end || lastCodeIdx(tokens, idx, end) != idx {
		return -1
	}
	return idx
}

// hasCodeToken reports whether [start, end) contains a non-trivia token.
func hasCodeToken(tokens []cal.Token, start, end int) bool {
	idx := cal.NextCode(tokens, start)
	return idx != -1 && idx < end
}

// hasCommentToken reports whether [start, end) contains a comment token.
func hasCommentToken(tokens []cal.Token, start, end int) bool {
	for k := start; k < end; k++ {
		if tokens[k].IsComment() {
			return true
		}
	}
	return false
}

// strSubstNoBuiltinEdits builds non-overlapping SpanEdits to unwrap
// STRSUBSTNO(...) inside ERROR / MESSAGE. When STRSUBSTNO( sits on its own
// line, the wrapper line is removed and wrapped inner lines are dedented so no
// blank line or stale indentation remains.
func strSubstNoBuiltinEdits(raw string, base int, outerTok, st, lp, rp, fmtTok cal.Token) []objectfile.SpanEdit {
	stStart := base + st.Start
	lpEnd := base + lp.End
	rpStart := base + rp.Start
	rpEnd := base + rp.End

	stLineStart := lineStartOf(raw, stStart)
	lpEol, lpNextLine := lineEndOf(raw, lpEnd)
	rpLineStart := lineStartOf(raw, rpStart)
	rpEol, rpNextLine := lineEndOf(raw, rpEnd)

	if stLineStart == rpLineStart {
		return []objectfile.SpanEdit{
			{Start: stStart, End: lpEnd},
			{Start: rpStart, End: rpEnd},
		}
	}

	stFirstOnLine := isHorizontalWS(raw[stLineStart:stStart])
	stAloneOnLine := stFirstOnLine && lpNextLine > lpEol && isHorizontalWS(raw[lpEnd:lpEol])

	var edits []objectfile.SpanEdit
	if stAloneOnLine {
		edits = append(edits, objectfile.SpanEdit{Start: stLineStart, End: lpNextLine})
	} else {
		edits = append(edits, objectfile.SpanEdit{Start: stStart, End: lpEnd})
	}

	stIndent := leadingIndentOf(raw, stLineStart)
	var extra string
	if stFirstOnLine && lpNextLine > lpEol && lpNextLine <= rpLineStart {
		refLine := firstNonBlankLineIn(raw, lpNextLine, rpLineStart)
		if stAloneOnLine {
			fmtLine := lineStartOf(raw, base+fmtTok.Start)
			if fmtLine >= lpNextLine && fmtLine <= rpLineStart {
				refLine = fmtLine
			}
		}
		if refLine != -1 {
			refIndent := leadingIndentOf(raw, refLine)
			if strings.HasPrefix(refIndent, stIndent) && len(refIndent) > len(stIndent) {
				extra = refIndent[len(stIndent):]
			}
		}
	}

	rpFirstOnLine := isHorizontalWS(raw[rpLineStart:rpStart])
	rpAloneOnLine := rpFirstOnLine && rpNextLine > rpEol && isHorizontalWS(raw[rpEnd:rpEol])

	if extra != "" && lpNextLine > lpEol {
		dedentUntil := rpLineStart
		if rpFirstOnLine {
			dedentUntil = rpLineStart - 1
		}
		if lpNextLine <= dedentUntil {
			edits = append(edits, dedentLinesEdits(raw, lpNextLine, dedentUntil, stIndent, extra)...)
		}
	}

	if rpAloneOnLine {
		edits = append(edits, objectfile.SpanEdit{Start: rpLineStart, End: rpNextLine})
	} else {
		if rpFirstOnLine && extra != "" {
			outerIndent := leadingIndentOf(raw, lineStartOf(raw, base+outerTok.Start))
			rpIndent := leadingIndentOf(raw, rpLineStart)
			if strings.HasPrefix(rpIndent, outerIndent) && strings.HasPrefix(rpIndent[len(outerIndent):], extra) {
				edits = append(edits, objectfile.SpanEdit{
					Start: rpLineStart + len(outerIndent),
					End:   rpLineStart + len(outerIndent) + len(extra),
				})
			}
		}
		edits = append(edits, objectfile.SpanEdit{Start: rpStart, End: rpEnd})
	}

	return edits
}

// strSubstNoConfirmEdits builds non-overlapping SpanEdits to unwrap
// STRSUBSTNO(...) inside CONFIRM(STRSUBSTNO(fmt, args...), default), removing
// blank wrapper lines and re-indenting moved arguments when multiline.
func strSubstNoConfirmEdits(raw string, base int, st, lp, rp, fmtTok, defTok cal.Token) []objectfile.SpanEdit {
	stStart := base + st.Start
	lpEnd := base + lp.End
	fmtEnd := base + fmtTok.End
	rpStart := base + rp.Start
	rpEnd := base + rp.End
	defEnd := base + defTok.End

	stLineStart := lineStartOf(raw, stStart)
	lpEol, lpNextLine := lineEndOf(raw, lpEnd)
	rpLineStart := lineStartOf(raw, rpStart)

	if stLineStart == rpLineStart {
		rest := raw[fmtEnd:rpStart]
		return []objectfile.SpanEdit{
			{Start: stStart, End: lpEnd},
			{Start: fmtEnd, End: rpEnd},
			{Start: defEnd, End: defEnd, NewText: rest},
		}
	}

	stFirstOnLine := isHorizontalWS(raw[stLineStart:stStart])
	stAloneOnLine := stFirstOnLine && lpNextLine > lpEol && isHorizontalWS(raw[lpEnd:lpEol])
	stIndent := leadingIndentOf(raw, stLineStart)

	var edits []objectfile.SpanEdit
	if stAloneOnLine {
		edits = append(edits, objectfile.SpanEdit{Start: stLineStart, End: lpNextLine})
	} else {
		edits = append(edits, objectfile.SpanEdit{Start: stStart, End: lpEnd})
	}

	fmtLineStart := lineStartOf(raw, base+fmtTok.Start)
	var extra string
	if stFirstOnLine && lpNextLine > lpEol && lpNextLine <= rpLineStart {
		refLine := firstNonBlankLineIn(raw, lpNextLine, rpLineStart)
		if stAloneOnLine && fmtLineStart >= lpNextLine && fmtLineStart <= rpLineStart {
			refLine = fmtLineStart
		}
		if refLine != -1 {
			refIndent := leadingIndentOf(raw, refLine)
			if strings.HasPrefix(refIndent, stIndent) && len(refIndent) > len(stIndent) {
				extra = refIndent[len(stIndent):]
			}
		}
	}

	if extra != "" && stAloneOnLine && fmtLineStart >= lpNextLine {
		fmtInd := leadingIndentOf(raw, fmtLineStart)
		if strings.HasPrefix(fmtInd, stIndent) && strings.HasPrefix(fmtInd[len(stIndent):], extra) {
			edits = append(edits, objectfile.SpanEdit{
				Start: fmtLineStart + len(stIndent),
				End:   fmtLineStart + len(stIndent) + len(extra),
			})
		}
	}

	rest := raw[fmtEnd:rpStart]
	if isHorizontalWS(raw[rpLineStart:rpStart]) {
		rest = trimTrailingBlankLine(rest)
	}
	if extra != "" {
		targetIndent := stIndent
		defLineStart := lineStartOf(raw, base+defTok.Start)
		if isHorizontalWS(raw[defLineStart : base+defTok.Start]) {
			targetIndent = leadingIndentOf(raw, defLineStart)
		}
		rest = reindentContinuationLines(rest, stIndent+extra, targetIndent)
	}

	edits = append(edits,
		objectfile.SpanEdit{Start: fmtEnd, End: rpEnd},
		objectfile.SpanEdit{Start: defEnd, End: defEnd, NewText: rest},
	)
	return edits
}

func lineStartOf(raw string, pos int) int {
	i := pos
	for i > 0 && raw[i-1] != '\n' {
		i--
	}
	return i
}

func lineEndOf(raw string, pos int) (eolStart, nextLineStart int) {
	i := pos
	for i < len(raw) && raw[i] != '\n' && raw[i] != '\r' {
		i++
	}
	eolStart = i
	if i < len(raw) && raw[i] == '\r' {
		i++
	}
	if i < len(raw) && raw[i] == '\n' {
		i++
	}
	return eolStart, i
}

func isHorizontalWS(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] != ' ' && s[i] != '\t' {
			return false
		}
	}
	return true
}

func leadingIndentOf(raw string, lineStart int) string {
	i := lineStart
	for i < len(raw) && (raw[i] == ' ' || raw[i] == '\t') {
		i++
	}
	return raw[lineStart:i]
}

func firstNonBlankLineIn(raw string, fromLineStart, toLineStart int) int {
	for ls := fromLineStart; ls <= toLineStart && ls < len(raw); {
		eol, nextLS := lineEndOf(raw, ls)
		if ls+len(leadingIndentOf(raw, ls)) < eol {
			return ls
		}
		if nextLS <= ls {
			break
		}
		ls = nextLS
	}
	return -1
}

func dedentLinesEdits(raw string, fromLineStart, toLineStart int, baseIndent, extra string) []objectfile.SpanEdit {
	var edits []objectfile.SpanEdit
	for ls := fromLineStart; ls <= toLineStart && ls < len(raw); {
		eol, nextLS := lineEndOf(raw, ls)
		ind := leadingIndentOf(raw, ls)
		if ls+len(ind) < eol && strings.HasPrefix(ind, baseIndent) && strings.HasPrefix(ind[len(baseIndent):], extra) {
			edits = append(edits, objectfile.SpanEdit{
				Start: ls + len(baseIndent),
				End:   ls + len(baseIndent) + len(extra),
			})
		}
		if nextLS <= ls {
			break
		}
		ls = nextLS
	}
	return edits
}

func trimTrailingBlankLine(s string) string {
	i := len(s)
	for i > 0 && (s[i-1] == ' ' || s[i-1] == '\t') {
		i--
	}
	if i > 0 && s[i-1] == '\n' {
		i--
		if i > 0 && s[i-1] == '\r' {
			i--
		}
		return s[:i]
	}
	return s
}

func reindentContinuationLines(s, oldPrefix, newPrefix string) string {
	if !strings.ContainsRune(s, '\n') || oldPrefix == newPrefix {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	first := true
	for len(s) > 0 {
		nl := strings.IndexByte(s, '\n')
		var line string
		if nl == -1 {
			line = s
			s = ""
		} else {
			line = s[:nl+1]
			s = s[nl+1:]
		}
		if first {
			b.WriteString(line)
			first = false
			continue
		}
		if strings.HasPrefix(line, oldPrefix) {
			b.WriteString(newPrefix)
			b.WriteString(line[len(oldPrefix):])
		} else {
			b.WriteString(line)
		}
	}
	return b.String()
}
