package lsp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/workspace"
)

func paramCompleteMarked(
	t *testing.T,
	st *workspace.Store,
	cfg *config.Config,
	uri string,
	marked string,
	triggerChar string,
) CompletionList {
	t.Helper()
	s := compNewDirectServer(t, PositionEncodingUTF16, st)
	if cfg != nil {
		s.SetConfigLoader(lspConfigLoaderFor(cfg))
	}
	if uri == "" {
		uri = "file:///C:/work/param_completion_test.txt"
	}
	doc, pos := compSplitMarker(t, marked, PositionEncodingUTF16)
	s.documents.Open(uri, "cal", 1, doc)
	params := CompletionParams{
		TextDocumentPositionParams: TextDocumentPositionParams{
			TextDocument: TextDocumentIdentifier{URI: uri},
			Position:     pos,
		},
	}
	if triggerChar != "" {
		params.Context = &CompletionContext{
			TriggerKind:      CompletionTriggerKindTriggerCharacter,
			TriggerCharacter: triggerChar,
		}
	}
	raw, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}
	res, err := s.handleCompletion(context.Background(), raw)
	if err != nil {
		t.Fatalf("handleCompletion: %v", err)
	}
	list, ok := res.(CompletionList)
	if !ok {
		t.Fatalf("result type = %T, want CompletionList", res)
	}
	if list.Items == nil {
		t.Fatal("completion Items is nil (must be non-nil empty slice)")
	}
	return list
}

func paramTestDoc(body string) string {
	return `OBJECT Codeunit 50100 Param Demo
{
  CODE
  {
` + body + `
  }
}
`
}

func TestParamCompletionEmptyParensAndObjectCascade(t *testing.T) {
	st := varTestWorkspaceStore(t)

	t.Run("rec prefix offers Record RecordRef RecordID", func(t *testing.T) {
		marked := paramTestDoc(`    PROCEDURE Foo@1(rec|);
    BEGIN
    END;

    BEGIN
    END.`)
		list := paramCompleteMarked(t, st, nil, "", marked, "")

		rec, ok := compFindItem(list.Items, "Record")
		if !ok {
			t.Fatalf("missing Record in %v", compLabels(list.Items))
		}
		if rec.Command == nil || rec.Command.Command != "editor.action.triggerSuggest" {
			t.Fatalf("Record command = %+v, want triggerSuggest", rec.Command)
		}
		if rec.TextEdit == nil || rec.TextEdit.NewText != "Record " {
			t.Fatalf("Record TextEdit = %+v, want NewText %q", rec.TextEdit, "Record ")
		}
		compRequireItem(t, list.Items, "RecordRef", CompletionItemKindKeyword, "RecRefP@1000 : RecordRef", "")
		compRequireItem(t, list.Items, "RecordID", CompletionItemKindKeyword, "RecIDP@1000 : RecordID", "")
		compRequireAbsent(t, list.Items, "Integer")
		compRequireAbsent(t, list.Items, "VAR")

		ref, _ := compFindItem(list.Items, "RecordRef")
		afterRef := varApplyTextEdit(t, marked, ref.TextEdit)
		if !strings.Contains(afterRef, "PROCEDURE Foo@1(${1:RecRefP}@1000 : RecordRef$0);") {
			t.Fatalf("unexpected RecordRef param result:\n%s", afterRef)
		}

		afterRec := varApplyTextEdit(t, marked, rec.TextEdit)
		if !strings.Contains(afterRec, "PROCEDURE Foo@1(Record );") {
			t.Fatalf("unexpected Record edit result:\n%s", afterRec)
		}

		markedInt := paramTestDoc(`    PROCEDURE Foo@1(int|);
    BEGIN
    END;

    BEGIN
    END.`)
		listInt := paramCompleteMarked(t, st, nil, "", markedInt, "")
		compRequireItem(t, listInt.Items, "Integer", CompletionItemKindKeyword, "IntValP@1000 : Integer", "")
	})

	t.Run("after Record space lists tables without trailing semicolon", func(t *testing.T) {
		marked := paramTestDoc(`    PROCEDURE Foo@1(Record |);
    BEGIN
    END;

    BEGIN
    END.`)
		list := paramCompleteMarked(t, st, nil, "", marked, "")
		item37, ok := compFindItem(list.Items, "37 Sales Line")
		if !ok {
			t.Fatalf("missing table 37 in %v", compLabels(list.Items))
		}
		if item37.TextEdit == nil {
			t.Fatal("table item has nil TextEdit")
		}
		after := varApplyTextEdit(t, marked, item37.TextEdit)
		want := "PROCEDURE Foo@1(${1:SalesLineP}@1000 : Record 37$0);"
		if !strings.Contains(after, want) {
			t.Fatalf("got:\n%s\nwant contains %q", after, want)
		}
		if strings.Contains(item37.TextEdit.NewText, ";") {
			t.Fatalf("param insertion must not contain ';': %q", item37.TextEdit.NewText)
		}
	})

	t.Run("Record 37 filters 37 370 371", func(t *testing.T) {
		marked := paramTestDoc(`    PROCEDURE Foo@1(Record 37|);
    BEGIN
    END;

    BEGIN
    END.`)
		list := paramCompleteMarked(t, st, nil, "", marked, "")
		got := compLabels(list.Items)
		want := []string{"37 Sales Line", "370 Excel Buffer", "371 VAT Entry"}
		if len(got) != len(want) {
			t.Fatalf("labels = %v, want %v", got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("label[%d] = %q, want %q (all %v)", i, got[i], want[i], got)
			}
		}
		after := varApplyTextEdit(t, marked, list.Items[0].TextEdit)
		if !strings.Contains(after, "PROCEDURE Foo@1(${1:SalesLineP}@1000 : Record 37$0);") {
			t.Fatalf("unexpected table 37 result:\n%s", after)
		}
	})

	t.Run("Record Sal filters tables by name", func(t *testing.T) {
		marked := paramTestDoc(`    PROCEDURE Foo@1(Record Sal|);
    BEGIN
    END;

    BEGIN
    END.`)
		list := paramCompleteMarked(t, st, nil, "", marked, "")
		compRequireItem(t, list.Items, "36 Sales Header", CompletionItemKindClass, "", "")
		compRequireItem(t, list.Items, "37 Sales Line", CompletionItemKindClass, "", "")
		compRequireItem(t, list.Items, "50000 Very Long Sales Document Line Archive Entry", CompletionItemKindClass, "", "")
		compRequireAbsent(t, list.Items, "18 Customer")
		compRequireAbsent(t, list.Items, "370 Excel Buffer")
	})

	t.Run("after colon in existing param completes type without semicolon", func(t *testing.T) {
		marked := paramTestDoc(`    PROCEDURE Foo@1(MyParamP@1000 : rec|);
    BEGIN
    END;

    BEGIN
    END.`)
		list := paramCompleteMarked(t, st, nil, "", marked, "")
		rec, ok := compFindItem(list.Items, "Record")
		if !ok {
			t.Fatalf("missing Record in %v", compLabels(list.Items))
		}
		afterRec := varApplyTextEdit(t, marked, rec.TextEdit)
		if !strings.Contains(afterRec, "PROCEDURE Foo@1(MyParamP@1000 : Record );") {
			t.Fatalf("unexpected after-colon Record result:\n%s", afterRec)
		}

		markedTable := paramTestDoc(`    PROCEDURE Foo@1(MyParamP@1000 : Record 37|);
    BEGIN
    END;

    BEGIN
    END.`)
		listTable := paramCompleteMarked(t, st, nil, "", markedTable, "")
		item37, ok := compFindItem(listTable.Items, "37 Sales Line")
		if !ok {
			t.Fatalf("missing table 37 in %v", compLabels(listTable.Items))
		}
		afterTable := varApplyTextEdit(t, markedTable, item37.TextEdit)
		if !strings.Contains(afterTable, "PROCEDURE Foo@1(MyParamP@1000 : Record 37);") {
			t.Fatalf("unexpected after-colon table result:\n%s", afterTable)
		}
		if strings.Contains(item37.TextEdit.NewText, ";") {
			t.Fatalf("after-colon table insertion must not contain ';': %q", item37.TextEdit.NewText)
		}
	})
}

func TestParamCompletionAfterSemicolonWithTrigger(t *testing.T) {
	st := varTestWorkspaceStore(t)

	t.Run("trigger semicolon offers VAR and types and next param", func(t *testing.T) {
		marked := paramTestDoc(`    PROCEDURE Foo@1(CustP@1000 : Record 18;|);
    BEGIN
    END;

    BEGIN
    END.`)
		list := paramCompleteMarked(t, st, nil, "", marked, ";")
		varItem, ok := compFindItem(list.Items, "VAR")
		if !ok {
			t.Fatalf("missing VAR in %v", compLabels(list.Items))
		}
		if varItem.Kind != CompletionItemKindKeyword || varItem.Detail != "Pass parameter by reference" {
			t.Fatalf("VAR item = %+v", varItem)
		}
		if varItem.Command == nil || varItem.Command.Command != "editor.action.triggerSuggest" {
			t.Fatalf("VAR command = %+v", varItem.Command)
		}
		if varItem.TextEdit == nil || varItem.TextEdit.NewText != "VAR " {
			t.Fatalf("VAR TextEdit = %+v", varItem.TextEdit)
		}
		rec, ok := compFindItem(list.Items, "Record")
		if !ok {
			t.Fatalf("missing Record in %v", compLabels(list.Items))
		}
		if rec.TextEdit == nil || rec.TextEdit.NewText != "Record " {
			t.Fatalf("Record TextEdit = %+v", rec.TextEdit)
		}
		after := varApplyTextEdit(t, marked, rec.TextEdit)
		if !strings.Contains(after, "PROCEDURE Foo@1(CustP@1000 : Record 18;Record );") {
			t.Fatalf("unexpected Record insert after semicolon:\n%s", after)
		}
	})

	t.Run("second parameter gets next ID and no trailing semicolon", func(t *testing.T) {
		marked := paramTestDoc(`    PROCEDURE Foo@1(CustP@1000 : Record 18;Record 37|);
    BEGIN
    END;

    BEGIN
    END.`)
		list := paramCompleteMarked(t, st, nil, "", marked, "")
		item37, ok := compFindItem(list.Items, "37 Sales Line")
		if !ok {
			t.Fatalf("missing table 37 in %v", compLabels(list.Items))
		}
		after := varApplyTextEdit(t, marked, item37.TextEdit)
		want := "PROCEDURE Foo@1(CustP@1000 : Record 18;${1:SalesLineP}@1001 : Record 37$0);"
		if !strings.Contains(after, want) {
			t.Fatalf("got:\n%s\nwant contains %q", after, want)
		}
	})

	t.Run("rec prefix after semicolon", func(t *testing.T) {
		marked := paramTestDoc(`    PROCEDURE Foo@1(CustP@1000 : Record 18;rec|);
    BEGIN
    END;

    BEGIN
    END.`)
		list := paramCompleteMarked(t, st, nil, "", marked, "")
		compRequireItem(t, list.Items, "Record", CompletionItemKindClass, "Record <TableID>", "")
		compRequireItem(t, list.Items, "RecordRef", CompletionItemKindKeyword, "RecRefP@1001 : RecordRef", "")
		compRequireItem(t, list.Items, "RecordID", CompletionItemKindKeyword, "RecIDP@1001 : RecordID", "")
		compRequireAbsent(t, list.Items, "Integer")
	})

	t.Run("avoids collisions with params and local VAR and uses next ID", func(t *testing.T) {
		marked := paramTestDoc(`    PROCEDURE Foo@1(CustP@1000 : Record 18;Record 37|);
    VAR
      SalesLineP@1005 : Record 37;
    BEGIN
    END;

    BEGIN
    END.`)
		list := paramCompleteMarked(t, st, nil, "", marked, "")
		item37, ok := compFindItem(list.Items, "37 Sales Line")
		if !ok {
			t.Fatalf("missing table 37 in %v", compLabels(list.Items))
		}
		after := varApplyTextEdit(t, marked, item37.TextEdit)
		want := "PROCEDURE Foo@1(CustP@1000 : Record 18;${1:SalesLine2P}@1006 : Record 37$0);"
		if !strings.Contains(after, want) {
			t.Fatalf("got:\n%s\nwant contains %q", after, want)
		}
	})
}

func TestParamCompletionVarModifier(t *testing.T) {
	st := varTestWorkspaceStore(t)

	t.Run("typing var proposes VAR keyword", func(t *testing.T) {
		marked := paramTestDoc(`    PROCEDURE Foo@1(var|);
    BEGIN
    END;

    BEGIN
    END.`)
		list := paramCompleteMarked(t, st, nil, "", marked, "")
		item, ok := compFindItem(list.Items, "VAR")
		if !ok {
			t.Fatalf("missing VAR in %v", compLabels(list.Items))
		}
		if item.Kind != CompletionItemKindKeyword || item.Detail != "Pass parameter by reference" {
			t.Fatalf("VAR item = %+v", item)
		}
		if item.Command == nil || item.Command.Command != "editor.action.triggerSuggest" {
			t.Fatalf("VAR command = %+v", item.Command)
		}
		if item.TextEdit == nil || item.TextEdit.NewText != "VAR " {
			t.Fatalf("VAR TextEdit = %+v", item.TextEdit)
		}
		after := varApplyTextEdit(t, marked, item.TextEdit)
		if !strings.Contains(after, "PROCEDURE Foo@1(VAR );") {
			t.Fatalf("unexpected VAR edit:\n%s", after)
		}
	})

	t.Run("after VAR Record 37 keeps single VAR", func(t *testing.T) {
		marked := paramTestDoc(`    PROCEDURE Foo@1(VAR Record 37|);
    BEGIN
    END;

    BEGIN
    END.`)
		list := paramCompleteMarked(t, st, nil, "", marked, "")
		item37, ok := compFindItem(list.Items, "37 Sales Line")
		if !ok {
			t.Fatalf("missing table 37 in %v", compLabels(list.Items))
		}
		after := varApplyTextEdit(t, marked, item37.TextEdit)
		want := "PROCEDURE Foo@1(VAR ${1:SalesLineP}@1000 : Record 37$0);"
		if !strings.Contains(after, want) {
			t.Fatalf("got:\n%s\nwant contains %q", after, want)
		}
		if strings.Contains(item37.Detail, "VAR VAR") {
			t.Fatalf("unexpected duplicated VAR in detail %q", item37.Detail)
		}
	})

	t.Run("after VAR TEMPORARY Record 37 keeps single VAR and Temp name", func(t *testing.T) {
		marked := paramTestDoc(`    PROCEDURE Foo@1(VAR TEMPORARY Record 37|);
    BEGIN
    END;

    BEGIN
    END.`)
		list := paramCompleteMarked(t, st, nil, "", marked, "")
		item37, ok := compFindItem(list.Items, "37 Sales Line")
		if !ok {
			t.Fatalf("missing table 37 in %v", compLabels(list.Items))
		}
		after := varApplyTextEdit(t, marked, item37.TextEdit)
		want := "PROCEDURE Foo@1(VAR ${1:TempSalesLineP}@1000 : TEMPORARY Record 37$0);"
		if !strings.Contains(after, want) {
			t.Fatalf("got:\n%s\nwant contains %q", after, want)
		}
	})

	t.Run("after VAR prefix types do not offer VAR again", func(t *testing.T) {
		marked := paramTestDoc(`    PROCEDURE Foo@1(VAR rec|);
    BEGIN
    END;

    BEGIN
    END.`)
		list := paramCompleteMarked(t, st, nil, "", marked, "")
		compRequireItem(t, list.Items, "Record", CompletionItemKindClass, "Record <TableID>", "")
		compRequireAbsent(t, list.Items, "VAR")
	})

	t.Run("v before existing parameter with space", func(t *testing.T) {
		marked := paramTestDoc(`    PROCEDURE Foo@1(v| SalesLineP@1000 : Record 37);
    BEGIN
    END;

    BEGIN
    END.`)
		list := paramCompleteMarked(t, st, nil, "", marked, "")
		if len(list.Items) != 1 || list.Items[0].Label != "VAR" {
			t.Fatalf("items = %v, want single VAR", compLabels(list.Items))
		}
		item := list.Items[0]
		if item.TextEdit == nil || item.TextEdit.NewText != "VAR" {
			t.Fatalf("VAR TextEdit = %+v, want NewText %q", item.TextEdit, "VAR")
		}
		after := varApplyTextEdit(t, marked, item.TextEdit)
		if !strings.Contains(after, "PROCEDURE Foo@1(VAR SalesLineP@1000 : Record 37);") {
			t.Fatalf("unexpected VAR-before-param result:\n%s", after)
		}
	})

	t.Run("v before existing parameter without space", func(t *testing.T) {
		marked := paramTestDoc(`    PROCEDURE Foo@1(v|SalesLineP@1000 : Record 37);
    BEGIN
    END;

    BEGIN
    END.`)
		list := paramCompleteMarked(t, st, nil, "", marked, "")
		if len(list.Items) != 1 || list.Items[0].Label != "VAR" {
			t.Fatalf("items = %v, want single VAR", compLabels(list.Items))
		}
		item := list.Items[0]
		if item.TextEdit == nil || item.TextEdit.NewText != "VAR " {
			t.Fatalf("VAR TextEdit = %+v, want NewText %q", item.TextEdit, "VAR ")
		}
		after := varApplyTextEdit(t, marked, item.TextEdit)
		if !strings.Contains(after, "PROCEDURE Foo@1(VAR SalesLineP@1000 : Record 37);") {
			t.Fatalf("unexpected VAR-before-param result:\n%s", after)
		}
	})

	t.Run("empty prefix before existing parameter inserts VAR with space", func(t *testing.T) {
		marked := paramTestDoc(`    PROCEDURE Foo@1(|SalesLineP@1000 : Record 37);
    BEGIN
    END;

    BEGIN
    END.`)
		list := paramCompleteMarked(t, st, nil, "", marked, "")
		if len(list.Items) != 1 || list.Items[0].Label != "VAR" {
			t.Fatalf("items = %v, want single VAR", compLabels(list.Items))
		}
		if list.Items[0].TextEdit == nil || list.Items[0].TextEdit.NewText != "VAR " {
			t.Fatalf("VAR TextEdit = %+v", list.Items[0].TextEdit)
		}
		after := varApplyTextEdit(t, marked, list.Items[0].TextEdit)
		if !strings.Contains(after, "PROCEDURE Foo@1(VAR SalesLineP@1000 : Record 37);") {
			t.Fatalf("unexpected VAR-before-param result:\n%s", after)
		}
	})

	t.Run("does not offer VAR again when VAR already present", func(t *testing.T) {
		marked := paramTestDoc(`    PROCEDURE Foo@1(VAR v| SalesLineP@1000 : Record 37);
    BEGIN
    END;

    BEGIN
    END.`)
		list := paramCompleteMarked(t, st, nil, "", marked, "")
		compRequireAbsent(t, list.Items, "VAR")
		if len(list.Items) != 0 {
			t.Fatalf("expected no items, got %v", compLabels(list.Items))
		}
	})
}

func TestParamCompletionTemporaryModifier(t *testing.T) {
	st := varTestWorkspaceStore(t)

	cases := []struct {
		name     string
		param    string
		wantLine string
	}{
		{
			name:     "without VAR",
			param:    "SalesLineP@1000 : t| Record 37",
			wantLine: "PROCEDURE Foo@1(TempSalesLineP@1000 : TEMPORARY Record 37);",
		},
		{
			name:     "with VAR keeps VAR intact",
			param:    "VAR SalesLineP@1000 : t| Record 37",
			wantLine: "PROCEDURE Foo@1(VAR TempSalesLineP@1000 : TEMPORARY Record 37);",
		},
		{
			name:     "without space between t and Record",
			param:    "SalesLineP@1000 :t|Record 37",
			wantLine: "PROCEDURE Foo@1(TempSalesLineP@1000 : TEMPORARY Record 37);",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			marked := paramTestDoc(`    PROCEDURE Foo@1(` + tc.param + `);
    BEGIN
    END;

    BEGIN
    END.`)
			list := paramCompleteMarked(t, st, nil, "", marked, "")
			if len(list.Items) != 1 || list.Items[0].Label != "TEMPORARY" {
				t.Fatalf("items = %v, want single TEMPORARY", compLabels(list.Items))
			}
			item := list.Items[0]
			if len(item.AdditionalTextEdits) != 1 {
				t.Fatalf("AdditionalTextEdits len = %d, want 1", len(item.AdditionalTextEdits))
			}
			after := varApplyCompletionItem(t, marked, item)
			if !strings.Contains(after, tc.wantLine) {
				t.Fatalf("got:\n%s\nwant line %q", after, tc.wantLine)
			}
		})
	}

	t.Run("collision puts counter before param suffix", func(t *testing.T) {
		marked := paramTestDoc(`    PROCEDURE Foo@1(TempSalesLineP@1000 : Record 37; SalesLineP@1001 : t| Record 37);
    BEGIN
    END;

    BEGIN
    END.`)
		list := paramCompleteMarked(t, st, nil, "", marked, "")
		if len(list.Items) != 1 || list.Items[0].Label != "TEMPORARY" {
			t.Fatalf("items = %v, want single TEMPORARY", compLabels(list.Items))
		}
		after := varApplyCompletionItem(t, marked, list.Items[0])
		if !strings.Contains(after, "TempSalesLine2P@1001 : TEMPORARY Record 37);") {
			t.Fatalf("expected TempSalesLine2P, got:\n%s", after)
		}
	})

	t.Run("30-char truncation keeps param suffix", func(t *testing.T) {
		marked := paramTestDoc(`    PROCEDURE Foo@1(VeryLongParameterName12345678P@1000 : t| Record 37);
    BEGIN
    END;

    BEGIN
    END.`)
		list := paramCompleteMarked(t, st, nil, "", marked, "")
		if len(list.Items) != 1 || list.Items[0].Label != "TEMPORARY" {
			t.Fatalf("items = %v, want single TEMPORARY", compLabels(list.Items))
		}
		after := varApplyCompletionItem(t, marked, list.Items[0])
		if !strings.Contains(after, "TempVeryLongParameterName1234P@1000 : TEMPORARY Record 37);") {
			t.Fatalf("unexpected 30-char Temp rename:\n%s", after)
		}
	})
}

func TestParamCompletionReturnType(t *testing.T) {
	st := varTestWorkspaceStore(t)

	t.Run("prefix bo adds trailing semicolon", func(t *testing.T) {
		marked := paramTestDoc(`    PROCEDURE Calc@1() : bo|
    BEGIN
    END;

    BEGIN
    END.`)
		list := paramCompleteMarked(t, st, nil, "", marked, "")
		item, ok := compFindItem(list.Items, "Boolean")
		if !ok {
			t.Fatalf("missing Boolean in %v", compLabels(list.Items))
		}
		after := varApplyTextEdit(t, marked, item.TextEdit)
		if !strings.Contains(after, "PROCEDURE Calc@1() : Boolean;\n") {
			t.Fatalf("unexpected return completion result:\n%s", after)
		}
	})

	t.Run("existing semicolon is not duplicated", func(t *testing.T) {
		marked := paramTestDoc(`    PROCEDURE Calc@1() : bo|;
    BEGIN
    END;

    BEGIN
    END.`)
		list := paramCompleteMarked(t, st, nil, "", marked, "")
		item, ok := compFindItem(list.Items, "Boolean")
		if !ok {
			t.Fatalf("missing Boolean in %v", compLabels(list.Items))
		}
		if item.TextEdit == nil || item.TextEdit.NewText != "Boolean" {
			t.Fatalf("Boolean TextEdit = %+v, want NewText %q", item.TextEdit, "Boolean")
		}
		after := varApplyTextEdit(t, marked, item.TextEdit)
		if !strings.Contains(after, "PROCEDURE Calc@1() : Boolean;\n") {
			t.Fatalf("unexpected return completion result:\n%s", after)
		}
	})

	t.Run("named return value", func(t *testing.T) {
		marked := paramTestDoc(`    PROCEDURE Calc@1() : Result@1000 : dec|;
    BEGIN
    END;

    BEGIN
    END.`)
		list := paramCompleteMarked(t, st, nil, "", marked, "")
		item, ok := compFindItem(list.Items, "Decimal")
		if !ok {
			t.Fatalf("missing Decimal in %v", compLabels(list.Items))
		}
		after := varApplyTextEdit(t, marked, item.TextEdit)
		if !strings.Contains(after, "PROCEDURE Calc@1() : Result@1000 : Decimal;\n") {
			t.Fatalf("unexpected named return result:\n%s", after)
		}
	})

	t.Run("colon without space gets leading space", func(t *testing.T) {
		marked := paramTestDoc(`    PROCEDURE Calc@1() :|
    BEGIN
    END;

    BEGIN
    END.`)
		list := paramCompleteMarked(t, st, nil, "", marked, "")
		item, ok := compFindItem(list.Items, "Boolean")
		if !ok {
			t.Fatalf("missing Boolean in %v", compLabels(list.Items))
		}
		if item.TextEdit == nil || item.TextEdit.NewText != " Boolean;" {
			t.Fatalf("Boolean TextEdit = %+v, want NewText %q", item.TextEdit, " Boolean;")
		}
		after := varApplyTextEdit(t, marked, item.TextEdit)
		if !strings.Contains(after, "PROCEDURE Calc@1() : Boolean;\n") {
			t.Fatalf("unexpected leading-space return result:\n%s", after)
		}
	})

	t.Run("disallowed return types are not offered", func(t *testing.T) {
		marked := paramTestDoc(`    PROCEDURE Calc@1() : |
    BEGIN
    END;

    BEGIN
    END.`)
		list := paramCompleteMarked(t, st, nil, "", marked, "")
		for _, allowed := range []string{"Boolean", "Integer", "Decimal", "Code", "Text", "Date", "Time", "DateTime", "Duration", "DateFormula", "BigInteger", "Guid", "Char", "Byte", "Variant", "RecordID", "Option"} {
			if _, ok := compFindItem(list.Items, allowed); !ok {
				t.Errorf("missing allowed return type %q in %v", allowed, compLabels(list.Items))
			}
		}
		for _, disallowed := range []string{"Record", "Codeunit", "Page", "Report", "XMLport", "Query", "TEMPORARY Record", "ARRAY", "TextConst", "Dialog", "File", "InStream", "OutStream", "BigText", "RecordRef", "FieldRef", "KeyRef"} {
			compRequireAbsent(t, list.Items, disallowed)
		}
	})
}

func TestParamCompletionSuffixConfig(t *testing.T) {
	st := varTestWorkspaceStore(t)

	const marked = `OBJECT Codeunit 50100 Param Demo
{
  CODE
  {
    PROCEDURE Foo@1(Record 37|);
    BEGIN
    END;

    BEGIN
    END.
  }
}
`

	t.Run("enabled by default uses P", func(t *testing.T) {
		list := paramCompleteMarked(t, st, nil, "", marked, "")
		item37, ok := compFindItem(list.Items, "37 Sales Line")
		if !ok {
			t.Fatalf("missing table 37 in %v", compLabels(list.Items))
		}
		after := varApplyTextEdit(t, marked, item37.TextEdit)
		if !strings.Contains(after, "${1:SalesLineP}@1000 : Record 37$0") {
			t.Fatalf("unexpected default suffix result:\n%s", after)
		}
	})

	t.Run("collision uses counter before P", func(t *testing.T) {
		doc := `OBJECT Codeunit 50100 Param Demo
{
  CODE
  {
    PROCEDURE Foo@1(SalesLineP@1000 : Record 37; Record 37|);
    BEGIN
    END;

    BEGIN
    END.
  }
}
`
		list := paramCompleteMarked(t, st, nil, "", doc, "")
		item37, ok := compFindItem(list.Items, "37 Sales Line")
		if !ok {
			t.Fatalf("missing table 37 in %v", compLabels(list.Items))
		}
		after := varApplyTextEdit(t, doc, item37.TextEdit)
		if !strings.Contains(after, "${1:SalesLine2P}@1001 : Record 37$0") {
			t.Fatalf("unexpected collision suffix result:\n%s", after)
		}
	})

	t.Run("30-char truncation keeps P", func(t *testing.T) {
		doc := `OBJECT Codeunit 50100 Param Demo
{
  CODE
  {
    PROCEDURE Foo@1(Record 50000|);
    BEGIN
    END;

    BEGIN
    END.
  }
}
`
		list := paramCompleteMarked(t, st, nil, "", doc, "")
		item, ok := compFindItem(list.Items, "50000 Very Long Sales Document Line Archive Entry")
		if !ok {
			t.Fatalf("missing table 50000 in %v", compLabels(list.Items))
		}
		after := varApplyTextEdit(t, doc, item.TextEdit)
		if !strings.Contains(after, "${1:VeryLongSalesDocumentLineArchP}@1000 : Record 50000$0") {
			t.Fatalf("unexpected 30-char suffix result:\n%s", after)
		}
	})

	t.Run("disabled in config omits P", func(t *testing.T) {
		cfg := config.Default()
		cfg.SetRuleEnabled(config.RuleParamSuffix, false)
		list := paramCompleteMarked(t, st, cfg, "", marked, "")
		item37, ok := compFindItem(list.Items, "37 Sales Line")
		if !ok {
			t.Fatalf("missing table 37 in %v", compLabels(list.Items))
		}
		after := varApplyTextEdit(t, marked, item37.TextEdit)
		if !strings.Contains(after, "${1:SalesLine}@1000 : Record 37$0") {
			t.Fatalf("unexpected disabled-suffix result:\n%s", after)
		}
	})

	t.Run("file under TEST omits P", func(t *testing.T) {
		list := paramCompleteMarked(t, st, nil, "file:///C:/work/TEST/param_completion_test.txt", marked, "")
		item37, ok := compFindItem(list.Items, "37 Sales Line")
		if !ok {
			t.Fatalf("missing table 37 in %v", compLabels(list.Items))
		}
		after := varApplyTextEdit(t, marked, item37.TextEdit)
		if !strings.Contains(after, "${1:SalesLine}@1000 : Record 37$0") {
			t.Fatalf("unexpected TEST exclude result:\n%s", after)
		}
	})

	for _, tc := range []struct {
		name string
		decl string
	}{
		{
			name: "Integration publisher omits P",
			decl: "[Integration]\n    PROCEDURE Foo@1(Record 37|);",
		},
		{
			name: "Business publisher omits P",
			decl: "[Business]\n    PROCEDURE Foo@1(Record 37|);",
		},
		{
			name: "EventSubscriber omits P",
			decl: "[EventSubscriber(ObjectType::Codeunit, 80, 'OnRun', '', false, false)]\n    LOCAL PROCEDURE Foo@1(Record 37|);",
		},
		{
			name: "EVENT declaration omits P",
			decl: "EVENT Foo@1(Record 37|);",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := paramTestDoc(`    ` + tc.decl + `
    BEGIN
    END;

    BEGIN
    END.`)
			list := paramCompleteMarked(t, st, nil, "", doc, "")
			item37, ok := compFindItem(list.Items, "37 Sales Line")
			if !ok {
				t.Fatalf("missing table 37 in %v", compLabels(list.Items))
			}
			after := varApplyTextEdit(t, doc, item37.TextEdit)
			if !strings.Contains(after, "${1:SalesLine}@1000 : Record 37$0") {
				t.Fatalf("unexpected event/excluded suffix result:\n%s", after)
			}
		})
	}
}

func TestParamCompletionFalsePositives(t *testing.T) {
	st := varTestWorkspaceStore(t)

	t.Run("semicolon trigger in BEGIN..END is empty", func(t *testing.T) {
		marked := paramTestDoc(`    PROCEDURE Foo@1();
    BEGIN
      x := 1;|
    END;

    BEGIN
    END.`)
		list := paramCompleteMarked(t, st, nil, "", marked, ";")
		if len(list.Items) != 0 {
			t.Fatalf("expected empty list, got %v", compLabels(list.Items))
		}
	})

	t.Run("semicolon trigger in VAR section is empty", func(t *testing.T) {
		marked := paramTestDoc(`    PROCEDURE Foo@1();
    VAR
      SalesLine@1000 : Record 37;|
    BEGIN
    END;

    BEGIN
    END.`)
		list := paramCompleteMarked(t, st, nil, "", marked, ";")
		if len(list.Items) != 0 {
			t.Fatalf("expected empty list, got %v", compLabels(list.Items))
		}
	})

	t.Run("semicolon trigger in property is empty", func(t *testing.T) {
		marked := `OBJECT Codeunit 50100 Param Demo
{
  PROPERTIES
  {
    OnRun=BEGIN
          END;|
  }
  CODE
  {
    BEGIN
    END.
  }
}
`
		list := paramCompleteMarked(t, st, nil, "", marked, ";")
		if len(list.Items) != 0 {
			t.Fatalf("expected empty list, got %v", compLabels(list.Items))
		}
	})

	t.Run("function call in BEGIN..END does not trigger param completion", func(t *testing.T) {
		marked := paramTestDoc(`    PROCEDURE Foo@1();
    BEGIN
      DoWork(rec|);
    END;

    BEGIN
    END.`)
		list := paramCompleteMarked(t, st, nil, "", marked, "")
		compRequireAbsent(t, list.Items, "RecordRef")
		compRequireAbsent(t, list.Items, "VAR")
	})

	t.Run("inside EventSubscriber attribute does not trigger param completion", func(t *testing.T) {
		marked := paramTestDoc(`    [EventSubscriber(ObjectType::Codeunit, |80, 'OnRun', '', false, false)]
    LOCAL PROCEDURE Foo@1();
    BEGIN
    END;

    BEGIN
    END.`)
		list := paramCompleteMarked(t, st, nil, "", marked, "")
		compRequireAbsent(t, list.Items, "RecordRef")
		compRequireAbsent(t, list.Items, "VAR")
	})

	t.Run("CASE label in body does not trigger return type completion", func(t *testing.T) {
		marked := paramTestDoc(`    PROCEDURE Foo@1();
    BEGIN
      CASE x OF
        1 : bo|
      END;
    END;

    BEGIN
    END.`)
		list := paramCompleteMarked(t, st, nil, "", marked, "")
		compRequireAbsent(t, list.Items, "Boolean")
		compRequireAbsent(t, list.Items, "Decimal")
	})

	t.Run("after procedure header semicolon does not trigger return type completion", func(t *testing.T) {
		marked := paramTestDoc(`    PROCEDURE Foo@1();|
    BEGIN
    END;

    BEGIN
    END.`)
		list := paramCompleteMarked(t, st, nil, "", marked, "")
		compRequireAbsent(t, list.Items, "Boolean")
		compRequireAbsent(t, list.Items, "Decimal")
	})

	t.Run("recovers in later procedure after unclosed BEGIN in earlier procedure", func(t *testing.T) {
		marked := paramTestDoc(`    PROCEDURE Broken@1();
    BEGIN
      IF TRUE THEN
        BEGIN

    PROCEDURE Second@2(Record 37|);
    BEGIN
    END;

    BEGIN
    END.`)
		list := paramCompleteMarked(t, st, nil, "", marked, "")
		item37, ok := compFindItem(list.Items, "37 Sales Line")
		if !ok {
			t.Fatalf("missing table 37 after unclosed BEGIN, got %v", compLabels(list.Items))
		}
		after := varApplyTextEdit(t, marked, item37.TextEdit)
		if !strings.Contains(after, "PROCEDURE Second@2(${1:SalesLineP}@1000 : Record 37$0);") {
			t.Fatalf("unexpected recovery result:\n%s", after)
		}
	})
}
