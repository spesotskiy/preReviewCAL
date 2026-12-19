package rules

import (
	"fmt"
	"sort"
	"strings"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/config"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/objectfile"
	"prereviewcal/internal/semantic"
)

// CAL052 (AA0181 + AA0233 + LC0081): only exact COUNT comparisons
// on explicit Record receivers are eligible for the opt-in autofix.
// All other findings remain diagnostics on the final file.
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
// written without a receiver, act on the WITH target or the implicit Rec.
var cal052UnqualifiedMethods = map[string]bool{
	"FINDSET":   true,
	"FINDFIRST": true,
	"FINDLAST":  true,
	"FIND":      true,
	"NEXT":      true,
	"GET":       true,
	"COUNT":     true,
	"RESET":     true,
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
// receiver key using the semantic receiver resolution. Only direct receivers
// are considered (semantic.DirectReceiverInfo refuses chains/call results),
// and bare Rec/xRec only when the object owns an implicit record.
func cal052RecordReceiver(tokens []cal.Token, i int, scope *semantic.Scope, osym *semantic.ObjectSymbols) (string, bool) {
	if i < 0 || i >= len(tokens) {
		return "", false
	}
	bt, _, ok := semantic.DirectReceiverInfo(tokens, i, scope, osym)
	if !ok || !strings.EqualFold(bt, "Record") {
		return "", false
	}
	lower := strings.ToLower(tokens[i].IdentName())
	if tokens[i].Kind == cal.TokIdent {
		switch strings.ToUpper(tokens[i].Text) {
		case "REC", "XREC":
			// A same-named declared variable/DataItem resolves via scope; the
			// implicit Rec/xRec only exists when the object owns a record.
			isVar := scope != nil && scope.LookupVar(lower) != nil
			isDataItem := osym.LookupDataItem(lower) != nil
			if !isVar && !isDataItem && !osym.HasOwnRecord() {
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

// recordBodySemantic returns the semantic scope/symbols for a record body,
// falling back to the compatibility adapters when a test constructs a bare
// recordBodyAnalysis.
func recordBodySemantic(b *recordBodyAnalysis) (*semantic.Scope, *semantic.ObjectSymbols) {
	if b == nil {
		return nil, nil
	}
	if b.coreScope != nil && b.coreSymbols != nil {
		return b.coreScope, b.coreSymbols
	}
	var scope *semantic.Scope
	if b.scope != nil {
		scope = b.scope.ensureCore()
	}
	var syms *semantic.ObjectSymbols
	if b.coreSymbols != nil {
		syms = b.coreSymbols
	} else if b.scope != nil {
		syms = b.scope.osym.semanticSymbols()
	}
	return scope, syms
}

func cal052LocalNames(b *recordBodyAnalysis) map[string]bool {
	m := map[string]bool{}
	if b != nil && b.unit != nil && len(b.unit.Decls) > 0 {
		for _, sym := range b.unit.Decls {
			if sym != nil && sym.Kind == semantic.SymLocalVar && sym.Name != "" {
				m[strings.ToLower(sym.Name)] = true
			}
		}
		return m
	}
	if b == nil {
		return m
	}
	return cal052DeclNames(b.locals)
}

func cal052VarParams(b *recordBodyAnalysis) map[string]bool {
	m := map[string]bool{}
	if b != nil && b.unit != nil && len(b.unit.Decls) > 0 {
		for _, sym := range b.unit.Decls {
			if sym != nil && sym.Kind == semantic.SymParam && sym.IsVarParam && sym.Name != "" {
				m[strings.ToLower(sym.Name)] = true
			}
		}
		return m
	}
	if b == nil {
		return m
	}
	return cal052VarParamNames(b.params)
}

// checkRecordAccessUnit analyzes one trigger/procedure body for CAL052 using
// the semantic scope, symbols and WITH contexts.
func checkRecordAccessUnit(b *recordBodyAnalysis) []Diagnostic {
	scope, osym := recordBodySemantic(b)
	localNames, varParams := cal052LocalNames(b), cal052VarParams(b)
	tokens, withContexts := b.tokens, b.semanticWiths
	if scope == nil || osym == nil {
		return nil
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
	emit := func(key string, tokIdx int, args ...any) bool {
		t := tokens[tokIdx]
		if b.changedLines != nil && !b.changedLines[t.Line] {
			return false
		}
		diags = append(diags, newDiag(config.RuleRecordAccess, SeverityWarning,
			b.obj.LineOfOffset(b.offset+t.Start), false, key, args...).
			withSpan(b.offset+t.Start, b.offset+t.End))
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
					if emit(i18n.MsgCAL052PositioningWithNext, st.lastPos.tokIdx, st.lastPos.method, st.display) {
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
		call      bool
		boundary  bool // next token starts a new argument
		fieldArg  bool // field name, not a read of its value
		allFields bool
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
			var frame argFrame
			if p := cal.PrevCode(tokens, i-1); p != -1 {
				pt := tokens[p]
				if (pt.Kind == cal.TokIdent && !cal.IsStatementKeyword(pt.Text)) || pt.Kind == cal.TokQuotedIdent {
					frame.call, frame.boundary = true, true
					if withContexts != nil {
						method := strings.ToUpper(pt.IdentName())
						frame.allFields = recordAllArgsFieldMethods[method]
						frame.fieldArg = frame.allFields || recordFirstArgFieldMethods[method]
					}
				}
			}
			stack = append(stack, frame)
			continue
		case cal.TokRParen:
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
			clearBoundary()
			continue
		case cal.TokComma:
			if len(stack) > 0 {
				top := &stack[len(stack)-1]
				top.boundary, top.fieldArg = true, top.allFields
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
				// Bare fields read the WITH target, except field-name arguments
				// such as the first argument of SETRANGE.
				ctx := semantic.WithContextAt(withContexts, i)
				if ctx.Schema.HasField(lower) && !(atArgBoundary() && stack[len(stack)-1].fieldArg) {
					if scope.LookupVar(lower) == nil {
						getRecv(strings.ToLower(ctx.Name), ctx.Name).dataUsed = true
					}
				}
				if tok.Kind == cal.TokIdent && cal052UnqualifiedMethods[strings.ToUpper(tok.Text)] {
					sym := scope.LookupVar(lower)
					isVar := sym != nil
					next := cal.NextCode(tokens, i+1)
					if (!isVar || strings.EqualFold(sym.Type.BaseType, "Record")) &&
						(next == -1 || (tokens[next].Kind != cal.TokDot && tokens[next].Kind != cal.TokColon)) {
						if ctx.Schema != nil {
							handleMethod(getRecv(strings.ToLower(ctx.Name), ctx.Name), i, i)
						} else if !ctx.Active && osym.HasOwnRecord() {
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
	visitCountComparisons(b, func(m countComparison) {
		if m.standalone(tokens) {
			emit(i18n.MsgCAL052CountIsEmpty, m.method, m.display)
		}
	})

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
					if emit(i18n.MsgCAL052FieldsIsEmpty, ev.tokIdx, st.display, st.display, ev.method) {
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
				emit(i18n.MsgCAL052FindWithoutNext, ev.tokIdx, ev.desc, st.display)
			}
		}
	}

	sort.SliceStable(diags, func(a, b int) bool { return diags[a].Line < diags[b].Line })
	return diags
}

type countComparison struct {
	first, last, method, receiver, operator int
	display                                 string
}

func visitCountComparisons(b *recordBodyAnalysis, visit func(countComparison)) {
	scope, osym := recordBodySemantic(b)
	tokens, withContexts := b.tokens, b.semanticWiths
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
			if !ok || tokens[rIdx].Kind == cal.TokRBracket {
				continue
			}
			display, startIdx = cal052Display(tokens, rIdx), rIdx
		} else {
			ctx := semantic.WithContextAt(withContexts, i)
			if ctx.Schema != nil {
				display = ctx.Name
			} else if !ctx.Active && osym.HasOwnRecord() {
				display = "Rec"
			} else {
				continue
			}
			if sym := scope.LookupVar("count"); sym != nil && !strings.EqualFold(sym.Type.BaseType, "Record") {
				continue
			}
		}
		end := i
		if nc := cal.NextCode(tokens, i+1); nc != -1 && tokens[nc].Kind == cal.TokLParen {
			cp := cal052MatchCloseParen(tokens, nc)
			if cp == -1 || cal.NextCode(tokens, nc+1) != cp {
				continue
			}
			end = cp
		}
		if cmp := cal.NextCode(tokens, end+1); cmp != -1 {
			switch tokens[cmp].Kind {
			case cal.TokEQ, cal.TokNE, cal.TokGT:
				if nv := cal.NextCode(tokens, cmp+1); cal052IsZero(tokens, nv) {
					visit(countComparison{startIdx, nv, i, startIdx, cmp, display})
					continue
				}
			}
		}
		if cmp := cal.PrevCode(tokens, startIdx-1); cmp != -1 {
			switch tokens[cmp].Kind {
			case cal.TokEQ, cal.TokNE, cal.TokLT:
				if nv := cal.PrevCode(tokens, cmp-1); cal052IsZero(tokens, nv) {
					visit(countComparison{nv, end, i, startIdx, cmp, display})
				}
			}
		}
	}
}

// Only replace a complete comparison. In "N + R.COUNT() > 0" the
// left operand is an arithmetic expression, so token adjacency isn't enough.
func (m countComparison) standalone(t []cal.Token) bool {
	if p := cal.PrevCode(t, m.first-1); p >= 0 {
		switch t[p].Kind {
		case cal.TokLParen, cal.TokComma, cal.TokAssign:
		default:
			if !t[p].IsWord("IF") && !t[p].IsWord("WHILE") && !t[p].IsWord("UNTIL") {
				return false
			}
		}
	}
	if n := cal.NextCode(t, m.last+1); n >= 0 {
		switch t[n].Kind {
		case cal.TokRParen, cal.TokComma, cal.TokSemi:
		default:
			return t[n].IsWord("THEN") || t[n].IsWord("DO") || t[n].IsWord("END") || t[n].IsWord("ELSE")
		}
	}
	return true
}

func fixCountComparisons(b *recordBodyAnalysis) ([]objectfile.SpanEdit, []Diagnostic) {
	edits, diags, _ := fixCountComparisonsMode(b, false)
	return edits, diags
}

// fixCountComparisonsAnalyze is the read-only ModeAnalyze variant of the CAL052
// opt-in COUNT() comparison autofix. It returns diagnostics with Fixes plus the
// absolute [Start, End) spans of the replaced comparisons so the read-only
// checkRecordAccessUnit pass can skip duplicate COUNT warnings.
func fixCountComparisonsAnalyze(b *recordBodyAnalysis) ([]Diagnostic, [][2]int) {
	_, diags, spans := fixCountComparisonsMode(b, true)
	return diags, spans
}

func fixCountComparisonsMode(b *recordBodyAnalysis, analyze bool) ([]objectfile.SpanEdit, []Diagnostic, [][2]int) {
	var edits []objectfile.SpanEdit
	var diags []Diagnostic
	var spans [][2]int
	t := b.tokens
	scope, syms := recordBodySemantic(b)
	visitCountComparisons(b, func(m countComparison) {
		first, last := t[m.first], t[m.last]
		if m.receiver == m.method || first.Line != last.Line || !m.standalone(t) ||
			(b.changedLines != nil && !b.changedLines[first.Line]) {
			return
		}
		// Bare COUNT can also be a field. Leave ambiguous bare names
		// and references in unexpanded WITH blocks for manual review.
		if semantic.WithContextAt(b.semanticWiths, m.method).Active {
			return
		}
		if n := cal.NextCode(t, m.method+1); n < 0 || t[n].Kind != cal.TokLParen {
			_, id, _ := semantic.DirectReceiverInfo(t, m.receiver, scope, syms)
			schema := lookupTableSchema(b.obj, b.ws, id)
			if schema == nil || schema.HasField("COUNT") || schema.HasProc("COUNT") {
				return
			}
		}
		for _, tok := range t[m.first : m.last+1] {
			if tok.IsComment() {
				return
			}
		}
		replacement := t[m.receiver].Text + ".ISEMPTY()"
		if t[m.operator].Kind != cal.TokEQ {
			replacement = "NOT " + replacement
		}
		edit := objectfile.SpanEdit{Start: b.offset + first.Start, End: b.offset + last.End, NewText: replacement}
		edits = append(edits, edit)
		d := newDiag(config.RuleRecordAccess, SeverityWarning, b.obj.LineOfOffset(b.offset+first.Start),
			true, i18n.MsgCAL052CountFixed, m.display).withProblem(i18n.MsgCAL052CountIsEmpty, m.display).
			withSpan(b.offset+first.Start, b.offset+last.End)
		if analyze {
			d = attachDiagnosticFix(d, "Replace COUNT() comparison with ISEMPTY()",
				TextEdit{Start: edit.Start, End: edit.End, NewText: edit.NewText})
			spans = append(spans, [2]int{edit.Start, edit.End})
		}
		diags = append(diags, d)
	})
	return edits, diags, spans
}
