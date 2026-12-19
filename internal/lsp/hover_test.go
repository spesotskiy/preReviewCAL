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

func TestHoverVariablesParamsReturns(t *testing.T) {
	dir := hoverWriteWorkspace(t)
	srv := hoverNewServer(t, dir, PositionEncodingUTF16)
	text := hoverMainDocSrc
	uri := "file:///C:/work/hover-main.txt"
	srv.documents.Open(uri, "cal", 1, text)
	const enc = PositionEncodingUTF16

	// Global var at declaration: CustL@1002
	at := hoverNthIndex(t, text, "CustL@1002", 0)
	hoverAssert(t, hoverRequest(t, srv, uri, hoverPosAt(text, enc, at+2)), text, enc, at, at+5,
		"CustL@1002 : Record 18 \"Customer\"", "global var", "Kind: global var", "Type: Record 18 \"Customer\"")

	// Global var at usage (receiver), resolving Table 18 from the workspace.
	at = hoverNthIndex(t, text, ":= CustL.", 0) + len(":= ")
	hoverAssert(t, hoverRequest(t, srv, uri, hoverPosAt(text, enc, at+2)), text, enc, at, at+5,
		"global var", "Record 18 \"Customer\"", "CustL@1002")

	// Global var at usage (declared in the CODE VAR section).
	at = hoverNthIndex(t, text, "LocalCodeL :=", 0)
	hoverAssert(t, hoverRequest(t, srv, uri, hoverPosAt(text, enc, at+3)), text, enc, at, at+10,
		"LocalCodeL@1006 : Code[20]", "global var", "Type: Code[20]")

	// VAR parameter at usage inside LocalHelper.
	at = hoverNthIndex(t, text, "TargetP.Status", 0)
	hoverAssert(t, hoverRequest(t, srv, uri, hoverPosAt(text, enc, at+3)), text, enc, at, at+7,
		"VAR TargetP@1000 : Record 36 \"Sales Header\"", "VAR parameter")

	// Plain parameter (not VAR) at usage.
	at = hoverNthIndex(t, text, ":= ItemNoP;", 0) + len(":= ")
	hv := hoverRequest(t, srv, uri, hoverPosAt(text, enc, at+2))
	hoverAssert(t, hv, text, enc, at, at+7, "parameter", "ItemNoP@1001 : Code[20]")
	if strings.Contains(hv.Contents.Value, "VAR parameter") {
		t.Fatalf("plain parameter hover must not say VAR parameter:\n%s", hv.Contents.Value)
	}

	// Return value at declaration (header) and at usage.
	at = hoverNthIndex(t, text, " Result :", 0) + 1
	hoverAssert(t, hoverRequest(t, srv, uri, hoverPosAt(text, enc, at+2)), text, enc, at, at+6,
		"return value", "Result : Boolean")
	at = hoverNthIndex(t, text, "Result :=", 0)
	hoverAssert(t, hoverRequest(t, srv, uri, hoverPosAt(text, enc, at+2)), text, enc, at, at+6,
		"return value", "Boolean")

	// TEMPORARY local record var.
	at = hoverNthIndex(t, text, "TempCustL.", 0)
	hoverAssert(t, hoverRequest(t, srv, uri, hoverPosAt(text, enc, at+3)), text, enc, at, at+9,
		"local var", "TEMPORARY Record 18 \"Customer\"", "TempCustL@1008")

	// True procedure-local Code[20] var at usage.
	at = hoverNthIndex(t, text, "LocalTxtL := LocalCodeL;", 0)
	hoverAssert(t, hoverRequest(t, srv, uri, hoverPosAt(text, enc, at+3)), text, enc, at, at+len("LocalTxtL"),
		"local var", "LocalTxtL@1011 : Code[20]")

	// Decimal global var.
	at = hoverNthIndex(t, text, "AmountL :=", 0)
	hoverAssert(t, hoverRequest(t, srv, uri, hoverPosAt(text, enc, at+2)), text, enc, at, at+7,
		"global var", "Type: Decimal", "AmountL@1007")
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
	hoverAssert(t, hoverRequest(t, srv, uri, hoverPosAt(text, enc, at+3)), text, enc, at, at+10,
		"TextConst", "ENU", "Please confirm 'now'?", "RUS", "Подтвердить 'да'?")

	// At usage in MESSAGE(ConfirmMsg).
	at = hoverNthIndex(t, text, "MESSAGE(ConfirmMsg)", 0) + len("MESSAGE(")
	hoverAssert(t, hoverRequest(t, srv, uri, hoverPosAt(text, enc, at+3)), text, enc, at, at+10,
		"TextConst", "Please confirm 'now'?", "Подтвердить 'да'?")

	// Multiline TextConst declaration.
	at = hoverNthIndex(t, text, "MultiMsg@1010", 0)
	hoverAssert(t, hoverRequest(t, srv, uri, hoverPosAt(text, enc, at+3)), text, enc, at, at+8,
		"TextConst", "First line", "continued 'quoted' text", "RUS", "Продолжение строки")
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
	hoverAssert(t, hoverRequest(t, srv, uri, hoverPosAt(text, enc, at+2)), text, enc, at, at+6,
		"table field", "Table 50125 \"Hover Item\"", "Field ID: 3", "Type: Option",
		"0 = Open", "1 = Released", "2 = Closed")

	// Own-table field at unqualified usage.
	at = hoverNthIndex(t, text, "Status := Status::Released;", 0)
	hoverAssert(t, hoverRequest(t, srv, uri, hoverPosAt(text, enc, at+2)), text, enc, at, at+6,
		"table field", "Field ID: 3")

	// Empty-leading OptionString: 0 = (empty).
	at = hoverNthIndex(t, text, "Old Status        ;Option", 0)
	hoverAssert(t, hoverRequest(t, srv, uri, hoverPosAt(text, enc, at+2)), text, enc, at, at+10,
		"table field", "Field ID: 4", "0 = (empty)", "1 = Open", "2 = Released")

	// FlowField own field at usage.
	at = hoverNthIndex(t, text, "Balance := AmountL;", 0)
	hoverAssert(t, hoverRequest(t, srv, uri, hoverPosAt(text, enc, at+2)), text, enc, at, at+7,
		"table field", "Field ID: 5", "Type: Decimal", "FieldClass: FlowField")

	// Cross-file field via TEMPORARY record variable, quoted name (range includes quotes).
	at = hoverNthIndex(t, text, `TempCustL."No."`, 0) + len("TempCustL.")
	hoverAssert(t, hoverRequest(t, srv, uri, hoverPosAt(text, enc, at+2)), text, enc, at, at+5,
		"table field", "Table 18 \"Customer\"", "Field ID: 1", "Type: Code[20]")

	// Cross-file field with TableRelation.
	at = hoverNthIndex(t, text, `"Country/Region Code"`, 0)
	hoverAssert(t, hoverRequest(t, srv, uri, hoverPosAt(text, enc, at+3)), text, enc, at, at+len(`"Country/Region Code"`),
		"table field", "Type: Code[10]", "TableRelation: Table 44.\"Code\"")

	// WITH field.
	at = hoverNthIndex(t, text, "Name := LocalCodeL;", 0)
	hoverAssert(t, hoverRequest(t, srv, uri, hoverPosAt(text, enc, at+2)), text, enc, at, at+4,
		"table field", "Table 18 \"Customer\"", "Field ID: 2", "Type: Text[50]")

	// Cross-file Option field via SalesHeaderL.Status.
	at = hoverNthIndex(t, text, "SalesHeaderL.Status", 0) + len("SalesHeaderL.")
	hoverAssert(t, hoverRequest(t, srv, uri, hoverPosAt(text, enc, at+2)), text, enc, at, at+6,
		"table field", "Table 36 \"Sales Header\"", "Field ID: 3", "0 = Open", "1 = Released", "2 = Closed")

	// Rec."No." member field (own table through implicit record).
	at = hoverNthIndex(t, text, `Rec."No."`, 0) + len("Rec.")
	hoverAssert(t, hoverRequest(t, srv, uri, hoverPosAt(text, enc, at+2)), text, enc, at, at+5,
		"table field", "Table 50125 \"Hover Item\"", "Field ID: 1", "Type: Code[20]")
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
	hoverAssert(t, hoverRequest(t, srv, uri36, hoverPosAt(hoverTable36Src, enc, at+3)), hoverTable36Src, enc, at, at+len("Shipment Date Filter"),
		"table field", "Table 36 \"Sales Header\"", "Field ID: 5", "FieldClass: FlowFilter", "Type: Date")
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
	hoverAssert(t, hoverRequest(t, srv, uri, hoverPosAt(text, enc, at+2)), text, enc, at, at+len("Released"),
		"option value", "Status::Released = 1", "0 = Open", "1 = Released", "2 = Closed")

	// Cross-record option value: field name derived from token before ::.
	at = hoverNthIndex(t, text, "SalesHeaderL.Status::Released", 0) + len("SalesHeaderL.Status::")
	hoverAssert(t, hoverRequest(t, srv, uri, hoverPosAt(text, enc, at+2)), text, enc, at, at+len("Released"),
		"option value", "Status::Released = 1", "0 = Open", "1 = Released", "2 = Closed")

	// Empty-leading option list: Open has ordinal 1.
	at = hoverNthIndex(t, text, `"Old Status"::Open`, 0) + len(`"Old Status"::`)
	hoverAssert(t, hoverRequest(t, srv, uri, hoverPosAt(text, enc, at+1)), text, enc, at, at+len("Open"),
		"option value", `"Old Status"::Open = 1`, "0 = (empty)", "1 = Open", "2 = Released")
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
	hoverAssert(t, hoverRequest(t, srv, uri, hoverPosAt(text, enc, at+3)), text, enc, at, at+len("LocalHelper"),
		wantSig, "local procedure", "Table 50125 \"Hover Item\"")

	// Own LOCAL PROCEDURE at call site.
	at = hoverNthIndex(t, text, "RetL := LocalHelper(", 0) + len("RetL := ")
	hoverAssert(t, hoverRequest(t, srv, uri, hoverPosAt(text, enc, at+3)), text, enc, at, at+len("LocalHelper"),
		wantSig, "Return type: Boolean")

	// External Codeunit.Proc via codeunit variable.
	at = hoverNthIndex(t, text, "SalesPostL.Run(", 0) + len("SalesPostL.")
	hoverAssert(t, hoverRequest(t, srv, uri, hoverPosAt(text, enc, at+1)), text, enc, at, at+len("Run"),
		`PROCEDURE Run(VAR SalesHeaderP : Record 36 "Sales Header") : Boolean`,
		"Codeunit 80 \"Sales-Post\"", "Return type: Boolean")

	// External procedure via CODEUNIT::"Sales-Post".Run
	at = hoverNthIndex(t, text, `CODEUNIT::"Sales-Post".Run(`, 0) + len(`CODEUNIT::"Sales-Post".`)
	hoverAssert(t, hoverRequest(t, srv, uri, hoverPosAt(text, enc, at+1)), text, enc, at, at+len("Run"),
		`PROCEDURE Run(VAR SalesHeaderP : Record 36 "Sales Header") : Boolean`,
		"Codeunit 80 \"Sales-Post\"")
}

func TestHoverObjectReferencesAndImplicitRecords(t *testing.T) {
	dir := hoverWriteWorkspace(t)
	srv := hoverNewServer(t, dir, PositionEncodingUTF16)
	text := hoverMainDocSrc
	uri := "file:///C:/work/hover-main.txt"
	srv.documents.Open(uri, "cal", 1, text)
	const enc = PositionEncodingUTF16

	// Rec / xRec implicit record.
	at := hoverNthIndex(t, text, "Rec.\"No.\"", 0)
	hoverAssert(t, hoverRequest(t, srv, uri, hoverPosAt(text, enc, at+1)), text, enc, at, at+3,
		"implicit record", "Rec : Record 50125 \"Hover Item\"", "Table 50125 \"Hover Item\"")

	at = hoverNthIndex(t, text, "xRec.Description", 0)
	hoverAssert(t, hoverRequest(t, srv, uri, hoverPosAt(text, enc, at+1)), text, enc, at, at+4,
		"implicit record", "xRec : Record 50125 \"Hover Item\"")

	// Record 18 subtype number in a VAR declaration type.
	at = hoverNthIndex(t, text, "Record 18;", 0) + len("Record ")
	hoverAssert(t, hoverRequest(t, srv, uri, hoverPosAt(text, enc, at)), text, enc, at, at+2,
		"object reference", "Record 18 \"Customer\"", "Table 18 \"Customer\"")

	// Codeunit 80 subtype number in a VAR declaration type.
	at = hoverNthIndex(t, text, "Codeunit 80;", 0) + len("Codeunit ")
	hoverAssert(t, hoverRequest(t, srv, uri, hoverPosAt(text, enc, at)), text, enc, at, at+2,
		"object reference", "Codeunit 80 \"Sales-Post\"")

	// CODEUNIT::80 number token.
	at = hoverNthIndex(t, text, "CODEUNIT::80", 0) + len("CODEUNIT::")
	hoverAssert(t, hoverRequest(t, srv, uri, hoverPosAt(text, enc, at)), text, enc, at, at+2,
		"object reference", "Codeunit 80 \"Sales-Post\"")

	// CODEUNIT::"Sales-Post" quoted name token (range includes quotes).
	at = hoverNthIndex(t, text, `"Sales-Post"`, 0)
	hoverAssert(t, hoverRequest(t, srv, uri, hoverPosAt(text, enc, at+2)), text, enc, at, at+len(`"Sales-Post"`),
		"object reference", "Codeunit 80 \"Sales-Post\"")

	// OBJECT header: type word, id, and name of the current object.
	at = hoverNthIndex(t, text, "OBJECT Table 50125", 0) + len("OBJECT ")
	hoverAssert(t, hoverRequest(t, srv, uri, hoverPosAt(text, enc, at+2)), text, enc, at, at+len("Table"),
		"object reference", "Table 50125 \"Hover Item\"")

	at = hoverNthIndex(t, text, "OBJECT Table 50125", 0) + len("OBJECT Table ")
	hoverAssert(t, hoverRequest(t, srv, uri, hoverPosAt(text, enc, at+2)), text, enc, at, at+5,
		"object reference", "Table 50125 \"Hover Item\"")

	at = hoverNthIndex(t, text, "Hover Item", 0)
	hoverAssert(t, hoverRequest(t, srv, uri, hoverPosAt(text, enc, at+2)), text, enc, at, at+len("Hover Item"),
		"object reference", "Table 50125 \"Hover Item\"")
}

func TestHoverDataItemAndSourceTable(t *testing.T) {
	dir := hoverWriteWorkspace(t)
	srv := hoverNewServer(t, dir, PositionEncodingUTF16)
	const enc = PositionEncodingUTF16

	// DataItem usage and declaration in a Report.
	ruri := "file:///C:/work/hover-report.txt"
	srv.documents.Open(ruri, "cal", 1, hoverReportSrc)
	at := hoverNthIndex(t, hoverReportSrc, "CustomerLbl.\"No.\"", 0)
	hoverAssert(t, hoverRequest(t, srv, ruri, hoverPosAt(hoverReportSrc, enc, at+3)), hoverReportSrc, enc, at, at+len("CustomerLbl"),
		"data item", "Record 18 \"Customer\"", "Table 18 \"Customer\"")

	at = hoverNthIndex(t, hoverReportSrc, ";CustomerLbl ;", 0) + 1
	hoverAssert(t, hoverRequest(t, srv, ruri, hoverPosAt(hoverReportSrc, enc, at+3)), hoverReportSrc, enc, at, at+len("CustomerLbl"),
		"data item", "Record 18 \"Customer\"")

	// DataItemTable=Table18 digits.
	at = hoverNthIndex(t, hoverReportSrc, "DataItemTable=Table18", 0) + len("DataItemTable=Table")
	hoverAssert(t, hoverRequest(t, srv, ruri, hoverPosAt(hoverReportSrc, enc, at)), hoverReportSrc, enc, at, at+2,
		"object reference", "Table 18 \"Customer\"")

	// SourceTable=36 property on a Page.
	puri := "file:///C:/work/hover-page.txt"
	srv.documents.Open(puri, "cal", 1, hoverPageSrc)
	at = hoverNthIndex(t, hoverPageSrc, "SourceTable=36;", 0) + len("SourceTable=")
	hoverAssert(t, hoverRequest(t, srv, puri, hoverPosAt(hoverPageSrc, enc, at)), hoverPageSrc, enc, at, at+2,
		"object reference", "Table 36 \"Sales Header\"")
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
