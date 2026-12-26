package rules

import (
	"sort"
	"strings"
	"unicode/utf8"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/objectfile"
)

// runCallParensRule implements CAL020:
// - Add () to zero-argument procedure calls, built-in zero-arg functions (including TODAY(), COMPANYNAME()),
//   and zero-arg Record/Object methods.
// - Keep EXIT without empty parentheses (EXIT() -> EXIT; EXIT(val) unchanged).
func runCallParensRule(obj *objectfile.ObjectFile, cfg *config.Config, fscope *diffscope.FileScope) ([]objectfile.SpanEdit, []Diagnostic) {
	return runCallParensRuleMode(obj, cfg, fscope, false)
}

// runCallParensRuleAnalyze is the read-only ModeAnalyze variant of CAL020.
func runCallParensRuleAnalyze(obj *objectfile.ObjectFile, cfg *config.Config, fscope *diffscope.FileScope) []Diagnostic {
	_, diags := runCallParensRuleMode(obj, cfg, fscope, true)
	return diags
}

func runCallParensRuleMode(obj *objectfile.ObjectFile, cfg *config.Config, fscope *diffscope.FileScope, analyze bool) ([]objectfile.SpanEdit, []Diagnostic) {
	return runCallParensRuleModeWithCache(obj, cfg, fscope, analyze, nil)
}

func runCallParensRuleAnalyzeWithCache(obj *objectfile.ObjectFile, cfg *config.Config, fscope *diffscope.FileScope, cache *unitBodyCache) []Diagnostic {
	_, diags := runCallParensRuleModeWithCache(obj, cfg, fscope, true, cache)
	return diags
}

func runCallParensRuleModeWithCache(obj *objectfile.ObjectFile, _ *config.Config, fscope *diffscope.FileScope, analyze bool, cache *unitBodyCache) ([]objectfile.SpanEdit, []Diagnostic) {
	var cs *cal.CodeSection
	if obj.Code != nil {
		cs = obj.CodeSection()
	}
	osym := cache.symbolsFor(obj, cs)

	var spanEdits []objectfile.SpanEdit
	var diags []Diagnostic

	// Embedded triggers.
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
		scope := cache.scopeForUnit(obj, unitTrigger, ti, nil, nil, td.LocalVars, osym)
		body := tr.Raw[bodyStart:bodyEnd]
		tokens := cache.tokensForUnit(obj, unitTrigger, ti, body)
		var changedLines map[int]bool
		if us.Mode == diffscope.ModePartial {
			changedLines = us.ChangedBodyLines(body)
		}
		bodyEdits, d := fixCallParensEditsWithTokens(tokens, scope, osym, changedLines, obj, tr.StartOffset+bodyStart, analyze)
		diags = append(diags, d...)
		spanEdits = append(spanEdits, textEditsToSpanEdits(body, tr.StartOffset+bodyStart, bodyEdits)...)
	}

	// CODE procedures.
	if obj.Code != nil && cs != nil {
		var codeEdits []textEdit
		for pi, proc := range cs.Procedures {
			us := fscope.ProcScope(proc)
			if us.Mode == diffscope.ModeSkip {
				continue
			}
			bodyStart, bodyEnd := procBodySpan(obj.Code.Raw, proc)
			if bodyStart < 0 || bodyEnd <= bodyStart {
				continue
			}
			scope := cache.scopeForUnit(obj, unitProcedure, pi, proc.Params, proc.ReturnVar, proc.LocalVars, osym)
			body := obj.Code.Raw[bodyStart:bodyEnd]
			tokens := cache.tokensForUnit(obj, unitProcedure, pi, body)
			var changedLines map[int]bool
			if us.Mode == diffscope.ModePartial {
				changedLines = us.ChangedBodyLines(body)
			}
			bodyEdits, d := fixCallParensEditsWithTokens(tokens, scope, osym, changedLines, obj, obj.Code.StartOffset+bodyStart, analyze)
			diags = append(diags, d...)
			for _, be := range bodyEdits {
				codeEdits = append(codeEdits, textEdit{
					start:   bodyStart + be.start,
					end:     bodyStart + be.end,
					newText: be.newText,
				})
			}
		}
		spanEdits = append(spanEdits, textEditsToSpanEdits(obj.Code.Raw, obj.Code.StartOffset, codeEdits)...)
	}

	return sortAndFilterSpanEdits(spanEdits), diags
}

func fixCallParensInBody(body string, scope *localScope, osym *objectSymbols, changedLines map[int]bool, obj *objectfile.ObjectFile, fileBaseOffset int) (string, []Diagnostic) {
	edits, diags := fixCallParensEdits(body, scope, osym, changedLines, obj, fileBaseOffset, false)
	return applyTextEdits(body, edits), diags
}

// fixCallParensEdits returns one single-line textEdit per call-paren fix in
// body (offsets relative to body).
func fixCallParensEdits(body string, scope *localScope, osym *objectSymbols, changedLines map[int]bool, obj *objectfile.ObjectFile, fileBaseOffset int, analyze bool) ([]textEdit, []Diagnostic) {
	return fixCallParensEditsWithTokens(cal.Lex(body), scope, osym, changedLines, obj, fileBaseOffset, analyze)
}

func fixCallParensEditsWithTokens(tokens []cal.Token, scope *localScope, osym *objectSymbols, changedLines map[int]bool, obj *objectfile.ObjectFile, fileBaseOffset int, analyze bool) ([]textEdit, []Diagnostic) {
	var edits []textEdit
	var diags []Diagnostic

	for i, tok := range tokens {
		if tok.Kind != cal.TokIdent && tok.Kind != cal.TokQuotedIdent {
			continue
		}
		if changedLines != nil && !changedLines[tok.Line] {
			continue
		}

		// 1. EXIT() with empty parens -> EXIT (user rule 3: only EXIT should be without parens).
		if tok.IsWord("EXIT") && !isMemberAccess(tokens, i) {
			next := cal.NextCode(tokens, i+1)
			if next != -1 && tokens[next].Kind == cal.TokLParen {
				afterLP := cal.NextCode(tokens, next+1)
				if afterLP != -1 && tokens[afterLP].Kind == cal.TokRParen {
					ed := textEdit{
						start:   tok.End,
						end:     tokens[afterLP].End,
						newText: "",
					}
					edits = append(edits, ed)
					d := newDiag(config.RuleCallParens, SeverityInfo,
						obj.LineOfOffset(fileBaseOffset+tok.Start), true,
						i18n.MsgCAL020ExitParens).
						withSpan(fileBaseOffset+tok.Start, fileBaseOffset+tokens[afterLP].End)
					if analyze {
						d = attachDiagnosticFix(d, "Remove EXIT() empty parentheses", TextEdit{
							Start:   fileBaseOffset + ed.start,
							End:     fileBaseOffset + ed.end,
							NewText: ed.newText,
						})
					}
					diags = append(diags, d)
				}
			}
			continue
		}

		// Skip statement keywords.
		if tok.Kind == cal.TokIdent && cal.IsStatementKeyword(tok.Text) && !isMemberAccess(tokens, i) {
			continue
		}

		next := cal.NextCode(tokens, i+1)
		// Already followed by '(', assignment, member chain, scope, indexing, or CASE label ':' -> skip.
		if next != -1 {
			switch tokens[next].Kind {
			case cal.TokLParen, cal.TokAssign, cal.TokPlusAssign, cal.TokMinusAssign,
				cal.TokMulAssign, cal.TokDivAssign, cal.TokDot, cal.TokScope, cal.TokLBracket, cal.TokColon:
				continue
			}
		}

		prev := cal.PrevCode(tokens, i-1)
		// Never add () after '::' (Option value).
		if prev != -1 && tokens[prev].Kind == cal.TokScope {
			continue
		}

		name := tok.IdentName()
		lower := strings.ToLower(name)
		needsParens := false

		if prev != -1 && tokens[prev].Kind == cal.TokDot {
			// Qualified member access: Receiver.Name
			recvIdx := cal.PrevCode(tokens, prev-1)
			// DotNet/Automation/OCX members may be properties (e.g. .Count): never auto-add () (task 1.2).
			if isInteropVarDecl(chainRootVar(tokens, recvIdx, scope)) {
				continue
			}
			var recvVar *cal.VarDecl
			recvName := ""
			// Resolve the chain root (Arr[1].Method, A.B(x).Method, Rec.F.G) so the head
			// variable's declared type/name is found for arrays/chains too (review fix item 9).
			if rootIdx := chainRootIdx(tokens, recvIdx); rootIdx >= 0 && rootIdx < len(tokens) {
				rt := tokens[rootIdx]
				if rt.Kind == cal.TokIdent || rt.Kind == cal.TokQuotedIdent {
					recvName = rt.IdentName()
					if scope != nil {
						recvVar, _ = scope.lookupVar(strings.ToLower(recvName))
					}
				}
			}

			// Add () only for zero-arg built-in methods of the receiver's actual type;
			// table fields named Update/Close/Skip/... must NOT get () (bugs #3 task 1).
			if baseType, _, typeOK := directReceiverInfo(tokens, recvIdx, scope, osym); typeOK && cal.IsZeroArgMethodForType(baseType, name) {
				needsParens = true
			} else if recvVar != nil && strings.EqualFold(recvVar.BaseType, "Codeunit") {
				// Codeunits have no fields; any member reference without '(' is a zero-arg call.
				needsParens = true
			} else if strings.EqualFold(recvName, "Rec") {
				if p, ok := osym.procs[lower]; ok && len(p.Params) == 0 {
					needsParens = true
				}
			} else if isStandaloneStatementCall(tokens, recvIdx, i) {
				// In C/AL a bare field access cannot be a standalone statement; it must be a 0-arg method call.
				needsParens = true
			}
		} else {
			// Unqualified identifier.
			// Must NOT be a variable, param, return var, global var, or DataItem.
			if _, isVar := scope.lookupVar(lower); isVar {
				continue
			}
			if _, isDI := osym.dataItems[lower]; isDI {
				continue
			}
			if p, ok := osym.procs[lower]; ok && len(p.Params) == 0 {
				needsParens = true
			} else if cal.IsZeroArgGlobalBuiltin(name) {
				needsParens = true
			} else if osym.hasOwnRec && cal.IsRecordZeroArgMethod(name) {
				// Implicit Rec method call in Table/Page/Codeunit with TableNo.
				if _, isField := osym.ownFields[lower]; !isField {
					needsParens = true
				}
			}
		}

		if needsParens {
			ed := textEdit{
				start:   tok.End,
				end:     tok.End,
				newText: "()",
			}
			edits = append(edits, ed)
			d := newDiag(config.RuleCallParens, SeverityInfo,
				obj.LineOfOffset(fileBaseOffset+tok.Start), true,
				i18n.MsgCAL020AddedParens, name).
				withSpan(fileBaseOffset+tok.Start, fileBaseOffset+tok.End)
			if analyze {
				d = attachDiagnosticFix(d, "Add empty call parentheses", TextEdit{
					Start:   fileBaseOffset + ed.start,
					End:     fileBaseOffset + ed.end,
					NewText: ed.newText,
				})
			}
			diags = append(diags, d)
		}
	}

	return edits, diags
}

// isStandaloneStatementCall checks whether the expression ending at identIdx (starting at receiver)
// occupies a standalone statement slot (e.g. "Obj.DoSomething;").
func isStandaloneStatementCall(tokens []cal.Token, recvIdx, identIdx int) bool {
	if recvIdx < 0 {
		return false
	}
	// Walk backward across chained dots (e.g. A.B.C) or brackets (A[1].C) to start of chain.
	start := recvIdx
	for start > 0 {
		p := cal.PrevCode(tokens, start-1)
		if p == -1 {
			break
		}
		if tokens[p].Kind == cal.TokDot {
			prevRec := cal.PrevCode(tokens, p-1)
			if prevRec != -1 {
				start = prevRec
				continue
			}
		}
		break
	}
	before := cal.PrevCode(tokens, start-1)
	after := cal.NextCode(tokens, identIdx+1)

	beforeOK := before == -1 ||
		tokens[before].Kind == cal.TokSemi ||
		tokens[before].Kind == cal.TokColon ||
		tokens[before].IsWord("BEGIN") ||
		tokens[before].IsWord("THEN") ||
		tokens[before].IsWord("ELSE") ||
		tokens[before].IsWord("DO") ||
		tokens[before].IsWord("REPEAT")

	afterOK := after == -1 ||
		tokens[after].Kind == cal.TokSemi ||
		tokens[after].IsWord("END") ||
		tokens[after].IsWord("ELSE") ||
		tokens[after].IsWord("UNTIL")

	return beforeOK && afterOK
}

// runRedundantParensRule implements CAL021: safely remove redundant parentheses
// while strictly preserving required parentheses for C/AL operator precedence (e.g. (A = 1) AND (B = 2)).
func runRedundantParensRule(obj *objectfile.ObjectFile, cfg *config.Config, fscope *diffscope.FileScope) ([]objectfile.SpanEdit, []Diagnostic) {
	return runRedundantParensRuleMode(obj, cfg, fscope, false)
}

// runRedundantParensRuleAnalyze is the read-only ModeAnalyze variant of CAL021.
func runRedundantParensRuleAnalyze(obj *objectfile.ObjectFile, cfg *config.Config, fscope *diffscope.FileScope) []Diagnostic {
	_, diags := runRedundantParensRuleMode(obj, cfg, fscope, true)
	return diags
}

func runRedundantParensRuleMode(obj *objectfile.ObjectFile, cfg *config.Config, fscope *diffscope.FileScope, analyze bool) ([]objectfile.SpanEdit, []Diagnostic) {
	return runRedundantParensRuleModeWithCache(obj, cfg, fscope, analyze, nil)
}

func runRedundantParensRuleAnalyzeWithCache(obj *objectfile.ObjectFile, cfg *config.Config, fscope *diffscope.FileScope, cache *unitBodyCache) []Diagnostic {
	_, diags := runRedundantParensRuleModeWithCache(obj, cfg, fscope, true, cache)
	return diags
}

func runRedundantParensRuleModeWithCache(obj *objectfile.ObjectFile, _ *config.Config, fscope *diffscope.FileScope, analyze bool, cache *unitBodyCache) ([]objectfile.SpanEdit, []Diagnostic) {
	var spanEdits []objectfile.SpanEdit
	var diags []Diagnostic

	// Embedded triggers.
	for _, tr := range obj.Triggers {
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
		bodyEdits, d := fixRedundantParensEditsWithCache(body, us, obj, tr.StartOffset+bodyStart, analyze, cache)
		diags = append(diags, d...)
		spanEdits = append(spanEdits, textEditsToSpanEdits(body, tr.StartOffset+bodyStart, bodyEdits)...)
	}

	// CODE procedures.
	if obj.Code != nil {
		cs := obj.CodeSection()
		var codeEdits []textEdit
		for _, proc := range cs.Procedures {
			us := fscope.ProcScope(proc)
			if us.Mode == diffscope.ModeSkip {
				continue
			}
			bodyStart, bodyEnd := procBodySpan(obj.Code.Raw, proc)
			if bodyStart < 0 || bodyEnd <= bodyStart {
				continue
			}
			body := obj.Code.Raw[bodyStart:bodyEnd]
			bodyEdits, d := fixRedundantParensEditsWithCache(body, us, obj, obj.Code.StartOffset+bodyStart, analyze, cache)
			diags = append(diags, d...)
			for _, be := range bodyEdits {
				codeEdits = append(codeEdits, textEdit{
					start:   bodyStart + be.start,
					end:     bodyStart + be.end,
					newText: be.newText,
				})
			}
		}
		spanEdits = append(spanEdits, textEditsToSpanEdits(obj.Code.Raw, obj.Code.StartOffset, codeEdits)...)
	}

	return sortAndFilterSpanEdits(spanEdits), diags
}

func fixRedundantParensInBody(body string, us *diffscope.UnitScope, obj *objectfile.ObjectFile, fileBaseOffset int) (string, []Diagnostic) {
	edits, diags := fixRedundantParensEdits(body, us, obj, fileBaseOffset, false)
	return applyTextEdits(body, edits), diags
}

// fixRedundantParensEdits runs the same fixpoint passes as the former
// string-based helper, but returns one single-line textEdit per removed
// parenthesis in ORIGINAL body coordinates. Each pass operates on the
// already-rewritten text, so its edits are composed onto the accumulated
// orig -> cur layer with composeTextEdits.
func fixRedundantParensEdits(body string, us *diffscope.UnitScope, obj *objectfile.ObjectFile, fileBaseOffset int, analyze bool) ([]textEdit, []Diagnostic) {
	return fixRedundantParensEditsWithCache(body, us, obj, fileBaseOffset, analyze, nil)
}

func fixRedundantParensEditsWithCache(body string, us *diffscope.UnitScope, obj *objectfile.ObjectFile, fileBaseOffset int, analyze bool, cache *unitBodyCache) ([]textEdit, []Diagnostic) {
	var diags []Diagnostic
	var origEdits []textEdit
	cur := body

	for {
		tokens := cache.tokensFor(cur)
		var changedLines map[int]bool
		if us != nil && us.Mode == diffscope.ModePartial {
			changedLines = us.ChangedBodyLines(cur)
		}
		pairs := findRedundantParenPairs(tokens, changedLines)
		if len(pairs) == 0 {
			break
		}

		// Layer mapping body -> cur for diagnostics emitted in this pass.
		prevEdits := make([]objectfile.SpanEdit, 0, len(origEdits))
		for _, e := range origEdits {
			prevEdits = append(prevEdits, objectfile.SpanEdit{Start: e.start, End: e.end, NewText: e.newText})
		}
		prevLayer := appliedLayer{edits: prevEdits, oldLen: len(body), newLen: len(cur), valid: true}

		edits := make([]textEdit, 0, len(pairs)*2)
		for _, p := range pairs {
			lineNum := obj.LineOfOffset(fileBaseOffset + tokens[p.lpIdx].Start)
			spanStart, spanEnd := -1, -1
			if s, e, ok := mapRangeInLayer(prevLayer, tokens[p.lpIdx].Start, tokens[p.rpIdx].End); ok {
				spanStart, spanEnd = fileBaseOffset+s, fileBaseOffset+e
			}
			diags = append(diags, newDiag(config.RuleRedundantParens, SeverityInfo, lineNum, true, p.messageKey).
				withSpan(spanStart, spanEnd))
			// Remove '(' at lpIdx and ')' at rpIdx, but keep a space when plain removal
			// would glue two identifiers/keywords/numbers (CAL021: "NOT(_Sales..." -> "NOT _Sales...").
			edits = append(edits,
				textEdit{start: tokens[p.lpIdx].Start, end: tokens[p.lpIdx].End, newText: parenRemovalText(cur, tokens[p.lpIdx].Start, tokens[p.lpIdx].End)},
				textEdit{start: tokens[p.rpIdx].Start, end: tokens[p.rpIdx].End, newText: parenRemovalText(cur, tokens[p.rpIdx].Start, tokens[p.rpIdx].End)},
			)
		}
		next := applyTextEdits(cur, edits)
		if next == cur {
			break
		}
		origEdits = composeTextEdits(body, origEdits, edits)
		cur = next
	}

	if analyze && len(diags) > 0 && len(origEdits) > 0 {
		absEdits := make([]TextEdit, len(origEdits))
		for i, ed := range origEdits {
			absEdits[i] = TextEdit{
				Start:   fileBaseOffset + ed.start,
				End:     fileBaseOffset + ed.end,
				NewText: ed.newText,
			}
		}
		for i := range diags {
			diags[i] = attachDiagnosticFix(diags[i], "Remove redundant parentheses", absEdits...)
		}
	}

	return origEdits, diags
}

// composeTextEdits composes two edit layers: prev maps orig -> cur and next
// maps cur -> final. It returns sorted, disjoint, minimal edits that map
// orig -> final directly, with no-op edits omitted, such that:
//
//	applyTextEdits(orig, result) == applyTextEdits(applyTextEdits(orig, prev), next)
func composeTextEdits(orig string, prev, next []textEdit) []textEdit {
	normPrev := normalizeTextEdits(orig, prev)
	normNext := normalizeTextEdits(applyTextEdits(orig, normPrev), next)
	if len(normPrev) == 0 {
		return append([]textEdit(nil), normNext...)
	}
	if len(normNext) == 0 {
		return append([]textEdit(nil), normPrev...)
	}

	cur := applyTextEdits(orig, normPrev)

	// Build a piecewise partition of cur into untouched atoms (which map 1:1
	// to orig) and replacement atoms (each owned by one prev edit).
	type composeAtom struct {
		isPrev             bool
		curStart, curEnd   int
		origStart, origEnd int
	}
	atoms := make([]composeAtom, 0, len(normPrev)*2+1)
	prevCurStart := make([]int, len(normPrev))
	prevCurEnd := make([]int, len(normPrev))
	curPos, origPos := 0, 0
	for i, p := range normPrev {
		if p.start > origPos {
			l := p.start - origPos
			atoms = append(atoms, composeAtom{
				isPrev:   false,
				curStart: curPos, curEnd: curPos + l,
				origStart: origPos, origEnd: p.start,
			})
			curPos += l
		}
		prevCurStart[i] = curPos
		outLen := len(p.newText)
		prevCurEnd[i] = curPos + outLen
		if outLen > 0 {
			atoms = append(atoms, composeAtom{
				isPrev:   true,
				curStart: curPos, curEnd: curPos + outLen,
				origStart: p.start, origEnd: p.end,
			})
		}
		curPos += outLen
		origPos = p.end
	}
	if origPos < len(orig) {
		l := len(orig) - origPos
		atoms = append(atoms, composeAtom{
			isPrev:   false,
			curStart: curPos, curEnd: curPos + l,
			origStart: origPos, origEnd: len(orig),
		})
	}

	// Union prev and next edits whose cur-space intervals overlap or touch.
	total := len(normPrev) + len(normNext)
	parent := make([]int, total)
	for i := range parent {
		parent[i] = i
	}
	find := func(x int) int {
		for parent[x] != x {
			parent[x] = parent[parent[x]]
			x = parent[x]
		}
		return x
	}
	union := func(a, b int) {
		ra, rb := find(a), find(b)
		if ra != rb {
			parent[rb] = ra
		}
	}
	for ni, n := range normNext {
		nn := len(normPrev) + ni
		for pi := range normPrev {
			if prevCurStart[pi] <= n.end && n.start <= prevCurEnd[pi] {
				union(pi, nn)
			}
		}
	}

	type composeComp struct {
		root   int
		pIdxs  []int
		nIdxs  []int
		oStart int
		oEnd   int
		cStart int
		cEnd   int
	}
	compByRoot := make(map[int]*composeComp)
	getComp := func(root int) *composeComp {
		c := compByRoot[root]
		if c == nil {
			c = &composeComp{root: root}
			compByRoot[root] = c
		}
		return c
	}
	for pi := range normPrev {
		r := find(pi)
		c := getComp(r)
		c.pIdxs = append(c.pIdxs, pi)
	}
	for ni := range normNext {
		r := find(len(normPrev) + ni)
		c := getComp(r)
		c.nIdxs = append(c.nIdxs, ni)
	}
	comps := make([]*composeComp, 0, len(compByRoot))
	for _, c := range compByRoot {
		comps = append(comps, c)
	}

	type composed struct {
		edit     textEdit
		curStart int
	}
	results := make([]composed, 0, len(comps))
	for _, c := range comps {
		hasOrig := false
		oStart, oEnd := 0, 0
		incOrig := func(a, b int) {
			if !hasOrig {
				oStart, oEnd, hasOrig = a, b, true
				return
			}
			if a < oStart {
				oStart = a
			}
			if b > oEnd {
				oEnd = b
			}
		}
		cStart, cEnd := -1, -1
		incCur := func(a, b int) {
			if cStart < 0 {
				cStart, cEnd = a, b
				return
			}
			if a < cStart {
				cStart = a
			}
			if b > cEnd {
				cEnd = b
			}
		}

		for _, pi := range c.pIdxs {
			p := normPrev[pi]
			incOrig(p.start, p.end)
			incCur(prevCurStart[pi], prevCurEnd[pi])
		}
		for _, ni := range c.nIdxs {
			n := normNext[ni]
			incCur(n.start, n.end)
			if n.start == n.end {
				continue
			}
			for _, at := range atoms {
				if at.curEnd <= n.start || at.curStart >= n.end {
					continue
				}
				if at.isPrev {
					incOrig(at.origStart, at.origEnd)
					continue
				}
				is := n.start
				if at.curStart > is {
					is = at.curStart
				}
				ie := n.end
				if at.curEnd < ie {
					ie = at.curEnd
				}
				incOrig(at.origStart+(is-at.curStart), at.origStart+(ie-at.curStart))
			}
		}
		if !hasOrig {
			for _, ni := range c.nIdxs {
				n := normNext[ni]
				op := mapCurPointToOrig(normPrev, len(orig), n.start)
				incOrig(op, op)
			}
		}
		if !hasOrig || cStart < 0 {
			continue
		}

		local := make([]textEdit, 0, len(c.nIdxs))
		for _, ni := range c.nIdxs {
			n := normNext[ni]
			local = append(local, textEdit{
				start:   n.start - cStart,
				end:     n.end - cStart,
				newText: n.newText,
			})
		}
		finalText := applyTextEdits(cur[cStart:cEnd], local)
		if finalText == orig[oStart:oEnd] {
			continue
		}
		results = append(results, composed{
			edit:     textEdit{start: oStart, end: oEnd, newText: finalText},
			curStart: cStart,
		})
	}

	sort.SliceStable(results, func(i, j int) bool {
		if results[i].edit.start != results[j].edit.start {
			return results[i].edit.start < results[j].edit.start
		}
		if results[i].edit.end != results[j].edit.end {
			return results[i].edit.end < results[j].edit.end
		}
		return results[i].curStart < results[j].curStart
	})
	out := make([]textEdit, 0, len(results))
	for _, r := range results {
		out = append(out, r.edit)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// normalizeTextEdits applies applyTextEdits' selection semantics to edits and
// returns sorted, disjoint, non-noop edits. Same-point insertions are combined
// in stable order; a replacement whose output equals the source slice is
// dropped while still advancing the overlap cursor.
func normalizeTextEdits(src string, edits []textEdit) []textEdit {
	if len(edits) == 0 {
		return nil
	}
	sorted := make([]textEdit, len(edits))
	copy(sorted, edits)
	sort.SliceStable(sorted, func(i, j int) bool {
		if sorted[i].start != sorted[j].start {
			return sorted[i].start < sorted[j].start
		}
		return sorted[i].end < sorted[j].end
	})
	out := make([]textEdit, 0, len(sorted))
	cursor := 0
	for i := 0; i < len(sorted); {
		ed := sorted[i]
		if ed.start < 0 || ed.end < ed.start || ed.end > len(src) {
			i++
			continue
		}
		if ed.start < cursor {
			i++
			continue
		}
		s := ed.start
		j := i
		var ins strings.Builder
		for j < len(sorted) && sorted[j].start == s && sorted[j].end == s {
			ins.WriteString(sorted[j].newText)
			j++
		}
		if j < len(sorted) && sorted[j].start == s {
			rep := sorted[j]
			if rep.end < s || rep.end > len(src) {
				i = j + 1
				continue
			}
			if rep.newText == src[s:rep.end] {
				if ins.Len() > 0 {
					out = append(out, textEdit{start: s, end: s, newText: ins.String()})
				}
			} else {
				combined := ins.String() + rep.newText
				if combined != src[s:rep.end] {
					out = append(out, textEdit{start: s, end: rep.end, newText: combined})
				}
			}
			cursor = rep.end
			j++
			for j < len(sorted) && sorted[j].start == s {
				j++
			}
			i = j
			continue
		}
		if ins.Len() > 0 {
			out = append(out, textEdit{start: s, end: s, newText: ins.String()})
		}
		if s > cursor {
			cursor = s
		}
		i = j
	}
	return out
}

// mapCurPointToOrig maps a zero-length insertion point in cur coordinates to
// an orig position under the normalized prev layer.
func mapCurPointToOrig(normPrev []textEdit, origLen, pos int) int {
	curPos, origPos := 0, 0
	for _, e := range normPrev {
		untouched := e.start - origPos
		if pos <= curPos+untouched {
			return origPos + (pos - curPos)
		}
		curPos += untouched
		origPos = e.start
		outLen := len(e.newText)
		if outLen > 0 && pos < curPos+outLen {
			return e.start
		}
		curPos += outLen
		origPos = e.end
	}
	if pos <= curPos+(origLen-origPos) {
		return origPos + (pos - curPos)
	}
	return origLen
}

// parenRemovalText returns the replacement text for a removed '(' or ')'.
// If deleting the bracket would glue two identifier/keyword/number characters
// together (e.g. "NOT(" + "_Sales..." or "(FlagL" + ")THEN"), a single space
// is inserted instead of an empty string (CAL021).
func parenRemovalText(s string, start, end int) string {
	if identPartRuneBefore(s, start) && identPartRuneAt(s, end) {
		return " "
	}
	return ""
}

// identPartRuneBefore reports whether the rune ending right before idx is an identifier part.
func identPartRuneBefore(s string, idx int) bool {
	if idx <= 0 {
		return false
	}
	r, _ := utf8.DecodeLastRuneInString(s[:idx])
	return cal.IsIdentPartRune(r)
}

// identPartRuneAt reports whether the rune starting at idx is an identifier part.
func identPartRuneAt(s string, idx int) bool {
	if idx < 0 || idx >= len(s) {
		return false
	}
	r, _ := utf8.DecodeRuneInString(s[idx:])
	return cal.IsIdentPartRune(r)
}

type redundantParenPair struct {
	lpIdx      int
	rpIdx      int
	messageKey string // i18n.MsgCAL021* catalog key describing the removal reason
}

// findRedundantParenPairs collects all non-overlapping, non-adjacent redundant
// parenthesis pairs in a single scan. Nested redundant pairs (e.g. ((x)) or
// IF (NOT(x)) THEN) are handled on subsequent fixpoint passes.
func findRedundantParenPairs(tokens []cal.Token, changedLines map[int]bool) []redundantParenPair {
	var pairs []redundantParenPair
	lastEnd := -1

	for i, tok := range tokens {
		if i <= lastEnd {
			continue
		}
		if lastEnd >= 0 && tok.Start <= tokens[lastEnd].End {
			continue
		}
		if tok.Kind != cal.TokLParen {
			continue
		}
		rp := matchParen(tokens, i)
		if rp <= i {
			continue
		}
		if changedLines != nil && (!changedLines[tok.Line] || !changedLines[tokens[rp].Line]) {
			continue
		}

		// Case 1: Double parentheses ((expr)) -> strip the INNER redundant pair so Func((x)) -> Func(x) and ((x)) -> (x).
		innerFirst := cal.NextCode(tokens, i+1)
		if innerFirst != -1 && innerFirst < rp && tokens[innerFirst].Kind == cal.TokLParen {
			innerRP := matchParen(tokens, innerFirst)
			if innerRP > innerFirst && innerRP < rp {
				afterInner := cal.NextCode(tokens, innerRP+1)
				if afterInner == rp && (changedLines == nil || (changedLines[tokens[innerFirst].Line] && changedLines[tokens[innerRP].Line])) {
					pairs = append(pairs, redundantParenPair{lpIdx: innerFirst, rpIdx: innerRP, messageKey: i18n.MsgCAL021DuplicateParens})
					lastEnd = rp
					continue
				}
			}
		}

		prev := cal.PrevCode(tokens, i-1)
		next := cal.NextCode(tokens, rp+1)

		// Never strip parens belonging to a function call or EXIT(val).
		if isCallLParen(tokens, prev) {
			continue
		}

		// Case 2: Whole condition wrapped in parens: IF (expr) THEN, WHILE (expr) DO, UNTIL (expr);
		if prev != -1 && next != -1 {
			if tokens[prev].IsWord("IF") && tokens[next].IsWord("THEN") {
				pairs = append(pairs, redundantParenPair{lpIdx: i, rpIdx: rp, messageKey: i18n.MsgCAL021RedundantIfParens})
				lastEnd = rp
				continue
			}
			if tokens[prev].IsWord("WHILE") && tokens[next].IsWord("DO") {
				pairs = append(pairs, redundantParenPair{lpIdx: i, rpIdx: rp, messageKey: i18n.MsgCAL021RedundantWhileParens})
				lastEnd = rp
				continue
			}
			if tokens[prev].IsWord("UNTIL") && (tokens[next].Kind == cal.TokSemi || tokens[next].IsWord("END") || tokens[next].IsWord("ELSE")) {
				pairs = append(pairs, redundantParenPair{lpIdx: i, rpIdx: rp, messageKey: i18n.MsgCAL021RedundantUntilParens})
				lastEnd = rp
				continue
			}
		}

		// Case 3: Single atomic expression wrapped in parens: (FlagL), (123), (Rec.Field), (TODAY()).
		if isSingleAtom(tokens, i+1, rp) {
			pairs = append(pairs, redundantParenPair{lpIdx: i, rpIdx: rp, messageKey: i18n.MsgCAL021RedundantAtomicParens})
			lastEnd = rp
			continue
		}
	}
	return pairs
}

func matchParen(tokens []cal.Token, lpIdx int) int {
	depth := 0
	for i := lpIdx; i < len(tokens); i++ {
		if tokens[i].Kind == cal.TokLParen {
			depth++
		} else if tokens[i].Kind == cal.TokRParen {
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

func isCallLParen(tokens []cal.Token, prevIdx int) bool {
	if prevIdx < 0 {
		return false
	}
	prev := tokens[prevIdx]
	if prev.Kind == cal.TokQuotedIdent || prev.Kind == cal.TokRBracket || prev.Kind == cal.TokRParen {
		return true
	}
	if prev.Kind == cal.TokIdent {
		if prev.IsWord("EXIT") {
			return true
		}
		// Keywords like IF, AND, OR, NOT, WHILE, UNTIL, CASE, IN, DIV, MOD, XOR are NOT function calls.
		if !cal.IsStatementKeyword(prev.Text) {
			return true
		}
	}
	return false
}

// isSingleAtom reports whether tokens[start:end] is a single atomic primary expression
// (literal, TRUE/FALSE, identifier, member chain A.B, option A::B, array index A[i], or call F(...))
// with NO top-level unary/binary operators or commas.
func isSingleAtom(tokens []cal.Token, start, end int) bool {
	first := cal.NextCode(tokens, start)
	if first == -1 || first >= end {
		return false
	}

	// Must start with literal, TRUE/FALSE, or non-keyword identifier.
	ft := tokens[first]
	switch ft.Kind {
	case cal.TokNumber, cal.TokString, cal.TokQuotedIdent:
		// OK
	case cal.TokIdent:
		if cal.IsStatementKeyword(ft.Text) && !ft.IsWord("TRUE") && !ft.IsWord("FALSE") {
			return false
		}
	default:
		return false
	}

	// Walk remaining tokens at paren/bracket depth 0; allow only '.', '::', '(...)' call args, '[...]' indexers,
	// and identifiers immediately following '.' or '::'.
	pDepth := 0
	bDepth := 0
	prevCode := first
	for i := first + 1; i < end; i++ {
		tok := tokens[i]
		if tok.IsTrivia() {
			continue
		}
		if pDepth > 0 {
			if tok.Kind == cal.TokLParen {
				pDepth++
			} else if tok.Kind == cal.TokRParen {
				pDepth--
			}
			prevCode = i
			continue
		}
		if bDepth > 0 {
			if tok.Kind == cal.TokLBracket {
				bDepth++
			} else if tok.Kind == cal.TokRBracket {
				bDepth--
			}
			prevCode = i
			continue
		}

		switch tok.Kind {
		case cal.TokDot, cal.TokScope:
			// OK
		case cal.TokLParen:
			// Only allowed as call argument list after ident/quoted-ident/']'/')'
			if tokens[prevCode].Kind != cal.TokIdent && tokens[prevCode].Kind != cal.TokQuotedIdent && tokens[prevCode].Kind != cal.TokRBracket {
				return false
			}
			pDepth = 1
		case cal.TokLBracket:
			bDepth = 1
		case cal.TokIdent, cal.TokQuotedIdent:
			if tokens[prevCode].Kind != cal.TokDot && tokens[prevCode].Kind != cal.TokScope {
				return false
			}
		default:
			return false
		}
		prevCode = i
	}

	return pDepth == 0 && bDepth == 0
}
