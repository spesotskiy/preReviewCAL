package rules

import (
	"sort"
	"strconv"
	"strings"

	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/objectfile"
)

// CAL074 inspects leaf actions inside Page ACTIONS blocks. A neighbour's
// OnAction or RunObject must never count as a handler for this action.
// Compact entries are supported only for the blank-parent CaptionML form.
func runEmptyActionCheck(obj *objectfile.ObjectFile, fscope *diffscope.FileScope) []Diagnostic {
	return checkPageActions(obj, fscope, nil)
}

func checkPageActions(obj *objectfile.ObjectFile, fscope *diffscope.FileScope, lineMap []int) []Diagnostic {
	if obj == nil || !strings.EqualFold(obj.ObjectType, "Page") || obj.Raw == "" {
		return nil
	}
	if fscope == nil {
		fscope = diffscope.FullFileScope()
	}
	sc := cal074NewScanner(obj.Raw, obj.Triggers)
	var entries []cal074BraceSpan
	for _, sec := range obj.Sections {
		switch sec.Name {
		case "PROPERTIES", "CONTROLS":
			entries = append(entries, sc.actionEntries(sec.BodyStart, sec.BodyEnd)...)
		}
	}

	// diffscope keys embedded triggers by OwnerKey, which the objectfile
	// parser derives from the entry directly below the section brace: every
	// OnAction inside one PROPERTIES ACTIONS block can share the same key.
	// When a key is shared, its Mode cannot be trusted per entry, so the
	// ModeSkip shortcut below is skipped and only changed entry lines gate.
	triggerKeyCount := make(map[string]int)
	for _, tr := range obj.Triggers {
		if strings.EqualFold(tr.Name, "OnAction") {
			triggerKeyCount[strings.ToLower(tr.OwnerKey)]++
		}
	}

	var diags []Diagnostic
	for _, e := range entries {
		name, ownTrigger, ok := sc.classifyEntry(e)
		if !ok {
			continue
		}
		startLine := obj.LineOfOffset(e.open)
		if fscope.Enabled {
			if ownTrigger != nil && triggerKeyCount[strings.ToLower(ownTrigger.OwnerKey)] <= 1 &&
				fscope.TriggerScope(*ownTrigger).Mode == diffscope.ModeSkip {
				continue
			}
			endLine := obj.LineOfOffset(e.close)
			touched := false
			// Include lines deleted inside the entry by CAL001.
			for ln, last := lookupOrigLine(lineMap, startLine), lookupOrigLine(lineMap, endLine); ln <= last; ln++ {
				if fscope.LineChanged(ln) {
					touched = true
					break
				}
			}
			if !touched {
				continue
			}
		}
		diags = append(diags, newDiag(config.RuleEmptyAction, SeverityWarning, startLine, false,
			i18n.MsgCAL074EmptyAction, name).withSpan(e.open, e.close+1))
	}
	return diags
}

// cal074BraceSpan is a '{' ... '}' pair; close is the index of the matching '}'.
type cal074BraceSpan struct {
	open  int
	close int
}

// cal074Scanner walks raw NAV export text, skipping trigger bodies (via the
// objectfile parser's TriggerBlocks), strings, quoted identifiers, bracketed
// ML values and line comments, so structural characters inside them are never
// mistaken for entry braces, separators or properties.
type cal074Scanner struct {
	raw   string
	trigs []objectfile.TriggerBlock // sorted by StartOffset
}

func cal074NewScanner(raw string, trigs []objectfile.TriggerBlock) *cal074Scanner {
	sorted := make([]objectfile.TriggerBlock, len(trigs))
	copy(sorted, trigs)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].StartOffset < sorted[j].StartOffset })
	return &cal074Scanner{raw: raw, trigs: sorted}
}

// triggerAt returns the trigger containing byte i.
func (s *cal074Scanner) triggerAt(i int) *objectfile.TriggerBlock {
	idx := sort.Search(len(s.trigs), func(k int) bool { return s.trigs[k].StartOffset > i }) - 1
	if idx >= 0 && i < s.trigs[idx].EndOffset {
		return &s.trigs[idx]
	}
	return nil
}

func (s *cal074Scanner) skipQuoted(i int, quote byte) int {
	i++
	for i < len(s.raw) {
		if s.raw[i] == quote {
			if i+1 < len(s.raw) && s.raw[i+1] == quote {
				i += 2
				continue
			}
			return i + 1
		}
		if s.raw[i] == '\n' {
			return i // unterminated on this line
		}
		i++
	}
	return len(s.raw)
}

func (s *cal074Scanner) skipBracket(i int) int {
	depth := 0
	for i < len(s.raw) {
		switch s.raw[i] {
		case '\'':
			i = s.skipQuoted(i, '\'')
			continue
		case '"':
			i = s.skipQuoted(i, '"')
			continue
		case '[':
			depth++
		case ']':
			depth--
			if depth == 0 {
				return i + 1
			}
		}
		i++
	}
	return len(s.raw)
}

func (s *cal074Scanner) skipLineComment(i int) int {
	if idx := strings.IndexByte(s.raw[i:], '\n'); idx >= 0 {
		return i + idx
	}
	return len(s.raw)
}

// step advances past one unit at i: a trigger body, a string, a bracketed
// value or a line comment, when present at i.
func (s *cal074Scanner) step(i int) (int, bool) {
	if tr := s.triggerAt(i); tr != nil {
		return tr.EndOffset, true
	}
	switch s.raw[i] {
	case '\'':
		return s.skipQuoted(i, '\''), true
	case '"':
		return s.skipQuoted(i, '"'), true
	case '[':
		return s.skipBracket(i), true
	case '/':
		if i+1 < len(s.raw) && s.raw[i+1] == '/' {
			return s.skipLineComment(i), true
		}
	}
	return i, false
}

// Collect balanced entries in a single pass over section metadata. Only
// braces nested below ACTIONS can denote actions. Discard incomplete blocks.
func (s *cal074Scanner) actionEntries(start, end int) []cal074BraceSpan {
	var out []cal074BraceSpan
	var stack []int
	for i := start; i < end; {
		if next, ok := s.step(i); ok {
			i = next
			continue
		}
		if len(stack) == 0 {
			word, j := s.readIdent(i)
			if word == "" {
				i++
				continue
			}
			i = j
			if strings.EqualFold(word, "ACTIONS") {
				if k := s.skipSpace(j); k < end && s.raw[k] == '{' {
					stack = append(stack, k)
					i = k + 1
				}
			}
			continue
		}
		switch s.raw[i] {
		case '{':
			stack = append(stack, i)
		case '}':
			open := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if len(stack) > 0 {
				out = append(out, cal074BraceSpan{open, i})
			}
		}
		i++
	}
	if len(stack) != 0 {
		return nil
	}
	return out
}

func cal074IsIdentStart(b byte) bool {
	return b == '_' || (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z')
}

func cal074IsIdentPart(b byte) bool {
	return cal074IsIdentStart(b) || (b >= '0' && b <= '9')
}

func (s *cal074Scanner) readIdent(i int) (string, int) {
	if i >= len(s.raw) || !cal074IsIdentStart(s.raw[i]) {
		return "", i
	}
	j := i + 1
	for j < len(s.raw) && cal074IsIdentPart(s.raw[j]) {
		j++
	}
	return s.raw[i:j], j
}

func (s *cal074Scanner) skipSpace(i int) int {
	for i < len(s.raw) {
		switch s.raw[i] {
		case ' ', '\t', '\r', '\n':
			i++
		default:
			return i
		}
	}
	return i
}

type cal074EntryInfo struct {
	segments    []string
	ownOnAction *objectfile.TriggerBlock
	unsupported bool
}

func (s *cal074Scanner) parseEntry(e cal074BraceSpan) cal074EntryInfo {
	var info cal074EntryInfo
	var seg strings.Builder
	flush := func() {
		info.segments = append(info.segments, seg.String())
		seg.Reset()
	}
	for i := e.open + 1; i < e.close; {
		if tr := s.triggerAt(i); tr != nil {
			if tr.EndOffset > e.close {
				info.unsupported = true
				return info
			}
			if strings.EqualFold(tr.Name, "OnAction") {
				if info.ownOnAction != nil {
					info.unsupported = true
					return info
				}
				info.ownOnAction = tr
			}
			flush()
			i = tr.EndOffset
			continue
		}
		switch s.raw[i] {
		case '\'':
			end := s.skipQuoted(i, '\'')
			seg.WriteString(s.raw[i:end])
			i = end
		case '"':
			end := s.skipQuoted(i, '"')
			seg.WriteString(s.raw[i:end])
			i = end
		case '[':
			end := s.skipBracket(i)
			seg.WriteString(s.raw[i:end])
			i = end
		case '{':
			// A wrapper containing other entries is never a leaf action.
			info.unsupported = true
			return info
		case ';':
			flush()
			i++
		case '/':
			if i+1 < len(s.raw) && s.raw[i+1] == '/' {
				seg.WriteByte(' ')
				i = s.skipLineComment(i)
			} else {
				seg.WriteByte(s.raw[i])
				i++
			}
		default:
			seg.WriteByte(s.raw[i])
			i++
		}
	}
	flush()

	return info
}

func cal074Unquote(v string) string {
	v = strings.TrimSpace(v)
	if len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"' {
		return strings.ReplaceAll(v[1:len(v)-1], `""`, `"`)
	}
	return v
}

func cal074IsPropKey(key string) bool {
	if key == "" {
		return false
	}
	if key[0] == '"' {
		return len(key) >= 2 && key[len(key)-1] == '"'
	}
	for i := 0; i < len(key); i++ {
		if !cal074IsIdentPart(key[i]) || (i == 0 && !cal074IsIdentStart(key[i])) {
			return false
		}
	}
	return true
}

// classifyEntry decides whether entry e is a flaggable empty action. It
// returns the display name and the own OnAction trigger (nil when absent).
func (s *cal074Scanner) classifyEntry(e cal074BraceSpan) (string, *objectfile.TriggerBlock, bool) {
	info := s.parseEntry(e)
	if info.unsupported || len(info.segments) < 3 {
		return "", nil, false
	}
	if _, err := strconv.ParseUint(strings.TrimSpace(info.segments[0]), 10, 32); err != nil {
		return "", nil, false
	}
	typeSeg := strings.TrimSpace(info.segments[2])
	propSegs := info.segments[3:]
	props := make(map[string][]string)
	for _, seg := range propSegs {
		eq := strings.IndexByte(seg, '=')
		if eq < 0 {
			continue
		}
		key := strings.TrimSpace(seg[:eq])
		if !cal074IsPropKey(key) {
			continue
		}
		props[strings.ToLower(cal074Unquote(key))] = append(props[strings.ToLower(cal074Unquote(key))], strings.TrimSpace(seg[eq+1:]))
	}

	// Groups, containers, separators and system-action entries never flag.
	// An entry that nests other entries/ACTIONS blocks is a group wrapper.
	switch strings.ToLower(cal074Unquote(typeSeg)) {
	case "actiongroup", "actioncontainer", "group", "container",
		"separator", "seperator", "systemaction",
		"field", "part", "chartpart", "systempart", "headlinepart", "cuegroup":
		return "", nil, false
	}
	if _, ok := props["systemaction"]; ok {
		return "", nil, false
	}

	// Action candidates: the explicit Action type, or the compact corpus
	// form inside an ACTIONS block where the third column carries the name.
	seg2Name := ""
	switch strings.ToLower(cal074Unquote(typeSeg)) {
	case "action":
	case "":
		return "", nil, false // no recognisable type: unsupported for CAL074
	default:
		if strings.TrimSpace(info.segments[1]) != "" || len(props["name"]) != 0 ||
			len(props["captionml"]) != 1 || !cal074IsPropKey(typeSeg) {
			return "", nil, false
		}
		seg2Name = cal074Unquote(typeSeg)
		if seg2Name == "" {
			return "", nil, false
		}
	}

	// Duplicate Name/RunObject properties make the entry ambiguous.
	if len(props["name"]) > 1 || len(props["runobject"]) > 1 {
		return "", nil, false
	}
	// An OnAction property with no parser-recognised own trigger is an
	// unsupported export form (e.g. a malformed trigger body): do not guess.
	if _, ok := props["onaction"]; ok && info.ownOnAction == nil {
		return "", nil, false
	}

	hasRunObject := false
	for _, v := range props["runobject"] {
		if u := cal074Unquote(v); u != "" && v != `""` && v != `''` {
			hasRunObject = true
		}
	}
	hasHandler := false
	if info.ownOnAction != nil {
		hasCode, _ := bodyCodeState(info.ownOnAction.Raw)
		hasHandler = hasCode
	}
	if hasRunObject || hasHandler {
		return "", nil, false
	}

	name := ""
	if vals := props["name"]; len(vals) == 1 {
		name = strings.TrimSpace(cal074Unquote(vals[0]))
	}
	if name == "" {
		name = seg2Name
	}
	if name == "" {
		name = strings.TrimSpace(info.segments[0])
	}
	if name == "" {
		return "", nil, false
	}
	return name, info.ownOnAction, true
}
