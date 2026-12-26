package rules

import (
	"bytes"
	"sort"
	"strings"
	"unicode/utf8"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/objectfile"
	"prereviewcal/internal/semantic"
	"prereviewcal/internal/uniqueness"
)

type Severity string

const (
	SeverityInfo    Severity = "info"
	SeverityWarning Severity = "warning"
	SeverityError   Severity = "error"
)

// TextEdit is a byte-range replacement in the original input. Start and End
// are 0-based byte offsets with half-open [Start, End) semantics, using the
// same coordinates as Diagnostic.Start/End (including any UTF-8 BOM present
// in the input). An insertion has Start == End.
type TextEdit struct {
	Start   int
	End     int
	NewText string
}

// Fix is one complete code-action proposal. Its edits are applied atomically:
// either every edit in the proposal can be applied or the proposal is
// discarded as a whole.
type Fix struct {
	Title string
	Edits []TextEdit
	// ManualOnly marks a proposal offered only as an explicit Quick Fix
	// (Ctrl+.). It is excluded from CollectFixAllEdits (source.fixAll).
	ManualOnly bool
}

// ProcessMode selects the processing pipeline behavior.
type ProcessMode int

const (
	// ModeFix is the default CLI/fix pipeline: rules are applied in sequence,
	// later passes see the rewritten buffer, and the resulting bytes are
	// returned in Result.Output.
	ModeFix ProcessMode = iota
	// ModeAnalyze is a read-only analysis on one immutable ObjectFile: the
	// input is parsed once, no rule pass mutates the buffer, Result.Output is
	// the original input bytes and Result.Changed is false. Fixable findings
	// carry structured Diagnostic.Fixes in original-input coordinates.
	ModeAnalyze
)

// Diagnostic reports a finding or automatic fix applied by a rule.
type Diagnostic struct {
	Rule         string
	Severity     Severity
	Line         int
	OriginalLine int // 1-based line in the original input before earlier fix passes shifted lines
	// Start / End are the 0-based inclusive/exclusive UTF-8 byte offsets in
	// the original input (-1 when no reliable byte range is known).
	Start   int
	End     int
	Message string
	Fixed   bool
	// MessageKey / MessageArgs carry the internal/i18n catalog key and format
	// arguments so findings can be rendered in the configured language.
	// Message stays the canonical English rendering (asserted by tests and
	// stored artifacts); an empty MessageKey means the message was composed
	// dynamically and LocalizedMessage falls back to it verbatim.
	MessageKey  string
	MessageArgs []any
	// ProblemKey / ProblemArgs optionally override the pre-fix problem catalog
	// entry and arguments when the problem description requires extra arguments
	// not present in MessageArgs (e.g. CAL010/CAL011 suffix). When empty,
	// ProblemMessage renders MessageKey's ProblemENU/ProblemRUS variant.
	ProblemKey  string
	ProblemArgs []any
	// Fixes holds structured code-action proposals in the original input
	// coordinates. It is populated in ModeAnalyze; ModeFix leaves it nil.
	Fixes []Fix
}

// newDiag builds a Diagnostic whose Message is the canonical English rendering
// of the i18n catalog template registered under key, keeping the key and
// args for localized output via Diagnostic.Format / LocalizedMessage.
func newDiag(rule string, sev Severity, line int, fixed bool, key string, args ...any) Diagnostic {
	return Diagnostic{
		Rule:        rule,
		Severity:    sev,
		Line:        line,
		Start:       -1,
		End:         -1,
		Fixed:       fixed,
		Message:     i18n.FormatENU(key, args...),
		MessageKey:  key,
		MessageArgs: args,
	}
}

// withSpan attaches a byte range [start, end) to d. Invalid arguments (a
// negative start or end before start) leave the range unknown (-1, -1).
func (d Diagnostic) withSpan(start, end int) Diagnostic {
	if start < 0 || end < start {
		d.Start, d.End = -1, -1
		return d
	}
	d.Start, d.End = start, end
	return d
}

// HasRange reports whether the diagnostic carries a non-negative byte range.
func (d Diagnostic) HasRange() bool {
	return d.Start >= 0 && d.End >= d.Start
}

// withProblem attaches an explicit pre-fix problem catalog key and args to d.
func (d Diagnostic) withProblem(key string, args ...any) Diagnostic {
	d.ProblemKey = key
	d.ProblemArgs = args
	return d
}

// LocalizedMessage returns the diagnostic message in the requested language
// ("rus" or "enu"), falling back to the canonical English Message when no
// catalog key is attached. For auto-fixable diagnostics this describes the
// applied fix in past tense.
func (d Diagnostic) LocalizedMessage(lang string) string {
	return i18n.Message(lang, d.MessageKey, d.MessageArgs, d.Message)
}

// ProblemMessage returns the present-tense problem description in the requested
// language for pre-fix contexts (`check`, JSON/CodeQuality reports, GitLab MR
// review, `fix --diff`). For non-fixable diagnostics (or entries without a
// separate problem template) it returns the same text as LocalizedMessage.
func (d Diagnostic) ProblemMessage(lang string) string {
	if d.ProblemKey != "" {
		return i18n.ProblemMessage(lang, d.ProblemKey, d.ProblemArgs, d.Message)
	}
	return i18n.ProblemMessage(lang, d.MessageKey, d.MessageArgs, d.Message)
}

// Format renders the full CLI diagnostic line ("line %d: [%s] (%s) %s" in
// English) in the requested language for applied fixes (`fix`).
func (d Diagnostic) Format(lang string) string {
	statusKey := i18n.UICLIStatusWarn
	switch {
	case d.Fixed && d.Severity == SeverityWarning:
		statusKey = i18n.UICLIStatusFixedWarn
	case d.Fixed:
		statusKey = i18n.UICLIStatusFixed
	case d.Severity == SeverityInfo:
		statusKey = i18n.UISevInfo
	case d.Severity == SeverityError:
		statusKey = i18n.UICLIStatusError
	}
	return i18n.Format(lang, i18n.UICLIDiagLine, d.Line, d.Rule, i18n.Format(lang, statusKey), d.LocalizedMessage(lang))
}

// FormatProblem renders the full CLI diagnostic line in the requested language
// for pre-fix contexts (`check`, `fix --diff`), using the original source line,
// "(fixable)" / "(автоисправление)" status tags, and present-tense problem
// wording.
func (d Diagnostic) FormatProblem(lang string) string {
	statusKey := i18n.UICLIStatusWarn
	switch {
	case d.Fixed && d.Severity == SeverityWarning:
		statusKey = i18n.UICLIStatusFixableWarn
	case d.Fixed:
		statusKey = i18n.UICLIStatusFixable
	case d.Severity == SeverityInfo:
		statusKey = i18n.UISevInfo
	case d.Severity == SeverityError:
		statusKey = i18n.UICLIStatusError
	}
	return i18n.Format(lang, i18n.UICLIDiagLine, d.SourceLine(), d.Rule, i18n.Format(lang, statusKey), d.ProblemMessage(lang))
}

func (d Diagnostic) String() string {
	return d.Format(i18n.LangENU)
}

// SourceLine returns the 1-based line number in the original input file,
// falling back to Line when OriginalLine is unset.
func (d Diagnostic) SourceLine() int {
	if d.OriginalLine > 0 {
		return d.OriginalLine
	}
	return d.Line
}

// Result holds the transformed file bytes and all diagnostics produced.
type Result struct {
	Output      []byte
	Changed     bool
	Diagnostics []Diagnostic
}

// HasWarnings reports whether any unfixed warning/error diagnostics exist.
func (r *Result) HasWarnings() bool {
	for _, d := range r.Diagnostics {
		if !d.Fixed && (d.Severity == SeverityWarning || d.Severity == SeverityError) {
			return true
		}
	}
	return false
}

// ProcessOptions carries optional per-file context for the rule pipeline.
type ProcessOptions struct {
	// FilePath is the object path used by per-file rule exclusions
	// (config.Config.ForFile), e.g. "TEST/c50100 - Test Obj.txt". Empty means
	// "no path known": path-based exclusions are skipped.
	FilePath string
	// Scope is a pre-built diff scope. nil = full-file scope for Process* and
	// a scope built from (base, input) for ProcessDiff*.
	Scope *diffscope.FileScope
	// RequireBaseline makes ProcessDiffWithOptions skip edits and diagnostics
	// when the base cannot be compared. CLI callers treat these files as new.
	RequireBaseline bool
	// SeparateProcedures lets editor formatting restore missing blank lines
	// between adjacent CODE procedures under CAL034.
	SeparateProcedures bool
	// Renumber carries an optional CAL040 object-ID renumber decision from
	// internal/uniqueness.Plan.
	Renumber *uniqueness.Action
	// Mode selects the pipeline behavior. The zero value is ModeFix, keeping
	// existing CLI behavior unchanged.
	Mode ProcessMode
	// AnalyzeCache enables incremental per-unit analysis in ModeAnalyze. A nil
	// cache keeps the cold full-file analysis path.
	AnalyzeCache *AnalyzeCache
	// SchemaVersion identifies the workspace/schema state the analysis depends
	// on. A change invalidates cached per-unit results.
	SchemaVersion uint64
}

// Process runs all enabled rules on a NAV 2017 .txt object file (full-file mode).
func Process(input []byte, cfg *config.Config, ws *objectfile.WorkspaceIndex) (*Result, error) {
	return ProcessWithScope(input, cfg, ws, nil)
}

// ProcessDiff runs enabled rules scoped only to changes between base and input,
// respecting cfg.Diff.MaxOldFunctionLines.
func ProcessDiff(base, input []byte, cfg *config.Config, ws *objectfile.WorkspaceIndex) (*Result, error) {
	return ProcessDiffWithUniqueness(base, input, cfg, ws, nil)
}

// ProcessDiffWithUniqueness runs the pipeline in diff mode; renum carries an
// optional CAL040 object-ID renumber decision from internal/uniqueness.Plan.
func ProcessDiffWithUniqueness(base, input []byte, cfg *config.Config, ws *objectfile.WorkspaceIndex, renum *uniqueness.Action) (*Result, error) {
	return ProcessDiffWithOptions(base, input, cfg, ws, ProcessOptions{Renumber: renum})
}

// ProcessDiffWithOptions runs the pipeline in diff mode with per-file context.
// When opts.FilePath matches a rule's excludePattern, that rule is skipped for
// this file (see config.Config.ForFile).
func ProcessDiffWithOptions(base, input []byte, cfg *config.Config, ws *objectfile.WorkspaceIndex, opts ProcessOptions) (*Result, error) {
	if cfg == nil {
		cfg = config.Default()
	}
	cfg = cfg.ForFile(opts.FilePath)
	fscope := opts.Scope
	// Only a scope built here is private to this call, so its parsed current
	// object can be reused without racing a caller-owned scope.
	var cur *objectfile.ObjectFile
	if fscope == nil {
		var err error
		fscope, err = diffscope.Build(base, input, cfg.Diff.MaxOldFunctionLines)
		if err != nil {
			return nil, err
		}
		cur = fscope.CurrentObject()
	}
	if opts.RequireBaseline && !fscope.Enabled {
		return &Result{Output: input}, nil
	}
	if opts.Mode == ModeAnalyze {
		if opts.AnalyzeCache != nil {
			return processAnalyzeFileCached(input, cfg, ws, fscope, opts.Renumber, opts.AnalyzeCache, opts.SchemaVersion)
		}
		return processAnalyzeFileWith(input, cfg, ws, fscope, opts.Renumber, cur)
	}
	return processFile(input, cfg, ws, fscope, opts, cur)
}

// ProcessWithScope runs enabled rules on input constrained by fscope (nil = full-file mode).
func ProcessWithScope(input []byte, cfg *config.Config, ws *objectfile.WorkspaceIndex, fscope *diffscope.FileScope) (*Result, error) {
	return ProcessWithUniqueness(input, cfg, ws, fscope, nil)
}

// ProcessWithUniqueness runs the full pipeline including CAL040 Pass 0.
func ProcessWithUniqueness(input []byte, cfg *config.Config, ws *objectfile.WorkspaceIndex, fscope *diffscope.FileScope, renum *uniqueness.Action) (*Result, error) {
	return ProcessWithOptions(input, cfg, ws, ProcessOptions{Scope: fscope, Renumber: renum})
}

// ProcessWithOptions runs the full pipeline with per-file context: rules whose
// excludePattern matches opts.FilePath (CAL010 / CAL011 by default exclude
// objects under TEST/) are skipped for this file, all other rules run normally.
func ProcessWithOptions(input []byte, cfg *config.Config, ws *objectfile.WorkspaceIndex, opts ProcessOptions) (*Result, error) {
	if cfg == nil {
		cfg = config.Default()
	}
	cfg = cfg.ForFile(opts.FilePath)
	fscope := opts.Scope
	if fscope == nil {
		fscope = diffscope.FullFileScope()
	}
	if opts.Mode == ModeAnalyze {
		if opts.AnalyzeCache != nil {
			return processAnalyzeFileCached(input, cfg, ws, fscope, opts.Renumber, opts.AnalyzeCache, opts.SchemaVersion)
		}
		return processAnalyzeFile(input, cfg, ws, fscope, opts.Renumber)
	}
	return processFile(input, cfg, ws, fscope, opts, nil)
}

// reusableCurrentObject returns cur when it is exactly objectfile.Parse(head),
// the parse that diffscope.Build retained for the same input, and nil otherwise.
// head is the SplitRawLayoutTail head of the input, BOM included.
func reusableCurrentObject(cur *objectfile.ObjectFile, head []byte) *objectfile.ObjectFile {
	if cur == nil || cur.HasRDLData {
		return nil
	}
	body := head
	hadBOM := bytes.HasPrefix(head, []byte{0xEF, 0xBB, 0xBF})
	if hadBOM {
		body = head[3:]
	}
	if cur.HadBOM != hadBOM || cur.Raw != string(body) {
		return nil
	}
	return cur
}

// processFile is the shared rule pipeline: cfg is used as-is, so every
// entry point must apply config.Config.ForFile before calling it.
// appliedLayer records one edit pass that transformed oldRaw into newRaw.
// Edits are sorted, non-overlapping and expressed in oldRaw coordinates.
type appliedLayer struct {
	edits  []objectfile.SpanEdit
	oldLen int
	newLen int
	valid  bool
	// editNewStarts[i]/editNewEnds[i] cache the edit's interval in output
	// (new) coordinates so mapRangeInLayer can binary-search instead of
	// scanning all edits. They are populated together by buildAppliedLayer;
	// callers constructing appliedLayer literals directly (e.g.
	// parens_rules.go) leave them nil and get the linear fallback.
	editNewStarts []int
	editNewEnds   []int
}

// withBodySpanEdits extracts the non-overlapping SpanEdits that applyWithEdits
// actually applies (same overlap filtering and ordering).
func withBodySpanEdits(edits []withBodyEdit) []objectfile.SpanEdit {
	sorted := make([]withBodyEdit, len(edits))
	copy(sorted, edits)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Start < sorted[j].Start })
	spans := make([]objectfile.SpanEdit, 0, len(sorted))
	for _, ed := range sorted {
		if len(spans) > 0 && ed.Start < spans[len(spans)-1].End {
			continue
		}
		spans = append(spans, ed.SpanEdit)
	}
	return spans
}

// buildAppliedLayer captures the SpanEdits that effectively changed oldRaw into
// newRaw. It mirrors ObjectFile.ApplyEdits' selection of non-overlapping edits
// and ignores no-op replacements.
func buildAppliedLayer(oldRaw string, edits []objectfile.SpanEdit, newRaw string) (appliedLayer, bool) {
	if len(edits) == 0 || oldRaw == newRaw {
		return appliedLayer{}, false
	}
	sorted := make([]objectfile.SpanEdit, len(edits))
	copy(sorted, edits)
	sort.SliceStable(sorted, func(i, j int) bool {
		if sorted[i].Start != sorted[j].Start {
			return sorted[i].Start < sorted[j].Start
		}
		return sorted[i].End < sorted[j].End
	})
	var applied []objectfile.SpanEdit
	cursor := 0
	for _, ed := range sorted {
		if ed.Start < cursor || ed.Start < 0 || ed.End < ed.Start || ed.End > len(oldRaw) {
			continue
		}
		if ed.Start == ed.End && ed.NewText == "" {
			continue
		}
		if ed.End > ed.Start && oldRaw[ed.Start:ed.End] == ed.NewText {
			cursor = ed.End
			continue
		}
		// Trim unchanged outer common prefix/suffix (rune-aligned) so later
		// diagnostics on identical bytes outside the actual change are not
		// erroneously invalidated. The resulting bytes and length delta are
		// identical to the original edit.
		start, end, newText := ed.Start, ed.End, ed.NewText
		oldSlice := oldRaw[start:end]
		prefix := 0
		for prefix < len(oldSlice) && prefix < len(newText) {
			ro, so := utf8.DecodeRuneInString(oldSlice[prefix:])
			rn, sn := utf8.DecodeRuneInString(newText[prefix:])
			if ro != rn || so != sn {
				break
			}
			prefix += so
		}
		oldSlice = oldSlice[prefix:]
		newText = newText[prefix:]
		start += prefix
		for len(oldSlice) > 0 && len(newText) > 0 {
			ro, so := utf8.DecodeLastRuneInString(oldSlice)
			rn, sn := utf8.DecodeLastRuneInString(newText)
			if ro != rn || so != sn {
				break
			}
			end -= so
			oldSlice = oldSlice[:len(oldSlice)-so]
			newText = newText[:len(newText)-sn]
		}
		if start == end && newText == "" {
			cursor = ed.End
			continue
		}
		applied = append(applied, objectfile.SpanEdit{Start: start, End: end, NewText: newText})
		cursor = ed.End
	}
	if len(applied) == 0 {
		return appliedLayer{}, false
	}
	editNewStarts := make([]int, len(applied))
	editNewEnds := make([]int, len(applied))
	oldCursor, newCursor := 0, 0
	for i, ed := range applied {
		editNewStart := newCursor + (ed.Start - oldCursor)
		editNewEnd := editNewStart + len(ed.NewText)
		editNewStarts[i] = editNewStart
		editNewEnds[i] = editNewEnd
		oldCursor = ed.End
		newCursor = editNewEnd
	}
	layer := appliedLayer{
		edits:         applied,
		oldLen:        len(oldRaw),
		newLen:        len(newRaw),
		valid:         true,
		editNewStarts: editNewStarts,
		editNewEnds:   editNewEnds,
	}
	// Verify that the recorded edits reproduce newRaw's length; if not, fail
	// closed so stale offsets are never reported.
	expected := len(oldRaw)
	for _, ed := range applied {
		expected += len(ed.NewText) - (ed.End - ed.Start)
	}
	if expected != len(newRaw) {
		layer.valid = false
	}
	return layer, true
}

// mapRangeInLayer maps [start, end) in the layer's output coordinates back to
// its input coordinates. Only ranges lying entirely inside an untouched gap can
// be mapped; ranges inside or crossing an edited span are rejected.
func mapRangeInLayer(layer appliedLayer, start, end int) (int, int, bool) {
	if !layer.valid || start < 0 || end < start || end > layer.newLen {
		return -1, -1, false
	}
	if len(layer.editNewStarts) == len(layer.edits) && len(layer.editNewEnds) == len(layer.edits) {
		return mapRangeInLayerIndexed(layer, start, end)
	}
	return mapRangeInLayerLinear(layer, start, end)
}

// mapRangeInLayerIndexed is the O(log E) path using the precomputed new-span
// index. It reproduces mapRangeInLayerLinear's exact boundary semantics: a
// range lying in an untouched gap (including a zero-length range at a gap's
// right edge) maps through that gap, while a range intersecting any edit span
// is rejected.
func mapRangeInLayerIndexed(layer appliedLayer, start, end int) (int, int, bool) {
	starts := layer.editNewStarts
	ends := layer.editNewEnds
	n := len(layer.edits)
	// First edit whose new span starts at or after the end of the range.
	m := sort.Search(n, func(i int) bool { return starts[i] >= end })
	if m < n {
		if m > 0 && ends[m-1] > start {
			return -1, -1, false
		}
		oldCursor, newCursor := 0, 0
		if m > 0 {
			oldCursor = layer.edits[m-1].End
			newCursor = ends[m-1]
		}
		return oldCursor + (start - newCursor), oldCursor + (end - newCursor), true
	}
	// Range ends after the start of every edit (or there are no edits):
	// only the trailing gap can contain it.
	if n == 0 {
		return start, end, true
	}
	if start < ends[n-1] {
		return -1, -1, false
	}
	oldCursor := layer.edits[n-1].End
	newCursor := ends[n-1]
	return oldCursor + (start - newCursor), oldCursor + (end - newCursor), true
}

// mapRangeInLayerLinear is the original edit-scan fallback used for layers
// built without the precomputed index.
func mapRangeInLayerLinear(layer appliedLayer, start, end int) (int, int, bool) {
	oldCursor, newCursor := 0, 0
	for _, ed := range layer.edits {
		gapOldLen := ed.Start - oldCursor
		gapNewStart := newCursor
		gapNewEnd := gapNewStart + gapOldLen
		if start >= gapNewStart && end <= gapNewEnd {
			return oldCursor + (start - gapNewStart), oldCursor + (end - gapNewStart), true
		}
		editNewStart := gapNewEnd
		editNewEnd := editNewStart + len(ed.NewText)
		if start < editNewEnd && end > editNewStart {
			return -1, -1, false
		}
		oldCursor = ed.End
		newCursor = editNewEnd
	}
	if start >= newCursor && end <= layer.newLen {
		return oldCursor + (start - newCursor), oldCursor + (end - newCursor), true
	}
	return -1, -1, false
}

// mapRangeThroughLayers translates a byte range from the latest buffer back to
// the original input, returning false if any layer invalidates it.
func mapRangeThroughLayers(layers []appliedLayer, start, end int) (int, int, bool) {
	if start < 0 || end < start {
		return -1, -1, false
	}
	s, e := start, end
	for i := len(layers) - 1; i >= 0; i-- {
		var ok bool
		s, e, ok = mapRangeInLayer(layers[i], s, e)
		if !ok {
			return -1, -1, false
		}
	}
	return s, e, true
}

// cur, when non-nil, is an existing parse of input's head and is reused in
// place of a fresh objectfile.Parse when reusableCurrentObject accepts it.
func processFile(input []byte, cfg *config.Config, ws *objectfile.WorkspaceIndex, fscope *diffscope.FileScope, opts ProcessOptions, cur *objectfile.ObjectFile) (*Result, error) {
	if fscope == nil {
		fscope = diffscope.FullFileScope()
	}

	bomLen := 0
	if bytes.HasPrefix(input, []byte{0xEF, 0xBB, 0xBF}) {
		bomLen = 3
	}
	head, rdlTail := objectfile.SplitRawLayoutTail(input)
	current := head
	lineMap := identityLineMap(head)
	var allDiags []Diagnostic
	var layers []appliedLayer

	// Helper to run a pass that receives parsed ObjectFile and returns edits + diagnostics.
	// Reuses the parsed ObjectFile across consecutive no-op passes.
	cachedObj := reusableCurrentObject(cur, head)
	getObj := func() (*objectfile.ObjectFile, error) {
		if cachedObj != nil {
			return cachedObj, nil
		}
		obj, err := objectfile.Parse(current)
		if err != nil {
			return nil, err
		}
		cachedObj = obj
		return obj, nil
	}
	mapDiags := func(diags []Diagnostic) []Diagnostic {
		for i := range diags {
			if diags[i].OriginalLine == 0 && diags[i].Line > 0 {
				diags[i].OriginalLine = lookupOrigLine(lineMap, diags[i].Line)
			}
			d := &diags[i]
			if d.Start < 0 || d.End < 0 {
				if d.Start >= 0 || d.End >= 0 {
					d.Start, d.End = -1, -1
				}
				continue
			}
			s, e, ok := mapRangeThroughLayers(layers, d.Start, d.End)
			if !ok || s < 0 || e < s || e+bomLen > len(input) {
				d.Start, d.End = -1, -1
				continue
			}
			d.Start, d.End = s+bomLen, e+bomLen
		}
		return diags
	}
	runPass := func(fn func(obj *objectfile.ObjectFile) ([]objectfile.SpanEdit, []Diagnostic)) error {
		obj, err := getObj()
		if err != nil {
			return err
		}
		edits, diags := fn(obj)
		allDiags = append(allDiags, mapDiags(diags)...)
		if len(edits) > 0 {
			oldRaw := obj.Raw
			next := obj.ApplyEdits(edits)
			if layer, ok := buildAppliedLayer(oldRaw, edits, string(next)); ok {
				layers = append(layers, layer)
			}
			current = next
			lineMap = remapLines(oldRaw, string(current), edits, lineMap)
			cachedObj = nil
		}
		return nil
	}

	// Pass 0: CAL040 (numeric-id-uniqueness) - renumber duplicate numeric IDs
	// introduced by git merges before any other rule touches the file:
	// object-level renumbering from the cross-file uniqueness plan (renum, may
	// be nil) plus intra-object element/TextConst duplicate cleanup.
	if cfg.IsRuleEnabled(config.RuleNumericIDUniqueness) {
		if err := runPass(func(obj *objectfile.ObjectFile) ([]objectfile.SpanEdit, []Diagnostic) {
			return runCAL040Rule(obj, cfg, fscope, opts.Renumber)
		}); err != nil {
			return nil, err
		}
	}

	// Pass 0b: CAL041 (duplicate-name-uniqueness, merge-conflict cleanup) -
	// detect duplicate variable/parameter/procedure declarations within their
	// scope. Pure duplicates introduced by a git merge are removed, conflicts
	// are reported (or renamed with rules.CAL041.renameSuffix). Diff mode only:
	// untouched baseline declarations are immutable without a base version.
	if cfg.IsRuleEnabled(config.RuleDuplicateName) {
		if err := runPass(func(obj *objectfile.ObjectFile) ([]objectfile.SpanEdit, []Diagnostic) {
			return runDuplicateNameRule(obj, cfg, fscope)
		}); err != nil {
			return nil, err
		}
	}

	// Pass 1: CAL005 (no-with) - eliminate WITH ... DO before variable usage & naming analysis.
	if cfg.IsRuleEnabled(config.RuleNoWith) {
		obj, err := getObj()
		if err != nil {
			return nil, err
		}
		edits, diags := runNoWithRule(obj, cfg, ws, fscope)
		allDiags = append(allDiags, mapDiags(diags)...)
		if len(edits) > 0 {
			// CAL005 knows exactly which lines it kept, even when every
			// statement gained a receiver and no text anchors survived.
			oldRaw := obj.Raw
			spans := withBodySpanEdits(edits)
			next, newLineMap := applyWithEdits(obj, edits, lineMap)
			if layer, ok := buildAppliedLayer(oldRaw, spans, string(next)); ok {
				layers = append(layers, layer)
			}
			current, lineMap = next, newLineMap
			cachedObj = nil
		}
	}

	// Pass 2: CAL001 (unused-local-var) - clean unused locals first so unused local TextConst is dropped, not promoted.
	if cfg.IsRuleEnabled(config.RuleUnusedLocalVar) {
		if err := runPass(func(obj *objectfile.ObjectFile) ([]objectfile.SpanEdit, []Diagnostic) {
			return runUnusedLocalVarRule(obj, cfg, fscope)
		}); err != nil {
			return nil, err
		}
	}

	// Pass 3: CAL004 (local-textconst) - promote remaining (used) local TextConst declarations to global VAR.
	if cfg.IsRuleEnabled(config.RuleLocalTextConst) {
		if err := runPass(func(obj *objectfile.ObjectFile) ([]objectfile.SpanEdit, []Diagnostic) {
			return runLocalTextConstRule(obj, cfg, fscope)
		}); err != nil {
			return nil, err
		}
	}

	// Pass 4: CAL006 (hardcoded-textconst, task 6.4) - lift UI strings to global
	// TextConst after CAL004 promotion (no name/@ID collisions) and before the
	// formatting/wrapping rules.
	if cfg.IsRuleEnabled(config.RuleHardcodedTextConst) {
		if err := runPass(func(obj *objectfile.ObjectFile) ([]objectfile.SpanEdit, []Diagnostic) {
			return runHardcodedTextConstRule(obj, cfg, fscope)
		}); err != nil {
			return nil, err
		}
	}

	// CAL014 needs the complete set of globals after CAL004 and CAL006.
	if cfg.IsRuleEnabled(config.RuleTextConstSuffix) {
		if err := runPass(func(obj *objectfile.ObjectFile) ([]objectfile.SpanEdit, []Diagnostic) {
			return runTextConstSuffixRuleMode(obj, cfg, ws, fscope, lineMap, false)
		}); err != nil {
			return nil, err
		}
	}

	// Pass 4b: CAL002 (unused-global-var) & CAL003 (unused-param).
	if cfg.IsRuleEnabled(config.RuleUnusedGlobalVar) {
		if err := runPass(func(obj *objectfile.ObjectFile) ([]objectfile.SpanEdit, []Diagnostic) {
			return runUnusedGlobalVarRule(obj, cfg)
		}); err != nil {
			return nil, err
		}
	}
	if cfg.IsRuleEnabled(config.RuleUnusedParam) {
		if err := runPass(func(obj *objectfile.ObjectFile) ([]objectfile.SpanEdit, []Diagnostic) {
			return runUnusedParamRule(obj, cfg, fscope)
		}); err != nil {
			return nil, err
		}
	}

	// Pass 5: CAL010 (local-var-suffix) & CAL011 (param-suffix).
	if cfg.IsRuleEnabled(config.RuleLocalVarSuffix) || cfg.IsRuleEnabled(config.RuleParamSuffix) {
		if err := runPass(func(obj *objectfile.ObjectFile) ([]objectfile.SpanEdit, []Diagnostic) {
			return runSuffixRules(obj, cfg, fscope)
		}); err != nil {
			return nil, err
		}
	}

	if cfg.IsRuleEnabled(config.RuleTempPrefix) {
		if err := runPass(func(obj *objectfile.ObjectFile) ([]objectfile.SpanEdit, []Diagnostic) {
			return runTempPrefixRuleMode(obj, cfg, ws, fscope, false)
		}); err != nil {
			return nil, err
		}
	}

	// Pass 5c: CAL015 (local-var-order) — after CAL001/CAL004/CAL010/CAL013.
	if cfg.IsRuleEnabled(config.RuleLocalVarOrder) {
		autoFix := cfg.AutoFixEnabled(config.RuleLocalVarOrder)
		if err := runPass(func(obj *objectfile.ObjectFile) ([]objectfile.SpanEdit, []Diagnostic) {
			return runLocalVarOrderRule(obj, cfg, fscope, autoFix)
		}); err != nil {
			return nil, err
		}
	}

	// Pass 6: CAL012 (identifier-casing).
	if cfg.IsRuleEnabled(config.RuleIdentifierCasing) {
		if err := runPass(func(obj *objectfile.ObjectFile) ([]objectfile.SpanEdit, []Diagnostic) {
			return runIdentifierCasingRule(obj, cfg, fscope)
		}); err != nil {
			return nil, err
		}
	}

	// Pass 7: CAL020 (call-parens) & CAL021 (redundant-parens).
	if cfg.IsRuleEnabled(config.RuleCallParens) {
		if err := runPass(func(obj *objectfile.ObjectFile) ([]objectfile.SpanEdit, []Diagnostic) {
			return runCallParensRule(obj, cfg, fscope)
		}); err != nil {
			return nil, err
		}
	}
	if cfg.IsRuleEnabled(config.RuleRedundantParens) {
		if err := runPass(func(obj *objectfile.ObjectFile) ([]objectfile.SpanEdit, []Diagnostic) {
			return runRedundantParensRule(obj, cfg, fscope)
		}); err != nil {
			return nil, err
		}
	}

	// Reuse tokenized bodies across no-op passes. A successful edit
	// invalidates cachedObj and the corresponding offsets and bindings.
	var analyzed *objectfile.ObjectFile
	var bodies recordBodyCache
	bodyPass := func(fn func(*recordBodyAnalysis) ([]objectfile.SpanEdit, []Diagnostic)) error {
		return runPass(func(obj *objectfile.ObjectFile) ([]objectfile.SpanEdit, []Diagnostic) {
			if analyzed != obj {
				analyzed, bodies = obj, analyzeRecordBodies(obj, ws, fscope)
			}
			return bodies.apply(fn)
		})
	}
	for _, rule := range []struct {
		code string
		run  func(*recordBodyAnalysis, bool) ([]objectfile.SpanEdit, []Diagnostic)
	}{
		{config.RuleRunTrigger, fixRunTrigger},
		{config.RuleStrSubstNo, fixStrSubstNo},
		{config.RuleFieldCaption, fixMessageCaptions},
		{config.RuleObjectID, fixObjectIDs},
	} {
		if !cfg.IsRuleEnabled(rule.code) {
			continue
		}
		fix := cfg.AutoFixEnabled(rule.code)
		if err := bodyPass(func(b *recordBodyAnalysis) ([]objectfile.SpanEdit, []Diagnostic) {
			return rule.run(b, fix)
		}); err != nil {
			return nil, err
		}
	}

	if cfg.AutoFixEnabled(config.RuleCalcDateFormula) {
		if err := bodyPass(func(b *recordBodyAnalysis) ([]objectfile.SpanEdit, []Diagnostic) {
			return calcDateBody(b, cfg.Rules[config.RuleCalcDateFormula].VerifiedFormulas, false)
		}); err != nil {
			return nil, err
		}
	}

	// Pass 10 still reports comparisons that were not safe to replace.
	if cfg.AutoFixEnabled(config.RuleRecordAccess) {
		if err := bodyPass(fixCountComparisons); err != nil {
			return nil, err
		}
	}

	// Pass 8: CAL035 (commented-code, task 6.3), CAL033 (keyword-casing),
	//         CAL034 (blank-lines-and-semicolons, incl. empty-CASE cleanup),
	//         CAL032 (spacing), CAL031 (begin-placement), CAL030 (indentation).
	if cfg.IsRuleEnabled(config.RuleCommentedCode) ||
		cfg.IsRuleEnabled(config.RuleKeywordCasing) ||
		cfg.IsRuleEnabled(config.RuleBlankLinesAndSemicols) ||
		cfg.IsRuleEnabled(config.RuleSpacing) ||
		cfg.IsRuleEnabled(config.RuleBeginPlacement) ||
		cfg.IsRuleEnabled(config.RuleIndentation) {
		if err := runPass(func(obj *objectfile.ObjectFile) ([]objectfile.SpanEdit, []Diagnostic) {
			edits, diags := runFormatRules(obj, cfg, ws, fscope)
			if opts.SeparateProcedures && cfg.IsRuleEnabled(config.RuleBlankLinesAndSemicols) {
				edits = appendProcedureSeparators(edits, obj, fscope)
			}
			return edits, diags
		}); err != nil {
			return nil, err
		}
	}

	// Pass 9: task 6.2 + bugs #3 task 7 - remove empty triggers (FIELDS/PROPERTIES/ELEMENTS)
	// that were empty initially or became empty after CAL001 / CAL035 / CAL034 empty-CASE
	// cleanup (OnLookup and Codeunit OnRun are kept), warn on comment-only triggers, and
	// remove unreferenced empty LOCAL procedures (cascading) while warning on kept empty
	// procedures.
	if cfg.IsRuleEnabled(config.RuleUnusedLocalVar) {
		removedLocalProcs := false
		if err := runPass(func(obj *objectfile.ObjectFile) ([]objectfile.SpanEdit, []Diagnostic) {
			edits, diags, removed := runEmptyTriggersAndProcsRule(obj, cfg, fscope)
			removedLocalProcs = removed
			return edits, diags
		}); err != nil {
			return nil, err
		}
		// Strict idempotency: a deleted LOCAL PROCEDURE may orphan a global
		// variable used only by it - re-run CAL002 so the first Process call
		// already produces the final text.
		if removedLocalProcs && cfg.IsRuleEnabled(config.RuleUnusedGlobalVar) {
			if err := runPass(func(obj *objectfile.ObjectFile) ([]objectfile.SpanEdit, []Diagnostic) {
				return runUnusedGlobalVarRule(obj, cfg)
			}); err != nil {
				return nil, err
			}
		}
	}

	// Pass 9b: CAL055 (event-signature) - auto-fix non-LOCAL [EventSubscriber]
	// procedures (AL AA0207) and report non-VAR handled flags on event
	// publishers (AL LC0073, warning-only). Runs after line-shifting passes so
	// diagnostic line numbers match the final output, and before Pass 10 so
	// final read-only checks (overlong lines, CAL057) see the updated header.
	if cfg.IsRuleEnabled(config.RuleEventSignature) {
		if err := runPass(func(obj *objectfile.ObjectFile) ([]objectfile.SpanEdit, []Diagnostic) {
			return runEventSignatureRule(obj, cfg, fscope, lineMap)
		}); err != nil {
			return nil, err
		}
	}

	// Pass 10: final read-only checks on the fully transformed file so warnings
	// report exact 1-based line numbers of the output. A single finalObj parse
	// is shared by all enabled Pass 10 checks.
	overlongCheck := cfg.IsRuleEnabled(config.RuleIndentation) && cfg.MaxLineLengthValue() > 0
	placeholderCheck := cfg.IsRuleEnabled(config.RuleStringPlaceholders)
	calcDateCheck := cfg.IsRuleEnabled(config.RuleCalcDateFormula)
	recordAccessCheck := cfg.IsRuleEnabled(config.RuleRecordAccess)
	setRangeCheck := cfg.IsRuleEnabled(config.RuleSetRangeFilter)
	optionCaptionCheck := cfg.IsRuleEnabled(config.RuleOptionCaptionCount)
	commitCommentCheck := cfg.IsRuleEnabled(config.RuleCommitComment)
	unusedLocalProcCheck := cfg.IsRuleEnabled(config.RuleUnusedLocalProc)
	unreachableCheck := cfg.IsRuleEnabled(config.RuleUnreachableCode)
	stringTruncationCheck := cfg.IsRuleEnabled(config.RuleStringTruncation)
	calcFieldsCheck := cfg.IsRuleEnabled(config.RuleCalcFieldsTarget)
	transferFieldsCheck := cfg.IsRuleEnabled(config.RuleTransferFields)
	flowFilterCheck := cfg.IsRuleEnabled(config.RuleFlowFilterAssign)
	recordGetArgsCheck := cfg.IsRuleEnabled(config.RuleRecordGetArgs)
	filterMaskCheck := cfg.IsRuleEnabled(config.RuleFilterMask)
	relationCheck := cfg.IsRuleEnabled(config.RuleRelationLength)
	flowFieldCheck := cfg.IsRuleEnabled(config.RuleFlowFieldAssign)
	tempTriggerCheck := cfg.IsRuleEnabled(config.RuleTempTrigger)
	emptyActionCheck := cfg.IsRuleEnabled(config.RuleEmptyAction)
	isHandledResetCheck := cfg.IsRuleEnabled(config.RuleIsHandledReset)
	eventContractCheck := cfg.IsRuleEnabled(config.RuleEventContract)
	unresolvedIdentCheck := cfg.IsRuleEnabled(config.RuleUnresolvedIdent)
	callSignatureCheck := cfg.IsRuleEnabled(config.RuleCallSignature)
	typeMismatchCheck := cfg.IsRuleEnabled(config.RuleTypeMismatch)
	declIntegrityCheck := cfg.IsRuleEnabled(config.RuleDeclIntegrity)
	metadataRefsCheck := cfg.IsRuleEnabled(config.RuleMetadataRefs)
	syntaxErrorsCheck := cfg.IsRuleEnabled(config.RuleSyntaxErrors)
	semanticChecks := unresolvedIdentCheck || callSignatureCheck || typeMismatchCheck
	precompileChecks := eventContractCheck || semanticChecks || declIntegrityCheck || metadataRefsCheck || syntaxErrorsCheck
	recordChecks := calcDateCheck || filterMaskCheck || flowFieldCheck || tempTriggerCheck || recordAccessCheck || stringTruncationCheck || calcFieldsCheck || transferFieldsCheck || flowFilterCheck || recordGetArgsCheck
	if precompileChecks || emptyActionCheck || relationCheck || isHandledResetCheck || overlongCheck || placeholderCheck || recordChecks || setRangeCheck || optionCaptionCheck || commitCommentCheck || unusedLocalProcCheck || unreachableCheck {
		finalObj, err := getObj()
		if err != nil {
			return nil, err
		}
		pass10Start := len(allDiags)
		var recordBodies recordBodyCache
		if recordChecks {
			if analyzed == finalObj {
				recordBodies = bodies
			} else {
				recordBodies = analyzeRecordBodies(finalObj, ws, fscope)
			}
		}
		var semModel *semantic.Model
		ensureSemantic := func() *semantic.Model {
			if semModel == nil {
				semModel = semantic.Bind(finalObj, ws)
			}
			return semModel
		}
		if overlongCheck {
			allDiags = append(allDiags, runOverlongLineCheck(finalObj, cfg, fscope)...)
		}
		if placeholderCheck {
			allDiags = append(allDiags, runStringPlaceholderCheck(finalObj, cfg, fscope)...)
		}
		if calcDateCheck {
			allDiags = append(allDiags, recordBodies.check(func(b *recordBodyAnalysis) []Diagnostic {
				_, ds := calcDateBody(b, nil, false)
				return ds
			})...)
		}
		if recordAccessCheck {
			allDiags = append(allDiags, recordBodies.check(checkRecordAccessUnit)...)
		}
		if setRangeCheck {
			allDiags = append(allDiags, runSetRangeFilterCheck(finalObj, cfg, fscope)...)
		}
		if optionCaptionCheck {
			allDiags = append(allDiags, runOptionCaptionCountCheck(finalObj, fscope)...)
		}
		if commitCommentCheck {
			allDiags = append(allDiags, runCommitCommentCheck(finalObj, cfg, fscope)...)
		}
		if unusedLocalProcCheck {
			allDiags = append(allDiags, runUnusedLocalProcRule(finalObj, cfg, fscope)...)
		}
		if unreachableCheck {
			allDiags = append(allDiags, runUnreachableCodeCheck(finalObj, cfg, fscope)...)
		}
		if stringTruncationCheck {
			allDiags = append(allDiags, recordBodies.check(cal059CheckBody)...)
		}
		if calcFieldsCheck {
			allDiags = append(allDiags, recordBodies.check(cal060CheckBody)...)
		}
		if transferFieldsCheck {
			allDiags = append(allDiags, recordBodies.check(checkTransferFieldsInBody)...)
		}
		if flowFilterCheck {
			allDiags = append(allDiags, recordBodies.check(checkFlowFilterAssignBody)...)
		}
		if recordGetArgsCheck {
			allDiags = append(allDiags, recordBodies.check(checkRecordGetArgsInBody)...)
		}
		if filterMaskCheck {
			allDiags = append(allDiags, recordBodies.check(checkFilterMask)...)
		}
		if relationCheck {
			allDiags = append(allDiags, runRelationLengthCheck(finalObj, cfg, ws, fscope)...)
		}
		if flowFieldCheck {
			allDiags = append(allDiags, recordBodies.check(func(u *recordBodyAnalysis) []Diagnostic {
				return checkFlowFieldAssignBody(u, cfg)
			})...)
		}
		if tempTriggerCheck {
			allDiags = append(allDiags, recordBodies.check(checkTempTrigger)...)
		}
		if isHandledResetCheck {
			allDiags = append(allDiags, runIsHandledResetCheck(finalObj, cfg, fscope)...)
		}
		if emptyActionCheck {
			allDiags = append(allDiags, checkPageActions(finalObj, fscope, lineMap)...)
		}
		if eventContractCheck {
			allDiags = append(allDiags, runEventContractCheck(finalObj, ws, fscope)...)
		}
		if unresolvedIdentCheck {
			allDiags = append(allDiags, runUnresolvedIdentCheck(ensureSemantic(), finalObj, ws, fscope)...)
		}
		if callSignatureCheck {
			allDiags = append(allDiags, runCallSignatureCheck(ensureSemantic(), finalObj, ws, fscope)...)
		}
		if typeMismatchCheck {
			allDiags = append(allDiags, runTypeMismatchCheck(ensureSemantic(), finalObj, ws, fscope)...)
		}
		if declIntegrityCheck {
			allDiags = append(allDiags, runDeclIntegrityCheck(finalObj, cfg, fscope)...)
		}
		if metadataRefsCheck {
			allDiags = append(allDiags, runMetadataRefsCheck(finalObj, ws, fscope)...)
		}
		if syntaxErrorsCheck {
			syntaxInput := current
			if len(rdlTail) > 0 {
				combined := make([]byte, len(current)+len(rdlTail))
				copy(combined, current)
				copy(combined[len(current):], rdlTail)
				syntaxInput = combined
			}
			allDiags = append(allDiags, runSyntaxCheck(nil, syntaxInput, fscope)...)
		}
		mapDiags(allDiags[pass10Start:])
	}

	// Reattach excluded RDLDATA / WORDLAYOUT tail untouched.
	out := current
	if len(rdlTail) > 0 {
		if bytes.Equal(current, head) {
			out = input
		} else {
			combined := make([]byte, len(current)+len(rdlTail))
			copy(combined, current)
			copy(combined[len(current):], rdlTail)
			out = combined
		}
	}

	// Ensure UTF-8 without BOM and optional line ending preference.
	if bytes.HasPrefix(out, []byte{0xEF, 0xBB, 0xBF}) {
		out = out[3:]
	}
	switch strings.ToLower(cfg.LineEnding) {
	case "crlf":
		out = []byte(strings.ReplaceAll(strings.ReplaceAll(string(out), "\r\n", "\n"), "\n", "\r\n"))
	case "lf":
		out = []byte(strings.ReplaceAll(string(out), "\r\n", "\n"))
	}

	return &Result{
		Output:      out,
		Changed:     !bytes.Equal(input, out),
		Diagnostics: allDiags,
	}, nil
}

// attachDiagnosticFix marks d as an analysis finding (Fixed=false, because no
// bytes were changed) and attaches one atomic Fix proposal.
func attachDiagnosticFix(d Diagnostic, title string, edits ...TextEdit) Diagnostic {
	d.Fixed = false
	if len(edits) == 0 {
		return d
	}
	d.Fixes = append(d.Fixes, Fix{Title: title, Edits: edits})
	return d
}

// attachManualDiagnosticFix is attachDiagnosticFix for a proposal that is only
// offered as an explicit Quick Fix and never applied by source.fixAll.
func attachManualDiagnosticFix(d Diagnostic, title string, edits ...TextEdit) Diagnostic {
	d.Fixed = false
	if len(edits) == 0 {
		return d
	}
	d.Fixes = append(d.Fixes, Fix{Title: title, Edits: edits, ManualOnly: true})
	return d
}

// spanEditsAsTextEdits converts internal SpanEdits into exported TextEdits.
func spanEditsAsTextEdits(edits ...objectfile.SpanEdit) []TextEdit {
	if len(edits) == 0 {
		return nil
	}
	out := make([]TextEdit, 0, len(edits))
	for _, ed := range edits {
		out = append(out, TextEdit{Start: ed.Start, End: ed.End, NewText: ed.NewText})
	}
	return out
}

// configWithoutRule returns a shallow config copy whose Rules map has code
// disabled. The receiver and its map are never mutated.
func configWithoutRule(cfg *config.Config, code string) *config.Config {
	if cfg == nil {
		return nil
	}
	rules := make(map[string]config.RuleConfig, len(cfg.Rules))
	for k, v := range cfg.Rules {
		rules[k] = v
	}
	rc := rules[code]
	off := false
	rc.Enabled = &off
	rules[code] = rc
	cp := *cfg
	cp.Rules = rules
	return &cp
}

// processAnalyzeFile implements ModeAnalyze: a read-only pass over one parsed
// ObjectFile. No rule edit is applied, the buffer is never rebuilt and no line
// remapping layers are created. Result.Output is the original input and
// Result.Changed is false; supported rules attach structured Fixes expressed in
// original-input byte coordinates (including UTF-8 BOM when present).
func processAnalyzeFile(input []byte, cfg *config.Config, ws *objectfile.WorkspaceIndex, fscope *diffscope.FileScope, renum *uniqueness.Action) (*Result, error) {
	return processAnalyzeFileWith(input, cfg, ws, fscope, renum, nil)
}

// processAnalyzeFileWith is processAnalyzeFile that reuses cur in place of a
// fresh parse when reusableCurrentObject accepts it.
func processAnalyzeFileWith(input []byte, cfg *config.Config, ws *objectfile.WorkspaceIndex, fscope *diffscope.FileScope, renum *uniqueness.Action, cur *objectfile.ObjectFile) (*Result, error) {
	if cfg == nil {
		cfg = config.Default()
	}
	if fscope == nil {
		fscope = diffscope.FullFileScope()
	}
	bomLen := 0
	if bytes.HasPrefix(input, []byte{0xEF, 0xBB, 0xBF}) {
		bomLen = 3
	}
	head, _ := objectfile.SplitRawLayoutTail(input)
	obj := reusableCurrentObject(cur, head)
	if obj == nil {
		parsed, err := objectfile.Parse(head)
		if err != nil {
			return nil, err
		}
		obj = parsed
	}
	return processAnalyzeParsed(input, obj, bomLen, cfg, ws, fscope, renum)
}

// processAnalyzeParsed runs the ModeAnalyze pipeline on an already parsed
// ObjectFile. The incremental analyze cache reuses this entry point with a
// masked ObjectFile so unchanged units are not analyzed.
func processAnalyzeParsed(input []byte, obj *objectfile.ObjectFile, bomLen int, cfg *config.Config, ws *objectfile.WorkspaceIndex, fscope *diffscope.FileScope, renum *uniqueness.Action) (*Result, error) {
	var allDiags []Diagnostic
	appendDiags := func(ds []Diagnostic) {
		for i := range ds {
			d := ds[i]
			d.Fixed = false
			if d.OriginalLine == 0 && d.Line > 0 {
				d.OriginalLine = d.Line
			}
			if meta, ok := config.LookupRuleMeta(d.Rule); !ok || !meta.Fixable {
				d.Fixes = nil
			}
			if meta, ok := config.LookupRuleMeta(d.Rule); !ok || meta.Category == config.CategoryFormat {
				d.Fixes = nil
			}
			if d.Start >= 0 && d.End >= d.Start {
				d.Start += bomLen
				d.End += bomLen
			} else {
				d.Start, d.End = -1, -1
			}
			for fi := range d.Fixes {
				fx := &d.Fixes[fi]
				for ei := range fx.Edits {
					ed := &fx.Edits[ei]
					if ed.Start >= 0 && ed.End >= ed.Start {
						ed.Start += bomLen
						ed.End += bomLen
					}
				}
			}
			allDiags = append(allDiags, d)
		}
	}
	collect := func(ds []Diagnostic) { appendDiags(ds) }

	// Pass 0: CAL040 (numeric-id-uniqueness), read-only.
	if cfg.IsRuleEnabled(config.RuleNumericIDUniqueness) {
		_, d := runCAL040Rule(obj, cfg, fscope, renum)
		collect(d)
	}
	// Pass 0b: CAL041 (duplicate-name uniqueness), read-only.
	if cfg.IsRuleEnabled(config.RuleDuplicateName) {
		_, d := runDuplicateNameRule(obj, cfg, fscope)
		collect(d)
	}
	// Pass 1: CAL005 (no-with). In ModeAnalyze the buffer is not rewritten, so
	// its diagnostics are reported against the original text and the remaining
	// rules analyze the same immutable buffer.
	if cfg.IsRuleEnabled(config.RuleNoWith) {
		_, d := runNoWithRule(obj, cfg, ws, fscope)
		collect(d)
	}
	uses := semantic.NewVariableUses(obj)
	// Pass 2: CAL001 (unused local variables).
	if cfg.IsRuleEnabled(config.RuleUnusedLocalVar) {
		collect(runUnusedLocalVarRuleAnalyze(obj, uses, fscope))
	}
	// Pass 3: CAL004 (local TextConst promotion).
	if cfg.IsRuleEnabled(config.RuleLocalTextConst) {
		_, d := runLocalTextConstRule(obj, cfg, fscope)
		collect(d)
	}
	// Pass 4: CAL006 (hardcoded TextConst).
	if cfg.IsRuleEnabled(config.RuleHardcodedTextConst) {
		_, d := runHardcodedTextConstRule(obj, cfg, fscope)
		collect(d)
	}
	if cfg.IsRuleEnabled(config.RuleTextConstSuffix) {
		_, d := runTextConstSuffixRuleMode(obj, cfg, ws, fscope, nil, true)
		collect(d)
	}
	// Pass 4b: CAL002 (unused global variables) & CAL003 (unused parameters).
	if cfg.IsRuleEnabled(config.RuleUnusedGlobalVar) {
		collect(runUnusedGlobalVarRuleAnalyze(obj, uses))
	}
	if cfg.IsRuleEnabled(config.RuleUnusedParam) {
		_, d := runUnusedParamRule(obj, cfg, fscope)
		collect(d)
	}
	// Pass 5: CAL010 / CAL011 suffix rules.
	if cfg.IsRuleEnabled(config.RuleLocalVarSuffix) || cfg.IsRuleEnabled(config.RuleParamSuffix) {
		_, d := runSuffixRules(obj, cfg, fscope)
		collect(d)
	}
	// Pass 5b: CAL013 temporary record prefix.
	if cfg.IsRuleEnabled(config.RuleTempPrefix) {
		collect(runTempPrefixRuleAnalyze(obj, cfg, ws, fscope))
	}
	// Pass 5c: CAL015 local VAR declaration order.
	if cfg.IsRuleEnabled(config.RuleLocalVarOrder) {
		collect(runLocalVarOrderRuleAnalyze(obj, cfg, fscope))
	}
	// Pass 6: CAL012 identifier casing.
	if cfg.IsRuleEnabled(config.RuleIdentifierCasing) {
		collect(runIdentifierCasingRuleAnalyze(obj, cfg, fscope))
	}
	// Pass 7: CAL020 call parens & CAL021 redundant parens.
	if cfg.IsRuleEnabled(config.RuleCallParens) {
		collect(runCallParensRuleAnalyze(obj, cfg, fscope))
	}
	if cfg.IsRuleEnabled(config.RuleRedundantParens) {
		collect(runRedundantParensRuleAnalyze(obj, cfg, fscope))
	}

	var bodies recordBodyCache
	bodiesReady := false
	ensureBodies := func() recordBodyCache {
		if !bodiesReady {
			bodies = analyzeRecordBodies(obj, ws, fscope)
			bodiesReady = true
		}
		return bodies
	}
	// Pass 8 / body rules: CAL022, CAL023, CAL024.
	for _, rule := range []struct {
		code string
		run  func(*recordBodyAnalysis, bool) []Diagnostic
	}{
		{config.RuleRunTrigger, fixRunTriggerAnalyze},
		{config.RuleStrSubstNo, fixStrSubstNoAnalyze},
		{config.RuleFieldCaption, fixMessageCaptionsAnalyze},
		{config.RuleObjectID, fixObjectIDsAnalyze},
	} {
		if !cfg.IsRuleEnabled(rule.code) {
			continue
		}
		fix := cfg.AutoFixEnabled(rule.code)
		bs := ensureBodies()
		var ds []Diagnostic
		for i := range bs {
			ds = append(ds, rule.run(&bs[i], fix)...)
		}
		collect(ds)
	}

	// CAL052 opt-in autofix: only when AutoFixEnabled(CAL052) is true. The
	// rewritten COUNT comparisons are reported with a Fix; the read-only
	// checkRecordAccessUnit pass below reports only the remaining findings.
	var cal052FixedSpans [][2]int
	if cfg.IsRuleEnabled(config.RuleRecordAccess) && cfg.AutoFixEnabled(config.RuleRecordAccess) {
		bs := ensureBodies()
		var ds []Diagnostic
		for i := range bs {
			d, spans := fixCountComparisonsAnalyze(&bs[i])
			ds = append(ds, d...)
			cal052FixedSpans = append(cal052FixedSpans, spans...)
		}
		collect(ds)
	}

	// CAL035 (commented-code, CategoryCleanup) read-only analysis on the
	// original bodies, with structured Fixes.
	if cfg.IsRuleEnabled(config.RuleCommentedCode) {
		collect(runCommentedCodeAnalyze(obj, cfg, fscope))
	}

	// Format rules (CAL030-CAL034, CategoryFormat) run read-only and never
	// produce Fixes in ModeAnalyze (formatting belongs to the E4.3 LSP path).
	formatOnly := cfg.IsRuleEnabled(config.RuleKeywordCasing) ||
		cfg.IsRuleEnabled(config.RuleBlankLinesAndSemicols) ||
		cfg.IsRuleEnabled(config.RuleSpacing) ||
		cfg.IsRuleEnabled(config.RuleBeginPlacement) ||
		cfg.IsRuleEnabled(config.RuleIndentation)
	if formatOnly {
		fmtCfg := cfg
		if cfg.IsRuleEnabled(config.RuleCommentedCode) {
			fmtCfg = configWithoutRule(cfg, config.RuleCommentedCode)
		}
		_, d := runFormatRules(obj, fmtCfg, ws, fscope)
		collect(d)
	}

	// Pass 9: CAL001 empty trigger / proc cleanup diagnostics on the original
	// buffer (no cascading mutation in ModeAnalyze).
	if cfg.IsRuleEnabled(config.RuleUnusedLocalVar) {
		collect(runEmptyTriggersAndProcsRuleAnalyze(obj, cfg, fscope))
	}

	// Pass 9b: CAL055 event signatures.
	if cfg.IsRuleEnabled(config.RuleEventSignature) {
		collect(runEventSignatureRuleAnalyze(obj, cfg, fscope, nil))
	}

	// Pass 10: final read-only checks on the immutable ObjectFile.
	overlongCheck := cfg.IsRuleEnabled(config.RuleIndentation) && cfg.MaxLineLengthValue() > 0
	placeholderCheck := cfg.IsRuleEnabled(config.RuleStringPlaceholders)
	calcDateCheck := cfg.IsRuleEnabled(config.RuleCalcDateFormula)
	recordAccessCheck := cfg.IsRuleEnabled(config.RuleRecordAccess)
	setRangeCheck := cfg.IsRuleEnabled(config.RuleSetRangeFilter)
	optionCaptionCheck := cfg.IsRuleEnabled(config.RuleOptionCaptionCount)
	commitCommentCheck := cfg.IsRuleEnabled(config.RuleCommitComment)
	unusedLocalProcCheck := cfg.IsRuleEnabled(config.RuleUnusedLocalProc)
	unreachableCheck := cfg.IsRuleEnabled(config.RuleUnreachableCode)
	stringTruncationCheck := cfg.IsRuleEnabled(config.RuleStringTruncation)
	calcFieldsCheck := cfg.IsRuleEnabled(config.RuleCalcFieldsTarget)
	transferFieldsCheck := cfg.IsRuleEnabled(config.RuleTransferFields)
	flowFilterCheck := cfg.IsRuleEnabled(config.RuleFlowFilterAssign)
	recordGetArgsCheck := cfg.IsRuleEnabled(config.RuleRecordGetArgs)
	filterMaskCheck := cfg.IsRuleEnabled(config.RuleFilterMask)
	relationCheck := cfg.IsRuleEnabled(config.RuleRelationLength)
	flowFieldCheck := cfg.IsRuleEnabled(config.RuleFlowFieldAssign)
	tempTriggerCheck := cfg.IsRuleEnabled(config.RuleTempTrigger)
	emptyActionCheck := cfg.IsRuleEnabled(config.RuleEmptyAction)
	isHandledResetCheck := cfg.IsRuleEnabled(config.RuleIsHandledReset)
	eventContractCheck := cfg.IsRuleEnabled(config.RuleEventContract)
	unresolvedIdentCheck := cfg.IsRuleEnabled(config.RuleUnresolvedIdent)
	callSignatureCheck := cfg.IsRuleEnabled(config.RuleCallSignature)
	typeMismatchCheck := cfg.IsRuleEnabled(config.RuleTypeMismatch)
	declIntegrityCheck := cfg.IsRuleEnabled(config.RuleDeclIntegrity)
	metadataRefsCheck := cfg.IsRuleEnabled(config.RuleMetadataRefs)
	syntaxErrorsCheck := cfg.IsRuleEnabled(config.RuleSyntaxErrors)
	semanticChecks := unresolvedIdentCheck || callSignatureCheck || typeMismatchCheck
	precompileChecks := eventContractCheck || semanticChecks || declIntegrityCheck || metadataRefsCheck || syntaxErrorsCheck
	recordChecks := calcDateCheck || filterMaskCheck || flowFieldCheck || tempTriggerCheck || recordAccessCheck || stringTruncationCheck || calcFieldsCheck || transferFieldsCheck || flowFilterCheck || recordGetArgsCheck
	if precompileChecks || emptyActionCheck || relationCheck || isHandledResetCheck || overlongCheck || placeholderCheck || recordChecks || setRangeCheck || optionCaptionCheck || commitCommentCheck || unusedLocalProcCheck || unreachableCheck {
		var recordBodies recordBodyCache
		if recordChecks {
			recordBodies = ensureBodies()
		}
		var semModel *semantic.Model
		ensureSemantic := func() *semantic.Model {
			if semModel == nil {
				semModel = semantic.Bind(obj, ws)
			}
			return semModel
		}
		if overlongCheck {
			collect(runOverlongLineCheck(obj, cfg, fscope))
		}
		if placeholderCheck {
			collect(runStringPlaceholderCheck(obj, cfg, fscope))
		}
		if calcDateCheck {
			var verified []string
			if cfg.AutoFixEnabled(config.RuleCalcDateFormula) {
				verified = cfg.Rules[config.RuleCalcDateFormula].VerifiedFormulas
			}
			collect(recordBodies.check(func(b *recordBodyAnalysis) []Diagnostic {
				_, ds := calcDateBody(b, verified, true)
				return ds
			}))
		}
		if recordAccessCheck {
			ds := recordBodies.check(checkRecordAccessUnit)
			if cfg.AutoFixEnabled(config.RuleRecordAccess) && len(cal052FixedSpans) > 0 {
				ds = filterCoveredCAL052CountDiags(ds, cal052FixedSpans)
			}
			collect(ds)
		}
		if setRangeCheck {
			collect(runSetRangeFilterCheck(obj, cfg, fscope))
		}
		if optionCaptionCheck {
			collect(runOptionCaptionCountCheck(obj, fscope))
		}
		if commitCommentCheck {
			collect(runCommitCommentCheck(obj, cfg, fscope))
		}
		if unusedLocalProcCheck {
			collect(runUnusedLocalProcRule(obj, cfg, fscope))
		}
		if unreachableCheck {
			collect(runUnreachableCodeCheck(obj, cfg, fscope))
		}
		if stringTruncationCheck {
			collect(recordBodies.check(cal059CheckBody))
		}
		if calcFieldsCheck {
			collect(recordBodies.check(cal060CheckBody))
		}
		if transferFieldsCheck {
			collect(recordBodies.check(checkTransferFieldsInBody))
		}
		if flowFilterCheck {
			collect(recordBodies.check(checkFlowFilterAssignBody))
		}
		if recordGetArgsCheck {
			collect(recordBodies.check(checkRecordGetArgsInBody))
		}
		if filterMaskCheck {
			collect(recordBodies.check(checkFilterMask))
		}
		if relationCheck {
			collect(runRelationLengthCheck(obj, cfg, ws, fscope))
		}
		if flowFieldCheck {
			collect(recordBodies.check(func(u *recordBodyAnalysis) []Diagnostic {
				return checkFlowFieldAssignBody(u, cfg)
			}))
		}
		if tempTriggerCheck {
			collect(recordBodies.check(checkTempTrigger))
		}
		if isHandledResetCheck {
			collect(runIsHandledResetCheck(obj, cfg, fscope))
		}
		if emptyActionCheck {
			collect(runEmptyActionCheck(obj, fscope))
		}
		if eventContractCheck {
			collect(runEventContractCheck(obj, ws, fscope))
		}
		if unresolvedIdentCheck {
			collect(runUnresolvedIdentCheck(ensureSemantic(), obj, ws, fscope))
		}
		if callSignatureCheck {
			collect(runCallSignatureCheck(ensureSemantic(), obj, ws, fscope))
		}
		if typeMismatchCheck {
			collect(runTypeMismatchCheck(ensureSemantic(), obj, ws, fscope))
		}
		if declIntegrityCheck {
			collect(runDeclIntegrityCheck(obj, cfg, fscope))
		}
		if metadataRefsCheck {
			collect(runMetadataRefsCheck(obj, ws, fscope))
		}
		if syntaxErrorsCheck {
			collect(runSyntaxCheck(nil, input, fscope))
		}
	}

	return &Result{
		Output:      input,
		Changed:     false,
		Diagnostics: allDiags,
	}, nil
}

// filterCoveredCAL052CountDiags drops COUNT()=0 warnings that are already
// represented by an auto-fixable diagnostic from fixCountComparisonsAnalyze.
func filterCoveredCAL052CountDiags(ds []Diagnostic, fixedSpans [][2]int) []Diagnostic {
	if len(ds) == 0 || len(fixedSpans) == 0 {
		return ds
	}
	out := make([]Diagnostic, 0, len(ds))
	for _, d := range ds {
		if d.Rule == config.RuleRecordAccess && d.MessageKey == i18n.MsgCAL052CountIsEmpty && d.HasRange() {
			covered := false
			for _, sp := range fixedSpans {
				if d.Start >= sp[0] && d.End <= sp[1] {
					covered = true
					break
				}
			}
			if covered {
				continue
			}
		}
		out = append(out, d)
	}
	return out
}

// CollectFixAllEdits selects fix-all proposals from diagnostics for the
// source.fixAll.prereviewcal code action:
//   - only diagnostics with at least one Fix are considered;
//   - manual-only proposals (Fix.ManualOnly) are never selected;
//   - formatting, refactoring and removal of globals (CAL002) are excluded;
//   - every TextEdit must have a valid 0 <= Start <= End <= inputLen range;
//   - a proposal is accepted atomically or rejected as a whole if any of its
//     edits overlaps an already selected edit (or another edit in the same
//     proposal).
//
// The returned edits are sorted by (Start, End) and strictly non-overlapping.
func CollectFixAllEdits(inputLen int, diags []Diagnostic) []TextEdit {
	var selected []TextEdit
	overlaps := func(a, b TextEdit) bool {
		aEmpty, bEmpty := a.Start == a.End, b.Start == b.End
		if aEmpty && bEmpty {
			return a.Start == b.Start
		}
		if aEmpty {
			return b.Start < a.Start && a.Start < b.End
		}
		if bEmpty {
			return a.Start < b.Start && b.Start < a.End
		}
		return a.Start < b.End && b.Start < a.End
	}
	validEdit := func(ed TextEdit) bool {
		return ed.Start >= 0 && ed.End >= ed.Start && ed.End <= inputLen
	}
	for _, d := range diags {
		if len(d.Fixes) == 0 || d.Rule == config.RuleUnusedGlobalVar {
			continue
		}
		meta, ok := config.LookupRuleMeta(d.Rule)
		if !ok || meta.Category == config.CategoryFormat || meta.Category == config.CategoryRefactor {
			continue
		}
		for _, fix := range d.Fixes {
			if fix.ManualOnly || len(fix.Edits) == 0 {
				continue
			}
			valid := true
			for i, ed := range fix.Edits {
				if !validEdit(ed) {
					valid = false
					break
				}
				for j := 0; j < i; j++ {
					if overlaps(fix.Edits[j], ed) {
						valid = false
						break
					}
				}
				if !valid {
					break
				}
			}
			if !valid {
				continue
			}
			for _, ed := range fix.Edits {
				for _, sel := range selected {
					if overlaps(sel, ed) {
						valid = false
						break
					}
				}
				if !valid {
					break
				}
			}
			if !valid {
				continue
			}
			selected = append(selected, fix.Edits...)
			break
		}
	}
	sort.SliceStable(selected, func(i, j int) bool {
		if selected[i].Start != selected[j].Start {
			return selected[i].Start < selected[j].Start
		}
		return selected[i].End < selected[j].End
	})
	return selected
}

// ApplyTextEditsBytes applies TextEdits to input in original-input coordinates.
// Edits are sorted stably by (Start, End); invalid or overlapping edits are
// skipped. The input slice is never modified.
func ApplyTextEditsBytes(input []byte, edits []TextEdit) []byte {
	if len(edits) == 0 {
		return input
	}
	sorted := make([]TextEdit, len(edits))
	copy(sorted, edits)
	sort.SliceStable(sorted, func(i, j int) bool {
		if sorted[i].Start != sorted[j].Start {
			return sorted[i].Start < sorted[j].Start
		}
		return sorted[i].End < sorted[j].End
	})
	var out []byte
	cursor := 0
	for _, ed := range sorted {
		if ed.Start < 0 || ed.End < ed.Start || ed.End > len(input) || ed.Start < cursor {
			continue
		}
		out = append(out, input[cursor:ed.Start]...)
		out = append(out, ed.NewText...)
		cursor = ed.End
	}
	if out == nil {
		return input
	}
	out = append(out, input[cursor:]...)
	return out
}

// textEdit is a local byte-range edit inside a block string.
type textEdit struct {
	start   int
	end     int
	newText string
}

func applyTextEdits(src string, edits []textEdit) string {
	if len(edits) == 0 {
		return src
	}
	sorted := make([]textEdit, len(edits))
	copy(sorted, edits)
	sort.SliceStable(sorted, func(i, j int) bool {
		if sorted[i].start != sorted[j].start {
			return sorted[i].start < sorted[j].start
		}
		return sorted[i].end < sorted[j].end
	})

	var b strings.Builder
	b.Grow(len(src))
	cursor := 0
	for _, ed := range sorted {
		if ed.start < cursor {
			continue
		}
		b.WriteString(src[cursor:ed.start])
		b.WriteString(ed.newText)
		cursor = ed.end
	}
	b.WriteString(src[cursor:])
	return b.String()
}

// textEditsToSpanEdits converts block-local text edits into absolute, sorted,
// non-overlapping SpanEdits. No-op edits are dropped and insertions at the same
// position are combined in stable order into a single SpanEdit, producing the
// same bytes as applyTextEdits(raw, edits).
func textEditsToSpanEdits(raw string, baseOffset int, edits []textEdit) []objectfile.SpanEdit {
	if len(edits) == 0 {
		return nil
	}
	filtered := make([]textEdit, 0, len(edits))
	for _, ed := range edits {
		if ed.start < 0 || ed.end < ed.start || ed.end > len(raw) {
			continue
		}
		if ed.start == ed.end && ed.newText == "" {
			continue
		}
		if ed.newText == raw[ed.start:ed.end] {
			continue
		}
		filtered = append(filtered, ed)
	}
	if len(filtered) == 0 {
		return nil
	}
	sort.SliceStable(filtered, func(i, j int) bool {
		if filtered[i].start != filtered[j].start {
			return filtered[i].start < filtered[j].start
		}
		return filtered[i].end < filtered[j].end
	})

	var out []objectfile.SpanEdit
	cursor := 0
	for i := 0; i < len(filtered); {
		s := filtered[i].start
		j := i
		var insertText strings.Builder
		for j < len(filtered) && filtered[j].start == s && filtered[j].end == s {
			insertText.WriteString(filtered[j].newText)
			j++
		}
		if s < cursor {
			for j < len(filtered) && filtered[j].start == s {
				j++
			}
			i = j
			continue
		}
		if j < len(filtered) && filtered[j].start == s {
			ed := filtered[j]
			out = append(out, objectfile.SpanEdit{
				Start:   baseOffset + ed.start,
				End:     baseOffset + ed.end,
				NewText: insertText.String() + ed.newText,
			})
			cursor = ed.end
			j++
			for j < len(filtered) && filtered[j].start == s {
				j++
			}
			i = j
			continue
		}
		if insertText.Len() > 0 {
			out = append(out, objectfile.SpanEdit{
				Start:   baseOffset + s,
				End:     baseOffset + s,
				NewText: insertText.String(),
			})
			cursor = s
		}
		i = j
	}
	return out
}

// sortAndFilterSpanEdits sorts SpanEdits stably by (Start, End), combines
// same-point insertions in stable order (including an insertion at the same
// start as a replacement), drops empty no-ops and edits overlapping an earlier
// kept edit, and guarantees strictly non-overlapping output
// (out[i].End <= out[i+1].Start).
func sortAndFilterSpanEdits(edits []objectfile.SpanEdit) []objectfile.SpanEdit {
	if len(edits) == 0 {
		return edits
	}
	filtered := make([]objectfile.SpanEdit, 0, len(edits))
	for _, ed := range edits {
		if ed.End < ed.Start {
			continue
		}
		if ed.Start == ed.End && ed.NewText == "" {
			continue
		}
		filtered = append(filtered, ed)
	}
	if len(filtered) == 0 {
		return nil
	}
	sort.SliceStable(filtered, func(i, j int) bool {
		if filtered[i].Start != filtered[j].Start {
			return filtered[i].Start < filtered[j].Start
		}
		return filtered[i].End < filtered[j].End
	})

	out := make([]objectfile.SpanEdit, 0, len(filtered))
	cursor := 0
	for i := 0; i < len(filtered); {
		s := filtered[i].Start
		if s < cursor {
			for i < len(filtered) && filtered[i].Start == s {
				i++
			}
			continue
		}
		j := i
		var insertText strings.Builder
		for j < len(filtered) && filtered[j].Start == s && filtered[j].End == s {
			insertText.WriteString(filtered[j].NewText)
			j++
		}
		if j < len(filtered) && filtered[j].Start == s {
			ed := filtered[j]
			out = append(out, objectfile.SpanEdit{
				Start:   s,
				End:     ed.End,
				NewText: insertText.String() + ed.NewText,
			})
			cursor = ed.End
			for j < len(filtered) && filtered[j].Start == s {
				j++
			}
			i = j
			continue
		}
		if insertText.Len() > 0 {
			out = append(out, objectfile.SpanEdit{
				Start:   s,
				End:     s,
				NewText: insertText.String(),
			})
			cursor = s
		}
		i = j
	}
	return out
}

// collectUnqualifiedRefs returns lowercased identifier names referenced without a leading '.' or '::'.
func collectUnqualifiedRefs(body string) map[string]bool {
	return semantic.UnqualifiedRefs(body)
}

// isMemberAccess reports whether token at idx is preceded by '.' or '::'.
func isMemberAccess(tokens []cal.Token, idx int) bool {
	prev := cal.PrevCode(tokens, idx-1)
	return prev != -1 && (tokens[prev].Kind == cal.TokDot || tokens[prev].Kind == cal.TokScope)
}

// isInteropVarDecl reports whether a variable is declared with an interop type
// (DotNet / Automation / OCX). Such members are case-sensitive and may be
// properties, so CAL033 must not change their casing and CAL020 must not
// auto-add () (task 1.2).
func isInteropVarDecl(vd *cal.VarDecl) bool {
	if vd == nil {
		return false
	}
	switch strings.ToLower(vd.BaseType) {
	case "dotnet", "automation", "ocx":
		return true
	}
	return false
}

// matchOpenBack returns the index of the opening token matching the closing
// token at closeIdx, or -1.
func matchOpenBack(tokens []cal.Token, closeIdx int, open, close cal.TokenKind) int {
	depth := 0
	for i := closeIdx; i >= 0; i-- {
		switch tokens[i].Kind {
		case close:
			depth++
		case open:
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

// chainRootIdx returns the token index of the leftmost receiver identifier of the
// member-access chain ending at recvIdx (traversing dots, calls and indexers back),
// or the unchanged recvIdx / -1 when the chain cannot be resolved.
func chainRootIdx(tokens []cal.Token, recvIdx int) int {
	return semantic.ChainRootIdx(tokens, recvIdx)
}
