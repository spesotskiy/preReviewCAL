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

var defaultCodeMarkerRE = regexp.MustCompile(config.DefaultCodeMarkerPattern)

// parsePairedMarkerLine reports whether text is a pure "//" paired code marker
// containing either "<<" (isOpen=true) or ">>" (isOpen=false), matching markerRE.
// The returned tag identifies the marker pair so opening "<<" and closing ">>"
// can be matched in both CAL035 (empty-pair cleanup) and CAL030 (alignment).
func parsePairedMarkerLine(text string, markerRE *regexp.Regexp) (tag string, isOpen bool, ok bool) {
	if markerRE == nil {
		markerRE = defaultCodeMarkerRE
	}
	trimmed := strings.TrimSpace(text)
	if !strings.HasPrefix(trimmed, "//") {
		return "", false, false
	}
	if !markerRE.MatchString(text) {
		return "", false, false
	}
	hasOpen := strings.Contains(trimmed, "<<")
	hasClose := strings.Contains(trimmed, ">>")
	if hasOpen == hasClose {
		return "", false, false
	}
	delim := ">>"
	if hasOpen {
		delim = "<<"
	}
	before, _, _ := strings.Cut(trimmed, delim)
	rawTag := strings.TrimSpace(strings.TrimPrefix(before, "//"))
	if rawTag == "" {
		rawTag = strings.TrimSpace(strings.TrimPrefix(strings.Replace(trimmed, delim, " ", 1), "//"))
	}
	return strings.Join(strings.Fields(rawTag), " "), hasOpen, true
}

// Task 6.3 (rule CAL035 / commented-code). Applied as a cleanup pass before
// formatting in formatCodeBody:
//
//  1. Standalone block comments {...} (own single line or multi-line) are removed.
//     Inline block comments (sharing a line with code, e.g. FALSE {OzonOnly}) stay
//     byte-for-byte; the content/indentation inside any {...} is never analyzed.
//  2. Pure "//" comment lines matching comments.commentedCodePattern are removed.
//     The pattern is tested against the code candidate produced by
//     stripInnerLineComment, so commented-out code with a trailing nested
//     comment (e.g. "// Do(); //STR13513") is still recognized. Lines matching
//     comments.codeMarkerPattern (change markers like
//     "// LCG PSY NAV-46641 23.11.2026 <<") are always kept; lines whose text
//     starts with comments.keepCommentPrefix ("// - ...") are always kept;
//     ordinary explanatory comments (including URL references) are kept.
//  3. If between a matching "<<"/">>" marker pair nothing executable and no
//     protected comment remains (after step 2 removed the commented-out code),
//     both marker lines are removed too.
//
// In diff ModePartial only comments fully on changed lines are touched.
func applyCommentRules(body string, changedLines map[int]bool, cfg *config.Config, obj *objectfile.ObjectFile, fileBaseOffset int) (string, []Diagnostic) {
	out, removedLines, diags := removeCommentedCode(body, changedLines, cfg, obj, fileBaseOffset)
	nextChanged := remapChangedLines(changedLines, removedLines)
	out2, pairDiags := removeEmptyMarkerPairs(out, nextChanged, cfg, obj, fileBaseOffset)
	return out2, append(diags, pairDiags...)
}

// runCommentedCodeAnalyze is the read-only ModeAnalyze variant of CAL035. It
// runs the same block-comment, commented-out-code and empty-marker-pair
// removal passes on the original bodies without mutating the ObjectFile and
// attaches atomic Fix proposals in original-input coordinates.
func runCommentedCodeAnalyze(obj *objectfile.ObjectFile, cfg *config.Config, fscope *diffscope.FileScope) []Diagnostic {
	var all []Diagnostic
	analyzeBody := func(body string, fileBaseOffset int, us *diffscope.UnitScope) {
		var changed map[int]bool
		if us != nil && us.Mode == diffscope.ModePartial {
			changed = us.ChangedBodyLines(body)
		}
		stepOut, removedLines, removals, diagsA := removeCommentedCodeDetailed(body, changed, cfg, obj, fileBaseOffset)
		aEdits := make([]textEdit, 0, len(removals))
		for _, r := range removals {
			aEdits = append(aEdits, textEdit{start: r.start, end: r.end, newText: ""})
		}
		nextChanged := remapChangedLines(changed, removedLines)
		_, bEdits, diagsB := removeEmptyMarkerPairsDetailed(stepOut, nextChanged, cfg, obj, fileBaseOffset)
		if len(diagsB) > 0 && len(removedLines) > 0 {
			lines := splitLinesKeepEOL(body)
			origOfOut := make([]int, 0, len(lines))
			for ln := 1; ln <= len(lines); ln++ {
				if !removedLines[ln] {
					origOfOut = append(origOfOut, ln)
				}
			}
			baseLine := obj.LineOfOffset(fileBaseOffset)
			for i := range diagsB {
				rel := diagsB[i].Line - baseLine + 1
				if rel >= 1 && rel <= len(origOfOut) {
					newLine := baseLine + origOfOut[rel-1] - 1
					diagsB[i].Line = newLine
					if s, e := rawLineSpanInRaw(obj.Raw, newLine); s >= 0 && e > s {
						diagsB[i].Start, diagsB[i].End = s, e
					}
				}
			}
		}
		finalEdits := composeTextEdits(body, aEdits, bEdits)
		abs := make([]TextEdit, len(finalEdits))
		for i, ed := range finalEdits {
			abs[i] = TextEdit{
				Start:   fileBaseOffset + ed.start,
				End:     fileBaseOffset + ed.end,
				NewText: ed.newText,
			}
		}
		all = append(all, attachCAL035Fixes(diagsA, abs)...)
		all = append(all, attachCAL035Fixes(diagsB, abs)...)
	}

	for _, tr := range obj.Triggers {
		us := fscope.TriggerScope(tr)
		if us.Mode == diffscope.ModeSkip {
			continue
		}
		td := obj.ParseTrigger(tr)
		if td.BodyStart < 0 || td.BodyEnd <= td.BodyStart {
			continue
		}
		bodySliceStart := td.BodyStart
		if td.LocalVars != nil {
			if ls := lineStartPos(tr.Raw, td.BodyStart); ls >= td.LocalVars.EndOffset {
				bodySliceStart = ls
			}
		}
		body := tr.Raw[bodySliceStart:td.BodyEnd]
		analyzeBody(body, tr.StartOffset+bodySliceStart, us)
	}
	if obj.Code != nil {
		cs := obj.CodeSection()
		for _, proc := range cs.Procedures {
			us := fscope.ProcScope(proc)
			if us.Mode == diffscope.ModeSkip {
				continue
			}
			if proc.BodyStart < 0 || proc.BodyEnd <= proc.BodyStart {
				continue
			}
			bodyLineStart := lineStartPos(obj.Code.Raw, proc.BodyStart)
			body := obj.Code.Raw[bodyLineStart:proc.BodyEnd]
			analyzeBody(body, obj.Code.StartOffset+bodyLineStart, us)
		}
	}
	return all
}

func attachCAL035Fixes(diags []Diagnostic, edits []TextEdit) []Diagnostic {
	for i := range diags {
		title := "Remove commented-out code"
		switch diags[i].MessageKey {
		case i18n.MsgCAL035RemovedBlockComments:
			title = "Remove standalone block comment"
		case i18n.MsgCAL035RemovedMarkerPairs:
			title = "Remove empty code-marker pair"
		}
		diags[i] = attachDiagnosticFix(diags[i], title, edits...)
	}
	return diags
}

// stripInnerLineComment (task 5A) trims a nested "//..." tail off the text of
// a "//" comment line, e.g. 'Do(); //STR13513 ANTONB 18.05.2020 ...' becomes
// 'Do();', so commentedCodePattern can still see the trailing ';' / call.
// String literals '...' (with '' escapes) and "..." (with "" escapes) are
// respected: "//" inside quotes never cuts. A "//" immediately preceded by
// ':' (http://, https:// URLs) is NOT treated as an inner comment start; the
// scan continues past it and the original text is returned when nothing else
// matches.
func stripInnerLineComment(s string) string {
	for i := 0; i < len(s); {
		switch s[i] {
		case '\'', '"':
			q := s[i]
			i++
			for i < len(s) {
				if s[i] == q {
					if i+1 < len(s) && s[i+1] == q {
						i += 2 // escaped quote
						continue
					}
					i++
					break
				}
				i++
			}
		case '/':
			if i+1 < len(s) && s[i+1] == '/' {
				if i > 0 && s[i-1] == ':' {
					i += 2 // URL scheme separator: keep scanning
					continue
				}
				return strings.TrimSpace(s[:i])
			}
			i++
		default:
			i++
		}
	}
	return s
}

type commentedCodeRemoval struct {
	start, end int
	block      bool
}

// removeCommentedCode performs steps 1 & 2 of CAL035 (standalone {...} blocks
// and commented-out "//" code lines), also returning the set of 1-based line
// numbers removed so callers can remap changedLines when needed.
func removeCommentedCode(body string, changedLines map[int]bool, cfg *config.Config, obj *objectfile.ObjectFile, fileBaseOffset int) (string, map[int]bool, []Diagnostic) {
	out, removedLines, _, diags := removeCommentedCodeDetailedWithTokens(body, nil, changedLines, cfg, obj, fileBaseOffset)
	return out, removedLines, diags
}

func removeCommentedCodeWithTokens(body string, tokens []cal.Token, changedLines map[int]bool, cfg *config.Config, obj *objectfile.ObjectFile, fileBaseOffset int) (string, map[int]bool, []Diagnostic) {
	out, removedLines, _, diags := removeCommentedCodeDetailedWithTokens(body, tokens, changedLines, cfg, obj, fileBaseOffset)
	return out, removedLines, diags
}

func removeCommentedCodeDetailed(body string, changedLines map[int]bool, cfg *config.Config, obj *objectfile.ObjectFile, fileBaseOffset int) (string, map[int]bool, []commentedCodeRemoval, []Diagnostic) {
	return removeCommentedCodeDetailedWithTokens(body, nil, changedLines, cfg, obj, fileBaseOffset)
}

func removeCommentedCodeDetailedWithTokens(body string, tokens []cal.Token, changedLines map[int]bool, cfg *config.Config, obj *objectfile.ObjectFile, fileBaseOffset int) (string, map[int]bool, []commentedCodeRemoval, []Diagnostic) {
	if strings.IndexByte(body, '{') == -1 && !strings.Contains(body, "//") {
		return body, nil, nil, nil
	}
	markerRE, commentedRE := cfg.Comments.Patterns()
	if markerRE == nil || commentedRE == nil {
		return body, nil, nil, nil
	}
	keepPrefix := cfg.Comments.KeepCommentPrefix

	lines := splitLinesKeepEOL(body)
	lineStart := make([]int, len(lines)+1)
	for i, l := range lines {
		lineStart[i+1] = lineStart[i] + len(l)
	}
	lineText := func(ln int) string { // 1-based, without EOL
		text, _ := splitLineEOL(lines[ln-1])
		return text
	}

	type span struct{ start, end int } // [start,end) byte ranges
	var removals []commentedCodeRemoval
	removedLines := map[int]bool{}
	nBlock, nCode := 0, 0
	firstBlockLine, firstCodeLine := 0, 0
	firstBlockStart, firstBlockEnd := 0, 0
	firstCodeStart, firstCodeEnd := 0, 0

	if tokens == nil {
		tokens = cal.Lex(body)
	}
	for _, tok := range tokens {
		switch tok.Kind {
		case cal.TokBlockComment:
			first := tok.Line
			last := first + strings.Count(tok.Text, "\n")
			// Standalone only: nothing but whitespace on its lines around it.
			if !wsOnly(lineText(first)[:tok.Start-lineStart[first-1]]) {
				continue
			}
			if !wsOnly(lineText(last)[tok.End-lineStart[last-1]:]) {
				continue
			}
			if !linesAllChanged(changedLines, first, last) {
				continue
			}
			removals = append(removals, commentedCodeRemoval{start: lineStart[first-1], end: lineStart[last], block: true})
			for ln := first; ln <= last; ln++ {
				removedLines[ln] = true
			}
			if firstBlockLine == 0 || first < firstBlockLine {
				firstBlockLine = first
				firstBlockStart, firstBlockEnd = tok.Start, tok.End
			}
			nBlock++
		case cal.TokLineComment:
			ln := tok.Line
			text := lineText(ln)
			pos := strings.Index(text, "//")
			if pos < 0 || !wsOnly(text[:pos]) {
				continue // trailing comment on a code line: keep
			}
			if !linesAllChanged(changedLines, ln, ln) {
				continue
			}
			content := strings.TrimSpace(text[pos+2:])
			if markerRE.MatchString(text) {
				continue // code marker: kept here, pair handling in step 3
			}
			if keepPrefix != "" && strings.HasPrefix(content, keepPrefix) {
				continue // protected explanatory comment
			}
			codeCandidate := stripInnerLineComment(content)
			if codeCandidate != "" && !strings.Contains(codeCandidate, "://") && commentedRE.MatchString(codeCandidate) {
				removals = append(removals, commentedCodeRemoval{start: lineStart[ln-1], end: lineStart[ln]})
				removedLines[ln] = true
				if firstCodeLine == 0 || ln < firstCodeLine {
					firstCodeLine = ln
					firstCodeStart, firstCodeEnd = tok.Start, tok.End
				}
				nCode++
			}
		}
	}

	out := body
	var diags []Diagnostic
	if len(removals) > 0 {
		edits := make([]textEdit, 0, len(removals))
		for _, r := range removals {
			edits = append(edits, textEdit{start: r.start, end: r.end, newText: ""})
		}
		out = applyTextEdits(body, edits)
		baseLine := obj.LineOfOffset(fileBaseOffset)
		if nBlock > 0 {
			ln := baseLine
			if firstBlockLine > 0 {
				ln = baseLine + firstBlockLine - 1
			}
			spanStart, spanEnd := -1, -1
			if firstBlockLine > 0 && firstBlockEnd > firstBlockStart {
				spanStart, spanEnd = fileBaseOffset+firstBlockStart, fileBaseOffset+firstBlockEnd
			}
			diags = append(diags, newDiag(config.RuleCommentedCode, SeverityInfo,
				ln, true,
				i18n.MsgCAL035RemovedBlockComments, nBlock).withSpan(spanStart, spanEnd))
		}
		if nCode > 0 {
			ln := baseLine
			if firstCodeLine > 0 {
				ln = baseLine + firstCodeLine - 1
			}
			spanStart, spanEnd := -1, -1
			if firstCodeLine > 0 && firstCodeEnd > firstCodeStart {
				spanStart, spanEnd = fileBaseOffset+firstCodeStart, fileBaseOffset+firstCodeEnd
			}
			diags = append(diags, newDiag(config.RuleCommentedCode, SeverityInfo,
				ln, true,
				i18n.MsgCAL035RemovedCommentedCode, nCode).withSpan(spanStart, spanEnd))
		}
	}

	return out, removedLines, removals, diags
}

// remapChangedLines shifts 1-based line numbers in changedLines downward after
// whole lines in removedLines were deleted.
func remapChangedLines(changedLines, removedLines map[int]bool) map[int]bool {
	if changedLines == nil || len(removedLines) == 0 {
		return changedLines
	}
	maxLine := 0
	for ln := range changedLines {
		if ln > maxLine {
			maxLine = ln
		}
	}
	for ln := range removedLines {
		if ln > maxLine {
			maxLine = ln
		}
	}
	remapped := make(map[int]bool, len(changedLines))
	newLn := 0
	for ln := 1; ln <= maxLine; ln++ {
		if removedLines[ln] {
			continue
		}
		newLn++
		if changedLines[ln] {
			remapped[newLn] = true
		}
	}
	return remapped
}

type markerLine struct {
	line int
	tag  string
	open bool
}

func removeEmptyMarkerPairs(body string, changedLines map[int]bool, cfg *config.Config, obj *objectfile.ObjectFile, fileBaseOffset int) (string, []Diagnostic) {
	out, _, diags := removeEmptyMarkerPairsDetailed(body, changedLines, cfg, obj, fileBaseOffset)
	return out, diags
}

func removeEmptyMarkerPairsDetailed(body string, changedLines map[int]bool, cfg *config.Config, obj *objectfile.ObjectFile, fileBaseOffset int) (string, []textEdit, []Diagnostic) {
	if !strings.Contains(body, "//") || (!strings.Contains(body, "<<") && !strings.Contains(body, ">>")) {
		return body, nil, nil
	}
	markerRE, _ := cfg.Comments.Patterns()
	if markerRE == nil {
		return body, nil, nil
	}
	keepPrefix := cfg.Comments.KeepCommentPrefix

	lines := splitLinesKeepEOL(body)
	lineStart := make([]int, len(lines)+1)
	for i, l := range lines {
		lineStart[i+1] = lineStart[i] + len(l)
	}

	var markers []markerLine
	protected := map[int]bool{}
	for i, raw := range lines {
		text, _ := splitLineEOL(raw)
		trimmed := strings.TrimSpace(text)
		if !strings.HasPrefix(trimmed, "//") || !wsOnly(text[:strings.Index(text, "//")]) {
			continue
		}
		ln := i + 1
		if markerRE.MatchString(text) {
			if tag, isOpen, ok := parsePairedMarkerLine(text, markerRE); ok {
				markers = append(markers, markerLine{line: ln, tag: tag, open: isOpen})
			}
			continue
		}
		content := strings.TrimSpace(trimmed[2:])
		if keepPrefix != "" && strings.HasPrefix(content, keepPrefix) {
			protected[ln] = true
		}
	}
	if len(markers) == 0 {
		return body, nil, nil
	}

	codeLine := map[int]bool{}
	for _, tok := range cal.Lex(body) {
		if tok.IsTrivia() || tok.Kind == cal.TokEOF {
			continue
		}
		codeLine[tok.Line] = true
	}

	type removal struct{ start, end int }
	var removals []removal
	nPairs := 0
	firstPairLine := 0
	var stack []markerLine
	for _, m := range markers {
		if m.open {
			stack = append(stack, m)
			continue
		}
		for k := len(stack) - 1; k >= 0; k-- {
			if stack[k].tag != m.tag {
				continue
			}
			open := stack[k]
			stack = stack[:k]
			empty := true
			for ln := open.line + 1; ln < m.line; ln++ {
				if codeLine[ln] || protected[ln] {
					empty = false
					break
				}
			}
			if !empty {
				break
			}
			if changedLines != nil && (!changedLines[open.line] || !changedLines[m.line]) {
				break
			}
			removals = append(removals,
				removal{lineStart[open.line-1], lineStart[open.line]},
				removal{lineStart[m.line-1], lineStart[m.line]})
			if firstPairLine == 0 || open.line < firstPairLine {
				firstPairLine = open.line
			}
			nPairs++
			break
		}
	}
	if nPairs == 0 {
		return body, nil, nil
	}
	edits := make([]textEdit, 0, len(removals))
	for _, r := range removals {
		edits = append(edits, textEdit{start: r.start, end: r.end, newText: ""})
	}
	out := applyTextEdits(body, edits)
	ln := obj.LineOfOffset(fileBaseOffset)
	if firstPairLine > 0 {
		ln += firstPairLine - 1
	}
	// The caller (formatCodeBody) refines this range from the mapped original
	// line because body offsets may have shifted after earlier cleanup passes.
	diags := []Diagnostic{newDiag(config.RuleCommentedCode, SeverityInfo,
		ln, true,
		i18n.MsgCAL035RemovedMarkerPairs, nPairs)}
	return out, edits, diags
}

// rawLineSpanInRaw returns the byte range of the trimmed content of 1-based
// line lineNo in raw (without the line terminator), or (-1, -1).
func rawLineSpanInRaw(raw string, lineNo int) (int, int) {
	if lineNo <= 0 {
		return -1, -1
	}
	start := 0
	for cur := 1; cur < lineNo; cur++ {
		idx := strings.IndexByte(raw[start:], '\n')
		if idx < 0 {
			return -1, -1
		}
		start += idx + 1
	}
	if start >= len(raw) {
		return -1, -1
	}
	end := len(raw)
	if idx := strings.IndexByte(raw[start:], '\n'); idx >= 0 {
		end = start + idx
	}
	for end > start && (raw[end-1] == '\r' || raw[end-1] == '\n') {
		end--
	}
	for start < end && (raw[start] == ' ' || raw[start] == '\t') {
		start++
	}
	for end > start && (raw[end-1] == ' ' || raw[end-1] == '\t') {
		end--
	}
	if end <= start {
		return -1, -1
	}
	return start, end
}

func wsOnly(s string) bool { return strings.TrimSpace(s) == "" }

func linesAllChanged(changed map[int]bool, first, last int) bool {
	if changed == nil {
		return true
	}
	for ln := first; ln <= last; ln++ {
		if !changed[ln] {
			return false
		}
	}
	return true
}

// blockCommentLineSet returns 0-based line indices that belong strictly to
// {...} block comments (no code tokens on the opening line) or continuation
// lines of multi-line {...} comments; such lines are never re-indented or
// re-spaced (task 6.3). Lines with code + inline {...} are NOT protected so
// their code tokens and block openers (e.g. BEGIN) are still formatted normally.
func blockCommentLineSet(text string) map[int]bool {
	if strings.IndexByte(text, '{') == -1 {
		return nil
	}
	return blockCommentLineSetFromTokens(cal.Lex(text))
}

// blockCommentLineSetFromTokens builds the same protected-line set as
// blockCommentLineSet from tokens the caller already lexed.
func blockCommentLineSetFromTokens(tokens []cal.Token) map[int]bool {
	hasBlock := false
	for i := range tokens {
		if tokens[i].Kind == cal.TokBlockComment {
			hasBlock = true
			break
		}
	}
	if !hasBlock {
		return nil
	}
	codeLines := make(map[int]bool)
	for _, tok := range tokens {
		if tok.IsTrivia() || tok.Kind == cal.TokEOF {
			continue
		}
		codeLines[tok.Line] = true
	}
	set := make(map[int]bool)
	for _, tok := range tokens {
		if tok.Kind != cal.TokBlockComment {
			continue
		}
		last := tok.Line + strings.Count(tok.Text, "\n")
		if !codeLines[tok.Line] {
			set[tok.Line-1] = true
		}
		for ln := tok.Line + 1; ln <= last; ln++ {
			set[ln-1] = true
		}
	}
	return set
}
