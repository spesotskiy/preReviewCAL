package lsp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"prereviewcal/internal/objectfile"
	"prereviewcal/internal/semantic"
)

type getKey struct {
	schema *objectfile.TableSchema
	fields []*objectfile.TableField
}

// Use the bound call, including lexical shadowing. A missing or unknown
// receiver (including WITH) must never fall back to another record's key.
func recordGetKey(ref *semantic.Reference) (getKey, bool) {
	if ref == nil || ref.Lower != "get" || ref.Role != semantic.RefCall || !ref.Builtin || ref.Symbol != nil {
		return getKey{}, false
	}
	var schema *objectfile.TableSchema
	switch {
	case ref.Receiver != nil:
		if !ref.Receiver.IsRecord() {
			return getKey{}, false
		}
		schema = ref.Receiver.Schema
	case ref.Scope != nil && ref.Scope.With != nil:
		if !ref.Scope.With.Target.IsRecord() {
			return getKey{}, false
		}
		schema = ref.Scope.With.Schema
	default:
		syms := ref.Model.Symbols
		if !syms.HasOwnRecord() {
			return getKey{}, false
		}
		if syms.ObjectType == "Table" {
			schema = syms.ObjectSchema
		} else {
			schema = semantic.LookupTableSchema(ref.Model.Obj, ref.Model.WS, syms.SourceTable)
		}
	}
	if schema == nil || len(schema.PrimaryKey) == 0 || schema.HasProc("GET") {
		return getKey{}, false
	}
	// As in hoverKeyFieldAt, KEYS names are decoded but FIELDS declarations
	// can retain their quotes. Keep both the schema and CAL063 unchanged.
	fields := make([]*objectfile.TableField, 0, len(schema.PrimaryKey))
	for _, name := range schema.PrimaryKey {
		field := schema.Field(name)
		if field == nil {
			field = schema.Field(hoverQuotedName(name))
		}
		if field == nil {
			return getKey{}, false
		}
		fields = append(fields, field)
	}
	return getKey{schema, fields}, true
}

func (key getKey) table() string {
	return fmt.Sprintf("Table %d %s", key.schema.TableID, hoverQuotedName(key.schema.TableName))
}

func (key getKey) hover() string {
	var b strings.Builder
	fmt.Fprintf(&b, "**GET** · `%s` → `Boolean`\n\n", key.table())
	b.WriteString("| # | Primary key | Type | Length |\n|---:|:---|:---|---:|\n")
	for i, f := range key.fields {
		length := "—"
		if f.Length > 0 {
			length = fmt.Sprint(f.Length)
		}
		fmt.Fprintf(&b, "| %d | `%s` | `%s` | %s |\n", i+1, strings.ReplaceAll(cleanIdent(f.Name), "|", "\\|"), f.BaseType, length)
	}
	return b.String()
}

func (key getKey) signature(active int) *SignatureHelp {
	params := make([]ParameterInformation, len(key.fields))
	labels := make([]string, len(key.fields))
	for i, f := range key.fields {
		labels[i] = hoverQuotedName(cleanIdent(f.Name)) + ": " + hoverFieldTypeString(f, semantic.Type{})
		params[i].Label = labels[i]
		if strings.EqualFold(f.BaseType, "Option") {
			var values []string
			for idx, val := range key.schema.FieldOptions[strings.ToLower(f.Name)] {
				values = append(values, fmt.Sprintf("%s (%d)", hoverOptionDisplayValue(val), idx))
			}
			params[i].Documentation = strings.Join(values, " · ")
		}
	}
	sig := SignatureInformation{
		Label:         "GET(" + strings.Join(labels, ", ") + "): Boolean",
		Documentation: key.table() + " · Primary key",
		Parameters:    params,
	}
	return &SignatureHelp{Signatures: []SignatureInformation{sig}, ActiveParameter: active}
}

func (s *Server) handleSignatureHelp(ctx context.Context, params json.RawMessage) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var p TextDocumentPositionParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, &ResponseError{Code: CodeInvalidParams, Message: "invalid signatureHelp params: " + err.Error()}
	}
	doc, ok := s.semanticForURI(p.TextDocument.URI)
	if !ok || doc.Model == nil {
		return nil, nil
	}
	off := doc.OffsetAt(p.Position)
	unit := doc.Model.UnitAt(off)
	if unit == nil {
		return nil, nil
	}
	i, active, ok := activeGetArgument(unit.Significant, off)
	if !ok {
		return nil, nil
	}
	key, ok := recordGetKey(doc.Model.ReferenceAt(unit.Significant[i].Start))
	if !ok || active >= len(key.fields) {
		return nil, nil
	}
	return key.signature(active), nil
}
