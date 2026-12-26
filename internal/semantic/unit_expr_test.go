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

func unitExprRangeTokens(t *testing.T, unit *Unit, start, end int) []cal.Token {
	t.Helper()
	var out []cal.Token
	for _, tok := range unit.Significant {
		if tok.Start >= start && tok.End <= end {
			out = append(out, tok)
		}
	}
	if len(out) == 0 {
		t.Fatalf("no significant tokens in [%d,%d)", start, end)
	}
	return out
}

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
	outerValuePos := strings.Index(raw, "Value := 1;")
	innerValuePos := strings.Index(raw, "Value := 'inner'")
	if outerValuePos < 0 || innerValuePos < 0 {
		t.Fatalf("Value positions not found: outer=%d inner=%d", outerValuePos, innerValuePos)
	}
	outerValue := cal.Token{Kind: cal.TokIdent, Text: "Value", Start: outerValuePos, End: outerValuePos + len("Value")}
	innerValue := cal.Token{Kind: cal.TokIdent, Text: "Value", Start: innerValuePos, End: innerValuePos + len("Value")}

	// Ordinary procedure variable outside WITH.
	counterStart := strings.Index(raw, "CounterG := 2")
	counterToks := unitExprRangeTokens(t, unit, counterStart, counterStart+len("CounterG"))
	snapshot := append([]cal.Token(nil), counterToks...)
	gotCounter := unit.TypeOfTokens(counterToks)
	unitExprAssertType(t, "CounterG", gotCounter, "Integer", 0, "", 0)
	if !reflect.DeepEqual(counterToks, snapshot) {
		t.Fatalf("TypeOfTokens mutated input tokens: got %+v, want %+v", counterToks, snapshot)
	}
	if want := m.TypeOfExpression(nil, counterStart, counterStart+len("CounterG")); !reflect.DeepEqual(gotCounter, want) {
		t.Fatalf("CounterG TypeOfTokens = %+v, TypeOfExpression = %+v", gotCounter, want)
	}

	// Member access and WITH fields resolve to the exact table field types.
	memberStart := strings.Index(raw, "OuterRecG.Value")
	memberToks := unitExprRangeTokens(t, unit, memberStart, memberStart+len("OuterRecG.Value"))
	unitExprAssertType(t, "OuterRecG.Value", unit.TypeOfTokens(memberToks), "Integer", 0, "Value", 50182)

	unitExprAssertType(t, "outer Value", unit.TypeOfTokens([]cal.Token{outerValue}), "Integer", 0, "Value", 50182)
	unitExprAssertType(t, "inner Value", unit.TypeOfTokens([]cal.Token{innerValue}), "Text", 30, "Value", 50183)

	// Local variable ShadowedL shadows the inner WITH field of the same name.
	shadowStart := strings.Index(raw, "ShadowedL := TRUE")
	shadowToks := unitExprRangeTokens(t, unit, shadowStart, shadowStart+len("ShadowedL"))
	unitExprAssertType(t, "ShadowedL", unit.TypeOfTokens(shadowToks), "Boolean", 0, "", 0)

	// A field missing in the inner WITH falls back to the outer WITH.
	innerPos := innerValuePos
	outerOnlyTok := cal.Token{Kind: cal.TokIdent, Text: "OuterOnly", Start: innerPos, End: innerPos + len("OuterOnly")}
	unitExprAssertType(t, "OuterOnly fallback", unit.TypeOfTokens([]cal.Token{outerOnlyTok}), "Text", 20, "OuterOnly", 50182)

	innerOnlyStart := strings.Index(raw, "InnerOnly := 20260101D")
	innerOnlyToks := unitExprRangeTokens(t, unit, innerOnlyStart, innerOnlyStart+len("InnerOnly"))
	unitExprAssertType(t, "InnerOnly", unit.TypeOfTokens(innerOnlyToks), "Date", 0, "InnerOnly", 50183)

	rhsStart := innerPos + len("Value := ")
	rawLiteral := raw[rhsStart : rhsStart+len("'inner'")]
	if rawLiteral != "'inner'" {
		t.Fatalf("raw RHS = %q, want %q", rawLiteral, "'inner'")
	}

	// Passing a number token over the raw string literal must use the supplied
	// token slice instead of re-tokenizing the model range.
	supplied := cal.Token{Kind: cal.TokNumber, Text: "7", Start: rhsStart, End: rhsStart + len(rawLiteral)}
	got := unit.TypeOfTokens([]cal.Token{supplied})
	if !reflect.DeepEqual(got, Type{BaseType: "Integer"}) {
		t.Fatalf("supplied token type = %+v, want Integer", got)
	}
	if rawType := m.TypeOfExpression(nil, supplied.Start, supplied.End); rawType.BaseType != "Text" {
		t.Fatalf("raw range type = %+v, want Text (test setup)", rawType)
	}

	var nilUnit *Unit
	unitExprAssertUnknown(t, "nil unit", nilUnit.TypeOfTokens([]cal.Token{outerValue}))
	unitExprAssertUnknown(t, "zero unit", (&Unit{}).TypeOfTokens([]cal.Token{outerValue}))
	unitExprAssertUnknown(t, "nil model object", (&Unit{Model: &Model{}}).TypeOfTokens([]cal.Token{outerValue}))
	unitExprAssertUnknown(t, "nil tokens", unit.TypeOfTokens(nil))
	unitExprAssertUnknown(t, "empty tokens", unit.TypeOfTokens([]cal.Token{}))
	missing := cal.Token{Kind: cal.TokIdent, Text: "MissingIdent", Start: outerValuePos, End: outerValuePos + len("Value")}
	unitExprAssertUnknown(t, "unknown identifier", unit.TypeOfTokens([]cal.Token{missing}))
}
