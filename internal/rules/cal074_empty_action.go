package rules

import (
	"sort"
	"strings"

	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/objectfile"
)

// CAL074 (AL AA0194, check-only): a Page action that can have no effect —
// neither an executable OnAction trigger of its own nor a RunObject property
// of its own. Reports SeverityWarning with Fixed=false on the exact byte span
// of the offending action entry and NEVER modifies file bytes. The action is
// never removed.
//
// Supported export forms (seen in this repository's fixtures and in NAV 2017
// Page exports) are ACTIONS blocks — "ActionList=ACTIONS { ... }" in
// PROPERTIES and in CONTROLS group entries — whose direct entries look like
// "{ id;parent;Action;Name=...;... }" (the entry type is the third column:
// Action, ActionGroup, ActionContainer, Group, Container or Separator), plus
// the compact corpus form "{ id;parent;Name;... }" inside an ACTIONS block.
// An entry's own properties and own OnAction trigger are matched strictly
// within that entry, excluding nested entries / nested ACTIONS blocks, trigger
// bodies, strings, quoted identifiers, bracketed ML values and comments, so a
// handler or RunObject of a neighbouring (or nested) action never masks a
// problem in this one.
//
// Deliberately not flagged (conservative, unsupported/ambiguous forms):
// groups, containers and separators; special system actions (an entry whose
// type is SystemAction or that carries a SystemAction property); entries
// without a recognisable type column; entries with a nested ACTIONS block or
// other nested entries; duplicate Name/RunObject properties; an OnAction
// property whose trigger the parser did not recognise; entries nested directly
// under CONTROLS without an ACTIONS block; and non-Page objects. After CAL001
// an empty OnAction trigger has normally been removed already, but an empty
// or comment-only OnAction that is still present also counts as no handler.
// In diff mode an entry is reported only when some line of the entry changed
// (and, when it has a uniquely keyed OnAction trigger, that trigger is not
// ModeSkip).
const cal074RuleID = "CAL074"

// runEmptyActionCheck scans the ACTIONS blocks of a Page object for actions
// with neither an executable own OnAction trigger nor an own RunObject
// property (CAL074). Nil obj yields no diagnostics; nil fscope means
// full-file scope.
func runEmptyActionCheck(obj *objectfile.ObjectFile, fscope *diffscope.FileScope) []Diagnostic {
	if obj == nil || !strings.EqualFold(obj.ObjectType, "Page") || obj.Raw == "" {
		return nil
	}
	if fscope == nil {
		fscope = diffscope.FullFileScope()
	}
	sc := cal074NewScanner(obj.Raw, obj.Triggers)
	blocks := sc.actionsBlocks()
	if len(blocks) == 0 {
		return nil
	}
	blockOpen := make(map[int]bool, len(blocks))
	for _, b := range blocks {
		blockOpen[b.open] = true
	}

	// Candidate entries: direct children of every ACTIONS block, plus plain
	// nested entries inside a candidate (group entries that nest their
	// actions directly instead of via a nested ACTIONS block). Deduplicated
	// by entry start offset; ACTIONS block braces themselves are not entries.
	seen := make(map[int]bool)
	var entries []cal074BraceSpan
	var addEntry func(e cal074BraceSpan)
	addEntry = func(e cal074BraceSpan) {
		if seen[e.open] {
			return
		}
		seen[e.open] = true
		entries = append(entries, e)
		for _, child := range sc.directChildren(e.open, e.close) {
			if blockOpen[child.open] {
				continue // handled as its own ACTIONS block
			}
			addEntry(child)
		}
	}
	for _, b := range blocks {
		for _, child := range sc.directChildren(b.open, b.close) {
			addEntry(child)
		}
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].open < entries[j].open })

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
			for ln := startLine; ln <= endLine; ln++ {
				if fscope.LineChanged(ln) {
					touched = true
					break
				}
			}
			if !touched {
				continue
			}
		}
		diags = append(diags, newDiag(cal074RuleID, SeverityWarning, startLine, false,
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

// triggerEndAt returns the end offset of a trigger body containing i.
func (s *cal074Scanner) triggerEndAt(i int) (int, bool) {
	idx := sort.Search(len(s.trigs), func(k int) bool { return s.trigs[k].StartOffset > i }) - 1
	if idx >= 0 && i < s.trigs[idx].EndOffset {
		return s.trigs[idx].EndOffset, true
	}
	return 0, false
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
	if end, ok := s.triggerEndAt(i); ok {
		return end, true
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

// matchingBrace returns the index of the '}' matching the '{' at open, or -1.
func (s *cal074Scanner) matchingBrace(open int) int {
	depth := 0
	for i := open; i < len(s.raw); {
		if next, ok := s.step(i); ok {
			i = next
			continue
		}
		switch s.raw[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i
			}
		}
		i++
	}
	return -1
}

// directChildren returns the brace pairs directly inside (open, close).
func (s *cal074Scanner) directChildren(open, close int) []cal074BraceSpan {
	var out []cal074BraceSpan
	for i := open + 1; i < close; {
		if next, ok := s.step(i); ok {
			if next > close {
				break
			}
			i = next
			continue
		}
		if s.raw[i] == '{' {
			m := s.matchingBrace(i)
			if m < 0 || m > close {
				break
			}
			out = append(out, cal074BraceSpan{open: i, close: m})
			i = m + 1
			continue
		}
		i++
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

// actionsBlocks finds every ACTIONS block brace pair in the file: an
// "ActionList=ACTIONS { ... }" property or a bare "ACTIONS { ... }", at any
// nesting level (PROPERTIES, CONTROLS group entries, nested groups).
func (s *cal074Scanner) actionsBlocks() []cal074BraceSpan {
	var out []cal074BraceSpan
	seenOpen := make(map[int]bool)
	addBlock := func(open int) {
		if seenOpen[open] {
			return
		}
		m := s.matchingBrace(open)
		if m < 0 {
			return
		}
		seenOpen[open] = true
		out = append(out, cal074BraceSpan{open: open, close: m})
	}
	for i := 0; i < len(s.raw); {
		if next, ok := s.step(i); ok {
			i = next
			continue
		}
		word, end := s.readIdent(i)
		if word == "" {
			i++
			continue
		}
		switch {
		case strings.EqualFold(word, "ActionList"):
			j := s.skipSpace(end)
			if j < len(s.raw) && s.raw[j] == '=' {
				j = s.skipSpace(j + 1)
				if w2, e2 := s.readIdent(j); strings.EqualFold(w2, "ACTIONS") {
					if k := s.skipSpace(e2); k < len(s.raw) && s.raw[k] == '{' {
						addBlock(k)
					}
				}
			}
		case strings.EqualFold(word, "ACTIONS"):
			if k := s.skipSpace(end); k < len(s.raw) && s.raw[k] == '{' {
				addBlock(k)
			}
		}
		i = end
	}
	return out
}

// cal074EntryInfo is the own-level view of one entry: its ';' segments with
// nested braces, trigger bodies and comments blanked out, plus the brace
// spans nested directly inside it.
type cal074EntryInfo struct {
	segments    []string
	nested      []cal074BraceSpan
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
		if end, ok := s.triggerEndAt(i); ok {
			if end > e.close+1 {
				info.unsupported = true
				return info
			}
			seg.WriteByte(' ')
			i = end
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
			m := s.matchingBrace(i)
			if m < 0 || m >= e.close {
				info.unsupported = true
				return info
			}
			info.nested = append(info.nested, cal074BraceSpan{open: i, close: m})
			seg.WriteByte(' ')
			i = m + 1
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

	// Own OnAction triggers: inside this entry but outside every nested span.
	for k := range s.trigs {
		tr := &s.trigs[k]
		if !strings.EqualFold(tr.Name, "OnAction") || tr.StartOffset <= e.open || tr.StartOffset >= e.close {
			continue
		}
		insideNested := false
		for _, n := range info.nested {
			if tr.StartOffset > n.open && tr.StartOffset < n.close {
				insideNested = true
				break
			}
		}
		if insideNested {
			continue
		}
		if info.ownOnAction != nil {
			info.unsupported = true // duplicate own OnAction: ambiguous
			return info
		}
		info.ownOnAction = tr
	}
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
	typeSeg := strings.TrimSpace(info.segments[2])
	propSegs := info.segments[3:]
	if strings.Contains(typeSeg, "=") {
		// No type column: the third segment is already a property.
		propSegs = append([]string{typeSeg}, propSegs...)
		typeSeg = ""
	}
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
	if len(info.nested) > 0 {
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
		if !cal074IsPropKey(cal074Unquote(typeSeg)) && cal074Unquote(typeSeg) != typeSeg {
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
