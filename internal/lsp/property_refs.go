package lsp

import (
	"strconv"
	"strings"

	"prereviewcal/internal/objectfile"
)

// propertyObjectRef is an object reference written in a metadata property
// (TableNo, RunObject, Permissions=..., ...) and the byte span that names it.
type propertyObjectRef struct {
	canonType   string // "Table", "Page", "Codeunit", "Report", "XMLport", "Query", "Form"
	sourceWord  string // display type for hover code block, e.g. "Table" (also "Table" for TableData)
	id          int    // numeric object ID (0 if referenced by quoted name)
	name        string // unquoted object name when referenced by "Name", else ""
	spanStart   int    // byte offset in doc.Raw for hover Range
	spanEnd     int    // byte offset in doc.Raw for hover Range
	permissions string // normalized lower-case rights for Permissions= entries (e.g. "r", "rimd"), empty otherwise
}

// propertyMetadataSections are the object sections whose bodies hold metadata
// properties. CODE, OBJECT-PROPERTIES, RDLDATA and WORDLAYOUT are deliberately absent.
var propertyMetadataSections = map[string]bool{
	"PROPERTIES":  true,
	"FIELDS":      true,
	"CONTROLS":    true,
	"DATASET":     true,
	"ELEMENTS":    true,
	"REQUESTPAGE": true,
	"MENUNODES":   true,
	"ACTIONS":     true,
	"KEYS":        true,
	"FIELDGROUPS": true,
}

// propertyObjectProps maps metadata properties that hold one object reference
// to the canonical type of that object.
var propertyObjectProps = map[string]string{
	"tableno":         "Table",
	"sourcetable":     "Table",
	"dataitemtable":   "Table",
	"lookuppageid":    "Page",
	"drilldownpageid": "Page",
	"cardpageid":      "Page",
	"pagepartid":      "Page",
}

var propertyRunObjectTypes = []string{"page", "codeunit", "report", "xmlport", "query", "form", "table"}

var propertyPermissionTypes = []string{"tabledata", "table", "codeunit", "page", "form", "report", "xmlport", "query"}

// resolvePropertyObjectRefAt returns the object reference that names the token
// under offset in a metadata property. Only offsets in metadata sections outside
// embedded triggers and // comments are considered.
func resolvePropertyObjectRefAt(doc *docSemantic, offset int) (propertyObjectRef, bool) {
	if !inMetadataOutsideTriggers(doc, offset) {
		return propertyObjectRef{}, false
	}
	sec, _ := propertyMetadataSectionAt(doc.Obj, offset)
	ls, le := hoverLineBounds(doc.Raw, offset)
	line := doc.Raw[ls:le]
	rel := offset - ls
	for _, a := range propertyAssignments(line) {
		if ref, ok := propertyPieceAt(propertyAssignPieces(line, a), rel); ok {
			return propertyShift(ref, ls), true
		}
	}
	if propertyIsPermissionsContinuation(doc.Raw, sec.BodyStart, ls, line) {
		if ref, ok := propertyPieceAt(propertyPermissionPieces(line, 0, propertyValueEnd(line, 0)), rel); ok {
			return propertyShift(ref, ls), true
		}
	}
	return propertyObjectRef{}, false
}

// inMetadataOutsideTriggers reports whether offset is inside a metadata section
// body, outside every embedded trigger and outside a // comment on its line.
func inMetadataOutsideTriggers(doc *docSemantic, offset int) bool {
	if doc == nil || doc.Obj == nil || offset < 0 || offset >= len(doc.Raw) {
		return false
	}
	if _, ok := propertyMetadataSectionAt(doc.Obj, offset); !ok {
		return false
	}
	for _, tr := range doc.Obj.Triggers {
		if tr.StartOffset <= offset && offset < tr.EndOffset {
			return false
		}
	}
	ls, le := hoverLineBounds(doc.Raw, offset)
	if c := propertyCommentStart(doc.Raw[ls:le]); c >= 0 && ls+c <= offset {
		return false
	}
	return true
}

func propertyMetadataSectionAt(obj *objectfile.ObjectFile, offset int) (objectfile.Section, bool) {
	for _, sec := range obj.Sections {
		if sec.BodyStart <= offset && offset < sec.BodyEnd && propertyMetadataSections[strings.ToUpper(sec.Name)] {
			return sec, true
		}
	}
	return objectfile.Section{}, false
}

// propertyCommentStart returns the index of a // comment that starts outside
// double quotes, or -1.
func propertyCommentStart(line string) int {
	inQuote := false
	for i := 0; i < len(line); i++ {
		switch {
		case line[i] == '"':
			inQuote = !inQuote
		case !inQuote && line[i] == '/' && i+1 < len(line) && line[i+1] == '/':
			return i
		}
	}
	return -1
}

// propertyAssign is a NAME= assignment that starts a property on a line.
type propertyAssign struct {
	name               string // lower-case property name
	nameStart, nameEnd int    // line-relative span of the name
	valStart           int    // line-relative offset just after '='
}

// propertyAssignments lists the NAME= assignments that start at a property
// boundary on line (line start, or after '{', ';' or '}').
func propertyAssignments(line string) []propertyAssign {
	var out []propertyAssign
	for i := 0; i < len(line); {
		if line[i] == '"' {
			i, _ = propertySkipQuoted(line, i)
			continue
		}
		if !propertyIdentByte(line[i]) {
			i++
			continue
		}
		j := i
		for j < len(line) && propertyIdentByte(line[j]) {
			j++
		}
		if !propertyDigit(line[i]) {
			if k := propertySkipBlank(line, j); k < len(line) && line[k] == '=' && propertyBoundaryBefore(line, i) {
				out = append(out, propertyAssign{name: strings.ToLower(line[i:j]), nameStart: i, nameEnd: j, valStart: k + 1})
			}
		}
		i = j
	}
	return out
}

// propertyAssignPieces returns the hoverable parts (name, type word, ID or
// quoted name, or Permissions entries) of one property assignment.
func propertyAssignPieces(line string, a propertyAssign) []propertyObjectRef {
	switch a.name {
	case "permissions":
		return propertyPermissionPieces(line, a.valStart, propertyValueEnd(line, a.valStart))
	case "runobject":
		return propertyValuePieces(line, a, "", propertyRunObjectTypes, true)
	}
	if canon, ok := propertyObjectProps[a.name]; ok {
		return propertyValuePieces(line, a, canon, []string{strings.ToLower(canon)}, false)
	}
	return nil
}

// propertyValuePieces builds the name, optional type word and ID/name pieces of
// a single-reference property value.
func propertyValuePieces(line string, a propertyAssign, defCanon string, words []string, wordRequired bool) []propertyObjectRef {
	v, ok := propertyParseObjectValue(line, a.valStart, defCanon, words, wordRequired)
	if !ok {
		return nil
	}
	pieces := []propertyObjectRef{propertySpanRef(v, a.nameStart, a.nameEnd)}
	if v.wordEnd > v.wordStart {
		pieces = append(pieces, propertySpanRef(v, v.wordStart, v.wordEnd))
	}
	return append(pieces, propertySpanRef(v, v.idStart, v.idEnd))
}

// propertyObjValue is a parsed "[Type] ID" or "[Type] \"Name\"" value. Spans are
// relative to the parsed line or segment.
type propertyObjValue struct {
	canon              string
	wordStart, wordEnd int
	idStart, idEnd     int
	id                 int
	name               string
}

// propertyParseObjectValue reads an optional type word from words, then a number
// or a quoted name. The word is required when wordRequired is set.
func propertyParseObjectValue(line string, pos int, defCanon string, words []string, wordRequired bool) (propertyObjValue, bool) {
	v := propertyObjValue{canon: defCanon}
	k := propertySkipBlank(line, pos)
	wordStart := k
	for k < len(line) && propertyLetter(line[k]) {
		k++
	}
	if propertyHasWord(words, strings.ToLower(line[wordStart:k])) {
		v.canon = hoverCanonicalObjectType(line[wordStart:k])
		v.wordStart, v.wordEnd = wordStart, k
		k = propertySkipBlank(line, k)
	} else if wordRequired {
		return v, false
	} else {
		k = wordStart
	}
	if k >= len(line) {
		return v, false
	}
	switch {
	case propertyDigit(line[k]):
		e := k
		for e < len(line) && propertyDigit(line[e]) {
			e++
		}
		id, err := strconv.Atoi(line[k:e])
		if err != nil || id <= 0 {
			return v, false
		}
		v.id = id
		v.idStart, v.idEnd = k, e
	case line[k] == '"':
		e, closed := propertySkipQuoted(line, k)
		if !closed || e-k <= 2 {
			return v, false
		}
		v.name = propertyUnquote(line[k+1 : e-1])
		v.idStart, v.idEnd = k, e
	default:
		return v, false
	}
	if next := propertySkipBlank(line, v.idEnd); next < len(line) && propertyIdentByte(line[next]) {
		return v, false
	}
	return v, true
}

func propertySpanRef(v propertyObjValue, start, end int) propertyObjectRef {
	return propertyObjectRef{canonType: v.canon, sourceWord: v.canon, id: v.id, name: v.name, spanStart: start, spanEnd: end}
}

// propertyPermissionPieces returns the object word and ID pieces of every
// Permissions entry in line[from:to].
func propertyPermissionPieces(line string, from, to int) []propertyObjectRef {
	var out []propertyObjectRef
	for _, seg := range propertySplitTopLevel(line, from, to) {
		out = append(out, propertyPermissionEntryPieces(line, seg[0], seg[1])...)
	}
	return out
}

func propertyPermissionEntryPieces(line string, s, e int) []propertyObjectRef {
	if s >= e {
		return nil
	}
	v, rights, ok := propertyParsePermissionEntry(line[s:e])
	if !ok {
		return nil
	}
	piece := func(start, end int) propertyObjectRef {
		ref := propertySpanRef(v, s+start, s+end)
		ref.permissions = rights
		return ref
	}
	return []propertyObjectRef{piece(v.wordStart, v.wordEnd), piece(v.idStart, v.idEnd)}
}

// propertyParsePermissionEntry parses one "<ObjType> <ID|\"Name\">[=<rights>]" entry.
func propertyParsePermissionEntry(seg string) (propertyObjValue, string, bool) {
	v, ok := propertyParseObjectValue(seg, 0, "", propertyPermissionTypes, true)
	if !ok {
		return v, "", false
	}
	i := propertySkipBlank(seg, v.idEnd)
	rights := ""
	if i < len(seg) && seg[i] == '=' {
		rs := propertySkipBlank(seg, i+1)
		i = rs
		for i < len(seg) && propertyRightsByte(seg[i]) {
			i++
		}
		rights = strings.ToLower(seg[rs:i])
		i = propertySkipBlank(seg, i)
	}
	return v, rights, i == len(seg)
}

// propertyPieceAt returns the piece whose span contains rel.
func propertyPieceAt(pieces []propertyObjectRef, rel int) (propertyObjectRef, bool) {
	for _, p := range pieces {
		if p.spanStart <= rel && rel < p.spanEnd {
			return p, true
		}
	}
	return propertyObjectRef{}, false
}

func propertyShift(ref propertyObjectRef, base int) propertyObjectRef {
	ref.spanStart += base
	ref.spanEnd += base
	return ref
}

// propertyIsPermissionsContinuation reports whether the line at ls continues a
// multi-line Permissions= value. Every line between the Permissions= line and
// ls must end with a comma, and the nearest property start above must be
// Permissions= inside the same section body.
func propertyIsPermissionsContinuation(raw string, bodyStart, ls int, line string) bool {
	if _, isProp := propertyLeadingName(line); isProp {
		return false
	}
	for p := ls; p > bodyStart; {
		q := strings.LastIndexByte(raw[:p-1], '\n') + 1
		if q < bodyStart {
			return false
		}
		prev := raw[q : p-1]
		p = q
		trimmed := strings.TrimSpace(prev)
		if trimmed == "" {
			continue
		}
		if trimmed[0] == '{' || trimmed[0] == '}' || !strings.HasSuffix(trimmed, ",") {
			return false
		}
		if name, isProp := propertyLeadingName(prev); isProp {
			return name == "permissions"
		}
	}
	return false
}

// propertyLeadingName returns the lower-case property name when s starts with NAME=.
func propertyLeadingName(s string) (string, bool) {
	i := 0
	for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == ';') {
		i++
	}
	if i >= len(s) || propertyDigit(s[i]) {
		return "", false
	}
	j := i
	for j < len(s) && propertyIdentByte(s[j]) {
		j++
	}
	if j == i {
		return "", false
	}
	if k := propertySkipBlank(s, j); k < len(s) && s[k] == '=' {
		return strings.ToLower(s[i:j]), true
	}
	return "", false
}

// propertyValueEnd returns the offset of the first ';' or '}' outside quotes at
// or after from, or len(line).
func propertyValueEnd(line string, from int) int {
	for i := from; i < len(line); {
		switch line[i] {
		case '"':
			i, _ = propertySkipQuoted(line, i)
		case ';', '}':
			return i
		default:
			i++
		}
	}
	return len(line)
}

// propertySplitTopLevel splits line[from:to] at commas outside double quotes.
func propertySplitTopLevel(line string, from, to int) [][2]int {
	var segs [][2]int
	start := from
	for i := from; i < to; {
		switch line[i] {
		case '"':
			i, _ = propertySkipQuoted(line, i)
			continue
		case ',':
			segs = append(segs, [2]int{start, i})
			start = i + 1
		}
		i++
	}
	return append(segs, [2]int{start, to})
}

// propertySkipQuoted returns the index just past the double-quoted run that
// starts at i, honoring "" escapes, and whether the closing quote was found.
func propertySkipQuoted(s string, i int) (int, bool) {
	for j := i + 1; j < len(s); j++ {
		if s[j] == '"' {
			if j+1 < len(s) && s[j+1] == '"' {
				j++
				continue
			}
			return j + 1, true
		}
	}
	return len(s), false
}

func propertySkipBlank(s string, i int) int {
	for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\r') {
		i++
	}
	return i
}

// propertyBoundaryBefore reports whether a property name may start at i: at the
// line start or after '{', ';' or '}' (ignoring blanks).
func propertyBoundaryBefore(line string, i int) bool {
	k := i
	for k > 0 && (line[k-1] == ' ' || line[k-1] == '\t') {
		k--
	}
	return k == 0 || strings.IndexByte("{;}", line[k-1]) >= 0
}

func propertyUnquote(s string) string {
	return strings.ReplaceAll(s, `""`, `"`)
}

func propertyHasWord(words []string, w string) bool {
	for _, x := range words {
		if x == w {
			return true
		}
	}
	return false
}

func propertyLetter(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

func propertyDigit(c byte) bool {
	return c >= '0' && c <= '9'
}

func propertyIdentByte(c byte) bool {
	return propertyLetter(c) || propertyDigit(c) || c == '_' || c >= 0x80
}

func propertyRightsByte(c byte) bool {
	return strings.IndexByte("rimdxRIMDX", c) >= 0
}
