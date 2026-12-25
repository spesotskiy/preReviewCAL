package objectfile

import (
	"reflect"
	"testing"
)

const precompileXMLportFixture = `OBJECT XMLport 50110 Customer Export
{
  OBJECT-PROPERTIES
  {
    Date=26.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  ELEMENTS
  {
    { [{11111111-1111-1111-1111-111111111111}];  ;Root ;Element ;Text }
    { [{22222222-2222-2222-2222-222222222222}];1 ;Customer ;Element ;Table ;
                                                                      VariableName=CustRec;
                                                                      SourceTable=Table18;
                                                                      Export::OnBeforePassVariable=BEGIN
                                                                        MESSAGE('VariableName=Fake; SourceTable=Table99');
                                                                        // VariableName=CommentFake
                                                                        { VariableName=BraceFake }
                                                                      END; }
    { [{33333333-3333-3333-3333-333333333333}];1 ;ExportDate ;Element ;Text ;
                                                                     Import::OnAfterAssignVariable=VAR
                                                                       Temp@1000 : Text[50];
                                                                     BEGIN
                                                                       Temp := 'VariableName=TriggerFake; Name=Fake';
                                                                     END; }
    { [{44444444-4444-4444-4444-444444444444}];2 ;CustNo ;Attribute ;Field ; }
    { [{55555555-5555-5555-5555-555555555555}];2 ;Vendor ;Element ;Table ;VariableName="VendRec";SourceTable=23; }
    { [{66666666-6666-6666-6666-666666666666}];1 ;custrec ;Element ;Table ;SourceTable=Table99; }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`

const precompileReportFixture = `OBJECT Report 50111 Customer Labels
{
  OBJECT-PROPERTIES
  {
    Date=26.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  DATASET
  {
    { 1000; ;ItemLedgerEntry ;DataItem;DataItemTable=Table32 }
  }
  LABELS
  {
    { 1   ;CompanyLbl ;CaptionML=[ENU=Company;
                                 RUS=Компания];
                           MaxLength=30 }
    { 2   ;"Customer Name" ;CaptionML=[ENU=Customer Name;
                                        RUS=Имя клиента] }
    { 3   ;TotalLbl ;CaptionML=ENU=Total,
                             RUS=Итого }
    { 4   ;companylbl ;CaptionML=[ENU=Duplicate case] }
    { 5   ;DateLbl ;CaptionML=[ENU=Date {not a brace}; RUS=Дата] }
  }
  REQUESTPAGE
  {
    PROPERTIES
    {
    }
    CONTROLS
    {
      { 1 ;0 ;Field ; Name=RequestFake }
    }
  }
  CODE
  {
    BEGIN
    END.
  }
  RDLDATA
  {
    <?xml version="1.0"?>
    <Report>{arbitrary}</Report>
    END_OF_RDLDATA
  }
}
`

const precompilePageFixture = `OBJECT Page 50112 Sales Lines
{
  OBJECT-PROPERTIES
  {
    Date=26.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
    SourceTable=Table37;
  }
  CONTROLS
  {
    { 1   ;0   ;Container ;Name=ContentArea;ContainerType=ContentArea }
    { 2   ;1   ;Group     ;Name=SalesHeader;GroupType=Repeater }
    { 3   ;2   ;Field     ;Name=NoControl;TableName=Customer;SourceExpr="No.";
                                CaptionML=[ENU=Name=CaptionFake;RUS=Номер];
                                OnValidate=BEGIN
                                             Name := 'Fake';
                                             MESSAGE('Name=TriggerFake; PagePartID=Page99');
                                           END; }
    { 4   ;2   ;Part      ;Name=SalesLines;PagePartID=Page46;SubPageLink=No.=FIELD(No.) }
    { 5   ;2   ;Part      ;Name="Sales Lines 2";PagePartID=46 }
    { 6   ;1   ;ActionContainer ;ActionContainerType=ActionItems;
                                 ActionList=ACTIONS
                                 {
                                   { 10 ;0 ;Action ;Name=FakeAction;OnAction=BEGIN
                                                                      MESSAGE('Name=ActionTriggerFake');
                                                                    END; }
                                 } }
  }
  REQUESTPAGE
  {
    PROPERTIES
    {
    }
    CONTROLS
    {
      { 1   ;0   ;Field ;Name=RequestFake }
    }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`

const precompileCodeunitFixture = `OBJECT Codeunit 50113 Event Publisher
{
  OBJECT-PROPERTIES
  {
    Date=26.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE PublicAPI@1(VAR X@1000 : Integer);
    BEGIN
    END;

    LOCAL PROCEDURE Helper@2();
    BEGIN
    END;

    [Integration]
    LOCAL PROCEDURE OnAfterPost@3(VAR Handled@1000 : Boolean;SalesHeader@1001 : Record 36);
    BEGIN
    END;

    [Business]
    PROCEDURE OnAfterSale@4(Amount@1000 : Decimal);
    BEGIN
    END;

    EVENT OnRun@5();
    BEGIN
    END;
  }
}
`

func TestExtractXMLportElements(t *testing.T) {
	obj, err := Parse([]byte(precompileXMLportFixture))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	got := ExtractXMLportElements(obj)
	want := []XMLportElementDecl{
		{Name: "Root", SourceType: "Text", TableID: 0},
		{Name: "CustRec", SourceType: "Table", TableID: 18},
		{Name: "ExportDate", SourceType: "Text", TableID: 0},
		{Name: "VendRec", SourceType: "Table", TableID: 23},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ExtractXMLportElements = %#v\nwant %#v", got, want)
	}
}

func TestExtractReportLabels(t *testing.T) {
	obj, err := Parse([]byte(precompileReportFixture))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	got := ExtractReportLabels(obj)
	want := []string{"CompanyLbl", "Customer Name", "TotalLbl", "DateLbl"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ExtractReportLabels = %#v\nwant %#v", got, want)
	}
}

func TestExtractPageControls(t *testing.T) {
	obj, err := Parse([]byte(precompilePageFixture))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	got := ExtractPageControls(obj)
	want := []PageControlDecl{
		{Name: "ContentArea", ControlType: "Container", PagePartID: 0},
		{Name: "SalesHeader", ControlType: "Group", PagePartID: 0},
		{Name: "NoControl", ControlType: "Field", PagePartID: 0},
		{Name: "SalesLines", ControlType: "Part", PagePartID: 46},
		{Name: "Sales Lines 2", ControlType: "Part", PagePartID: 46},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ExtractPageControls = %#v\nwant %#v", got, want)
	}
}

func TestExtractLocalProcNames(t *testing.T) {
	obj, err := Parse([]byte(precompileCodeunitFixture))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	got := ExtractLocalProcNames(obj)
	want := map[string]bool{
		"helper":      true,
		"onafterpost": true,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ExtractLocalProcNames = %#v\nwant %#v", got, want)
	}
	if got["publicapi"] {
		t.Fatal("public procedure PublicAPI must not be marked local")
	}
	if got["onrun"] {
		t.Fatal("EVENT procedure must not be included in local procedure names")
	}
}

func TestExtractEventPublishersMap(t *testing.T) {
	obj, err := Parse([]byte(precompileCodeunitFixture))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	got := ExtractEventPublishersMap(obj)
	if len(got) != 2 {
		t.Fatalf("ExtractEventPublishersMap len = %d, want 2 (%#v)", len(got), got)
	}
	post, ok := got["onafterpost"]
	if !ok {
		t.Fatalf("missing onafterpost in %#v", got)
	}
	wantPost := EventPublisherInfo{
		Name:    "OnAfterPost",
		Kind:    "Integration",
		IsLocal: true,
		Params: []ParamSignature{
			{Name: "Handled", TypeText: "Boolean", BaseType: "Boolean", MaxLen: 0, IsVar: true},
			{Name: "SalesHeader", TypeText: "Record 36", BaseType: "Record", MaxLen: 0, IsVar: false},
		},
		Line: lineOfSubstring(precompileCodeunitFixture, "LOCAL PROCEDURE OnAfterPost@3"),
	}
	if !reflect.DeepEqual(post, wantPost) {
		t.Fatalf("onafterpost = %#v\nwant %#v", post, wantPost)
	}

	sale, ok := got["onaftersale"]
	if !ok {
		t.Fatalf("missing onaftersale in %#v", got)
	}
	wantSale := EventPublisherInfo{
		Name:    "OnAfterSale",
		Kind:    "Business",
		IsLocal: false,
		Params: []ParamSignature{
			{Name: "Amount", TypeText: "Decimal", BaseType: "Decimal", MaxLen: 0, IsVar: false},
		},
		Line: lineOfSubstring(precompileCodeunitFixture, "PROCEDURE OnAfterSale@4"),
	}
	if !reflect.DeepEqual(sale, wantSale) {
		t.Fatalf("onaftersale = %#v\nwant %#v", sale, wantSale)
	}
}

func TestPrecompileMetaNilObject(t *testing.T) {
	if got := ExtractXMLportElements(nil); got != nil {
		t.Fatalf("ExtractXMLportElements(nil) = %#v, want nil", got)
	}
	if got := ExtractReportLabels(nil); got != nil {
		t.Fatalf("ExtractReportLabels(nil) = %#v, want nil", got)
	}
	if got := ExtractPageControls(nil); got != nil {
		t.Fatalf("ExtractPageControls(nil) = %#v, want nil", got)
	}
	if got := ExtractLocalProcNames(nil); got != nil {
		t.Fatalf("ExtractLocalProcNames(nil) = %#v, want nil", got)
	}
	if got := ExtractEventPublishersMap(nil); got != nil {
		t.Fatalf("ExtractEventPublishersMap(nil) = %#v, want nil", got)
	}
}

func TestPrecompileMetaEmptyCodeunit(t *testing.T) {
	src := `OBJECT Codeunit 50114 Empty
{
  OBJECT-PROPERTIES
  {
    Date=26.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    BEGIN
    END.
  }
}
`
	obj, err := Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if got := ExtractXMLportElements(obj); len(got) != 0 {
		t.Fatalf("ExtractXMLportElements(empty) = %#v, want empty", got)
	}
	if got := ExtractReportLabels(obj); len(got) != 0 {
		t.Fatalf("ExtractReportLabels(empty) = %#v, want empty", got)
	}
	if got := ExtractPageControls(obj); len(got) != 0 {
		t.Fatalf("ExtractPageControls(empty) = %#v, want empty", got)
	}
	if got := ExtractLocalProcNames(obj); len(got) != 0 {
		t.Fatalf("ExtractLocalProcNames(empty) = %#v, want empty", got)
	}
	if got := ExtractEventPublishersMap(obj); len(got) != 0 {
		t.Fatalf("ExtractEventPublishersMap(empty) = %#v, want empty", got)
	}
}

func TestPrecompileMetaTruncatedSections(t *testing.T) {
	fixtures := []struct {
		name string
		src  string
	}{
		{
			name: "xmlport",
			src: `OBJECT XMLport 50115 Truncated
{
  ELEMENTS
  {
    { [{11111111-1111-1111-1111-111111111111}];1 ;Trunc ;Element ;Table ;VariableName=TruncRec;SourceTable=Table18;
      Export::OnAfterGetRecord=BEGIN
        MESSAGE('VariableName=Fake');`,
		},
		{
			name: "report",
			src: `OBJECT Report 50116 Truncated
{
  LABELS
  {
    { 1 ;OpenLbl ;CaptionML=[ENU=Open
`,
		},
		{
			name: "page",
			src: `OBJECT Page 50117 Truncated
{
  CONTROLS
  {
    { 1 ;0 ;Field ;Name=TruncControl;OnValidate=BEGIN
                  Name := 'Fake';`,
		},
		{
			name: "codeunit",
			src: `OBJECT Codeunit 50118 Truncated
{
  CODE
  {
    LOCAL PROCEDURE Helper@1(
`,
		},
	}
	for _, tc := range fixtures {
		t.Run(tc.name, func(t *testing.T) {
			obj, err := Parse([]byte(tc.src))
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			_ = ExtractXMLportElements(obj)
			_ = ExtractReportLabels(obj)
			_ = ExtractPageControls(obj)
			_ = ExtractLocalProcNames(obj)
			_ = ExtractEventPublishersMap(obj)
		})
	}

	invalid := &ObjectFile{
		Raw: "short",
		Sections: []Section{
			{Name: "ELEMENTS", BodyStart: 10, BodyEnd: 20},
			{Name: "LABELS", BodyStart: -1, BodyEnd: 3},
			{Name: "CONTROLS", BodyStart: 2, BodyEnd: 1},
		},
	}
	_ = ExtractXMLportElements(invalid)
	_ = ExtractReportLabels(invalid)
	_ = ExtractPageControls(invalid)
}

func TestPrecompileExtractorsDoNotMutateObject(t *testing.T) {
	obj, err := Parse([]byte(precompileXMLportFixture))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	raw := obj.Raw
	sections := append([]Section(nil), obj.Sections...)
	triggers := append([]TriggerBlock(nil), obj.Triggers...)
	dataItems := append([]DataItemDecl(nil), obj.DataItems...)
	tableFields := append([]TableField(nil), obj.TableFields...)
	externalRefs := make(map[string]bool, len(obj.ExternalRefs))
	for k, v := range obj.ExternalRefs {
		externalRefs[k] = v
	}

	_ = ExtractXMLportElements(obj)
	_ = ExtractReportLabels(obj)
	_ = ExtractPageControls(obj)
	_ = ExtractLocalProcNames(obj)
	_ = ExtractEventPublishersMap(obj)

	if obj.Raw != raw {
		t.Fatal("Raw was modified")
	}
	if !reflect.DeepEqual(obj.Sections, sections) {
		t.Fatalf("Sections modified: %#v", obj.Sections)
	}
	if !reflect.DeepEqual(obj.Triggers, triggers) {
		t.Fatalf("Triggers modified: %#v", obj.Triggers)
	}
	if !reflect.DeepEqual(obj.DataItems, dataItems) {
		t.Fatalf("DataItems modified: %#v", obj.DataItems)
	}
	if !reflect.DeepEqual(obj.TableFields, tableFields) {
		t.Fatalf("TableFields modified: %#v", obj.TableFields)
	}
	if !reflect.DeepEqual(obj.ExternalRefs, externalRefs) {
		t.Fatalf("ExternalRefs modified: %#v", obj.ExternalRefs)
	}
}
