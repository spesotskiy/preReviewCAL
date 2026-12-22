package config

import "testing"

func TestDefaultLSP(t *testing.T) {
	cfg := DefaultLSP()
	if cfg.ShowFormatDiagnostics {
		t.Fatalf("default ShowFormatDiagnostics = true, want false")
	}
	if got := (LSPConfig{}); got != cfg {
		t.Fatalf("DefaultLSP = %+v, want zero value", cfg)
	}
}

func TestMergeLSP(t *testing.T) {
	baseTrue := LSPConfig{ShowFormatDiagnostics: true}
	tests := []struct {
		name string
		base LSPConfig
		data string
		want LSPConfig
	}{
		{"empty", DefaultLSP(), "", DefaultLSP()},
		{"whitespace", DefaultLSP(), "  \n\t", DefaultLSP()},
		{"json null", baseTrue, "null", baseTrue},
		{"empty object", baseTrue, "{}", baseTrue},
		{"explicit true", DefaultLSP(), `{"showFormatDiagnostics":true}`, LSPConfig{ShowFormatDiagnostics: true}},
		{"explicit false", baseTrue, `{"showFormatDiagnostics":false}`, LSPConfig{ShowFormatDiagnostics: false}},
		{"field null keeps base true", baseTrue, `{"showFormatDiagnostics":null}`, baseTrue},
		{"field null keeps base false", DefaultLSP(), `{"showFormatDiagnostics":null}`, DefaultLSP()},
		{"unknown field ignored", baseTrue, `{"other":1}`, baseTrue},
		{"explicit true with whitespace", DefaultLSP(), " \n {\"showFormatDiagnostics\" : true } \n", LSPConfig{ShowFormatDiagnostics: true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := MergeLSP(tt.base, []byte(tt.data))
			if err != nil {
				t.Fatalf("MergeLSP(%q) error: %v", tt.data, err)
			}
			if got != tt.want {
				t.Fatalf("MergeLSP(%q) = %+v, want %+v", tt.data, got, tt.want)
			}
		})
	}
}

func TestMergeLSPInvalid(t *testing.T) {
	invalid := []string{
		"{",
		`{"showFormatDiagnostics":"yes"}`,
		`{"showFormatDiagnostics":1}`,
		`[]`,
		`"true"`,
	}
	for _, data := range invalid {
		t.Run(data, func(t *testing.T) {
			if _, err := MergeLSP(LSPConfig{ShowFormatDiagnostics: true}, []byte(data)); err == nil {
				t.Fatalf("MergeLSP(%q) must fail", data)
			}
		})
	}
}

func TestParseLSP(t *testing.T) {
	cfg, err := ParseLSP([]byte(`{"showFormatDiagnostics":true}`))
	if err != nil {
		t.Fatalf("ParseLSP: %v", err)
	}
	if !cfg.ShowFormatDiagnostics {
		t.Fatalf("ParseLSP did not set ShowFormatDiagnostics")
	}
	if _, err := ParseLSP([]byte(`{"showFormatDiagnostics":`)); err == nil {
		t.Fatalf("ParseLSP must reject invalid JSON")
	}
}

func TestLSPEffectiveFixScope(t *testing.T) {
	if got := DefaultLSP().EffectiveFixScope(); got != LSPFixScopeDiff {
		t.Fatalf("default EffectiveFixScope = %q, want %q", got, LSPFixScopeDiff)
	}
	cases := []struct {
		scope string
		want  string
	}{
		{"", LSPFixScopeDiff},
		{"diff", LSPFixScopeDiff},
		{"FILE", LSPFixScopeFile},
		{"  file  ", LSPFixScopeFile},
		{"invalid", LSPFixScopeDiff},
	}
	for _, tc := range cases {
		if got := (LSPConfig{FixScope: tc.scope}).EffectiveFixScope(); got != tc.want {
			t.Fatalf("EffectiveFixScope(%q) = %q, want %q", tc.scope, got, tc.want)
		}
	}
}

func TestLSPFixScopeMergeAndParse(t *testing.T) {
	baseFile := LSPConfig{FixScope: LSPFixScopeFile}
	tests := []struct {
		name string
		base LSPConfig
		data string
		want LSPConfig
	}{
		{"parse diff", DefaultLSP(), `{"fixScope":"diff"}`, LSPConfig{FixScope: LSPFixScopeDiff}},
		{"parse file", DefaultLSP(), `{"fixScope":"file"}`, LSPConfig{FixScope: LSPFixScopeFile}},
		{"parse FILE normalized", DefaultLSP(), `{"fixScope":"FILE"}`, LSPConfig{FixScope: LSPFixScopeFile}},
		{"parse whitespace mixed case", DefaultLSP(), `{"fixScope":"  FiLe  "}`, LSPConfig{FixScope: LSPFixScopeFile}},
		{"parse empty resets to default", baseFile, `{"fixScope":""}`, LSPConfig{FixScope: ""}},
		{"parse null keeps base", baseFile, `{"fixScope":null}`, baseFile},
		{"parse omitted keeps base", baseFile, `{}`, baseFile},
		{"merge diff over file", baseFile, `{"fixScope":"diff"}`, LSPConfig{FixScope: LSPFixScopeDiff}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := MergeLSP(tt.base, []byte(tt.data))
			if err != nil {
				t.Fatalf("MergeLSP(%q) error: %v", tt.data, err)
			}
			if got != tt.want {
				t.Fatalf("MergeLSP(%q) = %+v, want %+v", tt.data, got, tt.want)
			}
		})
	}
	if got, err := ParseLSP([]byte(`{"fixScope":" file "}`)); err != nil || got.FixScope != LSPFixScopeFile || got.EffectiveFixScope() != LSPFixScopeFile {
		t.Fatalf("ParseLSP fixScope file = %+v, err %v", got, err)
	}
	if got, err := ParseLSP([]byte(`{"fixScope":""}`)); err != nil || got.FixScope != "" || got.EffectiveFixScope() != LSPFixScopeDiff {
		t.Fatalf("ParseLSP fixScope empty = %+v, err %v", got, err)
	}
	if _, err := ParseLSP([]byte(`{"fixScope":"invalid"}`)); err == nil {
		t.Fatal("ParseLSP must reject invalid fixScope")
	}
	if _, err := MergeLSP(LSPConfig{FixScope: LSPFixScopeFile}, []byte(`{"fixScope":"invalid"}`)); err == nil {
		t.Fatal("MergeLSP must reject invalid fixScope")
	}
	if _, err := ParseLSP([]byte(`{"fixScope":1}`)); err == nil {
		t.Fatal("ParseLSP must reject non-string fixScope")
	}
}

func TestGetInlayHintOverride(t *testing.T) {
	cfg, err := Parse([]byte(`{"lsp":{"hideGetInlayHints":true}}`))
	if err != nil || !cfg.LSP.HideGetInlayHints {
		t.Fatalf("GET hints not disabled: %v / %v", cfg, err)
	}
	merged, err := MergeLSP(cfg.LSP, []byte(`{"fixScope":"file"}`))
	if err != nil || !merged.HideGetInlayHints {
		t.Fatalf("lost GET config: %v / %v", merged, err)
	}
	merged, err = MergeLSP(merged, []byte(`{"hideGetInlayHints":false}`))
	if err != nil || merged.HideGetInlayHints || merged.FixScope != LSPFixScopeFile {
		t.Fatalf("explicit false: %v / %v", merged, err)
	}
	if _, err := ParseLSP([]byte(`{"hideGetInlayHints":"no"}`)); err == nil {
		t.Fatal("expected invalid hint setting to fail")
	}
}
