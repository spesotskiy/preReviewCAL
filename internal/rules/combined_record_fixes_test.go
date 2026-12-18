package rules

import (
	"strings"
	"testing"

	"prereviewcal/internal/config"
)

// The rule pipeline must see names after CAL010, text after CAL006, and
// explicit calls after CAL020. Check against the project configuration.
func TestCombinedRecordFixes(t *testing.T) {
	cfg, err := config.Load(repoRoot(t) + "/.prereviewcal.json")
	if err != nil {
		t.Fatal(err)
	}
	src := cal052CodeunitSrc(`    PROCEDURE RunChecks@1();
    VAR
      Buffer@1 : TEMPORARY Record 18;
    BEGIN
      Buffer.INSERT;
      IF Buffer.COUNT() > 0 THEN
        IF CONFIRM(STRSUBSTNO('Delete %1?', Buffer."No."), FALSE) THEN
          Buffer.DELETE(TRUE);
    END;

`)
	res, err := Process([]byte(src), cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := string(res.Output)
	for _, want := range []string{
		"TempBufferL@1 : TEMPORARY Record 18;",
		"TempBufferL.INSERT(FALSE);",
		"IF NOT TempBufferL.ISEMPTY() THEN",
		`CONFIRM(TextConst1Qst, FALSE, TempBufferL."No.")`,
		"TempBufferL.DELETE(TRUE);",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	fixed := map[string]int{}
	for _, d := range res.Diagnostics {
		if d.Fixed {
			fixed[d.Rule]++
		}
	}
	for _, id := range []string{"CAL013", "CAL022", "CAL023", "CAL052"} {
		if fixed[id] != 1 {
			t.Errorf("expected a single %s fix: %+v", id, res.Diagnostics)
		}
	}
	again, err := Process(res.Output, cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	if again.Changed || len(again.Diagnostics) != 1 || again.Diagnostics[0].Rule != "CAL071" || again.Diagnostics[0].Fixed || again.Diagnostics[0].Line != mustLineOf(t, got, "DELETE(TRUE)") {
		t.Fatalf("second run: %+v\n%s", again.Diagnostics, again.Output)
	}
}
