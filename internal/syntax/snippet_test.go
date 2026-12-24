package syntax

import (
	"math/rand"
	"strings"
	"testing"
)

func TestParseCodeSnippetCleanStatements(t *testing.T) {
	for _, tc := range []struct {
		src   string
		kinds []Kind
	}{
		{"OldVal := 1;", []Kind{KindAssignStmt}},
		{"NumberArr[2] := SalesHeader.\"Job No.\";", []Kind{KindAssignStmt}},
		{"MODIFY;", []Kind{KindCallStmt}},
		{"SetPoints(Direction::Backward);", []Kind{KindCallStmt}},
		{"A.B.C(1, 2)", []Kind{KindCallStmt}},
		{"EXIT;", []Kind{KindExitStmt}},
		{"ASSERTERROR PayrollLedgerEntry.MODIFY;", []Kind{KindAssertErrorStmt}},
		{"IF GenJnlLine.Amount <= 0 THEN EXIT;", []Kind{KindIfStmt}},
		{"Total :=\n  Amount1 +\n  Amount2;", []Kind{KindAssignStmt}},
		{"BEGIN END;", []Kind{KindBlock}},
		{"", nil},
	} {
		stmts, diags := ParseCodeSnippet(tc.src)
		if len(diags) != 0 {
			t.Errorf("ParseCodeSnippet(%q) diagnostics = %+v, want none", tc.src, diags)
			continue
		}
		if len(stmts) != len(tc.kinds) {
			t.Errorf("ParseCodeSnippet(%q) returned %d statements, want %d", tc.src, len(stmts), len(tc.kinds))
			continue
		}
		for i, k := range tc.kinds {
			if stmts[i].Kind != k {
				t.Errorf("ParseCodeSnippet(%q) statement %d kind = %v, want %v", tc.src, i, stmts[i].Kind, k)
			}
		}
	}
}

func TestParseCodeSnippetReportsProblems(t *testing.T) {
	for _, tc := range []struct {
		src     string
		start   int
		message string
	}{
		{"A := 1 B := 2", 7, "missing ';' after statement"},
		{"Foo(", 3, "missing ')' to close argument list"},
		{"'unclosed", 0, "unclosed string literal"},
		{"{ never closed", 0, "unclosed block comment"},
		{"END", 0, "unexpected token in code snippet"},
		{"Deprecated: OldVal := 1;", 10, "missing ';' after statement"},
		{"Returns FALSE if x;", 8, "missing ';' after statement"},
	} {
		stmts, diags := ParseCodeSnippet(tc.src)
		if len(diags) == 0 {
			t.Errorf("ParseCodeSnippet(%q) must report a problem (stmts=%d)", tc.src, len(stmts))
			continue
		}
		if diags[0].Start != tc.start {
			t.Errorf("ParseCodeSnippet(%q) first diagnostic at %d, want %d (%+v)", tc.src, diags[0].Start, tc.start, diags[0])
		}
		if diags[0].Line != 1 {
			t.Errorf("ParseCodeSnippet(%q) diagnostic line = %d, want 1", tc.src, diags[0].Line)
		}
		if diags[0].Code != DiagCodeSyntax {
			t.Errorf("ParseCodeSnippet(%q) diagnostic code = %q", tc.src, diags[0].Code)
		}
		if !strings.Contains(diags[0].Message, tc.message) {
			t.Errorf("ParseCodeSnippet(%q) message = %q, want it to contain %q", tc.src, diags[0].Message, tc.message)
		}
	}
}

func TestParseExprSnippetCleanExpressions(t *testing.T) {
	for _, src := range []string{
		"Rec.NEXT() = 0",
		`STRPOS(Rec."Package Code",'*') > 0`,
		"(_CustFilter = '')",
		"NOT FADeprBook.GET(FA.\"No.\",TaxRegisterSetup.\"Tax Depreciation Book\")",
		"Cond",
		"(A = 1) AND\n  (B = 2)",
	} {
		node, diags := ParseExprSnippet(src)
		if node == nil {
			t.Fatalf("ParseExprSnippet(%q) returned nil node", src)
		}
		if len(diags) != 0 {
			t.Errorf("ParseExprSnippet(%q) diagnostics = %+v, want none", src, diags)
		}
	}
}

func TestParseExprSnippetRejectsNonExpressions(t *testing.T) {
	for _, tc := range []struct {
		src   string
		start int
	}{
		{"", 0},
		{"we can", 3},
		{"(a", 0},
		{"a)", 1},
		{"'open", 0},
		{"<DataType>", 0},
		{"a;", 1},
		{"not exists then", 11},
	} {
		_, diags := ParseExprSnippet(tc.src)
		if len(diags) == 0 {
			t.Errorf("ParseExprSnippet(%q) must report a problem", tc.src)
			continue
		}
		if diags[0].Start != tc.start {
			t.Errorf("ParseExprSnippet(%q) first diagnostic at %d, want %d", tc.src, diags[0].Start, tc.start)
		}
	}
}

func TestSnippetCleanResultsHaveNoErrorNodes(t *testing.T) {
	for _, src := range []string{"A := B(C, D[1]);", "EXIT(FALSE);", "CASE X OF 1: Y := 2; END;"} {
		stmts, diags := ParseCodeSnippet(src)
		if len(diags) != 0 {
			t.Fatalf("ParseCodeSnippet(%q) diagnostics = %+v", src, diags)
		}
		for _, st := range stmts {
			if snippetHasErrorNode([]*Node{st}) {
				t.Errorf("clean snippet %q produced an error node", src)
			}
		}
	}
}

func TestSnippetParsersNeverPanic(t *testing.T) {
	fragments := []string{
		"IF", "THEN", "ELSE", "BEGIN", "END", "REPEAT", "UNTIL", "WHILE", "DO", "FOR", ":=", "TO",
		"CASE", "OF", "WITH", "EXIT", "(", ")", "[", "]", ",", ";", ".", "::", "-", "+", "<>", "'", "\"",
		"{", "}", "//", "x", "Rec", "\"Q q\"", "'s'", "1", " ", "\n", "NOT", "AND", "IN", "@", "$",
	}
	rng := rand.New(rand.NewSource(7))
	for i := 0; i < 3000; i++ {
		var b strings.Builder
		n := 1 + rng.Intn(12)
		for j := 0; j < n; j++ {
			b.WriteString(fragments[rng.Intn(len(fragments))])
		}
		src := b.String()
		stmts, diags := ParseCodeSnippet(src)
		if len(diags) == 0 && snippetHasErrorNode(stmts) {
			t.Fatalf("ParseCodeSnippet(%q) has error nodes but no diagnostics", src)
		}
		node, edg := ParseExprSnippet(src)
		if node == nil {
			t.Fatalf("ParseExprSnippet(%q) returned nil node", src)
		}
		if len(edg) == 0 && snippetHasErrorNode([]*Node{node}) {
			t.Fatalf("ParseExprSnippet(%q) has error nodes but no diagnostics", src)
		}
	}
}
