package rules

import (
	"fmt"
	"strings"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/objectfile"
)

// t15Codeunit wraps CODE-section declarations in a minimal Codeunit whose
// trailing BEGIN END. block is appended here.
func t15Codeunit(code string) string {
	return fmt.Sprintf(`OBJECT Codeunit 50140 CAL015 Var Order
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
%s    BEGIN
    END.
  }
}
`, code)
}

func t15Parse(t *testing.T, src string) *objectfile.ObjectFile {
	t.Helper()
	obj, err := objectfile.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	return obj
}

// t15Run applies runLocalVarOrderRule to src and returns the edited text, the
// raw SpanEdits and the diagnostics. SpanEdits are validated before applying.
func t15Run(t *testing.T, src string, autoFix bool, fs *diffscope.FileScope) (string, []objectfile.SpanEdit, []Diagnostic) {
	t.Helper()
	obj := t15Parse(t, src)
	edits, diags := runLocalVarOrderRule(obj, config.Default(), fs, autoFix)
	assertValidSpanEdits(t, obj.Raw, edits)
	return string(obj.ApplyEdits(edits)), edits, diags
}

func t15Line(src, marker string) int {
	idx := strings.Index(src, marker)
	if idx < 0 {
		panic("t15Line: marker not found: " + marker)
	}
	return strings.Count(src[:idx], "\n") + 1
}

func t15WantDiag(t *testing.T, d Diagnostic, sev Severity, line int, fixed bool, key string) {
	t.Helper()
	if d.Rule != config.RuleLocalVarOrder || d.Severity != sev || d.Line != line || d.Fixed != fixed || d.MessageKey != key {
		t.Fatalf("diag = %+v, want rule CAL015 severity %s line %d fixed %t key %s", d, sev, line, fixed, key)
	}
}

func t15WantText(t *testing.T, got, want string) {
	t.Helper()
	if got != want {
		t.Fatalf("output mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", got, want)
	}
}

// t15AssertNoop demands zero edits and zero diagnostics in both modes.
func t15AssertNoop(t *testing.T, src string, fs *diffscope.FileScope) {
	t.Helper()
	for _, autoFix := range []bool{true, false} {
		got, edits, diags := t15Run(t, src, autoFix, fs)
		t15WantText(t, got, src)
		if len(edits) != 0 {
			t.Fatalf("autoFix=%t: want 0 edits, got %+v", autoFix, edits)
		}
		if len(diags) != 0 {
			t.Fatalf("autoFix=%t: want 0 diagnostics, got %+v", autoFix, diags)
		}
	}
}

const t15BaseIn = `    PROCEDURE Calc@1();
    VAR
      IntL@1000 : Integer;
      CustL@1001 : Record 18;
      BoolL@1002 : Boolean;
      ItemL@1003 : Record 27;
    BEGIN
      IntL := 1;
      BoolL := TRUE;
      CustL.INIT;
      ItemL.INIT;
    END;

`

const t15BaseOut = `    PROCEDURE Calc@1();
    VAR
      CustL@1001 : Record 18;
      ItemL@1003 : Record 27;
      IntL@1000 : Integer;
      BoolL@1002 : Boolean;
    BEGIN
      IntL := 1;
      BoolL := TRUE;
      CustL.INIT;
      ItemL.INIT;
    END;

`

func TestCAL015BaseExampleInfoWithoutFix(t *testing.T) {
	src := t15Codeunit(t15BaseIn)
	got, edits, diags := t15Run(t, src, false, diffscope.FullFileScope())
	t15WantText(t, got, src)
	if len(edits) != 0 {
		t.Fatalf("info mode must produce 0 edits, got %+v", edits)
	}
	if len(diags) != 1 {
		t.Fatalf("want exactly 1 diagnostic, got %d: %+v", len(diags), diags)
	}
	d := diags[0]
	line := t15Line(src, "IntL@1000")
	t15WantDiag(t, d, SeverityInfo, line, false, i18n.MsgCAL015OutOfOrder)

	wantStart := strings.Index(src, "IntL@1000")
	if d.Start != wantStart || d.End != wantStart+len("IntL") {
		t.Fatalf("span = [%d,%d), want [%d,%d)", d.Start, d.End, wantStart, wantStart+len("IntL"))
	}
	if span := src[d.Start:d.End]; span != "IntL" {
		t.Fatalf("raw[d.Start:d.End] = %q, want %q", span, "IntL")
	}
	if want := "local variable 'IntL' is out of type order in VAR block"; d.Message != want {
		t.Errorf("Message = %q, want %q", d.Message, want)
	}
	if want := "локальная переменная 'IntL' не соответствует порядку типов в блоке VAR"; d.ProblemMessage(i18n.LangRUS) != want {
		t.Errorf("ProblemMessage(rus) = %q, want %q", d.ProblemMessage(i18n.LangRUS), want)
	}
	if want := "local variable 'IntL' is out of type order in VAR block"; d.ProblemMessage(i18n.LangENU) != want {
		t.Errorf("ProblemMessage(enu) = %q, want %q", d.ProblemMessage(i18n.LangENU), want)
	}
}

func TestCAL015BaseExampleAutoFixByteExactAndIdempotent(t *testing.T) {
	src := t15Codeunit(t15BaseIn)
	want := t15Codeunit(t15BaseOut)

	got, edits, diags := t15Run(t, src, true, diffscope.FullFileScope())
	t15WantText(t, got, want)
	if len(edits) != 1 {
		t.Fatalf("want exactly 1 SpanEdit, got %d: %+v", len(edits), edits)
	}
	if len(diags) != 1 {
		t.Fatalf("want exactly 1 diagnostic, got %d: %+v", len(diags), diags)
	}
	d := diags[0]
	t15WantDiag(t, d, SeverityInfo, t15Line(src, "IntL@1000"), true, i18n.MsgCAL015Reordered)
	if span := src[d.Start:d.End]; span != "IntL" {
		t.Fatalf("raw[d.Start:d.End] = %q, want %q", span, "IntL")
	}
	// The single edit must cover exactly the declaration lines.
	wantStart := strings.Index(src, "      IntL@1000")
	wantEnd := strings.Index(src, "ItemL@1003 : Record 27;") + len("ItemL@1003 : Record 27;")
	if edits[0].Start != wantStart {
		t.Fatalf("edit Start = %d, want first declaration line start %d", edits[0].Start, wantStart)
	}
	// src uses LF here, so End is one past the ';' (after its newline).
	if edits[0].End != wantEnd+1 {
		t.Fatalf("edit End = %d, want last declaration line end %d", edits[0].End, wantEnd+1)
	}
	if wantMsg := "reordered local variable 'IntL' into type order (VAR block sorted by type)"; d.Message != wantMsg {
		t.Errorf("Message = %q, want %q", d.Message, wantMsg)
	}
	if wantMsg := "local variable 'IntL' is out of type order in VAR block"; d.ProblemMessage(i18n.LangENU) != wantMsg {
		t.Errorf("ProblemMessage(enu) = %q, want %q", d.ProblemMessage(i18n.LangENU), wantMsg)
	}
	if wantMsg := "локальная переменная 'IntL' перемещена в соответствии с порядком типов (блок VAR отсортирован по типам)"; d.LocalizedMessage(i18n.LangRUS) != wantMsg {
		t.Errorf("LocalizedMessage(rus) = %q, want %q", d.LocalizedMessage(i18n.LangRUS), wantMsg)
	}

	// Idempotency: a second run on the result is completely silent.
	again, edits2, diags2 := t15Run(t, got, true, diffscope.FullFileScope())
	t15WantText(t, again, got)
	if len(edits2) != 0 || len(diags2) != 0 {
		t.Fatalf("second run must be silent, edits=%+v diags=%+v", edits2, diags2)
	}
}

func TestCAL015BaseExampleAutoFixPreservesCRLF(t *testing.T) {
	src := strings.ReplaceAll(t15Codeunit(t15BaseIn), "\n", "\r\n")
	want := strings.ReplaceAll(t15Codeunit(t15BaseOut), "\n", "\r\n")
	got, edits, diags := t15Run(t, src, true, diffscope.FullFileScope())
	t15WantText(t, got, want)
	if len(edits) != 1 || len(diags) != 1 || !diags[0].Fixed {
		t.Fatalf("want 1 fixed edit+diag (CRLF), edits=%+v diags=%+v", edits, diags)
	}
	// No lone LF may be introduced and no CRLF lost.
	if strings.Contains(strings.ReplaceAll(got, "\r\n", ""), "\n") {
		t.Fatalf("output contains a lone LF after CRLF rewrite:\n%q", got)
	}
	if n := strings.Count(got, "\r\n"); n != strings.Count(src, "\r\n") {
		t.Fatalf("CRLF count changed: got %d, want %d", n, strings.Count(src, "\r\n"))
	}
	again, edits2, diags2 := t15Run(t, got, true, diffscope.FullFileScope())
	t15WantText(t, again, got)
	if len(edits2) != 0 || len(diags2) != 0 {
		t.Fatalf("second CRLF run must be silent, edits=%+v diags=%+v", edits2, diags2)
	}
}

func TestCAL015TemporaryRecordGroupsWithRecordStably(t *testing.T) {
	in := `    PROCEDURE TempFirst@1();
    VAR
      IntL@1000 : Integer;
      TempCustL@1001 : TEMPORARY Record 18;
      CustL@1002 : Record 27;
    BEGIN
      IntL := 1;
      TempCustL.INIT;
      CustL.INIT;
    END;

    PROCEDURE PlainFirst@2();
    VAR
      IntL@1000 : Integer;
      CustL@1001 : Record 27;
      TempCustL@1002 : TEMPORARY Record 18;
    BEGIN
      IntL := 1;
      CustL.INIT;
      TempCustL.INIT;
    END;

`
	want := `    PROCEDURE TempFirst@1();
    VAR
      TempCustL@1001 : TEMPORARY Record 18;
      CustL@1002 : Record 27;
      IntL@1000 : Integer;
    BEGIN
      IntL := 1;
      TempCustL.INIT;
      CustL.INIT;
    END;

    PROCEDURE PlainFirst@2();
    VAR
      CustL@1001 : Record 27;
      TempCustL@1002 : TEMPORARY Record 18;
      IntL@1000 : Integer;
    BEGIN
      IntL := 1;
      CustL.INIT;
      TempCustL.INIT;
    END;

`
	src := t15Codeunit(in)
	got, edits, diags := t15Run(t, src, true, diffscope.FullFileScope())
	t15WantText(t, got, t15Codeunit(want))
	if len(edits) != 2 || len(diags) != 2 {
		t.Fatalf("want 2 edits and 2 diagnostics, edits=%+v diags=%+v", edits, diags)
	}
	for _, d := range diags {
		if d.Rule != config.RuleLocalVarOrder || d.Severity != SeverityInfo || !d.Fixed {
			t.Fatalf("bad diag %+v", d)
		}
	}
}

const t15OnRunIn = `OBJECT Codeunit 50141 CAL015 Trigger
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
    OnRun=VAR
            IntL@1000 : Integer;
            CustL@1001 : Record 18;
            BoolL@1002 : Boolean;
          BEGIN
            IntL := 1;
            BoolL := TRUE;
            CustL.INIT;
          END;

  }
  CODE
  {
    BEGIN
    END.
  }
}
`

const t15OnRunOut = `OBJECT Codeunit 50141 CAL015 Trigger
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
    OnRun=VAR
            CustL@1001 : Record 18;
            IntL@1000 : Integer;
            BoolL@1002 : Boolean;
          BEGIN
            IntL := 1;
            BoolL := TRUE;
            CustL.INIT;
          END;

  }
  CODE
  {
    BEGIN
    END.
  }
}
`

func TestCAL015EmbeddedOnRunTriggerVarPreserved(t *testing.T) {
	got, edits, diags := t15Run(t, t15OnRunIn, true, diffscope.FullFileScope())
	t15WantText(t, got, t15OnRunOut)
	if !strings.Contains(got, "    OnRun=VAR\r\n") && !strings.Contains(got, "    OnRun=VAR\n") {
		t.Fatalf("OnRun=VAR first line damaged:\n%s", got)
	}
	if len(edits) != 1 || len(diags) != 1 {
		t.Fatalf("want 1 edit+diag, edits=%+v diags=%+v", edits, diags)
	}
	t15WantDiag(t, diags[0], SeverityInfo, t15Line(t15OnRunIn, "IntL@1000"), true, i18n.MsgCAL015Reordered)
	if span := t15OnRunIn[diags[0].Start:diags[0].End]; span != "IntL" {
		t.Fatalf("raw[d.Start:d.End] = %q, want IntL", span)
	}
	// The edit must start at the first declaration line, after "OnRun=VAR".
	declStart := strings.Index(t15OnRunIn, "            IntL@1000")
	if edits[0].Start != declStart {
		t.Fatalf("edit Start=%d, want first declaration line start %d (after OnRun=VAR)", edits[0].Start, declStart)
	}
	again, edits2, diags2 := t15Run(t, got, true, diffscope.FullFileScope())
	t15WantText(t, again, got)
	if len(edits2) != 0 || len(diags2) != 0 {
		t.Fatalf("trigger second run must be silent, edits=%+v diags=%+v", edits2, diags2)
	}
}

const t15OnValidateIn = `OBJECT Table 50142 CAL015 Field Trigger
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
  FIELDS
  {
    { 1; ; Code Field; Code20; OnValidate=VAR
                                              IntL@1000 : Integer;
                                              CustL@1001 : Record 18;
                                            BEGIN
                                              IntL := 1;
                                              CustL.INIT;
                                            END; }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`

const t15OnValidateOut = `OBJECT Table 50142 CAL015 Field Trigger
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
  FIELDS
  {
    { 1; ; Code Field; Code20; OnValidate=VAR
                                              CustL@1001 : Record 18;
                                              IntL@1000 : Integer;
                                            BEGIN
                                              IntL := 1;
                                              CustL.INIT;
                                            END; }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`

func TestCAL015FieldOnValidateTriggerVarPreserved(t *testing.T) {
	got, edits, diags := t15Run(t, t15OnValidateIn, true, diffscope.FullFileScope())
	t15WantText(t, got, t15OnValidateOut)
	if len(edits) != 1 || len(diags) != 1 {
		t.Fatalf("want 1 edit+diag, edits=%+v diags=%+v", edits, diags)
	}
	t15WantDiag(t, diags[0], SeverityInfo, t15Line(t15OnValidateIn, "IntL@1000"), true, i18n.MsgCAL015Reordered)
	if span := t15OnValidateIn[diags[0].Start:diags[0].End]; span != "IntL" {
		t.Fatalf("raw[d.Start:d.End] = %q, want IntL", span)
	}
	declStart := strings.Index(t15OnValidateIn, "                                              IntL@1000")
	if edits[0].Start != declStart {
		t.Fatalf("edit Start=%d, want first declaration line start %d (after OnValidate=VAR)", edits[0].Start, declStart)
	}
	if !strings.Contains(got, "OnValidate=VAR\n") {
		t.Fatalf("OnValidate=VAR first line damaged:\n%s", got)
	}
	again, edits2, diags2 := t15Run(t, got, true, diffscope.FullFileScope())
	t15WantText(t, again, got)
	if len(edits2) != 0 || len(diags2) != 0 {
		t.Fatalf("field trigger second run must be silent, edits=%+v diags=%+v", edits2, diags2)
	}
}

func TestCAL015FullTypeHierarchyAndArrayOfRecord(t *testing.T) {
	in := `    PROCEDURE Hierarchy@1();
    VAR
      QstL@1000 : Query 50000;
      IntL@1001 : Integer;
      PageL@1002 : Page 50000;
      XmlL@1003 : XMLport 50000;
      CuL@1004 : Codeunit 50000;
      RepL@1005 : Report 50000;
      RecL@1006 : Record 18;
      StreamL@1007 : InStream;
      TxtL@1008 : Text[30];
      DotNetL@1009 : DotNet "'mscorlib'.System.String";
      FormL@1010 : Form 50000;
      DataL@1011 : Dataport 50000;
      ArrRecL@1012 : ARRAY [2] OF Record 27;
    BEGIN
    END;

`
	want := `    PROCEDURE Hierarchy@1();
    VAR
      RecL@1006 : Record 18;
      ArrRecL@1012 : ARRAY [2] OF Record 27;
      RepL@1005 : Report 50000;
      CuL@1004 : Codeunit 50000;
      XmlL@1003 : XMLport 50000;
      PageL@1002 : Page 50000;
      QstL@1000 : Query 50000;
      FormL@1010 : Form 50000;
      DataL@1011 : Dataport 50000;
      StreamL@1007 : InStream;
      DotNetL@1009 : DotNet "'mscorlib'.System.String";
      IntL@1001 : Integer;
      TxtL@1008 : Text[30];
    BEGIN
    END;

`
	src := t15Codeunit(in)
	got, edits, diags := t15Run(t, src, true, diffscope.FullFileScope())
	t15WantText(t, got, t15Codeunit(want))
	if len(edits) != 1 || len(diags) != 1 {
		t.Fatalf("want 1 edit+diag, edits=%+v diags=%+v", edits, diags)
	}
	// First out-of-order declaration is QstL (sorted[0] is RecL).
	t15WantDiag(t, diags[0], SeverityInfo, t15Line(src, "QstL@1000"), true, i18n.MsgCAL015Reordered)
	if span := src[diags[0].Start:diags[0].End]; span != "QstL" {
		t.Fatalf("raw[d.Start:d.End] = %q, want QstL", span)
	}
	again, edits2, diags2 := t15Run(t, got, true, diffscope.FullFileScope())
	t15WantText(t, again, got)
	if len(edits2) != 0 || len(diags2) != 0 {
		t.Fatalf("hierarchy second run must be silent, edits=%+v diags=%+v", edits2, diags2)
	}
}

func TestCAL015CyrillicTextConstAndCommentAboveVar(t *testing.T) {
	in := `    PROCEDURE Calc@1();
    // Комментарий выше VAR: проверка байтовых смещений
    VAR
      IntL@1000 : Integer;
      RecL@1001 : Record 18;
      ErrMsgL@1002 : TextConst 'ENU="Error"; RUS="Ошибка";';
    BEGIN
      IntL := 1;
      RecL.INIT;
      ERROR(ErrMsgL);
    END;

`
	want := `    PROCEDURE Calc@1();
    // Комментарий выше VAR: проверка байтовых смещений
    VAR
      RecL@1001 : Record 18;
      IntL@1000 : Integer;
      ErrMsgL@1002 : TextConst 'ENU="Error"; RUS="Ошибка";';
    BEGIN
      IntL := 1;
      RecL.INIT;
      ERROR(ErrMsgL);
    END;

`
	src := t15Codeunit(in)

	// Info mode (autoFix off): exact byte span of the first declaration name.
	_, edits, diags := t15Run(t, src, false, diffscope.FullFileScope())
	if len(edits) != 0 || len(diags) != 1 {
		t.Fatalf("want 0 edits + 1 info diagnostic, edits=%+v diags=%+v", edits, diags)
	}
	d := diags[0]
	t15WantDiag(t, d, SeverityInfo, t15Line(src, "IntL@1000"), false, i18n.MsgCAL015OutOfOrder)
	wantStart := strings.Index(src, "IntL@1000")
	if d.Start != wantStart || d.End != wantStart+len("IntL") || src[d.Start:d.End] != "IntL" {
		t.Fatalf("span=[%d,%d) %q, want [%d,%d) IntL", d.Start, d.End, src[d.Start:d.End], wantStart, wantStart+len("IntL"))
	}

	got, edits, diags := t15Run(t, src, true, diffscope.FullFileScope())
	t15WantText(t, got, t15Codeunit(want))
	if len(edits) != 1 || len(diags) != 1 {
		t.Fatalf("want 1 edit+diag, edits=%+v diags=%+v", edits, diags)
	}
	// The TextConst payload (with multibyte Cyrillic) must survive byte-exact.
	if !strings.Contains(got, `TextConst 'ENU="Error"; RUS="Ошибка";';`) {
		t.Fatalf("TextConst payload damaged:\n%s", got)
	}
}

func TestCAL015NegativesAreSilent(t *testing.T) {
	cases := map[string]string{
		"already sorted, names and IDs not re-sorted": t15Codeunit(`    PROCEDURE Sorted@1();
    VAR
      ItemL@1003 : Record 27;
      CustL@1001 : Record 18;
      IntL@1000 : Integer;
      BoolL@1002 : Boolean;
    BEGIN
      IntL := 1;
      BoolL := TRUE;
      CustL.INIT;
      ItemL.INIT;
    END;

`),
		"global VAR out of order is ignored": t15Codeunit(`    VAR
      IntG@1000 : Integer;
      RecG@1001 : Record 18;

    PROCEDURE Calc@1();
    VAR
      CustL@1000 : Record 18;
      IntL@1001 : Integer;
    BEGIN
      IntL := 1;
      CustL.INIT;
      IntG := IntL;
      RecG.INIT;
    END;

`),
		"parameters and return var out of order are ignored": t15Codeunit(`    PROCEDURE Calc@1(IntP@1000 : Integer; RecP@1001 : Record 18) ResL@1002 : Boolean;
    VAR
      IntL@1000 : Integer;
    BEGIN
      IntL := IntP;
      RecP.INIT;
      ResL := IntL = 1;
    END;

`),
		"single local variable": t15Codeunit(`    PROCEDURE Solo@1();
    VAR
      IntL@1000 : Integer;
    BEGIN
      IntL := 1;
    END;

`),
		"no VAR at all": t15Codeunit(`    PROCEDURE Empty@1();
    BEGIN
    END;

`),
		"line comment between declarations": t15Codeunit(`    PROCEDURE Commented@1();
    VAR
      IntL@1000 : Integer;
      // комментарий между объявлениями
      CustL@1001 : Record 18;
    BEGIN
      IntL := 1;
      CustL.INIT;
    END;

`),
		"block comment between declarations": t15Codeunit(`    PROCEDURE BlockCommented@1();
    VAR
      IntL@1000 : Integer;
      { комментарий между объявлениями }
      CustL@1001 : Record 18;
    BEGIN
      IntL := 1;
      CustL.INIT;
    END;

`),
		"trailing line comment on a declaration": t15Codeunit(`    PROCEDURE Trailing@1();
    VAR
      IntL@1000 : Integer; // счётчик
      CustL@1001 : Record 18;
    BEGIN
      IntL := 1;
      CustL.INIT;
    END;

`),
		"trailing block comment on a declaration": t15Codeunit(`    PROCEDURE TrailingBlock@1();
    VAR
      IntL@1000 : Integer; { счётчик }
      CustL@1001 : Record 18;
    BEGIN
      IntL := 1;
      CustL.INIT;
    END;

`),
		"comment between VAR and first declaration": t15Codeunit(`    PROCEDURE BeforeFirst@1();
    VAR
      // пояснение к блоку
      IntL@1000 : Integer;
      CustL@1001 : Record 18;
    BEGIN
      IntL := 1;
      CustL.INIT;
    END;

`),
		"change marker between declarations": t15Codeunit(`    PROCEDURE Marked@1();
    VAR
      IntL@1000 : Integer;
      // LCG PSY NAV-46641 23.11.2026 <<
      CustL@1001 : Record 18;
      // LCG PSY NAV-46641 23.11.2026 >>
    BEGIN
      IntL := 1;
      CustL.INIT;
    END;

`),
	}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			t15AssertNoop(t, src, diffscope.FullFileScope())
		})
	}
}

func TestCAL015DiffSkipAndPartialAreSilent(t *testing.T) {
	base := t15Codeunit(`    PROCEDURE Calc@1();
    VAR
      IntL@1000 : Integer;
      CustL@1001 : Record 18;
    BEGIN
      IntL := 1;
      CustL.INIT;
      IntL := 2;
      CustL.INIT;
      IntL := 3;
      CustL.INIT;
      IntL := 4;
      CustL.INIT;
    END;

`)
	current := t15Codeunit(`    PROCEDURE Calc@1();
    VAR
      IntL@1000 : Integer;
      CustL@1001 : Record 18;
    BEGIN
      IntL := 1;
      CustL.INIT;
      IntL := 2;
      CustL.INIT;
      IntL := 3;
      CustL.INIT;
      IntL := 4;
      CustL.INIT;
      IntL := 5;
    END;

`)

	t.Run("ModePartial small limit", func(t *testing.T) {
		fs, err := diffscope.Build([]byte(base), []byte(current), 5)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		obj := t15Parse(t, current)
		us := fs.ProcScope(obj.CodeSection().Procedures[0])
		if us.Mode != diffscope.ModePartial {
			t.Fatalf("precondition: want ModePartial, got %v", us.Mode)
		}
		t15AssertNoop(t, current, fs)
	})

	t.Run("ModeSkip unchanged procedure", func(t *testing.T) {
		fs, err := diffscope.Build([]byte(base), []byte(base), 5)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		obj := t15Parse(t, base)
		us := fs.ProcScope(obj.CodeSection().Procedures[0])
		if us.Mode != diffscope.ModeSkip {
			t.Fatalf("precondition: want ModeSkip, got %v", us.Mode)
		}
		t15AssertNoop(t, base, fs)
	})

	t.Run("ModeFull with unlimited limit does fix", func(t *testing.T) {
		fs, err := diffscope.Build([]byte(base), []byte(current), 0)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		obj := t15Parse(t, current)
		if us := fs.ProcScope(obj.CodeSection().Procedures[0]); us.Mode != diffscope.ModeFull {
			t.Fatalf("precondition: want ModeFull, got %v", us.Mode)
		}
		got, edits, diags := t15Run(t, current, true, fs)
		if len(edits) != 1 || len(diags) != 1 || !diags[0].Fixed {
			t.Fatalf("ModeFull must fix, edits=%+v diags=%+v", edits, diags)
		}
		if !strings.Contains(got, "      CustL@1001 : Record 18;\n      IntL@1000 : Integer;") {
			t.Fatalf("ModeFull output not reordered:\n%s", got)
		}
	})
}

// t15ChainStep applies one rule pass to src and returns the new text.
func t15ChainStep(t *testing.T, src string, step func(obj *objectfile.ObjectFile) ([]objectfile.SpanEdit, []Diagnostic)) (string, []Diagnostic) {
	t.Helper()
	obj := t15Parse(t, src)
	edits, diags := step(obj)
	assertValidSpanEdits(t, obj.Raw, edits)
	return string(obj.ApplyEdits(edits)), diags
}

// TestCAL015JointChainWithCAL001CAL004CAL010CAL013 runs the rules in pipeline
// order (CAL001 unused-local removal, CAL004 TextConst promotion, CAL010 L
// suffix, CAL013 Temp prefix, then CAL015) and demands that the result has a
// valid type order and that a second full chain changes nothing and emits no
// CAL015 diagnostic.
func TestCAL015JointChainWithCAL001CAL004CAL010CAL013(t *testing.T) {
	src := t15Codeunit(`    PROCEDURE Calc@1();
    VAR
      Cnt@1000 : Integer;
      Cust@1001 : TEMPORARY Record 18;
      ErrMsgL@1002 : TextConst 'ENU="Error %1"; RUS="Ошибка %1";';
      UnusedL@1003 : Integer;
    BEGIN
      Cnt := 1;
      Cust.INIT;
      ERROR(STRSUBSTNO(ErrMsgL, Cnt));
    END;

`)
	cfg := config.Default()
	fs := diffscope.FullFileScope()

	chain := func(in string) (string, []Diagnostic) {
		var all []Diagnostic
		var diags []Diagnostic
		out := in
		out, diags = t15ChainStep(t, out, func(obj *objectfile.ObjectFile) ([]objectfile.SpanEdit, []Diagnostic) {
			return runUnusedLocalVarRule(obj, cfg, fs) // CAL001
		})
		all = append(all, diags...)
		out, diags = t15ChainStep(t, out, func(obj *objectfile.ObjectFile) ([]objectfile.SpanEdit, []Diagnostic) {
			return runLocalTextConstRule(obj, cfg, fs) // CAL004
		})
		all = append(all, diags...)
		out, diags = t15ChainStep(t, out, func(obj *objectfile.ObjectFile) ([]objectfile.SpanEdit, []Diagnostic) {
			return runSuffixRules(obj, cfg, fs) // CAL010 (+CAL011)
		})
		all = append(all, diags...)
		out, diags = t15ChainStep(t, out, func(obj *objectfile.ObjectFile) ([]objectfile.SpanEdit, []Diagnostic) {
			return runTempPrefixRule(obj, cfg, fs) // CAL013
		})
		all = append(all, diags...)
		out, diags = t15ChainStep(t, out, func(obj *objectfile.ObjectFile) ([]objectfile.SpanEdit, []Diagnostic) {
			return runLocalVarOrderRule(obj, cfg, fs, true) // CAL015
		})
		all = append(all, diags...)
		return out, all
	}

	first, firstDiags := chain(src)

	// CAL001 removed the unused local, CAL004 promoted the TextConst to a
	// global, CAL010 added the L suffix, CAL013 added the Temp prefix.
	if strings.Contains(first, "UnusedL") {
		t.Fatalf("CAL001 must remove UnusedL:\n%s", first)
	}
	if !strings.Contains(first, "ErrMsg@") || !strings.Contains(first, ": TextConst 'ENU=\"Error %1\"; RUS=\"Ошибка %1\";';") {
		t.Fatalf("CAL004 must promote ErrMsg TextConst to the global VAR:\n%s", first)
	}
	// The remaining local block must be in valid CAL015 type order.
	wantBlock := "    VAR\n      TempCustL@1001 : TEMPORARY Record 18;\n      CntL@1000 : Integer;\n"
	if !strings.Contains(first, wantBlock) {
		t.Fatalf("local VAR block after chain is not in type order, want substring %q:\n%s", wantBlock, first)
	}
	cal015First := 0
	for _, d := range firstDiags {
		if d.Rule == config.RuleLocalVarOrder {
			cal015First++
			if !d.Fixed || d.Severity != SeverityInfo {
				t.Fatalf("first chain CAL015 diag must be a fixed info, got %+v", d)
			}
		}
	}
	if cal015First != 1 {
		t.Fatalf("first chain: want exactly 1 CAL015 diagnostic, got %d (all: %+v)", cal015First, firstDiags)
	}

	// CAL015 alone on the chain result is silent.
	t15AssertNoop(t, first, diffscope.FullFileScope())

	// A second full chain produces no changes and no CAL015 diagnostic.
	second, secondDiags := chain(first)
	t15WantText(t, second, first)
	for _, d := range secondDiags {
		if d.Rule == config.RuleLocalVarOrder {
			t.Fatalf("second chain must not emit CAL015, got %+v", d)
		}
	}
}
