package lsp

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/config"
	"prereviewcal/internal/objectfile"
	"prereviewcal/internal/semantic"
)

const csideDeclKindExtract = "refactor.extract"

// csideDeclEdit is one raw (BOM-stripped) byte edit before conversion to an
// LSP TextEdit.
type csideDeclEdit struct {
	start, end int
	newText    string
}

// csideDeclareAndExtractActions offers E11.2 step 2 code actions:
//   - declare a local / global variable for an unresolved identifier in a
//     procedure or embedded trigger body;
//   - extract a string literal to a global TextConst (new or reused).
func csideDeclareAndExtractActions(doc *docSemantic, reqRange Range, cfg *config.Config) []CodeAction {
	if doc == nil || doc.Obj == nil || doc.Model == nil {
		return nil
	}
	if cfg == nil {
		cfg = config.Default()
	}
	var actions []CodeAction
	actions = append(actions, csideDeclDeclareActions(doc, reqRange, cfg)...)
	actions = append(actions, csideDeclExtractActions(doc, reqRange, cfg)...)
	return actions
}

func csideDeclDeclareActions(doc *docSemantic, reqRange Range, cfg *config.Config) []CodeAction {
	off := doc.OffsetAt(reqRange.Start)
	ref := doc.Model.ReferenceAt(off)
	if ref == nil && off > 0 {
		ref = doc.Model.ReferenceAt(off - 1)
	}
	if !csideDeclEligibleRef(doc, ref) {
		return nil
	}
	typ := csideDeclInferType(doc, ref)
	var actions []CodeAction

	if ed, ok := csideDeclLocalVarEdit(doc, ref, typ); ok {
		if wa := csideDeclWorkspaceEdit(doc, []csideDeclEdit{ed}); wa != nil {
			actions = append(actions, CodeAction{
				Title: csideDeclLocalTitle(cfg, ref.Name, typ),
				Kind:  CodeActionKindQuickFix,
				Edit:  wa,
			})
		}
	}
	if ed, ok := csideDeclGlobalVarEdit(doc, ref, typ); ok {
		if wa := csideDeclWorkspaceEdit(doc, []csideDeclEdit{ed}); wa != nil {
			actions = append(actions, CodeAction{
				Title: csideDeclGlobalTitle(cfg, ref.Name, typ),
				Kind:  CodeActionKindQuickFix,
				Edit:  wa,
			})
		}
	}
	return actions
}

func csideDeclEligibleRef(doc *docSemantic, ref *semantic.Reference) bool {
	if doc == nil || doc.Model == nil || ref == nil || ref.Unit == nil {
		return false
	}
	if ref.Role != semantic.RefUnqualified {
		return false
	}
	if ref.Symbol != nil || ref.Builtin {
		return false
	}
	if ref.With != nil {
		return false
	}
	if csideDeclInUnknownWith(ref.Scope) {
		return false
	}
	name := ref.Name
	if strings.TrimSpace(name) == "" {
		return false
	}
	if cal.IsStatementKeyword(name) || cal.IsDeclKeyword(name) {
		return false
	}
	if cal.IsGlobalBuiltin(name) || cal.IsSystemTriggerName(name) {
		return false
	}
	switch strings.ToUpper(name) {
	case "REC", "XREC", "CURRPAGE", "CURRREPORT", "CURRXMLPORT", "CODEUNIT",
		"PAGE", "FORM", "REPORT", "XMLPORT", "QUERY", "FILE", "DIALOG":
		return false
	}
	if utf8.RuneCountInString(name) > 30 {
		return false
	}
	if csideDeclFollowedByLParen(ref) {
		return false
	}
	return true
}

func csideDeclInUnknownWith(scope *semantic.Scope) bool {
	for s := scope; s != nil; s = s.Parent {
		if s.Kind == semantic.ScopeWith && s.With != nil && s.With.Schema == nil {
			return true
		}
	}
	return false
}

func csideDeclFollowedByLParen(ref *semantic.Reference) bool {
	if ref == nil || ref.Unit == nil {
		return false
	}
	toks := ref.Unit.Significant
	for i, t := range toks {
		if t.Start == ref.Start && t.End == ref.End {
			return i+1 < len(toks) && toks[i+1].Kind == cal.TokLParen
		}
	}
	return false
}

func csideDeclSigIndex(toks []cal.Token, start, end int) int {
	for i, t := range toks {
		if t.Start == start && t.End == end {
			return i
		}
	}
	return -1
}

// ---------------------------------------------------------------------------
// Type inference

func csideDeclInferType(doc *docSemantic, ref *semantic.Reference) string {
	if doc == nil || doc.Model == nil || ref == nil || ref.Unit == nil {
		return "Integer"
	}
	sig := ref.Unit.Significant
	idx := csideDeclSigIndex(sig, ref.Start, ref.End)
	if idx < 0 {
		return "Integer"
	}
	// Ref := <rhs>
	if idx+1 < len(sig) && sig[idx+1].Kind == cal.TokAssign {
		end := csideDeclExprEnd(sig, idx+2)
		if end > idx+2 {
			if typ, ok := csideDeclInferExprType(doc, ref.Scope, sig[idx+2:end]); ok {
				return typ
			}
		}
		return "Integer"
	}
	// <lhs> := Ref
	if idx >= 2 && sig[idx-1].Kind == cal.TokAssign {
		last := idx - 2
		first := csideDeclExprStart(sig, last)
		if first <= last {
			t := csideDeclExprType(doc, ref.Scope, sig[first:last+1])
			if typ, ok := csideDeclFormatType(t); ok {
				return typ
			}
		}
	}
	// Argument i in a resolved call Proc(..., Ref, ...)
	if typ, ok := csideDeclCallArgType(doc, ref, sig, idx); ok {
		return typ
	}
	// Boolean contexts.
	if csideDeclBoolContext(sig, idx) {
		return "Boolean"
	}
	return "Integer"
}

func csideDeclInferExprType(doc *docSemantic, scope *semantic.Scope, toks []cal.Token) (string, bool) {
	if len(toks) == 0 {
		return "", false
	}
	if len(toks) == 1 {
		tok := toks[0]
		switch tok.Kind {
		case cal.TokString:
			return "Text[250]", true
		case cal.TokNumber:
			return csideDeclNumberLiteralType(tok.Text), true
		case cal.TokIdent, cal.TokQuotedIdent:
			if tok.Kind == cal.TokIdent {
				switch strings.ToUpper(tok.Text) {
				case "TRUE", "FALSE":
					return "Boolean", true
				case "TODAY", "WORKDATE":
					return "Date", true
				case "TIME":
					return "Time", true
				case "CURRENTDATETIME":
					return "DateTime", true
				}
			}
		}
	}
	t := csideDeclExprType(doc, scope, toks)
	return csideDeclFormatType(t)
}

func csideDeclExprType(doc *docSemantic, scope *semantic.Scope, toks []cal.Token) semantic.Type {
	if doc == nil || doc.Model == nil || len(toks) == 0 {
		return semantic.Type{}
	}
	t := doc.Model.TypeOfExpression(scope, toks[0].Start, toks[len(toks)-1].End)
	if t.Known() {
		return t
	}
	// Fallback for a simple member access receiver."Field" when the schema
	// stores the field's raw declaration spelling (for example quoted "No.").
	if len(toks) >= 3 && toks[len(toks)-2].Kind == cal.TokDot {
		member := toks[len(toks)-1]
		if member.Kind == cal.TokIdent || member.Kind == cal.TokQuotedIdent {
			recv := toks[:len(toks)-2]
			rt := doc.Model.TypeOfExpression(scope, recv[0].Start, recv[len(recv)-1].End)
			if rt.Schema != nil {
				if f := csideDeclSchemaField(rt.Schema, member.IdentName()); f != nil {
					return semantic.Type{
						BaseType:  f.BaseType,
						Length:    f.Length,
						Field:     f,
						FieldName: f.Name,
						Schema:    rt.Schema,
					}
				}
			}
		}
	}
	return t
}

func csideDeclSchemaField(schema *objectfile.TableSchema, name string) *objectfile.TableField {
	if schema == nil {
		return nil
	}
	for _, f := range schema.FieldDefs {
		if f == nil {
			continue
		}
		fieldName := strings.TrimSpace(f.Name)
		if len(fieldName) >= 2 && fieldName[0] == '"' && fieldName[len(fieldName)-1] == '"' {
			fieldName = strings.ReplaceAll(fieldName[1:len(fieldName)-1], `""`, `"`)
		}
		if strings.EqualFold(fieldName, name) {
			return f
		}
	}
	return nil
}

func csideDeclNumberLiteralType(text string) string {
	up := strings.ToUpper(strings.TrimSpace(text))
	switch {
	case strings.HasSuffix(up, "DT"):
		return "DateTime"
	case strings.HasSuffix(up, "D"):
		return "Date"
	case strings.HasSuffix(up, "T"):
		return "Time"
	case strings.HasSuffix(up, "L"):
		return "Integer"
	case strings.Contains(up, "."):
		return "Decimal"
	default:
		return "Integer"
	}
}

func csideDeclFormatType(t semantic.Type) (string, bool) {
	base := strings.TrimSpace(t.BaseType)
	if base == "" {
		return "", false
	}
	switch strings.ToLower(base) {
	case "text":
		n := t.Length
		if n <= 0 {
			n = 250
		}
		return fmt.Sprintf("Text[%d]", n), true
	case "code":
		n := t.Length
		if n <= 0 {
			n = 20
		}
		return fmt.Sprintf("Code[%d]", n), true
	case "record":
		id := t.SubtypeID
		if id == 0 && t.Schema != nil {
			id = t.Schema.TableID
		}
		if id > 0 {
			return fmt.Sprintf("Record %d", id), true
		}
		return "", false
	case "codeunit", "page", "form", "report", "xmlport", "port", "query", "datatable":
		if t.SubtypeID > 0 {
			return fmt.Sprintf("%s %d", base, t.SubtypeID), true
		}
		return "", false
	case "boolean":
		return "Boolean", true
	case "integer":
		return "Integer", true
	case "decimal":
		return "Decimal", true
	case "date":
		return "Date", true
	case "time":
		return "Time", true
	case "datetime":
		return "DateTime", true
	case "biginteger":
		return "BigInteger", true
	case "guid":
		return "Guid", true
	case "option":
		return "Option", true
	case "dialog":
		return "Dialog", true
	case "file":
		return "File", true
	default:
		if !strings.ContainsAny(base, " \t\r\n()[]") {
			return base, true
		}
		return "", false
	}
}

func csideDeclIsExprBoundary(tok cal.Token) bool {
	switch tok.Kind {
	case cal.TokSemi, cal.TokComma, cal.TokColon, cal.TokAssign,
		cal.TokPlusAssign, cal.TokMinusAssign, cal.TokMulAssign, cal.TokDivAssign:
		return true
	}
	if tok.Kind == cal.TokIdent {
		switch strings.ToUpper(tok.Text) {
		case "BEGIN", "THEN", "DO", "ELSE", "END", "UNTIL", "REPEAT", "IF",
			"WHILE", "FOR", "CASE", "WITH", "EXIT", "OF", "TO", "DOWNTO", "IN":
			return true
		}
	}
	return false
}

// csideDeclExprStart walks backwards from endIdx to the first token of the
// expression or lvalue ending there (stopping at statement boundaries).
func csideDeclExprStart(sig []cal.Token, endIdx int) int {
	if endIdx < 0 || endIdx >= len(sig) {
		return 0
	}
	pDepth, bDepth := 0, 0
	start := endIdx
	for i := endIdx; i >= 0; i-- {
		tok := sig[i]
		switch tok.Kind {
		case cal.TokRParen:
			pDepth++
			start = i
			continue
		case cal.TokLParen:
			if pDepth > 0 {
				pDepth--
				start = i
				continue
			}
			return start
		case cal.TokRBracket:
			bDepth++
			start = i
			continue
		case cal.TokLBracket:
			if bDepth > 0 {
				bDepth--
				start = i
				continue
			}
			return start
		}
		if pDepth > 0 || bDepth > 0 {
			start = i
			continue
		}
		if i < endIdx && csideDeclIsExprBoundary(tok) {
			break
		}
		start = i
	}
	return start
}

// csideDeclExprEnd returns the exclusive end index of the expression starting
// at startIdx, stopping at a top-level statement delimiter or block keyword.
func csideDeclExprEnd(sig []cal.Token, start int) int {
	if start < 0 || start >= len(sig) {
		return start
	}
	pDepth, bDepth := 0, 0
	end := start
	for i := start; i < len(sig); i++ {
		tok := sig[i]
		if pDepth == 0 && bDepth == 0 {
			if tok.Kind == cal.TokSemi || tok.Kind == cal.TokComma || tok.Kind == cal.TokColon ||
				tok.Kind == cal.TokRParen || tok.Kind == cal.TokRBracket ||
				tok.Kind == cal.TokAssign || tok.Kind == cal.TokPlusAssign ||
				tok.Kind == cal.TokMinusAssign || tok.Kind == cal.TokMulAssign || tok.Kind == cal.TokDivAssign {
				break
			}
			if tok.Kind == cal.TokIdent {
				switch strings.ToUpper(tok.Text) {
				case "END", "ELSE", "UNTIL", "THEN", "DO":
					return end
				}
			}
		}
		switch tok.Kind {
		case cal.TokLParen:
			pDepth++
		case cal.TokRParen:
			if pDepth > 0 {
				pDepth--
			}
		case cal.TokLBracket:
			bDepth++
		case cal.TokRBracket:
			if bDepth > 0 {
				bDepth--
			}
		}
		end = i + 1
	}
	return end
}

// csideDeclParenStack returns the indices of LParen tokens still open at idx.
func csideDeclParenStack(sig []cal.Token, idx int) []int {
	var stack []int
	for j := 0; j < idx && j < len(sig); j++ {
		switch sig[j].Kind {
		case cal.TokLParen:
			stack = append(stack, j)
		case cal.TokRParen:
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		}
	}
	return stack
}

func csideDeclCallFrameOpen(sig []cal.Token, idx int) int {
	stack := csideDeclParenStack(sig, idx)
	for k := len(stack) - 1; k >= 0; k-- {
		open := stack[k]
		if open <= 0 || open >= len(sig) {
			continue
		}
		callee := sig[open-1]
		if callee.Kind != cal.TokIdent && callee.Kind != cal.TokQuotedIdent {
			continue
		}
		if callee.Kind == cal.TokIdent && (cal.IsStatementKeyword(callee.Text) || cal.IsDeclKeyword(callee.Text)) {
			continue
		}
		return open
	}
	return -1
}

func csideDeclCallArgType(doc *docSemantic, ref *semantic.Reference, sig []cal.Token, idx int) (string, bool) {
	open := csideDeclCallFrameOpen(sig, idx)
	if open < 0 {
		return "", false
	}
	argIdx := 0
	pDepth, bDepth := 0, 0
	for j := open + 1; j < idx && j < len(sig); j++ {
		switch sig[j].Kind {
		case cal.TokLParen:
			pDepth++
		case cal.TokRParen:
			if pDepth > 0 {
				pDepth--
			}
		case cal.TokLBracket:
			bDepth++
		case cal.TokRBracket:
			if bDepth > 0 {
				bDepth--
			}
		case cal.TokComma:
			if pDepth == 0 && bDepth == 0 {
				argIdx++
			}
		}
	}
	calleeIdx := open - 1
	lower := strings.ToLower(sig[calleeIdx].IdentName())

	if calleeIdx >= 2 && sig[calleeIdx-1].Kind == cal.TokDot {
		recvEnd := calleeIdx - 2
		recvStart := csideDeclExprStart(sig, recvEnd)
		recvType := doc.Model.TypeOfExpression(ref.Scope, sig[recvStart].Start, sig[recvEnd].End)
		schema := recvType.Schema
		if schema == nil {
			return "", false
		}
		ps, ok := schema.ProcSignatures[lower]
		if !ok || argIdx < 0 || argIdx >= len(ps.Params) {
			return "", false
		}
		param := ps.Params[argIdx]
		t := semantic.ParseTypeText(param.TypeText, doc.Obj, doc.Model.WS)
		if typ, ok := csideDeclFormatType(t); ok {
			return typ, true
		}
		if param.BaseType != "" {
			t = semantic.Type{BaseType: param.BaseType, Length: param.MaxLen}
			if typ, ok := csideDeclFormatType(t); ok {
				return typ, true
			}
		}
		return "", false
	}

	syms := doc.Model.Symbols
	if syms == nil {
		return "", false
	}
	psig := syms.ProcSignatures[lower]
	if psig == nil || argIdx < 0 || argIdx >= len(psig.Params) {
		return "", false
	}
	param := psig.Params[argIdx]
	if typ, ok := csideDeclFormatType(param.Type); ok {
		return typ, true
	}
	t := semantic.ParseTypeText(param.TypeText, doc.Obj, doc.Model.WS)
	return csideDeclFormatType(t)
}

func csideDeclBoolContext(sig []cal.Token, idx int) bool {
	// Unary NOT always yields a Boolean operand.
	if idx > 0 && sig[idx-1].IsWord("NOT") {
		return true
	}
	// Logical operators connect Boolean operands.
	if idx > 0 && (sig[idx-1].IsWord("AND") || sig[idx-1].IsWord("OR") || sig[idx-1].IsWord("XOR")) {
		return true
	}
	if idx+1 < len(sig) && (sig[idx+1].IsWord("AND") || sig[idx+1].IsWord("OR") || sig[idx+1].IsWord("XOR")) {
		return true
	}
	// A direct call argument is not a condition context.
	if csideDeclCallFrameOpen(sig, idx) >= 0 {
		return false
	}
	if idx > 0 && (sig[idx-1].IsWord("IF") || sig[idx-1].IsWord("WHILE") || sig[idx-1].IsWord("UNTIL")) {
		prev := strings.ToUpper(sig[idx-1].Text)
		if prev == "UNTIL" {
			return true
		}
		if idx+1 < len(sig) {
			if prev == "IF" && sig[idx+1].IsWord("THEN") {
				return true
			}
			if prev == "WHILE" && sig[idx+1].IsWord("DO") {
				return true
			}
		}
	}
	// Broader IF/WHILE condition scan: find the governing keyword backward and
	// its THEN/DO forward without crossing a boundary.
	ctrl := ""
	for i := idx - 1; i >= 0; i-- {
		t := sig[i]
		if t.Kind == cal.TokIdent {
			up := strings.ToUpper(t.Text)
			if up == "IF" || up == "WHILE" {
				ctrl = up
				break
			}
			switch up {
			case "THEN", "DO", "ELSE", "BEGIN", "END", "REPEAT", "UNTIL", "EXIT", "CASE", "WITH":
				i = -1
				continue
			}
		}
		if t.Kind == cal.TokSemi || t.Kind == cal.TokAssign {
			break
		}
	}
	if ctrl != "" {
		for i := idx + 1; i < len(sig); i++ {
			t := sig[i]
			if t.Kind == cal.TokSemi || t.Kind == cal.TokAssign {
				break
			}
			if t.Kind == cal.TokIdent {
				up := strings.ToUpper(t.Text)
				if (ctrl == "IF" && up == "THEN") || (ctrl == "WHILE" && up == "DO") {
					return true
				}
				switch up {
				case "ELSE", "BEGIN", "END", "REPEAT", "UNTIL", "EXIT", "CASE", "WITH":
					i = len(sig)
					continue
				}
			}
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// Declare edits

func csideDeclLineStart(s string, pos int) int {
	if pos <= 0 {
		return 0
	}
	if pos > len(s) {
		pos = len(s)
	}
	idx := strings.LastIndexByte(s[:pos], '\n')
	if idx < 0 {
		return 0
	}
	return idx + 1
}

func csideDeclLeadingWhitespace(s string) string {
	i := 0
	for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	return s[:i]
}

func csideDeclLineEnding(doc *docSemantic) string {
	if doc != nil && doc.Obj != nil && doc.Obj.LineEnding != "" {
		return doc.Obj.LineEnding
	}
	return "\r\n"
}

func csideDeclNextLocalID(unit *semantic.Unit) int {
	maxID := 999
	if unit != nil {
		for _, sym := range unit.Decls {
			if sym == nil || sym.Decl == nil || sym.Decl.ID == "" {
				continue
			}
			if id, err := strconv.Atoi(sym.Decl.ID); err == nil && id > maxID {
				maxID = id
			}
		}
	}
	return maxID + 1
}

func csideDeclNextGlobalID(doc *docSemantic) int {
	maxID := 999
	if doc != nil && doc.Obj != nil {
		if cs := doc.Obj.CodeSection(); cs != nil && cs.GlobalVars != nil {
			for _, gv := range cs.GlobalVars.Decls {
				if gv == nil || gv.ID == "" {
					continue
				}
				if id, err := strconv.Atoi(gv.ID); err == nil && id > maxID {
					maxID = id
				}
			}
		}
	}
	return maxID + 1
}

func csideDeclUnitBaseIndent(doc *docSemantic, unit *semantic.Unit) string {
	if unit == nil {
		return "    "
	}
	if unit.Kind == semantic.UnitTrigger {
		n := unit.Trigger.BaseIndent
		if n < 0 {
			n = 0
		}
		return strings.Repeat(" ", n)
	}
	if unit.BodyStart >= 0 && unit.BodyStart <= len(doc.Raw) {
		ls := csideDeclLineStart(doc.Raw, unit.BodyStart)
		prefix := doc.Raw[ls:unit.BodyStart]
		if strings.TrimSpace(prefix) == "" {
			return prefix
		}
		return csideDeclLeadingWhitespace(prefix)
	}
	return "    "
}

func csideDeclUnitVarSection(doc *docSemantic, unit *semantic.Unit) (*cal.VarSection, int, string) {
	if unit == nil {
		return nil, 0, "    "
	}
	baseIndent := csideDeclUnitBaseIndent(doc, unit)
	if unit.Kind == semantic.UnitTrigger {
		if doc.Obj != nil {
			td := doc.Obj.ParseTrigger(unit.Trigger)
			if td != nil && td.LocalVars != nil {
				return td.LocalVars, unit.Trigger.StartOffset, baseIndent
			}
		}
		return nil, 0, baseIndent
	}
	if unit.Proc != nil && unit.Proc.LocalVars != nil && doc.Obj != nil && doc.Obj.Code != nil {
		return unit.Proc.LocalVars, doc.Obj.Code.StartOffset, baseIndent
	}
	return nil, 0, baseIndent
}

func csideDeclVarSectionIndent(doc *docSemantic, vs *cal.VarSection, baseAbs int) string {
	if vs != nil && len(vs.Decls) > 0 {
		last := vs.Decls[len(vs.Decls)-1]
		if last != nil {
			start := baseAbs + last.StartOffset
			nameStart := baseAbs + last.NameStart
			if start >= 0 && start <= nameStart && nameStart <= len(doc.Raw) {
				prefix := doc.Raw[start:nameStart]
				if strings.TrimSpace(prefix) == "" {
					return prefix
				}
			}
		}
	}
	return ""
}

func csideDeclLocalVarEdit(doc *docSemantic, ref *semantic.Reference, typ string) (csideDeclEdit, bool) {
	if doc == nil || doc.Obj == nil || ref == nil || ref.Unit == nil {
		return csideDeclEdit{}, false
	}
	unit := ref.Unit
	name := cal.FormatIdent(ref.Name, false)
	decl := fmt.Sprintf("%s@%d : %s;", name, csideDeclNextLocalID(unit), typ)
	le := csideDeclLineEnding(doc)

	vs, baseAbs, baseIndent := csideDeclUnitVarSection(doc, unit)
	if vs != nil {
		pos := baseAbs + vs.EndOffset
		if pos < 0 {
			pos = 0
		}
		if pos > len(doc.Raw) {
			pos = len(doc.Raw)
		}
		indent := csideDeclVarSectionIndent(doc, vs, baseAbs)
		if indent == "" {
			indent = baseIndent + "  "
		}
		return csideDeclEdit{start: pos, end: pos, newText: indent + decl + le}, true
	}

	// No VAR block: insert one immediately before BEGIN.
	body := unit.BodyStart
	if body < 0 || body > len(doc.Raw) {
		return csideDeclEdit{}, false
	}
	if unit.Kind == semantic.UnitTrigger {
		base := csideDeclUnitBaseIndent(doc, unit)
		indent := base + "  "
		newText := "VAR" + le + indent + decl + le + base
		return csideDeclEdit{start: body, end: body, newText: newText}, true
	}
	ls := csideDeclLineStart(doc.Raw, body)
	prefix := doc.Raw[ls:body]
	ind := prefix
	if strings.TrimSpace(ind) != "" {
		ind = csideDeclLeadingWhitespace(prefix)
	}
	indent := ind + "  "
	newText := "VAR" + le + indent + decl + le + ind
	return csideDeclEdit{start: body, end: body, newText: newText}, true
}

func csideDeclGlobalNameCollision(doc *docSemantic, name string) bool {
	if doc == nil || doc.Obj == nil {
		return true
	}
	lower := strings.ToLower(name)
	if syms := doc.Model.Symbols; syms != nil {
		if syms.Globals[lower] != nil || syms.Procs[lower] != nil ||
			syms.DataItems[lower] != nil || syms.OwnFields[lower] != nil {
			return true
		}
	}
	if cs := doc.Obj.CodeSection(); cs != nil {
		for _, p := range cs.Procedures {
			if p != nil && strings.EqualFold(p.Name, name) {
				return true
			}
		}
	}
	return false
}

func csideDeclGlobalVarEdit(doc *docSemantic, ref *semantic.Reference, typ string) (csideDeclEdit, bool) {
	if doc == nil || doc.Obj == nil || doc.Obj.Code == nil || ref == nil {
		return csideDeclEdit{}, false
	}
	if csideDeclGlobalNameCollision(doc, ref.Name) {
		return csideDeclEdit{}, false
	}
	name := cal.FormatIdent(ref.Name, false)
	decl := fmt.Sprintf("%s@%d : %s;", name, csideDeclNextGlobalID(doc), typ)
	return csideDeclGlobalInsert(doc, decl)
}

// csideDeclGlobalInsert inserts a declaration into the CODE global VAR block,
// creating the block right after the opening '{' line when absent.
func csideDeclGlobalInsert(doc *docSemantic, decl string) (csideDeclEdit, bool) {
	if doc == nil || doc.Obj == nil || doc.Obj.Code == nil {
		return csideDeclEdit{}, false
	}
	cs := doc.Obj.CodeSection()
	if cs == nil {
		return csideDeclEdit{}, false
	}
	le := csideDeclLineEnding(doc)
	codeBase := doc.Obj.Code.StartOffset
	if cs.GlobalVars != nil {
		pos := codeBase + cs.GlobalVars.EndOffset
		if pos < 0 {
			pos = 0
		}
		if pos > len(doc.Raw) {
			pos = len(doc.Raw)
		}
		indent := csideDeclVarSectionIndent(doc, cs.GlobalVars, codeBase)
		if indent == "" {
			indent = "      "
		}
		return csideDeclEdit{start: pos, end: pos, newText: indent + decl + le}, true
	}
	pos := codeBase
	if pos < 0 || pos > len(doc.Raw) {
		return csideDeclEdit{}, false
	}
	newText := "    VAR" + le + "      " + decl + le + le
	return csideDeclEdit{start: pos, end: pos, newText: newText}, true
}

// ---------------------------------------------------------------------------
// Extract string to global TextConst

func csideDeclExtractActions(doc *docSemantic, reqRange Range, cfg *config.Config) []CodeAction {
	if doc == nil || doc.Obj == nil || doc.Model == nil || doc.Obj.Code == nil {
		return nil
	}
	startOff := doc.OffsetAt(reqRange.Start)
	endOff := doc.OffsetAt(reqRange.End)
	if endOff < startOff {
		endOff = startOff
	}
	tok, unit := csideDeclStringAt(doc, startOff, endOff)
	if tok == nil || unit == nil {
		return nil
	}
	value := csideDeclUnquoteString(tok.Text)
	if value == "" {
		return nil
	}
	suffix := csideDeclStringSuffix(unit, tok)
	if existing := csideDeclFindExistingTextConst(doc, value, suffix, cfg); existing != "" {
		ed := csideDeclEdit{start: tok.Start, end: tok.End, newText: existing}
		if wa := csideDeclWorkspaceEdit(doc, []csideDeclEdit{ed}); wa != nil {
			return []CodeAction{{
				Title: csideDeclExtractTitle(cfg, existing, true),
				Kind:  csideDeclKindExtract,
				Edit:  wa,
			}}
		}
		return nil
	}

	name := csideDeclNextTextConstName(doc, suffix)
	decl := fmt.Sprintf("%s@%d : TextConst '%s';", name, csideDeclNextGlobalID(doc), csideDeclTextConstBody(value, cfg))
	insertEdit, ok := csideDeclGlobalInsert(doc, decl)
	if !ok {
		return nil
	}
	replaceEdit := csideDeclEdit{start: tok.Start, end: tok.End, newText: name}
	if wa := csideDeclWorkspaceEdit(doc, []csideDeclEdit{insertEdit, replaceEdit}); wa != nil {
		return []CodeAction{{
			Title: csideDeclExtractTitle(cfg, name, false),
			Kind:  csideDeclKindExtract,
			Edit:  wa,
		}}
	}
	return nil
}

func csideDeclStringAt(doc *docSemantic, startOff, endOff int) (*cal.Token, *semantic.Unit) {
	for _, unit := range doc.Model.Units {
		if unit == nil || unit.BodyStart < 0 || unit.BodyEnd <= unit.BodyStart {
			continue
		}
		if startOff < unit.BodyStart || startOff >= unit.BodyEnd {
			continue
		}
		for i := range unit.Tokens {
			t := unit.Tokens[i]
			if t.Kind != cal.TokString {
				continue
			}
			if startOff == endOff {
				if t.Start <= startOff && startOff <= t.End {
					return &unit.Tokens[i], unit
				}
			} else if startOff < t.End && endOff > t.Start {
				return &unit.Tokens[i], unit
			}
		}
		return nil, nil
	}
	return nil, nil
}

func csideDeclUnquoteString(lit string) string {
	if len(lit) >= 2 && lit[0] == '\'' && lit[len(lit)-1] == '\'' {
		return strings.ReplaceAll(lit[1:len(lit)-1], "''", "'")
	}
	return lit
}

// csideDeclStringSuffix picks Err/Qst/Msg using the same enclosing-call policy
// as CAL006: ERROR/FIELDERROR -> Err, CONFIRM -> Qst, everything else -> Msg.
func csideDeclStringSuffix(unit *semantic.Unit, tok *cal.Token) string {
	if unit == nil || tok == nil {
		return "Msg"
	}
	toks := unit.Significant
	target := -1
	for i, t := range toks {
		if t.Start == tok.Start && t.End == tok.End {
			target = i
			break
		}
	}
	if target < 0 {
		return "Msg"
	}
	var stack []string
	for i := 0; i < target; i++ {
		t := toks[i]
		switch t.Kind {
		case cal.TokLParen:
			fn := ""
			if i > 0 && (toks[i-1].Kind == cal.TokIdent || toks[i-1].Kind == cal.TokQuotedIdent) {
				fn = strings.ToUpper(toks[i-1].IdentName())
			}
			stack = append(stack, fn)
		case cal.TokRParen:
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		case cal.TokLBracket:
			stack = append(stack, "")
		case cal.TokRBracket:
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		}
	}
	hasQst := false
	for _, fn := range stack {
		switch fn {
		case "ERROR", "FIELDERROR":
			return "Err"
		case "CONFIRM":
			hasQst = true
		}
	}
	if hasQst {
		return "Qst"
	}
	return "Msg"
}

func csideDeclTextConstLangs(cfg *config.Config) []string {
	var src []string
	if cfg != nil && len(cfg.TextConst.Languages) > 0 {
		src = cfg.TextConst.Languages
	} else {
		src = config.DefaultTextConst().Languages
	}
	out := make([]string, 0, len(src))
	for _, l := range src {
		l = strings.ToUpper(strings.TrimSpace(l))
		if l != "" {
			out = append(out, l)
		}
	}
	if len(out) == 0 {
		out = append(out, config.DefaultTextConst().Languages...)
	}
	return out
}

func csideDeclFormatTextConstValue(v string) string {
	needsQuotes := v == "" || strings.ContainsAny(v, ";=\"") ||
		strings.HasPrefix(v, " ") || strings.HasSuffix(v, " ")
	if !needsQuotes {
		return v
	}
	return `"` + strings.ReplaceAll(v, `"`, `""`) + `"`
}

func csideDeclTextConstBody(value string, cfg *config.Config) string {
	langs := csideDeclTextConstLangs(cfg)
	parts := make([]string, 0, len(langs))
	for _, l := range langs {
		parts = append(parts, l+"="+csideDeclFormatTextConstValue(value))
	}
	return strings.ReplaceAll(strings.Join(parts, ";"), "'", "''")
}

func csideDeclParseTextConst(typeText string) map[string]string {
	start := strings.IndexByte(typeText, '\'')
	end := strings.LastIndexByte(typeText, '\'')
	if start < 0 || end <= start {
		return nil
	}
	body := strings.ReplaceAll(typeText[start+1:end], "''", "'")
	var parts []string
	segStart := 0
	inQuote := false
	for i := 0; i < len(body); i++ {
		switch body[i] {
		case '"':
			if inQuote && i+1 < len(body) && body[i+1] == '"' {
				i++
				continue
			}
			inQuote = !inQuote
		case ';':
			if !inQuote {
				parts = append(parts, body[segStart:i])
				segStart = i + 1
			}
		}
	}
	parts = append(parts, body[segStart:])
	out := make(map[string]string, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		eq := strings.IndexByte(part, '=')
		if eq <= 0 {
			continue
		}
		lang := strings.ToUpper(strings.TrimSpace(part[:eq]))
		raw := strings.TrimSpace(part[eq+1:])
		if len(raw) >= 2 && raw[0] == '"' && raw[len(raw)-1] == '"' {
			raw = strings.ReplaceAll(raw[1:len(raw)-1], `""`, `"`)
		}
		out[lang] = raw
	}
	return out
}

func csideDeclFindExistingTextConst(doc *docSemantic, value, suffix string, cfg *config.Config) string {
	if doc == nil || doc.Obj == nil {
		return ""
	}
	cs := doc.Obj.CodeSection()
	if cs == nil || cs.GlobalVars == nil {
		return ""
	}
	langs := csideDeclTextConstLangs(cfg)
	fallback := ""
	for _, gv := range cs.GlobalVars.Decls {
		if gv == nil || !gv.IsTextConst || strings.TrimSpace(gv.Name) == "" {
			continue
		}
		parsed := csideDeclParseTextConst(gv.TypeText)
		if len(parsed) == 0 {
			continue
		}
		match := true
		for _, lang := range langs {
			got, ok := parsed[lang]
			if !ok || got != value {
				match = false
				break
			}
		}
		if !match {
			continue
		}
		if strings.HasSuffix(strings.ToUpper(gv.Name), strings.ToUpper(suffix)) {
			return gv.Name
		}
		if fallback == "" {
			fallback = gv.Name
		}
	}
	return fallback
}

func csideDeclOccupiedGlobalNames(doc *docSemantic) map[string]bool {
	occupied := map[string]bool{}
	if doc == nil || doc.Obj == nil {
		return occupied
	}
	if syms := doc.Model.Symbols; syms != nil {
		for k := range syms.Globals {
			occupied[strings.ToLower(k)] = true
		}
		for k := range syms.Procs {
			occupied[strings.ToLower(k)] = true
		}
		for k := range syms.DataItems {
			occupied[strings.ToLower(k)] = true
		}
		for k := range syms.OwnFields {
			occupied[strings.ToLower(k)] = true
		}
	}
	for k := range doc.Obj.ExternalRefs {
		occupied[strings.ToLower(k)] = true
	}
	for _, tr := range doc.Obj.Triggers {
		td := doc.Obj.ParseTrigger(tr)
		if td == nil || td.LocalVars == nil {
			continue
		}
		for _, vd := range td.LocalVars.Decls {
			if vd != nil && vd.Name != "" {
				occupied[strings.ToLower(vd.Name)] = true
			}
		}
	}
	if cs := doc.Obj.CodeSection(); cs != nil {
		for _, proc := range cs.Procedures {
			if proc == nil {
				continue
			}
			if proc.Name != "" {
				occupied[strings.ToLower(proc.Name)] = true
			}
			for _, p := range proc.Params {
				if p != nil && p.Name != "" {
					occupied[strings.ToLower(p.Name)] = true
				}
			}
			if proc.ReturnVar != nil && proc.ReturnVar.Name != "" {
				occupied[strings.ToLower(proc.ReturnVar.Name)] = true
			}
			if proc.LocalVars != nil {
				for _, vd := range proc.LocalVars.Decls {
					if vd != nil && vd.Name != "" {
						occupied[strings.ToLower(vd.Name)] = true
					}
				}
			}
		}
	}
	return occupied
}

func csideDeclNextTextConstName(doc *docSemantic, suffix string) string {
	occupied := csideDeclOccupiedGlobalNames(doc)
	for n := 1; ; n++ {
		name := fmt.Sprintf("TextConst%d%s", n, suffix)
		if !occupied[strings.ToLower(name)] {
			return name
		}
	}
}

// ---------------------------------------------------------------------------
// Titles and workspace edits

func csideDeclTitleENU(cfg *config.Config) bool {
	return cfg != nil && cfg.LanguageValue() == config.LanguageENU
}

func csideDeclLocalTitle(cfg *config.Config, name, typ string) string {
	if csideDeclTitleENU(cfg) {
		return fmt.Sprintf("Declare local variable '%s' (%s)", name, typ)
	}
	return fmt.Sprintf("Объявить локальную переменную '%s' (%s)", name, typ)
}

func csideDeclGlobalTitle(cfg *config.Config, name, typ string) string {
	if csideDeclTitleENU(cfg) {
		return fmt.Sprintf("Declare global variable '%s' (%s)", name, typ)
	}
	return fmt.Sprintf("Объявить глобальную переменную '%s' (%s)", name, typ)
}

func csideDeclExtractTitle(cfg *config.Config, name string, reuse bool) string {
	if reuse {
		if csideDeclTitleENU(cfg) {
			return fmt.Sprintf("Replace string with existing TextConst '%s'", name)
		}
		return fmt.Sprintf("Заменить строку существующим TextConst '%s'", name)
	}
	if csideDeclTitleENU(cfg) {
		return fmt.Sprintf("Extract string to global TextConst '%s'", name)
	}
	return fmt.Sprintf("Вынести строку в глобальный TextConst '%s'", name)
}

func csideDeclWorkspaceEdit(doc *docSemantic, rawEdits []csideDeclEdit) *WorkspaceEdit {
	if doc == nil || len(rawEdits) == 0 {
		return nil
	}
	edits := append([]csideDeclEdit(nil), rawEdits...)
	sort.SliceStable(edits, func(i, j int) bool {
		if edits[i].start != edits[j].start {
			return edits[i].start < edits[j].start
		}
		return edits[i].end < edits[j].end
	})
	out := make([]TextEdit, 0, len(edits))
	for i, ed := range edits {
		if ed.start < 0 || ed.end < ed.start || ed.end > len(doc.Raw) {
			return nil
		}
		if i > 0 && ed.start < edits[i-1].end {
			return nil
		}
		out = append(out, TextEdit{
			Range:   doc.RangeForSpan(ed.start, ed.end),
			NewText: ed.newText,
		})
	}
	return &WorkspaceEdit{Changes: map[string][]TextEdit{doc.URI: out}}
}
