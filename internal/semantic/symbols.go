package semantic

import (
	"strconv"
	"strings"
	"unicode/utf8"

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

	Globals         map[string]*Symbol
	Procs           map[string]*Symbol // non-event procedures (local + public)
	DataItems       map[string]*Symbol
	OwnFields       map[string]*Symbol
	XMLportElements map[string]*Symbol
	ReportLabels    map[string]*Symbol
	PageControls    map[string]*Symbol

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

// LookupXMLportElement resolves a lowercased XMLport ELEMENTS variable name.
func (o *ObjectSymbols) LookupXMLportElement(lower string) *Symbol {
	if o == nil {
		return nil
	}
	return o.XMLportElements[lower]
}

// LookupReportLabel resolves a lowercased Report LABELS identifier.
func (o *ObjectSymbols) LookupReportLabel(lower string) *Symbol {
	if o == nil {
		return nil
	}
	return o.ReportLabels[lower]
}

// LookupPageControl resolves a lowercased Page CONTROLS Name property.
func (o *ObjectSymbols) LookupPageControl(lower string) *Symbol {
	if o == nil {
		return nil
	}
	return o.PageControls[lower]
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
	if ws != nil {
		if ts := ws.LookupObject(objectType, id); ts != nil {
			return ts
		}
	}
	if strings.EqualFold(objectType, "Table") {
		return objectfile.LookupVirtualTable(id)
	}
	return nil
}

func canonicalBaseType(base string) string {
	b := strings.TrimSpace(base)
	if b == "" {
		return ""
	}
	var keyBuf [16]byte
	var key string
	if low, ok := appendASCIILower(keyBuf[:0], b); ok {
		key = string(low)
	} else {
		key = strings.ToLower(b)
	}
	switch key {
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
	if parsed, _ := parseFieldDataType(b); parsed != "" && !strings.EqualFold(parsed, b) {
		return parsed
	}
	return b
}

// appendASCIILower appends the ASCII-lowercased s to dst. ok is false when s
// has non-ASCII bytes or does not fit in dst, in which case callers must fall
// back to strings.ToLower, which applies Unicode case mapping.
func appendASCIILower(dst []byte, s string) ([]byte, bool) {
	if len(s) > cap(dst) {
		return nil, false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= utf8.RuneSelf {
			return nil, false
		}
		if 'A' <= c && c <= 'Z' {
			c += 'a' - 'A'
		}
		dst = append(dst, c)
	}
	return dst, true
}

// parseFieldDataType returns the same result as objectfile.ParseFieldDataType.
// ASCII Code/Text forms (Code, Code20, Code[20]) and keyword scalars are
// resolved without regexp or allocation; every other input is delegated.
func parseFieldDataType(raw string) (string, int) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", 0
	}
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return objectfile.ParseFieldDataType(s)
		}
	}
	if len(s) >= 4 && (strings.EqualFold(s[:4], "code") || strings.EqualFold(s[:4], "text")) {
		base := "Text"
		if strings.EqualFold(s[:4], "code") {
			base = "Code"
		}
		rest := s[4:]
		if rest == "" {
			return base, 0
		}
		digits := rest
		if len(rest) >= 3 && rest[0] == '[' && rest[len(rest)-1] == ']' {
			digits = rest[1 : len(rest)-1]
		}
		if !isASCIIDigits(digits) {
			return objectfile.ParseFieldDataType(s)
		}
		length := 0
		if n, err := strconv.Atoi(digits); err == nil && n > 0 {
			length = n
		}
		return base, length
	}
	var keyBuf [16]byte
	low, ok := appendASCIILower(keyBuf[:0], s)
	if !ok {
		return s, 0
	}
	switch string(low) {
	case "integer":
		return "Integer", 0
	case "biginteger":
		return "BigInteger", 0
	case "decimal":
		return "Decimal", 0
	case "boolean":
		return "Boolean", 0
	case "option":
		return "Option", 0
	case "blob":
		return "BLOB", 0
	case "date":
		return "Date", 0
	case "time":
		return "Time", 0
	case "datetime":
		return "DateTime", 0
	case "dateformula":
		return "DateFormula", 0
	case "guid":
		return "GUID", 0
	case "recordid":
		return "RecordID", 0
	case "duration":
		return "Duration", 0
	case "tablefilter":
		return "TableFilter", 0
	case "media":
		return "Media", 0
	case "mediaset":
		return "MediaSet", 0
	}
	return s, 0
}

func isASCIIDigits(s string) bool {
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

func schemaTypeKind(base string) bool {
	var keyBuf [16]byte
	var key string
	if low, ok := appendASCIILower(keyBuf[:0], base); ok {
		key = string(low)
	} else {
		key = strings.ToLower(base)
	}
	switch key {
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
	base := strings.TrimSpace(vd.BaseType)
	if base == "" || (len(base) >= 5 && strings.EqualFold(base[:5], "ARRAY")) {
		t := ParseTypeText(vd.TypeText, obj, ws)
		t.IsTemporary = vd.IsTemporary
		return t
	}
	t := Type{BaseType: canonicalBaseType(base), SubtypeID: vd.SubtypeID, IsTemporary: vd.IsTemporary}
	if strings.EqualFold(t.BaseType, "Code") || strings.EqualFold(t.BaseType, "Text") {
		if parsed, length := parseFieldDataType(vd.TypeText); strings.EqualFold(parsed, t.BaseType) {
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
	if parsed, length := parseFieldDataType(trimmed); strings.EqualFold(parsed, "Code") || strings.EqualFold(parsed, "Text") {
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
		if parsed, length := parseFieldDataType(trimmed); strings.EqualFold(parsed, t.BaseType) {
			t.Length = length
			t.SubtypeID = 0
		} else if subtype > 0 {
			// For array element types such as "ARRAY [6] OF Text[100]", the
			// bracket length was captured into subtype rather than SubtypeID.
			t.Length = subtype
			t.SubtypeID = 0
		}
	}
	if schemaTypeKind(t.BaseType) && t.SubtypeID > 0 {
		t.Schema = LookupObjectSchema(obj, ws, t.BaseType, t.SubtypeID)
	}
	return t
}

// BuildObjectSymbols builds object-level symbols for obj/cs. The returned value
// is independent of later workspace reads and safe for concurrent reads.
func BuildObjectSymbols(obj *objectfile.ObjectFile, cs *cal.CodeSection) *ObjectSymbols {
	return buildObjectSymbols(obj, cs, nil, false)
}

// buildObjectSymbols builds the symbol table. When bound is true the result
// matches what Bind produces after enrichment: procedure signatures for every
// procedure (events and duplicates included, last one wins) and global/procedure
// types resolved through ws, each computed once.
func buildObjectSymbols(obj *objectfile.ObjectFile, cs *cal.CodeSection, ws *objectfile.WorkspaceIndex, bound bool) *ObjectSymbols {
	if obj == nil {
		return &ObjectSymbols{
			Globals:        make(map[string]*Symbol),
			Procs:          make(map[string]*Symbol),
			DataItems:      make(map[string]*Symbol),
			OwnFields:      make(map[string]*Symbol),
			FieldOptions:   make(map[string][]string),
			PublicProcs:    make(map[string]objectfile.ProcSignature),
			ProcSignatures: make(map[string]*ProcSignature),
		}
	}
	schema := objectfile.SchemaFromObject(obj)
	nGlobals, nProcs := 0, 0
	if cs != nil {
		if cs.GlobalVars != nil {
			nGlobals = len(cs.GlobalVars.Decls)
		}
		nProcs = len(cs.Procedures)
	}
	o := &ObjectSymbols{
		ObjectType:     obj.ObjectType,
		ObjectID:       obj.ObjectID,
		ObjectName:     obj.ObjectName,
		SourceTable:    obj.SourceTable,
		HasOwnRec:      obj.ObjectType == "Table" || obj.ObjectType == "Page" || obj.SourceTable > 0,
		ObjectSchema:   schema,
		Globals:        make(map[string]*Symbol, nGlobals),
		Procs:          make(map[string]*Symbol, nProcs),
		DataItems:      make(map[string]*Symbol, len(obj.DataItems)),
		OwnFields:      make(map[string]*Symbol, len(schema.Fields)),
		FieldOptions:   schema.FieldOptions,
		PublicProcs:    schema.ProcSignatures,
		ProcSignatures: make(map[string]*ProcSignature, nProcs),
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
					Type:        TypeFromVarDecl(v, obj, ws),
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
			o.Procs[sym.Lower] = sym
			if !bound {
				sig := signatureForProc(obj, p, ws, o.PublicProcs, sym.Lower)
				sym.Type = sig.ReturnType
				o.ProcSignatures[sym.Lower] = sig
			}
		}
		if bound {
			for _, p := range cs.Procedures {
				if p == nil {
					continue
				}
				lower := strings.ToLower(p.Name)
				sig := signatureForProc(obj, p, ws, o.PublicProcs, lower)
				o.ProcSignatures[lower] = sig
				if sym := o.Procs[lower]; sym != nil {
					sym.Type = sig.ReturnType
				}
			}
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
	for _, elem := range objectfile.ExtractXMLportElements(obj) {
		if elem.Name == "" {
			continue
		}
		if o.XMLportElements == nil {
			o.XMLportElements = make(map[string]*Symbol)
		}
		typ := Type{BaseType: "Text"}
		if strings.EqualFold(elem.SourceType, "Table") {
			typ = Type{BaseType: "Record", SubtypeID: elem.TableID}
			if elem.TableID > 0 {
				typ.Schema = LookupTableSchema(obj, ws, elem.TableID)
			}
		}
		lower := strings.ToLower(elem.Name)
		o.XMLportElements[lower] = &Symbol{
			Name:      elem.Name,
			Lower:     lower,
			Kind:      SymXMLportElement,
			Type:      typ,
			NameStart: -1,
			NameEnd:   -1,
			DeclStart: -1,
			DeclEnd:   -1,
		}
	}
	for _, lbl := range objectfile.ExtractReportLabels(obj) {
		if lbl == "" {
			continue
		}
		if o.ReportLabels == nil {
			o.ReportLabels = make(map[string]*Symbol)
		}
		lower := strings.ToLower(lbl)
		o.ReportLabels[lower] = &Symbol{
			Name:      lbl,
			Lower:     lower,
			Kind:      SymReportLabel,
			Type:      Type{BaseType: "Text"},
			NameStart: -1,
			NameEnd:   -1,
			DeclStart: -1,
			DeclEnd:   -1,
		}
	}
	for _, ctrl := range objectfile.ExtractPageControls(obj) {
		if ctrl.Name == "" {
			continue
		}
		if o.PageControls == nil {
			o.PageControls = make(map[string]*Symbol)
		}
		lower := strings.ToLower(ctrl.Name)
		o.PageControls[lower] = &Symbol{
			Name:      ctrl.Name,
			Lower:     lower,
			Kind:      SymPageControl,
			Type:      Type{BaseType: "PageControl", SubtypeID: ctrl.PagePartID},
			NameStart: -1,
			NameEnd:   -1,
			DeclStart: -1,
			DeclEnd:   -1,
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
func signatureForProc(obj *objectfile.ObjectFile, p *cal.ProcDecl, ws *objectfile.WorkspaceIndex, publics map[string]objectfile.ProcSignature, lower string) *ProcSignature {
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
	if ps, ok := publics[lower]; ok {
		if sig.ReturnText == "" && ps.ReturnType != "" {
			sig.ReturnText = ps.ReturnType
			sig.ReturnType = ParseTypeText(ps.ReturnType, obj, ws)
		}
	}
	if p.IsLocal && sig.ReturnType.BaseType == "" && sig.ReturnText == "" {
		if rt := obj.ProcedureReturnType(p); rt != "" {
			sig.ReturnText = rt
			sig.ReturnType = ParseTypeText(rt, obj, ws)
		}
	}
	for _, vd := range p.Params {
		if vd == nil {
			continue
		}
		if sig.Params == nil {
			sig.Params = make([]ParamSignature, 0, len(p.Params))
		}
		sig.Params = append(sig.Params, ParamSignature{
			Name: vd.Name, Type: TypeFromVarDecl(vd, obj, ws), TypeText: vd.TypeText, IsVar: vd.IsVarParam,
		})
	}
	return sig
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
