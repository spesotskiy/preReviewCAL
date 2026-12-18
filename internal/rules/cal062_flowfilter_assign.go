package rules

import (
	"strconv"
	"strings"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/config"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/objectfile"
)

// CAL062 (AL LC0074 port, check-only): FlowFilter fields must never be written
// directly. Direct assignment (`Recv."Date Filter" := ...`, also +=, -=, *=, /=)
// and VALIDATE("Date Filter", ...) on a FlowFilter field set the filter through
// the record buffer instead of the filter engine; use SETRANGE or SETFILTER
// instead. The rule reports SeverityWarning with Fixed=false on the field
// token's line and NEVER modifies file bytes.
//
// Reads of a FlowFilter (`D := Rec."Date Filter"`, `GETFILTER("Date Filter")`),
// SETRANGE/SETFILTER calls, writes to Normal / FlowField fields, unresolvable
// receivers and unknown table schemas are never flagged.

// checkFlowFilterAssignBody scans one body for direct FlowFilter writes.
func checkFlowFilterAssignBody(b *recordBodyAnalysis) []Diagnostic {
	obj, ws := b.obj, b.ws
	scope, osym := b.scope, b.scope.osym
	tokens, withContexts := b.tokens, b.withContexts

	var diags []Diagnostic

	// emit reports the warning on the field token's line unless the token line
	// is outside the diff-changed set.
	emit := func(tf *objectfile.TableField, schema *objectfile.TableSchema, tableID, tokIdx int) {
		t := tokens[tokIdx]
		if b.changedLines != nil && !b.changedLines[t.Line] {
			return
		}
		tableName := schema.TableName
		if tableName == "" {
			tableName = "Table " + strconv.Itoa(tableID)
		}
		diags = append(diags, newDiag(config.RuleFlowFilterAssign, SeverityWarning,
			obj.LineOfOffset(b.offset+t.Start), false,
			i18n.MsgCAL062DirectAssign, tf.Name, tableName).
			withSpan(b.offset+t.Start, b.offset+t.End))
	}

	// resolveField maps a (possibly qualified) field-reference token to its
	// table schema: the receiver before a '.' must resolve to a Record, an
	// unqualified reference needs a known WITH target or implicit Rec and no
	// shadowing local/param/global declaration. Returns
	// ok=false whenever the target table is unknown.
	resolveField := func(fIdx int) (*objectfile.TableField, *objectfile.TableSchema, int, bool) {
		if fIdx < 0 || fIdx >= len(tokens) {
			return nil, nil, 0, false
		}
		ft := tokens[fIdx]
		if ft.Kind != cal.TokIdent && ft.Kind != cal.TokQuotedIdent {
			return nil, nil, 0, false
		}
		if ft.Kind == cal.TokIdent && cal.IsStatementKeyword(ft.Text) {
			return nil, nil, 0, false
		}
		tableID, ok := cal062ReferenceTable(tokens, fIdx, withContextAt(withContexts, fIdx), scope, osym)
		if !ok {
			return nil, nil, 0, false
		}
		schema := lookupTableSchema(obj, ws, tableID)
		tf := schema.Field(ft.IdentName())
		if tf == nil {
			return nil, nil, 0, false
		}
		return tf, schema, tableID, true
	}

	for i := range tokens {
		tok := &tokens[i]

		// 1) Direct assignments: Recv.Field := / += / -= / *= / /= ...
		if cal052IsAssign(tok.Kind) {
			if fIdx := cal.PrevCode(tokens, i-1); fIdx != -1 {
				if tf, schema, tableID, ok := resolveField(fIdx); ok && strings.EqualFold(tf.FieldClass, "FlowFilter") {
					emit(tf, schema, tableID, fIdx)
				}
			}
			continue
		}

		// 2) VALIDATE(Field [, Value]) writes.
		if tok.Kind != cal.TokIdent || !strings.EqualFold(tok.Text, "VALIDATE") {
			continue
		}
		schema, tableID, ok := cal062ValidateTarget(tokens, i, withContextAt(withContexts, i), scope, osym, func(id int) *objectfile.TableSchema {
			return lookupTableSchema(obj, ws, id)
		})
		if !ok {
			continue
		}
		lp := cal.NextCode(tokens, i+1)
		if lp == -1 || tokens[lp].Kind != cal.TokLParen {
			continue
		}
		rp := matchCloseParen(tokens, lp)
		if rp <= lp {
			continue
		}
		args := topLevelArgRanges(tokens, lp, rp)
		if len(args) == 0 {
			continue
		}
		a0 := cal.NextCode(tokens, args[0][0])
		if a0 == -1 || a0 >= args[0][1] || lastCodeIdx(tokens, a0, args[0][1]) != a0 {
			continue
		}
		var tf *objectfile.TableField
		switch tokens[a0].Kind {
		case cal.TokIdent, cal.TokQuotedIdent:
			if tokens[a0].Kind == cal.TokIdent && cal.IsStatementKeyword(tokens[a0].Text) {
				continue
			}
			tf = schema.Field(tokens[a0].IdentName())
		case cal.TokNumber:
			if id, err := strconv.Atoi(strings.TrimSpace(tokens[a0].Text)); err == nil {
				tf = schema.FieldByID(id)
			}
		}
		if tf == nil || !strings.EqualFold(tf.FieldClass, "FlowFilter") {
			continue
		}
		emit(tf, schema, tableID, a0)
	}

	return diags
}

// cal062ReferenceTable returns the table ID a field-reference token at fIdx
// belongs to (see resolveField in checkFlowFilterAssignBody for the rules).
func cal062ReferenceTable(tokens []cal.Token, fIdx int, withCtx withRecordContext, scope *localScope, osym *objectSymbols) (int, bool) {
	prev := cal.PrevCode(tokens, fIdx-1)
	switch {
	case prev != -1 && tokens[prev].Kind == cal.TokDot:
		recvIdx := cal.PrevCode(tokens, prev-1)
		if recvIdx == -1 {
			return 0, false
		}
		baseType, subtypeID, ok := directReceiverInfo(tokens, recvIdx, scope, osym)
		if !ok || !strings.EqualFold(baseType, "Record") || subtypeID <= 0 {
			return 0, false
		}
		return subtypeID, true
	case prev != -1 && tokens[prev].Kind == cal.TokScope:
		return 0, false
	default:
		if _, shadowed := scope.lookupVar(strings.ToLower(tokens[fIdx].IdentName())); shadowed {
			return 0, false
		}
		id := withCtx.tableID(osym)
		return id, id > 0
	}
}

// cal062ValidateTarget returns the schema of the record a VALIDATE call at
// tokIdx writes to: the receiver before its '.' when qualified (must resolve
// to a Record), otherwise the active WITH target or the object's implicit Rec.
// lookup resolves the table ID to a schema; ok=false when the table is unknown.
func cal062ValidateTarget(tokens []cal.Token, tokIdx int, withCtx withRecordContext, scope *localScope, osym *objectSymbols, lookup func(int) *objectfile.TableSchema) (*objectfile.TableSchema, int, bool) {
	prev := cal.PrevCode(tokens, tokIdx-1)
	var tableID int
	switch {
	case prev != -1 && tokens[prev].Kind == cal.TokDot:
		recvIdx := cal.PrevCode(tokens, prev-1)
		if recvIdx == -1 {
			return nil, 0, false
		}
		baseType, subtypeID, ok := directReceiverInfo(tokens, recvIdx, scope, osym)
		if !ok || !strings.EqualFold(baseType, "Record") || subtypeID <= 0 {
			return nil, 0, false
		}
		tableID = subtypeID
	case prev != -1 && tokens[prev].Kind == cal.TokScope:
		return nil, 0, false
	default:
		tableID = withCtx.tableID(osym)
		if tableID <= 0 {
			return nil, 0, false
		}
	}
	schema := lookup(tableID)
	if schema == nil {
		return nil, 0, false
	}
	return schema, tableID, true
}
