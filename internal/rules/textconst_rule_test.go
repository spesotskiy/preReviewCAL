package rules

import (
	"strings"
	"testing"

	"prereviewcal/internal/config"
)

func tcObject(procs string) string {
	return `OBJECT Codeunit 50041 String Lift
{
  OBJECT-PROPERTIES
  {
    Date=28.11.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
` + procs + `
    BEGIN
    END.
  }
}
`
}

func TestTextConstSuffixesByContext(t *testing.T) {
	src := tcObject(`    PROCEDURE Demo@1(Amount@1000 : Decimal);
    VAR
      ConfirmedL@1001 : Boolean;
    BEGIN
      MESSAGE('Amount is %1', Amount);
      ERROR('Bad amount %1 happened', Amount);
      ConfirmedL := CONFIRM('Really proceed?', FALSE);
      STRSUBSTNO('Prefix %1 here', Amount);
      DIALOG.UPDATE('Progress line %1', 10);
      ERROR(STRSUBSTNO('Nested %1 text', Amount));
    END;
`)
	res, out := processTestObject(t, src)

	checks := map[string]string{
		"MESSAGE(TextConst1Msg, AmountP);":                          "msg",
		"ERROR(TextConst2Err, AmountP);":                            "err",
		"CONFIRM(TextConst3Qst, FALSE)":                             "qst",
		"STRSUBSTNO(TextConst4Msg, AmountP);":                       "strsubstno",
		"DIALOG.UPDATE(TextConst5Msg, 10);":                         "dialog",
		"ERROR(TextConst6Err, AmountP);":                           "CAL023 unwraps STRSUBSTNO after CAL006 chooses the ERROR suffix",
	}
	for frag := range checks {
		if !strings.Contains(out, frag) {
			t.Errorf("missing %q in:\n%s", frag, out)
		}
	}
	for _, frag := range []string{
		"TextConst1Msg@1000 : TextConst 'ENU=Amount is %1;RUS=Amount is %1';",
		"TextConst3Qst@1002 : TextConst 'ENU=Really proceed?;RUS=Really proceed?';",
		"TextConst6Err@1005 : TextConst 'ENU=Nested %1 text;RUS=Nested %1 text';",
	} {
		if !strings.Contains(out, frag) {
			t.Errorf("missing declaration %q", frag)
		}
	}
	if !hasWarningOrInfo(res.Diagnostics, config.RuleHardcodedTextConst, "moved 6 hardcoded string literal(s)") {
		t.Errorf("expected CAL006 summary diagnostic, got %+v", res.Diagnostics)
	}
}

func TestTextConstDedup(t *testing.T) {
	src := tcObject(`    PROCEDURE Demo@1(Code@1000 : Text[10]);
    BEGIN
      IF Code = '' THEN
        ERROR('Missing code!');
      MESSAGE('Hello there %1', Code);
      ERROR('Missing code!');
    END;
`)
	_, out := processTestObject(t, src)

	if strings.Count(out, "ENU=Missing code!") != 1 {
		t.Errorf("identical ERROR literals must share one declaration:\n%s", out)
	}
	if strings.Count(out, "TextConst1Err@") != 1 || !strings.Contains(out, "ERROR(TextConst1Err);") {
		t.Errorf("both ERROR call sites must reference the same constant:\n%s", out)
	}
}

func TestTextConstSameValueDifferentSuffix(t *testing.T) {
	src := tcObject(`    PROCEDURE Demo@1();
    BEGIN
      MESSAGE('Please retry now');
      ERROR('Please retry now');
    END;
`)
	_, out := processTestObject(t, src)
	if !strings.Contains(out, "TextConst1Msg@") || !strings.Contains(out, "TextConst2Err@") {
		t.Errorf("same value with different suffix needs two constants:\n%s", out)
	}
}

func TestTextConstExclusions(t *testing.T) {
	src := tcObject(`    PROCEDURE Demo@1(Status@1000 : Code[10];Hdr@1001 : Record 36) ResultL@1002 : Boolean;
    VAR
      SqlL@1003 : Text;
      D@1004 : Date;
      LinesL@1005 : List of Text;
    BEGIN
      SqlL := 'SOME CODE 5';                       // no lowercase
      IF Status = 'Pending approval' THEN          // comparison operand
        ResultL := TRUE;
      IF Status IN ['Active one','Idle two'] THEN  // IN list
        EXIT;
      CASE Status OF
        'Option alpha': EXIT(TRUE);                // CASE label
      END;
      Hdr.SETRANGE("No.", 'Series prefix');        // technical function
      D := CALCDATE('+15 days', WORKDATE());       // technical function
      SqlL := FORMAT(D, 0, '<Day2>.<Month2>.<Year4>'); // FORMAT 3rd arg
      SqlL := DELCHR(SqlL, '=', 'space chars');    // technical function
      SqlL := 'SELECT name FROM t WHERE x = 1';    // SQL pattern
      LinesL.Set('OPEN');
      LinesL.Set('');
      MESSAGE('%1 %2 - %3, %4, %5', 1, 2, 3, 4, 5); // placeholder-only
    END;
`)
	_, out := processTestObject(t, src)

	if strings.Contains(out, "TextConst") {
		t.Errorf("no literal here may be lifted:\n%s", out)
	}
	for _, kept := range []string{
		"'SOME CODE 5'", "'Pending approval'", "'Active one'", "'Option alpha'",
		"'Series prefix'", "'+15 days'", "'<Day2>.<Month2>.<Year4>'", "'space chars'",
		"'SELECT name FROM t WHERE x = 1'", "'%1 %2 - %3, %4, %5'",
	} {
		if !strings.Contains(out, kept) {
			t.Errorf("expected literal %q untouched", kept)
		}
	}
}

func TestTextConstNameCollisionSkipsUsedNames(t *testing.T) {
	src := `OBJECT Codeunit 50042 TextConst Collision
{
  OBJECT-PROPERTIES
  {
    Date=28.11.26;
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
      TextConst1Msg@1000 : TextConst 'ENU=Existing one;RUS=Existing one';

    PROCEDURE Demo@1(CodeP@1000 : Text[10]);
    BEGIN
      MESSAGE('Another text %1', CodeP);
    END;

    BEGIN
    END.
  }
}
`
	_, out := processTestObject(t, src)
	if !strings.Contains(out, "MESSAGE(TextConst2Msg, CodeP);") {
		t.Errorf("occupied TextConst1Msg must be skipped:\n%s", out)
	}
	if !strings.Contains(out, "TextConst2Msg@1001 : TextConst") {
		t.Errorf("new declaration expected with next @ID:\n%s", out)
	}
}

func TestTextConstReuseIdenticalGlobal(t *testing.T) {
	src := `OBJECT Codeunit 50043 TextConst Reuse
{
  OBJECT-PROPERTIES
  {
    Date=28.11.26;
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
      DocNoMsg@1000 : TextConst 'ENU=Doc number is %1;RUS=Doc number is %1';

    PROCEDURE Demo@1(CodeP@1000 : Text[10]);
    BEGIN
      MESSAGE('Doc number is %1', CodeP);
    END;

    BEGIN
    END.
  }
}
`
	_, out := processTestObject(t, src)
	if !strings.Contains(out, "MESSAGE(DocNoMsg, CodeP);") {
		t.Errorf("identical global TextConst must be reused:\n%s", out)
	}
	if strings.Contains(out, "TextConst1Msg") {
		t.Errorf("no new constant should be created:\n%s", out)
	}
}

func TestTextConstEscaping(t *testing.T) {
	if got, want := formatTextConstValue(`  Total; sum = 5, "quoted" #1 `), `"  Total; sum = 5, ""quoted"" #1 "`; got != want {
		t.Errorf("formatTextConstValue\n got: %q\nwant: %q", got, want)
	}
	if got, want := formatTextConstValue("It's ok, really"), "It's ok, really"; got != want {
		t.Errorf("formatTextConstValue\n got: %q\nwant: %q", got, want)
	}
	if got, want := formatTextConstValue(`Semicolons; "and" quotes = here`), `"Semicolons; ""and"" quotes = here"`; got != want {
		t.Errorf("formatTextConstValue\n got: %q\nwant: %q", got, want)
	}

	src := tcObject(`    PROCEDURE Demo@1();
    BEGIN
      MESSAGE('Sum; total = 5, "Done" now');
    END;
`)
	_, out := processTestObject(t, src)
	if !strings.Contains(out, `TextConst 'ENU="Sum; total = 5, ""Done"" now";RUS="Sum; total = 5, ""Done"" now"'`) {
		t.Errorf("declaration must wrap special segments in quotes:\n%s", out)
	}
}

// Bug #3 samples: commas and # must not be hex-escaped (#2C) in the TextConst body.
func TestTextConstBugReportSamples(t *testing.T) {
	src := tcObject(`    PROCEDURE Demo@1();
    BEGIN
      ERROR('Запрещена смена клиента в заказе %1',
            "Source Document Creation");
      ERROR('Есть учтенные связанные заказы, удаление монеты невозможно');
    END;
`)
	_, out := processTestObject(t, src)
	for _, want := range []string{
		`TextConst 'ENU=Запрещена смена клиента в заказе %1;RUS=Запрещена смена клиента в заказе %1'`,
		`TextConst 'ENU=Есть учтенные связанные заказы, удаление монеты невозможно;RUS=Есть учтенные связанные заказы, удаление монеты невозможно'`,
		`ERROR(TextConst1Err,`,
		`"Source Document Creation");`,
		`ERROR(TextConst2Err);`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	for _, bad := range []string{"#2C", "#23", "#3B", "#22", "#27"} {
		if strings.Contains(out, bad) {
			t.Errorf("hex escape %q must not appear anymore:\n%s", bad, out)
		}
	}
}

func TestTextConstSkipTestCodeunit(t *testing.T) {
	src := `OBJECT Codeunit 50046 Test Lift
{
  OBJECT-PROPERTIES
  {
    Date=30.11.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
    Subtype=Test;
  }
  CODE
  {
    PROCEDURE TestSomething@1();
    BEGIN
      MESSAGE('Some helper text here');
    END;

    BEGIN
    END.
  }
}
`
	_, out := processTestObject(t, src)
	if strings.Contains(out, "TextConst") {
		t.Errorf("Subtype=Test codeunits must be skipped by default:\n%s", out)
	}

	cfg, err := config.Parse([]byte(`{"textConst":{"skipTestCodeunits":false}}`))
	if err != nil {
		t.Fatal(err)
	}
	res, err := Process([]byte(src), cfg, testWorkspace(t))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(res.Output), "TextConst1Msg@") {
		t.Errorf("skipTestCodeunits=false must lift again:\n%s", string(res.Output))
	}
}

func TestTextConstAssertExcluded(t *testing.T) {
	src := tcObject(`    PROCEDURE TestDemo@1();
    VAR
      Assert@1000 : Codeunit Assert;
      Actual@1001 : Text;
    BEGIN
      Assert.AreEqual('Expected value here', Actual);
      MESSAGE('Business message text %1', 1);
    END;
`)
	_, out := processTestObject(t, src)
	if !strings.Contains(out, "'Expected value here'") {
		t.Errorf("ASSERT.* prefix mask must exclude qualified test calls:\n%s", out)
	}
	if !strings.Contains(out, "MESSAGE(TextConst1Msg, 1);") {
		t.Errorf("non-assert literals must still lift:\n%s", out)
	}
}

func TestTextConstComparisonAndRangeSkips(t *testing.T) {
	src := tcObject(`    PROCEDURE Demo@1(Status@1000 : Text[20]);
    BEGIN
      IF 'Another code value' <> Status THEN
        Status := 'x';
      IF Status >= 'Lower bound text' THEN
        Status := 'y';
    END;
`)
	_, out := processTestObject(t, src)
	if strings.Contains(out, "TextConst") {
		t.Errorf("comparison operands on either side must not lift:\n%s", out)
	}
}

func TestTextConstTriggerBodies(t *testing.T) {
	src := `OBJECT Table 50044 TextConst Trig
{
  OBJECT-PROPERTIES
  {
    Date=28.11.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  FIELDS
  {
    { 1   ;   ;Entry No.           ;Integer        ;OnValidate=BEGIN
                                                                  IF Entry No. = 0 THEN
                                                                    ERROR('Entry number is missing');
                                                                END;
                                             }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`
	_, out := processTestObject(t, src)
	if !strings.Contains(out, "ERROR(TextConst1Err@") && !strings.Contains(out, "ERROR(TextConst1Err);") {
		t.Errorf("trigger body literal must be lifted:\n%s", out)
	}
	if !strings.Contains(out, "TextConst1Err@1000 : TextConst 'ENU=Entry number is missing;RUS=Entry number is missing';") {
		t.Errorf("global declaration must be created:\n%s", out)
	}
}

func TestTextConstDisabled(t *testing.T) {
	cfg, err := config.Parse([]byte(`{"rules":{"CAL006":{"enabled":false}}}`))
	if err != nil {
		t.Fatal(err)
	}
	ws := testWorkspace(t)
	res, err := Process([]byte(tcObject(`    PROCEDURE Demo@1(A@1000 : Integer);
    BEGIN
      MESSAGE('Amount shows %1 here', A);
    END;
`)), cfg, ws)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(res.Output), "TextConst1Msg") {
		t.Errorf("CAL006 disabled must not lift strings:\n%s", string(res.Output))
	}
}

func TestTextConstIdempotent(t *testing.T) {
	src := tcObject(`    PROCEDURE Demo@1(A@1000 : Integer);
    BEGIN
      MESSAGE('Amount shows %1 here', A);
      ERROR('Failure text %1', A);
    END;
`)
	_, first := processTestObject(t, src)
	_, second := processTestObject(t, first)
	if second != first {
		t.Fatalf("not idempotent:\n--- first  ---\n%s\n--- second ---\n%s", first, second)
	}
}

func TestTextConstCustomExcludesAndLanguages(t *testing.T) {
	cfg, err := config.Parse([]byte(`{
		"textConst": {
			"languages": ["ENU"],
			"excludeFunctions": ["MYTECHFN"],
			"excludePatterns": ["(?i)^jsonkey "]
		}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	ws := testWorkspace(t)
	src := tcObject(`    PROCEDURE Demo@1(Rec@1000 : Variant);
    VAR
      S@1002 : Text;
    BEGIN
      S := MYTECHFN('some technical value');
      S := 'jsonkey holder abc';
      MESSAGE('Plain notice text %1', 1);
    END;
`)
	res, err := Process([]byte(src), cfg, ws)
	if err != nil {
		t.Fatal(err)
	}
	out := string(res.Output)
	if !strings.Contains(out, "'some technical value'") || !strings.Contains(out, "'jsonkey holder abc'") {
		t.Errorf("configured excludes must apply:\n%s", out)
	}
	if !strings.Contains(out, "TextConst 'ENU=Plain notice text %1'") {
		t.Errorf("single-language declaration expected:\n%s", out)
	}
	_ = res
}

func TestLocalTextConstStripsLSuffix(t *testing.T) {
	src := tcObject(`    PROCEDURE CheckBirthDate@1(BirthDateP@1000 : Date);
    VAR
      BirthDateErrL@1001 : TextConst 'ENU=Wrong birth date;RUS=Неверная дата рождения';
    BEGIN
      IF BirthDateP = 0D THEN
        ERROR(BirthDateErrL);
    END;

    PROCEDURE ShowText@2();
    VAR
      TextConst1L@1000 : TextConst 'ENU=Some text here;RUS=Некий текст';
      InvalidXMLL@1001 : TextConst 'ENU=Bad xml text;RUS=Плохой xml-текст';
    BEGIN
      MESSAGE(TextConst1L);
      ERROR(InvalidXMLL);
    END;
`)
	_, out := processTestObject(t, src)
	for _, want := range []string{
		"BirthDateErr@1000 : TextConst 'ENU=Wrong birth date;RUS=Неверная дата рождения';",
		"ERROR(BirthDateErr);",
		"TextConst1@1001 : TextConst",
		"MESSAGE(TextConst1);",
		"InvalidXMLL@1002 : TextConst",
		"ERROR(InvalidXMLL);",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "BirthDateErrL") || strings.Contains(out, "TextConst1L") {
		t.Errorf("stripped-suffix references must be renamed:\n%s", out)
	}
}

func TestLocalTextConstReusesIdenticalGlobal(t *testing.T) {
	src := `OBJECT Codeunit 50047 Local TextConst Reuse
{
  OBJECT-PROPERTIES
  {
    Date=30.11.26;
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
      BirthDateErr@1000 : TextConst 'ENU=Wrong birth date;RUS=Неверная дата рождения';

    PROCEDURE CheckBirthDate@1(BirthDateP@1000 : Date);
    VAR
      BirthDateErrL@1001 : TextConst 'ENU=Wrong birth date;RUS=Неверная дата рождения';
    BEGIN
      IF BirthDateP = 0D THEN
        ERROR(BirthDateErrL);
    END;

    PROCEDURE CheckBirthDateSameName@2(BirthDateP@1000 : Date);
    VAR
      BirthDateErr@1001 : TextConst 'ENU=Wrong birth date;RUS=Неверная дата рождения';
    BEGIN
      IF BirthDateP = 0D THEN
        ERROR(BirthDateErr);
    END;

    BEGIN
    END.
  }
}
`
	_, out := processTestObject(t, src)
	if strings.Contains(out, "BirthDateErrL") {
		t.Errorf("local declaration and references must be gone:\n%s", out)
	}
	if !strings.Contains(out, "ERROR(BirthDateErr);") {
		t.Errorf("references must point to the global constant:\n%s", out)
	}
	if strings.Count(out, "TextConst '") != 1 {
		t.Errorf("no duplicate declaration expected:\n%s", out)
	}
}

func TestLocalTextConstNameConflictWarns(t *testing.T) {
	src := tcObject(`    VAR
      BirthDateErr@1000 : Text[50];

    PROCEDURE CheckBirthDate@1(BirthDateP@1000 : Date);
    VAR
      BirthDateErrL@1001 : TextConst 'ENU=Wrong birth date;RUS=Неверная дата рождения';
    BEGIN
      IF BirthDateP = 0D THEN
        ERROR(BirthDateErrL);
    END;
`)
	res, out := processTestObject(t, src)
	if !strings.Contains(out, "BirthDateErrL@1001 : TextConst") {
		t.Errorf("conflicting local must not be moved:\n%s", out)
	}
	found := false
	for _, d := range res.Diagnostics {
		if d.Rule == config.RuleLocalTextConst && !d.Fixed && d.Severity == SeverityWarning &&
			strings.Contains(d.Message, "not moved automatically") {
			found = true
		}
	}
	if !found {
		t.Errorf("expected CAL004 warning, got %+v", res.Diagnostics)
	}
}

func hasWarningOrInfo(diags []Diagnostic, rule, substr string) bool {
	for _, d := range diags {
		if d.Rule == rule && strings.Contains(d.Message, substr) {
			return true
		}
	}
	return false
}


