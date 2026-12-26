package lsp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"prereviewcal/internal/config"
)

// onTypeUnit is a codeunit whose TestProc body is supplied by the caller. The
// body starts at onTypeBodyLine (0-based), so tests can address body lines.
const onTypeUnit = `OBJECT Codeunit 50600 OnType Sample
{
  OBJECT-PROPERTIES
  {
    Date=21.11.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE TestProc@1000();
    VAR
        ItemNo@1000 : Code[20];
        Cust@1001 : Record 18;
        Msg@1002 : Text[100];
        X@1003 : Integer;
        A@1004 : Integer;
        B@1005 : Integer;
        C@1006 : Integer;
    BEGIN
%s    END;

    BEGIN
    END.
  }
}
`

const onTypeBodyLine = 24

const onTypeReport = `OBJECT Report 50601 OnType Layout
{
  OBJECT-PROPERTIES
  {
    Date=21.11.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE TestProc@1000();
    VAR
        Cust@1001 : Record 18;
    BEGIN
%s    END;

    BEGIN
    END.
  }
  RDLDATA
  {
    <?xml version="1.0" encoding="utf-8"?>
    if 
  }
}
`

var onTypeEOLs = []struct{ name, eol string }{{"lf", "\n"}, {"crlf", "\r\n"}}

// onTypeBody joins statement lines, each terminated by a newline.
func onTypeBody(lines ...string) string {
	var b strings.Builder
	for _, l := range lines {
		b.WriteString(l)
		b.WriteString("\n")
	}
	return b.String()
}

// onTypeDoc returns the unit with body inserted and every line break written
// as eol.
func onTypeDoc(body, eol string) string {
	return strings.ReplaceAll(fmt.Sprintf(onTypeUnit, body), "\n", eol)
}

// onTypeEdit is a single-line edit; columns are in the negotiated encoding.
func onTypeEdit(line, startChar, endChar int, newText string) FormattingTextEdit {
	return FormattingTextEdit{
		Range: Range{
			Start: Position{Line: line, Character: startChar},
			End:   Position{Line: line, Character: endChar},
		},
		NewText: newText,
	}
}

// onTypeCursor returns the position right after the only occurrence of needle
// in text, which is where the cursor sits once the trigger is typed.
func onTypeCursor(t *testing.T, text, needle string, enc PositionEncoding) Position {
	t.Helper()
	if n := strings.Count(text, needle); n != 1 {
		t.Fatalf("needle %q occurs %d times, want 1", needle, n)
	}
	idx := strings.Index(text, needle) + len(needle)
	return NewConverter(text, enc).OffsetToPosition(idx)
}

func onTypeParams(t *testing.T, uri string, pos Position, ch string) json.RawMessage {
	t.Helper()
	params, err := json.Marshal(DocumentOnTypeFormattingParams{
		TextDocument: TextDocumentIdentifier{URI: uri},
		Position:     pos,
		Ch:           ch,
		Options:      FormattingOptions{TabSize: 4, InsertSpaces: true},
	})
	if err != nil {
		t.Fatalf("marshal params: %v", err)
	}
	return params
}

// newOnTypeServer returns a server with the on-type handler and one open
// document. A nil cfg keeps the default file-based config loader.
func newOnTypeServer(uri, text string, enc PositionEncoding, cfg *config.Config) *Server {
	s := NewServer(io.Discard, nil)
	s.registerOnTypeFormatting()
	s.encoding = enc
	if cfg != nil {
		s.SetConfigLoader(func(string, string) (LoadedConfig, error) {
			return LoadedConfig{Config: cfg, LSP: cfg.LSP}, nil
		})
	}
	s.Documents().Open(uri, "cal", 1, text)
	return s
}

// onTypeEdits sends one onTypeFormatting request and returns its edits, which
// must be a non-nil slice.
func onTypeEdits(t *testing.T, s *Server, uri string, pos Position, ch string) []FormattingTextEdit {
	t.Helper()
	res, err := s.handleOnTypeFormatting(context.Background(), onTypeParams(t, uri, pos, ch))
	if err != nil {
		t.Fatalf("onTypeFormatting request: %v", err)
	}
	edits, ok := res.([]FormattingTextEdit)
	if !ok || edits == nil {
		t.Fatalf("onTypeFormatting result = %T %v, want non-nil []FormattingTextEdit", res, res)
	}
	return edits
}

// onTypeCheck requires the exact edits for one trigger and the exact text that
// they produce when applied to text.
func onTypeCheck(t *testing.T, s *Server, uri, text string, enc PositionEncoding, pos Position, ch string, want []FormattingTextEdit, wantText string) {
	t.Helper()
	got := onTypeEdits(t, s, uri, pos, ch)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("edits = %+v\nwant    %+v", got, want)
	}
	if out := formattingApply(t, text, got, enc); out != wantText {
		t.Fatalf("applied text mismatch\n got: %q\nwant: %q", out, wantText)
	}
}

// onTypeRecvResponse returns the next response, skipping notifications such
// as publishDiagnostics.
func onTypeRecvResponse(c *testClient) clientMessage {
	for {
		m := c.recv()
		if m.Method == "" {
			return m
		}
	}
}

func TestOnTypeFormattingCapability(t *testing.T) {
	c := startServer(t, nil)
	c.request(1, "initialize", map[string]any{
		"clientInfo":   map[string]any{"name": "test-client"},
		"capabilities": map[string]any{},
	})
	m := onTypeRecvResponse(c)
	if m.Error != nil {
		t.Fatalf("initialize failed: %+v", m.Error)
	}
	var res struct {
		Capabilities struct {
			Provider *struct {
				First string   `json:"firstTriggerCharacter"`
				More  []string `json:"moreTriggerCharacter"`
			} `json:"documentOnTypeFormattingProvider"`
		} `json:"capabilities"`
	}
	if err := json.Unmarshal(m.Result, &res); err != nil {
		t.Fatalf("decode initialize result: %v", err)
	}
	p := res.Capabilities.Provider
	if p == nil {
		t.Fatalf("documentOnTypeFormattingProvider missing in %s", m.Result)
	}
	if p.First != "\n" {
		t.Fatalf("firstTriggerCharacter = %q, want \"\\n\"", p.First)
	}
	want := []string{";", " ", "(", ")", ".", ",", ":"}
	if !reflect.DeepEqual(p.More, want) {
		t.Fatalf("moreTriggerCharacter = %q, want %q", p.More, want)
	}
}

func TestOnTypeFormattingTokenTriggers(t *testing.T) {
	cases := []struct {
		name, line, ch string
		want           FormattingTextEdit
		wantLine       string
	}{
		{"space keyword", "      if ", " ", onTypeEdit(onTypeBodyLine, 6, 8, "IF"), "      IF "},
		{"lparen builtin", "      message(", "(", onTypeEdit(onTypeBodyLine, 6, 13, "MESSAGE"), "      MESSAGE("},
		{"rparen argument", "      Foo(itemno)", ")", onTypeEdit(onTypeBodyLine, 10, 16, "ItemNo"), "      Foo(ItemNo)"},
		{"dot record", "      cust.", ".", onTypeEdit(onTypeBodyLine, 6, 10, "Cust"), "      Cust."},
		{"comma argument", "      Foo(itemno,", ",", onTypeEdit(onTypeBodyLine, 10, 16, "ItemNo"), "      Foo(ItemNo,"},
		{"colon label", "      itemno:", ":", onTypeEdit(onTypeBodyLine, 6, 12, "ItemNo"), "      ItemNo:"},
	}
	uri := PathToFileURI(filepath.Join(t.TempDir(), "c50600 - OnType.txt"))
	for _, tc := range cases {
		for _, enc := range formattingEncodings {
			t.Run(tc.name+"/"+string(enc), func(t *testing.T) {
				text := onTypeDoc(onTypeBody(tc.line), "\n")
				s := newOnTypeServer(uri, text, enc, config.Default())
				pos := onTypeCursor(t, text, tc.line, enc)
				wantText := onTypeDoc(onTypeBody(tc.wantLine), "\n")
				onTypeCheck(t, s, uri, text, enc, pos, tc.ch, []FormattingTextEdit{tc.want}, wantText)
			})
		}
	}
}

func TestOnTypeFormattingFirstTokenColumnZero(t *testing.T) {
	cases := []struct {
		name, line, ch string
		want           FormattingTextEdit
		wantLine       string
	}{
		{"keyword replaces token with indent", "if ", " ", onTypeEdit(onTypeBodyLine, 0, 2, "      IF"), "      IF "},
		{"uppercase keyword gets indent insert", "IF ", " ", onTypeEdit(onTypeBodyLine, 0, 0, "      "), "      IF "},
		{"record combines casing and indent", "cust.", ".", onTypeEdit(onTypeBodyLine, 0, 4, "      Cust"), "      Cust."},
	}
	uri := PathToFileURI(filepath.Join(t.TempDir(), "c50600 - OnType.txt"))
	for _, tc := range cases {
		for _, enc := range formattingEncodings {
			t.Run(tc.name+"/"+string(enc), func(t *testing.T) {
				text := onTypeDoc(onTypeBody(tc.line), "\n")
				s := newOnTypeServer(uri, text, enc, config.Default())
				pos := onTypeCursor(t, text, tc.line, enc)
				wantText := onTypeDoc(onTypeBody(tc.wantLine), "\n")
				onTypeCheck(t, s, uri, text, enc, pos, tc.ch, []FormattingTextEdit{tc.want}, wantText)

				s = newOnTypeServer(uri, wantText, enc, config.Default())
				wantPos := onTypeCursor(t, wantText, tc.wantLine, enc)
				onTypeCheck(t, s, uri, wantText, enc, wantPos, tc.ch, []FormattingTextEdit{}, wantText)
			})
		}
	}
}

func TestOnTypeFormattingSemicolonAndNewline(t *testing.T) {
	cases := []struct {
		name     string
		body     string
		needle   string
		ch       string
		want     []FormattingTextEdit
		wantBody string
	}{
		{
			name:     "assignment",
			body:     onTypeBody("      a:=b+c;"),
			needle:   "      a:=b+c;",
			ch:       ";",
			want:     []FormattingTextEdit{onTypeEdit(onTypeBodyLine, 6, 12, "A := B + C")},
			wantBody: onTypeBody("      A := B + C;"),
		},
		{
			name:     "duplicate semicolon",
			body:     onTypeBody("      x:=1;;"),
			needle:   "      x:=1;;",
			ch:       ";",
			want:     []FormattingTextEdit{onTypeEdit(onTypeBodyLine, 6, 11, "X := 1")},
			wantBody: onTypeBody("      X := 1;"),
		},
		{
			name:     "end aligned under begin",
			body:     onTypeBody("      IF X THEN BEGIN", "        X := 1;", "          end;"),
			needle:   "          end;",
			ch:       ";",
			want:     []FormattingTextEdit{onTypeEdit(onTypeBodyLine+2, 6, 13, "END")},
			wantBody: onTypeBody("      IF X THEN BEGIN", "        X := 1;", "      END;"),
		},
		{
			name:   "newline after if then",
			body:   onTypeBody("      if x then", ""),
			needle: "      if x then\n",
			ch:     "\n",
			want: []FormattingTextEdit{
				onTypeEdit(onTypeBodyLine, 6, 15, "IF X THEN"),
				onTypeEdit(onTypeBodyLine+1, 0, 0, "        "),
			},
			wantBody: onTypeBody("      IF X THEN", "        "),
		},
	}
	uri := PathToFileURI(filepath.Join(t.TempDir(), "c50600 - OnType.txt"))
	for _, tc := range cases {
		for _, eol := range onTypeEOLs {
			t.Run(tc.name+"/"+eol.name, func(t *testing.T) {
				lf := onTypeDoc(tc.body, "\n")
				text := onTypeDoc(tc.body, eol.eol)
				s := newOnTypeServer(uri, text, PositionEncodingUTF16, config.Default())
				pos := onTypeCursor(t, lf, tc.needle, PositionEncodingUTF16)
				onTypeCheck(t, s, uri, text, PositionEncodingUTF16, pos, tc.ch, tc.want, onTypeDoc(tc.wantBody, eol.eol))
			})
		}
	}
}

// onTypeNoVarUnit is a codeunit whose TestProc has no local VAR section. The
// lines between its header and BEGIN are supplied by the caller.
const onTypeNoVarUnit = `OBJECT Codeunit 50602 OnType NoVar
{
  OBJECT-PROPERTIES
  {
    Date=21.11.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE TestProc@1000();
%s    BEGIN
    END;

    BEGIN
    END.
  }
}
`

// onTypeNoVarHeaderLine is the 0-based line of "PROCEDURE TestProc@1000();".
const onTypeNoVarHeaderLine = 14

func onTypeNoVarDoc(between, eol string) string {
	return strings.ReplaceAll(fmt.Sprintf(onTypeNoVarUnit, between), "\n", eol)
}

func TestOnTypeFormattingInsertsProcVar(t *testing.T) {
	uri := PathToFileURI(filepath.Join(t.TempDir(), "c50602 - OnType.txt"))
	const blankLine = onTypeNoVarHeaderLine + 1
	const wantBetween = "    VAR\n      \n"
	cases := []struct {
		name, between, needle string
		want                  FormattingTextEdit
	}{
		{
			name:    "header enter with auto indent",
			between: "    \n",
			needle:  "TestProc@1000();\n    ",
			want:    onTypeEdit(blankLine, 0, 4, "    VAR\n      "),
		},
		{
			name:    "header enter without auto indent",
			between: "\n",
			needle:  "TestProc@1000();\n",
			want:    onTypeEdit(blankLine, 0, 0, "    VAR\n      "),
		},
		{
			name:    "begin line enter before keyword",
			between: "    \n",
			needle:  "TestProc@1000();\n    \n    ",
			want:    onTypeEdit(blankLine, 0, 4, "    VAR\n      "),
		},
		{
			name:    "begin line enter at column zero",
			between: "    \n",
			needle:  "TestProc@1000();\n    \n",
			want:    onTypeEdit(blankLine, 0, 4, "    VAR\n      "),
		},
	}
	for _, eol := range onTypeEOLs {
		for _, enc := range formattingEncodings {
			for _, tc := range cases {
				t.Run(tc.name+"/"+eol.name+"/"+string(enc), func(t *testing.T) {
					text := onTypeNoVarDoc(tc.between, eol.eol)
					lf := onTypeNoVarDoc(tc.between, "\n")
					s := newOnTypeServer(uri, text, enc, config.Default())
					pos := onTypeCursor(t, lf, tc.needle, enc)
					want := tc.want
					want.NewText = strings.ReplaceAll(want.NewText, "\n", eol.eol)
					onTypeCheck(t, s, uri, text, enc, pos, "\n", []FormattingTextEdit{want}, onTypeNoVarDoc(wantBetween, eol.eol))
				})
			}
		}
	}
}

func TestOnTypeFormattingProcVarDisabledAndExistingVar(t *testing.T) {
	uri := PathToFileURI(filepath.Join(t.TempDir(), "c50602 - OnType.txt"))
	t.Run("formatOnType false", func(t *testing.T) {
		text := onTypeNoVarDoc("    \n", "\n")
		cfg := config.Default()
		cfg.LSP.FormatOnType = boolPtr(false)
		for _, enc := range formattingEncodings {
			s := newOnTypeServer(uri, text, enc, cfg)
			pos := onTypeCursor(t, text, "TestProc@1000();\n    ", enc)
			onTypeCheck(t, s, uri, text, enc, pos, "\n", []FormattingTextEdit{}, text)
		}
	})
	t.Run("existing VAR", func(t *testing.T) {
		text := onTypeNoVarDoc("\n    VAR\n      A@1000 : Integer;\n", "\n")
		for _, enc := range formattingEncodings {
			s := newOnTypeServer(uri, text, enc, config.Default())
			pos := onTypeCursor(t, text, "TestProc@1000();\n", enc)
			onTypeCheck(t, s, uri, text, enc, pos, "\n", []FormattingTextEdit{}, text)
		}
	})
}

func TestOnTypeFormattingUnicodeColumns(t *testing.T) {
	cases := []struct {
		name, line, ch string
		want           map[PositionEncoding]FormattingTextEdit
		wantLine       string
	}{
		{
			name: "keyword after string with surrogate pair",
			line: "      Msg := 'Привет 😀'; if ",
			ch:   " ",
			want: map[PositionEncoding]FormattingTextEdit{
				PositionEncodingUTF16: onTypeEdit(onTypeBodyLine, 26, 28, "IF"),
				PositionEncodingUTF8:  onTypeEdit(onTypeBodyLine, 34, 36, "IF"),
			},
			wantLine: "      Msg := 'Привет 😀'; IF ",
		},
		{
			name: "identifier after string with surrogate pair",
			line: "      Msg := 'Привет 😀'; cust.",
			ch:   ".",
			want: map[PositionEncoding]FormattingTextEdit{
				PositionEncodingUTF16: onTypeEdit(onTypeBodyLine, 26, 30, "Cust"),
				PositionEncodingUTF8:  onTypeEdit(onTypeBodyLine, 34, 38, "Cust"),
			},
			wantLine: "      Msg := 'Привет 😀'; Cust.",
		},
	}
	uri := PathToFileURI(filepath.Join(t.TempDir(), "c50600 - OnType.txt"))
	for _, tc := range cases {
		for _, enc := range formattingEncodings {
			t.Run(tc.name+"/"+string(enc), func(t *testing.T) {
				text := onTypeDoc(onTypeBody(tc.line), "\n")
				s := newOnTypeServer(uri, text, enc, config.Default())
				pos := onTypeCursor(t, text, tc.line, enc)
				wantText := onTypeDoc(onTypeBody(tc.wantLine), "\n")
				onTypeCheck(t, s, uri, text, enc, pos, tc.ch, []FormattingTextEdit{tc.want[enc]}, wantText)
			})
		}
	}
}

func TestOnTypeFormattingUTF8BOM(t *testing.T) {
	const bom = "\xef\xbb\xbf"
	cases := []struct {
		name, line, ch, wantLine string
		want                     FormattingTextEdit
	}{
		{"keyword", "      if ", " ", "      IF ", onTypeEdit(onTypeBodyLine, 6, 8, "IF")},
		{"identifier", "      Foo(itemno)", ")", "      Foo(ItemNo)", onTypeEdit(onTypeBodyLine, 10, 16, "ItemNo")},
	}
	uri := PathToFileURI(filepath.Join(t.TempDir(), "c50600 - OnType.txt"))
	for _, tc := range cases {
		for _, enc := range formattingEncodings {
			t.Run(tc.name+"/"+string(enc), func(t *testing.T) {
				text := bom + onTypeDoc(onTypeBody(tc.line), "\n")
				s := newOnTypeServer(uri, text, enc, config.Default())
				pos := onTypeCursor(t, text, tc.line, enc)
				wantText := bom + onTypeDoc(onTypeBody(tc.wantLine), "\n")
				onTypeCheck(t, s, uri, text, enc, pos, tc.ch, []FormattingTextEdit{tc.want}, wantText)
			})
		}
	}
}

func TestOnTypeFormattingNoEditOutsideCode(t *testing.T) {
	cases := []struct {
		name, text, needle string
	}{
		{"string literal", onTypeDoc(onTypeBody("      Msg := 'if ';"), "\n"), "      Msg := 'if "},
		{"line comment", onTypeDoc(onTypeBody("      // if "), "\n"), "      // if "},
		{"block comment", onTypeDoc(onTypeBody("      { if }"), "\n"), "      { if "},
		{
			name:   "properties",
			text:   strings.Replace(onTypeDoc("", "\n"), "  PROPERTIES\n  {\n  }\n", "  PROPERTIES\n  {\n    Description=if ;\n  }\n", 1),
			needle: "    Description=if ",
		},
		{
			name:   "documentation",
			text:   strings.Replace(onTypeDoc("", "\n"), "    BEGIN\n    END.\n", "    BEGIN\n    {\n      Documentation if \n    }\n    END.\n", 1),
			needle: "      Documentation if ",
		},
	}
	uri := PathToFileURI(filepath.Join(t.TempDir(), "c50600 - OnType.txt"))
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := newOnTypeServer(uri, tc.text, PositionEncodingUTF16, config.Default())
			pos := onTypeCursor(t, tc.text, tc.needle, PositionEncodingUTF16)
			onTypeCheck(t, s, uri, tc.text, PositionEncodingUTF16, pos, " ", []FormattingTextEdit{}, tc.text)
		})
	}
}

func TestOnTypeFormattingReportLayoutTail(t *testing.T) {
	uri := PathToFileURI(filepath.Join(t.TempDir(), "r50601 - OnType Layout.txt"))

	// The same keystroke in code is formatted, so the RDLDATA case is not vacuous.
	code := fmt.Sprintf(onTypeReport, onTypeBody("      if "))
	s := newOnTypeServer(uri, code, PositionEncodingUTF16, config.Default())
	pos := onTypeCursor(t, code, "      if ", PositionEncodingUTF16)
	wantCode := fmt.Sprintf(onTypeReport, onTypeBody("      IF "))
	onTypeCheck(t, s, uri, code, PositionEncodingUTF16, pos, " ",
		[]FormattingTextEdit{onTypeEdit(18, 6, 8, "IF")}, wantCode)

	// The space typed at the end of the RDLDATA tail line, not in code.
	tail := fmt.Sprintf(onTypeReport, onTypeBody("      X := 1;"))
	s = newOnTypeServer(uri, tail, PositionEncodingUTF16, config.Default())
	idx := strings.Index(tail, "    if \n  }") + len("    if ")
	pos = NewConverter(tail, PositionEncodingUTF16).OffsetToPosition(idx)
	onTypeCheck(t, s, uri, tail, PositionEncodingUTF16, pos, " ", []FormattingTextEdit{}, tail)
}

func TestOnTypeFormattingHonorsConfigFile(t *testing.T) {
	cases := []struct {
		name, json           string
		wantIF, wantCustEdit bool
	}{
		{"formatOnType disabled", `{"lsp": {"formatOnType": false}}`, false, false},
		{"keyword casing rule disabled", `{"rules": {"CAL033": {"enabled": false}}}`, false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeTestFile(t, filepath.Join(dir, ".prereviewcal.json"), tc.json)
			uri := PathToFileURI(filepath.Join(dir, "c50600 - OnType.txt"))

			ifText := onTypeDoc(onTypeBody("      if "), "\n")
			s := newOnTypeServer(uri, ifText, PositionEncodingUTF16, nil)
			pos := onTypeCursor(t, ifText, "      if ", PositionEncodingUTF16)
			var wantIF []FormattingTextEdit
			wantIFText := ifText
			if tc.wantIF {
				wantIF = []FormattingTextEdit{onTypeEdit(onTypeBodyLine, 6, 8, "IF")}
				wantIFText = onTypeDoc(onTypeBody("      IF "), "\n")
			}
			onTypeCheck(t, s, uri, ifText, PositionEncodingUTF16, pos, " ", orEmptyEdits(wantIF), wantIFText)

			custText := onTypeDoc(onTypeBody("      cust."), "\n")
			s = newOnTypeServer(uri, custText, PositionEncodingUTF16, nil)
			pos = onTypeCursor(t, custText, "      cust.", PositionEncodingUTF16)
			var wantCust []FormattingTextEdit
			wantCustText := custText
			if tc.wantCustEdit {
				wantCust = []FormattingTextEdit{onTypeEdit(onTypeBodyLine, 6, 10, "Cust")}
				wantCustText = onTypeDoc(onTypeBody("      Cust."), "\n")
			}
			onTypeCheck(t, s, uri, custText, PositionEncodingUTF16, pos, ".", orEmptyEdits(wantCust), wantCustText)
		})
	}
}

// orEmptyEdits returns edits, or a non-nil empty slice when edits is nil.
func orEmptyEdits(edits []FormattingTextEdit) []FormattingTextEdit {
	if edits == nil {
		return []FormattingTextEdit{}
	}
	return edits
}

func TestOnTypeFormattingUnsupportedAndUnopened(t *testing.T) {
	dir := t.TempDir()
	uri := PathToFileURI(filepath.Join(dir, "c50600 - OnType.txt"))
	text := onTypeDoc(onTypeBody("      if "), "\n")
	pos := onTypeCursor(t, text, "      if ", PositionEncodingUTF16)
	s := newOnTypeServer(uri, text, PositionEncodingUTF16, config.Default())

	for _, ch := range []string{"a", "", "\t"} {
		t.Run("ch "+fmt.Sprintf("%q", ch), func(t *testing.T) {
			onTypeCheck(t, s, uri, text, PositionEncodingUTF16, pos, ch, []FormattingTextEdit{}, text)
		})
	}
	t.Run("unopened document", func(t *testing.T) {
		other := PathToFileURI(filepath.Join(dir, "c50601 - Other.txt"))
		onTypeCheck(t, s, other, text, PositionEncodingUTF16, pos, " ", []FormattingTextEdit{}, text)
	})
}

func TestOnTypeFormattingInvalidParams(t *testing.T) {
	uri := PathToFileURI(filepath.Join(t.TempDir(), "c50600 - OnType.txt"))
	s := newOnTypeServer(uri, onTypeDoc(onTypeBody("      if "), "\n"), PositionEncodingUTF16, config.Default())
	cases := map[string]json.RawMessage{
		"malformed json": json.RawMessage(`{"textDocument":`),
		"empty uri":      json.RawMessage(`{"textDocument":{"uri":""},"position":{"line":24,"character":8},"ch":" "}`),
	}
	for name, params := range cases {
		t.Run(name, func(t *testing.T) {
			res, err := s.handleOnTypeFormatting(context.Background(), params)
			var rerr *ResponseError
			if !errors.As(err, &rerr) || rerr.Code != CodeInvalidParams {
				t.Fatalf("err = %v, want *ResponseError with code %d", err, CodeInvalidParams)
			}
			if res != nil {
				t.Fatalf("result = %v, want nil on error", res)
			}
		})
	}
}

func TestOnTypeFormattingOverJSONRPC(t *testing.T) {
	c := startServer(t, nil)
	c.initialize(nil)

	uri := PathToFileURI(filepath.Join(t.TempDir(), "c50600 - OnType.txt"))
	text := onTypeDoc(onTypeBody("      if "), "\n")
	c.notify("textDocument/didOpen", map[string]any{
		"textDocument": map[string]any{"uri": uri, "languageId": "cal", "version": 1, "text": text},
	})
	pos := onTypeCursor(t, text, "      if ", PositionEncodingUTF16)
	doc := TextDocumentIdentifier{URI: uri}
	options := FormattingOptions{TabSize: 4, InsertSpaces: true}

	c.request(2, "textDocument/onTypeFormatting", DocumentOnTypeFormattingParams{TextDocument: doc, Position: pos, Ch: " ", Options: options})
	m := onTypeRecvResponse(c)
	if m.Error != nil {
		t.Fatalf("onTypeFormatting error: %+v", m.Error)
	}
	var edits []FormattingTextEdit
	if err := json.Unmarshal(m.Result, &edits); err != nil {
		t.Fatalf("decode result %s: %v", m.Result, err)
	}
	if want := []FormattingTextEdit{onTypeEdit(onTypeBodyLine, 6, 8, "IF")}; !reflect.DeepEqual(edits, want) {
		t.Fatalf("edits = %+v, want %+v", edits, want)
	}

	c.request(3, "textDocument/onTypeFormatting", DocumentOnTypeFormattingParams{TextDocument: doc, Position: pos, Ch: "a", Options: options})
	m = onTypeRecvResponse(c)
	if m.Error != nil || string(m.Result) != "[]" {
		t.Fatalf("unsupported trigger result = %s, error %+v; want []", m.Result, m.Error)
	}

	c.request(4, "textDocument/onTypeFormatting", map[string]any{
		"textDocument": map[string]any{"uri": ""},
		"position":     pos,
		"ch":           " ",
	})
	expectError(t, onTypeRecvResponse(c), CodeInvalidParams)
}

func TestOnTypeFormattingSemanticCache(t *testing.T) {
	dir := t.TempDir()
	uri := PathToFileURI(filepath.Join(dir, "c50600 - OnType.txt"))
	text := onTypeDoc(onTypeBody("      if "), "\n")
	pos := onTypeCursor(t, text, "      if ", PositionEncodingUTF16)
	want := []FormattingTextEdit{onTypeEdit(onTypeBodyLine, 6, 8, "IF")}
	wantText := onTypeDoc(onTypeBody("      IF "), "\n")

	t.Run("fast path does not fill the semantic cache", func(t *testing.T) {
		s := newOnTypeServer(uri, text, PositionEncodingUTF16, config.Default())
		onTypeCheck(t, s, uri, text, PositionEncodingUTF16, pos, " ", want, wantText)
		s.semMu.Lock()
		n := len(s.semCache)
		s.semMu.Unlock()
		if n != 0 {
			t.Fatalf("semCache has %d entries after onTypeFormatting, want 0", n)
		}
	})

	t.Run("matching cached parse is reused and stale one is ignored", func(t *testing.T) {
		s := newOnTypeServer(uri, text, PositionEncodingUTF16, config.Default())
		if _, ok := s.semanticForURI(uri); !ok {
			t.Fatal("semanticForURI: document not open")
		}
		onTypeCheck(t, s, uri, text, PositionEncodingUTF16, pos, " ", want, wantText)

		upper := onTypeDoc(onTypeBody("      IF "), "\n")
		s.Documents().Open(uri, "cal", 2, upper)
		if got := onTypeEdits(t, s, uri, pos, " "); len(got) != 0 {
			t.Fatalf("stale cached parse produced edits %+v for the current text", got)
		}
	})
}

// onTypeSpaceBenchmark returns a server, the document URI and the params of a
// space typed after "if" in the 100-procedure codeunit.
func onTypeSpaceBenchmark(b *testing.B) (*Server, string, json.RawMessage) {
	b.Helper()
	uri := PathToFileURI(filepath.Join(b.TempDir(), "c50400 - Many Procedures.txt"))
	text := strings.Replace(formattingManyProcedures(100), "    Total50:=50;", "    if Total50:=50;", 1)
	s := NewServer(io.Discard, nil)
	s.registerOnTypeFormatting()
	s.Documents().Open(uri, "cal", 1, text)
	idx := strings.Index(text, "    if ") + len("    if ")
	pos := NewConverter(text, PositionEncodingUTF16).OffsetToPosition(idx)
	params, err := json.Marshal(DocumentOnTypeFormattingParams{
		TextDocument: TextDocumentIdentifier{URI: uri},
		Position:     pos,
		Ch:           " ",
		Options:      FormattingOptions{TabSize: 4, InsertSpaces: true},
	})
	if err != nil {
		b.Fatal(err)
	}
	res, err := s.handleOnTypeFormatting(context.Background(), params)
	if err != nil {
		b.Fatal(err)
	}
	if edits, ok := res.([]FormattingTextEdit); !ok || len(edits) == 0 {
		b.Fatalf("premise: space after if produced no edits: %v", res)
	}
	return s, uri, params
}

func BenchmarkOnTypeFormattingSpace(b *testing.B) {
	b.Run("parse", func(b *testing.B) {
		s, _, params := onTypeSpaceBenchmark(b)
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if _, err := s.handleOnTypeFormatting(context.Background(), params); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("cached", func(b *testing.B) {
		s, uri, params := onTypeSpaceBenchmark(b)
		if _, ok := s.semanticForURI(uri); !ok {
			b.Fatal("semanticForURI: document not open")
		}
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if _, err := s.handleOnTypeFormatting(context.Background(), params); err != nil {
				b.Fatal(err)
			}
		}
	})
}

const onTypeProcHeaderUnit = `OBJECT Codeunit 50600 OnType Proc Header
{
  OBJECT-PROPERTIES
  {
    Date=21.11.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
%s  }
}
`

func TestOnTypeFormattingProcedureHeaderNewline(t *testing.T) {
	uri := PathToFileURI(filepath.Join(t.TempDir(), "c50600 - OnType Proc Header.txt"))
	for _, eol := range onTypeEOLs {
		for _, enc := range formattingEncodings {
			t.Run(eol.name+"/"+string(enc), func(t *testing.T) {
				body := "    PROCEDURE Foo@1();\n    \n"
				text := strings.ReplaceAll(fmt.Sprintf(onTypeProcHeaderUnit, body), "\n", eol.eol)
				headerIdx := strings.Index(text, "    PROCEDURE Foo@1();")
				headerLine := strings.Count(text[:headerIdx], "\n")
				curLine := headerLine + 1
				curLineStart := headerIdx + len("    PROCEDURE Foo@1();") + len(eol.eol)
				offset := curLineStart + 4
				pos := NewConverter(text, enc).OffsetToPosition(offset)

				want := []FormattingTextEdit{
					onTypeEdit(curLine, 0, 4, "    BEGIN"+eol.eol+"      "),
					onTypeEdit(curLine+1, 0, 0, "    END;"+eol.eol),
				}
				wantBody := "    PROCEDURE Foo@1();\n    BEGIN\n      \n    END;\n"
				wantText := strings.ReplaceAll(fmt.Sprintf(onTypeProcHeaderUnit, wantBody), "\n", eol.eol)

				s := newOnTypeServer(uri, text, enc, config.Default())
				onTypeCheck(t, s, uri, text, enc, pos, "\n", want, wantText)

				got := onTypeEdits(t, s, uri, pos, "\n")
				if len(got) != 2 {
					t.Fatalf("got %d edits, want 2: %+v", len(got), got)
				}
				if got[0].Range.Start != (Position{Line: curLine, Character: 0}) {
					t.Fatalf("edit 0 start = %+v, want line %d char 0", got[0].Range.Start, curLine)
				}
				if got[0].Range.End != (Position{Line: curLine, Character: 4}) {
					t.Fatalf("edit 0 end = %+v, want line %d char 4", got[0].Range.End, curLine)
				}
				if got[1].Range.Start != (Position{Line: curLine + 1, Character: 0}) ||
					got[1].Range.End != (Position{Line: curLine + 1, Character: 0}) {
					t.Fatalf("edit 1 range = %+v..%+v, want insertion at line %d char 0", got[1].Range.Start, got[1].Range.End, curLine+1)
				}
				if !(got[0].Range.End.Line < got[1].Range.Start.Line) {
					t.Fatalf("edits are not separated by the untouched EOL: edit0.End=%+v edit1.Start=%+v", got[0].Range.End, got[1].Range.Start)
				}
			})

			t.Run(eol.name+"/"+string(enc)+"/missing semicolon", func(t *testing.T) {
				body := "    PROCEDURE Bar@2()\n    \n"
				text := strings.ReplaceAll(fmt.Sprintf(onTypeProcHeaderUnit, body), "\n", eol.eol)
				headerIdx := strings.Index(text, "    PROCEDURE Bar@2()")
				headerLine := strings.Count(text[:headerIdx], "\n")
				curLine := headerLine + 1
				curLineStart := headerIdx + len("    PROCEDURE Bar@2()") + len(eol.eol)
				offset := curLineStart + 4
				pos := NewConverter(text, enc).OffsetToPosition(offset)

				want := []FormattingTextEdit{
					onTypeEdit(headerLine, len("    PROCEDURE Bar@2()"), len("    PROCEDURE Bar@2()"), ";"),
					onTypeEdit(curLine, 0, 4, "    BEGIN"+eol.eol+"      "),
					onTypeEdit(curLine+1, 0, 0, "    END;"+eol.eol),
				}
				wantBody := "    PROCEDURE Bar@2();\n    BEGIN\n      \n    END;\n"
				wantText := strings.ReplaceAll(fmt.Sprintf(onTypeProcHeaderUnit, wantBody), "\n", eol.eol)

				s := newOnTypeServer(uri, text, enc, config.Default())
				onTypeCheck(t, s, uri, text, enc, pos, "\n", want, wantText)

				got := onTypeEdits(t, s, uri, pos, "\n")
				if len(got) != 3 {
					t.Fatalf("got %d edits, want 3: %+v", len(got), got)
				}
				if !(got[1].Range.End.Line < got[2].Range.Start.Line) {
					t.Fatalf("BEGIN/END edits are not separated by the untouched EOL: edit1.End=%+v edit2.Start=%+v", got[1].Range.End, got[2].Range.Start)
				}
			})
		}
	}
}

func TestOnTypeFormattingProcedureHeaderDisabled(t *testing.T) {
	for _, eol := range onTypeEOLs {
		t.Run(eol.name, func(t *testing.T) {
			dir := t.TempDir()
			writeTestFile(t, filepath.Join(dir, ".prereviewcal.json"), `{"lsp": {"formatOnType": false}}`)
			uri := PathToFileURI(filepath.Join(dir, "c50600 - OnType Proc Header.txt"))
			body := "    PROCEDURE Foo@1();\n    \n"
			text := strings.ReplaceAll(fmt.Sprintf(onTypeProcHeaderUnit, body), "\n", eol.eol)
			headerIdx := strings.Index(text, "    PROCEDURE Foo@1();")
			curLineStart := headerIdx + len("    PROCEDURE Foo@1();") + len(eol.eol)
			offset := curLineStart + 4
			pos := NewConverter(text, PositionEncodingUTF16).OffsetToPosition(offset)

			s := newOnTypeServer(uri, text, PositionEncodingUTF16, nil)
			onTypeCheck(t, s, uri, text, PositionEncodingUTF16, pos, "\n", []FormattingTextEdit{}, text)
		})
	}
}

func TestOnTypeFormattingUnclosedTriggerAndZeroArgRecordID(t *testing.T) {
	uri := PathToFileURI(filepath.Join(t.TempDir(), "c50602 - OnType Unclosed.txt"))

	t.Run("zero-arg recordid rparen", func(t *testing.T) {
		line := "      dest.GET(cust.recordid)"
		text := onTypeDoc(onTypeBody(line), "\n")
		s := newOnTypeServer(uri, text, PositionEncodingUTF16, config.Default())
		pos := onTypeCursor(t, text, line, PositionEncodingUTF16)
		wantText := onTypeDoc(onTypeBody("      dest.GET(cust.RECORDID)"), "\n")
		want := []FormattingTextEdit{onTypeEdit(onTypeBodyLine, 20, 28, "RECORDID")}
		onTypeCheck(t, s, uri, text, PositionEncodingUTF16, pos, ")", want, wantText)
	})

	tableDoc := func(body string) string {
		return `OBJECT Table 50602 OnType Unclosed Validate
{
  OBJECT-PROPERTIES
  {
    Date=21.11.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  FIELDS
  {
    { 1   ;   ;No. ;Code20 ;
` + body + `    }
  }
  KEYS
  {
    {    ;No.                                 ;Clustered=Yes }
  }
  CODE
  {
  }
}
`
	}

	t.Run("unclosed OnValidate newline", func(t *testing.T) {
		text := tableDoc(`      OnValidate=BEGIN
        IF TRUE THEN
          begin

`)
		s := newOnTypeServer(uri, text, PositionEncodingUTF16, config.Default())
		pos := onTypeCursor(t, text, "          begin\n", PositionEncodingUTF16)
		wantText := tableDoc(`      OnValidate=BEGIN
        IF TRUE THEN
          BEGIN
            
`)
		want := []FormattingTextEdit{
			onTypeEdit(17, 10, 15, "BEGIN"),
			onTypeEdit(18, 0, 0, "            "),
		}
		onTypeCheck(t, s, uri, text, PositionEncodingUTF16, pos, "\n", want, wantText)
	})

	t.Run("unclosed OnValidate space", func(t *testing.T) {
		text := tableDoc(`      OnValidate=BEGIN
        IF TRUE THEN
          BEGIN
            if 
`)
		s := newOnTypeServer(uri, text, PositionEncodingUTF16, config.Default())
		pos := onTypeCursor(t, text, "            if ", PositionEncodingUTF16)
		wantText := tableDoc(`      OnValidate=BEGIN
        IF TRUE THEN
          BEGIN
            IF 
`)
		want := []FormattingTextEdit{onTypeEdit(18, 12, 14, "IF")}
		onTypeCheck(t, s, uri, text, PositionEncodingUTF16, pos, " ", want, wantText)
	})
}
