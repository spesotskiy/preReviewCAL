package rules

import "prereviewcal/internal/config"

// RuleMeta is the canonical metadata of a built-in rule. The data lives in
// internal/config (registry.go); this package re-exports it so rule code and
// its tests share the same single source of truth.
type RuleMeta = config.RuleMeta

// RuleCategory and RuleScope re-export the registry enums.
type (
	RuleCategory = config.RuleCategory
	RuleScope    = config.RuleScope
)

const (
	CategoryFormat   = config.CategoryFormat
	CategoryLint     = config.CategoryLint
	CategoryRefactor = config.CategoryRefactor
	CategoryCleanup  = config.CategoryCleanup

	ScopeUnit      = config.ScopeUnit
	ScopeObject    = config.ScopeObject
	ScopeWorkspace = config.ScopeWorkspace
)

// AllRuleMeta returns a copy of the metadata of every built-in rule in registry order.
func AllRuleMeta() []RuleMeta {
	return config.AllRuleMeta()
}

// LookupRuleMeta returns a copy of the metadata of the rule with the given code.
// The code is normalized like config.IsKnownRuleCode; ok is false for unknown codes.
func LookupRuleMeta(id string) (RuleMeta, bool) {
	return config.LookupRuleMeta(id)
}
