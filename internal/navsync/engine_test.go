package navsync

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/finsql"
)

type memDB struct {
	meta   map[key]finsql.ObjectStatus
	texts  map[key]string
	writes []string
	fail   key
}

func (d *memDB) Statuses(context.Context) (map[key]finsql.ObjectStatus, error) { return d.meta, nil }
func (d *memDB) ExportObject(_ context.Context, typ string, id int) (string, error) {
	return d.texts[key{Type: typ, ID: id}], nil
}
func (d *memDB) ValidateSnapshot(string, key, bool) error { return nil }
func (d *memDB) ImportSnapshot(_ context.Context, k key, text string, m bool) (finsql.Result, error) {
	d.writes = append(d.writes, "import "+objectID(k))
	d.texts[k] = text
	d.meta[k] = finsql.ObjectStatus{Name: "Demo", Type: k.Type, ID: k.ID, Modified: m, RowVersion: fmt.Sprint(len(d.writes))}
	return finsql.Result{OK: true}, nil
}
func (d *memDB) CompileExisting(_ context.Context, k key) (finsql.Result, error) {
	d.writes = append(d.writes, "compile "+objectID(k))
	st := d.meta[k]
	st.Compiled = d.fail != k
	st.RowVersion = fmt.Sprint(len(d.writes))
	d.meta[k] = st
	return finsql.Result{OK: st.Compiled}, nil
}
func setupSync(t *testing.T) (*Service, *memDB, key, string) {
	t.Helper()
	t.Setenv("PREREVIEWCAL_NAV_DATA_DIR", t.TempDir())
	dir := navsyncInitRepo(t)
	cfg := config.Default()
	cfg.Finsql.ServerName = "db"
	cfg.Finsql.Database = "test"
	k := key{Type: "Codeunit", ID: 50000}
	rel := cfg.FileNaming.FormatFilename(k.Type, k.ID, "Demo")
	navsyncWriteFile(t, dir, rel, navsyncObject(k.Type, k.ID, "Demo", "master"))
	navsyncCommitAll(t, dir, "base")
	navsyncGit(t, dir, "switch", "-c", "feature")
	navsyncWriteFile(t, dir, rel, navsyncObject(k.Type, k.ID, "Demo", "branch"))
	svc, err := New(Options{Workspace: dir, Config: cfg, Owner: "test", Access: Full, Authorize: func(Plan) bool { return true }})
	if err != nil {
		t.Fatal(err)
	}
	db := &memDB{meta: map[key]finsql.ObjectStatus{}, texts: map[key]string{}}
	svc.db = db
	return svc, db, k, rel
}
func TestSyncLifecycle(t *testing.T) {
	s, d, k, path := setupSync(t)
	ctx := context.Background()
	run := func(r Request) Result {
		t.Helper()
		before := len(d.writes)
		p, err := s.Plan(ctx, r)
		if err != nil || !p.CanApply || len(d.writes) != before {
			t.Fatal(p, err)
		}
		res, err := s.Apply(ctx, p.PlanID)
		if err != nil || res.Status != "succeeded" || res.Succeeded != 1 || res.Failed != 0 {
			t.Fatal(res, err)
		}
		return res
	}
	res := run(Request{Mode: Import, AllEligible: true})
	again, err := s.Apply(ctx, res.PlanID)
	if err != nil || again.Status != "succeeded" || !d.meta[k].Modified || !reflect.DeepEqual(d.writes, []string{"import Codeunit-50000", "compile Codeunit-50000"}) {
		t.Fatal(again, err, d.writes)
	}
	run(Request{Mode: Restore, Keys: []key{k}})
	if d.meta[k].Modified || d.texts[k] != navsyncObject(k.Type, k.ID, "Demo", "master") {
		t.Fatal(d)
	}
	local, err := os.ReadFile(filepath.Join(s.opts.Workspace, path))
	if err != nil || string(local) != navsyncObject(k.Type, k.ID, "Demo", "branch") {
		t.Fatal(string(local), err)
	}
	run(Request{Mode: Import, Keys: []key{k}})
	_, _ = d.ImportSnapshot(ctx, k, navsyncObject(k.Type, k.ID, "Demo", "C/SIDE"), true)
	res = run(Request{Mode: Export, Keys: []key{k}})
	local, err = os.ReadFile(filepath.Join(s.opts.Workspace, path))
	if err != nil || string(local) != d.texts[k] || !res.Steps[0].BackedUp {
		t.Fatal(res, string(local), err)
	}
}

func TestRefuseStaleAndUnapproved(t *testing.T) {
	s, d, k, path := setupSync(t)
	ctx := context.Background()
	if _, err := s.Plan(ctx, Request{Mode: Import}); err == nil {
		t.Fatal("empty selection")
	}
	p, err := s.Plan(ctx, Request{Mode: Import, Keys: []key{k}})
	if err != nil || !p.CanApply {
		t.Fatal(err, p)
	}
	for _, code := range []string{"ACCESS_DENIED", "APPROVAL_REQUIRED", "PLAN_STALE"} {
		switch code {
		case "ACCESS_DENIED":
			s.opts.Access = ReadOnly
		case "APPROVAL_REQUIRED":
			s.opts.Access = Full
			s.opts.Authorize = nil
		case "PLAN_STALE":
			s.opts.Authorize = func(Plan) bool { return true }
			navsyncWriteFile(t, s.opts.Workspace, path, navsyncObject(k.Type, k.ID, "Demo", "other"))
		}
		_, err = s.Apply(ctx, p.PlanID)
		if e, ok := err.(*Error); !ok || e.Code != code || len(d.writes) != 0 {
			t.Fatalf("want %s, got %v, %v", code, err, d.writes)
		}
	}
}
func TestPartialCompileAndConflict(t *testing.T) {
	s, d, k, _ := setupSync(t)
	ctx := context.Background()
	other := key{Type: "Codeunit", ID: 50001}
	navsyncWriteFile(t, s.opts.Workspace, "c50001 - Second.txt", navsyncObject(other.Type, other.ID, "Second", "next"))
	d.fail = other
	p, err := s.Plan(ctx, Request{Mode: Import, AllEligible: true})
	if err != nil || !p.CanApply {
		t.Fatal(p, err)
	}
	res, err := s.Apply(ctx, p.PlanID)
	if err != nil || res.Status != "partial" || res.Succeeded != 1 || res.Failed != 1 || res.Steps[1].Code != "COMPILE_FAILED" || !reflect.DeepEqual(d.writes, []string{"import Codeunit-50000", "import Codeunit-50001", "compile Codeunit-50000", "compile Codeunit-50001"}) {
		t.Fatal(res, d.writes, err)
	}
	_, _ = d.ImportSnapshot(ctx, k, navsyncObject(k.Type, k.ID, "Demo", "changed"), true)
	p, err = s.Plan(ctx, Request{Mode: Restore, Keys: []key{k}})
	if err != nil || p.CanApply || !p.Actions[0].Resolvable || p.Actions[0].Code != "DB_CHANGED" {
		t.Fatal(p, err)
	}
}

func TestSwitchRestoresOnlyPriorDeployment(t *testing.T) {
	s, d, k, _ := setupSync(t)
	ctx := context.Background()
	navsyncCommitAll(t, s.opts.Workspace, "orders")
	p, err := s.Plan(ctx, Request{Mode: Import, AllEligible: true})
	if err != nil {
		t.Fatal(err)
	}
	if out, err := s.Apply(ctx, p.PlanID); err != nil || out.Status != "succeeded" {
		t.Fatal(out, err)
	}
	other := filepath.Join(t.TempDir(), "other")
	navsyncGit(t, s.opts.Workspace, "worktree", "add", "-b", "payments", other, "master")
	newKey := key{Type: "Codeunit", ID: 50001}
	navsyncWriteFile(t, other, "c50001 - Second.txt", navsyncObject(newKey.Type, newKey.ID, "Second", "payments"))
	opt := s.opts
	opt.Workspace = other
	target, err := New(opt)
	if err != nil {
		t.Fatal(err)
	}
	target.db = d
	if branch, dbBranch, err := DeploymentBranch(other, opt.Config); err != nil || branch != "payments" || dbBranch != "feature" {
		t.Fatal(branch, dbBranch, err)
	}
	r := Request{Mode: Switch, AllEligible: true}
	p, err = target.Plan(ctx, r)
	if err != nil || !p.CanApply || len(p.Actions) != 2 || p.Actions[0].Action != "restore" || p.Actions[1].Action != "import" {
		t.Fatal(p, err)
	}
	meta := d.meta[k]
	meta.RowVersion = "3"
	d.meta[k] = meta
	if _, err = target.Apply(ctx, p.PlanID); err == nil || err.(*Error).Code != "PLAN_STALE" || len(d.writes) != 2 {
		t.Fatal(d.writes, err)
	}
	p, err = target.Plan(ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	result, err := target.Apply(ctx, p.PlanID)
	if err != nil || result.Succeeded != 2 || d.meta[k].Modified || !d.meta[newKey].Modified {
		t.Fatal(result, err)
	}
	if _, dbBranch, err := DeploymentBranch(other, opt.Config); err != nil || dbBranch != "payments" {
		t.Fatal(dbBranch, err)
	}
	if _, err := s.GetPlan(p.PlanID); err == nil || err.(*Error).Code != "ACCESS_DENIED" {
		t.Fatal(err)
	}
}

func TestUnknownHistoryRequiresPerKeyDecision(t *testing.T) {
	s, d, k, _ := setupSync(t)
	ctx := context.Background()
	_, _ = d.ImportSnapshot(ctx, k, navsyncObject(k.Type, k.ID, "Demo", "remote"), true)
	r := Request{Mode: Import, Keys: []key{k}}
	p, err := s.Plan(ctx, r)
	if err != nil || p.CanApply || p.PlanID != "" || !p.Actions[0].Resolvable || p.Actions[0].Code != "UNKNOWN_HISTORY" {
		t.Fatal(p, err)
	}
	r.Resolve = []key{k}
	p, err = s.Plan(ctx, r)
	if err != nil || !p.CanApply {
		t.Fatal(p, err)
	}
	s.opts.Guard = func(string) error { return os.ErrPermission }
	if _, err = s.Apply(ctx, p.PlanID); err == nil || err.(*Error).Code != "PLAN_STALE" || len(d.writes) != 1 {
		t.Fatal(err, d.writes)
	}
	s.opts.Guard = nil
	res, err := s.Apply(ctx, p.PlanID)
	if err != nil || res.Succeeded != 1 || !res.Steps[0].BackedUp {
		t.Fatal(res, err)
	}
	r = Request{Mode: Backup, BackupID: p.PlanID, Keys: []key{k}, Resolve: []key{k}}
	p, err = s.Plan(ctx, r)
	if err != nil || !p.CanApply {
		t.Fatal(p, err)
	}
	if res, err = s.Apply(ctx, p.PlanID); err != nil || res.Succeeded != 1 || d.texts[k] != navsyncObject(k.Type, k.ID, "Demo", "remote") {
		t.Fatal(res, err)
	}
}

func TestSwitchAdoptsMatchingObjectWithoutImport(t *testing.T) {
	s, d, k, path := setupSync(t)
	ctx := context.Background()
	local := navsyncObject(k.Type, k.ID, "Demo", "branch")
	_, _ = d.ImportSnapshot(ctx, k, local, true)
	_, _ = d.CompileExisting(ctx, k)
	d.writes = nil
	p, err := s.Plan(ctx, Request{Mode: Switch, AllEligible: true})
	if err != nil || !p.CanApply || len(p.Actions) != 1 || p.Actions[0].Action != "track" || p.Actions[0].Compile {
		t.Fatal(p, err)
	}
	result, err := s.Apply(ctx, p.PlanID)
	if err != nil || result.Status != "succeeded" || len(d.writes) != 0 || result.Steps[0].BackedUp {
		t.Fatal(result, d.writes, err)
	}
	branch, db, err := DeploymentBranch(s.opts.Workspace, s.opts.Config)
	if branch != "feature" || db != "feature" || err != nil {
		t.Fatal(branch, db, err)
	}
	navsyncWriteFile(t, s.opts.Workspace, path, navsyncObject(k.Type, k.ID, "Demo", "local"))
	_, _ = d.ImportSnapshot(ctx, k, navsyncObject(k.Type, k.ID, "Demo", "remote"), true)
	p, err = s.Plan(ctx, Request{Mode: Import, AllEligible: true})
	if err != nil || p.CanApply || p.Actions[0].Code != "CONFLICT" {
		t.Fatal(p, err)
	}
}

func TestClearModifiedRequiresEqualText(t *testing.T) {
	s, d, k, _ := setupSync(t)
	ctx := context.Background()
	r := Request{Mode: ClearModified, Keys: []key{k}, Resolve: []key{k}}
	_, _ = d.ImportSnapshot(ctx, k, navsyncObject(k.Type, k.ID, "Demo", "remote"), true)
	p, err := s.Plan(ctx, r)
	if err != nil || p.CanApply || p.Actions[0].Resolvable || p.Actions[0].Code != "CONFLICT" || !d.meta[k].Modified {
		t.Fatal(p, err)
	}
	_, _ = d.ImportSnapshot(ctx, k, navsyncObject(k.Type, k.ID, "Demo", "branch"), true)
	p, err = s.Plan(ctx, r)
	if err != nil || !p.CanApply || *p.Actions[0].Modified {
		t.Fatal(p, err)
	}
	result, err := s.Apply(ctx, p.PlanID)
	if err != nil || result.Status != "succeeded" || !d.meta[k].Compiled || d.meta[k].Modified || !result.Steps[0].BackedUp {
		t.Fatal(result, err)
	}
}

func TestChangedBaselineIsSavedOnlyByApply(t *testing.T) {
	s, db, k, _ := setupSync(t)
	ctx := context.Background()
	other := key{Type: "Codeunit", ID: 50002}
	meta := finsql.ObjectStatus{Type: other.Type, ID: other.ID, Name: "Other", Modified: true, Compiled: true, RowVersion: "10"}
	db.meta[other] = meta
	// No text available: a blind plan must not launch an export for unknown history.
	p, err := s.Plan(ctx, Request{Mode: Changed, AllEligible: true})
	if err != nil || p.CanApply || len(p.Actions) != 1 || p.Actions[0].Code != "UNKNOWN_HISTORY" || !p.Actions[0].OutsideBranch {
		t.Fatal(p, err)
	}
	p, err = s.Plan(ctx, Request{Mode: Import, Keys: []key{k}})
	if err != nil || !p.CanApply || !p.Actions[0].IndexDiff {
		t.Fatal(p, err)
	}
	st, err := s.store.load()
	if err != nil || st.Baseline != nil {
		t.Fatal(st, err)
	}
	res, err := s.Apply(ctx, p.PlanID)
	if err != nil || res.Status != "succeeded" {
		t.Fatal(res, err)
	}
	p, err = s.List(ctx, Request{Mode: Changed})
	if err != nil || len(p.Actions) != 0 {
		t.Fatal(p, err)
	}
	meta.RowVersion = "11"
	db.meta[other] = meta
	p, err = s.List(ctx, Request{Mode: Changed})
	if err != nil || len(p.Actions) != 1 || p.Actions[0].Key != other || !p.Actions[0].OutsideBranch {
		t.Fatal(p, err)
	}
}
