package rules

import (
	"fmt"
	"strings"

	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/objectfile"
)

// CAL054 (AL AA0224): every OptionCaptionML language entry of a field/control/
// element must list exactly as many comma-separated options as the OptionString
// of the SAME entry. Read-only check: it never edits the file bytes and runs in
// the final Pass 10 on the fully transformed object so reported line numbers
// match the output.

// cal054Sections are the non-CODE metadata sections scanned for entries
// (never CODE / RDLDATA / WORDLAYOUT / trigger bodies).
func cal054Section(name string) bool {
	switch name {
	case "FIELDS", "CONTROLS", "REQUESTPAGE", "ELEMENTS", "DATASET":
		return true
	}
	return false
}

// cal054Prop is one OptionString / OptionCaptionML property found directly
// inside a "{ ... }" entry, with byte offsets relative to the masked section body.
type cal054Prop struct {
	name   string // "optionstring" | "optioncaptionml" (lowercased)
	pStart int    // offset of the property name
	vStart int    // offset of the first value byte
	vEnd   int    // offset just after the value (before the ';'/'}' terminator)
	joined string // value text with NAV line-wrapping inside [...] re-joined
}

// runOptionCaptionCountCheck is the CAL054 pass entry point (engine Pass 10).
func runOptionCaptionCountCheck(obj *objectfile.ObjectFile, fscope *diffscope.FileScope) []Diagnostic {
	var diags []Diagnostic
	for _, sec := range obj.Sections {
		if !cal054Section(sec.Name) {
			continue
		}
		body := cal054MaskedBody(obj, sec)
		pairs := cal054BracePairs(body)
		for _, p := range pairs {
			diags = append(diags, cal054CheckEntry(obj, sec.BodyStart, body, pairs, p, fscope)...)
		}
	}
	return diags
}

// cal054MaskedBody returns the section body with embedded C/AL trigger spans
// blanked out (like objectfile.maskTriggers) so trigger code containing words
// like "OptionString" never enters the property scan.
func cal054MaskedBody(obj *objectfile.ObjectFile, sec objectfile.Section) string {
	body := []byte(obj.Raw[sec.BodyStart:sec.BodyEnd])
	for _, tr := range obj.Triggers {
		s := tr.StartOffset - sec.BodyStart
		e := tr.EndOffset - sec.BodyStart
		if e <= 0 || s >= len(body) {
			continue
		}
		if s < 0 {
			s = 0
		}
		if e > len(body) {
			e = len(body)
		}
		for k := s; k < e; k++ {
			if body[k] != '\n' && body[k] != '\r' {
				body[k] = ' '
			}
		}
	}
	return string(body)
}

// cal054BracePairs returns every balanced "{...}" span ([open, close) offsets)
// in the masked body, skipping '...'/"..." strings and [...] property values.
func cal054BracePairs(body string) [][2]int {
	var pairs [][2]int
	var stack []int
	for i := 0; i < len(body); {
		switch body[i] {
		case '\'', '"':
			i = cal054SkipString(body, i, body[i])
			continue
		case '[':
			i = cal054SkipBracket(body, i)
			continue
		case '{':
			stack = append(stack, i)
		case '}':
			if n := len(stack); n > 0 {
				pairs = append(pairs, [2]int{stack[n-1], i + 1})
				stack = stack[:n-1]
			}
		}
		i++
	}
	return pairs
}

// cal054CheckEntry compares OptionString vs OptionCaptionML options directly
// declared in one entry span (properties inside nested { ... } blocks belong to
// the nested block's own entry).
func cal054CheckEntry(obj *objectfile.ObjectFile, bodyBase int, body string, pairs [][2]int, span [2]int, fscope *diffscope.FileScope) []Diagnostic {
	var opt, caption *cal054Prop
	props := cal054DirectProps(body, pairs, span[0], span[1])
	for i := range props {
		switch props[i].name {
		case "optionstring":
			if opt == nil {
				opt = &props[i]
			}
		case "optioncaptionml":
			if caption == nil {
				caption = &props[i]
			}
		}
	}
	// AA0224 only applies when both properties are present on the same entry.
	if opt == nil || caption == nil {
		return nil
	}

	optionCount := cal054CountOptions(cal054StripBracket(opt.joined))
	if optionCount <= 0 {
		return nil
	}

	if fscope != nil && fscope.Enabled &&
		!cal054SpanChanged(obj, fscope, bodyBase, opt) &&
		!cal054SpanChanged(obj, fscope, bodyBase, caption) {
		return nil
	}

	var diags []Diagnostic
	for _, lang := range cal054CaptionLanguages(caption.joined) {
		if lang.count == optionCount {
			continue
		}
		diags = append(diags, Diagnostic{
			Rule:     config.RuleOptionCaptionCount,
			Severity: SeverityWarning,
			Line:     obj.LineOfOffset(bodyBase + caption.pStart),
			Message: fmt.Sprintf(
				"OptionCaptionML language '%s' has %d option(s), expected %d to match OptionString (AA0224)",
				lang.name, lang.count, optionCount),
			Fixed: false,
		})
	}
	return diags
}

// cal054DirectProps scans the direct property area of an entry span (skipping
// nested entries, strings and [...] values) for OptionString / OptionCaptionML.
func cal054DirectProps(body string, pairs [][2]int, open, close int) []cal054Prop {
	nested := make(map[int]int)
	for _, p := range pairs {
		if p[0] > open && p[1] <= close && p[0] != open {
			nested[p[0]] = p[1]
		}
	}
	var props []cal054Prop
	i := open + 1
	for i < close-1 {
		ch := body[i]
		switch {
		case ch == '\'' || ch == '"':
			i = cal054SkipString(body, i, ch)
			continue
		case ch == '[':
			i = cal054SkipBracket(body, i)
			continue
		case ch == '{':
			if c, ok := nested[i]; ok {
				i = c
				continue
			}
			i++
			continue
		}
		if !cal054IsIdentStart(ch) {
			i++
			continue
		}
		j := i
		for j < len(body) && cal054IsIdentPart(body[j]) {
			j++
		}
		word := strings.ToLower(body[i:j])
		if word != "optionstring" && word != "optioncaptionml" {
			i = j
			continue
		}
		k := j
		for k < len(body) && (body[k] == ' ' || body[k] == '\t') {
			k++
		}
		if k >= close || body[k] != '=' {
			i = j
			continue
		}
		vs, ve, ok := cal054ValueExtent(body, k+1, close)
		if !ok {
			i = j
			continue
		}
		props = append(props, cal054Prop{
			name:   word,
			pStart: i,
			vStart: vs,
			vEnd:   ve,
			joined: cal054JoinLines(body[vs:ve]),
		})
		i = ve
	}
	return props
}

// cal054ValueExtent locates [start, end) of a property value beginning at pos
// (just after '='): a balanced [...] region or an unbracketed run up to the
// next ';' / '}' outside strings.
func cal054ValueExtent(body string, pos, close int) (start, end int, ok bool) {
	i := pos
	for i < close && (body[i] == ' ' || body[i] == '\t' || body[i] == '\r' || body[i] == '\n') {
		i++
	}
	if i >= close {
		return 0, 0, false
	}
	start = i
	if body[i] == '[' {
		return start, cal054SkipBracket(body, i), true
	}
	for i < close {
		ch := body[i]
		if ch == '\'' || ch == '"' {
			i = cal054SkipString(body, i, ch)
			continue
		}
		if ch == ';' || ch == '}' {
			break
		}
		i++
	}
	return start, i, true
}

// cal054JoinLines re-joins NAV .txt line wrapping: newline plus the leading
// indentation of continuation lines (inside [...] the wrap aligns under the
// opening bracket) is removed outside string literals, keeping the value text
// continuous.
func cal054JoinLines(raw string) string {
	var b strings.Builder
	b.Grow(len(raw))
	for i := 0; i < len(raw); {
		ch := raw[i]
		if ch == '\'' || ch == '"' {
			e := cal054SkipString(raw, i, ch)
			b.WriteString(raw[i:e])
			i = e
			continue
		}
		if ch == '\r' || ch == '\n' {
			for i < len(raw) && (raw[i] == '\r' || raw[i] == '\n' || raw[i] == ' ' || raw[i] == '\t') {
				i++
			}
			continue
		}
		b.WriteByte(ch)
		i++
	}
	return b.String()
}

// cal054StripBracket removes the optional outer [...] of a property value.
func cal054StripBracket(v string) string {
	v = strings.TrimSpace(v)
	if len(v) >= 2 && strings.HasPrefix(v, "[") && strings.HasSuffix(v, "]") {
		return v[1 : len(v)-1]
	}
	return v
}

// cal054CountOptions counts comma-separated options (1 + commas outside
// double quotes; empty items count as options, "..." protects commas).
func cal054CountOptions(s string) int {
	if strings.TrimSpace(s) == "" {
		return 0
	}
	commas := 0
	inQuote := false
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '"':
			if inQuote && i+1 < len(s) && s[i+1] == '"' {
				i++
				continue
			}
			inQuote = !inQuote
		case ',':
			if !inQuote {
				commas++
			}
		}
	}
	return commas + 1
}

type cal054LangCount struct {
	name  string
	count int
}

// cal054CaptionLanguages parses an OptionCaptionML value into its
// <LANG>=<value> entries (document order), skipping the @@@ comment pseudo
// language, and counts options per language.
func cal054CaptionLanguages(value string) []cal054LangCount {
	var out []cal054LangCount
	for _, seg := range cal054SplitOutsideQuotes(cal054StripBracket(value), ';') {
		eq := strings.IndexByte(seg, '=')
		if eq < 0 {
			continue
		}
		lang := strings.TrimSpace(seg[:eq])
		if lang == "" || lang == "@@@" {
			continue
		}
		v := strings.TrimSpace(seg[eq+1:])
		if len(v) >= 2 && strings.HasPrefix(v, `"`) && strings.HasSuffix(v, `"`) {
			inner := strings.ReplaceAll(v[1:len(v)-1], `""`, `"`)
			out = append(out, cal054LangCount{name: lang, count: strings.Count(inner, ",") + 1})
			continue
		}
		out = append(out, cal054LangCount{name: lang, count: cal054CountOptions(v)})
	}
	return out
}

// cal054SplitOutsideQuotes splits on sep outside double-quoted runs
// ("" is an escaped quote inside them).
func cal054SplitOutsideQuotes(s string, sep byte) []string {
	var parts []string
	var cur strings.Builder
	inQuote := false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if ch == '"' {
			if inQuote && i+1 < len(s) && s[i+1] == '"' {
				cur.WriteByte('"')
				cur.WriteByte('"')
				i++
				continue
			}
			inQuote = !inQuote
			cur.WriteByte(ch)
			continue
		}
		if ch == sep && !inQuote {
			parts = append(parts, cur.String())
			cur.Reset()
			continue
		}
		cur.WriteByte(ch)
	}
	parts = append(parts, cur.String())
	return parts
}

// cal054SpanChanged reports whether any line covered by the property value
// span (name line through last value line) is diff-changed.
func cal054SpanChanged(obj *objectfile.ObjectFile, fscope *diffscope.FileScope, bodyBase int, p *cal054Prop) bool {
	startLine := obj.LineOfOffset(bodyBase + p.pStart)
	endLine := obj.LineOfOffset(bodyBase + p.vStart)
	if p.vEnd > p.vStart {
		endLine = obj.LineOfOffset(bodyBase + p.vEnd - 1)
	}
	for ln := startLine; ln <= endLine; ln++ {
		if fscope.LineChanged(ln) {
			return true
		}
	}
	return false
}

func cal054SkipString(s string, pos int, quote byte) int {
	i := pos + 1
	for i < len(s) {
		if s[i] == quote {
			if i+1 < len(s) && s[i+1] == quote {
				i += 2
				continue
			}
			return i + 1
		}
		if s[i] == '\n' {
			return i
		}
		i++
	}
	return len(s)
}

func cal054SkipBracket(s string, pos int) int {
	depth := 0
	for i := pos; i < len(s); i++ {
		switch s[i] {
		case '[':
			depth++
		case ']':
			depth--
			if depth == 0 {
				return i + 1
			}
		}
	}
	return len(s)
}

func cal054IsIdentStart(ch byte) bool {
	return (ch >= 'A' && ch <= 'Z') || (ch >= 'a' && ch <= 'z') || ch == '_'
}

func cal054IsIdentPart(ch byte) bool {
	return cal054IsIdentStart(ch) || (ch >= '0' && ch <= '9')
}
