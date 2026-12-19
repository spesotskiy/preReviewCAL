package rules

import (
	"prereviewcal/internal/cal"
	"prereviewcal/internal/objectfile"
	"prereviewcal/internal/semantic"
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
// The resolution logic lives in internal/semantic.
func lexicalWithContexts(tokens []cal.Token, obj *objectfile.ObjectFile, ws *objectfile.WorkspaceIndex, scope *localScope, osym *objectSymbols) []*withRecordContext {
	var core *semantic.Scope
	if scope != nil {
		core = scope.ensureCore()
	}
	return adaptWithContexts(semantic.LexicalWithContexts(tokens, obj, ws, core, osym.semanticSymbols()))
}

func adaptWithContexts(coreContexts []*semantic.WithRecordContext) []*withRecordContext {
	if coreContexts == nil {
		return nil
	}
	out := make([]*withRecordContext, len(coreContexts))
	for i, ctx := range coreContexts {
		if ctx == nil {
			continue
		}
		out[i] = &withRecordContext{
			active: ctx.Active,
			name:   ctx.Name,
			schema: ctx.Schema,
		}
	}
	return out
}

func withContextAt(contexts []*withRecordContext, i int) withRecordContext {
	if contexts == nil || i < 0 || i >= len(contexts) || contexts[i] == nil {
		return withRecordContext{}
	}
	return *contexts[i]
}
