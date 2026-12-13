package cli

import (
	"fmt"
	"strconv"
	"strings"

	"prereviewcal/internal/linediff"
)

type patchLine struct {
	text string // includes any CR byte before LF
	nl   bool
}

// UnifiedDiff produces an applyable unified patch. Line endings are part of
// line identity, so CRLF/LF and final-newline changes are represented.
func UnifiedDiff(filename string, before, after []byte) string {
	a, ak := patchLines(before)
	b, bk := patchLines(after)
	edits := linediff.Diff(ak, bk)
	changed := false
	for _, e := range edits {
		if e.Kind != ' ' {
			changed = true
			break
		}
	}
	if !changed {
		return ""
	}
	var out strings.Builder
	fmt.Fprintf(&out, "--- %s\n+++ %s\n", quotePatchPath("a/"+filename), quotePatchPath("b/"+filename))
	const context = 3
	type hunk struct{ lo, hi int }
	hunks := make([]hunk, 0)
	for i := 0; i < len(edits); {
		for i < len(edits) && edits[i].Kind == ' ' {
			i++
		}
		if i == len(edits) {
			break
		}
		lo, hi := i-context, i+context+1
		if lo < 0 {
			lo = 0
		}
		for hi < len(edits) {
			j := hi
			for j < len(edits) && edits[j].Kind == ' ' {
				j++
			}
			if j == len(edits) || j-hi > context*2 {
				break
			}
			hi = j + context + 1
		}
		if hi > len(edits) {
			hi = len(edits)
		}
		hunks = append(hunks, hunk{lo, hi})
		i = hi
	}
	for _, h := range hunks {
		oldStart, newStart, oldCount, newCount := 0, 0, 0, 0
		for _, e := range edits[:h.lo] {
			if e.Kind != '+' {
				oldStart++
			}
			if e.Kind != '-' {
				newStart++
			}
		}
		for _, e := range edits[h.lo:h.hi] {
			if e.Kind != '+' {
				oldCount++
			}
			if e.Kind != '-' {
				newCount++
			}
		}
		fmt.Fprintf(&out, "@@ -%s +%s @@\n", patchRange(oldStart, oldCount), patchRange(newStart, newCount))
		for _, e := range edits[h.lo:h.hi] {
			var line patchLine
			switch e.Kind {
			case ' ':
				line = a[e.A]
			case '-':
				line = a[e.A]
			case '+':
				line = b[e.B]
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

func patchLines(data []byte) ([]patchLine, []string) {
	if len(data) == 0 {
		return nil, nil
	}
	raw := strings.Split(string(data), "\n")
	lines := make([]patchLine, 0, len(raw))
	keys := make([]string, 0, len(raw))
	for i, s := range raw {
		nl := i < len(raw)-1
		if !nl && s == "" {
			continue
		}
		lines = append(lines, patchLine{text: s, nl: nl})
		key := s
		if nl {
			key += "\x00NL"
		} else {
			key += "\x00EOF"
		}
		keys = append(keys, key)
	}
	return lines, keys
}

func quotePatchPath(path string) string {
	quote := false
	for _, r := range path {
		if r <= ' ' || r >= 0x7f || r == '"' || r == '\\' {
			quote = true
		}
	}
	if !quote {
		return path
	}
	return strconv.Quote(path)
}
