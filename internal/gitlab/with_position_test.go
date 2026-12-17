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

func TestSyncMRTruncationPointsToAssignmentAfterWithExpansion(t *testing.T) {
	const src = `OBJECT Table 50999 Review Positions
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
    { 1   ;   ;ShortText          ;Text10         }
    { 2   ;   ;LongText           ;Text80         }
  }
  CODE
  {
    PROCEDURE CopyText@1();
    BEGIN
      WITH Rec DO BEGIN
        ShortText := LongText;
      END;
    END;

    BEGIN
    END.
  }
}
`
	const file = "objects/t50999.txt"
	const assignment = "ShortText := LongText;"
	base := strings.Replace(src, assignment, "ShortText := 'OK';", 1)
	line := strings.Count(src[:strings.Index(src, assignment)], "\n") + 1
	for _, expand := range []bool{false, true} {
		t.Run(fmt.Sprintf("CAL005=%t", expand), func(t *testing.T) {
			cfg := config.AllDisabled()
			cfg.SetRuleEnabled(config.RuleNoWith, expand)
			cfg.SetRuleEnabled(config.RuleStringTruncation, true)
			res, err := rules.ProcessDiff([]byte(base), []byte(src), cfg, nil)
			if err != nil {
				t.Fatal(err)
			}
			wantOutputLine := 0 // omitted when source and output positions coincide
			if expand {
				wantOutputLine = line - 1
				if !strings.Contains(string(res.Output), "Rec.ShortText := Rec.LongText;") {
					t.Fatalf("expected CAL005 expansion:\n%s", res.Output)
				}
			}

			mock, srv := newMockGitLabServer(t)
			// Only the assignment is in the diff. A comment on WITH would
			// be demoted to the summary instead of appearing inline.
			mock.diffs = []MRDiff{{
				OldPath: file, NewPath: file,
				Diff: fmt.Sprintf("@@ -%d,1 +%d,1 @@\n-        ShortText := 'OK';\n+        %s", line, line, assignment),
			}}
			b := report.NewBuilder(cfg, "main", "HEAD")
			b.SetSnapshot(mock.mr.DiffRefs.BaseSHA, mock.mr.DiffRefs.HeadSHA)
			b.AddFile(file, []byte(src), res, nil)
			rep := b.Build()
			for _, f := range rep.Findings {
				if f.Rule == config.RuleStringTruncation && (f.Line != line || f.OutputLine != wantOutputLine || f.CodeSnippet != assignment) {
					t.Errorf("CAL059 at source %d, output %d, snippet %q; want %d, %d, %q", f.Line, f.OutputLine, f.CodeSnippet, line, wantOutputLine, assignment)
				}
			}
			_, err = SyncMR(context.Background(), relocClient(t, srv), rep, SyncOptions{
				ProjectID: "99", MRIID: mock.mr.IID, Review: cfg.Review,
			})
			if err != nil {
				t.Fatal(err)
			}
			if len(mock.createdDiscussions) != 1 {
				t.Fatalf("want one inline comment, got %d; findings: %+v", len(mock.createdDiscussions), rep.Findings)
			}
			comment := mock.createdDiscussions[0]
			if comment.Position.NewLine != line || !strings.Contains(comment.Body, "CAL059") {
				t.Fatalf("want CAL059 on line %d, got %+v", line, comment)
			}
		})
	}
}

func TestSyncMRCAL005InlineAndOutsideDiff(t *testing.T) {
	const src = `OBJECT Table 50999 Review Positions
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
    { 1   ;   ;ShortText          ;Text10         }
    { 2   ;   ;LongText           ;Text80         }
  }
  CODE
  {
    PROCEDURE CopyText@1();
    BEGIN
      WITH Rec DO BEGIN
        ShortText := '1';
        ShortText := '2';
        ShortText := '3';
        ShortText := '4';
        ShortText := '5';
        ShortText := '6';
        ShortText := '7';
        ShortText := '8';
        ShortText := 'OK';
      END;
    END;

    BEGIN
    END.
  }
}
`
	const file = "objects/t50999.txt"
	base := strings.Replace(src, "ShortText := 'OK';", "ShortText := 'OLD';", 1)
	withLine := strings.Count(src[:strings.Index(src, "WITH Rec DO BEGIN")], "\n") + 1
	editLine := strings.Count(src[:strings.Index(src, "ShortText := 'OK';")], "\n") + 1

	cfg := config.AllDisabled()
	cfg.SetRuleEnabled(config.RuleNoWith, true)
	if got := cfg.RulePlacement(config.RuleNoWith); got != config.PlacementInline {
		t.Fatalf("CAL005 default placement = %q, want %q", got, config.PlacementInline)
	}
	res, err := rules.ProcessDiff([]byte(base), []byte(src), cfg, nil)
	if err != nil {
		t.Fatal(err)
	}

	t.Run("WITH in diff hunk attaches inline", func(t *testing.T) {
		mock, srv := newMockGitLabServer(t)
		mock.diffs = []MRDiff{{
			OldPath: file, NewPath: file,
			Diff: fmt.Sprintf("@@ -%d,2 +%d,2 @@\n     BEGIN\n+      WITH Rec DO BEGIN", withLine-1, withLine-1),
		}}
		b := report.NewBuilder(cfg, "main", "HEAD")
		b.SetSnapshot(mock.mr.DiffRefs.BaseSHA, mock.mr.DiffRefs.HeadSHA)
		b.AddFile(file, []byte(src), res, nil)
		rep := b.Build()

		syncRes, err := SyncMR(context.Background(), relocClient(t, srv), rep, SyncOptions{
			ProjectID: "99", MRIID: mock.mr.IID, Review: cfg.Review,
		})
		if err != nil {
			t.Fatal(err)
		}
		if syncRes.InlineCreated != 1 || len(mock.createdDiscussions) != 1 {
			t.Fatalf("want 1 inline CAL005 discussion, got created=%d discussions=%+v", syncRes.InlineCreated, mock.createdDiscussions)
		}
		got := mock.createdDiscussions[0]
		if got.Position.NewLine != withLine || !strings.Contains(got.Body, "CAL005") {
			t.Fatalf("want CAL005 on line %d, got %+v", withLine, got)
		}
	})

	t.Run("WITH outside diff hunk demotes to summary", func(t *testing.T) {
		mock, srv := newMockGitLabServer(t)
		mock.diffs = []MRDiff{{
			OldPath: file, NewPath: file,
			Diff: fmt.Sprintf("@@ -%d,1 +%d,1 @@\n-        ShortText := 'OLD';\n+        ShortText := 'OK';", editLine, editLine),
		}}
		b := report.NewBuilder(cfg, "main", "HEAD")
		b.SetSnapshot(mock.mr.DiffRefs.BaseSHA, mock.mr.DiffRefs.HeadSHA)
		b.AddFile(file, []byte(src), res, nil)
		rep := b.Build()

		syncRes, err := SyncMR(context.Background(), relocClient(t, srv), rep, SyncOptions{
			ProjectID: "99", MRIID: mock.mr.IID, Review: cfg.Review,
		})
		if err != nil {
			t.Fatal(err)
		}
		if syncRes.InlineCreated != 0 || syncRes.DemotedOutside != 1 {
			t.Fatalf("want CAL005 demoted outside diff, got inline=%d demotedOutside=%d", syncRes.InlineCreated, syncRes.DemotedOutside)
		}
		if !strings.Contains(syncRes.SummaryBody, "`CAL005`") {
			t.Fatalf("expected CAL005 in summary body:\n%s", syncRes.SummaryBody)
		}
	})
}
