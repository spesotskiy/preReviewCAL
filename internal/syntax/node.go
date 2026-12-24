// Package syntax implements a lossless concrete syntax tree (CST) for NAV 2017
// C/AL object export files (.txt).
//
// The parser never fails: Parse always returns a tree whose Render() equals the
// original input byte-for-byte, even for empty, truncated or badly malformed
// sources. Whitespace, line endings, UTF-8 BOM, // line comments, nested { }
// block comments and opaque RDLDATA/WORDLAYOUT payloads are all retained as
// tokens in the tree.
package syntax

import (
	"strings"

	"prereviewcal/internal/textpos"
)

// Kind identifies the syntactic role of a Node.
type Kind int

const (
	KindFile Kind = iota
	KindObject
	KindObjectHeader
	KindSection
	KindEntry
	KindProperty
	KindTrigger
	KindVarSection
	KindVarDecl
	KindAttribute
	KindProcDecl
	KindParamList
	KindParam
	KindBlock
	KindIfStmt
	KindCaseStmt
	KindRepeatStmt
	KindWhileStmt
	KindForStmt
	KindWithStmt
	KindExitStmt
	KindAssertErrorStmt
	KindAssignStmt
	KindCallStmt
	KindEmptyStmt
	KindExpr
	KindRawLayout
	KindError
	KindMissing
)

var kindNames = map[Kind]string{
	KindFile:         "File",
	KindObject:       "Object",
	KindObjectHeader: "ObjectHeader",
	KindSection:      "Section",
	KindEntry:        "Entry",
	KindProperty:     "Property",
	KindTrigger:      "Trigger",
	KindVarSection:   "VarSection",
	KindVarDecl:      "VarDecl",
	KindAttribute:    "Attribute",
	KindProcDecl:     "ProcDecl",
	KindParamList:    "ParamList",
	KindParam:        "Param",
	KindBlock:        "Block",
	KindIfStmt:       "IfStmt",
	KindCaseStmt:     "CaseStmt",
	KindRepeatStmt:   "RepeatStmt",
	KindWhileStmt:    "WhileStmt",
	KindForStmt:      "ForStmt",
	KindWithStmt:        "WithStmt",
	KindExitStmt:        "ExitStmt",
	KindAssertErrorStmt: "AssertErrorStmt",
	KindAssignStmt:      "AssignStmt",
	KindCallStmt:     "CallStmt",
	KindEmptyStmt:    "EmptyStmt",
	KindExpr:         "Expr",
	KindRawLayout:    "RawLayout",
	KindError:        "Error",
	KindMissing:      "Missing",
}

// String returns a human-readable name for the node kind.
func (k Kind) String() string {
	if s, ok := kindNames[k]; ok {
		return s
	}
	return "Kind(?)"
}

// TokenKind classifies a lossless lexical token. Trivia tokens (whitespace,
// newlines, comments and BOM) are represented explicitly in the token stream.
type TokenKind int

const (
	TokEOF TokenKind = iota
	TokBOM
	TokWhitespace
	TokNewline
	TokLineComment
	TokBlockComment
	TokIdent
	TokQuotedIdent
	TokNumber
	TokString
	TokAssign       // :=
	TokPlusAssign   // +=
	TokMinusAssign  // -=
	TokMulAssign    // *=
	TokDivAssign    // /=
	TokNE           // <>
	TokLE           // <=
	TokGE           // >=
	TokEQ           // =
	TokLT           // <
	TokGT           // >
	TokPlus         // +
	TokMinus        // -
	TokStar         // *
	TokSlash        // /
	TokRange        // ..
	TokScope        // ::
	TokDot          // .
	TokComma        // ,
	TokSemi         // ;
	TokColon        // :
	TokAt           // @
	TokLParen       // (
	TokRParen       // )
	TokLBracket     // [
	TokRBracket     // ]
	TokLBrace       // { (structural, in metadata mode)
	TokRBrace       // } (structural, in metadata mode / section close)
	TokBracketValue // [ ... ] consumed as one metadata value
	TokOther
	TokRaw
)

// Token is one lossless slice of the source. Text is always the exact bytes
// [Start, End) of the original input. Leading and Trailing hold the adjacent
// trivia tokens for convenience; the flat token stream in Tree.Root.Tokens
// remains authoritative for Render.
type Token struct {
	Kind     TokenKind
	Text     string
	Start    int
	End      int
	Unclosed bool
	Leading  []Token
	Trailing []Token
}

// IsTrivia reports whether the token is whitespace, newline, a comment or BOM.
func (t Token) IsTrivia() bool {
	switch t.Kind {
	case TokBOM, TokWhitespace, TokNewline, TokLineComment, TokBlockComment:
		return true
	}
	return false
}

// IsComment reports whether the token is a // or { } comment.
func (t Token) IsComment() bool {
	return t.Kind == TokLineComment || t.Kind == TokBlockComment
}

// IsWord reports whether the token is an unquoted identifier matching word
// case-insensitively.
func (t Token) IsWord(word string) bool {
	return t.Kind == TokIdent && strings.EqualFold(t.Text, word)
}

// IdentName returns the unquoted identifier name for TokIdent or
// TokQuotedIdent, handling doubled "" escapes.
func (t Token) IdentName() string {
	if t.Kind == TokQuotedIdent && len(t.Text) >= 2 {
		inner := t.Text[1 : len(t.Text)-1]
		return strings.ReplaceAll(inner, `""`, `"`)
	}
	return t.Text
}

// Node is a concrete syntax tree node. Start and End are 0-based byte offsets
// into Tree.Raw; Tokens is a lossless slice covering every byte of [Start, End)
// (including internal trivia). Text is Raw[Start:End] for non-empty nodes.
type Node struct {
	Kind     Kind
	Start    int
	End      int
	Text     string
	Name     string
	Children []*Node
	Tokens   []Token
}

// Render concatenates the node's tokens. For a well-formed node this equals
// its Text/source slice byte-for-byte.
func (n *Node) Render() string {
	if n == nil {
		return ""
	}
	var b strings.Builder
	total := 0
	for _, tok := range n.Tokens {
		total += len(tok.Text)
	}
	b.Grow(total)
	for _, tok := range n.Tokens {
		b.WriteString(tok.Text)
	}
	return b.String()
}

// Walk walks the subtree rooted at n in source order. If fn returns false for a
// node its children are not visited.
func (n *Node) Walk(fn func(*Node) bool) {
	if n == nil {
		return
	}
	if !fn(n) {
		return
	}
	for _, c := range n.Children {
		c.Walk(fn)
	}
}

// Find returns the first node in the subtree with the given kind, or nil.
func (n *Node) Find(kind Kind) *Node {
	var found *Node
	n.Walk(func(cur *Node) bool {
		if cur.Kind == kind && found == nil {
			found = cur
			return false
		}
		return true
	})
	return found
}

// FindAll returns all nodes in the subtree with the given kind in source order.
func (n *Node) FindAll(kind Kind) []*Node {
	var out []*Node
	n.Walk(func(cur *Node) bool {
		if cur.Kind == kind {
			out = append(out, cur)
		}
		return true
	})
	return out
}

// Tree is the lossless parse result of one NAV 2017 C/AL file. Parse never
// returns nil and never fails; syntax problems are recorded in Diagnostics and
// as KindError/KindMissing nodes.
type Tree struct {
	Raw         string
	HadBOM      bool
	Root        *Node
	Diagnostics []SyntaxDiagnostic

	lineIndex *textpos.LineIndex
	views     *treeViews
}
