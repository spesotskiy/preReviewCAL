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
