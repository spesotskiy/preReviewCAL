package rules

import (
	"regexp"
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
	var spanEdits []objectfile.SpanEdit
	var diags []Diagnostic

	var cs *cal.CodeSection
	if obj.Code != nil {
		cs = obj.CodeSection()
	}
	osym := buildObjectSymbols(obj, cs)

	// Embedded triggers: emit separate SpanEdits for the local VAR section and body.
	for _, tr := range obj.Triggers {
		us := fscope.TriggerScope(tr)
		if us.Mode == diffscope.ModeSkip {
			continue
		}
		edits, d := formatTrigger(tr, cfg, obj, ws, us, osym)
		diags = append(diags, d...)
		spanEdits = append(spanEdits, textEditsToSpanEdits(tr.Raw, tr.StartOffset, edits)...)
	}

	// CODE section: emit per-part SpanEdits localized to edited procedures/var sections.
	if obj.Code != nil {
		edits, d := formatCodeSection(obj.Code, cfg, obj, ws, fscope, cs, osym)
		diags = append(diags, d...)
		spanEdits = append(spanEdits, textEditsToSpanEdits(obj.Code.Raw, obj.Code.StartOffset, edits)...)
	}

	return sortAndFilterSpanEdits(spanEdits), diags
}

func formatTrigger(tr objectfile.TriggerBlock, cfg *config.Config, obj *objectfile.ObjectFile, ws *objectfile.WorkspaceIndex, us *diffscope.UnitScope, osym *objectSymbols) ([]textEdit, []Diagnostic) {
	cur := tr.Raw
	var diags []Diagnostic
	eol := obj.LineEnding

	td := obj.ParseTrigger(tr)
	if td.BodyStart < 0 || td.BodyEnd <= td.BodyStart {
		return nil, nil
	}
	scope := buildLocalScope(nil, nil, td.LocalVars, osym)

	var edits []textEdit

	// Format local VAR section (in ModePartial, only format newly added local var declarations).
	if td.LocalVars != nil {
		if us.Mode == diffscope.ModeFull {
			varRaw := cur[td.LocalVars.StartOffset:td.LocalVars.EndOffset]
			newVar := formatVarSection(varRaw, tr.BaseIndent, true, cfg, eol)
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
	bodyTokens, balanced := balancedBodyTokens(cur, bodySliceStart, td.BodyStart, td.BodyEnd, false)
	if balanced && !strings.EqualFold(codeTailWord(obj.Raw, tr.EndOffset), "END") {
		body := cur[bodySliceStart:td.BodyEnd]
		newBody, bodyDiags := formatCodeBodyWithTokens(body, bodyTokens, tr.BaseIndent, bodyFirstLineNoIndent, cfg, obj, ws, us, tr.StartOffset+bodySliceStart, scope, osym)
		diags = append(diags, bodyDiags...)
		if newBody != body {
			edits = append(edits, textEdit{start: bodySliceStart, end: td.BodyEnd, newText: newBody})
		}
	}

	return edits, diags
}

func formatCodeSection(cb *objectfile.CodeBlock, cfg *config.Config, obj *objectfile.ObjectFile, ws *objectfile.WorkspaceIndex, fscope *diffscope.FileScope, cs *cal.CodeSection, osym *objectSymbols) ([]textEdit, []Diagnostic) {
	var edits []textEdit
	var diags []Diagnostic
	eol := obj.LineEnding

	// Global VAR section (only reformat in full-file mode; in diff mode don't reindent untouched old globals).
	if cs.GlobalVars != nil && (fscope == nil || !fscope.Enabled) {
		varRaw := cb.Raw[cs.GlobalVars.StartOffset:cs.GlobalVars.EndOffset]
		newVar := formatVarSection(varRaw, 4, false, cfg, eol)
		if newVar != varRaw {
			edits = append(edits, textEdit{start: cs.GlobalVars.StartOffset, end: cs.GlobalVars.EndOffset, newText: newVar})
			diags = append(diags, newDiag(config.RuleIndentation, SeverityInfo,
				obj.LineOfOffset(cb.StartOffset+cs.GlobalVars.StartOffset), true,
				i18n.MsgCAL030FormattedGlobalVar))
		}
	}

	for _, proc := range cs.Procedures {
		us := fscope.ProcScope(proc)
		if us.Mode == diffscope.ModeSkip {
			continue
		}

		// Procedure header keyword casing (CAL033) - only in ModeFull.
		if us.Mode == diffscope.ModeFull && cfg.IsRuleEnabled(config.RuleKeywordCasing) && proc.HeaderEnd > proc.HeaderStart {
			hdr := cb.Raw[proc.HeaderStart:proc.HeaderEnd]
			newHdr := uppercaseDeclKeywords(hdr)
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
				newVar := formatVarSection(varRaw, 4, false, cfg, eol)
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
			bodyTokens, balanced := balancedBodyTokens(cb.Raw, bodyLineStart, proc.BodyStart, proc.BodyEnd, true)
			if balanced {
				scope := buildLocalScope(proc.Params, proc.ReturnVar, proc.LocalVars, osym)
				body := cb.Raw[bodyLineStart:proc.BodyEnd]
				newBody, bodyDiags := formatCodeBodyWithTokens(body, bodyTokens, 4, false, cfg, obj, ws, us, cb.StartOffset+bodyLineStart, scope, osym)
				diags = append(diags, bodyDiags...)
				if newBody != body {
					edits = append(edits, textEdit{start: bodyLineStart, end: proc.BodyEnd, newText: newBody})
				}
			}
		}
	}

	return edits, diags
}

// procedureSeparatorPos returns the end of the END; line when the next
// declaration (including its attributes) starts on the very next line.
// Insert before the line break so edits to either neighbour stay disjoint.
func procedureSeparatorPos(raw string, prev, next *cal.ProcDecl) (int, bool) {
	if prev.BodyEnd <= 0 || prev.EndOffset != next.StartOffset || raw[prev.BodyEnd-1] != ';' {
		return 0, false
	}
	pos := lineTextEnd(raw, prev.BodyEnd)
	// A block comment may span the line break after END;.
	tail := strings.TrimSpace(raw[prev.BodyEnd:pos])
	return pos, tail == "" || strings.HasPrefix(tail, "//")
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
	if sliceStart < 0 || sliceStart > bodyStart || bodyStart >= bodyEnd || bodyEnd > len(raw) {
		return nil, false
	}
	if strings.Trim(raw[sliceStart:bodyStart], " \t") != "" {
		return nil, hasBalancedBody(raw, bodyEnd, cal.Lex(raw[bodyStart:bodyEnd]), allowTrailingTopLevel)
	}
	toks := cal.Lex(raw[sliceStart:bodyEnd])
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
	cur := raw
	protected := blockCommentLineSet(cur)
	if cfg.IsRuleEnabled(config.RuleKeywordCasing) {
		cur = uppercaseDeclKeywords(cur)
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
	cur := body
	curTokens := tokens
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
	}
	getTokens := func() []cal.Token {
		if curTokens == nil {
			curTokens = cal.Lex(cur)
		}
		return curTokens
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
		next, d := applyCaseCleanup(cur, getChanged(cur), obj, fileBaseOffset)
		diags = append(diags, mapBodyDiags(d)...)
		advanceBody(next)
	}

	// 0c. CAL035 (task 6.3, step 3): remove now-empty << / >> code-marker pairs
	// AFTER both commented-code and empty-CASE cleanup, using fresh changedLines.
	if cfg.IsRuleEnabled(config.RuleCommentedCode) {
		next, d := removeEmptyMarkerPairs(cur, getChanged(cur), cfg, obj, fileBaseOffset)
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
		// Tokens are only consulted for block-comment protection when '{' is present.
		var spacingTokens []cal.Token
		if strings.IndexByte(cur, '{') != -1 {
			spacingTokens = getTokens()
		}
		next, changed := applySpacingWithTokens(cur, spacingTokens, getChanged(cur))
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
		var indentTokens []cal.Token
		if strings.IndexByte(cur, '{') != -1 {
			indentTokens = getTokens()
		}
		next, changed := indentCodeBodyWithTokens(cur, indentTokens, baseIndent, cfg.IndentSize(), firstLineNoIndent, changedMap, markerRE)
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
	if cfg.IsRuleEnabled(config.RuleBeginPlacement) || cfg.IsRuleEnabled(config.RuleIndentation) {
		next, changed := formatInLists(cur, eol, maxLen, baseIndent, cfg.IndentSize(), getChanged(cur), wrappingEnabled)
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
		next, changed := wrapLongLines(cur, eol, maxLen, baseIndent, cfg.IndentSize(), getChanged(cur))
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
		next, changed = formatInLists(cur, eol, maxLen, baseIndent, cfg.IndentSize(), getChanged(cur), false)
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
			var spacingTokens []cal.Token
			if strings.IndexByte(cur, '{') != -1 {
				spacingTokens = getTokens()
			}
			if next, changed := applySpacingWithTokens(cur, spacingTokens, getChanged(cur)); changed {
				advanceBody(next)
			}
		}
		if cfg.IsRuleEnabled(config.RuleIndentation) {
			var changedMap map[int]bool
			if isPartial {
				changedMap = getChanged(cur)
			}
			var indentTokens []cal.Token
			if strings.IndexByte(cur, '{') != -1 {
				indentTokens = getTokens()
			}
			if next, changed := indentCodeBodyWithTokens(cur, indentTokens, baseIndent, cfg.IndentSize(), firstLineNoIndent, changedMap, markerRE); changed {
				advanceBody(next)
			}
		}
	}
	// Bugs #3 task 6: overlong-line warnings moved to the final read-only pass
	// (runOverlongLineCheck in engine.go) so [CAL030] line numbers are exact.

	return cur, diags
}

// --- CAL033: Keyword Casing ---

var pascalCaseBuiltinObjects = map[string]bool{
	"REC":         true,
	"XREC":        true,
	"CURRPAGE":    true,
	"CURRREPORT":  true,
	"CURRXMLPORT": true,
	"DATABASE":    true,
	"SYSTEM":      true,
	"DEBUGGER":    true,
	"NAVAPP":      true,
	"PRODUCTNAME": true,
	"SESSION":     true,
}

func applyKeywordCasing(body string, changedLines map[int]bool, scope *localScope, osym *objectSymbols, ws *objectfile.WorkspaceIndex) (string, bool) {
	return applyKeywordCasingForObject(body, changedLines, scope, osym, nil, ws)
}

func applyKeywordCasingForObject(body string, changedLines map[int]bool, scope *localScope, osym *objectSymbols, obj *objectfile.ObjectFile, ws *objectfile.WorkspaceIndex) (string, bool) {
	return applyKeywordCasingForObjectWithTokens(body, nil, changedLines, scope, osym, obj, ws)
}

func applyKeywordCasingForObjectWithTokens(body string, tokens []cal.Token, changedLines map[int]bool, scope *localScope, osym *objectSymbols, obj *objectfile.ObjectFile, ws *objectfile.WorkspaceIndex) (string, bool) {
	if tokens == nil {
		tokens = cal.Lex(body)
	}
	var edits []textEdit
	for i, tok := range tokens {
		if tok.Kind != cal.TokIdent {
			continue
		}
		if changedLines != nil && !changedLines[tok.Line] {
			continue
		}
		prev := cal.PrevCode(tokens, i-1)
		next := cal.NextCode(tokens, i+1)

		if prev != -1 && tokens[prev].Kind == cal.TokScope {
			continue
		}
		if prev != -1 && tokens[prev].Kind == cal.TokDot {
			// DotNet/Automation/OCX members are case-sensitive: never touch them (task 1.2).
			recvIdx := cal.PrevCode(tokens, prev-1)
			if isInteropVarDecl(chainRootVar(tokens, recvIdx, scope)) {
				continue
			}
			// Uppercase built-in method calls only when the receiver type actually
			// owns that method; user procedures with builtin-like names (e.g. a
			// Codeunit's Count or a Table's Update) must stay untouched (bugs #3 task 1).
			if next != -1 && tokens[next].Kind == cal.TokLParen {
				if baseType, subtypeID, ok := directReceiverInfo(tokens, recvIdx, scope, osym); ok {
					customProc := false
					if schema := lookupObjectSchema(obj, ws, baseType, subtypeID); schema != nil && schema.HasProc(tok.Text) {
						customProc = true
					}
					if !customProc && cal.IsBuiltinMethodForType(baseType, tok.Text) {
						upper := strings.ToUpper(tok.Text)
						if tok.Text != upper {
							edits = append(edits, textEdit{start: tok.Start, end: tok.End, newText: upper})
						}
					}
				}
			}
			continue
		}

		upper := strings.ToUpper(tok.Text)
		if cal.IsStatementKeyword(tok.Text) {
			if tok.Text != upper {
				edits = append(edits, textEdit{start: tok.Start, end: tok.End, newText: upper})
			}
			continue
		}
		// Task 1.5: the left side of ':='/'+='/'-='/'*='/'/=' is an assignment
		// target, never a builtin call reference; do not uppercase it.
		if next != -1 {
			switch tokens[next].Kind {
			case cal.TokAssign, cal.TokPlusAssign, cal.TokMinusAssign, cal.TokMulAssign, cal.TokDivAssign:
				continue
			}
		}
		// Task 1.5 (review fix 7): never uppercase declared variables/parameters/
		// Return Value, own-table fields, object procedures or DataItems
		// (e.g. field "Time"/UserID on the current Table must stay as declared).
		if scope.knownNameAt(tokens, i) {
			continue
		}
		if !pascalCaseBuiltinObjects[upper] && cal.IsGlobalBuiltin(tok.Text) {
			if (next != -1 && tokens[next].Kind == cal.TokLParen) || cal.IsZeroArgGlobalBuiltin(tok.Text) {
				if tok.Text != upper {
					edits = append(edits, textEdit{start: tok.Start, end: tok.End, newText: upper})
				}
			}
		}
	}
	if len(edits) == 0 {
		return body, false
	}
	return applyTextEdits(body, edits), true
}

func uppercaseDeclKeywords(src string) string {
	tokens := cal.Lex(src)
	var edits []textEdit
	for i, tok := range tokens {
		if tok.Kind != cal.TokIdent {
			continue
		}
		if isMemberAccess(tokens, i) {
			continue
		}
		// Only uppercase declaration keywords when they appear in keyword positions (not variable/proc names before '@').
		next := cal.NextCode(tokens, i+1)
		if next != -1 && tokens[next].Kind == cal.TokAt {
			continue
		}
		if cal.IsDeclKeyword(tok.Text) {
			upper := strings.ToUpper(tok.Text)
			if tok.Text != upper {
				edits = append(edits, textEdit{start: tok.Start, end: tok.End, newText: upper})
			}
		}
	}
	return applyTextEdits(src, edits)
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
	var edits []textEdit
	for i := 0; i < len(tokens); i++ {
		if tokens[i].Kind != cal.TokSemi {
			continue
		}
		if changedLines != nil && !changedLines[tokens[i].Line] {
			continue
		}
		next := cal.NextCode(tokens, i+1)
		if next != -1 && tokens[next].Kind == cal.TokSemi {
			if changedLines != nil && !changedLines[tokens[next].Line] {
				continue
			}
			// Check no comment between i and next.
			hasComment := false
			for k := i + 1; k < next; k++ {
				if tokens[k].IsComment() {
					hasComment = true
					break
				}
			}
			if !hasComment {
				edits = append(edits, textEdit{start: tokens[i].End, end: tokens[next].End, newText: ""})
			}
		}
	}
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

type caseScanKind int

const (
	scanBlock caseScanKind = iota
	scanCase
)

type caseScanFrame struct {
	kind    caseScanKind
	seenOf  bool
	inElse  bool
	ifDepth int
}

// classifyCaseTokens identifies CASE arm label ':' tokens and CASE-owned ELSE
// tokens (distinguishing them from IF-owned ELSE tokens inside CASE arms).
func classifyCaseTokens(tokens []cal.Token) (caseColons map[int]bool, caseElses map[int]bool) {
	caseColons = make(map[int]bool)
	caseElses = make(map[int]bool)
	var stack []caseScanFrame
	pDepth, bDepth := 0, 0

	for i, tok := range tokens {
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
		if pDepth != 0 || bDepth != 0 {
			continue
		}

		if !isMemberAccess(tokens, i) {
			switch {
			case tok.IsWord("CASE"):
				stack = append(stack, caseScanFrame{kind: scanCase})
				continue
			case tok.IsWord("OF"):
				if len(stack) > 0 && stack[len(stack)-1].kind == scanCase && !stack[len(stack)-1].seenOf {
					stack[len(stack)-1].seenOf = true
				}
				continue
			case tok.IsWord("BEGIN") || tok.IsWord("REPEAT"):
				stack = append(stack, caseScanFrame{kind: scanBlock})
				continue
			case tok.IsWord("UNTIL"):
				if len(stack) > 0 && stack[len(stack)-1].kind == scanBlock {
					stack = stack[:len(stack)-1]
				}
				continue
			case tok.IsWord("END"):
				if len(stack) > 0 {
					stack = stack[:len(stack)-1]
				}
				continue
			}
		}

		if len(stack) == 0 || stack[len(stack)-1].kind != scanCase || !stack[len(stack)-1].seenOf {
			continue
		}
		top := &stack[len(stack)-1]
		if !isMemberAccess(tokens, i) && tok.IsWord("IF") {
			if !top.inElse {
				top.ifDepth++
			}
			continue
		}
		if !isMemberAccess(tokens, i) && tok.IsWord("ELSE") {
			if top.inElse {
				continue
			}
			if top.ifDepth > 0 {
				top.ifDepth--
				continue
			}
			caseElses[i] = true
			top.inElse = true
			top.ifDepth = 0
			continue
		}
		if tok.Kind == cal.TokColon {
			if !top.inElse {
				caseColons[i] = true
				top.ifDepth = 0
			}
			continue
		}
		if tok.Kind == cal.TokSemi {
			top.ifDepth = 0
		}
	}
	return caseColons, caseElses
}

// firstNonWhitespaceAfter returns the byte offset of the first non-whitespace
// token after tokIdx on the same line (preserving any inline {...} comment
// attached to the following code token), or tokens[nextIdx].Start.
func firstNonWhitespaceAfter(tokens []cal.Token, tokIdx, nextIdx int) int {
	for k := tokIdx + 1; k < nextIdx; k++ {
		if tokens[k].Kind != cal.TokWhitespace {
			return tokens[k].Start
		}
	}
	return tokens[nextIdx].Start
}

func linesBothChanged(changedLines map[int]bool, lineA, lineB int) bool {
	if changedLines == nil {
		return true
	}
	return changedLines[lineA] && changedLines[lineB]
}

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

func findConditionCloser(tokens []cal.Token, start int, word string) int {
	pDepth := 0
	bDepth := 0
	for i := start; i < len(tokens); i++ {
		tok := tokens[i]
		if tok.IsTrivia() {
			continue
		}
		switch tok.Kind {
		case cal.TokLParen:
			pDepth++
		case cal.TokRParen:
			if pDepth > 0 {
				pDepth--
			}
		case cal.TokLBracket:
			bDepth++
		case cal.TokRBracket:
			if bDepth > 0 {
				bDepth--
			}
		case cal.TokSemi:
			if pDepth == 0 && bDepth == 0 {
				return -1
			}
		}
		if pDepth == 0 && bDepth == 0 && tok.IsWord(word) && !isMemberAccess(tokens, i) {
			return i
		}
	}
	return -1
}

func hasNewlineBetween(tokens []cal.Token, a, b int) bool {
	for i := a + 1; i < b; i++ {
		if tokens[i].Kind == cal.TokNewline {
			return true
		}
	}
	return false
}

func hasCommentBetween(tokens []cal.Token, a, b int) bool {
	for i := a + 1; i < b; i++ {
		if tokens[i].IsComment() {
			return true
		}
	}
	return false
}

func leadingSpacesOfOffset(s string, offset int) string {
	ls := lineStartPos(s, offset)
	i := ls
	for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	return s[ls:i]
}

// --- CAL032: Spacing ---

func applySpacing(body string, changedLines map[int]bool) (string, bool) {
	return applySpacingWithTokens(body, nil, changedLines)
}

func applySpacingWithTokens(body string, tokens []cal.Token, changedLines map[int]bool) (string, bool) {
	lines := splitLinesKeepEOL(body)
	var protected map[int]bool
	if strings.IndexByte(body, '{') != -1 {
		if tokens != nil {
			protected = blockCommentLineSetFromTokens(tokens)
		} else {
			protected = blockCommentLineSet(body)
		}
	}
	var out []string
	changed := false

	for idx, line := range lines {
		if protected[idx] {
			// Never re-space content inside {...} block comments (task 6.3).
			out = append(out, line)
			continue
		}
		if changedLines != nil && !changedLines[idx+1] {
			out = append(out, line)
			continue
		}
		text, le := splitLineEOL(line)
		formatted := formatLineSpacing(text)
		if formatted != text {
			changed = true
		}
		out = append(out, formatted+le)
	}
	return strings.Join(out, ""), changed
}

func formatLineSpacing(line string) string {
	// Keep leading indentation untouched (CAL030 owns indentation).
	leadEnd := 0
	for leadEnd < len(line) && (line[leadEnd] == ' ' || line[leadEnd] == '\t') {
		leadEnd++
	}
	lead := line[:leadEnd]
	rest := strings.TrimRight(line[leadEnd:], " \t")
	if rest == "" {
		return ""
	}

	tokens := cal.Lex(rest)
	// Strip pure whitespace tokens; keep comments and code tokens.
	var items []cal.Token
	for _, t := range tokens {
		if t.Kind == cal.TokWhitespace || t.Kind == cal.TokNewline {
			continue
		}
		items = append(items, t)
	}
	if len(items) == 0 {
		return ""
	}

	var b strings.Builder
	b.WriteString(lead)
	for i, tok := range items {
		if i > 0 {
			prev := items[i-1]
			var prevPrev *cal.Token
			if i >= 2 {
				prevPrev = &items[i-2]
			}
			if needsSpaceBetween(prevPrev, prev, tok) {
				b.WriteByte(' ')
			}
		}
		b.WriteString(tok.Text)
	}
	return b.String()
}

func needsSpaceBetween(prevPrev *cal.Token, prev, curr cal.Token) bool {
	// Task 5 (CAL032): for inline block comments {...}, do NOT insert a space
	// before closing brackets/delimiters (), ], ,, ; or after opening brackets (, [.
	if prev.Kind == cal.TokBlockComment {
		switch curr.Kind {
		case cal.TokComma, cal.TokSemi, cal.TokRParen, cal.TokRBracket:
			return false
		}
	}
	if curr.Kind == cal.TokBlockComment {
		switch prev.Kind {
		case cal.TokLParen, cal.TokLBracket:
			return false
		}
	}

	// Keep a space before/after comments in all other positions.
	if prev.IsComment() || curr.IsComment() {
		return true
	}

	// Never space before: , ; ) ] . .. ::
	switch curr.Kind {
	case cal.TokComma, cal.TokSemi, cal.TokRParen, cal.TokRBracket, cal.TokDot, cal.TokRange, cal.TokScope, cal.TokColon:
		return false
	}

	// Never space after: ( [ . .. ::
	switch prev.Kind {
	case cal.TokLParen, cal.TokLBracket, cal.TokDot, cal.TokRange, cal.TokScope:
		return false
	}

	// Unary + or -: no space between unary sign and its operand!
	if (prev.Kind == cal.TokMinus || prev.Kind == cal.TokPlus) && isUnarySign(prevPrev) {
		return false
	}

	// Before '(': no space for function calls or EXIT(...), space after keywords/operators.
	if curr.Kind == cal.TokLParen {
		if prev.Kind == cal.TokQuotedIdent || prev.Kind == cal.TokRBracket || prev.Kind == cal.TokRParen {
			return false
		}
		if prev.Kind == cal.TokIdent {
			if prev.IsWord("EXIT") || !cal.IsStatementKeyword(prev.Text) {
				return false
			}
			return true
		}
		if prev.Kind == cal.TokComma || isBinaryOpToken(prev.Kind) {
			return true
		}
		return false
	}

	// Before '[': no space for indexing Arr[1], space after IN / ARRAY / operators / keywords.
	if curr.Kind == cal.TokLBracket {
		if prev.Kind == cal.TokIdent && (prev.IsWord("IN") || prev.IsWord("ARRAY") || cal.IsStatementKeyword(prev.Text)) {
			return true
		}
		if isBinaryOpToken(prev.Kind) || prev.Kind == cal.TokComma {
			return true
		}
		return false
	}

	// Space after comma or colon (e.g. CASE label "1: DoOne();")
	if prev.Kind == cal.TokComma || prev.Kind == cal.TokColon {
		return true
	}

	// Space around binary operators (including :=, =, <>, +, -, *, /, etc.)
	if isBinaryOpToken(prev.Kind) || isBinaryOpToken(curr.Kind) {
		return true
	}

	// Space between adjacent words/numbers/strings/closing parens.
	return true
}

func isUnarySign(beforeSign *cal.Token) bool {
	if beforeSign == nil {
		return true
	}
	switch beforeSign.Kind {
	case cal.TokLParen, cal.TokLBracket, cal.TokComma, cal.TokRange, cal.TokColon,
		cal.TokAssign, cal.TokPlusAssign, cal.TokMinusAssign, cal.TokMulAssign, cal.TokDivAssign,
		cal.TokEQ, cal.TokNE, cal.TokLT, cal.TokLE, cal.TokGT, cal.TokGE,
		cal.TokPlus, cal.TokMinus, cal.TokStar, cal.TokSlash:
		return true
	case cal.TokIdent:
		return cal.IsStatementKeyword(beforeSign.Text) && !beforeSign.IsWord("TRUE") && !beforeSign.IsWord("FALSE")
	}
	return false
}

func isBinaryOpToken(k cal.TokenKind) bool {
	switch k {
	case cal.TokAssign, cal.TokPlusAssign, cal.TokMinusAssign, cal.TokMulAssign, cal.TokDivAssign,
		cal.TokEQ, cal.TokNE, cal.TokLT, cal.TokLE, cal.TokGT, cal.TokGE,
		cal.TokPlus, cal.TokMinus, cal.TokStar, cal.TokSlash:
		return true
	}
	return false
}

// --- CAL030: Structural Indentation ---

type indentFrameKind int

const (
	frameBegin indentFrameKind = iota
	frameRepeat
	frameCase
	frameSingleStmt
	frameMultilineCond
	frameParenCont
	frameBracketCont
	frameAssignCont
)

type indentFrame struct {
	kind             indentFrameKind
	indent           int
	bodyIndent       int
	openDepth        int
	fromMultilineIf  bool
	fromCaseArm      bool
	fromElseOpener   bool
	caseHasActiveArm bool
	caseInElse       bool
	afterIn          bool
	// afterInBase records the indent of the line that ended with IN so the
	// following '[' aligns at afterInBase + indentSize (matching formatInLists)
	// even when IN sits on a continuation line rather than on the IF/WHILE line.
	afterInBase int
	// fromChangedOpener marks a body frame opened by a changed line in partial
	// mode (or a multiline-condition frame whose opening line was changed), so
	// its untouched children can be lazily re-indented only when the new wrapper
	// actually left them under-indented.
	fromChangedOpener bool
	// reindentChildren is set lazily once an unchanged child of a changed opener
	// is found under-indented; it then re-indents untouched lines until the frame
	// is popped from the stack.
	reindentChildren bool
	// isRootBody marks the outermost BEGIN of a body starting with BEGIN. It only
	// closes on the body's last code line, so stray inner END lines cannot pull
	// the rest of the body left of BEGIN + indentSize.
	isRootBody bool
}

type markerIndentEntry struct {
	tag    string
	indent int
}

// applyAnchoredIndentation implements Variant A indentation for large existing functions (ModePartial):
// untouched old lines stay verbatim while maintaining a full block-context stack (BEGIN/END, CASE/END,
// REPEAT/UNTIL, multiline conditions, single-statement openers, and paired << / >> code markers) so
// changed lines anchor accurately without leaking outer ELSE/THEN or misindented END lines.
func applyAnchoredIndentation(body string, baseIndent int, indentSize int, firstLineNoIndent bool, changedLines map[int]bool) (string, bool) {
	return indentCodeBody(body, baseIndent, indentSize, firstLineNoIndent, changedLines, defaultCodeMarkerRE)
}

func countLeadingSpaces(line string) int {
	n := 0
	for n < len(line) && line[n] == ' ' {
		n++
	}
	return n
}

func applyIndentation(body string, baseIndent int, indentSize int, firstLineNoIndent bool) (string, bool) {
	return indentCodeBody(body, baseIndent, indentSize, firstLineNoIndent, nil, defaultCodeMarkerRE)
}

// enclosingCaseUnderSingleStmts returns the index of the nearest enclosing frameCase
// if every frame above it is a frameSingleStmt (or it is on top), otherwise -1.
func enclosingCaseUnderSingleStmts(stack []indentFrame) int {
	for i := len(stack) - 1; i >= 0; i-- {
		if stack[i].kind == frameCase {
			return i
		}
		if stack[i].kind != frameSingleStmt {
			return -1
		}
	}
	return -1
}

// indentCodeBody formats indentation for either full mode (changedLines == nil)
// or partial Variant A mode (changedLines != nil, untouched lines stay verbatim
// while still driving the block & code-marker stacks).
func indentCodeBody(body string, baseIndent int, indentSize int, firstLineNoIndent bool, changedLines map[int]bool, markerRE *regexp.Regexp) (string, bool) {
	return indentCodeBodyWithTokens(body, nil, baseIndent, indentSize, firstLineNoIndent, changedLines, markerRE)
}

func indentCodeBodyWithTokens(body string, tokens []cal.Token, baseIndent int, indentSize int, firstLineNoIndent bool, changedLines map[int]bool, markerRE *regexp.Regexp) (string, bool) {
	if indentSize <= 0 {
		indentSize = 2
	}
	if markerRE == nil {
		markerRE = defaultCodeMarkerRE
	}

	lines := splitLinesKeepEOL(body)
	var protected map[int]bool
	if strings.IndexByte(body, '{') != -1 {
		if tokens != nil {
			protected = blockCommentLineSetFromTokens(tokens)
		} else {
			protected = blockCommentLineSet(body)
		}
	}
	// Lex code-bearing lines once: the main loop reuses these tokens, and the first
	// and last code lines identify the body's root BEGIN and final END.
	lineToks := make([][]cal.Token, len(lines))
	firstCodeLineIdx, lastCodeLineIdx := -1, -1
	for i, l := range lines {
		if protected[i] {
			continue
		}
		trimmed := strings.TrimSpace(l)
		if trimmed == "" {
			continue
		}
		lineToks[i] = nonTriviaTokens(trimmed)
		if len(lineToks[i]) > 0 {
			if firstCodeLineIdx < 0 {
				firstCodeLineIdx = i
			}
			lastCodeLineIdx = i
		}
	}
	// In partial/on-type mode, bodies starting on a trigger property line
	// (firstLineNoIndent) may sit inside legacy FIELDS/CONTROLS indentation that
	// anchors to the property name rather than BEGIN's column; in full mode,
	// enforce the BEGIN + indentSize floor for all bodies starting with BEGIN.
	hasOuterBegin := (!firstLineNoIndent || changedLines == nil) && firstCodeLineIdx >= 0 && lineToks[firstCodeLineIdx][0].IsWord("BEGIN")
	minBodyIndent := baseIndent + indentSize
	closedRootBody := false

	var out []string
	var stack []indentFrame
	var markerStack []markerIndentEntry
	topLevelAnchor := baseIndent
	changed := false

	currentIndent := func() int {
		if len(stack) == 0 {
			return topLevelAnchor
		}
		return stack[len(stack)-1].bodyIndent
	}

	// popSingleStmts pops all contiguous frameSingleStmt and frameAssignCont entries
	// from top of stack, returning the outermost popped opener's indent and whether any frame was popped.
	popSingleStmts := func() (int, bool) {
		outermost := 0
		popped := false
		for len(stack) > 0 && (stack[len(stack)-1].kind == frameSingleStmt || stack[len(stack)-1].kind == frameAssignCont) {
			outermost = stack[len(stack)-1].indent
			stack = stack[:len(stack)-1]
			popped = true
		}
		return outermost, popped
	}

	popAssignCont := func() {
		for len(stack) > 0 && stack[len(stack)-1].kind == frameAssignCont {
			stack = stack[:len(stack)-1]
		}
	}

	popOpenParens := func(closeCount int) {
		for closeCount > 0 && len(stack) > 0 && stack[len(stack)-1].kind == frameParenCont {
			top := &stack[len(stack)-1]
			if top.openDepth > closeCount {
				top.openDepth -= closeCount
				return
			}
			closeCount -= top.openDepth
			stack = stack[:len(stack)-1]
		}
	}

	popOpenBrackets := func(closeCount int) {
		for closeCount > 0 && len(stack) > 0 && stack[len(stack)-1].kind == frameBracketCont {
			top := &stack[len(stack)-1]
			if top.openDepth > closeCount {
				top.openDepth -= closeCount
				return
			}
			closeCount -= top.openDepth
			stack = stack[:len(stack)-1]
		}
	}

	isBodyFrameKind := func(k indentFrameKind) bool {
		switch k {
		case frameSingleStmt, frameBegin, frameRepeat, frameCase, frameBracketCont:
			return true
		}
		return false
	}

	// hasReindentWrapper reports whether any body frame on the stack is
	// currently re-indenting its untouched children.
	hasReindentWrapper := func() bool {
		for i := range stack {
			if stack[i].reindentChildren {
				return true
			}
		}
		return false
	}

	// nearestChangedOpener returns the index of the innermost body frame opened
	// by a changed line whose children have not yet been compared/re-indented.
	nearestChangedOpener := func() int {
		for i := len(stack) - 1; i >= 0; i-- {
			if stack[i].fromChangedOpener && isBodyFrameKind(stack[i].kind) && !stack[i].reindentChildren {
				return i
			}
		}
		return -1
	}

	// activateReindentWrapper activates the nearest changed opener and every
	// enclosing pending changed opener (e.g. two wrappers inserted in a row).
	activateReindentWrapper := func(idx int) {
		for i := 0; i <= idx; i++ {
			if stack[i].fromChangedOpener && isBodyFrameKind(stack[i].kind) {
				stack[i].reindentChildren = true
			}
		}
	}

	// resetChangedOpeners cancels pending lazy re-indentation when the first
	// untouched child is already at or beyond the expected indent.
	resetChangedOpeners := func(idx int) {
		for i := 0; i <= idx; i++ {
			if stack[i].fromChangedOpener && isBodyFrameKind(stack[i].kind) {
				stack[i].fromChangedOpener = false
			}
		}
	}

	// updateSiblingAnchor updates the Variant A sibling anchor of the current
	// enclosing block (only for BEGIN/REPEAT/top-level; never for CASE so CASE
	// labels always stay at CASE + indentSize).
	updateSiblingAnchor := func(ind int) {
		if len(stack) == 0 {
			topLevelAnchor = ind
			return
		}
		top := &stack[len(stack)-1]
		if top.kind == frameBegin || top.kind == frameRepeat {
			// Untouched legacy lines left of BEGIN + indentSize must not drag siblings out of the body.
			if hasOuterBegin && ind < minBodyIndent {
				ind = minBodyIndent
			}
			top.bodyIndent = ind
		}
	}

	for lineIdx, rawLine := range lines {
		if protected[lineIdx] {
			// Never re-indent content inside {...} block comments (task 6.3).
			// However, if a closing '}' on this line is followed by ';' (e.g. "  X := 1 {\n ... \n  };"),
			// that semicolon terminates the enclosing statement/assignment continuation.
			if braceIdx := strings.LastIndexByte(rawLine, '}'); braceIdx >= 0 {
				afterBrace := nonTriviaTokens(strings.TrimSpace(rawLine[braceIdx+1:]))
				if len(afterBrace) > 0 && afterBrace[len(afterBrace)-1].Kind == cal.TokSemi {
					popSingleStmts()
				}
			}
			out = append(out, rawLine)
			continue
		}

		isUnchanged := changedLines != nil && !changedLines[lineIdx+1]
		text, le := splitLineEOL(rawLine)
		trimmed := strings.TrimSpace(text)
		if trimmed == "" {
			if isUnchanged {
				out = append(out, rawLine)
				continue
			}
			if text != "" {
				changed = true
			}
			out = append(out, le)
			continue
		}

		actualIndent := countLeadingSpaces(text)
		if lineIdx == 0 && firstLineNoIndent {
			actualIndent = baseIndent
		}
		codeToks := lineToks[lineIdx]

		// Comment-only line: align paired << / >> code markers (task 2.3),
		// otherwise use currentIndent().
		if len(codeToks) == 0 {
			tag, isOpen, isMarker := parsePairedMarkerLine(trimmed, markerRE)
			if isUnchanged {
				reindentComment := hasReindentWrapper()
				if !reindentComment {
					if idx := nearestChangedOpener(); idx >= 0 {
						if actualIndent < currentIndent() {
							activateReindentWrapper(idx)
							reindentComment = true
						} else {
							resetChangedOpeners(idx)
						}
					}
				}
				if !reindentComment {
					if isMarker {
						if isOpen {
							markerStack = append(markerStack, markerIndentEntry{tag: tag, indent: actualIndent})
						} else {
							for k := len(markerStack) - 1; k >= 0; k-- {
								if markerStack[k].tag == tag {
									markerStack = append(markerStack[:k], markerStack[k+1:]...)
									break
								}
							}
						}
					}
					out = append(out, rawLine)
					continue
				}
			}

			ind := currentIndent()
			if isMarker {
				if isOpen {
					markerStack = append(markerStack, markerIndentEntry{tag: tag, indent: ind})
				} else {
					for k := len(markerStack) - 1; k >= 0; k-- {
						if markerStack[k].tag == tag {
							ind = markerStack[k].indent
							markerStack = append(markerStack[:k], markerStack[k+1:]...)
							break
						}
					}
				}
			}
			if hasOuterBegin && lineIdx > firstCodeLineIdx && (lineIdx < lastCodeLineIdx || len(stack) > 0) && ind < minBodyIndent {
				ind = minBodyIndent
			}
			var rebuilt string
			if lineIdx == 0 && firstLineNoIndent {
				rebuilt = trimmed
			} else {
				rebuilt = strings.Repeat(" ", ind) + trimmed
			}
			if rebuilt != text {
				changed = true
			}
			out = append(out, rebuilt+le)
			continue
		}

		first := codeToks[0]
		last := codeToks[len(codeToks)-1]
		changedOpener := changedLines != nil && !isUnchanged

		// Determine this line's indentation based on leading keyword/structure.
		lineIndent := currentIndent()
		closedBlockIndent := -1
		closedReindentWrapper := false
		enteredCaseElse := false

		// 1. Handle leading closing/continuation keywords BEFORE computing lineIndent.
		if first.IsWord("END") {
			popSingleStmts()
			if len(stack) > 0 && stack[len(stack)-1].isRootBody && lineIdx < lastCodeLineIdx {
				// A stray END before the body's last code line must not close the root BEGIN.
				lineIndent = minBodyIndent
			} else if len(stack) > 0 && (stack[len(stack)-1].kind == frameBegin || stack[len(stack)-1].kind == frameCase) {
				frame := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				lineIndent = frame.indent
				closedBlockIndent = frame.indent
				closedReindentWrapper = frame.reindentChildren
				if frame.isRootBody {
					closedRootBody = true
				}
			} else if len(stack) == 0 && hasOuterBegin && lineIdx < lastCodeLineIdx {
				lineIndent = minBodyIndent
			} else {
				lineIndent = baseIndent
			}
		} else if first.IsWord("UNTIL") {
			popSingleStmts()
			if len(stack) > 0 && stack[len(stack)-1].kind == frameRepeat {
				frame := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				lineIndent = frame.indent
				closedBlockIndent = frame.indent
				closedReindentWrapper = frame.reindentChildren
			}
		} else if first.IsWord("ELSE") {
			popAssignCont()
			// Task 5C: when the previous ELSE arm is complete, this ELSE closes
			// the enclosing IF; pop the contiguous ELSE-opener single-statement
			// frames so a second ELSE aligns with the outer IF, not the inner.
			for len(stack) > 0 && stack[len(stack)-1].kind == frameSingleStmt &&
				stack[len(stack)-1].fromElseOpener && !stack[len(stack)-1].fromCaseArm {
				stack = stack[:len(stack)-1]
			}
			// Pop pending single-statement IF arm if any; if top is a CASE arm
			// without ';' right before CASE's ELSE, pop it and align ELSE to CASE + indentSize (task 3.2).
			if len(stack) > 0 && stack[len(stack)-1].kind == frameSingleStmt && !stack[len(stack)-1].fromCaseArm {
				frame := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				lineIndent = frame.indent
				closedReindentWrapper = frame.reindentChildren
			} else if caseIdx := enclosingCaseUnderSingleStmts(stack); caseIdx >= 0 && !stack[caseIdx].caseInElse {
				stack = stack[:caseIdx+1]
				stack[caseIdx].caseHasActiveArm = false
				stack[caseIdx].caseInElse = true
				enteredCaseElse = true
				lineIndent = stack[caseIdx].indent + indentSize
			} else {
				lineIndent = currentIndent()
			}
		} else if first.Kind == cal.TokLBracket && len(stack) > 0 &&
			(stack[len(stack)-1].kind == frameMultilineCond || stack[len(stack)-1].kind == frameAssignCont) &&
			stack[len(stack)-1].afterIn {
			// Task 4.4: place '[' at the owning IN line's indent + indentSize (+2),
			// matching formatInLists even when IN is on a continuation line.
			stack[len(stack)-1].afterIn = false
			lineIndent = stack[len(stack)-1].afterInBase + indentSize
		} else if (first.IsWord("THEN") || first.IsWord("DO")) && len(stack) > 0 && stack[len(stack)-1].kind == frameMultilineCond {
			frame := stack[len(stack)-1]
			lineIndent = frame.indent
		} else if first.IsWord("BEGIN") {
			popAssignCont()
			if len(stack) > 0 && stack[len(stack)-1].kind == frameSingleStmt {
				frame := stack[len(stack)-1]
				if frame.fromMultilineIf {
					// BEGIN directly under multiline IF.
					stack = stack[:len(stack)-1]
					lineIndent = frame.indent
					closedReindentWrapper = frame.reindentChildren
				} else {
					// e.g. CASE label followed by BEGIN on next line, or standalone BEGIN
					lineIndent = frame.bodyIndent
				}
			} else if len(stack) == 0 {
				lineIndent = topLevelAnchor
			} else {
				lineIndent = currentIndent()
			}
		} else if isCaseLabelLine(codeToks) {
			popAssignCont()
			if caseIdx := enclosingCaseUnderSingleStmts(stack); caseIdx >= 0 && !stack[caseIdx].caseInElse {
				stack = stack[:caseIdx+1]
				lineIndent = stack[caseIdx].indent + indentSize
			}
		}

		// In partial mode, decide whether an untouched line must follow a newly
		// inserted wrapper (lazily, only if it is actually under-indented).
		reformatUnchanged := false
		if isUnchanged {
			if hasReindentWrapper() || closedReindentWrapper {
				reformatUnchanged = true
			} else if !first.IsWord("END") && !first.IsWord("UNTIL") && !first.IsWord("ELSE") {
				if idx := nearestChangedOpener(); idx >= 0 {
					if actualIndent < lineIndent {
						activateReindentWrapper(idx)
						reformatUnchanged = true
					} else {
						resetChangedOpeners(idx)
					}
				}
			}
		}

		// Emit line (verbatim if unchanged in partial mode; reformatted otherwise).
		if isUnchanged && !reformatUnchanged {
			out = append(out, rawLine)
			// In partial mode, drive subsequent frames from the untouched line's actual indent.
			lineIndent = actualIndent
			// Variant A: update sibling anchor for direct children of BEGIN/REPEAT/top-level.
			// For END/UNTIL use the closed block's opener indent so a misindented legacy END
			// does not drift following siblings.
			if closedBlockIndent >= 0 {
				updateSiblingAnchor(closedBlockIndent)
			} else if !first.IsWord("END") && !first.IsWord("UNTIL") && !first.IsWord("ELSE") {
				updateSiblingAnchor(actualIndent)
			}
		} else {
			isRootOpen := lineIdx == firstCodeLineIdx && first.IsWord("BEGIN")
			isRootClose := lineIdx == lastCodeLineIdx && first.IsWord("END") && closedRootBody
			if hasOuterBegin && !isRootOpen && !isRootClose && lineIndent < minBodyIndent {
				lineIndent = minBodyIndent
			}
			var rebuilt string
			if lineIdx == 0 && firstLineNoIndent {
				rebuilt = trimmed
			} else {
				rebuilt = strings.Repeat(" ", lineIndent) + trimmed
			}
			if rebuilt != text {
				changed = true
			}
			out = append(out, rebuilt+le)
		}

		if enteredCaseElse && len(stack) > 0 && stack[len(stack)-1].kind == frameCase {
			stack[len(stack)-1].bodyIndent = lineIndent + indentSize
		}

		// 2. Update stack state AFTER emitting this line.
		netParens, netBrackets := tokenDelimiterDelta(codeToks)

		// Update open bracket continuation frames (e.g. multiline IN [...] lists, task 4.4).
		if netBrackets < 0 {
			popOpenBrackets(-netBrackets)
		} else if netBrackets > 0 {
			// If this line also opens a multiline IF/WHILE condition (e.g. "IF Value IN [a,"),
			// push frameMultilineCond underneath so THEN/DO still aligns with IF/WHILE after ']'.
			if (first.IsWord("IF") || (first.IsWord("ELSE") && containsWord(codeToks, "IF"))) && !containsWord(codeToks, "THEN") {
				stack = append(stack, indentFrame{
					kind:              frameMultilineCond,
					indent:            lineIndent,
					bodyIndent:        lineIndent + 3,
					fromChangedOpener: changedOpener,
				})
			} else if first.IsWord("WHILE") && !containsWord(codeToks, "DO") {
				stack = append(stack, indentFrame{
					kind:              frameMultilineCond,
					indent:            lineIndent,
					bodyIndent:        lineIndent + 6,
					fromChangedOpener: changedOpener,
				})
			}
			bBody := lineIndent + indentSize
			if first.Kind == cal.TokLBracket {
				bBody = lineIndent + 1
			}
			stack = append(stack, indentFrame{
				kind:              frameBracketCont,
				indent:            lineIndent,
				bodyIndent:        bBody,
				openDepth:         netBrackets,
				fromChangedOpener: changedOpener,
			})
			continue
		}
		if len(stack) > 0 && stack[len(stack)-1].kind == frameBracketCont {
			continue
		}

		// Handle closing of multiline condition when THEN or DO appears on this line.
		inlineOpens, extraEnds, balancedBeginEnd := lineBlockBalance(codeToks)
		if len(stack) > 0 && stack[len(stack)-1].kind == frameMultilineCond {
			if containsWord(codeToks, "THEN") || containsWord(codeToks, "DO") {
				condFrame := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				condFromChanged := condFrame.fromChangedOpener
				if len(inlineOpens) > 0 {
					for _, k := range inlineOpens {
						stack = append(stack, indentFrame{
							kind:              k,
							indent:            condFrame.indent,
							bodyIndent:        condFrame.indent + indentSize,
							fromChangedOpener: condFromChanged,
						})
					}
				} else if last.IsWord("THEN") || last.IsWord("DO") {
					stack = append(stack, indentFrame{
						kind:              frameSingleStmt,
						indent:            condFrame.indent,
						bodyIndent:        condFrame.indent + indentSize,
						fromMultilineIf:   true,
						fromChangedOpener: condFromChanged,
					})
				} else if last.Kind == cal.TokSemi {
					outermost, popped := popSingleStmts()
					if isUnchanged && popped {
						updateSiblingAnchor(outermost)
					}
				}
				continue
			}
			// Still inside multiline condition; keep frameMultilineCond.
			if last.IsWord("IN") {
				stack[len(stack)-1].afterIn = true
				stack[len(stack)-1].afterInBase = lineIndent
			} else {
				stack[len(stack)-1].afterIn = false
			}
			continue
		}

		// Update open paren continuation frames (multiline function calls, task 4.2).
		if netParens < 0 {
			popOpenParens(-netParens)
		} else if netParens > 0 && !first.IsWord("IF") && !first.IsWord("WHILE") {
			stack = append(stack, indentFrame{
				kind:       frameParenCont,
				indent:     lineIndent,
				bodyIndent: lineIndent + indentSize,
				openDepth:  netParens,
			})
			continue
		}
		if len(stack) > 0 && stack[len(stack)-1].kind == frameParenCont {
			continue
		}

		// Pop any inline END tokens (not at index 0) that closed outer blocks on this line.
		for k := 0; k < extraEnds; k++ {
			popSingleStmts()
			if len(stack) > 0 && (stack[len(stack)-1].kind == frameBegin || stack[len(stack)-1].kind == frameCase) &&
				!(stack[len(stack)-1].isRootBody && lineIdx < lastCodeLineIdx) {
				stack = stack[:len(stack)-1]
			}
		}

		// Single-line balanced BEGIN ... END; on the same line (e.g. "BEGIN END;")
		if first.IsWord("BEGIN") && balancedBeginEnd && len(inlineOpens) == 0 && extraEnds == 0 {
			outermost, popped := popSingleStmts()
			if isUnchanged && popped {
				updateSiblingAnchor(outermost)
			}
			continue
		}

		// Leading END followed by ELSE / ELSE BEGIN on same line (e.g. "END ELSE BEGIN" or "END ELSE").
		if first.IsWord("END") {
			endBase := lineIndent
			if isUnchanged && closedBlockIndent >= 0 {
				endBase = closedBlockIndent
			}
			if containsWord(codeToks, "ELSE") {
				if len(inlineOpens) > 0 {
					for _, k := range inlineOpens {
						stack = append(stack, indentFrame{
							kind:              k,
							indent:            endBase,
							bodyIndent:        endBase + indentSize,
							fromChangedOpener: changedOpener,
						})
					}
				} else if last.IsWord("ELSE") {
					stack = append(stack, indentFrame{
						kind:              frameSingleStmt,
						indent:            endBase,
						bodyIndent:        endBase + indentSize,
						fromElseOpener:    true,
						fromChangedOpener: changedOpener,
					})
				} else if containsWord(codeToks, "IF") && !containsWord(codeToks, "THEN") {
					stack = append(stack, indentFrame{
						kind:              frameMultilineCond,
						indent:            endBase,
						bodyIndent:        endBase + 3,
						fromChangedOpener: changedOpener,
					})
				} else if last.IsWord("THEN") {
					stack = append(stack, indentFrame{
						kind:              frameSingleStmt,
						indent:            endBase,
						bodyIndent:        endBase + indentSize,
						fromChangedOpener: changedOpener,
					})
				}
			} else if len(inlineOpens) > 0 {
				for _, k := range inlineOpens {
					stack = append(stack, indentFrame{
						kind:              k,
						indent:            endBase,
						bodyIndent:        endBase + indentSize,
						fromChangedOpener: changedOpener,
					})
				}
			} else if last.Kind == cal.TokSemi {
				outermost, popped := popSingleStmts()
				if isUnchanged && popped {
					updateSiblingAnchor(outermost)
				}
			}
			continue
		}

		// Opening BEGIN / CASE ... OF (including "IF ... THEN BEGIN", "ASSERTERROR BEGIN stmt;", "1: CASE B OF", etc.)
		if len(inlineOpens) > 0 {
			for idx, k := range inlineOpens {
				frame := indentFrame{
					kind:              k,
					indent:            lineIndent,
					bodyIndent:        lineIndent + indentSize,
					fromChangedOpener: changedOpener,
				}
				if idx == 0 && k == frameBegin && len(stack) == 0 && lineIdx == firstCodeLineIdx && hasOuterBegin {
					frame.isRootBody = true
					frame.indent = baseIndent
					frame.bodyIndent = minBodyIndent
				}
				stack = append(stack, frame)
			}
			continue
		}

		// Opening REPEAT (unless closed by UNTIL on the same line)
		if (first.IsWord("REPEAT") || last.IsWord("REPEAT")) && !containsWord(codeToks, "UNTIL") {
			stack = append(stack, indentFrame{
				kind:              frameRepeat,
				indent:            lineIndent,
				bodyIndent:        lineIndent + indentSize,
				fromChangedOpener: changedOpener,
			})
			continue
		}

		// Multiline IF / WHILE condition started on this line (IF without THEN, or WHILE without DO).
		if (first.IsWord("IF") || (first.IsWord("ELSE") && containsWord(codeToks, "IF"))) && !containsWord(codeToks, "THEN") {
			stack = append(stack, indentFrame{
				kind:              frameMultilineCond,
				indent:            lineIndent,
				bodyIndent:        lineIndent + 3,
				afterIn:           last.IsWord("IN"),
				afterInBase:       lineIndent,
				fromChangedOpener: changedOpener,
			})
			continue
		}
		if first.IsWord("WHILE") && !containsWord(codeToks, "DO") {
			stack = append(stack, indentFrame{
				kind:              frameMultilineCond,
				indent:            lineIndent,
				bodyIndent:        lineIndent + 6,
				afterIn:           last.IsWord("IN"),
				afterInBase:       lineIndent,
				fromChangedOpener: changedOpener,
			})
			continue
		}

		// Single-statement openers: line ending with THEN, ELSE, DO, or CASE label ':'
		if enteredCaseElse && last.IsWord("ELSE") {
			// CASE's ELSE body indent is already tracked on the frameCase (bodyIndent = CASE + 4).
			continue
		}
		if last.IsWord("THEN") || last.IsWord("ELSE") || last.IsWord("DO") || last.IsWord("ASSERTERROR") {
			stack = append(stack, indentFrame{
				kind:              frameSingleStmt,
				indent:            lineIndent,
				bodyIndent:        lineIndent + indentSize,
				fromElseOpener:    last.IsWord("ELSE"),
				fromChangedOpener: changedOpener,
			})
			continue
		}
		if len(stack) > 0 && stack[len(stack)-1].kind == frameCase && !stack[len(stack)-1].caseInElse && isCaseLabelLine(codeToks) && last.Kind == cal.TokColon {
			stack = append(stack, indentFrame{
				kind:              frameSingleStmt,
				indent:            lineIndent,
				bodyIndent:        lineIndent + indentSize,
				fromCaseArm:       true,
				fromChangedOpener: changedOpener,
			})
			continue
		}

		// Multiline assignment continuation (task 4.3): assignment without trailing ';'.
		if last.Kind != cal.TokSemi && !first.IsWord("FOR") && hasTopLevelAssign(codeToks) {
			if len(stack) == 0 || stack[len(stack)-1].kind != frameAssignCont {
				stack = append(stack, indentFrame{
					kind:        frameAssignCont,
					indent:      lineIndent,
					bodyIndent:  lineIndent + indentSize,
					afterIn:     last.IsWord("IN"),
					afterInBase: lineIndent,
				})
			}
			continue
		}

		// Statement ended with ';' -> pop any pending single-statement / assignment-continuation frames.
		if last.Kind == cal.TokSemi {
			outermost, popped := popSingleStmts()
			if isUnchanged && popped {
				updateSiblingAnchor(outermost)
			}
		} else if len(stack) > 0 && stack[len(stack)-1].kind == frameAssignCont {
			if last.IsWord("IN") {
				stack[len(stack)-1].afterIn = true
				stack[len(stack)-1].afterInBase = lineIndent
			} else {
				stack[len(stack)-1].afterIn = false
			}
		}
	}

	return strings.Join(out, ""), changed
}

func nonTriviaTokens(line string) []cal.Token {
	all := cal.Lex(line)
	var res []cal.Token
	for _, t := range all {
		if !t.IsTrivia() {
			res = append(res, t)
		}
	}
	return res
}

func containsWord(toks []cal.Token, word string) bool {
	for i, t := range toks {
		if t.IsWord(word) && (i == 0 || (toks[i-1].Kind != cal.TokDot && toks[i-1].Kind != cal.TokScope)) {
			return true
		}
	}
	return false
}

// lineBlockBalance scans codeToks (skipping a leading END/UNTIL at index 0
// which was already handled before emitting the line) and reports unmatched
// BEGIN/CASE..OF openers, extra inline END closers, and whether at least one
// inline BEGIN..END pair closed on this line.
func lineBlockBalance(codeToks []cal.Token) (opens []indentFrameKind, extraEnds int, balancedBeginEnd bool) {
	hasOf := containsWord(codeToks, "OF")
	for i, t := range codeToks {
		if i == 0 && (t.IsWord("END") || t.IsWord("UNTIL")) {
			continue
		}
		if i > 0 && (codeToks[i-1].Kind == cal.TokDot || codeToks[i-1].Kind == cal.TokScope) {
			continue
		}
		switch {
		case t.IsWord("BEGIN"):
			opens = append(opens, frameBegin)
		case t.IsWord("CASE") && hasOf:
			opens = append(opens, frameCase)
		case t.IsWord("END"):
			if len(opens) > 0 {
				if opens[len(opens)-1] == frameBegin {
					balancedBeginEnd = true
				}
				opens = opens[:len(opens)-1]
			} else {
				extraEnds++
			}
		}
	}
	return opens, extraEnds, balancedBeginEnd
}

// isCaseLabelLine checks whether a line inside CASE ... OF is a case label (contains ':' at depth 0, not ':=' or '::').
func isCaseLabelLine(toks []cal.Token) bool {
	if len(toks) == 0 {
		return false
	}
	if toks[0].IsWord("BEGIN") || toks[0].IsWord("END") || toks[0].IsWord("ELSE") ||
		toks[0].IsWord("IF") || toks[0].IsWord("FOR") || toks[0].IsWord("WHILE") ||
		toks[0].IsWord("REPEAT") || toks[0].IsWord("CASE") || toks[0].IsWord("WITH") ||
		toks[0].IsWord("UNTIL") || toks[0].IsWord("EXIT") || toks[0].IsWord("ASSERTERROR") {
		return false
	}
	pDepth := 0
	bDepth := 0
	for _, t := range toks {
		switch t.Kind {
		case cal.TokLParen:
			pDepth++
		case cal.TokRParen:
			if pDepth > 0 {
				pDepth--
			}
		case cal.TokLBracket:
			bDepth++
		case cal.TokRBracket:
			if bDepth > 0 {
				bDepth--
			}
		case cal.TokColon:
			if pDepth == 0 && bDepth == 0 {
				return true
			}
		}
	}
	return false
}

func tokenDelimiterDelta(toks []cal.Token) (netParens int, netBrackets int) {
	for _, t := range toks {
		switch t.Kind {
		case cal.TokLParen:
			netParens++
		case cal.TokRParen:
			netParens--
		case cal.TokLBracket:
			netBrackets++
		case cal.TokRBracket:
			netBrackets--
		}
	}
	return netParens, netBrackets
}

func hasTopLevelAssign(toks []cal.Token) bool {
	pDepth, bDepth := 0, 0
	for _, t := range toks {
		switch t.Kind {
		case cal.TokLParen:
			pDepth++
		case cal.TokRParen:
			if pDepth > 0 {
				pDepth--
			}
		case cal.TokLBracket:
			bDepth++
		case cal.TokRBracket:
			if bDepth > 0 {
				bDepth--
			}
		case cal.TokAssign, cal.TokPlusAssign, cal.TokMinusAssign, cal.TokMulAssign, cal.TokDivAssign:
			if pDepth == 0 && bDepth == 0 {
				return true
			}
		}
	}
	return false
}

func splitLinesKeepEOL(s string) []string {
	if s == "" {
		return nil
	}
	lines := make([]string, 0, strings.Count(s, "\n")+1)
	start := 0
	for {
		i := strings.IndexByte(s[start:], '\n')
		if i < 0 {
			break
		}
		end := start + i + 1
		lines = append(lines, s[start:end])
		start = end
	}
	if start < len(s) {
		lines = append(lines, s[start:])
	}
	return lines
}

func splitLineEOL(line string) (text string, eol string) {
	if strings.HasSuffix(line, "\r\n") {
		return line[:len(line)-2], "\r\n"
	}
	if strings.HasSuffix(line, "\n") {
		return line[:len(line)-1], "\n"
	}
	return line, ""
}
