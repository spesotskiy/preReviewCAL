package rules

import (
	"strings"

	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/objectfile"
)

// CAL069 (AL LC0076 port, check-only): a C/AL Table field whose TableRelation
// points to a target table must be at least as long as the referenced target
// field when both are Text/Code fields with a declared length. The rule
// reports SeverityWarning with Fixed=false on the TableRelation property's
// line and never modifies the object bytes.
//
// Target resolution is conservative:
//   - a numeric table ID from standard NAV exports resolves via the workspace
//     index (or the current object itself);
//   - a table name resolves only when it matches the current table or maps
//     unambiguously to one workspace table (loaded schema name or standard
//     file-name naming config), never by reading files during a field scan;
//   - an explicit target field after '.' is used when present;
//   - otherwise the target table must have a single-field primary key.
//
// Conditional/WHERE/ambiguous relations, unknown tables/fields, multi-field
// primary keys without an explicit field, and non-Text/Code or unlimited
// fields are skipped silently.
func runRelationLengthCheck(obj *objectfile.ObjectFile, cfg *config.Config, ws *objectfile.WorkspaceIndex, fs *diffscope.FileScope) []Diagnostic {
	if !cfg.IsRuleEnabled(config.RuleRelationLength) {
		return nil
	}
	if obj == nil || len(obj.TableFields) == 0 {
		return nil
	}

	schemaCache := make(map[int]*objectfile.TableSchema)
	lookup := func(id int) *objectfile.TableSchema {
		if id <= 0 || ws.AmbiguousID("Table", id) {
			return nil
		}
		if schema, ok := schemaCache[id]; ok {
			return schema
		}
		schema := lookupTableSchema(obj, ws, id)
		if schema != nil && (schema.TableID != id || !strings.EqualFold(schema.ObjectType, "Table")) {
			schema = nil
		}
		schemaCache[id] = schema
		return schema
	}

	var byName func(string) int
	resolveTarget := func(rel *objectfile.TableRelation) *objectfile.TableSchema {
		if rel.TargetTableID > 0 {
			return lookup(rel.TargetTableID)
		}
		name := rel.TargetTableName
		if name == "" {
			return nil
		}
		selfMatch := strings.EqualFold(obj.ObjectType, "Table") && strings.EqualFold(obj.ObjectName, name)
		if byName == nil {
			byName = ws.TableNameLookup()
		}
		id := byName(name)
		if id > 0 {
			if selfMatch && id != obj.ObjectID {
				return nil // current table and another workspace table share the name
			}
			// A file name is only a hint. Verify its OBJECT header too.
			schema := lookup(id)
			if schema == nil || !strings.EqualFold(schema.TableName, name) {
				return nil
			}
			return schema
		}
		if selfMatch {
			return objectfile.SchemaFromObject(obj)
		}
		return nil
	}

	var diags []Diagnostic
	for i := range obj.TableFields {
		field := &obj.TableFields[i]
		if !field.Enabled || field.TableRelation == nil || !field.TableRelation.Valid {
			continue
		}
		if !cal069TextOrCode(field) {
			continue
		}
		rel := field.TableRelation
		line := obj.LineOfOffset(rel.Offset)
		if !fs.LineChanged(line) {
			continue
		}
		schema := resolveTarget(rel)
		if schema == nil {
			continue
		}

		var target *objectfile.TableField
		if rel.TargetFieldName != "" {
			target = schema.Field(rel.TargetFieldName)
		} else if pk := schema.PrimaryKeyFields(); len(pk) == 1 {
			target = pk[0]
		}
		if target == nil || !target.Enabled || !cal069TextOrCode(target) {
			continue
		}
		if field.Length >= target.Length {
			continue
		}

		spanStart, spanEnd := rel.Offset, rel.Offset+len("TableRelation")
		if eq := strings.IndexByte(obj.Raw[rel.Offset:], '='); eq > 0 {
			spanEnd = rel.Offset + eq
			for spanEnd > spanStart && (obj.Raw[spanEnd-1] == ' ' || obj.Raw[spanEnd-1] == '\t') {
				spanEnd--
			}
		}
		diags = append(diags, newDiag(config.RuleRelationLength, SeverityWarning, line, false,
			i18n.MsgCAL069RelationLength,
			field.Name, field.Length, schema.TableName, target.Name, target.Length).
			withSpan(spanStart, spanEnd))
	}
	return diags
}

func cal069TextOrCode(f *objectfile.TableField) bool {
	if f == nil || f.Length <= 0 {
		return false
	}
	return strings.EqualFold(f.BaseType, "Text") || strings.EqualFold(f.BaseType, "Code")
}
