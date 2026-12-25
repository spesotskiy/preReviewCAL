package semantic

import (
	"strings"

	"prereviewcal/internal/cal"
)

// CallArgSpans extracts the token index ranges [start, end) of each top-level
// comma-separated argument in a call starting at identIdx.
//
// It works on both full token streams (with trivia) and significant-only token
// slices. If identIdx is not followed by '(', hasParens is false and ok is true.
// If '(' is unclosed, hasParens is true and ok is false.
func CallArgSpans(tokens []cal.Token, identIdx int) (args [][2]int, hasParens bool, ok bool) {
	openIdx := nextNonTrivia(tokens, identIdx+1)
	if openIdx < 0 || tokens[openIdx].Kind != cal.TokLParen {
		return nil, false, true
	}
	first := nextNonTrivia(tokens, openIdx+1)
	if first < 0 {
		return nil, true, false
	}
	if tokens[first].Kind == cal.TokRParen {
		return nil, true, true
	}

	parenDepth := 1
	bracketDepth := 0
	argStart := openIdx + 1
	for i := openIdx + 1; i < len(tokens); i++ {
		tok := tokens[i]
		if tok.IsTrivia() || tok.Kind == cal.TokEOF {
			continue
		}
		switch tok.Kind {
		case cal.TokLParen:
			parenDepth++
		case cal.TokRParen:
			parenDepth--
			if parenDepth == 0 {
				args = append(args, trimArgSpan(tokens, argStart, i))
				return args, true, true
			}
		case cal.TokLBracket:
			bracketDepth++
		case cal.TokRBracket:
			if bracketDepth > 0 {
				bracketDepth--
			}
		case cal.TokComma:
			if parenDepth == 1 && bracketDepth == 0 {
				args = append(args, trimArgSpan(tokens, argStart, i))
				argStart = i + 1
			}
		}
	}
	return nil, true, false
}

func nextNonTrivia(tokens []cal.Token, start int) int {
	for i := start; i < len(tokens); i++ {
		if !tokens[i].IsTrivia() && tokens[i].Kind != cal.TokEOF {
			return i
		}
	}
	return -1
}

func trimArgSpan(tokens []cal.Token, start, end int) [2]int {
	for start < end && (tokens[start].IsTrivia() || tokens[start].Kind == cal.TokEOF) {
		start++
	}
	for end > start && (tokens[end-1].IsTrivia() || tokens[end-1].Kind == cal.TokEOF) {
		end--
	}
	return [2]int{start, end}
}

func significantSlice(tokens []cal.Token, start, end int) []cal.Token {
	if start < 0 {
		start = 0
	}
	if end > len(tokens) {
		end = len(tokens)
	}
	if start >= end {
		return nil
	}
	allSig := true
	for i := start; i < end; i++ {
		if tokens[i].IsTrivia() || tokens[i].Kind == cal.TokEOF {
			allSig = false
			break
		}
	}
	if allSig {
		return tokens[start:end]
	}
	out := make([]cal.Token, 0, end-start)
	for i := start; i < end; i++ {
		if !tokens[i].IsTrivia() && tokens[i].Kind != cal.TokEOF {
			out = append(out, tokens[i])
		}
	}
	return out
}

// IsVarArgAssignable reports whether argToks (significant tokens of a single
// call argument) could plausibly be passed to a VAR parameter in C/AL.
// It returns false only for clearly non-assignable rvalues (literals,
// top-level unary/binary expressions, option literals, or call results).
func IsVarArgAssignable(argToks []cal.Token) bool {
	if len(argToks) == 0 {
		return true
	}
	if len(argToks) == 1 {
		tok := argToks[0]
		switch tok.Kind {
		case cal.TokString, cal.TokNumber:
			return false
		case cal.TokIdent:
			if strings.EqualFold(tok.Text, "TRUE") || strings.EqualFold(tok.Text, "FALSE") {
				return false
			}
		}
		return true
	}
	// A call result or parenthesized expression ending with ')' cannot be passed by VAR.
	if argToks[len(argToks)-1].Kind == cal.TokRParen {
		return false
	}
	parenDepth := 0
	bracketDepth := 0
	for _, tok := range argToks {
		switch tok.Kind {
		case cal.TokLParen:
			parenDepth++
		case cal.TokRParen:
			if parenDepth > 0 {
				parenDepth--
			}
		case cal.TokLBracket:
			bracketDepth++
		case cal.TokRBracket:
			if bracketDepth > 0 {
				bracketDepth--
			}
		default:
			if parenDepth > 0 || bracketDepth > 0 {
				continue
			}
			switch tok.Kind {
			case cal.TokPlus, cal.TokMinus, cal.TokStar, cal.TokSlash,
				cal.TokEQ, cal.TokNE, cal.TokLT, cal.TokGT, cal.TokLE, cal.TokGE,
				cal.TokScope, cal.TokString, cal.TokNumber:
				return false
			case cal.TokIdent:
				switch strings.ToUpper(tok.Text) {
				case "AND", "OR", "XOR", "NOT", "DIV", "MOD", "IN":
					return false
				}
			}
		}
	}
	return true
}

// TypesCompatibleForParam reports whether an expression of argType could be
// passed to a C/AL procedure parameter of paramType. It is conservative and
// returns false only when the types are provably incompatible in NAV 2017 C/AL.
func TypesCompatibleForParam(argType, paramType Type) bool {
	if !argType.Known() || !paramType.Known() {
		return true
	}
	argBase := strings.ToLower(canonicalBaseType(argType.BaseType))
	paramBase := strings.ToLower(canonicalBaseType(paramType.BaseType))

	// Wildcard / interop / array types stay compatible conservatively.
	if isAnyCompatibleType(argBase) || isAnyCompatibleType(paramBase) {
		return true
	}

	if argBase == paramBase {
		if schemaTypeKind(canonicalBaseType(argType.BaseType)) {
			if argType.SubtypeID > 0 && paramType.SubtypeID > 0 && argType.SubtypeID != paramType.SubtypeID {
				return false
			}
		}
		return true
	}

	// String-like types (Text, Code, TextConst, BigText, Char, GUID, DateFormula).
	if isStringLikeType(argBase) && isStringLikeType(paramBase) {
		// GUID and DateFormula don't freely mix with each other, only with Text/Code.
		if (argBase == "guid" && paramBase == "dateformula") || (argBase == "dateformula" && paramBase == "guid") {
			return false
		}
		return true
	}

	// Numeric-like types (Integer, BigInteger, Decimal, Option, Byte, Char, Duration).
	if isNumericLikeType(argBase) && isNumericLikeType(paramBase) {
		return true
	}

	return false
}

func isAnyCompatibleType(lowerBase string) bool {
	switch lowerBase {
	case "variant", "dotnet", "automation", "array":
		return true
	}
	return false
}

func isStringLikeType(lowerBase string) bool {
	switch lowerBase {
	case "text", "code", "textconst", "bigtext", "char", "guid", "dateformula":
		return true
	}
	return false
}

func isNumericLikeType(lowerBase string) bool {
	switch lowerBase {
	case "integer", "biginteger", "decimal", "option", "byte", "char", "duration",
		"action", "textencoding", "transactiontype", "clienttype", "executionmode",
		"reportformat", "objecttype", "dataclassification", "tableconnectiontype",
		"securityfilter", "testpermissions", "fieldclass", "fieldtype",
		"notificationscope", "defaultlayout", "testaction", "verbosity", "errorlevel", "datascopes":
		return true
	}
	return false
}

// CallMatchesProcDecl reports whether a call site at identIdx in tokens is
// compatible with proc's declared signature (exact argument count, VAR
// assignability, and conservative parameter type compatibility).
//
// In NAV 2017 C/AL, user procedures have no optional parameters, so any
// argument-count mismatch or provable type mismatch proves the call cannot
// target proc (e.g., 2-arg system EVALUATE vs 4-param PROCEDURE Evaluate).
func CallMatchesProcDecl(tokens []cal.Token, identIdx int, proc *cal.ProcDecl, argTypeFn func(argToks []cal.Token) Type) bool {
	if proc == nil {
		return true
	}
	args, hasParens, ok := CallArgSpans(tokens, identIdx)
	if !ok {
		return true
	}
	if !hasParens {
		return len(proc.Params) == 0
	}
	if len(args) != len(proc.Params) {
		return false
	}
	for k, span := range args {
		param := proc.Params[k]
		if param == nil {
			continue
		}
		argToks := significantSlice(tokens, span[0], span[1])
		if param.IsVarParam && !IsVarArgAssignable(argToks) {
			return false
		}
		if argTypeFn != nil && len(argToks) > 0 {
			argType := argTypeFn(argToks)
			paramType := TypeFromVarDecl(param, nil, nil)
			if !TypesCompatibleForParam(argType, paramType) {
				return false
			}
		}
	}
	return true
}

// InferSimpleExprType performs lightweight expression type inference over
// significant tokens for rule passes that do not build a full semantic.Model.
// Unknown or complex expressions return the zero Type (treated conservatively).
func InferSimpleExprType(argToks []cal.Token, scope *Scope, syms *ObjectSymbols) Type {
	if len(argToks) == 0 {
		return Type{}
	}
	// Strip outer parentheses if they wrap the whole expression.
	for len(argToks) >= 2 && argToks[0].Kind == cal.TokLParen && matchingParen(argToks, 0) == len(argToks)-1 {
		argToks = argToks[1 : len(argToks)-1]
	}
	if len(argToks) == 0 {
		return Type{}
	}
	if len(argToks) == 1 {
		tok := argToks[0]
		switch tok.Kind {
		case cal.TokString:
			return Type{BaseType: "Text"}
		case cal.TokNumber:
			return numberLiteralType(tok.Text)
		case cal.TokIdent, cal.TokQuotedIdent:
			name := tok.IdentName()
			if tok.Kind == cal.TokIdent {
				if strings.EqualFold(name, "TRUE") || strings.EqualFold(name, "FALSE") {
					return Type{BaseType: "Boolean"}
				}
			}
			lower := strings.ToLower(name)
			if scope != nil {
				if sym := scope.LookupVar(lower); sym != nil && sym.Type.Known() {
					return sym.Type
				}
			}
			if syms != nil {
				if sym := syms.LookupDataItem(lower); sym != nil && sym.Type.Known() {
					return sym.Type
				}
				if sym := syms.LookupOwnField(lower); sym != nil && sym.Type.Known() {
					return sym.Type
				}
				if tok.Kind == cal.TokIdent && syms.HasOwnRec &&
					(strings.EqualFold(name, "REC") || strings.EqualFold(name, "XREC")) {
					return Type{BaseType: "Record", SubtypeID: syms.SourceTable}
				}
			}
			if tok.Kind == cal.TokIdent && cal.IsZeroArgGlobalBuiltin(name) {
				return builtinReturnType(name)
			}
		}
		return Type{}
	}

	// Unary NOT -> Boolean.
	if argToks[0].Kind == cal.TokIdent && strings.EqualFold(argToks[0].Text, "NOT") {
		return Type{BaseType: "Boolean"}
	}

	// Unary +/- on a single numeric literal.
	if len(argToks) == 2 && (argToks[0].Kind == cal.TokPlus || argToks[0].Kind == cal.TokMinus) && argToks[1].Kind == cal.TokNumber {
		return numberLiteralType(argToks[1].Text)
	}

	// Direct call expression: Ident(...)
	if argToks[0].Kind == cal.TokIdent && argToks[1].Kind == cal.TokLParen && matchingParen(argToks, 1) == len(argToks)-1 {
		name := argToks[0].Text
		lower := strings.ToLower(name)
		if syms != nil {
			if procSym := syms.LookupProc(lower); procSym != nil && procSym.Proc != nil {
				if !cal.IsGlobalBuiltin(name) || CallMatchesProcDecl(argToks, 0, procSym.Proc, func(sub []cal.Token) Type {
					return InferSimpleExprType(sub, scope, syms)
				}) {
					if procSym.Type.Known() {
						return procSym.Type
					}
					if procSym.Proc.ReturnVar != nil {
						return TypeFromVarDecl(procSym.Proc.ReturnVar, nil, nil)
					}
					return Type{}
				}
			}
		}
		if cal.IsGlobalBuiltin(name) {
			return builtinReturnType(name)
		}
	}

	// Option literal: Field::Value (excluding system object qualifiers like CODEUNIT::...).
	if len(argToks) == 3 && argToks[1].Kind == cal.TokScope &&
		(argToks[0].Kind == cal.TokIdent || argToks[0].Kind == cal.TokQuotedIdent) {
		if argToks[0].Kind == cal.TokIdent {
			switch strings.ToUpper(argToks[0].Text) {
			case "CODEUNIT", "PAGE", "FORM", "REPORT", "XMLPORT", "QUERY", "DATABASE", "TABLE":
				return Type{BaseType: "Integer"}
			}
		}
		return Type{BaseType: "Option"}
	}

	return Type{}
}

func matchingParen(toks []cal.Token, openIdx int) int {
	if openIdx < 0 || openIdx >= len(toks) || toks[openIdx].Kind != cal.TokLParen {
		return -1
	}
	depth := 0
	for i := openIdx; i < len(toks); i++ {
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

func (m *Model) callMatchesProc(scope *Scope, toks []cal.Token, identIdx int, proc *cal.ProcDecl) bool {
	return CallMatchesProcDecl(toks, identIdx, proc, func(argToks []cal.Token) Type {
		return m.typeOfTokens(scope, argToks)
	})
}

// resolveIdentifierAt resolves an unqualified identifier at toks[identIdx],
// disambiguating user procedures whose names collide with NAV system functions
// using call argument count, VAR assignability, and parameter types.
func (m *Model) resolveIdentifierAt(scope *Scope, toks []cal.Token, identIdx int) resolution {
	tok := toks[identIdx]
	res := m.resolveIdentifier(scope, tok)
	if res.symbol != nil && res.symbol.Kind == SymProcedure && res.symbol.Proc != nil &&
		tok.Kind == cal.TokIdent && cal.IsGlobalBuiltin(tok.Text) &&
		!m.callMatchesProc(scope, toks, identIdx, res.symbol.Proc) {
		return resolution{builtin: true}
	}
	return res
}
