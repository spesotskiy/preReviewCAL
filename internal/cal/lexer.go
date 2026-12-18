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
// All lexical rules live in scanTokenAt; Lex only adds line/column tracking.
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

	for i < n {
		start := i
		kind, end, simple, ok := scanTokenAt(src, start)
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

// scanTokenAt scans one C/AL token starting at start without skipping trivia.
// It returns the token kind, the byte offset immediately after the token, and
// whether the token is simple single-line ASCII whose column width is exactly
// end-start. ok is false when start is outside src.
//
// This function is the single source of truth for C/AL lexical rules; both
// Lex and the streaming parser helpers below use it.
func scanTokenAt(src string, start int) (tokenKind TokenKind, end int, simple bool, ok bool) {
	n := len(src)
	if start < 0 || start >= n {
		return 0, start, false, false
	}
	i := start
	ch := src[i]

	// Newline (\r\n or \n)
	if ch == '\r' && i+1 < n && src[i+1] == '\n' {
		return TokNewline, i + 2, false, true
	}
	if ch == '\n' {
		return TokNewline, i + 1, false, true
	}

	// Horizontal whitespace
	if ch == ' ' || ch == '\t' {
		j := i + 1
		for j < n && (src[j] == ' ' || src[j] == '\t') {
			j++
		}
		return TokWhitespace, j, true, true
	}

	// Fast ASCII identifier path (99%+ of C/AL identifiers)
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

	// Line comment //
	if ch == '/' && i+1 < n && src[i+1] == '/' {
		j := i + 2
		for j < n && src[j] != '\n' && src[j] != '\r' {
			j++
		}
		return TokLineComment, j, false, true
	}

	// Block comment { ... } (supports nested braces in C/AL)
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

	// String literal '...' (doubled '' escapes quote)
	if ch == '\'' {
		return TokString, scanQuoted(src, i, '\''), false, true
	}

	// Quoted identifier "..." (doubled "" escapes quote)
	if ch == '"' {
		return TokQuotedIdent, scanQuoted(src, i, '"'), false, true
	}

	// Number / Date / Time / DateTime literal (e.g. 123, 12.34, 0D, 010126D, 120000T, 0DT, 100L)
	if ch >= '0' && ch <= '9' {
		j := i + 1
		for j < n && src[j] >= '0' && src[j] <= '9' {
			j++
		}
		// Decimal part (avoid consuming '..' range operator!)
		if j < n && src[j] == '.' && (j+1 >= n || src[j+1] != '.') && (j+1 < n && src[j+1] >= '0' && src[j+1] <= '9') {
			j++
			for j < n && src[j] >= '0' && src[j] <= '9' {
				j++
			}
		}
		// Optional C/AL literal suffix: DT, D, T, L
		if j+1 < n && (src[j] == 'D' || src[j] == 'd') && (src[j+1] == 'T' || src[j+1] == 't') && !isIdentPartByte(src, j+2) {
			j += 2
		} else if j < n && (src[j] == 'D' || src[j] == 'd' || src[j] == 'T' || src[j] == 't' || src[j] == 'L' || src[j] == 'l') && !isIdentPartByte(src, j+1) {
			j++
		}
		return TokNumber, j, true, true
	}

	// Non-ASCII identifier (Unicode-aware for Russian/non-ASCII identifiers if any)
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
			return kind, i + 2, true, true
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
		return kind, i + 1, false, true
	}
	return kind, i + 1, true, true
}

// scanQuoted scans a single- or double-quoted literal starting at the opening
// quote. Doubled quotes escape a quote; an unescaped newline terminates the
// token without consuming it.
func scanQuoted(src string, start int, quote byte) int {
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

// isTriviaStartByte reports whether ch can begin a trivia token. It is a fast
// pre-filter for skipTrivia; scanTokenAt makes the final classification.
func isTriviaStartByte(ch byte) bool {
	return ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r' || ch == '/' || ch == '{'
}

// skipTrivia advances past whitespace, newlines, line comments, and nested
// block comments, following the same classification as Lex.
func skipTrivia(src string, pos int) int {
	n := len(src)
	for pos < n {
		if !isTriviaStartByte(src[pos]) {
			return pos
		}
		kind, end, _, ok := scanTokenAt(src, pos)
		if !ok {
			return pos
		}
		switch kind {
		case TokWhitespace, TokNewline, TokLineComment, TokBlockComment:
			pos = end
		default:
			return pos
		}
	}
	return pos
}

// tokenAt returns the token starting at start, without skipping trivia. Line
// and column fields are left zero; parser callers only need kinds and offsets.
func tokenAt(src string, start int) (Token, bool) {
	kind, end, _, ok := scanTokenAt(src, start)
	if !ok {
		return Token{}, false
	}
	return Token{Kind: kind, Text: src[start:end], Start: start, End: end}, true
}

// nextCodeToken returns the next non-trivia token at or after pos and the byte
// position immediately after it.
func nextCodeToken(src string, pos int) (Token, int, bool) {
	pos = skipTrivia(src, pos)
	if pos >= len(src) {
		return Token{}, pos, false
	}
	kind, end, _, ok := scanTokenAt(src, pos)
	if !ok {
		return Token{}, pos, false
	}
	return Token{Kind: kind, Text: src[pos:end], Start: pos, End: end}, end, true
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
