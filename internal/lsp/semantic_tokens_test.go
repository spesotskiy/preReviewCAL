package lsp

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"prereviewcal/internal/workspace"
)

// Semantic token type indices (see DefaultSemanticTokensLegend).
const (
	semTokTestTypeParameter  = 0
	semTokTestTypeVariable   = 1
	semTokTestTypeProperty   = 2
	semTokTestTypeFunction   = 3
	semTokTestTypeMethod     = 4
	semTokTestTypeEnumMember = 5
)

const (
	semTokTestModDeclaration    = 1
	semTokTestModReadonly       = 2
	semTokTestModDefaultLibrary = 4
	semTokTestModStatic         = 8
)

const semTokSmallSrc = `OBJECT Table 50121 Small
{
  FIELDS
  {
    { 1 ; ; Status ; Option ; OptionString=Open,Released }
    { 2 ; ; Quantity ; Decimal }
  }
  CODE
  {
    VAR
      CounterG@1000 : Integer;
      MsgG@1001 : TextConst 'ENU=Hi';
    PROCEDURE P@1(ParamP@1000 : Integer) ResultV : Boolean;
    VAR
      LocalL@1001 : Integer;
    BEGIN
      LocalL := ParamP + CounterG;
      Rec.Quantity := LocalL;
      MESSAGE('x');
      ResultV := TRUE;
    END;
    BEGIN
    END.
  }
}
`

const semTokClassSrc = `OBJECT Table 50122 Classified
{
  PROPERTIES
  {
  }
  FIELDS
  {
    { 1 ; ; "No." ; Code20 }
    { 2 ; ; Status ; Option ; OptionString=Open,Released,"Pending Approval" }
    { 3 ; ; Quantity ; Decimal }
  }
  KEYS
  {
    { ; "No." ; Clustered=Yes }
  }
  CODE
  {
    VAR
      GlobalTextG@1000 : TextConst 'ENU=Hi';
      CounterG@1001 : Integer;
      ExtCU@1002 : Codeunit 50200;
      CustG@1003 : Record 50122;

    PROCEDURE DoWork@1(ItemNo@1000 : Code[20]);
    BEGIN
    END;

    PROCEDURE Use@2(ParamP@1000 : Integer; VAR OutP@1001 : Integer) ResultV : Boolean;
    VAR
      LocalL@1002 : Integer;
    BEGIN
      CounterG := ParamP + LocalL;
      CustG.Quantity := CounterG;
      xRec.Quantity := 1;
      CurrPage.CAPTION := 'x';
      Rec.Status := Status::Released;
      Rec.Status := Status::"Pending Approval";
      DoWork('A');
      ExtCU.ExtWork(1, 'B');
      MESSAGE(GlobalTextG);
      IF CustG.FINDFIRST() THEN;
      ResultV := TRUE;
      // CounterG ParamP LocalL in a comment
      MESSAGE('CounterG');
    END;

    BEGIN
    END.
  }
}
`

type semTokTuple struct {
	line   int
	start  int
	length int
	typ    int
	mods   int
}

func semTokDecodeData(t *testing.T, data []uint32) []semTokTuple {
	t.Helper()
	if data == nil {
		t.Fatal("SemanticTokens.Data is nil, want non-nil")
	}
	if len(data)%5 != 0 {
		t.Fatalf("SemanticTokens.Data length %d is not a multiple of 5", len(data))
	}
	out := []semTokTuple{}
	line, ch := 0, 0
	for i := 0; i < len(data); i += 5 {
		dl, ds := int(data[i]), int(data[i+1])
		line += dl
		if dl == 0 {
			ch += ds
		} else {
			ch = ds
		}
		out = append(out, semTokTuple{
			line:   line,
			start:  ch,
			length: int(data[i+2]),
			typ:    int(data[i+3]),
			mods:   int(data[i+4]),
		})
	}
	return out
}

func semTokServer(t *testing.T, uri, text string, st *workspace.Store, enc PositionEncoding) *Server {
	t.Helper()
	s := NewServer(&discardWriter{}, nil)
	if st != nil {
		s.SetWorkspaceStore(st)
	}
	s.registerSemanticTokens()
	if _, ok := s.requests["textDocument/semanticTokens/full"]; !ok {
		t.Fatal("registerSemanticTokens did not register semanticTokens/full")
	}
	if _, ok := s.requests["textDocument/semanticTokens/range"]; !ok {
		t.Fatal("registerSemanticTokens did not register semanticTokens/range")
	}
	if enc != "" {
		s.mu.Lock()
		s.encoding = enc
		s.mu.Unlock()
	}
	s.Documents().Open(uri, "cal", 1, text)
	return s
}

func semTokFull(t *testing.T, s *Server, uri string) ([]uint32, []semTokTuple) {
	t.Helper()
	params, err := json.Marshal(SemanticTokensParams{TextDocument: TextDocumentIdentifier{URI: uri}})
	if err != nil {
		t.Fatal(err)
	}
	res, err := s.handleSemanticTokensFull(context.Background(), params)
	if err != nil {
		t.Fatalf("handleSemanticTokensFull: %v", err)
	}
	toks, ok := res.(SemanticTokens)
	if !ok {
		t.Fatalf("handleSemanticTokensFull result type %T, want SemanticTokens", res)
	}
	return toks.Data, semTokDecodeData(t, toks.Data)
}

func semTokRange(t *testing.T, s *Server, uri string, rng Range) ([]uint32, []semTokTuple) {
	t.Helper()
	params, err := json.Marshal(SemanticTokensRangeParams{
		TextDocument: TextDocumentIdentifier{URI: uri},
		Range:        rng,
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err := s.handleSemanticTokensRange(context.Background(), params)
	if err != nil {
		t.Fatalf("handleSemanticTokensRange: %v", err)
	}
	toks, ok := res.(SemanticTokens)
	if !ok {
		t.Fatalf("handleSemanticTokensRange result type %T, want SemanticTokens", res)
	}
	return toks.Data, semTokDecodeData(t, toks.Data)
}

// semTokPosOf returns the UTF-16 position of the nth occurrence of substr.
func semTokPosOf(t *testing.T, text, substr string, occurrence int) Position {
	t.Helper()
	pos := 0
	for i := 0; ; i++ {
		idx := strings.Index(text[pos:], substr)
		if idx < 0 {
			t.Fatalf("substring %q occurrence %d not found", substr, occurrence)
		}
		at := pos + idx
		if i == occurrence {
			return NewConverter(text, PositionEncodingUTF16).OffsetToPosition(at)
		}
		pos = at + len(substr)
	}
}

// semTokExpectToken asserts there is a token exactly at the nth occurrence
// of substr with the given type/modifiers, and returns it.
func semTokExpectToken(t *testing.T, toks []semTokTuple, text, substr string, occurrence, typ, mods int) semTokTuple {
	t.Helper()
	p := semTokPosOf(t, text, substr, occurrence)
	wantLen := len([]rune(substr))
	for _, tok := range toks {
		if tok.line == p.Line && tok.start == p.Character {
			if tok.typ != typ || tok.mods != mods || tok.length != wantLen {
				t.Fatalf("token at %q occurrence %d (%d,%d): got %+v, want type=%d mods=%d len=%d",
					substr, occurrence, p.Line, p.Character, tok, typ, mods, wantLen)
			}
			return tok
		}
	}
	t.Fatalf("no semantic token at %q occurrence %d (%d,%d); tokens=%+v", substr, occurrence, p.Line, p.Character, toks)
	return semTokTuple{}
}

func semTokExpectAbsent(t *testing.T, toks []semTokTuple, text, substr string, occurrence int) {
	t.Helper()
	p := semTokPosOf(t, text, substr, occurrence)
	for _, tok := range toks {
		if tok.line == p.Line && tok.start == p.Character {
			t.Fatalf("unexpected semantic token at %q occurrence %d (%d,%d): %+v", substr, occurrence, p.Line, p.Character, tok)
		}
	}
}

func semTokTupleAt(t *testing.T, toks []semTokTuple, line, start int) semTokTuple {
	t.Helper()
	for _, tok := range toks {
		if tok.line == line && tok.start == start {
			return tok
		}
	}
	t.Fatalf("no token at (%d,%d); tokens=%+v", line, start, toks)
	return semTokTuple{}
}

func TestSemanticTokensLegendExact(t *testing.T) {
	legend := DefaultSemanticTokensLegend()
	wantTypes := []string{"parameter", "variable", "property", "function", "method", "enumMember", "type", "keyword"}
	wantMods := []string{"declaration", "readonly", "defaultLibrary", "static"}
	if !reflect.DeepEqual(legend.TokenTypes, wantTypes) {
		t.Fatalf("TokenTypes = %v, want %v", legend.TokenTypes, wantTypes)
	}
	if !reflect.DeepEqual(legend.TokenModifiers, wantMods) {
		t.Fatalf("TokenModifiers = %v, want %v", legend.TokenModifiers, wantMods)
	}
}

func TestSemanticTokensFullExactSmallDocument(t *testing.T) {
	const uri = "file:///semtok-small.txt"
	s := semTokServer(t, uri, semTokSmallSrc, nil, "")
	_, toks := semTokFull(t, s, uri)

	at := func(substr string, occurrence int) (int, int, int) {
		p := semTokPosOf(t, semTokSmallSrc, substr, occurrence)
		return p.Line, p.Character, len([]rune(substr))
	}
	mk := func(substr string, occurrence, typ, mods int) semTokTuple {
		line, start, length := at(substr, occurrence)
		return semTokTuple{line: line, start: start, length: length, typ: typ, mods: mods}
	}
	want := []semTokTuple{
		mk("Status", 0, semTokTestTypeProperty, semTokTestModDeclaration),
		mk("Quantity", 0, semTokTestTypeProperty, semTokTestModDeclaration),
		mk("CounterG", 0, semTokTestTypeVariable, semTokTestModDeclaration|semTokTestModStatic),
		mk("MsgG", 0, semTokTestTypeVariable, semTokTestModDeclaration|semTokTestModStatic|semTokTestModReadonly),
		mk("P@1", 0, semTokTestTypeFunction, semTokTestModDeclaration), // placeholder fixed below
		mk("ParamP", 0, semTokTestTypeParameter, semTokTestModDeclaration),
		mk("ResultV", 0, semTokTestTypeVariable, semTokTestModDeclaration),
		mk("LocalL", 0, semTokTestTypeVariable, semTokTestModDeclaration),
		mk("LocalL", 1, semTokTestTypeVariable, 0),
		mk("ParamP", 1, semTokTestTypeParameter, 0),
		mk("CounterG", 1, semTokTestTypeVariable, semTokTestModStatic),
		mk("Rec", 0, semTokTestTypeVariable, semTokTestModDefaultLibrary),
		mk("Quantity", 1, semTokTestTypeProperty, 0),
		mk("LocalL", 2, semTokTestTypeVariable, 0),
		mk("MESSAGE", 0, semTokTestTypeFunction, semTokTestModDefaultLibrary),
		mk("ResultV", 1, semTokTestTypeVariable, 0),
	}
	// The procedure name token is just "P", not "P@1".
	want[4] = mk("PROCEDURE P", 0, semTokTestTypeFunction, semTokTestModDeclaration)
	want[4].start += len("PROCEDURE ")
	want[4].length = len("P")

	if !reflect.DeepEqual(toks, want) {
		t.Fatalf("semantic tokens mismatch:\n got: %+v\nwant: %+v", toks, want)
	}
}

func TestSemanticTokensFullClassification(t *testing.T) {
	st := inlayStore(t, map[string]string{
		"c50200 - Ext Helper.txt": inlayExtCUSrc,
	})
	const uri = "file:///semtok-class.txt"
	s := semTokServer(t, uri, semTokClassSrc, st, "")
	_, toks := semTokFull(t, s, uri)
	src := semTokClassSrc

	// Field declarations.
	semTokExpectToken(t, toks, src, "Status", 0, semTokTestTypeProperty, semTokTestModDeclaration)
	semTokExpectToken(t, toks, src, "Quantity", 0, semTokTestTypeProperty, semTokTestModDeclaration)

	// Globals: declaration vs reference, static, TextConst readonly.
	semTokExpectToken(t, toks, src, "GlobalTextG", 0, semTokTestTypeVariable, semTokTestModDeclaration|semTokTestModStatic|semTokTestModReadonly)
	semTokExpectToken(t, toks, src, "GlobalTextG", 1, semTokTestTypeVariable, semTokTestModStatic|semTokTestModReadonly)
	semTokExpectToken(t, toks, src, "CounterG", 0, semTokTestTypeVariable, semTokTestModDeclaration|semTokTestModStatic)
	semTokExpectToken(t, toks, src, "ExtCU", 0, semTokTestTypeVariable, semTokTestModDeclaration|semTokTestModStatic)
	semTokExpectToken(t, toks, src, "CustG", 0, semTokTestTypeVariable, semTokTestModDeclaration|semTokTestModStatic)

	// Procedure declarations are functions with declaration modifier.
	semTokExpectToken(t, toks, src, "DoWork", 0, semTokTestTypeFunction, semTokTestModDeclaration)
	semTokExpectToken(t, toks, src, "Use", 0, semTokTestTypeFunction, semTokTestModDeclaration)

	// Params / locals / return var declarations and references.
	semTokExpectToken(t, toks, src, "ItemNo", 0, semTokTestTypeParameter, semTokTestModDeclaration)
	semTokExpectToken(t, toks, src, "ParamP", 0, semTokTestTypeParameter, semTokTestModDeclaration)
	semTokExpectToken(t, toks, src, "OutP", 0, semTokTestTypeParameter, semTokTestModDeclaration)
	semTokExpectToken(t, toks, src, "ResultV", 0, semTokTestTypeVariable, semTokTestModDeclaration)
	semTokExpectToken(t, toks, src, "LocalL", 0, semTokTestTypeVariable, semTokTestModDeclaration)
	semTokExpectToken(t, toks, src, "ParamP", 1, semTokTestTypeParameter, 0)
	semTokExpectToken(t, toks, src, "LocalL", 1, semTokTestTypeVariable, 0)

	// References in the body.
	semTokExpectToken(t, toks, src, "CounterG", 1, semTokTestTypeVariable, semTokTestModStatic)
	semTokExpectToken(t, toks, src, "CustG", 1, semTokTestTypeVariable, semTokTestModStatic)
	semTokExpectToken(t, toks, src, "Quantity", 1, semTokTestTypeProperty, 0)
	semTokExpectToken(t, toks, src, "xRec", 0, semTokTestTypeVariable, semTokTestModDefaultLibrary)
	semTokExpectToken(t, toks, src, "CurrPage", 0, semTokTestTypeVariable, semTokTestModDefaultLibrary)
	semTokExpectToken(t, toks, src, "Rec", 2, semTokTestTypeVariable, semTokTestModDefaultLibrary)
	semTokExpectToken(t, toks, src, "Status", 1, semTokTestTypeProperty, 0)
	semTokExpectToken(t, toks, src, "Released", 1, semTokTestTypeEnumMember, 0)
	semTokExpectToken(t, toks, src, `"Pending Approval"`, 1, semTokTestTypeEnumMember, 0)
	semTokExpectToken(t, toks, src, "DoWork", 1, semTokTestTypeFunction, 0)
	semTokExpectToken(t, toks, src, "ExtCU", 1, semTokTestTypeVariable, semTokTestModStatic)
	semTokExpectToken(t, toks, src, "ExtWork", 0, semTokTestTypeMethod, 0)
	semTokExpectToken(t, toks, src, "MESSAGE", 0, semTokTestTypeFunction, semTokTestModDefaultLibrary)
	semTokExpectToken(t, toks, src, "FINDFIRST", 0, semTokTestTypeMethod, semTokTestModDefaultLibrary)
	semTokExpectToken(t, toks, src, "ResultV", 1, semTokTestTypeVariable, 0)

	// Comments and string literals receive no variable/function tokens:
	// CounterG inside the // comment and inside 'CounterG' must be absent.
	semTokExpectAbsent(t, toks, src, "CounterG ParamP", 0)
	semTokExpectAbsent(t, toks, src, "'CounterG'", 0)
	// The quoted contents start one char after the opening quote.
	p := semTokPosOf(t, src, "'CounterG'", 0)
	for _, tok := range toks {
		if tok.line == p.Line && tok.start == p.Character+1 {
			t.Fatalf("string literal content received a semantic token: %+v", tok)
		}
	}
}

func TestSemanticTokensRangeSubsetAndDelta(t *testing.T) {
	st := inlayStore(t, map[string]string{
		"c50200 - Ext Helper.txt": inlayExtCUSrc,
	})
	const uri = "file:///semtok-class.txt"
	s := semTokServer(t, uri, semTokClassSrc, st, "")
	_, full := semTokFull(t, s, uri)

	startPos := semTokPosOf(t, semTokClassSrc, "CounterG := ParamP", 0)
	endPos := semTokPosOf(t, semTokClassSrc, "ResultV := TRUE", 0)
	rng := Range{
		Start: Position{Line: startPos.Line, Character: 0},
		End:   Position{Line: endPos.Line + 1, Character: 0},
	}
	data, toks := semTokRange(t, s, uri, rng)

	// Every emitted token lies inside the requested lines.
	for _, tok := range toks {
		if tok.line < rng.Start.Line || tok.line >= rng.End.Line {
			t.Fatalf("range token %+v outside [%d,%d)", tok, rng.Start.Line, rng.End.Line)
		}
	}
	// The range result must equal the full result filtered to the range.
	var want []semTokTuple
	for _, tok := range full {
		if tok.line >= rng.Start.Line && tok.line < rng.End.Line {
			want = append(want, tok)
		}
	}
	if !reflect.DeepEqual(toks, want) {
		t.Fatalf("range tokens mismatch:\n got: %+v\nwant: %+v", toks, want)
	}
	if len(toks) == 0 {
		t.Fatal("range tokens empty, want non-empty subset")
	}
	// First delta is relative to (0,0): deltaLine = first token line,
	// deltaStartChar = first token start character.
	if len(data) < 5 || int(data[0]) != toks[0].line || int(data[1]) != toks[0].start {
		t.Fatalf("first delta = %v, want [%d %d ...] for first token %+v", data, toks[0].line, toks[0].start, toks[0])
	}
	// Globals declared before the range must not appear inside it as
	// declarations (their uses may).
	for _, tok := range toks {
		if tok.line == startPos.Line && tok.start == 0 {
			t.Fatalf("unexpected token at range start: %+v", tok)
		}
	}
}

func TestSemanticTokensCyrillicUTF16UTF8BOM(t *testing.T) {
	lines := []string{
		"OBJECT Codeunit 50140 Cyr Test",
		"{",
		"  CODE",
		"  {",
		"    PROCEDURE P@1();",
		"    VAR",
		"      СчётL@1000 : Integer;",
		"    BEGIN",
		"      { 😀 Привет } СчётL := 1;",
		"    END;",
		"",
		"    BEGIN",
		"    END.",
		"  }",
		"}",
	}
	text := "\uFEFF" + strings.Join(lines, "\n") + "\n"

	// Body line index is 8. Prefix before СчётL on that line:
	// 6 spaces + "{ " (2) + emoji + " Привет } " (10 runes).
	// UTF-16: 6+2+2+10 = 20, token length 5 runes.
	// UTF-8 bytes:  6+2+4+1+12+3 = 28, token length 9 bytes.
	cases := []struct {
		name      string
		enc       PositionEncoding
		declStart int
		declLen   int
		bodyStart int
		bodyLen   int
	}{
		{"utf16", PositionEncodingUTF16, 6, 5, 20, 5},
		{"utf8", PositionEncodingUTF8, 6, 9, 28, 9},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			const uri = "file:///semtok-cyr.txt"
			s := semTokServer(t, uri, text, nil, tc.enc)
			_, toks := semTokFull(t, s, uri)

			decl := semTokTupleAt(t, toks, 6, tc.declStart)
			if decl.length != tc.declLen || decl.typ != semTokTestTypeVariable || decl.mods != semTokTestModDeclaration {
				t.Fatalf("Cyrillic decl token = %+v, want len=%d type=variable mods=declaration", decl, tc.declLen)
			}
			body := semTokTupleAt(t, toks, 8, tc.bodyStart)
			if body.length != tc.bodyLen || body.typ != semTokTestTypeVariable || body.mods != 0 {
				t.Fatalf("Cyrillic body token = %+v, want len=%d type=variable mods=0", body, tc.bodyLen)
			}
		})
	}
}

const semTokReportSrc = `OBJECT Report 50123 Classified Report
{
  PROPERTIES
  {
  }
  DATASET
  {
    { 1 ; ; ItemLbl ; DataItem ; DataItemTable=Table50122 }
  }
  CODE
  {
    PROCEDURE Show@1();
    BEGIN
      ItemLbl.Quantity := 1;
    END;

    BEGIN
    END.
  }
}
`

func TestSemanticTokensDataItemDeclarationAndReference(t *testing.T) {
	st := inlayStore(t, map[string]string{
		"t50122 - Classified.txt": semTokClassSrc,
	})
	const uri = "file:///semtok-report.txt"
	s := semTokServer(t, uri, semTokReportSrc, st, "")
	_, toks := semTokFull(t, s, uri)
	semTokExpectToken(t, toks, semTokReportSrc, "ItemLbl", 0, semTokTestTypeVariable, semTokTestModDeclaration)
	semTokExpectToken(t, toks, semTokReportSrc, "ItemLbl", 1, semTokTestTypeVariable, 0)
	semTokExpectToken(t, toks, semTokReportSrc, "Quantity", 0, semTokTestTypeProperty, 0)
}

const semTokTriggerCodeunitSrc = `OBJECT Codeunit 50150 Trigger Run
{
  PROPERTIES
  {
    Caption='OnRun field';
    OnRun=VAR
            Msg@1000 : TextConst 'ENU=Hi OnRun';
          BEGIN
            // OnRun in a comment
            MESSAGE(Msg);
            MESSAGE('OnRun');
          END;
  }
  CODE
  {
    BEGIN
    END.
  }
}
`

const semTokTriggerTableSrc = "\uFEFF" + `OBJECT Table 50151 Trigger Field
{
  PROPERTIES
  {
    Caption='OnValidate field';
  }
  FIELDS
  {
    { 1   ;   ;"😀 Поле"         ;Code20         ;OnValidate=VAR
                                                       Check@1000 : Boolean;
                                                     BEGIN
                                                       // OnValidate in a comment
                                                       Check := TRUE;
                                                       MESSAGE('OnValidate');
                                                     END; }
    { 2   ;   ;Quantity           ;Integer        ;OnValidate=BEGIN
                                                       MESSAGE('OnValidate');
                                                     END; }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`

func TestSemanticTokensTriggerPropertyOnRun(t *testing.T) {
	const uri = "file:///semtok-trigger-codeunit.txt"
	const src = semTokTriggerCodeunitSrc
	s := semTokServer(t, uri, src, nil, "")
	_, toks := semTokFull(t, s, uri)
	semTokExpectToken(t, toks, src, "OnRun", 1, semTokTestTypeFunction, semTokTestModDeclaration)
	semTokExpectToken(t, toks, src, "Msg", 0, semTokTestTypeVariable, semTokTestModDeclaration)
	// Caption, TextConst, comment, and string literal.
	for _, occurrence := range []int{0, 2, 3, 4} {
		semTokExpectAbsent(t, toks, src, "OnRun", occurrence)
	}
}

func TestSemanticTokensTriggerFieldOnValidate(t *testing.T) {
	const uri = "file:///semtok-trigger-table.txt"
	const src = semTokTriggerTableSrc
	s := semTokServer(t, uri, src, nil, PositionEncodingUTF16)
	_, toks := semTokFull(t, s, uri)
	semTokExpectToken(t, toks, src, "Check", 0, semTokTestTypeVariable, semTokTestModDeclaration)
	for _, occurrence := range []int{0, 2, 3, 5} {
		semTokExpectAbsent(t, toks, src, "OnValidate", occurrence)
	}

	// Both OnValidate=VAR and OnValidate=BEGIN, excluding the field and '='.
	for _, occurrence := range []int{1, 4} {
		want := semTokExpectToken(t, toks, src, "OnValidate", occurrence, semTokTestTypeFunction, semTokTestModDeclaration)
		start := Position{Line: want.line, Character: want.start}
		end := Position{Line: want.line, Character: want.start + want.length}
		_, got := semTokRange(t, s, uri, Range{Start: start, End: end})
		if !reflect.DeepEqual(got, []semTokTuple{want}) {
			t.Fatalf("trigger range = %+v, want only %+v", got, want)
		}
		_, got = semTokRange(t, s, uri, Range{Start: end, End: Position{Line: end.Line, Character: end.Character + 1}})
		if len(got) != 0 {
			t.Fatalf("unexpected tokens on '=': %+v", got)
		}
	}
}

func TestSemanticTokensTriggerWithBOM(t *testing.T) {
	const uri = "file:///semtok-trigger-encoding.txt"
	// The quoted field before OnValidate contains an emoji and Cyrillic letters.
	for enc, col := range map[PositionEncoding]int{PositionEncodingUTF16: 50, PositionEncodingUTF8: 56} {
		s := semTokServer(t, uri, semTokTriggerTableSrc, nil, enc)
		_, toks := semTokFull(t, s, uri)
		want := semTokTuple{line: 8, start: col, length: len("OnValidate"), typ: semTokTestTypeFunction, mods: semTokTestModDeclaration}
		if got := semTokTupleAt(t, toks, want.line, col); got != want {
			t.Fatalf("%s trigger token = %+v, want %+v", enc, got, want)
		}
	}
}

func TestSemanticTokensNegativeCases(t *testing.T) {
	s := NewServer(&discardWriter{}, nil)
	s.registerSemanticTokens()

	// Unopened document.
	data, toks := semTokFull(t, s, "file:///never-opened.txt")
	if data == nil || len(data) != 0 || len(toks) != 0 {
		t.Fatalf("unopened: data=%v toks=%+v, want empty non-nil", data, toks)
	}
	_, rtoks := semTokRange(t, s, "file:///never-opened.txt", Range{Start: Position{0, 0}, End: Position{5, 0}})
	if len(rtoks) != 0 {
		t.Fatalf("unopened range tokens = %+v, want empty", rtoks)
	}

	// Unparseable and empty documents.
	for _, tc := range []struct{ uri, text string }{
		{"file:///semtok-bad.txt", "this is not a cal object {{{"},
		{"file:///semtok-empty.txt", ""},
	} {
		s.Documents().Open(tc.uri, "cal", 1, tc.text)
		data, toks := semTokFull(t, s, tc.uri)
		if data == nil || len(data) != 0 || len(toks) != 0 {
			t.Fatalf("%s: data=%v toks=%+v, want empty non-nil", tc.uri, data, toks)
		}
	}
}

func TestSemanticTokensAndInlayHintsOverServe(t *testing.T) {
	c := startServer(t, func(s *Server) {
		s.registerInlayHints()
		s.registerSemanticTokens()
	})
	initializeServer(t, c, []string{"utf-8"}, "", nil)

	const uri = "file:///serve-semtok.txt"
	c.notify("textDocument/didOpen", DidOpenTextDocumentParams{
		TextDocument: TextDocumentItem{URI: uri, LanguageID: "cal", Version: 1, Text: semTokSmallSrc},
	})

	recvID := func(id int) clientMessage {
		t.Helper()
		for {
			m := c.recv()
			if string(m.ID) == fmt.Sprintf("%d", id) {
				if m.Error != nil {
					t.Fatalf("request %d failed over Serve: %+v", id, m.Error)
				}
				return m
			}
			// Skip publishDiagnostics and other notifications.
		}
	}

	// inlayHint over JSON-RPC.
	lines := strings.Count(semTokSmallSrc, "\n") + 1
	c.request(10, "textDocument/inlayHint", map[string]any{
		"textDocument": map[string]any{"uri": uri},
		"range":        map[string]any{"start": map[string]any{"line": 0, "character": 0}, "end": map[string]any{"line": lines, "character": 0}},
	})
	m := recvID(10)
	if string(m.Result) == "null" {
		t.Fatal("inlayHint over Serve returned null, want []")
	}
	var hints []InlayHint
	if err := json.Unmarshal(m.Result, &hints); err != nil {
		t.Fatalf("decode inlayHint result %s: %v", m.Result, err)
	}
	if hints == nil || len(hints) != 0 {
		t.Fatalf("inlayHint over Serve = %+v, want empty non-nil for small source", hints)
	}

	// semanticTokens/full over JSON-RPC.
	c.request(11, "textDocument/semanticTokens/full", map[string]any{
		"textDocument": map[string]any{"uri": uri},
	})
	m = recvID(11)
	if string(m.Result) == "null" {
		t.Fatal("semanticTokens/full over Serve returned null")
	}
	var full SemanticTokens
	if err := json.Unmarshal(m.Result, &full); err != nil {
		t.Fatalf("decode semanticTokens/full %s: %v", m.Result, err)
	}
	toks := semTokDecodeData(t, full.Data)
	if len(toks) == 0 {
		t.Fatal("semanticTokens/full over Serve returned no tokens")
	}
	semTokExpectToken(t, toks, semTokSmallSrc, "MESSAGE", 0, semTokTestTypeFunction, semTokTestModDefaultLibrary)
	semTokExpectToken(t, toks, semTokSmallSrc, "ParamP", 0, semTokTestTypeParameter, semTokTestModDeclaration)

	// semanticTokens/range over JSON-RPC (the MESSAGE line only).
	msgPos := semTokPosOf(t, semTokSmallSrc, "MESSAGE", 0)
	c.request(12, "textDocument/semanticTokens/range", map[string]any{
		"textDocument": map[string]any{"uri": uri},
		"range":        map[string]any{"start": map[string]any{"line": msgPos.Line, "character": 0}, "end": map[string]any{"line": msgPos.Line + 1, "character": 0}},
	})
	m = recvID(12)
	var ranged SemanticTokens
	if err := json.Unmarshal(m.Result, &ranged); err != nil {
		t.Fatalf("decode semanticTokens/range %s: %v", m.Result, err)
	}
	rtoks := semTokDecodeData(t, ranged.Data)
	wantRTok := semTokTuple{line: msgPos.Line, start: msgPos.Character, length: len("MESSAGE"), typ: semTokTestTypeFunction, mods: semTokTestModDefaultLibrary}
	if !reflect.DeepEqual(rtoks, []semTokTuple{wantRTok}) {
		t.Fatalf("semanticTokens/range over Serve = %+v, want [%+v]", rtoks, wantRTok)
	}
	if len(ranged.Data) < 2 || int(ranged.Data[0]) != msgPos.Line || int(ranged.Data[1]) != msgPos.Character {
		t.Fatalf("range first delta = %v, want deltaLine=%d deltaStart=%d", ranged.Data, msgPos.Line, msgPos.Character)
	}

	// inlayHint with actual hints over JSON-RPC (nested calls document).
	const nestedURI = "file:///serve-inlay.txt"
	c.notify("textDocument/didOpen", DidOpenTextDocumentParams{
		TextDocument: TextDocumentItem{URI: nestedURI, LanguageID: "cal", Version: 1, Text: inlayNestedSrc},
	})
	nlines := strings.Count(inlayNestedSrc, "\n") + 1
	c.request(13, "textDocument/inlayHint", map[string]any{
		"textDocument": map[string]any{"uri": nestedURI},
		"range":        map[string]any{"start": map[string]any{"line": 0, "character": 0}, "end": map[string]any{"line": nlines, "character": 0}},
	})
	m = recvID(13)
	var nhints []InlayHint
	if err := json.Unmarshal(m.Result, &nhints); err != nil {
		t.Fatalf("decode nested inlayHint result %s: %v", m.Result, err)
	}
	wantLabels := []string{"OuterA:", "InnerA:", "InnerB:", "OuterB:"}
	if len(nhints) != len(wantLabels) {
		t.Fatalf("nested inlayHint over Serve = %+v, want %d hints %v", nhints, len(wantLabels), wantLabels)
	}
	for i, want := range wantLabels {
		if nhints[i].Label != want || nhints[i].Kind != InlayHintKindParameter || !nhints[i].PaddingRight || nhints[i].PaddingLeft {
			t.Fatalf("nested hint %d = %+v, want label %q kind=parameter paddingRight", i, nhints[i], want)
		}
	}
	innerPos := semTokPosOf(t, inlayNestedSrc, "Inner(1, 2)", 0)
	if nhints[0].Position != innerPos {
		t.Fatalf("first nested hint position = %+v, want %+v", nhints[0].Position, innerPos)
	}

	c.notify("exit", nil)
	_ = c.waitExit()
}

const semTokNewBuiltinsSrc = `OBJECT Codeunit 50160 New Builtins
{
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE P@1();
    VAR
      IntL@1000 : Integer;
      DTValL@1001 : DateTime;
      UserSecurityIdL@1002 : GUID;
      InL@1003 : InStream;
      OutL@1004 : OutStream;
    BEGIN
      IntL := GLOBALLANGUAGE;
      IntL := WINDOWSLANGUAGE;
      UserSecurityIdL := USERSECURITYID;
      IF ISNULL(UserSecurityIdL) THEN;
      COPYSTREAM(InL, OutL);
      DTValL := ROUNDDATETIME(DTValL, 1000);
    END;

    BEGIN
    END.
  }
}
`

func TestSemanticTokensNewBuiltinsDefaultLibrary(t *testing.T) {
	const uri = "file:///semtok-new-builtins.txt"
	const src = semTokNewBuiltinsSrc
	s := semTokServer(t, uri, src, nil, "")
	_, toks := semTokFull(t, s, uri)

	for _, name := range []string{
		"GLOBALLANGUAGE", "WINDOWSLANGUAGE", "USERSECURITYID",
		"ISNULL", "COPYSTREAM", "ROUNDDATETIME",
	} {
		semTokExpectToken(t, toks, src, name, 0, semTokTestTypeFunction, semTokTestModDefaultLibrary)
	}

	// Declared user variable: variable token, no defaultLibrary modifier.
	semTokExpectToken(t, toks, src, "UserSecurityIdL", 0, semTokTestTypeVariable, semTokTestModDeclaration)
	semTokExpectToken(t, toks, src, "UserSecurityIdL", 1, semTokTestTypeVariable, 0)
	semTokExpectToken(t, toks, src, "UserSecurityIdL", 2, semTokTestTypeVariable, 0)
}
