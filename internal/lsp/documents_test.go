package lsp

import (
	"sync"
	"testing"
)

func changeRange(startLine, startChar, endLine, endChar int, text string) TextDocumentContentChangeEvent {
	return TextDocumentContentChangeEvent{
		Range: &Range{
			Start: Position{Line: startLine, Character: startChar},
			End:   Position{Line: endLine, Character: endChar},
		},
		Text: text,
	}
}

func TestDocumentStoreOpenGetCanonicalURI(t *testing.T) {
	s := NewDocumentStore()
	uri := "file:///c:/Users/Test/t50000%20-%20Name.txt"
	snap := s.Open(uri, "cal", 1, "hello")
	if snap.URI != uri || snap.LanguageID != "cal" || snap.Version != 1 || snap.Text != "hello" {
		t.Fatalf("Open snapshot = %+v", snap)
	}
	if snap.Path != `C:\Users\Test\t50000 - Name.txt` {
		t.Fatalf("snapshot Path = %q", snap.Path)
	}
	if snap.LineIndex() == nil || snap.Converter(PositionEncodingUTF16) == nil {
		t.Fatal("snapshot index/converter nil")
	}
	if s.Len() != 1 {
		t.Fatalf("Len = %d, want 1", s.Len())
	}
	// A differently-cased/encoded URI refers to the same document.
	for _, variant := range []string{
		"file:///C:/Users/Test/t50000%20-%20Name.txt",
		"file:///C%3A/Users/Test/t50000%20-%20Name.txt",
	} {
		got, ok := s.Get(variant)
		if !ok {
			t.Fatalf("Get(%q) not found", variant)
		}
		if got.Text != "hello" || got.URI != uri {
			t.Fatalf("Get(%q) = %+v", variant, got)
		}
	}
	if _, ok := s.Get("file:///C:/other.txt"); ok {
		t.Fatal("unexpected document found")
	}
}

func TestDocumentStoreIncrementalASCII(t *testing.T) {
	s := NewDocumentStore()
	uri := "file:///C:/work/a.cal"
	s.Open(uri, "cal", 1, "hello world")
	snap, err := s.Change(uri, 2, []TextDocumentContentChangeEvent{
		changeRange(0, 0, 0, 5, "HI"),
	}, PositionEncodingUTF16)
	if err != nil {
		t.Fatalf("Change: %v", err)
	}
	if snap.Text != "HI world" || snap.Version != 2 {
		t.Fatalf("snapshot = %+v", snap)
	}
	got, ok := s.Get(uri)
	if !ok || got.Text != "HI world" || got.Version != 2 {
		t.Fatalf("stored = %+v, ok=%v", got, ok)
	}
	if got.LineIndex().LineCount() != 1 {
		t.Fatalf("line count = %d, want 1", got.LineIndex().LineCount())
	}
}

func TestDocumentStoreIncrementalCyrillicEncodings(t *testing.T) {
	const uri = "file:///C:/work/cyr.cal"
	const initial = "Привет мир"

	t.Run("utf-16", func(t *testing.T) {
		s := NewDocumentStore()
		s.Open(uri, "cal", 1, initial)
		// Six UTF-16 code units cover the first six Cyrillic letters.
		snap, err := s.Change(uri, 2, []TextDocumentContentChangeEvent{
			changeRange(0, 0, 0, 6, "Пока"),
		}, PositionEncodingUTF16)
		if err != nil {
			t.Fatalf("Change: %v", err)
		}
		if snap.Text != "Пока мир" {
			t.Fatalf("text = %q, want %q", snap.Text, "Пока мир")
		}
	})

	t.Run("utf-8", func(t *testing.T) {
		s := NewDocumentStore()
		s.Open(uri, "cal", 1, initial)
		// Twelve UTF-8 bytes also cover the first six Cyrillic letters.
		snap, err := s.Change(uri, 2, []TextDocumentContentChangeEvent{
			changeRange(0, 0, 0, 12, "Пока"),
		}, PositionEncodingUTF8)
		if err != nil {
			t.Fatalf("Change: %v", err)
		}
		if snap.Text != "Пока мир" {
			t.Fatalf("text = %q, want %q", snap.Text, "Пока мир")
		}
	})

	t.Run("utf-8 column is bytes", func(t *testing.T) {
		s := NewDocumentStore()
		s.Open(uri, "cal", 1, initial)
		// Six UTF-8 bytes cover only the first three Cyrillic letters.
		snap, err := s.Change(uri, 2, []TextDocumentContentChangeEvent{
			changeRange(0, 0, 0, 6, "Пока"),
		}, PositionEncodingUTF8)
		if err != nil {
			t.Fatalf("Change: %v", err)
		}
		if snap.Text != "Покавет мир" {
			t.Fatalf("text = %q, want %q", snap.Text, "Покавет мир")
		}
	})
}

func TestDocumentStoreEmojiSurrogatePairs(t *testing.T) {
	const uri = "file:///C:/work/emoji.cal"
	const initial = "a😀b"

	t.Run("utf-16 after surrogate pair", func(t *testing.T) {
		s := NewDocumentStore()
		s.Open(uri, "cal", 1, initial)
		snap, err := s.Change(uri, 2, []TextDocumentContentChangeEvent{
			changeRange(0, 3, 0, 4, "c"),
		}, PositionEncodingUTF16)
		if err != nil {
			t.Fatalf("Change: %v", err)
		}
		if snap.Text != "a😀c" {
			t.Fatalf("text = %q, want %q", snap.Text, "a😀c")
		}
	})

	t.Run("utf-8 after emoji", func(t *testing.T) {
		s := NewDocumentStore()
		s.Open(uri, "cal", 1, initial)
		snap, err := s.Change(uri, 2, []TextDocumentContentChangeEvent{
			changeRange(0, 5, 0, 6, "c"),
		}, PositionEncodingUTF8)
		if err != nil {
			t.Fatalf("Change: %v", err)
		}
		if snap.Text != "a😀c" {
			t.Fatalf("text = %q, want %q", snap.Text, "a😀c")
		}
	})

	t.Run("utf-16 middle of surrogate pair clamps down", func(t *testing.T) {
		s := NewDocumentStore()
		s.Open(uri, "cal", 1, initial)
		// Column 2 points at the second code unit of the emoji; it clamps
		// down to the emoji start (offset 1). End column 4 is past "b" (end
		// offset 6), so replacing [1,6) yields "aX".
		snap, err := s.Change(uri, 2, []TextDocumentContentChangeEvent{
			changeRange(0, 2, 0, 4, "X"),
		}, PositionEncodingUTF16)
		if err != nil {
			t.Fatalf("Change: %v", err)
		}
		if snap.Text != "aX" {
			t.Fatalf("text = %q, want %q", snap.Text, "aX")
		}
	})

	t.Run("unknown encoding falls back to utf-16", func(t *testing.T) {
		s := NewDocumentStore()
		s.Open(uri, "cal", 1, initial)
		snap, err := s.Change(uri, 2, []TextDocumentContentChangeEvent{
			changeRange(0, 3, 0, 4, "c"),
		}, PositionEncoding("utf-32"))
		if err != nil {
			t.Fatalf("Change: %v", err)
		}
		if snap.Text != "a😀c" {
			t.Fatalf("text = %q, want %q", snap.Text, "a😀c")
		}
	})
}

func TestDocumentStoreMultiLineEdits(t *testing.T) {
	const uri = "file:///C:/work/multi.cal"

	t.Run("replace across lines", func(t *testing.T) {
		s := NewDocumentStore()
		s.Open(uri, "cal", 1, "line1\nline2\nline3\n")
		snap, err := s.Change(uri, 2, []TextDocumentContentChangeEvent{
			changeRange(0, 2, 2, 0, "X"),
		}, PositionEncodingUTF16)
		if err != nil {
			t.Fatalf("Change: %v", err)
		}
		if snap.Text != "liXline3\n" {
			t.Fatalf("text = %q, want %q", snap.Text, "liXline3\n")
		}
	})

	t.Run("delete across lines", func(t *testing.T) {
		s := NewDocumentStore()
		s.Open(uri, "cal", 1, "line1\nline2\nline3\n")
		snap, err := s.Change(uri, 2, []TextDocumentContentChangeEvent{
			changeRange(0, 0, 2, 0, ""),
		}, PositionEncodingUTF16)
		if err != nil {
			t.Fatalf("Change: %v", err)
		}
		if snap.Text != "line3\n" {
			t.Fatalf("text = %q, want %q", snap.Text, "line3\n")
		}
	})

	t.Run("insert lines", func(t *testing.T) {
		s := NewDocumentStore()
		s.Open(uri, "cal", 1, "line1\nline2\nline3\n")
		snap, err := s.Change(uri, 2, []TextDocumentContentChangeEvent{
			changeRange(0, 5, 0, 5, "\nnew\n"),
		}, PositionEncodingUTF16)
		if err != nil {
			t.Fatalf("Change: %v", err)
		}
		if snap.Text != "line1\nnew\n\nline2\nline3\n" {
			t.Fatalf("text = %q", snap.Text)
		}
	})
}

func TestDocumentStoreBatchedSequentialChanges(t *testing.T) {
	const uri = "file:///C:/work/batch.cal"
	s := NewDocumentStore()
	s.Open(uri, "cal", 1, "abc\ndef")
	snap, err := s.Change(uri, 2, []TextDocumentContentChangeEvent{
		changeRange(0, 0, 0, 3, "XY"),
		changeRange(1, 0, 1, 3, "Z"),
	}, PositionEncodingUTF16)
	if err != nil {
		t.Fatalf("Change: %v", err)
	}
	if snap.Text != "XY\nZ" {
		t.Fatalf("text = %q, want %q", snap.Text, "XY\nZ")
	}

	// The second change sees the line inserted by the first.
	s.Open(uri, "cal", 1, "one")
	snap, err = s.Change(uri, 2, []TextDocumentContentChangeEvent{
		changeRange(0, 0, 0, 0, "zero\n"),
		changeRange(1, 0, 1, 3, "two"),
	}, PositionEncodingUTF16)
	if err != nil {
		t.Fatalf("Change sequential: %v", err)
	}
	if snap.Text != "zero\ntwo" {
		t.Fatalf("text = %q, want %q", snap.Text, "zero\ntwo")
	}
}

func TestDocumentStoreFullReplaceAndClamping(t *testing.T) {
	const uri = "file:///C:/work/clamp.cal"
	s := NewDocumentStore()
	s.Open(uri, "cal", 1, "abc\ndef")

	// range == nil replaces the whole document.
	snap, err := s.Change(uri, 2, []TextDocumentContentChangeEvent{
		{Text: "first"},
		{Text: "second"},
	}, PositionEncodingUTF16)
	if err != nil {
		t.Fatalf("Change: %v", err)
	}
	if snap.Text != "second" || snap.Version != 2 {
		t.Fatalf("snapshot = %+v", snap)
	}

	// Out-of-range line and column are clamped to the last line.
	s.Open(uri, "cal", 1, "abc\ndef")
	snap, err = s.Change(uri, 2, []TextDocumentContentChangeEvent{
		changeRange(99, 0, 99, 99, "X"),
	}, PositionEncodingUTF16)
	if err != nil {
		t.Fatalf("Change clamp line: %v", err)
	}
	if snap.Text != "abc\nX" {
		t.Fatalf("text = %q, want %q", snap.Text, "abc\nX")
	}

	// Out-of-range column on the first line clamps to that line's end.
	s.Open(uri, "cal", 1, "abc\ndef")
	snap, err = s.Change(uri, 2, []TextDocumentContentChangeEvent{
		changeRange(0, 0, 0, 1000, "X"),
	}, PositionEncodingUTF8)
	if err != nil {
		t.Fatalf("Change clamp column: %v", err)
	}
	if snap.Text != "X\ndef" {
		t.Fatalf("text = %q, want %q", snap.Text, "X\ndef")
	}

	// A reversed range is rejected without mutating the document.
	s.Open(uri, "cal", 1, "abc\ndef")
	if _, err := s.Change(uri, 2, []TextDocumentContentChangeEvent{
		changeRange(1, 0, 0, 0, "X"),
	}, PositionEncodingUTF16); err == nil {
		t.Fatal("Change with reversed range must fail")
	}
	got, ok := s.Get(uri)
	if !ok || got.Text != "abc\ndef" || got.Version != 1 {
		t.Fatalf("document changed after failed edit: %+v", got)
	}
}

func TestDocumentStoreSaveCloseAndErrors(t *testing.T) {
	const uri = "file:///C:/work/save.cal"
	s := NewDocumentStore()

	if _, err := s.Change(uri, 2, nil, PositionEncodingUTF16); err == nil {
		t.Fatal("Change on closed document must fail")
	}
	if _, ok := s.Save(uri, nil); ok {
		t.Fatal("Save on closed document must report false")
	}
	if s.Close(uri) {
		t.Fatal("Close on closed document must report false")
	}

	s.Open(uri, "cal", 1, "abc")
	snap, ok := s.Save(uri, nil)
	if !ok || snap.Text != "abc" || snap.Version != 1 {
		t.Fatalf("Save without text = %+v, ok=%v", snap, ok)
	}

	newText := "Сохранено"
	snap, ok = s.Save(uri, &newText)
	if !ok || snap.Text != newText || snap.Version != 1 {
		t.Fatalf("Save with text = %+v, ok=%v", snap, ok)
	}
	if line := snap.LineIndex().LineCount(); line != 1 {
		t.Fatalf("line count = %d, want 1", line)
	}
	// The cached index must reflect the saved text.
	if pos := snap.Converter(PositionEncodingUTF16).PositionToOffset(Position{Line: 0, Character: 9}); pos != len(newText) {
		t.Fatalf("converter offset = %d, want %d", pos, len(newText))
	}

	if !s.Close(uri) {
		t.Fatal("Close must report true for open document")
	}
	if s.Close(uri) {
		t.Fatal("second Close must report false")
	}
	if _, ok := s.Get(uri); ok {
		t.Fatal("closed document still present")
	}
}

func TestDocumentStoreConcurrentAccess(t *testing.T) {
	s := NewDocumentStore()
	const workers = 8
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			uri := "file:///C:/work/doc" + string(rune('A'+i)) + ".cal"
			s.Open(uri, "cal", 1, "abc")
			if _, err := s.Change(uri, 2, []TextDocumentContentChangeEvent{
				changeRange(0, 0, 0, 3, "xyz"),
			}, PositionEncodingUTF16); err != nil {
				t.Errorf("Change %s: %v", uri, err)
			}
			if _, ok := s.Get(uri); !ok {
				t.Errorf("Get %s: not found", uri)
			}
			if !s.Close(uri) {
				t.Errorf("Close %s: false", uri)
			}
		}()
	}
	wg.Wait()
	if s.Len() != 0 {
		t.Fatalf("Len = %d, want 0", s.Len())
	}
}
