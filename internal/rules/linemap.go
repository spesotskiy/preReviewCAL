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

// editTouchesNewline reports whether ed spans or inserts a '\n'. Offsets are
// clamped so the fast-path check cannot panic on malformed edits.
func editTouchesNewline(oldRaw string, ed objectfile.SpanEdit) bool {
	if strings.IndexByte(ed.NewText, '\n') >= 0 {
		return true
	}
	start, end := ed.Start, ed.End
	if start < 0 {
		start = 0
	}
	if end > len(oldRaw) {
		end = len(oldRaw)
	}
	if start >= end {
		return false
	}
	return strings.IndexByte(oldRaw[start:end], '\n') >= 0
}

// lineStartByte returns the byte offset of the start of the line containing
// pos in s. The end-of-string position belongs to the last (possibly empty) line.
func lineStartByte(s string, pos int) int {
	if pos < 0 {
		pos = 0
	}
	if pos > len(s) {
		pos = len(s)
	}
	if i := strings.LastIndexByte(s[:pos], '\n'); i >= 0 {
		return i + 1
	}
	return 0
}

// lineEndByte returns the byte offset of the end (excluding '\n') of the line
// containing pos in s.
func lineEndByte(s string, pos int) int {
	if pos < 0 {
		pos = 0
	}
	if pos > len(s) {
		pos = len(s)
	}
	if i := strings.IndexByte(s[pos:], '\n'); i >= 0 {
		return pos + i
	}
	return len(s)
}

// remapLines updates lineMap after obj.ApplyEdits(edits) transformed oldRaw
// into newRaw. Unchanged spans map 1-to-1. Multi-line edits align matching
// normalized lines so later diagnostics point back to the original input.
func remapLines(oldRaw, newRaw string, edits []objectfile.SpanEdit, oldMap []int) []int {
	if len(edits) == 0 {
		return oldMap
	}

	// Fast path: edits that neither span nor insert a newline cannot change
	// line numbering, so the existing map stays valid with zero allocations.
	newlineEdit := false
	for _, ed := range edits {
		if editTouchesNewline(oldRaw, ed) {
			newlineEdit = true
			break
		}
	}
	if !newlineEdit && countNewlinesStr(oldRaw) == countNewlinesStr(newRaw) {
		return oldMap
	}

	sorted := edits
	if len(edits) > 1 {
		sorted = make([]objectfile.SpanEdit, len(edits))
		copy(sorted, edits)
		sort.Slice(sorted, func(i, j int) bool {
			return sorted[i].Start < sorted[j].Start
		})
	}

	newTotalLines := countNewlinesStr(newRaw) + 1
	newMap := make([]int, newTotalLines+1)

	oldCursor := 0
	newCursor := 0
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
		// Corresponding start of the edit in newRaw.
		newEditStart := newCursor + (ed.Start - oldCursor)
		newEditEnd := newEditStart + len(ed.NewText)

		oldSpanNL := countNewlinesStr(oldRaw[ed.Start:ed.End])
		newSpanNL := countNewlinesStr(ed.NewText)
		// A whole-line deletion removes oldLine entirely, so the text left on
		// newLine comes from oldEndLine and must not be pre-filled with oldLine.
		deletesWholeLines := oldSpanNL > 0 && ed.NewText == "" && ed.Start == lineStartByte(oldRaw, ed.Start)
		// Record the starting line of the edit itself if not set yet.
		if !deletesWholeLines && newLine < len(newMap) && newMap[newLine] == 0 {
			newMap[newLine] = lookupOrigLine(oldMap, oldLine)
		}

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
				alignEditLines(oldRaw, newRaw, ed.Start, ed.End, newEditStart, newEditEnd,
					oldLine, oldEndLine, newLine, newEndLine, oldMap, newMap)
			}
		}

		oldLine = oldEndLine
		newLine = newEndLine
		oldCursor = ed.End
		newCursor = newEditEnd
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

// alignEditLines aligns only the old and new line ranges covered by one
// multi-line edit. The enclosing lines are split and normalized locally
// instead of splitting the whole files.
func alignEditLines(oldRaw, newRaw string, oldFrom, oldTo, newFrom, newTo, oldLine, oldEndLine, newLine, newEndLine int, oldMap, newMap []int) {
	oldSub := oldRaw[lineStartByte(oldRaw, oldFrom):lineEndByte(oldRaw, oldTo)]
	newSub := newRaw[lineStartByte(newRaw, newFrom):lineEndByte(newRaw, newTo)]
	oldLines := splitRawLines(oldSub)
	newLines := splitRawLines(newSub)

	m := oldEndLine - oldLine + 1
	n := newEndLine - newLine + 1
	if maxOld := len(oldLines) - 1; m > maxOld {
		m = maxOld
	}
	if maxNew := len(newLines) - 1; n > maxNew {
		n = maxNew
	}
	if m <= 0 || n <= 0 {
		return
	}

	a := make([]string, m)
	for i := 0; i < m; i++ {
		a[i] = normLineForAlign(oldLines[1+i])
	}
	b := make([]string, n)
	for j := 0; j < n; j++ {
		b[j] = normLineForAlign(newLines[1+j])
	}
	alignNormalizedLines(a, b, oldLine, newLine, oldMap, newMap)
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
	// Parentheses are matched on the filtered stream in a single pass, with the
	// same left-to-right non-overlapping semantics as strings.ReplaceAll.
	var b strings.Builder
	b.Grow(len(s))
	pendingParen := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == ' ' || c == '\t' || c == '\r' {
			continue
		}
		if pendingParen {
			pendingParen = false
			if c == ')' {
				continue
			}
			b.WriteByte('(')
		}
		if c == '(' {
			pendingParen = true
			continue
		}
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		b.WriteByte(c)
	}
	if pendingParen {
		b.WriteByte('(')
	}
	return b.String()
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
	alignNormalizedLines(a, b, oldStart, newStart, oldMap, newMap)
}

// alignNormalizedLines aligns already-normalized line blocks a and b, writing
// mapped source lines into newMap starting at newBase and resolving them
// through oldMap starting at oldBase.
func alignNormalizedLines(a, b []string, oldBase, newBase int, oldMap, newMap []int) {
	m := len(a)
	n := len(b)
	if m <= 0 || n <= 0 {
		return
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

	// Interpolate unmatched gaps proportionally so rewritten lines (e.g. parens
	// cleanup) never clump onto a single line number.
	for k := 0; k+1 < len(anchors); k++ {
		p := anchors[k]
		q := anchors[k+1]
		if p.oi >= 0 && p.nj >= 0 && newBase+p.nj < len(newMap) {
			newMap[newBase+p.nj] = lookupOrigLine(oldMap, oldBase+p.oi)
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
			if newBase+nj < len(newMap) {
				newMap[newBase+nj] = lookupOrigLine(oldMap, oldBase+oi)
			}
		}
	}
}
