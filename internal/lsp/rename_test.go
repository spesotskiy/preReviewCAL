package lsp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/workspace"
)

const renameLocalDoc = `OBJECT Codeunit 50100 Rename Local
{
  CODE
  {
    PROCEDURE ProcA@1();
    VAR
      ItemL@1000 : Integer;
      Cust@1001 : Record 18;
    BEGIN
      // ItemL is only a comment here
      ItemL := 1;
      Cust.ItemL := ItemL + 1;
      MESSAGE('ItemL');
    END;

    PROCEDURE ProcB@2();
    VAR
      ItemL@1000 : Integer;
    BEGIN
      ItemL := 2;
    END;

    BEGIN
    END.
  }
}
`

const renameLocalWant = `OBJECT Codeunit 50100 Rename Local
{
  CODE
  {
    PROCEDURE ProcA@1();
    VAR
      StockL@1000 : Integer;
      Cust@1001 : Record 18;
    BEGIN
      // ItemL is only a comment here
      StockL := 1;
      Cust.ItemL := StockL + 1;
      MESSAGE('ItemL');
    END;

    PROCEDURE ProcB@2();
    VAR
      ItemL@1000 : Integer;
    BEGIN
      ItemL := 2;
    END;

    BEGIN
    END.
  }
}
`

const renameParamsDoc = `OBJECT Codeunit 50101 Rename Params
{
  CODE
  {
    PROCEDURE Calc@1(QtyP@1000 : Integer) Result@1001 : Integer;
    VAR
      TmpL@1002 : Integer;
    BEGIN
      TmpL := QtyP * 2;
      Result := TmpL;
    END;

    BEGIN
    END.
  }
}
`

const renameGlobalDoc = `OBJECT Codeunit 50102 Rename Global
{
  CODE
  {
    VAR
      GTotal@1000 : Integer;

    PROCEDURE Add@1(Amount@1000 : Integer);
    BEGIN
      GTotal := GTotal + Amount;
    END;

    PROCEDURE Shadow@2();
    VAR
      GTotal@1000 : Integer;
    BEGIN
      GTotal := 5;
    END;

    BEGIN
    END.
  }
}
`

const renameGlobalWant = `OBJECT Codeunit 50102 Rename Global
{
  CODE
  {
    VAR
      GSum@1000 : Integer;

    PROCEDURE Add@1(Amount@1000 : Integer);
    BEGIN
      GSum := GSum + Amount;
    END;

    PROCEDURE Shadow@2();
    VAR
      GTotal@1000 : Integer;
    BEGIN
      GTotal := 5;
    END;

    BEGIN
    END.
  }
}
`

const renameLocalProcDoc = `OBJECT Codeunit 50103 Rename LocalProc
{
  CODE
  {
    PROCEDURE Run@1();
    BEGIN
      CalcHelper();
      CalcHelper();
    END;

    LOCAL PROCEDURE CalcHelper@2();
    BEGIN
    END;

    BEGIN
    END.
  }
}
`

const renameLocalProcWant = `OBJECT Codeunit 50103 Rename LocalProc
{
  CODE
  {
    PROCEDURE Run@1();
    BEGIN
      ComputeTotal();
      ComputeTotal();
    END;

    LOCAL PROCEDURE ComputeTotal@2();
    BEGIN
    END;

    BEGIN
    END.
  }
}
`

const renameCaseDoc = `OBJECT Codeunit 50104 Rename Case
{
  CODE
  {
    PROCEDURE Run@1();
    VAR
      itemNoL@1000 : Integer;
    BEGIN
      itemNoL := 1;
      MESSAGE('%1', itemNoL);
    END;

    BEGIN
    END.
  }
}
`

const renameCaseWant = `OBJECT Codeunit 50104 Rename Case
{
  CODE
  {
    PROCEDURE Run@1();
    VAR
      ItemNoL@1000 : Integer;
    BEGIN
      ItemNoL := 1;
      MESSAGE('%1', ItemNoL);
    END;

    BEGIN
    END.
  }
}
`

const renameNamesDoc = `OBJECT Codeunit 50105 Rename Names
{
  CODE
  {
    PROCEDURE Run@1();
    VAR
      AbcL@1000 : Integer;
    BEGIN
      AbcL := 1;
    END;

    BEGIN
    END.
  }
}
`

const renamePrepareDoc = `OBJECT Codeunit 50106 Rename Prepare
{
  CODE
  {
    PROCEDURE Run@1();
    VAR
      ItemL@1000 : Integer;
    BEGIN
      // ItemL is only a comment here
      IF ItemL > 0 THEN
        MESSAGE('ItemL');
    END;

    BEGIN
    END.
  }
}
`

const renameTableDoc = `OBJECT Table 50300 Rename Table
{
  FIELDS
  {
    { 1 ; ; No ; Code[20] }
  }
  KEYS
  {
    { ;No ;Clustered=Yes }
  }
  CODE
  {
    PROCEDURE OldProc@1();
    BEGIN
    END;

    BEGIN
    END.
  }
}
`

const renameShadowDoc = `OBJECT Codeunit 50112 Rename Shadow
{
  CODE
  {
    PROCEDURE Calc@1(Qty@1000 : Integer);
    VAR
      QtyL@1001 : Integer;
    BEGIN
      QtyL := Qty;
    END;

    BEGIN
    END.
  }
}
`

const renameCaptureDoc = `OBJECT Codeunit 50113 Rename Capture
{
  CODE
  {
    VAR
      GTotal@1000 : Integer;

    PROCEDURE Calc@1();
    VAR
      AmtL@1001 : Integer;
    BEGIN
      AmtL := GTotal;
    END;

    BEGIN
    END.
  }
}
`

const renameGlobalClashDoc = `OBJECT Codeunit 50114 Rename Global Clash
{
  CODE
  {
    VAR
      GItem@1000 : Integer;

    PROCEDURE Calc@1();
    VAR
      ItemX@1001 : Integer;
    BEGIN
      GItem := 1;
      ItemX := 2;
    END;

    BEGIN
    END.
  }
}
`

const renameCollideDoc = `OBJECT Codeunit 50111 Rename Collide
{
  CODE
  {
    VAR
      GA@1000 : Integer;
      GB@1001 : Integer;

    PROCEDURE Run@1();
    BEGIN
      GA := GB;
    END;

    PROCEDURE Other@2();
    BEGIN
    END;

    BEGIN
    END.
  }
}
`

const renamePublisherDoc = `OBJECT Codeunit 50115 Rename Publisher
{
  CODE
  {
    [Integration]
    PROCEDURE OnPublish@1();
    BEGIN
    END;

    BEGIN
    END.
  }
}
`

const renameBaseDoc = `OBJECT Codeunit 50000 Rename Base
{
  CODE
  {
    PROCEDURE OldName@1();
    BEGIN
    END;

    BEGIN
    END.
  }
}
`

const renameBaseWant = `OBJECT Codeunit 50000 Rename Base
{
  CODE
  {
    PROCEDURE NewName@1();
    BEGIN
    END;

    BEGIN
    END.
  }
}
`

const renameCallerDoc = `OBJECT Codeunit 50001 Rename Caller
{
  CODE
  {
    PROCEDURE Run@1();
    VAR
      Base@1000 : Codeunit 50000;
    BEGIN
      Base.OldName();
    END;

    BEGIN
    END.
  }
}
`

const renameCallerWant = `OBJECT Codeunit 50001 Rename Caller
{
  CODE
  {
    PROCEDURE Run@1();
    VAR
      Base@1000 : Codeunit 50000;
    BEGIN
      Base.NewName();
    END;

    BEGIN
    END.
  }
}
`

const renameFieldCallerDoc = `OBJECT Codeunit 50116 Rename Field Caller
{
  CODE
  {
    PROCEDURE Run@1();
    VAR
      Item@1000 : Record 50301;
    BEGIN
      Item.ItemNo := 'X';
    END;

    BEGIN
    END.
  }
}
`

const renameFieldTableSrc = `OBJECT Table 50301 Rename Field Table
{
  FIELDS
  {
    { 1 ; ; ItemNo ; Code[20] }
  }
  KEYS
  {
    { ;ItemNo ;Clustered=Yes }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`

// renameUnicodeDoc is a BOM-prefixed CRLF document whose identifier follows
// Cyrillic text on the same line, so UTF-16 and UTF-8 columns differ.
var renameUnicodeDoc = "\uFEFF" + strings.Join([]string{
	"OBJECT Codeunit 50107 Unicode",
	"{",
	"  CODE",
	"  {",
	"    PROCEDURE Run@1();",
	"    VAR",
	"      СуммаL@1000 : Integer;",
	"    BEGIN",
	"      СуммаL := 1; // Привет",
	"      MESSAGE('Привет %1', СуммаL);",
	"    END;",
	"",
	"    BEGIN",
	"    END.",
	"  }",
	"}",
	"",
}, "\r\n")

func renameTestServer(t *testing.T, enc PositionEncoding, uri, text string) *Server {
	t.Helper()
	s := NewServer(io.Discard, slog.New(slog.NewTextHandler(io.Discard, nil)))
	s.encoding = enc
	s.documents.Open(uri, "cal", 1, text)
	return s
}

func renameURI(t *testing.T, name string) string {
	t.Helper()
	return PathToFileURI(filepath.Join(t.TempDir(), name))
}

// renameAt returns the position of the nth (0-based) occurrence of needle in
// text, moved delta bytes forward.
func renameAt(t *testing.T, text, needle string, nth, delta int, enc PositionEncoding) Position {
	t.Helper()
	from, idx := 0, -1
	for i := 0; i <= nth; i++ {
		j := strings.Index(text[from:], needle)
		if j < 0 {
			t.Fatalf("needle %q occurrence %d not found", needle, nth)
		}
		idx = from + j
		from = idx + len(needle)
	}
	return NewConverter(text, enc).OffsetToPosition(idx + delta)
}

func renameDecodeErr(t *testing.T, err error) *ResponseError {
	t.Helper()
	var re *ResponseError
	if !errors.As(err, &re) {
		t.Fatalf("expected *ResponseError, got %T: %v", err, err)
	}
	return re
}

func renameRequest(t *testing.T, s *Server, uri string, pos Position, newName string) (*WorkspaceEdit, *ResponseError) {
	t.Helper()
	raw, err := json.Marshal(RenameParams{
		TextDocumentPositionParams: TextDocumentPositionParams{TextDocument: TextDocumentIdentifier{URI: uri}, Position: pos},
		NewName:                    newName,
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err := s.handleRename(context.Background(), raw)
	if err != nil {
		return nil, renameDecodeErr(t, err)
	}
	if res == nil {
		return nil, nil
	}
	edit, ok := res.(*WorkspaceEdit)
	if !ok {
		t.Fatalf("rename result type %T", res)
	}
	return edit, nil
}

func renamePrepare(t *testing.T, s *Server, uri string, pos Position) (*PrepareRenameResult, *ResponseError) {
	t.Helper()
	raw, err := json.Marshal(PrepareRenameParams{
		TextDocumentPositionParams: TextDocumentPositionParams{TextDocument: TextDocumentIdentifier{URI: uri}, Position: pos},
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err := s.handlePrepareRename(context.Background(), raw)
	if err != nil {
		return nil, renameDecodeErr(t, err)
	}
	if res == nil {
		return nil, nil
	}
	pr, ok := res.(*PrepareRenameResult)
	if !ok {
		t.Fatalf("prepareRename result type %T", res)
	}
	return pr, nil
}

// renameApplyEdits applies LSP edits to text, rejecting overlapping edits.
func renameApplyEdits(t *testing.T, text string, edits []TextEdit, enc PositionEncoding) string {
	t.Helper()
	conv := NewConverter(text, enc)
	type applied struct {
		start, end int
		text       string
	}
	spans := make([]applied, 0, len(edits))
	for _, ed := range edits {
		spans = append(spans, applied{conv.PositionToOffset(ed.Range.Start), conv.PositionToOffset(ed.Range.End), ed.NewText})
	}
	sort.Slice(spans, func(i, j int) bool { return spans[i].start > spans[j].start })
	out := text
	limit := len(text)
	for _, sp := range spans {
		if sp.start > sp.end || sp.end > limit {
			t.Fatalf("invalid or overlapping edit %+v (limit %d)", sp, limit)
		}
		out = out[:sp.start] + sp.text + out[sp.end:]
		limit = sp.start
	}
	return out
}

// renameChangesFor returns the edits for the document at uri, matched by
// canonical URI so disk and client spellings compare equal.
func renameChangesFor(edit *WorkspaceEdit, uri string) []TextEdit {
	for k, v := range edit.Changes {
		if CanonicalURI(k) == CanonicalURI(uri) {
			return v
		}
	}
	return nil
}

func renameExpectReject(t *testing.T, s *Server, uri string, pos Position, newName, wantMsg string) {
	t.Helper()
	edit, rerr := renameRequest(t, s, uri, pos, newName)
	if rerr == nil {
		t.Fatalf("rename to %q: expected rejection, got edit %+v", newName, edit)
	}
	if rerr.Code != CodeInvalidParams {
		t.Fatalf("rename to %q: code = %d, want CodeInvalidParams", newName, rerr.Code)
	}
	if edit != nil {
		t.Fatalf("rename to %q: partial edit returned alongside error", newName)
	}
	if !strings.Contains(rerr.Message, wantMsg) {
		t.Fatalf("rename to %q: message %q, want it to contain %q", newName, rerr.Message, wantMsg)
	}
}

func TestRenameLocalVariableScopedToProcedure(t *testing.T) {
	uri := renameURI(t, "c50100 - Rename Local.txt")
	enc := PositionEncodingUTF16
	s := renameTestServer(t, enc, uri, renameLocalDoc)

	edit, rerr := renameRequest(t, s, uri, renameAt(t, renameLocalDoc, "ItemL@1000", 0, 0, enc), "StockL")
	if rerr != nil {
		t.Fatalf("rename failed: %+v", rerr)
	}
	edits := renameChangesFor(edit, uri)
	if got := renameApplyEdits(t, renameLocalDoc, edits, enc); got != renameLocalWant {
		t.Fatalf("declaration rename mismatch:\n%s", got)
	}

	// Renaming from a use site produces the same edit set.
	edit2, rerr := renameRequest(t, s, uri, renameAt(t, renameLocalDoc, "ItemL := 1", 0, 0, enc), "StockL")
	if rerr != nil {
		t.Fatalf("rename from usage failed: %+v", rerr)
	}
	if got := renameApplyEdits(t, renameLocalDoc, renameChangesFor(edit2, uri), enc); got != renameLocalWant {
		t.Fatalf("usage-site rename mismatch:\n%s", got)
	}
}

func TestRenameParameterAndReturnVariable(t *testing.T) {
	uri := renameURI(t, "c50101 - Rename Params.txt")
	enc := PositionEncodingUTF16
	s := renameTestServer(t, enc, uri, renameParamsDoc)

	edit, rerr := renameRequest(t, s, uri, renameAt(t, renameParamsDoc, "QtyP@1000", 0, 0, enc), "Quantity")
	if rerr != nil {
		t.Fatalf("rename param failed: %+v", rerr)
	}
	wantParam := strings.NewReplacer(
		"PROCEDURE Calc@1(QtyP@1000", "PROCEDURE Calc@1(Quantity@1000",
		"TmpL := QtyP * 2;", "TmpL := Quantity * 2;",
	).Replace(renameParamsDoc)
	if got := renameApplyEdits(t, renameParamsDoc, renameChangesFor(edit, uri), enc); got != wantParam {
		t.Fatalf("parameter rename mismatch:\n%s", got)
	}

	edit, rerr = renameRequest(t, s, uri, renameAt(t, renameParamsDoc, "Result := TmpL", 0, 0, enc), "Outcome")
	if rerr != nil {
		t.Fatalf("rename return var failed: %+v", rerr)
	}
	wantRet := strings.NewReplacer(
		"Result@1001 : Integer;", "Outcome@1001 : Integer;",
		"Result := TmpL;", "Outcome := TmpL;",
	).Replace(renameParamsDoc)
	if got := renameApplyEdits(t, renameParamsDoc, renameChangesFor(edit, uri), enc); got != wantRet {
		t.Fatalf("return variable rename mismatch:\n%s", got)
	}
}

func TestRenameGlobalVariableSkipsShadowingLocal(t *testing.T) {
	uri := renameURI(t, "c50102 - Rename Global.txt")
	enc := PositionEncodingUTF16
	s := renameTestServer(t, enc, uri, renameGlobalDoc)

	edit, rerr := renameRequest(t, s, uri, renameAt(t, renameGlobalDoc, "GTotal@1000", 0, 0, enc), "GSum")
	if rerr != nil {
		t.Fatalf("rename global failed: %+v", rerr)
	}
	if got := renameApplyEdits(t, renameGlobalDoc, renameChangesFor(edit, uri), enc); got != renameGlobalWant {
		t.Fatalf("global rename mismatch:\n%s", got)
	}
}

func TestRenameLocalProcedureDeclarationAndCalls(t *testing.T) {
	uri := renameURI(t, "c50103 - Rename LocalProc.txt")
	enc := PositionEncodingUTF16
	s := renameTestServer(t, enc, uri, renameLocalProcDoc)

	edit, rerr := renameRequest(t, s, uri, renameAt(t, renameLocalProcDoc, "CalcHelper@2", 0, 0, enc), "ComputeTotal")
	if rerr != nil {
		t.Fatalf("rename local procedure failed: %+v", rerr)
	}
	if got := renameApplyEdits(t, renameLocalProcDoc, renameChangesFor(edit, uri), enc); got != renameLocalProcWant {
		t.Fatalf("local procedure rename mismatch:\n%s", got)
	}
}

func TestRenamePublicProcedureAcrossWorkspaceFiles(t *testing.T) {
	dir := t.TempDir()
	basePath := filepath.Join(dir, "c50000 - Rename Base.txt")
	callerPath := filepath.Join(dir, "c50001 - Rename Caller.txt")
	for path, content := range map[string]string{basePath: renameBaseDoc, callerPath: renameCallerDoc} {
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	st := workspace.NewStore(config.Default().FileNaming)
	if _, err := st.LoadDirs(dir); err != nil {
		t.Fatal(err)
	}
	baseURI := PathToFileURI(basePath)
	callerURI := PathToFileURI(callerPath)
	enc := PositionEncodingUTF16
	s := renameTestServer(t, enc, baseURI, renameBaseDoc)
	s.SetWorkspaceStore(st)
	s.documents.Open(callerURI, "cal", 1, renameCallerDoc)

	edit, rerr := renameRequest(t, s, baseURI, renameAt(t, renameBaseDoc, "OldName@1", 0, 0, enc), "NewName")
	if rerr != nil {
		t.Fatalf("rename public procedure failed: %+v", rerr)
	}
	if len(edit.Changes) != 2 {
		t.Fatalf("expected edits in 2 files, got %d: %+v", len(edit.Changes), edit.Changes)
	}
	if got := renameApplyEdits(t, renameBaseDoc, renameChangesFor(edit, baseURI), enc); got != renameBaseWant {
		t.Fatalf("base object mismatch:\n%s", got)
	}
	if got := renameApplyEdits(t, renameCallerDoc, renameChangesFor(edit, callerURI), enc); got != renameCallerWant {
		t.Fatalf("caller object mismatch:\n%s", got)
	}

	_, rerr = renameRequest(t, s, callerURI, renameAt(t, renameCallerDoc, "OldName();", 0, 0, enc), "Other")
	if rerr == nil || !strings.Contains(rerr.Message, "declared in another object") {
		t.Fatalf("rename from call site should be rejected, got %+v", rerr)
	}
}

func TestRenameExternalFieldIsRejected(t *testing.T) {
	dir := t.TempDir()
	tablePath := filepath.Join(dir, "t50301 - Rename Field Table.txt")
	if err := os.WriteFile(tablePath, []byte(renameFieldTableSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	st := workspace.NewStore(config.Default().FileNaming)
	if _, err := st.LoadDirs(dir); err != nil {
		t.Fatal(err)
	}
	uri := renameURI(t, "c50116 - Rename Field Caller.txt")
	enc := PositionEncodingUTF16
	s := renameTestServer(t, enc, uri, renameFieldCallerDoc)
	s.SetWorkspaceStore(st)

	pos := renameAt(t, renameFieldCallerDoc, "ItemNo := 'X'", 0, 0, enc)
	if _, rerr := renamePrepare(t, s, uri, pos); rerr == nil || !strings.Contains(rerr.Message, "belongs to another table") {
		t.Fatalf("prepareRename on external field: want rejection, got %+v", rerr)
	}
	renameExpectReject(t, s, uri, pos, "Code", "belongs to another table")
}

func TestRenamePublisherProcedureIsRejected(t *testing.T) {
	uri := renameURI(t, "c50115 - Rename Publisher.txt")
	enc := PositionEncodingUTF16
	s := renameTestServer(t, enc, uri, renamePublisherDoc)
	renameExpectReject(t, s, uri, renameAt(t, renamePublisherDoc, "OnPublish@1", 0, 0, enc), "Published", "event procedure")
}

const renameTriggerTableDoc = `OBJECT Table 50302 Rename Trigger
{
  FIELDS
  {
    { 1   ;   ;ItemNo              ;Code20        ;OnValidate=BEGIN
                                                                ItemNo := ItemNo;
                                                              END;
                                                               }
  }
  KEYS
  {
    {    ;ItemNo                                   ;Clustered=Yes }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`

func TestRenameRejectsSystemTriggerAndTableField(t *testing.T) {
	uri := renameURI(t, "t50302 - Rename Trigger.txt")
	enc := PositionEncodingUTF16
	s := renameTestServer(t, enc, uri, renameTriggerTableDoc)
	renameExpectReject(t, s, uri, renameAt(t, renameTriggerTableDoc, "OnValidate", 0, 0, enc), "Code", "system trigger OnValidate")
	renameExpectReject(t, s, uri, renameAt(t, renameTriggerTableDoc, "ItemNo := ItemNo", 0, 0, enc), "Code", "table field ItemNo")
}

func TestRenameCaseOnlyChange(t *testing.T) {
	uri := renameURI(t, "c50104 - Rename Case.txt")
	enc := PositionEncodingUTF16
	s := renameTestServer(t, enc, uri, renameCaseDoc)

	edit, rerr := renameRequest(t, s, uri, renameAt(t, renameCaseDoc, "itemNoL@1000", 0, 0, enc), "ItemNoL")
	if rerr != nil {
		t.Fatalf("case-only rename failed: %+v", rerr)
	}
	if got := renameApplyEdits(t, renameCaseDoc, renameChangesFor(edit, uri), enc); got != renameCaseWant {
		t.Fatalf("case-only rename mismatch:\n%s", got)
	}
}

func TestRenameExact30CharsAndQuotedNames(t *testing.T) {
	uri := renameURI(t, "c50105 - Rename Names.txt")
	enc := PositionEncodingUTF16
	s := renameTestServer(t, enc, uri, renameNamesDoc)
	pos := renameAt(t, renameNamesDoc, "AbcL@1000", 0, 0, enc)

	const name30 = "ABCDEFGHIJKLMNOPQRSTUVWXYZABCD"
	edit, rerr := renameRequest(t, s, uri, pos, name30)
	if rerr != nil {
		t.Fatalf("30-character name rejected: %+v", rerr)
	}
	want30 := strings.ReplaceAll(renameNamesDoc, "AbcL", name30)
	if got := renameApplyEdits(t, renameNamesDoc, renameChangesFor(edit, uri), enc); got != want30 {
		t.Fatalf("30-character rename mismatch:\n%s", got)
	}

	wantQuoted := strings.ReplaceAll(renameNamesDoc, "AbcL", `"My Field"`)
	for _, input := range []string{"My Field", `"My Field"`} {
		edit, rerr = renameRequest(t, s, uri, pos, input)
		if rerr != nil {
			t.Fatalf("rename to %q failed: %+v", input, rerr)
		}
		if got := renameApplyEdits(t, renameNamesDoc, renameChangesFor(edit, uri), enc); got != wantQuoted {
			t.Fatalf("rename to %q: quoted output mismatch:\n%s", input, got)
		}
	}
}

func TestRenameRejectsInvalidNewNames(t *testing.T) {
	uri := renameURI(t, "c50100 - Rename Local.txt")
	enc := PositionEncodingUTF16
	s := renameTestServer(t, enc, uri, renameLocalDoc)
	pos := renameAt(t, renameLocalDoc, "ItemL@1000", 0, 0, enc)

	cases := []struct {
		name, newName, want string
	}{
		{"31 characters", "ABCDEFGHIJKLMNOPQRSTUVWXYZABCDE", "31 characters"},
		{"builtin MESSAGE", "MESSAGE", "built-in"},
		{"builtin TODAY", "TODAY", "built-in"},
		{"keyword BEGIN", "BEGIN", "keyword"},
		{"keyword IF", "IF", "keyword"},
		{"system object Rec", "Rec", "system object"},
		{"empty", "", "empty"},
		{"whitespace only", "   ", "empty"},
		{"newline", "A\nB", "control"},
		{"CRLF", "A\r\nB", "control"},
		{"empty quoted", `""`, "empty"},
		{"unbalanced quote", `"Abc`, "unbalanced"},
		{"quote inside name", `Ab"c`, "double quotes"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			renameExpectReject(t, s, uri, pos, tc.newName, tc.want)
		})
	}
}

func TestRenameRejectsRecordMethodOnTableProcedure(t *testing.T) {
	uri := renameURI(t, "t50300 - Rename Table.txt")
	enc := PositionEncodingUTF16
	s := renameTestServer(t, enc, uri, renameTableDoc)
	renameExpectReject(t, s, uri, renameAt(t, renameTableDoc, "OldProc@1", 0, 0, enc), "FINDFIRST", "record method")
	renameExpectReject(t, s, uri, renameAt(t, renameTableDoc, "OldProc@1", 0, 0, enc), "No", "table field No already exists")
}

func TestRenameRejectsLocalCollisionCaseInsensitive(t *testing.T) {
	uri := renameURI(t, "c50112 - Rename Shadow.txt")
	enc := PositionEncodingUTF16
	s := renameTestServer(t, enc, uri, renameShadowDoc)
	pos := renameAt(t, renameShadowDoc, "QtyL@1001", 0, 0, enc)
	renameExpectReject(t, s, uri, pos, "qty", "already declared")
	renameExpectReject(t, s, uri, pos, "QTY", "already declared")
}

func TestRenameRejectsLocalCapturingGlobal(t *testing.T) {
	uri := renameURI(t, "c50113 - Rename Capture.txt")
	enc := PositionEncodingUTF16
	s := renameTestServer(t, enc, uri, renameCaptureDoc)
	renameExpectReject(t, s, uri, renameAt(t, renameCaptureDoc, "AmtL@1001", 0, 0, enc), "GTotal", "would capture")
}

func TestRenameRejectsGlobalShadowedByLocal(t *testing.T) {
	uri := renameURI(t, "c50114 - Rename Global Clash.txt")
	enc := PositionEncodingUTF16
	s := renameTestServer(t, enc, uri, renameGlobalClashDoc)
	renameExpectReject(t, s, uri, renameAt(t, renameGlobalClashDoc, "GItem@1000", 0, 0, enc), "ItemX", "would shadow")
}

func TestRenameRejectsObjectLevelCollisions(t *testing.T) {
	uri := renameURI(t, "c50111 - Rename Collide.txt")
	enc := PositionEncodingUTF16
	s := renameTestServer(t, enc, uri, renameCollideDoc)
	ga := renameAt(t, renameCollideDoc, "GA@1000", 0, 0, enc)
	other := renameAt(t, renameCollideDoc, "Other@2", 0, 0, enc)

	renameExpectReject(t, s, uri, ga, "gb", "global variable GB already exists")
	renameExpectReject(t, s, uri, ga, "Other", "procedure Other already exists")
	renameExpectReject(t, s, uri, other, "GA", "global variable GA already exists")
}

func TestRenameZeroOpReturnsNoChanges(t *testing.T) {
	uri := renameURI(t, "c50100 - Rename Local.txt")
	enc := PositionEncodingUTF16
	s := renameTestServer(t, enc, uri, renameLocalDoc)
	edit, rerr := renameRequest(t, s, uri, renameAt(t, renameLocalDoc, "ItemL@1000", 0, 0, enc), "ItemL")
	if rerr != nil {
		t.Fatalf("zero-op rename failed: %+v", rerr)
	}
	if len(edit.Changes) != 0 {
		t.Fatalf("zero-op rename returned changes: %+v", edit.Changes)
	}
}

func TestPrepareRenameRangeAndPlaceholder(t *testing.T) {
	uri := renameURI(t, "c50106 - Rename Prepare.txt")
	enc := PositionEncodingUTF16
	s := renameTestServer(t, enc, uri, renamePrepareDoc)

	pr, rerr := renamePrepare(t, s, uri, renameAt(t, renamePrepareDoc, "ItemL@1000", 0, 0, enc))
	if rerr != nil || pr == nil {
		t.Fatalf("prepare on declaration: pr=%+v err=%+v", pr, rerr)
	}
	wantDecl := Range{Start: Position{Line: 6, Character: 6}, End: Position{Line: 6, Character: 11}}
	if pr.Range != wantDecl || pr.Placeholder != "ItemL" {
		t.Fatalf("prepare on declaration = %+v, want range %+v placeholder ItemL", pr, wantDecl)
	}

	pr, rerr = renamePrepare(t, s, uri, renameAt(t, renamePrepareDoc, "ItemL > 0", 0, 0, enc))
	if rerr != nil || pr == nil {
		t.Fatalf("prepare on use: pr=%+v err=%+v", pr, rerr)
	}
	wantUse := Range{Start: Position{Line: 9, Character: 9}, End: Position{Line: 9, Character: 14}}
	if pr.Range != wantUse || pr.Placeholder != "ItemL" {
		t.Fatalf("prepare on use = %+v, want range %+v placeholder ItemL", pr, wantUse)
	}

	nonRenameable := map[string]Position{
		"comment":  renameAt(t, renamePrepareDoc, "// ItemL", 0, 3, enc),
		"keyword":  renameAt(t, renamePrepareDoc, "IF ItemL", 0, 0, enc),
		"builtin":  renameAt(t, renamePrepareDoc, "MESSAGE('", 0, 0, enc),
		"string":   renameAt(t, renamePrepareDoc, "'ItemL'", 0, 1, enc),
		"space":    renameAt(t, renamePrepareDoc, "      IF", 0, 1, enc),
		"unbound":  renameAt(t, renamePrepareDoc, "OBJECT Codeunit", 0, 0, enc),
		"keyword2": renameAt(t, renamePrepareDoc, "BEGIN", 0, 0, enc),
	}
	for name, pos := range nonRenameable {
		pr, rerr := renamePrepare(t, s, uri, pos)
		if rerr != nil || pr != nil {
			t.Fatalf("prepare on %s: want nil, got pr=%+v err=%+v", name, pr, rerr)
		}
	}
}

func TestRenameUnicodeUTF16UTF8AndBOM(t *testing.T) {
	uri := renameURI(t, "c50107 - Unicode.txt")
	wantText := strings.ReplaceAll(renameUnicodeDoc, "СуммаL", "ИтогоL")
	for _, tc := range []struct {
		enc                       PositionEncoding
		declEnd, msgStart, msgEnd int
	}{
		{PositionEncodingUTF16, 12, 27, 33},
		{PositionEncodingUTF8, 17, 33, 44},
	} {
		t.Run(string(tc.enc), func(t *testing.T) {
			s := renameTestServer(t, tc.enc, uri, renameUnicodeDoc)

			pr, rerr := renamePrepare(t, s, uri, renameAt(t, renameUnicodeDoc, "СуммаL@1000", 0, 0, tc.enc))
			if rerr != nil || pr == nil {
				t.Fatalf("prepare: pr=%+v err=%+v", pr, rerr)
			}
			wantDecl := Range{Start: Position{Line: 6, Character: 6}, End: Position{Line: 6, Character: tc.declEnd}}
			if pr.Range != wantDecl || pr.Placeholder != "СуммаL" {
				t.Fatalf("prepare = %+v, want %+v", pr, wantDecl)
			}

			edit, rerr := renameRequest(t, s, uri, renameAt(t, renameUnicodeDoc, "СуммаL@1000", 0, 0, tc.enc), "ИтогоL")
			if rerr != nil {
				t.Fatalf("rename failed: %+v", rerr)
			}
			edits := renameChangesFor(edit, uri)
			if len(edits) != 3 {
				t.Fatalf("expected 3 edits, got %d: %+v", len(edits), edits)
			}
			var msgEdit TextEdit
			for _, ed := range edits {
				if ed.Range.Start.Line == 9 {
					msgEdit = ed
				}
			}
			wantMsg := Range{Start: Position{Line: 9, Character: tc.msgStart}, End: Position{Line: 9, Character: tc.msgEnd}}
			if msgEdit.Range != wantMsg {
				t.Fatalf("MESSAGE edit range = %+v, want %+v", msgEdit.Range, wantMsg)
			}
			if got := renameApplyEdits(t, renameUnicodeDoc, edits, tc.enc); got != wantText {
				t.Fatalf("unicode rename mismatch:\n%q", got)
			}
		})
	}
}

func TestRenameOverPipe(t *testing.T) {
	uri := renameURI(t, "c50100 - Rename Local.txt")
	enc := PositionEncodingUTF8
	c := startServer(t, func(s *Server) {
		s.SetDebounce(0)
		s.registerRename()
	})
	initializeServer(t, c, []string{"utf-8"}, "", nil)
	c.notify("textDocument/didOpen", DidOpenTextDocumentParams{
		TextDocument: TextDocumentItem{URI: uri, LanguageID: "cal", Version: 1, Text: renameLocalDoc},
	})
	_ = waitPublishForURI(t, c, uri)

	pos := renameAt(t, renameLocalDoc, "ItemL@1000", 0, 0, enc)
	c.request(2, "textDocument/prepareRename", PrepareRenameParams{
		TextDocumentPositionParams: TextDocumentPositionParams{TextDocument: TextDocumentIdentifier{URI: uri}, Position: pos},
	})
	m := c.recv()
	if m.Error != nil {
		t.Fatalf("prepareRename error: %+v", m.Error)
	}
	var pr PrepareRenameResult
	if err := json.Unmarshal(m.Result, &pr); err != nil || pr.Placeholder != "ItemL" {
		t.Fatalf("prepareRename result %s: %v", m.Result, err)
	}

	c.request(3, "textDocument/rename", RenameParams{
		TextDocumentPositionParams: TextDocumentPositionParams{TextDocument: TextDocumentIdentifier{URI: uri}, Position: pos},
		NewName:                    "StockL",
	})
	m = c.recv()
	if m.Error != nil {
		t.Fatalf("rename error: %+v", m.Error)
	}
	var edit WorkspaceEdit
	if err := json.Unmarshal(m.Result, &edit); err != nil {
		t.Fatalf("decode rename result: %v", err)
	}
	if got := renameApplyEdits(t, renameLocalDoc, renameChangesFor(&edit, uri), enc); got != renameLocalWant {
		t.Fatalf("pipe rename mismatch:\n%s", got)
	}

	c.request(4, "textDocument/rename", RenameParams{
		TextDocumentPositionParams: TextDocumentPositionParams{TextDocument: TextDocumentIdentifier{URI: uri}, Position: pos},
		NewName:                    "MESSAGE",
	})
	expectError(t, c.recv(), CodeInvalidParams)
}
