package impact

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/workspace"
)

func entry(t *testing.T, path, text string) *workspace.Entry {
	t.Helper()
	syms := symbolsOf(t, text)
	return &workspace.Entry{Path: path, Raw: []byte(text), Key: workspace.ObjectKey{Type: syms.ObjectType, ID: syms.ObjectID}, Symbols: syms}
}

func TestSelectFieldAndEventUses(t *testing.T) {
	read := func(body string) string {
		return navObject("Codeunit", 51001, codeSection("    PROCEDURE Check@1();\n    VAR\n      R@1 : Record 50101;\n    BEGIN\n      "+body+"\n    END;\n"))
	}
	subscriber := func(name string) string {
		return navObject("Codeunit", 51002, codeSection(proc("[EventSubscriber(Codeunit,50100,"+name+")]\n    LOCAL PROCEDURE Hook@2(Amount@1 : Decimal);")))
	}
	relation := func(field string) string {
		return navObject("Table", 51003, "  FIELDS\n  {\n    { 1   ;   ;Related             ;Decimal        ;TableRelation=50101."+field+" }\n  }\n"+codeSection(""))
	}
	cases := []struct{ name, base, next, hit, miss string }{
		{"bare field argument", table(tableFields, ""), table(rep(tableFields, "Decimal", "Integer"), ""), read("R.SETRANGE(Amount,2);"), read("R.SETRANGE(Type,Amount);")},
		{"implicit key", table(tableFields, ""), table(rep(tableFields, "Decimal", "Integer"), ""), read("WITH R DO SETCURRENTKEY(Type,Amount);"), read("WITH R DO SETCURRENTKEY(Type);")},
		{"field type", table(tableFields, ""), table(rep(tableFields, "Decimal", "Integer"), ""), read("R.Amount := 2;"), read("R.Type := R.Type::Sale;")},
		{"field removed", table(tableFields, ""), table("", ""), read("WITH R DO Amount := 2;"), read("// R.Amount := 1;")},
		{"option", table(tableFields, ""), table(rep(tableFields, "Sale,Purchase", "Cash,Purchase"), ""), read("R.Type := R.Type::Sale;"), read("R.Amount := 2;")},
		{"relation", table(tableFields, ""), table(rep(tableFields, "Amount", "Total"), ""), relation("Amount"), relation("Type")},
		{"event", codeunit(publisher("Integration", onBeforePost)), codeunit(publisher("Integration", rep(onBeforePost, "Decimal", "Integer"))), subscriber("OnBeforePost"), subscriber("OnAfterPost")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v := Versions{Before: map[string][]byte{"base": []byte(tc.base)}, After: map[string][]byte{"new": []byte(tc.next)}}
			miss := strings.Replace(tc.miss, " 5100", " 5101", 1)
			got, err := v.Select(context.Background(), config.Default().FileNaming, []*workspace.Entry{entry(t, "miss", miss), entry(t, "hit", tc.hit)})
			if err != nil || !reflect.DeepEqual(got.Dependents, []string{"hit"}) {
				t.Fatalf("dependents=%v err=%v", got.Dependents, err)
			}
		})
	}
}

// selectDependents runs Select for one changed table and returns the dependent
// paths among sources. Each source is a common, unchanged workspace entry.
func selectDependents(t *testing.T, base, next string, sources map[string]string) []string {
	t.Helper()
	entries := make([]*workspace.Entry, 0, len(sources))
	for path, text := range sources {
		entries = append(entries, entry(t, path, text))
	}
	v := Versions{Before: map[string][]byte{"base": []byte(base)}, After: map[string][]byte{"new": []byte(next)}}
	got, err := v.Select(context.Background(), config.Default().FileNaming, entries)
	if err != nil {
		t.Fatalf("Select: %v", err)
	}
	return got.Dependents
}

func TestPrefilterNeedles(t *testing.T) {
	if got := prefilterNeedles(""); len(got) != 0 {
		t.Fatalf("prefilterNeedles(\"\") = %q, want none", got)
	}
	for _, tc := range []struct {
		name string
		want []string
	}{
		{`field "a"`, []string{`field "a"`, `field ""a""`}},
		{"o'brien", []string{"o'brien", "o''brien"}},
	} {
		got := prefilterNeedles(tc.name)
		for _, want := range tc.want {
			if !slices.Contains(got, want) {
				t.Errorf("prefilterNeedles(%q) = %q, missing %q", tc.name, got, want)
			}
		}
	}
}

// TestSelectQuotedElementNames covers a subscriber element argument written as
// a single-quoted string around a name that contains double quotes.
func TestSelectQuotedElementNames(t *testing.T) {
	quotedTable := func(field, typ string) string {
		return navObject("Table", 50101, "  FIELDS\n  {\n    { 1   ;   ;"+field+" ;"+typ+" }\n  }\n"+codeSection(""))
	}
	subscriber := func(id int, attr string) string {
		return navObject("Codeunit", id, codeSection(proc("[EventSubscriber(Table,50101,OnAfterValidateEvent,"+attr+",false,false)]\n    LOCAL PROCEDURE Hook@2(Amount@1 : Decimal);")))
	}
	cases := []struct {
		name, base, next string
		sources          map[string]string
		want             []string
	}{
		{"double-quoted field name in single quotes",
			quotedTable(`Field "A"`, "Decimal"), quotedTable(`Field "A"`, "Integer"),
			map[string]string{
				"hit.txt":   subscriber(51002, `'Field "A"'`),
				"other.txt": subscriber(51003, `'Field "B"'`),
			},
			[]string{"hit.txt"}},
		{"name only in comment or message",
			quotedTable(`Field "A"`, "Decimal"), quotedTable(`Field "A"`, "Integer"),
			map[string]string{
				"hit.txt":     subscriber(51002, `'Field "A"'`),
				"comment.txt": navObject("Codeunit", 51004, codeSection("    PROCEDURE Check@1();\n    BEGIN\n      // [EventSubscriber(Table,50101,OnAfterValidateEvent,'Field \"A\"',false,false)]\n    END;\n")),
				"message.txt": navObject("Codeunit", 51005, codeSection("    PROCEDURE Check@1();\n    BEGIN\n      MESSAGE('Field \"A\"');\n    END;\n")),
			},
			[]string{"hit.txt"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := selectDependents(t, tc.base, tc.next, tc.sources); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("dependents = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestSelectFieldNoArguments covers FIELDNO(Field) on a Record receiver,
// including the implicit Rec of a Page, and rejects other receivers.
func TestSelectFieldNoArguments(t *testing.T) {
	base := table(tableFields, "")
	next := table(rep(tableFields, "Decimal", "Integer"), "")
	reader := func(id int, body string) string {
		return navObject("Codeunit", id, codeSection("    PROCEDURE Check@1();\n    VAR\n      R@1 : Record 50101;\n      O@1001 : Record 50102;\n    BEGIN\n      "+body+"\n    END;\n"))
	}
	page := "OBJECT Page 51020 Amount Page\n{\n  PROPERTIES\n  {\n    SourceTable=Table50101;\n  }\n  CODE\n  {\n    PROCEDURE Check@1();\n    BEGIN\n      FIELDNO(Amount);\n    END;\n\n    BEGIN\n    END.\n  }\n}\n"
	sources := map[string]string{
		"record.txt":    reader(51010, "R.FIELDNO(Amount);"),
		"page.txt":      page,
		"other.txt":     reader(51011, "O.FIELDNO(Amount);"),
		"unrelated.txt": navObject("Codeunit", 51012, codeSection("    PROCEDURE Check@1();\n    VAR\n      Amount@1000 : Integer;\n    BEGIN\n      FIELDNO(Amount);\n    END;\n")),
		"codeunit.txt":  navObject("Codeunit", 51013, codeSection("    PROCEDURE Check@1();\n    VAR\n      H@1000 : Codeunit 50100;\n    BEGIN\n      H.FIELDNO(Amount);\n    END;\n")),
		"table.txt":     navObject("Table", 50102, "  FIELDS\n  {\n"+tableFields+"  }\n"+codeSection("")),
	}
	if got := selectDependents(t, base, next, sources); !reflect.DeepEqual(got, []string{"page.txt", "record.txt"}) {
		t.Fatalf("dependents = %v, want [page.txt record.txt]", got)
	}
}

func TestSelectRemovedObjectAndMovedFile(t *testing.T) {
	old := codeunit(proc(calcPrice))
	caller := navObject("Codeunit", 51000, codeSection("    PROCEDURE Check@1();\n    VAR\n      S@1 : Codeunit 50100;\n    BEGIN\n      S.CalcPrice(1);\n    END;\n"))
	entries := []*workspace.Entry{entry(t, "consumer", caller)}
	naming := config.Default().FileNaming
	v := Versions{Before: map[string][]byte{"old": []byte(old)}}
	got, err := v.Select(context.Background(), naming, entries)
	if err != nil || got.Elements != 1 || !reflect.DeepEqual(got.Dependents, []string{"consumer"}) || got.Index.LookupObject("Codeunit", 50100) != nil {
		t.Fatalf("deleted object: %+v, %v", got, err)
	}
	v.After = map[string][]byte{"renamed": []byte(strings.ReplaceAll(old, "\n", "\r\n"))}
	got, err = v.Select(context.Background(), naming, entries)
	if err != nil || got.Elements != 0 || len(got.Dependents) != 0 || got.Index.LookupObject("Codeunit", 50100) == nil {
		t.Fatalf("moved object: %+v, %v", got, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := v.Select(ctx, naming, entries); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
}
