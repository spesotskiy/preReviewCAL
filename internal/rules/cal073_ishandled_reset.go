package rules

import (
	"strings"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/objectfile"
)

// CAL073 (AL LC0071, check-only): an [EventSubscriber] procedure must not
// reset its VAR handled flag parameter (IsHandled / Handled / ...Handled[Suffix])
// back to FALSE, because that would allow another subscriber — or the caller —
// to process the event again. The first version flags only the two unambiguous
// forms:
//
//	IsHandled := FALSE;   (RHS is literally FALSE and nothing else)
//	CLEAR(IsHandled);
//
// Reports SeverityWarning with Fixed=false on the exact byte span and NEVER
// modifies file bytes. Arbitrary RHS expressions (IsHandled OR CondL,
// CheckSomething(), ...) are deliberately not flagged until data-flow analysis
// exists.
//
// Never flagged: [Integration]/[Business]/[IntegrationEvent]/[BusinessEvent]
// publishers (they legitimately initialise the flag), ordinary procedures,
// non-VAR handled parameters, same-named locals, and same-named record fields
// (qualified Rec.IsHandled, or an unqualified name inside an active WITH block
// where it may refer to a field of the WITH target).

// runIsHandledResetCheck scans [EventSubscriber] procedures of obj for resets
// of their VAR handled parameters (CAL073). Nil obj yields no diagnostics;
// nil cfg defaults the parameter suffix to "P" and nil fscope means full-file
// scope.
func runIsHandledResetCheck(obj *objectfile.ObjectFile, cfg *config.Config, fscope *diffscope.FileScope) []Diagnostic {
	return runIsHandledResetCheckWithCache(obj, cfg, fscope, nil)
}

func runIsHandledResetCheckWithCache(obj *objectfile.ObjectFile, cfg *config.Config, fscope *diffscope.FileScope, cache *unitBodyCache) []Diagnostic {
	if obj == nil {
		return nil
	}
	paramSuffix := "P"
	if cfg != nil {
		paramSuffix = cfg.ParamSuffix()
	}
	if fscope == nil {
		fscope = diffscope.FullFileScope()
	}
	cs := obj.CodeSection()
	if cs == nil || obj.Code == nil {
		return nil
	}
	osym := cache.symbolsFor(obj, cs)

	var diags []Diagnostic
	for pi, proc := range cs.Procedures {
		if proc == nil || !proc.IsEventSubscriber() {
			continue
		}
		if proc.BodyStart < 0 || proc.BodyEnd <= proc.BodyStart ||
			proc.BodyStart > len(obj.Code.Raw) || proc.BodyEnd > len(obj.Code.Raw) {
			continue
		}
		us := fscope.ProcScope(proc)
		if us != nil && us.Mode == diffscope.ModeSkip {
			continue
		}
		handled := cal073HandledParams(proc, paramSuffix)
		if len(handled) == 0 {
			continue
		}
		bodyLineStart, bodyEnd := procBodySpan(obj.Code.Raw, proc)
		if bodyLineStart < 0 || bodyEnd <= bodyLineStart {
			continue
		}
		bodyBase := obj.Code.StartOffset + bodyLineStart
		body := obj.Code.Raw[bodyLineStart:bodyEnd]
		var changedLines map[int]bool
		if us != nil && us.Mode == diffscope.ModePartial {
			changedLines = us.ChangedBodyLines(body)
		}
		var scope *localScope
		var tokens []cal.Token
		var withContexts []*withRecordContext
		if cache != nil {
			scope = cache.scopeForUnit(obj, unitProcedure, pi, proc.Params, proc.ReturnVar, proc.LocalVars, osym)
			tokens = cache.tokensForUnit(obj, unitProcedure, pi, body)
			withContexts, _ = cache.withContextsForUnit(obj, unitProcedure, pi, tokens, nil, scope, osym)
		} else {
			scope = buildLocalScope(proc.Params, proc.ReturnVar, proc.LocalVars, osym)
			tokens = cal.Lex(body)
			withContexts = lexicalWithContexts(tokens, obj, nil, scope, osym)
		}
		clearShadowed := scope != nil && scope.knownName("clear")

		for i := range tokens {
			tok := &tokens[i]
			// Pattern 1: <param> := FALSE [terminator]
			if tok.Kind == cal.TokIdent || tok.Kind == cal.TokQuotedIdent {
				if param, ok := handled[strings.ToLower(tok.IdentName())]; ok &&
					!isMemberAccess(tokens, i) &&
					!withContextAt(withContexts, i).active {
					if d, ok := cal073AssignReset(obj, tokens, i, bodyBase, param, proc); ok {
						if changedLines == nil || changedLines[tok.Line] {
							diags = append(diags, d)
						}
						continue
					}
				}
			}
			// Pattern 2: CLEAR(<param>)
			if tok.Kind == cal.TokIdent && tok.IsWord("CLEAR") && !clearShadowed &&
				!isMemberAccess(tokens, i) &&
				!withContextAt(withContexts, i).active {
				if d, ok := cal073ClearReset(obj, tokens, i, bodyBase, handled, proc); ok {
					if changedLines == nil || changedLines[tok.Line] {
						diags = append(diags, d)
					}
				}
			}
		}
	}
	return diags
}

// cal073HandledParams returns the VAR handled-flag parameters of proc keyed by
// lowercased name. A parameter whose name is shadowed by a local variable is
// ignored: unqualified references then denote the local, not the parameter.
func cal073HandledParams(proc *cal.ProcDecl, paramSuffix string) map[string]*cal.VarDecl {
	localNames := make(map[string]bool)
	if proc.LocalVars != nil {
		for _, v := range proc.LocalVars.Decls {
			if v != nil {
				localNames[strings.ToLower(v.Name)] = true
			}
		}
	}
	out := make(map[string]*cal.VarDecl)
	for _, param := range proc.Params {
		if param == nil || !param.IsVarParam {
			continue
		}
		if !isHandledFlagParam(param, paramSuffix) {
			continue
		}
		lower := strings.ToLower(param.Name)
		if localNames[lower] {
			continue
		}
		if _, dup := out[lower]; !dup {
			out[lower] = param
		}
	}
	return out
}

// cal073AssignReset checks Pattern 1 at LHS token index lhsIdx:
// <param> := FALSE followed immediately by a statement terminator (';', END,
// ELSE, UNTIL or end of body). Anything else on the RHS (FALSE OR ...,
// FALSE = ..., a call, ...) is not flagged.
func cal073AssignReset(obj *objectfile.ObjectFile, tokens []cal.Token, lhsIdx, bodyBase int, param *cal.VarDecl, proc *cal.ProcDecl) (Diagnostic, bool) {
	assignIdx := cal.NextCode(tokens, lhsIdx+1)
	if assignIdx == -1 || tokens[assignIdx].Kind != cal.TokAssign {
		return Diagnostic{}, false
	}
	falseIdx := cal.NextCode(tokens, assignIdx+1)
	if falseIdx == -1 || !tokens[falseIdx].IsWord("FALSE") {
		return Diagnostic{}, false
	}
	if next := cal.NextCode(tokens, falseIdx+1); next != -1 {
		nt := &tokens[next]
		if nt.Kind != cal.TokSemi && !nt.IsWord("END") && !nt.IsWord("ELSE") && !nt.IsWord("UNTIL") {
			return Diagnostic{}, false
		}
	}
	lhs := &tokens[lhsIdx]
	falseTok := &tokens[falseIdx]
	line := obj.LineOfOffset(bodyBase + lhs.Start)
	return newDiag(config.RuleIsHandledReset, SeverityWarning, line, false,
		i18n.MsgCAL073IsHandledReset, param.Name, proc.Name).
		withSpan(bodyBase+lhs.Start, bodyBase+falseTok.End), true
}

// cal073ClearReset checks Pattern 2 at CLEAR token index clearIdx:
// CLEAR(<param>) where the closing parenthesis immediately follows the single
// unqualified parameter argument (no member access, no extra arguments).
func cal073ClearReset(obj *objectfile.ObjectFile, tokens []cal.Token, clearIdx, bodyBase int, handled map[string]*cal.VarDecl, proc *cal.ProcDecl) (Diagnostic, bool) {
	lpIdx := cal.NextCode(tokens, clearIdx+1)
	if lpIdx == -1 || tokens[lpIdx].Kind != cal.TokLParen {
		return Diagnostic{}, false
	}
	argIdx := cal.NextCode(tokens, lpIdx+1)
	if argIdx == -1 {
		return Diagnostic{}, false
	}
	arg := &tokens[argIdx]
	if arg.Kind != cal.TokIdent && arg.Kind != cal.TokQuotedIdent {
		return Diagnostic{}, false
	}
	param, ok := handled[strings.ToLower(arg.IdentName())]
	if !ok {
		return Diagnostic{}, false
	}
	rpIdx := cal.NextCode(tokens, argIdx+1)
	if rpIdx == -1 || tokens[rpIdx].Kind != cal.TokRParen {
		return Diagnostic{}, false
	}
	clearTok := &tokens[clearIdx]
	rpTok := &tokens[rpIdx]
	line := obj.LineOfOffset(bodyBase + clearTok.Start)
	return newDiag(config.RuleIsHandledReset, SeverityWarning, line, false,
		i18n.MsgCAL073IsHandledReset, param.Name, proc.Name).
		withSpan(bodyBase+clearTok.Start, bodyBase+rpTok.End), true
}
