package config

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestCommentsConfigDefaultsAndOverride(t *testing.T) {
	cfg := Default()
	if cfg.Comments.KeepCommentPrefix != DefaultKeepCommentPrefix {
		t.Errorf("keepCommentPrefix default = %q", cfg.Comments.KeepCommentPrefix)
	}
	marker, commented := cfg.Comments.Patterns()
	if marker == nil || commented == nil {
		t.Fatal("default patterns must compile")
	}
	if !marker.MatchString("    // LCG PSY NAV-46641 23.11.2026 <<") || !marker.MatchString("// LCG LEB STR26165 02.02.2022 >>") {
		t.Error("default codeMarkerPattern must match LCG markers")
	}
	if !marker.MatchString("// LCG IR STR14758 20.08.2020 <<") || !marker.MatchString("// LCG AL STR119 17.09.2008") {
		t.Error("default codeMarkerPattern must match 2-letter team codes and markers without direction")
	}
	if marker.MatchString("// some normal comment") {
		t.Error("normal comment must not match marker pattern")
	}
	for _, code := range []string{
		"OldVal := 1;",
		"IF Cond THEN",
		"DoCleanup();",
		"EXIT;",
		"Rec.FINDFIRST();",
		"УдалитьГТД()",
		"A.B.C(1, 2)",
		"UNTIL Rec.NEXT() = 0",
		"END ELSE BEGIN",
	} {
		if !commented.MatchString(code) {
			t.Errorf("commentedCodePattern must match %q", code)
		}
	}
	for _, text := range []string{
		"Total per line",
		"CAL020: zero-arg calls including TODAY() get ()",
		"see manual for details",
		"see manual (v2)",
		"total amount (net)",
		"If customer is blocked, skip this check",
		"For backward compatibility",
		"With this flag enabled",
		"Case when order is empty",
		"Begin processing orders",
		"'SalesHeader' т.к. переиспользуется JSON структура запроса 'GTD_REVERT'",
	} {
		if commented.MatchString(text) {
			t.Errorf("commentedCodePattern must NOT match explanatory %q", text)
		}
	}

	// Repo root .prereviewcal.json must parse cleanly (valid JSON escaping).
	if _, err := Load("../../.prereviewcal.json"); err != nil {
		t.Errorf("failed to load repo .prereviewcal.json: %v", err)
	}

	custom, err := Parse([]byte(`{"comments":{"keepCommentPrefix":"!!","commentedCodePattern":"(?i)^TODO-CODE"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if custom.Comments.KeepCommentPrefix != "!!" {
		t.Errorf("keepCommentPrefix override = %q", custom.Comments.KeepCommentPrefix)
	}
	if custom.Comments.CodeMarkerPattern != DefaultCodeMarkerPattern {
		t.Error("unset codeMarkerPattern must keep default")
	}
	if m, c := custom.Comments.Patterns(); m == nil || c == nil {
		t.Error("overridden patterns must compile")
	}

	if _, err := Parse([]byte(`{"comments":{"codeMarkerPattern":"(["}}`)); err == nil {
		t.Error("invalid codeMarkerPattern must produce a config error")
	}
}

func TestDefaultCommentedCodePatternSeparatesCodeFromProse(t *testing.T) {
	_, commented := Default().Comments.Patterns()
	if commented == nil {
		t.Fatal("default commentedCodePattern must compile")
	}
	for _, code := range []string{
		"OldVal := 1;",
		`NumberArr[2] := SalesHeader."Job No.";`,
		"IF GenJnlLine.Amount <= 0 THEN",
		`IF STRPOS(Rec."Package Code",'*') > 0 THEN BEGIN`,
		`IF NOT FADeprBook.GET(FA."No.",TaxRegisterSetup."Tax Depreciation Book") THEN`,
		"IF (_CustFilter = '')",
		"THEN SQLBigText.ADDTEXT('  ,@CustomerNo = '''' ')",
		"ELSE",
		"END;",
		"END ELSE BEGIN",
		"MODIFY;",
		"UpdateLineBalance;",
		"SetPoints(Direction::Backward);",
		"ResourceFindCost.RUN(ResCost);",
		"EVALUATE(Type,GetNextParam(ParamString));",
		`CheckLedgEntry2.SETRANGE("Bank Account No.",GenJnlLine."Account No.")`,
		`VALIDATE("Task ID", 0);`,
		"UNTIL Rec.NEXT() = 0",
	} {
		if !commented.MatchString(code) {
			t.Errorf("default commentedCodePattern must match code %q", code)
		}
	}
	for _, text := range []string{
		"The OnRunPreview event expects subscriber following template: Result := <Codeunit>.RUN",
		"If we can't get both entries then the application is not a real application",
		"If not exists then get the day after the last period of opened fiscal year",
		`If "Applied Amount" and Difference have the same sign, then this is an overpayment situation.`,
		"If comparison used <=, it messes up the calculations",
		"If the CRM Unit Group contains > 1 Units, fail",
		"If quote no. is NOT empty that means this sales header came from an existing quote",
		`"Start Date" passed in needs to be adjusted based on the Deferral Code's Start Date setting;`,
		`Example of SearchText = "Search string ''";`,
		"Returns FALSE if CRMSystemuser.FINDFIRST throws an exception, e.g. due to wrong credentials;",
		"Base the customer config template off the first customer template with currency code '' (LCY);",
		"IMPORTSTREAM(stream,description, mime-type,filename)",
		"SORTING(No.) WHERE(No=FILTER(01121212..01454545|31669966),Balance Due=FILTER(>0))",
		"ID1 (IDentification 1)",
		"becomes  ((No ge '01121212' and No le '01445544') or No eq '10000') and ((Name eq 'bob') and Name eq 'frank')",
		"IF (<CAPTIONAREA> = 1) <DIMCAPTIONTYPE>,<DIMCAPTIONREF>",
		"<DataType>   := [Integer]",
		"'0' -> Currency Result := Local Currency Code",
		`NameStartChar ::= ":" | [A-Z] | "_" | [a-z]`,
		"<PeriodFormula> ::= <signed integer> <formula> | blank",
		"Deprecated: OldVal := 1;",
		"LANGUAGE",
		"file.txt",
		"v1.2",
		"Note (see spec",
		"CAL020: zero-arg calls including TODAY() get ()",
		"see manual (v2)",
		"total amount (net)",
		"see manual for details",
		"If customer is blocked, skip this check",
		"For backward compatibility",
		"With this flag enabled",
		"Case when order is empty",
		"Begin processing orders",
	} {
		if commented.MatchString(text) {
			t.Errorf("default commentedCodePattern must NOT match prose %q", text)
		}
	}
}

func TestCommentedCodeClassifierSelection(t *testing.T) {
	for _, tc := range []struct {
		pattern string
		want    bool
	}{
		{"", true},
		{DefaultCommentedCodePattern, true},
		{LegacyDefaultCommentedCodePattern, true},
		{"(?i)^TODO-CODE", false},
	} {
		cc := CommentsConfig{CommentedCodePattern: tc.pattern}
		if got := cc.UsesDefaultCommentedCodeClassifier(); got != tc.want {
			t.Errorf("UsesDefaultCommentedCodeClassifier(%q) = %v, want %v", tc.pattern, got, tc.want)
		}
	}
	if LegacyDefaultCommentedCodePattern == DefaultCommentedCodePattern {
		t.Error("legacy default must stay distinct from the current default")
	}
	if !strings.HasPrefix(LegacyDefaultCommentedCodePattern, "(?i)(:=|;\\s*$|") {
		t.Error("legacy default must keep the original shipped expression")
	}
}

func TestRepoConfigUsesCurrentCommentedCodePattern(t *testing.T) {
	cfg, err := Load("../../.prereviewcal.json")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Comments.CommentedCodePattern != DefaultCommentedCodePattern {
		t.Errorf("repo .prereviewcal.json commentedCodePattern must equal DefaultCommentedCodePattern")
	}
}

func TestLegacyCommentedCodePatternLoadsAsDefaultClassifier(t *testing.T) {
	raw, err := json.Marshal(map[string]any{"comments": map[string]string{"commentedCodePattern": LegacyDefaultCommentedCodePattern}})
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Comments.UsesDefaultCommentedCodeClassifier() {
		t.Error("legacy commentedCodePattern in an old config must use the default classifier")
	}
}
