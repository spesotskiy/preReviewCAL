package rules

import (
	"regexp"
	"strconv"
	"strings"
	"sync"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/objectfile"
)

// CAL070 (AL LC0017, check-only): direct assignment to a FlowField field
// (`CustomerL.Balance := 0;`, also +=, -=, *=, /=) without an explanatory
// comment. A meaningful comment on the same line (trailing) or on the line(s)
// directly above the assignment justifies the write; an empty comment or a
// pure change marker (cfg.Comments.Patterns(), e.g.
// "// LCG PSY NAV-12345 18.12.26 <<") does not. The rule reports
// SeverityWarning with Fixed=false on the field token (exact byte span via
// withSpan) and NEVER modifies file bytes.
//
// Reads of a FlowField, CALCFIELDS/SETRANGE/SETFILTER calls, writes to
// Normal fields and FlowFilter fields (FlowFilter stays CAL062 only),
// unresolvable receivers and unknown table schemas are never flagged.

// runFlowFieldAssignCheck scans all record bodies of obj for CAL070
// violations (convenience wrapper around checkFlowFieldAssignBody for
// testing via analyzeRecordBodies).
func runFlowFieldAssignCheck(obj *objectfile.ObjectFile, cfg *config.Config, ws *objectfile.WorkspaceIndex, fscope *diffscope.FileScope) []Diagnostic {
	if obj == nil {
		return nil
	}
	if fscope == nil {
		fscope = diffscope.FullFileScope()
	}
	return analyzeRecordBodies(obj, ws, fscope).check(func(u *recordBodyAnalysis) []Diagnostic {
		return checkFlowFieldAssignBody(u, cfg)
	})
}

// checkFlowFieldAssignBody scans one body for direct FlowField writes without
// an explanatory comment, compatible with recordBodyCache.check.
func checkFlowFieldAssignBody(u *recordBodyAnalysis, cfg *config.Config) []Diagnostic {
	if u == nil || u.obj == nil || u.scope == nil {
		return nil
	}
	obj, ws := u.obj, u.ws
	scope, osym := u.scope, u.scope.osym
	tokens := u.tokens

	// Justification context (comment maps, body lines, marker regexp) is needed
	// only for a FlowField write that passes the checks below, so it is built
	// lazily, once per body. commitJustified is shared with CAL056 unchanged.
	var (
		lineComments map[int][]int
		blockCover   map[int]int
		codeLine     map[int]bool
		lines        []string
		markerRE     *regexp.Regexp
		justifyReady bool
	)
	prepareJustification := func() {
		justifyReady = true
		lineComments, blockCover, codeLine = buildCommentMaps(tokens)
		// Body lines for commitJustified's upward walk. u.offset is the byte
		// offset of the body slice in obj.Raw, so slicing from there keeps the
		// token-relative line numbering (index 0 = body line 1). The slice ends
		// at the body end: the walk never looks past the write's own line.
		if u.offset >= 0 && u.offset <= len(obj.Raw) {
			lines = splitLinesKeepEOL(obj.Raw[u.offset:u.bodyEnd()])
		}
		markerRE = cal070MarkerRE(cfg)
	}

	// resolveField mirrors CAL062: the receiver before a '.' must resolve to
	// a Record, an unqualified reference needs a known WITH target or
	// implicit Rec and no shadowing local/param/global declaration.
	resolveField := func(fIdx int) (*objectfile.TableField, *objectfile.TableSchema, int, bool) {
		if fIdx < 0 || fIdx >= len(tokens) {
			return nil, nil, 0, false
		}
		ft := tokens[fIdx]
		if ft.Kind != cal.TokIdent && ft.Kind != cal.TokQuotedIdent {
			return nil, nil, 0, false
		}
		if ft.Kind == cal.TokIdent && cal.IsStatementKeyword(ft.Text) {
			return nil, nil, 0, false
		}
		tableID, ok := cal062ReferenceTable(tokens, fIdx, withContextAt(u.withContexts, fIdx), scope, osym)
		if !ok {
			return nil, nil, 0, false
		}
		schema := lookupTableSchema(obj, ws, tableID)
		if schema == nil {
			return nil, nil, 0, false
		}
		tf := schema.Field(ft.IdentName())
		if tf == nil {
			return nil, nil, 0, false
		}
		return tf, schema, tableID, true
	}

	var diags []Diagnostic
	for i := range tokens {
		// Direct and compound assignments only: Recv.Field := / += / -= /
		// *= / /= ... Reads (field token not immediately before an assign
		// operator), CALCFIELDS calls and SETRANGE/SETFILTER never match.
		if !cal052IsAssign(tokens[i].Kind) {
			continue
		}
		fIdx := cal.PrevCode(tokens, i-1)
		if fIdx == -1 {
			continue
		}
		tf, schema, tableID, ok := resolveField(fIdx)
		if !ok || !strings.EqualFold(tf.FieldClass, "FlowField") {
			continue
		}
		ft := tokens[fIdx]
		if u.changedLines != nil && !u.changedLines[ft.Line] {
			continue
		}
		if !justifyReady {
			prepareJustification()
		}
		if commitJustified(tokens, lineComments, blockCover, codeLine, lines, ft.Line, markerRE) {
			continue
		}
		tableName := schema.TableName
		if tableName == "" {
			tableName = "Table " + strconv.Itoa(tableID)
		}
		diags = append(diags, newDiag(config.RuleFlowFieldAssign, SeverityWarning,
			obj.LineOfOffset(u.offset+ft.Start), false,
			i18n.MsgCAL070FlowFieldAssign, tf.Name, tableName).
			withSpan(u.offset+ft.Start, u.offset+ft.End))
	}
	return diags
}

// cal070MarkerExtendedPattern additionally recognizes short LCG change
// markers that the configured/default pattern (which requires a four-digit
// year) misses, e.g. "// LCG PSY NAV-12345 18.12.26 <<" and
// "// LCG PSY NAV-12345 <<". Such a comment alone is never an explanation.
const cal070MarkerExtendedPattern = `^\s*//\s*LCG\s+[A-Za-z]{2,4}\s+(?:[A-Za-z]+-?\d+)(?:\s+\d{2}\.\d{2}\.\d{2,4})?(?:\s*(?:<<|>>).*)?$`

// cal070MarkerCache maps a marker pattern to its compiled regexp, so that the
// per-body lookups in checkFlowFieldAssignBody do not recompile it.
var cal070MarkerCache sync.Map // map[string]*regexp.Regexp

// cal070MarkerRE returns the configured change-marker pattern (falling back
// to the default when cfg or its pattern is unset: an empty regexp would
// match every comment and wrongly suppress all explanations), OR-ed with
// cal070MarkerExtendedPattern. Compiled regexps are cached per pattern and
// safe for concurrent use.
func cal070MarkerRE(cfg *config.Config) *regexp.Regexp {
	pattern := config.DefaultCodeMarkerPattern
	if cfg != nil && cfg.Comments.CodeMarkerPattern != "" {
		pattern = cfg.Comments.CodeMarkerPattern
	}
	if v, ok := cal070MarkerCache.Load(pattern); ok {
		return v.(*regexp.Regexp)
	}
	combined := "(?:" + pattern + ")|(?:" + cal070MarkerExtendedPattern + ")"
	markerRE, err := regexp.Compile(combined)
	if err != nil {
		markerRE, _ = regexp.Compile(pattern)
	}
	actual, _ := cal070MarkerCache.LoadOrStore(pattern, markerRE)
	return actual.(*regexp.Regexp)
}
