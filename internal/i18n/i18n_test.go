package i18n

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
)

// parseVerbs extracts the fmt verbs of a template indexed by 1-based argument
// position, handling %% (literal percent, skipped) and positional %[n]v forms.
func parseVerbs(tmpl string) ([]rune, error) {
	byPos := map[int]rune{}
	nextPos := 1
	maxPos := 0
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
		// skip flags / width / precision before optional [n]
		for i < len(tmpl) && strings.IndexByte("+-# 0123456789.", tmpl[i]) >= 0 {
			i++
		}
		pos := nextPos
		if i < len(tmpl) && tmpl[i] == '[' {
			j := strings.IndexByte(tmpl[i:], ']')
			if j < 0 {
				return nil, fmt.Errorf("unterminated positional index in template %q", tmpl)
			}
			n, err := strconv.Atoi(tmpl[i+1 : i+j])
			if err != nil || n <= 0 {
				return nil, fmt.Errorf("invalid positional index in template %q", tmpl)
			}
			pos = n
			i += j + 1
			// allow flags / width / precision after [n] too
			for i < len(tmpl) && strings.IndexByte("+-# 0123456789.", tmpl[i]) >= 0 {
				i++
			}
		}
		if i >= len(tmpl) {
			return nil, fmt.Errorf("missing verb in template %q", tmpl)
		}
		verb := rune(tmpl[i])
		if prev, exists := byPos[pos]; exists && prev != verb {
			return nil, fmt.Errorf("conflicting verbs %%%c and %%%c for arg %d in template %q", prev, verb, pos, tmpl)
		}
		byPos[pos] = verb
		if pos > maxPos {
			maxPos = pos
		}
		nextPos = pos + 1
		i++
	}
	verbs := make([]rune, maxPos)
	for p := 1; p <= maxPos; p++ {
		v, ok := byPos[p]
		if !ok {
			return nil, fmt.Errorf("gap at arg %d in template %q", p, tmpl)
		}
		verbs[p-1] = v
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
			if (e.ProblemENU == "") != (e.ProblemRUS == "") {
				t.Errorf("entry %q: ProblemENU (%q) and ProblemRUS (%q) must both be set or both empty",
					key, e.ProblemENU, e.ProblemRUS)
				continue
			}
			if e.ProblemENU != "" {
				if e.ProblemENU == e.ENU {
					t.Errorf("entry %q: ProblemENU equals ENU (%q)", key, e.ENU)
				}
				if e.ProblemRUS == e.RUS {
					t.Errorf("entry %q: ProblemRUS equals RUS (%q)", key, e.RUS)
				}
				if got := FormatProblemENU(key); got != e.ProblemENU {
					t.Errorf("FormatProblemENU(%q) with 0 args = %q, want %q", key, got, e.ProblemENU)
				}
				if got := FormatProblemRUS(key); got != e.ProblemRUS {
					t.Errorf("FormatProblemRUS(%q) with 0 args = %q, want %q", key, got, e.ProblemRUS)
				}
			} else {
				if got := FormatProblemENU(key); got != e.ENU {
					t.Errorf("FormatProblemENU(%q) fallback with 0 args = %q, want %q", key, got, e.ENU)
				}
				if got := FormatProblemRUS(key); got != e.RUS {
					t.Errorf("FormatProblemRUS(%q) fallback with 0 args = %q, want %q", key, got, e.RUS)
				}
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

		// ProblemENU / ProblemRUS must either both be empty or both be set,
		// accept the exact same argument types as ENU/RUS, and differ from the
		// applied-fix forms.
		if (e.ProblemENU == "") != (e.ProblemRUS == "") {
			t.Errorf("entry %q: ProblemENU (%q) and ProblemRUS (%q) must both be set or both empty",
				key, e.ProblemENU, e.ProblemRUS)
			continue
		}
		if e.ProblemENU == "" {
			// FormatProblem must fall back cleanly to ENU / RUS.
			if got := FormatProblemENU(key, args...); got != wantENU {
				t.Errorf("FormatProblemENU(%q) fallback = %q, want %q", key, got, wantENU)
			}
			if got := FormatProblemRUS(key, args...); got != wantRUS {
				t.Errorf("FormatProblemRUS(%q) fallback = %q, want %q", key, got, wantRUS)
			}
			continue
		}
		if e.ProblemENU == e.ENU {
			t.Errorf("entry %q: ProblemENU equals ENU (%q)", key, e.ENU)
		}
		if e.ProblemRUS == e.RUS {
			t.Errorf("entry %q: ProblemRUS equals RUS (%q)", key, e.RUS)
		}
		probENUVerbs, err := parseVerbs(e.ProblemENU)
		if err != nil {
			t.Errorf("entry %q: ProblemENU: %v", key, err)
			continue
		}
		probRUSVerbs, err := parseVerbs(e.ProblemRUS)
		if err != nil {
			t.Errorf("entry %q: ProblemRUS: %v", key, err)
			continue
		}
		if len(probENUVerbs) != len(enuVerbs) || len(probRUSVerbs) != len(enuVerbs) {
			t.Errorf("entry %q: problem verb counts ENU=%v RUS=%v must match ENU=%v",
				key, probENUVerbs, probRUSVerbs, enuVerbs)
			continue
		}
		for i := range enuVerbs {
			if probENUVerbs[i] != enuVerbs[i] {
				t.Errorf("entry %q: ProblemENU arg %d verb mismatch: %%%c vs ENU %%%c", key, i, probENUVerbs[i], enuVerbs[i])
			}
			if probRUSVerbs[i] != enuVerbs[i] {
				t.Errorf("entry %q: ProblemRUS arg %d verb mismatch: %%%c vs ENU %%%c", key, i, probRUSVerbs[i], enuVerbs[i])
			}
		}
		wantProbENU := fmt.Sprintf(e.ProblemENU, args...)
		wantProbRUS := fmt.Sprintf(e.ProblemRUS, args...)
		if strings.Contains(wantProbENU, "%!") {
			t.Errorf("entry %q: ProblemENU formatting produced bad-verb output: %q", key, wantProbENU)
		}
		if strings.Contains(wantProbRUS, "%!") {
			t.Errorf("entry %q: ProblemRUS formatting produced bad-verb output: %q", key, wantProbRUS)
		}
		if got := FormatProblemENU(key, args...); got != wantProbENU {
			t.Errorf("FormatProblemENU(%q) = %q, want %q", key, got, wantProbENU)
		}
		if got := FormatProblemRUS(key, args...); got != wantProbRUS {
			t.Errorf("FormatProblemRUS(%q) = %q, want %q", key, got, wantProbRUS)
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
