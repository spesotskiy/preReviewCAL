package cli

import (
	"fmt"
	"path/filepath"
	"strings"

	"prereviewcal/internal/linediff"
)

type patchLine struct {
	text string // includes any CR byte before LF
	nl   bool
}

// UnifiedDiff produces a unified patch that preserves CRLF/LF and final-newline changes.
func UnifiedDiff(filename string, before, after []byte) string {
	return unifiedDiffPaths(filename, filename, before, after)
}

func unifiedDiffPaths(oldPath, newPath string, before, after []byte) string {
	a, b := patchLines(before), patchLines(after)
	edits := linediff.Diff(a, b)
	const context = 3
	type hunk struct{ lo, hi int }
	var hunks []hunk
	for i, edit := range edits {
		if edit.Kind == ' ' {
			continue
		}
		lo, hi := max(0, i-context), min(len(edits), i+context+1)
		if last := len(hunks) - 1; last >= 0 && lo <= hunks[last].hi {
			hunks[last].hi = hi
		} else {
			hunks = append(hunks, hunk{lo, hi})
		}
	}
	var out strings.Builder
	oldPath, newPath = filepath.ToSlash(oldPath), filepath.ToSlash(newPath)
	oldHeader, newHeader := quotePatchPath("a/"+oldPath), quotePatchPath("b/"+newPath)
	if oldPath != newPath {
		fmt.Fprintf(&out, "diff --git %s %s\nrename from %s\nrename to %s\n",
			oldHeader, newHeader, quotePatchPath(oldPath), quotePatchPath(newPath))
	}
	if len(hunks) == 0 {
		return out.String()
	}
	fmt.Fprintf(&out, "--- %s\n+++ %s\n", oldHeader, newHeader)
	oldStart, newStart := 0, 0
	endOfPreviousHunk := 0
	for _, h := range hunks {
		// Edits outside hunks are unchanged lines.
		oldStart += h.lo - endOfPreviousHunk
		newStart += h.lo - endOfPreviousHunk
		oldCount, newCount := 0, 0
		for _, e := range edits[h.lo:h.hi] {
			if e.Kind != '+' {
				oldCount++
			}
			if e.Kind != '-' {
				newCount++
			}
		}
		fmt.Fprintf(&out, "@@ -%s +%s @@\n", patchRange(oldStart, oldCount), patchRange(newStart, newCount))
		oldStart += oldCount
		newStart += newCount
		endOfPreviousHunk = h.hi
		for _, e := range edits[h.lo:h.hi] {
			var line patchLine
			if e.Kind == '+' {
				line = b[e.B]
			} else {
				line = a[e.A]
			}
			out.WriteByte(e.Kind)
			out.WriteString(line.text)
			out.WriteByte('\n')
			if !line.nl {
				out.WriteString("\\ No newline at end of file\n")
			}
		}
	}
	return out.String()
}

func patchRange(start, count int) string {
	if count == 0 {
		return fmt.Sprintf("%d,0", start)
	}
	return fmt.Sprintf("%d,%d", start+1, count)
}

func patchLines(data []byte) []patchLine {
	if len(data) == 0 {
		return nil
	}
	raw := strings.Split(string(data), "\n")
	lines := make([]patchLine, 0, len(raw))
	for i, s := range raw {
		nl := i < len(raw)-1
		if !nl && s == "" {
			continue
		}
		lines = append(lines, patchLine{text: s, nl: nl})
	}
	return lines
}

func quotePatchPath(path string) string {
	if !strings.ContainsAny(path, " \"\\") && !strings.ContainsFunc(path, func(r rune) bool { return r < ' ' || r >= 0x7f }) {
		return path
	}
	var quoted strings.Builder
	quoted.WriteByte('"')
	for i := 0; i < len(path); i++ {
		b := path[i]
		switch {
		case b == '"' || b == '\\':
			quoted.WriteByte('\\')
			quoted.WriteByte(b)
		case b < ' ' || b >= 0x7f:
			// Git accepts three-digit octal escapes, rather than Go's \x and \u.
			fmt.Fprintf(&quoted, "\\%03o", b)
		default:
			quoted.WriteByte(b)
		}
	}
	quoted.WriteByte('"')
	return quoted.String()
}
