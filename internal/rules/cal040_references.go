package rules

import (
	"regexp"
	"sort"
	"strconv"
	"strings"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/objectfile"
	"prereviewcal/internal/uniqueness"
)

// Only the static property forms already supported by CAL040 are eligible.
// In particular, a TableRelation may legitimately refer to the original table.
var cal040Property = regexp.MustCompile(`(?i)^(SourceTable|DataItemTable|TableNo|Page|PagePartType|Report|Codeunit|XMLport|Form|Query)\s*=\s*(Table)?([0-9]+)\s*([;}]|$)`)

func renumberObjectReferences(obj *objectfile.ObjectFile, renum *uniqueness.Action, scope *diffscope.FileScope) ([]objectfile.SpanEdit, []Diagnostic) {
	target := strings.ToLower(obj.ObjectType)
	oldID, newID := strconv.Itoa(renum.OldID), strconv.Itoa(renum.NewID)
	var offsets []int
	for _, sec := range obj.Sections {
		switch sec.Name {
		case "CODE", "RDLDATA", "WORDLAYOUT":
			continue
		}
		body := maskedSectionBody(obj, sec)
		offsets = appendPropertyRefs(offsets, body, sec.BodyStart, target, oldID)
	}
	// Keep metadata warnings before call warnings, then order calls by source
	// position regardless of whether they are in CODE or embedded triggers.
	calls := len(offsets)
	if obj.Code != nil {
		offsets = appendRunRefs(offsets, obj.Code.Raw, obj.Code.StartOffset, target, oldID)
	}
	for _, tr := range obj.Triggers {
		offsets = appendRunRefs(offsets, tr.Raw, tr.StartOffset, target, oldID)
	}
	sort.Ints(offsets[calls:])

	var edits []objectfile.SpanEdit
	var diags []Diagnostic
	for _, start := range offsets {
		end := start + len(oldID)
		line := obj.LineOfOffset(start)
		if scope.LineChanged(line) {
			edits = append(edits, objectfile.SpanEdit{Start: start, End: end, NewText: newID})
		} else {
			diags = append(diags, newDiag(config.RuleNumericIDUniqueness, SeverityWarning,
				line, false, i18n.MsgCAL040OutsideChangedRef, "Object", renum.OldID, renum.NewID).
				withSpan(start, end))
		}
	}
	return edits, diags
}

// Braces delimit NAV entries here. Skip quoted values, language lists and
// line comments and match only at the start of a property, never in its text.
func appendPropertyRefs(dst []int, body string, base int, target, oldID string) []int {
	boundary := true
	for i := 0; i < len(body); {
		switch body[i] {
		case ' ', '\t', '\r':
			i++
			continue
		case ';', '{', '}', '\n':
			boundary = true
			i++
			continue
		case '\'', '"':
			i = skipPropertyString(body, i, body[i])
		case '[':
			i = skipPropertyBracket(body, i)
		case '/':
			if strings.HasPrefix(body[i:], "//") {
				n := strings.IndexByte(body[i:], '\n')
				if n < 0 {
					return dst
				}
				i += n
			} else {
				i++
			}
		default:
			if boundary {
				m := cal040Property.FindStringSubmatchIndex(body[i:])
				if m != nil && body[i+m[6]:i+m[7]] == oldID {
					name := strings.ToLower(body[i+m[2] : i+m[3]])
					tablePrefix := m[4] >= 0
					switch name {
					case "sourcetable", "dataitemtable", "tableno":
						if tablePrefix && target == "table" {
							dst = append(dst, base+i+m[6])
						}
					default:
						if name == "pageparttype" {
							name = "page"
						}
						if !tablePrefix && name == target && body[i+m[8]:i+m[9]] == ";" {
							dst = append(dst, base+i+m[6])
						}
					}
				}
			}
			i++
		}
		boundary = false
	}
	return dst
}

// Require a static receiver and a complete integer first argument. Lexing
// the whole code block keeps multiline comments and literals intact.
func appendRunRefs(dst []int, src string, base int, target, oldID string) []int {
	switch target {
	case "codeunit", "page", "report", "xmlport", "form", "query":
	default:
		return dst
	}
	tokens := cal.Lex(src)
	for i := 0; i+2 < len(tokens); i++ {
		if !tokens[i].IsWord(target) || tokens[i+1].Kind != cal.TokDot {
			continue
		}
		method := tokens[i+2]
		if !method.IsWord("Run") && !method.IsWord("RunModal") && !method.IsWord("RunModel") {
			continue
		}
		if p := cal.PrevCode(tokens, i-1); p >= 0 && (tokens[p].Kind == cal.TokDot || tokens[p].Kind == cal.TokScope) {
			continue
		}
		open := cal.NextCode(tokens, i+3)
		if open < 0 || tokens[open].Kind != cal.TokLParen {
			continue
		}
		arg := cal.NextCode(tokens, open+1)
		if arg < 0 || tokens[arg].Kind != cal.TokNumber || tokens[arg].Text != oldID {
			continue
		}
		next := cal.NextCode(tokens, arg+1)
		if next >= 0 && (tokens[next].Kind == cal.TokComma || tokens[next].Kind == cal.TokRParen) {
			dst = append(dst, base+tokens[arg].Start)
		}
	}
	return dst
}
