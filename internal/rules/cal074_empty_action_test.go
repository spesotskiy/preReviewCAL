package rules

import (
	"fmt"
	"strings"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/objectfile"
)

const cal074PageHeader = `OBJECT Page 50074 CAL074 Empty Action
{
  OBJECT-PROPERTIES
  {
    Date=18.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
    SourceTable=Table18;
    PageType=Card;
    ActionList=ACTIONS
    {
`

const cal074PageFooter = `    }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`

func cal074Page(actions string) string {
	return cal074PageHeader + actions + cal074PageFooter
}

func cal074Run(t *testing.T, src string, fscope *diffscope.FileScope) []Diagnostic {
	t.Helper()
	obj, err := objectfile.Parse([]byte(src))
	if err != nil {
		t.Fatalf("objectfile.Parse: %v", err)
	}
	if fscope == nil {
		fscope = diffscope.FullFileScope()
	}
	return cal074Diags(runEmptyActionCheck(obj, fscope))
}

func cal074Diags(diags []Diagnostic) []Diagnostic {
	var out []Diagnostic
	for _, d := range diags {
		if d.Rule == "CAL074" {
			out = append(out, d)
		}
	}
	return out
}

// expectOneCAL074 asserts exactly one CAL074 warning: exact rule ID, line of
// the (unique) action name needle, exact byte span of the whole entry,
// SeverityWarning, Fixed=false, and the exact ENU/RUS messages for wantName.
func expectOneCAL074(t *testing.T, src string, diags []Diagnostic, entrySpan, wantName string) {
	t.Helper()
	if len(diags) != 1 {
		t.Fatalf("expected exactly 1 CAL074 diagnostic, got %d: %+v", len(diags), diags)
	}
	d := diags[0]
	if d.Rule != "CAL074" {
		t.Errorf("CAL074 rule = %q, want CAL074", d.Rule)
	}
	if want := mustLineOf(t, src, wantName); d.Line != want {
		t.Errorf("CAL074 line = %d, want %d (line of %q)", d.Line, want, wantName)
	}
	if d.Severity != SeverityWarning || d.Fixed {
		t.Errorf("CAL074 must be an unfixed warning, got %+v", d)
	}
	if d.Start < 0 || d.End < d.Start || d.End > len(src) {
		t.Fatalf("CAL074 span [%d,%d) out of range for %+v", d.Start, d.End, d)
	}
	if got := src[d.Start:d.End]; got != entrySpan {
		t.Errorf("CAL074 span text = %q, want %q (span [%d,%d))", got, entrySpan, d.Start, d.End)
	}
	if wantStart := strings.Index(src, entrySpan); wantStart < 0 || d.Start != wantStart {
		t.Errorf("CAL074 Start = %d, want byte offset %d", d.Start, wantStart)
	}
	if d.MessageKey != i18n.MsgCAL074EmptyAction {
		t.Errorf("CAL074 MessageKey = %q, want %q", d.MessageKey, i18n.MsgCAL074EmptyAction)
	}
	wantMsg := fmt.Sprintf("page action '%s' has neither an executable OnAction trigger nor a RunObject property (AA0194)", wantName)
	if d.Message != wantMsg {
		t.Errorf("CAL074 message = %q, want %q", d.Message, wantMsg)
	}
	wantRUS := fmt.Sprintf("действие страницы '%s' не имеет ни исполняемого триггера OnAction, ни свойства RunObject (AA0194)", wantName)
	if rus := d.LocalizedMessage("rus"); rus != wantRUS {
		t.Errorf("CAL074 RUS message = %q, want %q", rus, wantRUS)
	}
}

func expectNoCAL074(t *testing.T, diags []Diagnostic) {
	t.Helper()
	if len(diags) != 0 {
		t.Errorf("expected 0 CAL074 diagnostics, got %+v", diags)
	}
}

const cal074EmptyEntry = `{ 1;0;Action;Name=EmptyAct;CaptionML=ENU=Empty; }`

func TestCAL074EmptyActionFlagged(t *testing.T) {
	src := cal074Page("      " + cal074EmptyEntry + "\n")
	expectOneCAL074(t, src, cal074Run(t, src, nil), cal074EmptyEntry, "EmptyAct")
}

func TestCAL074NeighborWithHandlerDoesNotMask(t *testing.T) {
	handler := `{ 2;0;Action;Name=GoodAct;OnAction=BEGIN MESSAGE('hi'); END; }`

	// Empty first, handled second: the second entry's handler must not
	// hide the first entry's problem.
	src := cal074Page("      " + cal074EmptyEntry + "\n      " + handler + "\n")
	expectOneCAL074(t, src, cal074Run(t, src, nil), cal074EmptyEntry, "EmptyAct")

	// Handled first, empty second: symmetric.
	second := `{ 3;0;Action;Name=Empty2Act; }`
	src2 := cal074Page("      " + handler + "\n      " + second + "\n")
	expectOneCAL074(t, src2, cal074Run(t, src2, nil), second, "Empty2Act")
}

func TestCAL074NeighborRunObjectDoesNotMask(t *testing.T) {
	withRun := `{ 2;0;Action;Name=RunAct;RunObject=Page 50075; }`
	src := cal074Page("      " + cal074EmptyEntry + "\n      " + withRun + "\n")
	expectOneCAL074(t, src, cal074Run(t, src, nil), cal074EmptyEntry, "EmptyAct")
}

func TestCAL074TwoEmptyActionsFlaggedInOrder(t *testing.T) {
	second := `{ 2;0;Action;Name=SecondEmpty; }`
	src := cal074Page("      " + cal074EmptyEntry + "\n      " + second + "\n")
	diags := cal074Run(t, src, nil)
	if len(diags) != 2 {
		t.Fatalf("expected exactly 2 CAL074 diagnostics, got %d: %+v", len(diags), diags)
	}
	expectOneCAL074(t, src, diags[:1], cal074EmptyEntry, "EmptyAct")
	expectOneCAL074(t, src, diags[1:], second, "SecondEmpty")
	if diags[0].Start >= diags[1].Start {
		t.Errorf("CAL074 diagnostics must be in entry order, got %+v", diags)
	}
}

func TestCAL074EmptyOnActionFlagged(t *testing.T) {
	entry := `{ 1;0;Action;Name=EmptyHandler;OnAction=BEGIN END; }`
	src := cal074Page("      " + entry + "\n")
	expectOneCAL074(t, src, cal074Run(t, src, nil), entry, "EmptyHandler")
}

func TestCAL074CommentedOnActionFlagged(t *testing.T) {
	entry := "{ 1;0;Action;Name=CommentOnly;OnAction=BEGIN\n" +
		"          // TODO: implement\n" +
		"        END; }"
	src := cal074Page("      " + entry + "\n")
	expectOneCAL074(t, src, cal074Run(t, src, nil), entry, "CommentOnly")
}

func TestCAL074VarOnlyOnActionFlagged(t *testing.T) {
	entry := "{ 1;0;Action;Name=VarOnly;OnAction=VAR X@1000 : Integer;\n" +
		"        BEGIN\n" +
		"        END; }"
	src := cal074Page("      " + entry + "\n")
	expectOneCAL074(t, src, cal074Run(t, src, nil), entry, "VarOnly")
}

func TestCAL074ExecutableOnActionIgnored(t *testing.T) {
	for _, entry := range []string{
		`{ 1;0;Action;Name=MsgAct;OnAction=BEGIN MESSAGE('hi'); END; }`,
		"{ 1;0;Action;Name=VarAct;OnAction=VAR X@1000 : Integer;\n" +
			"        BEGIN\n          X := 1;\n        END; }",
		`{ 1;0;Action;Name=StrAct;OnAction=BEGIN MESSAGE('RunObject=Page 1; {x}'); END; }`,
	} {
		src := cal074Page("      " + entry + "\n")
		expectNoCAL074(t, cal074Run(t, src, nil))
	}
}

func TestCAL074OwnRunObjectIgnored(t *testing.T) {
	for _, entry := range []string{
		`{ 1;0;Action;Name=RunPage;RunObject=Page 50075; }`,
		`{ 1;0;Action;Name=RunReport;RunObject=Report 50076;RunPageLink=Field=No.; }`,
		`{ 1;0;Action;Name=RunQuoted;RunObject=Page "My Page"; }`,
	} {
		src := cal074Page("      " + entry + "\n")
		expectNoCAL074(t, cal074Run(t, src, nil))
	}
}

func TestCAL074FakeRunObjectInStringCommentBracketIgnored(t *testing.T) {
	// A RunObject mention inside a string, a line comment or a bracketed
	// ML value is not the entry's own RunObject property: still flagged.
	for _, entry := range []string{
		`{ 1;0;Action;Name=StringAct;ToolTip='RunObject=Page 50075'; }`,
		"{ 1;0;Action;Name=CommentAct;\n          // RunObject=Page 50075;\n          CaptionML=ENU=C; }",
		`{ 1;0;Action;Name=BracketAct;CaptionML=[ENU='RunObject=Page 1; {x}']; }`,
	} {
		src := cal074Page("      " + entry + "\n")
		diags := cal074Run(t, src, nil)
		if len(diags) != 1 {
			t.Fatalf("entry %q: expected exactly 1 CAL074, got %+v", entry, diags)
		}
		if got := src[diags[0].Start:diags[0].End]; got != entry {
			t.Errorf("CAL074 span = %q, want %q", got, entry)
		}
	}
}

func TestCAL074GroupsContainersSeparatorsIgnored(t *testing.T) {
	actions := "      { 10;0;ActionGroup;Name=GrpAct; }\n" +
		"      { 11;0;Separator;Name=SepAct; }\n" +
		"      { 12;0;ActionContainer;Name=ContAct;ActionList=ACTIONS { { 13;12;Action;Name=InnerAct;OnAction=BEGIN MESSAGE('x'); END; } } }\n"
	src := cal074Page(actions)
	expectNoCAL074(t, cal074Run(t, src, nil))
}

func TestCAL074SystemActionsIgnored(t *testing.T) {
	for _, entry := range []string{
		`{ 1;0;Action;Name=SysAct;SystemAction=Print; }`,
		`{ 1;0;SystemAction;Name=SysTypeAct; }`,
	} {
		src := cal074Page("      " + entry + "\n")
		expectNoCAL074(t, cal074Run(t, src, nil))
	}
}

func TestCAL074UnsupportedFormsIgnored(t *testing.T) {
	// No type column.
	src := cal074Page("      { 1;; ;Name=NoTypeAct; }\n")
	expectNoCAL074(t, cal074Run(t, src, nil))
	// Duplicate RunObject properties: ambiguous export.
	srcDup := cal074Page("      { 1;0;Action;Name=DupRun;RunObject=Page 1;RunObject=Page 2; }\n")
	expectNoCAL074(t, cal074Run(t, srcDup, nil))
	// Entries directly under CONTROLS without an ACTIONS block are not
	// the supported ACTIONS form.
	srcControls := `OBJECT Page 50074 CAL074 Controls Only
{
  OBJECT-PROPERTIES
  {
    Date=18.12.26;
  }
  PROPERTIES
  {
    SourceTable=Table18;
  }
  CONTROLS
  {
    { 1;0;Action;Name=BareAct; }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`
	expectNoCAL074(t, cal074Run(t, srcControls, nil))
}

func TestCAL074NonPageObjectIgnored(t *testing.T) {
	src := `OBJECT Codeunit 50074 CAL074 Not A Page
{
  OBJECT-PROPERTIES
  {
    Date=18.12.26;
  }
  PROPERTIES
  {
    ActionList=ACTIONS
    {
      { 1;0;Action;Name=EmptyAct; }
    }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`
	expectNoCAL074(t, cal074Run(t, src, nil))
}

func TestCAL074CompactCorpusFormFlagged(t *testing.T) {
	// "{ id;parent;Name;... }" inside ACTIONS, as in the CONTROLS corpus
	// fixture of the tree-sitter grammar.
	entry := `{ 0 ; ;DoIt ;CaptionML=[ENU='Do it'] }`
	src := cal074Page("      " + entry + "\n")
	expectOneCAL074(t, src, cal074Run(t, src, nil), entry, "DoIt")
}

func TestCAL074ControlsActionListFormFlagged(t *testing.T) {
	inner := `{ 0 ; ;DoIt ;CaptionML=[ENU='Do it'] }`
	src := `OBJECT Page 50074 CAL074 Controls ActionList
{
  OBJECT-PROPERTIES
  {
    Date=18.12.26;
  }
  PROPERTIES
  {
    SourceTable=Table18;
  }
  CONTROLS
  {
    { 3 ;1 ;Group ;GroupType=ActionContainer;ActionList=ACTIONS { ` + inner + ` } }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`
	expectOneCAL074(t, src, cal074Run(t, src, nil), inner, "DoIt")
}

func TestCAL074QuotedName(t *testing.T) {
	entry := `{ 1;0;Action;Name="My Action"; }`
	src := cal074Page("      " + entry + "\n")
	expectOneCAL074(t, src, cal074Run(t, src, nil), entry, "My Action")
}

func TestCAL074CRLF(t *testing.T) {
	entry := "{ 1;0;Action;Name=CommentOnly;OnAction=BEGIN\n" +
		"          // TODO: implement\n" +
		"        END; }"
	lf := cal074Page("      " + entry + "\n")
	src := strings.ReplaceAll(lf, "\n", "\r\n")
	wantSpan := strings.ReplaceAll(entry, "\n", "\r\n")
	expectOneCAL074(t, src, cal074Run(t, src, nil), wantSpan, "CommentOnly")
}

func TestCAL074ReadOnly(t *testing.T) {
	src := cal074Page("      " + cal074EmptyEntry + "\n")
	obj, err := objectfile.Parse([]byte(src))
	if err != nil {
		t.Fatalf("objectfile.Parse: %v", err)
	}
	diags := cal074Diags(runEmptyActionCheck(obj, diffscope.FullFileScope()))
	if len(diags) != 1 {
		t.Fatalf("expected exactly 1 CAL074 diagnostic, got %+v", diags)
	}
	if diags[0].Fixed {
		t.Errorf("CAL074 must never fix, got %+v", diags[0])
	}
	if obj.Raw != src {
		t.Errorf("CAL074 must not modify parsed source bytes")
	}
}

func TestCAL074NilSafety(t *testing.T) {
	if diags := runEmptyActionCheck(nil, nil); len(diags) != 0 {
		t.Errorf("nil object must yield no diagnostics, got %+v", diags)
	}
	src := cal074Page("      " + cal074EmptyEntry + "\n")
	obj, err := objectfile.Parse([]byte(src))
	if err != nil {
		t.Fatalf("objectfile.Parse: %v", err)
	}
	// nil fscope = full-file scope, must still flag.
	expectOneCAL074(t, src, cal074Diags(runEmptyActionCheck(obj, nil)), cal074EmptyEntry, "EmptyAct")
}

func TestCAL074DiffModes(t *testing.T) {
	handler := `{ 1;0;Action;Name=GoodAct;OnAction=BEGIN MESSAGE('hi'); END; }`
	base := cal074Page("      " + handler + "\n")
	curr := cal074Page("      " + handler + "\n      " + cal074EmptyEntry + "\n")

	// ModeFull-style: the new empty action is on a changed line.
	fscope, err := diffscope.Build([]byte(base), []byte(curr), 0)
	if err != nil {
		t.Fatalf("diffscope.Build: %v", err)
	}
	expectOneCAL074(t, curr, cal074Run(t, curr, fscope), cal074EmptyEntry, "EmptyAct")

	// Untouched (ModeSkip): identical base/current — the pre-existing
	// empty action is on no changed line and must not be flagged.
	skipScope, err := diffscope.Build([]byte(curr), []byte(curr), 0)
	if err != nil {
		t.Fatalf("diffscope.Build: %v", err)
	}
	expectNoCAL074(t, cal074Run(t, curr, skipScope))
}

func TestCAL074DiffPartialTrigger(t *testing.T) {
	bigBase := "{ 1;0;Action;Name=BigAct;OnAction=BEGIN\n" +
		"          MESSAGE('a');\n" +
		"          MESSAGE('b');\n" +
		"          MESSAGE('c');\n" +
		"          MESSAGE('d');\n" +
		"        END; }"
	bigCurr := "{ 1;0;Action;Name=BigAct;OnAction=BEGIN\n" +
		"          // handler removed\n" +
		"        END; }"
	base := cal074Page("      " + bigBase + "\n")
	curr := cal074Page("      " + bigCurr + "\n")

	// maxOldFuncLines=3 makes the old 6-line trigger body ModePartial.
	fscope, err := diffscope.Build([]byte(base), []byte(curr), 3)
	if err != nil {
		t.Fatalf("diffscope.Build: %v", err)
	}
	obj, err := objectfile.Parse([]byte(curr))
	if err != nil {
		t.Fatalf("objectfile.Parse: %v", err)
	}
	var trig *objectfile.TriggerBlock
	for i := range obj.Triggers {
		if obj.Triggers[i].Name == "OnAction" {
			trig = &obj.Triggers[i]
		}
	}
	if trig == nil {
		t.Fatalf("no OnAction trigger parsed from %q", curr)
	}
	if mode := fscope.TriggerScope(*trig).Mode; mode != diffscope.ModePartial {
		t.Fatalf("expected ModePartial for the big trigger, got %v", mode)
	}
	// The entry header line is unchanged, but body lines of the entry
	// changed: the now comment-only handler must still be flagged.
	expectOneCAL074(t, curr, cal074Diags(runEmptyActionCheck(obj, fscope)), bigCurr, "BigAct")
}

func TestCAL074UnknownMetadataAndCodeIgnored(t *testing.T) {
	for _, entry := range []string{
		"{ 1;0;FutureControl;Name=Unknown; }",
		"{ bad;0;Action;Name=Broken; }",
		"{ 1;0;Action;Name=Good;OnAction=BEGIN END;RunObject=Page 50000; }",
	} {
		expectNoCAL074(t, cal074Run(t, cal074Page(entry+"\n"), nil))
	}
	src := strings.Replace(cal074Page(""), "    BEGIN", "    // ACTIONS\n    { { 1;0;Action;Name=Fake; } }\n    BEGIN", 1)
	expectNoCAL074(t, cal074Run(t, src, nil))
}

func TestEngineCAL074AfterTriggerRemoval(t *testing.T) {
	before := "      { 1;0;Action;Name=First;\n        OnAction=BEGIN\n                   MESSAGE('ok');\n                 END;\n      }\n"
	base := cal074Page(before)
	curr := cal074Page(strings.Replace(before, "MESSAGE('ok');", "", 1) + "      { 2;0;Action;Name=Second; }\n")
	cfg := config.AllDisabled()
	cfg.SetRuleEnabled("CAL001", true)
	cfg.SetRuleEnabled("CAL074", true)
	r, err := ProcessDiff([]byte(base), []byte(curr), cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	ds := cal074Diags(r.Diagnostics)
	if strings.Contains(string(r.Output), "OnAction=") || len(ds) != 2 || ds[0].Fixed || ds[1].Fixed || ds[1].SourceLine() != lineOfSrc(t, curr, "Name=Second") || ds[1].Line != lineOfSrc(t, string(r.Output), "Name=Second") {
		t.Fatalf("unexpected post-cleanup result: %+v\n%s", r.Diagnostics, r.Output)
	}
	a, err := ProcessWithOptions([]byte(curr), cfg, nil, ProcessOptions{Mode: ModeAnalyze})
	if err != nil || a.Changed || len(cal074Diags(a.Diagnostics)) != 2 {
		t.Fatalf("analysis: %+v, %v", a, err)
	}
}
