package lsp

import (
	"context"
	"encoding/json"
	"strings"

	"prereviewcal/internal/config"
	"prereviewcal/internal/objectfile"
	"prereviewcal/internal/rules"
)

const fixAllTitle = "Fix all auto-fixable PreReviewCAL issues"

func (s *Server) handleCodeAction(ctx context.Context, params json.RawMessage) (any, error) {
	var p CodeActionParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, &ResponseError{Code: CodeInvalidParams, Message: "invalid codeAction params: " + err.Error()}
	}
	if p.TextDocument.URI == "" {
		return []CodeAction{}, nil
	}
	wantQuick := onlyAllowsKind(p.Context.Only, CodeActionKindQuickFix)
	wantExtract := onlyAllowsKind(p.Context.Only, CodeActionKindRefactorExtract)
	wantFixAll := onlyAllowsKind(p.Context.Only, CodeActionKindSourceFixAllPreReviewCAL)
	wantCompile := onlyAllowsKind(p.Context.Only, CodeActionKindFinsqlCompile)
	onlyFixAll := wantFixAll && !wantQuick && !wantExtract && !wantCompile
	// Retry a bounded number of times if the document changes while a
	// synchronous fallback analysis is running: stale-version edits must never
	// be returned for a newer buffer.
	for attempt := 0; attempt < 3; attempt++ {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		snap, ok := s.documents.Get(p.TextDocument.URI)
		if !ok {
			return []CodeAction{}, nil
		}
		enc := s.PositionEncoding()
		var diffFixAllDiags []rules.Diagnostic
		hasDiffFixAll := false
		if wantFixAll {
			loaded := s.resolveLoadedConfig(snap)
			hasDiffFixAll = loaded.LSP.EffectiveFixScope() == config.LSPFixScopeDiff
			if hasDiffFixAll {
				diffFixAllDiags = s.fixAllDiffDiagnostics(snap, loaded)
			}
		}
		if onlyFixAll && hasDiffFixAll {
			actions := make([]CodeAction, 0, 1)
			if action, ok := fixAllAction(snap, diffFixAllDiags, enc); ok {
				actions = append(actions, action)
			}
			cur, exists := s.documents.Get(snap.URI)
			if !exists {
				return []CodeAction{}, nil
			}
			if !cur.sameRevision(snap) {
				continue
			}
			return actions, nil
		}
		raw, cfg, showFormat, tier1LSP, ok := s.codeActionAnalysis(snap, enc)
		if !ok {
			continue
		}
		var loaded LoadedConfig
		if wantQuick && showFormat {
			loaded = s.resolveLoadedConfig(snap)
		}
		actions := buildCodeActions(ctx, snap, p, raw, cfg, showFormat, enc, tier1LSP, loaded, diffFixAllDiags, hasDiffFixAll)
		if wantQuick || wantExtract {
			if doc, docOK := s.semanticForURI(snap.URI); docOK && doc != nil && doc.Version == snap.Version {
				if wantQuick {
					for _, a := range csideAssignIDActions(doc, p.Range, cfg) {
						if onlyAllowsKind(p.Context.Only, a.Kind) {
							actions = append(actions, a)
						}
					}
				}
				for _, a := range csideDeclareAndExtractActions(doc, p.Range, cfg) {
					if onlyAllowsKind(p.Context.Only, a.Kind) {
						actions = append(actions, a)
					}
				}
			}
		}
		cur, ok := s.documents.Get(snap.URI)
		if !ok {
			return []CodeAction{}, nil
		}
		if !cur.sameRevision(snap) {
			continue
		}
		return actions, nil
	}
	return []CodeAction{}, nil
}

// Keep Fix All separate from the full-document diagnostics used by Quick Fix.
func (s *Server) fixAllDiffDiagnostics(snap DocumentSnapshot, loaded LoadedConfig) []rules.Diagnostic {
	if !snap.hasComparableChanges() {
		return nil
	}
	matchPath := MatchPathForFile(snap.Path, loaded.ConfigDir)
	fixCfg, wsIdx := s.fixAllDiffConfig(snap.Path, loaded, matchPath)
	res, err := rules.ProcessDiffWithOptions(
		[]byte(snap.savedText),
		[]byte(snap.Text),
		fixCfg,
		wsIdx,
		rules.ProcessOptions{Mode: rules.ModeAnalyze, FilePath: matchPath, RequireBaseline: true},
	)
	if err != nil {
		s.log.Debug("lsp diff fixAll analysis skipped for unparseable document", "uri", snap.URI, "err", err)
		return nil
	}
	return res.Diagnostics
}

// fixAllDiffConfig builds the effective per-file config for diff-scoped
// fixAll without mutating the loaded configuration. Formatting rules are
// disabled unless showFormatDiagnostics is enabled, and workspace-scoped rules
// are disabled when no workspace index is available (matching EffectiveConfig).
func (s *Server) fixAllDiffConfig(docPath string, loaded LoadedConfig, matchPath string) (*config.Config, *objectfile.WorkspaceIndex) {
	base := loaded.Config
	if base == nil {
		base = config.Default()
	}
	perFile := base.ForFile(matchPath)
	out := *perFile
	out.Rules = make(map[string]config.RuleConfig, len(perFile.Rules))
	for code, rc := range perFile.Rules {
		out.Rules[code] = rc
	}
	disable := func(code string) {
		if _, ok := out.Rules[code]; ok {
			out.SetRuleEnabled(code, false)
		}
	}
	var wsIdx *objectfile.WorkspaceIndex
	if st := s.workspaceStoreForPath(docPath); st != nil {
		if wsSnap := st.Snapshot(); wsSnap != nil {
			wsIdx = wsSnap.WorkspaceIndex()
		}
	}
	if wsIdx == nil {
		for _, meta := range config.AllRuleMeta() {
			if meta.Scope == config.ScopeWorkspace {
				disable(meta.ID)
			}
		}
	}
	if !loaded.LSP.ShowFormatDiagnostics {
		for _, meta := range config.AllRuleMeta() {
			if meta.Category == config.CategoryFormat {
				disable(meta.ID)
			}
		}
	}
	return &out, wsIdx
}

func fixAllAction(snap DocumentSnapshot, diags []rules.Diagnostic, enc PositionEncoding) (CodeAction, bool) {
	edits := rules.CollectFixAllEdits(len(snap.Text), diags)
	if len(edits) == 0 {
		return CodeAction{}, false
	}
	conv := snap.Converter(enc)
	lspEdits := make([]TextEdit, 0, len(edits))
	for _, ed := range edits {
		lspEdits = append(lspEdits, TextEdit{
			Range: Range{
				Start: conv.OffsetToPosition(ed.Start),
				End:   conv.OffsetToPosition(ed.End),
			},
			NewText: ed.NewText,
		})
	}
	return CodeAction{
		Title: fixAllTitle,
		Kind:  CodeActionKindSourceFixAllPreReviewCAL,
		Edit: &WorkspaceEdit{
			Changes: map[string][]TextEdit{snap.URI: lspEdits},
		},
	}, true
}

// codeActionAnalysis returns raw diagnostics, effective config and published
// Tier-1 LSP diagnostics for snap. It uses the per-version cache when available,
// otherwise runs a synchronous ModeAnalyze pass. ok is false when the snapshot
// became stale while computing.
func (s *Server) codeActionAnalysis(snap DocumentSnapshot, enc PositionEncoding) (raw []rules.Diagnostic, cfg *config.Config, showFormat bool, tier1LSP []LSPDiagnostic, ok bool) {
	if raw, cfg, showFormat, tier1LSP, ok := s.cachedCodeActionAnalysisFor(snap); ok {
		return raw, cfg, showFormat, tier1LSP, true
	}
	loaded := s.resolveLoadedConfig(snap)
	analysis := s.analyzeSnapshot(snap, loaded, enc)
	cur, exists := s.documents.Get(snap.URI)
	if !exists || cur.Version != snap.Version || cur.Text != snap.Text {
		return nil, nil, false, nil, false
	}
	return analysis.raw, analysis.cfg, analysis.showFormat, analysis.lsp, true
}

func buildCodeActions(ctx context.Context, snap DocumentSnapshot, p CodeActionParams, raw []rules.Diagnostic, cfg *config.Config, showFormat bool, enc PositionEncoding, tier1LSP []LSPDiagnostic, loaded LoadedConfig, diffFixAllDiags []rules.Diagnostic, hasDiffFixAll bool) []CodeAction {
	actions := make([]CodeAction, 0)
	wantQuickFix := onlyAllowsKind(p.Context.Only, CodeActionKindQuickFix)
	wantFixAll := onlyAllowsKind(p.Context.Only, CodeActionKindSourceFixAllPreReviewCAL)
	wantCompile := onlyAllowsKind(p.Context.Only, CodeActionKindFinsqlCompile)
	if !wantQuickFix && !wantFixAll && !wantCompile {
		return actions
	}
	if cfg == nil {
		cfg = config.Default()
	}
	conv := snap.Converter(enc)
	idx := snap.LineIndex()
	textLen := len(snap.Text)

	if wantQuickFix {
		var contextRules map[string]bool
		if len(p.Context.Diagnostics) > 0 {
			contextRules = prereviewcalContextRules(p.Context.Diagnostics)
		}
		for _, d := range raw {
			if len(d.Fixes) == 0 {
				continue
			}
			if contextRules != nil && !contextRules[strings.ToUpper(strings.TrimSpace(d.Rule))] {
				continue
			}
			dRange := diagnosticRange(d, conv, idx, textLen)
			if !rangesOverlap(dRange, p.Range) {
				continue
			}
			lspDiag, ok := convertDiagnostic(d, cfg, conv, idx, textLen, showFormat, true)
			if !ok {
				continue
			}
			for _, fix := range d.Fixes {
				edits := make([]TextEdit, 0, len(fix.Edits))
				valid := true
				for _, ed := range fix.Edits {
					if ed.Start < 0 || ed.End < ed.Start || ed.Start > textLen || ed.End > textLen {
						valid = false
						break
					}
					edits = append(edits, TextEdit{
						Range: Range{
							Start: conv.OffsetToPosition(ed.Start),
							End:   conv.OffsetToPosition(ed.End),
						},
						NewText: ed.NewText,
					})
				}
				if !valid {
					continue
				}
				actions = append(actions, CodeAction{
					Title:       fix.Title,
					Kind:        CodeActionKindQuickFix,
					Diagnostics: []LSPDiagnostic{lspDiag},
					IsPreferred: !fix.ManualOnly && len(d.Fixes) == 1,
					Edit: &WorkspaceEdit{
						Changes: map[string][]TextEdit{snap.URI: edits},
					},
				})
			}
		}
		if showFormat {
			actions = append(actions, formatQuickFixActions(ctx, snap, p, raw, tier1LSP, cfg, loaded, showFormat, enc)...)
		}
	}

	if wantFixAll {
		fixAllDiags := raw
		if hasDiffFixAll {
			fixAllDiags = diffFixAllDiags
		}
		if action, ok := fixAllAction(snap, fixAllDiags, enc); ok {
			actions = append(actions, action)
		}
	}

	if wantCompile {
		if title, kind, cmd, ok := FinsqlCompileAction(snap, p.Range, enc); ok {
			cmdCopy := cmd
			actions = append(actions, CodeAction{
				Title:   title,
				Kind:    kind,
				Command: &cmdCopy,
			})
		}
	}
	return actions
}

// prereviewcalContextRules returns the upper-cased rule codes of the
// prereviewcal diagnostics in ctxDiags. Diagnostics from other sources, such as
// finsql, contribute nothing, so their ranges never admit rule Quick Fixes.
func prereviewcalContextRules(ctxDiags []LSPDiagnostic) map[string]bool {
	codes := make(map[string]bool, len(ctxDiags))
	for _, cd := range ctxDiags {
		if cd.Source != "" && cd.Source != "prereviewcal" {
			continue
		}
		code := strings.ToUpper(strings.TrimSpace(cd.Code))
		if code == "" {
			continue
		}
		codes[code] = true
	}
	return codes
}

// onlyAllowsKind reports whether requested kinds permit kind. An empty only
// list allows every kind. Entries match exact kinds or ancestor kinds (for
// example "source.fixAll" permits "source.fixAll.prereviewcal").
func onlyAllowsKind(only []string, kind string) bool {
	if len(only) == 0 {
		return true
	}
	for _, requested := range only {
		requested = strings.TrimSpace(requested)
		if requested == "" {
			continue
		}
		if kind == requested || strings.HasPrefix(kind, requested+".") {
			return true
		}
	}
	return false
}

func positionBefore(a, b Position) bool {
	if a.Line != b.Line {
		return a.Line < b.Line
	}
	return a.Character < b.Character
}

// rangesOverlap reports whether two LSP ranges intersect or touch. Touching is
// treated as overlap so a zero-width cursor at a diagnostic edge still matches.
func rangesOverlap(a, b Range) bool {
	if positionBefore(a.End, b.Start) {
		return false
	}
	if positionBefore(b.End, a.Start) {
		return false
	}
	return true
}
