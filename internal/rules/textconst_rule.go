package rules

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/objectfile"
)

// tcFrame is one enclosing call/bracket context while scanning a body.
type tcFrame struct {
	open      int    // opening token index in the current body
	fn        string // uppercase name of the called function ("DIALOG.UPDATE" -> "UPDATE")
	argIdx    int    // current top-level argument index inside the call
	qualified bool   // call has a receiver ("Recv.FN(...)")
	excl      bool   // frame excludes its string literals (technical function / IN list)
	inList    bool   // bracket list introduced by IN
}

// runHardcodedTextConstRule implements CAL006 (task 6.4): string literals used in
// expressions are lifted into numbered global TextConst declarations:
//
//	STRSUBSTNO('Документ номер %1', DocNo) -> STRSUBSTNO(TextConst1Msg, DocNo)
//	global VAR: TextConst1Msg@<NextID> : TextConst 'ENU=Документ номер %1;RUS=Документ номер %1';
//
// Suffix by the enclosing call: ERROR/FIELDERROR -> Err, CONFIRM -> Qst,
// MESSAGE/STRSUBSTNO/STRMENU/DIALOG.* and other expressions -> Msg.
//
// Skipped: literals without spaces (”, 'OPEN', 'Selection', '<>0', 'NAV-46640'),
// all-uppercase/punctuation codes ('SOME CODE 5') and placeholder templates with no
// letters ('%1 %2 - %3, %4, %5'); CASE labels, comparison operands and IN-lists;
// technical contexts (SETFILTER, SETRANGE, 3rd argument of FORMAT, CALCDATE,
// DELCHR, CONVERTSTR, STRPOS) and configured excludeFunctions/excludePatterns.
//
// Identical (value, suffix) pairs are deduplicated; existing global TextConst
// declarations are reused. The pass runs after CAL004 (no name/@ID collisions) and
// before the formatting rules (CAL030-CAL034).
func runHardcodedTextConstRule(obj *objectfile.ObjectFile, cfg *config.Config, fscope *diffscope.FileScope) ([]objectfile.SpanEdit, []Diagnostic) {
	return runHardcodedTextConstRuleWithCache(obj, cfg, fscope, nil)
}

func runHardcodedTextConstRuleWithCache(obj *objectfile.ObjectFile, cfg *config.Config, fscope *diffscope.FileScope, cache *unitBodyCache) ([]objectfile.SpanEdit, []Diagnostic) {
	if obj.Code == nil {
		return nil, nil
	}
	if cfg.TextConst.SkipTestObjects() &&
		(strings.EqualFold(obj.ObjectSubtype, "Test") || strings.EqualFold(obj.ObjectSubtype, "TestRunner")) {
		return nil, nil
	}
	cs := obj.CodeSection()
	osym := cache.symbolsFor(obj, cs)

	langs := cfg.TextConst.Languages
	if len(langs) == 0 {
		langs = config.DefaultTextConst().Languages
	}
	exclFuncs := map[string]bool{}
	var exclPrefixes []string
	addExcl := func(f string) {
		fu := strings.ToUpper(f)
		if strings.HasSuffix(fu, ".*") {
			exclPrefixes = append(exclPrefixes, strings.ToUpper(f[:len(f)-2])+".")
		} else {
			exclFuncs[fu] = true
		}
	}
	for _, f := range cfg.TextConst.ExcludeFunctions {
		addExcl(f)
	}
	for _, f := range config.DefaultTextConst().ExcludeFunctions {
		addExcl(f)
	}
	excludedFn := func(names ...string) bool {
		for _, n := range names {
			if n == "" {
				continue
			}
			if exclFuncs[n] {
				return true
			}
			for _, p := range exclPrefixes {
				if n == strings.TrimSuffix(p, ".") || strings.HasPrefix(n, p) {
					return true
				}
			}
		}
		return false
	}
	exclRes := cfg.TextConst.CompiledExcludes()

	occupied := map[string]bool{}
	for k := range osym.globals {
		occupied[k] = true
	}
	for k := range osym.procs {
		occupied[k] = true
	}
	for k := range osym.dataItems {
		occupied[k] = true
	}
	for k := range osym.ownFields {
		occupied[k] = true
	}
	for k := range obj.ExternalRefs {
		occupied[k] = true
	}
	for _, tr := range obj.Triggers {
		td := obj.ParseTrigger(tr)
		if td.LocalVars != nil {
			for _, lv := range td.LocalVars.Decls {
				occupied[strings.ToLower(lv.Name)] = true
			}
		}
	}
	for _, proc := range cs.Procedures {
		for _, p := range proc.Params {
			occupied[strings.ToLower(p.Name)] = true
		}
		if proc.ReturnVar != nil {
			occupied[strings.ToLower(proc.ReturnVar.Name)] = true
		}
		if proc.LocalVars != nil {
			for _, lv := range proc.LocalVars.Decls {
				occupied[strings.ToLower(lv.Name)] = true
			}
		}
	}

	nextID := 1000
	if cs.GlobalVars != nil {
		for _, gv := range cs.GlobalVars.Decls {
			if id, err := strconv.Atoi(gv.ID); err == nil && id >= nextID {
				nextID = id + 1
			}
		}
	}

	literalDeclBody := func(value string) string {
		parts := make([]string, 0, len(langs))
		for _, l := range langs {
			parts = append(parts, strings.ToUpper(l)+"="+formatTextConstValue(value))
		}
		// Outer C/AL single-quoted literal: double the single quotes.
		return strings.ReplaceAll(strings.Join(parts, ";"), "'", "''")
	}

	counter := 0
	claimName := func(suffix string) string {
		for {
			counter++
			name := fmt.Sprintf("TextConst%d%s", counter, suffix)
			if !occupied[strings.ToLower(name)] {
				occupied[strings.ToLower(name)] = true
				return name
			}
		}
	}

	findExisting := func(value, suffix string) (string, bool) {
		if cs.GlobalVars == nil {
			return "", false
		}
		want := "'" + literalDeclBody(value) + "'"
		for _, gv := range cs.GlobalVars.Decls {
			if !gv.IsTextConst || !strings.HasSuffix(strings.ToUpper(gv.Name), strings.ToUpper(suffix)) {
				continue
			}
			i := strings.Index(gv.TypeText, "'")
			if i >= 0 && strings.TrimSpace(gv.TypeText[i:]) == want {
				return gv.Name, true
			}
		}
		return "", false
	}

	byKey := map[string]string{}
	var declLines []string
	nReplaced := 0

	liftBody := func(tokens []cal.Token, changed map[int]bool) []textEdit {
		var edits []textEdit

		tcWalkFrames(tokens, excludedFn, func(i int, stack []*tcFrame) {
			tok := tokens[i]
			if tok.Kind != cal.TokString {
				return
			}
			if changed != nil && !changed[tok.Line] {
				return
			}
			value := unquoteCALString(tok.Text)
			if !literalWorthLifting(value) {
				return
			}

			skip := false
			for _, f := range stack {
				if f.excl || f.inList {
					skip = true
					break
				}
			}
			if !skip && len(stack) > 0 {
				top := stack[len(stack)-1]
				if top.fn == "FORMAT" && top.argIdx == 2 {
					skip = true
				}
			}
			if !skip {
				if prev := cal.PrevCode(tokens, i-1); prev != -1 {
					switch tokens[prev].Kind {
					case cal.TokEQ, cal.TokNE, cal.TokLT, cal.TokGT, cal.TokLE, cal.TokGE:
						skip = true
					}
				}
			}
			if !skip {
				if next := cal.NextCode(tokens, i+1); next != -1 {
					switch tokens[next].Kind {
					case cal.TokEQ, cal.TokNE, cal.TokLT, cal.TokGT, cal.TokLE, cal.TokGE, cal.TokRange:
						skip = true // comparison operand or '..' range bound
					}
				}
			}
			if !skip {
				if next := cal.NextCode(tokens, i+1); next != -1 && tokens[next].Kind == cal.TokColon {
					skip = true // CASE label
				}
			}
			if !skip {
				for _, re := range exclRes {
					if re.MatchString(value) {
						skip = true
						break
					}
				}
			}
			if skip {
				return
			}

			suffix := detectTextConstSuffix(stack)
			key := value + "\x00" + suffix
			name, ok := byKey[key]
			if !ok {
				if existing, found := findExisting(value, suffix); found {
					name = existing
				} else {
					name = claimName(suffix)
					declLines = append(declLines,
						fmt.Sprintf("      %s@%d : TextConst '%s';%s", name, nextID, literalDeclBody(value), obj.LineEnding))
					nextID++
				}
				byKey[key] = name
			}
			edits = append(edits, textEdit{start: tok.Start, end: tok.End, newText: name})
			nReplaced++
		})
		return edits
	}

	var spanEdits []objectfile.SpanEdit
	var codeEdits []textEdit
	firstStart, firstEnd := -1, -1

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
		body := tr.Raw[bodyStart:bodyEnd]
		var changed map[int]bool
		if us.Mode == diffscope.ModePartial {
			changed = us.ChangedBodyLines(body)
		}
		tokens := cache.tokensForUnit(obj, unitTrigger, ti, body)
		for _, ed := range liftBody(tokens, changed) {
			start := tr.StartOffset + bodyStart + ed.start
			end := tr.StartOffset + bodyStart + ed.end
			if firstStart < 0 || start < firstStart {
				firstStart, firstEnd = start, end
			}
			spanEdits = append(spanEdits, objectfile.SpanEdit{
				Start:   start,
				End:     end,
				NewText: ed.newText,
			})
		}
	}

	// CODE procedures.
	for pi, proc := range cs.Procedures {
		us := fscope.ProcScope(proc)
		if us.Mode == diffscope.ModeSkip {
			continue
		}
		bodyStart, bodyEnd := procBodySpan(obj.Code.Raw, proc)
		if bodyStart < 0 || bodyEnd <= bodyStart {
			continue
		}
		body := obj.Code.Raw[bodyStart:bodyEnd]
		var changed map[int]bool
		if us.Mode == diffscope.ModePartial {
			changed = us.ChangedBodyLines(body)
		}
		tokens := cache.tokensForUnit(obj, unitProcedure, pi, body)
		for _, ed := range liftBody(tokens, changed) {
			start := obj.Code.StartOffset + bodyStart + ed.start
			end := obj.Code.StartOffset + bodyStart + ed.end
			if firstStart < 0 || start < firstStart {
				firstStart, firstEnd = start, end
			}
			codeEdits = append(codeEdits, textEdit{
				start:   bodyStart + ed.start,
				end:     bodyStart + ed.end,
				newText: ed.newText,
			})
		}
	}

	if nReplaced == 0 {
		return spanEdits, nil
	}

	if len(declLines) > 0 {
		joined := strings.Join(declLines, "")
		if cs.GlobalVars != nil {
			codeEdits = append(codeEdits, textEdit{
				start:   cs.GlobalVars.EndOffset,
				end:     cs.GlobalVars.EndOffset,
				newText: joined,
			})
		} else {
			codeEdits = append(codeEdits, textEdit{
				start:   0,
				end:     0,
				newText: "    VAR" + obj.LineEnding + joined + obj.LineEnding,
			})
		}
	}
	if len(codeEdits) > 0 {
		spanEdits = append(spanEdits, textEditsToSpanEdits(obj.Code.Raw, obj.Code.StartOffset, codeEdits)...)
	}
	spanEdits = sortAndFilterSpanEdits(spanEdits)

	diagLine := obj.LineOfOffset(obj.Code.StartOffset)
	if firstStart >= 0 {
		diagLine = obj.LineOfOffset(firstStart)
	}
	diags := []Diagnostic{newDiag(config.RuleHardcodedTextConst, SeverityInfo,
		diagLine, true,
		i18n.MsgCAL006LiteralsLifted, nReplaced, len(declLines)).
		withSpan(firstStart, firstEnd)}
	return spanEdits, diags
}

// tcNoExclusions is the excludedFn of a scan that excludes no call.
func tcNoExclusions(...string) bool { return false }

// tcWalkFrames scans tokens while tracking the enclosing call and bracket frames.
// visit runs for every token that is not a bracket, comma or closing token and
// receives the frames enclosing it. excludedFn decides whether a call frame
// excludes its string literals.
func tcWalkFrames(tokens []cal.Token, excludedFn func(names ...string) bool, visit func(i int, stack []*tcFrame)) {
	var stack []*tcFrame
	for i, tok := range tokens {
		switch tok.Kind {
		case cal.TokLParen:
			fn, qualFn := "", ""
			qualified := false
			if prev := cal.PrevCode(tokens, i-1); prev != -1 &&
				(tokens[prev].Kind == cal.TokIdent || tokens[prev].Kind == cal.TokQuotedIdent) {
				qualified = tokens[prev].Kind == cal.TokQuotedIdent || isMemberAccess(tokens, prev)
				fn = strings.ToUpper(tokens[prev].IdentName())
				dot := cal.PrevCode(tokens, prev-1)
				if dot != -1 && tokens[dot].Kind == cal.TokDot {
					rcv := cal.PrevCode(tokens, dot-1)
					if rcv != -1 && (tokens[rcv].Kind == cal.TokIdent || tokens[rcv].Kind == cal.TokQuotedIdent) {
						qualFn = strings.ToUpper(tokens[rcv].IdentName()) + "." + fn
					}
				}
			}
			stack = append(stack, &tcFrame{open: i, fn: fn, qualified: qualified, excl: excludedFn(fn, qualFn)})
			continue
		case cal.TokRParen:
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
			continue
		case cal.TokComma:
			if len(stack) > 0 {
				stack[len(stack)-1].argIdx++
			}
			continue
		case cal.TokLBracket:
			in := false
			if prev := cal.PrevCode(tokens, i-1); prev != -1 && tokens[prev].IsWord("IN") {
				in = true
			}
			stack = append(stack, &tcFrame{inList: in, excl: in})
			continue
		case cal.TokRBracket:
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
			continue
		}
		visit(i, stack)
	}
}

// textConstCallSuffix is the shared call-to-suffix policy of CAL006 and CAL014:
// ERROR/FIELDERROR take Err, CONFIRM takes Qst, and MESSAGE, STRSUBSTNO, STRMENU,
// UPDATE and SHOW take Msg. Other callees have no TextConst role.
func textConstCallSuffix(fn string) (string, bool) {
	switch fn {
	case "ERROR", "FIELDERROR":
		return "Err", true
	case "CONFIRM":
		return "Qst", true
	case "MESSAGE", "STRSUBSTNO", "STRMENU", "UPDATE", "SHOW":
		return "Msg", true
	}
	return "", false
}

// detectTextConstSuffix picks Err/Qst/Msg by the enclosing calls
// (Err/Qst take priority over the default Msg).
func detectTextConstSuffix(stack []*tcFrame) string {
	for _, want := range []string{"Err", "Qst", "Msg"} {
		for k := len(stack) - 1; k >= 0; k-- {
			if suffix, ok := textConstCallSuffix(stack[k].fn); ok && suffix == want {
				return want
			}
		}
	}
	return "Msg"
}

// literalWorthLifting reports whether the literal content is UI text: it contains
// a space and at least one lowercase letter.
func literalWorthLifting(value string) bool {
	if value == "" || !strings.Contains(value, " ") {
		return false
	}
	for _, r := range value {
		if unicode.IsLower(r) {
			return true
		}
	}
	return false
}

func unquoteCALString(lit string) string {
	if len(lit) >= 2 && lit[0] == '\'' && lit[len(lit)-1] == '\'' {
		return strings.ReplaceAll(lit[1:len(lit)-1], "''", "'")
	}
	return lit
}

// formatTextConstValue renders one language-segment value in the real NAV 2017
// C/SIDE TextConst format: commas and '#' are NOT escaped; the value is wrapped in
// double quotes (with " doubled to "") only when it contains ';', '=' or '"' or
// has leading/trailing spaces. Single quotes are doubled later, when the whole
// declaration body becomes the outer C/AL '...' literal.
func formatTextConstValue(v string) string {
	needsQuotes := v == "" || strings.ContainsAny(v, ";=\"") ||
		strings.HasPrefix(v, " ") || strings.HasSuffix(v, " ")
	if !needsQuotes {
		return v
	}
	return `"` + strings.ReplaceAll(v, `"`, `""`) + `"`
}
