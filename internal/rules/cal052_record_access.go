package rules

import (
	"fmt"
	"sort"
	"strings"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/objectfile"
)

// CAL052 (AA0181 + AA0233 + LC0081): check-only diagnostics for Record
// data-access patterns. It NEVER modifies file bytes: all diagnostics carry
// SeverityWarning with Fixed == false and are produced in Pass 10 on the
// fully transformed final file.
//
//   - AA0181: FINDSET() / FIND('-') / FIND('+') never followed by NEXT() on
//     the same record receiver in the unit (unless the record is passed to
//     another call or is a VAR parameter, where a callee may iterate it).
//   - AA0233: GET / FINDFIRST / FINDLAST used as the positioning call before
//     NEXT() (no intervening FINDSET / FIND('-') / FIND('+') / RESET).
//   - LC0081: record existence checks written as COUNT() compared with 0, or
//     FINDFIRST / FINDLAST / FIND('-') / FIND('+') on a local (non-VAR) Record
//     variable whose fields are never actually read in the unit: ISEMPTY()
//     should be used instead.

// cal052PureCheckMethods are Record members that only set filters/keys or
// position/measure the record without reading a field value: they never make
// the record "used" for LC0081 purposes.
var cal052PureCheckMethods = map[string]bool{
	"RESET":             true,
	"SETRANGE":          true,
	"SETFILTER":         true,
	"SETCURRENTKEY":     true,
	"SETVIEW":           true,
	"ASCENDING":         true,
	"FILTERGROUP":       true,
	"MARKEDONLY":        true,
	"FINDFIRST":         true,
	"FINDLAST":          true,
	"FINDSET":           true,
	"FIND":              true,
	"ISEMPTY":           true,
	"COUNT":             true,
	"COUNTAPPROX":       true,
	"LOCKTABLE":         true,
	"SETLOADFIELDS":     true,
	"SECURITYFILTERING": true,
	"CHANGECOMPANY":     true,
	"COPYFILTERS":       true,
}

// cal052UnqualifiedMethods are record positioning/navigation methods that, when
// written without a receiver inside an object owning an implicit Rec (Table /
// Page / SourceTable-linked object), act on that Rec.
var cal052UnqualifiedMethods = map[string]bool{
	"FINDSET":   true,
	"FINDFIRST": true,
	"FINDLAST":  true,
	"FIND":      true,
	"NEXT":      true,
	"GET":       true,
	"COUNT":     true,
}

type cal052Call struct {
	tokIdx int    // token index of the method name token
	desc   string // rendering for AA0181: "FINDSET()", "FIND('-')" ...
	method string // uppercase method word for LC0081 messages
}

type cal052Pos struct {
	tokIdx int
	method string // GET / FINDFIRST / FINDLAST / FINDSET / FIND
	warned bool
}

type cal052Recv struct {
	display     string
	findEvents  []cal052Call // FINDSET / FIND('-') / FIND('+') (AA0181)
	existEvents []cal052Call // positioning in boolean context (LC0081 case 3b)
	hasNext     bool
	lastPos     *cal052Pos // most recent positioning call (AA0233)
	passed      bool       // referenced as a whole-record call argument
	dataUsed    bool       // field access / write / copy / assignment
}

// runRecordAccessCheck is the read-only Pass 10 CAL052 check over obj (parsed
// from the final bytes). It mirrors runOverlongLineCheck's fscope handling:
// ModeSkip units are dropped entirely, ModePartial units only report on lines
// present in us.ChangedBodyLines(body).
func runRecordAccessCheck(obj *objectfile.ObjectFile, cfg *config.Config, fscope *diffscope.FileScope) []Diagnostic {
	if !cfg.IsRuleEnabled(config.RuleRecordAccess) {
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
			if ls := lineStartPos(tr.Raw, td.BodyStart); ls >= td.BodyStart {
				bodySliceStart = ls
			}
		}
		body := tr.Raw[bodySliceStart:td.BodyEnd]
		var changedLines map[int]bool
		if us.Mode == diffscope.ModePartial {
			changedLines = us.ChangedBodyLines(body)
		}
		diags = append(diags, checkRecordAccessUnit(
			body, obj, tr.StartOffset+bodySliceStart, changedLines,
			buildLocalScope(nil, nil, td.LocalVars, osym), osym,
			cal052DeclNames(td.LocalVars), nil,
		)...)
	}

	// CODE procedures.
	if obj.Code != nil && cs != nil {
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
			diags = append(diags, checkRecordAccessUnit(
				body, obj, obj.Code.StartOffset+bodyLineStart, changedLines,
				buildLocalScope(proc.Params, proc.ReturnVar, proc.LocalVars, osym), osym,
				cal052DeclNames(proc.LocalVars), cal052VarParamNames(proc.Params),
			)...)
		}
	}
	return diags
}

func cal052DeclNames(vs *cal.VarSection) map[string]bool {
	m := make(map[string]bool)
	if vs == nil {
		return m
	}
	for _, vd := range vs.Decls {
		if vd.Name != "" {
			m[strings.ToLower(vd.Name)] = true
		}
	}
	return m
}

func cal052VarParamNames(params []*cal.VarDecl) map[string]bool {
	m := make(map[string]bool)
	for _, p := range params {
		if p != nil && p.IsVarParam && p.Name != "" {
			m[strings.ToLower(p.Name)] = true
		}
	}
	return m
}

// cal052RecordReceiver resolves the token directly before a '.' to a Record
// receiver key. Only direct receivers are considered (directReceiverInfo
// refuses chains/call results), and bare Rec/xRec only when the object owns an
// implicit record.
func cal052RecordReceiver(tokens []cal.Token, i int, scope *localScope, osym *objectSymbols) (string, bool) {
	if i < 0 || i >= len(tokens) {
		return "", false
	}
	bt, _, ok := directReceiverInfo(tokens, i, scope, osym)
	if !ok || !strings.EqualFold(bt, "Record") {
		return "", false
	}
	lower := strings.ToLower(tokens[i].IdentName())
	if tokens[i].Kind == cal.TokIdent {
		switch strings.ToUpper(tokens[i].Text) {
		case "REC", "XREC":
			// A same-named declared variable/DataItem resolves via scope; the
			// implicit Rec/xRec only exists when the object owns a record.
			_, isVar := scope.vars[lower]
			_, isDataItem := osym.dataItems[lower]
			if !isVar && !isDataItem && !osym.hasOwnRec {
				return "", false
			}
		}
	}
	return lower, true
}

func cal052Display(tokens []cal.Token, i int) string {
	if i >= 0 && i < len(tokens) {
		return tokens[i].IdentName()
	}
	return "Rec"
}

// cal052BoolContext reports whether the record call rooted before ctxIdx feeds
// a boolean/exit/assignment expression (IF [NOT] / WHILE / ELSIF / ':=' /
// EXIT(...)).
func cal052BoolContext(tokens []cal.Token, ctxIdx int) bool {
	p := cal.PrevCode(tokens, ctxIdx-1)
	if p == -1 {
		return false
	}
	t := tokens[p]
	if t.IsWord("IF") || t.IsWord("NOT") || t.IsWord("WHILE") || t.IsWord("ELSIF") {
		return true
	}
	if t.Kind == cal.TokAssign {
		return true
	}
	if t.Kind == cal.TokLParen {
		if pp := cal.PrevCode(tokens, p-1); pp != -1 && tokens[pp].IsWord("EXIT") {
			return true
		}
	}
	return false
}

// cal052StringArg returns the first string-literal argument of the call whose
// method token is at mIdx (e.g. '-' for FIND('-')), or "" when absent.
func cal052StringArg(tokens []cal.Token, mIdx int) string {
	lp := cal.NextCode(tokens, mIdx+1)
	if lp == -1 || tokens[lp].Kind != cal.TokLParen {
		return ""
	}
	s := cal.NextCode(tokens, lp+1)
	if s == -1 || tokens[s].Kind != cal.TokString {
		return ""
	}
	inner := strings.TrimSuffix(strings.TrimPrefix(tokens[s].Text, "'"), "'")
	inner = strings.ReplaceAll(inner, "''", "'")
	return strings.TrimSpace(inner)
}

func cal052MatchCloseParen(tokens []cal.Token, lpIdx int) int {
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

func cal052IsZero(tokens []cal.Token, i int) bool {
	return i >= 0 && i < len(tokens) && tokens[i].Kind == cal.TokNumber && strings.TrimSpace(tokens[i].Text) == "0"
}

func cal052IsAssign(k cal.TokenKind) bool {
	switch k {
	case cal.TokAssign, cal.TokPlusAssign, cal.TokMinusAssign, cal.TokMulAssign, cal.TokDivAssign:
		return true
	}
	return false
}

// checkRecordAccessUnit analyzes one trigger/procedure body (read-only) and
// returns CAL052 diagnostics whose lines fall inside [baseOff, ...] of the
// final file.
func checkRecordAccessUnit(
	body string,
	obj *objectfile.ObjectFile,
	baseOff int,
	changedLines map[int]bool,
	scope *localScope,
	osym *objectSymbols,
	localNames map[string]bool,
	varParams map[string]bool,
) []Diagnostic {
	tokens := cal.Lex(body)

	// A surviving WITH block (CAL005 disabled / not eliminable) makes
	// unqualified method calls belong to its target, not to Rec.
	withPresent := false
	for i := range tokens {
		if tokens[i].IsWord("WITH") && !isMemberAccess(tokens, i) {
			withPresent = true
			break
		}
	}

	recvs := make(map[string]*cal052Recv)
	getRecv := func(key, display string) *cal052Recv {
		st, ok := recvs[key]
		if !ok {
			st = &cal052Recv{display: display}
			recvs[key] = st
		}
		return st
	}

	var diags []Diagnostic
	emit := func(ruleTag, msg string, tokIdx int) bool {
		t := tokens[tokIdx]
		if changedLines != nil && !changedLines[t.Line] {
			return false
		}
		diags = append(diags, Diagnostic{
			Rule:     config.RuleRecordAccess,
			Severity: SeverityWarning,
			Line:     obj.LineOfOffset(baseOff + t.Start),
			Message:  fmt.Sprintf("%s (%s)", msg, ruleTag),
			Fixed:    false,
		})
		return true
	}

	// handleMethod records one record-member (or unqualified implicit-Rec)
	// call for receiver state st; ctxIdx is the token whose predecessor
	// determines the boolean context (the receiver root for qualified calls,
	// the method token itself for unqualified ones).
	handleMethod := func(st *cal052Recv, mIdx, ctxIdx int) {
		upper := strings.ToUpper(tokens[mIdx].IdentName())
		switch upper {
		case "FINDSET":
			st.lastPos = &cal052Pos{tokIdx: mIdx, method: upper}
			st.findEvents = append(st.findEvents, cal052Call{tokIdx: mIdx, desc: "FINDSET()", method: upper})
		case "FIND":
			st.lastPos = &cal052Pos{tokIdx: mIdx, method: upper}
			arg := cal052StringArg(tokens, mIdx)
			if arg == "-" || arg == "+" {
				desc := fmt.Sprintf("FIND('%s')", arg)
				st.findEvents = append(st.findEvents, cal052Call{tokIdx: mIdx, desc: desc, method: "FIND"})
				if cal052BoolContext(tokens, ctxIdx) {
					st.existEvents = append(st.existEvents, cal052Call{tokIdx: mIdx, desc: desc, method: "FIND"})
				}
			}
		case "GET":
			st.lastPos = &cal052Pos{tokIdx: mIdx, method: upper}
		case "FINDFIRST", "FINDLAST":
			st.lastPos = &cal052Pos{tokIdx: mIdx, method: upper}
			if cal052BoolContext(tokens, ctxIdx) {
				st.existEvents = append(st.existEvents, cal052Call{tokIdx: mIdx, desc: upper + "()", method: upper})
			}
		case "NEXT":
			st.hasNext = true
			// AA0233: sequential navigation anchored on GET/FINDFIRST/FINDLAST.
			if st.lastPos != nil && !st.lastPos.warned {
				switch st.lastPos.method {
				case "GET", "FINDFIRST", "FINDLAST":
					msg := fmt.Sprintf("%s() on '%s' should not be used with NEXT(); use FINDSET() or FIND('-')/FIND('+') instead",
						st.lastPos.method, st.display)
					if emit("AA0233", msg, st.lastPos.tokIdx) {
						st.lastPos.warned = true
					}
				}
			}
		case "RESET":
			st.lastPos = nil
		default:
			if !cal052PureCheckMethods[upper] {
				st.dataUsed = true
			}
		}
	}

	type argFrame struct {
		call     bool
		boundary bool // next token starts a new argument
	}
	var stack []argFrame
	clearBoundary := func() {
		if len(stack) > 0 {
			stack[len(stack)-1].boundary = false
		}
	}
	atArgBoundary := func() bool {
		return len(stack) > 0 && stack[len(stack)-1].call && stack[len(stack)-1].boundary
	}

	for i := range tokens {
		tok := &tokens[i]
		if tok.IsTrivia() || tok.Kind == cal.TokEOF {
			continue
		}
		switch tok.Kind {
		case cal.TokLParen:
			isCall := false
			if p := cal.PrevCode(tokens, i-1); p != -1 {
				pt := tokens[p]
				if (pt.Kind == cal.TokIdent && !cal.IsStatementKeyword(pt.Text)) || pt.Kind == cal.TokQuotedIdent {
					isCall = true
				}
			}
			stack = append(stack, argFrame{call: isCall, boundary: true})
			continue
		case cal.TokRParen:
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
			clearBoundary()
			continue
		case cal.TokComma:
			if len(stack) > 0 {
				stack[len(stack)-1].boundary = true
			}
			continue
		case cal.TokDot:
			rIdx := cal.PrevCode(tokens, i-1)
			mIdx := cal.NextCode(tokens, i+1)
			if rIdx != -1 && mIdx != -1 && (tokens[mIdx].Kind == cal.TokIdent || tokens[mIdx].Kind == cal.TokQuotedIdent) {
				if key, ok := cal052RecordReceiver(tokens, rIdx, scope, osym); ok {
					handleMethod(getRecv(key, cal052Display(tokens, rIdx)), mIdx, rIdx)
				}
			}
			clearBoundary()
			continue
		}

		if tok.Kind == cal.TokIdent || tok.Kind == cal.TokQuotedIdent {
			lower := strings.ToLower(tok.IdentName())
			if !isMemberAccess(tokens, i) {
				// Whole-record references (passed as a call argument or
				// involved in an assignment) suppress AA0181 and LC0081.
				if key, isRec := cal052RecordReceiver(tokens, i, scope, osym); isRec {
					st := getRecv(key, cal052Display(tokens, i))
					next := cal.NextCode(tokens, i+1)
					standalone := next == -1 || (tokens[next].Kind != cal.TokDot && tokens[next].Kind != cal.TokScope)
					if standalone {
						if prev := cal.PrevCode(tokens, i-1); prev != -1 && cal052IsAssign(tokens[prev].Kind) {
							st.dataUsed = true
						}
						if next != -1 && cal052IsAssign(tokens[next].Kind) {
							st.dataUsed = true
						}
						if atArgBoundary() {
							st.passed = true
						}
					}
				}
				// Unqualified record methods act on the implicit Rec.
				if !withPresent && osym.hasOwnRec && cal052UnqualifiedMethods[strings.ToUpper(tok.Text)] && tok.Kind == cal.TokIdent {
					shadowed := false
					if vd, isVar := scope.vars[lower]; isVar && !strings.EqualFold(vd.BaseType, "Record") {
						shadowed = true
					}
					if !shadowed {
						if next := cal.NextCode(tokens, i+1); next == -1 || (tokens[next].Kind != cal.TokDot && tokens[next].Kind != cal.TokColon) {
							handleMethod(getRecv("rec", "Rec"), i, i)
						}
					}
				}
			}
			clearBoundary()
			continue
		}
		clearBoundary()
	}

	// LC0081 case 3a: COUNT() compared with 0.
	for i := range tokens {
		tok := &tokens[i]
		if tok.Kind != cal.TokIdent {
			continue
		}
		if !strings.EqualFold(tok.Text, "COUNT") {
			continue
		}
		display := ""
		startIdx := i
		prev := cal.PrevCode(tokens, i-1)
		if prev != -1 && tokens[prev].Kind == cal.TokScope {
			continue
		}
		if prev != -1 && tokens[prev].Kind == cal.TokDot {
			rIdx := cal.PrevCode(tokens, prev-1)
			_, ok := cal052RecordReceiver(tokens, rIdx, scope, osym)
			if !ok {
				continue
			}
			display, startIdx = cal052Display(tokens, rIdx), rIdx
		} else {
			if withPresent || !osym.hasOwnRec {
				continue
			}
			if vd, isVar := scope.vars["count"]; isVar && !strings.EqualFold(vd.BaseType, "Record") {
				continue
			}
			display = "Rec"
		}
		end := i
		if nc := cal.NextCode(tokens, i+1); nc != -1 && tokens[nc].Kind == cal.TokLParen {
			cp := cal052MatchCloseParen(tokens, nc)
			if cp == -1 {
				continue
			}
			end = cp
		}
		warnMsg := fmt.Sprintf("use ISEMPTY() instead of COUNT() to check record existence on '%s'", display)
		if cmp := cal.NextCode(tokens, end+1); cmp != -1 {
			switch tokens[cmp].Kind {
			case cal.TokEQ, cal.TokNE, cal.TokGT:
				if nv := cal.NextCode(tokens, cmp+1); cal052IsZero(tokens, nv) {
					emit("LC0081", warnMsg, i)
					continue
				}
			}
		}
		if cmp := cal.PrevCode(tokens, startIdx-1); cmp != -1 {
			switch tokens[cmp].Kind {
			case cal.TokEQ, cal.TokNE, cal.TokLT:
				if nv := cal.PrevCode(tokens, cmp-1); cal052IsZero(tokens, nv) {
					emit("LC0081", warnMsg, i)
				}
			}
		}
	}

	// LC0081 case 3b (locals only) and AA0181; LC0081 wins on a shared line.
	lc0081Idx := make(map[int]bool)
	keys := make([]string, 0, len(recvs))
	for k := range recvs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		st := recvs[k]
		isRecKey := k == "rec" || k == "xrec"
		if localNames[k] && !isRecKey {
			if !st.dataUsed && !st.passed && !st.hasNext {
				for _, ev := range st.existEvents {
					msg := fmt.Sprintf("use %s.ISEMPTY() instead of %s.%s() when record fields are not used",
						st.display, st.display, ev.method)
					if emit("LC0081", msg, ev.tokIdx) {
						lc0081Idx[ev.tokIdx] = true
					}
				}
			}
		}
		if !st.hasNext && len(st.findEvents) > 0 && !st.passed && !varParams[k] {
			for _, ev := range st.findEvents {
				if lc0081Idx[ev.tokIdx] {
					continue // avoid double-warning the same FIND('-')/FIND('+') line
				}
				msg := fmt.Sprintf("%s on '%s' is called without NEXT(); consider FINDFIRST()/FINDLAST() or ISEMPTY()",
					ev.desc, st.display)
				emit("AA0181", msg, ev.tokIdx)
			}
		}
	}

	sort.SliceStable(diags, func(a, b int) bool { return diags[a].Line < diags[b].Line })
	return diags
}
