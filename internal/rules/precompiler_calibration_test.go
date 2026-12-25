package rules

import (
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/objectfile"
)

func allPrecompilerConfig() *config.Config {
	cfg := config.AllDisabled()
	for _, code := range []string{
		config.RuleEventContract,
		config.RuleUnresolvedIdent,
		config.RuleCallSignature,
		config.RuleTypeMismatch,
		config.RuleDeclIntegrity,
		config.RuleMetadataRefs,
		config.RuleSyntaxErrors,
	} {
		cfg.SetRuleEnabled(code, true)
	}
	return cfg
}

// TestPrecompilerCalibrationRegressions covers real-world NAV 2017 RU CU61
// patterns discovered during full-database (6,825-object) Wave 4 calibration.
func TestPrecompilerCalibrationRegressions(t *testing.T) {
	ws := objectfile.NewWorkspaceIndex("", config.Default().FileNaming)

	// Table 15 (G/L Account) with apostrophe in Description, trailing dot in
	// unquoted TableRelation field name, and Option field.
	glTable := "OBJECT Table 15 G/L Account\r\n" +
		"{\r\n" +
		"  PROPERTIES\r\n" +
		"  {\r\n" +
		"    CaptionML=[ENU=G/L Account's Master];\r\n" +
		"  }\r\n" +
		"  FIELDS\r\n" +
		"  {\r\n" +
		"    { 1   ;   ;No.                 ;Code20        ;Description=Choose the account's number.;\r\n" +
		"                                                   ToolTipML=[ENU=Enter \"account number] }\r\n" +
		"    { 2   ;   ;Name                ;Text50        }\r\n" +
		"    { 3   ;   ;Account Type        ;Option        ;OptionString=Posting,Heading,Total }\r\n" +
		"    { 4   ;   ;Parent No.          ;Code20        ;TableRelation=\"G/L Account\".No. }\r\n" +
		"  }\r\n" +
		"  KEYS\r\n" +
		"  {\r\n" +
		"    {    ;No.                                     ;Clustered=Yes }\r\n" +
		"  }\r\n" +
		"  CODE\r\n" +
		"  {\r\n" +
		"    BEGIN\r\n" +
		"    END.\r\n" +
		"  }\r\n" +
		"}\r\n"

	// Table 5091 (Sales Cycle Stage) and Table 5093 (Opportunity Entry) with a
	// field named "Sales Cycle Stage" (tests DataItem field shadowing sibling DataItem).
	stageTable := "OBJECT Table 5091 Sales Cycle Stage\r\n" +
		"{\r\n" +
		"  FIELDS\r\n" +
		"  {\r\n" +
		"    { 1   ;   ;Stage               ;Integer       }\r\n" +
		"  }\r\n" +
		"  KEYS\r\n" +
		"  {\r\n" +
		"    {    ;Stage                                   ;Clustered=Yes }\r\n" +
		"  }\r\n" +
		"  CODE\r\n" +
		"  {\r\n" +
		"    BEGIN\r\n" +
		"    END.\r\n" +
		"  }\r\n" +
		"}\r\n"

	oppEntryTable := "OBJECT Table 5093 Opportunity Entry\r\n" +
		"{\r\n" +
		"  FIELDS\r\n" +
		"  {\r\n" +
		"    { 1   ;   ;Entry No.           ;Integer       }\r\n" +
		"    { 2   ;   ;Sales Cycle Stage   ;Integer       }\r\n" +
		"  }\r\n" +
		"  KEYS\r\n" +
		"  {\r\n" +
		"    {    ;Entry No.                               ;Clustered=Yes }\r\n" +
		"  }\r\n" +
		"  CODE\r\n" +
		"  {\r\n" +
		"    BEGIN\r\n" +
		"    END.\r\n" +
		"  }\r\n" +
		"}\r\n"

	for _, raw := range []string{glTable, stageTable, oppEntryTable} {
		obj, err := objectfile.Parse([]byte(raw))
		if err != nil {
			t.Fatalf("parse fixture: %v", err)
		}
		ws.RegisterObject(obj)
	}

	cfg := allPrecompilerConfig()

	t.Run("table_apostrophe_unmatched_quote_and_trailing_dot_relation", func(t *testing.T) {
		res, err := ProcessWithOptions([]byte(glTable), cfg, ws, ProcessOptions{Mode: ModeAnalyze})
		if err != nil {
			t.Fatalf("process table: %v", err)
		}
		if len(res.Diagnostics) != 0 {
			t.Fatalf("expected 0 diagnostics, got %+v", res.Diagnostics)
		}
	})

	t.Run("report_nav2017_dataset_implicit_fields_requestpage_and_rdldata", func(t *testing.T) {
		reportSrc := "OBJECT Report 50120 Calibration Report\r\n" +
			"{\r\n" +
			"  PROPERTIES\r\n" +
			"  {\r\n" +
			"    OnPreReport=BEGIN\r\n" +
			"                  GLFilter := \"G/L Account\".GETFILTERS;\r\n" +
			"                END;\r\n" +
			"  }\r\n" +
			"  DATASET\r\n" +
			"  {\r\n" +
			"    { 1000;    ;DataItem;                    ;\r\n" +
			"               DataItemTable=Table15;\r\n" +
			"               OnAfterGetRecord=BEGIN\r\n" +
			"                                  IF \"Account Type\" = \"Account Type\"::\"2\" THEN\r\n" +
			"                                    GLFilter := Name;\r\n" +
			"                                END; }\r\n" +
			"    { 1001;1   ;DataItem;                    ;\r\n" +
			"               DataItemTable=Table5091 }\r\n" +
			"    { 1002;1   ;DataItem;                    ;\r\n" +
			"               DataItemTable=Table5093;\r\n" +
			"               OnAfterGetRecord=BEGIN\r\n" +
			"                                  CurrStage := \"Sales Cycle Stage\";\r\n" +
			"                                END; }\r\n" +
			"  }\r\n" +
			"  REQUESTPAGE\r\n" +
			"  {\r\n" +
			"    PROPERTIES\r\n" +
			"    {\r\n" +
			"      SourceTable=Table15;\r\n" +
			"      OnOpenPage=BEGIN\r\n" +
			"                   GET(\"No.\");\r\n" +
			"                 END;\r\n" +
			"      OnQueryClosePage=BEGIN\r\n" +
			"                         IF CloseAction = ACTION::OK THEN\r\n" +
			"                           GLFilter := Name;\r\n" +
			"                       END;\r\n" +
			"    }\r\n" +
			"    CONTROLS\r\n" +
			"    {\r\n" +
			"      { 1 ;0 ;Field ;SourceExpr=GLFilter;\r\n" +
			"                     OnLookup=BEGIN\r\n" +
			"                                Text := Name;\r\n" +
			"                              END; }\r\n" +
			"    }\r\n" +
			"  }\r\n" +
			"  CODE\r\n" +
			"  {\r\n" +
			"    VAR\r\n" +
			"      GLFilter@1000 : Text;\r\n" +
			"      CurrStage@1001 : Integer;\r\n" +
			"    BEGIN\r\n" +
			"    END.\r\n" +
			"  }\r\n" +
			"  RDLDATA\r\n" +
			"  {\r\n" +
			"    <Report />\r\n" +
			"    END_OF_RDLDATA\r\n" +
			"  }\r\n" +
			"}\r\n"

		for _, mode := range []ProcessMode{ModeFix, ModeAnalyze} {
			res, err := ProcessWithOptions([]byte(reportSrc), cfg, ws, ProcessOptions{Mode: mode})
			if err != nil {
				t.Fatalf("mode %d process report: %v", mode, err)
			}
			if len(res.Diagnostics) != 0 {
				t.Fatalf("mode %d: expected 0 diagnostics, got %+v", mode, res.Diagnostics)
			}
		}
	})

	t.Run("xmlport_unnamed_table_and_record_field_args", func(t *testing.T) {
		xmlSrc := "OBJECT XMLport 50121 Calibration XMLport\r\n" +
			"{\r\n" +
			"  PROPERTIES\r\n" +
			"  {\r\n" +
			"    OnPreXMLport=BEGIN\r\n" +
			"                   IF \"G/L Account\".GETFILTER(\"No.\") <> '' THEN\r\n" +
			"                     \"G/L Account\".SETCURRENTKEY(\"No.\");\r\n" +
			"                 END;\r\n" +
			"  }\r\n" +
			"  ELEMENTS\r\n" +
			"  {\r\n" +
			"    { [{11111111-1111-1111-1111-111111111111}];  ;Root      ;Element ;Text  }\r\n" +
			"    { [{22222222-2222-2222-2222-222222222222}];1 ;glAccount ;Element ;Table ;\r\n" +
			"                                                  SourceTable=Table15 }\r\n" +
			"  }\r\n" +
			"  CODE\r\n" +
			"  {\r\n" +
			"    BEGIN\r\n" +
			"    END.\r\n" +
			"  }\r\n" +
			"}\r\n"
		res, err := ProcessWithOptions([]byte(xmlSrc), cfg, ws, ProcessOptions{Mode: ModeAnalyze})
		if err != nil {
			t.Fatalf("process xmlport: %v", err)
		}
		if len(res.Diagnostics) != 0 {
			t.Fatalf("expected 0 diagnostics, got %+v", res.Diagnostics)
		}
	})

	t.Run("codeunit_array_tryfunction_query_virtual_tables_and_builtins", func(t *testing.T) {
		cuSrc := "OBJECT Codeunit 50122 Calibration Codeunit\r\n" +
			"{\r\n" +
			"  PROPERTIES\r\n" +
			"  {\r\n" +
			"  }\r\n" +
			"  CODE\r\n" +
			"  {\r\n" +
			"    [TryFunction]\r\n" +
			"    LOCAL PROCEDURE TryWork@1(VAR Lines@1000 : ARRAY [6] OF Text[100]);\r\n" +
			"    BEGIN\r\n" +
			"      Lines[1] := 'ok';\r\n" +
			"    END;\r\n" +
			"\r\n" +
			"    LOCAL PROCEDURE RunAll@2() : Text;\r\n" +
			"    VAR\r\n" +
			"      Arr@1000 : ARRAY [6] OF Text[100];\r\n" +
			"      GLAcc@1001 : Record 15;\r\n" +
			"      UserProp@1002 : Record 2000000121;\r\n" +
			"      ObjMeta@1003 : Record 2000000071;\r\n" +
			"      LicPerm@1004 : Record 2000000043;\r\n" +
			"      InStr@1005 : InStream;\r\n" +
			"      Q@1006 : Query 5400;\r\n" +
			"      TP@1007 : TestPage 1;\r\n" +
			"      DecLoop@1008 : Decimal;\r\n" +
			"      Txt@1009 : Text;\r\n" +
			"    BEGIN\r\n" +
			"      IF TryWork(Arr) THEN;\r\n" +
			"      GLAcc.CONSISTENT(TRUE);\r\n" +
			"      ObjMeta.\"User AL Code\".CREATEINSTREAM(InStr);\r\n" +
			"      IF LicPerm.\"Object Type\" = LicPerm.\"Object Type\"::TableData THEN;\r\n" +
			"      Q.SETRANGE(Some_Col,1);\r\n" +
			"      Txt := Q.COLUMNCAPTION(Some_Col);\r\n" +
			"      WITH Q DO\r\n" +
			"        WHILE READ DO\r\n" +
			"          Txt := FORMAT(Some_Col);\r\n" +
			"      IF TP.FINDFIRSTFIELD(\"No.\",'1000') THEN;\r\n" +
			"      FOR DecLoop := 1 TO 10 DO;\r\n" +
			"      IF RECORDLEVELLOCKING THEN;\r\n" +
			"      EXIT(UserProp.\"Authentication Object ID\");\r\n" +
			"    END;\r\n" +
			"\r\n" +
			"    BEGIN\r\n" +
			"    END.\r\n" +
			"  }\r\n" +
			"}\r\n"
		res, err := ProcessWithOptions([]byte(cuSrc), cfg, ws, ProcessOptions{Mode: ModeAnalyze})
		if err != nil {
			t.Fatalf("process codeunit: %v", err)
		}
		if len(res.Diagnostics) != 0 {
			t.Fatalf("expected 0 diagnostics, got %+v", res.Diagnostics)
		}
	})
}
