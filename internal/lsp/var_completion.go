package lsp

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"prereviewcal/internal/cal"
)

const (
	varSortPrimaryType   = "0"
	varSortSecondaryType = "1"
	varSortOtherType     = "2"
	varMaxIdentRunes     = 30
)

var varTriggerSuggestCmd = &LSPCommand{
	Title:   "Trigger Suggest",
	Command: "editor.action.triggerSuggest",
}

type varTypeSpec struct {
	label          string
	detail         string
	sortGroup      string
	filterText     string // optional override; defaults to label
	isObject       bool
	isTemporary    bool
	objectType     string // workspace object type: Table, Codeunit, Page, Report, XMLport, Query
	defaultVarName string // used in type-first snippet mode for non-object types
	afterColonText string // snippet/plain text after ':' (without trailing ';')
	isSnippet      bool
	noSemi         bool // true for prefixes like ARRAY [...] OF
}

var varTypeCatalog = []varTypeSpec{
	// Object types (chain into object list via editor.action.triggerSuggest).
	{label: "Record", detail: "Record <TableID>", sortGroup: varSortPrimaryType, isObject: true, objectType: "Table"},
	{label: "Codeunit", detail: "Codeunit <ID>", sortGroup: varSortPrimaryType, isObject: true, objectType: "Codeunit"},
	{label: "Page", detail: "Page <ID>", sortGroup: varSortPrimaryType, isObject: true, objectType: "Page"},
	{label: "Report", detail: "Report <ID>", sortGroup: varSortPrimaryType, isObject: true, objectType: "Report"},
	{label: "XMLport", detail: "XMLport <ID>", sortGroup: varSortPrimaryType, isObject: true, objectType: "XMLport"},
	{label: "Query", detail: "Query <ID>", sortGroup: varSortPrimaryType, isObject: true, objectType: "Query"},
	{label: "TEMPORARY Record", detail: "TEMPORARY Record <TableID>", sortGroup: varSortSecondaryType, filterText: "TEMPORARY", isObject: true, isTemporary: true, objectType: "Table"},

	// Common scalar and system types.
	{label: "RecordRef", detail: "RecordRef", sortGroup: varSortSecondaryType, defaultVarName: "RecRef", afterColonText: "RecordRef"},
	{label: "RecordID", detail: "RecordID", sortGroup: varSortSecondaryType, defaultVarName: "RecID", afterColonText: "RecordID"},
	{label: "FieldRef", detail: "FieldRef", sortGroup: varSortSecondaryType, defaultVarName: "FldRef", afterColonText: "FieldRef"},
	{label: "KeyRef", detail: "KeyRef", sortGroup: varSortSecondaryType, defaultVarName: "KeyRef", afterColonText: "KeyRef"},
	{label: "Integer", detail: "Integer", sortGroup: varSortPrimaryType, defaultVarName: "IntVal", afterColonText: "Integer"},
	{label: "Decimal", detail: "Decimal", sortGroup: varSortPrimaryType, defaultVarName: "DecVal", afterColonText: "Decimal"},
	{label: "Boolean", detail: "Boolean", sortGroup: varSortPrimaryType, defaultVarName: "Flag", afterColonText: "Boolean"},
	{label: "Code", detail: "Code[Length]", sortGroup: varSortPrimaryType, defaultVarName: "CodeVal", afterColonText: "Code[${2:20}]", isSnippet: true},
	{label: "Text", detail: "Text[Length]", sortGroup: varSortPrimaryType, defaultVarName: "TextVal", afterColonText: "Text[${2:250}]", isSnippet: true},
	{label: "TextConst", detail: "TextConst 'ENU=...'", sortGroup: varSortSecondaryType, defaultVarName: "Text001", afterColonText: "TextConst '${2:ENU=}'", isSnippet: true},
	{label: "Date", detail: "Date", sortGroup: varSortPrimaryType, defaultVarName: "DateVal", afterColonText: "Date"},
	{label: "Time", detail: "Time", sortGroup: varSortSecondaryType, defaultVarName: "TimeVal", afterColonText: "Time"},
	{label: "DateTime", detail: "DateTime", sortGroup: varSortSecondaryType, defaultVarName: "DateTimeVal", afterColonText: "DateTime"},
	{label: "Duration", detail: "Duration", sortGroup: varSortOtherType, defaultVarName: "DurVal", afterColonText: "Duration"},
	{label: "DateFormula", detail: "DateFormula", sortGroup: varSortOtherType, defaultVarName: "DateForm", afterColonText: "DateFormula"},
	{label: "BigInteger", detail: "BigInteger", sortGroup: varSortOtherType, defaultVarName: "BigIntVal", afterColonText: "BigInteger"},
	{label: "Guid", detail: "Guid", sortGroup: varSortOtherType, defaultVarName: "GuidVal", afterColonText: "Guid"},
	{label: "Char", detail: "Char", sortGroup: varSortOtherType, defaultVarName: "Ch", afterColonText: "Char"},
	{label: "Byte", detail: "Byte", sortGroup: varSortOtherType, defaultVarName: "ByteVal", afterColonText: "Byte"},
	{label: "Dialog", detail: "Dialog", sortGroup: varSortOtherType, defaultVarName: "Window", afterColonText: "Dialog"},
	{label: "File", detail: "File", sortGroup: varSortOtherType, defaultVarName: "TempFile", afterColonText: "File"},
	{label: "InStream", detail: "InStream", sortGroup: varSortOtherType, defaultVarName: "InStr", afterColonText: "InStream"},
	{label: "OutStream", detail: "OutStream", sortGroup: varSortOtherType, defaultVarName: "OutStr", afterColonText: "OutStream"},
	{label: "BigText", detail: "BigText", sortGroup: varSortOtherType, defaultVarName: "BigTxt", afterColonText: "BigText"},
	{label: "Variant", detail: "Variant", sortGroup: varSortOtherType, defaultVarName: "VarVal", afterColonText: "Variant"},
	{label: "TableFilter", detail: "TableFilter", sortGroup: varSortOtherType, defaultVarName: "TblFilter", afterColonText: "TableFilter"},
	{label: "FilterPageBuilder", detail: "FilterPageBuilder", sortGroup: varSortOtherType, defaultVarName: "FilterBuilder", afterColonText: "FilterPageBuilder"},
	{label: "Notification", detail: "Notification", sortGroup: varSortOtherType, defaultVarName: "Notif", afterColonText: "Notification"},
	{label: "SessionSettings", detail: "SessionSettings", sortGroup: varSortOtherType, defaultVarName: "SessSettings", afterColonText: "SessionSettings"},
	{label: "DotNet", detail: "DotNet", sortGroup: varSortOtherType, defaultVarName: "DotNetObj", afterColonText: "DotNet", noSemi: true},
	{label: "Automation", detail: "Automation", sortGroup: varSortOtherType, defaultVarName: "AutoObj", afterColonText: "Automation", noSemi: true},
	{label: "TestPage", detail: "TestPage", sortGroup: varSortOtherType, defaultVarName: "TestPg", afterColonText: "TestPage", noSemi: true},
	{label: "ARRAY", detail: "ARRAY [n] OF <Type>", sortGroup: varSortOtherType, defaultVarName: "Arr", afterColonText: "ARRAY [${2:10}] OF ", isSnippet: true, noSemi: true},
}

type varSectionPos struct {
	inVar     bool
	isGlobal  bool
	varStart  int // byte offset right after the VAR keyword
	procStart int // byte offset of enclosing PROCEDURE/EVENT, or -1
}

type varScopeInfo struct {
	occupied map[string]bool
	nextID   int
}

type varNameOpts struct {
	suffix string
	noSemi bool
}

type varObjectEntry struct {
	id   int
	name string
}

// varDetectSection reports whether offset lies inside a VAR declaration block
// (global VAR in CODE, local VAR of a procedure before BEGIN, or local VAR of
// an embedded trigger before BEGIN).
func varDetectSection(allSig []cal.Token, offset int, isTrigger bool) varSectionPos {
	parenDepth := 0
	bracketDepth := 0
	blockDepth := 0
	inVar := false
	seenProc := false
	hasColonInDecl := false
	varStart := -1
	procStart := -1

	for _, tok := range allSig {
		switch tok.Kind {
		case cal.TokLParen:
			parenDepth++
			continue
		case cal.TokRParen:
			if parenDepth > 0 {
				parenDepth--
			}
			continue
		case cal.TokLBracket:
			if parenDepth == 0 && bracketDepth == 0 && blockDepth == 0 && inVar && !hasColonInDecl {
				// Top-level attribute such as [Integration] starts a procedure header, not a VAR declaration.
				inVar = false
			}
			bracketDepth++
			continue
		case cal.TokRBracket:
			if bracketDepth > 0 {
				bracketDepth--
			}
			continue
		}
		if parenDepth > 0 || bracketDepth > 0 {
			continue
		}

		switch tok.Kind {
		case cal.TokColon:
			if inVar && blockDepth == 0 {
				hasColonInDecl = true
			}
		case cal.TokSemi:
			if inVar && blockDepth == 0 {
				hasColonInDecl = false
			}
		case cal.TokIdent:
			switch strings.ToUpper(tok.Text) {
			case "PROCEDURE", "EVENT":
				blockDepth = 0
				inVar = false
				hasColonInDecl = false
				seenProc = true
				procStart = tok.Start
			case "LOCAL":
				if blockDepth == 0 && inVar && !hasColonInDecl {
					// "LOCAL" on a fresh line begins "LOCAL PROCEDURE".
					inVar = false
				}
			case "VAR":
				if blockDepth == 0 && tok.End < offset {
					inVar = true
					hasColonInDecl = false
					varStart = tok.End
				}
			case "BEGIN":
				inVar = false
				hasColonInDecl = false
				blockDepth++
			case "CASE":
				if blockDepth > 0 {
					blockDepth++
				}
			case "END":
				if blockDepth > 0 {
					blockDepth--
				}
			}
		}
	}

	if !inVar || parenDepth != 0 || bracketDepth != 0 || blockDepth != 0 || varStart < 0 || varStart >= offset {
		return varSectionPos{}
	}
	return varSectionPos{
		inVar:     true,
		isGlobal:  !isTrigger && !seenProc,
		varStart:  varStart,
		procStart: procStart,
	}
}

// varSectionCompletions computes completions when the cursor is inside a VAR
// declaration block before BEGIN.
func varSectionCompletions(doc *docSemantic, offset, regionStart, regionEnd int, isTrigger bool, pos varSectionPos, opts varNameOpts) CompletionList {
	if doc == nil || !pos.inVar {
		return compEmptyList()
	}

	lineStart := csideDeclLineStart(doc.Raw, offset)
	lineEnd := varLineEnd(doc.Raw, offset)
	if lineStart < pos.varStart {
		lineStart = pos.varStart
	}

	after := doc.Raw[offset:lineEnd]

	lineToks := compTokens(doc.Raw, lineStart, offset)
	sigLine := compSignificant(lineToks)

	// If a semicolon already terminated a declaration on this line before the
	// cursor, do not suggest type or subtype completions after it.
	for _, tok := range sigLine {
		if tok.Kind == cal.TokSemi {
			return compEmptyList()
		}
	}

	colonIdx := -1
	for i, tok := range sigLine {
		if tok.Kind == cal.TokColon {
			colonIdx = i
			break
		}
	}

	scope := varCollectScopeInfo(doc, regionStart, regionEnd, isTrigger, pos)

	if colonIdx >= 0 {
		return varCompleteAfterColon(doc, offset, after, sigLine[:colonIdx], sigLine[colonIdx], sigLine[colonIdx+1:], scope, opts)
	}
	return varCompleteBeforeColon(doc, offset, after, sigLine, scope, opts)
}

func varCompleteAfterColon(doc *docSemantic, offset int, after string, beforeColon []cal.Token, colonTok cal.Token, afterColon []cal.Token, scope varScopeInfo, opts varNameOpts) CompletionList {
	// 1. Typing T / TEMPORARY between ':' and 'Record' (e.g. "SalesLine@1001 : t| Record 37;").
	if item, ok := varTemporaryBeforeRecordItem(doc, offset, after, beforeColon, colonTok, afterColon, scope, opts); ok {
		return CompletionList{Items: []CompletionItem{item}}
	}

	// Skip optional "ARRAY [...] OF".
	rest, arraySkipped := varSkipArrayPrefix(afterColon)
	if arraySkipped && len(rest) == 0 {
		// Wait until OF is completed.
		if len(afterColon) > 0 && !afterColon[len(afterColon)-1].IsWord("OF") {
			return compEmptyList()
		}
	}

	// Skip optional "TEMPORARY".
	isTemp := false
	if len(rest) > 0 && rest[0].IsWord("TEMPORARY") && rest[0].End < offset {
		isTemp = true
		rest = rest[1:]
	}

	// 2. Object subtype completion after "Record ", "Codeunit ", etc.
	if len(rest) >= 1 && rest[0].Kind == cal.TokIdent && rest[0].End < offset {
		if objType, canonType, ok := varObjectTypeKeyword(rest[0].Text); ok {
			subtypeStart := varSkipHorizSpace(doc.Raw, rest[0].End, offset)
			query := strings.TrimSpace(doc.Raw[subtypeStart:offset])
			return varObjectSubtypeCompletions(doc, offset, after, subtypeStart, subtypeStart, objType, canonType, isTemp, query, false, varScopeInfo{}, opts)
		}
		// Already past a non-object type token (e.g. "Integer |").
		return compEmptyList()
	}

	// 3. Type name completion right after ':' (or after 'TEMPORARY ' / 'ARRAY [...] OF ').
	prefix := ""
	prefixStart := offset
	if len(rest) == 1 {
		if rest[0].Kind != cal.TokIdent || rest[0].End != offset {
			return compEmptyList()
		}
		prefix = rest[0].Text
		prefixStart = rest[0].Start
	} else if len(rest) > 1 {
		return compEmptyList()
	}

	needLeadingSpace := prefixStart == colonTok.End
	return varTypeCompletions(doc, offset, after, prefixStart, prefix, false, isTemp, needLeadingSpace, varScopeInfo{}, opts)
}

func varCompleteBeforeColon(doc *docSemantic, offset int, after string, lineSig []cal.Token, scope varScopeInfo, opts varNameOpts) CompletionList {
	// Do not offer type-first declarations when editing the prefix of an
	// already existing declaration on the same line (e.g. "|Cust@1000 : Record 18;").
	trimmedAfter := strings.TrimSpace(after)
	if trimmedAfter != "" && !strings.HasPrefix(trimmedAfter, ";") {
		return compEmptyList()
	}

	// If the user is already typing an explicit variable ID ("MyVar@1001"), do not interfere.
	for _, tok := range lineSig {
		if tok.Kind == cal.TokAt {
			return compEmptyList()
		}
	}

	// Check optional leading "TEMPORARY" followed by space.
	exprStart := offset
	rest := lineSig
	isTemp := false
	if len(rest) > 0 {
		exprStart = rest[0].Start
		if rest[0].IsWord("TEMPORARY") && rest[0].End < offset {
			isTemp = true
			rest = rest[1:]
		}
	}

	// 1. After an object type keyword on a fresh VAR line:
	//    "Record |" / "Record 37|" / "Record Sal|" / "TEMPORARY Record 37|"
	if len(rest) >= 1 && rest[0].Kind == cal.TokIdent && rest[0].End < offset {
		if objType, canonType, ok := varObjectTypeKeyword(rest[0].Text); ok {
			subtypeStart := varSkipHorizSpace(doc.Raw, rest[0].End, offset)
			query := strings.TrimSpace(doc.Raw[subtypeStart:offset])
			return varObjectSubtypeCompletions(doc, offset, after, exprStart, subtypeStart, objType, canonType, isTemp, query, true, scope, opts)
		}
		return compEmptyList()
	}

	// 2. Typing a type keyword on a fresh VAR line ("rec|", "co|", "temp|", or empty line).
	prefix := ""
	replaceStart := offset
	if len(rest) == 1 {
		if rest[0].Kind != cal.TokIdent || rest[0].End != offset {
			return compEmptyList()
		}
		prefix = rest[0].Text
		replaceStart = rest[0].Start
	} else if len(rest) > 1 {
		return compEmptyList()
	}

	return varTypeCompletions(doc, offset, after, replaceStart, prefix, true, isTemp, false, scope, opts)
}

func varTemporaryBeforeRecordItem(doc *docSemantic, offset int, after string, beforeColon []cal.Token, colonTok cal.Token, afterColon []cal.Token, scope varScopeInfo, opts varNameOpts) (CompletionItem, bool) {
	// Only when there is at most one incomplete identifier token between ':' and cursor.
	prefix := ""
	prefixStart := offset
	switch len(afterColon) {
	case 0:
		// cursor right between ':' and 'Record'
	case 1:
		if afterColon[0].Kind != cal.TokIdent || afterColon[0].End != offset {
			return CompletionItem{}, false
		}
		prefix = afterColon[0].Text
		prefixStart = afterColon[0].Start
	default:
		return CompletionItem{}, false
	}

	nextWord := varLeadingIdent(strings.TrimLeft(after, " \t"))
	if !varLooksLikeRecordKeyword(nextWord) {
		return CompletionItem{}, false
	}
	if prefix != "" && !strings.HasPrefix("temporary", strings.ToLower(prefix)) {
		return CompletionItem{}, false
	}

	newText := "TEMPORARY"
	if prefixStart == colonTok.End {
		newText = " " + newText
	}
	if len(after) == 0 || (after[0] != ' ' && after[0] != '\t') {
		newText += " "
	}

	item := CompletionItem{
		Label:      "TEMPORARY",
		Kind:       CompletionItemKindKeyword,
		Detail:     "Temporary record modifier",
		SortText:   "0",
		FilterText: "TEMPORARY",
		TextEdit: &TextEdit{
			Range:   doc.RangeForSpan(prefixStart, offset),
			NewText: newText,
		},
	}

	if addEdit, newName, ok := varTempPrefixEdit(doc, beforeColon, scope.occupied, opts.suffix); ok {
		item.AdditionalTextEdits = []TextEdit{addEdit}
		item.Detail = fmt.Sprintf("TEMPORARY (%s)", newName)
	}

	return item, true
}

func varTempPrefixEdit(doc *docSemantic, beforeColon []cal.Token, occupied map[string]bool, suffix string) (TextEdit, string, bool) {
	if doc == nil || len(beforeColon) == 0 {
		return TextEdit{}, "", false
	}
	nameIdx := 0
	if beforeColon[0].IsWord("VAR") {
		nameIdx = 1
	}
	if nameIdx >= len(beforeColon) {
		return TextEdit{}, "", false
	}
	nameTok := beforeColon[nameIdx]
	if nameTok.Kind != cal.TokIdent && nameTok.Kind != cal.TokQuotedIdent {
		return TextEdit{}, "", false
	}
	rawName := strings.TrimSpace(nameTok.IdentName())
	if rawName == "" || varHasTempPrefix(rawName) {
		return TextEdit{}, "", false
	}

	prefixed := varAddTempPrefix(varStripNameSuffix(rawName, suffix))
	var newName, replacement string
	if nameTok.Kind == cal.TokQuotedIdent {
		newName = varEnsureUniqueQuotedNameSuffixed(prefixed, suffix, occupied)
		replacement = cal.FormatIdent(newName, true)
	} else {
		newName = varEnsureUniqueNameSuffixed(prefixed, suffix, occupied)
		replacement = newName
	}
	return TextEdit{
		Range:   doc.RangeForSpan(nameTok.Start, nameTok.End),
		NewText: replacement,
	}, newName, true
}

func varHasTempPrefix(name string) bool {
	for _, marker := range []string{"Temp", "Tmp"} {
		if len(name) < len(marker) || !strings.EqualFold(name[:len(marker)], marker) {
			continue
		}
		rest := []rune(name[len(marker):])
		if len(rest) == 0 || !unicode.IsLower(rest[0]) {
			return true
		}
	}
	return false
}

func varAddTempPrefix(name string) string {
	runes := []rune(name)
	if len(runes) > 0 && unicode.IsLower(runes[0]) {
		runes[0] = unicode.ToUpper(runes[0])
	}
	return "Temp" + string(runes)
}

func varHasNameSuffix(name, suffix string) bool {
	if suffix == "" || len(name) <= len(suffix) || !strings.HasSuffix(name, suffix) {
		return false
	}
	base := name[:len(name)-len(suffix)]
	prev, _ := utf8.DecodeLastRuneInString(base)
	return unicode.IsLower(prev) || unicode.IsDigit(prev)
}

func varStripNameSuffix(name, suffix string) string {
	if varHasNameSuffix(name, suffix) {
		return name[:len(name)-len(suffix)]
	}
	return name
}

func varSuffixedCandidate(base, suffix, counter, fallback string) string {
	core := varStripNameSuffix(base, suffix)
	if core == "" {
		core = fallback
	}
	maxCore := varMaxIdentRunes - utf8.RuneCountInString(suffix) - utf8.RuneCountInString(counter)
	if maxCore < 1 {
		maxCore = 1
	}
	core = varTruncateRunes(core, maxCore)
	return core + counter + suffix
}

func varEnsureUniqueQuotedNameSuffixed(base, suffix string, occupied map[string]bool) string {
	candidate := varSuffixedCandidate(base, suffix, "", "TempVar")
	if occupied == nil || !occupied[strings.ToLower(candidate)] {
		return candidate
	}
	for n := 2; ; n++ {
		candidate = varSuffixedCandidate(base, suffix, strconv.Itoa(n), "TempVar")
		if !occupied[strings.ToLower(candidate)] {
			return candidate
		}
	}
}

func varLooksLikeRecordKeyword(word string) bool {
	if len(word) < 3 {
		return false
	}
	return strings.HasPrefix("record", strings.ToLower(word))
}

func varTypeCompletions(
	doc *docSemantic,
	offset int,
	after string,
	replaceStart int,
	prefix string,
	withName bool,
	isTemp bool,
	needLeadingSpace bool,
	scope varScopeInfo,
	opts varNameOpts,
) CompletionList {
	hasSemi := strings.HasPrefix(strings.TrimSpace(after), ";")
	lowerPrefix := strings.ToLower(prefix)
	lead := ""
	if needLeadingSpace {
		lead = " "
	}

	items := make([]CompletionItem, 0, len(varTypeCatalog))
	for _, spec := range varTypeCatalog {
		if isTemp {
			// After TEMPORARY, only Record is valid in C/AL.
			if spec.isTemporary || !strings.EqualFold(spec.label, "Record") {
				continue
			}
		}

		matchTarget := spec.label
		if spec.filterText != "" {
			matchTarget = spec.filterText
		}
		if lowerPrefix != "" && !strings.HasPrefix(strings.ToLower(matchTarget), lowerPrefix) {
			continue
		}

		item := CompletionItem{
			Label:      spec.label,
			Kind:       CompletionItemKindKeyword,
			Detail:     spec.detail,
			SortText:   spec.sortGroup + "_" + spec.label,
			FilterText: matchTarget,
		}

		if spec.isObject {
			item.Kind = CompletionItemKindClass
			insert := spec.label + " "
			item.TextEdit = &TextEdit{
				Range:   doc.RangeForSpan(replaceStart, offset),
				NewText: lead + insert,
			}
			item.Command = varTriggerSuggestCmd
			items = append(items, item)
			continue
		}

		semi := ";"
		if hasSemi || spec.noSemi || opts.noSemi {
			semi = ""
		}

		if withName {
			varName := varEnsureUniqueNameSuffixed(spec.defaultVarName, opts.suffix, scope.occupied)
			typeExpr := spec.afterColonText
			item.InsertTextFormat = InsertTextFormatSnippet
			item.Detail = fmt.Sprintf("%s@%d : %s", varName, scope.nextID, spec.detail)
			item.TextEdit = &TextEdit{
				Range: doc.RangeForSpan(replaceStart, offset),
				NewText: fmt.Sprintf(
					"${1:%s}@%d : %s%s$0",
					varEscapeSnippet(varName),
					scope.nextID,
					typeExpr,
					semi,
				),
			}
		} else {
			typeExpr := spec.afterColonText
			if spec.isSnippet {
				// Shift tabstop ${2:...} -> ${1:...} when there is no ${1:varName}.
				typeExpr = strings.ReplaceAll(typeExpr, "${2:", "${1:")
				item.InsertTextFormat = InsertTextFormatSnippet
				item.TextEdit = &TextEdit{
					Range:   doc.RangeForSpan(replaceStart, offset),
					NewText: lead + typeExpr + semi + "$0",
				}
			} else {
				item.TextEdit = &TextEdit{
					Range:   doc.RangeForSpan(replaceStart, offset),
					NewText: lead + typeExpr + semi,
				}
			}
		}

		items = append(items, item)
	}

	sort.SliceStable(items, func(i, j int) bool {
		if items[i].SortText != items[j].SortText {
			return items[i].SortText < items[j].SortText
		}
		return items[i].Label < items[j].Label
	})

	return CompletionList{Items: items}
}

func varObjectSubtypeCompletions(
	doc *docSemantic,
	offset int,
	after string,
	exprStart int,
	subtypeStart int,
	objectType string,
	canonType string,
	isTemp bool,
	query string,
	withName bool,
	scope varScopeInfo,
	opts varNameOpts,
) CompletionList {
	objs := varCollectWorkspaceObjects(doc, objectType)
	if len(objs) == 0 {
		return compEmptyList()
	}

	hasSemi := strings.HasPrefix(strings.TrimSpace(after), ";")
	semi := ";"
	if hasSemi || opts.noSemi {
		semi = ""
	}
	tempPrefix := ""
	if isTemp {
		tempPrefix = "TEMPORARY "
	}

	rawBeforeSubtype := ""
	if withName && exprStart >= 0 && exprStart <= subtypeStart && subtypeStart <= len(doc.Raw) {
		rawBeforeSubtype = doc.Raw[exprStart:subtypeStart]
	}

	items := make([]CompletionItem, 0, len(objs))
	for _, obj := range objs {
		rank, ok := varMatchObject(obj.id, obj.name, query)
		if !ok {
			continue
		}

		label := strconv.Itoa(obj.id)
		if obj.name != "" {
			label = fmt.Sprintf("%d %s", obj.id, obj.name)
		}

		if withName {
			autoName := varAutoName(obj.name, objectType, obj.id, isTemp, scope.occupied, opts.suffix)
			detail := fmt.Sprintf("%s@%d : %s%s %d", autoName, scope.nextID, tempPrefix, canonType, obj.id)
			items = append(items, CompletionItem{
				Label:            label,
				Kind:             CompletionItemKindClass,
				Detail:           detail,
				SortText:         fmt.Sprintf("%d_%010d", rank, obj.id),
				FilterText:       rawBeforeSubtype + label,
				InsertTextFormat: InsertTextFormatSnippet,
				TextEdit: &TextEdit{
					Range: doc.RangeForSpan(exprStart, offset),
					NewText: fmt.Sprintf(
						"${1:%s}@%d : %s%s %d%s$0",
						varEscapeSnippet(autoName),
						scope.nextID,
						tempPrefix,
						canonType,
						obj.id,
						semi,
					),
				},
			})
		} else {
			detail := fmt.Sprintf("%s %d", canonType, obj.id)
			if obj.name != "" {
				detail = fmt.Sprintf("%s %d (%s)", canonType, obj.id, obj.name)
			}
			items = append(items, CompletionItem{
				Label:      label,
				Kind:       CompletionItemKindClass,
				Detail:     detail,
				SortText:   fmt.Sprintf("%d_%010d", rank, obj.id),
				FilterText: label,
				TextEdit: &TextEdit{
					Range:   doc.RangeForSpan(subtypeStart, offset),
					NewText: fmt.Sprintf("%d%s", obj.id, semi),
				},
			})
		}
	}

	sort.SliceStable(items, func(i, j int) bool {
		if items[i].SortText != items[j].SortText {
			return items[i].SortText < items[j].SortText
		}
		return items[i].Label < items[j].Label
	})

	return CompletionList{
		IsIncomplete: query != "",
		Items:        items,
	}
}

func varCollectWorkspaceObjects(doc *docSemantic, objectType string) []varObjectEntry {
	if doc == nil {
		return nil
	}
	seen := make(map[int]bool)
	var out []varObjectEntry

	if doc.WS != nil {
		for _, sym := range doc.WS.AllSymbols() {
			if sym == nil || sym.ObjectID <= 0 || !strings.EqualFold(sym.ObjectType, objectType) {
				continue
			}
			if seen[sym.ObjectID] {
				continue
			}
			seen[sym.ObjectID] = true
			out = append(out, varObjectEntry{
				id:   sym.ObjectID,
				name: strings.TrimSpace(sym.ObjectName),
			})
		}
	}

	// Fallback: include the current document itself if workspace snapshot is absent.
	if doc.Obj != nil && doc.Obj.ObjectID > 0 && strings.EqualFold(doc.Obj.ObjectType, objectType) {
		if !seen[doc.Obj.ObjectID] {
			out = append(out, varObjectEntry{
				id:   doc.Obj.ObjectID,
				name: strings.TrimSpace(doc.Obj.ObjectName),
			})
		}
	}

	sort.Slice(out, func(i, j int) bool { return out[i].id < out[j].id })
	return out
}

// varMatchObject checks whether an object matches a user query by numeric ID
// or object name and returns a relevance rank (lower is better).
func varMatchObject(id int, name, query string) (int, bool) {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return 0, true
	}
	idStr := strconv.Itoa(id)
	nameLower := strings.ToLower(name)

	if strings.HasPrefix(idStr, q) {
		return 0, true
	}
	if strings.HasPrefix(nameLower, q) || varHasWordPrefix(nameLower, q) {
		return 1, true
	}
	if strings.Contains(idStr, q) || strings.Contains(nameLower, q) {
		return 2, true
	}

	parts := strings.Fields(q)
	if len(parts) > 1 {
		combined := idStr + " " + nameLower
		for _, p := range parts {
			if !strings.Contains(combined, p) {
				return 0, false
			}
		}
		return 2, true
	}
	return 0, false
}

func varHasWordPrefix(text, prefix string) bool {
	if prefix == "" {
		return true
	}
	prevSep := true
	for i, r := range text {
		isSep := !unicode.IsLetter(r) && !unicode.IsDigit(r)
		if !isSep && prevSep && strings.HasPrefix(text[i:], prefix) {
			return true
		}
		prevSep = isSep
	}
	return false
}

// varAutoName derives a NAV C/SIDE-style variable name from an object name
// (e.g. "Sales Line" -> "SalesLine", "Sales-Post" -> "SalesPost"), honoring
// the 30-character C/AL identifier limit and avoiding collisions.
func varAutoName(objectName, objectType string, objectID int, isTemp bool, occupied map[string]bool, suffix string) string {
	var b strings.Builder
	started := false
	for _, r := range objectName {
		if unicode.IsLetter(r) {
			b.WriteRune(r)
			started = true
		} else if unicode.IsDigit(r) && started {
			b.WriteRune(r)
		}
	}
	base := b.String()
	if base == "" {
		base = varFallbackObjectPrefix(objectType) + strconv.Itoa(objectID)
	}
	if isTemp && !varHasTempPrefix(base) {
		base = varAddTempPrefix(base)
	}
	return varEnsureUniqueNameSuffixed(base, suffix, occupied)
}

func varFallbackObjectPrefix(objectType string) string {
	switch strings.ToLower(objectType) {
	case "table", "record":
		return "Rec"
	case "codeunit":
		return "CU"
	case "page", "form":
		return "Page"
	case "report":
		return "Report"
	case "xmlport", "port":
		return "XMLport"
	case "query":
		return "Query"
	default:
		return "Obj"
	}
}

func varEnsureUniqueNameSuffixed(base, suffix string, occupied map[string]bool) string {
	if base == "" {
		base = "Var"
	}
	candidate := varSuffixedCandidate(base, suffix, "", "Var")
	if !varNameBlocked(candidate, occupied) {
		return candidate
	}
	for n := 2; ; n++ {
		candidate = varSuffixedCandidate(base, suffix, strconv.Itoa(n), "Var")
		if !varNameBlocked(candidate, occupied) {
			return candidate
		}
	}
}

func varNameBlocked(name string, occupied map[string]bool) bool {
	if name == "" {
		return true
	}
	if occupied != nil && occupied[strings.ToLower(name)] {
		return true
	}
	if cal.IsStatementKeyword(name) || cal.IsDeclKeyword(name) || cal.IsGlobalBuiltin(name) || cal.NeedsQuotes(name) {
		return true
	}
	switch strings.ToUpper(name) {
	case "REC", "XREC", "CURRPAGE", "CURRREPORT", "CURRXMLPORT", "CODEUNIT",
		"DATABASE", "PAGE", "FORM", "REPORT", "XMLPORT", "QUERY":
		return true
	}
	return false
}

func varTruncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	count := 0
	for i := range s {
		if count == maxRunes {
			return s[:i]
		}
		count++
	}
	return s
}

func varEscapeSnippet(s string) string {
	replacer := strings.NewReplacer(`\`, `\\`, `$`, `\$`, `}`, `\}`)
	return replacer.Replace(s)
}

func varObjectTypeKeyword(word string) (objectType, canonType string, ok bool) {
	switch strings.ToUpper(strings.TrimSpace(word)) {
	case "RECORD":
		return "Table", "Record", true
	case "CODEUNIT":
		return "Codeunit", "Codeunit", true
	case "PAGE":
		return "Page", "Page", true
	case "FORM":
		return "Page", "Form", true
	case "REPORT":
		return "Report", "Report", true
	case "XMLPORT":
		return "XMLport", "XMLport", true
	case "PORT":
		return "XMLport", "Port", true
	case "QUERY":
		return "Query", "Query", true
	}
	return "", "", false
}

// varCollectScopeInfo scans the enclosing VAR section (plus procedure
// parameters for local VAR) so that occupied names and the next @ID remain
// accurate even when an incomplete line sits in the middle of VAR.
func varCollectScopeInfo(doc *docSemantic, regionStart, regionEnd int, isTrigger bool, pos varSectionPos) varScopeInfo {
	info := varScopeInfo{
		occupied: make(map[string]bool),
		nextID:   1000,
	}
	if doc == nil {
		return info
	}

	scanStart := pos.varStart
	if !pos.isGlobal {
		if isTrigger {
			scanStart = regionStart
		} else if pos.procStart >= regionStart {
			scanStart = pos.procStart
		}
	}
	if scanStart < 0 {
		scanStart = 0
	}
	if regionEnd > len(doc.Raw) {
		regionEnd = len(doc.Raw)
	}
	if scanStart >= regionEnd {
		return info
	}

	toks := compSignificant(compTokens(doc.Raw, scanStart, regionEnd))
	maxID := 999
	parenDepth := 0
	bracketDepth := 0
	pastVar := false

	for i := 0; i < len(toks); i++ {
		tok := toks[i]
		if tok.Start >= pos.varStart {
			pastVar = true
		}

		switch tok.Kind {
		case cal.TokLParen:
			parenDepth++
			continue
		case cal.TokRParen:
			if parenDepth > 0 {
				parenDepth--
			}
			continue
		case cal.TokLBracket:
			bracketDepth++
			continue
		case cal.TokRBracket:
			if bracketDepth > 0 {
				bracketDepth--
			}
			continue
		}

		if pastVar && parenDepth == 0 && bracketDepth == 0 && tok.Kind == cal.TokIdent {
			switch strings.ToUpper(tok.Text) {
			case "BEGIN", "PROCEDURE", "EVENT", "LOCAL":
				return varScopeInfo{occupied: info.occupied, nextID: maxID + 1}
			}
		}

		// Capture "Name@ID" (works for both VAR declarations and procedure parameters).
		if (tok.Kind == cal.TokIdent || tok.Kind == cal.TokQuotedIdent) && i+2 < len(toks) &&
			toks[i+1].Kind == cal.TokAt && toks[i+2].Kind == cal.TokNumber {
			// Skip the procedure name itself (PROCEDURE Foo@1(...)).
			if !pastVar && parenDepth == 0 && i > 0 && (toks[i-1].IsWord("PROCEDURE") || toks[i-1].IsWord("EVENT")) {
				continue
			}
			if name := strings.TrimSpace(tok.IdentName()); name != "" {
				info.occupied[strings.ToLower(name)] = true
			}
			if id, err := strconv.Atoi(toks[i+2].Text); err == nil && id > maxID {
				maxID = id
			}
			i += 2
			continue
		}

		// Also record "Name :" without @ID.
		if (tok.Kind == cal.TokIdent || tok.Kind == cal.TokQuotedIdent) && i+1 < len(toks) &&
			toks[i+1].Kind == cal.TokColon && (pastVar || parenDepth > 0) {
			if name := strings.TrimSpace(tok.IdentName()); name != "" {
				info.occupied[strings.ToLower(name)] = true
			}
		}
	}

	info.nextID = maxID + 1
	return info
}

func varSkipArrayPrefix(toks []cal.Token) ([]cal.Token, bool) {
	if len(toks) == 0 || !toks[0].IsWord("ARRAY") {
		return toks, false
	}
	for i := 1; i < len(toks); i++ {
		if toks[i].IsWord("OF") {
			return toks[i+1:], true
		}
	}
	return nil, true
}

func varLineEnd(raw string, offset int) int {
	if offset < 0 {
		offset = 0
	}
	if offset > len(raw) {
		return len(raw)
	}
	for i := offset; i < len(raw); i++ {
		if raw[i] == '\r' || raw[i] == '\n' {
			return i
		}
	}
	return len(raw)
}

func varSkipHorizSpace(raw string, start, limit int) int {
	if start < 0 {
		start = 0
	}
	if limit > len(raw) {
		limit = len(raw)
	}
	i := start
	for i < limit && (raw[i] == ' ' || raw[i] == '\t') {
		i++
	}
	return i
}

func varLeadingIdent(s string) string {
	end := 0
	for i, r := range s {
		if i == 0 {
			if !unicode.IsLetter(r) && r != '_' {
				return ""
			}
		} else if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' {
			break
		}
		end = i + utf8.RuneLen(r)
	}
	return s[:end]
}
