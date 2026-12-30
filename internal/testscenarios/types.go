// Package testscenarios parses, indexes and filters documented NAV C/AL test
// codeunits (Codeunits with Subtype=Test).
package testscenarios

import "strconv"
import "strings"

// TestKey uniquely identifies a test procedure inside a codeunit.
type TestKey struct {
	CodeunitID int
	MethodName string
}

// Canonical returns a stable, case-insensitive representation of the key.
func (k TestKey) Canonical() string {
	return strconv.Itoa(k.CodeunitID) + "|" + strings.ToLower(k.MethodName)
}

// Step is one GIVEN/WHEN/THEN step of a documented test.
type Step struct {
	Text string `json:"text"`
	Line int    `json:"line"`
}

// GWTBlock is a contiguous GIVEN, WHEN or THEN block of steps.
type GWTBlock struct {
	Kind  string `json:"kind"`
	Line  int    `json:"line"`
	Steps []Step `json:"steps"`
}

// TestScenario is one [Test] procedure of a test codeunit.
type TestScenario struct {
	CodeunitID      int        `json:"codeunitId"`
	CodeunitName    string     `json:"codeunitName"`
	MethodName      string     `json:"methodName"`
	MethodLine      int        `json:"methodLine"`
	Path            string     `json:"path"`
	AbsPath         string     `json:"-"`
	Format          string     `json:"format,omitempty"`
	Documented      bool       `json:"documented"`
	Features        []string   `json:"features,omitempty"`
	ScenarioID      string     `json:"scenarioId,omitempty"`
	ScenarioTitle   string     `json:"scenarioTitle,omitempty"`
	ScenarioLine    int        `json:"scenarioLine,omitempty"`
	Blocks          []GWTBlock `json:"blocks,omitempty"`
	ChangedInBranch bool       `json:"changedInBranch,omitempty"`
}

// Key returns the test's unique key.
func (t TestScenario) Key() TestKey {
	return TestKey{CodeunitID: t.CodeunitID, MethodName: t.MethodName}
}

// CodeunitFile is one parsed test codeunit file.
type CodeunitFile struct {
	Path             string
	AbsPath          string
	CodeunitID       int
	CodeunitName     string
	CodeunitFeatures []string
	Tests            []TestScenario
}

// TagCount is one facet tag and the number of matching tests carrying it.
type TagCount struct {
	Tag      string `json:"tag"`
	Count    int    `json:"count"`
	Selected bool   `json:"selected,omitempty"`
}

// Stats summarizes the index and the current filtered result.
type Stats struct {
	TotalCodeunits  int `json:"totalCodeunits"`
	TotalTests      int `json:"totalTests"`
	TaggedTests     int `json:"taggedTests"`
	DocumentedTests int `json:"documentedTests"`
	UntaggedTests   int `json:"untaggedTests"`
	MatchedTests    int `json:"matchedTests"`
	ChangedTests    int `json:"changedTests"`
}

// Query describes a facet query over the indexed test scenarios.
type Query struct {
	SelectedTags    []string        `json:"selectedTags,omitempty"`
	CodeunitFilter  string          `json:"codeunitFilter,omitempty"`
	TextQuery       string          `json:"textQuery,omitempty"`
	ChangedOnly     bool            `json:"changedOnly,omitempty"`
	ChangedPaths    map[string]bool `json:"-"`
	Format          string          `json:"format,omitempty"`
	IncludeUntagged bool            `json:"includeUntagged,omitempty"`
}

// QueryResult is the filtered view returned by Evaluate/Index.Query.
type QueryResult struct {
	Tests    []TestScenario `json:"tests"`
	TagCloud []TagCount     `json:"tagCloud"`
	Formats  []string       `json:"formats"`
	Stats    Stats          `json:"stats"`
}
