package semantic

import (
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/objectfile"
)

// The *Ref functions below are verbatim copies of the pre-optimization symbol
// builder. They are the oracle for the optimized implementation: buildObjectSymbols
// and Bind must produce deeply equal results on every input.

func schemaTypeKindRef(base string) bool {
	switch strings.ToLower(base) {
	case "record", "codeunit", "page", "report", "query", "xmlport", "port", "table":
		return true
	}
	return false
}

func canonicalBaseTypeRef(base string) string {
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

func typeFromVarDeclRef(vd *cal.VarDecl, obj *objectfile.ObjectFile, ws *objectfile.WorkspaceIndex) Type {
	if vd == nil {
		return Type{}
	}
	base := strings.TrimSpace(vd.BaseType)
	if base == "" || strings.HasPrefix(strings.ToUpper(base), "ARRAY") {
		t := parseTypeTextRef(vd.TypeText, obj, ws)
		t.IsTemporary = vd.IsTemporary
		return t
	}
	t := Type{BaseType: canonicalBaseTypeRef(base), SubtypeID: vd.SubtypeID, IsTemporary: vd.IsTemporary}
	if strings.EqualFold(t.BaseType, "Code") || strings.EqualFold(t.BaseType, "Text") {
		if parsed, length := objectfile.ParseFieldDataType(vd.TypeText); strings.EqualFold(parsed, t.BaseType) {
			t.Length = length
		}
	}
	if schemaTypeKindRef(t.BaseType) && t.SubtypeID > 0 {
		t.Schema = LookupObjectSchema(obj, ws, t.BaseType, t.SubtypeID)
	}
	return t
}

func parseTypeTextRef(text string, obj *objectfile.ObjectFile, ws *objectfile.WorkspaceIndex) Type {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return Type{}
	}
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
			if schemaTypeKindRef(base) || strings.EqualFold(base, "Option") {
				break
			}
		}
	}
	if base == "" {
		return Type{}
	}
	t := Type{BaseType: canonicalBaseTypeRef(base), SubtypeID: subtype, IsTemporary: isTemp}
	if strings.EqualFold(t.BaseType, "Code") || strings.EqualFold(t.BaseType, "Text") {
		if parsed, length := objectfile.ParseFieldDataType(trimmed); strings.EqualFold(parsed, t.BaseType) {
			t.Length = length
			t.SubtypeID = 0
		} else if subtype > 0 {
			t.Length = subtype
			t.SubtypeID = 0
		}
	}
	if schemaTypeKindRef(t.BaseType) && t.SubtypeID > 0 {
		t.Schema = LookupObjectSchema(obj, ws, t.BaseType, t.SubtypeID)
	}
	return t
}

func signatureForProcRef(obj *objectfile.ObjectFile, p *cal.ProcDecl, ws *objectfile.WorkspaceIndex, publics map[string]objectfile.ProcSignature) *ProcSignature {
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
		sig.ReturnType = typeFromVarDeclRef(p.ReturnVar, obj, ws)
		sig.ReturnText = strings.TrimSpace(p.ReturnVar.TypeText)
	}
	if ps, ok := publics[strings.ToLower(p.Name)]; ok {
		if sig.ReturnText == "" && ps.ReturnType != "" {
			sig.ReturnText = ps.ReturnType
			sig.ReturnType = parseTypeTextRef(ps.ReturnType, obj, ws)
		}
	}
	if p.IsLocal && sig.ReturnType.BaseType == "" && sig.ReturnText == "" {
		if rt := obj.ProcedureReturnType(p); rt != "" {
			sig.ReturnText = rt
			sig.ReturnType = parseTypeTextRef(rt, obj, ws)
		}
	}
	for _, vd := range p.Params {
		if vd == nil {
			continue
		}
		sig.Params = append(sig.Params, ParamSignature{
			Name: vd.Name, Type: typeFromVarDeclRef(vd, obj, ws), TypeText: vd.TypeText, IsVar: vd.IsVarParam,
		})
	}
	return sig
}

func buildObjectSymbolsRef(obj *objectfile.ObjectFile, cs *cal.CodeSection, ws *objectfile.WorkspaceIndex, bound bool) *ObjectSymbols {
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
	o.FieldOptions = o.ObjectSchema.FieldOptions
	o.PublicProcs = o.ObjectSchema.ProcSignatures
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
					Type:        typeFromVarDeclRef(v, obj, ws),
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
				sig := signatureForProcRef(obj, p, ws, o.PublicProcs)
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
				sig := signatureForProcRef(obj, p, ws, o.PublicProcs)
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
			typ := Type{BaseType: canonicalBaseTypeRef(fieldBaseType(f)), Field: f, FieldName: canonical, Schema: o.ObjectSchema}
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
	return o
}

// bindSymbolsRef mirrors bindObject using the reference symbol builder.
func bindSymbolsRef(obj *objectfile.ObjectFile, ws *objectfile.WorkspaceIndex) *ObjectSymbols {
	var cs *cal.CodeSection
	if obj.Code != nil {
		cs = obj.CodeSection()
	}
	m := &Model{Obj: obj, WS: ws, Symbols: buildObjectSymbolsRef(obj, cs, ws, true)}
	m.enrichSymbols()
	m.fillOwnFieldPositions()
	m.fillDataItemPositions()
	return m.Symbols
}

func symbolsPerfCodeunit(procs int) string {
	var sb strings.Builder
	sb.WriteString("OBJECT Codeunit 50991 Perf Codeunit\r\n{\r\n  PROPERTIES\r\n  {\r\n  }\r\n  CODE\r\n  {\r\n")
	sb.WriteString("    VAR\r\n      UsedGlobal@1001 : Integer;\r\n      CustRec@1002 : Record 18;\r\n      Names@1003 : ARRAY [10] OF Code[30];\r\n      Temp@1004 : TEMPORARY Record 27;\r\n      Opt@1005 : Option ' ,Open,Closed';\r\n      Msg@1006 : TextConst 'ENU=Hello;RUS=Привет';\r\n      Money@1007 : Decimal;\r\n      Desc@1008 : Text[50];\r\n      Ref@1009 : Codeunit 80;\r\n\r\n")
	for proc := 1; proc <= procs; proc++ {
		switch proc % 5 {
		case 0:
			fmt.Fprintf(&sb, "    LOCAL PROCEDURE Local%d@%d(VAR Item%d@1000 : Record 27;Qty%d@1001 : Decimal) Result%d@1002 : Code[20];\r\n", proc, proc, proc, proc, proc)
		case 1:
			fmt.Fprintf(&sb, "    PROCEDURE Public%d@%d(ItemNo%d@1000 : Code[20];Amount%d@1001 : Decimal;Text%d@1002 : Text[100]) : Boolean;\r\n", proc, proc, proc, proc, proc)
		case 2:
			fmt.Fprintf(&sb, "    PROCEDURE Public%d@%d(Opt%d@1000 : Option ' ,A,B';Temp%d@1001 : TEMPORARY Record 18);\r\n", proc, proc, proc, proc)
		case 3:
			fmt.Fprintf(&sb, "    PROCEDURE Public%d@%d(Cu%d@1000 : Codeunit 80;Rec%d@1001 : Record 36;VAR Flag%d@1002 : Boolean) Result%d@1003 : Text;\r\n", proc, proc, proc, proc, proc, proc)
		default:
			fmt.Fprintf(&sb, "    [EventSubscriber(Table,18,OnAfterInsertEvent,\"\",Skip,false)]\r\n    LOCAL PROCEDURE OnEvent%d@%d(Rec%d@1000 : Record 18;xRec%d@1001 : Record 18;RunTrigger%d@1002 : Boolean);\r\n", proc, proc, proc, proc, proc)
		}
		sb.WriteString("    VAR\r\n")
		fmt.Fprintf(&sb, "      Local%d@1100 : Record 32;\r\n", proc)
		fmt.Fprintf(&sb, "      Dup%d@1101 : Integer;\r\n", proc%7)
		sb.WriteString("    BEGIN\r\n      EXIT(TRUE);\r\n    END;\r\n\r\n")
	}
	sb.WriteString("    BEGIN\r\n    END.\r\n  }\r\n}\r\n")
	return sb.String()
}

func symbolsPerfTable(fields int) string {
	var sb strings.Builder
	sb.WriteString("OBJECT Table 50992 Perf Table\r\n{\r\n  PROPERTIES\r\n  {\r\n  }\r\n  FIELDS\r\n  {\r\n")
	sb.WriteString("    { 1   ;   ;Entry No.           ;Integer        }\r\n")
	sb.WriteString("    { 2   ;   ;Item No.            ;Code20         }\r\n")
	sb.WriteString("    { 3   ;   ;Description         ;Text50         }\r\n")
	sb.WriteString("    { 4   ;   ;Status              ;Option        ;OptionString=Open,Released,Closed }\r\n")
	sb.WriteString("    { 5   ;   ;Customer            ;Code[20]       ;TableRelation=Customer }\r\n")
	sb.WriteString("    { 6   ;   ;Amount              ;Decimal        }\r\n")
	for field := 7; field <= fields; field++ {
		switch field % 4 {
		case 0:
			fmt.Fprintf(&sb, "    { %d   ;   ;Field %d            ;Option        ;OptionString=A,B,C }\r\n", field, field)
		case 1:
			fmt.Fprintf(&sb, "    { %d   ;   ;Field %d            ;Code[30]       }\r\n", field, field)
		case 2:
			fmt.Fprintf(&sb, "    { %d   ;   ;Field %d            ;Text[80]       }\r\n", field, field)
		default:
			fmt.Fprintf(&sb, "    { %d   ;   ;Field %d            ;Boolean        }\r\n", field, field)
		}
	}
	sb.WriteString("  }\r\n  KEYS\r\n  {\r\n    {    ;Entry No.                               ;Clustered=Yes }\r\n  }\r\n  CODE\r\n  {\r\n")
	sb.WriteString("    PROCEDURE Check@1(Value@1000 : Integer) : Code[20];\r\n    BEGIN\r\n    END;\r\n\r\n    BEGIN\r\n    END.\r\n  }\r\n}\r\n")
	return sb.String()
}

func symbolsPerfReport() string {
	return "OBJECT Report 50993 Perf Report\r\n{\r\n  PROPERTIES\r\n  {\r\n  }\r\n  DATASET\r\n  {\r\n" +
		"    { 1   ;    ;Customer          ;DataItem;                    ;DataItemTable=Table18 }\r\n" +
		"    { 2   ;1   ;Item              ;DataItem;                    ;DataItemTable=Table27 }\r\n" +
		"  }\r\n  CODE\r\n  {\r\n    VAR\r\n      Total@1000 : Decimal;\r\n\r\n    PROCEDURE Run@1();\r\n    BEGIN\r\n    END;\r\n\r\n    BEGIN\r\n    END.\r\n  }\r\n}\r\n"
}

func symbolsPerfObjects(t testing.TB) map[string]*objectfile.ObjectFile {
	t.Helper()
	sources := map[string]string{
		"codeunit-large": symbolsPerfCodeunit(40),
		"table-large":    symbolsPerfTable(60),
		"report":         symbolsPerfReport(),
	}
	out := map[string]*objectfile.ObjectFile{}
	for name, src := range sources {
		obj, err := objectfile.Parse([]byte(src))
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		out[name] = obj
	}
	return out
}

func TestBuildObjectSymbolsMatchesReference(t *testing.T) {
	ws := testWorkspace(t)
	for name, obj := range symbolsPerfObjects(t) {
		cs := obj.CodeSection()
		for _, bound := range []bool{false, true} {
			got := buildObjectSymbols(obj, cs, ws, bound)
			want := buildObjectSymbolsRef(obj, cs, ws, bound)
			if !reflect.DeepEqual(got, want) {
				t.Errorf("%s bound=%v: buildObjectSymbols differs from reference", name, bound)
			}
		}
		if got, want := BuildObjectSymbols(obj, cs), buildObjectSymbolsRef(obj, cs, nil, false); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: BuildObjectSymbols differs from reference", name)
		}
	}
	fixtures := symbolsPerfObjects(t)
	code := fixtures["codeunit-large"]
	syms := BuildObjectSymbols(code, code.CodeSection())
	if len(syms.Procs) == 0 || len(syms.Globals) == 0 || len(syms.ProcSignatures) == 0 {
		t.Fatalf("codeunit fixture lacks coverage: procs=%d globals=%d signatures=%d", len(syms.Procs), len(syms.Globals), len(syms.ProcSignatures))
	}
	table := BuildObjectSymbols(fixtures["table-large"], nil)
	if len(table.OwnFields) == 0 || len(table.FieldOptions) == 0 {
		t.Fatalf("table fixture lacks coverage: fields=%d options=%d", len(table.OwnFields), len(table.FieldOptions))
	}
	report := BuildObjectSymbols(fixtures["report"], nil)
	if len(report.DataItems) == 0 {
		t.Fatal("report fixture lacks DataItems")
	}
}

func TestBuildObjectSymbolsNilInputsMatchReference(t *testing.T) {
	if got, want := BuildObjectSymbols(nil, nil), buildObjectSymbolsRef(nil, nil, nil, false); !reflect.DeepEqual(got, want) {
		t.Errorf("nil object: got %+v want %+v", got, want)
	}
	obj, err := objectfile.Parse([]byte(symbolsPerfReport()))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := buildObjectSymbols(obj, nil, nil, true), buildObjectSymbolsRef(obj, nil, nil, true); !reflect.DeepEqual(got, want) {
		t.Errorf("nil code section: got %+v want %+v", got, want)
	}
}

func TestBindMatchesReferenceSymbols(t *testing.T) {
	ws := testWorkspace(t)
	for name, obj := range symbolsPerfObjects(t) {
		got := Bind(obj, ws).Symbols
		want := bindSymbolsRef(obj, ws)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: Bind symbols differ from reference", name)
		}
	}
}

func TestTypeAndSignatureParityEdgeCases(t *testing.T) {
	ws := testWorkspace(t)
	texts := []string{
		"", "   ", "Integer", "integer", "INTEGER", "Boolean", "Code", "code", "Code20", "Code 20", "Code[20]", "Code[ 20 ]",
		"Code[0]", "Code[]", "Text", "Text50", "text[100]", "Text[99999999999999999999]", "Codes", "Codeunit 80", "Record 18",
		"record 18", "RECORD 18", "ARRAY [10] OF Record 18", "ARRAY [6] OF Text[100]", "TEMPORARY Record 27", "Option", "Option ' ,A,B'", "OPTİON",
		"Recorд 18", "CODEUNİT 80", "KEY", "Decimal", "DateTime", "dateformula", "MediaSet", "Code\v[20]", "Text\t20", " Code20 ",
		"Dialog", "DotNet \"'Assembly'.Type\"", "XMLport 1", "ſtring", "Cſde20",
	}
	for _, text := range texts {
		if got, want := ParseTypeText(text, nil, ws), parseTypeTextRef(text, nil, ws); !reflect.DeepEqual(got, want) {
			t.Errorf("ParseTypeText(%q): got %+v want %+v", text, got, want)
		}
		for _, base := range []string{text, strings.TrimSpace(text)} {
			if got, want := canonicalBaseType(base), canonicalBaseTypeRef(base); got != want {
				t.Errorf("canonicalBaseType(%q): got %q want %q", base, got, want)
			}
		}
		vd := &cal.VarDecl{Name: "X", BaseType: text, TypeText: text}
		if got, want := TypeFromVarDecl(vd, nil, ws), typeFromVarDeclRef(vd, nil, ws); !reflect.DeepEqual(got, want) {
			t.Errorf("TypeFromVarDecl(base=%q): got %+v want %+v", text, got, want)
		}
		if got, want := schemaTypeKind(text), schemaTypeKindRef(text); got != want {
			t.Errorf("schemaTypeKind(%q): got %v want %v", text, got, want)
		}
	}
}

func BenchmarkBuildObjectSymbolsLarge(b *testing.B) {
	obj, err := objectfile.Parse([]byte(symbolsPerfCodeunit(400)))
	if err != nil {
		b.Fatal(err)
	}
	cs := obj.CodeSection()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = buildObjectSymbols(obj, cs, nil, false)
	}
}

func BenchmarkBuildObjectSymbolsLargeTable(b *testing.B) {
	obj, err := objectfile.Parse([]byte(symbolsPerfTable(200)))
	if err != nil {
		b.Fatal(err)
	}
	cs := obj.CodeSection()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = buildObjectSymbols(obj, cs, nil, false)
	}
}
