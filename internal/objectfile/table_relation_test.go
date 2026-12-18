package objectfile

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"prereviewcal/internal/config"
)

func TestParseTableRelation(t *testing.T) {
	cases := []struct {
		name        string
		raw         string
		valid       bool
		conditional bool
		tableID     int
		tableName   string
		fieldName   string
	}{
		{name: "numeric id", raw: "27", valid: true, tableID: 27},
		{name: "numeric id quoted field", raw: `27."No."`, valid: true, tableID: 27, fieldName: "No."},
		{name: "numeric id bare field", raw: "27.Code", valid: true, tableID: 27, fieldName: "Code"},
		{name: "named table", raw: "Customer", valid: true, tableName: "Customer"},
		{name: "quoted named table", raw: `"Sales Header"`, valid: true, tableName: "Sales Header"},
		{name: "named explicit field", raw: `"Customer"."No."`, valid: true, tableName: "Customer", fieldName: "No."},
		{name: "named bare field", raw: `"Dimension Value".Code`, valid: true, tableName: "Dimension Value", fieldName: "Code"},
		{name: "unquoted slash name", raw: "Country/Region", valid: true, tableName: "Country/Region"},
		{name: "escaped quote", raw: `"A""B"."C""D"`, valid: true, tableName: `A"B`, fieldName: `C"D`},
		{name: "whitespace and newline", raw: "  \"Customer\"\n  .\r\n  \"No.\"  ", valid: true, tableName: "Customer", fieldName: "No."},
		{name: "conditional if else", raw: "IF (Type=CONST(Item)) Item ELSE Customer", conditional: true},
		{name: "conditional lowercase", raw: "if (Type=CONST(1)) Item else Customer", conditional: true},
		{name: "where filter", raw: "Customer WHERE (Blocked=CONST(false))", conditional: true},
		{name: "explicit field with where", raw: `Customer."No." WHERE (No.=FIELD(No.))`, conditional: true},
		{name: "comma multiple targets", raw: "Customer, Item"},
		{name: "empty", raw: "   "},
		{name: "empty quoted", raw: `""`},
		{name: "unterminated quote", raw: `"Customer`},
		{name: "missing field after dot", raw: "Customer."},
		{name: "extra dotted segment", raw: "Customer.No.Extra"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rel := ParseTableRelation(tc.raw)
			if strings.TrimSpace(tc.raw) != rel.Raw {
				t.Errorf("Raw = %q, want trimmed %q", rel.Raw, strings.TrimSpace(tc.raw))
			}
			if rel.Valid != tc.valid {
				t.Errorf("Valid = %v, want %v (%+v)", rel.Valid, tc.valid, rel)
			}
			if rel.Conditional != tc.conditional {
				t.Errorf("Conditional = %v, want %v (%+v)", rel.Conditional, tc.conditional, rel)
			}
			if rel.TargetTableID != tc.tableID {
				t.Errorf("TargetTableID = %d, want %d", rel.TargetTableID, tc.tableID)
			}
			if rel.TargetTableName != tc.tableName {
				t.Errorf("TargetTableName = %q, want %q", rel.TargetTableName, tc.tableName)
			}
			if rel.TargetFieldName != tc.fieldName {
				t.Errorf("TargetFieldName = %q, want %q", rel.TargetFieldName, tc.fieldName)
			}
		})
	}
}

func TestParseTableFieldsTableRelationMetadata(t *testing.T) {
	src := `OBJECT Table 50100 Relation Source
{
  FIELDS
  {
    { 1   ;   ;Numeric Ref         ;Code10         ;TableRelation=50101 }
    { 2   ;   ;Named Ref           ;Code10         ;CaptionML=ENU=Named;
                                                   TableRelation="Customer"."No." }
    { 3   ;   ;Trigger Text        ;Code10         ;OnValidate=BEGIN
                                                     // TableRelation=59999 inside trigger
                                                     MESSAGE('TableRelation=59999');
                                                   END; }
    { 4   ;No ;Disabled Ref        ;Code10         ;TableRelation=Customer }
    { 5   ;   ;Conditional Ref     ;Code10         ;TableRelation=IF (Type=CONST(1)) A ELSE B }
    { 6   ;   ;Duplicate Relation  ;Code10         ;TableRelation=50101;TableRelation=50101 }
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
	if len(obj.TableFields) != 6 {
		t.Fatalf("got %d fields, want 6", len(obj.TableFields))
	}
	lineOf := func(needle string) int {
		idx := strings.Index(src, needle)
		if idx < 0 {
			t.Fatalf("needle %q not found", needle)
		}
		return strings.Count(src[:idx], "\n") + 1
	}

	f0 := obj.TableFields[0]
	if f0.TableRelation == nil || !f0.TableRelation.Valid || f0.TableRelation.TargetTableID != 50101 {
		t.Fatalf("field 1 relation = %+v", f0.TableRelation)
	}
	if got := obj.LineOfOffset(f0.TableRelation.Offset); got != lineOf("TableRelation=50101 }") {
		t.Errorf("field 1 relation line = %d, want %d", got, lineOf("TableRelation=50101 }"))
	}

	f1 := obj.TableFields[1]
	if f1.TableRelation == nil || !f1.TableRelation.Valid || f1.TableRelation.TargetTableName != "Customer" || f1.TableRelation.TargetFieldName != "No." {
		t.Fatalf("field 2 relation = %+v", f1.TableRelation)
	}
	if got := obj.LineOfOffset(f1.TableRelation.Offset); got != lineOf(`TableRelation="Customer"."No."`) {
		t.Errorf("field 2 relation line = %d, want %d", got, lineOf(`TableRelation="Customer"."No."`))
	}
	if f1.FieldClass != "Normal" {
		t.Errorf("field 2 FieldClass = %q", f1.FieldClass)
	}

	if obj.TableFields[2].TableRelation != nil {
		t.Errorf("TableRelation text inside OnValidate trigger must be ignored: %+v", obj.TableFields[2].TableRelation)
	}
	f3 := obj.TableFields[3]
	if f3.Enabled || f3.TableRelation == nil || !f3.TableRelation.Valid {
		t.Errorf("disabled field metadata = %+v relation=%+v", f3, f3.TableRelation)
	}
	f4 := obj.TableFields[4]
	if f4.TableRelation == nil || f4.TableRelation.Valid || !f4.TableRelation.Conditional {
		t.Errorf("conditional relation metadata = %+v", f4.TableRelation)
	}
	f5 := obj.TableFields[5]
	if f5.TableRelation == nil || f5.TableRelation.Valid {
		t.Errorf("duplicate TableRelation must be invalid/ambiguous, got %+v", f5.TableRelation)
	}
}

func relationTestTableObject(id int, name string) string {
	return fmt.Sprintf("OBJECT Table %d %s\n{\n  FIELDS\n  {\n    { 1 ; ;Code ;Code20 }\n  }\n}\n", id, name)
}

func TestWorkspaceTableNameIndexIsReadOnlyAndDetectsAmbiguity(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Default()
	write := func(filename string, id int, name string) {
		if err := os.WriteFile(filepath.Join(dir, filename), []byte(relationTestTableObject(id, name)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("t50101 - Named Target.txt", 50101, "Named Target")
	write("t50102 - Duplicate Name.txt", 50102, "Duplicate Name")
	write("t50103 - Duplicate Name.txt", 50103, "Duplicate Name")
	write("c50104 - Named Target.txt", 50104, "Named Target")
	write("t50108 - Mixed Name.txt", 50108, "Mixed Name")

	idx := NewWorkspaceIndex(dir, cfg.FileNaming)
	if len(idx.loaded) != 0 {
		t.Fatalf("fresh index unexpectedly loaded %d entries", len(idx.loaded))
	}
	names := idx.tableNameIndex()
	if len(idx.loaded) != 0 {
		t.Fatalf("TableNameIndex must not load object files, loaded=%d", len(idx.loaded))
	}
	if names["named target"] != 50101 {
		t.Errorf("named target = %d, want 50101 (map=%v)", names["named target"], names)
	}
	if _, ok := names["duplicate name"]; ok {
		t.Errorf("ambiguous table name must be omitted, map=%v", names)
	}
	if id, ok := names["country/region"]; ok || id != 0 {
		t.Errorf("unexpected non-table/other mapping: %d", id)
	}

	// A loaded schema contributes its exact object name (including characters
	// that a standard filename would sanitize), but a name shared by two
	// different table IDs stays unresolvable.
	slashObj, err := Parse([]byte(relationTestTableObject(50106, "Country/Region")))
	if err != nil {
		t.Fatal(err)
	}
	idx.RegisterObject(slashObj)
	loadedMixed, err := Parse([]byte(relationTestTableObject(50109, "Mixed Name")))
	if err != nil {
		t.Fatal(err)
	}
	idx.RegisterObject(loadedMixed)

	names = idx.tableNameIndex()
	if names["country/region"] != 50106 {
		t.Errorf("country/region = %d, want 50106 (map=%v)", names["country/region"], names)
	}
	if _, ok := names["mixed name"]; ok {
		t.Errorf("loaded+indexed same-name tables must be ambiguous, map=%v", names)
	}

	// LookupTable loads lazily and returns the schema for the filename index.
	loaded := idx.LookupTable(50101)
	if loaded == nil || !loaded.HasField("Code") {
		t.Fatalf("LookupTable(50101) = %+v", loaded)
	}
}
