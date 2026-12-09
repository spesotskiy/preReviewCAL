package rules

import (
	"fmt"
	"strings"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/objectfile"
)

// runCalcDateFormulaCheck implements CAL051 (AL AA0462, check-only): every
// unqualified builtin CALCDATE(dateExpr [, refDate]) call in embedded triggers
// and CODE procedures must use a date formula whose tokens are enclosed in
// <...> angle brackets:
//
//	CALCDATE('1M', RefDate)                  // НАРУШЕНИЕ -> CALCDATE('<1M>', RefDate)
//	CALCDATE('<1M>+<2D>', RefDate)           // OK
//	CALCDATE(STRSUBSTNO('+%1D', Days), RefDate)      // НАРУШЕНИЕ
//	CALCDATE(STRSUBSTNO('<+%1D>', Days), RefDate)    // OK
//	CALCDATE(FormulaTC, RefDate)             // TextConst values are checked per language
//	CALCDATE(FormulaDF, RefDate)             // OK: DateFormula / Text / expressions are never checked
//
// The pass runs read-only in engine Pass 10 on the final object, never emits
// span edits and reports exact 1-based output line numbers. diff scoping
// follows runOverlongLineCheck: ModeSkip units are skipped entirely, ModePartial
// units only report on lines present in us.ChangedBodyLines(body).
func runCalcDateFormulaCheck(obj *objectfile.ObjectFile, cfg *config.Config, fscope *diffscope.FileScope) []Diagnostic {
	if !cfg.IsRuleEnabled(config.RuleCalcDateFormula) {
		return nil
	}
	var cs *cal.CodeSection
	if obj.Code != nil {
		cs = cal.ParseCodeSection(obj.Code.Raw)
	}
	osym := buildObjectSymbols(obj, cs)
	var diags []Diagnostic

	// Embedded triggers: body slice computed identically to runOverlongLineCheck.
	for _, tr := range obj.Triggers {
		us := fscope.TriggerScope(tr)
		if us.Mode == diffscope.ModeSkip {
			continue
		}
		td := cal.ParseTrigger(tr.Raw)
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
		scope := buildLocalScope(nil, nil, td.LocalVars, osym)
		diags = append(diags, checkCalcDateFormulaBody(body, scope, obj, tr.StartOffset+bodySliceStart, changedLines)...)
	}

	// CODE procedures.
	if cs != nil {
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
			scope := buildLocalScope(proc.Params, proc.ReturnVar, proc.LocalVars, osym)
			diags = append(diags, checkCalcDateFormulaBody(body, scope, obj, obj.Code.StartOffset+bodyLineStart, changedLines)...)
		}
	}

	return diags
}

// checkCalcDateFormulaBody scans one code-unit body slice for unqualified
// CALCDATE calls with an invalid date-formula argument 0. fileBaseOffset maps
// body-relative byte offsets to file offsets; changedLines (non-nil in
// diff ModePartial) restricts reporting to diff-changed body lines.
func checkCalcDateFormulaBody(body string, scope *localScope, obj *objectfile.ObjectFile, fileBaseOffset int, changedLines map[int]bool) []Diagnostic {
	tokens := cal.Lex(body)
	var diags []Diagnostic
	for i := range tokens {
		tok := &tokens[i]
		if tok.Kind != cal.TokIdent || !strings.EqualFold(tok.Text, "CALCDATE") {
			continue
		}
		if isMemberAccess(tokens, i) {
			continue // Obj.CalcDate(...) is a user method, not the builtin
		}
		if scope.knownName("calcdate") {
			continue // shadowed by a declared variable
		}
		lpIdx := cal.NextCode(tokens, i+1)
		if lpIdx == -1 || tokens[lpIdx].Kind != cal.TokLParen {
			continue
		}
		rpIdx := matchCloseParen(tokens, lpIdx)
		if rpIdx <= lpIdx {
			continue
		}
		argStart, argEnd := firstArgBounds(tokens, lpIdx, rpIdx)
		msg := calcDateArg0Problem(tokens, argStart, argEnd, scope)
		if msg == "" {
			continue
		}
		if changedLines != nil && !changedLines[tok.Line] {
			continue
		}
		diags = append(diags, Diagnostic{
			Rule:     config.RuleCalcDateFormula,
			Severity: SeverityWarning,
			Line:     obj.LineOfOffset(fileBaseOffset + tok.Start),
			Message:  msg,
			Fixed:    false,
		})
	}
	return diags
}

// matchCloseParen returns the index of the TokRParen matching the '(' at lpIdx,
// or -1.
func matchCloseParen(tokens []cal.Token, lpIdx int) int {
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

// firstArgBounds returns the token-index range [start, end) of the first
// top-level argument inside the call whose '(' is at lpIdx and ')' is at rpIdx.
func firstArgBounds(tokens []cal.Token, lpIdx, rpIdx int) (int, int) {
	depth := 0
	for i := lpIdx + 1; i < rpIdx; i++ {
		switch tokens[i].Kind {
		case cal.TokLParen, cal.TokLBracket:
			depth++
		case cal.TokRParen, cal.TokRBracket:
			depth--
		case cal.TokComma:
			if depth == 0 {
				return lpIdx + 1, i
			}
		}
	}
	return lpIdx + 1, rpIdx
}

// calcDateArg0Problem inspects CALCDATE argument 0 tokens [start, end) and
// returns the warning message when the date formula is invalid ("" = OK):
// a plain string literal, a STRSUBSTNO(literal, ...) call or a TextConst
// variable are checked; DateFormula / other variables and expressions are
// always considered valid.
func calcDateArg0Problem(tokens []cal.Token, start, end int, scope *localScope) string {
	first := -1
	count := 0
	for i := start; i < end; i++ {
		if tokens[i].IsTrivia() {
			continue
		}
		if first == -1 {
			first = i
		}
		count++
	}
	if first == -1 {
		return ""
	}
	tok := tokens[first]

	switch {
	case tok.Kind == cal.TokString && count == 1:
		value := unquoteCALString(tok.Text)
		if calcDateFormulaViolates(value, false) {
			return fmt.Sprintf("CALCDATE date formula %s must be enclosed in angle brackets: CALCDATE('<%s>', ...) (AA0462)", tok.Text, value)
		}
		return ""

	case tok.Kind == cal.TokIdent && strings.EqualFold(tok.Text, "STRSUBSTNO") && count >= 1:
		// Only an unqualified STRSUBSTNO builtin with a string-literal format.
		if next := cal.NextCode(tokens, first+1); next != -1 && next < end && tokens[next].Kind == cal.TokLParen {
			if rp := matchCloseParen(tokens, next); rp > next && rp < end {
				fStart, fEnd := firstArgBounds(tokens, next, rp)
				if fIdx := cal.NextCode(tokens, fStart); fIdx != -1 && fIdx < fEnd &&
					tokens[fIdx].Kind == cal.TokString && lastCodeIdx(tokens, fIdx, fEnd) == fIdx {
					value := unquoteCALString(tokens[fIdx].Text)
					if calcDateFormulaViolates(value, true) {
						return fmt.Sprintf("CALCDATE(STRSUBSTNO(%s, ...)) date formula format must be enclosed in angle brackets: STRSUBSTNO('<...>', ...) (AA0462)", tokens[fIdx].Text)
					}
				}
			}
		}
		return ""

	case (tok.Kind == cal.TokIdent || tok.Kind == cal.TokQuotedIdent) && count == 1:
		if vd, ok := scope.vars[strings.ToLower(tok.IdentName())]; ok && vd != nil && vd.IsTextConst {
			for _, value := range textConstLanguageValues(vd.TypeText) {
				if value != "" && calcDateFormulaViolates(value, true) {
					return fmt.Sprintf("CALCDATE date formula TextConst '%s' language value %q must be enclosed in angle brackets: CALCDATE('<...>', ...) (AA0462)", vd.Name, value)
				}
			}
		}
		return ""

	default:
		// Any other expression (DateFormula / Text variable, concatenation,
		// function call, ...): never warn.
		return ""
	}
}

// lastCodeIdx returns the index of the last non-trivia token before end, or -1.
func lastCodeIdx(tokens []cal.Token, start, end int) int {
	last := -1
	for i := start; i < end; i++ {
		if !tokens[i].IsTrivia() {
			last = i
		}
	}
	return last
}

// calcDateFormulaViolates reports whether a CALCDATE date-formula string is not
// properly enclosed in <...> angle brackets (AL AA0462):
//   - an empty value is valid;
//   - any ASCII letter or digit outside a <...> pair is a violation (with
//     ignorePlaceholders, digits of %N STRSUBSTNO placeholders outside brackets
//     are tolerated);
//   - a non-empty value without any complete <...> pair is a violation.
func calcDateFormulaViolates(s string, ignorePlaceholders bool) bool {
	if s == "" {
		return false
	}
	paired := false
	inAngle := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '<':
			inAngle = true
		case c == '>':
			if inAngle {
				paired = true
			}
			inAngle = false
		case inAngle:
			// inside a <...> token: anything is allowed
		case (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z'):
			return true
		case c >= '0' && c <= '9':
			if ignorePlaceholders && i > 0 && s[i-1] == '%' {
				continue
			}
			return true
		}
	}
	return !paired
}

// textConstLanguageValues extracts the per-language values of a TextConst
// declaration type text, supporting both export forms:
//
//	TextConst 'ENU=<1M>;RUS=<1M>'
//	TextConst ENU='<1M>',RUS='<1M>'
//
// The '@@@' (system message) segment is skipped.
func textConstLanguageValues(typeText string) []string {
	var codes []cal.Token
	for _, t := range cal.Lex(typeText) {
		if !t.IsTrivia() {
			codes = append(codes, t)
		}
	}
	if len(codes) == 0 {
		return nil
	}
	i := 0
	if codes[0].Kind == cal.TokIdent && strings.EqualFold(codes[0].Text, "TextConst") {
		i = 1
	}
	// Whole-body single quoted literal: 'ENU=...;RUS=...'.
	if i < len(codes) && codes[i].Kind == cal.TokString {
		return textConstSegmentValues(unquoteCALString(codes[i].Text))
	}
	// Per-language form: LANG = '...' [,;] LANG = '...' ...
	var values []string
	for i+2 < len(codes) {
		if codes[i].Kind != cal.TokIdent && codes[i].Kind != cal.TokQuotedIdent {
			break
		}
		if codes[i+1].Kind != cal.TokEQ || codes[i+2].Kind != cal.TokString {
			break
		}
		lang := codes[i].IdentName()
		if lang != "@@@" {
			values = append(values, unquoteCALString(codes[i+2].Text))
		}
		i += 3
		if i < len(codes) && (codes[i].Kind == cal.TokComma || codes[i].Kind == cal.TokSemi) {
			i++
		}
	}
	return values
}

// textConstSegmentValues splits a TextConst body literal 'LANG=value;...' at
// semicolons outside double-quoted values, skips the '@@@' language segment and
// unquotes the remaining values.
func textConstSegmentValues(body string) []string {
	var values []string
	start := 0
	inQuotes := false
	for i := 0; i <= len(body); i++ {
		if i == len(body) || (body[i] == ';' && !inQuotes) {
			if seg := strings.TrimSpace(body[start:i]); seg != "" {
				if v, ok := textConstSegmentValue(seg); ok {
					values = append(values, v)
				}
			}
			start = i + 1
			continue
		}
		if body[i] == '"' {
			inQuotes = !inQuotes
		}
	}
	return values
}

// textConstSegmentValue parses one "LANG=value" segment; ok=false for the
// '@@@' system segment and for segments without '='.
func textConstSegmentValue(seg string) (string, bool) {
	eq := strings.IndexByte(seg, '=')
	if eq < 0 {
		return "", false
	}
	lang := strings.TrimSpace(seg[:eq])
	if lang == "@@@" {
		return "", false
	}
	v := strings.TrimSpace(seg[eq+1:])
	if len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"' {
		v = strings.ReplaceAll(v[1:len(v)-1], `""`, `"`)
	}
	return v, true
}
