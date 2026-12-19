package config

import (
	"reflect"
	"strings"
	"testing"
)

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

func TestTemplateExtension(t *testing.T) {
	for _, tc := range []struct{ template, want string }{
		{"", ".txt"}, {"{prefix}{id} - {name}.txt", ".txt"},
		{"{type}-{id}.object.NAVobj", ".navobj"}, {"{prefix}{id}.ДАТ", ".дат"},
		{"{name}", ".txt"}, {"{id}.{name}", ".txt"}, {"{id}.bad ext", ".txt"},
	} {
		naming := FileNamingConfig{Template: tc.template}
		if got := naming.Extension(); got != tc.want || !naming.IsObjectFile("copy"+tc.want) {
			t.Fatalf("template %q: extension %q, want %q", tc.template, got, tc.want)
		}
		for _, name := range []string{"copy.cal", "copy", "copy" + tc.want + ".bak"} {
			if naming.IsObjectFile(name) {
				t.Fatalf("template %q unexpectedly accepted %q", tc.template, name)
			}
		}
	}
}

func TestObjectFilenameExtensions(t *testing.T) {
	naming := Default().FileNaming
	for _, ext := range []string{".txt", ".navobj", ".part.obj"} {
		naming.Template = "{prefix}{id} - {name}" + ext
		want := "t18 - Customer" + ext
		if got := naming.FormatFilename("Table", 18, "Customer"); got != want {
			t.Fatalf("export filename = %q, want %q", got, want)
		}
		typ, id, name, ok := naming.ParseFilename(strings.ToUpper(want))
		if !ok || typ != "Table" || id != 18 || name != "CUSTOMER" {
			t.Fatalf("%q: got (%q, %d, %q, %t)", want, typ, id, name, ok)
		}
		for _, path := range []string{"t18 - Customer.cal", "t18 - Customer.xml", "notes" + ext, want + ".bak", "t18 - Customer.txt", "t18 - Customer.obj"} {
			if _, _, _, ok := naming.ParseFilename(path); path != want && ok {
				t.Fatalf("template %q accepted %q", naming.Template, path)
			}
		}
	}
}

func TestFileNamingCaseOverride(t *testing.T) {
	cfg, err := Parse([]byte("{\"fileNaming\":{\"typePrefixes\":{\"table\":\"TAB\"}}}"))
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.FileNaming.FormatFilename("Table", 18, "Customer"); got != "TAB18 - Customer.txt" {
		t.Fatal(got)
	}
	if _, _, _, ok := cfg.FileNaming.ParseFilename("t18 - Customer.txt"); ok {
		t.Fatal("old prefix still matches")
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
	if def.RulePlacement(RuleNoWith) != PlacementInline {
		t.Fatalf("CAL005 default placement = %q, want inline", def.RulePlacement(RuleNoWith))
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
	if cfg.Review.MaxInlineComments != 7 {
		t.Fatalf("repo config maxInlineComments = %d, want 7", cfg.Review.MaxInlineComments)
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

// ruleSnapshot is a fully value-typed copy of RuleConfig used to prove that
// ApplyRuleFilter never mutates config state on error paths.
type ruleSnapshot struct {
	enabledSet   bool
	enabled      bool
	suffix       string
	indentSize   int
	renameSuffix string
	placement    string
	severity     string
	exclude      string
}

func snapshotRules(cfg *Config) map[string]ruleSnapshot {
	out := make(map[string]ruleSnapshot, len(cfg.Rules))
	for code, rc := range cfg.Rules {
		s := ruleSnapshot{
			suffix:       rc.Suffix,
			indentSize:   rc.IndentSize,
			renameSuffix: rc.RenameSuffix,
			placement:    rc.Placement,
			severity:     rc.Severity,
			exclude:      rc.ExcludePattern,
		}
		if rc.Enabled != nil {
			s.enabledSet = true
			s.enabled = *rc.Enabled
		}
		out[code] = s
	}
	return out
}

func assertRulesUnchanged(t *testing.T, cfg *Config, want map[string]ruleSnapshot) {
	t.Helper()
	if got := snapshotRules(cfg); !reflect.DeepEqual(got, want) {
		t.Fatalf("config rules must not be mutated on error paths:\ngot  %+v\nwant %+v", got, want)
	}
}

func TestMaxInlineCommentsDefaultIsSeven(t *testing.T) {
	if DefaultMaxInlineComments != 7 {
		t.Fatalf("DefaultMaxInlineComments = %d, want 7", DefaultMaxInlineComments)
	}
	if got := Default().Review.MaxInlineComments; got != 7 {
		t.Fatalf("Default().Review.MaxInlineComments = %d, want 7", got)
	}
}

func TestParseRuleListSplitsAndTrims(t *testing.T) {
	if got := ParseRuleList(""); got != nil {
		t.Fatalf("ParseRuleList(\"\") = %#v, want nil", got)
	}
	if got := ParseRuleList("   , ,  ,"); got != nil {
		t.Fatalf("ParseRuleList(separator-only) = %#v, want nil", got)
	}
	got := ParseRuleList(" , cal001 , CAL030 , ")
	want := []string{"cal001", "CAL030"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ParseRuleList(\" , cal001 , CAL030 , \") = %#v, want %#v", got, want)
	}
	if got := ParseRuleList("CAL040"); !reflect.DeepEqual(got, []string{"CAL040"}) {
		t.Fatalf("ParseRuleList(\"CAL040\") = %#v, want [\"CAL040\"]", got)
	}
	// Casing must be preserved: ApplyRuleFilter normalizes it, not the parser.
	if got := ParseRuleList("cal001,cAl002"); !reflect.DeepEqual(got, []string{"cal001", "cAl002"}) {
		t.Fatalf("ParseRuleList must preserve casing, got %#v", got)
	}
}

func TestIsKnownRuleCode(t *testing.T) {
	for _, code := range []string{"CAL001", " cal063 ", "cal030", "CAL063", "CAL040"} {
		if !IsKnownRuleCode(code) {
			t.Errorf("IsKnownRuleCode(%q) = false, want true", code)
		}
	}
	for _, code := range []string{"", "   ", "CAL999", "FOO", "CAL00", "001"} {
		if IsKnownRuleCode(code) {
			t.Errorf("IsKnownRuleCode(%q) = true, want false", code)
		}
	}
}

func TestApplyRuleFilterOnlyWhitelistsAndPreservesFields(t *testing.T) {
	cfg, err := Parse([]byte(`{"rules":{
		"CAL001": { "enabled": false },
		"CAL002": { "enabled": false, "suffix": "X", "severity": "error", "excludePattern": "(?i)^docs/" },
		"CAL030": { "indentSize": 4 }
	}}`))
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	// CAL001 was disabled in the config and must be re-enabled by the filter.
	// Whitespace and lowercase in the filter value must be tolerated.
	if err := cfg.ApplyRuleFilter([]string{" cal001 ", "CAL010"}, nil); err != nil {
		t.Fatalf("ApplyRuleFilter(only) failed: %v", err)
	}
	if !cfg.IsRuleEnabled(RuleUnusedLocalVar) {
		t.Fatalf("CAL001 listed in only must be enabled even if it was disabled before")
	}
	if !cfg.IsRuleEnabled(RuleLocalVarSuffix) {
		t.Fatalf("CAL010 listed in only must be enabled")
	}
	for _, code := range AllRuleCodes {
		if code == RuleUnusedLocalVar || code == RuleLocalVarSuffix {
			continue
		}
		if cfg.IsRuleEnabled(code) {
			t.Errorf("%s is not in only and must be disabled", code)
		}
	}
	// Touched rules must keep all non-Enabled fields...
	if rc := cfg.Rules[RuleLocalVarSuffix]; rc.Suffix != "L" || rc.ExcludePattern != DefaultSuffixExcludePattern || rc.Placement != PlacementSummary {
		t.Fatalf("CAL010 fields must survive the filter, got %+v", rc)
	}
	// ...including rules that were only disabled (never enabled) by the filter.
	if rc := cfg.Rules[RuleUnusedGlobalVar]; rc.Suffix != "X" || rc.Severity != "error" || rc.ExcludePattern != "(?i)^docs/" {
		t.Fatalf("CAL002 fields must survive the filter, got %+v", rc)
	}
	if rc := cfg.Rules[RuleIndentation]; rc.IndentSize != 4 {
		t.Fatalf("CAL030 indentSize must survive the filter, got %d", rc.IndentSize)
	}
	if rc := cfg.Rules[RuleNumericIDUniqueness]; rc.Placement != PlacementInline {
		t.Fatalf("CAL040 placement must survive the filter, got %q", rc.Placement)
	}
}

func TestApplyRuleFilterSkipDisablesOnlyListed(t *testing.T) {
	cfg, err := Parse([]byte(`{"rules":{
		"CAL005": { "enabled": false },
		"CAL030": { "enabled": false }
	}}`))
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if err := cfg.ApplyRuleFilter(nil, []string{" cal001 ", "CAL010"}); err != nil {
		t.Fatalf("ApplyRuleFilter(skip) failed: %v", err)
	}
	if cfg.IsRuleEnabled(RuleUnusedLocalVar) {
		t.Fatalf("CAL001 listed in skip must be disabled")
	}
	if cfg.IsRuleEnabled(RuleLocalVarSuffix) {
		t.Fatalf("CAL010 listed in skip must be disabled")
	}
	// Every other rule keeps its previous state: enabled ones stay enabled,
	// previously disabled ones stay disabled (skip must not re-enable).
	for _, code := range AllRuleCodes {
		switch code {
		case RuleUnusedLocalVar, RuleLocalVarSuffix:
			continue
		case RuleNoWith, RuleIndentation:
			if cfg.IsRuleEnabled(code) {
				t.Errorf("%s was disabled before skip and must stay disabled", code)
			}
			continue
		}
		if !cfg.IsRuleEnabled(code) {
			t.Errorf("%s is not in skip and must stay enabled", code)
		}
	}
	// Skipped rules keep their option fields untouched.
	if rc := cfg.Rules[RuleLocalVarSuffix]; rc.Suffix != "L" || rc.ExcludePattern != DefaultSuffixExcludePattern {
		t.Fatalf("CAL010 fields must survive skip, got %+v", rc)
	}
	if rc := cfg.Rules[RuleIndentation]; rc.IndentSize != 2 {
		t.Fatalf("CAL030 indentSize must survive, got %d", rc.IndentSize)
	}
}

func TestApplyRuleFilterErrorsLeaveConfigUntouched(t *testing.T) {
	// only and skip together -> error, nothing applied.
	together := Default()
	before := snapshotRules(together)
	if err := together.ApplyRuleFilter([]string{"CAL001"}, []string{"CAL002"}); err == nil ||
		err.Error() != "--only and --skip cannot be used together" {
		t.Fatalf("only+skip must fail with the mutual-exclusion error, got %v", err)
	}
	assertRulesUnchanged(t, together, before)

	// Unknown code in only -> error before any mutation: CAL002 (not listed)
	// must still be enabled, i.e. the filter was never applied partially.
	unknownOnly := Default()
	before = snapshotRules(unknownOnly)
	err := unknownOnly.ApplyRuleFilter([]string{"CAL001", "CAL999"}, nil)
	if err == nil || err.Error() != `unknown rule code "CAL999"` {
		t.Fatalf("unknown code in only must fail, got %v", err)
	}
	if !unknownOnly.IsRuleEnabled(RuleUnusedGlobalVar) {
		t.Fatalf("CAL002 must stay enabled after a rejected filter (no partial mutation)")
	}
	assertRulesUnchanged(t, unknownOnly, before)

	// Unknown code in skip -> same guarantee for skip.
	unknownSkip := Default()
	before = snapshotRules(unknownSkip)
	if err := unknownSkip.ApplyRuleFilter(nil, []string{"FOO"}); err == nil ||
		err.Error() != `unknown rule code "FOO"` {
		t.Fatalf("unknown code in skip must fail, got %v", err)
	}
	if !unknownSkip.IsRuleEnabled(RuleUnusedLocalVar) {
		t.Fatalf("CAL001 must stay enabled after a rejected skip (no partial mutation)")
	}
	assertRulesUnchanged(t, unknownSkip, before)

	// nil config -> error.
	var nilCfg *Config
	if err := nilCfg.ApplyRuleFilter([]string{"CAL001"}, nil); err == nil || err.Error() != "config is nil" {
		t.Fatalf("nil config must report an error, got %v", err)
	}
	if err := nilCfg.ApplyRuleFilter(nil, []string{"CAL001"}); err == nil || err.Error() != "config is nil" {
		t.Fatalf("nil config must report an error for skip too, got %v", err)
	}

	// Empty (or blank-only) lists -> no-op nil error, config untouched.
	noop := Default()
	before = snapshotRules(noop)
	if err := noop.ApplyRuleFilter(nil, nil); err != nil {
		t.Fatalf("empty only/skip must be a no-op, got %v", err)
	}
	if err := noop.ApplyRuleFilter([]string{"", "   "}, []string{" "}); err != nil {
		t.Fatalf("blank-only lists must be a no-op, got %v", err)
	}
	assertRulesUnchanged(t, noop, before)
}

func TestApplyRuleFilterOnlyInitializesNilRulesMap(t *testing.T) {
	cfg := &Config{}
	if err := cfg.ApplyRuleFilter([]string{"cal001"}, nil); err != nil {
		t.Fatalf("ApplyRuleFilter(only) failed: %v", err)
	}
	if cfg.Rules == nil {
		t.Fatalf("only must initialize the Rules map")
	}
	if !cfg.IsRuleEnabled(RuleUnusedLocalVar) {
		t.Fatalf("CAL001 must be enabled")
	}
	if cfg.IsRuleEnabled(RuleRecordGetArgs) {
		t.Fatalf("rules outside only must be disabled")
	}
}

func TestRuleAutoFixConfig(t *testing.T) {
	cfg, err := Parse([]byte(`{"rules":{"cal052":{"autoFix":true},"CAL013":{"autoFix":false},"CAL022":{"enabled":false,"autoFix":true}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if Default().AutoFixEnabled(RuleRecordAccess) || !cfg.AutoFixEnabled(RuleRecordAccess) || cfg.AutoFixEnabled(RuleTempPrefix) || cfg.AutoFixEnabled(RuleRunTrigger) || !cfg.AutoFixEnabled(RuleObjectID) || !cfg.AutoFixEnabled(RuleStrSubstNo) {
		t.Fatal("unexpected autoFix policy")
	}
	if _, err := Parse([]byte(`{"rules":{"CAL022":{"autoFix":"yes"}}}`)); err == nil {
		t.Fatal("autoFix must be a JSON boolean")
	}
}
