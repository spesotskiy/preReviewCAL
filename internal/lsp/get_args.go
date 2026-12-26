package lsp

import (
	"sort"
	"strings"

	"prereviewcal/internal/cal"
)

const (
	getDelimParen = iota
	getDelimCall
	getDelimGet
	getDelimBracket
)

type getDelim struct {
	kind     int
	args     int
	getIndex int
}

// activeCallArgument finds the innermost enclosing call at offset and returns
// the callee token index in tokens plus the 0-based argument index under the
// cursor. tokens are significant tokens (no trivia) with absolute offsets.
func activeCallArgument(tokens []cal.Token, offset int) (calleeIndex, argument int, ok bool) {
	// Only scan the statement under the cursor. A procedure can contain
	// thousands of unrelated calls.
	end := sort.Search(len(tokens), func(i int) bool { return tokens[i].End > offset })
	start := end
	for start > 0 && tokens[start-1].Kind != cal.TokSemi {
		start--
	}
	stack := make([]getDelim, 0, 8)
	for i := start; i < len(tokens) && tokens[i].Start <= offset; i++ {
		t := tokens[i]
		if t.Kind == cal.TokSemi {
			break
		}
		if getBreaksCall(tokens, i) || (len(stack) > 0 && t.End >= offset && getStartsAssignment(tokens, i)) {
			stack = stack[:0]
		}
		if t.End > offset {
			break
		}
		switch t.Kind {
		case cal.TokLParen:
			kind := getDelimParen
			if i > 0 && getIsCallCallee(tokens[i-1]) {
				kind = getDelimCall
				if tokens[i-1].IsWord("GET") {
					kind = getDelimGet
				}
			}
			stack = append(stack, getDelim{kind: kind, getIndex: i - 1})
		case cal.TokLBracket:
			stack = append(stack, getDelim{kind: getDelimBracket})
		case cal.TokRParen:
			if n := len(stack); n > 0 {
				if stack[n-1].kind == getDelimBracket {
					stack = stack[:0]
				} else {
					stack = stack[:n-1]
				}
			}
		case cal.TokRBracket:
			if n := len(stack); n > 0 {
				if stack[n-1].kind == getDelimBracket {
					stack = stack[:n-1]
				} else {
					stack = stack[:0]
				}
			}
		case cal.TokComma:
			if n := len(stack); n > 0 && (stack[n-1].kind == getDelimCall || stack[n-1].kind == getDelimGet) {
				stack[n-1].args++
			}
		}
	}
	for i := len(stack) - 1; i >= 0; i-- {
		switch stack[i].kind {
		case getDelimCall, getDelimGet:
			return stack[i].getIndex, stack[i].args, true
		}
	}
	return 0, 0, false
}

// activeGetArgument finds the innermost enclosing GET call at offset and the
// 0-based argument under the cursor. tokens are significant tokens (no trivia)
// with absolute offsets. A nested call of another function masks an outer GET
// while the cursor is inside it.
func activeGetArgument(tokens []cal.Token, offset int) (getIndex, argument int, ok bool) {
	i, arg, ok := activeCallArgument(tokens, offset)
	if !ok || !tokens[i].IsWord("GET") {
		return 0, 0, false
	}
	return i, arg, true
}

func getBreaksCall(tokens []cal.Token, i int) bool {
	t := tokens[i]
	switch t.Kind {
	case cal.TokSemi, cal.TokAssign, cal.TokPlusAssign, cal.TokMinusAssign, cal.TokMulAssign, cal.TokDivAssign:
		return true
	}
	return getStartsStatement(t) || (i > 0 && getEndsOperand(tokens[i-1]) && getStartsOperand(t))
}

func getStartsStatement(t cal.Token) bool {
	if t.Kind != cal.TokIdent || !cal.IsStatementKeyword(t.Text) {
		return false
	}
	switch strings.ToUpper(t.Text) {
	case "AND", "OR", "XOR", "NOT", "DIV", "MOD", "IN", "OF", "TO", "DOWNTO", "TRUE", "FALSE":
		return false
	}
	return true
}

func getIsCallCallee(t cal.Token) bool {
	if t.Kind == cal.TokQuotedIdent {
		return true
	}
	return t.Kind == cal.TokIdent && !cal.IsStatementKeyword(t.Text)
}

func getStartsOperand(t cal.Token) bool {
	switch t.Kind {
	case cal.TokQuotedIdent, cal.TokNumber, cal.TokString:
		return true
	case cal.TokIdent:
		if t.IsWord("TRUE") || t.IsWord("FALSE") {
			return true
		}
		return !cal.IsStatementKeyword(t.Text)
	}
	return false
}

func getEndsOperand(t cal.Token) bool {
	return getStartsOperand(t) || t.Kind == cal.TokRParen || t.Kind == cal.TokRBracket
}

// getStartsAssignment reports whether tokens[i] begins a simple assignment
// target followed by := (Ident, member/index chain, then :=).
func getStartsAssignment(tokens []cal.Token, i int) bool {
	if i < 0 || i >= len(tokens) {
		return false
	}
	t := tokens[i]
	if t.Kind != cal.TokIdent && t.Kind != cal.TokQuotedIdent {
		return false
	}
	j := i + 1
	for j < len(tokens) {
		switch tokens[j].Kind {
		case cal.TokDot, cal.TokScope:
			if j+1 < len(tokens) && (tokens[j+1].Kind == cal.TokIdent || tokens[j+1].Kind == cal.TokQuotedIdent) {
				j += 2
				continue
			}
			return false
		case cal.TokLBracket:
			depth := 0
			for j < len(tokens) {
				if tokens[j].Kind == cal.TokLBracket {
					depth++
				}
				if tokens[j].Kind == cal.TokRBracket {
					depth--
					if depth == 0 {
						j++
						break
					}
				}
				j++
			}
			if depth != 0 {
				return false
			}
		case cal.TokAssign:
			return true
		default:
			return false
		}
	}
	return false
}

// getArgumentOffsets returns the Start offset of the first significant token
// of each argument of the GET call at getIndex, -1 for empty arguments, and
// nil for GET() or an unclosed/invalid call.
func getArgumentOffsets(tokens []cal.Token, getIndex int) []int {
	ranges := getArgumentRanges(tokens, getIndex)
	if ranges == nil {
		return nil
	}
	offsets := make([]int, len(ranges))
	for i, r := range ranges {
		offsets[i] = -1
		if r[0] < r[1] {
			offsets[i] = tokens[r[0]].Start
		}
	}
	return offsets
}

// getArgumentRanges returns the [start, end) token-index range of each argument
// of the GET call at getIndex (end is the index of the closing ',' or ')'), and
// nil for GET() or an unclosed/invalid call. Empty arguments have start == end.
func getArgumentRanges(tokens []cal.Token, getIndex int) [][2]int {
	if getIndex < 0 || getIndex >= len(tokens)-1 || !tokens[getIndex].IsWord("GET") || tokens[getIndex+1].Kind != cal.TokLParen {
		return nil
	}
	var ranges [][2]int
	var nested []cal.TokenKind
	argStart := getIndex + 2
	for i := getIndex + 2; i < len(tokens); i++ {
		t := tokens[i]
		if getBreaksCall(tokens, i) {
			return nil
		}
		if len(nested) == 0 {
			switch t.Kind {
			case cal.TokComma:
				ranges = append(ranges, [2]int{argStart, i})
				argStart = i + 1
				continue
			case cal.TokRParen:
				if len(ranges) == 0 && argStart == i {
					return nil
				}
				return append(ranges, [2]int{argStart, i})
			}
		}
		switch t.Kind {
		case cal.TokLParen:
			nested = append(nested, cal.TokRParen)
		case cal.TokLBracket:
			nested = append(nested, cal.TokRBracket)
		case cal.TokRBracket, cal.TokRParen:
			n := len(nested)
			if n == 0 || nested[n-1] != t.Kind {
				return nil
			}
			nested = nested[:n-1]
		}
	}
	return nil
}
