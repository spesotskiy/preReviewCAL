package rules

import (
	"strings"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/objectfile"
)

// runEventSignatureCheck (CAL055) is a read-only check (AL AA0207 + LC0073)
// running in the final pass over the fully transformed file: NAV 2017
// [EventSubscriber] procedures must be declared LOCAL, and the Boolean
// "handled" flags of event publishers ([Integration]/[Business] and AL
// [IntegrationEvent]/[BusinessEvent]) must be passed by VAR. It never edits
// the file bytes.
func runEventSignatureCheck(obj *objectfile.ObjectFile, cfg *config.Config, fscope *diffscope.FileScope) []Diagnostic {
	if !cfg.IsRuleEnabled(config.RuleEventSignature) {
		return nil
	}
	if obj.Code == nil {
		return nil
	}
	var diags []Diagnostic
	cs := obj.CodeSection()
	for _, proc := range cs.Procedures {
		if !cal055ProcReportable(obj, proc, fscope) {
			continue
		}
		// AA0207: event subscribers must be LOCAL.
		if proc.IsEventSubscriber() && !proc.IsLocal {
			diags = append(diags, newDiag(config.RuleEventSignature, SeverityWarning,
				obj.LineOfOffset(obj.Code.StartOffset+proc.NameStart), false,
				i18n.MsgCAL055SubscriberNotLocal, proc.Name))
		}
		// LC0073: handled flags of event publishers must be passed by VAR.
		if proc.IsEventPublisher() {
			for _, param := range proc.Params {
				if !isHandledFlagParam(param, cfg.ParamSuffix()) || param.IsVarParam {
					continue
				}
				diags = append(diags, newDiag(config.RuleEventSignature, SeverityWarning,
					obj.LineOfOffset(obj.Code.StartOffset+param.NameStart), false,
					i18n.MsgCAL055HandledNotByVar, param.Name, proc.Name))
			}
		}
	}
	return diags
}

// cal055ProcReportable applies the diff scoping: untouched existing procedures
// are skipped; in partial mode only changes touching the procedure's
// attributes/header make it reportable.
func cal055ProcReportable(obj *objectfile.ObjectFile, proc *cal.ProcDecl, fscope *diffscope.FileScope) bool {
	us := fscope.ProcScope(proc)
	switch us.Mode {
	case diffscope.ModeSkip:
		return false
	case diffscope.ModePartial:
		startLine := obj.LineOfOffset(obj.Code.StartOffset + proc.StartOffset)
		endOff := proc.HeaderEnd
		if endOff <= proc.StartOffset {
			endOff = proc.NameEnd
		}
		endLine := obj.LineOfOffset(obj.Code.StartOffset + endOff)
		for line := startLine; line <= endLine; line++ {
			if fscope.LineChanged(line) {
				return true
			}
		}
		return false
	default: // ModeFull
		return true
	}
}

// isHandledFlagParam reports whether a Boolean parameter is a handled flag:
// named Handled / IsHandled (or ending in "handled", also allowing a trailing
// CAL011 parameter suffix like in IsHandledP -> IsHandled). Non-Boolean
// parameters (HandledBy : Code[50], HandledDate : Date) never match.
func isHandledFlagParam(param *cal.VarDecl, paramSuffix string) bool {
	if !strings.EqualFold(param.BaseType, "Boolean") {
		return false
	}
	lower := strings.ToLower(param.Name)
	if isHandledName(lower) {
		return true
	}
	if paramSuffix != "" {
		suffix := strings.ToLower(paramSuffix)
		if strings.HasSuffix(lower, suffix) && isHandledName(strings.TrimSuffix(lower, suffix)) {
			return true
		}
	}
	return false
}

func isHandledName(lower string) bool {
	return lower == "handled" || lower == "ishandled" || strings.HasSuffix(lower, "handled")
}
