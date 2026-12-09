package uniqueness

import (
	"testing"

	"prereviewcal/internal/config"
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
