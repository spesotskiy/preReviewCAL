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
	changedLines map[int]bool
	scope        *localScope
	locals       *cal.VarSection
	params       []*cal.VarDecl
	tokens       []cal.Token
	withContexts []*withRecordContext

	// Semantic model / scope used by converted record rules.
	model         *semantic.Model
	unit          *semantic.Unit
	coreScope     *semantic.Scope
	coreSymbols   *semantic.ObjectSymbols
	semanticWiths []*semantic.WithRecordContext
}

// One entry per trigger or procedure in Pass 10 traversal order. Identical
// bodies can have different declarations and must keep separate bindings.
type recordBodyCache []recordBodyAnalysis

func analyzeRecordBodies(obj *objectfile.ObjectFile, ws *objectfile.WorkspaceIndex, fs *diffscope.FileScope) recordBodyCache {
	cs := obj.CodeSection()
	model := semantic.Bind(obj, ws)
	osym := objectSymbolsFromCore(model.Symbols)
	var bodies recordBodyCache
	add := func(bodyStartAbs, bodyEndAbs int, us *diffscope.UnitScope, params []*cal.VarDecl, ret *cal.VarDecl, locals *cal.VarSection, unit *semantic.Unit) {
		scope := buildLocalScope(params, ret, locals, osym)
		tokens := model.TokensRelative(bodyStartAbs, bodyEndAbs)
		coreScope := scope.ensureCore()
		if unit != nil && unit.Scope != nil {
			coreScope = unit.Scope
		}
		coreWiths := semantic.LexicalWithContexts(tokens, obj, ws, coreScope, model.Symbols)
		bodies = append(bodies, recordBodyAnalysis{
			obj: obj, ws: ws, offset: bodyStartAbs, changedLines: us.ChangedBodyLines(obj.Raw[bodyStartAbs:bodyEndAbs]),
			scope: scope, locals: locals, params: params, tokens: tokens,
			withContexts: adaptWithContexts(coreWiths),
			model:        model, unit: unit, coreScope: coreScope, coreSymbols: model.Symbols,
			semanticWiths: coreWiths,
		})
	}

	for _, tr := range obj.Triggers {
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
		unit := findModelUnit(model, semantic.UnitTrigger, tr.StartOffset+td.BodyStart)
		add(tr.StartOffset+start, tr.StartOffset+td.BodyEnd, us, nil, nil, td.LocalVars, unit)
	}
	if cs != nil {
		for _, proc := range cs.Procedures {
			us := fs.ProcScope(proc)
			if us.Mode == diffscope.ModeSkip || proc.BodyStart < 0 || proc.BodyEnd <= proc.BodyStart {
				continue
			}
			start := lineStartPos(obj.Code.Raw, proc.BodyStart)
			unit := findModelUnit(model, semantic.UnitProcedure, obj.Code.StartOffset+proc.BodyStart)
			add(obj.Code.StartOffset+start, obj.Code.StartOffset+proc.BodyEnd, us, proc.Params, proc.ReturnVar, proc.LocalVars, unit)
		}
	}
	return bodies
}

func findModelUnit(model *semantic.Model, kind semantic.UnitKind, bodyStart int) *semantic.Unit {
	if model == nil {
		return nil
	}
	for _, u := range model.Units {
		if u.Kind == kind && u.BodyStart == bodyStart {
			return u
		}
	}
	for _, u := range model.Units {
		if u.Kind == kind && u.BodyStart >= 0 && u.BodyEnd > bodyStart && u.BodyStart <= bodyStart {
			return u
		}
	}
	return nil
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
