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
				rest := obj.Raw[base+fmtTok.End : base+rp.Start]
				at := base + tokens[defIdx].End
				occEdits = append(occEdits,
					objectfile.SpanEdit{Start: base + st.Start, End: base + lp.End},
					objectfile.SpanEdit{Start: base + fmtTok.End, End: base + rp.End},
					objectfile.SpanEdit{Start: at, End: at, NewText: rest})
				edits = append(edits, occEdits...)
			}
		} else {
			key, fixedKey = i18n.MsgCAL023StrSubstNoBuiltin, i18n.MsgCAL023StrSubstNoBuiltinFixed
			keyArgs = []any{tok.Text, fmtTok.Text}
			if fix {
				occEdits = append(occEdits,
					objectfile.SpanEdit{Start: base + st.Start, End: base + lp.End},
					objectfile.SpanEdit{Start: base + rp.Start, End: base + rp.End})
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
