package rules

import (
	"maps"
	"strings"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/semantic"
)

// recordFieldArgumentTokens marks only bare field names, never value expressions.
// Scan every opening parenthesis so nested calls resolve their own receiver.
func recordFieldArgumentTokens(tokens []cal.Token, scope *localScope) map[int]bool {
	return fieldArgumentTokens(tokens, func(method int) bool { return hasRecordReceiver(tokens, method, scope) })
}

func fieldArgumentTokens(tokens []cal.Token, recordReceiver func(int) bool) map[int]bool {
	var fields map[int]bool
	visitFieldArguments(tokens, recordFirstArgFieldMethods, recordReceiver, func(arg int) {
		if fields == nil {
			fields = make(map[int]bool)
		}
		fields[arg] = true
	})
	return fields
}

// recordOwnerFirstArgFieldMethods adds FIELDNO for dependency tracking only.
// CAL005, CAL013 and CAL052 keep recordFirstArgFieldMethods unchanged.
var recordOwnerFirstArgFieldMethods = func() map[string]bool {
	m := maps.Clone(recordFirstArgFieldMethods)
	m["FIELDNO"] = true
	return m
}()

func visitFieldArguments(tokens []cal.Token, firstArgMethods map[string]bool, recordReceiver func(int) bool, visit func(int)) {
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
		if !all && !firstArgMethods[name] {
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
			visit(arg)
			if !all || tokens[end].Kind == cal.TokRParen {
				break
			}
			arg = cal.NextCode(tokens, end+1)
		}
	}
}

// RecordArgumentOwners maps bare field arguments to the receiving table ID
// by byte offset. In Other.SETRANGE(Name, Name), only the first Name belongs
// to Other, even when the caller's implicit record has a field named Name.
func RecordArgumentOwners(model *semantic.Model) map[int]int {
	var owners map[int]int
	for _, unit := range model.Units {
		tokens := unit.Significant
		var table, pos int
		visitFieldArguments(tokens, recordOwnerFirstArgFieldMethods, func(method int) bool {
			// Both lists are in token order; avoid scanning the whole model per call.
			start := tokens[method].Start
			for pos < len(unit.References) && unit.References[pos].Start < start {
				pos++
			}
			if pos == len(unit.References) {
				return false
			}
			ref := unit.References[pos]
			if ref.Start != start || !ref.Builtin {
				return false
			}
			if ref.Receiver != nil {
				table = ref.Receiver.SubtypeID
				return ref.Receiver.IsRecord() && table > 0
			}
			for scope := ref.Scope; scope != nil; scope = scope.Parent {
				if scope.With != nil {
					table = scope.With.Target.SubtypeID
					return scope.With.Target.IsRecord() && table > 0
				}
			}
			table = model.Symbols.SourceTable
			if unit.ImplicitSchema != nil {
				table = unit.ImplicitSchema.TableID
			}
			return table > 0
		}, func(arg int) {
			if owners == nil {
				owners = make(map[int]int)
			}
			owners[tokens[arg].Start] = table
		})
	}
	return owners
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
