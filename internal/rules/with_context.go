package rules

import (
	"strings"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/objectfile"
)

// An active WITH with no schema shadows Rec just as a known target does.
type withRecordContext struct {
	active bool
	name   string
	schema *objectfile.TableSchema
}

func (ctx withRecordContext) tableID(osym *objectSymbols) int {
	if ctx.active {
		if ctx.schema == nil {
			return 0
		}
		return ctx.schema.TableID
	}
	if osym.hasOwnRec {
		return osym.sourceTable
	}
	return 0
}

// Index the original tokens, without expanding WITH or moving diagnostics.
// Inner statements overwrite only their own range in the enclosing binding.
func lexicalWithContexts(tokens []cal.Token, obj *objectfile.ObjectFile, ws *objectfile.WorkspaceIndex, scope *localScope, osym *objectSymbols) []*withRecordContext {
	var contexts []*withRecordContext
	for i := range tokens {
		if !isStructWord(tokens, i, "WITH") {
			continue
		}
		doIdx := findDoAfterWith(tokens, i)
		if doIdx < 0 {
			continue
		}
		start := cal.NextCode(tokens, doIdx+1)
		stmt := parseOneStatement(tokens, start, len(tokens))
		if !stmt.ok {
			continue
		}
		ctx := &withRecordContext{active: true}
		// Only a single direct Record target can be resolved unambiguously.
		recv := cal.NextCode(tokens, i+1)
		if recv >= 0 && cal.NextCode(tokens, recv+1) == doIdx {
			if base, id, ok := directReceiverInfo(tokens, recv, scope, osym); ok && strings.EqualFold(base, "Record") {
				ctx.name = tokens[recv].IdentName()
				ctx.schema = lookupTableSchema(obj, ws, id)
			}
		}
		if contexts == nil {
			contexts = make([]*withRecordContext, len(tokens))
		}
		for j := start; j < stmt.end; j++ {
			contexts[j] = ctx
		}
	}
	return contexts
}

func withContextAt(contexts []*withRecordContext, i int) withRecordContext {
	if contexts == nil || contexts[i] == nil {
		return withRecordContext{}
	}
	return *contexts[i]
}
