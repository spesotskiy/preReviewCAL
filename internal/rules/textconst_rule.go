package rules

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/objectfile"
)

// tcFrame is one enclosing call/bracket context while scanning a body.
type tcFrame struct {
	fn     string // uppercase name of the called function ("DIALOG.UPDATE" -> "UPDATE")
	argIdx int    // current top-level argument index inside the call
	excl   bool   // frame excludes its string literals (technical function / IN list)
	inList bool   // bracket list introduced by IN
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
// Skipped: literals without spaces ('', 'OPEN', 'Selection', '<>0', 'NAV-46640'),
// all-uppercase/punctuation codes ('SOME CODE 5') and placeholder templates with no
// letters ('%1 %2 - %3, %4, %5'); CASE labels, comparison operands and IN-lists;
// technical contexts (SETFILTER, SETRANGE, 3rd argument of FORMAT, CALCDATE,
// DELCHR, CONVERTSTR, STRPOS) and configured excludeFunctions/excludePatterns.
//
// Identical (value, suffix) pairs are deduplicated; existing global TextConst
// declarations are reused. The pass runs after CAL004 (no name/@ID collisions) and
// before the formatting rules (CAL030-CAL034).
func runHardcodedTextConstRule(obj *objectfile.ObjectFile, cfg *config.Config, fscope *diffscope.FileScope) ([]objectfile.SpanEdit, []Diagnostic) {
	if obj.Code == nil {
		return nil, nil
	}
	if cfg.TextConst.SkipTestObjects() &&
		(strings.EqualFold(obj.ObjectSubtype, "Test") || strings.EqualFold(obj.ObjectSubtype, "TestRunner")) {
		return nil, nil
	}
	cs := cal.ParseCodeSection(obj.Code.Raw)
	osym := buildObjectSymbols(obj, cs)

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
	exclRes := compileExcludePatterns(cfg.TextConst.ExcludePatterns)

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
		td := cal.ParseTrigger(tr.Raw)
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

	liftBody := func(body string, changed map[int]bool) string {
		tokens := cal.Lex(body)
		var stack []*tcFrame
		var edits []textEdit

		for i, tok := range tokens {
			switch tok.Kind {
			case cal.TokLParen:
				fn, qualFn := "", ""
				if prev := cal.PrevCode(tokens, i-1); prev != -1 &&
					(tokens[prev].Kind == cal.TokIdent || tokens[prev].Kind == cal.TokQuotedIdent) {
					fn = strings.ToUpper(tokens[prev].IdentName())
					dot := cal.PrevCode(tokens, prev-1)
					if dot != -1 && tokens[dot].Kind == cal.TokDot {
						rcv := cal.PrevCode(tokens, dot-1)
						if rcv != -1 && (tokens[rcv].Kind == cal.TokIdent || tokens[rcv].Kind == cal.TokQuotedIdent) {
							qualFn = strings.ToUpper(tokens[rcv].IdentName()) + "." + fn
						}
					}
				}
				stack = append(stack, &tcFrame{fn: fn, excl: excludedFn(fn, qualFn)})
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

			if tok.Kind != cal.TokString {
				continue
			}
			if changed != nil && !changed[tok.Line] {
				continue
			}
			value := unquoteCALString(tok.Text)
			if !literalWorthLifting(value) {
				continue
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
				continue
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
		}
		return applyTextEdits(body, edits)
	}

	var spanEdits []objectfile.SpanEdit
	var codeEdits []textEdit

	// Embedded triggers.
	for _, tr := range obj.Triggers {
		us := fscope.TriggerScope(tr)
		if us.Mode == diffscope.ModeSkip {
			continue
		}
		td := cal.ParseTrigger(tr.Raw)
		if td.BodyStart < 0 || td.BodyEnd <= td.BodyStart {
			continue
		}
		body := tr.Raw[td.BodyStart:td.BodyEnd]
		var changed map[int]bool
		if us.Mode == diffscope.ModePartial {
			changed = us.ChangedBodyLines(body)
		}
		if newBody := liftBody(body, changed); newBody != body {
			spanEdits = append(spanEdits, objectfile.SpanEdit{
				Start:   tr.StartOffset + td.BodyStart,
				End:     tr.StartOffset + td.BodyEnd,
				NewText: newBody,
			})
		}
	}

	// CODE procedures.
	for _, proc := range cs.Procedures {
		us := fscope.ProcScope(proc)
		if us.Mode == diffscope.ModeSkip {
			continue
		}
		if proc.BodyStart < 0 || proc.BodyEnd <= proc.BodyStart {
			continue
		}
		body := obj.Code.Raw[proc.BodyStart:proc.BodyEnd]
		var changed map[int]bool
		if us.Mode == diffscope.ModePartial {
			changed = us.ChangedBodyLines(body)
		}
		if newBody := liftBody(body, changed); newBody != body {
			codeEdits = append(codeEdits, textEdit{
				start:   proc.BodyStart,
				end:     proc.BodyEnd,
				newText: newBody,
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
		spanEdits = append(spanEdits, objectfile.SpanEdit{
			Start:   obj.Code.StartOffset,
			End:     obj.Code.EndOffset,
			NewText: applyTextEdits(obj.Code.Raw, codeEdits),
		})
	}

	diags := []Diagnostic{{
		Rule:     config.RuleHardcodedTextConst,
		Severity: SeverityInfo,
		Line:     obj.LineOfOffset(obj.Code.StartOffset),
		Message:  fmt.Sprintf("moved %d hardcoded string literal(s) to global TextConst (%d new declaration(s))", nReplaced, len(declLines)),
		Fixed:    true,
	}}
	return spanEdits, diags
}

// detectTextConstSuffix picks Err/Qst/Msg by the nearest enclosing call
// (Err/Qst take priority over the default Msg).
func detectTextConstSuffix(stack []*tcFrame) string {
	priority := []struct {
		names  []string
		suffix string
	}{
		{[]string{"ERROR", "FIELDERROR"}, "Err"},
		{[]string{"CONFIRM"}, "Qst"},
		{[]string{"MESSAGE", "STRSUBSTNO", "STRMENU", "UPDATE", "SHOW"}, "Msg"},
	}
	for _, p := range priority {
		for k := len(stack) - 1; k >= 0; k-- {
			for _, n := range p.names {
				if stack[k].fn == n {
					return p.suffix
				}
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

func compileExcludePatterns(pats []string) []*regexp.Regexp {
	var res []*regexp.Regexp
	for _, p := range pats {
		if re, err := regexp.Compile(p); err == nil {
			res = append(res, re)
		}
	}
	return res
}
