package objectfile

import (
	"strconv"
	"strings"
)

// XMLportElementDecl describes one XMLport ELEMENTS node that is visible as a
// variable in C/AL code.
type XMLportElementDecl struct {
	Name       string
	SourceType string
	TableID    int
}

// PageControlDecl describes one top-level Page control with a Name property.
type PageControlDecl struct {
	Name        string
	ControlType string
	PagePartID  int
}

// ExtractXMLportElements returns the XMLport element variables declared in the
// ELEMENTS section. It is nil-safe and does not modify obj.
func ExtractXMLportElements(obj *ObjectFile) []XMLportElementDecl {
	body, ok := precompileSectionBody(obj, "ELEMENTS")
	if !ok {
		return nil
	}
	masked := maskPrecompileTriggers(body)

	var out []XMLportElementDecl
	seen := make(map[string]bool)
	for _, entry := range extractTopLevelBraceEntrySpans(masked) {
		parts := splitEntryPartSpans(entry.body)
		if len(parts) < 5 {
			continue
		}
		nodeName := cleanPrecompileName(parts[2].text)
		sourceType := canonicalXMLportSourceType(parts[4].text)

		var variableName string
		var tableID int
		for pi := 5; pi < len(parts); pi++ {
			key, val, ok := parsePrecompileProperty(parts[pi].text)
			if !ok {
				continue
			}
			switch {
			case strings.EqualFold(key, "VariableName"):
				if variableName == "" {
					variableName = cleanPrecompileName(val)
				}
			case strings.EqualFold(key, "SourceTable") && strings.EqualFold(sourceType, "Table"):
				if tableID == 0 {
					tableID = parsePrecompileObjectRef(val, "Table")
				}
			}
		}

		if variableName == "" {
			if strings.EqualFold(sourceType, "Text") || strings.EqualFold(sourceType, "Table") {
				variableName = nodeName
			}
		}
		if variableName == "" {
			continue
		}

		dedupKey := strings.ToLower(variableName)
		if seen[dedupKey] {
			continue
		}
		seen[dedupKey] = true
		out = append(out, XMLportElementDecl{
			Name:       variableName,
			SourceType: sourceType,
			TableID:    tableID,
		})
	}
	return out
}

// ExtractReportLabels returns the canonical label names declared in the LABELS
// section, without duplicate names. It is nil-safe and does not modify obj.
func ExtractReportLabels(obj *ObjectFile) []string {
	body, ok := precompileSectionBody(obj, "LABELS")
	if !ok {
		return nil
	}
	masked := maskPrecompileTriggers(body)

	var out []string
	seen := make(map[string]bool)
	for _, entry := range extractTopLevelBraceEntrySpans(masked) {
		parts := splitEntryPartSpans(entry.body)
		if len(parts) < 2 {
			continue
		}
		if _, err := strconv.Atoi(strings.TrimSpace(parts[0].text)); err != nil {
			continue
		}
		name := cleanPrecompileName(parts[1].text)
		if name == "" {
			continue
		}
		dedupKey := strings.ToLower(name)
		if seen[dedupKey] {
			continue
		}
		seen[dedupKey] = true
		out = append(out, name)
	}
	return out
}

// ExtractPageControls returns the top-level Page controls that declare a Name
// property. Nested ACTIONS blocks and REQUESTPAGE controls are ignored. It is
// nil-safe and does not modify obj.
func ExtractPageControls(obj *ObjectFile) []PageControlDecl {
	body, ok := precompileSectionBody(obj, "CONTROLS")
	if !ok {
		return nil
	}
	masked := maskPrecompileTriggers(body)
	masked = maskPrecompileActionBlocks(masked)

	var out []PageControlDecl
	for _, entry := range extractTopLevelBraceEntrySpans(masked) {
		parts := splitEntryPartSpans(entry.body)
		if len(parts) < 4 {
			continue
		}
		if _, err := strconv.Atoi(strings.TrimSpace(parts[0].text)); err != nil {
			continue
		}
		controlType := strings.TrimSpace(parts[2].text)

		var name string
		var pagePartID int
		for pi := 3; pi < len(parts); pi++ {
			key, val, ok := parsePrecompileProperty(parts[pi].text)
			if !ok {
				continue
			}
			switch {
			case strings.EqualFold(key, "Name"):
				if name == "" {
					name = cleanPrecompileName(val)
				}
			case strings.EqualFold(key, "PagePartID"):
				if pagePartID == 0 {
					pagePartID = parsePrecompileObjectRef(val, "Page")
				}
			}
		}
		if name == "" {
			continue
		}
		out = append(out, PageControlDecl{
			Name:        name,
			ControlType: controlType,
			PagePartID:  pagePartID,
		})
	}
	return out
}

// ExtractLocalProcNames returns the lowercased names of all LOCAL non-EVENT
// procedures declared in the CODE section. It is nil-safe and does not modify
// obj.
func ExtractLocalProcNames(obj *ObjectFile) map[string]bool {
	if obj == nil {
		return nil
	}
	cs := obj.CodeSection()
	if cs == nil {
		return nil
	}
	var out map[string]bool
	for _, proc := range cs.Procedures {
		if proc == nil || !proc.IsLocal || proc.IsEvent || proc.Name == "" {
			continue
		}
		if out == nil {
			out = make(map[string]bool)
		}
		out[strings.ToLower(proc.Name)] = true
	}
	return out
}

// ExtractEventPublishersMap returns all [Integration]/[Business] event
// publishers keyed by lowercased name, including LOCAL publishers. It is
// nil-safe, does not modify obj, and avoids calling ExtractObjectSymbols so it
// can be safely invoked from SchemaFromObject without recursion.
func ExtractEventPublishersMap(obj *ObjectFile) map[string]EventPublisherInfo {
	if obj == nil {
		return nil
	}
	cs := obj.CodeSection()
	if cs == nil || len(cs.Procedures) == 0 {
		return nil
	}
	codeBase := 0
	if obj.Code != nil {
		codeBase = obj.Code.StartOffset
	}
	var out map[string]EventPublisherInfo
	for _, proc := range cs.Procedures {
		if proc == nil || proc.Name == "" {
			continue
		}
		kind, ok := publisherKind(proc)
		if !ok {
			continue
		}
		if out == nil {
			out = make(map[string]EventPublisherInfo)
		}
		out[strings.ToLower(proc.Name)] = EventPublisherInfo{
			Name:    proc.Name,
			Kind:    kind,
			IsLocal: proc.IsLocal,
			Params:  convertParams(proc.Params),
			Line:    obj.LineOfOffset(codeBase + proc.NameStart),
		}
	}
	return out
}

func precompileSectionBody(obj *ObjectFile, sectionName string) (string, bool) {
	if obj == nil {
		return "", false
	}
	for _, sec := range obj.Sections {
		if !strings.EqualFold(sec.Name, sectionName) {
			continue
		}
		if sec.BodyStart < 0 || sec.BodyEnd > len(obj.Raw) || sec.BodyStart >= sec.BodyEnd {
			return "", true
		}
		return obj.Raw[sec.BodyStart:sec.BodyEnd], true
	}
	return "", false
}

func canonicalXMLportSourceType(raw string) string {
	s := strings.TrimSpace(raw)
	switch strings.ToLower(s) {
	case "text":
		return "Text"
	case "table":
		return "Table"
	case "field":
		return "Field"
	default:
		return s
	}
}

func cleanPrecompileName(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if unquoted, changed := unquoteDoubleQuoted(s); changed {
		return strings.TrimSpace(unquoted)
	}
	return s
}

func parsePrecompileProperty(part string) (key, val string, ok bool) {
	eq := strings.IndexByte(part, '=')
	if eq < 0 {
		return "", "", false
	}
	key = strings.TrimSpace(part[:eq])
	if key == "" {
		return "", "", false
	}
	val = strings.TrimSpace(part[eq+1:])
	return key, val, true
}

func parsePrecompileObjectRef(raw, prefix string) int {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0
	}
	if len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix) {
		s = strings.TrimSpace(s[len(prefix):])
	}
	if s == "" {
		return 0
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0
		}
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0
	}
	return n
}

func isPrecompileSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\r' || b == '\n'
}

func skipPrecompileCALString(s string, i int) int {
	i++
	for i < len(s) {
		if s[i] == '\'' {
			if i+1 < len(s) && s[i+1] == '\'' {
				i += 2
				continue
			}
			return i + 1
		}
		if s[i] == '\n' {
			return i
		}
		i++
	}
	return i
}

func skipPrecompileQuotedIdent(s string, i int) int {
	i++
	for i < len(s) {
		if s[i] == '"' {
			if i+1 < len(s) && s[i+1] == '"' {
				i += 2
				continue
			}
			return i + 1
		}
		if s[i] == '\n' {
			return i
		}
		i++
	}
	return i
}

func skipPrecompileActionBlock(s string, open int) int {
	n := len(s)
	depth := 0
	i := open
	for i < n {
		switch s[i] {
		case '\'':
			i = skipPrecompileCALString(s, i)
			continue
		case '"':
			i = skipPrecompileQuotedIdent(s, i)
			continue
		case '[':
			i = skipBracketValue(s, i)
			continue
		case '/':
			if i+1 < n && s[i+1] == '/' {
				i = nextLineEnd(s, i)
				continue
			}
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i + 1
			}
		}
		i++
	}
	return n
}

// maskPrecompileActionBlocks replaces nested "ACTIONS { ... }" blocks with
// spaces (preserving line breaks) so nested action entries are not mistaken
// for top-level Page controls.
func maskPrecompileActionBlocks(body string) string {
	n := len(body)
	if n == 0 {
		return body
	}
	var buf []byte
	i := 0
	for i < n {
		switch body[i] {
		case '\'':
			i = skipPrecompileCALString(body, i)
			continue
		case '"':
			i = skipPrecompileQuotedIdent(body, i)
			continue
		case '[':
			i = skipBracketValue(body, i)
			continue
		case '/':
			if i+1 < n && body[i+1] == '/' {
				i = nextLineEnd(body, i)
				continue
			}
		}
		if isASCIIIdentStart(body[i]) && (i == 0 || !isASCIIIdentPart(body[i-1])) {
			j := i
			for j < n && isASCIIIdentPart(body[j]) {
				j++
			}
			if strings.EqualFold(body[i:j], "ACTIONS") {
				k := j
				for k < n && isPrecompileSpace(body[k]) {
					k++
				}
				if k < n && body[k] == '{' {
					end := skipPrecompileActionBlock(body, k)
					if end > i {
						if buf == nil {
							buf = []byte(body)
						}
						for p := i; p < end; p++ {
							if buf[p] != '\n' && buf[p] != '\r' {
								buf[p] = ' '
							}
						}
					}
					i = end
					continue
				}
			}
			i = j
			continue
		}
		i++
	}
	if buf == nil {
		return body
	}
	return string(buf)
}

// maskPrecompileTriggers replaces embedded C/AL trigger bodies (On*=BEGIN/VAR)
// with spaces while preserving line breaks and the terminating semicolon that
// separates metadata properties. This keeps metadata scanners away from
// braces, semicolons, and property-like text inside trigger code.
func maskPrecompileTriggers(body string) string {
	n := len(body)
	if n == 0 {
		return body
	}
	var buf []byte
	i := 0
	for i < n {
		switch body[i] {
		case '\'':
			i = skipPrecompileCALString(body, i)
			continue
		case '"':
			i = skipPrecompileQuotedIdent(body, i)
			continue
		case '[':
			i = skipBracketValue(body, i)
			continue
		case '/':
			if i+1 < n && body[i+1] == '/' {
				i = nextLineEnd(body, i)
				continue
			}
		}
		if (body[i] == 'O' || body[i] == 'o') && (i == 0 || !isASCIIIdentPart(body[i-1])) {
			if end, ok := scanPrecompileTriggerAt(body, i); ok {
				if end > i {
					if buf == nil {
						buf = []byte(body)
					}
					for k := i; k < end; k++ {
						if buf[k] != '\n' && buf[k] != '\r' {
							buf[k] = ' '
						}
					}
				}
				i = end
				continue
			}
		}
		i++
	}
	if buf == nil {
		return body
	}
	return string(buf)
}

func scanPrecompileTriggerAt(body string, start int) (int, bool) {
	n := len(body)
	j := start
	for j < n && isASCIIIdentPart(body[j]) {
		j++
	}
	name := body[start:j]
	if len(name) < 3 || !strings.EqualFold(name[:2], "On") {
		return 0, false
	}
	k := j
	for k < n && isPrecompileSpace(body[k]) {
		k++
	}
	if k >= n || body[k] != '=' {
		return 0, false
	}
	k++
	for k < n && isPrecompileSpace(body[k]) {
		k++
	}
	if k >= n {
		return 0, false
	}
	kw, _ := peekKeyword(body, k)
	if !strings.EqualFold(kw, "BEGIN") && !strings.EqualFold(kw, "VAR") {
		return 0, false
	}
	end, hasSemi, ok := scanCALTriggerBody(body, k)
	if !ok {
		return n, true
	}
	if hasSemi && end > k {
		end--
	}
	if end <= start {
		return 0, false
	}
	return end, true
}
