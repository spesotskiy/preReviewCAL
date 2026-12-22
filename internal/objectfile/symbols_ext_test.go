package objectfile

import (
	"reflect"
	"strings"
	"testing"
)

const symbolsExtTableFixture = `OBJECT Table 50900 Symbol Table
{
  OBJECT-PROPERTIES
  {
    Date=01.01.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  FIELDS
  {
    { 1 ; ; No. ; Code20 }
    { 2 ; ; Status ; Option ; OptionString=Open, Released ,Closed }
    { 3 ; ; Customer Type ; Option ; OptionString="Walk-In,Cash",Account }
    { 4 ; ; Ref ; Code10 ; TableRelation=50901 }
    { 5 ; ; Other ; Integer ; OnValidate=VAR
                                 LocalRec@1000 : Record 50902;
                               BEGIN
                                 LocalRec.TESTFIELD("No.");
                               END; }
  }
  KEYS
  {
    { ;No.,Status ;Clustered=Yes }
    { ;Ref ;Enabled=No;MaintainSQLIndex=No }
    { ;Other ;Enabled=Yes;MaintainSQLIndex=No;Clustered=No }
  }
  CODE
  {
    VAR
      GlobalRec@1000 : Record 50903;
      GlobalText@1001 : Text[20];

    [Integration]
    LOCAL PROCEDURE OnAfterUpdate@10(VAR Handled@1000 : Boolean;CodeVal@1001 : Code[20];Count@1002 : Integer);
    BEGIN
    END;

    [Business(Scope='Instance')]
    PROCEDURE OnBigSale@11(Data@1000 : Record 50904);
    BEGIN
    END;

    [EventSubscriber(Table,50905,OnAfterInsertEvent,ElementX,false,false)]
    LOCAL PROCEDURE HandleInsert@12(Rec@1000 : Record 50906);
    BEGIN
    END;

    [EventSubscriber(Codeunit,50907,OnRun)]
    LOCAL PROCEDURE HandleRun@13();
    BEGIN
    END;

    PROCEDURE PublicProc@1(VAR X@1000 : Integer;Y@1001 : Code[20]) Result@1002 : Text[50];
    VAR
      LocalRec2@1003 : Record 50908;
    BEGIN
    END;

    PROCEDURE UnnamedReturn@2() : Integer;
    BEGIN
    END;

    LOCAL PROCEDURE Hidden@3();
    BEGIN
    END;

    BEGIN
    END.
  }
}
`

func TestExtractObjectSymbolsNil(t *testing.T) {
	if got := ExtractObjectSymbols(nil); got != nil {
		t.Fatalf("ExtractObjectSymbols(nil) = %#v, want nil", got)
	}
	var syms *ObjectSymbols
	if got := syms.FieldOptionValues("Any"); got != nil {
		t.Fatalf("nil FieldOptionValues = %v, want nil", got)
	}
}

func TestExtractObjectSymbolsTable(t *testing.T) {
	obj, err := Parse([]byte(symbolsExtTableFixture))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	syms := ExtractObjectSymbols(obj)
	if syms == nil {
		t.Fatal("ExtractObjectSymbols returned nil")
	}
	if syms.ObjectType != "Table" || syms.ObjectID != 50900 || syms.ObjectName != "Symbol Table" {
		t.Fatalf("identity = %q %d %q", syms.ObjectType, syms.ObjectID, syms.ObjectName)
	}
	if syms.SourceTable != 50900 {
		t.Fatalf("SourceTable = %d, want 50900", syms.SourceTable)
	}
	if syms.Schema == nil || !syms.Schema.HasField("No.") {
		t.Fatalf("Schema missing fields: %#v", syms.Schema)
	}

	// OptionString extraction.
	if got := syms.FieldOptionValues("STATUS"); !reflect.DeepEqual(got, []string{"Open", "Released", "Closed"}) {
		t.Fatalf("FieldOptionValues(STATUS) = %#v", got)
	}
	if got := syms.FieldOptions["status"]; !reflect.DeepEqual(got, []string{"Open", "Released", "Closed"}) {
		t.Fatalf("FieldOptions[status] = %#v", got)
	}
	if got := syms.FieldOptionValues("Customer Type"); !reflect.DeepEqual(got, []string{"Walk-In,Cash", "Account"}) {
		t.Fatalf("FieldOptionValues(Customer Type) = %#v", got)
	}
	// Returned slice must be a copy.
	got := syms.FieldOptionValues("Status")
	got[0] = "MUTATED"
	if again := syms.FieldOptionValues("Status"); again[0] != "Open" {
		t.Fatalf("FieldOptionValues leaked internal slice: %#v", again)
	}
	if got := syms.FieldOptionValues("No."); got != nil {
		t.Fatalf("FieldOptionValues(No.) = %#v, want nil", got)
	}

	// KEYS: primary + secondary + Enabled/MaintainSQLIndex/Clustered.
	wantKeys := []TableKeyInfo{
		{Fields: []string{"No.", "Status"}, Enabled: true, Clustered: true, MaintainSQLIndex: true, Primary: true},
		{Fields: []string{"Ref"}, Enabled: false, Clustered: false, MaintainSQLIndex: false, Primary: false},
		{Fields: []string{"Other"}, Enabled: true, Clustered: false, MaintainSQLIndex: false, Primary: false},
	}
	if !reflect.DeepEqual(syms.Keys, wantKeys) {
		t.Fatalf("Keys = %#v\nwant %#v", syms.Keys, wantKeys)
	}

	// PublicProcs: non-local, excluding LOCAL and EVENT declarations.
	var pubNames []string
	var publicProc *ProcSignature
	for i := range syms.PublicProcs {
		pubNames = append(pubNames, syms.PublicProcs[i].Name)
		if syms.PublicProcs[i].Name == "PublicProc" {
			publicProc = &syms.PublicProcs[i]
		}
	}
	if !reflect.DeepEqual(pubNames, []string{"OnBigSale", "PublicProc", "UnnamedReturn"}) {
		t.Fatalf("PublicProcs names = %#v", pubNames)
	}
	if publicProc == nil {
		t.Fatal("PublicProc missing from PublicProcs")
	}
	if publicProc.IsLocal {
		t.Fatal("PublicProc marked local")
	}
	if publicProc.ReturnType != "Text[50]" {
		t.Fatalf("PublicProc ReturnType = %q, want Text[50]", publicProc.ReturnType)
	}
	wantParams := []ParamSignature{
		{Name: "X", TypeText: "Integer", BaseType: "Integer", MaxLen: 0, IsVar: true},
		{Name: "Y", TypeText: "Code[20]", BaseType: "Code", MaxLen: 20, IsVar: false},
	}
	if !reflect.DeepEqual(publicProc.Params, wantParams) {
		t.Fatalf("PublicProc Params = %#v\nwant %#v", publicProc.Params, wantParams)
	}
	procRaw := obj.Raw[publicProc.Start:publicProc.End]
	if !strings.Contains(procRaw, "PROCEDURE PublicProc@1") {
		t.Fatalf("PublicProc span does not cover procedure: %q", procRaw)
	}
	if wantLine := lineOfSubstring(obj.Raw, "PROCEDURE PublicProc@1"); publicProc.Line != wantLine {
		t.Fatalf("PublicProc Line = %d, want %d", publicProc.Line, wantLine)
	}
	for _, p := range syms.PublicProcs {
		if p.Name == "UnnamedReturn" && p.ReturnType != "Integer" {
			t.Fatalf("UnnamedReturn ReturnType = %q, want Integer", p.ReturnType)
		}
		if p.Name == "Hidden" || p.Name == "OnAfterUpdate" || p.Name == "HandleInsert" {
			t.Fatalf("unexpected local/event proc %q in PublicProcs", p.Name)
		}
	}

	// Event publishers: both LOCAL and public.
	if len(syms.EventPublishers) != 2 {
		t.Fatalf("EventPublishers = %#v, want 2", syms.EventPublishers)
	}
	pubInt := syms.EventPublishers[0]
	if pubInt.Name != "OnAfterUpdate" || pubInt.Kind != "Integration" || !pubInt.IsLocal {
		t.Fatalf("publisher[0] = %#v", pubInt)
	}
	if len(pubInt.Params) != 3 || !pubInt.Params[0].IsVar || pubInt.Params[0].BaseType != "Boolean" ||
		pubInt.Params[1].BaseType != "Code" || pubInt.Params[1].MaxLen != 20 ||
		pubInt.Params[2].BaseType != "Integer" {
		t.Fatalf("publisher[0] Params = %#v", pubInt.Params)
	}
	if wantLine := lineOfSubstring(obj.Raw, "LOCAL PROCEDURE OnAfterUpdate@10"); pubInt.Line != wantLine {
		t.Fatalf("publisher[0] Line = %d, want %d", pubInt.Line, wantLine)
	}
	pubBiz := syms.EventPublishers[1]
	if pubBiz.Name != "OnBigSale" || pubBiz.Kind != "Business" || pubBiz.IsLocal {
		t.Fatalf("publisher[1] = %#v", pubBiz)
	}
	if len(pubBiz.Params) != 1 || pubBiz.Params[0].BaseType != "Record" {
		t.Fatalf("publisher[1] Params = %#v", pubBiz.Params)
	}

	// Event subscribers.
	if len(syms.EventSubscribers) != 2 {
		t.Fatalf("EventSubscribers = %#v, want 2", syms.EventSubscribers)
	}
	sub := syms.EventSubscribers[0]
	if sub.Name != "HandleInsert" || sub.TargetType != "Table" || sub.TargetID != "50905" ||
		sub.TargetEvent != "OnAfterInsertEvent" || sub.TargetElement != "ElementX" {
		t.Fatalf("subscriber[0] = %#v", sub)
	}
	if len(sub.Params) != 1 || sub.Params[0].BaseType != "Record" {
		t.Fatalf("subscriber[0] Params = %#v", sub.Params)
	}
	if wantLine := lineOfSubstring(obj.Raw, "LOCAL PROCEDURE HandleInsert@12"); sub.Line != wantLine {
		t.Fatalf("subscriber[0] Line = %d, want %d", sub.Line, wantLine)
	}
	sub2 := syms.EventSubscribers[1]
	if sub2.Name != "HandleRun" || sub2.TargetType != "Codeunit" || sub2.TargetID != "50907" ||
		sub2.TargetEvent != "OnRun" || sub2.TargetElement != "" || len(sub2.Params) != 0 {
		t.Fatalf("subscriber[1] = %#v", sub2)
	}

	// ReferencedTables: SourceTable + TableRelation + Record vars/params.
	wantRefs := []int{50900, 50901, 50902, 50903, 50904, 50906, 50908}
	if !reflect.DeepEqual(syms.ReferencedTables, wantRefs) {
		t.Fatalf("ReferencedTables = %#v, want %#v", syms.ReferencedTables, wantRefs)
	}
}

func lineOfSubstring(raw, sub string) int {
	idx := strings.Index(raw, sub)
	if idx < 0 {
		return 0
	}
	return 1 + strings.Count(raw[:idx], "\n")
}

func TestOptionStringPreservesOrdinals(t *testing.T) {
	want := []string{"", "Open", "", "Paid, closed", ""}
	if got := parseOptionString(` ,Open,,"Paid, closed",`); !reflect.DeepEqual(got, want) {
		t.Fatalf("option values = %#v, want %#v", got, want)
	}
}
