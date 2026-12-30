package testscenarios

import (
	"reflect"
	"strings"
	"testing"
)

func cl(line int, body string) CommentLine {
	return CommentLine{Line: line, Raw: "//" + body, Body: body}
}

func TestRipSideParserHeaderFeatures(t *testing.T) {
	p := NewRipSideParser()
	if p.Name() != "ripside" {
		t.Fatalf("Name() = %q, want ripside", p.Name())
	}
	comments := []CommentLine{
		cl(1, " > Tag1, Tag2"),
		cl(2, ">Tag3"),
		cl(3, "   >  tag2 , , Tag4 ,"),
		cl(4, " ordinary comment"),
		cl(5, " > "),
	}
	features, matched := p.ParseCodeunitHeader(comments)
	if !matched {
		t.Fatal("ParseCodeunitHeader matched = false, want true")
	}
	want := []string{"Tag1", "Tag2", "Tag3", "Tag4"}
	if !reflect.DeepEqual(features, want) {
		t.Fatalf("features = %#v, want %#v", features, want)
	}
	if fs, ok := p.ParseCodeunitHeader([]CommentLine{cl(1, " ordinary")}); ok || fs != nil {
		t.Fatalf("ordinary comments matched = %v, features = %#v", ok, fs)
	}
}

func TestRipSideParserScenarioAndGWT(t *testing.T) {
	p := NewRipSideParser()
	comments := []CommentLine{
		cl(10, " > Base Calendar"),
		cl(11, "# [363069] Verify that External Doc No. is transferred"),
		cl(12, "## GIVEN - Invoice customer ('External Document No.' non-empty)."),
		cl(13, " - Create Cash Receipt Journal Line for the customer."),
		cl(14, " Lazy Setup."),
		cl(15, " -    / \\"),
		cl(16, "## WHEN - Set 'Applies-to Doc. No.' manually"),
		cl(17, " - Post the receipt"),
		cl(18, "## then - transferred"),
		cl(19, "- Next step"),
		cl(20, "## WHEN without dash"),
		cl(21, " - Again"),
		cl(22, "## THEN - final"),
		cl(23, "## GIVEN"),
		cl(24, " - after bare given"),
	}
	doc := p.ParseTest(comments)
	if !doc.Matched || doc.Format != "ripside" {
		t.Fatalf("doc = %#v, want matched ripside", doc)
	}
	if doc.ScenarioID != "363069" {
		t.Errorf("ScenarioID = %q, want 363069", doc.ScenarioID)
	}
	if doc.ScenarioTitle != "Verify that External Doc No. is transferred" {
		t.Errorf("ScenarioTitle = %q", doc.ScenarioTitle)
	}
	if doc.ScenarioLine != 11 {
		t.Errorf("ScenarioLine = %d, want 11", doc.ScenarioLine)
	}
	if !reflect.DeepEqual(doc.Features, []string{"Base Calendar"}) {
		t.Errorf("Features = %#v", doc.Features)
	}
	if len(doc.Blocks) != 6 {
		t.Fatalf("len(Blocks) = %d, want 6: %#v", len(doc.Blocks), doc.Blocks)
	}
	wantBlocks := []GWTBlock{
		{Kind: "GIVEN", Line: 12, Steps: []Step{
			{Text: "Invoice customer ('External Document No.' non-empty).", Line: 12},
			{Text: "Create Cash Receipt Journal Line for the customer.", Line: 13},
			{Text: "   / \\", Line: 15},
		}},
		{Kind: "WHEN", Line: 16, Steps: []Step{
			{Text: "Set 'Applies-to Doc. No.' manually", Line: 16},
			{Text: "Post the receipt", Line: 17},
		}},
		{Kind: "THEN", Line: 18, Steps: []Step{
			{Text: "transferred", Line: 18},
			{Text: "Next step", Line: 19},
		}},
		{Kind: "WHEN", Line: 20, Steps: []Step{
			{Text: "without dash", Line: 20},
			{Text: "Again", Line: 21},
		}},
		{Kind: "THEN", Line: 22, Steps: []Step{{Text: "final", Line: 22}}},
		{Kind: "GIVEN", Line: 23, Steps: []Step{{Text: "after bare given", Line: 24}}},
	}
	if !reflect.DeepEqual(doc.Blocks, wantBlocks) {
		t.Fatalf("Blocks =\n%#v\nwant\n%#v", doc.Blocks, wantBlocks)
	}
}

func TestRipSideParserWithoutScenarioIDAndNoFalseHeaders(t *testing.T) {
	p := NewRipSideParser()
	comments := []CommentLine{
		cl(2, "# Verify without ID"),
		cl(3, "## WHEN - do something"),
	}
	doc := p.ParseTest(comments)
	if !doc.Matched {
		t.Fatal("doc not matched")
	}
	if doc.ScenarioID != "" || doc.ScenarioTitle != "Verify without ID" || doc.ScenarioLine != 2 {
		t.Fatalf("scenario = %q/%q/%d", doc.ScenarioID, doc.ScenarioTitle, doc.ScenarioLine)
	}
	if len(doc.Features) != 0 {
		t.Fatalf("Features = %#v, want none", doc.Features)
	}
	if len(doc.Blocks) != 1 || doc.Blocks[0].Kind != "WHEN" {
		t.Fatalf("Blocks = %#v", doc.Blocks)
	}

	// A step without an active block is ignored and does not mark the test documented.
	if doc := p.ParseTest([]CommentLine{cl(1, " - orphan step"), cl(2, " Setup.")}); doc.Matched || doc.Format != "" {
		t.Fatalf("orphan step doc = %#v, want unmatched", doc)
	}
}

func TestMicrosoftATDDParserFeatures(t *testing.T) {
	p := NewMicrosoftATDDParser()
	if p.Name() != "microsoft-atdd" {
		t.Fatalf("Name() = %q, want microsoft-atdd", p.Name())
	}
	comments := []CommentLine{
		cl(1, " [FEATURE] [Application] [Cash Receipt]"),
		cl(2, " [features] [sales]"),
		cl(3, " [FEATURE] Plain Tag"),
		cl(4, " [Feature] [Application] [Order]"),
		cl(5, " [SCENARIO 1] ignored"),
	}
	features, matched := p.ParseCodeunitHeader(comments)
	if !matched {
		t.Fatal("ParseCodeunitHeader matched=false")
	}
	want := []string{"Application", "Cash Receipt", "sales", "Plain Tag", "Order"}
	if !reflect.DeepEqual(features, want) {
		t.Fatalf("features = %#v, want %#v", features, want)
	}
}

func TestMicrosoftATDDParserScenarios(t *testing.T) {
	p := NewMicrosoftATDDParser()
	cases := []struct {
		name     string
		comments []CommentLine
		id       string
		title    string
		line     int
	}{
		{
			name:     "numeric id",
			comments: []CommentLine{cl(5, " [SCENARIO 118226] Cash receipt posting")},
			id:       "118226",
			title:    "Cash receipt posting",
			line:     5,
		},
		{
			name:     "TFS id",
			comments: []CommentLine{cl(6, " [SCENARIO TFS=124828.1] Title with TFS")},
			id:       "TFS=124828.1",
			title:    "Title with TFS",
			line:     6,
		},
		{
			name:     "dotted id",
			comments: []CommentLine{cl(7, " [SCENARIO 360624.1] Dotted")},
			id:       "360624.1",
			title:    "Dotted",
			line:     7,
		},
		{
			name:     "alphanumeric id",
			comments: []CommentLine{cl(8, " [SCENARIO 4a] Alpha")},
			id:       "4a",
			title:    "Alpha",
			line:     8,
		},
		{
			name:     "without id",
			comments: []CommentLine{cl(9, " [SCENARIO] No id title")},
			id:       "",
			title:    "No id title",
			line:     9,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc := p.ParseTest(tc.comments)
			if !doc.Matched || doc.Format != "microsoft-atdd" {
				t.Fatalf("doc = %#v", doc)
			}
			if doc.ScenarioID != tc.id || doc.ScenarioTitle != tc.title || doc.ScenarioLine != tc.line {
				t.Fatalf("scenario = (%q,%q,%d), want (%q,%q,%d)", doc.ScenarioID, doc.ScenarioTitle, doc.ScenarioLine, tc.id, tc.title, tc.line)
			}
		})
	}
}

func TestMicrosoftATDDParserGWTBlocksAndContinuation(t *testing.T) {
	p := NewMicrosoftATDDParser()
	comments := []CommentLine{
		cl(10, " [SCENARIO 123] Main title"),
		cl(11, " continued title line"),
		cl(13, " skipped after gap"),
		cl(20, " [GIVEN]   / \\"),
		cl(21, " diagram continuation"),
		cl(23, " gap continuation ignored"),
		cl(24, " [GIVEN] second given step"),
		cl(25, " Setup."),
		cl(26, " ignored after setup"),
		cl(30, " [when] trigger"),
		cl(31, " [WHEN] second when"),
		cl(40, " [THEN] outcome"),
		cl(41, " Exercise."),
		cl(42, " [THEN] second outcome"),
		cl(50, " [WHEN] renewed when"),
		cl(51, " [THEN] renewed then"),
	}
	doc := p.ParseTest(comments)
	if !doc.Matched {
		t.Fatal("doc not matched")
	}
	if doc.ScenarioID != "123" {
		t.Errorf("ScenarioID = %q, want 123", doc.ScenarioID)
	}
	if doc.ScenarioTitle != "Main title continued title line" {
		t.Errorf("ScenarioTitle = %q", doc.ScenarioTitle)
	}
	if doc.ScenarioLine != 10 {
		t.Errorf("ScenarioLine = %d, want 10", doc.ScenarioLine)
	}
	want := []GWTBlock{
		{Kind: "GIVEN", Line: 20, Steps: []Step{
			{Text: "  / \\", Line: 20},
			{Text: "diagram continuation", Line: 21},
			{Text: "second given step", Line: 24},
		}},
		{Kind: "WHEN", Line: 30, Steps: []Step{
			{Text: "trigger", Line: 30},
			{Text: "second when", Line: 31},
		}},
		{Kind: "THEN", Line: 40, Steps: []Step{
			{Text: "outcome", Line: 40},
			{Text: "second outcome", Line: 42},
		}},
		{Kind: "WHEN", Line: 50, Steps: []Step{{Text: "renewed when", Line: 50}}},
		{Kind: "THEN", Line: 51, Steps: []Step{{Text: "renewed then", Line: 51}}},
	}
	if !reflect.DeepEqual(doc.Blocks, want) {
		t.Fatalf("Blocks =\n%#v\nwant\n%#v", doc.Blocks, want)
	}
}

func TestATDDExcludedContinuationMarkers(t *testing.T) {
	for _, marker := range []string{"Setup.", "Exercise.", "Verify", "Tear Down", "[FEATURE] [X]"} {
		p := NewMicrosoftATDDParser()
		doc := p.ParseTest([]CommentLine{
			cl(2, " [GIVEN] first"),
			cl(3, " "+marker),
		})
		if len(doc.Blocks) != 1 || len(doc.Blocks[0].Steps) != 1 {
			t.Fatalf("marker %q was treated as continuation: %#v", marker, doc.Blocks)
		}
		if len(doc.Features) != 1 || doc.Features[0] != "X" {
			if marker == "[FEATURE] [X]" {
				t.Fatalf("feature marker parsed wrong: %#v", doc)
			}
			if len(doc.Features) != 0 {
				t.Fatalf("marker %q parsed as feature: %#v", marker, doc)
			}
		}
		if marker != "[FEATURE] [X]" && doc.ScenarioID != "" {
			t.Fatalf("marker %q parsed as scenario: %#v", marker, doc)
		}
	}
	// A new scenario tag is not a continuation line either.
	p := NewMicrosoftATDDParser()
	doc := p.ParseTest([]CommentLine{
		cl(2, " [GIVEN] first"),
		cl(3, " [SCENARIO 2] Other"),
	})
	if len(doc.Blocks) != 1 || len(doc.Blocks[0].Steps) != 1 || doc.ScenarioID != "2" || doc.ScenarioTitle != "Other" {
		t.Fatalf("new scenario tag handling = %#v", doc)
	}
	// A continuation starting with "Verify that" is prose, not the Verify marker.
	doc = p.ParseTest([]CommentLine{
		cl(2, " [SCENARIO 3] Base"),
		cl(3, " Verify that continuation stays in the title"),
	})
	if doc.ScenarioTitle != "Base Verify that continuation stays in the title" {
		t.Fatalf("Verify continuation title = %q", doc.ScenarioTitle)
	}
}

type customTestParser struct{}

func (customTestParser) Name() string { return "custom" }

func (customTestParser) ParseCodeunitHeader(comments []CommentLine) ([]string, bool) {
	var out []string
	for _, c := range comments {
		body := strings.TrimSpace(c.Body)
		if strings.HasPrefix(strings.ToLower(body), "@tag:") {
			for _, part := range strings.Split(body[len("@tag:"):], ",") {
				part = strings.TrimSpace(part)
				if part != "" {
					out = appendUniqueFeature(out, part)
				}
			}
		}
	}
	return out, len(out) > 0
}

func (customTestParser) ParseTest(comments []CommentLine) ParsedDoc {
	doc := ParsedDoc{Format: "custom"}
	var blocks []GWTBlock
	cur := -1
	for _, c := range comments {
		body := strings.TrimSpace(c.Body)
		lower := strings.ToLower(body)
		switch {
		case strings.HasPrefix(lower, "@tag:"):
			for _, part := range strings.Split(body[len("@tag:"):], ",") {
				if part = strings.TrimSpace(part); part != "" {
					doc.Features = appendUniqueFeature(doc.Features, part)
				}
			}
		case strings.HasPrefix(lower, "@case:"):
			rest := strings.TrimSpace(body[len("@case:"):])
			doc.ScenarioLine = c.Line
			if idx := strings.IndexByte(rest, ' '); idx > 0 {
				doc.ScenarioID = rest[:idx]
				doc.ScenarioTitle = strings.TrimSpace(rest[idx+1:])
			} else {
				doc.ScenarioTitle = rest
			}
		case strings.HasPrefix(lower, "@step:"):
			text := strings.TrimSpace(body[len("@step:"):])
			blocks = append(blocks, GWTBlock{Kind: "GIVEN", Line: c.Line, Steps: []Step{{Text: text, Line: c.Line}}})
			cur = len(blocks) - 1
		}
	}
	_ = cur
	if len(blocks) > 0 {
		doc.Blocks = blocks
	}
	doc.Matched = len(doc.Features) > 0 || doc.ScenarioLine > 0 || len(doc.Blocks) > 0
	if !doc.Matched {
		return ParsedDoc{}
	}
	return doc
}

func TestRegistryOrderReplacementAndCustomParser(t *testing.T) {
	reg := DefaultRegistry()
	if got, want := reg.Formats(), []string{"ripside", "microsoft-atdd"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Formats() = %#v, want %#v", got, want)
	}

	// Registering nil is ignored.
	reg.Register(nil)
	if got := reg.Formats(); len(got) != 2 {
		t.Fatalf("Formats() after nil = %#v", got)
	}

	// Replacing a parser keeps its order.
	type replacementParser struct{ *RipSideParser }
	replacement := replacementParser{NewRipSideParser()}
	reg.Register(namedParser{name: "ripside", inner: replacement})
	if got, want := reg.Formats(), []string{"ripside", "microsoft-atdd"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Formats() after replace = %#v, want %#v", got, want)
	}

	reg.Register(customTestParser{})
	if got, want := reg.Formats(), []string{"ripside", "microsoft-atdd", "custom"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Formats() after custom = %#v, want %#v", got, want)
	}

	format, features, matched := reg.ParseCodeunitHeader([]CommentLine{cl(1, " @tag: Alpha, Beta")})
	if !matched || format != "custom" || !reflect.DeepEqual(features, []string{"Alpha", "Beta"}) {
		t.Fatalf("custom header = (%q,%#v,%v)", format, features, matched)
	}
	doc := reg.ParseTest([]CommentLine{cl(2, " @case: C-1 Custom scenario"), cl(3, " @step: Do it")})
	if !doc.Matched || doc.Format != "custom" || doc.ScenarioID != "C-1" || doc.ScenarioTitle != "Custom scenario" {
		t.Fatalf("custom doc = %#v", doc)
	}
	if len(doc.Blocks) != 1 || doc.Blocks[0].Steps[0].Text != "Do it" {
		t.Fatalf("custom blocks = %#v", doc.Blocks)
	}

	// First matching parser wins (ripside before atdd).
	if doc := reg.ParseTest([]CommentLine{cl(1, " > Sales"), cl(2, " [SCENARIO 7] ATDD")}); doc.Format != "ripside" {
		t.Fatalf("first matching parser = %q, want ripside", doc.Format)
	}
}

type namedParser struct {
	name  string
	inner DocFormatParser
}

func (p namedParser) Name() string { return p.name }
func (p namedParser) ParseCodeunitHeader(c []CommentLine) ([]string, bool) {
	return p.inner.ParseCodeunitHeader(c)
}
func (p namedParser) ParseTest(c []CommentLine) ParsedDoc { return p.inner.ParseTest(c) }
