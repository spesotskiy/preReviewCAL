package gitlab

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/report"
	"prereviewcal/internal/rules"
)

func TestSyncMRStringTruncationAfterUnusedLocalInLargeObject(t *testing.T) {
	const file = "t50960 - Points.txt"
	const header = `OBJECT Table 50960 Points
{
  OBJECT-PROPERTIES
  {
  }
  PROPERTIES
  {
  }
  FIELDS
  {
    { 1   ;   ;Ext PVZ Calendar Code ;Code20 }
  }
  CODE
  {
`
	const added = `    PROCEDURE Import@1(ValueP@4 : Text[100]);
    VAR
      UnusedL@1 : Integer;
      TKIssuePointL@2 : Record 50960;
      TmpTxtL@3 : Text[100];
    BEGIN
      TmpTxtL := COPYSTR(ValueP, 1, MAXSTRLEN(TKIssuePointL."Ext PVZ Calendar Code"));
      IF TmpTxtL <> '' THEN
        TKIssuePointL."Ext PVZ Calendar Code" := TmpTxtL;
    END;
`
	// CAL001 rewrites the entire CODE section to remove one declaration.
	// An unrelated procedure makes the section large even though the diff is small.
	tail := "    PROCEDURE Other@2();\n    BEGIN\n" + strings.Repeat("      DoSomething(1);\n", 550) +
		"    END;\n    BEGIN\n    END.\n  }\n}\n"
	head := []byte(header + added + tail)
	cfg := config.AllDisabled()
	cfg.SetRuleEnabled(config.RuleUnusedLocalVar, true)
	cfg.SetRuleEnabled(config.RuleStringTruncation, true)
	res, err := rules.ProcessDiff([]byte(header+tail), head, cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	builder := report.NewBuilder(cfg, "base", "head")
	builder.AddFile(file, head, res, nil)
	rep := builder.Build()
	const assignment = `TKIssuePointL."Ext PVZ Calendar Code" := TmpTxtL;`
	before, _, found := strings.Cut(header+added, assignment)
	if !found {
		t.Fatal("missing assignment in test input")
	}
	want := strings.Count(before, "\n") + 1
	for _, f := range rep.Findings {
		if f.Rule == config.RuleStringTruncation && (f.Line != want || f.OutputLine != want-1 || f.CodeSnippet != assignment) {
			t.Errorf("CAL059 at source %d, output %d, snippet %q; want assignment at source %d, output %d",
				f.Line, f.OutputLine, f.CodeSnippet, want, want-1)
		}
	}

	mock, srv := newMockGitLabServer(t)
	defer srv.Close()
	start := strings.Count(header, "\n")
	diff := fmt.Sprintf("@@ -%d,0 +%d,%d @@\n+%s\n", start, start+1, strings.Count(added, "\n"),
		strings.ReplaceAll(strings.TrimSuffix(added, "\n"), "\n", "\n+"))
	mock.diffs = []MRDiff{{OldPath: file, NewPath: file, Diff: diff}}
	_, err = SyncMR(context.Background(), relocClient(t, srv), rep, SyncOptions{
		ProjectID: "99", MRIID: 42, Review: cfg.Review,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(mock.createdDiscussions) != 1 || !strings.Contains(mock.createdDiscussions[0].Body, "CAL059") {
		t.Fatalf("want one inline CAL059, got %+v", mock.createdDiscussions)
	}
	if got := mock.createdDiscussions[0].Position.NewLine; got != want {
		t.Fatalf("GitLab new_line = %d, want assignment on line %d", got, want)
	}
}
