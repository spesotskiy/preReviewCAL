package rules

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/objectfile"
)

// CAL050 (AL AA0131): the number of C/AL string placeholders (%1..%99) in the
// format expression of unqualified STRSUBSTNO / ERROR / MESSAGE / CONFIRM calls
// must match the number of supplied value arguments. Read-only rule: it only
// reports SeverityWarning diagnostics and never edits the file. It runs in the
// final Pass 10 on the fully transformed output, so reported 1-based line
// numbers match the result (CAL004/CAL006 TextConst promotions included).
//
// Format resolution:
//  1. a single string literal '...' (with '' unescaped);
//  2. a single identifier referencing a TextConst declaration (local VAR first,
//     then global VAR); EVERY language segment of the multilingual value is
//     checked and the language code is included in the message;
//  3. any other expression (Text variable, function call, concatenation) is
//     skipped silently, e.g. the outer ERROR in ERROR(STRSUBSTNO('Item %1', No))
//     while the inner STRSUBSTNO is still checked.
//
// CONFIRM special case: with >= 2 arguments, argument 1 is the Default : Boolean
// flag, so value arguments start at index 2.
//
// STRSUBSTNO additionally accepts fixed-width fields (AL AA0131): a run of '#'
// containing the argument number, e.g. #1, #1###, ###2####, ##10##. A bare '#'
// run without digits is plain text. ERROR / MESSAGE / CONFIRM do not.

var (
	cal050PlaceholderRe = regexp.MustCompile(`%([1-9][0-9]*)`)
	cal050FixedWidthRe  = regexp.MustCompile(`#+([1-9][0-9]*)`)
	cal050LangCodeRe    = regexp.MustCompile(`^[A-Za-z]{3}$`)
)

// cal050Funcs are the checked builtin names (UPPERCASE) whose argument 0 is a
// format string.
var cal050Funcs = map[string]bool{
	"STRSUBSTNO": true,
	"ERROR":      true,
	"MESSAGE":    true,
	"CONFIRM":    true,
}

// cal050BodyMayMatch reports whether body could contain a checked call:
// every diagnostic requires a '(' after one of STRSUBSTNO / ERROR / MESSAGE /
// CONFIRM, so a body without '(' or without any of those names (folded)
// cannot produce one. Zero-allocation.
func cal050BodyMayMatch(body string) bool {
	if strings.IndexByte(body, '(') == -1 {
		return false
	}
	return containsFoldASCIIWord(body, "strsubstno") ||
		containsFoldASCIIWord(body, "error") ||
		containsFoldASCIIWord(body, "message") ||
		containsFoldASCIIWord(body, "confirm")
}

// cal050LangText is one 'LAN=value' segment of a TextConst declaration.
type cal050LangText struct {
	lang  string
	value string
}

// runStringPlaceholderCheck is the read-only Pass 10 check (like
// runOverlongLineCheck): it walks all embedded triggers and CODE procedures of
// the final object and reports placeholder/argument-count mismatches.
func runStringPlaceholderCheck(obj *objectfile.ObjectFile, cfg *config.Config, fscope *diffscope.FileScope) []Diagnostic {
	return runStringPlaceholderCheckWithCache(obj, cfg, fscope, nil)
}

func runStringPlaceholderCheckWithCache(obj *objectfile.ObjectFile, cfg *config.Config, fscope *diffscope.FileScope, cache *unitBodyCache) []Diagnostic {
	if !cfg.IsRuleEnabled(config.RuleStringPlaceholders) {
		return nil
	}
	var cs *cal.CodeSection
	if obj.Code != nil {
		cs = obj.CodeSection()
	}
	osym := cache.symbolsFor(obj, cs)
	var diags []Diagnostic

	// Embedded triggers (OnRun / OnValidate / ...).
	for ti, tr := range obj.Triggers {
		us := fscope.TriggerScope(tr)
		if us.Mode == diffscope.ModeSkip {
			continue
		}
		td := obj.ParseTrigger(tr)
		bodyStart, bodyEnd := triggerBodySpan(tr, td)
		if bodyStart < 0 || bodyEnd <= bodyStart {
			continue
		}
		body := tr.Raw[bodyStart:bodyEnd]
		if !cal050BodyMayMatch(body) {
			continue
		}
		var changedLines map[int]bool
		if us.Mode == diffscope.ModePartial {
			changedLines = us.ChangedBodyLines(body)
		}
		diags = append(diags, cal050CheckBodyWithCache(body, td.LocalVars, nil, nil, osym, changedLines, tr.StartOffset+bodyStart, obj, cache, unitTrigger, ti)...)
	}

	// CODE procedures.
	if cs != nil {
		for pi, proc := range cs.Procedures {
			us := fscope.ProcScope(proc)
			if us.Mode == diffscope.ModeSkip {
				continue
			}
			bodyStart, bodyEnd := procBodySpan(obj.Code.Raw, proc)
			if bodyStart < 0 || bodyEnd <= bodyStart {
				continue
			}
			body := obj.Code.Raw[bodyStart:bodyEnd]
			if !cal050BodyMayMatch(body) {
				continue
			}
			var changedLines map[int]bool
			if us.Mode == diffscope.ModePartial {
				changedLines = us.ChangedBodyLines(body)
			}
			diags = append(diags, cal050CheckBodyWithCache(body, proc.LocalVars, proc.Params, proc.ReturnVar, osym, changedLines, obj.Code.StartOffset+bodyStart, obj, cache, unitProcedure, pi)...)
		}
	}

	return diags
}

// cal050CheckBody scans one C/AL body (lexed with offsets relative to
// baseOffset in the file) for mismatched placeholder calls. changedLines (1-based
// body lines, nil = all lines eligible) restricts reporting in ModePartial.
func cal050CheckBody(body string, localVars *cal.VarSection, params []*cal.VarDecl, retVar *cal.VarDecl, osym *objectSymbols, changedLines map[int]bool, baseOffset int, obj *objectfile.ObjectFile) []Diagnostic {
	if !cal050BodyMayMatch(body) {
		return nil
	}
	return cal050CheckBodyWithCache(body, localVars, params, retVar, osym, changedLines, baseOffset, obj, nil, 0, 0)
}

func cal050CheckBodyWithCache(body string, localVars *cal.VarSection, params []*cal.VarDecl, retVar *cal.VarDecl, osym *objectSymbols, changedLines map[int]bool, baseOffset int, obj *objectfile.ObjectFile, cache *unitBodyCache, kind unitKind, index int) []Diagnostic {
	if !cal050BodyMayMatch(body) {
		return nil
	}
	var scope *localScope
	var tokens []cal.Token
	if cache != nil {
		scope = cache.scopeForUnit(obj, kind, index, params, retVar, localVars, osym)
		tokens = cache.tokensForUnit(obj, kind, index, body)
	} else {
		scope = buildLocalScope(params, retVar, localVars, osym)
		tokens = cal.Lex(body)
	}
	var diags []Diagnostic

	for i, tok := range tokens {
		if tok.Kind != cal.TokIdent {
			continue
		}
		fn := strings.ToUpper(tok.Text)
		if !cal050Funcs[fn] {
			continue
		}
		// Member calls (Obj.ERROR(...), Record::ERROR(...)) are user methods: ignore.
		if isMemberAccess(tokens, i) {
			continue
		}
		// A local/global variable of the same name shadows the builtin: ignore.
		if vd, _ := scope.lookupVar(strings.ToLower(tok.IdentName())); vd != nil {
			continue
		}
		lp := cal.NextCode(tokens, i+1)
		if lp == -1 || tokens[lp].Kind != cal.TokLParen {
			continue
		}
		rp := cal050MatchParen(tokens, lp)
		if rp == -1 {
			continue
		}
		args := cal050SplitArgs(tokens, lp, rp)
		if len(args) == 0 {
			// ERROR() / MESSAGE() with no arguments is valid in C/AL.
			continue
		}

		numValue := len(args) - 1
		if fn == "CONFIRM" && len(args) >= 2 {
			// argument 1 is the Default : Boolean flag, not a placeholder value.
			numValue = len(args) - 2
		}

		line := obj.LineOfOffset(baseOffset + tok.Start)
		emit := func(maxPh int, subject string) {
			if changedLines != nil && !changedLines[tok.Line] {
				return
			}
			if maxPh == numValue {
				return
			}
			spanStart, spanEnd := baseOffset+tok.Start, baseOffset+tok.End
			switch {
			case numValue < maxPh:
				diags = append(diags, newDiag(config.RuleStringPlaceholders, SeverityWarning, line, false,
					i18n.MsgCAL050TooFewArgs, subject, maxPh, numValue).withSpan(spanStart, spanEnd))
			case maxPh == 0:
				diags = append(diags, newDiag(config.RuleStringPlaceholders, SeverityWarning, line, false,
					i18n.MsgCAL050NoPlaceholders, subject, numValue).withSpan(spanStart, spanEnd))
			default:
				diags = append(diags, newDiag(config.RuleStringPlaceholders, SeverityWarning, line, false,
					i18n.MsgCAL050TooManyArgs, subject, numValue, maxPh).withSpan(spanStart, spanEnd))
			}
		}

		arg0 := args[0]
		if codeIdxs := cal050CodeTokens(tokens, arg0.start, arg0.end); len(codeIdxs) == 1 {
			t := tokens[codeIdxs[0]]
			switch t.Kind {
			case cal.TokString:
				emit(cal050MaxPlaceholder(unquoteCALString(t.Text), fn == "STRSUBSTNO"), fn)
			case cal.TokIdent, cal.TokQuotedIdent:
				name := t.IdentName()
				if tc := cal050FindTextConst(localVars, osym, name); tc != nil {
					// Group language segments that have the exact same placeholder
					// mismatch (e.g. ENU and RUS both expecting %2 with 1 arg) into
					// a single diagnostic "(ENU, RUS)" to avoid duplicate MR comments
					// and Code Quality entries on the same line.
					var order []int
					langsByMaxPh := make(map[int][]string)
					for _, seg := range cal050ParseTextConst(tc.TypeText) {
						maxPh := cal050MaxPlaceholder(seg.value, fn == "STRSUBSTNO")
						if maxPh == numValue {
							continue
						}
						if _, seen := langsByMaxPh[maxPh]; !seen {
							order = append(order, maxPh)
						}
						langsByMaxPh[maxPh] = append(langsByMaxPh[maxPh], seg.lang)
					}
					for _, maxPh := range order {
						langs := strings.Join(langsByMaxPh[maxPh], ", ")
						emit(maxPh, fmt.Sprintf("%s TextConst %s (%s)", fn, name, langs))
					}
				}
			}
		}
		// Any other format expression (Text variable, call, concatenation):
		// skipped silently.
	}

	return diags
}

// cal050MatchParen returns the index of the ')' matching the '(' at lpIdx, or -1.
func cal050MatchParen(tokens []cal.Token, lpIdx int) int {
	depth := 0
	for i := lpIdx; i < len(tokens); i++ {
		switch tokens[i].Kind {
		case cal.TokLParen:
			depth++
		case cal.TokRParen:
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

// cal050Arg is one top-level argument span [start, end) of token indexes.
type cal050Arg struct {
	start int
	end   int
}

// cal050SplitArgs splits the argument list inside the call parens at
// ( ) [ ] { }-depth 0 into top-level arguments. An empty list yields no args.
func cal050SplitArgs(tokens []cal.Token, lpIdx, rpIdx int) []cal050Arg {
	var args []cal050Arg
	depth := 0
	argStart := -1
	for i := lpIdx + 1; i < rpIdx; i++ {
		switch tokens[i].Kind {
		case cal.TokLParen, cal.TokLBracket:
			depth++
		case cal.TokRParen, cal.TokRBracket:
			depth--
		case cal.TokComma:
			if depth == 0 {
				if argStart != -1 {
					args = append(args, cal050Arg{argStart, i})
				} else {
					args = append(args, cal050Arg{i, i})
				}
				argStart = -1
				continue
			}
		}
		if depth == 0 && argStart == -1 && !tokens[i].IsTrivia() {
			argStart = i
		}
	}
	if argStart != -1 {
		args = append(args, cal050Arg{argStart, rpIdx})
	}
	return args
}

// cal050CodeTokens returns the indexes of non-trivia tokens inside [start, end).
func cal050CodeTokens(tokens []cal.Token, start, end int) []int {
	var res []int
	for i := start; i < end && i < len(tokens); i++ {
		if !tokens[i].IsTrivia() {
			res = append(res, i)
		}
	}
	return res
}

// cal050FindTextConst resolves an identifier to a TextConst variable declaration:
// procedure-local VAR first, then object-global VAR. Returns nil when the name is
// not declared or declared with another type.
func cal050FindTextConst(localVars *cal.VarSection, osym *objectSymbols, name string) *cal.VarDecl {
	lower := strings.ToLower(name)
	if localVars != nil {
		for _, v := range localVars.Decls {
			if strings.ToLower(v.Name) == lower {
				if v.IsTextConst {
					return v
				}
				return nil
			}
		}
	}
	if osym != nil {
		if v := osym.globals[lower]; v != nil && v.IsTextConst {
			return v
		}
	}
	return nil
}

// cal050MaxPlaceholder returns the highest %N placeholder index in the text
// (0 when there are none). fixedWidth also counts #N fixed-width fields, which
// only STRSUBSTNO supports.
func cal050MaxPlaceholder(text string, fixedWidth bool) int {
	maxPh := cal050MaxIndex(cal050PlaceholderRe, text)
	if fixedWidth {
		maxPh = max(maxPh, cal050MaxIndex(cal050FixedWidthRe, text))
	}
	return maxPh
}

// cal050MaxIndex returns the highest argument number captured by group 1 of re
// (0 when there are no matches).
func cal050MaxIndex(re *regexp.Regexp, text string) int {
	maxPh := 0
	for _, m := range re.FindAllStringSubmatch(text, -1) {
		if n, err := strconv.Atoi(m[1]); err == nil && n > maxPh {
			maxPh = n
		}
	}
	return maxPh
}

// cal050ParseTextConst parses the multilingual body of a TextConst declaration
// type ('ENU=...;RUS="..."'; the outer C/AL single-quoted literal) into
// (language, text) pairs. ';' splits outside double quotes, outer "..." is
// unquoted with "" -> ", '@@@' comment segments and malformed segments are
// skipped.
func cal050ParseTextConst(typeText string) []cal050LangText {
	first := strings.IndexByte(typeText, '\'')
	last := strings.LastIndexByte(typeText, '\'')
	if first < 0 || last <= first {
		return nil
	}
	inner := strings.ReplaceAll(typeText[first+1:last], "''", "'")

	var res []cal050LangText
	for _, seg := range cal050SplitSegments(inner) {
		seg = strings.TrimSpace(seg)
		if seg == "" || strings.HasPrefix(seg, "@@@") {
			continue
		}
		eq := strings.IndexByte(seg, '=')
		if eq <= 0 {
			continue
		}
		lang := strings.TrimSpace(seg[:eq])
		if !cal050LangCodeRe.MatchString(lang) {
			continue
		}
		res = append(res, cal050LangText{
			lang:  strings.ToUpper(lang),
			value: cal050UnquoteDouble(strings.TrimSpace(seg[eq+1:])),
		})
	}
	return res
}

// cal050SplitSegments splits on ';' outside double-quoted regions (" doubled
// inside quotes escapes a literal quote).
func cal050SplitSegments(s string) []string {
	var segs []string
	var cur strings.Builder
	inQuotes := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '"' {
			if inQuotes && i+1 < len(s) && s[i+1] == '"' {
				cur.WriteString(`""`)
				i++
				continue
			}
			inQuotes = !inQuotes
			cur.WriteByte(c)
			continue
		}
		if c == ';' && !inQuotes {
			segs = append(segs, cur.String())
			cur.Reset()
			continue
		}
		cur.WriteByte(c)
	}
	segs = append(segs, cur.String())
	return segs
}

// cal050UnquoteDouble removes the outer double quotes of a TextConst segment
// value, unescaping "" to ".
func cal050UnquoteDouble(v string) string {
	if len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"' {
		return strings.ReplaceAll(v[1:len(v)-1], `""`, `"`)
	}
	return v
}
