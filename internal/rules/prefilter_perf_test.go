package rules

import (
	"path/filepath"
	"strings"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/objectfile"
)

// --- containsFoldASCIIWord ---

func TestContainsFoldASCIIWordPrefilter(t *testing.T) {
	cases := []struct {
		name string
		s    string
		word string
		want bool
	}{
		{"empty haystack", "", "with", false},
		{"empty word", "abc", "", true},
		{"empty both", "", "", true},
		{"exact at start", "with Rec", "with", true},
		{"exact at end", "Rec with", "with", true},
		{"whole string", "with", "with", true},
		{"mixed case", "wItH Rec dO", "with", true},
		{"upper case", "WITH", "with", true},
		{"substring of identifier", "WithValue := 1;", "with", true},
		{"partial at end", "wit", "with", false},
		{"absent", "BEGIN DoWork(); END;", "with", false},
		{"setrange mixed", "ItemL.SetRange(\"No.\", 'X*');", "setrange", true},
		{"setrange upper", "SETRANGE", "setrange", true},
		{"exit mixed", "eXiT;", "exit", true},
		{"error mixed", "ErRoR('x');", "error", true},
		{"confirm mixed", "CoNfIrM('x')", "confirm", true},
		{"message mixed", "MeSsAgE('x')", "message", true},
		{"strsubstno mixed", "StrSubstNo('x')", "strsubstno", true},
		// Unicode simple case folding: U+017F (ſ) folds with s/S.
		{"long-s setrange", "ſetrange", "setrange", true},
		{"long-s mixed setrange", "ſETRANGE", "setrange", true},
		{"long-s message", "meſſage", "message", true},
		{"long-s strsubstno", "ſtrſubſtno", "strsubstno", true},
		{"long-s partial", "ſetrang", "setrange", false},
		{"long-s does not fold to t", "ſet", "tet", false},
		// U+212A (K, KELVIN SIGN) folds with k/K.
		{"kelvin k", "Key", "key", true},
		{"kelvin alone", "xKy", "k", true},
		{"kelvin does not fold to s", "K", "s", false},
		{"ascii k", "Key", "key", true},
		// Other multi-byte text must not confuse the scan.
		{"cyrillic then keyword", "Привет WITH", "with", true},
		{"cyrillic only", "Привет", "with", false},
		{"keyword after multibyte", "ééexit", "exit", true},
	}
	for _, tc := range cases {
		if got := containsFoldASCIIWord(tc.s, tc.word); got != tc.want {
			t.Errorf("%s: containsFoldASCIIWord(%q, %q) = %v, want %v", tc.name, tc.s, tc.word, got, tc.want)
		}
	}
}

// --- helpers ---

func prefilterDiagRun(t *testing.T, src string, rule string, enable func(cfg *config.Config)) (*Result, []Diagnostic) {
	t.Helper()
	root := repoRoot(t)
	cfg := config.AllDisabled()
	enable(cfg)
	ws := objectfile.NewWorkspaceIndex(filepath.Join(root, "testdata", "symbols"), cfg.FileNaming)
	res, err := Process([]byte(src), cfg, ws)
	if err != nil {
		t.Fatalf("Process failed: %v", err)
	}
	var out []Diagnostic
	for _, d := range res.Diagnostics {
		if d.Rule == rule {
			out = append(out, d)
		}
	}
	return res, out
}

func prefilterLineOf(t *testing.T, src, substr string) int {
	t.Helper()
	for i, line := range strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n") {
		if strings.Contains(line, substr) {
			return i + 1
		}
	}
	t.Fatalf("line containing %q not found", substr)
	return 0
}

// --- CAL005 ---

func TestPrefilterCAL005MixedCaseAndNegatives(t *testing.T) {
	enable := func(cfg *config.Config) { cfg.SetRuleEnabled(config.RuleNoWith, true) }

	// Mixed-case WITH is still eliminated (the pre-filter must not skip it).
	src := withTestObject(`    PROCEDURE UseMixed@1(UseAdoP@1000 : Boolean);
    VAR
      ItemLedgEntryL@1001 : Record 32;
    BEGIN
      wItH ItemLedgEntryL dO
        SetUseADO(UseAdoP);
    END;
`)
	res, diags := prefilterDiagRun(t, src, config.RuleNoWith, enable)
	out := string(res.Output)
	if !strings.Contains(out, "ItemLedgEntryL.SetUseADO(UseAdoP);") {
		t.Errorf("mixed-case WITH must be eliminated and qualified:\n%s", out)
	}
	if strings.Contains(out, "wItH") {
		t.Errorf("mixed-case WITH keyword must be gone:\n%s", out)
	}
	if len(diags) != 1 {
		t.Fatalf("expected exactly 1 CAL005 diagnostic, got %+v", diags)
	}
	d := diags[0]
	if d.Rule != config.RuleNoWith || d.Severity != SeverityInfo || !d.Fixed {
		t.Errorf("unexpected CAL005 diagnostic shape: %+v", d)
	}
	if want := prefilterLineOf(t, src, "wItH"); d.Line != want {
		t.Errorf("CAL005 line = %d, want %d", d.Line, want)
	}
	if start := strings.Index(src, "wItH"); d.Start != start || d.End != start+len("wItH") || src[d.Start:d.End] != "wItH" {
		t.Errorf("CAL005 span = [%d,%d) %q, want [%d,%d) %q", d.Start, d.End, src[d.Start:d.End], start, start+len("wItH"), "wItH")
	}

	// Identifier merely containing "with" as a substring: no false positive.
	src2 := withTestObject(`    PROCEDURE UseValue@1();
    VAR
      WithValue@1000 : Integer;
    BEGIN
      WithValue := 1;
    END;
`)
	res2, diags2 := prefilterDiagRun(t, src2, config.RuleNoWith, enable)
	if len(diags2) != 0 {
		t.Errorf("WithValue := 1; must produce no CAL005 diagnostics, got %+v", diags2)
	}
	if res2.Changed || string(res2.Output) != src2 {
		t.Errorf("body without WITH must stay byte-identical:\n%s", string(res2.Output))
	}

	// Body without WITH at all: untouched fast path.
	src3 := withTestObject(`    PROCEDURE Plain@1();
    VAR
      TotalL@1000 : Integer;
    BEGIN
      TotalL := 1;
      DoWork(TotalL);
    END;
`)
	res3, diags3 := prefilterDiagRun(t, src3, config.RuleNoWith, enable)
	if len(diags3) != 0 {
		t.Errorf("body without WITH must produce no CAL005 diagnostics, got %+v", diags3)
	}
	if res3.Changed || string(res3.Output) != src3 {
		t.Errorf("body without WITH must stay byte-identical:\n%s", string(res3.Output))
	}
}

// --- CAL053 ---

func TestPrefilterCAL053MixedCaseLongSAndNegative(t *testing.T) {
	src := `OBJECT Codeunit 50053 Prefilter SETRANGE
{
  OBJECT-PROPERTIES
  {
    Date=21.11.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE UsesRanges@1();
    VAR
      ItemL@1000 : Record 27;
    BEGIN
      ItemL.SetRange("No.", 'A..Z');
      ItemL.ſetrange("Name", '*X*');
      ItemL.SETFILTER("No.", 'plain');
    END;

    BEGIN
    END.
  }
}
`
	res := processCAL053Only(t, src)
	diags := cal053Diags(res.Diagnostics)
	if len(diags) != 2 {
		t.Fatalf("expected 2 CAL053 diagnostics (mixed-case + long-s), got %+v", diags)
	}
	wantLine1 := prefilterLineOf(t, src, `ItemL.SetRange("No.", 'A..Z');`)
	wantLine2 := prefilterLineOf(t, src, "ſetrange")
	for _, tc := range []struct {
		line  int
		token string
		op    string
	}{
		{wantLine1, "SetRange", ".."},
		{wantLine2, "ſetrange", "*"},
	} {
		var d *Diagnostic
		for i := range diags {
			if diags[i].Line == tc.line {
				d = &diags[i]
			}
		}
		if d == nil {
			t.Errorf("no CAL053 diagnostic at line %d, got %+v", tc.line, diags)
			continue
		}
		if d.Rule != config.RuleSetRangeFilter || d.Severity != SeverityWarning || d.Fixed {
			t.Errorf("unexpected CAL053 diagnostic shape: %+v", d)
		}
		start := strings.Index(src, tc.token)
		if d.Start != start || d.End != start+len(tc.token) || src[d.Start:d.End] != tc.token {
			t.Errorf("CAL053 span for %q = [%d,%d) %q, want [%d,%d)", tc.token, d.Start, d.End, src[d.Start:d.End], start, start+len(tc.token))
		}
		if !strings.Contains(d.Message, "filter operator '"+tc.op+"'") {
			t.Errorf("CAL053 message %q must mention operator %q", d.Message, tc.op)
		}
	}
	if res.Changed {
		t.Errorf("CAL053 is check-only, output must not change")
	}

	// Body without SETRANGE: no diagnostics, untouched.
	clean := strings.Replace(src,
		`      ItemL.SetRange("No.", 'A..Z');
      ItemL.ſetrange("Name", '*X*');
      ItemL.SETFILTER("No.", 'plain');`,
		`      ItemL.SETFILTER("No.", 'A..Z');
      ItemL.Modify;`, 1)
	if clean == src {
		t.Fatal("clean fixture replacement failed")
	}
	res2 := processCAL053Only(t, clean)
	if got := cal053Diags(res2.Diagnostics); len(got) != 0 {
		t.Errorf("body without SETRANGE must produce no CAL053 diagnostics, got %+v", got)
	}
	if res2.Changed {
		t.Errorf("CAL053 is check-only, output must not change")
	}
}

// --- CAL050 ---

func TestPrefilterCAL050MixedCaseAndNegatives(t *testing.T) {
	cases := []struct {
		stmt  string
		fn    string
		inMsg string
	}{
		{"StrSubstNo('Item %1 %2', NoL);", "StrSubstNo", "STRSUBSTNO"},
		{"Error('Bad %1 %2', NoL);", "Error", "ERROR"},
		{"Message('Hi %1 %2', NoL);", "Message", "MESSAGE"},
		{"Confirm('Proceed %1 %2?', TRUE, NoL);", "Confirm", "CONFIRM"},
		{"Meſſage('Hi %1 %2', NoL);", "Meſſage", "MESSAGE"},
		{"ſtrſubſtno('Item %1 %2', NoL);", "ſtrſubſtno", "STRSUBSTNO"},
	}
	for _, tc := range cases {
		d := cal050SingleWarning(t, cal050ProcSrc("", tc.stmt), tc.stmt, tc.fn)
		if d.Rule != config.RuleStringPlaceholders {
			t.Errorf("%s: rule = %q, want %q", tc.stmt, d.Rule, config.RuleStringPlaceholders)
		}
		if !strings.Contains(d.Message, tc.inMsg) || !strings.Contains(d.Message, "up to %2") {
			t.Errorf("%s: message %q must mention %s and up to %%2", tc.stmt, d.Message, tc.inMsg)
		}
	}

	// No '(' at all (even though ERROR is present): no diagnostic.
	if diags := cal050Run(t, cal050ProcSrc("", "ERROR;"), nil, nil); len(diags) != 0 {
		t.Errorf("ERROR without '(' must not warn, got %+v", diags)
	}
	// '(' present but no target call: no diagnostic.
	if diags := cal050Run(t, cal050ProcSrc("", "DoWork(NoL, QtyL);"), nil, nil); len(diags) != 0 {
		t.Errorf("non-target call must not warn, got %+v", diags)
	}
	// Target name without '(' plus unrelated '(' elsewhere: still no warning.
	if diags := cal050Run(t, cal050ProcSrc("", "X := ERROR; DoWork();"), nil, nil); len(diags) != 0 {
		t.Errorf("bare ERROR identifier must not warn, got %+v", diags)
	}
}

// --- CAL058 ---

func TestPrefilterCAL058MixedCaseAndNegative(t *testing.T) {
	cases := []struct {
		name    string
		body    string
		dead    string
		termMsg string
	}{
		{"exit mixed", "      eXiT;\r\n      SomeVar := 1;\r\n", "SomeVar := 1;", "after EXIT"},
		{"error mixed", "      ErRoR('x');\r\n      SomeVar := 1;\r\n", "SomeVar := 1;", "after ERROR"},
	}
	for _, tc := range cases {
		src := cal058Codeunit("Prefilter", tc.body)
		diags := cal058Unreachable(cal058Diags(t, src, nil))
		if len(diags) != 1 {
			t.Fatalf("%s: expected exactly 1 CAL058 diagnostic, got %+v", tc.name, diags)
		}
		d := diags[0]
		if d.Rule != config.RuleUnreachableCode || d.Severity != SeverityWarning || d.Fixed {
			t.Errorf("%s: unexpected diagnostic shape %+v", tc.name, d)
		}
		if !strings.Contains(d.Message, tc.termMsg) {
			t.Errorf("%s: message %q must contain %q", tc.name, d.Message, tc.termMsg)
		}
		if want := prefilterLineOf(t, src, tc.dead); d.Line != want {
			t.Errorf("%s: line = %d, want %d", tc.name, d.Line, want)
		}
		start := strings.Index(src, tc.dead)
		if d.Start != start || d.End != start+len("SomeVar") || src[d.Start:d.End] != "SomeVar" {
			t.Errorf("%s: span = [%d,%d) %q, want [%d,%d) %q", tc.name, d.Start, d.End, src[d.Start:d.End], start, start+len("SomeVar"), "SomeVar")
		}
	}

	// Body with neither EXIT nor ERROR: no diagnostics.
	src := cal058Codeunit("PrefilterClean", "      SomeVar := 1;\r\n      TextVar := 'x';\r\n      DoWork();\r\n")
	if got := cal058Unreachable(cal058Diags(t, src, nil)); len(got) != 0 {
		t.Errorf("body without EXIT/ERROR must produce no CAL058 diagnostics, got %+v", got)
	}
}

// --- allocation regression: fast paths must not allocate ---

func TestPrefilterBodyFastPathsZeroAllocs(t *testing.T) {
	// Sinks live outside the measured closures.
	var textSink string
	var diagSink []Diagnostic
	var intSink []int

	noWithBody := "BEGIN\r\n  TotalL := 1;\r\n  DoWork(TotalL);\r\nEND;\r\n"
	if allocs := testing.AllocsPerRun(100, func() {
		textSink, diagSink, intSink = eliminateWithInBody(noWithBody, nil, nil, nil, nil, nil, 0, "\r\n", 2)
	}); allocs != 0 {
		t.Errorf("eliminateWithInBody(body without WITH) allocs = %v, want 0", allocs)
	}
	if textSink != noWithBody || diagSink != nil || intSink != nil {
		t.Errorf("eliminateWithInBody fast path = (%q, %v, %v), want body unchanged with nil results", textSink, diagSink, intSink)
	}

	noSetRangeBody := "BEGIN\r\n  ItemL.SETFILTER(\"No.\", 'A..Z');\r\n  x := 1;\r\nEND;\r\n"
	if allocs := testing.AllocsPerRun(100, func() {
		diagSink = checkSetRangeFiltersInBody(noSetRangeBody, nil, 0, nil, nil, nil)
	}); allocs != 0 {
		t.Errorf("checkSetRangeFiltersInBody(body without SETRANGE) allocs = %v, want 0", allocs)
	}
	if diagSink != nil {
		t.Errorf("checkSetRangeFiltersInBody fast path = %v, want nil", diagSink)
	}

	noTargetBody := "BEGIN\r\n  DoWork(NoL);\r\n  x := 1;\r\nEND;\r\n"
	if allocs := testing.AllocsPerRun(100, func() {
		diagSink = cal050CheckBody(noTargetBody, nil, nil, nil, nil, nil, 0, nil)
	}); allocs != 0 {
		t.Errorf("cal050CheckBody(body without target calls) allocs = %v, want 0", allocs)
	}
	if diagSink != nil {
		t.Errorf("cal050CheckBody fast path = %v, want nil", diagSink)
	}

	noParenBody := "BEGIN\r\n  ERROR;\r\nEND;\r\n"
	if allocs := testing.AllocsPerRun(100, func() {
		diagSink = cal050CheckBody(noParenBody, nil, nil, nil, nil, nil, 0, nil)
	}); allocs != 0 {
		t.Errorf("cal050CheckBody(body without '(') allocs = %v, want 0", allocs)
	}

	noTerminatorBody := "BEGIN\r\n  SomeVar := 1;\r\n  DoWork();\r\nEND;\r\n"
	if allocs := testing.AllocsPerRun(100, func() {
		diagSink = cal058AnalyzeBody(noTerminatorBody, false, nil, nil, 0)
	}); allocs != 0 {
		t.Errorf("cal058AnalyzeBody(body without EXIT/ERROR) allocs = %v, want 0", allocs)
	}
	if diagSink != nil {
		t.Errorf("cal058AnalyzeBody fast path = %v, want nil", diagSink)
	}

	if allocs := testing.AllocsPerRun(100, func() {
		_ = containsFoldASCIIWord("xxſetrange yy Key", "setrange")
	}); allocs != 0 {
		t.Errorf("containsFoldASCIIWord allocs = %v, want 0", allocs)
	}
}
