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

func TestLSPFormatOnTypeDefaultAndParse(t *testing.T) {
	if DefaultLSP().FormatOnType != nil {
		t.Fatalf("DefaultLSP().FormatOnType = %v, want nil", *DefaultLSP().FormatOnType)
	}
	if !DefaultLSP().EffectiveFormatOnType() {
		t.Fatal("DefaultLSP().EffectiveFormatOnType() = false, want true")
	}

	cfg, err := ParseLSP([]byte(`{"formatOnType":false}`))
	if err != nil {
		t.Fatalf("ParseLSP formatOnType false: %v", err)
	}
	if cfg.FormatOnType == nil || *cfg.FormatOnType {
		t.Fatalf("ParseLSP formatOnType false = %v, want non-nil false", cfg.FormatOnType)
	}
	if cfg.EffectiveFormatOnType() {
		t.Fatal("ParseLSP formatOnType false EffectiveFormatOnType() = true, want false")
	}

	cfg, err = ParseLSP([]byte(`{"formatOnType":true}`))
	if err != nil {
		t.Fatalf("ParseLSP formatOnType true: %v", err)
	}
	if !cfg.EffectiveFormatOnType() {
		t.Fatal("ParseLSP formatOnType true EffectiveFormatOnType() = false, want true")
	}

	full, err := Parse([]byte(`{"lsp":{"formatOnType":false}}`))
	if err != nil {
		t.Fatalf("Parse lsp.formatOnType false: %v", err)
	}
	if full.LSP.EffectiveFormatOnType() {
		t.Fatal("Parse lsp.formatOnType false EffectiveFormatOnType() = true, want false")
	}
	if full.LSP.FormatOnType == nil || *full.LSP.FormatOnType {
		t.Fatalf("Parse lsp.formatOnType false = %v, want non-nil false", full.LSP.FormatOnType)
	}
}

func TestLSPFormatOnTypeMerge(t *testing.T) {
	// Explicit false over the default (nil/true-effective).
	merged, err := MergeLSP(DefaultLSP(), []byte(`{"formatOnType":false}`))
	if err != nil {
		t.Fatalf("MergeLSP explicit false: %v", err)
	}
	if merged.EffectiveFormatOnType() || merged.FormatOnType == nil || *merged.FormatOnType {
		t.Fatalf("MergeLSP explicit false = %+v, want non-nil false", merged)
	}

	baseFalse := LSPConfig{FormatOnType: boolPtr(false)}

	// Empty object keeps false from base.
	merged, err = MergeLSP(baseFalse, []byte(`{}`))
	if err != nil {
		t.Fatalf("MergeLSP empty object: %v", err)
	}
	if merged.EffectiveFormatOnType() || merged.FormatOnType == nil || *merged.FormatOnType {
		t.Fatalf("MergeLSP empty object = %+v, want preserved false", merged)
	}

	// Explicit null keeps false from base.
	merged, err = MergeLSP(baseFalse, []byte(`{"formatOnType":null}`))
	if err != nil {
		t.Fatalf("MergeLSP null: %v", err)
	}
	if merged.EffectiveFormatOnType() || merged.FormatOnType == nil || *merged.FormatOnType {
		t.Fatalf("MergeLSP null = %+v, want preserved false", merged)
	}

	// Explicit true over false returns true.
	merged, err = MergeLSP(baseFalse, []byte(`{"formatOnType":true}`))
	if err != nil {
		t.Fatalf("MergeLSP explicit true over false: %v", err)
	}
	if !merged.EffectiveFormatOnType() || merged.FormatOnType == nil || !*merged.FormatOnType {
		t.Fatalf("MergeLSP explicit true over false = %+v, want true", merged)
	}

	// Changing another field does not lose FormatOnType: false.
	merged, err = MergeLSP(baseFalse, []byte(`{"fixScope":"file"}`))
	if err != nil {
		t.Fatalf("MergeLSP fixScope over formatOnType false: %v", err)
	}
	if merged.FixScope != LSPFixScopeFile {
		t.Fatalf("MergeLSP fixScope = %q, want %q", merged.FixScope, LSPFixScopeFile)
	}
	if merged.EffectiveFormatOnType() || merged.FormatOnType == nil || *merged.FormatOnType {
		t.Fatalf("MergeLSP fixScope lost formatOnType false: %+v", merged)
	}
}

func TestLSPFormatOnTypeInvalidAndPointerIsolation(t *testing.T) {
	for _, data := range []string{`{"formatOnType":"false"}`, `{"formatOnType":0}`} {
		if _, err := MergeLSP(DefaultLSP(), []byte(data)); err == nil {
			t.Fatalf("MergeLSP(%q) must fail", data)
		}
		if _, err := ParseLSP([]byte(data)); err == nil {
			t.Fatalf("ParseLSP(%q) must fail", data)
		}
	}

	// Explicit merge must not share the pointer with base.
	base := LSPConfig{FormatOnType: boolPtr(true)}
	merged, err := MergeLSP(base, []byte(`{"formatOnType":false}`))
	if err != nil {
		t.Fatalf("MergeLSP pointer isolation explicit: %v", err)
	}
	if merged.FormatOnType == nil || base.FormatOnType == nil {
		t.Fatalf("pointer isolation explicit: merged=%v base=%v, want both non-nil", merged.FormatOnType, base.FormatOnType)
	}
	if merged.FormatOnType == base.FormatOnType {
		t.Fatal("MergeLSP explicit must not share FormatOnType pointer with base")
	}
	if *base.FormatOnType != true {
		t.Fatalf("MergeLSP explicit mutated base.FormatOnType to %v, want true", *base.FormatOnType)
	}
	*merged.FormatOnType = true
	if *base.FormatOnType != true {
		t.Fatalf("mutating *merged.FormatOnType changed base to %v, want true", *base.FormatOnType)
	}

	// Preserved merge (empty object) must not share the pointer either.
	base = LSPConfig{FormatOnType: boolPtr(false)}
	merged, err = MergeLSP(base, []byte(`{}`))
	if err != nil {
		t.Fatalf("MergeLSP pointer isolation preserved: %v", err)
	}
	if merged.FormatOnType == nil || base.FormatOnType == nil {
		t.Fatalf("pointer isolation preserved: merged=%v base=%v, want both non-nil", merged.FormatOnType, base.FormatOnType)
	}
	if merged.FormatOnType == base.FormatOnType {
		t.Fatal("MergeLSP preserved must not share FormatOnType pointer with base")
	}
	*merged.FormatOnType = true
	if *base.FormatOnType != false {
		t.Fatalf("mutating *merged.FormatOnType changed base to %v, want false", *base.FormatOnType)
	}
}

func intPtr(v int) *int { return &v }

func TestLSPEffectiveFormatGroupThreshold(t *testing.T) {
	if got := DefaultLSP().EffectiveFormatGroupThreshold(); got != 5 {
		t.Fatalf("default EffectiveFormatGroupThreshold = %d, want 5", got)
	}
	cases := []struct {
		name      string
		threshold *int
		want      int
	}{
		{"nil uses default", nil, 5},
		{"zero disables", intPtr(0), 0},
		{"negative disables", intPtr(-2), 0},
		{"positive", intPtr(10), 10},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := (LSPConfig{FormatGroupThreshold: tc.threshold}).EffectiveFormatGroupThreshold()
			if got != tc.want {
				t.Fatalf("EffectiveFormatGroupThreshold() = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestLSPFormatGroupThresholdMergeAndParse(t *testing.T) {
	base := LSPConfig{FormatGroupThreshold: intPtr(3)}
	tests := []struct {
		name string
		base LSPConfig
		data string
		want int
	}{
		{"parse omitted uses default", DefaultLSP(), `{}`, 5},
		{"parse explicit zero", DefaultLSP(), `{"formatGroupThreshold":0}`, 0},
		{"parse positive", DefaultLSP(), `{"formatGroupThreshold":10}`, 10},
		{"explicit zero overrides base", base, `{"formatGroupThreshold":0}`, 0},
		{"positive overrides base", base, `{"formatGroupThreshold":7}`, 7},
		{"omitted keeps base", base, `{}`, 3},
		{"null keeps base", base, `{"formatGroupThreshold":null}`, 3},
		{"empty payload keeps base", base, ``, 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := MergeLSP(tt.base, []byte(tt.data))
			if err != nil {
				t.Fatalf("MergeLSP(%q) error: %v", tt.data, err)
			}
			if eff := got.EffectiveFormatGroupThreshold(); eff != tt.want {
				t.Fatalf("MergeLSP(%q) threshold = %d, want %d", tt.data, eff, tt.want)
			}
		})
	}
	explicitZero, err := MergeLSP(base, []byte(`{"formatGroupThreshold":0}`))
	if err != nil {
		t.Fatalf("MergeLSP explicit zero: %v", err)
	}
	if explicitZero.FormatGroupThreshold == nil || *explicitZero.FormatGroupThreshold != 0 {
		t.Fatalf("explicit zero = %v, want non-nil 0", explicitZero.FormatGroupThreshold)
	}
	if *base.FormatGroupThreshold != 3 {
		t.Fatalf("MergeLSP mutated base threshold to %d, want 3", *base.FormatGroupThreshold)
	}
	parsed, err := ParseLSP([]byte(`{"formatGroupThreshold":10}`))
	if err != nil {
		t.Fatalf("ParseLSP: %v", err)
	}
	if parsed.FormatGroupThreshold == nil || *parsed.FormatGroupThreshold != 10 {
		t.Fatalf("ParseLSP threshold = %v, want 10", parsed.FormatGroupThreshold)
	}
	full, err := Parse([]byte(`{"lsp":{"formatGroupThreshold":0}}`))
	if err != nil {
		t.Fatalf("Parse lsp.formatGroupThreshold 0: %v", err)
	}
	if got := full.LSP.EffectiveFormatGroupThreshold(); got != 0 {
		t.Fatalf("Parse lsp.formatGroupThreshold 0 effective = %d, want 0", got)
	}
}

func TestLSPFormatGroupThresholdPointerIsolation(t *testing.T) {
	base := LSPConfig{FormatGroupThreshold: intPtr(3)}

	kept, err := MergeLSP(base, []byte(`{}`))
	if err != nil {
		t.Fatalf("MergeLSP preserved: %v", err)
	}
	if kept.FormatGroupThreshold == base.FormatGroupThreshold {
		t.Fatal("MergeLSP preserved must not share FormatGroupThreshold pointer with base")
	}
	*kept.FormatGroupThreshold = 9
	if *base.FormatGroupThreshold != 3 {
		t.Fatalf("mutating merged threshold changed base to %d, want 3", *base.FormatGroupThreshold)
	}

	explicit, err := MergeLSP(base, []byte(`{"formatGroupThreshold":10}`))
	if err != nil {
		t.Fatalf("MergeLSP explicit: %v", err)
	}
	if explicit.FormatGroupThreshold == base.FormatGroupThreshold {
		t.Fatal("MergeLSP explicit must not share FormatGroupThreshold pointer with base")
	}
	*explicit.FormatGroupThreshold = 11
	if *base.FormatGroupThreshold != 3 {
		t.Fatalf("mutating explicit threshold changed base to %d, want 3", *base.FormatGroupThreshold)
	}
}

func TestLSPFormatGroupThresholdInvalid(t *testing.T) {
	for _, data := range []string{`{"formatGroupThreshold":"five"}`, `{"formatGroupThreshold":1.5}`, `{"formatGroupThreshold":-1}`} {
		if _, err := ParseLSP([]byte(data)); err == nil {
			t.Fatalf("ParseLSP(%q) must fail", data)
		}
		if _, err := MergeLSP(LSPConfig{FormatGroupThreshold: intPtr(3)}, []byte(data)); err == nil {
			t.Fatalf("MergeLSP(%q) must fail", data)
		}
	}
	_, err := ParseLSP([]byte(`{"formatGroupThreshold":-1}`))
	const want = "lsp.formatGroupThreshold must be >= 0, got -1"
	if err == nil || err.Error() != want {
		t.Fatalf("ParseLSP negative error = %v, want %q", err, want)
	}
	if _, err := Parse([]byte(`{"lsp":{"formatGroupThreshold":-1}}`)); err == nil {
		t.Fatal("Parse must reject negative lsp.formatGroupThreshold")
	}
}
