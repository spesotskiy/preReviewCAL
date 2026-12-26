package lsp

import (
	"sort"
	"strconv"
	"strings"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/config"
)

// paramHeaderPos describes where offset lies inside a PROCEDURE / LOCAL
// PROCEDURE / EVENT header in the CODE section.
type paramHeaderPos struct {
	inHeader         bool
	inParams         bool
	returnArea       bool
	procKeywordStart int
	segmentStart     int // byte offset after '(' or the last ';' at param depth 1
	rparenStart      int // byte offset of the header's closing ')', or -1
	returnColon      int // byte offset of ':' in the return area, or -1
	procIsEventLike  bool
}

type returnTypeSpec struct {
	label      string
	detail     string
	insertText string
	isSnippet  bool
}

var returnTypeCatalog = []returnTypeSpec{
	{label: "Boolean", detail: "Boolean", insertText: "Boolean"},
	{label: "Integer", detail: "Integer", insertText: "Integer"},
	{label: "Decimal", detail: "Decimal", insertText: "Decimal"},
	{label: "Code", detail: "Code[Length]", insertText: "Code[${1:20}]", isSnippet: true},
	{label: "Text", detail: "Text[Length]", insertText: "Text[${1:250}]", isSnippet: true},
	{label: "Date", detail: "Date", insertText: "Date"},
	{label: "Time", detail: "Time", insertText: "Time"},
	{label: "DateTime", detail: "DateTime", insertText: "DateTime"},
	{label: "Duration", detail: "Duration", insertText: "Duration"},
	{label: "DateFormula", detail: "DateFormula", insertText: "DateFormula"},
	{label: "BigInteger", detail: "BigInteger", insertText: "BigInteger"},
	{label: "Guid", detail: "Guid", insertText: "Guid"},
	{label: "Char", detail: "Char", insertText: "Char"},
	{label: "Byte", detail: "Byte", insertText: "Byte"},
	{label: "Variant", detail: "Variant", insertText: "Variant"},
	{label: "RecordID", detail: "RecordID", insertText: "RecordID"},
	{label: "Option", detail: "Option", insertText: "Option"},
}

func paramEventAttribute(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "integration", "business", "eventsubscriber", "integrationevent", "businessevent":
		return true
	}
	return false
}

// paramDetectHeader scans the CODE section region up to offset and reports
// whether offset is inside a procedure/event header (parameter list or return
// area). It deliberately ignores embedded triggers, attributes, strings,
// comments and procedure bodies.
func paramDetectHeader(doc *docSemantic, offset, regionStart int, isTrigger bool) paramHeaderPos {
	var zero paramHeaderPos
	if doc == nil || isTrigger || offset < 0 || regionStart < 0 {
		return zero
	}
	if offset > len(doc.Raw) {
		offset = len(doc.Raw)
	}
	if regionStart > offset {
		return zero
	}
	tokens := compTokens(doc.Raw, regionStart, offset)
	if compBlockedAtCursor(tokens, offset) {
		return zero
	}
	allSig := compSignificant(tokens)

	blockDepth := 0
	bracketDepth := 0
	inHeader := false
	headerHasParen := false
	headerClosed := false
	parenDepth := 0
	segmentStart := -1
	rparen := -1
	returnColon := -1
	procKeywordStart := -1
	procIsEventLike := false

	pendingAttrs := []string{}
	currentAttrName := ""
	inAttrFirst := false

	resetHeader := func() {
		inHeader = false
		headerHasParen = false
		headerClosed = false
		parenDepth = 0
		segmentStart = -1
		rparen = -1
		returnColon = -1
		procKeywordStart = -1
		procIsEventLike = false
	}

	for _, tok := range allSig {
		if blockDepth > 0 {
			if tok.Kind == cal.TokIdent {
				switch strings.ToUpper(tok.Text) {
				case "PROCEDURE", "EVENT":
					// PROCEDURE/EVENT cannot appear inside a C/AL body; recover
					// even when an earlier procedure has an unclosed BEGIN.
					blockDepth = 0
					isEventDecl := strings.EqualFold(tok.Text, "EVENT")
					resetHeader()
					inHeader = true
					procKeywordStart = tok.Start
					procIsEventLike = isEventDecl
					for _, attr := range pendingAttrs {
						if paramEventAttribute(attr) {
							procIsEventLike = true
						}
					}
					pendingAttrs = nil
				case "BEGIN", "CASE":
					blockDepth++
				case "END":
					if blockDepth > 0 {
						blockDepth--
					}
				}
			}
			continue
		}

		if inHeader && parenDepth > 0 {
			switch tok.Kind {
			case cal.TokLParen:
				parenDepth++
			case cal.TokRParen:
				if parenDepth > 0 {
					parenDepth--
					if parenDepth == 0 {
						headerClosed = true
						rparen = tok.Start
					}
				}
			case cal.TokSemi:
				if parenDepth == 1 {
					segmentStart = tok.End
				}
			}
			continue
		}

		if !inHeader {
			if tok.Kind == cal.TokLBracket {
				if bracketDepth == 0 {
					currentAttrName = ""
					inAttrFirst = true
				}
				bracketDepth++
				continue
			}
			if tok.Kind == cal.TokRBracket {
				if bracketDepth > 0 {
					bracketDepth--
					if bracketDepth == 0 {
						if currentAttrName != "" {
							pendingAttrs = append(pendingAttrs, currentAttrName)
						}
						currentAttrName = ""
					}
				}
				continue
			}
			if bracketDepth > 0 {
				if inAttrFirst {
					if tok.Kind == cal.TokIdent {
						currentAttrName = tok.Text
						inAttrFirst = false
					} else if tok.Kind == cal.TokQuotedIdent {
						currentAttrName = tok.IdentName()
						inAttrFirst = false
					} else if tok.Kind != cal.TokLBracket && tok.Kind != cal.TokRBracket {
						inAttrFirst = false
					}
				}
				continue
			}
		}

		if inHeader {
			switch tok.Kind {
			case cal.TokLParen:
				if !headerHasParen {
					headerHasParen = true
					segmentStart = tok.End
					parenDepth = 1
				} else {
					parenDepth++
				}
			case cal.TokSemi:
				resetHeader()
			case cal.TokColon:
				if headerClosed {
					returnColon = tok.Start
				}
			case cal.TokIdent:
				switch strings.ToUpper(tok.Text) {
				case "VAR", "BEGIN", "PROCEDURE", "EVENT", "LOCAL":
					resetHeader()
					if strings.EqualFold(tok.Text, "BEGIN") {
						blockDepth++
						pendingAttrs = nil
					}
				}
			}
			continue
		}

		if bracketDepth > 0 {
			continue
		}
		if tok.Kind != cal.TokIdent {
			continue
		}
		switch strings.ToUpper(tok.Text) {
		case "PROCEDURE", "EVENT":
			isEventDecl := strings.EqualFold(tok.Text, "EVENT")
			resetHeader()
			inHeader = true
			procKeywordStart = tok.Start
			procIsEventLike = isEventDecl
			for _, attr := range pendingAttrs {
				if paramEventAttribute(attr) {
					procIsEventLike = true
				}
			}
			pendingAttrs = nil
		case "BEGIN":
			blockDepth++
			pendingAttrs = nil
		case "VAR":
			pendingAttrs = nil
		}
	}

	if bracketDepth > 0 || !inHeader {
		return zero
	}
	if parenDepth > 0 && headerHasParen && segmentStart >= 0 {
		return paramHeaderPos{
			inHeader:         true,
			inParams:         true,
			procKeywordStart: procKeywordStart,
			segmentStart:     segmentStart,
			rparenStart:      -1,
			returnColon:      -1,
			procIsEventLike:  procIsEventLike,
		}
	}
	if parenDepth == 0 && headerHasParen && headerClosed {
		return paramHeaderPos{
			inHeader:         true,
			returnArea:       true,
			procKeywordStart: procKeywordStart,
			segmentStart:     -1,
			rparenStart:      rparen,
			returnColon:      returnColon,
			procIsEventLike:  procIsEventLike,
		}
	}
	if inHeader {
		return paramHeaderPos{inHeader: true, procKeywordStart: procKeywordStart, procIsEventLike: procIsEventLike}
	}
	return zero
}

func paramSegmentTailEnd(raw string, offset int) int {
	if offset < 0 {
		offset = 0
	}
	if offset > len(raw) {
		return len(raw)
	}
	for i := offset; i < len(raw); i++ {
		switch raw[i] {
		case ';', ')', '\r', '\n':
			return i
		}
	}
	return len(raw)
}

// paramCollectScopeInfo scans the current procedure header parameters and its
// local VAR declarations before BEGIN to collect occupied names and the next
// @ID for parameter completion.
func paramCollectScopeInfo(doc *docSemantic, procKeywordStart, regionEnd int) varScopeInfo {
	info := varScopeInfo{
		occupied: make(map[string]bool),
		nextID:   1000,
	}
	if doc == nil {
		return info
	}
	if regionEnd > len(doc.Raw) {
		regionEnd = len(doc.Raw)
	}
	if procKeywordStart < 0 {
		procKeywordStart = 0
	}
	if procKeywordStart >= regionEnd {
		return info
	}

	toks := compSignificant(compTokens(doc.Raw, procKeywordStart, regionEnd))
	maxID := 999
	parenDepth := 0
	bracketDepth := 0
	headerEnded := false
	inLocalVar := false

	addName := func(tok cal.Token) {
		if name := strings.TrimSpace(tok.IdentName()); name != "" {
			info.occupied[strings.ToLower(name)] = true
		}
	}
	addID := func(tok cal.Token) {
		if id, err := strconv.Atoi(tok.Text); err == nil && id > maxID {
			maxID = id
		}
	}
	stop := func() varScopeInfo {
		info.nextID = maxID + 1
		return info
	}

	for i := 0; i < len(toks); i++ {
		tok := toks[i]
		switch tok.Kind {
		case cal.TokLBracket:
			bracketDepth++
			continue
		case cal.TokRBracket:
			if bracketDepth > 0 {
				bracketDepth--
			}
			continue
		}
		if bracketDepth > 0 {
			continue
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
		}

		if parenDepth > 0 {
			if !headerEnded && (tok.Kind == cal.TokIdent || tok.Kind == cal.TokQuotedIdent) {
				if i+2 < len(toks) && toks[i+1].Kind == cal.TokAt && toks[i+2].Kind == cal.TokNumber {
					addName(tok)
					addID(toks[i+2])
					i += 2
					continue
				}
				if i+1 < len(toks) && toks[i+1].Kind == cal.TokColon {
					addName(tok)
				}
			}
			continue
		}

		if !headerEnded {
			if tok.Kind == cal.TokSemi {
				headerEnded = true
				continue
			}
			if tok.Kind == cal.TokIdent {
				upper := strings.ToUpper(tok.Text)
				if i == 0 && (upper == "PROCEDURE" || upper == "EVENT") {
					continue
				}
				switch upper {
				case "BEGIN", "PROCEDURE", "EVENT", "LOCAL":
					return stop()
				}
			}
			continue
		}

		if tok.Kind == cal.TokIdent {
			upper := strings.ToUpper(tok.Text)
			if !inLocalVar {
				switch upper {
				case "VAR":
					inLocalVar = true
					continue
				case "BEGIN", "PROCEDURE", "EVENT", "LOCAL":
					return stop()
				}
				continue
			}
			switch upper {
			case "BEGIN", "PROCEDURE", "EVENT", "LOCAL":
				return stop()
			}
		}

		if inLocalVar && (tok.Kind == cal.TokIdent || tok.Kind == cal.TokQuotedIdent) {
			if i+2 < len(toks) && toks[i+1].Kind == cal.TokAt && toks[i+2].Kind == cal.TokNumber {
				addName(tok)
				addID(toks[i+2])
				i += 2
				continue
			}
			if i+1 < len(toks) && toks[i+1].Kind == cal.TokColon {
				addName(tok)
			}
		}
	}
	return stop()
}

func paramListCompletions(doc *docSemantic, offset, regionEnd int, effCfg *config.Config, pos paramHeaderPos) CompletionList {
	if doc == nil || !pos.inParams || pos.segmentStart < 0 {
		return compEmptyList()
	}
	paramSuffix := ""
	if effCfg != nil && effCfg.IsRuleEnabled(config.RuleParamSuffix) && !pos.procIsEventLike {
		paramSuffix = effCfg.ParamSuffix()
	}
	opts := varNameOpts{suffix: paramSuffix, noSemi: true}
	scope := paramCollectScopeInfo(doc, pos.procKeywordStart, regionEnd)

	segStart := pos.segmentStart
	if segStart > offset {
		segStart = offset
	}
	tokensBefore := compSignificant(compTokens(doc.Raw, segStart, offset))
	tailEnd := paramSegmentTailEnd(doc.Raw, offset)
	tailRaw := doc.Raw[offset:tailEnd]
	tailToks := compSignificant(compTokens(doc.Raw, offset, tailEnd))

	for i, tok := range tokensBefore {
		if tok.Kind == cal.TokColon {
			return paramCompleteAfterColon(doc, offset, tokensBefore[:i], tok, tokensBefore[i+1:], tailRaw, scope, opts)
		}
	}

	if hasDecl, tailStartsWithVar := paramTailDeclaration(tailToks); hasDecl {
		return paramCompleteVarBeforeExisting(doc, offset, tokensBefore, tailStartsWithVar)
	}

	return paramCompleteNew(doc, offset, tokensBefore, tailRaw, scope, opts)
}

func paramTailDeclaration(tailToks []cal.Token) (hasDecl, startsWithVar bool) {
	if len(tailToks) < 2 {
		return false, false
	}
	idx := 0
	if tailToks[0].IsWord("VAR") {
		startsWithVar = true
		idx = 1
		if idx >= len(tailToks) {
			return false, startsWithVar
		}
	}
	first := tailToks[idx]
	if first.Kind != cal.TokIdent && first.Kind != cal.TokQuotedIdent {
		return false, startsWithVar
	}
	for j := idx + 1; j < len(tailToks); j++ {
		if tailToks[j].Kind == cal.TokColon {
			return true, startsWithVar
		}
		if tailToks[j].Kind == cal.TokSemi || tailToks[j].Kind == cal.TokRParen {
			break
		}
	}
	return false, startsWithVar
}

func paramCompleteVarBeforeExisting(doc *docSemantic, offset int, tokensBefore []cal.Token, tailStartsWithVar bool) CompletionList {
	if doc == nil || tailStartsWithVar {
		return compEmptyList()
	}
	prefix := ""
	prefixStart := offset
	preceding := tokensBefore
	if n := len(tokensBefore); n > 0 {
		last := tokensBefore[n-1]
		if last.Kind == cal.TokIdent && last.End == offset {
			prefix = last.Text
			prefixStart = last.Start
			preceding = tokensBefore[:n-1]
		}
	}
	if len(preceding) == 1 && preceding[0].IsWord("VAR") {
		return compEmptyList()
	}
	if len(preceding) != 0 {
		return compEmptyList()
	}
	if prefix != "" && !strings.HasPrefix("var", strings.ToLower(prefix)) {
		return compEmptyList()
	}

	newText := "VAR "
	if offset < len(doc.Raw) && (doc.Raw[offset] == ' ' || doc.Raw[offset] == '\t') {
		newText = "VAR"
	}
	item := CompletionItem{
		Label:      "VAR",
		Kind:       CompletionItemKindKeyword,
		Detail:     "Pass parameter by reference",
		SortText:   "0",
		FilterText: "VAR",
		TextEdit: &TextEdit{
			Range:   doc.RangeForSpan(prefixStart, offset),
			NewText: newText,
		},
	}
	return CompletionList{Items: []CompletionItem{item}}
}

func paramCompleteAfterColon(
	doc *docSemantic,
	offset int,
	beforeColon []cal.Token,
	colonTok cal.Token,
	afterColon []cal.Token,
	after string,
	scope varScopeInfo,
	opts varNameOpts,
) CompletionList {
	if item, ok := varTemporaryBeforeRecordItem(doc, offset, after, beforeColon, colonTok, afterColon, scope, opts); ok {
		return CompletionList{Items: []CompletionItem{item}}
	}

	rest, arraySkipped := varSkipArrayPrefix(afterColon)
	if arraySkipped && len(rest) == 0 {
		if len(afterColon) > 0 && !afterColon[len(afterColon)-1].IsWord("OF") {
			return compEmptyList()
		}
	}

	isTemp := false
	if len(rest) > 0 && rest[0].IsWord("TEMPORARY") && rest[0].End < offset {
		isTemp = true
		rest = rest[1:]
	}

	if len(rest) >= 1 && rest[0].Kind == cal.TokIdent && rest[0].End < offset {
		if objType, canonType, ok := varObjectTypeKeyword(rest[0].Text); ok {
			subtypeStart := varSkipHorizSpace(doc.Raw, rest[0].End, offset)
			query := strings.TrimSpace(doc.Raw[subtypeStart:offset])
			return varObjectSubtypeCompletions(doc, offset, after, subtypeStart, subtypeStart, objType, canonType, isTemp, query, false, scope, opts)
		}
		return compEmptyList()
	}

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
	return varTypeCompletions(doc, offset, after, prefixStart, prefix, false, isTemp, needLeadingSpace, scope, opts)
}

func paramCompleteNew(doc *docSemantic, offset int, tokensBefore []cal.Token, after string, scope varScopeInfo, opts varNameOpts) CompletionList {
	rest := tokensBefore
	hasLeadingVar := false
	if len(rest) > 0 && rest[0].IsWord("VAR") && rest[0].End < offset {
		hasLeadingVar = true
		rest = rest[1:]
	}

	exprStart := offset
	if len(rest) > 0 {
		exprStart = rest[0].Start
	}

	isTemp := false
	if len(rest) > 0 && rest[0].IsWord("TEMPORARY") && rest[0].End < offset {
		isTemp = true
		rest = rest[1:]
	}

	if len(rest) >= 1 && rest[0].Kind == cal.TokIdent && rest[0].End < offset {
		if objType, canonType, ok := varObjectTypeKeyword(rest[0].Text); ok {
			subtypeStart := varSkipHorizSpace(doc.Raw, rest[0].End, offset)
			query := strings.TrimSpace(doc.Raw[subtypeStart:offset])
			return varObjectSubtypeCompletions(doc, offset, after, exprStart, subtypeStart, objType, canonType, isTemp, query, true, scope, opts)
		}
		return compEmptyList()
	}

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

	list := varTypeCompletions(doc, offset, after, replaceStart, prefix, true, isTemp, false, scope, opts)
	canOfferVar := !hasLeadingVar && !isTemp &&
		(len(rest) == 0 || (len(rest) == 1 && rest[0].Kind == cal.TokIdent && rest[0].End == offset)) &&
		strings.HasPrefix("var", strings.ToLower(prefix))
	if canOfferVar {
		varItem := CompletionItem{
			Label:      "VAR",
			Kind:       CompletionItemKindKeyword,
			Detail:     "Pass parameter by reference",
			SortText:   "0_VAR",
			FilterText: "VAR",
			TextEdit: &TextEdit{
				Range:   doc.RangeForSpan(replaceStart, offset),
				NewText: "VAR ",
			},
			Command: varTriggerSuggestCmd,
		}
		list.Items = append([]CompletionItem{varItem}, list.Items...)
	}
	return list
}

func paramReturnCompletions(doc *docSemantic, offset int, pos paramHeaderPos) CompletionList {
	if doc == nil || !pos.returnArea || pos.rparenStart < 0 || pos.returnColon < 0 {
		return compEmptyList()
	}
	tailToks := compSignificant(compTokens(doc.Raw, pos.rparenStart+1, offset))
	if len(tailToks) == 0 {
		return compEmptyList()
	}
	colonIdx := -1
	for i, tok := range tailToks {
		if tok.Kind == cal.TokColon {
			colonIdx = i
		}
	}
	if colonIdx < 0 {
		return compEmptyList()
	}
	beforeColon := tailToks[:colonIdx]
	if !paramReturnNameValid(beforeColon) {
		return compEmptyList()
	}
	colonTok := tailToks[colonIdx]
	afterColon := tailToks[colonIdx+1:]

	prefix := ""
	prefixStart := offset
	if len(afterColon) == 1 {
		if afterColon[0].Kind != cal.TokIdent || afterColon[0].End != offset {
			return compEmptyList()
		}
		prefix = afterColon[0].Text
		prefixStart = afterColon[0].Start
	} else if len(afterColon) > 1 {
		return compEmptyList()
	}

	lead := ""
	if prefixStart == colonTok.End {
		lead = " "
	}
	lineEnd := varLineEnd(doc.Raw, offset)
	afterLine := doc.Raw[offset:lineEnd]
	hasSemi := strings.HasPrefix(strings.TrimLeft(afterLine, " \t"), ";")
	semi := ";"
	if hasSemi {
		semi = ""
	}

	lowerPrefix := strings.ToLower(prefix)
	items := make([]CompletionItem, 0, len(returnTypeCatalog))
	for _, spec := range returnTypeCatalog {
		if lowerPrefix != "" && !strings.HasPrefix(strings.ToLower(spec.label), lowerPrefix) {
			continue
		}
		newText := lead + spec.insertText + semi
		item := CompletionItem{
			Label:      spec.label,
			Kind:       CompletionItemKindKeyword,
			Detail:     spec.detail,
			SortText:   "0_" + spec.label,
			FilterText: spec.label,
			TextEdit: &TextEdit{
				Range:   doc.RangeForSpan(prefixStart, offset),
				NewText: newText,
			},
		}
		if spec.isSnippet {
			item.InsertTextFormat = InsertTextFormatSnippet
			item.TextEdit.NewText = newText + "$0"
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

func paramReturnNameValid(toks []cal.Token) bool {
	if len(toks) > 0 && toks[0].Kind == cal.TokColon {
		toks = toks[1:]
	}
	switch len(toks) {
	case 0:
		return true
	case 1:
		return toks[0].Kind == cal.TokIdent || toks[0].Kind == cal.TokQuotedIdent
	case 3:
		return (toks[0].Kind == cal.TokIdent || toks[0].Kind == cal.TokQuotedIdent) &&
			toks[1].Kind == cal.TokAt && toks[2].Kind == cal.TokNumber
	default:
		return false
	}
}
