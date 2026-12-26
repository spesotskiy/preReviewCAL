package rules

import (
	"bytes"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/objectfile"
)

// This file provides permanent, reproducible baseline benchmarks for the
// full rule pipeline (Wave 0 / A2 part 1 in
// docs/ARCHITECTURE_ACTION_PLAN.md). They complement the scale benchmarks in
// scale_bench_test.go (which must not be duplicated here) so later waves —
// the declarative pass table, the shared unitBodyCache, the unified LSP
// cache — can be measured against a fixed baseline:
//
//	BenchmarkPipelineCodeunit400Fix
//	BenchmarkPipelineCodeunit400Analyze
//	BenchmarkPipelineIncrementalSingleProc
//	BenchmarkPipelineWithoutFormatAndParens (All / NoFormat / NoFormatAndParens
//	  for both ModeFix and ModeAnalyze)
//
// Scope note: TestPipelineBenchFixturesDeterministic asserts cold-analysis
// behaviour for the Page fixture (CAL074 on an empty OnAction). It
// deliberately does not assert incremental-vs-cold parity for Page
// OnAction edits: that parity is the subject of the separate Wave 0
// CAL074 fix (T1), and asserting it here would couple this bench file to
// that known bug.

const pipelineBenchCodeunitProcs = 400

// pipelineBenchPage builds a deterministic Page object with numActions
// actions, each carrying an executable OnAction trigger (BEGIN EXIT; END;).
// It models the Page side of the pipeline benchmarks.
func buildPipelineBenchPage(numActions int) []byte {
	var sb strings.Builder
	scaleWriteln(&sb, "OBJECT Page 50993 Pipeline Bench Page")
	scaleWriteln(&sb, "{")
	scaleWriteln(&sb, "  OBJECT-PROPERTIES")
	scaleWriteln(&sb, "  {")
	scaleWriteln(&sb, "    Date=21.11.26;")
	scaleWriteln(&sb, "    Time=12:00:00;")
	scaleWriteln(&sb, "    Modified=Yes;")
	scaleWriteln(&sb, "    Version List=PIPELINE;")
	scaleWriteln(&sb, "  }")
	scaleWriteln(&sb, "  PROPERTIES")
	scaleWriteln(&sb, "  {")
	scaleWriteln(&sb, "    SourceTable=Table18;")
	scaleWriteln(&sb, "    PageType=Card;")
	scaleWriteln(&sb, "    ActionList=ACTIONS")
	scaleWriteln(&sb, "    {")
	for i := 1; i <= numActions; i++ {
		scaleWriteln(&sb, fmt.Sprintf("      { %d;0;Action;Name=Act%d;CaptionML=ENU=Act %d;OnAction=BEGIN EXIT; END; }", i, i, i))
	}
	scaleWriteln(&sb, "    }")
	scaleWriteln(&sb, "  }")
	scaleWriteln(&sb, "  CODE")
	scaleWriteln(&sb, "  {")
	scaleWriteln(&sb, "    BEGIN")
	scaleWriteln(&sb, "    END.")
	scaleWriteln(&sb, "  }")
	scaleWriteln(&sb, "}")
	return []byte(sb.String())
}

// pipelineBenchConfig returns a fresh default config with the CategoryFormat
// rules (CAL030-CAL034) and, when disableParens is set, the parens rules
// (CAL020/CAL021) disabled. This reproduces the All / NoFormat /
// NoFormatAndParens split used to attribute pipeline cost to formatting and
// to the parens passes (see docs/ARCHITECTURE_REVIEW.md).
func pipelineBenchConfig(disableFormat, disableParens bool) *config.Config {
	cfg := config.Default()
	if disableFormat {
		for _, rule := range []string{
			config.RuleIndentation,           // CAL030
			config.RuleBeginPlacement,        // CAL031
			config.RuleSpacing,               // CAL032
			config.RuleKeywordCasing,         // CAL033
			config.RuleBlankLinesAndSemicols, // CAL034
		} {
			cfg.SetRuleEnabled(rule, false)
		}
	}
	if disableParens {
		cfg.SetRuleEnabled(config.RuleCallParens, false)      // CAL020
		cfg.SetRuleEnabled(config.RuleRedundantParens, false) // CAL021
	}
	return cfg
}

func BenchmarkPipelineCodeunit400Fix(b *testing.B) {
	cfg := config.Default()
	ws := scaleWorkspace(b)
	data := buildLargeCodeunit(pipelineBenchCodeunitProcs, nil)
	b.Logf("codeunit N=%d: %d bytes", pipelineBenchCodeunitProcs, len(data))
	diags := 0
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		res, err := ProcessWithOptions(data, cfg, ws, ProcessOptions{Mode: ModeFix})
		if err != nil {
			b.Fatal(err)
		}
		if !res.Changed {
			b.Fatal("ModeFix on the dirty 400-procedure fixture must report Changed=true")
		}
		diags = len(res.Diagnostics)
	}
	b.ReportMetric(float64(diags), "diags/op")
}

func BenchmarkPipelineCodeunit400Analyze(b *testing.B) {
	cfg := config.Default()
	ws := scaleWorkspace(b)
	data := buildLargeCodeunit(pipelineBenchCodeunitProcs, nil)
	b.Logf("codeunit N=%d: %d bytes", pipelineBenchCodeunitProcs, len(data))
	diags := 0
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		// Cold analysis: no AnalyzeCache, so every iteration is a full
		// ModeAnalyze pass over a freshly parsed object.
		res, err := ProcessWithOptions(data, cfg, ws, ProcessOptions{Mode: ModeAnalyze})
		if err != nil {
			b.Fatal(err)
		}
		if res.Changed || !bytes.Equal(res.Output, data) {
			b.Fatal("ModeAnalyze must keep the immutable input")
		}
		diags = len(res.Diagnostics)
	}
	b.ReportMetric(float64(diags), "diags/op")
}

func BenchmarkPipelineIncrementalSingleProc(b *testing.B) {
	cfg := config.Default()
	ws := scaleWorkspace(b)
	base := string(buildLargeCodeunit(pipelineBenchCodeunitProcs, nil))
	// One-line edit inside a single procedure (Process200), toggling the
	// same statement back and forth between base and edited.
	edited := mutateProc(base, "Process200", "usedglobal:=1;;", "usedglobal:=7;;")
	if edited == base {
		b.Fatal("test setup: edited fixture is identical to base")
	}

	cache := NewAnalyzeCache()
	// Warm the cache with base (one full analysis) before timing.
	warm, err := ProcessWithOptions([]byte(base), cfg, ws, ProcessOptions{
		Mode: ModeAnalyze, AnalyzeCache: cache,
	})
	if err != nil {
		b.Fatal(err)
	}
	if len(warm.Diagnostics) == 0 {
		b.Fatal("warm analysis of the 400-procedure fixture produced no diagnostics")
	}

	diags := 0
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		src := edited
		if i%2 == 1 {
			src = base
		}
		res, err := ProcessWithOptions([]byte(src), cfg, ws, ProcessOptions{
			Mode: ModeAnalyze, AnalyzeCache: cache,
		})
		if err != nil {
			b.Fatal(err)
		}
		if info := cache.LastFastPathInfo(); !info.Used {
			b.Fatalf("iteration %d: single-procedure edit did not take the incremental fast path: %+v", i, info)
		}
		diags = len(res.Diagnostics)
	}
	b.ReportMetric(float64(diags), "diags/op")
}

func BenchmarkPipelineWithoutFormatAndParens(b *testing.B) {
	ws := scaleWorkspace(b)
	data := buildLargeCodeunit(pipelineBenchCodeunitProcs, nil)
	b.Logf("codeunit N=%d: %d bytes", pipelineBenchCodeunitProcs, len(data))

	variants := []struct {
		name          string
		disableFormat bool
		disableParens bool
	}{
		{"All", false, false},
		{"NoFormat", true, false},
		{"NoFormatAndParens", true, true},
	}
	modes := []struct {
		name string
		mode ProcessMode
	}{
		{"Fix", ModeFix},
		{"Analyze", ModeAnalyze},
	}

	for _, m := range modes {
		for _, v := range variants {
			b.Run(m.name+"/"+v.name, func(b *testing.B) {
				cfg := pipelineBenchConfig(v.disableFormat, v.disableParens)
				diags := 0
				b.ReportAllocs()
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					res, err := ProcessWithOptions(data, cfg, ws, ProcessOptions{Mode: m.mode})
					if err != nil {
						b.Fatal(err)
					}
					if m.mode == ModeAnalyze && res.Changed {
						b.Fatal("ModeAnalyze must report Changed=false")
					}
					diags = len(res.Diagnostics)
				}
				b.ReportMetric(float64(diags), "diags/op")
			})
		}
	}
}

// TestPipelineBenchFixturesDeterministic is the correctness gate for the
// pipeline bench fixtures: the 400-procedure Codeunit must parse, must be
// non-empty, and must deterministically produce a non-zero diagnostic set in
// both ModeFix and ModeAnalyze; the incremental single-procedure scenario
// must take the fast path and match cold ModeAnalyze exactly; the Page
// fixture must be cold-analyzed deterministically (handled OnAction actions
// produce no CAL074, one emptied OnAction produces exactly one CAL074).
func TestPipelineBenchFixturesDeterministic(t *testing.T) {
	cfg := config.Default()
	ws := scaleWorkspace(t)

	data := buildLargeCodeunit(pipelineBenchCodeunitProcs, nil)
	if len(data) == 0 {
		t.Fatal("Codeunit 400 fixture is empty")
	}
	if !strings.Contains(string(data), "procedure Process400@400") {
		t.Fatal("Codeunit 400 fixture does not contain Process400")
	}
	if _, err := objectfile.Parse(data); err != nil {
		t.Fatalf("Codeunit 400 fixture does not parse: %v", err)
	}

	// ModeFix: deterministic, non-zero diagnostics across two runs.
	fix1, err := ProcessWithOptions(data, cfg, ws, ProcessOptions{Mode: ModeFix})
	if err != nil {
		t.Fatalf("ModeFix 400: %v", err)
	}
	if !fix1.Changed {
		t.Fatalf("ModeFix 400 reported Changed=false, diagnostics=%v", scaleRuleIDs(fix1))
	}
	if len(fix1.Diagnostics) == 0 {
		t.Fatal("ModeFix 400 produced no diagnostics")
	}
	requireScaleRules(t, fix1,
		config.RuleUnusedLocalVar,        // CAL001
		config.RuleLocalTextConst,        // CAL004
		config.RuleRedundantParens,       // CAL021
		config.RuleKeywordCasing,         // CAL033
		config.RuleNoWith,                // CAL005
		config.RuleBlankLinesAndSemicols, // CAL034
	)
	fix2, err := ProcessWithOptions(data, cfg, ws, ProcessOptions{Mode: ModeFix})
	if err != nil {
		t.Fatalf("ModeFix 400 (second run): %v", err)
	}
	if len(fix2.Diagnostics) != len(fix1.Diagnostics) || !bytes.Equal(fix1.Output, fix2.Output) {
		t.Fatalf("ModeFix 400 is not deterministic: diag counts %d vs %d, output equal=%v",
			len(fix1.Diagnostics), len(fix2.Diagnostics), bytes.Equal(fix1.Output, fix2.Output))
	}

	// ModeAnalyze (cold): deterministic, non-zero diagnostics, immutable.
	an1, err := ProcessWithOptions(data, cfg, ws, ProcessOptions{Mode: ModeAnalyze})
	if err != nil {
		t.Fatalf("ModeAnalyze 400: %v", err)
	}
	if an1.Changed || !bytes.Equal(an1.Output, data) {
		t.Fatal("ModeAnalyze 400 must keep the immutable input")
	}
	if len(an1.Diagnostics) == 0 {
		t.Fatal("ModeAnalyze 400 produced no diagnostics")
	}
	requireScaleRules(t, an1,
		config.RuleUnusedLocalVar,        // CAL001
		config.RuleLocalTextConst,        // CAL004
		config.RuleRedundantParens,       // CAL021
		config.RuleKeywordCasing,         // CAL033
		config.RuleNoWith,                // CAL005
		config.RuleBlankLinesAndSemicols, // CAL034
	)
	an2, err := ProcessWithOptions(data, cfg, ws, ProcessOptions{Mode: ModeAnalyze})
	if err != nil {
		t.Fatalf("ModeAnalyze 400 (second run): %v", err)
	}
	if !reflect.DeepEqual(an2.Diagnostics, an1.Diagnostics) {
		t.Fatalf("ModeAnalyze 400 is not deterministic: %s", firstDiagDiff(an2.Diagnostics, an1.Diagnostics))
	}

	// Incremental single-procedure scenario: warm base, toggle one line in
	// Process200 to edited and back. Each toggle must take the fast path
	// and must exactly match cold ModeAnalyze of the same input.
	base := string(data)
	edited := mutateProc(base, "Process200", "usedglobal:=1;;", "usedglobal:=7;;")
	if edited == base {
		t.Fatal("test setup: edited fixture is identical to base")
	}
	cache := NewAnalyzeCache()
	requireAnalyzeParity(t, "pipeline warm base", base, cfg, ws, cache, 0)

	gotEdited := analyzeCached(t, edited, cfg, ws, cache, 0)
	if info := cache.LastFastPathInfo(); !info.Used {
		t.Fatalf("edited single-procedure input did not use the fast path: %+v", info)
	}
	if len(gotEdited.Diagnostics) == 0 {
		t.Fatal("incremental edited analysis produced no diagnostics")
	}
	wantEdited := analyzeCold(t, edited, cfg, ws)
	if !reflect.DeepEqual(gotEdited.Diagnostics, wantEdited.Diagnostics) {
		t.Fatalf("incremental edited diagnostics differ from cold ModeAnalyze: %s",
			firstDiagDiff(gotEdited.Diagnostics, wantEdited.Diagnostics))
	}

	gotBase := analyzeCached(t, base, cfg, ws, cache, 0)
	if info := cache.LastFastPathInfo(); !info.Used {
		t.Fatalf("toggling back to base did not use the fast path: %+v", info)
	}
	if !reflect.DeepEqual(gotBase.Diagnostics, an1.Diagnostics) {
		t.Fatalf("incremental base diagnostics differ from cold ModeAnalyze: %s",
			firstDiagDiff(gotBase.Diagnostics, an1.Diagnostics))
	}

	// Page fixture (cold analysis only — see the scope note at the top of
	// this file): handled OnAction actions produce no CAL074; emptying the
	// first OnAction produces exactly one CAL074.
	page := string(buildPipelineBenchPage(4))
	pageRes, err := ProcessWithOptions([]byte(page), cfg, ws, ProcessOptions{Mode: ModeAnalyze})
	if err != nil {
		t.Fatalf("ModeAnalyze Page fixture: %v", err)
	}
	if n := countScaleRule(pageRes, config.RuleEmptyAction); n != 0 {
		t.Fatalf("handled Page actions must produce 0 CAL074 diagnostics, got %d: %+v", n, pageRes.Diagnostics)
	}
	emptyPage := strings.Replace(page, "OnAction=BEGIN EXIT; END;", "OnAction=BEGIN END;", 1)
	if emptyPage == page {
		t.Fatal("test setup: Page fixture OnAction fragment not found")
	}
	emptyRes, err := ProcessWithOptions([]byte(emptyPage), cfg, ws, ProcessOptions{Mode: ModeAnalyze})
	if err != nil {
		t.Fatalf("ModeAnalyze empty-OnAction Page fixture: %v", err)
	}
	if n := countScaleRule(emptyRes, config.RuleEmptyAction); n != 1 {
		t.Fatalf("one empty OnAction must produce exactly 1 CAL074 diagnostic, got %d: %+v", n, emptyRes.Diagnostics)
	}
}
