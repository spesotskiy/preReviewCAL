package rules

import (
	"prereviewcal/internal/cal"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/objectfile"
	"prereviewcal/internal/semantic"
)

// unitKind identifies the unit collection a cached unit index belongs to.
type unitKind uint8

const (
	unitTrigger unitKind = iota
	unitProcedure
)

// unitData holds per-object, per-unit derived state. It is valid only while
// unitBodyCache.unitObj equals the object it was built for: identical body
// text in two units shares tokens (keyed by text) but never shares scope or
// WITH bindings, because those depend on the unit's declarations.
type unitData struct {
	tokens    []cal.Token
	tokensSet bool

	scope *localScope

	withSet    bool
	withWS     *objectfile.WorkspaceIndex
	withCtx    []*withRecordContext
	semWithCtx []*semantic.WithRecordContext
}

// unitBodyCache is a per-Process* shared cache of token streams, object
// symbols, per-unit local scopes/WITH bindings and record body analyses.
//
// Token slices are keyed by body text content, so in ModeFix a parse of a
// modified buffer automatically reuses the tokens of every unchanged unit.
// Slices returned from this cache are read-only: callers must never mutate a
// token or reorder the slice in place.
//
// The cache is owned by a single passContext and is not safe for concurrent
// use. When a rule is called directly (nil cache) it falls back to cal.Lex and
// uncached scope construction, preserving the pre-cache behavior.
type unitBodyCache struct {
	ctx *passContext

	tokensByText map[string][]cal.Token

	// Bound to the current ObjectFile (reset when the parsed object changes).
	unitObj     *objectfile.ObjectFile
	codeSection *cal.CodeSection
	osym        *objectSymbols
	triggerData []unitData
	procData    []unitData

	// Cached record body analysis for one (obj, ws, fs) tuple. Bound to the
	// current object via unitObj.
	bodiesObj *objectfile.ObjectFile
	bodiesWS  *objectfile.WorkspaceIndex
	bodiesFS  *diffscope.FileScope
	bodiesSet bool
	bodies    recordBodyCache

	hits   int
	misses int
}

func newUnitBodyCache(ctx *passContext) *unitBodyCache {
	return &unitBodyCache{ctx: ctx}
}

func (c *unitBodyCache) noteHit() {
	if c == nil {
		return
	}
	c.hits++
	if c.ctx != nil && c.ctx.profile != nil && c.ctx.curPass != nil {
		c.ctx.curPass.CacheHits++
	}
}

func (c *unitBodyCache) noteMiss() {
	if c == nil {
		return
	}
	c.misses++
	if c.ctx != nil && c.ctx.profile != nil && c.ctx.curPass != nil {
		c.ctx.curPass.CacheMisses++
	}
}

// noteRecordBodiesReused records the reuse of n cached record body analyses
// (called by passContext.ensureBodiesFor between passes).
func (c *unitBodyCache) noteRecordBodiesReused(n int) {
	if c == nil {
		return
	}
	if n <= 0 {
		return
	}
	c.hits += n
	if c.ctx != nil && c.ctx.profile != nil && c.ctx.curPass != nil {
		c.ctx.curPass.CacheHits += n
	}
}

func (c *unitBodyCache) bindObj(obj *objectfile.ObjectFile) {
	if c == nil || c.unitObj == obj {
		return
	}
	c.unitObj = obj
	c.codeSection = nil
	c.osym = nil
	c.triggerData = nil
	c.procData = nil
	c.bodiesObj = nil
	c.bodiesWS = nil
	c.bodiesFS = nil
	c.bodiesSet = false
	c.bodies = nil
	if obj != nil && obj.Code != nil {
		c.codeSection = obj.CodeSection()
	}
}

func (c *unitBodyCache) unitDataFor(obj *objectfile.ObjectFile, kind unitKind, index int) *unitData {
	if c == nil {
		return nil
	}
	c.bindObj(obj)
	if kind == unitTrigger {
		if obj == nil || index < 0 || index >= len(obj.Triggers) {
			return nil
		}
		if c.triggerData == nil {
			c.triggerData = make([]unitData, len(obj.Triggers))
		}
		return &c.triggerData[index]
	}
	if c.procData == nil {
		n := 0
		if c.codeSection != nil {
			n = len(c.codeSection.Procedures)
		}
		if index < 0 || index >= n {
			return nil
		}
		c.procData = make([]unitData, n)
	}
	if index < 0 || index >= len(c.procData) {
		return nil
	}
	return &c.procData[index]
}

// lookupTokens fetches tokens for text without updating counters.
func (c *unitBodyCache) lookupTokens(text string) ([]cal.Token, bool) {
	if c.tokensByText == nil {
		c.tokensByText = make(map[string][]cal.Token, 32)
	}
	if toks, ok := c.tokensByText[text]; ok {
		return toks, true
	}
	toks := cal.Lex(text)
	c.tokensByText[text] = toks
	return toks, false
}

// tokensFor returns the read-only token stream for an arbitrary source slice.
func (c *unitBodyCache) tokensFor(text string) []cal.Token {
	if c == nil {
		return cal.Lex(text)
	}
	toks, hit := c.lookupTokens(text)
	if hit {
		c.noteHit()
	} else {
		c.noteMiss()
	}
	return toks
}

// tokensForUnit returns the token stream for a unit's canonical body slice,
// caching the per-unit lookup as well as the text-keyed token slice.
func (c *unitBodyCache) tokensForUnit(obj *objectfile.ObjectFile, kind unitKind, index int, body string) []cal.Token {
	if c == nil {
		return cal.Lex(body)
	}
	if d := c.unitDataFor(obj, kind, index); d != nil {
		if d.tokensSet {
			c.noteHit()
			return d.tokens
		}
		toks, hit := c.lookupTokens(body)
		d.tokens = toks
		d.tokensSet = true
		if hit {
			c.noteHit()
		} else {
			c.noteMiss()
		}
		return toks
	}
	return c.tokensFor(body)
}

// symbolsFor returns the shared object symbols for obj.
func (c *unitBodyCache) symbolsFor(obj *objectfile.ObjectFile, cs *cal.CodeSection) *objectSymbols {
	if c == nil {
		return buildObjectSymbols(obj, cs)
	}
	c.bindObj(obj)
	if c.osym != nil {
		c.noteHit()
		return c.osym
	}
	c.osym = buildObjectSymbols(obj, cs)
	c.noteMiss()
	return c.osym
}

// scopeForUnit returns the cached local scope for the unit at index. Scopes
// are keyed by (obj, kind, index), never by body text, so two units with
// identical bodies but different declarations keep separate scopes.
func (c *unitBodyCache) scopeForUnit(obj *objectfile.ObjectFile, kind unitKind, index int, params []*cal.VarDecl, retVar *cal.VarDecl, locals *cal.VarSection, osym *objectSymbols) *localScope {
	if c == nil {
		return buildLocalScope(params, retVar, locals, osym)
	}
	if d := c.unitDataFor(obj, kind, index); d != nil {
		if d.scope != nil {
			c.noteHit()
			return d.scope
		}
		d.scope = buildLocalScope(params, retVar, locals, osym)
		c.noteMiss()
		return d.scope
	}
	return buildLocalScope(params, retVar, locals, osym)
}

// withContextsForUnit returns both the legacy adapted WITH contexts and the
// semantic ones for a unit. The two views are computed together and shared
// across rules and record body analyses within the same object parse.
func (c *unitBodyCache) withContextsForUnit(obj *objectfile.ObjectFile, kind unitKind, index int, tokens []cal.Token, ws *objectfile.WorkspaceIndex, scope *localScope, osym *objectSymbols) ([]*withRecordContext, []*semantic.WithRecordContext) {
	if c == nil {
		var core *semantic.Scope
		if scope != nil {
			core = scope.ensureCore()
		}
		coreWiths := semantic.LexicalWithContexts(tokens, obj, ws, core, osym.semanticSymbols())
		return adaptWithContexts(coreWiths), coreWiths
	}
	if d := c.unitDataFor(obj, kind, index); d != nil {
		if d.withSet && d.withWS == ws {
			c.noteHit()
			return d.withCtx, d.semWithCtx
		}
		var core *semantic.Scope
		if scope != nil {
			core = scope.ensureCore()
		}
		coreWiths := semantic.LexicalWithContexts(tokens, obj, ws, core, osym.semanticSymbols())
		d.semWithCtx = coreWiths
		d.withCtx = adaptWithContexts(coreWiths)
		d.withWS = ws
		d.withSet = true
		c.noteMiss()
		return d.withCtx, d.semWithCtx
	}
	var core *semantic.Scope
	if scope != nil {
		core = scope.ensureCore()
	}
	coreWiths := semantic.LexicalWithContexts(tokens, obj, ws, core, osym.semanticSymbols())
	return adaptWithContexts(coreWiths), coreWiths
}

// triggerBodySpan computes the canonical body slice offsets relative to
// tr.Raw, matching the slice used by the record body cache: the BEGIN line's
// start offset when local VAR declarations precede an embedded trigger body.
func triggerBodySpan(tr objectfile.TriggerBlock, td *cal.TriggerDecl) (int, int) {
	if td == nil || td.BodyStart < 0 || td.BodyEnd <= td.BodyStart {
		return -1, -1
	}
	start := td.BodyStart
	if td.LocalVars != nil {
		if ls := lineStartPos(tr.Raw, start); ls >= td.LocalVars.EndOffset {
			start = ls
		}
	}
	return start, td.BodyEnd
}

// procBodySpan computes the canonical body slice offsets relative to raw:
// the line start of proc.BodyStart through proc.BodyEnd.
func procBodySpan(raw string, proc *cal.ProcDecl) (int, int) {
	if proc == nil || proc.BodyStart < 0 || proc.BodyEnd <= proc.BodyStart {
		return -1, -1
	}
	return lineStartPos(raw, proc.BodyStart), proc.BodyEnd
}
