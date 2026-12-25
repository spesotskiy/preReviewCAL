package semantic

import (
	"strings"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/objectfile"
)

// resolution is the internal result of resolving one identifier.
type resolution struct {
	symbol      *Symbol
	with        *WithInfo
	builtin     bool
	unknownWith bool
}

func (m *Model) resolveIdentifier(scope *Scope, tok cal.Token) resolution {
	if !(tok.Kind == cal.TokIdent || tok.Kind == cal.TokQuotedIdent) {
		return resolution{}
	}
	name := tok.IdentName()
	lower := strings.ToLower(name)
	unquoted := tok.Kind == cal.TokIdent

	// 1. Local parameters/return/locals and globals. Declarations shadow WITH
	// fields and implicit records.
	if scope != nil {
		if sym := scope.LookupVar(lower); sym != nil {
			return resolution{symbol: sym}
		}
	}

	// 2. Active WITH targets, innermost first. A known schema resolves fields
	// and public procedures; an unknown schema prevents guessing implicit
	// fields but still allows explicitly known object symbols below.
	unknownWith := false
	withSym := (*Symbol)(nil)
	var withInfo *WithInfo
	var schemaProc *Symbol
	for cur := scope; cur != nil; cur = cur.Parent {
		if cur.Kind != ScopeWith || cur.With == nil {
			continue
		}
		w := cur.With
		if w.Schema == nil || isOpaqueWithTargetType(w.Target.BaseType) {
			unknownWith = true
			break
		}
		if w.Schema.HasField(name) {
			withSym = m.fieldSymbol(w.Schema, name)
			withInfo = w
			break
		}
		if w.Schema.HasProc(name) && schemaProc == nil {
			schemaProc = m.procSymbolForSchema(w.Schema, name)
			withInfo = w
		}
	}
	if withSym != nil {
		return resolution{symbol: withSym, with: withInfo}
	}
	if schemaProc != nil {
		return resolution{symbol: schemaProc, with: withInfo}
	}

	// 2b. Embedded triggers inside a Report DATASET DataItem can reference
	// that DataItem's table fields and public procedures implicitly; they take
	// precedence over other DataItem names (e.g. a field named "Sales Cycle Stage"
	// inside Opportunity Entry shadows a sibling DataItem of the same name).
	if !unknownWith && scope != nil && scope.Unit != nil && scope.Unit.ImplicitSchema != nil {
		schema := scope.Unit.ImplicitSchema
		if schema.HasField(name) {
			return resolution{symbol: m.fieldSymbol(schema, name)}
		}
		if schema.HasProc(name) {
			return resolution{symbol: m.procSymbolForSchema(schema, name)}
		}
	}

	// 3. Object-level procedures, DataItems, XMLport elements, Report labels and own-table fields.
	if sym := m.Symbols.LookupProc(lower); sym != nil {
		return resolution{symbol: sym}
	}
	if sym := m.Symbols.LookupDataItem(lower); sym != nil {
		return resolution{symbol: sym}
	}
	if sym := m.Symbols.LookupXMLportElement(lower); sym != nil {
		return resolution{symbol: sym}
	}
	if sym := m.Symbols.LookupReportLabel(lower); sym != nil {
		return resolution{symbol: sym}
	}
	if sym := m.Symbols.LookupOwnField(lower); !unknownWith && sym != nil {
		return resolution{symbol: sym}
	}

	// 4. Implicit Rec/xRec, implicit object globals (CurrFieldNo, RequestOptionsPage)
	// and system receiver/qualifier keywords.
	if unquoted {
		switch strings.ToUpper(name) {
		case "REC", "XREC":
			if m.Symbols.HasOwnRec {
				typ := Type{BaseType: "Record", SubtypeID: m.Symbols.SourceTable}
				typ = resolveTypeSchema(typ, m.Obj, m.WS)
				canonical := "Rec"
				if strings.EqualFold(name, "xRec") {
					canonical = "xRec"
				}
				return resolution{symbol: &Symbol{
					Name: canonical, Lower: strings.ToLower(canonical),
					Kind: SymImplicitRecord, Type: typ, NameStart: -1, NameEnd: -1,
				}}
			}
		case "CURRPAGE":
			return resolution{symbol: systemSymbol("CurrPage")}
		case "CURRREPORT":
			return resolution{symbol: systemSymbol("CurrReport")}
		case "CURRXMLPORT":
			return resolution{symbol: systemSymbol("CurrXMLport")}
		case "CODEUNIT":
			return resolution{symbol: systemSymbol("Codeunit")}
		case "PAGE":
			return resolution{symbol: systemSymbol("Page")}
		case "FORM":
			return resolution{symbol: systemSymbol("Form")}
		case "REPORT":
			return resolution{symbol: systemSymbol("Report")}
		case "XMLPORT":
			return resolution{symbol: systemSymbol("XMLport")}
		case "QUERY":
			return resolution{symbol: systemSymbol("Query")}
		case "FILE":
			return resolution{symbol: systemSymbol("File")}
		case "DIALOG":
			return resolution{symbol: systemSymbol("Dialog")}
		}
		if baseType, ok := cal.IsImplicitGlobalVar(m.Symbols.ObjectType, "", name); ok {
			return resolution{symbol: &Symbol{
				Name: name, Lower: lower, Kind: SymSystemObject,
				Type: Type{BaseType: baseType}, NameStart: -1, NameEnd: -1,
			}}
		}
		if cal.IsSystemQualifier(name) {
			return resolution{symbol: systemSymbol(strings.ToUpper(name))}
		}
	}
	if unknownWith {
		return resolution{unknownWith: true}
	}

	// Pages and codeunits with a source table can reference Rec fields and
	// public table procedures implicitly.
	if m.Symbols.SourceTable > 0 && m.Symbols.ObjectType != "Table" {
		if schema := LookupTableSchema(m.Obj, m.WS, m.Symbols.SourceTable); schema != nil {
			if schema.HasField(name) {
				return resolution{symbol: m.fieldSymbol(schema, name)}
			}
			if schema.HasProc(name) {
				return resolution{symbol: m.procSymbolForSchema(schema, name)}
			}
		}
	}

	// 5. Global builtins/methods are flagged but have no declaration.
	if unquoted && (cal.IsGlobalBuiltin(name) || cal.IsRecordMethod(name) || cal.IsObjectZeroArgMethod(name) || cal.IsSystemTriggerName(name)) {
		return resolution{builtin: true}
	}
	return resolution{}
}

func isOpaqueWithTargetType(baseType string) bool {
	switch strings.ToLower(strings.TrimSpace(baseType)) {
	case "query", "dotnet", "automation", "ocx", "variant", "testpage", "testrequestpage":
		return true
	default:
		return false
	}
}

func systemSymbol(name string) *Symbol {
	return &Symbol{
		Name:      name,
		Lower:     strings.ToLower(name),
		Kind:      SymSystemObject,
		Type:      Type{BaseType: name},
		NameStart: -1,
		NameEnd:   -1,
	}
}

func (m *Model) fieldSymbol(schema *objectfile.TableSchema, name string) *Symbol {
	if schema == nil {
		return nil
	}
	lower := strings.ToLower(name)
	if m.Symbols != nil && m.Symbols.ObjectSchema == schema {
		if own := m.Symbols.LookupOwnField(lower); own != nil {
			return own
		}
	}
	key := extFieldKey{schema: schema, lower: lower}
	if sym := m.extFields[key]; sym != nil {
		return sym
	}
	f := schema.Field(name)
	canonical := name
	if f != nil && f.Name != "" {
		canonical = f.Name
	} else if c, ok := schema.Fields[lower]; ok && c != "" {
		canonical = c
	}
	base := ""
	length := 0
	var fieldPtr *objectfile.TableField
	if f != nil {
		fieldPtr = f
		base = canonicalBaseType(f.BaseType)
		length = f.Length
	}
	typ := Type{
		BaseType: base, Field: fieldPtr, FieldName: canonical, Schema: schema, Length: length,
	}
	if strings.EqualFold(typ.BaseType, "Option") {
		typ.OptionValues = schema.FieldOptions[lower]
	}
	sym := &Symbol{
		Name:       canonical,
		Lower:      strings.ToLower(canonical),
		Kind:       SymField,
		IsExternal: true, Owner: schema,
		Type:      typ,
		NameStart: -1,
		NameEnd:   -1,
		DeclStart: -1,
		DeclEnd:   -1,
	}
	if !m.bound {
		if m.extFields == nil {
			m.extFields = make(map[extFieldKey]*Symbol)
		}
		m.extFields[key] = sym
	}
	return sym
}

func (m *Model) procSymbolForSchema(schema *objectfile.TableSchema, name string) *Symbol {
	if schema == nil {
		return nil
	}
	lower := strings.ToLower(name)
	canonical := name
	if c, ok := schema.Procs[lower]; ok && c != "" {
		canonical = c
	}
	if m.Symbols != nil && m.Symbols.ObjectSchema == schema {
		if own := m.Symbols.LookupProc(lower); own != nil && !own.IsLocal {
			return own
		}
	}
	return &Symbol{
		Name:       canonical,
		Lower:      strings.ToLower(canonical),
		Kind:       SymProcedure,
		Type:       ParseTypeText(schema.ProcSignatures[lower].ReturnType, m.Obj, m.WS),
		IsExternal: true,
		Owner:      schema,
		NameStart:  -1,
		NameEnd:    -1,
	}
}

// DirectReceiverInfo resolves the immediate receiver of a member access (the
// token directly before '.') to a NAV base type. recvIdx is the index of that
// token (or of the ']' closing an indexer on the root identifier). It returns
// ok = false for chained receivers (A.B.C, A.B().C) and call results
// (Func().Method), where the intermediate type is unknown.
func DirectReceiverInfo(tokens []cal.Token, recvIdx int, scope *Scope, syms *ObjectSymbols) (baseType string, subtypeID int, ok bool) {
	if recvIdx < 0 || recvIdx >= len(tokens) {
		return "", 0, false
	}
	if tokens[recvIdx].Kind == cal.TokRBracket {
		lb := matchOpenBack(tokens, recvIdx, cal.TokLBracket, cal.TokRBracket)
		if lb < 0 {
			return "", 0, false
		}
		recvIdx = cal.PrevCode(tokens, lb-1)
		if recvIdx < 0 || recvIdx >= len(tokens) {
			return "", 0, false
		}
	}
	if p := cal.PrevCode(tokens, recvIdx-1); p != -1 && (tokens[p].Kind == cal.TokDot || tokens[p].Kind == cal.TokRParen || tokens[p].Kind == cal.TokScope) {
		return "", 0, false
	}
	t := tokens[recvIdx]
	if t.Kind != cal.TokIdent && t.Kind != cal.TokQuotedIdent {
		return "", 0, false
	}
	lower := strings.ToLower(t.IdentName())
	if scope != nil {
		if sym := scope.LookupVar(lower); sym != nil {
			if sym.Kind == SymLocalVar || sym.Kind == SymParam || sym.Kind == SymReturnVar || sym.Kind == SymGlobalVar {
				if sym.Decl != nil {
					return sym.Decl.BaseType, sym.Decl.SubtypeID, true
				}
				return sym.Type.BaseType, sym.Type.SubtypeID, true
			}
		}
	}
	if syms != nil {
		if di := syms.LookupDataItem(lower); di != nil {
			return "Record", di.Type.SubtypeID, true
		}
		if xe := syms.LookupXMLportElement(lower); xe != nil && xe.Type.Known() {
			return xe.Type.BaseType, xe.Type.SubtypeID, true
		}
	}
	if t.Kind == cal.TokQuotedIdent {
		return "", 0, false
	}
	switch strings.ToUpper(t.Text) {
	case "REC", "XREC":
		st := 0
		if syms != nil {
			st = syms.SourceTable
		}
		return "Record", st, true
	case "CURRPAGE":
		return "CurrPage", 0, true
	case "CURRREPORT":
		return "CurrReport", 0, true
	case "CURRXMLPORT":
		return "CurrXMLport", 0, true
	case "CODEUNIT":
		return "Codeunit", 0, true
	case "PAGE":
		return "Page", 0, true
	case "FORM":
		return "Form", 0, true
	case "REPORT":
		return "Report", 0, true
	case "XMLPORT":
		return "XMLport", 0, true
	case "QUERY":
		return "Query", 0, true
	case "FILE":
		return "File", 0, true
	case "DIALOG":
		return "Dialog", 0, true
	}
	return "", 0, false
}

// ChainRootIdx returns the token index of the leftmost receiver identifier of
// the member-access chain ending at recvIdx (traversing dots, calls and
// indexers back), or -1 when the chain cannot be resolved.
func ChainRootIdx(tokens []cal.Token, recvIdx int) int {
	i := recvIdx
	for i >= 0 {
		switch tokens[i].Kind {
		case cal.TokRParen:
			lp := matchOpenBack(tokens, i, cal.TokLParen, cal.TokRParen)
			if lp <= 0 {
				return -1
			}
			i = cal.PrevCode(tokens, lp-1)
			continue
		case cal.TokRBracket:
			lb := matchOpenBack(tokens, i, cal.TokLBracket, cal.TokRBracket)
			if lb <= 0 {
				return -1
			}
			i = cal.PrevCode(tokens, lb-1)
			continue
		}
		p := cal.PrevCode(tokens, i-1)
		if p == -1 || tokens[p].Kind != cal.TokDot {
			break
		}
		i = cal.PrevCode(tokens, p-1)
	}
	return i
}

// ChainRootVar resolves the leftmost receiver of the member-access chain that
// ends at recvIdx (the token directly before a '.') and returns its
// declaration, or nil. Call results A.B(x).C and indexers A[i].C are
// traversed back to A.
func ChainRootVar(tokens []cal.Token, recvIdx int, scope *Scope) *cal.VarDecl {
	if scope == nil {
		return nil
	}
	i := ChainRootIdx(tokens, recvIdx)
	if i < 0 || i >= len(tokens) {
		return nil
	}
	t := tokens[i]
	if t.Kind != cal.TokIdent && t.Kind != cal.TokQuotedIdent {
		return nil
	}
	sym := scope.LookupVar(strings.ToLower(t.IdentName()))
	if sym == nil {
		return nil
	}
	return sym.Decl
}

// ChainRootSymbol returns the resolved root variable symbol of a member chain.
func ChainRootSymbol(tokens []cal.Token, recvIdx int, scope *Scope) *Symbol {
	if scope == nil {
		return nil
	}
	i := ChainRootIdx(tokens, recvIdx)
	if i < 0 || i >= len(tokens) {
		return nil
	}
	t := tokens[i]
	if t.Kind != cal.TokIdent && t.Kind != cal.TokQuotedIdent {
		return nil
	}
	return scope.LookupVar(strings.ToLower(t.IdentName()))
}

func matchOpenBack(tokens []cal.Token, closeIdx int, open, close cal.TokenKind) int {
	depth := 0
	for i := closeIdx; i >= 0; i-- {
		switch tokens[i].Kind {
		case close:
			depth++
		case open:
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

// ResolveWithSchema resolves a WITH target expression (legacy single direct
// Record/object variable/DataItem/Rec/xRec forms) to a TableSchema.
func ResolveWithSchema(recExpr string, scope *Scope, syms *ObjectSymbols, obj *objectfile.ObjectFile, ws *objectfile.WorkspaceIndex) *objectfile.TableSchema {
	recKey := strings.ToLower(strings.Trim(strings.TrimSpace(recExpr), `"`))
	if recKey == "rec" || recKey == "xrec" {
		return LookupTableSchema(obj, ws, obj.SourceTable)
	}
	if scope != nil {
		if sym := scope.LookupVar(recKey); sym != nil {
			base := ""
			subtype := 0
			if sym.Decl != nil {
				base, subtype = sym.Decl.BaseType, sym.Decl.SubtypeID
			} else {
				base, subtype = sym.Type.BaseType, sym.Type.SubtypeID
			}
			if subtype > 0 {
				switch strings.ToLower(base) {
				case "record", "codeunit", "page", "report", "query", "xmlport", "port":
					return LookupObjectSchema(obj, ws, base, subtype)
				}
			}
		}
	}
	if syms != nil {
		if di := syms.LookupDataItem(recKey); di != nil {
			return LookupTableSchema(obj, ws, di.Type.SubtypeID)
		}
	}
	return nil
}

// LexicalWithContexts indexes WITH contexts over a token slice without
// expanding WITH or moving diagnostics. Inner statements overwrite only their
// own range in the enclosing binding. It mirrors the historical record-rule
// context model and is shared by the token-based adapters.
func LexicalWithContexts(tokens []cal.Token, obj *objectfile.ObjectFile, ws *objectfile.WorkspaceIndex, scope *Scope, syms *ObjectSymbols) []*WithRecordContext {
	var contexts []*WithRecordContext
	for i := range tokens {
		if !isStructWord(tokens, i, "WITH") {
			continue
		}
		doIdx := findDoAfterWith(tokens, i)
		if doIdx < 0 {
			continue
		}
		start := cal.NextCode(tokens, doIdx+1)
		stmt := parseOneStatement(tokens, start, len(tokens))
		if !stmt.ok {
			continue
		}
		ctx := &WithRecordContext{Active: true}
		// Only a single direct Record target can be resolved unambiguously.
		recv := cal.NextCode(tokens, i+1)
		if recv >= 0 && cal.NextCode(tokens, recv+1) == doIdx {
			if base, id, ok := DirectReceiverInfo(tokens, recv, scope, syms); ok && strings.EqualFold(base, "Record") {
				ctx.Name = tokens[recv].IdentName()
				ctx.Schema = LookupTableSchema(obj, ws, id)
				if ctx.Schema != nil {
					ctx.TableID = ctx.Schema.TableID
				}
			}
		}
		if contexts == nil {
			contexts = make([]*WithRecordContext, len(tokens))
		}
		for j := start; j < stmt.end; j++ {
			contexts[j] = ctx
		}
	}
	return contexts
}

// WithContextAt returns the semantic WITH context at token index i.
func WithContextAt(contexts []*WithRecordContext, i int) WithRecordContext {
	if contexts == nil || i < 0 || i >= len(contexts) || contexts[i] == nil {
		return WithRecordContext{}
	}
	return *contexts[i]
}

func isStructWord(tokens []cal.Token, i int, word string) bool {
	if i < 0 || i >= len(tokens) || !tokens[i].IsWord(word) {
		return false
	}
	return !isMemberAccess(tokens, i)
}

func isMemberAccess(tokens []cal.Token, idx int) bool {
	prev := cal.PrevCode(tokens, idx-1)
	return prev != -1 && (tokens[prev].Kind == cal.TokDot || tokens[prev].Kind == cal.TokScope)
}

func findDoAfterWith(tokens []cal.Token, withIdx int) int {
	for i := withIdx + 1; i < len(tokens); i++ {
		if tokens[i].IsWord("DO") && !isMemberAccess(tokens, i) {
			return i
		}
	}
	return -1
}

type oneStatement struct {
	lastCode    int
	ok          bool
	end         int
	unmatchedIf bool
	empty       bool
}

func nextCodeBefore(tokens []cal.Token, idx, limit int) int {
	if idx >= limit {
		return -1
	}
	j := cal.NextCode(tokens, idx)
	if j == -1 || j >= limit {
		return -1
	}
	return j
}

func matchBlockEndSemantic(tokens []cal.Token, openIdx int) int {
	depth := 0
	for i := openIdx + 1; i < len(tokens); i++ {
		t := tokens[i]
		if t.IsTrivia() || isMemberAccess(tokens, i) {
			continue
		}
		switch {
		case t.IsWord("BEGIN") || t.IsWord("CASE") || t.IsWord("REPEAT"):
			depth++
		case t.IsWord("END") || t.IsWord("UNTIL"):
			if depth == 0 {
				return i
			}
			depth--
		}
	}
	return -1
}

func findCondCloserSemantic(tokens []cal.Token, start, limit int, word string) int {
	p, b := 0, 0
	for i := start; i < limit && i < len(tokens); i++ {
		t := tokens[i]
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
		if p != 0 || b != 0 {
			continue
		}
		if isMemberAccess(tokens, i) {
			continue
		}
		if t.IsWord(word) {
			return i
		}
		if t.Kind == cal.TokSemi || t.IsWord("END") || t.IsWord("ELSE") || t.IsWord("UNTIL") {
			return -1
		}
	}
	return -1
}

func parseSimpleStatementSemantic(tokens []cal.Token, start, limit int) oneStatement {
	p, b := 0, 0
	last := -1
	stop := -1
	i := start
scan:
	for ; i < limit && i < len(tokens); i++ {
		t := tokens[i]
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
			last = i
			continue
		case cal.TokLBracket:
			b++
			continue
		case cal.TokRBracket:
			if b > 0 {
				b--
			}
			last = i
			continue
		}
		if p == 0 && b == 0 {
			if t.Kind == cal.TokSemi || t.Kind == cal.TokColon {
				stop = i
				break scan
			}
			if !isMemberAccess(tokens, i) && (t.IsWord("END") || t.IsWord("ELSE") || t.IsWord("UNTIL")) {
				stop = i
				break scan
			}
		}
		last = i
	}
	if stop == -1 {
		if last == -1 {
			return oneStatement{end: start}
		}
		return oneStatement{lastCode: last, end: last + 1, ok: true}
	}
	if tokens[stop].Kind == cal.TokColon {
		if last == -1 {
			return oneStatement{end: start}
		}
		return oneStatement{lastCode: last, end: stop, ok: true}
	}
	if tokens[stop].Kind == cal.TokSemi {
		lastSemi := stop
		for {
			nn := nextCodeBefore(tokens, lastSemi+1, limit)
			if nn != -1 && tokens[nn].Kind == cal.TokSemi {
				lastSemi = nn
				continue
			}
			break
		}
		return oneStatement{lastCode: lastSemi, end: lastSemi + 1, ok: true}
	}
	if last == -1 {
		return oneStatement{end: start}
	}
	return oneStatement{lastCode: last, end: stop, ok: true}
}

func finishClosedBlockSemantic(tokens []cal.Token, closeIdx, limit int) oneStatement {
	last := closeIdx
	i := closeIdx
	for {
		nn := nextCodeBefore(tokens, i+1, limit)
		if nn != -1 && tokens[nn].Kind == cal.TokSemi {
			last = nn
			i = nn
			continue
		}
		break
	}
	return oneStatement{lastCode: last, end: last + 1, ok: true}
}

func parseOneStatement(tokens []cal.Token, start, limit int) oneStatement {
	if start < 0 || start >= limit || start >= len(tokens) {
		return oneStatement{end: start}
	}
	switch {
	case isStructWord(tokens, start, "BEGIN") || isStructWord(tokens, start, "CASE"):
		e := matchBlockEndSemantic(tokens, start)
		if e == -1 || e >= limit {
			return oneStatement{end: start}
		}
		return finishClosedBlockSemantic(tokens, e, limit)
	case isStructWord(tokens, start, "REPEAT"):
		u := matchBlockEndSemantic(tokens, start)
		if u == -1 || u >= limit || !tokens[u].IsWord("UNTIL") {
			return oneStatement{end: start}
		}
		cond := parseSimpleStatementSemantic(tokens, u+1, limit)
		if !cond.ok || cond.empty {
			return oneStatement{end: start}
		}
		return cond
	case isStructWord(tokens, start, "IF"):
		thenIdx := findCondCloserSemantic(tokens, start+1, limit, "THEN")
		if thenIdx == -1 {
			return oneStatement{end: start}
		}
		nxt := nextCodeBefore(tokens, thenIdx+1, limit)
		if nxt != -1 && tokens[nxt].Kind == cal.TokSemi {
			last := nxt
			for {
				nn := nextCodeBefore(tokens, last+1, limit)
				if nn != -1 && tokens[nn].Kind == cal.TokSemi {
					last = nn
					continue
				}
				break
			}
			return oneStatement{lastCode: last, end: last + 1, unmatchedIf: true, ok: true}
		}
		if nxt == -1 {
			return oneStatement{end: start}
		}
		thenSt := parseOneStatement(tokens, nxt, limit)
		if !thenSt.ok {
			return oneStatement{end: start}
		}
		el := nextCodeBefore(tokens, thenSt.end, limit)
		if el != -1 && isStructWord(tokens, el, "ELSE") {
			eb := nextCodeBefore(tokens, el+1, limit)
			if eb == -1 {
				return oneStatement{end: start}
			}
			elseSt := parseOneStatement(tokens, eb, limit)
			if !elseSt.ok {
				return oneStatement{end: start}
			}
			return oneStatement{lastCode: elseSt.lastCode, end: elseSt.end, unmatchedIf: elseSt.unmatchedIf, ok: true}
		}
		return oneStatement{lastCode: thenSt.lastCode, end: thenSt.end, unmatchedIf: true, ok: true}
	case isStructWord(tokens, start, "FOR") || isStructWord(tokens, start, "WHILE") || isStructWord(tokens, start, "WITH"):
		doIdx := findCondCloserSemantic(tokens, start+1, limit, "DO")
		if doIdx == -1 {
			return oneStatement{end: start}
		}
		bStart := nextCodeBefore(tokens, doIdx+1, limit)
		if bStart == -1 {
			return oneStatement{end: start}
		}
		body := parseOneStatement(tokens, bStart, limit)
		if !body.ok {
			return oneStatement{end: start}
		}
		return oneStatement{lastCode: body.lastCode, end: body.end, unmatchedIf: body.unmatchedIf, ok: true}
	default:
		return parseSimpleStatementSemantic(tokens, start, limit)
	}
}
