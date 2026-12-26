package rules

import (
	"reflect"
	"strings"
	"testing"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/objectfile"
)

func TestLexReusableBodyTokensOffsetsAndPrefix(t *testing.T) {
	raw := "    BEGIN\r\n      X := 1;\r\n    END;\r\n"
	bodyStart := strings.Index(raw, "BEGIN")
	bodyEnd := strings.Index(raw, "END;") + len("END;")
	tokens, ok := balancedBodyTokens(raw, 0, bodyStart, bodyEnd, false)
	if !ok {
		t.Fatal("balancedBodyTokens rejected whitespace-only indentation prefix")
	}
	if got, want := cal.Render(tokens), raw[:bodyEnd]; got != want {
		t.Fatalf("primary tokens are not lossless:\n got %q\nwant %q", got, want)
	}
	if len(tokens) < 2 || tokens[0].Kind != cal.TokWhitespace || tokens[0].Start != 0 || tokens[0].End != bodyStart {
		t.Fatalf("indentation token mismatch: %+v", tokens[:min(2, len(tokens))])
	}
	if tokens[1].Start != bodyStart || tokens[1].Text != "BEGIN" {
		t.Fatalf("BEGIN token must stay at original offset %d: %+v", bodyStart, tokens[1])
	}
	inline := "    PROCEDURE Inline@1(); BEGIN\r\n      X := 1;\r\n    END;\r\n"
	inlineStart := strings.Index(inline, "BEGIN")
	inlineEnd := strings.Index(inline, "END;") + len("END;")
	if toks, ok := balancedBodyTokens(inline, 0, inlineStart, inlineEnd, false); !ok || toks != nil {
		t.Fatalf("non-whitespace prefix must fall back, got ok=%v tokens=%d", ok, len(toks))
	}

}

// TestBalanceAndFormatConsumeProvidedTokens proves token reuse without timing:
// altered token streams must drive the balance decision and formatting result,
// which is impossible if either function silently re-lexes the source text.
func TestBalanceAndFormatConsumeProvidedTokens(t *testing.T) {
	raw := "    BEGIN X := 1; END;"
	if hasBalancedBody(raw, len(raw), cal.Lex("BEGIN X := 1;"), false) {
		t.Fatal("balance check ignored the supplied stream with a missing END")
	}
	body := "    BEGIN\r\n      if X THEN\r\n        Y := 1;\r\n    END;\r\n"
	bodyTokens := cal.Lex(body)
	mutatedIf := false
	for i := range bodyTokens {
		if bodyTokens[i].IsWord("if") {
			bodyTokens[i].Text = "IF"
			mutatedIf = true
			break
		}
	}
	if !mutatedIf {
		t.Fatal("fixture token if not found")
	}
	cfg := config.AllDisabled()
	cfg.SetRuleEnabled(config.RuleKeywordCasing, true)
	obj := &objectfile.ObjectFile{Raw: body, LineEnding: "\r\n"}

	got, diags := formatCodeBodyWithTokens(body, bodyTokens, 4, false, cfg, obj, nil, nil, 0, nil, nil)
	if got != body {
		t.Fatalf("formatCodeBodyWithTokens did not consume provided tokens:\n--- GOT ---\n%s\n--- WANT ---\n%s", got, body)
	}
	if len(diags) != 0 {
		t.Fatalf("formatCodeBodyWithTokens emitted diagnostics with pre-uppercased tokens: %+v", diags)
	}

	legacy, legacyDiags := formatCodeBody(body, 4, false, cfg, obj, nil, nil, 0, nil, nil)
	wantLegacy := strings.Replace(body, "if X", "IF X", 1)
	if legacy != wantLegacy {
		t.Fatalf("formatCodeBody wrapper mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", legacy, wantLegacy)
	}
	if len(legacyDiags) != 1 || legacyDiags[0].Rule != config.RuleKeywordCasing {
		t.Fatalf("formatCodeBody wrapper diagnostics mismatch: %+v", legacyDiags)
	}
}

// TestFormatCodeBodyWithTokensResetsAfterChange feeds the initial primary
// tokens into a body whose first pass removes a commented-out line. If stale
// token offsets survived that edit, later casing/spacing edits would corrupt the
// shifted text instead of matching the exact expected output and wrapper.
func TestFormatCodeBodyWithTokensResetsAfterChange(t *testing.T) {
	body := "    BEGIN\r\n" +
		"      // Removed := 1;\r\n" +
		"      if ValueL>0 then\r\n" +
		"        ValueL:=ValueL+1;\r\n" +
		"    END;\r\n"
	want := "    BEGIN\r\n" +
		"      IF ValueL > 0 THEN\r\n" +
		"        ValueL := ValueL + 1;\r\n" +
		"    END;\r\n"
	cfg := formatPerfRuleConfig()
	obj := &objectfile.ObjectFile{Raw: body, LineEnding: "\r\n"}

	got, diags := formatCodeBodyWithTokens(body, cal.Lex(body), 4, false, cfg, obj, nil, nil, 0, nil, nil)
	if got != want {
		t.Fatalf("formatCodeBodyWithTokens mismatch after text change:\n--- GOT ---\n%s\n--- WANT ---\n%s", got, want)
	}
	if len(diags) == 0 {
		t.Fatal("expected formatting diagnostics for dirty body")
	}
	legacy, legacyDiags := formatCodeBody(body, 4, false, cfg, obj, nil, nil, 0, nil, nil)
	if legacy != got {
		t.Fatalf("primary-token body differs from wrapper:\n--- tokens ---\n%s\n--- wrapper ---\n%s", got, legacy)
	}
	if !reflect.DeepEqual(diags, legacyDiags) {
		t.Fatalf("primary-token diagnostics differ from wrapper:\n--- tokens ---\n%+v\n--- wrapper ---\n%+v", diags, legacyDiags)
	}

	again, againDiags := formatCodeBodyWithTokens(got, cal.Lex(got), 4, false, cfg, obj, nil, nil, 0, nil, nil)
	if again != got {
		t.Fatalf("repeat run changed formatted body:\n--- FIRST ---\n%s\n--- SECOND ---\n%s", got, again)
	}
	if len(againDiags) != 0 {
		t.Fatalf("repeat run emitted diagnostics: %+v", againDiags)
	}
}

func TestFormatBalanceReuseExactEdits(t *testing.T) {
	const dirty = "    BEGIN\n      if ValueL>0 then\n        ValueL:=ValueL+1;;\n    END;"
	const clean = "    BEGIN\n      IF ValueL > 0 THEN\n        ValueL := ValueL + 1;\n    END;"
	const inline = "    PROCEDURE Inline@1(); begin\n      if Flag>0 then\n        exit;;\n    end;"
	const inlineClean = "    PROCEDURE Inline @ 1();\n    BEGIN\n      IF Flag > 0 THEN\n        EXIT;\n    END;"
	const insert = "             begin\n               TriggerVar:=TriggerVar+1;;\n             end;"
	const deleteBody = "begin\n                   TriggerVar:=1;;\n             end;"
	const insertClean = "             BEGIN\n               TriggerVar := TriggerVar + 1;\n             END;"
	const deleteClean = "BEGIN\n               TriggerVar := 1;\n             END;"
	const main = "\n    BEGIN\n    END."
	for _, tc := range []struct {
		name, props, code string
		changes           [][2]string
	}{
		{"procedure", "", "    PROCEDURE Dirty@1();\n    VAR\n      ValueL@1000 : Integer;\n" + dirty + main,
			[][2]string{{dirty, clean}}},
		{"inline header", "", inline + main, [][2]string{{inline, inlineClean}}},
		{"triggers with and without VAR",
			"    OnInsert=VAR\n               TriggerVar@1000 : Integer;\n" + insert + "\n    OnDelete=" + deleteBody, main,
			[][2]string{{insert, insertClean}, {deleteBody, deleteClean}}},
		{"unclosed", "", "    PROCEDURE Unclosed@1();\n    BEGIN\n      if Flag>0 then begin\n        DoA();;\n      end;", nil},
		{"extra END", "", "    PROCEDURE ExtraEnd@1();\n" + dirty + "\n    END;" + main, nil},
		{"extra trigger END", "    OnRun=begin\n      if Flag>0 then\n        DoA();;\n    end;\n    end;", main, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			crlf := func(s string) string { return strings.ReplaceAll(s, "\n", "\r\n") }
			src := crlf("OBJECT Table 50122 Format\n{\n  PROPERTIES\n  {\n" + tc.props + "\n  }\n  FIELDS\n  {\n    { 1 ; ;Entry No. ;Integer }\n  }\n  CODE\n  {\n" + tc.code + "\n  }\n}\n")
			cfg := formatPerfRuleConfig()
			obj, edits, diags := runFormatRulesForTest(t, src, cfg, diffscope.FullFileScope())
			if len(edits) != len(tc.changes) || (len(diags) == 0) != (len(tc.changes) == 0) {
				t.Fatalf("got edits %+v and diagnostics %+v, want %d edits", edits, diags, len(tc.changes))
			}
			want := src
			for i, change := range tc.changes {
				old, newText := crlf(change[0]), crlf(change[1])
				start := strings.Index(src, old)
				if start < 0 || edits[i].Start != start || edits[i].End != start+len(old) || edits[i].NewText != newText {
					t.Fatalf("edit %d = %+v, want [%d,%d) %q", i, edits[i], start, start+len(old), newText)
				}
				want = strings.Replace(want, old, newText, 1)
			}
			if got := string(obj.ApplyEdits(edits)); got != want {
				t.Fatalf("got %q, want %q", got, want)
			}
			_, again, ds := runFormatRulesForTest(t, want, cfg, diffscope.FullFileScope())
			if len(again) != 0 || len(ds) != 0 {
				t.Fatalf("repeat run edits %+v, diagnostics %+v", again, ds)
			}
		})
	}
}
