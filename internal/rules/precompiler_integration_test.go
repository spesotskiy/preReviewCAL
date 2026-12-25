package rules

import (
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/objectfile"
)

func TestPrecompilerIntegrationAllSevenRules(t *testing.T) {
	ws := objectfile.NewWorkspaceIndex("", config.Default().FileNaming)

	custTable := "OBJECT Table 50100 Precomp Customer\r\n" +
		"{\r\n" +
		"  OBJECT-PROPERTIES\r\n" +
		"  {\r\n" +
		"    Date=01.01.26;\r\n" +
		"    Time=12:00:00;\r\n" +
		"  }\r\n" +
		"  PROPERTIES\r\n" +
		"  {\r\n" +
		"  }\r\n" +
		"  FIELDS\r\n" +
		"  {\r\n" +
		"    { 1   ;   ;No.                 ;Code20        }\r\n" +
		"    { 2   ;   ;Status              ;Option        ;OptionString=Open,Released }\r\n" +
		"    { 3   ;   ;RelCode             ;Code20        ;TableRelation=\"Precomp Customer\".\"Missing Field\" }\r\n" +
		"  }\r\n" +
		"  KEYS\r\n" +
		"  {\r\n" +
		"    {    ;No.                                     ;Clustered=Yes }\r\n" +
		"    {    ;GhostKeyField                           }\r\n" +
		"  }\r\n" +
		"  CODE\r\n" +
		"  {\r\n" +
		"    BEGIN\r\n" +
		"    END.\r\n" +
		"  }\r\n" +
		"}\r\n"

	helperCU := "OBJECT Codeunit 50101 Precomp Helper\r\n" +
		"{\r\n" +
		"  OBJECT-PROPERTIES\r\n" +
		"  {\r\n" +
		"    Date=01.01.26;\r\n" +
		"    Time=12:00:00;\r\n" +
		"  }\r\n" +
		"  PROPERTIES\r\n" +
		"  {\r\n" +
		"  }\r\n" +
		"  CODE\r\n" +
		"  {\r\n" +
		"    PROCEDURE PublicWork@1(AmountP@1000 : Decimal);\r\n" +
		"    BEGIN\r\n" +
		"    END;\r\n" +
		"\r\n" +
		"    LOCAL PROCEDURE SecretWork@2();\r\n" +
		"    BEGIN\r\n" +
		"    END;\r\n" +
		"\r\n" +
		"    [Integration]\r\n" +
		"    LOCAL PROCEDURE OnAfterSync@3(VAR HandledP@1000 : Boolean);\r\n" +
		"    BEGIN\r\n" +
		"    END;\r\n" +
		"\r\n" +
		"    BEGIN\r\n" +
		"    END.\r\n" +
		"  }\r\n" +
		"}\r\n"

	custObj, err := objectfile.Parse([]byte(custTable))
	if err != nil {
		t.Fatalf("parse table: %v", err)
	}
	helperObj, err := objectfile.Parse([]byte(helperCU))
	if err != nil {
		t.Fatalf("parse helper: %v", err)
	}
	ws.RegisterObject(custObj)
	ws.RegisterObject(helperObj)

	// 1. Table checks CAL084 (KEYS + TableRelation) in both ModeFix and ModeAnalyze.
	cfg := config.AllDisabled()
	for _, code := range []string{
		config.RuleEventContract,
		config.RuleUnresolvedIdent,
		config.RuleCallSignature,
		config.RuleTypeMismatch,
		config.RuleDeclIntegrity,
		config.RuleMetadataRefs,
		config.RuleSyntaxErrors,
	} {
		cfg.SetRuleEnabled(code, true)
	}

	for _, mode := range []ProcessMode{ModeFix, ModeAnalyze} {
		res, err := ProcessWithOptions([]byte(custTable), cfg, ws, ProcessOptions{Mode: mode})
		if err != nil {
			t.Fatalf("mode %d table process: %v", mode, err)
		}
		if res.Changed {
			t.Fatalf("mode %d: pre-compiler rules must not mutate bytes", mode)
		}
		cal084 := 0
		for _, d := range res.Diagnostics {
			if d.Rule == config.RuleMetadataRefs {
				cal084++
			}
		}
		if cal084 != 2 {
			t.Fatalf("mode %d: expected 2 CAL084 diagnostics, got %d (%+v)", mode, cal084, res.Diagnostics)
		}
	}

	// 2. Codeunit exercises CAL072, CAL080, CAL081, CAL082, CAL083 together.
	badCU := "OBJECT Codeunit 50102 Precomp Caller\r\n" +
		"{\r\n" +
		"  OBJECT-PROPERTIES\r\n" +
		"  {\r\n" +
		"    Date=01.01.26;\r\n" +
		"    Time=12:00:00;\r\n" +
		"  }\r\n" +
		"  PROPERTIES\r\n" +
		"  {\r\n" +
		"  }\r\n" +
		"  CODE\r\n" +
		"  {\r\n" +
		"    PROCEDURE RunChecks@1();\r\n" +
		"    VAR\r\n" +
		"      CustL@1000 : Record 50100;\r\n" +
		"      HelperL@1000 : Codeunit 50101;\r\n" +
		"      CountL@1002 : Integer;\r\n" +
		"    BEGIN\r\n" +
		"      GhostVarL := 1;\r\n" +
		"      HelperL.SecretWork();\r\n" +
		"      HelperL.PublicWork(1, 2);\r\n" +
		"      CountL := 'bad';\r\n" +
		"      IF CustL.Status = CustL.Status::Open THEN\r\n" +
		"        CountL := 1;\r\n" +
		"    END;\r\n" +
		"\r\n" +
		"    [EventSubscriber(Codeunit,50101,OnAfterSync,\"\",false,false)]\r\n" +
		"    LOCAL PROCEDURE HandleSync@2(HandledP@1000 : Boolean);\r\n" +
		"    BEGIN\r\n" +
		"    END;\r\n" +
		"\r\n" +
		"    BEGIN\r\n" +
		"    END.\r\n" +
		"  }\r\n" +
		"}\r\n"

	for _, mode := range []ProcessMode{ModeFix, ModeAnalyze} {
		res, err := ProcessWithOptions([]byte(badCU), cfg, ws, ProcessOptions{Mode: mode})
		if err != nil {
			t.Fatalf("mode %d caller process: %v", mode, err)
		}
		if res.Changed {
			t.Fatalf("mode %d: pre-compiler rules must not mutate bytes", mode)
		}
		seen := map[string]int{}
		for _, d := range res.Diagnostics {
			if d.Fixed {
				t.Errorf("mode %d: pre-compiler diagnostic %s must have Fixed=false", mode, d.Rule)
			}
			if d.Severity != SeverityError {
				t.Errorf("mode %d: pre-compiler diagnostic %s severity = %q, want error", mode, d.Rule, d.Severity)
			}
			seen[d.Rule]++
		}
		for _, wantRule := range []string{
			config.RuleEventContract,
			config.RuleUnresolvedIdent,
			config.RuleCallSignature,
			config.RuleTypeMismatch,
			config.RuleDeclIntegrity,
		} {
			if seen[wantRule] == 0 {
				t.Errorf("mode %d: expected diagnostics for %s, got %+v", mode, wantRule, seen)
			}
		}
		if seen[config.RuleSyntaxErrors] != 0 {
			t.Errorf("mode %d: valid syntax should emit 0 CAL085, got %d", mode, seen[config.RuleSyntaxErrors])
		}
	}

	// 3. Syntax error triggers CAL085 cleanly in ModeAnalyze.
	brokenSyntax := "OBJECT Codeunit 50103 Broken Syntax\r\n" +
		"{\r\n" +
		"  PROPERTIES\r\n" +
		"  {\r\n" +
		"  }\r\n" +
		"  CODE\r\n" +
		"  {\r\n" +
		"    PROCEDURE Bad@1();\r\n" +
		"    BEGIN\r\n" +
		"      IF TRUE THEN BEGIN\r\n" +
		"    END;\r\n" +
		"\r\n" +
		"    BEGIN\r\n" +
		"    END.\r\n" +
		"  }\r\n" +
		"}\r\n"
	res, err := ProcessWithOptions([]byte(brokenSyntax), cfg, ws, ProcessOptions{Mode: ModeAnalyze})
	if err != nil {
		t.Fatalf("broken syntax process: %v", err)
	}
	foundSyntax := false
	for _, d := range res.Diagnostics {
		if d.Rule == config.RuleSyntaxErrors {
			foundSyntax = true
		}
	}
	if !foundSyntax {
		t.Fatalf("expected CAL085 diagnostic on broken syntax, got %+v", res.Diagnostics)
	}
}
