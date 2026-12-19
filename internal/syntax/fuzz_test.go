package syntax

import (
	"bytes"
	"testing"
)

func FuzzParse(f *testing.F) {
	seeds := []string{
		"OBJECT Codeunit 50501 X { CODE { PROCEDURE P@1(); BEGIN CustL.DELETE( , ); END; BEGIN END. } }",
		"",
		"OBJECT Codeunit 50100 Demo\r\n{\r\n  CODE\r\n  {\r\n    PROCEDURE Run@1();\r\n    VAR\r\n      X@1000 : Integer;\r\n    BEGIN\r\n      IF X > 0 THEN\r\n        MESSAGE('%1', X);\r\n      IF X > 0 THEN BEGIN X := 0; END;\r\n      REPEAT X := X + 1; UNTIL X > 3;\r\n      CASE X OF 1: Y := 1; ELSE; END;\r\n      WITH Rec DO\r\n        Field := 1;\r\n      EXIT;\r\n    END;\r\n  }\r\n}\r\n",
		"\xef\xbb\xbfOBJECT Table 50101 Demo\r\n{\n  FIELDS\n  {\n    { 1 ; ; Entry No. ; Integer }\n    { 2 ; ; Amount ; Decimal ; OnValidate=VAR\n      X : Integer;\n    BEGIN\n      X := 1;\n    END;\n    CaptionML=[ENU=Amount;RUS=Сумма] }\n  }\n  KEYS\n  {\n    { ;Entry No. ;Clustered=Yes }\n  }\n  CODE\n  {\n    BEGIN\n    END.\n  }\n}\n",
		"OBJECT Report 50102 Demo\n{\n  DATASET\n  {\n    { 1000; ;Item;DataItem;DataItemTable=Table32;OnAfterGetRecord=BEGIN X := 1; END; }\n  }\n  CODE\n  {\n    VAR\n      X@1000 : Integer;\n    BEGIN\n    END.\n  }\n  RDLDATA\n  {\n    <Report><Body>{not a brace comment}</Body></Report>\n    END_OF_RDLDATA\n  }\n  WORDLAYOUT\n  {\n    <Word>{ raw }</Word>\n    END_OF_WORDLAYOUT\n  }\n}\n",
		"OBJECT XMLport 50103 Demo\n{\n  ELEMENTS\n  {\n    { [{11111111-1111-1111-1111-111111111111}]; ;Root ;Element ;Text }\n  }\n}\n",
		"OBJECT Codeunit 50100 Broken\r\n{\r\n  PROPERTIES\r\n  {\r\n    OnRun=VAR\r\n            X : Integer\r\n          BEGIN\r\n            Rec.;\r\n            Y := ;\r\n            Z := 'abc\r\n          END;\r\n  }\r\n  CODE\r\n  {\r\n    PROCEDURE Proc1@1();\r\n    BEGIN\r\n      IF X THEN\r\n      { unclosed\r\n",
		"OBJECT Table 50100 Broken\r\n{\r\n  FIELDS\r\n  {\r\n    { 1 ; ; A Integer\r\n    { 2 ; ; B ; Code20 ; CaptionML=ENU=B OptionString=a,b\r\n  }\r\n  CODE\r\n  {\r\n    PROCEDURE P@1();\r\n    BEGIN\r\n      CASE X OF 1: Y := 1;\r\n  }\r\n}\r\n",
		"not an object at all {\n  // comment\n  'unterminated string\n  \"unterminated ident\n  { nested { block } comment\n",
		"OBJECT Query 50100 Q\n{\n  OBJECT-PROPERTIES\n  {\n  }\n  PROPERTIES\n  {\n    Version List=Q;\n  }\n}\n",
		"OBJECT Table 1 T\n{\n  FIELDS\n  {\n    { 1;;X;Integer }\n  }\n}\nOBJECT Table 2 U\n{\n  FIELDS\n  {\n    { 1;;Y;Integer }\n  }\n}\n",
	}
	for _, s := range seeds {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		tree := Parse(data)
		if tree == nil {
			t.Fatal("Parse returned nil")
		}
		if got := tree.Render(); got != string(data) {
			t.Fatalf("Render mismatch:\n got=%q\nwant=%q", got, string(data))
		}
		if got := tree.RenderBytes(); !bytes.Equal(got, data) {
			t.Fatalf("RenderBytes mismatch")
		}
		if tree.Root == nil {
			t.Fatal("nil root")
		}
		var b bytes.Buffer
		for _, tok := range tree.Root.Tokens {
			b.WriteString(tok.Text)
		}
		if !bytes.Equal(b.Bytes(), data) {
			t.Fatalf("root tokens do not reproduce input")
		}
		tree.Root.Walk(func(n *Node) bool {
			if n.Start < 0 || n.End < n.Start || n.End > len(data) {
				t.Fatalf("invalid node span [%d,%d)", n.Start, n.End)
			}
			return true
		})
		for _, d := range tree.Diagnostics {
			if d.Start < 0 || d.End < d.Start || d.End > len(data) {
				t.Fatalf("invalid diagnostic span [%d,%d)", d.Start, d.End)
			}
			if d.Line < 1 {
				t.Fatalf("invalid diagnostic line %d", d.Line)
			}
			if d.Code != DiagCodeSyntax || d.Message == "" {
				t.Fatalf("invalid diagnostic metadata: %+v", d)
			}
		}
	})
}
