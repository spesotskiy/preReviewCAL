package rules

import (
	"strings"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/objectfile"
)

// runUnusedLocalProcRule implements CAL057 (AL AA0228: unused LOCAL PROCEDURE).
// Check-only pass 10 rule: it warns on CODE-section LOCAL PROCEDURE declarations
// that are never referenced anywhere else in the object (nor by other
// procedures, embedded triggers, or non-C/AL sections such as Page SourceExpr)
// and never modifies the file. Empty unreferenced local procedures are normally
// already removed by CAL001 in pass 9 (so no duplicate warning here); when
// CAL001 is disabled CAL057 warns on them as well. Self-recursive calls do not
// count as usage: a dead local procedure that only calls itself is still
// flagged. Untouched legacy procedures in diff mode are skipped.
func runUnusedLocalProcRule(obj *objectfile.ObjectFile, cfg *config.Config, fscope *diffscope.FileScope) []Diagnostic {
	if obj.Code == nil {
		return nil
	}
	code := obj.Code.Raw
	cs := obj.CodeSection()
	if len(cs.Procedures) == 0 {
		return nil
	}
	// Reference collection below lexes the whole object, so it runs only when
	// at least one procedure could be reported.
	if !hasCAL057Candidate(cs.Procedures, fscope) {
		return nil
	}

	// Object-level reference space: non-C/AL sections and all embedded triggers
	// (same approach as runEmptyProcsRule).
	objRefs := make(map[string]bool)
	for k := range obj.ExternalRefs {
		objRefs[k] = true
	}
	for _, tr := range obj.Triggers {
		for k := range collectAllIdentRefs(tr.Raw) {
			objRefs[k] = true
		}
	}

	// Reference sets per procedure, from their full text (attributes,
	// header/params, local VAR section, body).
	procRefs := make([]map[string]bool, len(cs.Procedures))
	for i, proc := range cs.Procedures {
		end := proc.EndOffset
		if end < proc.BodyStart {
			end = len(code)
		}
		procRefs[i] = collectAllIdentRefs(code[proc.StartOffset:end])
	}

	var diags []Diagnostic
	for i, proc := range cs.Procedures {
		if !isCAL057Candidate(proc, fscope) {
			continue
		}
		lower := strings.ToLower(proc.Name)
		if objRefs[lower] {
			continue
		}
		referenced := false
		for j := range procRefs {
			if j != i && procRefs[j][lower] {
				referenced = true
				break
			}
		}
		if referenced {
			continue
		}
		line := obj.LineOfOffset(obj.Code.StartOffset + proc.NameStart)
		diags = append(diags, newDiag(config.RuleUnusedLocalProc, SeverityWarning, line, false,
			i18n.MsgCAL057UnusedLocalProc, proc.Name).
			withSpan(obj.Code.StartOffset+proc.NameStart, obj.Code.StartOffset+proc.NameEnd))
	}
	return diags
}

// isCAL057Candidate reports whether proc is a LOCAL procedure that CAL057 can
// report: it is not an event, handler/test or system trigger, and it is in a
// ModeFull unit. Only candidates need the object-wide reference scan.
func isCAL057Candidate(proc *cal.ProcDecl, fscope *diffscope.FileScope) bool {
	if !proc.IsLocal || proc.Name == "" {
		return false
	}
	if proc.IsEvent || proc.IsEventPublisher() || proc.IsEventSubscriber() ||
		proc.HasHandlerOrTestAttribute() || cal.IsSystemTriggerName(proc.Name) {
		return false
	}
	return fscope.ProcScope(proc).Mode == diffscope.ModeFull
}

func hasCAL057Candidate(procs []*cal.ProcDecl, fscope *diffscope.FileScope) bool {
	for _, proc := range procs {
		if isCAL057Candidate(proc, fscope) {
			return true
		}
	}
	return false
}
