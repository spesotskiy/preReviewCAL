package config

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestCommentsConfigDefaultsAndOverride(t *testing.T) {
	cfg := Default()
	if cfg.Comments.KeepCommentPrefix != DefaultKeepCommentPrefix {
		t.Errorf("keepCommentPrefix default = %q", cfg.Comments.KeepCommentPrefix)
	}
	marker, commented := cfg.Comments.Patterns()
	if marker == nil {
		t.Fatal("default codeMarkerPattern must compile")
	}
	if commented != nil {
		t.Error("default commentedCodePattern must select the parser, not compile a regexp")
	}
	if !marker.MatchString("    // LCG PSY NAV-46641 23.11.2026 <<") || !marker.MatchString("// LCG LEB STR26165 02.02.2022 >>") {
		t.Error("default codeMarkerPattern must match LCG markers")
	}
	if !marker.MatchString("// LCG IR STR14758 20.08.2020 <<") || !marker.MatchString("// LCG AL STR119 17.09.2008") {
		t.Error("default codeMarkerPattern must match 2-letter team codes and markers without direction")
	}
	if marker.MatchString("// some normal comment") {
		t.Error("normal comment must not match marker pattern")
	}

	// Repo root .prereviewcal.json must parse cleanly (valid JSON escaping).
	if _, err := Load("../../.prereviewcal.json"); err != nil {
		t.Errorf("failed to load repo .prereviewcal.json: %v", err)
	}

	custom, err := Parse([]byte(`{"comments":{"keepCommentPrefix":"!!","commentedCodePattern":"(?i)^TODO-CODE"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if custom.Comments.KeepCommentPrefix != "!!" {
		t.Errorf("keepCommentPrefix override = %q", custom.Comments.KeepCommentPrefix)
	}
	if custom.Comments.CodeMarkerPattern != DefaultCodeMarkerPattern {
		t.Error("unset codeMarkerPattern must keep default")
	}
	if m, c := custom.Comments.Patterns(); m == nil || c == nil {
		t.Error("overridden patterns must compile")
	}

	if _, err := Parse([]byte(`{"comments":{"codeMarkerPattern":"(["}}`)); err == nil {
		t.Error("invalid codeMarkerPattern must produce a config error")
	}
}

func TestDefaultCommentsConfigSelectsParser(t *testing.T) {
	cfg := Default()
	if cfg.Comments.CommentedCodePattern != "" {
		t.Errorf("default commentedCodePattern = %q, want empty (parser)", cfg.Comments.CommentedCodePattern)
	}
	if !cfg.Comments.UsesDefaultCommentedCodeClassifier() {
		t.Error("default config must use the parser classifier")
	}
	data, err := json.Marshal(cfg.Comments)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "commentedCodePattern") {
		t.Errorf("default comments JSON must omit commentedCodePattern: %s", data)
	}
}

func TestCommentedCodeClassifierSelection(t *testing.T) {
	for _, tc := range []struct {
		pattern string
		want    bool
	}{
		{"", true},
		{DefaultCommentedCodePattern, true},
		{LegacyDefaultCommentedCodePattern, true},
		{"(?i)^TODO-CODE", false},
		{"(", false},
	} {
		cc := CommentsConfig{CommentedCodePattern: tc.pattern}
		if got := cc.UsesDefaultCommentedCodeClassifier(); got != tc.want {
			t.Errorf("UsesDefaultCommentedCodeClassifier(%q) = %v, want %v", tc.pattern, got, tc.want)
		}
	}
	if LegacyDefaultCommentedCodePattern == DefaultCommentedCodePattern {
		t.Error("legacy default must stay distinct from the current default")
	}
	if !strings.HasPrefix(LegacyDefaultCommentedCodePattern, "(?i)(:=|;\\s*$|") {
		t.Error("legacy default must keep the original shipped expression")
	}
}

func TestCommentedCodePatternsCompileOnlyCustomRegexp(t *testing.T) {
	for _, pattern := range []string{"", DefaultCommentedCodePattern, LegacyDefaultCommentedCodePattern} {
		cc := CommentsConfig{CodeMarkerPattern: DefaultCodeMarkerPattern, CommentedCodePattern: pattern}
		marker, commented := cc.Patterns()
		if marker == nil || commented != nil {
			t.Errorf("built-in value %q: marker=%v commented=%v, want marker and nil commented", pattern, marker != nil, commented != nil)
		}
	}

	custom := CommentsConfig{CodeMarkerPattern: DefaultCodeMarkerPattern, CommentedCodePattern: "(?i)^TODO-CODE"}
	if _, commented := custom.Patterns(); commented == nil || !commented.MatchString("todo-code x") {
		t.Error("custom commentedCodePattern must compile and match line text")
	}

	broken := CommentsConfig{CodeMarkerPattern: DefaultCodeMarkerPattern, CommentedCodePattern: "(["}
	if broken.UsesDefaultCommentedCodeClassifier() {
		t.Error("invalid custom commentedCodePattern must not select the parser")
	}
	if _, commented := broken.Patterns(); commented != nil {
		t.Error("invalid custom commentedCodePattern must not compile")
	}
}

func TestParseCommentedCodePatternValidation(t *testing.T) {
	_, err := Parse([]byte(`{"comments":{"commentedCodePattern":"(["}}`))
	if err == nil || !strings.Contains(err.Error(), "comments.commentedCodePattern") {
		t.Fatalf("invalid custom commentedCodePattern must fail naming its key, got %v", err)
	}

	cfg, err := Parse([]byte(`{"comments":{"commentedCodePattern":""}}`))
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Comments.UsesDefaultCommentedCodeClassifier() {
		t.Error("explicit empty commentedCodePattern must select the parser")
	}

	cfg, err = Parse([]byte(`{"comments":{"commentedCodePattern":"(?i)^TODO-CODE"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Comments.CommentedCodePattern != "(?i)^TODO-CODE" || cfg.Comments.UsesDefaultCommentedCodeClassifier() {
		t.Errorf("custom commentedCodePattern must be kept, got %q", cfg.Comments.CommentedCodePattern)
	}
	out, err := json.Marshal(cfg.Comments)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), `"commentedCodePattern":"(?i)^TODO-CODE"`) {
		t.Errorf("custom commentedCodePattern must round-trip into JSON: %s", out)
	}
}

func TestRepoConfigOmitsCommentedCodePattern(t *testing.T) {
	data, err := os.ReadFile("../../.prereviewcal.json")
	if err != nil {
		t.Fatal(err)
	}
	var raw struct {
		Comments map[string]json.RawMessage `json:"comments"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	if _, ok := raw.Comments["commentedCodePattern"]; ok {
		t.Error("repo .prereviewcal.json must not ship commentedCodePattern; the parser is the default")
	}
	cfg, err := Load("../../.prereviewcal.json")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Comments.CommentedCodePattern != "" || !cfg.Comments.UsesDefaultCommentedCodeClassifier() {
		t.Errorf("repo config must select the parser classifier, got %q", cfg.Comments.CommentedCodePattern)
	}
}

func TestLegacyCommentedCodePatternLoadsAsDefaultClassifier(t *testing.T) {
	for _, pattern := range []string{LegacyDefaultCommentedCodePattern, DefaultCommentedCodePattern} {
		raw, err := json.Marshal(map[string]any{"comments": map[string]string{"commentedCodePattern": pattern}})
		if err != nil {
			t.Fatal(err)
		}
		cfg, err := Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		if !cfg.Comments.UsesDefaultCommentedCodeClassifier() {
			t.Errorf("built-in commentedCodePattern in an old config must use the default classifier")
		}
		if _, commented := cfg.Comments.Patterns(); commented != nil {
			t.Error("built-in commentedCodePattern must not be compiled")
		}
	}
}
