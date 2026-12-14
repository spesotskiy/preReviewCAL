package rules

import (
	"strings"
	"testing"

	"prereviewcal/internal/config"
)

const namingRecordFieldArgsObject = `OBJECT Table 50100 Naming Field Args
{
  PROPERTIES
  {
  }
  FIELDS
  {
    { 1; ; WebSetupID; Code20 }
    { 2; ; Web Setup ID; Code20 }
  }
  CODE
  {
    PROCEDURE Do@1(WebSetupId@1000 : Code[20]);
    BEGIN
      Rec.SETRANGE(WebSetupID, WebSetupId);
      Rec.VALIDATE(WebSetupID, WebSetupId);
      Rec.SETCURRENTKEY("Web Setup ID", "WebSetupID");
      Rec.SETFILTER(WebSetupID, '%1', WebSetupId);
      Rec.SETRANGE(WebSetupID, LOWERCASE(WebSetupId));
      Rec.VALIDATE(WebSetupID, xRec.GETRANGEMAX("WebSetupID"));
      SETRANGE(websetupid, websetupid);
    END;

    BEGIN
    END.
  }
}
`

func namingFieldArgsConfig(rules ...string) *config.Config {
	cfg := config.AllDisabled()
	for _, rule := range rules {
		cfg.SetRuleEnabled(rule, true)
	}
	return cfg
}

func processNamingFieldArgs(t *testing.T, src string, cfg *config.Config) *Result {
	t.Helper()
	res, err := Process([]byte(src), cfg, nil)
	if err != nil {
		t.Fatalf("Process failed: %v", err)
	}
	return res
}

func TestNamingRulesSkipRecordFieldArguments(t *testing.T) {
	cfg := namingFieldArgsConfig(config.RuleIdentifierCasing)
	res := processNamingFieldArgs(t, namingRecordFieldArgsObject, cfg)
	got := string(res.Output)
	if want := strings.Replace(namingRecordFieldArgsObject, "SETRANGE(websetupid, websetupid);", "SETRANGE(websetupid, WebSetupId);", 1); got != want {
		t.Fatalf("CAL012 should adjust only the implicit Record call's value argument:\n%s", got)
	}
	if len(res.Diagnostics) != 1 || res.Diagnostics[0].Rule != config.RuleIdentifierCasing || !res.Diagnostics[0].Fixed {
		t.Fatalf("expected only one CAL012 fix for the value: %+v", res.Diagnostics)
	}
	again := processNamingFieldArgs(t, got, cfg)
	if again.Changed || string(again.Output) != got || len(again.Diagnostics) != 0 {
		t.Fatalf("correct field and value should be left alone: %+v\n%s", again.Diagnostics, again.Output)
	}
}

func TestNamingRulesSuffixAndCasingSkipRecordFields(t *testing.T) {
	cfg := namingFieldArgsConfig(config.RuleLocalVarSuffix, config.RuleParamSuffix, config.RuleIdentifierCasing)
	res := processNamingFieldArgs(t, namingRecordFieldArgsObject, cfg)
	got := string(res.Output)
	for _, want := range []string{
		"PROCEDURE Do@1(WebSetupIdP@1000 : Code[20]);",
		"Rec.SETRANGE(WebSetupID, WebSetupIdP);",
		"Rec.VALIDATE(WebSetupID, WebSetupIdP);",
		`Rec.SETCURRENTKEY("Web Setup ID", "WebSetupID");`,
		"Rec.SETFILTER(WebSetupID, '%1', WebSetupIdP);",
		"Rec.SETRANGE(WebSetupID, LOWERCASE(WebSetupIdP));",
		`Rec.VALIDATE(WebSetupID, xRec.GETRANGEMAX("WebSetupID"));`,
		"SETRANGE(websetupid, WebSetupIdP);",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("output missing %q:\n%s", want, got)
		}
	}
	if len(res.Diagnostics) != 1 || res.Diagnostics[0].Rule != config.RuleParamSuffix || !res.Diagnostics[0].Fixed {
		t.Fatalf("expected only the parameter rename: %+v", res.Diagnostics)
	}
	again := processNamingFieldArgs(t, got, cfg)
	if string(again.Output) != got {
		t.Fatalf("second Process run changed output:\n%s", again.Output)
	}
	if len(again.Diagnostics) != 0 {
		t.Fatalf("second Process run emitted diagnostics: %+v", again.Diagnostics)
	}
}

func TestNamingRulesDistinguishRecordAndUserMethods(t *testing.T) {
	src := `OBJECT Table 50101 Naming Receivers
{
  PROPERTIES
  {
  }
  CODE
  {
    LOCAL PROCEDURE SETRANGE@1(Value@1000 : Code[20]);
    BEGIN
    END;

    PROCEDURE Do@2();
    VAR
      WebSetupID@1001 : Code[20];
      SetupL@1002 : Record 50100;
      HelperL@1003 : Codeunit 50100;
    BEGIN
      SETRANGE(WebSetupID);
      HelperL.SetRange(WebSetupID);
      SetupL.SETRANGE(
        WebSetupId, WebSetupID, WebSetupID);
    END;

    BEGIN
    END.
  }
}
`
	cfg := namingFieldArgsConfig(config.RuleLocalVarSuffix)
	res := processNamingFieldArgs(t, src, cfg)
	if want := strings.ReplaceAll(src, "WebSetupID", "WebSetupIDL"); string(res.Output) != want {
		t.Fatalf("only the Record method's first argument is a field:\n%s", res.Output)
	}
}

func TestNamingRulesSkipRecordFieldArgumentsInTriggers(t *testing.T) {
	src := `OBJECT Table 50102 Naming Trigger Field Args
{
  PROPERTIES
  {
  }
  FIELDS
  {
    { 1; ; WebSetupID; Code20; OnValidate=VAR
                                             WebSetupId@1000 : Code[20];
                                           BEGIN
                                             Rec.SETRANGE(websetupid, websetupid);
                                           END; }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`
	cfg := namingFieldArgsConfig(config.RuleLocalVarSuffix, config.RuleIdentifierCasing)
	res := processNamingFieldArgs(t, src, cfg)
	got := string(res.Output)
	if !strings.Contains(got, "Rec.SETRANGE(websetupid, WebSetupIdL);") {
		t.Fatalf("trigger field argument was not preserved while its value was renamed:\n%s", got)
	}
	again := processNamingFieldArgs(t, got, cfg)
	if string(again.Output) != got || len(again.Diagnostics) != 0 {
		t.Fatalf("second Process run was not idempotent: diagnostics=%+v\n%s", again.Diagnostics, again.Output)
	}
}
