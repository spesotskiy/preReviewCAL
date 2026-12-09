package rules

import (
	"fmt"
	"sort"
	"strings"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/objectfile"
)

// CAL061 (AL LC0044, check-only): TRANSFERFIELDS copies values field-ID by
// field-ID from the source record to the destination record. Fields sharing
// the same ID but with incompatible types (only Code <-> Text interchange is
// allowed) silently fail or truncate data. For every
// TRANSFERFIELDS(FromRec [, InitPrimaryKeyFields]) call the rule compares the
// same-ID field pairs of the resolved destination and source table schemas in
// ascending Field ID order and reports a SeverityWarning on the call line:
//
//	DstL.TRANSFERFIELDS(SrcL);           // type / length mismatch (LC0044)
//	TRANSFERFIELDS(SrcL);                // implicit Rec destination (Table object)
//
// Disabled fields and FlowField/FlowFilter pairs (FieldClass != Normal, which
// NAV ignores in TRANSFERFIELDS) are skipped; IDs present in only one table
// are skipped; same destination/source tables are always compatible.
// The pass runs read-only in engine Pass 10 on the final object, never emits
// span edits and reports exact 1-based output line numbers. Diff scoping
// follows runOverlongLineCheck: ModeSkip units are skipped entirely, ModePartial
// units only report on lines present in us.ChangedBodyLines(body).
func runTransferFieldsCheck(obj *objectfile.ObjectFile, cfg *config.Config, ws *objectfile.WorkspaceIndex, fscope *diffscope.FileScope) []Diagnostic {
	if !cfg.IsRuleEnabled(config.RuleTransferFields) {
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
		diags = append(diags, checkTransferFieldsInBody(body, scope, obj, ws, osym, tr.StartOffset+bodySliceStart, changedLines)...)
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
			diags = append(diags, checkTransferFieldsInBody(body, scope, obj, ws, osym, obj.Code.StartOffset+bodyLineStart, changedLines)...)
		}
	}

	return diags
}

// checkTransferFieldsInBody scans one code-unit body slice (token offsets
// relative to the slice) for TRANSFERFIELDS calls and returns their CAL061
// diagnostics. fileBaseOffset maps body-relative byte offsets to file offsets;
// changedLines (non-nil in diff ModePartial) restricts reporting to
// diff-changed body lines.
func checkTransferFieldsInBody(body string, scope *localScope, obj *objectfile.ObjectFile, ws *objectfile.WorkspaceIndex, osym *objectSymbols, fileBaseOffset int, changedLines map[int]bool) []Diagnostic {
	tokens := cal.Lex(body)
	var diags []Diagnostic

	// A surviving WITH block (CAL005 disabled / not eliminable) makes
	// unqualified TRANSFERFIELDS belong to its target, not to Rec.
	withPresent := false
	for i := range tokens {
		if tokens[i].IsWord("WITH") && !isMemberAccess(tokens, i) {
			withPresent = true
			break
		}
	}

	for i := range tokens {
		tok := &tokens[i]
		if tok.Kind != cal.TokIdent || !strings.EqualFold(tok.Text, "TRANSFERFIELDS") {
			continue
		}

		dstTableID := 0
		if isMemberAccess(tokens, i) {
			// Qualified DstRec.TRANSFERFIELDS(...): the direct receiver must be
			// a Record variable with a known subtype table.
			prev := cal.PrevCode(tokens, i-1)
			if prev == -1 || tokens[prev].Kind != cal.TokDot {
				continue
			}
			recvIdx := cal.PrevCode(tokens, prev-1)
			baseType, subtypeID, ok := directReceiverInfo(tokens, recvIdx, scope, osym)
			if !ok || !strings.EqualFold(baseType, "Record") || subtypeID <= 0 {
				continue
			}
			dstTableID = subtypeID
		} else {
			// Unqualified TRANSFERFIELDS(...): implicit destination is the
			// object's own Rec; a surviving WITH block makes the target
			// ambiguous, so the call is skipped.
			if withPresent || !osym.hasOwnRec || osym.sourceTable <= 0 {
				continue
			}
			dstTableID = osym.sourceTable
		}

		lpIdx := cal.NextCode(tokens, i+1)
		if lpIdx == -1 || tokens[lpIdx].Kind != cal.TokLParen {
			continue
		}
		rpIdx := matchCloseParen(tokens, lpIdx)
		if rpIdx <= lpIdx {
			continue
		}
		args := topLevelArgRanges(tokens, lpIdx, rpIdx)
		srcTableID, ok := cal061ArgRecordID(tokens, args[0], scope, osym)
		if !ok {
			continue
		}
		if srcTableID == dstTableID {
			continue // same table is always compatible
		}
		dstSchema := lookupTableSchema(obj, ws, dstTableID)
		srcSchema := lookupTableSchema(obj, ws, srcTableID)
		if dstSchema == nil || srcSchema == nil {
			continue // unknown schema: never guess
		}
		if changedLines != nil && !changedLines[tok.Line] {
			continue
		}
		line := obj.LineOfOffset(fileBaseOffset + tok.Start)
		diags = append(diags, cal061CompareSchemas(dstSchema, srcSchema, dstTableID, srcTableID, line)...)
	}
	return diags
}

// cal061ArgRecordID resolves TRANSFERFIELDS argument 0 (the source record) to
// its table ID. Only direct Record expressions are accepted: a single
// identifier or an indexed array element Arr[i] of a local / parameter /
// global Record variable, Rec/xRec or a Report DataItem.
func cal061ArgRecordID(tokens []cal.Token, arg [2]int, scope *localScope, osym *objectSymbols) (int, bool) {
	first := cal.NextCode(tokens, arg[0])
	if first == -1 || first >= arg[1] {
		return 0, false
	}
	last := cal.PrevCode(tokens, arg[1]-1)
	if last < first {
		return 0, false
	}
	recvIdx := -1
	switch {
	case last == first && (tokens[first].Kind == cal.TokIdent || tokens[first].Kind == cal.TokQuotedIdent):
		recvIdx = first
	case tokens[last].Kind == cal.TokRBracket:
		lb := matchOpenBack(tokens, last, cal.TokLBracket, cal.TokRBracket)
		if lb == -1 {
			return 0, false
		}
		if root := cal.PrevCode(tokens, lb-1); root == first &&
			(tokens[root].Kind == cal.TokIdent || tokens[root].Kind == cal.TokQuotedIdent) {
			recvIdx = last // directReceiverInfo skips the trailing indexer
		}
	}
	if recvIdx == -1 {
		return 0, false
	}
	baseType, subtypeID, ok := directReceiverInfo(tokens, recvIdx, scope, osym)
	if !ok || !strings.EqualFold(baseType, "Record") || subtypeID <= 0 {
		return 0, false
	}
	return subtypeID, true
}

// cal061CompareSchemas emits one diagnostic per same-ID field pair of the two
// table schemas that TRANSFERFIELDS cannot copy safely (ascending Field ID
// order), all reported on the given call line.
func cal061CompareSchemas(dstSchema, srcSchema *objectfile.TableSchema, dstTableID, srcTableID int, line int) []Diagnostic {
	var diags []Diagnostic
	var ids []int
	for id := range dstSchema.FieldsByID {
		if _, ok := srcSchema.FieldsByID[id]; ok {
			ids = append(ids, id)
		}
	}
	sort.Ints(ids)

	dstLabel := cal061TableLabel(dstSchema, dstTableID)
	srcLabel := cal061TableLabel(srcSchema, srcTableID)
	for _, id := range ids {
		dstField := dstSchema.FieldsByID[id]
		srcField := srcSchema.FieldsByID[id]
		if !dstField.Enabled || !srcField.Enabled {
			continue
		}
		// NAV ignores FlowField / FlowFilter fields in TRANSFERFIELDS.
		if dstField.FieldClass != "Normal" || srcField.FieldClass != "Normal" {
			continue
		}
		dstBase := strings.ToLower(dstField.BaseType)
		srcBase := strings.ToLower(srcField.BaseType)
		dstString := dstBase == "code" || dstBase == "text"
		srcString := srcBase == "code" || srcBase == "text"
		if dstBase != srcBase && !(dstString && srcString) {
			diags = append(diags, Diagnostic{
				Rule:     config.RuleTransferFields,
				Severity: SeverityWarning,
				Line:     line,
				Message: fmt.Sprintf(
					"TRANSFERFIELDS field ID %d type mismatch: source '%s.%s' (%s) -> destination '%s.%s' (%s) (LC0044)",
					id, srcLabel, srcField.Name, srcField.DataType, dstLabel, dstField.Name, dstField.DataType),
				Fixed: false,
			})
			continue
		}
		if dstString && srcString && dstField.Length > 0 &&
			(srcField.Length == 0 || srcField.Length > dstField.Length) {
			diags = append(diags, Diagnostic{
				Rule:     config.RuleTransferFields,
				Severity: SeverityWarning,
				Line:     line,
				Message: fmt.Sprintf(
					"TRANSFERFIELDS field ID %d length mismatch: source '%s.%s' (%s) is larger than destination '%s.%s' (%s) (LC0044)",
					id, srcLabel, srcField.Name, srcField.DataType, dstLabel, dstField.Name, dstField.DataType),
				Fixed: false,
			})
		}
	}
	return diags
}

// cal061TableLabel renders a schema for diagnostic messages, falling back to
// the numeric table ID when the object name is unknown.
func cal061TableLabel(schema *objectfile.TableSchema, tableID int) string {
	if schema != nil && schema.TableName != "" {
		return schema.TableName
	}
	return fmt.Sprintf("Table %d", tableID)
}
