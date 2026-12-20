package rules

import (
	"strings"
	"unicode"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/objectfile"
	"prereviewcal/internal/semantic"
)

// CAL013 (AL AA0073 / AA0237 port): a TEMPORARY Record variable is named with
// the "Temp" prefix and an ordinary Record variable is not.
//
// Temporary record locals of CODE procedures and embedded triggers are renamed
// to "Temp" + name when the rename is provably confined to one unit: the @ID
// and the L suffix are preserved, the declaration and the bound references
// in the unit body are rewritten, and the result stays within 30 characters
// without colliding with any name visible in
// the object. Every other case is warning-only: partial diff units, ambiguous
// WITH or implicit record references, name collisions, the 30-character limit,
// parameters and globals (never renamed), and every ordinary record with a
// Temp prefix. Event procedures are skipped entirely. With autoFix disabled the
// safe renames are reported as warnings too.
const tempRecordPrefix = "Temp"

// TempPrefixMayNeedWorkspace is a cheap scheduling hint for the language
// server. Only the semantic check determines whether a rename is safe.
func TempPrefixMayNeedWorkspace(text string) bool {
	return containsFoldASCIIWord(text, "temporary") && (containsFoldASCIIWord(text, "with") ||
		containsFoldASCIIWord(text, "tableno") || containsFoldASCIIWord(text, "sourcetable"))
}

type tempPrefixCtx struct {
	obj      *objectfile.ObjectFile
	osym     *objectSymbols
	ws       *objectfile.WorkspaceIndex
	sem      *semantic.Model
	procName map[string]bool
	autoFix  bool
	analyze  bool
}

// runTempPrefixRule implements CAL013. It runs after the CAL010/CAL011 suffix
// pass, so local names already carry their L suffix when the prefix is added.
func runTempPrefixRule(obj *objectfile.ObjectFile, cfg *config.Config, fs *diffscope.FileScope) ([]objectfile.SpanEdit, []Diagnostic) {
	return runTempPrefixRuleMode(obj, cfg, nil, fs, false)
}

// runTempPrefixRuleAnalyze is the read-only ModeAnalyze variant of CAL013.
func runTempPrefixRuleAnalyze(obj *objectfile.ObjectFile, cfg *config.Config, ws *objectfile.WorkspaceIndex, fs *diffscope.FileScope) []Diagnostic {
	_, diags := runTempPrefixRuleMode(obj, cfg, ws, fs, true)
	return diags
}

func runTempPrefixRuleMode(obj *objectfile.ObjectFile, cfg *config.Config, ws *objectfile.WorkspaceIndex, fs *diffscope.FileScope, analyze bool) ([]objectfile.SpanEdit, []Diagnostic) {
	if cfg == nil || !cfg.IsRuleEnabled(config.RuleTempPrefix) {
		return nil, nil
	}
	var cs *cal.CodeSection
	if obj.Code != nil {
		cs = obj.CodeSection()
	}
	c := &tempPrefixCtx{
		obj:      obj,
		osym:     buildObjectSymbols(obj, cs),
		ws:       ws,
		procName: make(map[string]bool),
		autoFix:  cfg.AutoFixEnabled(config.RuleTempPrefix),
		analyze:  analyze,
	}
	if cs != nil {
		for _, p := range cs.Procedures {
			c.procName[procIdentName(p.Name)] = true
		}
	}

	var spanEdits []objectfile.SpanEdit
	var diags []Diagnostic

	for _, tr := range obj.Triggers {
		us := fs.TriggerScope(tr)
		if us.Mode == diffscope.ModeSkip {
			continue
		}
		td := obj.ParseTrigger(tr)
		edits, d := c.checkUnit(tr.Raw, tr.StartOffset, us, td.BodyStart, td.BodyEnd, nil, nil, td.LocalVars)
		diags = append(diags, d...)
		spanEdits = append(spanEdits, textEditsToSpanEdits(tr.Raw, tr.StartOffset, edits)...)
	}

	if cs != nil {
		var codeEdits []textEdit
		for _, proc := range cs.Procedures {
			us := fs.ProcScope(proc)
			if us.Mode == diffscope.ModeSkip || proc.IsEvent || proc.IsEventPublisher() || proc.IsEventSubscriber() {
				continue
			}
			edits, d := c.checkUnit(obj.Code.Raw, obj.Code.StartOffset, us, proc.BodyStart, proc.BodyEnd, proc.Params, proc.ReturnVar, proc.LocalVars)
			diags = append(diags, d...)
			codeEdits = append(codeEdits, edits...)
		}
		spanEdits = append(spanEdits, textEditsToSpanEdits(obj.Code.Raw, obj.Code.StartOffset, codeEdits)...)

		if cs.GlobalVars != nil {
			for _, gv := range cs.GlobalVars.Decls {
				if !isPlainRecordVar(gv) {
					continue
				}
				lineNum := c.line(obj.Code.StartOffset, gv.NameStart)
				if !fs.LineChanged(lineNum) {
					continue
				}
				if d, ok := tempPrefixDeclDiag(gv, obj.Code.StartOffset, lineNum, i18n.MsgCAL013GlobalNotRenamed); ok {
					diags = append(diags, d)
				}
			}
		}
	}

	return sortAndFilterSpanEdits(spanEdits), diags
}

// checkUnit inspects one procedure or trigger. raw is the text the offsets
// refer to (CODE section or trigger block) and base its absolute file offset.
// It returns text edits relative to raw and the diagnostics for the unit.
func (c *tempPrefixCtx) checkUnit(raw string, base int, us *diffscope.UnitScope, bodyStart, bodyEnd int, params []*cal.VarDecl, retVar *cal.VarDecl, locals *cal.VarSection) ([]textEdit, []Diagnostic) {
	var edits []textEdit
	var diags []Diagnostic

	if us.Mode == diffscope.ModeFull {
		for _, p := range params {
			if !isPlainRecordVar(p) {
				continue
			}
			if d, ok := tempPrefixDeclDiag(p, base, c.line(base, p.NameStart), i18n.MsgCAL013ParamNotRenamed); ok {
				diags = append(diags, d)
			}
		}
	}
	if locals == nil {
		return edits, diags
	}

	var body string
	var occupied *occupiedNameSet
	var hasWith bool
	var withRefs tempWithRefs
	renames := make(map[string]string)
	type tempFixPending struct {
		diagIdx int
		edits   []TextEdit
	}
	pending := make(map[string]*tempFixPending)

	for _, lv := range locals.Decls {
		if !isPlainRecordVar(lv) || !us.IsNewLocalVar(lv.Name) {
			continue
		}
		lineNum := c.line(base, lv.NameStart)
		spanStart, spanEnd := base+lv.NameStart, base+lv.NameEnd
		if !lv.IsTemporary {
			if hasTempPrefix(lv.Name) {
				diags = append(diags, newDiag(config.RuleTempPrefix, SeverityWarning, lineNum, false,
					i18n.MsgCAL013NonTempPrefix, lv.Name).withSpan(spanStart, spanEnd))
			}
			continue
		}
		if hasTempPrefix(lv.Name) {
			continue
		}

		if occupied == nil {
			occupied = buildOccupiedNames(params, retVar, locals, c.osym)
			if bodyStart >= 0 && bodyEnd > bodyStart {
				body = raw[bodyStart:bodyEnd]
				hasWith = us.Mode == diffscope.ModeFull && bodyHasWith(body)
				if hasWith {
					withRefs = c.bindWithRefs(base+bodyStart, buildLocalScope(params, retVar, locals, c.osym))
				}
			}
		}
		newName := tempRecordName(lv.Name)
		lowerNew := strings.ToLower(newName)
		_, newIsOwnField := c.osym.ownFields[lowerNew]
		switch {
		case us.Mode == diffscope.ModePartial:
			diags = append(diags, newDiag(config.RuleTempPrefix, SeverityWarning, lineNum, false,
				i18n.MsgCAL013PartialDiff, lv.Name, newName).withSpan(spanStart, spanEnd))
		case c.implicitRecordConflict(lv.Name, newName):
			diags = append(diags, newDiag(config.RuleTempPrefix, SeverityWarning, lineNum, false,
				i18n.MsgCAL013ImplicitRec, lv.Name, newName).withSpan(spanStart, spanEnd))
		case len([]rune(newName)) > navMaxIdentLen:
			diags = append(diags, newDiag(config.RuleTempPrefix, SeverityWarning, lineNum, false,
				i18n.MsgCAL013TooLong, lv.Name, newName).withSpan(spanStart, spanEnd))
		case occupied.has(lowerNew) || c.procName[lowerNew] || newIsOwnField || conflictsGlobalBuiltin(newName) || conflictsGlobalBuiltin(lv.Name):
			diags = append(diags, newDiag(config.RuleTempPrefix, SeverityWarning, lineNum, false,
				i18n.MsgCAL013Collision, lv.Name, newName).withSpan(spanStart, spanEnd))
		case hasWith && !c.safeWithRename(withRefs, lv, base, newName):
			diags = append(diags, newDiag(config.RuleTempPrefix, SeverityWarning, lineNum, false,
				i18n.MsgCAL013WithBlock, lv.Name).withSpan(spanStart, spanEnd))
		case !c.autoFix:
			diags = append(diags, newDiag(config.RuleTempPrefix, SeverityWarning, lineNum, false,
				i18n.MsgCAL013Suggest, lv.Name, newName).withSpan(spanStart, spanEnd))
		default:
			occupied.add(lowerNew)
			renames[strings.ToLower(lv.Name)] = newName
			edits = append(edits, textEdit{
				start:   lv.NameStart,
				end:     lv.NameEnd,
				newText: cal.FormatIdent(newName, lv.IsQuoted),
			})
			d := newDiag(config.RuleTempPrefix, SeverityInfo, lineNum, true,
				i18n.MsgCAL013Renamed, lv.Name, newName).withSpan(spanStart, spanEnd)
			if c.analyze {
				pending[newName] = &tempFixPending{
					diagIdx: len(diags),
					edits: []TextEdit{{
						Start:   base + lv.NameStart,
						End:     base + lv.NameEnd,
						NewText: cal.FormatIdent(newName, lv.IsQuoted),
					}},
				}
			}
			diags = append(diags, d)
		}
	}

	if len(renames) > 0 && body != "" {
		var bodyEdits []textEdit
		if hasWith {
			bodyEdits = withRefs.renameEdits(body, base+bodyStart, renames)
		} else {
			bodyEdits = identifierRenameEdits(body, renames, buildLocalScope(params, retVar, locals, c.osym))
		}
		for _, be := range bodyEdits {
			edits = append(edits, textEdit{
				start:   bodyStart + be.start,
				end:     bodyStart + be.end,
				newText: be.newText,
			})
			if c.analyze {
				abs := TextEdit{
					Start:   base + bodyStart + be.start,
					End:     base + bodyStart + be.end,
					NewText: be.newText,
				}
				name := be.newText
				if strings.HasPrefix(name, `"`) {
					name = (cal.Token{Kind: cal.TokQuotedIdent, Text: name}).IdentName()
				}
				if pf := pending[name]; pf != nil {
					pf.edits = append(pf.edits, abs)
				}
			}
		}
	}
	if c.analyze {
		for _, pf := range pending {
			diags[pf.diagIdx] = attachDiagnosticFix(diags[pf.diagIdx],
				"Rename temporary record with Temp prefix", pf.edits...)
		}
	}
	return edits, diags
}

// procIdentName returns the lower-case identifier a procedure is known by. EVENT
// declarations are named Obj@ID::Name@ID, and every name may carry an @ID.
func procIdentName(name string) string {
	if i := strings.LastIndex(name, "::"); i >= 0 {
		name = name[i+2:]
	}
	if i := strings.Index(name, "@"); i >= 0 {
		name = name[:i]
	}
	return strings.ToLower(name)
}

func (c *tempPrefixCtx) line(base, offset int) int {
	return c.obj.LineOfOffset(base + offset)
}

// tempPrefixDeclDiag reports a warning-only finding for a parameter or global
// record: notRenamedKey when a TEMPORARY record lacks the prefix, and the
// non-temporary prefix warning otherwise.
func tempPrefixDeclDiag(vd *cal.VarDecl, base, lineNum int, notRenamedKey string) (Diagnostic, bool) {
	prefixed := hasTempPrefix(vd.Name)
	spanStart, spanEnd := base+vd.NameStart, base+vd.NameEnd
	switch {
	case vd.IsTemporary && !prefixed:
		return newDiag(config.RuleTempPrefix, SeverityWarning, lineNum, false,
			notRenamedKey, vd.Name, tempRecordName(vd.Name)).withSpan(spanStart, spanEnd), true
	case !vd.IsTemporary && prefixed:
		return newDiag(config.RuleTempPrefix, SeverityWarning, lineNum, false,
			i18n.MsgCAL013NonTempPrefix, vd.Name).withSpan(spanStart, spanEnd), true
	}
	return Diagnostic{}, false
}

// isPlainRecordVar reports whether vd is a single Record variable, the only
// declaration shape CAL013 inspects (arrays, TextConst, WITHEVENTS and
// DataSet members are excluded).
func isPlainRecordVar(vd *cal.VarDecl) bool {
	if vd == nil || vd.IsTextConst || vd.IsWithEvents || vd.IsInDataSet {
		return false
	}
	if !strings.EqualFold(vd.BaseType, "Record") {
		return false
	}
	return !strings.Contains(strings.ToUpper(vd.TypeText), "ARRAY")
}

// Preserve a word boundary after Temp so a lower-case source name
// also passes hasTempPrefix on the next run.
func tempRecordName(name string) string {
	r := []rune(name)
	if len(r) > 0 {
		r[0] = unicode.ToUpper(r[0])
		if unicode.IsLower(r[0]) {
			return tempRecordPrefix + "_" + name
		}
	}
	return tempRecordPrefix + string(r)
}

// hasTempPrefix reports whether name starts with "Temp" as a word prefix, so
// "TempCustL", "TEMPCUST" and "Temp_X" qualify while "Template" and
// "Temporary" do not.
func hasTempPrefix(name string) bool {
	if len(name) < len(tempRecordPrefix) || !strings.EqualFold(name[:len(tempRecordPrefix)], tempRecordPrefix) {
		return false
	}
	rest := []rune(name[len(tempRecordPrefix):])
	return len(rest) == 0 || !unicode.IsLower(rest[0])
}

// bodyHasWith excludes comments, strings and member names.
func bodyHasWith(body string) bool {
	tokens := cal.Lex(body)
	for i, tok := range tokens {
		if tok.IsWord("WITH") && !isMemberAccess(tokens, i) {
			return true
		}
	}
	return false
}
