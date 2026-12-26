package lsp

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"time"

	"prereviewcal/internal/config"
	"prereviewcal/internal/rules"
)

// DefaultTier1Debounce is the default debounce delay for didChange Tier-1
// analysis. didOpen and didSave always run Tier-1 immediately.
const DefaultTier1Debounce = 75 * time.Millisecond

type activeRun struct {
	gen    uint64
	cancel context.CancelFunc
}

// diagnosticScheduler debounces didChange notifications per URI, cancels
// obsolete in-flight Tier-1 runs, and tracks goroutines for clean shutdown.
type diagnosticScheduler struct {
	mu         sync.Mutex
	debounce   time.Duration
	timers     map[string]*time.Timer
	active     map[string]activeRun
	seq        map[string]uint64
	wg         sync.WaitGroup
	closed     bool
	baseCtx    context.Context
	baseCancel context.CancelFunc
}

func newDiagnosticScheduler(debounce time.Duration) *diagnosticScheduler {
	ctx, cancel := context.WithCancel(context.Background())
	return &diagnosticScheduler{
		debounce:   debounce,
		timers:     make(map[string]*time.Timer),
		active:     make(map[string]activeRun),
		seq:        make(map[string]uint64),
		baseCtx:    ctx,
		baseCancel: cancel,
	}
}

func (s *diagnosticScheduler) setDebounce(d time.Duration) {
	if d < 0 {
		d = 0
	}
	s.mu.Lock()
	s.debounce = d
	s.mu.Unlock()
}

// cancelLocked stops a pending timer, cancels an in-flight run and advances
// the per-URI generation so any already-fired callback becomes stale.
func (s *diagnosticScheduler) cancelLocked(uri string) {
	if t := s.timers[uri]; t != nil {
		t.Stop()
		delete(s.timers, uri)
	}
	if a, ok := s.active[uri]; ok {
		a.cancel()
		delete(s.active, uri)
	}
	s.seq[uri]++
}

func (s *diagnosticScheduler) cancelURI(uri string) {
	s.mu.Lock()
	s.cancelLocked(uri)
	s.mu.Unlock()
}

// schedule resets the debounce timer for uri and runs fn on the latest
// generation after the debounce delay. A zero debounce starts immediately.
func (s *diagnosticScheduler) schedule(uri string, run func(ctx context.Context, gen uint64)) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.cancelLocked(uri)
	gen := s.seq[uri]
	delay := s.debounce
	if delay <= 0 {
		ctx, cancel := context.WithCancel(s.baseCtx)
		s.active[uri] = activeRun{gen: gen, cancel: cancel}
		s.wg.Add(1)
		s.mu.Unlock()
		go func() {
			defer s.wg.Done()
			defer s.finish(uri, gen, cancel)
			run(ctx, gen)
		}()
		return
	}
	timer := time.AfterFunc(delay, func() {
		s.fire(uri, gen, run)
	})
	s.timers[uri] = timer
	s.mu.Unlock()
}

func (s *diagnosticScheduler) fire(uri string, gen uint64, run func(ctx context.Context, gen uint64)) {
	s.mu.Lock()
	if s.closed || s.seq[uri] != gen {
		s.mu.Unlock()
		return
	}
	delete(s.timers, uri)
	ctx, cancel := context.WithCancel(s.baseCtx)
	s.active[uri] = activeRun{gen: gen, cancel: cancel}
	s.wg.Add(1)
	s.mu.Unlock()
	go func() {
		defer s.wg.Done()
		defer s.finish(uri, gen, cancel)
		run(ctx, gen)
	}()
}

// runImmediate cancels any pending/in-flight run for uri and runs fn
// synchronously on a fresh generation.
func (s *diagnosticScheduler) runImmediate(uri string, run func(ctx context.Context, gen uint64)) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.cancelLocked(uri)
	gen := s.seq[uri]
	ctx, cancel := context.WithCancel(s.baseCtx)
	s.active[uri] = activeRun{gen: gen, cancel: cancel}
	s.mu.Unlock()
	defer s.finish(uri, gen, cancel)
	run(ctx, gen)
}

func (s *diagnosticScheduler) finish(uri string, gen uint64, cancel context.CancelFunc) {
	cancel()
	s.mu.Lock()
	if a, ok := s.active[uri]; ok && a.gen == gen {
		delete(s.active, uri)
	}
	s.mu.Unlock()
}

func (s *diagnosticScheduler) isCurrent(uri string, gen uint64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.closed && s.seq[uri] == gen
}

func (s *diagnosticScheduler) stop() {
	s.mu.Lock()
	if !s.closed {
		s.closed = true
		for uri, t := range s.timers {
			t.Stop()
			delete(s.timers, uri)
		}
		for uri, a := range s.active {
			a.cancel()
			delete(s.active, uri)
		}
		s.baseCancel()
	}
	s.mu.Unlock()
	s.wg.Wait()
}

// SetDebounce configures the didChange Tier-1 debounce delay. Zero means
// immediate. Negative values are clamped to zero.
func (s *Server) SetDebounce(d time.Duration) {
	s.scheduler.setDebounce(d)
}

// SetAnalyzerHook installs an optional hook invoked before Tier-1 analysis.
// It is primarily used by deterministic scheduler tests (barriers/counters);
// production code leaves it nil.
func (s *Server) SetAnalyzerHook(fn func(context.Context, DocumentSnapshot) error) {
	s.mu.Lock()
	s.analyzeHook = fn
	s.mu.Unlock()
}

func (s *Server) analyzerHook() func(context.Context, DocumentSnapshot) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.analyzeHook
}

// SetOnTier1Complete installs an optional callback invoked after a valid
// Tier-1 result has been committed and published for a snapshot. It is the
// integration point for scheduling Tier-2 (workspace) analysis in E8.1.
func (s *Server) SetOnTier1Complete(fn func(DocumentSnapshot)) {
	s.mu.Lock()
	s.onTier1Complete = fn
	s.mu.Unlock()
}

func (s *Server) tier1CompleteHook() func(DocumentSnapshot) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.onTier1Complete
}

// analysisState caches the latest analysis results for one document version.
// tier1Raw keeps structured Fixes for textDocument/codeAction.
type analysisState struct {
	version    int
	tier1Raw   []rules.Diagnostic
	tier1LSP   []LSPDiagnostic
	tier2Raw   []rules.Diagnostic
	tier2LSP   []LSPDiagnostic
	cfg        *config.Config
	showFormat bool
	tier1Done  bool
}

func combineLSPDiagnostics(groups ...[]LSPDiagnostic) []LSPDiagnostic {
	total := 0
	for _, g := range groups {
		total += len(g)
	}
	out := make([]LSPDiagnostic, 0, total)
	for _, g := range groups {
		out = append(out, g...)
	}
	return out
}

func (s *Server) finsqlDiagnosticsFor(uri string) []LSPDiagnostic {
	if s.finsql == nil {
		return nil
	}
	return s.finsql.DiagnosticsForURI(uri)
}

// publishFinsqlDiagnostics merges finsql compilation diagnostics with any
// cached Tier-1 / Tier-2 prereviewcal diagnostics and publishes the union.
func (s *Server) publishFinsqlDiagnostics(uri string, finDiags []LSPDiagnostic) {
	key := CanonicalURI(uri)
	s.analysisMu.Lock()
	defer s.analysisMu.Unlock()
	var version *int
	pubURI := uri
	if cur, ok := s.documents.Get(uri); ok {
		v := cur.Version
		version = &v
		pubURI = cur.URI
	}
	var tier1, tier2 []LSPDiagnostic
	if st := s.analysis[key]; st != nil && (version == nil || st.version == *version) {
		tier1, tier2 = st.tier1LSP, st.tier2LSP
	}
	s.publishDiagnosticsNow(pubURI, version, combineLSPDiagnostics(tier1, tier2, finDiags))
}

func (s *Server) runTier1(ctx context.Context, key string, snap DocumentSnapshot, gen uint64) {
	if ctx.Err() != nil {
		return
	}
	var progress *Progress
	if s.WorkDoneProgressSupported() {
		token := fmt.Sprintf("prereviewcal/tier1/%s@%d#%d", snap.URI, snap.Version, gen)
		title := "PreReviewCAL: analyzing document"
		if snap.Path != "" {
			title = "PreReviewCAL: analyzing " + filepath.Base(snap.Path)
		}
		progress = s.BeginProgress(token, title, "")
		pct := 50
		progress.Report("Running Tier-1 analysis", &pct)
		defer progress.End("")
	}
	if hook := s.analyzerHook(); hook != nil {
		if err := hook(ctx, snap); err != nil {
			if ctx.Err() != nil || errors.Is(err, context.Canceled) {
				return
			}
			s.log.Debug("lsp analyzer hook failed", "uri", snap.URI, "err", err)
			return
		}
	}
	if ctx.Err() != nil {
		return
	}
	loaded := s.resolveLoadedConfig(snap)
	enc := s.PositionEncoding()
	analysis := s.analyzeSnapshot(snap, loaded, enc)
	if ctx.Err() != nil {
		return
	}
	s.commitTier1(ctx, key, snap, gen, analysis)
}

func (s *Server) commitTier1(ctx context.Context, key string, snap DocumentSnapshot, gen uint64, analysis documentAnalysis) {
	s.analysisMu.Lock()
	if ctx.Err() != nil || !s.scheduler.isCurrent(key, gen) {
		s.analysisMu.Unlock()
		return
	}
	cur, ok := s.documents.Get(snap.URI)
	if !ok || cur.Version != snap.Version || cur.Text != snap.Text {
		s.analysisMu.Unlock()
		return
	}
	st := s.analysis[key]
	if st == nil || st.version != snap.Version {
		st = &analysisState{version: snap.Version}
		s.analysis[key] = st
	}
	st.version = snap.Version
	st.tier1Raw = analysis.raw
	st.tier1LSP = analysis.lsp
	st.cfg = analysis.cfg
	st.showFormat = analysis.showFormat
	st.tier1Done = true
	version := snap.Version
	s.publishDiagnosticsNow(cur.URI, &version, combineLSPDiagnostics(st.tier1LSP, st.tier2LSP, s.finsqlDiagnosticsFor(cur.URI)))
	s.analysisMu.Unlock()
	if hook := s.tier1CompleteHook(); hook != nil {
		hook(snap)
	}
}

// SetTier2Result stores a workspace-scoped Tier-2 result and merges it with
// Tier-1 diagnostics. Results whose version does not match the currently open
// document are dropped silently. If Tier-1 has not completed yet for the
// matching version, the Tier-2 result is kept pending and merged when Tier-1
// commits.
func (s *Server) SetTier2Result(uri string, version int, raw []rules.Diagnostic, cfg *config.Config, showFormat bool) {
	s.setTier2Result(context.Background(), 0, uri, version, raw, cfg, showFormat)
}

func (s *Server) setTier2Result(ctx context.Context, gen uint64, uri string, version int, raw []rules.Diagnostic, cfg *config.Config, showFormat bool) {
	key := CanonicalURI(uri)
	enc := s.PositionEncoding()
	s.analysisMu.Lock()
	defer s.analysisMu.Unlock()
	// Reloading settings invalidates results even when the text version is unchanged.
	if ctx.Err() != nil || (gen != 0 && !s.tier2Scheduler.isCurrent(key, gen)) {
		return
	}
	snap, ok := s.documents.Get(uri)
	if !ok || snap.Version != version {
		return
	}
	if cfg == nil {
		cfg = config.Default()
	}
	tier2LSP := convertDiagnosticsWithOptions(snap.Text, raw, cfg, enc, showFormat, true)
	st := s.analysis[key]
	if st == nil || st.version != version {
		st = &analysisState{version: version}
		s.analysis[key] = st
	}
	prevEmpty := len(st.tier2LSP) == 0
	copiedRaw := make([]rules.Diagnostic, len(raw))
	copy(copiedRaw, raw)
	st.tier2Raw = copiedRaw
	st.tier2LSP = tier2LSP
	if st.cfg == nil {
		st.cfg = cfg
	}
	if !st.tier1Done || (prevEmpty && len(tier2LSP) == 0) {
		return
	}
	v := snap.Version
	s.publishDiagnosticsNow(snap.URI, &v, combineLSPDiagnostics(st.tier1LSP, st.tier2LSP, s.finsqlDiagnosticsFor(snap.URI)))
}

// cachedAnalysisFor returns the combined Tier-1 + Tier-2 raw diagnostics and
// effective config when the cache matches the exact snapshot version.
func (s *Server) cachedAnalysisFor(snap DocumentSnapshot) (raw []rules.Diagnostic, cfg *config.Config, showFormat bool, ok bool) {
	key := CanonicalURI(snap.URI)
	s.analysisMu.Lock()
	defer s.analysisMu.Unlock()
	st := s.analysis[key]
	if st == nil || st.version != snap.Version || !st.tier1Done {
		return nil, nil, false, false
	}
	raw = make([]rules.Diagnostic, 0, len(st.tier1Raw)+len(st.tier2Raw))
	raw = append(raw, st.tier1Raw...)
	raw = append(raw, st.tier2Raw...)
	return raw, st.cfg, st.showFormat, true
}

// cachedCodeActionAnalysisFor returns the cached combined raw diagnostics,
// effective config, showFormat flag and published Tier-1 LSP diagnostics for
// snap when the cache matches the exact snapshot version.
func (s *Server) cachedCodeActionAnalysisFor(snap DocumentSnapshot) (raw []rules.Diagnostic, cfg *config.Config, showFormat bool, tier1LSP []LSPDiagnostic, ok bool) {
	key := CanonicalURI(snap.URI)
	s.analysisMu.Lock()
	defer s.analysisMu.Unlock()
	st := s.analysis[key]
	if st == nil || st.version != snap.Version || !st.tier1Done {
		return nil, nil, false, nil, false
	}
	raw = make([]rules.Diagnostic, 0, len(st.tier1Raw)+len(st.tier2Raw))
	raw = append(raw, st.tier1Raw...)
	raw = append(raw, st.tier2Raw...)
	tier1LSP = make([]LSPDiagnostic, len(st.tier1LSP))
	copy(tier1LSP, st.tier1LSP)
	return raw, st.cfg, st.showFormat, tier1LSP, true
}
