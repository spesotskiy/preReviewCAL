package semantic

import (
	"unicode"
	"unicode/utf8"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/syntax"
)

// TokenizeCode losslessly lexes a C/AL code fragment into cal.Token values
// (including trivia) with Line/Col relative to the start of src. The scanner
// follows the same lexical rules as the CST/cal lexers: nested { } block
// comments, // line comments, doubled quotes, C/AL numeric suffixes, and
// Unicode identifiers. It is used for transformed fragments (where no CST
// token range exists any more).
func TokenizeCode(src string) []cal.Token {
	n := len(src)
	if n == 0 {
		return nil
	}
	tokens := make([]cal.Token, 0, n/4+8)
	i := 0
	line := 1
	col := 1
	for i < n {
		start := i
		kind, end, simple, ok := scanCodeToken(src, start)
		if !ok || end <= start {
			break
		}
		tokens = append(tokens, cal.Token{
			Kind:  kind,
			Text:  src[start:end],
			Start: start,
			End:   end,
			Line:  line,
			Col:   col,
		})
		if kind == cal.TokNewline {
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

func scanCodeToken(src string, start int) (cal.TokenKind, int, bool, bool) {
	n := len(src)
	if start < 0 || start >= n {
		return cal.TokEOF, start, false, false
	}
	i := start
	ch := src[i]

	if ch == '\r' && i+1 < n && src[i+1] == '\n' {
		return cal.TokNewline, i + 2, false, true
	}
	if ch == '\n' {
		return cal.TokNewline, i + 1, false, true
	}
	if ch == ' ' || ch == '\t' {
		j := i + 1
		for j < n && (src[j] == ' ' || src[j] == '\t') {
			j++
		}
		return cal.TokWhitespace, j, true, true
	}
	if ch == '/' && i+1 < n && src[i+1] == '/' {
		j := i + 2
		for j < n && src[j] != '\n' && src[j] != '\r' {
			j++
		}
		return cal.TokLineComment, j, false, true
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
		return cal.TokBlockComment, j, false, true
	}
	if ch == '\'' {
		return cal.TokString, scanQuoted(src, i, '\''), false, true
	}
	if ch == '"' {
		return cal.TokQuotedIdent, scanQuoted(src, i, '"'), false, true
	}
	if ch >= '0' && ch <= '9' {
		j := i + 1
		for j < n && src[j] >= '0' && src[j] <= '9' {
			j++
		}
		if j+1 < n && src[j] == '.' && src[j+1] != '.' && src[j+1] >= '0' && src[j+1] <= '9' {
			j++
			for j < n && src[j] >= '0' && src[j] <= '9' {
				j++
			}
		}
		if j+1 < n && (src[j] == 'D' || src[j] == 'd') && (src[j+1] == 'T' || src[j+1] == 't') && !isIdentPartAt(src, j+2) {
			j += 2
		} else if j < n && (src[j] == 'D' || src[j] == 'd' || src[j] == 'T' || src[j] == 't' || src[j] == 'L' || src[j] == 'l') && !isIdentPartAt(src, j+1) {
			j++
		}
		return cal.TokNumber, j, true, true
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
			return cal.TokIdent, j, false, true
		}
		return cal.TokIdent, j, true, true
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
			return cal.TokIdent, j, false, true
		}
		return cal.TokOther, i + size, false, true
	}

	if i+1 < n {
		var kind cal.TokenKind
		switch ch {
		case ':':
			if src[i+1] == '=' {
				kind = cal.TokAssign
			} else if src[i+1] == ':' {
				kind = cal.TokScope
			}
		case '+':
			if src[i+1] == '=' {
				kind = cal.TokPlusAssign
			}
		case '-':
			if src[i+1] == '=' {
				kind = cal.TokMinusAssign
			}
		case '*':
			if src[i+1] == '=' {
				kind = cal.TokMulAssign
			}
		case '/':
			if src[i+1] == '=' {
				kind = cal.TokDivAssign
			}
		case '<':
			if src[i+1] == '>' {
				kind = cal.TokNE
			} else if src[i+1] == '=' {
				kind = cal.TokLE
			}
		case '>':
			if src[i+1] == '=' {
				kind = cal.TokGE
			}
		case '.':
			if src[i+1] == '.' {
				kind = cal.TokRange
			}
		}
		if kind != 0 {
			return kind, i + 2, true, true
		}
	}

	var kind cal.TokenKind
	switch ch {
	case '=':
		kind = cal.TokEQ
	case '<':
		kind = cal.TokLT
	case '>':
		kind = cal.TokGT
	case '+':
		kind = cal.TokPlus
	case '-':
		kind = cal.TokMinus
	case '*':
		kind = cal.TokStar
	case '/':
		kind = cal.TokSlash
	case '.':
		kind = cal.TokDot
	case ',':
		kind = cal.TokComma
	case ';':
		kind = cal.TokSemi
	case ':':
		kind = cal.TokColon
	case '@':
		kind = cal.TokAt
	case '(':
		kind = cal.TokLParen
	case ')':
		kind = cal.TokRParen
	case '[':
		kind = cal.TokLBracket
	case ']':
		kind = cal.TokRBracket
	default:
		kind = cal.TokOther
	}
	if ch == '\r' {
		return kind, i + 1, false, true
	}
	return kind, i + 1, true, true
}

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

func isIdentStartRune(r rune) bool {
	return unicode.IsLetter(r) || r == '_'
}

func isIdentPartRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_'
}

func isIdentPartAt(s string, idx int) bool {
	if idx >= len(s) {
		return false
	}
	r, _ := utf8.DecodeRuneInString(s[idx:])
	return isIdentPartRune(r)
}

func mapSyntaxTokenKind(k syntax.TokenKind) cal.TokenKind {
	switch k {
	case syntax.TokEOF:
		return cal.TokEOF
	case syntax.TokBOM:
		return cal.TokWhitespace
	case syntax.TokWhitespace:
		return cal.TokWhitespace
	case syntax.TokNewline:
		return cal.TokNewline
	case syntax.TokLineComment:
		return cal.TokLineComment
	case syntax.TokBlockComment:
		return cal.TokBlockComment
	case syntax.TokIdent:
		return cal.TokIdent
	case syntax.TokQuotedIdent:
		return cal.TokQuotedIdent
	case syntax.TokNumber:
		return cal.TokNumber
	case syntax.TokString:
		return cal.TokString
	case syntax.TokAssign:
		return cal.TokAssign
	case syntax.TokPlusAssign:
		return cal.TokPlusAssign
	case syntax.TokMinusAssign:
		return cal.TokMinusAssign
	case syntax.TokMulAssign:
		return cal.TokMulAssign
	case syntax.TokDivAssign:
		return cal.TokDivAssign
	case syntax.TokNE:
		return cal.TokNE
	case syntax.TokLE:
		return cal.TokLE
	case syntax.TokGE:
		return cal.TokGE
	case syntax.TokEQ:
		return cal.TokEQ
	case syntax.TokLT:
		return cal.TokLT
	case syntax.TokGT:
		return cal.TokGT
	case syntax.TokPlus:
		return cal.TokPlus
	case syntax.TokMinus:
		return cal.TokMinus
	case syntax.TokStar:
		return cal.TokStar
	case syntax.TokSlash:
		return cal.TokSlash
	case syntax.TokRange:
		return cal.TokRange
	case syntax.TokScope:
		return cal.TokScope
	case syntax.TokDot:
		return cal.TokDot
	case syntax.TokComma:
		return cal.TokComma
	case syntax.TokSemi:
		return cal.TokSemi
	case syntax.TokColon:
		return cal.TokColon
	case syntax.TokAt:
		return cal.TokAt
	case syntax.TokLParen:
		return cal.TokLParen
	case syntax.TokRParen:
		return cal.TokRParen
	case syntax.TokLBracket:
		return cal.TokLBracket
	case syntax.TokRBracket:
		return cal.TokRBracket
	case syntax.TokLBrace:
		return cal.TokOther
	case syntax.TokRBrace:
		return cal.TokOther
	case syntax.TokBracketValue:
		return cal.TokOther
	default:
		return cal.TokOther
	}
}

// tokensFromSyntax extracts tokens covering the absolute byte range
// [startAbs, endAbs) from a syntax tree and returns them with offsets relative
// to startAbs and Line/Col relative to the start of the range. Trivia is
// preserved so the result matches cal.Lex on the corresponding slice.
func tokensFromSyntax(tree *syntax.Tree, raw string, startAbs, endAbs int) []cal.Token {
	if tree == nil || tree.Root == nil {
		return nil
	}
	if startAbs < 0 {
		startAbs = 0
	}
	if endAbs > len(raw) {
		endAbs = len(raw)
	}
	if endAbs < startAbs {
		return nil
	}
	var toks []cal.Token
	line, col := 1, 1
	cursor := startAbs
	for _, st := range tree.Root.Tokens {
		if st.Kind == syntax.TokEOF || st.End <= startAbs {
			continue
		}
		if st.Start >= endAbs {
			break
		}
		// Ranges in the binder are token/line boundaries. If a range starts
		// or ends in the middle of trivia, trim it to the requested slice.
		s, e := st.Start, st.End
		text := st.Text
		if s < startAbs {
			cut := startAbs - s
			s = startAbs
			if cut <= len(text) {
				text = text[cut:]
			} else {
				text = ""
			}
		}
		if e > endAbs {
			cut := e - endAbs
			e = endAbs
			if cut <= len(text) {
				text = text[:len(text)-cut]
			} else {
				text = ""
			}
		}
		if e < s {
			continue
		}
		// Advance cursor over any gaps (should not happen for the lossless
		// CST, but keeps offsets/lines consistent on malformed input).
		if s > cursor {
			for j := cursor; j < s; {
				if raw[j] == '\n' {
					line++
					col = 1
				} else if raw[j] != '\r' {
					if raw[j] < utf8.RuneSelf {
						col++
						j++
						continue
					}
					_, sz := utf8.DecodeRuneInString(raw[j:])
					col++
					j += sz
					continue
				}
				j++
			}
			cursor = s
		}
		kind := mapSyntaxTokenKind(st.Kind)
		toks = append(toks, cal.Token{
			Kind:  kind,
			Text:  text,
			Start: s - startAbs,
			End:   e - startAbs,
			Line:  line,
			Col:   col,
		})
		if kind == cal.TokNewline {
			line++
			col = 1
		} else {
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
		cursor = e
	}
	return toks
}

// tokensAbsolute converts CST tokens in [startAbs,endAbs) to absolute
// offsets without line/col requirements (Line is absolute 1-based line if
// needed by callers). Binder uses offsets directly; line numbers are mostly
// used by diagnostics from rules which use tokensFromSyntax with relative
// offsets.
func tokensAbsolute(tree *syntax.Tree, startAbs, endAbs int) []cal.Token {
	if tree == nil || tree.Root == nil {
		return nil
	}
	if startAbs < 0 {
		startAbs = 0
	}
	if endAbs > len(tree.Raw) {
		endAbs = len(tree.Raw)
	}
	var out []cal.Token
	for _, st := range tree.Root.Tokens {
		if st.Kind == syntax.TokEOF || st.End <= startAbs {
			continue
		}
		if st.Start >= endAbs {
			break
		}
		s, e := st.Start, st.End
		text := st.Text
		if s < startAbs {
			cut := startAbs - s
			s = startAbs
			if cut <= len(text) {
				text = text[cut:]
			} else {
				text = ""
			}
		}
		if e > endAbs {
			cut := e - endAbs
			e = endAbs
			if cut <= len(text) {
				text = text[:len(text)-cut]
			} else {
				text = ""
			}
		}
		if e < s {
			continue
		}
		out = append(out, cal.Token{
			Kind:  mapSyntaxTokenKind(st.Kind),
			Text:  text,
			Start: s,
			End:   e,
		})
	}
	return out
}
