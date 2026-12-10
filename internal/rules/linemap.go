package rules

import (
	"sort"
	"strings"

	"prereviewcal/internal/objectfile"
)

// identityLineMap creates a 1-based line map where line i maps to i.
func identityLineMap(src []byte) []int {
	n := countNewlines(src) + 1
	m := make([]int, n+1)
	for i := 1; i <= n; i++ {
		m[i] = i
	}
	return m
}

func countNewlines(b []byte) int {
	n := 0
	for _, c := range b {
		if c == '\n' {
			n++
		}
	}
	return n
}

func countNewlinesStr(s string) int {
	return strings.Count(s, "\n")
}

// lookupOrigLine maps a 1-based line number in the current buffer back to a
// 1-based line number in the original input buffer.
func lookupOrigLine(lineMap []int, line int) int {
	if line <= 0 || len(lineMap) <= 1 {
		return line
	}
	if line >= len(lineMap) {
		return lineMap[len(lineMap)-1]
	}
	return lineMap[line]
}

// remapLines updates lineMap after obj.ApplyEdits(edits) transformed oldRaw
// into newRaw. Unchanged spans map 1-to-1; multi-line edit spans align trimmed
// lines via LCS (with a fast fallback for very large blocks) so diagnostics
// emitted by later passes still point to the exact line in the original input.
func remapLines(oldRaw, newRaw string, edits []objectfile.SpanEdit, oldMap []int) []int {
	if len(edits) == 0 {
		return oldMap
	}

	sorted := make([]objectfile.SpanEdit, len(edits))
	copy(sorted, edits)
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].Start < sorted[j].Start
	})

	oldLines := splitRawLines(oldRaw)
	newLines := splitRawLines(newRaw)
	newMap := make([]int, len(newLines)+1)

	oldCursor := 0
	oldLine := 1
	newLine := 1

	for _, ed := range sorted {
		if ed.Start < oldCursor {
			continue
		}
		// Unchanged region [oldCursor, ed.Start): advance 1-to-1 by newlines.
		unchangedNL := countNewlinesStr(oldRaw[oldCursor:ed.Start])
		for k := 0; k < unchangedNL; k++ {
			if newLine < len(newMap) {
				newMap[newLine] = lookupOrigLine(oldMap, oldLine)
			}
			oldLine++
			newLine++
		}
		// Record the starting line of the edit itself if not set yet.
		if newLine < len(newMap) && newMap[newLine] == 0 {
			newMap[newLine] = lookupOrigLine(oldMap, oldLine)
		}

		oldSpanNL := countNewlinesStr(oldRaw[ed.Start:ed.End])
		newSpanNL := countNewlinesStr(ed.NewText)

		oldEndLine := oldLine + oldSpanNL
		newEndLine := newLine + newSpanNL

		if newSpanNL > 0 {
			if oldSpanNL == 0 {
				// Single source line expanded into multiple output lines (e.g. wrapping).
				orig := lookupOrigLine(oldMap, oldLine)
				for l := newLine; l <= newEndLine && l < len(newMap); l++ {
					newMap[l] = orig
				}
			} else {
				alignSpanLines(oldLines, newLines, oldLine, oldEndLine, newLine, newEndLine, oldMap, newMap)
			}
		}

		oldLine = oldEndLine
		newLine = newEndLine
		oldCursor = ed.End
	}

	// Trailing unchanged region [oldCursor, len(oldRaw)).
	remNL := countNewlinesStr(oldRaw[oldCursor:])
	for k := 0; k <= remNL && newLine < len(newMap); k++ {
		if newMap[newLine] == 0 {
			newMap[newLine] = lookupOrigLine(oldMap, oldLine)
		}
		oldLine++
		newLine++
	}

	// Fill any unset entries monotonically.
	last := 1
	for i := 1; i < len(newMap); i++ {
		if newMap[i] == 0 {
			newMap[i] = last
		} else {
			last = newMap[i]
		}
	}
	return newMap
}

func splitRawLines(s string) []string {
	// Returns 1-based slice (index 0 unused).
	parts := strings.Split(s, "\n")
	res := make([]string, len(parts)+1)
	for i, p := range parts {
		res[i+1] = strings.TrimRight(p, "\r")
	}
	return res
}

func normLineForAlign(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(s), " "))
}

func alignSpanLines(oldLines, newLines []string, oldStart, oldEnd, newStart, newEnd int, oldMap, newMap []int) {
	if oldEnd >= len(oldLines) {
		oldEnd = len(oldLines) - 1
	}
	if newEnd >= len(newLines) {
		newEnd = len(newLines) - 1
	}
	m := oldEnd - oldStart + 1
	n := newEnd - newStart + 1
	if m <= 0 || n <= 0 {
		return
	}

	// Fast proportional fallback for huge edit spans to keep memory/CPU bounded.
	if m*n > 250000 {
		for j := 0; j < n; j++ {
			oi := oldStart + (j*m)/n
			if newStart+j < len(newMap) {
				newMap[newStart+j] = lookupOrigLine(oldMap, oi)
			}
		}
		return
	}

	a := make([]string, m)
	for i := 0; i < m; i++ {
		a[i] = normLineForAlign(oldLines[oldStart+i])
	}
	b := make([]string, n)
	for j := 0; j < n; j++ {
		b[j] = normLineForAlign(newLines[newStart+j])
	}

	dp := make([][]int, m+1)
	for i := range dp {
		dp[i] = make([]int, n+1)
	}
	for i := m - 1; i >= 0; i-- {
		for j := n - 1; j >= 0; j-- {
			if a[i] == b[j] {
				dp[i][j] = dp[i+1][j+1] + 1
			} else if dp[i+1][j] >= dp[i][j+1] {
				dp[i][j] = dp[i+1][j]
			} else {
				dp[i][j] = dp[i][j+1]
			}
		}
	}

	// Reconstruct alignment; unmatched output lines inherit the nearest old line.
	i, j := 0, 0
	lastOld := oldStart
	for j < n {
		if i < m && a[i] == b[j] {
			lastOld = oldStart + i
			if newStart+j < len(newMap) {
				newMap[newStart+j] = lookupOrigLine(oldMap, lastOld)
			}
			i++
			j++
		} else if i < m && dp[i+1][j] >= dp[i][j+1] {
			lastOld = oldStart + i
			i++
		} else {
			// Output line was modified or inserted; prefer current old cursor if in range.
			anchor := lastOld
			if i < m {
				anchor = oldStart + i
			}
			if newStart+j < len(newMap) {
				newMap[newStart+j] = lookupOrigLine(oldMap, anchor)
			}
			j++
		}
	}
}
