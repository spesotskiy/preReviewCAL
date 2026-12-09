package rules

import (
	"strings"
	"testing"

	"prereviewcal/internal/config"
)

func cal054OnlyConfig() *config.Config {
	cfg := config.AllDisabled()
	cfg.SetRuleEnabled(config.RuleOptionCaptionCount, true)
	return cfg
}

func cal054Table(fieldsBody string) string {
	return "OBJECT Table 50054 CAL054 Test\r\n" +
		"{\r\n" +
		"  OBJECT-PROPERTIES\r\n" +
		"  {\r\n" +
		"    Date=01.01.20;\r\n" +
		"  }\r\n" +
		"  PROPERTIES\r\n" +
		"  {\r\n" +
		"  }\r\n" +
		"  FIELDS\r\n" +
		"  {\r\n" +
		fieldsBody +
		"  }\r\n" +
		"}\r\n"
}

func cal054Filter(diags []Diagnostic) []Diagnostic {
	var out []Diagnostic
	for _, d := range diags {
		if d.Rule == config.RuleOptionCaptionCount {
			out = append(out, d)
		}
	}
	return out
}

func cal054Run(t *testing.T, input string) (*Result, []Diagnostic) {
	t.Helper()
	res, err := Process([]byte(input), cal054OnlyConfig(), nil)
	if err != nil {
		t.Fatalf("Process: %v", err)
	}
	return res, cal054Filter(res.Diagnostics)
}

func requireDiag(t *testing.T, diags []Diagnostic, wantLine int, wantMsg string) {
	t.Helper()
	for _, d := range diags {
		if d.Line == wantLine && strings.Contains(d.Message, wantMsg) {
			if d.Severity != SeverityWarning || d.Fixed {
				t.Fatalf("CAL054 diag must be an unfixed warning, got %+v", d)
			}
			return
		}
	}
	t.Fatalf("expected CAL054 warning at line %d containing %q, got %+v", wantLine, wantMsg, diags)
}

// Matching counts: single-line, multi-line wrapped, leading empty option.
func TestCal054MatchingCounts(t *testing.T) {
	input := cal054Table(
		"    { 1   ;   ;Status             ;Option       ;OptionString=[Open,Released];\r\n" +
			"                                                OptionCaptionML=[ENU=Open,Released;RUS=Открыт,Выпущен] }\r\n" +
			"    { 2   ;   ;Stage             ;Option       ;OptionString=[One,Two,Three];\r\n" +
			"                                                OptionCaptionML=[ENU=One,Two,\r\n" +
			"                                                 Three;RUS=Один,Два,\r\n" +
			"                                                 Три] }\r\n" +
			"    { 3   ;   ;DocKind           ;Option       ;OptionString=[ ,Order,Invoice];\r\n" +
			"                                                OptionCaptionML=[ENU=\" ,Order,Invoice\";RUS= ,Заказ,Счёт] }\r\n")
	res, diags := cal054Run(t, input)
	if len(diags) != 0 {
		t.Fatalf("expected no CAL054 diagnostics, got %+v", diags)
	}
	if res.Changed {
		t.Fatalf("CAL054 must not modify the file")
	}
}

// RUS has 2 options while OptionString has 3 -> one warning for RUS only.
func TestCal054RusMismatchOnly(t *testing.T) {
	input := cal054Table(
		"    { 1   ;   ;Status             ;Option       ;OptionString=[Open,Released,Pending];\r\n" +
			"                                                OptionCaptionML=[ENU=Open,Released,Pending;RUS=Открыт,Выпущен] }\r\n")
	res, diags := cal054Run(t, input)
	if len(diags) != 1 {
		t.Fatalf("expected exactly 1 CAL054 diagnostic, got %+v", diags)
	}
	requireDiag(t, diags, 13, "language 'RUS' has 2 option(s), expected 3 to match OptionString (AA0224)")
	if strings.Contains(diags[0].Message, "'ENU'") {
		t.Fatalf("ENU matches, must not be reported: %+v", diags[0])
	}
	if res.Changed {
		t.Fatalf("CAL054 must not modify the file")
	}
}

// OptionString has fewer options than the caption.
func TestCal054OptionStringFewer(t *testing.T) {
	input := cal054Table(
		"    { 1   ;   ;Status             ;Option       ;OptionString=[A,B];\r\n" +
			"                                                OptionCaptionML=[ENU=A,B,C] }\r\n")
	_, diags := cal054Run(t, input)
	if len(diags) != 1 {
		t.Fatalf("expected exactly 1 CAL054 diagnostic, got %+v", diags)
	}
	requireDiag(t, diags, 13, "language 'ENU' has 3 option(s), expected 2 to match OptionString (AA0224)")
}

// Unbracketed values on one line.
func TestCal054UnbracketedValues(t *testing.T) {
	input := cal054Table(
		"    { 1   ;   ;Ok                ;Option       ;OptionString=Open,Released;OptionCaptionML=ENU=Open,Released }\r\n" +
			"    { 2   ;   ;Bad               ;Option       ;OptionString=Open,Released;OptionCaptionML=ENU=Open }\r\n")
	_, diags := cal054Run(t, input)
	if len(diags) != 1 {
		t.Fatalf("expected exactly 1 CAL054 diagnostic, got %+v", diags)
	}
	requireDiag(t, diags, 13, "language 'ENU' has 1 option(s), expected 2 to match OptionString (AA0224)")
}

// Quoted OptionString items protect commas: [Open,Released,"A, B"] = 3 options.
func TestCal054QuotedOptionItems(t *testing.T) {
	input := cal054Table(
		"    { 1   ;   ;Status             ;Option       ;OptionString=[Open,Released,\"A, B\"];\r\n" +
			"                                                OptionCaptionML=[ENU=Open,Released,X;RUS=Открыт,Выпущен,А, Б] }\r\n")
	_, diags := cal054Run(t, input)
	if len(diags) != 1 {
		t.Fatalf("expected exactly 1 CAL054 diagnostic (RUS has 4), got %+v", diags)
	}
	requireDiag(t, diags, 13, "language 'RUS' has 4 option(s), expected 3")
}

// Page CONTROLS entries with a nested PROPERTIES block.
func TestCal054PageControls(t *testing.T) {
	input := "OBJECT Page 50054 CAL054 Page\r\n" +
		"{\r\n" +
		"  OBJECT-PROPERTIES\r\n" +
		"  {\r\n" +
		"    Date=01.01.20;\r\n" +
		"  }\r\n" +
		"  PROPERTIES\r\n" +
		"  {\r\n" +
		"  }\r\n" +
		"  CONTROLS\r\n" +
		"  {\r\n" +
		"    { 1   ;    ;StatusFilter      ;Option       ;\r\n" +
		"      { PROPERTIES\r\n" +
		"        OptionString=[Open,Closed];\r\n" +
		"        OptionCaptionML=[ENU=Open,Closed,All]\r\n" +
		"      }\r\n" +
		"    }\r\n" +
		"  }\r\n" +
		"}\r\n"
	res, diags := cal054Run(t, input)
	if len(diags) != 1 {
		t.Fatalf("expected exactly 1 CAL054 diagnostic, got %+v", diags)
	}
	requireDiag(t, diags, 15, "language 'ENU' has 3 option(s), expected 2 to match OptionString (AA0224)")
	if res.Changed {
		t.Fatalf("CAL054 must not modify the file")
	}
}

// OptionString without OptionCaptionML -> no warning (AA0224 needs both).
func TestCal054OptionStringOnly(t *testing.T) {
	input := cal054Table(
		"    { 1   ;   ;Status             ;Option       ;OptionString=[Open,Released];\r\n" +
			"                                                CaptionML=ENU=Status }\r\n")
	res, diags := cal054Run(t, input)
	if len(diags) != 0 {
		t.Fatalf("expected no CAL054 diagnostics, got %+v", diags)
	}
	if res.Changed {
		t.Fatalf("CAL054 must not modify the file")
	}
}

// Embedded OnValidate trigger containing "OptionString" text must not break
// entry parsing or produce false diagnostics.
func TestCal054EmbeddedTriggerIgnored(t *testing.T) {
	input := cal054Table(
		"    { 1   ;   ;Status             ;Option       ;OptionString=[A,B,C];\r\n" +
			"                                                OnValidate=BEGIN\r\n" +
			"                                                    // OptionString=[A];\r\n" +
			"                                                    IF FORMAT(\"OptionString\") <> '' THEN\r\n" +
			"                                                      Status := Status;\r\n" +
			"                                                  END;\r\n" +
			"                                                OptionCaptionML=[ENU=A,B,C;RUS=А,Б] }\r\n")
	_, diags := cal054Run(t, input)
	if len(diags) != 1 {
		t.Fatalf("expected exactly 1 CAL054 diagnostic (RUS=2 vs 3), got %+v", diags)
	}
	requireDiag(t, diags, 18, "language 'RUS' has 2 option(s), expected 3")
}

// @@@ comment pseudo-language entries are skipped.
func TestCal054SkipsCommentLanguage(t *testing.T) {
	input := cal054Table(
		"    { 1   ;   ;Status             ;Option       ;OptionString=[A,B,C];\r\n" +
			"                                                OptionCaptionML=[ENU=A,B,C;@@@=legacy note, here] }\r\n")
	_, diags := cal054Run(t, input)
	if len(diags) != 0 {
		t.Fatalf("expected no CAL054 diagnostics, got %+v", diags)
	}
}

// CODE / PROPERTIES sections are never scanned.
func TestCal054IgnoresCodeAndProperties(t *testing.T) {
	input := "OBJECT Table 50054 CAL054 Test\r\n" +
		"{\r\n" +
		"  OBJECT-PROPERTIES\r\n" +
		"  {\r\n" +
		"  }\r\n" +
		"  PROPERTIES\r\n" +
		"  {\r\n" +
		"    OptionString=[A,B];\r\n" +
		"  }\r\n" +
		"  FIELDS\r\n" +
		"  {\r\n" +
		"  }\r\n" +
		"  CODE\r\n" +
		"  {\r\n" +
		"    PROCEDURE Foo@1();\r\n" +
		"    BEGIN\r\n" +
		"      // OptionString=[A,B,C];\r\n" +
		"    END;\r\n" +
		"  }\r\n" +
		"}\r\n"
	_, diags := cal054Run(t, input)
	if len(diags) != 0 {
		t.Fatalf("expected no CAL054 diagnostics outside entry sections, got %+v", diags)
	}
}

// Disabled rule -> silence.
func TestCal054DisabledInConfig(t *testing.T) {
	input := cal054Table(
		"    { 1   ;   ;Status             ;Option       ;OptionString=[A,B];\r\n" +
			"                                                OptionCaptionML=[ENU=A,B,C] }\r\n")
	cfg := cal054OnlyConfig()
	cfg.SetRuleEnabled(config.RuleOptionCaptionCount, false)
	res, err := Process([]byte(input), cfg, nil)
	if err != nil {
		t.Fatalf("Process: %v", err)
	}
	if d := cal054Filter(res.Diagnostics); len(d) != 0 {
		t.Fatalf("expected no CAL054 diagnostics when disabled, got %+v", d)
	}
}

// Diff mode: only entries whose OptionString/OptionCaptionML span changed.
func TestCal054DiffModeScopesToChangedLines(t *testing.T) {
	base := cal054Table(
		"    { 1   ;   ;First              ;Option       ;OptionString=[A,B];\r\n" +
			"                                                OptionCaptionML=[ENU=A,B,C] }\r\n" +
			"    { 2   ;   ;Second             ;Option       ;OptionString=[X,Y];\r\n" +
			"                                                OptionCaptionML=[ENU=X,Y,Z] }\r\n")
	curr := cal054Table(
		"    { 1   ;   ;First              ;Option       ;OptionString=[A,B];\r\n" +
			"                                                OptionCaptionML=[ENU=A,B,C] }\r\n" +
			"    { 2   ;   ;Second             ;Option       ;OptionString=[X,Y];\r\n" +
			"                                                OptionCaptionML=[ENU=X,Y,Z,W] }\r\n")
	res, err := ProcessDiff([]byte(base), []byte(curr), cal054OnlyConfig(), nil)
	if err != nil {
		t.Fatalf("ProcessDiff: %v", err)
	}
	diags := cal054Filter(res.Diagnostics)
	if len(diags) != 1 {
		t.Fatalf("expected exactly 1 CAL054 diagnostic (changed field only), got %+v", diags)
	}
	requireDiag(t, diags, 15, "language 'ENU' has 4 option(s), expected 2")
	if res.Changed {
		t.Fatalf("CAL054 must not modify the file")
	}
}

// Enabled by default and present in the rule catalog.
func TestCal054EnabledByDefault(t *testing.T) {
	cfg := config.Default()
	if !cfg.IsRuleEnabled(config.RuleOptionCaptionCount) {
		t.Fatalf("CAL054 must be enabled by default")
	}
	found := false
	for _, code := range config.AllRuleCodes {
		if code == config.RuleOptionCaptionCount {
			found = true
		}
	}
	if !found {
		t.Fatalf("CAL054 missing from AllRuleCodes")
	}
	if !cfg.IsRuleEnabled("CAL054") {
		t.Fatalf("IsRuleEnabled(CAL054) must be true")
	}
}
