package textpos

import (
	"testing"
)

// betweenCRLF reports whether off falls strictly between '\r' and '\n'.
func betweenCRLF(text string, off int) bool {
	return off > 0 && off < len(text) && text[off-1] == '\r' && text[off] == '\n'
}

// isRuneBoundary reports whether off is the start of a rune (or len(text)).
func isRuneBoundary(text string, off int) bool {
	if off < 0 || off > len(text) {
		return false
	}
	for i := range text {
		if i == off {
			return true
		}
	}
	return off == len(text)
}

// expectedRoundTrip is the offset PosToOffset(OffsetToPos(off)) must
// return for a rune-boundary off: only the '\n' of a CRLF pair moves,
// collapsing to the '\r' (the logical line end before it).
func expectedRoundTrip(text string, off int) int {
	if betweenCRLF(text, off) {
		return off - 1
	}
	return off
}

func TestLineIndexStructure(t *testing.T) {
	tests := []struct {
		name      string
		text      string
		lineCount int
		starts    []int
		ends      []int
	}{
		{"empty", "", 1, []int{0}, []int{0}},
		{"no newline", "abc", 1, []int{0}, []int{3}},
		{"trailing LF", "abc\n", 2, []int{0, 4}, []int{3, 4}},
		{"LF lines", "abc\ndef", 2, []int{0, 4}, []int{3, 7}},
		{"trailing CRLF", "abc\r\ndef\r\n", 3, []int{0, 5, 10}, []int{3, 8, 10}},
		{"single LF", "\n", 2, []int{0, 1}, []int{0, 1}},
		{"single CRLF", "\r\n", 2, []int{0, 2}, []int{0, 2}},
		{"blank lines", "a\n\nb\n", 4, []int{0, 2, 3, 5}, []int{1, 2, 4, 5}},
		{"lone CR is content", "a\rb", 1, []int{0}, []int{3}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			idx := NewLineIndex(tc.text)
			if got := idx.LineCount(); got != tc.lineCount {
				t.Errorf("LineCount() = %d, want %d", got, tc.lineCount)
			}
			for line := 0; line < tc.lineCount; line++ {
				if got := idx.LineStart(line); got != tc.starts[line] {
					t.Errorf("LineStart(%d) = %d, want %d", line, got, tc.starts[line])
				}
				if got := idx.LineEnd(line); got != tc.ends[line] {
					t.Errorf("LineEnd(%d) = %d, want %d", line, got, tc.ends[line])
				}
			}
			// Out-of-range lines clamp to the first/last line.
			if got := idx.LineStart(-1); got != tc.starts[0] {
				t.Errorf("LineStart(-1) = %d, want %d", got, tc.starts[0])
			}
			if got := idx.LineEnd(-5); got != tc.ends[0] {
				t.Errorf("LineEnd(-5) = %d, want %d", got, tc.ends[0])
			}
			last := tc.lineCount - 1
			if got := idx.LineStart(999); got != tc.starts[last] {
				t.Errorf("LineStart(999) = %d, want %d", got, tc.starts[last])
			}
			if got := idx.LineEnd(999); got != tc.ends[last] {
				t.Errorf("LineEnd(999) = %d, want %d", got, tc.ends[last])
			}
		})
	}
}

func TestLineOfOffsetAnd1Based(t *testing.T) {
	// "ab\r\ncd\nef": a0 b1 \r2 \n3 c4 d5 \n6 e7 f8, starts [0 4 7].
	idx := NewLineIndex("ab\r\ncd\nef")
	tests := []struct {
		offset int
		line0  int
		line1  int
	}{
		{-10, 0, 1}, {0, 0, 1}, {1, 0, 1},
		{2, 0, 1},                       // '\r' of CRLF belongs to line 0
		{3, 0, 1},                       // '\n' of CRLF belongs to line 0
		{4, 1, 2}, {5, 1, 2}, {6, 1, 2}, // '\n' belongs to line 1
		{7, 2, 3}, {8, 2, 3}, {9, 2, 3}, // len(text)
		{999, 2, 3},
	}
	for _, tc := range tests {
		if got := idx.LineOfOffset(tc.offset); got != tc.line0 {
			t.Errorf("LineOfOffset(%d) = %d, want %d", tc.offset, got, tc.line0)
		}
		if got := idx.Line1Based(tc.offset); got != tc.line1 {
			t.Errorf("Line1Based(%d) = %d, want %d", tc.offset, got, tc.line1)
		}
	}

	// Trailing terminator: offset == len is the final empty line.
	idx = NewLineIndex("ab\n")
	if got := idx.Line1Based(3); got != 2 {
		t.Errorf("Line1Based(len) on %q = %d, want 2", "ab\\n", got)
	}
	if got := idx.Line1Based(2); got != 1 {
		t.Errorf("Line1Based('\\n') = %d, want 1", got)
	}

	// Empty text: always line 0 / 1.
	idx = NewLineIndex("")
	for _, off := range []int{-3, 0, 5} {
		if got := idx.LineOfOffset(off); got != 0 {
			t.Errorf("empty LineOfOffset(%d) = %d, want 0", off, got)
		}
		if got := idx.Line1Based(off); got != 1 {
			t.Errorf("empty Line1Based(%d) = %d, want 1", off, got)
		}
	}
}

func TestASCIIRoundTripEveryOffset(t *testing.T) {
	text := "ab\ncd\r\nef\n\ngh"
	idx := NewLineIndex(text)
	for off := 0; off <= len(text); off++ {
		want := expectedRoundTrip(text, off)

		bytePos := idx.OffsetToBytePos(off)
		if got := idx.BytePosToOffset(bytePos); got != want {
			t.Errorf("offset %d: BytePos %v round-trips to %d, want %d", off, bytePos, got, want)
		}
		runePos := idx.OffsetToRunePos(off)
		if got := idx.RunePosToOffset(runePos); got != want {
			t.Errorf("offset %d: RunePos %v round-trips to %d, want %d", off, runePos, got, want)
		}
		utf16Pos := idx.OffsetToUTF16Pos(off)
		if got := idx.UTF16PosToOffset(utf16Pos); got != want {
			t.Errorf("offset %d: UTF16Pos %v round-trips to %d, want %d", off, utf16Pos, got, want)
		}
		// ASCII: all three columns coincide.
		if bytePos != runePos || bytePos != utf16Pos {
			t.Errorf("offset %d: positions differ byte=%v rune=%v utf16=%v", off, bytePos, runePos, utf16Pos)
		}
	}

	// Explicit CRLF clamp: offsets of '\r' (5) and '\n' (6) on line 1
	// ("cd", starts at 3) both give the logical end, col 2.
	for _, off := range []int{5, 6} {
		if got := idx.OffsetToBytePos(off); got != (Position{Line: 1, Col: 2}) {
			t.Errorf("OffsetToBytePos(%d) = %v, want {1 2}", off, got)
		}
	}
	// A column past CRLF content clamps before '\r', never between.
	if got := idx.BytePosToOffset(Position{Line: 1, Col: 999}); got != 5 {
		t.Errorf("BytePosToOffset({1 999}) = %d, want 5 (before \\r)", got)
	}
}

func TestCyrillicColumnsAndRoundTrip(t *testing.T) {
	// 24 ASCII bytes of prefix, then Тест (2 bytes/rune), space,
	// № (3 bytes, U+2116), '1', '];'. All runes are BMP, so rune and
	// UTF-16 columns agree while byte columns run ahead.
	text := "CaptionML=[ENU=Test;RUS=Тест №1];\r\nCaptionML=[RUS=Второй];"
	idx := NewLineIndex(text)

	tests := []struct {
		offset            int
		byteCol           int
		runeCol, utf16Col int
	}{
		{0, 0, 0, 0},
		{24, 24, 24, 24}, // Т
		{26, 26, 25, 25}, // е
		{32, 32, 28, 28}, // space
		{33, 33, 29, 29}, // №
		{36, 36, 30, 30}, // '1'
		{37, 37, 31, 31}, // ']'
		{39, 39, 33, 33}, // '\r': logical line end
		{40, 39, 33, 33}, // '\n' of CRLF: clamped to logical end
	}
	for _, tc := range tests {
		pos := Position{Line: 0, Col: tc.byteCol}
		if got := idx.OffsetToBytePos(tc.offset); got != pos {
			t.Errorf("OffsetToBytePos(%d) = %v, want %v", tc.offset, got, pos)
		}
		if got := idx.OffsetToRunePos(tc.offset); got != (Position{Line: 0, Col: tc.runeCol}) {
			t.Errorf("OffsetToRunePos(%d) = %v, want col %d", tc.offset, got, tc.runeCol)
		}
		if got := idx.OffsetToUTF16Pos(tc.offset); got != (Position{Line: 0, Col: tc.utf16Col}) {
			t.Errorf("OffsetToUTF16Pos(%d) = %v, want col %d", tc.offset, got, tc.utf16Col)
		}
	}
	// Reverse conversions at the same spots.
	reverse := []struct {
		pos  Position
		fn   func(Position) int
		want int
	}{
		{Position{0, 24}, idx.BytePosToOffset, 24},
		{Position{0, 26}, idx.BytePosToOffset, 26},
		{Position{0, 33}, idx.BytePosToOffset, 33},
		{Position{0, 25}, idx.RunePosToOffset, 26},
		{Position{0, 29}, idx.RunePosToOffset, 33},
		{Position{0, 25}, idx.UTF16PosToOffset, 26},
		{Position{0, 33}, idx.UTF16PosToOffset, 39},
		{Position{0, 999}, idx.RunePosToOffset, 39}, // clamp before '\r'
	}
	for _, tc := range reverse {
		if got := tc.fn(tc.pos); got != tc.want {
			t.Errorf("posToOffset(%v) = %d, want %d", tc.pos, got, tc.want)
		}
	}

	// Round-trip at every rune boundary of the whole text.
	boundaries := []int{}
	for i := range text {
		boundaries = append(boundaries, i)
	}
	boundaries = append(boundaries, len(text))
	for _, off := range boundaries {
		want := expectedRoundTrip(text, off)
		if got := idx.BytePosToOffset(idx.OffsetToBytePos(off)); got != want {
			t.Errorf("byte round-trip %d -> %d, want %d", off, got, want)
		}
		if got := idx.RunePosToOffset(idx.OffsetToRunePos(off)); got != want {
			t.Errorf("rune round-trip %d -> %d, want %d", off, got, want)
		}
		if got := idx.UTF16PosToOffset(idx.OffsetToUTF16Pos(off)); got != want {
			t.Errorf("utf16 round-trip %d -> %d, want %d", off, got, want)
		}
	}
}

func TestNonBMPColumnsAndRoundTrip(t *testing.T) {
	// A(1B) 🔧(4B) Тест(8B) 📌(4B) 😀(4B) z(1B) = 22 bytes,
	// 9 runes, 12 UTF-16 units on line 0.
	text := "A🔧Тест📌😀z\r\nsecond\nend"
	idx := NewLineIndex(text)

	tests := []struct {
		offset           int
		byteCol, runeCol int
		utf16Col         int
	}{
		{0, 0, 0, 0},    // A
		{1, 1, 1, 1},    // 🔧
		{5, 5, 2, 3},    // Т
		{13, 13, 6, 7},  // 📌
		{17, 17, 7, 9},  // 😀
		{21, 21, 8, 11}, // z
		{22, 22, 9, 12}, // '\r': logical end
		{23, 22, 9, 12}, // '\n' of CRLF: clamped
	}
	for _, tc := range tests {
		if got := idx.OffsetToBytePos(tc.offset); got != (Position{0, tc.byteCol}) {
			t.Errorf("OffsetToBytePos(%d) = %v, want col %d", tc.offset, got, tc.byteCol)
		}
		if got := idx.OffsetToRunePos(tc.offset); got != (Position{0, tc.runeCol}) {
			t.Errorf("OffsetToRunePos(%d) = %v, want col %d", tc.offset, got, tc.runeCol)
		}
		if got := idx.OffsetToUTF16Pos(tc.offset); got != (Position{0, tc.utf16Col}) {
			t.Errorf("OffsetToUTF16Pos(%d) = %v, want col %d", tc.offset, got, tc.utf16Col)
		}
	}

	// One emoji advances byte col by 4, rune col by 1, UTF-16 col by 2.
	atEmoji := idx.OffsetToBytePos(1)
	afterEmoji := idx.OffsetToBytePos(5)
	if d := afterEmoji.Col - atEmoji.Col; d != 4 {
		t.Errorf("byte advance over 🔧 = %d, want 4", d)
	}
	if d := idx.OffsetToRunePos(5).Col - idx.OffsetToRunePos(1).Col; d != 1 {
		t.Errorf("rune advance over 🔧 = %d, want 1", d)
	}
	if d := idx.OffsetToUTF16Pos(5).Col - idx.OffsetToUTF16Pos(1).Col; d != 2 {
		t.Errorf("utf16 advance over 🔧 = %d, want 2", d)
	}

	// Reverse conversions, including a column exactly at a line end.
	reverse := []struct {
		pos  Position
		fn   func(Position) int
		want int
	}{
		{Position{0, 3}, idx.UTF16PosToOffset, 5},
		{Position{0, 7}, idx.UTF16PosToOffset, 13},
		{Position{0, 9}, idx.UTF16PosToOffset, 17},
		{Position{0, 12}, idx.UTF16PosToOffset, 22},
		{Position{0, 2}, idx.RunePosToOffset, 5},
		{Position{0, 9}, idx.RunePosToOffset, 22},
		{Position{0, 22}, idx.BytePosToOffset, 22},
	}
	for _, tc := range reverse {
		if got := tc.fn(tc.pos); got != tc.want {
			t.Errorf("posToOffset(%v) = %d, want %d", tc.pos, got, tc.want)
		}
	}

	// Round-trip at every rune boundary.
	boundaries := []int{}
	for i := range text {
		boundaries = append(boundaries, i)
	}
	boundaries = append(boundaries, len(text))
	for _, off := range boundaries {
		want := expectedRoundTrip(text, off)
		if got := idx.BytePosToOffset(idx.OffsetToBytePos(off)); got != want {
			t.Errorf("byte round-trip %d -> %d, want %d", off, got, want)
		}
		if got := idx.RunePosToOffset(idx.OffsetToRunePos(off)); got != want {
			t.Errorf("rune round-trip %d -> %d, want %d", off, got, want)
		}
		if got := idx.UTF16PosToOffset(idx.OffsetToUTF16Pos(off)); got != want {
			t.Errorf("utf16 round-trip %d -> %d, want %d", off, got, want)
		}
	}
}

func TestEOFVariants(t *testing.T) {
	tests := []struct {
		name        string
		text        string
		lineCount   int
		eofPos      Position // byte/rune/utf16 position at len(text) (ASCII)
		eofLine1    int
		lastLineEnd int
	}{
		{"no trailing newline", "ab\ncd", 2, Position{1, 2}, 2, 5},
		{"trailing LF", "ab\ncd\n", 3, Position{2, 0}, 3, 6},
		{"trailing CRLF", "ab\r\ncd\r\n", 3, Position{2, 0}, 3, 8},
		{"empty", "", 1, Position{0, 0}, 1, 0},
		{"single line no newline", "abc", 1, Position{0, 3}, 1, 3},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			idx := NewLineIndex(tc.text)
			if got := idx.LineCount(); got != tc.lineCount {
				t.Errorf("LineCount() = %d, want %d", got, tc.lineCount)
			}
			off := len(tc.text)
			if got := idx.OffsetToBytePos(off); got != tc.eofPos {
				t.Errorf("OffsetToBytePos(len) = %v, want %v", got, tc.eofPos)
			}
			if got := idx.Line1Based(off); got != tc.eofLine1 {
				t.Errorf("Line1Based(len) = %d, want %d", got, tc.eofLine1)
			}
			if got := idx.LineEnd(tc.lineCount - 1); got != tc.lastLineEnd {
				t.Errorf("LineEnd(last) = %d, want %d", got, tc.lastLineEnd)
			}
			// EOF position converts back to len(text).
			if got := idx.BytePosToOffset(tc.eofPos); got != off {
				t.Errorf("BytePosToOffset(EOF pos) = %d, want %d", got, off)
			}
		})
	}

	// Trailing CRLF: a column past line 1 content clamps before '\r' (6),
	// never to the '\n' (7).
	idx := NewLineIndex("ab\r\ncd\r\n")
	if got := idx.BytePosToOffset(Position{Line: 1, Col: 999}); got != 6 {
		t.Errorf("BytePosToOffset past CRLF content = %d, want 6", got)
	}
	if got := idx.OffsetToBytePos(7); got != (Position{Line: 1, Col: 2}) {
		t.Errorf("OffsetToBytePos('\\n' of CRLF) = %v, want {1 2}", got)
	}
}

func TestEmptyString(t *testing.T) {
	idx := NewLineIndex("")
	if idx.LineCount() != 1 {
		t.Errorf("LineCount() = %d, want 1", idx.LineCount())
	}
	for _, off := range []int{-10, 0, 50} {
		for name, pos := range map[string]Position{
			"byte":  idx.OffsetToBytePos(off),
			"rune":  idx.OffsetToRunePos(off),
			"utf16": idx.OffsetToUTF16Pos(off),
		} {
			if pos != (Position{Line: 0, Col: 0}) {
				t.Errorf("%s pos for offset %d = %v, want {0 0}", name, off, pos)
			}
		}
	}
	for _, pos := range []Position{{0, 0}, {-1, -5}, {999, 999}, {0, 10}} {
		if got := idx.BytePosToOffset(pos); got != 0 {
			t.Errorf("BytePosToOffset(%v) = %d, want 0", pos, got)
		}
		if got := idx.RunePosToOffset(pos); got != 0 {
			t.Errorf("RunePosToOffset(%v) = %d, want 0", pos, got)
		}
		if got := idx.UTF16PosToOffset(pos); got != 0 {
			t.Errorf("UTF16PosToOffset(%v) = %d, want 0", pos, got)
		}
	}
	if got := idx.Line1Based(0); got != 1 {
		t.Errorf("Line1Based(0) = %d, want 1", got)
	}
	if idx.LineStart(0) != 0 || idx.LineEnd(0) != 0 {
		t.Errorf("LineStart/LineEnd = %d/%d, want 0/0", idx.LineStart(0), idx.LineEnd(0))
	}
}

func TestOutOfBoundsClamping(t *testing.T) {
	text := "ab\r\ncd" // starts [0 4], ends [2 6], len 6
	idx := NewLineIndex(text)

	// Out-of-range offsets clamp to the first/last content position.
	for _, off := range []int{-10, -1} {
		if got := idx.OffsetToBytePos(off); got != (Position{0, 0}) {
			t.Errorf("OffsetToBytePos(%d) = %v, want {0 0}", off, got)
		}
		if got := idx.Line1Based(off); got != 1 {
			t.Errorf("Line1Based(%d) = %d, want 1", off, got)
		}
	}
	for _, off := range []int{len(text), len(text) + 50} {
		if got := idx.OffsetToBytePos(off); got != (Position{1, 2}) {
			t.Errorf("OffsetToBytePos(%d) = %v, want {1 2}", off, got)
		}
		if got := idx.OffsetToUTF16Pos(off); got != (Position{1, 2}) {
			t.Errorf("OffsetToUTF16Pos(%d) = %v, want {1 2}", off, got)
		}
		if got := idx.Line1Based(off); got != 2 {
			t.Errorf("Line1Based(%d) = %d, want 2", off, got)
		}
	}

	// Out-of-range positions clamp per component.
	tests := []struct {
		pos  Position
		want int
	}{
		{Position{-1, -5}, 0},
		{Position{-1, 1}, 1},
		{Position{0, -5}, 0},
		{Position{0, 999}, 2}, // before '\r', never between \r\n
		{Position{1, 999}, 6},
		{Position{999, 0}, 4}, // start of last line
		{Position{999, 999}, 6},
		{Position{999, -5}, 4},
	}
	for _, tc := range tests {
		if got := idx.BytePosToOffset(tc.pos); got != tc.want {
			t.Errorf("BytePosToOffset(%v) = %d, want %d", tc.pos, got, tc.want)
		}
		if got := idx.RunePosToOffset(tc.pos); got != tc.want {
			t.Errorf("RunePosToOffset(%v) = %d, want %d", tc.pos, got, tc.want)
		}
		if got := idx.UTF16PosToOffset(tc.pos); got != tc.want {
			t.Errorf("UTF16PosToOffset(%v) = %d, want %d", tc.pos, got, tc.want)
		}
		if betweenCRLF(text, tc.want) {
			t.Fatalf("test expectation %d is between CRLF", tc.want)
		}
	}
}

func TestMidSurrogateAndMidRune(t *testing.T) {
	// A0 🔧1-4 Тест5-12 📌13-16 \r17 \n18
	text := "A🔧Тест📌\r\n"
	idx := NewLineIndex(text)

	// UTF-16 columns 2 and 8 point at the second code unit of 🔧 and
	// 📌 respectively. They clamp DOWN to the start of the rune:
	// 🔧 starts at UTF-16 col 1 / byte 1, 📌 at col 7 / byte 13.
	if got := idx.UTF16PosToOffset(Position{Line: 0, Col: 2}); got != 1 {
		t.Errorf("UTF16PosToOffset(mid-🔧) = %d, want 1 (rune start)", got)
	}
	if got := idx.UTF16PosToOffset(Position{Line: 0, Col: 8}); got != 13 {
		t.Errorf("UTF16PosToOffset(mid-📌) = %d, want 13 (rune start)", got)
	}

	// Byte offsets inside a multi-byte rune clamp down to its start in
	// every OffsetTo* conversion.
	midTests := []struct {
		offset   int
		bytePos  Position
		runePos  Position
		utf16Pos Position
	}{
		{2, Position{0, 1}, Position{0, 1}, Position{0, 1}},   // inside 🔧
		{3, Position{0, 1}, Position{0, 1}, Position{0, 1}},   // inside 🔧
		{4, Position{0, 1}, Position{0, 1}, Position{0, 1}},   // last byte of 🔧
		{6, Position{0, 5}, Position{0, 2}, Position{0, 3}},   // inside Т
		{14, Position{0, 13}, Position{0, 6}, Position{0, 7}}, // inside 📌
	}
	for _, tc := range midTests {
		if got := idx.OffsetToBytePos(tc.offset); got != tc.bytePos {
			t.Errorf("OffsetToBytePos(%d) = %v, want %v", tc.offset, got, tc.bytePos)
		}
		if got := idx.OffsetToRunePos(tc.offset); got != tc.runePos {
			t.Errorf("OffsetToRunePos(%d) = %v, want %v", tc.offset, got, tc.runePos)
		}
		if got := idx.OffsetToUTF16Pos(tc.offset); got != tc.utf16Pos {
			t.Errorf("OffsetToUTF16Pos(%d) = %v, want %v", tc.offset, got, tc.utf16Pos)
		}
	}

	// Byte columns inside a rune clamp down the same way.
	if got := idx.BytePosToOffset(Position{Line: 0, Col: 2}); got != 1 {
		t.Errorf("BytePosToOffset(inside 🔧) = %d, want 1", got)
	}
	if got := idx.BytePosToOffset(Position{Line: 0, Col: 6}); got != 5 {
		t.Errorf("BytePosToOffset(inside Т) = %d, want 5", got)
	}
	if got := idx.BytePosToOffset(Position{Line: 0, Col: 14}); got != 13 {
		t.Errorf("BytePosToOffset(inside 📌) = %d, want 13", got)
	}
}

// TestNeverSplits sweeps hostile inputs and asserts every result is a
// rune boundary, never between '\r' and '\n', and never panics.
func TestNeverSplits(t *testing.T) {
	text := "A🔧Тест №1\r\n📌😀z\nend"
	idx := NewLineIndex(text)
	for off := -10; off <= len(text)+50; off++ {
		results := []int{
			idx.BytePosToOffset(idx.OffsetToBytePos(off)),
			idx.RunePosToOffset(idx.OffsetToRunePos(off)),
			idx.UTF16PosToOffset(idx.OffsetToUTF16Pos(off)),
		}
		for _, got := range results {
			if betweenCRLF(text, got) {
				t.Errorf("offset %d converted to %d, between CRLF", off, got)
			}
			if !isRuneBoundary(text, got) {
				t.Errorf("offset %d converted to %d, inside a rune", off, got)
			}
		}
	}
	for line := -2; line <= 5; line++ {
		for col := -2; col <= 20; col++ {
			pos := Position{Line: line, Col: col}
			results := []int{
				idx.BytePosToOffset(pos),
				idx.RunePosToOffset(pos),
				idx.UTF16PosToOffset(pos),
			}
			for _, got := range results {
				if betweenCRLF(text, got) {
					t.Errorf("pos %v converted to %d, between CRLF", pos, got)
				}
				if !isRuneBoundary(text, got) {
					t.Errorf("pos %v converted to %d, inside a rune", pos, got)
				}
				if got < 0 || got > len(text) {
					t.Errorf("pos %v converted to %d, out of range [0,%d]", pos, got, len(text))
				}
			}
		}
	}
	{
	}
}

func TestNilIndex(t *testing.T) {
	var idx *LineIndex
	if idx.LineCount() != 1 {
		t.Errorf("nil LineCount() = %d, want 1", idx.LineCount())
	}
	if idx.LineStart(3) != 0 || idx.LineEnd(3) != 0 {
		t.Errorf("nil LineStart/LineEnd = %d/%d, want 0/0", idx.LineStart(3), idx.LineEnd(3))
	}
	if idx.LineOfOffset(10) != 0 || idx.Line1Based(10) != 1 {
		t.Errorf("nil LineOfOffset/Line1Based = %d/%d, want 0/1", idx.LineOfOffset(10), idx.Line1Based(10))
	}
	if got := idx.OffsetToUTF16Pos(10); got != (Position{0, 0}) {
		t.Errorf("nil OffsetToUTF16Pos = %v, want {0 0}", got)
	}
	if got := idx.UTF16PosToOffset(Position{Line: 2, Col: 5}); got != 0 {
		t.Errorf("nil UTF16PosToOffset = %d, want 0", got)
	}
}
