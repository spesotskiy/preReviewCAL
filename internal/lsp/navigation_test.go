package lsp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"unicode/utf16"

	"prereviewcal/internal/config"
	"prereviewcal/internal/workspace"
)

const (
	navTableName     = "t18 - Customer.txt"
	navSalesPostName = "c80 - Sales-Post.txt"
	navPageName      = "p21 - Customer Card.txt"
	navCallerName    = "c50130 - Caller.txt"
	navLocalsName    = "c50120 - Locals.txt"
	navMemberName    = "c50140 - Member.txt"
	navNegativeName  = "c50160 - Negative.txt"
	navUnicodeName   = "c50150 - Unicode.txt"
	navBOM           = "\uFEFF"
)

const navTableSrc = `OBJECT Table 18 Customer
{
  PROPERTIES
  {
  }
  FIELDS
  {
    { 1   ;   ;No.               ;Code20         }
    { 2   ;   ;Address           ;Text50         }
  }
  KEYS
  {
    {    ;No.                              ;Clustered=Yes }
  }
  CODE
  {
    PROCEDURE GetAddr@1() : Text;
    BEGIN
      EXIT(Address);
    END;

    BEGIN
    END.
  }
}
`

const navSalesPostSrc = `OBJECT Codeunit 80 Sales-Post
{
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE RunWithCheck@1(VAR Cust@1000 : Record 18);
    BEGIN
      Cust.Address := Cust.GetAddr();
    END;

    PROCEDURE CalcAmount@2() Amount : Decimal;
    BEGIN
      Amount := 1;
    END;

    BEGIN
    END.
  }
}
`

const navPageSrc = `OBJECT Page 21 Customer Card
{
  PROPERTIES
  {
    SourceTable=Table18;
  }
  CODE
  {
    PROCEDURE ShowAddr@1();
    VAR
      OtherRec@1000 : Record 18;
    BEGIN
      OtherRec."No." := Rec.Address;
      Rec.GetAddr();
      WITH OtherRec DO
        Address := 'X';
    END;

    BEGIN
    END.
  }
}
`

const navCallerSrc = `OBJECT Codeunit 50130 Caller
{
  PROPERTIES
  {
    TableNo=Table18;
  }
  CODE
  {
    VAR
      SalesPost@1000 : Codeunit 80;
      CustG@1001 : Record 18;

    PROCEDURE Work@1(VAR Cust@1002 : Record 18) Total : Decimal;
    BEGIN
      // SalesPost.CalcAmount in comment
      Total := SalesPost.CalcAmount();
      SalesPost.RunWithCheck(Cust);
      CustG.Address := Cust.GetAddr();
      Total := DATABASE::Customer;
      CODEUNIT.RUN(CODEUNIT::"Sales-Post");
    END;

    BEGIN
    END.
  }
}
`

const navLocalsSrc = `OBJECT Codeunit 50120 Locals
{
  PROPERTIES
  {
  }
  CODE
  {
    VAR
      GlobalG@1000 : Integer;

    LOCAL PROCEDURE Helper@1() : Integer;
    BEGIN
      EXIT(1);
    END;

    PROCEDURE Run@2(ParamP@1001 : Integer) ReturnR : Integer;
    VAR
      LocalL@1002 : Integer;
    BEGIN
      LocalL := ParamP + GlobalG;
      ReturnR := LocalL + Helper();
      MESSAGE('ParamP');
    END;

    PROCEDURE Other@3();
    VAR
      LocalL@1005 : Integer;
    BEGIN
      LocalL := 5;
    END;

    PROCEDURE Shadow@4();
    VAR
      GlobalG@1006 : Integer;
    BEGIN
      GlobalG := 2;
    END;

    BEGIN
    END.
  }
}
`

const navMemberSrc = `OBJECT Codeunit 50140 Member
{
  PROPERTIES
  {
  }
  CODE
  {
    VAR
      OtherRec@1000 : Record 18;

    PROCEDURE Check@1();
    VAR
      Address@1001 : Integer;
    BEGIN
      OtherRec.Address := Address;
    END;

    BEGIN
    END.
  }
}
`

const navNegativeSrc = `OBJECT Codeunit 50160 Negative
{
  PROPERTIES
  {
  }
  CODE
  {
    VAR
      CustG@1000 : Record 18;

    PROCEDURE Check@1();
    BEGIN
      // Address comment CustG
      MESSAGE('Address');
      CustG.FINDFIRST;
      Missing := 1;
    END;

    BEGIN
    END.
  }
}
`

const navUnicodeSrc = `OBJECT Codeunit 50150 Unicode
{
  PROPERTIES
  {
  }
  CODE
  {
    VAR
      TotalG@1000 : Decimal;
      CustG@1001 : Record 18;

    PROCEDURE Calc@1();
    VAR
      LocalL@1002 : Integer;
    BEGIN
      MESSAGE('Итого по ведомости'); TotalG := TotalG + LocalL;
      CustG.Address := 'Москва';
    END;

    BEGIN
    END.
  }
}
`

func navBaseFiles() map[string]string {
	return map[string]string{
		navTableName:     navTableSrc,
		navSalesPostName: navSalesPostSrc,
		navPageName:      navPageSrc,
		navCallerName:    navCallerSrc,
		navLocalsName:    navLocalsSrc,
		navMemberName:    navMemberSrc,
		navNegativeName:  navNegativeSrc,
	}
}

// navStore writes files into a fresh directory and loads them as workspace objects.
func navStore(t *testing.T, files map[string]string) (string, *workspace.Store) {
	t.Helper()
	dir := t.TempDir()
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	st := workspace.NewStore(config.Default().FileNaming)
	if _, err := st.LoadDirs(dir); err != nil {
		t.Fatal(err)
	}
	return dir, st
}

type navFixture struct {
	dir string
	st  *workspace.Store
	srv *Server
}

func newNavFixture(t *testing.T, files map[string]string) *navFixture {
	t.Helper()
	dir, st := navStore(t, files)
	srv := NewServer(io.Discard, nil)
	srv.registerNavigation()
	srv.SetWorkspaceStore(st)
	return &navFixture{dir: dir, st: st, srv: srv}
}

func (f *navFixture) uri(name string) string {
	return PathToFileURI(filepath.Join(f.dir, name))
}

// open registers a buffer the way didOpen does: document store plus overlay.
func (f *navFixture) open(t *testing.T, name, text string) string {
	t.Helper()
	uri := f.uri(name)
	path, ok := FileURIToPath(uri)
	if !ok {
		t.Fatalf("cannot map %s to a path", uri)
	}
	f.srv.documents.Open(uri, "cal", 1, text)
	f.st.SetOverlay(uri, path, text)
	return uri
}

func navPosParams(uri string, pos Position) TextDocumentPositionParams {
	return TextDocumentPositionParams{TextDocument: TextDocumentIdentifier{URI: uri}, Position: pos}
}

func (f *navFixture) definition(t *testing.T, uri string, pos Position) (Location, bool) {
	t.Helper()
	params, err := json.Marshal(DefinitionParams{TextDocumentPositionParams: navPosParams(uri, pos)})
	if err != nil {
		t.Fatal(err)
	}
	res, err := f.srv.handleDefinition(context.Background(), params)
	if err != nil {
		t.Fatalf("definition error: %v", err)
	}
	if res == nil {
		return Location{}, false
	}
	loc, ok := res.(Location)
	if !ok {
		t.Fatalf("definition result type %T, want Location", res)
	}
	return loc, true
}

func (f *navFixture) references(t *testing.T, uri string, pos Position, includeDecl bool) []Location {
	t.Helper()
	params, err := json.Marshal(ReferenceParams{
		TextDocumentPositionParams: navPosParams(uri, pos),
		Context:                    ReferenceContext{IncludeDeclaration: includeDecl},
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err := f.srv.handleReferences(context.Background(), params)
	if err != nil {
		t.Fatalf("references error: %v", err)
	}
	locs, ok := res.([]Location)
	if !ok || locs == nil {
		t.Fatalf("references result = %#v, want non-nil []Location", res)
	}
	return locs
}

// navPosAt converts a byte offset in text to an LSP position in enc units.
func navPosAt(text string, off int, enc PositionEncoding) Position {
	lineStart := strings.LastIndexByte(text[:off], '\n') + 1
	seg := text[lineStart:off]
	char := len(seg)
	if enc != PositionEncodingUTF8 {
		char = len(utf16.Encode([]rune(seg)))
	}
	return Position{Line: strings.Count(text[:off], "\n"), Character: char}
}

// navRange returns the span of sub inside the single occurrence of marker.
func navRange(t *testing.T, text, marker, sub string, enc PositionEncoding) Range {
	t.Helper()
	if n := strings.Count(text, marker); n != 1 {
		t.Fatalf("marker %q occurs %d times, want 1", marker, n)
	}
	rel := strings.Index(marker, sub)
	if rel < 0 {
		t.Fatalf("sub %q not in marker %q", sub, marker)
	}
	start := strings.Index(text, marker) + rel
	return Range{Start: navPosAt(text, start, enc), End: navPosAt(text, start+len(sub), enc)}
}

func navTestLess(a, b Location) bool {
	if a.URI != b.URI {
		return a.URI < b.URI
	}
	if a.Range.Start.Line != b.Range.Start.Line {
		return a.Range.Start.Line < b.Range.Start.Line
	}
	if a.Range.Start.Character != b.Range.Start.Character {
		return a.Range.Start.Character < b.Range.Start.Character
	}
	if a.Range.End.Line != b.Range.End.Line {
		return a.Range.End.Line < b.Range.End.Line
	}
	return a.Range.End.Character < b.Range.End.Character
}

// navAssertLocations checks exact locations in the deterministic output order.
func navAssertLocations(t *testing.T, got, want []Location) {
	t.Helper()
	wantSorted := append([]Location(nil), want...)
	for i := 1; i < len(wantSorted); i++ {
		for j := i; j > 0 && navTestLess(wantSorted[j], wantSorted[j-1]); j-- {
			wantSorted[j], wantSorted[j-1] = wantSorted[j-1], wantSorted[j]
		}
	}
	if len(got) != len(wantSorted) {
		t.Fatalf("got %d locations %+v, want %d %+v", len(got), got, len(wantSorted), wantSorted)
	}
	for i := range got {
		if got[i] != wantSorted[i] {
			t.Fatalf("location[%d] = %+v, want %+v (all: %+v)", i, got[i], wantSorted[i], got)
		}
	}
}

// navSite names one expected location by file, marker and identifier span.
type navSite struct {
	file, marker, sub string
}

func (f *navFixture) sites(t *testing.T, files map[string]string, enc PositionEncoding, sites ...navSite) []Location {
	t.Helper()
	out := make([]Location, 0, len(sites))
	for _, s := range sites {
		out = append(out, Location{URI: f.uri(s.file), Range: navRange(t, files[s.file], s.marker, s.sub, enc)})
	}
	return out
}

type navDefCase struct {
	name  string
	use   navSite
	atEnd bool
	decl  navSite
}

func TestNavigationDefinitionLocalVarParamReturnGlobalAndLocalProcedure(t *testing.T) {
	files := navBaseFiles()
	f := newNavFixture(t, files)
	uri := f.open(t, navLocalsName, files[navLocalsName])
	enc := PositionEncodingUTF16
	cases := []navDefCase{
		{"local var", navSite{navLocalsName, "ReturnR := LocalL + Helper();", "LocalL"}, false,
			navSite{navLocalsName, "LocalL@1002", "LocalL"}},
		{"parameter", navSite{navLocalsName, "LocalL := ParamP + GlobalG;", "ParamP"}, false,
			navSite{navLocalsName, "ParamP@1001", "ParamP"}},
		{"return var", navSite{navLocalsName, "ReturnR := LocalL + Helper();", "ReturnR"}, false,
			navSite{navLocalsName, "ReturnR : Integer;", "ReturnR"}},
		{"global var", navSite{navLocalsName, "LocalL := ParamP + GlobalG;", "GlobalG"}, false,
			navSite{navLocalsName, "GlobalG@1000", "GlobalG"}},
		{"local procedure", navSite{navLocalsName, "+ Helper();", "Helper"}, false,
			navSite{navLocalsName, "LOCAL PROCEDURE Helper@1", "Helper"}},
		{"shadowing local wins over global", navSite{navLocalsName, "GlobalG := 2;", "GlobalG"}, false,
			navSite{navLocalsName, "GlobalG@1006", "GlobalG"}},
		{"cursor at identifier end", navSite{navLocalsName, "LocalL := ParamP + GlobalG;", "ParamP"}, true,
			navSite{navLocalsName, "ParamP@1001", "ParamP"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := navRange(t, files[tc.use.file], tc.use.marker, tc.use.sub, enc)
			pos := r.Start
			if tc.atEnd {
				pos = r.End
			}
			loc, ok := f.definition(t, uri, pos)
			if !ok {
				t.Fatalf("no definition for %q", tc.use.sub)
			}
			want := f.sites(t, files, enc, tc.decl)[0]
			if loc != want {
				t.Fatalf("definition = %+v, want %+v", loc, want)
			}
		})
	}
}

func TestNavigationDefinitionCrossFileProceduresAndRecProc(t *testing.T) {
	files := navBaseFiles()
	f := newNavFixture(t, files)
	f.open(t, navCallerName, files[navCallerName])
	f.open(t, navPageName, files[navPageName])
	enc := PositionEncodingUTF16
	cases := []navDefCase{
		{"Codeunit.Proc", navSite{navCallerName, "Total := SalesPost.CalcAmount();", "CalcAmount"}, false,
			navSite{navSalesPostName, "PROCEDURE CalcAmount@2()", "CalcAmount"}},
		{"Rec.Proc on page", navSite{navPageName, "Rec.GetAddr();", "GetAddr"}, false,
			navSite{navTableName, "PROCEDURE GetAddr@1()", "GetAddr"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			uri := f.uri(tc.use.file)
			loc, ok := f.definition(t, uri, navRange(t, files[tc.use.file], tc.use.marker, tc.use.sub, enc).Start)
			if !ok {
				t.Fatalf("no definition for %q", tc.use.sub)
			}
			if want := f.sites(t, files, enc, tc.decl)[0]; loc != want {
				t.Fatalf("definition = %+v, want %+v", loc, want)
			}
		})
	}
}

func TestNavigationDefinitionTableFields(t *testing.T) {
	files := navBaseFiles()
	f := newNavFixture(t, files)
	f.open(t, navTableName, files[navTableName])
	f.open(t, navPageName, files[navPageName])
	enc := PositionEncodingUTF16
	cases := []navDefCase{
		{"own table field", navSite{navTableName, "EXIT(Address);", "Address"}, false,
			navSite{navTableName, "{ 2   ;   ;Address", "Address"}},
		{"own table field at identifier end", navSite{navTableName, "EXIT(Address);", "Address"}, true,
			navSite{navTableName, "{ 2   ;   ;Address", "Address"}},
		{"Rec.Field on page with SourceTable", navSite{navPageName, "OtherRec.\"No.\" := Rec.Address;", "Address"}, false,
			navSite{navTableName, "{ 2   ;   ;Address", "Address"}},
		{"quoted field name on Record var", navSite{navPageName, "OtherRec.\"No.\" := Rec.Address;", "\"No.\""}, false,
			navSite{navTableName, "{ 1   ;   ;No.", "No."}},
		{"field inside WITH DO", navSite{navPageName, "Address := 'X';", "Address"}, false,
			navSite{navTableName, "{ 2   ;   ;Address", "Address"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			uri := f.uri(tc.use.file)
			r := navRange(t, files[tc.use.file], tc.use.marker, tc.use.sub, enc)
			pos := r.Start
			if tc.atEnd {
				pos = r.End
			}
			loc, ok := f.definition(t, uri, pos)
			if !ok {
				t.Fatalf("no definition for %q", tc.use.sub)
			}
			if want := f.sites(t, files, enc, tc.decl)[0]; loc != want {
				t.Fatalf("definition = %+v, want %+v", loc, want)
			}
		})
	}
}

func TestNavigationDefinitionObjectReferences(t *testing.T) {
	files := navBaseFiles()
	f := newNavFixture(t, files)
	f.open(t, navSalesPostName, files[navSalesPostName])
	f.open(t, navPageName, files[navPageName])
	f.open(t, navCallerName, files[navCallerName])
	enc := PositionEncodingUTF16
	header := "OBJECT Table 18 Customer"
	cases := []struct {
		name string
		use  navSite
		want navSite
	}{
		{"Record 18 number in VAR", navSite{navSalesPostName, "VAR Cust@1000 : Record 18);", "18"}, navSite{navTableName, header, header}},
		{"Record keyword in VAR", navSite{navSalesPostName, "VAR Cust@1000 : Record 18);", "Record"}, navSite{navTableName, header, header}},
		{"Codeunit 80 in VAR", navSite{navCallerName, "SalesPost@1000 : Codeunit 80;", "Codeunit"},
			navSite{navSalesPostName, "OBJECT Codeunit 80 Sales-Post", "OBJECT Codeunit 80 Sales-Post"}},
		{"SourceTable=Table18", navSite{navPageName, "SourceTable=Table18;", "Table18"}, navSite{navTableName, header, header}},
		{"TableNo=Table18", navSite{navCallerName, "TableNo=Table18;", "Table18"}, navSite{navTableName, header, header}},
		{"CODEUNIT::quoted name", navSite{navCallerName, `CODEUNIT.RUN(CODEUNIT::"Sales-Post");`, `"Sales-Post"`},
			navSite{navSalesPostName, "OBJECT Codeunit 80 Sales-Post", "OBJECT Codeunit 80 Sales-Post"}},
		{"DATABASE::Customer", navSite{navCallerName, "Total := DATABASE::Customer;", "Customer"}, navSite{navTableName, header, header}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := navRange(t, files[tc.use.file], tc.use.marker, tc.use.sub, enc)
			loc, ok := f.definition(t, f.uri(tc.use.file), r.Start)
			if !ok {
				t.Fatalf("no definition for %q", tc.use.sub)
			}
			if want := f.sites(t, files, enc, tc.want)[0]; loc != want {
				t.Fatalf("definition = %+v, want %+v", loc, want)
			}
		})
	}
}

const (
	navPropsName    = "c50170 - Props.txt"
	navPropsNegName = "c50171 - Props Negative.txt"
	navGenJnlName   = "t81 - Gen. Journal Line.txt"
	navGLAccName    = "t15 - G-L Account.txt"
	navGLEntryName  = "t17 - G-L Entry.txt"
)

const navPropsSrc = `OBJECT Codeunit 50170 Props
{
  PROPERTIES
  {
    TableNo=81;
    Permissions=TableData 15=r,
                TableData 17=rimd,
                TableData "Customer"=rm;
    RunObject=Codeunit 80;
    CardPageID="Customer Card";
  }
  CODE
  {
    BEGIN
    END.
  }
}
`

const navPropsNegSrc = `OBJECT Codeunit 50171 Props Negative
{
  PROPERTIES
  {
    CaptionML=ENU=TableData 15=r;
    // TableData 15=r
  }
  CODE
  {
    BEGIN
    END.
  }
}
`

// navTableStub returns a minimal Table object with the given ID and name.
func navTableStub(id int, name string) string {
	return fmt.Sprintf("OBJECT Table %d %s\n{\n  PROPERTIES\n  {\n  }\n  CODE\n  {\n    BEGIN\n    END.\n  }\n}\n", id, name)
}

func TestNavigationDefinitionPropertyObjectReferences(t *testing.T) {
	files := navBaseFiles()
	files[navPropsName] = navPropsSrc
	files[navGenJnlName] = navTableStub(81, "Gen. Journal Line")
	files[navGLAccName] = navTableStub(15, "G-L Account")
	files[navGLEntryName] = navTableStub(17, "G-L Entry")
	f := newNavFixture(t, files)
	f.open(t, navPropsName, files[navPropsName])
	enc := PositionEncodingUTF16

	genJnl := navSite{navGenJnlName, "OBJECT Table 81 Gen. Journal Line", "OBJECT Table 81 Gen. Journal Line"}
	glAcc := navSite{navGLAccName, "OBJECT Table 15 G-L Account", "OBJECT Table 15 G-L Account"}
	glEntry := navSite{navGLEntryName, "OBJECT Table 17 G-L Entry", "OBJECT Table 17 G-L Entry"}
	customer := navSite{navTableName, "OBJECT Table 18 Customer", "OBJECT Table 18 Customer"}
	salesPost := navSite{navSalesPostName, "OBJECT Codeunit 80 Sales-Post", "OBJECT Codeunit 80 Sales-Post"}
	cardPage := navSite{navPageName, "OBJECT Page 21 Customer Card", "OBJECT Page 21 Customer Card"}
	cases := []struct {
		name string
		use  navSite
		want navSite
	}{
		{"TableNo name", navSite{navPropsName, "TableNo=81;", "TableNo"}, genJnl},
		{"TableNo number", navSite{navPropsName, "TableNo=81;", "81"}, genJnl},
		{"Permissions TableData line 1", navSite{navPropsName, "TableData 15=r,", "TableData"}, glAcc},
		{"Permissions ID line 1", navSite{navPropsName, "TableData 15=r,", "15"}, glAcc},
		{"Permissions TableData continuation", navSite{navPropsName, "TableData 17=rimd,", "TableData"}, glEntry},
		{"Permissions ID continuation", navSite{navPropsName, "TableData 17=rimd,", "17"}, glEntry},
		{"Permissions quoted name", navSite{navPropsName, `TableData "Customer"=rm;`, `"Customer"`}, customer},
		{"RunObject type", navSite{navPropsName, "RunObject=Codeunit 80;", "Codeunit"}, salesPost},
		{"RunObject ID", navSite{navPropsName, "RunObject=Codeunit 80;", "80"}, salesPost},
		{"CardPageID quoted name", navSite{navPropsName, `CardPageID="Customer Card";`, `"Customer Card"`}, cardPage},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := navRange(t, files[tc.use.file], tc.use.marker, tc.use.sub, enc)
			loc, ok := f.definition(t, f.uri(tc.use.file), r.Start)
			if !ok {
				t.Fatalf("no definition for %q", tc.use.sub)
			}
			if want := f.sites(t, files, enc, tc.want)[0]; loc != want {
				t.Fatalf("definition = %+v, want %+v", loc, want)
			}
		})
	}
}

func TestNavigationDefinitionPropertyNegativeCases(t *testing.T) {
	files := navBaseFiles()
	files[navPropsNegName] = navPropsNegSrc
	f := newNavFixture(t, files)
	uri := f.open(t, navPropsNegName, files[navPropsNegName])
	enc := PositionEncodingUTF16
	text := files[navPropsNegName]
	cases := []struct {
		name, marker, sub string
	}{
		{"CaptionML entry", "CaptionML=ENU=TableData 15=r;", "15"},
		{"line comment", "// TableData 15=r", "15"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pos := navRange(t, text, tc.marker, tc.sub, enc).Start
			if loc, ok := f.definition(t, uri, pos); ok {
				t.Fatalf("definition = %+v, want null", loc)
			}
		})
	}
}

func TestNavigationDefinitionNegativeCases(t *testing.T) {
	files := navBaseFiles()
	f := newNavFixture(t, files)
	uri := f.open(t, navNegativeName, files[navNegativeName])
	enc := PositionEncodingUTF16
	text := files[navNegativeName]
	whitespace := navPosAt(text, strings.Index(text, "      MESSAGE('Address');"), enc)
	cases := []struct {
		name string
		pos  Position
	}{
		{"whitespace", whitespace},
		{"comment word", navRange(t, text, "// Address comment CustG", "Address", enc).Start},
		{"comment identifier", navRange(t, text, "// Address comment CustG", "CustG", enc).Start},
		{"string literal", navRange(t, text, "MESSAGE('Address');", "Address", enc).Start},
		{"builtin MESSAGE", navRange(t, text, "MESSAGE('Address');", "MESSAGE", enc).Start},
		{"builtin record method", navRange(t, text, "CustG.FINDFIRST;", "FINDFIRST", enc).Start},
		{"unresolved identifier", navRange(t, text, "Missing := 1;", "Missing", enc).Start},
		{"keyword", navRange(t, text, "PROCEDURE Check@1();", "PROCEDURE", enc).Start},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if loc, ok := f.definition(t, uri, tc.pos); ok {
				t.Fatalf("definition = %+v, want null", loc)
			}
			if locs := f.references(t, uri, tc.pos, true); len(locs) != 0 {
				t.Fatalf("references = %+v, want empty", locs)
			}
		})
	}
}

func TestNavigationReferencesLocalVarIsScopedToItsProcedure(t *testing.T) {
	files := navBaseFiles()
	f := newNavFixture(t, files)
	uri := f.open(t, navLocalsName, files[navLocalsName])
	enc := PositionEncodingUTF16
	decl := navSite{navLocalsName, "LocalL@1002", "LocalL"}
	use1 := navSite{navLocalsName, "LocalL := ParamP + GlobalG;", "LocalL"}
	use2 := navSite{navLocalsName, "ReturnR := LocalL + Helper();", "LocalL"}
	cursor := navRange(t, files[navLocalsName], use2.marker, use2.sub, enc).Start
	declCursor := navRange(t, files[navLocalsName], decl.marker, decl.sub, enc).Start

	navAssertLocations(t, f.references(t, uri, cursor, true), f.sites(t, files, enc, decl, use1, use2))
	navAssertLocations(t, f.references(t, uri, cursor, false), f.sites(t, files, enc, use1, use2))
	navAssertLocations(t, f.references(t, uri, declCursor, true), f.sites(t, files, enc, decl, use1, use2))
}

func TestNavigationReferencesGlobalVarSkipsShadowingLocal(t *testing.T) {
	files := navBaseFiles()
	f := newNavFixture(t, files)
	uri := f.open(t, navLocalsName, files[navLocalsName])
	enc := PositionEncodingUTF16
	decl := navSite{navLocalsName, "GlobalG@1000", "GlobalG"}
	use := navSite{navLocalsName, "LocalL := ParamP + GlobalG;", "GlobalG"}
	cursor := navRange(t, files[navLocalsName], use.marker, use.sub, enc).Start

	navAssertLocations(t, f.references(t, uri, cursor, true), f.sites(t, files, enc, decl, use))
	navAssertLocations(t, f.references(t, uri, cursor, false), f.sites(t, files, enc, use))
}

func TestNavigationReferencesLocalProcedureStaysInDocument(t *testing.T) {
	files := navBaseFiles()
	f := newNavFixture(t, files)
	uri := f.open(t, navLocalsName, files[navLocalsName])
	enc := PositionEncodingUTF16
	decl := navSite{navLocalsName, "LOCAL PROCEDURE Helper@1", "Helper"}
	use := navSite{navLocalsName, "+ Helper();", "Helper"}
	cursor := navRange(t, files[navLocalsName], use.marker, use.sub, enc).Start

	navAssertLocations(t, f.references(t, uri, cursor, true), f.sites(t, files, enc, decl, use))
	navAssertLocations(t, f.references(t, uri, cursor, false), f.sites(t, files, enc, use))
}

func TestNavigationReferencesPublicProcedureAcrossFiles(t *testing.T) {
	files := navBaseFiles()
	f := newNavFixture(t, files)
	uri := f.open(t, navSalesPostName, files[navSalesPostName])
	enc := PositionEncodingUTF16
	decl := navSite{navSalesPostName, "PROCEDURE CalcAmount@2()", "CalcAmount"}
	caller := navSite{navCallerName, "Total := SalesPost.CalcAmount();", "CalcAmount"}
	cursor := navRange(t, files[navSalesPostName], decl.marker, decl.sub, enc).Start

	navAssertLocations(t, f.references(t, uri, cursor, true), f.sites(t, files, enc, decl, caller))
	navAssertLocations(t, f.references(t, uri, cursor, false), f.sites(t, files, enc, caller))
}

func TestNavigationReferencesProcedureAcrossFilesFromTable(t *testing.T) {
	files := navBaseFiles()
	f := newNavFixture(t, files)
	uri := f.open(t, navTableName, files[navTableName])
	enc := PositionEncodingUTF16
	decl := navSite{navTableName, "PROCEDURE GetAddr@1()", "GetAddr"}
	cursor := navRange(t, files[navTableName], decl.marker, decl.sub, enc).Start
	sites := []navSite{
		decl,
		{navSalesPostName, "Cust.Address := Cust.GetAddr();", "GetAddr"},
		{navCallerName, "CustG.Address := Cust.GetAddr();", "GetAddr"},
		{navPageName, "Rec.GetAddr();", "GetAddr"},
	}
	navAssertLocations(t, f.references(t, uri, cursor, true), f.sites(t, files, enc, sites...))
	navAssertLocations(t, f.references(t, uri, cursor, false), f.sites(t, files, enc, sites[1:]...))
}

func TestNavigationReferencesTableFieldAcrossFiles(t *testing.T) {
	files := navBaseFiles()
	f := newNavFixture(t, files)
	uri := f.open(t, navTableName, files[navTableName])
	f.open(t, navPageName, files[navPageName])
	enc := PositionEncodingUTF16
	decl := navSite{navTableName, "{ 2   ;   ;Address", "Address"}
	cursor := navRange(t, files[navTableName], decl.marker, decl.sub, enc).Start
	usages := []navSite{
		{navTableName, "EXIT(Address);", "Address"},
		{navSalesPostName, "Cust.Address := Cust.GetAddr();", "Address"},
		{navCallerName, "CustG.Address := Cust.GetAddr();", "Address"},
		{navMemberName, "OtherRec.Address := Address;", "Address"},
		{navPageName, "Rec.Address;", "Address"},
		{navPageName, "Address := 'X';", "Address"},
	}
	navAssertLocations(t, f.references(t, uri, cursor, true), f.sites(t, files, enc, append([]navSite{decl}, usages...)...))
	navAssertLocations(t, f.references(t, uri, cursor, false), f.sites(t, files, enc, usages...))
}

func TestNavigationMemberFieldIsNotLocalVar(t *testing.T) {
	files := navBaseFiles()
	f := newNavFixture(t, files)
	uri := f.open(t, navMemberName, files[navMemberName])
	f.open(t, navTableName, files[navTableName])
	enc := PositionEncodingUTF16
	member := navRange(t, files[navMemberName], "OtherRec.Address := Address;", "Address", enc).Start
	local := navRange(t, files[navMemberName], ":= Address;", "Address", enc).Start
	localDecl := navSite{navMemberName, "Address@1001", "Address"}
	localUse := navSite{navMemberName, ":= Address;", "Address"}

	if loc, ok := f.definition(t, uri, member); !ok || loc != f.sites(t, files, enc, navSite{navTableName, "{ 2   ;   ;Address", "Address"})[0] {
		t.Fatalf("member definition = %+v ok=%v, want table field", loc, ok)
	}
	if loc, ok := f.definition(t, uri, local); !ok || loc != f.sites(t, files, enc, localDecl)[0] {
		t.Fatalf("local definition = %+v ok=%v, want local declaration", loc, ok)
	}
	navAssertLocations(t, f.references(t, uri, local, false), f.sites(t, files, enc, localUse))
	navAssertLocations(t, f.references(t, uri, local, true), f.sites(t, files, enc, localDecl, localUse))
}

func TestNavigationReferencesNegativeCases(t *testing.T) {
	files := navBaseFiles()
	f := newNavFixture(t, files)
	uri := f.open(t, navNegativeName, files[navNegativeName])
	enc := PositionEncodingUTF16
	text := files[navNegativeName]
	for _, tc := range []struct {
		name   string
		marker string
		sub    string
	}{
		{"comment", "// Address comment CustG", "Address"},
		{"builtin", "MESSAGE('Address');", "MESSAGE"},
		{"keyword", "PROCEDURE Check@1();", "PROCEDURE"},
		{"literal", "MESSAGE('Address');", "Address"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pos := navRange(t, text, tc.marker, tc.sub, enc).Start
			for _, includeDecl := range []bool{true, false} {
				if locs := f.references(t, uri, pos, includeDecl); len(locs) != 0 {
					t.Fatalf("references(includeDecl=%v) = %+v, want []", includeDecl, locs)
				}
			}
		})
	}
}

func TestNavigationRejectsInvalidParamsAndUnknownDocuments(t *testing.T) {
	f := newNavFixture(t, navBaseFiles())
	if _, err := f.srv.handleDefinition(context.Background(), json.RawMessage(`{"textDocument":`)); err == nil {
		t.Fatal("definition accepted invalid JSON")
	} else if re, ok := err.(*ResponseError); !ok || re.Code != CodeInvalidParams {
		t.Fatalf("definition error = %#v, want CodeInvalidParams", err)
	}
	if _, err := f.srv.handleReferences(context.Background(), json.RawMessage(`{"textDocument":`)); err == nil {
		t.Fatal("references accepted invalid JSON")
	} else if re, ok := err.(*ResponseError); !ok || re.Code != CodeInvalidParams {
		t.Fatalf("references error = %#v, want CodeInvalidParams", err)
	}
	closed := f.uri(navLocalsName)
	if _, ok := f.definition(t, closed, Position{}); ok {
		t.Fatal("definition on a closed document must be null")
	}
	if locs := f.references(t, closed, Position{}, true); len(locs) != 0 {
		t.Fatalf("references on a closed document = %+v, want []", locs)
	}
}

func TestNavigationUnicodeBOMDefinitionAndReferences(t *testing.T) {
	for _, tt := range []struct {
		name      string
		encodings []string
		enc       PositionEncoding
	}{
		{"utf-16", []string{"utf-16"}, PositionEncodingUTF16},
		{"utf-8", []string{"utf-8", "utf-16"}, PositionEncodingUTF8},
	} {
		t.Run(tt.name, func(t *testing.T) {
			files := map[string]string{navTableName: navBOM + navTableSrc}
			dir, st := navStore(t, files)
			uri := PathToFileURI(filepath.Join(dir, navUnicodeName))
			text := navBOM + navUnicodeSrc
			c := startServer(t, func(s *Server) {
				s.registerNavigation()
				s.SetWorkspaceStore(st)
			})
			initializeServer(t, c, tt.encodings, "", nil)
			c.notify("textDocument/didOpen", map[string]any{
				"textDocument": map[string]any{"uri": uri, "languageId": "cal", "version": 1, "text": text},
			})

			// Record 18 in VAR: header of a BOM-prefixed table file.
			header := "OBJECT Table 18 Customer"
			wantHeader := Location{URI: PathToFileURI(filepath.Join(dir, navTableName)), Range: navRange(t, navBOM+navTableSrc, header, header, tt.enc)}
			loc := navRPCLocation(t, c, 2, "textDocument/definition", uri, navRange(t, text, "CustG@1001 : Record 18;", "18", tt.enc).Start)
			if loc != wantHeader {
				t.Fatalf("Record 18 definition = %+v, want %+v", loc, wantHeader)
			}

			// Cyrillic text before the identifier on the same line.
			usage := navRange(t, text, "MESSAGE('Итого по ведомости'); TotalG := TotalG + LocalL;", "TotalG", tt.enc)
			wantTotal := Location{URI: uri, Range: navRange(t, text, "TotalG@1000", "TotalG", tt.enc)}
			if loc := navRPCLocation(t, c, 3, "textDocument/definition", uri, usage.Start); loc != wantTotal {
				t.Fatalf("TotalG definition = %+v, want %+v", loc, wantTotal)
			}

			// Field of a BOM-prefixed table file, reached after Cyrillic text.
			wantField := Location{URI: PathToFileURI(filepath.Join(dir, navTableName)), Range: navRange(t, navBOM+navTableSrc, "{ 2   ;   ;Address", "Address", tt.enc)}
			fieldPos := navRange(t, text, "CustG.Address := 'Москва';", "Address", tt.enc).Start
			if loc := navRPCLocation(t, c, 4, "textDocument/definition", uri, fieldPos); loc != wantField {
				t.Fatalf("Address definition = %+v, want %+v", loc, wantField)
			}

			// Local variable references after the Cyrillic string, both encodings.
			localUse := navRange(t, text, "MESSAGE('Итого по ведомости'); TotalG := TotalG + LocalL;", "LocalL", tt.enc)
			refs := navRPCLocations(t, c, 5, "textDocument/references", uri, localUse.Start, true)
			navAssertLocations(t, refs, []Location{
				{URI: uri, Range: navRange(t, text, "LocalL@1002", "LocalL", tt.enc)},
				{URI: uri, Range: localUse},
			})

			if m := navRPC(t, c, 6, "shutdown", nil); m.Error != nil || string(m.Result) != "null" {
				t.Fatalf("shutdown = %s, %+v", m.Result, m.Error)
			}
			c.notify("exit", nil)
			if code := c.waitExit(); code != 0 {
				t.Fatalf("exit code = %d, want 0", code)
			}
		})
	}
}

// navRPC sends one request and returns its response, skipping notifications.
func navRPC(t *testing.T, c *testClient, id int, method string, params any) clientMessage {
	t.Helper()
	c.request(id, method, params)
	want := strconv.Itoa(id)
	for {
		m := c.recv()
		if m.Method == "" && string(m.ID) == want {
			return m
		}
	}
}

func navRPCLocation(t *testing.T, c *testClient, id int, method, uri string, pos Position) Location {
	t.Helper()
	m := navRPC(t, c, id, method, map[string]any{
		"textDocument": map[string]any{"uri": uri},
		"position":     map[string]any{"line": pos.Line, "character": pos.Character},
	})
	if m.Error != nil {
		t.Fatalf("%s error: %+v", method, m.Error)
	}
	var loc Location
	if err := json.Unmarshal(m.Result, &loc); err != nil {
		t.Fatalf("%s result %s: %v", method, m.Result, err)
	}
	return loc
}

func navRPCLocations(t *testing.T, c *testClient, id int, method, uri string, pos Position, includeDecl bool) []Location {
	t.Helper()
	m := navRPC(t, c, id, method, map[string]any{
		"textDocument": map[string]any{"uri": uri},
		"position":     map[string]any{"line": pos.Line, "character": pos.Character},
		"context":      map[string]any{"includeDeclaration": includeDecl},
	})
	if m.Error != nil {
		t.Fatalf("%s error: %+v", method, m.Error)
	}
	var locs []Location
	if err := json.Unmarshal(m.Result, &locs); err != nil {
		t.Fatalf("%s result %s: %v", method, m.Result, err)
	}
	return locs
}

func TestNavigationJSONRPCServe(t *testing.T) {
	files := navBaseFiles()
	dir, st := navStore(t, files)
	uri := PathToFileURI(filepath.Join(dir, navLocalsName))
	enc := PositionEncodingUTF16
	c := startServer(t, func(s *Server) {
		s.registerNavigation()
		s.SetWorkspaceStore(st)
	})
	initializeServer(t, c, []string{"utf-16"}, "", nil)
	c.notify("textDocument/didOpen", map[string]any{
		"textDocument": map[string]any{"uri": uri, "languageId": "cal", "version": 1, "text": files[navLocalsName]},
	})

	use := navRange(t, files[navLocalsName], "ReturnR := LocalL + Helper();", "LocalL", enc).Start
	loc := navRPCLocation(t, c, 2, "textDocument/definition", uri, use)
	if want := (Location{URI: uri, Range: navRange(t, files[navLocalsName], "LocalL@1002", "LocalL", enc)}); loc != want {
		t.Fatalf("definition = %+v, want %+v", loc, want)
	}

	refs := navRPCLocations(t, c, 3, "textDocument/references", uri, use, true)
	navAssertLocations(t, refs, []Location{
		{URI: uri, Range: navRange(t, files[navLocalsName], "LocalL@1002", "LocalL", enc)},
		{URI: uri, Range: navRange(t, files[navLocalsName], "LocalL := ParamP + GlobalG;", "LocalL", enc)},
		{URI: uri, Range: navRange(t, files[navLocalsName], "ReturnR := LocalL + Helper();", "LocalL", enc)},
	})

	if m := navRPC(t, c, 4, "shutdown", nil); m.Error != nil || string(m.Result) != "null" {
		t.Fatalf("shutdown = %s, %+v", m.Result, m.Error)
	}
	c.notify("exit", nil)
	if code := c.waitExit(); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
}
