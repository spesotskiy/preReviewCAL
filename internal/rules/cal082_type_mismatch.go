package rules

import (
	"fmt"
	"strings"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/objectfile"
	"prereviewcal/internal/semantic"
)

// CAL082 (type-mismatch) reports statically provable C/AL type
// incompatibilities in assignments (:=, +=, -=, *=, /=), IF/WHILE/UNTIL
// conditions, EXIT(expr) values and FOR loop headers. It is strictly
// read-only and conservative: unknown and wildcard types never produce a
// diagnostic.
func runTypeMismatchCheck(model *semantic.Model, obj *objectfile.ObjectFile, ws *objectfile.WorkspaceIndex, fscope *diffscope.FileScope) []Diagnostic {
	if model == nil || obj == nil {
		return nil
	}
	if fscope == nil {
		fscope = diffscope.FullFileScope()
	}
	var diags []Diagnostic
	for _, u := range model.Units {
		if u == nil {
			continue
		}
		us := cal082UnitScope(fscope, u)
		if us != nil && us.Mode == diffscope.ModeSkip {
			continue
		}
		for _, d := range cal082CheckUnit(model, obj, u) {
			if us != nil && us.Mode == diffscope.ModePartial && !fscope.LineChanged(d.Line) {
				continue
			}
			diags = append(diags, d)
		}
	}
	return diags
}

func cal082UnitScope(fscope *diffscope.FileScope, u *semantic.Unit) *diffscope.UnitScope {
	if u == nil {
		return nil
	}
	switch u.Kind {
	case semantic.UnitProcedure:
		if u.Proc != nil {
			return fscope.ProcScope(u.Proc)
		}
	case semantic.UnitTrigger:
		return fscope.TriggerScope(u.Trigger)
	}
	return nil
}

func cal082CheckUnit(model *semantic.Model, obj *objectfile.ObjectFile, u *semantic.Unit) []Diagnostic {
	toks := u.Significant
	if len(toks) == 0 {
		return nil
	}
	var diags []Diagnostic
	for i := 0; i < len(toks); i++ {
		tok := toks[i]
		switch tok.Kind {
		case cal.TokAssign, cal.TokPlusAssign, cal.TokMinusAssign, cal.TokMulAssign, cal.TokDivAssign:
			if tok.Kind == cal.TokAssign && cal082IsForHeaderAssign(toks, i) {
				continue
			}
			if d, ok := cal082CheckAssign(model, obj, toks, i); ok {
				diags = append(diags, d)
			}
		case cal.TokIdent:
			if cal082IsMemberAccess(toks, i) {
				continue
			}
			switch strings.ToUpper(tok.Text) {
			case "IF", "WHILE", "UNTIL":
				if d, ok := cal082CheckCondition(model, obj, toks, i, strings.ToUpper(tok.Text)); ok {
					diags = append(diags, d)
				}
			case "EXIT":
				if u.Kind == semantic.UnitProcedure && u.Proc != nil {
					diags = append(diags, cal082CheckExit(model, obj, u, toks, i)...)
				}
			case "FOR":
				diags = append(diags, cal082CheckFor(model, obj, toks, i)...)
			}
		}
	}
	return diags
}

func cal082IsMemberAccess(toks []cal.Token, i int) bool {
	if i <= 0 || i >= len(toks) {
		return false
	}
	prev := toks[i-1]
	return prev.Kind == cal.TokDot || prev.Kind == cal.TokScope
}

// cal082IsForHeaderAssign reports whether the := at assignIdx belongs to a
// FOR loop header (`FOR <var> := <from> TO/DOWNTO <to> DO`).
func cal082IsForHeaderAssign(toks []cal.Token, assignIdx int) bool {
	parenDepth, bracketDepth := 0, 0
	for j := assignIdx - 1; j >= 0; j-- {
		t := toks[j]
		switch t.Kind {
		case cal.TokRParen:
			parenDepth++
			continue
		case cal.TokLParen:
			if parenDepth > 0 {
				parenDepth--
			}
			continue
		case cal.TokRBracket:
			bracketDepth++
			continue
		case cal.TokLBracket:
			if bracketDepth > 0 {
				bracketDepth--
			}
			continue
		}
		if parenDepth > 0 || bracketDepth > 0 {
			continue
		}
		switch t.Kind {
		case cal.TokSemi,
			cal.TokAssign, cal.TokPlusAssign, cal.TokMinusAssign, cal.TokMulAssign, cal.TokDivAssign:
			return false
		case cal.TokIdent:
			if cal082IsMemberAccess(toks, j) {
				continue
			}
			switch strings.ToUpper(t.Text) {
			case "FOR":
				return true
			case "DO", "THEN", "ELSE", "UNTIL", "REPEAT", "BEGIN", "END", "CASE", "WHILE", "IF", "WITH":
				return false
			}
		}
	}
	return false
}

func cal082LHSStart(toks []cal.Token, opIdx int) int {
	parenDepth, bracketDepth := 0, 0
	start := opIdx
	for j := opIdx - 1; j >= 0; j-- {
		t := toks[j]
		switch t.Kind {
		case cal.TokRParen:
			parenDepth++
			start = j
			continue
		case cal.TokLParen:
			if parenDepth > 0 {
				parenDepth--
				start = j
				continue
			}
			return start
		case cal.TokRBracket:
			bracketDepth++
			start = j
			continue
		case cal.TokLBracket:
			if bracketDepth > 0 {
				bracketDepth--
				start = j
				continue
			}
			return start
		}
		if parenDepth > 0 || bracketDepth > 0 {
			start = j
			continue
		}
		if cal082IsLHSBoundary(toks, j, t) {
			break
		}
		start = j
	}
	return start
}

func cal082IsLHSBoundary(toks []cal.Token, idx int, t cal.Token) bool {
	switch t.Kind {
	case cal.TokSemi, cal.TokComma, cal.TokColon,
		cal.TokAssign, cal.TokPlusAssign, cal.TokMinusAssign, cal.TokMulAssign, cal.TokDivAssign,
		cal.TokEQ, cal.TokNE, cal.TokLT, cal.TokGT, cal.TokLE, cal.TokGE,
		cal.TokPlus, cal.TokMinus, cal.TokStar, cal.TokSlash:
		return true
	case cal.TokIdent:
		if cal082IsMemberAccess(toks, idx) {
			return false
		}
		switch strings.ToUpper(t.Text) {
		case "BEGIN", "THEN", "ELSE", "DO", "UNTIL", "REPEAT", "OF", "TO", "DOWNTO",
			"CASE", "FOR", "WHILE", "IF", "WITH", "EXIT", "VAR", "PROCEDURE",
			"AND", "OR", "XOR", "NOT", "IN", "DIV", "MOD":
			return true
		}
	}
	return false
}

func cal082RHSEnd(toks []cal.Token, opIdx int) int {
	parenDepth, bracketDepth := 0, 0
	for j := opIdx + 1; j < len(toks); j++ {
		t := toks[j]
		switch t.Kind {
		case cal.TokLParen:
			parenDepth++
			continue
		case cal.TokRParen:
			if parenDepth > 0 {
				parenDepth--
				continue
			}
			return j
		case cal.TokLBracket:
			bracketDepth++
			continue
		case cal.TokRBracket:
			if bracketDepth > 0 {
				bracketDepth--
				continue
			}
			return j
		}
		if parenDepth > 0 || bracketDepth > 0 {
			continue
		}
		if t.Kind == cal.TokSemi {
			return j
		}
		if t.Kind == cal.TokIdent && !cal082IsMemberAccess(toks, j) {
			switch strings.ToUpper(t.Text) {
			case "END", "ELSE", "UNTIL", "DO", "THEN", "BEGIN", "REPEAT", "CASE":
				return j
			}
		}
	}
	return len(toks)
}

func cal082CheckAssign(model *semantic.Model, obj *objectfile.ObjectFile, toks []cal.Token, opIdx int) (Diagnostic, bool) {
	lhsStart := cal082LHSStart(toks, opIdx)
	rhsEnd := cal082RHSEnd(toks, opIdx)
	if lhsStart >= opIdx || rhsEnd <= opIdx+1 {
		return Diagnostic{}, false
	}
	lhsType := cal082TypeOfRange(model, toks[lhsStart:opIdx])
	rhsType := cal082TypeOfRange(model, toks[opIdx+1:rhsEnd])
	if !lhsType.Known() || !rhsType.Known() || cal082IsWildcard(lhsType) || cal082IsWildcard(rhsType) {
		return Diagnostic{}, false
	}
	if cal082AssignCompatible(toks[opIdx].Kind, lhsType, rhsType) {
		return Diagnostic{}, false
	}
	start := toks[lhsStart].Start
	end := toks[rhsEnd-1].End
	line := obj.LineOfOffset(start)
	d := newDiag(config.RuleTypeMismatch, SeverityError, line, false,
		i18n.MsgCAL082AssignMismatch, cal082TypeName(rhsType), cal082TypeName(lhsType)).
		withSpan(start, end)
	return d, true
}

func cal082AssignCompatible(op cal.TokenKind, lhs, rhs semantic.Type) bool {
	if !lhs.Known() || !rhs.Known() || cal082IsWildcard(lhs) || cal082IsWildcard(rhs) {
		return true
	}
	switch op {
	case cal.TokAssign:
		return cal082TypesAssignable(lhs, rhs)
	case cal.TokPlusAssign:
		return cal082PlusAssignCompatible(lhs, rhs)
	case cal.TokMinusAssign, cal.TokMulAssign, cal.TokDivAssign:
		return cal082ArithAssignCompatible(op, lhs, rhs)
	}
	return true
}

func cal082PlusAssignCompatible(lhs, rhs semantic.Type) bool {
	lb := cal082Base(lhs)
	rb := cal082Base(rhs)
	switch {
	case cal082IsStringLike(lb):
		return cal082TypesAssignable(lhs, rhs)
	case lb == "boolean":
		return cal082TypesAssignable(lhs, rhs)
	case lb == "date" || lb == "time":
		return cal082IsNumericLike(rb)
	case lb == "datetime":
		return rb == "duration" || cal082IsNumericLike(rb)
	case cal082IsNumericLike(lb):
		return cal082IsNumericLike(rb)
	default:
		return cal082TypesAssignable(lhs, rhs)
	}
}

func cal082ArithAssignCompatible(op cal.TokenKind, lhs, rhs semantic.Type) bool {
	lb := cal082Base(lhs)
	rb := cal082Base(rhs)
	switch op {
	case cal.TokMinusAssign:
		if cal082IsStringLike(lb) || lb == "boolean" {
			return false
		}
		switch {
		case lb == "date" || lb == "time":
			return cal082IsNumericLike(rb)
		case lb == "datetime":
			return rb == "duration" || cal082IsNumericLike(rb)
		case cal082IsNumericLike(lb):
			return cal082IsNumericLike(rb)
		default:
			return false
		}
	case cal.TokMulAssign, cal.TokDivAssign:
		if cal082IsStringLike(lb) || lb == "boolean" {
			return false
		}
		return cal082IsNumericLike(lb) && cal082IsNumericLike(rb)
	}
	return true
}

func cal082CheckCondition(model *semantic.Model, obj *objectfile.ObjectFile, toks []cal.Token, kwIdx int, word string) (Diagnostic, bool) {
	condStart := kwIdx + 1
	if condStart >= len(toks) {
		return Diagnostic{}, false
	}
	condEnd := -1
	parenDepth, bracketDepth := 0, 0
scan:
	for j := condStart; j < len(toks); j++ {
		t := toks[j]
		switch t.Kind {
		case cal.TokLParen:
			parenDepth++
			continue
		case cal.TokRParen:
			if parenDepth > 0 {
				parenDepth--
			}
			continue
		case cal.TokLBracket:
			bracketDepth++
			continue
		case cal.TokRBracket:
			if bracketDepth > 0 {
				bracketDepth--
			}
			continue
		}
		if parenDepth > 0 || bracketDepth > 0 {
			continue
		}
		if t.Kind == cal.TokSemi {
			if word == "UNTIL" {
				condEnd = j
			}
			break scan
		}
		if t.Kind == cal.TokIdent && !cal082IsMemberAccess(toks, j) {
			upper := strings.ToUpper(t.Text)
			switch word {
			case "IF":
				if upper == "THEN" {
					condEnd = j
					break scan
				}
			case "WHILE":
				if upper == "DO" {
					condEnd = j
					break scan
				}
			case "UNTIL":
				switch upper {
				case "END", "ELSE", "UNTIL", "BEGIN", "REPEAT", "CASE":
					condEnd = j
					break scan
				}
			}
			switch upper {
			case "END", "ELSE", "UNTIL", "BEGIN", "REPEAT", "CASE":
				break scan
			}
		}
	}
	if condEnd < 0 && word == "UNTIL" {
		condEnd = len(toks)
	}
	if condEnd <= condStart {
		return Diagnostic{}, false
	}
	condToks := toks[condStart:condEnd]
	condType := cal082TypeOfRange(model, condToks)
	if !condType.Known() || cal082IsWildcard(condType) || cal082Base(condType) == "boolean" {
		return Diagnostic{}, false
	}
	start := condToks[0].Start
	end := condToks[len(condToks)-1].End
	line := obj.LineOfOffset(start)
	d := newDiag(config.RuleTypeMismatch, SeverityError, line, false,
		i18n.MsgCAL082ConditionNotBool, word, cal082TypeName(condType)).
		withSpan(start, end)
	return d, true
}

func cal082CheckExit(model *semantic.Model, obj *objectfile.ObjectFile, u *semantic.Unit, toks []cal.Token, exitIdx int) []Diagnostic {
	if exitIdx+1 >= len(toks) || toks[exitIdx+1].Kind != cal.TokLParen {
		return nil
	}
	lp := exitIdx + 1
	rp := cal082MatchingParen(toks, lp)
	if rp < 0 || rp == lp+1 {
		return nil
	}
	proc := u.Proc
	if proc == nil {
		return nil
	}
	var sig *semantic.ProcSignature
	if model != nil && model.Symbols != nil {
		sig = model.Symbols.ProcSignatures[strings.ToLower(proc.Name)]
	}
	returnType := u.ReturnType
	if !returnType.Known() && sig != nil && sig.ReturnType.Known() {
		returnType = sig.ReturnType
	}
	hasReturnType := returnType.Known() ||
		(sig != nil && strings.TrimSpace(sig.ReturnText) != "") ||
		(proc.ReturnVar != nil && (strings.TrimSpace(proc.ReturnVar.TypeText) != "" || strings.TrimSpace(proc.ReturnVar.BaseType) != ""))
	start := toks[exitIdx].Start
	end := toks[rp].End
	line := obj.LineOfOffset(start)
	if !hasReturnType {
		return []Diagnostic{newDiag(config.RuleTypeMismatch, SeverityError, line, false,
			i18n.MsgCAL082ExitNoReturn, proc.Name).withSpan(start, end)}
	}
	if !returnType.Known() {
		return nil
	}
	exprType := cal082TypeOfRange(model, toks[lp+1:rp])
	if !exprType.Known() || cal082IsWildcard(exprType) || cal082IsWildcard(returnType) {
		return nil
	}
	if cal082TypesAssignable(returnType, exprType) {
		return nil
	}
	return []Diagnostic{newDiag(config.RuleTypeMismatch, SeverityError, line, false,
		i18n.MsgCAL082ExitTypeMismatch, cal082TypeName(exprType), cal082TypeName(returnType), proc.Name).
		withSpan(start, end)}
}

func cal082CheckFor(model *semantic.Model, obj *objectfile.ObjectFile, toks []cal.Token, forIdx int) []Diagnostic {
	assignIdx := -1
	parenDepth, bracketDepth := 0, 0
	for j := forIdx + 1; j < len(toks); j++ {
		t := toks[j]
		switch t.Kind {
		case cal.TokLParen:
			parenDepth++
			continue
		case cal.TokRParen:
			if parenDepth > 0 {
				parenDepth--
			}
			continue
		case cal.TokLBracket:
			bracketDepth++
			continue
		case cal.TokRBracket:
			if bracketDepth > 0 {
				bracketDepth--
			}
			continue
		}
		if parenDepth > 0 || bracketDepth > 0 {
			continue
		}
		if t.Kind == cal.TokAssign {
			assignIdx = j
			break
		}
		if t.Kind == cal.TokSemi {
			return nil
		}
		if t.Kind == cal.TokIdent && !cal082IsMemberAccess(toks, j) {
			switch strings.ToUpper(t.Text) {
			case "TO", "DOWNTO", "DO", "END", "BEGIN", "THEN", "ELSE":
				return nil
			}
		}
	}
	if assignIdx <= forIdx+1 {
		return nil
	}
	varToks := toks[forIdx+1 : assignIdx]

	dirIdx := -1
	parenDepth, bracketDepth = 0, 0
	for j := assignIdx + 1; j < len(toks); j++ {
		t := toks[j]
		switch t.Kind {
		case cal.TokLParen:
			parenDepth++
			continue
		case cal.TokRParen:
			if parenDepth > 0 {
				parenDepth--
			}
			continue
		case cal.TokLBracket:
			bracketDepth++
			continue
		case cal.TokRBracket:
			if bracketDepth > 0 {
				bracketDepth--
			}
			continue
		}
		if parenDepth > 0 || bracketDepth > 0 {
			continue
		}
		if t.Kind == cal.TokSemi {
			return nil
		}
		if t.Kind == cal.TokIdent && !cal082IsMemberAccess(toks, j) {
			upper := strings.ToUpper(t.Text)
			if upper == "TO" || upper == "DOWNTO" {
				dirIdx = j
				break
			}
			switch upper {
			case "DO", "END", "BEGIN", "THEN", "ELSE":
				return nil
			}
		}
	}
	if dirIdx <= assignIdx+1 {
		return nil
	}
	fromToks := toks[assignIdx+1 : dirIdx]

	doIdx := -1
	parenDepth, bracketDepth = 0, 0
	for j := dirIdx + 1; j < len(toks); j++ {
		t := toks[j]
		switch t.Kind {
		case cal.TokLParen:
			parenDepth++
			continue
		case cal.TokRParen:
			if parenDepth > 0 {
				parenDepth--
			}
			continue
		case cal.TokLBracket:
			bracketDepth++
			continue
		case cal.TokRBracket:
			if bracketDepth > 0 {
				bracketDepth--
			}
			continue
		}
		if parenDepth > 0 || bracketDepth > 0 {
			continue
		}
		if t.Kind == cal.TokSemi {
			return nil
		}
		if t.Kind == cal.TokIdent && !cal082IsMemberAccess(toks, j) {
			upper := strings.ToUpper(t.Text)
			if upper == "DO" {
				doIdx = j
				break
			}
			switch upper {
			case "END", "BEGIN", "THEN", "ELSE":
				return nil
			}
		}
	}
	if doIdx <= dirIdx+1 {
		return nil
	}
	toToks := toks[dirIdx+1 : doIdx]

	varType := cal082TypeOfRange(model, varToks)
	if varType.Known() && !cal082IsWildcard(varType) && !cal082IsForAllowedType(varType) {
		line := obj.LineOfOffset(varToks[0].Start)
		return []Diagnostic{newDiag(config.RuleTypeMismatch, SeverityError, line, false,
			i18n.MsgCAL082ForVarType, cal082TypeName(varType)).
			withSpan(varToks[0].Start, varToks[len(varToks)-1].End)}
	}
	if !varType.Known() || cal082IsWildcard(varType) {
		return nil
	}
	var diags []Diagnostic
	for _, bound := range [][]cal.Token{fromToks, toToks} {
		if len(bound) == 0 {
			continue
		}
		boundType := cal082TypeOfRange(model, bound)
		if !boundType.Known() || cal082IsWildcard(boundType) {
			continue
		}
		if cal082TypesAssignable(varType, boundType) {
			continue
		}
		line := obj.LineOfOffset(bound[0].Start)
		diags = append(diags, newDiag(config.RuleTypeMismatch, SeverityError, line, false,
			i18n.MsgCAL082ForBoundType, cal082TypeName(boundType), cal082TypeName(varType)).
			withSpan(bound[0].Start, bound[len(bound)-1].End))
	}
	return diags
}

func cal082IsForAllowedType(t semantic.Type) bool {
	switch cal082Base(t) {
	case "integer", "biginteger", "decimal", "option", "char", "byte", "date", "time", "boolean":
		return true
	}
	return false
}

func cal082MatchingParen(toks []cal.Token, open int) int {
	if open < 0 || open >= len(toks) || toks[open].Kind != cal.TokLParen {
		return -1
	}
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

func cal082Base(t semantic.Type) string {
	return strings.ToLower(strings.TrimSpace(t.BaseType))
}

func cal082IsWildcardBase(base string) bool {
	switch base {
	case "variant", "dotnet", "automation", "ocx", "array", "pagecontrol",
		"fieldref", "keyref", "instream", "outstream", "file", "dialog", "blob",
		"media", "mediaset", "tablefilter", "recordid",
		"testpage", "testrequestpage", "filterpagebuilder",
		"currpage", "currreport", "currxmlport":
		return true
	}
	return false
}

func cal082IsWildcard(t semantic.Type) bool {
	return cal082IsWildcardBase(cal082Base(t))
}

func cal082IsStringLike(base string) bool {
	switch base {
	case "text", "code", "textconst", "bigtext", "char", "guid", "dateformula":
		return true
	}
	return false
}

func cal082IsCoreString(base string) bool {
	switch base {
	case "text", "code", "textconst":
		return true
	}
	return false
}

func cal082IsNumericLike(base string) bool {
	switch base {
	case "integer", "biginteger", "decimal", "option", "byte", "char", "duration",
		"action", "textencoding", "transactiontype", "clienttype", "executionmode",
		"reportformat", "objecttype", "dataclassification", "tableconnectiontype",
		"securityfilter", "testpermissions", "fieldclass", "fieldtype",
		"notificationscope", "defaultlayout", "testaction", "verbosity", "errorlevel", "datascopes":
		return true
	}
	return false
}

func cal082IsIntLike(base string) bool {
	switch base {
	case "integer", "biginteger", "option", "byte", "char":
		return true
	}
	return false
}

func cal082IsObjectKind(base string) bool {
	switch base {
	case "record", "codeunit", "page", "form", "report", "xmlport", "port", "query", "dataport":
		return true
	}
	return false
}

func cal082TypesAssignable(lhs, rhs semantic.Type) bool {
	if !lhs.Known() || !rhs.Known() {
		return true
	}
	lb := cal082Base(lhs)
	rb := cal082Base(rhs)
	if cal082IsWildcardBase(lb) || cal082IsWildcardBase(rb) {
		return true
	}
	if lb == rb {
		if cal082IsObjectKind(lb) && lhs.SubtypeID > 0 && rhs.SubtypeID > 0 && lhs.SubtypeID != rhs.SubtypeID {
			return false
		}
		return true
	}
	if cal082IsStringLike(lb) && cal082IsStringLike(rb) {
		if (lb == "guid" && rb == "dateformula") || (lb == "dateformula" && rb == "guid") {
			return false
		}
		if cal082IsCoreString(lb) || cal082IsCoreString(rb) {
			return true
		}
	}
	if cal082IsNumericLike(lb) && cal082IsNumericLike(rb) {
		return true
	}
	return false
}

func cal082TypeName(t semantic.Type) string {
	base := strings.TrimSpace(t.BaseType)
	if base == "" {
		return "Unknown"
	}
	if cal082IsObjectKind(cal082Base(t)) && t.SubtypeID > 0 {
		return fmt.Sprintf("%s %d", base, t.SubtypeID)
	}
	return base
}

func cal082TypeOfRange(model *semantic.Model, toks []cal.Token) semantic.Type {
	if model == nil || len(toks) == 0 {
		return semantic.Type{}
	}
	for len(toks) >= 2 && toks[0].Kind == cal.TokLParen && cal082MatchingParen(toks, 0) == len(toks)-1 {
		toks = toks[1 : len(toks)-1]
	}
	if len(toks) == 0 {
		return semantic.Type{}
	}
	if op, ok := cal082FindTopBinary(toks); ok {
		if op.idx <= 0 || op.idx >= len(toks)-1 {
			return semantic.Type{}
		}
		switch op.name {
		case "=", "<>", "<", ">", "<=", ">=", "AND", "OR", "XOR", "IN":
			return semantic.Type{BaseType: "Boolean"}
		}
		left := cal082TypeOfRange(model, toks[:op.idx])
		right := cal082TypeOfRange(model, toks[op.idx+1:])
		return cal082CombineArith(op.name, left, right)
	}
	return model.TypeOfExpression(nil, toks[0].Start, toks[len(toks)-1].End)
}

type cal082BinaryOp struct {
	name string
	prec int
	idx  int
}

func cal082FindTopBinary(toks []cal.Token) (cal082BinaryOp, bool) {
	parenDepth, bracketDepth := 0, 0
	best := cal082BinaryOp{idx: -1}
	for i, t := range toks {
		switch t.Kind {
		case cal.TokLParen:
			parenDepth++
			continue
		case cal.TokRParen:
			if parenDepth > 0 {
				parenDepth--
			}
			continue
		case cal.TokLBracket:
			bracketDepth++
			continue
		case cal.TokRBracket:
			if bracketDepth > 0 {
				bracketDepth--
			}
			continue
		}
		if parenDepth > 0 || bracketDepth > 0 {
			continue
		}
		name, prec := cal082BinaryOpAt(toks, i)
		if prec == 0 {
			continue
		}
		if best.idx == -1 || prec <= best.prec {
			best = cal082BinaryOp{name: name, prec: prec, idx: i}
		}
	}
	if best.idx == -1 {
		return cal082BinaryOp{}, false
	}
	return best, true
}

func cal082BinaryOpAt(toks []cal.Token, i int) (string, int) {
	t := toks[i]
	switch t.Kind {
	case cal.TokEQ:
		return "=", 3
	case cal.TokNE:
		return "<>", 3
	case cal.TokLT:
		return "<", 3
	case cal.TokGT:
		return ">", 3
	case cal.TokLE:
		return "<=", 3
	case cal.TokGE:
		return ">=", 3
	case cal.TokPlus:
		if cal082IsUnaryPosition(toks, i) {
			return "", 0
		}
		return "+", 4
	case cal.TokMinus:
		if cal082IsUnaryPosition(toks, i) {
			return "", 0
		}
		return "-", 4
	case cal.TokStar:
		return "*", 5
	case cal.TokSlash:
		return "/", 5
	case cal.TokIdent:
		if cal082IsMemberAccess(toks, i) {
			return "", 0
		}
		switch strings.ToUpper(t.Text) {
		case "OR", "XOR":
			return strings.ToUpper(t.Text), 1
		case "AND":
			return "AND", 2
		case "IN":
			return "IN", 3
		case "DIV":
			return "DIV", 5
		case "MOD":
			return "MOD", 5
		}
	}
	return "", 0
}

func cal082IsUnaryPosition(toks []cal.Token, i int) bool {
	if i <= 0 {
		return true
	}
	prev := toks[i-1]
	switch prev.Kind {
	case cal.TokAssign, cal.TokPlusAssign, cal.TokMinusAssign, cal.TokMulAssign, cal.TokDivAssign,
		cal.TokEQ, cal.TokNE, cal.TokLT, cal.TokGT, cal.TokLE, cal.TokGE,
		cal.TokPlus, cal.TokMinus, cal.TokStar, cal.TokSlash,
		cal.TokLParen, cal.TokLBracket, cal.TokComma, cal.TokColon, cal.TokScope:
		return true
	}
	if prev.Kind == cal.TokIdent && !cal082IsMemberAccess(toks, i-1) {
		switch strings.ToUpper(prev.Text) {
		case "AND", "OR", "XOR", "NOT", "IN", "DIV", "MOD", "THEN", "ELSE", "DO", "TO", "DOWNTO", "BEGIN":
			return true
		}
	}
	return false
}

func cal082CombineArith(op string, left, right semantic.Type) semantic.Type {
	if !left.Known() || !right.Known() {
		return semantic.Type{}
	}
	if cal082IsWildcard(left) || cal082IsWildcard(right) {
		return semantic.Type{}
	}
	lb := cal082Base(left)
	rb := cal082Base(right)
	switch op {
	case "+":
		if cal082IsStringLike(lb) && cal082IsStringLike(rb) {
			return semantic.Type{BaseType: "Text"}
		}
		if lb == "date" && cal082IsIntLike(rb) {
			return semantic.Type{BaseType: "Date"}
		}
		if lb == "time" && cal082IsIntLike(rb) {
			return semantic.Type{BaseType: "Time"}
		}
		if lb == "datetime" && (rb == "duration" || cal082IsIntLike(rb)) {
			return semantic.Type{BaseType: "DateTime"}
		}
		if cal082IsNumericLike(lb) && cal082IsNumericLike(rb) {
			return cal082NumericResult("+", lb, rb)
		}
	case "-":
		if lb == "date" && rb == "date" {
			return semantic.Type{BaseType: "Integer"}
		}
		if lb == "date" && cal082IsIntLike(rb) {
			return semantic.Type{BaseType: "Date"}
		}
		if lb == "time" && rb == "time" {
			return semantic.Type{BaseType: "Integer"}
		}
		if lb == "time" && cal082IsIntLike(rb) {
			return semantic.Type{BaseType: "Time"}
		}
		if lb == "datetime" && rb == "datetime" {
			return semantic.Type{BaseType: "Duration"}
		}
		if lb == "datetime" && (rb == "duration" || cal082IsIntLike(rb)) {
			return semantic.Type{BaseType: "DateTime"}
		}
		if cal082IsNumericLike(lb) && cal082IsNumericLike(rb) {
			return cal082NumericResult("-", lb, rb)
		}
	case "*", "/", "DIV", "MOD":
		if cal082IsNumericLike(lb) && cal082IsNumericLike(rb) {
			return cal082NumericResult(op, lb, rb)
		}
	}
	return semantic.Type{}
}

func cal082NumericResult(op, lb, rb string) semantic.Type {
	if op == "/" {
		return semantic.Type{BaseType: "Decimal"}
	}
	if lb == "duration" && rb == "duration" {
		return semantic.Type{BaseType: "Duration"}
	}
	if lb == "duration" || rb == "duration" {
		return semantic.Type{BaseType: "Decimal"}
	}
	if lb == "decimal" || rb == "decimal" {
		return semantic.Type{BaseType: "Decimal"}
	}
	if lb == "biginteger" || rb == "biginteger" {
		return semantic.Type{BaseType: "BigInteger"}
	}
	return semantic.Type{BaseType: "Integer"}
}
