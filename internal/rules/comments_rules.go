package rules

import (
	"regexp"
	"sort"
	"strings"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/objectfile"
	"prereviewcal/internal/syntax"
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
//  2. Pure "//" comment lines that hold commented-out code are removed. By
//     default the syntax parser classifies them (multi-line statements included);
//     a custom comments.commentedCodePattern is instead matched line by line
//     against the code candidate produced by stripInnerLineComment, so commented-out
//     code with a trailing nested comment (e.g. "// Do(); //STR13513") is still
//     recognized. Lines matching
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
// 'Do();', so the commented-code classifier can still see the trailing ';' / call.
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
	useClassifier := cfg.Comments.UsesDefaultCommentedCodeClassifier()
	if markerRE == nil || (!useClassifier && commentedRE == nil) {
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
	markCode := func(ln int, tok cal.Token) {
		removals = append(removals, commentedCodeRemoval{start: lineStart[ln-1], end: lineStart[ln]})
		removedLines[ln] = true
		if firstCodeLine == 0 || ln < firstCodeLine {
			firstCodeLine = ln
			firstCodeStart, firstCodeEnd = tok.Start, tok.End
		}
		nCode++
	}
	candidates := map[int]commentedCodeLine{}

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
			content := strings.TrimSpace(text[pos+2:])
			if markerRE.MatchString(text) {
				continue // code marker: kept here, pair handling in step 3
			}
			if keepPrefix != "" && strings.HasPrefix(content, keepPrefix) {
				continue // protected explanatory comment
			}
			codeCandidate := stripInnerLineComment(content)
			if useClassifier {
				if codeCandidate != "" && !strings.Contains(codeCandidate, "://") {
					candidates[ln] = commentedCodeLine{ln: ln, cand: codeCandidate, tok: tok}
				}
				continue
			}
			if !linesAllChanged(changedLines, ln, ln) {
				continue
			}
			if codeCandidate != "" && !strings.Contains(codeCandidate, "://") && commentedRE.MatchString(codeCandidate) {
				markCode(ln, tok)
			}
		}
	}
	if useClassifier {
		// Lines removed by the passes around this one disappear from the final
		// text, so they must not split a commented statement in this pass; otherwise
		// a second pass would join them and remove more.
		transparent := map[int]bool{}
		for ln := range removedLines {
			transparent[ln] = true
		}
		for _, p := range emptyMarkerPairs(body, changedLines, cfg) {
			transparent[p.openLine] = true
			transparent[p.closeLine] = true
		}
		for _, run := range commentedCodeRuns(candidates, transparent, len(lines)) {
			for _, c := range dropCommentedCodeRun(run, changedLines) {
				markCode(c.ln, c.tok)
			}
		}
		sort.SliceStable(removals, func(a, b int) bool { return removals[a].start < removals[b].start })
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

// commentedCodeLine is a pure "//" comment line that may hold commented-out code.
// cand is its text after stripInnerLineComment.
type commentedCodeLine struct {
	ln   int
	cand string
	tok  cal.Token
}

// maxCommentedCodeSpan bounds how many consecutive comment lines are joined when
// looking for a multi-line commented-out statement.
const maxCommentedCodeSpan = 12

// commentedCodeRuns groups candidate comment lines into runs. A run ends at any
// line that is neither a candidate nor transparent (code, blank, marker that
// stays, protected or non-candidate comment). Transparent lines are skipped.
func commentedCodeRuns(candidates map[int]commentedCodeLine, transparent map[int]bool, nLines int) [][]commentedCodeLine {
	var runs [][]commentedCodeLine
	var cur []commentedCodeLine
	for ln := 1; ln <= nLines; ln++ {
		if transparent[ln] {
			continue
		}
		c, ok := candidates[ln]
		if !ok {
			if len(cur) > 0 {
				runs = append(runs, cur)
				cur = nil
			}
			continue
		}
		cur = append(cur, c)
	}
	if len(cur) > 0 {
		runs = append(runs, cur)
	}
	return runs
}

// dropCommentedCodeRun returns the lines of one run that are commented-out code.
// A line is dropped when it is code alone, or when it starts a statement that
// continues over the following lines and the joined text is code. Dropping lines
// can make the lines around them adjacent, so the run is re-scanned until no
// further line is dropped; this keeps a second cleanup pass a no-op.
func dropCommentedCodeRun(run []commentedCodeLine, changed map[int]bool) []commentedCodeLine {
	var dropped []commentedCodeLine
	live := run
	for {
		mark := make([]bool, len(live))
		hit := false
		for i := 0; i < len(live); {
			if commentedCodeNeedsContinuation(live[i].cand) {
				if j := multilineCommentedCodeEnd(live, i); j > i && commentLinesChanged(changed, live[i:j+1]) {
					for k := i; k <= j; k++ {
						mark[k] = true
					}
					hit = true
					i = j + 1
					continue
				}
			}
			if commentLinesChanged(changed, live[i:i+1]) && isCommentedCALCode(live[i].cand) {
				mark[i] = true
				hit = true
			}
			i++
		}
		if !hit {
			return dropped
		}
		next := make([]commentedCodeLine, 0, len(live))
		for k, c := range live {
			if mark[k] {
				dropped = append(dropped, c)
			} else {
				next = append(next, c)
			}
		}
		live = next
	}
}

// multilineCommentedCodeEnd returns the index of the last line of the shortest
// group starting at lines[i] that is commented-out code, or -1. Lines are joined
// while the text still needs continuation.
func multilineCommentedCodeEnd(lines []commentedCodeLine, i int) int {
	text := lines[i].cand
	for j := i + 1; j < len(lines) && j-i < maxCommentedCodeSpan; j++ {
		text += "\n" + lines[j].cand
		if isCommentedCALCode(text) {
			return j
		}
		if !commentedCodeNeedsContinuation(text) {
			return -1
		}
	}
	return -1
}

func commentLinesChanged(changed map[int]bool, group []commentedCodeLine) bool {
	if changed == nil {
		return true
	}
	for _, c := range group {
		if !changed[c.ln] {
			return false
		}
	}
	return true
}

// commentedCodeNeedsContinuation reports whether text is an unfinished C/AL
// fragment: unclosed ( or [, a trailing operator or comma, or an IF/WHILE/FOR/
// WITH/CASE header without its THEN/DO/OF.
func commentedCodeNeedsContinuation(text string) bool {
	s := strings.TrimSpace(text)
	if s == "" {
		return false
	}
	if commentBracketDepth(s) > 0 || endsWithContinuationOp(s) {
		return true
	}
	word, _ := splitLeadingWord(s)
	switch strings.ToUpper(word) {
	case "IF":
		return len(commentWordOffsets(s, "THEN")) == 0
	case "WHILE", "WITH", "FOR":
		return len(commentWordOffsets(s, "DO")) == 0
	case "CASE":
		return !hasTrailingWord(s, "OF")
	}
	return false
}

var commentContinuationOps = []string{":=", "+=", "-=", "*=", "/=", "<>", "<=", ">=", "=", "<", ">", "+", "-", "*", "/", ","}

func endsWithContinuationOp(s string) bool {
	for _, op := range commentContinuationOps {
		if strings.HasSuffix(s, op) {
			return true
		}
	}
	return hasTrailingWord(s, "AND") || hasTrailingWord(s, "OR") || hasTrailingWord(s, "XOR")
}

// isCommentedCALCode reports whether the text of a "//" comment (already stripped
// of its prefix and any nested "//" tail) is valid C/AL code from its first
// character. Prose, URLs and anything that does not parse are not code.
func isCommentedCALCode(snippet string) bool {
	s := strings.TrimSpace(snippet)
	if s == "" || strings.Contains(s, "://") {
		return false
	}
	if isStructuralKeywordLine(s) {
		return true
	}
	word, rest := splitLeadingWord(s)
	switch strings.ToUpper(word) {
	case "IF":
		return isCommentedIfHeader(rest)
	case "WHILE", "WITH":
		return isCommentedDoHeader(rest)
	case "FOR":
		return isCommentedForHeader(rest)
	case "CASE":
		return isCommentedCaseHeader(rest)
	case "UNTIL":
		return isCommentedUntil(rest)
	case "THEN", "ELSE":
		return isOptionalBodyTail(rest)
	}
	return isStatementCommentedCode(s)
}

func isStructuralKeywordLine(s string) bool {
	t := strings.TrimSpace(strings.TrimSuffix(s, ";"))
	if t == "" {
		return false
	}
	for _, w := range strings.Fields(t) {
		switch strings.ToUpper(w) {
		case "BEGIN", "END", "REPEAT", "ELSE", "THEN", "EXIT":
		default:
			return false
		}
	}
	return true
}

// isCommentedIfHeader accepts "IF <cond> THEN [<body>]" and a multi-line
// "IF <cond>" whose condition is clearly code (see isCodeLikeCondition).
func isCommentedIfHeader(rest string) bool {
	offs := commentWordOffsets(rest, "THEN")
	if len(offs) == 0 {
		return isCodeLikeCondition(rest)
	}
	for _, k := range offs {
		if isExprClean(rest[:k]) {
			return isOptionalBodyTail(rest[k+len("THEN"):])
		}
	}
	return false
}

func isCommentedDoHeader(rest string) bool {
	for _, k := range commentWordOffsets(rest, "DO") {
		if isExprClean(rest[:k]) {
			return isOptionalBodyTail(rest[k+len("DO"):])
		}
	}
	return false
}

func isCommentedForHeader(rest string) bool {
	for _, k := range commentWordOffsets(rest, "DO") {
		stmts, diags := syntax.ParseCodeSnippet("FOR " + strings.TrimSpace(rest[:k]) + " DO ;")
		if len(diags) == 0 && len(stmts) == 1 && stmts[0].Kind == syntax.KindForStmt {
			return isOptionalBodyTail(rest[k+len("DO"):])
		}
	}
	return false
}

func isCommentedCaseHeader(rest string) bool {
	t := strings.TrimSpace(rest)
	if !hasTrailingWord(t, "OF") {
		return false
	}
	return isExprClean(t[:len(t)-len("OF")])
}

func isCommentedUntil(rest string) bool {
	c := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(rest), ";"))
	if c == "" || isSingleWord(c) {
		return false
	}
	return isExprClean(c)
}

// isOptionalBodyTail accepts the statement following THEN / ELSE / DO when it is
// absent (a bare header), a lone ';', or itself commented-out code.
func isOptionalBodyTail(tail string) bool {
	t := strings.TrimSpace(tail)
	if t == "" || t == ";" {
		return true
	}
	return isCommentedCALCode(t)
}

// isCodeLikeCondition accepts an IF condition without THEN only when it is a
// valid expression that is clearly code: it has a parenthesis, a dot, a
// comparison operator, a bracket or IN. A lone word is prose.
func isCodeLikeCondition(cond string) bool {
	c := strings.TrimSpace(cond)
	if !isExprClean(c) {
		return false
	}
	return strings.ContainsAny(c, "()<>=.[") || len(commentWordOffsets(c, "IN")) > 0
}

// isStatementCommentedCode parses s as statements. Every statement must be a
// complete C/AL statement: a control or assignment statement, or a call that is
// terminated by ';' or is a parenthesised call (see isParenCallStatement).
func isStatementCommentedCode(s string) bool {
	stmts, diags := syntax.ParseCodeSnippet(s)
	if len(diags) > 0 || len(stmts) == 0 {
		return false
	}
	for _, st := range stmts {
		switch st.Kind {
		case syntax.KindAssignStmt, syntax.KindExitStmt, syntax.KindIfStmt, syntax.KindForStmt,
			syntax.KindWhileStmt, syntax.KindRepeatStmt, syntax.KindWithStmt, syntax.KindCaseStmt,
			syntax.KindBlock:
		case syntax.KindCallStmt:
			if !strings.HasPrefix(strings.TrimSpace(s[st.End:]), ";") && !isParenCallStatement(st) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// isParenCallStatement reports whether a call statement without ';' is a
// parenthesised call such as "A.B.C(1, 2)": the name chain is directly followed
// by '(', the call closes at the end of the statement, and no unquoted
// ident-ident minus appears (rejects prose such as "mime-type").
func isParenCallStatement(st *syntax.Node) bool {
	var sig []syntax.Token
	for _, t := range st.Tokens {
		if !t.IsTrivia() && t.Kind != syntax.TokEOF {
			sig = append(sig, t)
		}
	}
	if len(sig) < 3 || sig[len(sig)-1].Kind != syntax.TokRParen {
		return false
	}
	i := 0
	for {
		if i >= len(sig) || (sig[i].Kind != syntax.TokIdent && sig[i].Kind != syntax.TokQuotedIdent) {
			return false
		}
		i++
		if i < len(sig) && sig[i].Kind == syntax.TokDot {
			i++
			continue
		}
		break
	}
	if i >= len(sig) || sig[i].Kind != syntax.TokLParen || sig[i].Start != sig[i-1].End {
		return false
	}
	for k := 1; k+1 < len(sig); k++ {
		if sig[k].Kind == syntax.TokMinus && sig[k-1].Kind == syntax.TokIdent && sig[k+1].Kind == syntax.TokIdent &&
			sig[k-1].End == sig[k].Start && sig[k].End == sig[k+1].Start {
			return false
		}
	}
	return true
}

func isExprClean(src string) bool {
	node, diags := syntax.ParseExprSnippet(src)
	return node != nil && len(diags) == 0
}

func isSingleWord(s string) bool {
	for i := 0; i < len(s); i++ {
		if !isCommentIdentByte(s[i]) {
			return false
		}
	}
	return s != ""
}

func isCommentIdentByte(b byte) bool {
	return b == '_' || b >= 0x80 || (b >= '0' && b <= '9') || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

// splitLeadingWord splits s into its leading identifier-like word and the
// trimmed rest.
func splitLeadingWord(s string) (string, string) {
	i := 0
	for i < len(s) && isCommentIdentByte(s[i]) {
		i++
	}
	return s[:i], strings.TrimSpace(s[i:])
}

func hasTrailingWord(s, word string) bool {
	if len(s) < len(word) || !strings.EqualFold(s[len(s)-len(word):], word) {
		return false
	}
	start := len(s) - len(word)
	return start == 0 || !isCommentIdentByte(s[start-1])
}

// skipCommentQuoted returns the index just after the quoted literal that starts
// at s[i] ('...' or "..."; a doubled quote is an escape). Unclosed literals run
// to the end of s.
func skipCommentQuoted(s string, i int) int {
	q := s[i]
	i++
	for i < len(s) {
		if s[i] == q {
			if i+1 < len(s) && s[i+1] == q {
				i += 2
				continue
			}
			return i + 1
		}
		i++
	}
	return len(s)
}

// commentWordOffsets returns the byte offsets of whole-word, case-insensitive
// occurrences of word in s that lie outside quoted literals.
func commentWordOffsets(s, word string) []int {
	var out []int
	for i := 0; i < len(s); {
		if s[i] == '\'' || s[i] == '"' {
			i = skipCommentQuoted(s, i)
			continue
		}
		end := i + len(word)
		if end <= len(s) && strings.EqualFold(s[i:end], word) &&
			(i == 0 || !isCommentIdentByte(s[i-1])) && (end == len(s) || !isCommentIdentByte(s[end])) {
			out = append(out, i)
		}
		i++
	}
	return out
}

// commentBracketDepth returns the count of unclosed ( and [ outside quoted
// literals; a negative value means more closing brackets than opening ones.
func commentBracketDepth(s string) int {
	depth := 0
	for i := 0; i < len(s); {
		switch s[i] {
		case '\'', '"':
			i = skipCommentQuoted(s, i)
			continue
		case '(', '[':
			depth++
		case ')', ']':
			depth--
		}
		i++
	}
	return depth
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

// markerPair is a "<<" marker line and its matching ">>" line (1-based) that
// cleanup step 3 removes.
type markerPair struct {
	openLine, closeLine int
}

// emptyMarkerPairs returns the matching marker pairs whose interior holds no code
// and no protected comment. Step 2 never removes marker lines, code or protected
// comments, so the pairs are the same before and after the commented-code removals.
func emptyMarkerPairs(body string, changedLines map[int]bool, cfg *config.Config) []markerPair {
	if !strings.Contains(body, "//") || (!strings.Contains(body, "<<") && !strings.Contains(body, ">>")) {
		return nil
	}
	markerRE, _ := cfg.Comments.Patterns()
	if markerRE == nil {
		return nil
	}
	keepPrefix := cfg.Comments.KeepCommentPrefix

	lines := splitLinesKeepEOL(body)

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
		return nil
	}

	codeLine := map[int]bool{}
	for _, tok := range cal.Lex(body) {
		if tok.IsTrivia() || tok.Kind == cal.TokEOF {
			continue
		}
		codeLine[tok.Line] = true
	}

	var pairs []markerPair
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
			pairs = append(pairs, markerPair{openLine: open.line, closeLine: m.line})
			break
		}
	}
	return pairs
}

func removeEmptyMarkerPairsDetailed(body string, changedLines map[int]bool, cfg *config.Config, obj *objectfile.ObjectFile, fileBaseOffset int) (string, []textEdit, []Diagnostic) {
	pairs := emptyMarkerPairs(body, changedLines, cfg)
	if len(pairs) == 0 {
		return body, nil, nil
	}
	lines := splitLinesKeepEOL(body)
	lineStart := make([]int, len(lines)+1)
	for i, l := range lines {
		lineStart[i+1] = lineStart[i] + len(l)
	}

	edits := make([]textEdit, 0, 2*len(pairs))
	firstPairLine := 0
	for _, p := range pairs {
		edits = append(edits,
			textEdit{start: lineStart[p.openLine-1], end: lineStart[p.openLine], newText: ""},
			textEdit{start: lineStart[p.closeLine-1], end: lineStart[p.closeLine], newText: ""})
		if firstPairLine == 0 || p.openLine < firstPairLine {
			firstPairLine = p.openLine
		}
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
		i18n.MsgCAL035RemovedMarkerPairs, len(pairs))}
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
