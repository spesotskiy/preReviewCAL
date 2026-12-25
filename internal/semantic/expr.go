package semantic

import (
	"strings"

	"prereviewcal/internal/cal"
)

type exprValue struct {
	typ         Type
	sym         *Symbol
	builtin     bool
	builtinName string
	ref         *Reference
}

type exprParser struct {
	m     *Model
	scope *Scope
	toks  []cal.Token
	pos   int
}

func (m *Model) typeOfTokens(scope *Scope, toks []cal.Token) Type {
	p := &exprParser{m: m, scope: scope, toks: toks}
	return p.parseExpr(0).typ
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
		left.builtin = false
		left.builtinName = ""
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
			v = p.m.resolveMemberValue(p.scope, nil, v, memberTok, false)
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
			// Indexing a Text/Code string yields a Char in C/AL (e.g. CRLF[1] := 13).
			// Array variables keep their declared element type.
			if (strings.EqualFold(v.typ.BaseType, "Text") || strings.EqualFold(v.typ.BaseType, "Code")) &&
				(v.sym == nil || v.sym.Decl == nil || !strings.HasPrefix(strings.ToUpper(strings.TrimSpace(v.sym.Decl.TypeText)), "ARRAY")) {
				v.typ = Type{BaseType: "Char"}
			}
			v.sym = nil
		case cal.TokScope:
			p.pos++
			if p.pos >= len(p.toks) || (p.toks[p.pos].Kind != cal.TokIdent && p.toks[p.pos].Kind != cal.TokQuotedIdent) {
				return exprValue{}
			}
			optTok := p.toks[p.pos]
			p.pos++
			v = p.m.resolveOptionValue(p.scope, nil, v, optTok, false)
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
		identIdx := p.pos - 1
		res := p.m.resolveIdentifierAt(p.scope, p.toks, identIdx)
		v := exprValue{typ: res.symbolType(), sym: res.symbol, builtin: res.builtin}
		if v.builtin {
			v.builtinName = tok.IdentName()
			if !v.typ.Known() && cal.IsZeroArgGlobalBuiltin(v.builtinName) {
				if rt := builtinReturnType(v.builtinName); rt.Known() {
					v.typ = rt
				}
			}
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
		for p.pos < len(p.toks) && p.toks[p.pos].Kind != cal.TokRBracket {
			if p.toks[p.pos].Kind == cal.TokComma {
				p.pos++
				continue
			}
			p.parseExpr(0)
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
		v.typ = v.sym.Type
	} else if v.builtin {
		if rt := builtinReturnType(v.builtinName); rt.Known() {
			v.typ = rt
		}
	} else if v.typ.IsRecord() || v.typ.Schema != nil {
		// Calling a non-procedure value is not typed.
		v.typ = Type{}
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
		if strings.EqualFold(recv.BaseType, "CurrPage") && m.Symbols != nil {
			if ctrl := m.Symbols.LookupPageControl(lower); ctrl != nil {
				refSym = ctrl
				out = exprValue{typ: ctrl.Type, sym: ctrl}
			}
		} else if strings.EqualFold(recv.BaseType, "PageControl") {
			if strings.EqualFold(name, "PAGE") || strings.EqualFold(name, "FORM") {
				pageTyp := Type{BaseType: "Page", SubtypeID: recv.SubtypeID}
				if recv.SubtypeID > 0 {
					pageTyp.Schema = LookupObjectSchema(m.Obj, m.WS, "Page", recv.SubtypeID)
				}
				out = exprValue{typ: pageTyp, builtin: true, builtinName: name}
			} else {
				switch strings.ToUpper(name) {
				case "UPDATE", "ACTIVATE", "VISIBLE", "EDITABLE", "ENABLED", "CAPTION", "SETFOCUS":
					out = exprValue{builtin: true, builtinName: name}
				}
			}
		}
		if refSym == nil && !out.builtin {
			if strings.EqualFold(recv.BaseType, "DotNet") || strings.EqualFold(recv.BaseType, "Automation") || strings.EqualFold(recv.BaseType, "OCX") || strings.EqualFold(recv.BaseType, "Variant") {
				// Dynamic interop receivers must never inherit Record/builtin return types.
			} else if recv.Schema != nil {
				if recv.Schema.HasField(name) {
					refSym = m.fieldSymbol(recv.Schema, name)
					out = exprValue{typ: refSym.Type, sym: refSym}
				} else if recv.Schema.HasProc(name) {
					refSym = m.procSymbolForSchema(recv.Schema, name)
					out = exprValue{sym: refSym, typ: refSym.Type}
				} else if cal.IsRecordMethod(name) || cal.IsObjectZeroArgMethod(name) || cal.IsSystemTypeMethod(recv.BaseType, name) {
					out = exprValue{typ: builtinMethodReturnType(recv, name), builtin: true, builtinName: name}
				}
			} else if recv.IsRecord() || recv.BaseType != "" {
				if cal.IsSystemTypeMethod(recv.BaseType, name) || (recv.IsRecord() && (cal.IsRecordMethod(name) || cal.IsObjectZeroArgMethod(name))) {
					out = exprValue{typ: builtinMethodReturnType(recv, name), builtin: true, builtinName: name}
				}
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
			ref.With = scope.With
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
	isBuiltin := false
	if cal.IsSystemQualifier(optType.BaseType) {
		isBuiltin = true
		switch strings.ToUpper(optType.BaseType) {
		case "DATABASE", "CODEUNIT", "PAGE", "FORM", "REPORT", "XMLPORT", "PORT", "QUERY", "TABLE":
			optType = Type{BaseType: "Integer"}
		default:
			optType = Type{BaseType: "Option"}
		}
	} else if strings.EqualFold(optType.BaseType, "Option") {
		canonical := name
		found := false
		if len(optType.OptionValues) > 0 {
			trimmedName := strings.TrimSpace(name)
			for _, val := range optType.OptionValues {
				if strings.EqualFold(strings.TrimSpace(val), trimmedName) {
					canonical = val
					found = true
					break
				}
			}
			// NAV C/AL also allows referencing an option slot by its 0-based
			// C/SIDE also accepts referencing any option member by its
			// non-negative numeric ordinal (e.g. "Document Type"::"2" or
			// "Element Type Filter"::"31"), including blank/unlisted slots.
			if !found && isAllDigits(trimmedName) {
				if idx := parseSmallNonNegInt(trimmedName); idx >= 0 {
					if idx < len(optType.OptionValues) {
						canonical = optType.OptionValues[idx]
					} else {
						canonical = trimmedName
					}
					found = true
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
	out := exprValue{typ: optType, sym: optSym, builtin: isBuiltin}
	if record && unit != nil {
		recvCopy := base.typ
		ref := &Reference{
			Model: m, Unit: unit, Scope: scope,
			Name: name, Lower: strings.ToLower(name), Start: tok.Start, End: tok.End,
			Role: RefOptionMember, Symbol: optSym, Type: optType, Receiver: &recvCopy,
			Builtin: isBuiltin,
		}
		unit.References = append(unit.References, ref)
		out.ref = ref
	}
	return out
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
				return res.symbol.Type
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
		if strings.EqualFold(left.BaseType, "Date") || strings.EqualFold(right.BaseType, "Date") {
			return Type{BaseType: "Date"}
		}
		if strings.EqualFold(left.BaseType, "Time") || strings.EqualFold(right.BaseType, "Time") {
			return Type{BaseType: "Time"}
		}
		if strings.EqualFold(left.BaseType, "DateTime") || strings.EqualFold(right.BaseType, "DateTime") {
			return Type{BaseType: "DateTime"}
		}
		if strings.EqualFold(left.BaseType, "Decimal") || strings.EqualFold(right.BaseType, "Decimal") {
			return Type{BaseType: "Decimal"}
		}
		if left.Known() {
			return left
		}
		if right.Known() {
			return right
		}
	case "-":
		if strings.EqualFold(left.BaseType, "Date") && strings.EqualFold(right.BaseType, "Date") {
			return Type{BaseType: "Integer"}
		}
		if strings.EqualFold(left.BaseType, "Time") && strings.EqualFold(right.BaseType, "Time") {
			return Type{BaseType: "Integer"}
		}
		if strings.EqualFold(left.BaseType, "DateTime") && strings.EqualFold(right.BaseType, "DateTime") {
			return Type{BaseType: "Duration"}
		}
		if strings.EqualFold(left.BaseType, "Date") {
			return Type{BaseType: "Date"}
		}
		if strings.EqualFold(left.BaseType, "Time") {
			return Type{BaseType: "Time"}
		}
		if strings.EqualFold(left.BaseType, "DateTime") {
			return Type{BaseType: "DateTime"}
		}
		if strings.EqualFold(left.BaseType, "Decimal") || strings.EqualFold(right.BaseType, "Decimal") {
			return Type{BaseType: "Decimal"}
		}
		if left.Known() {
			return left
		}
		if right.Known() {
			return right
		}
	case "*", "/", "DIV", "MOD":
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
	case "TODAY", "WORKDATE", "CALCDATE", "DMY2DATE", "DWY2DATE", "CLOSINGDATE", "NORMALDATE", "DT2DATE", "VARIANT2DATE":
		return Type{BaseType: "Date"}
	case "TIME", "DT2TIME", "VARIANT2TIME":
		return Type{BaseType: "Time"}
	case "CURRENTDATETIME", "CREATEDATETIME", "ROUNDDATETIME":
		return Type{BaseType: "DateTime"}
	case "COPYSTR", "STRSUBSTNO", "FORMAT", "LOWERFORM", "UPPERFORM", "CONVERTSTR", "DELCHARS", "DELCHR", "DELSTR",
		"INCSTR", "INSSTR", "LOWERCASE", "UPPERCASE", "PADSTR", "SELECTSTR", "STRCHECKSUM",
		"USERID", "COMPANYNAME", "APPLICATIONPATH", "TEMPORARYPATH", "ENVIRON", "CREATEGUID",
		"GETLASTERRORTEXT", "GETLASTERRORCALLSTACK", "GETLASTERRORCODE",
		"TENANTID", "CONTEXTURL", "COMMANDLINE", "OSVERSION", "GETDEFAULTTABLECONNECTION", "ENCRYPT", "DECRYPT":
		return Type{BaseType: "Text"}
	case "ROUND", "ABS", "POWER", "SQRT":
		return Type{BaseType: "Decimal"}
	case "RANDOM", "SESSIONID", "OBJECTID",
		"STRLEN", "STRPOS", "MAXSTRLEN", "ARRAYLEN", "DATE2DMY", "DATE2DWY", "STRMENU",
		"GLOBALLANGUAGE", "WINDOWSLANGUAGE", "SERVICEINSTANCEID":
		return Type{BaseType: "Integer"}
	case "USERSECURITYID":
		return Type{BaseType: "GUID"}
	case "GETDOTNETTYPE":
		return Type{BaseType: "DotNet"}
	case "GUIALLOWED", "SELECTLATESTVERSION", "YIELD", "COMMIT",
		"EVALUATE", "CONFIRM", "EXISTS", "ERASE", "ISCLEAR", "ISNULLGUID",
		"ISNULL", "ISSERVICETIER", "ISSESSIONACTIVE", "CANLOADTYPE", "CREATE",
		"BINDSUBSCRIPTION", "UNBINDSUBSCRIPTION", "HASTABLECONNECTION",
		"ENCRYPTIONENABLED", "ENCRYPTIONKEYEXISTS":
		return Type{BaseType: "Boolean"}
	}
	return Type{}
}

func builtinMethodReturnType(recv Type, name string) Type {
	if rt := cal.SystemMethodReturnType(recv.BaseType, name); rt != "" {
		return Type{BaseType: canonicalBaseType(rt)}
	}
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

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func parseSmallNonNegInt(s string) int {
	n := 0
	for i := 0; i < len(s); i++ {
		n = n*10 + int(s[i]-'0')
		if n > 10000 {
			return -1
		}
	}
	return n
}
