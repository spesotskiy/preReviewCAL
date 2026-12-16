package rules

import (
	"sort"

	"prereviewcal/internal/objectfile"
)

type withBodyEdit struct {
	objectfile.SpanEdit
	origins []int // 1-based output body line -> file line before CAL005
}

// Keep the origins of the unwrapped statements, then resume at the suffix.
// The last statement and the suffix can originate on the same line.
func spliceWithLines(origins []int, header, first, count, after int) []int {
	out := make([]int, 0, header+count+len(origins)-after)
	out = append(out, origins[:header]...)
	out = append(out, origins[first:first+count]...)
	return append(out, origins[after:]...)
}

// Compose all changed bodies with the mapping from preceding passes. Lines
// between bodies retain their original mapping, regardless of CODE size.
func applyWithEdits(obj *objectfile.ObjectFile, edits []withBodyEdit, oldMap []int) ([]byte, []int) {
	sort.Slice(edits, func(i, j int) bool { return edits[i].Start < edits[j].Start })
	spans := make([]objectfile.SpanEdit, 0, len(edits))
	next := make([]int, 0, len(oldMap))
	cursor := 0
	for _, edit := range edits {
		// Match ApplyEdits' handling of overlapping spans.
		if len(spans) > 0 && edit.Start < spans[len(spans)-1].End {
			continue
		}
		spans = append(spans, edit.SpanEdit)
		start := obj.LineOfOffset(edit.Start)
		if start > cursor {
			next = append(next, oldMap[cursor:start]...)
		}
		// Adjacent bodies can share a line; emit that line only once.
		for _, line := range edit.origins[1+max(0, cursor-start):] {
			next = append(next, oldMap[line])
		}
		cursor = obj.LineOfOffset(edit.End) + 1
	}
	return obj.ApplyEdits(spans), append(next, oldMap[cursor:]...)
}
