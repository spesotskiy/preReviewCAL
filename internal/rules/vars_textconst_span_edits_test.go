package rules

import (
	"strings"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/objectfile"
)

func spanTestParse(t *testing.T, src string) *objectfile.ObjectFile {
	t.Helper()
	obj, err := objectfile.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	return obj
}

func spanEditMustLine(t *testing.T, src, substr string) int {
	t.Helper()
	for i, line := range strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n") {
		if strings.Contains(line, substr) {
			return i + 1
		}
	}
	t.Fatalf("line containing %q not found", substr)
	return 0
}

// assertGranularCodeSpanEdits verifies the granular CODE SpanEdit contract:
// non-empty, sorted, in bounds, non-overlapping, never covering the whole CODE
// section, and never overlapping any listed clean procedure.
func assertGranularCodeSpanEdits(t *testing.T, obj *objectfile.ObjectFile, edits []objectfile.SpanEdit, cleanProcIdx ...int) {
	t.Helper()
	if len(edits) == 0 {
		t.Fatalf("expected granular SpanEdits, got none")
	}
	assertValidSpanEdits(t, obj.Raw, edits)
	if obj.Code == nil {
		t.Fatalf("expected parsed CODE section")
	}
	codeStart := obj.Code.StartOffset
	codeEnd := obj.Code.EndOffset
	cs := obj.CodeSection()
	for _, idx := range cleanProcIdx {
		if idx < 0 || idx >= len(cs.Procedures) {
			t.Fatalf("clean procedure index %d out of range", idx)
		}
		clean := cs.Procedures[idx]
		cleanStart := codeStart + clean.StartOffset
		cleanEnd := codeStart + clean.EndOffset
		for _, ed := range edits {
			if rangesOverlap(ed.Start, ed.End, cleanStart, cleanEnd) {
				t.Fatalf("clean procedure %q [%d,%d) is covered by edit %+v",
					clean.Name, cleanStart, cleanEnd, ed)
			}
		}
	}
	for _, ed := range edits {
		if ed.Start <= codeStart && ed.End >= codeEnd {
			t.Fatalf("SpanEdit %+v covers the whole CODE section [%d,%d)", ed, codeStart, codeEnd)
		}
	}
}

const cal001SpanFixture = `OBJECT Codeunit 50110 CAL001 Span Edits
{
  OBJECT-PROPERTIES
  {
    Date=18.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    VAR
      GlobalKeep@1000 : Integer;

    PROCEDURE FirstProc@1();
    VAR
      UnusedL@1000 : Integer;
      UsedL@1001 : Integer;
    BEGIN
      UsedL := 1;
    END;

    PROCEDURE CleanProc@2();
    BEGIN
      GlobalKeep := 2;
    END;

    PROCEDURE LastProc@3();
    VAR
      DeadA@1000 : Integer;
      DeadB@1001 : Text;
    BEGIN
      GlobalKeep := 3;
    END;

    BEGIN
    END.
  }
}
`

const cal001SpanExpected = `OBJECT Codeunit 50110 CAL001 Span Edits
{
  OBJECT-PROPERTIES
  {
    Date=18.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    VAR
      GlobalKeep@1000 : Integer;

    PROCEDURE FirstProc@1();
    VAR
      UsedL@1001 : Integer;
    BEGIN
      UsedL := 1;
    END;

    PROCEDURE CleanProc@2();
    BEGIN
      GlobalKeep := 2;
    END;

    PROCEDURE LastProc@3();
    BEGIN
      GlobalKeep := 3;
    END;

    BEGIN
    END.
  }
}
`

func TestVarsTextConstSpanEditsCAL001Granular(t *testing.T) {
	cfg := config.Default()
	obj := spanTestParse(t, cal001SpanFixture)
	edits, diags := runUnusedLocalVarRule(obj, cfg, diffscope.FullFileScope())
	assertGranularCodeSpanEdits(t, obj, edits, 1)
	if len(edits) != 2 {
		t.Fatalf("want 2 granular CAL001 SpanEdits, got %d: %+v", len(edits), edits)
	}
	if len(diags) != 3 {
		t.Fatalf("want 3 CAL001 removal diagnostics, got %+v", diags)
	}
	got := string(obj.ApplyEdits(edits))
	if got != cal001SpanExpected {
		t.Fatalf("CAL001 granular output mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", got, cal001SpanExpected)
	}
}

const cal002SpanFixture = `OBJECT Codeunit 50111 CAL002 Span Edits
{
  OBJECT-PROPERTIES
  {
    Date=18.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    VAR
      UnusedGlobal@1000 : Integer;
      UsedGlobal@1001 : Integer;
      UnusedText@1002 : Text;

    PROCEDURE FirstProc@1();
    BEGIN
      UsedGlobal := 1;
    END;

    PROCEDURE CleanProc@2();
    BEGIN
      UsedGlobal := 2;
    END;

    PROCEDURE LastProc@3();
    BEGIN
      UsedGlobal := 3;
    END;

    BEGIN
    END.
  }
}
`

const cal002SpanExpected = `OBJECT Codeunit 50111 CAL002 Span Edits
{
  OBJECT-PROPERTIES
  {
    Date=18.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    VAR
      UsedGlobal@1001 : Integer;

    PROCEDURE FirstProc@1();
    BEGIN
      UsedGlobal := 1;
    END;

    PROCEDURE CleanProc@2();
    BEGIN
      UsedGlobal := 2;
    END;

    PROCEDURE LastProc@3();
    BEGIN
      UsedGlobal := 3;
    END;

    BEGIN
    END.
  }
}
`

func TestVarsTextConstSpanEditsCAL002Granular(t *testing.T) {
	cfg := config.Default()
	obj := spanTestParse(t, cal002SpanFixture)
	edits, diags := runUnusedGlobalVarRule(obj, cfg)
	assertGranularCodeSpanEdits(t, obj, edits, 1)
	if len(edits) != 2 {
		t.Fatalf("want 2 granular CAL002 SpanEdits, got %d: %+v", len(edits), edits)
	}
	if len(diags) != 2 {
		t.Fatalf("want 2 CAL002 removal diagnostics, got %+v", diags)
	}
	got := string(obj.ApplyEdits(edits))
	if got != cal002SpanExpected {
		t.Fatalf("CAL002 granular output mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", got, cal002SpanExpected)
	}
}

const cal004SpanFixture = `OBJECT Codeunit 50112 CAL004 Span Edits
{
  OBJECT-PROPERTIES
  {
    Date=18.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    VAR
      ExistingGlobal@1000 : TextConst 'ENU=Existing text;RUS=Existing text';

    PROCEDURE FirstProc@1();
    VAR
      ErrTextL@1000 : TextConst 'ENU=First error text;RUS=First error text';
    BEGIN
      ERROR(ErrTextL);
    END;

    PROCEDURE CleanProc@2();
    BEGIN
      MESSAGE('clean');
    END;

    PROCEDURE LastProc@3();
    VAR
      InfoTextL@1000 : TextConst 'ENU=Last info text;RUS=Last info text';
    BEGIN
      MESSAGE(InfoTextL);
    END;

    BEGIN
    END.
  }
}
`

const cal004SpanExpected = `OBJECT Codeunit 50112 CAL004 Span Edits
{
  OBJECT-PROPERTIES
  {
    Date=18.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    VAR
      ExistingGlobal@1000 : TextConst 'ENU=Existing text;RUS=Existing text';
      ErrText@1001 : TextConst 'ENU=First error text;RUS=First error text';
      InfoText@1002 : TextConst 'ENU=Last info text;RUS=Last info text';

    PROCEDURE FirstProc@1();
    BEGIN
      ERROR(ErrText);
    END;

    PROCEDURE CleanProc@2();
    BEGIN
      MESSAGE('clean');
    END;

    PROCEDURE LastProc@3();
    BEGIN
      MESSAGE(InfoText);
    END;

    BEGIN
    END.
  }
}
`

func TestVarsTextConstSpanEditsCAL004Granular(t *testing.T) {
	cfg := config.Default()
	obj := spanTestParse(t, cal004SpanFixture)
	edits, diags := runLocalTextConstRule(obj, cfg, diffscope.FullFileScope())
	assertGranularCodeSpanEdits(t, obj, edits, 1)
	// Global insertion + per-procedure VAR deletion and body rename edits.
	if len(edits) != 5 {
		t.Fatalf("want 5 granular CAL004 SpanEdits, got %d: %+v", len(edits), edits)
	}
	if len(diags) != 2 {
		t.Fatalf("want 2 CAL004 move diagnostics, got %+v", diags)
	}
	got := string(obj.ApplyEdits(edits))
	if got != cal004SpanExpected {
		t.Fatalf("CAL004 granular output mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", got, cal004SpanExpected)
	}
}

const cal006SpanFixture = `OBJECT Codeunit 50113 CAL006 Span Edits
{
  OBJECT-PROPERTIES
  {
    Date=18.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    VAR
      ExistingGlobal@1000 : Integer;

    PROCEDURE FirstProc@1(ValueP@1000 : Integer);
    BEGIN
      MESSAGE('First message %1', ValueP);
    END;

    PROCEDURE CleanProc@2();
    BEGIN
      ExistingGlobal := 2;
    END;

    PROCEDURE LastProc@3(OtherP@1000 : Integer);
    BEGIN
      ERROR('Last error %1', OtherP);
    END;

    BEGIN
    END.
  }
}
`

const cal006SpanExpected = `OBJECT Codeunit 50113 CAL006 Span Edits
{
  OBJECT-PROPERTIES
  {
    Date=18.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    VAR
      ExistingGlobal@1000 : Integer;
      TextConst1Msg@1001 : TextConst 'ENU=First message %1;RUS=First message %1';
      TextConst2Err@1002 : TextConst 'ENU=Last error %1;RUS=Last error %1';

    PROCEDURE FirstProc@1(ValueP@1000 : Integer);
    BEGIN
      MESSAGE(TextConst1Msg, ValueP);
    END;

    PROCEDURE CleanProc@2();
    BEGIN
      ExistingGlobal := 2;
    END;

    PROCEDURE LastProc@3(OtherP@1000 : Integer);
    BEGIN
      ERROR(TextConst2Err, OtherP);
    END;

    BEGIN
    END.
  }
}
`

func TestVarsTextConstSpanEditsCAL006Granular(t *testing.T) {
	cfg := config.Default()
	obj := spanTestParse(t, cal006SpanFixture)
	edits, diags := runHardcodedTextConstRule(obj, cfg, diffscope.FullFileScope())
	assertGranularCodeSpanEdits(t, obj, edits, 1)
	// Global declaration insertion + one SpanEdit per replaced string literal.
	if len(edits) != 3 {
		t.Fatalf("want 3 granular CAL006 SpanEdits, got %d: %+v", len(edits), edits)
	}
	if len(diags) != 1 || diags[0].Rule != config.RuleHardcodedTextConst {
		t.Fatalf("want 1 CAL006 summary diagnostic, got %+v", diags)
	}
	got := string(obj.ApplyEdits(edits))
	if got != cal006SpanExpected {
		t.Fatalf("CAL006 granular output mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", got, cal006SpanExpected)
	}
}

const pass9SpanFixture = `OBJECT Codeunit 50114 Pass9 Span Edits
{
  OBJECT-PROPERTIES
  {
    Date=18.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE Main@1();
    BEGIN
      MESSAGE('main');
    END;

    LOCAL PROCEDURE DeadFirst@2();
    BEGIN
    END;

    PROCEDURE CleanProc@3();
    BEGIN
      MESSAGE('clean');
    END;

    LOCAL PROCEDURE DeadLast@4();
    VAR
      Unused@1000 : Integer;
    BEGIN
      // dead comment
    END;

    BEGIN
    END.
  }
}
`

const pass9SpanExpected = `OBJECT Codeunit 50114 Pass9 Span Edits
{
  OBJECT-PROPERTIES
  {
    Date=18.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE Main@1();
    BEGIN
      MESSAGE('main');
    END;

    PROCEDURE CleanProc@3();
    BEGIN
      MESSAGE('clean');
    END;

    BEGIN
    END.
  }
}
`

func TestVarsTextConstSpanEditsPass9Granular(t *testing.T) {
	cfg := config.Default()
	obj := spanTestParse(t, pass9SpanFixture)
	edits, diags, removed := runEmptyTriggersAndProcsRule(obj, cfg, diffscope.FullFileScope())
	if !removed {
		t.Fatalf("expected removedLocalProcs=true")
	}
	assertGranularCodeSpanEdits(t, obj, edits, 2)
	if len(edits) != 2 {
		t.Fatalf("want 2 granular Pass 9 deletion SpanEdits, got %d: %+v", len(edits), edits)
	}
	if len(diags) != 2 {
		t.Fatalf("want 2 local-procedure removal diagnostics, got %+v", diags)
	}
	got := string(obj.ApplyEdits(edits))
	if got != pass9SpanExpected {
		t.Fatalf("Pass 9 granular output mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", got, pass9SpanExpected)
	}
}

// Pass 9 with a true multi-iteration cascade: Wrapper references HelperP via
// its local VAR name, so Wrapper is removed first and HelperP becomes
// unreferenced in the next iteration. Granular deletions still map back to the
// original CODE byte offsets exactly.
func TestVarsTextConstSpanEditsPass9CascadingGranular(t *testing.T) {
	src := `OBJECT Codeunit 50115 Pass9 Cascade Span Edits
{
  OBJECT-PROPERTIES
  {
    Date=18.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE Main@1();
    BEGIN
      MESSAGE('main');
    END;

    LOCAL PROCEDURE Wrapper@2();
    VAR
      HelperP@1000 : Integer;
    BEGIN
    END;

    PROCEDURE CleanProc@3();
    BEGIN
      MESSAGE('clean');
    END;

    LOCAL PROCEDURE HelperP@4();
    BEGIN
    END;

    BEGIN
    END.
  }
}
`
	expected := `OBJECT Codeunit 50115 Pass9 Cascade Span Edits
{
  OBJECT-PROPERTIES
  {
    Date=18.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE Main@1();
    BEGIN
      MESSAGE('main');
    END;

    PROCEDURE CleanProc@3();
    BEGIN
      MESSAGE('clean');
    END;

    BEGIN
    END.
  }
}
`
	cfg := config.Default()
	obj := spanTestParse(t, src)
	edits, diags, removed := runEmptyTriggersAndProcsRule(obj, cfg, diffscope.FullFileScope())
	if !removed {
		t.Fatalf("expected cascading removal removedLocalProcs=true")
	}
	assertGranularCodeSpanEdits(t, obj, edits, 2)
	if len(edits) != 2 {
		t.Fatalf("want 2 granular deletion SpanEdits for cascade, got %d: %+v", len(edits), edits)
	}
	if len(diags) != 2 {
		t.Fatalf("want 2 removal diagnostics for cascade, got %+v", diags)
	}
	got := string(obj.ApplyEdits(edits))
	if got != expected {
		t.Fatalf("Pass 9 cascade granular output mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", got, expected)
	}
}

const combinedSpanFixture = `OBJECT Codeunit 50116 Span Combined OriginalLine
{
  OBJECT-PROPERTIES
  {
    Date=18.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    VAR
      UnusedGlobal@1000 : Integer;
      UsedGlobal@1001 : Integer;

    PROCEDURE FirstProc@1(ValueP@1000 : Integer);
    VAR
      UnusedLocal@1000 : Integer;
      ErrTextL@1001 : TextConst 'ENU=Wrong value %1;RUS=Wrong value %1';
    BEGIN
      IF ValueP < 0 THEN
        ERROR(ErrTextL);
      MESSAGE('Value received %1', ValueP);
      UsedGlobal := UsedGlobal + 1;
    END;

    PROCEDURE CleanProc@2();
    BEGIN
      UsedGlobal := 2;
    END;

    PROCEDURE LastProc@3();
    VAR
      Item@1000 : Record 27;
    BEGIN
      Item.SETRANGE("No.", 'A..Z');
    END;

    BEGIN
    END.
  }
}
`

const combinedSpanExpected = `OBJECT Codeunit 50116 Span Combined OriginalLine
{
  OBJECT-PROPERTIES
  {
    Date=18.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    VAR
      UsedGlobal@1001 : Integer;
      ErrText@1002 : TextConst 'ENU=Wrong value %1;RUS=Wrong value %1';
      TextConst1Msg@1003 : TextConst 'ENU=Value received %1;RUS=Value received %1';

    PROCEDURE FirstProc@1(ValueP@1000 : Integer);
    BEGIN
      IF ValueP < 0 THEN
        ERROR(ErrText);
      MESSAGE(TextConst1Msg, ValueP);
      UsedGlobal := UsedGlobal + 1;
    END;

    PROCEDURE CleanProc@2();
    BEGIN
      UsedGlobal := 2;
    END;

    PROCEDURE LastProc@3();
    VAR
      Item@1000 : Record 27;
    BEGIN
      Item.SETRANGE("No.", 'A..Z');
    END;

    BEGIN
    END.
  }
}
`

func TestVarsTextConstSpanEditsCombinedOriginalLine(t *testing.T) {
	cfg := config.AllDisabled()
	for _, code := range []string{
		config.RuleUnusedLocalVar,
		config.RuleUnusedGlobalVar,
		config.RuleLocalTextConst,
		config.RuleHardcodedTextConst,
		config.RuleSetRangeFilter,
	} {
		cfg.SetRuleEnabled(code, true)
	}
	ws := testWorkspace(t)
	res, err := Process([]byte(combinedSpanFixture), cfg, ws)
	if err != nil {
		t.Fatalf("Process failed: %v", err)
	}
	if string(res.Output) != combinedSpanExpected {
		t.Fatalf("combined granular output mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s",
			string(res.Output), combinedSpanExpected)
	}

	wantLine := spanEditMustLine(t, combinedSpanExpected, "SETRANGE")
	wantOrigLine := spanEditMustLine(t, combinedSpanFixture, "SETRANGE")
	var got *Diagnostic
	for i := range res.Diagnostics {
		if res.Diagnostics[i].Rule == config.RuleSetRangeFilter {
			d := res.Diagnostics[i]
			got = &d
			break
		}
	}
	if got == nil {
		t.Fatalf("expected CAL053 Pass 10 diagnostic, got %+v", res.Diagnostics)
	}
	if got.Line != wantLine {
		t.Fatalf("CAL053 Line=%d, want output line %d", got.Line, wantLine)
	}
	if got.OriginalLine != wantOrigLine {
		t.Fatalf("CAL053 OriginalLine=%d, want original line %d", got.OriginalLine, wantOrigLine)
	}
	if wantOrigLine <= wantLine {
		t.Fatalf("test fixture must shift SETRANGE upward: original=%d output=%d", wantOrigLine, wantLine)
	}
}

const cleanVarsTextConstFixture = `OBJECT Codeunit 50117 Clean Vars TextConst
{
  OBJECT-PROPERTIES
  {
    Date=18.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    VAR
      GlobalTotal@1000 : Integer;

    PROCEDURE CleanProc@1(ValueP@1000 : Integer) Result@1001 : Integer;
    VAR
      LocalTotal@1000 : Integer;
    BEGIN
      LocalTotal := ValueP + 1;
      GlobalTotal := LocalTotal;
      RESULT := GlobalTotal;
    END;

    BEGIN
    END.
  }
}
`

// Negative 1: a clean Codeunit yields zero SpanEdits and zero diagnostics from
// all five rules.
func TestVarsTextConstSpanEditsCleanCodeunit(t *testing.T) {
	cfg := config.Default()
	fs := diffscope.FullFileScope()
	obj := spanTestParse(t, cleanVarsTextConstFixture)

	if edits, diags := runUnusedLocalVarRule(obj, cfg, fs); len(edits) != 0 || len(diags) != 0 {
		t.Fatalf("CAL001 on clean object: edits=%+v diags=%+v", edits, diags)
	}
	if edits, diags := runUnusedGlobalVarRule(obj, cfg); len(edits) != 0 || len(diags) != 0 {
		t.Fatalf("CAL002 on clean object: edits=%+v diags=%+v", edits, diags)
	}
	if edits, diags := runLocalTextConstRule(obj, cfg, fs); len(edits) != 0 || len(diags) != 0 {
		t.Fatalf("CAL004 on clean object: edits=%+v diags=%+v", edits, diags)
	}
	if edits, diags := runHardcodedTextConstRule(obj, cfg, fs); len(edits) != 0 || len(diags) != 0 {
		t.Fatalf("CAL006 on clean object: edits=%+v diags=%+v", edits, diags)
	}
	if edits, diags, removed := runEmptyTriggersAndProcsRule(obj, cfg, fs); len(edits) != 0 || len(diags) != 0 || removed {
		t.Fatalf("Pass 9 on clean object: edits=%+v diags=%+v removed=%v", edits, diags, removed)
	}
	if got := string(obj.ApplyEdits(nil)); got != cleanVarsTextConstFixture {
		t.Fatalf("clean output changed:\n%s", got)
	}
}

const diffSpanBase = `OBJECT Codeunit 50118 Diff Span Protect
{
  OBJECT-PROPERTIES
  {
    Date=18.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE CleanChangedProc@1();
    BEGIN
      MESSAGE('v1');
    END;

    PROCEDURE UntouchedDirty@2();
    VAR
      UnusedL@1000 : Integer;
      LocalMsgL@1001 : TextConst 'ENU=Local message text;RUS=Local message text';
    BEGIN
      MESSAGE('Hardcoded legacy text %1', 1);
      MESSAGE(LocalMsgL);
    END;

    LOCAL PROCEDURE UntouchedEmpty@3();
    BEGIN
    END;

    BEGIN
    END.
  }
}
`

// Negative 2: diff mode puts untouched dirty/empty procedures into ModeSkip, so
// all four diff-scoped rules return zero SpanEdits and do not edit them.
func TestVarsTextConstSpanEditsDiffModeSkipsUntouched(t *testing.T) {
	cfg := config.Default()
	current := strings.Replace(diffSpanBase, "MESSAGE('v1')", "MESSAGE('v2')", 1)
	fscope, err := diffscope.Build([]byte(diffSpanBase), []byte(current), cfg.Diff.MaxOldFunctionLines)
	if err != nil {
		t.Fatalf("diffscope.Build failed: %v", err)
	}
	obj := spanTestParse(t, current)
	cs := obj.CodeSection()
	if len(cs.Procedures) != 3 {
		t.Fatalf("want 3 procedures, got %d", len(cs.Procedures))
	}
	if fscope.ProcScope(cs.Procedures[0]).Mode != diffscope.ModeFull {
		t.Fatalf("changed procedure must be ModeFull")
	}
	if fscope.ProcScope(cs.Procedures[1]).Mode != diffscope.ModeSkip {
		t.Fatalf("untouched dirty procedure must be ModeSkip")
	}
	if fscope.ProcScope(cs.Procedures[2]).Mode != diffscope.ModeSkip {
		t.Fatalf("untouched empty procedure must be ModeSkip")
	}

	if edits, diags := runUnusedLocalVarRule(obj, cfg, fscope); len(edits) != 0 || len(diags) != 0 {
		t.Fatalf("CAL001 diff ModeSkip: edits=%+v diags=%+v", edits, diags)
	}
	if edits, diags := runLocalTextConstRule(obj, cfg, fscope); len(edits) != 0 || len(diags) != 0 {
		t.Fatalf("CAL004 diff ModeSkip: edits=%+v diags=%+v", edits, diags)
	}
	if edits, diags := runHardcodedTextConstRule(obj, cfg, fscope); len(edits) != 0 || len(diags) != 0 {
		t.Fatalf("CAL006 diff ModeSkip: edits=%+v diags=%+v", edits, diags)
	}
	if edits, diags, removed := runEmptyTriggersAndProcsRule(obj, cfg, fscope); len(edits) != 0 || len(diags) != 0 || removed {
		t.Fatalf("Pass 9 diff ModeSkip: edits=%+v diags=%+v removed=%v", edits, diags, removed)
	}
	if got := string(obj.ApplyEdits(nil)); got != current {
		t.Fatalf("diff ModeSkip output changed:\n%s", got)
	}
}

// Negative 3: a referenced empty LOCAL PROCEDURE and kept OnLookup / Codeunit
// OnRun triggers are never removed; the referenced local still warns.
func TestVarsTextConstSpanEditsReferencedAndKeptTriggers(t *testing.T) {
	cfg := config.Default()
	fs := diffscope.FullFileScope()

	t.Run("referenced_empty_local_proc_kept_warned", func(t *testing.T) {
		src := `OBJECT Codeunit 50119 Kept Empty Procs
{
  OBJECT-PROPERTIES
  {
    Date=18.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
    OnRun=BEGIN
          END;
  }
  CODE
  {
    PROCEDURE Main@1();
    BEGIN
      EmptyHelper();
    END;

    LOCAL PROCEDURE EmptyHelper@2();
    BEGIN
    END;

    BEGIN
    END.
  }
}
`
		obj := spanTestParse(t, src)
		edits, diags, removed := runEmptyTriggersAndProcsRule(obj, cfg, fs)
		if len(edits) != 0 || removed {
			t.Fatalf("referenced local / OnRun must not be removed: edits=%+v removed=%v", edits, removed)
		}
		if len(diags) != 1 {
			t.Fatalf("want only referenced-local warning, got %+v", diags)
		}
		if diags[0].Rule != config.RuleUnusedLocalVar || !strings.Contains(diags[0].Message, "'EmptyHelper'") ||
			!strings.Contains(diags[0].Message, "still referenced") {
			t.Fatalf("unexpected warning: %+v", diags[0])
		}
		for _, d := range diags {
			if strings.Contains(d.Message, "OnRun") {
				t.Fatalf("empty Codeunit OnRun must be kept silently, got %+v", d)
			}
		}
	})

	t.Run("empty_onlookup_kept", func(t *testing.T) {
		src := `OBJECT Table 50120 Kept Lookup Trigger
{
  OBJECT-PROPERTIES
  {
    Date=18.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
    OnLookup=BEGIN
             END;
  }
  FIELDS
  {
    { 1   ;   ;Entry No.           ;Integer        }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`
		obj := spanTestParse(t, src)
		edits, diags, removed := runEmptyTriggersAndProcsRule(obj, cfg, fs)
		if len(edits) != 0 || len(diags) != 0 || removed {
			t.Fatalf("empty OnLookup must be kept silently: edits=%+v diags=%+v removed=%v", edits, diags, removed)
		}
	})
}

func cal004Cal006NoGlobalVarFixture() string {
	return `OBJECT Codeunit 50121 CAL004 CAL006 No Global
{
  OBJECT-PROPERTIES
  {
    Date=18.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE FirstProc@1(ValueP@1000 : Integer);
    VAR
      ErrTextL@1000 : TextConst 'ENU=Local failure text;RUS=Local failure text';
    BEGIN
      IF ValueP = 0 THEN
        ERROR(ErrTextL);
      MESSAGE('Hardcoded notice %1', ValueP);
    END;

    PROCEDURE CleanProc@2();
    BEGIN
      MESSAGE('clean');
    END;

    BEGIN
    END.
  }
}
`
}

func cal004Cal006WithGlobalVarFixture() string {
	return `OBJECT Codeunit 50122 CAL004 CAL006 With Global
{
  OBJECT-PROPERTIES
  {
    Date=18.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    VAR
      GlobalUsed@1000 : Integer;

    PROCEDURE FirstProc@1(ValueP@1000 : Integer);
    VAR
      ErrTextL@1001 : TextConst 'ENU=Local failure text;RUS=Local failure text';
    BEGIN
      IF ValueP = 0 THEN
        ERROR(ErrTextL);
      MESSAGE('Hardcoded notice %1', ValueP);
      GlobalUsed := GlobalUsed + 1;
    END;

    PROCEDURE CleanProc@2();
    BEGIN
      MESSAGE('clean');
    END;

    BEGIN
    END.
  }
}
`
}

const cal004Cal006NoGlobalExpected = `OBJECT Codeunit 50121 CAL004 CAL006 No Global
{
  OBJECT-PROPERTIES
  {
    Date=18.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    VAR
      ErrText@1000 : TextConst 'ENU=Local failure text;RUS=Local failure text';
      TextConst1Msg@1001 : TextConst 'ENU=Hardcoded notice %1;RUS=Hardcoded notice %1';

    PROCEDURE FirstProc@1(ValueP@1000 : Integer);
    BEGIN
      IF ValueP = 0 THEN
        ERROR(ErrText);
      MESSAGE(TextConst1Msg, ValueP);
    END;

    PROCEDURE CleanProc@2();
    BEGIN
      MESSAGE('clean');
    END;

    BEGIN
    END.
  }
}
`

const cal004Cal006WithGlobalExpected = `OBJECT Codeunit 50122 CAL004 CAL006 With Global
{
  OBJECT-PROPERTIES
  {
    Date=18.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    VAR
      GlobalUsed@1000 : Integer;
      ErrText@1001 : TextConst 'ENU=Local failure text;RUS=Local failure text';
      TextConst1Msg@1002 : TextConst 'ENU=Hardcoded notice %1;RUS=Hardcoded notice %1';

    PROCEDURE FirstProc@1(ValueP@1000 : Integer);
    BEGIN
      IF ValueP = 0 THEN
        ERROR(ErrText);
      MESSAGE(TextConst1Msg, ValueP);
      GlobalUsed := GlobalUsed + 1;
    END;

    PROCEDURE CleanProc@2();
    BEGIN
      MESSAGE('clean');
    END;

    BEGIN
    END.
  }
}
`

// Edge: CAL004 then CAL006 when CODE has no existing global VAR section and when
// it already has one. Insertions at the global VAR boundary are granular and
// both rules are idempotent on the second pass.
func TestVarsTextConstSpanEditsCAL004CAL006GlobalVarEdges(t *testing.T) {
	cfg := config.Default()
	fs := diffscope.FullFileScope()
	cases := []struct {
		name     string
		src      string
		expected string
	}{
		{"no_global_var", cal004Cal006NoGlobalVarFixture(), cal004Cal006NoGlobalExpected},
		{"existing_global_var", cal004Cal006WithGlobalVarFixture(), cal004Cal006WithGlobalExpected},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			obj := spanTestParse(t, tc.src)
			edits4, diags4 := runLocalTextConstRule(obj, cfg, fs)
			assertGranularCodeSpanEdits(t, obj, edits4, 1)
			if len(diags4) == 0 {
				t.Fatalf("expected CAL004 promotion diagnostics")
			}
			after4 := string(obj.ApplyEdits(edits4))
			obj2 := spanTestParse(t, after4)
			edits6, diags6 := runHardcodedTextConstRule(obj2, cfg, fs)
			assertGranularCodeSpanEdits(t, obj2, edits6, 1)
			if len(diags6) != 1 {
				t.Fatalf("expected CAL006 summary diagnostic, got %+v", diags6)
			}
			final := string(obj2.ApplyEdits(edits6))
			if final != tc.expected {
				t.Fatalf("CAL004+CAL006 %s output mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s",
					tc.name, final, tc.expected)
			}

			// Second pass: zero edits and zero diagnostics from both rules.
			obj3 := spanTestParse(t, final)
			if edits4b, diags4b := runLocalTextConstRule(obj3, cfg, fs); len(edits4b) != 0 || len(diags4b) != 0 {
				t.Fatalf("CAL004 second pass must be clean: edits=%+v diags=%+v", edits4b, diags4b)
			}
			if edits6b, diags6b := runHardcodedTextConstRule(obj3, cfg, fs); len(edits6b) != 0 || len(diags6b) != 0 {
				t.Fatalf("CAL006 second pass must be clean: edits=%+v diags=%+v", edits6b, diags6b)
			}
		})
	}
}

// Edge: CAL002 removing the entire global VAR block also strips the leading
// blank-line separator via the granular SpanEdit.
func TestVarsTextConstSpanEditsCAL002FullGlobalRemoval(t *testing.T) {
	src := `OBJECT Codeunit 50123 CAL002 Full Global Removal
{
  OBJECT-PROPERTIES
  {
    Date=18.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    VAR
      UnusedOnly@1000 : Integer;

    PROCEDURE Main@1();
    BEGIN
      MESSAGE('x');
    END;

    BEGIN
    END.
  }
}
`
	expected := `OBJECT Codeunit 50123 CAL002 Full Global Removal
{
  OBJECT-PROPERTIES
  {
    Date=18.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE Main@1();
    BEGIN
      MESSAGE('x');
    END;

    BEGIN
    END.
  }
}
`
	cfg := config.Default()
	obj := spanTestParse(t, src)
	edits, diags := runUnusedGlobalVarRule(obj, cfg)
	assertGranularCodeSpanEdits(t, obj, edits, 0)
	if len(edits) != 1 {
		t.Fatalf("want 1 granular full-global removal edit, got %d: %+v", len(edits), edits)
	}
	if len(diags) != 1 {
		t.Fatalf("want 1 CAL002 diagnostic, got %+v", diags)
	}
	got := string(obj.ApplyEdits(edits))
	if got != expected {
		t.Fatalf("CAL002 full global removal mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", got, expected)
	}
	obj2 := spanTestParse(t, got)
	if edits2, diags2 := runUnusedGlobalVarRule(obj2, cfg); len(edits2) != 0 || len(diags2) != 0 {
		t.Fatalf("CAL002 second pass must be clean: edits=%+v diags=%+v", edits2, diags2)
	}
}
