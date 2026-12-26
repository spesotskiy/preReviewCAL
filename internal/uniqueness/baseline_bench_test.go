package uniqueness

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"prereviewcal/internal/config"
)

// This file provides permanent, reproducible offline benchmarks for the
// CAL040 baseline cost (Wave 0 / A2 part 1 in
// docs/ARCHITECTURE_ACTION_PLAN.md):
//
//	BenchmarkCAL040BaselineWorktree  (50objs / 200objs)
//	BenchmarkCAL040BaselineGitRef    (50objs / 200objs)
//	BenchmarkCAL040BuildPlan         (batch over a 200-object baseline)
//
// Each benchmark builds a synthetic git repository in a temp dir (skipped
// when git is unavailable in PATH) containing N committed NAV objects across
// Table/Codeunit/Page/Report. Only exec.Command("git", ...) is used, so the
// fixtures work on Windows and Linux without bash.

var cal040BenchTypes = []string{"Table", "Codeunit", "Page", "Report"}

// cal040BenchFileName names the i-th synthetic object (0-based) of the
// given type. IDs are unique per type and start at 50000.
func cal040BenchObject(naming config.FileNamingConfig, objectType string, perTypeIndex int) (fileName, relPath string, id int) {
	id = 50000 + perTypeIndex
	name := fmt.Sprintf("Bench %s %d", objectType, perTypeIndex)
	fileName = naming.FormatFilename(objectType, id, name)
	return fileName, fileName, id
}

// writeCAL040BenchRepo creates a temp git repo with n committed synthetic
// NAV objects cycling Table/Codeunit/Page/Report and returns the repo dir
// plus the expected baseline claims in generation order.
func writeCAL040BenchRepo(tb testing.TB, n int) (string, []BaselineObject) {
	tb.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		tb.Skipf("git is not available in PATH: %v", err)
	}
	dir := tb.TempDir()
	runGitBench(tb, dir, "init", "-q")

	cfg := config.Default()
	perType := map[string]int{}
	baseline := make([]BaselineObject, 0, n)
	for i := 0; i < n; i++ {
		objectType := cal040BenchTypes[i%len(cal040BenchTypes)]
		idx := perType[objectType]
		perType[objectType]++
		fileName, relPath, id := cal040BenchObject(cfg.FileNaming, objectType, idx)
		content := fmt.Sprintf("OBJECT %s %d Bench %s %d\r\n{\r\n}\r\n", objectType, id, objectType, idx)
		if err := os.WriteFile(filepath.Join(dir, fileName), []byte(content), 0o644); err != nil {
			tb.Fatalf("write bench object %q: %v", fileName, err)
		}
		baseline = append(baseline, BaselineObject{ObjectType: objectType, ID: id, Path: relPath})
	}

	runGitBench(tb, dir, "add", "-A")
	runGitBench(tb, dir, "-c", "user.name=Bench", "-c", "user.email=bench@example.invalid",
		"-c", "commit.gpgsign=false", "commit", "-q", "-m", "baseline")
	return dir, baseline
}

func runGitBench(tb testing.TB, dir string, args ...string) {
	tb.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		tb.Fatalf("git %s failed: %v (%s)", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
}

// cal040BenchIncoming builds a deterministic incoming batch over baseline:
// the first nCollide baseline claims are re-claimed by new files under
// different names (forcing renumbers), followed by nFree brand-new objects
// with free IDs (50200+, unique per type).
func cal040BenchIncoming(cfg *config.Config, baseline []BaselineObject, nCollide, nFree int) []Incoming {
	incoming := make([]Incoming, 0, nCollide+nFree)
	for i := 0; i < nCollide; i++ {
		b := baseline[i]
		relPath := cfg.FileNaming.FormatFilename(b.ObjectType, b.ID, fmt.Sprintf("Collide %d", i))
		incoming = append(incoming, Incoming{
			RelPath:    relPath,
			ObjectType: b.ObjectType,
			ID:         b.ID,
			ObjectName: fmt.Sprintf("Collide %d", i),
			IsNew:      true,
			HeaderLine: 1,
		})
	}
	perType := map[string]int{}
	for i := 0; i < nFree; i++ {
		objectType := cal040BenchTypes[i%len(cal040BenchTypes)]
		idx := perType[objectType]
		perType[objectType]++
		id := 50200 + idx
		name := fmt.Sprintf("Free %d", i)
		relPath := cfg.FileNaming.FormatFilename(objectType, id, name)
		incoming = append(incoming, Incoming{
			RelPath:    relPath,
			ObjectType: objectType,
			ID:         id,
			ObjectName: name,
			IsNew:      true,
			HeaderLine: 1,
		})
	}
	return incoming
}

func BenchmarkCAL040BaselineWorktree(b *testing.B) {
	naming := config.Default().FileNaming
	for _, n := range []int{50, 200} {
		b.Run(fmt.Sprintf("%dobjs", n), func(b *testing.B) {
			dir, _ := writeCAL040BenchRepo(b, n)
			got := 0
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				baseline, err := BaselineFromWorktree(dir, naming, nil)
				if err != nil {
					b.Fatal(err)
				}
				if len(baseline) != n {
					b.Fatalf("BaselineFromWorktree = %d objects, want %d", len(baseline), n)
				}
				got = len(baseline)
			}
			b.ReportMetric(float64(got), "objs/op")
		})
	}
}

func BenchmarkCAL040BaselineGitRef(b *testing.B) {
	naming := config.Default().FileNaming
	for _, n := range []int{50, 200} {
		b.Run(fmt.Sprintf("%dobjs", n), func(b *testing.B) {
			dir, _ := writeCAL040BenchRepo(b, n)
			got := 0
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				baseline, err := BaselineFromGitRef(dir, "HEAD", naming)
				if err != nil {
					b.Fatal(err)
				}
				if len(baseline) != n {
					b.Fatalf("BaselineFromGitRef = %d objects, want %d", len(baseline), n)
				}
				got = len(baseline)
			}
			b.ReportMetric(float64(got), "objs/op")
		})
	}
}

func BenchmarkCAL040BuildPlan(b *testing.B) {
	cfg := config.Default()
	dir, want := writeCAL040BenchRepo(b, 200)
	baseline, err := BaselineFromGitRef(dir, "HEAD", cfg.FileNaming)
	if err != nil {
		b.Fatal(err)
	}
	if len(baseline) != len(want) {
		b.Fatalf("setup baseline = %d objects, want %d", len(baseline), len(want))
	}
	// 25 ID collisions against the baseline (each must be renumbered) plus
	// 25 free new objects (each must keep its ID): exactly 25 actions.
	const nCollide, nFree = 25, 25
	incoming := cal040BenchIncoming(cfg, baseline, nCollide, nFree)

	actions := 0
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		plan := BuildPlan(cfg, baseline, incoming)
		if len(plan.Conflicts) != 0 {
			b.Fatalf("unexpected conflicts: %+v", plan.Conflicts)
		}
		if len(plan.Actions) != nCollide {
			b.Fatalf("BuildPlan actions = %d, want %d colliding renumbers", len(plan.Actions), nCollide)
		}
		actions = len(plan.Actions)
	}
	b.ReportMetric(float64(actions), "actions/op")
}

// TestCAL040BaselineBenchFixture is the correctness gate for the CAL040
// bench fixture: exact baseline sizes and per-type counts from both the
// worktree and the git ref, an exact renumber for a new-object ID collision,
// no action for a free ID, and exactly one conflict (and no action) for a
// modified existing object colliding with the baseline.
func TestCAL040BaselineBenchFixture(t *testing.T) {
	cfg := config.Default()
	const n = 50
	dir, want := writeCAL040BenchRepo(t, n)
	if len(want) != n {
		t.Fatalf("fixture generation = %d objects, want %d", len(want), n)
	}
	// 50 objects cycling Table/Codeunit/Page/Report: residues 0 and 1 occur
	// 13 times (indices 0..48 and 1..49), residues 2 and 3 occur 12 times.
	wantPerType := map[string]int{"Table": 13, "Codeunit": 13, "Page": 12, "Report": 12}

	assertBaseline := func(label string, got []BaselineObject) {
		t.Helper()
		if len(got) != n {
			t.Fatalf("%s: baseline = %d objects, want exactly %d: %+v", label, len(got), n, got)
		}
		perType := map[string]int{}
		seen := map[string]bool{}
		for _, b := range got {
			perType[b.ObjectType]++
			key := b.ObjectType + "/" + fmt.Sprint(b.ID)
			if seen[key] {
				t.Fatalf("%s: duplicate baseline claim %s", label, key)
			}
			seen[key] = true
		}
		for objectType, cnt := range wantPerType {
			if perType[objectType] != cnt {
				t.Fatalf("%s: %s baseline count = %d, want exactly %d (all: %v)", label, objectType, perType[objectType], cnt, perType)
			}
		}
	}

	worktree, err := BaselineFromWorktree(dir, cfg.FileNaming, nil)
	if err != nil {
		t.Fatalf("BaselineFromWorktree: %v", err)
	}
	assertBaseline("worktree", worktree)

	gitRef, err := BaselineFromGitRef(dir, "HEAD", cfg.FileNaming)
	if err != nil {
		t.Fatalf("BaselineFromGitRef: %v", err)
	}
	assertBaseline("gitref", gitRef)

	baseline := gitRef

	// Collision, new object: Table 50000 is claimed by the baseline, whose
	// Table IDs run 50000..50012, so the new file renumbers to 50013 with
	// no conflict.
	collideRel := cfg.FileNaming.FormatFilename("Table", 50000, "Collide 0")
	plan := BuildPlan(cfg, baseline, []Incoming{
		{RelPath: collideRel, ObjectType: "Table", ID: 50000, ObjectName: "Collide 0", IsNew: true, HeaderLine: 1},
	})
	if len(plan.Conflicts) != 0 {
		t.Fatalf("new-object collision: unexpected conflicts: %+v", plan.Conflicts)
	}
	if len(plan.Actions) != 1 {
		t.Fatalf("new-object collision: actions = %d, want exactly 1: %+v", len(plan.Actions), plan.Actions)
	}
	act := plan.ActionFor(collideRel)
	if act == nil || act.ObjectType != "Table" || act.OldID != 50000 || act.NewID != 50013 {
		t.Fatalf("new-object collision: action = %+v, want Table 50000 -> 50013", act)
	}
	if wantName := cfg.FileNaming.FormatFilename("Table", 50013, "Collide 0"); act.NewFileName != wantName {
		t.Fatalf("new-object collision: NewFileName = %q, want %q", act.NewFileName, wantName)
	}

	// No collision: a free new ID keeps its ID — no actions, no conflicts.
	freeRel := cfg.FileNaming.FormatFilename("Table", 50100, "Free 0")
	plan = BuildPlan(cfg, baseline, []Incoming{
		{RelPath: freeRel, ObjectType: "Table", ID: 50100, ObjectName: "Free 0", IsNew: true, HeaderLine: 1},
	})
	if len(plan.Actions) != 0 || len(plan.Conflicts) != 0 {
		t.Fatalf("free new object: actions=%v conflicts=%v, want both empty", plan.Actions, plan.Conflicts)
	}

	// Negative case: an already-existing (non-new) object colliding with
	// the baseline ID under a different path is an unresolvable conflict in
	// the default error mode — exactly 1 conflict, 0 actions.
	conflictRel := cfg.FileNaming.FormatFilename("Table", 50000, "Modified Duplicate")
	plan = BuildPlan(cfg, baseline, []Incoming{
		{RelPath: conflictRel, ObjectType: "Table", ID: 50000, ObjectName: "Modified Duplicate", HeaderLine: 1},
	})
	if len(plan.Actions) != 0 {
		t.Fatalf("modified-object collision: actions = %v, want none", plan.Actions)
	}
	if len(plan.Conflicts) != 1 {
		t.Fatalf("modified-object collision: conflicts = %d, want exactly 1: %+v", len(plan.Conflicts), plan.Conflicts)
	}
	if plan.Conflicts[0].RelPath != conflictRel {
		t.Fatalf("modified-object collision: conflict path = %q, want %q", plan.Conflicts[0].RelPath, conflictRel)
	}
}
