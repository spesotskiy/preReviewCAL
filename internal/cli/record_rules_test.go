package cli

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

func TestCLIRecordRulesTogether(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "c50077 - Check Calls.txt")
	cfg := filepath.Join(dir, "config.json")
	writeFile(t, cfg, `{"language":"enu","rules":{"CAL052":{"autoFix":true}}}`)
	writeFile(t, filepath.Join(dir, "c80 - Sales-Post.txt"), "OBJECT Codeunit 80 Sales-Post\n{\n  CODE\n  {\n    BEGIN\n    END.\n  }\n}\n")
	const src = `OBJECT Codeunit 50077 Check Calls
{
  PROPERTIES
  {
  }
  CODE
  {
    VAR
      MissingErr@1 : TextConst 'ENU=Missing %1;RUS=Missing %1';

    PROCEDURE CheckRows@1(NoP@1 : Code[20]);
    VAR
      RowL@2 : TEMPORARY Record 36;
    BEGIN
      RowL.INSERT();
      IF RowL.COUNT() = 0 THEN
        ERROR(STRSUBSTNO(MissingErr,NoP));
      CODEUNIT.RUN(80,RowL);
      RowL.MODIFY(TRUE);
      RowL.SETFILTER("No.",'*%1*',NoP);
    END;

    BEGIN
    END.
  }
}
`
	writeFile(t, target, src)
	const rules = "CAL013,CAL022,CAL023,CAL024,CAL052,CAL068,CAL071"
	run := func(cmd string) (int, string) {
		var stdout, stderr bytes.Buffer
		code := Run([]string{cmd, "--config", cfg, "--only", rules, "--symbols-dir", dir, target}, &stdout, &stderr)
		return code, stdout.String() + stderr.String()
	}
	code, log := run("check")
	if code != 1 || readFile(t, target) != src {
		t.Fatalf("check code %d: %s", code, log)
	}
	for _, id := range strings.Split(rules, ",") {
		if !strings.Contains(log, id) {
			t.Errorf("missing %s in check: %s", id, log)
		}
	}
	// All five automatic changes can be downgraded to warnings together.
	writeFile(t, cfg, `{"language":"enu","rules":{
		"CAL013":{"autoFix":false},"CAL022":{"autoFix":false},
		"CAL023":{"autoFix":false},"CAL024":{"autoFix":false},
		"CAL052":{"autoFix":false}}}`)
	code, log = run("fix")
	if code != 0 || readFile(t, target) != src {
		t.Fatalf("warning-only fix changed source or failed: %d %s", code, log)
	}
	for _, id := range strings.Split(rules, ",") {
		if !strings.Contains(log, id) {
			t.Errorf("missing %s with autoFix off: %s", id, log)
		}
	}
	writeFile(t, cfg, `{"language":"enu","rules":{"CAL052":{"autoFix":true}}}`)
	want := strings.NewReplacer(
		"RowL", "TempRowL",
		"INSERT()", "INSERT(FALSE)",
		"COUNT() = 0", "ISEMPTY()",
		"STRSUBSTNO(MissingErr,NoP)", "MissingErr,NoP",
		"RUN(80", `RUN(CODEUNIT::"Sales-Post"`,
	).Replace(src)
	for i := 0; i < 2; i++ {
		code, log = run("fix")
		if got := readFile(t, target); code != 0 || got != want {
			t.Fatalf("pass %d: code %d\n%s\n%s", i, code, log, got)
		}
	}
}

func TestCLITableRelationLength(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "t50078 - Check Relation.txt")
	writeFile(t, filepath.Join(dir, "t18 - Customer.txt"), `OBJECT Table 18 Customer
{
  FIELDS
  {
    { 1 ; ;No. ;Code20 }
  }
  KEYS
  {
    { ;No. ;Clustered=Yes }
  }
}
`)
	const src = `OBJECT Table 50078 Check Relation
{
  FIELDS
  {
    { 1 ; ;Customer No. ;Code10 ;TableRelation=Customer }
  }
}
`
	writeFile(t, target, src)
	var stdout, stderr bytes.Buffer
	code := Run([]string{"check", "--only", "CAL069", "--symbols-dir", dir, target}, &stdout, &stderr)
	log := stdout.String() + stderr.String()
	if code != 1 || !strings.Contains(log, "CAL069") || readFile(t, target) != src {
		t.Fatalf("check code %d: %s", code, log)
	}
}
