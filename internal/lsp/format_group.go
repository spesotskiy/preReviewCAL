package lsp

import (
	"context"
	"sort"
	"strings"

	"prereviewcal/internal/config"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/rules"
	"prereviewcal/internal/textpos"
)

// maxFormatGroupRelatedInfo caps the number of child locations attached to a
// grouped format diagnostic. When more findings exist, one trailing entry
// reports how many were omitted.
const maxFormatGroupRelatedInfo = 50

type formatDiagEntry struct {
	raw        rules.Diagnostic
	lsp        LSPDiagnostic
	autoFormat bool
}

// convertDiagnosticsForURI converts raw rule diagnostics to LSP diagnostics
// for one document URI. Auto-fixable CategoryFormat diagnostics of a single
// rule are grouped into one summary diagnostic on the range of the first
// finding of that rule when showFormatDiagnostics is true,
// formatGroupThreshold > 0 and uri is non-empty, and at least
// formatGroupThreshold findings of that rule exist. All other diagnostics stay
// individual.
func convertDiagnosticsForURI(uri, text string, diags []rules.Diagnostic, cfg *config.Config, enc PositionEncoding, showFormatDiagnostics bool, formatGroupThreshold int, includeWorkspace bool) []LSPDiagnostic {
	if cfg == nil {
		cfg = config.Default()
	}
	conv := NewConverter(text, enc)
	idx := conv.idx
	lang := cfg.LanguageValue()

	entries := make([]formatDiagEntry, 0, len(diags))
	for _, d := range diags {
		lspDiag, ok := convertDiagnostic(d, cfg, conv, idx, len(text), showFormatDiagnostics, includeWorkspace)
		if !ok {
			continue
		}
		entries = append(entries, formatDiagEntry{
			raw:        d,
			lsp:        lspDiag,
			autoFormat: isAutoFixableFormatDiagnostic(d),
		})
	}

	grouping := showFormatDiagnostics && formatGroupThreshold > 0 && uri != ""
	if !grouping {
		out := make([]LSPDiagnostic, len(entries))
		for i := range entries {
			out[i] = entries[i].lsp
		}
		return out
	}

	byRule := make(map[string][]formatDiagEntry)
	for _, e := range entries {
		if !e.autoFormat {
			continue
		}
		byRule[e.raw.Rule] = append(byRule[e.raw.Rule], e)
	}

	summaryRules := make([]string, 0, len(byRule))
	for code, items := range byRule {
		if len(items) >= formatGroupThreshold {
			summaryRules = append(summaryRules, code)
		}
	}
	sort.Slice(summaryRules, func(i, j int) bool {
		oi, oj := ruleOrderIndex(summaryRules[i]), ruleOrderIndex(summaryRules[j])
		if oi != oj {
			return oi < oj
		}
		return summaryRules[i] < summaryRules[j]
	})

	grouped := make(map[string]bool, len(summaryRules))
	for _, code := range summaryRules {
		grouped[code] = true
	}

	out := make([]LSPDiagnostic, 0, len(entries))
	for _, e := range entries {
		if e.autoFormat && grouped[e.raw.Rule] {
			continue
		}
		out = append(out, e.lsp)
	}

	for _, code := range summaryRules {
		out = append(out, buildFormatGroupSummary(uri, code, byRule[code], cfg, lang))
	}
	return out
}

// ruleOrderIndex returns the canonical registry position of ruleCode, or
// len(config.AllRuleCodes) for unknown codes so they sort last.
func ruleOrderIndex(ruleCode string) int {
	code := strings.ToUpper(strings.TrimSpace(ruleCode))
	for i, c := range config.AllRuleCodes {
		if strings.EqualFold(c, code) {
			return i
		}
	}
	return len(config.AllRuleCodes)
}

// isAutoFixableFormatDiagnostic reports whether d is an auto-fixable
// CategoryFormat finding. ModeAnalyze normalizes Diagnostic.Fixed to false and
// strips Fixes, so the original fixability of format passes is recovered from
// SeverityInfo (non-fixable format warnings such as CAL030 line-too-long and
// CAL034 empty-CASE-kept are SeverityWarning).
func isAutoFixableFormatDiagnostic(d rules.Diagnostic) bool {
	meta, ok := config.LookupRuleMeta(d.Rule)
	if !ok || meta.Category != config.CategoryFormat {
		return false
	}
	if d.Fixed {
		return true
	}
	if d.Severity != rules.SeverityInfo {
		return false
	}
	switch d.MessageKey {
	case i18n.MsgCAL030FormattedGlobalVar,
		i18n.MsgCAL030FixedCodeIndent,
		i18n.MsgCAL030WrappedLines,
		i18n.MsgCAL031AdjustedBeginPlacement,
		i18n.MsgCAL031StatementAfterKeyword,
		i18n.MsgCAL031FormattedInList,
		i18n.MsgCAL031RemovedBeginEnd,
		i18n.MsgCAL032NormalizedSpacing,
		i18n.MsgCAL033UppercasedKeywords,
		i18n.MsgCAL033UppercasedHeaderKeyword,
		i18n.MsgCAL034CleanedSemicolonsBlanks,
		i18n.MsgCAL034RemovedEmptyCase,
		i18n.MsgCAL034RemovedEmptyCaseElse,
		i18n.MsgCAL034RemovedEmptyCaseBranch:
		return true
	}
	return false
}

func formatGroupMessage(lang, ruleCode string, count int) string {
	var key string
	switch ruleCode {
	case config.RuleIndentation:
		key = i18n.UILSPFormatGroupCAL030
	case config.RuleBeginPlacement:
		key = i18n.UILSPFormatGroupCAL031
	case config.RuleSpacing:
		key = i18n.UILSPFormatGroupCAL032
	case config.RuleKeywordCasing:
		key = i18n.UILSPFormatGroupCAL033
	case config.RuleBlankLinesAndSemicols:
		key = i18n.UILSPFormatGroupCAL034
	}
	if key != "" {
		return i18n.Format(lang, key, count)
	}
	return i18n.Format(lang, i18n.UILSPFormatGroupGeneric, ruleCode, count)
}

func rangeSortLess(a, b Range) bool {
	if a.Start.Line != b.Start.Line {
		return a.Start.Line < b.Start.Line
	}
	if a.Start.Character != b.Start.Character {
		return a.Start.Character < b.Start.Character
	}
	if a.End.Line != b.End.Line {
		return a.End.Line < b.End.Line
	}
	return a.End.Character < b.End.Character
}

// buildFormatGroupSummary anchors the summary on the first finding of ruleCode
// in document order, so it never lands on an unrelated line such as OBJECT.
func buildFormatGroupSummary(uri, ruleCode string, items []formatDiagEntry, cfg *config.Config, lang string) LSPDiagnostic {
	ordered := make([]formatDiagEntry, len(items))
	copy(ordered, items)
	sort.SliceStable(ordered, func(i, j int) bool {
		return rangeSortLess(ordered[i].lsp.Range, ordered[j].lsp.Range)
	})

	total := len(ordered)
	limit := total
	if limit > maxFormatGroupRelatedInfo {
		limit = maxFormatGroupRelatedInfo
	}
	related := make([]DiagnosticRelatedInformation, 0, limit+1)
	for _, item := range ordered[:limit] {
		related = append(related, DiagnosticRelatedInformation{
			Location: Location{URI: uri, Range: item.lsp.Range},
			Message:  item.lsp.Message,
		})
	}
	if total > maxFormatGroupRelatedInfo {
		last := ordered[len(ordered)-1]
		related = append(related, DiagnosticRelatedInformation{
			Location: Location{URI: uri, Range: last.lsp.Range},
			Message:  i18n.Format(lang, i18n.UILSPFormatGroupMore, total-maxFormatGroupRelatedInfo),
		})
	}

	firstRaw := items[0].raw
	return LSPDiagnostic{
		Range:              ordered[0].lsp.Range,
		Severity:           mapDiagnosticSeverity(cfg.RuleSeverity(ruleCode, string(firstRaw.Severity))),
		Code:               ruleCode,
		Source:             "prereviewcal",
		Message:            formatGroupMessage(lang, ruleCode, total),
		RelatedInformation: related,
	}
}

// singleFormatRuleConfig returns a per-file config with only ruleCode enabled.
// All other rules, including other CategoryFormat rules and cleanup rules, are
// disabled; ruleCode keeps its configured options. If ruleCode is disabled for
// matchPath, the returned config keeps it disabled.
func singleFormatRuleConfig(cfg *config.Config, matchPath, ruleCode string) *config.Config {
	if cfg == nil {
		cfg = config.Default()
	}
	code := strings.ToUpper(strings.TrimSpace(ruleCode))
	base := cfg.ForFile(matchPath)
	out := *base
	out.Rules = make(map[string]config.RuleConfig, len(base.Rules)+len(config.AllRuleCodes))
	for c, rc := range base.Rules {
		disabled := false
		rc.Enabled = &disabled
		out.Rules[c] = rc
	}
	for _, meta := range config.AllRuleMeta() {
		if _, ok := out.Rules[meta.ID]; ok {
			continue
		}
		disabled := false
		out.Rules[meta.ID] = config.RuleConfig{Enabled: &disabled}
	}
	if base.IsRuleEnabled(code) {
		rc := base.Rules[code]
		enabled := true
		rc.Enabled = &enabled
		out.Rules[code] = rc
	}
	return &out
}

func formattingTextEdits(oldText, newText string, conv *Converter) ([]TextEdit, bool) {
	fEdits, ok := formattingLineEdits(oldText, newText, nil, conv)
	if !ok {
		return nil, false
	}
	edits := make([]TextEdit, 0, len(fEdits))
	for _, e := range fEdits {
		edits = append(edits, TextEdit{Range: e.Range, NewText: e.NewText})
	}
	return edits, true
}

// isAutoFixableFormatLSPDiagnostic reports whether a published diagnostic is a
// grouped summary or a single auto-fixable CategoryFormat finding. For a single
// diagnostic the raw findings must contain an auto-fixable CategoryFormat
// finding with the same rule code and range, so a non-fixable warning such as
// CAL030 line-too-long never receives an automatic Quick Fix.
func isAutoFixableFormatLSPDiagnostic(d LSPDiagnostic, raw []rules.Diagnostic, conv *Converter, idx *textpos.LineIndex, textLen int) bool {
	code := strings.ToUpper(strings.TrimSpace(d.Code))
	meta, ok := config.LookupRuleMeta(code)
	if !ok || meta.Category != config.CategoryFormat {
		return false
	}
	if len(d.RelatedInformation) > 0 {
		return true
	}
	for _, rd := range raw {
		if !strings.EqualFold(rd.Rule, code) {
			continue
		}
		if !isAutoFixableFormatDiagnostic(rd) {
			continue
		}
		if diagnosticRange(rd, conv, idx, textLen) == d.Range {
			return true
		}
	}
	return false
}

// formatQuickFixActions builds diff-scoped and full-file Quick Fix actions for
// each selected auto-fixable format rule.
func formatQuickFixActions(ctx context.Context, snap DocumentSnapshot, p CodeActionParams, raw []rules.Diagnostic, tier1LSP []LSPDiagnostic, cfg *config.Config, loaded LoadedConfig, showFormat bool, enc PositionEncoding) []CodeAction {
	if !showFormat || len(tier1LSP) == 0 {
		return nil
	}
	if cfg == nil {
		cfg = config.Default()
	}
	conv := snap.Converter(enc)
	idx := snap.LineIndex()
	textLen := len(snap.Text)

	contextCodes := make(map[string]bool)
	if len(p.Context.Diagnostics) > 0 {
		for _, cd := range p.Context.Diagnostics {
			if cd.Source != "" && cd.Source != "prereviewcal" {
				continue
			}
			code := strings.ToUpper(strings.TrimSpace(cd.Code))
			meta, ok := config.LookupRuleMeta(code)
			if !ok || meta.Category != config.CategoryFormat {
				continue
			}
			contextCodes[code] = true
		}
		if len(contextCodes) == 0 {
			return nil
		}
	}

	selected := make(map[string]LSPDiagnostic)
	for _, d := range tier1LSP {
		code := strings.ToUpper(strings.TrimSpace(d.Code))
		if len(contextCodes) > 0 && !contextCodes[code] {
			continue
		}
		if !rangesOverlap(d.Range, p.Range) {
			continue
		}
		if !isAutoFixableFormatLSPDiagnostic(d, raw, conv, idx, textLen) {
			continue
		}
		if _, exists := selected[code]; !exists {
			selected[code] = d
		}
	}
	if len(selected) == 0 {
		return nil
	}

	codes := make([]string, 0, len(selected))
	for code := range selected {
		codes = append(codes, code)
	}
	sort.Slice(codes, func(i, j int) bool {
		oi, oj := ruleOrderIndex(codes[i]), ruleOrderIndex(codes[j])
		if oi != oj {
			return oi < oj
		}
		return codes[i] < codes[j]
	})

	lang := cfg.LanguageValue()
	matchPath := MatchPathForFile(snap.Path, loaded.ConfigDir)
	preferDiff := loaded.LSP.EffectiveFixScope() == config.LSPFixScopeDiff
	preferFile := loaded.LSP.EffectiveFixScope() == config.LSPFixScopeFile
	actions := make([]CodeAction, 0, len(codes)*2)

	for _, code := range codes {
		if ctx.Err() != nil {
			return actions
		}
		target := selected[code]
		ruleCfg := singleFormatRuleConfig(cfg, matchPath, code)
		if !ruleCfg.IsRuleEnabled(code) {
			continue
		}
		hasDiff := false
		if snap.hasComparableChanges() {
			if ctx.Err() != nil {
				return actions
			}
			res, err := rules.ProcessDiffWithOptions(
				[]byte(snap.savedText),
				[]byte(snap.Text),
				ruleCfg,
				nil,
				rules.ProcessOptions{Mode: rules.ModeFix, FilePath: matchPath, RequireBaseline: true},
			)
			if err == nil && res.Changed {
				if edits, ok := formattingTextEdits(snap.Text, string(res.Output), conv); ok && len(edits) > 0 {
					actions = append(actions, CodeAction{
						Title:       i18n.Format(lang, i18n.UILSPQuickFixRuleInDiff, code),
						Kind:        CodeActionKindQuickFix,
						Diagnostics: []LSPDiagnostic{target},
						IsPreferred: preferDiff,
						Edit:        &WorkspaceEdit{Changes: map[string][]TextEdit{snap.URI: edits}},
					})
					hasDiff = true
				}
			}
		}
		if ctx.Err() != nil {
			return actions
		}
		res, err := rules.ProcessWithOptions(
			[]byte(snap.Text),
			ruleCfg,
			nil,
			rules.ProcessOptions{Mode: rules.ModeFix, FilePath: matchPath},
		)
		if err == nil && res.Changed {
			if edits, ok := formattingTextEdits(snap.Text, string(res.Output), conv); ok && len(edits) > 0 {
				actions = append(actions, CodeAction{
					Title:       i18n.Format(lang, i18n.UILSPQuickFixRuleInFile, code),
					Kind:        CodeActionKindQuickFix,
					Diagnostics: []LSPDiagnostic{target},
					IsPreferred: !hasDiff || preferFile,
					Edit:        &WorkspaceEdit{Changes: map[string][]TextEdit{snap.URI: edits}},
				})
			}
		}
	}
	return actions
}
