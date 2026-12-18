package rules

import (
	"strings"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/config"
	"prereviewcal/internal/i18n"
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
//   - unqualified (CALCFIELDS(...)): the active WITH target or the object's Rec.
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

// cal060CheckBody scans one code-unit body slice for CALCFIELDS /
// SETAUTOCALCFIELDS calls and returns warnings on arguments that are single
// identifiers resolving to a non-FlowField, non-BLOB field of the target table.
func cal060CheckBody(b *recordBodyAnalysis) []Diagnostic {
	obj, ws := b.obj, b.ws
	scope, osym := b.scope, b.scope.osym
	tokens, withContexts := b.tokens, b.withContexts

	var diags []Diagnostic
	for i := range tokens {
		tok := &tokens[i]
		if !cal060IsTargetCall(tok) {
			continue
		}
		tableID, ok := cal060ResolveTableID(tokens, i, withContextAt(withContexts, i), scope, osym)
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
			if b.changedLines != nil && !b.changedLines[at.Line] {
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
			diags = append(diags, newDiag(config.RuleCalcFieldsTarget, SeverityWarning,
				obj.LineOfOffset(b.offset+at.Start), false, i18n.MsgCAL060NonFlowField,
				strings.ToUpper(tok.IdentName()), at.IdentName(), schema.TableName, tf.FieldClass, fieldType).
				withSpan(b.offset+at.Start, b.offset+at.End))
		}
	}
	return diags
}

// cal060ResolveTableID returns the record table behind the CALCFIELDS /
// SETAUTOCALCFIELDS call whose method token is at tokIdx, or ok=false when the
// receiver is not a resolvable Record (chained, unknown, non-Record, or an
// unqualified call without a known record).
func cal060ResolveTableID(tokens []cal.Token, tokIdx int, withCtx withRecordContext, scope *localScope, osym *objectSymbols) (int, bool) {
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
	if scope.knownName(strings.ToLower(tokens[tokIdx].IdentName())) {
		return 0, false
	}
	id := withCtx.tableID(osym)
	return id, id > 0
}
