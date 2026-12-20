package syntax

import (
	"testing"
)

const (
	debtCodePrefix = "OBJECT Codeunit 50601 Debt Code\r\n{\r\n  CODE\r\n  {\r\n"
	debtCodeSuffix = "  }\r\n}\r\n"
)

func debtProcedure(body string) string {
	return debtCodePrefix + "    PROCEDURE P@1();\r\n    BEGIN\r\n" + body + "\r\n    END;\r\n" + debtCodeSuffix
}

func parseDebtNoDiagnostics(t *testing.T, src string) *Tree {
	t.Helper()
	tree := Parse([]byte(src))
	if tree.Render() != src {
		t.Fatalf("render mismatch:\n got=%q\nwant=%q", tree.Render(), src)
	}
	assertTreeInvariants(t, src, tree)
	if len(tree.Diagnostics) != 0 {
		t.Fatalf("unexpected diagnostics (%d): %+v", len(tree.Diagnostics), tree.Diagnostics)
	}
	return tree
}

func parseDebtExpectDiagnostic(t *testing.T, src, wantMsg string) *Tree {
	t.Helper()
	tree := Parse([]byte(src))
	if tree.Render() != src {
		t.Fatalf("render mismatch:\n got=%q\nwant=%q", tree.Render(), src)
	}
	assertTreeInvariants(t, src, tree)
	if len(tree.Diagnostics) == 0 {
		t.Fatalf("expected syntax diagnostic %q, got none", wantMsg)
	}
	found := false
	for _, d := range tree.Diagnostics {
		if d.Code != DiagCodeSyntax {
			t.Fatalf("unexpected diagnostic code %q in %+v", d.Code, tree.Diagnostics)
		}
		if d.Message == wantMsg {
			found = true
		}
	}
	if !found {
		t.Fatalf("diagnostics %+v do not contain %q", tree.Diagnostics, wantMsg)
	}
	return tree
}

func TestDebtD1Positive(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{
			name: "Code statement in OnRun",
			src: "OBJECT Table 50100 Debt D1 OnRun\r\n" +
				"{\r\n" +
				"  PROPERTIES\r\n" +
				"  {\r\n" +
				"    OnRun=VAR\r\n" +
				"            X@1000 : Integer;\r\n" +
				"          BEGIN\r\n" +
				"            Code;\r\n" +
				"          END;\r\n" +
				"  }\r\n" +
				"  FIELDS\r\n" +
				"  {\r\n" +
				"    { 1   ;   ;Code                ;Code20         }\r\n" +
				"  }\r\n" +
				"  CODE\r\n" +
				"  {\r\n" +
				"    BEGIN\r\n" +
				"    END.\r\n" +
				"  }\r\n" +
				"}\r\n",
		},
		{
			name: "Code call in procedure",
			src:  debtProcedure("      Code(GenJnlLine, TRUE);"),
		},
		{
			name: "Code assignment inside repeat",
			src: debtProcedure("      REPEAT\r\n" +
				"        Code := SalesLineDiscount.Code;\r\n" +
				"      UNTIL Code = '';"),
		},
		{
			name: "Object.GET and Object.TESTFIELD in field OnValidate",
			src: "OBJECT Table 50101 Debt D1 Object\r\n" +
				"{\r\n" +
				"  FIELDS\r\n" +
				"  {\r\n" +
				"    { 1   ;   ;\"Object Type to Run\"  ;Option         ;OnValidate=VAR\r\n" +
				"                                                            Compiled@1000 : Boolean;\r\n" +
				"                                                          BEGIN\r\n" +
				"                                                            IF Object.GET(\"Object Type to Run\",'',\"Object ID to Run\") THEN\r\n" +
				"                                                              Object.TESTFIELD(Compiled);\r\n" +
				"                                                          END;\r\n" +
				"    }\r\n" +
				"  }\r\n" +
				"  CODE\r\n" +
				"  {\r\n" +
				"    BEGIN\r\n" +
				"    END.\r\n" +
				"  }\r\n" +
				"}\r\n",
		},
		{
			name: "Object Type FIELD on new line inside CalcFormula",
			src: "OBJECT Table 50102 Debt D1 CalcFormula\r\n" +
				"{\r\n" +
				"  FIELDS\r\n" +
				"  {\r\n" +
				"    { 1   ;   ;\"Object Caption\"   ;Text           ;CalcFormula=Lookup(AllObjWithCaption.\"Object Caption\" WHERE (\r\n" +
				"                                                        Object Type=FIELD(Object Type to Run),\r\n" +
				"                                                        Object ID To Run=FIELD(\"Object ID to Run\"))) }\r\n" +
				"  }\r\n" +
				"  CODE\r\n" +
				"  {\r\n" +
				"    BEGIN\r\n" +
				"    END.\r\n" +
				"  }\r\n" +
				"}\r\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			parseDebtNoDiagnostics(t, tc.src)
		})
	}
}

func TestDebtD1Negative(t *testing.T) {
	cases := []struct {
		name    string
		src     string
		wantMsg string
	}{
		{
			name: "unclosed begin before next CODE section",
			src: "OBJECT Codeunit 50110 Debt D1 Unclosed Begin Section\r\n" +
				"{\r\n" +
				"  PROPERTIES\r\n" +
				"  {\r\n" +
				"    OnRun=VAR\r\n" +
				"            X@1000 : Integer;\r\n" +
				"          BEGIN\r\n" +
				"            X := 1;\r\n" +
				"  CODE\r\n" +
				"  {\r\n" +
				"    PROCEDURE P@1();\r\n" +
				"    BEGIN\r\n" +
				"    END;\r\n" +
				"  }\r\n" +
				"}\r\n",
			wantMsg: "missing 'END'",
		},
		{
			name: "unclosed begin before next OBJECT header",
			src: "OBJECT Codeunit 50111 Debt D1 Unclosed Begin Object\r\n" +
				"{\r\n" +
				"  CODE\r\n" +
				"  {\r\n" +
				"    PROCEDURE P@1();\r\n" +
				"    BEGIN\r\n" +
				"      X := 1;\r\n" +
				"OBJECT Codeunit 2 Next\r\n" +
				"{\r\n" +
				"  CODE\r\n" +
				"  {\r\n" +
				"    BEGIN\r\n" +
				"    END.\r\n" +
				"  }\r\n" +
				"}\r\n",
			wantMsg: "missing 'END'",
		},
		{
			name: "unclosed repeat before next procedure",
			src: debtCodePrefix +
				"    PROCEDURE Proc1@1();\r\n" +
				"    BEGIN\r\n" +
				"      REPEAT\r\n" +
				"        X := 1;\r\n" +
				"    PROCEDURE Proc2@2();\r\n" +
				"    BEGIN\r\n" +
				"      Y := 2;\r\n" +
				"    END;\r\n" +
				debtCodeSuffix,
			wantMsg: "missing 'UNTIL' in REPEAT statement",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			parseDebtExpectDiagnostic(t, tc.src, tc.wantMsg)
		})
	}
}

func TestDebtD2Positive(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{
			name: "two-dimensional index",
			body: "      ValuesArr[Counter,I] := 0;",
		},
		{
			name: "three-dimensional index",
			body: "      JobLedgAmounts[1 + EntryTypeParm,1 + TypeParm,1 + AmountType::TotalCostLCY] := \"Total Cost (LCY)\";",
		},
		{
			name: "nested multi-dimensional indexes in call arguments",
			body: "      Value[ColIdx::Dev,i] := CalcIndicatorPct(Value[ColIdx::StdCost,i],Value[ColIdx::ActCost,i]);",
		},
		{
			name: "multi-dimensional index in SetCurrent call",
			body: "      ExcelBuf.SetCurrent(DimensionRange[1,i],1);",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			parseDebtNoDiagnostics(t, debtProcedure(tc.body))
		})
	}
}

func TestDebtD2Negative(t *testing.T) {
	cases := []struct {
		name    string
		body    string
		wantMsg string
	}{
		{
			name:    "missing closing bracket",
			body:    "      Arr[1, 2 := 0;",
			wantMsg: "missing ']' to close index expression",
		},
		{
			name:    "empty index element",
			body:    "      Arr[1,,2] := 0;",
			wantMsg: "expected expression",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			parseDebtExpectDiagnostic(t, debtProcedure(tc.body), tc.wantMsg)
		})
	}
}

func TestDebtD7Positive(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{
			name: "field loop variable",
			body: "      FOR GenJnlTemplate.Type := GenJnlTemplate.Type::General TO GenJnlTemplate.Type::Jobs DO BEGIN\r\n" +
				"      END;",
		},
		{
			name: "quoted field loop variable with DOWNTO",
			body: "      FOR Rec.\"Line No.\" := 10 DOWNTO 1 DO Count += 1;",
		},
		{
			name: "indexed loop variable",
			body: "      FOR Arr[1] := 1 TO 5 DO;",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			parseDebtNoDiagnostics(t, debtProcedure(tc.body))
		})
	}
}

func TestDebtD7Negative(t *testing.T) {
	cases := []struct {
		name    string
		body    string
		wantMsg string
	}{
		{
			name:    "missing loop variable",
			body:    "      FOR := 1 TO 5 DO;",
			wantMsg: "expected loop variable after FOR",
		},
		{
			name:    "missing assignment",
			body:    "      FOR I 1 TO 5 DO;",
			wantMsg: "expected ':=' in FOR statement",
		},
		{
			name:    "missing TO or DOWNTO",
			body:    "      FOR Rec.Field := 1 5 DO;",
			wantMsg: "expected TO or DOWNTO in FOR statement",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			parseDebtExpectDiagnostic(t, debtProcedure(tc.body), tc.wantMsg)
		})
	}
}

func TestDebtD8CasePositive(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{
			name: "multiple statements in ELSE branch",
			body: "      CASE TRUE OF\r\n" +
				"        SalesInvHeader.GET(DocNo):\r\n" +
				"          EXIT(\"Document Type\"::\"Sales Invoice\");\r\n" +
				"        ELSE\r\n" +
				"          GLEntry.SETRANGE(\"Posting Date\",PostingDate);\r\n" +
				"          GLEntry.SETRANGE(\"Document No.\",DocNo);\r\n" +
				"          IsPosted := NOT GLEntry.ISEMPTY;\r\n" +
				"          EXIT(\"Document Type\"::Journal);\r\n" +
				"      END;",
		},
		{
			name: "IF and calls in ELSE branch",
			body: "      CASE X OF\r\n" +
				"        1:\r\n" +
				"          A := 1;\r\n" +
				"        ELSE\r\n" +
				"          IF A = 1 THEN B := 2;\r\n" +
				"          Call();\r\n" +
				"          IF B = 2 THEN BEGIN\r\n" +
				"            C := 3;\r\n" +
				"          END;\r\n" +
				"      END;",
		},
		{
			name: "empty ELSE statement",
			body: "      CASE X OF\r\n" +
				"        1: Y := 1;\r\n" +
				"        ELSE;\r\n" +
				"      END;",
		},
		{
			name: "ELSE with BEGIN END block",
			body: "      CASE X OF\r\n" +
				"        1: Y := 1;\r\n" +
				"        ELSE BEGIN\r\n" +
				"          A := 1;\r\n" +
				"          B := 2;\r\n" +
				"        END;\r\n" +
				"      END;",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			parseDebtNoDiagnostics(t, debtProcedure(tc.body))
		})
	}
}

func TestDebtD8CaseNegative(t *testing.T) {
	cases := []struct {
		name    string
		body    string
		src     string
		wantMsg string
	}{
		{
			name:    "missing semicolon between ELSE statements",
			body:    "      CASE X OF 1: Y := 1; ELSE A := 1 B := 2; END;",
			wantMsg: "missing ';' after statement",
		},
		{
			name: "missing END in CASE statement",
			src: "OBJECT Codeunit 50602 Debt Case Missing End\r\n" +
				"{\r\n" +
				"  CODE\r\n" +
				"  {\r\n" +
				"    PROCEDURE P@1();\r\n" +
				"    BEGIN\r\n" +
				"      CASE X OF 1: Y := 1; ELSE A := 1;\r\n" +
				"    PROCEDURE Next@2();\r\n" +
				"    BEGIN\r\n" +
				"    END;\r\n" +
				"  }\r\n" +
				"}\r\n",
			wantMsg: "missing 'END' in CASE statement",
		},
	}
	// Negative cases either use a procedure body or an explicit full source.
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := tc.src
			if src == "" {
				src = debtProcedure(tc.body)
			}
			parseDebtExpectDiagnostic(t, src, tc.wantMsg)
		})
	}
}
