package testscenarios

import (
	"strings"
)

// RipSideParser parses the ripSide // >, //#, //## and // - convention.
type RipSideParser struct{}

// NewRipSideParser creates a parser for the ripSide documentation format.
func NewRipSideParser() *RipSideParser {
	return &RipSideParser{}
}

// Name implements DocFormatParser.
func (p *RipSideParser) Name() string {
	return "ripside"
}

func appendUniqueFeature(dst []string, tag string) []string {
	tag = strings.TrimSpace(tag)
	if tag == "" {
		return dst
	}
	for _, existing := range dst {
		if strings.EqualFold(existing, tag) {
			return dst
		}
	}
	return append(dst, tag)
}

// parseRipSideFeatureLine parses "// > Tag1, Tag2" style lines.
func parseRipSideFeatureLine(body string) []string {
	trimmed := strings.TrimLeft(body, " \t")
	if !strings.HasPrefix(trimmed, ">") {
		return nil
	}
	rest := trimmed[1:]
	parts := strings.Split(rest, ",")
	var features []string
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part != "" {
			features = append(features, part)
		}
	}
	return features
}

// ParseCodeunitHeader implements DocFormatParser.
func (p *RipSideParser) ParseCodeunitHeader(comments []CommentLine) ([]string, bool) {
	var features []string
	for _, c := range comments {
		for _, f := range parseRipSideFeatureLine(c.Body) {
			features = appendUniqueFeature(features, f)
		}
	}
	return features, len(features) > 0
}

func isRipSideScenarioHeader(body string) (rest string, ok bool) {
	trimmed := strings.TrimLeft(body, " \t")
	if !strings.HasPrefix(trimmed, "#") {
		return "", false
	}
	if strings.HasPrefix(trimmed, "##") {
		return "", false
	}
	return strings.TrimSpace(trimmed[1:]), true
}

func isRipSideGWTHeader(body string) (kind, text string, ok bool) {
	trimmed := strings.TrimLeft(body, " \t")
	if !strings.HasPrefix(trimmed, "##") {
		return "", "", false
	}
	rest := strings.TrimSpace(trimmed[2:])
	for _, kw := range []string{"GIVEN", "WHEN", "THEN"} {
		if len(rest) < len(kw) || !strings.EqualFold(rest[:len(kw)], kw) {
			continue
		}
		if len(rest) > len(kw) {
			next := rest[len(kw)]
			if (next >= 'A' && next <= 'Z') || (next >= 'a' && next <= 'z') || (next >= '0' && next <= '9') || next == '_' {
				continue
			}
		}
		tail := strings.TrimLeft(rest[len(kw):], " \t")
		if strings.HasPrefix(tail, "-") {
			tail = tail[1:]
			// Remove only the single separating space; keep alignment spaces.
			if strings.HasPrefix(tail, " ") {
				tail = tail[1:]
			}
			tail = strings.TrimRight(tail, " \t")
		} else {
			tail = strings.TrimSpace(tail)
		}
		return kw, tail, true
	}
	return "", "", false
}

func parseRipSideStep(body string) (text string, ok bool) {
	trimmed := strings.TrimLeft(body, " \t")
	if !strings.HasPrefix(trimmed, "-") {
		return "", false
	}
	text = trimmed[1:]
	// Remove only the single separating space; keep any alignment spaces.
	if strings.HasPrefix(text, " ") {
		text = text[1:]
	}
	return text, true
}

// ParseTest implements DocFormatParser.
func (p *RipSideParser) ParseTest(comments []CommentLine) ParsedDoc {
	doc := ParsedDoc{Format: p.Name()}
	var blocks []GWTBlock
	var active = -1

	for _, c := range comments {
		if fs := parseRipSideFeatureLine(c.Body); len(fs) > 0 {
			for _, f := range fs {
				doc.Features = appendUniqueFeature(doc.Features, f)
			}
			continue
		}
		if rest, ok := isRipSideScenarioHeader(c.Body); ok {
			doc.ScenarioID, doc.ScenarioTitle = splitRipSideScenario(rest)
			doc.ScenarioLine = c.Line
			continue
		}
		if kind, text, ok := isRipSideGWTHeader(c.Body); ok {
			block := GWTBlock{Kind: kind, Line: c.Line}
			if text != "" {
				block.Steps = append(block.Steps, Step{Text: text, Line: c.Line})
			}
			blocks = append(blocks, block)
			active = len(blocks) - 1
			continue
		}
		if stepText, ok := parseRipSideStep(c.Body); ok {
			if active >= 0 {
				blocks[active].Steps = append(blocks[active].Steps, Step{Text: stepText, Line: c.Line})
			}
			continue
		}
		// Ordinary comments are ignored and do not break the active GWT block.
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

func splitRipSideScenario(rest string) (id, title string) {
	rest = strings.TrimSpace(rest)
	if strings.HasPrefix(rest, "[") {
		if end := strings.IndexByte(rest, ']'); end >= 0 {
			id = strings.TrimSpace(rest[1:end])
			title = strings.TrimSpace(rest[end+1:])
			return id, title
		}
	}
	return "", rest
}
