package lsp

import (
	"sort"
	"strconv"
	"strings"
	"sync"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/config"
	"prereviewcal/internal/objectfile"
)

// csideIDVarFloor is the first ID handed out in a variable scope. C/SIDE
// numbers declarations from 1000, matching CAL006.
const csideIDVarFloor = 999

// csideIDMaxTargetedActions caps the per-item actions offered for a selection
// that covers many items. The document-wide action is always offered.
const csideIDMaxTargetedActions = 10

// csideIDObjectMu serializes the lazily populated caches of a shared
// ObjectFile (CodeSection, ParseTrigger, AllElementIDs) used by code actions.
var csideIDObjectMu sync.Mutex

var csideIDStructuredKinds = map[string]bool{
	"Field": true, "Control": true, "IDProperty": true, "DatasetItem": true,
	"XMLElement": true, "MenuNode": true, "Label": true,
}

// csideIDElementLabels maps an ElementID kind to its {enu, rus} display name.
var csideIDElementLabels = map[string][2]string{
	"Field":       {"Field", "Поле"},
	"Control":     {"Control", "Элемент управления"},
	"IDProperty":  {"ID property", "Свойство ID"},
	"DatasetItem": {"Dataset item", "Элемент набора данных"},
	"XMLElement":  {"XML element", "Элемент XML"},
	"MenuNode":    {"Menu node", "Узел меню"},
	"Label":       {"Label", "Надпись"},
}

// csideIDFix replaces the byte span [start, end) of ObjectFile.Raw with text;
// start == end inserts. spanStart/spanEnd is the declaration or element line
// that the cursor is matched against.
type csideIDFix struct {
	start, end int
	text       string
	spanStart  int
	spanEnd    int
	name       string
	element    bool
	oldValue   int
}

// csideIDEntry is one numbered declaration, procedure, or structured element
// of a single numbering scope. Entries are listed in document order.
type csideIDEntry struct {
	name       string
	value      int
	invalid    bool // missing or unusable ID; always a target
	present    bool // an ID token exists after the name
	insertAt   int  // insertion point for a missing @ID
	digitStart int
	digitEnd   int
	hasDigits  bool
	spanStart  int
	spanEnd    int
	element    bool
}

// csideAssignIDActions returns quick fixes that give every missing or duplicate
// @ID (procedures, variables, parameters, TextConst) and ElementID (structured
// sections) in doc a free value within its C/SIDE numbering scope.
func csideAssignIDActions(doc *docSemantic, reqRange Range, cfg *config.Config) []CodeAction {
	if doc == nil || doc.Obj == nil || doc.Conv == nil {
		return nil
	}
	if cfg == nil {
		cfg = config.Default()
	}
	fixes := csideIDFixes(doc.Obj, cfg)
	if len(fixes) == 0 {
		return nil
	}

	lang := cfg.LanguageValue()
	reqStart, reqEnd := doc.OffsetAt(reqRange.Start), doc.OffsetAt(reqRange.End)
	if reqEnd < reqStart {
		reqStart, reqEnd = reqEnd, reqStart
	}
	var under []csideIDFix
	for _, f := range fixes {
		if f.spanStart <= reqEnd && reqStart <= f.spanEnd {
			under = append(under, f)
		}
	}
	if len(fixes) == 1 && len(under) == 1 {
		return []CodeAction{csideIDBuildAction(doc, csideIDTitle(lang, under[0]), under)}
	}

	actions := make([]CodeAction, 0, len(under)+1)
	for i, f := range under {
		if i == csideIDMaxTargetedActions {
			break
		}
		actions = append(actions, csideIDBuildAction(doc, csideIDTitle(lang, f), []csideIDFix{f}))
	}
	return append(actions, csideIDBuildAction(doc, csideIDAllTitle(lang), fixes))
}

func csideIDBuildAction(doc *docSemantic, title string, fixes []csideIDFix) CodeAction {
	edits := make([]TextEdit, 0, len(fixes))
	for _, f := range fixes {
		edits = append(edits, TextEdit{Range: doc.RangeForSpan(f.start, f.end), NewText: f.text})
	}
	return CodeAction{
		Title: title,
		Kind:  CodeActionKindQuickFix,
		Edit:  &WorkspaceEdit{Changes: map[string][]TextEdit{doc.URI: edits}},
	}
}

func csideIDTitle(lang string, f csideIDFix) string {
	rus := lang != config.LanguageENU
	switch {
	case f.element && rus:
		return "Назначить свободный ElementID для '" + csideIDElementLabel(true, f) + "'"
	case f.element:
		return "Assign free ElementID to '" + csideIDElementLabel(false, f) + "'"
	case rus:
		return "Назначить свободный @ID для '" + f.name + "'"
	default:
		return "Assign free @ID to '" + f.name + "'"
	}
}

func csideIDElementLabel(rus bool, f csideIDFix) string {
	label := f.name
	if names, ok := csideIDElementLabels[f.name]; ok {
		label = names[0]
		if rus {
			label = names[1]
		}
	}
	return label + " " + strconv.Itoa(f.oldValue)
}

func csideIDAllTitle(lang string) string {
	if lang == config.LanguageENU {
		return "Assign all free @ID / ElementIDs in object"
	}
	return "Назначить свободные @ID / ElementID во всём объекте"
}

// csideIDFixes collects the fixes for every numbering scope of obj: procedure
// IDs in CODE, the global VAR, each procedure's parameters and locals, each
// embedded trigger's VAR, and the structured ElementIDs.
func csideIDFixes(obj *objectfile.ObjectFile, cfg *config.Config) []csideIDFix {
	csideIDObjectMu.Lock()
	defer csideIDObjectMu.Unlock()

	raw := obj.Raw
	var fixes []csideIDFix
	if obj.Code != nil {
		if cs := obj.CodeSection(); cs != nil {
			base := obj.Code.StartOffset
			fixes = append(fixes, csideIDProcFixes(raw, base, cs.Procedures)...)
			if cs.GlobalVars != nil {
				fixes = append(fixes, csideIDDeclFixes(raw, base, cs.GlobalVars.Decls)...)
			}
			for _, p := range cs.Procedures {
				if p == nil {
					continue
				}
				scope := append([]*cal.VarDecl(nil), p.Params...)
				if p.LocalVars != nil {
					scope = append(scope, p.LocalVars.Decls...)
				}
				fixes = append(fixes, csideIDDeclFixes(raw, base, scope)...)
			}
		}
	}
	for _, tr := range obj.Triggers {
		td := obj.ParseTrigger(tr)
		if td == nil || td.LocalVars == nil {
			continue
		}
		fixes = append(fixes, csideIDDeclFixes(raw, tr.StartOffset, td.LocalVars.Decls)...)
	}
	fixes = append(fixes, csideIDElementFixes(obj, cfg)...)
	return csideIDNonOverlapping(fixes)
}

// csideIDProcFixes numbers procedures of CODE. Event procedures are skipped
// because their header carries no single @ID.
func csideIDProcFixes(raw string, base int, procs []*cal.ProcDecl) []csideIDFix {
	entries := make([]csideIDEntry, 0, len(procs))
	for _, p := range procs {
		if p == nil || p.IsEvent {
			continue
		}
		e := csideIDAnchorEntry(raw, p.Name, p.ID, base+p.NameEnd)
		s, en := csideIDUnion(p.NameStart, p.NameEnd, p.HeaderStart, p.HeaderEnd)
		e.spanStart, e.spanEnd = base+s, base+en
		entries = append(entries, e)
	}
	return csideIDAssign(entries, 0, 0, 0)
}

// csideIDDeclFixes numbers one declaration scope. The return variable of a
// procedure is never part of a scope, so it never receives an @ID.
func csideIDDeclFixes(raw string, base int, decls []*cal.VarDecl) []csideIDFix {
	entries := make([]csideIDEntry, 0, len(decls))
	for _, vd := range decls {
		if vd == nil {
			continue
		}
		e := csideIDAnchorEntry(raw, vd.Name, vd.ID, base+vd.NameEnd)
		s, en := csideIDUnion(vd.NameStart, vd.NameEnd, vd.StartOffset, vd.EndOffset)
		e.spanStart, e.spanEnd = base+s, base+en
		entries = append(entries, e)
	}
	return csideIDAssign(entries, 0, 0, csideIDVarFloor)
}

// csideIDAnchorEntry describes a declaration or procedure whose @ID token, if
// any, is parsed as id and follows the name ending at nameEnd.
func csideIDAnchorEntry(raw, name, id string, nameEnd int) csideIDEntry {
	e := csideIDEntry{name: name, present: id != "", invalid: true, insertAt: nameEnd}
	if e.present {
		e.digitStart, e.digitEnd, e.hasDigits = csideIDDigitRun(raw, nameEnd)
		if v, err := strconv.Atoi(id); err == nil {
			e.value, e.invalid = v, false
		}
	}
	return e
}

// csideIDElementFixes numbers the structured ElementIDs, grouped by kind and
// owner path, the same scopes CAL040 uses. Fields draw from the configured
// Table object range; other elements continue above their scope's maximum.
func csideIDElementFixes(obj *objectfile.ObjectFile, cfg *config.Config) []csideIDFix {
	var order []string
	groups := make(map[string][]csideIDEntry)
	for _, el := range obj.AllElementIDs() {
		if !csideIDStructuredKinds[el.Kind] {
			continue
		}
		key := el.Kind + "\x00" + el.OwnerPath
		if _, ok := groups[key]; !ok {
			order = append(order, key)
		}
		s, en := csideIDLineSpan(obj.Raw, el.Start, el.End)
		groups[key] = append(groups[key], csideIDEntry{
			name:       el.Kind,
			value:      el.Value,
			invalid:    el.Value <= 0,
			present:    true,
			hasDigits:  true,
			digitStart: el.Start,
			digitEnd:   el.End,
			spanStart:  s,
			spanEnd:    en,
			element:    true,
		})
	}

	lo, hi := csideIDFieldRange(cfg)
	var fixes []csideIDFix
	for _, key := range order {
		entries := groups[key]
		sort.SliceStable(entries, func(i, j int) bool { return entries[i].digitStart < entries[j].digitStart })
		if entries[0].name == "Field" {
			fixes = append(fixes, csideIDAssign(entries, lo, hi, lo-1)...)
		} else {
			fixes = append(fixes, csideIDAssign(entries, 0, 0, csideIDVarFloor)...)
		}
	}
	return fixes
}

// csideIDAssign returns the fixes that give every missing or duplicate ID of one
// scope a free value. The first valid occurrence keeps its ID. New IDs go above
// floor and above every existing ID in [lo, hi]; hi == 0 leaves the range open.
func csideIDAssign(entries []csideIDEntry, lo, hi, floor int) []csideIDFix {
	used := make(map[int]bool, len(entries))
	kept := make(map[int]bool, len(entries))
	target := make([]bool, len(entries))
	maxVal := floor
	for i, e := range entries {
		if e.invalid {
			target[i] = true
			continue
		}
		used[e.value] = true
		if (hi == 0 || (e.value >= lo && e.value <= hi)) && e.value > maxVal {
			maxVal = e.value
		}
		if kept[e.value] {
			target[i] = true
		} else {
			kept[e.value] = true
		}
	}

	next := maxVal + 1
	alloc := func() (int, bool) {
		v, ok := csideIDFree(used, next, hi)
		if !ok && hi != 0 {
			v, ok = csideIDFree(used, lo, hi)
		}
		if ok {
			used[v] = true
			if v >= next {
				next = v + 1
			}
		}
		return v, ok
	}

	var fixes []csideIDFix
	for i, e := range entries {
		if !target[i] || (e.present && !e.hasDigits) {
			continue
		}
		v, ok := alloc()
		if !ok {
			continue
		}
		f := csideIDFix{
			spanStart: e.spanStart,
			spanEnd:   e.spanEnd,
			name:      e.name,
			element:   e.element,
			oldValue:  e.value,
		}
		if e.present {
			f.start, f.end, f.text = e.digitStart, e.digitEnd, strconv.Itoa(v)
		} else {
			f.start, f.end, f.text = e.insertAt, e.insertAt, "@"+strconv.Itoa(v)
		}
		fixes = append(fixes, f)
	}
	return fixes
}

// csideIDFree returns the first value >= from that is not in used. hi == 0
// means no upper bound.
func csideIDFree(used map[int]bool, from, hi int) (int, bool) {
	for n := from; hi == 0 || n <= hi; n++ {
		if !used[n] {
			return n, true
		}
	}
	return 0, false
}

// csideIDFieldRange returns the ID range for table fields: the configured
// Table object range, or 50000-99999 when the configuration is unusable.
func csideIDFieldRange(cfg *config.Config) (lo, hi int) {
	lo, hi = cfg.Uniqueness.RangeFor("Table")
	if lo <= 0 || hi < lo {
		return 50000, 99999
	}
	return lo, hi
}

// csideIDDigitRun locates the digits of an "@<id>" anchor that follows pos.
// Spaces and tabs are allowed around the '@'.
func csideIDDigitRun(raw string, pos int) (start, end int, ok bool) {
	i := csideIDSkipBlanks(raw, pos)
	if i >= len(raw) || raw[i] != '@' {
		return 0, 0, false
	}
	i = csideIDSkipBlanks(raw, i+1)
	start = i
	for i < len(raw) && raw[i] >= '0' && raw[i] <= '9' {
		i++
	}
	return start, i, i > start
}

func csideIDSkipBlanks(raw string, i int) int {
	for i < len(raw) && (raw[i] == ' ' || raw[i] == '\t') {
		i++
	}
	return i
}

// csideIDUnion returns the smallest span covering both [s1, e1) and [s2, e2).
func csideIDUnion(s1, e1, s2, e2 int) (int, int) {
	if s2 < s1 {
		s1 = s2
	}
	if e2 > e1 {
		e1 = e2
	}
	return s1, e1
}

// csideIDLineSpan returns the full line span containing [start, end) in raw.
func csideIDLineSpan(raw string, start, end int) (int, int) {
	if start < 0 || end > len(raw) || start > end {
		return start, end
	}
	ls := strings.LastIndexByte(raw[:start], '\n') + 1
	le := len(raw)
	if i := strings.IndexByte(raw[end:], '\n'); i >= 0 {
		le = end + i
	}
	return ls, le
}

// csideIDNonOverlapping orders fixes by position and drops any fix that would
// overlap an earlier one, so the resulting WorkspaceEdit is always valid.
func csideIDNonOverlapping(fixes []csideIDFix) []csideIDFix {
	sort.SliceStable(fixes, func(i, j int) bool {
		if fixes[i].start != fixes[j].start {
			return fixes[i].start < fixes[j].start
		}
		return fixes[i].end < fixes[j].end
	})
	out := fixes[:0]
	prevEnd := -1
	for _, f := range fixes {
		if f.start < prevEnd {
			continue
		}
		out = append(out, f)
		prevEnd = f.end
	}
	return out
}
