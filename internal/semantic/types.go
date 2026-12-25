// Package semantic implements a lightweight, position-aware semantic model for
// NAV 2017 C/AL object files. It is shared by rules and is intended as the
// foundation for navigation features (definition, references, hover, ...).
package semantic

import (
	"strings"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/objectfile"
)

// SymbolKind identifies what a declaration or implicit symbol represents.
type SymbolKind int

const (
	SymUnknown SymbolKind = iota
	SymGlobalVar
	SymLocalVar
	SymParam
	SymReturnVar
	SymProcedure
	SymDataItem
	SymField
	SymOptionValue
	SymImplicitRecord
	SymSystemObject
	SymBuiltin
	SymXMLportElement
	SymReportLabel
	SymPageControl
)

// Type describes an inferred C/AL type. BaseType is the canonical base type
// name ("Record", "Code", "Text", "Option", "Codeunit", ...). SubtypeID is the
// referenced object ID for Record/Codeunit/Page/Report/Query/XMLport/Port
// types (or 0). Schema is resolved through the current object or the workspace
// index when available.
type Type struct {
	BaseType     string
	SubtypeID    int
	Length       int
	Schema       *objectfile.TableSchema
	Field        *objectfile.TableField
	FieldName    string
	OptionValues []string
	IsTemporary  bool
}

// Known reports whether the type has a usable base type.
func (t Type) Known() bool { return strings.TrimSpace(t.BaseType) != "" }

// IsRecord reports whether t is a Record/Table type.
func (t Type) IsRecord() bool { return strings.EqualFold(t.BaseType, "Record") }

// TableID returns the resolved table/object ID associated with the type.
func (t Type) TableID() int {
	if t.Schema != nil {
		return t.Schema.TableID
	}
	if t.IsRecord() {
		return t.SubtypeID
	}
	return 0
}

// Symbol is one declaration or implicit semantic symbol. All byte positions
// are absolute offsets in the analyzed ObjectFile.Raw (NameStart/NameEnd cover
// the identifier token; DeclStart/DeclEnd cover the whole declaration when
// known). Synthetic/implicit symbols have -1 positions.
type Symbol struct {
	Name      string
	Lower     string
	Kind      SymbolKind
	Type      Type
	Scope     *Scope
	Decl      *cal.VarDecl
	Proc      *cal.ProcDecl
	DataItem  *objectfile.DataItemDecl
	NameStart int
	NameEnd   int
	DeclStart int
	DeclEnd   int

	IsVarParam  bool
	IsLocal     bool
	IsEvent     bool
	IsExternal  bool
	IsTemporary bool
	Owner       *objectfile.TableSchema

	// OptionSymbol is the owning field symbol for SymOptionValue.
	OptionSymbol *Symbol
}

// Position returns the identifier span, or (-1, -1) when the symbol is
// implicit.
func (s *Symbol) Position() (int, int) {
	if s == nil {
		return -1, -1
	}
	return s.NameStart, s.NameEnd
}

// ScopeKind distinguishes lexical scopes.
type ScopeKind int

const (
	ScopeGlobal ScopeKind = iota
	ScopeProcedure
	ScopeTrigger
	ScopeWith
)

// WithInfo describes the target of a WITH scope.
type WithInfo struct {
	Active     bool
	Name       string
	Target     Type
	Schema     *objectfile.TableSchema
	TableID    int
	ExprStart  int
	ExprEnd    int
	ExprSource string
}

// Scope is a lexical scope. Procedure/trigger scopes hold params, return
// values and locals; WITH scopes hold the target type/context; the global
// scope holds globals and is the root of the tree.
type Scope struct {
	Kind     ScopeKind
	Parent   *Scope
	Children []*Scope
	Model    *Model
	Unit     *Unit
	Start    int
	End      int
	Depth    int
	Vars     map[string]*Symbol
	VarList  []*Symbol
	With     *WithInfo
}

// LookupLocal returns a symbol declared directly in this scope.
func (s *Scope) LookupLocal(lower string) *Symbol {
	if s == nil || s.Vars == nil {
		return nil
	}
	return s.Vars[lower]
}

// LookupVar returns the nearest variable-like declaration visible from this
// scope (locals, parameters, return value, then globals). It intentionally
// stops before WITH fields so local declarations shadow WITH targets.
func (s *Scope) LookupVar(lower string) *Symbol {
	if s == nil || lower == "" {
		return nil
	}
	for cur := s; cur != nil; cur = cur.Parent {
		if cur.Kind == ScopeWith {
			continue
		}
		if sym := cur.LookupLocal(lower); sym != nil {
			return sym
		}
	}
	return nil
}

// UnitKind distinguishes procedures and embedded triggers.
type UnitKind int

const (
	UnitProcedure UnitKind = iota
	UnitTrigger
)

// Unit is one procedure or embedded trigger with its scope, body range,
// body tokens (absolute offsets in ObjectFile.Raw) and resolved references.
type Unit struct {
	Model       *Model
	Kind        UnitKind
	Name        string
	Proc        *cal.ProcDecl
	Trigger     objectfile.TriggerBlock
	Scope       *Scope
	Start       int // declaration range start (absolute)
	End         int // declaration range end (absolute)
	BodyStart   int // BEGIN token offset (absolute)
	BodyEnd     int // end of END[;] (absolute)
	ReturnType     Type
	ImplicitSchema *objectfile.TableSchema // owning Report DataItem table schema for embedded DataItem triggers
	Decls          []*Symbol
	Tokens      []cal.Token // body tokens in absolute offsets
	Significant []cal.Token // non-trivia body tokens (absolute)
	References  []*Reference
	WithScopes  []*Scope
}

// RefRole identifies how an identifier occurrence is used.
type RefRole int

const (
	RefUnqualified RefRole = iota
	RefMember
	RefOptionMember
	RefCall
)

// Reference is one resolved (or unresolved) identifier occurrence. Start/End
// are absolute byte offsets in ObjectFile.Raw.
type Reference struct {
	Model    *Model
	Unit     *Unit
	Scope    *Scope
	Name     string
	Lower    string
	Start    int
	End      int
	Role     RefRole
	Symbol   *Symbol
	Type     Type
	Receiver    *Type
	With        *WithInfo
	Builtin     bool
	UnknownWith bool
}

// WithRecordContext is the token-indexed WITH context used by record rules.
// It is a projection of semantic WITH scopes onto a token stream.
type WithRecordContext struct {
	Active  bool
	Name    string
	Schema  *objectfile.TableSchema
	TableID int
}
