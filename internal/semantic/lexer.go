package semantic

import (
	"sort"
	"unicode/utf8"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/syntax"
)

// TokenizeCode uses the canonical C/AL scanner for bodies without a CST,
// including fragments rewritten by the WITH rule.
func TokenizeCode(src string) []cal.Token { return cal.Lex(src) }

// Avoid walking all preceding procedures for each body in a large object.
func tokensStartingAt(tree *syntax.Tree, start int) []syntax.Token {
	tokens := tree.Root.Tokens
	i := sort.Search(len(tokens), func(i int) bool { return tokens[i].End > start })
	return tokens[i:]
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
	for _, st := range tokensStartingAt(tree, startAbs) {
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
	for _, st := range tokensStartingAt(tree, startAbs) {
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
