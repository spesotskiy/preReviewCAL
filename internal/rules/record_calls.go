package rules

import (
	"strings"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/config"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/objectfile"
)

// CAL022 (AL LC0040): INSERT / MODIFY / DELETE / DELETEALL / MODIFYALL calls
// on a Record must state the RunTrigger parameter explicitly. When omitted,
// the auto-fix inserts FALSE (either as the sole argument or as the third
// MODIFYALL argument). With fix=false the same findings are reported as plain
// warnings without touching the file.
//
// CAL068 (AL LC0050): a literal SETFILTER filter expression that combines a
// placeholder (%N) with one of the wildcard/case operators '*', '?' or '@'
// silently behaves differently in NAV. Check-only warning.
//
// CAL071 (AL LC0078): an explicit RunTrigger=TRUE on the same Record methods
// for a confirmed TEMPORARY record runs table triggers for a temporary buffer.
// Check-only warning.
//
// Receiver resolution is deliberately conservative: only direct Record
// receivers (variables, DataItems, implicit Rec/xRec) and unqualified calls
// whose implicit record is unambiguous (single direct WITH target or the
// object's own implicit Rec) are considered. Chained/call-result receivers,
// DotNet/Automation/OCX/RecordRef/other types, shadowed method names, quoted
// method names, comments and strings are skipped.
// In diff ModePartial units only calls on changed lines are eligible.

// recordRunTriggerArity maps the five built-in Record methods to the number of
// arguments required before RunTrigger (0 for the four single-optional-arg
// methods, 2 for MODIFYALL(Field, Value [, RunTrigger])).
var recordRunTriggerArity = map[string]int{
	"INSERT":    0,
	"MODIFY":    0,
	"DELETE":    0,
	"DELETEALL": 0,
	"MODIFYALL": 2,
}

type recordCallReceiver struct {
	name      string
	qualified bool
	temp      bool
}

// resolveRecordCallReceiver resolves the receiver of the call whose method
// token is methodIdx. For qualified calls the direct receiver must resolve to
// a Record. For bare calls the method name must not be shadowed by a known
// declaration/field and the implicit record must be unambiguous: an active
// WITH with a single direct Record target, or the object's own implicit Rec.
func resolveRecordCallReceiver(b *recordBodyAnalysis, methodIdx int) (recordCallReceiver, bool) {
	if b == nil || b.obj == nil || b.scope == nil || methodIdx < 0 || methodIdx >= len(b.tokens) {
		return recordCallReceiver{}, false
	}
	tokens := b.tokens
	scope := b.scope
	osym := scope.osym
	if osym == nil {
		return recordCallReceiver{}, false
	}

	prev := cal.PrevCode(tokens, methodIdx-1)
	if prev != -1 && tokens[prev].Kind == cal.TokDot {
		recvIdx := cal.PrevCode(tokens, prev-1)
		if recvIdx == -1 {
			return recordCallReceiver{}, false
		}
		baseType, _, ok := directReceiverInfo(tokens, recvIdx, scope, osym)
		if !ok || !strings.EqualFold(baseType, "Record") {
			return recordCallReceiver{}, false
		}
		// Locate the root identifier of an optional indexer so the receiver
		// variable can be checked for TEMPORARY and Rec/xRec can be validated.
		rootIdx := recvIdx
		if tokens[rootIdx].Kind == cal.TokRBracket {
			lb := matchOpenBack(tokens, rootIdx, cal.TokLBracket, cal.TokRBracket)
			if lb < 0 {
				return recordCallReceiver{}, false
			}
			rootIdx = cal.PrevCode(tokens, lb-1)
			if rootIdx == -1 {
				return recordCallReceiver{}, false
			}
		}
		recvTok := tokens[rootIdx]
		if recvTok.Kind != cal.TokIdent && recvTok.Kind != cal.TokQuotedIdent {
			return recordCallReceiver{}, false
		}
		lower := strings.ToLower(recvTok.IdentName())
		if vd, isVar := scope.lookupVar(lower); isVar && vd != nil {
			if !strings.EqualFold(vd.BaseType, "Record") {
				return recordCallReceiver{}, false
			}
			return recordCallReceiver{name: recvTok.IdentName(), qualified: true, temp: vd.IsTemporary}, true
		}
		if _, isDataItem := osym.dataItems[lower]; isDataItem {
			return recordCallReceiver{name: recvTok.IdentName(), qualified: true}, true
		}
		if recvTok.Kind == cal.TokIdent {
			switch strings.ToUpper(recvTok.Text) {
			case "REC", "XREC":
				// The implicit Rec/xRec only exists when the object owns a record.
				if osym.hasOwnRec {
					return recordCallReceiver{name: recvTok.IdentName(), qualified: true}, true
				}
			}
		}
		return recordCallReceiver{}, false
	}
	if prev != -1 && tokens[prev].Kind == cal.TokScope {
		return recordCallReceiver{}, false
	}

	methodLower := strings.ToLower(tokens[methodIdx].IdentName())
	if scope.knownName(methodLower) {
		return recordCallReceiver{}, false // variable/procedure/field conflicts with builtin
	}
	ctx := withContextAt(b.withContexts, methodIdx)
	if ctx.active {
		if ctx.name == "" {
			return recordCallReceiver{}, false // unresolvable / ambiguous WITH target
		}
		var temp bool
		if vd, isVar := scope.lookupVar(strings.ToLower(ctx.name)); isVar && vd != nil {
			if !strings.EqualFold(vd.BaseType, "Record") {
				return recordCallReceiver{}, false
			}
			temp = vd.IsTemporary
		}
		return recordCallReceiver{name: ctx.name, temp: temp}, true
	}
	if osym.hasOwnRec {
		return recordCallReceiver{name: "Rec"}, true
	}
	return recordCallReceiver{}, false
}

func recordRunTriggerMethod(tok *cal.Token) (method string, requiredArgs int, ok bool) {
	if tok == nil || tok.Kind != cal.TokIdent {
		return "", 0, false
	}
	method = strings.ToUpper(tok.Text)
	requiredArgs, ok = recordRunTriggerArity[method]
	return method, requiredArgs, ok
}

func recordCallParens(tokens []cal.Token, methodIdx int) (lp, rp int, ok bool) {
	lp = cal.NextCode(tokens, methodIdx+1)
	if lp == -1 || tokens[lp].Kind != cal.TokLParen {
		return 0, 0, false
	}
	rp = matchCloseParen(tokens, lp)
	if rp <= lp {
		return 0, 0, false
	}
	return lp, rp, true
}

// recordCallArgs returns the non-empty top-level argument token ranges. ok is
// false for malformed calls with empty argument slots between commas (for
// example "M(,)" or "M(A, )"); a normally empty argument list returns
// (nil, true).
func recordCallArgs(tokens []cal.Token, lp, rp int) (args [][2]int, ok bool) {
	args = topLevelArgRanges(tokens, lp, rp)
	for _, r := range args {
		if first := cal.NextCode(tokens, r[0]); first < 0 || first >= r[1] {
			return nil, len(args) == 1
		}
	}
	return args, true
}

func recordLineChanged(b *recordBodyAnalysis, line int) bool {
	return b.changedLines == nil || b.changedLines[line]
}

func recordCallLabel(recv recordCallReceiver, method string) string {
	upper := strings.ToUpper(method) + "()"
	if recv.qualified {
		return recv.name + "." + upper
	}
	return upper
}

// fixRunTrigger implements CAL022 (AL LC0040). With fix=true it inserts FALSE
// for every Record INSERT/MODIFY/DELETE/DELETEALL call with no arguments and
// every MODIFYALL(Field, Value) call with two arguments, returning the edits
// together with SeverityInfo Fixed=true diagnostics. With fix=false it returns
// no edits and SeverityWarning Fixed=false diagnostics instead.
func fixRunTrigger(b *recordBodyAnalysis, fix bool) ([]objectfile.SpanEdit, []Diagnostic) {
	return fixRunTriggerMode(b, fix, false)
}

// fixRunTriggerAnalyze is the read-only ModeAnalyze variant of CAL022.
func fixRunTriggerAnalyze(b *recordBodyAnalysis, fix bool) []Diagnostic {
	_, diags := fixRunTriggerMode(b, fix, true)
	return diags
}

func fixRunTriggerMode(b *recordBodyAnalysis, fix bool, analyze bool) ([]objectfile.SpanEdit, []Diagnostic) {
	if b == nil || b.obj == nil {
		return nil, nil
	}
	tokens := b.tokens
	var edits []objectfile.SpanEdit
	var diags []Diagnostic
	for i := range tokens {
		tok := &tokens[i]
		method, requiredArgs, ok := recordRunTriggerMethod(tok)
		if !ok {
			continue
		}
		recv, ok := resolveRecordCallReceiver(b, i)
		if !ok || !recordLineChanged(b, tok.Line) {
			continue
		}
		var insert string
		var at int
		if lp, rp, parens := recordCallParens(tokens, i); parens {
			args, valid := recordCallArgs(tokens, lp, rp)
			if !valid || len(args) != requiredArgs || !recordLineChanged(b, tokens[rp].Line) {
				continue
			}
			insert, at = "FALSE", b.offset+tokens[rp].Start
			if requiredArgs > 0 {
				insert = ", FALSE"
			}
		} else {
			// Without CAL020, only a standalone statement is necessarily
			// a call rather than a field reference.
			if requiredArgs != 0 || !isStandaloneStatementCall(tokens, i, i) {
				continue
			}
			insert, at = "(FALSE)", b.offset+tok.End
		}
		line := b.obj.LineOfOffset(b.offset + tok.Start)
		label := recordCallLabel(recv, method)
		if !fix {
			diags = append(diags, newDiag(config.RuleRunTrigger, SeverityWarning, line, false,
				i18n.MsgCAL022RunTriggerMissing, label).
				withSpan(b.offset+tok.Start, b.offset+tok.End))
			continue
		}
		edits = append(edits, objectfile.SpanEdit{Start: at, End: at, NewText: insert})
		d := newDiag(config.RuleRunTrigger, SeverityInfo, line, true,
			i18n.MsgCAL022RunTriggerFixed, label).
			withSpan(b.offset+tok.Start, b.offset+tok.End)
		if analyze {
			d = attachDiagnosticFix(d, "Add explicit RunTrigger=FALSE",
				TextEdit{Start: at, End: at, NewText: insert})
		}
		diags = append(diags, d)
	}
	return sortAndFilterSpanEdits(edits), diags
}

// checkFilterMask implements CAL068 (AL LC0050): warn on a literal SETFILTER
// filter expression that contains both a %N placeholder and one of the
// operators '*', '?' or '@'.
func checkFilterMask(b *recordBodyAnalysis) []Diagnostic {
	if b == nil || b.obj == nil {
		return nil
	}
	tokens := b.tokens
	var diags []Diagnostic
	for i := range tokens {
		tok := &tokens[i]
		if tok.Kind != cal.TokIdent || !strings.EqualFold(tok.Text, "SETFILTER") {
			continue
		}
		lp, rp, ok := recordCallParens(tokens, i)
		if !ok {
			continue
		}
		if _, ok := resolveRecordCallReceiver(b, i); !ok {
			continue
		}
		args, argsOK := recordCallArgs(tokens, lp, rp)
		if !argsOK || len(args) < 3 {
			continue
		}
		start, end := args[1][0], args[1][1]
		first := cal.NextCode(tokens, start)
		if first == -1 || first >= end || tokens[first].Kind != cal.TokString {
			continue
		}
		if lastCodeIdx(tokens, first, end) != first {
			continue // not a single literal (concatenation, call, parentheses, ...)
		}
		op, placeholder, conflict := filterMaskConflict(unquoteCALString(tokens[first].Text))
		if !conflict {
			continue
		}
		if !recordLineChanged(b, tok.Line) {
			continue
		}
		line := b.obj.LineOfOffset(b.offset + tok.Start)
		diags = append(diags, newDiag(config.RuleFilterMask, SeverityWarning, line, false,
			i18n.MsgCAL068OperatorPlaceholder, op, placeholder).
			withSpan(b.offset+tok.Start, b.offset+tok.End))
	}
	return diags
}

// filterMaskConflict reports the first wildcard/case operator ('*', '?' or '@')
// and the first numeric placeholder (%N) of a literal filter expression.
func filterMaskConflict(lit string) (op, placeholder string, ok bool) {
	opIdx := strings.IndexAny(lit, "*?@")
	if opIdx < 0 {
		return "", "", false
	}
	placeholder = cal050PlaceholderRe.FindString(lit)
	return lit[opIdx : opIdx+1], placeholder, placeholder != ""
}

// checkTempTrigger implements CAL071 (AL LC0078): warn on explicit
// RunTrigger=TRUE for INSERT/MODIFY/DELETE/DELETEALL/MODIFYALL on a confirmed
// TEMPORARY Record receiver.
func checkTempTrigger(b *recordBodyAnalysis) []Diagnostic {
	if b == nil || b.obj == nil {
		return nil
	}
	tokens := b.tokens
	var diags []Diagnostic
	for i := range tokens {
		tok := &tokens[i]
		method, requiredArgs, ok := recordRunTriggerMethod(tok)
		if !ok {
			continue
		}
		lp, rp, ok := recordCallParens(tokens, i)
		if !ok {
			continue
		}
		recv, ok := resolveRecordCallReceiver(b, i)
		if !ok || !recv.temp {
			continue
		}
		args, argsOK := recordCallArgs(tokens, lp, rp)
		if !argsOK || len(args) != requiredArgs+1 {
			continue
		}
		start, end := args[requiredArgs][0], args[requiredArgs][1]
		first := cal.NextCode(tokens, start)
		if first == -1 || first >= end || tokens[first].Kind != cal.TokIdent || !strings.EqualFold(tokens[first].Text, "TRUE") {
			continue
		}
		if lastCodeIdx(tokens, first, end) != first {
			continue
		}
		if !recordLineChanged(b, tok.Line) {
			continue
		}
		line := b.obj.LineOfOffset(b.offset + tok.Start)
		diags = append(diags, newDiag(config.RuleTempTrigger, SeverityWarning, line, false,
			i18n.MsgCAL071TempRunTrigger, recv.name, recordCallLabel(recv, method)).
			withSpan(b.offset+tok.Start, b.offset+tok.End))
	}
	return diags
}
