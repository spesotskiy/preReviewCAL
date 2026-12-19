package lsp

import (
	"fmt"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"prereviewcal/internal/config"
)

// csideTemplateCompletions returns NAV 2017 object skeleton snippets for
// empty/new files and standard trigger snippets inside existing objects.
// The orchestrator wires this into completion handling; it is not yet
// called from completion.go.
func csideTemplateCompletions(doc *docSemantic, offset int, cfg *config.Config) []CompletionItem {
	if doc == nil {
		return nil
	}
	if cfg == nil {
		cfg = config.Default()
	}
	if offset < 0 {
		offset = 0
	}
	if offset > len(doc.Raw) {
		offset = len(doc.Raw)
	}
	if doc.Obj == nil {
		return csideTplObjectCompletions(doc, offset, cfg)
	}
	return csideTplTriggerCompletions(doc, offset, cfg)
}

func csideTplLineEnding(cfg *config.Config) string {
	if cfg != nil && strings.EqualFold(strings.TrimSpace(cfg.LineEnding), "lf") {
		return "\n"
	}
	return "\r\n"
}

func csideTplObjectID(cfg *config.Config, objType string) int {
	lo, _ := cfg.Uniqueness.RangeFor(objType)
	if lo <= 0 {
		return 50000
	}
	return lo
}

func csideTplLineStart(raw string, offset int) int {
	if offset <= 0 {
		return 0
	}
	if offset > len(raw) {
		offset = len(raw)
	}
	idx := strings.LastIndexByte(raw[:offset], '\n')
	return idx + 1
}

func csideTplRange(doc *docSemantic, start, end int) Range {
	if doc != nil && doc.Conv != nil {
		return doc.RangeForSpan(start, end)
	}
	// Fallback when no Converter is bound: compute positions from Raw.
	pos := func(off int) Position {
		if off < 0 {
			off = 0
		}
		if doc != nil && off > len(doc.Raw) {
			off = len(doc.Raw)
		}
		raw := ""
		enc := PositionEncodingUTF16
		if doc != nil {
			raw = doc.Raw
			if doc.Encoding != "" {
				enc = doc.Encoding
			}
		}
		line := strings.Count(raw[:off], "\n")
		ls := strings.LastIndexByte(raw[:off], '\n') + 1
		seg := raw[ls:off]
		col := len(seg)
		if enc != PositionEncodingUTF8 {
			col = len(utf16.Encode([]rune(seg)))
		}
		return Position{Line: line, Character: col}
	}
	return Range{Start: pos(start), End: pos(end)}
}

func csideTplObjectMatch(label, objType, prefix string) bool {
	lp := strings.ToLower(strings.Join(strings.Fields(prefix), " "))
	if lp == "" {
		return true
	}
	ll := strings.ToLower(label)
	lt := strings.ToLower(objType)
	if strings.HasPrefix(ll, lp) || strings.HasPrefix(lt, lp) {
		return true
	}
	parts := strings.Fields(lp)
	if len(parts) >= 2 && strings.HasPrefix("object", parts[0]) {
		rest := strings.Join(parts[1:], " ")
		if strings.HasPrefix(lt, rest) || strings.HasPrefix(lt, parts[1]) {
			return true
		}
	}
	return false
}

type csideTplObjectSpec struct {
	objType string
	label   string
	detail  string
	build   func(le string, id int) string
}

func csideTplObjectSpecs() []csideTplObjectSpec {
	return []csideTplObjectSpec{
		{"Table", "OBJECT Table", "New Table object", csideTplTableTemplate},
		{"Page", "OBJECT Page", "New Page object", csideTplPageTemplate},
		{"Codeunit", "OBJECT Codeunit", "New Codeunit object", csideTplCodeunitTemplate},
		{"Report", "OBJECT Report", "New Report object", csideTplReportTemplate},
		{"XMLport", "OBJECT XMLport", "New XMLport object", csideTplXMLportTemplate},
		{"Query", "OBJECT Query", "New Query object", csideTplQueryTemplate},
	}
}

func csideTplObjectCompletions(doc *docSemantic, offset int, cfg *config.Config) []CompletionItem {
	raw := doc.Raw
	before := raw[:offset]
	le := csideTplLineEnding(cfg)

	var prefix string
	var replStart int
	if strings.TrimSpace(before) == "" {
		prefix = ""
		replStart = offset
	} else {
		ls := csideTplLineStart(raw, offset)
		if strings.TrimSpace(raw[:ls]) != "" {
			return nil
		}
		linePrefix := raw[ls:offset]
		leading := len(linePrefix) - len(strings.TrimLeft(linePrefix, " \t"))
		replStart = ls + leading
		prefix = strings.TrimSpace(linePrefix)
	}

	var items []CompletionItem
	for _, spec := range csideTplObjectSpecs() {
		if !csideTplObjectMatch(spec.label, spec.objType, prefix) {
			continue
		}
		snippet := spec.build(le, csideTplObjectID(cfg, spec.objType))
		items = append(items, CompletionItem{
			Label:            spec.label,
			Kind:             CompletionItemKindSnippet,
			Detail:           spec.detail,
			FilterText:       spec.label,
			InsertText:       snippet,
			InsertTextFormat: InsertTextFormatSnippet,
			TextEdit: &TextEdit{
				Range:   csideTplRange(doc, replStart, offset),
				NewText: snippet,
			},
		})
	}
	if len(items) == 0 {
		return nil
	}
	return items
}

func csideTplJoin(le string, lines ...string) string {
	return strings.Join(lines, le)
}

func csideTplObjectProperties(le string) []string {
	return []string{
		"  OBJECT-PROPERTIES",
		"  {",
		"    Date=01.01.26;",
		"    Time=12:00:00;",
		"    Modified=Yes;",
		"    Version List=TEST;",
		"  }",
	}
}

func csideTplTableTemplate(le string, id int) string {
	lines := []string{fmt.Sprintf("OBJECT Table ${1:%d} ${2:MyTable}", id), "{"}
	lines = append(lines, csideTplObjectProperties(le)...)
	lines = append(lines,
		"  PROPERTIES",
		"  {",
		"  }",
		"  FIELDS",
		"  {",
		"    { 1 ; ;Entry No. ;Integer }",
		"  }",
		"  KEYS",
		"  {",
		"    { ;Entry No. ;Clustered=Yes }",
		"  }",
		"  FIELDGROUPS",
		"  {",
		"  }",
		"  CODE",
		"  {",
		"    BEGIN",
		"    END.",
		"  }",
		"}",
	)
	return csideTplJoin(le, lines...)
}

func csideTplPageTemplate(le string, id int) string {
	lines := []string{fmt.Sprintf("OBJECT Page ${1:%d} ${2:MyPage}", id), "{"}
	lines = append(lines, csideTplObjectProperties(le)...)
	lines = append(lines,
		"  PROPERTIES",
		"  {",
		"    SourceTable=Table${3:18};",
		"  }",
		"  CONTROLS",
		"  {",
		"  }",
		"  CODE",
		"  {",
		"    BEGIN",
		"    END.",
		"  }",
		"}",
	)
	return csideTplJoin(le, lines...)
}

func csideTplCodeunitTemplate(le string, id int) string {
	lines := []string{fmt.Sprintf("OBJECT Codeunit ${1:%d} ${2:MyCodeunit}", id), "{"}
	lines = append(lines, csideTplObjectProperties(le)...)
	lines = append(lines,
		"  PROPERTIES",
		"  {",
		"    OnRun=BEGIN",
		"      $0",
		"    END;",
		"  }",
		"  CODE",
		"  {",
		"    BEGIN",
		"    END.",
		"  }",
		"}",
	)
	return csideTplJoin(le, lines...)
}

func csideTplReportTemplate(le string, id int) string {
	lines := []string{fmt.Sprintf("OBJECT Report ${1:%d} ${2:MyReport}", id), "{"}
	lines = append(lines, csideTplObjectProperties(le)...)
	lines = append(lines,
		"  PROPERTIES",
		"  {",
		"  }",
		"  DATASET",
		"  {",
		"    { 1000 ; ;MyDataItem ;DataItem ;DataItemTable=Table18 }",
		"  }",
		"  REQUESTPAGE",
		"  {",
		"    PROPERTIES",
		"    {",
		"    }",
		"    CONTROLS",
		"    {",
		"    }",
		"  }",
		"  CODE",
		"  {",
		"    BEGIN",
		"    END.",
		"  }",
		"}",
	)
	return csideTplJoin(le, lines...)
}

func csideTplXMLportTemplate(le string, id int) string {
	lines := []string{fmt.Sprintf("OBJECT XMLport ${1:%d} ${2:MyXMLport}", id), "{"}
	lines = append(lines, csideTplObjectProperties(le)...)
	lines = append(lines,
		"  PROPERTIES",
		"  {",
		"  }",
		"  ELEMENTS",
		"  {",
		"    { [{11111111-1111-1111-1111-111111111111}] ; ;Root ;Element ;Text }",
		"  }",
		"  CODE",
		"  {",
		"    BEGIN",
		"    END.",
		"  }",
		"}",
	)
	return csideTplJoin(le, lines...)
}

func csideTplQueryTemplate(le string, id int) string {
	lines := []string{fmt.Sprintf("OBJECT Query ${1:%d} ${2:MyQuery}", id), "{"}
	lines = append(lines, csideTplObjectProperties(le)...)
	lines = append(lines,
		"  PROPERTIES",
		"  {",
		"  }",
		"  ELEMENTS",
		"  {",
		"  }",
		"  CODE",
		"  {",
		"    BEGIN",
		"    END.",
		"  }",
		"}",
	)
	return csideTplJoin(le, lines...)
}

// --- Trigger templates ---

type csideTplFrame struct {
	isProps bool
	start   int
	semis   int
	lastSep int
	hasEq   bool
}

type csideTplCtx struct {
	blocked     bool
	afterAssign bool
	inProps     bool
	hasEntry    bool
	entryStart  int
	entrySemis  int
	entryEnd    int
	entryKind   string
	secName     string
	secStart    int
	secEnd      int
}

func csideTplIsPropsWordAt(raw string, pos int) bool {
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
	return !(r == '_' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9'))
}

func csideTplMatchingBrace(raw string, start int) int {
	depth := 0
	bracketDepth := 0
	i := start
	for i < len(raw) {
		ch := raw[i]
		if ch == '\'' {
			i++
			for i < len(raw) {
				if raw[i] == '\'' {
					if i+1 < len(raw) && raw[i+1] == '\'' {
						i += 2
						continue
					}
					break
				}
				if raw[i] == '\n' {
					break
				}
				i++
			}
			continue
		}
		if ch == '"' {
			i++
			for i < len(raw) {
				if raw[i] == '"' {
					if i+1 < len(raw) && raw[i+1] == '"' {
						i += 2
						continue
					}
					break
				}
				if raw[i] == '\n' {
					break
				}
				i++
			}
			continue
		}
		if ch == '/' && i+1 < len(raw) && raw[i+1] == '/' {
			for i < len(raw) && raw[i] != '\n' && raw[i] != '\r' {
				i++
			}
			continue
		}
		switch ch {
		case '[':
			bracketDepth++
		case ']':
			if bracketDepth > 0 {
				bracketDepth--
			}
		case '{':
			if bracketDepth == 0 {
				depth++
			}
		case '}':
			if bracketDepth == 0 {
				depth--
				if depth == 0 {
					return i + 1
				}
			}
		}
		i++
	}
	return len(raw)
}

func csideTplScanCtx(doc *docSemantic, secName string, secStart, secEnd, offset int) csideTplCtx {
	raw := doc.Raw
	ctx := csideTplCtx{secName: secName, secStart: secStart, secEnd: secEnd, entryStart: -1, entryEnd: secEnd}

	trigEndByStart := make(map[int]int)
	if doc.Obj != nil {
		for _, tr := range doc.Obj.Triggers {
			trigEndByStart[tr.StartOffset] = tr.EndOffset
		}
	}

	var stack []csideTplFrame
	globalHasEq := false
	inSingle := false
	inDouble := false
	inLineComment := false
	bracketDepth := 0

	setEq := func() {
		if len(stack) > 0 {
			stack[len(stack)-1].hasEq = true
		} else {
			globalHasEq = true
		}
	}
	resetSep := func(pos int) {
		if len(stack) > 0 {
			stack[len(stack)-1].lastSep = pos
			stack[len(stack)-1].hasEq = false
		} else {
			globalHasEq = false
		}
	}

	for i := secStart; i < offset; {
		if inLineComment {
			if raw[i] == '\n' {
				inLineComment = false
			}
			i++
			continue
		}
		if inSingle {
			if raw[i] == '\'' {
				if i+1 < offset && raw[i+1] == '\'' {
					i += 2
					continue
				}
				inSingle = false
			}
			i++
			continue
		}
		if inDouble {
			if raw[i] == '"' {
				if i+1 < offset && raw[i+1] == '"' {
					i += 2
					continue
				}
				inDouble = false
			}
			i++
			continue
		}
		if bracketDepth == 0 {
			if end, ok := trigEndByStart[i]; ok && end > i {
				jump := end
				if jump > offset {
					jump = offset
				}
				// Treat a completed trigger as a finished property segment.
				resetSep(jump)
				i = end
				continue
			}
		}
		ch := raw[i]
		switch {
		case ch == '/' && bracketDepth == 0 && i+1 < offset && raw[i+1] == '/':
			inLineComment = true
			i += 2
			continue
		case ch == '\'':
			inSingle = true
		case ch == '"':
			inDouble = true
		case ch == '[':
			bracketDepth++
		case ch == ']':
			if bracketDepth > 0 {
				bracketDepth--
			}
		case ch == '{' && bracketDepth == 0:
			stack = append(stack, csideTplFrame{isProps: csideTplIsPropsWordAt(raw, i+1), start: i, lastSep: i + 1})
		case ch == '}' && bracketDepth == 0:
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
			resetSep(i + 1)
		case ch == ';' && bracketDepth == 0:
			if len(stack) > 0 {
				stack[len(stack)-1].semis++
			}
			resetSep(i + 1)
		case ch == '=' && bracketDepth == 0:
			setEq()
		}
		i++
	}

	ctx.blocked = inLineComment || inSingle || inDouble || bracketDepth > 0
	if len(stack) > 0 {
		ctx.afterAssign = stack[len(stack)-1].hasEq
		ctx.inProps = stack[len(stack)-1].isProps
	} else {
		ctx.afterAssign = globalHasEq
	}
	// Deepest non-PROPERTIES frame is the enclosing entry, if any.
	for k := len(stack) - 1; k >= 0; k-- {
		if !stack[k].isProps {
			ctx.hasEntry = true
			ctx.entryStart = stack[k].start
			ctx.entrySemis = stack[k].semis
			break
		}
	}
	if ctx.hasEntry {
		ctx.entryEnd = csideTplMatchingBrace(raw, ctx.entryStart)
		if ctx.entryEnd > len(raw) {
			ctx.entryEnd = len(raw)
		}
		ctx.entryKind = csideTplEntryKind(raw, ctx.entryStart, offset)
	}
	return ctx
}

func csideTplEntryKind(raw string, entryStart, offset int) string {
	if entryStart < 0 || entryStart+1 > len(raw) {
		return ""
	}
	end := offset
	if end > len(raw) {
		end = len(raw)
	}
	text := raw[entryStart+1 : end]
	if idx := strings.IndexByte(text, '{'); idx >= 0 {
		text = text[:idx]
	}
	parts := strings.Split(text, ";")
	if len(parts) > 3 {
		kind := strings.TrimSpace(parts[3])
		kind = strings.Trim(kind, "\"")
		return kind
	}
	return ""
}

func csideTplDeclaredTriggers(raw string, start, end int) map[string]bool {
	out := make(map[string]bool)
	if start < 0 {
		start = 0
	}
	if end > len(raw) {
		end = len(raw)
	}
	i := start
	for i < end {
		ch := raw[i]
		if ch == '\'' {
			i++
			for i < end {
				if raw[i] == '\'' {
					if i+1 < end && raw[i+1] == '\'' {
						i += 2
						continue
					}
					break
				}
				if raw[i] == '\n' {
					break
				}
				i++
			}
			continue
		}
		if ch == '"' {
			i++
			for i < end && raw[i] != '"' && raw[i] != '\n' {
				i++
			}
			continue
		}
		if ch == '/' && i+1 < end && raw[i+1] == '/' {
			for i < end && raw[i] != '\n' && raw[i] != '\r' {
				i++
			}
			continue
		}
		if ch == '[' {
			depth := 0
			for i < end {
				if raw[i] == '[' {
					depth++
				} else if raw[i] == ']' {
					depth--
					i++
					if depth == 0 {
						break
					}
					continue
				}
				i++
			}
			continue
		}
		if (ch >= 'A' && ch <= 'Z') || (ch >= 'a' && ch <= 'z') || ch == '_' {
			if i > start {
				prev := raw[i-1]
				if (prev >= 'A' && prev <= 'Z') || (prev >= 'a' && prev <= 'z') || (prev >= '0' && prev <= '9') || prev == '_' {
					i++
					continue
				}
			}
			j := i + 1
			for j < end {
				c := raw[j]
				if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' {
					j++
					continue
				}
				break
			}
			name := raw[i:j]
			if len(name) >= 3 && strings.EqualFold(name[:2], "On") {
				k := j
				for k < end && (raw[k] == ' ' || raw[k] == '\t') {
					k++
				}
				if k < end && raw[k] == '=' {
					out[strings.ToLower(name)] = true
				}
			}
			i = j
			continue
		}
		i++
	}
	return out
}

func csideTplCandidates(objType, secName string) []string {
	ot := strings.ToLower(strings.TrimSpace(objType))
	switch strings.ToUpper(secName) {
	case "PROPERTIES":
		switch ot {
		case "codeunit":
			return []string{"OnRun"}
		case "table":
			return []string{"OnInsert", "OnModify", "OnDelete", "OnRename"}
		case "page":
			return []string{"OnInit", "OnOpenPage", "OnClosePage", "OnFindRecord", "OnNextRecord", "OnAfterGetRecord", "OnAfterGetCurrRecord", "OnNewRecord", "OnInsertRecord", "OnModifyRecord", "OnDeleteRecord", "OnQueryClosePage"}
		case "report":
			return []string{"OnInitReport", "OnPreReport", "OnPostReport"}
		}
	case "FIELDS":
		if ot == "table" {
			return []string{"OnValidate", "OnLookup"}
		}
	case "CONTROLS":
		if ot == "page" {
			return []string{"OnValidate", "OnLookup", "OnDrillDown", "OnAssistEdit", "OnAction"}
		}
	case "DATASET":
		if ot == "report" {
			return []string{"OnPreDataItem", "OnAfterGetRecord", "OnPostDataItem"}
		}
	}
	return nil
}

func csideTplIdentPrefix(raw string, offset int) string {
	start := offset
	for start > 0 {
		r, size := utf8.DecodeLastRuneInString(raw[:start])
		if r == '_' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			start -= size
			continue
		}
		break
	}
	return raw[start:offset]
}

func csideTplTriggerCompletions(doc *docSemantic, offset int, cfg *config.Config) []CompletionItem {
	obj := doc.Obj
	if obj == nil {
		return nil
	}
	// Inside an existing trigger body: no trigger templates.
	for _, tr := range obj.Triggers {
		if tr.StartOffset <= offset && offset < tr.EndOffset {
			return nil
		}
	}
	var secStart, secEnd int
	var secName string
	found := false
	for _, sec := range obj.Sections {
		if sec.BodyStart <= offset && offset <= sec.BodyEnd {
			secStart, secEnd, secName, found = sec.BodyStart, sec.BodyEnd, sec.Name, true
			break
		}
	}
	if !found {
		return nil
	}
	switch strings.ToUpper(secName) {
	case "PROPERTIES", "FIELDS", "CONTROLS", "DATASET":
	default:
		return nil
	}

	ctx := csideTplScanCtx(doc, secName, secStart, secEnd, offset)
	if ctx.blocked || ctx.afterAssign {
		return nil
	}

	upperSec := strings.ToUpper(secName)
	var declared map[string]bool
	switch upperSec {
	case "PROPERTIES":
		if ctx.hasEntry {
			return nil
		}
		declared = csideTplDeclaredTriggers(doc.Raw, secStart, secEnd)
	case "FIELDS":
		if !ctx.hasEntry {
			return nil
		}
		if !ctx.inProps && ctx.entrySemis < 4 {
			return nil
		}
		declared = csideTplDeclaredTriggers(doc.Raw, ctx.entryStart, ctx.entryEnd)
	case "CONTROLS":
		if !ctx.hasEntry {
			return nil
		}
		if !ctx.inProps && ctx.entrySemis < 3 {
			return nil
		}
		declared = csideTplDeclaredTriggers(doc.Raw, ctx.entryStart, ctx.entryEnd)
	case "DATASET":
		if !ctx.hasEntry {
			return nil
		}
		if !ctx.inProps && ctx.entrySemis < 4 {
			return nil
		}
		if !strings.EqualFold(strings.TrimSpace(ctx.entryKind), "DataItem") {
			return nil
		}
		declared = csideTplDeclaredTriggers(doc.Raw, ctx.entryStart, ctx.entryEnd)
	}

	candidates := csideTplCandidates(obj.ObjectType, secName)
	if len(candidates) == 0 {
		return nil
	}

	prefix := csideTplIdentPrefix(doc.Raw, offset)
	prefixStart := offset - len(prefix)
	le := obj.LineEnding
	if le != "\r\n" && le != "\n" {
		le = csideTplLineEnding(cfg)
	}
	ls := csideTplLineStart(doc.Raw, offset)
	indent := doc.Raw[ls:prefixStart]
	// Keep only leading whitespace of the line as indent.
	trimmedIndent := indent
	for i, r := range indent {
		if r != ' ' && r != '\t' {
			trimmedIndent = indent[:i]
			break
		}
		if i == len(indent)-1 {
			trimmedIndent = indent
		}
	}
	if strings.TrimSpace(indent) == "" {
		trimmedIndent = indent
	}

	var items []CompletionItem
	for _, name := range candidates {
		if declared[strings.ToLower(name)] {
			continue
		}
		if prefix != "" && !strings.HasPrefix(strings.ToLower(name), strings.ToLower(prefix)) {
			continue
		}
		snippet := name + "=BEGIN" + le + trimmedIndent + "  $0" + le + trimmedIndent + "END;"
		items = append(items, CompletionItem{
			Label:            name,
			Kind:             CompletionItemKindSnippet,
			Detail:           fmt.Sprintf("%s trigger", strings.TrimSpace(obj.ObjectType)),
			FilterText:       name,
			InsertText:       snippet,
			InsertTextFormat: InsertTextFormatSnippet,
			TextEdit: &TextEdit{
				Range:   csideTplRange(doc, prefixStart, offset),
				NewText: snippet,
			},
		})
	}
	if len(items) == 0 {
		return nil
	}
	return items
}
