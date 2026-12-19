package cal

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

// lexReference is a verbatim copy of the pre-optimization Lex/scanTokenAt pair.
// It is the oracle for the optimized lexer: any token-level difference is a bug.

func lexReference(src string) []Token {
	n := len(src)
	if n == 0 {
		return nil
	}
	capHint := n/4 + 8
	tokens := make([]Token, 0, capHint)
	i := 0
	line := 1
	col := 1

	for i < n {
		start := i
		kind, end, simple, ok := scanTokenAtReference(src, start)
		if !ok {
			break
		}
		tokens = append(tokens, Token{
			Kind:  kind,
			Text:  src[start:end],
			Start: start,
			End:   end,
			Line:  line,
			Col:   col,
		})
		if kind == TokNewline {
			line++
			col = 1
		} else if simple {
			col += end - start
		} else {
			for j := start; j < end; {
				b := src[j]
				if b < utf8.RuneSelf {
					if b == '\n' {
						line++
						col = 1
					} else if b != '\r' {
						col++
					}
					j++
				} else {
					_, sz := utf8.DecodeRuneInString(src[j:])
					col++
					j += sz
				}
			}
		}
		i = end
	}

	return tokens
}

func scanTokenAtReference(src string, start int) (tokenKind TokenKind, end int, simple bool, ok bool) {
	n := len(src)
	if start < 0 || start >= n {
		return 0, start, false, false
	}
	i := start
	ch := src[i]

	if ch == '\r' && i+1 < n && src[i+1] == '\n' {
		return TokNewline, i + 2, false, true
	}
	if ch == '\n' {
		return TokNewline, i + 1, false, true
	}

	if ch == ' ' || ch == '\t' {
		j := i + 1
		for j < n && (src[j] == ' ' || src[j] == '\t') {
			j++
		}
		return TokWhitespace, j, true, true
	}

	if ch < utf8.RuneSelf && asciiIdentStart[ch] {
		j := i + 1
		for j < n && src[j] < utf8.RuneSelf && asciiIdentPart[src[j]] {
			j++
		}
		if j < n && src[j] >= utf8.RuneSelf {
			for j < n {
				if src[j] < utf8.RuneSelf {
					if asciiIdentPart[src[j]] {
						j++
						continue
					}
					break
				}
				r2, sz2 := utf8.DecodeRuneInString(src[j:])
				if isIdentPartRune(r2) {
					j += sz2
				} else {
					break
				}
			}
			return TokIdent, j, false, true
		}
		return TokIdent, j, true, true
	}

	if ch == '/' && i+1 < n && src[i+1] == '/' {
		j := i + 2
		for j < n && src[j] != '\n' && src[j] != '\r' {
			j++
		}
		return TokLineComment, j, false, true
	}

	if ch == '{' {
		j := i + 1
		depth := 1
		for j < n && depth > 0 {
			if src[j] == '{' {
				depth++
			} else if src[j] == '}' {
				depth--
			}
			j++
		}
		return TokBlockComment, j, false, true
	}

	if ch == '\'' {
		return TokString, scanQuotedReference(src, i, '\''), false, true
	}

	if ch == '"' {
		return TokQuotedIdent, scanQuotedReference(src, i, '"'), false, true
	}

	if ch >= '0' && ch <= '9' {
		j := i + 1
		for j < n && src[j] >= '0' && src[j] <= '9' {
			j++
		}
		if j < n && src[j] == '.' && (j+1 >= n || src[j+1] != '.') && (j+1 < n && src[j+1] >= '0' && src[j+1] <= '9') {
			j++
			for j < n && src[j] >= '0' && src[j] <= '9' {
				j++
			}
		}
		if j+1 < n && (src[j] == 'D' || src[j] == 'd') && (src[j+1] == 'T' || src[j+1] == 't') && !isIdentPartByte(src, j+2) {
			j += 2
		} else if j < n && (src[j] == 'D' || src[j] == 'd' || src[j] == 'T' || src[j] == 't' || src[j] == 'L' || src[j] == 'l') && !isIdentPartByte(src, j+1) {
			j++
		}
		return TokNumber, j, true, true
	}

	if ch >= utf8.RuneSelf {
		r, size := utf8.DecodeRuneInString(src[i:])
		if isIdentStartRune(r) {
			j := i + size
			for j < n {
				if src[j] < utf8.RuneSelf {
					if asciiIdentPart[src[j]] {
						j++
						continue
					}
					break
				}
				r2, sz2 := utf8.DecodeRuneInString(src[j:])
				if isIdentPartRune(r2) {
					j += sz2
				} else {
					break
				}
			}
			return TokIdent, j, false, true
		}
		return TokOther, i + size, false, true
	}

	if i+1 < n {
		var kind TokenKind
		switch ch {
		case ':':
			if src[i+1] == '=' {
				kind = TokAssign
			} else if src[i+1] == ':' {
				kind = TokScope
			}
		case '+':
			if src[i+1] == '=' {
				kind = TokPlusAssign
			}
		case '-':
			if src[i+1] == '=' {
				kind = TokMinusAssign
			}
		case '*':
			if src[i+1] == '=' {
				kind = TokMulAssign
			}
		case '/':
			if src[i+1] == '=' {
				kind = TokDivAssign
			}
		case '<':
			if src[i+1] == '>' {
				kind = TokNE
			} else if src[i+1] == '=' {
				kind = TokLE
			}
		case '>':
			if src[i+1] == '=' {
				kind = TokGE
			}
		case '.':
			if src[i+1] == '.' {
				kind = TokRange
			}
		}
		if kind != 0 {
			return kind, i + 2, true, true
		}
	}

	var kind TokenKind
	switch ch {
	case '=':
		kind = TokEQ
	case '<':
		kind = TokLT
	case '>':
		kind = TokGT
	case '+':
		kind = TokPlus
	case '-':
		kind = TokMinus
	case '*':
		kind = TokStar
	case '/':
		kind = TokSlash
	case '.':
		kind = TokDot
	case ',':
		kind = TokComma
	case ';':
		kind = TokSemi
	case ':':
		kind = TokColon
	case '@':
		kind = TokAt
	case '(':
		kind = TokLParen
	case ')':
		kind = TokRParen
	case '[':
		kind = TokLBracket
	case ']':
		kind = TokRBracket
	default:
		kind = TokOther
	}
	if ch == '\r' {
		return kind, i + 1, false, true
	}
	return kind, i + 1, true, true
}

func scanQuotedReference(src string, start int, quote byte) int {
	n := len(src)
	j := start + 1
	for j < n {
		if src[j] == quote {
			if j+1 < n && src[j+1] == quote {
				j += 2
				continue
			}
			j++
			break
		}
		if src[j] == '\n' {
			break
		}
		j++
	}
	return j
}

// lexPerfLargeSource builds a deterministic 400-procedure codeunit body with the
// same shape as the rules scale fixtures (WITH blocks, TextConsts, quoted names).
func lexPerfLargeSource(procs int) string {
	var sb strings.Builder
	sb.WriteString("    VAR\r\n")
	sb.WriteString("      UsedGlobal@1001 : Integer;\r\n")
	sb.WriteString("\r\n")
	for proc := 1; proc <= procs; proc++ {
		fmt.Fprintf(&sb, "    procedure Process%d@%d(ItemNo%d@1000 : Code[20];PostingDate%d@1001 : Date;UnusedParam%d@1002 : Boolean) Result : Decimal;\r\n", proc, proc, proc, proc, proc)
		sb.WriteString("    var\r\n")
		fmt.Fprintf(&sb, "      ItemLedgEntry%d@1003 : Record 32;\r\n", proc)
		fmt.Fprintf(&sb, "      ConfirmMsg%d@1005 : TextConst 'ENU=Proceed with %%1 for item %d?;RUS=Продолжить ли операцию %%1 для позиции %d?';\r\n", proc, proc, proc)
		sb.WriteString("    begin\r\n")
		fmt.Fprintf(&sb, "      if (itemno%d='') then\r\n", proc)
		sb.WriteString("        exit();\r\n")
		fmt.Fprintf(&sb, "      with itemledgentry%d do begin\r\n", proc)
		fmt.Fprintf(&sb, "        setrange(\"Item No.\",itemno%d);\r\n", proc)
		sb.WriteString("        if findset then\r\n")
		sb.WriteString("            repeat\r\n")
		fmt.Fprintf(&sb, "              totalqty%d:=totalqty%d+Quantity; { running total }\r\n", proc, proc)
		sb.WriteString("            until next=0;\r\n")
		sb.WriteString("      end;\r\n")
		sb.WriteString("    end;\r\n")
		sb.WriteString("\r\n")
	}
	sb.WriteString("    BEGIN\r\n    {\r\n      Documentation\r\n    }\r\n    END.\r\n")
	return sb.String()
}

func lexTestInputs(t testing.TB) map[string]string {
	t.Helper()
	inputs := map[string]string{
		"empty":            "",
		"lone cr":          "\r",
		"lone lf":          "\n",
		"crlf":             "\r\n\r\n",
		"mixed eol":        "a\r\nb\nc\rd",
		"cyrillic":         "Счётчик@1000 : Integer; // комментарий\r\nСумма := Сумма + 1;",
		"bom":              "\uFEFFVAR\r\n",
		"invalid utf8":     "A\xffB\xfe\x80C",
		"nested comment":   "{ outer { x }\n y } VAR",
		"unclosed comment": "{ { comment",
		"escaped string":   "'ABC''DEF' 'x' ''",
		"unterminated str": "'abc\nBEGIN",
		"quoted ident":     "\"Item No.\" \"a\"\"b\" \"unterminated\nEND",
		"line comment":     "// comment with { brace\r\nX",
		"operators":        ":= += -= *= /= <> <= >= .. :: = < > + - * / . , ; : @ ( ) [ ] ! ? #",
		"numbers":          "1 1.5 1..10 010126D 120000T 0DT 100L 0D 1.2.3 12abc 1D2",
		"tab space":        " \t \t\r\n\t",
		"unicode ident":    "Ünïcödé_1 日本 x_y9",
		"at id":            "Foo@1000 : Record 18;",
		"dotdot after num": "1..5..9",
	}
	root := filepath.Join("..", "..", "testdata")
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if strings.HasSuffix(strings.ToLower(path), ".txt") {
			if data, rerr := os.ReadFile(path); rerr == nil {
				inputs[path] = string(data)
			}
		}
		return nil
	})
	inputs["synthetic-large"] = lexPerfLargeSource(400)
	return inputs
}

func TestLexMatchesReferenceOnCorpusAndEdgeCases(t *testing.T) {
	inputs := lexTestInputs(t)
	if len(inputs) < 50 {
		t.Fatalf("expected corpus of at least 50 inputs, got %d", len(inputs))
	}
	for name, src := range inputs {
		got := Lex(src)
		want := lexReference(src)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("Lex mismatch for %q (len=%d)", name, len(src))
		}
		if rendered := Render(got); rendered != src {
			t.Errorf("Lex not lossless for %q", name)
		}
	}
}

func TestLexMatchesReferenceOnOperatorsAndQuotes(t *testing.T) {
	ops := []string{":=", "+=", "-=", "*=", "/=", "<>", "<=", ">=", "..", "::", "=", "<", ">", "+", "-", "*", "/", ".", ",", ";", ":", "@", "(", ")", "[", "]", "''", "\"\"", "//", "{", "}", "\r", "\n", "\r\n", " ", "\t", "é", "\"", "'"}
	for _, a := range ops {
		for _, b := range ops {
			src := a + b + "x" + b + a
			if !reflect.DeepEqual(Lex(src), lexReference(src)) {
				t.Fatalf("Lex mismatch for %q", src)
			}
		}
	}
}

func TestLexMatchesReferenceOnRandomInputs(t *testing.T) {
	alphabet := []string{"a", "Z", "_", "9", "0", " ", "\t", "\r", "\n", "{", "}", "'", "\"", "/", "*", ":", "=", "<", ">", ".", ",", ";", "(", ")", "[", "]", "@", "+", "-", "D", "T", "L", "d", "é", "Я", "\uFEFF", "\xff", "\x80", "  "}
	seed := uint32(12345)
	next := func() int {
		seed ^= seed << 13
		seed ^= seed >> 17
		seed ^= seed << 5
		return int(seed % uint32(1<<30))
	}
	for iter := 0; iter < 3000; iter++ {
		var sb strings.Builder
		length := next() % 80
		for k := 0; k < length; k++ {
			sb.WriteString(alphabet[next()%len(alphabet)])
		}
		src := sb.String()
		if !reflect.DeepEqual(Lex(src), lexReference(src)) {
			t.Fatalf("Lex mismatch on random input %q", src)
		}
	}
}

func TestParseCodeSectionMatchesLexReferenceOnConstructs(t *testing.T) {
	cases := []string{
		"[EventSubscriber(Table,18,OnAfterInsertEvent,\"\",Skip,false)]\r\nLOCAL PROCEDURE Sub@1(Rec@1000 : Record 18;VAR Flag@1001 : Boolean);\r\nVAR\r\n  X@1002 : ARRAY [10] OF Code[20];\r\n  T@1003 : TEMPORARY Record 27;\r\n  C@1004 : TextConst 'ENU=a;\r\nRUS=б';\r\nBEGIN\r\n  CASE X OF 1: BEGIN END; END;\r\nEND;\r\n",
		"[Integration]\nEVENT Pub@1();\nBEGIN\nEND;\n\nPROCEDURE Ret@2() Result@3 : Integer;\nBEGIN\n  Result := 1;\nEND;\n\nPROCEDURE Unnamed@4() : Text[30];\nBEGIN\nEND;\n",
		"VAR\r\n  G@1000 : Record 18 TEMPORARY;\r\n  H@1001 : DotNet \"'mscorlib'.System.String\";\r\nPROCEDURE P@1();\r\nBEGIN\r\n  IF x THEN BEGIN END ELSE CASE y OF END;\r\nEND;\r\n",
		"PROCEDURE CAſE@1(); BEGIN CAſE x OF END; END;\r\nPROCEDURE Ok@2(); BEGIN END;\r\n",
		"PROCEDURE Uni@1(); BEGIN ÉND := 1; BEGINé; END; END;\r\n",
		"PROCEDURE Doc@1(); BEGIN\n  'it''s END' ; \"END\" ; { BEGIN END } // END\nEND;\n\nBEGIN\n  { doc BEGIN END }\nEND.\n",
		"PROCEDURE Nested@1(); BEGIN IF a THEN BEGIN IF b THEN BEGIN END END END;\r\nPROCEDURE Last@2();\r\nBEGIN\r\nEND;\r\n",
		"PROCEDURE Lone@1();\rBEGIN\rEND;\r",
	}
	for i, src := range cases {
		if got, want := ParseCodeSection(src), parseCodeSectionViaLex(src); !reflect.DeepEqual(got, want) {
			t.Errorf("case %d: ParseCodeSection mismatch:\ngot:  %+v\nwant: %+v", i, got, want)
		}
		if got, want := ParseTrigger(src), parseTriggerViaLex(src); !reflect.DeepEqual(got, want) {
			t.Errorf("case %d: ParseTrigger mismatch:\ngot:  %+v\nwant: %+v", i, got, want)
		}
	}
}

func TestParseCodeSectionMatchesLexReferenceOnRandomBodies(t *testing.T) {
	fragments := []string{
		"BEGIN", "begin", "CASE", "END", "end", "END;", "END.", "BEGINé", "CAſE", "ENDé", "ÉND", "éEND",
		" ", "\t", "\r\n", "\n", "\r", "x", "Item", "Rec@1000 ", ";", ":", "(", ")", "[", "]", ",", "=", "'a''b'", "'x\n",
		"\"END\"", "\"q\"\"\"", "{c}", "{ { nest } }", "// c BEGIN\r\n", "PROCEDURE", "VAR", "LOCAL", "EVENT", "TextConst",
		"Code[20]", "Record 18", "1..2", "0D", "123.4", "é", "Ö", "\uFEFF", "\xff", "_", "@1",
	}
	seed := uint32(987654321)
	next := func() int {
		seed ^= seed << 13
		seed ^= seed >> 17
		seed ^= seed << 5
		return int(seed % uint32(1<<30))
	}
	header := []string{
		"PROCEDURE P%d@%d(A@1000 : Integer;VAR B@1001 : Record 18) Result@1002 : Boolean;\r\n",
		"LOCAL PROCEDURE Q%d@%d() : Code[10];\r\n",
		"[EventSubscriber(Codeunit,80,OnRun,\"\",Skip,false)]\r\nEVENT E%d@%d(X@1000 : Text[30]);\r\n",
	}
	for iter := 0; iter < 1500; iter++ {
		var sb strings.Builder
		if iter%3 == 0 {
			sb.WriteString("VAR\r\n  G@1000 : Integer;\r\n")
		}
		procs := 1 + next()%3
		for p := 0; p < procs; p++ {
			sb.WriteString(fmt.Sprintf(header[next()%len(header)], p, p))
			sb.WriteString("VAR\r\n  L@1100 : Integer;\r\n")
			sb.WriteString("BEGIN\r\n")
			for k := next() % 30; k > 0; k-- {
				sb.WriteString(fragments[next()%len(fragments)])
			}
			sb.WriteString("\r\nEND;\r\n")
		}
		if next()%2 == 0 {
			sb.WriteString("BEGIN\r\n")
			for k := next() % 10; k > 0; k-- {
				sb.WriteString(fragments[next()%len(fragments)])
			}
		}
		src := sb.String()
		if got, want := ParseCodeSection(src), parseCodeSectionViaLex(src); !reflect.DeepEqual(got, want) {
			t.Fatalf("ParseCodeSection mismatch on random body %q:\ngot:  %+v\nwant: %+v", src, got, want)
		}
		if got, want := ParseTrigger(src), parseTriggerViaLex(src); !reflect.DeepEqual(got, want) {
			t.Fatalf("ParseTrigger mismatch on random body %q", src)
		}
	}
}

func BenchmarkLexLargeCodeunit(b *testing.B) {
	src := lexPerfLargeSource(400)
	b.SetBytes(int64(len(src)))
	b.ReportAllocs()
	b.ResetTimer()
	var n int
	for i := 0; i < b.N; i++ {
		n += len(Lex(src))
	}
	if n == 0 {
		b.Fatal("no tokens")
	}
}
