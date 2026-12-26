package semantic

import (
	"reflect"
	"strings"
	"testing"

	"prereviewcal/internal/cal"
)

const unitExprOuterTableSrc = `OBJECT Table 50182 Unit Expr Outer
{
  PROPERTIES
  {
  }
  FIELDS
  {
    { 1 ; ;Value ;Integer }
    { 2 ; ;OuterOnly ;Text20 }
  }
  KEYS
  {
    { ;Value ;Clustered=Yes }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`

const unitExprInnerTableSrc = `OBJECT Table 50183 Unit Expr Inner
{
  PROPERTIES
  {
  }
  FIELDS
  {
    { 1 ; ;Value ;Text30 }
    { 2 ; ;InnerOnly ;Date }
    { 3 ; ;Count ;Integer }
    { 4 ; ;ShadowedL ;Integer }
  }
  KEYS
  {
    { ;Value ;Clustered=Yes }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`

const unitExprCodeunitSrc = `OBJECT Codeunit 50184 Unit Expr
{
  PROPERTIES
  {
  }
  CODE
  {
    VAR
      OuterRecG@1000 : Record 50182;
      InnerRecG@1001 : Record 50183;
      CounterG@1002 : Integer;

    PROCEDURE Nested@1();
    VAR
      ShadowedL@1003 : Boolean;
    BEGIN
      WITH OuterRecG DO BEGIN
        OuterOnly := 'outer';
        WITH InnerRecG DO BEGIN
          Value := 'inner';
          ShadowedL := TRUE;
        END;
        WITH InnerRecG DO
          InnerOnly := 20260101D;
        Value := 1;
      END;
      CounterG := 2;
      OuterRecG.Value := 3;
    END;

    BEGIN
    END.
  }
}
`

func unitExprAssertType(t *testing.T, label string, got Type, base string, length int, field string, tableID int) {
	t.Helper()
	gotTableID := 0
	if got.Schema != nil {
		gotTableID = got.Schema.TableID
	}
	if got.BaseType != base || got.Length != length || got.FieldName != field || gotTableID != tableID {
		t.Fatalf("%s = {BaseType:%q Length:%d FieldName:%q TableID:%d}, want {BaseType:%q Length:%d FieldName:%q TableID:%d}",
			label, got.BaseType, got.Length, got.FieldName, gotTableID, base, length, field, tableID)
	}
}

func unitExprAssertUnknown(t *testing.T, label string, got Type) {
	t.Helper()
	if !reflect.DeepEqual(got, Type{}) {
		t.Fatalf("%s = %+v, want unknown zero Type", label, got)
	}
}

func TestUnitTypeOfTokens(t *testing.T) {
	ws := testWorkspace(t, unitExprOuterTableSrc, unitExprInnerTableSrc, unitExprCodeunitSrc)
	obj := parseTestObject(t, unitExprCodeunitSrc)
	m := Bind(obj, ws)
	raw := obj.Raw
	unit := m.UnitAt(strings.Index(raw, "CounterG := 2"))
	if unit == nil || unit.Name != "Nested" {
		t.Fatal("Nested unit not found")
	}
	for _, tc := range []struct {
		line, expr, base, field string
		length, table           int
	}{
		{"CounterG := 2", "CounterG", "Integer", "", 0, 0},
		{"OuterRecG.Value := 3", "OuterRecG.Value", "Integer", "Value", 0, 50182},
		{"Value := 1;", "Value", "Integer", "Value", 0, 50182},
		{"Value := 'inner'", "Value", "Text", "Value", 30, 50183},
		{"ShadowedL := TRUE", "ShadowedL", "Boolean", "", 0, 0},
		{"InnerOnly := 20260101D", "InnerOnly", "Date", "InnerOnly", 0, 50183},
	} {
		start := strings.Index(raw, tc.line)
		if start < 0 {
			t.Fatal(tc.line)
		}
		end := start + len(tc.expr)
		tokens := m.UnitSignificantRange(start, end)
		snapshot := append([]cal.Token(nil), tokens...)
		got := unit.TypeOfTokens(tokens)
		unitExprAssertType(t, tc.line, got, tc.base, tc.length, tc.field, tc.table)
		if !reflect.DeepEqual(tokens, snapshot) {
			t.Fatalf("mutated tokens for %s", tc.line)
		}
		if want := m.TypeOfExpression(nil, start, end); !reflect.DeepEqual(want, got) {
			t.Fatalf("%s differs from range inference: %+v vs %+v", tc.line, got, want)
		}
	}
	// Pass a different identifier over the inner Value token. It must be
	// looked up in the outer WITH, without re-reading the original text.
	innerPos := strings.Index(raw, "Value := 'inner'")
	outerValue := cal.Token{Kind: cal.TokIdent, Text: "OuterOnly", Start: innerPos, End: innerPos + len("Value")}
	unitExprAssertType(t, "OuterOnly fallback", unit.TypeOfTokens([]cal.Token{outerValue}), "Text", 20, "OuterOnly", 50182)
	var nilUnit *Unit
	unitExprAssertUnknown(t, "nil unit", nilUnit.TypeOfTokens([]cal.Token{outerValue}))
	unitExprAssertUnknown(t, "zero unit", (&Unit{}).TypeOfTokens([]cal.Token{outerValue}))
	unitExprAssertUnknown(t, "nil model object", (&Unit{Model: &Model{}}).TypeOfTokens([]cal.Token{outerValue}))
	unitExprAssertUnknown(t, "nil tokens", unit.TypeOfTokens(nil))
	unitExprAssertUnknown(t, "empty tokens", unit.TypeOfTokens([]cal.Token{}))
	missing := cal.Token{Kind: cal.TokIdent, Text: "MissingIdent", Start: innerPos, End: innerPos + len("Value")}
	unitExprAssertUnknown(t, "unknown identifier", unit.TypeOfTokens([]cal.Token{missing}))
}
