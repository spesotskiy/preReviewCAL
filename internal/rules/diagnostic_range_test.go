package rules

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"prereviewcal/internal/config"
	"prereviewcal/internal/objectfile"
	"prereviewcal/internal/textpos"
	"prereviewcal/internal/uniqueness"
)

func rangeTestWS(t *testing.T, cfg *config.Config) *objectfile.WorkspaceIndex {
	t.Helper()
	root := repoRoot(t)
	return objectfile.NewWorkspaceIndex(filepath.Join(root, "testdata", "symbols"), cfg.FileNaming)
}

func runRangeFixture(t *testing.T, src string) ([]byte, *Result) {
	t.Helper()
	cfg := config.Default()
	ws := rangeTestWS(t, cfg)
	input := []byte(src)
	res, err := Process(input, cfg, ws)
	if err != nil {
		t.Fatalf("Process: %v", err)
	}
	return input, res
}

func diagsByRule(diags []Diagnostic, rule string) []Diagnostic {
	var out []Diagnostic
	for _, d := range diags {
		if d.Rule == rule {
			out = append(out, d)
		}
	}
	return out
}

func requireExactSlice(t *testing.T, input []byte, res *Result, rule, expected string) Diagnostic {
	t.Helper()
	ruleDiags := diagsByRule(res.Diagnostics, rule)
	if len(ruleDiags) == 0 {
		t.Fatalf("%s: no diagnostic produced; all diagnostics: %+v", rule, res.Diagnostics)
	}
	for _, d := range ruleDiags {
		if !d.HasRange() {
			continue
		}
		if d.Start < 0 || d.End > len(input) || d.End <= d.Start {
			t.Errorf("%s: invalid range [%d,%d) for input len %d", rule, d.Start, d.End, len(input))
			continue
		}
		if got := string(input[d.Start:d.End]); got == expected {
			return d
		}
	}
	var got []string
	for _, d := range ruleDiags {
		if d.HasRange() && d.Start >= 0 && d.End <= len(input) {
			got = append(got, string(input[d.Start:d.End]))
		} else {
			got = append(got, "<no range>")
		}
	}
	t.Fatalf("%s: expected a diagnostic spanning %q, got slices %q; diagnostics: %+v", rule, expected, got, ruleDiags)
	return Diagnostic{}
}

func TestDiagnosticRangesGoldenCorpus(t *testing.T) {
	root := repoRoot(t)
	cfg := config.Default()
	ws := rangeTestWS(t, cfg)
	metaByRule := make(map[string]config.RuleMeta)
	for _, m := range config.AllRuleMeta() {
		metaByRule[m.ID] = m
	}

	casesDir := filepath.Join(root, "testdata", "cases")
	entries, err := os.ReadDir(casesDir)
	if err != nil {
		t.Fatalf("read testdata/cases: %v", err)
	}

	total, ranged := 0, 0
	missingByRule := make(map[string]int)
	files := 0
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		inputDir := filepath.Join(casesDir, entry.Name(), "input")
		inFiles, err := os.ReadDir(inputDir)
		if err != nil {
			t.Fatalf("read input dir %s: %v", entry.Name(), err)
		}
		for _, f := range inFiles {
			if f.IsDir() || !strings.HasSuffix(strings.ToLower(f.Name()), ".txt") {
				continue
			}
			input, err := os.ReadFile(filepath.Join(inputDir, f.Name()))
			if err != nil {
				t.Fatal(err)
			}
			files++
			res, err := Process(input, cfg, ws)
			if err != nil {
				t.Fatalf("Process(%s/%s): %v", entry.Name(), f.Name(), err)
			}
			idx := textpos.NewLineIndex(string(input))
			for _, d := range res.Diagnostics {
				meta, ok := metaByRule[d.Rule]
				if !ok || meta.Category == config.CategoryFormat {
					continue
				}
				total++
				if d.Start < 0 {
					if d.End != -1 {
						t.Errorf("%s/%s %s: Start=%d but End=%d; must both be -1", entry.Name(), f.Name(), d.Rule, d.Start, d.End)
					}
					missingByRule[d.Rule]++
					t.Logf("no range: %s/%s %s line %d: %s", entry.Name(), f.Name(), d.Rule, d.SourceLine(), d.Message)
					continue
				}
				ranged++
				if d.End <= d.Start {
					t.Errorf("%s/%s %s: non-positive range [%d,%d) slice=%q", entry.Name(), f.Name(), d.Rule, d.Start, d.End, snippet(input, d.Start, d.End))
					continue
				}
				if d.Start < 0 || d.End > len(input) {
					t.Errorf("%s/%s %s: range [%d,%d) out of input bounds %d", entry.Name(), f.Name(), d.Rule, d.Start, d.End, len(input))
					continue
				}
				if !utf8.RuneStart(input[d.Start]) || (d.End < len(input) && !utf8.RuneStart(input[d.End])) {
					t.Errorf("%s/%s %s: range [%d,%d) splits UTF-8 rune", entry.Name(), f.Name(), d.Rule, d.Start, d.End)
				}
				if !utf8.ValidString(string(input[d.Start:d.End])) {
					t.Errorf("%s/%s %s: invalid UTF-8 slice %q", entry.Name(), f.Name(), d.Rule, string(input[d.Start:d.End]))
				}
				line := idx.Line1Based(d.Start)
				if line != d.SourceLine() {
					t.Errorf("%s/%s %s: offset %d is on line %d but SourceLine=%d (OriginalLine=%d, Line=%d) slice=%q message=%q",
						entry.Name(), f.Name(), d.Rule, d.Start, line, d.SourceLine(), d.OriginalLine, d.Line, snippet(input, d.Start, d.End), d.Message)
				}
			}
		}
	}
	if total == 0 {
		t.Fatalf("golden corpus produced no non-format diagnostics")
	}
	percent := 100 * float64(ranged) / float64(total)
	t.Logf("golden corpus: %d files, %d/%d non-format diagnostics with byte ranges (%.2f%%)", files, ranged, total, percent)
	if len(missingByRule) > 0 {
		t.Logf("diagnostics without byte ranges by rule: %v", missingByRule)
	}
	if percent < 90 {
		t.Fatalf("byte range coverage %.2f%% < 90%% (missing by rule: %v)", percent, missingByRule)
	}
}

func snippet(input []byte, start, end int) string {
	if start < 0 || end < start || end > len(input) {
		return "<invalid>"
	}
	return string(input[start:end])
}

func TestDiagnosticRangesExactFragments(t *testing.T) {
	cases := []struct {
		name     string
		rule     string
		src      string
		expected string
	}{
		{
			name: "CAL001_unused_local_var",
			rule: config.RuleUnusedLocalVar,
			src: `OBJECT Codeunit 50950 CAL001 Range
{
  OBJECT-PROPERTIES
  {
    Date=09.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE P@1();
    VAR
      UnusedL@1000 : Integer;
      UsedL@1001 : Integer;
    BEGIN
      UsedL := 1;
    END;

    BEGIN
    END.
  }
}
`,
			expected: "UnusedL",
		},
		{
			name: "CAL010_local_var_suffix",
			rule: config.RuleLocalVarSuffix,
			src: `OBJECT Codeunit 50951 CAL010 Range
{
  OBJECT-PROPERTIES
  {
    Date=09.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE P@1();
    VAR
      Total@1000 : Integer;
    BEGIN
      Total := 1;
    END;

    BEGIN
    END.
  }
}
`,
			expected: "Total",
		},
		{
			name: "CAL020_call_parens",
			rule: config.RuleCallParens,
			src: `OBJECT Codeunit 50952 CAL020 Range
{
  OBJECT-PROPERTIES
  {
    Date=09.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE P@1();
    BEGIN
      TODAY;
    END;

    BEGIN
    END.
  }
}
`,
			expected: "TODAY",
		},
		{
			name: "CAL050_string_placeholders",
			rule: config.RuleStringPlaceholders,
			src: `OBJECT Codeunit 50953 CAL050 Range
{
  OBJECT-PROPERTIES
  {
    Date=09.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE P@1();
    VAR
      XL@1000 : Integer;
    BEGIN
      ERROR('%1 %2', XL);
    END;

    BEGIN
    END.
  }
}
`,
			expected: "ERROR",
		},
		{
			name: "CAL052_record_access",
			rule: config.RuleRecordAccess,
			src: `OBJECT Codeunit 50954 CAL052 Range
{
  OBJECT-PROPERTIES
  {
    Date=09.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE P@1();
    VAR
      RecL@1000 : Record 18;
    BEGIN
      RecL.FINDSET();
    END;

    BEGIN
    END.
  }
}
`,
			expected: "FINDSET",
		},
		{
			name: "CAL059_string_truncation",
			rule: config.RuleStringTruncation,
			src: `OBJECT Codeunit 50955 CAL059 Range
{
  OBJECT-PROPERTIES
  {
    Date=09.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE P@1();
    VAR
      ShortL@1000 : Text[10];
      LongL@1001 : Text[50];
    BEGIN
      ShortL := LongL;
    END;

    BEGIN
    END.
  }
}
`,
			expected: "ShortL",
		},
		{
			name: "CAL062_flowfilter_assign",
			rule: config.RuleFlowFilterAssign,
			src: `OBJECT Codeunit 50956 CAL062 Range
{
  OBJECT-PROPERTIES
  {
    Date=09.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE P@1();
    VAR
      LedgerL@1000 : Record 50990;
    BEGIN
      LedgerL."Date Filter" := TODAY();
    END;

    BEGIN
    END.
  }
}
`,
			expected: `"Date Filter"`,
		},
		{
			name: "CAL013_temp_prefix",
			rule: config.RuleTempPrefix,
			src: `OBJECT Codeunit 50957 CAL013 Range
{
  OBJECT-PROPERTIES
  {
    Date=09.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE P@1();
    VAR
      RecL@1000 : Record 18 TEMPORARY;
    BEGIN
      RecL.INIT();
    END;

    BEGIN
    END.
  }
}
`,
			expected: "RecL",
		},
		{
			name: "CAL022_explicit_run_trigger",
			rule: config.RuleRunTrigger,
			src: `OBJECT Codeunit 50958 CAL022 Range
{
  OBJECT-PROPERTIES
  {
    Date=09.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE P@1();
    VAR
      RecL@1000 : Record 18;
    BEGIN
      RecL.INSERT();
    END;

    BEGIN
    END.
  }
}
`,
			expected: "INSERT",
		},
		{
			name: "CAL023_redundant_strsubstno",
			rule: config.RuleStrSubstNo,
			src: `OBJECT Codeunit 50959 CAL023 Range
{
  OBJECT-PROPERTIES
  {
    Date=09.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE P@1();
    BEGIN
      ERROR(STRSUBSTNO('%1', 5));
    END;

    BEGIN
    END.
  }
}
`,
			expected: "STRSUBSTNO('%1', 5)",
		},
		{
			name: "CAL024_symbolic_object_id",
			rule: config.RuleObjectID,
			src: `OBJECT Codeunit 50960 Range Target
{
  OBJECT-PROPERTIES
  {
    Date=09.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE P@1();
    VAR
      RecL@1000 : Record 18;
    BEGIN
      CODEUNIT.RUN(50960, RecL);
    END;

    BEGIN
    END.
  }
}
`,
			expected: "50960",
		},
		{
			name: "CAL068_filter_mask",
			rule: config.RuleFilterMask,
			src: `OBJECT Codeunit 50961 CAL068 Range
{
  OBJECT-PROPERTIES
  {
    Date=09.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE FilterMasks@1(SearchP@1000 : Text[50]);
    VAR
      CustL@1001 : Record 18;
    BEGIN
      CustL.SETFILTER("Name", '*%1*', SearchP);
    END;

    BEGIN
    END.
  }
}
`,
			expected: "SETFILTER",
		},
		{
			name: "CAL069_relation_length",
			rule: config.RuleRelationLength,
			src: `OBJECT Table 50962 CAL069 Range
{
  OBJECT-PROPERTIES
  {
    Date=09.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  FIELDS
  {
    { 1   ;   ;Code No             ;Code10         ;TableRelation=32."Item No." }
  }
  KEYS
  {
    {    ;Code No                                 ;Clustered=Yes }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`,
			expected: "TableRelation",
		},
		{
			name: "CAL071_temp_trigger",
			rule: config.RuleTempTrigger,
			src: `OBJECT Codeunit 50963 CAL071 Range
{
  OBJECT-PROPERTIES
  {
    Date=09.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE P@1();
    VAR
      TempL@1000 : TEMPORARY Record 18;
    BEGIN
      TempL.INSERT(TRUE);
    END;

    BEGIN
    END.
  }
}
`,
			expected: "INSERT",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			input, res := runRangeFixture(t, tc.src)
			d := requireExactSlice(t, input, res, tc.rule, tc.expected)
			if !d.HasRange() {
				t.Fatalf("%s: HasRange() false for %+v", tc.rule, d)
			}
		})
	}
}

func TestDiagnosticRangesCyrillicMultiByte(t *testing.T) {
	src := `OBJECT Codeunit 50970 CAL059 Cyrillic
{
  OBJECT-PROPERTIES
  {
    Date=09.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE P@1();
    VAR
      MsgL@1000 : TextConst 'ENU=Привет мир;RUS=Привет мир';
      ShortL@1001 : Text[10];
      LongL@1002 : Text[50];
    BEGIN
      // Комментарий с кириллицей до нарушения
      MESSAGE(MsgL);
      ShortL := LongL;
    END;

    BEGIN
    END.
  }
}
`
	input, res := runRangeFixture(t, src)
	d := requireExactSlice(t, input, res, config.RuleStringTruncation, "ShortL")
	if !utf8.ValidString(string(input[d.Start:d.End])) {
		t.Fatalf("slice is not valid UTF-8")
	}
	// The Cyrillic comment/TextConst before the violation must not shift the
	// byte range by rune count: the start offset must be the exact byte offset
	// of the ShortL assignment target.
	idx := strings.Index(src, "      ShortL := LongL;")
	if idx < 0 {
		t.Fatal("fixture assignment not found")
	}
	wantStart := idx + len("      ")
	if d.Start != wantStart {
		t.Fatalf("ShortL range start = %d, want byte offset %d (input slice %q)", d.Start, wantStart, string(input[d.Start:d.End]))
	}
}

func TestDiagnosticRangesLeadingBOM(t *testing.T) {
	src := `OBJECT Codeunit 50971 CAL059 BOM
{
  OBJECT-PROPERTIES
  {
    Date=09.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE P@1();
    VAR
      ShortL@1000 : Text[10];
      LongL@1001 : Text[50];
    BEGIN
      ShortL := LongL;
    END;

    BEGIN
    END.
  }
}
`
	cfg := config.Default()
	ws := rangeTestWS(t, cfg)
	input := append([]byte{0xEF, 0xBB, 0xBF}, []byte(src)...)
	res, err := Process(input, cfg, ws)
	if err != nil {
		t.Fatalf("Process BOM: %v", err)
	}
	d := requireExactSlice(t, input, res, config.RuleStringTruncation, "ShortL")
	if d.Start < 3 {
		t.Fatalf("BOM offset not accounted for: Start=%d, want >= 3", d.Start)
	}
	idx := strings.Index(src, "ShortL :=")
	if got, want := d.Start, 3+idx; got != want {
		t.Fatalf("BOM range start = %d, want %d", got, want)
	}
}

func TestDiagnosticRangesStartOffsetZero(t *testing.T) {
	d := newDiag(config.RuleNumericIDUniqueness, SeverityInfo, 1, false, "x").withSpan(0, 6)
	if d.Start != 0 || d.End != 6 {
		t.Fatalf("withSpan(0,6) = [%d,%d), want [0,6)", d.Start, d.End)
	}
	if !d.HasRange() {
		t.Fatalf("Start == 0 must be treated as a valid range, got HasRange()=false")
	}

	// CAL040 object-ID renumber diagnostic points into the OBJECT header.
	src := `OBJECT Codeunit 50972 Range ObjectID
{
  OBJECT-PROPERTIES
  {
    Date=09.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    BEGIN
    END.
  }
}
`
	cfg := config.Default()
	ws := rangeTestWS(t, cfg)
	input := []byte(src)
	act := &uniqueness.Action{ObjectType: "Codeunit", OldID: 50972, NewID: 50973, NewFileName: "c50973 - Range ObjectID.txt"}
	res, err := ProcessWithUniqueness(input, cfg, ws, nil, act)
	if err != nil {
		t.Fatalf("ProcessWithUniqueness: %v", err)
	}
	ruleDiags := diagsByRule(res.Diagnostics, config.RuleNumericIDUniqueness)
	found := false
	for _, d := range ruleDiags {
		if d.HasRange() && snippet(input, d.Start, d.End) == "50972" {
			found = true
			if d.SourceLine() != 1 {
				t.Errorf("CAL040 object ID diagnostic line = %d, want 1", d.SourceLine())
			}
			if d.Start != strings.Index(src, "50972") {
				t.Errorf("CAL040 object ID Start = %d, want %d", d.Start, strings.Index(src, "50972"))
			}
			break
		}
	}
	if !found {
		t.Fatalf("CAL040 object ID diagnostic with span 50972 not found: %+v", ruleDiags)
	}

	// CAL040 intra-object element renumber diagnostic points at the numeric ID.
	src2 := `OBJECT Codeunit 50974 Range Anchor
{
  OBJECT-PROPERTIES
  {
    Date=09.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE P@1();
    VAR
      AL@1000 : Integer;
      BL@1000 : Integer;
    BEGIN
      AL := BL;
    END;

    BEGIN
    END.
  }
}
`
	input2 := []byte(src2)
	res2, err := Process(input2, cfg, ws)
	if err != nil {
		t.Fatalf("Process anchor duplicate: %v", err)
	}
	requireExactSlice(t, input2, res2, config.RuleNumericIDUniqueness, "1000")
}

func TestDiagnosticRangesAfterEarlierShift(t *testing.T) {
	src := `OBJECT Codeunit 50980 CAL059 Shift
{
  OBJECT-PROPERTIES
  {
    Date=09.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE P@1();
    VAR
      UnusedL@1000 : Integer;
      ShortL@1001 : Text[10];
      LongL@1002 : Text[50];
    BEGIN
      ShortL := LongL;
    END;

    BEGIN
    END.
  }
}
`
	input, res := runRangeFixture(t, src)
	// Early CAL001 pass deletes the unused local variable above the assignment;
	// the later CAL059 diagnostic must still point at the original ShortL token.
	var cal059 *Diagnostic
	for i := range res.Diagnostics {
		if res.Diagnostics[i].Rule == config.RuleStringTruncation {
			cal059 = &res.Diagnostics[i]
			break
		}
	}
	if cal059 == nil {
		t.Fatalf("expected CAL059 diagnostic, got %+v", res.Diagnostics)
	}
	if got := snippet(input, cal059.Start, cal059.End); got != "ShortL" {
		t.Fatalf("shifted CAL059 span = %q [%d,%d), want %q; input around: %q", got, cal059.Start, cal059.End, "ShortL", snippet(input, maxInt(0, cal059.Start-20), minInt(len(input), cal059.End+20)))
	}
	wantLine := 0
	for i, line := range strings.Split(src, "\n") {
		if strings.Contains(line, "ShortL := LongL;") {
			wantLine = i + 1
			break
		}
	}
	if cal059.SourceLine() != wantLine {
		t.Errorf("CAL059 SourceLine = %d, want %d", cal059.SourceLine(), wantLine)
	}
	// And the early CAL001 diagnostic itself points at the removed original name.
	requireExactSlice(t, input, res, config.RuleUnusedLocalVar, "UnusedL")
}

func TestDiagnosticRangesCAL006FirstLiteral(t *testing.T) {
	src := `OBJECT Codeunit 50982 CAL006 Range
{
  OBJECT-PROPERTIES
  {
    Date=20.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    VAR
      CompanyNameL@1000 : TextConst 'ENU=Company name;RUS=Название компании';

    PROCEDURE Initialize@1();
    BEGIN
      MESSAGE('Initialize the company now');
      MESSAGE('Second message here');
      MESSAGE(CompanyNameL);
    END;

    BEGIN
    END.
  }
}
`
	const lit = "'Initialize the company now'"
	input, res := runRangeFixture(t, src)
	d := requireExactSlice(t, input, res, config.RuleHardcodedTextConst, lit)
	span := string(input[d.Start:d.End])
	if strings.ContainsAny(span, "\r\n") {
		t.Errorf("CAL006 span must stay on one line, got %q", span)
	}
	if strings.HasPrefix(span, "VAR") {
		t.Errorf("CAL006 span must not start at the global VAR section, got %q", span)
	}
	wantStart := strings.Index(src, lit)
	if d.Start != wantStart {
		t.Errorf("CAL006 Start = %d, want %d", d.Start, wantStart)
	}
	if want := 1 + strings.Count(src[:wantStart], "\n"); d.SourceLine() != want {
		t.Errorf("CAL006 SourceLine = %d, want %d", d.SourceLine(), want)
	}
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func TestDiagnosticRangesInvalidatedInsideRewrittenWith(t *testing.T) {
	src := `OBJECT Codeunit 50981 CAL005 Rewritten Shape
{
  OBJECT-PROPERTIES
  {
    Date=09.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE P@1();
    VAR
      ItemLedgL@1000 : Record 32;
      ShortL@1001 : Text[10];
    BEGIN
      WITH ItemLedgL DO BEGIN
        "Item No." := 'X';
        ShortL := "Item No.";
      END;
    END;

    BEGIN
    END.
  }
}
`
	input, res := runRangeFixture(t, src)
	// CAL005 rewrites the WITH body; a later diagnostic inside that rewritten
	// body cannot be reliably anchored and must have no byte range while keeping
	// the original source line.
	var cal059 *Diagnostic
	cal005Changed := false
	for i := range res.Diagnostics {
		d := &res.Diagnostics[i]
		if d.Rule == config.RuleNoWith && d.Fixed {
			cal005Changed = true
			// CAL005 itself is emitted before its edit layer is applied, so its
			// diagnostic still points at the original WITH keyword.
			if got := snippet(input, d.Start, d.End); got != "WITH" {
				t.Errorf("CAL005 span = %q [%d,%d), want WITH", got, d.Start, d.End)
			}
		}
		if d.Rule == config.RuleStringTruncation {
			cal059 = d
		}
	}
	if !cal005Changed {
		t.Fatalf("expected a fixed CAL005 diagnostic, got %+v", res.Diagnostics)
	}
	if cal059 == nil {
		t.Fatalf("expected CAL059 diagnostic inside rewritten WITH body, got %+v", res.Diagnostics)
	}
	if cal059.Start != -1 || cal059.End != -1 {
		t.Fatalf("CAL059 inside rewritten WITH body must have Start=-1, End=-1, got [%d,%d) slice=%q",
			cal059.Start, cal059.End, snippet(input, cal059.Start, cal059.End))
	}
	wantLine := 0
	for i, line := range strings.Split(src, "\n") {
		if strings.Contains(line, `ShortL := "Item No.";`) {
			wantLine = i + 1
			break
		}
	}
	if cal059.SourceLine() != wantLine {
		t.Errorf("CAL059 SourceLine = %d, want original line %d", cal059.SourceLine(), wantLine)
	}
}

func TestDiagnosticRangesNegativeAndFormat(t *testing.T) {
	// Invalid withSpan arguments leave the range unknown.
	d := newDiag(config.RuleUnusedLocalVar, SeverityWarning, 1, false, "x")
	if bad := d.withSpan(-1, 5); bad.Start != -1 || bad.End != -1 || bad.HasRange() {
		t.Errorf("withSpan(-1,5) = [%d,%d), HasRange=%t; want -1,-1,false", bad.Start, bad.End, bad.HasRange())
	}
	if bad := d.withSpan(10, 5); bad.Start != -1 || bad.End != -1 || bad.HasRange() {
		t.Errorf("withSpan(10,5) = [%d,%d), HasRange=%t; want -1,-1,false", bad.Start, bad.End, bad.HasRange())
	}
	if def := newDiag(config.RuleUnusedLocalVar, SeverityWarning, 1, false, "x"); def.Start != -1 || def.End != -1 {
		t.Errorf("newDiag range = [%d,%d), want [-1,-1)", def.Start, def.End)
	}

	// Format rules (CAL030-CAL034) are not required to provide ranges; when
	// they do, the range must be valid.
	root := repoRoot(t)
	cfg := config.Default()
	ws := rangeTestWS(t, cfg)
	formatInputs, err := filepath.Glob(filepath.Join(root, "testdata", "cases", "cal030_034_formatting", "input", "*.txt"))
	if err != nil || len(formatInputs) == 0 {
		t.Fatalf("format golden input not found: %v", err)
	}
	input, err := os.ReadFile(formatInputs[0])
	if err != nil {
		t.Fatal(err)
	}
	res, err := Process(input, cfg, ws)
	if err != nil {
		t.Fatalf("Process formatting case: %v", err)
	}
	formatRules := map[string]bool{
		config.RuleIndentation: true, config.RuleBeginPlacement: true,
		config.RuleSpacing: true, config.RuleKeywordCasing: true,
		config.RuleBlankLinesAndSemicols: true,
	}
	sawFormat := 0
	for _, d := range res.Diagnostics {
		if !formatRules[d.Rule] {
			continue
		}
		sawFormat++
		if d.Start == -1 && d.End == -1 {
			continue
		}
		if d.Start < 0 || d.End <= d.Start || d.End > len(input) {
			t.Errorf("format diagnostic %s has invalid range [%d,%d): %+v", d.Rule, d.Start, d.End, d)
		}
	}
	if sawFormat == 0 {
		t.Fatalf("expected formatting diagnostics in cal030_034 case")
	}

	// Clean code produces no diagnostics at all.
	clean := `OBJECT Codeunit 50999 Clean Range
{
  OBJECT-PROPERTIES
  {
    Date=09.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    BEGIN
    END.
  }
}
`
	_, cleanRes := runRangeFixture(t, clean)
	if len(cleanRes.Diagnostics) != 0 {
		t.Fatalf("clean code must produce 0 diagnostics, got %+v", cleanRes.Diagnostics)
	}
}

func TestDiagnosticRangesCAL041MultiPass(t *testing.T) {
	base := strings.ReplaceAll(`OBJECT Codeunit 50998 CAL041 MultiPass
{
  OBJECT-PROPERTIES
  {
    Date=09.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    VAR
      GlobalCount@1000 : Integer;
      ConflictVar@1001 : Integer;

    PROCEDURE Run@1();
    BEGIN
    END;

    BEGIN
    END.
  }
}
`, "\n", "\r\n")
	// Incoming adds a pure duplicate GlobalCount (removed in Pass A), a
	// conflicting ConflictVar (reported in Pass B), and a local GlobalCount
	// shadowing the global (reported in shadowWarnings after Pass A/B).
	curr := strings.ReplaceAll(`OBJECT Codeunit 50998 CAL041 MultiPass
{
  OBJECT-PROPERTIES
  {
    Date=09.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    VAR
      GlobalCount@1000 : Integer;
      GlobalCount@1002 : Integer;
      ConflictVar@1001 : Integer;
      ConflictVar@1003 : Decimal;

    PROCEDURE Run@1();
    VAR
      GlobalCount@1004 : Integer;
    BEGIN
      GlobalCount := 1;
    END;

    BEGIN
    END.
  }
}
`, "\n", "\r\n")

	cfg := config.AllDisabled()
	cfg.SetRuleEnabled(config.RuleDuplicateName, true)
	res, err := ProcessDiff([]byte(base), []byte(curr), cfg, nil)
	if err != nil {
		t.Fatalf("ProcessDiff CAL041: %v", err)
	}

	var sawRemoved, sawConflict, sawShadow bool
	for _, d := range res.Diagnostics {
		if d.Rule != config.RuleDuplicateName {
			continue
		}
		if !d.HasRange() || d.End <= d.Start || d.End > len(curr) {
			t.Fatalf("expected valid byte range for CAL041 diag %+v", d)
		}
		got := curr[d.Start:d.End]
		switch {
		case d.Fixed && strings.Contains(d.Message, "GlobalCount"):
			sawRemoved = true
			if got != "GlobalCount" {
				t.Errorf("Pass A removed span = %q, want %q", got, "GlobalCount")
			}
		case !d.Fixed && strings.Contains(d.Message, "ConflictVar"):
			sawConflict = true
			if got != "ConflictVar" {
				t.Errorf("Pass B conflict span = %q, want %q (shifted by Pass A?)", got, "ConflictVar")
			}
		case !d.Fixed && strings.Contains(d.Message, "shadows"):
			sawShadow = true
			if got != "GlobalCount" {
				t.Errorf("shadow warning span = %q, want %q (shifted by Pass A?)", got, "GlobalCount")
			}
		}
	}
	if !sawRemoved || !sawConflict || !sawShadow {
		t.Fatalf("expected Pass A removed (%v), Pass B conflict (%v), and shadow (%v) diagnostics; got %+v",
			sawRemoved, sawConflict, sawShadow, res.Diagnostics)
	}
}
