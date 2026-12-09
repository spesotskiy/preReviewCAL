package rules

import (
	"fmt"
	"strings"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/objectfile"
)

// CAL060 (AL AA0211, check-only): CALCFIELDS and SETAUTOCALCFIELDS accept only
// FlowField or BLOB fields as arguments. Passing a Normal field (e.g. Decimal /
// Code) or a FlowFilter is silently ineffective (and a FlowFilter argument is
// even runtime-invalid), so the rule warns on every such identifier argument of
// a call whose receiver resolves to a known Record table schema. It never
// modifies file bytes.
//
// Receivers:
//   - qualified (Rec.CALCFIELDS(...), ItemLedgL.SETAUTOCALCFIELDS(...)):
//     resolved via directReceiverInfo; only Record variables with a known
//     subtype ID are checked (DotNet / Codeunit / RecordRef / chained or
//     unknown receivers are skipped);
//   - unqualified (CALCFIELDS(...)): attributed to the object's own record
//     only when the object has its own Rec with a source table and the body
//     contains no surviving WITH block (CAL052-style guard against
//     misattributing a WITH-scoped call to Rec).
//
// Runs read-only in engine Pass 10 on the final object; diff scoping follows
// runOverlongLineCheck: ModeSkip units are skipped, ModePartial units only
// report arguments on lines present in us.ChangedBodyLines(body).

// cal060IsTargetCall reports whether the token is a CALCFIELDS /
// SETAUTOCALCFIELDS identifier (any casing).
func cal060IsTargetCall(tok *cal.Token) bool {
	return tok.Kind == cal.TokIdent &&
		(strings.EqualFold(tok.Text, "CALCFIELDS") || strings.EqualFold(tok.Text, "SETAUTOCALCFIELDS"))
}

// runCalcFieldsCheck implements the CAL060 Pass 10 check over all embedded
// triggers and CODE procedures of the final object.
func runCalcFieldsCheck(obj *objectfile.ObjectFile, cfg *config.Config, ws *objectfile.WorkspaceIndex, fscope *diffscope.FileScope) []Diagnostic {
	if !cfg.IsRuleEnabled(config.RuleCalcFieldsTarget) {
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
		diags = append(diags, cal060CheckBody(body, obj, ws, tr.StartOffset+bodySliceStart, changedLines, scope, osym)...)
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
			diags = append(diags, cal060CheckBody(body, obj, ws, obj.Code.StartOffset+bodyLineStart, changedLines, scope, osym)...)
		}
	}

	return diags
}

// cal060CheckBody scans one code-unit body slice for CALCFIELDS /
// SETAUTOCALCFIELDS calls and returns warnings on arguments that are single
// identifiers resolving to a non-FlowField, non-BLOB field of the target table.
// fileBaseOffset maps body-relative byte offsets to file offsets; changedLines
// (non-nil in diff ModePartial) restricts reporting to diff-changed body lines.
func cal060CheckBody(body string, obj *objectfile.ObjectFile, ws *objectfile.WorkspaceIndex, fileBaseOffset int, changedLines map[int]bool, scope *localScope, osym *objectSymbols) []Diagnostic {
	tokens := cal.Lex(body)

	// A surviving WITH block (CAL005 disabled / not eliminable) makes
	// unqualified calls belong to its target, not to Rec.
	withPresent := false
	for i := range tokens {
		if tokens[i].IsWord("WITH") && !isMemberAccess(tokens, i) {
			withPresent = true
			break
		}
	}

	var diags []Diagnostic
	for i := range tokens {
		tok := &tokens[i]
		if !cal060IsTargetCall(tok) {
			continue
		}
		tableID, ok := cal060ResolveTableID(tokens, i, withPresent, scope, osym)
		if !ok {
			continue
		}
		schema := lookupTableSchema(obj, ws, tableID)
		if schema == nil {
			continue // table not indexed: never risk false positives
		}
		lpIdx := cal.NextCode(tokens, i+1)
		if lpIdx == -1 || tokens[lpIdx].Kind != cal.TokLParen {
			continue
		}
		rpIdx := matchCloseParen(tokens, lpIdx)
		if rpIdx <= lpIdx {
			continue
		}
		for _, arg := range topLevelArgRanges(tokens, lpIdx, rpIdx) {
			argIdx := cal.NextCode(tokens, arg[0])
			if argIdx == -1 || argIdx >= arg[1] {
				continue // empty argument list, e.g. Rec.SETAUTOCALCFIELDS()
			}
			if cal.NextCode(tokens, argIdx+1) < arg[1] {
				continue // not a single identifier (expression, dotted chain, ...)
			}
			at := &tokens[argIdx]
			if at.Kind != cal.TokIdent && at.Kind != cal.TokQuotedIdent {
				continue
			}
			if changedLines != nil && !changedLines[at.Line] {
				continue
			}
			tf := schema.Field(at.IdentName())
			if tf == nil {
				continue // unknown field: never risk false positives
			}
			if strings.EqualFold(tf.FieldClass, "FlowField") || strings.EqualFold(tf.BaseType, "BLOB") {
				continue
			}
			fieldType := tf.DataType
			if fieldType == "" {
				fieldType = tf.BaseType
			}
			diags = append(diags, Diagnostic{
				Rule:     config.RuleCalcFieldsTarget,
				Severity: SeverityWarning,
				Line:     obj.LineOfOffset(fileBaseOffset + at.Start),
				Message: fmt.Sprintf("%s argument '%s' on table '%s' is neither a FlowField nor a BLOB (FieldClass=%s, Type=%s) (AA0211)",
					strings.ToUpper(tok.IdentName()), at.IdentName(), schema.TableName, tf.FieldClass, fieldType),
				Fixed: false,
			})
		}
	}
	return diags
}

// cal060ResolveTableID returns the record table behind the CALCFIELDS /
// SETAUTOCALCFIELDS call whose method token is at tokIdx, or ok=false when the
// receiver is not a resolvable Record (chained, unknown, non-Record, or an
// unqualified call that cannot be safely attributed to the object's own Rec).
func cal060ResolveTableID(tokens []cal.Token, tokIdx int, withPresent bool, scope *localScope, osym *objectSymbols) (int, bool) {
	prev := cal.PrevCode(tokens, tokIdx-1)
	if prev != -1 && tokens[prev].Kind == cal.TokDot {
		recvIdx := cal.PrevCode(tokens, prev-1)
		if recvIdx == -1 {
			return 0, false
		}
		baseType, subtypeID, ok := directReceiverInfo(tokens, recvIdx, scope, osym)
		if !ok || !strings.EqualFold(baseType, "Record") || subtypeID <= 0 {
			return 0, false
		}
		return subtypeID, true
	}
	if prev != -1 && tokens[prev].Kind == cal.TokScope {
		return 0, false
	}
	// Unqualified builtin: only the object's own record, and never while a
	// surviving WITH block shadows it.
	if withPresent {
		return 0, false
	}
	if scope.knownName(strings.ToLower(tokens[tokIdx].IdentName())) {
		return 0, false
	}
	if !osym.hasOwnRec || osym.sourceTable <= 0 {
		return 0, false
	}
	return osym.sourceTable, true
}
