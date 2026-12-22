package lsp

import (
	"sort"
	"strings"
	"testing"

	"prereviewcal/internal/config"
)

const cal035BlockGroup = `      {// LCG AL CMN2125 30.05.2016 <<
      // LCG MV KP342 22.12.2006 <<
      SetUseSmallDateFormula(TRUE);
      // LCG MV KP342 22.12.2006 >>
      }// LCG AL CMN2125 30.05.2016 >>
`

const cal035AdjacentCommentGroup = `      //TempListGTDV.SETRANGE("Код", Код);
      //TempListGTDV.SETRANGE("Наименование", НаименованиеGTD);
`

const cal035StandaloneComment = "      //IF (TempListGTD.FIND('-')) THEN TempListGTD.DELETEALL;\n"

const cal035GroupDoc = `OBJECT Codeunit 50335 CAL035 Groups
{
  CODE
  {
    PROCEDURE Changed@1();
    VAR
      TotalL@1000 : Integer;
    BEGIN
      TotalL := 2; // OldTotal := 42;
` + cal035BlockGroup + cal035AdjacentCommentGroup + `      MESSAGE('Живой код');
      // LCG MV KP343 23.12.2006 <<
` + cal035StandaloneComment + `      IF NOT ListGtdTmpP.ISEMPTY THEN ListGtdTmpP.DELETEALL;
      // LCG MV KP343 23.12.2006 >>
      TotalL := TotalL + 1;
    END;

    PROCEDURE Unchanged@2();
    VAR
      TotalL@1000 : Integer;
    BEGIN
      TotalL := TotalL + 1;
      // TotalL := 0;
    END;
  }
}
`

// UTF-16 columns exclude the EOL and include the paired marker after "}".
var cal035ChangedRanges = []Range{
	{Start: Position{Line: 9, Character: 6}, End: Position{Line: 13, Character: 38}},
	{Start: Position{Line: 14, Character: 6}, End: Position{Line: 15, Character: 63}},
	{Start: Position{Line: 18, Character: 6}, End: Position{Line: 18, Character: 62}},
	{Start: Position{Line: 29, Character: 6}, End: Position{Line: 29, Character: 21}},
}

func cal035StartClient(t *testing.T, uri string) *testClient {
	t.Helper()
	c := startServer(t, func(s *Server) {
		s.SetConfigLoader(onlyRulesConfigLoader(config.RuleCommentedCode))
		s.SetDebounce(0)
	})
	initializeServer(t, c, []string{"utf-16"}, "", nil)
	p := editCodeActionDoc(t, c, uri, cal035GroupDoc, "TotalL := 2;", "TotalL := 1;")
	if p.Version == nil || *p.Version != 1 {
		t.Fatalf("publish after change version = %v, want 1", p.Version)
	}
	assertCAL035Ranges(t, p.Diagnostics, cal035ChangedRanges)
	return c
}

func checkCAL035AfterEdit(t *testing.T, c *testClient, uri, text string, want []Range) {
	t.Helper()
	c.notify("textDocument/didChange", map[string]any{
		"textDocument":   map[string]any{"uri": uri, "version": 2},
		"contentChanges": []map[string]any{{"text": text}},
	})
	p := recvPublish(t, c)
	if p.Version == nil || *p.Version != 2 {
		t.Fatalf("publish after edit version = %v, want 2", p.Version)
	}
	assertCAL035Ranges(t, p.Diagnostics, want)
}

func assertCAL035Ranges(t *testing.T, got []LSPDiagnostic, want []Range) {
	t.Helper()
	sort.Slice(got, func(i, j int) bool {
		if got[i].Range.Start.Line != got[j].Range.Start.Line {
			return got[i].Range.Start.Line < got[j].Range.Start.Line
		}
		return got[i].Range.Start.Character < got[j].Range.Start.Character
	})
	if len(got) != len(want) {
		t.Fatalf("CAL035 diagnostics = %+v, want %d exact ranges %+v", got, len(want), want)
	}
	for i, d := range got {
		if d.Range != want[i] {
			t.Fatalf("CAL035 diagnostic %d range = %+v, want %+v (all: %+v)", i, d.Range, want[i], got)
		}
		if d.Severity != DiagnosticSeverityInformation || d.Code != config.RuleCommentedCode || d.Source != "prereviewcal" {
			t.Fatalf("CAL035 diagnostic %d = %+v, want Info CAL035 from prereviewcal", i, d)
		}
	}
}

func TestCAL035GroupsLSPDiagnosticsQuickFixAndRepeat(t *testing.T) {
	const uri = "file:///C:/work/cal035-groups.txt"
	c := cal035StartClient(t, uri)

	cases := []struct {
		name   string
		pos    Position
		remove string
		rng    Range
	}{
		{"block with nested markers and trailing paired marker", Position{Line: 11, Character: 8}, cal035BlockGroup, cal035ChangedRanges[0]},
		{"adjacent commented lines with Cyrillic", Position{Line: 14, Character: 10}, cal035AdjacentCommentGroup, cal035ChangedRanges[1]},
		{"standalone commented line between live markers", Position{Line: 18, Character: 10}, cal035StandaloneComment, cal035ChangedRanges[2]},
	}
	for i, tc := range cases {
		actions := requestCodeAction(t, c, 2+i, uri, Range{Start: tc.pos, End: tc.pos}, []string{CodeActionKindQuickFix})
		if len(actions) != 1 || actions[0].Kind != CodeActionKindQuickFix || actions[0].Edit == nil {
			t.Fatalf("%s: expected one Quick Fix, got %+v", tc.name, actions)
		}
		action := actions[0]
		if len(action.Diagnostics) != 1 || action.Diagnostics[0].Code != config.RuleCommentedCode || action.Diagnostics[0].Range != tc.rng {
			t.Fatalf("%s: quick fix diagnostics = %+v, want CAL035 range %+v", tc.name, action.Diagnostics, tc.rng)
		}
		edits := action.Edit.Changes[uri]
		if len(edits) != 1 {
			t.Fatalf("%s: expected one group edit, got %+v", tc.name, edits)
		}
		got := applyLSPEdits(t, cal035GroupDoc, edits, PositionEncodingUTF16)
		want := strings.Replace(cal035GroupDoc, tc.remove, "", 1)
		if got != want {
			t.Fatalf("%s: quick fix full text mismatch:\n--- got ---\n%s\n--- want ---\n%s", tc.name, got, want)
		}
	}

	blockFixed := strings.Replace(cal035GroupDoc, cal035BlockGroup, "", 1)
	checkCAL035AfterEdit(t, c, uri, blockFixed, []Range{
		{Start: Position{Line: 9, Character: 6}, End: Position{Line: 10, Character: 63}},
		{Start: Position{Line: 13, Character: 6}, End: Position{Line: 13, Character: 62}},
		{Start: Position{Line: 24, Character: 6}, End: Position{Line: 24, Character: 21}},
	})
	c.shutdown(5)
	c.notify("exit", nil)
	if code := c.waitExit(); code != 0 {
		t.Fatalf("exit code = %d", code)
	}
}

func TestCAL035FixAllChangedProcedureKeepsUnchangedAndRepeatsClean(t *testing.T) {
	const uri = "file:///C:/work/cal035-fixall.txt"
	c := cal035StartClient(t, uri)

	actions := requestCodeAction(t, c, 2, uri, diffScopeFullRange(), []string{CodeActionKindSourceFixAllPreReviewCAL})
	if len(actions) != 1 || actions[0].Edit == nil || actions[0].Kind != CodeActionKindSourceFixAllPreReviewCAL {
		t.Fatalf("Fix All actions = %+v, want exactly one source.fixAll.prereviewcal action with edits", actions)
	}
	edits := actions[0].Edit.Changes[uri]
	if len(edits) != 3 {
		t.Fatalf("Fix All should remove three groups, got %+v", edits)
	}
	got := applyLSPEdits(t, cal035GroupDoc, edits, PositionEncodingUTF16)
	want := cal035GroupDoc
	for _, group := range []string{cal035BlockGroup, cal035AdjacentCommentGroup, cal035StandaloneComment} {
		want = strings.Replace(want, group, "", 1)
	}
	if got != want {
		t.Fatalf("Fix All full text mismatch:\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}

	checkCAL035AfterEdit(t, c, uri, got, []Range{
		{Start: Position{Line: 21, Character: 6}, End: Position{Line: 21, Character: 21}},
	})
	if again := requestCodeAction(t, c, 3, uri, diffScopeFullRange(), []string{CodeActionKindSourceFixAllPreReviewCAL}); len(again) != 0 {
		t.Fatalf("Fix All after cleanup = %+v, want none", again)
	}
	c.shutdown(4)
	c.notify("exit", nil)
	if code := c.waitExit(); code != 0 {
		t.Fatalf("exit code = %d", code)
	}
}
