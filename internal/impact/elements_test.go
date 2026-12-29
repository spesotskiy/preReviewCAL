package impact

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"prereviewcal/internal/objectfile"
)

// navObject wraps sections into a NAV 2017 text export of one object.
func navObject(objType string, id int, sections string) string {
	return fmt.Sprintf("OBJECT %s %d Impact Test\n{\n  OBJECT-PROPERTIES\n  {\n    Date=28.12.26;\n    Time=12:00:00;\n    Version List=TEST;\n  }\n  PROPERTIES\n  {\n  }\n%s}\n",
		objType, id, sections)
}

func codeSection(code string) string {
	return "  CODE\n  {\n" + code + "    BEGIN\n    END.\n  }\n"
}

func codeunit(code string) string {
	return navObject("Codeunit", 50100, codeSection(code))
}

func table(fields, code string) string {
	return navObject("Table", 50101, "  FIELDS\n  {\n"+fields+"  }\n"+codeSection(code))
}

// proc renders one procedure with an empty body.
func proc(header string) string {
	return "    " + header + "\n    BEGIN\n    END;\n\n"
}

// publisher renders one procedure with an [Integration] or [Business] attribute.
func publisher(attr, header string) string {
	return "    [" + attr + "]\n" + proc(header)
}

// rep replaces the first occurrence of old in s to derive test variants.
func rep(s, old, neu string) string {
	return strings.Replace(s, old, neu, 1)
}

func symbolsOf(t *testing.T, src string) *objectfile.ObjectSymbols {
	t.Helper()
	obj, err := objectfile.Parse([]byte(src))
	if err != nil {
		t.Fatalf("objectfile.Parse: %v", err)
	}
	return objectfile.ExtractObjectSymbols(obj)
}

const (
	calcPrice    = "PROCEDURE CalcPrice@1(Qty@1000 : Decimal) : Decimal;"
	helper       = "LOCAL PROCEDURE Helper@2(X@1000 : Integer);"
	onBeforePost = "PROCEDURE OnBeforePost@3(Amount@1000 : Decimal);"

	tableFields = "    { 1   ;   ;No.                 ;Code20         }\n" +
		"    { 2   ;   ;Type                ;Option         ;OptionString=Sale,Purchase }\n" +
		"    { 3   ;   ;Amount              ;Decimal        ;CaptionML=[ENU=Amount] }\n"
)

// withAmount renders tableFields with the Amount row carrying the given Enabled
// column and extra property text, which precedes CaptionML.
func withAmount(enabled, props string) string {
	row := "    { 3   ;" + enabled + ";Amount              ;Decimal        ;" + props + "CaptionML=[ENU=Amount] }\n"
	return table(rep(tableFields, "    { 3   ;   ;Amount              ;Decimal        ;CaptionML=[ENU=Amount] }\n", row), "")
}

func TestChangedNil(t *testing.T) {
	cu := symbolsOf(t, codeunit(proc(calcPrice)+publisher("Integration", onBeforePost)))
	empty := symbolsOf(t, codeunit(""))
	cases := []struct {
		name          string
		before, after *objectfile.ObjectSymbols
		want          []Element
	}{
		{"both nil", nil, nil, nil},
		{"nil and object without elements", nil, empty, nil},
		{"object without elements and nil", empty, nil, nil},
		{"before nil adds every public element", nil, cu, []Element{{kindEvent, "onbeforepost"}, {kindProcedure, "calcprice"}}},
		{"after nil removes every public element", cu, nil, []Element{{kindEvent, "onbeforepost"}, {kindProcedure, "calcprice"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Changed(tc.before, tc.after); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("Changed() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestChanged(t *testing.T) {
	base := proc(calcPrice) + proc(helper)
	pub := publisher("Integration", onBeforePost)
	cases := []struct {
		name          string
		before, after string
		want          []Element
	}{
		// Negative: nothing in the public interface changes.
		{"identical source", codeunit(base), codeunit(base), nil},
		{"parameter names, case and formatting",
			codeunit(base),
			codeunit(proc("PROCEDURE calcprice@1(qty@1000 : DECIMAL) : decimal;") + proc(helper)), nil},
		{"body and line shifts",
			codeunit(base),
			codeunit("\n\n    " + calcPrice + "\n    BEGIN\n      EXIT(Qty * 2);\n    END;\n\n" + proc(helper)), nil},
		{"local procedure signature and body",
			codeunit(base),
			codeunit(proc(calcPrice) + proc("LOCAL PROCEDURE Helper@2(X@1000 : Text[30];Y@1001 : Integer);")), nil},
		{"field caption only", table(tableFields, ""), table(rep(tableFields, "ENU=Amount", "ENU=Total Amount"), ""), nil},
		{"field name case only", table(tableFields, ""), table(rep(tableFields, "No.", "NO."), ""), nil},
		{"field description only", table(tableFields, ""), table(rep(tableFields, "CaptionML=[ENU=Amount]", "CaptionML=[ENU=Amount];Description=Total"), ""), nil},
		{"field trigger body only", table(tableFields, ""),
			table(rep(tableFields, "CaptionML=[ENU=Amount] }", "CaptionML=[ENU=Amount];OnValidate=BEGIN\n      MESSAGE('x');\n    END;\n    }"), ""), nil},
		{"FieldClass explicit Normal and omitted default", withAmount("   ", ""), withAmount("   ", "FieldClass=Normal;"), nil},
		{"FieldClass case only", withAmount("   ", "FieldClass=FlowField;"), withAmount("   ", "FieldClass=flowfield;"), nil},
		{"Enabled Yes and omitted default", withAmount("Yes", ""), withAmount("   ", ""), nil},

		// Procedures.
		{"parameter type", codeunit(base),
			codeunit(proc("PROCEDURE CalcPrice@1(Qty@1000 : Integer) : Decimal;") + proc(helper)),
			[]Element{{kindProcedure, "calcprice"}}},
		{"VAR added", codeunit(base),
			codeunit(proc("PROCEDURE CalcPrice@1(VAR Qty@1000 : Decimal) : Decimal;") + proc(helper)),
			[]Element{{kindProcedure, "calcprice"}}},
		{"parameter added", codeunit(base),
			codeunit(proc("PROCEDURE CalcPrice@1(Qty@1000 : Decimal;Extra@1001 : Boolean) : Decimal;") + proc(helper)),
			[]Element{{kindProcedure, "calcprice"}}},
		{"parameter order", codeunit(proc("PROCEDURE Split@3(A@1000 : Integer;B@1001 : Text[30]);")),
			codeunit(proc("PROCEDURE Split@3(B@1001 : Text[30];A@1000 : Integer);")),
			[]Element{{kindProcedure, "split"}}},
		{"return type", codeunit(base),
			codeunit(proc("PROCEDURE CalcPrice@1(Qty@1000 : Decimal) : Integer;") + proc(helper)),
			[]Element{{kindProcedure, "calcprice"}}},
		{"procedure removed", codeunit(base), codeunit(proc(helper)),
			[]Element{{kindProcedure, "calcprice"}}},
		{"procedure added", codeunit(proc(helper)), codeunit(base),
			[]Element{{kindProcedure, "calcprice"}}},
		{"procedure renamed", codeunit(base),
			codeunit(proc("PROCEDURE PriceOf@1(Qty@1000 : Decimal) : Decimal;") + proc(helper)),
			[]Element{{kindProcedure, "calcprice"}, {kindProcedure, "priceof"}}},
		{"local procedure made public", codeunit(base),
			codeunit(proc(calcPrice) + proc("PROCEDURE Helper@2(X@1000 : Integer);")),
			[]Element{{kindProcedure, "helper"}}},

		// Event publishers: reported once, as events.
		{"publisher parameter renamed", codeunit(pub),
			codeunit(publisher("Integration", "PROCEDURE OnBeforePost@3(Total@1000 : Decimal);")),
			[]Element{{kindEvent, "onbeforepost"}}},
		{"publisher VAR", codeunit(pub),
			codeunit(publisher("Integration", "PROCEDURE OnBeforePost@3(VAR Amount@1000 : Decimal);")),
			[]Element{{kindEvent, "onbeforepost"}}},
		{"publisher type, public", codeunit(pub),
			codeunit(publisher("Integration", "PROCEDURE OnBeforePost@3(Amount@1000 : Integer);")),
			[]Element{{kindEvent, "onbeforepost"}}},
		{"publisher kind", codeunit(pub), codeunit(publisher("Business", onBeforePost)),
			[]Element{{kindEvent, "onbeforepost"}}},
		{"publisher attribute added", codeunit(proc(onBeforePost)), codeunit(pub),
			[]Element{{kindEvent, "onbeforepost"}}},
		{"publisher removed", codeunit(pub), codeunit(""),
			[]Element{{kindEvent, "onbeforepost"}}},
		{"local publisher type", codeunit(publisher("Integration", "LOCAL PROCEDURE OnLocal@4(Amount@1000 : Decimal);")),
			codeunit(publisher("Integration", "LOCAL PROCEDURE OnLocal@4(Amount@1000 : Integer);")),
			[]Element{{kindEvent, "onlocal"}}},
		{"local publisher made public", codeunit(publisher("Integration", "LOCAL PROCEDURE OnLocal@4(Amount@1000 : Decimal);")),
			codeunit(publisher("Integration", "PROCEDURE OnLocal@4(Amount@1000 : Decimal);")),
			[]Element{{kindEvent, "onlocal"}}},
		{"local publisher return type", codeunit(publisher("Integration", "LOCAL PROCEDURE OnLocalRet@5(Amount@1000 : Decimal) : Decimal;")),
			codeunit(publisher("Integration", "LOCAL PROCEDURE OnLocalRet@5(Amount@1000 : Decimal) : Integer;")),
			[]Element{{kindEvent, "onlocalret"}}},
		{"local publisher return type added", codeunit(publisher("Integration", "LOCAL PROCEDURE OnLocalRet@5(Amount@1000 : Decimal);")),
			codeunit(publisher("Integration", "LOCAL PROCEDURE OnLocalRet@5(Amount@1000 : Decimal) : Decimal;")),
			[]Element{{kindEvent, "onlocalret"}}},
		{"public publisher return type", codeunit(publisher("Integration", "PROCEDURE OnPubRet@6(Amount@1000 : Decimal) : Decimal;")),
			codeunit(publisher("Integration", "PROCEDURE OnPubRet@6(Amount@1000 : Decimal) : Integer;")),
			[]Element{{kindEvent, "onpubret"}}},

		// Table fields: type, number and OptionString.
		{"field type", table(tableFields, ""), table(rep(tableFields, "Decimal", "Integer"), ""),
			[]Element{{kindField, "amount"}}},
		{"field number", table(tableFields, ""), table(rep(tableFields, "{ 3   ;", "{ 4   ;"), ""),
			[]Element{{kindField, "amount"}}},
		{"field renamed", table(tableFields, ""), table(rep(tableFields, "Amount", "Total"), ""),
			[]Element{{kindField, "amount"}, {kindField, "total"}}},
		{"field added", table(tableFields, ""), table(tableFields+"    { 4   ;   ;Note                ;Text50         }\n", ""),
			[]Element{{kindField, "note"}}},
		{"OptionString order", table(tableFields, ""), table(rep(tableFields, "Sale,Purchase", "Purchase,Sale"), ""),
			[]Element{{kindField, "type"}}},
		{"OptionString member added", table(tableFields, ""), table(rep(tableFields, "Sale,Purchase", "Sale,Purchase,Transfer"), ""),
			[]Element{{kindField, "type"}}},
		{"FieldClass Normal to FlowField", table(tableFields, ""), withAmount("   ", "FieldClass=FlowField;"),
			[]Element{{kindField, "amount"}}},
		{"FieldClass Normal to FlowFilter", table(tableFields, ""), withAmount("   ", "FieldClass=FlowFilter;"),
			[]Element{{kindField, "amount"}}},
		{"FieldClass FlowField to Normal", withAmount("   ", "FieldClass=FlowField;"), table(tableFields, ""),
			[]Element{{kindField, "amount"}}},
		{"field enabled Yes to No", withAmount("Yes", ""), withAmount("No", ""),
			[]Element{{kindField, "amount"}}},

		// Mixed kinds: sorted by Kind (event, field, procedure) and then Name.
		{"mixed kinds", table(tableFields, pub+proc(calcPrice)),
			table(rep(tableFields, "Decimal", "Integer"),
				publisher("Integration", "PROCEDURE OnBeforePost@3(Total@1000 : Decimal);")+
					proc("PROCEDURE CalcPrice@1(Qty@1000 : Integer) : Decimal;")),
			[]Element{{kindEvent, "onbeforepost"}, {kindField, "amount"}, {kindProcedure, "calcprice"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Changed(symbolsOf(t, tc.before), symbolsOf(t, tc.after))
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("Changed() = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestChangedMutatedRealExport edits one real NAV 2017 export, which has LOCAL
// [Integration]/[Business] publishers and a public procedure.
func TestChangedMutatedRealExport(t *testing.T) {
	data, err := os.ReadFile("../../testdata/cases/nav2017_events/input/c50023 - NAV2017 Events.txt")
	if err != nil {
		t.Fatalf("read real export: %v", err)
	}
	src := string(data)
	cases := []struct {
		name string
		old  string
		neu  string
		want []Element
	}{
		{"local publisher parameter type", "DiscountGroup@1000 : Code[20]", "DiscountGroup@1000 : Code[30]",
			[]Element{{kindEvent, "onaftercalcdiscount"}}},
		{"public procedure parameter type", "PROCEDURE RegularProc@1(Amount@1000 : Decimal)", "PROCEDURE RegularProc@1(Amount@1000 : Integer)",
			[]Element{{kindProcedure, "regularproc"}}},
		{"local procedure is not public", "LOCAL PROCEDURE HandleDiscount@14(UsedDocNo@1000 : Code[20]", "LOCAL PROCEDURE HandleDiscount@14(UsedDocNo@1000 : Code[30]",
			nil},
	}
	before := symbolsOf(t, src)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if !strings.Contains(src, tc.old) {
				t.Fatalf("fixture lacks %q", tc.old)
			}
			after := symbolsOf(t, rep(src, tc.old, tc.neu))
			if got := Changed(before, after); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("Changed() = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestChangedIdenticalRealExports checks that every parsable real export in
// testdata compares equal to itself, which exercises the full extraction path.
func TestChangedIdenticalRealExports(t *testing.T) {
	parsed := 0
	err := filepath.WalkDir("../../testdata", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.EqualFold(filepath.Ext(path), ".txt") {
			return err
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		obj, parseErr := objectfile.Parse(data)
		if parseErr != nil {
			return nil
		}
		parsed++
		syms := objectfile.ExtractObjectSymbols(obj)
		if got := Changed(syms, syms); got != nil {
			t.Errorf("%s: Changed(s, s) = %v, want nil", path, got)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk testdata: %v", err)
	}
	if parsed == 0 {
		t.Fatal("no real exports were parsed")
	}
}

func TestChangedStableAndReadOnly(t *testing.T) {
	src := codeunit(proc(calcPrice) + publisher("Integration", onBeforePost))
	changed := codeunit(proc("PROCEDURE CalcPrice@1(Qty@1000 : Integer) : Decimal;") + publisher("Integration", onBeforePost))
	before := symbolsOf(t, src)
	after := symbolsOf(t, changed)
	wantBefore := symbolsOf(t, src)
	wantAfter := symbolsOf(t, changed)
	want := []Element{{kindProcedure, "calcprice"}}

	for i := 0; i < 2; i++ {
		if got := Changed(before, after); !reflect.DeepEqual(got, want) {
			t.Fatalf("call %d: Changed() = %v, want %v", i, got, want)
		}
	}
	if !reflect.DeepEqual(before, wantBefore) || !reflect.DeepEqual(after, wantAfter) {
		t.Fatal("Changed modified its input symbols")
	}
}
