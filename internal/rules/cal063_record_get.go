package rules

import (
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/config"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/objectfile"
	"prereviewcal/internal/semantic"
)

// CAL063 (AL LC0075 port, check-only): Record.GET(...) must receive exactly the
// table's primary-key fields, with statically compatible argument types. The
// rule NEVER modifies file bytes: every diagnostic is a SeverityWarning with
// Fixed == false, produced in the read-only engine Pass 10 on the final text.
//
// Receiver resolution:
//   - Qualified Recv.GET(...): Recv must resolve via directReceiverInfo to a
//     Record with a known subtype table ID (DotNet / Codeunit / RecordRef and
//     other receivers are never flagged).
//   - Unqualified GET(...): the active WITH target or the object's implicit Rec.
//
// When the table schema or its primary key cannot be resolved the call is
// skipped silently (zero false positives by design).

// cal063ScalarTypes are the statically classifiable scalar C/AL types an
// argument or primary-key field may have; everything else stays unknown.
var cal063ScalarTypes = map[string]bool{
	"code": true, "text": true, "integer": true, "biginteger": true,
	"decimal": true, "boolean": true, "option": true, "date": true,
	"time": true, "datetime": true, "guid": true,
}

// checkRecordGetArgsInBody scans one body for Record.GET(...) calls.
func checkRecordGetArgsInBody(b *recordBodyAnalysis) []Diagnostic {
	obj, ws := b.obj, b.ws
	scope, osym := b.scope, b.scope.osym
	tokens, withContexts := b.tokens, b.withContexts
	var diags []Diagnostic

	for i := range tokens {
		tok := &tokens[i]
		if tok.Kind != cal.TokIdent || !strings.EqualFold(tok.Text, "GET") {
			continue
		}
		lpIdx := cal.NextCode(tokens, i+1)
		if lpIdx == -1 || tokens[lpIdx].Kind != cal.TokLParen {
			continue
		}
		rpIdx := matchCloseParen(tokens, lpIdx)
		if rpIdx <= lpIdx {
			continue
		}

		ctx := withContextAt(withContexts, i)
		tableID := 0
		prev := cal.PrevCode(tokens, i-1)
		if prev != -1 && (tokens[prev].Kind == cal.TokDot || tokens[prev].Kind == cal.TokScope) {
			recvIdx := cal.PrevCode(tokens, prev-1)
			if recvIdx == -1 {
				continue
			}
			baseType, subtypeID, ok := directReceiverInfo(tokens, recvIdx, scope, osym)
			// Strictly a Record with a resolvable subtype table.
			if !ok || !strings.EqualFold(baseType, "Record") || subtypeID <= 0 {
				continue
			}
			tableID = subtypeID
		} else {
			tableID = ctx.tableID(osym)
			if tableID <= 0 || scope.knownName("get") {
				continue
			}
		}

		schema := lookupTableSchema(obj, ws, tableID)
		pk := schema.PrimaryKeyFields()
		if len(pk) == 0 {
			continue
		}

		if b.changedLines != nil && !b.changedLines[tok.Line] {
			continue
		}
		emit := func(key string, args ...any) {
			diags = append(diags, newDiag(config.RuleRecordGetArgs, SeverityWarning,
				obj.LineOfOffset(b.offset+tok.Start), false, key, args...).
				withSpan(b.offset+tok.Start, b.offset+tok.End))
		}

		args := cal063ArgRanges(tokens, lpIdx, rpIdx)
		// Record.GET(RecordID) loads the record by its RecordID for any key shape.
		if len(args) == 1 && cal063IsRecordIDArg(tokens, args[0][0], args[0][1], obj, ws, scope, osym, ctx) {
			continue
		}
		tableLabel := cal063TableLabel(schema)
		pkDesc := cal063PKDescription(pk)
		switch {
		case len(args) == 0:
			// NAV 2017 singleton Setup-table idiom: a single Code primary key
			// (e.g. "Primary Key" : Code10) makes GET() with no arguments the
			// standard way to load the setup record. Never warn on it.
			if len(pk) == 1 && strings.EqualFold(pk[0].BaseType, "Code") {
				continue
			}
			emit(i18n.MsgCAL063GetNoArgs, tableLabel, len(pk), pkDesc)
		case len(args) != len(pk):
			emit(i18n.MsgCAL063GetArgCount, tableLabel, len(pk), pkDesc, len(args))
		default:
			for ai, arg := range args {
				argType, argLen, known := cal063ArgType(tokens, arg[0], arg[1], obj, ws, scope, osym, ctx)
				if !known {
					continue
				}
				pkf := pk[ai]
				if !cal063TypeCompatible(argType, pkf.BaseType) {
					emit(i18n.MsgCAL063GetArgType, ai+1, pkf.Name, tableLabel, argType, pkf.BaseType)
					continue
				}
				if (strings.EqualFold(pkf.BaseType, "Code") || strings.EqualFold(pkf.BaseType, "Text")) &&
					pkf.Length > 0 && argLen > pkf.Length {
					emit(i18n.MsgCAL063GetArgLength, ai+1, pkf.Name, tableLabel, argLen, pkf.Length)
				}
			}
		}
	}
	return diags
}

// cal063ArgRanges returns the [start, end) token ranges of the top-level GET
// arguments. Unlike topLevelArgRanges, a call with no arguments (GET()) yields
// an empty slice, not one empty range.
func cal063ArgRanges(tokens []cal.Token, lpIdx, rpIdx int) [][2]int {
	var out [][2]int
	for _, r := range topLevelArgRanges(tokens, lpIdx, rpIdx) {
		if first := cal.NextCode(tokens, r[0]); first != -1 && first < r[1] {
			out = append(out, r)
		}
	}
	return out
}

func cal063TableLabel(schema *objectfile.TableSchema) string {
	if schema.TableName != "" {
		return schema.TableName
	}
	return strconv.Itoa(schema.TableID)
}

func cal063PKDescription(pk []*objectfile.TableField) string {
	names := make([]string, 0, len(pk))
	for _, f := range pk {
		names = append(names, f.Name)
	}
	return strings.Join(names, ", ")
}

// cal063ArgType statically classifies a GET argument token range [start, end).
// It returns (argType, runeLength, known); known == false for every expression
// whose type cannot be pinned down (function calls, arithmetic, unresolvable
// variables, ...), so those arguments are never flagged.
func cal063ArgType(tokens []cal.Token, start, end int, obj *objectfile.ObjectFile, ws *objectfile.WorkspaceIndex, scope *localScope, osym *objectSymbols, withCtx withRecordContext) (string, int, bool) {
	var code []int
	for i := start; i < end; i++ {
		if !tokens[i].IsTrivia() {
			code = append(code, i)
		}
	}
	if len(code) == 0 {
		return "", 0, false
	}
	if cal063IsRecordIDArg(tokens, start, end, obj, ws, scope, osym, withCtx) {
		return "RecordID", 0, true
	}

	switch len(code) {
	case 1:
		t := tokens[code[0]]
		if isMemberAccess(tokens, code[0]) {
			return "", 0, false
		}
		switch t.Kind {
		case cal.TokString:
			return "Text", utf8.RuneCountInString(unquoteCALString(t.Text)), true
		case cal.TokNumber:
			return cal063ClassifyNumeric(t.Text)
		case cal.TokIdent:
			if strings.EqualFold(t.Text, "TRUE") || strings.EqualFold(t.Text, "FALSE") {
				return "Boolean", 0, true
			}
		}
		if t.Kind == cal.TokIdent || t.Kind == cal.TokQuotedIdent {
			return cal063IdentType(t.IdentName(), obj, scope, osym, withCtx)
		}
		return "", 0, false

	case 2:
		// Signed integer / decimal literal: -5, +10000.
		if (tokens[code[0]].Kind == cal.TokMinus || tokens[code[0]].Kind == cal.TokPlus) &&
			tokens[code[1]].Kind == cal.TokNumber {
			return cal063ClassifyNumeric(tokens[code[1]].Text)
		}
		return "", 0, false
	}

	// Qualified field reference OtherRec.Field (receiver resolves to Record).
	if len(code) == 3 && tokens[code[1]].Kind == cal.TokDot && cal063IsIdentTok(tokens[code[0]]) && cal063IsIdentTok(tokens[code[2]]) {
		baseType, subtypeID, ok := directReceiverInfo(tokens, code[0], scope, osym)
		if ok && strings.EqualFold(baseType, "Record") && subtypeID > 0 {
			schema := lookupTableSchema(obj, ws, subtypeID)
			if tf := schema.Field(tokens[code[2]].IdentName()); tf != nil {
				return tf.BaseType, tf.Length, cal063ScalarTypes[strings.ToLower(tf.BaseType)]
			}
		}
		return "", 0, false
	}

	// Option value literal: X::Y or Rec."Document Type"::Order, i.e. an
	// optional dotted ident chain followed by '::' and an ident.
	if cal063LooksLikeOptionValue(tokens, code) {
		return "Option", 0, true
	}
	return "", 0, false
}

func cal063IsIdentTok(t cal.Token) bool {
	return t.Kind == cal.TokIdent || t.Kind == cal.TokQuotedIdent
}

// cal063LooksLikeOptionValue reports whether the code-token indices form the
// shape ident(.ident)* :: ident (a C/AL Option / enum value).
func cal063LooksLikeOptionValue(tokens []cal.Token, code []int) bool {
	scopeIdx := -1
	for j, idx := range code {
		if tokens[idx].Kind == cal.TokScope {
			if scopeIdx != -1 {
				return false
			}
			scopeIdx = j
		}
	}
	if scopeIdx <= 0 || scopeIdx != len(code)-2 {
		return false
	}
	for j, idx := range code {
		switch {
		case j == scopeIdx:
			// TokScope already verified.
		case j == scopeIdx+1 || j%2 == 0:
			if !cal063IsIdentTok(tokens[idx]) {
				return false
			}
		default:
			if tokens[idx].Kind != cal.TokDot {
				return false
			}
		}
	}
	return true
}

// cal063ClassifyNumeric distinguishes integer, decimal and date/time/
// datetime literal tokens (010126D, 120000T, 0DT, 1000L) by their text.
func cal063ClassifyNumeric(text string) (string, int, bool) {
	text = strings.TrimSpace(text)
	if text == "" {
		return "", 0, false
	}
	if strings.HasSuffix(strings.ToUpper(text), "DT") && !strings.ContainsAny(text[:len(text)-2], ".eE") {
		return "DateTime", 0, true
	}
	last := text[len(text)-1]
	if (last == 'D' || last == 'd') && !strings.ContainsAny(text[:len(text)-1], ".eE") {
		return "Date", 0, true
	}
	if (last == 'T' || last == 't') && !strings.ContainsAny(text[:len(text)-1], ".eE") {
		return "Time", 0, true
	}
	if (last == 'L' || last == 'l') && !strings.ContainsAny(text[:len(text)-1], ".eE") {
		return "BigInteger", 0, true
	}
	if strings.ContainsAny(text, "eE.") {
		return "Decimal", 0, true
	}
	return "Integer", 0, true
}

// cal063IdentType resolves a bare identifier argument: a declared variable /
// parameter (scalar types only), or a field of the current lexical record.
func cal063IdentType(name string, obj *objectfile.ObjectFile, scope *localScope, osym *objectSymbols, withCtx withRecordContext) (string, int, bool) {
	lower := strings.ToLower(name)
	if vd, ok := scope.lookupVar(lower); ok && vd != nil {
		bt, ln := objectfile.ParseFieldDataType(vd.TypeText)
		if cal063ScalarTypes[strings.ToLower(bt)] {
			return bt, ln, true
		}
		return "", 0, false
	}
	if withCtx.active {
		if tf := withCtx.schema.Field(name); tf != nil {
			return tf.BaseType, tf.Length, cal063ScalarTypes[strings.ToLower(tf.BaseType)]
		}
		return "", 0, false
	}
	if osym.hasOwnRec {
		if canonical, isField := osym.ownFields[lower]; isField {
			for i := range obj.TableFields {
				if obj.TableFields[i].Name == canonical {
					tf := obj.TableFields[i]
					return tf.BaseType, tf.Length, cal063ScalarTypes[strings.ToLower(tf.BaseType)]
				}
			}
		}
	}
	return "", 0, false
}

// cal063TypeCompatible reports whether a C/AL GET argument of type argType can
// be passed for a primary-key field of type pkType (implicit conversions of
// NAV 2017): exact match, Code<->Text, the Integer/BigInteger/Option family
// and Integer -> Decimal.
func cal063TypeCompatible(argType, pkType string) bool {
	a := strings.ToLower(argType)
	p := strings.ToLower(pkType)
	if a == p {
		return true
	}
	if (a == "code" || a == "text") && (p == "code" || p == "text") {
		return true
	}
	numOpt := map[string]bool{"integer": true, "biginteger": true, "option": true}
	if numOpt[a] && numOpt[p] {
		return true
	}
	if a == "integer" && p == "decimal" {
		return true
	}
	return false
}

// RecordIDArgContext is the lexical context used to decide whether a single
// Record.GET argument is a RecordID value. Rules and the LSP inlay-hint layer
// build it from the same semantic model, so both classify arguments alike.
type RecordIDArgContext struct {
	Obj        *objectfile.ObjectFile
	WS         *objectfile.WorkspaceIndex
	Scope      *semantic.Scope
	Symbols    *semantic.ObjectSymbols
	WithActive bool
	WithSchema *objectfile.TableSchema
}

// IsRecordIDArg reports whether tokens[start:end] is a statically RecordID-typed
// expression: RecordRef/Record RECORDID (with or without parentheses), a bare
// RECORDID inside WITH or on an own Rec, a RecordID variable or array element,
// a RecordID field of a Record, or a procedure returning RecordID. Any other
// shape, and any unresolvable receiver, returns false.
func (c RecordIDArgContext) IsRecordIDArg(tokens []cal.Token, start, end int) bool {
	if c.Symbols == nil {
		return false
	}
	code := cal063CodeTokens(tokens, start, end)
	for len(code) >= 2 && tokens[code[0]].Kind == cal.TokLParen && matchCloseParen(tokens, code[0]) == code[len(code)-1] {
		code = code[1 : len(code)-1]
	}
	if len(code) == 0 {
		return false
	}
	switch tokens[code[len(code)-1]].Kind {
	case cal.TokRParen:
		return c.callIsRecordID(tokens, code)
	case cal.TokRBracket:
		return c.indexedVarIsRecordID(tokens, code)
	case cal.TokIdent, cal.TokQuotedIdent:
		return c.nameIsRecordID(tokens, code)
	}
	return false
}

// nameIsRecordID handles an argument ending in a plain name: a bare identifier
// or a Receiver.Name member access without call parentheses.
func (c RecordIDArgContext) nameIsRecordID(tokens []cal.Token, code []int) bool {
	name := tokens[code[len(code)-1]]
	if len(code) == 1 {
		return c.bareNameIsRecordID(name)
	}
	dot := len(code) - 2
	if tokens[code[dot]].Kind != cal.TokDot {
		return false
	}
	baseType, subtypeID, ok := c.receiverInfo(tokens, code[:dot])
	if !ok {
		return false
	}
	if isRecordIDBuiltin(name) {
		return baseType == "Record" || baseType == "RecordRef"
	}
	if !strings.EqualFold(baseType, "Record") || subtypeID <= 0 {
		return false
	}
	schema := semantic.LookupTableSchema(c.Obj, c.WS, subtypeID)
	return cal063IsRecordIDField(schema.Field(name.IdentName()))
}

// callIsRecordID handles an argument ending in a call: RECORDID() or a
// procedure call, optionally qualified by a receiver.
func (c RecordIDArgContext) callIsRecordID(tokens []cal.Token, code []int) bool {
	rp := code[len(code)-1]
	lp := matchOpenBack(tokens, rp, cal.TokLParen, cal.TokRParen)
	k := sort.SearchInts(code, lp)
	if lp < 0 || k >= len(code) || code[k] != lp || k == 0 {
		return false
	}
	callee := tokens[code[k-1]]
	if !cal063IsIdentTok(callee) {
		return false
	}
	noArgs := k == len(code)-2
	if k == 1 {
		if isRecordIDBuiltin(callee) {
			return noArgs && (c.WithActive || c.Symbols.HasOwnRecord())
		}
		sig, ok := c.Symbols.ProcSignatures[strings.ToLower(callee.IdentName())]
		return ok && sig != nil && strings.EqualFold(sig.ReturnType.BaseType, "RecordID")
	}
	dot := k - 2
	if tokens[code[dot]].Kind != cal.TokDot {
		return false
	}
	baseType, subtypeID, ok := c.receiverInfo(tokens, code[:dot])
	if !ok {
		return false
	}
	if isRecordIDBuiltin(callee) {
		return noArgs && (strings.EqualFold(baseType, "Record") || strings.EqualFold(baseType, "RecordRef"))
	}
	schema := semantic.LookupObjectSchema(c.Obj, c.WS, baseType, subtypeID)
	if schema == nil {
		return false
	}
	sig, ok := schema.ProcSignatures[strings.ToLower(callee.IdentName())]
	if !ok {
		return false
	}
	retType, _ := objectfile.ParseFieldDataType(sig.ReturnType)
	return strings.EqualFold(retType, "RecordID")
}

// indexedVarIsRecordID handles an array element Name[...] of a RecordID array.
func (c RecordIDArgContext) indexedVarIsRecordID(tokens []cal.Token, code []int) bool {
	if len(code) < 4 || !cal063IsIdentTok(tokens[code[0]]) || tokens[code[1]].Kind != cal.TokLBracket {
		return false
	}
	if matchOpenBack(tokens, code[len(code)-1], cal.TokLBracket, cal.TokRBracket) != code[1] {
		return false
	}
	return cal063IsRecordIDVar(c.Scope.LookupVar(strings.ToLower(tokens[code[0]].IdentName())), true)
}

// bareNameIsRecordID resolves an unqualified name: a declared variable first,
// then the RECORDID builtin, the WITH target's fields and own Rec fields.
func (c RecordIDArgContext) bareNameIsRecordID(tok cal.Token) bool {
	if sym := c.Scope.LookupVar(strings.ToLower(tok.IdentName())); sym != nil {
		return cal063IsRecordIDVar(sym, false)
	}
	if isRecordIDBuiltin(tok) {
		return c.WithActive || c.Symbols.HasOwnRecord()
	}
	if c.WithActive {
		return c.WithSchema != nil && cal063IsRecordIDField(c.WithSchema.Field(tok.IdentName()))
	}
	if c.Symbols.HasOwnRecord() {
		if sym := c.Symbols.LookupOwnField(strings.ToLower(tok.IdentName())); sym != nil {
			return strings.EqualFold(sym.Type.BaseType, "RecordID")
		}
	}
	return false
}

// receiverInfo resolves the receiver of a member access. Only a plain
// identifier or an indexed identifier Name[...] that starts the argument is
// accepted; chained receivers are rejected by semantic.DirectReceiverInfo.
func (c RecordIDArgContext) receiverInfo(tokens []cal.Token, recv []int) (string, int, bool) {
	m := len(recv)
	if m == 0 || !cal063IsIdentTok(tokens[recv[0]]) {
		return "", 0, false
	}
	if m > 1 && (m < 4 || tokens[recv[1]].Kind != cal.TokLBracket || tokens[recv[m-1]].Kind != cal.TokRBracket ||
		matchOpenBack(tokens, recv[m-1], cal.TokLBracket, cal.TokRBracket) != recv[1]) {
		return "", 0, false
	}
	return semantic.DirectReceiverInfo(tokens, recv[m-1], c.Scope, c.Symbols)
}

// cal063IsRecordIDArg classifies one GET argument for the rules engine.
func cal063IsRecordIDArg(tokens []cal.Token, start, end int, obj *objectfile.ObjectFile, ws *objectfile.WorkspaceIndex, scope *localScope, osym *objectSymbols, ctx withRecordContext) bool {
	return RecordIDArgContext{
		Obj:        obj,
		WS:         ws,
		Scope:      scope.ensureCore(),
		Symbols:    osym.semanticSymbols(),
		WithActive: ctx.active,
		WithSchema: ctx.schema,
	}.IsRecordIDArg(tokens, start, end)
}

func cal063CodeTokens(tokens []cal.Token, start, end int) []int {
	var code []int
	for i := start; i < end && i < len(tokens); i++ {
		if !tokens[i].IsTrivia() {
			code = append(code, i)
		}
	}
	return code
}

// isRecordIDBuiltin reports whether tok is the unquoted RECORDID builtin.
func isRecordIDBuiltin(tok cal.Token) bool {
	return tok.Kind == cal.TokIdent && strings.EqualFold(tok.Text, "RECORDID")
}

func cal063IsRecordIDField(tf *objectfile.TableField) bool {
	return tf != nil && strings.EqualFold(tf.BaseType, "RecordID")
}

// cal063IsRecordIDVar reports whether a variable's declared type is RecordID,
// either scalar (indexed == false) or as an ARRAY element (indexed == true).
func cal063IsRecordIDVar(sym *semantic.Symbol, indexed bool) bool {
	if sym == nil || sym.Decl == nil {
		return false
	}
	text := strings.TrimSpace(sym.Decl.TypeText)
	isArray := len(text) >= len("ARRAY") && strings.EqualFold(text[:len("ARRAY")], "ARRAY")
	if isArray != indexed {
		return false
	}
	return strings.EqualFold(semantic.ParseTypeText(text, nil, nil).BaseType, "RecordID")
}
