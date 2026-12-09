package objectfile

import (
	"os"
	"path/filepath"
	"testing"

	"prereviewcal/internal/config"
)

// Task 1.3: WorkspaceIndex must index not only table fields but also public
// procedures of tables AND other objects.
func TestWorkspaceIndexObjectProcedures(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Default()

	tableSrc := `OBJECT Table 32 Item Ledger Entry
{
  FIELDS
  {
    { 1   ;   ;Entry No.           ;Integer        }
    { 2   ;   ;Item No.            ;Code20         }
  }
  CODE
  {
    PROCEDURE SetUseADO@100(UseADO@1000 : Boolean);
    BEGIN
    END;

    LOCAL PROCEDURE HiddenHelper@101();
    BEGIN
    END;

    BEGIN
    END.
  }
}
`
	cuSrc := `OBJECT Codeunit 50050 Schema Helper
{
  CODE
  {
    PROCEDURE DoWork@1(X@1000 : Integer);
    BEGIN
    END;

    LOCAL PROCEDURE Private@2();
    BEGIN
    END;

    BEGIN
    END.
  }
}
`
	if err := os.WriteFile(filepath.Join(dir, "t32 - Item Ledger Entry.txt"), []byte(tableSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "c50050 - Schema Helper.txt"), []byte(cuSrc), 0o644); err != nil {
		t.Fatal(err)
	}

	idx := NewWorkspaceIndex(dir, cfg.FileNaming)

	ts := idx.LookupTable(32)
	if ts == nil {
		t.Fatal("LookupTable(32) = nil")
	}
	if !ts.HasField("item no.") {
		t.Errorf("expected field 'Item No.' indexed")
	}
	if !ts.HasProc("SetUseADO") {
		t.Errorf("expected public table procedure 'SetUseADO' indexed")
	}
	if ts.HasProc("HiddenHelper") {
		t.Errorf("LOCAL procedure must not be indexed as public")
	}

	// "Record" base type maps to the Table schema.
	if ts2 := idx.LookupObject("Record", 32); ts2 != ts {
		t.Errorf("LookupObject(Record,32) must resolve to the Table 32 schema")
	}

	cu := idx.LookupObject("Codeunit", 50050)
	if cu == nil {
		t.Fatal("LookupObject(Codeunit,50050) = nil (non-table files must be indexed too)")
	}
	if !cu.HasProc("DoWork") {
		t.Errorf("expected public codeunit procedure 'DoWork' indexed")
	}
	if cu.HasProc("Private") {
		t.Errorf("LOCAL codeunit procedure must not be indexed")
	}

	// RegisterTable still guards against non-table objects.
	idx2 := NewWorkspaceIndex("", cfg.FileNaming)
	idx2.RegisterTable(&ObjectFile{ObjectType: "Codeunit", ObjectID: 1})
	if idx2.LookupTable(1) != nil {
		t.Errorf("RegisterTable must ignore non-Table objects")
	}
}

func TestTableFieldMetadataAndPrimaryKey(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Default()

	tableSrc := `OBJECT Table 50100 Rich Schema
{
  FIELDS
  {
    { 1   ;   ;Document Type       ;Option         ;OptionString=Quote,Order,Invoice }
    { 2   ;   ;No.                 ;Code20         ;CaptionML=[ENU=No.;RUS=№] }
    { 3   ;   ;Description         ;Text100        ;OnValidate=BEGIN
                                                                 // FieldClass=FlowField inside trigger must be ignored
                                                               END; }
    { 4   ;No ;Disabled Legacy     ;Text50         }
    { 10  ;   ;Amount (LCY)        ;Decimal        ;FieldClass=FlowField;
                                                    CalcFormula=Sum("Sales Line".Amount WHERE ("Document No."=FIELD(No.))) }
    { 11  ;   ;Date Filter         ;Date           ;FieldClass=FlowFilter }
    { 12  ;   ;Picture             ;BLOB           }
    { 13  ;   ;Notes               ;Text           }
  }
  KEYS
  {
    {    ;Document Type,No.                        ;Clustered=Yes }
    {    ;Description                              }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`
	if err := os.WriteFile(filepath.Join(dir, "t50100 - Rich Schema.txt"), []byte(tableSrc), 0o644); err != nil {
		t.Fatal(err)
	}

	idx := NewWorkspaceIndex(dir, cfg.FileNaming)
	ts := idx.LookupTable(50100)
	if ts == nil {
		t.Fatal("LookupTable(50100) = nil")
	}

	// Verify field metadata by name and by ID.
	no := ts.Field("No.")
	if no == nil || no.ID != 2 || no.BaseType != "Code" || no.Length != 20 || no.FieldClass != "Normal" || !no.Enabled {
		t.Fatalf("unexpected No. field: %+v", no)
	}
	desc := ts.FieldByID(3)
	if desc == nil || desc.BaseType != "Text" || desc.Length != 100 || desc.FieldClass != "Normal" || !desc.Enabled {
		t.Fatalf("unexpected Description field (trigger FieldClass must not leak): %+v", desc)
	}
	dis := ts.FieldByID(4)
	if dis == nil || dis.Enabled || dis.Length != 50 {
		t.Fatalf("expected disabled field with length 50, got %+v", dis)
	}
	ff := ts.Field("Amount (LCY)")
	if ff == nil || ff.BaseType != "Decimal" || ff.FieldClass != "FlowField" {
		t.Fatalf("unexpected FlowField: %+v", ff)
	}
	fl := ts.Field("Date Filter")
	if fl == nil || fl.BaseType != "Date" || fl.FieldClass != "FlowFilter" {
		t.Fatalf("unexpected FlowFilter: %+v", fl)
	}
	blob := ts.Field("Picture")
	if blob == nil || blob.BaseType != "BLOB" || blob.Length != 0 || blob.FieldClass != "Normal" {
		t.Fatalf("unexpected BLOB: %+v", blob)
	}
	notes := ts.Field("Notes")
	if notes == nil || notes.BaseType != "Text" || notes.Length != 0 {
		t.Fatalf("unexpected unlimited Text: %+v", notes)
	}

	// Verify PrimaryKey resolution.
	pk := ts.PrimaryKeyFields()
	if len(pk) != 2 || pk[0].Name != "Document Type" || pk[0].BaseType != "Option" || pk[1].Name != "No." || pk[1].BaseType != "Code" || pk[1].Length != 20 {
		t.Fatalf("unexpected PrimaryKeyFields: %+v", pk)
	}
}

func TestParseFieldDataType(t *testing.T) {
	cases := []struct {
		in       string
		wantBase string
		wantLen  int
	}{
		{"Code20", "Code", 20},
		{"Code[10]", "Code", 10},
		{"Text250", "Text", 250},
		{"Text[50]", "Text", 50},
		{"Text", "Text", 0},
		{"BLOB", "BLOB", 0},
		{"Decimal", "Decimal", 0},
		{"Integer", "Integer", 0},
		{"Option", "Option", 0},
		{"DateFormula", "DateFormula", 0},
	}
	for _, tc := range cases {
		b, l := ParseFieldDataType(tc.in)
		if b != tc.wantBase || l != tc.wantLen {
			t.Errorf("ParseFieldDataType(%q) = (%q, %d), want (%q, %d)", tc.in, b, l, tc.wantBase, tc.wantLen)
		}
	}
}
