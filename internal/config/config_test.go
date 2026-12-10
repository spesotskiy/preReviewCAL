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
		`{ "rules": { "CAL001": { "placement": "top" } } }`,
	}
	for _, tc := range invalidCases {
		if _, err := Parse([]byte(tc)); err == nil {
			t.Errorf("expected validation error for %s", tc)
		}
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
}
