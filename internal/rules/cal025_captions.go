package rules

import (
	"strings"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/objectfile"
)

// ruleCodeCAL025 is the local rule code. The engine wiring replaces it with
// config.RuleFieldCaption.
const ruleCodeCAL025 = "CAL025"

// CAL025 (AL AA0448, opt-in autoFix): an immediate substitution argument of the
// built-in ERROR / MESSAGE (arguments after the format) or CONFIRM (arguments
// after the format and the default answer) that is a FIELDNAME / TABLENAME call
// shows the technical name instead of the localized caption:
//
//	ERROR(RequiredErr, CustomerL.FIELDNAME(Name)) -> ERROR(RequiredErr, CustomerL.FIELDCAPTION(Name))
//	MESSAGE(InfoMsg, CustomerL.TABLENAME())       -> MESSAGE(InfoMsg, CustomerL.TABLECAPTION())
//
// Only the method identifier token is replaced; the receiver, parentheses,
// quotes and spacing are kept. The whole argument must be the call, so nested
// calls (UPPERCASE, STRSUBSTNO, concatenation) are never touched. The format
// argument and CONFIRM's default answer are never inspected. Only a confirmed
// Record receiver (a variable, DataItem, or implicit Rec/xRec) qualifies, and an
// unqualified call qualifies only in a Table or Page with an implicit record.
// Calls inside an active WITH, member calls, shadowed names and target tables
// whose schema declares a procedure with the same name are skipped. In
// diffscope.ModePartial only calls on changed lines are eligible.
//
// With fix == false the rule reports warnings only. With fix == true it returns
// the SpanEdits and SeverityInfo diagnostics with Fixed == true.
func fixMessageCaptions(b *recordBodyAnalysis, fix bool) ([]objectfile.SpanEdit, []Diagnostic) {
	return fixMessageCaptionsMode(b, fix, false)
}

// fixMessageCaptionsAnalyze is the read-only ModeAnalyze variant of CAL025.
func fixMessageCaptionsAnalyze(b *recordBodyAnalysis, fix bool) []Diagnostic {
	_, diags := fixMessageCaptionsMode(b, fix, true)
	return diags
}

// runMessageCaptionsRule runs CAL025 over every analysed body of obj.
func runMessageCaptionsRule(obj *objectfile.ObjectFile, cfg *config.Config, ws *objectfile.WorkspaceIndex, fscope *diffscope.FileScope, autoFix bool) ([]objectfile.SpanEdit, []Diagnostic) {
	if obj == nil {
		return nil, nil
	}
	bodies := analyzeRecordBodies(obj, ws, fscope)
	edits, diags := bodies.apply(func(b *recordBodyAnalysis) ([]objectfile.SpanEdit, []Diagnostic) {
		return fixMessageCaptions(b, autoFix)
	})
	return sortAndFilterSpanEdits(edits), diags
}

func fixMessageCaptionsMode(b *recordBodyAnalysis, fix, analyze bool) ([]objectfile.SpanEdit, []Diagnostic) {
	if b == nil || b.obj == nil || b.scope == nil {
		return nil, nil
	}
	tokens, scope := b.tokens, b.scope
	var edits []objectfile.SpanEdit
	var diags []Diagnostic
	for i := range tokens {
		tok := &tokens[i]
		if tok.Kind != cal.TokIdent {
			continue
		}
		builtin := strings.ToLower(tok.Text)
		firstArg := 1
		switch builtin {
		case "error", "message":
		case "confirm":
			firstArg = 2
		default:
			continue
		}
		if withContextAt(b.withContexts, i).active || isMemberAccess(tokens, i) || scope.knownName(builtin) {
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
		args := topLevelArgRanges(tokens, lpIdx, rpIdx)
		for k := firstArg; k < len(args); k++ {
			call, ok := matchCaptionArg(b, args[k][0], args[k][1])
			if !ok {
				continue
			}
			method := tokens[call.method]
			if !recordLineChanged(b, method.Line) {
				continue
			}
			recv := recordCallReceiver{}
			if call.recv >= 0 {
				recv = recordCallReceiver{name: tokens[call.recv].IdentName(), qualified: true}
			}
			label := recordCallLabel(recv, call.name)
			problemKey, fixedKey, replacement := captionMessageKeys(call.name)
			line := b.obj.LineOfOffset(b.offset + method.Start)
			start, end := b.offset+method.Start, b.offset+method.End
			if !fix {
				diags = append(diags, newDiag(ruleCodeCAL025, SeverityWarning, line, false, problemKey, label).
					withSpan(start, end))
				continue
			}
			edit := objectfile.SpanEdit{Start: start, End: end, NewText: replacement}
			edits = append(edits, edit)
			d := newDiag(ruleCodeCAL025, SeverityInfo, line, true, fixedKey, label).
				withProblem(problemKey, label).withSpan(start, end)
			if analyze {
				d = attachDiagnosticFix(d, "Replace "+call.name+" with "+replacement,
					TextEdit{Start: edit.Start, End: edit.End, NewText: edit.NewText})
			}
			diags = append(diags, d)
		}
	}
	return edits, diags
}

// captionCall is a FIELDNAME / TABLENAME argument that passed the shape and
// receiver checks. recv is the receiver token index, or -1 for the implicit Rec.
type captionCall struct {
	method int
	recv   int
	name   string // upper-case FIELDNAME or TABLENAME
}

// matchCaptionArg matches the argument token range [start, end) against
// <Recv>.FIELDNAME(Field), <Recv>.TABLENAME[()], or the same methods without a
// receiver. Trailing tokens, nested calls, chained receivers and call results
// do not match.
func matchCaptionArg(b *recordBodyAnalysis, start, end int) (captionCall, bool) {
	tokens := b.tokens
	first := cal.NextCode(tokens, start)
	if first == -1 || first >= end {
		return captionCall{}, false
	}
	recv, method := -1, first
	if dot := cal.NextCode(tokens, first+1); dot != -1 && dot < end && tokens[dot].Kind == cal.TokDot {
		if tokens[first].Kind != cal.TokIdent && tokens[first].Kind != cal.TokQuotedIdent {
			return captionCall{}, false
		}
		recv = first
		method = cal.NextCode(tokens, dot+1)
		if method == -1 || method >= end {
			return captionCall{}, false
		}
	}
	if tokens[method].Kind != cal.TokIdent {
		return captionCall{}, false
	}
	name := strings.ToUpper(tokens[method].Text)
	if name != "FIELDNAME" && name != "TABLENAME" {
		return captionCall{}, false
	}
	last := method
	if lp := cal.NextCode(tokens, method+1); lp != -1 && lp < end && tokens[lp].Kind == cal.TokLParen {
		rp := matchCloseParen(tokens, lp)
		if rp <= lp || rp >= end {
			return captionCall{}, false
		}
		inner := topLevelArgRanges(tokens, lp, rp)
		if name == "FIELDNAME" && (len(inner) != 1 || !hasCodeToken(tokens, inner[0][0], inner[0][1])) {
			return captionCall{}, false
		}
		if name == "TABLENAME" && hasCodeToken(tokens, lp+1, rp) {
			return captionCall{}, false
		}
		last = rp
	} else if name == "FIELDNAME" {
		return captionCall{}, false
	}
	if lastCodeIdx(tokens, last+1, end) != -1 {
		return captionCall{}, false
	}

	lower := strings.ToLower(name)
	var table int
	if recv >= 0 {
		t, ok := captionRecordTable(b, recv)
		if !ok {
			return captionCall{}, false
		}
		table = t
	} else {
		if withContextAt(b.withContexts, method).active || b.scope.knownName(lower) {
			return captionCall{}, false
		}
		table = captionImplicitRecTable(b.obj)
		if table == 0 {
			return captionCall{}, false
		}
	}
	if captionTableDeclaresProc(b, table, lower) {
		return captionCall{}, false
	}
	return captionCall{method: method, recv: recv, name: name}, true
}

// captionRecordTable confirms that the receiver token is a Record and returns
// its table ID (0 when unknown). Rec and xRec resolve to the implicit table.
func captionRecordTable(b *recordBodyAnalysis, recv int) (int, bool) {
	tok := b.tokens[recv]
	base, id, ok := directReceiverInfo(b.tokens, recv, b.scope, b.scope.osym)
	if !ok || !strings.EqualFold(base, "Record") {
		return 0, false
	}
	lower := strings.ToLower(tok.IdentName())
	if tok.Kind == cal.TokIdent && (lower == "rec" || lower == "xrec") && !b.scope.knownName(lower) {
		implicit := captionImplicitRecTable(b.obj)
		return implicit, implicit > 0
	}
	return id, true
}

// captionImplicitRecTable returns the table of the implicit Rec of a Table
// (itself) or a Page (its SourceTable), or 0 when the object has none.
func captionImplicitRecTable(obj *objectfile.ObjectFile) int {
	switch {
	case strings.EqualFold(obj.ObjectType, "Table"):
		return obj.ObjectID
	case strings.EqualFold(obj.ObjectType, "Page"):
		return obj.SourceTable
	}
	return 0
}

// captionTableDeclaresProc reports whether the table declares a user-defined
// procedure with the lowercased name. Unknown schemas declare nothing. The
// current object's own procedures, including LOCAL ones, count when it is the
// table.
func captionTableDeclaresProc(b *recordBodyAnalysis, tableID int, lower string) bool {
	if lookupTableSchema(b.obj, b.ws, tableID).HasProc(lower) {
		return true
	}
	if strings.EqualFold(b.obj.ObjectType, "Table") && (tableID == 0 || tableID == b.obj.ObjectID) && b.scope.osym != nil {
		_, ok := b.scope.osym.procs[lower]
		return ok
	}
	return false
}

// captionMessageKeys returns the warning key, the fixed key and the replacement
// method name for a matched FIELDNAME or TABLENAME call.
func captionMessageKeys(name string) (problemKey, fixedKey, replacement string) {
	if name == "FIELDNAME" {
		return i18n.MsgCAL025FieldName, i18n.MsgCAL025FieldNameFixed, "FIELDCAPTION"
	}
	return i18n.MsgCAL025TableName, i18n.MsgCAL025TableNameFixed, "TABLECAPTION"
}
