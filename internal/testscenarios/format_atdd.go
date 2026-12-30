package testscenarios

import (
	"strings"
)

// MicrosoftATDDParser parses the standard NAV 2017 Test Toolkit
// [FEATURE], [SCENARIO], [GIVEN], [WHEN], [THEN] comment convention.
type MicrosoftATDDParser struct{}

// NewMicrosoftATDDParser creates a parser for the Microsoft ATDD format.
func NewMicrosoftATDDParser() *MicrosoftATDDParser {
	return &MicrosoftATDDParser{}
}

// Name implements DocFormatParser.
func (p *MicrosoftATDDParser) Name() string {
	return "microsoft-atdd"
}

func parseATDDFeatureLine(body string) ([]string, bool) {
	trimmed := strings.TrimSpace(body)
	upper := strings.ToUpper(trimmed)
	var rest string
	switch {
	case strings.HasPrefix(upper, "[FEATURE]"):
		rest = trimmed[len("[FEATURE]"):]
	case strings.HasPrefix(upper, "[FEATURES]"):
		rest = trimmed[len("[FEATURES]"):]
	default:
		return nil, false
	}
	rest = strings.TrimSpace(rest)
	if rest == "" {
		return nil, false
	}
	var features []string
	if strings.HasPrefix(rest, "[") {
		for i := 0; i < len(rest); {
			for i < len(rest) && rest[i] != '[' {
				i++
			}
			if i >= len(rest) {
				break
			}
			end := strings.IndexByte(rest[i+1:], ']')
			if end < 0 {
				break
			}
			tag := strings.TrimSpace(rest[i+1 : i+1+end])
			if tag != "" {
				features = append(features, tag)
			}
			i = i + 1 + end + 1
		}
	}
	if len(features) == 0 {
		features = append(features, rest)
	}
	return features, len(features) > 0
}

// ParseCodeunitHeader implements DocFormatParser.
func (p *MicrosoftATDDParser) ParseCodeunitHeader(comments []CommentLine) ([]string, bool) {
	var features []string
	for _, c := range comments {
		fs, ok := parseATDDFeatureLine(c.Body)
		if !ok {
			continue
		}
		for _, f := range fs {
			features = appendUniqueFeature(features, f)
		}
	}
	return features, len(features) > 0
}

// parseATDDScenario parses "[SCENARIO ...] Title".
func parseATDDScenario(body string) (id, title string, ok bool) {
	trimmed := strings.TrimSpace(body)
	upper := strings.ToUpper(trimmed)
	if !strings.HasPrefix(upper, "[SCENARIO") {
		return "", "", false
	}
	after := trimmed[len("[SCENARIO"):]
	if len(after) > 0 && after[0] != ']' && after[0] != ' ' && after[0] != '\t' {
		return "", "", false
	}
	end := strings.IndexByte(trimmed, ']')
	if end < 0 {
		return "", "", false
	}
	inside := strings.TrimSpace(trimmed[1:end])
	rest := inside[len("SCENARIO"):]
	id = strings.TrimSpace(rest)
	title = strings.TrimSpace(trimmed[end+1:])
	return id, title, true
}

func parseATDDGWT(body string) (kind, text string, ok bool) {
	trimmed := strings.TrimSpace(body)
	upper := strings.ToUpper(trimmed)
	for _, kw := range []string{"GIVEN", "WHEN", "THEN"} {
		prefix := "[" + kw + "]"
		if !strings.HasPrefix(upper, prefix) {
			continue
		}
		rest := trimmed[len(prefix):]
		// Remove only one separating space; keep alignment spaces for ASCII diagrams.
		if strings.HasPrefix(rest, " ") {
			rest = rest[1:]
		}
		return kw, rest, true
	}
	return "", "", false
}

func isATDDContinuationExcluded(body string) bool {
	trimmed := strings.TrimSpace(body)
	if strings.HasPrefix(trimmed, "[") {
		return true
	}
	switch strings.ToLower(trimmed) {
	case "setup.", "exercise.", "verify", "tear down":
		return true
	}
	return false
}

func atddContinuationText(body string) string {
	// Strip one separator space after //, preserving alignment spaces.
	if strings.HasPrefix(body, " ") {
		return body[1:]
	}
	return body
}

// ParseTest implements DocFormatParser.
func (p *MicrosoftATDDParser) ParseTest(comments []CommentLine) ParsedDoc {
	doc := ParsedDoc{Format: p.Name()}
	var blocks []GWTBlock
	current := -1

	const (
		contNone = iota
		contScenario
		contGWT
	)
	contMode := contNone
	lastLine := 0

	for _, c := range comments {
		if fs, ok := parseATDDFeatureLine(c.Body); ok {
			for _, f := range fs {
				doc.Features = appendUniqueFeature(doc.Features, f)
			}
			contMode = contNone
			continue
		}
		if id, title, ok := parseATDDScenario(c.Body); ok {
			doc.ScenarioID = id
			doc.ScenarioTitle = title
			doc.ScenarioLine = c.Line
			contMode = contScenario
			lastLine = c.Line
			continue
		}
		if kind, text, ok := parseATDDGWT(c.Body); ok {
			if current >= 0 && blocks[current].Kind == kind {
				if text != "" {
					blocks[current].Steps = append(blocks[current].Steps, Step{Text: text, Line: c.Line})
				}
			} else {
				block := GWTBlock{Kind: kind, Line: c.Line}
				if text != "" {
					block.Steps = append(block.Steps, Step{Text: text, Line: c.Line})
				}
				blocks = append(blocks, block)
				current = len(blocks) - 1
			}
			contMode = contGWT
			lastLine = c.Line
			continue
		}
		// Immediate continuation line handling.
		if contMode != contNone && c.Line == lastLine+1 && !isATDDContinuationExcluded(c.Body) {
			text := atddContinuationText(c.Body)
			switch contMode {
			case contScenario:
				if trimmed := strings.TrimSpace(text); trimmed != "" {
					if doc.ScenarioTitle == "" {
						doc.ScenarioTitle = trimmed
					} else {
						doc.ScenarioTitle += " " + trimmed
					}
				}
			case contGWT:
				if current >= 0 {
					blocks[current].Steps = append(blocks[current].Steps, Step{Text: text, Line: c.Line})
				}
			}
			lastLine = c.Line
			continue
		}
		// Any other comment breaks continuation mode but is otherwise ignored.
		contMode = contNone
	}

	if len(blocks) > 0 {
		doc.Blocks = blocks
	}
	doc.Matched = len(doc.Features) > 0 || doc.ScenarioLine > 0 || len(doc.Blocks) > 0
	if !doc.Matched {
		return ParsedDoc{}
	}
	return doc
}
