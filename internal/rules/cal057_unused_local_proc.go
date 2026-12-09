package rules

import (
	"fmt"
	"strings"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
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
	cs := cal.ParseCodeSection(code)
	if len(cs.Procedures) == 0 {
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
		if !proc.IsLocal || proc.Name == "" {
			continue
		}
		if proc.IsEvent || proc.IsEventPublisher() || proc.IsEventSubscriber() ||
			proc.HasHandlerOrTestAttribute() || cal.IsSystemTriggerName(proc.Name) {
			continue
		}
		if us := fscope.ProcScope(proc); us.Mode != diffscope.ModeFull {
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
		diags = append(diags, Diagnostic{
			Rule:     config.RuleUnusedLocalProc,
			Severity: SeverityWarning,
			Line:     line,
			Message:  fmt.Sprintf("local procedure '%s' is declared but never used (AA0228)", proc.Name),
			Fixed:    false,
		})
	}
	return diags
}
