package lsp

import (
	"strings"
	"testing"

	"prereviewcal/internal/config"
)

func TestSaveScopeKeepsCAL002Manual(t *testing.T) {
	const uri = "untitled:Globals"
	const globals = "    VAR\n      OldG@100 : Integer;\n\n"
	const doc = "OBJECT Codeunit 50100 Globals\n{\n  CODE\n  {\n" + globals +
		"    PROCEDURE Work@1();\n    BEGIN\n      MESSAGE('Old');\n    END;\n  }\n}\n"
	changed := strings.Replace(doc, "'Old'", "'New'", 1)
	for _, scope := range []string{config.LSPFixScopeDiff, config.LSPFixScopeFile} {
		t.Run(scope, func(t *testing.T) {
			cfg := config.AllDisabled()
			cfg.SetRuleEnabled(config.RuleUnusedGlobalVar, true)
			cfg.LSP.FixScope = scope
			s := diffScopeTestServer(t, uri, doc, lspConfigLoaderFor(cfg))
			changeDiffScopeDoc(t, s, uri, changed, 2)
			actions := diffScopeCodeActions(t, s, uri, diffScopeFullRange(), nil)
			quick, ok := findQuickFixByCode(actions, config.RuleUnusedGlobalVar)
			if !ok || quick.Edit == nil {
				t.Fatalf("missing CAL002 Quick Fix: %+v", actions)
			}
			if got := applyLSPEdits(t, changed, quick.Edit.Changes[uri], PositionEncodingUTF16); got != strings.Replace(changed, globals, "", 1) {
				t.Fatalf("unexpected CAL002 edit:\n%s", got)
			}
			if _, ok := findActionByKind(actions, CodeActionKindSourceFixAllPreReviewCAL); ok {
				t.Fatalf("Fix All must never delete globals: %+v", actions)
			}
		})
	}
}

func TestSaveScopeTriggerCleanupAndSort(t *testing.T) {
	const uri = "untitled:Trigger"
	const scalar = "            N@1 : Integer;\n"
	const record = "            R@2 : Record 18;\n"
	const dead = "            // R.RESET();\n"
	const doc = `OBJECT Codeunit 50100 Trigger
{
  PROPERTIES
  {
    OnRun=VAR
` + scalar + record + `          BEGIN
` + dead + `            N:=1;
          END;

  }
  CODE
  {
    PROCEDURE Legacy@1();
    VAR
      X@1 : Integer;
      Y@2 : Record 18;
    BEGIN
      // Y.RESET();
      X:=2;
    END;
  }
}
`
	cfg := config.AllDisabled()
	for _, id := range []string{config.RuleLocalVarOrder, config.RuleCommentedCode, config.RuleSpacing} {
		cfg.SetRuleEnabled(id, true)
	}
	yes := true
	rc := cfg.Rules[config.RuleLocalVarOrder]
	rc.AutoFix = &yes
	cfg.Rules[config.RuleLocalVarOrder] = rc
	s := diffScopeTestServer(t, uri, doc, lspConfigLoaderFor(cfg))
	changed := strings.Replace(doc, "N:=1", "N:=3", 1)
	changeDiffScopeDoc(t, s, uri, changed, 2)
	actions := diffScopeCodeActions(t, s, uri, diffScopeFullRange(), []string{CodeActionKindSourceFixAllPreReviewCAL})
	if len(actions) != 1 || actions[0].Edit == nil {
		t.Fatalf("expected one Fix All action: %+v", actions)
	}
	got := applyLSPEdits(t, changed, actions[0].Edit.Changes[uri], PositionEncodingUTF16)
	want := strings.NewReplacer(scalar+record, record+scalar, dead, "").Replace(changed)
	if got != want {
		t.Fatalf("trigger Fix All:\n%s\nwant:\n%s", got, want)
	}
	changeDiffScopeDoc(t, s, uri, got, 3)
	formatted := formattingApply(t, got, formattingEdits(t, s, uri, nil), PositionEncodingUTF16)
	if formatted != strings.Replace(want, "N:=3", "N := 3", 1) {
		t.Fatalf("unexpected formatting after Fix All:\n%s", formatted)
	}
}
