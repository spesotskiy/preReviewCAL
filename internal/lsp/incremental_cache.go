package lsp

import (
	"strings"
	"sync"

	"prereviewcal/internal/rules"
	"prereviewcal/internal/syntax"
)

// incDocEntry holds the per-document incremental analysis state. The lock
// serializes analysis for one open document; it is never held while acquiring
// the server's analysisMu.
type incDocEntry struct {
	mu sync.Mutex

	rules *rules.AnalyzeCache

	hasPrev        bool
	hadSyntaxDiags bool
}

// incSyntaxDiagnostics returns the syntax diagnostics for snap. When the rules
// cache took the single-procedure fast path, the previous document had no
// syntax errors, and a tiny parse of only the edited procedure is clean, the
// full 388 KB CST parse is skipped. Any doubt falls back to the full parser so
// syntax diagnostics stay byte-for-byte identical.
func incSyntaxDiagnostics(entry *incDocEntry, snap DocumentSnapshot, enc PositionEncoding, info rules.FastPathInfo) []LSPDiagnostic {
	if entry != nil && entry.hasPrev && !entry.hadSyntaxDiags &&
		info.Used && info.SingleChangedProcedure && info.ChangedProcedureRaw != "" &&
		incSmallProcedureSyntaxClean(info.ChangedProcedureRaw) {
		entry.hadSyntaxDiags = false
		return []LSPDiagnostic{}
	}
	diags := syntaxDiagnosticsForSnapshot(snap, enc)
	if entry != nil {
		entry.hasPrev = true
		entry.hadSyntaxDiags = len(diags) > 0
	}
	return diags
}

func incSmallProcedureSyntaxClean(procRaw string) bool {
	var b strings.Builder
	b.Grow(len(procRaw) + 96)
	b.WriteString("OBJECT Codeunit 50100 Syntax Probe\r\n{\r\n  CODE\r\n  {\r\n")
	b.WriteString(procRaw)
	if !strings.HasSuffix(procRaw, "\n") {
		b.WriteString("\r\n")
	}
	b.WriteString("    BEGIN\r\n    END.\r\n  }\r\n}\r\n")
	tree := syntax.Parse([]byte(b.String()))
	return tree != nil && len(tree.Diagnostics) == 0
}
