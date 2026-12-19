package lsp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"prereviewcal/internal/config"
	"prereviewcal/internal/rules"
	"prereviewcal/internal/textpos"
)

// registerDocumentSync wires the default textDocument document sync handlers.
func (s *Server) registerDocumentSync() {
	s.HandleNotification("textDocument/didOpen", s.handleDidOpen)
	s.HandleNotification("textDocument/didChange", s.handleDidChange)
	s.HandleNotification("textDocument/didSave", s.handleDidSave)
	s.HandleNotification("textDocument/didClose", s.handleDidClose)
}

func (s *Server) handleDidOpen(_ context.Context, params json.RawMessage) error {
	var p DidOpenTextDocumentParams
	if err := json.Unmarshal(params, &p); err != nil {
		return fmt.Errorf("invalid didOpen params: %w", err)
	}
	if p.TextDocument.URI == "" {
		return fmt.Errorf("didOpen: missing textDocument.uri")
	}
	snap := s.documents.Open(p.TextDocument.URI, p.TextDocument.LanguageID, p.TextDocument.Version, p.TextDocument.Text)
	s.publishDiagnostics(snap)
	return nil
}

func (s *Server) handleDidChange(_ context.Context, params json.RawMessage) error {
	var p DidChangeTextDocumentParams
	if err := json.Unmarshal(params, &p); err != nil {
		return fmt.Errorf("invalid didChange params: %w", err)
	}
	if p.TextDocument.URI == "" {
		return fmt.Errorf("didChange: missing textDocument.uri")
	}
	snap, err := s.documents.Change(p.TextDocument.URI, p.TextDocument.Version, p.ContentChanges, s.PositionEncoding())
	if err != nil {
		return err
	}
	s.publishDiagnostics(snap)
	return nil
}

func (s *Server) handleDidSave(_ context.Context, params json.RawMessage) error {
	var p DidSaveTextDocumentParams
	if err := json.Unmarshal(params, &p); err != nil {
		return fmt.Errorf("invalid didSave params: %w", err)
	}
	if p.TextDocument.URI == "" {
		return fmt.Errorf("didSave: missing textDocument.uri")
	}
	snap, ok := s.documents.Save(p.TextDocument.URI, p.Text)
	if !ok {
		s.log.Debug("lsp didSave for unknown document ignored", "uri", p.TextDocument.URI)
		return nil
	}
	s.publishDiagnostics(snap)
	return nil
}

func (s *Server) handleDidClose(_ context.Context, params json.RawMessage) error {
	var p DidCloseTextDocumentParams
	if err := json.Unmarshal(params, &p); err != nil {
		return fmt.Errorf("invalid didClose params: %w", err)
	}
	if p.TextDocument.URI == "" {
		return fmt.Errorf("didClose: missing textDocument.uri")
	}
	uri := p.TextDocument.URI
	if snap, ok := s.documents.Get(uri); ok {
		uri = snap.URI
	}
	s.documents.Close(p.TextDocument.URI)
	if err := s.Notify("textDocument/publishDiagnostics", PublishDiagnosticsParams{
		URI:         uri,
		Diagnostics: []LSPDiagnostic{},
	}); err != nil {
		s.log.Error("lsp publish diagnostics failed", "uri", uri, "err", err)
	}
	return nil
}

// ResolveConfig loads the effective configuration for docPath, applying any
// initializationOptions.showFormatDiagnostics override from initialize.
func (s *Server) ResolveConfig(docPath string) (LoadedConfig, error) {
	s.mu.Lock()
	loader := s.configLoader
	root := s.workspaceRoot
	override := s.initShowFormat
	s.mu.Unlock()
	if loader == nil {
		loader = LoadConfigFile
	}
	loaded, err := loader(root, docPath)
	if err != nil {
		return LoadedConfig{}, err
	}
	if loaded.Config == nil {
		loaded.Config = config.Default()
	}
	if override != nil {
		loaded.LSP.ShowFormatDiagnostics = *override
	}
	return loaded, nil
}

// EffectiveConfig returns a per-file analysis view of cfg: rules whose
// excludePattern matches matchPath are disabled, and in the pre-E8.1 LSP
// baseline every ScopeWorkspace rule is disabled as well. The receiver is
// never mutated.
func EffectiveConfig(cfg *config.Config, matchPath string) *config.Config {
	if cfg == nil {
		cfg = config.Default()
	}
	base := cfg.ForFile(matchPath)
	out := *base
	out.Rules = make(map[string]config.RuleConfig, len(base.Rules))
	for code, rc := range base.Rules {
		out.Rules[code] = rc
	}
	for _, meta := range config.AllRuleMeta() {
		if meta.Scope != config.ScopeWorkspace {
			continue
		}
		rc, ok := out.Rules[meta.ID]
		if !ok {
			continue
		}
		disabled := false
		rc.Enabled = &disabled
		out.Rules[meta.ID] = rc
	}
	return &out
}

func (s *Server) publishDiagnostics(snap DocumentSnapshot) {
	loaded, err := s.ResolveConfig(snap.Path)
	if err != nil {
		s.log.Debug("lsp config load failed, using defaults", "uri", snap.URI, "err", err)
		loaded = LoadedConfig{Config: config.Default(), LSP: config.DefaultLSP()}
	}
	enc := s.PositionEncoding()
	diags := s.computeDiagnostics(snap, loaded, enc)
	version := snap.Version
	if err := s.Notify("textDocument/publishDiagnostics", PublishDiagnosticsParams{
		URI:         snap.URI,
		Version:     &version,
		Diagnostics: diags,
	}); err != nil {
		s.log.Error("lsp publish diagnostics failed", "uri", snap.URI, "err", err)
	}
}

func (s *Server) computeDiagnostics(snap DocumentSnapshot, loaded LoadedConfig, enc PositionEncoding) []LSPDiagnostic {
	cfg := loaded.Config
	if cfg == nil {
		cfg = config.Default()
	}
	matchPath := MatchPathForFile(snap.Path, loaded.ConfigDir)
	effective := EffectiveConfig(cfg, matchPath)
	if !loaded.LSP.ShowFormatDiagnostics {
		for _, meta := range config.AllRuleMeta() {
			if meta.Category != config.CategoryFormat {
				continue
			}
			rc, ok := effective.Rules[meta.ID]
			if !ok {
				continue
			}
			disabled := false
			rc.Enabled = &disabled
			effective.Rules[meta.ID] = rc
		}
	}
	res, err := rules.ProcessWithOptions(
		[]byte(snap.Text),
		effective,
		nil,
		rules.ProcessOptions{Mode: rules.ModeAnalyze, FilePath: matchPath},
	)
	if err != nil {
		s.log.Debug("lsp analysis skipped for unparseable document", "uri", snap.URI, "err", err)
		return []LSPDiagnostic{}
	}
	return ConvertDiagnostics(snap.Text, res.Diagnostics, effective, enc, loaded.LSP.ShowFormatDiagnostics)
}

// ConvertDiagnostics maps rules diagnostics to LSP diagnostics for text in
// the negotiated encoding. Formatting diagnostics are omitted unless
// showFormatDiagnostics is true; cleanup rules such as CAL035 stay visible.
func ConvertDiagnostics(text string, diags []rules.Diagnostic, cfg *config.Config, enc PositionEncoding, showFormatDiagnostics bool) []LSPDiagnostic {
	if cfg == nil {
		cfg = config.Default()
	}
	conv := NewConverter(text, enc)
	idx := conv.idx
	out := make([]LSPDiagnostic, 0, len(diags))
	lang := cfg.LanguageValue()
	for _, d := range diags {
		meta, known := config.LookupRuleMeta(d.Rule)
		if known {
			if meta.Scope == config.ScopeWorkspace {
				continue
			}
			if meta.Category == config.CategoryFormat && !showFormatDiagnostics {
				continue
			}
		}
		msg := d.ProblemMessage(lang)
		if msg == "" {
			msg = d.LocalizedMessage(lang)
		}
		var tags []int
		if known && meta.Unnecessary {
			tags = []int{DiagnosticTagUnnecessary}
		}
		out = append(out, LSPDiagnostic{
			Range:    diagnosticRange(d, conv, idx, len(text)),
			Severity: mapDiagnosticSeverity(cfg.RuleSeverity(d.Rule, string(d.Severity))),
			Code:     d.Rule,
			Source:   "prereviewcal",
			Message:  msg,
			Tags:     tags,
		})
	}
	return out
}

func diagnosticRange(d rules.Diagnostic, conv *Converter, idx *textpos.LineIndex, textLen int) Range {
	if d.HasRange() {
		start, end := d.Start, d.End
		if start < 0 {
			start = 0
		}
		if start > textLen {
			start = textLen
		}
		if end < start {
			end = start
		}
		if end > textLen {
			end = textLen
		}
		return Range{
			Start: conv.OffsetToPosition(start),
			End:   conv.OffsetToPosition(end),
		}
	}
	line := d.Line - 1
	if line < 0 {
		line = 0
	}
	last := idx.LineCount() - 1
	if line > last {
		line = last
	}
	start := idx.LineStart(line)
	end := idx.LineEnd(line)
	return Range{
		Start: conv.OffsetToPosition(start),
		End:   conv.OffsetToPosition(end),
	}
}

func mapDiagnosticSeverity(sev string) int {
	switch strings.ToLower(strings.TrimSpace(sev)) {
	case config.RuleSeverityError:
		return DiagnosticSeverityError
	case config.RuleSeverityWarning:
		return DiagnosticSeverityWarning
	case config.RuleSeverityInfo:
		return DiagnosticSeverityInformation
	default:
		return DiagnosticSeverityWarning
	}
}
