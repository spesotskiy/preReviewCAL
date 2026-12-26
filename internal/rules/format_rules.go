package rules

import (
	"strings"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/objectfile"
)

// runFormatRules executes CAL033 (keyword-casing), CAL034 (blank-lines-and-semicolons),
// CAL032 (spacing), CAL031 (begin-placement), and CAL030 (indentation).
func runFormatRules(obj *objectfile.ObjectFile, cfg *config.Config, ws *objectfile.WorkspaceIndex, fscope *diffscope.FileScope) ([]objectfile.SpanEdit, []Diagnostic) {
	return runFormatRulesWithCache(obj, cfg, ws, fscope, nil)
}

// runFormatRulesWithCache is runFormatRules reusing token streams, object
// symbols and unit scopes from the per-Process unitBodyCache when available.
// Token slices from the cache are treated as read-only; bodies mutated locally
// by formatCodeBodyWithCache are re-lexed into a private slice.
func runFormatRulesWithCache(obj *objectfile.ObjectFile, cfg *config.Config, ws *objectfile.WorkspaceIndex, fscope *diffscope.FileScope, cache *unitBodyCache) ([]objectfile.SpanEdit, []Diagnostic) {
	var spanEdits []objectfile.SpanEdit
	var diags []Diagnostic

	var cs *cal.CodeSection
	if obj.Code != nil {
		cs = obj.CodeSection()
	}
	osym := buildObjectSymbols(obj, cs)
	if cache != nil {
		osym = cache.symbolsFor(obj, cs)
	}

	// Embedded triggers: emit separate SpanEdits for the local VAR section and body.
	for ti := range obj.Triggers {
		tr := obj.Triggers[ti]
		us := fscope.TriggerScope(tr)
		if us.Mode == diffscope.ModeSkip {
			continue
		}
		edits, d := formatTrigger(tr, ti, cfg, obj, ws, us, osym, cache)
		diags = append(diags, d...)
		spanEdits = append(spanEdits, textEditsToSpanEdits(tr.Raw, tr.StartOffset, edits)...)
	}

	// CODE section: emit per-part SpanEdits localized to edited procedures/var sections.
	if obj.Code != nil {
		edits, d := formatCodeSection(obj.Code, cfg, obj, ws, fscope, cs, osym, cache)
		diags = append(diags, d...)
		spanEdits = append(spanEdits, textEditsToSpanEdits(obj.Code.Raw, obj.Code.StartOffset, edits)...)
	}

	return sortAndFilterSpanEdits(spanEdits), diags
}

func formatTrigger(tr objectfile.TriggerBlock, index int, cfg *config.Config, obj *objectfile.ObjectFile, ws *objectfile.WorkspaceIndex, us *diffscope.UnitScope, osym *objectSymbols, cache *unitBodyCache) ([]textEdit, []Diagnostic) {
	cur := tr.Raw
	var diags []Diagnostic
	eol := obj.LineEnding

	td := obj.ParseTrigger(tr)
	if td.BodyStart < 0 || td.BodyEnd <= td.BodyStart {
		return nil, nil
	}
	scope := buildLocalScope(nil, nil, td.LocalVars, osym)
	if cache != nil {
		scope = cache.scopeForUnit(obj, unitTrigger, index, nil, nil, td.LocalVars, osym)
	}

	var edits []textEdit

	// Format local VAR section (in ModePartial, only format newly added local var declarations).
	if td.LocalVars != nil {
		if us.Mode == diffscope.ModeFull {
			varRaw := cur[td.LocalVars.StartOffset:td.LocalVars.EndOffset]
			newVar := formatVarSectionWithCache(varRaw, tr.BaseIndent, true, cfg, eol, cache)
			if newVar != varRaw {
				edits = append(edits, textEdit{start: td.LocalVars.StartOffset, end: td.LocalVars.EndOffset, newText: newVar})
			}
		} else if us.Mode == diffscope.ModePartial {
			edits = append(edits, formatPartialVarDecls(cur, td.LocalVars, tr.BaseIndent, cfg, us)...)
		}
	}

	bodySliceStart := td.BodyStart
	bodyFirstLineNoIndent := td.LocalVars == nil
	if td.LocalVars != nil {
		if ls := lineStartPos(cur, td.BodyStart); ls >= td.LocalVars.EndOffset {
			bodySliceStart = ls
		}
	}
	bodyTokens, balanced := balancedBodyTokensWithCache(cur, bodySliceStart, td.BodyStart, td.BodyEnd, false, cache, obj, unitTrigger, index)
	if balanced && !strings.EqualFold(codeTailWord(obj.Raw, tr.EndOffset), "END") {
		body := cur[bodySliceStart:td.BodyEnd]
		newBody, bodyDiags := formatCodeBodyWithCache(body, bodyTokens, tr.BaseIndent, bodyFirstLineNoIndent, cfg, obj, ws, us, tr.StartOffset+bodySliceStart, scope, osym, cache)
		diags = append(diags, bodyDiags...)
		if newBody != body {
			edits = append(edits, textEdit{start: bodySliceStart, end: td.BodyEnd, newText: newBody})
		}
	}

	return edits, diags
}

func formatCodeSection(cb *objectfile.CodeBlock, cfg *config.Config, obj *objectfile.ObjectFile, ws *objectfile.WorkspaceIndex, fscope *diffscope.FileScope, cs *cal.CodeSection, osym *objectSymbols, cache *unitBodyCache) ([]textEdit, []Diagnostic) {
	var edits []textEdit
	var diags []Diagnostic
	eol := obj.LineEnding

	// Global VAR section (only reformat in full-file mode; in diff mode don't reindent untouched old globals).
	if cs.GlobalVars != nil && (fscope == nil || !fscope.Enabled) {
		varRaw := cb.Raw[cs.GlobalVars.StartOffset:cs.GlobalVars.EndOffset]
		newVar := formatVarSectionWithCache(varRaw, 4, false, cfg, eol, cache)
		if newVar != varRaw {
			edits = append(edits, textEdit{start: cs.GlobalVars.StartOffset, end: cs.GlobalVars.EndOffset, newText: newVar})
			diags = append(diags, newDiag(config.RuleIndentation, SeverityInfo,
				obj.LineOfOffset(cb.StartOffset+cs.GlobalVars.StartOffset), true,
				i18n.MsgCAL030FormattedGlobalVar))
		}
	}

	for pi, proc := range cs.Procedures {
		us := fscope.ProcScope(proc)
		if us.Mode == diffscope.ModeSkip {
			continue
		}

		// Procedure header keyword casing (CAL033) - only in ModeFull.
		if us.Mode == diffscope.ModeFull && cfg.IsRuleEnabled(config.RuleKeywordCasing) && proc.HeaderEnd > proc.HeaderStart {
			hdr := cb.Raw[proc.HeaderStart:proc.HeaderEnd]
			newHdr := uppercaseDeclKeywordsWithBodyCache(hdr, cache)
			if newHdr != hdr {
				edits = append(edits, textEdit{start: proc.HeaderStart, end: proc.HeaderEnd, newText: newHdr})
				diags = append(diags, newDiag(config.RuleKeywordCasing, SeverityInfo,
					obj.LineOfOffset(cb.StartOffset+proc.HeaderStart), true,
					i18n.MsgCAL033UppercasedHeaderKeyword))
			}
		}

		// Local VAR section.
		if proc.LocalVars != nil {
			if us.Mode == diffscope.ModeFull {
				varRaw := cb.Raw[proc.LocalVars.StartOffset:proc.LocalVars.EndOffset]
				newVar := formatVarSectionWithCache(varRaw, 4, false, cfg, eol, cache)
				if newVar != varRaw {
					edits = append(edits, textEdit{start: proc.LocalVars.StartOffset, end: proc.LocalVars.EndOffset, newText: newVar})
				}
			} else if us.Mode == diffscope.ModePartial {
				edits = append(edits, formatPartialVarDecls(cb.Raw, proc.LocalVars, 4, cfg, us)...)
			}
		}

		// Procedure body (Documentation block at cs.DocStart..cs.DocEnd is untouched!).
		if proc.BodyStart >= 0 && proc.BodyEnd > proc.BodyStart {
			bodyLineStart := lineStartPos(cb.Raw, proc.BodyStart)
			bodyTokens, balanced := balancedBodyTokensWithCache(cb.Raw, bodyLineStart, proc.BodyStart, proc.BodyEnd, true, cache, obj, unitProcedure, pi)
			if balanced {
				scope := buildLocalScope(proc.Params, proc.ReturnVar, proc.LocalVars, osym)
				if cache != nil {
					scope = cache.scopeForUnit(obj, unitProcedure, pi, proc.Params, proc.ReturnVar, proc.LocalVars, osym)
				}
				body := cb.Raw[bodyLineStart:proc.BodyEnd]
				newBody, bodyDiags := formatCodeBodyWithCache(body, bodyTokens, 4, false, cfg, obj, ws, us, cb.StartOffset+bodyLineStart, scope, osym, cache)
				diags = append(diags, bodyDiags...)
				if newBody != body {
					edits = append(edits, textEdit{start: bodyLineStart, end: proc.BodyEnd, newText: newBody})
				}
			}
		}
	}

	return edits, diags
}

func appendProcedureSeparators(edits []objectfile.SpanEdit, obj *objectfile.ObjectFile, scope *diffscope.FileScope) []objectfile.SpanEdit {
	cs := obj.CodeSection()
	if cs == nil {
		return edits
	}
	original := len(edits)
	for i := 1; i < len(cs.Procedures); i++ {
		prev, next := cs.Procedures[i-1], cs.Procedures[i]
		pos, ok := procedureSeparatorPos(cs.Raw, prev, next)
		if !ok || next.BodyStart < 0 {
			continue
		}
		// A new procedure owns both gaps, even between two unchanged units.
		if scope.ProcScope(prev).Mode != diffscope.ModeFull && scope.ProcScope(next).Mode != diffscope.ModeFull {
			continue
		}
		pos += obj.Code.StartOffset
		edits = append(edits, objectfile.SpanEdit{Start: pos, End: pos, NewText: obj.LineEnding})
	}
	if len(edits) > original {
		return sortAndFilterSpanEdits(edits)
	}
	return edits
}

// Include indentation in the shared stream so offsets match the formatter.
// If BEGIN shares its line with a header, check only the body and let the
// formatter lex its wider slice independently.
func balancedBodyTokens(raw string, sliceStart, bodyStart, bodyEnd int, allowTrailingTopLevel bool) ([]cal.Token, bool) {
	return balancedBodyTokensWithCache(raw, sliceStart, bodyStart, bodyEnd, allowTrailingTopLevel, nil, nil, 0, 0)
}

// balancedBodyTokensWithCache is balancedBodyTokens reusing the unitBodyCache
// token stream for the canonical body slice when cache is non-nil. For a
// PROCEDURE header sharing the BEGIN line the returned Token slice stays nil
// (formatCodeBody lexes the wider slice itself); only the balance check uses
// cached tokens for the body part.
func balancedBodyTokensWithCache(raw string, sliceStart, bodyStart, bodyEnd int, allowTrailingTopLevel bool, cache *unitBodyCache, obj *objectfile.ObjectFile, kind unitKind, index int) ([]cal.Token, bool) {
	if sliceStart < 0 || sliceStart > bodyStart || bodyStart >= bodyEnd || bodyEnd > len(raw) {
		return nil, false
	}
	if strings.Trim(raw[sliceStart:bodyStart], " \t") != "" {
		var toks []cal.Token
		if cache != nil {
			toks = cache.tokensFor(raw[bodyStart:bodyEnd])
		} else {
			toks = cal.Lex(raw[bodyStart:bodyEnd])
		}
		return nil, hasBalancedBody(raw, bodyEnd, toks, allowTrailingTopLevel)
	}
	var toks []cal.Token
	if cache != nil && obj != nil {
		toks = cache.tokensForUnit(obj, kind, index, raw[sliceStart:bodyEnd])
	} else if cache != nil {
		toks = cache.tokensFor(raw[sliceStart:bodyEnd])
	} else {
		toks = cal.Lex(raw[sliceStart:bodyEnd])
	}
	return toks, hasBalancedBody(raw, bodyEnd, toks, allowTrailingTopLevel)
}

// hasBalancedBody reports whether the token stream is one complete
// BEGIN ... END block (only semicolons may follow its closing END) and whether
// the text after it is a valid continuation. Trailing code must be a top-level
// start when allowTrailingTopLevel is set (CODE section procedures) and nothing
// at all otherwise (triggers). Unbalanced bodies are skipped by formatting so a
// stray END cannot drag the rest of the procedure out of its block.
func hasBalancedBody(raw string, bodyEnd int, toks []cal.Token, allowTrailingTopLevel bool) bool {
	depth := 0
	closed := false
	started := false
	for i, t := range toks {
		if t.IsTrivia() || isMemberAccess(toks, i) {
			continue
		}
		if !started {
			if !t.IsWord("BEGIN") {
				return false
			}
			started = true
		}
		if closed {
			if t.Kind == cal.TokSemi {
				continue
			}
			return false
		}
		switch {
		case t.IsWord("BEGIN"), t.IsWord("CASE"), t.IsWord("REPEAT"):
			depth++
		case t.IsWord("END"), t.IsWord("UNTIL"):
			depth--
			if depth < 0 {
				return false
			}
			if depth == 0 {
				closed = true
			}
		}
	}
	if !closed {
		return false
	}

	word := codeTailWord(raw, bodyEnd)
	if word == "" {
		return true
	}
	if !allowTrailingTopLevel {
		return false
	}
	switch strings.ToUpper(word) {
	case "LOCAL", "PROCEDURE", "EVENT", "BEGIN", "[":
		return true
	}
	return false
}

// codeTailWord returns the first significant token at or after from, skipping
// whitespace, comments and semicolons. It returns "" when only trivia follows,
// the identifier text for an identifier, "[" for an attribute opener and "?" for
// any other code token. Only the leading token is scanned, so the remainder of a
// large code section is never lexed.
func codeTailWord(raw string, from int) string {
	i := from
	for i < len(raw) {
		c := raw[i]
		switch {
		case c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == ';':
			i++
		case c == '/' && i+1 < len(raw) && raw[i+1] == '/':
			for i < len(raw) && raw[i] != '\r' && raw[i] != '\n' {
				i++
			}
		case c == '{':
			depth := 0
			for i < len(raw) {
				if raw[i] == '{' {
					depth++
				} else if raw[i] == '}' {
					depth--
				}
				i++
				if depth == 0 {
					break
				}
			}
		case c == '[':
			return "["
		case c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z'):
			j := i + 1
			for j < len(raw) && (raw[j] == '_' || (raw[j] >= 'a' && raw[j] <= 'z') || (raw[j] >= 'A' && raw[j] <= 'Z') || (raw[j] >= '0' && raw[j] <= '9')) {
				j++
			}
			if j < len(raw) && raw[j] >= 0x80 {
				return "?"
			}
			return raw[i:j]
		default:
			return "?"
		}
	}
	return ""
}

func formatPartialVarDecls(raw string, vs *cal.VarSection, baseIndent int, cfg *config.Config, us *diffscope.UnitScope) []textEdit {
	var edits []textEdit
	indentSize := cfg.IndentSize()
	for _, vd := range vs.Decls {
		if !us.IsNewLocalVar(vd.Name) {
			continue
		}
		orig := raw[vd.StartOffset:vd.EndOffset]
		formatted := orig
		if cfg.IsRuleEnabled(config.RuleKeywordCasing) {
			formatted = uppercaseDeclKeywords(formatted)
		}
		if cfg.IsRuleEnabled(config.RuleSpacing) {
			text, le := splitLineEOL(formatted)
			formatted = strings.TrimRight(text, " \t") + le
		}
		if cfg.IsRuleEnabled(config.RuleIndentation) {
			text, le := splitLineEOL(formatted)
			trimmed := strings.TrimSpace(text)
			if trimmed != "" {
				formatted = strings.Repeat(" ", baseIndent+indentSize) + trimmed + le
			}
		}
		if formatted != orig {
			edits = append(edits, textEdit{start: vd.StartOffset, end: vd.EndOffset, newText: formatted})
		}
	}
	return edits
}

func formatVarSection(raw string, baseIndent int, firstLineNoIndent bool, cfg *config.Config, eol string) string {
	return formatVarSectionWithCache(raw, baseIndent, firstLineNoIndent, cfg, eol, nil)
}

func formatVarSectionWithCache(raw string, baseIndent int, firstLineNoIndent bool, cfg *config.Config, eol string, cache *unitBodyCache) string {
	cur := raw
	protected := blockCommentLineSet(cur)
	if cache != nil && strings.IndexByte(cur, '{') != -1 {
		protected = blockCommentLineSetWithCache(cur, cache)
	}
	if cfg.IsRuleEnabled(config.RuleKeywordCasing) {
		cur = uppercaseDeclKeywordsWithBodyCache(cur, cache)
	}
	if cfg.IsRuleEnabled(config.RuleSpacing) {
		lines := splitLinesKeepEOL(cur)
		for i, l := range lines {
			if protected[i] {
				continue
			}
			text, le := splitLineEOL(l)
			lines[i] = strings.TrimRight(text, " \t") + le
		}
		cur = strings.Join(lines, "")
	}
	if cfg.IsRuleEnabled(config.RuleIndentation) {
		indentSize := cfg.IndentSize()
		lines := splitLinesKeepEOL(cur)
		for i, l := range lines {
			if protected[i] {
				continue
			}
			text, le := splitLineEOL(l)
			trimmed := strings.TrimSpace(text)
			if trimmed == "" {
				lines[i] = le
				continue
			}
			if i == 0 && firstLineNoIndent {
				lines[i] = trimmed + le
				continue
			}
			if strings.EqualFold(trimmed, "VAR") {
				lines[i] = strings.Repeat(" ", baseIndent) + trimmed + le
			} else if strings.HasPrefix(trimmed, "'") {
				// Continuation line of wrapped TextConst string
				lines[i] = strings.Repeat(" ", baseIndent+indentSize*2) + trimmed + le
			} else {
				lines[i] = strings.Repeat(" ", baseIndent+indentSize) + trimmed + le
			}
		}
		cur = strings.Join(lines, "")
	}
	_ = eol
	return cur
}

func formatCodeBody(body string, baseIndent int, firstLineNoIndent bool, cfg *config.Config, obj *objectfile.ObjectFile, ws *objectfile.WorkspaceIndex, us *diffscope.UnitScope, fileBaseOffset int, scope *localScope, osym *objectSymbols) (string, []Diagnostic) {
	return formatCodeBodyWithTokens(body, nil, baseIndent, firstLineNoIndent, cfg, obj, ws, us, fileBaseOffset, scope, osym)
}

// formatCodeBodyWithTokens implements formatCodeBody. When tokens is non-nil it
// is the primary token stream lexed from body and already used by the caller's
// balance check. Any text change resets it so later passes never observe stale
// offsets.
func formatCodeBodyWithTokens(body string, tokens []cal.Token, baseIndent int, firstLineNoIndent bool, cfg *config.Config, obj *objectfile.ObjectFile, ws *objectfile.WorkspaceIndex, us *diffscope.UnitScope, fileBaseOffset int, scope *localScope, osym *objectSymbols) (string, []Diagnostic) {
	return formatCodeBodyWithCache(body, tokens, baseIndent, firstLineNoIndent, cfg, obj, ws, us, fileBaseOffset, scope, osym, nil)
}

// formatCodeBodyWithCache is formatCodeBodyWithTokens reusing the initial
// body token stream from the shared unitBodyCache when cache is non-nil and
// tokens was not supplied. The cache slice is read-only; after the first local
// body mutation (advanceBody) the helpers fall back to a private cal.Lex slice
// so stale offsets are never observed.
func formatCodeBodyWithCache(body string, tokens []cal.Token, baseIndent int, firstLineNoIndent bool, cfg *config.Config, obj *objectfile.ObjectFile, ws *objectfile.WorkspaceIndex, us *diffscope.UnitScope, fileBaseOffset int, scope *localScope, osym *objectSymbols, cache *unitBodyCache) (string, []Diagnostic) {
	cur := body
	curTokens := tokens
	bodyMutated := false
	var diags []Diagnostic
	eol := obj.LineEnding
	isPartial := us != nil && us.Mode == diffscope.ModePartial
	bodyStartLine := obj.LineOfOffset(fileBaseOffset)
	bodyLineMap := initBodyLineMap(body, bodyStartLine)

	mapBodyDiags := func(ds []Diagnostic) []Diagnostic {
		for i := range ds {
			rel := ds[i].Line - bodyStartLine + 1
			if rel >= 1 {
				ds[i].Line = lookupOrigLine(bodyLineMap, rel)
			}
		}
		return ds
	}
	advanceBody := func(next string) {
		if next == cur {
			return
		}
		bodyLineMap = remapBodyLines(cur, next, bodyLineMap)
		cur = next
		curTokens = nil
		bodyMutated = true
	}
	getTokens := func() []cal.Token {
		if curTokens == nil {
			if cache != nil && !bodyMutated {
				curTokens = cache.tokensFor(cur)
			} else {
				curTokens = cal.Lex(cur)
			}
		}
		return curTokens
	}
	activeCache := func() *unitBodyCache {
		if cache == nil || bodyMutated {
			return nil
		}
		return cache
	}

	getChanged := func(text string) map[int]bool {
		if !isPartial {
			return nil
		}
		return us.ChangedBodyLines(text)
	}

	// 0a. CAL035 (task 6.3, steps 1-2): remove standalone {...} block comments and
	// commented-out "//" code lines BEFORE empty-CASE cleanup.
	if cfg.IsRuleEnabled(config.RuleCommentedCode) {
		var next string
		var d []Diagnostic
		if strings.IndexByte(cur, '{') != -1 || strings.Contains(cur, "//") {
			next, _, d = removeCommentedCodeWithTokens(cur, getTokens(), getChanged(cur), cfg, obj, fileBaseOffset)
		} else {
			next, _, d = removeCommentedCode(cur, getChanged(cur), cfg, obj, fileBaseOffset)
		}
		diags = append(diags, mapBodyDiags(d)...)
		advanceBody(next)
	}

	// 0b. Task 6.1 (under CAL034): remove empty CASE arms/ELSE sections and fully
	// empty CASE ... END; constructs BEFORE the formatting passes.
	if cfg.IsRuleEnabled(config.RuleBlankLinesAndSemicols) {
		next, d := applyCaseCleanupWithCache(cur, getChanged(cur), obj, fileBaseOffset, activeCache())
		diags = append(diags, mapBodyDiags(d)...)
		advanceBody(next)
	}

	// 0c. CAL035 (task 6.3, step 3): remove now-empty << / >> code-marker pairs
	// AFTER both commented-code and empty-CASE cleanup, using fresh changedLines.
	if cfg.IsRuleEnabled(config.RuleCommentedCode) {
		var markerTokens []cal.Token
		if strings.Contains(cur, "//") && (strings.Contains(cur, "<<") || strings.Contains(cur, ">>")) {
			markerTokens = getTokens()
		}
		next, _, d := removeEmptyMarkerPairsDetailedWithTokens(cur, markerTokens, getChanged(cur), cfg, obj, fileBaseOffset)
		d = mapBodyDiags(d)
		for i := range d {
			if d[i].MessageKey == i18n.MsgCAL035RemovedMarkerPairs {
				if s, e := rawLineSpanInRaw(obj.Raw, d[i].Line); s >= 0 && e > s {
					d[i].Start, d[i].End = s, e
				}
			}
		}
		diags = append(diags, d...)
		advanceBody(next)
	}

	// 0d. CAL031 (task 5C): unwrap BEGIN ... END blocks that contain exactly one
	// statement in CASE arms / CASE ELSE / THEN / ELSE / DO bodies, BEFORE the
	// keyword-casing, blank-line, placement and indentation passes run.
	if cfg.IsRuleEnabled(config.RuleBeginPlacement) {
		// Populate the shared token slice when BEGIN is present so Steps 1-5
		// reuse the same tokens instead of lexing the body a second time.
		var beginTokens []cal.Token
		if containsWordFoldASCII(cur, "BEGIN") {
			beginTokens = getTokens()
		}
		next, d := removeUnnecessaryBeginEndWithTokens(cur, beginTokens, getChanged(cur), obj, fileBaseOffset)
		diags = append(diags, mapBodyDiags(d)...)
		advanceBody(next)
	}

	// 1. CAL033: Keyword casing (UPPERCASE).
	if cfg.IsRuleEnabled(config.RuleKeywordCasing) {
		next, changed := applyKeywordCasingForObjectWithTokens(cur, getTokens(), getChanged(cur), scope, osym, obj, ws)
		if changed {
			ln := firstChangedBodyFileLine(cur, next, bodyLineMap, bodyStartLine)
			advanceBody(next)
			diags = append(diags, newDiag(config.RuleKeywordCasing, SeverityInfo,
				ln, true,
				i18n.MsgCAL033UppercasedKeywords))
		}
	}

	// 2. CAL034: Duplicate semicolons & excessive blank lines.
	if cfg.IsRuleEnabled(config.RuleBlankLinesAndSemicols) {
		next, changed := applyBlankLinesAndSemicolonsWithTokens(cur, getTokens(), getChanged(cur))
		if changed {
			ln := firstChangedBodyFileLine(cur, next, bodyLineMap, bodyStartLine)
			advanceBody(next)
			diags = append(diags, newDiag(config.RuleBlankLinesAndSemicols, SeverityInfo,
				ln, true,
				i18n.MsgCAL034CleanedSemicolonsBlanks))
		}
	}

	// 3. CAL031: BEGIN placement (same line for single-line IF/WHILE/FOR/ELSE, next line directly under IF for multi-line conditions).
	maxLen := cfg.MaxLineLengthValue()
	if cfg.IsRuleEnabled(config.RuleBeginPlacement) {
		before := len(diags)
		reportSplit := func(line int, keyword string) {
			diags = append(diags, newDiag(config.RuleBeginPlacement, SeverityInfo,
				lookupOrigLine(bodyLineMap, line), true, i18n.MsgCAL031StatementAfterKeyword, keyword))
		}
		next, changed := formatPlacement(cur, getTokens(), eol, getChanged(cur), maxLen, baseIndent, cfg.IndentSize(), reportSplit)
		if changed {
			if len(diags) == before {
				ln := firstChangedBodyFileLine(cur, next, bodyLineMap, bodyStartLine)
				diags = append(diags, newDiag(config.RuleBeginPlacement, SeverityInfo,
					ln, true, i18n.MsgCAL031AdjustedBeginPlacement))
			}
			advanceBody(next)
		}
	}

	// 4. CAL032: Spacing around operators, commas, parens, brackets, trailing spaces.
	if cfg.IsRuleEnabled(config.RuleSpacing) {
		next, changed := applySpacingWithTokens(cur, getTokens(), getChanged(cur))
		if changed {
			ln := firstChangedBodyFileLine(cur, next, bodyLineMap, bodyStartLine)
			advanceBody(next)
			diags = append(diags, newDiag(config.RuleSpacing, SeverityInfo,
				ln, true,
				i18n.MsgCAL032NormalizedSpacing))
		}
	}

	// 5. CAL030: Structural indentation (full mode) or anchored Variant A indentation (partial large-function mode).
	markerRE, _ := cfg.Comments.Patterns()
	if cfg.IsRuleEnabled(config.RuleIndentation) {
		var changedMap map[int]bool
		if isPartial {
			changedMap = getChanged(cur)
		}
		next, changed := indentCodeBodyWithTokens(cur, getTokens(), baseIndent, cfg.IndentSize(), firstLineNoIndent, changedMap, markerRE)
		if changed {
			ln := firstChangedBodyFileLine(cur, next, bodyLineMap, bodyStartLine)
			advanceBody(next)
			diags = append(diags, newDiag(config.RuleIndentation, SeverityInfo,
				ln, true,
				i18n.MsgCAL030FixedCodeIndent))
		}
	}

	// 6. Tasks 4.1-4.4: multiline/overlong IN [...] formatting, line wrapping at
	// maxLineLength (default 132), final spacing/indentation pass, and warnings on
	// unsplittable lines exceeding maxLineLength.
	//
	// Order matters: an overlong single-line assignment whose RHS contains a
	// single-line IN [...] must wrap after ':=' and its logical operators FIRST,
	// keeping each condition (IN [...] included) whole. So the pre-wrap formatInLists
	// pass DEFERS exploding single-line IN [...] on assignment lines (it still
	// normalizes already-multiline lists and IF/WHILE lists), then wrapLongLines runs,
	// and a final formatInLists pass explodes any IN [...] that is still overlong on
	// its own wrapped line.
	wrappedOrFormatted := false
	wrappingEnabled := cfg.IsRuleEnabled(config.RuleIndentation) && maxLen > 0
	inListTokens := func() []cal.Token {
		if strings.IndexByte(cur, '[') == -1 {
			return nil
		}
		return getTokens()
	}
	wrapTokens := func() []cal.Token {
		if !wrappingEnabled || strings.IndexByte(cur, '{') == -1 {
			return nil
		}
		if !bodyHasLineLongerThan(cur, maxLen, codeOriginOffset(baseIndent, cfg.IndentSize())) {
			return nil
		}
		return getTokens()
	}
	if cfg.IsRuleEnabled(config.RuleBeginPlacement) || cfg.IsRuleEnabled(config.RuleIndentation) {
		next, changed := formatInListsWithTokens(cur, inListTokens(), eol, maxLen, baseIndent, cfg.IndentSize(), getChanged(cur), wrappingEnabled)
		if changed {
			ln := firstChangedBodyFileLine(cur, next, bodyLineMap, bodyStartLine)
			advanceBody(next)
			wrappedOrFormatted = true
			diags = append(diags, newDiag(config.RuleBeginPlacement, SeverityInfo,
				ln, true,
				i18n.MsgCAL031FormattedInList))
		}
	}
	if wrappingEnabled {
		next, changed := wrapLongLinesWithTokens(cur, wrapTokens(), eol, maxLen, baseIndent, cfg.IndentSize(), getChanged(cur))
		if changed {
			ln := firstChangedBodyFileLine(cur, next, bodyLineMap, bodyStartLine)
			advanceBody(next)
			wrappedOrFormatted = true
			diags = append(diags, newDiag(config.RuleIndentation, SeverityInfo,
				ln, true,
				i18n.MsgCAL030WrappedLines, maxLen))
		}
		// Re-run formatInLists now that assignments wrapped after ':=': explode any
		// IN [...] that still exceeds maxLen on its own (now non-assignment) line.
		next, changed = formatInListsWithTokens(cur, inListTokens(), eol, maxLen, baseIndent, cfg.IndentSize(), getChanged(cur), false)
		if changed {
			ln := firstChangedBodyFileLine(cur, next, bodyLineMap, bodyStartLine)
			advanceBody(next)
			wrappedOrFormatted = true
			diags = append(diags, newDiag(config.RuleBeginPlacement, SeverityInfo,
				ln, true,
				i18n.MsgCAL031FormattedInList))
		}
	}
	if wrappedOrFormatted {
		if cfg.IsRuleEnabled(config.RuleBeginPlacement) {
			if next, changed := applyBeginPlacementWithTokens(cur, getTokens(), eol, getChanged(cur), maxLen, baseIndent, cfg.IndentSize()); changed {
				advanceBody(next)
			}
		}
		if cfg.IsRuleEnabled(config.RuleSpacing) {
			if next, changed := applySpacingWithTokens(cur, getTokens(), getChanged(cur)); changed {
				advanceBody(next)
			}
		}
		if cfg.IsRuleEnabled(config.RuleIndentation) {
			var changedMap map[int]bool
			if isPartial {
				changedMap = getChanged(cur)
			}
			if next, changed := indentCodeBodyWithTokens(cur, getTokens(), baseIndent, cfg.IndentSize(), firstLineNoIndent, changedMap, markerRE); changed {
				advanceBody(next)
			}
		}
	}
	// Bugs #3 task 6: overlong-line warnings moved to the final read-only pass
	// (runOverlongLineCheck in engine.go) so [CAL030] line numbers are exact.

	return cur, diags
}

// --- CAL034: Duplicate Semicolons & Blank Lines ---

func applyBlankLinesAndSemicolons(body string, changedLines map[int]bool) (string, bool) {
	return applyBlankLinesAndSemicolonsWithTokens(body, nil, changedLines)
}

func applyBlankLinesAndSemicolonsWithTokens(body string, tokens []cal.Token, changedLines map[int]bool) (string, bool) {
	cur := body

	// 1. Collapse duplicate semicolons (e.g. ";;" or "; ;") outside strings/comments.
	if tokens == nil {
		tokens = cal.Lex(cur)
	}
	edits := duplicateSemicolonEdits(tokens, changedLines, 0)
	if len(edits) > 0 {
		cur = applyTextEdits(cur, edits)
	}

	// 2. Collapse consecutive blank lines (2+ blank lines -> 1 blank line) and,
	// per task 5B, remove blank lines immediately after a line whose last code
	// token is BEGIN and immediately before a line whose first code token is END.
	lines := splitLinesKeepEOL(cur)
	var toks []cal.Token
	if len(edits) > 0 {
		toks = cal.Lex(cur)
	} else {
		toks = tokens
	}
	var protected map[int]bool
	if strings.IndexByte(cur, '{') != -1 {
		protected = blockCommentLineSetFromTokens(toks)
	}
	firstCodeLine := make(map[int]int)
	lastCodeLine := make(map[int]int)
	for i := range toks {
		if toks[i].IsTrivia() || toks[i].Kind == cal.TokEOF {
			continue
		}
		ln := toks[i].Line
		if _, ok := firstCodeLine[ln]; !ok {
			firstCodeLine[ln] = i
		}
		lastCodeLine[ln] = i
	}
	lineEndsWithBegin := func(ln int) bool {
		idx, ok := lastCodeLine[ln]
		return ok && !isMemberAccess(toks, idx) && toks[idx].IsWord("BEGIN")
	}
	lineStartsWithEnd := func(ln int) bool {
		idx, ok := firstCodeLine[ln]
		return ok && !isMemberAccess(toks, idx) && toks[idx].IsWord("END")
	}

	var out []string
	for idx := 0; idx < len(lines); {
		text, _ := splitLineEOL(lines[idx])
		if protected[idx] || strings.TrimSpace(text) != "" {
			out = append(out, lines[idx])
			idx++
			continue
		}
		start := idx
		for idx < len(lines) {
			t2, _ := splitLineEOL(lines[idx])
			if protected[idx] || strings.TrimSpace(t2) != "" {
				break
			}
			idx++
		}
		afterBegin := start > 0 && lineEndsWithBegin(start)
		beforeEnd := idx < len(lines) && lineStartsWithEnd(idx+1)
		for j := start; j < idx; j++ {
			_, leJ := splitLineEOL(lines[j])
			switch {
			case (afterBegin || beforeEnd) && (changedLines == nil || changedLines[j+1]):
				// Boundary blank line removed entirely.
			case (afterBegin || beforeEnd) && j > start:
				// Boundary blank line protected by partial-mode gate: keep verbatim.
				out = append(out, lines[j])
			case (afterBegin || beforeEnd):
				out = append(out, leJ)
			case j == start:
				out = append(out, leJ)
			case changedLines != nil && !changedLines[j+1]:
				out = append(out, lines[j])
			}
		}
	}
	res := strings.Join(out, "")
	return res, res != body
}

// --- CAL031: Structural Line-Break & BEGIN Placement (tasks 3.1-3.4) ---

func applyBeginPlacement(body string, eol string, changedLines map[int]bool, maxLen, baseIndent, indentSize int) (string, bool) {
	return applyBeginPlacementWithTokens(body, nil, eol, changedLines, maxLen, baseIndent, indentSize)
}

func applyBeginPlacementWithTokens(body string, tokens []cal.Token, eol string, changedLines map[int]bool, maxLen, baseIndent, indentSize int) (string, bool) {
	return formatPlacement(body, tokens, eol, changedLines, maxLen, baseIndent, indentSize, nil)
}

func formatPlacement(body string, tokens []cal.Token, eol string, changedLines map[int]bool, maxLen, baseIndent, indentSize int, reportSplit func(int, string)) (string, bool) {
	if tokens == nil {
		tokens = cal.Lex(body)
	}
	caseColons, caseElses := classifyCaseTokens(tokens)
	var edits []textEdit
	splitAfter := func(idx, next int, indent, keyword string) {
		edits = append(edits, textEdit{
			start:   tokens[idx].End,
			end:     firstNonWhitespaceAfter(tokens, idx, next),
			newText: eol + indent + "  ",
		})
		if reportSplit != nil {
			reportSplit(tokens[idx].Line, keyword)
		}
	}
	pDepth, bDepth := 0, 0

	for i := 0; i < len(tokens); i++ {
		tok := tokens[i]
		if tok.IsTrivia() {
			continue
		}
		switch tok.Kind {
		case cal.TokLParen:
			pDepth++
			continue
		case cal.TokRParen:
			if pDepth > 0 {
				pDepth--
			}
			continue
		case cal.TokLBracket:
			bDepth++
			continue
		case cal.TokRBracket:
			if bDepth > 0 {
				bDepth--
			}
			continue
		}

		if isMemberAccess(tokens, i) {
			continue
		}
		if changedLines != nil && !changedLines[tok.Line] {
			continue
		}

		// Task 3.4: split multiple statements separated by ';' on one line.
		if tok.Kind == cal.TokSemi && pDepth == 0 && bDepth == 0 {
			nextIdx := cal.NextCode(tokens, i+1)
			if nextIdx != -1 && tokens[nextIdx].Kind != cal.TokSemi && !hasNewlineBetween(tokens, i, nextIdx) {
				lineIndent := leadingSpacesOfOffset(body, tok.Start)
				edits = append(edits, textEdit{
					start:   tok.End,
					end:     firstNonWhitespaceAfter(tokens, i, nextIdx),
					newText: eol + lineIndent,
				})
			}
			continue
		}

		// Task 3.2: CASE arm label ':' — move body (including BEGIN or one-liner)
		// to the next line shifted by +2 under the label.
		if tok.Kind == cal.TokColon && caseColons[i] {
			nextIdx := cal.NextCode(tokens, i+1)
			if nextIdx != -1 && !hasNewlineBetween(tokens, i, nextIdx) {
				labelIndent := leadingSpacesOfOffset(body, tok.Start)
				edits = append(edits, textEdit{
					start:   tok.End,
					end:     firstNonWhitespaceAfter(tokens, i, nextIdx),
					newText: eol + labelIndent + "  ",
				})
			}
			continue
		}

		// Task 3.1: IF ... THEN [BEGIN] and WHILE ... DO [BEGIN].
		if tok.IsWord("IF") || tok.IsWord("WHILE") {
			closerWord := "THEN"
			if tok.IsWord("WHILE") {
				closerWord = "DO"
			}
			closerIdx := findConditionCloser(tokens, i+1, closerWord)
			if closerIdx == -1 {
				continue
			}
			condLastIdx := cal.PrevCode(tokens, closerIdx-1)
			isMultilineCond := condLastIdx > i && hasNewlineBetween(tokens, i, condLastIdx)
			ifIndent := leadingSpacesOfOffset(body, tok.Start)

			nextIdx := cal.NextCode(tokens, closerIdx+1)

			if condLastIdx > i {
				hasNLBeforeCloser := hasNewlineBetween(tokens, condLastIdx, closerIdx)
				hasCommentBeforeCloser := hasCommentBetween(tokens, condLastIdx, closerIdx)
				if isMultilineCond {
					// Multiline condition: THEN / DO goes on its own line directly under IF / WHILE.
					if !hasNLBeforeCloser && !hasCommentBeforeCloser && linesBothChanged(changedLines, tokens[condLastIdx].Line, tokens[closerIdx].Line) {
						edits = append(edits, textEdit{
							start:   tokens[condLastIdx].End,
							end:     tokens[closerIdx].Start,
							newText: eol + ifIndent,
						})
					}
				} else {
					// Single-line condition: keep THEN / DO on the same line as IF / WHILE,
					// but never join when the resulting line would exceed the length limit
					// measured from the primary BEGIN + 2 (bugs-3 task 4).
					if hasNLBeforeCloser && !hasCommentBeforeCloser && linesBothChanged(changedLines, tokens[condLastIdx].Line, tokens[closerIdx].Line) &&
						joinedCondFits(body, tokens, i, condLastIdx, closerIdx, nextIdx, maxLen, baseIndent, indentSize) {
						edits = append(edits, textEdit{
							start:   tokens[condLastIdx].End,
							end:     tokens[closerIdx].Start,
							newText: " ",
						})
					}
				}
			}

			if nextIdx == -1 {
				continue
			}
			if tokens[nextIdx].IsWord("BEGIN") {
				// THEN BEGIN / DO BEGIN must always be on one line (both single-line and multiline).
				if hasNewlineBetween(tokens, closerIdx, nextIdx) && !hasCommentBetween(tokens, closerIdx, nextIdx) &&
					linesBothChanged(changedLines, tokens[closerIdx].Line, tokens[nextIdx].Line) {
					edits = append(edits, textEdit{
						start:   tokens[closerIdx].End,
						end:     tokens[nextIdx].Start,
						newText: " ",
					})
				}
			} else if !hasNewlineBetween(tokens, closerIdx, nextIdx) && linesBothChanged(changedLines, tokens[closerIdx].Line, tokens[nextIdx].Line) &&
				!(closerWord == "THEN" && tokens[nextIdx].Kind == cal.TokSemi) {
				// THEN / DO must be the last word on the line (except BEGIN and comments),
				// but ';' directly after THEN stays on the same line: IF ... THEN; (bugs-3 task 4).
				splitAfter(closerIdx, nextIdx, ifIndent, closerWord)
			}
			continue
		}

		// FOR ... DO [BEGIN]
		if tok.IsWord("FOR") {
			doIdx := findConditionCloser(tokens, i+1, "DO")
			if doIdx == -1 {
				continue
			}
			nextIdx := cal.NextCode(tokens, doIdx+1)
			if nextIdx == -1 {
				continue
			}
			forIndent := leadingSpacesOfOffset(body, tok.Start)
			if tokens[nextIdx].IsWord("BEGIN") {
				if hasNewlineBetween(tokens, doIdx, nextIdx) && !hasCommentBetween(tokens, doIdx, nextIdx) &&
					linesBothChanged(changedLines, tokens[doIdx].Line, tokens[nextIdx].Line) {
					edits = append(edits, textEdit{
						start:   tokens[doIdx].End,
						end:     tokens[nextIdx].Start,
						newText: " ",
					})
				}
			} else if !hasNewlineBetween(tokens, doIdx, nextIdx) && linesBothChanged(changedLines, tokens[doIdx].Line, tokens[nextIdx].Line) {
				splitAfter(doIdx, nextIdx, forIndent, "DO")
			}
			continue
		}

		// Task 3.1 & 3.2: ELSE handling (IF-owned ELSE vs CASE-owned ELSE).
		if tok.IsWord("ELSE") {
			elseIndent := leadingSpacesOfOffset(body, tok.Start)
			// If ELSE is glued after a statement on the same line (not END and not ';'),
			// move ELSE to its own line first (e.g. "IF C THEN A() ELSE B();").
			prevIdx := cal.PrevCode(tokens, i-1)
			if prevIdx != -1 && !tokens[prevIdx].IsWord("END") && tokens[prevIdx].Kind != cal.TokSemi && !hasNewlineBetween(tokens, prevIdx, i) {
				edits = append(edits, textEdit{
					start:   tokens[prevIdx].End,
					end:     tok.Start,
					newText: eol + elseIndent,
				})
			}

			nextIdx := cal.NextCode(tokens, i+1)
			if nextIdx == -1 {
				continue
			}
			if caseElses[i] {
				// Task 3.2: inside CASE, BEGIN and single statements after ELSE go on the next line (+2).
				if !hasNewlineBetween(tokens, i, nextIdx) && tokens[nextIdx].Kind != cal.TokSemi {
					splitAfter(i, nextIdx, elseIndent, "ELSE")
				}
			} else if tokens[nextIdx].IsWord("BEGIN") {
				// IF ... ELSE BEGIN stays on one line.
				if hasNewlineBetween(tokens, i, nextIdx) && !hasCommentBetween(tokens, i, nextIdx) &&
					linesBothChanged(changedLines, tok.Line, tokens[nextIdx].Line) {
					edits = append(edits, textEdit{
						start:   tok.End,
						end:     tokens[nextIdx].Start,
						newText: " ",
					})
				}
			} else if !hasNewlineBetween(tokens, i, nextIdx) {
				// Task 3.1: ELSE IF, END ELSE IF, and ELSE <stmt> move the body to the next line (+2).
				splitAfter(i, nextIdx, elseIndent, "ELSE")
			}
			continue
		}

		// Task 3.3: REPEAT always starts on its own line (and its body starts on the next line).
		if tok.IsWord("REPEAT") {
			repIndent := leadingSpacesOfOffset(body, tok.Start)
			prevIdx := cal.PrevCode(tokens, i-1)
			if prevIdx != -1 && !hasNewlineBetween(tokens, prevIdx, i) {
				alreadySplit := tokens[prevIdx].IsWord("THEN") || tokens[prevIdx].IsWord("DO") ||
					tokens[prevIdx].IsWord("ELSE") || tokens[prevIdx].IsWord("BEGIN") ||
					tokens[prevIdx].Kind == cal.TokSemi || caseColons[prevIdx]
				if !alreadySplit {
					edits = append(edits, textEdit{
						start:   tokens[prevIdx].End,
						end:     firstNonWhitespaceAfter(tokens, prevIdx, i),
						newText: eol + repIndent + "  ",
					})
				}
			}
			nextIdx := cal.NextCode(tokens, i+1)
			if nextIdx != -1 && !hasNewlineBetween(tokens, i, nextIdx) {
				edits = append(edits, textEdit{
					start:   tok.End,
					end:     firstNonWhitespaceAfter(tokens, i, nextIdx),
					newText: eol + repIndent + "  ",
				})
			}
			continue
		}

		// ASSERTERROR BEGIN stays on one line (matching THEN/DO/ELSE BEGIN).
		if tok.IsWord("ASSERTERROR") {
			nextIdx := cal.NextCode(tokens, i+1)
			if nextIdx != -1 && tokens[nextIdx].IsWord("BEGIN") &&
				hasNewlineBetween(tokens, i, nextIdx) && !hasCommentBetween(tokens, i, nextIdx) &&
				linesBothChanged(changedLines, tok.Line, tokens[nextIdx].Line) {
				edits = append(edits, textEdit{
					start:   tok.End,
					end:     tokens[nextIdx].Start,
					newText: " ",
				})
			}
			continue
		}

		// BEGIN must not be followed by statements on the same line (except empty "BEGIN END").
		if tok.IsWord("BEGIN") {
			nextIdx := cal.NextCode(tokens, i+1)
			if nextIdx != -1 && !tokens[nextIdx].IsWord("END") && !hasNewlineBetween(tokens, i, nextIdx) {
				beginIndent := leadingSpacesOfOffset(body, tok.Start)
				edits = append(edits, textEdit{
					start:   tok.End,
					end:     firstNonWhitespaceAfter(tokens, i, nextIdx),
					newText: eol + beginIndent + "  ",
				})
			}
			continue
		}

		// END must start on its own line (except empty single-line "BEGIN END").
		if tok.IsWord("END") {
			prevIdx := cal.PrevCode(tokens, i-1)
			if prevIdx != -1 && !hasNewlineBetween(tokens, prevIdx, i) {
				alreadySplit := tokens[prevIdx].IsWord("BEGIN") || tokens[prevIdx].Kind == cal.TokSemi ||
					tokens[prevIdx].IsWord("THEN") || tokens[prevIdx].IsWord("DO") ||
					tokens[prevIdx].IsWord("ELSE") || tokens[prevIdx].IsWord("REPEAT") || caseColons[prevIdx]
				if !alreadySplit {
					lineIndent := leadingSpacesOfOffset(body, tok.Start)
					edits = append(edits, textEdit{
						start:   tokens[prevIdx].End,
						end:     firstNonWhitespaceAfter(tokens, prevIdx, i),
						newText: eol + lineIndent,
					})
				}
			}
			continue
		}
	}

	if len(edits) == 0 {
		return body, false
	}
	return applyTextEdits(body, edits), true
}

// joinedCondFits reports whether pulling THEN / DO (plus a BEGIN that the closer-line
// join below would pull onto the same line) back onto the single-line IF / WHILE
// condition keeps the resulting line within maxLen runes measured from the primary
// BEGIN + 2 (bugs-3 task 4). maxLen <= 0 disables the length guard.
func joinedCondFits(body string, tokens []cal.Token, ifIdx, condLastIdx, closerIdx, nextIdx int, maxLen, baseIndent, indentSize int) bool {
	if maxLen <= 0 {
		return true
	}
	codeOrigin := codeOriginOffset(baseIndent, indentSize)
	lineStart := lineStartPos(body, tokens[ifIdx].Start)
	closerLineEnd := lineEndPos(body, tokens[closerIdx].Start)
	closerTail, _ := splitLineEOL(body[tokens[closerIdx].Start:closerLineEnd])
	preview := body[lineStart:tokens[condLastIdx].End] + " " + closerTail
	if nextIdx != -1 && tokens[nextIdx].IsWord("BEGIN") &&
		hasNewlineBetween(tokens, closerIdx, nextIdx) && !hasCommentBetween(tokens, closerIdx, nextIdx) {
		preview += " BEGIN"
	}
	return codeBlockRuneLen(preview, codeOrigin) <= maxLen
}
