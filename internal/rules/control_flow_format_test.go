package rules

import (
	"strings"
	"testing"

	"prereviewcal/internal/config"
)

func formatBodyFull(body string) string {
	cur := body
	if next, changed := applyBeginPlacement(cur, "\r\n", nil, 132, 4, 2); changed {
		cur = next
	}
	if next, changed := applySpacing(cur, nil); changed {
		cur = next
	}
	if next, changed := applyIndentation(cur, 4, 2, false); changed {
		cur = next
	}
	return cur
}

func assertFormatIdempotent(t *testing.T, name, in, want string) {
	t.Helper()
	got := formatBodyFull(in)
	if got != want {
		t.Fatalf("%s mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", name, got, want)
	}
	got2 := formatBodyFull(got)
	if got2 != got {
		t.Fatalf("%s not idempotent:\n--- PASS 1 ---\n%s\n--- PASS 2 ---\n%s", name, got, got2)
	}
}

// Task 3.1.1: single-line IF keeps THEN in IF's line; THEN and ELSE are the last
// words on their lines except THEN BEGIN, ELSE BEGIN, and trailing comments.
func TestFormatSingleLineIfThenElse(t *testing.T) {
	in := strings.Join([]string{
		"    BEGIN",
		"      IF СкладФильтр <> '' THEN x := DELSTR(СкладФильтр, 1, 1);",
		"      IF СкладФильтр <> '' THEN BEGIN",
		"        DoA();",
		"      END;",
		"      IF СкладФильтр <> '' THEN // a comment",
		"        DoB();",
		"      IF Condition",
		"      THEN SalesLine.TESTFIELD(\"Return Qty. Received\", 0)",
		"      ELSE SalesLine.TESTFIELD(\"Return Receipt No.\", '');",
		"      IF FlagL THEN Do1() ELSE Do2();",
		"    END;",
	}, "\r\n") + "\r\n"

	want := strings.Join([]string{
		"    BEGIN",
		"      IF СкладФильтр <> '' THEN",
		"        x := DELSTR(СкладФильтр, 1, 1);",
		"      IF СкладФильтр <> '' THEN BEGIN",
		"        DoA();",
		"      END;",
		"      IF СкладФильтр <> '' THEN // a comment",
		"        DoB();",
		"      IF Condition THEN",
		"        SalesLine.TESTFIELD(\"Return Qty. Received\", 0)",
		"      ELSE",
		"        SalesLine.TESTFIELD(\"Return Receipt No.\", '');",
		"      IF FlagL THEN",
		"        Do1()",
		"      ELSE",
		"        Do2();",
		"    END;",
	}, "\r\n") + "\r\n"

	assertFormatIdempotent(t, "single-line IF/THEN/ELSE", in, want)
}

// Task 3.1.2: multiline IF/WHILE puts THEN/DO on its own line directly under IF/WHILE,
// aligns condition continuation lines, and keeps THEN BEGIN / DO BEGIN on one line.
func TestFormatMultilineIfAndWhile(t *testing.T) {
	in := strings.Join([]string{
		"    BEGIN",
		"      IF (\"Document Type\" <> \"Document Type\"::\"Return Order\")",
		"         AND NOT Ext36Functions.isCitiWarrantyCrMemo(Rec) // LCG KMU STR18742 29.04.2021",
		"      THEN",
		"      BEGIN",
		"        DoSomething();",
		"      END;",
		"",
		"      IF (Cust.\"Overprice Customer Group\" = '') AND",
		"                  (Cust.\"Customer Type\" = Cust.\"Customer Type\"::Customer) THEN // LCG AVA KP1010 13.03.2008",
		"                  ERROR('Err');",
		"",
		"      IF Condition1 AND",
		"        Condition2 THEN BEGIN",
		"        DoWork();",
		"      END;",
		"",
		"      WHILE (CountL > 0) AND",
		"            (ActiveL) DO",
		"      BEGIN",
		"        CountL -= 1;",
		"      END;",
		"    END;",
	}, "\r\n") + "\r\n"

	want := strings.Join([]string{
		"    BEGIN",
		"      IF (\"Document Type\" <> \"Document Type\"::\"Return Order\")",
		"         AND NOT Ext36Functions.isCitiWarrantyCrMemo(Rec) // LCG KMU STR18742 29.04.2021",
		"      THEN BEGIN",
		"        DoSomething();",
		"      END;",
		"",
		"      IF (Cust.\"Overprice Customer Group\" = '') AND",
		"         (Cust.\"Customer Type\" = Cust.\"Customer Type\"::Customer)",
		"      THEN // LCG AVA KP1010 13.03.2008",
		"        ERROR('Err');",
		"",
		"      IF Condition1 AND",
		"         Condition2",
		"      THEN BEGIN",
		"        DoWork();",
		"      END;",
		"",
		"      WHILE (CountL > 0) AND",
		"            (ActiveL)",
		"      DO BEGIN",
		"        CountL -= 1;",
		"      END;",
		"    END;",
	}, "\r\n") + "\r\n"

	assertFormatIdempotent(t, "multiline IF/WHILE", in, want)
}

// Task 3.1.3: ELSE IF and END ELSE IF split IF to the next line shifted by +2.
func TestFormatElseIfAndEndElseIf(t *testing.T) {
	in := strings.Join([]string{
		"    BEGIN",
		"      IF \"Document Type\" = \"Document Type\"::Order THEN",
		"        SalesLine.SETFILTER(\"Quantity Shipped\", '<>0')",
		"      ELSE IF \"Document Type\" = \"Document Type\"::Invoice THEN BEGIN",
		"        DoInvoice();",
		"      END ELSE IF \"Document Type\" = \"Document Type\"::Quote THEN",
		"        DoQuote();",
		"      AfterAll();",
		"    END;",
	}, "\r\n") + "\r\n"

	want := strings.Join([]string{
		"    BEGIN",
		"      IF \"Document Type\" = \"Document Type\"::Order THEN",
		"        SalesLine.SETFILTER(\"Quantity Shipped\", '<>0')",
		"      ELSE",
		"        IF \"Document Type\" = \"Document Type\"::Invoice THEN BEGIN",
		"          DoInvoice();",
		"        END ELSE",
		"          IF \"Document Type\" = \"Document Type\"::Quote THEN",
		"            DoQuote();",
		"      AfterAll();",
		"    END;",
	}, "\r\n") + "\r\n"

	assertFormatIdempotent(t, "ELSE IF and END ELSE IF", in, want)
}

// Task 3.2: CASE formatting — ELSE shifted +2 from CASE, single-line arms moved
// to next line +2, BEGIN in arms and in ELSE moved to next line +2 with END under BEGIN,
// and IF..ELSE inside CASE arms keeps IF-owned ELSE behavior.
func TestFormatCaseArmsAndElse(t *testing.T) {
	in := strings.Join([]string{
		"    BEGIN",
		"      CASE WebRequestQueueP.WebSetupID OF",
		"        ' ':; // common APIs to mock;",
		"        200: EXIT(TRUE); // LCG PSY NAV-46640 20.10.2026",
		"        201: BEGIN",
		"          GTDLoadingBufferL.MODIFYALL(\"Send Status\", GTDLoadingBufferL.\"Send Status\"::Completed);",
		"          COMMIT();",
		"        END;",
		"        300: IF FlagL THEN",
		"          DoFlag()",
		"        ELSE",
		"        BEGIN",
		"          DoNoFlag();",
		"        END;",
		"      ELSE BEGIN",
		"        Processed := FALSE;",
		"      END;",
		"      END;",
		"",
		"      CASE Status OF",
		"        1: DoOne();",
		"      ELSE",
		"        Processed := FALSE;",
		"        Done := TRUE;",
		"      END;",
		"    END;",
	}, "\r\n") + "\r\n"

	want := strings.Join([]string{
		"    BEGIN",
		"      CASE WebRequestQueueP.WebSetupID OF",
		"        ' ':",
		"          ; // common APIs to mock;",
		"        200:",
		"          EXIT(TRUE); // LCG PSY NAV-46640 20.10.2026",
		"        201:",
		"          BEGIN",
		"            GTDLoadingBufferL.MODIFYALL(\"Send Status\", GTDLoadingBufferL.\"Send Status\"::Completed);",
		"            COMMIT();",
		"          END;",
		"        300:",
		"          IF FlagL THEN",
		"            DoFlag()",
		"          ELSE BEGIN",
		"            DoNoFlag();",
		"          END;",
		"        ELSE",
		"          BEGIN",
		"            Processed := FALSE;",
		"          END;",
		"      END;",
		"",
		"      CASE Status OF",
		"        1:",
		"          DoOne();",
		"        ELSE",
		"          Processed := FALSE;",
		"          Done := TRUE;",
		"      END;",
		"    END;",
	}, "\r\n") + "\r\n"

	assertFormatIdempotent(t, "CASE formatting", in, want)
}

// Task 3.3: REPEAT always starts on a new line shifted by +2, UNTIL aligns under REPEAT.
func TestFormatRepeatUntilPlacement(t *testing.T) {
	in := strings.Join([]string{
		"    BEGIN",
		"      IF SalesLineL.FINDSET() THEN REPEAT",
		"        TotalL += SalesLineL.Amount;",
		"      UNTIL SalesLineL.NEXT() = 0;",
		"      REPEAT DoStep(); UNTIL DoneL;",
		"      AfterLoop();",
		"    END;",
	}, "\r\n") + "\r\n"

	want := strings.Join([]string{
		"    BEGIN",
		"      IF SalesLineL.FINDSET() THEN",
		"        REPEAT",
		"          TotalL += SalesLineL.Amount;",
		"        UNTIL SalesLineL.NEXT() = 0;",
		"      REPEAT",
		"        DoStep();",
		"      UNTIL DoneL;",
		"      AfterLoop();",
		"    END;",
	}, "\r\n") + "\r\n"

	assertFormatIdempotent(t, "REPEAT/UNTIL placement", in, want)
}

// Task 3.4: split multiple commands separated by ';' onto separate lines,
// leaving ';' inside strings, comments, and parens untouched.
func TestFormatSplitMultipleStatementsPerLine(t *testing.T) {
	in := strings.Join([]string{
		"    BEGIN",
		"      _SalesLine.MODIFY(FALSE); CheckSignCorrDocRules();",
		"      MESSAGE('a; b'); DoNext(); // trailing; comment",
		"      A := 1; B := 2; C := 3;",
		"    END;",
	}, "\r\n") + "\r\n"

	want := strings.Join([]string{
		"    BEGIN",
		"      _SalesLine.MODIFY(FALSE);",
		"      CheckSignCorrDocRules();",
		"      MESSAGE('a; b');",
		"      DoNext(); // trailing; comment",
		"      A := 1;",
		"      B := 2;",
		"      C := 3;",
		"    END;",
	}, "\r\n") + "\r\n"

	assertFormatIdempotent(t, "split multiple statements", in, want)
}

// Bugs-3 task 4: ';' directly after THEN stays on the same line (IF ... THEN;),
// while a following statement is still split onto the next line by the ';' rule.
// The exception applies to THEN only, not DO / ELSE.
func TestFormatIfThenSemicolonKeptOnOneLine(t *testing.T) {
	in := strings.Join([]string{
		"    BEGIN",
		"      IF _SalesHeader.FIND('-') THEN;",
		"      IF A.INSERT() THEN; NextStmt();",
		"      IF ChangeLogEntryTmpL.INSERT() THEN; // LCG SVD NAV-40167 31.10.2024",
		"      WHILE A.COUNT() > 0 DO;",
		"      IF FlagL THEN DoA()",
		"      ELSE;",
		"    END;",
	}, "\r\n") + "\r\n"

	want := strings.Join([]string{
		"    BEGIN",
		"      IF _SalesHeader.FIND('-') THEN;",
		"      IF A.INSERT() THEN;",
		"      NextStmt();",
		"      IF ChangeLogEntryTmpL.INSERT() THEN; // LCG SVD NAV-40167 31.10.2024",
		"      WHILE A.COUNT() > 0 DO",
		"        ;",
		"      IF FlagL THEN",
		"        DoA()",
		"      ELSE",
		"        ;",
		"    END;",
	}, "\r\n") + "\r\n"

	assertFormatIdempotent(t, "IF ... THEN; kept on one line", in, want)
}

// Bugs-3 task 4 end-to-end: IF ... THEN; (incl. CAL020 zero-arg paren insertion and a
// trailing LCG marker comment) must stay on one line and be idempotent through Process().
func TestIfThenSemicolonEndToEnd(t *testing.T) {
	src := `OBJECT Codeunit 50046 IF THEN Semicolon
{
  OBJECT-PROPERTIES
  {
    Date=05.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE Demo@1();
    VAR
      _SalesHeaderL@1000 : Record 36;
      ChangeLogEntryTmpL@1001 : Record 36;
    BEGIN
      IF _SalesHeaderL.FIND('-') THEN;
      IF ChangeLogEntryTmpL.INSERT THEN; // LCG SVD NAV-40167 31.10.2024
    END;

    BEGIN
    END.
  }
}
`
	_, out := processTestObject(t, src)
	want := "      IF _SalesHeaderL.FIND('-') THEN;\n" +
		"      IF ChangeLogEntryTmpL.INSERT(FALSE) THEN; // LCG SVD NAV-40167 31.10.2024"
	if !strings.Contains(out, want) {
		t.Fatalf("IF ... THEN; e2e mismatch:\n--- WANT ---\n%s\n--- GOT ---\n%s", want, out)
	}

	res2, out2 := processTestObject(t, out)
	if res2.Changed {
		t.Fatalf("IF ... THEN; not idempotent:\n--- PASS 1 ---\n%s\n--- PASS 2 ---\n%s", out, out2)
	}
}

// Bugs-3 task 4 end-to-end through Process(): a wrapped multiline IF condition with a
// function call keeps its argument indentation (+3 for IF), aligns THEN BEGIN directly under
// IF, and is idempotent on the second Process pass.
func TestMultilineIfThenBeginEndToEnd(t *testing.T) {
	src := `OBJECT Codeunit 50048 Multiline IF Then Begin
{
  OBJECT-PROPERTIES
  {
    Date=05.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE Demo@1();
    VAR
      _TelemarkSelectionHeaderL@1000 : Record 50900;
      _SalesHeaderL@1001 : Record 36;
      TelemarkSelectionLineL@1002 : Record 50901;
    BEGIN
      IF CREATEDATETIME(
         _TelemarkSelectionHeaderL."Starting Date",
         _TelemarkSelectionHeaderL."Starting Time") < CURRENTDATETIME()
      THEN BEGIN
        DoA();
        DoA2();
      END;
      IF NOT _SalesHeaderL.GET(
         _SalesHeaderL."Document Type"::Order, TelemarkSelectionLineL."No.")
      THEN BEGIN
        DoB();
        DoB2();
      END;
    END;

    BEGIN
    END.
  }
}
`
	res1, out := processTestObject(t, src)
	want := "      IF CREATEDATETIME(\n" +
		"         _TelemarkSelectionHeaderL.\"Starting Date\",\n" +
		"         _TelemarkSelectionHeaderL.\"Starting Time\") < CURRENTDATETIME()\n" +
		"      THEN BEGIN\n" +
		"        DoA();\n" +
		"        DoA2();\n" +
		"      END;\n" +
		"      IF NOT _SalesHeaderL.GET(\n" +
		"         _SalesHeaderL.\"Document Type\"::Order, TelemarkSelectionLineL.\"No.\")\n" +
		"      THEN BEGIN\n" +
		"        DoB();\n" +
		"        DoB2();\n" +
		"      END;"
	if !strings.Contains(out, want) {
		t.Fatalf("multiline IF THEN BEGIN e2e mismatch:\n--- WANT ---\n%s\n--- GOT ---\n%s", want, out)
	}
	for _, d := range res1.Diagnostics {
		if d.Severity == SeverityWarning && !d.Fixed && strings.Contains(d.Message, "character limit") {
			t.Errorf("unexpected overlong-line warning: %+v", d)
		}
	}

	res2, out2 := processTestObject(t, out)
	if res2.Changed {
		t.Fatalf("multiline IF THEN BEGIN not idempotent:\n--- PASS 1 ---\n%s\n--- PASS 2 ---\n%s", out, out2)
	}
}

// End-to-end test through full Process() pipeline verifying rules 3.1-3.4 + CAL020 + idempotency.
func TestControlFlowFormattingEndToEnd(t *testing.T) {
	src := `OBJECT Codeunit 50045 Control Flow Format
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
    PROCEDURE Demo@1(StatusP@1000 : Integer;FlagP@1001 : Boolean);
    VAR
      SalesLineL@1002 : Record 37;
    BEGIN
      IF SalesLineL.FINDSET THEN REPEAT
        SalesLineL.MODIFY(FALSE); CheckRules;
      UNTIL SalesLineL.NEXT = 0;

      CASE StatusP OF
        200: EXIT;
      ELSE BEGIN
        IF (StatusP > 0) AND
           (FlagP) THEN
        BEGIN
          CheckRules;
        END ELSE IF StatusP = 0 THEN
          EXIT;
      END;
      END;
    END;

    LOCAL PROCEDURE CheckRules@2();
    BEGIN
    END;

    BEGIN
    END.
  }
}
`
	res1, out := processTestObject(t, src)
	expectedSubstrings := []string{
		"      IF SalesLineL.FINDSET() THEN\n        REPEAT\n          SalesLineL.MODIFY(FALSE);\n          CheckRules();\n        UNTIL SalesLineL.NEXT() = 0;",
		"      CASE StatusP OF\n        200:\n          EXIT;\n        ELSE\n          IF (StatusP > 0) AND\n             FlagP\n          THEN\n            CheckRules()\n          ELSE\n            IF StatusP = 0 THEN\n              EXIT;\n      END;",
	}
	for _, sub := range expectedSubstrings {
		if !strings.Contains(out, sub) {
			t.Errorf("expected substring not found:\n--- WANT ---\n%s\n--- GOT ---\n%s", sub, out)
		}
	}

	// Verify idempotency.
	res2, err := Process(res1.Output, config.Default(), testWorkspace(t))
	if err != nil {
		t.Fatal(err)
	}
	if res2.Changed {
		t.Errorf("full pipeline not idempotent:\n%s", string(res2.Output))
	}
}

func TestFormatAssertErrorAndInlineBeginEnd(t *testing.T) {
	in := strings.Join([]string{
		"    BEGIN",
		"      IF GenJnlLine.\"Payroll Ledger Entry No.\" <> 0 THEN BEGIN",
		"        PayrollLedgerEntry.GET(GenJnlLine.\"Payroll Ledger Entry No.\");",
		"        IF PayrollLedgerEntry.\"Action Start Date\" < PayrollLedgerEntry.\"Period End Date\" THEN BEGIN",
		"          PayrollLedgerEntry.\"Future Period Vacation Posted\" := TRUE;",
		"          ASSERTERROR BEGIN PayrollLedgerEntry.MODIFY; END",
		"        END;",
		"      END;",
		"    END;",
	}, "\r\n") + "\r\n"

	want := strings.Join([]string{
		"    BEGIN",
		"      IF GenJnlLine.\"Payroll Ledger Entry No.\" <> 0 THEN BEGIN",
		"        PayrollLedgerEntry.GET(GenJnlLine.\"Payroll Ledger Entry No.\");",
		"        IF PayrollLedgerEntry.\"Action Start Date\" < PayrollLedgerEntry.\"Period End Date\" THEN BEGIN",
		"          PayrollLedgerEntry.\"Future Period Vacation Posted\" := TRUE;",
		"          ASSERTERROR BEGIN",
		"            PayrollLedgerEntry.MODIFY;",
		"          END",
		"        END;",
		"      END;",
		"    END;",
	}, "\r\n") + "\r\n"

	assertFormatIdempotent(t, "ASSERTERROR inline BEGIN ... END", in, want)

	inMore := strings.Join([]string{
		"    BEGIN",
		"      ASSERTERROR BEGIN PayrollLedgerEntry.MODIFY END;",
		"      ASSERTERROR",
		"      BEGIN",
		"        DoA();",
		"        DoB();",
		"      END;",
		"      IF Cond THEN BEGIN DoA(); DoB(); END;",
		"      IF Cond THEN BEGIN DoA(); DoB() END ELSE BEGIN DoC(); DoD() END;",
		"      BEGIN REPEAT DoStep(); UNTIL DoneL; END;",
		"      BEGIN END;",
		"    END;",
	}, "\r\n") + "\r\n"

	wantMore := strings.Join([]string{
		"    BEGIN",
		"      ASSERTERROR BEGIN",
		"        PayrollLedgerEntry.MODIFY",
		"      END;",
		"      ASSERTERROR BEGIN",
		"        DoA();",
		"        DoB();",
		"      END;",
		"      IF Cond THEN BEGIN",
		"        DoA();",
		"        DoB();",
		"      END;",
		"      IF Cond THEN BEGIN",
		"        DoA();",
		"        DoB()",
		"      END ELSE BEGIN",
		"        DoC();",
		"        DoD()",
		"      END;",
		"      BEGIN",
		"        REPEAT",
		"          DoStep();",
		"        UNTIL DoneL;",
		"      END;",
		"      BEGIN END;",
		"    END;",
	}, "\r\n") + "\r\n"

	assertFormatIdempotent(t, "inline BEGIN/END variants", inMore, wantMore)
}

func TestAssertErrorInlineBeginEndNoFalseIndentDiag(t *testing.T) {
	src := "OBJECT Codeunit 50059 AssertError Inline Begin\r\n" +
		"{\r\n" +
		"  OBJECT-PROPERTIES\r\n" +
		"  {\r\n" +
		"    Date=25.12.26;\r\n" +
		"    Time=12:00:00;\r\n" +
		"    Modified=Yes;\r\n" +
		"    Version List=TEST;\r\n" +
		"  }\r\n" +
		"  PROPERTIES\r\n" +
		"  {\r\n" +
		"  }\r\n" +
		"  CODE\r\n" +
		"  {\r\n" +
		"    PROCEDURE TestAssert@1();\r\n" +
		"    VAR\r\n" +
		"      GenJnlLine@1000 : Record 81;\r\n" +
		"      PayrollLedgerEntry@1001 : Record 50000;\r\n" +
		"    BEGIN\r\n" +
		"      IF GenJnlLine.\"Payroll Ledger Entry No.\" <> 0 THEN BEGIN\r\n" +
		"        PayrollLedgerEntry.GET(GenJnlLine.\"Payroll Ledger Entry No.\");\r\n" +
		"        IF PayrollLedgerEntry.\"Action Start Date\" < PayrollLedgerEntry.\"Period End Date\" THEN BEGIN\r\n" +
		"          PayrollLedgerEntry.\"Future Period Vacation Posted\" := TRUE;\r\n" +
		"          ASSERTERROR BEGIN PayrollLedgerEntry.MODIFY; END\r\n" +
		"        END;\r\n" +
		"      END;\r\n" +
		"    END;\r\n" +
		"\r\n" +
		"    BEGIN\r\n" +
		"    END.\r\n" +
		"  }\r\n" +
		"}\r\n"

	cfg := config.Default()
	res, err := ProcessWithOptions([]byte(src), cfg, nil, ProcessOptions{Mode: ModeFix})
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range res.Diagnostics {
		if d.Rule == config.RuleIndentation {
			t.Errorf("unexpected CAL030 indentation diagnostic on inline ASSERTERROR BEGIN..END: %+v", d)
		}
	}
	wantBlock := "          ASSERTERROR BEGIN\r\n" +
		"            PayrollLedgerEntryL.MODIFY(FALSE);\r\n" +
		"          END\r\n" +
		"        END;\r\n" +
		"      END;\r\n" +
		"    END;\r\n"
	if !strings.Contains(string(res.Output), wantBlock) {
		t.Fatalf("formatted output mismatch:\n--- WANT SUBSTRING ---\n%s\n--- GOT ---\n%s", wantBlock, string(res.Output))
	}

	res2, err := ProcessWithOptions(res.Output, cfg, nil, ProcessOptions{Mode: ModeFix})
	if err != nil {
		t.Fatal(err)
	}
	if res2.Changed {
		t.Fatalf("second pass changed formatted output:\n%s", string(res2.Output))
	}
}

// strayEndCodeunit wraps CODE section lines (already CRLF-terminated) in a minimal
// codeunit whose documentation block closes the section.
func strayEndCodeunit(code string) string {
	return "OBJECT Codeunit 50061 Stray End Guard\r\n" +
		"{\r\n" +
		"  OBJECT-PROPERTIES\r\n" +
		"  {\r\n" +
		"    Date=25.12.26;\r\n" +
		"    Time=12:00:00;\r\n" +
		"    Modified=Yes;\r\n" +
		"    Version List=TEST;\r\n" +
		"  }\r\n" +
		"  PROPERTIES\r\n" +
		"  {\r\n" +
		"  }\r\n" +
		"  CODE\r\n" +
		"  {\r\n" +
		code +
		"    BEGIN\r\n" +
		"    END.\r\n" +
		"  }\r\n" +
		"}\r\n"
}

// Three BEGIN and four END (the ASSERTERROR BEGIN was removed): the broken procedure
// must stay byte-identical, no END may escape the procedure, and no false CAL030/CAL031
// may be reported inside it, while the neighbouring valid procedure is still formatted.
func TestFormatStrayEndProcedureLeftUntouched(t *testing.T) {
	broken := strings.Join([]string{
		"    PROCEDURE Test@1();",
		"    BEGIN",
		"      IF GenJnlLine.\"Payroll Ledger Entry No.\" <> 0 THEN BEGIN",
		"        PayrollLedgerEntry.GET(GenJnlLine.\"Payroll Ledger Entry No.\");",
		"        IF PayrollLedgerEntry.\"Action Start Date\" < PayrollLedgerEntry.\"Period End Date\" THEN BEGIN",
		"          PayrollLedgerEntry.\"Future Period Vacation Posted\" := TRUE;",
		"          ASSERTERROR",
		"            PayrollLedgerEntry.MODIFY;",
		"          END",
		"        END;",
		"      END;",
		"    END;",
	}, "\r\n") + "\r\n"
	good := strings.Join([]string{
		"    PROCEDURE Good@2();",
		"    BEGIN",
		"    DoGood();",
		"          IF TRUE THEN",
		"    DoGood2();",
		"    END;",
	}, "\r\n") + "\r\n"
	src := strayEndCodeunit(broken + "\r\n" + good + "\r\n")

	res, err := ProcessWithOptions([]byte(src), config.Default(), nil, ProcessOptions{Mode: ModeFix})
	if err != nil {
		t.Fatal(err)
	}
	out := string(res.Output)
	if !strings.Contains(out, broken) {
		t.Fatalf("broken procedure must stay untouched:\n--- WANT SUBSTRING ---\n%s\n--- GOT ---\n%s", broken, out)
	}
	wantGood := "    BEGIN\r\n      DoGood();\r\n      IF TRUE THEN\r\n        DoGood2();\r\n    END;\r\n"
	if !strings.Contains(out, wantGood) {
		t.Fatalf("valid neighbouring procedure not formatted:\n--- WANT SUBSTRING ---\n%s\n--- GOT ---\n%s", wantGood, out)
	}
	start := strings.Index(src, broken)
	first := strings.Count(src[:start], "\n") + 1
	last := first + strings.Count(broken, "\n") - 1
	for _, d := range res.Diagnostics {
		if (d.Rule == config.RuleIndentation || d.Rule == config.RuleBeginPlacement) && d.Line >= first && d.Line <= last {
			t.Errorf("false %s diagnostic inside broken procedure (line %d): %s", d.Rule, d.Line, d.Message)
		}
	}
}

// A trigger whose body has one END too many must be left untouched so no END
// escapes the trigger block and no false CAL030/CAL031 diagnostics are reported.
func TestFormatStrayEndTriggerLeftUntouched(t *testing.T) {
	trigger := strings.Join([]string{
		"    OnRun=BEGIN",
		"      IF A THEN BEGIN",
		"      DoA();",
		"        IF B THEN BEGIN",
		"          DoB();",
		"        END;",
		"    END;",
		"    END;",
		"    END;",
	}, "\r\n") + "\r\n"
	src := strings.Join([]string{
		"OBJECT Codeunit 50063 Stray Trigger End",
		"{",
		"  OBJECT-PROPERTIES",
		"  {",
		"    Date=25.12.26;",
		"    Time=12:00:00;",
		"    Modified=Yes;",
		"    Version List=TEST;",
		"  }",
		"  PROPERTIES",
		"  {",
		strings.TrimSuffix(trigger, "\r\n"),
		"  }",
		"  CODE",
		"  {",
		"    BEGIN",
		"    END.",
		"  }",
		"}",
		"",
	}, "\r\n")
	res, err := ProcessWithOptions([]byte(src), config.Default(), nil, ProcessOptions{Mode: ModeFix})
	if err != nil {
		t.Fatal(err)
	}
	if out := string(res.Output); !strings.Contains(out, trigger) {
		t.Fatalf("trigger with stray END must stay untouched:\n--- WANT SUBSTRING ---\n%s\n--- GOT ---\n%s", trigger, out)
	}
	for _, d := range res.Diagnostics {
		if d.Rule == config.RuleIndentation || d.Rule == config.RuleBeginPlacement {
			t.Errorf("unexpected %s diagnostic on trigger with stray END (line %d): %s", d.Rule, d.Line, d.Message)
		}
	}
}

// An unclosed BEGIN (no matching END) must leave the procedure body untouched.
func TestFormatUnclosedBeginProcedureLeftUntouched(t *testing.T) {
	unclosed := "    PROCEDURE Unclosed@1();\r\n" +
		"    BEGIN\r\n" +
		"    IF A THEN BEGIN\r\n" +
		"    DoA();\r\n" +
		"    END;\r\n"
	src := "OBJECT Codeunit 50064 Unclosed Begin\r\n" +
		"{\r\n" +
		"  OBJECT-PROPERTIES\r\n" +
		"  {\r\n" +
		"    Date=25.12.26;\r\n" +
		"    Time=12:00:00;\r\n" +
		"    Modified=Yes;\r\n" +
		"    Version List=TEST;\r\n" +
		"  }\r\n" +
		"  PROPERTIES\r\n" +
		"  {\r\n" +
		"  }\r\n" +
		"  CODE\r\n" +
		"  {\r\n" +
		unclosed +
		"  }\r\n" +
		"}\r\n"
	res, err := ProcessWithOptions([]byte(src), config.Default(), nil, ProcessOptions{Mode: ModeFix})
	if err != nil {
		t.Fatal(err)
	}
	if out := string(res.Output); !strings.Contains(out, unclosed) {
		t.Fatalf("unclosed BEGIN procedure must stay untouched:\n--- WANT SUBSTRING ---\n%s\n--- GOT ---\n%s", unclosed, out)
	}
}

// Valid procedures followed by the three legal top-level shapes (a stray semicolon,
// an attribute, and the documentation block) must still be formatted.
func TestFormatValidProcedureBeforeTopLevelShapes(t *testing.T) {
	code := strings.Join([]string{
		"    PROCEDURE First@1();",
		"    BEGIN",
		"    DoFirst();",
		"    END;;",
		"    PROCEDURE Second@2();",
		"    BEGIN",
		"    DoSecond();",
		"    END;",
		"",
		"    [TryFunction]",
		"    PROCEDURE Third@3();",
		"    BEGIN",
		"    DoThird();",
		"    END;",
		"",
	}, "\r\n")
	res, err := ProcessWithOptions([]byte(strayEndCodeunit(code)), config.Default(), nil, ProcessOptions{Mode: ModeFix})
	if err != nil {
		t.Fatal(err)
	}
	out := string(res.Output)
	for _, want := range []string{
		"    BEGIN\r\n      DoFirst();\r\n    END;;\r\n",
		"    BEGIN\r\n      DoSecond();\r\n    END;\r\n",
		"    BEGIN\r\n      DoThird();\r\n    END;\r\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("expected formatted procedure body not found:\n--- WANT SUBSTRING ---\n%s\n--- GOT ---\n%s", want, out)
		}
	}
}

// Negative: a valid procedure with three BEGIN and three END; around ASSERTERROR
// must be left exactly as written and stay idempotent end to end.
func TestFormatValidNestedAssertErrorProcedureUnchanged(t *testing.T) {
	proc := strings.Join([]string{
		"    PROCEDURE Nested@1();",
		"    BEGIN",
		"      IF GenJnlLine.\"Payroll Ledger Entry No.\" <> 0 THEN BEGIN",
		"        PayrollLedgerEntry.GET(GenJnlLine.\"Payroll Ledger Entry No.\");",
		"        IF PayrollLedgerEntry.\"Action Start Date\" < PayrollLedgerEntry.\"Period End Date\" THEN BEGIN",
		"          PayrollLedgerEntry.\"Future Period Vacation Posted\" := TRUE;",
		"          ASSERTERROR",
		"            PayrollLedgerEntry.MODIFY;",
		"        END;",
		"      END;",
		"    END;",
	}, "\r\n") + "\r\n"
	src := strayEndCodeunit(proc + "\r\n")
	res, err := ProcessWithOptions([]byte(src), config.Default(), nil, ProcessOptions{Mode: ModeFix})
	if err != nil {
		t.Fatal(err)
	}
	if out := string(res.Output); !strings.Contains(out, proc) {
		t.Fatalf("valid nested ASSERTERROR procedure must not change:\n--- WANT SUBSTRING ---\n%s\n--- GOT ---\n%s", proc, out)
	}
	for _, d := range res.Diagnostics {
		if d.Rule == config.RuleIndentation || d.Rule == config.RuleBeginPlacement {
			t.Errorf("unexpected %s diagnostic on valid nested procedure (line %d): %s", d.Rule, d.Line, d.Message)
		}
	}
	res2, err := ProcessWithOptions(res.Output, config.Default(), nil, ProcessOptions{Mode: ModeFix})
	if err != nil {
		t.Fatal(err)
	}
	if res2.Changed {
		t.Fatalf("second pass changed valid nested procedure:\n%s", string(res2.Output))
	}
}
