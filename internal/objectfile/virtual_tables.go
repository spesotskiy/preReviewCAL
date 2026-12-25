package objectfile

import (
	"strings"
	"sync"
)

// Virtual/system tables in Microsoft Dynamics NAV 2017 live at IDs
// >= 2000000000. They are not present in --symbols-dir text exports, so a
// built-in read-only registry supplies their field schemas to the workspace
// index. Field names, types and option strings follow the NAV 2017 system
// table definitions.
const virtualTableIDBase = 2000000000

// IsVirtualTableID reports whether id belongs to the virtual/system table
// range (id >= 2000000000).
func IsVirtualTableID(id int) bool {
	return id >= virtualTableIDBase
}

// virtualFieldDef is the declarative form of one virtual table field.
type virtualFieldDef struct {
	id       int
	name     string
	dataType string   // raw NAV type token, e.g. "Code20", "Text250", "Option"
	options  []string // OptionString values for Option fields, nil otherwise
}

func vFld(id int, name, dataType string) virtualFieldDef {
	return virtualFieldDef{id: id, name: name, dataType: dataType}
}

func vOpt(id int, name string, options []string) virtualFieldDef {
	return virtualFieldDef{id: id, name: name, dataType: "Option", options: options}
}

// virtualTableDef is the declarative form of one virtual/system table.
type virtualTableDef struct {
	id     int
	name   string
	pk     []string
	fields []virtualFieldDef
}

// Recurring OptionString value lists (NAV 2017).
var (
	objectTypeOptions = []string{
		"TableData", "Table", "Form", "Report", "Dataport", "Codeunit",
		"XMLport", "MenuSuite", "Page", "Query", "System", "FieldNumber",
		"LimitedUsageTableData", "TablePage", "PageExtension", "TableExtension",
		"DebuggerBreakpoint", "DebuggerCallStack", "DebuggerVariable",
		"DebuggerWatchValue", "DebuggerWatch",
	}
	// Object Type values on Permission / Permission Range (note "Table Data").
	permissionObjectTypeOptions = []string{
		"Table Data", "Table", "Form", "Report", "Dataport", "Codeunit",
		"XMLport", "MenuSuite", "Page", "Query", "System",
	}
	permissionOptions = []string{"", "Yes", "Indirect"}
	// Object Type values on AllObj / AllObjWithCaption, including the
	// empty members reserved for the obsolete Form/Dataport slots.
	allObjTypeOptions = []string{
		"TableData", "Table", "", "Report", "", "Codeunit", "XMLport",
		"MenuSuite", "Page", "Query", "System", "FieldNumber",
	}
	fieldTypeOptions = []string{
		"TableFilter", "RecordID", "OemText", "Date", "Time", "DateFormula",
		"Decimal", "Media", "MediaSet", "Text", "Code", "Binary", "BLOB",
		"Boolean", "Integer", "OemCode", "Option", "BigInteger", "Duration",
		"GUID", "DateTime",
	}
	fieldClassOptions         = []string{"Normal", "FlowField", "FlowFilter"}
	obsoleteStateOptions      = []string{"No", "Pending", "Removed"}
	dataClassificationOptions = []string{
		"", "CustomerContent", "OrganizationIdentifiableInformation",
		"PersonalData", "SensitivePersonalData", "EmployeeRelated",
		"ToBeClassified", "EndUserIdentifiableInformation", "AccountData",
		"EndUserPseudonymousIdentifiers", "SystemMetadata",
	}
	clientTypeOptions = []string{
		"Windows Client", "SharePoint Client", "Web Service", "Client Service",
		"NAS", "Background", "Management Client", "Web Client", "Unknown",
		"Tablet", "Phone", "Desktop",
	}
	periodTypeOptions       = []string{"Date", "Week", "Month", "Quarter", "Year"}
	securityFilterOptions   = []string{"", "Filtered", "Yes"}
	sessionLoginTypeOptions = []string{
		"Interactive", "Web Service", "Background", "Designer", "NAV Server",
		"Portal", "External", "Unknown",
	}
	publisherObjectTypeOptions = permissionObjectTypeOptions
	publishedElementOptions    = []string{
		"Function", "ControlAddIn", "Query", "PageAction", "TableField",
	}
	pageTypeOptions = []string{
		"Card", "List", "Document", "Worksheet", "ConfirmationDialog",
		"RoleCenter", "ListPart", "ListPlus",
	}
	sessionEventTypeOptions = []string{"Login", "Logout", "AuthenticationFailed", "Startup"}
	stateOptions            = []string{"Enabled", "Disabled"}
	licenseTypeOptions      = []string{
		"Full User", "Limited User", "Device Only User", "Windows Group",
		"External User", "Application",
	}
	scopeOptions = []string{"System", "Tenant"}
)

// virtualTableDefs lists the built-in NAV 2017 virtual/system tables.
// Field IDs follow the order of the NAV 2017 table definitions.
func virtualTableDefs() []virtualTableDef {
	return []virtualTableDef{
		{
			id:   2000000001,
			name: "Object",
			pk:   []string{"Type", "Company Name", "ID"},
			fields: []virtualFieldDef{
				vOpt(1, "Type", objectTypeOptions),
				vFld(2, "Company Name", "Text30"),
				vFld(3, "ID", "Integer"),
				vFld(4, "Name", "Text30"),
				vFld(5, "Modified", "Boolean"),
				vFld(6, "Compiled", "Boolean"),
				vFld(7, "BLOB Reference", "BLOB"),
				vFld(8, "BLOB Size", "Integer"),
				vFld(9, "DBM Table No.", "Integer"),
				vFld(10, "Date", "Date"),
				vFld(11, "Time", "Time"),
				vFld(12, "Version List", "Text250"),
				vFld(13, "Locked", "Boolean"),
				vFld(14, "Locked By", "Text50"),
				vFld(20, "Caption", "Text250"),
			},
		},
		{
			id:   2000000004,
			name: "Permission Set",
			pk:   []string{"Role ID"},
			fields: []virtualFieldDef{
				vFld(1, "Role ID", "Code20"),
				vFld(2, "Name", "Text50"),
			},
		},
		{
			id:   2000000005,
			name: "Permission",
			pk:   []string{"Role ID", "Object Type", "Object ID"},
			fields: []virtualFieldDef{
				vFld(1, "Role ID", "Code20"),
				vOpt(2, "Object Type", permissionObjectTypeOptions),
				vFld(3, "Object ID", "Integer"),
				vFld(5, "Object Name", "Text30"),
				vOpt(6, "Read Permission", permissionOptions),
				vOpt(7, "Insert Permission", permissionOptions),
				vOpt(8, "Modify Permission", permissionOptions),
				vOpt(9, "Delete Permission", permissionOptions),
				vOpt(10, "Execute Permission", permissionOptions),
				vOpt(11, "Security Filter", securityFilterOptions),
				vFld(12, "Role Name", "Text30"),
			},
		},
		{
			id:   2000000006,
			name: "Company",
			pk:   []string{"Name"},
			fields: []virtualFieldDef{
				vFld(1, "Name", "Text30"),
				vFld(2, "Evaluation Company", "Boolean"),
			},
		},
		{
			id:   2000000007,
			name: "Date",
			pk:   []string{"Period Type", "Period Start"},
			fields: []virtualFieldDef{
				vOpt(1, "Period Type", periodTypeOptions),
				vFld(2, "Period Start", "Date"),
				vFld(3, "Period End", "Date"),
				vFld(4, "Period No.", "Integer"),
				vFld(5, "Period Name", "Text30"),
			},
		},
		{
			id:   2000000008,
			name: "Drive",
			pk:   []string{"Drive"},
			fields: []virtualFieldDef{
				vFld(1, "Drive", "Text250"),
				vFld(2, "Size (KB)", "Integer"),
				vFld(3, "Free (KB)", "Integer"),
				vFld(4, "Removable", "Boolean"),
			},
		},
		{
			id:   2000000009,
			name: "Session",
			pk:   []string{"Connection ID"},
			fields: []virtualFieldDef{
				vFld(1, "Connection ID", "Integer"),
				vFld(2, "User ID", "Text50"),
				vFld(3, "My Session", "Boolean"),
				vFld(4, "Login Datetime", "DateTime"),
				vFld(5, "Database Name", "Text250"),
				vFld(6, "Application Name", "Text250"),
				vOpt(7, "Login Type", sessionLoginTypeOptions),
				vFld(8, "Host Name", "Text250"),
				vFld(9, "CPU Time (ms)", "Integer"),
				vFld(10, "Memory Usage (KB)", "Integer"),
				vFld(11, "Physical I/O", "Integer"),
				vFld(12, "Idle Time", "Duration"),
				vFld(13, "Blocked", "Boolean"),
				vFld(14, "Wait Time (ms)", "Integer"),
				vFld(15, "Blocking Connection ID", "Integer"),
				vFld(16, "Blocking User ID", "Text50"),
				vFld(17, "Blocking Host Name", "Text250"),
				vFld(18, "Blocking Object", "Text250"),
			},
		},
		{
			id:   2000000022,
			name: "File",
			pk:   []string{"Path"},
			fields: []virtualFieldDef{
				vFld(1, "Path", "Text250"),
				vFld(2, "Is a file", "Boolean"),
				vFld(3, "Name", "Text250"),
				vFld(4, "Size", "Integer"),
				vFld(5, "Date", "Date"),
				vFld(6, "Time", "Time"),
				vFld(7, "Data", "BLOB"),
			},
		},
		{
			id:   2000000026,
			name: "Integer",
			pk:   []string{"Number"},
			fields: []virtualFieldDef{
				vFld(1, "Number", "Integer"),
			},
		},
		{
			id:   2000000028,
			name: "Table Information",
			pk:   []string{"Company Name", "Table No."},
			fields: []virtualFieldDef{
				vFld(1, "Company Name", "Text30"),
				vFld(2, "Table No.", "Integer"),
				vFld(3, "Table Name", "Text30"),
				vFld(4, "No. of Records", "Integer"),
				vFld(5, "Record Size", "Integer"),
				vFld(6, "Size (KB)", "Integer"),
			},
		},
		{
			id:   2000000029,
			name: "System Object",
			pk:   []string{"Object Type", "Object ID"},
			fields: []virtualFieldDef{
				vOpt(1, "Object Type", allObjTypeOptions),
				vFld(2, "Object ID", "Integer"),
				vFld(3, "Object Name", "Text30"),
				vFld(4, "Object Caption", "Text250"),
			},
		},
		{
			id:   2000000038,
			name: "AllObj",
			pk:   []string{"Object Type", "Object ID"},
			fields: []virtualFieldDef{
				vOpt(1, "Object Type", allObjTypeOptions),
				vFld(2, "Object ID", "Integer"),
				vFld(3, "Object Name", "Text30"),
				vFld(4, "App Package ID", "GUID"),
			},
		},
		{
			id:   2000000039,
			name: "Printer",
			pk:   []string{"ID"},
			fields: []virtualFieldDef{
				vFld(1, "ID", "Text250"),
				vFld(2, "Name", "Text30"),
				vFld(3, "Device", "Text250"),
			},
		},
		{
			id:   2000000041,
			name: "Field",
			pk:   []string{"TableNo", "No."},
			fields: []virtualFieldDef{
				vFld(1, "TableNo", "Integer"),
				vFld(2, "No.", "Integer"),
				vFld(3, "TableName", "Text30"),
				vFld(4, "FieldName", "Text80"),
				vOpt(5, "Type", fieldTypeOptions),
				vFld(6, "Len", "Integer"),
				vOpt(7, "Class", fieldClassOptions),
				vFld(8, "Enabled", "Boolean"),
				vFld(9, "Type Name", "Text250"),
				vFld(10, "Field Caption", "Text250"),
				vFld(11, "RelationTableNo", "Integer"),
				vFld(12, "RelationFieldNo", "Integer"),
				vFld(13, "SQLDataType", "Text80"),
				vFld(14, "OptionString", "Text250"),
				vFld(15, "IsPartOfPrimaryKey", "Boolean"),
				vOpt(16, "ObsoleteState", obsoleteStateOptions),
				vFld(17, "ObsoleteReason", "Text250"),
				vOpt(18, "DataClassification", dataClassificationOptions),
			},
		},
		{
			id:   2000000040,
			name: "License Information",
			pk:   []string{"Line No."},
			fields: []virtualFieldDef{
				vFld(1, "Line No.", "Integer"),
				vFld(2, "Text", "Text250"),
			},
		},
		{
			id:   2000000043,
			name: "License Permission",
			pk:   []string{"Object Type", "Object Number"},
			fields: []virtualFieldDef{
				vOpt(1, "Object Type", objectTypeOptions),
				vFld(2, "Object Number", "Integer"),
				vOpt(3, "Read Permission", permissionOptions),
				vOpt(4, "Insert Permission", permissionOptions),
				vOpt(5, "Modify Permission", permissionOptions),
				vOpt(6, "Delete Permission", permissionOptions),
				vOpt(7, "Execute Permission", permissionOptions),
			},
		},
		{
			id:   2000000044,
			name: "Permission Range",
			pk:   []string{"Object Type", "Object ID"},
			fields: []virtualFieldDef{
				vOpt(1, "Object Type", permissionObjectTypeOptions),
				vFld(2, "Object ID", "Integer"),
				vFld(3, "Object Name", "Text30"),
				vOpt(4, "Read Permission", permissionOptions),
				vOpt(5, "Insert Permission", permissionOptions),
				vOpt(6, "Modify Permission", permissionOptions),
				vOpt(7, "Delete Permission", permissionOptions),
				vOpt(8, "Execute Permission", permissionOptions),
			},
		},
		{
			id:   2000000048,
			name: "Session Event",
			pk:   []string{"Server Instance ID", "Session ID", "Event Datetime"},
			fields: []virtualFieldDef{
				vFld(1, "User SID", "Text250"),
				vFld(2, "Server Instance ID", "GUID"),
				vFld(3, "Session ID", "Integer"),
				vOpt(4, "Event Type", sessionEventTypeOptions),
				vFld(5, "Event Datetime", "DateTime"),
				vOpt(6, "Client Type", clientTypeOptions),
				vFld(7, "Database Name", "Text250"),
				vFld(8, "Client Computer Name", "Text250"),
				vFld(9, "User ID", "Text50"),
				vFld(10, "Comment", "Text250"),
				vFld(11, "Session Unique ID", "GUID"),
			},
		},
		{
			id:   2000000049,
			name: "Code Coverage",
			pk:   []string{"Object Type", "Object ID", "Line No."},
			fields: []virtualFieldDef{
				vOpt(1, "Object Type", objectTypeOptions),
				vFld(2, "Object ID", "Integer"),
				vFld(3, "Line No.", "Integer"),
				vOpt(4, "Line Type", []string{"Object", "Trigger/Function", "Code", "Empty"}),
				vFld(5, "Line", "Text250"),
				vFld(6, "No. of Hits", "Integer"),
			},
		},
		{
			id:   2000000053,
			name: "Access Control",
			pk:   []string{"User Security ID", "Role ID", "Company Name", "Scope", "App ID"},
			fields: []virtualFieldDef{
				vFld(1, "User Security ID", "GUID"),
				vFld(2, "Role ID", "Code20"),
				vFld(3, "Company Name", "Text30"),
				vOpt(4, "Scope", scopeOptions),
				vFld(5, "App ID", "GUID"),
				vFld(6, "User Name", "Text50"),
				vFld(7, "Role Name", "Text50"),
				vFld(8, "App Name", "Text250"),
			},
		},
		{
			id:   2000000058,
			name: "AllObjWithCaption",
			pk:   []string{"Object Type", "Object ID", "Object Name"},
			fields: []virtualFieldDef{
				vOpt(1, "Object Type", allObjTypeOptions),
				vFld(2, "Object ID", "Integer"),
				vFld(3, "Object Name", "Text30"),
				vFld(4, "Object Caption", "Text250"),
				vFld(5, "Object Subtype", "Text30"),
				vFld(6, "App Package ID", "GUID"),
			},
		},
		{
			id:   2000000063,
			name: "Key",
			pk:   []string{"TableNo", "No."},
			fields: []virtualFieldDef{
				vFld(1, "TableNo", "Integer"),
				vFld(2, "No.", "Integer"),
				vFld(3, "TableName", "Text30"),
				vFld(4, "Key", "Text250"),
				vFld(5, "SumIndexFields", "Text250"),
				vFld(6, "SQLIndex", "Text250"),
				vFld(7, "Enabled", "Boolean"),
				vFld(8, "MaintainSQLIndex", "Boolean"),
				vFld(9, "MaintainSIFTIndex", "Boolean"),
				vFld(10, "Clustered", "Boolean"),
				vOpt(11, "ObsoleteState", obsoleteStateOptions),
				vFld(12, "ObsoleteReason", "Text250"),
			},
		},
		{
			id:   2000000071,
			name: "Object Metadata",
			pk:   []string{"Object Type", "Object ID"},
			fields: []virtualFieldDef{
				vOpt(1, "Object Type", objectTypeOptions),
				vFld(2, "Object ID", "Integer"),
				vFld(3, "Metadata", "BLOB"),
				vFld(4, "User Code", "BLOB"),
				vFld(5, "User AL Code", "BLOB"),
				vFld(6, "Metadata Version", "Integer"),
				vFld(7, "Hash", "Text250"),
				vFld(8, "Object Flags", "Integer"),
			},
		},
		{
			id:   2000000072,
			name: "Profile",
			pk:   []string{"Profile ID"},
			fields: []virtualFieldDef{
				vFld(1, "Profile ID", "Code30"),
				vFld(2, "Description", "Text250"),
				vOpt(3, "Owner", scopeOptions),
				vFld(4, "Role Center ID", "Integer"),
				vFld(5, "Default Role Center", "Boolean"),
				vFld(6, "Disable Personalization", "Boolean"),
				vFld(7, "App ID", "GUID"),
				vOpt(8, "Scope", scopeOptions),
			},
		},
		{
			id:   2000000110,
			name: "Active Session",
			pk:   []string{"Server Instance ID", "Session ID"},
			fields: []virtualFieldDef{
				vFld(1, "Server Instance ID", "GUID"),
				vFld(2, "Session ID", "Integer"),
				vFld(3, "Server Computer Name", "Text250"),
				vFld(4, "User ID", "Code50"),
				vOpt(5, "Client Type", clientTypeOptions),
				vFld(6, "Client Computer Name", "Text250"),
				vFld(7, "Login Datetime", "DateTime"),
				vFld(8, "Database Name", "Text250"),
				vFld(9, "Session Unique ID", "GUID"),
			},
		},
		{
			id:   2000000120,
			name: "User",
			pk:   []string{"User Security ID"},
			fields: []virtualFieldDef{
				vFld(1, "User Security ID", "GUID"),
				vFld(2, "User Name", "Code50"),
				vFld(3, "Full Name", "Text50"),
				vOpt(4, "State", stateOptions),
				vFld(5, "Expiry Date", "Date"),
				vFld(6, "Windows Security ID", "Text250"),
				vFld(7, "Change Password", "Boolean"),
				vOpt(8, "License Type", licenseTypeOptions),
				vFld(9, "Authentication Email", "Text250"),
				vFld(10, "Contact Email", "Text250"),
				vFld(11, "Exchange Identifier", "GUID"),
				vFld(12, "Application ID", "GUID"),
			},
		},
		{
			id:   2000000121,
			name: "User Property",
			pk:   []string{"User Security ID"},
			fields: []virtualFieldDef{
				vFld(1, "User Security ID", "GUID"),
				vFld(2, "Password", "Text250"),
				vFld(3, "Name Identifier", "Text250"),
				vFld(4, "Authentication Key", "GUID"),
				vFld(5, "WebServices Key", "GUID"),
				vFld(6, "WebServices Key Expiry Date", "DateTime"),
				vFld(7, "Authentication Object ID", "Text250"),
			},
		},
		{
			id:   2000000136,
			name: "Table Metadata",
			pk:   []string{"ID"},
			fields: []virtualFieldDef{
				vFld(1, "ID", "Integer"),
				vFld(2, "Name", "Text30"),
				vFld(3, "Caption", "Text250"),
				vFld(4, "LookupPageID", "Integer"),
				vFld(5, "DrillDownPageID", "Integer"),
				vFld(6, "DataCaptionFields", "Text250"),
				vFld(7, "PasteIsValid", "Boolean"),
				vFld(8, "LinkedObject", "Integer"),
				vFld(9, "DataPerCompany", "Boolean"),
				vOpt(10, "ObsoleteState", obsoleteStateOptions),
				vFld(11, "ObsoleteReason", "Text250"),
				vFld(12, "DataIsExternal", "Boolean"),
				vOpt(13, "TableType", []string{"Normal", "CRM", "ExternalSQL", "Exchange", "MicrosoftGraph"}),
			},
		},
		{
			id:   2000000138,
			name: "Page Metadata",
			pk:   []string{"ID"},
			fields: []virtualFieldDef{
				vFld(1, "ID", "Integer"),
				vFld(2, "Name", "Text30"),
				vFld(3, "Caption", "Text250"),
				vOpt(4, "PageType", pageTypeOptions),
				vFld(5, "CardPageID", "Integer"),
				vFld(6, "SourceTable", "Integer"),
				vFld(7, "SourceTableTemporary", "Boolean"),
				vFld(8, "Editable", "Boolean"),
				vFld(9, "InsertAllowed", "Boolean"),
				vFld(10, "ModifyAllowed", "Boolean"),
				vFld(11, "DeleteAllowed", "Boolean"),
				vFld(12, "DelayedInsert", "Boolean"),
			},
		},
		{
			id:   2000000140,
			name: "Event Subscription",
			pk: []string{
				"Subscriber Codeunit ID", "Subscriber Function",
				"Publisher Object Type", "Publisher Object ID",
				"Publisher Event Function", "Published Element",
				"Subscriber Instance",
			},
			fields: []virtualFieldDef{
				vFld(1, "Subscriber Codeunit ID", "Integer"),
				vFld(2, "Subscriber Function", "Text250"),
				vOpt(3, "Publisher Object Type", publisherObjectTypeOptions),
				vFld(4, "Publisher Object ID", "Integer"),
				vFld(5, "Publisher Event Function", "Text250"),
				vOpt(6, "Published Element", publishedElementOptions),
				vFld(7, "Active", "Boolean"),
				vFld(8, "Error Information", "Text250"),
				vFld(9, "Number of Calls", "Integer"),
				vFld(10, "Subscriber Instance", "Text250"),
				vFld(11, "Originating App Name", "Text250"),
			},
		},
	}
}

// buildVirtualSchema materializes one declarative definition into a
// TableSchema with the same shape SchemaFromObject produces. The result is
// treated as immutable after publication.
func buildVirtualSchema(def virtualTableDef) *TableSchema {
	fields := make(map[string]string, len(def.fields))
	fieldDefs := make(map[string]*TableField, len(def.fields))
	fieldsByID := make(map[int]*TableField, len(def.fields))
	fieldOptions := make(map[string][]string)

	for i := range def.fields {
		fd := def.fields[i]
		baseType, length := ParseFieldDataType(fd.dataType)
		f := &TableField{
			ID:            fd.id,
			Name:          fd.name,
			DataType:      fd.dataType,
			BaseType:      baseType,
			Length:        length,
			FieldClass:    "Normal",
			Enabled:       true,
			TableRelation: nil,
		}
		lower := strings.ToLower(fd.name)
		fields[lower] = fd.name
		fieldDefs[lower] = f
		fieldsByID[fd.id] = f
		if fd.options != nil {
			opts := make([]string, len(fd.options))
			copy(opts, fd.options)
			fieldOptions[lower] = opts
		}
	}

	var pk []string
	if len(def.pk) > 0 {
		pk = append([]string(nil), def.pk...)
	}

	return &TableSchema{
		TableID:        def.id,
		ObjectType:     "Table",
		TableName:      def.name,
		Fields:         fields,
		FieldDefs:      fieldDefs,
		FieldsByID:     fieldsByID,
		PrimaryKey:     pk,
		FieldOptions:   fieldOptions,
		ProcSignatures: map[string]ProcSignature{},
		Procs:          map[string]string{},
		IsVirtual:      true,
	}
}

var (
	virtualTablesOnce sync.Once
	virtualTablesByID map[int]*TableSchema
)

func initVirtualTables() {
	virtualTablesOnce.Do(func() {
		defs := virtualTableDefs()
		m := make(map[int]*TableSchema, len(defs))
		for _, def := range defs {
			m[def.id] = buildVirtualSchema(def)
		}
		virtualTablesByID = m
	})
}

// LookupVirtualTable returns the schema for a known NAV 2017 virtual/system
// table, or nil when id is not a registered virtual table. The returned
// schema is shared and must not be mutated by callers. Safe for concurrent
// use.
func LookupVirtualTable(id int) *TableSchema {
	initVirtualTables()
	return virtualTablesByID[id]
}
