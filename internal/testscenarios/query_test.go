package testscenarios

import (
	"reflect"
	"runtime"
	"testing"
)

func countTag(t *testing.T, cloud []TagCount, tag string) TagCount {
	t.Helper()
	for _, tc := range cloud {
		if tc.Tag == tag {
			return tc
		}
	}
	t.Fatalf("tag %q not found in cloud %#v", tag, cloud)
	return TagCount{}
}

func TestEvaluateTagCloudFacetExample(t *testing.T) {
	var all []TestScenario
	nextID := 60000
	add := func(n int, features ...string) {
		for i := 0; i < n; i++ {
			nextID++
			all = append(all, TestScenario{
				CodeunitID:   nextID,
				CodeunitName: "Test CU",
				MethodName:   "TestScenario",
				MethodLine:   10 + i,
				Path:         "test/c.txt",
				Documented:   true,
				Format:       "ripside",
				Features:     append([]string(nil), features...),
			})
		}
	}
	// Inside Order (79): Sales 21, Price 19, Purchase 54.
	add(19, "Order", "Sales", "Price", "Purchase")
	add(2, "Order", "Sales", "Purchase")
	add(33, "Order", "Purchase")
	add(25, "Order")
	// Outside Order: Sales 158, Purchase 100, Price 20.
	add(158, "Sales")
	add(100, "Purchase")
	add(20, "Price")

	formats := []string{"ripside", "microsoft-atdd"}
	res, err := Evaluate(all, formats, Query{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Stats.TotalTests != 357 || res.Stats.MatchedTests != 357 || res.Stats.DocumentedTests != 357 || res.Stats.TaggedTests != 357 || res.Stats.UntaggedTests != 0 {
		t.Fatalf("base stats = %+v", res.Stats)
	}
	wantCloud := []TagCount{
		{Tag: "Sales", Count: 179},
		{Tag: "Purchase", Count: 154},
		{Tag: "Order", Count: 79},
		{Tag: "Price", Count: 39},
	}
	if !reflect.DeepEqual(res.TagCloud, wantCloud) {
		t.Fatalf("cloud = %#v, want %#v", res.TagCloud, wantCloud)
	}
	if !reflect.DeepEqual(res.Formats, formats) {
		t.Fatalf("Formats = %#v", res.Formats)
	}

	// Selecting Order recalculates the whole cloud on the Order subset.
	res, err = Evaluate(all, formats, Query{SelectedTags: []string{"Order"}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Stats.MatchedTests != 79 || len(res.Tests) != 79 {
		t.Fatalf("Order matched = %d", res.Stats.MatchedTests)
	}
	wantCloud = []TagCount{
		{Tag: "Order", Count: 79, Selected: true},
		{Tag: "Purchase", Count: 54},
		{Tag: "Sales", Count: 21},
		{Tag: "Price", Count: 19},
	}
	if !reflect.DeepEqual(res.TagCloud, wantCloud) {
		t.Fatalf("cloud after Order = %#v, want %#v", res.TagCloud, wantCloud)
	}

	// Selecting two tags is AND.
	res, err = Evaluate(all, formats, Query{SelectedTags: []string{"Order", "Purchase"}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Stats.MatchedTests != 54 || len(res.Tests) != 54 {
		t.Fatalf("Order+Purchase matched = %d", res.Stats.MatchedTests)
	}
	wantCloud = []TagCount{
		{Tag: "Order", Count: 54, Selected: true},
		{Tag: "Purchase", Count: 54, Selected: true},
		{Tag: "Sales", Count: 21},
		{Tag: "Price", Count: 19},
	}
	if !reflect.DeepEqual(res.TagCloud, wantCloud) {
		t.Fatalf("cloud after Order+Purchase = %#v, want %#v", res.TagCloud, wantCloud)
	}

	// Unknown combination yields zero tests but keeps selected tags with count 0.
	res, err = Evaluate(all, formats, Query{SelectedTags: []string{"Order", "Missing"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Tests) != 0 || res.Stats.MatchedTests != 0 {
		t.Fatalf("unknown combo matched = %d", len(res.Tests))
	}
	wantCloud = []TagCount{
		{Tag: "Missing", Count: 0, Selected: true},
		{Tag: "Order", Count: 0, Selected: true},
	}
	if !reflect.DeepEqual(res.TagCloud, wantCloud) {
		t.Fatalf("cloud unknown combo = %#v, want %#v", res.TagCloud, wantCloud)
	}

	// Tags are matched case-insensitively and display keeps canonical feature case.
	res, err = Evaluate(all, formats, Query{SelectedTags: []string{"order"}})
	if err != nil {
		t.Fatal(err)
	}
	if tc := countTag(t, res.TagCloud, "Order"); tc.Count != 79 || !tc.Selected {
		t.Fatalf("canonical selected tag = %+v", tc)
	}
}

func TestEvaluateTextQueryAndUntaggedRules(t *testing.T) {
	all := []TestScenario{
		{
			CodeunitID:    134000,
			CodeunitName:  "Sales Tests",
			MethodName:    "TestInvoice",
			MethodLine:    20,
			Path:          "test/c134000.txt",
			Documented:    true,
			Format:        "ripside",
			Features:      []string{"Sales", "Order"},
			ScenarioID:    "ORDER-77",
			ScenarioTitle: "Invoice posting creates ledger entry",
			ScenarioLine:  10,
			Blocks: []GWTBlock{
				{Kind: "WHEN", Line: 11, Steps: []Step{{Text: "post the sales invoice", Line: 11}}},
			},
			ChangedInBranch: true,
		},
		{
			CodeunitID:   134001,
			CodeunitName: "Unmarked Tests",
			MethodName:   "TestUndocumented",
			MethodLine:   20,
			Path:         "test/c134001.txt",
			Documented:   false,
		},
		{
			CodeunitID:    134002,
			CodeunitName:  "Other",
			MethodName:    "TestOther",
			MethodLine:    5,
			Path:          "other/c134002.txt",
			Documented:    true,
			Format:        "microsoft-atdd",
			Features:      []string{"Purchase"},
			ScenarioTitle: "Purchase order",
		},
	}

	// Default query returns only documented tests.
	res, err := Evaluate(all, nil, Query{})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Tests) != 2 || res.Tests[0].MethodName != "TestInvoice" || res.Tests[1].MethodName != "TestOther" {
		t.Fatalf("default tests = %#v", res.Tests)
	}
	wantStats := Stats{
		TotalCodeunits:  3,
		TotalTests:      3,
		TaggedTests:     2,
		DocumentedTests: 2,
		UntaggedTests:   1,
		MatchedTests:    2,
		ChangedTests:    0, // ChangedPaths empty -> reassigned false
	}
	if res.Stats != wantStats {
		t.Fatalf("stats = %+v, want %+v", res.Stats, wantStats)
	}

	// IncludeUntagged returns all tests when no filter is set.
	res, err = Evaluate(all, nil, Query{IncludeUntagged: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Tests) != 3 || res.Stats.MatchedTests != 3 {
		t.Fatalf("include untagged tests = %d", len(res.Tests))
	}

	// Text query matches words across title/steps/features/fields.
	for _, query := range []string{"invoice ledger", "ORDER-77", "sales invoice", "134000 TestInvoice sales"} {
		res, err = Evaluate(all, nil, Query{TextQuery: query})
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Tests) != 1 || res.Tests[0].MethodName != "TestInvoice" {
			t.Errorf("TextQuery %q tests = %#v", query, res.Tests)
		}
	}
	// Text query requires all words.
	res, err = Evaluate(all, nil, Query{TextQuery: "invoice purchase"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Tests) != 0 {
		t.Fatalf("AND words matched %d tests", len(res.Tests))
	}
	// Text query never matches undocumented tests, even by method/codeunit name.
	res, err = Evaluate(all, nil, Query{TextQuery: "TestUndocumented", IncludeUntagged: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Tests) != 0 {
		t.Fatalf("text query matched undocumented tests: %#v", res.Tests)
	}

	// Selected tags exclude dimensionless tests.
	res, err = Evaluate(all, nil, Query{SelectedTags: []string{"Sales"}, IncludeUntagged: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Tests) != 1 || res.Tests[0].MethodName != "TestInvoice" {
		t.Fatalf("selected tag tests = %#v", res.Tests)
	}

	// Format filter is case-insensitive.
	res, err = Evaluate(all, nil, Query{Format: "Microsoft-ATDD", IncludeUntagged: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Tests) != 1 || res.Tests[0].MethodName != "TestOther" {
		t.Fatalf("format filter tests = %#v", res.Tests)
	}

	// ChangedOnly includes undocumented tests automatically.
	changed := map[string]bool{"test/c134001.txt": true}
	res, err = Evaluate(all, nil, Query{ChangedOnly: true, ChangedPaths: changed})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Tests) != 1 || res.Tests[0].MethodName != "TestUndocumented" || !res.Tests[0].ChangedInBranch {
		t.Fatalf("changed tests = %#v", res.Tests)
	}
	if res.Stats.ChangedTests != 1 || res.Stats.MatchedTests != 1 {
		t.Fatalf("changed stats = %+v", res.Stats)
	}

	// ChangedOnly with selected tags requires documentation through tags.
	res, err = Evaluate(all, nil, Query{ChangedOnly: true, ChangedPaths: changed, SelectedTags: []string{"Sales"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Tests) != 0 {
		t.Fatalf("changed+tag matched %#v", res.Tests)
	}
}

func TestEvaluateChangedPathsNormalization(t *testing.T) {
	key := "TEST/C134010.TXT"
	if runtime.GOOS != "windows" {
		key = "test/c134010.txt"
	}
	all := []TestScenario{
		{
			CodeunitID: 134010,
			MethodName: "TestChanged",
			Path:       "test/c134010.txt",
			AbsPath:    "/abs/test/c134010.txt",
			Documented: true,
		},
	}
	res, err := Evaluate(all, nil, Query{
		ChangedOnly:  true,
		ChangedPaths: map[string]bool{key: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Tests) != 1 || !res.Tests[0].ChangedInBranch {
		t.Fatalf("normalized changed path did not match: %#v", res.Tests)
	}
	res, err = Evaluate(all, nil, Query{
		ChangedOnly:  true,
		ChangedPaths: map[string]bool{"/abs/test/c134010.txt": true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Tests) != 1 || !res.Tests[0].ChangedInBranch {
		t.Fatalf("absolute changed path did not match: %#v", res.Tests)
	}
}

func TestEvaluateSortingAndStats(t *testing.T) {
	all := []TestScenario{
		{CodeunitID: 200, CodeunitName: "B", MethodName: "Zed", MethodLine: 5, Path: "b.txt", Documented: true, Features: []string{"TagB"}},
		{CodeunitID: 100, CodeunitName: "A", MethodName: "Beta", MethodLine: 30, Path: "a.txt", Documented: true, Features: []string{"TagA"}},
		{CodeunitID: 100, CodeunitName: "A", MethodName: "Alpha", MethodLine: 30, Path: "a.txt", Documented: true, Features: []string{"tagA", "TagB"}},
		{CodeunitID: 100, CodeunitName: "A", MethodName: "First", MethodLine: 10, Path: "a.txt", Documented: true, Features: []string{"TagB"}},
		{CodeunitID: 50, CodeunitName: "U", MethodName: "Undoc", MethodLine: 1, Path: "u.txt", Documented: false},
	}
	changed := map[string]bool{"a.txt": true, "b.txt": true}
	res, err := Evaluate(all, []string{"ripside"}, Query{IncludeUntagged: true, ChangedPaths: changed})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, t := range res.Tests {
		got = append(got, t.MethodName)
	}
	want := []string{"Undoc", "First", "Alpha", "Beta", "Zed"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("sorted methods = %#v, want %#v", got, want)
	}
	if res.Stats.TotalCodeunits != 3 || res.Stats.TotalTests != 5 || res.Stats.TaggedTests != 4 ||
		res.Stats.DocumentedTests != 4 || res.Stats.UntaggedTests != 1 || res.Stats.MatchedTests != 5 ||
		res.Stats.ChangedTests != 4 {
		t.Fatalf("stats = %+v", res.Stats)
	}
	// Duplicate tag in one test counted once; canonical first form wins.
	wantCloud := []TagCount{
		{Tag: "TagB", Count: 3},
		{Tag: "tagA", Count: 2},
	}
	if !reflect.DeepEqual(res.TagCloud, wantCloud) {
		t.Fatalf("cloud = %#v, want %#v", res.TagCloud, wantCloud)
	}
}
