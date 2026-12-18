package rules

import (
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/objectfile"
)

// CAL041 enforces uniqueness of variable and function (procedure) names within
// their scope, targeting duplicates introduced by git merges.
//
// Scopes checked: the global VAR block, each procedure/trigger-local VAR block,
// each procedure's parameter list, and the set of procedure names in CODE.
//
// A declaration is "incoming" when its normalized text is not found (in
// occurrence order) among the baseline-version declarations of that name, or the
// name does not exist in the baseline at all: names that exist in untouched
// baseline code are immutable and never rewritten.
//
//   - Pure duplicate (identical normalized declaration; for procedures the whole
//     unit text up to END, normalized case/whitespace-insensitively and with
//     @IDs stripped) -> the incoming copy is removed automatically.
//   - Conflict (different types/properties or different bodies) -> error
//     diagnostic listing both locations. With rules.CAL041.renameSuffix set, the
//     incoming declaration is renamed with that suffix and references are
//     updated only inside diff-changed code of the same object; references
//     outside the diff scope produce a warning and are left untouched.
//   - Incoming local/parameter shadowing a global name -> warning only.
//
// CAL041 is enabled by default but runs only in diff mode (ProcessDiff, or a
// brand-new file without a base version): in full-file Process there is no
// baseline, so incoming duplicates cannot be told apart from untouched code and
// the rule stays silent. Builtin-name conflicts are handled by the existing
// rules (see builtin_conflict tests) and are not duplicated here.

const (
	dupScopeGlobal = 0 // global VAR declaration (references scanned object-wide)
	dupScopeUnit   = 1 // procedure-local VAR or parameter
	dupScopeTrig   = 2 // trigger-local VAR declaration
	dupScopeProc   = 3 // CODE procedure name
	dupMaxPasses   = 8
)

// dupInfo is one duplicate group of same-named declarations.
type dupInfo struct {
	lower    string
	decls    []*cal.VarDecl
	norms    []string
	incoming []bool
	keepIdx  int
}

// classifyDupGroup greedily matches current normalized declaration texts against
// the ordered baseline texts for the name: unmatched occurrences are incoming.
// The kept (immutable anchor) declaration is the first baseline-side one, or the
// first occurrence when the whole group is new.
func classifyDupGroup(norms []string, oldTexts []string) (incoming []bool, keepIdx int) {
	incoming = make([]bool, len(norms))
	oi := 0
	for i, n := range norms {
		if oi < len(oldTexts) && oldTexts[oi] == n {
			oi++
			continue
		}
		incoming[i] = true
	}
	keepIdx = -1
	for i := range norms {
		if !incoming[i] {
			keepIdx = i
			break
		}
	}
	if keepIdx == -1 {
		keepIdx = 0
		incoming[0] = false
	}
	return incoming, keepIdx
}

func findVarDupGroups(decls []*cal.VarDecl, oldTexts func(string) []string) []dupInfo {
	var order []string
	byName := make(map[string][]*cal.VarDecl)
	for _, vd := range decls {
		if vd.Name == "" {
			continue
		}
		k := strings.ToLower(vd.Name)
		if _, seen := byName[k]; !seen {
			order = append(order, k)
		}
		byName[k] = append(byName[k], vd)
	}
	var groups []dupInfo
	for _, k := range order {
		ds := byName[k]
		if len(ds) < 2 {
			continue
		}
		norms := make([]string, len(ds))
		for i, vd := range ds {
			norms[i] = cal.NormalizeSignature(vd.DeclText, false)
		}
		var old []string
		if oldTexts != nil {
			old = oldTexts(k)
		}
		incoming, keepIdx := classifyDupGroup(norms, old)
		groups = append(groups, dupInfo{lower: k, decls: ds, norms: norms, incoming: incoming, keepIdx: keepIdx})
	}
	return groups
}

// groupProcsByName groups non-EVENT procedures by lowercased name.
func groupProcsByName(cs *cal.CodeSection) ([]string, map[string][]int) {
	var order []string
	byName := make(map[string][]int)
	for i, p := range cs.Procedures {
		if p.Name == "" || p.IsEvent {
			continue
		}
		k := strings.ToLower(p.Name)
		if _, seen := byName[k]; !seen {
			order = append(order, k)
		}
		byName[k] = append(byName[k], i)
	}
	return order, byName
}

func procNorms(code string, ps []*cal.ProcDecl) []string {
	norms := make([]string, len(ps))
	for i, p := range ps {
		if p.EndOffset > p.StartOffset && p.EndOffset <= len(code) {
			norms[i] = cal.NormalizeSignature(code[p.StartOffset:p.EndOffset], true)
		}
	}
	// Unparsable/empty units are never treated as incoming (immutable).
	for i, n := range norms {
		if n == "" {
			norms[i] = dupUnparsed
		}
	}
	return norms
}

// dupUnparsed marks procedure units whose text could not be normalized; they are
// excluded from duplicate removal (we never delete what we cannot read).
const dupUnparsed = "\x00unparsed"

func isUnparsedNorm(norms []string, i int) bool { return norms[i] == dupUnparsed }

// dupRefRegion is a searchable body region for reference updates. Offsets of the
// returned edits are relative to region text; owners translate by sliceStart.
type dupRefRegion struct {
	text       string
	fileBase   int // absolute file offset of text[0]
	sliceStart int // offset of text inside its owner string (code or trigger raw)
	inCode     bool
	allowed    map[int]bool // non-nil: only these body-relative token lines may be edited
	skipAll    bool         // untouched baseline unit: every reference is out of scope
	shadow     map[string]bool
	triggerIdx int // index into obj.Triggers; -1 for CODE procedures
}

// pendingRename records a resolved rename whose reference updates run after the
// declaration edits have been committed and offsets re-parsed.
type pendingRename struct {
	scope       int
	targetProc  int // dupScopeUnit: index into cs.Procedures (owner)
	targetTrig  int // dupScopeTrig: index into obj.Triggers (owner)
	oldLower    string
	newName     string
	line        int // file line of the renamed declaration
	spanStart   int // absolute obj.Raw byte range of the renamed declaration name
	spanEnd     int
	isProc      bool
	procIdx     int // dupScopeProc: index into cs.Procedures of the renamed procedure
	keepProcIdx int // dupScopeProc: index into cs.Procedures of the survivor
}

type dupCtx struct {
	obj        *objectfile.ObjectFile
	cfg        *config.Config
	fscope     *diffscope.FileScope
	suffix     string
	diags      []Diagnostic
	finalCode  string         // CODE text after Pass A/B/C ("" when unchanged/unavailable)
	codeLayers []appliedLayer // edit layers from obj.Code.Raw -> current code
}

func (c *dupCtx) recordCodeLayer(oldCode string, edits []textEdit, newCode string) {
	if len(edits) == 0 || oldCode == newCode {
		return
	}
	spans := textEditsToSpanEdits(oldCode, 0, edits)
	if layer, ok := buildAppliedLayer(oldCode, spans, newCode); ok {
		c.codeLayers = append(c.codeLayers, layer)
	}
}

func (c *dupCtx) remapCodeSpan(codeBase, start, end int) (int, int) {
	if start < 0 || end < start {
		return -1, -1
	}
	if len(c.codeLayers) == 0 {
		return start, end
	}
	s, e, ok := mapRangeThroughLayers(c.codeLayers, start-codeBase, end-codeBase)
	if !ok {
		return -1, -1
	}
	return codeBase + s, codeBase + e
}

func (c *dupCtx) remapCodeDiags(fromIdx, codeBase int) {
	if len(c.codeLayers) == 0 {
		return
	}
	for i := fromIdx; i < len(c.diags); i++ {
		c.diags[i].Start, c.diags[i].End = c.remapCodeSpan(codeBase, c.diags[i].Start, c.diags[i].End)
	}
}

// dupWhere identifies the declaration scope a CAL041 diagnostic refers to. Each
// scope has dedicated catalog keys per action (removed / renamed / conflict
// reason) so no pre-formatted English fragment is ever spliced into a template.
type dupWhere int

const (
	whereGlobalVar   dupWhere = iota // global VAR section
	whereProcVar                     // local VAR of a procedure
	whereProcParam                   // parameters of a procedure
	whereTrigVar                     // local VAR of a trigger
	whereCodeSection                 // CODE section (procedure names)
)

func (c *dupCtx) diag(sev Severity, fixed bool, line, spanStart, spanEnd int, key string, args ...any) {
	c.diags = append(c.diags, newDiag(config.RuleDuplicateName, sev, line, fixed, key, args...).
		withSpan(spanStart, spanEnd))
}

// runDuplicateNameRule is the CAL041 pass entry point (engine Pass 0b).
func runDuplicateNameRule(obj *objectfile.ObjectFile, cfg *config.Config, fscope *diffscope.FileScope) ([]objectfile.SpanEdit, []Diagnostic) {
	if !fscope.HasDiff() {
		return nil, nil
	}
	c := &dupCtx{obj: obj, cfg: cfg, fscope: fscope, suffix: cfg.DuplicateRenameSuffix()}
	if !c.dupCandidatesPossible() {
		return nil, nil
	}
	return c.runFull()
}

// runFull is the complete CAL041 pass. It is only reached when
// dupCandidatesPossible reports a candidate.
func (c *dupCtx) runFull() ([]objectfile.SpanEdit, []Diagnostic) {
	obj := c.obj
	var edits []objectfile.SpanEdit
	if obj.Code != nil {
		edits = append(edits, c.processCode()...)
	}
	for ti := range obj.Triggers {
		edits = append(edits, c.processTrigger(ti)...)
	}
	c.shadowWarnings()
	return edits, c.diags
}

// ---------------------------------------------------------------------------
// Clean-diff fast path
// ---------------------------------------------------------------------------

// dupCandidatesPossible reports whether the full pass could emit any edit or
// diagnostic. It only looks at declarations, parsed from copies of the CODE
// section and trigger texts whose statement bodies are elided, so an untouched
// 400-procedure object is never lexed body by body. A false result guarantees
// that the full pass would return no edits and no diagnostics. Input the elision
// does not model exactly counts as a candidate and takes the full pass.
func (c *dupCtx) dupCandidatesPossible() bool {
	globals := make(map[string]bool)
	if c.obj.Code != nil {
		cs, ok := elidedCodeSection(c.obj.Code.Raw, c.fscope)
		if !ok {
			return true
		}
		if cs.GlobalVars != nil {
			for _, vd := range cs.GlobalVars.Decls {
				if vd.Name != "" {
					globals[strings.ToLower(vd.Name)] = true
				}
			}
			if varGroupsIncoming(cs.GlobalVars.Decls, c.fscope.OldGlobalDeclTexts) {
				return true
			}
		}
		if hasDuplicateProcNames(cs.Procedures) {
			return true
		}
		for _, proc := range cs.Procedures {
			us := c.fscope.ProcScope(proc)
			if us.Mode == diffscope.ModeSkip {
				continue
			}
			if proc.LocalVars != nil && varGroupsIncoming(proc.LocalVars.Decls, us.OldLocalDeclTexts) {
				return true
			}
			if varGroupsIncoming(proc.Params, us.OldParamDeclTexts) {
				return true
			}
			if len(globals) > 0 && shadowsGlobal(globals, us, proc.Params) {
				return true
			}
			if proc.LocalVars != nil && len(globals) > 0 && shadowsGlobal(globals, us, proc.LocalVars.Decls) {
				return true
			}
		}
	}
	for ti := range c.obj.Triggers {
		tr := c.obj.Triggers[ti]
		us := c.fscope.TriggerScope(tr)
		if us.Mode == diffscope.ModeSkip {
			continue
		}
		td, ok := elidedTrigger(tr.Raw)
		if !ok {
			return true
		}
		if td.LocalVars == nil {
			continue
		}
		if varGroupsIncoming(td.LocalVars.Decls, us.OldLocalDeclTexts) {
			return true
		}
		if len(globals) > 0 && shadowsGlobal(globals, us, td.LocalVars.Decls) {
			return true
		}
	}
	return false
}

// varGroupsIncoming reports whether any same-named group of decls contains an
// incoming declaration, i.e. whether the full pass would act on that group.
func varGroupsIncoming(decls []*cal.VarDecl, oldTexts func(string) []string) bool {
	if !hasDuplicateDeclNames(decls) {
		return false
	}
	for _, info := range findVarDupGroups(decls, oldTexts) {
		for _, in := range info.incoming {
			if in {
				return true
			}
		}
	}
	return false
}

// shadowsGlobal reports whether a declaration would trigger a shadow warning:
// it has a global name and the unit did not already declare that name in the
// base version (same condition as shadowWarnings).
func shadowsGlobal(globals map[string]bool, us *diffscope.UnitScope, decls []*cal.VarDecl) bool {
	for _, vd := range decls {
		if vd.Name == "" || !globals[strings.ToLower(vd.Name)] {
			continue
		}
		if len(us.OldLocalDeclTexts(vd.Name)) == 0 && len(us.OldParamDeclTexts(vd.Name)) == 0 {
			return true
		}
	}
	return false
}

// hasDuplicateDeclNames reports whether two named decls share a lowercased name.
// Ordinary C/AL names are ASCII, so their comparison avoids allocations.
func hasDuplicateDeclNames(decls []*cal.VarDecl) bool {
	for i := 0; i < len(decls); i++ {
		if decls[i].Name == "" {
			continue
		}
		for j := i + 1; j < len(decls); j++ {
			if decls[j].Name != "" && lowerNameEqual(decls[i].Name, decls[j].Name) {
				return true
			}
		}
	}
	return false
}

// hasDuplicateProcNames reports whether two non-EVENT procedures share a
// lowercased name, as groupProcsByName would group them. Names are sorted by a
// hash of their lowercased form and only equal-hash runs are compared.
func hasDuplicateProcNames(procs []*cal.ProcDecl) bool {
	type nameKey struct {
		hash uint64
		idx  int
	}
	keys := make([]nameKey, 0, len(procs))
	for i, p := range procs {
		if p.Name == "" || p.IsEvent {
			continue
		}
		keys = append(keys, nameKey{hash: lowerNameHash(p.Name), idx: i})
	}
	sort.Slice(keys, func(a, b int) bool { return keys[a].hash < keys[b].hash })
	for a := 0; a < len(keys); a++ {
		for b := a + 1; b < len(keys) && keys[b].hash == keys[a].hash; b++ {
			if lowerNameEqual(procs[keys[a].idx].Name, procs[keys[b].idx].Name) {
				return true
			}
		}
	}
	return false
}

// lowerNameHash is an FNV-1a hash of the lowercased name. Names that compare
// equal under lowerNameEqual hash equally.
func lowerNameHash(name string) uint64 {
	if !isASCIIString(name) {
		name = strings.ToLower(name)
	}
	h := uint64(14695981039346656037)
	for i := 0; i < len(name); i++ {
		c := name[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		h ^= uint64(c)
		h *= 1099511628211
	}
	return h
}

func lowerNameEqual(a, b string) bool {
	if !isASCIIString(a) || !isASCIIString(b) {
		return strings.ToLower(a) == strings.ToLower(b)
	}
	return strings.EqualFold(a, b)
}

func isASCIIString(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// elidedCodeSection parses the CODE section with every procedure and
// documentation body replaced by "BEGIN END". Declarations and headers are
// unchanged, so the result is exact for everything CAL041 inspects before a
// rename. Untouched (ModeSkip) procedures with a plain header are left out of
// the parse and returned as name-only records, which are all the procedure-name
// check needs for them. ok is false when the elision cannot be verified against
// the parse.
func elidedCodeSection(raw string, fscope *diffscope.FileScope) (*cal.CodeSection, bool) {
	var probe cal.ProcDecl
	skip := func(name, id string) bool {
		probe.Name, probe.ID = name, id
		return fscope.ProcScope(&probe).Mode == diffscope.ModeSkip
	}
	skel, begins, stubs, ok := elideBodies(raw, skip)
	if !ok {
		return nil, false
	}
	cs := cal.ParseCodeSection(skel)
	matched := 0
	for _, p := range cs.Procedures {
		if p.BodyStart < 0 {
			continue
		}
		if !hasOffset(begins, p.BodyStart) {
			return nil, false
		}
		matched++
	}
	if cs.DocStart >= 0 {
		if !hasOffset(begins, cs.DocStart) {
			return nil, false
		}
		matched++
	}
	if matched != len(begins) {
		return nil, false
	}
	cs.Procedures = append(cs.Procedures, stubs...)
	return cs, true
}

// elidedTrigger is the trigger counterpart of elidedCodeSection.
func elidedTrigger(raw string) (*cal.TriggerDecl, bool) {
	skel, begins, _, ok := elideBodies(raw, nil)
	if !ok || len(begins) > 1 {
		return nil, false
	}
	td := cal.ParseTrigger(skel)
	if len(begins) == 1 && td.BodyStart != begins[0] {
		return nil, false
	}
	return td, true
}

// hasOffset reports whether the ascending offsets slice contains off.
func hasOffset(offsets []int, off int) bool {
	i := sort.SearchInts(offsets, off)
	return i < len(offsets) && offsets[i] == off
}

// elideBodies returns raw with the text of every top-level BEGIN ... END block
// reduced to "BEGIN END". Everything else (declarations, headers, comments and
// strings outside bodies) is copied byte-for-byte. It also returns the offsets
// of the kept BEGIN keywords in the result. Bodies are scanned for word tokens
// only and never tokenized. ok is false for input outside the modeled subset:
// non-ASCII text outside strings and comments, malformed numbers or unbalanced
// blocks. The lexical rules mirror cal.Lex.
//
// With skip non-nil, the segment that precedes a body (attributes, keyword,
// header and VAR section of a procedure) is dropped when stubSegment accepts
// it: the procedure is untouched and its name and ID are plainly readable. Its
// name and ID are returned as bare procedure records instead, which is all the
// CAL041 checks need for untouched procedures.
func elideBodies(raw string, skip func(name, id string) bool) (string, []int, []*cal.ProcDecl, bool) {
	var b strings.Builder
	var begins []int
	var stubs []*cal.ProcDecl
	copied := 0   // raw[:copied] is already written
	segStart := 0 // start of the text between the previous body and this BEGIN
	i := 0
	for {
		ws, we, found, ok := nextWord(raw, i)
		if !ok {
			return "", nil, nil, false
		}
		if !found {
			break
		}
		i = we
		if !isWordFold(raw[ws:we], "BEGIN") {
			continue
		}
		end, ok := bodyEnd(raw, we)
		if !ok {
			return "", nil, nil, false
		}
		if skip != nil && segStart > 0 {
			if name, id, ok := stubSegment(raw[segStart:ws], skip); ok {
				b.WriteString(raw[copied:segStart])
				stubs = append(stubs, &cal.ProcDecl{Name: name, ID: id, BodyStart: -1, BodyEnd: -1})
				copied = endOfStatement(raw, end)
				segStart = copied
				i = end
				continue
			}
		}
		b.WriteString(raw[copied:ws])
		begins = append(begins, b.Len())
		b.WriteString("BEGIN END")
		copied = end
		segStart = endOfStatement(raw, end)
		i = end
	}
	if len(begins) == 0 && len(stubs) == 0 {
		return raw, nil, nil, true
	}
	b.WriteString(raw[copied:])
	return b.String(), begins, stubs, true
}

// endOfStatement returns the offset just past the ';' that follows a body END
// (after trivia), or end itself when there is none.
func endOfStatement(raw string, end int) int {
	j := skipTrivia(raw, end)
	if j < len(raw) && raw[j] == ';' {
		return j + 1
	}
	return end
}

// stubSegment reports whether the procedure segment head (the text between the
// previous body and this procedure's BEGIN) is an untouched procedure with a
// plain header and returns its name and ID. A segment with further unit
// keywords in its VAR section is never stubbed.
func stubSegment(head string, skip func(name, id string) bool) (string, string, bool) {
	_, name, id, headEnd, ok := plainProcHeader(head)
	if !ok || !skip(name, id) {
		return "", "", false
	}
	rest := head[headEnd:]
	for i := 0; ; {
		ws, we, found, ok := nextWord(rest, i)
		if !ok {
			return "", "", false
		}
		if !found {
			break
		}
		i = we
		w := rest[ws:we]
		if isWordFold(w, "LOCAL") || isWordFold(w, "EVENT") || isWordFold(w, "PROCEDURE") {
			return "", "", false
		}
	}
	return name, id, true
}

// plainProcHeader reads the attributes, optional LOCAL, PROCEDURE keyword, name
// and "@id" of a non-EVENT procedure segment. nameRaw is the name token as
// written, name its unquoted form (cal.Token.IdentName) and headEnd the offset
// just past the ID. ok is false for anything else.
func plainProcHeader(head string) (nameRaw, name, id string, headEnd int, ok bool) {
	n := len(head)
	i := skipTrivia(head, 0)
	for i < n && head[i] == '[' {
		j, good := skipBrackets(head, i)
		if !good {
			return "", "", "", 0, false
		}
		i = skipTrivia(head, j)
	}
	we := asciiWordEnd(head, i)
	if we < 0 {
		return "", "", "", 0, false
	}
	if isWordFold(head[i:we], "LOCAL") {
		i = skipTrivia(head, we)
		we = asciiWordEnd(head, i)
		if we < 0 {
			return "", "", "", 0, false
		}
	}
	if !isWordFold(head[i:we], "PROCEDURE") {
		return "", "", "", 0, false
	}
	i = skipTrivia(head, we)
	if i >= n {
		return "", "", "", 0, false
	}
	if head[i] == '"' {
		end, good := quotedIdentEnd(head, i)
		if !good {
			return "", "", "", 0, false
		}
		nameRaw = head[i:end]
		name = strings.ReplaceAll(head[i+1:end-1], `""`, `"`)
		i = end
	} else {
		end := asciiWordEnd(head, i)
		if end < 0 {
			return "", "", "", 0, false
		}
		nameRaw = head[i:end]
		name = nameRaw
		i = end
	}
	i = skipTrivia(head, i)
	if i >= n || head[i] != '@' {
		return "", "", "", 0, false
	}
	i = skipTrivia(head, i+1)
	j := i
	for j < n && head[j] >= '0' && head[j] <= '9' {
		j++
	}
	if j == i || (j < n && (head[j] >= utf8.RuneSelf || isASCIIIdentPart(head[j]))) {
		return "", "", "", 0, false
	}
	return nameRaw, name, head[i:j], j, true
}

// quotedIdentEnd returns the offset just past the quoted identifier starting at
// i. ok is false when the identifier is not closed on its line.
func quotedIdentEnd(s string, i int) (int, bool) {
	j := i + 1
	for j < len(s) {
		switch s[j] {
		case '\n':
			return 0, false
		case '"':
			if j+1 < len(s) && s[j+1] == '"' {
				j += 2
				continue
			}
			return j + 1, true
		}
		j++
	}
	return 0, false
}

// skipBrackets returns the offset just past the bracket group starting at i.
func skipBrackets(s string, i int) (int, bool) {
	depth := 0
	for j := i; j < len(s); {
		c := s[j]
		switch {
		case c >= utf8.RuneSelf:
			return 0, false
		case c == '\'' || c == '"':
			j = skipDelimited(s, j)
		case c == '{':
			j = skipBraceComment(s, j)
		case c == '/' && j+1 < len(s) && s[j+1] == '/':
			j = skipLineComment(s, j)
		case c == '[':
			depth++
			j++
		case c == ']':
			depth--
			j++
			if depth == 0 {
				return j, true
			}
		default:
			j++
		}
	}
	return 0, false
}

// asciiWordEnd returns the end of the unquoted identifier starting at i, or -1
// when there is none or it runs into non-ASCII text.
func asciiWordEnd(s string, i int) int {
	if i >= len(s) || !isASCIIIdentStart(s[i]) {
		return -1
	}
	j := i + 1
	for j < len(s) && isASCIIIdentPart(s[j]) {
		j++
	}
	if j < len(s) && s[j] >= utf8.RuneSelf {
		return -1
	}
	return j
}

// skipTrivia returns the offset of the first byte at or after i that is not
// whitespace or a comment.
func skipTrivia(s string, i int) int {
	for i < len(s) {
		c := s[i]
		switch {
		case c == ' ' || c == '\t' || c == '\r' || c == '\n':
			i++
		case c == '/' && i+1 < len(s) && s[i+1] == '/':
			i = skipLineComment(s, i)
		case c == '{':
			i = skipBraceComment(s, i)
		default:
			return i
		}
	}
	return i
}

// bodyEnd returns the offset just past the END that closes a block whose BEGIN
// ends at from, counting BEGIN and CASE openers like cal.scanMatchingEnd.
func bodyEnd(raw string, from int) (int, bool) {
	depth := 1
	i := from
	for {
		ws, we, found, ok := nextWord(raw, i)
		if !ok || !found {
			return 0, false
		}
		i = we
		word := raw[ws:we]
		switch {
		case isWordFold(word, "BEGIN"), isWordFold(word, "CASE"):
			depth++
		case isWordFold(word, "END"):
			depth--
			if depth == 0 {
				return we, true
			}
		}
	}
}

func isWordFold(word, want string) bool {
	return len(word) == len(want) && strings.EqualFold(word, want)
}

// nextWord returns the next unquoted identifier word at or after i, skipping
// strings, quoted identifiers, comments and numeric literals as cal.Lex does.
// found is false at the end of s; ok is false outside the modeled subset.
func nextWord(s string, i int) (ws, we int, found, ok bool) {
	n := len(s)
	for i < n {
		c := s[i]
		if !scanSpecialByte[c] {
			i++
			continue
		}
		switch {
		case c >= utf8.RuneSelf:
			return 0, 0, false, false
		case c == '\'' || c == '"':
			i = skipDelimited(s, i)
		case c == '{':
			i = skipBraceComment(s, i)
		case c == '/' && i+1 < n && s[i+1] == '/':
			i = skipLineComment(s, i)
		case isASCIIIdentStart(c):
			j := i + 1
			for j < n && isASCIIIdentPart(s[j]) {
				j++
			}
			if j < n && s[j] >= utf8.RuneSelf {
				return 0, 0, false, false
			}
			return i, j, true, true
		case c >= '0' && c <= '9':
			j, good := numberEnd(s, i)
			if !good {
				return 0, 0, false, false
			}
			i = j
		default:
			i++
		}
	}
	return 0, 0, false, true
}

// scanSpecialByte marks the bytes nextWord must inspect: identifier starts,
// digits, quotes, comment openers and non-ASCII bytes. Every other byte is
// skipped without a branch chain.
var scanSpecialByte = func() (t [256]bool) {
	for c := 0; c < 256; c++ {
		t[c] = c >= utf8.RuneSelf || isASCIIIdentStart(byte(c)) || (c >= '0' && c <= '9') ||
			c == '\'' || c == '"' || c == '{' || c == '/'
	}
	return t
}()

// skipDelimited skips a '...' string or "..." quoted identifier starting at i.
// Doubled quotes escape the delimiter and an unterminated literal ends at a
// newline, as in cal.Lex.
func skipDelimited(s string, i int) int {
	q := s[i]
	n := len(s)
	j := i + 1
	for j < n {
		if s[j] == q {
			if j+1 < n && s[j+1] == q {
				j += 2
				continue
			}
			return j + 1
		}
		if s[j] == '\n' {
			return j
		}
		j++
	}
	return n
}

func skipBraceComment(s string, i int) int {
	depth := 1
	j := i + 1
	for j < len(s) && depth > 0 {
		switch s[j] {
		case '{':
			depth++
		case '}':
			depth--
		}
		j++
	}
	return j
}

func skipLineComment(s string, i int) int {
	j := i + 2
	for j < len(s) && s[j] != '\n' && s[j] != '\r' {
		j++
	}
	return j
}

// numberEnd returns the end of the numeric literal starting at i (digits,
// optional decimal part and D/DT/T/L suffix), mirroring cal.Lex. ok is false
// when the literal is followed by non-ASCII text, which is not modeled.
func numberEnd(s string, i int) (int, bool) {
	n := len(s)
	j := i + 1
	for j < n && s[j] >= '0' && s[j] <= '9' {
		j++
	}
	if j < n && s[j] == '.' && j+1 < n && s[j+1] != '.' && s[j+1] >= '0' && s[j+1] <= '9' {
		j++
		for j < n && s[j] >= '0' && s[j] <= '9' {
			j++
		}
	}
	if j+1 < n && (s[j] == 'D' || s[j] == 'd') && (s[j+1] == 'T' || s[j+1] == 't') {
		next, good := identPartAt(s, j+2)
		if !good {
			return 0, false
		}
		if !next {
			return j + 2, true
		}
	}
	if j < n && strings.IndexByte("DdTtLl", s[j]) >= 0 {
		next, good := identPartAt(s, j+1)
		if !good {
			return 0, false
		}
		if !next {
			return j + 1, true
		}
	}
	return j, true
}

// identPartAt reports whether s[idx] continues an identifier. ok is false when
// the byte is non-ASCII.
func identPartAt(s string, idx int) (part, ok bool) {
	if idx >= len(s) {
		return false, true
	}
	if s[idx] >= utf8.RuneSelf {
		return false, false
	}
	return isASCIIIdentPart(s[idx]), true
}

func isASCIIIdentStart(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func isASCIIIdentPart(c byte) bool {
	return isASCIIIdentStart(c) || (c >= '0' && c <= '9')
}

// varConflict reports a non-identical incoming duplicate that was not renamed.
// w/wname select the scope-specific key; collide switches to the rename-suffix
// collision reason.
func (c *dupCtx) varConflict(name string, line, spanStart, spanEnd, keepLine int, w dupWhere, wname string, collide bool) {
	switch w {
	case whereGlobalVar:
		if collide {
			c.diag(SeverityError, false, line, spanStart, spanEnd, i18n.MsgCAL041ConflictGlobalSuffix, name, keepLine, c.suffix)
		} else {
			c.diag(SeverityError, false, line, spanStart, spanEnd, i18n.MsgCAL041ConflictGlobalDiffer, name, keepLine)
		}
	case whereProcVar:
		if collide {
			c.diag(SeverityError, false, line, spanStart, spanEnd, i18n.MsgCAL041ConflictProcVarSuffix, name, keepLine, wname, c.suffix)
		} else {
			c.diag(SeverityError, false, line, spanStart, spanEnd, i18n.MsgCAL041ConflictProcVarDiffer, name, keepLine, wname)
		}
	case whereProcParam:
		if collide {
			c.diag(SeverityError, false, line, spanStart, spanEnd, i18n.MsgCAL041ConflictProcParamSuffix, name, keepLine, wname, c.suffix)
		} else {
			c.diag(SeverityError, false, line, spanStart, spanEnd, i18n.MsgCAL041ConflictProcParamDiffer, name, keepLine, wname)
		}
	case whereTrigVar:
		if collide {
			c.diag(SeverityError, false, line, spanStart, spanEnd, i18n.MsgCAL041ConflictTrigVarSuffix, name, keepLine, wname, c.suffix)
		} else {
			c.diag(SeverityError, false, line, spanStart, spanEnd, i18n.MsgCAL041ConflictTrigVarDiffer, name, keepLine, wname)
		}
	default: // whereCodeSection
		if collide {
			c.diag(SeverityError, false, line, spanStart, spanEnd, i18n.MsgCAL041ConflictCodeSuffix, name, keepLine, c.suffix)
		} else {
			c.diag(SeverityError, false, line, spanStart, spanEnd, i18n.MsgCAL041ConflictCodeDiffer, name, keepLine)
		}
	}
}

// dupRemoved reports the automatic removal of one pure duplicate declaration.
func (c *dupCtx) dupRemoved(name string, line, spanStart, spanEnd int, w dupWhere, wname string) {
	switch w {
	case whereGlobalVar:
		c.diag(SeverityInfo, true, line, spanStart, spanEnd, i18n.MsgCAL041RemovedGlobal, name)
	case whereProcVar:
		c.diag(SeverityInfo, true, line, spanStart, spanEnd, i18n.MsgCAL041RemovedProcVar, name, wname)
	case whereProcParam:
		c.diag(SeverityInfo, true, line, spanStart, spanEnd, i18n.MsgCAL041RemovedProcParam, name, wname)
	case whereTrigVar:
		c.diag(SeverityInfo, true, line, spanStart, spanEnd, i18n.MsgCAL041RemovedTrigVar, name, wname)
	default: // whereCodeSection
		c.diag(SeverityInfo, true, line, spanStart, spanEnd, i18n.MsgCAL041RemovedCode, name)
	}
}

// dupRenamed reports a conflicting declaration that was renamed with the
// configured suffix (CODE-section procedures have their own message, emitted by
// procConflicts).
func (c *dupCtx) dupRenamed(name, newName string, line, spanStart, spanEnd int, w dupWhere, wname string) {
	switch w {
	case whereGlobalVar:
		c.diag(SeverityInfo, true, line, spanStart, spanEnd, i18n.MsgCAL041RenamedGlobal, name, newName)
	case whereProcVar:
		c.diag(SeverityInfo, true, line, spanStart, spanEnd, i18n.MsgCAL041RenamedProcVar, name, newName, wname)
	case whereProcParam:
		c.diag(SeverityInfo, true, line, spanStart, spanEnd, i18n.MsgCAL041RenamedProcParam, name, newName, wname)
	default: // whereTrigVar
		c.diag(SeverityInfo, true, line, spanStart, spanEnd, i18n.MsgCAL041RenamedTrigVar, name, newName, wname)
	}
}

// resolveRenameName applies the renameSuffix policy for one conflicting
// declaration: returns the new name, or ok=false when renaming is disabled or
// would collide (with an error diagnostic emitted in both cases).
func (c *dupCtx) resolveRenameName(name, lower string, occupied map[string]bool, line, spanStart, spanEnd, keepLine int, w dupWhere, wname string) (string, bool) {
	if c.suffix == "" {
		c.varConflict(name, line, spanStart, spanEnd, keepLine, w, wname, false)
		return "", false
	}
	newName := name + c.suffix
	newLower := strings.ToLower(newName)
	if newLower == lower || occupied[newLower] || conflictsGlobalBuiltin(newName) {
		c.varConflict(name, line, spanStart, spanEnd, keepLine, w, wname, true)
		return "", false
	}
	occupied[newLower] = true
	return newName, true
}

// ---------------------------------------------------------------------------
// CODE section
// ---------------------------------------------------------------------------

func (c *dupCtx) processCode() []objectfile.SpanEdit {
	code := c.obj.Code.Raw
	codeBase := c.obj.Code.StartOffset
	codeLine := func(off int) int {
		if off > len(code) {
			off = len(code)
		}
		return c.obj.LineOfOffset(codeBase) + strings.Count(code[:off], "\n")
	}

	// ---- Pass A: remove pure duplicates (iterate until stable). ----
	for pass := 0; pass < dupMaxPasses; pass++ {
		cs := cal.ParseCodeSection(code)
		var edits []textEdit
		diagStart := len(c.diags)

		if cs.GlobalVars != nil && len(cs.GlobalVars.Decls) > 1 {
			for _, info := range findVarDupGroups(cs.GlobalVars.Decls, c.fscope.OldGlobalDeclTexts) {
				edits = append(edits, c.pureVarRemovals(code, cs.GlobalVars, codeBase, codeLine, info, whereGlobalVar, "")...)
			}
		}
		for pi := range cs.Procedures {
			proc := cs.Procedures[pi]
			us := c.fscope.ProcScope(proc)
			if us.Mode == diffscope.ModeSkip {
				continue
			}
			if proc.LocalVars != nil && len(proc.LocalVars.Decls) > 1 {
				for _, info := range findVarDupGroups(proc.LocalVars.Decls, us.OldLocalDeclTexts) {
					edits = append(edits, c.pureVarRemovals(code, proc.LocalVars, codeBase, codeLine, info, whereProcVar, proc.Name)...)
				}
			}
			if len(proc.Params) > 1 {
				for _, info := range findVarDupGroups(proc.Params, us.OldParamDeclTexts) {
					edits = append(edits, c.pureParamRemovals(code, proc, codeBase, codeLine, info, whereProcParam, proc.Name)...)
				}
			}
		}
		edits = append(edits, c.pureProcRemovals(code, cs, codeBase, codeLine)...)
		c.remapCodeDiags(diagStart, codeBase)

		if len(edits) == 0 {
			break
		}
		nextCode := applyTextEdits(code, edits)
		c.recordCodeLayer(code, edits, nextCode)
		code = nextCode
	}

	// ---- Pass B: conflicts -> error diagnostics or renames. ----
	cs := cal.ParseCodeSection(code)
	occupied := c.occupiedNames(cs)
	var editsB []textEdit
	var pendings []pendingRename
	diagStartB := len(c.diags)

	if cs.GlobalVars != nil && len(cs.GlobalVars.Decls) > 1 {
		for _, info := range findVarDupGroups(cs.GlobalVars.Decls, c.fscope.OldGlobalDeclTexts) {
			ed, ps := c.varConflicts(code, codeBase, codeLine, info, dupScopeGlobal, -1, occupied, whereGlobalVar, "")
			editsB = append(editsB, ed...)
			pendings = append(pendings, ps...)
		}
	}
	for pi := range cs.Procedures {
		proc := cs.Procedures[pi]
		us := c.fscope.ProcScope(proc)
		if us.Mode == diffscope.ModeSkip {
			continue
		}
		if proc.LocalVars != nil && len(proc.LocalVars.Decls) > 1 {
			for _, info := range findVarDupGroups(proc.LocalVars.Decls, us.OldLocalDeclTexts) {
				ed, ps := c.varConflicts(code, codeBase, codeLine, info, dupScopeUnit, pi, occupied, whereProcVar, proc.Name)
				editsB = append(editsB, ed...)
				pendings = append(pendings, ps...)
			}
		}
		if len(proc.Params) > 1 {
			for _, info := range findVarDupGroups(proc.Params, us.OldParamDeclTexts) {
				ed, ps := c.varConflicts(code, codeBase, codeLine, info, dupScopeUnit, pi, occupied, whereProcParam, proc.Name)
				editsB = append(editsB, ed...)
				pendings = append(pendings, ps...)
			}
		}
	}
	ed, ps := c.procConflicts(code, cs, codeBase, codeLine, occupied)
	editsB = append(editsB, ed...)
	pendings = append(pendings, ps...)
	c.remapCodeDiags(diagStartB, codeBase)
	for i := range pendings {
		pendings[i].spanStart, pendings[i].spanEnd = c.remapCodeSpan(codeBase, pendings[i].spanStart, pendings[i].spanEnd)
	}

	if len(editsB) > 0 {
		nextCode := applyTextEdits(code, editsB)
		c.recordCodeLayer(code, editsB, nextCode)
		code = nextCode
	}

	// ---- Pass C: reference updates for the renames decided in Pass B. ----
	allTrigEdits := make([][]textEdit, len(c.obj.Triggers))
	if len(pendings) > 0 {
		csC := cal.ParseCodeSection(code)
		for _, p := range pendings {
			codeEdits, trigEdits := c.applyRename(csC, p)
			nextCode := applyTextEdits(code, codeEdits)
			c.recordCodeLayer(code, codeEdits, nextCode)
			code = nextCode
			for ti, e := range trigEdits {
				if len(e) > 0 {
					allTrigEdits[ti] = append(allTrigEdits[ti], e...)
				}
			}
			if len(codeEdits) > 0 {
				csC = cal.ParseCodeSection(code)
			}
		}
	}
	c.finalCode = code

	var spanEdits []objectfile.SpanEdit
	if code != c.obj.Code.Raw {
		spanEdits = append(spanEdits, objectfile.SpanEdit{Start: codeBase, End: c.obj.Code.EndOffset, NewText: code})
	}
	for ti, e := range allTrigEdits {
		if len(e) == 0 {
			continue
		}
		tr := c.obj.Triggers[ti]
		spanEdits = append(spanEdits, objectfile.SpanEdit{Start: tr.StartOffset, End: tr.EndOffset, NewText: applyTextEdits(tr.Raw, e)})
	}
	return spanEdits
}

// pureVarRemovals removes incoming VAR declarations identical (normalized) to a
// surviving declaration of the same section.
func (c *dupCtx) pureVarRemovals(raw string, vs *cal.VarSection, codeBase int, codeLine func(int) int, info dupInfo, w dupWhere, wname string) []textEdit {
	var edits []textEdit
	survivors := make(map[string]bool)
	for i, vd := range info.decls {
		if i == info.keepIdx || !info.incoming[i] {
			survivors[info.norms[i]] = true
			continue
		}
		if survivors[info.norms[i]] {
			edits = append(edits, buildVarRemovalEdits(raw, vs, []*cal.VarDecl{vd}, false, 4)...)
			c.dupRemoved(vd.Name, codeLine(vd.NameStart), codeBase+vd.NameStart, codeBase+vd.NameEnd, w, wname)
			continue
		}
		survivors[info.norms[i]] = true
	}
	return edits
}

// pureParamRemovals removes incoming parameters identical to a surviving one.
func (c *dupCtx) pureParamRemovals(code string, proc *cal.ProcDecl, codeBase int, codeLine func(int) int, info dupInfo, w dupWhere, wname string) []textEdit {
	var edits []textEdit
	survivors := make(map[string]bool)
	for i, vd := range info.decls {
		if i == info.keepIdx || !info.incoming[i] {
			survivors[info.norms[i]] = true
			continue
		}
		if survivors[info.norms[i]] {
			edits = append(edits, paramRemovalEdit(code, proc, vd))
			c.dupRemoved(vd.Name, codeLine(vd.NameStart), codeBase+vd.NameStart, codeBase+vd.NameEnd, w, wname)
			continue
		}
		survivors[info.norms[i]] = true
	}
	return edits
}

// paramRemovalEdit removes a parameter together with its separating ';'
// (the following one, or the preceding one for the last parameter).
func paramRemovalEdit(code string, proc *cal.ProcDecl, vd *cal.VarDecl) textEdit {
	headerEnd := proc.HeaderEnd
	if headerEnd > len(code) {
		headerEnd = len(code)
	}
	i := vd.EndOffset
	for i < headerEnd && (code[i] == ' ' || code[i] == '\t' || code[i] == '\r' || code[i] == '\n') {
		i++
	}
	if i < headerEnd && code[i] == ';' {
		return textEdit{start: vd.StartOffset, end: i + 1}
	}
	j := vd.StartOffset - 1
	for j > proc.HeaderStart && (code[j] == ' ' || code[j] == '\t' || code[j] == '\r' || code[j] == '\n') {
		j--
	}
	if j > proc.HeaderStart && code[j] == ';' {
		return textEdit{start: j, end: vd.EndOffset}
	}
	return textEdit{start: vd.StartOffset, end: vd.EndOffset}
}

// pureProcRemovals removes incoming procedures identical (normalized, incl. the
// whole BEGIN..END body) to a surviving one.
func (c *dupCtx) pureProcRemovals(code string, cs *cal.CodeSection, codeBase int, codeLine func(int) int) []textEdit {
	order, byName := groupProcsByName(cs)
	var edits []textEdit
	for _, k := range order {
		idxs := byName[k]
		if len(idxs) < 2 {
			continue
		}
		ps := make([]*cal.ProcDecl, len(idxs))
		for i, pi := range idxs {
			ps[i] = cs.Procedures[pi]
		}
		norms := procNorms(code, ps)
		incoming, keepIdx := classifyDupGroup(norms, c.fscope.OldProcTexts(k))
		survivors := make(map[string]bool)
		for i, p := range ps {
			if i == keepIdx || !incoming[i] {
				survivors[norms[i]] = true
				continue
			}
			if isUnparsedNorm(norms, i) || isUnparsedNorm(norms, keepIdx) {
				continue
			}
			if survivors[norms[i]] {
				edits = append(edits, textEdit{start: p.StartOffset, end: procRemovalEnd(code, p.EndOffset)})
				c.dupRemoved(p.Name, codeLine(p.NameStart), codeBase+p.NameStart, codeBase+p.NameEnd, whereCodeSection, "")
				continue
			}
			survivors[norms[i]] = true
		}
	}
	return edits
}

// procConflicts reports (or renames, with renameSuffix) incoming procedures that
// share a name with a surviving procedure but are not identical.
func (c *dupCtx) procConflicts(code string, cs *cal.CodeSection, codeBase int, codeLine func(int) int, occupied map[string]bool) ([]textEdit, []pendingRename) {
	order, byName := groupProcsByName(cs)
	var edits []textEdit
	var pendings []pendingRename
	for _, k := range order {
		idxs := byName[k]
		if len(idxs) < 2 {
			continue
		}
		ps := make([]*cal.ProcDecl, len(idxs))
		for i, pi := range idxs {
			ps[i] = cs.Procedures[pi]
		}
		norms := procNorms(code, ps)
		incoming, keepIdx := classifyDupGroup(norms, c.fscope.OldProcTexts(k))
		keepLine := codeLine(cs.Procedures[idxs[keepIdx]].NameStart)
		survivors := make(map[string]bool)
		for i, pi := range idxs {
			if i == keepIdx || !incoming[i] {
				survivors[norms[i]] = true
				continue
			}
			if isUnparsedNorm(norms, i) || isUnparsedNorm(norms, keepIdx) {
				continue
			}
			if survivors[norms[i]] {
				continue // pure duplicate: removed by Pass A
			}
			survivors[norms[i]] = true
			p := cs.Procedures[pi]
			line := codeLine(p.NameStart)
			spanStart, spanEnd := codeBase+p.NameStart, codeBase+p.NameEnd
			newName, ok := c.resolveRenameName(p.Name, k, occupied, line, spanStart, spanEnd, keepLine, whereCodeSection, "")
			if !ok {
				continue
			}
			edits = append(edits, textEdit{start: p.NameStart, end: p.NameEnd, newText: cal.FormatIdent(newName, false)})
			pendings = append(pendings, pendingRename{
				scope:       dupScopeProc,
				oldLower:    k,
				newName:     newName,
				line:        line,
				spanStart:   spanStart,
				spanEnd:     spanEnd,
				isProc:      true,
				procIdx:     pi,
				keepProcIdx: idxs[keepIdx],
			})
			c.diag(SeverityInfo, true, line, spanStart, spanEnd, i18n.MsgCAL041ProcRenamed, p.Name, keepLine, newName)
		}
	}
	return edits, pendings
}

// varConflicts turns conflicting (non-identical) incoming duplicates of a VAR
// declaration group into rename edits + pending reference renames, or into error
// diagnostics when renameSuffix is unset.
func (c *dupCtx) varConflicts(code string, codeBase int, codeLine func(int) int, info dupInfo, scope, procIdx int, occupied map[string]bool, w dupWhere, wname string) ([]textEdit, []pendingRename) {
	var edits []textEdit
	var pendings []pendingRename
	keepLine := codeLine(info.decls[info.keepIdx].NameStart)
	survivors := make(map[string]bool)
	for i, vd := range info.decls {
		if i == info.keepIdx || !info.incoming[i] {
			survivors[info.norms[i]] = true
			continue
		}
		if survivors[info.norms[i]] {
			continue // pure duplicate: removed by Pass A
		}
		survivors[info.norms[i]] = true
		line := codeLine(vd.NameStart)
		spanStart, spanEnd := codeBase+vd.NameStart, codeBase+vd.NameEnd
		newName, ok := c.resolveRenameName(vd.Name, info.lower, occupied, line, spanStart, spanEnd, keepLine, w, wname)
		if !ok {
			continue
		}
		edits = append(edits, textEdit{start: vd.NameStart, end: vd.NameEnd, newText: cal.FormatIdent(newName, vd.IsQuoted)})
		pendings = append(pendings, pendingRename{scope: scope, targetProc: procIdx, targetTrig: -1, oldLower: info.lower, newName: newName, line: line, spanStart: spanStart, spanEnd: spanEnd})
		c.dupRenamed(vd.Name, newName, line, spanStart, spanEnd, w, wname)
	}
	return edits, pendings
}

// occupiedNames gathers all lowercased names that a CAL041 rename must not
// collide with inside the object.
func (c *dupCtx) occupiedNames(cs *cal.CodeSection) map[string]bool {
	occupied := make(map[string]bool)
	add := func(name string) {
		if name != "" {
			occupied[strings.ToLower(name)] = true
		}
	}
	if cs != nil {
		if cs.GlobalVars != nil {
			for _, vd := range cs.GlobalVars.Decls {
				add(vd.Name)
			}
		}
		for _, p := range cs.Procedures {
			if !p.IsEvent {
				add(p.Name)
			}
			for _, vd := range p.Params {
				add(vd.Name)
			}
			if p.ReturnVar != nil {
				add(p.ReturnVar.Name)
			}
			if p.LocalVars != nil {
				for _, vd := range p.LocalVars.Decls {
					add(vd.Name)
				}
			}
		}
	}
	for _, di := range c.obj.DataItems {
		add(di.Name)
	}
	for _, f := range c.obj.TableFields {
		add(f.Name)
	}
	for k := range c.obj.ExternalRefs {
		occupied[k] = true
	}
	return occupied
}

// ---------------------------------------------------------------------------
// Embedded triggers
// ---------------------------------------------------------------------------

func (c *dupCtx) processTrigger(ti int) []objectfile.SpanEdit {
	tr := c.obj.Triggers[ti]
	us := c.fscope.TriggerScope(tr)
	if us.Mode == diffscope.ModeSkip {
		return nil
	}
	td := cal.ParseTrigger(tr.Raw)
	if td.LocalVars == nil || len(td.LocalVars.Decls) < 2 {
		return nil
	}

	var cs *cal.CodeSection
	if c.obj.Code != nil {
		code := c.obj.Code.Raw
		if c.finalCode != "" {
			code = c.finalCode
		}
		cs = cal.ParseCodeSection(code)
	}
	occupied := c.occupiedNames(cs)

	var edits []textEdit
	var pendings []pendingRename
	lineOf := func(vd *cal.VarDecl) int { return c.obj.LineOfOffset(tr.StartOffset + vd.NameStart) }
	for _, info := range findVarDupGroups(td.LocalVars.Decls, us.OldLocalDeclTexts) {
		keepLine := lineOf(info.decls[info.keepIdx])
		survivors := make(map[string]bool)
		for i, vd := range info.decls {
			if i == info.keepIdx || !info.incoming[i] {
				survivors[info.norms[i]] = true
				continue
			}
			line := lineOf(vd)
			spanStart, spanEnd := tr.StartOffset+vd.NameStart, tr.StartOffset+vd.NameEnd
			if survivors[info.norms[i]] {
				edits = append(edits, buildVarRemovalEdits(tr.Raw, td.LocalVars, []*cal.VarDecl{vd}, true, tr.BaseIndent)...)
				c.dupRemoved(vd.Name, line, spanStart, spanEnd, whereTrigVar, tr.Name)
				continue
			}
			survivors[info.norms[i]] = true
			newName, ok := c.resolveRenameName(vd.Name, info.lower, occupied, line, spanStart, spanEnd, keepLine, whereTrigVar, tr.Name)
			if !ok {
				continue
			}
			edits = append(edits, textEdit{start: vd.NameStart, end: vd.NameEnd, newText: cal.FormatIdent(newName, vd.IsQuoted)})
			pendings = append(pendings, pendingRename{scope: dupScopeTrig, targetProc: -1, targetTrig: ti, oldLower: info.lower, newName: newName, line: line, spanStart: spanStart, spanEnd: spanEnd})
			c.dupRenamed(vd.Name, newName, line, spanStart, spanEnd, whereTrigVar, tr.Name)
		}
	}
	if len(pendings) > 0 && td.BodyStart >= 0 && td.BodyEnd > td.BodyStart {
		var allowed map[int]bool
		if us.Mode == diffscope.ModePartial {
			allowed = us.ChangedBodyLines(tr.Raw[td.BodyStart:td.BodyEnd])
		}
		region := dupRefRegion{
			text:       tr.Raw[td.BodyStart:td.BodyEnd],
			fileBase:   tr.StartOffset + td.BodyStart,
			sliceStart: td.BodyStart,
			inCode:     false,
			allowed:    allowed,
			triggerIdx: ti,
		}
		for _, p := range pendings {
			_, re := c.renameRefsInRegion(region, p)
			for _, ed := range re {
				edits = append(edits, textEdit{start: ed.start + td.BodyStart, end: ed.end + td.BodyStart, newText: ed.newText})
			}
		}
	}
	if len(edits) == 0 {
		return nil
	}
	return []objectfile.SpanEdit{{Start: tr.StartOffset, End: tr.EndOffset, NewText: applyTextEdits(tr.Raw, edits)}}
}

// ---------------------------------------------------------------------------
// Reference updates
// ---------------------------------------------------------------------------

// applyRename rewrites references to a renamed symbol inside diff-changed code
// and collects out-of-scope reference lines for warnings.
func (c *dupCtx) applyRename(cs *cal.CodeSection, p pendingRename) ([]textEdit, [][]textEdit) {
	var codeEdits []textEdit
	out := make([][]textEdit, len(c.obj.Triggers))
	var outside []int

	var regions []dupRefRegion
	switch p.scope {
	case dupScopeUnit:
		if p.targetProc >= 0 && p.targetProc < len(cs.Procedures) {
			regions = append(regions, c.procRegion(cs, p.targetProc))
		}
	case dupScopeTrig:
		// references were updated inside processTrigger
	default:
		for pi := range cs.Procedures {
			if p.isProc && pi == p.keepProcIdx {
				continue // survivor body's references resolve to the survivor itself
			}
			regions = append(regions, c.procRegion(cs, pi))
		}
		for ti := range c.obj.Triggers {
			regions = append(regions, c.triggerRegion(ti))
		}
	}

	for _, r := range regions {
		ro, re := c.renameRefsInRegion(r, p)
		outside = append(outside, ro...)
		for _, ed := range re {
			if r.inCode {
				codeEdits = append(codeEdits, textEdit{start: r.sliceStart + ed.start, end: r.sliceStart + ed.end, newText: ed.newText})
			} else {
				out[r.triggerIdx] = append(out[r.triggerIdx], ed)
			}
		}
	}

	if p.isProc && c.obj.ExternalRefs[p.oldLower] {
		c.diag(SeverityWarning, false, p.line, p.spanStart, p.spanEnd, i18n.MsgCAL041OutPropsRef, p.oldLower)
	}
	c.warnOutsideRefs(p, outside)
	return codeEdits, out
}

// warnOutsideRefs collects the out-of-scope reference lines for a rename and
// reports them. "reference(s)"/"line(s)" plurality and the optional "(+%d more)"
// tail are encoded in dedicated catalog keys (the plural forms are always
// consistent: shown = min(dedup, maxListed), "+N more" implies len(dedup) > 5).
func (c *dupCtx) warnOutsideRefs(p pendingRename, outside []int) {
	if len(outside) == 0 {
		return
	}
	sort.Ints(outside)
	dedup := outside[:0]
	for i, ln := range outside {
		if i == 0 || ln != outside[i-1] {
			dedup = append(dedup, ln)
		}
	}
	const maxListed = 5
	shown := dedup
	extra := 0
	if len(shown) > maxListed {
		extra = len(shown) - maxListed
		shown = shown[:maxListed]
	}
	lines := make([]string, 0, len(shown))
	for _, ln := range shown {
		lines = append(lines, fmt.Sprintf("%d", ln))
	}
	lineList := strings.Join(lines, ", ")
	switch {
	case extra > 0 && p.isProc:
		c.diag(SeverityWarning, false, p.line, p.spanStart, p.spanEnd, i18n.MsgCAL041OutProcMore, p.oldLower, p.newName, lineList, extra)
	case extra > 0:
		c.diag(SeverityWarning, false, p.line, p.spanStart, p.spanEnd, i18n.MsgCAL041OutDeclMore, p.oldLower, p.newName, lineList, extra)
	case p.isProc:
		if len(dedup) > 1 {
			c.diag(SeverityWarning, false, p.line, p.spanStart, p.spanEnd, i18n.MsgCAL041OutProcMany, p.oldLower, p.newName, lineList)
		} else {
			c.diag(SeverityWarning, false, p.line, p.spanStart, p.spanEnd, i18n.MsgCAL041OutProcOne, p.oldLower, p.newName, lineList)
		}
	default:
		if len(dedup) > 1 {
			c.diag(SeverityWarning, false, p.line, p.spanStart, p.spanEnd, i18n.MsgCAL041OutDeclMany, p.oldLower, p.newName, lineList)
		} else {
			c.diag(SeverityWarning, false, p.line, p.spanStart, p.spanEnd, i18n.MsgCAL041OutDeclOne, p.oldLower, p.newName, lineList)
		}
	}
}

func (c *dupCtx) procRegion(cs *cal.CodeSection, pi int) dupRefRegion {
	proc := cs.Procedures[pi]
	us := c.fscope.ProcScope(proc)
	r := dupRefRegion{inCode: true, sliceStart: proc.BodyStart, triggerIdx: -1}
	if proc.BodyStart < 0 || proc.BodyEnd <= proc.BodyStart {
		r.skipAll = true
		return r
	}
	body := cs.Raw[proc.BodyStart:proc.BodyEnd]
	r.text = body
	r.fileBase = c.obj.Code.StartOffset + proc.BodyStart
	r.shadow = unitShadowNames(proc.Params, proc.ReturnVar, proc.LocalVars)
	switch us.Mode {
	case diffscope.ModePartial:
		r.allowed = us.ChangedBodyLines(body)
	case diffscope.ModeSkip:
		r.skipAll = true
	}
	return r
}

func (c *dupCtx) triggerRegion(ti int) dupRefRegion {
	tr := c.obj.Triggers[ti]
	us := c.fscope.TriggerScope(tr)
	r := dupRefRegion{triggerIdx: ti}
	td := cal.ParseTrigger(tr.Raw)
	if td.BodyStart < 0 || td.BodyEnd <= td.BodyStart {
		r.skipAll = true
		return r
	}
	body := tr.Raw[td.BodyStart:td.BodyEnd]
	r.text = body
	r.fileBase = tr.StartOffset + td.BodyStart
	r.sliceStart = td.BodyStart
	if us.Mode == diffscope.ModePartial {
		r.allowed = us.ChangedBodyLines(body)
	} else if us.Mode == diffscope.ModeSkip {
		r.skipAll = true
	}
	return r
}

func unitShadowNames(params []*cal.VarDecl, retVar *cal.VarDecl, localVars *cal.VarSection) map[string]bool {
	names := make(map[string]bool)
	for _, vd := range params {
		names[strings.ToLower(vd.Name)] = true
	}
	if retVar != nil {
		names[strings.ToLower(retVar.Name)] = true
	}
	if localVars != nil {
		for _, vd := range localVars.Decls {
			names[strings.ToLower(vd.Name)] = true
		}
	}
	return names
}

// renameRefsInRegion renames unqualified identifier references oldLower ->
// newName inside one region, restricted to allowed lines, and returns the
// out-of-scope file lines. Returned edits use region-relative offsets.
func (c *dupCtx) renameRefsInRegion(r dupRefRegion, p pendingRename) ([]int, []textEdit) {
	if r.text == "" {
		return nil, nil
	}
	var outside []int
	var edits []textEdit
	tokens := cal.Lex(r.text)
	for i, tok := range tokens {
		if tok.Kind != cal.TokIdent && tok.Kind != cal.TokQuotedIdent {
			continue
		}
		if strings.ToLower(tok.IdentName()) != p.oldLower {
			continue
		}
		if isMemberAccess(tokens, i) {
			continue
		}
		if tok.Kind == cal.TokIdent && cal.IsStatementKeyword(tok.Text) {
			continue
		}
		if tok.Kind == cal.TokIdent && cal.IsGlobalBuiltin(tok.Text) {
			next := cal.NextCode(tokens, i+1)
			isAssignLHS := next != -1 && (tokens[next].Kind == cal.TokAssign || tokens[next].Kind == cal.TokPlusAssign ||
				tokens[next].Kind == cal.TokMinusAssign || tokens[next].Kind == cal.TokMulAssign || tokens[next].Kind == cal.TokDivAssign)
			if !isAssignLHS && tok.Text == strings.ToUpper(tok.Text) {
				continue // bare uppercase builtin reference in RHS position
			}
		}
		if r.skipAll {
			outside = append(outside, c.obj.LineOfOffset(r.fileBase+tok.Start))
			continue
		}
		if p.scope == dupScopeGlobal && r.shadow != nil && r.shadow[p.oldLower] {
			continue // shadowed by a unit-local declaration
		}
		if r.allowed != nil && !r.allowed[tok.Line] {
			outside = append(outside, c.obj.LineOfOffset(r.fileBase+tok.Start))
			continue
		}
		edits = append(edits, textEdit{start: tok.Start, end: tok.End, newText: cal.FormatIdent(p.newName, tok.Kind == cal.TokQuotedIdent)})
	}
	return outside, edits
}

// ---------------------------------------------------------------------------
// Shadowing warnings (never auto-fixed)
// ---------------------------------------------------------------------------

func (c *dupCtx) shadowWarnings() {
	var cs *cal.CodeSection
	code := ""
	if c.obj.Code != nil {
		code = c.obj.Code.Raw
		if c.finalCode != "" {
			code = c.finalCode
		}
		cs = cal.ParseCodeSection(code)
	}
	globals := make(map[string]*cal.VarDecl)
	if cs != nil && cs.GlobalVars != nil {
		for _, gv := range cs.GlobalVars.Decls {
			if gv.Name != "" {
				globals[strings.ToLower(gv.Name)] = gv
			}
		}
	}
	codeBase := 0
	if c.obj.Code != nil {
		codeBase = c.obj.Code.StartOffset
	}
	shadowStart := len(c.diags)
	for _, proc := range proceduresOf(cs) {
		us := c.fscope.ProcScope(proc)
		if us.Mode == diffscope.ModeSkip {
			continue
		}
		check := func(vd *cal.VarDecl, isParam bool) {
			if vd.Name == "" {
				return
			}
			g, ok := globals[strings.ToLower(vd.Name)]
			if !ok {
				return
			}
			if len(us.OldLocalDeclTexts(vd.Name)) > 0 || len(us.OldParamDeclTexts(vd.Name)) > 0 {
				return // shadow existed already in the untouched baseline
			}
			if isParam {
				c.diag(SeverityWarning, false, c.obj.LineOfOffset(codeBase+vd.NameStart),
					codeBase+vd.NameStart, codeBase+vd.NameEnd,
					i18n.MsgCAL041ShadowProcParam, vd.Name, proc.Name, g.Name)
			} else {
				c.diag(SeverityWarning, false, c.obj.LineOfOffset(codeBase+vd.NameStart),
					codeBase+vd.NameStart, codeBase+vd.NameEnd,
					i18n.MsgCAL041ShadowProcVar, vd.Name, proc.Name, g.Name)
			}
		}
		for _, vd := range proc.Params {
			check(vd, true)
		}
		if proc.LocalVars != nil {
			for _, vd := range proc.LocalVars.Decls {
				check(vd, false)
			}
		}
	}
	c.remapCodeDiags(shadowStart, codeBase)
	for ti := range c.obj.Triggers {
		tr := c.obj.Triggers[ti]
		us := c.fscope.TriggerScope(tr)
		if us.Mode == diffscope.ModeSkip {
			continue
		}
		td := cal.ParseTrigger(tr.Raw)
		if td.LocalVars == nil {
			continue
		}
		for _, vd := range td.LocalVars.Decls {
			if vd.Name == "" {
				continue
			}
			g, ok := globals[strings.ToLower(vd.Name)]
			if !ok || len(us.OldLocalDeclTexts(vd.Name)) > 0 {
				continue
			}
			c.diag(SeverityWarning, false, c.obj.LineOfOffset(tr.StartOffset+vd.NameStart),
				tr.StartOffset+vd.NameStart, tr.StartOffset+vd.NameEnd,
				i18n.MsgCAL041ShadowTrigVar, vd.Name, tr.Name, g.Name)
		}
	}
}

func proceduresOf(cs *cal.CodeSection) []*cal.ProcDecl {
	if cs == nil {
		return nil
	}
	return cs.Procedures
}
