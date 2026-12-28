package impact

import (
	"context"
	"errors"
	"reflect"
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
