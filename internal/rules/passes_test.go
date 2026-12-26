package rules

import (
	"reflect"
	"strings"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/i18n"
)

func TestPipelinePassesCompleteness(t *testing.T) {
	allMeta := config.AllRuleMeta()
	metaSet := make(map[string]bool, len(allMeta))
	for _, m := range allMeta {
		metaSet[m.ID] = true
	}

	names := make(map[string]bool, len(pipelinePasses))
	counts := make(map[string]int)
	perUnit := make(map[string]bool)
	perUnitSeen := make(map[string]bool)
	inc := make(map[string]incrementalPolicy)
	incSeen := make(map[string]bool)

	const allNeeds = needObj | needCodeSection | needVarUses | needRecordBodies | needSemantic | needCST
	for i := range pipelinePasses {
		p := &pipelinePasses[i]
		if p.Name == "" {
			t.Errorf("pass %d has empty Name", i)
		}
		if names[p.Name] {
			t.Errorf("duplicate pass Name %q", p.Name)
		}
		names[p.Name] = true
		if len(p.RuleIDs) == 0 {
			t.Errorf("pass %q has no RuleIDs", p.Name)
		}
		if p.Kind != passTransform && p.Kind != passCheck {
			t.Errorf("pass %q has invalid Kind %d", p.Name, p.Kind)
		}
		if p.Needs&needObj == 0 {
			t.Errorf("pass %q must declare needObj", p.Name)
		}
		if p.Needs&^allNeeds != 0 {
			t.Errorf("pass %q declares unknown Needs bits %#x", p.Name, p.Needs&^allNeeds)
		}
		if p.Incremental != incPerUnit && p.Incremental != incObjectRecompute && p.Incremental != incPreserveCached {
			t.Errorf("pass %q has invalid Incremental policy %d", p.Name, p.Incremental)
		}
		if p.RunFix == nil {
			t.Errorf("pass %q has nil RunFix", p.Name)
		}
		if p.Name == "CAL051-fix" {
			if p.RunAnalyze != nil {
				t.Errorf("CAL051-fix is ModeFix-only and must have nil RunAnalyze")
			}
		} else if p.RunAnalyze == nil {
			t.Errorf("pass %q has nil RunAnalyze", p.Name)
		}
		wantMapper := lineMapperStandard
		if p.Name == "CAL005" {
			wantMapper = lineMapperWithBody
			if p.Kind != passTransform {
				t.Errorf("CAL005 must be passTransform, got %d", p.Kind)
			}
		}
		if p.LineMapper != wantMapper {
			t.Errorf("pass %q LineMapper = %d, want %d", p.Name, p.LineMapper, wantMapper)
		}
		seenInPass := make(map[string]bool)
		for _, id := range p.RuleIDs {
			if !metaSet[id] {
				t.Errorf("pass %q references unknown rule %q", p.Name, id)
			}
			if seenInPass[id] {
				t.Errorf("pass %q lists rule %q twice", p.Name, id)
			}
			seenInPass[id] = true
			counts[id]++
			if perUnitSeen[id] {
				if perUnit[id] != p.PerUnitBody {
					t.Errorf("rule %s has inconsistent PerUnitBody between passes", id)
				}
			} else {
				perUnitSeen[id] = true
				perUnit[id] = p.PerUnitBody
			}
			if incSeen[id] {
				if inc[id] != p.Incremental {
					t.Errorf("rule %s has inconsistent Incremental policy between passes", id)
				}
			} else {
				incSeen[id] = true
				inc[id] = p.Incremental
			}
		}
	}
	// Multi-pass rules appear in exactly the expected slots; every rule is covered.
	wantCounts := map[string]int{
		config.RuleUnusedLocalVar:  2, // CAL001 + CAL001-cleanup
		config.RuleIndentation:     2, // format + CAL030-overlong
		config.RuleCalcDateFormula: 2, // CAL051-fix + CAL051
		config.RuleRecordAccess:    2, // CAL052-fix + CAL052
	}
	for _, m := range allMeta {
		want := wantCounts[m.ID]
		if want == 0 {
			want = 1
		}
		if counts[m.ID] != want {
			t.Errorf("%s appears in %d passes, want %d", m.ID, counts[m.ID], want)
		}
		if !perUnitSeen[m.ID] {
			t.Errorf("%s missing from pipelinePasses", m.ID)
		}
	}
	for id := range counts {
		if !metaSet[id] {
			t.Errorf("pipelinePasses contains unregistered rule %q", id)
		}
	}

	// PerUnitBody must stay independent of RuleMeta.Scope.
	if !perUnit[config.RuleIdentifierCasing] {
		t.Errorf("CAL012 must be PerUnitBody despite ScopeObject")
	}
	if !perUnit[config.RuleUnresolvedIdent] {
		t.Errorf("CAL080 must be PerUnitBody despite ScopeWorkspace")
	}
	if perUnit[config.RuleEmptyAction] {
		t.Errorf("CAL074 must not be PerUnitBody; it is recomputed at object level")
	}
	if inc[config.RuleEmptyAction] != incObjectRecompute ||
		inc[config.RuleUnusedGlobalVar] != incObjectRecompute ||
		inc[config.RuleUnusedLocalProc] != incObjectRecompute {
		t.Errorf("CAL002/CAL057/CAL074 must use incObjectRecompute")
	}
	if inc[config.RuleLocalTextConst] != incPreserveCached {
		t.Errorf("CAL004 must use incPreserveCached")
	}
	for _, m := range allMeta {
		if perUnit[m.ID] != isPerUnitBodyRule(m.ID) {
			t.Errorf("%s: isPerUnitBodyRule=%v does not match pass PerUnitBody=%v", m.ID, isPerUnitBodyRule(m.ID), perUnit[m.ID])
		}
		if perUnit[m.ID] && inc[m.ID] != incPerUnit {
			t.Errorf("%s: PerUnitBody rule must use incPerUnit, got %d", m.ID, inc[m.ID])
		}
		if !perUnit[m.ID] && inc[m.ID] == incPerUnit {
			t.Errorf("%s: non-PerUnitBody rule must not use incPerUnit", m.ID)
		}
	}
}

func TestPipelinePassMetadataDerivedFromTable(t *testing.T) {
	cfg := config.Default()
	synCfg := syntheticAnalyzeConfig(cfg)
	for _, m := range config.AllRuleMeta() {
		if got := synCfg.IsRuleEnabled(m.ID); got != isPerUnitBodyRule(m.ID) {
			t.Errorf("syntheticAnalyzeConfig %s enabled=%v, want per-unit=%v", m.ID, got, isPerUnitBodyRule(m.ID))
		}
	}

	if diagGroupCount != 51 {
		t.Fatalf("diagGroupCount = %d, want 51", diagGroupCount)
	}
	if len(diagRankPass) != diagGroupCount {
		t.Fatalf("diagRankPass length %d != diagGroupCount %d", len(diagRankPass), diagGroupCount)
	}
	for _, m := range config.AllRuleMeta() {
		rank := diagGroupRank(Diagnostic{Rule: m.ID})
		if rank < 0 || rank >= diagGroupCount {
			t.Errorf("%s: diagGroupRank = %d, out of range 0..%d", m.ID, rank, diagGroupCount-1)
		}
	}

	checks := []struct {
		name string
		diag Diagnostic
		want int
	}{
		{"CAL001 unused-var slot", Diagnostic{Rule: config.RuleUnusedLocalVar, MessageKey: i18n.MsgCAL001UnusedVarRemoved}, 3},
		{"CAL001 cleanup default slot", Diagnostic{Rule: config.RuleUnusedLocalVar, MessageKey: i18n.MsgCAL001TriggerRemoved}, 22},
		{"CAL052 count-fix slot", Diagnostic{Rule: config.RuleRecordAccess, MessageKey: i18n.MsgCAL052CountFixed}, 19},
		{"CAL052 warning default slot", Diagnostic{Rule: config.RuleRecordAccess, MessageKey: i18n.MsgCAL052CountIsEmpty}, 27},
		{"CAL030 overlong slot", Diagnostic{Rule: config.RuleIndentation, MessageKey: i18n.MsgCAL030LineExceedsLimit}, 24},
		{"CAL030 format default slot", Diagnostic{Rule: config.RuleIndentation, MessageKey: i18n.MsgCAL030FormattedGlobalVar}, 21},
		{"CAL035 commented-code slot", Diagnostic{Rule: config.RuleCommentedCode}, 20},
	}
	for _, tc := range checks {
		if got := diagGroupRank(tc.diag); got != tc.want {
			t.Errorf("%s: rank = %d, want %d", tc.name, got, tc.want)
		}
	}
	if diagGroupRank(Diagnostic{Rule: config.RuleNoWith}) != 2 {
		t.Errorf("CAL005 rank changed unexpectedly")
	}
	if diagGroupRank(Diagnostic{Rule: "CAL999"}) != -1 {
		t.Errorf("unknown rule must have rank -1")
	}
	if diagRankFormat != 21 || diagRankUnusedGlobal != 7 || diagRankUnusedLocalProc != 31 || diagRankEmptyAction != 43 {
		t.Errorf("derived special ranks = format:%d unusedGlobal:%d unusedLocalProc:%d emptyAction:%d",
			diagRankFormat, diagRankUnusedGlobal, diagRankUnusedLocalProc, diagRankEmptyAction)
	}
	for rank, passIdx := range diagRankPass {
		if passIdx < 0 || passIdx >= len(pipelinePasses) {
			t.Errorf("rank %d maps to invalid pass index %d", rank, passIdx)
		}
	}
}

func TestAnalyzeCacheDiagnosticOrderMatchesCold(t *testing.T) {
	cfg := config.Default()
	ws := scaleWorkspace(t)
	base := string(generateLargeCodeunit(20))
	cache := NewAnalyzeCache()

	coldBase := analyzeCold(t, base, cfg, ws)
	gotBase := analyzeCached(t, base, cfg, ws, cache, 0)
	if !reflect.DeepEqual(gotBase.Diagnostics, coldBase.Diagnostics) {
		t.Fatalf("base incremental order mismatch: %s", firstDiagDiff(gotBase.Diagnostics, coldBase.Diagnostics))
	}
	for i, d := range coldBase.Diagnostics {
		if rank := diagGroupRank(d); rank < 0 || rank >= diagGroupCount {
			t.Fatalf("base diagnostic[%d] %s has rank %d out of range", i, d.Rule, rank)
		}
	}

	edited := mutateProc(base, "Process10", "usedglobal:=1;;", "usedglobal:=7;;")
	got := analyzeCached(t, edited, cfg, ws, cache, 0)
	if info := cache.LastFastPathInfo(); !info.Used {
		t.Fatalf("expected incremental fast path, got %+v", info)
	}
	cold := analyzeCold(t, edited, cfg, ws)
	if !reflect.DeepEqual(got.Diagnostics, cold.Diagnostics) {
		t.Fatalf("edited incremental order mismatch: %s", firstDiagDiff(got.Diagnostics, cold.Diagnostics))
	}
	for i, d := range got.Diagnostics {
		if rank := diagGroupRank(d); rank < 0 || rank >= diagGroupCount {
			t.Fatalf("edited diagnostic[%d] %s has rank %d out of range", i, d.Rule, rank)
		}
	}
}

func TestCAL005ThroughPipelineTable(t *testing.T) {
	src := withTestObject(`    PROCEDURE UseWith@1();
    VAR
      RowL@1000 : Record 50960;
      AfterL@1001 : Record 50960;
    BEGIN
      WITH RowL DO BEGIN
        Code10 := Text80;
      END;
      AfterL.Code10 := AfterL.Text80;
    END;
`)
	cfg := onlyRuleConfig(config.RuleNoWith, config.RuleStringTruncation)
	ws := cal059Workspace(t, true)

	type wantDiag struct {
		rule         string
		line         int
		originalLine int
		start        int
		end          int
		fixed        bool
		key          string
	}
	check := func(t *testing.T, mode ProcessMode, res *Result, want []wantDiag) {
		t.Helper()
		if len(res.Diagnostics) != len(want) {
			t.Fatalf("mode %d: got %d diagnostics, want %d: %+v", mode, len(res.Diagnostics), len(want), res.Diagnostics)
		}
		for i, w := range want {
			d := res.Diagnostics[i]
			if d.Rule != w.rule || d.Line != w.line || d.OriginalLine != w.originalLine ||
				d.Start != w.start || d.End != w.end || d.Fixed != w.fixed || d.MessageKey != w.key {
				t.Errorf("mode %d diag[%d] = rule=%s line=%d orig=%d span=[%d,%d) fixed=%v key=%s, want rule=%s line=%d orig=%d span=[%d,%d) fixed=%v key=%s",
					mode, i, d.Rule, d.Line, d.OriginalLine, d.Start, d.End, d.Fixed, d.MessageKey,
					w.rule, w.line, w.originalLine, w.start, w.end, w.fixed, w.key)
			}
		}
	}

	fixRes, err := ProcessWithOptions([]byte(src), cfg, ws, ProcessOptions{Mode: ModeFix, CollectProfile: true})
	if err != nil {
		t.Fatal(err)
	}
	if !fixRes.Changed {
		t.Fatal("ModeFix should rewrite the WITH block")
	}
	if !strings.Contains(string(fixRes.Output), "RowL.Code10 := RowL.Text80;") ||
		!strings.Contains(string(fixRes.Output), "AfterL.Code10 := AfterL.Text80;") {
		t.Fatalf("unexpected CAL005 output:\n%s", fixRes.Output)
	}
	check(t, ModeFix, fixRes, []wantDiag{
		{config.RuleNoWith, 20, 20, 292, 296, true, i18n.MsgCAL005Replaced},
		{config.RuleStringTruncation, 20, 21, -1, -1, false, i18n.MsgCAL059LengthExceeds},
		{config.RuleStringTruncation, 21, 23, 354, 367, false, i18n.MsgCAL059LengthExceeds},
	})
	if fixRes.Profile == nil {
		t.Fatal("expected profile")
	}
	if !profileHasCall(fixRes.Profile, "CAL005") {
		t.Fatalf("CAL005 pass was not executed through the table: %+v", fixRes.Profile.Passes)
	}

	anRes, err := ProcessWithOptions([]byte(src), cfg, ws, ProcessOptions{Mode: ModeAnalyze})
	if err != nil {
		t.Fatal(err)
	}
	if anRes.Changed {
		t.Fatal("ModeAnalyze must not change output")
	}
	check(t, ModeAnalyze, anRes, []wantDiag{
		{config.RuleNoWith, 20, 20, 292, 296, false, i18n.MsgCAL005Replaced},
		{config.RuleStringTruncation, 21, 21, 319, 325, false, i18n.MsgCAL059LengthExceeds},
		{config.RuleStringTruncation, 23, 23, 354, 367, false, i18n.MsgCAL059LengthExceeds},
	})
}

func profilePass(prof *PipelineProfile, name string) *PassProfile {
	if prof == nil {
		return nil
	}
	for i := range prof.Passes {
		if prof.Passes[i].Name == name {
			return &prof.Passes[i]
		}
	}
	return nil
}

func profileHasCall(prof *PipelineProfile, name string) bool {
	p := profilePass(prof, name)
	return p != nil && p.Calls > 0
}

func profileDiagSum(prof *PipelineProfile) int {
	n := 0
	for i := range prof.Passes {
		n += prof.Passes[i].Diagnostics
	}
	return n
}

func profileReparseSum(prof *PipelineProfile) int {
	n := 0
	for i := range prof.Passes {
		n += prof.Passes[i].Reparses
	}
	return n
}

func profileEditSum(prof *PipelineProfile) int {
	n := 0
	for i := range prof.Passes {
		n += prof.Passes[i].Edits
	}
	return n
}

func TestPipelineProfileOptIn(t *testing.T) {
	cfg := config.Default()
	ws := scaleWorkspace(t)
	data := buildLargeCodeunit(12, nil)

	for _, mode := range []ProcessMode{ModeFix, ModeAnalyze} {
		res, err := ProcessWithOptions(data, cfg, ws, ProcessOptions{Mode: mode})
		if err != nil {
			t.Fatalf("mode %d: %v", mode, err)
		}
		if res.Profile != nil {
			t.Errorf("mode %d: Profile must be nil when CollectProfile=false", mode)
		}
	}
}

func TestPipelineProfileModeFix(t *testing.T) {
	cfg := config.Default()
	ws := scaleWorkspace(t)
	data := buildLargeCodeunit(20, nil)

	res, err := ProcessWithOptions(data, cfg, ws, ProcessOptions{Mode: ModeFix, CollectProfile: true})
	if err != nil {
		t.Fatal(err)
	}
	prof := res.Profile
	if prof == nil {
		t.Fatal("ModeFix CollectProfile=true returned nil Profile")
	}
	if prof.Mode != ModeFix {
		t.Errorf("Profile.Mode = %d, want ModeFix", prof.Mode)
	}
	if prof.Total <= 0 {
		t.Errorf("Profile.Total = %v, want > 0", prof.Total)
	}
	if len(prof.Passes) != len(pipelinePasses) || len(prof.Passes) == 0 {
		t.Fatalf("len(Profile.Passes) = %d, want %d", len(prof.Passes), len(pipelinePasses))
	}
	if prof.Reparses <= 0 {
		t.Errorf("Profile.Reparses = %d, want > 0 for dirty ModeFix input", prof.Reparses)
	}
	if got := profileReparseSum(prof); got != prof.Reparses {
		t.Errorf("sum(pass.Reparses) = %d != Profile.Reparses %d", got, prof.Reparses)
	}
	if got := profileDiagSum(prof); got != len(res.Diagnostics) {
		t.Errorf("sum(pass.Diagnostics) = %d != len(res.Diagnostics) %d", got, len(res.Diagnostics))
	}
	if profileEditSum(prof) <= 0 {
		t.Errorf("sum(pass.Edits) = %d, want > 0", profileEditSum(prof))
	}
	for _, name := range []string{"CAL040", "CAL005", "CAL001", "format", "CAL050", "CAL080"} {
		if !profileHasCall(prof, name) {
			t.Errorf("expected pass %q to have Calls > 0", name)
		}
	}
}

func TestPipelineProfileModeAnalyze(t *testing.T) {
	cfg := config.Default()
	ws := scaleWorkspace(t)
	data := buildLargeCodeunit(20, nil)

	checkProfile := func(t *testing.T, label string, res *Result) {
		t.Helper()
		prof := res.Profile
		if prof == nil {
			t.Fatalf("%s: ModeAnalyze CollectProfile=true returned nil Profile", label)
		}
		if prof.Mode != ModeAnalyze {
			t.Errorf("%s: Profile.Mode = %d, want ModeAnalyze", label, prof.Mode)
		}
		if prof.Reparses != 0 {
			t.Errorf("%s: Profile.Reparses = %d, want 0 in ModeAnalyze", label, prof.Reparses)
		}
		if got := profileReparseSum(prof); got != 0 {
			t.Errorf("%s: sum(pass.Reparses) = %d, want 0", label, got)
		}
		if len(prof.Passes) != len(pipelinePasses) {
			t.Errorf("%s: len(Profile.Passes) = %d, want %d", label, len(prof.Passes), len(pipelinePasses))
		}
		if got := profileDiagSum(prof); got != len(res.Diagnostics) {
			t.Errorf("%s: sum(pass.Diagnostics) = %d != len(res.Diagnostics) %d", label, got, len(res.Diagnostics))
		}
		if got := profileDiagSum(prof); got == 0 {
			t.Errorf("%s: expected non-empty diagnostics on the dirty fixture", label)
		}
	}

	cold, err := ProcessWithOptions(data, cfg, ws, ProcessOptions{Mode: ModeAnalyze, CollectProfile: true})
	if err != nil {
		t.Fatal(err)
	}
	checkProfile(t, "cold", cold)
	for _, name := range []string{"CAL040", "CAL005", "CAL001", "format", "CAL050", "CAL080"} {
		if !profileHasCall(cold.Profile, name) {
			t.Errorf("cold: expected pass %q to have Calls > 0", name)
		}
	}

	// AnalyzeCache cold path.
	cacheCold := NewAnalyzeCache()
	cachedCold, err := ProcessWithOptions(data, cfg, ws, ProcessOptions{
		Mode: ModeAnalyze, AnalyzeCache: cacheCold, CollectProfile: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	checkProfile(t, "cache cold", cachedCold)
	if cacheCold.Stats().FullAnalyses != 1 {
		t.Fatalf("cache cold stats = %+v", cacheCold.Stats())
	}

	// AnalyzeCache fast path.
	base := string(data)
	edited := mutateProc(base, "Process5", "usedglobal:=1;;", "usedglobal:=7;;")
	warm, err := ProcessWithOptions([]byte(base), cfg, ws, ProcessOptions{
		Mode: ModeAnalyze, AnalyzeCache: cacheCold, CollectProfile: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	checkProfile(t, "cache fast base", warm)
	fast, err := ProcessWithOptions([]byte(edited), cfg, ws, ProcessOptions{
		Mode: ModeAnalyze, AnalyzeCache: cacheCold, CollectProfile: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if info := cacheCold.LastFastPathInfo(); !info.Used {
		t.Fatalf("expected fast path, got %+v", info)
	}
	checkProfile(t, "cache fast", fast)
	if !profileHasCall(fast.Profile, "CAL005") || !profileHasCall(fast.Profile, "format") {
		t.Errorf("cache fast: expected per-unit passes to run")
	}
}

func TestPipelineProfileAllRulesDisabled(t *testing.T) {
	cfg := config.AllDisabled()
	ws := scaleWorkspace(t)
	data := buildLargeCodeunit(4, nil)

	for _, mode := range []ProcessMode{ModeFix, ModeAnalyze} {
		res, err := ProcessWithOptions(data, cfg, ws, ProcessOptions{Mode: mode, CollectProfile: true})
		if err != nil {
			t.Fatalf("mode %d: %v", mode, err)
		}
		if len(res.Diagnostics) != 0 {
			t.Errorf("mode %d: expected 0 diagnostics, got %d", mode, len(res.Diagnostics))
		}
		prof := res.Profile
		if prof == nil {
			t.Fatalf("mode %d: nil Profile", mode)
		}
		if len(prof.Passes) != len(pipelinePasses) {
			t.Errorf("mode %d: len(Passes) = %d, want %d", mode, len(prof.Passes), len(pipelinePasses))
		}
		for _, p := range prof.Passes {
			if p.Diagnostics != 0 || p.Edits != 0 || p.Calls != 0 || p.Reparses != 0 {
				t.Errorf("mode %d: disabled pass %q has non-zero counters %+v", mode, p.Name, p)
			}
		}
		if profileDiagSum(prof) != 0 || profileEditSum(prof) != 0 {
			t.Errorf("mode %d: disabled config profile sums are non-zero", mode)
		}
	}
}
