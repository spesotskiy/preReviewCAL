package testscenarios

import (
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
)

func normalizeMatchPath(p string) string {
	if p == "" {
		return ""
	}
	p = filepath.ToSlash(filepath.Clean(p))
	if runtime.GOOS == "windows" {
		p = strings.ToLower(p)
	}
	return p
}

func buildChangedSet(paths map[string]bool) map[string]bool {
	if len(paths) == 0 {
		return nil
	}
	out := make(map[string]bool, len(paths))
	for p, changed := range paths {
		if !changed {
			continue
		}
		if key := normalizeMatchPath(p); key != "" {
			out[key] = true
		}
	}
	return out
}

func testChanged(t TestScenario, changedSet map[string]bool) bool {
	if len(changedSet) == 0 {
		return false
	}
	if key := normalizeMatchPath(t.Path); key != "" && changedSet[key] {
		return true
	}
	if key := normalizeMatchPath(t.AbsPath); key != "" && changedSet[key] {
		return true
	}
	return false
}

func dedupSelectedTags(tags []string) []string {
	var out []string
	seen := make(map[string]bool, len(tags))
	for _, raw := range tags {
		tag := strings.TrimSpace(raw)
		if tag == "" {
			continue
		}
		key := strings.ToLower(tag)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, tag)
	}
	return out
}

func hasTagCaseInsensitive(features []string, want string) bool {
	for _, f := range features {
		if strings.EqualFold(f, want) {
			return true
		}
	}
	return false
}

func matchesTextQuery(t TestScenario, words []string) bool {
	if !t.Documented {
		return false
	}
	fields := make([]string, 0, 6+len(t.Features)+len(t.Blocks)*2)
	fields = append(fields,
		strings.ToLower(t.ScenarioID),
		strings.ToLower(t.ScenarioTitle),
		strings.ToLower(t.CodeunitName),
		strings.ToLower(t.MethodName),
		strconv.Itoa(t.CodeunitID),
	)
	for _, f := range t.Features {
		fields = append(fields, strings.ToLower(f))
	}
	for _, b := range t.Blocks {
		for _, s := range b.Steps {
			fields = append(fields, strings.ToLower(s.Text))
		}
	}
	for _, word := range words {
		found := false
		for _, field := range fields {
			if strings.Contains(field, word) {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func sortScenarios(tests []TestScenario) {
	sort.SliceStable(tests, func(i, j int) bool {
		if tests[i].CodeunitID != tests[j].CodeunitID {
			return tests[i].CodeunitID < tests[j].CodeunitID
		}
		if tests[i].MethodLine != tests[j].MethodLine {
			return tests[i].MethodLine < tests[j].MethodLine
		}
		if tests[i].MethodName != tests[j].MethodName {
			return tests[i].MethodName < tests[j].MethodName
		}
		return tests[i].Path < tests[j].Path
	})
}

// Evaluate filters scenarios and computes the tag facet cloud and stats.
func Evaluate(allTests []TestScenario, registeredFormats []string, q Query) (QueryResult, error) {
	idFilter, err := ParseIDFilter(q.CodeunitFilter)
	if err != nil {
		return QueryResult{}, err
	}

	changedSet := buildChangedSet(q.ChangedPaths)
	selectedTags := dedupSelectedTags(q.SelectedTags)
	hasSelected := len(selectedTags) > 0
	hasID := idFilter != nil
	hasText := strings.TrimSpace(q.TextQuery) != ""
	hasFormat := q.Format != ""
	hasChanged := q.ChangedOnly
	anyFilter := hasSelected || hasID || hasText || hasFormat || hasChanged

	var textWords []string
	if hasText {
		for _, w := range strings.Fields(strings.ToLower(q.TextQuery)) {
			if w != "" {
				textWords = append(textWords, w)
			}
		}
	}

	result := QueryResult{
		Tests:    make([]TestScenario, 0),
		TagCloud: make([]TagCount, 0),
		Formats:  append([]string(nil), registeredFormats...),
	}

	var changedCount int
	matched := make([]TestScenario, 0, len(allTests))
	codeunitIDs := make(map[int]bool)

	for _, orig := range allTests {
		t := orig
		t.ChangedInBranch = testChanged(t, changedSet)

		result.Stats.TotalTests++
		codeunitIDs[t.CodeunitID] = true
		if len(t.Features) > 0 {
			result.Stats.TaggedTests++
		}
		if t.Documented {
			result.Stats.DocumentedTests++
		} else {
			result.Stats.UntaggedTests++
		}
		if t.ChangedInBranch {
			changedCount++
		}

		if !anyFilter {
			if !t.Documented && !q.IncludeUntagged {
				continue
			}
			matched = append(matched, t)
			continue
		}
		if hasChanged && !t.ChangedInBranch {
			continue
		}
		if hasID && !idFilter.Matches(t.CodeunitID) {
			continue
		}
		if hasFormat && !strings.EqualFold(t.Format, q.Format) {
			continue
		}
		if hasSelected {
			if !t.Documented {
				continue
			}
			ok := true
			for _, tag := range selectedTags {
				if !hasTagCaseInsensitive(t.Features, tag) {
					ok = false
					break
				}
			}
			if !ok {
				continue
			}
		}
		if hasText && !matchesTextQuery(t, textWords) {
			continue
		}
		matched = append(matched, t)
	}

	sortScenarios(matched)
	result.Tests = matched
	result.Stats.TotalCodeunits = len(codeunitIDs)
	result.Stats.MatchedTests = len(matched)
	result.Stats.ChangedTests = changedCount

	// Recompute the tag cloud strictly over the matched subset.
	counts := make(map[string]int)
	display := make(map[string]string)
	for _, t := range matched {
		seenInTest := make(map[string]bool, len(t.Features))
		for _, f := range t.Features {
			key := strings.ToLower(strings.TrimSpace(f))
			if key == "" || seenInTest[key] {
				continue
			}
			seenInTest[key] = true
			counts[key]++
			if _, ok := display[key]; !ok {
				display[key] = strings.TrimSpace(f)
			}
		}
	}
	selectedKeys := make(map[string]bool, len(selectedTags))
	for _, tag := range selectedTags {
		key := strings.ToLower(tag)
		selectedKeys[key] = true
		if _, ok := display[key]; !ok {
			display[key] = tag
		}
	}
	for key, count := range counts {
		label := display[key]
		result.TagCloud = append(result.TagCloud, TagCount{
			Tag:      label,
			Count:    count,
			Selected: selectedKeys[key],
		})
	}
	for key := range selectedKeys {
		if _, ok := counts[key]; !ok {
			result.TagCloud = append(result.TagCloud, TagCount{
				Tag:      display[key],
				Count:    0,
				Selected: true,
			})
		}
	}
	sort.Slice(result.TagCloud, func(i, j int) bool {
		if result.TagCloud[i].Count != result.TagCloud[j].Count {
			return result.TagCloud[i].Count > result.TagCloud[j].Count
		}
		return strings.ToLower(result.TagCloud[i].Tag) < strings.ToLower(result.TagCloud[j].Tag)
	})

	return result, nil
}
