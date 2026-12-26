package lsp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/objectfile"
	"prereviewcal/internal/semantic"
)

type builtinSigSpec struct {
	name     string
	params   []string
	ret      string
	doc      string
	variadic bool // clamp ActiveParameter to the last parameter
}

var sigGlobalBuiltins = map[string]builtinSigSpec{
	"MESSAGE":         {name: "MESSAGE", params: []string{"String: Text", "[Value1, ...]: Any"}, doc: "Built-in function", variadic: true},
	"ERROR":           {name: "ERROR", params: []string{"String: Text", "[Value1, ...]: Any"}, doc: "Built-in function", variadic: true},
	"CONFIRM":         {name: "CONFIRM", params: []string{"String: Text", "[Default]: Boolean", "[Value1, ...]: Any"}, ret: "Boolean", doc: "Built-in function", variadic: true},
	"STRSUBSTNO":      {name: "STRSUBSTNO", params: []string{"String: Text", "[Value1, ...]: Any"}, ret: "Text", doc: "Built-in function", variadic: true},
	"EVALUATE":        {name: "EVALUATE", params: []string{"VAR Variable: Any", "String: Text", "[Number]: Integer"}, ret: "Boolean", doc: "Built-in function"},
	"FORMAT":          {name: "FORMAT", params: []string{"Value: Any", "[Length]: Integer", "[FormatStrOrNumber]: Any"}, ret: "Text", doc: "Built-in function"},
	"COPYSTR":         {name: "COPYSTR", params: []string{"String: Text", "Position: Integer", "[Length]: Integer"}, ret: "Text", doc: "Built-in function"},
	"STRPOS":          {name: "STRPOS", params: []string{"String: Text", "SubString: Text"}, ret: "Integer", doc: "Built-in function"},
	"DELCHR":          {name: "DELCHR", params: []string{"String: Text", "[Where]: Text", "[Which]: Text"}, ret: "Text", doc: "Built-in function"},
	"DELSTR":          {name: "DELSTR", params: []string{"String: Text", "Position: Integer", "[Length]: Integer"}, ret: "Text", doc: "Built-in function"},
	"INSSTR":          {name: "INSSTR", params: []string{"String: Text", "SubString: Text", "Position: Integer"}, ret: "Text", doc: "Built-in function"},
	"CONVERTSTR":      {name: "CONVERTSTR", params: []string{"String: Text", "FromCharacters: Text", "ToCharacters: Text"}, ret: "Text", doc: "Built-in function"},
	"PADSTR":          {name: "PADSTR", params: []string{"String: Text", "Length: Integer", "[FillCharacter]: Text"}, ret: "Text", doc: "Built-in function"},
	"STRLEN":          {name: "STRLEN", params: []string{"String: Text"}, ret: "Integer", doc: "Built-in function"},
	"LOWERCASE":       {name: "LOWERCASE", params: []string{"String: Text"}, ret: "Text", doc: "Built-in function"},
	"UPPERCASE":       {name: "UPPERCASE", params: []string{"String: Text"}, ret: "Text", doc: "Built-in function"},
	"INCSTR":          {name: "INCSTR", params: []string{"String: Text"}, ret: "Text", doc: "Built-in function"},
	"SELECTSTR":       {name: "SELECTSTR", params: []string{"Number: Integer", "CommaString: Text"}, ret: "Text", doc: "Built-in function"},
	"ROUND":           {name: "ROUND", params: []string{"Number: Decimal", "[Precision]: Decimal", "[Direction]: Text"}, ret: "Decimal", doc: "Built-in function"},
	"ABS":             {name: "ABS", params: []string{"Number: Decimal"}, ret: "Decimal", doc: "Built-in function"},
	"POWER":           {name: "POWER", params: []string{"Number: Decimal", "Power: Decimal"}, ret: "Decimal", doc: "Built-in function"},
	"RANDOM":          {name: "RANDOM", params: []string{"MaxNumber: Integer"}, ret: "Integer", doc: "Built-in function"},
	"CALCDATE":        {name: "CALCDATE", params: []string{"DateExpression: DateFormula", "[DateValue]: Date"}, ret: "Date", doc: "Built-in function"},
	"DMY2DATE":        {name: "DMY2DATE", params: []string{"Day: Integer", "[Month]: Integer", "[Year]: Integer"}, ret: "Date", doc: "Built-in function"},
	"DATE2DMY":        {name: "DATE2DMY", params: []string{"Date: Date", "What: Integer"}, ret: "Integer", doc: "Built-in function"},
	"DATE2DWY":        {name: "DATE2DWY", params: []string{"Date: Date", "What: Integer"}, ret: "Integer", doc: "Built-in function"},
	"NORMALDATE":      {name: "NORMALDATE", params: []string{"Date: Date"}, ret: "Date", doc: "Built-in function"},
	"CLOSINGDATE":     {name: "CLOSINGDATE", params: []string{"Date: Date"}, ret: "Date", doc: "Built-in function"},
	"CREATEDATETIME":  {name: "CREATEDATETIME", params: []string{"Date: Date", "Time: Time"}, ret: "DateTime", doc: "Built-in function"},
	"DT2DATE":         {name: "DT2DATE", params: []string{"DateTime: DateTime"}, ret: "Date", doc: "Built-in function"},
	"DT2TIME":         {name: "DT2TIME", params: []string{"DateTime: DateTime"}, ret: "Time", doc: "Built-in function"},
	"ROUNDDATETIME":   {name: "ROUNDDATETIME", params: []string{"DateTime: DateTime", "[Precision]: Integer", "[Direction]: Text"}, ret: "DateTime", doc: "Built-in function"},
	"CLEAR":           {name: "CLEAR", params: []string{"VAR Variable: Any"}, doc: "Built-in function"},
	"SLEEP":           {name: "SLEEP", params: []string{"Duration: Integer"}, doc: "Built-in function"},
	"ISCLEAR":         {name: "ISCLEAR", params: []string{"Object: Any"}, ret: "Boolean", doc: "Built-in function"},
	"CREATE":          {name: "CREATE", params: []string{"VAR Automation: Automation", "[NewServer]: Boolean", "[OnClient]: Boolean"}, ret: "Boolean", doc: "Built-in function"},
	"ARRAYLEN":        {name: "ARRAYLEN", params: []string{"Array: Array", "[Dimension]: Integer"}, ret: "Integer", doc: "Built-in function"},
	"COPYARRAY":       {name: "COPYARRAY", params: []string{"VAR NewArray: Array", "Array: Array", "Position: Integer", "[Length]: Integer"}, doc: "Built-in function"},
	"COMPRESSARRAY":   {name: "COMPRESSARRAY", params: []string{"VAR StringArray: Array"}, ret: "Integer", doc: "Built-in function"},
	"STRMENU":         {name: "STRMENU", params: []string{"OptionString: Text", "[DefaultNumber]: Integer", "[Instruction]: Text"}, ret: "Integer", doc: "Built-in function"},
}

var sigRecordBuiltins = map[string]builtinSigSpec{
	"SETRANGE":        {name: "SETRANGE", params: []string{"Field: Any", "[FromValue]: Any", "[ToValue]: Any"}, doc: "Record built-in method"},
	"SETFILTER":       {name: "SETFILTER", params: []string{"Field: Any", "String: Text", "[Value1, ...]: Any"}, doc: "Record built-in method", variadic: true},
	"VALIDATE":        {name: "VALIDATE", params: []string{"Field: Any", "[NewValue]: Any"}, doc: "Record built-in method"},
	"TESTFIELD":       {name: "TESTFIELD", params: []string{"Field: Any", "[Value]: Any"}, doc: "Record built-in method"},
	"CALCFIELDS":      {name: "CALCFIELDS", params: []string{"Field1: Any", "[Field2, ...]: Any"}, ret: "Boolean", doc: "Record built-in method", variadic: true},
	"CALCSUMS":        {name: "CALCSUMS", params: []string{"Field1: Any", "[Field2, ...]: Any"}, ret: "Boolean", doc: "Record built-in method", variadic: true},
	"SETCURRENTKEY":   {name: "SETCURRENTKEY", params: []string{"Field1: Any", "[Field2, ...]: Any"}, ret: "Boolean", doc: "Record built-in method", variadic: true},
	"COPYFILTER":      {name: "COPYFILTER", params: []string{"FromField: Any", "VAR ToField: Any"}, doc: "Record built-in method"},
	"COPYFILTERS":     {name: "COPYFILTERS", params: []string{"FromRecord: Record"}, doc: "Record built-in method"},
	"FIND":            {name: "FIND", params: []string{"[Which]: Text"}, ret: "Boolean", doc: "Record built-in method"},
	"FINDSET":         {name: "FINDSET", params: []string{"[ForUpdate]: Boolean", "[UpdateKey]: Boolean"}, ret: "Boolean", doc: "Record built-in method"},
	"FINDFIRST":       {name: "FINDFIRST", params: nil, ret: "Boolean", doc: "Record built-in method"},
	"FINDLAST":        {name: "FINDLAST", params: nil, ret: "Boolean", doc: "Record built-in method"},
	"NEXT":            {name: "NEXT", params: []string{"[Steps]: Integer"}, ret: "Integer", doc: "Record built-in method"},
	"INSERT":          {name: "INSERT", params: []string{"[RunTrigger]: Boolean"}, ret: "Boolean", doc: "Record built-in method"},
	"MODIFY":          {name: "MODIFY", params: []string{"[RunTrigger]: Boolean"}, ret: "Boolean", doc: "Record built-in method"},
	"MODIFYALL":       {name: "MODIFYALL", params: []string{"Field: Any", "NewValue: Any", "[RunTrigger]: Boolean"}, doc: "Record built-in method"},
	"DELETE":          {name: "DELETE", params: []string{"[RunTrigger]: Boolean"}, ret: "Boolean", doc: "Record built-in method"},
	"DELETEALL":       {name: "DELETEALL", params: []string{"[RunTrigger]: Boolean"}, doc: "Record built-in method"},
	"TRANSFERFIELDS":  {name: "TRANSFERFIELDS", params: []string{"FromRecord: Record", "[InitPrimaryKeyFields]: Boolean"}, doc: "Record built-in method"},
	"CHANGECOMPANY":   {name: "CHANGECOMPANY", params: []string{"[CompanyName]: Text"}, ret: "Boolean", doc: "Record built-in method"},
	"SETVIEW":         {name: "SETVIEW", params: []string{"String: Text"}, doc: "Record built-in method"},
	"FILTERGROUP":     {name: "FILTERGROUP", params: []string{"[NewGroup]: Integer"}, ret: "Integer", doc: "Record built-in method"},
	"FIELDERROR":      {name: "FIELDERROR", params: []string{"Field: Any", "[Text]: Text"}, doc: "Record built-in method"},
	"FIELDCAPTION":    {name: "FIELDCAPTION", params: []string{"Field: Any"}, ret: "Text", doc: "Record built-in method"},
	"FIELDNAME":       {name: "FIELDNAME", params: []string{"Field: Any"}, ret: "Text", doc: "Record built-in method"},
	"GETFILTER":       {name: "GETFILTER", params: []string{"Field: Any"}, ret: "Text", doc: "Record built-in method"},
	"GETRANGEMIN":     {name: "GETRANGEMIN", params: []string{"Field: Any"}, ret: "Any", doc: "Record built-in method"},
	"GETRANGEMAX":     {name: "GETRANGEMAX", params: []string{"Field: Any"}, ret: "Any", doc: "Record built-in method"},
	"MARK":            {name: "MARK", params: []string{"[SetMark]: Boolean"}, ret: "Boolean", doc: "Record built-in method"},
	"MARKEDONLY":      {name: "MARKEDONLY", params: []string{"[SetMarkedOnly]: Boolean"}, ret: "Boolean", doc: "Record built-in method"},
	"LOCKTABLE":       {name: "LOCKTABLE", params: []string{"[Wait]: Boolean", "[VersionCheck]: Boolean"}, doc: "Record built-in method"},
	"ASCENDING":       {name: "ASCENDING", params: []string{"[SetAscending]: Boolean"}, ret: "Boolean", doc: "Record built-in method"},
	"COPY":            {name: "COPY", params: []string{"FromRecord: Record", "[ShareTable]: Boolean"}, doc: "Record built-in method"},
	"SETPOSITION":     {name: "SETPOSITION", params: []string{"String: Text"}, doc: "Record built-in method"},
	"SETAUTOCALCFIELDS": {name: "SETAUTOCALCFIELDS", params: []string{"[Field1, ...]: Any"}, ret: "Boolean", doc: "Record built-in method", variadic: true},
}

var sigSystemQualifierBuiltins = map[string]builtinSigSpec{
	"CODEUNIT|RUN":     {name: "CODEUNIT.RUN", params: []string{"Number: Integer", "[VAR Record]: Record"}, ret: "Boolean", doc: "System method"},
	"PAGE|RUN":         {name: "PAGE.RUN", params: []string{"Number: Integer", "[Record]: Record", "[Field]: Any"}, doc: "System method"},
	"PAGE|RUNMODAL":    {name: "PAGE.RUNMODAL", params: []string{"Number: Integer", "[Record]: Record", "[Field]: Any"}, ret: "Action", doc: "System method"},
	"REPORT|RUN":       {name: "REPORT.RUN", params: []string{"Number: Integer", "[ReqWindow]: Boolean", "[SystemPrinter]: Boolean", "[Record]: Record"}, doc: "System method"},
	"REPORT|RUNMODAL":  {name: "REPORT.RUNMODAL", params: []string{"Number: Integer", "[ReqWindow]: Boolean", "[SystemPrinter]: Boolean", "[Record]: Record"}, doc: "System method"},
	"XMLPORT|RUN":      {name: "XMLPORT.RUN", params: []string{"Number: Integer", "[ReqWindow]: Boolean", "[Import]: Boolean", "[VAR Record]: Record"}, doc: "System method"},
	"XMLPORT|IMPORT":   {name: "XMLPORT.IMPORT", params: []string{"Number: Integer", "InStream: InStream", "[VAR Record]: Record"}, ret: "Boolean", doc: "System method"},
	"XMLPORT|EXPORT":   {name: "XMLPORT.EXPORT", params: []string{"Number: Integer", "OutStream: OutStream", "[Record]: Record"}, ret: "Boolean", doc: "System method"},
}

var sigObjectMethodBuiltins = map[string]builtinSigSpec{
	"CODEUNIT|RUN":         {name: "RUN", params: []string{"[VAR Record]: Record"}, ret: "Boolean", doc: "Codeunit built-in method"},
	"PAGE|SETTABLEVIEW":    {name: "SETTABLEVIEW", params: []string{"VAR Record: Record"}, doc: "Page built-in method"},
	"PAGE|SETRECORD":       {name: "SETRECORD", params: []string{"VAR Record: Record"}, doc: "Page built-in method"},
	"PAGE|GETRECORD":       {name: "GETRECORD", params: []string{"VAR Record: Record"}, doc: "Page built-in method"},
	"PAGE|LOOKUPMODE":      {name: "LOOKUPMODE", params: []string{"[SetLookupMode]: Boolean"}, ret: "Boolean", doc: "Page built-in method"},
	"PAGE|EDITABLE":        {name: "EDITABLE", params: []string{"[SetEditable]: Boolean"}, ret: "Boolean", doc: "Page built-in method"},
	"REPORT|SETTABLEVIEW":  {name: "SETTABLEVIEW", params: []string{"VAR Record: Record"}, doc: "Report built-in method"},
	"REPORT|USEREQUESTPAGE": {name: "USEREQUESTPAGE", params: []string{"[SetUseRequestPage]: Boolean"}, ret: "Boolean", doc: "Report built-in method"},
	"DIALOG|OPEN":          {name: "OPEN", params: []string{"String: Text", "[Variable1, ...]: Any"}, doc: "Dialog built-in method", variadic: true},
	"DIALOG|UPDATE":        {name: "UPDATE", params: []string{"[Number]: Integer", "[Value]: Any"}, doc: "Dialog built-in method"},
	"FILE|OPEN":            {name: "OPEN", params: []string{"Name: Text", "[TextEncoding]: TextEncoding"}, ret: "Boolean", doc: "File built-in method"},
	"FILE|CREATE":          {name: "CREATE", params: []string{"Name: Text", "[TextEncoding]: TextEncoding"}, ret: "Boolean", doc: "File built-in method"},
	"FILE|WRITE":           {name: "WRITE", params: []string{"Value: Any"}, doc: "File built-in method"},
	"FILE|READ":            {name: "READ", params: []string{"VAR Variable: Any"}, ret: "Integer", doc: "File built-in method"},
}

func (s *Server) handleSignatureHelp(ctx context.Context, params json.RawMessage) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var p TextDocumentPositionParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, &ResponseError{Code: CodeInvalidParams, Message: "invalid signatureHelp params: " + err.Error()}
	}
	doc, ok := s.semanticForURI(p.TextDocument.URI)
	if !ok || doc == nil || doc.Model == nil {
		return nil, nil
	}
	off := doc.OffsetAt(p.Position)
	unit := doc.Model.UnitAt(off)
	if unit == nil {
		return nil, nil
	}
	i, active, ok := activeCallArgument(unit.Significant, off)
	if !ok {
		return nil, nil
	}
	return signatureHelpAtCall(doc, unit, i, active), nil
}

func signatureHelpAtCall(doc *docSemantic, unit *semantic.Unit, calleeIdx, active int) *SignatureHelp {
	if doc == nil || doc.Model == nil || unit == nil || calleeIdx < 0 || calleeIdx >= len(unit.Significant) {
		return nil
	}
	calleeTok := unit.Significant[calleeIdx]
	ref := doc.Model.ReferenceAt(calleeTok.Start)

	// 1. Built-in Record.GET(...) keeps its dedicated primary-key signature.
	if key, ok := recordGetKey(ref); ok {
		if active >= len(key.fields) {
			return nil
		}
		return key.signature(active)
	}

	// 2. Resolved procedure symbol (own-object or external workspace object).
	if ref != nil && ref.Symbol != nil && ref.Symbol.Kind == semantic.SymProcedure {
		if sh := sigHelpForProcedureSymbol(doc, ref.Symbol, active); sh != nil {
			return sh
		}
	}

	// 3. Fallback procedure resolution when reference binding was incomplete
	// (e.g. while actively typing an unclosed call).
	if sh := sigHelpFallbackProcedure(doc, unit, calleeIdx, active); sh != nil {
		return sh
	}

	// 4. Built-in C/AL functions and Record / object / system methods.
	return sigHelpForBuiltin(doc, unit, calleeIdx, ref, active)
}

func sigHelpForProcedureSymbol(doc *docSemantic, sym *semantic.Symbol, active int) *SignatureHelp {
	if doc == nil || sym == nil || sym.Kind != semantic.SymProcedure {
		return nil
	}
	lower := strings.ToLower(sym.Name)

	// External object procedure (Table, Codeunit, Page, Report, XMLport, Query).
	if sym.IsExternal && sym.Owner != nil {
		ps, ok := sym.Owner.ProcSignatures[lower]
		if !ok {
			return nil
		}
		return sigHelpFromObjectProc(doc, ps, sym.Owner, active)
	}

	// Own-object procedure.
	if sym.Proc != nil {
		return sigHelpFromLocalProc(doc, sym.Proc, active)
	}
	if doc.Model != nil && doc.Model.Symbols != nil {
		if ps := doc.Model.Symbols.ProcSignatures[lower]; ps != nil && ps.Proc != nil {
			return sigHelpFromLocalProc(doc, ps.Proc, active)
		}
	}
	return nil
}

func sigHelpFallbackProcedure(doc *docSemantic, unit *semantic.Unit, calleeIdx, active int) *SignatureHelp {
	toks := unit.Significant
	callee := toks[calleeIdx]
	lower := strings.ToLower(callee.IdentName())
	if lower == "" {
		return nil
	}
	scope := doc.Model.ScopeAt(callee.Start)

	// Qualified call: receiver.Proc(...)
	if calleeIdx >= 2 && toks[calleeIdx-1].Kind == cal.TokDot {
		recvIdx := calleeIdx - 2
		schema := sigReceiverSchema(doc, scope, toks, recvIdx)
		if schema != nil {
			if ps, ok := schema.ProcSignatures[lower]; ok {
				return sigHelpFromObjectProc(doc, ps, schema, active)
			}
		}
		return nil
	}

	// Unqualified call: own-object procedure first, then WITH / implicit Rec schema.
	if doc.Model.Symbols != nil {
		if ps := doc.Model.Symbols.ProcSignatures[lower]; ps != nil && ps.Proc != nil {
			return sigHelpFromLocalProc(doc, ps.Proc, active)
		}
	}
	if w := doc.Model.WithAt(callee.Start); w != nil && w.Schema != nil {
		if ps, ok := w.Schema.ProcSignatures[lower]; ok {
			return sigHelpFromObjectProc(doc, ps, w.Schema, active)
		}
	}
	if doc.Model.Symbols != nil && doc.Model.Symbols.HasOwnRecord() {
		schema := doc.Model.Symbols.ObjectSchema
		if schema == nil && doc.Model.Symbols.SourceTable > 0 {
			schema = semantic.LookupTableSchema(doc.Model.Obj, doc.Model.WS, doc.Model.Symbols.SourceTable)
		}
		if schema != nil {
			if ps, ok := schema.ProcSignatures[lower]; ok {
				return sigHelpFromObjectProc(doc, ps, schema, active)
			}
		}
	}
	return nil
}

func sigReceiverSchema(doc *docSemantic, scope *semantic.Scope, toks []cal.Token, recvIdx int) *objectfile.TableSchema {
	if doc == nil || doc.Model == nil || recvIdx < 0 || recvIdx >= len(toks) {
		return nil
	}
	if base, subtypeID, ok := semantic.DirectReceiverInfo(toks, recvIdx, scope, doc.Model.Symbols); ok && subtypeID > 0 && compSchemaBaseType(base) {
		return compLookupObjectSchema(doc, base, subtypeID)
	}
	root := semantic.ChainRootIdx(toks, recvIdx)
	if root < 0 {
		root = recvIdx
	}
	typ := doc.Model.TypeOfExpression(scope, toks[root].Start, toks[recvIdx].End)
	if typ.Schema != nil {
		return typ.Schema
	}
	if typ.SubtypeID > 0 && compSchemaBaseType(typ.BaseType) {
		return compLookupObjectSchema(doc, typ.BaseType, typ.SubtypeID)
	}
	return nil
}

func sigHelpFromLocalProc(doc *docSemantic, proc *cal.ProcDecl, active int) *SignatureHelp {
	if proc == nil {
		return nil
	}
	params := make([]ParameterInformation, 0, len(proc.Params))
	labels := make([]string, 0, len(proc.Params))
	for _, vd := range proc.Params {
		if vd == nil {
			continue
		}
		var b strings.Builder
		if vd.IsVarParam {
			b.WriteString("VAR ")
		}
		b.WriteString(cal.FormatIdent(vd.Name, false))
		b.WriteString(": ")
		b.WriteString(hoverDeclTypeString(doc, vd))
		lbl := b.String()
		labels = append(labels, lbl)
		params = append(params, ParameterInformation{Label: lbl})
	}

	header := cal.FormatIdent(proc.Name, false) + "(" + strings.Join(labels, ", ") + ")"
	ret := ""
	if doc != nil && doc.Model != nil && doc.Model.Symbols != nil {
		if ps := doc.Model.Symbols.ProcSignatures[strings.ToLower(proc.Name)]; ps != nil && ps.ReturnText != "" {
			ret = hoverEnhanceTypeText(doc, ps.ReturnText)
		}
	}
	if ret == "" && proc.ReturnVar != nil {
		ret = hoverDeclTypeString(doc, proc.ReturnVar)
	}
	if ret != "" {
		header += ": " + ret
	}

	kind := "procedure"
	if proc.IsLocal {
		kind = "local procedure"
	} else if proc.IsEvent {
		kind = "event"
	}
	docStr := kind
	if doc != nil && doc.Obj != nil {
		if owner := hoverObjectDisplay(doc, doc.Obj.ObjectType, doc.Obj.ObjectID, doc.Obj.ObjectName); owner != "" {
			docStr = owner + " · " + kind
		}
	}

	return &SignatureHelp{
		Signatures: []SignatureInformation{{
			Label:         header,
			Documentation: docStr,
			Parameters:    params,
		}},
		ActiveParameter: active,
	}
}

func sigHelpFromObjectProc(doc *docSemantic, ps objectfile.ProcSignature, owner *objectfile.TableSchema, active int) *SignatureHelp {
	params := make([]ParameterInformation, 0, len(ps.Params))
	labels := make([]string, 0, len(ps.Params))
	for _, p := range ps.Params {
		var b strings.Builder
		if p.IsVar {
			b.WriteString("VAR ")
		}
		b.WriteString(cal.FormatIdent(p.Name, false))
		typ := hoverEnhanceTypeText(doc, p.TypeText)
		if typ == "" {
			typ = p.BaseType
		}
		if typ != "" {
			b.WriteString(": ")
			b.WriteString(typ)
		}
		lbl := b.String()
		labels = append(labels, lbl)
		params = append(params, ParameterInformation{Label: lbl})
	}

	header := cal.FormatIdent(ps.Name, false) + "(" + strings.Join(labels, ", ") + ")"
	if ret := hoverEnhanceTypeText(doc, ps.ReturnType); ret != "" {
		header += ": " + ret
	}

	docStr := "procedure"
	if owner != nil {
		if ownerDisp := hoverObjectDisplay(doc, hoverSchemaDisplayType(owner), owner.TableID, owner.TableName); ownerDisp != "" {
			docStr = ownerDisp + " · procedure"
		}
	}

	return &SignatureHelp{
		Signatures: []SignatureInformation{{
			Label:         header,
			Documentation: docStr,
			Parameters:    params,
		}},
		ActiveParameter: active,
	}
}

func sigHelpForBuiltin(doc *docSemantic, unit *semantic.Unit, calleeIdx int, ref *semantic.Reference, active int) *SignatureHelp {
	toks := unit.Significant
	callee := toks[calleeIdx]
	if callee.Kind != cal.TokIdent {
		return nil
	}
	upper := strings.ToUpper(callee.Text)

	// Qualified call: qualifier.Method(...)
	if calleeIdx >= 2 && toks[calleeIdx-1].Kind == cal.TokDot {
		recvTok := toks[calleeIdx-2]
		// System qualifier calls such as CODEUNIT.RUN(Number, [VAR Record]).
		if recvTok.Kind == cal.TokIdent {
			if spec, ok := sigSystemQualifierBuiltins[strings.ToUpper(recvTok.Text)+"|"+upper]; ok {
				return sigHelpFromBuiltinSpec(spec, active)
			}
		}

		// Determine receiver base type.
		baseType := ""
		if ref != nil && ref.Receiver != nil {
			baseType = ref.Receiver.BaseType
		}
		if baseType == "" {
			scope := doc.Model.ScopeAt(callee.Start)
			if base, _, ok := semantic.DirectReceiverInfo(toks, calleeIdx-2, scope, doc.Model.Symbols); ok {
				baseType = base
			} else {
				root := semantic.ChainRootIdx(toks, calleeIdx-2)
				if root < 0 {
					root = calleeIdx - 2
				}
				t := doc.Model.TypeOfExpression(scope, toks[root].Start, toks[calleeIdx-2].End)
				baseType = t.BaseType
			}
		}
		baseUpper := strings.ToUpper(strings.TrimSpace(baseType))
		if baseUpper == "RECORD" || baseUpper == "REC" || baseUpper == "XREC" {
			if spec, ok := sigRecordBuiltins[upper]; ok {
				return sigHelpFromBuiltinSpec(spec, active)
			}
		}
		if baseUpper != "" {
			if spec, ok := sigObjectMethodBuiltins[baseUpper+"|"+upper]; ok {
				return sigHelpFromBuiltinSpec(spec, active)
			}
		}
		return nil
	}

	// Unqualified call: Record built-in (when in WITH Record or Table/Page own Rec)
	// or global built-in function.
	if spec, ok := sigRecordBuiltins[upper]; ok {
		hasRec := (doc.Model.Symbols != nil && doc.Model.Symbols.HasOwnRecord())
		if !hasRec {
			if w := doc.Model.WithAt(callee.Start); w != nil && w.Target.IsRecord() {
				hasRec = true
			}
		}
		if hasRec {
			return sigHelpFromBuiltinSpec(spec, active)
		}
	}
	if spec, ok := sigGlobalBuiltins[upper]; ok {
		return sigHelpFromBuiltinSpec(spec, active)
	}
	return nil
}

func sigHelpFromBuiltinSpec(spec builtinSigSpec, active int) *SignatureHelp {
	params := make([]ParameterInformation, len(spec.params))
	for i, p := range spec.params {
		params[i] = ParameterInformation{Label: p}
	}
	label := fmt.Sprintf("%s(%s)", spec.name, strings.Join(spec.params, ", "))
	if spec.ret != "" {
		label += ": " + spec.ret
	}
	activeParam := active
	if spec.variadic && len(params) > 0 && activeParam >= len(params) {
		activeParam = len(params) - 1
	}
	return &SignatureHelp{
		Signatures: []SignatureInformation{{
			Label:         label,
			Documentation: spec.doc,
			Parameters:    params,
		}},
		ActiveParameter: activeParam,
	}
}
