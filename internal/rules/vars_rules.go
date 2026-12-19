package rules

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/objectfile"
	"prereviewcal/internal/semantic"
)

// runUnusedLocalVarRule implements CAL001: remove unused local variables (and empty local VAR sections).
func runUnusedLocalVarRule(obj *objectfile.ObjectFile, cfg *config.Config, fscope *diffscope.FileScope) ([]objectfile.SpanEdit, []Diagnostic) {
	return runUnusedLocalVarRuleMode(obj, cfg, fscope, false)
}

// runUnusedLocalVarRuleAnalyze is the read-only ModeAnalyze variant of CAL001
// unused-local removal (empty triggers/procs are handled separately by Pass 9).
func runUnusedLocalVarRuleAnalyze(obj *objectfile.ObjectFile, cfg *config.Config, fscope *diffscope.FileScope) []Diagnostic {
	_, diags := runUnusedLocalVarRuleMode(obj, cfg, fscope, true)
	return diags
}

func runUnusedLocalVarRuleMode(obj *objectfile.ObjectFile, _ *config.Config, fscope *diffscope.FileScope, analyze bool) ([]objectfile.SpanEdit, []Diagnostic) {
	var spanEdits []objectfile.SpanEdit
	var diags []Diagnostic
	model := semantic.Bind(obj, nil)

	// Embedded triggers.
	for _, tr := range obj.Triggers {
		us := fscope.TriggerScope(tr)
		if us.Mode == diffscope.ModeSkip {
			continue
		}
		td := obj.ParseTrigger(tr)
		if td.LocalVars == nil || len(td.LocalVars.Decls) == 0 || td.BodyStart < 0 {
			continue
		}
		refs := model.UnqualifiedRefsRange(tr.StartOffset+td.BodyStart, tr.StartOffset+td.BodyEnd)
		edits, localDiags := removeUnusedVars(tr.Raw, td.LocalVars, refs, nil, true, tr.BaseIndent, obj.LineEnding, obj, tr.StartOffset, config.RuleUnusedLocalVar)
		if analyze {
			attachVarRemovalFixes(localDiags, edits, tr.StartOffset, "Remove unused variable")
		}
		diags = append(diags, localDiags...)
		if len(edits) > 0 {
			spanEdits = append(spanEdits, textEditsToSpanEdits(tr.Raw, tr.StartOffset, edits)...)
		}
	}

	// CODE section procedures.
	if obj.Code != nil {
		cs := obj.CodeSection()
		var codeEdits []textEdit
		for _, proc := range cs.Procedures {
			us := fscope.ProcScope(proc)
			if us.Mode == diffscope.ModeSkip {
				continue
			}
			if proc.LocalVars == nil || len(proc.LocalVars.Decls) == 0 || proc.BodyStart < 0 {
				continue
			}
			refs := model.UnqualifiedRefsRange(obj.Code.StartOffset+proc.BodyStart, obj.Code.StartOffset+proc.BodyEnd)
			edits, localDiags := removeUnusedVars(obj.Code.Raw, proc.LocalVars, refs, nil, false, 4, obj.LineEnding, obj, obj.Code.StartOffset, config.RuleUnusedLocalVar)
			if analyze {
				attachVarRemovalFixes(localDiags, edits, obj.Code.StartOffset, "Remove unused local variable")
			}
			diags = append(diags, localDiags...)
			codeEdits = append(codeEdits, edits...)
		}
		if len(codeEdits) > 0 {
			spanEdits = append(spanEdits, textEditsToSpanEdits(obj.Code.Raw, obj.Code.StartOffset, codeEdits)...)
		}
	}

	return sortAndFilterSpanEdits(spanEdits), diags
}

// attachVarRemovalFixes attaches var-removal edits to their diagnostics in
// original-input coordinates. When a whole VAR section is removed, every
// affected diagnostic shares the single section-removal Fix (applying it once
// removes the whole section).
func attachVarRemovalFixes(diags []Diagnostic, edits []textEdit, baseOffset int, title string) {
	if len(diags) == 0 || len(edits) == 0 {
		return
	}
	abs := make([]TextEdit, len(edits))
	for i, ed := range edits {
		abs[i] = TextEdit{Start: baseOffset + ed.start, End: baseOffset + ed.end, NewText: ed.newText}
	}
	for i := range diags {
		if len(abs) == len(diags) {
			diags[i] = attachDiagnosticFix(diags[i], title, abs[i])
		} else {
			diags[i] = attachDiagnosticFix(diags[i], title, abs...)
		}
	}
}

// runUnusedGlobalVarRule implements CAL002: remove unused global variables.
func runUnusedGlobalVarRule(obj *objectfile.ObjectFile, cfg *config.Config) ([]objectfile.SpanEdit, []Diagnostic) {
	return runUnusedGlobalVarRuleMode(obj, cfg, false)
}

// runUnusedGlobalVarRuleAnalyze is the read-only ModeAnalyze variant of CAL002.
func runUnusedGlobalVarRuleAnalyze(obj *objectfile.ObjectFile, cfg *config.Config) []Diagnostic {
	_, diags := runUnusedGlobalVarRuleMode(obj, cfg, true)
	return diags
}

func runUnusedGlobalVarRuleMode(obj *objectfile.ObjectFile, _ *config.Config, analyze bool) ([]objectfile.SpanEdit, []Diagnostic) {
	if obj.Code == nil {
		return nil, nil
	}
	cs := obj.CodeSection()
	if cs.GlobalVars == nil || len(cs.GlobalVars.Decls) == 0 {
		return nil, nil
	}

	// Gather references from ALL embedded triggers, ALL procedures, and non-C/AL ExternalRefs.
	model := semantic.Bind(obj, nil)
	used := make(map[string]bool)
	for k := range obj.ExternalRefs {
		used[k] = true
	}
	for _, tr := range obj.Triggers {
		td := obj.ParseTrigger(tr)
		if td.BodyStart >= 0 && td.BodyEnd > td.BodyStart {
			for k := range model.UnqualifiedRefsRange(tr.StartOffset+td.BodyStart, tr.StartOffset+td.BodyEnd) {
				used[k] = true
			}
		}
	}
	for _, proc := range cs.Procedures {
		if proc.IsEvent {
			// EVENT MyDotNet@1000::OnSomething -> mark MyDotNet as used!
			for k := range semantic.UnqualifiedRefs(proc.RawName) {
				used[k] = true
			}
		}
		if proc.BodyStart >= 0 && proc.BodyEnd > proc.BodyStart {
			// Exclude identifiers shadowed by local vars / params of this procedure?
			// Conservative approach: if referenced anywhere unqualified and NOT shadowed by local/param, mark global used.
			localNames := make(map[string]bool)
			for _, p := range proc.Params {
				localNames[strings.ToLower(p.Name)] = true
			}
			if proc.ReturnVar != nil {
				localNames[strings.ToLower(proc.ReturnVar.Name)] = true
			}
			if proc.LocalVars != nil {
				for _, lv := range proc.LocalVars.Decls {
					localNames[strings.ToLower(lv.Name)] = true
				}
			}
			for k := range model.UnqualifiedRefsRange(obj.Code.StartOffset+proc.BodyStart, obj.Code.StartOffset+proc.BodyEnd) {
				if !localNames[k] {
					used[k] = true
				}
			}
		}
	}

	// Protect WITHEVENTS and INDATASET global variables from deletion.
	for _, gv := range cs.GlobalVars.Decls {
		if gv.IsWithEvents || gv.IsInDataSet {
			used[strings.ToLower(gv.Name)] = true
		}
	}

	edits, diags := removeUnusedVars(obj.Code.Raw, cs.GlobalVars, used, nil, false, 4, obj.LineEnding, obj, obj.Code.StartOffset, config.RuleUnusedGlobalVar)
	if len(edits) == 0 {
		return nil, diags
	}

	// Clean up leading blank line if global VAR was completely deleted. The old
	// whole-CODE replacement ran strings.TrimLeft(newCode, "\r\n"); express the
	// same leading-newline trim as an additional granular deletion.
	if len(edits) == 1 && edits[0].start == cs.GlobalVars.StartOffset {
		start, end := edits[0].start, edits[0].end
		raw := obj.Code.Raw
		prefix := raw[:start]
		k1 := 0
		for k1 < len(prefix) && (prefix[k1] == '\r' || prefix[k1] == '\n') {
			k1++
		}
		if k1 == len(prefix) {
			suffix := raw[end:]
			k2 := 0
			for k2 < len(suffix) && (suffix[k2] == '\r' || suffix[k2] == '\n') {
				k2++
			}
			edits = []textEdit{{start: 0, end: end + k2, newText: ""}}
		} else if k1 > 0 {
			edits = []textEdit{{start: 0, end: k1, newText: ""}, edits[0]}
		}
	}

	if analyze {
		attachVarRemovalFixes(diags, edits, obj.Code.StartOffset, "Remove unused global variable")
	}

	return textEditsToSpanEdits(obj.Code.Raw, obj.Code.StartOffset, edits), diags
}

// runEmptyTriggersAndProcsRuleAnalyze turns the removable Pass 9 findings into
// ModeAnalyze diagnostics with atomic deletion Fixes; warning-only findings get
// Fixes = nil.
func runEmptyTriggersAndProcsRuleAnalyze(obj *objectfile.ObjectFile, cfg *config.Config, fscope *diffscope.FileScope) []Diagnostic {
	edits, diags, _ := runEmptyTriggersAndProcsRule(obj, cfg, fscope)
	for i := range diags {
		if !diags[i].Fixed || !diags[i].HasRange() {
			continue
		}
		best := -1
		for k, ed := range edits {
			if ed.Start <= diags[i].Start && diags[i].End <= ed.End {
				if best == -1 || (ed.End-ed.Start) < (edits[best].End-edits[best].Start) {
					best = k
				}
			}
		}
		if best >= 0 {
			ed := edits[best]
			diags[i] = attachDiagnosticFix(diags[i],
				"Remove empty trigger or unreferenced local procedure",
				TextEdit{Start: ed.Start, End: ed.End, NewText: ed.NewText})
		}
	}
	return diags
}

// runUnusedParamRule implements CAL003: report warnings for unused procedure parameters (never auto-deletes).
func runUnusedParamRule(obj *objectfile.ObjectFile, _ *config.Config, fscope *diffscope.FileScope) ([]objectfile.SpanEdit, []Diagnostic) {
	if obj.Code == nil {
		return nil, nil
	}
	cs := obj.CodeSection()
	var diags []Diagnostic

	for _, proc := range cs.Procedures {
		us := fscope.ProcScope(proc)
		if us.Mode != diffscope.ModeFull {
			continue
		}
		if proc.IsEvent || proc.BodyStart < 0 || proc.BodyEnd <= proc.BodyStart {
			continue
		}
		// Skip event publishers (NAV 2017 [Integration]/[Business] and AL [IntegrationEvent]/[BusinessEvent],
		// their bodies are intentionally empty) and system triggers (task 1.4).
		if proc.IsEventPublisher() || cal.IsSystemTriggerName(proc.Name) {
			continue
		}
		refs := collectUnqualifiedRefs(obj.Code.Raw[proc.BodyStart:proc.BodyEnd])
		for _, param := range proc.Params {
			if !refs[strings.ToLower(param.Name)] {
				diags = append(diags, newDiag(config.RuleUnusedParam, SeverityWarning,
					obj.LineOfOffset(obj.Code.StartOffset+param.NameStart), false,
					i18n.MsgCAL003UnusedParam, param.Name, proc.Name).
					withSpan(obj.Code.StartOffset+param.NameStart, obj.Code.StartOffset+param.NameEnd))
			}
		}
	}
	return nil, diags
}

// runLocalTextConstRule implements CAL004: TextConst must be global (promote local TextConst to global VAR).
// When the local name ends with the configured local-var suffix (default "L") preceded by a lowercase
// letter or digit, the suffix is stripped for the global name (BirthDateErrL -> BirthDateErr,
// TextConst1L -> TextConst1, but InvalidXML is kept). An identical global TextConst (same lower name
// and same TypeText) is reused instead of adding a duplicate declaration. Name conflicts block the
// automatic move with a warning.
func runLocalTextConstRule(obj *objectfile.ObjectFile, cfg *config.Config, fscope *diffscope.FileScope) ([]objectfile.SpanEdit, []Diagnostic) {
	if obj.Code == nil {
		return nil, nil
	}
	cs := obj.CodeSection()
	osym := buildObjectSymbols(obj, cs)
	localSuffix := "L"
	if cfg != nil {
		localSuffix = cfg.LocalVarSuffix()
	}

	existingGlobals := make(map[string]*cal.VarDecl)
	maxGlobalID := 1000
	if cs.GlobalVars != nil {
		for _, gv := range cs.GlobalVars.Decls {
			g := *gv
			existingGlobals[strings.ToLower(gv.Name)] = &g
			if id, err := strconv.Atoi(gv.ID); err == nil && id >= maxGlobalID {
				maxGlobalID = id + 1
			}
		}
	}

	var promotedLines []string
	var spanEdits []objectfile.SpanEdit
	var codeEdits []textEdit
	var diags []Diagnostic

	promoteFromVarSection := func(raw string, vs *cal.VarSection, us *diffscope.UnitScope, isTrigger bool, baseIndent int, fileBaseOffset int, bodyStart, bodyEnd int, scope *localScope) []textEdit {
		if us.Mode == diffscope.ModeSkip || vs == nil || len(vs.Decls) == 0 {
			return nil
		}
		var toRemove []*cal.VarDecl
		renames := make(map[string]string)
		for _, vd := range vs.Decls {
			if !vd.IsTextConst {
				continue
			}
			if !us.IsNewLocalVar(vd.Name) {
				continue
			}
			lineNum := obj.LineOfOffset(fileBaseOffset + vd.NameStart)
			lower := strings.ToLower(vd.Name)
			newName := vd.Name
			renamed := false

			if stripped, ok := stripLocalVarSuffix(vd.Name, localSuffix); ok {
				newLower := strings.ToLower(stripped)
				if g, exists := existingGlobals[newLower]; exists {
					if g.IsTextConst && g.TypeText == vd.TypeText {
						// Identical global TextConst already declared: reuse it,
						// drop the local one and repoint references.
						toRemove = append(toRemove, vd)
						renames[lower] = g.Name
						diags = append(diags, newDiag(config.RuleLocalTextConst, SeverityInfo, lineNum, true,
							i18n.MsgCAL004TextConstReused, vd.Name, g.Name).
							withSpan(fileBaseOffset+vd.NameStart, fileBaseOffset+vd.NameEnd))
						continue
					}
					diags = append(diags, newDiag(config.RuleLocalTextConst, SeverityWarning, lineNum, false,
						i18n.MsgCAL004SuffixConflict, vd.Name, g.Name, localSuffix).
						withSpan(fileBaseOffset+vd.NameStart, fileBaseOffset+vd.NameEnd))
					continue
				}
				_, procConflict := osym.procs[newLower]
				_, fieldConflict := osym.ownFields[newLower]
				_, diConflict := osym.dataItems[newLower]
				if procConflict || fieldConflict || diConflict || obj.ExternalRefs[newLower] || scope.vars[newLower] != nil {
					diags = append(diags, newDiag(config.RuleLocalTextConst, SeverityWarning, lineNum, false,
						i18n.MsgCAL004SymbolConflict, vd.Name, stripped, localSuffix).
						withSpan(fileBaseOffset+vd.NameStart, fileBaseOffset+vd.NameEnd))
					continue
				}
				newName = stripped
				renamed = true
			}

			if g := existingGlobals[lower]; g != nil && !renamed {
				if g.IsTextConst && g.TypeText == vd.TypeText {
					toRemove = append(toRemove, vd)
					diags = append(diags, newDiag(config.RuleLocalTextConst, SeverityInfo, lineNum, true,
						i18n.MsgCAL004TextConstReused, vd.Name, g.Name).
						withSpan(fileBaseOffset+vd.NameStart, fileBaseOffset+vd.NameEnd))
					continue
				}
				diags = append(diags, newDiag(config.RuleLocalTextConst, SeverityWarning, lineNum, false,
					i18n.MsgCAL004GlobalConflict, vd.Name).
					withSpan(fileBaseOffset+vd.NameStart, fileBaseOffset+vd.NameEnd))
				continue
			}

			// Build global declaration line with fresh @ID if needed.
			declLine := rebuildGlobalVarDecl(vd, newName, &maxGlobalID)
			promotedLines = append(promotedLines, "      "+declLine+obj.LineEnding)
			toRemove = append(toRemove, vd)
			existingGlobals[strings.ToLower(newName)] = &cal.VarDecl{Name: newName, IsTextConst: true, TypeText: vd.TypeText}
			if renamed {
				renames[lower] = newName
			}

			if renamed {
				diags = append(diags, newDiag(config.RuleLocalTextConst, SeverityInfo, lineNum, true,
					i18n.MsgCAL004MovedRenamed, vd.Name, newName).
					withSpan(fileBaseOffset+vd.NameStart, fileBaseOffset+vd.NameEnd))
			} else {
				diags = append(diags, newDiag(config.RuleLocalTextConst, SeverityInfo, lineNum, true,
					i18n.MsgCAL004Moved, vd.Name).
					withSpan(fileBaseOffset+vd.NameStart, fileBaseOffset+vd.NameEnd))
			}
		}

		if len(toRemove) == 0 {
			return nil
		}
		edits := buildVarRemovalEdits(raw, vs, toRemove, isTrigger, baseIndent)
		if len(renames) > 0 && bodyStart >= 0 && bodyEnd > bodyStart {
			newBody := applyIdentifierRenames(raw[bodyStart:bodyEnd], renames, scope)
			edits = append(edits, textEdit{start: bodyStart, end: bodyEnd, newText: newBody})
		}
		return edits
	}

	// Embedded triggers.
	for _, tr := range obj.Triggers {
		us := fscope.TriggerScope(tr)
		if us.Mode == diffscope.ModeSkip {
			continue
		}
		td := obj.ParseTrigger(tr)
		edits := promoteFromVarSection(tr.Raw, td.LocalVars, us, true, tr.BaseIndent, tr.StartOffset, td.BodyStart, td.BodyEnd, buildLocalScope(nil, nil, td.LocalVars, osym))
		if len(edits) > 0 {
			spanEdits = append(spanEdits, textEditsToSpanEdits(tr.Raw, tr.StartOffset, edits)...)
		}
	}

	// CODE procedures.
	for _, proc := range cs.Procedures {
		us := fscope.ProcScope(proc)
		if us.Mode == diffscope.ModeSkip {
			continue
		}
		edits := promoteFromVarSection(obj.Code.Raw, proc.LocalVars, us, false, 4, obj.Code.StartOffset, proc.BodyStart, proc.BodyEnd, buildLocalScope(proc.Params, proc.ReturnVar, proc.LocalVars, osym))
		codeEdits = append(codeEdits, edits...)
	}

	// Insert promoted TextConst lines into global VAR section (or create global VAR at top of CODE).
	if len(promotedLines) > 0 {
		joined := strings.Join(promotedLines, "")
		if cs.GlobalVars != nil {
			codeEdits = append(codeEdits, textEdit{
				start:   cs.GlobalVars.EndOffset,
				end:     cs.GlobalVars.EndOffset,
				newText: joined,
			})
		} else {
			newGlobalBlock := "    VAR" + obj.LineEnding + joined + obj.LineEnding
			codeEdits = append(codeEdits, textEdit{
				start:   0,
				end:     0,
				newText: newGlobalBlock,
			})
		}
	}

	if len(codeEdits) > 0 {
		spanEdits = append(spanEdits, textEditsToSpanEdits(obj.Code.Raw, obj.Code.StartOffset, codeEdits)...)
	}

	return sortAndFilterSpanEdits(spanEdits), diags
}

// stripLocalVarSuffix removes a trailing local-variable suffix (e.g. "L") from an
// identifier name when the preceding rune is a lowercase letter or digit
// (BirthDateErrL -> BirthDateErr, TextConst1L -> TextConst1; InvalidXML is kept).
func stripLocalVarSuffix(name, suffix string) (string, bool) {
	if suffix == "" || len(name) <= len(suffix) || !strings.HasSuffix(name, suffix) {
		return "", false
	}
	base := name[:len(name)-len(suffix)]
	prev, _ := utf8.DecodeLastRuneInString(base)
	if !unicode.IsLower(prev) && !unicode.IsDigit(prev) {
		return "", false
	}
	return base, true
}

func rebuildGlobalVarDecl(vd *cal.VarDecl, name string, nextID *int) string {
	idStr := ""
	if vd.ID != "" {
		idStr = fmt.Sprintf("@%d", *nextID)
		*nextID++
	}
	rawName := vd.RawName
	if name != vd.Name {
		rawName = cal.FormatIdent(name, false)
	}
	return fmt.Sprintf("%s%s : %s;", rawName, idStr, vd.TypeText)
}

func removeUnusedVars(raw string, vs *cal.VarSection, used map[string]bool, eligible func(string) bool, isTrigger bool, baseIndent int, eol string, obj *objectfile.ObjectFile, fileBaseOffset int, ruleCode string) ([]textEdit, []Diagnostic) {
	var toRemove []*cal.VarDecl
	var diags []Diagnostic

	for _, vd := range vs.Decls {
		if eligible != nil && !eligible(vd.Name) {
			continue
		}
		if !used[strings.ToLower(vd.Name)] {
			toRemove = append(toRemove, vd)
			diags = append(diags, newDiag(ruleCode, SeverityInfo,
				obj.LineOfOffset(fileBaseOffset+vd.NameStart), true,
				i18n.MsgCAL001UnusedVarRemoved, vd.Name).
				withSpan(fileBaseOffset+vd.NameStart, fileBaseOffset+vd.NameEnd))
		}
	}

	if len(toRemove) == 0 {
		return nil, diags
	}
	_ = eol
	return buildVarRemovalEdits(raw, vs, toRemove, isTrigger, baseIndent), diags
}

// buildVarRemovalEdits builds textEdits to remove toRemove declarations from vs,
// removing the VAR header too if no declarations remain.
func buildVarRemovalEdits(raw string, vs *cal.VarSection, toRemove []*cal.VarDecl, isTrigger bool, baseIndent int) []textEdit {
	if len(toRemove) == len(vs.Decls) {
		if isTrigger {
			// In an embedded trigger, raw starts with "VAR\r\n  ...\r\n      BEGIN".
			// Removing VAR means the trigger now starts immediately with "BEGIN" (without leading spaces before BEGIN!).
			beginPos := vs.EndOffset
			for beginPos < len(raw) && (raw[beginPos] == ' ' || raw[beginPos] == '\t' || raw[beginPos] == '\r' || raw[beginPos] == '\n') {
				beginPos++
			}
			return []textEdit{{
				start:   0,
				end:     beginPos,
				newText: "",
			}}
		}
		_ = baseIndent
		return []textEdit{{
			start:   vs.StartOffset,
			end:     vs.EndOffset,
			newText: "",
		}}
	}

	var edits []textEdit
	for _, vd := range toRemove {
		edits = append(edits, textEdit{
			start:   vd.StartOffset,
			end:     vd.EndOffset,
			newText: "",
		})
	}
	return edits
}

// runEmptyTriggersAndProcsRule implements task 6.2 and bugs #3 task 7.
//
// Triggers in FIELDS / PROPERTIES / ELEMENTS with no executable code and no
// comments (initially, or after CAL001 removed their unused variables) are
// removed entirely ("OnValidate=...;", "OnPostXMLport=...;"). Exceptions:
// OnLookup is never removed (an empty OnLookup changes NAV UI behavior - the
// "..." button appears) and OnRun is never removed in Codeunits (entry point).
// A trigger that contains ONLY comments is kept but produces a warning.
//
// Procedures in CODE (full-scope units only): a global PROCEDURE with no
// executable code (empty, comment-only, or emptied by CAL035/CAL034) is kept
// with a warning. A LOCAL PROCEDURE with no executable code that is not
// referenced anywhere in the object (any procedure/trigger text including
// qualified member access, ExternalRefs, EVENT names) is removed entirely -
// cascading until no more unreferenced empties remain; if still referenced it
// is kept with a warning. Event publishers/subscribers, [Test]/*Handler
// attributes, and EVENT declarations are excluded.
// Diagnostics are reported under CAL001 (unused-local-var cleanup family).
func runEmptyTriggersAndProcsRule(obj *objectfile.ObjectFile, _ *config.Config, fscope *diffscope.FileScope) ([]objectfile.SpanEdit, []Diagnostic, bool) {
	var spanEdits []objectfile.SpanEdit
	var diags []Diagnostic
	removedLocalProcs := false

	for _, tr := range obj.Triggers {
		switch strings.ToLower(tr.SectionName) {
		case "fields", "properties", "elements":
		default:
			continue
		}
		us := fscope.TriggerScope(tr)
		if us.Mode != diffscope.ModeFull {
			continue
		}
		if strings.EqualFold(tr.Name, "OnLookup") {
			continue
		}
		if strings.EqualFold(tr.Name, "OnRun") && strings.EqualFold(obj.ObjectType, "Codeunit") {
			continue
		}
		td := obj.ParseTrigger(tr)
		if td.BodyStart < 0 || td.BodyEnd <= td.BodyStart {
			continue
		}
		hasCode, hasComments := bodyCodeState(tr.Raw[td.BodyStart:td.BodyEnd])
		if hasCode {
			continue
		}
		if hasComments {
			diags = append(diags, newDiag(config.RuleUnusedLocalVar, SeverityWarning,
				obj.LineOfOffset(tr.StartOffset), false,
				i18n.MsgCAL001TriggerCommentOnly, tr.Name, tr.SectionName).
				withSpan(tr.StartOffset, tr.EndOffset))
			continue
		}
		if td.LocalVars != nil && len(td.LocalVars.Decls) > 0 {
			continue
		}
		start, end, repl, ok := triggerPropertySpan(obj.Raw, tr)
		if !ok {
			continue
		}
		spanEdits = append(spanEdits, objectfile.SpanEdit{Start: start, End: end, NewText: repl})
		diags = append(diags, newDiag(config.RuleUnusedLocalVar, SeverityInfo,
			obj.LineOfOffset(start), true,
			i18n.MsgCAL001TriggerRemoved, tr.Name, tr.SectionName).
			withSpan(start, end))
	}

	if obj.Code != nil {
		procEdits, procDiags, removed := runEmptyProcsRule(obj, fscope)
		spanEdits = append(spanEdits, procEdits...)
		diags = append(diags, procDiags...)
		removedLocalProcs = removed
	}

	return sortAndFilterSpanEdits(spanEdits), diags, removedLocalProcs
}

// bodyCodeState reports whether a BEGIN ... END[;] body contains executable
// code tokens and/or comments between its outer BEGIN and its matching END.
// The outer BEGIN/END themselves, the trailing ';', whitespace/newlines and
// statement-separator semicolons are not code (so "BEGIN ; END;" is empty),
// while any nested BEGIN/END pair or other token is code (so
// "BEGIN BEGIN END; END;" is NOT empty).
func bodyCodeState(body string) (hasCode bool, hasComments bool) {
	tokens := semantic.TokenizeCode(body)
	beginIdx := -1
	endIdx := -1
	depth := 0
	for i := range tokens {
		t := tokens[i]
		if t.IsTrivia() || t.Kind == cal.TokEOF {
			continue
		}
		if beginIdx == -1 {
			if t.IsWord("BEGIN") {
				beginIdx = i
				depth = 1
			}
			continue
		}
		if t.IsWord("BEGIN") || t.IsWord("CASE") {
			depth++
		} else if t.IsWord("END") {
			depth--
			if depth == 0 {
				endIdx = i
				break
			}
		}
	}
	if beginIdx == -1 {
		return false, false
	}
	inner := tokens[beginIdx+1:]
	if endIdx != -1 {
		inner = tokens[beginIdx+1 : endIdx]
	}
	for _, t := range inner {
		if t.Kind == cal.TokEOF {
			continue
		}
		if t.IsComment() {
			hasComments = true
			continue
		}
		if t.IsTrivia() {
			continue
		}
		if t.Kind == cal.TokSemi {
			continue
		}
		hasCode = true
		if hasComments {
			break
		}
	}
	return hasCode, hasComments
}

// collectAllIdentRefs returns lowercased identifier names appearing in the
// text, INCLUDING qualified member access ("Rec.DoThing()" -> "dothing"),
// unlike collectUnqualifiedRefs which skips dotted names.
func collectAllIdentRefs(text string) map[string]bool {
	refs := make(map[string]bool)
	for _, tok := range semantic.TokenizeCode(text) {
		if tok.Kind != cal.TokIdent && tok.Kind != cal.TokQuotedIdent {
			continue
		}
		if tok.Kind == cal.TokIdent && cal.IsStatementKeyword(tok.Text) {
			continue
		}
		refs[strings.ToLower(tok.IdentName())] = true
	}
	return refs
}

// runEmptyProcsRule warns on empty (global or still-referenced local)
// procedures and removes unreferenced empty LOCAL procedures, cascading until
// no more can go. Returns CODE span edits, diagnostics, and whether at least
// one LOCAL PROCEDURE was deleted.
func runEmptyProcsRule(obj *objectfile.ObjectFile, fscope *diffscope.FileScope) ([]objectfile.SpanEdit, []Diagnostic, bool) {
	if obj.Code == nil {
		return nil, nil, false
	}
	var diags []Diagnostic
	removed := false
	code := obj.Code.Raw
	initialCS := obj.CodeSection()

	// Pre-scan full-scope procedures once and cache their empty/code state.
	// If no empty LOCAL procedure exists, no removal is possible, so the
	// expensive object-wide identifier reference scan is skipped entirely.
	type procBodyState struct {
		checked     bool
		hasCode     bool
		hasComments bool
	}
	states := make([]procBodyState, len(initialCS.Procedures))
	hasLocalCandidate := false
	for i, proc := range initialCS.Procedures {
		if proc.Name == "" || proc.IsEvent || proc.IsEventPublisher() ||
			proc.IsEventSubscriber() || proc.HasHandlerOrTestAttribute() {
			continue
		}
		us := fscope.ProcScope(proc)
		if us.Mode != diffscope.ModeFull {
			continue
		}
		if proc.BodyStart < 0 || proc.BodyEnd <= proc.BodyStart {
			continue
		}
		hasCode, hasComments := bodyCodeState(code[proc.BodyStart:proc.BodyEnd])
		states[i] = procBodyState{checked: true, hasCode: hasCode, hasComments: hasComments}
		if !hasCode && proc.IsLocal {
			hasLocalCandidate = true
		}
	}

	// Deleted byte ranges tracked in the original CODE raw coordinates so the
	// rule can return granular deletion SpanEdits instead of replacing CODE.
	var origDels [][2]int

	if hasLocalCandidate {
		// Object-level reference space: non-C/AL sections and all embedded triggers.
		objRefs := make(map[string]bool)
		for k := range obj.ExternalRefs {
			objRefs[k] = true
		}
		for _, tr := range obj.Triggers {
			for k := range collectAllIdentRefs(tr.Raw) {
				objRefs[k] = true
			}
		}

		for {
			var cs *cal.CodeSection
			if !removed {
				cs = obj.CodeSection()
			} else {
				cs = cal.ParseCodeSection(code)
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

			type span = [2]int
			var dels []span
			for i, proc := range cs.Procedures {
				if proc.Name == "" || proc.IsEvent || proc.IsEventPublisher() ||
					proc.IsEventSubscriber() || proc.HasHandlerOrTestAttribute() {
					continue
				}
				us := fscope.ProcScope(proc)
				if us.Mode != diffscope.ModeFull {
					continue
				}
				if proc.BodyStart < 0 || proc.BodyEnd <= proc.BodyStart {
					continue
				}
				hasCode, hasComments := bodyCodeState(code[proc.BodyStart:proc.BodyEnd])
				if hasCode {
					continue
				}
				if !proc.IsLocal {
					// Global empty procedures are kept; warned once after the loop.
					continue
				}
				lower := strings.ToLower(proc.Name)
				referenced := objRefs[lower]
				for j := range procRefs {
					if j != i && procRefs[j][lower] {
						referenced = true
						break
					}
				}
				if referenced {
					// Kept; warned once after the loop.
					continue
				}
				line := obj.LineOfOffset(obj.Code.StartOffset) + strings.Count(code[:proc.StartOffset], "\n")
				procEnd := procRemovalEnd(code, proc.EndOffset)
				spanStart, spanEnd := currentCodeSpan(obj.Code.StartOffset, origDels, proc.StartOffset, proc.EndOffset)
				dels = append(dels, span{proc.StartOffset, procEnd})
				if hasComments {
					diags = append(diags, newDiag(config.RuleUnusedLocalVar, SeverityInfo, line, true,
						i18n.MsgCAL001LocalProcCommentOnlyRmvd, proc.Name).
						withSpan(spanStart, spanEnd))
				} else {
					diags = append(diags, newDiag(config.RuleUnusedLocalVar, SeverityInfo, line, true,
						i18n.MsgCAL001LocalProcRemoved, proc.Name).
						withSpan(spanStart, spanEnd))
				}
			}
			if len(dels) == 0 {
				break
			}
			var adds [][2]int
			for _, d := range dels {
				if d[1] <= d[0] {
					continue
				}
				adds = append(adds, [2]int{
					originalPosOfCurrentByte(d[0], origDels),
					originalPosOfCurrentByte(d[1]-1, origDels) + 1,
				})
			}
			origDels = mergeByteIntervals(origDels, adds)
			removed = true
			code = applySpanDeletions(code, dels)
		}
	}

	// Warn on remaining empty (still-referenced or global) procedures once,
	// based on the final text, so cascading deletions do not duplicate them.
	var cs *cal.CodeSection
	if !removed {
		cs = initialCS
	} else {
		cs = cal.ParseCodeSection(code)
	}
	useCachedStates := !removed && cs == initialCS && len(states) == len(cs.Procedures)
	for i, proc := range cs.Procedures {
		if proc.Name == "" || proc.IsEvent || proc.IsEventPublisher() ||
			proc.IsEventSubscriber() || proc.HasHandlerOrTestAttribute() {
			continue
		}
		us := fscope.ProcScope(proc)
		if us.Mode != diffscope.ModeFull {
			continue
		}
		if proc.BodyStart < 0 || proc.BodyEnd <= proc.BodyStart {
			continue
		}
		var hasCode, hasComments bool
		if useCachedStates && states[i].checked {
			hasCode, hasComments = states[i].hasCode, states[i].hasComments
		} else {
			hasCode, hasComments = bodyCodeState(code[proc.BodyStart:proc.BodyEnd])
		}
		if hasCode {
			continue
		}
		line := obj.LineOfOffset(obj.Code.StartOffset) + strings.Count(code[:proc.StartOffset], "\n")
		spanStart, spanEnd := currentCodeSpan(obj.Code.StartOffset, origDels, proc.StartOffset, proc.EndOffset)
		if !proc.IsLocal {
			if hasComments {
				diags = append(diags, newDiag(config.RuleUnusedLocalVar, SeverityWarning, line, false,
					i18n.MsgCAL001GlobalProcCommentOnly, proc.Name).
					withSpan(spanStart, spanEnd))
			} else {
				diags = append(diags, newDiag(config.RuleUnusedLocalVar, SeverityWarning, line, false,
					i18n.MsgCAL001GlobalProcEmpty, proc.Name).
					withSpan(spanStart, spanEnd))
			}
		} else {
			diags = append(diags, newDiag(config.RuleUnusedLocalVar, SeverityWarning, line, false,
				i18n.MsgCAL001LocalProcReferenced, proc.Name).
				withSpan(spanStart, spanEnd))
		}
	}

	if !removed {
		return nil, diags, false
	}
	edits := make([]objectfile.SpanEdit, 0, len(origDels))
	for _, d := range origDels {
		if d[1] <= d[0] {
			continue
		}
		edits = append(edits, objectfile.SpanEdit{
			Start:   obj.Code.StartOffset + d[0],
			End:     obj.Code.StartOffset + d[1],
			NewText: "",
		})
	}
	return edits, diags, true
}

// currentCodeSpan maps a byte range in `code` (already stripped of the
// sorted, non-overlapping deletions in dels) back to absolute offsets in
// ObjectFile.Raw for the CODE section starting at codeBase.
func currentCodeSpan(codeBase int, dels [][2]int, start, end int) (int, int) {
	if end <= start {
		p := originalPosOfCurrentByte(start, dels)
		return codeBase + p, codeBase + p
	}
	s := originalPosOfCurrentByte(start, dels)
	e := originalPosOfCurrentByte(end-1, dels) + 1
	return codeBase + s, codeBase + e
}

// originalPosOfCurrentByte maps a byte index in a string already stripped of
// sorted, non-overlapping intervals from dels back to its original index.
func originalPosOfCurrentByte(pos int, dels [][2]int) int {
	cur := 0
	orig := 0
	for _, d := range dels {
		gap := d[0] - orig
		if pos < cur+gap {
			return orig + (pos - cur)
		}
		cur += gap
		orig = d[1]
	}
	return orig + (pos - cur)
}

// mergeByteIntervals returns the sorted union of base and adds, merging
// overlapping or adjacent intervals.
func mergeByteIntervals(base, adds [][2]int) [][2]int {
	if len(adds) == 0 {
		return base
	}
	all := make([][2]int, 0, len(base)+len(adds))
	all = append(all, base...)
	all = append(all, adds...)
	sort.Slice(all, func(i, j int) bool {
		if all[i][0] != all[j][0] {
			return all[i][0] < all[j][0]
		}
		return all[i][1] < all[j][1]
	})
	out := make([][2]int, 0, len(all))
	for _, iv := range all {
		if iv[1] <= iv[0] {
			continue
		}
		if len(out) == 0 || iv[0] > out[len(out)-1][1] {
			out = append(out, iv)
			continue
		}
		if iv[1] > out[len(out)-1][1] {
			out[len(out)-1][1] = iv[1]
		}
	}
	return out
}

// procRemovalEnd extends a procedure's EndOffset (which already includes the
// newline after "END;") across one trailing blank-line separator so the CODE
// section stays tidy after deletion.
func procRemovalEnd(code string, end int) int {
	if end >= len(code) {
		return end
	}
	nl := strings.IndexByte(code[end:], '\n')
	lineEnd := len(code)
	if nl >= 0 {
		lineEnd = end + nl + 1
	}
	if lineEnd > end && strings.TrimSpace(code[end:lineEnd]) == "" {
		return lineEnd
	}
	return end
}

// applySpanDeletions removes non-overlapping [start, end) spans (sorted or not)
// from src.
func applySpanDeletions(src string, dels [][2]int) string {
	sorted := make([][2]int, len(dels))
	copy(sorted, dels)
	for i := 1; i < len(sorted); i++ {
		for j := i; j > 0 && sorted[j][0] < sorted[j-1][0]; j-- {
			sorted[j], sorted[j-1] = sorted[j-1], sorted[j]
		}
	}
	var b strings.Builder
	cursor := 0
	for _, d := range sorted {
		if d[0] < cursor {
			continue
		}
		b.WriteString(src[cursor:d[0]])
		cursor = d[1]
	}
	b.WriteString(src[cursor:])
	return b.String()
}

// triggerPropertySpan returns the byte range and replacement text for removing a
// whole trigger property ("Name=...END;"), avoiding a dangling ';' before '}'
// when the removed trigger is the last/only property of a FIELDS or ELEMENTS entry.
func triggerPropertySpan(raw string, tr objectfile.TriggerBlock) (int, int, string, bool) {
	needle := tr.Name + "="
	// The property name sits directly before VAR/BEGIN; search a small window.
	winStart := tr.StartOffset - len(needle) - 8
	if winStart < 0 {
		winStart = 0
	}
	nameIdx := -1
	idx := strings.LastIndex(strings.ToLower(raw[winStart:tr.StartOffset]), strings.ToLower(needle))
	if idx != -1 {
		p := winStart + idx
		if strings.TrimSpace(raw[p+len(needle):tr.StartOffset]) == "" {
			nameIdx = p
		}
	}
	if nameIdx == -1 {
		return 0, 0, "", false
	}

	// Extend end past the trailing ';' (EndOffset already includes it when present).
	end := tr.EndOffset
	cursor := end
	for cursor < len(raw) && (raw[cursor] == ' ' || raw[cursor] == '\t' || raw[cursor] == '\r' || raw[cursor] == '\n') {
		cursor++
	}
	nextIsCloseBrace := cursor < len(raw) && raw[cursor] == '}'
	inEntryBlock := strings.EqualFold(tr.SectionName, "FIELDS") || strings.EqualFold(tr.SectionName, "ELEMENTS")

	lineStart := lineStartPos(raw, nameIdx)
	inline := strings.TrimSpace(raw[lineStart:nameIdx]) != ""

	if inline {
		// Property sits mid-line (e.g. Table FIELDS: "...;Code20 ;OnValidate=...END;").
		if nextIsCloseBrace {
			// Last/only property before '}': also drop the preceding ';' so no dangling ';' remains.
			semiPos := nameIdx - 1
			for semiPos >= lineStart && (raw[semiPos] == ' ' || raw[semiPos] == '\t') {
				semiPos--
			}
			if semiPos >= lineStart && raw[semiPos] == ';' {
				repl := ""
				if semiPos > lineStart && raw[semiPos-1] != ' ' && raw[semiPos-1] != '\t' {
					repl = " "
				}
				return semiPos, cursor, repl, true
			}
			// Fallback if no ';' preceded the property: keep '}' on its own line.
			if nl := strings.LastIndexByte(raw[end:cursor], '\n'); nl >= 0 {
				cursor = end + nl + 1
			} else {
				cursor = end
			}
			return nameIdx, cursor, "", true
		}
		// Another property follows: keep the ';' before nameIdx and glue the next property onto it.
		return nameIdx, cursor, "", true
	}

	// Whole-line trigger inside a FIELDS / ELEMENTS entry as the last property before '}':
	// remove the trailing ';' on the previous property line as well.
	if inEntryBlock && nextIsCloseBrace {
		prev := lineStart - 1
		for prev >= 0 && (raw[prev] == ' ' || raw[prev] == '\t' || raw[prev] == '\r' || raw[prev] == '\n') {
			prev--
		}
		if prev >= 0 && raw[prev] == ';' {
			repl := ""
			if prev > 0 && raw[prev-1] != ' ' && raw[prev-1] != '\t' {
				repl = " "
			}
			return prev, cursor, repl, true
		}
	}

	// Whole-line property (PROPERTIES section, or FIELDS/ELEMENTS with another property after):
	// remove the full lines.
	start := lineStart
	if end < len(raw) && raw[end] == '\n' {
		end++
	} else if end+1 < len(raw) && raw[end] == '\r' && raw[end+1] == '\n' {
		end += 2
	}
	// Also swallow one trailing blank line that NAV exports put after triggers.
	if rem := raw[end:]; rem != "" {
		if nl := strings.IndexByte(rem, '\n'); nl >= 0 && strings.TrimSpace(rem[:nl+1]) == "" {
			end += nl + 1
		}
	}
	return start, end, "", true
}
