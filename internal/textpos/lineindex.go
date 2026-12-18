// Package textpos converts between UTF-8 byte offsets and line/column
// positions. It has no dependencies beyond the standard library.
//
// All positions use the LSP convention: Line and Col are both 0-based.
// The three column flavours differ only in how a column counts the
// characters before it on a line:
//
//   - byte column: number of UTF-8 bytes;
//   - rune column: number of Unicode code points (runes);
//   - UTF-16 column: number of UTF-16 code units, so a rune outside the
//     Basic Multilingual Plane (for example an emoji) counts as 2.
//
// Line terminators are "\n" and "\r\n". The "\r" of a "\r\n" pair is part
// of the terminator, not visible line content: conversions never produce
// a position between "\r" and "\n", and a position past the end of the
// line content clamps to the end of the line content (just before "\r").
// A lone "\r" not followed by "\n" is ordinary line content.
//
// Every conversion is total: out-of-range offsets and positions are
// clamped instead of panicking, offsets inside a multi-byte UTF-8 rune
// clamp down to the start of that rune, and a UTF-16 column in the
// middle of a surrogate pair clamps down to the start of the rune.
package textpos

import (
	"sort"
	"unicode/utf8"
)

// Position is a 0-based line and column. Col is expressed in bytes,
// runes, or UTF-16 code units depending on which conversion produced or
// consumes the Position.
type Position struct {
	Line int
	Col  int
}

// LineIndex indexes the lines of a text so byte offsets can be converted
// to and from positions. Building it is O(n) in the length of the text;
// finding the line for an offset is O(log n). Column conversion scans at
// most one line.
type LineIndex struct {
	text   string
	starts []int // byte offset of the start of each line, starts[0] == 0
}

// NewLineIndex builds a LineIndex for text in O(n). The text is retained
// by reference (strings are immutable in Go) for column conversion.
func NewLineIndex(text string) *LineIndex {
	starts := make([]int, 1, 64)
	starts[0] = 0
	for i := 0; i < len(text); i++ {
		if text[i] == '\n' {
			starts = append(starts, i+1)
		}
	}
	return &LineIndex{text: text, starts: starts}
}

// LineCount returns the number of lines. The empty text has one line,
// and a text ending in a terminator has a final empty line after it
// (for example "a\n" has 2 lines), matching ObjectFile line numbering.
func (idx *LineIndex) LineCount() int {
	if idx == nil || len(idx.starts) == 0 {
		return 1
	}
	return len(idx.starts)
}

// clampLine clamps a 0-based line number to [0, LineCount-1].
func (idx *LineIndex) clampLine(line int) int {
	if line < 0 {
		return 0
	}
	if last := idx.LineCount() - 1; line > last {
		return last
	}
	return line
}

// LineStart returns the byte offset of the start of the given 0-based
// line. Out-of-range lines are clamped.
func (idx *LineIndex) LineStart(line int) int {
	if idx == nil || len(idx.starts) == 0 {
		return 0
	}
	return idx.starts[idx.clampLine(line)]
}

// LineEnd returns the byte offset of the end of the given 0-based line,
// excluding its "\r\n" or "\n" terminator. Out-of-range lines are clamped.
func (idx *LineIndex) LineEnd(line int) int {
	text := idx.textString()
	line = idx.clampLine(line)
	start := idx.LineStart(line)
	if line+1 < idx.LineCount() {
		end := idx.starts[line+1] - 1 // the '\n' itself
		if end > start && text[end-1] == '\r' {
			end--
		}
		return end
	}
	return len(text)
}

// LineOfOffset returns the 0-based line containing the byte offset,
// found by binary search. The offset is clamped to [0, len(text)];
// an offset at the '\r' or '\n' of a terminator belongs to the line
// that terminator ends, and an offset just after a trailing terminator
// belongs to the final empty line.
func (idx *LineIndex) LineOfOffset(offset int) int {
	text := idx.textString()
	if offset < 0 {
		offset = 0
	}
	if offset > len(text) {
		offset = len(text)
	}
	if idx == nil || len(idx.starts) == 0 {
		return 0
	}
	// Number of line starts <= offset, minus one.
	return sort.SearchInts(idx.starts, offset+1) - 1
}

// Line1Based returns the 1-based line containing the byte offset. It
// matches the historical ObjectFile.LineOfOffset exactly, including
// negative offsets (line 1) and offsets past the end of the text.
func (idx *LineIndex) Line1Based(offset int) int {
	return idx.LineOfOffset(offset) + 1
}

func (idx *LineIndex) textString() string {
	if idx == nil {
		return ""
	}
	return idx.text
}

// normalizedOffset clamps offset to a valid position for column
// conversion on its line: inside [LineStart, LineEnd] (so offsets in a
// line terminator collapse to LineEnd) and on a rune boundary (so an
// offset inside a multi-byte rune clamps down to the rune's start).
func (idx *LineIndex) normalizedOffset(offset int) (line, eff int) {
	text := idx.textString()
	if offset < 0 {
		offset = 0
	}
	if offset > len(text) {
		offset = len(text)
	}
	line = idx.LineOfOffset(offset)
	eff = offset
	if end := idx.LineEnd(line); eff > end {
		eff = end
	}
	eff = floorToRuneBoundary(text, idx.LineStart(line), eff)
	return line, eff
}

// floorToRuneBoundary returns offset lowered to the nearest rune
// boundary at or after from. It assumes from <= offset <= len(text).
func floorToRuneBoundary(text string, from, offset int) int {
	for i := from; i < offset; {
		_, size := utf8.DecodeRuneInString(text[i:])
		if size <= 0 {
			size = 1
		}
		if i+size > offset {
			return i
		}
		i += size
	}
	return offset
}

// utf16Units returns the number of UTF-16 code units for one rune:
// 2 for a surrogate pair (rune above U+FFFF), otherwise 1.
func utf16Units(r rune) int {
	if r > 0xFFFF {
		return 2
	}
	return 1
}

// columnInUnits counts columns of the given kind in text[from:to],
// which must start and end on rune boundaries. kind is "rune" or
// "utf16"; byte columns need no counting (to-from).
func columnInUnits(text string, from, to int, utf16 bool) int {
	col := 0
	for i := from; i < to; {
		r, size := utf8.DecodeRuneInString(text[i:])
		if size <= 0 {
			size = 1
		}
		if utf16 {
			col += utf16Units(r)
		} else {
			col++
		}
		i += size
	}
	return col
}

// OffsetToBytePos converts a byte offset to a 0-based Position whose
// Col counts UTF-8 bytes from the line start. Out-of-range offsets are
// clamped; an offset inside a line terminator collapses to the logical
// line end (before "\r"), and an offset inside a multi-byte rune
// clamps down to the rune's start.
func (idx *LineIndex) OffsetToBytePos(offset int) Position {
	line, eff := idx.normalizedOffset(offset)
	return Position{Line: line, Col: eff - idx.LineStart(line)}
}

// OffsetToRunePos converts a byte offset to a 0-based Position whose
// Col counts runes from the line start. Clamping matches
// OffsetToBytePos.
func (idx *LineIndex) OffsetToRunePos(offset int) Position {
	line, eff := idx.normalizedOffset(offset)
	start := idx.LineStart(line)
	return Position{Line: line, Col: columnInUnits(idx.textString(), start, eff, false)}
}

// OffsetToUTF16Pos converts a byte offset to a 0-based Position whose
// Col counts UTF-16 code units from the line start, so a non-BMP rune
// counts as 2. Clamping matches OffsetToBytePos.
func (idx *LineIndex) OffsetToUTF16Pos(offset int) Position {
	line, eff := idx.normalizedOffset(offset)
	start := idx.LineStart(line)
	return Position{Line: line, Col: columnInUnits(idx.textString(), start, eff, true)}
}

// BytePosToOffset converts a Position with a byte column back to a byte
// offset. The line and column are clamped to the line content, a column
// landing inside a multi-byte rune clamps down to the rune's start, and
// the result never falls between "\r" and "\n".
func (idx *LineIndex) BytePosToOffset(pos Position) int {
	line := idx.clampLine(pos.Line)
	start := idx.LineStart(line)
	end := idx.LineEnd(line)
	off := start + pos.Col
	if pos.Col < 0 || off < start {
		off = start
	}
	if off > end {
		off = end
	}
	return floorToRuneBoundary(idx.textString(), start, off)
}

// RunePosToOffset converts a Position with a rune column back to a byte
// offset. A column past the line content clamps to the line end (before
// any "\r" of a CRLF terminator).
func (idx *LineIndex) RunePosToOffset(pos Position) int {
	return idx.posToOffset(pos, false)
}

// UTF16PosToOffset converts a Position with a UTF-16 code-unit column
// back to a byte offset. A column in the middle of a surrogate pair
// (pointing at the second code unit of a non-BMP rune) clamps down to
// the start of that rune; a column past the line content clamps to the
// line end (before any "\r" of a CRLF terminator).
func (idx *LineIndex) UTF16PosToOffset(pos Position) int {
	return idx.posToOffset(pos, true)
}

func (idx *LineIndex) posToOffset(pos Position, utf16 bool) int {
	line := idx.clampLine(pos.Line)
	start := idx.LineStart(line)
	end := idx.LineEnd(line)
	if pos.Col <= 0 {
		return start
	}
	text := idx.textString()
	col := 0
	for i := start; i < end; {
		r, size := utf8.DecodeRuneInString(text[i:])
		if size <= 0 {
			size = 1
		}
		width := 1
		if utf16 {
			width = utf16Units(r)
		}
		// pos.Col == col is handled by the loop head for the first
		// rune and by returning after a full advance below; here
		// col < pos.Col <= col+width-1 with width == 2 means the
		// column points into the middle of a surrogate pair.
		if pos.Col < col+width {
			return i
		}
		col += width
		i += size
		if col == pos.Col {
			return i
		}
	}
	return end
}
