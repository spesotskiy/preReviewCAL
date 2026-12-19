package lsp

import (
	"strconv"
	"strings"
	"testing"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/config"
	"prereviewcal/internal/objectfile"
)

const csideIDCodeunitMissing = `OBJECT Codeunit 50100 CSide IDs
{
  OBJECT-PROPERTIES
  {
    Date=01.01.26;
    Time=12:00:00;
  }
  PROPERTIES
  {
    OnRun=VAR
            LocalRun : Integer;
          BEGIN
          END;

  }
  CODE
  {
    VAR
      GlobalA@1000 : Integer;
      GlobalB : Integer;
      Caption : TextConst 'ENU=Caption;RUS=Заголовок';

    PROCEDURE Calc@1(X@1000 : Integer;Y : Integer) Result : Decimal;
    VAR
      Tmp : Integer;
    BEGIN
    END;

    PROCEDURE Other(Z : Integer);
    BEGIN
    END;

    BEGIN
    END.
  }
}
`

const csideIDCodeunitMissingWant = `OBJECT Codeunit 50100 CSide IDs
{
  OBJECT-PROPERTIES
  {
    Date=01.01.26;
    Time=12:00:00;
  }
  PROPERTIES
  {
    OnRun=VAR
            LocalRun@1000 : Integer;
          BEGIN
          END;

  }
  CODE
  {
    VAR
      GlobalA@1000 : Integer;
      GlobalB@1001 : Integer;
      Caption@1002 : TextConst 'ENU=Caption;RUS=Заголовок';

    PROCEDURE Calc@1(X@1000 : Integer;Y@1001 : Integer) Result : Decimal;
    VAR
      Tmp@1002 : Integer;
    BEGIN
    END;

    PROCEDURE Other@2(Z@1000 : Integer);
    BEGIN
    END;

    BEGIN
    END.
  }
}
`

const csideIDCodeunitDup = `OBJECT Codeunit 50101 CSide Dups
{
  OBJECT-PROPERTIES
  {
    Date=01.01.26;
    Time=12:00:00;
  }
  PROPERTIES
  {
    OnRun=VAR
            RunA@1000 : Integer;
            RunB@1000 : Integer;
          BEGIN
          END;

  }
  CODE
  {
    VAR
      GlobalA@1000 : Integer;
      GlobalB@1000 : Integer;
      GlobalC@1001 : Integer;

    PROCEDURE Calc@1(X@1000 : Integer);
    VAR
      Tmp@1000 : Integer;
    BEGIN
    END;

    PROCEDURE Other@1(Y@1000 : Integer);
    BEGIN
    END;

    BEGIN
    END.
  }
}
`

const csideIDCodeunitDupWant = `OBJECT Codeunit 50101 CSide Dups
{
  OBJECT-PROPERTIES
  {
    Date=01.01.26;
    Time=12:00:00;
  }
  PROPERTIES
  {
    OnRun=VAR
            RunA@1000 : Integer;
            RunB@1001 : Integer;
          BEGIN
          END;

  }
  CODE
  {
    VAR
      GlobalA@1000 : Integer;
      GlobalB@1002 : Integer;
      GlobalC@1001 : Integer;

    PROCEDURE Calc@1(X@1000 : Integer);
    VAR
      Tmp@1001 : Integer;
    BEGIN
    END;

    PROCEDURE Other@2(Y@1000 : Integer);
    BEGIN
    END;

    BEGIN
    END.
  }
}
`

const csideIDTableSrc = `OBJECT Table 50102 CSide Table
{
  OBJECT-PROPERTIES
  {
    Date=01.01.26;
    Time=12:00:00;
  }
  PROPERTIES
  {
    OnInsert=VAR
               InsA@1000 : Integer;
               InsB@1000 : Integer;
             BEGIN
             END;

  }
  FIELDS
  {
    { 1   ;   ;No.                 ;Code20        ;OnValidate=VAR
                                                                ValA@1000 : Integer;
                                                                ValB@1000 : Integer;
                                                              BEGIN
                                                              END;
                                                               }

    { 1   ;   ;Name                ;Text50        }

    { 0   ;   ;Desc                ;Text50        }

    { 50000;  ;Amount              ;Decimal       }

  }
  KEYS
  {
    {    ;No.                                     ;Clustered=Yes }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`

const csideIDPageSrc = `OBJECT Page 50103 CSide Page
{
  OBJECT-PROPERTIES
  {
    Date=01.01.26;
    Time=12:00:00;
  }
  PROPERTIES
  {
    SourceTable=Table50102;
    PageType=List;
  }
  CONTROLS
  {
    { 1   ;0   ;Container ;
                ContainerType=ContentArea }

    { 2   ;1   ;Field     ;
                SourceExpr="No.";
                ID=3; }

    { 2   ;1   ;Field     ;
                SourceExpr=Name;
                ID=3; }

    { 0   ;1   ;Field     ;
                SourceExpr=Desc }

    { 1000000000;1;Field ;
                SourceExpr=Amount }

  }
  CODE
  {
    BEGIN
    END.
  }
}
`

const csideIDSingleSrc = `OBJECT Codeunit 50104 CSide Single
{
  OBJECT-PROPERTIES
  {
    Date=01.01.26;
    Time=12:00:00;
  }
  PROPERTIES
  {
  }
  CODE
  {
    VAR
      MyVarK@1000 : Integer;
      MyVarL : Integer;

    BEGIN
    END.
  }
}
`

const csideIDCyrillicSrc = `OBJECT Codeunit 50105 Пример
{
  OBJECT-PROPERTIES
  {
    Date=01.01.26;
    Time=12:00:00;
  }
  PROPERTIES
  {
  }
  CODE
  {
    VAR
      Итог@1000 : Integer;
      Сумма : Decimal;
      Текст : TextConst 'RUS=Привет мир';

    PROCEDURE Расчёт@1(Сумма@1000 : Decimal);
    VAR
      Остаток : Decimal;
    BEGIN
    END;

    BEGIN
    END.
  }
}
`

const csideIDCyrillicWant = `OBJECT Codeunit 50105 Пример
{
  OBJECT-PROPERTIES
  {
    Date=01.01.26;
    Time=12:00:00;
  }
  PROPERTIES
  {
  }
  CODE
  {
    VAR
      Итог@1000 : Integer;
      Сумма@1001 : Decimal;
      Текст@1002 : TextConst 'RUS=Привет мир';

    PROCEDURE Расчёт@1(Сумма@1000 : Decimal);
    VAR
      Остаток@1001 : Decimal;
    BEGIN
    END;

    BEGIN
    END.
  }
}
`

const csideIDCleanCodeunit = `OBJECT Codeunit 50106 CSide Clean
{
  OBJECT-PROPERTIES
  {
    Date=01.01.26;
    Time=12:00:00;
  }
  PROPERTIES
  {
    OnRun=VAR
            RunA@1000 : Integer;
          BEGIN
          END;

  }
  CODE
  {
    VAR
      GlobalA@1000 : Integer;
      Caption@1001 : TextConst 'ENU=Caption';

    PROCEDURE Calc@1(X@1000 : Integer;Y@1001 : Integer) Result : Decimal;
    VAR
      Tmp@1002 : Integer;
    BEGIN
    END;

    PROCEDURE Other@2(Z@1000 : Integer);
    BEGIN
    END;

    BEGIN
    END.
  }
}
`

const csideIDNamedReturnSrc = `OBJECT Codeunit 50107 CSide Return
{
  OBJECT-PROPERTIES
  {
    Date=01.01.26;
    Time=12:00:00;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE Calc@1(X@1000 : Integer) Result : Decimal;
    VAR
      Tmp@1001 : Integer;
    BEGIN
    END;

    BEGIN
    END.
  }
}
`

var csideIDNoRange = Range{}

func csideIDTestDoc(t *testing.T, text string, enc PositionEncoding) *docSemantic {
	t.Helper()
	bom := 0
	raw := text
	if strings.HasPrefix(raw, "\xef\xbb\xbf") {
		bom = 3
		raw = raw[3:]
	}
	head, _ := objectfile.SplitRawLayoutTail([]byte(raw))
	obj, err := objectfile.Parse(head)
	if err != nil {
		obj = nil
	}
	return &docSemantic{
		URI:      "file:///C:/work/csideid.txt",
		Path:     "C:/work/csideid.txt",
		Version:  1,
		Encoding: enc,
		BOM:      bom,
		Text:     text,
		Raw:      raw,
		Obj:      obj,
		Conv:     NewConverter(text, enc),
	}
}

func csideIDRangeOf(t *testing.T, text, needle string, enc PositionEncoding) Range {
	t.Helper()
	i := strings.Index(text, needle)
	if i < 0 {
		t.Fatalf("needle %q not found", needle)
	}
	conv := NewConverter(text, enc)
	return Range{Start: conv.OffsetToPosition(i), End: conv.OffsetToPosition(i + len(needle))}
}

func csideIDMustReplace(t *testing.T, s string, pairs ...string) string {
	t.Helper()
	for i := 0; i+1 < len(pairs); i += 2 {
		if strings.Count(s, pairs[i]) != 1 {
			t.Fatalf("fixture must contain %q exactly once", pairs[i])
		}
		s = strings.Replace(s, pairs[i], pairs[i+1], 1)
	}
	return s
}

func csideIDAssertEditsOrdered(t *testing.T, edits []TextEdit) {
	t.Helper()
	for i := 1; i < len(edits); i++ {
		if positionBefore(edits[i].Range.Start, edits[i-1].Range.End) {
			t.Fatalf("edits overlap or are unordered: %+v then %+v", edits[i-1], edits[i])
		}
	}
}

func csideIDAssertDeclsFilled(t *testing.T, scope string, decls []*cal.VarDecl) {
	t.Helper()
	for _, vd := range decls {
		if vd != nil && vd.ID == "" {
			t.Errorf("%s: declaration %s still has no @ID", scope, vd.Name)
		}
	}
}

// csideIDAssertClean re-parses text and fails when any ID scope still holds a
// missing or duplicate ID.
func csideIDAssertClean(t *testing.T, text string) {
	t.Helper()
	obj, err := objectfile.Parse([]byte(strings.TrimPrefix(text, "\xef\xbb\xbf")))
	if err != nil {
		t.Fatalf("re-parse failed: %v", err)
	}
	seen := make(map[string]bool)
	for _, e := range obj.AllElementIDs() {
		if e.Kind == "Object" {
			continue
		}
		if e.Kind == "Anchor" || e.Kind == "TextConst" {
			key := "Declaration|" + e.OwnerPath + "|" + strconv.Itoa(e.Value)
			if seen[key] {
				t.Errorf("duplicate @ID %d in %s", e.Value, e.OwnerPath)
			}
			seen[key] = true
			continue
		}
		key := e.Kind + "|" + e.OwnerPath + "|" + strconv.Itoa(e.Value)
		if e.Value <= 0 || seen[key] {
			t.Errorf("duplicate or zero ElementID %s %d in %s", e.Kind, e.Value, e.OwnerPath)
		}
		seen[key] = true
	}

	cs := obj.CodeSection()
	if cs != nil {
		procIDs := make(map[string]bool)
		for _, p := range cs.Procedures {
			if p.IsEvent {
				continue
			}
			if p.ID == "" || procIDs[p.ID] {
				t.Errorf("procedure %s has missing or duplicate @ID %q", p.Name, p.ID)
			}
			procIDs[p.ID] = true
			csideIDAssertDeclsFilled(t, p.Name, p.Params)
			if p.LocalVars != nil {
				csideIDAssertDeclsFilled(t, p.Name, p.LocalVars.Decls)
			}
		}
		if cs.GlobalVars != nil {
			csideIDAssertDeclsFilled(t, "CODE", cs.GlobalVars.Decls)
		}
	}
	for _, tr := range obj.Triggers {
		if td := obj.ParseTrigger(tr); td.LocalVars != nil {
			csideIDAssertDeclsFilled(t, tr.OwnerKey, td.LocalVars.Decls)
		}
	}
}

// csideIDAssertNoActions checks idempotency: a second pass over the fixed text
// must offer nothing.
func csideIDAssertNoActions(t *testing.T, text string, enc PositionEncoding, cfg *config.Config) {
	t.Helper()
	doc := csideIDTestDoc(t, text, enc)
	whole := Range{End: Position{Line: 1 << 20}}
	if got := csideAssignIDActions(doc, whole, cfg); len(got) != 0 {
		t.Fatalf("second pass returned %d actions, want 0: %+v", len(got), got)
	}
}

func csideIDAssertQuickFix(t *testing.T, a CodeAction, uri string) []TextEdit {
	t.Helper()
	if a.Kind != CodeActionKindQuickFix {
		t.Fatalf("kind = %q, want %q", a.Kind, CodeActionKindQuickFix)
	}
	if a.Edit == nil || len(a.Edit.Changes) != 1 {
		t.Fatalf("action %q must carry one document edit, got %+v", a.Title, a.Edit)
	}
	edits := a.Edit.Changes[uri]
	if len(edits) == 0 {
		t.Fatalf("action %q has no edits for %s", a.Title, uri)
	}
	csideIDAssertEditsOrdered(t, edits)
	return edits
}

func TestCSideAssignIDsMissingDeclarationsAndProcedures(t *testing.T) {
	doc := csideIDTestDoc(t, csideIDCodeunitMissing, PositionEncodingUTF16)
	actions := csideAssignIDActions(doc, csideIDNoRange, nil)
	if len(actions) != 1 {
		t.Fatalf("actions = %d, want 1 document-wide action: %+v", len(actions), actions)
	}
	if actions[0].Title != "Назначить свободные @ID / ElementID во всём объекте" {
		t.Fatalf("title = %q", actions[0].Title)
	}
	edits := csideIDAssertQuickFix(t, actions[0], doc.URI)
	if len(edits) != 7 {
		t.Fatalf("edits = %d, want 7 (LocalRun, GlobalB, Caption, Other, Z, Y, Tmp)", len(edits))
	}
	got := applyLSPEdits(t, csideIDCodeunitMissing, edits, PositionEncodingUTF16)
	if got != csideIDCodeunitMissingWant {
		t.Fatalf("fixed text mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", got, csideIDCodeunitMissingWant)
	}
	csideIDAssertClean(t, got)
	csideIDAssertNoActions(t, got, PositionEncodingUTF16, nil)
}

func TestCSideAssignIDsDuplicateDeclarationsAndProcedures(t *testing.T) {
	doc := csideIDTestDoc(t, csideIDCodeunitDup, PositionEncodingUTF8)
	actions := csideAssignIDActions(doc, csideIDNoRange, config.Default())
	if len(actions) != 1 {
		t.Fatalf("actions = %d, want 1: %+v", len(actions), actions)
	}
	edits := csideIDAssertQuickFix(t, actions[0], doc.URI)
	if len(edits) != 4 {
		t.Fatalf("edits = %d, want 4 (RunB, GlobalB, Tmp, Other)", len(edits))
	}
	got := applyLSPEdits(t, csideIDCodeunitDup, edits, PositionEncodingUTF8)
	if got != csideIDCodeunitDupWant {
		t.Fatalf("fixed text mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", got, csideIDCodeunitDupWant)
	}
	csideIDAssertClean(t, got)
	csideIDAssertNoActions(t, got, PositionEncodingUTF8, nil)
}

func TestCSideAssignIDsTableFieldsTriggersAndControls(t *testing.T) {
	doc := csideIDTestDoc(t, csideIDTableSrc, PositionEncodingUTF16)
	actions := csideAssignIDActions(doc, csideIDNoRange, nil)
	if len(actions) != 1 {
		t.Fatalf("table actions = %d, want 1", len(actions))
	}
	got := applyLSPEdits(t, csideIDTableSrc, csideIDAssertQuickFix(t, actions[0], doc.URI), PositionEncodingUTF16)
	want := csideIDMustReplace(t, csideIDTableSrc,
		"InsB@1000", "InsB@1001",
		"ValB@1000", "ValB@1001",
		"{ 1   ;   ;Name", "{ 50001   ;   ;Name",
		"{ 0   ;   ;Desc", "{ 50002   ;   ;Desc",
	)
	if got != want {
		t.Fatalf("table fixed text mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", got, want)
	}
	csideIDAssertClean(t, got)
	csideIDAssertNoActions(t, got, PositionEncodingUTF16, nil)

	pageDoc := csideIDTestDoc(t, csideIDPageSrc, PositionEncodingUTF16)
	pageActions := csideAssignIDActions(pageDoc, csideIDNoRange, nil)
	if len(pageActions) != 1 {
		t.Fatalf("page actions = %d, want 1", len(pageActions))
	}
	pageEdits := csideIDAssertQuickFix(t, pageActions[0], pageDoc.URI)
	if len(pageEdits) != 3 {
		t.Fatalf("page edits = %d, want 3 (duplicate Control, zero Control, duplicate ID=)", len(pageEdits))
	}
	pageGot := applyLSPEdits(t, csideIDPageSrc, pageEdits, PositionEncodingUTF16)
	pageWant := csideIDMustReplace(t, csideIDPageSrc,
		"SourceExpr=Name;\n                ID=3; }", "SourceExpr=Name;\n                ID=1000; }",
		"{ 2   ;1   ;Field     ;\n                SourceExpr=Name;", "{ 1000000001   ;1   ;Field     ;\n                SourceExpr=Name;",
		"{ 0   ;1   ;Field", "{ 1000000002   ;1   ;Field",
	)
	if pageGot != pageWant {
		t.Fatalf("page fixed text mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", pageGot, pageWant)
	}
	csideIDAssertClean(t, pageGot)
	csideIDAssertNoActions(t, pageGot, PositionEncodingUTF16, nil)
}

func TestCSideAssignIDsFieldRangeFromConfiguration(t *testing.T) {
	src := csideIDMustReplace(t, csideIDTableSrc, "{ 50000;  ;Amount", "{ 60003;  ;Amount")
	cfg := config.Default()
	cfg.Uniqueness.ObjectIDRanges = map[string]string{"Default": "60000-60010"}

	doc := csideIDTestDoc(t, src, PositionEncodingUTF16)
	actions := csideAssignIDActions(doc, csideIDNoRange, cfg)
	if len(actions) != 1 {
		t.Fatalf("actions = %d, want 1", len(actions))
	}
	got := applyLSPEdits(t, src, csideIDAssertQuickFix(t, actions[0], doc.URI), PositionEncodingUTF16)
	want := csideIDMustReplace(t, src,
		"InsB@1000", "InsB@1001",
		"ValB@1000", "ValB@1001",
		"{ 1   ;   ;Name", "{ 60004   ;   ;Name",
		"{ 0   ;   ;Desc", "{ 60005   ;   ;Desc",
	)
	if got != want {
		t.Fatalf("configured range fixed text mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", got, want)
	}
	csideIDAssertClean(t, got)
	csideIDAssertNoActions(t, got, PositionEncodingUTF16, cfg)
}

func TestCSideAssignIDsSingleItemAndDocumentWideActions(t *testing.T) {
	doc := csideIDTestDoc(t, csideIDSingleSrc, PositionEncodingUTF16)

	onItem := csideAssignIDActions(doc, csideIDRangeOf(t, csideIDSingleSrc, "MyVarL : Integer", PositionEncodingUTF16), nil)
	if len(onItem) != 1 || onItem[0].Title != "Назначить свободный @ID для 'MyVarL'" {
		t.Fatalf("cursor on MyVarL: actions = %+v, want one RUS targeted action", onItem)
	}
	got := applyLSPEdits(t, csideIDSingleSrc, csideIDAssertQuickFix(t, onItem[0], doc.URI), PositionEncodingUTF16)
	if want := strings.Replace(csideIDSingleSrc, "MyVarL :", "MyVarL@1001 :", 1); got != want {
		t.Fatalf("targeted fix = %q, want %q", got, want)
	}

	elsewhere := csideAssignIDActions(doc, csideIDNoRange, config.Default())
	if len(elsewhere) != 1 || elsewhere[0].Title != "Назначить свободные @ID / ElementID во всём объекте" {
		t.Fatalf("cursor elsewhere: actions = %+v, want one document-wide RUS action", elsewhere)
	}

	enCfg := config.Default()
	enCfg.Language = config.LanguageENU
	enOnItem := csideAssignIDActions(doc, csideIDRangeOf(t, csideIDSingleSrc, "MyVarL : Integer", PositionEncodingUTF16), enCfg)
	if len(enOnItem) != 1 || enOnItem[0].Title != "Assign free @ID to 'MyVarL'" {
		t.Fatalf("ENU cursor on MyVarL: actions = %+v", enOnItem)
	}
	enElsewhere := csideAssignIDActions(doc, csideIDNoRange, enCfg)
	if len(enElsewhere) != 1 || enElsewhere[0].Title != "Assign all free @ID / ElementIDs in object" {
		t.Fatalf("ENU document-wide: actions = %+v", enElsewhere)
	}
}

func TestCSideAssignIDsTargetedActionsAmongSeveralItems(t *testing.T) {
	doc := csideIDTestDoc(t, csideIDCodeunitMissing, PositionEncodingUTF16)
	r := csideIDRangeOf(t, csideIDCodeunitMissing, "Tmp : Integer", PositionEncodingUTF16)
	actions := csideAssignIDActions(doc, r, nil)
	if len(actions) != 2 {
		t.Fatalf("actions = %d, want targeted + document-wide", len(actions))
	}
	if actions[0].Title != "Назначить свободный @ID для 'Tmp'" {
		t.Fatalf("first title = %q, want the targeted action", actions[0].Title)
	}
	targeted := csideIDAssertQuickFix(t, actions[0], doc.URI)
	if len(targeted) != 1 || targeted[0].NewText != "@1002" {
		t.Fatalf("targeted edits = %+v, want one insertion of @1002", targeted)
	}
	if targeted[0].Range.Start != targeted[0].Range.End {
		t.Fatalf("targeted insertion must be zero-width, got %+v", targeted[0].Range)
	}
	if all := csideIDAssertQuickFix(t, actions[1], doc.URI); len(all) != 7 {
		t.Fatalf("document-wide edits = %d, want 7", len(all))
	}
}

func TestCSideAssignIDsEncodingBOMCyrillicAndLineEndings(t *testing.T) {
	for _, enc := range []PositionEncoding{PositionEncodingUTF16, PositionEncodingUTF8} {
		for _, bom := range []string{"", "\xef\xbb\xbf"} {
			for eolName, eol := range map[string]string{"LF": "\n", "CRLF": "\r\n"} {
				name := string(enc) + " bom=" + strconv.FormatBool(bom != "") + " eol=" + eolName
				t.Run(name, func(t *testing.T) {
					text := bom + strings.ReplaceAll(csideIDCyrillicSrc, "\n", eol)
					want := bom + strings.ReplaceAll(csideIDCyrillicWant, "\n", eol)
					doc := csideIDTestDoc(t, text, enc)
					r := csideIDRangeOf(t, text, "Остаток", enc)
					actions := csideAssignIDActions(doc, r, nil)
					if len(actions) != 2 {
						t.Fatalf("actions = %d, want targeted + document-wide", len(actions))
					}
					if got := csideIDAssertQuickFix(t, actions[0], doc.URI); len(got) != 1 || got[0].NewText != "@1001" {
						t.Fatalf("targeted edit = %+v, want @1001 for Остаток", got)
					}
					edits := csideIDAssertQuickFix(t, actions[1], doc.URI)
					if len(edits) != 3 {
						t.Fatalf("document-wide edits = %d, want 3", len(edits))
					}
					got := applyLSPEdits(t, text, edits, enc)
					if got != want {
						t.Fatalf("fixed text mismatch:\n--- GOT ---\n%q\n--- WANT ---\n%q", got, want)
					}
					csideIDAssertClean(t, got)
					csideIDAssertNoActions(t, got, enc, nil)
				})
			}
		}
	}
}

func TestCSideAssignIDsNoFalsePositives(t *testing.T) {
	clean := csideIDTestDoc(t, csideIDCleanCodeunit, PositionEncodingUTF16)
	if actions := csideAssignIDActions(clean, csideIDNoRange, nil); len(actions) != 0 {
		t.Fatalf("fully numbered object returned %d actions, want 0: %+v", len(actions), actions)
	}

	named := csideIDTestDoc(t, csideIDNamedReturnSrc, PositionEncodingUTF16)
	if actions := csideAssignIDActions(named, csideIDNoRange, nil); len(actions) != 0 {
		t.Fatalf("named return variable returned %d actions, want 0: %+v", len(actions), actions)
	}

	withMissingParam := csideIDMustReplace(t, csideIDNamedReturnSrc, "(X@1000 : Integer) Result", "(X@1000 : Integer;Y : Integer) Result")
	doc := csideIDTestDoc(t, withMissingParam, PositionEncodingUTF16)
	actions := csideAssignIDActions(doc, csideIDNoRange, nil)
	if len(actions) != 1 {
		t.Fatalf("actions = %d, want 1", len(actions))
	}
	got := applyLSPEdits(t, withMissingParam, csideIDAssertQuickFix(t, actions[0], doc.URI), PositionEncodingUTF16)
	want := csideIDMustReplace(t, withMissingParam, "Y : Integer", "Y@1002 : Integer")
	if got != want || !strings.Contains(got, "Result : Decimal;") {
		t.Fatalf("named return must stay untouched:\n%s", got)
	}
	csideIDAssertClean(t, got)
	csideIDAssertNoActions(t, got, PositionEncodingUTF16, nil)
}

func TestCSideAssignIDsNilAndUnparseableDocuments(t *testing.T) {
	if actions := csideAssignIDActions(nil, csideIDNoRange, nil); len(actions) != 0 {
		t.Fatalf("nil doc returned %d actions", len(actions))
	}
	if actions := csideAssignIDActions(&docSemantic{Conv: NewConverter("", PositionEncodingUTF16)}, csideIDNoRange, nil); len(actions) != 0 {
		t.Fatalf("doc without Obj returned %d actions", len(actions))
	}
	broken := csideIDTestDoc(t, "this is not a NAV object\n", PositionEncodingUTF16)
	if broken.Obj != nil {
		t.Fatalf("broken text must not parse")
	}
	if actions := csideAssignIDActions(broken, csideIDNoRange, nil); len(actions) != 0 {
		t.Fatalf("unparseable doc returned %d actions", len(actions))
	}
}
