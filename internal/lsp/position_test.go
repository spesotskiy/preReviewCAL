package lsp

import (
	"testing"
	"unicode/utf8"
)

// positionText has Cyrillic (2-byte runes), a CRLF terminator, and an
// emoji (4 bytes, a UTF-16 surrogate pair) on line 1.
//
//	line 0: "привет" + "\r\n"  bytes 0..11, content ends at 12
//	line 1: "😀x"    + "\r\n"  bytes 14..18, content ends at 19
//	line 2: "ab"               bytes 21..22, end of text at 23
const positionText = "привет\r\n😀x\r\nab"

func TestConverterPositionToOffset(t *testing.T) {
	tests := []struct {
		name     string
		encoding PositionEncoding
		pos      Position
		want     int
	}{
		{"utf-8 start", PositionEncodingUTF8, Position{0, 0}, 0},
		{"utf-8 cyrillic byte column", PositionEncodingUTF8, Position{0, 6}, 6},
		{"utf-8 line end before CR", PositionEncodingUTF8, Position{0, 12}, 12},
		{"utf-8 past line end clamps before CR", PositionEncodingUTF8, Position{0, 99}, 12},
		{"utf-8 emoji start", PositionEncodingUTF8, Position{1, 0}, 14},
		{"utf-8 column inside emoji clamps to rune start", PositionEncodingUTF8, Position{1, 2}, 14},
		{"utf-8 after emoji", PositionEncodingUTF8, Position{1, 4}, 18},
		{"utf-8 line 1 end", PositionEncodingUTF8, Position{1, 5}, 19},
		{"utf-8 line 2 start", PositionEncodingUTF8, Position{2, 0}, 21},
		{"utf-8 end of text", PositionEncodingUTF8, Position{2, 2}, 23},
		{"utf-8 negative line clamps", PositionEncodingUTF8, Position{-1, 0}, 0},
		{"utf-8 line past end clamps", PositionEncodingUTF8, Position{50, 0}, 21},

		{"utf-16 start", PositionEncodingUTF16, Position{0, 0}, 0},
		{"utf-16 cyrillic unit column", PositionEncodingUTF16, Position{0, 3}, 6},
		{"utf-16 line end before CR", PositionEncodingUTF16, Position{0, 6}, 12},
		{"utf-16 past line end clamps before CR", PositionEncodingUTF16, Position{0, 99}, 12},
		{"utf-16 emoji start", PositionEncodingUTF16, Position{1, 0}, 14},
		{"utf-16 middle of surrogate pair clamps to rune start", PositionEncodingUTF16, Position{1, 1}, 14},
		{"utf-16 after surrogate pair", PositionEncodingUTF16, Position{1, 2}, 18},
		{"utf-16 line 1 end", PositionEncodingUTF16, Position{1, 3}, 19},
		{"utf-16 line 2 middle", PositionEncodingUTF16, Position{2, 1}, 22},
		{"utf-16 end of text", PositionEncodingUTF16, Position{2, 2}, 23},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := NewConverter(positionText, tt.encoding)
			if got := c.PositionToOffset(tt.pos); got != tt.want {
				t.Fatalf("PositionToOffset(%+v) = %d, want %d", tt.pos, got, tt.want)
			}
		})
	}
}

func TestConverterOffsetToPosition(t *testing.T) {
	tests := []struct {
		name     string
		encoding PositionEncoding
		offset   int
		want     Position
	}{
		{"utf-8 start", PositionEncodingUTF8, 0, Position{0, 0}},
		{"utf-8 cyrillic", PositionEncodingUTF8, 6, Position{0, 6}},
		{"utf-8 at CR", PositionEncodingUTF8, 12, Position{0, 12}},
		{"utf-8 at LF collapses to line end", PositionEncodingUTF8, 13, Position{0, 12}},
		{"utf-8 line 1 start", PositionEncodingUTF8, 14, Position{1, 0}},
		{"utf-8 inside emoji clamps to rune start", PositionEncodingUTF8, 16, Position{1, 0}},
		{"utf-8 after emoji", PositionEncodingUTF8, 18, Position{1, 4}},
		{"utf-8 end of text", PositionEncodingUTF8, 23, Position{2, 2}},
		{"utf-8 beyond text clamps", PositionEncodingUTF8, 99, Position{2, 2}},

		{"utf-16 cyrillic", PositionEncodingUTF16, 6, Position{0, 3}},
		{"utf-16 at CR", PositionEncodingUTF16, 12, Position{0, 6}},
		{"utf-16 line 1 start", PositionEncodingUTF16, 14, Position{1, 0}},
		{"utf-16 inside emoji clamps to rune start", PositionEncodingUTF16, 16, Position{1, 0}},
		{"utf-16 after emoji counts surrogate pair as two", PositionEncodingUTF16, 18, Position{1, 2}},
		{"utf-16 line 1 end", PositionEncodingUTF16, 19, Position{1, 3}},
		{"utf-16 end of text", PositionEncodingUTF16, 23, Position{2, 2}},
		{"utf-16 negative clamps", PositionEncodingUTF16, -5, Position{0, 0}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := NewConverter(positionText, tt.encoding)
			if got := c.OffsetToPosition(tt.offset); got != tt.want {
				t.Fatalf("OffsetToPosition(%d) = %+v, want %+v", tt.offset, got, tt.want)
			}
		})
	}
}

func TestConverterRoundTripAtCharacterBoundaries(t *testing.T) {
	for _, enc := range []PositionEncoding{PositionEncodingUTF8, PositionEncodingUTF16} {
		c := NewConverter(positionText, enc)
		for off := 0; off <= len(positionText); off++ {
			if off < len(positionText) {
				if positionText[off] == '\n' || !utf8.RuneStart(positionText[off]) {
					continue
				}
			}
			pos := c.OffsetToPosition(off)
			if back := c.PositionToOffset(pos); back != off {
				t.Errorf("%s: offset %d -> %+v -> %d", enc, off, pos, back)
			}
		}
	}
}

func TestConverterUnknownEncodingFallsBackToUTF16(t *testing.T) {
	c := NewConverter(positionText, "utf-32")
	if c.Encoding() != PositionEncodingUTF16 {
		t.Fatalf("Encoding() = %q, want utf-16", c.Encoding())
	}
}
