package mrdesc

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

const sampleTableBefore = `OBJECT Table 36 Sales Header
{
  OBJECT-PROPERTIES
  {
    Date=01.01.26;
    Time=12:00:00;
    Version List=NAVW110.00;
  }
  PROPERTIES
  {
  }
  FIELDS
  {
    { 1   ;   ;Document Type       ;Option        ;OptionString=Quote,Order }
    { 2   ;   ;Sell-to Customer No.;Code20        ;OnValidate=BEGIN
                                                                MESSAGE('Old');
                                                              END;
                                                               }
  }
  KEYS
  {
    {    ;Document Type                           ;Clustered=Yes }
  }
  FIELDGROUPS
  {
  }
  CODE
  {

    PROCEDURE CheckCreditLimit@1(CustomerNo@1000 : Code[20]);
    BEGIN
      EXIT;
    END;

    BEGIN
    END.
  }
}
`

const sampleTableAfter = `OBJECT Table 36 Sales Header
{
  OBJECT-PROPERTIES
  {
    Date=02.01.26;
    Time=12:00:00;
    Version List=NAVW110.00;
  }
  PROPERTIES
  {
  }
  FIELDS
  {
    { 1   ;   ;Document Type       ;Option        ;OptionString=Quote,Order }
    { 2   ;   ;Sell-to Customer No.;Code20        ;OnValidate=BEGIN
                                                                MESSAGE('New');
                                                              END;
                                                               }
    { 50100;  ;Skip Credit Check   ;Boolean        }
  }
  KEYS
  {
    {    ;Document Type                           ;Clustered=Yes }
    {    ;Document Type,Skip Credit Check          }
  }
  FIELDGROUPS
  {
  }
  CODE
  {

    PROCEDURE CheckCreditLimit@1(CustomerNo@1000 : Code[20];Silent@1001 : Boolean);
    BEGIN
      IF NOT Silent THEN
        EXIT;
    END;

    BEGIN
    END.
  }
}
`

const sampleNewCodeunit = `OBJECT Codeunit 50020 Sales Credit Check Mgt.
{
  OBJECT-PROPERTIES
  {
    Date=02.01.26;
    Time=12:00:00;
  }
  PROPERTIES
  {
  }
  CODE
  {
    VAR
      CreditErr@1000 : TextConst 'ENU=Credit limit exceeded;RUS=Превышен кредитный лимит';

    PROCEDURE ValidateOrder@1(SalesHeader@1000 : Record 36);
    BEGIN
    END;

    LOCAL PROCEDURE CalcExposure@2(CustomerNo@1000 : Code[20]) : Decimal;
    BEGIN
      EXIT(0);
    END;

    [Integration]
    PROCEDURE OnBeforeCheckCreditLimit@3(VAR SalesHeader@1000 : Record 36;VAR IsHandled@1001 : Boolean);
    BEGIN
    END;

    [EventSubscriber(Codeunit,80,OnBeforePostSalesDoc,'',false,false)]
    LOCAL PROCEDURE HandleOnBeforePostSalesDoc@4(VAR SalesHeader@1000 : Record 36);
    BEGIN
    END;

    BEGIN
    END.
  }
}
`

// Templates for the fixtures of the tests below. Each %s receives the body of
// one section; the layout follows the NAV 2017 text export.
const (
	tableTemplate = `OBJECT Table 50200 Test Table
{
  OBJECT-PROPERTIES
  {
    Date=01.01.26;
    Time=12:00:00;
  }
  PROPERTIES
  {
  }
  FIELDS
  {
%s  }
  KEYS
  {
%s  }
  FIELDGROUPS
  {
  }
  CODE
  {
%s
    BEGIN
    END.
  }
}
`

	codeunitTemplate = `OBJECT Codeunit 50020 Sales Credit Check Mgt.
{
  OBJECT-PROPERTIES
  {
    Date=01.01.26;
    Time=12:00:00;
  }
  PROPERTIES
  {
%s  }
  CODE
  {
%s
    BEGIN
    END.
  }
}
`

	pageTemplate = `OBJECT Page 50100 Sales Card Test
{
  OBJECT-PROPERTIES
  {
    Date=01.01.26;
    Time=12:00:00;
  }
  PROPERTIES
  {
%s  }
  CONTROLS
  {
%s  }
  CODE
  {
    VAR
    BEGIN
    END.
  }
}
`

	reportTemplate = `OBJECT Report 50102 Test Report
{
  OBJECT-PROPERTIES
  {
    Date=01.01.26;
    Time=12:00:00;
  }
  PROPERTIES
  {
  }
  DATASET
  {
%s  }
  REQUESTPAGE
  {
    PROPERTIES
    {
    }
    CONTROLS
    {
%s    }
  }
  LABELS
  {
%s  }
  CODE
  {
    VAR
    BEGIN
    END.
  }
  RDLDATA
  {
%s  }
}
`

	xmlportTemplate = `OBJECT XMLport 50103 Test Export
{
  OBJECT-PROPERTIES
  {
    Date=01.01.26;
    Time=12:00:00;
  }
  PROPERTIES
  {
  }
  ELEMENTS
  {
%s  }
  CODE
  {
    VAR
    BEGIN
    END.
  }
}
`
)

const tableFieldsBefore = `    { 1   ;   ;Document Type       ;Option        ;OptionString=Quote,Order }
    { 2   ;   ;Sell-to Customer No.;Code20        ;OnValidate=BEGIN
                                                                MESSAGE('Old');
                                                              END;
                                                               }
    { 20  ;   ;Old Field           ;Text50        }
    { 30  ;   ;Changed Enabled     ;Integer       }
    { 40  ;   ;Opt Field           ;Option        ;OptionString=A,B }
    { 50  ;   ;Rel Field           ;Code20        ;TableRelation=Customer }
    { 60  ;   ;Trig Field          ;Integer       }
`

const tableFieldsAfter = `    { 1   ;   ;Document Type       ;Option        ;OptionString=Quote,Order }
    { 2   ;   ;Sell-to Customer No.;Code20        ;OnValidate=BEGIN
                                                                MESSAGE('New');
                                                              END;
                                                               }
    { 9   ;   ;Nine                ;Integer       }
    { 10  ;   ;Ten                 ;Integer       }
    { 30  ;No ;Changed Enabled     ;Integer       }
    { 40  ;   ;Opt Field           ;Option        ;OptionString=A,B,C }
    { 50  ;   ;Rel Field           ;Code20        ;TableRelation=Vendor }
    { 60  ;   ;Trig Field          ;Integer       ;OnValidate=BEGIN
                                                                EXIT;
                                                              END;
                                                               }
    { 50100;  ;Skip Credit Check   ;Boolean       }
`

const codeunitProcsBefore = `    PROCEDURE ValidateOrder@1(SalesHeader@1000 : Record 36);
    BEGIN
      EXIT;
    END;

    PROCEDURE CheckLimit@2(Amount@1000 : Decimal);
    BEGIN
    END;

    LOCAL PROCEDURE Helper@3();
    BEGIN
    END;

    PROCEDURE Removed@4();
    BEGIN
    END;
`

const codeunitProcsAfter = `    PROCEDURE ValidateOrder@1(SalesHeader@1000 : Record 36);
    BEGIN
      IF SalesHeader.Status = 0 THEN
        EXIT;
    END;

    PROCEDURE CheckLimit@2(Amount@1000 : Decimal;Silent@1001 : Boolean);
    BEGIN
    END;

    PROCEDURE NewPublic@5();
    BEGIN
    END;

    LOCAL PROCEDURE NewLocal@6();
    BEGIN
    END;
`

const codeunitEventsBefore = `    VAR
      CreditErr@1000 : TextConst 'ENU=Credit limit exceeded;RUS=Превышен кредитный лимит';
      OldVar@1001 : Integer;

    [Integration]
    PROCEDURE OnBeforeCheck@3(VAR SalesHeader@1000 : Record 36;VAR IsHandled@1001 : Boolean);
    BEGIN
    END;

    [Business]
    PROCEDURE OnAfterPost@4();
    BEGIN
    END;

    [EventSubscriber(Codeunit,80,OnBeforePostSalesDoc,'',false,false)]
    LOCAL PROCEDURE HandleX@5(VAR SalesHeader@1000 : Record 36);
    BEGIN
    END;
`

const codeunitEventsAfter = `    VAR
      CreditErr@1000 : TextConst 'ENU=Credit limit exceeded;RUS=Превышен кредитный лимит';
      NewVar@1002 : Decimal;
      Msg@1003 : TextConst 'ENU=Hello';

    [Integration]
    PROCEDURE OnBeforeCheck@3(VAR SalesHeader@1000 : Record 36;VAR IsHandled@1001 : Boolean;Silent@1002 : Boolean);
    BEGIN
    END;

    [Business]
    PROCEDURE OnAfterPost@4();
    BEGIN
      MESSAGE('done');
    END;

    [Integration]
    PROCEDURE OnNewEvent@6();
    BEGIN
    END;
`

// buildModified runs Build on one modified C/AL object and returns its summary.
func buildModified(t *testing.T, before, after string) ObjectSummary {
	t.Helper()
	s := Build([]ChangeEntry{{
		Status:  StatusModified,
		OldPath: "objects/test.txt",
		NewPath: "objects/test.txt",
		Before:  []byte(before),
		After:   []byte(after),
	}})
	if len(s.Objects) != 1 || len(s.OtherFiles) != 0 {
		t.Fatalf("expected one C/AL object, got %d objects and %d other files", len(s.Objects), len(s.OtherFiles))
	}
	return s.Objects[0]
}

func assertItems(t *testing.T, section string, got, want []ItemChange) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s mismatch\n got: %+v\nwant: %+v", section, got, want)
	}
}

func assertStrings(t *testing.T, section string, got, want []string) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s mismatch\n got: %q\nwant: %q", section, got, want)
	}
}

func headerOnlyObject(kind string, id int, name string) string {
	return fmt.Sprintf("OBJECT %s %d %s\n{\n  OBJECT-PROPERTIES\n  {\n    Date=01.01.26;\n    Time=12:00:00;\n  }\n  PROPERTIES\n  {\n  }\n  CODE\n  {\n    VAR\n    BEGIN\n    END.\n  }\n}\n", kind, id, name)
}

func TestTableFieldChanges(t *testing.T) {
	keys := "    {    ;Document Type                           ;Clustered=Yes }\n"
	before := fmt.Sprintf(tableTemplate, tableFieldsBefore, keys, "")
	after := fmt.Sprintf(tableTemplate, tableFieldsAfter, keys, "")
	obj := buildModified(t, before, after)

	assertItems(t, "Fields", obj.Fields, []ItemChange{
		{Action: "modified", Label: "`2 \"Sell-to Customer No.\"` (`Code20`)", Detail: "`OnValidate`"},
		{Action: "added", Label: "`9 Nine` (`Integer`)", PublicInterface: true},
		{Action: "added", Label: "`10 Ten` (`Integer`)", PublicInterface: true},
		{Action: "removed", Label: "`20 \"Old Field\"` (`Text50`)", PublicInterface: true},
		{Action: "modified", Label: "`30 \"Changed Enabled\"` (`Integer`)", PublicInterface: true},
		{Action: "modified", Label: "`40 \"Opt Field\"` (`Option`)", PublicInterface: true},
		{Action: "modified", Label: "`50 \"Rel Field\"` (`Code20`)"},
		{Action: "modified", Label: "`60 \"Trig Field\"` (`Integer`)", Detail: "`OnValidate`"},
		{Action: "added", Label: "`50100 \"Skip Credit Check\"` (`Boolean`)", PublicInterface: true},
	})
	assertItems(t, "Keys", obj.Keys, nil)
	assertItems(t, "Triggers", obj.Triggers, nil)
	assertItems(t, "Procedures", obj.Procedures, nil)
	if obj.PublicCount != 6 {
		t.Errorf("PublicCount = %d, want 6", obj.PublicCount)
	}
}

func TestTableKeyChanges(t *testing.T) {
	keysBefore := "    {    ;Document Type                           ;Clustered=Yes }\n" +
		"    {    ;Sell-to Customer No.                    }\n" +
		"    {    ;Old Key Field                           }\n"
	keysAfter := "    {    ;Document Type                           ;Clustered=No }\n" +
		"    {    ;Sell-to Customer No.                    ;Enabled=No }\n" +
		"    {    ;Document Type,Skip Credit Check         }\n"
	before := fmt.Sprintf(tableTemplate, "", keysBefore, "")
	after := fmt.Sprintf(tableTemplate, "", keysAfter, "")
	obj := buildModified(t, before, after)

	assertItems(t, "Keys", obj.Keys, []ItemChange{
		{Action: "modified", Label: "`\"Document Type\"`"},
		{Action: "modified", Label: "`\"Sell-to Customer No.\"`"},
		{Action: "removed", Label: "`\"Old Key Field\"`"},
		{Action: "added", Label: "`\"Document Type\",\"Skip Credit Check\"`"},
	})
	assertItems(t, "Fields", obj.Fields, nil)
	if obj.PublicCount != 0 {
		t.Errorf("PublicCount = %d, want 0", obj.PublicCount)
	}
}

func TestCodeunitProcedureChanges(t *testing.T) {
	before := fmt.Sprintf(codeunitTemplate, "", codeunitProcsBefore)
	after := fmt.Sprintf(codeunitTemplate, "", codeunitProcsAfter)
	obj := buildModified(t, before, after)

	assertItems(t, "Procedures", obj.Procedures, []ItemChange{
		{Action: "modified", Label: "`ValidateOrder`"},
		{Action: "modified", Label: "`CheckLimit`", PublicSignatureDiff: true},
		{Action: "added", Label: "`NewPublic`", PublicInterface: true},
		{Action: "added", Label: "`LOCAL NewLocal`"},
		{Action: "removed", Label: "`LOCAL Helper`"},
		{Action: "removed", Label: "`Removed`", PublicInterface: true},
	})
	assertItems(t, "Events", obj.Events, nil)
	if obj.PublicCount != 3 {
		t.Errorf("PublicCount = %d, want 3", obj.PublicCount)
	}
}

func TestCodeunitEventsAndGlobals(t *testing.T) {
	before := fmt.Sprintf(codeunitTemplate, "", codeunitEventsBefore)
	after := fmt.Sprintf(codeunitTemplate, "", codeunitEventsAfter)
	obj := buildModified(t, before, after)

	assertItems(t, "Events", obj.Events, []ItemChange{
		{Action: "modified", Label: "`[IntegrationEvent] OnBeforeCheck`", PublicSignatureDiff: true},
		{Action: "modified", Label: "`[BusinessEvent] OnAfterPost`"},
		{Action: "added", Label: "`[IntegrationEvent] OnNewEvent`", PublicInterface: true},
		{Action: "removed", Label: "`[EventSubscriber] HandleX` (Codeunit 80)"},
	})
	assertItems(t, "Globals", obj.Globals, []ItemChange{
		{Action: "added", Label: "`NewVar` (`Decimal`)"},
		{Action: "added", Label: "`TextConst Msg`"},
		{Action: "removed", Label: "`OldVar` (`Integer`)"},
	})
	assertItems(t, "Procedures", obj.Procedures, nil)
	if obj.PublicCount != 2 {
		t.Errorf("PublicCount = %d, want 2", obj.PublicCount)
	}
}

func TestCodeunitTriggerChange(t *testing.T) {
	before := fmt.Sprintf(codeunitTemplate, "    OnRun=BEGIN\n      MESSAGE('a');\n    END;\n", "")
	after := fmt.Sprintf(codeunitTemplate, "    OnRun=BEGIN\n      MESSAGE('b');\n    END;\n", "")
	obj := buildModified(t, before, after)

	assertItems(t, "Triggers", obj.Triggers, []ItemChange{
		{Action: "modified", Label: "`OnRun`"},
	})
	assertStrings(t, "OtherSecs", obj.OtherSecs, nil)
}

func TestPageControlsActionsAndTriggers(t *testing.T) {
	propsBefore := `    SourceTable=Table36;
    OnOpenPage=BEGIN
                 MESSAGE('open');
               END;
    ActionList=ACTIONS
    {
      { 1   ;0   ;ActionContainer;
                  ActionContainerType=ActionItems }
      { 2   ;1   ;Action    ;
                  Name=Post;
                  OnAction=BEGIN
                             MESSAGE('post');
                           END;
                            }
      { 3   ;1   ;Action    ;
                  Name=Gamma }
    }
`
	propsAfter := `    SourceTable=Table36;
    OnOpenPage=BEGIN
                 MESSAGE('close');
               END;
    ActionList=ACTIONS
    {
      { 1   ;0   ;ActionContainer;
                  ActionContainerType=ActionItems }
      { 4   ;1   ;Action    ;
                  Name=Zeta }
      { 5   ;1   ;Action    ;
                  Name=Alpha }
      { 2   ;1   ;Action    ;
                  Name=Post;
                  OnAction=BEGIN
                             MESSAGE('post2');
                           END;
                            }
    }
`
	controlsBefore := `    { 1   ;0   ;Container ;
                ContainerType=ContentArea }
    { 2   ;1   ;Field     ;
                Name=CustomerNo;
                SourceExpr=Customer;
                OnValidate=BEGIN
                             MESSAGE('v1');
                           END;
                            }
    { 3   ;1   ;Field     ;
                Name=OldField;
                SourceExpr=Old }
    { 4   ;1   ;Part      ;
                Name=SalesLines;
                PagePartID=Page50101 }
`
	controlsAfter := `    { 1   ;0   ;Container ;
                ContainerType=ContentArea }
    { 2   ;1   ;Field     ;
                Name=CustomerNo;
                SourceExpr=Customer;
                OnValidate=BEGIN
                             MESSAGE('v1');
                           END;
                            }
    { 4   ;1   ;Part      ;
                Name=SalesLines;
                PagePartID=Page50102 }
    { 5   ;1   ;Field     ;
                Name=NewField;
                SourceExpr=New }
`
	before := fmt.Sprintf(pageTemplate, propsBefore, controlsBefore)
	after := fmt.Sprintf(pageTemplate, propsAfter, controlsAfter)
	obj := buildModified(t, before, after)

	assertItems(t, "Controls", obj.Controls, []ItemChange{
		{Action: "modified", Label: "`SalesLines`"},
		{Action: "added", Label: "`NewField`"},
		{Action: "removed", Label: "`OldField`"},
	})
	// Names are listed in sorted order, not in declaration order (Zeta is declared first).
	assertItems(t, "Actions", obj.Actions, []ItemChange{
		{Action: "added", Label: "`Alpha`"},
		{Action: "removed", Label: "`Gamma`"},
		{Action: "added", Label: "`Zeta`"},
	})
	// An OnAction trigger inside ActionList=ACTIONS is owned by PROPERTIES, so it is listed under Triggers.
	assertItems(t, "Triggers", obj.Triggers, []ItemChange{
		{Action: "modified", Label: "`OnOpenPage`"},
		{Action: "modified", Label: "`OnAction`"},
	})
}

func TestPageControlTriggerFallback(t *testing.T) {
	controls := func(validate string) string {
		return `    { 2   ;1   ;Field     ;
                Name=CustomerNo;
                OnValidate=BEGIN
                             MESSAGE('` + validate + `');
                           END;
                            }
`
	}
	before := fmt.Sprintf(pageTemplate, "    SourceTable=Table36;\n", controls("v1"))
	after := fmt.Sprintf(pageTemplate, "    SourceTable=Table36;\n", controls("v2"))
	obj := buildModified(t, before, after)

	assertItems(t, "Controls", obj.Controls, []ItemChange{
		{Action: "modified", Label: "`OnValidate`"},
	})
	assertItems(t, "Triggers", obj.Triggers, nil)
	assertItems(t, "Actions", obj.Actions, nil)
}

func TestReportDatasetLabelsRequestPageAndRDL(t *testing.T) {
	datasetBefore := `    { 1   ;    ;DataItem;Customer ;DataItemTable=Table18 }
    { 2   ;1   ;Column  ;No_ ;SourceExpr="No." }
    { 3   ;1   ;Column  ;OldCol ;SourceExpr=Name }
`
	datasetAfter := `    { 1   ;    ;DataItem;Customer ;DataItemTable=Table18 }
    { 2   ;1   ;Column  ;No_ ;SourceExpr="No." }
    { 4   ;1   ;Column  ;NewCol ;SourceExpr=Address }
    { 5   ;    ;DataItem;Vendor ;DataItemTable=Table23 }
`
	labelsBefore := `    { 1   ;TotalLbl ;CaptionML=ENU=Total }
    { 2   ;OldLbl ;CaptionML=ENU=Old }
`
	labelsAfter := `    { 1   ;TotalLbl ;CaptionML=ENU=Total }
    { 3   ;NewLbl ;CaptionML=ENU=New }
    { 4   ;AlphaLbl ;CaptionML=ENU=Alpha }
`
	before := fmt.Sprintf(reportTemplate, datasetBefore, "", labelsBefore, "    <Report>v1</Report>\n")
	after := fmt.Sprintf(reportTemplate, datasetAfter, "      { 1   ;0   ;Container ;ContainerType=ContentArea }\n", labelsAfter, "    <Report>v1</Report>\n")
	obj := buildModified(t, before, after)

	assertItems(t, "Dataset", obj.Dataset, []ItemChange{
		{Action: "added", Label: "`NewCol` (Column)"},
		{Action: "added", Label: "`Vendor` (DataItem)"},
		{Action: "removed", Label: "`OldCol` (Column)"},
	})
	assertItems(t, "Labels", obj.Labels, []ItemChange{
		{Action: "added", Label: "`AlphaLbl`"},
		{Action: "added", Label: "`NewLbl`"},
		{Action: "removed", Label: "`OldLbl`"},
	})
	if !obj.ReqPageDiff {
		t.Errorf("ReqPageDiff = false, want true")
	}
	if obj.RDLChanged {
		t.Errorf("RDLChanged = true, want false")
	}
}

func TestReportRDLDataOnlyChange(t *testing.T) {
	before := fmt.Sprintf(reportTemplate, "", "", "", "    <Report>v1</Report>\n")
	after := fmt.Sprintf(reportTemplate, "", "", "", "    <Report>v2</Report>\n")
	obj := buildModified(t, before, after)

	if !obj.RDLChanged {
		t.Errorf("RDLChanged = false, want true")
	}
	if obj.ReqPageDiff {
		t.Errorf("ReqPageDiff = true, want false")
	}
	assertItems(t, "Dataset", obj.Dataset, nil)
	assertItems(t, "Labels", obj.Labels, nil)
	assertStrings(t, "OtherSecs", obj.OtherSecs, nil)
}

func TestXMLportElementChanges(t *testing.T) {
	elementsBefore := `    { [{11111111-1111-1111-1111-111111111111}];  ;Root                ;Element ;Text     }
    { [{22222222-2222-2222-2222-222222222222}];1 ;ExportDateElem      ;Element ;Text    ;
                                                  VariableName=ExportDate }
    { [{33333333-3333-3333-3333-333333333333}];1 ;Lines               ;Element ;Table   ;
                                                  SourceTable=Table36 }
    { [{44444444-4444-4444-4444-444444444444}];1 ;OldElem             ;Element ;Text    ;
                                                  VariableName=OldVar }
`
	elementsAfter := `    { [{11111111-1111-1111-1111-111111111111}];  ;Root                ;Element ;Text     }
    { [{22222222-2222-2222-2222-222222222222}];1 ;ExportDateElem      ;Element ;Text    ;
                                                  VariableName=ExportDate }
    { [{33333333-3333-3333-3333-333333333333}];1 ;Lines               ;Element ;Table   ;
                                                  SourceTable=Table18 }
    { [{55555555-5555-5555-5555-555555555555}];1 ;NewText             ;Element ;Text    }
`
	before := fmt.Sprintf(xmlportTemplate, elementsBefore)
	after := fmt.Sprintf(xmlportTemplate, elementsAfter)
	obj := buildModified(t, before, after)

	assertItems(t, "Elements", obj.Elements, []ItemChange{
		{Action: "modified", Label: "`Lines`"},
		{Action: "added", Label: "`NewText`"},
		{Action: "removed", Label: "`OldVar`"},
	})
}

func TestOtherSectionsFallback(t *testing.T) {
	props := func(permissions string) string {
		return "    Permissions=TableData 36=" + permissions + ";\n"
	}
	before := fmt.Sprintf(codeunitTemplate, props("r"), "")
	bothSections := fmt.Sprintf(codeunitTemplate, props("rimd"), "")
	bothSections = strings.Replace(bothSections, "Date=01.01.26;", "Date=02.01.26;", 1)

	propertiesOnly := fmt.Sprintf(codeunitTemplate, props("rimd"), "")
	if got := buildModified(t, before, propertiesOnly).OtherSecs; !reflect.DeepEqual(got, []string{"PROPERTIES"}) {
		t.Errorf("PROPERTIES only: OtherSecs = %q, want [PROPERTIES]", got)
	}

	dateOnly := strings.Replace(before, "Date=01.01.26;", "Date=02.01.26;", 1)
	if got := buildModified(t, before, dateOnly).OtherSecs; !reflect.DeepEqual(got, []string{"OBJECT-PROPERTIES"}) {
		t.Errorf("OBJECT-PROPERTIES only: OtherSecs = %q, want [OBJECT-PROPERTIES]", got)
	}

	if got := buildModified(t, before, bothSections).OtherSecs; !reflect.DeepEqual(got, []string{"PROPERTIES"}) {
		t.Errorf("both sections: OtherSecs = %q, want [PROPERTIES] (OBJECT-PROPERTIES filtered)", got)
	}
}

func TestWhitespaceOnlyChangesProduceNoItems(t *testing.T) {
	propsBefore := "    OnRun=BEGIN\n      MESSAGE('Hi');\n    END;\n"
	propsAfter := "    OnRun=BEGIN\n\n                  MESSAGE('Hi');\n        END;\n"
	codeBefore := "    PROCEDURE Calc@1(Amount@1000 : Decimal);\n    BEGIN\n      IF Amount > 0 THEN\n        EXIT;\n    END;\n"
	codeAfter := "    PROCEDURE Calc@1(Amount@1000 : Decimal);\n\n    BEGIN\n    IF Amount > 0 THEN   EXIT;\n    END;\n"
	before := fmt.Sprintf(codeunitTemplate, propsBefore, codeBefore)
	after := fmt.Sprintf(codeunitTemplate, propsAfter, codeAfter)
	obj := buildModified(t, before, after)

	assertItems(t, "Procedures", obj.Procedures, nil)
	assertItems(t, "Triggers", obj.Triggers, nil)
	assertItems(t, "Events", obj.Events, nil)
	assertItems(t, "Fields", obj.Fields, nil)
	// Only the fallback over raw section text remains; no item is reported.
	assertStrings(t, "OtherSecs", obj.OtherSecs, []string{"PROPERTIES", "CODE"})
}

func TestStringLiteralChangeIsDetected(t *testing.T) {
	before := fmt.Sprintf(codeunitTemplate, "", "    PROCEDURE Msg@1();\n    BEGIN\n      MESSAGE('a  b');\n    END;\n")
	after := fmt.Sprintf(codeunitTemplate, "", "    PROCEDURE Msg@1();\n    BEGIN\n      MESSAGE('a b');\n    END;\n")
	obj := buildModified(t, before, after)

	assertItems(t, "Procedures", obj.Procedures, []ItemChange{
		{Action: "modified", Label: "`Msg`"},
	})
}

func TestIdenticalObjectHasNoItemChanges(t *testing.T) {
	obj := buildModified(t, sampleTableBefore, sampleTableBefore)
	assertItems(t, "Fields", obj.Fields, nil)
	assertItems(t, "Keys", obj.Keys, nil)
	assertItems(t, "Procedures", obj.Procedures, nil)
	assertItems(t, "Triggers", obj.Triggers, nil)
	assertStrings(t, "OtherSecs", obj.OtherSecs, nil)
	if obj.PublicCount != 0 {
		t.Errorf("PublicCount = %d, want 0", obj.PublicCount)
	}

	dateOnly := strings.Replace(sampleTableBefore, "Date=01.01.26;", "Date=02.01.26;", 1)
	obj = buildModified(t, sampleTableBefore, dateOnly)
	assertItems(t, "Fields", obj.Fields, nil)
	assertItems(t, "Keys", obj.Keys, nil)
	assertItems(t, "Procedures", obj.Procedures, nil)
	assertStrings(t, "OtherSecs", obj.OtherSecs, []string{"OBJECT-PROPERTIES"})
}

func TestPublicBodyOnlyChangeDoesNotFlagInterface(t *testing.T) {
	before := fmt.Sprintf(codeunitTemplate, "", "    PROCEDURE ValidateOrder@1(SalesHeader@1000 : Record 36);\n    BEGIN\n      EXIT;\n    END;\n")
	after := fmt.Sprintf(codeunitTemplate, "", "    PROCEDURE ValidateOrder@1(SalesHeader@1000 : Record 36);\n    BEGIN\n      EXIT(TRUE);\n    END;\n")
	obj := buildModified(t, before, after)

	assertItems(t, "Procedures", obj.Procedures, []ItemChange{
		{Action: "modified", Label: "`ValidateOrder`"},
	})
	if obj.PublicCount != 0 {
		t.Errorf("PublicCount = %d, want 0", obj.PublicCount)
	}
}

func TestNonCALTextGoesToOtherFiles(t *testing.T) {
	s := Build([]ChangeEntry{{
		Status:  StatusModified,
		OldPath: "docs/notes.txt",
		NewPath: "docs/notes.txt",
		Before:  []byte("plain text\n"),
		After:   []byte("other text\n"),
	}})
	if len(s.Objects) != 0 {
		t.Fatalf("expected no C/AL objects, got %d", len(s.Objects))
	}
	want := []OtherFileSummary{{Status: StatusModified, OldPath: "docs/notes.txt", NewPath: "docs/notes.txt"}}
	if !reflect.DeepEqual(s.OtherFiles, want) {
		t.Errorf("OtherFiles = %+v, want %+v", s.OtherFiles, want)
	}
}

func TestBuildNilInput(t *testing.T) {
	s := Build(nil)
	if s.Objects != nil || s.OtherFiles != nil {
		t.Errorf("Build(nil) = %+v, want empty summary", s)
	}
}

func TestDeletedObjectReportsRemovedItems(t *testing.T) {
	s := Build([]ChangeEntry{{
		OldPath: "objects/t36 - Sales Header.txt",
		Before:  []byte(sampleTableBefore),
	}})
	if len(s.Objects) != 1 {
		t.Fatalf("expected one object, got %d", len(s.Objects))
	}
	obj := s.Objects[0]
	if obj.Status != StatusDeleted {
		t.Errorf("Status = %q, want %q", obj.Status, StatusDeleted)
	}
	if obj.Path != "objects/t36 - Sales Header.txt" {
		t.Errorf("Path = %q, want OldPath fallback", obj.Path)
	}
	assertItems(t, "Fields", obj.Fields, []ItemChange{
		{Action: "removed", Label: "`1 \"Document Type\"` (`Option`)", PublicInterface: true},
		{Action: "removed", Label: "`2 \"Sell-to Customer No.\"` (`Code20`)", PublicInterface: true},
	})
	assertItems(t, "Keys", obj.Keys, []ItemChange{
		{Action: "removed", Label: "`\"Document Type\"`"},
	})
	assertItems(t, "Procedures", obj.Procedures, []ItemChange{
		{Action: "removed", Label: "`CheckCreditLimit`", PublicInterface: true},
	})
	assertItems(t, "Triggers", obj.Triggers, nil)
	if obj.PublicCount != 3 {
		t.Errorf("PublicCount = %d, want 3", obj.PublicCount)
	}
}

func TestRenamedObjectRecordsOldName(t *testing.T) {
	before := fmt.Sprintf(codeunitTemplate, "", codeunitProcsBefore)
	after := strings.Replace(before, "Sales Credit Check Mgt.", "Sales Credit Check Renamed", 1)
	s := Build([]ChangeEntry{{
		Status:  StatusRenamed,
		OldPath: "objects/c50020 - Sales Credit Check Mgt..txt",
		NewPath: "objects/c50020 - Sales Credit Check Renamed.txt",
		Before:  []byte(before),
		After:   []byte(after),
	}})
	if len(s.Objects) != 1 {
		t.Fatalf("expected one object, got %d", len(s.Objects))
	}
	obj := s.Objects[0]
	if obj.OldName != "Sales Credit Check Mgt." || obj.ObjectName != "Sales Credit Check Renamed" {
		t.Errorf("OldName = %q, ObjectName = %q", obj.OldName, obj.ObjectName)
	}
	if obj.Path != "objects/c50020 - Sales Credit Check Renamed.txt" || obj.Status != StatusRenamed {
		t.Errorf("Path = %q, Status = %q", obj.Path, obj.Status)
	}
	assertItems(t, "Procedures", obj.Procedures, nil)
	assertStrings(t, "OtherSecs", obj.OtherSecs, nil)
	md := RenderMarkdown(s, "rus")
	want := "### Codeunit 50020 `Sales Credit Check Renamed` _(переименован; ранее `Sales Credit Check Mgt.`)_"
	if !strings.Contains(md, want) {
		t.Errorf("RU markdown missing %q\n--- got ---\n%s", want, md)
	}
}

func TestBuildOrdersObjectsAndOtherFiles(t *testing.T) {
	added := func(path, body string) ChangeEntry {
		return ChangeEntry{Status: StatusAdded, NewPath: path, After: []byte(body)}
	}
	s := Build([]ChangeEntry{
		added("objects/t36.txt", headerOnlyObject("Table", 36, "Sales Header")),
		added("objects/x50103.txt", headerOnlyObject("XMLport", 50103, "Exp")),
		added("objects/p50100.txt", headerOnlyObject("Page", 50100, "Card")),
		added("objects/c50020.txt", headerOnlyObject("Codeunit", 50020, "Mgt")),
		added("zeta.json", "{}"),
		added("objects/r50102.txt", headerOnlyObject("Report", 50102, "Rep")),
		added("objects/t18.txt", headerOnlyObject("Table", 18, "Customer")),
		added("objects/c50010.txt", headerOnlyObject("Codeunit", 50010, "Alpha")),
		added("alpha.json", "{}"),
	})
	var got []string
	for _, o := range s.Objects {
		got = append(got, fmt.Sprintf("%s %d", o.ObjectType, o.ObjectID))
	}
	assertStrings(t, "object order", got, []string{
		"Table 18", "Table 36", "Codeunit 50010", "Codeunit 50020", "Page 50100", "Report 50102", "XMLport 50103",
	})
	var files []string
	for _, f := range s.OtherFiles {
		files = append(files, f.NewPath)
	}
	assertStrings(t, "other file order", files, []string{"alpha.json", "zeta.json"})
}

func TestBuildAndRenderVariantAWithPublicInterface(t *testing.T) {
	summary := Build([]ChangeEntry{
		{
			Status:  StatusModified,
			OldPath: "objects/t36 - Sales Header.txt",
			NewPath: "objects/t36 - Sales Header.txt",
			Before:  []byte(sampleTableBefore),
			After:   []byte(sampleTableAfter),
		},
		{
			Status:  StatusAdded,
			NewPath: "objects/c50020 - Sales Credit Check Mgt..txt",
			After:   []byte(sampleNewCodeunit),
		},
		{
			Status:  StatusModified,
			OldPath: ".prereviewcal.json",
			NewPath: ".prereviewcal.json",
		},
	})

	if len(summary.Objects) != 2 {
		t.Fatalf("expected 2 C/AL objects, got %d", len(summary.Objects))
	}
	if len(summary.OtherFiles) != 1 {
		t.Fatalf("expected 1 other file, got %d", len(summary.OtherFiles))
	}

	mdRU := RenderMarkdown(summary, "rus")
	for _, want := range []string{
		"## Затронутые объекты (2)",
		"### Table 36 `Sales Header` _(изменён)_",
		"50100 \"Skip Credit Check\"",
		"_(публичный интерфейс)_",
		"`OnValidate`",
		"`\"Document Type\",\"Skip Credit Check\"`",
		"`CheckCreditLimit` _(изменена публичная сигнатура)_",
		"### Codeunit 50020 `Sales Credit Check Mgt.` _(новый)_",
		"`ValidateOrder` _(публичный интерфейс)_",
		"`LOCAL CalcExposure`",
		"`[IntegrationEvent] OnBeforeCheckCreditLimit` _(публичный интерфейс)_",
		"`[EventSubscriber] HandleOnBeforePostSalesDoc` (Codeunit 80)",
		"`TextConst CreditErr`",
		"### Прочие файлы (1)",
		"- `.prereviewcal.json` _(изменён)_",
	} {
		if !strings.Contains(mdRU, want) {
			t.Errorf("RU markdown missing %q\n--- got ---\n%s", want, mdRU)
		}
	}

	mdEN := RenderMarkdown(summary, "enu")
	for _, want := range []string{
		"## Affected objects (2)",
		"_(public interface)_",
		"_(public signature changed)_",
		"### Other files (1)",
	} {
		if !strings.Contains(mdEN, want) {
			t.Errorf("EN markdown missing %q\n--- got ---\n%s", want, mdEN)
		}
	}
}
