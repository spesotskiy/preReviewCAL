package rules

import (
	"strings"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/objectfile"
)

// CAL058 (AL AA0136): detect unreachable code after an unconditional EXIT or
// ERROR inside a statement sequence (BEGIN..END, REPEAT..UNTIL body, CASE ELSE).
// Check-only rule: never modifies file bytes; one SeverityWarning per dead tail
// on the first unreachable statement. Runs in Pass 10 on the final text.

// cal058Stmt is one parsed C/AL statement of a sequence.
type cal058Stmt struct {
	first      int    // index of the statement's first code token (-1 for empty)
	next       int    // token index where the next statement parsing resumes
	terminates bool   // the statement unconditionally leaves the flow
	termWord   string // "EXIT" / "ERROR" - the keyword behind the termination
	empty      bool   // statement consists only of ';'
	ok         bool
}

// cal058Analyzer is a recursive-descent, statement-level flow analyzer over the
// tokens of one procedure/trigger body. Statements that cannot be parsed stop
// the enclosing sequence analysis instead of producing guesses (zero false
// positives is mandatory).
type cal058Analyzer struct {
	tokens       []cal.Token
	shadowError  bool // a declared variable named "error" shadows the builtin
	changedLines map[int]bool
	obj          *objectfile.ObjectFile
	fileBase     int
	diags        []Diagnostic
}

// cal058FirstCode returns the first code token index in [start, limit), or -1.
func cal058FirstCode(tokens []cal.Token, start, limit int) int {
	return nextCodeBefore(tokens, start, limit)
}

// cal058SemisAfter consumes a consecutive run of ';' starting at/after from
// (bounded by limit) and returns the resume index after the last one.
func (a *cal058Analyzer) cal058SemisAfter(from, limit int) int {
	i := from
	for {
		nn := cal058FirstCode(a.tokens, i, limit)
		if nn == -1 || a.tokens[nn].Kind != cal.TokSemi {
			return i
		}
		i = nn + 1
	}
}

// cal058ParseSimple parses one simple statement (no leading control keyword)
// from the code token start: consumes tokens until ';' at depth 0 (plus a
// consecutive ';' run) or up to a boundary END / ELSE / UNTIL / ':' token.
func (a *cal058Analyzer) cal058ParseSimple(start, limit int) cal058Stmt {
	st := cal058Stmt{first: start, ok: true}
	p, b := 0, 0
	codeSeen := false
	for i := start; i < limit && i < len(a.tokens); i++ {
		t := a.tokens[i]
		if t.IsTrivia() {
			continue
		}
		switch t.Kind {
		case cal.TokLParen:
			p++
			codeSeen = true
			continue
		case cal.TokRParen:
			if p > 0 {
				p--
			}
			codeSeen = true
			continue
		case cal.TokLBracket:
			b++
			codeSeen = true
			continue
		case cal.TokRBracket:
			if b > 0 {
				b--
			}
			codeSeen = true
			continue
		}
		if p != 0 || b != 0 {
			codeSeen = true
			continue
		}
		if t.Kind == cal.TokSemi {
			if !codeSeen {
				st.empty = true
			}
			st.next = a.cal058SemisAfter(i+1, limit)
			return st
		}
		if t.Kind == cal.TokColon {
			// Unexpected arm-label separator outside CASE parsing: stop the
			// enclosing sequence, never guess.
			st.ok = false
			return st
		}
		if !isMemberAccess(a.tokens, i) && (t.IsWord("END") || t.IsWord("ELSE") || t.IsWord("UNTIL")) {
			// Statement without ';' before a block boundary: valid at block end.
			st.next = i
			return st
		}
		codeSeen = true
	}
	// Ran out (up to limit or EOF) without a terminator.
	if !codeSeen {
		st.next = limit
		return st
	}
	st.next = limit
	return st
}

// cal058Terminator checks whether the first token of a simple statement makes
// it unconditionally terminating (EXIT or the unqualified builtin ERROR call).
func (a *cal058Analyzer) cal058Terminator(start int) (bool, string) {
	t := a.tokens[start]
	if t.Kind != cal.TokIdent || isMemberAccess(a.tokens, start) {
		return false, ""
	}
	if strings.EqualFold(t.Text, "EXIT") {
		return true, "EXIT"
	}
	if strings.EqualFold(t.Text, "ERROR") && !a.shadowError {
		nxt := cal.NextCode(a.tokens, start+1)
		if nxt != -1 && nxt < len(a.tokens) && a.tokens[nxt].Kind == cal.TokLParen {
			return true, "ERROR"
		}
	}
	return false, ""
}

// cal058ParseStatement parses exactly one statement starting at the code
// token start (must be < limit).
func (a *cal058Analyzer) cal058ParseStatement(start, limit int) cal058Stmt {
	switch {
	case isStructWord(a.tokens, start, "BEGIN"):
		return a.cal058ParseBegin(start, limit)
	case isStructWord(a.tokens, start, "IF"):
		return a.cal058ParseIf(start, limit)
	case isStructWord(a.tokens, start, "CASE"):
		return a.cal058ParseCase(start, limit)
	case isStructWord(a.tokens, start, "REPEAT"):
		return a.cal058ParseRepeat(start, limit)
	case isStructWord(a.tokens, start, "FOR"), isStructWord(a.tokens, start, "WHILE"), isStructWord(a.tokens, start, "WITH"):
		return a.cal058ParseDo(start, limit)
	default:
		st := a.cal058ParseSimple(start, limit)
		if st.ok && !st.empty {
			st.terminates, st.termWord = a.cal058Terminator(start)
		}
		return st
	}
}

// cal058ParseBegin parses BEGIN ... END [;]: the inner sequence is analyzed for
// dead tails; the block itself terminates iff a statement in it did.
func (a *cal058Analyzer) cal058ParseBegin(start, limit int) cal058Stmt {
	endIdx := matchBlockEnd(a.tokens, start)
	if endIdx == -1 || endIdx >= limit {
		return cal058Stmt{ok: false}
	}
	term, termWord := a.cal058ParseSequence(start+1, endIdx)
	next := a.cal058SemisAfter(endIdx+1, limit)
	return cal058Stmt{first: start, next: next, terminates: term, termWord: termWord, ok: true}
}

// cal058ParseSequence analyzes statements in [start, endIdx) and reports one
// diagnostic on the first non-empty statement following a terminating one.
// It returns whether the sequence terminates and the terminating keyword.
func (a *cal058Analyzer) cal058ParseSequence(start, endIdx int) (bool, string) {
	terminated := false
	termWord := ""
	i := cal058FirstCode(a.tokens, start, endIdx)
	for i != -1 {
		st := a.cal058ParseStatement(i, endIdx)
		if !st.ok || st.next <= i {
			// Unparseable tail: stop without further claims.
			return terminated, termWord
		}
		if !st.empty {
			if terminated {
				a.cal058Report(i, termWord)
				// Skip the rest of this dead tail: only the first unreachable
				// statement of a sequence is reported (no spam).
				return true, termWord
			}
			if st.terminates {
				terminated = true
				termWord = st.termWord
			}
		}
		i = cal058FirstCode(a.tokens, st.next, endIdx)
	}
	return terminated, termWord
}

func (a *cal058Analyzer) cal058ParseIf(start, limit int) cal058Stmt {
	thenIdx := findCondCloserLimited(a.tokens, start+1, limit, "THEN")
	if thenIdx == -1 {
		return cal058Stmt{ok: false}
	}
	tStart := cal058FirstCode(a.tokens, thenIdx+1, limit)
	if tStart == -1 {
		return cal058Stmt{ok: false}
	}
	thenSt := a.cal058ParseStatement(tStart, limit)
	if !thenSt.ok {
		return cal058Stmt{ok: false}
	}
	st := cal058Stmt{first: start, next: thenSt.next, ok: true}
	el := cal058FirstCode(a.tokens, thenSt.next, limit)
	if el != -1 && isStructWord(a.tokens, el, "ELSE") {
		eStart := cal058FirstCode(a.tokens, el+1, limit)
		if eStart == -1 {
			return cal058Stmt{ok: false}
		}
		elseSt := a.cal058ParseStatement(eStart, limit)
		if !elseSt.ok {
			return cal058Stmt{ok: false}
		}
		st.next = elseSt.next
		st.terminates = thenSt.terminates && elseSt.terminates
		if st.terminates {
			st.termWord = thenSt.termWord
			if st.termWord == "" {
				st.termWord = elseSt.termWord
			}
		}
	}
	return st
}

func (a *cal058Analyzer) cal058ParseRepeat(start, limit int) cal058Stmt {
	untilIdx := matchBlockEnd(a.tokens, start)
	if untilIdx == -1 || untilIdx >= limit || !isStructWord(a.tokens, untilIdx, "UNTIL") {
		return cal058Stmt{ok: false}
	}
	term, termWord := a.cal058ParseSequence(start+1, untilIdx)
	// Skip the UNTIL condition up to ';' or a block terminator.
	cond := a.cal058ParseSimple(untilIdx+1, limit)
	if !cond.ok {
		return cal058Stmt{ok: false}
	}
	return cal058Stmt{first: start, next: cond.next, terminates: term, termWord: termWord, ok: true}
}

func (a *cal058Analyzer) cal058ParseDo(start, limit int) cal058Stmt {
	doIdx := findCondCloserLimited(a.tokens, start+1, limit, "DO")
	if doIdx == -1 {
		return cal058Stmt{ok: false}
	}
	bStart := cal058FirstCode(a.tokens, doIdx+1, limit)
	if bStart == -1 {
		return cal058Stmt{ok: false}
	}
	body := a.cal058ParseStatement(bStart, limit)
	if !body.ok {
		return cal058Stmt{ok: false}
	}
	st := cal058Stmt{first: start, next: body.next, ok: true}
	// FOR/WHILE may execute zero times; WITH runs its body exactly once.
	if isStructWord(a.tokens, start, "WITH") {
		st.terminates = body.terminates
		st.termWord = body.termWord
	}
	return st
}

func (a *cal058Analyzer) cal058ParseCase(start, limit int) cal058Stmt {
	endIdx := matchBlockEnd(a.tokens, start)
	if endIdx == -1 || endIdx >= limit {
		return cal058Stmt{ok: false}
	}
	ofIdx := findCondCloserLimited(a.tokens, start+1, endIdx, "OF")
	if ofIdx == -1 {
		return cal058Stmt{ok: false}
	}
	i := cal058FirstCode(a.tokens, ofIdx+1, endIdx)
	for i != -1 {
		if isStructWord(a.tokens, i, "ELSE") {
			// CASE ELSE may hold multiple statements up to END (no BEGIN needed).
			a.cal058ParseSequence(i+1, endIdx)
			break
		}
		if isStructWord(a.tokens, i, "END") {
			break
		}
		// Arm labels: scan for the arm ':' at depth 0 ('::' is TokScope, so
		// Opt::Val labels are not mistaken for separators).
		colon := -1
		p, b := 0, 0
		for j := i; j < endIdx; j++ {
			t := a.tokens[j]
			if t.IsTrivia() {
				continue
			}
			switch t.Kind {
			case cal.TokLParen:
				p++
				continue
			case cal.TokRParen:
				if p > 0 {
					p--
				}
				continue
			case cal.TokLBracket:
				b++
				continue
			case cal.TokRBracket:
				if b > 0 {
					b--
				}
				continue
			}
			if p == 0 && b == 0 && t.Kind == cal.TokColon {
				colon = j
				break
			}
		}
		if colon == -1 {
			return cal058Stmt{ok: false}
		}
		armStart := cal058FirstCode(a.tokens, colon+1, endIdx)
		if armStart == -1 {
			return cal058Stmt{ok: false}
		}
		arm := a.cal058ParseStatement(armStart, endIdx)
		if !arm.ok || arm.next <= armStart {
			return cal058Stmt{ok: false}
		}
		i = cal058FirstCode(a.tokens, arm.next, endIdx)
	}
	// Conservatively non-terminating: any arm may be skipped at runtime.
	return cal058Stmt{first: start, next: a.cal058SemisAfter(endIdx+1, limit), ok: true}
}

// cal058Report emits the single warning for the first unreachable statement
// of a dead tail, gated by the diff scope's changed lines.
func (a *cal058Analyzer) cal058Report(idx int, termWord string) {
	tok := a.tokens[idx]
	if a.changedLines != nil && !a.changedLines[tok.Line] {
		return
	}
	a.diags = append(a.diags, newDiag(config.RuleUnreachableCode, SeverityWarning,
		a.obj.LineOfOffset(a.fileBase+tok.Start), false, i18n.MsgCAL058UnreachableAfter, termWord).
		withSpan(a.fileBase+tok.Start, a.fileBase+tok.End))
}

// cal058AnalyzeBody parses the outer BEGIN...END of one body and reports dead
// code in every reachable statement sequence (all diagnostics have Fixed: false).
func cal058AnalyzeBody(body string, shadowError bool, changedLines map[int]bool, obj *objectfile.ObjectFile, fileBaseOffset int) []Diagnostic {
	return cal058AnalyzeBodyWithCache(body, shadowError, changedLines, obj, fileBaseOffset, nil, 0, 0)
}

func cal058AnalyzeBodyWithCache(body string, shadowError bool, changedLines map[int]bool, obj *objectfile.ObjectFile, fileBaseOffset int, cache *unitBodyCache, kind unitKind, index int) []Diagnostic {
	// The only terminating statements recognized are EXIT and ERROR(...)
	// (see cal058Terminator); a body with neither keyword has no dead code.
	if !containsFoldASCIIWord(body, "exit") && !containsFoldASCIIWord(body, "error") {
		return nil
	}
	var tokens []cal.Token
	if cache != nil {
		tokens = cache.tokensForUnit(obj, kind, index, body)
	} else {
		tokens = cal.Lex(body)
	}
	an := &cal058Analyzer{
		tokens:       tokens,
		shadowError:  shadowError,
		changedLines: changedLines,
		obj:          obj,
		fileBase:     fileBaseOffset,
	}
	first := cal058FirstCode(tokens, 0, len(tokens))
	if first == -1 || !isStructWord(tokens, first, "BEGIN") {
		return nil
	}
	endIdx := matchBlockEnd(tokens, first)
	if endIdx == -1 {
		return nil
	}
	an.cal058ParseSequence(first+1, endIdx)
	return an.diags
}

// cal058ErrorShadowed reports whether a local/global/param variable named
// "Error" shadows the builtin ERROR function in this unit's scope.
func cal058ErrorShadowed(cs *cal.CodeSection, localVars *cal.VarSection, params []*cal.VarDecl, retVar *cal.VarDecl) bool {
	nameShadowed := func(vs *cal.VarSection) bool {
		if vs == nil {
			return false
		}
		for _, v := range vs.Decls {
			if strings.EqualFold(v.Name, "Error") {
				return true
			}
		}
		return false
	}
	if nameShadowed(localVars) {
		return true
	}
	for _, p := range params {
		if p != nil && strings.EqualFold(p.Name, "Error") {
			return true
		}
	}
	if retVar != nil && strings.EqualFold(retVar.Name, "Error") {
		return true
	}
	if cs != nil && cs.GlobalVars != nil {
		return nameShadowed(cs.GlobalVars)
	}
	return false
}

// runUnreachableCodeCheck is the read-only CAL058 pass over the final file
// text, scoping units exactly like runOverlongLineCheck (ModeSkip units are
// ignored, ModePartial reports only on changed body lines).
func runUnreachableCodeCheck(obj *objectfile.ObjectFile, cfg *config.Config, fscope *diffscope.FileScope) []Diagnostic {
	return runUnreachableCodeCheckWithCache(obj, cfg, fscope, nil)
}

func runUnreachableCodeCheckWithCache(obj *objectfile.ObjectFile, cfg *config.Config, fscope *diffscope.FileScope, cache *unitBodyCache) []Diagnostic {
	if !cfg.IsRuleEnabled(config.RuleUnreachableCode) {
		return nil
	}
	var cs *cal.CodeSection
	if obj.Code != nil {
		cs = obj.CodeSection()
	}
	var diags []Diagnostic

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
		if !containsFoldASCIIWord(body, "exit") && !containsFoldASCIIWord(body, "error") {
			continue
		}
		var changedLines map[int]bool
		if us.Mode == diffscope.ModePartial {
			changedLines = us.ChangedBodyLines(body)
		}
		diags = append(diags, cal058AnalyzeBodyWithCache(body, cal058ErrorShadowed(cs, td.LocalVars, nil, nil),
			changedLines, obj, tr.StartOffset+bodySliceStart, cache, unitTrigger, ti)...)
	}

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
			if !containsFoldASCIIWord(body, "exit") && !containsFoldASCIIWord(body, "error") {
				continue
			}
			var changedLines map[int]bool
			if us.Mode == diffscope.ModePartial {
				changedLines = us.ChangedBodyLines(body)
			}
			diags = append(diags, cal058AnalyzeBodyWithCache(body, cal058ErrorShadowed(cs, proc.LocalVars, proc.Params, proc.ReturnVar),
				changedLines, obj, obj.Code.StartOffset+bodyLineStart, cache, unitProcedure, pi)...)
		}
	}

	return diags
}
