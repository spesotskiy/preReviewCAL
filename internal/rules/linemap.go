package rules

import (
	"sort"
	"strings"

	"prereviewcal/internal/linediff"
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
// into newRaw. Unchanged spans map 1-to-1. Multi-line edits align matching
// normalized lines so later diagnostics point back to the original input.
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

// initBodyLineMap builds a 1-based line map for a procedure/trigger body starting
// at 1-based file line bodyStartLine.
func initBodyLineMap(body string, bodyStartLine int) []int {
	n := countNewlinesStr(body) + 1
	m := make([]int, n+1)
	for i := 1; i <= n; i++ {
		m[i] = bodyStartLine + i - 1
	}
	return m
}

// remapBodyLines maps 1-based lines of next back to the file lines represented
// by prevMap (which tracks lines of prev).
func remapBodyLines(prev, next string, prevMap []int) []int {
	oldLines := splitRawLines(prev)
	newLines := splitRawLines(next)
	if len(oldLines) == len(newLines) {
		return prevMap
	}
	newMap := make([]int, len(newLines))
	alignSpanLines(oldLines, newLines, 1, len(oldLines)-1, 1, len(newLines)-1, prevMap, newMap)
	last := lookupOrigLine(prevMap, 1)
	for i := 1; i < len(newMap); i++ {
		if newMap[i] == 0 {
			newMap[i] = last
		} else {
			last = newMap[i]
		}
	}
	return newMap
}

// firstChangedBodyFileLine finds the first 1-based line in prev that changed in
// next and returns its mapped file line via prevMap (falling back to fallbackLine).
func firstChangedBodyFileLine(prev, next string, prevMap []int, fallbackLine int) int {
	oldLines := splitRawLines(prev)
	newLines := splitRawLines(next)
	maxCommon := len(oldLines) - 1
	if len(newLines)-1 < maxCommon {
		maxCommon = len(newLines) - 1
	}
	for i := 1; i <= maxCommon; i++ {
		if oldLines[i] != newLines[i] {
			return lookupOrigLine(prevMap, i)
		}
	}
	if len(oldLines) != len(newLines) {
		return lookupOrigLine(prevMap, maxCommon+1)
	}
	return fallbackLine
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
	// Strip whitespace, empty call parentheses "()", and lowercase so formatting
	// passes (CAL020/CAL030/CAL032/CAL033) still align 1-to-1 with original lines.
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == ' ' || c == '\t' || c == '\r' {
			continue
		}
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		b.WriteByte(c)
	}
	return strings.ReplaceAll(b.String(), "()", "")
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

	a := make([]string, m)
	for i := 0; i < m; i++ {
		a[i] = normLineForAlign(oldLines[oldStart+i])
	}
	b := make([]string, n)
	for j := 0; j < n; j++ {
		b[j] = normLineForAlign(newLines[newStart+j])
	}

	type anchorPair struct{ oi, nj int }
	anchors := make([]anchorPair, 0, n+2)
	anchors = append(anchors, anchorPair{oi: -1, nj: -1})
	// Use a linear-space diff when the full LCS matrix would be too large.
	const maxLCSCells = 250_000
	if m > maxLCSCells/n {
		for _, edit := range linediff.Diff(a, b) {
			if edit.Kind == ' ' {
				anchors = append(anchors, anchorPair{oi: edit.A, nj: edit.B})
			}
		}
	} else {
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

		// Keep the existing LCS tie-breaking for small blocks, where repeated
		// lines can have multiple equally valid alignments.
		i, j := 0, 0
		for i < m && j < n {
			if a[i] == b[j] {
				anchors = append(anchors, anchorPair{oi: i, nj: j})
				i++
				j++
			} else if dp[i+1][j] >= dp[i][j+1] {
				i++
			} else {
				j++
			}
		}
	}
	anchors = append(anchors, anchorPair{oi: m, nj: n})

	// Interpolate unmatched gaps proportionally so rewritten lines (e.g. WITH
	// expansion or parens cleanup) never clump onto a single line number.
	for k := 0; k+1 < len(anchors); k++ {
		p := anchors[k]
		q := anchors[k+1]
		if p.oi >= 0 && p.nj >= 0 && newStart+p.nj < len(newMap) {
			newMap[newStart+p.nj] = lookupOrigLine(oldMap, oldStart+p.oi)
		}
		gapNew := q.nj - p.nj - 1
		if gapNew <= 0 {
			continue
		}
		gapOld := q.oi - p.oi - 1
		for step := 0; step < gapNew; step++ {
			nj := p.nj + 1 + step
			var oi int
			if gapOld > 0 {
				oi = p.oi + 1 + (step*gapOld)/gapNew
			} else if p.oi >= 0 {
				oi = p.oi
			} else {
				oi = 0
			}
			if oi >= m {
				oi = m - 1
			}
			if newStart+nj < len(newMap) {
				newMap[newStart+nj] = lookupOrigLine(oldMap, oldStart+oi)
			}
		}
	}
}
