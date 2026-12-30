package lsp

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"ripside/internal/i18n"
	"ripside/internal/testscenarios"
)

// tsRipsideCodeunit uses codeunit-level tags (separated from the test by a
// blank line), a test-level tag and a ripside scenario with GWT steps.
const tsRipsideCodeunit = `OBJECT Codeunit 60001 Order Scenarios
{
  PROPERTIES
  {
    Subtype=Test;
  }
  CODE
  {
    // > Order

    [Test]
    //# [S-100] Create order
    PROCEDURE TestCreateOrder();
    BEGIN
      //## GIVEN - a customer
      // - customer exists
      //## WHEN - order is posted
      // - post it
    END;

    // > Discount
    [Test]
    PROCEDURE TestDiscount();
    BEGIN
    END;
  }
}
`

// tsATDDCodeunit uses the Microsoft ATDD convention.
const tsATDDCodeunit = `OBJECT Codeunit 60002 Pricing Scenarios
{
  PROPERTIES
  {
    Subtype = Test;
  }
  CODE
  {
    // [FEATURE] [Pricing]

    [Test]
    // [SCENARIO 555] Line discount applies
    PROCEDURE TestLineDiscount();
    BEGIN
      // [GIVEN] a price list
      // [WHEN] discount is calculated
      // [THEN] discount is applied
    END;
  }
}
`

// tsUntaggedCodeunit is a Subtype=Test codeunit without any documentation.
const tsUntaggedCodeunit = `OBJECT Codeunit 60003 Legacy Checks
{
  PROPERTIES
  {
    Subtype=Test;
  }
  CODE
  {
    [Test]
    PROCEDURE TestLegacyBehaviour();
    BEGIN
      // Plain comment, not documentation.
    END;
  }
}
`

// tsPlainCodeunit is an ordinary codeunit that must never reach the index.
const tsPlainCodeunit = `OBJECT Codeunit 60000 Sales Helper
{
  PROPERTIES
  {
  }
  CODE
  {
    // > Order

    PROCEDURE Build();
    BEGIN
    END;
  }
}
`

const tsLiveCodeunit = `OBJECT Codeunit 61000 Live Scenarios
{
  PROPERTIES
  {
    Subtype=Test;
  }
  CODE
  {
    // > Live

    [Test]
    //# [L-1] Live scenario
    PROCEDURE TestLive();
    BEGIN
    END;
  }
}
`

// tsTestCodeunit builds a small test codeunit. A non-empty tag becomes a
// codeunit-level feature.
func tsTestCodeunit(id int, name, tag, method string) string {
	header := ""
	if tag != "" {
		header = "    // > " + tag + "\n\n"
	}
	return fmt.Sprintf("OBJECT Codeunit %d %s\n{\n  PROPERTIES\n  {\n    Subtype=Test;\n  }\n  CODE\n  {\n%s    [Test]\n    PROCEDURE %s();\n    BEGIN\n    END;\n  }\n}\n", id, name, header, method)
}

func tsWriteFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// tsLineOf returns the 1-based line of the first occurrence of token.
func tsLineOf(t *testing.T, content, token string) int {
	t.Helper()
	idx := strings.Index(content, token)
	if idx < 0 {
		t.Fatalf("token %q not found in fixture", token)
	}
	return strings.Count(content[:idx], "\n") + 1
}

// tsWorkspace writes a project whose tests live in ./test while symbolsDir
// points at ./objects.
func tsWorkspace(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	tsWriteFile(t, filepath.Join(root, ".ripside.json"), `{"symbolsDir": "./objects"}`)
	tsWriteFile(t, filepath.Join(root, "objects", "c60000 - Sales Helper.txt"), tsPlainCodeunit)
	tsWriteFile(t, filepath.Join(root, "test", "c60001 - Order Scenarios.txt"), tsRipsideCodeunit)
	tsWriteFile(t, filepath.Join(root, "test", "c60002 - Pricing Scenarios.txt"), tsATDDCodeunit)
	tsWriteFile(t, filepath.Join(root, "test", "c60003 - Legacy Checks.txt"), tsUntaggedCodeunit)
	return root
}

// tsSession drives a started server and numbers its requests.
type tsSession struct {
	t  *testing.T
	c  *testClient
	id int
}

func tsStart(t *testing.T, roots ...string) *tsSession {
	t.Helper()
	c := startServer(t, func(s *Server) {
		s.workspaceRoot = roots[0]
		s.workspaceFolders = roots
	})
	c.initialize(nil)
	return &tsSession{t: t, c: c, id: 1}
}

func (s *tsSession) send(params TestScenariosParams) (json.RawMessage, *ResponseError) {
	s.t.Helper()
	s.id++
	raw, _, err := navSyncCall(s.t, s.c, s.id, RequestTestScenarios, params)
	return raw, err
}

func (s *tsSession) query(params TestScenariosParams) TestScenariosResult {
	s.t.Helper()
	raw, err := s.send(params)
	if err != nil {
		s.t.Fatalf("%s failed: code %d: %s", RequestTestScenarios, err.Code, err.Message)
	}
	var res TestScenariosResult
	if uerr := json.Unmarshal(raw, &res); uerr != nil {
		s.t.Fatalf("decode result %s: %v", raw, uerr)
	}
	return res
}

func tsIDs(tests []TestScenarioItem) []int {
	ids := make([]int, 0, len(tests))
	for _, item := range tests {
		ids = append(ids, item.CodeunitID)
	}
	return ids
}

func tsMethods(tests []TestScenarioItem) []string {
	names := make([]string, 0, len(tests))
	for _, item := range tests {
		names = append(names, item.MethodName)
	}
	return names
}

func tsTag(cloud []testscenarios.TagCount, tag string) (testscenarios.TagCount, bool) {
	for _, tc := range cloud {
		if tc.Tag == tag {
			return tc, true
		}
	}
	return testscenarios.TagCount{}, false
}

func TestTestScenariosMethodRegistered(t *testing.T) {
	srv := NewServer(io.Discard, nil)
	if srv.requests[RequestTestScenarios] == nil {
		t.Fatalf("%s is not registered", RequestTestScenarios)
	}
}

func TestTestScenariosFacetSearchAcrossFormats(t *testing.T) {
	root := tsWorkspace(t)
	s := tsStart(t, root)
	ordersPath := filepath.Join(root, "test", "c60001 - Order Scenarios.txt")
	pricingPath := filepath.Join(root, "test", "c60002 - Pricing Scenarios.txt")
	legacyPath := filepath.Join(root, "test", "c60003 - Legacy Checks.txt")

	all := s.query(TestScenariosParams{})
	if got, want := tsMethods(all.Tests), []string{"TestCreateOrder", "TestDiscount", "TestLineDiscount"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("default tests = %v, want %v", got, want)
	}
	if st := all.Stats; st.TotalCodeunits != 3 || st.TotalTests != 4 || st.DocumentedTests != 3 || st.UntaggedTests != 1 {
		t.Fatalf("stats = %+v", st)
	}
	if !reflect.DeepEqual(all.Formats, []string{"ripside", "microsoft-atdd"}) {
		t.Fatalf("formats = %v", all.Formats)
	}
	if order, ok := tsTag(all.TagCloud, "Order"); !ok || order.Count != 2 {
		t.Fatalf("Order tag = %+v, %v", order, ok)
	}
	if discount, ok := tsTag(all.TagCloud, "Discount"); !ok || discount.Count != 1 {
		t.Fatalf("Discount tag = %+v, %v", discount, ok)
	}

	create := all.Tests[0]
	if create.Format != "ripside" || create.Path != "test/c60001 - Order Scenarios.txt" || !create.Documented {
		t.Fatalf("ripside test = %+v", create)
	}
	if want := tsLineOf(t, tsRipsideCodeunit, "PROCEDURE TestCreateOrder"); create.MethodLine != want {
		t.Fatalf("methodLine = %d, want %d", create.MethodLine, want)
	}
	if want := tsLineOf(t, tsRipsideCodeunit, "//# [S-100]"); create.ScenarioLine != want {
		t.Fatalf("scenarioLine = %d, want %d", create.ScenarioLine, want)
	}
	if !reflect.DeepEqual(create.Features, []string{"Order"}) {
		t.Fatalf("ripside features = %v", create.Features)
	}
	if want := PathToFileURI(ordersPath); create.URI != want || !strings.HasPrefix(create.URI, "file:///") {
		t.Fatalf("uri = %q, want %q", create.URI, want)
	}

	atdd := all.Tests[2]
	if atdd.Format != "microsoft-atdd" || !reflect.DeepEqual(atdd.Features, []string{"Pricing"}) {
		t.Fatalf("atdd test = %+v", atdd)
	}
	if want := tsLineOf(t, tsATDDCodeunit, "PROCEDURE TestLineDiscount"); atdd.MethodLine != want {
		t.Fatalf("atdd methodLine = %d, want %d", atdd.MethodLine, want)
	}
	if want := tsLineOf(t, tsATDDCodeunit, "// [SCENARIO 555]"); atdd.ScenarioLine != want {
		t.Fatalf("atdd scenarioLine = %d, want %d", atdd.ScenarioLine, want)
	}
	if want := PathToFileURI(pricingPath); atdd.URI != want {
		t.Fatalf("atdd uri = %q, want %q", atdd.URI, want)
	}

	ordered := s.query(TestScenariosParams{SelectedTags: []string{"Order"}})
	if got, want := tsMethods(ordered.Tests), []string{"TestCreateOrder", "TestDiscount"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Order tests = %v, want %v", got, want)
	}
	if order, ok := tsTag(ordered.TagCloud, "Order"); !ok || order.Count != 2 || !order.Selected {
		t.Fatalf("selected Order tag = %+v, %v", order, ok)
	}
	if discount, ok := tsTag(ordered.TagCloud, "Discount"); !ok || discount.Count != 1 {
		t.Fatalf("Discount tag under Order = %+v, %v", discount, ok)
	}
	if _, ok := tsTag(ordered.TagCloud, "Pricing"); ok {
		t.Fatalf("Pricing must not be in the cloud of Order tests: %+v", ordered.TagCloud)
	}

	both := s.query(TestScenariosParams{SelectedTags: []string{"Order", "Discount"}})
	if got, want := tsMethods(both.Tests), []string{"TestDiscount"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("AND tests = %v, want %v", got, want)
	}
	if order, ok := tsTag(both.TagCloud, "Order"); !ok || order.Count != 1 {
		t.Fatalf("AND Order tag = %+v, %v", order, ok)
	}

	atddOnly := s.query(TestScenariosParams{Format: "microsoft-atdd"})
	if got, want := tsMethods(atddOnly.Tests), []string{"TestLineDiscount"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("format tests = %v, want %v", got, want)
	}

	byText := s.query(TestScenariosParams{TextQuery: "customer"})
	if got, want := tsMethods(byText.Tests), []string{"TestCreateOrder"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("text tests = %v, want %v", got, want)
	}

	untagged := s.query(TestScenariosParams{CodeunitFilter: "60003"})
	if got, want := tsMethods(untagged.Tests), []string{"TestLegacyBehaviour"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("codeunit filter tests = %v, want %v", got, want)
	}
	if untagged.Tests[0].Documented || untagged.Tests[0].URI != PathToFileURI(legacyPath) {
		t.Fatalf("untagged test = %+v", untagged.Tests[0])
	}
	if len(untagged.TagCloud) != 0 {
		t.Fatalf("untagged test must not add tags: %+v", untagged.TagCloud)
	}
	if got := s.query(TestScenariosParams{TextQuery: "legacy"}); len(got.Tests) != 0 {
		t.Fatalf("untagged test matched text query: %+v", got.Tests)
	}
	if got := s.query(TestScenariosParams{IncludeUntagged: true}); len(got.Tests) != 4 {
		t.Fatalf("includeUntagged tests = %v, want 4", tsMethods(got.Tests))
	}

	raw, err := s.send(TestScenariosParams{CodeunitFilter: "99999"})
	if err != nil {
		t.Fatalf("empty query failed: %+v", err)
	}
	if !strings.Contains(string(raw), `"tests":[]`) || !strings.Contains(string(raw), `"tagCloud":[]`) {
		t.Fatalf("empty result must use empty arrays, got %s", raw)
	}
}

func TestTestScenariosLiveBufferOverlays(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "test", "c61000 - Live Scenarios.txt")
	tsWriteFile(t, path, tsLiveCodeunit)
	uri := PathToFileURI(path)
	s := tsStart(t, root)

	if got := s.query(TestScenariosParams{SelectedTags: []string{"NewTag"}}); len(got.Tests) != 0 {
		t.Fatalf("NewTag before editing = %v", tsMethods(got.Tests))
	}

	s.c.notify("textDocument/didOpen", DidOpenTextDocumentParams{TextDocument: TextDocumentItem{URI: uri, LanguageID: "cal", Version: 1, Text: tsLiveCodeunit}})
	edited := strings.Replace(tsLiveCodeunit, "    // > Live\n", "    // > Live\n    // > NewTag\n", 1)
	s.c.notify("textDocument/didChange", DidChangeTextDocumentParams{
		TextDocument:   VersionedTextDocumentIdentifier{URI: uri, Version: 2},
		ContentChanges: []TextDocumentContentChangeEvent{{Text: edited}},
	})

	unsaved := s.query(TestScenariosParams{SelectedTags: []string{"NewTag"}})
	if got, want := tsMethods(unsaved.Tests), []string{"TestLive"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("unsaved buffer tests = %v, want %v", got, want)
	}
	if want := []string{"Live", "NewTag"}; !reflect.DeepEqual(unsaved.Tests[0].Features, want) {
		t.Fatalf("unsaved features = %v, want %v", unsaved.Tests[0].Features, want)
	}

	s.c.notify("textDocument/didClose", DidCloseTextDocumentParams{TextDocument: TextDocumentIdentifier{URI: uri}})

	if got := s.query(TestScenariosParams{SelectedTags: []string{"NewTag"}}); len(got.Tests) != 0 {
		t.Fatalf("NewTag after close = %v", tsMethods(got.Tests))
	}
	disk := s.query(TestScenariosParams{SelectedTags: []string{"Live"}})
	if got, want := tsMethods(disk.Tests), []string{"TestLive"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("disk tests after close = %v, want %v", got, want)
	}
	if want := []string{"Live"}; !reflect.DeepEqual(disk.Tests[0].Features, want) {
		t.Fatalf("disk features after close = %v, want %v", disk.Tests[0].Features, want)
	}
}

func TestTestScenariosChangedOnlyUsesBranchDiff(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	repo := t.TempDir()
	runGitInDir(t, repo, "init", "-q", "-b", "main")
	changedPath := filepath.Join(repo, "test", "c62000 - Changed.txt")
	tsWriteFile(t, changedPath, tsTestCodeunit(62000, "Changed", "", "TestChanged"))
	tsWriteFile(t, filepath.Join(repo, "test", "c62002 - Stable.txt"), tsTestCodeunit(62002, "Stable", "Stable", "TestStable"))
	runGitInDir(t, repo, "add", ".")
	runGitInDir(t, repo, "commit", "-qm", "base")

	runGitInDir(t, repo, "checkout", "-q", "-b", "feature/order-tags")
	tsWriteFile(t, changedPath, tsTestCodeunit(62000, "Changed", "Changed", "TestChanged"))
	tsWriteFile(t, filepath.Join(repo, "test", "c62001 - Added.txt"), tsTestCodeunit(62001, "Added", "", "TestAdded"))
	runGitInDir(t, repo, "add", ".")
	runGitInDir(t, repo, "commit", "-qm", "branch work")
	// Untracked and therefore still part of the branch changes.
	tsWriteFile(t, filepath.Join(repo, "test", "c62003 - Untracked.txt"), tsTestCodeunit(62003, "Untracked", "", "TestUntracked"))

	s := tsStart(t, repo)

	changed := s.query(TestScenariosParams{ChangedOnly: true, BaseRef: "main"})
	if got, want := tsIDs(changed.Tests), []int{62000, 62001, 62003}; !reflect.DeepEqual(got, want) {
		t.Fatalf("changedOnly ids = %v, want %v", got, want)
	}
	for _, item := range changed.Tests {
		if !item.ChangedInBranch {
			t.Fatalf("changedOnly returned an unchanged test: %+v", item)
		}
	}
	if !changed.Tests[0].Documented || !reflect.DeepEqual(changed.Tests[0].Features, []string{"Changed"}) {
		t.Fatalf("changed tagged test = %+v", changed.Tests[0])
	}
	if changed.Branch != "feature/order-tags" || changed.BaseRef != "main" {
		t.Fatalf("branch/baseRef = %q/%q", changed.Branch, changed.BaseRef)
	}

	all := s.query(TestScenariosParams{BaseRef: "main"})
	if got, want := tsIDs(all.Tests), []int{62000, 62002}; !reflect.DeepEqual(got, want) {
		t.Fatalf("documented ids = %v, want %v", got, want)
	}
	if !all.Tests[0].ChangedInBranch || all.Tests[1].ChangedInBranch {
		t.Fatalf("changedInBranch flags = %v, %v", all.Tests[0].ChangedInBranch, all.Tests[1].ChangedInBranch)
	}
}

func TestTestScenariosRejectsInvalidCodeunitFilter(t *testing.T) {
	s := tsStart(t, tsWorkspace(t))
	_, err := s.send(TestScenariosParams{CodeunitFilter: "bad..range"})
	requireNavSyncError(t, err, CodeInvalidParams, "")
}

func TestTestScenariosWithoutGitRepository(t *testing.T) {
	s := tsStart(t, tsWorkspace(t))

	res := s.query(TestScenariosParams{})
	if len(res.Tests) != 3 || res.Branch != "" || res.BaseRef != "" {
		t.Fatalf("non-git result = %d tests, branch %q, baseRef %q", len(res.Tests), res.Branch, res.BaseRef)
	}

	_, err := s.send(TestScenariosParams{ChangedOnly: true})
	requireNavSyncError(t, err, CodeInternalError, i18n.NavSyncCodeInvalidGit)
}

func TestTestScenariosMultiRootIsolation(t *testing.T) {
	rootA := t.TempDir()
	tsWriteFile(t, filepath.Join(rootA, "test", "c63001 - Alpha.txt"), tsTestCodeunit(63001, "Alpha", "Alpha", "TestAlpha"))
	rootB := t.TempDir()
	tsWriteFile(t, filepath.Join(rootB, "test", "c63002 - Beta.txt"), tsTestCodeunit(63002, "Beta", "Beta", "TestBeta"))
	s := tsStart(t, rootA, rootB)

	a := s.query(TestScenariosParams{WorkspaceURI: PathToFileURI(rootA)})
	if got, want := tsIDs(a.Tests), []int{63001}; !reflect.DeepEqual(got, want) || a.Workspace != rootA {
		t.Fatalf("root A ids = %v, workspace %q", got, a.Workspace)
	}
	b := s.query(TestScenariosParams{WorkspaceURI: PathToFileURI(rootB)})
	if got, want := tsIDs(b.Tests), []int{63002}; !reflect.DeepEqual(got, want) || b.Workspace != rootB {
		t.Fatalf("root B ids = %v, workspace %q", got, b.Workspace)
	}

	_, err := s.send(TestScenariosParams{WorkspaceURI: "file:///C:/not-a-folder"})
	requireNavSyncError(t, err, CodeInvalidParams, i18n.NavSyncCodeInvalidRequest)
}

func TestTestScenariosConcurrentRequests(t *testing.T) {
	root := tsWorkspace(t)
	var srv *Server
	c := startServer(t, func(s *Server) {
		srv = s
		s.workspaceRoot = root
		s.workspaceFolders = []string{root}
	})
	c.initialize(nil)
	uri := PathToFileURI(filepath.Join(root, "test", "c60001 - Order Scenarios.txt"))
	srv.documents.Open(uri, "cal", 1, tsRipsideCodeunit)

	const requests = 16
	done := make(chan struct{})
	go func() {
		defer close(done)
		for v := 2; v < 2+requests*2; v++ {
			text := tsRipsideCodeunit
			if v%2 == 0 {
				text = strings.Replace(text, "    // > Order\n", "    // > Order\n    // > Toggle\n", 1)
			}
			if _, err := srv.documents.Change(uri, v, []TextDocumentContentChangeEvent{{Text: text}}, PositionEncodingUTF16); err != nil {
				t.Errorf("change to version %d: %v", v, err)
				return
			}
		}
	}()

	for i := 0; i < requests; i++ {
		var params TestScenariosParams
		if i%2 == 0 {
			params.SelectedTags = []string{"Order"}
		}
		c.request(100+i, RequestTestScenarios, params)
	}
	for i := 0; i < requests; i++ {
		m := c.recv()
		if m.Error != nil {
			t.Errorf("request %s failed: %s", m.ID, m.Error.Message)
			continue
		}
		var res TestScenariosResult
		if err := json.Unmarshal(m.Result, &res); err != nil {
			t.Errorf("decode result: %v", err)
			continue
		}
		if len(res.Tests) == 0 {
			t.Errorf("request %s returned no tests", m.ID)
		}
	}
	<-done
}
