package cal

import (
	"unicode"
	"unicode/utf8"
)

var (
	asciiIdentStart [128]bool
	asciiIdentPart  [128]bool
)

func init() {
	for c := 'a'; c <= 'z'; c++ {
		asciiIdentStart[c] = true
		asciiIdentPart[c] = true
	}
	for c := 'A'; c <= 'Z'; c++ {
		asciiIdentStart[c] = true
		asciiIdentPart[c] = true
	}
	asciiIdentStart['_'] = true
	asciiIdentPart['_'] = true
	for c := '0'; c <= '9'; c++ {
		asciiIdentPart[c] = true
	}
}

// Lex tokenizes C/AL source code into a lossless stream of Tokens (including trivia).
func Lex(src string) []Token {
	n := len(src)
	if n == 0 {
		return nil
	}
	capHint := n/4 + 8
	tokens := make([]Token, 0, capHint)
	i := 0
	line := 1
	col := 1

	advanceLineCol := func(text string) {
		for j := 0; j < len(text); {
			b := text[j]
			if b < utf8.RuneSelf {
				if b == '\n' {
					line++
					col = 1
				} else if b != '\r' {
					col++
				}
				j++
			} else {
				_, sz := utf8.DecodeRuneInString(text[j:])
				col++
				j += sz
			}
		}
	}

	emitASCII := func(kind TokenKind, start, end int) {
		tokens = append(tokens, Token{
			Kind:  kind,
			Text:  src[start:end],
			Start: start,
			End:   end,
			Line:  line,
			Col:   col,
		})
		col += end - start
	}

	emit := func(kind TokenKind, start, end int) {
		text := src[start:end]
		tokens = append(tokens, Token{
			Kind:  kind,
			Text:  text,
			Start: start,
			End:   end,
			Line:  line,
			Col:   col,
		})
		advanceLineCol(text)
	}

	for i < n {
		ch := src[i]

		// Newline (\r\n or \n)
		if ch == '\r' && i+1 < n && src[i+1] == '\n' {
			tokens = append(tokens, Token{Kind: TokNewline, Text: src[i : i+2], Start: i, End: i + 2, Line: line, Col: col})
			line++
			col = 1
			i += 2
			continue
		}
		if ch == '\n' {
			tokens = append(tokens, Token{Kind: TokNewline, Text: src[i : i+1], Start: i, End: i + 1, Line: line, Col: col})
			line++
			col = 1
			i++
			continue
		}

		// Horizontal whitespace
		if ch == ' ' || ch == '\t' {
			start := i
			i++
			for i < n && (src[i] == ' ' || src[i] == '\t') {
				i++
			}
			emitASCII(TokWhitespace, start, i)
			continue
		}

		// Fast ASCII identifier path (99%+ of C/AL identifiers)
		if ch < utf8.RuneSelf && asciiIdentStart[ch] {
			start := i
			i++
			for i < n && src[i] < utf8.RuneSelf && asciiIdentPart[src[i]] {
				i++
			}
			if i < n && src[i] >= utf8.RuneSelf {
				for i < n {
					if src[i] < utf8.RuneSelf {
						if asciiIdentPart[src[i]] {
							i++
							continue
						}
						break
					}
					r2, sz2 := utf8.DecodeRuneInString(src[i:])
					if isIdentPartRune(r2) {
						i += sz2
					} else {
						break
					}
				}
				emit(TokIdent, start, i)
			} else {
				emitASCII(TokIdent, start, i)
			}
			continue
		}

		// Line comment //
		if ch == '/' && i+1 < n && src[i+1] == '/' {
			start := i
			i += 2
			for i < n && src[i] != '\n' && src[i] != '\r' {
				i++
			}
			emit(TokLineComment, start, i)
			continue
		}

		// Block comment { ... } (supports nested braces in C/AL)
		if ch == '{' {
			start := i
			depth := 1
			i++
			for i < n && depth > 0 {
				if src[i] == '{' {
					depth++
				} else if src[i] == '}' {
					depth--
				}
				i++
			}
			emit(TokBlockComment, start, i)
			continue
		}

		// String literal '...' (doubled '' escapes quote)
		if ch == '\'' {
			start := i
			i++
			for i < n {
				if src[i] == '\'' {
					if i+1 < n && src[i+1] == '\'' {
						i += 2
						continue
					}
					i++
					break
				}
				if src[i] == '\n' {
					break
				}
				i++
			}
			emit(TokString, start, i)
			continue
		}

		// Quoted identifier "..." (doubled "" escapes quote)
		if ch == '"' {
			start := i
			i++
			for i < n {
				if src[i] == '"' {
					if i+1 < n && src[i+1] == '"' {
						i += 2
						continue
					}
					i++
					break
				}
				if src[i] == '\n' {
					break
				}
				i++
			}
			emit(TokQuotedIdent, start, i)
			continue
		}

		// Number / Date / Time / DateTime literal (e.g. 123, 12.34, 0D, 010126D, 120000T, 0DT, 100L)
		if ch >= '0' && ch <= '9' {
			start := i
			i++
			for i < n && src[i] >= '0' && src[i] <= '9' {
				i++
			}
			// Decimal part (avoid consuming '..' range operator!)
			if i < n && src[i] == '.' && (i+1 >= n || src[i+1] != '.') && (i+1 < n && src[i+1] >= '0' && src[i+1] <= '9') {
				i++
				for i < n && src[i] >= '0' && src[i] <= '9' {
					i++
				}
			}
			// Optional C/AL literal suffix: DT, D, T, L
			if i+1 < n && (src[i] == 'D' || src[i] == 'd') && (src[i+1] == 'T' || src[i+1] == 't') && !isIdentPartByte(src, i+2) {
				i += 2
			} else if i < n && (src[i] == 'D' || src[i] == 'd' || src[i] == 'T' || src[i] == 't' || src[i] == 'L' || src[i] == 'l') && !isIdentPartByte(src, i+1) {
				i++
			}
			emitASCII(TokNumber, start, i)
			continue
		}

		// Non-ASCII identifier (Unicode-aware for Russian/non-ASCII identifiers if any)
		if ch >= utf8.RuneSelf {
			r, size := utf8.DecodeRuneInString(src[i:])
			if isIdentStartRune(r) {
				start := i
				i += size
				for i < n {
					if src[i] < utf8.RuneSelf {
						if asciiIdentPart[src[i]] {
							i++
							continue
						}
						break
					}
					r2, sz2 := utf8.DecodeRuneInString(src[i:])
					if isIdentPartRune(r2) {
						i += sz2
					} else {
						break
					}
				}
				emit(TokIdent, start, i)
				continue
			}
			emit(TokOther, i, i+size)
			i += size
			continue
		}

		// Two-char operators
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
				emitASCII(kind, i, i+2)
				i += 2
				continue
			}
		}

		// Single-char ASCII operators & punctuation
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
			emit(kind, i, i+1)
		} else {
			emitASCII(kind, i, i+1)
		}
		i++
	}

	return tokens
}

func isIdentStartRune(r rune) bool {
	return unicode.IsLetter(r) || r == '_'
}

func isIdentPartRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_'
}

// IsIdentPartRune reports whether r may appear inside an unquoted C/AL identifier
// (letter, digit or underscore).
func IsIdentPartRune(r rune) bool {
	return isIdentPartRune(r)
}

func isIdentPartByte(s string, idx int) bool {
	if idx >= len(s) {
		return false
	}
	r, _ := utf8.DecodeRuneInString(s[idx:])
	return isIdentPartRune(r)
}
