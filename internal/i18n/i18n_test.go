package i18n

import (
	"fmt"
	"strings"
	"testing"
)

// parseVerbs extracts the fmt verbs of a template in argument order,
// handling %% (literal percent, skipped) and positional %[n]v forms.
func parseVerbs(tmpl string) ([]rune, error) {
	var verbs []rune
	for i := 0; i < len(tmpl); {
		if tmpl[i] != '%' {
			i++
			continue
		}
		i++ // consume '%'
		if i >= len(tmpl) {
			return nil, fmt.Errorf("trailing %% in template %q", tmpl)
		}
		if tmpl[i] == '%' {
			i++ // literal %% – no argument
			continue
		}
		if tmpl[i] == '[' {
			// positional argument reference %[n]verb
			j := strings.IndexByte(tmpl[i:], ']')
			if j < 0 {
				return nil, fmt.Errorf("unterminated positional index in template %q", tmpl)
			}
			i += j + 1
			if i >= len(tmpl) {
				return nil, fmt.Errorf("missing verb after positional index in template %q", tmpl)
			}
			verbs = append(verbs, rune(tmpl[i]))
			i++
			continue
		}
		// skip flags / width / precision, then the verb rune
		for i < len(tmpl) && strings.IndexByte("+-# 0123456789.", tmpl[i]) >= 0 {
			i++
		}
		if i >= len(tmpl) {
			return nil, fmt.Errorf("missing verb in template %q", tmpl)
		}
		verbs = append(verbs, rune(tmpl[i]))
		i++
	}
	return verbs, nil
}

// TestCatalogCompletenessAndFormatVerbs verifies every registered catalog
// entry has non-empty ENU and RUS templates, that both language variants
// expect the same verbs (argument types), and that formatting with sample
// arguments produces no fmt error placeholders ("%!...").
func TestCatalogCompletenessAndFormatVerbs(t *testing.T) {
	keys := AllKeys()
	if len(keys) == 0 {
		t.Fatal("catalog is empty: no entries registered")
	}
	seen := make(map[string]bool, len(keys))
	for _, key := range keys {
		if seen[key] {
			t.Errorf("AllKeys returned duplicate key %q", key)
		}
		seen[key] = true

		e, ok := Lookup(key)
		if !ok {
			t.Fatalf("Lookup(%q) failed for a key returned by AllKeys", key)
		}
		if e.ENU == "" {
			t.Errorf("entry %q: ENU template is empty", key)
		}
		if e.RUS == "" {
			t.Errorf("entry %q: RUS template is empty", key)
		}
		if e.ENU == "" || e.RUS == "" {
			continue
		}

		enuVerbs, err := parseVerbs(e.ENU)
		if err != nil {
			t.Errorf("entry %q: ENU: %v", key, err)
			continue
		}
		rusVerbs, err := parseVerbs(e.RUS)
		if err != nil {
			t.Errorf("entry %q: RUS: %v", key, err)
			continue
		}
		if len(enuVerbs) != len(rusVerbs) {
			t.Errorf("entry %q: ENU expects %d args %v, RUS expects %d args %v",
				key, len(enuVerbs), enuVerbs, len(rusVerbs), rusVerbs)
			continue
		}
		for i := range enuVerbs {
			if enuVerbs[i] != rusVerbs[i] {
				t.Errorf("entry %q: arg %d verb mismatch: ENU %%%c vs RUS %%%c", key, i, enuVerbs[i], rusVerbs[i])
			}
		}

		args := make([]any, len(enuVerbs))
		for i, verb := range enuVerbs {
			switch verb {
			case 'd', 'i', 'b', 'o', 'x', 'X', 'c':
				args[i] = 42
			case 'f', 'e', 'E', 'g', 'G':
				args[i] = 4.25
			case 's', 'q', 'v':
				args[i] = "sample"
			default:
				t.Errorf("entry %q: unsupported verb %%%c in ENU template", key, verb)
			}
		}

		if len(args) == 0 {
			// Zero-arg Format must return the raw template untouched.
			if got := Format(LangENU, key); got != e.ENU {
				t.Errorf("Format(ENU, %q) with 0 args = %q, want %q", key, got, e.ENU)
			}
			if got := Format(LangRUS, key); got != e.RUS {
				t.Errorf("Format(RUS, %q) with 0 args = %q, want %q", key, got, e.RUS)
			}
			continue
		}

		wantENU := fmt.Sprintf(e.ENU, args...)
		wantRUS := fmt.Sprintf(e.RUS, args...)
		if strings.Contains(wantENU, "%!") {
			t.Errorf("entry %q: ENU formatting produced a bad-verb output: %q", key, wantENU)
		}
		if strings.Contains(wantRUS, "%!") {
			t.Errorf("entry %q: RUS formatting produced a bad-verb output: %q", key, wantRUS)
		}
		if got := FormatENU(key, args...); got != wantENU {
			t.Errorf("FormatENU(%q) = %q, want %q", key, got, wantENU)
		}
		if got := FormatRUS(key, args...); got != wantRUS {
			t.Errorf("FormatRUS(%q) = %q, want %q", key, got, wantRUS)
		}
	}
}

func TestNormalizeAndFallback(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"enu", LangENU},
		{"ENU", LangENU},
		{"  enu  ", LangENU},
		{"rus", LangRUS},
		{"RUS", LangRUS},
		{"", LangRUS},
		{"unknown", LangRUS},
		{"deu", LangRUS},
	} {
		if got := Normalize(tc.in); got != tc.want {
			t.Errorf("Normalize(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	// Message falls back for empty / unknown keys.
	if got := Message(LangENU, "", nil, "fallback text"); got != "fallback text" {
		t.Errorf("Message with empty key = %q, want fallback", got)
	}
	if got := Message(LangENU, "no/such/key", []any{1}, "fb2"); got != "fb2" {
		t.Errorf("Message with unknown key = %q, want fallback", got)
	}
	// Message renders a known key.
	if got := Message(LangENU, UISevWarning, nil, "fb3"); got != "warning" {
		t.Errorf("Message(ENU, UISevWarning) = %q, want %q", got, "warning")
	}
	if got := Message(LangRUS, MsgCAL040ConflictNoFreeID,
		[]any{"Table", 50001, "t50001 - A.txt", 1, 50000, 50010}, "fb4"); got !=
		"дубликат Table ID 50001 в t50001 - A.txt:1 — КОНФЛИКТ, разрешите вручную (нет свободного ID в настроенном диапазоне 50000-50010)" {
		t.Errorf("Message(RUS, MsgCAL040ConflictNoFreeID) = %q", got)
	}

	// Format with 0 args returns the template/key untouched, even when the
	// string contains a literal %.
	if got := Format(LangENU, "literal 100% not a verb"); got != "literal 100% not a verb" {
		t.Errorf("Format with unknown key containing %% = %q, want key returned verbatim", got)
	}
	if got := Format(LangENU, UIGitLabSummaryClean); !strings.HasPrefix(got, "### ✅") || strings.Contains(got, "%!") {
		t.Errorf("Format(0 args) on known key = %q", got)
	}
}
