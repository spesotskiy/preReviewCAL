package rules

import (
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
	matches := func(ref cal084TargetRef) bool {
		schema := resolver.resolve(ref)
		if schema == nil || schema.TableID <= 0 {
			return false
		}
		ownerType := metadataOwnerType(schema, "Table")
		if ref.hasField && match(ownerType, schema.TableID, "field", ref.fieldName) {
			return true
		}
		// In Target WHERE (A=FIELD(B)), only A belongs to Target.
		if ref.where != "" {
			for _, clause := range splitTopLevelCommas(ref.where) {
				field, next, _, ok := cal084ReadFieldToken(clause, 0)
				next = cal084SkipSpace(clause, next)
				if ok && next < len(clause) && clause[next] == '=' && match(ownerType, schema.TableID, "field", field) {
					return true
				}
			}
		}
		return false
	}
	for i := range obj.TableFields {
		rel := obj.TableFields[i].TableRelation
		if rel == nil || strings.TrimSpace(rel.Raw) == "" || metadataInLineComment(obj.Raw, rel.Offset) {
			continue
		}
		refs, conditional := cal084ParseRelationRefs(obj, rel)
		if !rel.Valid && !conditional && !rel.Conditional {
			continue
		}
		for _, ref := range refs {
			if matches(ref) {
				return true
			}
		}
	}
	for _, calc := range cal084ExtractCalcFormulas(obj, true) {
		if matches(calc.ref) {
			return true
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
