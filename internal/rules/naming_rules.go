package rules

import (
	"strings"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/objectfile"
	"prereviewcal/internal/semantic"
)

const navMaxIdentLen = 30

// conflictsGlobalBuiltin reports whether a declared identifier equals a NAV
// system function name (GlobalBuiltins), e.g. variable "Time" vs TIME() (task 1.5).
func conflictsGlobalBuiltin(name string) bool {
	if name == "" || cal.IsStatementKeyword(name) {
		return false
	}
	return cal.IsGlobalBuiltin(name)
}

// runSuffixRules implements CAL010 (local variable suffix 'L') and CAL011 (parameter suffix 'P'),
// plus task 1.5 renames for names colliding with system functions
// (local/Return Value -> +L, parameter -> +P, global -> +G, always with a warning).
func runSuffixRules(obj *objectfile.ObjectFile, cfg *config.Config, fscope *diffscope.FileScope) ([]objectfile.SpanEdit, []Diagnostic) {
	return runSuffixRulesWithCache(obj, cfg, fscope, nil)
}

func runSuffixRulesWithCache(obj *objectfile.ObjectFile, cfg *config.Config, fscope *diffscope.FileScope, cache *unitBodyCache) ([]objectfile.SpanEdit, []Diagnostic) {
	var cs *cal.CodeSection
	if obj.Code != nil {
		cs = obj.CodeSection()
	}
	osym := cache.symbolsFor(obj, cs)

	localSuffix := cfg.LocalVarSuffix()
	paramSuffix := cfg.ParamSuffix()
	enableLocal := cfg.IsRuleEnabled(config.RuleLocalVarSuffix)
	enableParam := cfg.IsRuleEnabled(config.RuleParamSuffix)

	var spanEdits []objectfile.SpanEdit
	var diags []Diagnostic

	// Task 1.5: globals colliding with system function names get the 'G' suffix.
	// Only safe in full-file mode (every unit gets its references updated) and when
	// no unit shadows the old or the new name.
	globalRenames := make(map[string]string) // lower(old global name) -> new name
	var globalDeclEdits []textEdit
	if enableLocal && cs != nil && cs.GlobalVars != nil && (fscope == nil || !fscope.Enabled) {
		shadowed := make(map[string]bool)
		for _, proc := range cs.Procedures {
			for _, p := range proc.Params {
				shadowed[strings.ToLower(p.Name)] = true
			}
			if proc.ReturnVar != nil {
				shadowed[strings.ToLower(proc.ReturnVar.Name)] = true
			}
			if proc.LocalVars != nil {
				for _, lv := range proc.LocalVars.Decls {
					shadowed[strings.ToLower(lv.Name)] = true
				}
			}
		}
		for _, tr := range obj.Triggers {
			td := obj.ParseTrigger(tr)
			if td.LocalVars != nil {
				for _, lv := range td.LocalVars.Decls {
					shadowed[strings.ToLower(lv.Name)] = true
				}
			}
		}
		for _, gv := range cs.GlobalVars.Decls {
			if !conflictsGlobalBuiltin(gv.Name) {
				continue
			}
			newName := gv.Name + "G"
			lowerOld := strings.ToLower(gv.Name)
			lowerNew := strings.ToLower(newName)
			lineNum := obj.LineOfOffset(obj.Code.StartOffset + gv.NameStart)
			msgSkip := func(key string, args ...any) {
				diags = append(diags, newDiag(config.RuleLocalVarSuffix, SeverityWarning, lineNum, false, key, args...).
					withSpan(obj.Code.StartOffset+gv.NameStart, obj.Code.StartOffset+gv.NameEnd))
			}
			if _, isProc := osym.procs[lowerOld]; isProc || shadowed[lowerOld] {
				msgSkip(i18n.MsgCAL012GlobalBuiltinShadowed, gv.Name, strings.ToUpper(gv.Name))
				continue
			}
			if obj.ExternalRefs[lowerOld] {
				msgSkip(i18n.MsgCAL012GlobalBuiltinNonCode, gv.Name, strings.ToUpper(gv.Name))
				continue
			}
			if len([]rune(newName)) > navMaxIdentLen {
				msgSkip(i18n.MsgCAL012GlobalBuiltinTooLong, gv.Name, strings.ToUpper(gv.Name), newName)
				continue
			}
			_, isNewOwnField := osym.ownFields[lowerNew]
			_, isNewDataItem := osym.dataItems[lowerNew]
			collides := shadowed[lowerNew] || isNewOwnField || isNewDataItem
			if _, isProc := osym.procs[lowerNew]; isProc {
				collides = true
			}
			for _, other := range cs.GlobalVars.Decls {
				if other != gv && strings.EqualFold(other.Name, newName) {
					collides = true
				}
			}
			if collides {
				msgSkip(i18n.MsgCAL012GlobalBuiltinCollision, gv.Name, strings.ToUpper(gv.Name), newName)
				continue
			}
			globalRenames[lowerOld] = newName
			globalDeclEdits = append(globalDeclEdits, textEdit{
				start:   gv.NameStart,
				end:     gv.NameEnd,
				newText: cal.FormatIdent(newName, gv.IsQuoted),
			})
			diags = append(diags, newDiag(config.RuleLocalVarSuffix, SeverityWarning, lineNum, true,
				i18n.MsgCAL012GlobalBuiltinRenamed, gv.Name, newName, strings.ToUpper(gv.Name)).
				withSpan(obj.Code.StartOffset+gv.NameStart, obj.Code.StartOffset+gv.NameEnd))
		}
	}

	// 1. Embedded triggers (only local vars, CAL010).
	if enableLocal {
		for ti, tr := range obj.Triggers {
			us := fscope.TriggerScope(tr)
			if us.Mode == diffscope.ModeSkip {
				continue
			}
			td := obj.ParseTrigger(tr)
			if td.LocalVars == nil || td.BodyStart < 0 {
				continue
			}
			renames := make(map[string]string) // lower old -> new canonical name
			var edits []textEdit
			occupied := buildOccupiedNames(nil, nil, td.LocalVars, osym)

			for _, lv := range td.LocalVars.Decls {
				if lv.IsTextConst {
					continue
				}
				if !us.IsNewLocalVar(lv.Name) {
					continue
				}
				if strings.HasSuffix(lv.Name, localSuffix) {
					continue
				}
				newName := lv.Name + localSuffix
				lineNum := obj.LineOfOffset(tr.StartOffset + lv.NameStart)
				spanStart, spanEnd := tr.StartOffset+lv.NameStart, tr.StartOffset+lv.NameEnd
				if len([]rune(newName)) > navMaxIdentLen {
					diags = append(diags, newDiag(config.RuleLocalVarSuffix, SeverityWarning, lineNum, false,
						i18n.MsgCAL010TooLong, lv.Name, localSuffix, newName).withSpan(spanStart, spanEnd))
					continue
				}
				if occupied.has(strings.ToLower(newName)) {
					diags = append(diags, newDiag(config.RuleLocalVarSuffix, SeverityWarning, lineNum, false,
						i18n.MsgCAL010Collision, lv.Name, newName).withSpan(spanStart, spanEnd))
					continue
				}
				occupied.add(strings.ToLower(newName))
				renames[strings.ToLower(lv.Name)] = newName
				edits = append(edits, textEdit{
					start:   lv.NameStart,
					end:     lv.NameEnd,
					newText: cal.FormatIdent(newName, lv.IsQuoted),
				})
				if conflictsGlobalBuiltin(lv.Name) {
					diags = append(diags, newDiag(config.RuleLocalVarSuffix, SeverityWarning, lineNum, true,
						i18n.MsgCAL010BuiltinRename, lv.Name, newName, strings.ToUpper(lv.Name)).withSpan(spanStart, spanEnd))
				} else {
					diags = append(diags, newDiag(config.RuleLocalVarSuffix, SeverityInfo, lineNum, true,
						i18n.MsgCAL010Renamed, lv.Name, newName).withProblem(
						i18n.MsgCAL010MissingSuffix, lv.Name, localSuffix, newName).withSpan(spanStart, spanEnd))
				}
			}

			for k, v := range globalRenames {
				if _, ok := renames[k]; !ok {
					renames[k] = v
				}
			}

			if len(renames) > 0 {
				bodyStart, bodyEnd := triggerBodySpan(tr, td)
				if bodyStart >= 0 && bodyEnd > bodyStart {
					body := tr.Raw[bodyStart:bodyEnd]
					tokens := cache.tokensForUnit(obj, unitTrigger, ti, body)
					scope := cache.scopeForUnit(obj, unitTrigger, ti, nil, nil, td.LocalVars, osym)
					for _, be := range identifierRenameEditsTokens(tokens, renames, scope) {
						edits = append(edits, textEdit{
							start:   bodyStart + be.start,
							end:     bodyStart + be.end,
							newText: be.newText,
						})
					}
				}
				spanEdits = append(spanEdits, textEditsToSpanEdits(tr.Raw, tr.StartOffset, edits)...)
			}
		}
	}

	// 2. CODE section procedures (CAL010 & CAL011).
	if obj.Code != nil && cs != nil {
		var codeEdits []textEdit
		for pi, proc := range cs.Procedures {
			us := fscope.ProcScope(proc)
			if us.Mode == diffscope.ModeSkip {
				continue
			}
			if proc.IsEvent {
				continue
			}
			renames := make(map[string]string)
			occupied := buildOccupiedNames(proc.Params, proc.ReturnVar, proc.LocalVars, osym)

			// CAL011: Parameters (skipped for ModePartial large old functions).
			if enableParam && us.Mode == diffscope.ModeFull && len(proc.Params) > 0 {
				isEventSub := proc.IsEventSubscriber()
				// NAV 2017 [Integration]/[Business] publishers are fully excluded from CAL011 (task 1.4).
				isEventPub := proc.IsEventPublisher()
				isSysTrig := cal.IsSystemTriggerName(proc.Name)

				if isEventSub {
					// User rule 4: warn on EventSubscriber, NEVER auto-fix!
					for _, param := range proc.Params {
						if !strings.HasSuffix(param.Name, paramSuffix) {
							diags = append(diags, newDiag(config.RuleParamSuffix, SeverityWarning,
								obj.LineOfOffset(obj.Code.StartOffset+param.NameStart), false,
								i18n.MsgCAL011EventSubSuffix, proc.Name, param.Name, paramSuffix).
								withSpan(obj.Code.StartOffset+param.NameStart, obj.Code.StartOffset+param.NameEnd))
						}
					}
				} else if !isEventPub && !isSysTrig {
					for _, param := range proc.Params {
						if strings.HasSuffix(param.Name, paramSuffix) {
							continue
						}
						newName := param.Name + paramSuffix
						lineNum := obj.LineOfOffset(obj.Code.StartOffset + param.NameStart)
						spanStart, spanEnd := obj.Code.StartOffset+param.NameStart, obj.Code.StartOffset+param.NameEnd
						if len([]rune(newName)) > navMaxIdentLen {
							diags = append(diags, newDiag(config.RuleParamSuffix, SeverityWarning, lineNum, false,
								i18n.MsgCAL011TooLong, param.Name, paramSuffix, newName).withSpan(spanStart, spanEnd))
							continue
						}
						if occupied.has(strings.ToLower(newName)) {
							diags = append(diags, newDiag(config.RuleParamSuffix, SeverityWarning, lineNum, false,
								i18n.MsgCAL011Collision, param.Name, newName).withSpan(spanStart, spanEnd))
							continue
						}
						occupied.add(strings.ToLower(newName))
						renames[strings.ToLower(param.Name)] = newName
						codeEdits = append(codeEdits, textEdit{
							start:   param.NameStart,
							end:     param.NameEnd,
							newText: cal.FormatIdent(newName, param.IsQuoted),
						})
						if conflictsGlobalBuiltin(param.Name) {
							diags = append(diags, newDiag(config.RuleParamSuffix, SeverityWarning, lineNum, true,
								i18n.MsgCAL011BuiltinRename, param.Name, newName, strings.ToUpper(param.Name)).withSpan(spanStart, spanEnd))
						} else {
							diags = append(diags, newDiag(config.RuleParamSuffix, SeverityInfo, lineNum, true,
								i18n.MsgCAL011Renamed, param.Name, newName).withProblem(
								i18n.MsgCAL011MissingSuffix, param.Name, paramSuffix, newName).withSpan(spanStart, spanEnd))
						}
					}
				}
			}

			// CAL010: Local variables (ReturnVar is intentionally excluded per user rule 1!).
			if enableLocal && proc.LocalVars != nil {
				for _, lv := range proc.LocalVars.Decls {
					if lv.IsTextConst {
						continue
					}
					if !us.IsNewLocalVar(lv.Name) {
						continue
					}
					if strings.HasSuffix(lv.Name, localSuffix) {
						continue
					}
					newName := lv.Name + localSuffix
					lineNum := obj.LineOfOffset(obj.Code.StartOffset + lv.NameStart)
					spanStart, spanEnd := obj.Code.StartOffset+lv.NameStart, obj.Code.StartOffset+lv.NameEnd
					if len([]rune(newName)) > navMaxIdentLen {
						diags = append(diags, newDiag(config.RuleLocalVarSuffix, SeverityWarning, lineNum, false,
							i18n.MsgCAL010TooLong, lv.Name, localSuffix, newName).withSpan(spanStart, spanEnd))
						continue
					}
					if occupied.has(strings.ToLower(newName)) {
						diags = append(diags, newDiag(config.RuleLocalVarSuffix, SeverityWarning, lineNum, false,
							i18n.MsgCAL010Collision, lv.Name, newName).withSpan(spanStart, spanEnd))
						continue
					}
					occupied.add(strings.ToLower(newName))
					renames[strings.ToLower(lv.Name)] = newName
					codeEdits = append(codeEdits, textEdit{
						start:   lv.NameStart,
						end:     lv.NameEnd,
						newText: cal.FormatIdent(newName, lv.IsQuoted),
					})
					if conflictsGlobalBuiltin(lv.Name) {
						diags = append(diags, newDiag(config.RuleLocalVarSuffix, SeverityWarning, lineNum, true,
							i18n.MsgCAL010BuiltinRename, lv.Name, newName, strings.ToUpper(lv.Name)).withSpan(spanStart, spanEnd))
					} else {
						diags = append(diags, newDiag(config.RuleLocalVarSuffix, SeverityInfo, lineNum, true,
							i18n.MsgCAL010Renamed, lv.Name, newName).withProblem(
							i18n.MsgCAL010MissingSuffix, lv.Name, localSuffix, newName).withSpan(spanStart, spanEnd))
					}
				}
			}

			// Task 1.5: Return Value colliding with a system function gets the local
			// suffix (Return Values normally carry no suffix). Only in ModeFull: in
			// ModePartial a rename would rewrite untouched old lines of the body.
			if enableLocal && us.Mode == diffscope.ModeFull && proc.ReturnVar != nil &&
				proc.ReturnVar.NameEnd > proc.ReturnVar.NameStart &&
				!proc.IsEventSubscriber() && !proc.IsEventPublisher() &&
				conflictsGlobalBuiltin(proc.ReturnVar.Name) {
				oldName := proc.ReturnVar.Name
				newName := oldName + localSuffix
				lowerNew := strings.ToLower(newName)
				lineNum := obj.LineOfOffset(obj.Code.StartOffset + proc.ReturnVar.NameStart)
				_, newIsOwnField := osym.ownFields[lowerNew]
				_, newIsDataItem := osym.dataItems[lowerNew]
				switch {
				case len([]rune(newName)) > navMaxIdentLen:
					diags = append(diags, newDiag(config.RuleLocalVarSuffix, SeverityWarning, lineNum, false,
						i18n.MsgCAL010RetTooLong, oldName, strings.ToUpper(oldName), newName).
						withSpan(obj.Code.StartOffset+proc.ReturnVar.NameStart, obj.Code.StartOffset+proc.ReturnVar.NameEnd))
				case occupied.has(lowerNew) || newIsOwnField || newIsDataItem:
					diags = append(diags, newDiag(config.RuleLocalVarSuffix, SeverityWarning, lineNum, false,
						i18n.MsgCAL010RetCollision, oldName, strings.ToUpper(oldName), newName).
						withSpan(obj.Code.StartOffset+proc.ReturnVar.NameStart, obj.Code.StartOffset+proc.ReturnVar.NameEnd))
				default:
					occupied.add(strings.ToLower(newName))
					renames[strings.ToLower(oldName)] = newName
					codeEdits = append(codeEdits, textEdit{
						start:   proc.ReturnVar.NameStart,
						end:     proc.ReturnVar.NameEnd,
						newText: cal.FormatIdent(newName, proc.ReturnVar.IsQuoted),
					})
					diags = append(diags, newDiag(config.RuleLocalVarSuffix, SeverityWarning, lineNum, true,
						i18n.MsgCAL010RetRenamed, oldName, newName, strings.ToUpper(oldName)).
						withSpan(obj.Code.StartOffset+proc.ReturnVar.NameStart, obj.Code.StartOffset+proc.ReturnVar.NameEnd))
				}
			}

			for k, v := range globalRenames {
				if _, ok := renames[k]; !ok {
					renames[k] = v
				}
			}

			if len(renames) > 0 {
				bodyStart, bodyEnd := procBodySpan(obj.Code.Raw, proc)
				if bodyStart >= 0 && bodyEnd > bodyStart {
					body := obj.Code.Raw[bodyStart:bodyEnd]
					tokens := cache.tokensForUnit(obj, unitProcedure, pi, body)
					scope := cache.scopeForUnit(obj, unitProcedure, pi, proc.Params, proc.ReturnVar, proc.LocalVars, osym)
					for _, be := range identifierRenameEditsTokens(tokens, renames, scope) {
						codeEdits = append(codeEdits, textEdit{
							start:   bodyStart + be.start,
							end:     bodyStart + be.end,
							newText: be.newText,
						})
					}
				}
			}
		}

		codeEdits = append(codeEdits, globalDeclEdits...)
		spanEdits = append(spanEdits, textEditsToSpanEdits(obj.Code.Raw, obj.Code.StartOffset, codeEdits)...)
	}

	return sortAndFilterSpanEdits(spanEdits), diags
}

// runIdentifierCasingRule implements CAL012: align identifier casing in code to declaration casing.
func runIdentifierCasingRule(obj *objectfile.ObjectFile, cfg *config.Config, fscope *diffscope.FileScope) ([]objectfile.SpanEdit, []Diagnostic) {
	return runIdentifierCasingRuleMode(obj, cfg, fscope, false)
}

// runIdentifierCasingRuleAnalyze is the read-only ModeAnalyze variant of CAL012.
func runIdentifierCasingRuleAnalyze(obj *objectfile.ObjectFile, cfg *config.Config, fscope *diffscope.FileScope) []Diagnostic {
	_, diags := runIdentifierCasingRuleMode(obj, cfg, fscope, true)
	return diags
}

func runIdentifierCasingRuleMode(obj *objectfile.ObjectFile, cfg *config.Config, fscope *diffscope.FileScope, analyze bool) ([]objectfile.SpanEdit, []Diagnostic) {
	return runIdentifierCasingRuleModeWithCache(obj, cfg, fscope, analyze, nil)
}

func runIdentifierCasingRuleAnalyzeWithCache(obj *objectfile.ObjectFile, cfg *config.Config, fscope *diffscope.FileScope, cache *unitBodyCache) []Diagnostic {
	_, diags := runIdentifierCasingRuleModeWithCache(obj, cfg, fscope, true, cache)
	return diags
}

func runIdentifierCasingRuleModeWithCache(obj *objectfile.ObjectFile, _ *config.Config, fscope *diffscope.FileScope, analyze bool, cache *unitBodyCache) ([]objectfile.SpanEdit, []Diagnostic) {
	var cs *cal.CodeSection
	if obj.Code != nil {
		cs = obj.CodeSection()
	}
	osym := cache.symbolsFor(obj, cs)

	var spanEdits []objectfile.SpanEdit
	var diags []Diagnostic

	// Embedded triggers.
	for ti, tr := range obj.Triggers {
		us := fscope.TriggerScope(tr)
		if us.Mode == diffscope.ModeSkip {
			continue
		}
		td := obj.ParseTrigger(tr)
		bodyStart, bodyEnd := triggerBodySpan(tr, td)
		if bodyStart < 0 || bodyEnd <= bodyStart {
			continue
		}
		scope := cache.scopeForUnit(obj, unitTrigger, ti, nil, nil, td.LocalVars, osym)
		body := tr.Raw[bodyStart:bodyEnd]
		tokens := cache.tokensForUnit(obj, unitTrigger, ti, body)
		var changedLines map[int]bool
		if us.Mode == diffscope.ModePartial {
			changedLines = us.ChangedBodyLines(body)
		}
		bodyEdits, d := fixIdentifierCasingEditsWithTokens(tokens, scope, changedLines, obj, tr.StartOffset+bodyStart, analyze)
		diags = append(diags, d...)
		spanEdits = append(spanEdits, textEditsToSpanEdits(body, tr.StartOffset+bodyStart, bodyEdits)...)
	}

	// CODE procedures.
	if obj.Code != nil && cs != nil {
		var codeEdits []textEdit
		for pi, proc := range cs.Procedures {
			us := fscope.ProcScope(proc)
			if us.Mode == diffscope.ModeSkip {
				continue
			}
			if !proc.IsEvent && !cal.IsSystemTriggerName(proc.Name) && conflictsGlobalBuiltin(proc.Name) &&
				proc.NameStart >= 0 && proc.NameEnd > proc.NameStart {
				declLine := obj.LineOfOffset(obj.Code.StartOffset + proc.NameStart)
				if us.Mode == diffscope.ModeFull || fscope == nil || fscope.LineChanged(declLine) {
					diags = append(diags, newDiag(config.RuleIdentifierCasing, SeverityWarning, declLine, false,
						i18n.MsgCAL012ProcBuiltinCollision, proc.Name, strings.ToUpper(proc.Name)).
						withSpan(obj.Code.StartOffset+proc.NameStart, obj.Code.StartOffset+proc.NameEnd))
				}
			}
			bodyStart, bodyEnd := procBodySpan(obj.Code.Raw, proc)
			if bodyStart < 0 || bodyEnd <= bodyStart {
				continue
			}
			scope := cache.scopeForUnit(obj, unitProcedure, pi, proc.Params, proc.ReturnVar, proc.LocalVars, osym)
			body := obj.Code.Raw[bodyStart:bodyEnd]
			tokens := cache.tokensForUnit(obj, unitProcedure, pi, body)
			var changedLines map[int]bool
			if us.Mode == diffscope.ModePartial {
				changedLines = us.ChangedBodyLines(body)
			}
			bodyEdits, d := fixIdentifierCasingEditsWithTokens(tokens, scope, changedLines, obj, obj.Code.StartOffset+bodyStart, analyze)
			diags = append(diags, d...)
			for _, be := range bodyEdits {
				codeEdits = append(codeEdits, textEdit{
					start:   bodyStart + be.start,
					end:     bodyStart + be.end,
					newText: be.newText,
				})
			}
		}
		spanEdits = append(spanEdits, textEditsToSpanEdits(obj.Code.Raw, obj.Code.StartOffset, codeEdits)...)
	}

	return sortAndFilterSpanEdits(spanEdits), diags
}

// occupiedNameSet is a lightweight view of names unavailable for renaming: a
// per-unit local set (params, return var, locals and newly claimed names) plus
// read-only lookups into the shared object symbol tables. It avoids copying all
// globals/procedures/data items for every procedure.
type occupiedNameSet struct {
	osym  *objectSymbols
	local map[string]bool
}

func (s *occupiedNameSet) has(lower string) bool {
	if s == nil {
		return false
	}
	if s.local[lower] {
		return true
	}
	if s.osym == nil {
		return false
	}
	if _, ok := s.osym.globals[lower]; ok {
		return true
	}
	if _, ok := s.osym.procs[lower]; ok {
		return true
	}
	if _, ok := s.osym.dataItems[lower]; ok {
		return true
	}
	return false
}

func (s *occupiedNameSet) add(lower string) {
	if s.local == nil {
		s.local = make(map[string]bool)
	}
	s.local[lower] = true
}

func buildOccupiedNames(params []*cal.VarDecl, retVar *cal.VarDecl, localVars *cal.VarSection, osym *objectSymbols) *occupiedNameSet {
	n := len(params)
	if retVar != nil {
		n++
	}
	if localVars != nil {
		n += len(localVars.Decls)
	}
	s := &occupiedNameSet{osym: osym}
	if n > 0 {
		s.local = make(map[string]bool, n)
	}
	for _, p := range params {
		s.local[strings.ToLower(p.Name)] = true
	}
	if retVar != nil {
		s.local[strings.ToLower(retVar.Name)] = true
	}
	if localVars != nil {
		for _, v := range localVars.Decls {
			s.local[strings.ToLower(v.Name)] = true
		}
	}
	return s
}

func callMatchesProc(tokens []cal.Token, identIdx int, proc *cal.ProcDecl, scope *localScope) bool {
	if proc == nil {
		return true
	}
	var core *semantic.Scope
	var syms *semantic.ObjectSymbols
	if scope != nil {
		core = scope.ensureCore()
		syms = scope.osym.semanticSymbols()
	}
	return semantic.CallMatchesProcDecl(tokens, identIdx, proc, func(argToks []cal.Token) semantic.Type {
		return semantic.InferSimpleExprType(argToks, core, syms)
	})
}

func (s *localScope) canonicalNameAt(tokens []cal.Token, idx int) (string, bool) {
	if s == nil {
		return "", false
	}
	tok := tokens[idx]
	lower := strings.ToLower(tok.IdentName())
	if v, ok := s.lookupVar(lower); ok {
		if tok.Kind == cal.TokIdent && cal.IsGlobalBuiltin(tok.Text) {
			next := cal.NextCode(tokens, idx+1)
			if next != -1 && tokens[next].Kind == cal.TokLParen {
				if s.osym != nil {
					if p, ok := s.osym.procs[lower]; ok && callMatchesProc(tokens, idx, p, s) {
						return p.Name, true
					}
				}
				return "", false
			}
		}
		return v.Name, true
	}
	if s.osym != nil {
		if p, ok := s.osym.procs[lower]; ok {
			if tok.Kind == cal.TokIdent && cal.IsGlobalBuiltin(tok.Text) && !callMatchesProc(tokens, idx, p, s) {
				return "", false
			}
			return p.Name, true
		}
	}
	return "", false
}

func applyIdentifierRenames(body string, renames map[string]string, scope *localScope) string {
	return applyTextEdits(body, identifierRenameEdits(body, renames, scope))
}

// identifierRenameEdits returns one single-line textEdit per renamed token in
// body (offsets relative to body), so callers can emit granular SpanEdits
// instead of a whole-body replacement.
func identifierRenameEdits(body string, renames map[string]string, scope *localScope) []textEdit {
	return identifierRenameEditsTokens(cal.Lex(body), renames, scope)
}

func identifierRenameEditsTokens(tokens []cal.Token, renames map[string]string, scope *localScope) []textEdit {
	fieldArgs := recordFieldArgumentTokens(tokens, scope)
	var edits []textEdit
	for i, tok := range tokens {
		if tok.Kind != cal.TokIdent && tok.Kind != cal.TokQuotedIdent {
			continue
		}
		if fieldArgs[i] || isMemberAccess(tokens, i) {
			continue
		}
		if tok.Kind == cal.TokIdent && cal.IsStatementKeyword(tok.Text) {
			continue
		}
		if newName, ok := renames[strings.ToLower(tok.IdentName())]; ok {
			// Review fix (task 1.5): decide by syntax, not by casing alone.
			if tok.Kind == cal.TokIdent && cal.IsGlobalBuiltin(tok.Text) {
				next := cal.NextCode(tokens, i+1)
				isAssignLHS := next != -1 && (tokens[next].Kind == cal.TokAssign ||
					tokens[next].Kind == cal.TokPlusAssign || tokens[next].Kind == cal.TokMinusAssign ||
					tokens[next].Kind == cal.TokMulAssign || tokens[next].Kind == cal.TokDivAssign)
				if next != -1 && tokens[next].Kind == cal.TokLParen {
					// 'TIME(...)' / 'WORKDATE(...)' -> builtin call: never rename.
					continue
				}
				if !isAssignLHS && tok.Text == strings.ToUpper(tok.Text) {
					// Bare exact-UPPERCASE builtin reference in RHS position
					// (e.g. 'WorkDate := WORKDATE;'): keep as builtin.
					continue
				}
				// LHS of ':=' / '+= / -= / *= / /=' is always a variable -> rename
				// regardless of casing (e.g. 'TIME := DT2TIME(Value);').
			}
			edits = append(edits, textEdit{
				start:   tok.Start,
				end:     tok.End,
				newText: cal.FormatIdent(newName, tok.Kind == cal.TokQuotedIdent),
			})
		}
	}
	return edits
}

func fixIdentifierCasing(body string, scope *localScope, changedLines map[int]bool, obj *objectfile.ObjectFile, fileBaseOffset int) (string, []Diagnostic) {
	edits, diags := fixIdentifierCasingEdits(body, scope, changedLines, obj, fileBaseOffset, false)
	return applyTextEdits(body, edits), diags
}

// fixIdentifierCasingEdits returns one single-line textEdit per miscased token
// in body (offsets relative to body).
func fixIdentifierCasingEdits(body string, scope *localScope, changedLines map[int]bool, obj *objectfile.ObjectFile, fileBaseOffset int, analyze bool) ([]textEdit, []Diagnostic) {
	return fixIdentifierCasingEditsWithTokens(cal.Lex(body), scope, changedLines, obj, fileBaseOffset, analyze)
}

func fixIdentifierCasingEditsWithTokens(tokens []cal.Token, scope *localScope, changedLines map[int]bool, obj *objectfile.ObjectFile, fileBaseOffset int, analyze bool) ([]textEdit, []Diagnostic) {
	fieldArgs := recordFieldArgumentTokens(tokens, scope)
	var edits []textEdit
	var diags []Diagnostic

	for i, tok := range tokens {
		if tok.Kind != cal.TokIdent && tok.Kind != cal.TokQuotedIdent {
			continue
		}
		if changedLines != nil && !changedLines[tok.Line] {
			continue
		}
		if fieldArgs[i] || isMemberAccess(tokens, i) {
			continue
		}
		if tok.Kind == cal.TokIdent && cal.IsStatementKeyword(tok.Text) {
			continue
		}
		curName := tok.IdentName()
		if expected, ok := scope.canonicalNameAt(tokens, i); ok && curName != expected {
			ed := textEdit{
				start:   tok.Start,
				end:     tok.End,
				newText: cal.FormatIdent(expected, tok.Kind == cal.TokQuotedIdent),
			}
			edits = append(edits, ed)
			d := newDiag(config.RuleIdentifierCasing, SeverityInfo,
				obj.LineOfOffset(fileBaseOffset+tok.Start), true,
				i18n.MsgCAL012CasingAdjusted, curName, expected).
				withSpan(fileBaseOffset+tok.Start, fileBaseOffset+tok.End)
			if analyze {
				d = attachDiagnosticFix(d, "Fix identifier casing", TextEdit{
					Start:   fileBaseOffset + ed.start,
					End:     fileBaseOffset + ed.end,
					NewText: ed.newText,
				})
			}
			diags = append(diags, d)
		}
	}

	return edits, diags
}
