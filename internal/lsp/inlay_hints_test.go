package lsp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/workspace"
)

const inlayOwnSrc = `OBJECT Codeunit 50130 Inlay Own
{
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE DoWork@1(ItemNo@1000 : Code[20]; VAR OutP@1001 : Text[20]; ParamP@1002 : Integer);
    BEGIN
    END;

    PROCEDURE Caller@2();
    VAR
      CodeL@1000 : Code[20];
      ItemNo@1001 : Code[20];
      CustL@1002 : Record 50120;
    BEGIN
      DoWork('A-01', CodeL, 42);
      DoWork(ItemNo, CodeL, ParamP);
      DoWork(CustL."No.", CodeL, 7);
      MESSAGE('hi');
      UnknownProc(1);
      DoWork();
    END;

    BEGIN
    END.
  }
}
`

const inlayExtCUSrc = `OBJECT Codeunit 50200 Ext Helper
{
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE ExtWork@1(ExtNum@1000 : Integer; ExtCode@1001 : Code[10]);
    BEGIN
    END;

    BEGIN
    END.
  }
}
`

const inlayConsumerSrc = `OBJECT Codeunit 50131 Inlay Consumer
{
  PROPERTIES
  {
  }
  CODE
  {
    VAR
      ExtCU@1000 : Codeunit 50200;

    PROCEDURE Caller@1();
    BEGIN
      ExtCU.ExtWork(10, 'ABC');
    END;

    BEGIN
    END.
  }
}
`

const inlayNestedSrc = `OBJECT Codeunit 50132 Inlay Nested
{
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE Inner@1(InnerA@1000 : Integer; InnerB@1001 : Integer) : Integer;
    BEGIN
      EXIT(InnerA + InnerB);
    END;

    PROCEDURE Outer@2(OuterA@1000 : Integer; OuterB@1001 : Text[10]) : Integer;
    BEGIN
      EXIT(OuterA);
    END;

    PROCEDURE Caller@3();
    BEGIN
      Outer(Inner(1, 2), 'x');
    END;

    BEGIN
    END.
  }
}
`

const inlayOptionSrc = `OBJECT Table 50133 Inlay Options
{
  PROPERTIES
  {
  }
  FIELDS
  {
    { 1 ; ; Status ; Option ; OptionString=Open,Released,"Pending Approval" }
    { 2 ; ; DocStatus ; Option ; OptionString=,Open,Released }
  }
  KEYS
  {
    { ; Status ; Clustered=Yes }
  }
  CODE
  {
    PROCEDURE Caller@1();
    BEGIN
      Rec.Status := Status::Released;
      Rec.Status := Status::"Pending Approval";
      Rec.DocStatus := DocStatus::Open;
      Rec.DocStatus := DocStatus::Released;
      Rec.Status := Rec.Status::Released;
    END;

    BEGIN
    END.
  }
}
`

func inlayStore(t *testing.T, files map[string]string) *workspace.Store {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	st := workspace.NewStore(config.Default().FileNaming)
	if _, err := st.LoadDirs(dir); err != nil {
		t.Fatal(err)
	}
	return st
}

func inlayServer(t *testing.T, uri, text string, st *workspace.Store) *Server {
	t.Helper()
	s := NewServer(&discardWriter{}, nil)
	if st != nil {
		s.SetWorkspaceStore(st)
	}
	s.registerInlayHints()
	if _, ok := s.requests["textDocument/inlayHint"]; !ok {
		t.Fatal("registerInlayHints did not register textDocument/inlayHint")
	}
	s.Documents().Open(uri, "cal", 1, text)
	return s
}

func inlayHints(t *testing.T, s *Server, uri string, rng Range) []InlayHint {
	t.Helper()
	params, err := json.Marshal(InlayHintParams{
		TextDocument: TextDocumentIdentifier{URI: uri},
		Range:        rng,
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err := s.handleInlayHint(context.Background(), params)
	if err != nil {
		t.Fatalf("handleInlayHint: %v", err)
	}
	hints, ok := res.([]InlayHint)
	if !ok {
		t.Fatalf("handleInlayHint result type %T, want []InlayHint", res)
	}
	if hints == nil {
		t.Fatal("handleInlayHint returned nil slice, want non-nil []InlayHint{}")
	}
	return hints
}

func inlayLineCount(text string) int {
	return strings.Count(text, "\n") + 1
}

func inlayFullRange(text string) Range {
	return Range{Start: Position{Line: 0, Character: 0}, End: Position{Line: inlayLineCount(text), Character: 0}}
}

// inlayPos returns the UTF-16 position (ASCII test sources) of the nth
// (0-based) occurrence of substr in text.
func inlayPos(t *testing.T, text, substr string, occurrence int) Position {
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

func inlayParamHint(pos Position, label string) InlayHint {
	return InlayHint{Position: pos, Label: label, Kind: InlayHintKindParameter, PaddingRight: true}
}

func inlayOptionHint(pos Position, idx int) InlayHint {
	return InlayHint{Position: pos, Label: "(" + string(rune('0'+idx)) + ")", Kind: InlayHintKindType, PaddingLeft: true}
}

func inlayPosAfter(t *testing.T, text, substr string, occurrence int) Position {
	t.Helper()
	p := inlayPos(t, text, substr, occurrence)
	// Advance by the UTF-16 length of substr (ASCII in these tests, but
	// quoted option values like "Pending Approval" are ASCII too).
	p.Character += len([]rune(substr))
	return p
}

func TestInlayHintsOwnProcedureLiteralVarAndSuppression(t *testing.T) {
	const uri = "file:///inlay-own.txt"
	s := inlayServer(t, uri, inlayOwnSrc, nil)
	got := inlayHints(t, s, uri, inlayFullRange(inlayOwnSrc))

	// Line: DoWork('A-01', CodeL, 42); -> all three parameter hints.
	// Line: DoWork(ItemNo, CodeL, ParamP); -> ItemNo suppressed (single
	// identifier equal to param ItemNo) and ParamP suppressed (argument
	// identifier equals param ParamP); only VAR OutP remains. ParamP is
	// not declared in Caller, so the second line's third argument is
	// still a plain single identifier named ParamP.
	// Line: DoWork(CustL."No.", CodeL, 7); -> all three hints (member
	// access is not a single identifier).
	// MESSAGE, UnknownProc and DoWork() produce no hints.
	want := []InlayHint{
		inlayParamHint(inlayPos(t, inlayOwnSrc, "'A-01'", 0), "ItemNo:"),
		inlayParamHint(inlayPos(t, inlayOwnSrc, "CodeL, 42", 0), "VAR OutP:"),
		inlayParamHint(inlayPos(t, inlayOwnSrc, "42", 0), "ParamP:"),
		inlayParamHint(inlayPos(t, inlayOwnSrc, "CodeL, ParamP", 0), "VAR OutP:"),
		inlayParamHint(inlayPos(t, inlayOwnSrc, "CustL", 1), "ItemNo:"),
		inlayParamHint(inlayPos(t, inlayOwnSrc, "CodeL, 7", 0), "VAR OutP:"),
		inlayParamHint(inlayPos(t, inlayOwnSrc, "7);", 0), "ParamP:"),
	}

	if !reflect.DeepEqual(got, want) {
		t.Fatalf("inlay hints mismatch:\n got: %+v\nwant: %+v", got, want)
	}
}

func TestInlayHintsExternalCodeunitProcedure(t *testing.T) {
	st := inlayStore(t, map[string]string{
		"c50200 - Ext Helper.txt": inlayExtCUSrc,
	})
	const uri = "file:///inlay-consumer.txt"
	s := inlayServer(t, uri, inlayConsumerSrc, st)
	got := inlayHints(t, s, uri, inlayFullRange(inlayConsumerSrc))
	want := []InlayHint{
		inlayParamHint(inlayPos(t, inlayConsumerSrc, "10, 'ABC'", 0), "ExtNum:"),
		inlayParamHint(inlayPos(t, inlayConsumerSrc, "'ABC'", 0), "ExtCode:"),
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("external inlay hints mismatch:\n got: %+v\nwant: %+v", got, want)
	}
}

func TestInlayHintsNestedCalls(t *testing.T) {
	const uri = "file:///inlay-nested.txt"
	s := inlayServer(t, uri, inlayNestedSrc, nil)
	got := inlayHints(t, s, uri, inlayFullRange(inlayNestedSrc))
	inner := inlayPos(t, inlayNestedSrc, "Inner(1, 2)", 0)
	one := inlayPos(t, inlayNestedSrc, "(1, 2)", 0)
	one.Character++
	two := one
	two.Character += len("1, ")
	xArg := inlayPos(t, inlayNestedSrc, "'x'", 0)
	want := []InlayHint{
		inlayParamHint(inner, "OuterA:"),
		inlayParamHint(one, "InnerA:"),
		inlayParamHint(two, "InnerB:"),
		inlayParamHint(xArg, "OuterB:"),
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("nested inlay hints mismatch:\n got: %+v\nwant: %+v", got, want)
	}
}

func TestInlayHintsOptionValues(t *testing.T) {
	const uri = "file:///inlay-options.txt"
	s := inlayServer(t, uri, inlayOptionSrc, nil)
	got := inlayHints(t, s, uri, inlayFullRange(inlayOptionSrc))
	want := []InlayHint{
		inlayOptionHint(inlayPosAfter(t, inlayOptionSrc, "Status::Released", 0), 1),
		inlayOptionHint(inlayPosAfter(t, inlayOptionSrc, `Status::"Pending Approval"`, 0), 2),
		// Blank-leading OptionString=,Open,Released: Open is (1), Released is (2).
		inlayOptionHint(inlayPosAfter(t, inlayOptionSrc, "DocStatus::Open", 0), 1),
		inlayOptionHint(inlayPosAfter(t, inlayOptionSrc, "DocStatus::Released", 0), 2),
		inlayOptionHint(inlayPosAfter(t, inlayOptionSrc, "Rec.Status::Released", 0), 1),
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("option inlay hints mismatch:\n got: %+v\nwant: %+v", got, want)
	}
}

func TestInlayHintsRangeFiltering(t *testing.T) {
	const uri = "file:///inlay-own.txt"
	s := inlayServer(t, uri, inlayOwnSrc, nil)
	first := inlayPos(t, inlayOwnSrc, "DoWork('A-01'", 0)
	second := inlayPos(t, inlayOwnSrc, "DoWork(ItemNo", 0)
	if first.Line == second.Line {
		t.Fatalf("test setup: lines %d and %d collide", first.Line, second.Line)
	}
	rng := Range{
		Start: Position{Line: first.Line, Character: 0},
		End:   Position{Line: second.Line, Character: 0},
	}
	got := inlayHints(t, s, uri, rng)
	want := []InlayHint{
		inlayParamHint(inlayPos(t, inlayOwnSrc, "'A-01'", 0), "ItemNo:"),
		inlayParamHint(inlayPos(t, inlayOwnSrc, "CodeL, 42", 0), "VAR OutP:"),
		inlayParamHint(inlayPos(t, inlayOwnSrc, "42", 0), "ParamP:"),
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("range-filtered inlay hints mismatch:\n got: %+v\nwant: %+v", got, want)
	}
	for _, h := range got {
		if h.Position.Line != first.Line {
			t.Fatalf("hint %+v outside requested line %d", h, first.Line)
		}
	}
}

func TestInlayHintsNegativeCases(t *testing.T) {
	const uri = "file:///inlay-own.txt"
	s := inlayServer(t, uri, inlayOwnSrc, nil)
	// Unopened document.
	got := inlayHints(t, s, "file:///never-opened.txt", inlayFullRange(inlayOwnSrc))
	if len(got) != 0 {
		t.Fatalf("unopened document hints = %+v, want empty", got)
	}

	// Unparseable document still opened.
	const badURI = "file:///inlay-bad.txt"
	s.Documents().Open(badURI, "cal", 1, "this is not a cal object {{{")
	got = inlayHints(t, s, badURI, Range{Start: Position{0, 0}, End: Position{10, 0}})
	if len(got) != 0 {
		t.Fatalf("unparseable document hints = %+v, want empty", got)
	}

	// Only negative statements: builtin, unresolved and empty calls.
	src := "OBJECT Codeunit 50134 Inlay Negatives\n{\n  CODE\n  {\n    PROCEDURE Caller@1();\n    BEGIN\n      MESSAGE('hi');\n      UnknownProc(1);\n    END;\n\n    BEGIN\n    END.\n  }\n}\n"
	const negURI = "file:///inlay-neg.txt"
	s.Documents().Open(negURI, "cal", 1, src)
	got = inlayHints(t, s, negURI, inlayFullRange(src))
	if len(got) != 0 {
		t.Fatalf("negative-only hints = %+v, want empty (no bogus hints from MESSAGE/UnknownProc)", got)
	}
}
