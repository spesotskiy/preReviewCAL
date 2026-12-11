package config

import "testing"

func TestFileNamingFormatAndParse(t *testing.T) {
	cfg := Default()

	cases := []struct {
		objType  string
		id       int
		name     string
		expected string
	}{
		{"Table", 32, "Item Ledger Entry", "t32 - Item Ledger Entry.txt"},
		{"Page", 38, "Item Ledger Entries", "p38 - Item Ledger Entries.txt"},
		{"XMLport", 50000, "Export Items", "x50000 - Export Items.txt"},
		{"Codeunit", 50010, "Sales Helper", "c50010 - Sales Helper.txt"},
		{"Report", 50020, "Inventory Valuation", "r50020 - Inventory Valuation.txt"},
		{"Query", 50030, "Open Entries", "q50030 - Open Entries.txt"},
		{"MenuSuite", 1090, "Company", "m1090 - Company.txt"},
	}

	for _, tc := range cases {
		got := cfg.FileNaming.FormatFilename(tc.objType, tc.id, tc.name)
		if got != tc.expected {
			t.Fatalf("FormatFilename(%s, %d, %s) = %q, want %q", tc.objType, tc.id, tc.name, got, tc.expected)
		}
		typ, id, name, ok := cfg.FileNaming.ParseFilename(got)
		if !ok {
			t.Fatalf("ParseFilename(%q) failed", got)
		}
		if typ != tc.objType || id != tc.id || name != tc.name {
			t.Fatalf("ParseFilename(%q) = (%q, %d, %q), want (%q, %d, %q)", got, typ, id, name, tc.objType, tc.id, tc.name)
		}
	}
}

func TestConfigPartialOverride(t *testing.T) {
	raw := []byte(`{
		"fileNaming": {
			"template": "{prefix}_{id}_{name}.txt",
			"typePrefixes": { "Table": "TAB" }
		},
		"rules": {
			"CAL005": { "enabled": false },
			"CAL010": { "suffix": "Loc" }
		}
	}`)
	cfg, err := Parse(raw)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if cfg.IsRuleEnabled(RuleNoWith) {
		t.Fatalf("expected CAL005 disabled")
	}
	if !cfg.IsRuleEnabled(RuleUnusedLocalVar) {
		t.Fatalf("expected CAL001 enabled by default")
	}
	if cfg.LocalVarSuffix() != "Loc" {
		t.Fatalf("expected suffix Loc, got %q", cfg.LocalVarSuffix())
	}
	got := cfg.FileNaming.FormatFilename("Table", 32, "Item Ledger Entry")
	if got != "TAB_32_Item Ledger Entry.txt" {
		t.Fatalf("got %q", got)
	}
	if cfg.Diff.MaxOldFunctionLines != 50 {
		t.Fatalf("expected default MaxOldFunctionLines=50, got %d", cfg.Diff.MaxOldFunctionLines)
	}
}

func TestDiffConfigMaxOldFunctionLinesZero(t *testing.T) {
	cfg, err := Parse([]byte(`{ "diff": { "maxOldFunctionLines": 0 } }`))
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if cfg.Diff.MaxOldFunctionLines != 0 {
		t.Fatalf("expected explicit 0 to override default, got %d", cfg.Diff.MaxOldFunctionLines)
	}
}

func TestConfigMaxLineLength(t *testing.T) {
	if got := Default().MaxLineLengthValue(); got != DefaultMaxLineLength {
		t.Fatalf("default MaxLineLength = %d, want %d", got, DefaultMaxLineLength)
	}
	cfgZero, err := Parse([]byte(`{ "maxLineLength": 0 }`))
	if err != nil {
		t.Fatalf("Parse(0) failed: %v", err)
	}
	if cfgZero.MaxLineLengthValue() != 0 {
		t.Fatalf("explicit 0 must disable limit, got %d", cfgZero.MaxLineLengthValue())
	}
	cfgCustom, err := Parse([]byte(`{ "maxLineLength": 100 }`))
	if err != nil {
		t.Fatalf("Parse(100) failed: %v", err)
	}
	if cfgCustom.MaxLineLengthValue() != 100 {
		t.Fatalf("custom maxLineLength = %d, want 100", cfgCustom.MaxLineLengthValue())
	}
	if _, err := Parse([]byte(`{ "maxLineLength": -1 }`)); err == nil {
		t.Fatalf("negative maxLineLength must fail validation")
	}
}

func TestReviewConfigDefaultsAndOverrides(t *testing.T) {
	def := Default()
	if def.Review.DefaultPlacement != PlacementSummary {
		t.Fatalf("default placement = %q, want %q", def.Review.DefaultPlacement, PlacementSummary)
	}
	if def.Review.MaxInlineComments != DefaultMaxInlineComments {
		t.Fatalf("default maxInlineComments = %d, want %d", def.Review.MaxInlineComments, DefaultMaxInlineComments)
	}
	if def.Review.ResolvedPolicy != ResolvedPolicyAutoResolve {
		t.Fatalf("default resolvedPolicy = %q, want %q", def.Review.ResolvedPolicy, ResolvedPolicyAutoResolve)
	}
	if !def.Review.ShouldPostSummaryWhenClean() {
		t.Fatalf("default postSummaryWhenClean must be true")
	}
	if def.Review.FailOn != FailOnError {
		t.Fatalf("default failOn = %q, want %q", def.Review.FailOn, FailOnError)
	}
	if def.RulePlacement(RuleSetRangeFilter) != PlacementInline {
		t.Fatalf("CAL053 default placement = %q, want inline", def.RulePlacement(RuleSetRangeFilter))
	}
	if def.RulePlacement(RuleIndentation) != PlacementSummary {
		t.Fatalf("CAL030 default placement = %q, want summary", def.RulePlacement(RuleIndentation))
	}

	raw := []byte(`{
		"review": {
			"defaultPlacement": "ignore",
			"maxInlineComments": 0,
			"resolvedPolicy": "delete-empty",
			"postSummaryWhenClean": false,
			"failOn": "inline"
		},
		"rules": {
			"CAL030": { "placement": "inline" },
			"CAL053": { "placement": "summary" },
			"CAL056": { "placement": "ignore" }
		}
	}`)
	cfg, err := Parse(raw)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if cfg.Review.MaxInlineComments != 0 {
		t.Fatalf("explicit 0 maxInlineComments = %d, want 0", cfg.Review.MaxInlineComments)
	}
	if cfg.Review.ResolvedPolicy != ResolvedPolicyDeleteEmpty {
		t.Fatalf("resolvedPolicy = %q, want delete-empty", cfg.Review.ResolvedPolicy)
	}
	if cfg.Review.ShouldPostSummaryWhenClean() {
		t.Fatalf("postSummaryWhenClean = true, want false")
	}
	if cfg.Review.FailOn != FailOnInline {
		t.Fatalf("failOn = %q, want inline", cfg.Review.FailOn)
	}
	if cfg.RulePlacement(RuleIndentation) != PlacementInline {
		t.Fatalf("CAL030 override placement = %q, want inline", cfg.RulePlacement(RuleIndentation))
	}
	if cfg.RulePlacement(RuleSetRangeFilter) != PlacementSummary {
		t.Fatalf("CAL053 override placement = %q, want summary", cfg.RulePlacement(RuleSetRangeFilter))
	}
	if cfg.RulePlacement(RuleCommitComment) != PlacementIgnore {
		t.Fatalf("CAL056 override placement = %q, want ignore", cfg.RulePlacement(RuleCommitComment))
	}
	if cfg.RulePlacement("CAL999") != PlacementIgnore {
		t.Fatalf("unknown rule should inherit defaultPlacement=ignore, got %q", cfg.RulePlacement("CAL999"))
	}

	invalidCases := []string{
		`{ "review": { "defaultPlacement": "bogus" } }`,
		`{ "review": { "maxInlineComments": -5 } }`,
		`{ "review": { "resolvedPolicy": "nuke" } }`,
		`{ "review": { "failOn": "warn" } }`,
		`{ "review": { "warnExitCode": 1 } }`,
		`{ "review": { "warnExitCode": 2 } }`,
		`{ "review": { "warnExitCode": 126 } }`,
		`{ "review": { "warnExitCode": -1 } }`,
		`{ "rules": { "CAL001": { "placement": "top" } } }`,
		`{ "rules": { "CAL053": { "severity": "critical" } } }`,
	}
	for _, tc := range invalidCases {
		if _, err := Parse([]byte(tc)); err == nil {
			t.Errorf("expected validation error for %s", tc)
		}
	}

	sevCfg, err := Parse([]byte(`{
		"review": { "warnExitCode": 10 },
		"rules": { "CAL053": { "severity": "error" } }
	}`))
	if err != nil {
		t.Fatalf("Parse warnExitCode/severity failed: %v", err)
	}
	if sevCfg.Review.WarnExitCode != 10 {
		t.Fatalf("WarnExitCode = %d, want 10", sevCfg.Review.WarnExitCode)
	}
	if got := sevCfg.RuleSeverity(RuleSetRangeFilter, "warning"); got != "error" {
		t.Fatalf("RuleSeverity(CAL053) = %q, want error", got)
	}
	if got := sevCfg.RuleSeverity(RuleCalcDateFormula, "warning"); got != "warning" {
		t.Fatalf("RuleSeverity(CAL051) fallback = %q, want warning", got)
	}
}

func TestConfigLanguage(t *testing.T) {
	if got := Default().LanguageValue(); got != LanguageRUS {
		t.Fatalf("default LanguageValue() = %q, want %q", got, LanguageRUS)
	}
	var nilCfg *Config
	if got := nilCfg.LanguageValue(); got != LanguageRUS {
		t.Fatalf("nil config LanguageValue() = %q, want %q", got, LanguageRUS)
	}

	validCases := []struct {
		raw  string
		want string
	}{
		{`{ "language": "enu" }`, LanguageENU},
		{`{ "language": "ENU" }`, LanguageENU},
		{`{ "language": "  rus " }`, LanguageRUS},
		{`{ "language": "Rus" }`, LanguageRUS},
		{`{}`, DefaultLanguage},
	}
	for _, tc := range validCases {
		cfg, err := Parse([]byte(tc.raw))
		if err != nil {
			t.Fatalf("Parse(%s) failed: %v", tc.raw, err)
		}
		if got := cfg.LanguageValue(); got != tc.want {
			t.Fatalf("Parse(%s).LanguageValue() = %q, want %q", tc.raw, got, tc.want)
		}
	}

	for _, bad := range []string{"ru", "en", "deu"} {
		if _, err := Parse([]byte(`{ "language": "` + bad + `" }`)); err == nil {
			t.Errorf("language %q must fail validation", bad)
		}
	}

	if got, ok := NormalizeLanguage(" enu "); !ok || got != LanguageENU {
		t.Fatalf("NormalizeLanguage(\" enu \") = (%q, %v), want (\"enu\", true)", got, ok)
	}
	if got, ok := NormalizeLanguage("rus"); !ok || got != LanguageRUS {
		t.Fatalf("NormalizeLanguage(\"rus\") = (%q, %v), want (\"rus\", true)", got, ok)
	}
	if got, ok := NormalizeLanguage("deu"); ok || got != "" {
		t.Fatalf("NormalizeLanguage(\"deu\") = (%q, %v), want (\"\", false)", got, ok)
	}
}

func TestRepoConfigFileParsesCleanly(t *testing.T) {
	cfg, err := Load("../../.prereviewcal.json")
	if err != nil {
		t.Fatalf("Load(.prereviewcal.json) failed: %v", err)
	}
	if cfg.Review.MaxInlineComments != 20 {
		t.Fatalf("repo config maxInlineComments = %d, want 20", cfg.Review.MaxInlineComments)
	}
	if cfg.RulePlacement(RuleNumericIDUniqueness) != PlacementInline {
		t.Fatalf("CAL040 must be inline in repo config")
	}
	if cfg.LanguageValue() != LanguageRUS {
		t.Fatalf("repo config LanguageValue() = %q, want %q", cfg.LanguageValue(), LanguageRUS)
	}
	// Repo config must ship the TEST/ suffix exclusion for CAL010 / CAL011.
	for _, code := range []string{RuleLocalVarSuffix, RuleParamSuffix} {
		if got := cfg.RuleExcludePattern(code); got != DefaultSuffixExcludePattern {
			t.Fatalf("repo config rules.%s.excludePattern = %q, want %q", code, got, DefaultSuffixExcludePattern)
		}
		if cfg.IsRuleEnabledForFile(code, "TEST/c50100 - Test Obj.txt") {
			t.Fatalf("repo config must exclude TEST/ objects from %s", code)
		}
		if !cfg.IsRuleEnabledForFile(code, "NAV/c50100 - Prod Obj.txt") {
			t.Fatalf("repo config must keep %s enabled for NAV/ objects", code)
		}
	}
}

func TestSuffixExcludePatternDefaults(t *testing.T) {
	cfg := Default()
	for _, code := range []string{RuleLocalVarSuffix, RuleParamSuffix} {
		if got := cfg.RuleExcludePattern(code); got != DefaultSuffixExcludePattern {
			t.Fatalf("Default() rules.%s.excludePattern = %q, want %q", code, got, DefaultSuffixExcludePattern)
		}
	}
	// All other rules must have no path exclusion by default.
	for _, code := range AllRuleCodes {
		switch code {
		case RuleLocalVarSuffix, RuleParamSuffix:
			continue
		}
		if got := cfg.RuleExcludePattern(code); got != "" {
			t.Fatalf("Default() rules.%s.excludePattern = %q, want empty", code, got)
		}
	}
	// A nil config never excludes anything.
	var nilCfg *Config
	if nilCfg.RuleExcludePattern(RuleLocalVarSuffix) != "" {
		t.Fatalf("nil config must report no exclude pattern")
	}
	if nilCfg.IsRuleExcluded(RuleLocalVarSuffix, "TEST/c50100.txt") {
		t.Fatalf("nil config must not exclude files")
	}
	if !nilCfg.IsRuleEnabledForFile(RuleLocalVarSuffix, "TEST/c50100.txt") {
		t.Fatalf("nil config must keep rules enabled")
	}
	if nilCfg.ForFile("TEST/c50100.txt") != nilCfg {
		t.Fatalf("nil config ForFile must return the receiver")
	}
}

func TestSuffixExcludePatternParseSemantics(t *testing.T) {
	// Omitting "excludePattern" keeps the built-in TEST/ default.
	omitted, err := Parse([]byte(`{"rules":{"CAL010":{"suffix":"Loc"}}}`))
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if got := omitted.RuleExcludePattern(RuleLocalVarSuffix); got != DefaultSuffixExcludePattern {
		t.Fatalf("omitted excludePattern = %q, want default %q", got, DefaultSuffixExcludePattern)
	}
	if !omitted.IsRuleExcluded(RuleLocalVarSuffix, "TEST/c1.txt") {
		t.Fatalf("omitted excludePattern must keep excluding TEST/")
	}

	// An explicit "" clears (disables) the exclusion.
	cleared, err := Parse([]byte(`{"rules":{"CAL010":{"excludePattern":""},"CAL011":{"excludePattern":""}}}`))
	if err != nil {
		t.Fatalf("Parse(empty excludePattern) failed: %v", err)
	}
	for _, code := range []string{RuleLocalVarSuffix, RuleParamSuffix} {
		if got := cleared.RuleExcludePattern(code); got != "" {
			t.Fatalf("explicit \"\" rules.%s.excludePattern = %q, want empty", code, got)
		}
		if cleared.IsRuleExcluded(code, "TEST/c1.txt") {
			t.Fatalf("rules.%s must not exclude anything after clearing", code)
		}
		if !cleared.IsRuleEnabledForFile(code, "TEST/c1.txt") {
			t.Fatalf("rules.%s must stay enabled for TEST/ after clearing", code)
		}
	}

	// A custom regex overrides the default.
	custom, err := Parse([]byte(`{"rules":{"CAL011":{"excludePattern":"(^|/)Tests?/"}}}`))
	if err != nil {
		t.Fatalf("Parse(custom excludePattern) failed: %v", err)
	}
	if got := custom.RuleExcludePattern(RuleParamSuffix); got != `(^|/)Tests?/` {
		t.Fatalf("custom excludePattern = %q", got)
	}
	if !custom.IsRuleExcluded(RuleParamSuffix, "src/Tests/c1.txt") {
		t.Fatalf("custom pattern must match src/Tests/c1.txt")
	}
	if custom.IsRuleExcluded(RuleParamSuffix, "TEST/c1.txt") {
		t.Fatalf("custom pattern must replace the default, not extend it")
	}
	// CAL010 keeps its default independently of the CAL011 override.
	if !custom.IsRuleExcluded(RuleLocalVarSuffix, "TEST/c1.txt") {
		t.Fatalf("CAL010 must keep the default TEST/ exclusion")
	}

	for _, bad := range []string{
		`{"rules":{"CAL010":{"excludePattern":"(["}}}`,
		`{"rules":{"CAL011":{"excludePattern":"*"}}}`,
	} {
		if _, err := Parse([]byte(bad)); err == nil {
			t.Errorf("invalid excludePattern must fail validation: %s", bad)
		}
	}
}

func TestSuffixExcludePathMatching(t *testing.T) {
	cfg := Default()
	matching := []string{
		"TEST/c50100.txt",
		"test/sub/c50100.txt",
		`TEST\c50100.txt`,
		"./TEST/c50100.txt",
		`C:\Repo\TEST\c50100.txt`,
		"src/TEST/c50100.txt",
	}
	for _, p := range matching {
		for _, code := range []string{RuleLocalVarSuffix, RuleParamSuffix} {
			if !cfg.IsRuleExcluded(code, p) {
				t.Errorf("%s must be excluded for path %q", code, p)
			}
			if cfg.IsRuleEnabledForFile(code, p) {
				t.Errorf("%s must be disabled for path %q", code, p)
			}
		}
	}
	nonMatching := []string{
		"NAV/c50010.txt",
		"NAV/c50010 - Test Helper.txt",
		"NAV/TESTDATA/c50010.txt",
		"",
	}
	for _, p := range nonMatching {
		for _, code := range []string{RuleLocalVarSuffix, RuleParamSuffix} {
			if cfg.IsRuleExcluded(code, p) {
				t.Errorf("%s must NOT be excluded for path %q", code, p)
			}
			if !cfg.IsRuleEnabledForFile(code, p) {
				t.Errorf("%s must stay enabled for path %q", code, p)
			}
		}
	}

	// Rules without an excludePattern ignore the path entirely.
	if cfg.IsRuleExcluded(RuleKeywordCasing, "TEST/c50100.txt") {
		t.Fatalf("CAL033 has no excludePattern and must never be path-excluded")
	}

	// normalizeMatchPath: slash separators, cleaned, "" for empty/current dir.
	cases := []struct{ in, want string }{
		{"TEST\\a\\b.txt", "TEST/a/b.txt"},
		{"./TEST//a.txt", "TEST/a.txt"},
		{"", ""},
		{".", ""},
		{".\\", ""},
		{"../TEST/a.txt", "../TEST/a.txt"},
	}
	for _, tc := range cases {
		if got := normalizeMatchPath(tc.in); got != tc.want {
			t.Errorf("normalizeMatchPath(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestForFileDoesNotMutateReceiver(t *testing.T) {
	cfg := Default()
	perFile := cfg.ForFile("TEST/c50100 - Test Obj.txt")
	if perFile == cfg {
		t.Fatalf("ForFile(TEST/) must return a per-file copy")
	}
	for _, code := range []string{RuleLocalVarSuffix, RuleParamSuffix} {
		if perFile.IsRuleEnabled(code) {
			t.Fatalf("%s must be disabled in the per-file view", code)
		}
		if !cfg.IsRuleEnabled(code) {
			t.Fatalf("ForFile must never mutate the receiver (%s disabled there)", code)
		}
	}
	// Other rules and non-path settings are carried over unchanged.
	if !perFile.IsRuleEnabled(RuleKeywordCasing) || perFile.LocalVarSuffix() != "L" ||
		perFile.MaxLineLengthValue() != cfg.MaxLineLengthValue() {
		t.Fatalf("per-file view must keep other settings intact")
	}
	// The original config keeps working for other paths.
	if !cfg.IsRuleEnabledForFile(RuleLocalVarSuffix, "NAV/c50100 - Prod Obj.txt") {
		t.Fatalf("original config must still enforce CAL010 for NAV/")
	}
	if cfg.IsRuleEnabledForFile(RuleLocalVarSuffix, "TEST/c50100.txt") {
		t.Fatalf("original config must exclude TEST/")
	}

	// No match => the very same pointer (zero allocations).
	if got := cfg.ForFile("NAV/c50100.txt"); got != cfg {
		t.Fatalf("ForFile(NAV/) must return the receiver unchanged")
	}
	if got := cfg.ForFile(""); got != cfg {
		t.Fatalf("ForFile(\"\") must return the receiver unchanged")
	}
	// A rule excluded by pattern but disabled already is still a no-op copy case.
	off, err := Parse([]byte(`{"rules":{"CAL010":{"enabled":false},"CAL011":{"enabled":false}}}`))
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if got := off.ForFile("TEST/c50100.txt"); got != off {
		t.Fatalf("ForFile must not copy when no enabled rule matches")
	}
	// The per-file view is idempotent: CAL010/CAL011 are already disabled there,
	// so no enabled rule matches and the same pointer comes back.
	if again := perFile.ForFile("TEST/c50100.txt"); again != perFile {
		t.Fatalf("ForFile on an already excluded view must return it unchanged")
	}
}
