package testscenarios

// PackItem is a lightweight scenario card used by the scenario launch pack.
type PackItem struct {
	CodeunitID    int      `json:"codeunitId"`
	CodeunitName  string   `json:"codeunitName"`
	MethodName    string   `json:"methodName"`
	Path          string   `json:"path"`
	MethodLine    int      `json:"methodLine"`
	ScenarioID    string   `json:"scenarioId,omitempty"`
	ScenarioTitle string   `json:"scenarioTitle,omitempty"`
	Features      []string `json:"features,omitempty"`
	Format        string   `json:"format,omitempty"`
}

// PackItemFromScenario converts a parsed scenario into a PackItem.
func PackItemFromScenario(s TestScenario) PackItem {
	return PackItem{
		CodeunitID:    s.CodeunitID,
		CodeunitName:  s.CodeunitName,
		MethodName:    s.MethodName,
		Path:          s.Path,
		MethodLine:    s.MethodLine,
		ScenarioID:    s.ScenarioID,
		ScenarioTitle: s.ScenarioTitle,
		Features:      append([]string(nil), s.Features...),
		Format:        s.Format,
	}
}

// MergePack appends scenarios that are not yet present (by canonical TestKey),
// preserving the order of existing and additions without mutating either slice.
func MergePack(existing []PackItem, additions []TestScenario) []PackItem {
	out := make([]PackItem, 0, len(existing)+len(additions))
	seen := make(map[string]bool, len(existing)+len(additions))
	for _, item := range existing {
		key := TestKey{CodeunitID: item.CodeunitID, MethodName: item.MethodName}.Canonical()
		if seen[key] {
			continue
		}
		seen[key] = true
		item.Features = append([]string(nil), item.Features...)
		out = append(out, item)
	}
	for _, s := range additions {
		key := s.Key().Canonical()
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, PackItemFromScenario(s))
	}
	return out
}

// BuildCodeunitFilter builds an ID filter expression for the pack's codeunits.
func BuildCodeunitFilter(items []PackItem) string {
	ids := make([]int, 0, len(items))
	for _, item := range items {
		ids = append(ids, item.CodeunitID)
	}
	return FormatIDFilter(ids)
}
