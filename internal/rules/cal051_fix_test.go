package rules

import (
	"strings"
	"testing"

	"prereviewcal/internal/config"
)

func verifiedDateConfig(t *testing.T) *config.Config {
	t.Helper()
	cfg, err := config.Parse([]byte(`{"rules":{"CAL051":{"autoFix":true,"sourceLocale":"enu","verifiedFormulas":["1M","-2D","1М","1M+2D","<1M>","0D","1m"]}}}`))
	if err != nil {
		t.Fatal(err)
	}
	only := cal051OnlyConfig()
	only.Rules["CAL051"] = cfg.Rules["CAL051"]
	return only
}

func TestCAL051VerifiedLiterals(t *testing.T) {
	src := strings.ReplaceAll(cal051Fixture("", "", []string{"D := CALCDATE( {keep} '1M', TODAY()); // '1M'", "D := CALCDATE('-2D');", "D := CALCDATE('3W');"}), "\n", "\r\n")
	want := strings.Replace(strings.Replace(src, "'1M'", "'<1M>'", 1), "'-2D'", "'<-2D>'", 1)
	cfg := verifiedDateConfig(t)
	got := cal051Run(t, src, cfg)
	if string(got.Output) != want || len(got.Diagnostics) != 3 {
		t.Fatalf("output %q, diagnostics %+v", got.Output, got.Diagnostics)
	}
	for i, d := range got.Diagnostics {
		if d.Rule != "CAL051" || d.Fixed != (i < 2) || d.SourceLine() != lineOfSrc(t, src, "D :=")+i || src[d.Start:d.End] != "CALCDATE" {
			t.Fatalf("finding %d: %+v", i, d)
		}
		if i < 2 && d.ProblemMessage("rus") == d.LocalizedMessage("rus") {
			t.Fatal("missing pre-fix problem")
		}
	}
	if again := cal051Run(t, want, cfg); again.Changed || len(again.Diagnostics) != 1 || again.Diagnostics[0].Fixed {
		t.Fatalf("second pass: %+v", again.Diagnostics)
	}
	bom := "\ufeff"
	a, err := ProcessWithOptions([]byte(bom+src), cfg, nil, ProcessOptions{Mode: ModeAnalyze})
	if err != nil || a.Changed || len(a.Diagnostics) != 3 {
		t.Fatalf("analyze: %+v %v", a, err)
	}
	edits := CollectFixAllEdits(len(bom+src), a.Diagnostics)
	if len(edits) != 2 || string(ApplyTextEditsBytes(a.Output, edits)) != bom+want {
		t.Fatalf("fix all: %+v", edits)
	}
}

func TestCAL051NoImplicitLocaleOrVerification(t *testing.T) {
	src := cal051Fixture("", "", []string{"D := CALCDATE('1M');"})
	for _, option := range []string{
		`"autoFix":true,"verifiedFormulas":["1M"]`,
		`"autoFix":true,"sourceLocale":"RUS","verifiedFormulas":["1M"]`,
		`"autoFix":true,"sourceLocale":"ENU"`,
		`"autoFix":false,"sourceLocale":"ENU","verifiedFormulas":["1M"]`,
	} {
		cfg, err := config.Parse([]byte(`{"rules":{"CAL051":{` + option + `}}}`))
		if err != nil {
			t.Fatal(err)
		}
		only := cal051OnlyConfig()
		only.Rules["CAL051"] = cfg.Rules["CAL051"]
		r := cal051Run(t, src, only)
		if r.Changed || len(r.Diagnostics) != 1 || r.Diagnostics[0].Fixed || only.AutoFixEnabled("CAL051") {
			t.Errorf("%s: %+v", option, r.Diagnostics)
		}
	}
}

func TestCAL051UnverifiedExpressionsRemainUntouched(t *testing.T) {
	for _, arg := range []string{"'1М'", "'1M+2D'", "'1m'", "'0D'", "'3W'", "'1M',D,D", "'1M',", "STRSUBSTNO('1M',D)", "FormulaTC"} {
		src := cal051Fixture("FormulaTC@1 : TextConst 'ENU=1M';", "", []string{"D := CALCDATE(" + arg + ");"})
		r := cal051Run(t, src, verifiedDateConfig(t))
		if r.Changed || len(r.Diagnostics) != 1 || r.Diagnostics[0].Fixed {
			t.Errorf("%s: %+v", arg, r.Diagnostics)
		}
	}
	src := cal051Fixture("", "", []string{"D := CALCDATE('<1M>');", "D := CALCDATE('1M' + S);", "D := Mgt.CALCDATE('1M');", "WITH Cust DO D := CALCDATE('1M');"})
	r := cal051Run(t, src, verifiedDateConfig(t))
	if r.Changed || len(r.Diagnostics) != 1 || r.Diagnostics[0].Line != lineOfSrc(t, src, "WITH Cust") {
		t.Fatalf("unsafe fix: %+v", r.Diagnostics)
	}
}

func TestCAL051VerifiedDiff(t *testing.T) {
	base := cal051Fixture("", "", []string{"D := CALCDATE('1M');", "D := CALCDATE('3W');", "D := CALCDATE('-2D');"})
	curr := strings.Replace(base, "'3W'", "'1M'", 1)
	cfg := verifiedDateConfig(t)
	cfg.Diff.MaxOldFunctionLines = 1
	r := cal051RunDiff(t, base, curr, cfg)
	if string(r.Output) != strings.Replace(base, "'3W'", "'<1M>'", 1) || len(r.Diagnostics) != 1 || !r.Diagnostics[0].Fixed {
		t.Fatalf("partial: %s %+v", r.Output, r.Diagnostics)
	}
	if r := cal051RunDiff(t, base, base, cfg); r.Changed || len(r.Diagnostics) != 0 {
		t.Fatal("untouched procedure changed")
	}
	cfg.SetRuleEnabled("CAL051", false)
	if r := cal051Run(t, curr, cfg); r.Changed || len(r.Diagnostics) != 0 {
		t.Fatal("disabled rule ran")
	}
}

func TestCAL051FixPreservesOriginalLineAfterCAL001(t *testing.T) {
	src := cal051Fixture("", "UnusedL@1 : Integer;", []string{"D := CALCDATE('1M');"})
	cfg := verifiedDateConfig(t)
	cfg.SetRuleEnabled("CAL001", true)
	res := cal051Run(t, src, cfg)
	ds := cal051Diags(res.Diagnostics)
	out := string(res.Output)
	if strings.Contains(out, "UnusedL") || !strings.Contains(out, "CALCDATE('<1M>')") || len(ds) != 1 || !ds[0].Fixed ||
		ds[0].SourceLine() != lineOfSrc(t, src, "CALCDATE") || ds[0].Line != lineOfSrc(t, out, "CALCDATE") || src[ds[0].Start:ds[0].End] != "CALCDATE" {
		t.Fatalf("CAL051 after cleanup: %+v\n%s", res.Diagnostics, out)
	}
}
