package testscenarios

import (
	"reflect"
	"strings"
	"testing"
)

func TestParseIDFilterValid(t *testing.T) {
	f, err := ParseIDFilter("")
	if err != nil || f != nil {
		t.Fatalf("empty filter = (%v,%v), want (nil,nil)", f, err)
	}
	f, err = ParseIDFilter("   ")
	if err != nil || f != nil {
		t.Fatalf("blank filter = (%v,%v), want (nil,nil)", f, err)
	}

	cases := []struct {
		expr string
		in   []int
		out  []int
	}{
		{"134000", []int{134000}, []int{134000}},
		{"134000|134074,137082", []int{134074, 134075, 137082, 1}, []int{134074, 137082}},
		{" 134000 .. 134100 | 137082 ", []int{133999, 134000, 134100, 134101, 137082}, []int{134000, 134100, 137082}},
		{"134000..", []int{0, 133999, 134000, 999999}, []int{134000, 999999}},
		{"..134100", []int{0, 134100, 134101}, []int{0, 134100}},
		{"134000..134100|137082", []int{134000, 134050, 134100, 137082, 137083}, []int{134000, 134050, 134100, 137082}},
	}
	for _, tc := range cases {
		f, err := ParseIDFilter(tc.expr)
		if err != nil {
			t.Fatalf("ParseIDFilter(%q) error: %v", tc.expr, err)
		}
		for _, id := range tc.in {
			want := false
			for _, w := range tc.out {
				if id == w {
					want = true
					break
				}
			}
			if got := f.Matches(id); got != want {
				t.Errorf("filter %q Matches(%d) = %v, want %v", tc.expr, id, got, want)
			}
		}
	}
}

func TestParseIDFilterInvalid(t *testing.T) {
	for _, expr := range []string{"abc", "134100..134000", "200..100", "..", "-5", "134000|", "|134000", "134000,", "1...2", "1.2", "134000..abc", "134000||1", "134000, ,1"} {
		f, err := ParseIDFilter(expr)
		if err == nil {
			t.Errorf("ParseIDFilter(%q) = %#v, nil; want error", expr, f)
			continue
		}
		if !strings.Contains(err.Error(), "ID filter") {
			t.Errorf("ParseIDFilter(%q) error %q does not mention ID filter", expr, err.Error())
		}
	}
}

func TestFormatIDFilter(t *testing.T) {
	got := FormatIDFilter([]int{137082, 134000, 0, -1, 137082, 134074})
	if got != "134000|134074|137082" {
		t.Fatalf("FormatIDFilter = %q", got)
	}
	if got := FormatIDFilter(nil); got != "" {
		t.Fatalf("FormatIDFilter(nil) = %q, want empty", got)
	}
}

func TestEvaluateIDFilterValidation(t *testing.T) {
	_, err := Evaluate(nil, nil, Query{CodeunitFilter: "abc"})
	if err == nil {
		t.Fatal("Evaluate with invalid CodeunitFilter returned nil error")
	}
	for _, expr := range []string{"200..100", "..", "134000|"} {
		if _, err := Evaluate(nil, nil, Query{CodeunitFilter: expr}); err == nil {
			t.Errorf("Evaluate CodeunitFilter %q returned nil error", expr)
		}
	}
}

func TestEvaluateIDFilterMatchesUnmarkedTests(t *testing.T) {
	all := []TestScenario{
		{CodeunitID: 134000, MethodName: "Undoc", Documented: false},
		{CodeunitID: 134074, MethodName: "Doc", Documented: true, Features: []string{"Sales"}},
	}
	res, err := Evaluate(all, nil, Query{CodeunitFilter: "134000"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Tests) != 1 || res.Tests[0].MethodName != "Undoc" {
		t.Fatalf("Tests = %#v, want unmarked test matched by ID", res.Tests)
	}
	if res.Stats.MatchedTests != 1 || res.Stats.UntaggedTests != 1 {
		t.Fatalf("Stats = %+v", res.Stats)
	}

	// Verify exact ID filter helper output is accepted.
	filter := FormatIDFilter([]int{134000})
	res, err = Evaluate(all, nil, Query{CodeunitFilter: filter})
	if err != nil || len(res.Tests) != 1 || res.Tests[0].CodeunitID != 134000 {
		t.Fatalf("filtered = %+v err=%v", res, err)
	}
	if !reflect.DeepEqual(ParseIDFilterMust(t, filter), []int{134000}) {
		t.Fatal("sanity check failed")
	}
}

func ParseIDFilterMust(t *testing.T, expr string) []int {
	t.Helper()
	var out []int
	for _, id := range []int{134000} {
		f, err := ParseIDFilter(expr)
		if err != nil || !f.Matches(id) {
			t.Fatalf("expected %q to match %d", expr, id)
		}
		out = append(out, id)
	}
	return out
}
