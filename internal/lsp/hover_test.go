package lsp

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/objectfile"
	"prereviewcal/internal/semantic"
	"prereviewcal/internal/workspace"
)

const hoverTable18Src = `OBJECT Table 18 Customer
{
  PROPERTIES
  {
  }
  FIELDS
  {
    { 1   ;   ;No.               ;Code20         }
    { 2   ;   ;Name              ;Text50         }
    { 10  ;   ;Country/Region Code ;Code10     ;TableRelation=44."Code" }
  }
  KEYS
  {
    {    ;No.                              ;Clustered=Yes }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`

const hoverTable36Src = `OBJECT Table 36 Sales Header
{
  PROPERTIES
  {
  }
  FIELDS
  {
    { 1   ;   ;No.               ;Code20         }
    { 3   ;   ;Status            ;Option         ;OptionString=Open,Released,Closed }
    { 4   ;   ;Sell-to Customer No. ;Code20      ;TableRelation=18."No." }
    { 5   ;   ;Shipment Date Filter ;Date       ;FieldClass=FlowFilter }
  }
  KEYS
  {
    {    ;No.                              ;Clustered=Yes }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`

const hoverCodeunit80Src = `OBJECT Codeunit 80 Sales-Post
{
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE Run@1(VAR SalesHeaderP@1000 : Record 36) : Boolean;
    BEGIN
      EXIT(TRUE);
    END;

    BEGIN
    END.
  }
}
`

const hoverMainDocSrc = `OBJECT Table 50125 Hover Item
{
  PROPERTIES
  {
  }
  FIELDS
  {
    { 1   ;   ;No.               ;Code20         }
    { 2   ;   ;Description       ;Text50         }
    { 3   ;   ;Status            ;Option         ;OptionString=Open,Released,Closed }
    { 4   ;   ;Old Status        ;Option         ;OptionString=,Open,Released }
    { 5   ;   ;Balance           ;Decimal        ;FieldClass=FlowField }
  }
  KEYS
  {
    {    ;No.                              ;Clustered=Yes }
  }
  CODE
  {
    VAR
      CustL@1002 : Record 18;
      SalesHeaderL@1003 : Record 36;
      SalesPostL@1004 : Codeunit 80;
      ConfirmMsg@1005 : TextConst 'ENU=Please confirm ''now''?;RUS=Подтвердить ''да''?';
      LocalCodeL@1006 : Code[20];
      AmountL@1007 : Decimal;
      MultiMsg@1010 : TextConst 'ENU=First line
        continued ''quoted'' text;RUS=Продолжение строки';

    LOCAL PROCEDURE LocalHelper@1(VAR TargetP@1000 : Record 36; ItemNoP@1001 : Code[20]) Result : Boolean;
    VAR
      TempCustL@1008 : TEMPORARY Record 18;
    BEGIN
      Result := TRUE;
      TargetP.Status := TargetP.Status::Open;
      TempCustL."No." := ItemNoP;
      EXIT(Result);
    END;

    PROCEDURE Main@2();
    VAR
      RetL@1009 : Boolean;
      LocalTxtL@1011 : Code[20];
    BEGIN
      // CustL commentedOutL
      { BlockComment CustL }
      LocalCodeL := CustL."No.";
      CustL."Country/Region Code" := LocalCodeL;
      CustL.Name := LocalCodeL;
      WITH CustL DO
        Name := LocalCodeL;
      SalesHeaderL.Status := SalesHeaderL.Status::Released;
      Status := Status::Released;
      "Old Status" := "Old Status"::Open;
      Balance := AmountL;
      LocalTxtL := LocalCodeL;
      RetL := LocalHelper(SalesHeaderL, LocalCodeL);
      RetL := SalesPostL.Run(SalesHeaderL);
      RetL := CODEUNIT::"Sales-Post".Run(SalesHeaderL);
      RetL := CODEUNIT::80.RUNMODAL();
      MESSAGE(ConfirmMsg);
      MESSAGE('LiteralText');
      UnknownL := 'x';
      Rec."No." := LocalCodeL;
      xRec.Description := 'x';
      IF LocalCodeL = 'A' THEN
        AmountL := 1;
    END;

    BEGIN
    END.
  }
}
`

const hoverReportSrc = `OBJECT Report 50130 Hover Report
{
  PROPERTIES
  {
  }
  DATASET
  {
    { 1 ; ;CustomerLbl ;DataItem ;DataItemTable=Table18 }
  }
  CODE
  {
    PROCEDURE Show@1();
    BEGIN
      CustomerLbl."No." := 'X';
    END;

    BEGIN
    END.
  }
}
`

const hoverPageSrc = `OBJECT Page 50131 Hover Page
{
  PROPERTIES
  {
    SourceTable=36;
  }
  CODE
  {
    BEGIN
    END.
  }
}
`

const hoverPageRecSrc = `OBJECT Page 50131 Hover Page
{
  PROPERTIES
  {
    SourceTable=36;
  }
  CODE
  {
    PROCEDURE Show@1();
    BEGIN
      Rec."No." := '';
    END;

    BEGIN
    END.
  }
}
`

const hoverEncodingSrc = `OBJECT Codeunit 50132 Hover Encoding
{
  CODE
  {
    PROCEDURE P@1();
    VAR
      ConfirmMsg@1000 : TextConst 'ENU=Ok;RUS=Да';
      MsgL@1001 : Text;
    BEGIN
      MsgL := 'Привет'; ConfirmMsg := MsgL;
      MESSAGE(ConfirmMsg);
    END;

    BEGIN
    END.
  }
}
`

const hoverOptionVarsSrc = `OBJECT Codeunit 50140 Hover Option Vars
{
  PROPERTIES
  {
  }
  CODE
  {
    VAR
      LastDocType@1025 : ' ,Payment,Invoice,Credit Memo,Finance Charge Memo,Reminder';
      KindG@1026 : ' ,"Dates, Days",,It''s,Итог,';
      ConfirmG@1027 : TextConst 'ENU=Yes, no;RUS=Да, нет';
      CodeG@1028 : Code[20];
      RecG@1029 : Record 18;
      BareG@1030 : Option;
      CurrencyField@1031 : ARRAY [8] OF 'LCY,FCY';
      Amounts@1032 : ARRAY [8] OF Decimal;
      ExplicitG@1033 : Option 'No,Yes';

    PROCEDURE RunDoc@1(VAR DocTypeP@1000 : ' ,Payment,Invoice,Credit Memo,Finance Charge Memo,Reminder') Result@1002 : 'Pass,Fail';
    VAR
      LocalTypeL@1001 : ' ,Payment,Invoice,Credit Memo,Finance Charge Memo,Reminder';
    BEGIN
      LocalTypeL := LastDocType;
      DocTypeP := LocalTypeL;
      MESSAGE('Привет'); KindG := 1;
      Result := 0;
    END;

    BEGIN
    END.
  }
}
`

const hoverLastDocTypeList = "- Option values:\n  - `0 = (empty)`\n  - `1 = Payment`\n  - `2 = Invoice`\n  - `3 = Credit Memo`\n  - `4 = Finance Charge Memo`\n  - `5 = Reminder`"

const hoverKindGList = "- Option values:\n  - `0 = (empty)`\n  - `1 = Dates, Days`\n  - `2 = (empty)`\n  - `3 = It's`\n  - `4 = Итог`\n  - `5 = (empty)`"

func hoverWriteWorkspace(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"t18.txt":  hoverTable18Src,
		"t36.txt":  hoverTable36Src,
		"c80.txt":  hoverCodeunit80Src,
		"main.txt": hoverMainDocSrc,
	}
	for name, src := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	return dir
}

func hoverNewServer(t *testing.T, dir string, enc PositionEncoding) *Server {
	t.Helper()
	srv := NewServer(&bytes.Buffer{}, nil)
	srv.registerHover()
	if dir != "" {
		st := workspace.NewStore(config.Default().FileNaming)
		if _, err := st.LoadDirs(dir); err != nil {
			t.Fatalf("LoadDirs: %v", err)
		}
		srv.SetWorkspaceStore(st)
	}
	srv.mu.Lock()
	srv.encoding = enc
	srv.mu.Unlock()
	return srv
}

func hoverRequest(t *testing.T, srv *Server, uri string, pos Position) *Hover {
	t.Helper()
	params, err := json.Marshal(HoverParams{TextDocumentPositionParams: TextDocumentPositionParams{
		TextDocument: TextDocumentIdentifier{URI: uri},
		Position:     pos,
	}})
	if err != nil {
		t.Fatalf("marshal hover params: %v", err)
	}
	res, err := srv.handleHover(context.Background(), params)
	if err != nil {
		t.Fatalf("handleHover: %v", err)
	}
	if res == nil {
		return nil
	}
	hv, ok := res.(*Hover)
	if !ok {
		t.Fatalf("hover result type %T, want *Hover", res)
	}
	return hv
}

func hoverNthIndex(t *testing.T, text, sub string, n int) int {
	t.Helper()
	pos := -1
	for i := 0; i <= n; i++ {
		idx := strings.Index(text[pos+1:], sub)
		if idx < 0 {
			t.Fatalf("substring %q occurrence %d not found", sub, n)
		}
		pos = pos + 1 + idx
	}
	return pos
}

func hoverPosAt(text string, enc PositionEncoding, byteOff int) Position {
	return NewConverter(text, enc).OffsetToPosition(byteOff)
}

func hoverExpectedRange(text string, enc PositionEncoding, start, end int) Range {
	conv := NewConverter(text, enc)
	return Range{Start: conv.OffsetToPosition(start), End: conv.OffsetToPosition(end)}
}

func hoverAssert(t *testing.T, hv *Hover, text string, enc PositionEncoding, start, end int, wants ...string) {
	t.Helper()
	if hv == nil {
		t.Fatalf("hover = nil, want range bytes [%d,%d)", start, end)
	}
	if hv.Contents.Kind != MarkupKindMarkdown {
		t.Fatalf("hover kind = %q, want %q", hv.Contents.Kind, MarkupKindMarkdown)
	}
	if hv.Range == nil {
		t.Fatalf("hover range = nil, value:\n%s", hv.Contents.Value)
	}
	wantRange := hoverExpectedRange(text, enc, start, end)
	if *hv.Range != wantRange {
		t.Fatalf("hover range = %+v, want %+v (bytes [%d,%d))\nvalue:\n%s", *hv.Range, wantRange, start, end, hv.Contents.Value)
	}
	for _, w := range wants {
		if !strings.Contains(hv.Contents.Value, w) {
			t.Fatalf("hover value missing %q\nvalue:\n%s", w, hv.Contents.Value)
		}
	}
}

// hoverRecvByID reads messages until the response with the given JSON-RPC
// id arrives, skipping any notifications (e.g. publishDiagnostics).
func hoverRecvByID(t *testing.T, c *testClient, id string) clientMessage {
	t.Helper()
	for {
		m := c.recv()
		if string(m.ID) == id {
			return m
		}
	}
}

func hoverAssertNil(t *testing.T, hv *Hover, what string) {
	t.Helper()
	if hv != nil {
		t.Fatalf("hover on %s = %+v (%s), want nil", what, hv, hv.Contents.Value)
	}
}

// hoverAssertOccurrences fails unless sub occurs exactly want times in the hover value.
func hoverAssertOccurrences(t *testing.T, hv *Hover, sub string, want int) {
	t.Helper()
	if got := strings.Count(hv.Contents.Value, sub); got != want {
		t.Fatalf("occurrences of %q = %d, want %d\nvalue:\n%s", sub, got, want, hv.Contents.Value)
	}
}

// hoverAssertNoLegacyBullets fails when the hover still repeats the removed
// Kind / Type / Return type metadata bullets.
func hoverAssertNoLegacyBullets(t *testing.T, hv *Hover) {
	t.Helper()
	for _, bad := range []string{"Kind:", "Type:", "Return type:"} {
		if strings.Contains(hv.Contents.Value, bad) {
			t.Fatalf("hover repeats %q:\n%s", bad, hv.Contents.Value)
		}
	}
}

// hoverCheckVar requests a hover on a variable, parameter or return value and
// checks the declaration and context lines (wants), that the type appears once
// (in the code block), that the kind label appears once and that no Kind/Type
// bullets remain.
func hoverCheckVar(t *testing.T, srv *Server, uri, text string, enc PositionEncoding, pos Position, start, end int, kind, typeStr string, wants ...string) {
	t.Helper()
	hv := hoverRequest(t, srv, uri, pos)
	hoverAssert(t, hv, text, enc, start, end, wants...)
	hoverAssertOccurrences(t, hv, typeStr, 1)
	hoverAssertOccurrences(t, hv, kind, 1)
	hoverAssertNoLegacyBullets(t, hv)
}

// hoverCheckField checks a table field hover: the type appears once in the
// declaration (" : <type>") and no "- Type:" bullet remains.
func hoverCheckField(t *testing.T, srv *Server, uri, text string, enc PositionEncoding, pos Position, start, end int, typeStr string, wants ...string) {
	t.Helper()
	hv := hoverRequest(t, srv, uri, pos)
	hoverAssert(t, hv, text, enc, start, end, wants...)
	hoverAssertOccurrences(t, hv, " : "+typeStr, 1)
	hoverAssertNoLegacyBullets(t, hv)
}

// hoverAssertTextConstNoRepeat checks that TextConst is named once in the
// declaration; the "TextConst entries:" heading is the only other mention.
func hoverAssertTextConstNoRepeat(t *testing.T, hv *Hover) {
	t.Helper()
	got := strings.Count(strings.ReplaceAll(hv.Contents.Value, "TextConst entries:", ""), "TextConst")
	if got != 1 {
		t.Fatalf("TextConst mentioned %d times outside the entries heading, want 1\nvalue:\n%s", got, hv.Contents.Value)
	}
	hoverAssertNoLegacyBullets(t, hv)
}

func TestHoverVariablesParamsReturns(t *testing.T) {
	dir := hoverWriteWorkspace(t)
	srv := hoverNewServer(t, dir, PositionEncodingUTF16)
	text := hoverMainDocSrc
	uri := "file:///C:/work/hover-main.txt"
	srv.documents.Open(uri, "cal", 1, text)
	const enc = PositionEncodingUTF16

	// Global var at declaration: CustL@1002
	at := hoverNthIndex(t, text, "CustL@1002", 0)
	hoverCheckVar(t, srv, uri, text, enc, hoverPosAt(text, enc, at+2), at, at+5, "global var", `Record 18 "Customer"`,
		"CustL@1002 : Record 18 \"Customer\"", "\n**global var**")

	// Global var at usage (receiver), resolving Table 18 from the workspace.
	at = hoverNthIndex(t, text, ":= CustL.", 0) + len(":= ")
	hoverCheckVar(t, srv, uri, text, enc, hoverPosAt(text, enc, at+2), at, at+5, "global var", `Record 18 "Customer"`,
		"global var", "Record 18 \"Customer\"", "CustL@1002")

	// Global var at usage (declared in the CODE VAR section).
	at = hoverNthIndex(t, text, "LocalCodeL :=", 0)
	hoverCheckVar(t, srv, uri, text, enc, hoverPosAt(text, enc, at+3), at, at+10, "global var", "Code[20]",
		"LocalCodeL@1006 : Code[20]", "global var")

	// VAR parameter at usage inside LocalHelper.
	at = hoverNthIndex(t, text, "TargetP.Status", 0)
	hoverCheckVar(t, srv, uri, text, enc, hoverPosAt(text, enc, at+3), at, at+7, "VAR parameter", `Record 36 "Sales Header"`,
		"VAR TargetP@1000 : Record 36 \"Sales Header\"", "**VAR parameter** · `LocalHelper`")

	// Plain parameter (not VAR) at usage.
	at = hoverNthIndex(t, text, ":= ItemNoP;", 0) + len(":= ")
	hv := hoverRequest(t, srv, uri, hoverPosAt(text, enc, at+2))
	hoverAssert(t, hv, text, enc, at, at+7, "**parameter** · `LocalHelper`", "ItemNoP@1001 : Code[20]")
	hoverAssertOccurrences(t, hv, "Code[20]", 1)
	hoverAssertOccurrences(t, hv, "parameter", 1)
	hoverAssertNoLegacyBullets(t, hv)
	if strings.Contains(hv.Contents.Value, "VAR parameter") {
		t.Fatalf("plain parameter hover must not say VAR parameter:\n%s", hv.Contents.Value)
	}

	// Return value at declaration (header) and at usage.
	at = hoverNthIndex(t, text, " Result :", 0) + 1
	hv = hoverRequest(t, srv, uri, hoverPosAt(text, enc, at+2))
	hoverAssert(t, hv, text, enc, at, at+6, "**return value** · `LocalHelper`", "Result : Boolean")
	hoverAssertOccurrences(t, hv, "Boolean", 1)
	hoverAssertOccurrences(t, hv, "return value", 1)
	hoverAssertNoLegacyBullets(t, hv)
	at = hoverNthIndex(t, text, "Result :=", 0)
	hoverCheckVar(t, srv, uri, text, enc, hoverPosAt(text, enc, at+2), at, at+6, "return value", "Boolean",
		"return value", "**return value** · `LocalHelper`")

	// TEMPORARY local record var.
	at = hoverNthIndex(t, text, "TempCustL.", 0)
	hoverCheckVar(t, srv, uri, text, enc, hoverPosAt(text, enc, at+3), at, at+9, "local var", `TEMPORARY Record 18 "Customer"`,
		"local var", "TEMPORARY Record 18 \"Customer\"", "TempCustL@1008", "**local var** · `LocalHelper`")

	// True procedure-local Code[20] var at usage.
	at = hoverNthIndex(t, text, "LocalTxtL := LocalCodeL;", 0)
	hoverCheckVar(t, srv, uri, text, enc, hoverPosAt(text, enc, at+3), at, at+len("LocalTxtL"), "local var", "Code[20]",
		"LocalTxtL@1011 : Code[20]", "**local var** · `Main`")

	// Decimal global var.
	at = hoverNthIndex(t, text, "AmountL :=", 0)
	hoverCheckVar(t, srv, uri, text, enc, hoverPosAt(text, enc, at+2), at, at+7, "global var", "Decimal",
		"global var", "AmountL@1007")
}

func TestHoverTextConst(t *testing.T) {
	dir := hoverWriteWorkspace(t)
	srv := hoverNewServer(t, dir, PositionEncodingUTF16)
	text := hoverMainDocSrc
	uri := "file:///C:/work/hover-main.txt"
	srv.documents.Open(uri, "cal", 1, text)
	const enc = PositionEncodingUTF16

	// At declaration.
	at := hoverNthIndex(t, text, "ConfirmMsg@1005", 0)
	hv := hoverRequest(t, srv, uri, hoverPosAt(text, enc, at+3))
	hoverAssert(t, hv, text, enc, at, at+10,
		"ConfirmMsg@1005 : TextConst", "**global var**", "TextConst entries:",
		"- `ENU`: Please confirm 'now'?", "- `RUS`: Подтвердить 'да'?")
	hoverAssertTextConstNoRepeat(t, hv)

	// At usage in MESSAGE(ConfirmMsg).
	at = hoverNthIndex(t, text, "MESSAGE(ConfirmMsg)", 0) + len("MESSAGE(")
	hv = hoverRequest(t, srv, uri, hoverPosAt(text, enc, at+3))
	hoverAssert(t, hv, text, enc, at, at+10,
		"TextConst", "- `ENU`: Please confirm 'now'?", "- `RUS`: Подтвердить 'да'?")
	hoverAssertTextConstNoRepeat(t, hv)

	// Multiline TextConst declaration.
	at = hoverNthIndex(t, text, "MultiMsg@1010", 0)
	hv = hoverRequest(t, srv, uri, hoverPosAt(text, enc, at+3))
	hoverAssert(t, hv, text, enc, at, at+8,
		"TextConst", "- `ENU`: First line continued 'quoted' text", "- `RUS`: Продолжение строки")
	hoverAssertTextConstNoRepeat(t, hv)
}

func TestHoverTableFields(t *testing.T) {
	dir := hoverWriteWorkspace(t)
	srv := hoverNewServer(t, dir, PositionEncodingUTF16)
	text := hoverMainDocSrc
	uri := "file:///C:/work/hover-main.txt"
	srv.documents.Open(uri, "cal", 1, text)
	const enc = PositionEncodingUTF16

	// Own-table field at declaration in FIELDS.
	at := hoverNthIndex(t, text, "Status            ;Option", 0)
	hoverCheckField(t, srv, uri, text, enc, hoverPosAt(text, enc, at+2), at, at+6, "Option",
		"Status : Option", "**table field** · `Table 50125 \"Hover Item\"`\n\n- Field ID: 3\n- Option values:\n  - `0 = Open`",
		"  - `1 = Released`", "  - `2 = Closed`")

	// Own-table field at unqualified usage.
	at = hoverNthIndex(t, text, "Status := Status::Released;", 0)
	hoverCheckField(t, srv, uri, text, enc, hoverPosAt(text, enc, at+2), at, at+6, "Option",
		"**table field** · `Table 50125 \"Hover Item\"`\n\n- Field ID: 3")

	// Empty-leading OptionString: 0 = (empty).
	at = hoverNthIndex(t, text, "Old Status        ;Option", 0)
	hoverCheckField(t, srv, uri, text, enc, hoverPosAt(text, enc, at+2), at, at+10, "Option",
		"\"Old Status\" : Option", "- Field ID: 4", "  - `0 = (empty)`", "  - `1 = Open`", "  - `2 = Released`")

	// FlowField own field at usage.
	at = hoverNthIndex(t, text, "Balance := AmountL;", 0)
	hoverCheckField(t, srv, uri, text, enc, hoverPosAt(text, enc, at+2), at, at+7, "Decimal",
		"Balance : Decimal", "**table field** · `Table 50125 \"Hover Item\"`\n\n- Field ID: 5\n- FieldClass: FlowField")

	// Cross-file field via TEMPORARY record variable, quoted name (range includes quotes).
	at = hoverNthIndex(t, text, `TempCustL."No."`, 0) + len("TempCustL.")
	hoverCheckField(t, srv, uri, text, enc, hoverPosAt(text, enc, at+2), at, at+5, "Code[20]",
		"**table field** · `Table 18 \"Customer\"`\n\n- Field ID: 1")

	// Cross-file field with TableRelation.
	at = hoverNthIndex(t, text, `"Country/Region Code"`, 0)
	hoverCheckField(t, srv, uri, text, enc, hoverPosAt(text, enc, at+3), at, at+len(`"Country/Region Code"`), "Code[10]",
		"\"Country/Region Code\" : Code[10]", "- Field ID: 10\n- TableRelation: Table 44.\"Code\"")

	// WITH field.
	at = hoverNthIndex(t, text, "Name := LocalCodeL;", 0)
	hoverCheckField(t, srv, uri, text, enc, hoverPosAt(text, enc, at+2), at, at+4, "Text[50]",
		"**table field** · `Table 18 \"Customer\"`\n\n- Field ID: 2")

	// Cross-file Option field via SalesHeaderL.Status.
	at = hoverNthIndex(t, text, "SalesHeaderL.Status", 0) + len("SalesHeaderL.")
	hoverCheckField(t, srv, uri, text, enc, hoverPosAt(text, enc, at+2), at, at+6, "Option",
		"**table field** · `Table 36 \"Sales Header\"`\n\n- Field ID: 3", "  - `0 = Open`", "  - `1 = Released`", "  - `2 = Closed`")

	// Rec."No." member field (own table through implicit record).
	at = hoverNthIndex(t, text, `Rec."No."`, 0) + len("Rec.")
	hoverCheckField(t, srv, uri, text, enc, hoverPosAt(text, enc, at+2), at, at+5, "Code[20]",
		"**table field** · `Table 50125 \"Hover Item\"`\n\n- Field ID: 1")
}

// Field metadata is separated from the context line by exactly one blank line,
// also when the Field ID is absent and only other bullets are present.
func TestHoverFieldMetadataSpacing(t *testing.T) {
	withMeta := &semantic.Symbol{
		Name: "Amount", Lower: "amount", Kind: semantic.SymField,
		Type: semantic.Type{BaseType: "Decimal", Field: &objectfile.TableField{
			BaseType:   "Decimal",
			FieldClass: "FlowField",
			TableRelation: &objectfile.TableRelation{
				Raw: `18."No."`, Valid: true, TargetTableID: 18, TargetFieldName: "No.",
			},
		}},
	}
	got := hoverFormatField(nil, withMeta)
	want := "**table field**\n\n- FieldClass: FlowField\n- TableRelation: Table 18.\"No.\""
	if !strings.Contains(got, want) {
		t.Fatalf("field without Field ID: value missing %q\nvalue:\n%s", want, got)
	}
	if strings.Contains(got, "Field ID") || strings.Contains(got, "- Type:") {
		t.Fatalf("field without Field ID must not list Field ID or Type:\n%s", got)
	}

	plain := &semantic.Symbol{
		Name: "Note", Lower: "note", Kind: semantic.SymField,
		Type: semantic.Type{BaseType: "Text", Length: 50, Field: &objectfile.TableField{BaseType: "Text", Length: 50, FieldClass: "Normal"}},
	}
	got = hoverFormatField(nil, plain)
	if !strings.HasSuffix(got, "\n**table field**") {
		t.Fatalf("field without metadata must end at the context line:\n%s", got)
	}
	if strings.Contains(got, "\n\n- ") {
		t.Fatalf("field without metadata must not have a metadata list:\n%s", got)
	}
}

func TestHoverFlowFilterField(t *testing.T) {
	dir := hoverWriteWorkspace(t)
	srv := hoverNewServer(t, dir, PositionEncodingUTF16)
	text := hoverMainDocSrc
	uri := "file:///C:/work/hover-main.txt"
	srv.documents.Open(uri, "cal", 1, text)
	const enc = PositionEncodingUTF16

	// Shipment Date Filter is declared in Table 36 but unused in Main; open
	// Table 36 itself and hover the field declaration.
	uri36 := "file:///C:/work/t36.txt"
	srv.documents.Open(uri36, "cal", 1, hoverTable36Src)
	at := hoverNthIndex(t, hoverTable36Src, "Shipment Date Filter", 0)
	hoverCheckField(t, srv, uri36, hoverTable36Src, enc, hoverPosAt(hoverTable36Src, enc, at+3), at, at+len("Shipment Date Filter"), "Date",
		"\"Shipment Date Filter\" : Date", "**table field** · `Table 36 \"Sales Header\"`\n\n- Field ID: 5\n- FieldClass: FlowFilter")
	_ = text
}

func TestHoverOptionValues(t *testing.T) {
	dir := hoverWriteWorkspace(t)
	srv := hoverNewServer(t, dir, PositionEncodingUTF16)
	text := hoverMainDocSrc
	uri := "file:///C:/work/hover-main.txt"
	srv.documents.Open(uri, "cal", 1, text)
	const enc = PositionEncodingUTF16

	// Own field option value.
	at := hoverNthIndex(t, text, "Status := Status::Released;", 0) + len("Status := Status::")
	hv := hoverRequest(t, srv, uri, hoverPosAt(text, enc, at+2))
	hoverAssert(t, hv, text, enc, at, at+len("Released"),
		"**option value** · `Table 50125 \"Hover Item\"`", "Status::Released = 1", "\nOption values:\n", "- `0 = Open`", "- `1 = Released`", "- `2 = Closed`")
	hoverAssertOccurrences(t, hv, "Status::Released", 1)
	hoverAssertNoLegacyBullets(t, hv)

	// Cross-record option value: field name derived from token before ::.
	at = hoverNthIndex(t, text, "SalesHeaderL.Status::Released", 0) + len("SalesHeaderL.Status::")
	hv = hoverRequest(t, srv, uri, hoverPosAt(text, enc, at+2))
	hoverAssert(t, hv, text, enc, at, at+len("Released"),
		"**option value** · `Table 36 \"Sales Header\"`", "Status::Released = 1", "\nOption values:\n", "- `0 = Open`", "- `1 = Released`", "- `2 = Closed`")
	hoverAssertOccurrences(t, hv, "Status::Released", 1)
	hoverAssertNoLegacyBullets(t, hv)

	// Empty-leading option list: Open has ordinal 1.
	at = hoverNthIndex(t, text, `"Old Status"::Open`, 0) + len(`"Old Status"::`)
	hv = hoverRequest(t, srv, uri, hoverPosAt(text, enc, at+1))
	hoverAssert(t, hv, text, enc, at, at+len("Open"),
		"**option value** · `Table 50125 \"Hover Item\"`", `"Old Status"::Open = 1`, "- `0 = (empty)`", "- `1 = Open`", "- `2 = Released`")
	hoverAssertOccurrences(t, hv, `"Old Status"::Open`, 1)
	hoverAssertNoLegacyBullets(t, hv)
}

func TestHoverOptionVariables(t *testing.T) {
	const text = hoverOptionVarsSrc
	const uri = "file:///C:/work/hover-option-vars.txt"
	dir := hoverWriteWorkspace(t)
	for _, enc := range []PositionEncoding{PositionEncodingUTF16, PositionEncodingUTF8} {
		srv := hoverNewServer(t, dir, enc)
		srv.documents.Open(uri, "cal", 1, text)
		for _, tc := range []struct {
			name, header, label, details string
			uses                         int
		}{
			{"LastDocType", "LastDocType@1025 : Option", "**global var**", hoverLastDocTypeList, 2},
			{"LocalTypeL", "LocalTypeL@1001 : Option", "**local var** · `RunDoc`", hoverLastDocTypeList, 3},
			{"DocTypeP", "VAR DocTypeP@1000 : Option", "**VAR parameter** · `RunDoc`", hoverLastDocTypeList, 2},
			{"Result", "Result@1002 : Option", "**return value** · `RunDoc`", "- Option values:\n  - `0 = Pass`\n  - `1 = Fail`", 2},
			{"KindG", "KindG@1026 : Option", "**global var**", hoverKindGList, 2},
			{"CurrencyField", "CurrencyField@1031 : ARRAY [8] OF Option", "**global var**", "- Option values:\n  - `0 = LCY`\n  - `1 = FCY`", 1},
			{"Amounts", "Amounts@1032 : ARRAY [8] OF Decimal", "**global var**", "", 1},
			{"ConfirmG", "ConfirmG@1027 : TextConst", "**global var**", "TextConst entries:\n- `ENU`: Yes, no\n- `RUS`: Да, нет", 1},
			{"CodeG", "CodeG@1028 : Code[20]", "**global var**", "", 1},
			{"RecG", "RecG@1029 : Record 18 \"Customer\"", "**global var**", "", 1},
			{"BareG", "BareG@1030 : Option", "**global var**", "", 1},
			{"ExplicitG", "ExplicitG@1033 : Option", "**global var**", "- Option values:\n  - `0 = No`\n  - `1 = Yes`", 1},
		} {
			t.Run(string(enc)+"/"+tc.name, func(t *testing.T) {
				want := "```cal\n" + tc.header + "\n```\n" + tc.label
				if tc.details != "" {
					want += "\n\n" + tc.details
				}
				for n := 0; n < tc.uses; n++ {
					start := hoverNthIndex(t, text, tc.name, n)
					end := start + len(tc.name)
					check := func(offset int) {
						t.Helper()
						hv := hoverRequest(t, srv, uri, hoverPosAt(text, enc, offset))
						hoverAssert(t, hv, text, enc, start, end)
						if hv.Contents.Value != want {
							t.Fatalf("hover at byte %d = %q, want %q", offset, hv.Contents.Value, want)
						}
					}
					check(start + 1)
					if n > 0 {
						check(end)
					}
				}
			})
		}
	}
}

func TestHoverXMLportOptionAfterEvents(t *testing.T) {
	const text = `OBJECT XMLport 1600 Sales Invoice
{
  EVENTS
  {
  }
  CODE
  {
    VAR
      ProcessedDocType@1008 : 'Sale,Service';
    BEGIN
    END.
  }
}
`
	const uri = "file:///C:/work/x1600.txt"
	const enc = PositionEncodingUTF16
	srv := hoverNewServer(t, t.TempDir(), enc)
	srv.documents.Open(uri, "cal", 1, text)
	at := hoverNthIndex(t, text, "ProcessedDocType", 0)
	hoverCheckVar(t, srv, uri, text, enc, hoverPosAt(text, enc, at+1), at, at+len("ProcessedDocType"),
		"global var", " : Option", "ProcessedDocType@1008 : Option", "- Option values:\n  - `0 = Sale`\n  - `1 = Service`")
}

func TestHoverProcedures(t *testing.T) {
	dir := hoverWriteWorkspace(t)
	srv := hoverNewServer(t, dir, PositionEncodingUTF16)
	text := hoverMainDocSrc
	uri := "file:///C:/work/hover-main.txt"
	srv.documents.Open(uri, "cal", 1, text)
	const enc = PositionEncodingUTF16

	wantSig := `LOCAL PROCEDURE LocalHelper(VAR TargetP : Record 36 "Sales Header"; ItemNoP : Code[20]) : Boolean`

	// Own LOCAL PROCEDURE at declaration.
	at := hoverNthIndex(t, text, "LocalHelper@1(", 0)
	hv := hoverRequest(t, srv, uri, hoverPosAt(text, enc, at+3))
	hoverAssert(t, hv, text, enc, at, at+len("LocalHelper"),
		wantSig, "**local procedure** · `Table 50125 \"Hover Item\"`")
	hoverAssertNoLegacyBullets(t, hv)

	// Own LOCAL PROCEDURE at call site.
	at = hoverNthIndex(t, text, "RetL := LocalHelper(", 0) + len("RetL := ")
	hv = hoverRequest(t, srv, uri, hoverPosAt(text, enc, at+3))
	hoverAssert(t, hv, text, enc, at, at+len("LocalHelper"),
		wantSig, "**local procedure** · `Table 50125 \"Hover Item\"`")
	hoverAssertNoLegacyBullets(t, hv)

	// External Codeunit.Proc via codeunit variable.
	at = hoverNthIndex(t, text, "SalesPostL.Run(", 0) + len("SalesPostL.")
	hv = hoverRequest(t, srv, uri, hoverPosAt(text, enc, at+1))
	hoverAssert(t, hv, text, enc, at, at+len("Run"),
		`PROCEDURE Run(VAR SalesHeaderP : Record 36 "Sales Header") : Boolean`,
		"**procedure** · `Codeunit 80 \"Sales-Post\"`")
	hoverAssertNoLegacyBullets(t, hv)

	// External procedure via CODEUNIT::"Sales-Post".Run
	at = hoverNthIndex(t, text, `CODEUNIT::"Sales-Post".Run(`, 0) + len(`CODEUNIT::"Sales-Post".`)
	hv = hoverRequest(t, srv, uri, hoverPosAt(text, enc, at+1))
	hoverAssert(t, hv, text, enc, at, at+len("Run"),
		`PROCEDURE Run(VAR SalesHeaderP : Record 36 "Sales Header") : Boolean`,
		"**procedure** · `Codeunit 80 \"Sales-Post\"`")
	hoverAssertOccurrences(t, hv, "Codeunit 80", 1)
	hoverAssertNoLegacyBullets(t, hv)
}

func TestHoverBuiltinCallVsCollidingProcedure(t *testing.T) {
	src := `OBJECT Codeunit 10 Type Helper
{
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE Evaluate@3(VAR Variable@1000 : Variant;String@1001 : Text;Format@1002 : Text;CultureName@1003 : Text) : Boolean;
    BEGIN
      EXIT(TRUE);
    END;

    LOCAL PROCEDURE TryEvaluate@41();
    VAR
      EvaluatedTime@1008 : Time;
      MyVar@1009 : Variant;
    BEGIN
      IF NOT EVALUATE(EvaluatedTime, '12:00:00') THEN
        EXIT;
      IF Evaluate(MyVar, '12:00:00', '', '') THEN
        EXIT;
    END;

    BEGIN
    END.
  }
}
`
	srv := hoverNewServer(t, "", PositionEncodingUTF16)
	uri := "file:///C:/work/c10-hover.txt"
	srv.documents.Open(uri, "cal", 1, src)
	const enc = PositionEncodingUTF16

	// 2-arg EVALUATE is the system builtin, so hover must NOT show 4-param PROCEDURE Evaluate.
	at := hoverNthIndex(t, src, "EVALUATE(EvaluatedTime", 0)
	hoverAssertNil(t, hoverRequest(t, srv, uri, hoverPosAt(src, enc, at+2)), "2-arg builtin EVALUATE")

	// 4-arg Evaluate matches PROCEDURE Evaluate and shows its signature.
	at = hoverNthIndex(t, src, "Evaluate(MyVar", 0)
	hv := hoverRequest(t, srv, uri, hoverPosAt(src, enc, at+2))
	hoverAssert(t, hv, src, enc, at, at+len("Evaluate"),
		`PROCEDURE Evaluate(VAR Variable : Variant; String : Text; Format : Text; CultureName : Text) : Boolean`,
		"**procedure** · `Codeunit 10 \"Type Helper\"`")
}

func TestHoverObjectReferencesAndImplicitRecords(t *testing.T) {
	dir := hoverWriteWorkspace(t)
	srv := hoverNewServer(t, dir, PositionEncodingUTF16)
	text := hoverMainDocSrc
	uri := "file:///C:/work/hover-main.txt"
	srv.documents.Open(uri, "cal", 1, text)
	const enc = PositionEncodingUTF16

	// Rec / xRec implicit record.
	// Target table is already in the Record <id> "<name>" code line: no "Table 50125" repeat.
	at := hoverNthIndex(t, text, "Rec.\"No.\"", 0)
	hv := hoverRequest(t, srv, uri, hoverPosAt(text, enc, at+1))
	hoverAssert(t, hv, text, enc, at, at+3,
		"implicit record", "Rec : Record 50125 \"Hover Item\"", "\n**implicit record**")
	hoverAssertOccurrences(t, hv, "Table 50125", 0)
	hoverAssertOccurrences(t, hv, "**implicit record** · ", 0)
	hoverAssertOccurrences(t, hv, "Record 50125 \"Hover Item\"", 1)
	hoverAssertNoLegacyBullets(t, hv)

	at = hoverNthIndex(t, text, "xRec.Description", 0)
	hv = hoverRequest(t, srv, uri, hoverPosAt(text, enc, at+1))
	hoverAssert(t, hv, text, enc, at, at+4,
		"xRec : Record 50125 \"Hover Item\"", "\n**implicit record**")
	hoverAssertOccurrences(t, hv, "Table 50125", 0)
	hoverAssertOccurrences(t, hv, "**implicit record** · ", 0)
	hoverAssertNoLegacyBullets(t, hv)

	// Record 18 subtype number in a VAR declaration type.
	at = hoverNthIndex(t, text, "Record 18;", 0) + len("Record ")
	hv = hoverRequest(t, srv, uri, hoverPosAt(text, enc, at))
	hoverAssert(t, hv, text, enc, at, at+2,
		"object reference", "Record 18 \"Customer\"", "**object reference** · `Table 18 \"Customer\"`")
	hoverAssertOccurrences(t, hv, "Record 18 \"Customer\"", 1)
	hoverAssertNoLegacyBullets(t, hv)

	// Codeunit 80 subtype number in a VAR declaration type: canonical == display, no repeat.
	at = hoverNthIndex(t, text, "Codeunit 80;", 0) + len("Codeunit ")
	hv = hoverRequest(t, srv, uri, hoverPosAt(text, enc, at))
	hoverAssert(t, hv, text, enc, at, at+2,
		"object reference", "\n**object reference**", "Codeunit 80 \"Sales-Post\"")
	hoverAssertOccurrences(t, hv, "Codeunit 80 \"Sales-Post\"", 1)
	hoverAssertNoLegacyBullets(t, hv)

	// CODEUNIT::80 number token.
	at = hoverNthIndex(t, text, "CODEUNIT::80", 0) + len("CODEUNIT::")
	hv = hoverRequest(t, srv, uri, hoverPosAt(text, enc, at))
	hoverAssert(t, hv, text, enc, at, at+2,
		"object reference", "\n**object reference**", "Codeunit 80 \"Sales-Post\"")
	hoverAssertOccurrences(t, hv, "Codeunit 80 \"Sales-Post\"", 1)
	hoverAssertNoLegacyBullets(t, hv)

	// CODEUNIT::"Sales-Post" quoted name token (range includes quotes).
	at = hoverNthIndex(t, text, `"Sales-Post"`, 0)
	hv = hoverRequest(t, srv, uri, hoverPosAt(text, enc, at+2))
	hoverAssert(t, hv, text, enc, at, at+len(`"Sales-Post"`),
		"object reference", "\n**object reference**", "Codeunit 80 \"Sales-Post\"")
	hoverAssertOccurrences(t, hv, "Codeunit 80 \"Sales-Post\"", 1)
	hoverAssertNoLegacyBullets(t, hv)

	// OBJECT header: type word, id, and name of the current object.
	at = hoverNthIndex(t, text, "OBJECT Table 50125", 0) + len("OBJECT ")
	hv = hoverRequest(t, srv, uri, hoverPosAt(text, enc, at+2))
	hoverAssert(t, hv, text, enc, at, at+len("Table"),
		"object reference", "\n**object reference**", "Table 50125 \"Hover Item\"")
	hoverAssertOccurrences(t, hv, "Table 50125 \"Hover Item\"", 1)
	hoverAssertNoLegacyBullets(t, hv)

	at = hoverNthIndex(t, text, "OBJECT Table 50125", 0) + len("OBJECT Table ")
	hv = hoverRequest(t, srv, uri, hoverPosAt(text, enc, at+2))
	hoverAssert(t, hv, text, enc, at, at+5,
		"object reference", "\n**object reference**", "Table 50125 \"Hover Item\"")
	hoverAssertOccurrences(t, hv, "Table 50125 \"Hover Item\"", 1)

	at = hoverNthIndex(t, text, "Hover Item", 0)
	hv = hoverRequest(t, srv, uri, hoverPosAt(text, enc, at+2))
	hoverAssert(t, hv, text, enc, at, at+len("Hover Item"),
		"object reference", "\n**object reference**", "Table 50125 \"Hover Item\"")
	hoverAssertOccurrences(t, hv, "Table 50125 \"Hover Item\"", 1)
}

func TestHoverDataItemAndSourceTable(t *testing.T) {
	dir := hoverWriteWorkspace(t)
	srv := hoverNewServer(t, dir, PositionEncodingUTF16)
	const enc = PositionEncodingUTF16

	// DataItem usage and declaration in a Report.
	ruri := "file:///C:/work/hover-report.txt"
	srv.documents.Open(ruri, "cal", 1, hoverReportSrc)
	// The data item's target table is shown once as Record 18; the context names the current report.
	at := hoverNthIndex(t, hoverReportSrc, "CustomerLbl.\"No.\"", 0)
	hv := hoverRequest(t, srv, ruri, hoverPosAt(hoverReportSrc, enc, at+3))
	hoverAssert(t, hv, hoverReportSrc, enc, at, at+len("CustomerLbl"),
		"data item", "Record 18 \"Customer\"", "\n**data item** · `Report 50130 \"Hover Report\"`")
	hoverAssertOccurrences(t, hv, "Table 18", 0)
	hoverAssertOccurrences(t, hv, "Record 18 \"Customer\"", 1)
	hoverAssertNoLegacyBullets(t, hv)

	at = hoverNthIndex(t, hoverReportSrc, ";CustomerLbl ;", 0) + 1
	hv = hoverRequest(t, srv, ruri, hoverPosAt(hoverReportSrc, enc, at+3))
	hoverAssert(t, hv, hoverReportSrc, enc, at, at+len("CustomerLbl"),
		"data item", "Record 18 \"Customer\"", "**data item** · `Report 50130 \"Hover Report\"`")
	hoverAssertOccurrences(t, hv, "Table 18", 0)
	hoverAssertNoLegacyBullets(t, hv)

	// DataItemTable=Table18 digits: canonical == display, so no repeated object line.
	at = hoverNthIndex(t, hoverReportSrc, "DataItemTable=Table18", 0) + len("DataItemTable=Table")
	hv = hoverRequest(t, srv, ruri, hoverPosAt(hoverReportSrc, enc, at))
	hoverAssert(t, hv, hoverReportSrc, enc, at, at+2,
		"object reference", "\n**object reference**", "Table 18 \"Customer\"")
	hoverAssertOccurrences(t, hv, "Table 18 \"Customer\"", 1)
	hoverAssertNoLegacyBullets(t, hv)

	// SourceTable=36 property on a Page.
	puri := "file:///C:/work/hover-page.txt"
	srv.documents.Open(puri, "cal", 1, hoverPageSrc)
	at = hoverNthIndex(t, hoverPageSrc, "SourceTable=36;", 0) + len("SourceTable=")
	hv = hoverRequest(t, srv, puri, hoverPosAt(hoverPageSrc, enc, at))
	hoverAssert(t, hv, hoverPageSrc, enc, at, at+2,
		"object reference", "\n**object reference**", "Table 36 \"Sales Header\"")
	hoverAssertOccurrences(t, hv, "Table 36 \"Sales Header\"", 1)
	hoverAssertNoLegacyBullets(t, hv)
}

// Rec on a Page with SourceTable=36 names the target table once and the page as context.
func TestHoverPageImplicitRecord(t *testing.T) {
	dir := hoverWriteWorkspace(t)
	srv := hoverNewServer(t, dir, PositionEncodingUTF16)
	const enc = PositionEncodingUTF16
	uri := "file:///C:/work/hover-page-rec.txt"
	srv.documents.Open(uri, "cal", 1, hoverPageRecSrc)

	at := hoverNthIndex(t, hoverPageRecSrc, `Rec."No."`, 0)
	hv := hoverRequest(t, srv, uri, hoverPosAt(hoverPageRecSrc, enc, at+1))
	hoverAssert(t, hv, hoverPageRecSrc, enc, at, at+3,
		"Rec : Record 36 \"Sales Header\"", "\n**implicit record** · `Page 50131 \"Hover Page\"`")
	hoverAssertOccurrences(t, hv, "Table 36", 0)
	hoverAssertOccurrences(t, hv, "Record 36 \"Sales Header\"", 1)
	hoverAssertNoLegacyBullets(t, hv)
}

const hoverTable81Src = `OBJECT Table 81 Gen. Journal Line
{
  PROPERTIES
  {
  }
  FIELDS
  {
    { 1   ;   ;Journal Template Name;Code10         }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`

const hoverPermsSrc = `OBJECT Codeunit 50171 Hover Perms
{
  PROPERTIES
  {
    Permissions=TableData 15=r,
                TableData 17=rimd,
                TableData "Customer"=rm,
                Codeunit 80=x;
  }
  CODE
  {
    BEGIN
    END.
  }
}
`

const hoverPermsLineSrc = `OBJECT Codeunit 50172 Hover Perms Line
{
  PROPERTIES
  {
    Permissions=TableData 15=r,TableData 17=rimd,TableData 99999=r;
  }
  CODE
  {
    BEGIN
    END.
  }
}
`

const hoverTriggerPropsSrc = `OBJECT Codeunit 50174 Hover Trigger
{
  PROPERTIES
  {
    OnRun=BEGIN
            MESSAGE('TableData 15=r');
            IF TableNo=81 THEN
              EXIT;
          END;

  }
  CODE
  {
    BEGIN
    END.
  }
}
`

const hoverPropCodeSrc = `OBJECT Codeunit 50173 Hover Prop Code
{
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE P@1();
    BEGIN
      TableNo := 81;
      IF TableNo=81 THEN
        EXIT;
    END;

    BEGIN
    END.
  }
}
`

const hoverPropCommentSrc = `OBJECT Codeunit 50175 Hover Prop Comment
{
  PROPERTIES
  {
    // TableNo=81;
    // TableData 15=r
  }
  CODE
  {
    BEGIN
    END.
  }
}
`

const hoverPropCaptionSrc = `OBJECT Codeunit 50176 Hover Prop Caption
{
  PROPERTIES
  {
    CaptionML=ENU=TableData 15=r,
                  RUS=TableData 17=rimd;
  }
  CODE
  {
    BEGIN
    END.
  }
}
`

const hoverPropPermsEndSrc = `OBJECT Codeunit 50177 Hover Prop Perms End
{
  PROPERTIES
  {
    Permissions=TableData 15=rimd;
                TableData 17=rimd;
  }
  CODE
  {
    BEGIN
    END.
  }
}
`

// hoverPropWorkspace adds Table 15, Table 17, Table 81, and Page 21 to the
// shared hover workspace so property references resolve concrete object names.
func hoverPropWorkspace(t *testing.T) string {
	t.Helper()
	dir := hoverWriteWorkspace(t)
	extras := map[string]string{
		"t15.txt": "OBJECT Table 15 G/L Account\n{\n  PROPERTIES\n  {\n  }\n  CODE\n  {\n    BEGIN\n    END.\n  }\n}\n",
		"t17.txt": "OBJECT Table 17 G/L Entry\n{\n  PROPERTIES\n  {\n  }\n  CODE\n  {\n    BEGIN\n    END.\n  }\n}\n",
		"t81.txt": hoverTable81Src,
		"p21.txt": "OBJECT Page 21 Customer Card\n{\n  PROPERTIES\n  {\n  }\n  CODE\n  {\n    BEGIN\n    END.\n  }\n}\n",
	}
	for name, content := range extras {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	return dir
}

// hoverPropCodeunit wraps PROPERTIES lines into a minimal Codeunit 50170 object.
func hoverPropCodeunit(props string) string {
	return "OBJECT Codeunit 50170 Hover Props\n{\n  PROPERTIES\n  {\n" + props + "\n  }\n  CODE\n  {\n    BEGIN\n    END.\n  }\n}\n"
}

// hoverAssertExact checks the hover range and the full Markdown value.
func hoverAssertExact(t *testing.T, hv *Hover, text string, enc PositionEncoding, start, end int, want string) {
	t.Helper()
	hoverAssert(t, hv, text, enc, start, end)
	if hv.Contents.Value != want {
		t.Fatalf("hover value = %q, want %q", hv.Contents.Value, want)
	}
}

// hoverAssertAtMarker checks the token [marker+rel, marker+rel+n) with the exact
// value. The cursor sits inside the token (one byte in) when it is longer than one byte.
func hoverAssertAtMarker(t *testing.T, srv *Server, uri, text string, enc PositionEncoding, marker string, rel, n int, want string) {
	t.Helper()
	at := hoverNthIndex(t, text, marker, 0) + rel
	cursor := at
	if n > 1 {
		cursor++
	}
	hoverAssertExact(t, hoverRequest(t, srv, uri, hoverPosAt(text, enc, cursor)), text, enc, at, at+n, want)
}

func hoverObjRefValue(disp string) string {
	return "```cal\n" + disp + "\n```\n**object reference**"
}

func hoverPermValue(disp, rights string) string {
	return "```cal\n" + disp + "\n```\n**object reference** · permissions `" + rights + "`"
}

func TestHoverPropertyTableRefs(t *testing.T) {
	dir := hoverPropWorkspace(t)
	srv := hoverNewServer(t, dir, PositionEncodingUTF16)
	const enc = PositionEncodingUTF16
	want := hoverObjRefValue(`Table 81 "Gen. Journal Line"`)

	text := hoverPropCodeunit("    TableNo=81;")
	uri := "file:///C:/work/hover-prop-tableno.txt"
	srv.documents.Open(uri, "cal", 1, text)
	hoverAssertAtMarker(t, srv, uri, text, enc, "TableNo=81;", 0, len("TableNo"), want)
	hoverAssertAtMarker(t, srv, uri, text, enc, "TableNo=81;", 8, 2, want)

	text = hoverPropCodeunit("    TableNo=Table81;")
	uri = "file:///C:/work/hover-prop-tableno-prefix.txt"
	srv.documents.Open(uri, "cal", 1, text)
	hoverAssertAtMarker(t, srv, uri, text, enc, "TableNo=Table81;", 0, len("TableNo"), want)
	hoverAssertAtMarker(t, srv, uri, text, enc, "TableNo=Table81;", 8, len("Table"), want)
	hoverAssertAtMarker(t, srv, uri, text, enc, "TableNo=Table81;", 13, 2, want)
}

func TestHoverPropertyPermissionsMultiline(t *testing.T) {
	dir := hoverPropWorkspace(t)
	srv := hoverNewServer(t, dir, PositionEncodingUTF16)
	const enc = PositionEncodingUTF16
	text := hoverPermsSrc
	uri := "file:///C:/work/hover-prop-perms.txt"
	srv.documents.Open(uri, "cal", 1, text)

	check := func(marker string, rel, n int, want string) {
		t.Helper()
		hoverAssertAtMarker(t, srv, uri, text, enc, marker, rel, n, want)
	}
	check("TableData 15=r,", 0, len("TableData"), hoverPermValue(`Table 15 "G/L Account"`, "r"))
	check("TableData 15=r,", 10, 2, hoverPermValue(`Table 15 "G/L Account"`, "r"))
	check("TableData 17=rimd,", 0, len("TableData"), hoverPermValue(`Table 17 "G/L Entry"`, "rimd"))
	check("TableData 17=rimd,", 10, 2, hoverPermValue(`Table 17 "G/L Entry"`, "rimd"))
	check(`TableData "Customer"=rm,`, 0, len("TableData"), hoverPermValue(`Table 18 "Customer"`, "rm"))
	check(`TableData "Customer"=rm,`, 10, len(`"Customer"`), hoverPermValue(`Table 18 "Customer"`, "rm"))
	check("Codeunit 80=x;", 0, len("Codeunit"), hoverPermValue(`Codeunit 80 "Sales-Post"`, "x"))
	check("Codeunit 80=x;", 9, 2, hoverPermValue(`Codeunit 80 "Sales-Post"`, "x"))

	// The Permissions word and the rights after '=' are not hover targets.
	hoverAssertNil(t, hoverRequest(t, srv, uri, hoverPosAt(text, enc, hoverNthIndex(t, text, "Permissions=", 0)+3)), "Permissions word")
	hoverAssertNil(t, hoverRequest(t, srv, uri, hoverPosAt(text, enc, hoverNthIndex(t, text, "=rimd,", 0)+2)), "rights rimd")
}

func TestHoverPropertyPermissionsSingleLine(t *testing.T) {
	dir := hoverPropWorkspace(t)
	srv := hoverNewServer(t, dir, PositionEncodingUTF16)
	const enc = PositionEncodingUTF16
	text := hoverPermsLineSrc
	uri := "file:///C:/work/hover-prop-perms-line.txt"
	srv.documents.Open(uri, "cal", 1, text)

	check := func(marker string, rel, n int, want string) {
		t.Helper()
		hoverAssertAtMarker(t, srv, uri, text, enc, marker, rel, n, want)
	}
	check("TableData 15=r,", 0, len("TableData"), hoverPermValue(`Table 15 "G/L Account"`, "r"))
	check("TableData 15=r,", 10, 2, hoverPermValue(`Table 15 "G/L Account"`, "r"))
	check("TableData 17=rimd,", 0, len("TableData"), hoverPermValue(`Table 17 "G/L Entry"`, "rimd"))
	check("TableData 17=rimd,", 10, 2, hoverPermValue(`Table 17 "G/L Entry"`, "rimd"))
	// Unknown ID: the reference is still shown without a name.
	check("TableData 99999=r;", 0, len("TableData"), hoverPermValue("Table 99999", "r"))
	check("TableData 99999=r;", 10, len("99999"), hoverPermValue("Table 99999", "r"))
}

func TestHoverPropertyPageAndRunObjectRefs(t *testing.T) {
	dir := hoverPropWorkspace(t)
	srv := hoverNewServer(t, dir, PositionEncodingUTF16)
	const enc = PositionEncodingUTF16

	text := hoverPropCodeunit("    LookupPageID=Page21;\n" +
		"    CardPageID=21;\n" +
		"    DrillDownPageID=\"Customer Card\";\n" +
		"    PagePartID=Page 42;")
	uri := "file:///C:/work/hover-prop-pages.txt"
	srv.documents.Open(uri, "cal", 1, text)
	check := func(marker string, rel, n int, want string) {
		t.Helper()
		hoverAssertAtMarker(t, srv, uri, text, enc, marker, rel, n, want)
	}
	check("LookupPageID=Page21;", 0, len("LookupPageID"), hoverObjRefValue(`Page 21 "Customer Card"`))
	check("LookupPageID=Page21;", 13, len("Page"), hoverObjRefValue(`Page 21 "Customer Card"`))
	check("LookupPageID=Page21;", 17, 2, hoverObjRefValue(`Page 21 "Customer Card"`))
	check("CardPageID=21;", 0, len("CardPageID"), hoverObjRefValue(`Page 21 "Customer Card"`))
	check("CardPageID=21;", 11, 2, hoverObjRefValue(`Page 21 "Customer Card"`))
	check(`DrillDownPageID="Customer Card";`, 0, len("DrillDownPageID"), hoverObjRefValue(`Page 21 "Customer Card"`))
	check(`DrillDownPageID="Customer Card";`, 16, len(`"Customer Card"`), hoverObjRefValue(`Page 21 "Customer Card"`))
	check("PagePartID=Page 42;", 0, len("PagePartID"), hoverObjRefValue("Page 42"))
	check("PagePartID=Page 42;", 11, len("Page"), hoverObjRefValue("Page 42"))
	check("PagePartID=Page 42;", 16, 2, hoverObjRefValue("Page 42"))

	text = hoverPropCodeunit("    RunObject=Codeunit 80;")
	uri = "file:///C:/work/hover-prop-runobject.txt"
	srv.documents.Open(uri, "cal", 1, text)
	check = func(marker string, rel, n int, want string) {
		t.Helper()
		hoverAssertAtMarker(t, srv, uri, text, enc, marker, rel, n, want)
	}
	check("RunObject=Codeunit 80;", 0, len("RunObject"), hoverObjRefValue(`Codeunit 80 "Sales-Post"`))
	check("RunObject=Codeunit 80;", 10, len("Codeunit"), hoverObjRefValue(`Codeunit 80 "Sales-Post"`))
	check("RunObject=Codeunit 80;", 19, 2, hoverObjRefValue(`Codeunit 80 "Sales-Post"`))

	text = hoverPropCodeunit("    RunObject=Page 42;")
	uri = "file:///C:/work/hover-prop-runobject-page.txt"
	srv.documents.Open(uri, "cal", 1, text)
	check("RunObject=Page 42;", 10, len("Page"), hoverObjRefValue("Page 42"))
	check("RunObject=Page 42;", 15, 2, hoverObjRefValue("Page 42"))
}

func TestHoverPropertyNegativeCases(t *testing.T) {
	dir := hoverPropWorkspace(t)
	srv := hoverNewServer(t, dir, PositionEncodingUTF16)
	const enc = PositionEncodingUTF16

	// The trigger fixture must really contain an embedded trigger, or the
	// trigger cases below would prove nothing.
	if obj, err := objectfile.Parse([]byte(hoverTriggerPropsSrc)); err != nil || obj == nil || len(obj.Triggers) == 0 {
		t.Fatalf("trigger fixture has no embedded trigger: err=%v", err)
	}

	type probe struct {
		marker string
		rel    int
	}
	cases := []struct {
		name, uri, text string
		probes          []probe
	}{
		{"CODE section", "file:///C:/work/hover-prop-code.txt", hoverPropCodeSrc, []probe{
			{"TableNo := 81", 11}, {"TableNo := 81", 3}, {"IF TableNo=81", 3}, {"IF TableNo=81", 11},
		}},
		{"line comment", "file:///C:/work/hover-prop-comment.txt", hoverPropCommentSrc, []probe{
			{"TableNo=81;", 8}, {"TableData 15=r", 10},
		}},
		{"CaptionML continuation", "file:///C:/work/hover-prop-caption.txt", hoverPropCaptionSrc, []probe{
			{"CaptionML", 2}, {"TableData 15=r,", 10}, {"TableData 17=rimd;", 10},
		}},
		{"embedded trigger", "file:///C:/work/hover-prop-trigger.txt", hoverTriggerPropsSrc, []probe{
			{"15=r", 0}, {"TableNo=81", 8},
		}},
		{"Permissions word and rights", "file:///C:/work/hover-prop-perms-end.txt", hoverPropPermsEndSrc, []probe{
			{"Permissions=TableData", 4}, {"rimd;", 0}, {"TableData 17=rimd;", 10},
		}},
		{"prefix of another identifier", "file:///C:/work/hover-prop-prefix.txt", hoverPropCodeunit("    MyTableNo=81;"), []probe{
			{"MyTableNo=81;", 10}, {"MyTableNo=81;", 2},
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv.documents.Open(tc.uri, "cal", 1, tc.text)
			for _, p := range tc.probes {
				at := hoverNthIndex(t, tc.text, p.marker, 0) + p.rel
				hoverAssertNil(t, hoverRequest(t, srv, tc.uri, hoverPosAt(tc.text, enc, at)), tc.name+" at "+p.marker)
			}
		})
	}
}

func TestHoverEncodingsCyrillicAndBOM(t *testing.T) {
	text := hoverEncodingSrc
	line := 9 // "      MsgL := 'Привет'; ConfirmMsg := MsgL;"
	// Byte offset of the second ConfirmMsg on that line.
	lineStart := hoverNthIndex(t, text, "MsgL :=", 0)
	// find start of the BEGIN body line containing both statements
	bodyAt := hoverNthIndex(t, text, "MsgL := 'Привет';", 0)
	_ = lineStart
	at := bodyAt + len("MsgL := 'Привет'; ")
	if got := text[at : at+len("ConfirmMsg")]; got != "ConfirmMsg" {
		t.Fatalf("fixture token at %d = %q, want ConfirmMsg", at, got)
	}

	cases := []struct {
		name string
		enc  PositionEncoding
		text string
		want Range
	}{
		{"utf16", PositionEncodingUTF16, text, Range{
			Start: Position{Line: line, Character: 24},
			End:   Position{Line: line, Character: 34},
		}},
		{"utf8", PositionEncodingUTF8, text, Range{
			Start: Position{Line: line, Character: 30},
			End:   Position{Line: line, Character: 40},
		}},
		{"utf16 with BOM", PositionEncodingUTF16, "\ufeff" + text, Range{
			Start: Position{Line: line, Character: 24},
			End:   Position{Line: line, Character: 34},
		}},
		{"utf8 with BOM", PositionEncodingUTF8, "\ufeff" + text, Range{
			Start: Position{Line: line, Character: 30},
			End:   Position{Line: line, Character: 40},
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := hoverNewServer(t, "", tc.enc)
			uri := "file:///C:/work/hover-encoding.txt"
			srv.documents.Open(uri, "cal", 1, tc.text)
			// Byte offset in the (possibly BOM-prefixed) text.
			off := at
			if strings.HasPrefix(tc.text, "\ufeff") {
				off += len("\ufeff")
			}
			pos := hoverPosAt(tc.text, tc.enc, off+2)
			if pos.Line != tc.want.Start.Line {
				t.Fatalf("computed cursor pos = %+v, want line %d", pos, tc.want.Start.Line)
			}
			hv := hoverRequest(t, srv, uri, pos)
			if hv == nil {
				t.Fatal("hover = nil")
			}
			if hv.Range == nil || *hv.Range != tc.want {
				t.Fatalf("range = %+v, want %+v\nvalue:\n%s", hv.Range, tc.want, hv.Contents.Value)
			}
			if hv.Contents.Kind != MarkupKindMarkdown {
				t.Fatalf("kind = %q", hv.Contents.Kind)
			}
			for _, w := range []string{"TextConst", "ENU", "RUS", "Да"} {
				if !strings.Contains(hv.Contents.Value, w) {
					t.Fatalf("value missing %q:\n%s", w, hv.Contents.Value)
				}
			}
		})
	}
}

func TestHoverNegativeCases(t *testing.T) {
	dir := hoverWriteWorkspace(t)
	srv := hoverNewServer(t, dir, PositionEncodingUTF16)
	text := hoverMainDocSrc
	uri := "file:///C:/work/hover-main.txt"
	srv.documents.Open(uri, "cal", 1, text)
	const enc = PositionEncodingUTF16

	cases := []struct {
		name    string
		byteOff int
	}{
		{"whitespace", hoverNthIndex(t, text, "      LocalCodeL := CustL", 0) + 2},
		{"line comment", hoverNthIndex(t, text, "// CustL", 0) + 4},
		{"block comment", hoverNthIndex(t, text, "BlockComment CustL", 0) + len("BlockComment ")},
		{"string literal", hoverNthIndex(t, text, "'LiteralText'", 0) + 3},
		{"IF keyword", hoverNthIndex(t, text, "IF LocalCodeL", 0) + 1},
		{"BEGIN keyword", hoverNthIndex(t, text, "BEGIN\n      Result :=", 0) + 2},
		{"END keyword", hoverNthIndex(t, text, "AmountL := 1;\n    END;", 0) + len("AmountL := 1;\n    ") + 1},
		{"unknown identifier", hoverNthIndex(t, text, "UnknownL :=", 0) + 3},
		{"builtin MESSAGE", hoverNthIndex(t, text, "MESSAGE('LiteralText')", 0) + 3},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			hv := hoverRequest(t, srv, uri, hoverPosAt(text, enc, tc.byteOff))
			hoverAssertNil(t, hv, tc.name)
		})
	}

	// Cursor at the exact end boundary of a token still resolves.
	at := hoverNthIndex(t, text, "LocalCodeL :=", 0)
	endPos := hoverPosAt(text, enc, at+len("LocalCodeL"))
	hoverAssert(t, hoverRequest(t, srv, uri, endPos), text, enc, at, at+10,
		"global var", "Code[20]")

	// Unopened document URI: nil, no error.
	hv := hoverRequest(t, srv, "file:///C:/work/never-opened.txt", Position{Line: 0, Character: 0})
	hoverAssertNil(t, hv, "unopened document")

	// Unparseable document: nil, no error.
	badURI := "file:///C:/work/broken.txt"
	srv.documents.Open(badURI, "cal", 1, "this is not an object {{{")
	hv = hoverRequest(t, srv, badURI, Position{Line: 0, Character: 3})
	hoverAssertNil(t, hv, "unparseable document")

	// Invalid JSON params: CodeInvalidParams.
	_, err := srv.handleHover(context.Background(), json.RawMessage(`{bad json`))
	if err == nil {
		t.Fatal("handleHover with invalid JSON: error = nil, want CodeInvalidParams")
	}
	re, ok := err.(*ResponseError)
	if !ok || re.Code != CodeInvalidParams {
		t.Fatalf("handleHover invalid JSON error = %v, want ResponseError %d", err, CodeInvalidParams)
	}
}

func TestHoverEndToEndServe(t *testing.T) {
	c := startServer(t, func(s *Server) {
		s.registerHover()
		s.SetDebounce(0)
	})
	initializeServer(t, c, []string{"utf-16"}, "", nil)
	uri := "file:///C:/work/hover-e2e.txt"
	c.notify("textDocument/didOpen", DidOpenTextDocumentParams{
		TextDocument: TextDocumentItem{URI: uri, LanguageID: "cal", Version: 1, Text: hoverMainDocSrc},
	})
	_ = waitPublishForURI(t, c, uri)

	at := hoverNthIndex(t, hoverMainDocSrc, "LocalCodeL :=", 0)
	pos := hoverPosAt(hoverMainDocSrc, PositionEncodingUTF16, at+3)
	c.request(10, "textDocument/hover", map[string]any{
		"textDocument": map[string]any{"uri": uri},
		"position":     map[string]any{"line": pos.Line, "character": pos.Character},
	})
	m := hoverRecvByID(t, c, "10")
	if m.Error != nil {
		t.Fatalf("hover response error: %+v", m.Error)
	}
	var hv Hover
	if err := json.Unmarshal(m.Result, &hv); err != nil {
		t.Fatalf("decode hover result: %v (raw %s)", err, m.Result)
	}
	hoverAssert(t, &hv, hoverMainDocSrc, PositionEncodingUTF16, at, at+len("LocalCodeL"),
		"global var", "Code[20]", "LocalCodeL@1006")

	// Invalid params over the wire -> CodeInvalidParams.
	c.request(11, "textDocument/hover", "not-an-object")
	expectError(t, hoverRecvByID(t, c, "11"), CodeInvalidParams)

	c.shutdown(12)
	c.notify("exit", nil)
	if code := c.waitExit(); code != 0 {
		t.Fatalf("server exit code = %d, want 0", code)
	}
}

const hoverTableKeysSrc = `OBJECT Table 50140 Key Fields
{
  PROPERTIES
  {
  }
  FIELDS
  {
    { 1   ;   ;No.                  ;Code20         }
    { 2   ;   ;Description          ;Text50         }
    { 3   ;   ;Status               ;Option         ;OptionString=Open,Released,Closed }
    { 4   ;   ;Sell-to Customer No. ;Code20         }
    { 5   ;   ;"Country/Region Code" ;Code10        ;TableRelation=44."Code" }
    { 6   ;   ;Код Товара           ;Code20         }
    { 7   ;   ;"A""B"               ;Text10         }
    { 8   ;   ;Balance              ;Decimal        ;FieldClass=FlowField }
  }
  KEYS
  {
    {    ;No.                              ;Clustered=Yes }
    {    ;Description,Status               ;Clustered=No }
    {    ;"Sell-to Customer No.",No.       ;Clustered=Yes }
    {    ;"Country/Region Code",
          "Код Товара"                     ;Clustered=No }
    {    ;"A""B",no.                       ;Clustered=No }
    {    ;Balance                          ;Clustered=No }
    {    ;Sell-to Customer No., Код Товара,Status }
    {    ;Missing Field                    ;Clustered=No }
    {    ;No.                              ;Enabled=No. }
    {    ;No.                              ;No.=Yes }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`

func TestHoverTableKeyFields(t *testing.T) {
	dir := hoverWriteWorkspace(t)
	srv := hoverNewServer(t, dir, PositionEncodingUTF16)
	const enc = PositionEncodingUTF16

	// Primary key field in hoverMainDocSrc.
	mainURI := "file:///C:/work/hover-main.txt"
	srv.documents.Open(mainURI, "cal", 1, hoverMainDocSrc)
	at := hoverNthIndex(t, hoverMainDocSrc, "{    ;No.", 0) + len("{    ;")
	hv := hoverRequest(t, srv, mainURI, hoverPosAt(hoverMainDocSrc, enc, at+1))
	hoverAssert(t, hv, hoverMainDocSrc, enc, at, at+len("No."))
	wantMain := "```cal\n\"No.\" : Code[20]\n```\n**table field** · `Table 50125 \"Hover Item\"`\n\n- Field ID: 1"
	if hv.Contents.Value != wantMain {
		t.Fatalf("primary key hover value:\n%s\nwant:\n%s", hv.Contents.Value, wantMain)
	}
	hoverAssertNoLegacyBullets(t, hv)

	uri := "file:///C:/work/hover-keys.txt"
	text := hoverTableKeysSrc
	srv.documents.Open(uri, "cal", 1, text)
	keys := hoverNthIndex(t, text, "  KEYS", 0)

	cases := []struct {
		label, prefix, field string
		cursor               int
		signature, metadata  string
	}{
		{"primary", ";", "No.", 2, `"No." : Code[20]`, "1"},
		{"first field", ";", "Description", 2, "Description : Text[50]", "2"},
		{"option", "Description,", "Status", 2, "Status : Option",
			"3\n- Option values:\n  - `0 = Open`\n  - `1 = Released`\n  - `2 = Closed`"},
		{"quoted", ";", `"Sell-to Customer No."`, 3, `"Sell-to Customer No." : Code[20]`, "4"},
		{"after quoted field", `"Sell-to Customer No.",`, "No.", 1, `"No." : Code[20]`, "1"},
		{"table relation", ";", `"Country/Region Code"`, 2, `"Country/Region Code" : Code[10]`,
			`5
- TableRelation: Table 44."Code"`},
		{"continuation", "          ", `"Код Товара"`, 1, `"Код Товара" : Code[20]`, "6"},
		{"escaped quote", ";", `"A""B"`, 2, `"A""B" : Text[10]`, "7"},
		{"case insensitive", `"A""B",`, "no.", 1, `"No." : Code[20]`, "1"},
		{"field class", ";", "Balance", 2, "Balance : Decimal", "8\n- FieldClass: FlowField"},
		{"internal space", ";", "Sell-to Customer No.", len("Sell-to"), `"Sell-to Customer No." : Code[20]`, "4"},
		{"after padding", ", ", "Код Товара", len("Код "), `"Код Товара" : Code[20]`, "6"},
		{"after Cyrillic", "Код Товара,", "Status", 0, "Status : Option",
			"3\n- Option values:\n  - `0 = Open`\n  - `1 = Released`\n  - `2 = Closed`"},
	}
	for _, tc := range cases {
		t.Run(tc.label, func(t *testing.T) {
			at := keys + hoverNthIndex(t, text[keys:], tc.prefix+tc.field, 0) + len(tc.prefix)
			hv := hoverRequest(t, srv, uri, hoverPosAt(text, enc, at+tc.cursor))
			hoverAssert(t, hv, text, enc, at, at+len(tc.field))
			want := "```cal\n" + tc.signature + "\n```\n**table field** · `Table 50140 \"Key Fields\"`\n\n- Field ID: " + tc.metadata
			if hv.Contents.Value != want {
				t.Fatalf("key field hover value:\n%s\nwant:\n%s", hv.Contents.Value, want)
			}
		})
	}
}

func TestHoverTableKeyFieldsEncodingsAndCRLF(t *testing.T) {
	base := hoverTableKeysSrc
	cases := []struct {
		name string
		enc  PositionEncoding
		text string
	}{
		{"utf16 lf", PositionEncodingUTF16, base},
		{"utf8 lf", PositionEncodingUTF8, base},
		{"utf16 crlf", PositionEncodingUTF16, strings.ReplaceAll(base, "\n", "\r\n")},
		{"utf8 crlf", PositionEncodingUTF8, strings.ReplaceAll(base, "\n", "\r\n")},
		{"utf16 bom", PositionEncodingUTF16, "\ufeff" + base},
		{"utf8 bom", PositionEncodingUTF8, "\ufeff" + base},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := hoverNewServer(t, "", tc.enc)
			uri := "file:///C:/work/hover-keys-enc.txt"
			srv.documents.Open(uri, "cal", 1, tc.text)
			at := hoverNthIndex(t, tc.text, `"Код Товара"`, 0)
			hv := hoverRequest(t, srv, uri, hoverPosAt(tc.text, tc.enc, at+1))
			hoverAssert(t, hv, tc.text, tc.enc, at, at+len(`"Код Товара"`),
				"```cal\n\"Код Товара\" : Code[20]\n```",
				"**table field** · `Table 50140 \"Key Fields\"`",
				"- Field ID: 6")
			hoverAssertNoLegacyBullets(t, hv)
		})
	}
}

func TestHoverTableKeyFieldsNegative(t *testing.T) {
	srv := hoverNewServer(t, "", PositionEncodingUTF16)
	const enc = PositionEncodingUTF16
	text := hoverTableKeysSrc
	uri := "file:///C:/work/hover-keys-neg.txt"
	srv.documents.Open(uri, "cal", 1, text)

	primaryLineStart := hoverNthIndex(t, text, "{    ;No.", 0)
	primaryLineEnd := primaryLineStart + strings.Index(text[primaryLineStart:], "\n")
	primaryLine := text[primaryLineStart:primaryLineEnd]
	noStart := primaryLineStart + strings.Index(primaryLine, "No.")
	semiBefore := primaryLineStart + strings.Index(primaryLine, ";")
	semiAfter := primaryLineStart + strings.Index(primaryLine, ";Clustered")
	clustered := primaryLineStart + strings.Index(primaryLine, "Clustered")
	yes := primaryLineStart + strings.Index(primaryLine, "Yes")

	cases := []struct {
		name string
		off  int
	}{
		{"separator before field", semiBefore},
		{"separator after field", semiAfter},
		{"padding after open brace", primaryLineStart + 2},
		{"padding after field", noStart + len("No.") + 1},
		{"field end boundary", noStart + len("No.")},
		{"KEYS header", hoverNthIndex(t, text, "  KEYS", 0) + 2},
		{"property name", clustered},
		{"property value", yes},
		{"comma between composite fields", hoverNthIndex(t, text, "Description,Status", 0) + len("Description")},
		{"unknown field", hoverNthIndex(t, text, "Missing Field", 0) + 2},
		{"property value matching field", hoverNthIndex(t, text, "Enabled=No.", 0) + len("Enabled=") + 1},
		{"property name matching field", hoverNthIndex(t, text, "No.=Yes", 0) + 1},
		{"continuation indentation", hoverNthIndex(t, text, `"Код Товара"`, 0) - 2},
		{"closing brace", hoverNthIndex(t, text, "Clustered=Yes }", 0) + len("Clustered=Yes ")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			hv := hoverRequest(t, srv, uri, hoverPosAt(text, enc, tc.off))
			hoverAssertNil(t, hv, tc.name)
		})
	}
}
