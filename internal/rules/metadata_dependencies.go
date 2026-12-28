package rules

import (
	"strconv"
	"strings"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/objectfile"
)

// ReferencesMetadata reports whether obj contains a metadata reference to the
// owner element accepted by match. It covers [EventSubscriber] subscriptions
// (CAL072) and Table TableRelation/CalcFormula properties (CAL084), including
// target-table fields used in WHERE filters. match is called only for
// references whose owner resolves through obj or ws, with the canonical owner
// type, numeric object ID, kind ("field" or "event"), and the unquoted element
// name. It returns true on the first matching reference.
func ReferencesMetadata(obj *objectfile.ObjectFile, ws *objectfile.WorkspaceIndex, match func(ownerType string, ownerID int, kind, name string) bool) bool {
	if obj == nil || match == nil {
		return false
	}
	if metadataEventReferences(obj, ws, match) {
		return true
	}
	if !strings.EqualFold(obj.ObjectType, "Table") {
		return false
	}
	resolver := &cal084Resolver{
		obj:        obj,
		ws:         ws,
		byID:       make(map[int]*objectfile.TableSchema),
		byName:     make(map[string]*objectfile.TableSchema),
		virtualIdx: make(map[string]*objectfile.TableSchema),
	}
	for i := range obj.TableFields {
		rel := obj.TableFields[i].TableRelation
		if rel == nil || strings.TrimSpace(rel.Raw) == "" || metadataInLineComment(obj.Raw, rel.Offset) {
			continue
		}
		for _, target := range metadataRelationTargets(obj, rel) {
			schema := resolver.resolve(target.ref)
			if schema == nil {
				continue
			}
			ownerType := metadataOwnerType(schema, "Table")
			if target.ref.hasField && metadataMatchField(match, ownerType, schema.TableID, target.ref.fieldName) {
				return true
			}
			for _, field := range target.whereFields {
				if metadataMatchField(match, ownerType, schema.TableID, field) {
					return true
				}
			}
		}
	}
	for _, target := range metadataCalcTargets(obj) {
		schema := resolver.resolve(target.ref)
		if schema == nil {
			continue
		}
		ownerType := metadataOwnerType(schema, "Table")
		if target.ref.hasField && metadataMatchField(match, ownerType, schema.TableID, target.ref.fieldName) {
			return true
		}
		for _, field := range target.whereFields {
			if metadataMatchField(match, ownerType, schema.TableID, field) {
				return true
			}
		}
	}
	return false
}

func metadataOwnerType(schema *objectfile.TableSchema, fallback string) string {
	typ := ""
	if schema != nil {
		typ = strings.TrimSpace(schema.ObjectType)
	}
	if typ == "" {
		typ = strings.TrimSpace(fallback)
	}
	return cal072CanonicalType(typ)
}

func metadataMatchField(match func(ownerType string, ownerID int, kind, name string) bool, ownerType string, ownerID int, name string) bool {
	name = strings.TrimSpace(name)
	if ownerType == "" || ownerID <= 0 || name == "" {
		return false
	}
	return match(ownerType, ownerID, "field", name)
}

func metadataEventReferences(obj *objectfile.ObjectFile, ws *objectfile.WorkspaceIndex, match func(ownerType string, ownerID int, kind, name string) bool) bool {
	syms := objectfile.ExtractObjectSymbols(obj)
	if syms == nil {
		return false
	}
	for _, sub := range syms.EventSubscribers {
		target, ok := cal072ResolveTarget(obj, ws, sub.TargetType, sub.TargetID)
		if !ok || target.schema == nil {
			continue
		}
		eventName := strings.TrimSpace(cal072Unquote(sub.TargetEvent))
		if eventName == "" {
			continue
		}
		ownerType := metadataOwnerType(target.schema, target.objType)
		if cal.IsStandardTriggerEvent(target.objType, eventName) {
			if strings.EqualFold(ownerType, "Table") && cal072IsValidateEvent(eventName) {
				element := strings.TrimSpace(cal072Unquote(sub.TargetElement))
				if element != "" && match(ownerType, target.id, "field", element) {
					return true
				}
			}
			continue
		}
		if match(ownerType, target.id, "event", eventName) {
			return true
		}
	}
	return false
}

// metadataRelationTarget is one TableRelation branch target and the fields
// referenced by its WHERE filter.
type metadataRelationTarget struct {
	ref         cal084TargetRef
	whereFields []string
}

func metadataRelationTargets(obj *objectfile.ObjectFile, rel *objectfile.TableRelation) []metadataRelationTarget {
	refs, conditional := cal084ParseRelationRefs(obj, rel)
	if len(refs) == 0 || (!rel.Valid && !conditional && !rel.Conditional) {
		return nil
	}
	out := make([]metadataRelationTarget, len(refs))
	for i, ref := range refs {
		out[i].ref = ref
	}
	base := cal084RelationValueBase(obj, rel)
	if base < 0 || !strings.Contains(strings.ToUpper(rel.Raw), "WHERE") {
		return out
	}
	var branches []metadataRelationTarget
	pos := cal084SkipSpace(rel.Raw, 0)
	for pos < len(rel.Raw) {
		start := pos
		ref, next, _, ok := cal084ParseRelationBranch(rel.Raw, base, pos)
		if !ok {
			break
		}
		branch := metadataRelationTarget{ref: ref}
		branch.whereFields = metadataWhereFields(rel.Raw[start:next])
		branches = append(branches, branch)
		pos = cal084SkipSpace(rel.Raw, next)
		if cal084StartsKeyword(rel.Raw[pos:], "ELSE") {
			pos = cal084SkipSpace(rel.Raw, pos+len("ELSE"))
			continue
		}
		break
	}
	if len(branches) == len(refs) {
		return branches
	}
	return out
}

func metadataWhereFields(s string) []string {
	pos, ok := metadataFindTopLevelKeyword(s, "WHERE")
	if !ok {
		return nil
	}
	pos = cal084SkipSpace(s, pos)
	if pos >= len(s) || s[pos] != '(' {
		return nil
	}
	end := cal084SkipBalanced(s, pos)
	if end <= pos+1 {
		return nil
	}
	return metadataFilterFields(s[pos+1 : end-1])
}

func metadataFindTopLevelKeyword(s, keyword string) (int, bool) {
	depth := 0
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
		if c == '/' && i+1 < len(s) && s[i+1] == '/' {
			for i < len(s) && s[i] != '\n' {
				i++
			}
			continue
		}
		if c == '{' {
			nest := 1
			for i++; i < len(s) && nest > 0; i++ {
				switch s[i] {
				case '{':
					nest++
				case '}':
					nest--
				}
			}
			i--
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
			depth++
		case ')':
			if depth > 0 {
				depth--
			}
		}
		if depth == 0 && (i == 0 || !cal084IsIdentChar(s[i-1])) && cal084StartsKeyword(s[i:], keyword) {
			return i + len(keyword), true
		}
	}
	return 0, false
}

func metadataFilterFields(expr string) []string {
	var out []string
	start := 0
	depth := 0
	inSingle, inDouble := false, false
	flush := func(end int) {
		if field := metadataFilterLeftField(expr[start:end]); field != "" {
			out = append(out, field)
		}
		start = end + 1
	}
	for i := 0; i < len(expr); i++ {
		c := expr[i]
		if inSingle {
			if c == '\'' {
				if i+1 < len(expr) && expr[i+1] == '\'' {
					i++
					continue
				}
				inSingle = false
			}
			continue
		}
		if inDouble {
			if c == '"' {
				if i+1 < len(expr) && expr[i+1] == '"' {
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
			if depth > 0 {
				depth--
			}
		case ',':
			if depth == 0 {
				flush(i)
			}
		}
	}
	flush(len(expr))
	return out
}

func metadataFilterLeftField(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	pos := 0
	if cal084StartsKeyword(s, "NOT") {
		pos = cal084SkipSpace(s, len("NOT"))
	}
	field, next, ok := metadataReadFilterField(s, pos)
	if !ok {
		return ""
	}
	field = strings.TrimSpace(field)
	if field == "" {
		return ""
	}
	if next < len(s) && s[next] == '(' {
		return ""
	}
	next = cal084SkipSpace(s, next)
	if next >= len(s) {
		return ""
	}
	switch s[next] {
	case '=', '<', '>', '!', ':', '.':
		return field
	}
	if cal084StartsKeyword(s[next:], "IN") {
		return field
	}
	return ""
}

func metadataReadFilterField(s string, pos int) (string, int, bool) {
	if pos >= len(s) {
		return "", pos, false
	}
	if s[pos] == '"' {
		token, next, _, ok := cal084ReadToken(s, pos)
		return token, next, ok
	}
	start := pos
	for pos < len(s) {
		switch s[pos] {
		case ' ', '\t', '\r', '\n', '(', ')', ',', ';', '=', '<', '>', '!', '"', '\'', ':':
			if pos == start {
				return "", pos, false
			}
			return s[start:pos], pos, true
		}
		pos++
	}
	if pos == start {
		return "", pos, false
	}
	return s[start:pos], pos, true
}

// metadataCalcTarget is one CalcFormula target table and its referenced fields.
type metadataCalcTarget struct {
	ref         cal084TargetRef
	whereFields []string
}

func metadataCalcTargets(obj *objectfile.ObjectFile) []metadataCalcTarget {
	var out []metadataCalcTarget
	for _, sec := range obj.Sections {
		if !strings.EqualFold(sec.Name, "FIELDS") {
			continue
		}
		if sec.BodyStart < 0 || sec.BodyEnd > len(obj.Raw) || sec.BodyStart >= sec.BodyEnd {
			continue
		}
		body := obj.Raw[sec.BodyStart:sec.BodyEnd]
		for _, entry := range cal084BraceEntries(body) {
			parts := cal084SplitFields(entry.body, 4)
			if len(parts) < 4 {
				continue
			}
			if _, err := strconv.Atoi(strings.TrimSpace(parts[0])); err != nil {
				continue
			}
			if cal084FieldEntryName(entry.body) == "" {
				continue
			}
			entryStart := sec.BodyStart + entry.bodyStart
			if metadataInLineComment(obj.Raw, entryStart) {
				continue
			}
			for _, prop := range cal084FindProperties(entry.body, "calcformula") {
				valueOffset := sec.BodyStart + entry.bodyStart + prop.valueStart
				if metadataInLineComment(obj.Raw, valueOffset) {
					continue
				}
				if target, ok := metadataParseCalcFormula(prop.value, valueOffset); ok {
					out = append(out, target)
				}
			}
		}
	}
	return out
}

func metadataParseCalcFormula(value string, base int) (metadataCalcTarget, bool) {
	target := metadataCalcTarget{ref: cal084TargetRef{fieldStart: -1, fieldEnd: -1}}
	pos := cal084SkipSpace(value, 0)
	if pos < len(value) && value[pos] == '-' {
		pos = cal084SkipSpace(value, pos+1)
	}
	start := pos
	for pos < len(value) && cal084IsIdentChar(value[pos]) {
		pos++
	}
	if pos == start {
		return target, false
	}
	fn := strings.ToLower(value[start:pos])
	switch fn {
	case "lookup", "sum", "min", "max", "average":
	case "count", "exist":
	default:
		return target, false
	}
	pos = cal084SkipSpace(value, pos)
	if pos >= len(value) || value[pos] != '(' {
		return target, false
	}
	pos = cal084SkipSpace(value, pos+1)
	table, tableEnd, tableQuoted, ok := cal084ReadToken(value, pos)
	if !ok || strings.TrimSpace(table) == "" {
		return target, false
	}
	if !tableQuoted {
		if id, err := strconv.Atoi(strings.TrimSpace(table)); err == nil && id > 0 {
			target.ref.tableID = id
		} else {
			target.ref.tableName = table
		}
	} else {
		target.ref.tableName = table
	}
	pos = cal084SkipSpace(value, tableEnd)
	if pos < len(value) && value[pos] == '.' {
		fieldPos := cal084SkipSpace(value, pos+1)
		field, fieldEnd, _, ok := cal084ReadFieldToken(value, fieldPos)
		if !ok || strings.TrimSpace(field) == "" {
			return target, false
		}
		target.ref.fieldName = field
		target.ref.fieldStart = base + fieldPos
		target.ref.fieldEnd = base + fieldEnd
		target.ref.hasField = true
		pos = cal084SkipSpace(value, fieldEnd)
	} else if fn != "count" && fn != "exist" {
		return target, false
	}
	if cal084StartsKeyword(value[pos:], "WHERE") {
		after := cal084SkipSpace(value, pos+len("WHERE"))
		if after < len(value) && value[after] == '(' {
			if end := cal084SkipBalanced(value, after); end > after+1 {
				target.whereFields = metadataFilterFields(value[after+1 : end-1])
			}
		}
	}
	return target, true
}

func metadataInLineComment(raw string, offset int) bool {
	if offset <= 0 || offset > len(raw) {
		return false
	}
	start := strings.LastIndexByte(raw[:offset], '\n') + 1
	inSingle, inDouble := false, false
	for i := start; i < offset; i++ {
		c := raw[i]
		if inSingle {
			if c == '\'' {
				if i+1 < offset && raw[i+1] == '\'' {
					i++
					continue
				}
				inSingle = false
			}
			continue
		}
		if inDouble {
			if c == '"' {
				if i+1 < offset && raw[i+1] == '"' {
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
		case '/':
			if i+1 < offset && raw[i+1] == '/' {
				return true
			}
		}
	}
	return false
}
