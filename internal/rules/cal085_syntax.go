package rules

import (
	"bytes"

	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/objectfile"
	"prereviewcal/internal/syntax"
)

var cal085BOM = []byte{0xEF, 0xBB, 0xBF}

// runSyntaxCheck reports CST syntax errors from internal/syntax as CAL085. It
// is read-only (Fixed=false). When obj is non-nil its Raw body is parsed so
// Start/End use the same BOM-free coordinates as every other rule; otherwise
// raw is parsed with any UTF-8 BOM removed. In diff mode only errors whose
// line span touches a changed line are reported.
func runSyntaxCheck(obj *objectfile.ObjectFile, raw []byte, fscope *diffscope.FileScope) []Diagnostic {
	src := raw
	if obj != nil {
		src = []byte(obj.Raw)
	}
	src = bytes.TrimPrefix(src, cal085BOM)
	if len(src) == 0 {
		return nil
	}
	tree := syntax.Parse(src)
	if tree == nil || len(tree.Diagnostics) == 0 {
		return nil
	}
	var diags []Diagnostic
	for _, sd := range tree.Diagnostics {
		line := sd.Line
		if line <= 0 {
			line = tree.LineOfOffset(sd.Start)
		}
		if !syntaxSpanInDiffScope(tree, sd, line, fscope) {
			continue
		}
		diags = append(diags, newDiag(config.RuleSyntaxErrors, SeverityError, line, false, i18n.MsgCAL085SyntaxError, sd.Message).withSpan(sd.Start, sd.End))
	}
	return diags
}

// syntaxSpanInDiffScope reports whether any line of the syntax diagnostic span
// [startLine, endLine] is changed. Without a diff baseline every line counts.
func syntaxSpanInDiffScope(tree *syntax.Tree, sd syntax.SyntaxDiagnostic, startLine int, fscope *diffscope.FileScope) bool {
	if fscope == nil || !fscope.HasDiff() {
		return true
	}
	endLine := startLine
	if sd.End > sd.Start {
		endLine = tree.LineOfOffset(sd.End - 1)
	}
	for l := startLine; l <= endLine; l++ {
		if fscope.LineChanged(l) {
			return true
		}
	}
	return false
}
