package testscenarios

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func lineOfToken(t *testing.T, content, token string) int {
	t.Helper()
	idx := strings.Index(content, token)
	if idx < 0 {
		t.Fatalf("token %q not found in fixture", token)
	}
	return strings.Count(content[:idx], "\n") + 1
}

const ripsideTestCodeunit = `OBJECT Codeunit 50100 "Test Scenario Reader"
{
  OBJECT-PROPERTIES
  {
    Date=01.01.26;
    Time=10:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
    Subtype=Test;
    OnRun=BEGIN
      // > Base Calendar
      // [FEATURE] [Should Not Win]
    END;
  }
  CODE
  {
    // > Shared, base calendar

    // > Test Attachment
    [Test]
    //# [363069] Verify that External Doc No. is transferred
    PROCEDURE TestPosting();
    BEGIN
      MESSAGE('http://example.com // > FakeTag');
      //## GIVEN - Invoice customer ('External Document No.' non-empty).
      // - Create Cash Receipt Journal Line for the customer.
      // Lazy Setup.
      // -    / \
      //## WHEN - Set 'Applies-to Doc. No.' manually
      // - Post the receipt
      //## THEN - External doc. no. transferred
    END;

    LOCAL PROCEDURE Helper();
    BEGIN
    END;

    [MessageHandler]
    PROCEDURE OnMessage();
    BEGIN
    END;

    [ModalPageHandler]
    PROCEDURE OnModalPage();
    BEGIN
    END;

    [Test]
    PROCEDURE TestCodeunitLevelOnly();
    BEGIN
      // Setup.
    END;

    BEGIN
      // > Documentation Tag
    END.
  }
}
`

func TestParseFileRipSide(t *testing.T) {
	root := t.TempDir()
	absPath := filepath.Join(root, "test", "c50100.txt")
	cf, ok, err := ParseFile(nil, root, absPath, []byte(ripsideTestCodeunit))
	if err != nil {
		t.Fatalf("ParseFile error: %v", err)
	}
	if !ok || cf == nil {
		t.Fatal("ParseFile ok=false, want true")
	}
	if cf.CodeunitID != 50100 || cf.CodeunitName != "Test Scenario Reader" {
		t.Fatalf("codeunit = %d %q", cf.CodeunitID, cf.CodeunitName)
	}
	if cf.Path != "test/c50100.txt" || filepath.ToSlash(cf.AbsPath) != filepath.ToSlash(absPath) {
		t.Fatalf("paths = %q / %q", cf.Path, cf.AbsPath)
	}
	wantCUF := []string{"Base Calendar", "Shared", "Documentation Tag"}
	if !reflect.DeepEqual(cf.CodeunitFeatures, wantCUF) {
		t.Fatalf("CodeunitFeatures = %#v, want %#v", cf.CodeunitFeatures, wantCUF)
	}
	if len(cf.Tests) != 2 {
		t.Fatalf("len(Tests) = %d, want 2: %#v", len(cf.Tests), cf.Tests)
	}

	ts := cf.Tests[0]
	if ts.CodeunitID != 50100 || ts.CodeunitName != "Test Scenario Reader" || ts.MethodName != "TestPosting" {
		t.Fatalf("test identity = %+v", ts)
	}
	if ts.MethodLine != lineOfToken(t, ripsideTestCodeunit, "PROCEDURE TestPosting") {
		t.Errorf("MethodLine = %d, want %d", ts.MethodLine, lineOfToken(t, ripsideTestCodeunit, "PROCEDURE TestPosting"))
	}
	if ts.MethodLine == lineOfToken(t, ripsideTestCodeunit, "[Test]\n    //# [363069]") {
		t.Errorf("MethodLine points at [Test], want PROCEDURE")
	}
	if ts.Path != "test/c50100.txt" || ts.AbsPath != absPath {
		t.Errorf("test paths = %q / %q", ts.Path, ts.AbsPath)
	}
	if ts.Format != "ripside" || !ts.Documented {
		t.Errorf("format/documented = %q/%v", ts.Format, ts.Documented)
	}
	wantFeatures := []string{"Base Calendar", "Shared", "Documentation Tag", "Test Attachment"}
	if !reflect.DeepEqual(ts.Features, wantFeatures) {
		t.Errorf("Features = %#v, want %#v", ts.Features, wantFeatures)
	}
	if ts.ScenarioID != "363069" {
		t.Errorf("ScenarioID = %q, want 363069", ts.ScenarioID)
	}
	if ts.ScenarioTitle != "Verify that External Doc No. is transferred" {
		t.Errorf("ScenarioTitle = %q", ts.ScenarioTitle)
	}
	if ts.ScenarioLine != lineOfToken(t, ripsideTestCodeunit, "//# [363069]") {
		t.Errorf("ScenarioLine = %d, want %d", ts.ScenarioLine, lineOfToken(t, ripsideTestCodeunit, "//# [363069]"))
	}
	wantBlocks := []GWTBlock{
		{Kind: "GIVEN", Line: lineOfToken(t, ripsideTestCodeunit, "//## GIVEN"), Steps: []Step{
			{Text: "Invoice customer ('External Document No.' non-empty).", Line: lineOfToken(t, ripsideTestCodeunit, "//## GIVEN")},
			{Text: "Create Cash Receipt Journal Line for the customer.", Line: lineOfToken(t, ripsideTestCodeunit, "// - Create Cash")},
			{Text: "   / \\", Line: lineOfToken(t, ripsideTestCodeunit, "// -    / \\")},
		}},
		{Kind: "WHEN", Line: lineOfToken(t, ripsideTestCodeunit, "//## WHEN"), Steps: []Step{
			{Text: "Set 'Applies-to Doc. No.' manually", Line: lineOfToken(t, ripsideTestCodeunit, "//## WHEN")},
			{Text: "Post the receipt", Line: lineOfToken(t, ripsideTestCodeunit, "// - Post the receipt")},
		}},
		{Kind: "THEN", Line: lineOfToken(t, ripsideTestCodeunit, "//## THEN"), Steps: []Step{
			{Text: "External doc. no. transferred", Line: lineOfToken(t, ripsideTestCodeunit, "//## THEN")},
		}},
	}
	if !reflect.DeepEqual(ts.Blocks, wantBlocks) {
		t.Fatalf("Blocks =\n%#v\nwant\n%#v", ts.Blocks, wantBlocks)
	}

	// Codeunit-level documentation marks the second test documented even with only Setup.
	ts2 := cf.Tests[1]
	if ts2.MethodName != "TestCodeunitLevelOnly" || !ts2.Documented || ts2.Format != "ripside" {
		t.Fatalf("second test = %+v", ts2)
	}
	if !reflect.DeepEqual(ts2.Features, wantCUF) {
		t.Fatalf("second Features = %#v, want %#v", ts2.Features, wantCUF)
	}
	if ts2.ScenarioID != "" || ts2.ScenarioTitle != "" || ts2.ScenarioLine != 0 || ts2.Blocks != nil {
		t.Fatalf("second test scenario fields = %+v", ts2)
	}
}

func TestParseFileATDD(t *testing.T) {
	const fixture = `OBJECT Codeunit 50200 "ATDD Tests"
{
  PROPERTIES
  {
    Subtype = Test;
    OnRun=BEGIN
      // [FEATURE] [Application] [Posting Group]
    END;
  }
  CODE
  {
    // [FEATURES] [Shared]

    // [FEATURE] [Order]
    [Test]
    // [SCENARIO 118226] Cash receipt posting
    // continuation title
    PROCEDURE TestATDD();
    BEGIN
      // [GIVEN] Create receipt
      // [GIVEN] second given
      // [WHEN] Post it
      // [THEN] Posted
    END;
  }
}
`
	root := t.TempDir()
	cf, ok, err := ParseFile(nil, root, filepath.Join(root, "c50200.txt"), []byte(fixture))
	if err != nil || !ok {
		t.Fatalf("ParseFile ok=%v err=%v", ok, err)
	}
	if cf.CodeunitID != 50200 || cf.Path != "c50200.txt" {
		t.Fatalf("codeunit = %d path=%q", cf.CodeunitID, cf.Path)
	}
	wantCUF := []string{"Application", "Posting Group", "Shared"}
	if !reflect.DeepEqual(cf.CodeunitFeatures, wantCUF) {
		t.Fatalf("CodeunitFeatures = %#v, want %#v", cf.CodeunitFeatures, wantCUF)
	}
	if len(cf.Tests) != 1 {
		t.Fatalf("len(Tests) = %d", len(cf.Tests))
	}
	ts := cf.Tests[0]
	if ts.Format != "microsoft-atdd" || !ts.Documented {
		t.Fatalf("format/documented = %q/%v", ts.Format, ts.Documented)
	}
	wantFeatures := []string{"Application", "Posting Group", "Shared", "Order"}
	if !reflect.DeepEqual(ts.Features, wantFeatures) {
		t.Fatalf("Features = %#v, want %#v", ts.Features, wantFeatures)
	}
	if ts.ScenarioID != "118226" || ts.ScenarioTitle != "Cash receipt posting continuation title" {
		t.Fatalf("scenario = %q %q", ts.ScenarioID, ts.ScenarioTitle)
	}
	if ts.ScenarioLine != lineOfToken(t, fixture, "// [SCENARIO 118226]") {
		t.Fatalf("ScenarioLine = %d", ts.ScenarioLine)
	}
	if ts.MethodLine != lineOfToken(t, fixture, "PROCEDURE TestATDD") {
		t.Fatalf("MethodLine = %d", ts.MethodLine)
	}
	wantBlocks := []GWTBlock{
		{Kind: "GIVEN", Line: lineOfToken(t, fixture, "// [GIVEN] Create"), Steps: []Step{
			{Text: "Create receipt", Line: lineOfToken(t, fixture, "// [GIVEN] Create")},
			{Text: "second given", Line: lineOfToken(t, fixture, "// [GIVEN] second")},
		}},
		{Kind: "WHEN", Line: lineOfToken(t, fixture, "// [WHEN]"), Steps: []Step{
			{Text: "Post it", Line: lineOfToken(t, fixture, "// [WHEN]")},
		}},
		{Kind: "THEN", Line: lineOfToken(t, fixture, "// [THEN]"), Steps: []Step{
			{Text: "Posted", Line: lineOfToken(t, fixture, "// [THEN]")},
		}},
	}
	if !reflect.DeepEqual(ts.Blocks, wantBlocks) {
		t.Fatalf("Blocks =\n%#v\nwant\n%#v", ts.Blocks, wantBlocks)
	}
}

func TestParseFileUnmarkedTest(t *testing.T) {
	const fixture = `OBJECT Codeunit 50300 Unmarked
{
  PROPERTIES
  {
    Subtype=Test;
  }
  CODE
  {
    [Test]
    PROCEDURE TestNothing();
    BEGIN
      MESSAGE('http://example.com // > Trailing');
      // Setup.
    END;

    [Test]
    PROCEDURE TestNoComments();
    BEGIN
    END;
  }
}
`
	root := t.TempDir()
	cf, ok, err := ParseFile(nil, root, filepath.Join(root, "c50300.txt"), []byte(fixture))
	if err != nil || !ok {
		t.Fatalf("ParseFile ok=%v err=%v", ok, err)
	}
	if len(cf.Tests) != 2 {
		t.Fatalf("len(Tests) = %d, want 2", len(cf.Tests))
	}
	for i, ts := range cf.Tests {
		if ts.Documented || ts.Format != "" || ts.Features != nil || ts.Blocks != nil {
			t.Fatalf("test[%d] = %+v, want undocumented with empty doc fields", i, ts)
		}
	}
	if cf.Tests[0].MethodName != "TestNothing" || cf.Tests[1].MethodName != "TestNoComments" {
		t.Fatalf("methods = %q, %q", cf.Tests[0].MethodName, cf.Tests[1].MethodName)
	}
	if cf.Tests[0].MethodLine != lineOfToken(t, fixture, "PROCEDURE TestNothing") {
		t.Fatalf("MethodLine = %d", cf.Tests[0].MethodLine)
	}
}

func TestParseFileNegativeObjects(t *testing.T) {
	const ordinaryCodeunit = `OBJECT Codeunit 50400 Ordinary
{
  PROPERTIES
  {
    OnRun=BEGIN
      MESSAGE('x');
    END;
  }
  CODE
  {
    // > Some Tag
    // [FEATURE] [Some Feature]
    [Test]
    PROCEDURE TestLooksDocumented();
    BEGIN
    END;
  }
}
`
	if MightBeTestCodeunit([]byte(ordinaryCodeunit)) {
		t.Fatal("MightBeTestCodeunit accepted ordinary codeunit")
	}
	if cf, ok, err := ParseFile(nil, "", "c50400.txt", []byte(ordinaryCodeunit)); err != nil || ok || cf != nil {
		t.Fatalf("ParseFile ordinary = (%v,%v,%v), want (nil,false,nil)", cf, ok, err)
	}

	for _, header := range []string{"Table", "Page", "Report"} {
		fixture := "OBJECT " + header + ` 50410 Fake
{
  PROPERTIES
  {
    Subtype=Test;
  }
  CODE
  {
    // > Fake
    [Test]
    PROCEDURE FakeTest();
    BEGIN
    END;
  }
}
`
		if MightBeTestCodeunit([]byte(fixture)) {
			t.Fatalf("MightBeTestCodeunit accepted %s with Subtype=Test", header)
		}
		if _, ok, err := ParseFile(nil, "", "x.txt", []byte(fixture)); err != nil || ok {
			t.Fatalf("ParseFile %s ok=%v err=%v, want false nil", header, ok, err)
		}
	}

	const testRunner = `OBJECT Codeunit 50420 Runner
{
  PROPERTIES
  {
    Subtype=TestRunner;
  }
  CODE
  {
    [Test]
    PROCEDURE TestRunnerProc();
    BEGIN
    END;
  }
}
`
	if MightBeTestCodeunit([]byte(testRunner)) {
		t.Fatal("MightBeTestCodeunit accepted Subtype=TestRunner")
	}
	if _, ok, err := ParseFile(nil, "", "runner.txt", []byte(testRunner)); err != nil || ok {
		t.Fatalf("ParseFile TestRunner ok=%v err=%v", ok, err)
	}
}

func TestMightBeTestCodeunitCaseAndSpaces(t *testing.T) {
	fixture := []byte("\xEF\xBB\xBFobject codeunit 50500 lower\n{\n  properties\n  {\n    subtype = test ;\n  }\n}\n")
	if !MightBeTestCodeunit(fixture) {
		t.Fatal("MightBeTestCodeunit rejected case-insensitive Spaced Subtype=Test")
	}
	if MightBeTestCodeunit([]byte("OBJECT Codeunit 50501 X\n{\n  properties\n  {\n    Subtype = TestRunner;\n  }\n}\n")) {
		t.Fatal("MightBeTestCodeunit accepted TestRunner prefix")
	}
}
