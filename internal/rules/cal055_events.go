package rules

import (
	"strings"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/objectfile"
)

// runEventSignatureRule implements CAL055 (AL AA0207 + LC0073) as engine
// Pass 9b. AA0207: a NAV 2017 [EventSubscriber] procedure that is not LOCAL
// gets "LOCAL " inserted before its PROCEDURE keyword (auto-fixed). LC0073: the
// Boolean "handled" flags of event publishers must be passed by VAR; these are
// only reported (Fixed=false) and never edit the file bytes. lineMap maps lines
// of the current buffer back to the original input for diff-scope checks.
func runEventSignatureRule(obj *objectfile.ObjectFile, cfg *config.Config, fscope *diffscope.FileScope, lineMap []int) ([]objectfile.SpanEdit, []Diagnostic) {
	return runEventSignatureRuleMode(obj, cfg, fscope, lineMap, false)
}

// runEventSignatureRuleAnalyze is the read-only ModeAnalyze variant of CAL055.
func runEventSignatureRuleAnalyze(obj *objectfile.ObjectFile, cfg *config.Config, fscope *diffscope.FileScope, lineMap []int) []Diagnostic {
	_, diags := runEventSignatureRuleMode(obj, cfg, fscope, lineMap, true)
	return diags
}

func runEventSignatureRuleMode(obj *objectfile.ObjectFile, cfg *config.Config, fscope *diffscope.FileScope, lineMap []int, analyze bool) ([]objectfile.SpanEdit, []Diagnostic) {
	if !cfg.IsRuleEnabled(config.RuleEventSignature) {
		return nil, nil
	}
	if obj.Code == nil {
		return nil, nil
	}
	var edits []objectfile.SpanEdit
	var diags []Diagnostic
	cs := obj.CodeSection()
	for _, proc := range cs.Procedures {
		if !cal055ProcReportable(obj, proc, fscope, lineMap) {
			continue
		}
		// AA0207: event subscribers must be LOCAL.
		if proc.IsEventSubscriber() && !proc.IsLocal && !proc.IsEvent {
			line := obj.LineOfOffset(obj.Code.StartOffset + proc.NameStart)
			spanStart, spanEnd := obj.Code.StartOffset+proc.NameStart, obj.Code.StartOffset+proc.NameEnd
			if headerStartsWithProcedure(obj.Code.Raw, proc.HeaderStart) {
				at := obj.Code.StartOffset + proc.HeaderStart
				edits = append(edits, objectfile.SpanEdit{Start: at, End: at, NewText: "LOCAL "})
				d := newDiag(config.RuleEventSignature, SeverityInfo, line, true,
					i18n.MsgCAL055SubscriberNotLocal, proc.Name).withSpan(spanStart, spanEnd)
				if analyze {
					d = attachDiagnosticFix(d, "Declare event subscriber LOCAL",
						TextEdit{Start: at, End: at, NewText: "LOCAL "})
				}
				diags = append(diags, d)
			} else {
				diags = append(diags, newDiag(config.RuleEventSignature, SeverityWarning, line, false,
					i18n.MsgCAL055SubscriberNotLocal, proc.Name).withSpan(spanStart, spanEnd))
			}
		}
		// LC0073: handled flags of event publishers must be passed by VAR.
		if proc.IsEventPublisher() {
			for _, param := range proc.Params {
				if !isHandledFlagParam(param, cfg.ParamSuffix()) || param.IsVarParam {
					continue
				}
				diags = append(diags, newDiag(config.RuleEventSignature, SeverityWarning,
					obj.LineOfOffset(obj.Code.StartOffset+param.NameStart), false,
					i18n.MsgCAL055HandledNotByVar, param.Name, proc.Name).
					withSpan(obj.Code.StartOffset+param.NameStart, obj.Code.StartOffset+param.NameEnd))
			}
		}
	}
	return sortAndFilterSpanEdits(edits), diags
}

// headerStartsWithProcedure reports whether the PROCEDURE keyword (case
// insensitive, whole word) starts at byte offset start of code. It guards the
// LOCAL insertion so malformed headers never receive a SpanEdit.
func headerStartsWithProcedure(code string, start int) bool {
	const kw = "PROCEDURE"
	end := start + len(kw)
	if start < 0 || end > len(code) || !strings.EqualFold(code[start:end], kw) {
		return false
	}
	return end == len(code) || !isASCIIIdentPart(code[end])
}

// cal055ProcReportable applies the diff scoping: untouched existing procedures
// are skipped; in partial mode only changes touching the procedure's
// attributes/header make it reportable. Line numbers of the current buffer are
// mapped to the original input through lineMap (empty = identity) because
// earlier passes may have shifted them.
func cal055ProcReportable(obj *objectfile.ObjectFile, proc *cal.ProcDecl, fscope *diffscope.FileScope, lineMap []int) bool {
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
			origLine := line
			if len(lineMap) > 0 {
				origLine = lookupOrigLine(lineMap, line)
			}
			if fscope.LineChanged(origLine) {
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

func isASCIIIdentPart(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}
