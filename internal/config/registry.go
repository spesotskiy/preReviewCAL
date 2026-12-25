package config

import "strings"

// RuleCategory classifies a rule by the kind of change it makes. Editors use it
// to decide where findings are published and whether source.fixAll may apply them.
type RuleCategory string

const (
	// CategoryFormat marks layout-only rules (indentation, spacing, keyword
	// casing, blank lines, BEGIN placement).
	CategoryFormat RuleCategory = "format"
	// CategoryLint marks checks and safe style fixes that keep the code structure.
	CategoryLint RuleCategory = "lint"
	// CategoryRefactor marks changes that require explicit review before
	// renaming, moving or renumbering declarations or objects.
	CategoryRefactor RuleCategory = "refactor"
	// CategoryCleanup marks removal of dead, duplicate or commented-out code.
	CategoryCleanup RuleCategory = "cleanup"
)

// RuleScope states how much of the workspace a rule needs to reach its verdict.
type RuleScope string

const (
	// ScopeUnit rules decide per procedure or trigger body.
	ScopeUnit RuleScope = "unit"
	// ScopeObject rules need the whole object (object-level declarations or
	// cross-procedure references) but no other objects.
	ScopeObject RuleScope = "object"
	// ScopeWorkspace rules resolve other objects (WorkspaceIndex / symbols) or
	// run cross-file analysis.
	ScopeWorkspace RuleScope = "workspace"
)

// Built-in severity names used by RuleMeta.DefaultSeverity. They match the
// severities that rules attach to their diagnostics.
const (
	RuleSeverityError   = "error"
	RuleSeverityWarning = "warning"
	RuleSeverityInfo    = "info"
)

// RuleMeta is the canonical metadata of one built-in rule.
type RuleMeta struct {
	// ID is the rule code, for example "CAL001".
	ID string
	// Name is the kebab-case rule name, for example "unused-local-var".
	Name string
	// Category is the kind of change the rule makes.
	Category RuleCategory
	// DefaultSeverity is the built-in severity ("error", "warning" or "info")
	// used when no RuleConfig.Severity override is set.
	DefaultSeverity string
	// DefaultPlacement is the default review placement ("inline" or "summary").
	DefaultPlacement string
	// Fixable reports whether the rule can apply an automatic fix (shown as 🔧).
	// Per-finding status is still carried by Diagnostic.Fixed.
	Fixable bool
	// Unnecessary marks dead or unreachable code findings (LSP DiagnosticTag.Unnecessary).
	Unnecessary bool
	// Phase is the position of the rule's main logic in the engine pipeline
	// (processFile in internal/rules/engine.go): 0 CAL040, 1 CAL041, 2 CAL005,
	// 3 CAL001, 4 CAL004, 5 CAL006, 6 CAL002, 7 CAL003, 8 CAL010/CAL011,
	// 9 CAL012, 10 CAL020, 11 CAL021, 12 format pass (CAL030-CAL035),
	// 13 CAL055, 14 final diagnostics. CAL052 also has an optional fix before formatting.
	Phase int
	// Scope is how much of the workspace the rule needs.
	Scope RuleScope
}

// ruleMetaTable is the single source of truth for built-in rule metadata. Its
// order is the canonical rule order exposed through AllRuleCodes.
var ruleMetaTable = []RuleMeta{
	{ID: RuleUnusedLocalVar, Name: "unused-local-var", Category: CategoryCleanup, DefaultSeverity: RuleSeverityWarning, DefaultPlacement: PlacementSummary, Fixable: true, Unnecessary: true, Phase: 3, Scope: ScopeUnit},
	{ID: RuleUnusedGlobalVar, Name: "unused-global-var", Category: CategoryCleanup, DefaultSeverity: RuleSeverityInfo, DefaultPlacement: PlacementSummary, Fixable: true, Unnecessary: true, Phase: 6, Scope: ScopeObject},
	{ID: RuleUnusedParam, Name: "unused-param", Category: CategoryLint, DefaultSeverity: RuleSeverityWarning, DefaultPlacement: PlacementSummary, Fixable: false, Unnecessary: true, Phase: 7, Scope: ScopeUnit},
	{ID: RuleLocalTextConst, Name: "local-textconst", Category: CategoryRefactor, DefaultSeverity: RuleSeverityWarning, DefaultPlacement: PlacementSummary, Fixable: true, Phase: 4, Scope: ScopeObject},
	{ID: RuleHardcodedTextConst, Name: "hardcoded-textconst", Category: CategoryRefactor, DefaultSeverity: RuleSeverityInfo, DefaultPlacement: PlacementSummary, Fixable: true, Phase: 5, Scope: ScopeObject},
	{ID: RuleNoWith, Name: "no-with", Category: CategoryRefactor, DefaultSeverity: RuleSeverityWarning, DefaultPlacement: PlacementInline, Fixable: true, Phase: 2, Scope: ScopeWorkspace},
	{ID: RuleLocalVarSuffix, Name: "local-var-suffix", Category: CategoryRefactor, DefaultSeverity: RuleSeverityWarning, DefaultPlacement: PlacementSummary, Fixable: true, Phase: 8, Scope: ScopeUnit},
	{ID: RuleParamSuffix, Name: "param-suffix", Category: CategoryRefactor, DefaultSeverity: RuleSeverityWarning, DefaultPlacement: PlacementSummary, Fixable: true, Phase: 8, Scope: ScopeUnit},
	{ID: RuleIdentifierCasing, Name: "identifier-casing", Category: CategoryLint, DefaultSeverity: RuleSeverityInfo, DefaultPlacement: PlacementSummary, Fixable: true, Phase: 9, Scope: ScopeObject},
	{ID: RuleTempPrefix, Name: "temp-prefix", Category: CategoryLint, DefaultSeverity: RuleSeverityWarning, DefaultPlacement: PlacementSummary, Fixable: true, Phase: 8, Scope: ScopeUnit},
	{ID: RuleTextConstSuffix, Name: "textconst-suffix", Category: CategoryRefactor, DefaultSeverity: RuleSeverityWarning, DefaultPlacement: PlacementSummary, Fixable: true, Phase: 5, Scope: ScopeObject},
	{ID: RuleLocalVarOrder, Name: "local-var-order", Category: CategoryLint, DefaultSeverity: RuleSeverityInfo, DefaultPlacement: PlacementSummary, Fixable: true, Phase: 8, Scope: ScopeUnit},
	{ID: RuleCallParens, Name: "call-parens", Category: CategoryLint, DefaultSeverity: RuleSeverityInfo, DefaultPlacement: PlacementSummary, Fixable: true, Phase: 10, Scope: ScopeUnit},
	{ID: RuleRedundantParens, Name: "redundant-parens", Category: CategoryLint, DefaultSeverity: RuleSeverityInfo, DefaultPlacement: PlacementSummary, Fixable: true, Phase: 11, Scope: ScopeUnit},
	{ID: RuleRunTrigger, Name: "explicit-run-trigger", Category: CategoryLint, DefaultSeverity: RuleSeverityWarning, DefaultPlacement: PlacementSummary, Fixable: true, Phase: 11, Scope: ScopeUnit},
	{ID: RuleStrSubstNo, Name: "redundant-strsubstno", Category: CategoryLint, DefaultSeverity: RuleSeverityWarning, DefaultPlacement: PlacementSummary, Fixable: true, Phase: 11, Scope: ScopeUnit},
	{ID: RuleFieldCaption, Name: "field-caption", Category: CategoryLint, DefaultSeverity: RuleSeverityWarning, DefaultPlacement: PlacementSummary, Fixable: true, Phase: 11, Scope: ScopeUnit},
	{ID: RuleObjectID, Name: "symbolic-object-id", Category: CategoryLint, DefaultSeverity: RuleSeverityWarning, DefaultPlacement: PlacementSummary, Fixable: true, Phase: 11, Scope: ScopeWorkspace},
	{ID: RuleIndentation, Name: "indentation", Category: CategoryFormat, DefaultSeverity: RuleSeverityInfo, DefaultPlacement: PlacementSummary, Fixable: true, Phase: 12, Scope: ScopeUnit},
	{ID: RuleBeginPlacement, Name: "begin-placement", Category: CategoryFormat, DefaultSeverity: RuleSeverityInfo, DefaultPlacement: PlacementSummary, Fixable: true, Phase: 12, Scope: ScopeUnit},
	{ID: RuleSpacing, Name: "spacing", Category: CategoryFormat, DefaultSeverity: RuleSeverityInfo, DefaultPlacement: PlacementSummary, Fixable: true, Phase: 12, Scope: ScopeUnit},
	{ID: RuleKeywordCasing, Name: "keyword-casing", Category: CategoryFormat, DefaultSeverity: RuleSeverityInfo, DefaultPlacement: PlacementSummary, Fixable: true, Phase: 12, Scope: ScopeUnit},
	{ID: RuleBlankLinesAndSemicols, Name: "blank-lines-and-semicolons", Category: CategoryFormat, DefaultSeverity: RuleSeverityInfo, DefaultPlacement: PlacementSummary, Fixable: true, Phase: 12, Scope: ScopeUnit},
	{ID: RuleCommentedCode, Name: "commented-code", Category: CategoryCleanup, DefaultSeverity: RuleSeverityInfo, DefaultPlacement: PlacementSummary, Fixable: true, Phase: 12, Scope: ScopeUnit},
	{ID: RuleNumericIDUniqueness, Name: "numeric-id-uniqueness", Category: CategoryRefactor, DefaultSeverity: RuleSeverityError, DefaultPlacement: PlacementInline, Fixable: true, Phase: 0, Scope: ScopeWorkspace},
	{ID: RuleDuplicateName, Name: "duplicate-name", Category: CategoryCleanup, DefaultSeverity: RuleSeverityError, DefaultPlacement: PlacementInline, Fixable: true, Phase: 1, Scope: ScopeObject},
	{ID: RuleStringPlaceholders, Name: "string-placeholders", Category: CategoryLint, DefaultSeverity: RuleSeverityWarning, DefaultPlacement: PlacementInline, Fixable: false, Phase: 14, Scope: ScopeUnit},
	{ID: RuleCalcDateFormula, Name: "calcdate-formula", Category: CategoryLint, DefaultSeverity: RuleSeverityWarning, DefaultPlacement: PlacementInline, Fixable: true, Phase: 14, Scope: ScopeUnit},
	{ID: RuleRecordAccess, Name: "record-access", Category: CategoryLint, DefaultSeverity: RuleSeverityWarning, DefaultPlacement: PlacementInline, Fixable: true, Phase: 14, Scope: ScopeUnit},
	{ID: RuleSetRangeFilter, Name: "setrange-filter", Category: CategoryLint, DefaultSeverity: RuleSeverityWarning, DefaultPlacement: PlacementInline, Fixable: false, Phase: 14, Scope: ScopeUnit},
	{ID: RuleOptionCaptionCount, Name: "option-caption-count", Category: CategoryLint, DefaultSeverity: RuleSeverityWarning, DefaultPlacement: PlacementInline, Fixable: false, Phase: 14, Scope: ScopeObject},
	{ID: RuleEventSignature, Name: "event-signature", Category: CategoryLint, DefaultSeverity: RuleSeverityWarning, DefaultPlacement: PlacementInline, Fixable: true, Phase: 13, Scope: ScopeUnit},
	{ID: RuleCommitComment, Name: "commit-comment", Category: CategoryLint, DefaultSeverity: RuleSeverityWarning, DefaultPlacement: PlacementSummary, Fixable: false, Phase: 14, Scope: ScopeUnit},
	{ID: RuleUnusedLocalProc, Name: "unused-local-proc", Category: CategoryLint, DefaultSeverity: RuleSeverityWarning, DefaultPlacement: PlacementSummary, Fixable: false, Unnecessary: true, Phase: 14, Scope: ScopeObject},
	{ID: RuleUnreachableCode, Name: "unreachable-code", Category: CategoryLint, DefaultSeverity: RuleSeverityWarning, DefaultPlacement: PlacementInline, Fixable: false, Unnecessary: true, Phase: 14, Scope: ScopeUnit},
	{ID: RuleStringTruncation, Name: "string-truncation", Category: CategoryLint, DefaultSeverity: RuleSeverityWarning, DefaultPlacement: PlacementInline, Fixable: false, Phase: 14, Scope: ScopeWorkspace},
	{ID: RuleCalcFieldsTarget, Name: "calcfields-target", Category: CategoryLint, DefaultSeverity: RuleSeverityWarning, DefaultPlacement: PlacementInline, Fixable: false, Phase: 14, Scope: ScopeWorkspace},
	{ID: RuleTransferFields, Name: "transfer-fields", Category: CategoryLint, DefaultSeverity: RuleSeverityWarning, DefaultPlacement: PlacementInline, Fixable: false, Phase: 14, Scope: ScopeWorkspace},
	{ID: RuleFlowFilterAssign, Name: "flowfilter-assign", Category: CategoryLint, DefaultSeverity: RuleSeverityWarning, DefaultPlacement: PlacementInline, Fixable: false, Phase: 14, Scope: ScopeWorkspace},
	{ID: RuleRecordGetArgs, Name: "record-get-args", Category: CategoryLint, DefaultSeverity: RuleSeverityWarning, DefaultPlacement: PlacementInline, Fixable: false, Phase: 14, Scope: ScopeWorkspace},
	{ID: RuleFilterMask, Name: "filter-mask", Category: CategoryLint, DefaultSeverity: RuleSeverityWarning, DefaultPlacement: PlacementInline, Fixable: false, Phase: 14, Scope: ScopeUnit},
	{ID: RuleRelationLength, Name: "relation-length", Category: CategoryLint, DefaultSeverity: RuleSeverityWarning, DefaultPlacement: PlacementInline, Fixable: false, Phase: 14, Scope: ScopeWorkspace},
	{ID: RuleFlowFieldAssign, Name: "flowfield-assign", Category: CategoryLint, DefaultSeverity: RuleSeverityWarning, DefaultPlacement: PlacementInline, Fixable: false, Phase: 14, Scope: ScopeWorkspace},
	{ID: RuleTempTrigger, Name: "temp-trigger", Category: CategoryLint, DefaultSeverity: RuleSeverityWarning, DefaultPlacement: PlacementInline, Fixable: false, Phase: 14, Scope: ScopeUnit},
	{ID: RuleEventContract, Name: "event-contract", Category: CategoryLint, DefaultSeverity: RuleSeverityError, DefaultPlacement: PlacementInline, Fixable: false, Phase: 14, Scope: ScopeWorkspace},
	{ID: RuleIsHandledReset, Name: "ishandled-reset", Category: CategoryLint, DefaultSeverity: RuleSeverityWarning, DefaultPlacement: PlacementInline, Fixable: false, Phase: 14, Scope: ScopeUnit},
	{ID: RuleEmptyAction, Name: "empty-action", Category: CategoryLint, DefaultSeverity: RuleSeverityWarning, DefaultPlacement: PlacementInline, Fixable: false, Phase: 14, Scope: ScopeObject},
	{ID: RuleUnresolvedIdent, Name: "unresolved-identifier", Category: CategoryLint, DefaultSeverity: RuleSeverityError, DefaultPlacement: PlacementInline, Fixable: false, Phase: 14, Scope: ScopeWorkspace},
	{ID: RuleCallSignature, Name: "call-signature", Category: CategoryLint, DefaultSeverity: RuleSeverityError, DefaultPlacement: PlacementInline, Fixable: false, Phase: 14, Scope: ScopeWorkspace},
	{ID: RuleTypeMismatch, Name: "type-mismatch", Category: CategoryLint, DefaultSeverity: RuleSeverityError, DefaultPlacement: PlacementInline, Fixable: false, Phase: 14, Scope: ScopeWorkspace},
	{ID: RuleDeclIntegrity, Name: "decl-integrity", Category: CategoryLint, DefaultSeverity: RuleSeverityError, DefaultPlacement: PlacementInline, Fixable: false, Phase: 14, Scope: ScopeObject},
	{ID: RuleMetadataRefs, Name: "metadata-refs", Category: CategoryLint, DefaultSeverity: RuleSeverityError, DefaultPlacement: PlacementInline, Fixable: false, Phase: 14, Scope: ScopeWorkspace},
	{ID: RuleSyntaxErrors, Name: "syntax-errors", Category: CategoryLint, DefaultSeverity: RuleSeverityError, DefaultPlacement: PlacementInline, Fixable: false, Phase: 14, Scope: ScopeUnit},
}

// ruleMetaIndex maps a canonical rule code to its position in ruleMetaTable.
var ruleMetaIndex = indexRuleMeta(ruleMetaTable)

func indexRuleMeta(table []RuleMeta) map[string]int {
	idx := make(map[string]int, len(table))
	for i, m := range table {
		idx[m.ID] = i
	}
	return idx
}

// AllRuleCodes lists every built-in rule code in registry order.
var AllRuleCodes = ruleCodesFromRegistry()

func ruleCodesFromRegistry() []string {
	codes := make([]string, len(ruleMetaTable))
	for i, m := range ruleMetaTable {
		codes[i] = m.ID
	}
	return codes
}

// AllRuleMeta returns a copy of the metadata of every built-in rule in registry
// order. Callers may modify the returned slice without affecting the registry.
func AllRuleMeta() []RuleMeta {
	out := make([]RuleMeta, len(ruleMetaTable))
	copy(out, ruleMetaTable)
	return out
}

// LookupRuleMeta returns a copy of the metadata of a built-in rule. The code is
// normalized with strings.ToUpper(strings.TrimSpace(code)), exactly like
// IsKnownRuleCode, and ok is false for unknown codes. Modifying the returned
// value does not affect the registry.
func LookupRuleMeta(code string) (meta RuleMeta, ok bool) {
	i, ok := ruleMetaIndex[strings.ToUpper(strings.TrimSpace(code))]
	if !ok {
		return RuleMeta{}, false
	}
	return ruleMetaTable[i], true
}
