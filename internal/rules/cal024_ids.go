package rules

import (
	"strconv"
	"strings"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/config"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/objectfile"
)

// CAL024 (AL LC0012, auto-fixable): a numeric object ID passed to a static
// object builtin is replaced by the named object reference:
//
//	CODEUNIT.RUN(80, Rec)          -> CODEUNIT.RUN(CODEUNIT::"Sales-Post", Rec)
//	PAGE.RUNMODAL(21)              -> PAGE.RUNMODAL(PAGE::"Customer Card")
//	REPORT.RUN(206)                -> REPORT.RUN(REPORT::"Sales Report")
//	XMLPORT.RUN(5010)              -> XMLPORT.RUN(XMLPORT::"Export Data")
//	RecordRef.OPEN(18)             -> RecordRef.OPEN(DATABASE::Customer)
//
// The ID must be a plain positive integer literal as the first argument, the
// receiver must be the unshadowed builtin keyword (or a variable declared as
// RecordRef for OPEN), and the name must resolve to exactly one object: the
// object being checked, or the workspace index entry for that type and ID.
// Names that are not plain identifiers are double-quoted. Only the number token
// is replaced, so the rest of the call stays byte-identical.
func fixObjectIDs(b *recordBodyAnalysis, fix bool) ([]objectfile.SpanEdit, []Diagnostic) {
	return fixObjectIDsMode(b, fix, false)
}

// fixObjectIDsAnalyze is the read-only ModeAnalyze variant of CAL024.
func fixObjectIDsAnalyze(b *recordBodyAnalysis, fix bool) []Diagnostic {
	_, diags := fixObjectIDsMode(b, fix, true)
	return diags
}

func fixObjectIDsMode(b *recordBodyAnalysis, fix bool, analyze bool) ([]objectfile.SpanEdit, []Diagnostic) {
	obj, ws, tokens, scope, osym := b.obj, b.ws, b.tokens, b.scope, b.scope.osym
	var edits []objectfile.SpanEdit
	var diags []Diagnostic

	for i := range tokens {
		recv := &tokens[i]
		if recv.Kind != cal.TokIdent || isMemberAccess(tokens, i) || withContextAt(b.withContexts, i).active {
			continue
		}
		dot := cal.NextCode(tokens, i+1)
		if dot == -1 || tokens[dot].Kind != cal.TokDot {
			continue
		}
		meth := cal.NextCode(tokens, dot+1)
		if meth == -1 || tokens[meth].Kind != cal.TokIdent {
			continue
		}
		lpIdx := cal.NextCode(tokens, meth+1)
		if lpIdx == -1 || tokens[lpIdx].Kind != cal.TokLParen {
			continue
		}
		rpIdx := matchCloseParen(tokens, lpIdx)
		if rpIdx <= lpIdx {
			continue
		}
		objType, keyword, ok := cal024Target(tokens, i, meth, scope, osym)
		if !ok {
			continue
		}
		firstArg := topLevelArgRanges(tokens, lpIdx, rpIdx)[0]
		numIdx := singleCodeIdx(tokens, firstArg[0], firstArg[1])
		if numIdx == -1 || tokens[numIdx].Kind != cal.TokNumber {
			continue
		}
		id, ok := cal024ExactID(tokens[numIdx].Text)
		if !ok || (b.changedLines != nil && !b.changedLines[tokens[numIdx].Line]) {
			continue
		}
		name := cal024ObjectName(obj, ws, objType, id)
		if name == "" {
			continue
		}
		ref := keyword + "::" + cal024ObjectRef(name)
		num := tokens[numIdx]
		line := obj.LineOfOffset(b.offset + num.Start)
		args := []any{id, recv.Text, tokens[meth].Text, ref}

		if fix {
			edits = append(edits, objectfile.SpanEdit{Start: b.offset + num.Start, End: b.offset + num.End, NewText: ref})
			d := newDiag(config.RuleObjectID, SeverityInfo, line, true, i18n.MsgCAL024ObjectIDFixed, args...).withProblem(i18n.MsgCAL024ObjectID, args...).
				withSpan(b.offset+num.Start, b.offset+num.End)
			if analyze {
				d = attachDiagnosticFix(d, "Replace numeric object ID with symbolic reference",
					TextEdit{Start: b.offset + num.Start, End: b.offset + num.End, NewText: ref})
			}
			diags = append(diags, d)
		} else {
			diags = append(diags, newDiag(config.RuleObjectID, SeverityWarning, line, false, i18n.MsgCAL024ObjectID, args...).
				withSpan(b.offset+num.Start, b.offset+num.End))
		}
	}
	return edits, diags
}

// cal024Target maps the call recv.method at token recvIdx to the object type of
// the referenced ID and to the C/AL keyword written before '::'. ok is false
// for every other receiver, including variables that merely share a builtin
// name and Codeunit/Page/Report variables whose RUN is an instance call.
func cal024Target(tokens []cal.Token, recvIdx, methIdx int, scope *localScope, osym *objectSymbols) (objType, keyword string, ok bool) {
	recv := tokens[recvIdx]
	method := strings.ToUpper(tokens[methIdx].Text)
	lower := strings.ToLower(recv.Text)
	if !scope.knownName(lower) {
		switch lower {
		case "codeunit":
			if method == "RUN" {
				return "Codeunit", "CODEUNIT", true
			}
		case "page":
			if method == "RUN" || method == "RUNMODAL" {
				return "Page", "PAGE", true
			}
		case "report":
			if method == "RUN" || method == "RUNMODAL" {
				return "Report", "REPORT", true
			}
		case "xmlport":
			if method == "RUN" {
				return "XMLport", "XMLPORT", true
			}
		}
	}
	if method == "OPEN" {
		if baseType, _, resolved := directReceiverInfo(tokens, recvIdx, scope, osym); resolved && strings.EqualFold(baseType, "RecordRef") {
			return "Table", "DATABASE", true
		}
	}
	return "", "", false
}

// cal024ExactID parses a token text that consists only of ASCII digits and is a
// positive integer.
func cal024ExactID(text string) (int, bool) {
	if text == "" {
		return 0, false
	}
	for i := 0; i < len(text); i++ {
		if text[i] < '0' || text[i] > '9' {
			return 0, false
		}
	}
	id, err := strconv.Atoi(text)
	return id, err == nil && id > 0
}

// cal024ObjectName resolves the name of objType ID from the object being
// checked or from the workspace index; "" when it cannot be resolved to a
// usable name.
func cal024ObjectName(obj *objectfile.ObjectFile, ws *objectfile.WorkspaceIndex, objType string, id int) string {
	ts := lookupObjectSchema(obj, ws, objType, id)
	if ts == nil || ts.TableID != id || !strings.EqualFold(ts.ObjectType, objType) || ws.AmbiguousID(objType, id) {
		return ""
	}
	name := ts.TableName
	if name == "" || strings.ContainsAny(name, "\"\r\n") {
		return ""
	}
	return name
}

// cal024ObjectRef returns the name as a C/AL identifier: plain ASCII identifiers
// stay bare, everything else is double-quoted.
func cal024ObjectRef(name string) string {
	if cal024PlainIdent(name) && !cal.IsStatementKeyword(name) && !cal.IsDeclKeyword(name) && !cal.IsGlobalBuiltin(name) {
		return name
	}
	return `"` + name + `"`
}

func cal024PlainIdent(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '_' || (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z'):
		case c >= '0' && c <= '9' && i > 0:
		default:
			return false
		}
	}
	return true
}
