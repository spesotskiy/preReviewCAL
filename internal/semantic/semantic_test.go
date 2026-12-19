package semantic

import (
	"strings"
	"sync"
	"testing"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/config"
	"prereviewcal/internal/objectfile"
	"prereviewcal/internal/syntax"
)

const semanticTableSrc = `OBJECT Table 50100 Semantic Item
{
  OBJECT-PROPERTIES
  {
    Date=01.01.26;
  }
  PROPERTIES
  {
  }
  FIELDS
  {
    { 1   ;   ;No.               ;Code20         }
    { 2   ;   ;Quantity          ;Decimal        }
    { 3   ;   ;Status            ;Option         ;OptionString=Open,Released,Closed }
    { 4   ;   ;Date Filter        ;Date           ;FieldClass=FlowFilter }
  }
  KEYS
  {
    {    ;No.                              ;Clustered=Yes }
  }
  CODE
  {
    VAR
      GlobalRecG@1000 : Record 50100;
      CounterG@1001 : Integer;

    PROCEDURE MakeRec@1(): Record 50100;
    BEGIN
      EXIT(Rec);
    END;

    LOCAL PROCEDURE LocalMake@2(ArgP@1000 : Integer) : Record 50100;
    BEGIN
      EXIT(Rec);
    END;

    PROCEDURE Use@3(ItemNoP@1000 : Code[20]; VAR TargetP@1001 : Record 50100) Result : Boolean;
    VAR
      LocalRecL@1002 : Record 50100;
      RecsL@1003 : ARRAY [2] OF Record 50100;
      TotalL@1004 : Decimal;
    BEGIN
      WITH LocalRecL DO BEGIN
        Quantity := 1;
        Status := Status::Open;
        WITH Rec DO BEGIN
          "No." := ItemNoP;
          TotalL := Quantity;
        END;
        TotalL := Quantity;
      END;
      RecsL[1].Quantity := TotalL;
      TotalL := MakeRec().Quantity;
      TotalL := LocalMake(1).Quantity;
      TargetP.Quantity := TotalL;
      // GhostField is only a comment
      { nested { GhostField } block comment }
      IF UnknownL + THEN
        EXIT(TRUE);
      Result := TRUE;
    END;

    PROCEDURE Shadow@4();
    VAR
      CounterG@1005 : Integer;
    BEGIN
      CounterG := CounterG + 1;
    END;

    PROCEDURE FieldShadow@5();
    VAR
      Quantity@1006 : Integer;
    BEGIN
      WITH LocalRecL DO
        Quantity := 1;
    END;

    PROCEDURE UseGlobal@6();
    BEGIN
      CounterG := CounterG + 1;
      GlobalRecG.Quantity := 0;
      xRec.Quantity := 1;
    END;

    BEGIN
    END.
  }
}
`

const semanticTable2Src = `OBJECT Table 50102 Semantic Other
{
  PROPERTIES
  {
  }
  FIELDS
  {
    { 1   ;   ;Code10             ;Code10         }
    { 2   ;   ;Amount             ;Decimal        }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`

const semanticExtCUSrc = `OBJECT Codeunit 50200 External Helper
{
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE DoWork@1(ValueP@1000 : Integer) Success : Boolean;
    BEGIN
      Success := TRUE;
    END;

    LOCAL PROCEDURE Hidden@2();
    BEGIN
      EXIT;
    END;

    BEGIN
    END.
  }
}
`

const semanticConsumerSrc = `OBJECT Codeunit 50110 Semantic Consumer
{
  PROPERTIES
  {
  }
  CODE
  {
    VAR
      FirstRecG@1000 : Record 50100;
      SecondRecG@1001 : Record 50102;
      ExtCU@1002 : Codeunit 50200;
      MissingRecG@1003 : Record 99999;

    PROCEDURE Nested@1(FirstRecP@1000 : Record 50100);
    VAR
      ShadowL@1001 : Decimal;
    BEGIN
      WITH FirstRecG DO BEGIN
        Quantity := 1;
        WITH SecondRecG DO BEGIN
          Code10 := 'X';
          Amount := Quantity;
        END;
        Quantity := ShadowL;
      END;
      WITH ExtCU DO
        DoWork(1);
      ExtCU.DoWork(1);
      FirstRecG.Quantity := 1;
      SecondRecG.Amount := 2;
      WITH MissingRecG DO
        Quantity := 1;
      UnknownVariable := 1;
    END;

    PROCEDURE BreakArgs@2();
    BEGIN
      ExtCU.DoWork( , );
      IF ( = ) THEN
        UnknownVariable := 2;
    END;

    PROCEDURE Shadowing@3();
    VAR
      FirstRecG@1003 : Integer;
    BEGIN
      FirstRecG := 1;
    END;

    BEGIN
    END.
  }
}
`

const semanticReportSrc = `OBJECT Report 50120 Semantic Report
{
  PROPERTIES
  {
  }
  DATASET
  {
    { 1 ; ;ItemLbl ;DataItem ;DataItemTable=Table50100 }
    { 2 ; ;QtyCol ;Column ;SourceExpr=ItemLbl.Quantity }
  }
  CODE
  {
    PROCEDURE Show@1();
    BEGIN
      ItemLbl.Quantity := 1;
      CurrReport.ID := 2;
      CurrPage.RUNMODAL();
      PAGE.RUNMODAL(21);
    END;

    BEGIN
    END.
  }
}
`

func parseTestObject(t *testing.T, src string) *objectfile.ObjectFile {
	t.Helper()
	obj, err := objectfile.Parse([]byte(src))
	if err != nil {
		t.Fatalf("objectfile.Parse: %v", err)
	}
	return obj
}

func testWorkspace(t *testing.T, sources ...string) *objectfile.WorkspaceIndex {
	t.Helper()
	raw := make([][]byte, len(sources))
	for i, s := range sources {
		raw[i] = []byte(s)
	}
	ws, err := objectfile.PrepareWorkspaceIndex(config.Default().FileNaming, raw, nil)
	if err != nil {
		t.Fatalf("PrepareWorkspaceIndex: %v", err)
	}
	return ws
}

func nthIndex(t *testing.T, s, sub string, n int) int {
	t.Helper()
	pos := 0
	for i := 0; i <= n; i++ {
		idx := strings.Index(s[pos:], sub)
		if idx < 0 {
			t.Fatalf("substring %q occurrence %d not found", sub, n)
		}
		pos += idx
		if i < n {
			pos += len(sub)
		}
	}
	return pos
}

func namedRefs(m *Model, name string) []*Reference {
	var out []*Reference
	for _, r := range m.References {
		if strings.EqualFold(r.Name, name) {
			out = append(out, r)
		}
	}
	return out
}

func nthRef(t *testing.T, m *Model, name string, occurrence int) *Reference {
	t.Helper()
	refs := namedRefs(m, name)
	if occurrence < 0 || occurrence >= len(refs) {
		t.Fatalf("reference %q occurrence %d not found (have %d)", name, occurrence, len(refs))
	}
	return refs[occurrence]
}

func unitRef(t *testing.T, unit *Unit, name string, occurrence int) *Reference {
	t.Helper()
	n := 0
	for _, r := range unit.References {
		if strings.EqualFold(r.Name, name) {
			if n == occurrence {
				return r
			}
			n++
		}
	}
	t.Fatalf("reference %q occurrence %d not found in unit %s", name, occurrence, unit.Name)
	return nil
}

func TestBinderDeclarationsPositionsAndTypes(t *testing.T) {
	obj := parseTestObject(t, semanticTableSrc)
	m := Bind(obj, nil)
	if m == nil || m.Symbols == nil {
		t.Fatal("Bind returned nil model")
	}
	raw := obj.Raw

	// Own fields and Option metadata with exact positions.
	q := m.Symbols.OwnFields["quantity"]
	if q == nil || q.Kind != SymField || q.Type.BaseType != "Decimal" {
		t.Fatalf("quantity field = %+v, want Decimal field", q)
	}
	if q.NameStart < 0 || raw[q.NameStart:q.NameEnd] != "Quantity" {
		t.Fatalf("quantity position = [%d,%d) slice %q", q.NameStart, q.NameEnd, raw[q.NameStart:q.NameEnd])
	}
	if got := m.DeclarationAt(q.NameStart); got != q {
		t.Fatalf("DeclarationAt(field) = %+v, want quantity field", got)
	}
	status := m.Symbols.OwnFields["status"]
	if status == nil || status.Type.BaseType != "Option" || len(status.Type.OptionValues) != 3 ||
		status.Type.OptionValues[0] != "Open" || status.Type.OptionValues[2] != "Closed" {
		t.Fatalf("status option field = %+v, options %v", status, status.Type.OptionValues)
	}
	dateFilter := m.Symbols.OwnFields["date filter"]
	if dateFilter == nil || raw[dateFilter.NameStart:dateFilter.NameEnd] != "Date Filter" {
		t.Fatalf("multi-word field position = [%d,%d) slice %q", dateFilter.NameStart, dateFilter.NameEnd, raw[dateFilter.NameStart:dateFilter.NameEnd])
	}

	// Globals and procedures with positions.
	grec := m.Symbols.Globals["globalrecg"]
	if grec == nil || grec.Kind != SymGlobalVar || grec.Type.BaseType != "Record" ||
		grec.Type.SubtypeID != 50100 || grec.Type.Schema == nil || !grec.Type.Schema.HasField("Quantity") {
		t.Fatalf("GlobalRecG symbol = %+v type %+v", grec, grec.Type)
	}
	if raw[grec.NameStart:grec.NameEnd] != "GlobalRecG" {
		t.Fatalf("GlobalRecG position slice = %q", raw[grec.NameStart:grec.NameEnd])
	}
	if got := m.DeclarationAt(grec.NameStart); got != grec {
		t.Fatalf("DeclarationAt(global) = %+v, want GlobalRecG", got)
	}
	makeRec := m.Symbols.Procs["makerec"]
	if makeRec == nil || makeRec.Kind != SymProcedure || !makeRec.Type.IsRecord() || makeRec.Type.SubtypeID != 50100 {
		t.Fatalf("MakeRec symbol = %+v type %+v", makeRec, makeRec.Type)
	}
	// E8.1 public signature (unnamed return type) is used.
	if _, ok := m.Symbols.PublicProcs["makerec"]; !ok {
		t.Fatal("MakeRec missing from E8.1 PublicProcs")
	}
	sig := m.Symbols.ProcSignatures["makerec"]
	if sig == nil || sig.ReturnType.BaseType != "Record" || sig.ReturnType.SubtypeID != 50100 {
		t.Fatalf("MakeRec signature = %+v", sig)
	}
	localMake := m.Symbols.ProcSignatures["localmake"]
	if localMake == nil || localMake.ReturnType.BaseType != "Record" || localMake.ReturnType.SubtypeID != 50100 {
		t.Fatalf("LocalMake signature = %+v", localMake)
	}

	// Procedure-local scope: params, named return value, locals and shadowing.
	useUnit := findUnit(t, m, "Use")
	if useUnit.ReturnType.BaseType != "Boolean" {
		t.Fatalf("Use ReturnType = %+v, want Boolean", useUnit.ReturnType)
	}
	useScope := useUnit.Scope
	ret := useScope.LookupLocal("result")
	if ret == nil || ret.Kind != SymReturnVar || ret.Type.BaseType != "Boolean" {
		t.Fatalf("named Return Value symbol = %+v", ret)
	}
	if raw[ret.NameStart:ret.NameEnd] != "Result" {
		t.Fatalf("return position = [%d,%d) slice %q", ret.NameStart, ret.NameEnd, raw[ret.NameStart:ret.NameEnd])
	}
	itemNo := useScope.LookupLocal("itemnop")
	if itemNo == nil || itemNo.Kind != SymParam || itemNo.IsVarParam || itemNo.Type.BaseType != "Code" || itemNo.Type.Length != 20 {
		t.Fatalf("ItemNoP param = %+v", itemNo)
	}
	target := useScope.LookupLocal("targetp")
	if target == nil || target.Kind != SymParam || !target.IsVarParam || target.Type.SubtypeID != 50100 {
		t.Fatalf("TargetP param = %+v", target)
	}
	recs := useScope.LookupLocal("recsl")
	if recs == nil || recs.Type.BaseType != "Record" || recs.Type.SubtypeID != 50100 || recs.Type.Schema == nil {
		t.Fatalf("RecsL array element type = %+v", recs)
	}

	// Local variable and WITH field resolution.
	firstLocalRec := unitRef(t, useUnit, "LocalRecL", 0)
	if firstLocalRec.Symbol != useScope.LookupLocal("localrecl") || firstLocalRec.Role != RefUnqualified {
		t.Fatalf("LocalRecL target reference = %+v", firstLocalRec)
	}
	// Inside WITH LocalRecL: Quantity is the own-table field.
	qtyWith := unitRef(t, useUnit, "Quantity", 0)
	if qtyWith.Symbol == nil || qtyWith.Symbol.Kind != SymField || qtyWith.Symbol.Name != "Quantity" ||
		qtyWith.Type.BaseType != "Decimal" || qtyWith.With == nil || qtyWith.With.Name != "LocalRecL" {
		t.Fatalf("WITH field Quantity = %+v (symbol %+v, with %+v)", qtyWith, qtyWith.Symbol, qtyWith.With)
	}
	if qtyWith.Symbol != q {
		t.Fatalf("WITH field symbol should be same own field %p, got %p", q, qtyWith.Symbol)
	}

	// Option field assignment and option value reference.
	for i := 0; i < 2; i++ {
		st := unitRef(t, useUnit, "Status", i)
		if st.Symbol != status || st.Type.BaseType != "Option" {
			t.Fatalf("Status[%d] = %+v", i, st)
		}
	}
	opt := unitRef(t, useUnit, "Open", 0)
	if opt.Role != RefOptionMember || opt.Symbol == nil || opt.Symbol.Kind != SymOptionValue ||
		opt.Symbol.Name != "Open" || opt.Type.BaseType != "Option" || len(opt.Type.OptionValues) != 3 {
		t.Fatalf("Status::Open reference = %+v (symbol %+v)", opt, opt.Symbol)
	}

	// Nested WITH target Rec (implicit own record) and field inside it.
	recRef := nthRef(t, m, "Rec", 2) // EXIT(Rec) in MakeRec/LocalMake, then WITH Rec.
	if recRef.Symbol == nil || recRef.Symbol.Kind != SymImplicitRecord || !recRef.Type.IsRecord() || recRef.Type.SubtypeID != 50100 {
		t.Fatalf("Rec reference = %+v (symbol %+v)", recRef, recRef.Symbol)
	}
	xrecRef := nthRef(t, m, "xRec", 0)
	if xrecRef.Symbol == nil || xrecRef.Symbol.Kind != SymImplicitRecord || !xrecRef.Type.IsRecord() || xrecRef.Type.SubtypeID != 50100 {
		t.Fatalf("xRec reference = %+v (symbol %+v)", xrecRef, xrecRef.Symbol)
	}
	if raw[makeRec.NameStart:makeRec.NameEnd] != "MakeRec" {
		t.Fatalf("MakeRec position slice = %q", raw[makeRec.NameStart:makeRec.NameEnd])
	}
	if unitRef(t, useUnit, "No.", 0).Symbol.Name != "No." {
		t.Fatalf("quoted field did not resolve")
	}

	// Array indexer and call-result typing.
	idxQty := unitRef(t, useUnit, "Quantity", 3) // RecsL[1].Quantity
	if idxQty.Symbol == nil || idxQty.Symbol.Name != "Quantity" || idxQty.Type.BaseType != "Decimal" ||
		idxQty.Receiver == nil || idxQty.Receiver.SubtypeID != 50100 || !idxQty.Receiver.Schema.HasField("Quantity") {
		t.Fatalf("indexed receiver field = %+v receiver %+v", idxQty, idxQty.Receiver)
	}
	callUnit := useUnit
	start := nthIndex(t, raw, "MakeRec().Quantity", 0)
	end := start + len("MakeRec().Quantity")
	typ := m.TypeOfExpression(callUnit.Scope, start, end)
	if typ.BaseType != "Decimal" || typ.FieldName != "Quantity" {
		t.Fatalf("TypeOfExpression(MakeRec().Quantity) = %+v, want Decimal Quantity", typ)
	}
	start = nthIndex(t, raw, "LocalMake(1).Quantity", 0)
	typ = m.TypeOfExpression(callUnit.Scope, start, start+len("LocalMake(1).Quantity"))
	if typ.BaseType != "Decimal" || typ.FieldName != "Quantity" {
		t.Fatalf("TypeOfExpression(LocalMake(1).Quantity) = %+v, want Decimal Quantity", typ)
	}
	start = nthIndex(t, raw, "RecsL[1].Quantity", 0)
	typ = m.TypeOfExpression(callUnit.Scope, start, start+len("RecsL[1].Quantity"))
	if typ.BaseType != "Decimal" || typ.FieldName != "Quantity" {
		t.Fatalf("TypeOfExpression(RecsL[1].Quantity) = %+v, want Decimal Quantity", typ)
	}

	// Named return value reference and unknown/comment handling.
	retRef := unitRef(t, useUnit, "Result", 0)
	if retRef.Symbol != ret || retRef.Symbol.Kind != SymReturnVar {
		t.Fatalf("Result reference = %+v symbol %+v", retRef, retRef.Symbol)
	}
	unknown := unitRef(t, useUnit, "UnknownL", 0)
	if unknown.Symbol != nil || unknown.Type.Known() || unknown.Builtin {
		t.Fatalf("UnknownL must be unresolved, got %+v", unknown)
	}
	for _, ref := range m.References {
		if strings.EqualFold(ref.Name, "GhostField") {
			t.Fatalf("comment identifier leaked into references: %+v", ref)
		}
	}

	// Local declarations shadow globals; names in different scopes keep
	// separate symbols and positions.
	globalCounter := m.Symbols.Globals["counterg"]
	shadowUnit := findUnit(t, m, "Shadow")
	shadowCounter := shadowUnit.Scope.LookupLocal("counterg")
	if globalCounter == nil || shadowCounter == nil || globalCounter == shadowCounter {
		t.Fatalf("shadowing symbols global=%p local=%p", globalCounter, shadowCounter)
	}
	if shadowCounter.Kind != SymLocalVar || raw[shadowCounter.NameStart:shadowCounter.NameEnd] != "CounterG" {
		t.Fatalf("shadow local symbol = %+v", shadowCounter)
	}
	shadowRefs := m.ReferencesFor(shadowCounter)
	if len(shadowRefs) != 2 {
		t.Fatalf("shadow local refs = %d, want 2: %+v", len(shadowRefs), shadowRefs)
	}
	for _, r := range shadowRefs {
		if r.Symbol != shadowCounter || r.Start < shadowUnit.Start || r.Start >= shadowUnit.End {
			t.Fatalf("shadow ref escaped scope: %+v", r)
		}
	}
	globalRefs := m.ReferencesFor(globalCounter)
	if len(globalRefs) != 2 { // UseGlobal: CounterG := CounterG + 1
		t.Fatalf("global refs = %d, want 2: %+v", len(globalRefs), globalRefs)
	}
	for _, r := range globalRefs {
		if r.Start < findUnit(t, m, "UseGlobal").Start {
			t.Fatalf("shadowed use bound to global: %+v", r)
		}
	}
	// Local variable shadows WITH field.
	fieldShadowUnit := findUnit(t, m, "FieldShadow")
	fieldShadowLocal := fieldShadowUnit.Scope.LookupLocal("quantity")
	if fieldShadowLocal == nil || fieldShadowLocal.Kind != SymLocalVar || fieldShadowLocal.Type.BaseType != "Integer" {
		t.Fatalf("FieldShadow local Quantity = %+v", fieldShadowLocal)
	}
	fsRef := unitRef(t, fieldShadowUnit, "Quantity", 0)
	if fsRef.Symbol != fieldShadowLocal || fsRef.Symbol == q {
		t.Fatalf("local Quantity must shadow WITH field, got %+v (symbol %+v)", fsRef, fsRef.Symbol)
	}
}

func findUnit(t *testing.T, m *Model, name string) *Unit {
	t.Helper()
	for _, u := range m.Units {
		if u.Kind == UnitProcedure && strings.EqualFold(u.Name, name) {
			return u
		}
	}
	t.Fatalf("unit %q not found", name)
	return nil
}

func TestBinderNestedWithScopeAndShadowing(t *testing.T) {
	ws := testWorkspace(t, semanticTableSrc, semanticTable2Src, semanticExtCUSrc)
	obj := parseTestObject(t, semanticConsumerSrc)
	m := Bind(obj, ws)
	raw := obj.Raw

	nested := findUnit(t, m, "Nested")

	// Nested WITH scopes: inner changes the active target, after END the outer
	// target is restored.
	outerPos := nthIndex(t, raw, "Quantity := 1", 0) + 1
	innerPos := nthIndex(t, raw, "Amount := Quantity", 0)
	afterPos := nthIndex(t, raw, "Quantity := ShadowL", 0)
	if w := m.WithAt(outerPos); w == nil || !w.Active || w.Name != "FirstRecG" || w.TableID != 50100 {
		t.Fatalf("outer WITH at %d = %+v", outerPos, w)
	}
	if w := m.WithAt(innerPos); w == nil || !w.Active || w.Name != "SecondRecG" || w.TableID != 50102 {
		t.Fatalf("inner WITH at %d = %+v", innerPos, w)
	}
	if w := m.WithAt(afterPos); w == nil || !w.Active || w.Name != "FirstRecG" || w.TableID != 50100 {
		t.Fatalf("outer WITH restore at %d = %+v", afterPos, w)
	}
	if len(nested.WithScopes) != 4 {
		t.Fatalf("Nested WITH scopes = %d, want 4 (nested pair + ExtCU + MissingRecG)", len(nested.WithScopes))
	}

	// Inner fields resolve on table 50102; a name missing from the inner table
	// falls back to the outer WITH field on table 50100; local param/local
	// shadows as expected.
	code10 := unitRef(t, nested, "Code10", 0)
	if code10.Symbol == nil || code10.Symbol.Name != "Code10" || code10.Type.BaseType != "Code" ||
		code10.Type.Schema == nil || code10.Type.Schema.TableID != 50102 {
		t.Fatalf("Code10 in inner WITH = %+v sym %+v", code10, code10.Symbol)
	}
	amount := unitRef(t, nested, "Amount", 0)
	if amount.Symbol == nil || amount.Type.BaseType != "Decimal" || amount.Type.Schema.TableID != 50102 {
		t.Fatalf("Amount in inner WITH = %+v", amount)
	}
	qtyInner := unitRef(t, nested, "Quantity", 1) // inside inner Amount := Quantity
	if qtyInner.Symbol == nil || qtyInner.Symbol.Name != "Quantity" || qtyInner.Type.BaseType != "Decimal" ||
		qtyInner.Type.Schema == nil || qtyInner.Type.Schema.TableID != 50100 {
		t.Fatalf("outer fallback Quantity in inner WITH = %+v sym %+v", qtyInner, qtyInner.Symbol)
	}
	shadowL := unitRef(t, nested, "ShadowL", 0)
	if shadowL.Symbol == nil || shadowL.Symbol.Kind != SymLocalVar || shadowL.Type.BaseType != "Decimal" {
		t.Fatalf("ShadowL use = %+v", shadowL)
	}

	// External public procedure resolved through the workspace index (WITH and
	// explicit receiver).
	extCU := m.Symbols.Globals["extcu"]
	if extCU == nil || extCU.Type.BaseType != "Codeunit" || extCU.Type.SubtypeID != 50200 ||
		extCU.Type.Schema == nil || !extCU.Type.Schema.HasProc("DoWork") {
		t.Fatalf("ExtCU type = %+v schema %+v", extCU.Type, extCU.Type.Schema)
	}
	doworkWith := unitRef(t, nested, "DoWork", 0)
	if doworkWith.Symbol == nil || doworkWith.Symbol.Kind != SymProcedure || !doworkWith.Symbol.IsExternal ||
		doworkWith.Symbol.Name != "DoWork" || doworkWith.Symbol.Owner == nil || doworkWith.Symbol.Owner.TableID != 50200 ||
		doworkWith.Role != RefCall || doworkWith.With == nil || doworkWith.With.Name != "ExtCU" {
		t.Fatalf("WITH ExtCU DoWork = %+v sym %+v", doworkWith, doworkWith.Symbol)
	}
	doworkQualified := unitRef(t, nested, "DoWork", 1)
	if doworkQualified.Symbol == nil || !doworkQualified.Symbol.IsExternal ||
		doworkQualified.Symbol.Owner == nil || doworkQualified.Symbol.Owner.TableID != 50200 ||
		doworkQualified.Role != RefCall {
		t.Fatalf("ExtCU.DoWork = %+v sym %+v", doworkQualified, doworkQualified.Symbol)
	}
	extQty := unitRef(t, nested, "Quantity", 3) // FirstRecG.Quantity := 1
	if extQty.Symbol == nil || extQty.Type.BaseType != "Decimal" || extQty.Type.Schema.TableID != 50100 {
		t.Fatalf("FirstRecG.Quantity member = %+v", extQty)
	}
	secondAmount := unitRef(t, nested, "Amount", 1) // SecondRecG.Amount := 2
	if secondAmount.Symbol == nil || secondAmount.Type.Schema.TableID != 50102 {
		t.Fatalf("SecondRecG.Amount member = %+v", secondAmount)
	}

	// Missing object / unknown WITH schema / unknown identifier / broken args.
	missingMarker := nthIndex(t, raw, "WITH MissingRecG", 0)
	missingPos := missingMarker + strings.Index(raw[missingMarker:], "Quantity := 1") + 1
	w := m.WithAt(missingPos)
	if w == nil || !w.Active || w.Schema != nil || w.TableID != 0 || w.Name != "MissingRecG" {
		t.Fatalf("missing object WITH = %+v", w)
	}
	unknownQty := m.ReferenceAt(missingPos)
	if unknownQty == nil || !strings.EqualFold(unknownQty.Name, "Quantity") || unknownQty.Symbol != nil || unknownQty.Type.Known() {
		t.Fatalf("unknown WITH field must be unresolved, got %+v", unknownQty)
	}
	unknownVar := nthRef(t, m, "UnknownVariable", 0)
	if unknownVar.Symbol != nil || unknownVar.Type.Known() {
		t.Fatalf("UnknownVariable must be unresolved, got %+v", unknownVar)
	}
	// The malformed call arguments and broken IF expression must not hang or
	// panic; identifiers outside the broken part still resolve.
	brokenUnit := findUnit(t, m, "BreakArgs")
	if len(brokenUnit.References) == 0 {
		t.Fatal("BreakArgs should still have references")
	}
	brokenCU := unitRef(t, brokenUnit, "ExtCU", 0)
	if brokenCU.Symbol != extCU {
		t.Fatalf("ExtCU in broken args = %+v", brokenCU)
	}

	// Local declaration shadows global variable.
	shadowing := findUnit(t, m, "Shadowing")
	localFirst := shadowing.Scope.LookupLocal("firstrecg")
	if localFirst == nil || localFirst.Kind != SymLocalVar || localFirst.Type.BaseType != "Integer" {
		t.Fatalf("Shadowing local FirstRecG = %+v", localFirst)
	}
	var shadowRef *Reference
	for _, r := range shadowing.References {
		if strings.EqualFold(r.Name, "FirstRecG") && r.Role == RefUnqualified {
			shadowRef = r
			break
		}
	}
	if shadowRef == nil || shadowRef.Symbol != localFirst {
		t.Fatalf("Shadowing use = %+v, want local %+v", shadowRef, localFirst)
	}
}

func TestBinderDataItemsSystemReceiversAndIndexImmutability(t *testing.T) {
	ws := testWorkspace(t, semanticTableSrc, semanticTable2Src, semanticExtCUSrc)
	report := parseTestObject(t, semanticReportSrc)
	beforeObjects := len(ws.ListObjects())
	tableBefore := ws.LookupObject("Table", 50100)
	m := Bind(report, ws)
	raw := report.Raw

	item := m.Symbols.DataItems["itemlbl"]
	if item == nil || item.Kind != SymDataItem || !item.Type.IsRecord() || item.Type.SubtypeID != 50100 ||
		item.Type.Schema == nil || !item.Type.Schema.HasField("Quantity") {
		t.Fatalf("DataItem ItemLbl = %+v type %+v", item, item.Type)
	}
	if raw[item.NameStart:item.NameEnd] != "ItemLbl" {
		t.Fatalf("DataItem position = [%d,%d) slice %q", item.NameStart, item.NameEnd, raw[item.NameStart:item.NameEnd])
	}
	itemRef := nthRef(t, m, "ItemLbl", 0)
	if itemRef.Symbol != item {
		t.Fatalf("ItemLbl reference = %+v, want symbol %+v", itemRef, item)
	}
	var fieldQty *Reference
	for _, r := range m.References {
		if r.Role == RefMember && strings.EqualFold(r.Name, "Quantity") && r.Receiver != nil && r.Receiver.SubtypeID == 50100 {
			fieldQty = r
			break
		}
	}
	if fieldQty == nil || fieldQty.Type.BaseType != "Decimal" {
		t.Fatalf("report ItemLbl.Quantity member = %+v", fieldQty)
	}
	currReport := nthRef(t, m, "CurrReport", 0)
	if currReport.Symbol == nil || currReport.Symbol.Kind != SymSystemObject || currReport.Type.BaseType != "CurrReport" {
		t.Fatalf("CurrReport = %+v", currReport)
	}
	currPage := nthRef(t, m, "CurrPage", 0)
	if currPage.Symbol == nil || currPage.Type.BaseType != "CurrPage" {
		t.Fatalf("CurrPage = %+v", currPage)
	}
	page := nthRef(t, m, "PAGE", 0)
	if page.Symbol == nil || page.Symbol.Kind != SymSystemObject || page.Type.BaseType != "Page" {
		t.Fatalf("PAGE = %+v", page)
	}
	var pageRun *Reference
	for _, r := range m.References {
		if strings.EqualFold(r.Name, "RUNMODAL") && r.Receiver != nil && r.Receiver.BaseType == "Page" {
			pageRun = r
			break
		}
	}
	if pageRun == nil {
		t.Fatal("PAGE.RUNMODAL receiver type not recorded")
	}

	// Workspace index must not be mutated by binding/reading.
	if got := len(ws.ListObjects()); got != beforeObjects {
		t.Fatalf("workspace object count changed: %d -> %d", beforeObjects, got)
	}
	tableAfter := ws.LookupObject("Table", 50100)
	if tableBefore != tableAfter || len(tableAfter.Fields) != 4 || tableAfter.HasField("Worker Version") {
		t.Fatalf("workspace table schema changed: before=%p after=%p", tableBefore, tableAfter)
	}
	if !tableAfter.HasField("Quantity") || !tableAfter.HasProc("MakeRec") {
		t.Fatal("workspace schema lost expected field/procedure")
	}
	if tableAfter.HasProc("LocalMake") || tableAfter.HasProc("Hidden") {
		t.Fatal("local procedures leaked into workspace public procedures")
	}
}

func TestBindTreeReusesSafeCSTTokens(t *testing.T) {
	obj := parseTestObject(t, semanticTableSrc)
	tree := syntax.Parse([]byte(obj.Raw))
	plain := Bind(obj, nil)
	viaTree := BindTree(tree, obj, nil)
	if len(plain.References) != len(viaTree.References) {
		t.Fatalf("reference count differs: plain=%d tree=%d", len(plain.References), len(viaTree.References))
	}
	for i := range plain.References {
		a, b := plain.References[i], viaTree.References[i]
		if a.Name != b.Name || a.Start != b.Start || a.End != b.End || a.Role != b.Role ||
			a.Type.BaseType != b.Type.BaseType || a.Type.FieldName != b.Type.FieldName {
			t.Fatalf("ref[%d] differs: plain=%+v tree=%+v", i, a, b)
		}
		if (a.Symbol == nil) != (b.Symbol == nil) {
			t.Fatalf("ref[%d] symbol nil mismatch: plain=%+v tree=%+v", i, a.Symbol, b.Symbol)
		}
		if a.Symbol != nil && (a.Symbol.Kind != b.Symbol.Kind || a.Symbol.Name != b.Symbol.Name) {
			t.Fatalf("ref[%d] symbol differs: plain=%+v tree=%+v", i, a.Symbol, b.Symbol)
		}
	}
	// CST token parity with the semantic fragment scanner on a valid code body.
	unit := findUnit(t, viaTree, "Use")
	toks := viaTree.TokensRelative(unit.BodyStart, unit.BodyEnd)
	want := cal.Lex(obj.Raw[unit.BodyStart:unit.BodyEnd])
	if len(toks) != len(want) {
		t.Fatalf("CST token count %d, cal.Lex %d", len(toks), len(want))
	}
	for i := range toks {
		if toks[i].Kind != want[i].Kind || toks[i].Start != want[i].Start || toks[i].End != want[i].End ||
			toks[i].Line != want[i].Line || toks[i].Text != want[i].Text {
			t.Fatalf("token[%d] differs: got %+v want %+v", i, toks[i], want[i])
		}
	}
}

func TestBinderConcurrentReuse(t *testing.T) {
	ws := testWorkspace(t, semanticTableSrc, semanticTable2Src, semanticExtCUSrc)
	obj := parseTestObject(t, semanticConsumerSrc)
	m := Bind(obj, ws)
	raw := obj.Raw
	callStart := nthIndex(t, raw, "FirstRecG.Quantity", 0)
	unit := findUnit(t, m, "Nested")
	refOffset := unitRef(t, unit, "Quantity", 0).Start // inside WITH FirstRecG in Nested
	_ = raw
	sym := m.Symbols.Globals["firstrecg"]
	if sym == nil {
		t.Fatal("FirstRecG global missing")
	}
	ref := m.ReferenceAt(refOffset)
	if ref == nil || ref.Symbol == nil || ref.Symbol.Name != "Quantity" || ref.Type.BaseType != "Decimal" {
		t.Fatalf("baseline reference = %+v", ref)
	}

	var wg sync.WaitGroup
	errs := make(chan string, 64)
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 100; i++ {
				if got := m.ReferenceAt(refOffset); got == nil || got.Symbol == nil || got.Symbol.Name != "Quantity" || got.Type.BaseType != "Decimal" {
					errs <- "concurrent ReferenceAt mismatch"
					return
				}
				if got := m.TypeOfExpression(unit.Scope, callStart, callStart+len("FirstRecG.Quantity")); got.BaseType != "Decimal" {
					errs <- "concurrent TypeOfExpression mismatch"
					return
				}
				if got := m.DeclarationAt(sym.NameStart); got != sym {
					errs <- "concurrent DeclarationAt mismatch"
					return
				}
				if got := m.WithAt(refOffset); got == nil || got.Name != "FirstRecG" {
					errs <- "concurrent WithAt mismatch"
					return
				}
				if toks := m.TokensRelative(unit.BodyStart, unit.BodyEnd); len(toks) == 0 {
					errs <- "concurrent TokensRelative empty"
					return
				}
				if refs := m.ReferencesFor(sym); len(refs) < 2 {
					errs <- "concurrent ReferencesFor unexpected"
					return
				}
			}
		}()
	}
	// Concurrent Bind calls on the same frozen workspace index.
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 10; i++ {
				o := parseTestObject(t, semanticConsumerSrc)
				mm := Bind(o, ws)
				if len(mm.References) != len(m.References) {
					errs <- "concurrent Bind reference count mismatch"
					return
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

func TestSemanticCommentsAndBrokenInputsNegative(t *testing.T) {
	// Unknown identifier, missing object reference, comment-only identifier,
	// and broken call arguments in one object.
	src := `OBJECT Codeunit 50130 Negative
{
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE P@1();
    VAR
      MissingL@1000 : Record 99999;
      CommentOnlyL@1001 : Integer;
    BEGIN
      // CommentOnlyL MissingL.Unknown
      { nested { CommentOnlyL } }
      MESSAGE('CommentOnlyL');
      MissingL.Unknown;
      UnknownL := (MissingL.Unknown + ;
      OtherL.F( , );
    END;

    BEGIN
    END.
  }
}
`
	obj := parseTestObject(t, src)
	m := Bind(obj, nil)
	for _, ref := range m.References {
		if strings.EqualFold(ref.Name, "CommentOnlyL") {
			t.Fatalf("comment/string leaked: %+v", ref)
		}
	}
	pUnit := findUnit(t, m, "P")
	missing := pUnit.Scope.LookupLocal("missingl")
	if missing == nil || missing.Type.SubtypeID != 99999 || missing.Type.Schema != nil {
		t.Fatalf("missing object var = %+v", missing)
	}
	missingRef := nthRef(t, m, "MissingL", 0)
	if missingRef.Symbol == nil || missingRef.Symbol != missing || missingRef.Type.SubtypeID != 99999 || missingRef.Type.Schema != nil {
		t.Fatalf("MissingL ref = %+v", missingRef)
	}
	// Member access on an unresolved object schema is unresolved.
	var missingMember *Reference
	for _, r := range m.References {
		if r.Role == RefMember && strings.EqualFold(r.Name, "Unknown") && r.Receiver != nil && r.Receiver.SubtypeID == 99999 {
			missingMember = r
			break
		}
	}
	if missingMember == nil || missingMember.Symbol != nil || missingMember.Type.Known() {
		t.Fatalf("member of missing object = %+v", missingMember)
	}
	unknown := nthRef(t, m, "UnknownL", 0)
	if unknown.Symbol != nil || unknown.Type.Known() {
		t.Fatalf("UnknownL = %+v", unknown)
	}
	// Malformed expression/call still produces a bounded reference set.
	if len(m.References) == 0 || len(m.References) > 100 {
		t.Fatalf("unexpected reference count on broken input: %d", len(m.References))
	}
}

func TestSemanticTableSchemaExternalFieldLookupAndNoSelfMutation(t *testing.T) {
	ws := testWorkspace(t, semanticTableSrc, semanticTable2Src, semanticExtCUSrc)
	consumer := parseTestObject(t, semanticConsumerSrc)
	// Query the same schema concurrently through Bind and direct lookups.
	schema := ws.LookupObject("Table", 50102)
	if schema == nil || !schema.HasField("Amount") || schema.HasProc("Anything") {
		t.Fatalf("external schema = %+v", schema)
	}
	m := Bind(consumer, ws)
	// Verify path-independent self lookup does not write into ws and that two
	// binds reuse the same immutable schema pointer.
	m2 := Bind(consumer, ws)
	q1 := m.Symbols.Globals["secondrecg"].Type.Schema
	q2 := m2.Symbols.Globals["secondrecg"].Type.Schema
	if q1 == nil || q1 != q2 || q1 != schema {
		t.Fatalf("schema pointers differ: q1=%p q2=%p ws=%p", q1, q2, schema)
	}
	if len(ws.ListObjects()) != 3 {
		t.Fatalf("workspace mutated: %v", ws.ListObjects())
	}
}

func TestUnqualifiedRefsAndTokenizeCode(t *testing.T) {
	body := "BEGIN\n  TotalL := Quantity + Rec.Quantity;\n  // GhostL\n  MESSAGE('StringL');\n  Status::Open;\nEND;"
	refs := UnqualifiedRefs(body)
	want := []string{"totall", "quantity", "status"}
	for _, w := range want {
		if !refs[w] {
			t.Errorf("UnqualifiedRefs missing %q: %v", w, refs)
		}
	}
	for _, unwanted := range []string{"ghostl", "stringl", "open"} {
		if refs[unwanted] {
			t.Errorf("UnqualifiedRefs must not contain %q: %v", unwanted, refs)
		}
	}
	// TokenizeCode must match cal.Lex on a fragment including nested block
	// comments and escaped quotes.
	frag := "  A := \"Quoted \"\"Name\"\"\" + 10D; { outer { inner } } // tail\r\n"
	got := TokenizeCode(frag)
	wantToks := cal.Lex(frag)
	if len(got) != len(wantToks) {
		t.Fatalf("token count %d != %d", len(got), len(wantToks))
	}
	for i := range got {
		if got[i] != wantToks[i] {
			t.Fatalf("token %d = %+v, want %+v", i, got[i], wantToks[i])
		}
	}
}

func TestExternalReturnTypesAndOptions(t *testing.T) {
	ws := testWorkspace(t, semanticTableSrc, semanticExtCUSrc)
	src := strings.Replace(semanticConsumerSrc, "FirstRecG.Quantity := 1;", `FirstRecG.Quantity := 1;
      FirstRecG.MakeRec().Status := FirstRecG.Status::Released;
      FirstRecG.Status := FirstRecG.Status::Missing;
      ExtCU.Hidden();`, 1)
	obj := parseTestObject(t, src)
	for _, m := range []*Model{Bind(obj, ws), BindTree(syntax.Parse([]byte(obj.Raw)), obj, ws)} {
		for _, name := range []string{"DoWork", "MakeRec", "Status"} {
			r := nthRef(t, m, name, 0)
			if r.Symbol == nil || !r.Symbol.IsExternal || len(m.ReferencesFor(r.Symbol)) != len(namedRefs(m, name)) {
				t.Fatalf("inconsistent external references for %s: %+v", name, r)
			}
		}
		for i := 0; i < 2; i++ {
			if got := nthRef(t, m, "DoWork", i).Type.BaseType; got != "Boolean" {
				t.Fatalf("DoWork #%d returned %q", i, got)
			}
		}
		for expr, want := range map[string]string{"ExtCU.DoWork(1)": "Boolean", "FirstRecG.MakeRec()": "Record", "FirstRecG.MakeRec().Status": "Option", "ExtCU.Hidden()": ""} {
			start := nthIndex(t, obj.Raw, expr, 0)
			got := m.TypeOfExpression(nil, start, start+len(expr))
			if got.BaseType != want || (want == "Record" && got.SubtypeID != 50100) {
				t.Fatalf("%s = %+v", expr, got)
			}
		}
		if r := nthRef(t, m, "Released", 0); r.Symbol == nil || r.Symbol.Kind != SymOptionValue || strings.Join(r.Type.OptionValues, ",") != "Open,Released,Closed" {
			t.Fatalf("external option = %+v", r)
		}
		for _, name := range []string{"Missing", "Hidden"} {
			if r := nthRef(t, m, name, 0); r.Symbol != nil {
				t.Fatalf("unexpected %s symbol: %+v", name, r.Symbol)
			}
		}
	}
}

func TestVariableUsesShadowing(t *testing.T) {
	obj := parseTestObject(t, semanticConsumerSrc)
	uses := NewVariableUses(obj)
	for _, p := range obj.CodeSection().Procedures {
		if p.Name != "Shadowing" {
			continue
		}
		start, end := obj.Code.StartOffset+p.BodyStart, obj.Code.StartOffset+p.BodyEnd
		if !uses.Body(start, end)["firstrecg"] {
			t.Fatal("missing local use")
		}
		used := map[string]bool{}
		uses.AddGlobals(used, start, end, p.Params, p.ReturnVar, p.LocalVars)
		if used["firstrecg"] {
			t.Fatal("shadowed global marked used")
		}
		return
	}
	t.Fatal("missing Shadowing test procedure")
}

func TestSourceTableFields(t *testing.T) {
	ws := testWorkspace(t, semanticTableSrc)
	obj := parseTestObject(t, `OBJECT Page 50150 Item Card
{
  PROPERTIES
  {
    SourceTable=Table50100;
  }
  CODE
  {
    PROCEDURE RunIt@1();
    BEGIN
      Quantity := Rec.Quantity + xRec.Quantity;
      Status := Status::Open;
    END;

    BEGIN
    END.
  }
}
`)
	m := Bind(obj, ws)
	first := nthRef(t, m, "Quantity", 0)
	if first.Type.BaseType != "Decimal" || len(m.ReferencesFor(first.Symbol)) != 3 {
		t.Fatalf("implicit field and Rec/xRec disagree: %+v", first)
	}
	if opt := nthRef(t, m, "Open", 0); opt.Symbol == nil || opt.Symbol.Kind != SymOptionValue {
		t.Fatalf("implicit source table option: %+v", opt)
	}
}
