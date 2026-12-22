package rules

import (
	"bytes"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/objectfile"
)

func readCaseFixture(t *testing.T, caseName string) []byte {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(repoRoot(t), "testdata", "cases", caseName, "input", "*.txt"))
	if err != nil {
		t.Fatalf("glob fixture %s: %v", caseName, err)
	}
	if len(matches) != 1 {
		t.Fatalf("fixture %s: want 1 input file, got %v", caseName, matches)
	}
	data, err := os.ReadFile(matches[0])
	if err != nil {
		t.Fatalf("read fixture %s: %v", caseName, err)
	}
	return data
}

func onlyRuleConfig(codes ...string) *config.Config {
	cfg := config.AllDisabled()
	for _, code := range codes {
		cfg.SetRuleEnabled(code, true)
	}
	return cfg
}

func ruleConfigWithAutoFix(rule string, auto *bool) *config.Config {
	cfg := onlyRuleConfig(rule)
	rc := cfg.Rules[rule]
	rc.AutoFix = auto
	cfg.Rules[rule] = rc
	return cfg
}

func analyzeMode(t *testing.T, src []byte, cfg *config.Config, ws *objectfile.WorkspaceIndex) *Result {
	t.Helper()
	res, err := ProcessWithOptions(src, cfg, ws, ProcessOptions{Mode: ModeAnalyze})
	if err != nil {
		t.Fatalf("ModeAnalyze: %v", err)
	}
	if res.Changed {
		t.Fatalf("ModeAnalyze reported Changed=true")
	}
	if !bytes.Equal(res.Output, src) {
		t.Fatalf("ModeAnalyze mutated Output:\n--- GOT ---\n%s\n--- WANT ---\n%s", res.Output, src)
	}
	assertAnalyzeDiagnosticsValid(t, src, res.Diagnostics)
	return res
}

func assertAnalyzeDiagnosticsValid(t *testing.T, src []byte, diags []Diagnostic) {
	t.Helper()
	for _, d := range diags {
		if d.Fixed {
			t.Errorf("ModeAnalyze diagnostic %s must have Fixed=false: %+v", d.Rule, d)
		}
		if d.HasRange() {
			if d.Start < 0 || d.End < d.Start || d.End > len(src) {
				t.Errorf("diagnostic %s range [%d,%d) out of input bounds %d", d.Rule, d.Start, d.End, len(src))
			}
		}
		for _, fix := range d.Fixes {
			if strings.TrimSpace(fix.Title) == "" {
				t.Errorf("diagnostic %s has Fix with empty Title", d.Rule)
			}
			if len(fix.Edits) == 0 {
				t.Errorf("diagnostic %s has Fix with no Edits", d.Rule)
			}
			for _, ed := range fix.Edits {
				if ed.Start < 0 || ed.End < ed.Start || ed.End > len(src) {
					t.Errorf("diagnostic %s fix edit [%d,%d) out of input bounds %d", d.Rule, ed.Start, ed.End, len(src))
				}
			}
		}
	}
}

func collectFixEditsByRule(diags []Diagnostic, rule string) []TextEdit {
	var out []TextEdit
	for _, d := range diags {
		if d.Rule != rule {
			continue
		}
		for _, fix := range d.Fixes {
			out = append(out, fix.Edits...)
		}
	}
	return out
}

func hasNonEmptyFix(diags []Diagnostic, rule string) bool {
	for _, d := range diags {
		if d.Rule == rule && len(d.Fixes) > 0 {
			for _, f := range d.Fixes {
				if len(f.Edits) > 0 {
					return true
				}
			}
		}
	}
	return false
}

func hasDiagForRule(diags []Diagnostic, rule string) bool {
	for _, d := range diags {
		if d.Rule == rule {
			return true
		}
	}
	return false
}

func diagSignatures(diags []Diagnostic) []string {
	out := make([]string, 0, len(diags))
	for _, d := range diags {
		out = append(out, d.Rule+"|"+itoa(d.Line)+"|"+d.ProblemMessage(i18n.LangENU))
	}
	sort.Strings(out)
	return out
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

type analyzeFixCase struct {
	name string
	rule string
	src  string
	cfg  func() *config.Config
	ws   *objectfile.WorkspaceIndex
}

func analyzeConsistencyCases(t *testing.T) []analyzeFixCase {
	t.Helper()
	cu := t13Codeunit(t13LocalIn)
	return []analyzeFixCase{
		{
			name: "CAL001_unused_local_var",
			rule: config.RuleUnusedLocalVar,
			src:  string(readCaseFixture(t, "cal001_unused_local")),
			cfg:  func() *config.Config { return onlyRuleConfig(config.RuleUnusedLocalVar) },
		},
		{
			name: "CAL002_unused_global_var",
			rule: config.RuleUnusedGlobalVar,
			src:  string(readCaseFixture(t, "cal002_unused_global")),
			cfg:  func() *config.Config { return onlyRuleConfig(config.RuleUnusedGlobalVar) },
		},
		{
			name: "CAL012_identifier_casing",
			rule: config.RuleIdentifierCasing,
			src:  string(readCaseFixture(t, "cal012_identifier_casing")),
			cfg:  func() *config.Config { return onlyRuleConfig(config.RuleIdentifierCasing) },
		},
		{
			name: "CAL013_temp_prefix",
			rule: config.RuleTempPrefix,
			src:  cu,
			cfg:  func() *config.Config { return onlyRuleConfig(config.RuleTempPrefix) },
		},
		{
			name: "CAL020_call_parens",
			rule: config.RuleCallParens,
			src:  string(readCaseFixture(t, "cal020_call_parens")),
			cfg:  func() *config.Config { return onlyRuleConfig(config.RuleCallParens) },
		},
		{
			name: "CAL021_redundant_parens",
			rule: config.RuleRedundantParens,
			src:  string(readCaseFixture(t, "cal021_redundant_parens")),
			cfg:  func() *config.Config { return onlyRuleConfig(config.RuleRedundantParens) },
		},
		{
			name: "CAL022_run_trigger",
			rule: config.RuleRunTrigger,
			src: rcCodeunitCode(`    PROCEDURE Exact@1;
    VAR
      CustL@1000 : Record 18;
    BEGIN
      CustL.INSERT();
      CustL.MODIFYALL("No.", 'X');
    END;

    BEGIN
    END.
`),
			cfg: func() *config.Config { return onlyRuleConfig(config.RuleRunTrigger) },
		},
		{
			name: "CAL023_strsubstno",
			rule: config.RuleStrSubstNo,
			src:  cal023Object(`ERROR(STRSUBSTNO('Value %1 is bad', x));`),
			cfg:  func() *config.Config { return onlyRuleConfig(config.RuleStrSubstNo) },
		},
		{
			name: "CAL024_object_id",
			rule: config.RuleObjectID,
			src:  cal024Object(`CODEUNIT.RUN(80, Cust);`),
			cfg:  func() *config.Config { return onlyRuleConfig(config.RuleObjectID) },
			ws:   cal024Workspace(t),
		},
		{
			name: "CAL035_commented_code",
			rule: config.RuleCommentedCode,
			src:  string(readCaseFixture(t, "comments_cleanup")),
			cfg:  func() *config.Config { return onlyRuleConfig(config.RuleCommentedCode) },
		},
		{
			name: "CAL052_autofix_count",
			rule: config.RuleRecordAccess,
			src: cal052CodeunitSrc(`    PROCEDURE A@1();
    VAR
      R@1 : Record 18;
    BEGIN
      IF R.COUNT() = 0 THEN EXIT;
    END;

`),
			cfg: func() *config.Config {
				on := true
				return ruleConfigWithAutoFix(config.RuleRecordAccess, &on)
			},
		},
		{
			name: "CAL055_subscriber_local",
			rule: config.RuleEventSignature,
			src: cal055Object(
				"    [EventSubscriber(Codeunit,50055,OnAfterCalc)]\n" +
					"    PROCEDURE OnAfterCalc@10();\n" +
					"    BEGIN\n" +
					"    END;\n"),
			cfg: func() *config.Config { return onlyRuleConfig(config.RuleEventSignature) },
		},
	}
}

func TestAnalyzeModeFixConsistency(t *testing.T) {
	for _, tc := range analyzeConsistencyCases(t) {
		t.Run(tc.name, func(t *testing.T) {
			src := []byte(tc.src)
			cfg := tc.cfg()
			fixRes, err := ProcessWithOptions(src, cfg, tc.ws, ProcessOptions{Mode: ModeFix})
			if err != nil {
				t.Fatalf("ModeFix: %v", err)
			}
			analysis := analyzeMode(t, src, cfg, tc.ws)
			if !hasDiagForRule(analysis.Diagnostics, tc.rule) {
				t.Fatalf("expected a %s diagnostic, got %+v", tc.rule, analysis.Diagnostics)
			}
			if !hasNonEmptyFix(analysis.Diagnostics, tc.rule) {
				t.Fatalf("expected %s Fixes in ModeAnalyze, got %+v", tc.rule, analysis.Diagnostics)
			}
			edits := collectFixEditsByRule(analysis.Diagnostics, tc.rule)
			got := ApplyTextEditsBytes(src, edits)
			if !bytes.Equal(got, fixRes.Output) {
				t.Fatalf("%s fixes mismatch:\n--- GOT ---\n%s\n--- WANT (ModeFix) ---\n%s", tc.rule, got, fixRes.Output)
			}
		})
	}
}

func TestAnalyzeModeDiagnosticParityWithFixCheck(t *testing.T) {
	for _, tc := range analyzeConsistencyCases(t) {
		t.Run(tc.name, func(t *testing.T) {
			src := []byte(tc.src)
			cfg := tc.cfg()
			fixRes, err := ProcessWithOptions(src, cfg, tc.ws, ProcessOptions{Mode: ModeFix})
			if err != nil {
				t.Fatalf("ModeFix: %v", err)
			}
			analysis := analyzeMode(t, src, cfg, tc.ws)
			want := diagSignatures(fixRes.Diagnostics)
			got := diagSignatures(analysis.Diagnostics)
			if len(want) != len(got) {
				t.Fatalf("diagnostic count mismatch: analyze=%d fix=%d\n analyze=%v\n fix=%v",
					len(got), len(want), got, want)
			}
			for i := range want {
				if got[i] != want[i] {
					t.Fatalf("diagnostic parity mismatch at %d:\n analyze=%q\n fix=%q\n analyzeAll=%v\n fixAll=%v",
						i, got[i], want[i], got, want)
				}
			}
		})
	}

	// CAL003 is read-only in both modes: same warning, no Fixes.
	t.Run("CAL003_unused_param", func(t *testing.T) {
		src := readCaseFixture(t, "cal003_unused_param")
		cfg := onlyRuleConfig(config.RuleUnusedParam)
		fixRes, err := ProcessWithOptions(src, cfg, nil, ProcessOptions{Mode: ModeFix})
		if err != nil {
			t.Fatal(err)
		}
		analysis := analyzeMode(t, src, cfg, nil)
		if got, want := diagSignatures(analysis.Diagnostics), diagSignatures(fixRes.Diagnostics); len(got) != len(want) || (len(got) > 0 && got[0] != want[0]) {
			t.Fatalf("CAL003 parity mismatch: analyze=%v fix=%v", got, want)
		}
		for _, d := range analysis.Diagnostics {
			if len(d.Fixes) != 0 {
				t.Errorf("CAL003 must have Fixes=nil, got %+v", d)
			}
		}
	})
}

func TestAnalyzeModeCAL005WithDoesNotMutate(t *testing.T) {
	src := []byte(`OBJECT Codeunit 50105 Analyze With Cascade
{
  OBJECT-PROPERTIES
  {
    Date=19.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE Check@1();
    VAR
      ItemLedgEntryL@1000 : Record 32;
      TotalQtyL@1001 : Decimal;
    BEGIN
      WITH ItemLedgEntryL DO BEGIN
        IF ((Quantity > 0)) THEN BEGIN
          TotalQtyL := TotalQtyL + 1;
        END;
      END;
    END;

    BEGIN
    END.
  }
}
`)
	root := repoRoot(t)
	cfg := config.Default()
	ws := objectfile.NewWorkspaceIndex(filepath.Join(root, "testdata", "symbols"), cfg.FileNaming)
	res := analyzeMode(t, src, cfg, ws)
	if !hasDiagForRule(res.Diagnostics, config.RuleNoWith) {
		t.Fatalf("expected CAL005 diagnostic on WITH file, got %+v", res.Diagnostics)
	}
	// Remaining rules analyze the original immutable buffer: CAL021 must still
	// see the redundant parentheses inside the WITH block.
	if !hasDiagForRule(res.Diagnostics, config.RuleRedundantParens) {
		t.Fatalf("expected CAL021 diagnostic on original WITH buffer, got %+v", res.Diagnostics)
	}
}

func TestAnalyzeModeAllFixturesSmoke(t *testing.T) {
	root := repoRoot(t)
	cfg := config.Default()
	ws := objectfile.NewWorkspaceIndex(filepath.Join(root, "testdata", "symbols"), cfg.FileNaming)
	casesDir := filepath.Join(root, "testdata", "cases")
	entries, err := os.ReadDir(casesDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		t.Run(entry.Name(), func(t *testing.T) {
			inputs, err := filepath.Glob(filepath.Join(casesDir, entry.Name(), "input", "*.txt"))
			if err != nil {
				t.Fatal(err)
			}
			for _, path := range inputs {
				src, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				res := analyzeMode(t, src, cfg, ws)
				edits := CollectFixAllEdits(len(src), res.Diagnostics)
				for i := range edits {
					if edits[i].Start < 0 || edits[i].End < edits[i].Start || edits[i].End > len(src) {
						t.Fatalf("fixAll edit out of range: %+v", edits[i])
					}
					if i > 0 && edits[i].Start < edits[i-1].End {
						t.Fatalf("fixAll edits overlap: %+v then %+v", edits[i-1], edits[i])
					}
				}
				_ = ApplyTextEditsBytes(src, edits)
			}
		})
	}
}

func TestAnalyzeModeAutoFixMatrix(t *testing.T) {
	boolPtr := func(v bool) *bool { return &v }
	type autoCase struct {
		name       string
		rule       string
		src        string
		ws         *objectfile.WorkspaceIndex
		wantChange bool // when autoFix is enabled, source should change
	}
	cases := []autoCase{
		{
			name:       "CAL013",
			rule:       config.RuleTempPrefix,
			src:        t13Codeunit(t13LocalIn),
			wantChange: true,
		},
		{
			name: "CAL022",
			rule: config.RuleRunTrigger,
			src: rcCodeunitCode(`    PROCEDURE Exact@1;
    VAR
      CustL@1000 : Record 18;
    BEGIN
      CustL.INSERT();
    END;

    BEGIN
    END.
`),
			wantChange: true,
		},
		{
			name:       "CAL023",
			rule:       config.RuleStrSubstNo,
			src:        cal023Object(`ERROR(STRSUBSTNO('Value %1 is bad', x));`),
			wantChange: true,
		},
		{
			name:       "CAL024",
			rule:       config.RuleObjectID,
			src:        cal024Object(`CODEUNIT.RUN(80, Cust);`),
			wantChange: true,
		},
		{
			name: "CAL052",
			rule: config.RuleRecordAccess,
			src: cal052CodeunitSrc(`    PROCEDURE A@1();
    VAR
      R@1 : Record 18;
    BEGIN
      IF R.COUNT() = 0 THEN EXIT;
    END;

`),
			wantChange: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.ws == nil && tc.rule == config.RuleObjectID {
				tc.ws = cal024Workspace(t)
			}
			src := []byte(tc.src)
			defaultAuto := config.Default().AutoFixEnabled(tc.rule)
			for _, mode := range []struct {
				name   string
				auto   *bool
				expect bool
			}{
				{"default", nil, defaultAuto},
				{"true", boolPtr(true), true},
				{"false", boolPtr(false), false},
			} {
				t.Run(mode.name, func(t *testing.T) {
					cfg := ruleConfigWithAutoFix(tc.rule, mode.auto)
					fixRes, err := ProcessWithOptions(src, cfg, tc.ws, ProcessOptions{Mode: ModeFix})
					if err != nil {
						t.Fatalf("ModeFix: %v", err)
					}
					analysis := analyzeMode(t, src, cfg, tc.ws)
					if !hasDiagForRule(analysis.Diagnostics, tc.rule) {
						t.Fatalf("expected %s diagnostic, got %+v", tc.rule, analysis.Diagnostics)
					}
					hasFix := hasNonEmptyFix(analysis.Diagnostics, tc.rule)
					if hasFix != mode.expect {
						t.Fatalf("autoFix=%v: hasFix=%v, want %v; diags=%+v", mode.name, hasFix, mode.expect, analysis.Diagnostics)
					}
					if !mode.expect {
						if fixRes.Changed {
							t.Fatalf("autoFix disabled must not change Output in ModeFix")
						}
						edits := collectFixEditsByRule(analysis.Diagnostics, tc.rule)
						if len(edits) != 0 {
							t.Fatalf("autoFix disabled must give zero Fix edits, got %+v", edits)
						}
						return
					}
					edits := collectFixEditsByRule(analysis.Diagnostics, tc.rule)
					got := ApplyTextEditsBytes(src, edits)
					if !bytes.Equal(got, fixRes.Output) {
						t.Fatalf("Fix application mismatch:\n got=%s\nwant=%s", got, fixRes.Output)
					}
					if tc.wantChange && !fixRes.Changed {
						t.Fatalf("expected ModeFix output change for %s", tc.rule)
					}
				})
			}
		})
	}
}

func TestAnalyzeModeCAL024AmbiguousIDRefusesFix(t *testing.T) {
	ws := cal024Workspace(t)
	other, err := objectfile.Parse([]byte(cal024Stub("Codeunit", 80, "Ambiguous Sales-Post")))
	if err != nil {
		t.Fatalf("parse ambiguous stub: %v", err)
	}
	ws.RegisterObject(other)
	if !ws.AmbiguousID("Codeunit", 80) {
		t.Fatalf("test setup: Codeunit 80 should be ambiguous")
	}
	src := []byte(cal024Object(`CODEUNIT.RUN(80, Cust);`))
	cfg := onlyRuleConfig(config.RuleObjectID)
	analysis := analyzeMode(t, src, cfg, ws)
	if len(analysis.Diagnostics) != 0 {
		t.Fatalf("ambiguous ID must not be reported/fixed, got %+v", analysis.Diagnostics)
	}
	if edits := CollectFixAllEdits(len(src), analysis.Diagnostics); len(edits) != 0 {
		t.Fatalf("ambiguous ID must not produce fixAll edits, got %+v", edits)
	}
	fixRes, err := ProcessWithOptions(src, cfg, ws, ProcessOptions{Mode: ModeFix})
	if err != nil {
		t.Fatal(err)
	}
	if fixRes.Changed {
		t.Fatalf("ModeFix must not rewrite ambiguous ID")
	}
}

func TestAnalyzeModeCAL055BothScenarios(t *testing.T) {
	src := []byte(cal055Object(
		"    [EventSubscriber(Codeunit,50055,OnAfterCalc)]\n" +
			"    PROCEDURE OnAfterCalcSub@10();\n" +
			"    BEGIN\n" +
			"    END;\n" +
			"\n" +
			"    [Integration]\n" +
			"    LOCAL PROCEDURE OnIntegration@11(IsHandled@1000 : Boolean);\n" +
			"    BEGIN\n" +
			"    END;\n"))
	cfg := onlyRuleConfig(config.RuleEventSignature)
	analysis := analyzeMode(t, src, cfg, nil)
	if len(analysis.Diagnostics) != 2 {
		t.Fatalf("expected 2 CAL055 diagnostics, got %+v", analysis.Diagnostics)
	}
	var subFound, pubFound bool
	for _, d := range analysis.Diagnostics {
		if d.MessageKey == i18n.MsgCAL055SubscriberNotLocal {
			subFound = true
			if len(d.Fixes) == 0 || len(d.Fixes[0].Edits) != 1 {
				t.Fatalf("subscriber must carry LOCAL insertion Fix, got %+v", d)
			}
			ed := d.Fixes[0].Edits[0]
			if ed.NewText != "LOCAL " || ed.Start != ed.End {
				t.Fatalf("subscriber Fix must insert LOCAL at header start, got %+v", ed)
			}
		}
		if d.MessageKey == i18n.MsgCAL055HandledNotByVar {
			pubFound = true
			if len(d.Fixes) != 0 {
				t.Fatalf("publisher flag warning must have Fixes=nil, got %+v", d)
			}
		}
	}
	if !subFound || !pubFound {
		t.Fatalf("missing subscriber/publisher CAL055 diagnostic: %+v", analysis.Diagnostics)
	}
	fixRes, err := ProcessWithOptions(src, cfg, nil, ProcessOptions{Mode: ModeFix})
	if err != nil {
		t.Fatal(err)
	}
	got := ApplyTextEditsBytes(src, collectFixEditsByRule(analysis.Diagnostics, config.RuleEventSignature))
	if !bytes.Equal(got, fixRes.Output) {
		t.Fatalf("CAL055 Fix application mismatch:\n got=%s\nwant=%s", got, fixRes.Output)
	}
}

func TestAnalyzeModeNegativeCases(t *testing.T) {
	t.Run("CAL003_fixes_nil", func(t *testing.T) {
		src := readCaseFixture(t, "cal003_unused_param")
		cfg := onlyRuleConfig(config.RuleUnusedParam)
		res := analyzeMode(t, src, cfg, nil)
		if len(res.Diagnostics) == 0 {
			t.Fatal("expected CAL003 diagnostic")
		}
		for _, d := range res.Diagnostics {
			if len(d.Fixes) != 0 {
				t.Errorf("CAL003 diagnostic must have Fixes=nil: %+v", d)
			}
		}
	})

	t.Run("disabled_rule_zero_diagnostics_and_fixes", func(t *testing.T) {
		src := readCaseFixture(t, "cal001_unused_local")
		cfg := config.AllDisabled()
		res := analyzeMode(t, src, cfg, nil)
		if len(res.Diagnostics) != 0 {
			t.Fatalf("all-disabled analyze must report 0 diagnostics, got %+v", res.Diagnostics)
		}
		for _, d := range res.Diagnostics {
			if len(d.Fixes) != 0 {
				t.Fatalf("all-disabled analyze must have 0 Fixes, got %+v", d)
			}
		}
	})

	t.Run("excluded_file_rule_disabled", func(t *testing.T) {
		src := readCaseFixture(t, "cal001_unused_local")
		cfg := config.Default()
		rc := cfg.Rules[config.RuleUnusedLocalVar]
		pattern := `(?i)^TEST/`
		rc.ExcludePattern = pattern
		cfg.Rules[config.RuleUnusedLocalVar] = rc
		res, err := ProcessWithOptions(src, cfg, nil, ProcessOptions{
			Mode:     ModeAnalyze,
			FilePath: "TEST/c50001 - Unused Local Var.txt",
		})
		if err != nil {
			t.Fatal(err)
		}
		if hasDiagForRule(res.Diagnostics, config.RuleUnusedLocalVar) || hasNonEmptyFix(res.Diagnostics, config.RuleUnusedLocalVar) {
			t.Fatalf("excluded CAL001 must not report or fix: %+v", res.Diagnostics)
		}
		res2, err := ProcessWithOptions(src, cfg, nil, ProcessOptions{
			Mode:     ModeAnalyze,
			FilePath: "SRC/c50001 - Unused Local Var.txt",
		})
		if err != nil {
			t.Fatal(err)
		}
		if !hasDiagForRule(res2.Diagnostics, config.RuleUnusedLocalVar) || !hasNonEmptyFix(res2.Diagnostics, config.RuleUnusedLocalVar) {
			t.Fatalf("non-excluded CAL001 must report with Fix: %+v", res2.Diagnostics)
		}
	})

	t.Run("cleancode_zero_diagnostics", func(t *testing.T) {
		src := []byte(`OBJECT Codeunit 50557 Clean Codeunit
{
  OBJECT-PROPERTIES
  {
    Date=01.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=CLEAN;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE Iterate@1();
    VAR
      ItemLedgEntryL@1000 : Record 32;
      TotalQtyL@1001 : Decimal;
    BEGIN
      IF ItemLedgEntryL.FINDSET() THEN
        REPEAT
          TotalQtyL += ItemLedgEntryL.Quantity;
        UNTIL ItemLedgEntryL.NEXT() = 0;
    END;

    BEGIN
    END.
  }
}
`)
		cfg := config.Default()
		root := repoRoot(t)
		ws := objectfile.NewWorkspaceIndex(filepath.Join(root, "testdata", "symbols"), cfg.FileNaming)
		res := analyzeMode(t, src, cfg, ws)
		if len(res.Diagnostics) != 0 {
			t.Fatalf("clean codeunit must produce 0 diagnostics, got %+v", res.Diagnostics)
		}
	})
}

func TestCollectFixAllEditsAtomicAndFiltering(t *testing.T) {
	inputLen := 20
	diags := []Diagnostic{
		{Rule: config.RuleUnusedLocalVar, Fixes: []Fix{{Title: "first", Edits: []TextEdit{{Start: 2, End: 5, NewText: "X"}}}}},
		{Rule: config.RuleUnusedGlobalVar, Fixes: []Fix{{Title: "conflict", Edits: []TextEdit{
			{Start: 4, End: 7, NewText: "Y"},
			{Start: 9, End: 10, NewText: "Z"},
		}}}},
		{Rule: config.RuleIdentifierCasing, Fixes: []Fix{{Title: "third", Edits: []TextEdit{{Start: 0, End: 1, NewText: "Q"}}}}},
		{Rule: config.RuleTextConstSuffix, Fixes: []Fix{{Title: "refactor", Edits: []TextEdit{{Start: 12, End: 13, NewText: "R"}}}}},
		{Rule: config.RuleIndentation, Fixes: []Fix{{Title: "format", Edits: []TextEdit{{Start: 14, End: 15, NewText: "F"}}}}},
		{Rule: config.RuleCallParens, Fixes: []Fix{{Title: "invalid", Edits: []TextEdit{
			{Start: 16, End: 17, NewText: "I"},
			{Start: 18, End: inputLen + 1, NewText: "J"},
		}}}},
	}
	got := CollectFixAllEdits(inputLen, diags)
	want := []TextEdit{
		{Start: 0, End: 1, NewText: "Q"},
		{Start: 2, End: 5, NewText: "X"},
	}
	if len(got) != len(want) {
		t.Fatalf("CollectFixAllEdits = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("CollectFixAllEdits[%d] = %+v, want %+v (all=%+v)", i, got[i], want[i], got)
		}
	}

	// Same-point insertions conflict: the second proposal is rejected whole.
	insDiags := []Diagnostic{
		{Rule: config.RuleEventSignature, Fixes: []Fix{{Title: "a", Edits: []TextEdit{{Start: 5, End: 5, NewText: "A"}}}}},
		{Rule: config.RuleCallParens, Fixes: []Fix{{Title: "b", Edits: []TextEdit{{Start: 5, End: 5, NewText: "B"}}}}},
	}
	gotIns := CollectFixAllEdits(10, insDiags)
	if len(gotIns) != 1 || gotIns[0].NewText != "A" {
		t.Fatalf("same-point insertion conflict must reject second proposal, got %+v", gotIns)
	}

	// CAL013 must rename the declaration and its references together.
	src := []byte(t13Codeunit(t13LocalIn))
	cfg := onlyRuleConfig(config.RuleTempPrefix)
	analysis := analyzeMode(t, src, cfg, nil)
	if !hasNonEmptyFix(analysis.Diagnostics, config.RuleTempPrefix) {
		t.Fatalf("test setup: expected CAL013 Fixes")
	}
	all := CollectFixAllEdits(len(src), analysis.Diagnostics)
	if got, want := string(ApplyTextEditsBytes(src, all)), t13Codeunit(t13LocalOut); got != want {
		t.Fatalf("CAL013 Fix All mismatch:\n%s\nwant:\n%s", got, want)
	}
}

func TestAnalyzeModeBOMOffsets(t *testing.T) {
	base := readCaseFixture(t, "cal020_call_parens")
	bomInput := append([]byte{0xEF, 0xBB, 0xBF}, base...)
	cfg := onlyRuleConfig(config.RuleCallParens)
	analysis := analyzeMode(t, bomInput, cfg, nil)
	if !hasNonEmptyFix(analysis.Diagnostics, config.RuleCallParens) {
		t.Fatalf("expected CAL020 Fixes on BOM input")
	}
	edits := collectFixEditsByRule(analysis.Diagnostics, config.RuleCallParens)
	for _, ed := range edits {
		if ed.Start < 3 || ed.End < ed.Start || ed.End > len(bomInput) {
			t.Fatalf("BOM input edit offsets must be in original input bytes (>=3), got %+v", ed)
		}
	}
	// Applying fixes to the BOM input preserves the BOM and matches the
	// non-BOM ModeFix output byte-for-byte apart from that BOM.
	fixRes, err := ProcessWithOptions(base, cfg, nil, ProcessOptions{Mode: ModeFix})
	if err != nil {
		t.Fatal(err)
	}
	want := append([]byte{0xEF, 0xBB, 0xBF}, fixRes.Output...)
	got := ApplyTextEditsBytes(bomInput, edits)
	if !bytes.Equal(got, want) {
		t.Fatalf("BOM Fix application mismatch:\n got=%q\nwant=%q", got, want)
	}
}
