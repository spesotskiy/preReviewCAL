package rules

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/objectfile"
)

// CAL059 (AL AA0139 port, check-only): a Text/Code value whose static maximum
// length is known must not be written to a target with a smaller declared
// maximum length (assignment or VALIDATE field value argument), because NAV
// silently truncates it. Suggest COPYSTR instead:
//
//	Short := LongText;                         // Short=Text[50], LongText=Text (unlimited) -> warn
//	Short := '0123456789ABC';                  // length 13 > 10 -> warn
//	Short := COPYSTR(LongText, 1, MAXSTRLEN(Short));  // OK
//	Rec.VALIDATE("Code", SomeText100);         // "Code"=Code[20] -> warn
//
// Only statically resolvable lengths are compared (literals, bounded
// concatenations of literals, variable / TextConst / table-field sources,
// COPYSTR with a literal or MAXSTRLEN bound). Function results of unknown
// length (FORMAT, UPPERCASE, user procedures, ...) are never flagged.
//
// External Record fields are resolved through --symbols-dir when available
// (ws != nil); without a workspace index the rule still checks variables,
// literals and own-table fields and gracefully skips unknown external fields.
// The pass runs read-only in engine Pass 10 on the final object, emits no
// span edits and reports exact 1-based output line numbers. diff scoping
// follows runOverlongLineCheck: ModeSkip units are skipped entirely,
// ModePartial units only report on lines present in us.ChangedBodyLines(body).
func runStringTruncationCheck(obj *objectfile.ObjectFile, cfg *config.Config, ws *objectfile.WorkspaceIndex, fscope *diffscope.FileScope) []Diagnostic {
	if !cfg.IsRuleEnabled(config.RuleStringTruncation) {
		return nil
	}
	var cs *cal.CodeSection
	if obj.Code != nil {
		cs = cal.ParseCodeSection(obj.Code.Raw)
	}
	osym := buildObjectSymbols(obj, cs)
	var diags []Diagnostic

	// Embedded triggers: body slice computed identically to runOverlongLineCheck.
	for _, tr := range obj.Triggers {
		us := fscope.TriggerScope(tr)
		if us.Mode == diffscope.ModeSkip {
			continue
		}
		td := cal.ParseTrigger(tr.Raw)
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
		var changedLines map[int]bool
		if us.Mode == diffscope.ModePartial {
			changedLines = us.ChangedBodyLines(body)
		}
		scope := buildLocalScope(nil, nil, td.LocalVars, osym)
		diags = append(diags, cal059CheckBody(body, obj, ws, tr.StartOffset+bodySliceStart, changedLines, scope, osym)...)
	}

	// CODE procedures.
	if cs != nil {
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
			var changedLines map[int]bool
			if us.Mode == diffscope.ModePartial {
				changedLines = us.ChangedBodyLines(body)
			}
			scope := buildLocalScope(proc.Params, proc.ReturnVar, proc.LocalVars, osym)
			diags = append(diags, cal059CheckBody(body, obj, ws, obj.Code.StartOffset+bodyLineStart, changedLines, scope, osym)...)
		}
	}

	return diags
}

// cal059CheckBody analyzes one code-unit body slice (triggers / procedures)
// for string-truncating writes: `<target> := <rhs>;` assignments and
// `[Recv.]VALIDATE(<field>, <rhs>)` calls.
func cal059CheckBody(body string, obj *objectfile.ObjectFile, ws *objectfile.WorkspaceIndex, fileBaseOffset int, changedLines map[int]bool, scope *localScope, osym *objectSymbols) []Diagnostic {
	tokens := cal.Lex(body)
	// A surviving WITH block (CAL005 disabled / not eliminable) makes
	// unqualified identifiers belong to its target, not to the own record.
	withPresent := cal059HasWith(tokens)
	var diags []Diagnostic

	for i := range tokens {
		tok := tokens[i]
		switch {
		case tok.Kind == cal.TokAssign:
			lhsStart, dstLen, display := cal059AssignTarget(tokens, i, obj, ws, scope, osym, withPresent)
			if lhsStart < 0 || dstLen <= 0 {
				continue
			}
			rhsStart := cal.NextCode(tokens, i+1)
			if rhsStart == -1 {
				continue
			}
			rhsEnd := cal059StmtEnd(tokens, rhsStart)
			targetText := cal059RenderCode(tokens, lhsStart, i)
			srcLen, unlimited, known := cal059ResolveSrc(tokens, rhsStart, rhsEnd, obj, ws, scope, osym, withPresent, targetText)
			if !known {
				continue
			}
			msg := cal059Message(srcLen, unlimited, dstLen, display)
			if msg == "" {
				continue
			}
			if changedLines != nil && !changedLines[tokens[lhsStart].Line] {
				continue
			}
			diags = append(diags, Diagnostic{
				Rule:     config.RuleStringTruncation,
				Severity: SeverityWarning,
				Line:     obj.LineOfOffset(fileBaseOffset + tokens[lhsStart].Start),
				Message:  msg,
				Fixed:    false,
			})

		case tok.Kind == cal.TokIdent && strings.EqualFold(tok.Text, "VALIDATE") && !scope.knownName("validate"):
			if d, ok := cal059CheckValidate(tokens, i, obj, ws, scope, osym, withPresent, fileBaseOffset); ok {
				if changedLines != nil && !changedLines[tok.Line] {
					continue
				}
				diags = append(diags, d)
			}
		}
	}
	return diags
}

// cal059HasWith reports whether the body contains an unqualified WITH keyword
// (a surviving CAL005 block whose target captures unqualified identifiers).
func cal059HasWith(tokens []cal.Token) bool {
	for i := range tokens {
		if tokens[i].IsWord("WITH") && !isMemberAccess(tokens, i) {
			return true
		}
	}
	return false
}

// cal059AssignTarget resolves the LHS of the ':=' at assignIdx to a bounded
// string target. It returns the first LHS token index, the declared maximum
// length (>0 only for Code/Text) and a display name; lhsStart = -1 when the
// target is not a resolvable bounded string.
func cal059AssignTarget(tokens []cal.Token, assignIdx int, obj *objectfile.ObjectFile, ws *objectfile.WorkspaceIndex, scope *localScope, osym *objectSymbols, withPresent bool) (int, int, string) {
	prev := cal.PrevCode(tokens, assignIdx-1)
	if prev == -1 {
		return -1, 0, ""
	}
	ft := tokens[prev]
	if ft.Kind != cal.TokIdent && ft.Kind != cal.TokQuotedIdent {
		return -1, 0, ""
	}
	p2 := cal.PrevCode(tokens, prev-1)

	// Qualified Recv.Field: resolve the receiver record's field schema.
	if p2 != -1 && tokens[p2].Kind == cal.TokDot {
		recvIdx := cal.PrevCode(tokens, p2-1)
		if recvIdx == -1 {
			return -1, 0, ""
		}
		rt := tokens[recvIdx]
		if rt.Kind != cal.TokIdent && rt.Kind != cal.TokQuotedIdent {
			return -1, 0, ""
		}
		baseType, subtypeID, ok := directReceiverInfo(tokens, recvIdx, scope, osym)
		if !ok || !strings.EqualFold(baseType, "Record") || subtypeID <= 0 {
			return -1, 0, ""
		}
		if tf := lookupTableSchema(obj, ws, subtypeID).Field(ft.IdentName()); tf != nil &&
			(tf.BaseType == "Code" || tf.BaseType == "Text") && tf.Length > 0 {
			return recvIdx, tf.Length, rt.IdentName() + "." + ft.IdentName()
		}
		return -1, 0, ""
	}
	if p2 != -1 && tokens[p2].Kind == cal.TokScope {
		return -1, 0, ""
	}

	name := ft.IdentName()
	// Local VAR / Params / ReturnVar / global VAR declarations.
	if vd, ok := scope.vars[strings.ToLower(name)]; ok && vd != nil {
		if cal059IsArray(vd.TypeText) {
			return -1, 0, ""
		}
		base, length := objectfile.ParseFieldDataType(vd.TypeText)
		if (base == "Code" || base == "Text") && length > 0 {
			return prev, length, name
		}
		return -1, 0, ""
	}
	// Own table field (Table / Page / SourceTable object), never inside a
	// surviving WITH block.
	if osym.hasOwnRec && !withPresent {
		if tf := lookupTableSchema(obj, ws, osym.sourceTable).Field(name); tf != nil &&
			(tf.BaseType == "Code" || tf.BaseType == "Text") && tf.Length > 0 {
			return prev, tf.Length, name
		}
	}
	return -1, 0, ""
}

// cal059ResolveSrc computes the static string length of the expression tokens
// [start, end): srcLen is meaningful when known; unlimited marks an explicit
// unbounded Text source. Anything not statically resolvable (function calls,
// unknown variables, mixed concatenations) yields known=false and is never
// flagged (conservative against false positives).
func cal059ResolveSrc(tokens []cal.Token, start, end int, obj *objectfile.ObjectFile, ws *objectfile.WorkspaceIndex, scope *localScope, osym *objectSymbols, withPresent bool, targetText string) (int, bool, bool) {
	var code []int
	for i := start; i < end; i++ {
		if !tokens[i].IsTrivia() {
			code = append(code, i)
		}
	}
	if len(code) == 0 {
		return 0, false, false
	}

	// 1. Single string literal ('' unescaped, rune-counted).
	if len(code) == 1 && tokens[code[0]].Kind == cal.TokString {
		return utf8.RuneCountInString(unquoteCALString(tokens[code[0]].Text)), false, true
	}

	// 2. Top-level '+' concatenation of string literals only.
	if total, ok := cal059LiteralConcatLen(tokens, code); ok {
		return total, false, true
	}

	// 3. COPYSTR(expr, pos, maxLen) with a literal or MAXSTRLEN(target) bound.
	if len(code) >= 4 && tokens[code[0]].Kind == cal.TokIdent &&
		strings.EqualFold(tokens[code[0]].Text, "COPYSTR") &&
		!isMemberAccess(tokens, code[0]) && !scope.knownName("copystr") &&
		tokens[code[1]].Kind == cal.TokLParen {
		rp := matchCloseParen(tokens, code[1])
		if rp != code[len(code)-1] {
			return 0, false, false
		}
		args := topLevelArgRanges(tokens, code[1], rp)
		if len(args) != 3 {
			return 0, false, false
		}
		var aCode []int
		for i := args[2][0]; i < args[2][1]; i++ {
			if !tokens[i].IsTrivia() {
				aCode = append(aCode, i)
			}
		}
		if len(aCode) == 1 && tokens[aCode[0]].Kind == cal.TokNumber {
			if n, err := strconv.Atoi(strings.TrimSpace(tokens[aCode[0]].Text)); err == nil && n > 0 {
				return n, false, true
			}
			return 0, false, false
		}
		// COPYSTR(x, 1, MAXSTRLEN(<same target>)) is safe by construction.
		if len(aCode) >= 3 && tokens[aCode[0]].Kind == cal.TokIdent &&
			strings.EqualFold(tokens[aCode[0]].Text, "MAXSTRLEN") &&
			tokens[aCode[1]].Kind == cal.TokLParen {
			rp2 := matchCloseParen(tokens, aCode[1])
			if rp2 == aCode[len(aCode)-1] &&
				strings.EqualFold(cal059RenderCode(tokens, aCode[1]+1, rp2), targetText) {
				return 0, false, false
			}
		}
		return 0, false, false
	}

	// 4. Single identifier: variable / param / TextConst / own table field.
	if len(code) == 1 && (tokens[code[0]].Kind == cal.TokIdent || tokens[code[0]].Kind == cal.TokQuotedIdent) {
		name := tokens[code[0]].IdentName()
		if vd, ok := scope.vars[strings.ToLower(name)]; ok && vd != nil {
			if cal059IsArray(vd.TypeText) {
				return 0, false, false
			}
			if vd.IsTextConst {
				best, found := 0, false
				for _, v := range textConstLanguageValues(vd.TypeText) {
					if n := utf8.RuneCountInString(v); n > best {
						best, found = n, true
					}
				}
				if found {
					return best, false, true
				}
				return 0, false, false
			}
			base, length := objectfile.ParseFieldDataType(vd.TypeText)
			switch {
			case (base == "Code" || base == "Text") && length > 0:
				return length, false, true
			case base == "Text" && length == 0:
				return 0, true, true
			}
			return 0, false, false
		}
		if osym.hasOwnRec && !withPresent && !isMemberAccess(tokens, code[0]) {
			return cal059FieldLen(lookupTableSchema(obj, ws, osym.sourceTable).Field(name))
		}
		return 0, false, false
	}

	// 5. Qualified Recv.Field (Record field source).
	if len(code) == 3 && tokens[code[1]].Kind == cal.TokDot &&
		(tokens[code[0]].Kind == cal.TokIdent || tokens[code[0]].Kind == cal.TokQuotedIdent) &&
		(tokens[code[2]].Kind == cal.TokIdent || tokens[code[2]].Kind == cal.TokQuotedIdent) {
		baseType, subtypeID, ok := directReceiverInfo(tokens, code[0], scope, osym)
		if !ok || !strings.EqualFold(baseType, "Record") || subtypeID <= 0 {
			return 0, false, false
		}
		return cal059FieldLen(lookupTableSchema(obj, ws, subtypeID).Field(tokens[code[2]].IdentName()))
	}

	// 6. Anything else (function results, casts, unknown expressions): skip.
	return 0, false, false
}

// cal059CheckValidate analyzes the VALIDATE identifier at tokIdx:
// [Recv.]VALIDATE(<field>, <value>) with exactly two effective arguments.
func cal059CheckValidate(tokens []cal.Token, tokIdx int, obj *objectfile.ObjectFile, ws *objectfile.WorkspaceIndex, scope *localScope, osym *objectSymbols, withPresent bool, fileBaseOffset int) (Diagnostic, bool) {
	tok := tokens[tokIdx]
	var schema *objectfile.TableSchema
	var display string

	prev := cal.PrevCode(tokens, tokIdx-1)
	switch {
	case prev != -1 && tokens[prev].Kind == cal.TokDot:
		recvIdx := cal.PrevCode(tokens, prev-1)
		if recvIdx == -1 {
			return Diagnostic{}, false
		}
		baseType, subtypeID, ok := directReceiverInfo(tokens, recvIdx, scope, osym)
		if !ok || !strings.EqualFold(baseType, "Record") || subtypeID <= 0 {
			return Diagnostic{}, false
		}
		schema = lookupTableSchema(obj, ws, subtypeID)
		display = tokens[recvIdx].IdentName() + "."
	case prev != -1 && tokens[prev].Kind == cal.TokScope:
		return Diagnostic{}, false
	default:
		// Unqualified VALIDATE implicitly targets the own record; a surviving
		// WITH block makes that ambiguous, and unknown schemas are skipped.
		if !osym.hasOwnRec || withPresent {
			return Diagnostic{}, false
		}
		schema = lookupTableSchema(obj, ws, osym.sourceTable)
	}
	if schema == nil {
		return Diagnostic{}, false
	}

	lpIdx := cal.NextCode(tokens, tokIdx+1)
	if lpIdx == -1 || tokens[lpIdx].Kind != cal.TokLParen {
		return Diagnostic{}, false
	}
	rpIdx := matchCloseParen(tokens, lpIdx)
	if rpIdx <= lpIdx {
		return Diagnostic{}, false
	}
	args := topLevelArgRanges(tokens, lpIdx, rpIdx)
	if len(args) < 2 {
		return Diagnostic{}, false
	}
	fStart := cal.NextCode(tokens, args[0][0])
	fLast := cal.PrevCode(tokens, args[0][1]-1)
	if fStart == -1 || fLast != fStart {
		return Diagnostic{}, false
	}
	ft := tokens[fStart]
	if ft.Kind != cal.TokIdent && ft.Kind != cal.TokQuotedIdent {
		return Diagnostic{}, false
	}
	tf := schema.Field(ft.IdentName())
	if tf == nil || (tf.BaseType != "Code" && tf.BaseType != "Text") || tf.Length <= 0 {
		return Diagnostic{}, false
	}
	rhsStart := cal.NextCode(tokens, args[1][0])
	if rhsStart == -1 || rhsStart >= args[1][1] {
		return Diagnostic{}, false
	}
	srcLen, unlimited, known := cal059ResolveSrc(tokens, args[1][0], args[1][1], obj, ws, scope, osym, withPresent,
		cal059RenderCode(tokens, args[0][0], args[0][1]))
	if !known {
		return Diagnostic{}, false
	}
	msg := cal059Message(srcLen, unlimited, tf.Length, display+ft.IdentName())
	if msg == "" {
		return Diagnostic{}, false
	}
	return Diagnostic{
		Rule:     config.RuleStringTruncation,
		Severity: SeverityWarning,
		Line:     obj.LineOfOffset(fileBaseOffset + tok.Start),
		Message:  msg,
		Fixed:    false,
	}, true
}

// cal059FieldLen maps a table field to a static source length: Code/Text with
// an explicit length are known, unlimited Text (Length=0) is unlimited, other
// types and unknown fields are not resolvable.
func cal059FieldLen(tf *objectfile.TableField) (int, bool, bool) {
	if tf == nil {
		return 0, false, false
	}
	switch tf.BaseType {
	case "Code":
		if tf.Length > 0 {
			return tf.Length, false, true
		}
	case "Text":
		if tf.Length > 0 {
			return tf.Length, false, true
		}
		return 0, true, true
	}
	return 0, false, false
}

// cal059LiteralConcatLen returns the summed rune length when the expression
// is a top-level '+' concatenation whose every operand is a single string
// literal; ok=false otherwise (operands of unknown length abort the count).
func cal059LiteralConcatLen(tokens []cal.Token, code []int) (int, bool) {
	if len(code) < 3 {
		return 0, false
	}
	depth := 0
	total := 0
	segStartIdx := 0
	for k, idx := range code {
		switch tokens[idx].Kind {
		case cal.TokLParen, cal.TokLBracket:
			depth++
		case cal.TokRParen, cal.TokRBracket:
			depth--
		case cal.TokPlus:
			if depth == 0 {
				n := k - segStartIdx
				if n != 1 || tokens[code[segStartIdx]].Kind != cal.TokString {
					return 0, false
				}
				total += utf8.RuneCountInString(unquoteCALString(tokens[code[segStartIdx]].Text))
				segStartIdx = k + 1
			}
		}
	}
	n := len(code) - segStartIdx
	if n != 1 || tokens[code[segStartIdx]].Kind != cal.TokString {
		return 0, false
	}
	total += utf8.RuneCountInString(unquoteCALString(tokens[code[segStartIdx]].Text))
	return total, true
}

// cal059StmtEnd returns the index (exclusive) of the end of the assignment
// statement starting at `from`: the first top-level ';' or the token stream end.
func cal059StmtEnd(tokens []cal.Token, from int) int {
	depth := 0
	for i := from; i < len(tokens); i++ {
		switch tokens[i].Kind {
		case cal.TokLParen, cal.TokLBracket:
			depth++
		case cal.TokRParen, cal.TokRBracket:
			depth--
		case cal.TokSemi:
			if depth == 0 {
				return i
			}
		}
	}
	return len(tokens)
}

// cal059RenderCode concatenates the non-trivia token texts in [start, end).
func cal059RenderCode(tokens []cal.Token, start, end int) string {
	var b strings.Builder
	for i := start; i < end && i < len(tokens); i++ {
		if !tokens[i].IsTrivia() {
			b.WriteString(tokens[i].Text)
		}
	}
	return strings.TrimSpace(b.String())
}

// cal059IsArray reports whether a declaration type text declares an ARRAY.
func cal059IsArray(typeText string) bool {
	return strings.HasPrefix(strings.ToUpper(strings.TrimSpace(typeText)), "ARRAY")
}

// cal059Message builds the warning message ("" when the write is safe).
func cal059Message(srcLen int, unlimited bool, dstLen int, target string) string {
	if unlimited {
		return fmt.Sprintf("possible string truncation assigning unlimited Text to '%s' (max length %d); consider COPYSTR (AA0139)", target, dstLen)
	}
	if srcLen > dstLen {
		return fmt.Sprintf("possible string truncation assigning length %d to '%s' (max length %d); consider COPYSTR (AA0139)", srcLen, target, dstLen)
	}
	return ""
}
