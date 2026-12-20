package rules

import (
	"strings"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/objectfile"
	"prereviewcal/internal/semantic"
)

// localScope is a thin compatibility adapter around semantic.Scope. Legacy
// rules read its vars/osym fields directly; resolution logic lives in
// internal/semantic.

type localScope struct {
	vars    map[string]*cal.VarDecl // local variables, parameters, return value (or test fixtures)
	osym    *objectSymbols          // parent object-level symbols (globals, procs, dataItems, ownFields)
	core    *semantic.Scope
	coreLen int
}

// lookupVar resolves a lowercased variable name in local scope first, falling back to object globals.
func (s *localScope) lookupVar(lower string) (*cal.VarDecl, bool) {
	if s == nil {
		return nil, false
	}
	return semantic.LookupVarDecl(lower, s.vars, s.osym.semanticSymbols())
}

// knownName reports whether the lowercased identifier is a declared variable,
// object procedure, DataItem or own-table field (never a builtin reference).
func (s *localScope) knownName(lower string) bool {
	if s == nil {
		return false
	}
	return semantic.KnownName(lower, s.vars, s.osym.semanticSymbols())
}

// knownNameAt reports whether the identifier at tokens[idx] refers to a
// declared variable, DataItem, own-table field, or matching object procedure.
// When an unqualified name collides with a NAV global builtin and matches only
// an object procedure whose signature is incompatible with the call site, it
// returns false so keyword/builtin casing rules treat the call as the builtin.
func (s *localScope) knownNameAt(tokens []cal.Token, idx int) bool {
	if s == nil {
		return false
	}
	tok := tokens[idx]
	lower := strings.ToLower(tok.IdentName())
	if _, ok := s.lookupVar(lower); ok {
		return true
	}
	if s.osym != nil {
		if _, ok := s.osym.dataItems[lower]; ok {
			return true
		}
		if _, ok := s.osym.ownFields[lower]; ok {
			return true
		}
		if p, ok := s.osym.procs[lower]; ok {
			if tok.Kind == cal.TokIdent && cal.IsGlobalBuiltin(tok.Text) && !callMatchesProc(tokens, idx, p, s) {
				return false
			}
			return true
		}
	}
	return false
}

func buildLocalScope(params []*cal.VarDecl, retVar *cal.VarDecl, localVars *cal.VarSection, osym *objectSymbols) *localScope {
	syms := osym.semanticSymbols()
	core := semantic.NewLocalScope(params, retVar, localVars, syms)
	// Keep the legacy map populated for other rules that inspect scope.vars.
	vars := map[string]*cal.VarDecl{}
	for lower, sym := range core.Vars {
		if sym != nil && sym.Decl != nil {
			vars[lower] = sym.Decl
		}
	}
	if len(vars) == 0 {
		vars = nil
	}
	coreLen := 0
	if vars != nil {
		coreLen = len(vars)
	}
	return &localScope{vars: vars, osym: osym, core: core, coreLen: coreLen}
}

// ensureCore returns a semantic scope reflecting any test/adapter mutation of
// the legacy vars map.
func (s *localScope) ensureCore() *semantic.Scope {
	if s == nil {
		return nil
	}
	if s.core != nil && s.coreLen == len(s.vars) {
		return s.core
	}
	var globals *semantic.Scope
	if syms := s.osym.semanticSymbols(); syms != nil {
		globals = &semantic.Scope{Kind: semantic.ScopeGlobal, Vars: syms.Globals}
	}
	core := &semantic.Scope{Kind: semantic.ScopeProcedure, Parent: globals, Vars: map[string]*semantic.Symbol{}}
	for lower, vd := range s.vars {
		if vd == nil {
			continue
		}
		core.Vars[lower] = &semantic.Symbol{
			Name: vd.Name, Lower: lower, Kind: semantic.SymLocalVar,
			Decl: vd, Type: semantic.TypeFromVarDecl(vd, nil, nil),
			NameStart: vd.NameStart, NameEnd: vd.NameEnd,
			DeclStart: vd.StartOffset, DeclEnd: vd.EndOffset,
		}
	}
	s.core = core
	s.coreLen = len(s.vars)
	return core
}

// objectSymbols retains the historical fields for other rules while its
// resolution behavior lives in semantic.ObjectSymbols.
type objectSymbols struct {
	globals     map[string]*cal.VarDecl
	procs       map[string]*cal.ProcDecl
	dataItems   map[string]int // lower -> tableID
	ownFields   map[string]string
	hasOwnRec   bool
	sourceTable int
	core        *semantic.ObjectSymbols
}

func (o *objectSymbols) semanticSymbols() *semantic.ObjectSymbols {
	if o == nil {
		return nil
	}
	if o.core != nil {
		return o.core
	}
	core := &semantic.ObjectSymbols{
		SourceTable:    o.sourceTable,
		HasOwnRec:      o.hasOwnRec,
		Globals:        make(map[string]*semantic.Symbol, len(o.globals)),
		Procs:          make(map[string]*semantic.Symbol, len(o.procs)),
		DataItems:      make(map[string]*semantic.Symbol, len(o.dataItems)),
		OwnFields:      make(map[string]*semantic.Symbol, len(o.ownFields)),
		FieldOptions:   map[string][]string{},
		PublicProcs:    map[string]objectfile.ProcSignature{},
		ProcSignatures: map[string]*semantic.ProcSignature{},
	}
	for lower, vd := range o.globals {
		if vd == nil {
			continue
		}
		core.Globals[lower] = &semantic.Symbol{
			Name: vd.Name, Lower: lower, Kind: semantic.SymGlobalVar,
			Decl: vd, Type: semantic.TypeFromVarDecl(vd, nil, nil),
			NameStart: -1, NameEnd: -1, DeclStart: -1, DeclEnd: -1,
		}
	}
	for lower, p := range o.procs {
		if p == nil {
			continue
		}
		core.Procs[lower] = &semantic.Symbol{
			Name: p.Name, Lower: lower, Kind: semantic.SymProcedure,
			Proc: p, IsLocal: p.IsLocal, NameStart: -1, NameEnd: -1, DeclStart: -1, DeclEnd: -1,
		}
	}
	for lower, id := range o.dataItems {
		core.DataItems[lower] = &semantic.Symbol{
			Name: lower, Lower: lower, Kind: semantic.SymDataItem,
			Type:      semantic.Type{BaseType: "Record", SubtypeID: id},
			NameStart: -1, NameEnd: -1, DeclStart: -1, DeclEnd: -1,
		}
	}
	for lower, canonical := range o.ownFields {
		core.OwnFields[lower] = &semantic.Symbol{
			Name: canonical, Lower: lower, Kind: semantic.SymField,
			NameStart: -1, NameEnd: -1, DeclStart: -1, DeclEnd: -1,
		}
	}
	o.core = core
	return core
}

// buildObjectSymbols returns the object-level symbols for obj/cs. The result is
// memoized on obj per cs and shared by every caller, so it must be treated as
// read-only.
func buildObjectSymbols(obj *objectfile.ObjectFile, cs *cal.CodeSection) *objectSymbols {
	return obj.CachedSymbols(cs, func() any {
		return objectSymbolsFromCore(semantic.BuildObjectSymbols(obj, cs))
	}).(*objectSymbols)
}

func objectSymbolsFromCore(core *semantic.ObjectSymbols) *objectSymbols {
	if core == nil {
		return &objectSymbols{
			globals:   map[string]*cal.VarDecl{},
			procs:     map[string]*cal.ProcDecl{},
			dataItems: map[string]int{},
			ownFields: map[string]string{},
		}
	}
	osym := &objectSymbols{
		globals:     make(map[string]*cal.VarDecl, len(core.Globals)),
		procs:       make(map[string]*cal.ProcDecl, len(core.Procs)),
		dataItems:   make(map[string]int, len(core.DataItems)),
		ownFields:   make(map[string]string, len(core.OwnFields)),
		hasOwnRec:   core.HasOwnRec,
		sourceTable: core.SourceTable,
		core:        core,
	}
	for lower, sym := range core.Globals {
		if sym.Decl != nil {
			osym.globals[lower] = sym.Decl
		}
	}
	for lower, sym := range core.Procs {
		if sym.Proc != nil {
			osym.procs[lower] = sym.Proc
		}
	}
	for lower, sym := range core.DataItems {
		osym.dataItems[lower] = sym.Type.SubtypeID
	}
	for lower, sym := range core.OwnFields {
		osym.ownFields[lower] = sym.Name
	}
	return osym
}

// chainRootVar and directReceiverInfo delegate to internal/semantic.
func chainRootVar(tokens []cal.Token, recvIdx int, scope *localScope) *cal.VarDecl {
	if scope == nil {
		return nil
	}
	return semantic.ChainRootVar(tokens, recvIdx, scope.ensureCore())
}

func directReceiverInfo(tokens []cal.Token, recvIdx int, scope *localScope, osym *objectSymbols) (baseType string, subtypeID int, ok bool) {
	var core *semantic.Scope
	if scope != nil {
		core = scope.ensureCore()
	}
	return semantic.DirectReceiverInfo(tokens, recvIdx, core, osym.semanticSymbols())
}

// lookupTableSchema / lookupObjectSchema are thin adapters over semantic.
func lookupTableSchema(obj *objectfile.ObjectFile, ws *objectfile.WorkspaceIndex, tableID int) *objectfile.TableSchema {
	return semantic.LookupTableSchema(obj, ws, tableID)
}

func lookupObjectSchema(obj *objectfile.ObjectFile, ws *objectfile.WorkspaceIndex, objectType string, id int) *objectfile.TableSchema {
	return semantic.LookupObjectSchema(obj, ws, objectType, id)
}
