package rules

import (
	"bytes"
	"strings"
	"time"

	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/objectfile"
	"prereviewcal/internal/semantic"
	"prereviewcal/internal/uniqueness"
)

// passKind distinguishes passes that may rewrite the buffer (in ModeFix) from
// read-only checks.
type passKind uint8

const (
	passTransform passKind = iota
	passCheck
)

// passNeeds is a bitmask of inputs a pass requires. The executor currently
// resolves these lazily; the flags document and validate pass dependencies.
type passNeeds uint32

const (
	needObj passNeeds = 1 << iota
	needCodeSection
	needVarUses
	needRecordBodies
	needSemantic
	needCST
)

// incrementalPolicy describes how AnalyzeCache treats diagnostics produced by
// a pass when only unit bodies changed.
type incrementalPolicy uint8

const (
	// incPerUnit diagnostics are suppressed/replaced for changed units and
	// recomputed by the masked synthetic analysis on unchanged skeleton.
	incPerUnit incrementalPolicy = iota
	// incObjectRecompute diagnostics are recomputed at object level after the
	// synthetic per-unit analysis (CAL002, CAL057, CAL074).
	incObjectRecompute
	// incPreserveCached diagnostics are preserved/mapped from the cache; the
	// pass is disabled in the synthetic unit analysis.
	incPreserveCached
)

// lineMapperKind selects how a transforming pass remaps line numbers and
// diagnostic spans after applying its edits.
type lineMapperKind uint8

const (
	// lineMapperStandard applies objectfile.SpanEdits through ApplyEdits and
	// remapLines.
	lineMapperStandard lineMapperKind = iota
	// lineMapperWithBody is the CAL005 strategy: edits carry per-line origins
	// and are applied through applyWithEdits in with_linemap.go.
	lineMapperWithBody
)

// diagGroup describes one diagnostic ordering slot contributed by a pass in
// ModeAnalyze output order. Empty Rules means every RuleID of the pass;
// MessageKey refines the match to diagnostics carrying that catalog key.
type diagGroup struct {
	Rules      []string
	MessageKey string
}

type passFunc func(ctx *passContext) error

// passSpec is one entry of the declarative pipeline table.
type passSpec struct {
	// Name is a unique, stable pass identifier (also reported in profiles).
	Name string
	// RuleIDs lists every config rule code executed by this pass.
	RuleIDs []string
	// Kind classifies the pass as transforming or read-only.
	Kind passKind
	// Needs is the dependency bitmask for the pass.
	Needs passNeeds
	// LineMapper selects the edit/line-map application strategy (ModeFix).
	LineMapper lineMapperKind
	// PerUnitBody is deliberately independent of RuleMeta.Scope: it marks
	// passes whose AnalyzeCache fast-path diagnostics are local to a unit body
	// and can be replaced per changed unit (e.g. CAL012/CAL080 are ScopeObject/
	// ScopeWorkspace but still per-unit here, while CAL074 is object-level).
	PerUnitBody bool
	// Incremental selects the AnalyzeCache update policy.
	Incremental incrementalPolicy
	// DiagGroups explicitly describes diagnostic rank slots when a pass needs
	// custom slots (key-specific splits or multiple slots). nil means one slot
	// covering all RuleIDs; a non-nil empty slice means the pass contributes no
	// slot (its diagnostics share a later pass's rank, e.g. CAL051 fix).
	DiagGroups []diagGroup
	// Enabled overrides default "any RuleID enabled" gating when a pass has
	// extra configuration requirements.
	Enabled func(cfg *config.Config) bool
	// RunFix executes the pass in ModeFix.
	RunFix passFunc
	// RunAnalyze executes the pass in ModeAnalyze. nil skips the pass in
	// ModeAnalyze (e.g. the ModeFix-only CAL051 fix stage).
	RunAnalyze passFunc
}

// PassProfile reports metrics for one pipeline pass. It is populated only
// when ProcessOptions.CollectProfile is true.
type PassProfile struct {
	Name        string        `json:"name"`
	RuleIDs     []string      `json:"ruleIds"`
	Duration    time.Duration `json:"durationNs"`
	Calls       int           `json:"calls"`
	Reparses    int           `json:"reparses"`
	Diagnostics int           `json:"diagnostics"`
	Edits       int           `json:"edits"`
	CacheHits   int           `json:"cacheHits"`
	CacheMisses int           `json:"cacheMisses"`
}

// PipelineProfile reports per-pass metrics for one Process call.
type PipelineProfile struct {
	Mode         ProcessMode   `json:"mode"`
	Total        time.Duration `json:"totalNs"`
	InitialParse time.Duration `json:"initialParseNs"`
	Reparses     int           `json:"reparses"`
	Passes       []PassProfile `json:"passes"`
}

// pipelinePasses is the single declarative source of truth for the rule
// pipeline order, pass metadata, AnalyzeCache incremental policies and
// diagnostic group ordering. Both ModeFix and ModeAnalyze iterate this table
// through runPipelinePasses.
var pipelinePasses = []passSpec{
	{
		Name: "CAL040", RuleIDs: []string{config.RuleNumericIDUniqueness},
		Kind: passTransform, Needs: needObj | needCodeSection,
		Incremental: incPreserveCached,
		RunFix: func(c *passContext) error {
			return c.fixSpanPass(func(obj *objectfile.ObjectFile) ([]objectfile.SpanEdit, []Diagnostic) {
				return runCAL040Rule(obj, c.cfg, c.fscope, c.renum)
			})
		},
		RunAnalyze: func(c *passContext) error {
			_, d := runCAL040Rule(c.obj, c.cfg, c.fscope, c.renum)
			c.appendAnalyzeDiags(d)
			return nil
		},
	},
	{
		Name: "CAL041", RuleIDs: []string{config.RuleDuplicateName},
		Kind: passTransform, Needs: needObj | needCodeSection,
		Incremental: incPreserveCached,
		RunFix: func(c *passContext) error {
			return c.fixSpanPass(func(obj *objectfile.ObjectFile) ([]objectfile.SpanEdit, []Diagnostic) {
				return runDuplicateNameRule(obj, c.cfg, c.fscope)
			})
		},
		RunAnalyze: func(c *passContext) error {
			_, d := runDuplicateNameRule(c.obj, c.cfg, c.fscope)
			c.appendAnalyzeDiags(d)
			return nil
		},
	},
	{
		Name: "CAL005", RuleIDs: []string{config.RuleNoWith},
		Kind: passTransform, Needs: needObj | needCodeSection,
		LineMapper:  lineMapperWithBody,
		PerUnitBody: true, Incremental: incPerUnit,
		RunFix: func(c *passContext) error {
			return c.fixWithBodyPass(func(obj *objectfile.ObjectFile) ([]withBodyEdit, []Diagnostic) {
				return runNoWithRule(obj, c.cfg, c.ws, c.fscope)
			})
		},
		RunAnalyze: func(c *passContext) error {
			_, d := runNoWithRule(c.obj, c.cfg, c.ws, c.fscope)
			c.appendAnalyzeDiags(d)
			return nil
		},
	},
	{
		Name: "CAL001", RuleIDs: []string{config.RuleUnusedLocalVar},
		Kind: passTransform, Needs: needObj | needCodeSection | needVarUses,
		PerUnitBody: true, Incremental: incPerUnit,
		DiagGroups: []diagGroup{{
			Rules:      []string{config.RuleUnusedLocalVar},
			MessageKey: i18n.MsgCAL001UnusedVarRemoved,
		}},
		RunFix: func(c *passContext) error {
			return c.fixSpanPass(func(obj *objectfile.ObjectFile) ([]objectfile.SpanEdit, []Diagnostic) {
				return runUnusedLocalVarRule(obj, c.cfg, c.fscope)
			})
		},
		RunAnalyze: func(c *passContext) error {
			c.appendAnalyzeDiags(runUnusedLocalVarRuleAnalyze(c.obj, c.variableUses(), c.fscope))
			return nil
		},
	},
	{
		Name: "CAL004", RuleIDs: []string{config.RuleLocalTextConst},
		Kind: passTransform, Needs: needObj | needCodeSection,
		Incremental: incPreserveCached,
		RunFix: func(c *passContext) error {
			return c.fixSpanPass(func(obj *objectfile.ObjectFile) ([]objectfile.SpanEdit, []Diagnostic) {
				return runLocalTextConstRule(obj, c.cfg, c.fscope)
			})
		},
		RunAnalyze: func(c *passContext) error {
			_, d := runLocalTextConstRule(c.obj, c.cfg, c.fscope)
			c.appendAnalyzeDiags(d)
			return nil
		},
	},
	{
		Name: "CAL006", RuleIDs: []string{config.RuleHardcodedTextConst},
		Kind: passTransform, Needs: needObj | needCodeSection,
		Incremental: incPreserveCached,
		RunFix: func(c *passContext) error {
			return c.fixSpanPass(func(obj *objectfile.ObjectFile) ([]objectfile.SpanEdit, []Diagnostic) {
				return runHardcodedTextConstRuleWithCache(obj, c.cfg, c.fscope, c.cacheForPass())
			})
		},
		RunAnalyze: func(c *passContext) error {
			_, d := runHardcodedTextConstRuleWithCache(c.obj, c.cfg, c.fscope, c.cacheForPass())
			c.appendAnalyzeDiags(d)
			return nil
		},
	},
	{
		Name: "CAL014", RuleIDs: []string{config.RuleTextConstSuffix},
		Kind: passTransform, Needs: needObj | needCodeSection,
		Incremental: incPreserveCached,
		RunFix: func(c *passContext) error {
			return c.fixSpanPass(func(obj *objectfile.ObjectFile) ([]objectfile.SpanEdit, []Diagnostic) {
				return runTextConstSuffixRuleModeWithCache(obj, c.cfg, c.ws, c.fscope, c.lineMap, false, c.cacheForPass())
			})
		},
		RunAnalyze: func(c *passContext) error {
			_, d := runTextConstSuffixRuleModeWithCache(c.obj, c.cfg, c.ws, c.fscope, nil, true, c.cacheForPass())
			c.appendAnalyzeDiags(d)
			return nil
		},
	},
	{
		Name: "CAL002", RuleIDs: []string{config.RuleUnusedGlobalVar},
		Kind: passTransform, Needs: needObj | needCodeSection | needVarUses,
		Incremental: incObjectRecompute,
		RunFix: func(c *passContext) error {
			return c.fixSpanPass(func(obj *objectfile.ObjectFile) ([]objectfile.SpanEdit, []Diagnostic) {
				return runUnusedGlobalVarRule(obj, c.cfg)
			})
		},
		RunAnalyze: func(c *passContext) error {
			c.appendAnalyzeDiags(runUnusedGlobalVarRuleAnalyze(c.obj, c.variableUses()))
			return nil
		},
	},
	{
		Name: "CAL003", RuleIDs: []string{config.RuleUnusedParam},
		Kind: passCheck, Needs: needObj | needCodeSection,
		PerUnitBody: true, Incremental: incPerUnit,
		RunFix: func(c *passContext) error {
			return c.fixCheckPass(func(obj *objectfile.ObjectFile) []Diagnostic {
				_, d := runUnusedParamRule(obj, c.cfg, c.fscope)
				return d
			})
		},
		RunAnalyze: func(c *passContext) error {
			_, d := runUnusedParamRule(c.obj, c.cfg, c.fscope)
			c.appendAnalyzeDiags(d)
			return nil
		},
	},
	{
		Name:    "CAL010-CAL011",
		RuleIDs: []string{config.RuleLocalVarSuffix, config.RuleParamSuffix},
		Kind:    passTransform, Needs: needObj | needCodeSection,
		Incremental: incPreserveCached,
		RunFix: func(c *passContext) error {
			return c.fixSpanPass(func(obj *objectfile.ObjectFile) ([]objectfile.SpanEdit, []Diagnostic) {
				return runSuffixRulesWithCache(obj, c.cfg, c.fscope, c.cacheForPass())
			})
		},
		RunAnalyze: func(c *passContext) error {
			_, d := runSuffixRulesWithCache(c.obj, c.cfg, c.fscope, c.cacheForPass())
			c.appendAnalyzeDiags(d)
			return nil
		},
	},
	{
		Name: "CAL013", RuleIDs: []string{config.RuleTempPrefix},
		Kind: passTransform, Needs: needObj | needCodeSection,
		Incremental: incPreserveCached,
		RunFix: func(c *passContext) error {
			return c.fixSpanPass(func(obj *objectfile.ObjectFile) ([]objectfile.SpanEdit, []Diagnostic) {
				return runTempPrefixRuleModeWithCache(obj, c.cfg, c.ws, c.fscope, false, c.cacheForPass())
			})
		},
		RunAnalyze: func(c *passContext) error {
			c.appendAnalyzeDiags(runTempPrefixRuleAnalyzeWithCache(c.obj, c.cfg, c.ws, c.fscope, c.cacheForPass()))
			return nil
		},
	},
	{
		Name: "CAL015", RuleIDs: []string{config.RuleLocalVarOrder},
		Kind: passTransform, Needs: needObj | needCodeSection,
		Incremental: incPreserveCached,
		RunFix: func(c *passContext) error {
			autoFix := c.cfg.AutoFixEnabled(config.RuleLocalVarOrder)
			return c.fixSpanPass(func(obj *objectfile.ObjectFile) ([]objectfile.SpanEdit, []Diagnostic) {
				return runLocalVarOrderRuleWithCache(obj, c.cfg, c.fscope, autoFix, c.cacheForPass())
			})
		},
		RunAnalyze: func(c *passContext) error {
			c.appendAnalyzeDiags(runLocalVarOrderRuleAnalyzeWithCache(c.obj, c.cfg, c.fscope, c.cacheForPass()))
			return nil
		},
	},
	{
		Name: "CAL012", RuleIDs: []string{config.RuleIdentifierCasing},
		Kind: passTransform, Needs: needObj | needCodeSection,
		PerUnitBody: true, Incremental: incPerUnit,
		RunFix: func(c *passContext) error {
			return c.fixSpanPass(func(obj *objectfile.ObjectFile) ([]objectfile.SpanEdit, []Diagnostic) {
				return runIdentifierCasingRuleModeWithCache(obj, c.cfg, c.fscope, false, c.cacheForPass())
			})
		},
		RunAnalyze: func(c *passContext) error {
			c.appendAnalyzeDiags(runIdentifierCasingRuleAnalyzeWithCache(c.obj, c.cfg, c.fscope, c.cacheForPass()))
			return nil
		},
	},
	{
		Name: "CAL020", RuleIDs: []string{config.RuleCallParens},
		Kind: passTransform, Needs: needObj | needCodeSection,
		PerUnitBody: true, Incremental: incPerUnit,
		RunFix: func(c *passContext) error {
			return c.fixSpanPass(func(obj *objectfile.ObjectFile) ([]objectfile.SpanEdit, []Diagnostic) {
				return runCallParensRuleModeWithCache(obj, c.cfg, c.fscope, false, c.cacheForPass())
			})
		},
		RunAnalyze: func(c *passContext) error {
			c.appendAnalyzeDiags(runCallParensRuleAnalyzeWithCache(c.obj, c.cfg, c.fscope, c.cacheForPass()))
			return nil
		},
	},
	{
		Name: "CAL021", RuleIDs: []string{config.RuleRedundantParens},
		Kind: passTransform, Needs: needObj | needCodeSection,
		PerUnitBody: true, Incremental: incPerUnit,
		RunFix: func(c *passContext) error {
			return c.fixSpanPass(func(obj *objectfile.ObjectFile) ([]objectfile.SpanEdit, []Diagnostic) {
				return runRedundantParensRuleModeWithCache(obj, c.cfg, c.fscope, false, c.cacheForPass())
			})
		},
		RunAnalyze: func(c *passContext) error {
			c.appendAnalyzeDiags(runRedundantParensRuleAnalyzeWithCache(c.obj, c.cfg, c.fscope, c.cacheForPass()))
			return nil
		},
	},
	{
		Name: "CAL022", RuleIDs: []string{config.RuleRunTrigger},
		Kind: passTransform, Needs: needObj | needCodeSection | needRecordBodies,
		PerUnitBody: true, Incremental: incPerUnit,
		RunFix: func(c *passContext) error {
			fix := c.cfg.AutoFixEnabled(config.RuleRunTrigger)
			return c.fixBodyPass(func(b *recordBodyAnalysis) ([]objectfile.SpanEdit, []Diagnostic) {
				return fixRunTrigger(b, fix)
			})
		},
		RunAnalyze: func(c *passContext) error {
			return c.analyzeBodyPass(fixRunTriggerAnalyze, c.cfg.AutoFixEnabled(config.RuleRunTrigger))
		},
	},
	{
		Name: "CAL023", RuleIDs: []string{config.RuleStrSubstNo},
		Kind: passTransform, Needs: needObj | needCodeSection | needRecordBodies,
		PerUnitBody: true, Incremental: incPerUnit,
		RunFix: func(c *passContext) error {
			fix := c.cfg.AutoFixEnabled(config.RuleStrSubstNo)
			return c.fixBodyPass(func(b *recordBodyAnalysis) ([]objectfile.SpanEdit, []Diagnostic) {
				return fixStrSubstNo(b, fix)
			})
		},
		RunAnalyze: func(c *passContext) error {
			return c.analyzeBodyPass(fixStrSubstNoAnalyze, c.cfg.AutoFixEnabled(config.RuleStrSubstNo))
		},
	},
	{
		Name: "CAL025", RuleIDs: []string{config.RuleFieldCaption},
		Kind: passTransform, Needs: needObj | needCodeSection | needRecordBodies,
		PerUnitBody: true, Incremental: incPerUnit,
		RunFix: func(c *passContext) error {
			fix := c.cfg.AutoFixEnabled(config.RuleFieldCaption)
			return c.fixBodyPass(func(b *recordBodyAnalysis) ([]objectfile.SpanEdit, []Diagnostic) {
				return fixMessageCaptions(b, fix)
			})
		},
		RunAnalyze: func(c *passContext) error {
			return c.analyzeBodyPass(fixMessageCaptionsAnalyze, c.cfg.AutoFixEnabled(config.RuleFieldCaption))
		},
	},
	{
		Name: "CAL024", RuleIDs: []string{config.RuleObjectID},
		Kind: passTransform, Needs: needObj | needCodeSection | needRecordBodies,
		PerUnitBody: true, Incremental: incPerUnit,
		RunFix: func(c *passContext) error {
			fix := c.cfg.AutoFixEnabled(config.RuleObjectID)
			return c.fixBodyPass(func(b *recordBodyAnalysis) ([]objectfile.SpanEdit, []Diagnostic) {
				return fixObjectIDs(b, fix)
			})
		},
		RunAnalyze: func(c *passContext) error {
			return c.analyzeBodyPass(fixObjectIDsAnalyze, c.cfg.AutoFixEnabled(config.RuleObjectID))
		},
	},
	{
		Name: "CAL051-fix", RuleIDs: []string{config.RuleCalcDateFormula},
		Kind: passTransform, Needs: needObj | needCodeSection | needRecordBodies,
		PerUnitBody: true, Incremental: incPerUnit,
		DiagGroups: []diagGroup{},
		Enabled: func(cfg *config.Config) bool {
			return cfg.AutoFixEnabled(config.RuleCalcDateFormula)
		},
		RunFix: func(c *passContext) error {
			verified := c.cfg.Rules[config.RuleCalcDateFormula].VerifiedFormulas
			return c.fixBodyPass(func(b *recordBodyAnalysis) ([]objectfile.SpanEdit, []Diagnostic) {
				return calcDateBody(b, verified, false)
			})
		},
	},
	{
		Name: "CAL052-fix", RuleIDs: []string{config.RuleRecordAccess},
		Kind: passTransform, Needs: needObj | needCodeSection | needRecordBodies,
		PerUnitBody: true, Incremental: incPerUnit,
		DiagGroups: []diagGroup{{
			Rules:      []string{config.RuleRecordAccess},
			MessageKey: i18n.MsgCAL052CountFixed,
		}},
		Enabled: func(cfg *config.Config) bool {
			return cfg.AutoFixEnabled(config.RuleRecordAccess)
		},
		RunFix: func(c *passContext) error {
			return c.fixBodyPass(func(b *recordBodyAnalysis) ([]objectfile.SpanEdit, []Diagnostic) {
				return fixCountComparisons(b)
			})
		},
		RunAnalyze: func(c *passContext) error {
			bs := c.ensureBodiesFor(c.obj)
			var ds []Diagnostic
			for i := range bs {
				d, spans := fixCountComparisonsAnalyze(&bs[i])
				ds = append(ds, d...)
				c.cal052FixedSpans = append(c.cal052FixedSpans, spans...)
			}
			c.appendAnalyzeDiags(ds)
			return nil
		},
	},
	{
		Name: "format",
		RuleIDs: []string{
			config.RuleCommentedCode,
			config.RuleKeywordCasing,
			config.RuleBlankLinesAndSemicols,
			config.RuleSpacing,
			config.RuleBeginPlacement,
			config.RuleIndentation,
		},
		Kind: passTransform, Needs: needObj | needCodeSection,
		PerUnitBody: true, Incremental: incPerUnit,
		DiagGroups: []diagGroup{
			{Rules: []string{config.RuleCommentedCode}},
			{},
		},
		RunFix: func(c *passContext) error {
			return c.fixSpanPass(func(obj *objectfile.ObjectFile) ([]objectfile.SpanEdit, []Diagnostic) {
				edits, diags := runFormatRulesWithCache(obj, c.cfg, c.ws, c.fscope, c.cacheForPass())
				if c.opts.SeparateProcedures && c.cfg.IsRuleEnabled(config.RuleBlankLinesAndSemicols) {
					edits = appendProcedureSeparators(edits, obj, c.fscope)
				}
				return edits, diags
			})
		},
		RunAnalyze: func(c *passContext) error {
			if c.cfg.IsRuleEnabled(config.RuleCommentedCode) {
				c.appendAnalyzeDiags(runCommentedCodeAnalyzeWithCache(c.obj, c.cfg, c.fscope, c.cacheForPass()))
			}
			formatOnly := c.cfg.IsRuleEnabled(config.RuleKeywordCasing) ||
				c.cfg.IsRuleEnabled(config.RuleBlankLinesAndSemicols) ||
				c.cfg.IsRuleEnabled(config.RuleSpacing) ||
				c.cfg.IsRuleEnabled(config.RuleBeginPlacement) ||
				c.cfg.IsRuleEnabled(config.RuleIndentation)
			if formatOnly {
				fmtCfg := c.cfg
				if c.cfg.IsRuleEnabled(config.RuleCommentedCode) {
					fmtCfg = configWithoutRule(c.cfg, config.RuleCommentedCode)
				}
				_, d := runFormatRulesWithCache(c.obj, fmtCfg, c.ws, c.fscope, c.cacheForPass())
				c.appendAnalyzeDiags(d)
			}
			return nil
		},
	},
	{
		Name: "CAL001-cleanup", RuleIDs: []string{config.RuleUnusedLocalVar},
		Kind: passTransform, Needs: needObj | needCodeSection,
		PerUnitBody: true, Incremental: incPerUnit,
		RunFix: func(c *passContext) error {
			removedLocalProcs := false
			if err := c.fixSpanPass(func(obj *objectfile.ObjectFile) ([]objectfile.SpanEdit, []Diagnostic) {
				edits, diags, removed := runEmptyTriggersAndProcsRule(obj, c.cfg, c.fscope)
				removedLocalProcs = removed
				return edits, diags
			}); err != nil {
				return err
			}
			if removedLocalProcs && c.cfg.IsRuleEnabled(config.RuleUnusedGlobalVar) {
				return c.fixSpanPass(func(obj *objectfile.ObjectFile) ([]objectfile.SpanEdit, []Diagnostic) {
					return runUnusedGlobalVarRule(obj, c.cfg)
				})
			}
			return nil
		},
		RunAnalyze: func(c *passContext) error {
			c.appendAnalyzeDiags(runEmptyTriggersAndProcsRuleAnalyze(c.obj, c.cfg, c.fscope))
			return nil
		},
	},
	{
		Name: "CAL055", RuleIDs: []string{config.RuleEventSignature},
		Kind: passTransform, Needs: needObj | needCodeSection,
		Incremental: incPreserveCached,
		RunFix: func(c *passContext) error {
			return c.fixSpanPass(func(obj *objectfile.ObjectFile) ([]objectfile.SpanEdit, []Diagnostic) {
				return runEventSignatureRule(obj, c.cfg, c.fscope, c.lineMap)
			})
		},
		RunAnalyze: func(c *passContext) error {
			c.appendAnalyzeDiags(runEventSignatureRuleAnalyze(c.obj, c.cfg, c.fscope, nil))
			return nil
		},
	},
	{
		Name: "CAL030-overlong", RuleIDs: []string{config.RuleIndentation},
		Kind: passCheck, Needs: needObj | needCodeSection,
		PerUnitBody: true, Incremental: incPerUnit,
		DiagGroups: []diagGroup{{
			Rules:      []string{config.RuleIndentation},
			MessageKey: i18n.MsgCAL030LineExceedsLimit,
		}},
		Enabled: func(cfg *config.Config) bool {
			return cfg.IsRuleEnabled(config.RuleIndentation) && cfg.MaxLineLengthValue() > 0
		},
		RunFix: func(c *passContext) error {
			return c.fixCheckPass(func(obj *objectfile.ObjectFile) []Diagnostic {
				return runOverlongLineCheck(obj, c.cfg, c.fscope)
			})
		},
		RunAnalyze: func(c *passContext) error {
			c.appendAnalyzeDiags(runOverlongLineCheck(c.obj, c.cfg, c.fscope))
			return nil
		},
	},
	{
		Name: "CAL050", RuleIDs: []string{config.RuleStringPlaceholders},
		Kind: passCheck, Needs: needObj | needCodeSection,
		PerUnitBody: true, Incremental: incPerUnit,
		RunFix: func(c *passContext) error {
			return c.fixCheckPass(func(obj *objectfile.ObjectFile) []Diagnostic {
				return runStringPlaceholderCheckWithCache(obj, c.cfg, c.fscope, c.cacheForPass())
			})
		},
		RunAnalyze: func(c *passContext) error {
			c.appendAnalyzeDiags(runStringPlaceholderCheckWithCache(c.obj, c.cfg, c.fscope, c.cacheForPass()))
			return nil
		},
	},
	{
		Name: "CAL051", RuleIDs: []string{config.RuleCalcDateFormula},
		Kind: passCheck, Needs: needObj | needCodeSection | needRecordBodies,
		PerUnitBody: true, Incremental: incPerUnit,
		RunFix: func(c *passContext) error {
			return c.fixCheckBodies(func(b *recordBodyAnalysis) []Diagnostic {
				_, ds := calcDateBody(b, nil, false)
				return ds
			})
		},
		RunAnalyze: func(c *passContext) error {
			var verified []string
			if c.cfg.AutoFixEnabled(config.RuleCalcDateFormula) {
				verified = c.cfg.Rules[config.RuleCalcDateFormula].VerifiedFormulas
			}
			c.appendAnalyzeDiags(c.analyzeCheckBodies(func(b *recordBodyAnalysis) []Diagnostic {
				_, ds := calcDateBody(b, verified, true)
				return ds
			}))
			return nil
		},
	},
	{
		Name: "CAL052", RuleIDs: []string{config.RuleRecordAccess},
		Kind: passCheck, Needs: needObj | needCodeSection | needRecordBodies,
		PerUnitBody: true, Incremental: incPerUnit,
		RunFix: func(c *passContext) error {
			return c.fixCheckBodies(checkRecordAccessUnit)
		},
		RunAnalyze: func(c *passContext) error {
			ds := c.analyzeCheckBodies(checkRecordAccessUnit)
			if c.cfg.AutoFixEnabled(config.RuleRecordAccess) && len(c.cal052FixedSpans) > 0 {
				ds = filterCoveredCAL052CountDiags(ds, c.cal052FixedSpans)
			}
			c.appendAnalyzeDiags(ds)
			return nil
		},
	},
	{
		Name: "CAL053", RuleIDs: []string{config.RuleSetRangeFilter},
		Kind: passCheck, Needs: needObj | needCodeSection,
		PerUnitBody: true, Incremental: incPerUnit,
		RunFix: func(c *passContext) error {
			return c.fixCheckPass(func(obj *objectfile.ObjectFile) []Diagnostic {
				return runSetRangeFilterCheckWithCache(obj, c.cfg, c.fscope, c.cacheForPass())
			})
		},
		RunAnalyze: func(c *passContext) error {
			c.appendAnalyzeDiags(runSetRangeFilterCheckWithCache(c.obj, c.cfg, c.fscope, c.cacheForPass()))
			return nil
		},
	},
	{
		Name: "CAL054", RuleIDs: []string{config.RuleOptionCaptionCount},
		Kind: passCheck, Needs: needObj,
		Incremental: incPreserveCached,
		RunFix: func(c *passContext) error {
			return c.fixCheckPass(func(obj *objectfile.ObjectFile) []Diagnostic {
				return runOptionCaptionCountCheck(obj, c.fscope)
			})
		},
		RunAnalyze: func(c *passContext) error {
			c.appendAnalyzeDiags(runOptionCaptionCountCheck(c.obj, c.fscope))
			return nil
		},
	},
	{
		Name: "CAL056", RuleIDs: []string{config.RuleCommitComment},
		Kind: passCheck, Needs: needObj | needCodeSection,
		PerUnitBody: true, Incremental: incPerUnit,
		RunFix: func(c *passContext) error {
			return c.fixCheckPass(func(obj *objectfile.ObjectFile) []Diagnostic {
				return runCommitCommentCheckWithCache(obj, c.cfg, c.fscope, c.cacheForPass())
			})
		},
		RunAnalyze: func(c *passContext) error {
			c.appendAnalyzeDiags(runCommitCommentCheckWithCache(c.obj, c.cfg, c.fscope, c.cacheForPass()))
			return nil
		},
	},
	{
		Name: "CAL057", RuleIDs: []string{config.RuleUnusedLocalProc},
		Kind: passCheck, Needs: needObj | needCodeSection,
		Incremental: incObjectRecompute,
		RunFix: func(c *passContext) error {
			return c.fixCheckPass(func(obj *objectfile.ObjectFile) []Diagnostic {
				return runUnusedLocalProcRule(obj, c.cfg, c.fscope)
			})
		},
		RunAnalyze: func(c *passContext) error {
			c.appendAnalyzeDiags(runUnusedLocalProcRule(c.obj, c.cfg, c.fscope))
			return nil
		},
	},
	{
		Name: "CAL058", RuleIDs: []string{config.RuleUnreachableCode},
		Kind: passCheck, Needs: needObj | needCodeSection,
		PerUnitBody: true, Incremental: incPerUnit,
		RunFix: func(c *passContext) error {
			return c.fixCheckPass(func(obj *objectfile.ObjectFile) []Diagnostic {
				return runUnreachableCodeCheckWithCache(obj, c.cfg, c.fscope, c.cacheForPass())
			})
		},
		RunAnalyze: func(c *passContext) error {
			c.appendAnalyzeDiags(runUnreachableCodeCheckWithCache(c.obj, c.cfg, c.fscope, c.cacheForPass()))
			return nil
		},
	},
	{
		Name: "CAL059", RuleIDs: []string{config.RuleStringTruncation},
		Kind: passCheck, Needs: needObj | needCodeSection | needRecordBodies,
		PerUnitBody: true, Incremental: incPerUnit,
		RunFix: func(c *passContext) error {
			return c.fixCheckBodies(cal059CheckBody)
		},
		RunAnalyze: func(c *passContext) error {
			c.appendAnalyzeDiags(c.analyzeCheckBodies(cal059CheckBody))
			return nil
		},
	},
	{
		Name: "CAL060", RuleIDs: []string{config.RuleCalcFieldsTarget},
		Kind: passCheck, Needs: needObj | needCodeSection | needRecordBodies,
		PerUnitBody: true, Incremental: incPerUnit,
		RunFix: func(c *passContext) error {
			return c.fixCheckBodies(cal060CheckBody)
		},
		RunAnalyze: func(c *passContext) error {
			c.appendAnalyzeDiags(c.analyzeCheckBodies(cal060CheckBody))
			return nil
		},
	},
	{
		Name: "CAL061", RuleIDs: []string{config.RuleTransferFields},
		Kind: passCheck, Needs: needObj | needCodeSection | needRecordBodies,
		PerUnitBody: true, Incremental: incPerUnit,
		RunFix: func(c *passContext) error {
			return c.fixCheckBodies(checkTransferFieldsInBody)
		},
		RunAnalyze: func(c *passContext) error {
			c.appendAnalyzeDiags(c.analyzeCheckBodies(checkTransferFieldsInBody))
			return nil
		},
	},
	{
		Name: "CAL062", RuleIDs: []string{config.RuleFlowFilterAssign},
		Kind: passCheck, Needs: needObj | needCodeSection | needRecordBodies,
		PerUnitBody: true, Incremental: incPerUnit,
		RunFix: func(c *passContext) error {
			return c.fixCheckBodies(checkFlowFilterAssignBody)
		},
		RunAnalyze: func(c *passContext) error {
			c.appendAnalyzeDiags(c.analyzeCheckBodies(checkFlowFilterAssignBody))
			return nil
		},
	},
	{
		Name: "CAL063", RuleIDs: []string{config.RuleRecordGetArgs},
		Kind: passCheck, Needs: needObj | needCodeSection | needRecordBodies,
		PerUnitBody: true, Incremental: incPerUnit,
		RunFix: func(c *passContext) error {
			return c.fixCheckBodies(checkRecordGetArgsInBody)
		},
		RunAnalyze: func(c *passContext) error {
			c.appendAnalyzeDiags(c.analyzeCheckBodies(checkRecordGetArgsInBody))
			return nil
		},
	},
	{
		Name: "CAL068", RuleIDs: []string{config.RuleFilterMask},
		Kind: passCheck, Needs: needObj | needCodeSection | needRecordBodies,
		PerUnitBody: true, Incremental: incPerUnit,
		RunFix: func(c *passContext) error {
			return c.fixCheckBodies(checkFilterMask)
		},
		RunAnalyze: func(c *passContext) error {
			c.appendAnalyzeDiags(c.analyzeCheckBodies(checkFilterMask))
			return nil
		},
	},
	{
		Name: "CAL069", RuleIDs: []string{config.RuleRelationLength},
		Kind: passCheck, Needs: needObj | needCodeSection,
		Incremental: incPreserveCached,
		RunFix: func(c *passContext) error {
			return c.fixCheckPass(func(obj *objectfile.ObjectFile) []Diagnostic {
				return runRelationLengthCheck(obj, c.cfg, c.ws, c.fscope)
			})
		},
		RunAnalyze: func(c *passContext) error {
			c.appendAnalyzeDiags(runRelationLengthCheck(c.obj, c.cfg, c.ws, c.fscope))
			return nil
		},
	},
	{
		Name: "CAL070", RuleIDs: []string{config.RuleFlowFieldAssign},
		Kind: passCheck, Needs: needObj | needCodeSection | needRecordBodies,
		PerUnitBody: true, Incremental: incPerUnit,
		RunFix: func(c *passContext) error {
			return c.fixCheckBodies(func(u *recordBodyAnalysis) []Diagnostic {
				return checkFlowFieldAssignBody(u, c.cfg)
			})
		},
		RunAnalyze: func(c *passContext) error {
			c.appendAnalyzeDiags(c.analyzeCheckBodies(func(u *recordBodyAnalysis) []Diagnostic {
				return checkFlowFieldAssignBody(u, c.cfg)
			}))
			return nil
		},
	},
	{
		Name: "CAL071", RuleIDs: []string{config.RuleTempTrigger},
		Kind: passCheck, Needs: needObj | needCodeSection | needRecordBodies,
		PerUnitBody: true, Incremental: incPerUnit,
		RunFix: func(c *passContext) error {
			return c.fixCheckBodies(checkTempTrigger)
		},
		RunAnalyze: func(c *passContext) error {
			c.appendAnalyzeDiags(c.analyzeCheckBodies(checkTempTrigger))
			return nil
		},
	},
	{
		Name: "CAL073", RuleIDs: []string{config.RuleIsHandledReset},
		Kind: passCheck, Needs: needObj | needCodeSection,
		PerUnitBody: true, Incremental: incPerUnit,
		RunFix: func(c *passContext) error {
			return c.fixCheckPass(func(obj *objectfile.ObjectFile) []Diagnostic {
				return runIsHandledResetCheckWithCache(obj, c.cfg, c.fscope, c.cacheForPass())
			})
		},
		RunAnalyze: func(c *passContext) error {
			c.appendAnalyzeDiags(runIsHandledResetCheckWithCache(c.obj, c.cfg, c.fscope, c.cacheForPass()))
			return nil
		},
	},
	{
		Name: "CAL074", RuleIDs: []string{config.RuleEmptyAction},
		Kind: passCheck, Needs: needObj,
		Incremental: incObjectRecompute,
		RunFix: func(c *passContext) error {
			return c.fixCheckPass(func(obj *objectfile.ObjectFile) []Diagnostic {
				return checkPageActions(obj, c.fscope, c.lineMap)
			})
		},
		RunAnalyze: func(c *passContext) error {
			c.appendAnalyzeDiags(runEmptyActionCheck(c.obj, c.fscope))
			return nil
		},
	},
	{
		Name: "CAL072", RuleIDs: []string{config.RuleEventContract},
		Kind: passCheck, Needs: needObj | needCodeSection,
		Incremental: incPreserveCached,
		RunFix: func(c *passContext) error {
			return c.fixCheckPass(func(obj *objectfile.ObjectFile) []Diagnostic {
				return runEventContractCheck(obj, c.ws, c.fscope)
			})
		},
		RunAnalyze: func(c *passContext) error {
			c.appendAnalyzeDiags(runEventContractCheck(c.obj, c.ws, c.fscope))
			return nil
		},
	},
	{
		Name: "CAL080", RuleIDs: []string{config.RuleUnresolvedIdent},
		Kind: passCheck, Needs: needObj | needCodeSection | needSemantic,
		PerUnitBody: true, Incremental: incPerUnit,
		RunFix: func(c *passContext) error {
			return c.fixCheckPass(func(obj *objectfile.ObjectFile) []Diagnostic {
				return runUnresolvedIdentCheck(c.semanticModelFor(obj), obj, c.ws, c.fscope)
			})
		},
		RunAnalyze: func(c *passContext) error {
			c.appendAnalyzeDiags(runUnresolvedIdentCheck(c.semanticModelFor(c.obj), c.obj, c.ws, c.fscope))
			return nil
		},
	},
	{
		Name: "CAL081", RuleIDs: []string{config.RuleCallSignature},
		Kind: passCheck, Needs: needObj | needCodeSection | needSemantic,
		PerUnitBody: true, Incremental: incPerUnit,
		RunFix: func(c *passContext) error {
			return c.fixCheckPass(func(obj *objectfile.ObjectFile) []Diagnostic {
				return runCallSignatureCheck(c.semanticModelFor(obj), obj, c.ws, c.fscope)
			})
		},
		RunAnalyze: func(c *passContext) error {
			c.appendAnalyzeDiags(runCallSignatureCheck(c.semanticModelFor(c.obj), c.obj, c.ws, c.fscope))
			return nil
		},
	},
	{
		Name: "CAL082", RuleIDs: []string{config.RuleTypeMismatch},
		Kind: passCheck, Needs: needObj | needCodeSection | needSemantic,
		PerUnitBody: true, Incremental: incPerUnit,
		RunFix: func(c *passContext) error {
			return c.fixCheckPass(func(obj *objectfile.ObjectFile) []Diagnostic {
				return runTypeMismatchCheck(c.semanticModelFor(obj), obj, c.ws, c.fscope)
			})
		},
		RunAnalyze: func(c *passContext) error {
			c.appendAnalyzeDiags(runTypeMismatchCheck(c.semanticModelFor(c.obj), c.obj, c.ws, c.fscope))
			return nil
		},
	},
	{
		Name: "CAL083", RuleIDs: []string{config.RuleDeclIntegrity},
		Kind: passCheck, Needs: needObj | needCodeSection,
		Incremental: incPreserveCached,
		RunFix: func(c *passContext) error {
			return c.fixCheckPass(func(obj *objectfile.ObjectFile) []Diagnostic {
				return runDeclIntegrityCheck(obj, c.cfg, c.fscope)
			})
		},
		RunAnalyze: func(c *passContext) error {
			c.appendAnalyzeDiags(runDeclIntegrityCheck(c.obj, c.cfg, c.fscope))
			return nil
		},
	},
	{
		Name: "CAL084", RuleIDs: []string{config.RuleMetadataRefs},
		Kind: passCheck, Needs: needObj,
		Incremental: incPreserveCached,
		RunFix: func(c *passContext) error {
			return c.fixCheckPass(func(obj *objectfile.ObjectFile) []Diagnostic {
				return runMetadataRefsCheck(obj, c.ws, c.fscope)
			})
		},
		RunAnalyze: func(c *passContext) error {
			c.appendAnalyzeDiags(runMetadataRefsCheck(c.obj, c.ws, c.fscope))
			return nil
		},
	},
	{
		Name: "CAL085", RuleIDs: []string{config.RuleSyntaxErrors},
		Kind: passCheck, Needs: needObj | needCST,
		PerUnitBody: true, Incremental: incPerUnit,
		RunFix: func(c *passContext) error {
			return c.fixCheckPass(func(*objectfile.ObjectFile) []Diagnostic {
				syntaxInput := c.current
				if len(c.rdlTail) > 0 {
					combined := make([]byte, len(c.current)+len(c.rdlTail))
					copy(combined, c.current)
					copy(combined[len(c.current):], c.rdlTail)
					syntaxInput = combined
				}
				return runSyntaxCheck(nil, syntaxInput, c.fscope)
			})
		},
		RunAnalyze: func(c *passContext) error {
			c.appendAnalyzeDiags(runSyntaxCheck(nil, c.input, c.fscope))
			return nil
		},
	},
}

type diagRankKey struct {
	Rule       string
	MessageKey string
}

var (
	diagGroupRuleRanks      map[string]int
	diagGroupKeyRanks       map[diagRankKey]int
	diagGroupCount          int
	diagRankPass            []int
	perUnitBodyRuleSet      map[string]bool
	nonPerUnitRuleIDs       []string
	diagRankFormat          int
	diagRankUnusedGlobal    int
	diagRankUnusedLocalProc int
	diagRankEmptyAction     int
)

func init() {
	initPassMetadata()
}

func initPassMetadata() {
	diagGroupRuleRanks = make(map[string]int)
	diagGroupKeyRanks = make(map[diagRankKey]int)
	perUnitBodyRuleSet = make(map[string]bool)
	diagGroupCount = 0
	diagRankPass = nil
	for pi := range pipelinePasses {
		spec := &pipelinePasses[pi]
		groups := spec.DiagGroups
		if groups == nil {
			groups = []diagGroup{{}}
		}
		for _, g := range groups {
			rank := diagGroupCount
			diagGroupCount++
			diagRankPass = append(diagRankPass, pi)
			rules := g.Rules
			if len(rules) == 0 {
				rules = spec.RuleIDs
			}
			for _, rule := range rules {
				if g.MessageKey != "" {
					key := diagRankKey{Rule: rule, MessageKey: g.MessageKey}
					if _, exists := diagGroupKeyRanks[key]; !exists {
						diagGroupKeyRanks[key] = rank
					}
				} else if _, exists := diagGroupRuleRanks[rule]; !exists {
					diagGroupRuleRanks[rule] = rank
				}
			}
		}
		if spec.PerUnitBody {
			for _, rule := range spec.RuleIDs {
				perUnitBodyRuleSet[rule] = true
			}
		}
	}
	nonPerUnitRuleIDs = nonPerUnitRuleIDs[:0]
	for _, meta := range config.AllRuleMeta() {
		if !perUnitBodyRuleSet[meta.ID] {
			nonPerUnitRuleIDs = append(nonPerUnitRuleIDs, meta.ID)
		}
	}
	diagRankFormat = diagGroupRuleRanks[config.RuleIndentation]
	diagRankUnusedGlobal = diagGroupRuleRanks[config.RuleUnusedGlobalVar]
	diagRankUnusedLocalProc = diagGroupRuleRanks[config.RuleUnusedLocalProc]
	diagRankEmptyAction = diagGroupRuleRanks[config.RuleEmptyAction]
}

// diagGroupRank returns the diagnostic ordering slot of d, or -1 when the
// rule/message is not part of the pipeline table.
func diagGroupRank(d Diagnostic) int {
	if r, ok := diagGroupKeyRanks[diagRankKey{Rule: d.Rule, MessageKey: d.MessageKey}]; ok {
		return r
	}
	if r, ok := diagGroupRuleRanks[d.Rule]; ok {
		return r
	}
	return -1
}

func isPerUnitBodyRule(rule string) bool {
	return perUnitBodyRuleSet[rule]
}

// syntheticAnalyzeConfig disables every rule whose pipeline passes are not
// per-unit body rules; those diagnostics are either recomputed at object level
// or preserved from the cache.
func syntheticAnalyzeConfig(cfg *config.Config) *config.Config {
	cp := *cfg
	cp.Rules = make(map[string]config.RuleConfig, len(cfg.Rules))
	for k, v := range cfg.Rules {
		cp.Rules[k] = v
	}
	off := false
	for _, code := range nonPerUnitRuleIDs {
		rc := cp.Rules[code]
		rc.Enabled = &off
		cp.Rules[code] = rc
	}
	return &cp
}

func passIndexForDiagnostic(d Diagnostic) int {
	r := diagGroupRank(d)
	if r < 0 || r >= len(diagRankPass) {
		return -1
	}
	return diagRankPass[r]
}

func newPipelineProfile(mode ProcessMode) *PipelineProfile {
	prof := &PipelineProfile{
		Mode:   mode,
		Passes: make([]PassProfile, len(pipelinePasses)),
	}
	for i := range pipelinePasses {
		prof.Passes[i] = PassProfile{
			Name:    pipelinePasses[i].Name,
			RuleIDs: append([]string(nil), pipelinePasses[i].RuleIDs...),
		}
	}
	return prof
}

// fillAnalyzeCacheFastPathProfile attributes the final merged diagnostics of
// the incremental fast path to passes and records which passes ran.
func fillAnalyzeCacheFastPathProfile(prof *PipelineProfile, cfg *config.Config, unchangedUnits, changedUnits int, diags []Diagnostic) {
	if prof == nil {
		return
	}
	synCfg := syntheticAnalyzeConfig(cfg)
	for i := range pipelinePasses {
		spec := &pipelinePasses[i]
		if spec.RunAnalyze == nil {
			continue
		}
		pp := &prof.Passes[i]
		switch spec.Incremental {
		case incObjectRecompute:
			for _, rule := range spec.RuleIDs {
				if cfg.IsRuleEnabled(rule) {
					pp.Calls = 1
					break
				}
			}
		default:
			if spec.enabled(synCfg) {
				pp.Calls = 1
			}
		}
		if pp.Calls > 0 && spec.PerUnitBody {
			pp.CacheHits = unchangedUnits
			pp.CacheMisses = changedUnits
		}
	}
	for i := range prof.Passes {
		prof.Passes[i].Diagnostics = 0
		prof.Passes[i].Edits = 0
	}
	for _, d := range diags {
		pi := passIndexForDiagnostic(d)
		if pi < 0 {
			continue
		}
		prof.Passes[pi].Diagnostics++
		for _, fx := range d.Fixes {
			prof.Passes[pi].Edits += len(fx.Edits)
		}
	}
}

func (p *passSpec) enabled(cfg *config.Config) bool {
	if p.Enabled != nil {
		return p.Enabled(cfg)
	}
	for _, id := range p.RuleIDs {
		if cfg.IsRuleEnabled(id) {
			return true
		}
	}
	return false
}

func runPipelinePasses(ctx *passContext) error {
	for i := range pipelinePasses {
		spec := &pipelinePasses[i]
		if !spec.enabled(ctx.cfg) {
			continue
		}
		run := spec.RunFix
		if ctx.mode == ModeAnalyze {
			run = spec.RunAnalyze
		}
		if run == nil {
			continue
		}
		if ctx.profile != nil {
			pp := &ctx.profile.Passes[i]
			pp.Calls++
			ctx.curPass = pp
			start := time.Now()
			err := run(ctx)
			pp.Duration += time.Since(start)
			ctx.curPass = nil
			if err != nil {
				return err
			}
			continue
		}
		if err := run(ctx); err != nil {
			return err
		}
	}
	return nil
}

// passContext carries the mutable state shared by passes in both modes.
type passContext struct {
	mode   ProcessMode
	cfg    *config.Config
	ws     *objectfile.WorkspaceIndex
	fscope *diffscope.FileScope
	opts   ProcessOptions
	renum  *uniqueness.Action

	// ModeFix buffer state.
	input       []byte
	bomLen      int
	head        []byte
	rdlTail     []byte
	current     []byte
	lineMap     []int
	layers      []appliedLayer
	cachedObj   *objectfile.ObjectFile
	hasParsed   bool
	analyzedObj *objectfile.ObjectFile
	bodies      recordBodyCache
	allDiags    []Diagnostic

	// ModeAnalyze immutable object state.
	obj              *objectfile.ObjectFile
	varUses          *semantic.VariableUses
	cal052FixedSpans [][2]int

	semObj   *objectfile.ObjectFile
	semModel *semantic.Model

	profile *PipelineProfile
	curPass *PassProfile

	bodyCache         *unitBodyCache
	bodyCacheDisabled bool
}

// cacheForPass returns the per-Process unitBodyCache, creating it lazily so
// engine entry points do not need to know about it. bodyCacheDisabled is used
// only by parity tests to force the uncached reference path.
func (c *passContext) cacheForPass() *unitBodyCache {
	if c.bodyCacheDisabled {
		return nil
	}
	if c.bodyCache == nil {
		c.bodyCache = newUnitBodyCache(c)
	}
	return c.bodyCache
}

func (c *passContext) fixGetObj() (*objectfile.ObjectFile, error) {
	if c.cachedObj != nil {
		return c.cachedObj, nil
	}
	var start time.Time
	if c.profile != nil {
		start = time.Now()
	}
	obj, err := objectfile.Parse(c.current)
	if err != nil {
		return nil, err
	}
	if c.profile != nil {
		elapsed := time.Since(start)
		if !c.hasParsed {
			c.profile.InitialParse = elapsed
		} else {
			c.profile.Reparses++
			if c.curPass != nil {
				c.curPass.Reparses++
			}
		}
	}
	c.hasParsed = true
	c.cachedObj = obj
	return obj, nil
}

func (c *passContext) fixMapDiags(diags []Diagnostic) []Diagnostic {
	for i := range diags {
		if diags[i].OriginalLine == 0 && diags[i].Line > 0 {
			diags[i].OriginalLine = lookupOrigLine(c.lineMap, diags[i].Line)
		}
		d := &diags[i]
		if d.Start < 0 || d.End < 0 {
			if d.Start >= 0 || d.End >= 0 {
				d.Start, d.End = -1, -1
			}
			continue
		}
		s, e, ok := mapRangeThroughLayers(c.layers, d.Start, d.End)
		if !ok || s < 0 || e < s || e+c.bomLen > len(c.input) {
			d.Start, d.End = -1, -1
			continue
		}
		d.Start, d.End = s+c.bomLen, e+c.bomLen
	}
	return diags
}

func (c *passContext) fixRecordDiags(diags []Diagnostic) {
	mapped := c.fixMapDiags(diags)
	c.allDiags = append(c.allDiags, mapped...)
	if c.profile != nil && c.curPass != nil {
		c.curPass.Diagnostics += len(mapped)
	}
}

func (c *passContext) fixApplySpanEdits(obj *objectfile.ObjectFile, edits []objectfile.SpanEdit) {
	oldRaw := obj.Raw
	next := obj.ApplyEdits(edits)
	if layer, ok := buildAppliedLayer(oldRaw, edits, string(next)); ok {
		c.layers = append(c.layers, layer)
		if c.profile != nil && c.curPass != nil {
			c.curPass.Edits += len(layer.edits)
		}
	}
	c.current = next
	c.lineMap = remapLines(oldRaw, string(next), edits, c.lineMap)
	c.cachedObj = nil
}

func (c *passContext) fixSpanPass(fn func(obj *objectfile.ObjectFile) ([]objectfile.SpanEdit, []Diagnostic)) error {
	obj, err := c.fixGetObj()
	if err != nil {
		return err
	}
	edits, diags := fn(obj)
	c.fixRecordDiags(diags)
	if len(edits) > 0 {
		c.fixApplySpanEdits(obj, edits)
	}
	return nil
}

func (c *passContext) fixWithBodyPass(fn func(obj *objectfile.ObjectFile) ([]withBodyEdit, []Diagnostic)) error {
	obj, err := c.fixGetObj()
	if err != nil {
		return err
	}
	edits, diags := fn(obj)
	c.fixRecordDiags(diags)
	if len(edits) > 0 {
		oldRaw := obj.Raw
		spans := withBodySpanEdits(edits)
		next, newLineMap := applyWithEdits(obj, edits, c.lineMap)
		if layer, ok := buildAppliedLayer(oldRaw, spans, string(next)); ok {
			c.layers = append(c.layers, layer)
			if c.profile != nil && c.curPass != nil {
				c.curPass.Edits += len(layer.edits)
			}
		}
		c.current, c.lineMap = next, newLineMap
		c.cachedObj = nil
	}
	return nil
}

func (c *passContext) fixBodyPass(fn func(b *recordBodyAnalysis) ([]objectfile.SpanEdit, []Diagnostic)) error {
	return c.fixSpanPass(func(obj *objectfile.ObjectFile) ([]objectfile.SpanEdit, []Diagnostic) {
		return c.ensureBodiesFor(obj).apply(fn)
	})
}

func (c *passContext) fixCheckPass(fn func(obj *objectfile.ObjectFile) []Diagnostic) error {
	obj, err := c.fixGetObj()
	if err != nil {
		return err
	}
	c.fixRecordDiags(fn(obj))
	return nil
}

func (c *passContext) fixCheckBodies(fn func(b *recordBodyAnalysis) []Diagnostic) error {
	obj, err := c.fixGetObj()
	if err != nil {
		return err
	}
	bodies := c.ensureBodiesFor(obj)
	var ds []Diagnostic
	for i := range bodies {
		ds = append(ds, fn(&bodies[i])...)
	}
	c.fixRecordDiags(ds)
	return nil
}

func (c *passContext) ensureBodiesFor(obj *objectfile.ObjectFile) recordBodyCache {
	if c.analyzedObj != obj {
		c.analyzedObj = obj
		c.bodies = analyzeRecordBodiesWithCache(obj, c.ws, c.fscope, c.cacheForPass())
	} else if cache := c.cacheForPass(); cache != nil {
		cache.noteRecordBodiesReused(len(c.bodies))
	}
	return c.bodies
}

func (c *passContext) variableUses() *semantic.VariableUses {
	if c.varUses == nil {
		c.varUses = semantic.NewVariableUses(c.obj)
	}
	return c.varUses
}

func (c *passContext) semanticModelFor(obj *objectfile.ObjectFile) *semantic.Model {
	if c.semModel == nil || c.semObj != obj {
		c.semObj = obj
		c.semModel = semantic.Bind(obj, c.ws)
	}
	return c.semModel
}

func (c *passContext) appendAnalyzeDiags(ds []Diagnostic) {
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
			d.Start += c.bomLen
			d.End += c.bomLen
		} else {
			d.Start, d.End = -1, -1
		}
		for fi := range d.Fixes {
			fx := &d.Fixes[fi]
			for ei := range fx.Edits {
				ed := &fx.Edits[ei]
				if ed.Start >= 0 && ed.End >= ed.Start {
					ed.Start += c.bomLen
					ed.End += c.bomLen
				}
			}
		}
		c.allDiags = append(c.allDiags, d)
		if c.profile != nil && c.curPass != nil {
			c.curPass.Diagnostics++
			for _, fx := range d.Fixes {
				c.curPass.Edits += len(fx.Edits)
			}
		}
	}
}

func (c *passContext) analyzeBodyPass(fn func(b *recordBodyAnalysis, fix bool) []Diagnostic, fix bool) error {
	bs := c.ensureBodiesFor(c.obj)
	var ds []Diagnostic
	for i := range bs {
		ds = append(ds, fn(&bs[i], fix)...)
	}
	c.appendAnalyzeDiags(ds)
	return nil
}

func (c *passContext) analyzeCheckBodies(fn func(b *recordBodyAnalysis) []Diagnostic) []Diagnostic {
	bs := c.ensureBodiesFor(c.obj)
	var ds []Diagnostic
	for i := range bs {
		ds = append(ds, fn(&bs[i])...)
	}
	return ds
}

func (c *passContext) finishFix() *Result {
	out := c.current
	if len(c.rdlTail) > 0 {
		if bytes.Equal(c.current, c.head) {
			out = c.input
		} else {
			combined := make([]byte, len(c.current)+len(c.rdlTail))
			copy(combined, c.current)
			copy(combined[len(c.current):], c.rdlTail)
			out = combined
		}
	}
	if bytes.HasPrefix(out, []byte{0xEF, 0xBB, 0xBF}) {
		out = out[3:]
	}
	switch strings.ToLower(c.cfg.LineEnding) {
	case "crlf":
		out = []byte(strings.ReplaceAll(strings.ReplaceAll(string(out), "\r\n", "\n"), "\n", "\r\n"))
	case "lf":
		out = []byte(strings.ReplaceAll(string(out), "\r\n", "\n"))
	}
	return &Result{
		Output:      out,
		Changed:     !bytes.Equal(c.input, out),
		Diagnostics: c.allDiags,
	}
}
