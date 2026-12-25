package rules

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/objectfile"
)

// registryRuleIDs lists every built-in rule constant. The registry must describe
// exactly this set, so a rule added to config.go without metadata fails here.
var registryRuleIDs = []string{
	config.RuleUnusedLocalVar, config.RuleUnusedGlobalVar, config.RuleUnusedParam,
	config.RuleLocalTextConst, config.RuleHardcodedTextConst, config.RuleTextConstSuffix, config.RuleNoWith,
	config.RuleLocalVarSuffix, config.RuleParamSuffix, config.RuleTempPrefix, config.RuleLocalVarOrder, config.RuleIdentifierCasing,
	config.RuleCallParens, config.RuleRedundantParens, config.RuleRunTrigger, config.RuleStrSubstNo, config.RuleFieldCaption, config.RuleObjectID, config.RuleIndentation,
	config.RuleBeginPlacement, config.RuleSpacing, config.RuleKeywordCasing,
	config.RuleBlankLinesAndSemicols, config.RuleCommentedCode,
	config.RuleNumericIDUniqueness, config.RuleDuplicateName,
	config.RuleStringPlaceholders, config.RuleCalcDateFormula, config.RuleRecordAccess,
	config.RuleSetRangeFilter, config.RuleOptionCaptionCount, config.RuleEventSignature,
	config.RuleCommitComment, config.RuleUnusedLocalProc, config.RuleUnreachableCode,
	config.RuleStringTruncation, config.RuleCalcFieldsTarget, config.RuleTransferFields,
	config.RuleFlowFilterAssign, config.RuleRecordGetArgs,
	config.RuleFilterMask, config.RuleRelationLength, config.RuleFlowFieldAssign, config.RuleTempTrigger, config.RuleEventContract, config.RuleIsHandledReset, config.RuleEmptyAction,
	config.RuleUnresolvedIdent, config.RuleCallSignature, config.RuleTypeMismatch, config.RuleDeclIntegrity, config.RuleMetadataRefs, config.RuleSyntaxErrors,
}

var readOnlyRuleIDs = []string{
	config.RuleStringPlaceholders,
	config.RuleSetRangeFilter, config.RuleOptionCaptionCount,
	config.RuleCommitComment, config.RuleUnusedLocalProc, config.RuleUnreachableCode,
	config.RuleStringTruncation, config.RuleCalcFieldsTarget, config.RuleTransferFields,
	config.RuleFlowFilterAssign, config.RuleRecordGetArgs,
	config.RuleFilterMask, config.RuleRelationLength, config.RuleFlowFieldAssign, config.RuleTempTrigger, config.RuleEventContract, config.RuleIsHandledReset, config.RuleEmptyAction,
	config.RuleUnresolvedIdent, config.RuleCallSignature, config.RuleTypeMismatch, config.RuleDeclIntegrity, config.RuleMetadataRefs, config.RuleSyntaxErrors,
}

var formatRuleIDs = []string{
	config.RuleIndentation, config.RuleBeginPlacement, config.RuleSpacing,
	config.RuleKeywordCasing, config.RuleBlankLinesAndSemicols,
}

var kebabNameRe = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
var ruleIDRe = regexp.MustCompile(`^CAL\d{3}$`)

func metaByID(t *testing.T, id string) RuleMeta {
	t.Helper()
	m, ok := LookupRuleMeta(id)
	if !ok {
		t.Fatalf("LookupRuleMeta(%q) not found", id)
	}
	return m
}

func TestRegistryCompleteness(t *testing.T) {
	all := AllRuleMeta()
	if len(all) != len(registryRuleIDs) {
		t.Fatalf("registry has %d rules, config declares %d rule constants", len(all), len(registryRuleIDs))
	}
	ids := make(map[string]bool, len(all))
	names := make(map[string]bool, len(all))
	for i, m := range all {
		if !ruleIDRe.MatchString(m.ID) {
			t.Errorf("rule %d: ID %q is not CALnnn", i, m.ID)
		}
		if ids[m.ID] {
			t.Errorf("duplicate rule ID %q", m.ID)
		}
		ids[m.ID] = true
		if !kebabNameRe.MatchString(m.Name) {
			t.Errorf("%s: Name %q is not kebab-case", m.ID, m.Name)
		}
		if names[m.Name] {
			t.Errorf("duplicate rule Name %q", m.Name)
		}
		names[m.Name] = true
		switch m.Category {
		case CategoryFormat, CategoryLint, CategoryRefactor, CategoryCleanup:
		default:
			t.Errorf("%s: invalid Category %q", m.ID, m.Category)
		}
		switch m.Scope {
		case ScopeUnit, ScopeObject, ScopeWorkspace:
		default:
			t.Errorf("%s: invalid Scope %q", m.ID, m.Scope)
		}
		switch m.DefaultSeverity {
		case config.RuleSeverityError, config.RuleSeverityWarning, config.RuleSeverityInfo:
		default:
			t.Errorf("%s: invalid DefaultSeverity %q", m.ID, m.DefaultSeverity)
		}
		switch m.DefaultPlacement {
		case config.PlacementInline, config.PlacementSummary, config.PlacementIgnore:
		default:
			t.Errorf("%s: invalid DefaultPlacement %q", m.ID, m.DefaultPlacement)
		}
		if m.Phase < 0 {
			t.Errorf("%s: Phase must be >= 0, got %d", m.ID, m.Phase)
		}
		if !config.IsKnownRuleCode(m.ID) {
			t.Errorf("%s: config.IsKnownRuleCode = false", m.ID)
		}
	}
	for _, id := range registryRuleIDs {
		if !ids[id] {
			t.Errorf("rule constant %s has no registry entry", id)
		}
	}
	if got := config.AllRuleCodes; len(got) != len(all) {
		t.Fatalf("config.AllRuleCodes has %d entries, registry has %d", len(got), len(all))
	} else {
		for i := range got {
			if got[i] != all[i].ID {
				t.Errorf("AllRuleCodes[%d] = %q, registry order has %q", i, got[i], all[i].ID)
			}
		}
	}
}

func TestRegistryRulesDocumentedInRulesExamples(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(repoRoot(t), "RULES_EXAMPLES.md"))
	if err != nil {
		t.Fatalf("read RULES_EXAMPLES.md: %v", err)
	}
	doc := string(data)
	for _, m := range AllRuleMeta() {
		heading := regexp.MustCompile(`(?m)^#{2,4} ` + regexp.QuoteMeta(m.ID) + `\b`)
		if !heading.MatchString(doc) {
			t.Errorf("%s (%s) has no heading in RULES_EXAMPLES.md", m.ID, m.Name)
		}
	}
}

// sharedKeyRules maps rules that reuse another rule's i18n keys. CAL002 removes
// unused globals through the CAL001 removal helper and therefore emits the
// rule.cal001.* catalog entries.
var sharedKeyRules = map[string]string{
	config.RuleUnusedGlobalVar: "rule.cal001.",
}

func TestRegistryRulesHaveI18nEntries(t *testing.T) {
	keys := i18n.AllKeys()
	for _, m := range AllRuleMeta() {
		prefix := "rule." + strings.ToLower(m.ID) + "."
		if shared, ok := sharedKeyRules[m.ID]; ok {
			prefix = shared
		}
		found := false
		for _, key := range keys {
			if strings.HasPrefix(key, prefix) {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("%s (%s): no i18n catalog entry with prefix %q", m.ID, m.Name, prefix)
		}
	}
}

func TestRegistryMatchesConfigDefaults(t *testing.T) {
	cfg := config.Default()
	if len(cfg.Rules) != len(AllRuleMeta()) {
		t.Fatalf("config.Default has %d rules, registry has %d", len(cfg.Rules), len(AllRuleMeta()))
	}
	for _, m := range AllRuleMeta() {
		rc, ok := cfg.Rules[m.ID]
		if !ok {
			t.Errorf("%s missing from config.Default().Rules", m.ID)
			continue
		}
		if rc.Enabled == nil || !*rc.Enabled {
			t.Errorf("%s must be enabled by default", m.ID)
		}
		if rc.Placement != m.DefaultPlacement {
			t.Errorf("%s: config.Default placement %q, registry %q", m.ID, rc.Placement, m.DefaultPlacement)
		}
		if rc.Severity != "" {
			t.Errorf("%s: config.Default sets severity %q; the built-in DefaultSeverity must apply", m.ID, rc.Severity)
		}
		if got := config.DefaultRulePlacement(m.ID); got != m.DefaultPlacement {
			t.Errorf("%s: DefaultRulePlacement = %q, registry %q", m.ID, got, m.DefaultPlacement)
		}
	}
}

func TestDefaultPlacementInlineSet(t *testing.T) {
	wantInline := map[string]bool{
		config.RuleFilterMask: true, config.RuleRelationLength: true, config.RuleFlowFieldAssign: true, config.RuleTempTrigger: true, config.RuleEventContract: true, config.RuleIsHandledReset: true, config.RuleEmptyAction: true,
		config.RuleUnresolvedIdent: true, config.RuleCallSignature: true, config.RuleTypeMismatch: true, config.RuleDeclIntegrity: true, config.RuleMetadataRefs: true, config.RuleSyntaxErrors: true,
		config.RuleNoWith: true, config.RuleNumericIDUniqueness: true, config.RuleDuplicateName: true,
		config.RuleStringPlaceholders: true, config.RuleCalcDateFormula: true, config.RuleRecordAccess: true,
		config.RuleSetRangeFilter: true, config.RuleOptionCaptionCount: true, config.RuleEventSignature: true,
		config.RuleUnreachableCode: true, config.RuleStringTruncation: true, config.RuleCalcFieldsTarget: true,
		config.RuleTransferFields: true, config.RuleFlowFilterAssign: true, config.RuleRecordGetArgs: true,
	}
	for _, m := range AllRuleMeta() {
		if got := m.DefaultPlacement == config.PlacementInline; got != wantInline[m.ID] {
			t.Errorf("%s: inline default = %v, want %v", m.ID, got, wantInline[m.ID])
		}
	}
	if got := config.DefaultRulePlacement("CAL999"); got != config.PlacementSummary {
		t.Errorf("DefaultRulePlacement(unknown) = %q, want summary", got)
	}
}

func TestCategoryAndUnnecessaryInvariants(t *testing.T) {
	isFormat := map[string]bool{}
	for _, id := range formatRuleIDs {
		isFormat[id] = true
		if m := metaByID(t, id); m.Category != CategoryFormat {
			t.Errorf("%s must be CategoryFormat, got %q", id, m.Category)
		}
	}
	for _, m := range AllRuleMeta() {
		if !isFormat[m.ID] && m.Category == CategoryFormat {
			t.Errorf("%s must not be CategoryFormat (only CAL030-CAL034 are)", m.ID)
		}
	}
	if m := metaByID(t, config.RuleCommentedCode); m.Category == CategoryFormat {
		t.Errorf("CAL035 must not be CategoryFormat so editors publish it, got %q", m.Category)
	}

	wantUnnecessary := map[string]bool{
		config.RuleUnusedLocalVar: true, config.RuleUnusedGlobalVar: true, config.RuleUnusedParam: true,
		config.RuleUnusedLocalProc: true, config.RuleUnreachableCode: true,
	}
	for _, m := range AllRuleMeta() {
		if m.Unnecessary != wantUnnecessary[m.ID] {
			t.Errorf("%s: Unnecessary = %v, want %v", m.ID, m.Unnecessary, wantUnnecessary[m.ID])
		}
	}
	for _, id := range []string{config.RuleSetRangeFilter, config.RuleStringTruncation, config.RuleIndentation} {
		if metaByID(t, id).Unnecessary {
			t.Errorf("%s must not be Unnecessary", id)
		}
	}

	for _, id := range []string{config.RuleNoWith, config.RuleNumericIDUniqueness, config.RuleTextConstSuffix} {
		if m := metaByID(t, id); m.Category != CategoryRefactor || !m.Fixable {
			t.Errorf("%s: want CategoryRefactor and Fixable (excluded from source.fixAll), got %q fixable=%v", id, m.Category, m.Fixable)
		}
	}
	if m := metaByID(t, config.RuleLocalVarOrder); m.Category != CategoryLint || m.DefaultSeverity != config.RuleSeverityInfo || !m.Fixable {
		t.Errorf("CAL015: want CategoryLint, DefaultSeverity info and Fixable (opt-in source.fixAll), got %+v", m)
	}
}

func TestReadOnlyRulesAreNotFixable(t *testing.T) {
	for _, id := range readOnlyRuleIDs {
		m := metaByID(t, id)
		if m.Fixable {
			t.Errorf("%s is read-only but Fixable is true", id)
		}
		if m.Category != CategoryLint {
			t.Errorf("%s is read-only and must be CategoryLint, got %q", id, m.Category)
		}
	}
}

func TestPhaseOrderMatchesEngine(t *testing.T) {
	engineOrder := []string{
		config.RuleNumericIDUniqueness, config.RuleDuplicateName, config.RuleNoWith,
		config.RuleUnusedLocalVar, config.RuleLocalTextConst, config.RuleHardcodedTextConst, config.RuleTextConstSuffix,
		config.RuleUnusedGlobalVar, config.RuleUnusedParam,
		config.RuleLocalVarSuffix, config.RuleParamSuffix, config.RuleTempPrefix, config.RuleLocalVarOrder, config.RuleIdentifierCasing,
		config.RuleCallParens, config.RuleRedundantParens, config.RuleRunTrigger, config.RuleStrSubstNo, config.RuleFieldCaption, config.RuleObjectID,
		config.RuleCommentedCode, config.RuleKeywordCasing, config.RuleBlankLinesAndSemicols,
		config.RuleSpacing, config.RuleBeginPlacement, config.RuleIndentation,
		config.RuleEventSignature,
		config.RuleStringPlaceholders, config.RuleCalcDateFormula, config.RuleRecordAccess,
		config.RuleSetRangeFilter, config.RuleOptionCaptionCount,
		config.RuleCommitComment, config.RuleUnusedLocalProc, config.RuleUnreachableCode,
		config.RuleStringTruncation, config.RuleCalcFieldsTarget, config.RuleTransferFields,
		config.RuleFlowFilterAssign, config.RuleRecordGetArgs,
		config.RuleFilterMask, config.RuleRelationLength, config.RuleFlowFieldAssign, config.RuleTempTrigger, config.RuleIsHandledReset, config.RuleEmptyAction,
	}
	prev := -1
	for _, id := range engineOrder {
		m := metaByID(t, id)
		if m.Phase < prev {
			t.Errorf("%s: Phase %d runs before an earlier engine pass (previous %d)", id, m.Phase, prev)
		}
		prev = m.Phase
	}
	if metaByID(t, config.RuleLocalVarSuffix).Phase != metaByID(t, config.RuleParamSuffix).Phase {
		t.Errorf("CAL010 and CAL011 share engine Pass 5 and must have the same Phase")
	}
	for _, id := range append(append([]string{}, formatRuleIDs...), config.RuleCommentedCode) {
		if metaByID(t, id).Phase != metaByID(t, config.RuleIndentation).Phase {
			t.Errorf("%s must share the format pass Phase", id)
		}
	}
	for _, id := range readOnlyRuleIDs {
		if metaByID(t, id).Phase != metaByID(t, config.RuleUnreachableCode).Phase {
			t.Errorf("%s must share the read-only checks Phase", id)
		}
	}
	if m := metaByID(t, config.RuleEventSignature); !m.Fixable || m.Phase >= metaByID(t, config.RuleUnreachableCode).Phase {
		t.Errorf("CAL055 must be Fixable and run before read-only Pass 10 checks, got fixable=%v phase=%d", m.Fixable, m.Phase)
	}
}

func TestScopeAssignments(t *testing.T) {
	wantWorkspace := map[string]bool{
		config.RuleObjectID: true, config.RuleRelationLength: true, config.RuleFlowFieldAssign: true,
		config.RuleEventContract: true, config.RuleUnresolvedIdent: true, config.RuleCallSignature: true,
		config.RuleTypeMismatch: true, config.RuleMetadataRefs: true,
		config.RuleNoWith: true, config.RuleNumericIDUniqueness: true,
		config.RuleStringTruncation: true, config.RuleCalcFieldsTarget: true,
		config.RuleTransferFields: true, config.RuleFlowFilterAssign: true,
		config.RuleRecordGetArgs: true,
	}
	for _, m := range AllRuleMeta() {
		if got := m.Scope == ScopeWorkspace; got != wantWorkspace[m.ID] {
			t.Errorf("%s: workspace scope = %v, want %v", m.ID, got, wantWorkspace[m.ID])
		}
	}
}

// TestFixableMatchesEmittedFixes checks the static Fixable flag against the
// golden corpus: a rule that emits an applied fix must be Fixable, and read-only
// rules must never report a fixed diagnostic.
func TestFixableMatchesEmittedFixes(t *testing.T) {
	root := repoRoot(t)
	cfg := config.Default()
	ws := objectfile.NewWorkspaceIndex(filepath.Join(root, "testdata", "symbols"), cfg.FileNaming)

	casesDir := filepath.Join(root, "testdata", "cases")
	entries, err := os.ReadDir(casesDir)
	if err != nil {
		t.Fatalf("read testdata/cases: %v", err)
	}
	fixedSeen := map[string]bool{}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		inputDir := filepath.Join(casesDir, entry.Name(), "input")
		inFiles, err := os.ReadDir(inputDir)
		if err != nil {
			continue
		}
		for _, f := range inFiles {
			if f.IsDir() || !strings.HasSuffix(strings.ToLower(f.Name()), ".txt") {
				continue
			}
			data, err := os.ReadFile(filepath.Join(inputDir, f.Name()))
			if err != nil {
				t.Fatalf("read %s/%s: %v", entry.Name(), f.Name(), err)
			}
			res, err := Process(data, cfg, ws)
			if err != nil {
				t.Fatalf("Process(%s/%s): %v", entry.Name(), f.Name(), err)
			}
			for _, d := range res.Diagnostics {
				m, ok := LookupRuleMeta(d.Rule)
				if !ok {
					t.Errorf("%s/%s: diagnostic for unregistered rule %q", entry.Name(), f.Name(), d.Rule)
					continue
				}
				if !d.Fixed {
					continue
				}
				fixedSeen[d.Rule] = true
				if !m.Fixable {
					t.Errorf("%s/%s: %s reported a fixed diagnostic but Fixable is false", entry.Name(), f.Name(), d.Rule)
				}
			}
		}
	}
	for _, id := range readOnlyRuleIDs {
		if fixedSeen[id] {
			t.Errorf("read-only rule %s produced a fixed diagnostic", id)
		}
	}
	if len(fixedSeen) < 10 {
		t.Errorf("golden corpus exercised only %d fixable rules, test would be weak", len(fixedSeen))
	}
}

func TestLookupRejectsUnknownAndMalformedCodes(t *testing.T) {
	for _, code := range []string{
		"", "   ", "CAL000", "CAL042", "CAL064", "CAL999", "INVALID",
		"CAL1", "CAL0011", "CAL 001", "C001", "CAL001X",
	} {
		if _, ok := LookupRuleMeta(code); ok {
			t.Errorf("LookupRuleMeta(%q) = found, want not found", code)
		}
		if config.IsKnownRuleCode(code) {
			t.Errorf("config.IsKnownRuleCode(%q) = true, want false", code)
		}
	}
}

// TestLookupCodeNormalization documents the contract shared with
// config.IsKnownRuleCode: codes are trimmed and upper-cased before lookup.
func TestLookupCodeNormalization(t *testing.T) {
	for _, code := range []string{"cal001", " CAL053 \t", "Cal063"} {
		m, ok := LookupRuleMeta(code)
		if !ok {
			t.Errorf("LookupRuleMeta(%q) not found, want normalized match", code)
			continue
		}
		if m.ID != strings.ToUpper(strings.TrimSpace(code)) {
			t.Errorf("LookupRuleMeta(%q).ID = %q", code, m.ID)
		}
		if !config.IsKnownRuleCode(code) {
			t.Errorf("config.IsKnownRuleCode(%q) = false, want true", code)
		}
	}
}

func TestLookupReturnsIsolatedCopies(t *testing.T) {
	orig := metaByID(t, config.RuleNoWith)

	m := metaByID(t, config.RuleNoWith)
	m.Category = "mutated"
	m.Phase = 999
	m.Fixable = false
	m.Scope = "bogus"
	m.DefaultPlacement = config.PlacementIgnore
	if again := metaByID(t, config.RuleNoWith); again != orig {
		t.Fatalf("mutating a LookupRuleMeta result changed the registry: got %+v, want %+v", again, orig)
	}

	all := AllRuleMeta()
	all[0].ID = "CAL999"
	all[0].Name = "mutated"
	all = all[:0]
	fresh := AllRuleMeta()
	if len(fresh) != len(registryRuleIDs) || fresh[0].ID != config.RuleUnusedLocalVar || fresh[0].Name != "unused-local-var" {
		t.Fatalf("mutating an AllRuleMeta result changed the registry: %+v", fresh[0])
	}
}

func TestRegistryConcurrentReads(t *testing.T) {
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				if _, ok := LookupRuleMeta(config.RuleNoWith); !ok {
					t.Error("LookupRuleMeta(CAL005) not found")
					return
				}
				if n := len(AllRuleMeta()); n != len(registryRuleIDs) {
					t.Errorf("AllRuleMeta returned %d rules", n)
					return
				}
				if !config.IsKnownRuleCode(config.RuleRecordGetArgs) {
					t.Error("IsKnownRuleCode(CAL063) = false")
					return
				}
			}
		}()
	}
	wg.Wait()
}
