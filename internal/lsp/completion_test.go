package lsp

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"

	"prereviewcal/internal/config"
	"prereviewcal/internal/workspace"
)

const compTestTable18 = `OBJECT Table 18 Customer
{
  FIELDS
  {
    { 1 ; ; No. ; Code[20] }
    { 2 ; ; Name ; Text[100] }
    { 3 ; ; Status ; Option ; OptionString=Open,Released,"Pending Approval" }
  }
  KEYS
  {
    { ;No. ;Clustered=Yes }
  }
  CODE
  {
    PROCEDURE CheckCredit@1(Limit@1000 : Decimal) : Boolean;
    BEGIN
    END;

    LOCAL PROCEDURE HiddenHelper@2();
    BEGIN
    END;
  }
}
`

const compTestTable36 = `OBJECT Table 36 Sales Header
{
  FIELDS
  {
    { 1 ; ; No. ; Code[20] }
    { 2 ; ; Status ; Option ; OptionString=Open,Released,"Pending Approval" }
  }
  KEYS
  {
    { ;No. ;Clustered=Yes }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`

const compTestCodeunit80 = `OBJECT Codeunit 80 Sales-Post
{
  CODE
  {
    PROCEDURE RunWithCheck@1(Param@1000 : Integer) : Boolean;
    BEGIN
    END;

    PROCEDURE CalcAmount@2() Amount@1001 : Decimal;
    BEGIN
    END;

    LOCAL PROCEDURE PrivateHelper@3();
    BEGIN
    END;

    BEGIN
    END.
  }
}
`

func compTestWorkspaceStore(t *testing.T) *workspace.Store {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"t18 - Customer.txt":     compTestTable18,
		"t36 - Sales Header.txt": compTestTable36,
		"c80 - Sales-Post.txt":   compTestCodeunit80,
	}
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

func compNewDirectServer(t *testing.T, enc PositionEncoding, st *workspace.Store) *Server {
	t.Helper()
	s := NewServer(io.Discard, nil)
	s.registerCompletion()
	if st != nil {
		s.SetWorkspaceStore(st)
	}
	if enc != "" {
		s.mu.Lock()
		s.encoding = enc
		s.mu.Unlock()
	}
	return s
}

func compSplitMarker(t *testing.T, marked string, enc PositionEncoding) (string, Position) {
	t.Helper()
	idx := strings.Index(marked, "|")
	if idx < 0 || strings.Index(marked[idx+1:], "|") >= 0 {
		t.Fatalf("expected exactly one '|' cursor marker in test document")
	}
	doc := marked[:idx] + marked[idx+1:]
	line := strings.Count(marked[:idx], "\n")
	lineStart := strings.LastIndex(marked[:idx], "\n") + 1
	prefix := marked[lineStart:idx]
	char := len(prefix)
	if enc != PositionEncodingUTF8 {
		char = len(utf16.Encode([]rune(prefix)))
	}
	return doc, Position{Line: line, Character: char}
}

func compCompleteDoc(t *testing.T, s *Server, uri, marked string, enc PositionEncoding) CompletionList {
	t.Helper()
	if enc == "" {
		enc = PositionEncodingUTF16
	}
	doc, pos := compSplitMarker(t, marked, enc)
	s.documents.Open(uri, "cal", 1, doc)
	params, err := json.Marshal(CompletionParams{
		TextDocumentPositionParams: TextDocumentPositionParams{
			TextDocument: TextDocumentIdentifier{URI: uri},
			Position:     pos,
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
		t.Fatalf("completion Items is nil (must be non-nil empty slice when empty)")
	}
	return list
}

func compCompleteMarked(t *testing.T, st *workspace.Store, enc PositionEncoding, marked string) CompletionList {
	t.Helper()
	s := compNewDirectServer(t, enc, st)
	return compCompleteDoc(t, s, "file:///C:/work/completion_test.txt", marked, enc)
}

func compFindItem(items []CompletionItem, label string) (CompletionItem, bool) {
	for _, it := range items {
		if strings.EqualFold(it.Label, label) {
			return it, true
		}
	}
	return CompletionItem{}, false
}

func compRequireItem(t *testing.T, items []CompletionItem, label string, kind int, detail, insert string) CompletionItem {
	t.Helper()
	it, ok := compFindItem(items, label)
	if !ok {
		t.Fatalf("missing completion item %q; got labels %v", label, compLabels(items))
	}
	if it.Kind != kind {
		t.Errorf("%q kind = %d, want %d", label, it.Kind, kind)
	}
	if detail != "" && it.Detail != detail {
		t.Errorf("%q detail = %q, want %q", label, it.Detail, detail)
	}
	if insert != "" && it.InsertText != insert {
		t.Errorf("%q insertText = %q, want %q", label, it.InsertText, insert)
	}
	return it
}

func compRequireAbsent(t *testing.T, items []CompletionItem, label string) {
	t.Helper()
	if it, ok := compFindItem(items, label); ok {
		t.Fatalf("unexpected completion item %q: %+v", label, it)
	}
}

func compLabels(items []CompletionItem) []string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		out = append(out, it.Label)
	}
	return out
}

func TestCompUnqualifiedCompletion(t *testing.T) {
	st := compTestWorkspaceStore(t)
	const doc = `OBJECT Codeunit 50000 Completion Demo
{
  CODE
  {
    VAR
      GlobalRec@1 : Record 18;
      Count@2 : Integer;
      Text001@3 : TextConst 'ENU=Hello;RUS=Привет';
      Shared@4 : Integer;

    PROCEDURE OtherProc@9();
    VAR
      OtherOnly@1000 : Integer;
    BEGIN
      OtherOnly := 1;
    END;

    PROCEDURE TargetProc@10(Limit@1000 : Integer; ParamText@1001 : Text[20]) RetVal@1002 : Boolean;
    VAR
      LocalVal@1003 : Decimal;
      Shared@1004 : Boolean;
    BEGIN
      |
    END;

    BEGIN
    END.
  }
}
`
	list := compCompleteMarked(t, st, PositionEncodingUTF16, doc)
	items := list.Items

	compRequireItem(t, items, "LocalVal", CompletionItemKindVariable, "Local Decimal", "LocalVal")
	compRequireItem(t, items, "Limit", CompletionItemKindVariable, "Parameter Integer", "Limit")
	compRequireItem(t, items, "ParamText", CompletionItemKindVariable, "Parameter Text[20]", "ParamText")
	compRequireItem(t, items, "RetVal", CompletionItemKindVariable, "Return Boolean", "RetVal")

	compRequireItem(t, items, "GlobalRec", CompletionItemKindVariable, "Global Record 18", "GlobalRec")
	compRequireItem(t, items, "Count", CompletionItemKindVariable, "Global Integer", "Count")
	compRequireItem(t, items, "Text001", CompletionItemKindConstant, "TextConst", "Text001")

	// Local Shared shadows global Shared: exactly one item, with local detail.
	shared, ok := compFindItem(items, "Shared")
	if !ok {
		t.Fatalf("missing Shared item")
	}
	if shared.Kind != CompletionItemKindVariable || shared.Detail != "Local Boolean" || shared.SortText != compSortLocal {
		t.Fatalf("Shared item = %+v, want local Boolean Boolean var with highest-priority sort", shared)
	}
	sharedCount := 0
	for _, it := range items {
		if strings.EqualFold(it.Label, "Shared") {
			sharedCount++
		}
	}
	if sharedCount != 1 {
		t.Fatalf("Shared occurrences = %d, want 1 (deduplicated/shadowed)", sharedCount)
	}
	compRequireAbsent(t, items, "OtherOnly")

	compRequireItem(t, items, "TargetProc", CompletionItemKindFunction, "TargetProc(Limit: Integer; ParamText: Text[20]): Boolean", "TargetProc")
	compRequireItem(t, items, "OtherProc", CompletionItemKindFunction, "OtherProc()", "OtherProc")

	compRequireItem(t, items, "MESSAGE", CompletionItemKindFunction, "Built-in function", "MESSAGE")
	compRequireItem(t, items, "TODAY", CompletionItemKindFunction, "Built-in function", "TODAY")
	compRequireItem(t, items, "TESTFIELD", CompletionItemKindFunction, "Built-in function", "TESTFIELD")
	compRequireItem(t, items, "CurrPage", CompletionItemKindVariable, "System object", "CurrPage")
	compRequireItem(t, items, "CODEUNIT", CompletionItemKindVariable, "System object", "CODEUNIT")
	kw, ok := compFindItem(items, "BEGIN")
	if !ok || kw.Kind != CompletionItemKindKeyword || kw.Detail != "Statement keyword" || kw.SortText != compSortKeyword {
		t.Fatalf("BEGIN keyword item = %+v, ok=%v", kw, ok)
	}

	// Sort order is deterministic by (SortText, Label).
	for i := 1; i < len(items); i++ {
		prev, cur := items[i-1], items[i]
		if prev.SortText > cur.SortText || (prev.SortText == cur.SortText && strings.ToLower(prev.Label) > strings.ToLower(cur.Label)) {
			t.Fatalf("items not sorted by (SortText, Label): %q/%q before %q/%q", prev.SortText, prev.Label, cur.SortText, cur.Label)
		}
	}
}

func TestCompUnqualifiedWithAndSourceTableFields(t *testing.T) {
	st := compTestWorkspaceStore(t)
	const doc = `OBJECT Page 50010 Customer Card
{
  PROPERTIES
  {
    SourceTable=Table18;
  }
  CODE
  {
    PROCEDURE Demo@1();
    VAR
      LocalCust@1000 : Record 18;
    BEGIN
      WITH LocalCust DO BEGIN
        |
      END;
    END;
    BEGIN
    END.
  }
}
`
	list := compCompleteMarked(t, st, PositionEncodingUTF16, doc)
	compRequireItem(t, list.Items, "No.", CompletionItemKindField, "Code[20]", `"No."`)
	compRequireItem(t, list.Items, "Name", CompletionItemKindField, "Text[100]", "Name")
	compRequireItem(t, list.Items, "Status", CompletionItemKindField, "Option", "Status")
	compRequireItem(t, list.Items, "Rec", CompletionItemKindVariable, "Record 18", "Rec")
	compRequireItem(t, list.Items, "xRec", CompletionItemKindVariable, "Record 18", "xRec")
}

func TestCompMemberRecordFieldsAndProcs(t *testing.T) {
	st := compTestWorkspaceStore(t)
	const doc = `OBJECT Codeunit 50002 Member Demo
{
  CODE
  {
    PROCEDURE Go@1();
    VAR
      CustL@1000 : Record 18;
    BEGIN
      CustL.|
    END;
    BEGIN
    END.
  }
}
`
	list := compCompleteMarked(t, st, PositionEncodingUTF16, doc)
	items := list.Items

	compRequireItem(t, items, "No.", CompletionItemKindField, "Code[20]", `"No."`)
	compRequireItem(t, items, "Name", CompletionItemKindField, "Text[100]", "Name")
	compRequireItem(t, items, "Status", CompletionItemKindField, "Option", "Status")
	compRequireItem(t, items, "CheckCredit", CompletionItemKindMethod, "CheckCredit(Limit: Decimal): Boolean", "CheckCredit")
	compRequireAbsent(t, items, "HiddenHelper")

	for _, method := range []string{"FINDFIRST", "SETRANGE", "SETFILTER", "MODIFY"} {
		compRequireItem(t, items, method, CompletionItemKindMethod, "Record", method)
	}
	// Table fields sort before methods/builtins; verify field item precedes builtin.
	noItem, _ := compFindItem(items, "No.")
	ffItem, _ := compFindItem(items, "FINDFIRST")
	if noItem.SortText >= ffItem.SortText {
		t.Fatalf("field sort %q must precede builtin sort %q", noItem.SortText, ffItem.SortText)
	}
}

func TestCompMemberPrefixFilterAndQuotedPrefix(t *testing.T) {
	st := compTestWorkspaceStore(t)
	docPrefix := `OBJECT Codeunit 50002 Member Demo
{
  CODE
  {
    PROCEDURE Go@1();
    VAR
      CustL@1000 : Record 18;
    BEGIN
      CustL.Se|
    END;
    BEGIN
    END.
  }
}
`
	list := compCompleteMarked(t, st, PositionEncodingUTF16, docPrefix)
	compRequireItem(t, list.Items, "SETRANGE", CompletionItemKindMethod, "Record", "SETRANGE")
	compRequireItem(t, list.Items, "SETFILTER", CompletionItemKindMethod, "Record", "SETFILTER")
	compRequireAbsent(t, list.Items, "FINDFIRST")
	compRequireAbsent(t, list.Items, "MODIFY")
	for _, it := range list.Items {
		if !strings.HasPrefix(strings.ToLower(it.Label), "se") {
			t.Fatalf("prefix filter leaked item %q", it.Label)
		}
	}

	// Quoted prefix: CustL."No| should filter to the quoted field.
	docQuoted := strings.Replace(docPrefix, "CustL.Se|", `CustL."No|`, 1)
	list = compCompleteMarked(t, st, PositionEncodingUTF16, docQuoted)
	if len(list.Items) != 1 {
		t.Fatalf("quoted prefix items = %v, want exactly No.", compLabels(list.Items))
	}
	compRequireItem(t, list.Items, "No.", CompletionItemKindField, "Code[20]", `"No."`)
}

func TestCompMemberRecOnSourceTablePage(t *testing.T) {
	st := compTestWorkspaceStore(t)
	const doc = `OBJECT Page 50011 Customer Card
{
  PROPERTIES
  {
    SourceTable=Table18;
  }
  CODE
  {
    PROCEDURE Go@1();
    BEGIN
      Rec.|
    END;
    BEGIN
    END.
  }
}
`
	list := compCompleteMarked(t, st, PositionEncodingUTF16, doc)
	compRequireItem(t, list.Items, "No.", CompletionItemKindField, "Code[20]", `"No."`)
	compRequireItem(t, list.Items, "CheckCredit", CompletionItemKindMethod, "CheckCredit(Limit: Decimal): Boolean", "CheckCredit")
	compRequireItem(t, list.Items, "FINDFIRST", CompletionItemKindMethod, "Record", "FINDFIRST")
}

func TestCompMemberCodeunitVar(t *testing.T) {
	st := compTestWorkspaceStore(t)
	const doc = `OBJECT Codeunit 50003 Caller
{
  CODE
  {
    PROCEDURE Go@1();
    VAR
      PostCU@1000 : Codeunit 80;
    BEGIN
      PostCU.|
    END;
    BEGIN
    END.
  }
}
`
	list := compCompleteMarked(t, st, PositionEncodingUTF16, doc)
	compRequireItem(t, list.Items, "RunWithCheck", CompletionItemKindMethod, "RunWithCheck(Param: Integer): Boolean", "RunWithCheck")
	compRequireItem(t, list.Items, "CalcAmount", CompletionItemKindMethod, "CalcAmount(): Decimal", "CalcAmount")
	compRequireItem(t, list.Items, "RUN", CompletionItemKindMethod, "Codeunit", "RUN")
	compRequireAbsent(t, list.Items, "PrivateHelper")
}

func TestCompMemberBuiltinTypes(t *testing.T) {
	st := compTestWorkspaceStore(t)
	t.Run("InStream", func(t *testing.T) {
		const doc = `OBJECT Codeunit 50005 Builtins
{
  CODE
  {
    PROCEDURE Go@1();
    VAR
      InStrL@1000 : InStream;
    BEGIN
      InStrL.|
    END;
    BEGIN
    END.
  }
}
`
		list := compCompleteMarked(t, st, PositionEncodingUTF16, doc)
		compRequireItem(t, list.Items, "EOS", CompletionItemKindMethod, "InStream", "EOS")
		compRequireItem(t, list.Items, "READ", CompletionItemKindMethod, "InStream", "READ")
		compRequireItem(t, list.Items, "READTEXT", CompletionItemKindMethod, "InStream", "READTEXT")
		compRequireAbsent(t, list.Items, "WRITE")
	})

	t.Run("CurrPage", func(t *testing.T) {
		const doc = `OBJECT Codeunit 50006 CurrPage Demo
{
  CODE
  {
    PROCEDURE Go@1();
    BEGIN
      CurrPage.|
    END;
    BEGIN
    END.
  }
}
`
		list := compCompleteMarked(t, st, PositionEncodingUTF16, doc)
		compRequireItem(t, list.Items, "UPDATE", CompletionItemKindMethod, "CurrPage", "UPDATE")
		compRequireItem(t, list.Items, "CLOSE", CompletionItemKindMethod, "CurrPage", "CLOSE")
		compRequireItem(t, list.Items, "RUNMODAL", CompletionItemKindMethod, "CurrPage", "RUNMODAL")
	})
}

func TestCompOptionValues(t *testing.T) {
	st := compTestWorkspaceStore(t)
	const doc = `OBJECT Codeunit 50007 Option Demo
{
  CODE
  {
    PROCEDURE Go@1();
    VAR
      SalesHeader@1000 : Record 36;
    BEGIN
      SalesHeader.Status::|
    END;
    BEGIN
    END.
  }
}
`
	list := compCompleteMarked(t, st, PositionEncodingUTF16, doc)
	if len(list.Items) != 3 {
		t.Fatalf("option items = %v, want exactly 3", compLabels(list.Items))
	}
	compRequireItem(t, list.Items, "Open", CompletionItemKindEnumMember, "Option (0)", "Open")
	compRequireItem(t, list.Items, "Released", CompletionItemKindEnumMember, "Option (1)", "Released")
	compRequireItem(t, list.Items, "Pending Approval", CompletionItemKindEnumMember, "Option (2)", `"Pending Approval"`)

	// Prefix after :: filters to matching values.
	docPrefix := strings.Replace(doc, "Status::|", "Status::Rel|", 1)
	list = compCompleteMarked(t, st, PositionEncodingUTF16, docPrefix)
	if len(list.Items) != 1 {
		t.Fatalf("option prefix items = %v, want exactly Released", compLabels(list.Items))
	}
	compRequireItem(t, list.Items, "Released", CompletionItemKindEnumMember, "Option (1)", "Released")

	// Option field resolved through WITH scope (unqualified receiver).
	const docWith = `OBJECT Page 50008 Option With
{
  PROPERTIES
  {
    SourceTable=Table36;
  }
  CODE
  {
    PROCEDURE Go@1();
    VAR
      SalesHeader@1000 : Record 36;
    BEGIN
      WITH SalesHeader DO BEGIN
        Status::|
      END;
    END;
    BEGIN
    END.
  }
}
`
	list = compCompleteMarked(t, st, PositionEncodingUTF16, docWith)
	compRequireItem(t, list.Items, "Open", CompletionItemKindEnumMember, "Option (0)", "Open")
	compRequireItem(t, list.Items, "Pending Approval", CompletionItemKindEnumMember, "Option (2)", `"Pending Approval"`)
}

func TestCompObjectNamesAfterScopeOperator(t *testing.T) {
	st := compTestWorkspaceStore(t)
	const doc = `OBJECT Codeunit 50009 Object Scope
{
  CODE
  {
    PROCEDURE Go@1();
    BEGIN
      CODEUNIT::|
    END;
    BEGIN
    END.
  }
}
`
	list := compCompleteMarked(t, st, PositionEncodingUTF16, doc)
	if len(list.Items) != 1 {
		t.Fatalf("CODEUNIT:: items = %v, want exactly workspace Codeunit 80", compLabels(list.Items))
	}
	compRequireItem(t, list.Items, "Sales-Post", CompletionItemKindClass, "Codeunit 80", `"Sales-Post"`)

	docPrefix := strings.Replace(doc, "CODEUNIT::|", "CODEUNIT::Sales|", 1)
	list = compCompleteMarked(t, st, PositionEncodingUTF16, docPrefix)
	if len(list.Items) != 1 {
		t.Fatalf("CODEUNIT::Sales items = %v, want Sales-Post", compLabels(list.Items))
	}
	compRequireItem(t, list.Items, "Sales-Post", CompletionItemKindClass, "Codeunit 80", `"Sales-Post"`)
}

func TestCompFieldProperties(t *testing.T) {
	st := compTestWorkspaceStore(t)
	const doc = `OBJECT Table 50020 Prop Demo
{
  FIELDS
  {
    { 1 ; ; No. ; Code[20] ;
      |
    }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`
	list := compCompleteMarked(t, st, PositionEncodingUTF16, doc)
	if len(list.Items) != len(compFieldProperties) {
		t.Fatalf("field property count = %d, want %d", len(list.Items), len(compFieldProperties))
	}
	for _, name := range []string{"TableRelation", "OptionString", "CaptionML", "FieldClass", "SQL Data Type"} {
		compRequireItem(t, list.Items, name, CompletionItemKindProperty, "Field property", name)
	}
	// E11.2 upgrades trigger properties to snippet templates.
	onVal := compRequireItem(t, list.Items, "OnValidate", CompletionItemKindSnippet, "Table trigger", "")
	if onVal.InsertTextFormat != InsertTextFormatSnippet || !strings.Contains(onVal.InsertText, "OnValidate=BEGIN") {
		t.Fatalf("expected OnValidate snippet, got %+v", onVal)
	}
	compRequireAbsent(t, list.Items, "SourceExpr")
	compRequireAbsent(t, list.Items, "Importance")

	// Prefix filtering of property names.
	docPrefix := strings.Replace(doc, "      |", "      Capt|", 1)
	list = compCompleteMarked(t, st, PositionEncodingUTF16, docPrefix)
	if len(list.Items) != 1 {
		t.Fatalf("field property prefix items = %v, want CaptionML only", compLabels(list.Items))
	}
	compRequireItem(t, list.Items, "CaptionML", CompletionItemKindProperty, "Field property", "CaptionML")
}

func TestCompControlProperties(t *testing.T) {
	st := compTestWorkspaceStore(t)
	const doc = `OBJECT Page 50021 Prop Page
{
  PROPERTIES
  {
    SourceTable=Table18;
  }
  CONTROLS
  {
    { 1 ; ;StatusFilter ;Option ;
      { PROPERTIES
        |
      }
    }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`
	list := compCompleteMarked(t, st, PositionEncodingUTF16, doc)
	// compControlProperties + OnAction trigger snippet added by E11.2.
	if len(list.Items) != len(compControlProperties)+1 {
		t.Fatalf("control property count = %d, want %d", len(list.Items), len(compControlProperties)+1)
	}
	for _, name := range []string{"SourceExpr", "Visible", "Importance", "ToolTipML", "Name"} {
		compRequireItem(t, list.Items, name, CompletionItemKindProperty, "Control property", name)
	}
	onVal := compRequireItem(t, list.Items, "OnValidate", CompletionItemKindSnippet, "Page trigger", "")
	if onVal.InsertTextFormat != InsertTextFormatSnippet || !strings.Contains(onVal.InsertText, "OnValidate=BEGIN") {
		t.Fatalf("expected OnValidate snippet, got %+v", onVal)
	}
	compRequireItem(t, list.Items, "OnAction", CompletionItemKindSnippet, "Page trigger", "")
	compRequireAbsent(t, list.Items, "CalcFormula")
	compRequireAbsent(t, list.Items, "OptionString")
}

func TestCompPropertyAssignmentValueSuppressesProperties(t *testing.T) {
	st := compTestWorkspaceStore(t)
	const doc = `OBJECT Table 50023 Prop Value
{
  FIELDS
  {
    { 1 ; ; No. ; Code[20] ;
      CaptionML=ENU=No.|
    }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`
	list := compCompleteMarked(t, st, PositionEncodingUTF16, doc)
	if len(list.Items) != 0 {
		t.Fatalf("after property '=' got %v, want empty items", compLabels(list.Items))
	}
}

func TestCompTriggerBodyInsideFieldsGetsCodeCompletion(t *testing.T) {
	st := compTestWorkspaceStore(t)
	const doc = `OBJECT Table 50022 Trigger Demo
{
  FIELDS
  {
    { 1 ; ; No. ; Code[20] ;
      OnValidate=VAR
        LocalCheck@1000 : Integer;
      BEGIN
        |
      END;
    }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`
	list := compCompleteMarked(t, st, PositionEncodingUTF16, doc)
	compRequireItem(t, list.Items, "LocalCheck", CompletionItemKindVariable, "Local Integer", "LocalCheck")
	compRequireItem(t, list.Items, "Rec", CompletionItemKindVariable, "Record 50022", "Rec")
	compRequireItem(t, list.Items, "No.", CompletionItemKindField, "Code[20]", `"No."`)
	compRequireItem(t, list.Items, "MESSAGE", CompletionItemKindFunction, "Built-in function", "MESSAGE")
	compRequireAbsent(t, list.Items, "TableRelation")
	compRequireAbsent(t, list.Items, "OptionString")
}

func TestCompRobustIncompleteTyping(t *testing.T) {
	st := compTestWorkspaceStore(t)
	cases := []struct {
		name      string
		marked    string
		expectAll bool
	}{
		{
			name:      "trailing dot before newline",
			expectAll: true,
			marked: `OBJECT Codeunit 50031 Incomplete
{
  CODE
  {
    PROCEDURE Go@1();
    VAR
      CustL@1000 : Record 18;
    BEGIN
      CustL.
|
    END;
    BEGIN
    END.
  }
}
`,
		},
		{
			name:      "trailing dot before semicolon",
			expectAll: true,
			marked: `OBJECT Codeunit 50031 Incomplete
{
  CODE
  {
    PROCEDURE Go@1();
    VAR
      CustL@1000 : Record 18;
    BEGIN
      CustL.|;
    END;
    BEGIN
    END.
  }
}
`,
		},
		{
			name: "mid identifier prefix",
			marked: `OBJECT Codeunit 50031 Incomplete
{
  CODE
  {
    PROCEDURE Go@1();
    VAR
      CustL@1000 : Record 18;
    BEGIN
      CustL.No|;
    END;
    BEGIN
    END.
  }
}
`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			list := compCompleteMarked(t, st, PositionEncodingUTF16, tc.marked)
			compRequireItem(t, list.Items, "No.", CompletionItemKindField, "Code[20]", `"No."`)
			if tc.expectAll {
				compRequireItem(t, list.Items, "FINDFIRST", CompletionItemKindMethod, "Record", "FINDFIRST")
			} else {
				compRequireAbsent(t, list.Items, "FINDFIRST")
				compRequireAbsent(t, list.Items, "Name")
			}
		})
	}
}

func TestCompNoCompletionInCommentOrString(t *testing.T) {
	st := compTestWorkspaceStore(t)
	cases := []struct {
		name string
		doc  string
	}{
		{
			name: "line comment",
			doc: `OBJECT Codeunit 50004 Negative
{
  CODE
  {
    PROCEDURE Go@1();
    BEGIN
      // comment CustL.|
    END;
    BEGIN
    END.
  }
}
`,
		},
		{
			name: "unclosed block comment",
			doc: `OBJECT Codeunit 50004 Negative
{
  CODE
  {
    PROCEDURE Go@1();
    BEGIN
      { comment CustL.|
    END;
    BEGIN
    END.
  }
}
`,
		},
		{
			name: "string literal",
			doc: `OBJECT Codeunit 50004 Negative
{
  CODE
  {
    PROCEDURE Go@1();
    BEGIN
      MESSAGE('CustL.|');
    END;
    BEGIN
    END.
  }
}
`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			list := compCompleteMarked(t, st, PositionEncodingUTF16, tc.doc)
			if len(list.Items) != 0 {
				t.Fatalf("items = %v, want empty", compLabels(list.Items))
			}
		})
	}
}

func TestCompUnopenedURIReturnsEmpty(t *testing.T) {
	st := compTestWorkspaceStore(t)
	s := compNewDirectServer(t, PositionEncodingUTF16, st)
	params, err := json.Marshal(CompletionParams{
		TextDocumentPositionParams: TextDocumentPositionParams{
			TextDocument: TextDocumentIdentifier{URI: "file:///C:/work/not-open.txt"},
			Position:     Position{Line: 3, Character: 7},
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
	if list.Items == nil || len(list.Items) != 0 {
		t.Fatalf("items = %#v, want non-nil empty slice", list.Items)
	}
}

func TestCompEncodingAndBOM(t *testing.T) {
	st := compTestWorkspaceStore(t)
	marked := "\ufeff" + `OBJECT Codeunit 50030 BOM Demo
{
  CODE
  {
    PROCEDURE Go@1();
    VAR
      CustL@1000 : Record 18;
    BEGIN
      MESSAGE('Привет'); CustL.|
    END;
    BEGIN
    END.
  }
}
`
	for _, enc := range []PositionEncoding{PositionEncodingUTF16, PositionEncodingUTF8} {
		t.Run(string(enc), func(t *testing.T) {
			s := compNewDirectServer(t, enc, st)
			list := compCompleteDoc(t, s, "file:///C:/work/bom_"+string(enc)+".txt", marked, enc)
			compRequireItem(t, list.Items, "No.", CompletionItemKindField, "Code[20]", `"No."`)
			compRequireItem(t, list.Items, "FINDFIRST", CompletionItemKindMethod, "Record", "FINDFIRST")
		})
	}
}

func TestCompCompletionServeEndToEnd(t *testing.T) {
	st := compTestWorkspaceStore(t)
	c := startServer(t, func(s *Server) {
		s.SetDebounce(0)
		s.SetWorkspaceStore(st)
		s.registerCompletion()
	})
	initializeServer(t, c, []string{"utf-16"}, "", nil)

	// Unopened URI over the wire returns an empty list, not an error.
	c.request(2, "textDocument/completion", map[string]any{
		"textDocument": map[string]any{"uri": "file:///C:/work/not-open-e2e.txt"},
		"position":     map[string]any{"line": 0, "character": 0},
	})
	m := c.recv()
	if m.Error != nil {
		t.Fatalf("unopened completion failed: %+v", m.Error)
	}
	var empty CompletionList
	if err := json.Unmarshal(m.Result, &empty); err != nil {
		t.Fatalf("decode unopened result: %v (%s)", err, m.Result)
	}
	if empty.Items == nil || len(empty.Items) != 0 {
		t.Fatalf("unopened items = %#v, want empty", empty.Items)
	}

	uri := "file:///C:/work/completion_e2e.txt"
	marked := `OBJECT Codeunit 50002 Member Demo
{
  CODE
  {
    PROCEDURE Go@1();
    VAR
      CustL@1000 : Record 18;
    BEGIN
      CustL.|
    END;
    BEGIN
    END.
  }
}
`
	doc, pos := compSplitMarker(t, marked, PositionEncodingUTF16)
	c.notify("textDocument/didOpen", map[string]any{
		"textDocument": map[string]any{
			"uri": uri, "languageId": "cal", "version": 1, "text": doc,
		},
	})
	_ = recvPublish(t, c)
	c.request(3, "textDocument/completion", map[string]any{
		"textDocument": map[string]any{"uri": uri},
		"position":     map[string]any{"line": pos.Line, "character": pos.Character},
	})
	m = c.recv()
	if m.Error != nil {
		t.Fatalf("completion request failed: %+v", m.Error)
	}
	var list CompletionList
	if err := json.Unmarshal(m.Result, &list); err != nil {
		t.Fatalf("decode completion result: %v (%s)", err, m.Result)
	}
	compRequireItem(t, list.Items, "No.", CompletionItemKindField, "Code[20]", `"No."`)
	compRequireItem(t, list.Items, "CheckCredit", CompletionItemKindMethod, "CheckCredit(Limit: Decimal): Boolean", "CheckCredit")
	compRequireItem(t, list.Items, "FINDFIRST", CompletionItemKindMethod, "Record", "FINDFIRST")

	c.shutdown(4)
	c.notify("exit", nil)
	if code := c.waitExit(); code != 0 {
		t.Fatalf("server exit = %d, want 0", code)
	}
}

const compKeywordFlagDecl = "Flag@1000 : Boolean;"

// compKeywordDoc places stmt (which carries the '|' cursor marker) as the only
// statement of a procedure that declares decl as its single local variable.
func compKeywordDoc(decl, stmt string) string {
	return `OBJECT Codeunit 50040 Keyword Demo
{
  CODE
  {
    PROCEDURE Go@1();
    VAR
      ` + decl + `
    BEGIN
      ` + stmt + `
    END;

    BEGIN
    END.
  }
}
`
}

func compKeywordCompletion(t *testing.T, cfg *config.Config, decl, stmt string) CompletionList {
	t.Helper()
	s := compNewDirectServer(t, PositionEncodingUTF16, compTestWorkspaceStore(t))
	if cfg != nil {
		s.SetConfigLoader(lspConfigLoaderFor(cfg))
	}
	return compCompleteDoc(t, s, "file:///C:/work/keyword_format_on_type.txt", compKeywordDoc(decl, stmt), PositionEncodingUTF16)
}

func TestCompFormatOnTypeOmitsExactKeyword(t *testing.T) {
	for _, prefix := range []string{
		"then", "Then", "THEN",
		"begin", "Begin", "BEGIN",
		"else", "Else", "ELSE",
		"end", "End", "END",
		"repeat", "Repeat", "REPEAT",
	} {
		t.Run(prefix, func(t *testing.T) {
			list := compKeywordCompletion(t, nil, compKeywordFlagDecl, prefix+"|")
			if len(list.Items) != 0 {
				t.Fatalf("items for %q = %v, want none", prefix, compLabels(list.Items))
			}
		})
	}
}

func TestCompFormatOnTypeExplicitTrueOmitsExactKeyword(t *testing.T) {
	on := true
	cfg := config.Default()
	cfg.LSP.FormatOnType = &on
	list := compKeywordCompletion(t, cfg, compKeywordFlagDecl, "then|")
	if len(list.Items) != 0 {
		t.Fatalf("items for explicit formatOnType=true = %v, want none", compLabels(list.Items))
	}
}

func TestCompFormatOnTypeKeepsLongerKeywordMatches(t *testing.T) {
	list := compKeywordCompletion(t, nil, compKeywordFlagDecl, "for|")
	compRequireItem(t, list.Items, "FOREACH", CompletionItemKindKeyword, "Statement keyword", "FOREACH")
	compRequireAbsent(t, list.Items, "FOR")

	list = compKeywordCompletion(t, nil, compKeywordFlagDecl, "do|")
	compRequireItem(t, list.Items, "DOWNTO", CompletionItemKindKeyword, "Statement keyword", "DOWNTO")
	compRequireAbsent(t, list.Items, "DO")

	list = compKeywordCompletion(t, nil, "ThenFlag@1000 : Boolean;", "then|")
	compRequireItem(t, list.Items, "ThenFlag", CompletionItemKindVariable, "Local Boolean", "ThenFlag")
	compRequireAbsent(t, list.Items, "THEN")
}

func TestCompFormatOnTypeKeepsIncompleteAndEmptyPrefixes(t *testing.T) {
	for _, tc := range []struct{ prefix, label string }{
		{"th", "THEN"},
		{"beg", "BEGIN"},
		{"els", "ELSE"},
	} {
		list := compKeywordCompletion(t, nil, compKeywordFlagDecl, tc.prefix+"|")
		compRequireItem(t, list.Items, tc.label, CompletionItemKindKeyword, "Statement keyword", tc.label)
	}

	list := compKeywordCompletion(t, nil, compKeywordFlagDecl, "|")
	for _, label := range []string{"IF", "THEN", "BEGIN"} {
		compRequireItem(t, list.Items, label, CompletionItemKindKeyword, "Statement keyword", label)
	}
}

func TestCompFormatOnTypeDisabledKeepsExactKeyword(t *testing.T) {
	off := false
	cfg := config.Default()
	cfg.LSP.FormatOnType = &off
	list := compKeywordCompletion(t, cfg, compKeywordFlagDecl, "then|")
	compRequireItem(t, list.Items, "THEN", CompletionItemKindKeyword, "Statement keyword", "THEN")
}

func TestCompFormatOnTypeKeepsExactNonKeywordMatches(t *testing.T) {
	list := compKeywordCompletion(t, nil, "CountL@1001 : Integer;", "countl|")
	compRequireItem(t, list.Items, "CountL", CompletionItemKindVariable, "Local Integer", "CountL")

	list = compKeywordCompletion(t, nil, compKeywordFlagDecl, "message|")
	compRequireItem(t, list.Items, "MESSAGE", CompletionItemKindFunction, "Built-in function", "MESSAGE")
}
