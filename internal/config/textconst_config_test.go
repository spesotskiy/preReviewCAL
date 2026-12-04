package config

import (
	"strings"
	"testing"
)

func TestTextConstConfigDefaultsAndOverride(t *testing.T) {
	cfg := Default()
	if len(cfg.TextConst.Languages) != 2 || cfg.TextConst.Languages[0] != "ENU" || cfg.TextConst.Languages[1] != "RUS" {
		t.Errorf("default languages = %v", cfg.TextConst.Languages)
	}
	if !containsFold(cfg.TextConst.ExcludeFunctions, "SETFILTER") || !containsFold(cfg.TextConst.ExcludeFunctions, "STRPOS") {
		t.Errorf("default excludeFunctions = %v", cfg.TextConst.ExcludeFunctions)
	}
	if !containsFold(cfg.TextConst.ExcludeFunctions, "ASSERT.*") {
		t.Errorf("default excludeFunctions must include ASSERT.* mask: %v", cfg.TextConst.ExcludeFunctions)
	}
	if !cfg.TextConst.SkipTestObjects() {
		t.Error("skipTestCodeunits must default to true")
	}
	res := cfg.TextConst.CompiledExcludes()
	if len(res) != len(cfg.TextConst.ExcludePatterns) || res == nil {
		t.Fatalf("exclude patterns must compile: %v", cfg.TextConst.ExcludePatterns)
	}
	sql := res[0]
	if !sql.MatchString("SELECT name FROM t") || !sql.MatchString("exec sp_foo") {
		t.Error("default SQL pattern must match SELECT/EXEC statements")
	}
	if sql.MatchString("Please select an option from the list") {
		t.Error("SQL pattern must not match plain UI text")
	}
	jsonRe := res[1]
	if !jsonRe.MatchString(`{ "key": "value" }`) {
		t.Error("brace pattern must match JSON literals")
	}

	custom, err := Parse([]byte(`{"textConst":{"languages":["RUS"],"excludeFunctions":["GETJSON"],"excludePatterns":["^zod "]}}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(custom.TextConst.Languages) != 1 || custom.TextConst.Languages[0] != "RUS" {
		t.Errorf("languages override = %v", custom.TextConst.Languages)
	}
	if !containsFold(custom.TextConst.ExcludeFunctions, "GETJSON") || containsFold(custom.TextConst.ExcludeFunctions, "SETFILTER") {
		t.Errorf("excludeFunctions override = %v", custom.TextConst.ExcludeFunctions)
	}
	if len(custom.TextConst.ExcludePatterns) != 1 {
		t.Errorf("excludePatterns override = %v", custom.TextConst.ExcludePatterns)
	}
	if !custom.TextConst.SkipTestObjects() {
		t.Error("skipTestCodeunits must stay true when not overridden")
	}

	off, err := Parse([]byte(`{"textConst":{"skipTestCodeunits":false}}`))
	if err != nil {
		t.Fatal(err)
	}
	if off.TextConst.SkipTestObjects() {
		t.Error("skipTestCodeunits=false must disable test-object skipping")
	}

	if _, err := Parse([]byte(`{"textConst":{"excludePatterns":["("]}}`)); err == nil {
		t.Error("invalid excludePatterns regexp must fail config parse")
	}
}

func containsFold(list []string, want string) bool {
	for _, s := range list {
		if strings.EqualFold(s, want) {
			return true
		}
	}
	return false
}
