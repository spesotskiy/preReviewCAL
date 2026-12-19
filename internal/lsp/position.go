package lsp

import "prereviewcal/internal/textpos"

// PositionEncoding is the unit in which Position.Character is counted.
type PositionEncoding string

const (
	PositionEncodingUTF8  PositionEncoding = "utf-8"
	PositionEncodingUTF16 PositionEncoding = "utf-16"
)

// Converter maps LSP positions to byte offsets and back for one text
// snapshot. Unknown encodings fall back to UTF-16, the LSP default.
type Converter struct {
	idx      *textpos.LineIndex
	encoding PositionEncoding
}

// NewConverter indexes text for conversion in the given encoding.
func NewConverter(text string, encoding PositionEncoding) *Converter {
	return newConverterWithIndex(textpos.NewLineIndex(text), encoding)
}

func newConverterWithIndex(idx *textpos.LineIndex, encoding PositionEncoding) *Converter {
	if encoding != PositionEncodingUTF8 {
		encoding = PositionEncodingUTF16
	}
	if idx == nil {
		idx = textpos.NewLineIndex("")
	}
	return &Converter{idx: idx, encoding: encoding}
}

// Encoding returns the encoding used for Character.
func (c *Converter) Encoding() PositionEncoding {
	return c.encoding
}

// PositionToOffset converts an LSP position to a byte offset. Out-of-range
// positions are clamped, as documented by package textpos.
func (c *Converter) PositionToOffset(pos Position) int {
	p := textpos.Position{Line: pos.Line, Col: pos.Character}
	if c.encoding == PositionEncodingUTF8 {
		return c.idx.BytePosToOffset(p)
	}
	return c.idx.UTF16PosToOffset(p)
}

// OffsetToPosition converts a byte offset to an LSP position.
func (c *Converter) OffsetToPosition(offset int) Position {
	var p textpos.Position
	if c.encoding == PositionEncodingUTF8 {
		p = c.idx.OffsetToBytePos(offset)
	} else {
		p = c.idx.OffsetToUTF16Pos(offset)
	}
	return Position{Line: p.Line, Character: p.Col}
}
