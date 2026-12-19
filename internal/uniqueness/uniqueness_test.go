package uniqueness

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/i18n"
)

func TestBuildPlanIncomingDuplicates(t *testing.T) {
	cfg := config.Default()
	incoming := []Incoming{
		{RelPath: "t50050 - Beta.txt", ObjectType: "Table", ID: 50050, ObjectName: "Beta", IsNew: true},
		{RelPath: "t50050 - Alpha.txt", ObjectType: "Table", ID: 50050, ObjectName: "Alpha", IsNew: true},
	}
	plan := BuildPlan(cfg, nil, incoming)
	if len(plan.Conflicts) != 0 {
		t.Fatalf("unexpected conflicts: %+v", plan.Conflicts)
	}
	if plan.ActionFor("t50050 - Alpha.txt") != nil {
		t.Fatalf("Alpha (path-first) must keep the ID")
	}
	act := plan.ActionFor("t50050 - Beta.txt")
	if act == nil || act.NewID != 50051 {
		t.Fatalf("Beta must be renumbered to 50051, got %+v", act)
	}
	if act.NewFileName != "t50051 - Beta.txt" {
		t.Fatalf("unexpected new filename %q", act.NewFileName)
	}
}

func TestBuildPlanBaselineImmutable(t *testing.T) {
	cfg := config.Default()
	baseline := []BaselineObject{{ObjectType: "Table", ID: 50050, Path: "t50050 - Old.txt"}}
	incoming := []Incoming{
		{RelPath: "t50050 - New.txt", ObjectType: "Table", ID: 50050, ObjectName: "New", IsNew: true},
	}
	plan := BuildPlan(cfg, baseline, incoming)
	act := plan.ActionFor("t50050 - New.txt")
	if act == nil || act.NewID != 50051 {
		t.Fatalf("incoming duplicate of baseline ID must renumber, got %+v", act)
	}
}

func TestBuildPlanModifiedDuplicateConflicts(t *testing.T) {
	cfg := config.Default()
	incoming := []Incoming{
		{RelPath: "c50001 - A.txt", ObjectType: "Codeunit", ID: 50001, ObjectName: "A"},
		{RelPath: "c50002 - B.txt", ObjectType: "Codeunit", ID: 50001, ObjectName: "B"},
	}
	plan := BuildPlan(cfg, nil, incoming)
	if len(plan.Conflicts) != 1 {
		t.Fatalf("want 1 conflict, got %+v", plan.Conflicts)
	}
	c := plan.Conflicts[0]
	if c.RelPath != "c50002 - B.txt" {
		t.Fatalf("unexpected conflict path %q", c.RelPath)
	}
	if plan.ActionFor("c50002 - B.txt") != nil {
		t.Fatalf("conflicting file must not be renumbered in error mode")
	}
}

func TestBuildPlanOnConflictRenumber(t *testing.T) {
	cfg := config.Default()
	cfg.Uniqueness.OnConflict = "renumber"
	incoming := []Incoming{
		{RelPath: "c50001 - A.txt", ObjectType: "Codeunit", ID: 50001, ObjectName: "A"},
		{RelPath: "c50002 - B.txt", ObjectType: "Codeunit", ID: 50001, ObjectName: "B"},
	}
	plan := BuildPlan(cfg, nil, incoming)
	if len(plan.Conflicts) != 0 {
		t.Fatalf("unexpected conflicts: %+v", plan.Conflicts)
	}
	act := plan.ActionFor("c50002 - B.txt")
	if act == nil || act.NewID != 50002 {
		t.Fatalf("expected renumber to 50002, got %+v", act)
	}
}

func TestBuildPlanRangeExhausted(t *testing.T) {
	cfg := config.Default()
	cfg.Uniqueness.ObjectIDRanges = map[string]string{"Table": "50000-50000", "Default": "50000-50000"}
	incoming := []Incoming{
		{RelPath: "t50000 - A.txt", ObjectType: "Table", ID: 50000, ObjectName: "A", IsNew: true},
		{RelPath: "t50000 - B.txt", ObjectType: "Table", ID: 50000, ObjectName: "B", IsNew: true},
	}
	plan := BuildPlan(cfg, nil, incoming)
	if len(plan.Conflicts) != 1 {
		t.Fatalf("range exhaustion must conflict, got %+v", plan.Conflicts)
	}
}

func TestBuildPlanPerTypeNamespace(t *testing.T) {
	cfg := config.Default()
	incoming := []Incoming{
		{RelPath: "t50050 - T.txt", ObjectType: "Table", ID: 50050, ObjectName: "T", IsNew: true},
		{RelPath: "p50050 - P.txt", ObjectType: "Page", ID: 50050, ObjectName: "P", IsNew: true},
	}
	plan := BuildPlan(cfg, nil, incoming)
	if len(plan.Actions) != 0 || len(plan.Conflicts) != 0 {
		t.Fatalf("object IDs are unique per type; got actions=%d conflicts=%d", len(plan.Actions), len(plan.Conflicts))
	}
}

func assertAction(t *testing.T, plan *Plan, relPath, objType string, oldID, newID int, newName string) {
	t.Helper()
	act := plan.ActionFor(relPath)
	if act == nil {
		t.Fatalf("%s: no action, want %d -> %d", relPath, oldID, newID)
	}
	if act.RelPath != relPath || act.ObjectType != objType || act.OldID != oldID || act.NewID != newID || act.NewFileName != newName {
		t.Fatalf("%s: got %+v, want type=%s old=%d new=%d file=%q", relPath, act, objType, oldID, newID, newName)
	}
}

func assertNoConflicts(t *testing.T, plan *Plan) {
	t.Helper()
	if len(plan.Conflicts) != 0 {
		t.Fatalf("unexpected conflicts: %+v", plan.Conflicts)
	}
}

func assertActionCount(t *testing.T, plan *Plan, want int) {
	t.Helper()
	if len(plan.Actions) != want {
		t.Fatalf("want %d actions, got %d: %+v", want, len(plan.Actions), plan.Actions)
	}
}

func TestBuildPlanNewDuplicateSkipsLaterExistingID(t *testing.T) {
	cfg := config.Default()
	baseline := []BaselineObject{{ObjectType: "Table", ID: 50050, Path: "t50050 - Base.txt"}}
	incoming := []Incoming{
		{RelPath: "t50050 - Beta.txt", ObjectType: "Table", ID: 50050, ObjectName: "Beta", IsNew: true, HeaderLine: 3},
		{RelPath: "t50051 - Gamma.txt", ObjectType: "Table", ID: 50051, ObjectName: "Gamma", HeaderLine: 4},
	}
	plan := BuildPlan(cfg, baseline, incoming)
	assertNoConflicts(t, plan)
	if plan.ActionFor("t50051 - Gamma.txt") != nil {
		t.Fatalf("existing Gamma 50051 must keep its ID")
	}
	assertAction(t, plan, "t50050 - Beta.txt", "Table", 50050, 50052, "t50052 - Beta.txt")
	assertActionCount(t, plan, 1)
}

func TestBuildPlanExistingBeforeNewRegardlessOfPath(t *testing.T) {
	cfg := config.Default()
	incoming := []Incoming{
		{RelPath: "t50050 - Alpha.txt", ObjectType: "Table", ID: 50050, ObjectName: "Alpha", IsNew: true, HeaderLine: 1},
		{RelPath: "t50050 - Zed.txt", ObjectType: "Table", ID: 50050, ObjectName: "Zed", HeaderLine: 2},
	}
	plan := BuildPlan(cfg, nil, incoming)
	assertNoConflicts(t, plan)
	if plan.ActionFor("t50050 - Zed.txt") != nil {
		t.Fatalf("existing Zed must keep 50050 even though Alpha sorts first")
	}
	assertAction(t, plan, "t50050 - Alpha.txt", "Table", 50050, 50051, "t50051 - Alpha.txt")
	assertActionCount(t, plan, 1)
}

func TestBuildPlanTwoNewDuplicatesBothRenumbered(t *testing.T) {
	cfg := config.Default()
	baseline := []BaselineObject{{ObjectType: "Table", ID: 50050, Path: "t50050 - Base.txt"}}
	incoming := []Incoming{
		{RelPath: "t50050 - Delta.txt", ObjectType: "Table", ID: 50050, ObjectName: "Delta", IsNew: true, HeaderLine: 2},
		{RelPath: "t50050 - Beta.txt", ObjectType: "Table", ID: 50050, ObjectName: "Beta", IsNew: true, HeaderLine: 1},
	}
	plan := BuildPlan(cfg, baseline, incoming)
	assertNoConflicts(t, plan)
	assertAction(t, plan, "t50050 - Beta.txt", "Table", 50050, 50051, "t50051 - Beta.txt")
	assertAction(t, plan, "t50050 - Delta.txt", "Table", 50050, 50052, "t50052 - Delta.txt")
	assertActionCount(t, plan, 2)
}

func TestBuildPlanNewObjectWithLaterSourceIDKeepsItsID(t *testing.T) {
	cfg := config.Default()
	baseline := []BaselineObject{{ObjectType: "Table", ID: 50050, Path: "t50050 - Base.txt"}}
	incoming := []Incoming{
		{RelPath: "t50050 - Beta.txt", ObjectType: "Table", ID: 50050, ObjectName: "Beta", IsNew: true, HeaderLine: 1},
		{RelPath: "t50051 - Zeta.txt", ObjectType: "Table", ID: 50051, ObjectName: "Zeta", IsNew: true, HeaderLine: 2},
	}
	plan := BuildPlan(cfg, baseline, incoming)
	assertNoConflicts(t, plan)
	if plan.ActionFor("t50051 - Zeta.txt") != nil {
		t.Fatalf("later new Zeta 50051 is a source ID and must keep it")
	}
	assertAction(t, plan, "t50050 - Beta.txt", "Table", 50050, 50052, "t50052 - Beta.txt")
	assertActionCount(t, plan, 1)
}

func TestBuildPlanPerTypeMaxAndNamespace(t *testing.T) {
	cfg := config.Default()
	baseline := []BaselineObject{{ObjectType: "Table", ID: 50050, Path: "t50050 - Base.txt"}}
	incoming := []Incoming{
		{RelPath: "p50050 - P.txt", ObjectType: "Page", ID: 50050, ObjectName: "P", IsNew: true, HeaderLine: 1},
		{RelPath: "t50050 - Beta.txt", ObjectType: "Table", ID: 50050, ObjectName: "Beta", IsNew: true, HeaderLine: 2},
		{RelPath: "p50051 - Q.txt", ObjectType: "Page", ID: 50051, ObjectName: "Q", HeaderLine: 3},
	}
	plan := BuildPlan(cfg, baseline, incoming)
	assertNoConflicts(t, plan)
	if plan.ActionFor("p50050 - P.txt") != nil || plan.ActionFor("p50051 - Q.txt") != nil {
		t.Fatalf("Page IDs must not be affected by Table claims")
	}
	assertAction(t, plan, "t50050 - Beta.txt", "Table", 50050, 50051, "t50051 - Beta.txt")
	assertActionCount(t, plan, 1)
}

func TestBuildPlanExistingDuplicateOfBaselineExactConflict(t *testing.T) {
	cfg := config.Default()
	baseline := []BaselineObject{{ObjectType: "Table", ID: 50050, Path: "t50050 - Base.txt"}}
	incoming := []Incoming{
		{RelPath: "t50050 - Gamma.txt", ObjectType: "Table", ID: 50050, ObjectName: "Gamma", HeaderLine: 4},
	}
	plan := BuildPlan(cfg, baseline, incoming)
	if len(plan.Conflicts) != 1 {
		t.Fatalf("want 1 conflict, got %+v", plan.Conflicts)
	}
	c := plan.Conflicts[0]
	wantArgs := []any{"Table", 50050, "t50050 - Gamma.txt", 4, "t50050 - Base.txt"}
	if c.RelPath != "t50050 - Gamma.txt" || c.Line != 4 || c.MessageKey != i18n.MsgCAL040ConflictClaimed || !reflect.DeepEqual(c.MessageArgs, wantArgs) {
		t.Fatalf("unexpected conflict %+v", c)
	}
	wantMsg := "duplicate Table ID 50050 at t50050 - Gamma.txt:4 — CONFLICT, resolve manually (ID also claimed by t50050 - Base.txt; existing objects are never auto-renumbered)"
	if c.Message != wantMsg {
		t.Fatalf("Message = %q, want %q", c.Message, wantMsg)
	}
	assertActionCount(t, plan, 0)
}

func TestBuildPlanExistingDuplicateOfBaselineRenumberMode(t *testing.T) {
	cfg := config.Default()
	cfg.Uniqueness.OnConflict = "renumber"
	baseline := []BaselineObject{{ObjectType: "Table", ID: 50050, Path: "t50050 - Base.txt"}}
	incoming := []Incoming{
		{RelPath: "t50050 - Gamma.txt", ObjectType: "Table", ID: 50050, ObjectName: "Gamma", HeaderLine: 4},
	}
	plan := BuildPlan(cfg, baseline, incoming)
	assertNoConflicts(t, plan)
	assertAction(t, plan, "t50050 - Gamma.txt", "Table", 50050, 50051, "t50051 - Gamma.txt")
	assertActionCount(t, plan, 1)
}

func TestBuildPlanRangeExhaustedExactConflict(t *testing.T) {
	cfg := config.Default()
	cfg.Uniqueness.ObjectIDRanges = map[string]string{"Table": "50000-50001"}
	baseline := []BaselineObject{
		{ObjectType: "Table", ID: 50000, Path: "t50000 - Base.txt"},
		{ObjectType: "Table", ID: 50001, Path: "t50001 - Other.txt"},
	}
	incoming := []Incoming{
		{RelPath: "t50000 - Beta.txt", ObjectType: "Table", ID: 50000, ObjectName: "Beta", IsNew: true, HeaderLine: 3},
	}
	plan := BuildPlan(cfg, baseline, incoming)
	if len(plan.Conflicts) != 1 {
		t.Fatalf("want 1 conflict, got %+v", plan.Conflicts)
	}
	c := plan.Conflicts[0]
	wantArgs := []any{"Table", 50000, "t50000 - Beta.txt", 3, 50000, 50001}
	if c.RelPath != "t50000 - Beta.txt" || c.Line != 3 || c.MessageKey != i18n.MsgCAL040ConflictNoFreeID || !reflect.DeepEqual(c.MessageArgs, wantArgs) {
		t.Fatalf("unexpected conflict %+v", c)
	}
	wantMsg := "duplicate Table ID 50000 at t50000 - Beta.txt:3 — CONFLICT, resolve manually (no free ID in configured range 50000-50001)"
	if c.Message != wantMsg {
		t.Fatalf("Message = %q, want %q", c.Message, wantMsg)
	}
	assertActionCount(t, plan, 0)
}

func TestBuildPlanRangeUpperBoundInclusive(t *testing.T) {
	cfg := config.Default()
	cfg.Uniqueness.ObjectIDRanges = map[string]string{"Table": "50000-50001"}
	baseline := []BaselineObject{{ObjectType: "Table", ID: 50000, Path: "t50000 - Base.txt"}}
	incoming := []Incoming{
		{RelPath: "t50000 - Beta.txt", ObjectType: "Table", ID: 50000, ObjectName: "Beta", IsNew: true, HeaderLine: 1},
	}
	plan := BuildPlan(cfg, baseline, incoming)
	assertNoConflicts(t, plan)
	assertAction(t, plan, "t50000 - Beta.txt", "Table", 50000, 50001, "t50001 - Beta.txt")
	assertActionCount(t, plan, 1)
}

func TestBuildPlanRangeFloorApplies(t *testing.T) {
	cfg := config.Default()
	cfg.Uniqueness.ObjectIDRanges = map[string]string{"Table": "50100-50200"}
	baseline := []BaselineObject{{ObjectType: "Table", ID: 50050, Path: "t50050 - Base.txt"}}
	incoming := []Incoming{
		{RelPath: "t50050 - Beta.txt", ObjectType: "Table", ID: 50050, ObjectName: "Beta", IsNew: true, HeaderLine: 1},
	}
	plan := BuildPlan(cfg, baseline, incoming)
	assertNoConflicts(t, plan)
	assertAction(t, plan, "t50050 - Beta.txt", "Table", 50050, 50100, "t50100 - Beta.txt")
	assertActionCount(t, plan, 1)
}

func TestBuildPlanValidCasesUnchanged(t *testing.T) {
	cfg := config.Default()
	baseline := []BaselineObject{{ObjectType: "Table", ID: 50050, Path: "t50050 - Base.txt"}}
	incoming := []Incoming{
		{RelPath: "t50050 - Base.txt", ObjectType: "Table", ID: 50050, ObjectName: "Base", HeaderLine: 1},
		{RelPath: "t50061 - Mod.txt", ObjectType: "Table", ID: 50061, ObjectName: "Mod", HeaderLine: 2},
		{RelPath: "t50060 - Free.txt", ObjectType: "Table", ID: 50060, ObjectName: "Free", IsNew: true, HeaderLine: 3},
	}
	plan := BuildPlan(cfg, baseline, incoming)
	assertNoConflicts(t, plan)
	assertActionCount(t, plan, 0)
}

func TestBuildPlanIncomingOrderIndependent(t *testing.T) {
	cfg := config.Default()
	baseline := []BaselineObject{{ObjectType: "Table", ID: 50050, Path: "t50050 - Base.txt"}}
	base := []Incoming{
		{RelPath: "t50050 - Beta.txt", ObjectType: "Table", ID: 50050, ObjectName: "Beta", IsNew: true, HeaderLine: 1},
		{RelPath: "t50050 - Delta.txt", ObjectType: "Table", ID: 50050, ObjectName: "Delta", IsNew: true, HeaderLine: 2},
		{RelPath: "t50051 - Gamma.txt", ObjectType: "Table", ID: 50051, ObjectName: "Gamma", HeaderLine: 3},
		{RelPath: "t50052 - Zeta.txt", ObjectType: "Table", ID: 50052, ObjectName: "Zeta", IsNew: true, HeaderLine: 4},
	}
	want := BuildPlan(cfg, baseline, base)
	assertNoConflicts(t, want)
	assertAction(t, want, "t50050 - Beta.txt", "Table", 50050, 50053, "t50053 - Beta.txt")
	assertAction(t, want, "t50050 - Delta.txt", "Table", 50050, 50054, "t50054 - Delta.txt")
	assertActionCount(t, want, 2)

	forEachPermutation(len(base), func(perm []int) {
		in := make([]Incoming, len(base))
		for i, p := range perm {
			in[i] = base[p]
		}
		got := BuildPlan(cfg, baseline, in)
		if !reflect.DeepEqual(got.Actions, want.Actions) || !reflect.DeepEqual(got.Conflicts, want.Conflicts) {
			t.Fatalf("permutation %v changed plan:\ngot  %+v\nwant %+v", perm, got, want)
		}
	})
}

func TestBuildPlanDoesNotMutateInputs(t *testing.T) {
	cfg := config.Default()
	baseline := []BaselineObject{{ObjectType: "Table", ID: 50050, Path: "t50050 - Base.txt"}}
	incoming := []Incoming{
		{RelPath: "t50051 - Gamma.txt", ObjectType: "Table", ID: 50051, ObjectName: "Gamma", HeaderLine: 3},
		{RelPath: "t50050 - Beta.txt", ObjectType: "Table", ID: 50050, ObjectName: "Beta", IsNew: true, HeaderLine: 1},
	}
	wantBaseline := append([]BaselineObject(nil), baseline...)
	wantIncoming := append([]Incoming(nil), incoming...)
	BuildPlan(cfg, baseline, incoming)
	if !reflect.DeepEqual(baseline, wantBaseline) {
		t.Fatalf("baseline mutated: %+v", baseline)
	}
	if !reflect.DeepEqual(incoming, wantIncoming) {
		t.Fatalf("incoming mutated: %+v", incoming)
	}
}

func TestBuildPlanUsesConfiguredExtensionForRenameAndFiltering(t *testing.T) {
	cfg := config.Default()
	cfg.FileNaming.Template = "{prefix}{id} - {name}.navobj"
	incoming := []Incoming{
		{RelPath: "t50050 - Alpha.navobj", ObjectType: "Table", ID: 50050, ObjectName: "Alpha", IsNew: true},
		{RelPath: "t50050 - Beta.navobj", ObjectType: "Table", ID: 50050, ObjectName: "Beta", IsNew: true},
		{RelPath: "t50050 - Ignored.cal", ObjectType: "Table", ID: 50050, ObjectName: "Ignored CAL", IsNew: true},
		{RelPath: "t50050 - Ignored.txt", ObjectType: "Table", ID: 50050, ObjectName: "Ignored TXT", IsNew: true},
		{RelPath: "t50050 - Backup.navobj.bak", ObjectType: "Table", ID: 50050, ObjectName: "Backup", IsNew: true},
	}
	plan := BuildPlan(cfg, nil, incoming)
	assertNoConflicts(t, plan)
	if plan.ActionFor("t50050 - Alpha.navobj") != nil {
		t.Fatal("Alpha (path-first) must keep the ID")
	}
	for _, ignored := range []string{"t50050 - Ignored.cal", "t50050 - Ignored.txt", "t50050 - Backup.navobj.bak"} {
		if plan.ActionFor(ignored) != nil {
			t.Fatalf("wrong extension %q must not be selected for rename", ignored)
		}
	}
	assertAction(t, plan, "t50050 - Beta.navobj", "Table", 50050, 50051, "t50051 - Beta.navobj")
	assertActionCount(t, plan, 1)

	caseCfg := config.Default()
	caseCfg.FileNaming.Template = "{prefix}{id} - {name}.navobj"
	casePlan := BuildPlan(caseCfg, nil, []Incoming{
		{RelPath: "t50050 - Alpha.navobj", ObjectType: "Table", ID: 50050, ObjectName: "Alpha", IsNew: true},
		{RelPath: "t50050 - Beta.NAVOBJ", ObjectType: "Table", ID: 50050, ObjectName: "Beta", IsNew: true},
	})
	assertAction(t, casePlan, "t50050 - Beta.NAVOBJ", "Table", 50050, 50051, "t50051 - Beta.NAVOBJ")
}

func TestBaselineFromPathsUsesConfiguredExtensionAndHeader(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"t50050 - Standard.navobj": "OBJECT Table 50050 Standard\n{\n}\n",
		"custom name.navobj":       "OBJECT Table 50051 Nonstandard\n{\n}\n",
		"ignored.cal":              "OBJECT Table 50052 Ignored CAL\n{\n}\n",
		"ignored.txt":              "OBJECT Table 50053 Ignored TXT\n{\n}\n",
		"backup.navobj.bak":        "OBJECT Table 50054 Backup\n{\n}\n",
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	paths := make([]string, 0, len(files))
	for name := range files {
		paths = append(paths, name)
	}
	naming := config.Default().FileNaming
	naming.Template = "{prefix}{id} - {name}.navobj"
	baseline := baselineFromPaths(dir, "", paths, naming, nil)
	got := make(map[string]BaselineObject, len(baseline))
	for _, b := range baseline {
		got[b.Path] = b
	}
	if len(got) != 2 {
		t.Fatalf("baseline = %+v, want only the two .navobj files", baseline)
	}
	standard := got["t50050 - Standard.navobj"]
	if standard.ObjectType != "Table" || standard.ID != 50050 {
		t.Fatalf("standard baseline = %+v", standard)
	}
	nonstandard := got["custom name.navobj"]
	if nonstandard.ObjectType != "Table" || nonstandard.ID != 50051 {
		t.Fatalf("non-standard baseline must come from its header, got %+v", nonstandard)
	}

	defaultNaming := config.Default().FileNaming
	defaultBaseline := baselineFromPaths(dir, "", []string{"ignored.cal", "ignored.txt", "custom name.navobj"}, defaultNaming, nil)
	if len(defaultBaseline) != 1 || defaultBaseline[0].Path != "ignored.txt" {
		t.Fatalf("default baseline = %+v, want only the .txt file", defaultBaseline)
	}
}

func forEachPermutation(n int, fn func(perm []int)) {
	perm := make([]int, n)
	for i := range perm {
		perm[i] = i
	}
	var rec func(k int)
	rec = func(k int) {
		if k == n {
			fn(perm)
			return
		}
		for i := k; i < n; i++ {
			perm[k], perm[i] = perm[i], perm[k]
			rec(k + 1)
			perm[k], perm[i] = perm[i], perm[k]
		}
	}
	rec(0)
}
