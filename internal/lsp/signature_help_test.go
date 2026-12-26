package lsp

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"prereviewcal/internal/workspace"
)

const sigURI = "untitled:SignatureHelp"

const sigOwnerCaller = `Codeunit 50200 "Sig Caller"`

const sigSalesPostCodeunit = `OBJECT Codeunit 80 Sales-Post
{
  CODE
  {
    PROCEDURE PostLine@1(VAR SalesLine@1000 : Record 37;Qty@1001 : Decimal) Result@1003 : Boolean;
    BEGIN
    END;
  }
}
`

const sigSalesLineTable = `OBJECT Table 37 Sales Line
{
  FIELDS
  {
    { 1 ; ;Document Type ;Option ;OptionString= ,Order,Invoice }
    { 3 ; ;Document No. ;Code20 }
    { 4 ; ;Line No. ;Integer }
  }
  KEYS
  {
    { ;Document Type,Document No.,Line No. ;Clustered=Yes }
  }
  CODE
  {
    PROCEDURE CheckLine@1(Qty@1000 : Integer;VAR Total@1001 : Decimal) Result@1003 : Boolean;
    BEGIN
    END;
  }
}
`

// sigCallerSrc is a codeunit with own procedures and a Probe procedure whose
// body is replaced by a test case. The cursor marker is only in the body.
const sigCallerSrc = `OBJECT Codeunit 50200 Sig Caller
{
  CODE
  {
    VAR
      SalesLine@1 : Record 37;
      SalesPost@2 : Codeunit 80;
      RR@3 : RecordRef;
      Dlg@4 : Dialog;
      F@5 : File;
      Total@6 : Decimal;
      Txt@7 : Text[100];
      Qty@8 : Integer;

    PROCEDURE CalcTotal@1(Qty@1000 : Integer;VAR Total@1001 : Decimal) Result@1002 : Decimal;
    BEGIN
    END;

    PROCEDURE CalcQty@2(Qty@1000 : Integer;Price@1001 : Decimal) Result@1002 : Decimal;
    BEGIN
    END;

    PROCEDURE NoArgs@3();
    BEGIN
    END;

    LOCAL PROCEDURE Scale@4(Value@1000 : Decimal;Factor@1001 : Decimal) Result@1002 : Decimal;
    BEGIN
    END;

    PROCEDURE "My Proc"@5(Qty@1000 : Integer);
    BEGIN
    END;

    PROCEDURE ВычислитьСумму@6(Кол@1000 : Integer) Result@1002 : Decimal;
    BEGIN
    END;

    PROCEDURE UseTemp@8("Строка"@1000 : TEMPORARY Record 37;Count@1001 : Integer);
    BEGIN
    END;

    PROCEDURE UnnamedRet@9(Qty@1000 : Integer) : Decimal;
    BEGIN
    END;

    PROCEDURE Probe@7();
    BEGIN
      <<BODY>>
    END;
  }
}
`

func sigCaller(body string) string {
	return strings.Replace(sigCallerSrc, "<<BODY>>", body, 1)
}

const sigOnRunSrc = `OBJECT Codeunit 50201 Trigger Caller
{
  PROPERTIES
  {
    OnRun=VAR
            Qty@1000 : Integer;
          BEGIN
            <<BODY>>
          END;

  }
  CODE
  {
    PROCEDURE CalcQty@1(Qty@1000 : Integer;Price@1001 : Decimal) Result@1002 : Decimal;
    BEGIN
    END;
  }
}
`

const sigFieldTriggerSrc = `OBJECT Table 50203 Sig Field Trigger
{
  FIELDS
  {
    { 1 ; ;Code ;Code20 ;OnValidate=BEGIN
                                 <<BODY>>
                               END;
                                }
    { 2 ; ;Quantity ;Integer }
  }
  KEYS
  {
    { ;Code ;Clustered=Yes }
  }
  CODE
  {
    PROCEDURE CheckCode@1(Value@1000 : Code[20];Qty@1001 : Integer);
    BEGIN
    END;
  }
}
`

const sigSelfTableSrc = `OBJECT Table 50202 Sig Table
{
  FIELDS
  {
    { 1 ; ;Code ;Code20 }
    { 2 ; ;Quantity ;Integer }
  }
  KEYS
  {
    { ;Code ;Clustered=Yes }
  }
  CODE
  {
    PROCEDURE CheckCode@1(Value@1000 : Code[20];Qty@1001 : Integer);
    BEGIN
    END;

    PROCEDURE Probe@2();
    BEGIN
      <<BODY>>
    END;
  }
}
`

// sigHelpAt runs signatureHelp at the single '|' marker of src. The marker is
// removed from the document before it is opened.
func sigHelpAt(t *testing.T, st *workspace.Store, src string) *SignatureHelp {
	t.Helper()
	clean, off := getArgCursor(t, src)
	s := inlayServer(t, sigURI, clean, st)
	return sigHelpRequest(t, s, sigURI, hoverPosAt(clean, PositionEncodingUTF16, off))
}

func sigHelpRequest(t *testing.T, s *Server, uri string, pos Position) *SignatureHelp {
	t.Helper()
	raw, err := json.Marshal(TextDocumentPositionParams{TextDocument: TextDocumentIdentifier{URI: uri}, Position: pos})
	if err != nil {
		t.Fatal(err)
	}
	v, err := s.handleSignatureHelp(context.Background(), raw)
	if err != nil {
		t.Fatal(err)
	}
	h, _ := v.(*SignatureHelp)
	return h
}

func sigAssert(t *testing.T, h *SignatureHelp, label, doc string, params []string, active int) {
	t.Helper()
	if h == nil || len(h.Signatures) != 1 {
		t.Fatalf("signature help = %+v, want label %q", h, label)
	}
	sig := h.Signatures[0]
	if sig.Label != label || sig.Documentation != doc || h.ActiveParameter != active || h.ActiveSignature != 0 {
		t.Fatalf("got label %q doc %q active %d, want label %q doc %q active %d",
			sig.Label, sig.Documentation, h.ActiveParameter, label, doc, active)
	}
	got := make([]string, len(sig.Parameters))
	for i, p := range sig.Parameters {
		got[i] = p.Label
	}
	if len(got) == 0 && len(params) == 0 {
		return
	}
	if !reflect.DeepEqual(got, params) {
		t.Fatalf("parameters = %q, want %q", got, params)
	}
}

type sigCase struct {
	name   string
	src    string
	label  string
	doc    string
	params []string
	active int
}

func sigRunCases(t *testing.T, st *workspace.Store, cases []sigCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := sigHelpAt(t, st, tc.src)
			if tc.label == "" {
				if h != nil {
					t.Fatalf("unexpected signature: %+v", h)
				}
				return
			}
			sigAssert(t, h, tc.label, tc.doc, tc.params, tc.active)
		})
	}
}

func sigStore(t *testing.T) *workspace.Store {
	t.Helper()
	return inlayStore(t, map[string]string{"c80.txt": sigSalesPostCodeunit, "t37.txt": sigSalesLineTable})
}

func TestSignatureHelpOwnProcedures(t *testing.T) {
	const calcTotal = "CalcTotal(Qty: Integer, VAR Total: Decimal): Decimal"
	calcTotalParams := []string{"Qty: Integer", "VAR Total: Decimal"}
	const proc = sigOwnerCaller + " · procedure"
	const local = sigOwnerCaller + " · local procedure"
	sigRunCases(t, nil, []sigCase{
		{"first argument", sigCaller("CalcTotal(|1, Total);"), calcTotal, proc, calcTotalParams, 0},
		{"second argument", sigCaller("CalcTotal(1, |Total);"), calcTotal, proc, calcTotalParams, 1},
		{"cursor at end of argument", sigCaller("CalcTotal(1, Total|);"), calcTotal, proc, calcTotalParams, 1},
		{"unclosed call", sigCaller("CalcTotal(1, |\n    END;"), calcTotal, proc, calcTotalParams, 1},
		{"unclosed first argument", sigCaller("CalcTotal(|"), calcTotal, proc, calcTotalParams, 0},
		{"no parameters", sigCaller("NoArgs(|);"), "NoArgs()", proc, nil, 0},
		{"unnamed return type", sigCaller("UnnamedRet(|1);"), "UnnamedRet(Qty: Integer): Decimal", proc, []string{"Qty: Integer"}, 0},
		{"local procedure", sigCaller("Scale(|1, 2);"), "Scale(Value: Decimal, Factor: Decimal): Decimal", local, []string{"Value: Decimal", "Factor: Decimal"}, 0},
		{"quoted name", sigCaller(`"My Proc"(|1);`), `"My Proc"(Qty: Integer)`, proc, []string{"Qty: Integer"}, 0},
		{"cyrillic name after utf16 text", sigCaller("Txt := 'тест 😀'; ВычислитьСумму(|1);"), "ВычислитьСумму(Кол: Integer): Decimal", proc, []string{"Кол: Integer"}, 0},
		{"nested inner", sigCaller("CalcTotal(CalcQty(1, |2), Total);"), "CalcQty(Qty: Integer, Price: Decimal): Decimal", proc, []string{"Qty: Integer", "Price: Decimal"}, 1},
		{"nested outer", sigCaller("CalcTotal(CalcQty(1, 2), |Total);"), calcTotal, proc, calcTotalParams, 1},
		{"nested unknown inner", sigCaller("CalcTotal(Unknown(|), Total);"), "", "", nil, 0},
		{"unknown inner then outer", sigCaller("CalcTotal(Unknown(1), |Total);"), calcTotal, proc, calcTotalParams, 1},
		{"string comma", sigCaller("CalcTotal('a, b|', Total);"), calcTotal, proc, calcTotalParams, 0},
		{"string comma before cursor", sigCaller("CalcTotal('a, b', |Total);"), calcTotal, proc, calcTotalParams, 1},
		{"comment comma", sigCaller("CalcTotal({a, b} |1, Total);"), calcTotal, proc, calcTotalParams, 0},
		{"paren group comma", sigCaller("CalcTotal((1, |2), Total);"), calcTotal, proc, calcTotalParams, 0},
		{"bracket comma", sigCaller("CalcTotal(Txt[1, |2], Total);"), calcTotal, proc, calcTotalParams, 0},
	})
}

func TestSignatureHelpExternalProcedures(t *testing.T) {
	st := sigStore(t)
	sigRunCases(t, st, []sigCase{
		{
			"codeunit method", sigCaller("SalesPost.PostLine(|SalesLine, 1);"),
			`PostLine(VAR SalesLine: Record 37 "Sales Line", Qty: Decimal): Boolean`,
			`Codeunit 80 "Sales-Post" · procedure`,
			[]string{`VAR SalesLine: Record 37 "Sales Line"`, "Qty: Decimal"}, 0,
		},
		{
			"codeunit method second argument", sigCaller("SalesPost.PostLine(SalesLine, |1);"),
			`PostLine(VAR SalesLine: Record 37 "Sales Line", Qty: Decimal): Boolean`,
			`Codeunit 80 "Sales-Post" · procedure`,
			[]string{`VAR SalesLine: Record 37 "Sales Line"`, "Qty: Decimal"}, 1,
		},
		{
			"record method", sigCaller("SalesLine.CheckLine(|1, Total);"),
			"CheckLine(Qty: Integer, VAR Total: Decimal): Boolean",
			`Table 37 "Sales Line" · procedure`,
			[]string{"Qty: Integer", "VAR Total: Decimal"}, 0,
		},
		{
			"record method second argument", sigCaller("SalesLine.CheckLine(1, |Total);"),
			"CheckLine(Qty: Integer, VAR Total: Decimal): Boolean",
			`Table 37 "Sales Line" · procedure`,
			[]string{"Qty: Integer", "VAR Total: Decimal"}, 1,
		},
		{
			"WITH record method", sigCaller("WITH SalesLine DO CheckLine(1, |Total);"),
			"CheckLine(Qty: Integer, VAR Total: Decimal): Boolean",
			`Table 37 "Sales Line" · procedure`,
			[]string{"Qty: Integer", "VAR Total: Decimal"}, 1,
		},
		{
			"WITH block method", sigCaller("WITH SalesLine DO BEGIN CheckLine(|1, Total); END;"),
			"CheckLine(Qty: Integer, VAR Total: Decimal): Boolean",
			`Table 37 "Sales Line" · procedure`,
			[]string{"Qty: Integer", "VAR Total: Decimal"}, 0,
		},
		{"unknown receiver", sigCaller("Missing.CheckLine(|1, Total);"), "", "", nil, 0},
		{"unclosed external method", sigCaller("SalesLine.CheckLine(1, |"), "CheckLine(Qty: Integer, VAR Total: Decimal): Boolean", `Table 37 "Sales Line" · procedure`, []string{"Qty: Integer", "VAR Total: Decimal"}, 1},
	})
}

func TestSignatureHelpImplicitRecordAndTriggers(t *testing.T) {
	const checkCode = `CheckCode(Value: Code[20], Qty: Integer)`
	sigRunCases(t, nil, []sigCase{
		{
			"OnRun trigger", strings.Replace(sigOnRunSrc, "<<BODY>>", "CalcQty(|1, 2);", 1),
			"CalcQty(Qty: Integer, Price: Decimal): Decimal", `Codeunit 50201 "Trigger Caller" · procedure`,
			[]string{"Qty: Integer", "Price: Decimal"}, 0,
		},
		{
			"OnRun unclosed call", strings.Replace(sigOnRunSrc, "<<BODY>>", "CalcQty(1, |", 1),
			"CalcQty(Qty: Integer, Price: Decimal): Decimal", `Codeunit 50201 "Trigger Caller" · procedure`,
			[]string{"Qty: Integer", "Price: Decimal"}, 1,
		},
		{
			"OnValidate trigger", strings.Replace(sigFieldTriggerSrc, "<<BODY>>", "CheckCode(|Code, 1);", 1),
			checkCode, `Table 50203 "Sig Field Trigger" · procedure`,
			[]string{"Value: Code[20]", "Qty: Integer"}, 0,
		},
		{
			"OnValidate unclosed call", strings.Replace(sigFieldTriggerSrc, "<<BODY>>", "CheckCode(Code, |", 1),
			checkCode, `Table 50203 "Sig Field Trigger" · procedure`,
			[]string{"Value: Code[20]", "Qty: Integer"}, 1,
		},
		{
			"table own procedure", strings.Replace(sigSelfTableSrc, "<<BODY>>", "CheckCode(|Code, 1);", 1),
			checkCode, `Table 50202 "Sig Table" · procedure`,
			[]string{"Value: Code[20]", "Qty: Integer"}, 0,
		},
		{
			"table Rec qualified", strings.Replace(sigSelfTableSrc, "<<BODY>>", "Rec.CheckCode(|Code, 1);", 1),
			checkCode, `Table 50202 "Sig Table" · procedure`,
			[]string{"Value: Code[20]", "Qty: Integer"}, 0,
		},
		{
			"table implicit SETRANGE", strings.Replace(sigSelfTableSrc, "<<BODY>>", "SETRANGE(|Code, 'X');", 1),
			"SETRANGE(Field: Any, [FromValue]: Any, [ToValue]: Any)", "Record built-in method",
			[]string{"Field: Any", "[FromValue]: Any", "[ToValue]: Any"}, 0,
		},
	})
}

func TestSignatureHelpTemporaryRecordParameter(t *testing.T) {
	sigRunCases(t, sigStore(t), []sigCase{
		{
			"TEMPORARY record parameter", sigCaller(`UseTemp(|"Строка", 1);`),
			`UseTemp(Строка: TEMPORARY Record 37 "Sales Line", Count: Integer)`, sigOwnerCaller + " · procedure",
			[]string{`Строка: TEMPORARY Record 37 "Sales Line"`, "Count: Integer"}, 0,
		},
	})
}

func TestSignatureHelpBuiltins(t *testing.T) {
	const strSubstNo = "STRSUBSTNO(String: Text, [Value1, ...]: Any): Text"
	const builtin = "Built-in function"
	const record = "Record built-in method"
	st := sigStore(t)
	sigRunCases(t, st, []sigCase{
		{"STRSUBSTNO", sigCaller("Txt := STRSUBSTNO(|'%1 %2', 1, 2);"), strSubstNo, builtin, []string{"String: Text", "[Value1, ...]: Any"}, 0},
		{"STRSUBSTNO fourth argument clamps", sigCaller("Txt := STRSUBSTNO('%1 %2', 1, 2, |3);"), strSubstNo, builtin, []string{"String: Text", "[Value1, ...]: Any"}, 1},
		{"MESSAGE fifth argument clamps", sigCaller("MESSAGE('%1', 1, 2, 3, |4);"), "MESSAGE(String: Text, [Value1, ...]: Any)", builtin, []string{"String: Text", "[Value1, ...]: Any"}, 1},
		{"COPYSTR first", sigCaller("Txt := COPYSTR(|Txt, 1);"), "COPYSTR(String: Text, Position: Integer, [Length]: Integer): Text", builtin, []string{"String: Text", "Position: Integer", "[Length]: Integer"}, 0},
		{"COPYSTR third", sigCaller("Txt := COPYSTR('abc', 1, |2);"), "COPYSTR(String: Text, Position: Integer, [Length]: Integer): Text", builtin, []string{"String: Text", "Position: Integer", "[Length]: Integer"}, 2},
		{"ROUND", sigCaller("Total := ROUND(Total, |0.01, '=');"), "ROUND(Number: Decimal, [Precision]: Decimal, [Direction]: Text): Decimal", builtin, []string{"Number: Decimal", "[Precision]: Decimal", "[Direction]: Text"}, 1},
		{"EVALUATE", sigCaller("EVALUATE(|Qty, '1');"), "EVALUATE(VAR Variable: Any, String: Text, [Number]: Integer): Boolean", builtin, []string{"VAR Variable: Any", "String: Text", "[Number]: Integer"}, 0},
		{"CODEUNIT.RUN", sigCaller("CODEUNIT.RUN(|80, SalesLine);"), "CODEUNIT.RUN(Number: Integer, [VAR Record]: Record): Boolean", "System method", []string{"Number: Integer", "[VAR Record]: Record"}, 0},
		{"PAGE.RUN", sigCaller("PAGE.RUN(21, |SalesLine);"), "PAGE.RUN(Number: Integer, [Record]: Record, [Field]: Any)", "System method", []string{"Number: Integer", "[Record]: Record", "[Field]: Any"}, 1},
		{"record SETRANGE", sigCaller(`SalesLine.SETRANGE(|"Document No.", 'X');`), "SETRANGE(Field: Any, [FromValue]: Any, [ToValue]: Any)", record, []string{"Field: Any", "[FromValue]: Any", "[ToValue]: Any"}, 0},
		{"record SETFILTER third argument", sigCaller(`SalesLine.SETFILTER("Line No.", '%1', |1);`), "SETFILTER(Field: Any, String: Text, [Value1, ...]: Any)", record, []string{"Field: Any", "String: Text", "[Value1, ...]: Any"}, 2},
		{"record SETFILTER fifth argument clamps", sigCaller(`SalesLine.SETFILTER("Line No.", '%1', 1, 2, |3);`), "SETFILTER(Field: Any, String: Text, [Value1, ...]: Any)", record, []string{"Field: Any", "String: Text", "[Value1, ...]: Any"}, 2},
		{"WITH SETRANGE", sigCaller(`WITH SalesLine DO SETRANGE(|"Document No.", 'X');`), "SETRANGE(Field: Any, [FromValue]: Any, [ToValue]: Any)", record, []string{"Field: Any", "[FromValue]: Any", "[ToValue]: Any"}, 0},
		{"Dialog.OPEN fourth argument clamps", sigCaller("Dlg.OPEN('#1', Qty, Total, |Txt);"), "OPEN(String: Text, [Variable1, ...]: Any)", "Dialog built-in method", []string{"String: Text", "[Variable1, ...]: Any"}, 1},
		{"File.OPEN", sigCaller("F.OPEN(|'C:\\x.txt');"), "OPEN(Name: Text, [TextEncoding]: TextEncoding): Boolean", "File built-in method", []string{"Name: Text", "[TextEncoding]: TextEncoding"}, 0},
	})
}

func TestSignatureHelpStatementContexts(t *testing.T) {
	const calcTotal = "CalcTotal(Qty: Integer, VAR Total: Decimal): Decimal"
	calcTotalParams := []string{"Qty: Integer", "VAR Total: Decimal"}
	const proc = sigOwnerCaller + " · procedure"
	sigRunCases(t, nil, []sigCase{
		{"after IF THEN", sigCaller("IF Qty > 0 THEN CalcTotal(|1, Total);"), calcTotal, proc, calcTotalParams, 0},
		{"in IF condition", sigCaller("IF CalcTotal(1, |Total) = 0 THEN Qty := 1;"), calcTotal, proc, calcTotalParams, 1},
		{"after assignment", sigCaller("Total := CalcTotal(1,\n  |Total);"), calcTotal, proc, calcTotalParams, 1},
		{"multi-line arguments", sigCaller("CalcTotal(\n  1,\n  |Total\n);"), calcTotal, proc, calcTotalParams, 1},
		{"after closed call in sum", sigCaller("Total := CalcTotal(1, Total) + CalcQty(|1, 2);"), "CalcQty(Qty: Integer, Price: Decimal): Decimal", proc, []string{"Qty: Integer", "Price: Decimal"}, 0},
		{"IN list group", sigCaller("CalcTotal(Qty IN (1, |2), Total);"), calcTotal, proc, calcTotalParams, 0},
		{"NOT group", sigCaller("CalcTotal(NOT (|Qty = 1), Total);"), calcTotal, proc, calcTotalParams, 0},
		{"OR group", sigCaller("CalcTotal(Qty = 1 OR (Qty = 2 AND |Qty = 3), Total);"), calcTotal, proc, calcTotalParams, 0},
		{"empty builtin call", sigCaller("MESSAGE(|"), "MESSAGE(String: Text, [Value1, ...]: Any)", "Built-in function", []string{"String: Text", "[Value1, ...]: Any"}, 0},
	})
}

func TestSignatureHelpNegative(t *testing.T) {
	st := sigStore(t)
	for _, tc := range []struct {
		name, src string
	}{
		{"after closing paren", sigCaller("CalcTotal(1, Total)|;")},
		{"after statement", sigCaller("Qty := 1;|")},
		{"comment line", sigCaller("// CalcTotal(|1, Total);")},
		{"comment block", sigCaller("{ CalcTotal(|1, Total) }")},
		{"SETRANGE without receiver in codeunit", sigCaller(`SETRANGE(|"Document No.", 'X');`)},
		{"RecordRef GET", sigCaller("RR.GET(|);")},
		{"RecordRef SETRANGE", sigCaller("RR.SETRANGE(|1);")},
		{"unknown receiver builtin", sigCaller("Missing.SETRANGE(|1);")},
		{"unknown function", sigCaller("Unknown(|1);")},
		{"unclosed call followed by statement", sigCaller("CalcTotal(Qty\n      Total := 1|;")},
		{"unclosed call followed by next statement", sigCaller("CalcTotal(Qty\n      Total := |1;")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if h := sigHelpAt(t, st, tc.src); h != nil {
				t.Fatalf("unexpected signature: %+v", h)
			}
		})
	}
}

func TestSignatureHelpHeaderAndVarSectionNegative(t *testing.T) {
	const header = `OBJECT Codeunit 50204 Header Probe
{
  CODE
  {
    <<HDR>>
    BEGIN
    END;

    PROCEDURE CalcTotal@1(Qty@1000 : Integer;VAR Total@1001 : Decimal) Result@1002 : Decimal;
    BEGIN
    END;
  }
}
`
	for _, hdr := range []string{
		"PROCEDURE Calc@1(|);",
		"PROCEDURE CalcTotal@2(|Qty@1000 : Integer;VAR Total@1001 : Decimal) Result@1002 : Decimal;",
		"LOCAL PROCEDURE CalcTotal@2(|Qty@1000 : Integer);",
		"PROCEDURE Calc@1(x@1000 : Integer, |);",
		"PROCEDURE Calc@1(x@1000 : Integer; |);",
		"PROCEDURE CalcTotal@2(Qty@1000 : Integer;|);",
	} {
		t.Run(hdr, func(t *testing.T) {
			src := strings.Replace(header, "<<HDR>>", hdr, 1)
			if h := sigHelpAt(t, nil, src); h != nil {
				t.Fatalf("procedure header signature = %+v, want nil", h)
			}
		})
	}
	const varSection = `OBJECT Codeunit 50205 Var Probe
{
  CODE
  {
    VAR
      <<VAR>>

    PROCEDURE CalcTotal@1(Qty@1000 : Integer;VAR Total@1001 : Decimal) Result@1002 : Decimal;
    BEGIN
    END;
  }
}
`
	for _, decl := range []string{
		"Total@1 : Decimal|;",
		"Total@1 : Decimal;\n      Other@2 : Record 37(|);",
		"CalcTotal(|@2 : Decimal;",
	} {
		t.Run("VAR "+decl, func(t *testing.T) {
			src := strings.Replace(varSection, "<<VAR>>", decl, 1)
			if h := sigHelpAt(t, nil, src); h != nil {
				t.Fatalf("VAR section signature = %+v, want nil", h)
			}
		})
	}
}

func TestSignatureHelpProtocol(t *testing.T) {
	c := startServer(t, func(s *Server) { s.SetDebounce(0) })
	res := initializeServer(t, c, []string{"utf-16"}, "", nil)
	if opt := res.Capabilities.SignatureHelpProvider; opt == nil {
		t.Fatal("signatureHelp capability missing")
	}
	src := sigCaller("Txt := 'тест 😀'; CalcTotal(1, |Total);")
	clean, off := getArgCursor(t, src)
	c.notify("textDocument/didOpen", DidOpenTextDocumentParams{TextDocument: TextDocumentItem{URI: sigURI, LanguageID: "cal", Version: 1, Text: clean}})
	waitPublishForURI(t, c, sigURI)
	pos := hoverPosAt(clean, PositionEncodingUTF16, off)
	c.request(2, "textDocument/signatureHelp", TextDocumentPositionParams{TextDocument: TextDocumentIdentifier{URI: sigURI}, Position: pos})
	msg := hoverRecvByID(t, c, "2")
	var h SignatureHelp
	if msg.Error != nil || json.Unmarshal(msg.Result, &h) != nil || len(h.Signatures) != 1 ||
		h.Signatures[0].Label != "CalcTotal(Qty: Integer, VAR Total: Decimal): Decimal" || h.ActiveParameter != 1 {
		t.Fatalf("signatureHelp: %s %v", msg.Result, msg.Error)
	}
	const outsideURI = "untitled:SignatureHelpOutside"
	outsideSrc, outsideOff := getArgCursor(t, sigCaller("CalcTotal(1, Total)|;"))
	c.notify("textDocument/didOpen", DidOpenTextDocumentParams{TextDocument: TextDocumentItem{URI: outsideURI, LanguageID: "cal", Version: 1, Text: outsideSrc}})
	waitPublishForURI(t, c, outsideURI)
	c.request(3, "textDocument/signatureHelp", TextDocumentPositionParams{TextDocument: TextDocumentIdentifier{URI: outsideURI}, Position: hoverPosAt(outsideSrc, PositionEncodingUTF16, outsideOff)})
	if msg := hoverRecvByID(t, c, "3"); msg.Error != nil || string(msg.Result) != "null" {
		t.Fatalf("outside call: %s %v", msg.Result, msg.Error)
	}
	c.request(4, "textDocument/signatureHelp", "invalid params")
	expectError(t, hoverRecvByID(t, c, "4"), CodeInvalidParams)
	c.shutdown(5)
	c.notify("exit", nil)
	if code := c.waitExit(); code != 0 {
		t.Fatalf("exit: %d", code)
	}
}
