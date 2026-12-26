package lsp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

const procTestHeader = `OBJECT Codeunit 50100 Proc Demo
{
  PROPERTIES
  {
    OnRun=BEGIN
          END;
  }
  CODE
  {
`

const procTestFooter = `    BEGIN
    END.
  }
}
`

// procMarked wraps body (which holds one '|' cursor marker) in a codeunit whose
// CODE section ends with a Documentation BEGIN ... END. block.
func procMarked(body string) string {
	return procTestHeader + body + procTestFooter
}

// procCompleteTriggered requests completion the way the client does after the
// user types trigger, so Context.TriggerCharacter is set.
func procCompleteTriggered(t *testing.T, marked, trigger string) CompletionList {
	t.Helper()
	s := compNewDirectServer(t, PositionEncodingUTF16, nil)
	const uri = "file:///C:/work/proc_completion_test.txt"
	doc, pos := compSplitMarker(t, marked, PositionEncodingUTF16)
	s.documents.Open(uri, "cal", 1, doc)
	params, err := json.Marshal(CompletionParams{
		TextDocumentPositionParams: TextDocumentPositionParams{
			TextDocument: TextDocumentIdentifier{URI: uri},
			Position:     pos,
		},
		Context: &CompletionContext{
			TriggerKind:      CompletionTriggerKindTriggerCharacter,
			TriggerCharacter: trigger,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err := s.handleCompletion(context.Background(), params)
	if err != nil {
		t.Fatalf("handleCompletion: %v", err)
	}
	list, ok := res.(CompletionList)
	if !ok {
		t.Fatalf("result type = %T, want CompletionList", res)
	}
	if list.Items == nil {
		t.Fatal("completion Items is nil (must be non-nil empty slice when empty)")
	}
	return list
}

func procRequire(t *testing.T, list CompletionList, label string) CompletionItem {
	t.Helper()
	it, ok := compFindItem(list.Items, label)
	if !ok {
		t.Fatalf("missing completion item %q; got %v", label, compLabels(list.Items))
	}
	return it
}

func procRequireAbsent(t *testing.T, list CompletionList, labels ...string) {
	t.Helper()
	for _, label := range labels {
		if it, ok := compFindItem(list.Items, label); ok {
			t.Fatalf("unexpected completion item %q: %+v; all labels %v", label, it, compLabels(list.Items))
		}
	}
}

func procRequireNoProcItems(t *testing.T, list CompletionList) {
	t.Helper()
	for _, it := range list.Items {
		if strings.Contains(it.Label, "PROCEDURE") || it.Label == "VAR" || it.Label == "EVENT" || strings.HasPrefix(it.Label, "[") {
			t.Fatalf("unexpected declaration item %q; all labels %v", it.Label, compLabels(list.Items))
		}
	}
}

func procIndex(list CompletionList, label string) int {
	for i, it := range list.Items {
		if it.Label == label {
			return i
		}
	}
	return -1
}

func procNewText(t *testing.T, it CompletionItem) string {
	t.Helper()
	if it.TextEdit == nil {
		t.Fatalf("item %q has no TextEdit", it.Label)
	}
	return it.TextEdit.NewText
}

func TestProcCompletionEmptyCodeOffersHeadersVarAndAttributes(t *testing.T) {
	marked := procMarked("    |\n")
	list := compCompleteMarked(t, nil, PositionEncodingUTF16, marked)

	for _, label := range []string{"LOCAL PROCEDURE", "PROCEDURE", "LOCAL", "VAR", "EVENT",
		"[Test]", "[EventSubscriber(...)]", "[MessageHandler]", "[Integration]", "[Integration(...)]"} {
		procRequire(t, list, label)
	}

	lp := procRequire(t, list, "LOCAL PROCEDURE")
	if got := procNewText(t, lp); got != "LOCAL PROCEDURE ${1:NewProc}@1($2);$0" {
		t.Fatalf("LOCAL PROCEDURE NewText = %q", got)
	}
	if lp.InsertTextFormat != InsertTextFormatSnippet {
		t.Fatalf("LOCAL PROCEDURE insertTextFormat = %d, want snippet", lp.InsertTextFormat)
	}
	if got := varApplyCompletionItem(t, marked, lp); !strings.Contains(got, "    LOCAL PROCEDURE ${1:NewProc}@1($2);$0\n    BEGIN\n") {
		t.Fatalf("unexpected LOCAL PROCEDURE result:\n%s", got)
	}

	vr := procRequire(t, list, "VAR")
	if got := procNewText(t, vr); got != "VAR" {
		t.Fatalf("VAR NewText = %q", got)
	}

	if procIndex(list, "LOCAL PROCEDURE") > procIndex(list, "PROCEDURE") {
		t.Fatalf("LOCAL PROCEDURE must sort before PROCEDURE, got %v", compLabels(list.Items))
	}
	if strings.Contains(procNewText(t, procRequire(t, list, "[Test]")), "]]") {
		t.Fatal("[Test] NewText must not carry a doubled bracket")
	}
	if _, ok := compFindItem(list.Items, "IF"); ok {
		t.Fatalf("statement keyword leaked into top-level CODE: %v", compLabels(list.Items))
	}
}

func TestProcCompletionAfterGlobalVarDedentedOffersDeclarations(t *testing.T) {
	marked := procMarked("    VAR\n      Cust@1000 : Record 18;\n\n    |\n")
	list := compCompleteMarked(t, nil, PositionEncodingUTF16, marked)

	procRequire(t, list, "PROCEDURE")
	procRequire(t, list, "LOCAL PROCEDURE")
	procRequire(t, list, "[Test]")
	procRequireAbsent(t, list, "Integer", "Record", "Boolean", "VAR")
}

func TestProcCompletionBracketAfterGlobalVarAutoClosedReplacesCleanly(t *testing.T) {
	marked := procMarked("    VAR\n      Cust@1000 : Record 18;\n      [|]\n")
	list := procCompleteTriggered(t, marked, "[")

	test := procRequire(t, list, "[Test]")
	got := varApplyCompletionItem(t, marked, test)
	if !strings.Contains(got, "      [Test]\n    BEGIN\n") {
		t.Fatalf("expected clean [Test] replacement, got:\n%s", got)
	}
	if strings.Contains(got, "]]") {
		t.Fatalf("doubled bracket after auto-close replacement:\n%s", got)
	}
	procRequireAbsent(t, list, "Record", "Integer")
}

func TestProcCompletionBracketAfterGlobalVarInsideLineRangeKeepsCursorBracket(t *testing.T) {
	marked := procMarked("    VAR\n      Cust@1000 : Record 18;\n      [|\n")
	list := procCompleteTriggered(t, marked, "[")

	test := procRequire(t, list, "[Test]")
	got := varApplyCompletionItem(t, marked, test)
	if !strings.Contains(got, "      [Test]\n    BEGIN\n") {
		t.Fatalf("expected [Test] replacing the typed bracket, got:\n%s", got)
	}
}

func TestProcCompletionBetweenProceduresUsesNextFreeID(t *testing.T) {
	marked := procMarked(`    VAR
      GlobalCounter@1000 : Integer;

    LOCAL PROCEDURE DoOne@1();
    BEGIN
    END;

    PROCEDURE DoFive@5();
    BEGIN
    END;

    |
`)
	list := compCompleteMarked(t, nil, PositionEncodingUTF16, marked)

	lp := procRequire(t, list, "LOCAL PROCEDURE")
	if got := procNewText(t, lp); got != "LOCAL PROCEDURE ${1:NewProc}@6($2);$0" {
		t.Fatalf("LOCAL PROCEDURE NewText = %q, want next free @6", got)
	}
	pr := procRequire(t, list, "PROCEDURE")
	if got := procNewText(t, pr); got != "PROCEDURE ${1:NewProc}@6($2);$0" {
		t.Fatalf("PROCEDURE NewText = %q, want next free @6", got)
	}
	procRequireAbsent(t, list, "IF", "MESSAGE", "Rec", "xRec", "GlobalCounter", "VAR")
}

func TestProcCompletionLocalPrefixSortsAndLocalOnlyOffersProcedure(t *testing.T) {
	t.Run("loc offers LOCAL PROCEDURE first then LOCAL", func(t *testing.T) {
		list := compCompleteMarked(t, nil, PositionEncodingUTF16, procMarked("    loc|\n"))
		if len(list.Items) < 2 {
			t.Fatalf("expected LOCAL PROCEDURE and LOCAL, got %v", compLabels(list.Items))
		}
		if list.Items[0].Label != "LOCAL PROCEDURE" {
			t.Fatalf("first item = %q, want LOCAL PROCEDURE; labels %v", list.Items[0].Label, compLabels(list.Items))
		}
		if procIndex(list, "LOCAL") <= 0 {
			t.Fatalf("expected LOCAL after LOCAL PROCEDURE, got %v", compLabels(list.Items))
		}
		if list.Items[0].TextEdit == nil || list.Items[0].TextEdit.Range.Start.Character != 4 {
			t.Fatalf("expected replacement to start at the typed prefix, got %+v", list.Items[0].TextEdit)
		}
	})

	t.Run("after LOCAL offers only PROCEDURE", func(t *testing.T) {
		list := compCompleteMarked(t, nil, PositionEncodingUTF16, procMarked("    LOCAL |\n"))
		if len(list.Items) != 1 || list.Items[0].Label != "PROCEDURE" {
			t.Fatalf("expected only PROCEDURE after LOCAL, got %v", compLabels(list.Items))
		}
		if got := procNewText(t, list.Items[0]); got != "PROCEDURE ${1:NewProc}@1($2);$0" {
			t.Fatalf("PROCEDURE NewText = %q", got)
		}
	})
}

func TestProcCompletionPrefixMatchesAttributesWithoutBracket(t *testing.T) {
	cases := []struct {
		typed     string
		label     string
		wantInput string // text that must appear after the typed prefix is replaced
	}{
		{"test", "[Test]", "    [Test]\n    BEGIN\n"},
		{"sub", "[EventSubscriber(...)]", "    [EventSubscriber(${1|Codeunit"},
		{"msg", "[MessageHandler]", "    [MessageHandler]\n    BEGIN\n"},
		{"try", "[TryFunction]", "    [TryFunction]\n    BEGIN\n"},
		{"hand", "[MessageHandler]", "    [MessageHandler]\n    BEGIN\n"},
		{"int", "[Integration]", "    [Integration]\n    BEGIN\n"},
		{"bus", "[Business]", "    [Business]\n    BEGIN\n"},
	}
	for _, tc := range cases {
		t.Run(tc.typed, func(t *testing.T) {
			marked := procMarked("    " + tc.typed + "|\n")
			list := compCompleteMarked(t, nil, PositionEncodingUTF16, marked)
			it := procRequire(t, list, tc.label)
			if strings.HasPrefix(it.FilterText, "[") {
				t.Fatalf("fresh-line FilterText = %q, want a bracket-free name", it.FilterText)
			}
			got := varApplyCompletionItem(t, marked, it)
			if !strings.Contains(got, tc.wantInput) {
				t.Fatalf("typed %q: want %q in result:\n%s", tc.typed, tc.wantInput, got)
			}
			if strings.Contains(got, "    "+tc.typed+"\n") {
				t.Fatalf("typed prefix %q was not replaced:\n%s", tc.typed, got)
			}
		})
	}
}

func TestProcCompletionAttributeSequencingAndSortOrder(t *testing.T) {
	t.Run("after EventSubscriber LOCAL PROCEDURE first", func(t *testing.T) {
		body := "    [EventSubscriber(Codeunit,80,OnAfterPost,'',false,false)]\n    |\n"
		list := compCompleteMarked(t, nil, PositionEncodingUTF16, procMarked(body))
		local := procIndex(list, "LOCAL PROCEDURE")
		proc := procIndex(list, "PROCEDURE")
		if local < 0 || proc < 0 || local > proc {
			t.Fatalf("LOCAL PROCEDURE must sort before PROCEDURE, got %v", compLabels(list.Items))
		}
		procRequireAbsent(t, list, "EVENT")
	})

	t.Run("after Test PROCEDURE first and composable attributes offered", func(t *testing.T) {
		body := "    [Test]\n    |\n"
		list := compCompleteMarked(t, nil, PositionEncodingUTF16, procMarked(body))
		proc := procIndex(list, "PROCEDURE")
		local := procIndex(list, "LOCAL PROCEDURE")
		if proc < 0 || local < 0 || proc > local {
			t.Fatalf("PROCEDURE must sort before LOCAL PROCEDURE after [Test], got %v", compLabels(list.Items))
		}
		procRequire(t, list, "[HandlerFunctions(...)]")
		procRequire(t, list, "[TransactionModel(...)]")
		procRequire(t, list, "[TestPermissions(...)]")
		procRequire(t, list, "LOCAL")
		procRequireAbsent(t, list, "[Test]", "VAR", "EVENT")
	})

	t.Run("duplicate Test is not offered again inside brackets", func(t *testing.T) {
		body := "    [Test]\n    [|]\n"
		list := procCompleteTriggered(t, procMarked(body), "[")
		procRequireAbsent(t, list, "[Test]")
		if len(list.Items) == 0 || list.Items[0].Label != "[HandlerFunctions(...)]" {
			t.Fatalf("composable attributes must come first after [Test], got %v", compLabels(list.Items))
		}
	})

	t.Run("bracket after handler attribute keeps handler signature", func(t *testing.T) {
		body := "    PROCEDURE DoFive@5();\n    BEGIN\n    END;\n\n    [ConfirmHandler]\n    |\n"
		list := compCompleteMarked(t, nil, PositionEncodingUTF16, procMarked(body))
		lp := procRequire(t, list, "LOCAL PROCEDURE")
		want := "LOCAL PROCEDURE ${1:HandleConfirm}@6(Question@1000 : Text[1024];VAR Reply@1001 : Boolean);$0"
		if got := procNewText(t, lp); got != want {
			t.Fatalf("LOCAL PROCEDURE NewText = %q, want %q", got, want)
		}
	})
}

func TestProcCompletionHandlerSignatures(t *testing.T) {
	cases := []struct {
		attr string
		want string
	}{
		{"MessageHandler", "LOCAL PROCEDURE ${1:HandleMessage}@6(Message@1000 : Text[1024]);$0"},
		{"ConfirmHandler", "LOCAL PROCEDURE ${1:HandleConfirm}@6(Question@1000 : Text[1024];VAR Reply@1001 : Boolean);$0"},
		{"StrMenuHandler", "LOCAL PROCEDURE ${1:HandleStrMenu}@6(Options@1000 : Text[1024];VAR Choice@1001 : Integer;Instruction@1002 : Text[1024]);$0"},
		{"SendNotificationHandler", "LOCAL PROCEDURE ${1:HandleSendNotification}@6(VAR TheNotification@1000 : Notification) : Boolean;$0"},
	}
	for _, tc := range cases {
		t.Run(tc.attr, func(t *testing.T) {
			body := "    PROCEDURE DoFive@5();\n    BEGIN\n    END;\n\n    [" + tc.attr + "]\n    |\n"
			list := compCompleteMarked(t, nil, PositionEncodingUTF16, procMarked(body))
			if got := procNewText(t, procRequire(t, list, "LOCAL PROCEDURE")); got != tc.want {
				t.Fatalf("LOCAL PROCEDURE NewText = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestProcCompletionSnippetsAreHeaderOnly(t *testing.T) {
	bodies := []string{
		"    |\n",
		"    LOCAL |\n",
		"    [Test]\n    |\n",
		"    [MessageHandler]\n    |\n",
	}
	for _, body := range bodies {
		list := compCompleteMarked(t, nil, PositionEncodingUTF16, procMarked(body))
		procRequire(t, list, "PROCEDURE")
		for _, it := range list.Items {
			if it.TextEdit == nil {
				continue
			}
			text := it.TextEdit.NewText
			if strings.Contains(text, "BEGIN") || strings.Contains(text, "END;") {
				t.Fatalf("body %q: item %q inserts a body: %q", body, it.Label, text)
			}
		}
	}
}

func TestProcCompletionBracketAfterStandaloneOpensAttributes(t *testing.T) {
	marked := procMarked("    [|]\n")
	list := procCompleteTriggered(t, marked, "[")
	it := procRequire(t, list, "[Test]")
	got := varApplyCompletionItem(t, marked, it)
	if !strings.Contains(got, "    [Test]\n    BEGIN\n") {
		t.Fatalf("expected [Test] from auto-closed bracket, got:\n%s", got)
	}
	procRequireAbsent(t, list, "PROCEDURE", "VAR")
}

func TestProcCompletionManualInvokeInsideBracketReplacesWholeAttribute(t *testing.T) {
	marked := procMarked("    [te|]\n")
	list := compCompleteMarked(t, nil, PositionEncodingUTF16, marked)
	it := procRequire(t, list, "[Test]")
	if got := varApplyCompletionItem(t, marked, it); !strings.Contains(got, "    [Test]\n    BEGIN\n") {
		t.Fatalf("expected whole [te] replaced by [Test], got:\n%s", got)
	}
	procRequireAbsent(t, list, "[MessageHandler]")
}

func TestProcCompletionInitializeAdvertisesBracketTrigger(t *testing.T) {
	c := startServer(t, nil)
	res := initializeServer(t, c, nil, "", nil)
	if res.Capabilities.CompletionProvider == nil {
		t.Fatal("completionProvider missing")
	}
	found := false
	for _, ch := range res.Capabilities.CompletionProvider.TriggerCharacters {
		if ch == "[" {
			found = true
		}
	}
	if !found {
		t.Fatalf("completion triggerCharacters = %v, want \"[\"", res.Capabilities.CompletionProvider.TriggerCharacters)
	}
}

func TestProcCompletionBracketTriggerRejectedOutsideTopLevel(t *testing.T) {
	cases := map[string]string{
		"array index in procedure body": procMarked("    PROCEDURE Work@1();\n    VAR\n      Arr@1000 : ARRAY [10] OF Integer;\n    BEGIN\n      Arr[|\n    END;\n\n"),
		"array bound in global VAR":     procMarked("    VAR\n      Arr@1000 : ARRAY [10] OF Integer;\n      Code[|\n"),
		"string literal in body":        procMarked("    PROCEDURE Work@1();\n    BEGIN\n      MESSAGE('[|');\n    END;\n\n"),
		"line comment":                  procMarked("    // [|\n"),
		"inside Documentation block":    "OBJECT Codeunit 50100 Proc Demo\n{\n  CODE\n  {\n    BEGIN\n      [|\n    END.\n  }\n}\n",
		"after END. before brace":       "OBJECT Codeunit 50100 Proc Demo\n{\n  CODE\n  {\n    BEGIN\n    END.\n    [|\n  }\n}\n",
	}
	for name, marked := range cases {
		t.Run(name, func(t *testing.T) {
			list := procCompleteTriggered(t, marked, "[")
			if len(list.Items) != 0 {
				t.Fatalf("expected empty completion, got %v", compLabels(list.Items))
			}
		})
	}
}

func TestProcCompletionBracketTriggerRejectedInFieldsProperty(t *testing.T) {
	marked := `OBJECT Table 50100 Proc Table
{
  FIELDS
  {
    { 1   ;   ;No.                 ;Code20        ;CaptionML=ENU=No[| }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`
	list := procCompleteTriggered(t, marked, "[")
	if len(list.Items) != 0 {
		t.Fatalf("expected empty completion inside FIELDS property, got %v", compLabels(list.Items))
	}
}

func TestProcCompletionStrayStatementBetweenProceduresDoesNotLeakCode(t *testing.T) {
	prefix := "    PROCEDURE DoFive@5();\n    BEGIN\n    END;\n\n"
	for _, body := range []string{"    Foo := 1|\n", "    Rec.|\n"} {
		list := compCompleteMarked(t, nil, PositionEncodingUTF16, procMarked(prefix+body))
		if len(list.Items) != 0 {
			t.Fatalf("stray statement %q leaked completions: %v", body, compLabels(list.Items))
		}
	}

	// "IF" is a valid fuzzy attribute prefix ([SendNotificationHandler]), so
	// only assert that no statement keyword or variable is offered.
	list := compCompleteMarked(t, nil, PositionEncodingUTF16, procMarked(prefix+"    IF|\n"))
	for _, it := range list.Items {
		if it.Label == "IF" || it.Kind == CompletionItemKindVariable || it.Kind == CompletionItemKindFunction {
			t.Fatalf("statement or code item %q leaked between procedures: %v", it.Label, compLabels(list.Items))
		}
		if !strings.HasPrefix(it.Label, "[") && !strings.Contains(it.Label, "PROCEDURE") && it.Label != "LOCAL" && it.Label != "VAR" && it.Label != "EVENT" {
			t.Fatalf("unexpected non-declaration item %q", it.Label)
		}
	}
}

func TestProcCompletionVarSectionStillOffersTypesInsideDeclarations(t *testing.T) {
	t.Run("rec inside global VAR at declaration indent", func(t *testing.T) {
		list := compCompleteMarked(t, nil, PositionEncodingUTF16, procMarked("    VAR\n      Cust@1000 : Record 18;\n      rec|\n"))
		procRequire(t, list, "Record")
		procRequireNoProcItems(t, list)
	})
	t.Run("empty line after last global VAR at declaration indent", func(t *testing.T) {
		list := compCompleteMarked(t, nil, PositionEncodingUTF16, procMarked("    VAR\n      Cust@1000 : Record 18;\n      |\n"))
		procRequire(t, list, "Record")
		procRequireNoProcItems(t, list)
	})
	t.Run("blank line between two global variables at dedented indent", func(t *testing.T) {
		list := compCompleteMarked(t, nil, PositionEncodingUTF16, procMarked("    VAR\n      Cust@1000 : Record 18;\n    |\n      Amount@1001 : Decimal;\n"))
		procRequire(t, list, "Integer")
		procRequireNoProcItems(t, list)
	})
	t.Run("blank line between global variables at declaration indent", func(t *testing.T) {
		list := compCompleteMarked(t, nil, PositionEncodingUTF16, procMarked("    VAR\n      Cust@1000 : Record 18;\n\n      |\n      Amount@1001 : Decimal;\n"))
		procRequire(t, list, "Integer")
		procRequireNoProcItems(t, list)
	})
}

func TestProcCompletionNoDeclarationsInsideBodiesBlocksOrAfterDocumentation(t *testing.T) {
	t.Run("procedure body keeps code completion", func(t *testing.T) {
		marked := procMarked("    PROCEDURE Work@1();\n    BEGIN\n      |\n    END;\n\n")
		list := compCompleteMarked(t, nil, PositionEncodingUTF16, marked)
		procRequire(t, list, "IF")
		procRequireNoProcItems(t, list)
	})

	t.Run("procedure local VAR keeps variable completion", func(t *testing.T) {
		marked := procMarked("    PROCEDURE Work@1();\n    VAR\n      |\n    BEGIN\n    END;\n\n")
		list := compCompleteMarked(t, nil, PositionEncodingUTF16, marked)
		procRequireNoProcItems(t, list)
	})

	t.Run("inside Documentation BEGIN END block", func(t *testing.T) {
		marked := "OBJECT Codeunit 50100 Proc Demo\n{\n  CODE\n  {\n    BEGIN\n      |\n    END.\n  }\n}\n"
		list := compCompleteMarked(t, nil, PositionEncodingUTF16, marked)
		procRequireNoProcItems(t, list)
	})

	t.Run("after END. before closing brace", func(t *testing.T) {
		marked := "OBJECT Codeunit 50100 Proc Demo\n{\n  CODE\n  {\n    BEGIN\n    END.\n    |\n  }\n}\n"
		list := compCompleteMarked(t, nil, PositionEncodingUTF16, marked)
		procRequireNoProcItems(t, list)
	})
}

func TestProcCompletionEmbeddedTriggerRejectsDeclarations(t *testing.T) {
	marked := `OBJECT Codeunit 50100 Proc Demo
{
  PROPERTIES
  {
    OnRun=BEGIN
            |
          END;
  }
  CODE
  {
    BEGIN
    END.
  }
}
`
	list := compCompleteMarked(t, nil, PositionEncodingUTF16, marked)
	procRequireNoProcItems(t, list)

	list = procCompleteTriggered(t, strings.Replace(marked, "            |", "            [|", 1), "[")
	if len(list.Items) != 0 {
		t.Fatalf("expected empty bracket completion inside OnRun, got %v", compLabels(list.Items))
	}
}

func TestProcCompletionStackedAttributesPreserveEventAndHandlerBehavior(t *testing.T) {
	t.Run("EventSubscriber plus TryFunction keeps LOCAL PROCEDURE first", func(t *testing.T) {
		marked := procMarked("    [EventSubscriber(Codeunit,80,OnAfterPost,'',false,false)]\n    [TryFunction]\n    |\n")
		list := compCompleteMarked(t, nil, PositionEncodingUTF16, marked)
		if len(list.Items) < 2 || list.Items[0].Label != "LOCAL PROCEDURE" || list.Items[1].Label != "PROCEDURE" {
			t.Fatalf("want LOCAL PROCEDURE before PROCEDURE after stacked EventSubscriber+TryFunction, got %v", compLabels(list.Items))
		}
	})

	t.Run("MessageHandler plus TryFunction keeps handler signature", func(t *testing.T) {
		marked := procMarked("    [MessageHandler]\n    [TryFunction]\n    |\n")
		list := compCompleteMarked(t, nil, PositionEncodingUTF16, marked)
		item := procRequire(t, list, "LOCAL PROCEDURE")
		if item.TextEdit == nil || !strings.Contains(item.TextEdit.NewText, "(Message@1000 : Text[1024]);") {
			t.Fatalf("expected MessageHandler signature with stacked TryFunction, got %+v", item.TextEdit)
		}
	})
}
