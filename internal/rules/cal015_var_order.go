package rules

import (
	"sort"
	"strings"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/objectfile"
)

// CAL015 (AL AA0021 port): stable sorting of local VAR declarations by type.
//
// Only local VAR sections of CODE procedures and embedded triggers are
// considered; global VAR sections, procedure parameters and the return
// variable are never touched. A block is checked and reordered only in
// diffscope.ModeFull: ModeSkip and ModePartial units are left completely
// alone. Blocks with fewer than two declarations, with comments (// or
// { ... }, which includes change-marker lines) inside the VAR block, or with
// non-contiguous declaration lines are skipped conservatively, so moving
// whole declaration lines can never lose or duplicate source bytes.
//
// Type groups, compared on VarDecl.BaseType case-insensitively (the parser
// already resolves "ARRAY [...] OF T" and leading "TEMPORARY" into BaseType,
// so an ARRAY of Record ranks as Record and a TEMPORARY Record ranks as
// Record):
//
//	Record, Report, Codeunit, XMLport, Page, Query, Form/Dataport,
//	complex/system NAV types (Notification, InStream, DotNet, ...),
//	everything else (scalars and unknown types).
//
// The sort is stable (sort.SliceStable): declarations within one group keep
// their original relative order; names and @IDs are never re-sorted.
const (
	cal015RankRecord = iota
	cal015RankReport
	cal015RankCodeunit
	cal015RankXMLport
	cal015RankPage
	cal015RankQuery
	cal015RankLegacyObject // Form / Dataport
	cal015RankComplex      // system/complex NAV types, before scalars
	cal015RankOther        // scalars and unknown types, stable
)

// cal015ComplexTypes are the group-8 NAV types that sort after the object
// references and before the scalar types.
var cal015ComplexTypes = map[string]bool{
	"notification":      true,
	"bigtext":           true,
	"dateformula":       true,
	"recordid":          true,
	"recordref":         true,
	"fieldref":          true,
	"keyref":            true,
	"filterpagebuilder": true,
	"instream":          true,
	"outstream":         true,
	"file":              true,
	"dialog":            true,
	"variant":           true,
	"dotnet":            true,
	"automation":        true,
	"ocx":               true,
	"testpage":          true,
	"testrequestpage":   true,
	"transactiontype":   true,
	"tablefilter":       true,
	"media":             true,
	"mediaset":          true,
}

// runLocalVarOrderRule implements CAL015.
func runLocalVarOrderRule(obj *objectfile.ObjectFile, cfg *config.Config, fscope *diffscope.FileScope, autoFix bool) ([]objectfile.SpanEdit, []Diagnostic) {
	return runLocalVarOrderRuleMode(obj, cfg, fscope, autoFix, false)
}

func runLocalVarOrderRuleWithCache(obj *objectfile.ObjectFile, cfg *config.Config, fscope *diffscope.FileScope, autoFix bool, cache *unitBodyCache) ([]objectfile.SpanEdit, []Diagnostic) {
	return runLocalVarOrderRuleModeWithCache(obj, cfg, fscope, autoFix, false, cache)
}

// runLocalVarOrderRuleAnalyze is the read-only ModeAnalyze variant of CAL015.
// When cfg.AutoFixEnabled(CAL015) is true, diagnostics carry a structured Fix
// reordering the VAR block in original-input coordinates; otherwise Fixes is nil.
func runLocalVarOrderRuleAnalyze(obj *objectfile.ObjectFile, cfg *config.Config, fscope *diffscope.FileScope) []Diagnostic {
	return runLocalVarOrderRuleAnalyzeWithCache(obj, cfg, fscope, nil)
}

func runLocalVarOrderRuleAnalyzeWithCache(obj *objectfile.ObjectFile, cfg *config.Config, fscope *diffscope.FileScope, cache *unitBodyCache) []Diagnostic {
	autoFix := cfg != nil && cfg.AutoFixEnabled(config.RuleLocalVarOrder)
	_, diags := runLocalVarOrderRuleModeWithCache(obj, cfg, fscope, autoFix, true, cache)
	return diags
}

func runLocalVarOrderRuleMode(obj *objectfile.ObjectFile, cfg *config.Config, fscope *diffscope.FileScope, autoFix, analyze bool) ([]objectfile.SpanEdit, []Diagnostic) {
	return runLocalVarOrderRuleModeWithCache(obj, cfg, fscope, autoFix, analyze, nil)
}

func runLocalVarOrderRuleModeWithCache(obj *objectfile.ObjectFile, _ *config.Config, fscope *diffscope.FileScope, autoFix, analyze bool, cache *unitBodyCache) ([]objectfile.SpanEdit, []Diagnostic) {
	if obj == nil {
		return nil, nil
	}
	var spanEdits []objectfile.SpanEdit
	var diags []Diagnostic

	for _, tr := range obj.Triggers {
		us := fscope.TriggerScope(tr)
		if us == nil || us.Mode != diffscope.ModeFull {
			continue
		}
		td := obj.ParseTrigger(tr)
		edits, d := checkLocalVarOrderWithCache(obj, tr.Raw, tr.StartOffset, td.LocalVars, autoFix, analyze, cache)
		spanEdits = append(spanEdits, edits...)
		diags = append(diags, d...)
	}

	if obj.Code != nil {
		cs := obj.CodeSection()
		if cs != nil {
			for _, proc := range cs.Procedures {
				us := fscope.ProcScope(proc)
				if us == nil || us.Mode != diffscope.ModeFull {
					continue
				}
				edits, d := checkLocalVarOrderWithCache(obj, obj.Code.Raw, obj.Code.StartOffset, proc.LocalVars, autoFix, analyze, cache)
				spanEdits = append(spanEdits, edits...)
				diags = append(diags, d...)
			}
		}
	}

	return sortAndFilterSpanEdits(spanEdits), diags
}

// checkLocalVarOrder inspects one local VAR section. raw is the text the
// offsets refer to (CODE section or trigger block) and base its absolute file
// offset. It returns at most one SpanEdit covering exactly the declaration
// lines and at most one diagnostic for the first out-of-order declaration.
func checkLocalVarOrder(obj *objectfile.ObjectFile, raw string, base int, vs *cal.VarSection, autoFix, analyze bool) ([]objectfile.SpanEdit, []Diagnostic) {
	return checkLocalVarOrderWithCache(obj, raw, base, vs, autoFix, analyze, nil)
}

func checkLocalVarOrderWithCache(obj *objectfile.ObjectFile, raw string, base int, vs *cal.VarSection, autoFix, analyze bool, cache *unitBodyCache) ([]objectfile.SpanEdit, []Diagnostic) {
	if vs == nil || len(vs.Decls) < 2 {
		return nil, nil
	}
	decls := vs.Decls
	first := decls[0]
	last := decls[len(decls)-1]

	// Conservative guards: every declaration must occupy whole contiguous
	// lines, starting at its line start with only indentation before the
	// name. This rejects declarations sharing a line with VAR/another
	// declaration, blank lines between declarations, and any other layout
	// where moving whole lines would not be a pure permutation.
	if vs.VarWordPos < 0 || vs.VarWordPos > first.StartOffset {
		return nil, nil
	}
	for i, vd := range decls {
		if vd.StartOffset < 0 || vd.EndOffset <= vd.StartOffset || vd.EndOffset > len(raw) ||
			vd.NameStart < vd.StartOffset || vd.NameEnd <= vd.NameStart || vd.NameEnd > vd.EndOffset {
			return nil, nil
		}
		if strings.Trim(raw[vd.StartOffset:vd.NameStart], " \t") != "" {
			return nil, nil
		}
		if !strings.HasSuffix(raw[vd.StartOffset:vd.EndOffset], "\n") {
			return nil, nil
		}
		if i > 0 && decls[i-1].EndOffset != vd.StartOffset {
			return nil, nil
		}
	}

	// Any comment inside the VAR block (from the VAR word through the last
	// declaration line) makes the block ambiguous: // line comments, { ... }
	// block comments and change markers (// LCG ... <<) all skip the block.
	// The lexer keeps comment-like text inside string literals (TextConst)
	// and quoted identifiers out of comment tokens, so those stay sortable.
	for _, tok := range cache.tokensFor(raw[vs.VarWordPos:last.EndOffset]) {
		if tok.IsComment() {
			return nil, nil
		}
	}

	sorted := make([]*cal.VarDecl, len(decls))
	copy(sorted, decls)
	sort.SliceStable(sorted, func(i, j int) bool {
		return cal015TypeRankWithCache(sorted[i], cache) < cal015TypeRankWithCache(sorted[j], cache)
	})

	badIdx := -1
	for i := range decls {
		if sorted[i] != decls[i] {
			badIdx = i
			break
		}
	}
	if badIdx == -1 {
		return nil, nil
	}
	bad := decls[badIdx]
	lineNum := obj.LineOfOffset(base + bad.NameStart)
	spanStart, spanEnd := base+bad.NameStart, base+bad.NameEnd

	if !autoFix {
		return nil, []Diagnostic{
			newDiag(config.RuleLocalVarOrder, SeverityInfo, lineNum, false, i18n.MsgCAL015OutOfOrder, bad.Name).withSpan(spanStart, spanEnd),
		}
	}

	var b strings.Builder
	for _, vd := range sorted {
		b.WriteString(raw[vd.StartOffset:vd.EndOffset])
	}
	edit := objectfile.SpanEdit{
		Start:   base + first.StartOffset,
		End:     base + last.EndOffset,
		NewText: b.String(),
	}
	if analyze {
		d := newDiag(config.RuleLocalVarOrder, SeverityInfo, lineNum, false, i18n.MsgCAL015OutOfOrder, bad.Name).
			withSpan(spanStart, spanEnd)
		d = attachDiagnosticFix(d, "Sort local VAR declarations by type",
			TextEdit{Start: edit.Start, End: edit.End, NewText: edit.NewText})
		return nil, []Diagnostic{d}
	}
	return []objectfile.SpanEdit{edit}, []Diagnostic{
		newDiag(config.RuleLocalVarOrder, SeverityInfo, lineNum, true, i18n.MsgCAL015Reordered, bad.Name).withSpan(spanStart, spanEnd),
	}
}

// cal015TypeRank returns the AA0021-style group rank of a declaration.
func cal015TypeRank(vd *cal.VarDecl) int {
	return cal015TypeRankWithCache(vd, nil)
}

func cal015TypeRankWithCache(vd *cal.VarDecl, cache *unitBodyCache) int {
	switch strings.ToLower(cal015BaseTypeWithCache(vd, cache)) {
	case "record":
		return cal015RankRecord
	case "report":
		return cal015RankReport
	case "codeunit":
		return cal015RankCodeunit
	case "xmlport":
		return cal015RankXMLport
	case "page":
		return cal015RankPage
	case "query":
		return cal015RankQuery
	case "form", "dataport":
		return cal015RankLegacyObject
	default:
		if cal015ComplexTypes[strings.ToLower(cal015BaseTypeWithCache(vd, cache))] {
			return cal015RankComplex
		}
		return cal015RankOther
	}
}

// cal015BaseType returns the effective base type of a declaration. The parser
// already folds "TEMPORARY" away and resolves "ARRAY [...] OF T" to T in
// BaseType; only a leading modifier mistaken for the base type (WITHEVENTS /
// INDATASET / ARRAY) needs a rescan of TypeText.
func cal015BaseType(vd *cal.VarDecl) string {
	return cal015BaseTypeWithCache(vd, nil)
}

func cal015BaseTypeWithCache(vd *cal.VarDecl, cache *unitBodyCache) string {
	bt := strings.TrimSpace(vd.BaseType)
	if bt != "" && !strings.EqualFold(bt, "TEMPORARY") &&
		!strings.EqualFold(bt, "WITHEVENTS") && !strings.EqualFold(bt, "INDATASET") &&
		!strings.EqualFold(bt, "ARRAY") {
		return bt
	}
	skipArray := false
	for _, tok := range cache.tokensFor(vd.TypeText) {
		if tok.IsTrivia() || tok.Kind == cal.TokEOF {
			continue
		}
		if skipArray {
			if tok.IsWord("OF") {
				skipArray = false
			}
			continue
		}
		switch {
		case tok.IsWord("ARRAY"):
			skipArray = true
		case tok.IsWord("TEMPORARY"), tok.IsWord("WITHEVENTS"), tok.IsWord("INDATASET"):
			continue
		case tok.Kind == cal.TokIdent || tok.Kind == cal.TokQuotedIdent:
			return tok.IdentName()
		case tok.Kind == cal.TokNumber:
			continue
		default:
			continue
		}
	}
	return bt
}
