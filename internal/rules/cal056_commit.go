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

// CAL056 (AL LC0002 adapted for NAV 2017 C/AL): every unqualified built-in
// COMMIT call ("COMMIT;" / "COMMIT();") must be justified by an explanatory
// comment - either on the same (trailing) line or on the line(s) directly
// above it. Pure change markers (comments.codeMarkerPattern, e.g.
// "// LCG PSY NAV-12345 01.01.2026 <<") do NOT count as an explanation, but a
// marker line directly above COMMIT is skipped and the walk continues upward.
//
// Read-only rule: diagnostics are emitted on the final transformed file in
// Pass 10 (engine) and the file bytes are never modified (Fixed: false).
//
// Skipped (never reported):
//   - member/scope-qualified calls: Trans.Commit(), Record::Commit...
//   - "commit" declared as a variable/parameter/field in scope, and any
//     "commit :=" assignment;
//   - occurrences inside comments and string literals (token-based scan);
//   - diff-scoped units in ModeSkip and lines not in ChangedBodyLines (ModePartial).
func runCommitCommentCheck(obj *objectfile.ObjectFile, cfg *config.Config, fscope *diffscope.FileScope) []Diagnostic {
	return runCommitCommentCheckWithCache(obj, cfg, fscope, nil)
}

func runCommitCommentCheckWithCache(obj *objectfile.ObjectFile, cfg *config.Config, fscope *diffscope.FileScope, cache *unitBodyCache) []Diagnostic {
	if !cfg.IsRuleEnabled(config.RuleCommitComment) {
		return nil
	}
	markerRE, _ := cfg.Comments.Patterns()

	var cs *cal.CodeSection
	if obj.Code != nil {
		cs = obj.CodeSection()
	}
	osym := cache.symbolsFor(obj, cs)

	var diags []Diagnostic

	// Embedded triggers: body slice start computed identically to runOverlongLineCheck.
	for ti, tr := range obj.Triggers {
		us := fscope.TriggerScope(tr)
		if us.Mode == diffscope.ModeSkip {
			continue
		}
		td := obj.ParseTrigger(tr)
		bodySliceStart, bodyEnd := triggerBodySpan(tr, td)
		if bodySliceStart < 0 || bodyEnd <= bodySliceStart {
			continue
		}
		body := tr.Raw[bodySliceStart:bodyEnd]
		var changedLines map[int]bool
		if us.Mode == diffscope.ModePartial {
			changedLines = us.ChangedBodyLines(body)
		}
		scope := cache.scopeForUnit(obj, unitTrigger, ti, nil, nil, td.LocalVars, osym)
		diags = append(diags, checkCommitCommentsInBodyWithCache(body, tr.StartOffset+bodySliceStart, obj, scope, changedLines, markerRE, cache, unitTrigger, ti)...)
	}

	// CODE procedures.
	if cs != nil {
		for pi, proc := range cs.Procedures {
			us := fscope.ProcScope(proc)
			if us.Mode == diffscope.ModeSkip {
				continue
			}
			bodyLineStart, bodyEnd := procBodySpan(obj.Code.Raw, proc)
			if bodyLineStart < 0 || bodyEnd <= bodyLineStart {
				continue
			}
			body := obj.Code.Raw[bodyLineStart:bodyEnd]
			var changedLines map[int]bool
			if us.Mode == diffscope.ModePartial {
				changedLines = us.ChangedBodyLines(body)
			}
			scope := cache.scopeForUnit(obj, unitProcedure, pi, proc.Params, proc.ReturnVar, proc.LocalVars, osym)
			diags = append(diags, checkCommitCommentsInBodyWithCache(body, obj.Code.StartOffset+bodyLineStart, obj, scope, changedLines, markerRE, cache, unitProcedure, pi)...)
		}
	}

	return diags
}

// checkCommitCommentsInBody scans one BEGIN..END body slice for unjustified
// unqualified COMMIT calls. fileBaseOffset is the byte offset of body[0] in
// obj.Raw (for exact 1-based output line numbers); changedLines is non-nil only
// in diff ModePartial (emit only on changed lines).
func checkCommitCommentsInBody(body string, fileBaseOffset int, obj *objectfile.ObjectFile, scope *localScope, changedLines map[int]bool, markerRE *regexp.Regexp) []Diagnostic {
	return checkCommitCommentsInBodyWithCache(body, fileBaseOffset, obj, scope, changedLines, markerRE, nil, 0, 0)
}

func checkCommitCommentsInBodyWithCache(body string, fileBaseOffset int, obj *objectfile.ObjectFile, scope *localScope, changedLines map[int]bool, markerRE *regexp.Regexp, cache *unitBodyCache, kind unitKind, index int) []Diagnostic {
	if !bodyMayContainCommit(body) {
		return nil
	}
	var tokens []cal.Token
	if cache != nil {
		tokens = cache.tokensForUnit(obj, kind, index, body)
	} else {
		tokens = cal.Lex(body)
	}
	lines := splitLinesKeepEOL(body)
	lineComments, blockCover, codeLine := buildCommentMaps(tokens)

	var diags []Diagnostic
	for i := range tokens {
		tok := &tokens[i]
		if tok.Kind != cal.TokIdent || !strings.EqualFold(tok.Text, "COMMIT") {
			continue
		}
		if isMemberAccess(tokens, i) {
			continue
		}
		if scope.knownName("commit") {
			continue
		}
		// Statement position only: preceded by a statement boundary, so reads
		// like 'X := COMMIT;' are not call statements.
		if prev := cal.PrevCode(tokens, i-1); prev != -1 && !isStatementBoundaryToken(&tokens[prev]) {
			continue
		}
		next := cal.NextCode(tokens, i+1)
		if next == -1 {
			continue
		}
		switch tokens[next].Kind {
		case cal.TokSemi:
			// COMMIT;
		case cal.TokLParen:
			// COMMIT(); (only the empty-paren call form)
			rp := cal.NextCode(tokens, next+1)
			if rp == -1 || tokens[rp].Kind != cal.TokRParen {
				continue
			}
			if semi := cal.NextCode(tokens, rp+1); semi == -1 || tokens[semi].Kind != cal.TokSemi {
				continue
			}
		default:
			continue
		}

		if changedLines != nil && !changedLines[tok.Line] {
			continue
		}
		if commitJustified(tokens, lineComments, blockCover, codeLine, lines, tok.Line, markerRE) {
			continue
		}
		diags = append(diags, newDiag(config.RuleCommitComment, SeverityWarning,
			obj.LineOfOffset(fileBaseOffset+tok.Start), false, i18n.MsgCAL056CommitNoComment).
			withSpan(fileBaseOffset+tok.Start, fileBaseOffset+tok.End))
	}
	return diags
}

// bodyMayContainCommit reports whether body contains "commit" in any ASCII
// letter case. An identifier that equals COMMIT case-insensitively must contain
// these bytes, so a false result proves that no COMMIT token exists.
func bodyMayContainCommit(body string) bool {
	const word = "commit"
	for i := 0; i+len(word) <= len(body); i++ {
		j := 0
		for j < len(word) && asciiLower(body[i+j]) == word[j] {
			j++
		}
		if j == len(word) {
			return true
		}
	}
	return false
}

func asciiLower(c byte) byte {
	if 'A' <= c && c <= 'Z' {
		return c + ('a' - 'A')
	}
	return c
}

// buildCommentMaps indexes a body's tokens for commitJustified: line comments
// per line, the first block comment covering each line, and the lines that
// carry code.
func buildCommentMaps(tokens []cal.Token) (lineComments map[int][]int, blockCover map[int]int, codeLine map[int]bool) {
	codeLine = make(map[int]bool)
	lineComments = make(map[int][]int) // 1-based line -> TokLineComment indices on it
	blockCover = make(map[int]int)     // 1-based line -> first TokBlockComment token covering it
	for idx, tok := range tokens {
		switch tok.Kind {
		case cal.TokLineComment:
			lineComments[tok.Line] = append(lineComments[tok.Line], idx)
		case cal.TokBlockComment:
			last := tok.Line + strings.Count(tok.Text, "\n")
			for ln := tok.Line; ln <= last; ln++ {
				if _, dup := blockCover[ln]; !dup {
					blockCover[ln] = idx
				}
			}
		default:
			if !tok.IsTrivia() {
				codeLine[tok.Line] = true
			}
		}
	}
	return lineComments, blockCover, codeLine
}

// commitJustified reports whether the COMMIT on commitLine has an explanatory
// comment on the same line (check 1) or leading on the line(s) directly above
// it (check 2, pure marker lines are skipped while walking up).
func commitJustified(tokens []cal.Token, lineComments map[int][]int, blockCover map[int]int, codeLine map[int]bool, lines []string, commitLine int, markerRE *regexp.Regexp) bool {
	// Check 1: trailing comment on the COMMIT line itself.
	for _, idx := range lineComments[commitLine] {
		if explanatoryLineComment(tokens[idx].Text, markerRE) {
			return true
		}
	}
	if idx, ok := blockCover[commitLine]; ok && tokens[idx].Line == commitLine && blockCommentInnerText(tokens[idx].Text) != "" {
		return true
	}

	// Check 2: walk upward from the line directly above the COMMIT.
	for ln := commitLine - 1; ln >= 1; ln-- {
		if codeLine[ln] {
			break
		}
		text, _ := splitLineEOL(lines[ln-1])
		trimmed := strings.TrimSpace(text)
		if trimmed == "" {
			break // blank line separates the comment from the COMMIT
		}
		if strings.HasPrefix(trimmed, "//") {
			if markerRE != nil && markerRE.MatchString(trimmed) {
				continue // pure change marker: keep walking up
			}
			if strings.TrimSpace(trimmed[2:]) != "" {
				return true
			}
			break // empty "//" line: not an explanation
		}
		if idx, ok := blockCover[ln]; ok {
			if blockCommentInnerText(tokens[idx].Text) != "" {
				return true
			}
			break
		}
		break
	}
	return false
}

// isStatementBoundaryToken reports whether tok can directly precede a new
// statement (so a following bare COMMIT is a call statement, not a read).
func isStatementBoundaryToken(tok *cal.Token) bool {
	if tok.Kind == cal.TokSemi {
		return true
	}
	for _, w := range []string{"BEGIN", "ELSE", "THEN", "DO", "REPEAT"} {
		if tok.IsWord(w) {
			return true
		}
	}
	return false
}

// explanatoryLineComment reports whether a "//" comment token carries real text
// and is not purely a change marker.
func explanatoryLineComment(text string, markerRE *regexp.Regexp) bool {
	trimmed := strings.TrimSpace(text)
	if !strings.HasPrefix(trimmed, "//") {
		return false
	}
	if strings.TrimSpace(trimmed[2:]) == "" {
		return false
	}
	if markerRE != nil && markerRE.MatchString(trimmed) {
		return false
	}
	return true
}

// blockCommentInnerText returns the normalized text inside a "{...}" comment
// token (brace-only and blank lines dropped), or "" when it carries no text.
func blockCommentInnerText(text string) string {
	inner := strings.TrimSpace(text)
	inner = strings.TrimPrefix(inner, "{")
	inner = strings.TrimSuffix(inner, "}")
	var parts []string
	for _, ln := range strings.Split(inner, "\n") {
		t := strings.TrimSpace(strings.Trim(ln, "\r"))
		if t == "" || t == "{" || t == "}" {
			continue
		}
		parts = append(parts, t)
	}
	return strings.Join(parts, " ")
}
