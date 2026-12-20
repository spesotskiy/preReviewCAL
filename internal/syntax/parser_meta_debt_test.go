package syntax

import "testing"

func metaDebtTriggerNames(tree *Tree) map[string]bool {
	names := map[string]bool{}
	tree.Root.Walk(func(n *Node) bool {
		if n.Kind == KindTrigger {
			names[n.Name] = true
		}
		return true
	})
	return names
}

func metaDebtSectionNames(tree *Tree) map[string]bool {
	names := map[string]bool{}
	tree.Root.Walk(func(n *Node) bool {
		if n.Kind == KindSection {
			names[n.Name] = true
		}
		return true
	})
	return names
}

func TestMetaDebtD4ActionsPositive(t *testing.T) {
	src := "OBJECT Page 50101 Meta Debt Actions\r\n" +
		"{\r\n" +
		"  PROPERTIES\r\n" +
		"  {\r\n" +
		"    SourceTable=Table36;\r\n" +
		"    ActionList=ACTIONS\r\n" +
		"    {\r\n" +
		"      { 1900000003;0 ;ActionContainer;\r\n" +
		"                      ActionContainerType=RelatedInformation }\r\n" +
		"      { 70      ;1   ;Action    ;\r\n" +
		"                      CaptionML=[ENU=Responsibility Centers;\r\n" +
		"                                 RUS=Responsibility Centers];\r\n" +
		"                      ToolTipML=[ENU=Set up responsibility centers.;\r\n" +
		"                                 RUS=Set up responsibility centers.];\r\n" +
		"                      RunObject=Page 5715;\r\n" +
		"                      Image=Position }\r\n" +
		"      { 53      ;1   ;ActionGroup;\r\n" +
		"                      CaptionML=[ENU=Application Settings] }\r\n" +
		"      { 23      ;2   ;Action    ;\r\n" +
		"                      CaptionML=[ENU=Local Action;\r\n" +
		"                                 RUS=Local Action];\r\n" +
		"                      OnAction=VAR\r\n" +
		"                                 X@1000 : Integer;\r\n" +
		"                               BEGIN\r\n" +
		"                                 X := 1;\r\n" +
		"                               END;\r\n" +
		"                                }\r\n" +
		"    }\r\n" +
		"  }\r\n" +
		"  CONTROLS\r\n" +
		"  {\r\n" +
		"    { 1 ;1 ;Container ;ContainerType=ContentArea }\r\n" +
		"    { 2 ;1 ;Group ;GroupType=ActionContainer;\r\n" +
		"               ActionList=ACTIONS { { 3;2;Action;Name=InlineAct;OnAction=BEGIN X := 1; END; } } }\r\n" +
		"  }\r\n" +
		"  CODE\r\n" +
		"  {\r\n" +
		"    VAR\r\n" +
		"      X@1000 : Integer;\r\n" +
		"    BEGIN\r\n" +
		"    END.\r\n" +
		"  }\r\n" +
		"}\r\n"
	tree := parseDebtNoDiagnostics(t, src)
	sections := metaDebtSectionNames(tree)
	if !sections["ACTIONS"] {
		t.Fatalf("expected nested ACTIONS section, got sections %v", sections)
	}
	triggers := metaDebtTriggerNames(tree)
	if !triggers["OnAction"] {
		t.Fatalf("expected OnAction trigger node, got %v", triggers)
	}
}

func TestMetaDebtD3XMLportTriggersPositive(t *testing.T) {
	src := "OBJECT XMLport 50102 Meta Debt XMLport\r\n" +
		"{\r\n" +
		"  PROPERTIES\r\n" +
		"  {\r\n" +
		"    Format/Evaluate=XML Format/Evaluate;\r\n" +
		"  }\r\n" +
		"  ELEMENTS\r\n" +
		"  {\r\n" +
		"    { [{0C77DC6B-460D-4901-AA0A-37714FD3C679}];1 ;CstmrDrctDbtInitn   ;Element ;Table   ;\r\n" +
		"                                                  SourceTable=Table79;\r\n" +
		"                                                  Export::OnAfterGetRecord=BEGIN\r\n" +
		"                                                                             CompanyInformationName := CompanyInformation.Name;\r\n" +
		"                                                                           END;\r\n" +
		"                                                                            }\r\n" +
		"    { [{6F3D66BA-368F-4018-AC01-5F66B2E7E93B}];5 ;Ustrd               ;Element ;Text    ;\r\n" +
		"                                                  DataType=Text;\r\n" +
		"                                                  Export::OnBeforePassVariable=BEGIN\r\n" +
		"                                                                                 RemittanceText := RemittanceText + ' ;';\r\n" +
		"                                                                               END;\r\n" +
		"                                                                                }\r\n" +
		"    { [{D761534C-A116-4777-8D83-0F1AEB6BE0B5}];4 ;GeneralJournalTemplateName;Attribute;Field;\r\n" +
		"                                                  DataType=Code;\r\n" +
		"                                                  Import::OnAfterAssignField=VAR\r\n" +
		"                                                                               GenJournalTemplate@1000 : Record 80;\r\n" +
		"                                                                             BEGIN\r\n" +
		"                                                                               GenJournalTemplate.INIT;\r\n" +
		"                                                                             END;\r\n" +
		"                                                  Export::OnBeforePassField=BEGIN\r\n" +
		"                                                                              currXMLport.SKIP;\r\n" +
		"                                                                            END;\r\n" +
		"                                                                             }\r\n" +
		"    { [{A75DC6DE-02B6-4719-B43E-3C90D19B3BE5}];1 ;DataExchDef         ;Element ;Table   ;\r\n" +
		"                                                  SourceTable=Table1222;\r\n" +
		"                                                  Import::OnBeforeInsertRecord=BEGIN\r\n" +
		"                                                                                 \"Data Exch. Def\".VALIDATE(Type);\r\n" +
		"                                                                               END;\r\n" +
		"                                                                                }\r\n" +
		"  }\r\n" +
		"  EVENTS\r\n" +
		"  {\r\n" +
		"  }\r\n" +
		"  CODE\r\n" +
		"  {\r\n" +
		"    VAR\r\n" +
		"      GenJournalTemplate@1000 : Record 80;\r\n" +
		"      CompanyInformation@1001 : Record 79;\r\n" +
		"    BEGIN\r\n" +
		"    END.\r\n" +
		"  }\r\n" +
		"}\r\n"
	tree := parseDebtNoDiagnostics(t, src)
	sections := metaDebtSectionNames(tree)
	if !sections["EVENTS"] {
		t.Fatalf("expected EVENTS section, got sections %v", sections)
	}
	triggers := metaDebtTriggerNames(tree)
	for _, want := range []string{
		"Export::OnAfterGetRecord",
		"Export::OnBeforePassVariable",
		"Import::OnAfterAssignField",
		"Export::OnBeforePassField",
		"Import::OnBeforeInsertRecord",
	} {
		if !triggers[want] {
			t.Fatalf("expected trigger %q, got %v", want, triggers)
		}
	}
}

func TestMetaDebtFOREACHPositive(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{
			name: "SelectNodes call with string argument",
			body: "      FOREACH XMLNode IN XMLRootNode.SelectNodes('AvailableDocumentTypes/UserConfigurationDocumentType') DO BEGIN\r\n" +
				"        OCRServiceDocumentTemplate.INIT;\r\n" +
				"        OCRServiceDocumentTemplate.Code := COPYSTR(XMLNode.SelectSingleNode('SystemName').InnerText,1,20);\r\n" +
				"        OCRServiceDocumentTemplate.INSERT;\r\n" +
				"      END;",
		},
		{
			name: "ChildNodes property",
			body: "      FOREACH XMLNode IN XMLRootNode.ChildNodes DO BEGIN\r\n" +
				"        X := X + 1;\r\n" +
				"      END;",
		},
		{
			name: "empty statement body",
			body: "      FOREACH X IN List DO;\r\n" +
				"      AfterLoop := TRUE;",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tree := parseDebtNoDiagnostics(t, debtProcedure(tc.body))
			if len(tree.Root.FindAll(KindForStmt)) == 0 {
				t.Fatalf("expected KindForStmt for FOREACH")
			}
		})
	}
}

func TestMetaDebtD5EmptyLayoutPositive(t *testing.T) {
	cases := []struct {
		name string
		tail string
	}{
		{
			name: "empty RDLDATA",
			tail: "  RDLDATA\r\n  {\r\n  }\r\n",
		},
		{
			name: "empty WORDLAYOUT",
			tail: "  WORDLAYOUT\r\n  {\r\n  }\r\n",
		},
		{
			name: "empty RDLDATA and WORDLAYOUT with spaces",
			tail: "  RDLDATA\r\n  { \r\n\t }\r\n" +
				"  WORDLAYOUT\r\n  { \r\n  }\r\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := "OBJECT Report 50103 Meta Debt Empty Layout\r\n" +
				"{\r\n" +
				"  PROPERTIES\r\n" +
				"  {\r\n" +
				"  }\r\n" +
				"  CODE\r\n" +
				"  {\r\n" +
				"    BEGIN\r\n" +
				"    END.\r\n" +
				"  }\r\n" +
				tc.tail +
				"}\r\n"
			parseDebtNoDiagnostics(t, src)
		})
	}
}

func TestMetaDebtD6DescriptionPositive(t *testing.T) {
	src := "OBJECT Table 50104 Meta Debt Description\r\n" +
		"{\r\n" +
		"  PROPERTIES\r\n" +
		"  {\r\n" +
		"    Permissions=;\r\n" +
		"  }\r\n" +
		"  FIELDS\r\n" +
		"  {\r\n" +
		"    { 109 ;   ;YammerEmailAddress  ;Text200       ;ExternalName=yammeremailaddress;\r\n" +
		"                                                   ExternalType=String;\r\n" +
		"                                                   CaptionML=[ENU=Yammer Email;\r\n" +
		"                                                              RUS=Yammer Email];\r\n" +
		"                                                   Description=User's Yammer login email address }\r\n" +
		"    { 23  ;   ;Description         ;BLOB          ;ExternalName=description;\r\n" +
		"                                                   ExternalType=Memo;\r\n" +
		"                                                   CaptionML=[ENU=Description;\r\n" +
		"                                                              RUS=Description];\r\n" +
		"                                                   Description=Type additional information to describe the account, such as an excerpt from the company's website.;\r\n" +
		"                                                   SubType=Memo }\r\n" +
		"  }\r\n" +
		"  CODE\r\n" +
		"  {\r\n" +
		"    BEGIN\r\n" +
		"    END.\r\n" +
		"  }\r\n" +
		"}\r\n"
	parseDebtNoDiagnostics(t, src)
}

func TestMetaDebtD4MultiLineLinkPositive(t *testing.T) {
	src := "OBJECT Report 50105 Meta Debt MultiLineLink\r\n" +
		"{\r\n" +
		"  PROPERTIES\r\n" +
		"  {\r\n" +
		"  }\r\n" +
		"  DATASET\r\n" +
		"  {\r\n" +
		"    { 1 ; ;Customer ;DataItem ;DataItemTable=Table18;\r\n" +
		"               DataItemLink=Customer No.=FIELD(No.),\r\n" +
		"                            Posting Date=FIELD(Date Filter),\r\n" +
		"                            Global Dimension 2 Code=FIELD(Global Dimension 2 Filter),\r\n" +
		"                            Global Dimension 1 Code=FIELD(Global Dimension 1 Filter),\r\n" +
		"                            Date Filter=FIELD(Date Filter) }\r\n" +
		"  }\r\n" +
		"  CODE\r\n" +
		"  {\r\n" +
		"    BEGIN\r\n" +
		"    END.\r\n" +
		"  }\r\n" +
		"}\r\n" +
		"OBJECT Page 50106 Meta Debt ActionLinks\r\n" +
		"{\r\n" +
		"  PROPERTIES\r\n" +
		"  {\r\n" +
		"    SourceTable=Table36;\r\n" +
		"    ActionList=ACTIONS\r\n" +
		"    {\r\n" +
		"      { 168     ;2   ;Action    ;\r\n" +
		"                      CaptionML=[ENU=Whse. Shipment Lines];\r\n" +
		"                      RunObject=Page 7341;\r\n" +
		"                      RunPageView=SORTING(Source Type,Source Subtype,Source No.,Source Line No.);\r\n" +
		"                      RunPageLink=Source Type=CONST(37),\r\n" +
		"                                  Source Subtype=FIELD(Document Type),\r\n" +
		"                                  Source No.=FIELD(No.);\r\n" +
		"                      Image=ShipmentLines }\r\n" +
		"    }\r\n" +
		"  }\r\n" +
		"  CODE\r\n" +
		"  {\r\n" +
		"    BEGIN\r\n" +
		"    END.\r\n" +
		"  }\r\n" +
		"}\r\n"
	parseDebtNoDiagnostics(t, src)
}

func TestMetaDebtD8IfElseCasePositive(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{
			name: "ELSE after semicolon belongs to outer CASE",
			body: "      CASE TRUE OF\r\n" +
				"        A:\r\n" +
				"          IF Cond THEN\r\n" +
				"            EXIT(1);\r\n" +
				"        ELSE\r\n" +
				"          Stmt1;\r\n" +
				"          Stmt2;\r\n" +
				"          EXIT(2);\r\n" +
				"      END;",
		},
		{
			name: "NAV 2017 Incoming Document CASE form",
			body: "      CASE TRUE OF\r\n" +
				"        SalesCrMemoHeader.GET(DocNo):\r\n" +
				"          IF SalesCrMemoHeader.\"Posting Date\" = PostingDate THEN\r\n" +
				"            EXIT(\"Document Type\"::\"Sales Credit Memo\");\r\n" +
				"        ELSE\r\n" +
				"          GLEntry.SETRANGE(\"Posting Date\",PostingDate);\r\n" +
				"          GLEntry.SETRANGE(\"Document No.\",DocNo);\r\n" +
				"          IsPosted := NOT GLEntry.ISEMPTY;\r\n" +
				"          EXIT(\"Document Type\"::Journal);\r\n" +
				"      END;",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			parseDebtNoDiagnostics(t, debtProcedure(tc.body))
		})
	}
}

func TestMetaDebtD8EmptyPropPositive(t *testing.T) {
	src := "OBJECT Table 50107 Meta Debt Empty Props\r\n" +
		"{\r\n" +
		"  PROPERTIES\r\n" +
		"  {\r\n" +
		"    Permissions=;\r\n" +
		"    DataCaptionFields=No.,Description;\r\n" +
		"  }\r\n" +
		"  CODE\r\n" +
		"  {\r\n" +
		"    BEGIN\r\n" +
		"    END.\r\n" +
		"  }\r\n" +
		"}\r\n" +
		"OBJECT Page 50108 Meta Debt Empty Action Props\r\n" +
		"{\r\n" +
		"  PROPERTIES\r\n" +
		"  {\r\n" +
		"    SourceTable=Table36;\r\n" +
		"    ActionList=ACTIONS\r\n" +
		"    {\r\n" +
		"      { 11      ;2   ;Action    ;\r\n" +
		"                      CaptionML=[ENU=Pricelevel];\r\n" +
		"                      ToolTipML=;\r\n" +
		"                      ApplicationArea=#All;\r\n" +
		"                      Image=CoupledItem;\r\n" +
		"                      OnAction=BEGIN\r\n" +
		"                                 X := 1;\r\n" +
		"                               END; }\r\n" +
		"    }\r\n" +
		"  }\r\n" +
		"  CODE\r\n" +
		"  {\r\n" +
		"    VAR\r\n" +
		"      X@1000 : Integer;\r\n" +
		"    BEGIN\r\n" +
		"    END.\r\n" +
		"  }\r\n" +
		"}\r\n"
	parseDebtNoDiagnostics(t, src)
}

func TestMetaDebtNegative(t *testing.T) {
	cases := []struct {
		name    string
		src     string
		wantMsg string
	}{
		{
			name: "non-empty RDLDATA without END_OF_RDLDATA",
			src: "OBJECT Report 50110 Meta Debt Bad RDL\r\n" +
				"{\r\n" +
				"  PROPERTIES\r\n" +
				"  {\r\n" +
				"  }\r\n" +
				"  CODE\r\n" +
				"  {\r\n" +
				"    BEGIN\r\n" +
				"    END.\r\n" +
				"  }\r\n" +
				"  RDLDATA\r\n" +
				"  {\r\n" +
				"    <Report><Body>data</Body></Report>\r\n" +
				"  }\r\n" +
				"}\r\n",
			wantMsg: "missing END_OF_RDLDATA",
		},
		{
			name:    "unclosed string literal in procedure",
			src:     debtProcedure("      X := 'abc\r\n      Y := 1;"),
			wantMsg: "unclosed string literal",
		},
		{
			name: "missing semicolon between properties on separate lines",
			src: "OBJECT Table 50111 Meta Debt Missing Semicolon\r\n" +
				"{\r\n" +
				"  PROPERTIES\r\n" +
				"  {\r\n" +
				"    Editable=No\r\n" +
				"    CaptionML=[ENU=Test];\r\n" +
				"  }\r\n" +
				"  CODE\r\n" +
				"  {\r\n" +
				"    BEGIN\r\n" +
				"    END.\r\n" +
				"  }\r\n" +
				"}\r\n",
			wantMsg: "missing ';' before property CaptionML",
		},
		{
			name: "missing semicolon before Editable on next line",
			src: "OBJECT Table 50113 Meta Debt Missing Semicolon FieldClass\r\n" +
				"{\r\n" +
				"  PROPERTIES\r\n" +
				"  {\r\n" +
				"  }\r\n" +
				"  FIELDS\r\n" +
				"  {\r\n" +
				"    { 1 ; ;Amount ;Decimal ;FieldClass=FlowField\r\n" +
				"                             Editable=No }\r\n" +
				"  }\r\n" +
				"  CODE\r\n" +
				"  {\r\n" +
				"    BEGIN\r\n" +
				"    END.\r\n" +
				"  }\r\n" +
				"}\r\n",
			wantMsg: "missing ';' before property Editable",
		},
		{
			name: "empty property without semicolon before next property",
			src: "OBJECT Table 50112 Meta Debt Empty Property\r\n" +
				"{\r\n" +
				"  PROPERTIES\r\n" +
				"  {\r\n" +
				"    Editable=\r\n" +
				"    CaptionML=[ENU=Test];\r\n" +
				"  }\r\n" +
				"  CODE\r\n" +
				"  {\r\n" +
				"    BEGIN\r\n" +
				"    END.\r\n" +
				"  }\r\n" +
				"}\r\n",
			wantMsg: "expected property value after '='",
		},
		{
			name:    "FOREACH missing IN",
			src:     debtProcedure("      FOREACH X List DO;"),
			wantMsg: "expected 'IN' in FOREACH statement",
		},
		{
			name:    "FOREACH missing DO",
			src:     debtProcedure("      FOREACH X IN List;"),
			wantMsg: "expected 'DO' in FOREACH statement",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			parseDebtExpectDiagnostic(t, tc.src, tc.wantMsg)
		})
	}
}
