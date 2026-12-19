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
	cs := obj.CodeSection()
	osym := buildObjectSymbols(obj, cs)
	var bodies recordBodyCache
	add := func(bodyStartAbs, bodyEndAbs int, us *diffscope.UnitScope, params []*cal.VarDecl, ret *cal.VarDecl, locals *cal.VarSection) {
		scope := buildLocalScope(params, ret, locals, osym)
		body := obj.Raw[bodyStartAbs:bodyEndAbs]
		tokens := semantic.TokenizeCode(body)
		coreWiths := semantic.LexicalWithContexts(tokens, obj, ws, scope.ensureCore(), osym.semanticSymbols())
		bodies = append(bodies, recordBodyAnalysis{
			obj: obj, ws: ws, offset: bodyStartAbs, endOffset: bodyEndAbs, changedLines: us.ChangedBodyLines(body),
			scope: scope, tokens: tokens,
			withContexts:  adaptWithContexts(coreWiths),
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
		add(tr.StartOffset+start, tr.StartOffset+td.BodyEnd, us, nil, nil, td.LocalVars)
	}
	if cs != nil {
		for _, proc := range cs.Procedures {
			us := fs.ProcScope(proc)
			if us.Mode == diffscope.ModeSkip || proc.BodyStart < 0 || proc.BodyEnd <= proc.BodyStart {
				continue
			}
			start := lineStartPos(obj.Code.Raw, proc.BodyStart)
			add(obj.Code.StartOffset+start, obj.Code.StartOffset+proc.BodyEnd, us, proc.Params, proc.ReturnVar, proc.LocalVars)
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
