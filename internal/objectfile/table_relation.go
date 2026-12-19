package objectfile

import (
	"strconv"
	"strings"
)

// TableRelation is the parsed form of a Table field's TableRelation property.
// Only a single unconditional relation target (optional explicit field, no
// IF/ELSE/WHERE clauses) is considered usable by schema checks: Valid is true
// only for that conservative shape, so callers never guess on conditional or
// ambiguous relations.
type TableRelation struct {
	Raw             string // trimmed property value text
	Offset          int    // byte offset of the property name in ObjectFile.Raw
	TargetTableID   int    // numeric table ID from standard NAV exports, or 0
	TargetTableName string // quoted/unquoted target table name, or ""
	TargetFieldName string // optional explicit target field name, or ""
	Conditional     bool   // IF/ELSE/WHERE or another non-simple clause was present
	Valid           bool   // simple single unconditional target parsed cleanly
}

// ParseTableRelation parses a raw C/AL TableRelation property value. Standard
// NAV exports may reference the target table by numeric table ID
// ("TableRelation=27") or by name ("TableRelation=Customer" or
// `TableRelation="Customer"."No."`); an explicit target field after '.' is
// optional. Conditional relations (IF ... ELSE ...), WHERE filters, multiple
// targets and malformed values are left Valid=false.
func ParseTableRelation(raw string) TableRelation {
	rel := TableRelation{Raw: strings.TrimSpace(raw)}
	s := rel.Raw
	if s == "" {
		return rel
	}
	pos := skipRelationSpace(s, 0)
	if startsRelationKeyword(s[pos:], "IF") || startsRelationKeyword(s[pos:], "ELSE") {
		rel.Conditional = true
		return rel
	}

	table, next, quoted, ok := readRelationToken(s, pos)
	if !ok {
		return rel
	}
	pos = next
	if quoted {
		rel.TargetTableName = table
	} else if id, err := strconv.Atoi(table); err == nil && id > 0 {
		rel.TargetTableID = id
	} else {
		rel.TargetTableName = table
	}

	afterTable := pos
	pos = skipRelationSpace(s, pos)
	if pos < len(s) && s[pos] == '.' {
		pos = skipRelationSpace(s, pos+1)
		field, next, _, ok := readRelationToken(s, pos)
		if !ok {
			return clearInvalidRelation(rel, false)
		}
		rel.TargetFieldName = field
		pos = next
	} else {
		pos = afterTable
	}

	pos = skipRelationSpace(s, pos)
	if pos != len(s) {
		rest := s[pos:]
		conditional := startsRelationKeyword(rest, "WHERE") || startsRelationKeyword(rest, "IF") ||
			startsRelationKeyword(rest, "ELSE") || strings.Contains(strings.ToUpper(rest), "ELSE")
		return clearInvalidRelation(rel, conditional)
	}
	if rel.TargetTableID == 0 && rel.TargetTableName == "" {
		return clearInvalidRelation(rel, false)
	}
	rel.Valid = true
	return rel
}

func clearInvalidRelation(rel TableRelation, conditional bool) TableRelation {
	rel.TargetTableID = 0
	rel.TargetTableName = ""
	rel.TargetFieldName = ""
	rel.Valid = false
	rel.Conditional = conditional
	return rel
}

func skipRelationSpace(s string, pos int) int {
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

func startsRelationKeyword(s, keyword string) bool {
	if len(s) < len(keyword) || !strings.EqualFold(s[:len(keyword)], keyword) {
		return false
	}
	if len(s) == len(keyword) {
		return true
	}
	c := s[len(keyword)]
	return !((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_')
}

// readRelationToken reads a quoted C/AL identifier (with "" escapes) or an
// unquoted name/table-ID token up to relation syntax delimiters.
func readRelationToken(s string, pos int) (token string, next int, quoted bool, ok bool) {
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

// TableNameLookup builds a resolver once per mutable inventory snapshot,
// or once per workspace for an immutable inventory. Keep the map private.
func (idx *WorkspaceIndex) TableNameLookup() func(string) int {
	var names map[string]int
	if idx != nil && idx.frozen {
		idx.tableNamesOnce.Do(func() { idx.tableNames = idx.tableNameIndex() })
		names = idx.tableNames
	} else {
		names = idx.tableNameIndex()
	}
	return func(name string) int { return names[strings.ToLower(name)] }
}

// tableNameIndex returns a read-only snapshot mapping lowercased table names
// to table IDs known unambiguously to the workspace index. Names come from
// already-loaded table schemas (exact object names) and, for not-yet-loaded
// tables, from paths matching the configured file naming template. It never
// reads object file contents, never mutates the workspace index, and omits
// names shared by multiple table IDs (ambiguous).
func (idx *WorkspaceIndex) tableNameIndex() map[string]int {
	if idx == nil {
		return nil
	}
	idx.mu.RLock()
	defer idx.mu.RUnlock()

	names := make(map[string]int)
	ambiguous := make(map[string]bool)
	add := func(name string, id int) {
		if name == "" || id <= 0 {
			return
		}
		key := strings.ToLower(name)
		if ambiguous[key] {
			return
		}
		if existing, ok := names[key]; ok && existing != id {
			delete(names, key)
			ambiguous[key] = true
			return
		}
		names[key] = id
	}

	knownIDs := make(map[int]bool)
	for key, schema := range idx.byKey {
		if key.objectType != "Table" {
			continue
		}
		knownIDs[key.id] = true
		if schema != nil && schema.TableName != "" {
			add(schema.TableName, key.id)
		}
	}
	for key := range idx.loaded {
		if key.objectType == "Table" {
			knownIDs[key.id] = true
		}
	}
	for key, path := range idx.byPath {
		if key.objectType != "Table" || knownIDs[key.id] || path == "" {
			continue
		}
		if objType, id, name, ok := idx.naming.ParseFilename(path); ok && strings.EqualFold(objType, "Table") && id == key.id && name != "" {
			add(name, id)
			continue
		}
		if name := idx.headerNames[key]; name != "" {
			add(name, key.id)
		}
	}
	return names
}
