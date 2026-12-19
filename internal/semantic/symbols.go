package semantic

import (
	"strconv"
	"strings"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/objectfile"
)

// ObjectSymbols is the immutable object-level symbol table built from an
// ObjectFile. It mirrors the historical objectSymbols data used by rules and
// adds position-aware Symbol entries plus E8.1 procedure/field metadata.
type ObjectSymbols struct {
	ObjectType   string
	ObjectID     int
	ObjectName   string
	SourceTable  int
	HasOwnRec    bool
	ObjectSchema *objectfile.TableSchema

	Globals   map[string]*Symbol
	Procs     map[string]*Symbol // non-event procedures (local + public)
	DataItems map[string]*Symbol
	OwnFields map[string]*Symbol

	FieldOptions   map[string][]string
	PublicProcs    map[string]objectfile.ProcSignature // signatures from E8.1 ObjectSymbols
	ProcSignatures map[string]*ProcSignature
}

// ProcSignature is a semantic procedure signature derived from a declaration
// and (when available) E8.1 object symbols.
type ProcSignature struct {
	Name       string
	IsLocal    bool
	IsEvent    bool
	Params     []ParamSignature
	ReturnType Type
	ReturnText string
	Proc       *cal.ProcDecl
}

// ParamSignature describes one procedure parameter.
type ParamSignature struct {
	Name     string
	Type     Type
	TypeText string
	IsVar    bool
}

// LookupGlobal resolves a lowercased global variable name.
func (o *ObjectSymbols) LookupGlobal(lower string) *Symbol {
	if o == nil {
		return nil
	}
	return o.Globals[lower]
}

// LookupProc resolves a lowercased procedure name.
func (o *ObjectSymbols) LookupProc(lower string) *Symbol {
	if o == nil {
		return nil
	}
	return o.Procs[lower]
}

// LookupDataItem resolves a lowercased DataItem name.
func (o *ObjectSymbols) LookupDataItem(lower string) *Symbol {
	if o == nil {
		return nil
	}
	return o.DataItems[lower]
}

// LookupOwnField resolves a lowercased own-table field name.
func (o *ObjectSymbols) LookupOwnField(lower string) *Symbol {
	if o == nil {
		return nil
	}
	return o.OwnFields[lower]
}

// HasOwnRecord reports whether the object has an implicit Rec/xRec.
func (o *ObjectSymbols) HasOwnRecord() bool { return o != nil && o.HasOwnRec }

// SourceTableID returns the implicit record's table ID.
func (o *ObjectSymbols) SourceTableID() int {
	if o == nil {
		return 0
	}
	return o.SourceTable
}

// LookupTableSchema resolves a TableSchema for tableID from the current object
// first (self-reference, without writing to the workspace index) and then from
// the workspace index.
func LookupTableSchema(obj *objectfile.ObjectFile, ws *objectfile.WorkspaceIndex, tableID int) *objectfile.TableSchema {
	return LookupObjectSchema(obj, ws, "Table", tableID)
}

// LookupObjectSchema normalizes Record/Port object types, resolves
// self-references from obj without mutating ws, and otherwise reads ws.
func LookupObjectSchema(obj *objectfile.ObjectFile, ws *objectfile.WorkspaceIndex, objectType string, id int) *objectfile.TableSchema {
	if id <= 0 {
		return nil
	}
	switch strings.ToLower(objectType) {
	case "record":
		objectType = "Table"
	case "port":
		objectType = "XMLport"
	}
	if obj != nil && obj.ObjectID == id && strings.EqualFold(obj.ObjectType, objectType) {
		return objectfile.SchemaFromObject(obj)
	}
	if ws == nil {
		return nil
	}
	return ws.LookupObject(objectType, id)
}

func canonicalBaseType(base string) string {
	b := strings.TrimSpace(base)
	if b == "" {
		return ""
	}
	switch strings.ToLower(b) {
	case "record":
		return "Record"
	case "codeunit":
		return "Codeunit"
	case "page":
		return "Page"
	case "form":
		return "Form"
	case "report":
		return "Report"
	case "xmlport":
		return "XMLport"
	case "port":
		return "Port"
	case "query":
		return "Query"
	case "file":
		return "File"
	case "dialog":
		return "Dialog"
	case "option":
		return "Option"
	case "dotnet":
		return "DotNet"
	case "automation":
		return "Automation"
	case "ocx":
		return "OCX"
	}
	if parsed, _ := objectfile.ParseFieldDataType(b); parsed != "" && !strings.EqualFold(parsed, b) {
		return parsed
	}
	return b
}

func schemaTypeKind(base string) bool {
	switch strings.ToLower(base) {
	case "record", "codeunit", "page", "report", "query", "xmlport", "port", "table":
		return true
	}
	return false
}

// TypeFromVarDecl derives a semantic Type from a cal variable/parameter/
// return declaration. opts may be nil; when provided, Record/object schemas are
// resolved via the current object and workspace index.
func TypeFromVarDecl(vd *cal.VarDecl, obj *objectfile.ObjectFile, ws *objectfile.WorkspaceIndex) Type {
	if vd == nil {
		return Type{}
	}
	base := vd.BaseType
	if strings.TrimSpace(base) == "" {
		t := ParseTypeText(vd.TypeText, obj, ws)
		t.IsTemporary = vd.IsTemporary
		return t
	}
	t := Type{BaseType: canonicalBaseType(base), SubtypeID: vd.SubtypeID, IsTemporary: vd.IsTemporary}
	if strings.EqualFold(t.BaseType, "Code") || strings.EqualFold(t.BaseType, "Text") {
		if parsed, length := objectfile.ParseFieldDataType(vd.TypeText); strings.EqualFold(parsed, t.BaseType) {
			t.Length = length
		}
	}
	if schemaTypeKind(t.BaseType) && t.SubtypeID > 0 {
		t.Schema = LookupObjectSchema(obj, ws, t.BaseType, t.SubtypeID)
	}
	return t
}

// ParseTypeText parses a C/AL type expression such as "Record 32",
// "ARRAY [10] OF Record 32", "Code[20]", "Text[50]" or "Option".
func ParseTypeText(text string, obj *objectfile.ObjectFile, ws *objectfile.WorkspaceIndex) Type {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return Type{}
	}
	// Bracket/compact scalar forms are handled by the shared field parser.
	if parsed, length := objectfile.ParseFieldDataType(trimmed); strings.EqualFold(parsed, "Code") || strings.EqualFold(parsed, "Text") {
		return Type{BaseType: parsed, Length: length}
	}
	toks := TokenizeCode(trimmed)
	base := ""
	subtype := 0
	isTemp := false
	skipArray := false
	expectSubtype := false
	for _, tok := range toks {
		if tok.IsTrivia() || tok.Kind == cal.TokEOF {
			continue
		}
		if tok.Kind != cal.TokIdent && tok.Kind != cal.TokNumber && tok.Kind != cal.TokQuotedIdent {
			continue
		}
		word := tok.Text
		if tok.Kind == cal.TokQuotedIdent {
			word = tok.IdentName()
		}
		if strings.EqualFold(word, "TEMPORARY") {
			isTemp = true
			continue
		}
		if strings.EqualFold(word, "WITHEVENTS") || strings.EqualFold(word, "INDATASET") || strings.EqualFold(word, "TEXTCONST") || strings.EqualFold(word, "RUNONCLIENT") {
			continue
		}
		if skipArray {
			if strings.EqualFold(word, "OF") {
				skipArray = false
			}
			continue
		}
		if strings.EqualFold(word, "ARRAY") {
			skipArray = true
			continue
		}
		if base == "" {
			base = word
			expectSubtype = true
			continue
		}
		if expectSubtype {
			if tok.Kind == cal.TokNumber {
				if id, err := strconv.Atoi(word); err == nil {
					subtype = id
				}
			}
			expectSubtype = false
			// A Record/Codeunit/Page/... subtype is always a number. Other
			// type text (e.g. DotNet assembly name) does not need more words.
			if schemaTypeKind(base) || strings.EqualFold(base, "Option") {
				break
			}
		}
	}
	if base == "" {
		return Type{}
	}
	t := Type{BaseType: canonicalBaseType(base), SubtypeID: subtype, IsTemporary: isTemp}
	if strings.EqualFold(t.BaseType, "Code") || strings.EqualFold(t.BaseType, "Text") {
		if parsed, length := objectfile.ParseFieldDataType(trimmed); parsed != "" {
			t.BaseType = parsed
			t.Length = length
		}
	}
	if schemaTypeKind(t.BaseType) && t.SubtypeID > 0 {
		t.Schema = LookupObjectSchema(obj, ws, t.BaseType, t.SubtypeID)
	}
	return t
}

func (o *ObjectSymbols) fieldType(obj *objectfile.ObjectFile, schema *objectfile.TableSchema, name string, f *objectfile.TableField) Type {
	if f == nil && schema != nil {
		f = schema.Field(name)
	}
	t := Type{}
	if f != nil {
		t.BaseType = canonicalBaseType(f.BaseType)
		t.Field = f
		t.FieldName = f.Name
		t.Length = f.Length
	} else {
		t.FieldName = name
	}
	if schema != nil {
		t.Schema = schema
	}
	if strings.EqualFold(t.BaseType, "Option") && obj != nil && o != nil {
		if vals := o.optionValues(obj, schema, f, name); len(vals) > 0 {
			t.OptionValues = vals
		}
	}
	return t
}

func (o *ObjectSymbols) optionValues(obj *objectfile.ObjectFile, schema *objectfile.TableSchema, f *objectfile.TableField, name string) []string {
	if o != nil && len(o.FieldOptions) > 0 {
		if vals, ok := o.FieldOptions[strings.ToLower(name)]; ok && len(vals) > 0 {
			out := make([]string, len(vals))
			copy(out, vals)
			return out
		}
	}
	return nil
}

// BuildObjectSymbols builds object-level symbols for obj/cs. The returned value
// is independent of later workspace reads and safe for concurrent reads.
func BuildObjectSymbols(obj *objectfile.ObjectFile, cs *cal.CodeSection) *ObjectSymbols {
	o := &ObjectSymbols{
		Globals:        make(map[string]*Symbol),
		Procs:          make(map[string]*Symbol),
		DataItems:      make(map[string]*Symbol),
		OwnFields:      make(map[string]*Symbol),
		FieldOptions:   make(map[string][]string),
		PublicProcs:    make(map[string]objectfile.ProcSignature),
		ProcSignatures: make(map[string]*ProcSignature),
	}
	if obj == nil {
		return o
	}
	o.ObjectType = obj.ObjectType
	o.ObjectID = obj.ObjectID
	o.ObjectName = obj.ObjectName
	o.SourceTable = obj.SourceTable
	o.HasOwnRec = obj.ObjectType == "Table" || obj.ObjectType == "Page" || obj.SourceTable > 0
	o.ObjectSchema = objectfile.SchemaFromObject(obj)
	if syms := objectfile.ExtractObjectSymbols(obj); syms != nil {
		for k, v := range syms.FieldOptions {
			cp := make([]string, len(v))
			copy(cp, v)
			o.FieldOptions[k] = cp
		}
		for _, p := range syms.PublicProcs {
			o.PublicProcs[strings.ToLower(p.Name)] = p
		}
	}
	codeBase := 0
	if obj.Code != nil {
		codeBase = obj.Code.StartOffset
	}
	if cs != nil {
		if cs.GlobalVars != nil {
			for _, v := range cs.GlobalVars.Decls {
				if v == nil || v.Name == "" {
					continue
				}
				sym := &Symbol{
					Name:        v.Name,
					Lower:       strings.ToLower(v.Name),
					Kind:        SymGlobalVar,
					Type:        TypeFromVarDecl(v, obj, nil),
					Decl:        v,
					NameStart:   codeBase + v.NameStart,
					NameEnd:     codeBase + v.NameEnd,
					DeclStart:   codeBase + v.StartOffset,
					DeclEnd:     codeBase + v.EndOffset,
					IsVarParam:  v.IsVarParam,
					IsTemporary: v.IsTemporary,
				}
				o.Globals[sym.Lower] = sym
			}
		}
		for _, p := range cs.Procedures {
			if p == nil || p.IsEvent || p.Name == "" {
				continue
			}
			sym := &Symbol{
				Name:      p.Name,
				Lower:     strings.ToLower(p.Name),
				Kind:      SymProcedure,
				Proc:      p,
				IsLocal:   p.IsLocal,
				NameStart: codeBase + p.NameStart,
				NameEnd:   codeBase + p.NameEnd,
				DeclStart: codeBase + p.StartOffset,
				DeclEnd:   codeBase + p.EndOffset,
			}
			sig := signatureForProc(obj, p, nil, o.PublicProcs)
			sym.Type = sig.ReturnType
			o.ProcSignatures[sym.Lower] = sig
			o.Procs[sym.Lower] = sym
		}
	}
	for i := range obj.DataItems {
		di := obj.DataItems[i]
		if di.Name == "" {
			continue
		}
		diCopy := di
		typ := Type{BaseType: "Record", SubtypeID: di.TableID}
		if di.TableID > 0 {
			typ.Schema = LookupTableSchema(obj, nil, di.TableID)
		}
		sym := &Symbol{
			Name:      di.Name,
			Lower:     strings.ToLower(di.Name),
			Kind:      SymDataItem,
			Type:      typ,
			DataItem:  &diCopy,
			NameStart: -1,
			NameEnd:   -1,
			DeclStart: -1,
			DeclEnd:   -1,
		}
		o.DataItems[sym.Lower] = sym
	}
	if o.ObjectSchema != nil {
		for lower, canonical := range o.ObjectSchema.Fields {
			f := o.ObjectSchema.Field(lower)
			typ := Type{BaseType: canonicalBaseType(fieldBaseType(f)), Field: f, FieldName: canonical, Schema: o.ObjectSchema}
			if f != nil {
				typ.Length = f.Length
				typ.Field = f
			}
			if strings.EqualFold(typ.BaseType, "Option") {
				if vals, ok := o.FieldOptions[lower]; ok {
					typ.OptionValues = vals
				}
			}
			_ = lower
			sym := &Symbol{
				Name:      canonical,
				Lower:     strings.ToLower(canonical),
				Kind:      SymField,
				Type:      typ,
				NameStart: -1,
				NameEnd:   -1,
				DeclStart: -1,
				DeclEnd:   -1,
			}
			o.OwnFields[sym.Lower] = sym
		}
	}
	return o
}

func fieldBaseType(f *objectfile.TableField) string {
	if f == nil {
		return ""
	}
	return f.BaseType
}

// signatureForProc derives a procedure signature from the declaration. E8.1
// public signatures (when available) are authoritative for public procedures.
func signatureForProc(obj *objectfile.ObjectFile, p *cal.ProcDecl, ws *objectfile.WorkspaceIndex, publics map[string]objectfile.ProcSignature) *ProcSignature {
	if p == nil {
		return nil
	}
	sig := &ProcSignature{
		Name:    p.Name,
		IsLocal: p.IsLocal,
		IsEvent: p.IsEvent,
		Proc:    p,
	}
	if p.ReturnVar != nil {
		sig.ReturnType = TypeFromVarDecl(p.ReturnVar, obj, ws)
		sig.ReturnText = strings.TrimSpace(p.ReturnVar.TypeText)
	}
	// Use the cached E8.1 public signature (including unnamed return types)
	// when it has an entry for this procedure.
	if ps, ok := publics[strings.ToLower(p.Name)]; ok {
		if sig.ReturnText == "" && ps.ReturnType != "" {
			sig.ReturnText = ps.ReturnType
			sig.ReturnType = ParseTypeText(ps.ReturnType, obj, ws)
		}
	}
	if sig.ReturnType.BaseType == "" && sig.ReturnText == "" {
		if rt := unnamedReturnType(obj, p); rt != "" {
			sig.ReturnText = rt
			sig.ReturnType = ParseTypeText(rt, obj, ws)
		}
	}
	for _, vd := range p.Params {
		if vd == nil {
			continue
		}
		sig.Params = append(sig.Params, ParamSignature{
			Name: vd.Name, Type: TypeFromVarDecl(vd, obj, ws), TypeText: vd.TypeText, IsVar: vd.IsVarParam,
		})
	}
	return sig
}

func unnamedReturnType(obj *objectfile.ObjectFile, p *cal.ProcDecl) string {
	if p == nil || p.ReturnVar != nil || obj == nil || obj.Code == nil {
		return ""
	}
	if p.HeaderEnd <= p.HeaderStart {
		return ""
	}
	raw := obj.Code.Raw
	start, end := p.HeaderStart, p.HeaderEnd
	if start < 0 {
		start = 0
	}
	if end > len(raw) {
		end = len(raw)
	}
	if start >= end {
		return ""
	}
	header := raw[start:end]
	toks := TokenizeCode(header)
	depth := 0
	colonEnd := -1
	for _, t := range toks {
		switch t.Kind {
		case cal.TokLParen, cal.TokLBracket:
			depth++
		case cal.TokRParen, cal.TokRBracket:
			if depth > 0 {
				depth--
			}
		case cal.TokColon:
			if depth == 0 && colonEnd < 0 {
				colonEnd = t.End
			}
		case cal.TokSemi:
			if depth == 0 && colonEnd >= 0 {
				return strings.TrimSpace(header[colonEnd:t.Start])
			}
		}
	}
	if colonEnd >= 0 && colonEnd <= len(header) {
		return strings.TrimSpace(header[colonEnd:])
	}
	return ""
}

// NewLocalScope builds a procedure/trigger local scope using the historical
// precedence: parameters, then Return Value, then local variables (a later
// local with the same name overwrites an earlier parameter/return symbol).
func NewLocalScope(params []*cal.VarDecl, retVar *cal.VarDecl, localVars *cal.VarSection, syms *ObjectSymbols) *Scope {
	var globals *Scope
	if syms != nil {
		globals = &Scope{Kind: ScopeGlobal, Vars: syms.Globals}
	}
	scope := &Scope{Kind: ScopeProcedure, Parent: globals, Vars: map[string]*Symbol{}}
	add := func(vd *cal.VarDecl, kind SymbolKind) {
		if vd == nil || vd.Name == "" {
			return
		}
		sym := &Symbol{
			Name: vd.Name, Lower: strings.ToLower(vd.Name), Kind: kind,
			Decl: vd, Type: TypeFromVarDecl(vd, nil, nil),
			NameStart: vd.NameStart, NameEnd: vd.NameEnd,
			DeclStart: vd.StartOffset, DeclEnd: vd.EndOffset,
			IsVarParam: vd.IsVarParam, IsTemporary: vd.IsTemporary, Scope: scope,
		}
		scope.Vars[sym.Lower] = sym
		scope.VarList = append(scope.VarList, sym)
	}
	for _, p := range params {
		add(p, SymParam)
	}
	if retVar != nil {
		add(retVar, SymReturnVar)
	}
	if localVars != nil {
		for _, v := range localVars.Decls {
			add(v, SymLocalVar)
		}
	}
	return scope
}

// LookupVarDecl implements the historical local-then-global variable lookup
// used by thin rule adapters.
func LookupVarDecl(lower string, local map[string]*cal.VarDecl, syms *ObjectSymbols) (*cal.VarDecl, bool) {
	if vd, ok := local[lower]; ok && vd != nil {
		return vd, true
	}
	if syms != nil {
		if sym := syms.LookupGlobal(lower); sym != nil && sym.Decl != nil {
			return sym.Decl, true
		}
	}
	return nil, false
}

// KnownName reports whether the lowercased identifier is a declared variable,
// object procedure, DataItem or own-table field (never a builtin reference).
func KnownName(lower string, local map[string]*cal.VarDecl, syms *ObjectSymbols) bool {
	if _, ok := local[lower]; ok {
		return true
	}
	if syms == nil {
		return false
	}
	if syms.LookupGlobal(lower) != nil || syms.LookupProc(lower) != nil ||
		syms.LookupDataItem(lower) != nil || syms.LookupOwnField(lower) != nil {
		return true
	}
	return false
}

// resolveTypeSchema resolves Schema for type t when it references an object.
func resolveTypeSchema(t Type, obj *objectfile.ObjectFile, ws *objectfile.WorkspaceIndex) Type {
	if t.Schema == nil && t.SubtypeID > 0 && schemaTypeKind(t.BaseType) {
		t.Schema = LookupObjectSchema(obj, ws, t.BaseType, t.SubtypeID)
	}
	return t
}
