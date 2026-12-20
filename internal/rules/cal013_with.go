package rules

import (
	"strings"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/objectfile"
	"prereviewcal/internal/semantic"
)

// tempWithRefs indexes unqualified uses by name once per unit. A nil map
// means that some WITH statement could not be mapped to a lexical scope.
type tempWithRefs map[string][]*semantic.Reference

func (c *tempPrefixCtx) bindWithRefs(bodyStart int, locals *localScope) tempWithRefs {
	if c.sem == nil {
		c.sem = semantic.Bind(c.obj, c.ws)
	}
	unit := c.sem.UnitForBodyStart(bodyStart)
	if unit == nil {
		return nil
	}
	tokens := unit.Significant
	count := 0
	for i, tok := range tokens {
		if tok.IsWord("WITH") && !isMemberAccess(tokens, i) {
			count++
		}
	}
	if count == 0 || count != len(unit.WithScopes) {
		return nil
	}

	// SETRANGE(Field, value) can have an implicit WITH receiver. Only the
	// field argument is excluded, never a reference in the value expression.
	fields := fieldArgumentTokens(tokens, func(method int) bool {
		if !isMemberAccess(tokens, method) {
			if w := c.sem.WithAt(tokens[method].Start); w != nil {
				return w.Target.IsRecord() && !locals.knownName(strings.ToLower(tokens[method].IdentName()))
			}
		}
		return hasRecordReceiver(tokens, method, locals)
	})
	fieldStarts := make(map[int]bool, len(fields))
	for i := range fields {
		fieldStarts[tokens[i].Start] = true
	}
	refs := make(tempWithRefs)
	for _, ref := range unit.References {
		if ref.Receiver != nil || fieldStarts[ref.Start] {
			continue
		}
		refs[ref.Lower] = append(refs[ref.Lower], ref)
	}
	return refs
}

func (refs tempWithRefs) renameEdits(body string, bodyStart int, renames map[string]string) []textEdit {
	var edits []textEdit
	for old, name := range renames {
		for _, ref := range refs[old] {
			start := ref.Start - bodyStart
			edits = append(edits, textEdit{
				start: start, end: ref.End - bodyStart,
				newText: cal.FormatIdent(name, body[start] == '"'),
			})
		}
	}
	return edits
}

// Check only scopes surrounding an actual use. A WITH receiver belongs to
// the enclosing scope, before the target's fields become visible.
func (c *tempPrefixCtx) safeWithRename(refs tempWithRefs, lv *cal.VarDecl, base int, newName string) bool {
	if refs == nil || len(refs[strings.ToLower(newName)]) != 0 {
		return false // incomplete binding or capture of an existing reference
	}
	for _, ref := range refs[strings.ToLower(lv.Name)] {
		sym := ref.Symbol
		if sym == nil || sym.Kind != semantic.SymLocalVar || sym.NameStart != base+lv.NameStart {
			return false
		}
		for s := ref.Scope; s != nil && s.Kind == semantic.ScopeWith; s = s.Parent {
			if s.With == nil || c.recordConflict(s.With.Schema, lv.Name, newName) {
				return false
			}
		}
	}
	return true
}

// A Codeunit's TableNo and a Page's SourceTable introduce an implicit Rec.
// One schema alone is insufficient for objects with additional data items.
func (c *tempPrefixCtx) implicitRecordConflict(oldName, newName string) bool {
	if c.obj.SourceTable <= 0 || strings.EqualFold(c.obj.ObjectType, "Table") {
		return false
	}
	return len(c.obj.DataItems) > 0 ||
		c.recordConflict(semantic.LookupTableSchema(c.obj, c.ws, c.obj.SourceTable), oldName, newName)
}

func (c *tempPrefixCtx) recordConflict(schema *objectfile.TableSchema, oldName, newName string) bool {
	if schema == nil || c.ws.AmbiguousID(schema.ObjectType, schema.TableID) {
		return true
	}
	for _, name := range []string{oldName, newName} {
		if schema.HasField(name) || schema.HasProc(name) {
			return true
		}
		if strings.EqualFold(schema.ObjectType, "Table") {
			if cal.IsRecordMethod(name) {
				return true
			}
		} else if cal.IsObjectZeroArgMethod(name) {
			return true
		}
	}
	return false
}
