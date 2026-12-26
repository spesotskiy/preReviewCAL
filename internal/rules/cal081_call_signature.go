package rules

import (
	"fmt"
	"sort"
	"strings"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/objectfile"
	"prereviewcal/internal/semantic"
)

// CAL081 (call-signature, workspace scope, check-only) validates calls to user
// procedures: argument count, omitted arguments, non-lvalue arguments for VAR
// parameters, provably incompatible argument types, and void procedures used as
// values.
// Callees are procedures of the object itself or public procedures of other
// objects resolved through the WorkspaceIndex. Calls that the semantic model
// resolved to a system builtin (for example a 2-argument EVALUATE when a
// 4-parameter user procedure Evaluate exists) are never reported.
//
// Calls without parentheses are checked only for argument count: a procedure
// with parameters must be called with them. Nothing is ever modified.
func runCallSignatureCheck(model *semantic.Model, obj *objectfile.ObjectFile, ws *objectfile.WorkspaceIndex, fscope *diffscope.FileScope) []Diagnostic {
	if model == nil || obj == nil {
		return nil
	}
	if fscope == nil {
		fscope = diffscope.FullFileScope()
	}
	var diags []Diagnostic
	for _, u := range model.Units {
		if u == nil || len(u.Significant) == 0 || len(u.References) == 0 {
			continue
		}
		if u.BodyStart < 0 || u.BodyEnd > len(obj.Raw) || u.BodyStart >= u.BodyEnd {
			continue
		}
		us := fscope.ProcScope(u.Proc)
		if u.Kind == semantic.UnitTrigger {
			us = fscope.TriggerScope(u.Trigger)
		}
		if us != nil && us.Mode == diffscope.ModeSkip {
			continue
		}
		partial := us != nil && us.Mode == diffscope.ModePartial
		bodyBase := lineStartPos(obj.Raw, u.BodyStart)
		var changed map[int]bool
		if partial {
			changed = us.ChangedBodyLines(obj.Raw[bodyBase:u.BodyEnd])
		}
		keep := func(off int) bool {
			if !partial {
				return true
			}
			return changed[1+strings.Count(obj.Raw[bodyBase:off], "\n")]
		}

		toks := u.Significant
		for _, ref := range u.References {
			if ref == nil || ref.Builtin || ref.Symbol == nil || ref.Symbol.Kind != semantic.SymProcedure {
				continue
			}
			idx := sort.Search(len(toks), func(i int) bool { return toks[i].Start >= ref.Start })
			if idx >= len(toks) || toks[idx].Start != ref.Start {
				continue
			}
			qualified := idx >= 2 && toks[idx-1].Kind == cal.TokDot
			if !qualified && (cal.IsGlobalBuiltin(ref.Name) || isRecordMethodFieldArg(model, ref)) {
				continue
			}
			sig, ok := cal081Callee(model, ref)
			if !ok {
				continue
			}
			for _, d := range cal081CheckCall(model, obj, u, ref, idx, qualified, sig) {
				if keep(d.Start) {
					diags = append(diags, d)
				}
			}
		}
	}
	return diags
}

// cal081Param is one declared parameter of a callee.
type cal081Param struct {
	name  string
	isVar bool
	typ   semantic.Type
}

// cal081Sig is the declaration of a callee, normalized for both own and
// workspace procedures.
type cal081Sig struct {
	name    string
	params  []cal081Param
	retType semantic.Type
	retText string
}

// cal081Callee resolves the declaration targeted by ref. Symbols owned by a
// schema (qualified calls and WITH targets) use that schema's public
// signatures; unqualified calls to the object's own procedures use the
// object symbol table. Event procedures are never checked.
func cal081Callee(model *semantic.Model, ref *semantic.Reference) (cal081Sig, bool) {
	if owner := ref.Symbol.Owner; owner != nil {
		ps, ok := owner.ProcSignatures[ref.Lower]
		if !ok {
			return cal081Sig{}, false
		}
		sig := cal081Sig{name: ps.Name, retText: strings.TrimSpace(ps.ReturnType)}
		for _, p := range ps.Params {
			typeText := strings.TrimSpace(p.TypeText)
			if typeText == "" {
				typeText = p.BaseType
			}
			sig.params = append(sig.params, cal081Param{
				name:  p.Name,
				isVar: p.IsVar,
				typ:   semantic.ParseTypeText(typeText, model.Obj, model.WS),
			})
		}
		sig.retType = semantic.ParseTypeText(sig.retText, model.Obj, model.WS)
		return sig, true
	}
	ps := model.Symbols.ProcSignatures[ref.Lower]
	if ps == nil || ps.IsEvent {
		return cal081Sig{}, false
	}
	sig := cal081Sig{name: ps.Name, retType: ps.ReturnType, retText: strings.TrimSpace(ps.ReturnText)}
	for _, p := range ps.Params {
		sig.params = append(sig.params, cal081Param{name: p.Name, isVar: p.IsVar, typ: p.Type})
	}
	return sig, true
}

// cal081CheckCall validates one resolved call whose name token is toks[idx].
func cal081CheckCall(model *semantic.Model, obj *objectfile.ObjectFile, u *semantic.Unit, ref *semantic.Reference, idx int, qualified bool, sig cal081Sig) []Diagnostic {
	toks := u.Significant
	args, hasParens, ok := semantic.CallArgSpans(toks, idx)
	if !ok {
		return nil
	}
	endIdx := idx
	if hasParens {
		endIdx = cal081CloseParen(toks, idx+1)
		if endIdx < 0 {
			return nil
		}
	}
	callStart := ref.Start
	callEnd := toks[endIdx].End
	var diags []Diagnostic

	if !hasParens && len(sig.params) == 1 && idx+1 < len(toks) && toks[idx+1].Kind == cal.TokAssign {
		// Legacy C/AL property-setter syntax: Obj.Proc := Value (calls 1-arg Proc(Value)).
		return nil
	}
	if (!hasParens && len(sig.params) > 0) || (hasParens && len(args) != len(sig.params)) {
		got := 0
		if hasParens {
			got = len(args)
		}
		// Pages/Codeunits with SourceTable may overload a table procedure with the
		// same name (e.g. Page proc Foo() calling Rec's Foo(arg)). Skip when the
		// SourceTable declares a matching public procedure.
		if !qualified && model.Symbols != nil && model.Symbols.SourceTable > 0 && model.Symbols.ObjectType != "Table" {
			if st := semantic.LookupTableSchema(model.Obj, model.WS, model.Symbols.SourceTable); st != nil {
				if ps, ok := st.ProcSignatures[ref.Lower]; ok && len(ps.Params) == got {
					return nil
				}
			}
		}
		diags = append(diags, newDiag(config.RuleCallSignature, SeverityError, obj.LineOfOffset(callStart), false,
			i18n.MsgCAL081ArgCount, sig.name, len(sig.params), got).withSpan(callStart, callEnd))
	}

	if !sig.retType.Known() && sig.retText == "" {
		exprStart := idx
		if qualified {
			exprStart = semantic.ChainRootIdx(toks, idx-2)
		}
		if exprStart >= 0 && cal081ValueContext(toks, exprStart, endIdx) {
			start := toks[exprStart].Start
			diags = append(diags, newDiag(config.RuleCallSignature, SeverityError, obj.LineOfOffset(start), false,
				i18n.MsgCAL081VoidInExpr, sig.name).withSpan(start, callEnd))
		}
	}

	if !hasParens || len(args) != len(sig.params) {
		return diags
	}
	used := make(map[int]bool)
	for k, span := range args {
		if span[0] >= span[1] {
			if c := cal081SkipComma(toks, span[0], used); c >= 0 {
				used[c] = true
				diags = append(diags, newDiag(config.RuleCallSignature, SeverityError, obj.LineOfOffset(toks[c].Start), false,
					i18n.MsgCAL081MissingArg, sig.name, k+1, sig.params[k].name).withSpan(toks[c].Start, toks[c].End))
			}
			continue
		}
		argToks := toks[span[0]:span[1]]
		argStart := argToks[0].Start
		argEnd := argToks[len(argToks)-1].End
		param := sig.params[k]
		if param.isVar && !semantic.IsVarArgAssignable(argToks) {
			argText := strings.TrimSpace(obj.Raw[argStart:argEnd])
			diags = append(diags, newDiag(config.RuleCallSignature, SeverityError, obj.LineOfOffset(argStart), false,
				i18n.MsgCAL081VarArgNotAssignable, k+1, argText, sig.name).withSpan(argStart, argEnd))
			continue
		}
		if !param.typ.Known() {
			continue
		}
		argType := model.TypeOfExpression(ref.Scope, argStart, argEnd)
		if !argType.Known() || semantic.TypesCompatibleForParam(argType, param.typ) {
			continue
		}
		argText := strings.TrimSpace(obj.Raw[argStart:argEnd])
		diags = append(diags, newDiag(config.RuleCallSignature, SeverityError, obj.LineOfOffset(argStart), false,
			i18n.MsgCAL081ArgTypeMismatch, k+1, argText, sig.name, cal081TypeLabel(argType), cal081TypeLabel(param.typ)).
			withSpan(argStart, argEnd))
	}
	return diags
}

// cal081SkipComma returns the index of the comma to highlight for an omitted
// argument whose empty position is pos, the index of the ',' or ')' that ends
// it. The comma before pos is preferred, then the one after it. A comma already
// highlighted for another omitted argument is used only when no other is left.
// It returns -1 when neither neighbour is a comma.
func cal081SkipComma(toks []cal.Token, pos int, used map[int]bool) int {
	cands := [2]int{pos - 1, pos}
	for _, c := range cands {
		if c >= 0 && c < len(toks) && toks[c].Kind == cal.TokComma && !used[c] {
			return c
		}
	}
	for _, c := range cands {
		if c >= 0 && c < len(toks) && toks[c].Kind == cal.TokComma {
			return c
		}
	}
	return -1
}

// cal081CloseParen returns the index of the ')' matching the '(' at open, or -1.
func cal081CloseParen(toks []cal.Token, open int) int {
	depth := 0
	for i := open; i < len(toks); i++ {
		switch toks[i].Kind {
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

// cal081ValueContext reports whether the call expression spanning
// toks[start] through toks[endIdx] is used as a value: an operand of an
// assignment, a condition, an argument or an operator. A call that starts a
// statement, or follows THEN, ELSE, DO, ':' or ';', is a statement.
func cal081ValueContext(toks []cal.Token, start, endIdx int) bool {
	if pre := start - 1; pre >= 0 {
		switch t := toks[pre]; t.Kind {
		case cal.TokAssign, cal.TokPlusAssign, cal.TokMinusAssign, cal.TokMulAssign, cal.TokDivAssign,
			cal.TokLParen, cal.TokComma,
			cal.TokEQ, cal.TokNE, cal.TokLT, cal.TokGT, cal.TokLE, cal.TokGE,
			cal.TokPlus, cal.TokMinus, cal.TokStar, cal.TokSlash:
			return true
		case cal.TokIdent:
			if cal081IsValueWord(t.Text) {
				return true
			}
		}
	}
	if post := endIdx + 1; post < len(toks) {
		switch t := toks[post]; t.Kind {
		case cal.TokEQ, cal.TokNE, cal.TokLT, cal.TokGT, cal.TokLE, cal.TokGE,
			cal.TokPlus, cal.TokMinus, cal.TokStar, cal.TokSlash, cal.TokDot:
			return true
		case cal.TokIdent:
			return cal081IsPostBinaryWord(t.Text)
		}
	}
	return false
}

// cal081IsPostBinaryWord reports word operators that consume the preceding
// expression as their left-hand operand (unlike IF/WHILE/UNTIL/CASE/WITH which
// begin a new clause after a statement).
func cal081IsPostBinaryWord(word string) bool {
	switch strings.ToUpper(word) {
	case "AND", "OR", "XOR", "DIV", "MOD", "IN":
		return true
	}
	return false
}

// cal081IsValueWord reports keywords that introduce a value (conditions,
// selectors) and word operators. EXIT(...) is covered by its '('.
func cal081IsValueWord(word string) bool {
	switch strings.ToUpper(word) {
	case "IF", "WHILE", "UNTIL", "CASE", "WITH",
		"AND", "OR", "XOR", "NOT", "DIV", "MOD", "IN":
		return true
	}
	return false
}

// cal081TypeLabel renders a semantic type for diagnostics, including the
// object ID for object-bound types (for example "Record 27"). For scalar types
// SubtypeID carries the declared length (Text[50]), so it is not shown.
func cal081TypeLabel(t semantic.Type) string {
	switch strings.ToLower(t.BaseType) {
	case "record", "codeunit", "page", "report", "query", "xmlport", "port", "form":
		if t.SubtypeID > 0 {
			return fmt.Sprintf("%s %d", t.BaseType, t.SubtypeID)
		}
	}
	return t.BaseType
}
