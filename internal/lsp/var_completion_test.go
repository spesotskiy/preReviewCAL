package lsp

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/workspace"
)

const varTestTable37 = `OBJECT Table 37 Sales Line
{
  OBJECT-PROPERTIES
  {
    Date=01.01.25;
    Time=12:00:00;
  }
  PROPERTIES
  {
  }
  FIELDS
  {
    { 1   ;   ;Document Type       ;Option         ;OptionString=Quote,Order }
    { 3   ;   ;Document No.        ;Code20         }
    { 4   ;   ;Line No.            ;Integer        }
  }
  KEYS
  {
    {    ;Document Type,Document No.,Line No.     ;Clustered=Yes }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`

const varTestTable370 = `OBJECT Table 370 Excel Buffer
{
  OBJECT-PROPERTIES
  {
    Date=01.01.25;
    Time=12:00:00;
  }
  PROPERTIES
  {
  }
  FIELDS
  {
    { 1   ;   ;Row No.             ;Integer        }
  }
  KEYS
  {
    {    ;Row No.                                 ;Clustered=Yes }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`

const varTestTable371 = `OBJECT Table 371 VAT Entry
{
  OBJECT-PROPERTIES
  {
    Date=01.01.25;
    Time=12:00:00;
  }
  PROPERTIES
  {
  }
  FIELDS
  {
    { 1   ;   ;Entry No.           ;Integer        }
  }
  KEYS
  {
    {    ;Entry No.                               ;Clustered=Yes }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`

const varTestTable50000Long = `OBJECT Table 50000 Very Long Sales Document Line Archive Entry
{
  OBJECT-PROPERTIES
  {
    Date=01.01.25;
    Time=12:00:00;
  }
  PROPERTIES
  {
  }
  FIELDS
  {
    { 1   ;   ;Entry No.           ;Integer        }
  }
  KEYS
  {
    {    ;Entry No.                               ;Clustered=Yes }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`

func varTestWorkspaceStore(t *testing.T) *workspace.Store {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"t18 - Customer.txt":      compTestTable18,
		"t36 - Sales Header.txt":  compTestTable36,
		"t37 - Sales Line.txt":    varTestTable37,
		"t370 - Excel Buffer.txt": varTestTable370,
		"t371 - VAT Entry.txt":    varTestTable371,
		"t50000 - Very Long Sales Document Line Archive Entry.txt": varTestTable50000Long,
		"c80 - Sales-Post.txt": compTestCodeunit80,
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

func varApplyCompletionItem(t *testing.T, marked string, item CompletionItem) string {
	t.Helper()
	if item.TextEdit == nil {
		t.Fatal("expected non-nil TextEdit")
	}
	text, _ := compSplitMarker(t, marked, PositionEncodingUTF16)
	conv := NewConverter(text, PositionEncodingUTF16)

	type rawEdit struct {
		start, end int
		newText    string
	}
	edits := make([]rawEdit, 0, 1+len(item.AdditionalTextEdits))
	all := append([]TextEdit{*item.TextEdit}, item.AdditionalTextEdits...)
	for _, ed := range all {
		s := conv.PositionToOffset(ed.Range.Start)
		e := conv.PositionToOffset(ed.Range.End)
		if s < 0 || e < s || e > len(text) {
			t.Fatalf("invalid TextEdit range [%d,%d] for len %d", s, e, len(text))
		}
		edits = append(edits, rawEdit{start: s, end: e, newText: ed.NewText})
	}
	sort.Slice(edits, func(i, j int) bool {
		if edits[i].start != edits[j].start {
			return edits[i].start < edits[j].start
		}
		return edits[i].end < edits[j].end
	})
	for i := 1; i < len(edits); i++ {
		if edits[i].start < edits[i-1].end {
			t.Fatalf("overlapping edits: [%d,%d] and [%d,%d]", edits[i-1].start, edits[i-1].end, edits[i].start, edits[i].end)
		}
	}
	for i := len(edits) - 1; i >= 0; i-- {
		text = text[:edits[i].start] + edits[i].newText + text[edits[i].end:]
	}
	return text
}

func varApplyTextEdit(t *testing.T, marked string, edit *TextEdit) string {
	t.Helper()
	if edit == nil {
		t.Fatal("expected non-nil TextEdit")
	}
	text, _ := compSplitMarker(t, marked, PositionEncodingUTF16)
	conv := NewConverter(text, PositionEncodingUTF16)
	start := conv.PositionToOffset(edit.Range.Start)
	end := conv.PositionToOffset(edit.Range.End)
	if start < 0 || end < start || end > len(text) {
		t.Fatalf("invalid TextEdit range [%d,%d] for len %d", start, end, len(text))
	}
	return text[:start] + edit.NewText + text[end:]
}

func TestVarCompletionTypePrefixRec(t *testing.T) {
	st := varTestWorkspaceStore(t)
	const marked = `OBJECT Codeunit 50100 Var Demo
{
  PROPERTIES
  {
    OnRun=BEGIN
          END;
  }
  CODE
  {
    LOCAL PROCEDURE DoWork@1();
    VAR
      Cust@1000 : Record 18;
      rec|
    BEGIN
    END;

    BEGIN
    END.
  }
}
`
	list := compCompleteMarked(t, st, PositionEncodingUTF16, marked)

	recItem, ok := compFindItem(list.Items, "Record")
	if !ok {
		t.Fatalf("expected Record in completion items, got %v", compLabels(list.Items))
	}
	if recItem.Command == nil || recItem.Command.Command != "editor.action.triggerSuggest" {
		t.Fatalf("expected Record item to trigger suggest, got command %+v", recItem.Command)
	}
	afterRec := varApplyTextEdit(t, marked, recItem.TextEdit)
	if !strings.Contains(afterRec, "      Record \n") {
		t.Fatalf("expected 'Record ' after edit, got:\n%s", afterRec)
	}

	refItem, ok := compFindItem(list.Items, "RecordRef")
	if !ok {
		t.Fatalf("expected RecordRef in completion items, got %v", compLabels(list.Items))
	}
	if refItem.InsertTextFormat != InsertTextFormatSnippet {
		t.Fatalf("expected RecordRef snippet format, got %d", refItem.InsertTextFormat)
	}
	afterRef := varApplyTextEdit(t, marked, refItem.TextEdit)
	if !strings.Contains(afterRef, "      ${1:RecRefL}@1001 : RecordRef;$0\n") {
		t.Fatalf("unexpected RecordRef edit result:\n%s", afterRef)
	}

	// Code-body items such as statements or variables must NOT appear in VAR.
	if _, hasRepeat := compFindItem(list.Items, "REPEAT"); hasRepeat {
		t.Fatalf("unexpected REPEAT keyword in VAR completion: %v", compLabels(list.Items))
	}
	if _, hasCust := compFindItem(list.Items, "Cust"); hasCust {
		t.Fatalf("unexpected Cust variable in VAR completion: %v", compLabels(list.Items))
	}
}

func TestVarCompletionRecordListAndFilterByIDAndName(t *testing.T) {
	st := varTestWorkspaceStore(t)
	base := `OBJECT Codeunit 50100 Var Demo
{
  PROPERTIES
  {
    OnRun=BEGIN
          END;
  }
  CODE
  {
    LOCAL PROCEDURE DoWork@1();
    VAR
      Cust@1000 : Record 18;
      %s
    BEGIN
    END;

    BEGIN
    END.
  }
}
`
	t.Run("all tables right after Record space", func(t *testing.T) {
		marked := strings.Replace(base, "%s", "Record |", 1)
		list := compCompleteMarked(t, st, PositionEncodingUTF16, marked)

		if list.IsIncomplete {
			t.Fatal("expected IsIncomplete=false when subtype query is empty")
		}
		item37, ok := compFindItem(list.Items, "37 Sales Line")
		if !ok {
			t.Fatalf("expected table 37 Sales Line, got %v", compLabels(list.Items))
		}
		if _, hasCU := compFindItem(list.Items, "80 Sales-Post"); hasCU {
			t.Fatalf("codeunit 80 must not appear in Record table list: %v", compLabels(list.Items))
		}
		if item37.FilterText != "Record 37 Sales Line" {
			t.Fatalf("FilterText = %q, want %q", item37.FilterText, "Record 37 Sales Line")
		}
		after := varApplyTextEdit(t, marked, item37.TextEdit)
		if !strings.Contains(after, "      ${1:SalesLineL}@1001 : Record 37;$0\n") {
			t.Fatalf("unexpected result after selecting table 37:\n%s", after)
		}
	})

	t.Run("filter by numeric prefix 37 shows 37, 370, 371 in order", func(t *testing.T) {
		marked := strings.Replace(base, "%s", "Record 37|", 1)
		list := compCompleteMarked(t, st, PositionEncodingUTF16, marked)

		if !list.IsIncomplete {
			t.Fatal("expected IsIncomplete=true when subtype query is non-empty")
		}
		got := compLabels(list.Items)
		want := []string{"37 Sales Line", "370 Excel Buffer", "371 VAT Entry"}
		if len(got) != len(want) {
			t.Fatalf("got labels %v, want %v", got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("label[%d] = %q, want %q (all: %v)", i, got[i], want[i], got)
			}
		}
		after := varApplyTextEdit(t, marked, list.Items[0].TextEdit)
		if !strings.Contains(after, "      ${1:SalesLineL}@1001 : Record 37;$0\n") {
			t.Fatalf("unexpected result after selecting 37:\n%s", after)
		}
	})

	t.Run("filter by name substring Sal shows tables matching Sal", func(t *testing.T) {
		marked := strings.Replace(base, "%s", "Record Sal|", 1)
		list := compCompleteMarked(t, st, PositionEncodingUTF16, marked)

		got := compLabels(list.Items)
		_, ok36 := compFindItem(list.Items, "36 Sales Header")
		_, ok37 := compFindItem(list.Items, "37 Sales Line")
		itemLong, okLong := compFindItem(list.Items, "50000 Very Long Sales Document Line Archive Entry")
		if !ok36 || !ok37 || !okLong {
			t.Fatalf("expected all Sales tables in %v", got)
		}
		if _, has18 := compFindItem(list.Items, "18 Customer"); has18 {
			t.Fatalf("unexpected non-Sal table 18 in %v", got)
		}
		if _, has370 := compFindItem(list.Items, "370 Excel Buffer"); has370 {
			t.Fatalf("unexpected non-Sal table 370 in %v", got)
		}
		after := varApplyTextEdit(t, marked, itemLong.TextEdit)
		// Auto-generated name must respect the 30-char C/AL identifier limit.
		if !strings.Contains(after, "${1:VeryLongSalesDocumentLineArchL}@1001 : Record 50000;$0") {
			t.Fatalf("expected 30-char truncated auto-name, got:\n%s", after)
		}
	})
}

func TestVarCompletionTemporaryBetweenColonAndRecord(t *testing.T) {
	st := varTestWorkspaceStore(t)
	cases := []struct {
		name         string
		extraDecl    string
		line         string
		wantLine     string
		wantAddEdits int
	}{
		{
			name:         "lowercase t with trailing space before Record adds Temp prefix",
			line:         "      SalesLine@1001 : t| Record 37;",
			wantLine:     "      TempSalesLineL@1001 : TEMPORARY Record 37;",
			wantAddEdits: 1,
		},
		{
			name:         "uppercase T immediately before Record without space adds Temp prefix",
			line:         "      SalesLine@1001 : T|Record 37;",
			wantLine:     "      TempSalesLineL@1001 : TEMPORARY Record 37;",
			wantAddEdits: 1,
		},
		{
			name:         "t right after colon without spaces adds Temp prefix",
			line:         "      SalesLine@1001 :t|Record 37;",
			wantLine:     "      TempSalesLineL@1001 : TEMPORARY Record 37;",
			wantAddEdits: 1,
		},
		{
			name:         "empty prefix directly before Record adds Temp prefix",
			line:         "      SalesLine@1001 : |Record 37;",
			wantLine:     "      TempSalesLineL@1001 : TEMPORARY Record 37;",
			wantAddEdits: 1,
		},
		{
			name:         "already Temp-prefixed name is not double prefixed",
			line:         "      TempSalesLine@1001 : t| Record 37;",
			wantLine:     "      TempSalesLine@1001 : TEMPORARY Record 37;",
			wantAddEdits: 0,
		},
		{
			name:         "already Tmp-prefixed name is not double prefixed",
			line:         "      TmpSalesLine@1001 : t| Record 37;",
			wantLine:     "      TmpSalesLine@1001 : TEMPORARY Record 37;",
			wantAddEdits: 0,
		},
		{
			name:         "Template word gets Temp prefix",
			line:         "      Template@1001 : t| Record 37;",
			wantLine:     "      TempTemplateL@1001 : TEMPORARY Record 37;",
			wantAddEdits: 1,
		},
		{
			name:         "collision with existing TempSalesLineL appends suffix 2 before L",
			extraDecl:    "      TempSalesLineL@1000 : TEMPORARY Record 37;\n",
			line:         "      SalesLine@1001 : t| Record 37;",
			wantLine:     "      TempSalesLine2L@1001 : TEMPORARY Record 37;",
			wantAddEdits: 1,
		},
		{
			name:         "quoted identifier preserves quotes and gets Temp prefix",
			line:         `      "Sales Line"@1001 : t| Record 37;`,
			wantLine:     `      "TempSales LineL"@1001 : TEMPORARY Record 37;`,
			wantAddEdits: 1,
		},
		{
			name:         "30-char name stays within 30 chars after Temp prefix and keeps L",
			line:         "      VeryLongSalesDocumentLineArchi@1001 : t| Record 50000;",
			wantLine:     "      TempVeryLongSalesDocumentLineL@1001 : TEMPORARY Record 50000;",
			wantAddEdits: 1,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			marked := `OBJECT Codeunit 50100 Var Demo
{
  PROPERTIES
  {
    OnRun=BEGIN
          END;
  }
  CODE
  {
    LOCAL PROCEDURE DoWork@1();
    VAR
` + tc.extraDecl + tc.line + `
    BEGIN
    END;

    BEGIN
    END.
  }
}
`
			list := compCompleteMarked(t, st, PositionEncodingUTF16, marked)

			if len(list.Items) != 1 || list.Items[0].Label != "TEMPORARY" {
				t.Fatalf("expected single TEMPORARY item, got %v", compLabels(list.Items))
			}
			if len(list.Items[0].AdditionalTextEdits) != tc.wantAddEdits {
				t.Fatalf("AdditionalTextEdits len = %d, want %d", len(list.Items[0].AdditionalTextEdits), tc.wantAddEdits)
			}
			after := varApplyCompletionItem(t, marked, list.Items[0])
			if !strings.Contains(after, tc.wantLine+"\n") {
				t.Fatalf("got:\n%s\nwant line: %q", after, tc.wantLine)
			}
		})
	}

	t.Run("not suggested before Codeunit", func(t *testing.T) {
		const marked = `OBJECT Codeunit 50100 Var Demo
{
  PROPERTIES
  {
    OnRun=BEGIN
          END;
  }
  CODE
  {
    LOCAL PROCEDURE DoWork@1();
    VAR
      SalesPost@1001 : t| Codeunit 80;
    BEGIN
    END;

    BEGIN
    END.
  }
}
`
		list := compCompleteMarked(t, st, PositionEncodingUTF16, marked)
		if _, ok := compFindItem(list.Items, "TEMPORARY"); ok {
			t.Fatalf("TEMPORARY must not be suggested before Codeunit, got %v", compLabels(list.Items))
		}
	})

	t.Run("not suggested twice when TEMPORARY already present", func(t *testing.T) {
		const marked = `OBJECT Codeunit 50100 Var Demo
{
  PROPERTIES
  {
    OnRun=BEGIN
          END;
  }
  CODE
  {
    LOCAL PROCEDURE DoWork@1();
    VAR
      SalesLine@1001 : TEMPORARY t| Record 37;
    BEGIN
    END;

    BEGIN
    END.
  }
}
`
		list := compCompleteMarked(t, st, PositionEncodingUTF16, marked)
		if _, ok := compFindItem(list.Items, "TEMPORARY"); ok {
			t.Fatalf("TEMPORARY must not be suggested when already present, got %v", compLabels(list.Items))
		}
	})
}

func TestVarCompletionAfterColonAndCodeunit(t *testing.T) {
	st := varTestWorkspaceStore(t)

	const markedType = `OBJECT Codeunit 50100 Var Demo
{
  PROPERTIES
  {
    OnRun=BEGIN
          END;
  }
  CODE
  {
    VAR
      MyPost@1000 : co|

    BEGIN
    END.
  }
}
`
	list := compCompleteMarked(t, st, PositionEncodingUTF16, markedType)
	cuItem, ok := compFindItem(list.Items, "Codeunit")
	if !ok {
		t.Fatalf("expected Codeunit in %v", compLabels(list.Items))
	}
	if cuItem.Command == nil || cuItem.Command.Command != "editor.action.triggerSuggest" {
		t.Fatalf("expected triggerSuggest on Codeunit, got %+v", cuItem.Command)
	}

	const markedSub = `OBJECT Codeunit 50100 Var Demo
{
  PROPERTIES
  {
    OnRun=BEGIN
          END;
  }
  CODE
  {
    VAR
      MyPost@1000 : Codeunit Sal|

    BEGIN
    END.
  }
}
`
	list2 := compCompleteMarked(t, st, PositionEncodingUTF16, markedSub)
	item80, ok := compFindItem(list2.Items, "80 Sales-Post")
	if !ok {
		t.Fatalf("expected 80 Sales-Post in %v", compLabels(list2.Items))
	}
	after := varApplyTextEdit(t, markedSub, item80.TextEdit)
	if !strings.Contains(after, "      MyPost@1000 : Codeunit 80;\n") {
		t.Fatalf("unexpected after-colon Codeunit edit:\n%s", after)
	}
}

func TestVarCompletionMiddleOfVarAvoidsNameAndIDCollision(t *testing.T) {
	st := varTestWorkspaceStore(t)
	const marked = `OBJECT Codeunit 50100 Var Demo
{
  PROPERTIES
  {
    OnRun=BEGIN
          END;
  }
  CODE
  {
    LOCAL PROCEDURE DoWork@1(ParamRec@1000 : Record 18);
    VAR
      Cust@1001 : Record 18;
      Record 37|
      SalesLineL@1005 : Record 37;
    BEGIN
    END;

    BEGIN
    END.
  }
}
`
	list := compCompleteMarked(t, st, PositionEncodingUTF16, marked)
	item37, ok := compFindItem(list.Items, "37 Sales Line")
	if !ok {
		t.Fatalf("expected 37 Sales Line in %v", compLabels(list.Items))
	}
	after := varApplyTextEdit(t, marked, item37.TextEdit)
	if !strings.Contains(after, "      ${1:SalesLine2L}@1006 : Record 37;$0\n") {
		t.Fatalf("expected SalesLine2L@1006 avoiding collision with SalesLineL@1005 below, got:\n%s", after)
	}
}

func TestVarCompletionTriggerAndTemporaryShortcut(t *testing.T) {
	st := varTestWorkspaceStore(t)
	const marked = `OBJECT Codeunit 50100 Var Demo
{
  PROPERTIES
  {
    OnRun=VAR
            TEMPORARY Record 37|
          BEGIN
          END;
  }
  CODE
  {
    BEGIN
    END.
  }
}
`
	list := compCompleteMarked(t, st, PositionEncodingUTF16, marked)
	item37, ok := compFindItem(list.Items, "37 Sales Line")
	if !ok {
		t.Fatalf("expected 37 Sales Line in trigger VAR, got %v", compLabels(list.Items))
	}
	after := varApplyTextEdit(t, marked, item37.TextEdit)
	if !strings.Contains(after, "            ${1:TempSalesLineL}@1000 : TEMPORARY Record 37;$0\n") {
		t.Fatalf("unexpected trigger TEMPORARY Record result:\n%s", after)
	}
}

func TestVarCompletionDoesNotFireInCodeBodyOrAfterSemicolon(t *testing.T) {
	st := varTestWorkspaceStore(t)

	t.Run("inside BEGIN..END body", func(t *testing.T) {
		const marked = `OBJECT Codeunit 50100 Var Demo
{
  PROPERTIES
  {
    OnRun=BEGIN
          END;
  }
  CODE
  {
    LOCAL PROCEDURE DoWork@1(VAR Cust@1000 : Record 18);
    VAR
      SalesLine@1001 : Record 37;
    BEGIN
      rec|
    END;

    BEGIN
    END.
  }
}
`
		list := compCompleteMarked(t, st, PositionEncodingUTF16, marked)
		if _, ok := compFindItem(list.Items, "RecordRef"); ok {
			t.Fatalf("VAR type completion must not trigger inside BEGIN..END body: %v", compLabels(list.Items))
		}
	})

	t.Run("after completed semicolon on VAR line", func(t *testing.T) {
		const marked = `OBJECT Codeunit 50100 Var Demo
{
  PROPERTIES
  {
    OnRun=BEGIN
          END;
  }
  CODE
  {
    LOCAL PROCEDURE DoWork@1();
    VAR
      SalesLine@1001 : Record 37;|
    BEGIN
    END;

    BEGIN
    END.
  }
}
`
		list := compCompleteMarked(t, st, PositionEncodingUTF16, marked)
		if len(list.Items) != 0 {
			t.Fatalf("expected empty completion after semicolon in VAR, got %v", compLabels(list.Items))
		}
	})
}

func TestVarCompletionLocalVarSuffixConfigAndScope(t *testing.T) {
	st := varTestWorkspaceStore(t)

	const localDoc = `OBJECT Codeunit 50100 Var Demo
{
  CODE
  {
    LOCAL PROCEDURE DoWork@1();
    VAR
      Record 37|
    BEGIN
    END;

    BEGIN
    END.
  }
}
`

	t.Run("CAL010 disabled omits L", func(t *testing.T) {
		cfg := config.Default()
		cfg.SetRuleEnabled(config.RuleLocalVarSuffix, false)
		list := paramCompleteMarked(t, st, cfg, "", localDoc, "")
		item37, ok := compFindItem(list.Items, "37 Sales Line")
		if !ok {
			t.Fatalf("missing table 37 in %v", compLabels(list.Items))
		}
		after := varApplyTextEdit(t, localDoc, item37.TextEdit)
		if !strings.Contains(after, "      ${1:SalesLine}@1000 : Record 37;$0\n") {
			t.Fatalf("unexpected CAL010-disabled result:\n%s", after)
		}
	})

	t.Run("CAL010 disabled omits L from scalar default name", func(t *testing.T) {
		marked := strings.Replace(localDoc, "Record 37|", "rec|", 1)
		cfg := config.Default()
		cfg.SetRuleEnabled(config.RuleLocalVarSuffix, false)
		list := paramCompleteMarked(t, st, cfg, "", marked, "")
		ref, ok := compFindItem(list.Items, "RecordRef")
		if !ok {
			t.Fatalf("missing RecordRef in %v", compLabels(list.Items))
		}
		after := varApplyTextEdit(t, marked, ref.TextEdit)
		if !strings.Contains(after, "      ${1:RecRef}@1000 : RecordRef;$0\n") {
			t.Fatalf("unexpected CAL010-disabled scalar result:\n%s", after)
		}
	})

	t.Run("CAL010 disabled Temp rename keeps no L", func(t *testing.T) {
		marked := `OBJECT Codeunit 50100 Var Demo
{
  CODE
  {
    LOCAL PROCEDURE DoWork@1();
    VAR
      SalesLine@1000 : t| Record 37;
    BEGIN
    END;

    BEGIN
    END.
  }
}
`
		cfg := config.Default()
		cfg.SetRuleEnabled(config.RuleLocalVarSuffix, false)
		list := paramCompleteMarked(t, st, cfg, "", marked, "")
		if len(list.Items) != 1 || list.Items[0].Label != "TEMPORARY" {
			t.Fatalf("items = %v, want single TEMPORARY", compLabels(list.Items))
		}
		after := varApplyCompletionItem(t, marked, list.Items[0])
		if !strings.Contains(after, "      TempSalesLine@1000 : TEMPORARY Record 37;\n") {
			t.Fatalf("unexpected CAL010-disabled Temp rename:\n%s", after)
		}
	})

	t.Run("file under TEST omits L", func(t *testing.T) {
		list := paramCompleteMarked(t, st, nil, "file:///C:/work/TEST/var_completion_test.txt", localDoc, "")
		item37, ok := compFindItem(list.Items, "37 Sales Line")
		if !ok {
			t.Fatalf("missing table 37 in %v", compLabels(list.Items))
		}
		after := varApplyTextEdit(t, localDoc, item37.TextEdit)
		if !strings.Contains(after, "      ${1:SalesLine}@1000 : Record 37;$0\n") {
			t.Fatalf("unexpected TEST-excluded result:\n%s", after)
		}
	})

	t.Run("global VAR never gets L even when CAL010 enabled", func(t *testing.T) {
		const globalDoc = `OBJECT Codeunit 50100 Var Demo
{
  CODE
  {
    VAR
      Record 37|
    BEGIN
    END.
  }
}
`
		list := paramCompleteMarked(t, st, nil, "", globalDoc, "")
		item37, ok := compFindItem(list.Items, "37 Sales Line")
		if !ok {
			t.Fatalf("missing table 37 in %v", compLabels(list.Items))
		}
		after := varApplyTextEdit(t, globalDoc, item37.TextEdit)
		if !strings.Contains(after, "      ${1:SalesLine}@1000 : Record 37;$0\n") {
			t.Fatalf("unexpected global VAR result:\n%s", after)
		}
	})
}
