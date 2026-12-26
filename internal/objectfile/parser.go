package objectfile

import (
	"bytes"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"unicode"
	"unicode/utf8"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/textpos"
)

// Section represents a top-level section inside a NAV 2017 .txt object.
type Section struct {
	Name        string
	StartOffset int // offset of the section header line
	BodyStart   int // offset immediately after the opening "{\r\n" (or "{\n")
	BodyEnd     int // offset of the closing "  }" line
	EndOffset   int // offset immediately after the closing "}"
}

// TriggerBlock represents an embedded C/AL trigger (e.g. OnRun, OnValidate, OnAction).
type TriggerBlock struct {
	Name                 string
	SectionName          string
	OwnerKey             string // stable key e.g. "PROPERTIES:OnRun" or "FIELDS:2:OnValidate"
	StartOffset          int    // starts at VAR or BEGIN
	EndOffset            int    // ends right after END (including trailing ';' if present)
	BaseIndent           int    // visual column offset of VAR/BEGIN on the first line
	HasTrailingSemicolon bool   // true if ended with "END;"
	Raw                  string
}

// CodeBlock represents the CODE section body between "{\n" and "  }".
type CodeBlock struct {
	StartOffset int
	EndOffset   int
	Raw         string
}

// TableField holds a field parsed from a Table's FIELDS section.
type TableField struct {
	ID            int
	Name          string
	DataType      string         // raw type token from FIELDS, e.g. "Code20", "Text50", "Decimal", "BLOB"
	BaseType      string         // normalized base type, e.g. "Code", "Text", "Decimal", "BLOB"
	Length        int            // declared max length for Text/Code fields (e.g. 20 for Code20), 0 otherwise
	FieldClass    string         // "Normal" (default), "FlowField", or "FlowFilter"
	Enabled       bool           // false when column 2 is "No", true otherwise
	TableRelation *TableRelation // parsed TableRelation property, nil when absent
}

// DataItemDecl holds a Report DATASET DataItem or XMLport Table element.
type DataItemDecl struct {
	Name        string
	TableID     int
	StartOffset int // absolute start offset of the DATASET entry body in ObjectFile.Raw
	EndOffset   int // absolute end offset of the DATASET entry body in ObjectFile.Raw
}

// ElementID is a numeric identifier found in an object file, together with the
// exact byte span of the digit run in ObjectFile.Raw (so CAL040 can renumber it).
type ElementID struct {
	Kind      string // Object, Field, Key, FieldGroup, Control, DatasetItem, XMLElement, MenuNode, Label, IDProperty, TextConst
	OwnerPath string // owning section/scope path, e.g. "CONTROLS", "REQUESTPAGE.CONTROLS", "CODE:ShowMessage"
	Value     int
	Start     int // byte offset of the first digit
	End       int // byte offset after the last digit
}

// ObjectFile is the lossless Level-1 representation of a NAV 2017 .txt object file.
type ObjectFile struct {
	Raw           string
	LineEnding    string // "\r\n" or "\n"
	HadBOM        bool
	ObjectType    string
	ObjectID      int
	ObjectIDStart int // byte offset of the OBJECT header ID digits (0 when unknown)
	ObjectIDEnd   int
	ObjectName    string
	ObjectSubtype string // PROPERTIES Subtype=... (e.g. "Test", "TestRunner")
	SourceTable   int    // TableNo / SourceTable ID if present (or ObjectID for Table)
	Sections      []Section
	Code          *CodeBlock
	Triggers      []TriggerBlock
	TableFields   []TableField
	PrimaryKey    []string // primary key field names in declared order (first entry in Table KEYS)
	DataItems     []DataItemDecl
	ElementIDs    []ElementID     // all numeric IDs with byte offsets (CAL040)
	ExternalRefs  map[string]bool // lowercased identifiers referenced in non-C/AL sections
	HasRDLData    bool
	schema        *TableSchema                      // lazily built and cached by SchemaFromObject
	schemaOnce    sync.Once                         // guards schema
	codeSection   *cal.CodeSection                  // lazily parsed and cached by CodeSection
	codeOnce      sync.Once                         // guards codeSection
	triggerMu     sync.RWMutex                      // guards triggerDecls
	triggerDecls  map[int]*cal.TriggerDecl          // lazily parsed and cached by ParseTrigger (keyed by StartOffset)
	lineIndex     *textpos.LineIndex                // lazily built line index for O(log L) LineOfOffset
	lineOnce      sync.Once                         // guards lineIndex
	anchorsOnce   sync.Once                         // guards collectTextConstAnchors (populates ElementIDs)
	cachedSymbols atomic.Pointer[cachedSymbolEntry] // per-CodeSection value memoized by CachedSymbols
}

// CodeSection returns the parsed CODE section for this ObjectFile, caching the
// result so multiple rules/passes sharing the same ObjectFile parse CODE once.
// Safe for concurrent use.
func (o *ObjectFile) CodeSection() *cal.CodeSection {
	if o == nil || o.Code == nil {
		return nil
	}
	o.codeOnce.Do(func() {
		o.codeSection = cal.ParseCodeSection(o.Code.Raw)
	})
	return o.codeSection
}

// ParseTrigger returns the parsed TriggerDecl for tr, caching the result on
// this ObjectFile keyed by tr.StartOffset. Safe for concurrent use: racing
// callers for the same key all receive the same cached pointer.
func (o *ObjectFile) ParseTrigger(tr TriggerBlock) *cal.TriggerDecl {
	if o == nil {
		return cal.ParseTrigger(tr.Raw)
	}
	o.triggerMu.RLock()
	td, ok := o.triggerDecls[tr.StartOffset]
	o.triggerMu.RUnlock()
	if ok {
		return td
	}
	parsed := cal.ParseTrigger(tr.Raw)
	o.triggerMu.Lock()
	defer o.triggerMu.Unlock()
	if td, ok := o.triggerDecls[tr.StartOffset]; ok {
		return td
	}
	if o.triggerDecls == nil {
		o.triggerDecls = make(map[int]*cal.TriggerDecl, len(o.Triggers))
	}
	o.triggerDecls[tr.StartOffset] = parsed
	return parsed
}

// cachedSymbolEntry memoizes one CachedSymbols value for a single CodeSection.
// once runs build exactly once, so the lazy ObjectFile caches it fills
// (SchemaFromObject, CodeSection) are written once and published to all readers.
type cachedSymbolEntry struct {
	cs   *cal.CodeSection
	once sync.Once
	val  any
}

// CachedSymbols returns the value memoized on o for cs, calling build at most
// once per entry. The slot holds one entry: a call with a different cs replaces
// it. Safe for concurrent use. A nil receiver just calls build.
func (o *ObjectFile) CachedSymbols(cs *cal.CodeSection, build func() any) any {
	if o == nil {
		return build()
	}
	e := o.cachedSymbols.Load()
	for e == nil || e.cs != cs {
		next := &cachedSymbolEntry{cs: cs}
		if o.cachedSymbols.CompareAndSwap(e, next) {
			e = next
			break
		}
		e = o.cachedSymbols.Load()
	}
	e.once.Do(func() { e.val = build() })
	return e.val
}

// SpanEdit represents a replacement for a byte range [Start, End) in ObjectFile.Raw.
type SpanEdit struct {
	Start   int
	End     int
	NewText string
}

var objectHeaderRe = regexp.MustCompile(`^OBJECT\s+(Table|Form|Report|Dataport|Codeunit|XMLport|MenuSuite|Page|Query)\s+(\d+)\s+(.+)$`)
var sourceTableRe = regexp.MustCompile(`(?i)\b(?:SourceTable|TableNo)\s*=\s*(?:Table)?(\d+)\b`)
var objectSubtypeRe = regexp.MustCompile(`(?im)^\s*Subtype\s*=\s*([^;\r\n]*)`)

// Parse parses a single NAV 2017 .txt object file without losing any bytes.
func Parse(data []byte) (*ObjectFile, error) {
	hadBOM := bytes.HasPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	if hadBOM {
		data = data[3:]
	}
	raw := string(data)

	lineEnding := "\r\n"
	if !strings.Contains(raw, "\r\n") && strings.Contains(raw, "\n") {
		lineEnding = "\n"
	}

	obj := &ObjectFile{
		Raw:          raw,
		LineEnding:   lineEnding,
		HadBOM:       hadBOM,
		ExternalRefs: make(map[string]bool),
	}

	// Parse first non-empty line as OBJECT header.
	pos := 0
	for pos < len(raw) {
		lineEnd := nextLineEnd(raw, pos)
		line := strings.TrimRight(raw[pos:lineEnd], "\r\n")
		if strings.TrimSpace(line) != "" {
			trimmed := strings.TrimSpace(line)
			m := objectHeaderRe.FindStringSubmatch(trimmed)
			if m == nil {
				return nil, fmt.Errorf("invalid NAV object header: %q", line)
			}
			obj.ObjectType = canonicalType(m[1])
			id, err := strconv.Atoi(m[2])
			if err != nil {
				return nil, fmt.Errorf("invalid object ID %q: %w", m[2], err)
			}
			obj.ObjectID = id
			if ms := objectHeaderRe.FindStringSubmatchIndex(trimmed); ms != nil {
				base := pos + strings.Index(line, trimmed)
				obj.ObjectIDStart = base + ms[4]
				obj.ObjectIDEnd = base + ms[5]
			}
			obj.ElementIDs = append(obj.ElementIDs, ElementID{
				Kind: "Object", OwnerPath: "", Value: id,
				Start: obj.ObjectIDStart, End: obj.ObjectIDEnd,
			})
			obj.ObjectName = strings.TrimSpace(m[3])
			if obj.ObjectType == "Table" {
				obj.SourceTable = obj.ObjectID
			}
			pos = lineEnd
			break
		}
		pos = lineEnd
	}

	if obj.ObjectType == "" {
		return nil, fmt.Errorf("empty NAV object file")
	}

	// Find opening '{' of the object.
	for pos < len(raw) {
		lineEnd := nextLineEnd(raw, pos)
		if strings.TrimSpace(raw[pos:lineEnd]) == "{" {
			pos = lineEnd
			break
		}
		pos = lineEnd
	}

	// Scan top-level sections.
	for pos < len(raw) {
		lineEnd := nextLineEnd(raw, pos)
		trimmed := strings.TrimSpace(raw[pos:lineEnd])
		if trimmed == "}" {
			break
		}
		if trimmed == "" {
			pos = lineEnd
			continue
		}

		if isTopLevelSection(trimmed) {
			secStart := pos
			secName := trimmed
			openLineStart := lineEnd
			openLineEnd := nextLineEnd(raw, openLineStart)
			if strings.TrimSpace(raw[openLineStart:openLineEnd]) != "{" {
				pos = lineEnd
				continue
			}

			bodyStart := openLineEnd
			var bodyEnd, secEnd int

			switch secName {
			case "RDLDATA":
				obj.HasRDLData = true
				bodyEnd, secEnd = scanRawTerminatedSection(raw, bodyStart, "END_OF_RDLDATA")
			case "WORDLAYOUT":
				bodyEnd, secEnd = scanRawTerminatedSection(raw, bodyStart, "END_OF_WORDLAYOUT")
			case "CODE":
				bodyEnd, secEnd = scanCodeSectionEnd(raw, bodyStart)
				obj.Code = &CodeBlock{
					StartOffset: bodyStart,
					EndOffset:   bodyEnd,
					Raw:         raw[bodyStart:bodyEnd],
				}
			case "OBJECT-PROPERTIES":
				bodyEnd, secEnd = scanObjectPropertiesSection(raw, bodyStart)
				extractSectionMetadata(obj, secName, raw[bodyStart:bodyEnd], nil, bodyStart)
			default:
				var triggers []TriggerBlock
				var ids []ElementID
				bodyEnd, secEnd, triggers, ids = scanStructuredSection(raw, bodyStart, secName)
				obj.Triggers = append(obj.Triggers, triggers...)
				obj.ElementIDs = append(obj.ElementIDs, ids...)
				extractSectionMetadata(obj, secName, raw[bodyStart:bodyEnd], triggers, bodyStart)
			}

			obj.Sections = append(obj.Sections, Section{
				Name:        secName,
				StartOffset: secStart,
				BodyStart:   bodyStart,
				BodyEnd:     bodyEnd,
				EndOffset:   secEnd,
			})
			pos = nextLineEnd(raw, secEnd)
			continue
		}

		pos = lineEnd
	}

	return obj, nil
}

// ApplyEdits produces the updated file bytes by applying non-overlapping SpanEdits to Raw.
// Output is always UTF-8 without BOM.
func (o *ObjectFile) ApplyEdits(edits []SpanEdit) []byte {
	if len(edits) == 0 {
		return []byte(o.Raw)
	}
	sorted := make([]SpanEdit, len(edits))
	copy(sorted, edits)
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].Start < sorted[j].Start
	})

	var b strings.Builder
	b.Grow(len(o.Raw))
	cursor := 0
	for _, ed := range sorted {
		if ed.Start < cursor {
			continue
		}
		b.WriteString(o.Raw[cursor:ed.Start])
		b.WriteString(ed.NewText)
		cursor = ed.End
	}
	b.WriteString(o.Raw[cursor:])
	return []byte(b.String())
}

// LineOfOffset returns 1-based line number for a byte offset in Raw.
// Safe for concurrent use.
func (o *ObjectFile) LineOfOffset(offset int) int {
	if o == nil {
		return 1
	}
	o.lineOnce.Do(func() {
		o.lineIndex = textpos.NewLineIndex(o.Raw)
	})
	return o.lineIndex.Line1Based(offset)
}

func isTopLevelSection(name string) bool {
	switch name {
	case "OBJECT-PROPERTIES", "PROPERTIES", "FIELDS", "KEYS", "FIELDGROUPS",
		"CONTROLS", "DATASET", "REQUESTPAGE", "LABELS", "ELEMENTS", "EVENTS",
		"MENUNODES", "CODE", "RDLDATA", "WORDLAYOUT", "MENUS":
		return true
	default:
		return false
	}
}

func canonicalType(s string) string {
	switch strings.ToLower(s) {
	case "table":
		return "Table"
	case "page":
		return "Page"
	case "report":
		return "Report"
	case "codeunit":
		return "Codeunit"
	case "xmlport":
		return "XMLport"
	case "query":
		return "Query"
	case "menusuite":
		return "MenuSuite"
	case "form":
		return "Form"
	case "dataport":
		return "Dataport"
	default:
		return s
	}
}

func nextLineEnd(s string, pos int) int {
	if pos >= len(s) {
		return len(s)
	}
	idx := strings.IndexByte(s[pos:], '\n')
	if idx == -1 {
		return len(s)
	}
	return pos + idx + 1
}

func lineStartOf(s string, pos int) int {
	if pos <= 0 {
		return 0
	}
	idx := strings.LastIndexByte(s[:pos], '\n')
	if idx == -1 {
		return 0
	}
	return idx + 1
}

func scanRawTerminatedSection(raw string, bodyStart int, sentinel string) (bodyEnd int, secEnd int) {
	pos := bodyStart
	for pos < len(raw) {
		idx := strings.Index(raw[pos:], sentinel)
		if idx < 0 {
			return len(raw), len(raw)
		}
		cand := pos + idx
		lineStart := lineStartOf(raw, cand)
		lineEnd := nextLineEnd(raw, cand)
		if strings.TrimSpace(raw[lineStart:lineEnd]) == sentinel {
			p := lineEnd
			for p < len(raw) {
				le := nextLineEnd(raw, p)
				if strings.TrimSpace(raw[p:le]) == "}" {
					closeIdx := strings.IndexByte(raw[p:le], '}')
					return p, p + closeIdx + 1
				}
				p = le
			}
			return len(raw), len(raw)
		}
		pos = lineEnd
	}
	return len(raw), len(raw)
}

// SplitRawLayoutTail splits trailing RDLDATA / WORDLAYOUT sections (plus the
// closing object brace) off a NAV Report file so analysis and edit passes never
// scan, parse, or copy large embedded RDLC/Word layout XML payloads.
// Returns (data, nil) when no trailing raw layout sections are present.
func SplitRawLayoutTail(data []byte) (head, tail []byte) {
	p := 0
	if bytes.HasPrefix(data, []byte{0xEF, 0xBB, 0xBF}) {
		p = 3
	}
	// Fast-path reject: only NAV Report objects contain RDLDATA / WORDLAYOUT.
	for p < len(data) {
		le := nextLineEndBytes(data, p)
		line := bytes.TrimSpace(data[p:le])
		if len(line) > 0 {
			if !isReportObjectHeader(line) {
				return data, nil
			}
			p = le
			break
		}
		p = le
	}

	rdlKey := []byte("RDLDATA")
	wordKey := []byte("WORDLAYOUT")
	for p < len(data) {
		i1 := bytes.Index(data[p:], rdlKey)
		i2 := bytes.Index(data[p:], wordKey)
		idx := -1
		switch {
		case i1 >= 0 && i2 >= 0:
			if i1 < i2 {
				idx = i1
			} else {
				idx = i2
			}
		case i1 >= 0:
			idx = i1
		case i2 >= 0:
			idx = i2
		default:
			return data, nil
		}

		cand := p + idx
		secStart := lineStartBytes(data, cand)
		lineEnd := nextLineEndBytes(data, cand)
		trimmed := bytes.TrimSpace(data[secStart:lineEnd])
		if !bytes.Equal(trimmed, rdlKey) && !bytes.Equal(trimmed, wordKey) {
			p = lineEnd
			continue
		}
		if endPos, ok := matchTrailingRawLayoutSections(data, secStart); ok && endPos == len(data) {
			return data[:secStart], data[secStart:]
		}
		p = lineEnd
	}
	return data, nil
}

func isReportObjectHeader(line []byte) bool {
	if len(line) < 13 || !bytes.Equal(line[:6], []byte("OBJECT")) {
		return false
	}
	rest := bytes.TrimLeft(line[6:], " \t")
	if len(rest) < 7 {
		return false
	}
	return bytes.EqualFold(rest[:6], []byte("Report")) && (rest[6] == ' ' || rest[6] == '\t')
}

func matchTrailingRawLayoutSections(data []byte, pos int) (int, bool) {
	rdlKey := []byte("RDLDATA")
	wordKey := []byte("WORDLAYOUT")
	rdlEnd := []byte("END_OF_RDLDATA")
	wordEnd := []byte("END_OF_WORDLAYOUT")

	matchedAny := false
	for pos < len(data) {
		le := nextLineEndBytes(data, pos)
		trimmed := bytes.TrimSpace(data[pos:le])
		if len(trimmed) == 0 {
			pos = le
			continue
		}
		var sentinel []byte
		switch {
		case bytes.Equal(trimmed, rdlKey):
			sentinel = rdlEnd
		case bytes.Equal(trimmed, wordKey):
			sentinel = wordEnd
		case bytes.Equal(trimmed, []byte("}")):
			if !matchedAny {
				return 0, false
			}
			if len(bytes.TrimSpace(data[le:])) == 0 {
				return len(data), true
			}
			return 0, false
		default:
			return 0, false
		}

		openEnd := nextLineEndBytes(data, le)
		if !bytes.Equal(bytes.TrimSpace(data[le:openEnd]), []byte("{")) {
			return 0, false
		}
		afterSec, ok := skipRawSectionBytes(data, openEnd, sentinel)
		if !ok {
			return 0, false
		}
		matchedAny = true
		pos = afterSec
	}
	return 0, false
}

func skipRawSectionBytes(data []byte, pos int, sentinel []byte) (int, bool) {
	for pos < len(data) {
		idx := bytes.Index(data[pos:], sentinel)
		if idx < 0 {
			return 0, false
		}
		cand := pos + idx
		ls := lineStartBytes(data, cand)
		le := nextLineEndBytes(data, cand)
		if bytes.Equal(bytes.TrimSpace(data[ls:le]), sentinel) {
			p := le
			for p < len(data) {
				nle := nextLineEndBytes(data, p)
				if bytes.Equal(bytes.TrimSpace(data[p:nle]), []byte("}")) {
					return nle, true
				}
				p = nle
			}
			return 0, false
		}
		pos = le
	}
	return 0, false
}

func nextLineEndBytes(b []byte, pos int) int {
	if pos >= len(b) {
		return len(b)
	}
	idx := bytes.IndexByte(b[pos:], '\n')
	if idx < 0 {
		return len(b)
	}
	return pos + idx + 1
}

func lineStartBytes(b []byte, pos int) int {
	if pos <= 0 {
		return 0
	}
	idx := bytes.LastIndexByte(b[:pos], '\n')
	if idx < 0 {
		return 0
	}
	return idx + 1
}

// scanCodeSectionEnd scans a CODE section while respecting C/AL strings, // comments, and { } comments.
func scanCodeSectionEnd(raw string, bodyStart int) (bodyEnd int, secEnd int) {
	depth := 1
	i := bodyStart
	for i < len(raw) {
		ch := raw[i]
		// C/AL string literal '...'
		if ch == '\'' {
			i++
			for i < len(raw) {
				if raw[i] == '\'' {
					if i+1 < len(raw) && raw[i+1] == '\'' {
						i += 2
						continue
					}
					i++
					break
				}
				if raw[i] == '\n' {
					break
				}
				i++
			}
			continue
		}
		// Line comment //
		if ch == '/' && i+1 < len(raw) && raw[i+1] == '/' {
			i = nextLineEnd(raw, i)
			continue
		}
		if ch == '{' {
			depth++
			i++
			continue
		}
		if ch == '}' {
			depth--
			if depth == 0 {
				return lineStartOf(raw, i), i + 1
			}
			i++
			continue
		}
		i++
	}
	return len(raw), len(raw)
}

// scanObjectPropertiesSection scans OBJECT-PROPERTIES line by line. Its values
// (e.g. Version List=[{NAVW110.00.00.30699}];) are plain text, so brackets,
// braces, quotes and semicolons inside them must not affect section bounds.
// The section ends at the first line whose trimmed content is "}".
func scanObjectPropertiesSection(raw string, bodyStart int) (bodyEnd int, secEnd int) {
	pos := bodyStart
	for pos < len(raw) {
		lineEnd := nextLineEnd(raw, pos)
		line := raw[pos:lineEnd]
		if strings.TrimSpace(line) == "}" {
			return pos, pos + strings.IndexByte(line, '}') + 1
		}
		pos = lineEnd
	}
	return len(raw), len(raw)
}

// scanStructuredSection scans PROPERTIES, FIELDS, CONTROLS, DATASET, REQUESTPAGE, ELEMENTS, etc.
// It finds the matching closing '}' of the section, extracts all embedded C/AL triggers,
// and collects numeric element IDs (first column of "{" entry lines) with byte offsets.
func scanStructuredSection(raw string, bodyStart int, sectionName string) (bodyEnd int, secEnd int, triggers []TriggerBlock, ids []ElementID) {
	depth := 1
	i := bodyStart
	currentEntryID := ""
	// path stack of section-name segments (e.g. REQUESTPAGE -> CONTROLS).
	// Frames are pushed for every "{" inside the body; only identifier-like
	// entry tokens extend the owner path.
	var stack []bool // true = segment pushed
	path := sectionName
	pushPath := func(pushed bool) { stack = append(stack, pushed) }
	popPath := func() {
		if len(stack) == 0 {
			return
		}
		if stack[len(stack)-1] {
			path = parentPath(path)
		}
		stack = stack[:len(stack)-1]
	}
	for i < len(raw) {
		ch := raw[i]

		// Detect embedded trigger: On<Ident>=VAR or On<Ident>=BEGIN
		if (ch == 'O' || ch == 'o') && (i == bodyStart || isTriggerBoundary(raw[i-1])) {
			if trig, nextPos, ok := tryScanEmbeddedTrigger(raw, i, sectionName); ok {
				if currentEntryID != "" {
					trig.OwnerKey = sectionName + ":" + currentEntryID + ":" + trig.Name
				} else {
					trig.OwnerKey = sectionName + ":" + trig.Name
				}
				triggers = append(triggers, trig)
				i = nextPos
				continue
			}
		}

		// Bracketed ML strings like CaptionML=[ENU=...;RUS=...] can contain braces or semicolons.
		if ch == '[' {
			i = skipBracketValue(raw, i)
			continue
		}

		if ch == '{' {
			if depth == 1 {
				currentEntryID = peekEntryID(raw, i+1)
			}
			tok := peekEntryID(raw, i+1)
			if val, start, end, ok := numericEntryID(raw, i, tok); ok {
				ids = append(ids, ElementID{
					Kind:      kindForSection(path),
					OwnerPath: path,
					Value:     val,
					Start:     start,
					End:       end,
				})
				pushPath(false)
			} else if isSectionSegment(tok) {
				path = path + "." + strings.ToUpper(tok)
				pushPath(true)
			} else {
				pushPath(false)
			}
			depth++
			i++
			continue
		}
		if ch == '}' {
			depth--
			if depth == 1 {
				currentEntryID = ""
			}
			if depth == 0 {
				return lineStartOf(raw, i), i + 1, triggers, ids
			}
			popPath()
			i++
			continue
		}
		i++
	}
	return len(raw), len(raw), triggers, ids
}

// numericEntryID reports whether an entry token starts with a numeric ID
// ("{ 1000 ;...") and returns its value plus exact byte span.
func numericEntryID(raw string, bracePos int, tok string) (val int, start, end int, ok bool) {
	if tok == "" {
		return 0, 0, 0, false
	}
	j := 0
	for j < len(tok) && tok[j] >= '0' && tok[j] <= '9' {
		j++
	}
	if j == 0 {
		return 0, 0, 0, false
	}
	if rest := strings.TrimSpace(tok[j:]); rest != "" {
		return 0, 0, 0, false
	}
	v, err := strconv.Atoi(tok[:j])
	if err != nil {
		return 0, 0, 0, false
	}
	// Locate the digit run right after the '{', skipping horizontal whitespace.
	k := bracePos + 1
	for k < len(raw) && (raw[k] == ' ' || raw[k] == '\t') {
		k++
	}
	if k >= len(raw) || raw[k] < '0' || raw[k] > '9' {
		return 0, 0, 0, false
	}
	e := k
	for e < len(raw) && raw[e] >= '0' && raw[e] <= '9' {
		e++
	}
	return v, k, e, true
}

// isSectionSegment reports whether an entry token is a bare section keyword
// like "CONTROLS" or "PROPERTIES" (nested section opening).
func isSectionSegment(tok string) bool {
	if tok == "" {
		return false
	}
	for i := 0; i < len(tok); i++ {
		c := tok[i]
		if (c < 'A' || c > 'Z') && (c < 'a' || c > 'z') {
			return false
		}
	}
	switch strings.ToUpper(tok) {
	case "PROPERTIES", "CONTROLS", "FIELDS", "KEYS", "FIELDGROUPS", "DATASET", "ELEMENTS", "MENUNODES", "LABELS", "REQUESTPAGE":
		return true
	}
	return false
}

func parentPath(path string) string {
	if idx := strings.LastIndexByte(path, '.'); idx > 0 {
		return path[:idx]
	}
	return path
}

func kindForSection(path string) string {
	leaf := path
	if idx := strings.LastIndexByte(path, '.'); idx > 0 {
		leaf = path[idx+1:]
	}
	switch strings.ToUpper(leaf) {
	case "FIELDS":
		return "Field"
	case "KEYS":
		return "Key"
	case "FIELDGROUPS":
		return "FieldGroup"
	case "CONTROLS":
		return "Control"
	case "DATASET":
		return "DatasetItem"
	case "ELEMENTS":
		return "XMLElement"
	case "MENUNODES":
		return "MenuNode"
	case "LABELS":
		return "Label"
	}
	return "Element"
}

func peekEntryID(raw string, start int) string {
	// Read trimmed token before first ';' or '}' or newline (handles numeric IDs and XMLport [{GUID}]).
	end := start
	bDepth := 0
	for end < len(raw) {
		ch := raw[end]
		if ch == '[' {
			bDepth++
		} else if ch == ']' && bDepth > 0 {
			bDepth--
		} else if bDepth == 0 && (ch == ';' || ch == '}' || ch == '\n' || ch == '\r') {
			break
		}
		end++
	}
	return strings.TrimSpace(raw[start:end])
}

func isTriggerBoundary(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == ';' || b == '{'
}

func skipBracketValue(raw string, start int) int {
	depth := 0
	i := start
	for i < len(raw) {
		switch raw[i] {
		case '[':
			depth++
		case ']':
			depth--
			if depth == 0 {
				return i + 1
			}
		}
		i++
	}
	return len(raw)
}

func tryScanEmbeddedTrigger(raw string, pos int, sectionName string) (TriggerBlock, int, bool) {
	// Read identifier starting with On...
	j := pos
	for j < len(raw) && isASCIIIdentPart(raw[j]) {
		j++
	}
	name := raw[pos:j]
	if len(name) < 3 || !strings.EqualFold(name[:2], "On") {
		return TriggerBlock{}, pos, false
	}
	if j >= len(raw) || raw[j] != '=' {
		return TriggerBlock{}, pos, false
	}
	trigStart := j + 1
	if trigStart >= len(raw) {
		return TriggerBlock{}, pos, false
	}

	// Must start with VAR or BEGIN keyword right after '='.
	kw, _ := peekKeyword(raw, trigStart)
	if !strings.EqualFold(kw, "VAR") && !strings.EqualFold(kw, "BEGIN") {
		return TriggerBlock{}, pos, false
	}

	endPos, hasSemi, ok := scanCALTriggerBody(raw, trigStart)
	if !ok {
		return TriggerBlock{}, pos, false
	}

	ls := lineStartOf(raw, trigStart)
	baseIndent := utf8.RuneCountInString(raw[ls:trigStart])

	return TriggerBlock{
		Name:                 name,
		SectionName:          sectionName,
		StartOffset:          trigStart,
		EndOffset:            endPos,
		BaseIndent:           baseIndent,
		HasTrailingSemicolon: hasSemi,
		Raw:                  raw[trigStart:endPos],
	}, endPos, true
}

// scanCALTriggerBody scans a C/AL trigger starting at VAR or BEGIN until the matching END[;].
func scanCALTriggerBody(raw string, start int) (endPos int, hasSemicolon bool, ok bool) {
	i := start
	inCode := false
	depth := 0

	for i < len(raw) {
		ch := raw[i]

		// String literal '...'
		if ch == '\'' {
			i++
			for i < len(raw) {
				if raw[i] == '\'' {
					if i+1 < len(raw) && raw[i+1] == '\'' {
						i += 2
						continue
					}
					i++
					break
				}
				if raw[i] == '\n' {
					break
				}
				i++
			}
			continue
		}

		// Quoted identifier "..."
		if ch == '"' {
			i++
			for i < len(raw) {
				if raw[i] == '"' {
					if i+1 < len(raw) && raw[i+1] == '"' {
						i += 2
						continue
					}
					i++
					break
				}
				if raw[i] == '\n' {
					break
				}
				i++
			}
			continue
		}

		// Line comment //
		if ch == '/' && i+1 < len(raw) && raw[i+1] == '/' {
			i = nextLineEnd(raw, i)
			continue
		}

		// Block comment { ... } inside C/AL code or VAR
		if ch == '{' {
			cDepth := 1
			i++
			for i < len(raw) && cDepth > 0 {
				if raw[i] == '{' {
					cDepth++
				} else if raw[i] == '}' {
					cDepth--
				}
				i++
			}
			continue
		}

		if isASCIIIdentStart(ch) {
			wordStart := i
			for i < len(raw) && isASCIIIdentPart(raw[i]) {
				i++
			}
			word := strings.ToUpper(raw[wordStart:i])
			switch word {
			case "BEGIN":
				inCode = true
				depth++
			case "CASE":
				if inCode {
					depth++
				}
			case "END":
				if inCode {
					depth--
					if depth == 0 {
						// Check optional trailing semicolon (possibly after whitespace? No, in C/AL END; is immediate).
						if i < len(raw) && raw[i] == ';' {
							return i + 1, true, true
						}
						return i, false, true
					}
				}
			}
			continue
		}

		i++
	}
	return start, false, false
}

func peekKeyword(raw string, pos int) (string, int) {
	i := pos
	for i < len(raw) && isASCIIIdentPart(raw[i]) {
		i++
	}
	return raw[pos:i], i
}

func isASCIIIdentStart(b byte) bool {
	return (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z') || b == '_'
}

func isASCIIIdentPart(b byte) bool {
	return isASCIIIdentStart(b) || (b >= '0' && b <= '9')
}

// extractSectionMetadata collects table fields, SourceTable, DataItems, and external variable refs.
func extractSectionMetadata(obj *ObjectFile, sectionName string, body string, triggers []TriggerBlock, bodyOffset int) {
	// Mask out embedded trigger code so we only scan property values outside C/AL triggers.
	cleaned := maskTriggers(body, triggers, bodyOffset)

	if sectionName == "PROPERTIES" {
		if m := sourceTableRe.FindStringSubmatch(cleaned); m != nil {
			if id, err := strconv.Atoi(m[1]); err == nil && obj.SourceTable == 0 {
				obj.SourceTable = id
			}
		}
		if m := objectSubtypeRe.FindStringSubmatch(cleaned); m != nil {
			obj.ObjectSubtype = strings.TrimSpace(m[1])
		}
	}

	if sectionName == "REQUESTPAGE" && obj.SourceTable == 0 {
		if m := sourceTableRe.FindStringSubmatch(cleaned); m != nil {
			if id, err := strconv.Atoi(m[1]); err == nil {
				obj.SourceTable = id
			}
		}
	}

	if sectionName == "FIELDS" && obj.ObjectType == "Table" {
		obj.TableFields = parseTableFields(cleaned, bodyOffset)
	}

	if sectionName == "KEYS" && obj.ObjectType == "Table" {
		obj.PrimaryKey = parsePrimaryKey(cleaned)
	}

	if sectionName == "DATASET" {
		parseDatasetMetadata(obj, cleaned, bodyOffset)
	}

	if sectionName == "ELEMENTS" {
		parseElementsMetadata(obj, cleaned)
	}

	// CAL040: explicit "ID = N;" properties inside element sections.
	collectIDProperties(obj, sectionName, cleaned, bodyOffset)

	// Extract identifiers from expression-bearing properties in PROPERTIES/CONTROLS/REQUESTPAGE/FIELDS/DATASET/ELEMENTS.
	extractPropertyRefs(obj, cleaned)
}

func maskTriggers(body string, triggers []TriggerBlock, bodyOffset int) string {
	if len(triggers) == 0 {
		return body
	}
	buf := []byte(body)
	for _, tr := range triggers {
		s := tr.StartOffset - bodyOffset
		e := tr.EndOffset - bodyOffset
		if s < 0 {
			s = 0
		}
		if e > len(buf) {
			e = len(buf)
		}
		for k := s; k < e; k++ {
			if buf[k] != '\n' && buf[k] != '\r' {
				buf[k] = ' '
			}
		}
	}
	return string(buf)
}

var textCodeTypeRe = regexp.MustCompile(`(?i)^(Code|Text)(?:\s*\[\s*(\d+)\s*\]|(\d+))?$`)

// ParseFieldDataType normalizes a NAV field or variable scalar type string
// (such as "Code20", "Text100", "Code[20]", "Text[50]", "Text", "BLOB",
// "Decimal") into its canonical BaseType and declared string Length (0 when
// unlimited or not Text/Code).
func ParseFieldDataType(raw string) (baseType string, length int) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", 0
	}
	if m := textCodeTypeRe.FindStringSubmatch(s); m != nil {
		if strings.EqualFold(m[1], "Code") {
			baseType = "Code"
		} else {
			baseType = "Text"
		}
		lenStr := m[2]
		if lenStr == "" {
			lenStr = m[3]
		}
		if lenStr != "" {
			if n, err := strconv.Atoi(lenStr); err == nil && n > 0 {
				length = n
			}
		}
		return baseType, length
	}
	switch strings.ToLower(s) {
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
	default:
		return s, 0
	}
}

// braceEntrySpan is one top-level '{ ... }' entry inside a metadata section
// body, retaining the byte offset of its inner text for property line lookup.
type braceEntrySpan struct {
	body  string
	start int
}

// extractTopLevelBraceEntrySpans returns the inner slice (between '{' and '}')
// of each top-level '{ ... }' entry inside a metadata section body whose
// embedded triggers have already been masked, together with its start offset.
func extractTopLevelBraceEntrySpans(body string) []braceEntrySpan {
	var entries []braceEntrySpan
	n := len(body)
	i := 0
	for i < n {
		if body[i] != '{' {
			i++
			continue
		}
		start := i + 1
		depth := 1
		inDouble := false
		bracketDepth := 0
		i++
		for i < n && depth > 0 {
			ch := body[i]
			if inDouble {
				if ch == '\r' || ch == '\n' {
					inDouble = false
					i++
					continue
				}
				if ch == '"' {
					if i+1 < n && body[i+1] == '"' {
						i += 2
						continue
					}
					inDouble = false
				}
				i++
				continue
			}
			switch ch {
			case '"':
				if bracketDepth == 0 {
					inDouble = true
				}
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
						entries = append(entries, braceEntrySpan{body: body[start:i], start: start})
					}
				}
			}
			i++
		}
	}
	return entries
}

// entryPartSpan is one ';'-delimited part of a metadata entry, retaining its
// offset relative to the entry body.
type entryPartSpan struct {
	text  string
	start int
}

// splitEntryPartSpans splits a NAV metadata entry body on ';' outside quotes
// and brackets '[...]', preserving empty columns and their offsets.
func splitEntryPartSpans(entry string) []entryPartSpan {
	var parts []entryPartSpan
	n := len(entry)
	start := 0
	inSingle := false
	inDouble := false
	bracketDepth := 0
	parenDepth := 0
	for i := 0; i < n; i++ {
		ch := entry[i]
		if inSingle {
			if ch == '\'' {
				if i+1 < n && entry[i+1] == '\'' {
					i++
					continue
				}
				inSingle = false
			}
			continue
		}
		if inDouble {
			if ch == '"' {
				if i+1 < n && entry[i+1] == '"' {
					i++
					continue
				}
				inDouble = false
			}
			continue
		}
		switch ch {
		case '\'':
			if bracketDepth == 0 {
				inSingle = true
			}
		case '"':
			if bracketDepth == 0 {
				inDouble = true
			}
		case '[':
			bracketDepth++
		case ']':
			if bracketDepth > 0 {
				bracketDepth--
			}
		case '(':
			parenDepth++
		case ')':
			if parenDepth > 0 {
				parenDepth--
			}
		case ';':
			if bracketDepth == 0 && parenDepth == 0 {
				parts = append(parts, entryPartSpan{text: entry[start:i], start: start})
				start = i + 1
			}
		}
	}
	parts = append(parts, entryPartSpan{text: entry[start:], start: start})
	return parts
}

func parseTableFields(body string, bodyOffset int) []TableField {
	var fields []TableField
	for _, entrySpan := range extractTopLevelBraceEntrySpans(body) {
		entry := entrySpan.body
		parts := splitEntryPartSpans(entry)
		if len(parts) < 4 {
			continue
		}
		id, err := strconv.Atoi(strings.TrimSpace(parts[0].text))
		if err != nil {
			continue
		}
		enabled := !strings.EqualFold(strings.TrimSpace(parts[1].text), "No")
		name := strings.TrimSpace(parts[2].text)
		dt := strings.TrimSpace(parts[3].text)
		if name == "" {
			continue
		}
		baseType, length := ParseFieldDataType(dt)
		fieldClass := "Normal"
		var relation *TableRelation
		for pi := 4; pi < len(parts); pi++ {
			prop := parts[pi].text
			eq := strings.IndexByte(prop, '=')
			if eq < 0 {
				continue
			}
			key := strings.TrimSpace(prop[:eq])
			switch {
			case strings.EqualFold(key, "FieldClass"):
				val := strings.TrimSpace(prop[eq+1:])
				switch strings.ToLower(val) {
				case "flowfield":
					fieldClass = "FlowField"
				case "flowfilter":
					fieldClass = "FlowFilter"
				case "normal":
					fieldClass = "Normal"
				default:
					if val != "" {
						fieldClass = val
					}
				}
			case strings.EqualFold(key, "TableRelation"):
				lead := len(prop) - len(strings.TrimLeft(prop, " \t\r\n"))
				parsed := ParseTableRelation(strings.TrimSpace(prop[eq+1:]))
				parsed.Offset = bodyOffset + entrySpan.start + parts[pi].start + lead
				if relation != nil {
					// Duplicate TableRelation property: ambiguous, skip the field.
					parsed.Valid = false
					parsed.Conditional = true
				}
				relation = &parsed
			}
		}
		fields = append(fields, TableField{
			ID:            id,
			Name:          name,
			DataType:      dt,
			BaseType:      baseType,
			Length:        length,
			FieldClass:    fieldClass,
			Enabled:       enabled,
			TableRelation: relation,
		})
	}
	return fields
}

func parsePrimaryKey(body string) []string {
	entries := extractTopLevelBraceEntrySpans(body)
	if len(entries) == 0 {
		return nil
	}
	parts := splitEntryPartSpans(entries[0].body)
	if len(parts) < 2 {
		return nil
	}
	return splitCommaFieldNames(parts[1].text)
}

func splitCommaFieldNames(s string) []string {
	var names []string
	visitCommaFields(s, func(name, _ string, _ int) {
		names = append(names, name)
	})
	return names
}

// visitCommaFields keeps the source spelling and byte offset alongside each
// decoded name so key metadata and hover use the same quoting rules.
func visitCommaFields(s string, visit func(name, raw string, offset int)) {
	n := len(s)
	start := 0
	inDouble := false
	emit := func(end int) {
		left := strings.TrimLeftFunc(s[start:end], unicode.IsSpace)
		raw := strings.TrimRightFunc(left, unicode.IsSpace)
		if name, _ := unquoteDoubleQuoted(raw); name != "" {
			visit(name, raw, end-len(left))
		}
	}
	for i := 0; i < n; i++ {
		ch := s[i]
		if inDouble {
			if ch == '"' {
				if i+1 < n && s[i+1] == '"' {
					i++
					continue
				}
				inDouble = false
			}
			continue
		}
		if ch == '"' {
			inDouble = true
		} else if ch == ',' {
			emit(i)
			start = i + 1
		}
	}
	emit(n)
}

var dataItemTableRe = regexp.MustCompile(`(?i)\bDataItemTable\s*=\s*Table(\d+)\b`)

func parseDatasetMetadata(obj *ObjectFile, body string, bodyOffset int) {
	entries := extractTopLevelBraceEntrySpans(body)
	for _, entry := range entries {
		parts := splitEntryPartSpans(entry.body)
		if len(parts) < 4 {
			continue
		}
		p2 := strings.TrimSpace(parts[2].text)
		p3 := strings.TrimSpace(parts[3].text)

		// NAV 2017 exports use "{ ID ; Indent ; DataItem|Column ; Name ; Props... }",
		// while some synthetic test fixtures swap columns 2 and 3. Support both.
		var kind, name string
		var restStart int
		switch {
		case strings.EqualFold(p2, "DataItem") || strings.EqualFold(p2, "Column"):
			kind = p2
			name = p3
			restStart = 4
		case strings.EqualFold(p3, "DataItem") || strings.EqualFold(p3, "Column"):
			name = p2
			kind = p3
			restStart = 4
		default:
			continue
		}
		name, _ = unquoteDoubleQuoted(name)

		if strings.EqualFold(kind, "DataItem") {
			rest := ""
			if restStart < len(parts) {
				rest = entry.body[parts[restStart].start:]
			}
			if tm := dataItemTableRe.FindStringSubmatch(rest); tm != nil {
				id, _ := strconv.Atoi(tm[1])
				obj.DataItems = append(obj.DataItems, DataItemDecl{
					Name:        name,
					TableID:     id,
					StartOffset: bodyOffset + entry.start,
					EndOffset:   bodyOffset + entry.start + len(entry.body),
				})
			}
		} else if strings.EqualFold(kind, "Column") && restStart < len(parts) {
			// Legacy/synthetic columns may put the SourceExpr directly in part 4.
			expr := strings.TrimSpace(parts[restStart].text)
			if expr != "" && !strings.Contains(expr, "=") {
				addIdentsFromExpr(obj.ExternalRefs, expr)
			}
		}
	}
}

var xmlElementVarRe = regexp.MustCompile(`(?i)\b(?:VariableName|SourceField)\s*=\s*([^;\}]+)`)

func parseElementsMetadata(obj *ObjectFile, body string) {
	for _, m := range xmlElementVarRe.FindAllStringSubmatch(body, -1) {
		addIdentsFromExpr(obj.ExternalRefs, m[1])
	}
}

func isRegexWordByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_'
}

func isRegexSpaceByte(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\f'
}

func isExprPropName(name string) bool {
	switch len(name) {
	case 7:
		return strings.EqualFold(name, "Visible") || strings.EqualFold(name, "Enabled")
	case 8:
		return strings.EqualFold(name, "Editable")
	case 9:
		return strings.EqualFold(name, "StyleExpr") || strings.EqualFold(name, "HideValue")
	case 10:
		return strings.EqualFold(name, "SourceExpr") || strings.EqualFold(name, "QuickEntry")
	case 12:
		return strings.EqualFold(name, "CaptionClass")
	case 13:
		return strings.EqualFold(name, "ShowMandatory")
	default:
		return false
	}
}

func extractPropertyRefs(obj *ObjectFile, body string) {
	pos := 0
	for pos < len(body) {
		rel := strings.IndexByte(body[pos:], '=')
		if rel < 0 {
			return
		}
		eq := pos + rel
		nameEnd := eq
		for nameEnd > 0 && isRegexSpaceByte(body[nameEnd-1]) {
			nameEnd--
		}
		nameStart := nameEnd
		for nameStart > 0 && isRegexWordByte(body[nameStart-1]) {
			nameStart--
		}
		if nameEnd > nameStart && isExprPropName(body[nameStart:nameEnd]) {
			valStart := eq + 1
			for valStart < len(body) && isRegexSpaceByte(body[valStart]) {
				valStart++
			}
			valEnd := valStart
			for valEnd < len(body) && body[valEnd] != ';' && body[valEnd] != '}' {
				valEnd++
			}
			if valEnd > valStart {
				addIdentsFromExpr(obj.ExternalRefs, body[valStart:valEnd])
				pos = valEnd
				continue
			}
		}
		pos = eq + 1
	}
}

func addIdentsFromExpr(dst map[string]bool, expr string) {
	i := 0
	for i < len(expr) {
		ch := expr[i]
		// Skip single-quoted strings
		if ch == '\'' {
			i++
			for i < len(expr) {
				if expr[i] == '\'' {
					i++
					if i < len(expr) && expr[i] == '\'' {
						i++
						continue
					}
					break
				}
				i++
			}
			continue
		}
		// Double-quoted identifier
		if ch == '"' {
			start := i + 1
			i++
			for i < len(expr) && expr[i] != '"' {
				i++
			}
			if i > start {
				ident := strings.ToLower(expr[start:i])
				dst[ident] = true
			}
			if i < len(expr) {
				i++
			}
			continue
		}
		// Unquoted identifier
		r, size := utf8.DecodeRuneInString(expr[i:])
		if unicode.IsLetter(r) || r == '_' {
			start := i
			i += size
			for i < len(expr) {
				r2, sz2 := utf8.DecodeRuneInString(expr[i:])
				if unicode.IsLetter(r2) || unicode.IsDigit(r2) || r2 == '_' {
					i += sz2
				} else {
					break
				}
			}
			dst[strings.ToLower(expr[start:i])] = true
			continue
		}
		i += size
	}
}
