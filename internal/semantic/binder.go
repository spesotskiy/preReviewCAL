package semantic

import (
	"regexp"
	"sort"
	"strings"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/objectfile"
	"prereviewcal/internal/syntax"
)

// Model is the immutable semantic model of one object file. After Bind returns,
// all read-only queries (resolution, references, type inference, token slices)
// are safe for concurrent use.
type Model struct {
	Obj        *objectfile.ObjectFile
	WS         *objectfile.WorkspaceIndex
	Tree       *syntax.Tree // optional caller-supplied CST (Bind itself does not parse)
	Symbols    *ObjectSymbols
	Globals    *Scope
	Units      []*Unit
	Scopes     []*Scope
	References []*Reference
}

// Bind builds the semantic model from the object's CODE/trigger declarations
// and lossless code token slices. The binder's own token scanner never hangs on
// malformed C/AL (unlike full CST parsing on broken call arguments); a caller
// that already has a CST can pass it to BindTree to reuse its token stream.
func Bind(obj *objectfile.ObjectFile, ws *objectfile.WorkspaceIndex) *Model {
	return bindObject(nil, obj, ws)
}

// Analyze is an alias for Bind.
func Analyze(obj *objectfile.ObjectFile, ws *objectfile.WorkspaceIndex) *Model {
	return Bind(obj, ws)
}

// BindTree builds the model while reusing an already parsed CST token stream
// for unit body ranges.
func BindTree(tree *syntax.Tree, obj *objectfile.ObjectFile, ws *objectfile.WorkspaceIndex) *Model {
	return bindObject(tree, obj, ws)
}

func bindObject(tree *syntax.Tree, obj *objectfile.ObjectFile, ws *objectfile.WorkspaceIndex) *Model {
	m := &Model{Obj: obj, WS: ws, Tree: tree}
	if obj == nil {
		m.Symbols = &ObjectSymbols{
			Globals: map[string]*Symbol{}, Procs: map[string]*Symbol{},
			DataItems: map[string]*Symbol{}, OwnFields: map[string]*Symbol{},
			FieldOptions: map[string][]string{}, PublicProcs: map[string]objectfile.ProcSignature{},
			ProcSignatures: map[string]*ProcSignature{},
		}
		m.Globals = &Scope{Kind: ScopeGlobal, Model: m, Vars: map[string]*Symbol{}}
		m.Scopes = append(m.Scopes, m.Globals)
		return m
	}
	var cs *cal.CodeSection
	if obj.Code != nil {
		cs = obj.CodeSection()
	}
	syms := BuildObjectSymbols(obj, cs)
	m.Symbols = syms
	m.enrichSymbols(cs)
	m.fillOwnFieldPositions()
	m.fillDataItemPositions()

	m.Globals = &Scope{Kind: ScopeGlobal, Model: m, Vars: syms.Globals, Start: 0, End: len(obj.Raw), Depth: 0}
	for _, sym := range syms.Globals {
		m.Globals.VarList = append(m.Globals.VarList, sym)
	}
	m.Scopes = append(m.Scopes, m.Globals)

	codeBase := 0
	if obj.Code != nil {
		codeBase = obj.Code.StartOffset
	}

	// Embedded triggers first (matching the historical record-body order).
	for i := range obj.Triggers {
		tr := obj.Triggers[i]
		td := obj.ParseTrigger(tr)
		unit := &Unit{
			Model: m, Kind: UnitTrigger, Name: tr.Name,
			Trigger: tr, Start: tr.StartOffset, End: tr.EndOffset,
			BodyStart: -1, BodyEnd: -1,
		}
		scope := &Scope{
			Kind: ScopeTrigger, Parent: m.Globals, Model: m, Unit: unit,
			Start: tr.StartOffset, End: tr.EndOffset, Depth: 1,
		}
		if td != nil && td.LocalVars != nil {
			for _, vd := range td.LocalVars.Decls {
				sym := makeVarSymbol(vd, SymLocalVar, tr.StartOffset, obj, ws, scope)
				scope.addVar(sym)
				unit.Decls = append(unit.Decls, sym)
			}
		}
		if td != nil {
			if td.BodyStart >= 0 {
				unit.BodyStart = tr.StartOffset + td.BodyStart
			}
			if td.BodyEnd >= 0 {
				unit.BodyEnd = tr.StartOffset + td.BodyEnd
			}
		}
		unit.Scope = scope
		m.Units = append(m.Units, unit)
		m.Scopes = append(m.Scopes, scope)
	}

	// CODE procedures.
	if cs != nil {
		for _, proc := range cs.Procedures {
			if proc == nil {
				continue
			}
			unit := &Unit{
				Model: m, Kind: UnitProcedure, Name: proc.Name, Proc: proc,
				Start: codeBase + proc.StartOffset, End: codeBase + proc.EndOffset,
				BodyStart: -1, BodyEnd: -1,
			}
			scope := &Scope{
				Kind: ScopeProcedure, Parent: m.Globals, Model: m, Unit: unit,
				Start: unit.Start, End: unit.End, Depth: 1,
			}
			for _, p := range proc.Params {
				if p == nil || p.Name == "" {
					continue
				}
				sym := makeVarSymbol(p, SymParam, codeBase, obj, ws, scope)
				scope.addVar(sym)
				unit.Decls = append(unit.Decls, sym)
			}
			if proc.ReturnVar != nil && proc.ReturnVar.Name != "" {
				sym := makeVarSymbol(proc.ReturnVar, SymReturnVar, codeBase, obj, ws, scope)
				scope.addVar(sym)
				unit.Decls = append(unit.Decls, sym)
			}
			if proc.LocalVars != nil {
				for _, vd := range proc.LocalVars.Decls {
					if vd == nil || vd.Name == "" {
						continue
					}
					sym := makeVarSymbol(vd, SymLocalVar, codeBase, obj, ws, scope)
					scope.addVar(sym)
					unit.Decls = append(unit.Decls, sym)
				}
			}
			if proc.BodyStart >= 0 {
				unit.BodyStart = codeBase + proc.BodyStart
			}
			if proc.BodyEnd >= 0 {
				unit.BodyEnd = codeBase + proc.BodyEnd
			}
			if sig := syms.ProcSignatures[strings.ToLower(proc.Name)]; sig != nil {
				unit.ReturnType = sig.ReturnType
			}
			unit.Scope = scope
			m.Units = append(m.Units, unit)
			m.Scopes = append(m.Scopes, scope)
		}
	}

	for _, unit := range m.Units {
		if unit.BodyStart >= 0 && unit.BodyEnd > unit.BodyStart {
			unit.Tokens = m.unitTokens(unit.BodyStart, unit.BodyEnd)
			for _, t := range unit.Tokens {
				if !t.IsTrivia() && t.Kind != cal.TokEOF {
					unit.Significant = append(unit.Significant, t)
				}
			}
		}
		m.collectWithScopes(unit)
		m.bindUnitTokens(unit)
		for i := range unit.References {
			m.References = append(m.References, unit.References[i])
		}
	}
	return m
}

func (m *Model) unitTokens(startAbs, endAbs int) []cal.Token {
	if m.Tree != nil && m.Obj != nil {
		return tokensAbsolute(m.Tree, startAbs, endAbs)
	}
	if m.Obj == nil || startAbs < 0 || endAbs > len(m.Obj.Raw) || endAbs <= startAbs {
		return nil
	}
	toks := TokenizeCode(m.Obj.Raw[startAbs:endAbs])
	for i := range toks {
		toks[i].Start += startAbs
		toks[i].End += startAbs
	}
	return toks
}

func (s *Scope) addVar(sym *Symbol) {
	if sym == nil {
		return
	}
	if s.Vars == nil {
		s.Vars = map[string]*Symbol{}
	}
	sym.Scope = s
	s.Vars[sym.Lower] = sym
	s.VarList = append(s.VarList, sym)
}

func makeVarSymbol(vd *cal.VarDecl, kind SymbolKind, base int, obj *objectfile.ObjectFile, ws *objectfile.WorkspaceIndex, scope *Scope) *Symbol {
	if vd == nil {
		return nil
	}
	return &Symbol{
		Name: vd.Name, Lower: strings.ToLower(vd.Name), Kind: kind,
		Type: TypeFromVarDecl(vd, obj, ws), Decl: vd,
		NameStart: base + vd.NameStart, NameEnd: base + vd.NameEnd,
		DeclStart: base + vd.StartOffset, DeclEnd: base + vd.EndOffset,
		IsVarParam: vd.IsVarParam, IsTemporary: vd.IsTemporary, Scope: scope,
	}
}

func (m *Model) enrichSymbols(cs *cal.CodeSection) {
	if m.Obj == nil || m.Symbols == nil {
		return
	}
	for _, sym := range m.Symbols.Globals {
		if sym.Decl != nil {
			sym.Type = TypeFromVarDecl(sym.Decl, m.Obj, m.WS)
		}
	}
	if cs != nil {
		for _, proc := range cs.Procedures {
			if proc == nil {
				continue
			}
			lower := strings.ToLower(proc.Name)
			sig := signatureForProc(m.Obj, proc, m.WS, m.Symbols.PublicProcs)
			m.Symbols.ProcSignatures[lower] = sig
			if sym := m.Symbols.Procs[lower]; sym != nil {
				sym.Type = sig.ReturnType
			}
		}
	}
	for _, sym := range m.Symbols.Procs {
		sym.Type = resolveTypeSchema(sym.Type, m.Obj, m.WS)
	}
	for _, sym := range m.Symbols.DataItems {
		if sym.Type.SubtypeID > 0 {
			sym.Type.Schema = LookupTableSchema(m.Obj, m.WS, sym.Type.SubtypeID)
		}
	}
	for lower, sym := range m.Symbols.OwnFields {
		if sym.Type.Field == nil && m.Symbols.ObjectSchema != nil {
			sym.Type.Field = m.Symbols.ObjectSchema.Field(lower)
		}
		if strings.EqualFold(sym.Type.BaseType, "Option") {
			if vals, ok := m.Symbols.FieldOptions[lower]; ok {
				sym.Type.OptionValues = vals
			}
		}
	}
}

var (
	fieldEntryRe    = regexp.MustCompile(`(?s)\{\s*\d+\s*;\s*\d*\s*;\s*([^;\r\n}]+?)\s*;`)
	dataItemEntryRe = regexp.MustCompile(`(?is)\{\s*\d+\s*;\s*\d*\s*;\s*([^;{}\r\n]+?)\s*;\s*DataItem\s*;`)
)

func (m *Model) sectionBody(name string) (int, int, bool) {
	if m == nil || m.Obj == nil {
		return 0, 0, false
	}
	for _, sec := range m.Obj.Sections {
		if strings.EqualFold(sec.Name, name) {
			if sec.BodyStart < 0 {
				sec.BodyStart = 0
			}
			if sec.BodyEnd > len(m.Obj.Raw) {
				sec.BodyEnd = len(m.Obj.Raw)
			}
			if sec.BodyEnd < sec.BodyStart {
				return 0, 0, false
			}
			return sec.BodyStart, sec.BodyEnd, true
		}
	}
	return 0, 0, false
}

func trimQuoteName(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		s = strings.ReplaceAll(s[1:len(s)-1], `""`, `"`)
	}
	return s
}

func (m *Model) fillOwnFieldPositions() {
	if m == nil || m.Symbols == nil || len(m.Symbols.OwnFields) == 0 {
		return
	}
	start, end, ok := m.sectionBody("FIELDS")
	if !ok {
		return
	}
	body := m.Obj.Raw[start:end]
	matches := fieldEntryRe.FindAllStringSubmatchIndex(body, -1)
	for _, loc := range matches {
		if len(loc) < 4 {
			continue
		}
		rawName := body[loc[2]:loc[3]]
		trimLeft := len(rawName) - len(strings.TrimLeft(rawName, " \t\r\n"))
		trimRight := len(rawName) - len(strings.TrimRight(rawName, " \t\r\n"))
		tokenText := rawName[trimLeft : len(rawName)-trimRight]
		nameStart := start + loc[2] + trimLeft
		nameEnd := nameStart + len(tokenText)
		name := trimQuoteName(tokenText)
		if name == "" {
			continue
		}
		if sym := m.Symbols.OwnFields[strings.ToLower(name)]; sym != nil {
			sym.NameStart = nameStart
			sym.NameEnd = nameEnd
		}
	}
}

func (m *Model) fillDataItemPositions() {
	if m == nil || m.Symbols == nil || len(m.Symbols.DataItems) == 0 {
		return
	}
	start, end, ok := m.sectionBody("DATASET")
	if !ok {
		return
	}
	body := m.Obj.Raw[start:end]
	matches := dataItemEntryRe.FindAllStringSubmatchIndex(body, -1)
	for i, loc := range matches {
		if len(loc) < 4 {
			continue
		}
		if i >= len(m.Obj.DataItems) {
			break
		}
		di := m.Obj.DataItems[i]
		rawName := body[loc[2]:loc[3]]
		trimLeft := len(rawName) - len(strings.TrimLeft(rawName, " \t\r\n"))
		trimRight := len(rawName) - len(strings.TrimRight(rawName, " \t\r\n"))
		tokenText := rawName[trimLeft : len(rawName)-trimRight]
		if sym := m.Symbols.DataItems[strings.ToLower(strings.TrimSpace(di.Name))]; sym != nil {
			sym.NameStart = start + loc[2] + trimLeft
			sym.NameEnd = sym.NameStart + len(tokenText)
		}
	}
}

type withSpec struct {
	kwPos       int
	targetToks  []cal.Token
	targetStart int
	targetEnd   int
	bodyStart   int
	bodyEnd     int
	bodyLen     int
}

func (m *Model) collectWithScopes(unit *Unit) {
	if unit == nil || len(unit.Significant) == 0 {
		return
	}
	toks := unit.Significant
	var specs []withSpec
	for i := range toks {
		if !isStructWord(toks, i, "WITH") {
			continue
		}
		doIdx := findDoAfterWith(toks, i)
		if doIdx <= i+1 || doIdx >= len(toks) {
			continue
		}
		bodyStart := doIdx + 1
		if bodyStart >= len(toks) {
			continue
		}
		stmt := parseOneStatement(toks, bodyStart, len(toks))
		if !stmt.ok || stmt.end <= bodyStart || stmt.end > len(toks) {
			continue
		}
		bodyEndIdx := stmt.end - 1
		bodyStartPos := toks[bodyStart].Start
		bodyEndPos := toks[bodyEndIdx].End
		if bodyEndPos <= bodyStartPos {
			continue
		}
		specs = append(specs, withSpec{
			kwPos:       toks[i].Start,
			targetToks:  append([]cal.Token(nil), toks[i+1:doIdx]...),
			targetStart: toks[i+1].Start,
			targetEnd:   toks[doIdx-1].End,
			bodyStart:   bodyStartPos,
			bodyEnd:     bodyEndPos,
			bodyLen:     bodyEndPos - bodyStartPos,
		})
	}
	if len(specs) == 0 {
		return
	}
	sort.SliceStable(specs, func(i, j int) bool { return specs[i].bodyLen > specs[j].bodyLen })
	for _, spec := range specs {
		parent := unit.Scope
		bestSpan := unit.End - unit.Start
		if bestSpan <= 0 {
			bestSpan = int(^uint(0) >> 1)
		}
		for _, existing := range unit.WithScopes {
			if existing.Start <= spec.kwPos && spec.kwPos < existing.End {
				span := existing.End - existing.Start
				if span < bestSpan {
					bestSpan = span
					parent = existing
				}
			}
		}
		typ, _ := m.runExprParser(parent, unit, spec.targetToks, false, nil)
		name := ""
		if len(spec.targetToks) > 0 {
			name = strings.TrimSpace(m.Obj.Raw[spec.targetStart:spec.targetEnd])
		}
		scope := &Scope{
			Kind: ScopeWith, Parent: parent, Model: m, Unit: unit,
			Start: spec.bodyStart, End: spec.bodyEnd, Depth: parent.Depth + 1,
		}
		w := &WithInfo{
			Active: true, Name: name, Target: typ, Schema: typ.Schema,
			ExprStart: spec.targetStart, ExprEnd: spec.targetEnd, ExprSource: name,
		}
		if typ.Schema != nil {
			w.TableID = typ.Schema.TableID
		}
		scope.With = w
		parent.Children = append(parent.Children, scope)
		unit.WithScopes = append(unit.WithScopes, scope)
		m.Scopes = append(m.Scopes, scope)
	}
}

func (m *Model) bindUnitTokens(unit *Unit) {
	if unit == nil || len(unit.Significant) == 0 {
		return
	}
	toks := unit.Significant
	for i := 0; i < len(toks); i++ {
		tok := toks[i]
		if tok.Kind != cal.TokIdent && tok.Kind != cal.TokQuotedIdent {
			continue
		}
		if tok.Kind == cal.TokIdent && cal.IsStatementKeyword(tok.Text) {
			continue
		}
		scope := m.ScopeAt(tok.Start)
		if scope == nil {
			scope = unit.Scope
		}
		prev := prevSignificantIndex(toks, i)
		if prev >= 0 && toks[prev].Kind == cal.TokDot {
			recvEnd := prevSignificantIndex(toks, prev)
			baseType := m.typeOfExprEndingAt(scope, toks, recvEnd)
			out := m.resolveMemberValue(scope, unit, exprValue{typ: baseType}, tok, true)
			if out.ref != nil {
				next := nextSignificantIndex(toks, i)
				if next >= 0 && toks[next].Kind == cal.TokLParen {
					out.ref.Role = RefCall
				}
			}
			continue
		}
		if prev >= 0 && toks[prev].Kind == cal.TokScope {
			baseEnd := prevSignificantIndex(toks, prev)
			baseType := m.typeOfExprEndingAt(scope, toks, baseEnd)
			m.resolveOptionValue(scope, unit, exprValue{typ: baseType}, tok, true)
			continue
		}
		res := m.resolveIdentifier(scope, tok)
		typ := res.symbolType()
		role := RefUnqualified
		next := nextSignificantIndex(toks, i)
		if next >= 0 && toks[next].Kind == cal.TokLParen {
			role = RefCall
			if res.symbol != nil && res.symbol.Kind == SymProcedure && !res.symbol.IsExternal {
				if sig := m.signatureFor(res.symbol.Lower); sig != nil {
					typ = sig.ReturnType
				} else {
					typ = res.symbol.Type
				}
			} else if res.builtin {
				if rt := builtinReturnType(tok.IdentName()); rt.Known() {
					typ = rt
				}
			}
		}
		ref := &Reference{
			Model: m, Unit: unit, Scope: scope,
			Name: tok.IdentName(), Lower: strings.ToLower(tok.IdentName()),
			Start: tok.Start, End: tok.End, Role: role,
			Symbol: res.symbol, Type: typ, With: res.with, Builtin: res.builtin,
		}
		unit.References = append(unit.References, ref)
	}
}

func (r resolution) symbolType() Type {
	if r.symbol != nil {
		return r.symbol.Type
	}
	return Type{}
}

func prevSignificantIndex(toks []cal.Token, idx int) int {
	for i := idx - 1; i >= 0; i-- {
		if !toks[i].IsTrivia() && toks[i].Kind != cal.TokEOF {
			return i
		}
	}
	return -1
}

func nextSignificantIndex(toks []cal.Token, idx int) int {
	for i := idx + 1; i < len(toks); i++ {
		if !toks[i].IsTrivia() && toks[i].Kind != cal.TokEOF {
			return i
		}
	}
	return -1
}

func significantInRange(toks []cal.Token, startAbs, endAbs int) []cal.Token {
	if len(toks) == 0 {
		return nil
	}
	lo, hi := 0, len(toks)
	for lo < hi {
		mid := (lo + hi) / 2
		if toks[mid].Start < startAbs {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	var out []cal.Token
	for i := lo; i < len(toks); i++ {
		t := toks[i]
		if t.Start >= endAbs {
			break
		}
		if t.End <= endAbs {
			out = append(out, t)
		}
	}
	return out
}

// UnitForBodyStart returns the unit whose body starts at absolute offset.
func (m *Model) UnitForBodyStart(bodyStart int) *Unit {
	for _, u := range m.Units {
		if u.BodyStart == bodyStart {
			return u
		}
	}
	return nil
}

// UnitAt returns the innermost unit whose declaration range contains offset.
func (m *Model) UnitAt(offset int) *Unit {
	var best *Unit
	for _, u := range m.Units {
		if u.Start <= offset && offset < u.End {
			if best == nil || (u.End-u.Start) < (best.End-best.Start) {
				best = u
			}
		}
	}
	return best
}

// ScopeAt returns the innermost lexical scope containing offset.
func (m *Model) ScopeAt(offset int) *Scope {
	if m == nil {
		return nil
	}
	var best *Scope
	for _, s := range m.Scopes {
		if s == nil || s.Kind == ScopeGlobal {
			continue
		}
		if s.Start <= offset && offset < s.End {
			if best == nil || s.Depth > best.Depth {
				best = s
			}
		}
	}
	if best == nil {
		return m.Globals
	}
	return best
}

// WithAt returns the innermost active WITH context containing offset.
func (m *Model) WithAt(offset int) *WithInfo {
	s := m.ScopeAt(offset)
	for cur := s; cur != nil; cur = cur.Parent {
		if cur.Kind == ScopeWith && cur.With != nil {
			return cur.With
		}
	}
	return nil
}

// ReferenceAt returns the reference whose identifier span contains offset.
func (m *Model) ReferenceAt(offset int) *Reference {
	for _, r := range m.References {
		if r.Start <= offset && offset < r.End {
			return r
		}
	}
	return nil
}

// TypeAt returns the declared/reference type at offset.
func (m *Model) TypeAt(offset int) Type {
	if sym := m.DeclarationAt(offset); sym != nil {
		return sym.Type
	}
	if ref := m.ReferenceAt(offset); ref != nil {
		return ref.Type
	}
	return Type{}
}

// DeclarationAt returns a declaration symbol whose name span contains offset.
func (m *Model) DeclarationAt(offset int) *Symbol {
	if m == nil || m.Symbols == nil {
		return nil
	}
	check := func(sym *Symbol) *Symbol {
		if sym != nil && sym.NameStart >= 0 && sym.NameStart <= offset && offset < sym.NameEnd {
			return sym
		}
		return nil
	}
	for _, sym := range m.Symbols.Globals {
		if s := check(sym); s != nil {
			return s
		}
	}
	for _, sym := range m.Symbols.Procs {
		if s := check(sym); s != nil {
			return s
		}
	}
	for _, sym := range m.Symbols.OwnFields {
		if s := check(sym); s != nil {
			return s
		}
	}
	for _, sym := range m.Symbols.DataItems {
		if s := check(sym); s != nil {
			return s
		}
	}
	for _, u := range m.Units {
		for _, sym := range u.Decls {
			if s := check(sym); s != nil {
				return s
			}
		}
	}
	return nil
}

// TokensRelative returns tokens covering [startAbs,endAbs) with offsets
// relative to startAbs and Line/Col relative to the slice, matching cal.Lex.
func (m *Model) TokensRelative(startAbs, endAbs int) []cal.Token {
	if m == nil || m.Obj == nil {
		return nil
	}
	if m.Tree != nil {
		return tokensFromSyntax(m.Tree, m.Obj.Raw, startAbs, endAbs)
	}
	if startAbs < 0 {
		startAbs = 0
	}
	if endAbs > len(m.Obj.Raw) {
		endAbs = len(m.Obj.Raw)
	}
	if endAbs < startAbs {
		return nil
	}
	return TokenizeCode(m.Obj.Raw[startAbs:endAbs])
}

// TypeOfExpression infers the type of the expression in the absolute byte
// range [startAbs,endAbs). When scope is nil, ScopeAt(startAbs) is used.
func (m *Model) TypeOfExpression(scope *Scope, startAbs, endAbs int) Type {
	if m == nil || m.Obj == nil {
		return Type{}
	}
	if scope == nil {
		scope = m.ScopeAt(startAbs)
	}
	if scope == nil {
		scope = m.Globals
	}
	if startAbs < 0 {
		startAbs = 0
	}
	if endAbs > len(m.Obj.Raw) {
		endAbs = len(m.Obj.Raw)
	}
	if endAbs < startAbs {
		return Type{}
	}
	rawTokens := TokenizeCode(m.Obj.Raw[startAbs:endAbs])
	var toks []cal.Token
	for _, t := range rawTokens {
		if !t.IsTrivia() && t.Kind != cal.TokEOF {
			toks = append(toks, t)
		}
	}
	typ, _ := m.runExprParser(scope, nil, toks, false, nil)
	return typ
}

// ReferencesFor returns all resolved references bound to sym.
func (m *Model) ReferencesFor(sym *Symbol) []*Reference {
	if m == nil || sym == nil {
		return nil
	}
	var out []*Reference
	for _, r := range m.References {
		if r.Symbol == sym {
			out = append(out, r)
		}
	}
	return out
}

// UnitSignificantRange returns significant tokens inside [startAbs,endAbs).
func (m *Model) UnitSignificantRange(startAbs, endAbs int) []cal.Token {
	if m == nil || m.Obj == nil {
		return nil
	}
	var base []cal.Token
	if m.Tree != nil {
		base = tokensAbsolute(m.Tree, startAbs, endAbs)
	} else {
		if startAbs < 0 {
			startAbs = 0
		}
		if endAbs > len(m.Obj.Raw) {
			endAbs = len(m.Obj.Raw)
		}
		if endAbs < startAbs {
			return nil
		}
		base = TokenizeCode(m.Obj.Raw[startAbs:endAbs])
		for i := range base {
			base[i].Start += startAbs
			base[i].End += startAbs
		}
	}
	out := make([]cal.Token, 0, len(base))
	for _, t := range base {
		if !t.IsTrivia() && t.Kind != cal.TokEOF {
			out = append(out, t)
		}
	}
	return out
}

// UnqualifiedRefs returns lowercased unqualified identifier names in the given
// body slice (used by the converted CAL001/CAL002 rules).
func UnqualifiedRefs(src string) map[string]bool {
	refs := map[string]bool{}
	addUnqualified(TokenizeCode(src), refs)
	return refs
}

// UnqualifiedRefsRange collects unqualified identifier names using the model
// token stream for [startAbs,endAbs) without re-lexing the whole file.
func (m *Model) UnqualifiedRefsRange(startAbs, endAbs int) map[string]bool {
	refs := map[string]bool{}
	if m == nil || m.Obj == nil {
		return refs
	}
	var tokens []cal.Token
	if m.Tree != nil {
		tokens = tokensFromSyntax(m.Tree, m.Obj.Raw, startAbs, endAbs)
	} else {
		if startAbs < 0 {
			startAbs = 0
		}
		if endAbs > len(m.Obj.Raw) {
			endAbs = len(m.Obj.Raw)
		}
		if endAbs <= startAbs {
			return refs
		}
		tokens = TokenizeCode(m.Obj.Raw[startAbs:endAbs])
	}
	addUnqualified(tokens, refs)
	return refs
}

func addUnqualified(tokens []cal.Token, refs map[string]bool) {
	for i, tok := range tokens {
		if tok.Kind != cal.TokIdent && tok.Kind != cal.TokQuotedIdent {
			continue
		}
		prev := cal.PrevCode(tokens, i-1)
		if prev != -1 && (tokens[prev].Kind == cal.TokDot || tokens[prev].Kind == cal.TokScope) {
			continue
		}
		if tok.Kind == cal.TokIdent && cal.IsStatementKeyword(tok.Text) {
			continue
		}
		refs[strings.ToLower(tok.IdentName())] = true
	}
}
