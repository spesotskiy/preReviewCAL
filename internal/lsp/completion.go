package lsp

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/config"
	"prereviewcal/internal/objectfile"
	"prereviewcal/internal/semantic"
)

// Completion sort priorities (lower SortText sorts first).
const (
	compSortLocal    = "0"
	compSortField    = "1"
	compSortGlobal   = "2"
	compSortMember   = "3"
	compSortSystem   = "4"
	compSortBuiltin  = "5"
	compSortKeyword  = "6"
	compSortFieldMem = "0"
	compSortProcMem  = "1"
	compSortBuiltMem = "2"
)

var compFieldProperties = []string{
	"CaptionML", "Description", "FieldClass", "CalcFormula", "TableRelation",
	"OptionString", "OptionCaptionML", "OptionCaption", "AutoFormatType",
	"AutoFormatExpr", "DecimalPlaces", "MinValue", "MaxValue", "NotBlank",
	"Numeric", "CharAllowed", "ValuesAllowed", "InitValue", "Editable",
	"Enabled", "ValidateTableRelation", "TestTableRelation", "SQL Data Type",
	"DataClassification", "AltSearchField", "BlankNumbers", "BlankZero",
	"ClosingDates", "DateFormula", "ExtendedDatatype", "SignDisplacement",
	"SubType", "Compressed", "Owner", "OnValidate", "OnLookup",
}

var compControlProperties = []string{
	"Name", "CaptionML", "ToolTipML", "SourceExpr", "Visible", "Enabled",
	"Editable", "Importance", "HideValue", "ExtendedDatatype", "Style",
	"StyleExpr", "QuickEntry", "MultiLine", "ApplicationArea", "TableRelation",
	"Lookup", "DrillDown", "AssistEdit", "BlankNumbers", "BlankZero",
	"DecimalPlaces", "AutoFormatType", "AutoFormatExpr", "ShowCaption",
	"IndentationColumnName", "IndentationControls", "FreezeColumnID", "RowSpan",
	"ColumnSpan", "SubPageLink", "SubPageView", "PagePartID", "PartType",
	"SystemPartID", "ProviderID", "UpdatePropagation", "AccessByPermission",
	"OnValidate", "OnLookup", "OnDrillDown", "OnAssistEdit", "OnControlAddIn",
}

var compRequiredGlobalBuiltins = []string{
	"MESSAGE", "ERROR", "CONFIRM", "STRSUBSTNO", "EVALUATE", "FORMAT", "CLEAR",
	"CLEARALL", "CALCDATE", "COPYSTR", "STRLEN", "STRPOS", "DELCHR", "DELSTR",
	"INSSTR", "CONVERTSTR", "LOWERCASE", "UPPERCASE", "ROUND", "ABS", "POWER",
	"RANDOM", "TESTFIELD", "VALIDATE", "SLEEP", "CREATE", "ISCLEAR",
	"DMY2DATE", "DATE2DMY", "DATE2DWY", "NORMALDATE", "CLOSINGDATE",
	"CREATEDATETIME", "DT2DATE", "DT2TIME", "ROUNDDATETIME", "CURRENTKEY",
	"RUNMODAL", "RUN",
}

var compSystemObjectLabels = []string{
	"CurrPage", "CurrReport", "CurrXMLport", "CODEUNIT", "DATABASE",
	"PAGE", "REPORT", "XMLPORT", "QUERY",
}

// registerCompletion wires the textDocument/completion handler.
func (s *Server) registerCompletion() {
	s.HandleRequest("textDocument/completion", s.handleCompletion)
}

func (s *Server) handleCompletion(ctx context.Context, params json.RawMessage) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var p CompletionParams
	if trimmed := strings.TrimSpace(string(params)); trimmed != "" && trimmed != "null" {
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, &ResponseError{Code: CodeInvalidParams, Message: "invalid completion params: " + err.Error()}
		}
	}
	if p.TextDocument.URI == "" {
		return nil, &ResponseError{Code: CodeInvalidParams, Message: "completion: missing textDocument.uri"}
	}
	doc, ok := s.semanticForURI(p.TextDocument.URI)
	if !ok || doc == nil {
		return compEmptyList(), nil
	}
	var cfg *config.Config
	if loaded, err := s.ResolveConfig(doc.Path); err == nil && loaded.Config != nil {
		cfg = loaded.Config
	}
	offset := doc.OffsetAt(p.Position)
	triggerChar := ""
	if p.Context != nil {
		triggerChar = p.Context.TriggerCharacter
	}
	return compCompleteWithContext(doc, offset, cfg, triggerChar), nil
}

func compEmptyList() CompletionList {
	return CompletionList{IsIncomplete: false, Items: []CompletionItem{}}
}

// compMergeTriggerSnippets upgrades matching bare trigger properties (such as
// OnValidate/OnLookup) to their E11.2 snippet templates without duplicating
// labels, and appends any additional trigger snippets (such as OnAction).
func compMergeTriggerSnippets(props, tpls []CompletionItem) []CompletionItem {
	byLabel := make(map[string]CompletionItem, len(tpls))
	used := make(map[string]bool, len(tpls))
	for _, t := range tpls {
		byLabel[strings.ToLower(t.Label)] = t
	}
	out := make([]CompletionItem, 0, len(props)+len(tpls))
	for _, p := range props {
		k := strings.ToLower(p.Label)
		if t, ok := byLabel[k]; ok {
			out = append(out, t)
			used[k] = true
			continue
		}
		out = append(out, p)
	}
	for _, t := range tpls {
		k := strings.ToLower(t.Label)
		if !used[k] {
			out = append(out, t)
		}
	}
	return out
}

func compComplete(doc *docSemantic, offset int) CompletionList {
	return compCompleteWithConfig(doc, offset, nil)
}

func compCompleteWithConfig(doc *docSemantic, offset int, cfg *config.Config) CompletionList {
	return compCompleteWithContext(doc, offset, cfg, "")
}

func compEffectiveConfig(cfg *config.Config, doc *docSemantic) *config.Config {
	base := cfg
	if base == nil {
		base = config.Default()
	}
	if doc != nil && doc.Path != "" {
		return base.ForFile(doc.Path)
	}
	return base
}

func compInProcedureParamList(doc *docSemantic, offset int) bool {
	if doc == nil || doc.Obj == nil || doc.Obj.Code == nil {
		return false
	}
	for _, tr := range doc.Obj.Triggers {
		if tr.StartOffset <= offset && offset < tr.EndOffset {
			return false
		}
	}
	sec, ok := compSectionAt(doc.Obj, offset)
	if !ok || sec.Name != "CODE" {
		return false
	}
	pos := paramDetectHeader(doc, offset, doc.Obj.Code.StartOffset, false)
	return pos.inHeader && pos.inParams
}

func compCompleteWithContext(doc *docSemantic, offset int, cfg *config.Config, triggerChar string) CompletionList {
	if doc == nil {
		return compEmptyList()
	}
	if offset < 0 {
		offset = 0
	}
	if offset > len(doc.Raw) {
		offset = len(doc.Raw)
	}
	// A semicolon trigger is only meaningful as a parameter separator inside a
	// procedure header; anywhere else it must never open completion.
	if triggerChar == ";" && !compInProcedureParamList(doc, offset) {
		return compEmptyList()
	}
	// An attribute bracket only opens completion in the top-level declaration
	// slot; array bounds, properties, strings and comments never trigger it.
	if triggerChar == "[" && !procTopLevelTriggerAllowed(doc, offset) {
		return compEmptyList()
	}
	formatOnType := cfg == nil || cfg.LSP.EffectiveFormatOnType()
	if doc.Obj == nil {
		items := csideTemplateCompletions(doc, offset, cfg)
		if items == nil {
			return compEmptyList()
		}
		return CompletionList{Items: items}
	}

	// Embedded triggers take precedence over the enclosing FIELDS/CONTROLS
	// property area: inside a trigger we complete C/AL code, not properties.
	for _, tr := range doc.Obj.Triggers {
		if tr.StartOffset <= offset && offset < tr.EndOffset {
			return compCompleteCode(doc, offset, tr.StartOffset, tr.EndOffset, true, formatOnType, cfg, triggerChar)
		}
	}

	sec, ok := compSectionAt(doc.Obj, offset)
	if !ok {
		return compEmptyList()
	}
	switch sec.Name {
	case "CODE":
		start := sec.BodyStart
		if doc.Obj.Code != nil {
			start = doc.Obj.Code.StartOffset
		}
		return compCompleteCode(doc, offset, start, sec.BodyEnd, false, formatOnType, cfg, triggerChar)
	case "FIELDS", "CONTROLS":
		if trigStart, inTrigger := compOpenTriggerStart(doc.Raw, sec, offset); inTrigger {
			return compCompleteCode(doc, offset, trigStart, sec.BodyEnd, true, formatOnType, cfg, triggerChar)
		}
		if compPropertyArea(doc, sec, offset) {
			items := compCompleteProperties(doc.Raw, offset, sec.Name)
			if tpls := csideTemplateCompletions(doc, offset, cfg); len(tpls) > 0 {
				items = compMergeTriggerSnippets(items, tpls)
			}
			return CompletionList{Items: items}
		}
		return compEmptyList()
	case "PROPERTIES", "DATASET":
		if tpls := csideTemplateCompletions(doc, offset, cfg); len(tpls) > 0 {
			return CompletionList{Items: tpls}
		}
		return compEmptyList()
	default:
		return compEmptyList()
	}
}

func compSectionAt(obj *objectfile.ObjectFile, offset int) (objectfile.Section, bool) {
	if obj == nil {
		return objectfile.Section{}, false
	}
	for _, sec := range obj.Sections {
		if sec.BodyStart <= offset && offset <= sec.BodyEnd {
			return sec, true
		}
	}
	return objectfile.Section{}, false
}

// compTokens lexes raw[start:end] and shifts token offsets to absolute raw
// positions.
func compTokens(raw string, start, end int) []cal.Token {
	if start < 0 {
		start = 0
	}
	if end > len(raw) {
		end = len(raw)
	}
	if end < start {
		return nil
	}
	toks := cal.Lex(raw[start:end])
	for i := range toks {
		toks[i].Start += start
		toks[i].End += start
	}
	return toks
}

func compSignificant(tokens []cal.Token) []cal.Token {
	out := make([]cal.Token, 0, len(tokens))
	for _, tok := range tokens {
		if tok.IsTrivia() || tok.Kind == cal.TokEOF {
			continue
		}
		out = append(out, tok)
	}
	return out
}

func compQuotedClosed(text string) bool {
	if len(text) < 2 {
		return false
	}
	quote := text[0]
	if quote != '\'' && quote != '"' {
		return false
	}
	for i := 1; i < len(text); i++ {
		if text[i] != quote {
			continue
		}
		if i+1 < len(text) && text[i+1] == quote {
			i++
			continue
		}
		return true
	}
	return false
}

func compBlockCommentClosed(text string) bool {
	depth := 0
	for i := 0; i < len(text); i++ {
		switch text[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return true
			}
		}
	}
	return false
}

func compQuotedIdentValue(text string) string {
	if text == "" {
		return ""
	}
	if text[0] != '"' {
		return text
	}
	if compQuotedClosed(text) && len(text) >= 2 {
		return strings.ReplaceAll(text[1:len(text)-1], `""`, `"`)
	}
	return strings.ReplaceAll(text[1:], `""`, `"`)
}

func compBlockedAtCursor(tokens []cal.Token, offset int) bool {
	if len(tokens) == 0 {
		return false
	}
	last := tokens[len(tokens)-1]
	if last.End != offset {
		return false
	}
	switch last.Kind {
	case cal.TokLineComment:
		return true
	case cal.TokBlockComment:
		return !compBlockCommentClosed(last.Text)
	case cal.TokString:
		return !compQuotedClosed(last.Text)
	}
	return false
}

func compCompleteCode(doc *docSemantic, offset, regionStart, regionEnd int, isTrigger, formatOnType bool, cfg *config.Config, triggerChar string) CompletionList {
	tokens := compTokens(doc.Raw, regionStart, offset)
	if compBlockedAtCursor(tokens, offset) {
		return compEmptyList()
	}

	effCfg := compEffectiveConfig(cfg, doc)
	headerPos := paramDetectHeader(doc, offset, regionStart, isTrigger)
	if headerPos.inHeader {
		if triggerChar == ";" && !headerPos.inParams {
			return compEmptyList()
		}
		if headerPos.inParams {
			return paramListCompletions(doc, offset, regionEnd, effCfg, headerPos)
		}
		if headerPos.returnArea {
			return paramReturnCompletions(doc, offset, headerPos)
		}
		return compEmptyList()
	}
	if triggerChar == ";" {
		return compEmptyList()
	}

	allSig := compSignificant(tokens)
	if !isTrigger {
		if zone, ok := procDetectTopLevel(doc, offset, regionEnd, allSig); ok {
			return procCompletions(doc, offset, regionStart, regionEnd, zone)
		}
	}
	if varPos := varDetectSection(allSig, offset, isTrigger); varPos.inVar {
		opts := varNameOpts{}
		if !varPos.isGlobal && effCfg.IsRuleEnabled(config.RuleLocalVarSuffix) {
			opts.suffix = effCfg.LocalVarSuffix()
		}
		return varSectionCompletions(doc, offset, regionStart, regionEnd, isTrigger, varPos, opts)
	}

	var prefixTok *cal.Token
	if len(tokens) > 0 {
		last := tokens[len(tokens)-1]
		if last.End == offset && (last.Kind == cal.TokIdent || last.Kind == cal.TokQuotedIdent) {
			t := last
			prefixTok = &t
		}
	}
	sig := allSig
	prefixText := ""
	if prefixTok != nil {
		if prefixTok.Kind == cal.TokQuotedIdent {
			prefixText = compQuotedIdentValue(prefixTok.Text)
		} else {
			prefixText = prefixTok.Text
		}
		if len(sig) > 0 && sig[len(sig)-1].Start == prefixTok.Start {
			sig = sig[:len(sig)-1]
		}
	}

	var scope *semantic.Scope
	if doc.Model != nil {
		scope = doc.Model.ScopeAt(offset)
	}

	if len(sig) > 0 {
		switch sig[len(sig)-1].Kind {
		case cal.TokDot:
			recvIdx := len(sig) - 2
			if recvIdx < 0 {
				return compEmptyList()
			}
			return CompletionList{Items: compMemberCompletions(doc, scope, sig, recvIdx, prefixText)}
		case cal.TokScope:
			recvIdx := len(sig) - 2
			if recvIdx < 0 {
				return compEmptyList()
			}
			return CompletionList{Items: compOptionCompletions(doc, offset, scope, sig, recvIdx, prefixText)}
		}
	}
	return CompletionList{Items: compUnqualifiedCompletions(doc, offset, scope, prefixText, formatOnType)}
}

func compFinish(items []CompletionItem, prefix string) []CompletionItem {
	filtered := make([]CompletionItem, 0, len(items))
	for _, item := range items {
		if item.Label == "" {
			continue
		}
		if !compMatchPrefix(item.Label, prefix) {
			continue
		}
		if item.InsertText == "" {
			item.InsertText = item.Label
		}
		filtered = append(filtered, item)
	}
	sort.SliceStable(filtered, func(i, j int) bool {
		a, b := filtered[i], filtered[j]
		if a.SortText != b.SortText {
			return a.SortText < b.SortText
		}
		if a.Label != b.Label {
			return a.Label < b.Label
		}
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		if a.Detail != b.Detail {
			return a.Detail < b.Detail
		}
		return a.InsertText < b.InsertText
	})
	out := make([]CompletionItem, 0, len(filtered))
	seen := make(map[string]bool, len(filtered))
	for _, item := range filtered {
		lower := strings.ToLower(item.Label)
		if seen[lower] {
			continue
		}
		seen[lower] = true
		out = append(out, item)
	}
	if len(out) == 0 {
		return []CompletionItem{}
	}
	return out
}

// compOmitExactKeywords drops keyword items whose label equals the typed prefix
// ignoring case. With formatOnType, accepting such a suggestion on Enter would
// replace the newline, so the keyword is not offered for a complete word.
func compOmitExactKeywords(items []CompletionItem, prefix string) []CompletionItem {
	if prefix == "" {
		return items
	}
	out := make([]CompletionItem, 0, len(items))
	for _, item := range items {
		if item.Kind == CompletionItemKindKeyword && strings.EqualFold(item.Label, prefix) {
			continue
		}
		out = append(out, item)
	}
	return out
}

func compMatchPrefix(label, prefix string) bool {
	if prefix == "" {
		return true
	}
	return strings.HasPrefix(strings.ToLower(label), strings.ToLower(prefix))
}

func compIdentInsert(name string) string {
	return cal.FormatIdent(name, false)
}

func compTypeDetail(t semantic.Type) string {
	if !t.Known() {
		return ""
	}
	base := t.BaseType
	if (strings.EqualFold(base, "Code") || strings.EqualFold(base, "Text")) && t.Length > 0 {
		return fmt.Sprintf("%s[%d]", base, t.Length)
	}
	if t.SubtypeID > 0 && compSchemaBaseType(base) {
		return fmt.Sprintf("%s %d", base, t.SubtypeID)
	}
	return base
}

func compSymbolTypeText(sym *semantic.Symbol) string {
	if sym == nil {
		return ""
	}
	if detail := compTypeDetail(sym.Type); detail != "" {
		return detail
	}
	if sym.Decl != nil {
		return strings.TrimSpace(sym.Decl.TypeText)
	}
	return ""
}

func compFieldDetail(f *objectfile.TableField) string {
	if f == nil {
		return ""
	}
	base := f.BaseType
	if base == "" {
		base = strings.TrimSpace(f.DataType)
	}
	detail := base
	if f.Length > 0 && (strings.EqualFold(base, "Code") || strings.EqualFold(base, "Text")) {
		detail = fmt.Sprintf("%s[%d]", base, f.Length)
	}
	if detail == "" {
		detail = strings.TrimSpace(f.DataType)
	}
	class := strings.TrimSpace(f.FieldClass)
	if class != "" && !strings.EqualFold(class, "Normal") {
		detail = strings.TrimSpace(detail + " " + class)
	}
	return detail
}

func compSchemaBaseType(base string) bool {
	switch strings.ToLower(strings.TrimSpace(base)) {
	case "record", "rec", "xrec", "codeunit", "page", "report", "xmlport", "port", "query", "form":
		return true
	}
	return false
}

func compObjectTypeForBase(base string) string {
	switch strings.ToLower(strings.TrimSpace(base)) {
	case "record", "rec", "xrec", "table":
		return "Table"
	case "codeunit":
		return "Codeunit"
	case "page":
		return "Page"
	case "report":
		return "Report"
	case "xmlport", "port":
		return "XMLport"
	case "query":
		return "Query"
	case "form":
		return "Form"
	}
	return strings.TrimSpace(base)
}

func compLookupObjectSchema(doc *docSemantic, base string, id int) *objectfile.TableSchema {
	if doc == nil || id <= 0 || strings.TrimSpace(base) == "" {
		return nil
	}
	lookupBase := base
	switch strings.ToLower(strings.TrimSpace(base)) {
	case "rec", "xrec":
		lookupBase = "Record"
	}
	if doc.Obj != nil {
		if schema := semantic.LookupObjectSchema(doc.Obj, doc.WSIdx, lookupBase, id); schema != nil {
			return schema
		}
	}
	if doc.WS != nil {
		if syms := doc.WS.Symbols(compObjectTypeForBase(lookupBase), id); syms != nil {
			return syms.Schema
		}
	}
	return nil
}

func compAddSchemaFields(items *[]CompletionItem, schema *objectfile.TableSchema, sortText string) {
	if schema == nil {
		return
	}
	for lower, canonical := range schema.Fields {
		f := schema.Field(lower)
		name := canonical
		if name == "" && f != nil {
			name = f.Name
		}
		if name == "" {
			continue
		}
		detail := compFieldDetail(f)
		*items = append(*items, CompletionItem{
			Label:      name,
			Kind:       CompletionItemKindField,
			Detail:     detail,
			SortText:   sortText,
			InsertText: compIdentInsert(name),
		})
	}
}

func compFormatObjectProcSig(sig objectfile.ProcSignature) string {
	params := make([]string, 0, len(sig.Params))
	for _, p := range sig.Params {
		var b strings.Builder
		if p.IsVar {
			b.WriteString("VAR ")
		}
		b.WriteString(p.Name)
		typeText := strings.TrimSpace(p.TypeText)
		if typeText == "" {
			typeText = strings.TrimSpace(p.BaseType)
		}
		if typeText != "" {
			b.WriteString(": ")
			b.WriteString(typeText)
		}
		params = append(params, b.String())
	}
	name := strings.TrimSpace(sig.Name)
	out := name + "(" + strings.Join(params, "; ") + ")"
	if ret := strings.TrimSpace(sig.ReturnType); ret != "" {
		out += ": " + ret
	}
	return out
}

func compFormatSemanticProcSig(sig *semantic.ProcSignature, fallbackName string) string {
	name := fallbackName
	if sig != nil && sig.Name != "" {
		name = sig.Name
	}
	if sig == nil {
		return name + "()"
	}
	params := make([]string, 0, len(sig.Params))
	for _, p := range sig.Params {
		var b strings.Builder
		if p.IsVar {
			b.WriteString("VAR ")
		}
		b.WriteString(p.Name)
		typeText := strings.TrimSpace(p.TypeText)
		if typeText == "" {
			typeText = compTypeDetail(p.Type)
		}
		if typeText != "" {
			b.WriteString(": ")
			b.WriteString(typeText)
		}
		params = append(params, b.String())
	}
	out := name + "(" + strings.Join(params, "; ") + ")"
	ret := strings.TrimSpace(sig.ReturnText)
	if ret == "" {
		ret = compTypeDetail(sig.ReturnType)
	}
	if ret != "" {
		out += ": " + ret
	}
	return out
}

func compAddSchemaProcs(items *[]CompletionItem, schema *objectfile.TableSchema, kind int, sortText string) {
	if schema == nil {
		return
	}
	for lower, canonical := range schema.Procs {
		name := canonical
		sig, ok := schema.ProcSignatures[lower]
		if name == "" && ok {
			name = sig.Name
		}
		if name == "" {
			continue
		}
		sig.Name = name
		*items = append(*items, CompletionItem{
			Label:      name,
			Kind:       kind,
			Detail:     compFormatObjectProcSig(sig),
			SortText:   sortText,
			InsertText: compIdentInsert(name),
		})
	}
}

func compAddBuiltinMethods(items *[]CompletionItem, baseKey string, sortText string) {
	set, ok := cal.BuiltinMethodsByType[strings.ToLower(strings.TrimSpace(baseKey))]
	if !ok {
		return
	}
	detail := compDisplayBaseType(baseKey)
	for method := range set.Methods {
		*items = append(*items, CompletionItem{
			Label:      method,
			Kind:       CompletionItemKindMethod,
			Detail:     detail,
			SortText:   sortText,
			InsertText: method,
		})
	}
}

func compDisplayBaseType(base string) string {
	switch strings.ToLower(strings.TrimSpace(base)) {
	case "record", "rec", "xrec":
		return "Record"
	case "codeunit":
		return "Codeunit"
	case "page", "currpage":
		if strings.EqualFold(strings.TrimSpace(base), "CurrPage") {
			return "CurrPage"
		}
		return "Page"
	case "form":
		return "Form"
	case "report":
		return "Report"
	case "currreport":
		return "CurrReport"
	case "xmlport", "port":
		if strings.EqualFold(strings.TrimSpace(base), "CurrXMLport") {
			return "CurrXMLport"
		}
		if strings.EqualFold(strings.TrimSpace(base), "Port") {
			return "Port"
		}
		return "XMLport"
	case "currxmlport":
		return "CurrXMLport"
	case "query":
		return "Query"
	case "dialog":
		return "Dialog"
	case "file":
		return "File"
	case "instream":
		return "InStream"
	case "outstream":
		return "OutStream"
	case "bigtext":
		return "BigText"
	case "textbuffer":
		return "TextBuffer"
	case "recordref":
		return "RecordRef"
	case "fieldref":
		return "FieldRef"
	case "keyref":
		return "KeyRef"
	case "testpage":
		return "TestPage"
	case "testform":
		return "TestForm"
	case "testrequestpage":
		return "TestRequestPage"
	}
	return strings.TrimSpace(base)
}

func compMemberCompletions(doc *docSemantic, scope *semantic.Scope, toks []cal.Token, recvIdx int, prefix string) []CompletionItem {
	if doc == nil || doc.Model == nil || recvIdx < 0 || recvIdx >= len(toks) {
		return []CompletionItem{}
	}
	base, subtypeID, ok := semantic.DirectReceiverInfo(toks, recvIdx, scope, doc.Model.Symbols)
	var typ semantic.Type
	if ok {
		typ = semantic.Type{BaseType: base, SubtypeID: subtypeID}
		if subtypeID > 0 && compSchemaBaseType(base) {
			typ.Schema = compLookupObjectSchema(doc, base, subtypeID)
		}
	}
	if !typ.Known() || typ.Schema == nil {
		root := semantic.ChainRootIdx(toks, recvIdx)
		if root >= 0 && recvIdx < len(toks) {
			t := doc.Model.TypeOfExpression(scope, toks[root].Start, toks[recvIdx].End)
			if t.Known() {
				typ = t
				if typ.Schema == nil && typ.SubtypeID > 0 && compSchemaBaseType(typ.BaseType) {
					typ.Schema = compLookupObjectSchema(doc, typ.BaseType, typ.SubtypeID)
				}
			}
		}
	}
	if !typ.Known() {
		return []CompletionItem{}
	}

	lowerBase := strings.ToLower(strings.TrimSpace(typ.BaseType))
	items := make([]CompletionItem, 0, 32)
	isRecord := lowerBase == "record" || lowerBase == "rec" || lowerBase == "xrec"
	if isRecord {
		schema := typ.Schema
		if schema == nil && typ.SubtypeID > 0 {
			schema = compLookupObjectSchema(doc, "Record", typ.SubtypeID)
		}
		compAddSchemaFields(&items, schema, compSortFieldMem)
		compAddSchemaProcs(&items, schema, CompletionItemKindMethod, compSortProcMem)
		compAddBuiltinMethods(&items, "record", compSortBuiltMem)
		return compFinish(items, prefix)
	}

	if compSchemaBaseType(typ.BaseType) {
		schema := typ.Schema
		if schema == nil && typ.SubtypeID > 0 {
			schema = compLookupObjectSchema(doc, typ.BaseType, typ.SubtypeID)
		}
		compAddSchemaProcs(&items, schema, CompletionItemKindMethod, compSortFieldMem)
		compAddBuiltinMethods(&items, lowerBase, compSortProcMem)
		return compFinish(items, prefix)
	}

	compAddBuiltinMethods(&items, lowerBase, compSortFieldMem)
	return compFinish(items, prefix)
}

func compOptionCompletions(doc *docSemantic, offset int, scope *semantic.Scope, toks []cal.Token, recvIdx int, prefix string) []CompletionItem {
	if doc == nil || recvIdx < 0 || recvIdx >= len(toks) {
		return []CompletionItem{}
	}
	items := make([]CompletionItem, 0, 16)

	// First try to resolve the receiver expression as an Option field or
	// variable with known OptionString values.
	if doc.Model != nil {
		var typ semantic.Type
		root := semantic.ChainRootIdx(toks, recvIdx)
		if root < 0 {
			root = recvIdx
		}
		if root >= 0 && root < len(toks) {
			typ = doc.Model.TypeOfExpression(scope, toks[root].Start, toks[recvIdx].End)
		}
		if base, _, ok := semantic.DirectReceiverInfo(toks, recvIdx, scope, doc.Model.Symbols); ok && !typ.Known() {
			typ = semantic.Type{BaseType: base}
		}
		if strings.EqualFold(typ.BaseType, "Option") || (typ.Field != nil && strings.EqualFold(typ.Field.BaseType, "Option")) {
			values := typ.OptionValues
			if len(values) == 0 && typ.Schema != nil && typ.FieldName != "" {
				values = typ.Schema.FieldOptions[strings.ToLower(typ.FieldName)]
			}
			for idx, val := range values {
				val = strings.TrimSpace(val)
				if val == "" {
					continue
				}
				items = append(items, CompletionItem{
					Label:      val,
					Kind:       CompletionItemKindEnumMember,
					Detail:     fmt.Sprintf("Option (%d)", idx),
					SortText:   compSortFieldMem,
					InsertText: compIdentInsert(val),
				})
			}
			if len(items) > 0 {
				return compFinish(items, prefix)
			}
		}
	}

	// Object-name completion after DATABASE::, CODEUNIT::, PAGE::, REPORT::,
	// XMLPORT:: or QUERY::.
	if doc.WS != nil && toks[recvIdx].Kind == cal.TokIdent {
		objectType, ok := compObjectTypeForKeyword(toks[recvIdx].Text)
		if !ok {
			return []CompletionItem{}
		}
		for _, obj := range doc.WS.AllSymbols() {
			if obj == nil || !strings.EqualFold(obj.ObjectType, objectType) {
				continue
			}
			name := strings.TrimSpace(obj.ObjectName)
			if name == "" {
				continue
			}
			items = append(items, CompletionItem{
				Label:      name,
				Kind:       CompletionItemKindClass,
				Detail:     fmt.Sprintf("%s %d", obj.ObjectType, obj.ObjectID),
				SortText:   compSortFieldMem,
				InsertText: compIdentInsert(name),
			})
		}
	}
	_ = offset
	return compFinish(items, prefix)
}

func compObjectTypeForKeyword(word string) (string, bool) {
	switch strings.ToUpper(strings.TrimSpace(word)) {
	case "DATABASE":
		return "Table", true
	case "CODEUNIT":
		return "Codeunit", true
	case "PAGE":
		return "Page", true
	case "REPORT":
		return "Report", true
	case "XMLPORT":
		return "XMLport", true
	case "QUERY":
		return "Query", true
	}
	return "", false
}

func compUnqualifiedCompletions(doc *docSemantic, offset int, scope *semantic.Scope, prefix string, formatOnType bool) []CompletionItem {
	items := make([]CompletionItem, 0, 64)

	if doc.Model != nil {
		// Local parameters, return value and local variables (and active WITH
		// scopes are handled separately below).
		for cur := scope; cur != nil; cur = cur.Parent {
			if cur.Kind == semantic.ScopeGlobal || cur.Kind == semantic.ScopeWith {
				continue
			}
			for _, sym := range cur.VarList {
				if sym == nil || sym.Name == "" {
					continue
				}
				typeText := compSymbolTypeText(sym)
				var detail string
				switch sym.Kind {
				case semantic.SymParam:
					if sym.IsVarParam {
						detail = "VAR Parameter"
					} else {
						detail = "Parameter"
					}
				case semantic.SymReturnVar:
					detail = "Return"
				case semantic.SymLocalVar:
					detail = "Local"
				case semantic.SymGlobalVar:
					detail = "Global"
				default:
					detail = "Local"
				}
				if typeText != "" {
					detail = strings.TrimSpace(detail + " " + typeText)
				}
				items = append(items, CompletionItem{
					Label:      sym.Name,
					Kind:       CompletionItemKindVariable,
					Detail:     detail,
					SortText:   compSortLocal,
					InsertText: compIdentInsert(sym.Name),
				})
			}
		}

		// Active WITH target fields, innermost first.
		for cur := scope; cur != nil; cur = cur.Parent {
			if cur.Kind != semantic.ScopeWith || cur.With == nil {
				continue
			}
			schema := cur.With.Schema
			if schema == nil && cur.With.Target.Schema != nil {
				schema = cur.With.Target.Schema
			}
			compAddSchemaFields(&items, schema, compSortField)
		}

		// Own SourceTable fields.
		if doc.Model.Symbols != nil && doc.Model.Symbols.SourceTable > 0 {
			schema := compLookupObjectSchema(doc, "Record", doc.Model.Symbols.SourceTable)
			if schema == nil && doc.Model.Symbols.ObjectSchema != nil &&
				doc.Model.Symbols.ObjectSchema.TableID == doc.Model.Symbols.SourceTable {
				schema = doc.Model.Symbols.ObjectSchema
			}
			compAddSchemaFields(&items, schema, compSortField)
		}

		if doc.Model.Symbols != nil {
			// Global variables and TextConst.
			for _, sym := range doc.Model.Symbols.Globals {
				if sym == nil || sym.Name == "" {
					continue
				}
				isTextConst := (sym.Decl != nil && sym.Decl.IsTextConst) ||
					strings.EqualFold(sym.Type.BaseType, "TextConst")
				kind := CompletionItemKindVariable
				detail := "Global"
				if isTextConst {
					kind = CompletionItemKindConstant
					detail = "TextConst"
				} else if typeText := compSymbolTypeText(sym); typeText != "" {
					detail = "Global " + typeText
				}
				items = append(items, CompletionItem{
					Label:      sym.Name,
					Kind:       kind,
					Detail:     detail,
					SortText:   compSortGlobal,
					InsertText: compIdentInsert(sym.Name),
				})
			}

			// Object procedures.
			for lower, sym := range doc.Model.Symbols.Procs {
				if sym == nil || sym.Name == "" {
					continue
				}
				sig := doc.Model.Symbols.ProcSignatures[lower]
				items = append(items, CompletionItem{
					Label:      sym.Name,
					Kind:       CompletionItemKindFunction,
					Detail:     compFormatSemanticProcSig(sig, sym.Name),
					SortText:   compSortMember,
					InsertText: compIdentInsert(sym.Name),
				})
			}

			// DataItems (Report / XMLport).
			for _, sym := range doc.Model.Symbols.DataItems {
				if sym == nil || sym.Name == "" {
					continue
				}
				detail := "DataItem"
				if typ := compTypeDetail(sym.Type); typ != "" {
					detail += " " + typ
				}
				items = append(items, CompletionItem{
					Label:      sym.Name,
					Kind:       CompletionItemKindVariable,
					Detail:     detail,
					SortText:   compSortMember,
					InsertText: compIdentInsert(sym.Name),
				})
			}

			// Implicit Rec / xRec.
			if doc.Model.Symbols.HasOwnRec {
				recDetail := "Record"
				if doc.Model.Symbols.SourceTable > 0 {
					recDetail = fmt.Sprintf("Record %d", doc.Model.Symbols.SourceTable)
				}
				for _, name := range []string{"Rec", "xRec"} {
					items = append(items, CompletionItem{
						Label:      name,
						Kind:       CompletionItemKindVariable,
						Detail:     recDetail,
						SortText:   compSortSystem,
						InsertText: name,
					})
				}
			}
		}
	}

	// System objects are always available in code.
	for _, name := range compSystemObjectLabels {
		items = append(items, CompletionItem{
			Label:      name,
			Kind:       CompletionItemKindVariable,
			Detail:     "System object",
			SortText:   compSortSystem,
			InsertText: name,
		})
	}

	// Built-in global functions.
	builtinNames := make(map[string]bool, len(compRequiredGlobalBuiltins)+len(cal.ZeroArgGlobalBuiltins)+len(cal.GlobalBuiltins))
	for name := range cal.ZeroArgGlobalBuiltins {
		builtinNames[name] = true
	}
	for _, name := range compRequiredGlobalBuiltins {
		builtinNames[strings.ToUpper(name)] = true
	}
	for name := range cal.GlobalBuiltins {
		builtinNames[name] = true
	}
	for name := range builtinNames {
		items = append(items, CompletionItem{
			Label:      name,
			Kind:       CompletionItemKindFunction,
			Detail:     "Built-in function",
			SortText:   compSortBuiltin,
			InsertText: name,
		})
	}

	// Statement keywords.
	for keyword := range cal.StatementKeywords {
		items = append(items, CompletionItem{
			Label:      keyword,
			Kind:       CompletionItemKindKeyword,
			Detail:     "Statement keyword",
			SortText:   compSortKeyword,
			InsertText: keyword,
		})
	}

	_ = offset
	out := compFinish(items, prefix)
	if formatOnType {
		out = compOmitExactKeywords(out, prefix)
	}
	return out
}

type compPropFrame struct {
	isProperties bool
	semis        int
	lastSep      int
}

// compPropertyArea reports whether offset lies in the property area of a
// FIELDS or CONTROLS section: past the four header semicolons of an entry,
// inside a nested PROPERTIES block, or on a section-level property line after
// an entry. It returns false once a property name has been followed by '='
// on the current property segment.
func compPropertyArea(doc *docSemantic, sec objectfile.Section, offset int) bool {
	raw := doc.Raw
	if offset <= sec.BodyStart || offset > len(raw) || offset > sec.BodyEnd {
		return false
	}
	stack := make([]compPropFrame, 0, 4)
	bracketDepth := 0
	lastTopSep := sec.BodyStart
	sawEntry := false

	for i := sec.BodyStart; i < offset; i++ {
		ch := raw[i]
		if ch == '\r' || ch == '\n' {
			continue
		}
		if ch == '/' && i+1 < offset && raw[i+1] == '/' {
			i += 2
			for i < offset && raw[i] != '\n' && raw[i] != '\r' {
				i++
			}
			continue
		}
		if ch == '\'' {
			i++
			for i < offset {
				if raw[i] == '\'' {
					if i+1 < offset && raw[i+1] == '\'' {
						i += 2
						continue
					}
					break
				}
				if raw[i] == '\n' || raw[i] == '\r' {
					break
				}
				i++
			}
			continue
		}
		if ch == '[' {
			bracketDepth++
			continue
		}
		if ch == ']' {
			if bracketDepth > 0 {
				bracketDepth--
			}
			continue
		}
		if bracketDepth > 0 {
			continue
		}
		switch ch {
		case '{':
			isProps := compPropertiesWordAt(raw, i+1)
			stack = append(stack, compPropFrame{isProperties: isProps, lastSep: i + 1})
			if !isProps {
				sawEntry = true
			}
		case '}':
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
				if len(stack) > 0 {
					stack[len(stack)-1].lastSep = i + 1
				} else {
					lastTopSep = i + 1
				}
			} else {
				lastTopSep = i + 1
			}
		case ';':
			if len(stack) > 0 {
				stack[len(stack)-1].semis++
				stack[len(stack)-1].lastSep = i + 1
			} else {
				lastTopSep = i + 1
			}
		}
	}

	active := false
	segmentStart := sec.BodyStart
	if len(stack) > 0 {
		for k := len(stack) - 1; k >= 0; k-- {
			if stack[k].isProperties {
				active = true
				segmentStart = stack[k].lastSep
				break
			}
		}
		if !active {
			top := stack[len(stack)-1]
			if top.semis >= 4 {
				active = true
				segmentStart = top.lastSep
			}
		}
	} else if sawEntry {
		active = true
		segmentStart = lastTopSep
	}
	if !active {
		return false
	}
	if segmentStart < sec.BodyStart {
		segmentStart = sec.BodyStart
	}
	if segmentStart > offset {
		segmentStart = offset
	}
	if compSegmentHasAssign(raw, segmentStart, offset) {
		return false
	}
	return true
}

func compPropertiesWordAt(raw string, pos int) bool {
	const word = "PROPERTIES"
	for pos < len(raw) && (raw[pos] == ' ' || raw[pos] == '\t' || raw[pos] == '\r' || raw[pos] == '\n') {
		pos++
	}
	if pos+len(word) > len(raw) {
		return false
	}
	if !strings.EqualFold(raw[pos:pos+len(word)], word) {
		return false
	}
	if pos+len(word) == len(raw) {
		return true
	}
	r, _ := utf8.DecodeRuneInString(raw[pos+len(word):])
	return !cal.IsIdentPartRune(r)
}

func compSegmentHasAssign(raw string, start, end int) bool {
	if start < 0 {
		start = 0
	}
	if end > len(raw) {
		end = len(raw)
	}
	bracketDepth := 0
	inSingle := false
	for i := start; i < end; i++ {
		ch := raw[i]
		if inSingle {
			if ch == '\'' {
				if i+1 < end && raw[i+1] == '\'' {
					i++
					continue
				}
				inSingle = false
			}
			continue
		}
		if ch == '/' && i+1 < end && raw[i+1] == '/' {
			for i < end && raw[i] != '\n' && raw[i] != '\r' {
				i++
			}
			continue
		}
		switch ch {
		case '\'':
			inSingle = true
		case '[':
			bracketDepth++
		case ']':
			if bracketDepth > 0 {
				bracketDepth--
			}
		case '=':
			if bracketDepth == 0 {
				return true
			}
		}
	}
	return false
}

func compCompleteProperties(raw string, offset int, sectionName string) []CompletionItem {
	if compPropertyBlocked(raw, offset) {
		return []CompletionItem{}
	}
	prefix := compPlainPrefix(raw, offset)
	names := compFieldProperties
	detail := "Field property"
	if strings.EqualFold(sectionName, "CONTROLS") {
		names = compControlProperties
		detail = "Control property"
	}
	items := make([]CompletionItem, 0, len(names))
	for _, name := range names {
		items = append(items, CompletionItem{
			Label:      name,
			Kind:       CompletionItemKindProperty,
			Detail:     detail,
			SortText:   compSortFieldMem,
			InsertText: name,
		})
	}
	return compFinish(items, prefix)
}

func compPlainPrefix(raw string, offset int) string {
	if offset > len(raw) {
		offset = len(raw)
	}
	start := offset
	for start > 0 {
		r, size := utf8.DecodeLastRuneInString(raw[:start])
		if !cal.IsIdentPartRune(r) {
			break
		}
		start -= size
	}
	return raw[start:offset]
}

func compPropertyBlocked(raw string, offset int) bool {
	if offset > len(raw) {
		offset = len(raw)
	}
	lineStart := 0
	for i := offset - 1; i >= 0; i-- {
		if raw[i] == '\n' || raw[i] == '\r' {
			lineStart = i + 1
			break
		}
	}
	line := raw[lineStart:offset]
	inSingle := false
	for i := 0; i < len(line); i++ {
		ch := line[i]
		if inSingle {
			if ch == '\'' {
				if i+1 < len(line) && line[i+1] == '\'' {
					i++
					continue
				}
				inSingle = false
			}
			continue
		}
		switch ch {
		case '\'':
			inSingle = true
		case '/':
			if i+1 < len(line) && line[i+1] == '/' {
				return true
			}
		}
	}
	return inSingle
}

// compOpenTriggerStart detects an unclosed embedded trigger in FIELDS/CONTROLS
// or similar structured sections while the user is still typing its END.
func compOpenTriggerStart(raw string, sec objectfile.Section, offset int) (int, bool) {
	if sec.Name != "FIELDS" && sec.Name != "CONTROLS" && sec.Name != "REQUESTPAGE" && sec.Name != "PROPERTIES" {
		return 0, false
	}
	limit := offset
	if limit > sec.BodyEnd {
		limit = sec.BodyEnd
	}
	if limit > len(raw) {
		limit = len(raw)
	}
	candidates := make([]int, 0, 2)
	bracketDepth := 0
	for i := sec.BodyStart; i < limit; i++ {
		ch := raw[i]
		if ch == '\'' {
			i++
			for i < limit {
				if raw[i] == '\'' {
					if i+1 < limit && raw[i+1] == '\'' {
						i += 2
						continue
					}
					break
				}
				if raw[i] == '\n' || raw[i] == '\r' {
					break
				}
				i++
			}
			continue
		}
		if ch == '/' && i+1 < limit && raw[i+1] == '/' {
			i += 2
			for i < limit && raw[i] != '\n' && raw[i] != '\r' {
				i++
			}
			continue
		}
		if ch == '[' {
			bracketDepth++
			continue
		}
		if ch == ']' {
			if bracketDepth > 0 {
				bracketDepth--
			}
			continue
		}
		if bracketDepth > 0 {
			continue
		}
		if (ch == 'O' || ch == 'o') && (i == sec.BodyStart || !compIsIdentPartByte(raw[i-1])) {
			j := i + 1
			for j < limit && compIsIdentPartByte(raw[j]) {
				j++
			}
			name := raw[i:j]
			if len(name) < 3 || !strings.EqualFold(name[:2], "On") {
				continue
			}
			k := j
			for k < limit && (raw[k] == ' ' || raw[k] == '\t') {
				k++
			}
			if k >= limit || raw[k] != '=' {
				continue
			}
			k++
			for k < limit && (raw[k] == ' ' || raw[k] == '\t' || raw[k] == '\r' || raw[k] == '\n') {
				k++
			}
			ws := k
			for k < limit && compIsIdentPartByte(raw[k]) {
				k++
			}
			word := raw[ws:k]
			if strings.EqualFold(word, "VAR") || strings.EqualFold(word, "BEGIN") {
				candidates = append(candidates, ws)
				i = j - 1
			}
		}
	}
	for ci := len(candidates) - 1; ci >= 0; ci-- {
		trigStart := candidates[ci]
		frag := raw[trigStart:offset]
		td := cal.ParseTrigger(frag)
		if td == nil {
			continue
		}
		if td.BodyStart < 0 {
			// Trigger VAR section before BEGIN: still C/AL code.
			return trigStart, true
		}
		// ParseTrigger on the truncated fragment sets BodyEnd to len(frag)
		// when the outer BEGIN has not been closed yet.
		if td.BodyEnd >= len(frag) || td.BodyEnd < 0 {
			return trigStart, true
		}
		if trigStart+td.BodyStart <= offset && offset < trigStart+td.BodyEnd {
			return trigStart, true
		}
	}
	return 0, false
}

func compIsIdentPartByte(b byte) bool {
	if b >= utf8.RuneSelf {
		return true
	}
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') ||
		(b >= '0' && b <= '9') || b == '_'
}
