package finsql

import (
	"strings"
	"time"

	"prereviewcal/internal/config"
)

// PrepareForImport returns a copy of a UTF-8 NAV object text normalized to
// CRLF with the current Date, Time and Modified=Yes; injected into the
// OBJECT-PROPERTIES section. The input working text is never modified.
func PrepareForImport(text, dateFormat string, now time.Time) (string, error) {
	return PrepareForImportWithModified(text, dateFormat, now, true)
}

// PrepareForImportWithModified is PrepareForImport with an explicit Modified
// value: Modified=Yes when modified is true, Modified=No otherwise.
func PrepareForImportWithModified(text, dateFormat string, now time.Time, modified bool) (string, error) {
	layout, err := config.DateFormatToGoLayout(dateFormat)
	if err != nil {
		return "", err
	}
	dateValue := now.Format(layout)
	timeValue := now.Format("15:04:05")
	modifiedValue := "Modified=No;"
	if modified {
		modifiedValue = "Modified=Yes;"
	}

	lines := splitLogicalLines(stripBOM(text))
	openIdx, closeIdx, ok := findObjectPropertiesBlock(lines)
	if !ok {
		openIdx, closeIdx, lines = insertObjectPropertiesBlock(lines)
	}
	_ = openIdx

	// Find or insert Date, Time and Modified inside the block.
	updateOrInsert := func(prefix, newValue string, insertAfterPrefixes []string) {
		for i := openIdx + 1; i < closeIdx; i++ {
			trimmed := strings.TrimSpace(lines[i])
			if len(trimmed) >= len(prefix) && strings.EqualFold(trimmed[:len(prefix)], prefix) {
				lines[i] = leadingWhitespace(lines[i]) + newValue
				return
			}
		}
		indent := blockIndent(lines, openIdx, closeIdx)
		insertAt := openIdx + 1
		if len(insertAfterPrefixes) > 0 {
			for _, after := range insertAfterPrefixes {
				for i := openIdx + 1; i < closeIdx; i++ {
					trimmed := strings.TrimSpace(lines[i])
					if len(trimmed) >= len(after) && strings.EqualFold(trimmed[:len(after)], after) {
						insertAt = i + 1
						break
					}
				}
				if insertAt != openIdx+1 {
					break
				}
			}
		}
		if insertAt == openIdx+1 && len(insertAfterPrefixes) > 0 && insertAfterPrefixes[0] == "Time=" {
			// Insert after the Date line that was just inserted at openIdx+1.
			insertAt = openIdx + 2
		}
		lines = insertLine(lines, insertAt, indent+newValue)
		closeIdx++
	}

	updateOrInsert("Date=", "Date="+dateValue+";", nil)
	updateOrInsert("Time=", "Time="+timeValue+";", []string{"Date="})
	updateOrInsert("Modified=", modifiedValue, []string{"Time="})

	return strings.Join(lines, "\r\n"), nil
}

// CleanForExport removes volatile OBJECT-PROPERTIES values before storing an
// exported object in the repository: Date=; and Time=; are left empty and the
// Modified line is removed. Version List and all other lines are preserved.
// The result is UTF-8 text (no BOM) with CRLF line endings and is idempotent.
func CleanForExport(text string) (string, error) {
	lines := splitLogicalLines(stripBOM(text))
	openIdx, closeIdx, ok := findObjectPropertiesBlock(lines)
	if !ok {
		return strings.Join(lines, "\r\n"), nil
	}

	var block []string
	for i := openIdx + 1; i < closeIdx; i++ {
		trimmed := strings.TrimSpace(lines[i])
		lower := strings.ToLower(trimmed)
		switch {
		case strings.HasPrefix(lower, "modified="):
			continue
		case strings.HasPrefix(lower, "date="):
			block = append(block, leadingWhitespace(lines[i])+"Date=;")
		case strings.HasPrefix(lower, "time="):
			block = append(block, leadingWhitespace(lines[i])+"Time=;")
		default:
			block = append(block, lines[i])
		}
	}

	indent := blockIndent(lines, openIdx, closeIdx)
	hasDate, hasTime := false, false
	dateIdx := -1
	for i, line := range block {
		trimmed := strings.ToLower(strings.TrimSpace(line))
		if strings.HasPrefix(trimmed, "date=") {
			hasDate = true
			dateIdx = i
		}
		if strings.HasPrefix(trimmed, "time=") {
			hasTime = true
		}
	}
	if !hasDate {
		block = insertLine(block, 0, indent+"Date=;")
		dateIdx = 0
	}
	if !hasTime {
		insertAt := dateIdx + 1
		if dateIdx < 0 || insertAt > len(block) {
			insertAt = len(block)
		}
		block = insertLine(block, insertAt, indent+"Time=;")
	}

	result := make([]string, 0, len(lines)+len(block)-(closeIdx-openIdx-1))
	result = append(result, lines[:openIdx+1]...)
	result = append(result, block...)
	result = append(result, lines[closeIdx:]...)
	return strings.Join(result, "\r\n"), nil
}

// stripBOM removes a leading UTF-8/U+FEFF BOM if present.
func stripBOM(text string) string {
	return strings.TrimPrefix(text, "\ufeff")
}

// splitLogicalLines normalizes CRLF/CR line endings to LF and splits the text
// into logical lines without terminators. A trailing terminator leaves a final
// empty element so joining with "\r\n" preserves the original trailing newline.
func splitLogicalLines(text string) []string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	return strings.Split(text, "\n")
}

func leadingWhitespace(line string) string {
	i := 0
	for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
		i++
	}
	return line[:i]
}

func insertLine(lines []string, at int, line string) []string {
	if at < 0 {
		at = 0
	}
	if at > len(lines) {
		at = len(lines)
	}
	lines = append(lines, "")
	copy(lines[at+1:], lines[at:])
	lines[at] = line
	return lines
}

// findObjectPropertiesBlock locates the OBJECT-PROPERTIES section and returns
// the line indexes of its opening "{" and closing "}".
func findObjectPropertiesBlock(lines []string) (openIdx, closeIdx int, ok bool) {
	for i, line := range lines {
		if strings.TrimSpace(line) != "OBJECT-PROPERTIES" {
			continue
		}
		j := i + 1
		for j < len(lines) && strings.TrimSpace(lines[j]) == "" {
			j++
		}
		if j >= len(lines) || strings.TrimSpace(lines[j]) != "{" {
			continue
		}
		openIdx = j
		for k := openIdx + 1; k < len(lines); k++ {
			if strings.TrimSpace(lines[k]) == "}" {
				return openIdx, k, true
			}
		}
		return 0, 0, false
	}
	return 0, 0, false
}

func blockIndent(lines []string, openIdx, closeIdx int) string {
	for i := openIdx + 1; i < closeIdx; i++ {
		if strings.TrimSpace(lines[i]) != "" {
			if ws := leadingWhitespace(lines[i]); ws != "" {
				return ws
			}
			break
		}
	}
	sectionIndent := ""
	if openIdx > 0 {
		sectionIndent = leadingWhitespace(lines[openIdx-1])
	}
	return sectionIndent + "  "
}

// insertObjectPropertiesBlock inserts an empty OBJECT-PROPERTIES section right
// after the object's opening "{" line when source has none.
func insertObjectPropertiesBlock(lines []string) (openIdx, closeIdx int, out []string) {
	objOpen := -1
	for i, line := range lines {
		if strings.TrimSpace(line) == "{" {
			objOpen = i
			break
		}
	}
	if objOpen < 0 {
		// Malformed object without braces: append a block at EOF.
		objOpen = len(lines) - 1
	}
	sectionIndent := "  "
	for i := objOpen + 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) != "" {
			if ws := leadingWhitespace(lines[i]); ws != "" {
				sectionIndent = ws
			}
			break
		}
	}
	propIndent := sectionIndent + "  "
	block := []string{
		sectionIndent + "OBJECT-PROPERTIES",
		sectionIndent + "{",
		propIndent + "Version List=;",
		sectionIndent + "}",
	}
	out = make([]string, 0, len(lines)+len(block))
	out = append(out, lines[:objOpen+1]...)
	blockStart := len(out)
	out = append(out, block...)
	out = append(out, lines[objOpen+1:]...)
	openIdx = blockStart + 1
	closeIdx = blockStart + 3
	return openIdx, closeIdx, out
}
