// Package codec converts NAV 2017 .txt object files between UTF-8
// (repository/editor) and the single-byte OEM/Windows encodings used by
// finsql.exe (CP866 and CP1251).
//
// The package has no external dependencies: the 128-entry mapping
// tables for bytes 0x80..0xFF are embedded in tables.go, and bytes
// 0x00..0x7F map to the identical Unicode code points in both encodings.
package codec

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// Canonical encoding names returned by NormalizeEncoding.
const (
	encUTF8   = "utf-8"
	encCP866  = "cp866"
	encCP1251 = "cp1251"
)

// Unrepresentable describes a single rune in the input string that has
// no representation in the target single-byte encoding.
type Unrepresentable struct {
	// Offset is the 0-based byte offset of Rune in the UTF-8 input string.
	Offset int
	// Rune is the unrepresentable character itself.
	Rune rune
}

// NormalizeEncoding canonicalizes an encoding name: it trims surrounding
// whitespace, lower-cases it, and resolves common aliases.
//
//	"" or "utf-8"/"utf8"                    -> "utf-8"
//	"cp866", "ibm866", "oem866", "866"      -> "cp866"
//	"cp1251", "windows-1251", "win1251", "1251" -> "cp1251"
//
// Hyphens and underscores are ignored, so e.g. "windows1251" and
// "ibm-866" are accepted as well. Any other value yields a descriptive
// error.
func NormalizeEncoding(enc string) (string, error) {
	key := strings.ToLower(strings.TrimSpace(enc))
	key = strings.ReplaceAll(key, "-", "")
	key = strings.ReplaceAll(key, "_", "")
	switch key {
	case "", "utf8":
		return encUTF8, nil
	case "cp866", "ibm866", "oem866", "866":
		return encCP866, nil
	case "cp1251", "windows1251", "win1251", "1251":
		return encCP1251, nil
	default:
		return "", fmt.Errorf("codec: unsupported encoding %q (supported: utf-8, cp866, cp1251)", enc)
	}
}

// Decode converts data encoded in enc to a UTF-8 string. The encoding
// name is normalized with NormalizeEncoding, so aliases are accepted.
//
// For "utf-8" the data is validated: invalid UTF-8 yields an error
// instead of silently returning a corrupt string.
//
// For "cp866" every byte 0x00..0xFF decodes losslessly. For "cp1251"
// every defined byte decodes 1-to-1; the single undefined byte 0x98
// decodes to utf8.RuneError (U+FFFD), matching Go's
// charmap.Windows1251 and the WHATWG encoding standard. Note that this
// mapping is lossy: U+FFFD cannot be encoded back to CP1251 (see
// Encode), so byte 0x98 does not round-trip.
func Decode(data []byte, enc string) (string, error) {
	norm, err := NormalizeEncoding(enc)
	if err != nil {
		return "", err
	}
	switch norm {
	case encUTF8:
		if !utf8.Valid(data) {
			return "", fmt.Errorf("codec: invalid UTF-8 data")
		}
		return string(data), nil
	case encCP866:
		return decodeSingleByte(data, cp866High), nil
	case encCP1251:
		return decodeSingleByte(data, cp1251High), nil
	default: // unreachable: NormalizeEncoding only returns the cases above
		return "", fmt.Errorf("codec: unsupported encoding %q", enc)
	}
}

func decodeSingleByte(data []byte, high [128]rune) string {
	var b strings.Builder
	b.Grow(len(data))
	for _, by := range data {
		if by < 0x80 {
			b.WriteByte(by)
			continue
		}
		r := high[by-0x80]
		if r == 0 { // undefined byte: only CP1251 0x98
			b.WriteRune(utf8.RuneError)
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// Encode converts the UTF-8 string s to bytes in enc. The encoding
// name is normalized with NormalizeEncoding, so aliases are accepted.
//
// For "utf-8", s is validated and returned as []byte(s).
//
// For "cp866"/"cp1251" every rune is encoded. If any rune cannot be
// represented in the target encoding, Encode collects ALL of them —
// one Unrepresentable per offending rune, with exact UTF-8 byte
// offsets — and returns (nil, unrep, nonNilError). Callers should
// inspect unrep whenever len(unrep) > 0 to report every problem at
// once; the returned byte slice is nil in that case, never a partial
// encoding with silent substitutions.
//
// Invalid UTF-8 in s is a programming error and yields a non-nil
// error with no unrepresentables, for every target encoding.
func Encode(s string, enc string) ([]byte, []Unrepresentable, error) {
	norm, err := NormalizeEncoding(enc)
	if err != nil {
		return nil, nil, err
	}
	if !utf8.ValidString(s) {
		return nil, nil, fmt.Errorf("codec: invalid UTF-8 input string")
	}
	switch norm {
	case encUTF8:
		return []byte(s), nil, nil
	case encCP866:
		return encodeSingleByte(s, cp866Reverse, norm)
	case encCP1251:
		return encodeSingleByte(s, cp1251Reverse, norm)
	default: // unreachable
		return nil, nil, fmt.Errorf("codec: unsupported encoding %q", enc)
	}
}

func encodeSingleByte(s string, reverse map[rune]byte, norm string) ([]byte, []Unrepresentable, error) {
	out := make([]byte, 0, len(s))
	var unrep []Unrepresentable
	for offset, r := range s {
		if r < 0x80 {
			out = append(out, byte(r))
			continue
		}
		if by, ok := reverse[r]; ok {
			out = append(out, by)
			continue
		}
		unrep = append(unrep, Unrepresentable{Offset: offset, Rune: r})
	}
	if len(unrep) > 0 {
		return nil, unrep, fmt.Errorf("codec: %d rune(s) cannot be represented in %s", len(unrep), norm)
	}
	return out, nil, nil
}
