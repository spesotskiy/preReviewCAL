package rules

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"sort"
	"strings"
	"sync"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/objectfile"
	"prereviewcal/internal/semantic"
	"prereviewcal/internal/textpos"
	"prereviewcal/internal/uniqueness"
)

// AnalyzeCacheStats reports incremental analysis counters. They are intended
// for tests and diagnostics.
type AnalyzeCacheStats struct {
	FullAnalyses int
	FastPathHits int
	UnitAnalyses int
	UnitsReused  int
}

// FastPathInfo describes the most recent ModeAnalyze call served by cache.
// It lets the LSP layer avoid a full CST parse when a single procedure body was
// re-analyzed incrementally.
type FastPathInfo struct {
	Used                   bool
	ChangedUnits           int
	SingleChangedProcedure bool
	ChangedProcedureRaw    string
}

// AnalyzeCache holds the previous immutable ModeAnalyze input and per-unit
// analysis state. The zero value is ready to use. All methods are safe for
// concurrent use.
type AnalyzeCache struct {
	mu sync.Mutex

	hasState      bool
	cfgHash       [32]byte
	schemaVersion uint64
	ws            *objectfile.WorkspaceIndex
	bomLen        int
	skeletonHash  [32]byte
	objRaw        string
	lineIdx       *textpos.LineIndex
	units         []cachedUnit
	diags         []Diagnostic

	stats        AnalyzeCacheStats
	lastFastPath FastPathInfo

	// Scratch values produced by tryFastPathLocked and consumed by
	// commitFastPathLocked while mu is held.
	pendingNewUnits []cachedUnit
	pendingFastInfo FastPathInfo
}

// NewAnalyzeCache returns an empty incremental analysis cache.
func NewAnalyzeCache() *AnalyzeCache { return &AnalyzeCache{} }

// Stats returns a snapshot of cache counters.
func (c *AnalyzeCache) Stats() AnalyzeCacheStats {
	if c == nil {
		return AnalyzeCacheStats{}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.stats
}

// LastFastPathInfo returns information about the most recent analysis call.
func (c *AnalyzeCache) LastFastPathInfo() FastPathInfo {
	if c == nil {
		return FastPathInfo{}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lastFastPath
}

// Invalidate drops the cached document state while preserving statistics.
func (c *AnalyzeCache) Invalidate() {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.invalidateLocked()
}

func (c *AnalyzeCache) invalidateLocked() {
	c.hasState = false
	c.units = nil
	c.diags = nil
	c.objRaw = ""
	c.lineIdx = nil
	c.lastFastPath = FastPathInfo{}
}

type cachedUnitKind uint8

const (
	cachedUnitTrigger cachedUnitKind = iota
	cachedUnitProcedure
)

type cachedUnit struct {
	kind      cachedUnitKind
	key       string
	declIndex int
	isLocal   bool
	isEvent   bool

	// Offsets are in ObjectFile.Raw coordinates (no UTF-8 BOM).
	fullStart, fullEnd         int
	bodyStart, bodyEnd         int
	fullStartLine, fullEndLine int
	bodyStartLine, bodyEndLine int
	bodyHash                   [32]byte

	// Per-unit reference caches (read-only after construction).
	unqualified map[string]bool
	allRefs     map[string]bool
	shadow      map[string]bool
	procRawName string
}

type unitMeta struct {
	units        []cachedUnit
	skeletonHash [32]byte
}

type parsedAnalyzeInput struct {
	obj    *objectfile.ObjectFile
	cs     *cal.CodeSection
	bomLen int
}

func parseAnalyzeInput(input []byte) (*parsedAnalyzeInput, error) {
	bomLen := 0
	if bytes.HasPrefix(input, []byte{0xEF, 0xBB, 0xBF}) {
		bomLen = 3
	}
	head, _ := objectfile.SplitRawLayoutTail(input)
	obj, err := objectfile.Parse(head)
	if err != nil {
		return nil, err
	}
	var cs *cal.CodeSection
	if obj.Code != nil {
		cs = obj.CodeSection()
	}
	return &parsedAnalyzeInput{obj: obj, cs: cs, bomLen: bomLen}, nil
}

func buildUnitMeta(obj *objectfile.ObjectFile, cs *cal.CodeSection) unitMeta {
	var units []cachedUnit
	triggerIdx := 0
	for ti := range obj.Triggers {
		tr := obj.Triggers[ti]
		td := obj.ParseTrigger(tr)
		u := cachedUnit{
			kind:      cachedUnitTrigger,
			key:       "t:" + strings.ToLower(tr.SectionName+":"+tr.Name) + "|" + tr.OwnerKey + "|" + cacheUnitIndex(ti),
			declIndex: triggerIdx,
			fullStart: tr.StartOffset,
			fullEnd:   tr.EndOffset,
		}
		if ps, pe, _, ok := triggerPropertySpan(obj.Raw, tr); ok {
			if ps < u.fullStart {
				u.fullStart = ps
			}
			if pe > u.fullEnd {
				u.fullEnd = pe
			}
		}
		if td.BodyStart >= 0 && td.BodyEnd >= td.BodyStart {
			u.bodyStart = tr.StartOffset + td.BodyStart
			u.bodyEnd = tr.StartOffset + td.BodyEnd
		} else {
			u.bodyStart, u.bodyEnd = -1, -1
		}
		u.fullStartLine = obj.LineOfOffset(u.fullStart)
		u.fullEndLine = obj.LineOfOffset(lastByteOffset(u.fullStart, u.fullEnd))
		if u.bodyStart >= 0 {
			u.bodyStartLine = obj.LineOfOffset(u.bodyStart)
			u.bodyEndLine = obj.LineOfOffset(lastByteOffset(u.bodyStart, u.bodyEnd))
			u.bodyHash = sha256.Sum256([]byte(obj.Raw[u.bodyStart:u.bodyEnd]))
		} else {
			u.bodyHash = sha256.Sum256(nil)
		}
		units = append(units, u)
		triggerIdx++
	}
	if cs != nil && obj.Code != nil {
		for pi, proc := range cs.Procedures {
			if proc == nil {
				continue
			}
			u := cachedUnit{
				kind:      cachedUnitProcedure,
				key:       "p:" + strings.ToLower(proc.Name) + "#" + proc.ID + "|" + cacheUnitIndex(pi),
				declIndex: pi,
				isLocal:   proc.IsLocal,
				isEvent:   proc.IsEvent,
				fullStart: obj.Code.StartOffset + proc.StartOffset,
				fullEnd:   obj.Code.StartOffset + proc.EndOffset,
			}
			if proc.BodyStart >= 0 && proc.BodyEnd >= proc.BodyStart {
				u.bodyStart = obj.Code.StartOffset + proc.BodyStart
				u.bodyEnd = obj.Code.StartOffset + proc.BodyEnd
			} else {
				u.bodyStart, u.bodyEnd = -1, -1
			}
			u.fullStartLine = obj.LineOfOffset(u.fullStart)
			u.fullEndLine = obj.LineOfOffset(lastByteOffset(u.fullStart, u.fullEnd))
			if u.bodyStart >= 0 {
				u.bodyStartLine = obj.LineOfOffset(u.bodyStart)
				u.bodyEndLine = obj.LineOfOffset(lastByteOffset(u.bodyStart, u.bodyEnd))
				u.bodyHash = sha256.Sum256([]byte(obj.Raw[u.bodyStart:u.bodyEnd]))
			} else {
				u.bodyHash = sha256.Sum256(nil)
			}
			units = append(units, u)
		}
	}

	// Skeleton: all bytes except unit bodies, plus the ordered unit identity
	// list. Any edit outside a unit body changes the skeleton and invalidates
	// the incremental cache.
	type span struct{ s, e int }
	spans := make([]span, 0, len(units))
	for _, u := range units {
		if u.bodyStart >= 0 && u.bodyEnd > u.bodyStart {
			spans = append(spans, span{u.bodyStart, u.bodyEnd})
		}
	}
	sort.Slice(spans, func(i, j int) bool { return spans[i].s < spans[j].s })
	h := sha256.New()
	write := func(b []byte) {
		var l [8]byte
		binary.LittleEndian.PutUint64(l[:], uint64(len(b)))
		h.Write(l[:])
		h.Write(b)
	}
	pos := 0
	for _, sp := range spans {
		if sp.s < pos || sp.e > len(obj.Raw) || sp.s < 0 || sp.e < sp.s {
			// Malformed/overlapping spans: include all raw bytes so the cache
			// falls back to the full analysis path.
			write([]byte(obj.Raw))
			pos = len(obj.Raw)
			spans = nil
			break
		}
		write([]byte(obj.Raw[pos:sp.s]))
		pos = sp.e
	}
	if pos <= len(obj.Raw) {
		write([]byte(obj.Raw[pos:]))
	}
	var n [8]byte
	binary.LittleEndian.PutUint64(n[:], uint64(len(units)))
	h.Write(n[:])
	for _, u := range units {
		write([]byte(u.key))
		var k [1]byte
		k[0] = byte(u.kind)
		if u.isLocal {
			k[0] |= 2
		}
		h.Write(k[:])
	}
	if obj.HadBOM {
		h.Write([]byte{1})
	} else {
		h.Write([]byte{0})
	}
	var out unitMeta
	copy(out.skeletonHash[:], h.Sum(nil))
	out.units = units
	return out
}

func lastByteOffset(start, end int) int {
	if end > start {
		return end - 1
	}
	return start
}

func cacheUnitIndex(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	neg := n < 0
	if neg {
		n = -n
	}
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

func fillUnitRefs(u *cachedUnit, obj *objectfile.ObjectFile, cs *cal.CodeSection) {
	if u.kind == cachedUnitTrigger {
		if u.declIndex < 0 || u.declIndex >= len(obj.Triggers) {
			return
		}
		tr := obj.Triggers[u.declIndex]
		td := obj.ParseTrigger(tr)
		u.allRefs = collectAllIdentRefs(tr.Raw)
		body := ""
		if td.BodyStart >= 0 && td.BodyEnd > td.BodyStart {
			body = tr.Raw[td.BodyStart:td.BodyEnd]
		}
		u.unqualified = semantic.UnqualifiedRefs(body)
		u.shadow = varSectionShadow(td.LocalVars)
		return
	}
	if cs == nil || u.declIndex < 0 || u.declIndex >= len(cs.Procedures) {
		return
	}
	proc := cs.Procedures[u.declIndex]
	if proc == nil || obj.Code == nil {
		return
	}
	start := proc.StartOffset
	end := proc.EndOffset
	if start < 0 {
		start = 0
	}
	if end > len(obj.Code.Raw) {
		end = len(obj.Code.Raw)
	}
	if end < start {
		end = start
	}
	u.allRefs = collectAllIdentRefs(obj.Code.Raw[start:end])
	body := ""
	if proc.BodyStart >= 0 && proc.BodyEnd > proc.BodyStart {
		bs := proc.BodyStart
		be := proc.BodyEnd
		if bs < len(obj.Code.Raw) {
			if be > len(obj.Code.Raw) {
				be = len(obj.Code.Raw)
			}
			if be > bs {
				body = obj.Code.Raw[bs:be]
			}
		}
	}
	u.unqualified = semantic.UnqualifiedRefs(body)
	u.shadow = procShadow(proc)
	u.isEvent = proc.IsEvent
	u.procRawName = proc.RawName
}

func varSectionShadow(vs *cal.VarSection) map[string]bool {
	if vs == nil || len(vs.Decls) == 0 {
		return nil
	}
	m := make(map[string]bool, len(vs.Decls))
	for _, vd := range vs.Decls {
		if vd != nil && vd.Name != "" {
			m[strings.ToLower(vd.Name)] = true
		}
	}
	return m
}

func procShadow(proc *cal.ProcDecl) map[string]bool {
	n := len(proc.Params)
	if proc.ReturnVar != nil {
		n++
	}
	if proc.LocalVars != nil {
		n += len(proc.LocalVars.Decls)
	}
	if n == 0 {
		return nil
	}
	m := make(map[string]bool, n)
	for _, p := range proc.Params {
		if p != nil && p.Name != "" {
			m[strings.ToLower(p.Name)] = true
		}
	}
	if proc.ReturnVar != nil && proc.ReturnVar.Name != "" {
		m[strings.ToLower(proc.ReturnVar.Name)] = true
	}
	if proc.LocalVars != nil {
		for _, vd := range proc.LocalVars.Decls {
			if vd != nil && vd.Name != "" {
				m[strings.ToLower(vd.Name)] = true
			}
		}
	}
	return m
}

func analyzeConfigHash(cfg *config.Config) [32]byte {
	b, err := json.Marshal(cfg)
	if err != nil {
		b = nil
	}
	return sha256.Sum256(b)
}

// processAnalyzeFileCached runs ModeAnalyze with the incremental per-unit
// cache. Cold or incompatible documents run the full analysis and refresh the
// cache; body-only single/multi-unit edits reuse every unchanged unit.
func processAnalyzeFileCached(input []byte, cfg *config.Config, ws *objectfile.WorkspaceIndex, fscope *diffscope.FileScope, renum *uniqueness.Action, cache *AnalyzeCache, schemaVersion uint64) (*Result, error) {
	if cache == nil {
		return processAnalyzeFile(input, cfg, ws, fscope, renum)
	}
	if cfg == nil {
		cfg = config.Default()
	}
	if fscope == nil {
		fscope = diffscope.FullFileScope()
	}
	cache.mu.Lock()
	defer cache.mu.Unlock()

	// Diff-scoped analysis has different rule semantics; never serve it from
	// the full-file unit cache.
	if fscope.HasDiff() {
		cache.lastFastPath = FastPathInfo{}
		cache.stats.FullAnalyses++
		return processAnalyzeFile(input, cfg, ws, fscope, renum)
	}

	cfgHash := analyzeConfigHash(cfg)
	np, err := parseAnalyzeInput(input)
	if err != nil {
		// Never poison the cache with an unparseable buffer.
		cache.invalidateLocked()
		cache.stats.FullAnalyses++
		return nil, err
	}
	meta := buildUnitMeta(np.obj, np.cs)

	if renum == nil && cache.hasState &&
		cache.cfgHash == cfgHash &&
		cache.schemaVersion == schemaVersion &&
		cache.ws == ws &&
		cache.bomLen == np.bomLen &&
		cache.skeletonHash == meta.skeletonHash {
		if res, changedCount, ok := cache.tryFastPathLocked(input, np, &meta, cfg, ws, renum); ok {
			cache.commitFastPathLocked(input, np, &meta, cfgHash, schemaVersion, ws, res, changedCount)
			return res, nil
		}
	}

	// Cold / invalidated analysis.
	cache.stats.FullAnalyses++
	res, err := processAnalyzeParsed(input, np.obj, np.bomLen, cfg, ws, fscope, renum)
	cache.lastFastPath = FastPathInfo{}
	if err != nil {
		cache.invalidateLocked()
		return nil, err
	}
	if renum == nil {
		cache.storeColdLocked(input, np, &meta, cfgHash, schemaVersion, ws, res)
	} else {
		cache.invalidateLocked()
	}
	return res, nil
}

func (c *AnalyzeCache) storeColdLocked(input []byte, np *parsedAnalyzeInput, meta *unitMeta, cfgHash [32]byte, schemaVersion uint64, ws *objectfile.WorkspaceIndex, res *Result) {
	for i := range meta.units {
		fillUnitRefs(&meta.units[i], np.obj, np.cs)
	}
	c.hasState = true
	c.cfgHash = cfgHash
	c.schemaVersion = schemaVersion
	c.ws = ws
	c.bomLen = np.bomLen
	c.skeletonHash = meta.skeletonHash
	c.objRaw = np.obj.Raw
	c.lineIdx = textpos.NewLineIndex(np.obj.Raw)
	c.units = meta.units
	c.diags = cloneDiagnostics(res.Diagnostics)
	c.stats.UnitAnalyses += len(meta.units)
}

type bodySpanPair struct {
	oldStart, oldEnd int
	newStart, newEnd int
	changed          bool
}

type offsetMapper struct {
	spans  []bodySpanPair
	prefix []int // prefix[i] = cumulative delta before spans[i]
}

func (m *offsetMapper) buildPrefix() {
	m.prefix = make([]int, len(m.spans)+1)
	for i, sp := range m.spans {
		m.prefix[i+1] = m.prefix[i] + (sp.newEnd - sp.newStart) - (sp.oldEnd - sp.oldStart)
	}
}

// mapOffset translates an offset in the previous ObjectFile.Raw into the new
// ObjectFile.Raw. Offsets inside a changed body are rejected.
func (m *offsetMapper) mapOffset(oldPos int) (int, bool) {
	if len(m.spans) == 0 {
		return oldPos, true
	}
	idx := sort.Search(len(m.spans), func(i int) bool { return m.spans[i].oldStart > oldPos }) - 1
	if idx < 0 {
		return oldPos, true
	}
	sp := m.spans[idx]
	if oldPos < sp.oldEnd {
		if sp.changed {
			return 0, false
		}
		return sp.newStart + (oldPos - sp.oldStart), true
	}
	return oldPos + m.prefix[idx+1], true
}

func (m *offsetMapper) mapLine(oldIdx *textpos.LineIndex, oldLine int, newObj *objectfile.ObjectFile) (int, bool) {
	if oldIdx == nil || oldLine <= 0 {
		return 1, true
	}
	lineStart := oldIdx.LineStart(oldLine - 1)
	newPos, ok := m.mapOffset(lineStart)
	if !ok {
		return 0, false
	}
	return newObj.LineOfOffset(newPos), true
}

func (c *AnalyzeCache) tryFastPathLocked(input []byte, np *parsedAnalyzeInput, newMeta *unitMeta, cfg *config.Config, ws *objectfile.WorkspaceIndex, renum *uniqueness.Action) (*Result, int, bool) {
	oldUnits := c.units
	newUnits := newMeta.units
	if len(oldUnits) != len(newUnits) {
		return nil, 0, false
	}
	for i := range oldUnits {
		if oldUnits[i].key != newUnits[i].key || oldUnits[i].kind != newUnits[i].kind {
			return nil, 0, false
		}
	}

	changed := make([]bool, len(newUnits))
	changedCount := 0
	changedProcs := 0
	var singleProcRaw string
	for i := range newUnits {
		if oldUnits[i].bodyHash != newUnits[i].bodyHash {
			changed[i] = true
			changedCount++
			if newUnits[i].kind == cachedUnitProcedure {
				changedProcs++
			}
		}
	}
	// A body edit in a cache-supported document must change only bodies. If
	// no body hash changed but the input differs (e.g. invisible layout-tail
	// changes), fall back to the cold path.
	if changedCount == 0 {
		if string(input) == c.objRaw || c.bomLen > 0 && strings.TrimPrefix(string(input), "\uFEFF") == c.objRaw {
			// Identical analysis input.
		} else {
			return nil, 0, false
		}
	}

	// Fast path exclusions: local procedures trigger cross-unit CAL001/CAL057
	// bookkeeping, and a few object-level rules depend on body contents across
	// the whole object.
	if np.cs != nil && np.obj.Code != nil {
		for _, proc := range np.cs.Procedures {
			if proc == nil || !proc.IsLocal {
				continue
			}
			if proc.BodyStart < 0 || proc.BodyEnd <= proc.BodyStart {
				return nil, 0, false
			}
			hasCode, _ := bodyCodeState(np.obj.Code.Raw[proc.BodyStart:proc.BodyEnd])
			if !hasCode {
				// Empty LOCAL procedures participate in object-wide CAL001
				// reference/removal bookkeeping.
				return nil, 0, false
			}
		}
	}
	if cfg.IsRuleEnabled(config.RuleTextConstSuffix) && np.cs != nil && np.cs.GlobalVars != nil {
		for _, gv := range np.cs.GlobalVars.Decls {
			if gv != nil && gv.IsTextConst {
				return nil, 0, false
			}
		}
	}

	// Fill refs for changed units and copy cached refs for unchanged ones.
	for i := range newUnits {
		if changed[i] {
			fillUnitRefs(&newUnits[i], np.obj, np.cs)
		} else {
			ou := &oldUnits[i]
			newUnits[i].unqualified = ou.unqualified
			newUnits[i].allRefs = ou.allRefs
			newUnits[i].shadow = ou.shadow
			newUnits[i].procRawName = ou.procRawName
			newUnits[i].isEvent = ou.isEvent
		}
	}

	// Rules that depend on body text across units or require richer scope:
	// check the changed bodies before committing to the fast path.
	for i := range newUnits {
		if !changed[i] {
			continue
		}
		nu := &newUnits[i]
		ou := &oldUnits[i]
		var oldBody, newBody string
		if nu.bodyStart >= 0 && nu.bodyEnd >= nu.bodyStart {
			newBody = np.obj.Raw[nu.bodyStart:nu.bodyEnd]
		}
		if ou.bodyStart >= 0 && ou.bodyEnd >= ou.bodyStart && ou.bodyEnd <= len(c.objRaw) {
			oldBody = c.objRaw[ou.bodyStart:ou.bodyEnd]
		}
		if cfg.IsRuleEnabled(config.RuleHardcodedTextConst) {
			if bodyMayLiftTextConst(oldBody) || bodyMayLiftTextConst(newBody) {
				return nil, 0, false
			}
		}
		if cfg.IsRuleEnabled(config.RuleTempPrefix) {
			if unitHasRiskyTempRecord(np, nu, cfg.LocalVarSuffix()) {
				return nil, 0, false
			}
		}
	}

	// Build the old->new offset mapper over all unit bodies.
	type pair struct {
		oi int
		o  cachedUnit
		n  cachedUnit
	}
	var pairs []pair
	for i := range oldUnits {
		if oldUnits[i].bodyStart >= 0 && oldUnits[i].bodyEnd >= oldUnits[i].bodyStart &&
			newUnits[i].bodyStart >= 0 && newUnits[i].bodyEnd >= newUnits[i].bodyStart {
			pairs = append(pairs, pair{oi: i, o: oldUnits[i], n: newUnits[i]})
		}
	}
	sort.SliceStable(pairs, func(i, j int) bool { return pairs[i].o.bodyStart < pairs[j].o.bodyStart })
	mapper := &offsetMapper{spans: make([]bodySpanPair, 0, len(pairs))}
	prevNewEnd := -1
	for _, p := range pairs {
		if p.n.bodyStart < prevNewEnd {
			return nil, 0, false
		}
		prevNewEnd = p.n.bodyEnd
		mapper.spans = append(mapper.spans, bodySpanPair{
			oldStart: p.o.bodyStart, oldEnd: p.o.bodyEnd,
			newStart: p.n.bodyStart, newEnd: p.n.bodyEnd,
			changed: changed[p.oi],
		})
	}
	mapper.buildPrefix()

	// Run ModeAnalyze on a masked ObjectFile containing only the changed
	// units' bodies plus declarations/referenced procedure headers. Offsets and
	// line numbers stay identical to the real document so diagnostics need no
	// remapping.
	synDiags, err := runSyntheticAnalyze(input, np, newUnits, changed, cfg, ws)
	if err != nil {
		return nil, 0, false
	}
	synDiags = extractChangedUnitDiagnostics(synDiags, newUnits, changed, np.bomLen)

	// Recompute object-level rules from cached per-unit references.
	cal002 := []Diagnostic(nil)
	if cfg.IsRuleEnabled(config.RuleUnusedGlobalVar) {
		cal002 = computeUnusedGlobalAnalyze(np.obj, np.cs, newUnits, np.bomLen)
	}
	cal057 := []Diagnostic(nil)
	if cfg.IsRuleEnabled(config.RuleUnusedLocalProc) {
		cal057 = computeUnusedLocalProcAnalyze(np.obj, np.cs, newUnits, np.bomLen)
	}
	cal074 := []Diagnostic(nil)
	if cfg.IsRuleEnabled(config.RuleEmptyAction) {
		cal074 = computeEmptyActionAnalyze(np.obj, np.bomLen)
	}

	const groupCount = 51
	oldTriggerCount := countTriggerUnits(oldUnits)
	newTriggerCount := countTriggerUnits(newUnits)
	var oldByRank [groupCount][]placedDiag
	var oldCounts [groupCount]int
	for _, od := range c.diags {
		r := diagGroupRank(od)
		if r < 0 || r >= groupCount {
			return nil, 0, false
		}
		oldCounts[r]++
	}
	for r := 0; r < groupCount; r++ {
		if oldCounts[r] > 0 {
			oldByRank[r] = make([]placedDiag, 0, oldCounts[r])
		}
	}
	for _, od := range c.diags {
		rank := diagGroupRank(od)
		if od.Rule == config.RuleUnusedGlobalVar || od.Rule == config.RuleUnusedLocalProc || od.Rule == config.RuleEmptyAction {
			continue
		}
		unitIdx := unitIndexForDiagnostic(oldUnits, od, c.bomLen)
		if unitIdx >= 0 && changed[unitIdx] && isPerUnitBodyRule(od.Rule) {
			continue
		}
		mapped, ok := c.mapDiagnostic(od, mapper, np.obj)
		if !ok {
			return nil, 0, false
		}
		key := diagSortKey(rank, unitIdx, oldTriggerCount)
		oldByRank[rank] = append(oldByRank[rank], placedDiag{d: mapped, key: key})
	}
	var newByRank [groupCount][]placedDiag
	for _, sd := range synDiags {
		rank := diagGroupRank(sd)
		if rank < 0 || rank >= groupCount {
			return nil, 0, false
		}
		unitIdx := unitIndexForDiagnostic(newUnits, sd, np.bomLen)
		if unitIdx < 0 || !changed[unitIdx] {
			continue
		}
		key := diagSortKey(rank, unitIdx, newTriggerCount)
		newByRank[rank] = append(newByRank[rank], placedDiag{d: sd, key: key})
	}
	const (
		rankUnusedGlobal    = 7
		rankUnusedLocalProc = 31
		rankEmptyAction     = 43
	)
	// Replace object rule groups.
	oldByRank[rankUnusedGlobal] = nil
	oldByRank[rankUnusedLocalProc] = nil
	oldByRank[rankEmptyAction] = nil
	for _, d := range cal002 {
		oldByRank[rankUnusedGlobal] = append(oldByRank[rankUnusedGlobal], placedDiag{d: d, key: -1})
	}
	for _, d := range cal057 {
		oldByRank[rankUnusedLocalProc] = append(oldByRank[rankUnusedLocalProc], placedDiag{d: d, key: -1})
	}
	for _, d := range cal074 {
		oldByRank[rankEmptyAction] = append(oldByRank[rankEmptyAction], placedDiag{d: d, key: -1})
	}

	final := make([]Diagnostic, 0, len(c.diags)+len(synDiags)+len(cal002)+len(cal057)+len(cal074))
	for rank := 0; rank < groupCount; rank++ {
		oldBlock := oldByRank[rank]
		newBlock := newByRank[rank]
		if rank == rankUnusedGlobal || rank == rankUnusedLocalProc || rank == rankEmptyAction {
			for _, pd := range oldBlock {
				final = append(final, pd.d)
			}
			continue
		}
		if len(newBlock) == 0 {
			for _, pd := range oldBlock {
				final = append(final, pd.d)
			}
			continue
		}
		sort.SliceStable(oldBlock, func(i, j int) bool { return oldBlock[i].key < oldBlock[j].key })
		sort.SliceStable(newBlock, func(i, j int) bool { return newBlock[i].key < newBlock[j].key })
		i, j := 0, 0
		for i < len(oldBlock) || j < len(newBlock) {
			if j >= len(newBlock) || (i < len(oldBlock) && oldBlock[i].key <= newBlock[j].key) {
				final = append(final, oldBlock[i].d)
				i++
			} else {
				final = append(final, newBlock[j].d)
				j++
			}
		}
	}

	// Record metadata for syntax fast-path / tests.
	if changedCount == 1 && changedProcs == 1 && np.cs != nil && np.obj.Code != nil {
		for i := range newUnits {
			if changed[i] && newUnits[i].kind == cachedUnitProcedure {
				if newUnits[i].declIndex >= 0 && newUnits[i].declIndex < len(np.cs.Procedures) {
					proc := np.cs.Procedures[newUnits[i].declIndex]
					if proc != nil && proc.StartOffset >= 0 && proc.EndOffset <= len(np.obj.Code.Raw) && proc.EndOffset >= proc.StartOffset {
						singleProcRaw = np.obj.Code.Raw[proc.StartOffset:proc.EndOffset]
					}
				}
				break
			}
		}
	}
	if len(final) == 0 {
		final = nil
	}
	c.pendingFastInfo = FastPathInfo{
		Used:                   true,
		ChangedUnits:           changedCount,
		SingleChangedProcedure: changedCount == 1 && changedProcs == 1,
		ChangedProcedureRaw:    singleProcRaw,
	}
	c.pendingNewUnits = newUnits
	return &Result{
		Output:      input,
		Changed:     false,
		Diagnostics: final,
	}, changedCount, true
}

type placedDiag struct {
	d   Diagnostic
	key int
}

func countTriggerUnits(units []cachedUnit) int {
	n := 0
	for _, u := range units {
		if u.kind == cachedUnitTrigger {
			n++
		}
	}
	return n
}

func diagSortKey(rank, unitIdx, triggerCount int) int {
	if unitIdx >= 0 {
		return 2 * unitIdx
	}
	if rank == 21 { // format group emits the global VAR diagnostic after triggers and before procedures
		return 2*triggerCount - 1
	}
	return -1
}

func diagGroupRank(d Diagnostic) int {
	switch d.Rule {
	case config.RuleNumericIDUniqueness:
		return 0
	case config.RuleDuplicateName:
		return 1
	case config.RuleNoWith:
		return 2
	case config.RuleUnusedLocalVar:
		if d.MessageKey == i18n.MsgCAL001UnusedVarRemoved {
			return 3
		}
		return 22
	case config.RuleLocalTextConst:
		return 4
	case config.RuleHardcodedTextConst:
		return 5
	case config.RuleTextConstSuffix:
		return 6
	case config.RuleUnusedGlobalVar:
		return 7
	case config.RuleUnusedParam:
		return 8
	case config.RuleLocalVarSuffix, config.RuleParamSuffix:
		return 9
	case config.RuleTempPrefix:
		return 10
	case config.RuleLocalVarOrder:
		return 11
	case config.RuleIdentifierCasing:
		return 12
	case config.RuleCallParens:
		return 13
	case config.RuleRedundantParens:
		return 14
	case config.RuleRunTrigger:
		return 15
	case config.RuleStrSubstNo:
		return 16
	case config.RuleFieldCaption:
		return 17
	case config.RuleObjectID:
		return 18
	case config.RuleRecordAccess:
		if d.MessageKey == i18n.MsgCAL052CountFixed {
			return 19
		}
		return 27
	case config.RuleCommentedCode:
		return 20
	case config.RuleIndentation, config.RuleBeginPlacement, config.RuleSpacing, config.RuleKeywordCasing, config.RuleBlankLinesAndSemicols:
		if d.Rule == config.RuleIndentation && d.MessageKey == i18n.MsgCAL030LineExceedsLimit {
			return 24
		}
		return 21
	case config.RuleEventSignature:
		return 23
	case config.RuleStringPlaceholders:
		return 25
	case config.RuleCalcDateFormula:
		return 26
	case config.RuleSetRangeFilter:
		return 28
	case config.RuleOptionCaptionCount:
		return 29
	case config.RuleCommitComment:
		return 30
	case config.RuleUnusedLocalProc:
		return 31
	case config.RuleUnreachableCode:
		return 32
	case config.RuleStringTruncation:
		return 33
	case config.RuleCalcFieldsTarget:
		return 34
	case config.RuleTransferFields:
		return 35
	case config.RuleFlowFilterAssign:
		return 36
	case config.RuleRecordGetArgs:
		return 37
	case config.RuleFilterMask:
		return 38
	case config.RuleRelationLength:
		return 39
	case config.RuleFlowFieldAssign:
		return 40
	case config.RuleTempTrigger:
		return 41
	case config.RuleIsHandledReset:
		return 42
	case config.RuleEmptyAction:
		return 43
	case config.RuleEventContract:
		return 44
	case config.RuleUnresolvedIdent:
		return 45
	case config.RuleCallSignature:
		return 46
	case config.RuleTypeMismatch:
		return 47
	case config.RuleDeclIntegrity:
		return 48
	case config.RuleMetadataRefs:
		return 49
	case config.RuleSyntaxErrors:
		return 50
	default:
		return -1
	}
}

func isPerUnitBodyRule(rule string) bool {
	switch rule {
	case config.RuleUnusedLocalVar, config.RuleUnusedParam,
		config.RuleNoWith, config.RuleIdentifierCasing, config.RuleCallParens, config.RuleRedundantParens,
		config.RuleRunTrigger, config.RuleStrSubstNo, config.RuleFieldCaption, config.RuleObjectID,
		config.RuleIndentation, config.RuleBeginPlacement, config.RuleSpacing, config.RuleKeywordCasing,
		config.RuleBlankLinesAndSemicols, config.RuleCommentedCode, config.RuleStringPlaceholders,
		config.RuleCalcDateFormula, config.RuleRecordAccess, config.RuleSetRangeFilter,
		config.RuleCommitComment, config.RuleUnreachableCode, config.RuleStringTruncation,
		config.RuleCalcFieldsTarget, config.RuleTransferFields, config.RuleFlowFilterAssign,
		config.RuleRecordGetArgs, config.RuleFilterMask, config.RuleFlowFieldAssign,
		config.RuleTempTrigger, config.RuleIsHandledReset,
		config.RuleUnresolvedIdent, config.RuleCallSignature, config.RuleTypeMismatch,
		config.RuleSyntaxErrors:
		return true
	}
	return false
}

func unitIndexForDiagnostic(units []cachedUnit, d Diagnostic, bomLen int) int {
	s, e := d.Start, d.End
	hasRange := s >= 0 && e >= s
	if hasRange {
		s -= bomLen
		e -= bomLen
		for i := range units {
			u := &units[i]
			if s >= u.fullStart && e <= u.fullEnd {
				return i
			}
		}
	}
	if d.Line > 0 {
		for i := range units {
			u := &units[i]
			if d.Line >= u.fullStartLine && d.Line <= u.fullEndLine {
				return i
			}
		}
	}
	return -1
}

func (c *AnalyzeCache) mapDiagnostic(old Diagnostic, mapper *offsetMapper, newObj *objectfile.ObjectFile) (Diagnostic, bool) {
	d := old
	if d.Start >= 0 && d.End >= d.Start {
		s := d.Start - c.bomLen
		e := d.End - c.bomLen
		if s < 0 || e < s || e > len(c.objRaw) {
			return d, false
		}
		ns, ok := mapper.mapOffset(s)
		if !ok {
			return d, false
		}
		ne, ok := mapper.mapOffset(e)
		if !ok {
			return d, false
		}
		if ne < ns {
			ne = ns
		}
		d.Start = ns + c.bomLen
		d.End = ne + c.bomLen
		d.Line = newObj.LineOfOffset(ns)
		d.OriginalLine = d.Line
	} else {
		d.Start, d.End = -1, -1
		nl, ok := mapper.mapLine(c.lineIdx, d.Line, newObj)
		if !ok {
			return d, false
		}
		d.Line = nl
		d.OriginalLine = nl
	}
	if len(d.Fixes) > 0 {
		fixes := make([]Fix, len(d.Fixes))
		for fi := range d.Fixes {
			fx := &d.Fixes[fi]
			nf := Fix{Title: fx.Title, ManualOnly: fx.ManualOnly, Edits: make([]TextEdit, len(fx.Edits))}
			for ei := range fx.Edits {
				ed := fx.Edits[ei]
				if ed.Start >= 0 && ed.End >= ed.Start {
					s := ed.Start - c.bomLen
					e := ed.End - c.bomLen
					if s < 0 || e < s || e > len(c.objRaw) {
						return d, false
					}
					ns, ok := mapper.mapOffset(s)
					if !ok {
						return d, false
					}
					ne, ok := mapper.mapOffset(e)
					if !ok {
						return d, false
					}
					ed.Start = ns + c.bomLen
					ed.End = ne + c.bomLen
				}
				nf.Edits[ei] = ed
			}
			fixes[fi] = nf
		}
		d.Fixes = fixes
	}
	return d, true
}

func bodyMayLiftTextConst(body string) bool {
	if !strings.Contains(body, "'") {
		return false
	}
	for _, tok := range cal.Lex(body) {
		if tok.Kind != cal.TokString {
			continue
		}
		if literalWorthLifting(unquoteCALString(tok.Text)) {
			return true
		}
	}
	return false
}

func unitHasRiskyTempRecord(np *parsedAnalyzeInput, u *cachedUnit, localSuffix string) bool {
	var locals *cal.VarSection
	if u.kind == cachedUnitTrigger {
		if u.declIndex < 0 || u.declIndex >= len(np.obj.Triggers) {
			return false
		}
		td := np.obj.ParseTrigger(np.obj.Triggers[u.declIndex])
		locals = td.LocalVars
	} else if np.cs != nil && u.declIndex >= 0 && u.declIndex < len(np.cs.Procedures) {
		proc := np.cs.Procedures[u.declIndex]
		if proc != nil {
			locals = proc.LocalVars
		}
	}
	if locals == nil {
		return false
	}
	for _, lv := range locals.Decls {
		if lv != nil && isPlainRecordVar(lv) && lv.IsTemporary && !hasTempMarker(lv.Name, localSuffix) {
			return true
		}
	}
	return false
}

func runSyntheticAnalyze(input []byte, np *parsedAnalyzeInput, units []cachedUnit, changed []bool, cfg *config.Config, ws *objectfile.WorkspaceIndex) ([]Diagnostic, error) {
	obj := np.obj
	if obj.Code == nil {
		// Non-code body (trigger) edit: mask code if present is not possible;
		// still run on a filtered view with only changed triggers.
	}
	var maskedCode string
	if obj.Code != nil {
		raw := obj.Code.Raw
		buf := make([]byte, len(raw))
		for i := 0; i < len(raw); i++ {
			if raw[i] == '\r' || raw[i] == '\n' {
				buf[i] = raw[i]
			} else {
				buf[i] = ' '
			}
		}
		restore := func(s, e int) {
			if s < 0 {
				s = 0
			}
			if e > len(raw) {
				e = len(raw)
			}
			if e > s {
				copy(buf[s:e], raw[s:e])
			}
		}
		restoreGlobal := func() {
			if np.cs != nil && np.cs.GlobalVars != nil {
				restore(0, np.cs.GlobalVars.EndOffset)
			}
		}
		restoreGlobal()

		// Collect identifiers referenced by the changed units so procedure
		// stubs are present in object symbols and resolution.
		refNames := map[string]bool{}
		for i := range units {
			if !changed[i] {
				continue
			}
			for name := range units[i].allRefs {
				refNames[name] = true
			}
		}
		if np.cs != nil {
			for pi, proc := range np.cs.Procedures {
				if proc == nil {
					continue
				}
				isChanged := false
				for i := range units {
					if units[i].kind == cachedUnitProcedure && units[i].declIndex == pi {
						isChanged = changed[i]
						break
					}
				}
				if isChanged {
					restore(proc.StartOffset, proc.EndOffset)
					continue
				}
				if refNames[strings.ToLower(proc.Name)] {
					restore(proc.StartOffset, proc.HeaderEnd)
				}
			}
		}
		maskedCode = string(buf)
	}

	// Filter triggers to changed triggers only.
	var changedTriggers []objectfile.TriggerBlock
	for i := range units {
		if !changed[i] || units[i].kind != cachedUnitTrigger {
			continue
		}
		ti := units[i].declIndex
		if ti >= 0 && ti < len(obj.Triggers) {
			changedTriggers = append(changedTriggers, obj.Triggers[ti])
		}
	}
	if len(changedTriggers) == 0 {
		changedTriggers = nil
	}

	syn := &objectfile.ObjectFile{
		Raw:           obj.Raw,
		LineEnding:    obj.LineEnding,
		HadBOM:        obj.HadBOM,
		ObjectType:    obj.ObjectType,
		ObjectID:      obj.ObjectID,
		ObjectIDStart: obj.ObjectIDStart,
		ObjectIDEnd:   obj.ObjectIDEnd,
		ObjectName:    obj.ObjectName,
		ObjectSubtype: obj.ObjectSubtype,
		SourceTable:   obj.SourceTable,
		Sections:      obj.Sections,
		Triggers:      changedTriggers,
		TableFields:   obj.TableFields,
		PrimaryKey:    obj.PrimaryKey,
		DataItems:     obj.DataItems,
		ElementIDs:    obj.ElementIDs,
		ExternalRefs:  obj.ExternalRefs,
		HasRDLData:    obj.HasRDLData,
	}
	if obj.Code != nil {
		syn.Code = &objectfile.CodeBlock{
			StartOffset: obj.Code.StartOffset,
			EndOffset:   obj.Code.EndOffset,
			Raw:         maskedCode,
		}
	}
	synCfg := syntheticAnalyzeConfig(cfg)
	res, err := processAnalyzeParsed(input, syn, np.bomLen, synCfg, ws, diffscope.FullFileScope(), nil)
	if err != nil {
		return nil, err
	}
	return res.Diagnostics, nil
}

func syntheticAnalyzeConfig(cfg *config.Config) *config.Config {
	cp := *cfg
	cp.Rules = make(map[string]config.RuleConfig, len(cfg.Rules))
	for k, v := range cfg.Rules {
		cp.Rules[k] = v
	}
	off := false
	for _, code := range []string{
		config.RuleUnusedGlobalVar,
		config.RuleLocalTextConst,
		config.RuleHardcodedTextConst,
		config.RuleLocalVarSuffix,
		config.RuleParamSuffix,
		config.RuleTempPrefix,
		config.RuleTextConstSuffix,
		config.RuleLocalVarOrder,
		config.RuleNumericIDUniqueness,
		config.RuleDuplicateName,
		config.RuleEventSignature,
		config.RuleUnusedLocalProc,
		config.RuleOptionCaptionCount,
		config.RuleRelationLength,
		config.RuleEmptyAction,
		config.RuleEventContract,
		config.RuleDeclIntegrity,
		config.RuleMetadataRefs,
	} {
		rc := cp.Rules[code]
		rc.Enabled = &off
		cp.Rules[code] = rc
	}
	return &cp
}

func extractChangedUnitDiagnostics(diags []Diagnostic, units []cachedUnit, changed []bool, bomLen int) []Diagnostic {
	var out []Diagnostic
	for _, d := range diags {
		if !isPerUnitBodyRule(d.Rule) {
			// Object-level / preserved rules are either disabled in the
			// synthetic config or kept from cache; only CAL002/CAL057/CAL006
			// belong to separate groups.
			continue
		}
		idx := unitIndexForDiagnostic(units, d, bomLen)
		if idx >= 0 && changed[idx] {
			out = append(out, d)
		}
	}
	return out
}

func computeUnusedGlobalAnalyze(obj *objectfile.ObjectFile, cs *cal.CodeSection, units []cachedUnit, bomLen int) []Diagnostic {
	if obj == nil || obj.Code == nil || cs == nil {
		return nil
	}
	if cs.GlobalVars == nil || len(cs.GlobalVars.Decls) == 0 {
		return nil
	}
	used := make(map[string]bool)
	for k := range obj.ExternalRefs {
		used[k] = true
	}
	trigCount := len(obj.Triggers)
	if trigCount > len(units) {
		trigCount = len(units)
	}
	for i := 0; i < trigCount; i++ {
		u := &units[i]
		if u.kind != cachedUnitTrigger {
			continue
		}
		for name := range u.unqualified {
			if !u.shadow[name] {
				used[name] = true
			}
		}
	}
	for pi, proc := range cs.Procedures {
		if proc == nil {
			continue
		}
		if proc.IsEvent {
			for k := range semantic.UnqualifiedRefs(proc.RawName) {
				used[k] = true
			}
		}
		if proc.BodyStart < 0 || proc.BodyEnd <= proc.BodyStart {
			continue
		}
		ui := trigCount + pi
		if ui < 0 || ui >= len(units) {
			continue
		}
		u := &units[ui]
		for name := range u.unqualified {
			if !u.shadow[name] {
				used[name] = true
			}
		}
	}
	for _, gv := range cs.GlobalVars.Decls {
		if gv != nil && (gv.IsWithEvents || gv.IsInDataSet) {
			used[strings.ToLower(gv.Name)] = true
		}
	}
	edits, diags := removeUnusedVars(obj.Code.Raw, cs.GlobalVars, used, nil, false, 4, obj.LineEnding, obj, obj.Code.StartOffset, config.RuleUnusedGlobalVar)
	if len(edits) == 0 {
		return normalizeAnalyzeDiagnostics(diags, bomLen)
	}
	if len(edits) == 1 && edits[0].start == cs.GlobalVars.StartOffset {
		start, end := edits[0].start, edits[0].end
		raw := obj.Code.Raw
		prefix := raw[:start]
		k1 := 0
		for k1 < len(prefix) && (prefix[k1] == '\r' || prefix[k1] == '\n') {
			k1++
		}
		if k1 == len(prefix) {
			suffix := raw[end:]
			k2 := 0
			for k2 < len(suffix) && (suffix[k2] == '\r' || suffix[k2] == '\n') {
				k2++
			}
			edits = []textEdit{{start: 0, end: end + k2, newText: ""}}
		} else if k1 > 0 {
			edits = []textEdit{{start: 0, end: k1, newText: ""}, edits[0]}
		}
	}
	attachVarRemovalFixes(diags, edits, obj.Code.StartOffset, "Remove unused global variable")
	return normalizeAnalyzeDiagnostics(diags, bomLen)
}

// computeEmptyActionAnalyze recomputes CAL074 for the whole document. Its
// diagnostics span the entire ACTIONS entry, which is wider than the OnAction
// trigger that decides the finding, so they cannot be attributed to a cached
// unit. Non-Page objects return immediately.
func computeEmptyActionAnalyze(obj *objectfile.ObjectFile, bomLen int) []Diagnostic {
	return normalizeAnalyzeDiagnostics(runEmptyActionCheck(obj, diffscope.FullFileScope()), bomLen)
}

func computeUnusedLocalProcAnalyze(obj *objectfile.ObjectFile, cs *cal.CodeSection, units []cachedUnit, bomLen int) []Diagnostic {
	if obj == nil || obj.Code == nil || cs == nil || len(cs.Procedures) == 0 {
		return nil
	}
	objRefs := make(map[string]bool, len(obj.ExternalRefs))
	for k := range obj.ExternalRefs {
		objRefs[k] = true
	}
	trigCount := 0
	for i := range units {
		if units[i].kind != cachedUnitTrigger {
			continue
		}
		trigCount++
		for k := range units[i].allRefs {
			objRefs[k] = true
		}
	}
	procRefs := make([]map[string]bool, len(cs.Procedures))
	for i := range cs.Procedures {
		ui := trigCount + i
		if ui < len(units) && units[ui].allRefs != nil {
			procRefs[i] = units[ui].allRefs
		}
	}
	var diags []Diagnostic
	for i, proc := range cs.Procedures {
		if proc == nil || !proc.IsLocal || proc.Name == "" {
			continue
		}
		if proc.IsEvent || proc.IsEventPublisher() || proc.IsEventSubscriber() ||
			proc.HasHandlerOrTestAttribute() || cal.IsSystemTriggerName(proc.Name) {
			continue
		}
		lower := strings.ToLower(proc.Name)
		if objRefs[lower] {
			continue
		}
		referenced := false
		for j := range procRefs {
			if j != i && procRefs[j][lower] {
				referenced = true
				break
			}
		}
		if referenced {
			continue
		}
		line := obj.LineOfOffset(obj.Code.StartOffset + proc.NameStart)
		diags = append(diags, newDiag(config.RuleUnusedLocalProc, SeverityWarning, line, false,
			i18n.MsgCAL057UnusedLocalProc, proc.Name).
			withSpan(obj.Code.StartOffset+proc.NameStart, obj.Code.StartOffset+proc.NameEnd))
	}
	return normalizeAnalyzeDiagnostics(diags, bomLen)
}

func normalizeAnalyzeDiagnostics(ds []Diagnostic, bomLen int) []Diagnostic {
	if len(ds) == 0 {
		return nil
	}
	out := make([]Diagnostic, 0, len(ds))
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
		if len(d.Fixes) > 0 {
			fixes := make([]Fix, len(d.Fixes))
			for fi := range d.Fixes {
				fx := &d.Fixes[fi]
				nf := Fix{Title: fx.Title, ManualOnly: fx.ManualOnly, Edits: make([]TextEdit, len(fx.Edits))}
				for ei := range fx.Edits {
					ed := fx.Edits[ei]
					if ed.Start >= 0 && ed.End >= ed.Start {
						ed.Start += bomLen
						ed.End += bomLen
					}
					nf.Edits[ei] = ed
				}
				fixes[fi] = nf
			}
			d.Fixes = fixes
		}
		out = append(out, d)
	}
	return out
}

func cloneDiagnostics(ds []Diagnostic) []Diagnostic {
	if ds == nil {
		return nil
	}
	out := make([]Diagnostic, len(ds))
	for i := range ds {
		d := ds[i]
		if d.Fixes != nil {
			fixes := make([]Fix, len(d.Fixes))
			for fi := range d.Fixes {
				fx := d.Fixes[fi]
				edits := make([]TextEdit, len(fx.Edits))
				copy(edits, fx.Edits)
				fixes[fi] = Fix{Title: fx.Title, ManualOnly: fx.ManualOnly, Edits: edits}
			}
			d.Fixes = fixes
		}
		out[i] = d
	}
	return out
}

// commitFastPathLocked stores the new state after tryFastPathLocked returned
// ok=true. The cache mutex is held by the caller.
func (c *AnalyzeCache) commitFastPathLocked(input []byte, np *parsedAnalyzeInput, meta *unitMeta, cfgHash [32]byte, schemaVersion uint64, ws *objectfile.WorkspaceIndex, res *Result, changedCount int) {
	c.hasState = true
	c.cfgHash = cfgHash
	c.schemaVersion = schemaVersion
	c.ws = ws
	c.bomLen = np.bomLen
	c.skeletonHash = meta.skeletonHash
	c.objRaw = np.obj.Raw
	c.lineIdx = textpos.NewLineIndex(np.obj.Raw)
	c.units = c.pendingNewUnits
	// res.Diagnostics was built fresh for this call; the cache and the returned
	// Result can share the read-only slice (mapDiagnostic never mutates cached
	// diagnostics in place).
	c.diags = res.Diagnostics
	c.stats.FastPathHits++
	c.stats.UnitAnalyses += changedCount
	if n := len(c.units) - changedCount; n > 0 {
		c.stats.UnitsReused += n
	}
	c.lastFastPath = c.pendingFastInfo
	c.pendingNewUnits = nil
	c.pendingFastInfo = FastPathInfo{}
}
