package rules

import (
	"fmt"
	"strings"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/objectfile"
	"prereviewcal/internal/semantic"
)

type mdCall struct {
	ownerType string
	ownerID   int
	kind      string
	name      string
}

const mdCustomerSrc = "OBJECT Table 50101 Customer\n" +
	"{\n" +
	"  FIELDS\n" +
	"  {\n" +
	"    { 1   ;   ;No.                 ;Code20         }\n" +
	"    { 2   ;   ;Name                ;Text50         }\n" +
	"    { 3   ;   ;City                ;Text50         }\n" +
	"    { 4   ;   ;Country/Region Code ;Code10         }\n" +
	"  }\n" +
	"  KEYS\n" +
	"  {\n" +
	"    {    ;No.                                       ;Clustered=Yes }\n" +
	"  }\n" +
	"  CODE\n" +
	"  {\n" +
	"    BEGIN\n" +
	"    END.\n" +
	"  }\n" +
	"}\n"

const mdVendorSrc = "OBJECT Table 50102 Vendor\n" +
	"{\n" +
	"  FIELDS\n" +
	"  {\n" +
	"    { 1   ;   ;No.                 ;Code20         }\n" +
	"    { 2   ;   ;Name                ;Text50         }\n" +
	"    { 3   ;   ;City                ;Text50         }\n" +
	"  }\n" +
	"  KEYS\n" +
	"  {\n" +
	"    {    ;No.                                       ;Clustered=Yes }\n" +
	"  }\n" +
	"  CODE\n" +
	"  {\n" +
	"    BEGIN\n" +
	"    END.\n" +
	"  }\n" +
	"}\n"

const mdItemLedgerEntrySrc = "OBJECT Table 50103 Item Ledger Entry\n" +
	"{\n" +
	"  FIELDS\n" +
	"  {\n" +
	"    { 1   ;   ;Entry No.           ;Integer        }\n" +
	"    { 2   ;   ;Document No.        ;Code20         }\n" +
	"    { 3   ;   ;Quantity            ;Decimal        }\n" +
	"  }\n" +
	"  KEYS\n" +
	"  {\n" +
	"    {    ;Entry No.                                  ;Clustered=Yes }\n" +
	"  }\n" +
	"  CODE\n" +
	"  {\n" +
	"    BEGIN\n" +
	"    END.\n" +
	"  }\n" +
	"}\n"

const mdSalesPostSrc = "OBJECT Codeunit 50010 Sales Post\n" +
	"{\n" +
	"  CODE\n" +
	"  {\n" +
	"    [Integration]\n" +
	"    PROCEDURE OnBeforePost@1();\n" +
	"    BEGIN\n" +
	"    END;\n" +
	"\n" +
	"    [Integration]\n" +
	"    PROCEDURE OnAfterPost@2();\n" +
	"    BEGIN\n" +
	"    END;\n" +
	"    BEGIN\n" +
	"    END.\n" +
	"  }\n" +
	"}\n"

const mdOtherPostSrc = "OBJECT Codeunit 50011 Other Post\n" +
	"{\n" +
	"  CODE\n" +
	"  {\n" +
	"    [Integration]\n" +
	"    PROCEDURE OnBeforePost@1();\n" +
	"    BEGIN\n" +
	"    END;\n" +
	"    BEGIN\n" +
	"    END.\n" +
	"  }\n" +
	"}\n"

func mdParse(t *testing.T, src string) *objectfile.ObjectFile {
	t.Helper()
	obj, err := objectfile.Parse([]byte(src))
	if err != nil {
		t.Fatalf("objectfile.Parse: %v", err)
	}
	return obj
}

func mdWorkspace(t *testing.T) *objectfile.WorkspaceIndex {
	t.Helper()
	ws := objectfile.NewWorkspaceIndex("", config.Default().FileNaming)
	for _, src := range []string{mdCustomerSrc, mdVendorSrc, mdItemLedgerEntrySrc, mdSalesPostSrc, mdOtherPostSrc} {
		ws.RegisterObject(mdParse(t, src))
	}
	return ws
}

func mdTableSrc(id int, name, fields string) string {
	return fmt.Sprintf("OBJECT Table %d %s\n{\n  FIELDS\n  {\n%s\n  }\n  KEYS\n  {\n  }\n  CODE\n  {\n    BEGIN\n    END.\n  }\n}\n",
		id, name, fields)
}

func mdCodeunitSrc(id int, name, code string) string {
	return fmt.Sprintf("OBJECT Codeunit %d %s\n{\n  CODE\n  {\n%s    BEGIN\n    END.\n  }\n}\n", id, name, code)
}

func mdCollect(obj *objectfile.ObjectFile, ws *objectfile.WorkspaceIndex) (bool, []mdCall) {
	var calls []mdCall
	matched := ReferencesMetadata(obj, ws, func(ownerType string, ownerID int, kind, name string) bool {
		calls = append(calls, mdCall{ownerType: ownerType, ownerID: ownerID, kind: kind, name: name})
		return false
	})
	return matched, calls
}

func mdReferences(obj *objectfile.ObjectFile, ws *objectfile.WorkspaceIndex, want mdCall) (bool, []mdCall) {
	var calls []mdCall
	matched := ReferencesMetadata(obj, ws, func(ownerType string, ownerID int, kind, name string) bool {
		calls = append(calls, mdCall{ownerType: ownerType, ownerID: ownerID, kind: kind, name: name})
		return ownerType == want.ownerType && ownerID == want.ownerID && kind == want.kind && strings.EqualFold(name, want.name)
	})
	return matched, calls
}

func mdAssertCalls(t *testing.T, got []mdCall, want ...mdCall) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("match calls = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("call %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

// TestRecordArgumentOwnersFieldNo maps the bare field argument of FIELDNO to
// the table of its Record receiver, and leaves a non-Record receiver unmapped.
func TestRecordArgumentOwnersFieldNo(t *testing.T) {
	ws := mdWorkspace(t)
	const src = "OBJECT Codeunit 50030 FieldNo Probe\n" +
		"{\n" +
		"  CODE\n" +
		"  {\n" +
		"    PROCEDURE Check@1();\n" +
		"    VAR\n" +
		"      Cust@1000 : Record 50101;\n" +
		"      Vend@1001 : Record 50102;\n" +
		"      Helper@1002 : Codeunit 50010;\n" +
		"    BEGIN\n" +
		"      Cust.FIELDNO(Name);\n" +
		"      Vend.FIELDNO(\"Name\");\n" +
		"      Helper.FIELDNO(Name);\n" +
		"    END;\n\n" +
		"    BEGIN\n" +
		"    END.\n" +
		"  }\n" +
		"}\n"
	owners := RecordArgumentOwners(semantic.Bind(mdParse(t, src), ws))
	cust := strings.Index(src, "Cust.FIELDNO(Name)") + len("Cust.FIELDNO(")
	vend := strings.Index(src, `Vend.FIELDNO("Name")`) + len("Vend.FIELDNO(")
	helper := strings.Index(src, "Helper.FIELDNO(Name)") + len("Helper.FIELDNO(")
	if owners[cust] != 50101 || owners[vend] != 50102 {
		t.Fatalf("FIELDNO owners = %v, want %d at %d and %d at %d", owners, 50101, cust, 50102, vend)
	}
	if _, ok := owners[helper]; ok {
		t.Fatalf("non-Record FIELDNO argument mapped to %d", owners[helper])
	}
}

func TestReferencesMetadataEventSubscribers(t *testing.T) {
	ws := mdWorkspace(t)
	cases := []struct {
		name      string
		code      string
		wantMatch mdCall
		wantCalls []mdCall
	}{
		{
			name: "publisher event full key",
			code: "    [EventSubscriber(Codeunit,50010,OnBeforePost)]\n" +
				"    LOCAL PROCEDURE Sub@1();\n    BEGIN\n    END;\n",
			wantMatch: mdCall{"Codeunit", 50010, "event", "OnBeforePost"},
			wantCalls: []mdCall{{"Codeunit", 50010, "event", "OnBeforePost"}},
		},
		{
			name: "publisher event case insensitive",
			code: "    [EventSubscriber(codeunit,50010,onbeforepost)]\n" +
				"    LOCAL PROCEDURE Sub@1();\n    BEGIN\n    END;\n",
			wantMatch: mdCall{"Codeunit", 50010, "event", "ONBEFOREPOST"},
			wantCalls: []mdCall{{"Codeunit", 50010, "event", "onbeforepost"}},
		},
		{
			name: "validate event field unquoted",
			code: "    [EventSubscriber(Table,50101,OnAfterValidateEvent,\"Name\")]\n" +
				"    LOCAL PROCEDURE Sub@1();\n    BEGIN\n    END;\n",
			wantMatch: mdCall{"Table", 50101, "field", "Name"},
			wantCalls: []mdCall{{"Table", 50101, "field", "Name"}},
		},
		{
			name: "validate event by table name and Database synonym",
			code: "    [EventSubscriber(Table,Database::Customer,OnBeforeValidateEvent,City)]\n" +
				"    LOCAL PROCEDURE Sub@1();\n    BEGIN\n    END;\n",
			wantMatch: mdCall{"Table", 50101, "field", "City"},
			wantCalls: []mdCall{{"Table", 50101, "field", "City"}},
		},
		{
			name: "publisher event target by table name",
			code: "    [EventSubscriber(Table,Database::Customer,OnCustomerChanged)]\n" +
				"    LOCAL PROCEDURE Sub@1();\n    BEGIN\n    END;\n",
			wantMatch: mdCall{"Table", 50101, "event", "OnCustomerChanged"},
			wantCalls: []mdCall{{"Table", 50101, "event", "OnCustomerChanged"}},
		},
		{
			name: "standard trigger without field validate element",
			code: "    [EventSubscriber(Table,50101,OnAfterInsertEvent,'',false,false)]\n" +
				"    LOCAL PROCEDURE Sub@1();\n    BEGIN\n    END;\n",
		},
		{
			name: "unknown target object",
			code: "    [EventSubscriber(Codeunit,99999,OnBeforePost)]\n" +
				"    LOCAL PROCEDURE Sub@1();\n    BEGIN\n    END;\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			obj := mdParse(t, mdCodeunitSrc(50020, "Metadata Subscriber", tc.code))
			matched, calls := mdCollect(obj, ws)
			if matched {
				t.Fatalf("ReferencesMetadata = true with collect-only matcher")
			}
			mdAssertCalls(t, calls, tc.wantCalls...)
			if tc.wantMatch.ownerID == 0 {
				return
			}
			matched, calls = mdReferences(obj, ws, tc.wantMatch)
			if !matched {
				t.Fatalf("ReferencesMetadata = false, want match for %+v (calls %+v)", tc.wantMatch, calls)
			}
			mdAssertCalls(t, calls, tc.wantCalls...)
		})
	}
}

func TestReferencesMetadataTableRelations(t *testing.T) {
	ws := mdWorkspace(t)
	cases := []struct {
		name      string
		fields    string
		wantCalls []mdCall
	}{
		{
			name:      "explicit field by table name",
			fields:    "    { 1   ;   ;Ref                 ;Code20         ;TableRelation=Customer.\"No.\" }",
			wantCalls: []mdCall{{"Table", 50101, "field", "No."}},
		},
		{
			name:      "explicit field by numeric table id",
			fields:    "    { 1   ;   ;Ref                 ;Code20         ;TableRelation=50101.\"Name\" }",
			wantCalls: []mdCall{{"Table", 50101, "field", "Name"}},
		},
		{
			name: "conditional relation branches",
			fields: "    { 7   ;   ;Type                ;Option         ;OptionString=A,B }\n" +
				"    { 1   ;   ;Ref                 ;Code20         ;TableRelation=IF (Type=CONST(A)) Customer.\"No.\" ELSE Vendor.\"Name\" }",
			wantCalls: []mdCall{
				{"Table", 50101, "field", "No."},
				{"Table", 50102, "field", "Name"},
			},
		},
		{
			name:      "where target fields",
			fields:    "    { 1   ;   ;Ref                 ;Code20         ;TableRelation=Customer.\"No.\" WHERE (\"City\"=FIELD(City), \"Country/Region Code\"=FIELD(\"Country/Region Code\")) }",
			wantCalls: []mdCall{{"Table", 50101, "field", "No."}, {"Table", 50101, "field", "City"}, {"Table", 50101, "field", "Country/Region Code"}},
		},
		{
			name:      "implicit key with where target field",
			fields:    "    { 1   ;   ;Ref                 ;Code20         ;TableRelation=Customer WHERE (City=FIELD(City)) }",
			wantCalls: []mdCall{{"Table", 50101, "field", "City"}},
		},
		{
			name:      "implicit key relation has no target field",
			fields:    "    { 1   ;   ;Ref                 ;Code20         ;TableRelation=Customer }",
			wantCalls: nil,
		},
		{
			name:      "unknown target table",
			fields:    "    { 1   ;   ;Ref                 ;Code20         ;TableRelation=\"Missing Table\".\"No.\" }",
			wantCalls: nil,
		},
		{
			name:      "virtual table by id",
			fields:    "    { 1   ;   ;Ref                 ;Integer        ;TableRelation=2000000026.Number }",
			wantCalls: []mdCall{{"Table", 2000000026, "field", "Number"}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			obj := mdParse(t, mdTableSrc(50100, "Metadata Source", tc.fields))
			matched, calls := mdCollect(obj, ws)
			if matched {
				t.Fatalf("ReferencesMetadata = true with collect-only matcher")
			}
			mdAssertCalls(t, calls, tc.wantCalls...)
			if len(tc.wantCalls) == 0 {
				return
			}
			matched, calls = mdReferences(obj, ws, tc.wantCalls[0])
			if !matched {
				t.Fatalf("ReferencesMetadata = false, want match for %+v (calls %+v)", tc.wantCalls[0], calls)
			}
			mdAssertCalls(t, calls, tc.wantCalls[0])
		})
	}
}

func TestReferencesMetadataCalcFormulas(t *testing.T) {
	ws := mdWorkspace(t)
	cases := []struct {
		name      string
		formula   string
		wantCalls []mdCall
	}{
		{
			name:    "sum target and where fields",
			formula: `Sum("Item Ledger Entry"."Quantity" WHERE ("Document No."=FIELD("Document No.")))`,
			wantCalls: []mdCall{
				{"Table", 50103, "field", "Quantity"},
				{"Table", 50103, "field", "Document No."},
			},
		},
		{
			name:    "lookup quoted names and multiple where fields",
			formula: `Lookup("Item Ledger Entry"."Document No." WHERE ("Quantity"=CONST(1), "Entry No."=FILTER(Entry)))`,
			wantCalls: []mdCall{
				{"Table", 50103, "field", "Document No."},
				{"Table", 50103, "field", "Quantity"},
				{"Table", 50103, "field", "Entry No."},
			},
		},
		{
			name:      "negated sum",
			formula:   `-Sum(Customer."Name")`,
			wantCalls: []mdCall{{"Table", 50101, "field", "Name"}},
		},
		{
			name:      "count where field",
			formula:   `Count("Item Ledger Entry" WHERE ("Document No."=FIELD("Document No.")))`,
			wantCalls: []mdCall{{"Table", 50103, "field", "Document No."}},
		},
		{
			name:      "exist where fields",
			formula:   `Exist(Customer WHERE (No.=FIELD(No.), City=FILTER(City)))`,
			wantCalls: []mdCall{{"Table", 50101, "field", "No."}, {"Table", 50101, "field", "City"}},
		},
		{
			name:      "count without target fields",
			formula:   `Count("Item Ledger Entry")`,
			wantCalls: nil,
		},
		{
			name:      "unknown target table",
			formula:   `Sum("Missing Table"."Quantity")`,
			wantCalls: nil,
		},
		{
			name:      "virtual table by name",
			formula:   `Lookup(Integer.Number)`,
			wantCalls: []mdCall{{"Table", 2000000026, "field", "Number"}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fields := "    { 1   ;   ;Key                 ;Code20 }\n" +
				"    { 10  ;   ;Flow Value          ;Decimal        ;FieldClass=FlowField;\n" +
				"                                                    CalcFormula=" + tc.formula + " }"
			obj := mdParse(t, mdTableSrc(50100, "Calc Source", fields))
			matched, calls := mdCollect(obj, ws)
			if matched {
				t.Fatalf("ReferencesMetadata = true with collect-only matcher")
			}
			mdAssertCalls(t, calls, tc.wantCalls...)
			if len(tc.wantCalls) == 0 {
				return
			}
			matched, calls = mdReferences(obj, ws, tc.wantCalls[0])
			if !matched {
				t.Fatalf("ReferencesMetadata = false, want match for %+v (calls %+v)", tc.wantCalls[0], calls)
			}
			mdAssertCalls(t, calls, tc.wantCalls[0])
		})
	}
}

func TestReferencesMetadataNegativeCases(t *testing.T) {
	ws := mdWorkspace(t)

	t.Run("same named field of another owner", func(t *testing.T) {
		obj := mdParse(t, mdTableSrc(50100, "Owner Check",
			"    { 1   ;   ;Vendor Ref          ;Code20         ;TableRelation=Vendor.\"Name\" }"))
		want := mdCall{"Table", 50102, "field", "Name"}
		matched, calls := mdCollect(obj, ws)
		if matched {
			t.Fatal("collect-only matcher returned true")
		}
		mdAssertCalls(t, calls, want)
		if matched, _ := mdReferences(obj, ws, mdCall{"Table", 50101, "field", "Name"}); matched {
			t.Fatal("matched same field name on a different table ID")
		}
		if matched, _ := mdReferences(obj, ws, mdCall{"Codeunit", 50102, "field", "Name"}); matched {
			t.Fatal("matched same field name on a different owner type")
		}
		if matched, _ := mdReferences(obj, ws, mdCall{"Table", 50102, "event", "Name"}); matched {
			t.Fatal("matched same name with a different kind")
		}
		if matched, _ := mdReferences(obj, ws, want); !matched {
			t.Fatal("did not match full key")
		}
	})

	t.Run("another subscription", func(t *testing.T) {
		code := "    [EventSubscriber(Codeunit,50010,OnBeforePost)]\n" +
			"    LOCAL PROCEDURE SubA@1();\n    BEGIN\n    END;\n" +
			"    [EventSubscriber(Codeunit,50010,OnAfterPost)]\n" +
			"    LOCAL PROCEDURE SubB@2();\n    BEGIN\n    END;\n"
		obj := mdParse(t, mdCodeunitSrc(50020, "Two Subscribers", code))
		matched, calls := mdCollect(obj, ws)
		if matched {
			t.Fatal("collect-only matcher returned true")
		}
		mdAssertCalls(t, calls,
			mdCall{"Codeunit", 50010, "event", "OnBeforePost"},
			mdCall{"Codeunit", 50010, "event", "OnAfterPost"})
		if matched, _ := mdReferences(obj, ws, mdCall{"Codeunit", 50011, "event", "OnBeforePost"}); matched {
			t.Fatal("matched same event name on another codeunit ID")
		}
		if matched, _ := mdReferences(obj, ws, mdCall{"Codeunit", 50010, "event", "OnMissing"}); matched {
			t.Fatal("matched a subscription that is not present")
		}
		if matched, _ := mdReferences(obj, ws, mdCall{"Codeunit", 50010, "event", "OnAfterPost"}); !matched {
			t.Fatal("did not match the second subscription")
		}
	})

	t.Run("comments and strings", func(t *testing.T) {
		cuCode := "    // [EventSubscriber(Codeunit,50010,OnBeforePost)]\n" +
			"    { [EventSubscriber(Codeunit,50010,OnAfterPost)] }\n" +
			"    LOCAL PROCEDURE Real@1();\n" +
			"    BEGIN\n" +
			"      MESSAGE('[EventSubscriber(Codeunit,50010,OnBeforePost)]');\n" +
			"    END;\n"
		cu := mdParse(t, mdCodeunitSrc(50020, "Commented Subscriber", cuCode))
		if matched, calls := mdCollect(cu, ws); matched || len(calls) != 0 {
			t.Fatalf("comment/string event references = %v, calls %+v", matched, calls)
		}

		fields := "    { 1   ;   ;Ref                 ;Code20         ;Description='TableRelation=Customer.\"No.\"' }\n" +
			"    // { 2   ;   ;Ghost               ;Code20         ;TableRelation=Customer.\"Name\" }\n" +
			"    { 3   ;   ;Flow Value          ;Decimal        ;FieldClass=FlowField;\n" +
			"      // CalcFormula=Sum(Vendor.\"Name\")\n" +
			"    }"
		table := mdParse(t, mdTableSrc(50100, "Commented Source", fields))
		if matched, calls := mdCollect(table, ws); matched || len(calls) != 0 {
			t.Fatalf("comment/string property references = %v, calls %+v", matched, calls)
		}
	})

	t.Run("nil inputs and unresolved owner", func(t *testing.T) {
		called := false
		cb := func(ownerType string, ownerID int, kind, name string) bool {
			called = true
			return true
		}
		if ReferencesMetadata(nil, ws, cb) {
			t.Fatal("nil object must not match")
		}
		if called {
			t.Fatal("matcher called for nil object")
		}
		obj := mdParse(t, mdTableSrc(50100, "Nil Source",
			"    { 1   ;   ;Ref                 ;Code20         ;TableRelation=Customer.\"No.\" }"))
		if ReferencesMetadata(obj, ws, nil) {
			t.Fatal("nil matcher must not match")
		}
		if matched, calls := mdCollect(obj, nil); matched || len(calls) != 0 {
			t.Fatalf("nil workspace must skip unresolved target, got %v, calls %+v", matched, calls)
		}
		if matched, calls := mdCollect(obj, ws); matched || len(calls) != 1 {
			t.Fatalf("workspace target after nil check = %v, calls %+v", matched, calls)
		}
	})
}

func TestReferencesMetadataStopsAtFirstMatch(t *testing.T) {
	ws := mdWorkspace(t)
	fields := "    { 1   ;   ;Key                 ;Code20 }\n" +
		"    { 10  ;   ;Flow Value          ;Decimal        ;FieldClass=FlowField;\n" +
		"                                                    CalcFormula=Sum(\"Item Ledger Entry\".\"Quantity\" WHERE (\"Document No.\"=FIELD(\"Document No.\"))) }"
	obj := mdParse(t, mdTableSrc(50100, "Stop Source", fields))
	var calls []mdCall
	matched := ReferencesMetadata(obj, ws, func(ownerType string, ownerID int, kind, name string) bool {
		calls = append(calls, mdCall{ownerType: ownerType, ownerID: ownerID, kind: kind, name: name})
		return kind == "field" && ownerID == 50103 && strings.EqualFold(name, "Quantity")
	})
	if !matched {
		t.Fatal("expected match on first formula field")
	}
	mdAssertCalls(t, calls, mdCall{"Table", 50103, "field", "Quantity"})
}
