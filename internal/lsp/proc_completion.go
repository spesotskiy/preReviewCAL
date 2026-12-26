package lsp

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"prereviewcal/internal/cal"
)

// procState is the sub-state of a top-level declaration slot in CODE.
type procState int

const (
	// procStateNone is a top-level slot that offers nothing, such as a
	// malformed attribute or a line holding stray tokens.
	procStateNone procState = iota
	// procStateFresh is a line without pending attributes or LOCAL.
	procStateFresh
	// procStateInBracket is an attribute being typed after '['.
	procStateInBracket
	// procStateAfterLocal follows LOCAL on the current line.
	procStateAfterLocal
	// procStateAfterAttrs follows one or more completed attributes.
	procStateAfterAttrs
)

// procZone describes the top-level declaration slot at the cursor.
type procZone struct {
	state       procState
	prefix      string
	replaceFrom int      // start of the span replaced by the chosen item
	attrs       []string // completed attributes waiting for a declaration
	allowVar    bool     // a global VAR section may still start here
}

// procAttrSpec is one NAV 2017 C/AL procedure attribute.
type procAttrSpec struct {
	name       string // attribute name without brackets, used for matching and duplicates
	label      string
	detail     string
	text       string // full insert text including brackets
	snippet    bool
	composable bool // may be combined with other attributes on one procedure
	repeatable bool
}

var procAttrCatalog = []procAttrSpec{
	{name: "Test", label: "[Test]", detail: "Test procedure", text: "[Test]"},
	{name: "HandlerFunctions", label: "[HandlerFunctions(...)]", detail: "Test handler function", text: "[HandlerFunctions('${1:HandlerName}')]$0", snippet: true, composable: true},
	{name: "TransactionModel", label: "[TransactionModel(...)]", detail: "Test transaction model", text: "[TransactionModel(${1|AutoRollback,AutoCommit,None|})]$0", snippet: true, composable: true},
	{name: "TestPermissions", label: "[TestPermissions(...)]", detail: "Test permissions", text: "[TestPermissions(${1|Restrictive,NonRestrictive,Disabled|})]$0", snippet: true, composable: true},
	{name: "MessageHandler", label: "[MessageHandler]", detail: "Message handler", text: "[MessageHandler]"},
	{name: "ConfirmHandler", label: "[ConfirmHandler]", detail: "Confirm handler", text: "[ConfirmHandler]"},
	{name: "StrMenuHandler", label: "[StrMenuHandler]", detail: "String menu handler", text: "[StrMenuHandler]"},
	{name: "PageHandler", label: "[PageHandler]", detail: "Page handler", text: "[PageHandler]"},
	{name: "ModalPageHandler", label: "[ModalPageHandler]", detail: "Modal page handler", text: "[ModalPageHandler]"},
	{name: "ReportHandler", label: "[ReportHandler]", detail: "Report handler", text: "[ReportHandler]"},
	{name: "RequestPageHandler", label: "[RequestPageHandler]", detail: "Request page handler", text: "[RequestPageHandler]"},
	{name: "FilterPageHandler", label: "[FilterPageHandler]", detail: "Filter page handler", text: "[FilterPageHandler]"},
	{name: "HyperlinkHandler", label: "[HyperlinkHandler]", detail: "Hyperlink handler", text: "[HyperlinkHandler]"},
	{name: "SendNotificationHandler", label: "[SendNotificationHandler]", detail: "Send notification handler", text: "[SendNotificationHandler]"},
	{name: "RecallNotificationHandler", label: "[RecallNotificationHandler]", detail: "Recall notification handler", text: "[RecallNotificationHandler]"},
	{name: "SessionSettingsHandler", label: "[SessionSettingsHandler]", detail: "Session settings handler", text: "[SessionSettingsHandler]"},
	{name: "EventSubscriber", label: "[EventSubscriber(...)]", detail: "Event subscriber", text: "[EventSubscriber(${1|Codeunit,Table,Page,Report,XMLport|},${2:ObjectId},${3:EventName},'${4}',${5|false,true|},${6|false,true|})]$0", snippet: true, repeatable: true},
	{name: "Integration", label: "[Integration]", detail: "Integration event publisher", text: "[Integration]"},
	{name: "Integration", label: "[Integration(...)]", detail: "Integration event publisher", text: "[Integration(${1|false,true|},${2|false,true|})]$0", snippet: true},
	{name: "Business", label: "[Business]", detail: "Business event publisher", text: "[Business]"},
	{name: "Business", label: "[Business(...)]", detail: "Business event publisher", text: "[Business(${1|false,true|})]$0", snippet: true},
	{name: "TryFunction", label: "[TryFunction]", detail: "Try function", text: "[TryFunction]", composable: true},
	{name: "ServiceEnabled", label: "[ServiceEnabled]", detail: "Service-enabled procedure", text: "[ServiceEnabled]"},
}

// procHandlerSig is the standard NAV 2017 signature of a handler procedure.
type procHandlerSig struct {
	name   string // default procedure name
	params string // parameter list and optional return type inserted after @ID
}

var procHandlerSigs = map[string]procHandlerSig{
	"messagehandler":            {"HandleMessage", "(Message@1000 : Text[1024])"},
	"confirmhandler":            {"HandleConfirm", "(Question@1000 : Text[1024];VAR Reply@1001 : Boolean)"},
	"strmenuhandler":            {"HandleStrMenu", "(Options@1000 : Text[1024];VAR Choice@1001 : Integer;Instruction@1002 : Text[1024])"},
	"hyperlinkhandler":          {"HandleHyperlink", "(Message@1000 : Text[1024])"},
	"sendnotificationhandler":   {"HandleSendNotification", "(VAR TheNotification@1000 : Notification) : Boolean"},
	"recallnotificationhandler": {"HandleRecallNotification", "(VAR TheNotification@1000 : Notification) : Boolean"},
}

// procDeclChars marks text that cannot appear in a plain declaration prefix.
const procDeclChars = ":@;()=.'\"{},/[]"

// procScan is the top-level structure of a CODE section up to the cursor.
type procScan struct {
	inBody    bool // inside a procedure header or body, or the Documentation block
	sawVar    bool // global VAR keyword seen before the cursor
	sawProc   bool // PROCEDURE or EVENT seen before the cursor
	globalVar bool // the cursor may still be inside the global VAR section
	varStart  int  // byte offset of the global VAR keyword, or -1
	attrs     []string
	localSeen bool
	openAttr  int // index into the scanned tokens of an unclosed attribute '[', or -1
}

// procScanTop walks the significant tokens of CODE up to the cursor. Procedure
// bodies, headers and the Documentation block are tracked so that only the
// top-level slot between declarations is reported as inside the zone.
func procScanTop(toks []cal.Token) procScan {
	res := procScan{openAttr: -1, varStart: -1}
	var (
		blockDepth     int
		parenDepth     int
		bracketDepth   int
		inProc         bool
		docSeen        bool
		sawVar         bool
		sawProc        bool
		colonSinceSemi bool
		groupIsAttr    bool
		groupNameOpen  bool
		groupName      string
	)
	for i, tok := range toks {
		if bracketDepth > 0 {
			switch tok.Kind {
			case cal.TokLBracket:
				bracketDepth++
				groupNameOpen = false
			case cal.TokRBracket:
				bracketDepth--
				if bracketDepth == 0 {
					if groupIsAttr && groupName != "" {
						res.attrs = append(res.attrs, groupName)
					}
					groupIsAttr = false
					res.openAttr = -1
				}
			case cal.TokIdent, cal.TokQuotedIdent:
				if groupNameOpen {
					groupName = tok.IdentName()
					groupNameOpen = false
				}
			default:
				groupNameOpen = false
			}
			continue
		}
		if parenDepth > 0 {
			switch tok.Kind {
			case cal.TokLParen:
				parenDepth++
			case cal.TokRParen:
				parenDepth--
			}
			continue
		}

		topLevel := blockDepth == 0 && !inProc && !docSeen
		switch tok.Kind {
		case cal.TokLParen:
			parenDepth++
			continue
		case cal.TokLBracket:
			// "[" inside a global VAR declaration (after a colon) is an array
			// bound, not an attribute.
			groupIsAttr = topLevel && !(sawVar && !sawProc && colonSinceSemi)
			bracketDepth = 1
			groupNameOpen = groupIsAttr
			groupName = ""
			if groupIsAttr {
				res.openAttr = i
			}
			continue
		case cal.TokSemi:
			colonSinceSemi = false
			if blockDepth == 0 {
				res.attrs = nil
				res.localSeen = false
			}
			continue
		case cal.TokColon:
			colonSinceSemi = true
		}

		if tok.Kind != cal.TokIdent {
			if topLevel {
				res.attrs = nil
				res.localSeen = false
			}
			continue
		}
		if i > 0 && (toks[i-1].Kind == cal.TokDot || toks[i-1].Kind == cal.TokScope) {
			continue
		}
		upper := strings.ToUpper(tok.Text)
		if upper == "LOCAL" && topLevel {
			res.localSeen = true
			continue
		}
		if topLevel {
			res.attrs = nil
			res.localSeen = false
		}
		switch upper {
		case "PROCEDURE":
			inProc, sawProc, colonSinceSemi = true, true, false
			blockDepth = 0
		case "EVENT":
			if blockDepth == 0 {
				inProc, sawProc, colonSinceSemi = true, true, false
			}
		case "VAR":
			if topLevel && !sawProc {
				sawVar = true
				res.varStart = tok.Start
				colonSinceSemi = false
			}
		case "BEGIN":
			if inProc {
				blockDepth++
			} else if blockDepth == 0 {
				docSeen = true
			}
		case "CASE":
			if blockDepth > 0 {
				blockDepth++
			}
		case "END":
			if blockDepth > 0 {
				blockDepth--
				if blockDepth == 0 {
					inProc = false
				}
			}
		}
	}

	res.sawVar = sawVar
	res.sawProc = sawProc
	res.globalVar = sawVar && !sawProc && !docSeen
	res.inBody = inProc || blockDepth > 0 || docSeen || parenDepth > 0 ||
		(bracketDepth > 0 && res.openAttr < 0)
	return res
}

// procDetectTopLevel reports whether offset sits in the top-level declaration
// slot of a CODE section: outside procedure headers and bodies, before the
// Documentation block, and not inside a global VAR declaration list.
// allSig holds the significant tokens from the start of CODE up to offset.
func procDetectTopLevel(doc *docSemantic, offset, regionEnd int, allSig []cal.Token) (procZone, bool) {
	toks := allSig
	prefix := ""
	replaceFrom := offset
	if n := len(allSig); n > 0 && allSig[n-1].Kind == cal.TokIdent && allSig[n-1].End == offset {
		prefix = allSig[n-1].Text
		replaceFrom = allSig[n-1].Start
		toks = allSig[:n-1]
	}

	sc := procScanTop(toks)
	if sc.inBody {
		return procZone{}, false
	}
	lineStart := procLineStart(doc.Raw, offset)
	if sc.globalVar {
		if procVarBelow(doc.Raw, offset, regionEnd) || !procVarLineZone(doc.Raw, offset, lineStart, sc.varStart) {
			return procZone{}, false
		}
	}

	zone := procZone{
		state:       procStateFresh,
		prefix:      prefix,
		replaceFrom: replaceFrom,
		attrs:       sc.attrs,
		allowVar:    !sc.sawVar && !sc.sawProc,
	}
	switch {
	case !procLineShapeOK(toks, lineStart):
		zone.state = procStateNone
	case sc.openAttr >= 0:
		zone.state = procStateInBracket
		if len(toks) != sc.openAttr+1 {
			// Anything typed after '[' other than the attribute name prefix
			// (for example arguments) gets no completions.
			zone.state = procStateNone
		} else {
			zone.replaceFrom = toks[sc.openAttr].Start
		}
	case sc.localSeen:
		zone.state = procStateAfterLocal
	case len(sc.attrs) > 0:
		zone.state = procStateAfterAttrs
	}
	return zone, true
}

// procTopLevelTriggerAllowed decides whether a "[" trigger character may open
// completion at offset. It is allowed only in the top-level declaration slot.
func procTopLevelTriggerAllowed(doc *docSemantic, offset int) bool {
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
	regionStart := doc.Obj.Code.StartOffset
	if paramDetectHeader(doc, offset, regionStart, false).inHeader {
		return false
	}
	tokens := compTokens(doc.Raw, regionStart, offset)
	if compBlockedAtCursor(tokens, offset) {
		return false
	}
	zone, ok := procDetectTopLevel(doc, offset, sec.BodyEnd, compSignificant(tokens))
	return ok && zone.state != procStateNone
}

// procCompletions builds the declaration items for the top-level slot.
func procCompletions(doc *docSemantic, offset, regionStart, regionEnd int, zone procZone) CompletionList {
	if zone.state == procStateNone {
		return compEmptyList()
	}
	nextID := procNextID(doc, regionStart, regionEnd)
	from, to := zone.replaceFrom, offset
	prefix := zone.prefix
	items := make([]CompletionItem, 0, len(procAttrCatalog)+8)

	switch zone.state {
	case procStateInBracket:
		if offset < len(doc.Raw) && doc.Raw[offset] == ']' {
			// Consume the auto-closed ']' so accepting "[Test]" does not leave "]]".
			to = offset + 1
		}
		for i, spec := range procAttrCatalog {
			if !procAttrAvailable(spec, zone.attrs) || !procAttrMatch(spec.name, prefix) {
				continue
			}
			sortText := procSortKey("2", i)
			if spec.composable && len(zone.attrs) > 0 {
				sortText = procSortKey("0", i)
			}
			items = append(items, procAttrItem(doc, spec, "["+spec.name, sortText, from, to, ""))
		}

	case procStateAfterLocal:
		if compMatchPrefix("PROCEDURE", prefix) {
			items = append(items, procTemplateItem(doc, "PROCEDURE", zone.attrs, nextID, from, to, "", "10"))
		}

	case procStateAfterAttrs:
		lead := ""
		if from > 0 && doc.Raw[from-1] == ']' {
			lead = " "
		}
		localProcSort, procSort := "10", "11"
		if !procHasEventLikeAttr(zone.attrs) {
			localProcSort, procSort = "11", "10"
		}
		if compMatchPrefix("LOCAL PROCEDURE", prefix) {
			items = append(items, procTemplateItem(doc, "LOCAL PROCEDURE", zone.attrs, nextID, from, to, lead, localProcSort))
		}
		if compMatchPrefix("PROCEDURE", prefix) {
			items = append(items, procTemplateItem(doc, "PROCEDURE", zone.attrs, nextID, from, to, lead, procSort))
		}
		if compMatchPrefix("LOCAL", prefix) {
			items = append(items, procLocalItem(doc, from, to, lead, "12"))
		}
		for i, spec := range procAttrCatalog {
			if !spec.composable || !procAttrAvailable(spec, zone.attrs) || !procAttrMatch(spec.name, prefix) {
				continue
			}
			items = append(items, procAttrItem(doc, spec, spec.name, procSortKey("2", i), from, to, lead))
		}

	case procStateFresh:
		if zone.allowVar && compMatchPrefix("VAR", prefix) {
			items = append(items, CompletionItem{
				Label:      "VAR",
				Kind:       CompletionItemKindKeyword,
				Detail:     "Global variables section",
				SortText:   "13",
				FilterText: "VAR",
				TextEdit:   &TextEdit{Range: doc.RangeForSpan(from, to), NewText: "VAR"},
			})
		}
		if compMatchPrefix("LOCAL PROCEDURE", prefix) {
			items = append(items, procTemplateItem(doc, "LOCAL PROCEDURE", nil, nextID, from, to, "", "10"))
		}
		if compMatchPrefix("PROCEDURE", prefix) {
			items = append(items, procTemplateItem(doc, "PROCEDURE", nil, nextID, from, to, "", "11"))
		}
		if compMatchPrefix("LOCAL", prefix) {
			items = append(items, procLocalItem(doc, from, to, "", "12"))
		}
		for i, spec := range procAttrCatalog {
			if !procAttrMatch(spec.name, prefix) {
				continue
			}
			items = append(items, procAttrItem(doc, spec, spec.name, procSortKey("2", i), from, to, ""))
		}
		if compMatchPrefix("EVENT", prefix) {
			items = append(items, CompletionItem{
				Label:            "EVENT",
				Kind:             CompletionItemKindSnippet,
				Detail:           "Event declaration",
				SortText:         "9",
				FilterText:       "EVENT",
				InsertTextFormat: InsertTextFormatSnippet,
				TextEdit: &TextEdit{
					Range:   doc.RangeForSpan(from, to),
					NewText: "EVENT ${1:VarName}@1000::${2:EventName}@1($3);$0",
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
	return CompletionList{Items: items}
}

// procTemplateItem offers a procedure header only. The body is added by
// on-type formatting when the user presses Enter.
func procTemplateItem(doc *docSemantic, keyword string, attrs []string, nextID, from, to int, lead, sortText string) CompletionItem {
	return CompletionItem{
		Label:            keyword,
		Kind:             CompletionItemKindSnippet,
		Detail:           "Procedure header",
		SortText:         sortText,
		FilterText:       keyword,
		InsertTextFormat: InsertTextFormatSnippet,
		TextEdit: &TextEdit{
			Range:   doc.RangeForSpan(from, to),
			NewText: lead + procTemplate(keyword, attrs, nextID),
		},
	}
}

// procTemplate returns the header-only snippet for a procedure keyword. When
// any pending attribute is a handler with a standard NAV signature, the most
// recent matching handler signature is pre-filled.
func procTemplate(keyword string, attrs []string, nextID int) string {
	name, params := "NewProc", "($2)"
	for i := len(attrs) - 1; i >= 0; i-- {
		if sig, ok := procHandlerSigs[strings.ToLower(attrs[i])]; ok {
			name, params = sig.name, sig.params
			break
		}
	}
	return fmt.Sprintf("%s ${1:%s}@%d%s;$0", keyword, name, nextID, params)
}

func procLocalItem(doc *docSemantic, from, to int, lead, sortText string) CompletionItem {
	return CompletionItem{
		Label:      "LOCAL",
		Kind:       CompletionItemKindKeyword,
		Detail:     "Local procedure modifier",
		SortText:   sortText,
		FilterText: "LOCAL",
		TextEdit:   &TextEdit{Range: doc.RangeForSpan(from, to), NewText: lead + "LOCAL "},
		Command:    varTriggerSuggestCmd,
	}
}

func procAttrItem(doc *docSemantic, spec procAttrSpec, filter, sortText string, from, to int, lead string) CompletionItem {
	item := CompletionItem{
		Label:      spec.label,
		Kind:       CompletionItemKindSnippet,
		Detail:     spec.detail,
		SortText:   sortText,
		FilterText: filter,
		TextEdit:   &TextEdit{Range: doc.RangeForSpan(from, to), NewText: lead + spec.text},
	}
	if spec.snippet {
		item.InsertTextFormat = InsertTextFormatSnippet
	}
	return item
}

func procSortKey(group string, index int) string {
	return fmt.Sprintf("%s%02d", group, index)
}

func procAttrAvailable(spec procAttrSpec, present []string) bool {
	if spec.repeatable {
		return true
	}
	for _, name := range present {
		if strings.EqualFold(name, spec.name) {
			return false
		}
	}
	return true
}

func procHasEventLikeAttr(attrs []string) bool {
	for _, a := range attrs {
		if procAttrEventLike(a) {
			return true
		}
	}
	return false
}

func procAttrEventLike(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	switch lower {
	case "eventsubscriber", "integration", "business":
		return true
	}
	return strings.HasSuffix(lower, "handler")
}

// procAttrMatch accepts attribute names that contain the typed characters in
// order, so "test" matches [Test], "msg" matches [MessageHandler] and "sub"
// matches [EventSubscriber(...)].
func procAttrMatch(name, prefix string) bool {
	if prefix == "" {
		return true
	}
	return procSubsequence(strings.ToLower(name), strings.ToLower(prefix))
}

func procSubsequence(text, pattern string) bool {
	i := 0
	for j := 0; j < len(text) && i < len(pattern); j++ {
		if text[j] == pattern[i] {
			i++
		}
	}
	return i == len(pattern)
}

// procNextID returns the next free procedure @ID of CODE: the largest ID of
// any non-EVENT procedure plus one, and at least 1. It mirrors the numbering
// used by the csideIDProcFixes quick fix and tolerates incomplete declarations.
func procNextID(doc *docSemantic, regionStart, regionEnd int) int {
	toks := compSignificant(compTokens(doc.Raw, regionStart, regionEnd))
	maxID := 0
	for i := 0; i+3 < len(toks); i++ {
		if !toks[i].IsWord("PROCEDURE") {
			continue
		}
		if (toks[i+1].Kind != cal.TokIdent && toks[i+1].Kind != cal.TokQuotedIdent) ||
			toks[i+2].Kind != cal.TokAt || toks[i+3].Kind != cal.TokNumber {
			continue
		}
		if id, err := strconv.Atoi(toks[i+3].Text); err == nil && id > maxID {
			maxID = id
		}
	}
	return maxID + 1
}

// procVarBelow reports whether a global variable declaration follows the cursor
// before the next procedure or BEGIN. The rest of the word under the cursor is
// skipped first so that it is not mistaken for a declaration.
func procVarBelow(raw string, offset, regionEnd int) bool {
	const lookahead = 512
	i := offset
	for i < regionEnd && i < len(raw) && compIsIdentPartByte(raw[i]) {
		i++
	}
	end := i + lookahead
	if end > regionEnd {
		end = regionEnd
	}
	toks := compSignificant(compTokens(raw, i, end))
	if len(toks) == 0 {
		return false
	}
	t := toks[0]
	if t.Kind != cal.TokIdent && t.Kind != cal.TokQuotedIdent {
		return false
	}
	switch strings.ToUpper(t.Text) {
	case "PROCEDURE", "LOCAL", "EVENT", "BEGIN", "END", "VAR":
		return false
	}
	return true
}

// procVarLineZone reports whether the cursor line, positioned after the global
// VAR keyword, is a declaration slot rather than a variable declaration line.
// Dedented lines and attribute lines qualify; a deeper-indented line qualifies
// only when it starts with an attribute or LOCAL/PROCEDURE/EVENT.
func procVarLineZone(raw string, offset, lineStart, varStart int) bool {
	line := raw[lineStart:offset]
	trimmed := strings.TrimLeft(line, " \t")
	if strings.HasPrefix(trimmed, "[") {
		return true
	}
	if strings.ContainsAny(trimmed, procDeclChars) {
		return false
	}
	if len(line)-len(trimmed) <= procIndentWidth(raw, procLineStart(raw, varStart)) {
		return true
	}
	switch strings.ToUpper(varLeadingIdent(trimmed)) {
	case "LOCAL", "PROCEDURE", "EVENT":
		return true
	}
	return false
}

// procLineShapeOK reports whether the tokens on the cursor line, excluding the
// prefix being typed, are only LOCAL and bracketed attributes.
func procLineShapeOK(toks []cal.Token, lineStart int) bool {
	depth := 0
	for _, t := range toks {
		if t.Start < lineStart {
			continue
		}
		switch t.Kind {
		case cal.TokLBracket:
			depth++
			continue
		case cal.TokRBracket:
			if depth > 0 {
				depth--
			}
			continue
		}
		if depth > 0 {
			continue
		}
		if t.IsWord("LOCAL") {
			continue
		}
		return false
	}
	return true
}

func procLineStart(raw string, pos int) int {
	if pos > len(raw) {
		pos = len(raw)
	}
	return strings.LastIndexByte(raw[:pos], '\n') + 1
}

func procIndentWidth(raw string, lineStart int) int {
	n := 0
	for i := lineStart; i < len(raw) && (raw[i] == ' ' || raw[i] == '\t'); i++ {
		n++
	}
	return n
}
