package codec

import (
	"bytes"
	"reflect"
	"testing"
	"unicode/utf8"
)

func TestCP866RoundTripAll256Bytes(t *testing.T) {
	data := make([]byte, 256)
	for i := range data {
		data[i] = byte(i)
	}
	s, err := Decode(data, "cp866")
	if err != nil {
		t.Fatalf("Decode(cp866, all bytes): %v", err)
	}
	if len([]rune(s)) != 256 {
		t.Fatalf("Decode(cp866) produced %d runes, want 256", len([]rune(s)))
	}
	back, unrep, err := Encode(s, "cp866")
	if err != nil || len(unrep) != 0 {
		t.Fatalf("Encode(cp866): err=%v unrep=%v", err, unrep)
	}
	if !bytes.Equal(back, data) {
		t.Fatalf("CP866 round-trip mismatch:\n got % x\nwant % x", back, data)
	}
}

func TestCP866KeyCodePoints(t *testing.T) {
	cases := map[byte]rune{
		0x80: 'А', 0x9F: 'Я', 0xA0: 'а', 0xEF: 'я',
		0xF0: 'Ё', 0xF1: 'ё', 0xF2: 'Є', 0xF3: 'є', 0xF4: 'Ї', 0xF5: 'ї', 0xF6: 'Ў', 0xF7: 'ў',
		0xF8: '°', 0xF9: '∙', 0xFA: '·', 0xFB: '√', 0xFC: '№', 0xFD: '¤', 0xFE: '■',
		0xFF: '\u00A0', // NBSP
		0xB3: '│', 0xC4: '─',
	}
	for b, want := range cases {
		s, err := Decode([]byte{b}, "cp866")
		if err != nil {
			t.Fatalf("Decode(0x%02X, cp866): %v", b, err)
		}
		if s != string(want) {
			t.Errorf("CP866 byte 0x%02X decoded to %q (U+%04X), want %q (U+%04X)", b, s, []rune(s)[0], want, want)
		}
		back, unrep, err := Encode(string(want), "cp866")
		if err != nil || len(unrep) != 0 || !bytes.Equal(back, []byte{b}) {
			t.Errorf("CP866 rune %q (U+%04X) encoded to % x, err=%v unrep=%v; want [%02X]", want, want, back, err, unrep, b)
		}
	}
}

func TestCP1251RoundTripDefinedBytes(t *testing.T) {
	for b := 0; b < 256; b++ {
		if byte(b) == 0x98 {
			continue // undefined, tested separately
		}
		in := []byte{byte(b)}
		s, err := Decode(in, "cp1251")
		if err != nil {
			t.Fatalf("Decode(0x%02X, cp1251): %v", b, err)
		}
		back, unrep, err := Encode(s, "cp1251")
		if err != nil || len(unrep) != 0 {
			t.Fatalf("Encode(0x%02X decoded, cp1251): err=%v unrep=%v", b, err, unrep)
		}
		if !bytes.Equal(back, in) {
			t.Fatalf("CP1251 byte 0x%02X round-trip: got % x", b, back)
		}
	}
}

func TestCP1251UndefinedByte0x98(t *testing.T) {
	s, err := Decode([]byte{0x98}, "cp1251")
	if err != nil {
		t.Fatalf("Decode(0x98, cp1251): %v", err)
	}
	if s != string(utf8.RuneError) {
		t.Fatalf("Decode(0x98, cp1251) = %q (U+%04X), want U+FFFD", s, []rune(s)[0])
	}
	// U+FFFD must NOT encode back to 0x98: it is unrepresentable.
	out, unrep, err := Encode(string(utf8.RuneError), "cp1251")
	if err == nil {
		t.Fatal("Encode(U+FFFD, cp1251): expected error, got nil")
	}
	if out != nil {
		t.Fatalf("Encode(U+FFFD, cp1251) = % x, want nil", out)
	}
	want := []Unrepresentable{{Offset: 0, Rune: utf8.RuneError}}
	if !reflect.DeepEqual(unrep, want) {
		t.Fatalf("Encode(U+FFFD, cp1251) unrep = %v, want %v", unrep, want)
	}
	// Surrounding defined bytes still decode/encode around 0x98.
	s, err = Decode([]byte{'A', 0x98, 'B'}, "cp1251")
	if err != nil || s != "A\uFFFDB" {
		t.Fatalf("Decode(A,0x98,B) = %q, err=%v", s, err)
	}
}

func TestCP1251KeyCodePoints(t *testing.T) {
	cases := map[byte]rune{
		0x80: 'Ђ', 0x88: '€', 0xA8: 'Ё', 0xB8: 'ё', 0xB9: '№',
		0xAB: '«', 0xBB: '»', 0x96: '–', 0x97: '—',
		0xC0: 'А', 0xFF: 'я', 0xA0: '\u00A0',
	}
	for b, want := range cases {
		s, err := Decode([]byte{b}, "cp1251")
		if err != nil {
			t.Fatalf("Decode(0x%02X, cp1251): %v", b, err)
		}
		if s != string(want) {
			t.Errorf("CP1251 byte 0x%02X decoded to %q (U+%04X), want %q (U+%04X)", b, s, []rune(s)[0], want, want)
		}
		back, unrep, err := Encode(string(want), "cp1251")
		if err != nil || len(unrep) != 0 || !bytes.Equal(back, []byte{b}) {
			t.Errorf("CP1251 rune %q (U+%04X) encoded to % x, err=%v unrep=%v; want [%02X]", want, want, back, err, unrep, b)
		}
	}
}

func TestNAVSnippetRoundTripAllEncodings(t *testing.T) {
	s := "OBJECT Codeunit 50000 Test;\r\n" +
		"OBJECT-PROPERTIES\r\n" +
		"CaptionML=[ENU=Proceed?;RUS=Продолжить операцию №1?];\r\n" +
		"BEGIN\r\nEND.\r\n"
	for _, enc := range []string{"utf-8", "cp866", "cp1251"} {
		data, unrep, err := Encode(s, enc)
		if err != nil || len(unrep) != 0 {
			t.Fatalf("Encode(snippet, %s): err=%v unrep=%v", enc, err, unrep)
		}
		if enc != "utf-8" && bytes.Equal(data, []byte(s)) {
			t.Errorf("Encode(snippet, %s) unexpectedly equals UTF-8 bytes", enc)
		}
		back, err := Decode(data, enc)
		if err != nil {
			t.Fatalf("Decode(snippet, %s): %v", enc, err)
		}
		if back != s {
			t.Errorf("Round-trip via %s mismatch (CRLF preserved):\n got %q\nwant %q", enc, back, s)
		}
		data2, _, err := Encode(back, enc)
		if err != nil || !bytes.Equal(data2, data) {
			t.Errorf("Second Encode via %s differs: err=%v", enc, err)
		}
	}
}

func TestNormalizeEncodingAliases(t *testing.T) {
	cases := map[string]string{
		"":             "utf-8",
		"utf-8":        "utf-8",
		"utf8":         "utf-8",
		"UTF-8":        "utf-8",
		"  Utf8  ":     "utf-8",
		"cp866":        "cp866",
		"CP866":        "cp866",
		"ibm866":       "cp866",
		"oem866":       "cp866",
		"866":          "cp866",
		"cp1251":       "cp1251",
		"windows-1251": "cp1251",
		"Windows-1251": "cp1251",
		"win1251":      "cp1251",
		"1251":         "cp1251",
	}
	for in, want := range cases {
		got, err := NormalizeEncoding(in)
		if err != nil || got != want {
			t.Errorf("NormalizeEncoding(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	// Aliases must work through Decode/Encode too.
	s, err := Decode([]byte{0x80}, "CP866")
	if err != nil || s != "А" {
		t.Errorf("Decode(0x80, CP866) = %q, %v; want А", s, err)
	}
	out, _, err := Encode("А", "Windows-1251")
	if err != nil || !bytes.Equal(out, []byte{0xC0}) {
		t.Errorf("Encode(А, Windows-1251) = % x, %v; want [C0]", out, err)
	}
}

func TestEncodeUnrepresentableCP866(t *testing.T) {
	// "Привет" = 6 Cyrillic runes × 2 bytes = offsets 0..11, space at 12,
	// € (3 bytes) at 13, space at 16, "мир" at 17..22, space at 23,
	// 🔧 (4 bytes) at 24.
	s := "Привет € мир 🔧"
	out, unrep, err := Encode(s, "cp866")
	if err == nil {
		t.Fatal("Encode(cp866 with €/🔧): expected non-nil error")
	}
	if out != nil {
		t.Fatalf("Encode(cp866) returned % x, want nil on unrepresentables", out)
	}
	want := []Unrepresentable{
		{Offset: 13, Rune: '€'},
		{Offset: 24, Rune: '🔧'},
	}
	if !reflect.DeepEqual(unrep, want) {
		t.Fatalf("unrep = %v, want %v", unrep, want)
	}
}

func TestEncodeUnrepresentableCP1251(t *testing.T) {
	// A(0) ─(1, 3 bytes) B(4) 🔧(5, 4 bytes)
	s := "A─B🔧"
	out, unrep, err := Encode(s, "cp1251")
	if err == nil {
		t.Fatal("Encode(cp1251 with ─/🔧): expected non-nil error")
	}
	if out != nil {
		t.Fatalf("Encode(cp1251) returned % x, want nil on unrepresentables", out)
	}
	want := []Unrepresentable{
		{Offset: 1, Rune: '─'},
		{Offset: 5, Rune: '🔧'},
	}
	if !reflect.DeepEqual(unrep, want) {
		t.Fatalf("unrep = %v, want %v", unrep, want)
	}
	// € IS representable in cp1251 (0x88) — sanity check the contrast.
	out, unrep, err = Encode("€", "cp1251")
	if err != nil || len(unrep) != 0 || !bytes.Equal(out, []byte{0x88}) {
		t.Fatalf("Encode(€, cp1251) = % x, err=%v unrep=%v; want [88]", out, err, unrep)
	}
}

func TestUnknownEncoding(t *testing.T) {
	for _, enc := range []string{"koi8-r", "latin1"} {
		if _, err := NormalizeEncoding(enc); err == nil {
			t.Errorf("NormalizeEncoding(%q): expected error", enc)
		}
		if _, err := Decode([]byte("test"), enc); err == nil {
			t.Errorf("Decode(..., %q): expected error", enc)
		}
		if out, unrep, err := Encode("test", enc); err == nil || out != nil || len(unrep) != 0 {
			t.Errorf("Encode(..., %q) = % x, %v, %v; want error with nil output", enc, out, unrep, err)
		}
	}
}

func TestInvalidUTF8(t *testing.T) {
	if _, err := Decode([]byte{0xFF, 0xFE}, "utf-8"); err == nil {
		t.Error("Decode(0xFF 0xFE, utf-8): expected error")
	}
	// A valid OEM byte sequence mislabeled as UTF-8 must also error:
	// 0x80 alone is not valid UTF-8.
	if _, err := Decode([]byte{0x80}, "utf-8"); err == nil {
		t.Error("Decode(0x80, utf-8): expected error")
	}
	if out, _, err := Encode("\xff\xfe", "utf-8"); err == nil || out != nil {
		t.Errorf("Encode(invalid utf8, utf-8) = % x, %v; want error", out, err)
	}
	if out, _, err := Encode("\xff", "cp866"); err == nil || out != nil {
		t.Errorf("Encode(invalid utf8, cp866) = % x, %v; want error", out, err)
	}
}

func TestEmptyInput(t *testing.T) {
	for _, enc := range []string{"utf-8", "cp866", "cp1251", ""} {
		s, err := Decode(nil, enc)
		if err != nil || s != "" {
			t.Errorf("Decode(nil, %q) = %q, %v; want empty", enc, s, err)
		}
		s, err = Decode([]byte{}, enc)
		if err != nil || s != "" {
			t.Errorf("Decode(empty, %q) = %q, %v; want empty", enc, s, err)
		}
		out, unrep, err := Encode("", enc)
		if err != nil || len(unrep) != 0 || len(out) != 0 {
			t.Errorf("Encode(\"\", %q) = % x, %v, %v; want empty", enc, out, unrep, err)
		}
	}
}
