package rules

import (
	"strings"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/objectfile"
)

// CAL053 (AL LC0008 port): SETRANGE expects plain values; C/AL filter
// expression operators ('..' range, '*' wildcard, '|' OR, '&' AND, '<'/'>'
// comparison family, leading '@' case-insensitive prefix) silently break the
// range semantics and require SETFILTER instead. Check-only rule: it never
// modifies file bytes, only reports SeverityWarning diagnostics on the
// SETRANGE call line.

// filterExprOperator returns the first C/AL filter-expression operator present
// in a SETRANGE string value ("" when the value is a plain filter-free value).
// Comparison operators are reported in their most concrete form ('<>', '<=',
// '>=' before bare '<' / '>'). A leading '@' (case-insensitive prefix) counts;
// '@' inside the value (e.g. an e-mail address) does not.
func filterExprOperator(val string) string {
	for _, op := range []string{"..", "*", "|", "&", "<>", "<=", ">=", "<", ">"} {
		if strings.Contains(val, op) {
			return op
		}
	}
	if strings.HasPrefix(val, "@") {
		return "@"
	}
	return ""
}

// runSetRangeFilterCheck is the final read-only pass (Pass 10) companion of
// runOverlongLineCheck: it inspects all embedded triggers and CODE procedures
// of the fully transformed file for SETRANGE calls whose FromValue/ToValue
// arguments (indices 1 and 2, never arg 0 = the field) contain filter
// operators (AL LC0008). fscope is respected exactly like runOverlongLineCheck.
func runSetRangeFilterCheck(obj *objectfile.ObjectFile, cfg *config.Config, fscope *diffscope.FileScope) []Diagnostic {
	return runSetRangeFilterCheckWithCache(obj, cfg, fscope, nil)
}

func runSetRangeFilterCheckWithCache(obj *objectfile.ObjectFile, cfg *config.Config, fscope *diffscope.FileScope, cache *unitBodyCache) []Diagnostic {
	if !cfg.IsRuleEnabled(config.RuleSetRangeFilter) {
		return nil
	}
	var cs *cal.CodeSection
	if obj.Code != nil {
		cs = obj.CodeSection()
	}
	osym := cache.symbolsFor(obj, cs)
	var diags []Diagnostic

	// Embedded triggers: body slice start computed identically to runOverlongLineCheck.
	for ti, tr := range obj.Triggers {
		us := fscope.TriggerScope(tr)
		if us.Mode == diffscope.ModeSkip {
			continue
		}
		td := obj.ParseTrigger(tr)
		bodySliceStart, bodyEnd := triggerBodySpan(tr, td)
		if bodySliceStart < 0 || bodyEnd <= bodySliceStart {
			continue
		}
		body := tr.Raw[bodySliceStart:bodyEnd]
		if !containsFoldASCIIWord(body, "setrange") {
			continue
		}
		var changedLines map[int]bool
		if us.Mode == diffscope.ModePartial {
			changedLines = us.ChangedBodyLines(body)
		}
		scope := cache.scopeForUnit(obj, unitTrigger, ti, nil, nil, td.LocalVars, osym)
		diags = append(diags, checkSetRangeFiltersInBodyWithCache(body, obj, tr.StartOffset+bodySliceStart, changedLines, scope, osym, cache, unitTrigger, ti)...)
	}

	// CODE procedures.
	if cs != nil {
		for pi, proc := range cs.Procedures {
			us := fscope.ProcScope(proc)
			if us.Mode == diffscope.ModeSkip {
				continue
			}
			bodyLineStart, bodyEnd := procBodySpan(obj.Code.Raw, proc)
			if bodyLineStart < 0 || bodyEnd <= bodyLineStart {
				continue
			}
			body := obj.Code.Raw[bodyLineStart:bodyEnd]
			if !containsFoldASCIIWord(body, "setrange") {
				continue
			}
			var changedLines map[int]bool
			if us.Mode == diffscope.ModePartial {
				changedLines = us.ChangedBodyLines(body)
			}
			scope := cache.scopeForUnit(obj, unitProcedure, pi, proc.Params, proc.ReturnVar, proc.LocalVars, osym)
			diags = append(diags, checkSetRangeFiltersInBodyWithCache(body, obj, obj.Code.StartOffset+bodyLineStart, changedLines, scope, osym, cache, unitProcedure, pi)...)
		}
	}

	return diags
}

// checkSetRangeFiltersInBody scans one code body (lexed with offsets relative
// to the body slice) and reports CAL053 diagnostics on SETRANGE call lines.
// changedLines (nil = everything eligible) restricts reporting to lines
// changed in diff ModePartial units, keyed by 1-based body-relative lines.
func checkSetRangeFiltersInBody(body string, obj *objectfile.ObjectFile, fileBaseOffset int, changedLines map[int]bool, scope *localScope, osym *objectSymbols) []Diagnostic {
	return checkSetRangeFiltersInBodyWithCache(body, obj, fileBaseOffset, changedLines, scope, osym, nil, 0, 0)
}

func checkSetRangeFiltersInBodyWithCache(body string, obj *objectfile.ObjectFile, fileBaseOffset int, changedLines map[int]bool, scope *localScope, osym *objectSymbols, cache *unitBodyCache, kind unitKind, index int) []Diagnostic {
	// CAL053 can only trigger on a SETRANGE call; skip lexing bodies without one.
	if !containsFoldASCIIWord(body, "setrange") {
		return nil
	}
	var tokens []cal.Token
	if cache != nil {
		tokens = cache.tokensForUnit(obj, kind, index, body)
	} else {
		tokens = cal.Lex(body)
	}
	var diags []Diagnostic

	for i := range tokens {
		tok := tokens[i]
		if tok.Kind != cal.TokIdent || !strings.EqualFold(tok.Text, "SETRANGE") {
			continue
		}
		if !setRangeReceiverIsFilterable(tokens, i, scope, osym) {
			continue
		}
		lpIdx := cal.NextCode(tokens, i+1)
		if lpIdx == -1 || tokens[lpIdx].Kind != cal.TokLParen {
			continue
		}
		rpIdx := matchCloseParen(tokens, lpIdx)
		if rpIdx <= lpIdx {
			continue
		}
		if changedLines != nil && !changedLines[tok.Line] {
			continue
		}
		args := topLevelArgRanges(tokens, lpIdx, rpIdx)
		// Arg 0 is the field; only FromValue (1) and ToValue (2) carry filters.
		for argIdx := 1; argIdx <= 2 && argIdx < len(args); argIdx++ {
			op := setRangeArgFilterOperator(tokens, args[argIdx][0], args[argIdx][1])
			if op == "" {
				continue
			}
			diags = append(diags, newDiag(config.RuleSetRangeFilter, SeverityWarning,
				obj.LineOfOffset(fileBaseOffset+tok.Start), false, i18n.MsgCAL053FilterOperator, op).
				withSpan(fileBaseOffset+tok.Start, fileBaseOffset+tok.End))
			break
		}
	}
	return diags
}

// setRangeReceiverIsFilterable reports whether the SETRANGE call at tokIdx
// targets a filterable receiver: unqualified SETRANGE(...) implicitly acts on
// the current record, and qualified calls must resolve to a Record / Query /
// FieldRef value. Known non-filterable receivers (DotNet / Automation / OCX
// interop, other typed variables, unknown chained members rooted in interop)
// are never flagged.
func setRangeReceiverIsFilterable(tokens []cal.Token, tokIdx int, scope *localScope, osym *objectSymbols) bool {
	prev := cal.PrevCode(tokens, tokIdx-1)
	if prev == -1 || (tokens[prev].Kind != cal.TokDot && tokens[prev].Kind != cal.TokScope) {
		return true
	}
	recvIdx := cal.PrevCode(tokens, prev-1)
	if recvIdx == -1 {
		return false
	}
	if baseType, _, ok := directReceiverInfo(tokens, recvIdx, scope, osym); ok {
		switch strings.ToLower(baseType) {
		case "record", "query", "fieldref":
			return true
		default:
			return false
		}
	}
	if vd := chainRootVar(tokens, recvIdx, scope); vd != nil && isInteropVarDecl(vd) {
		return false
	}
	if rootIdx := chainRootIdx(tokens, recvIdx); rootIdx >= 0 && rootIdx < len(tokens) {
		switch strings.ToLower(tokens[rootIdx].Text) {
		case "dotnet", "automation", "ocx":
			return false
		}
	}
	return true
}

// topLevelArgRanges returns [start, end) token-index ranges of the
// comma-separated arguments inside the call parentheses (lpIdx, rpIdx).
func topLevelArgRanges(tokens []cal.Token, lpIdx, rpIdx int) [][2]int {
	var args [][2]int
	depth := 0
	start := lpIdx + 1
	for i := lpIdx + 1; i < rpIdx; i++ {
		switch tokens[i].Kind {
		case cal.TokLParen, cal.TokLBracket:
			depth++
		case cal.TokRParen, cal.TokRBracket:
			depth--
		case cal.TokComma:
			if depth == 0 {
				args = append(args, [2]int{start, i})
				start = i + 1
			}
		}
	}
	return append(args, [2]int{start, rpIdx})
}

// setRangeArgFilterOperator returns the first filter operator found in a
// SETRANGE value argument: either a plain string literal or a string-literal
// operand of a top-level '+' concatenation (e.g. '*' + SearchText + '*').
// Returns "" when the argument carries no detectable filter expression.
func setRangeArgFilterOperator(tokens []cal.Token, start, end int) string {
	checkSegment := func(s, e int) string {
		first := cal.NextCode(tokens, s)
		if first == -1 || first >= e {
			return ""
		}
		last := cal.PrevCode(tokens, e-1)
		if last != first || tokens[first].Kind != cal.TokString {
			return ""
		}
		return filterExprOperator(unquoteCALString(tokens[first].Text))
	}

	depth := 0
	segStart := start
	for i := start; i < end; i++ {
		switch tokens[i].Kind {
		case cal.TokLParen, cal.TokLBracket:
			depth++
		case cal.TokRParen, cal.TokRBracket:
			depth--
		case cal.TokPlus:
			if depth == 0 {
				if op := checkSegment(segStart, i); op != "" {
					return op
				}
				segStart = i + 1
			}
		}
	}
	return checkSegment(segStart, end)
}
