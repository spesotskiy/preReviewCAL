package rules

import (
	"prereviewcal/internal/cal"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/objectfile"
	"prereviewcal/internal/semantic"
)

// Call fixes and record checks share one read-only analysis, even for bodies with
// no WITH (nil withContexts).
type recordBodyAnalysis struct {
	obj          *objectfile.ObjectFile
	ws           *objectfile.WorkspaceIndex
	offset       int
	endOffset    int
	changedLines map[int]bool
	scope        *localScope
	tokens       []cal.Token
	withContexts []*withRecordContext

	semanticWiths []*semantic.WithRecordContext
	// cache is the per-Process unit body cache that supplied tokens/scope; it
	// may be nil for direct test calls and is only used for auxiliary text
	// token lookups (e.g. TextConst type fragments).
	cache *unitBodyCache
}

// bodyEnd returns the absolute end offset of the body slice in obj.Raw. Analyses
// built without endOffset fall back to the end of the last token, then to the
// end of the file.
func (u *recordBodyAnalysis) bodyEnd() int {
	raw := len(u.obj.Raw)
	if u.endOffset > u.offset && u.endOffset <= raw {
		return u.endOffset
	}
	if n := len(u.tokens); n > 0 {
		if end := u.offset + u.tokens[n-1].End; end >= u.offset && end <= raw {
			return end
		}
	}
	return raw
}

// One entry per trigger or procedure in Pass 10 traversal order. Identical
// bodies can have different declarations and must keep separate bindings.
type recordBodyCache []recordBodyAnalysis

func analyzeRecordBodies(obj *objectfile.ObjectFile, ws *objectfile.WorkspaceIndex, fs *diffscope.FileScope) recordBodyCache {
	return analyzeRecordBodiesWithCache(obj, ws, fs, nil)
}

// analyzeRecordBodiesWithCache builds the record body analyses using the shared
// unitBodyCache (when non-nil). The cache supplies token streams keyed by body
// text (so unchanged bodies survive ModeFix reparses) and local scopes/WITH
// bindings keyed by (obj, unit index), and memoizes the completed analysis.
func analyzeRecordBodiesWithCache(obj *objectfile.ObjectFile, ws *objectfile.WorkspaceIndex, fs *diffscope.FileScope, cache *unitBodyCache) recordBodyCache {
	if cache != nil {
		cache.bindObj(obj)
		if cache.bodiesSet && cache.bodiesObj == obj && cache.bodiesWS == ws && cache.bodiesFS == fs {
			cache.noteRecordBodiesReused(len(cache.bodies))
			return cache.bodies
		}
	}
	bodies := buildRecordBodies(obj, ws, fs, cache)
	if cache != nil {
		cache.bodiesObj = obj
		cache.bodiesWS = ws
		cache.bodiesFS = fs
		cache.bodiesSet = true
		cache.bodies = bodies
	}
	return bodies
}

func buildRecordBodies(obj *objectfile.ObjectFile, ws *objectfile.WorkspaceIndex, fs *diffscope.FileScope, cache *unitBodyCache) recordBodyCache {
	cs := obj.CodeSection()
	var osym *objectSymbols
	if cache != nil {
		osym = cache.symbolsFor(obj, cs)
	} else {
		osym = buildObjectSymbols(obj, cs)
	}
	var bodies recordBodyCache
	add := func(kind unitKind, index int, bodyStartAbs, bodyEndAbs int, us *diffscope.UnitScope, params []*cal.VarDecl, ret *cal.VarDecl, locals *cal.VarSection) {
		body := obj.Raw[bodyStartAbs:bodyEndAbs]
		var tokens []cal.Token
		if cache != nil {
			tokens = cache.tokensForUnit(obj, kind, index, body)
		} else {
			tokens = semantic.TokenizeCode(body)
		}
		var scope *localScope
		if cache != nil {
			scope = cache.scopeForUnit(obj, kind, index, params, ret, locals, osym)
		} else {
			scope = buildLocalScope(params, ret, locals, osym)
		}
		var withs []*withRecordContext
		var coreWiths []*semantic.WithRecordContext
		if cache != nil {
			withs, coreWiths = cache.withContextsForUnit(obj, kind, index, tokens, ws, scope, osym)
		} else {
			coreWiths = semantic.LexicalWithContexts(tokens, obj, ws, scope.ensureCore(), osym.semanticSymbols())
			withs = adaptWithContexts(coreWiths)
		}
		bodies = append(bodies, recordBodyAnalysis{
			obj: obj, ws: ws, offset: bodyStartAbs, endOffset: bodyEndAbs, changedLines: us.ChangedBodyLines(body),
			scope: scope, tokens: tokens,
			withContexts:  withs,
			semanticWiths: coreWiths,
			cache:         cache,
		})
	}

	for ti, tr := range obj.Triggers {
		us := fs.TriggerScope(tr)
		if us.Mode == diffscope.ModeSkip {
			continue
		}
		td := obj.ParseTrigger(tr)
		if td.BodyStart < 0 || td.BodyEnd <= td.BodyStart {
			continue
		}
		start := td.BodyStart
		if td.LocalVars != nil {
			if ls := lineStartPos(tr.Raw, start); ls >= td.LocalVars.EndOffset {
				start = ls
			}
		}
		add(unitTrigger, ti, tr.StartOffset+start, tr.StartOffset+td.BodyEnd, us, nil, nil, td.LocalVars)
	}
	if cs != nil {
		for pi, proc := range cs.Procedures {
			us := fs.ProcScope(proc)
			if us.Mode == diffscope.ModeSkip || proc.BodyStart < 0 || proc.BodyEnd <= proc.BodyStart {
				continue
			}
			start := lineStartPos(obj.Code.Raw, proc.BodyStart)
			add(unitProcedure, pi, obj.Code.StartOffset+start, obj.Code.StartOffset+proc.BodyEnd, us, proc.Params, proc.ReturnVar, proc.LocalVars)
		}
	}
	return bodies
}

func (bodies recordBodyCache) check(fn func(*recordBodyAnalysis) []Diagnostic) []Diagnostic {
	var diags []Diagnostic
	for i := range bodies {
		diags = append(diags, fn(&bodies[i])...)
	}
	return diags
}

func (bodies recordBodyCache) apply(fn func(*recordBodyAnalysis) ([]objectfile.SpanEdit, []Diagnostic)) ([]objectfile.SpanEdit, []Diagnostic) {
	var edits []objectfile.SpanEdit
	var diags []Diagnostic
	for i := range bodies {
		e, d := fn(&bodies[i])
		edits = append(edits, e...)
		diags = append(diags, d...)
	}
	return edits, diags
}
