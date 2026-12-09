package rules

import (
	"fmt"
	"strconv"
	"strings"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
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

// runFlowFilterAssignCheck is the read-only Pass 10 CAL062 check over the final
// parsed object. It mirrors runOverlongLineCheck's fscope handling: ModeSkip
// units are dropped entirely, ModePartial units only report on lines present in
// us.ChangedBodyLines(body). ws supplies cross-file table schemas; a Table
// object resolves its own fields even when ws == nil.
func runFlowFilterAssignCheck(obj *objectfile.ObjectFile, cfg *config.Config, ws *objectfile.WorkspaceIndex, fscope *diffscope.FileScope) []Diagnostic {
	if !cfg.IsRuleEnabled(config.RuleFlowFilterAssign) {
		return nil
	}
	var cs *cal.CodeSection
	if obj.Code != nil {
		cs = cal.ParseCodeSection(obj.Code.Raw)
	}
	osym := buildObjectSymbols(obj, cs)
	var diags []Diagnostic

	// Embedded triggers: body slice computed identically to runOverlongLineCheck.
	for _, tr := range obj.Triggers {
		us := fscope.TriggerScope(tr)
		if us.Mode == diffscope.ModeSkip {
			continue
		}
		td := cal.ParseTrigger(tr.Raw)
		if td.BodyStart < 0 || td.BodyEnd <= td.BodyStart {
			continue
		}
		bodySliceStart := td.BodyStart
		if td.LocalVars != nil {
			if ls := lineStartPos(tr.Raw, td.BodyStart); ls >= td.LocalVars.EndOffset {
				bodySliceStart = ls
			}
		}
		body := tr.Raw[bodySliceStart:td.BodyEnd]
		var changedLines map[int]bool
		if us.Mode == diffscope.ModePartial {
			changedLines = us.ChangedBodyLines(body)
		}
		scope := buildLocalScope(nil, nil, td.LocalVars, osym)
		diags = append(diags, checkFlowFilterAssignBody(body, obj, ws, tr.StartOffset+bodySliceStart, changedLines, scope, osym)...)
	}

	// CODE procedures.
	if cs != nil {
		for _, proc := range cs.Procedures {
			us := fscope.ProcScope(proc)
			if us.Mode == diffscope.ModeSkip {
				continue
			}
			if proc.BodyStart < 0 || proc.BodyEnd <= proc.BodyStart {
				continue
			}
			bodyLineStart := lineStartPos(obj.Code.Raw, proc.BodyStart)
			body := obj.Code.Raw[bodyLineStart:proc.BodyEnd]
			var changedLines map[int]bool
			if us.Mode == diffscope.ModePartial {
				changedLines = us.ChangedBodyLines(body)
			}
			scope := buildLocalScope(proc.Params, proc.ReturnVar, proc.LocalVars, osym)
			diags = append(diags, checkFlowFilterAssignBody(body, obj, ws, obj.Code.StartOffset+bodyLineStart, changedLines, scope, osym)...)
		}
	}

	return diags
}

// checkFlowFilterAssignBody scans one code body slice (lexed with offsets
// relative to the slice) for direct FlowFilter writes. fileBaseOffset maps
// body-relative byte offsets to file offsets; changedLines (non-nil in diff
// ModePartial) restricts reporting to diff-changed body lines.
func checkFlowFilterAssignBody(body string, obj *objectfile.ObjectFile, ws *objectfile.WorkspaceIndex, fileBaseOffset int, changedLines map[int]bool, scope *localScope, osym *objectSymbols) []Diagnostic {
	tokens := cal.Lex(body)

	// A surviving WITH block (CAL005 disabled / not eliminable) makes
	// unqualified references belong to its target, not to the object's Rec.
	withPresent := false
	for i := range tokens {
		if tokens[i].IsWord("WITH") && !isMemberAccess(tokens, i) {
			withPresent = true
			break
		}
	}

	var diags []Diagnostic

	// emit reports the warning on the field token's line unless the token line
	// is outside the diff-changed set.
	emit := func(tf *objectfile.TableField, schema *objectfile.TableSchema, tableID, tokIdx int) {
		t := tokens[tokIdx]
		if changedLines != nil && !changedLines[t.Line] {
			return
		}
		tableName := schema.TableName
		if tableName == "" {
			tableName = "Table " + strconv.Itoa(tableID)
		}
		diags = append(diags, Diagnostic{
			Rule:     config.RuleFlowFilterAssign,
			Severity: SeverityWarning,
			Line:     obj.LineOfOffset(fileBaseOffset + t.Start),
			Message: fmt.Sprintf("do not assign directly to FlowFilter field '%s' on table '%s'; use SETRANGE or SETFILTER instead (LC0074)",
				tf.Name, tableName),
			Fixed: false,
		})
	}

	// resolveField maps a (possibly qualified) field-reference token to its
	// table schema: the receiver before a '.' must resolve to a Record, an
	// unqualified reference needs the object's own implicit Rec and no shadow
	// local/param/global declaration (and no surviving WITH block). Returns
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
		tableID, ok := cal062ReferenceTable(tokens, fIdx, withPresent, scope, osym)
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
		schema, tableID, ok := cal062ValidateTarget(tokens, i, withPresent, scope, osym, func(id int) *objectfile.TableSchema {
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
func cal062ReferenceTable(tokens []cal.Token, fIdx int, withPresent bool, scope *localScope, osym *objectSymbols) (int, bool) {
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
		if withPresent || !osym.hasOwnRec || osym.sourceTable <= 0 {
			return 0, false
		}
		if _, shadowed := scope.vars[strings.ToLower(tokens[fIdx].IdentName())]; shadowed {
			return 0, false
		}
		return osym.sourceTable, true
	}
}

// cal062ValidateTarget returns the schema of the record a VALIDATE call at
// tokIdx writes to: the receiver before its '.' when qualified (must resolve
// to a Record), otherwise the object's implicit Rec (no surviving WITH block).
// lookup resolves the table ID to a schema; ok=false when the table is unknown.
func cal062ValidateTarget(tokens []cal.Token, tokIdx int, withPresent bool, scope *localScope, osym *objectSymbols, lookup func(int) *objectfile.TableSchema) (*objectfile.TableSchema, int, bool) {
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
		if withPresent || !osym.hasOwnRec || osym.sourceTable <= 0 {
			return nil, 0, false
		}
		tableID = osym.sourceTable
	}
	schema := lookup(tableID)
	if schema == nil {
		return nil, 0, false
	}
	return schema, tableID, true
}
