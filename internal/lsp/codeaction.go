package lsp

import (
	"context"
	"encoding/json"
	"strings"

	"prereviewcal/internal/config"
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
		raw, cfg, showFormat, ok := s.codeActionAnalysis(snap, enc)
		if !ok {
			continue
		}
		actions := buildCodeActions(snap, p, raw, cfg, showFormat, enc)
		wantQuick := onlyAllowsKind(p.Context.Only, CodeActionKindQuickFix)
		wantExtract := onlyAllowsKind(p.Context.Only, CodeActionKindRefactorExtract)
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
		if cur.Version != snap.Version || cur.Text != snap.Text {
			continue
		}
		return actions, nil
	}
	return []CodeAction{}, nil
}

// codeActionAnalysis returns raw diagnostics and effective config for snap. It
// uses the per-version cache when available, otherwise runs a synchronous
// ModeAnalyze pass. ok is false when the snapshot became stale while computing.
func (s *Server) codeActionAnalysis(snap DocumentSnapshot, enc PositionEncoding) (raw []rules.Diagnostic, cfg *config.Config, showFormat bool, ok bool) {
	if raw, cfg, showFormat, ok := s.cachedAnalysisFor(snap); ok {
		return raw, cfg, showFormat, true
	}
	loaded := s.resolveLoadedConfig(snap)
	analysis := s.analyzeSnapshot(snap, loaded, enc)
	cur, exists := s.documents.Get(snap.URI)
	if !exists || cur.Version != snap.Version || cur.Text != snap.Text {
		return nil, nil, false, false
	}
	return analysis.raw, analysis.cfg, analysis.showFormat, true
}

func buildCodeActions(snap DocumentSnapshot, p CodeActionParams, raw []rules.Diagnostic, cfg *config.Config, showFormat bool, enc PositionEncoding) []CodeAction {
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
		for _, d := range raw {
			if len(d.Fixes) == 0 {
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
					IsPreferred: len(d.Fixes) == 1,
					Edit: &WorkspaceEdit{
						Changes: map[string][]TextEdit{snap.URI: edits},
					},
				})
			}
		}
	}

	if wantFixAll {
		edits := rules.CollectFixAllEdits(textLen, raw)
		if len(edits) > 0 {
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
			actions = append(actions, CodeAction{
				Title: fixAllTitle,
				Kind:  CodeActionKindSourceFixAllPreReviewCAL,
				Edit: &WorkspaceEdit{
					Changes: map[string][]TextEdit{snap.URI: lspEdits},
				},
			})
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
