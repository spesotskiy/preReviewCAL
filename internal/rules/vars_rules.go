package rules

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/objectfile"
)

// runUnusedLocalVarRule implements CAL001: remove unused local variables (and empty local VAR sections).
func runUnusedLocalVarRule(obj *objectfile.ObjectFile, _ *config.Config, fscope *diffscope.FileScope) ([]objectfile.SpanEdit, []Diagnostic) {
	var spanEdits []objectfile.SpanEdit
	var diags []Diagnostic

	// Embedded triggers.
	for _, tr := range obj.Triggers {
		us := fscope.TriggerScope(tr)
		if us.Mode == diffscope.ModeSkip {
			continue
		}
		td := cal.ParseTrigger(tr.Raw)
		if td.LocalVars == nil || len(td.LocalVars.Decls) == 0 || td.BodyStart < 0 {
			continue
		}
		refs := collectUnqualifiedRefs(tr.Raw[td.BodyStart:td.BodyEnd])
		edits, localDiags := removeUnusedVars(tr.Raw, td.LocalVars, refs, nil, true, tr.BaseIndent, obj.LineEnding, obj, tr.StartOffset, config.RuleUnusedLocalVar)
		diags = append(diags, localDiags...)
		if len(edits) > 0 {
			newRaw := applyTextEdits(tr.Raw, edits)
			spanEdits = append(spanEdits, objectfile.SpanEdit{
				Start:   tr.StartOffset,
				End:     tr.EndOffset,
				NewText: newRaw,
			})
		}
	}

	// CODE section procedures.
	if obj.Code != nil {
		cs := cal.ParseCodeSection(obj.Code.Raw)
		var codeEdits []textEdit
		for _, proc := range cs.Procedures {
			us := fscope.ProcScope(proc)
			if us.Mode == diffscope.ModeSkip {
				continue
			}
			if proc.LocalVars == nil || len(proc.LocalVars.Decls) == 0 || proc.BodyStart < 0 {
				continue
			}
			refs := collectUnqualifiedRefs(obj.Code.Raw[proc.BodyStart:proc.BodyEnd])
			edits, localDiags := removeUnusedVars(obj.Code.Raw, proc.LocalVars, refs, nil, false, 4, obj.LineEnding, obj, obj.Code.StartOffset, config.RuleUnusedLocalVar)
			diags = append(diags, localDiags...)
			codeEdits = append(codeEdits, edits...)
		}
		if len(codeEdits) > 0 {
			spanEdits = append(spanEdits, objectfile.SpanEdit{
				Start:   obj.Code.StartOffset,
				End:     obj.Code.EndOffset,
				NewText: applyTextEdits(obj.Code.Raw, codeEdits),
			})
		}
	}

	return spanEdits, diags
}

// runUnusedGlobalVarRule implements CAL002: remove unused global variables.
func runUnusedGlobalVarRule(obj *objectfile.ObjectFile, _ *config.Config) ([]objectfile.SpanEdit, []Diagnostic) {
	if obj.Code == nil {
		return nil, nil
	}
	cs := cal.ParseCodeSection(obj.Code.Raw)
	if cs.GlobalVars == nil || len(cs.GlobalVars.Decls) == 0 {
		return nil, nil
	}

	// Gather references from ALL embedded triggers, ALL procedures, and non-C/AL ExternalRefs.
	used := make(map[string]bool)
	for k := range obj.ExternalRefs {
		used[k] = true
	}
	for _, tr := range obj.Triggers {
		td := cal.ParseTrigger(tr.Raw)
		if td.BodyStart >= 0 && td.BodyEnd > td.BodyStart {
			for k := range collectUnqualifiedRefs(tr.Raw[td.BodyStart:td.BodyEnd]) {
				used[k] = true
			}
		}
	}
	for _, proc := range cs.Procedures {
		if proc.IsEvent {
			// EVENT MyDotNet@1000::OnSomething -> mark MyDotNet as used!
			for k := range collectUnqualifiedRefs(proc.RawName) {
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
			for k := range collectUnqualifiedRefs(obj.Code.Raw[proc.BodyStart:proc.BodyEnd]) {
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

	newCode := applyTextEdits(obj.Code.Raw, edits)
	// Clean up leading blank line if global VAR was completely deleted.
	if len(edits) == 1 && edits[0].start == cs.GlobalVars.StartOffset {
		newCode = strings.TrimLeft(newCode, "\r\n")
	}

	return []objectfile.SpanEdit{{
		Start:   obj.Code.StartOffset,
		End:     obj.Code.EndOffset,
		NewText: newCode,
	}}, diags
}

// runUnusedParamRule implements CAL003: report warnings for unused procedure parameters (never auto-deletes).
func runUnusedParamRule(obj *objectfile.ObjectFile, _ *config.Config, fscope *diffscope.FileScope) ([]objectfile.SpanEdit, []Diagnostic) {
	if obj.Code == nil {
		return nil, nil
	}
	cs := cal.ParseCodeSection(obj.Code.Raw)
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
				diags = append(diags, Diagnostic{
					Rule:     config.RuleUnusedParam,
					Severity: SeverityWarning,
					Line:     obj.LineOfOffset(obj.Code.StartOffset + param.NameStart),
					Message:  fmt.Sprintf("unused parameter '%s' in procedure '%s'", param.Name, proc.Name),
					Fixed:    false,
				})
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
	cs := cal.ParseCodeSection(obj.Code.Raw)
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

	promoteFromVarSection := func(raw string, vs *cal.VarSection, us *diffscope.UnitScope, isTrigger bool, baseIndent int, fileBaseOffset int, bodyStart, bodyEnd int, localNames map[string]bool) []textEdit {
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
						diags = append(diags, Diagnostic{
							Rule:     config.RuleLocalTextConst,
							Severity: SeverityInfo,
							Line:     lineNum,
							Message:  fmt.Sprintf("removed local TextConst '%s'; references point to global '%s'", vd.Name, g.Name),
							Fixed:    true,
						})
						continue
					}
					diags = append(diags, Diagnostic{
						Rule:     config.RuleLocalTextConst,
						Severity: SeverityWarning,
						Line:     lineNum,
						Message:  fmt.Sprintf("local TextConst '%s' conflicts with global '%s' after stripping suffix '%s'; not moved automatically", vd.Name, g.Name, localSuffix),
						Fixed:    false,
					})
					continue
				}
				_, procConflict := osym.procs[newLower]
				_, fieldConflict := osym.ownFields[newLower]
				_, diConflict := osym.dataItems[newLower]
				if procConflict || fieldConflict || diConflict || obj.ExternalRefs[newLower] || localNames[newLower] {
					diags = append(diags, Diagnostic{
						Rule:     config.RuleLocalTextConst,
						Severity: SeverityWarning,
						Line:     lineNum,
						Message:  fmt.Sprintf("local TextConst '%s' name '%s' (suffix '%s' stripped) conflicts with an existing symbol; not moved automatically", vd.Name, stripped, localSuffix),
						Fixed:    false,
					})
					continue
				}
				newName = stripped
				renamed = true
			}

			if g := existingGlobals[lower]; g != nil && !renamed {
				if g.IsTextConst && g.TypeText == vd.TypeText {
					toRemove = append(toRemove, vd)
					diags = append(diags, Diagnostic{
						Rule:     config.RuleLocalTextConst,
						Severity: SeverityInfo,
						Line:     lineNum,
						Message:  fmt.Sprintf("removed local TextConst '%s'; references point to global '%s'", vd.Name, g.Name),
						Fixed:    true,
					})
					continue
				}
				diags = append(diags, Diagnostic{
					Rule:     config.RuleLocalTextConst,
					Severity: SeverityWarning,
					Line:     lineNum,
					Message:  fmt.Sprintf("local TextConst '%s' conflicts with existing global variable; not moved automatically", vd.Name),
					Fixed:    false,
				})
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

			msg := fmt.Sprintf("moved local TextConst '%s' to global VAR", vd.Name)
			if renamed {
				msg = fmt.Sprintf("moved local TextConst '%s' to global VAR as '%s'", vd.Name, newName)
			}
			diags = append(diags, Diagnostic{
				Rule:     config.RuleLocalTextConst,
				Severity: SeverityInfo,
				Line:     lineNum,
				Message:  msg,
				Fixed:    true,
			})
		}

		if len(toRemove) == 0 {
			return nil
		}
		edits := buildVarRemovalEdits(raw, vs, toRemove, isTrigger, baseIndent)
		if len(renames) > 0 && bodyStart >= 0 && bodyEnd > bodyStart {
			newBody := applyIdentifierRenames(raw[bodyStart:bodyEnd], renames)
			edits = append(edits, textEdit{start: bodyStart, end: bodyEnd, newText: newBody})
		}
		return edits
	}

	unitLocalNames := func(params []*cal.VarDecl, retVar *cal.VarDecl, localVars *cal.VarSection) map[string]bool {
		names := make(map[string]bool)
		for _, p := range params {
			names[strings.ToLower(p.Name)] = true
		}
		if retVar != nil {
			names[strings.ToLower(retVar.Name)] = true
		}
		if localVars != nil {
			for _, lv := range localVars.Decls {
				names[strings.ToLower(lv.Name)] = true
			}
		}
		return names
	}

	// Embedded triggers.
	for _, tr := range obj.Triggers {
		us := fscope.TriggerScope(tr)
		if us.Mode == diffscope.ModeSkip {
			continue
		}
		td := cal.ParseTrigger(tr.Raw)
		edits := promoteFromVarSection(tr.Raw, td.LocalVars, us, true, tr.BaseIndent, tr.StartOffset, td.BodyStart, td.BodyEnd, unitLocalNames(nil, nil, td.LocalVars))
		if len(edits) > 0 {
			spanEdits = append(spanEdits, objectfile.SpanEdit{
				Start:   tr.StartOffset,
				End:     tr.EndOffset,
				NewText: applyTextEdits(tr.Raw, edits),
			})
		}
	}

	// CODE procedures.
	for _, proc := range cs.Procedures {
		us := fscope.ProcScope(proc)
		if us.Mode == diffscope.ModeSkip {
			continue
		}
		edits := promoteFromVarSection(obj.Code.Raw, proc.LocalVars, us, false, 4, obj.Code.StartOffset, proc.BodyStart, proc.BodyEnd, unitLocalNames(proc.Params, proc.ReturnVar, proc.LocalVars))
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
		spanEdits = append(spanEdits, objectfile.SpanEdit{
			Start:   obj.Code.StartOffset,
			End:     obj.Code.EndOffset,
			NewText: applyTextEdits(obj.Code.Raw, codeEdits),
		})
	}

	return spanEdits, diags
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
			diags = append(diags, Diagnostic{
				Rule:     ruleCode,
				Severity: SeverityInfo,
				Line:     obj.LineOfOffset(fileBaseOffset + vd.NameStart),
				Message:  fmt.Sprintf("removed unused variable '%s'", vd.Name),
				Fixed:    true,
			})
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

// runEmptyTriggerRule implements task 6.2: a trigger in FIELDS / PROPERTIES / ELEMENTS
// with no executable code and no comments (initially, or after CAL001 removed its
// unused variables) is removed entirely ("OnValidate=...;", "OnPostXMLport=...;").
// Exceptions: OnLookup is never removed (an empty OnLookup changes NAV UI behavior -
// the "..." button appears) and OnRun is never removed in Codeunits (entry point).
// Diagnostics are reported under CAL001 (unused-local-var cleanup family).
func runEmptyTriggerRule(obj *objectfile.ObjectFile, _ *config.Config, fscope *diffscope.FileScope) ([]objectfile.SpanEdit, []Diagnostic) {
	var spanEdits []objectfile.SpanEdit
	var diags []Diagnostic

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
		if !triggerIsEmpty(obj.Raw, tr) {
			continue
		}
		start, end, repl, ok := triggerPropertySpan(obj.Raw, tr)
		if !ok {
			continue
		}
		spanEdits = append(spanEdits, objectfile.SpanEdit{Start: start, End: end, NewText: repl})
		diags = append(diags, Diagnostic{
			Rule:     config.RuleUnusedLocalVar,
			Severity: SeverityInfo,
			Line:     obj.LineOfOffset(start),
			Message:  fmt.Sprintf("removed empty trigger '%s' from %s section", tr.Name, tr.SectionName),
			Fixed:    true,
		})
	}
	return spanEdits, diags
}

// triggerIsEmpty reports whether the trigger has no VAR declarations, no comments
// and no executable code between BEGIN and END.
func triggerIsEmpty(raw string, tr objectfile.TriggerBlock) bool {
	td := cal.ParseTrigger(raw[tr.StartOffset:tr.EndOffset])
	if td.BodyStart < 0 || td.BodyEnd <= td.BodyStart {
		return false
	}
	if td.LocalVars != nil && len(td.LocalVars.Decls) > 0 {
		return false
	}
	// The parsed body spans BEGIN..END[;]; emptiness means nothing in between.
	for _, t := range cal.Lex(raw[tr.StartOffset+td.BodyStart : tr.StartOffset+td.BodyEnd]) {
		if t.IsComment() {
			return false
		}
		if t.IsTrivia() || t.Kind == cal.TokEOF {
			continue
		}
		if t.IsWord("BEGIN") || t.IsWord("END") || t.Kind == cal.TokSemi {
			continue
		}
		return false
	}
	return true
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
