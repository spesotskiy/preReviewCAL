package syntax

import "prereviewcal/internal/textpos"

// SyntaxDiagnostic is a syntax problem found while parsing. Start and End are
// 0-based byte offsets in Tree.Raw; Line is 1-based and computed via
// textpos.LineIndex. Code is always "SYNTAX" for now.
type SyntaxDiagnostic struct {
	Start   int
	End     int
	Line    int
	Message string
	Code    string
}

// DiagCodeSyntax is the diagnostic code used for all syntax diagnostics.
const DiagCodeSyntax = "SYNTAX"

func (t *Tree) ensureLineIndex() *textpos.LineIndex {
	if t == nil {
		return nil
	}
	if t.lineIndex == nil {
		t.lineIndex = textpos.NewLineIndex(t.Raw)
	}
	return t.lineIndex
}

// LineOfOffset returns the 1-based line number for a byte offset in Raw.
func (t *Tree) LineOfOffset(offset int) int {
	if t == nil {
		return 1
	}
	return t.ensureLineIndex().Line1Based(offset)
}
