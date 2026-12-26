package rules

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/objectfile"
	"prereviewcal/internal/uniqueness"
)

func TestUnitBodyCacheTokenHits(t *testing.T) {
	cache := newUnitBodyCache(nil)
	body := "    BEGIN\r\n      x := 1;\r\n    END;\r\n"

	first := cache.tokensFor(body)
	if len(first) == 0 {
		t.Fatal("expected tokens for non-empty body")
	}
	if cache.misses != 1 || cache.hits != 0 {
		t.Fatalf("after first lookup: hits=%d misses=%d, want hits=0 misses=1", cache.hits, cache.misses)
	}
	second := cache.tokensFor(body)
	third := cache.tokensFor(body)
	if cache.misses != 1 || cache.hits != 2 {
		t.Fatalf("after repeated lookups: hits=%d misses=%d, want hits=2 misses=1", cache.hits, cache.misses)
	}
	if &first[0] != &second[0] || &first[0] != &third[0] {
		t.Fatal("repeated lookups for the same body must return the same cached token slice")
	}
	want := cal.Lex(body)
	if !reflect.DeepEqual(first, want) {
		t.Fatalf("cached tokens differ from cal.Lex:\n got: %#v\nwant: %#v", first, want)
	}
}

func TestUnitBodyCacheModeFixReparseReusesUnchangedUnitTokens(t *testing.T) {
	cfg := config.Default()
	ws := testWorkspace(t)
	fs := diffscope.FullFileScope()

	makeSrc := func(aStmt string) string {
		return withTestObject(`    PROCEDURE A@1();
    VAR
      x@1000 : Integer;
    BEGIN
      ` + aStmt + `
    END;
    PROCEDURE B@2();
    VAR
      y@1000 : Integer;
    BEGIN
      y := 1;
    END;
`)
	}
	src1 := makeSrc("x := 1;")
	src2 := makeSrc("EXIT;\n      x := 2;")

	obj1, err := objectfile.Parse([]byte(src1))
	if err != nil {
		t.Fatal(err)
	}
	cache := newUnitBodyCache(nil)
	bodies1 := analyzeRecordBodiesWithCache(obj1, ws, fs, cache)
	if len(bodies1) != 2 {
		t.Fatalf("first parse: got %d record bodies, want 2", len(bodies1))
	}
	aTokens1 := bodies1[0].tokens
	bTokens1 := bodies1[1].tokens
	if len(aTokens1) == 0 || len(bTokens1) == 0 {
		t.Fatal("expected non-empty tokens for both procedures")
	}
	bodyB := obj1.Raw[bodies1[1].offset:bodies1[1].endOffset]

	hitsBefore, missesBefore := cache.hits, cache.misses
	obj2, err := objectfile.Parse([]byte(src2))
	if err != nil {
		t.Fatal(err)
	}
	bodies2 := analyzeRecordBodiesWithCache(obj2, ws, fs, cache)
	if len(bodies2) != 2 {
		t.Fatalf("second parse: got %d record bodies, want 2", len(bodies2))
	}

	// The unchanged procedure B must reuse its bytes-keyed token slice even
	// though objectfile.Parse produced a brand-new ObjectFile.
	if cache.hits <= hitsBefore {
		t.Fatalf("reparse did not record cache hits: before=%d after=%d", hitsBefore, cache.hits)
	}
	if cache.misses <= missesBefore {
		t.Fatalf("reparse did not record cache misses: before=%d after=%d", missesBefore, cache.misses)
	}
	if &bodies2[1].tokens[0] != &bTokens1[0] {
		t.Fatal("unchanged procedure B did not reuse cached tokens after reparse")
	}
	if gotB := obj2.Raw[bodies2[1].offset:bodies2[1].endOffset]; gotB != bodyB {
		t.Fatalf("test setup: procedure B body changed across parses:\n%q\n%q", gotB, bodyB)
	}
	if &bodies2[0].tokens[0] == &aTokens1[0] {
		t.Fatal("modified procedure A reused stale tokens after reparse")
	}
	bodyA2 := obj2.Raw[bodies2[0].offset:bodies2[0].endOffset]
	if !strings.Contains(bodyA2, "x := 2;") || !strings.Contains(bodyA2, "EXIT;") {
		t.Fatalf("test setup: procedure A body not updated: %q", bodyA2)
	}
	if tokensHaveText(bodies2[0].tokens, "EXIT") == false {
		t.Fatal("new tokens for modified procedure A do not reflect the updated body")
	}
	// The previously returned slice must stay intact (read-only contract).
	if !tokensHaveText(aTokens1, "x") || tokensHaveText(aTokens1, "EXIT") {
		t.Fatal("old tokens for procedure A were unexpectedly mutated")
	}

	// Diagnostics computed from the new token stream must reflect the edited
	// body (unreachable code after EXIT in A only), never stale diagnostics.
	diags := runUnreachableCodeCheckWithCache(obj2, cfg, fs, cache)
	if len(diags) != 1 || diags[0].Rule != config.RuleUnreachableCode {
		t.Fatalf("expected one CAL058 diagnostic after edit, got %+v", diags)
	}
	if want := mustLineOf(t, src2, "x := 2;"); diags[0].Line != want {
		t.Fatalf("CAL058 line = %d, want %d (diagnostic using new tokens)", diags[0].Line, want)
	}
}

func tokensHaveText(tokens []cal.Token, text string) bool {
	for _, tok := range tokens {
		if tok.Text == text {
			return true
		}
	}
	return false
}

func TestUnitBodyCacheSeparatesScopesForIdenticalBodies(t *testing.T) {
	const body = `    BEGIN
      value := 1;
    END;
`
	src := withTestObject(`    PROCEDURE Upper@1();
    VAR
      VALUE@1000 : Integer;
` + body + `    PROCEDURE Lower@2();
    VAR
      Value@1000 : Integer;
` + body)
	obj, err := objectfile.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	ws := testWorkspace(t)
	fs := diffscope.FullFileScope()
	cache := newUnitBodyCache(nil)
	bodies := analyzeRecordBodiesWithCache(obj, ws, fs, cache)
	if len(bodies) != 2 {
		t.Fatalf("got %d bodies, want 2", len(bodies))
	}
	if !reflect.DeepEqual(bodies[0].tokens, bodies[1].tokens) {
		t.Fatal("identical body text must share the same cached token stream")
	}
	if &bodies[0].tokens[0] != &bodies[1].tokens[0] {
		t.Fatal("identical body text must reuse the exact cached token slice")
	}
	if bodies[0].scope == bodies[1].scope {
		t.Fatal("procedures with identical bodies but different declarations must not share localScope")
	}
	if bodies[0].scope.vars["value"] == bodies[1].scope.vars["value"] {
		t.Fatal("localScope var maps must be bound to each unit's own declarations")
	}

	diags := runIdentifierCasingRuleAnalyzeWithCache(obj, config.Default(), fs, cache)
	if len(diags) != 2 {
		t.Fatalf("expected one CAL012 diagnostic per procedure, got %+v", diags)
	}
	if diags[0].Rule != config.RuleIdentifierCasing || diags[1].Rule != config.RuleIdentifierCasing {
		t.Fatalf("unexpected rules: %+v", diags)
	}
	if reflect.DeepEqual(diags[0], diags[1]) {
		t.Fatalf("identical bodies with different local declarations produced identical CAL012 diagnostics: %+v", diags)
	}
	if diags[0].Line == diags[1].Line {
		t.Fatalf("expected diagnostics on different procedure lines, got %+v", diags)
	}

	// Record rules must likewise resolve identical WITH bodies against each
	// procedure's own Record variable declaration.
	const recordBody = `    BEGIN
      WITH RowL DO "Date Filter" := TODAY();
    END;
`
	recSrc := withTestObject(`    PROCEDURE A@1();
    VAR
      RowL@1000 : Record 50990;
` + recordBody + `    PROCEDURE B@2();
    VAR
      RowL@1000 : Record 32;
` + recordBody)
	recRes := processCAL062Only(t, recSrc, testWorkspace(t))
	if len(recRes.Diagnostics) != 1 || recRes.Diagnostics[0].Line != mustLineOf(t, recSrc, `WITH RowL`) {
		t.Fatalf("only the first RowL has a FlowFilter, got %+v", recRes.Diagnostics)
	}
}

func TestUnitBodyCachePipelineParity(t *testing.T) {
	cfg := config.Default()
	ws := objectfile.NewWorkspaceIndex(filepath.Join(repoRoot(t), "testdata", "symbols"), cfg.FileNaming)

	type fixture struct {
		name string
		data []byte
	}
	fixtures := []fixture{{name: "large_codeunit_50", data: buildLargeCodeunit(50, nil)}}

	root := repoRoot(t)
	casesDir := filepath.Join(root, "testdata", "cases")
	entries, err := os.ReadDir(casesDir)
	if err != nil {
		t.Fatalf("read testdata/cases: %v", err)
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		inputDir := filepath.Join(casesDir, entry.Name(), "input")
		files, err := os.ReadDir(inputDir)
		if err != nil {
			t.Fatalf("read input dir %s: %v", entry.Name(), err)
		}
		for _, f := range files {
			if f.IsDir() || !strings.HasSuffix(strings.ToLower(f.Name()), ".txt") {
				continue
			}
			data, err := os.ReadFile(filepath.Join(inputDir, f.Name()))
			if err != nil {
				t.Fatalf("read %s/%s: %v", entry.Name(), f.Name(), err)
			}
			fixtures = append(fixtures, fixture{name: entry.Name() + "/" + f.Name(), data: data})
		}
	}

	for _, fx := range fixtures {
		for _, mode := range []ProcessMode{ModeFix, ModeAnalyze} {
			withCache, err := ProcessWithOptions(fx.data, cfg, ws, ProcessOptions{Mode: mode})
			if err != nil {
				t.Fatalf("%s mode %d with cache: %v", fx.name, mode, err)
			}
			withoutCache, err := processWithOptionsNoBodyCache(fx.data, cfg, ws, ProcessOptions{Mode: mode})
			if err != nil {
				t.Fatalf("%s mode %d without cache: %v", fx.name, mode, err)
			}
			if withCache.Changed != withoutCache.Changed || !bytes.Equal(withCache.Output, withoutCache.Output) {
				t.Fatalf("%s mode %d: output differs with cache vs without cache:\n--- WITH ---\n%s\n--- WITHOUT ---\n%s",
					fx.name, mode, withCache.Output, withoutCache.Output)
			}
			if !reflect.DeepEqual(withCache.Diagnostics, withoutCache.Diagnostics) {
				t.Fatalf("%s mode %d: diagnostics differ with cache vs without cache:\nwith:    %+v\nwithout: %+v",
					fx.name, mode, withCache.Diagnostics, withoutCache.Diagnostics)
			}
		}
	}
}

// processWithOptionsNoBodyCache mirrors ProcessWithOptions but disables the
// shared unitBodyCache in passContext, providing the uncached reference path
// for parity tests.
func processWithOptionsNoBodyCache(input []byte, cfg *config.Config, ws *objectfile.WorkspaceIndex, opts ProcessOptions) (*Result, error) {
	if cfg == nil {
		cfg = config.Default()
	}
	cfg = cfg.ForFile(opts.FilePath)
	fscope := opts.Scope
	if fscope == nil {
		fscope = diffscope.FullFileScope()
	}
	var res *Result
	var err error
	if opts.Mode == ModeAnalyze {
		res, err = processAnalyzeParsedNoBodyCache(input, cfg, ws, fscope, opts.Renumber)
	} else {
		res, err = processFileNoBodyCache(input, cfg, ws, fscope, opts)
	}
	if err != nil {
		return nil, err
	}
	return res, nil
}

func processAnalyzeParsedNoBodyCache(input []byte, cfg *config.Config, ws *objectfile.WorkspaceIndex, fscope *diffscope.FileScope, renum *uniqueness.Action) (*Result, error) {
	bomLen := 0
	if bytes.HasPrefix(input, []byte{0xEF, 0xBB, 0xBF}) {
		bomLen = 3
	}
	head, _ := objectfile.SplitRawLayoutTail(input)
	obj, err := objectfile.Parse(head)
	if err != nil {
		return nil, err
	}
	ctx := &passContext{
		mode:              ModeAnalyze,
		cfg:               cfg,
		ws:                ws,
		fscope:            fscope,
		renum:             renum,
		input:             input,
		bomLen:            bomLen,
		obj:               obj,
		bodyCacheDisabled: true,
	}
	if err := runPipelinePasses(ctx); err != nil {
		return nil, err
	}
	return &Result{
		Output:      input,
		Changed:     false,
		Diagnostics: ctx.allDiags,
	}, nil
}

func processFileNoBodyCache(input []byte, cfg *config.Config, ws *objectfile.WorkspaceIndex, fscope *diffscope.FileScope, opts ProcessOptions) (*Result, error) {
	bomLen := 0
	if bytes.HasPrefix(input, []byte{0xEF, 0xBB, 0xBF}) {
		bomLen = 3
	}
	head, rdlTail := objectfile.SplitRawLayoutTail(input)
	ctx := &passContext{
		mode:              ModeFix,
		cfg:               cfg,
		ws:                ws,
		fscope:            fscope,
		opts:              opts,
		renum:             opts.Renumber,
		input:             input,
		bomLen:            bomLen,
		head:              head,
		rdlTail:           rdlTail,
		current:           head,
		lineMap:           identityLineMap(head),
		bodyCacheDisabled: true,
	}
	if err := runPipelinePasses(ctx); err != nil {
		return nil, err
	}
	return ctx.finishFix(), nil
}

func TestUnitBodyCachePipelineProfileHits(t *testing.T) {
	cfg := config.Default()
	ws := scaleWorkspace(t)
	data := buildLargeCodeunit(20, nil)

	for _, mode := range []ProcessMode{ModeFix, ModeAnalyze} {
		res, err := ProcessWithOptions(data, cfg, ws, ProcessOptions{Mode: mode, CollectProfile: true})
		if err != nil {
			t.Fatalf("mode %d: %v", mode, err)
		}
		if res.Profile == nil {
			t.Fatalf("mode %d: nil profile", mode)
		}
		checks := []string{"CAL051", "CAL053", "CAL056", "CAL058"}
		if mode == ModeAnalyze {
			checks = append(checks, "CAL012", "CAL020", "CAL021", "CAL050", "CAL059")
		}
		for _, name := range checks {
			p := profilePass(res.Profile, name)
			if p == nil {
				t.Fatalf("mode %d: pass %s not found in profile", mode, name)
			}
			if p.CacheHits <= 0 {
				t.Errorf("mode %d: pass %s has CacheHits=%d, want > 0 (misses=%d)", mode, name, p.CacheHits, p.CacheMisses)
			}
		}
	}
}
