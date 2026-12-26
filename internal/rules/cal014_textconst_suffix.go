package rules

import (
	"strings"
	"unicode/utf8"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/objectfile"
)

// cal014MaxNameLen is the NAV identifier length limit.
const cal014MaxNameLen = 30

// CAL014 (AL AA0074, local adaptation, opt-in autoFix) gives a global TextConst
// the suffix of its only role in the object:
//
//	Text001 : TextConst ...;  ERROR(Text001)                    -> Text001Err
//	Text002 : TextConst ...;  CONFIRM(Text002, FALSE)           -> Text002Qst
//	Text003 : TextConst ...;  MESSAGE(STRSUBSTNO(Text003, Qty)) -> Text003Msg
//
// Roles come from textConstCallSuffix, the policy shared with CAL006. A use
// inside STRSUBSTNO takes the role of the call that receives the result through
// argument 0 (ERROR, CONFIRM, MESSAGE or STRMENU). A standalone STRSUBSTNO has no
// certain role, because its text may reach ERROR through a variable, so it
// blocks the rename.
//
// Every use of the name is collected over all procedures and triggers, shadowed
// locals and parameters are skipped, and the rename is all-or-nothing. It is
// refused when a use has no certain role (variable, concatenation, value
// argument, unrelated call), when roles are mixed, when quoting is inconsistent, inside
// WITH, in a ModeSkip unit or on an unchanged line of a ModePartial unit, when
// the declaration is outside the diff, when the name is referenced from a
// non-C/AL section or occurs unresolved in CODE, when the new name exceeds 30
// characters or collides with any identifier of the object. Names that already
// end with Err, Qst or Msg are left alone. Only identifier tokens change: @IDs,
// quotes, comments and TextConst payloads stay byte-identical.
//
// Without autoFix the rule reports warnings only. With autoFix it returns the
// SpanEdits and Fixed diagnostics. ModeAnalyze attaches one atomic Fix covering
// the declaration and every use, and only when autoFix is enabled.
func runTextConstSuffixRuleMode(obj *objectfile.ObjectFile, cfg *config.Config, ws *objectfile.WorkspaceIndex, fscope *diffscope.FileScope, lineMap []int, analyze bool) ([]objectfile.SpanEdit, []Diagnostic) {
	return runTextConstSuffixRuleModeWithCache(obj, cfg, ws, fscope, lineMap, analyze, nil)
}

func runTextConstSuffixRuleModeWithCache(obj *objectfile.ObjectFile, cfg *config.Config, ws *objectfile.WorkspaceIndex, fscope *diffscope.FileScope, lineMap []int, analyze bool, cache *unitBodyCache) ([]objectfile.SpanEdit, []Diagnostic) {
	autoFix := cfg.AutoFixEnabled(config.RuleTextConstSuffix)
	if obj == nil || obj.Code == nil {
		return nil, nil
	}
	cs := obj.CodeSection()
	if cs == nil || cs.GlobalVars == nil {
		return nil, nil
	}
	if fscope == nil {
		fscope = diffscope.FullFileScope()
	}
	osym := cache.symbolsFor(obj, cs)
	cands, byName := cal014Candidates(obj, cs, osym, fscope, lineMap)
	if len(cands) == 0 {
		return nil, nil
	}

	// A field on an implicit record can shadow either end of the rename.
	// Without the schema a warning is still useful, but no edit is safe.
	implicit := make([]*objectfile.TableSchema, 0, 1+len(obj.DataItems))
	addTable := func(id int) {
		schema := lookupTableSchema(obj, ws, id)
		if schema == nil || (ws != nil && ws.AmbiguousID("Table", id)) {
			autoFix = false
			return
		}
		implicit = append(implicit, schema)
	}
	if obj.SourceTable > 0 {
		addTable(obj.SourceTable)
	}
	for _, item := range obj.DataItems {
		addTable(item.TableID)
	}

	rawTokens := cache.tokensFor(obj.Code.Raw)
	accounted := cal014DeclOffsets(obj, cs)
	units := cal014UnitsWithCache(obj, cs, fscope, osym, cache)
	for ui := range units {
		u := &units[ui]
		tcWalkFrames(u.tokens, tcNoExclusions, func(i int, frames []*tcFrame) {
			if !cal014IsName(u.tokens, i) {
				return
			}
			tok := u.tokens[i]
			lower := strings.ToLower(tok.IdentName())
			c := byName[lower]
			if c == nil {
				return
			}
			start := u.base + tok.Start
			accounted[start] = true
			if _, shadowed := u.scope.vars[lower]; shadowed {
				return
			}
			if fscope.Enabled && !fscope.LineChanged(lookupOrigLine(lineMap, obj.LineOfOffset(start))) {
				c.blocked = true
				return
			}
			c.addUse(u, i, frames, start, u.base+tok.End)
		})
	}
	for i, tok := range rawTokens {
		if !cal014IsName(rawTokens, i) {
			continue
		}
		if c := byName[strings.ToLower(tok.IdentName())]; c != nil && !accounted[obj.Code.StartOffset+tok.Start] {
			c.blocked = true
		}
	}
	occupied := cal014Occupied(obj, osym, units, rawTokens)

	for _, schema := range implicit {
		for name := range schema.Fields {
			occupied[name] = true
		}
		for name := range schema.Procs {
			occupied[name] = true
		}
		for lower, c := range byName {
			if schema.HasField(lower) || schema.HasProc(lower) {
				c.blocked = true
			}
		}
	}

	var edits []objectfile.SpanEdit
	var diags []Diagnostic
	for _, c := range cands {
		if c.blocked || len(c.refs) == 0 || len(c.roles) != 1 {
			continue
		}
		var suffix string
		for s := range c.roles {
			suffix = s
		}
		name := c.decl.Name
		newName := name + suffix
		newLower := strings.ToLower(newName)
		if utf8.RuneCountInString(newName) > cal014MaxNameLen || occupied[newLower] || obj.ExternalRefs[newLower] ||
			cal.IsStatementKeyword(newName) || cal.IsGlobalBuiltin(newName) {
			continue
		}

		declStart := obj.Code.StartOffset + c.decl.NameStart
		declEnd := obj.Code.StartOffset + c.decl.NameEnd
		replacement := newName
		if c.decl.IsQuoted {
			replacement = `"` + strings.ReplaceAll(newName, `"`, `""`) + `"`
		}
		group := make([]objectfile.SpanEdit, 0, len(c.refs)+1)
		group = append(group, objectfile.SpanEdit{Start: declStart, End: declEnd, NewText: replacement})
		for _, r := range c.refs {
			group = append(group, objectfile.SpanEdit{Start: r.Start, End: r.End, NewText: replacement})
		}
		role := cal014RoleLabel(suffix)
		line := obj.LineOfOffset(declStart)

		switch {
		case !autoFix:
			diags = append(diags, newDiag(config.RuleTextConstSuffix, SeverityWarning, line, false,
				i18n.MsgCAL014SuffixMissing, name, role, newName).withSpan(declStart, declEnd))
		case analyze:
			d := newDiag(config.RuleTextConstSuffix, SeverityWarning, line, false,
				i18n.MsgCAL014SuffixMissing, name, role, newName).withSpan(declStart, declEnd)
			diags = append(diags, attachDiagnosticFix(d, "Rename TextConst "+name+" to "+newName,
				spanEditsAsTextEdits(group...)...))
		default:
			edits = append(edits, group...)
			diags = append(diags, newDiag(config.RuleTextConstSuffix, SeverityInfo, line, true,
				i18n.MsgCAL014Renamed, name, role, newName).withSpan(declStart, declEnd))
		}
	}
	return sortAndFilterSpanEdits(edits), diags
}

// cal014Candidate is a global TextConst that may receive a role suffix.
type cal014Candidate struct {
	decl    *cal.VarDecl
	blocked bool
	roles   map[string]bool
	refs    []objectfile.SpanEdit // absolute spans of every use, filled by addUse
}

// addUse records one resolved use of the candidate at tokens[i], or blocks the
// candidate when the use cannot be renamed with certainty.
func (c *cal014Candidate) addUse(u *cal014Unit, i int, frames []*tcFrame, start, end int) {
	if c.blocked {
		return
	}
	tok := u.tokens[i]
	if (tok.Kind == cal.TokQuotedIdent) != c.decl.IsQuoted || withContextAt(u.withCtx, i).active ||
		u.mode == diffscope.ModeSkip || (u.mode == diffscope.ModePartial && !u.changed[tok.Line]) {
		c.blocked = true
		return
	}
	role, ok := cal014ArgRole(u.tokens, i, frames, u.scope)
	if !ok {
		c.blocked = true
		return
	}
	c.roles[role] = true
	c.refs = append(c.refs, objectfile.SpanEdit{Start: start, End: end})
}

// cal014Unit is one trigger or procedure body with its scope, WITH contexts and
// diff state. base is the absolute offset of the body in the object.
type cal014Unit struct {
	base    int
	tokens  []cal.Token
	mode    diffscope.Mode
	changed map[int]bool
	scope   *localScope
	withCtx []*withRecordContext
}

// cal014Units covers every trigger and procedure body, including ModeSkip units,
// because a use in an untouched unit must block the rename.
func cal014Units(obj *objectfile.ObjectFile, cs *cal.CodeSection, fscope *diffscope.FileScope, osym *objectSymbols) []cal014Unit {
	return cal014UnitsWithCache(obj, cs, fscope, osym, nil)
}

func cal014UnitsWithCache(obj *objectfile.ObjectFile, cs *cal.CodeSection, fscope *diffscope.FileScope, osym *objectSymbols, cache *unitBodyCache) []cal014Unit {
	var units []cal014Unit
	add := func(kind unitKind, index int, base int, body string, us *diffscope.UnitScope, params []*cal.VarDecl, retVar *cal.VarDecl, locals *cal.VarSection) {
		var tokens []cal.Token
		var scope *localScope
		var withCtx []*withRecordContext
		if cache != nil {
			tokens = cache.tokensForUnit(obj, kind, index, body)
			scope = cache.scopeForUnit(obj, kind, index, params, retVar, locals, osym)
			withCtx, _ = cache.withContextsForUnit(obj, kind, index, tokens, nil, scope, osym)
		} else {
			tokens = cal.Lex(body)
			scope = buildLocalScope(params, retVar, locals, osym)
			withCtx = lexicalWithContexts(tokens, obj, nil, scope, osym)
		}
		u := cal014Unit{
			base:    base,
			tokens:  tokens,
			mode:    us.Mode,
			scope:   scope,
			withCtx: withCtx,
		}
		if us.Mode == diffscope.ModePartial {
			u.changed = us.ChangedBodyLines(body)
		}
		units = append(units, u)
	}
	for ti, tr := range obj.Triggers {
		td := obj.ParseTrigger(tr)
		bodyStart, bodyEnd := triggerBodySpan(tr, td)
		if bodyStart < 0 || bodyEnd <= bodyStart {
			continue
		}
		add(unitTrigger, ti, tr.StartOffset+bodyStart, tr.Raw[bodyStart:bodyEnd],
			fscope.TriggerScope(tr), nil, nil, td.LocalVars)
	}
	for pi, proc := range cs.Procedures {
		bodyStart, bodyEnd := procBodySpan(obj.Code.Raw, proc)
		if bodyStart < 0 || bodyEnd <= bodyStart {
			continue
		}
		add(unitProcedure, pi, obj.Code.StartOffset+bodyStart, obj.Code.Raw[bodyStart:bodyEnd],
			fscope.ProcScope(proc), proc.Params, proc.ReturnVar, proc.LocalVars)
	}
	return units
}

// cal014Candidates returns the renameable global TextConst declarations. A
// candidate is blocked when its declaration cannot be edited or its name is used
// by a procedure, DataItem, field or non-C/AL reference.
func cal014Candidates(obj *objectfile.ObjectFile, cs *cal.CodeSection, osym *objectSymbols, fscope *diffscope.FileScope, lineMap []int) ([]*cal014Candidate, map[string]*cal014Candidate) {
	count := make(map[string]int)
	for _, gv := range cs.GlobalVars.Decls {
		count[strings.ToLower(gv.Name)]++
	}
	var cands []*cal014Candidate
	byName := make(map[string]*cal014Candidate)
	for _, gv := range cs.GlobalVars.Decls {
		lower := strings.ToLower(gv.Name)
		if !gv.IsTextConst || count[lower] > 1 || cal014HasRoleSuffix(gv.Name) {
			continue
		}
		_, isProc := osym.procs[lower]
		_, isDataItem := osym.dataItems[lower]
		_, isField := osym.ownFields[lower]
		declLine := obj.LineOfOffset(obj.Code.StartOffset + gv.NameStart)
		c := &cal014Candidate{
			decl:  gv,
			roles: make(map[string]bool),
			blocked: isProc || isDataItem || isField || obj.ExternalRefs[lower] ||
				cal.IsStatementKeyword(gv.Name) || cal.IsGlobalBuiltin(gv.Name) || !fscope.LineChanged(lookupOrigLine(lineMap, declLine)),
		}
		if c.blocked {
			continue
		}
		cands = append(cands, c)
		byName[lower] = c
	}
	return cands, byName
}

// cal014DeclOffsets returns the absolute offsets of every declared name in CODE
// (global, parameter, return and local variables, and procedure names). Those
// tokens are declarations, so an occurrence elsewhere in CODE is unresolved.
func cal014DeclOffsets(obj *objectfile.ObjectFile, cs *cal.CodeSection) map[int]bool {
	offs := make(map[int]bool)
	mark := func(vd *cal.VarDecl) {
		if vd != nil {
			offs[obj.Code.StartOffset+vd.NameStart] = true
		}
	}
	markVars := func(vs *cal.VarSection) {
		if vs == nil {
			return
		}
		for _, vd := range vs.Decls {
			mark(vd)
		}
	}
	markVars(cs.GlobalVars)
	for _, p := range cs.Procedures {
		offs[obj.Code.StartOffset+p.NameStart] = true
		for _, prm := range p.Params {
			mark(prm)
		}
		mark(p.ReturnVar)
		markVars(p.LocalVars)
	}
	return offs
}

// cal014Occupied collects every name the object already uses, so a new name
// can never collide with an existing identifier.
func cal014Occupied(obj *objectfile.ObjectFile, osym *objectSymbols, units []cal014Unit, rawTokens []cal.Token) map[string]bool {
	occ := make(map[string]bool)
	for k := range osym.globals {
		occ[k] = true
	}
	for k := range osym.procs {
		occ[k] = true
	}
	for k := range osym.dataItems {
		occ[k] = true
	}
	for k := range osym.ownFields {
		occ[k] = true
	}
	for k := range obj.ExternalRefs {
		occ[k] = true
	}
	addNames := func(tokens []cal.Token) {
		for i := range tokens {
			if cal014IsName(tokens, i) {
				occ[strings.ToLower(tokens[i].IdentName())] = true
			}
		}
	}
	addNames(rawTokens)
	for _, u := range units {
		addNames(u.tokens)
		for k := range u.scope.vars {
			occ[k] = true
		}
	}
	for _, tr := range obj.Triggers {
		if td := obj.ParseTrigger(tr); td.LocalVars != nil {
			for _, vd := range td.LocalVars.Decls {
				occ[strings.ToLower(vd.Name)] = true
			}
		}
	}
	return occ
}

// cal014IsName reports whether tokens[i] is an identifier that is not a member
// access (Recv.Name or Type::Name).
func cal014IsName(tokens []cal.Token, i int) bool {
	tok := tokens[i]
	return (tok.Kind == cal.TokIdent || tok.Kind == cal.TokQuotedIdent) && !isMemberAccess(tokens, i)
}

// cal014ArgRole classifies the use tokens[i] when it is a whole argument: it
// must follow '(' or ',' and be followed by ',' or ')'.
func cal014ArgRole(tokens []cal.Token, i int, frames []*tcFrame, scope *localScope) (string, bool) {
	prev := cal.PrevCode(tokens, i-1)
	next := cal.NextCode(tokens, i+1)
	if prev == -1 || next == -1 || (tokens[prev].Kind != cal.TokLParen && tokens[prev].Kind != cal.TokComma) {
		return "", false
	}
	if tokens[next].Kind != cal.TokComma && tokens[next].Kind != cal.TokRParen {
		return "", false
	}
	return cal014ChainRole(tokens, frames, scope)
}

// cal014TextArg is the argument index that carries the text of a call: 1 for
// FIELDERROR(Field, ErrorText), 0 for the others.
func cal014TextArg(fn string) int {
	if fn == "FIELDERROR" {
		return 1
	}
	return 0
}

// cal014ChainRole returns the role suffix of the innermost frame, which must be a
// known text call with the use as its text argument. STRSUBSTNO passes on the
// role of its parent when it is the parent's text argument; a standalone
// STRSUBSTNO has no role.
func cal014ChainRole(tokens []cal.Token, frames []*tcFrame, scope *localScope) (string, bool) {
	for n := len(frames) - 1; n >= 0; n-- {
		f := frames[n]
		if f.qualified || f.argIdx != cal014TextArg(f.fn) || f.fn == "" || scope.knownName(strings.ToLower(f.fn)) {
			return "", false
		}
		switch f.fn {
		case "ERROR", "FIELDERROR", "CONFIRM", "MESSAGE", "STRMENU":
			return textConstCallSuffix(f.fn)
		case "STRSUBSTNO":
			// The entire STRSUBSTNO expression must be the outer argument.
			fn := cal.PrevCode(tokens, f.open-1)
			prev := cal.PrevCode(tokens, fn-1)
			close := matchCloseParen(tokens, f.open)
			if prev < 0 || close < 0 || (tokens[prev].Kind != cal.TokLParen && tokens[prev].Kind != cal.TokComma) {
				return "", false
			}
			next := cal.NextCode(tokens, close+1)
			if next < 0 || (tokens[next].Kind != cal.TokRParen && tokens[next].Kind != cal.TokComma) {
				return "", false
			}
		default:
			return "", false
		}
	}
	return "", false
}

// cal014RoleLabel names the call of a role suffix in diagnostics.
func cal014RoleLabel(suffix string) string {
	switch suffix {
	case "Err":
		return "ERROR"
	case "Qst":
		return "CONFIRM"
	}
	return "MESSAGE"
}

// cal014HasRoleSuffix reports whether name already ends with Err, Qst or Msg
// (case-insensitively).
func cal014HasRoleSuffix(name string) bool {
	lower := strings.ToLower(name)
	return strings.HasSuffix(lower, "err") || strings.HasSuffix(lower, "qst") || strings.HasSuffix(lower, "msg")
}
