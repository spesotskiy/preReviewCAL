package rules

import (
	"strconv"
	"strings"

	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/objectfile"
)

// CAL084 (metadata-refs, check-only): validate field references in a Table's
// metadata against the fields actually declared in FIELDS.
//
//  1. KEYS: every key field must exist in the table's own FIELDS.
//  2. TableRelation: when an explicit target field is named and the target
//     table resolves (self, workspace index, or a virtual/system table), that
//     field must exist in the target table. A relation without an explicit
//     field implicitly targets the primary key and is never flagged.
//  3. CalcFormula: for Lookup/Sum/Min/Max/Average the "Table.Field" target
//     field must exist when the target table resolves the same way. Count and
//     Exist name only a table (no target field) and are never flagged.
//
// The rule is conservative by design: an unresolvable target table (not the
// current object, not in the workspace index, not a known virtual table) is
// skipped silently, so it never reports false positives on incomplete
// workspaces. All diagnostics are SeverityError with Fixed=false.
func runMetadataRefsCheck(obj *objectfile.ObjectFile, ws *objectfile.WorkspaceIndex, fscope *diffscope.FileScope) []Diagnostic {
	if obj == nil || !strings.EqualFold(obj.ObjectType, "Table") {
		return nil
	}
	resolver := &cal084Resolver{
		obj:        obj,
		ws:         ws,
		byID:       make(map[int]*objectfile.TableSchema),
		byName:     make(map[string]*objectfile.TableSchema),
		virtualIdx: make(map[string]*objectfile.TableSchema),
	}
	schema := objectfile.SchemaFromObject(obj)

	var diags []Diagnostic
	diags = append(diags, cal084CheckKeys(obj, schema, fscope)...)
	diags = append(diags, cal084CheckTableRelations(obj, resolver, fscope)...)
	diags = append(diags, cal084CheckCalcFormulas(obj, resolver, fscope)...)
	return diags
}

// cal084LineChanged reports whether a diagnostic at line may be emitted under
// fscope: full-file mode (or a nil scope) always reports, diff mode only on
// changed lines.
func cal084LineChanged(fscope *diffscope.FileScope, line int) bool {
	if fscope == nil || !fscope.HasDiff() {
		return true
	}
	return fscope.LineChanged(line)
}

// cal084SchemaHasField is schema.HasField plus tolerance for field names that
// stay double-quoted in TableField.Name (NAV exports may quote them).
func cal084SchemaHasField(schema *objectfile.TableSchema, name string) bool {
	if schema == nil || strings.TrimSpace(name) == "" {
		return true // caller guards nil schemas; never flag on empty
	}
	if schema.HasField(name) {
		return true
	}
	quoted := `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
	return schema.HasField(quoted)
}

func cal084CheckKeys(obj *objectfile.ObjectFile, schema *objectfile.TableSchema, fscope *diffscope.FileScope) []Diagnostic {
	if schema == nil {
		return nil
	}
	var diags []Diagnostic
	for _, sec := range obj.Sections {
		if !strings.EqualFold(sec.Name, "KEYS") {
			continue
		}
		if sec.BodyStart < 0 || sec.BodyEnd > len(obj.Raw) || sec.BodyStart >= sec.BodyEnd {
			continue
		}
		body := obj.Raw[sec.BodyStart:sec.BodyEnd]
		for _, span := range objectfile.ExtractKeyFieldSpans(body) {
			name := strings.TrimSpace(span.Name)
			if name == "" {
				continue
			}
			if cal084SchemaHasField(schema, name) {
				continue
			}
			start := sec.BodyStart + span.Start
			end := sec.BodyStart + span.End
			line := obj.LineOfOffset(start)
			if !cal084LineChanged(fscope, line) {
				continue
			}
			diags = append(diags, newDiag(config.RuleMetadataRefs, SeverityError, line, false,
				i18n.MsgCAL084KeyFieldNotFound, name, obj.ObjectID, obj.ObjectName).
				withSpan(start, end))
		}
	}
	return diags
}

// cal084Resolver resolves target table schemas by numeric ID or by name from
// the current object, the workspace index, or the virtual/system table
// registry. Results (including misses) are cached per check invocation.
type cal084Resolver struct {
	obj        *objectfile.ObjectFile
	ws         *objectfile.WorkspaceIndex
	byNameFn   func(string) int
	byNameInit bool
	byID       map[int]*objectfile.TableSchema
	byName     map[string]*objectfile.TableSchema
	virtualIdx map[string]*objectfile.TableSchema
	virtualOK  bool
}

func (r *cal084Resolver) resolveID(id int) *objectfile.TableSchema {
	if id <= 0 {
		return nil
	}
	if schema, ok := r.byID[id]; ok {
		return schema
	}
	var schema *objectfile.TableSchema
	if r.obj != nil && r.obj.ObjectID == id && strings.EqualFold(r.obj.ObjectType, "Table") {
		schema = objectfile.SchemaFromObject(r.obj)
	} else if r.ws != nil && !r.ws.AmbiguousID("Table", id) {
		schema = r.ws.LookupObject("Table", id)
		if schema != nil && (schema.TableID != id || !strings.EqualFold(schema.ObjectType, "Table")) {
			schema = nil
		}
	}
	if schema == nil {
		schema = objectfile.LookupVirtualTable(id)
	}
	r.byID[id] = schema
	return schema
}

func (r *cal084Resolver) resolveName(name string) *objectfile.TableSchema {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil
	}
	key := strings.ToLower(name)
	if schema, ok := r.byName[key]; ok {
		return schema
	}
	var schema *objectfile.TableSchema
	selfMatch := r.obj != nil && strings.EqualFold(r.obj.ObjectType, "Table") && strings.EqualFold(r.obj.ObjectName, name)
	if selfMatch {
		// Conservative: when a *different* workspace table shares the name,
		// the reference is ambiguous and must be skipped.
		collision := false
		if r.ws != nil {
			if id := r.lookupNameID(name); id > 0 && id != r.obj.ObjectID {
				collision = true
			}
		}
		if !collision {
			schema = objectfile.SchemaFromObject(r.obj)
		}
	} else if r.ws != nil {
		if id := r.lookupNameID(name); id > 0 {
			schema = r.resolveID(id)
			// A file name is only a hint; verify the OBJECT header name.
			if schema == nil || !strings.EqualFold(schema.TableName, name) {
				schema = nil
			}
		}
	}
	if schema == nil {
		schema = r.virtualByName(key)
	}
	r.byName[key] = schema
	return schema
}

func (r *cal084Resolver) lookupNameID(name string) int {
	if r.ws == nil {
		return 0
	}
	if !r.byNameInit {
		r.byNameFn = r.ws.TableNameLookup()
		r.byNameInit = true
	}
	if r.byNameFn == nil {
		return 0
	}
	return r.byNameFn(name)
}

// virtualByName finds a virtual/system table schema by (lowercased) name by
// probing the known virtual ID range through the exported registry lookup.
// Unknown names simply miss, which keeps the caller silent (no FP).
func (r *cal084Resolver) virtualByName(lowerName string) *objectfile.TableSchema {
	if !r.virtualOK {
		for id := 2000000000; id <= 2000000999; id++ {
			if schema := objectfile.LookupVirtualTable(id); schema != nil && schema.TableName != "" {
				r.virtualIdx[strings.ToLower(schema.TableName)] = schema
			}
		}
		r.virtualOK = true
	}
	return r.virtualIdx[lowerName]
}

func (r *cal084Resolver) resolve(ref cal084TargetRef) *objectfile.TableSchema {
	if ref.tableID > 0 {
		return r.resolveID(ref.tableID)
	}
	if ref.tableName != "" {
		return r.resolveName(ref.tableName)
	}
	return nil
}

// cal084TargetRef is one parsed "Table[.Field]" reference. Offsets are
// absolute byte offsets in ObjectFile.Raw; fieldStart is -1 when the
// reference names no explicit field.
type cal084TargetRef struct {
	tableName  string
	tableID    int
	fieldName  string
	fieldStart int
	fieldEnd   int
	where      string // target-side filters, used only for dependency selection
	hasField   bool
}

func cal084CheckTableRelations(obj *objectfile.ObjectFile, resolver *cal084Resolver, fscope *diffscope.FileScope) []Diagnostic {
	var diags []Diagnostic
	for i := range obj.TableFields {
		field := &obj.TableFields[i]
		rel := field.TableRelation
		if rel == nil || strings.TrimSpace(rel.Raw) == "" {
			continue
		}
		refs, conditional := cal084ParseRelationRefs(obj, rel)
		if len(refs) == 0 {
			continue
		}
		// The objectfile parser only marks simple unconditional relations
		// Valid; anything else it rejected (WHERE filters, malformed or
		// duplicate properties) is skipped unless we positively parsed an
		// IF/ELSE conditional chain from the raw text.
		if !rel.Valid && !conditional {
			continue
		}
		for _, ref := range refs {
			if !ref.hasField || strings.TrimSpace(ref.fieldName) == "" {
				continue // implicit primary-key relation: nothing to check
			}
			schema := resolver.resolve(ref)
			if schema == nil {
				continue // unknown target table: never flag
			}
			if cal084SchemaHasField(schema, ref.fieldName) {
				continue
			}
			line := obj.LineOfOffset(ref.fieldStart)
			if !cal084LineChanged(fscope, line) {
				continue
			}
			diags = append(diags, newDiag(config.RuleMetadataRefs, SeverityError, line, false,
				i18n.MsgCAL084RelationFieldNotFound,
				field.Name, ref.fieldName, schema.TableID, schema.TableName).
				withSpan(ref.fieldStart, ref.fieldEnd))
		}
	}
	return diags
}

// cal084ParseRelationRefs parses every branch target of a TableRelation raw
// value (simple, WHERE-filtered, and IF ... ELSE ... chains). It returns the
// refs and whether an IF/ELSE conditional was present. Malformed input
// yields no refs for the offending branch.
func cal084ParseRelationRefs(obj *objectfile.ObjectFile, rel *objectfile.TableRelation) ([]cal084TargetRef, bool) {
	s := rel.Raw
	base := cal084RelationValueBase(obj, rel)
	if base < 0 {
		// Fall back to the parsed fields of a Valid simple relation; the
		// span then covers the property name.
		if rel.Valid && (rel.TargetTableID > 0 || rel.TargetTableName != "") {
			ref := cal084TargetRef{
				tableName: rel.TargetTableName, tableID: rel.TargetTableID,
				fieldName: rel.TargetFieldName, fieldStart: rel.Offset, fieldEnd: rel.Offset,
			}
			if strings.TrimSpace(rel.TargetFieldName) != "" {
				ref.hasField = true
				ref.fieldStart = rel.Offset
				ref.fieldEnd = rel.Offset + len("TableRelation")
			}
			return []cal084TargetRef{ref}, false
		}
		return nil, false
	}

	refs, conditional := cal084ParseRelationBranches(s, base)
	return refs, conditional
}

// cal084RelationValueBase returns the absolute offset of the first byte of the
// trimmed TableRelation value in obj.Raw, or -1 when it cannot be verified.
func cal084RelationValueBase(obj *objectfile.ObjectFile, rel *objectfile.TableRelation) int {
	if obj == nil || rel == nil || rel.Offset < 0 || rel.Offset > len(obj.Raw) {
		return -1
	}
	rest := obj.Raw[rel.Offset:]
	eq := strings.IndexByte(rest, '=')
	if eq < 0 {
		return -1
	}
	start := rel.Offset + eq + 1
	for start < len(obj.Raw) && (obj.Raw[start] == ' ' || obj.Raw[start] == '\t' || obj.Raw[start] == '\r' || obj.Raw[start] == '\n') {
		start++
	}
	if start+len(rel.Raw) > len(obj.Raw) || obj.Raw[start:start+len(rel.Raw)] != rel.Raw {
		return -1
	}
	return start
}

func cal084ParseRelationBranches(s string, base int) ([]cal084TargetRef, bool) {
	var refs []cal084TargetRef
	conditional := false
	pos := cal084SkipSpace(s, 0)
	for pos < len(s) {
		branchRefs, next, isCond, ok := cal084ParseRelationBranch(s, base, pos)
		if !ok {
			if len(refs) == 0 {
				return nil, false
			}
			break
		}
		conditional = conditional || isCond
		refs = append(refs, branchRefs)
		pos = cal084SkipSpace(s, next)
		if cal084StartsKeyword(s[pos:], "ELSE") {
			conditional = true
			pos = cal084SkipSpace(s, pos+len("ELSE"))
			continue
		}
		break
	}
	return refs, conditional
}

// cal084ParseRelationBranch parses one branch: an optional
// "IF (<condition>)", one "Table[.Field]" target, and an optional
// "WHERE (<filter>)".
func cal084ParseRelationBranch(s string, base int, pos int) (cal084TargetRef, int, bool, bool) {
	isCond := false
	pos = cal084SkipSpace(s, pos)
	if cal084StartsKeyword(s[pos:], "IF") {
		after := cal084SkipSpace(s, pos+len("IF"))
		if after >= len(s) || s[after] != '(' {
			return cal084TargetRef{}, pos, false, false
		}
		end := cal084SkipBalanced(s, after)
		if end < 0 {
			return cal084TargetRef{}, pos, false, false
		}
		isCond = true
		pos = cal084SkipSpace(s, end)
	}
	ref, next, ok := cal084ParseTargetRef(s, base, pos)
	if !ok {
		return cal084TargetRef{}, pos, isCond, false
	}
	pos = cal084SkipSpace(s, next)
	if cal084StartsKeyword(s[pos:], "WHERE") {
		after := cal084SkipSpace(s, pos+len("WHERE"))
		if after < len(s) && s[after] == '(' {
			if end := cal084SkipBalanced(s, after); end >= 0 {
				ref.where = s[after+1 : end-1]
				pos = end
			} else {
				return cal084TargetRef{}, pos, isCond, false
			}
		}
	}
	return ref, pos, isCond, true
}

// cal084ParseTargetRef parses one "Table[.Field]" reference at pos. The table
// part may be a quoted name, an unquoted name, or a numeric table ID; the
// field part (after a '.') may be quoted or unquoted.
func cal084ParseTargetRef(s string, base int, pos int) (cal084TargetRef, int, bool) {
	ref := cal084TargetRef{fieldStart: -1, fieldEnd: -1}
	table, tableEnd, tableQuoted, ok := cal084ReadToken(s, pos)
	if !ok || strings.TrimSpace(table) == "" {
		return ref, pos, false
	}
	if !tableQuoted {
		if id, err := strconv.Atoi(strings.TrimSpace(table)); err == nil && id > 0 {
			ref.tableID = id
		} else {
			ref.tableName = table
		}
	} else {
		ref.tableName = table
	}
	pos = cal084SkipSpace(s, tableEnd)
	if pos < len(s) && s[pos] == '.' {
		fieldPos := cal084SkipSpace(s, pos+1)
		field, fieldEnd, _, ok := cal084ReadFieldToken(s, fieldPos)
		if !ok || strings.TrimSpace(field) == "" {
			return ref, pos, false
		}
		ref.fieldName = field
		ref.fieldStart = base + fieldPos
		ref.fieldEnd = base + fieldEnd
		ref.hasField = true
		return ref, fieldEnd, true
	}
	return ref, tableEnd, true
}

// --- CalcFormula ------------------------------------------------------------

type cal084CalcRef struct {
	sourceField string
	ref         cal084TargetRef
}

func cal084CheckCalcFormulas(obj *objectfile.ObjectFile, resolver *cal084Resolver, fscope *diffscope.FileScope) []Diagnostic {
	var diags []Diagnostic
	for _, calc := range cal084ExtractCalcFormulas(obj, false) {
		ref := calc.ref
		if !ref.hasField || strings.TrimSpace(ref.fieldName) == "" {
			continue
		}
		schema := resolver.resolve(ref)
		if schema == nil {
			continue // unknown target table: never flag
		}
		if cal084SchemaHasField(schema, ref.fieldName) {
			continue
		}
		line := obj.LineOfOffset(ref.fieldStart)
		if !cal084LineChanged(fscope, line) {
			continue
		}
		diags = append(diags, newDiag(config.RuleMetadataRefs, SeverityError, line, false,
			i18n.MsgCAL084CalcFormulaFieldNotFound,
			calc.sourceField, ref.fieldName, schema.TableID, schema.TableName).
			withSpan(ref.fieldStart, ref.fieldEnd))
	}
	return diags
}

// cal084ExtractCalcFormulas scans the FIELDS section for CalcFormula
// properties (TableField does not retain them) and parses each target field
// reference. Dependency selection also needs WHERE clauses on Count/Exist.
func cal084ExtractCalcFormulas(obj *objectfile.ObjectFile, dependencies bool) []cal084CalcRef {
	var out []cal084CalcRef
	for _, sec := range obj.Sections {
		if !strings.EqualFold(sec.Name, "FIELDS") {
			continue
		}
		if sec.BodyStart < 0 || sec.BodyEnd > len(obj.Raw) || sec.BodyStart >= sec.BodyEnd {
			continue
		}
		body := obj.Raw[sec.BodyStart:sec.BodyEnd]
		for _, entry := range cal084BraceEntries(body) {
			sourceField := cal084FieldEntryName(entry.body)
			start := sec.BodyStart + entry.bodyStart
			if dependencies && (sourceField == "" || metadataInLineComment(obj.Raw, start)) {
				continue
			}
			for _, prop := range cal084FindProperties(entry.body, "calcformula") {
				base := start + prop.valueStart
				if dependencies && metadataInLineComment(obj.Raw, base) {
					continue
				}
				ref, ok := cal084ParseCalcFormula(prop.value, base, dependencies)
				if !ok {
					continue
				}
				out = append(out, cal084CalcRef{sourceField: sourceField, ref: ref})
			}
		}
	}
	return out
}

type cal084Entry struct {
	body      string
	bodyStart int // offset of body within the section body
}

// cal084BraceEntries returns the top-level "{ ... }" entries of a section
// body, honoring quotes and // line comments.
func cal084BraceEntries(body string) []cal084Entry {
	var out []cal084Entry
	i := 0
	for i < len(body) {
		if body[i] != '{' {
			i++
			continue
		}
		start := i
		depth := 0
		inSingle, inDouble := false, false
		end := -1
		for j := start; j < len(body); j++ {
			c := body[j]
			if inSingle {
				if c == '\r' || c == '\n' {
					inSingle = false
					continue
				}
				if c == '\'' {
					if j+1 < len(body) && body[j+1] == '\'' {
						j++
						continue
					}
					inSingle = false
				}
				continue
			}
			if inDouble {
				if c == '\r' || c == '\n' {
					inDouble = false
					continue
				}
				if c == '"' {
					if j+1 < len(body) && body[j+1] == '"' {
						j++
						continue
					}
					inDouble = false
				}
				continue
			}
			if c == '/' && j+1 < len(body) && body[j+1] == '/' {
				for j < len(body) && body[j] != '\n' {
					j++
				}
				continue
			}
			switch c {
			case '\'':
				inSingle = true
			case '"':
				inDouble = true
			case '{':
				depth++
			case '}':
				depth--
				if depth == 0 {
					end = j
				}
			}
			if end >= 0 {
				break
			}
		}
		if end < 0 {
			break
		}
		out = append(out, cal084Entry{body: body[start+1 : end], bodyStart: start + 1})
		i = end + 1
	}
	return out
}

// cal084FieldEntryName extracts the field name (third ';'-separated column)
// of a FIELDS entry, unquoting it when needed.
func cal084FieldEntryName(entry string) string {
	parts := cal084SplitFields(entry, 3)
	if len(parts) < 3 {
		return ""
	}
	return cal084UnquoteIdent(strings.TrimSpace(parts[2]))
}

// cal084SplitFields splits s at ';' separators that sit outside quotes and at
// zero paren/bracket depth, returning at most limit segments (the last one
// absorbs the rest). Callers only use the leading columns, so trigger bodies
// after them cannot corrupt the name column.
func cal084SplitFields(s string, limit int) []string {
	var parts []string
	start := 0
	paren, bracket := 0, 0
	inSingle, inDouble := false, false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if inSingle {
			if c == '\'' {
				if i+1 < len(s) && s[i+1] == '\'' {
					i++
					continue
				}
				inSingle = false
			}
			continue
		}
		if inDouble {
			if c == '"' {
				if i+1 < len(s) && s[i+1] == '"' {
					i++
					continue
				}
				inDouble = false
			}
			continue
		}
		switch c {
		case '\'':
			inSingle = true
		case '"':
			inDouble = true
		case '(':
			paren++
		case ')':
			if paren > 0 {
				paren--
			}
		case '[':
			bracket++
		case ']':
			if bracket > 0 {
				bracket--
			}
		case ';':
			if paren == 0 && bracket == 0 {
				parts = append(parts, s[start:i])
				if limit > 0 && len(parts) >= limit {
					return parts
				}
				start = i + 1
			}
		}
	}
	parts = append(parts, s[start:])
	return parts
}

type cal084Property struct {
	valueStart int // offset of the value within the scanned string
	value      string
}

// cal084FindProperties finds "<name>=<value>" properties at paren/bracket
// depth zero (outside quotes and // comments). A value runs until the next
// depth-zero ';' or the end of the entry body.
func cal084FindProperties(entry string, lowerName string) []cal084Property {
	var out []cal084Property
	paren, bracket := 0, 0
	inSingle, inDouble := false, false
	for i := 0; i < len(entry); i++ {
		c := entry[i]
		if inSingle {
			if c == '\'' {
				if i+1 < len(entry) && entry[i+1] == '\'' {
					i++
					continue
				}
				inSingle = false
			}
			continue
		}
		if inDouble {
			if c == '"' {
				if i+1 < len(entry) && entry[i+1] == '"' {
					i++
					continue
				}
				inDouble = false
			}
			continue
		}
		if c == '/' && i+1 < len(entry) && entry[i+1] == '/' {
			for i < len(entry) && entry[i] != '\n' {
				i++
			}
			continue
		}
		switch c {
		case '\'':
			inSingle = true
			continue
		case '"':
			inDouble = true
			continue
		case '(':
			paren++
			continue
		case ')':
			if paren > 0 {
				paren--
			}
			continue
		case '[':
			bracket++
			continue
		case ']':
			if bracket > 0 {
				bracket--
			}
			continue
		}
		if paren != 0 || bracket != 0 {
			continue
		}
		// Property name must start at a word boundary.
		if i > 0 && cal084IsIdentChar(entry[i-1]) {
			continue
		}
		if len(entry)-i < len(lowerName) || !strings.EqualFold(entry[i:i+len(lowerName)], lowerName) {
			continue
		}
		after := i + len(lowerName)
		if after < len(entry) && cal084IsIdentChar(entry[after]) {
			continue
		}
		eq := cal084SkipSpace(entry, after)
		if eq >= len(entry) || entry[eq] != '=' {
			continue
		}
		if eq+1 < len(entry) && entry[eq+1] == '=' {
			continue // comparison, not a property assignment
		}
		valueStart := cal084SkipSpace(entry, eq+1)
		valueEnd := cal084CalcValueEnd(entry, valueStart)
		out = append(out, cal084Property{valueStart: valueStart, value: entry[valueStart:valueEnd]})
		i = valueEnd - 1 // loop increment moves past the terminator
	}
	return out
}

// cal084CalcValueEnd returns the end of a property value starting at pos: the
// next ';' at paren/bracket depth zero outside quotes, or len(s).
func cal084CalcValueEnd(s string, pos int) int {
	paren, bracket := 0, 0
	inSingle, inDouble := false, false
	for i := pos; i < len(s); i++ {
		c := s[i]
		if inSingle {
			if c == '\'' {
				if i+1 < len(s) && s[i+1] == '\'' {
					i++
					continue
				}
				inSingle = false
			}
			continue
		}
		if inDouble {
			if c == '"' {
				if i+1 < len(s) && s[i+1] == '"' {
					i++
					continue
				}
				inDouble = false
			}
			continue
		}
		switch c {
		case '\'':
			inSingle = true
		case '"':
			inDouble = true
		case '(':
			paren++
		case ')':
			if paren > 0 {
				paren--
			}
		case '[':
			bracket++
		case ']':
			if bracket > 0 {
				bracket--
			}
		case ';':
			if paren == 0 && bracket == 0 {
				return i
			}
		}
	}
	return len(s)
}

// cal084ParseCalcFormula parses a CalcFormula value of the forms
//
//	[-]Lookup|Sum|Min|Max|Average(Table.Field [WHERE (...)]...)
//	[-]Count|Exist(Table [WHERE (...)]...)
//
// Only the first group carries an explicit target field checked by CAL084.
// base is the absolute offset of value[0] in ObjectFile.Raw.
func cal084ParseCalcFormula(value string, base int, dependencies bool) (cal084TargetRef, bool) {
	ref := cal084TargetRef{fieldStart: -1, fieldEnd: -1}
	pos := cal084SkipSpace(value, 0)
	if pos < len(value) && value[pos] == '-' {
		pos = cal084SkipSpace(value, pos+1)
	}
	// Function name.
	start := pos
	for pos < len(value) && cal084IsIdentChar(value[pos]) {
		pos++
	}
	if pos == start {
		return ref, false
	}
	fn := strings.ToLower(value[start:pos])
	switch fn {
	case "lookup", "sum", "min", "max", "average":
		// carries a target field
	case "count", "exist":
		if !dependencies {
			return ref, false
		} // Only WHERE may refer to a field.
	default:
		return ref, false
	}
	pos = cal084SkipSpace(value, pos)
	if pos >= len(value) || value[pos] != '(' {
		return ref, false
	}
	pos = cal084SkipSpace(value, pos+1)
	ref, next, ok := cal084ParseTargetRef(value, base, pos)
	if !ok || (!ref.hasField && fn != "count" && fn != "exist") {
		return ref, false
	}
	pos = cal084SkipSpace(value, next)
	if dependencies && cal084StartsKeyword(value[pos:], "WHERE") {
		after := cal084SkipSpace(value, pos+len("WHERE"))
		if after < len(value) && value[after] == '(' {
			if end := cal084SkipBalanced(value, after); end >= 0 {
				ref.where = value[after+1 : end-1]
			}
		}
	}
	return ref, true
}

// --- small shared scanners ---------------------------------------------------

func cal084SkipSpace(s string, pos int) int {
	for pos < len(s) {
		switch s[pos] {
		case ' ', '\t', '\r', '\n':
			pos++
		default:
			return pos
		}
	}
	return pos
}

func cal084IsIdentChar(c byte) bool {
	return (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_'
}

func cal084StartsKeyword(s, keyword string) bool {
	if len(s) < len(keyword) || !strings.EqualFold(s[:len(keyword)], keyword) {
		return false
	}
	if len(s) == len(keyword) {
		return true
	}
	return !cal084IsIdentChar(s[len(keyword)])
}

// cal084SkipBalanced returns the index just past the ')' matching the '(' at
// pos, honoring single/double quotes, or -1 when unbalanced.
func cal084SkipBalanced(s string, pos int) int {
	depth := 0
	inSingle, inDouble := false, false
	for i := pos; i < len(s); i++ {
		c := s[i]
		if inSingle {
			if c == '\'' {
				if i+1 < len(s) && s[i+1] == '\'' {
					i++
					continue
				}
				inSingle = false
			}
			continue
		}
		if inDouble {
			if c == '"' {
				if i+1 < len(s) && s[i+1] == '"' {
					i++
					continue
				}
				inDouble = false
			}
			continue
		}
		switch c {
		case '\'':
			inSingle = true
		case '"':
			inDouble = true
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return i + 1
			}
			if depth < 0 {
				return -1
			}
		}
	}
	return -1
}

// cal084ReadToken reads a quoted ("..." with "" escapes) or unquoted C/AL
// identifier starting at pos. Unquoted tokens stop at whitespace and relation
// syntax delimiters, so a '.' inside quotes never splits a name.
func cal084ReadToken(s string, pos int) (string, int, bool, bool) {
	if pos >= len(s) {
		return "", pos, false, false
	}
	if s[pos] == '"' {
		var b strings.Builder
		for i := pos + 1; i < len(s); i++ {
			if s[i] == '"' {
				if i+1 < len(s) && s[i+1] == '"' {
					b.WriteByte('"')
					i++
					continue
				}
				if b.Len() == 0 {
					return "", i + 1, true, false
				}
				return b.String(), i + 1, true, true
			}
			b.WriteByte(s[i])
		}
		return "", pos, true, false
	}
	start := pos
	for pos < len(s) {
		switch s[pos] {
		case ' ', '\t', '\r', '\n', '.', '(', ')', ',', ';', '=', '"', '\'':
			if pos == start {
				return "", pos, false, false
			}
			return s[start:pos], pos, false, true
		}
		pos++
	}
	if pos == start {
		return "", pos, false, false
	}
	return s[start:pos], pos, false, true
}

// cal084ReadFieldToken reads a quoted or unquoted target field name after the
// Table.Field dot. Unlike cal084ReadToken, unquoted NAV field names may contain
// or end with '.' (for example "Sales Header".No. WHERE (...)).
func cal084ReadFieldToken(s string, pos int) (string, int, bool, bool) {
	if pos >= len(s) {
		return "", pos, false, false
	}
	if s[pos] == '"' {
		return cal084ReadToken(s, pos)
	}
	start := pos
	for pos < len(s) {
		switch s[pos] {
		case ' ', '\t', '\r', '\n', '(', ')', ',', ';', '=', '"', '\'':
			if pos == start {
				return "", pos, false, false
			}
			return s[start:pos], pos, false, true
		}
		pos++
	}
	if pos == start {
		return "", pos, false, false
	}
	return s[start:pos], pos, false, true
}

func cal084UnquoteIdent(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		return strings.ReplaceAll(s[1:len(s)-1], `""`, `"`)
	}
	return s
}
