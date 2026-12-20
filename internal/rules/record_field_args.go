package rules

import (
	"strings"

	"prereviewcal/internal/cal"
)

// recordFieldArgumentTokens marks only bare field names, never value expressions.
// Scan every opening parenthesis so nested calls resolve their own receiver.
func recordFieldArgumentTokens(tokens []cal.Token, scope *localScope) map[int]bool {
	return fieldArgumentTokens(tokens, func(method int) bool { return hasRecordReceiver(tokens, method, scope) })
}

func fieldArgumentTokens(tokens []cal.Token, recordReceiver func(int) bool) map[int]bool {
	var fields map[int]bool
	for lp, tok := range tokens {
		if tok.Kind != cal.TokLParen {
			continue
		}
		method := cal.PrevCode(tokens, lp-1)
		if method < 0 || (tokens[method].Kind != cal.TokIdent && tokens[method].Kind != cal.TokQuotedIdent) {
			continue
		}
		name := strings.ToUpper(tokens[method].IdentName())
		all := recordAllArgsFieldMethods[name]
		if !all && !recordFirstArgFieldMethods[name] {
			continue
		}
		if !recordReceiver(method) {
			continue
		}
		// Record methods take either one leading field or a list of fields.
		for arg := cal.NextCode(tokens, lp+1); arg >= 0; {
			if tokens[arg].Kind != cal.TokIdent && tokens[arg].Kind != cal.TokQuotedIdent {
				break
			}
			end := cal.NextCode(tokens, arg+1)
			if end < 0 || (tokens[end].Kind != cal.TokComma && tokens[end].Kind != cal.TokRParen) {
				break
			}
			if fields == nil {
				fields = make(map[int]bool)
			}
			fields[arg] = true
			if !all || tokens[end].Kind == cal.TokRParen {
				break
			}
			arg = cal.NextCode(tokens, end+1)
		}
	}
	return fields
}

func hasRecordReceiver(tokens []cal.Token, method int, scope *localScope) bool {
	prev := cal.PrevCode(tokens, method-1)
	if prev >= 0 && tokens[prev].Kind == cal.TokDot {
		recv := cal.PrevCode(tokens, prev-1)
		base, _, ok := directReceiverInfo(tokens, recv, scope, scope.osym)
		return ok && strings.EqualFold(base, "Record")
	}
	if prev >= 0 && tokens[prev].Kind == cal.TokScope {
		return false
	}
	// A same-named user procedure takes precedence over an implicit Rec call.
	return scope.osym.hasOwnRec && !scope.knownName(strings.ToLower(tokens[method].IdentName()))
}
