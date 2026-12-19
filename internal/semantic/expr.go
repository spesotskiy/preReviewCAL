package semantic

import (
	"strings"

	"prereviewcal/internal/cal"
)

type exprValue struct {
	typ         Type
	sym         *Symbol
	with        *WithInfo
	builtin     bool
	builtinName string
	ref         *Reference
}

type exprParser struct {
	m      *Model
	scope  *Scope
	unit   *Unit
	toks   []cal.Token
	pos    int
	record bool
}

func (m *Model) runExprParser(scope *Scope, unit *Unit, toks []cal.Token, record bool, seen map[int]bool) (Type, *Symbol) {
	if len(toks) == 0 {
		return Type{}, nil
	}
	p := &exprParser{m: m, scope: scope, unit: unit, toks: toks, record: record}
	v := p.parseExpr(0)
	if p.pos >= len(toks) {
		// A trailing token after a complete expression is usually a malformed
		// expression or a boundary keyword; keep the inferred type.
	}
	if p.record && v.ref != nil {
		return v.typ, v.ref.Symbol
	}
	return v.typ, v.sym
}

func (p *exprParser) parseExpr(minPrec int) exprValue {
	left := p.parseUnary()
	for p.pos < len(p.toks) {
		op, prec := binaryOperator(p.toks[p.pos])
		if prec == 0 || prec < minPrec {
			break
		}
		p.pos++
		right := p.parseExpr(prec + 1)
		left.typ = combineBinaryType(op, left.typ, right.typ, p.m)
		left.sym = nil
		left.with = nil
		left.builtin = false
		left.builtinName = ""
		left.ref = nil
	}
	return left
}

func binaryOperator(tok cal.Token) (string, int) {
	switch tok.Kind {
	case cal.TokEQ, cal.TokNE, cal.TokLT, cal.TokGT, cal.TokLE, cal.TokGE:
		return tok.Text, 3
	case cal.TokPlus, cal.TokMinus:
		return tok.Text, 4
	case cal.TokStar, cal.TokSlash:
		return tok.Text, 5
	case cal.TokIdent:
		switch strings.ToUpper(tok.Text) {
		case "OR", "XOR":
			return strings.ToUpper(tok.Text), 1
		case "AND":
			return "AND", 2
		case "IN":
			return "IN", 3
		case "DIV", "MOD":
			return strings.ToUpper(tok.Text), 5
		}
	}
	return "", 0
}

func (p *exprParser) parseUnary() exprValue {
	if p.pos >= len(p.toks) {
		return exprValue{}
	}
	tok := p.toks[p.pos]
	if tok.Kind == cal.TokIdent {
		switch strings.ToUpper(tok.Text) {
		case "NOT":
			p.pos++
			v := p.parseUnary()
			v.typ = Type{BaseType: "Boolean"}
			v.sym = nil
			v.ref = nil
			v.with = nil
			return v
		case "TRUE", "FALSE":
			p.pos++
			return exprValue{typ: Type{BaseType: "Boolean"}}
		case "DIV", "MOD", "AND", "OR", "XOR", "IN":
			// Malformed prefix operator: consume and return unknown.
			p.pos++
			return exprValue{}
		}
	}
	if tok.Kind == cal.TokPlus || tok.Kind == cal.TokMinus {
		p.pos++
		v := p.parseUnary()
		return v
	}
	return p.parsePostfix()
}

func (p *exprParser) parsePostfix() exprValue {
	v := p.parsePrimary()
	for p.pos < len(p.toks) {
		tok := p.toks[p.pos]
		switch tok.Kind {
		case cal.TokDot:
			p.pos++
			if p.pos >= len(p.toks) || (p.toks[p.pos].Kind != cal.TokIdent && p.toks[p.pos].Kind != cal.TokQuotedIdent) {
				return exprValue{}
			}
			memberTok := p.toks[p.pos]
			p.pos++
			v = p.m.resolveMemberValue(p.scope, p.unit, v, memberTok, p.record)
		case cal.TokLParen:
			p.pos++
			p.parseCallArgs()
			v = p.applyCall(v)
		case cal.TokLBracket:
			p.pos++
			if p.pos < len(p.toks) && p.toks[p.pos].Kind != cal.TokRBracket {
				p.parseExpr(0)
			}
			if p.pos < len(p.toks) && p.toks[p.pos].Kind == cal.TokRBracket {
				p.pos++
			}
			// Indexing preserves the element/record type (ARRAY declarations
			// already resolve to their element type).
			v.sym = nil
			v.ref = nil
			v.with = nil
		case cal.TokScope:
			p.pos++
			if p.pos >= len(p.toks) || (p.toks[p.pos].Kind != cal.TokIdent && p.toks[p.pos].Kind != cal.TokQuotedIdent) {
				return exprValue{}
			}
			optTok := p.toks[p.pos]
			p.pos++
			v = p.m.resolveOptionValue(p.scope, p.unit, v, optTok, p.record)
		default:
			return v
		}
	}
	return v
}

func (p *exprParser) parsePrimary() exprValue {
	if p.pos >= len(p.toks) {
		return exprValue{}
	}
	tok := p.toks[p.pos]
	switch tok.Kind {
	case cal.TokIdent, cal.TokQuotedIdent:
		p.pos++
		if tok.Kind == cal.TokIdent {
			switch strings.ToUpper(tok.Text) {
			case "TRUE", "FALSE":
				return exprValue{typ: Type{BaseType: "Boolean"}}
			}
		}
		res := p.m.resolveIdentifier(p.scope, tok)
		v := exprValue{typ: res.symbolType(), sym: res.symbol, with: res.with, builtin: res.builtin}
		if v.builtin {
			v.builtinName = tok.IdentName()
		}
		if p.record && p.unit != nil {
			ref := &Reference{
				Model: p.m, Unit: p.unit, Scope: p.scope,
				Name: tok.IdentName(), Lower: strings.ToLower(tok.IdentName()),
				Start: tok.Start, End: tok.End, Role: RefUnqualified,
				Symbol: res.symbol, Type: v.typ, With: res.with, Builtin: res.builtin,
			}
			p.unit.References = append(p.unit.References, ref)
			v.ref = ref
		}
		return v
	case cal.TokString:
		p.pos++
		return exprValue{typ: Type{BaseType: "Text"}}
	case cal.TokNumber:
		p.pos++
		return exprValue{typ: numberLiteralType(tok.Text)}
	case cal.TokLParen:
		p.pos++
		if p.pos < len(p.toks) && p.toks[p.pos].Kind == cal.TokRParen {
			p.pos++
			return exprValue{}
		}
		inner := p.parseExpr(0)
		if p.pos < len(p.toks) && p.toks[p.pos].Kind == cal.TokRParen {
			p.pos++
		}
		return inner
	case cal.TokLBracket:
		p.pos++
		var elem exprValue
		first := true
		for p.pos < len(p.toks) && p.toks[p.pos].Kind != cal.TokRBracket {
			if p.toks[p.pos].Kind == cal.TokComma {
				p.pos++
				continue
			}
			e := p.parseExpr(0)
			if first {
				elem = e
				first = false
			}
			if p.pos < len(p.toks) && p.toks[p.pos].Kind == cal.TokComma {
				p.pos++
				continue
			}
			if p.pos < len(p.toks) && p.toks[p.pos].Kind != cal.TokRBracket {
				// Avoid consuming an unexpected token forever.
				if p.pos < len(p.toks) {
					p.pos++
				}
			}
		}
		if p.pos < len(p.toks) && p.toks[p.pos].Kind == cal.TokRBracket {
			p.pos++
		}
		_ = elem
		return exprValue{typ: Type{BaseType: "Array"}}
	default:
		// Malformed/unknown token: consume one to guarantee progress.
		if p.pos < len(p.toks) {
			p.pos++
		}
		return exprValue{}
	}
}

func (p *exprParser) parseCallArgs() {
	for p.pos < len(p.toks) {
		if p.toks[p.pos].Kind == cal.TokRParen {
			p.pos++
			return
		}
		if p.toks[p.pos].Kind == cal.TokComma {
			p.pos++
			continue
		}
		start := p.pos
		p.parseExpr(0)
		if p.pos == start {
			p.pos++
		}
		if p.pos < len(p.toks) && p.toks[p.pos].Kind == cal.TokComma {
			p.pos++
			continue
		}
		if p.pos < len(p.toks) && p.toks[p.pos].Kind == cal.TokRParen {
			p.pos++
			return
		}
	}
}

func (p *exprParser) applyCall(v exprValue) exprValue {
	if v.sym != nil && v.sym.Kind == SymProcedure {
		if !v.sym.IsExternal {
			if sig := p.m.signatureFor(v.sym.Lower); sig != nil {
				v.typ = sig.ReturnType
			} else {
				v.typ = v.sym.Type
			}
		} else {
			v.typ = Type{}
		}
	} else if v.builtin {
		if rt := builtinReturnType(v.builtinName); rt.Known() {
			v.typ = rt
		}
	} else if v.typ.IsRecord() || v.typ.Schema != nil {
		// Calling a non-procedure value is not typed.
		v.typ = Type{}
	}
	if v.ref != nil {
		v.ref.Role = RefCall
		v.ref.Type = v.typ
	}
	return v
}

func (m *Model) resolveMemberValue(scope *Scope, unit *Unit, base exprValue, tok cal.Token, record bool) exprValue {
	name := tok.IdentName()
	lower := strings.ToLower(name)
	recv := base.typ
	out := exprValue{}
	var refSym *Symbol
	if m != nil && m.Obj != nil {
		if recv.Schema != nil {
			if recv.Schema.HasField(name) {
				refSym = m.fieldSymbol(recv.Schema, name)
				out = exprValue{typ: refSym.Type, sym: refSym}
			} else if recv.Schema.HasProc(name) {
				refSym = m.procSymbolForSchema(recv.Schema, name)
				out = exprValue{sym: refSym, typ: refSym.Type}
				if !refSym.IsExternal {
					if sig := m.signatureFor(refSym.Lower); sig != nil {
						out.typ = sig.ReturnType
					}
				}
			} else if cal.IsRecordMethod(name) || cal.IsObjectZeroArgMethod(name) {
				out = exprValue{typ: builtinMethodReturnType(recv, name), builtin: true, builtinName: name}
			}
		} else if recv.IsRecord() || recv.BaseType != "" {
			if cal.IsRecordMethod(name) || cal.IsObjectZeroArgMethod(name) {
				out = exprValue{typ: builtinMethodReturnType(recv, name), builtin: true, builtinName: name}
			}
		}
	}
	if record && unit != nil {
		recvCopy := recv
		ref := &Reference{
			Model: m, Unit: unit, Scope: scope,
			Name: name, Lower: lower, Start: tok.Start, End: tok.End,
			Role: RefMember, Symbol: refSym, Type: out.typ,
			Receiver: &recvCopy, Builtin: out.builtin,
		}
		if out.sym != nil && out.sym.Kind == SymField {
			ref.With = m.WithAt(tok.Start)
		}
		unit.References = append(unit.References, ref)
		out.ref = ref
	}
	return out
}

func (m *Model) resolveOptionValue(scope *Scope, unit *Unit, base exprValue, tok cal.Token, record bool) exprValue {
	name := tok.IdentName()
	optType := base.typ
	var optSym *Symbol
	if optType.BaseType != "" && (strings.EqualFold(optType.BaseType, "Option") || optType.Field != nil && strings.EqualFold(optType.BaseType, "Option")) {
		canonical := name
		found := false
		if len(optType.OptionValues) > 0 {
			for _, val := range optType.OptionValues {
				if strings.EqualFold(strings.TrimSpace(val), name) {
					canonical = val
					found = true
					break
				}
			}
		} else {
			found = true
		}
		if found {
			optSym = &Symbol{
				Name: canonical, Lower: strings.ToLower(canonical),
				Kind: SymOptionValue, Type: optType, OptionSymbol: base.sym,
				NameStart: -1, NameEnd: -1,
			}
		}
	}
	out := exprValue{typ: optType, sym: optSym}
	if record && unit != nil {
		recvCopy := base.typ
		ref := &Reference{
			Model: m, Unit: unit, Scope: scope,
			Name: name, Lower: strings.ToLower(name), Start: tok.Start, End: tok.End,
			Role: RefOptionMember, Symbol: optSym, Type: optType, Receiver: &recvCopy,
		}
		unit.References = append(unit.References, ref)
		out.ref = ref
	}
	return out
}

func (m *Model) recordMemberReference(unit *Unit, scope *Scope, toks []cal.Token, idx int) {
	if unit == nil || idx < 0 || idx >= len(toks) {
		return
	}
	tok := toks[idx]
	// Reconstruct the receiver type using a forward parse of the expression
	// prefix preceding the dot is not required here: direct/unary/member chain
	// support is enough for leftover FOR/CASE identifiers.
	prev := prevSignificantIndex(toks, idx)
	if prev >= 0 && toks[prev].Kind == cal.TokScope {
		// Option qualifier: resolve base identifier type if direct.
		baseIdx := prevSignificantIndex(toks, prev)
		base := exprValue{}
		if baseIdx >= 0 && (toks[baseIdx].Kind == cal.TokIdent || toks[baseIdx].Kind == cal.TokQuotedIdent) {
			res := m.resolveIdentifier(scope, toks[baseIdx])
			base = exprValue{typ: res.symbolType(), sym: res.symbol}
		}
		out := m.resolveOptionValue(scope, unit, base, tok, true)
		_ = out
		return
	}
	if prev >= 0 && toks[prev].Kind == cal.TokDot {
		base := m.typeBeforeToken(unit, scope, toks, idx)
		out := m.resolveMemberValue(scope, unit, exprValue{typ: base}, tok, true)
		_ = out
		return
	}
	res := m.resolveIdentifier(scope, tok)
	ref := &Reference{
		Model: m, Unit: unit, Scope: scope,
		Name: tok.IdentName(), Lower: strings.ToLower(tok.IdentName()),
		Start: tok.Start, End: tok.End, Role: RefMember,
		Symbol: res.symbol, Type: res.symbolType(), With: res.with, Builtin: res.builtin,
	}
	unit.References = append(unit.References, ref)
}

// typeBeforeToken resolves the type of the receiver expression immediately
// preceding a '.' or '::' at token index idx within toks.
func (m *Model) typeBeforeToken(unit *Unit, scope *Scope, toks []cal.Token, idx int) Type {
	if idx <= 0 {
		return Type{}
	}
	end := prevSignificantIndex(toks, idx)
	if end < 0 {
		return Type{}
	}
	if toks[end].Kind == cal.TokDot || toks[end].Kind == cal.TokScope {
		end = prevSignificantIndex(toks, end)
	}
	if end < 0 {
		return Type{}
	}
	return m.typeOfExprEndingAt(scope, toks, end)
}

func (m *Model) typeOfExprEndingAt(scope *Scope, toks []cal.Token, end int) Type {
	if end < 0 || end >= len(toks) {
		return Type{}
	}
	tok := toks[end]
	switch tok.Kind {
	case cal.TokRParen:
		// Find the opening paren backwards.
		depth := 0
		open := -1
		for i := end; i >= 0; i-- {
			if toks[i].Kind == cal.TokRParen {
				depth++
			} else if toks[i].Kind == cal.TokLParen {
				depth--
				if depth == 0 {
					open = i
					break
				}
			}
		}
		if open < 0 {
			return Type{}
		}
		before := prevSignificantIndex(toks, open)
		if before >= 0 && (toks[before].Kind == cal.TokIdent || toks[before].Kind == cal.TokQuotedIdent) &&
			!(toks[before].Kind == cal.TokIdent && cal.IsStatementKeyword(toks[before].Text)) {
			callee := toks[before]
			prev := prevSignificantIndex(toks, before)
			if prev >= 0 && toks[prev].Kind == cal.TokDot {
				recvEnd := prevSignificantIndex(toks, prev)
				if recvEnd < 0 {
					return Type{}
				}
				recvType := m.typeOfExprEndingAt(scope, toks, recvEnd)
				mv := m.resolveMemberValue(scope, nil, exprValue{typ: recvType}, callee, false)
				return mv.typ
			}
			if prev >= 0 && toks[prev].Kind == cal.TokScope {
				baseEnd := prevSignificantIndex(toks, prev)
				if baseEnd < 0 {
					return Type{}
				}
				baseType := m.typeOfExprEndingAt(scope, toks, baseEnd)
				ov := m.resolveOptionValue(scope, nil, exprValue{typ: baseType}, callee, false)
				return ov.typ
			}
			res := m.resolveIdentifier(scope, callee)
			if res.symbol != nil && res.symbol.Kind == SymProcedure {
				if !res.symbol.IsExternal {
					if sig := m.signatureFor(res.symbol.Lower); sig != nil {
						return sig.ReturnType
					}
					return res.symbol.Type
				}
				return Type{}
			}
			if res.builtin {
				if rt := builtinReturnType(callee.IdentName()); rt.Known() {
					return rt
				}
			}
			return Type{}
		}
		// Grouping parentheses: `(expr)` (also IF/WHILE/UNTIL/EXIT (...) and
		// parenthesized sub-expressions at the start of a token range).
		inner := toks[open+1 : end]
		return m.typeOfTokens(scope, inner)
	case cal.TokRBracket:
		depth := 0
		open := -1
		for i := end; i >= 0; i-- {
			if toks[i].Kind == cal.TokRBracket {
				depth++
			} else if toks[i].Kind == cal.TokLBracket {
				depth--
				if depth == 0 {
					open = i
					break
				}
			}
		}
		if open < 0 {
			return Type{}
		}
		before := prevSignificantIndex(toks, open)
		if before < 0 {
			return Type{}
		}
		return m.typeOfExprEndingAt(scope, toks, before)
	case cal.TokIdent, cal.TokQuotedIdent:
		if tok.Kind == cal.TokIdent {
			switch strings.ToUpper(tok.Text) {
			case "TRUE", "FALSE":
				return Type{BaseType: "Boolean"}
			}
		}
		// Member chain Field after dot.
		prev := prevSignificantIndex(toks, end)
		if prev >= 0 && toks[prev].Kind == cal.TokDot {
			recvEnd := prevSignificantIndex(toks, prev)
			if recvEnd < 0 {
				return Type{}
			}
			recvType := m.typeOfExprEndingAt(scope, toks, recvEnd)
			mv := m.resolveMemberValue(scope, nil, exprValue{typ: recvType}, tok, false)
			return mv.typ
		}
		if prev >= 0 && toks[prev].Kind == cal.TokScope {
			baseEnd := prevSignificantIndex(toks, prev)
			if baseEnd < 0 {
				return Type{}
			}
			baseType := m.typeOfExprEndingAt(scope, toks, baseEnd)
			ov := m.resolveOptionValue(scope, nil, exprValue{typ: baseType}, tok, false)
			return ov.typ
		}
		res := m.resolveIdentifier(scope, tok)
		return res.symbolType()
	case cal.TokString:
		return Type{BaseType: "Text"}
	case cal.TokNumber:
		return numberLiteralType(tok.Text)
	default:
		return Type{}
	}
}

func (m *Model) typeOfTokens(scope *Scope, toks []cal.Token) Type {
	typ, _ := m.runExprParser(scope, nil, toks, false, nil)
	return typ
}

func numberLiteralType(text string) Type {
	up := strings.ToUpper(strings.TrimSpace(text))
	if strings.HasSuffix(up, "DT") {
		return Type{BaseType: "DateTime"}
	}
	if strings.HasSuffix(up, "D") {
		return Type{BaseType: "Date"}
	}
	if strings.HasSuffix(up, "T") {
		return Type{BaseType: "Time"}
	}
	if strings.HasSuffix(up, "L") {
		return Type{BaseType: "Integer"}
	}
	if strings.Contains(up, ".") {
		return Type{BaseType: "Decimal"}
	}
	return Type{BaseType: "Integer"}
}

func combineBinaryType(op string, left, right Type, m *Model) Type {
	switch strings.ToUpper(op) {
	case "=", "<>", "<", ">", "<=", ">=", "AND", "OR", "XOR", "IN":
		return Type{BaseType: "Boolean"}
	case "+":
		if strings.EqualFold(left.BaseType, "Text") || strings.EqualFold(right.BaseType, "Text") {
			return Type{BaseType: "Text"}
		}
		if strings.EqualFold(left.BaseType, "Decimal") || strings.EqualFold(right.BaseType, "Decimal") {
			return Type{BaseType: "Decimal"}
		}
		if strings.EqualFold(left.BaseType, "Date") || strings.EqualFold(right.BaseType, "Date") {
			return Type{BaseType: "Date"}
		}
		if left.Known() {
			return left
		}
		if right.Known() {
			return right
		}
	case "-", "*", "/", "DIV", "MOD":
		if strings.EqualFold(left.BaseType, "Decimal") || strings.EqualFold(right.BaseType, "Decimal") {
			return Type{BaseType: "Decimal"}
		}
		if left.Known() {
			return left
		}
		if right.Known() {
			return right
		}
	}
	if left.Known() {
		return left
	}
	return right
}

func builtinReturnType(name string) Type {
	switch strings.ToUpper(name) {
	case "TODAY", "WORKDATE", "CALCDATE":
		return Type{BaseType: "Date"}
	case "TIME":
		return Type{BaseType: "Time"}
	case "CURRENTDATETIME":
		return Type{BaseType: "DateTime"}
	case "COPYSTR", "STRSUBSTNO", "FORMAT", "LOWERFORM", "UPPERFORM", "CONVERTSTR", "DELCHARS", "USERID", "COMPANYNAME", "APPLICATIONPATH":
		return Type{BaseType: "Text"}
	case "ROUND", "ABS", "POWER", "SQRT":
		return Type{BaseType: "Decimal"}
	case "RANDOM", "SESSIONID", "GETLASTERRORCODE", "OBJECTID":
		return Type{BaseType: "Integer"}
	case "GUIALLOWED", "SELECTLATESTVERSION", "YIELD", "COMMIT":
		return Type{BaseType: "Boolean"}
	}
	return Type{}
}

func builtinMethodReturnType(recv Type, name string) Type {
	switch strings.ToUpper(name) {
	case "FINDSET", "FIND", "FINDFIRST", "FINDLAST", "GET", "INSERT", "MODIFY", "DELETE", "MODIFYALL", "ISEMPTY", "VALIDATE", "TESTFIELD":
		return Type{BaseType: "Boolean"}
	case "COUNT", "COUNTAPPROX", "NEXT":
		return Type{BaseType: "Integer"}
	case "FIELDNO", "FIELDINDEX":
		return Type{BaseType: "Integer"}
	case "FIELDNAME", "FIELDCAPTION":
		return Type{BaseType: "Text"}
	}
	if strings.EqualFold(recv.BaseType, "Record") {
		return Type{}
	}
	return Type{}
}
