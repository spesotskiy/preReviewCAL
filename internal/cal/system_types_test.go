package cal

import "testing"

func TestIsSystemTypeMethodPositive(t *testing.T) {
	cases := []struct{ base, method string }{
		{"Record", "FindSet"},
		{"Record", "CalcSums"},
		{"rec", "validate"},
		{"Codeunit", "RUN"},
		{"Page", "RunModal"},
		{"Page", "SetTableView"},
		{"Form", "SaveAsPdf"},
		{"CurrPage", "SaveRecord"},
		{"CurrPage", "SetSelectionFilter"},
		{"Report", "RunRequestPage"},
		{"Report", "UseRequestPage"},
		{"CurrReport", "Skip"},
		{"CurrReport", "TotalsCausedBy"},
		{"XMLport", "SetDestination"},
		{"Port", "ImportFile"},
		{"CurrXMLport", "DataSetNamespaces"},
		{"Query", "TopNumberOfRows"},
		{"File", "CreateInStream"},
		{"File", "CreateOutStream"},
		{"File", "UploadIntoStream"},
		{"InStream", "Eos"},
		{"InStream", "ResetPosition"},
		{"OutStream", "WriteText"},
		{"Dialog", "Input"},
		{"BigText", "AddText"},
		{"RecordRef", "Field"},
		{"recordref", "field"},
		{"RecordRef", "FieldExist"},
		{"FieldRef", "GetEnumValueCaption"},
		{"KeyRef", "FieldIndex"},
		{"Variant", "IsRecordRef"},
		{"Variant", "IsGuid"},
		{"TestPage", "OpenNew"},
		{"TestRequestPage", "GotoRecord"},
		{"FilterPageBuilder", "AddFieldNo"},
		{"BLOB", "CreateInStream"},
		{"Media", "ImportStream"},
		{"MediaSet", "MediaId"},
		{"Notification", "AddAction"},
		{"SessionSettings", "RequestSessionUpdate"},
		{"  File  ", "  createinstream  "},
	}
	for _, tc := range cases {
		if !IsSystemTypeMethod(tc.base, tc.method) {
			t.Errorf("IsSystemTypeMethod(%q,%q) = false, want true", tc.base, tc.method)
		}
	}
}

func TestIsSystemTypeMethodNegative(t *testing.T) {
	cases := []struct{ base, method string }{
		{"File", "FINDSET"},
		{"UnknownType", "OPEN"},
		{"", "OPEN"},
		{"File", ""},
		{"  ", "  "},
		{"Codeunit", "FINDSET"},
		{"InStream", "WRITE"},
		{"Variant", "RUN"},
		{"Customer", "Validate"},
	}
	for _, tc := range cases {
		if IsSystemTypeMethod(tc.base, tc.method) {
			t.Errorf("IsSystemTypeMethod(%q,%q) = true, want false", tc.base, tc.method)
		}
	}
}

func TestSystemMethodReturnType(t *testing.T) {
	cases := []struct{ base, method, want string }{
		{"InStream", "EOS", "Boolean"},
		{"instream", "eos", "Boolean"},
		{"File", "CreateInStream", "InStream"},
		{"File", "CreateOutStream", "OutStream"},
		{"File", "Len", "Integer"},
		{"File", "Name", "Text"},
		{"RecordRef", "Field", "FieldRef"},
		{"RecordRef", "FieldIndex", "FieldRef"},
		{"RecordRef", "KeyIndex", "KeyRef"},
		{"RecordRef", "RecordId", "RecordID"},
		{"FieldRef", "Record", "RecordRef"},
		{"KeyRef", "Record", "RecordRef"},
		{"Record", "Count", "Integer"},
		{"Record", "Find", "Boolean"},
		{"Record", "RecordId", "RecordID"},
		{"Variant", "IsText", "Boolean"},
		{"Variant", "IsBigInteger", "Boolean"},
		{"Codeunit", "Run", "Boolean"},
		{"CurrReport", "PageNo", "Integer"},
		{"BigText", "Length", "Integer"},
		{"BigText", "GetSubText", "Text"},
		{"BLOB", "CreateInStream", "InStream"},
		{"FilterPageBuilder", "GetView", "Text"},
		{"Notification", "Id", "Guid"},
		// Void / unknown / non-method combinations.
		{"File", "Close", ""},
		{"File", "FindSet", ""},
		{"UnknownType", "Open", ""},
		{"", "", ""},
		{"InStream", "Write", ""},
	}
	for _, tc := range cases {
		if got := SystemMethodReturnType(tc.base, tc.method); got != tc.want {
			t.Errorf("SystemMethodReturnType(%q,%q) = %q, want %q", tc.base, tc.method, got, tc.want)
		}
	}
}

func TestIsSystemQualifier(t *testing.T) {
	positives := []string{
		"DATABASE", "Codeunit", "page", "FORM", "Report", "XMLport", "Port",
		"Query", "Table", "TextEncoding", "TransactionType", "ClientType",
		"ExecutionMode", "ReportFormat", "ObjectType", "DataClassification",
		"TableConnectionType", "SecurityFilter", "Action", "TestPermissions",
		"FieldClass", "FieldType", "NotificationScope", "DefaultLayout",
		"TestAction", "Verbosity", "ErrorLevel", "DataScopes",
		"GlobalTriggerManagement", "  database  ",
	}
	for _, q := range positives {
		if !IsSystemQualifier(q) {
			t.Errorf("IsSystemQualifier(%q) = false, want true", q)
		}
	}
	negatives := []string{"Customer", "", "  ", "Vendor", "CurrPage", "Record"}
	for _, q := range negatives {
		if IsSystemQualifier(q) {
			t.Errorf("IsSystemQualifier(%q) = true, want false", q)
		}
	}
}

func TestIsImplicitGlobalVar(t *testing.T) {
	cases := []struct {
		objectType, unitName, ident, wantType string
		wantOK                                bool
	}{
		{"Table", "OnValidate", "CurrFieldNo", "Integer", true},
		{"table", "", "currfieldno", "Integer", true},
		{"Report", "OnPreReport", "RequestOptionsPage", "Page", true},
		{"XMLport", "OnPreXmlPort", "RequestOptionsPage", "Page", true},
		{"xmlport", "", "requestoptionspage", "Page", true},
		{"Page", "OnOpenPage", "CurrPage", "CurrPage", true},
		{"page", "", "currpage", "CurrPage", true},
		{"Report", "OnPreReport", "CurrReport", "CurrReport", true},
		{"XMLport", "OnPreXmlPort", "CurrXMLport", "CurrXMLport", true},
		// Negatives: right variable, wrong object type.
		{"Codeunit", "MyProc", "CurrFieldNo", "", false},
		{"Page", "", "CurrFieldNo", "", false},
		{"Table", "", "CurrPage", "", false},
		{"Page", "", "CurrReport", "", false},
		{"Report", "", "CurrXMLport", "", false},
		{"Table", "", "RequestOptionsPage", "", false},
		{"Table", "", "SomethingElse", "", false},
		{"", "", "", "", false},
	}
	for _, tc := range cases {
		gotType, gotOK := IsImplicitGlobalVar(tc.objectType, tc.unitName, tc.ident)
		if gotType != tc.wantType || gotOK != tc.wantOK {
			t.Errorf("IsImplicitGlobalVar(%q,%q,%q) = (%q,%v), want (%q,%v)",
				tc.objectType, tc.unitName, tc.ident, gotType, gotOK, tc.wantType, tc.wantOK)
		}
	}
}

func TestIsStandardTriggerEvent(t *testing.T) {
	positives := []struct{ objectType, event string }{
		{"Table", "OnBeforeInsertEvent"},
		{"Table", "OnAfterInsertEvent"},
		{"Table", "OnBeforeModifyEvent"},
		{"Table", "OnAfterModifyEvent"},
		{"Table", "OnBeforeDeleteEvent"},
		{"Table", "OnAfterDeleteEvent"},
		{"Table", "OnBeforeRenameEvent"},
		{"Table", "OnAfterRenameEvent"},
		{"Table", "OnBeforeValidateEvent"},
		{"Table", "OnAfterValidateEvent"},
		{"Database", "OnBeforeInsertEvent"},
		{"database", "onaftervalidateevent"},
		{"Page", "OnOpenPageEvent"},
		{"Page", "OnClosePageEvent"},
		{"Page", "OnAfterGetRecordEvent"},
		{"Page", "OnAfterGetCurrRecordEvent"},
		{"Page", "OnNewRecordEvent"},
		{"Page", "OnInsertRecordEvent"},
		{"Page", "OnModifyRecordEvent"},
		{"Page", "OnDeleteRecordEvent"},
		{"Page", "OnQueryClosePageEvent"},
		{"Page", "OnBeforeActionEvent"},
		{"Page", "OnAfterActionEvent"},
		{"page", "onbeforevalidateevent"},
		{"  Table  ", "  OnBeforeInsertEvent  "},
	}
	for _, tc := range positives {
		if !IsStandardTriggerEvent(tc.objectType, tc.event) {
			t.Errorf("IsStandardTriggerEvent(%q,%q) = false, want true", tc.objectType, tc.event)
		}
	}
	negatives := []struct{ objectType, event string }{
		{"Codeunit", "OnBeforeInsertEvent"},
		{"Table", "OnOpenPageEvent"},
		{"Page", "OnAfterInsertEvent"},
		{"Report", "OnPreReport"},
		{"", ""},
		{"Table", ""},
	}
	for _, tc := range negatives {
		if IsStandardTriggerEvent(tc.objectType, tc.event) {
			t.Errorf("IsStandardTriggerEvent(%q,%q) = true, want false", tc.objectType, tc.event)
		}
	}
}
