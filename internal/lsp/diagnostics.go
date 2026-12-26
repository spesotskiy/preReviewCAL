package lsp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"prereviewcal/internal/config"
	"prereviewcal/internal/rules"
	"prereviewcal/internal/syntax"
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
	key := CanonicalURI(p.TextDocument.URI)
	s.analysisMu.Lock()
	s.scheduler.cancelURI(key)
	snap := s.documents.Open(p.TextDocument.URI, p.TextDocument.LanguageID, p.TextDocument.Version, p.TextDocument.Text)
	delete(s.analysis, key)
	s.analysisMu.Unlock()
	// Open runs synchronously: initial diagnostics are immediate and ordered
	// before any subsequent notification is processed.
	s.dropIncrementalCache(key)
	s.scheduler.runImmediate(key, func(ctx context.Context, gen uint64) {
		s.runTier1(ctx, key, snap, gen)
	})
	s.onWorkspaceOverlayChanged(key, snap, false)
	if s.navStatus != nil {
		s.navStatus.OnDidOpen(snap)
	}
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
	enc := s.PositionEncoding()
	key := CanonicalURI(p.TextDocument.URI)
	s.analysisMu.Lock()
	snap, err := s.documents.Change(p.TextDocument.URI, p.TextDocument.Version, p.ContentChanges, enc)
	if err != nil {
		s.analysisMu.Unlock()
		return err
	}
	// Cancel any pending debounce timer and any in-flight Tier-1 run for this
	// URI; the cached analysis belongs to the previous version.
	s.scheduler.cancelURI(key)
	delete(s.analysis, key)
	s.analysisMu.Unlock()
	s.scheduler.schedule(key, func(ctx context.Context, gen uint64) {
		s.runTier1(ctx, key, snap, gen)
	})
	s.onWorkspaceOverlayChanged(key, snap, false)
	if s.navStatus != nil {
		s.navStatus.OnDidChange(snap)
	}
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
	key := CanonicalURI(p.TextDocument.URI)
	s.analysisMu.Lock()
	s.scheduler.cancelURI(key)
	snap, ok := s.documents.Save(p.TextDocument.URI, p.Text)
	if !ok {
		s.analysisMu.Unlock()
		s.log.Debug("lsp didSave for unknown document ignored", "uri", p.TextDocument.URI)
		return nil
	}
	delete(s.analysis, key)
	s.analysisMu.Unlock()
	// Save runs synchronously so diagnostics reflect the saved buffer at once.
	s.scheduler.runImmediate(key, func(ctx context.Context, gen uint64) {
		s.runTier1(ctx, key, snap, gen)
	})
	s.onWorkspaceOverlayChanged(key, snap, true)
	if s.finsql != nil {
		s.finsql.OnDidSave(snap)
	}
	if s.navStatus != nil {
		s.navStatus.OnDidChange(snap)
	}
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
	key := CanonicalURI(uri)
	s.analysisMu.Lock()
	s.scheduler.cancelURI(key)
	s.tier2Scheduler.cancelURI(key)
	if snap, ok := s.documents.Get(uri); ok {
		uri = snap.URI
	}
	s.documents.Close(p.TextDocument.URI)
	delete(s.analysis, key)
	s.dropSemanticCache(key)
	// Publishing under analysisMu guarantees a cancelled in-flight run cannot
	// publish stale diagnostics after the close notification.
	s.publishDiagnosticsNow(uri, nil, []LSPDiagnostic{})
	s.analysisMu.Unlock()
	s.dropIncrementalCache(key)
	s.onWorkspaceOverlayClosed(key)
	if s.navStatus != nil {
		s.navStatus.OnDidClose(key)
	}
	return nil
}

// ResolveConfig loads the effective configuration for docPath, applying any
// initializationOptions.showFormatDiagnostics override from initialize. Each
// document is resolved against its own (longest matching) workspace folder so
// one root's config never leaks into another folder.
func (s *Server) ResolveConfig(docPath string) (LoadedConfig, error) {
	s.mu.Lock()
	loader := s.configLoader
	root := s.workspaceRoot
	override := s.initShowFormat
	fixScope := s.initFixScope
	formatGroupThreshold := s.initFormatGroupThreshold
	s.mu.Unlock()
	if loader == nil {
		loader = LoadConfigFile
	}
	if docPath != "" {
		root = s.workspaceFolderForPath(docPath)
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
	if fixScope != nil {
		loaded.LSP.FixScope = *fixScope
	}
	if formatGroupThreshold != nil {
		v := *formatGroupThreshold
		loaded.LSP.FormatGroupThreshold = &v
	}
	return loaded, nil
}

func (s *Server) resolveLoadedConfigForPath(docPath string) LoadedConfig {
	loaded, err := s.ResolveConfig(docPath)
	if err != nil {
		s.log.Debug("lsp config load failed, using defaults", "path", docPath, "err", err)
		return LoadedConfig{Config: config.Default(), LSP: config.DefaultLSP()}
	}
	if loaded.Config == nil {
		loaded.Config = config.Default()
	}
	return loaded
}

func (s *Server) resolveLoadedConfig(snap DocumentSnapshot) LoadedConfig {
	return s.resolveLoadedConfigForPath(snap.Path)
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

// documentAnalysis is the Tier-1 result for one immutable snapshot.
type documentAnalysis struct {
	raw        []rules.Diagnostic
	lsp        []LSPDiagnostic
	cfg        *config.Config
	showFormat bool
}

// analyzeSnapshot runs Tier-1 (ScopeUnit + ScopeObject rules) in ModeAnalyze
// on snap. The effective config disables workspace-scoped rules (Tier-2, E8.1)
// and, unless showFormatDiagnostics is enabled, formatting rules.
func (s *Server) analyzeSnapshot(snap DocumentSnapshot, loaded LoadedConfig, enc PositionEncoding) documentAnalysis {
	cfg := loaded.Config
	if cfg == nil {
		cfg = config.Default()
	}
	showFormat := loaded.LSP.ShowFormatDiagnostics
	matchPath := MatchPathForFile(snap.Path, loaded.ConfigDir)
	effective := EffectiveConfig(cfg, matchPath)
	// LSP already publishes incremental SYNTAX diagnostics from the lossless
	// CST (incSyntaxDiagnostics below), so disable CAL085 in LSP analysis to
	// avoid duplicate syntax diagnostics.
	effective.SetRuleEnabled(config.RuleSyntaxErrors, false)
	// WITH and implicit Rec can depend on another open table. Run CAL013 in Tier-2
	// for these documents so a schema edit refreshes the fix without duplicates.
	if effective.IsRuleEnabled(config.RuleTempPrefix) && s.workspaceStoreForPath(snap.Path) != nil && rules.TempPrefixMayNeedWorkspace(snap.Text) {
		effective.SetRuleEnabled(config.RuleTempPrefix, false)
	}
	if !showFormat {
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
	entry := incCacheFor(s, CanonicalURI(snap.URI))
	entry.mu.Lock()
	defer entry.mu.Unlock()

	res, err := rules.ProcessWithOptions(
		[]byte(snap.Text),
		effective,
		nil,
		rules.ProcessOptions{
			Mode:         rules.ModeAnalyze,
			FilePath:     matchPath,
			AnalyzeCache: entry.rules,
		},
	)
	fastInfo := entry.rules.LastFastPathInfo()
	// Instant syntax diagnostics from the lossless CST (E10.1): published even
	// when objectfile.Parse cannot parse an incomplete buffer during typing.
	syntaxDiags := incSyntaxDiagnostics(entry, snap, enc, fastInfo)
	if err != nil {
		s.log.Debug("lsp analysis skipped for unparseable document", "uri", snap.URI, "err", err)
		return documentAnalysis{
			raw:        []rules.Diagnostic{},
			lsp:        syntaxDiags,
			cfg:        effective,
			showFormat: showFormat,
		}
	}
	raw := res.Diagnostics
	if raw == nil {
		raw = []rules.Diagnostic{}
	}
	ruleDiags := ConvertDiagnostics(snap.Text, raw, effective, enc, showFormat)
	return documentAnalysis{
		raw:        raw,
		lsp:        combineLSPDiagnostics(syntaxDiags, ruleDiags),
		cfg:        effective,
		showFormat: showFormat,
	}
}

func syntaxDiagnosticsForSnapshot(snap DocumentSnapshot, enc PositionEncoding) []LSPDiagnostic {
	tree := syntax.Parse([]byte(snap.Text))
	if tree == nil || len(tree.Diagnostics) == 0 {
		return []LSPDiagnostic{}
	}
	conv := snap.Converter(enc)
	textLen := len(snap.Text)
	out := make([]LSPDiagnostic, 0, len(tree.Diagnostics))
	for _, d := range tree.Diagnostics {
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
		code := d.Code
		if code == "" {
			code = syntax.DiagCodeSyntax
		}
		out = append(out, LSPDiagnostic{
			Range: Range{
				Start: conv.OffsetToPosition(start),
				End:   conv.OffsetToPosition(end),
			},
			Severity: DiagnosticSeverityError,
			Code:     code,
			Source:   "prereviewcal",
			Message:  d.Message,
		})
	}
	return out
}

// publishDiagnosticsNow sends textDocument/publishDiagnostics. diags is always
// encoded as a JSON array, never null. A nil version omits the version member.
// The caller is responsible for any ordering guarantees (for example holding
// analysisMu).
func (s *Server) publishDiagnosticsNow(uri string, version *int, diags []LSPDiagnostic) {
	if diags == nil {
		diags = []LSPDiagnostic{}
	}
	if err := s.Notify("textDocument/publishDiagnostics", PublishDiagnosticsParams{
		URI:         uri,
		Version:     version,
		Diagnostics: diags,
	}); err != nil {
		s.log.Error("lsp publish diagnostics failed", "uri", uri, "err", err)
	}
}

// computeDiagnostics is kept for callers that only need LSP diagnostics for a
// snapshot. Tier-1 analysis uses analyzeSnapshot directly so raw diagnostics
// with Fixes stay available for code actions.
func (s *Server) computeDiagnostics(snap DocumentSnapshot, loaded LoadedConfig, enc PositionEncoding) []LSPDiagnostic {
	return s.analyzeSnapshot(snap, loaded, enc).lsp
}

// ConvertDiagnostics maps rules diagnostics to LSP diagnostics for text in
// the negotiated encoding. Formatting diagnostics are omitted unless
// showFormatDiagnostics is true; cleanup rules such as CAL035 stay visible.
// Workspace-scoped diagnostics are filtered defensively: Tier-1 never emits
// them; Tier-2 merging uses the internal workspace-aware converter.
func ConvertDiagnostics(text string, diags []rules.Diagnostic, cfg *config.Config, enc PositionEncoding, showFormatDiagnostics bool) []LSPDiagnostic {
	return convertDiagnosticsWithOptions(text, diags, cfg, enc, showFormatDiagnostics, false)
}

// convertDiagnosticsWithOptions converts raw diagnostics; includeWorkspace
// controls whether ScopeWorkspace rules are kept (true for Tier-2 results).
func convertDiagnosticsWithOptions(text string, diags []rules.Diagnostic, cfg *config.Config, enc PositionEncoding, showFormatDiagnostics bool, includeWorkspace bool) []LSPDiagnostic {
	if cfg == nil {
		cfg = config.Default()
	}
	conv := NewConverter(text, enc)
	idx := conv.idx
	out := make([]LSPDiagnostic, 0, len(diags))
	for _, d := range diags {
		lspDiag, ok := convertDiagnostic(d, cfg, conv, idx, len(text), showFormatDiagnostics, includeWorkspace)
		if !ok {
			continue
		}
		out = append(out, lspDiag)
	}
	return out
}

func convertDiagnostic(d rules.Diagnostic, cfg *config.Config, conv *Converter, idx *textpos.LineIndex, textLen int, showFormatDiagnostics bool, includeWorkspace bool) (LSPDiagnostic, bool) {
	if cfg == nil {
		cfg = config.Default()
	}
	lang := cfg.LanguageValue()
	meta, known := config.LookupRuleMeta(d.Rule)
	if known {
		if !includeWorkspace && meta.Scope == config.ScopeWorkspace {
			return LSPDiagnostic{}, false
		}
		if meta.Category == config.CategoryFormat && !showFormatDiagnostics {
			return LSPDiagnostic{}, false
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
	return LSPDiagnostic{
		Range:    diagnosticRange(d, conv, idx, textLen),
		Severity: mapDiagnosticSeverity(cfg.RuleSeverity(d.Rule, string(d.Severity))),
		Code:     d.Rule,
		Source:   "prereviewcal",
		Message:  msg,
		Tags:     tags,
	}, true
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
