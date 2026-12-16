package rules

import (
	"testing"

	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/objectfile"
)

func TestRecordBodyCacheSeparatesDeclarationScopes(t *testing.T) {
	const body = `    BEGIN
      WITH RowL DO "Date Filter" := TODAY();
    END;
`
	src := withTestObject(`    PROCEDURE A@1();
    VAR
      RowL@1000 : Record 50990;
` + body + `    PROCEDURE B@2();
    VAR
      RowL@1000 : Record 32;
` + body)
	res := processCAL062Only(t, src, testWorkspace(t))
	if len(res.Diagnostics) != 1 || res.Diagnostics[0].Line != mustLineOf(t, src, "WITH RowL") {
		t.Fatalf("only the first RowL has a FlowFilter, got %+v", res.Diagnostics)
	}
}

func TestRecordChecksShareTriggerAnalysis(t *testing.T) {
	for _, call := range []string{"WITH RowL DO GET('BAD');", "RowL.GET('BAD');"} {
		src := `OBJECT Codeunit 50777 Trigger Cache
{
  PROPERTIES
  {
    OnRun=VAR
            RowL@1000 : Record 32;
          BEGIN
            ` + call + `
          END;
  }
}
`
		obj, err := objectfile.Parse([]byte(src))
		if err != nil {
			t.Fatal(err)
		}
		cache := analyzeRecordBodies(obj, testWorkspace(t), diffscope.FullFileScope())
		if len(cache) != 1 || (cache[0].withContexts == nil) != (call == "RowL.GET('BAD');") {
			t.Fatalf("expected a single trigger with the correct WITH binding for %s", call)
		}
		first := &cache[0].tokens[0]
		cache.check(checkRecordAccessUnit)
		cache.check(cal059CheckBody)
		cache.check(cal060CheckBody)
		cache.check(checkTransferFieldsInBody)
		cache.check(checkFlowFilterAssignBody)
		got := cache.check(checkRecordGetArgsInBody)
		if len(got) != 1 || got[0].Line != mustLineOf(t, src, "GET('BAD')") {
			t.Fatalf("CAL063 did not resolve RowL in trigger: %+v", got)
		}
		if first != &cache[0].tokens[0] {
			t.Fatal("trigger tokens were replaced")
		}
	}
}
