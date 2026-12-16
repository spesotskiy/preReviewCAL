package rules

import (
	"strings"
	"testing"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/config"
	"prereviewcal/internal/objectfile"
)

func TestLexicalWithContextsAreScopedAndNested(t *testing.T) {
	obj, err := objectfile.Parse([]byte(cal059SchemaTable))
	if err != nil {
		t.Fatal(err)
	}
	osym := buildObjectSymbols(obj, nil)
	scope := buildLocalScope(nil, nil, nil, osym)
	scope.vars = map[string]*cal.VarDecl{
		"knownl":   {Name: "KnownL", BaseType: "Record", SubtypeID: 50960},
		"unknownl": {Name: "UnknownL", BaseType: "Record", SubtypeID: 99999},
	}
	tokens := cal.Lex(`Before; WITH KnownL DO BEGIN Inside; WITH Rec DO Nested; AfterNested; END; After; WITH UnknownL DO NoGuess; Final;`)
	contexts := lexicalWithContexts(tokens, obj, nil, scope, osym)

	contextAt := func(needle string) withRecordContext {
		t.Helper()
		for i, tok := range tokens {
			if tok.IsWord(needle) {
				return withContextAt(contexts, i)
			}
		}
		t.Fatalf("token %q not found", needle)
		return withRecordContext{}
	}
	if got := contextAt("Inside"); !got.active || got.name != "KnownL" || got.tableID(osym) != 50960 {
		t.Errorf("outer WITH context = %+v", got)
	}
	if got := contextAt("Nested"); !got.active || got.name != "Rec" || got.tableID(osym) != 50960 {
		t.Errorf("nested WITH context = %+v", got)
	}
	if got := contextAt("AfterNested"); !got.active || got.name != "KnownL" || got.tableID(osym) != 50960 {
		t.Errorf("outer WITH context was not restored: %+v", got)
	}
	if got := contextAt("After"); got.active {
		t.Errorf("WITH context leaked after END: %+v", got)
	}
	if got := contextAt("NoGuess"); !got.active || got.tableID(osym) != 0 {
		t.Errorf("unknown schema must shadow rather than guess Rec: %+v", got)
	}
	if got := contextAt("Final"); got.active {
		t.Errorf("unknown WITH context leaked: %+v", got)
	}
}

// Each check must see the same source statement whether CAL005 expands the
// block or Pass 10 resolves its implicit receiver. CAL041 removes a duplicate
// before CAL005 and CAL001 removes an unused local afterwards.
func TestRecordChecksKeepSourceLinesAcrossWithAndDeclarationEdits(t *testing.T) {
	const src = `OBJECT Table 50999 With Diagnostics
{
  OBJECT-PROPERTIES
  {
    Date=01.01.26;
  }
  PROPERTIES
  {
  }
  FIELDS
  {
    { 1   ;   ;ShortText          ;Code10         }
    { 2   ;   ;LongText           ;Text80         }
    { 3   ;   ;Date Filter        ;Date           ;FieldClass=FlowFilter }
  }
  KEYS
  {
    {    ;ShortText                              ;Clustered=Yes }
  }
  CODE
  {
    PROCEDURE Check@1();
    VAR
      UnusedL@1000 : Integer;
      SourceL@1001 : Record 50630;
      SourceL@1002 : Record 50630;
    BEGIN
      WITH Rec DO BEGIN
        IF COUNT() = 0 THEN
          ShortText := LongText;
        CALCFIELDS(ShortText);
        TRANSFERFIELDS(SourceL);
        "Date Filter" := TODAY();
        GET(1, 2);
      END;
    END;

    BEGIN
    END.
  }
}
`
	checks := []struct{ rule, marker string }{
		{config.RuleRecordAccess, "COUNT()"},
		{config.RuleStringTruncation, "ShortText := LongText;"},
		{config.RuleCalcFieldsTarget, "CALCFIELDS("},
		{config.RuleTransferFields, "TRANSFERFIELDS("},
		{config.RuleFlowFilterAssign, `"Date Filter" :=`},
		{config.RuleRecordGetArgs, "GET(1, 2)"},
	}
	base := strings.Replace(src, "      SourceL@1002 : Record 50630;\n", "", 1)
	base = strings.Replace(base, "ShortText := LongText;", "ShortText := 'OK';", 1)
	for _, expand := range []bool{false, true} {
		cfg := config.AllDisabled()
		cfg.SetRuleEnabled(config.RuleDuplicateName, true)
		cfg.SetRuleEnabled(config.RuleNoWith, expand)
		cfg.SetRuleEnabled(config.RuleUnusedLocalVar, true)
		for _, check := range checks {
			cfg.SetRuleEnabled(check.rule, true)
		}
		res := cal061RunDiff(t, base, src, cfg, cal061WS(t, cfg, cal061MismatchSrc))
		out := string(res.Output)
		if strings.Contains(out, "WITH Rec") == expand || strings.Contains(out, "UnusedL") || strings.Contains(out, "SourceL@1002") {
			t.Fatalf("unexpected transformations with CAL005=%t:\n%s", expand, out)
		}
		var warnings []Diagnostic
		for _, d := range res.Diagnostics {
			if !d.Fixed {
				warnings = append(warnings, d)
			}
		}
		if len(warnings) != len(checks) {
			t.Fatalf("CAL005=%t: want one diagnostic per check, got %+v", expand, warnings)
		}
		for i, check := range checks {
			d := warnings[i]
			line := mustLineOf(t, src, check.marker)
			shift := 2 // duplicate and unused declarations
			if expand {
				shift++ // WITH header
			}
			if d.Rule != check.rule || d.SourceLine() != line || d.Line != line-shift {
				t.Errorf("CAL005=%t: want %s at source/output %d/%d, got %s at %d/%d",
					expand, check.rule, line, line-shift, d.Rule, d.SourceLine(), d.Line)
			}
		}
	}
}

func TestWithNestedRecordDiagnostics(t *testing.T) {
	cfg := config.AllDisabled()
	cfg.SetRuleEnabled(config.RuleStringTruncation, true)
	cfg.SetRuleEnabled(config.RuleFlowFilterAssign, true)
	cfg.SetRuleEnabled(config.RuleRecordGetArgs, true)
	src := cal061Fixture("", "EntryL@1000 : Record 32;\nFilterL@1001 : Record 50990;\nLongL@1002 : Text[80];", []string{
		"WITH EntryL DO BEGIN",
		`  WITH FilterL DO`,
		`    IF TRUE THEN`,
		`      "Global Dim 1 Filter" := LongL`,
		`    ELSE`,
		`      VALIDATE("Date Filter", TODAY());`,
		`  FilterL.GET("Document No.");`,
		`  GET("Entry No.");`,
		`  VALIDATE("Document No.", LongL);`,
		`END;`,
	})
	res := cal061Run(t, src, cfg, testWorkspace(t))
	if res.Changed || len(res.Diagnostics) != 5 {
		t.Fatalf("want five read-only diagnostics, got %+v", res.Diagnostics)
	}
	line := mustLineOf(t, src, `"Global Dim 1 Filter" :=`)
	expectCAL059At(t, res, line, cal059LenMsg(80, 20, "Global Dim 1 Filter"))
	expectCAL062At(t, res, line, "Global Dim 1 Filter", "CAL062 FlowFilter Base")
	expectCAL062At(t, res, mustLineOf(t, src, `VALIDATE("Date Filter"`), "Date Filter", "CAL062 FlowFilter Base")
	// The GET receiver is explicit, but the argument belongs to the outer WITH.
	expectCAL063Msg(t, res, mustLineOf(t, src, "FilterL.GET"), typeMsg(1, "Entry No.", "CAL062 FlowFilter Base", "Code", "Integer"))
	expectCAL059At(t, res, mustLineOf(t, src, `VALIDATE("Document No."`), cal059LenMsg(80, 20, "Document No."))
}
