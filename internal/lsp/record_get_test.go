package lsp

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"prereviewcal/internal/config"
)

const getTable = `OBJECT Table 37 Sales Line
{
  FIELDS
  {
    { 4 ; ;Line No. ;Integer }
    { 1 ; ;Document Type ;Option ;OptionString= ,Order,"Invoice, return",,Open }
    { 3 ; ;Document No. ;Code20 }
  }
  KEYS
  {
    { ;Document Type,Document No.,Line No. ;Clustered=Yes }
    { ;Line No. }
  }
  CODE
  {
    PROCEDURE Probe@1();
    VAR
      C@1 : Record 18;
    BEGIN
      GET(0,'Test',1);
    END;
  }
}
`

const getCaller = `OBJECT Codeunit 50120 GET hints
{
  CODE
  {
    VAR
      SalesLine@1 : Record 37;

    PROCEDURE Probe@1(Customer@2 : Record 18);
    VAR
      "Строка"@3 : TEMPORARY Record 37;
      RR@4 : RecordRef;
      Missing@5 : Record 50000;
      CU@6 : Codeunit 37;
    BEGIN
      SalesLine.GET(1,
        COPYSTR('тест, 😀', 1, 3), 10000);
    END;
  }
}
`

const getURI = "untitled:GET"
const getLabel = `GET("Document Type": Option, "Document No.": Code[20], "Line No.": Integer): Boolean`

func getHelpAt(t *testing.T, s *Server, pos Position) *SignatureHelp {
	t.Helper()
	raw, err := json.Marshal(TextDocumentPositionParams{TextDocument: TextDocumentIdentifier{URI: getURI}, Position: pos})
	if err != nil {
		t.Fatal(err)
	}
	v, err := s.handleSignatureHelp(context.Background(), raw)
	if err != nil {
		t.Fatal(err)
	}
	if v == nil {
		return nil
	}
	return v.(*SignatureHelp)
}

func TestRecordGetCompositeKey(t *testing.T) {
	st := inlayStore(t, map[string]string{"t37.txt": getTable})
	src := "\ufeff" + strings.ReplaceAll(getCaller, "\n", "\r\n")
	s := inlayServer(t, getURI, src, st)
	pos := inlayPos(t, src, "GET(", 0)
	hv := hoverRequest(t, s, getURI, pos)
	end := pos
	end.Character += 3
	if hv == nil || hv.Range == nil || *hv.Range != (Range{Start: pos, End: end}) || hv.Contents.Kind != MarkupKindMarkdown {
		t.Fatalf("hover: %+v", hv)
	}
	for _, part := range []string{`Table 37 "Sales Line"`, "Boolean", "| 1 | `Document Type` | `Option` | — |", "| 2 | `Document No.` | `Code` | 20 |", "| 3 | `Line No.` | `Integer` | — |"} {
		if !strings.Contains(hv.Contents.Value, part) {
			t.Fatalf("missing %q in %s", part, hv.Contents.Value)
		}
	}
	for i, arg := range []string{"1,\r\n", "COPYSTR(", "10000"} {
		help := getHelpAt(t, s, inlayPos(t, src, arg, 0))
		if help == nil || len(help.Signatures) != 1 || help.ActiveParameter != i {
			t.Fatalf("arg %d: %+v", i, help)
		}
		sig := help.Signatures[0]
		if sig.Label != getLabel || len(sig.Parameters) != 3 || sig.Parameters[0].Documentation != "(empty) (0) · Order (1) · Invoice, return (2) · (empty) (3) · Open (4)" {
			t.Fatalf("signature: %+v", sig)
		}
	}
	want := []InlayHint{
		inlayParamHint(inlayPos(t, src, "1,\r\n", 0), "Document Type:"),
		inlayParamHint(inlayPos(t, src, "COPYSTR(", 0), "Document No.:"),
		inlayParamHint(inlayPos(t, src, "10000", 0), "Line No.:"),
	}
	if got := inlayHints(t, s, getURI, inlayFullRange(src)); !reflect.DeepEqual(got, want) {
		t.Fatalf("labels: %+v want %+v", got, want)
	}
	if got := inlayHints(t, s, getURI, Range{Start: want[1].Position, End: want[1].Position}); !reflect.DeepEqual(got, want[1:2]) {
		t.Fatalf("range: %+v", got)
	}
	s.SetConfigLoader(func(string, string) (LoadedConfig, error) {
		return LoadedConfig{LSP: config.LSPConfig{HideGetInlayHints: true}}, nil
	})
	if got := inlayHints(t, s, getURI, inlayFullRange(src)); len(got) != 0 {
		t.Fatalf("hidden hints: %+v", got)
	}
	if hoverRequest(t, s, getURI, pos) == nil || getHelpAt(t, s, want[0].Position) == nil {
		t.Fatal("hiding labels hid hover or signature")
	}
}

func TestRecordGetContexts(t *testing.T) {
	st := inlayStore(t, map[string]string{"t18.txt": hoverTable18Src, "t37.txt": getTable})
	const custLabel = `GET("No.": Code[20]): Boolean`
	for _, tc := range []struct {
		name, base, call, label string
		active                  int
	}{
		{"empty", getCaller, "Customer.GET(|);", custLabel, 0},
		{"temporary", getCaller, `"Строка".get(1, |);`, getLabel, 1},
		{"unfinished", getCaller, "SalesLine.GET(|", getLabel, 0},
		{"unfinished second", getCaller, "SalesLine.GET(0, |", getLabel, 1},
		{"implicit", getTable, "GET(|);", getLabel, 0},
		{"Rec", getTable, "Rec.GET(|);", getLabel, 0},
		{"xRec", getTable, "xRec.GET(|);", getLabel, 0},
		{"unfinished WITH", getTable, "WITH C DO GET(|", custLabel, 0},
		{"with shadows implicit", getTable, "WITH C DO GET(|);", custLabel, 0},
		{"with block", getCaller, "WITH SalesLine DO BEGIN GET(1, 'X', |); END;", getLabel, 2},
		{"unknown with", getTable, "WITH Missing DO GET(|);", "", 0},
		{"recordref", getCaller, "RR.GET(|);", "", 0},
		{"unknown", getCaller, "Missing.GET(|);", "", 0},
		{"codeunit", getCaller, "CU.GET(|);", "", 0},
		{"outside", getCaller, "SalesLine.GET(1)|;", "", 0},
		{"comment", getCaller, "// SalesLine.GET(|);", "", 0},
		{"string", getCaller, "MESSAGE('SalesLine.GET(|)');", "MESSAGE(String: Text, [Value1, ...]: Any)", 0},
		{"nested", getCaller, "SalesLine.GET(COPYSTR('x', |));", "COPYSTR(String: Text, Position: Integer, [Length]: Integer): Text", 1},
		{"extra", getCaller, "Customer.GET(1, |);", "", 0},
		{"own procedure", strings.Replace(getTable, "    PROCEDURE Probe", "    PROCEDURE GET@9();\n    BEGIN\n    END;\n\n    PROCEDURE Probe", 1), "GET(|);", "GET()", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			i := strings.Index(tc.base, "    BEGIN\n      ") + len("    BEGIN\n      ")
			j := strings.Index(tc.base[i:], "\n    END;") + i
			src := tc.base[:i] + strings.Replace(tc.call, "|", "", 1) + tc.base[j:]
			s := inlayServer(t, getURI, src, st)
			h := getHelpAt(t, s, hoverPosAt(src, PositionEncodingUTF16, i+strings.Index(tc.call, "|")))
			if tc.label == "" {
				if h != nil {
					t.Fatalf("unexpected signature: %+v", h)
				}
				return
			}
			if h == nil || h.ActiveParameter != tc.active || len(h.Signatures) != 1 || h.Signatures[0].Label != tc.label {
				t.Fatalf("want %s arg %d, got %+v", tc.label, tc.active, h)
			}
		})
	}
}

func TestRecordGetQuotedFieldAndMissingKey(t *testing.T) {
	src := strings.NewReplacer("Document No.", `"Номер, заказа"`, "Code20", "Text50").Replace(getTable)
	s := inlayServer(t, getURI, src, nil)
	h := getHelpAt(t, s, inlayPosAfter(t, src, "GET(0,", 0))
	if h == nil || len(h.Signatures) != 1 || h.Signatures[0].Label != strings.Replace(getLabel, `"Document No.": Code[20]`, `"Номер, заказа": Text[50]`, 1) {
		t.Fatalf("quoted field: %+v", h)
	}
	for _, bad := range []string{strings.Replace(src, "KEYS", "OTHER", 1), strings.Replace(src, "Document Type,", "Missing,", 1)} {
		s := inlayServer(t, getURI, bad, nil)
		if h := getHelpAt(t, s, inlayPosAfter(t, bad, "GET(", 0)); h != nil {
			t.Fatalf("unresolved key: %+v", h)
		}
		if hv := hoverRequest(t, s, getURI, inlayPos(t, bad, "GET(", 0)); hv != nil {
			t.Fatalf("unexpected hover: %+v", hv)
		}
		if hints := inlayHints(t, s, getURI, inlayFullRange(bad)); len(hints) != 0 {
			t.Fatalf("unexpected hints: %+v", hints)
		}
	}
}

func TestRecordGetSetupInTrigger(t *testing.T) {
	const table = `OBJECT Table 98 General Ledger Setup
{
  FIELDS
  {
    { 1 ; ;Primary Key ;Code10 }
  }
  KEYS
  {
    { ;Primary Key ;Clustered=Yes }
  }
}
`
	const src = `OBJECT Codeunit 9 Trigger
{
  PROPERTIES
  {
    OnRun=VAR
            Setup@1 : Record 98;
          BEGIN
            Setup.GET();
          END;
  }
}
`
	s := inlayServer(t, getURI, src, inlayStore(t, map[string]string{"t98.txt": table}))
	h := getHelpAt(t, s, inlayPosAfter(t, src, "GET(", 0))
	if h == nil || len(h.Signatures) != 1 || h.Signatures[0].Label != `GET("Primary Key": Code[10]): Boolean` {
		t.Fatalf("setup: %+v", h)
	}
	if hints := inlayHints(t, s, getURI, inlayFullRange(src)); len(hints) != 0 {
		t.Fatalf("no supplied arguments: %+v", hints)
	}
}

func TestRecordGetProtocol(t *testing.T) {
	c := startServer(t, func(s *Server) { s.SetDebounce(0) })
	res := initializeServer(t, c, []string{"utf-8"}, "", nil)
	opt := res.Capabilities.SignatureHelpProvider
	if opt == nil || !reflect.DeepEqual(opt.TriggerCharacters, []string{"(", ","}) {
		t.Fatalf("capabilities: %+v", opt)
	}
	c.notify("textDocument/didOpen", DidOpenTextDocumentParams{TextDocument: TextDocumentItem{URI: getURI, LanguageID: "cal", Version: 1, Text: getTable}})
	waitPublishForURI(t, c, getURI)
	c.request(2, "textDocument/signatureHelp", TextDocumentPositionParams{TextDocument: TextDocumentIdentifier{URI: getURI}, Position: inlayPosAfter(t, getTable, "GET(0,", 0)})
	msg := hoverRecvByID(t, c, "2")
	var h SignatureHelp
	if err := json.Unmarshal(msg.Result, &h); err != nil || len(h.Signatures) != 1 || h.Signatures[0].Label != getLabel || h.ActiveParameter != 1 {
		t.Fatalf("signatureHelp: %s %v", msg.Result, msg.Error)
	}
	c.request(3, "textDocument/signatureHelp", "invalid params")
	expectError(t, hoverRecvByID(t, c, "3"), CodeInvalidParams)
	c.shutdown(4)
	c.notify("exit", nil)
	if code := c.waitExit(); code != 0 {
		t.Fatalf("exit: %d", code)
	}
}

const getRecordLinkTable = `OBJECT Table 50072 Record Link
{
  FIELDS
  {
    { 1 ; ;Link ID ;Integer }
    { 2 ; ;Record ID ;RecordID }
  }
  KEYS
  {
    { ;Link ID ;Clustered=Yes }
  }
}
`

// Each GET here takes a single RecordID argument (Record.GET(RecordID) overload).
const getRecordIDCaller = `OBJECT Codeunit 50122 GET RecordID
{
  CODE
  {
    VAR
      SalesLine@1 : Record 37;
      OtherLine@2 : Record 37;
      RR@3 : RecordRef;
      RecIDVar@4 : RecordID;
      RecIDArr@5 : ARRAY [10] OF RecordID;
      RecLink@6 : Record 50072;

    PROCEDURE Probe@1();
    BEGIN
      SalesLine.GET(OtherLine.RECORDID);
      SalesLine.GET(OtherLine.RECORDID());
      SalesLine.GET(RR.RECORDID);
      SalesLine.GET(RecIDVar);
      SalesLine.GET(RecIDArr[1]);
      SalesLine.GET(RecLink."Record ID");
      SalesLine.GET(GetRecID());
    END;

    LOCAL PROCEDURE GetRecID@2() : RecordID;
    BEGIN
    END;
  }
}
`

const getRecordIDMixed = `OBJECT Codeunit 50123 GET RecordID Mixed
{
  CODE
  {
    VAR
      SalesLine@1 : Record 37;
      OtherLine@2 : Record 37;

    PROCEDURE Probe@1();
    BEGIN
      SalesLine.GET(1, 'DOC', 10000);
      SalesLine.GET(OtherLine.RECORDID, 'DOC');
      SalesLine.GET(1);
    END;
  }
}
`

func TestRecordGetRecordIDOverloadHasNoPrimaryKeyHints(t *testing.T) {
	st := inlayStore(t, map[string]string{"t37.txt": getTable, "t50072.txt": getRecordLinkTable})
	s := inlayServer(t, getURI, getRecordIDCaller, st)
	if got := inlayHints(t, s, getURI, inlayFullRange(getRecordIDCaller)); len(got) != 0 {
		t.Fatalf("GET(RecordID) must not show primary-key name hints: %+v", got)
	}
}

func TestRecordGetRecordIDOverloadKeepsOtherHints(t *testing.T) {
	st := inlayStore(t, map[string]string{"t37.txt": getTable, "t50072.txt": getRecordLinkTable})
	src := getRecordIDMixed
	s := inlayServer(t, getURI, src, st)
	want := []InlayHint{
		inlayParamHint(inlayPos(t, src, "1, 'DOC'", 0), "Document Type:"),
		inlayParamHint(inlayPos(t, src, "'DOC', 10000", 0), "Document No.:"),
		inlayParamHint(inlayPos(t, src, "10000", 0), "Line No.:"),
		inlayParamHint(inlayPos(t, src, "OtherLine.RECORDID", 0), "Document Type:"),
		inlayParamHint(inlayPos(t, src, "'DOC');", 0), "Document No.:"),
		inlayParamHint(inlayPos(t, src, "1);", 0), "Document Type:"),
	}
	if got := inlayHints(t, s, getURI, inlayFullRange(src)); !reflect.DeepEqual(got, want) {
		t.Fatalf("hints: %+v want %+v", got, want)
	}
}
