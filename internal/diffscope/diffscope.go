package diffscope

import (
	"strings"
	"sync"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/linediff"
	"prereviewcal/internal/objectfile"
)

// Mode describes how much of a procedure or trigger should be transformed.
type Mode int

const (
	// ModeFull transforms the entire procedure/trigger with all enabled rules.
	ModeFull Mode = iota
	// ModeSkip leaves an untouched existing procedure/trigger completely unmodified.
	ModeSkip
	// ModePartial transforms only newly added / modified parts of a large existing procedure/trigger.
	ModePartial
)

// UnitScope holds diff-scoping metadata for a single procedure or embedded trigger.
type UnitScope struct {
	Mode         Mode
	OldBodyRaw   string
	OldBodyLines int
	OldLocalVars map[string]bool
	// OldVarTexts / OldParamTexts map a lowercased declaration name to the
	// normalized declaration texts of the same-named declarations in the base
	// version of this unit (in base order). Empty when the unit does not exist
	// in the base version. Used by CAL041 to tell merge-introduced duplicate
	// declarations apart from immutable baseline ones.
	OldVarTexts   map[string][]string
	OldParamTexts map[string][]string
}

// OldLocalDeclTexts returns the normalized base-version texts of the local VAR
// declarations with the given name (nil when unknown / unit is new).
func (u *UnitScope) OldLocalDeclTexts(name string) []string {
	if u == nil {
		return nil
	}
	return u.OldVarTexts[strings.ToLower(name)]
}

// OldParamDeclTexts returns the normalized base-version texts of the procedure
// parameters with the given name (nil when unknown / unit is new).
func (u *UnitScope) OldParamDeclTexts(name string) []string {
	if u == nil {
		return nil
	}
	return u.OldParamTexts[strings.ToLower(name)]
}

// IsNewLocalVar reports whether varName was newly added compared to the base version.
// In ModeFull every local var is considered eligible; in ModeSkip none are.
func (u *UnitScope) IsNewLocalVar(varName string) bool {
	if u == nil || u.Mode == ModeFull {
		return true
	}
	if u.Mode == ModeSkip {
		return false
	}
	return !u.OldLocalVars[strings.ToLower(varName)]
}

// ChangedBodyLines computes 1-based line numbers inside currBody that were added or modified
// compared to OldBodyRaw.
func (u *UnitScope) ChangedBodyLines(currBody string) map[int]bool {
	if u == nil || u.Mode != ModePartial {
		return nil
	}
	// Align leading horizontal spaces on line 0 because OldBodyRaw begins at "BEGIN"
	// while formatting passes may include line 0's leading indentation.
	normCurr := strings.TrimLeft(currBody, " \t")
	normOld := strings.TrimLeft(u.OldBodyRaw, " \t")
	return ChangedLineNumbers(normOld, normCurr)
}

// FileScope describes diff-mode scoping for an entire NAV object file.
type FileScope struct {
	Enabled bool
	// NoBaseline is set when diff mode was requested but no comparable base
	// content exists (brand-new file or unparsable base): everything in the
	// current file counts as incoming/changed code.
	NoBaseline bool
	// ChangedLines holds 1-based line numbers of the CURRENT file that differ
	// from the base version (nil in full-file / new-file mode = everything changed).
	// Used by CAL040 to never renumber IDs in untouched code.
	ChangedLines  map[int]bool
	procScopes    map[string]*UnitScope
	triggerScopes map[string]*UnitScope
	// oldGlobals holds the normalized declaration texts of the base version's
	// global VAR block, keyed by lowercased name (occurrence order preserved).
	// Used by CAL041. nil when no base version.
	oldGlobals map[string][]string
	// oldProcRaws holds the raw base procedure texts (occurrence order
	// preserved), keyed by lowercased name. Normalizing every procedure in
	// Build would run a full cal.Lex over every body, yet CAL041 only asks
	// for the normalized texts of procedures whose name is duplicated in the
	// current file, so normalization happens lazily in OldProcTexts.
	oldProcRaws map[string][]string
	// oldProcMu serializes the lazy computation/caching in OldProcTexts so
	// concurrent callers cannot race on oldProcs.
	oldProcMu sync.Mutex
	// oldProcs caches normalized procedure texts computed by OldProcTexts.
	oldProcs map[string][]string
	// currentObj is the parse of the current buffer built by Build (nil when
	// Build did not parse it). Callers must not mutate it.
	currentObj *objectfile.ObjectFile
}

// fullUnitScope is the shared ModeFull scope returned for units without diff
// metadata. Callers must treat it as read-only.
var fullUnitScope = &UnitScope{Mode: ModeFull}

// CurrentObject returns the ObjectFile that Build parsed from the current
// buffer, or nil when none was parsed (full-file scope, no baseline).
func (fs *FileScope) CurrentObject() *objectfile.ObjectFile {
	if fs == nil {
		return nil
	}
	return fs.currentObj
}

// HasDiff reports whether the file was processed in diff mode with an
// incoming-vs-baseline distinction available (including brand-new files).
func (fs *FileScope) HasDiff() bool {
	return fs != nil && (fs.Enabled || fs.NoBaseline)
}

// OldGlobalDeclTexts returns the normalized base-version texts of the global VAR
// declarations with the given name (nil when unknown).
func (fs *FileScope) OldGlobalDeclTexts(name string) []string {
	if fs == nil {
		return nil
	}
	return fs.oldGlobals[strings.ToLower(name)]
}

// OldProcTexts returns the normalized base-version texts of the CODE procedures
// with the given name (nil when unknown). Normalized texts are computed lazily
// from the raw base procedure texts on first use and then cached; safe for
// concurrent use.
func (fs *FileScope) OldProcTexts(name string) []string {
	if fs == nil {
		return nil
	}
	k := strings.ToLower(name)
	fs.oldProcMu.Lock()
	defer fs.oldProcMu.Unlock()
	if texts, ok := fs.oldProcs[k]; ok {
		return texts
	}
	raws := fs.oldProcRaws[k]
	if len(raws) == 0 {
		return nil
	}
	texts := make([]string, len(raws))
	for i, raw := range raws {
		texts[i] = cal.NormalizeSignature(raw, true)
	}
	if fs.oldProcs == nil {
		fs.oldProcs = make(map[string][]string)
	}
	fs.oldProcs[k] = texts
	return texts
}

// LineChanged reports whether the given 1-based line of the current file was
// added/modified relative to the git base. Untouched files (full-file mode,
// brand-new files) report true.
func (fs *FileScope) LineChanged(line int) bool {
	if fs == nil || !fs.Enabled || fs.ChangedLines == nil {
		return true
	}
	return fs.ChangedLines[line]
}

// FullFileScope returns a FileScope with diff restriction disabled (all procedures/triggers ModeFull).
func FullFileScope() *FileScope {
	return &FileScope{Enabled: false}
}

// ProcScope returns the UnitScope for proc.
func (fs *FileScope) ProcScope(proc *cal.ProcDecl) *UnitScope {
	if fs == nil || !fs.Enabled || proc == nil {
		return fullUnitScope
	}
	if s, ok := fs.procScopes[procKey(proc)]; ok {
		return s
	}
	return fullUnitScope
}

// TriggerScope returns the UnitScope for tr.
func (fs *FileScope) TriggerScope(tr objectfile.TriggerBlock) *UnitScope {
	if fs == nil || !fs.Enabled {
		return fullUnitScope
	}
	if s, ok := fs.triggerScopes[triggerKey(tr)]; ok {
		return s
	}
	return fullUnitScope
}

// Build compares baseBytes and currBytes and classifies every procedure and embedded trigger
// into ModeSkip, ModeFull, or ModePartial according to maxOldFuncLines.
// If len(baseBytes) == 0 (brand-new file), all units are ModeFull.
func Build(baseBytes, currBytes []byte, maxOldFuncLines int) (*FileScope, error) {
	if len(baseBytes) == 0 {
		return &FileScope{NoBaseline: true}, nil
	}

	baseHead, _ := objectfile.SplitRawLayoutTail(baseBytes)
	currHead, _ := objectfile.SplitRawLayoutTail(currBytes)

	baseObj, err := objectfile.Parse(baseHead)
	if err != nil {
		// If base file cannot be parsed (e.g. non-NAV or empty stub), treat current file as new.
		return &FileScope{NoBaseline: true}, nil
	}
	currObj, err := objectfile.Parse(currHead)
	if err != nil {
		return nil, err
	}

	fs := &FileScope{
		Enabled:       true,
		procScopes:    make(map[string]*UnitScope),
		triggerScopes: make(map[string]*UnitScope),
		currentObj:    currObj,
	}
	fs.ChangedLines = ChangedLineNumbers(baseObj.Raw, currObj.Raw)

	// 1. Match embedded triggers by OwnerKey (fallback to occurrence key).
	baseTriggers := make(map[string]objectfile.TriggerBlock, len(baseObj.Triggers))
	for _, tr := range baseObj.Triggers {
		baseTriggers[triggerKey(tr)] = tr
	}
	for _, currTr := range currObj.Triggers {
		key := triggerKey(currTr)
		baseTr, existed := baseTriggers[key]
		if !existed {
			fs.triggerScopes[key] = &UnitScope{Mode: ModeFull}
			continue
		}
		if baseTr.Raw == currTr.Raw || normalizeEOL(baseTr.Raw) == normalizeEOL(currTr.Raw) {
			fs.triggerScopes[key] = &UnitScope{Mode: ModeSkip}
			continue
		}
		baseTD := cal.ParseTrigger(baseTr.Raw)
		oldVarTexts := normalizedDeclTexts(baseTD.LocalVars)
		oldBody := ""
		if baseTD.BodyStart >= 0 && baseTD.BodyEnd > baseTD.BodyStart {
			oldBody = baseTr.Raw[baseTD.BodyStart:baseTD.BodyEnd]
		}
		oldBodyLines := countLines(oldBody)
		if maxOldFuncLines == 0 || oldBodyLines <= maxOldFuncLines {
			fs.triggerScopes[key] = &UnitScope{
				Mode:         ModeFull,
				OldBodyRaw:   oldBody,
				OldBodyLines: oldBodyLines,
				OldVarTexts:  oldVarTexts,
			}
		} else {
			fs.triggerScopes[key] = &UnitScope{
				Mode:         ModePartial,
				OldBodyRaw:   oldBody,
				OldBodyLines: oldBodyLines,
				OldLocalVars: collectLocalVarNames(baseTD.LocalVars),
				OldVarTexts:  oldVarTexts,
			}
		}
	}

	// 2. Match CODE procedures by lowercased name (or @ID fallback).
	if currObj.Code != nil {
		currCS := currObj.CodeSection()
		var baseCS *cal.CodeSection
		baseByName := make(map[string]*cal.ProcDecl)
		baseByID := make(map[string]*cal.ProcDecl)
		if baseObj.Code != nil {
			baseCS = baseObj.CodeSection()
			for _, bp := range baseCS.Procedures {
				baseByName[strings.ToLower(bp.Name)] = bp
				if bp.ID != "" {
					baseByID[bp.ID] = bp
				}
			}
			// CAL041: declaration inventory of the base CODE section. Raw
			// procedure texts are kept verbatim (occurrence order preserved)
			// and normalized lazily by OldProcTexts on first use, since
			// most names are never queried.
			fs.oldGlobals = normalizedDeclTexts(baseCS.GlobalVars)
			fs.oldProcRaws = make(map[string][]string, len(baseCS.Procedures))
			for _, bp := range baseCS.Procedures {
				if bp.Name == "" || bp.IsEvent || bp.EndOffset <= bp.StartOffset {
					continue
				}
				k := strings.ToLower(bp.Name)
				fs.oldProcRaws[k] = append(fs.oldProcRaws[k],
					baseObj.Code.Raw[bp.StartOffset:bp.EndOffset])
			}
		}

		for _, cp := range currCS.Procedures {
			key := procKey(cp)
			bp := baseByName[strings.ToLower(cp.Name)]
			if bp == nil && cp.ID != "" {
				bp = baseByID[cp.ID]
			}
			if bp == nil || baseObj.Code == nil {
				fs.procScopes[key] = &UnitScope{Mode: ModeFull}
				continue
			}

			baseProcRaw := baseObj.Code.Raw[bp.StartOffset:bp.EndOffset]
			currProcRaw := currObj.Code.Raw[cp.StartOffset:cp.EndOffset]
			if baseProcRaw == currProcRaw || normalizeEOL(baseProcRaw) == normalizeEOL(currProcRaw) {
				fs.procScopes[key] = &UnitScope{Mode: ModeSkip}
				continue
			}

			oldBody := ""
			if bp.BodyStart >= 0 && bp.BodyEnd > bp.BodyStart {
				oldBody = baseObj.Code.Raw[bp.BodyStart:bp.BodyEnd]
			}
			oldBodyLines := countLines(oldBody)
			if maxOldFuncLines == 0 || oldBodyLines <= maxOldFuncLines {
				fs.procScopes[key] = &UnitScope{
					Mode:          ModeFull,
					OldBodyRaw:    oldBody,
					OldBodyLines:  oldBodyLines,
					OldVarTexts:   normalizedDeclTexts(bp.LocalVars),
					OldParamTexts: normalizedParamTexts(bp.Params),
				}
			} else {
				fs.procScopes[key] = &UnitScope{
					Mode:          ModePartial,
					OldBodyRaw:    oldBody,
					OldBodyLines:  oldBodyLines,
					OldLocalVars:  collectLocalVarNames(bp.LocalVars),
					OldVarTexts:   normalizedDeclTexts(bp.LocalVars),
					OldParamTexts: normalizedParamTexts(bp.Params),
				}
			}
		}
	}

	return fs, nil
}

// ChangedLineNumbers computes the 1-based line numbers in curr that are not matched in the LCS with base.
func ChangedLineNumbers(base, curr string) map[int]bool {
	changed := make(map[int]bool)
	for _, edit := range linediff.Diff(splitNormalizedLines(base), splitNormalizedLines(curr)) {
		if edit.Kind == '+' {
			changed[edit.B+1] = true
		}
	}

	return changed
}

func procKey(p *cal.ProcDecl) string {
	return strings.ToLower(p.Name) + "#" + p.ID
}

func triggerKey(tr objectfile.TriggerBlock) string {
	if tr.OwnerKey != "" {
		return strings.ToLower(tr.OwnerKey)
	}
	return strings.ToLower(tr.SectionName + ":" + tr.Name)
}

func collectLocalVarNames(vs *cal.VarSection) map[string]bool {
	m := make(map[string]bool)
	if vs == nil {
		return m
	}
	for _, vd := range vs.Decls {
		m[strings.ToLower(vd.Name)] = true
	}
	return m
}

// normalizedDeclTexts maps lowercased declaration names to their normalized
// declaration texts (base occurrence order), for CAL041 duplicate classification.
func normalizedDeclTexts(vs *cal.VarSection) map[string][]string {
	m := make(map[string][]string)
	if vs == nil {
		return m
	}
	for _, vd := range vs.Decls {
		if vd.Name == "" {
			continue
		}
		k := strings.ToLower(vd.Name)
		m[k] = append(m[k], cal.NormalizeSignature(vd.DeclText, false))
	}
	return m
}

func normalizedParamTexts(params []*cal.VarDecl) map[string][]string {
	m := make(map[string][]string)
	for _, vd := range params {
		if vd.Name == "" {
			continue
		}
		k := strings.ToLower(vd.Name)
		m[k] = append(m[k], cal.NormalizeSignature(vd.DeclText, false))
	}
	return m
}

func normalizeEOL(s string) string {
	if strings.IndexByte(s, '\r') == -1 {
		return s
	}
	return strings.ReplaceAll(s, "\r\n", "\n")
}

func splitNormalizedLines(s string) []string {
	norm := normalizeEOL(s)
	if norm == "" {
		return nil
	}
	return strings.Split(norm, "\n")
}

func countLines(s string) int {
	norm := strings.TrimRight(normalizeEOL(s), "\n")
	if norm == "" {
		return 0
	}
	return 1 + strings.Count(norm, "\n")
}
