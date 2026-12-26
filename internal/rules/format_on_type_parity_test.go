package rules

import (
	"bytes"
	"strings"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/objectfile"
)

func categoryFormatOnlyConfig() *config.Config {
	return onlyRuleConfig(
		config.RuleIndentation,
		config.RuleBeginPlacement,
		config.RuleSpacing,
		config.RuleKeywordCasing,
		config.RuleBlankLinesAndSemicols,
	)
}

func formatOnTypeAtMarker(t *testing.T, cfg *config.Config, ws *objectfile.WorkspaceIndex, srcWithMarker, ch string) (raw, out string, edits []TextEdit) {
	t.Helper()
	marker := strings.Index(srcWithMarker, "|")
	if marker < 0 {
		t.Fatal("fixture marker missing")
	}
	insert := ch
	if ch == "\n" {
		insert = "\n"
	}
	raw = srcWithMarker[:marker] + insert + srcWithMarker[marker+1:]
	obj, err := objectfile.Parse([]byte(raw))
	if err != nil {
		t.Fatalf("Parse raw: %v", err)
	}
	edits = FormatOnType(obj, marker+len(insert), ch, cfg, ws)
	validateOnTypeEdits(t, raw, edits)
	out = string(ApplyTextEditsBytes([]byte(raw), edits))
	return raw, out, edits
}

func parityProc(lines ...string) string {
	var b strings.Builder
	b.WriteString("    PROCEDURE TestProc@1000();\n")
	b.WriteString("    VAR\n")
	b.WriteString("      X@1000 : Integer;\n")
	b.WriteString("      Y@1001 : Integer;\n")
	b.WriteString("      Rec@1002 : Record 18;\n")
	b.WriteString("    BEGIN\n")
	for _, line := range lines {
		b.WriteString(line)
		b.WriteString("\n")
	}
	b.WriteString("    END;\n")
	return b.String()
}

func parityBodySkeleton() string {
	return "    PROCEDURE TestProc@1000();\n" +
		"    VAR\n" +
		"      X@1000 : Integer;\n" +
		"      Y@1001 : Integer;\n" +
		"      Rec@1002 : Record 18;\n" +
		"    BEGIN\n" +
		"|\n" +
		"    END;\n"
}

func parityVARSkeleton() string {
	return "    PROCEDURE TestProc@1000();\n" +
		"    VAR\n" +
		"|\n" +
		"    BEGIN\n" +
		"    END;\n"
}

func isOnTypeTriggerChar(ch byte) bool {
	switch ch {
	case ' ', '(', ')', '.', ',', ':', ';', '\n':
		return true
	}
	return false
}

// simulateOnTypeTyping types snippet one character at a time at the marker
// cursor and invokes FormatOnType for every trigger character. It returns the
// resulting source text and the set of trigger characters exercised.
func simulateOnTypeTyping(t *testing.T, cfg *config.Config, ws *objectfile.WorkspaceIndex, skeletonWithMarker, snippet string) (string, map[byte]bool) {
	t.Helper()
	marker := strings.Index(skeletonWithMarker, "|")
	if marker < 0 {
		t.Fatal("skeleton marker missing")
	}
	raw := skeletonWithMarker[:marker] + skeletonWithMarker[marker+1:]
	cursor := marker
	triggered := make(map[byte]bool)
	for i := 0; i < len(snippet); i++ {
		ch := snippet[i]
		if !isOnTypeTriggerChar(ch) {
			raw = raw[:cursor] + string(ch) + raw[cursor:]
			cursor++
			continue
		}
		// Type the trigger character first, then let FormatOnType refine the
		// buffer as the editor would after the character arrives.
		raw = raw[:cursor] + string(ch) + raw[cursor:]
		cursor++
		obj, err := objectfile.Parse([]byte(raw))
		if err != nil {
			t.Fatalf("Parse while typing %q at %q: %v", snippet, ch, err)
		}
		edits := FormatOnType(obj, cursor, string(ch), cfg, ws)
		validateOnTypeEdits(t, raw, edits)
		if len(edits) > 0 {
			nextCursor := adjustOnTypeCursor(cursor, edits)
			raw = string(ApplyTextEditsBytes([]byte(raw), edits))
			cursor = nextCursor
		}
		triggered[ch] = true
	}
	return raw, triggered
}

// TestFormatOnTypeParityWithProcessCategoryFormat types representative C/AL
// constructs character by character, invokes FormatOnType on every trigger
// character, and requires the result to match Process(ModeFix) with only
// CategoryFormat rules enabled on the same typed text.
func TestFormatOnTypeParityWithProcessCategoryFormat(t *testing.T) {
	cfg := categoryFormatOnlyConfig()
	ws := onTypeWorkspace(t, cfg)

	cases := []struct {
		name     string
		skeleton string
		snippet  string
	}{
		{
			name:     "if then begin else begin",
			skeleton: onTypeFullObject(parityBodySkeleton(), "\n"),
			snippet: "IF x>0 THEN BEGIN\n" +
				"y:=x+1;\n" +
				"y:=y+1;\n" +
				"END ELSE BEGIN\n" +
				"y:=x-1;\n" +
				"y:=y-1;\n" +
				"END;",
		},
		{
			name:     "case of",
			skeleton: onTypeFullObject(parityBodySkeleton(), "\n"),
			snippet: "CASE x OF\n" +
				"1:\n" +
				"y:=x+1;\n" +
				"2:\n" +
				"y:=x-1;\n" +
				"END;",
		},
		{
			name:     "repeat until",
			skeleton: onTypeFullObject(parityBodySkeleton(), "\n"),
			snippet: "REPEAT\n" +
				"y:=x+1;\n" +
				"y:=y+1;\n" +
				"UNTIL x>0;",
		},
		{
			name:     "with do begin",
			skeleton: onTypeFullObject(parityBodySkeleton(), "\n"),
			snippet: "WITH Rec DO BEGIN\n" +
				"y:=x+1;\n" +
				"y:=y+1;\n" +
				"END;",
		},
		{
			name:     "if then single statement",
			skeleton: onTypeFullObject(parityBodySkeleton(), "\n"),
			snippet: "IF x>0 THEN\n" +
				"y:=x+1;",
		},
		{
			name:     "if then else single statements",
			skeleton: onTypeFullObject(parityBodySkeleton(), "\n"),
			snippet: "IF x>0 THEN\n" +
				"y:=x+1;\n" +
				"ELSE\n" +
				"y:=x-1;",
		},
		{
			name:     "assignment operators",
			skeleton: onTypeFullObject(parityBodySkeleton(), "\n"),
			snippet: "x:=x+1;\n" +
				"x:=x-1;\n" +
				"x:=(x=0);\n" +
				"x:=(x<>0);",
		},
		{
			name:     "multiline call with commas",
			skeleton: onTypeFullObject(parityBodySkeleton(), "\n"),
			snippet: "MESSAGE(\n" +
				"'%1',\n" +
				"x,\n" +
				"y);",
		},
		{
			name:     "member method call",
			skeleton: onTypeFullObject(parityBodySkeleton(), "\n"),
			snippet:  "Rec.setrange('x',x);",
		},
		{
			name:     "var declarations",
			skeleton: onTypeFullObject(parityVARSkeleton(), "\n"),
			snippet: "X@1000 : Integer;\n" +
				"Y@1001 : array[2] of integer;",
		},
	}

	requiredTriggers := []byte{' ', '(', ')', '.', ',', ':', ';', '\n'}
	exercised := make(map[byte]bool)

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			plainTyped := strings.Replace(tc.skeleton, "|", tc.snippet, 1)
			wantRes, err := Process([]byte(plainTyped), cfg, ws)
			if err != nil {
				t.Fatalf("Process(plain typed): %v", err)
			}

			onTypeOut, triggered := simulateOnTypeTyping(t, cfg, ws, tc.skeleton, tc.snippet)
			for ch := range triggered {
				exercised[ch] = true
			}

			got := onTypeOut
			want := string(wantRes.Output)
			if got != want {
				t.Fatalf("stepwise FormatOnType vs Process(CategoryFormat) mismatch:\n--- ON TYPE ---\n%s\n--- PROCESS ---\n%s\n--- PLAIN TYPED ---\n%s",
					got, want, plainTyped)
			}

			afterRes, err := Process([]byte(onTypeOut), cfg, ws)
			if err != nil {
				t.Fatalf("Process(onTypeOut): %v", err)
			}
			if afterRes.Changed {
				t.Fatalf("Process changed stepwise-formatted output:\n%s", afterRes.Output)
			}
		})
	}

	for _, ch := range requiredTriggers {
		if !exercised[ch] {
			t.Errorf("stepwise parity table did not exercise trigger %q", string(ch))
		}
	}
}

func TestFormatOnTypeNegativeAndEdgeCases(t *testing.T) {
	cfg := categoryFormatOnlyConfig()
	ws := onTypeWorkspace(t, cfg)

	t.Run("unclosed begin", func(t *testing.T) {
		body := "    PROCEDURE TestProc@1000();\n" +
			"    VAR\n" +
			"      X@1000 : Integer;\n" +
			"    BEGIN\n" +
			"      IF X > 0 THEN BEGIN\n" +
			"        x:=1;\n" +
			"        y:=2;|\n" +
			"      END;\n" +
			"      z := 3;\n" +
			"    END;\n"
		raw, out, edits := formatOnTypeAtMarker(t, cfg, ws, onTypeFullObject(body, "\n"), "\n")
		if !strings.Contains(raw, "      z := 3;\n") {
			t.Fatal("fixture lost remainder line")
		}
		if len(edits) == 0 {
			t.Fatal("expected FormatOnType to format inside the unclosed BEGIN body")
		}
		if !strings.Contains(out, "        y := 2;") {
			t.Fatalf("previous line inside unclosed BEGIN was not formatted:\n%s", out)
		}
		// The remainder after the unfinished body must stay intact byte-for-byte.
		if !strings.Contains(out, "      END;\n      z := 3;\n") {
			t.Fatalf("FormatOnType damaged remainder of procedure:\n%s", out)
		}
		for _, forbidden := range []string{"\x00", "\r\r"} {
			if strings.Contains(out, forbidden) {
				t.Fatalf("FormatOnType produced corrupted output:\n%s", out)
			}
		}
	})

	t.Run("unclosed string literal", func(t *testing.T) {
		body := parityProc("      x := 'unclosed|")
		src := onTypeFullObject(body, "\n")
		for _, ch := range []string{" ", ";"} {
			raw, out, edits := formatOnTypeAtMarker(t, cfg, ws, src, ch)
			if !strings.Contains(raw, "'unclosed") || !strings.Contains(out, "'unclosed") {
				t.Fatalf("unclosed string literal corrupted for %q:\n%s", ch, out)
			}
			// No edit may touch the unterminated literal itself.
			litStart := strings.Index(out, "'unclosed")
			for _, ed := range edits {
				if ed.Start < litStart+len("'unclosed") && ed.End > litStart {
					t.Fatalf("edit %+v overlaps unclosed string literal:\n%s", ed, out)
				}
			}
		}
	})

	t.Run("markers and inline comment", func(t *testing.T) {
		body := "    PROCEDURE TestProc@1000();\n" +
			"    VAR\n" +
			"      X@1000 : Integer;\n" +
			"    BEGIN\n" +
			"      // LCG PSY NAV-46641 23.11.2026 <<\n" +
			"      x:=1{ inline comment }|\n" +
			"      // LCG PSY NAV-46641 23.11.2026 >>\n" +
			"    END;\n"
		_, out, _ := formatOnTypeAtMarker(t, cfg, ws, onTypeFullObject(body, "\n"), ";")
		for _, want := range []string{
			"      // LCG PSY NAV-46641 23.11.2026 <<\n",
			"      // LCG PSY NAV-46641 23.11.2026 >>\n",
			"{ inline comment }",
		} {
			if !strings.Contains(out, want) {
				t.Fatalf("FormatOnType lost marker/comment %q:\n%s", want, out)
			}
		}
	})

	t.Run("mode partial keeps legacy lines byte for byte", func(t *testing.T) {
		base := "OBJECT Codeunit 50001 Partial Legacy\n" +
			"{\n" +
			"  CODE\n" +
			"  {\n" +
			"    PROCEDURE BigProc@1();\n" +
			"    VAR\n" +
			"      X@1000 : Integer;\n" +
			"    BEGIN\n" +
			"      x:=1;\n" +
			"      y:=2;\n" +
			"      z:=3;\n" +
			"      w := 4;\n" +
			"    END;\n" +
			"  }\n" +
			"}\n"
		current := strings.Replace(base, "      w := 4;\n", "      IF X>0 THEN\n        w:=4;\n", 1)
		cfgPartial := categoryFormatOnlyConfig()
		cfgPartial.Diff.MaxOldFunctionLines = 1
		res, err := ProcessDiff([]byte(base), []byte(current), cfgPartial, ws)
		if err != nil {
			t.Fatalf("ProcessDiff: %v", err)
		}
		for _, legacy := range []string{"      x:=1;\n", "      y:=2;\n", "      z:=3;\n"} {
			if !strings.Contains(string(res.Output), legacy) {
				t.Fatalf("ModePartial changed untouched legacy line %q:\n%s", legacy, res.Output)
			}
		}
		if !strings.Contains(string(res.Output), "      IF X > 0 THEN\n") {
			t.Fatalf("ModePartial did not format changed lines:\n%s", res.Output)
		}

		// The cached runFormatRulesWithCache path must match the nil-cache
		// legacy path on the same partial file scope.
		obj, err := objectfile.Parse([]byte(current))
		if err != nil {
			t.Fatalf("Parse current: %v", err)
		}
		fs, err := diffscope.Build([]byte(base), []byte(current), cfgPartial.Diff.MaxOldFunctionLines)
		if err != nil {
			t.Fatalf("diffscope.Build: %v", err)
		}
		uncachedEdits, uncachedDiags := runFormatRules(obj, cfgPartial, ws, fs)
		cachedEdits, cachedDiags := runFormatRulesWithCache(obj, cfgPartial, ws, fs, newUnitBodyCache(nil))
		uncachedOut := string(obj.ApplyEdits(uncachedEdits))
		cachedOut := string(obj.ApplyEdits(cachedEdits))
		if uncachedOut != cachedOut {
			t.Fatalf("partial cache output mismatch:\n--- CACHE ---\n%s\n--- NO CACHE ---\n%s", cachedOut, uncachedOut)
		}
		if len(cachedDiags) != len(uncachedDiags) {
			t.Fatalf("partial cache diag count mismatch: cache=%d uncached=%d", len(cachedDiags), len(uncachedDiags))
		}
	})
}

func TestFormatOnTypeParityIdempotent(t *testing.T) {
	cfg := categoryFormatOnlyConfig()
	ws := onTypeWorkspace(t, cfg)

	// Full Process idempotency.
	src := []byte(onTypeFullObject(parityProc(
		"      if x>0 then",
		"        x:=x+1",
	), "\n"))
	first, err := Process(src, cfg, ws)
	if err != nil {
		t.Fatalf("Process first: %v", err)
	}
	if !first.Changed {
		t.Fatal("first Process run must change dirty input")
	}
	second, err := Process(first.Output, cfg, ws)
	if err != nil {
		t.Fatalf("Process second: %v", err)
	}
	if second.Changed || !bytes.Equal(second.Output, first.Output) {
		t.Fatalf("Process not idempotent:\n--- FIRST ---\n%s\n--- SECOND ---\n%s", first.Output, second.Output)
	}
	if len(second.Diagnostics) != 0 {
		t.Fatalf("second Process run produced diagnostics: %+v", second.Diagnostics)
	}

	// FormatOnType idempotency on an already formatted line.
	body := parityProc("      x:=1|")
	srcWithMarker := onTypeFullObject(body, "\n")
	_, out, edits := formatOnTypeAtMarker(t, cfg, ws, srcWithMarker, ";")
	if len(edits) == 0 {
		t.Fatal("expected FormatOnType edit for dirty line")
	}
	marker := strings.Index(srcWithMarker, "|")
	offset := marker + 1
	adjusted := adjustOnTypeCursor(offset, edits)
	obj2, err := objectfile.Parse([]byte(out))
	if err != nil {
		t.Fatalf("Parse formatted output: %v", err)
	}
	edits2 := FormatOnType(obj2, adjusted, ";", cfg, ws)
	if len(edits2) != 0 {
		t.Fatalf("second FormatOnType call returned %+v on already formatted line", edits2)
	}
	validateOnTypeEdits(t, out, edits2)
}

func TestFormatPassUsesUnitBodyCacheInAnalyze(t *testing.T) {
	cfg := config.Default()
	ws := scaleWorkspace(t)
	data := buildLargeCodeunit(20, nil)

	res, err := ProcessWithOptions(data, cfg, ws, ProcessOptions{Mode: ModeAnalyze, CollectProfile: true})
	if err != nil {
		t.Fatalf("ModeAnalyze: %v", err)
	}
	if res.Profile == nil {
		t.Fatal("nil profile")
	}
	p := profilePass(res.Profile, "format")
	if p == nil {
		t.Fatal("format pass missing in profile")
	}
	if p.CacheHits <= 0 {
		t.Fatalf("format pass in ModeAnalyze recorded CacheHits=%d, misses=%d (want > 0)", p.CacheHits, p.CacheMisses)
	}
}
