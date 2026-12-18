package rules

import (
	"prereviewcal/internal/cal"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/objectfile"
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
}

// One entry per trigger or procedure in Pass 10 traversal order. Identical
// bodies can have different declarations and must keep separate bindings.
type recordBodyCache []recordBodyAnalysis

func analyzeRecordBodies(obj *objectfile.ObjectFile, ws *objectfile.WorkspaceIndex, fs *diffscope.FileScope) recordBodyCache {
	cs := obj.CodeSection()
	osym := buildObjectSymbols(obj, cs)
	var bodies recordBodyCache
	add := func(body string, offset int, us *diffscope.UnitScope, params []*cal.VarDecl, ret *cal.VarDecl, locals *cal.VarSection) {
		scope := buildLocalScope(params, ret, locals, osym)
		tokens := cal.Lex(body)
		bodies = append(bodies, recordBodyAnalysis{
			obj: obj, ws: ws, offset: offset, changedLines: us.ChangedBodyLines(body),
			scope: scope, locals: locals, params: params, tokens: tokens,
			withContexts: lexicalWithContexts(tokens, obj, ws, scope, osym),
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
		add(tr.Raw[start:td.BodyEnd], tr.StartOffset+start, us, nil, nil, td.LocalVars)
	}
	if cs != nil {
		for _, proc := range cs.Procedures {
			us := fs.ProcScope(proc)
			if us.Mode == diffscope.ModeSkip || proc.BodyStart < 0 || proc.BodyEnd <= proc.BodyStart {
				continue
			}
			start := lineStartPos(obj.Code.Raw, proc.BodyStart)
			add(obj.Code.Raw[start:proc.BodyEnd], obj.Code.StartOffset+start, us, proc.Params, proc.ReturnVar, proc.LocalVars)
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
