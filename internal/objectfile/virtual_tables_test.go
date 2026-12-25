package objectfile

import (
	"reflect"
	"strings"
	"sync"
	"testing"
)

func mustVirtualTable(t *testing.T, id int, name string) *TableSchema {
	t.Helper()
	ts := LookupVirtualTable(id)
	if ts == nil {
		t.Fatalf("LookupVirtualTable(%d) = nil, want table %q", id, name)
	}
	if ts.TableName != name {
		t.Fatalf("LookupVirtualTable(%d).TableName = %q, want %q", id, ts.TableName, name)
	}
	if ts.TableID != id {
		t.Fatalf("LookupVirtualTable(%d).TableID = %d, want %d", id, ts.TableID, id)
	}
	return ts
}

func mustVirtualField(t *testing.T, ts *TableSchema, name string) *TableField {
	t.Helper()
	lower := strings.ToLower(name)
	canon, ok := ts.Fields[lower]
	if !ok {
		t.Fatalf("table %d (%s): Fields[%q] missing", ts.TableID, ts.TableName, lower)
	}
	if canon != name {
		t.Fatalf("table %d (%s): Fields[%q] = %q, want canonical %q", ts.TableID, ts.TableName, lower, canon, name)
	}
	f := ts.Field(name)
	if f == nil {
		t.Fatalf("table %d (%s): Field(%q) = nil", ts.TableID, ts.TableName, name)
	}
	if f.Name != name {
		t.Fatalf("table %d (%s): Field(%q).Name = %q", ts.TableID, ts.TableName, name, f.Name)
	}
	if ts.FieldByID(f.ID) != f {
		t.Fatalf("table %d (%s): FieldsByID[%d] does not resolve to field %q", ts.TableID, ts.TableName, f.ID, name)
	}
	if !f.Enabled {
		t.Fatalf("table %d (%s): field %q is not Enabled", ts.TableID, ts.TableName, name)
	}
	if f.FieldClass != "Normal" {
		t.Fatalf("table %d (%s): field %q FieldClass = %q, want Normal", ts.TableID, ts.TableName, name, f.FieldClass)
	}
	return f
}

func assertFieldType(t *testing.T, ts *TableSchema, name, baseType string, length int) {
	t.Helper()
	f := mustVirtualField(t, ts, name)
	if f.BaseType != baseType {
		t.Fatalf("table %d (%s): field %q BaseType = %q, want %q", ts.TableID, ts.TableName, name, f.BaseType, baseType)
	}
	if f.Length != length {
		t.Fatalf("table %d (%s): field %q Length = %d, want %d", ts.TableID, ts.TableName, name, f.Length, length)
	}
}

func assertOptions(t *testing.T, ts *TableSchema, name string, want []string) {
	t.Helper()
	mustVirtualField(t, ts, name)
	got, ok := ts.FieldOptions[strings.ToLower(name)]
	if !ok {
		t.Fatalf("table %d (%s): FieldOptions[%q] missing", ts.TableID, ts.TableName, strings.ToLower(name))
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("table %d (%s): field %q options = %q, want %q", ts.TableID, ts.TableName, name, got, want)
	}
}

func assertPK(t *testing.T, ts *TableSchema, want []string) {
	t.Helper()
	if !reflect.DeepEqual(ts.PrimaryKey, want) {
		t.Fatalf("table %d (%s): PrimaryKey = %q, want %q", ts.TableID, ts.TableName, ts.PrimaryKey, want)
	}
	for _, name := range want {
		mustVirtualField(t, ts, name)
	}
}

func TestVirtualTableObject(t *testing.T) {
	ts := mustVirtualTable(t, 2000000001, "Object")
	assertOptions(t, ts, "Type", []string{
		"TableData", "Table", "Form", "Report", "Dataport", "Codeunit",
		"XMLport", "MenuSuite", "Page", "Query", "System", "FieldNumber",
		"LimitedUsageTableData", "TablePage", "PageExtension", "TableExtension",
		"DebuggerBreakpoint", "DebuggerCallStack", "DebuggerVariable",
		"DebuggerWatchValue", "DebuggerWatch",
	})
	assertFieldType(t, ts, "Company Name", "Text", 30)
	assertFieldType(t, ts, "ID", "Integer", 0)
	assertFieldType(t, ts, "Name", "Text", 30)
	assertFieldType(t, ts, "Modified", "Boolean", 0)
	assertFieldType(t, ts, "Compiled", "Boolean", 0)
	assertFieldType(t, ts, "BLOB Reference", "BLOB", 0)
	assertFieldType(t, ts, "BLOB Size", "Integer", 0)
	assertFieldType(t, ts, "DBM Table No.", "Integer", 0)
	assertFieldType(t, ts, "Date", "Date", 0)
	assertFieldType(t, ts, "Time", "Time", 0)
	assertFieldType(t, ts, "Version List", "Text", 250)
	assertFieldType(t, ts, "Locked", "Boolean", 0)
	assertFieldType(t, ts, "Locked By", "Text", 50)
	assertFieldType(t, ts, "Caption", "Text", 250)
	assertPK(t, ts, []string{"Type", "Company Name", "ID"})
}

func TestVirtualTableDateAndInteger(t *testing.T) {
	date := mustVirtualTable(t, 2000000007, "Date")
	assertOptions(t, date, "Period Type", []string{"Date", "Week", "Month", "Quarter", "Year"})
	assertFieldType(t, date, "Period Start", "Date", 0)
	assertFieldType(t, date, "Period End", "Date", 0)
	assertFieldType(t, date, "Period No.", "Integer", 0)
	assertFieldType(t, date, "Period Name", "Text", 30)
	assertPK(t, date, []string{"Period Type", "Period Start"})

	integer := mustVirtualTable(t, 2000000026, "Integer")
	f := mustVirtualField(t, integer, "Number")
	if f.ID != 1 || f.BaseType != "Integer" || f.DataType != "Integer" {
		t.Fatalf("Integer.Number = %+v, want ID 1 Integer", f)
	}
	assertPK(t, integer, []string{"Number"})
}

func TestVirtualTableFile(t *testing.T) {
	ts := mustVirtualTable(t, 2000000022, "File")
	assertFieldType(t, ts, "Path", "Text", 250)
	assertFieldType(t, ts, "Is a file", "Boolean", 0)
	assertFieldType(t, ts, "Name", "Text", 250)
	assertFieldType(t, ts, "Size", "Integer", 0)
	assertFieldType(t, ts, "Date", "Date", 0)
	assertFieldType(t, ts, "Time", "Time", 0)
	assertFieldType(t, ts, "Data", "BLOB", 0)
	assertPK(t, ts, []string{"Path"})
}

func TestVirtualTableField(t *testing.T) {
	ts := mustVirtualTable(t, 2000000041, "Field")
	f := mustVirtualField(t, ts, "TableNo")
	if f.ID != 1 || f.BaseType != "Integer" {
		t.Fatalf("Field.TableNo = %+v, want ID 1 Integer", f)
	}
	f = mustVirtualField(t, ts, "No.")
	if f.ID != 2 || f.BaseType != "Integer" {
		t.Fatalf("Field.No. = %+v, want ID 2 Integer", f)
	}
	assertOptions(t, ts, "Type", []string{
		"TableFilter", "RecordID", "OemText", "Date", "Time", "DateFormula",
		"Decimal", "Media", "MediaSet", "Text", "Code", "Binary", "BLOB",
		"Boolean", "Integer", "OemCode", "Option", "BigInteger", "Duration",
		"GUID", "DateTime",
	})
	assertOptions(t, ts, "Class", []string{"Normal", "FlowField", "FlowFilter"})
	assertFieldType(t, ts, "TableName", "Text", 30)
	assertFieldType(t, ts, "Len", "Integer", 0)
	assertFieldType(t, ts, "Enabled", "Boolean", 0)
	assertFieldType(t, ts, "Field Caption", "Text", 250)
	assertFieldType(t, ts, "RelationTableNo", "Integer", 0)
	assertFieldType(t, ts, "RelationFieldNo", "Integer", 0)
	assertFieldType(t, ts, "IsPartOfPrimaryKey", "Boolean", 0)
	assertPK(t, ts, []string{"TableNo", "No."})
}

func TestVirtualTableAllObj(t *testing.T) {
	wantTypeOpts := []string{
		"TableData", "Table", "", "Report", "", "Codeunit", "XMLport",
		"MenuSuite", "Page", "Query", "System", "FieldNumber",
	}

	allObj := mustVirtualTable(t, 2000000038, "AllObj")
	assertOptions(t, allObj, "Object Type", wantTypeOpts)
	assertFieldType(t, allObj, "Object ID", "Integer", 0)
	assertFieldType(t, allObj, "Object Name", "Text", 30)
	assertFieldType(t, allObj, "App Package ID", "GUID", 0)
	assertPK(t, allObj, []string{"Object Type", "Object ID"})

	withCaption := mustVirtualTable(t, 2000000058, "AllObjWithCaption")
	assertOptions(t, withCaption, "Object Type", wantTypeOpts)
	assertFieldType(t, withCaption, "Object ID", "Integer", 0)
	assertFieldType(t, withCaption, "Object Name", "Text", 30)
	assertFieldType(t, withCaption, "Object Caption", "Text", 250)
	assertFieldType(t, withCaption, "Object Subtype", "Text", 30)
	assertFieldType(t, withCaption, "App Package ID", "GUID", 0)
}

func TestVirtualTableKey(t *testing.T) {
	ts := mustVirtualTable(t, 2000000063, "Key")
	assertFieldType(t, ts, "TableNo", "Integer", 0)
	assertFieldType(t, ts, "No.", "Integer", 0)
	assertFieldType(t, ts, "TableName", "Text", 30)
	assertFieldType(t, ts, "Key", "Text", 250)
	assertFieldType(t, ts, "SumIndexFields", "Text", 250)
	assertFieldType(t, ts, "SQLIndex", "Text", 250)
	assertFieldType(t, ts, "Enabled", "Boolean", 0)
	assertFieldType(t, ts, "MaintainSQLIndex", "Boolean", 0)
	assertFieldType(t, ts, "MaintainSIFTIndex", "Boolean", 0)
	assertFieldType(t, ts, "Clustered", "Boolean", 0)
	assertPK(t, ts, []string{"TableNo", "No."})
}

func TestVirtualTableAccessControl(t *testing.T) {
	ts := mustVirtualTable(t, 2000000053, "Access Control")
	assertFieldType(t, ts, "User Security ID", "GUID", 0)
	assertFieldType(t, ts, "Role ID", "Code", 20)
	assertFieldType(t, ts, "Company Name", "Text", 30)
	assertOptions(t, ts, "Scope", []string{"System", "Tenant"})
	assertFieldType(t, ts, "App ID", "GUID", 0)
	assertFieldType(t, ts, "User Name", "Text", 50)
	assertFieldType(t, ts, "Role Name", "Text", 50)
	assertFieldType(t, ts, "App Name", "Text", 250)
}

func TestVirtualTableActiveSession(t *testing.T) {
	ts := mustVirtualTable(t, 2000000110, "Active Session")
	assertFieldType(t, ts, "Server Instance ID", "GUID", 0)
	assertFieldType(t, ts, "Session ID", "Integer", 0)
	assertFieldType(t, ts, "Server Computer Name", "Text", 250)
	assertFieldType(t, ts, "User ID", "Code", 50)
	assertOptions(t, ts, "Client Type", []string{
		"Windows Client", "SharePoint Client", "Web Service", "Client Service",
		"NAS", "Background", "Management Client", "Web Client", "Unknown",
		"Tablet", "Phone", "Desktop",
	})
	assertFieldType(t, ts, "Client Computer Name", "Text", 250)
	assertFieldType(t, ts, "Login Datetime", "DateTime", 0)
	assertFieldType(t, ts, "Database Name", "Text", 250)
	assertFieldType(t, ts, "Session Unique ID", "GUID", 0)
}

func TestVirtualTableUser(t *testing.T) {
	ts := mustVirtualTable(t, 2000000120, "User")
	assertFieldType(t, ts, "User Security ID", "GUID", 0)
	assertFieldType(t, ts, "User Name", "Code", 50)
	assertFieldType(t, ts, "Full Name", "Text", 50)
	assertOptions(t, ts, "State", []string{"Enabled", "Disabled"})
	assertFieldType(t, ts, "Expiry Date", "Date", 0)
	assertFieldType(t, ts, "Change Password", "Boolean", 0)
	assertOptions(t, ts, "License Type", []string{
		"Full User", "Limited User", "Device Only User", "Windows Group",
		"External User", "Application",
	})
	assertPK(t, ts, []string{"User Security ID"})
}

func TestVirtualTableEventSubscription(t *testing.T) {
	ts := mustVirtualTable(t, 2000000140, "Event Subscription")
	assertFieldType(t, ts, "Subscriber Codeunit ID", "Integer", 0)
	assertFieldType(t, ts, "Subscriber Function", "Text", 250)
	assertOptions(t, ts, "Publisher Object Type", []string{
		"Table Data", "Table", "Form", "Report", "Dataport", "Codeunit",
		"XMLport", "MenuSuite", "Page", "Query", "System",
	})
	assertFieldType(t, ts, "Publisher Object ID", "Integer", 0)
	assertFieldType(t, ts, "Publisher Event Function", "Text", 250)
	assertFieldType(t, ts, "Active", "Boolean", 0)
	assertFieldType(t, ts, "Error Information", "Text", 250)
	assertFieldType(t, ts, "Number of Calls", "Integer", 0)
	assertFieldType(t, ts, "Originating App Name", "Text", 250)
	for _, name := range ts.PrimaryKey {
		mustVirtualField(t, ts, name)
	}
	if len(ts.PrimaryKey) == 0 {
		t.Fatal("Event Subscription PrimaryKey is empty")
	}
}

func TestVirtualTablePermission(t *testing.T) {
	ts := mustVirtualTable(t, 2000000005, "Permission")
	assertFieldType(t, ts, "Role ID", "Code", 20)
	assertFieldType(t, ts, "Object ID", "Integer", 0)
	assertFieldType(t, ts, "Object Name", "Text", 30)
	for _, name := range []string{
		"Read Permission", "Insert Permission", "Modify Permission",
		"Delete Permission", "Execute Permission",
	} {
		assertOptions(t, ts, name, []string{"", "Yes", "Indirect"})
	}
}

// TestVirtualTablesConsistency checks the registry-wide invariants: every
// registered table is well formed and its maps agree with each other.
func TestVirtualTablesConsistency(t *testing.T) {
	initVirtualTables()
	if len(virtualTablesByID) < 27 {
		t.Fatalf("registered %d virtual tables, want at least 27", len(virtualTablesByID))
	}
	wantNames := map[int]string{
		2000000001: "Object", 2000000004: "Permission Set", 2000000005: "Permission",
		2000000006: "Company", 2000000007: "Date", 2000000008: "Drive",
		2000000009: "Session", 2000000022: "File", 2000000026: "Integer",
		2000000028: "Table Information", 2000000029: "System Object",
		2000000038: "AllObj", 2000000039: "Printer", 2000000040: "License Information",
		2000000041: "Field", 2000000043: "License Permission", 2000000044: "Permission Range",
		2000000048: "Session Event", 2000000049: "Code Coverage", 2000000053: "Access Control",
		2000000058: "AllObjWithCaption", 2000000063: "Key",
		2000000071: "Object Metadata", 2000000072: "Profile", 2000000110: "Active Session",
		2000000120: "User", 2000000121: "User Property",
		2000000136: "Table Metadata", 2000000138: "Page Metadata",
		2000000140: "Event Subscription",
	}
	for id, name := range wantNames {
		ts := LookupVirtualTable(id)
		if ts == nil {
			t.Errorf("missing virtual table %d (%s)", id, name)
			continue
		}
		if ts.TableName != name {
			t.Errorf("virtual table %d TableName = %q, want %q", id, ts.TableName, name)
		}
	}

	for id, ts := range virtualTablesByID {
		if ts == nil {
			t.Fatalf("virtualTablesByID[%d] is nil", id)
		}
		if ts.ObjectType != "Table" {
			t.Errorf("table %d (%s): ObjectType = %q, want Table", id, ts.TableName, ts.ObjectType)
		}
		if ts.TableID != id {
			t.Errorf("table %d (%s): TableID = %d, want %d", id, ts.TableName, ts.TableID, id)
		}
		if id < virtualTableIDBase {
			t.Errorf("table %d (%s): ID below virtual base", id, ts.TableName)
		}
		if ts.Procs == nil {
			t.Errorf("table %d (%s): Procs is nil", id, ts.TableName)
		}
		if ts.ProcSignatures == nil {
			t.Errorf("table %d (%s): ProcSignatures is nil", id, ts.TableName)
		}
		if len(ts.Fields) == 0 {
			t.Errorf("table %d (%s): no fields", id, ts.TableName)
		}
		if len(ts.Fields) != len(ts.FieldDefs) || len(ts.Fields) != len(ts.FieldsByID) {
			t.Errorf("table %d (%s): map sizes Fields=%d FieldDefs=%d FieldsByID=%d disagree",
				id, ts.TableName, len(ts.Fields), len(ts.FieldDefs), len(ts.FieldsByID))
		}
		for lower, canon := range ts.Fields {
			if lower != strings.ToLower(canon) {
				t.Errorf("table %d (%s): Fields key %q is not lowercase of %q", id, ts.TableName, lower, canon)
			}
			f, ok := ts.FieldDefs[lower]
			if !ok || f == nil {
				t.Errorf("table %d (%s): FieldDefs[%q] missing", id, ts.TableName, lower)
				continue
			}
			if f.Name != canon {
				t.Errorf("table %d (%s): FieldDefs[%q].Name = %q, want %q", id, ts.TableName, lower, f.Name, canon)
			}
			if ts.FieldsByID[f.ID] != f {
				t.Errorf("table %d (%s): FieldsByID[%d] does not point at field %q", id, ts.TableName, f.ID, canon)
			}
			if !f.Enabled || f.FieldClass != "Normal" {
				t.Errorf("table %d (%s): field %q Enabled=%v FieldClass=%q, want true/Normal",
					id, ts.TableName, canon, f.Enabled, f.FieldClass)
			}
			if f.BaseType == "Option" {
				opts, ok := ts.FieldOptions[lower]
				if !ok || len(opts) == 0 {
					t.Errorf("table %d (%s): Option field %q has no FieldOptions entry", id, ts.TableName, canon)
				}
			}
		}
		for lower, f := range ts.FieldDefs {
			if ts.Fields[lower] != f.Name {
				t.Errorf("table %d (%s): FieldDefs[%q] has no matching Fields entry", id, ts.TableName, lower)
			}
		}
		for fid, f := range ts.FieldsByID {
			if f == nil || f.ID != fid {
				t.Errorf("table %d (%s): FieldsByID[%d] = %+v", id, ts.TableName, fid, f)
			}
		}
		for _, pkName := range ts.PrimaryKey {
			if ts.Field(pkName) == nil {
				t.Errorf("table %d (%s): Primary Key field %q not in FieldDefs", id, ts.TableName, pkName)
			}
		}
		for lower := range ts.FieldOptions {
			f := ts.FieldDefs[lower]
			if f == nil {
				t.Errorf("table %d (%s): FieldOptions[%q] for unknown field", id, ts.TableName, lower)
			} else if f.BaseType != "Option" {
				t.Errorf("table %d (%s): FieldOptions[%q] for non-Option field %q (%s)",
					id, ts.TableName, lower, f.Name, f.BaseType)
			}
		}
	}
}

func TestVirtualTableNegative(t *testing.T) {
	for _, id := range []int{18, 0, 2000099999, -1, 1999999999} {
		if got := LookupVirtualTable(id); got != nil {
			t.Errorf("LookupVirtualTable(%d) = %+v, want nil", id, got)
		}
	}
	if IsVirtualTableID(18) {
		t.Error("IsVirtualTableID(18) = true, want false")
	}
	if IsVirtualTableID(0) || IsVirtualTableID(-5) || IsVirtualTableID(1999999999) {
		t.Error("IsVirtualTableID returned true for a non-virtual ID")
	}
	if !IsVirtualTableID(2000000001) {
		t.Error("IsVirtualTableID(2000000001) = false, want true")
	}
	if !IsVirtualTableID(2000000000) {
		t.Error("IsVirtualTableID(2000000000) = false, want true")
	}
}

func TestLookupVirtualTableConcurrent(t *testing.T) {
	known := []int{2000000001, 2000000007, 2000000026, 2000000041, 2000000058, 2000000140}
	unknown := []int{18, 0, 2000099999}
	var wg sync.WaitGroup
	errs := make(chan string, 64)
	for g := 0; g < 32; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				for _, id := range known {
					ts := LookupVirtualTable(id)
					if ts == nil {
						errs <- "nil schema for known virtual table"
						return
					}
					// Read-only traversal of the shared maps.
					for lower, canon := range ts.Fields {
						if ts.FieldDefs[lower] == nil || ts.FieldDefs[lower].Name != canon {
							errs <- "inconsistent field maps under concurrency"
							return
						}
					}
					_ = ts.PrimaryKeyFields()
					_ = IsVirtualTableID(id)
				}
				for _, id := range unknown {
					if LookupVirtualTable(id) != nil {
						errs <- "non-nil schema for unknown ID"
						return
					}
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for msg := range errs {
		t.Fatal(msg)
	}
}
