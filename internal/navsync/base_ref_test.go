package navsync

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"prereviewcal/internal/gitdiff"
)

func TestAutoBaseRefGitSnapshots(t *testing.T) {
	ctx := context.Background()
	repo := navsyncInitRepo(t)
	navsyncWriteFile(t, repo, "README", "base")
	base := navsyncCommitAll(t, repo, "base")
	git := func(args ...string) { t.Helper(); navsyncGit(t, repo, args...) }
	git("branch", "-m", "main")
	git("switch", "-c", "feature")
	navsyncWriteFile(t, repo, "README", "feature")
	head := navsyncCommitAll(t, repo, "feature")
	git("tag", "main", head)

	check := func(workspace, requested, ref, sha string) {
		t.Helper()
		got, err := ReadIdentity(ctx, workspace, requested)
		if err != nil || got.BaseRef != ref || got.BaseTipSHA != sha {
			t.Fatalf("ref %q: %+v, %v, want %s at %s", requested, got, err, ref, sha)
		}
	}
	// No remote metadata. Prefer the actual branch over the same-named tag.
	check(repo, "", "main", base)
	git("branch", "master", head)
	if _, err := ReadIdentity(ctx, repo, ""); !errors.Is(err, gitdiff.ErrNavBaseRef) {
		t.Fatalf("ambiguous default branch: %v", err)
	}
	git("update-ref", "refs/remotes/origin/release/stable", head)
	git("symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/release/stable")
	check(repo, "", "origin/release/stable", head)
	check(repo, "refs/heads/main", "refs/heads/main", base)
	git("branch", "release/stable", base)
	check(repo, "", "release/stable", base)
	linked := filepath.Join(t.TempDir(), "linked")
	git("worktree", "add", "--detach", linked, head)
	check(linked, "", "release/stable", base)
	full, err := ReadGit(ctx, linked, "", navsyncNaming())
	if err != nil || full.BaseRef != "release/stable" || full.BaseTipSHA != base {
		t.Fatalf("full snapshot: %+v, %v", full, err)
	}
}

func TestAutoBaseRefPlanAndDeployment(t *testing.T) {
	s, db, k, _ := setupSync(t)
	ctx := context.Background()
	repo := s.opts.Workspace
	for _, name := range []string{"main", "master"} {
		navsyncGit(t, repo, "update-ref", "refs/remotes/origin/"+name, "HEAD")
	}
	setDefault := func(name string) {
		navsyncGit(t, repo, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/"+name)
	}
	navsyncGit(t, repo, "branch", "main")
	setDefault("main")
	status, err := s.Status(ctx)
	if err != nil || status.BaseRef != "main" {
		t.Fatal(status, err)
	}
	req := Request{Mode: Import, Keys: []key{k}}
	p, err := s.Plan(ctx, req)
	if err != nil || !p.CanApply || p.BaseRef != "main" || p.Request.BaseRef != "" {
		t.Fatal(p, err)
	}
	// Even a switch to an identical commit changes the reviewed base.
	setDefault("master")
	_, err = s.Apply(ctx, p.PlanID)
	requireCode(t, err, "PLAN_STALE")
	if len(db.writes) != 0 {
		t.Fatal(db.writes)
	}
	setDefault("main")
	s.opts.Config.NavSync.BaseRef = "master"
	status, err = s.Status(ctx)
	if err != nil || status.BaseRef != "master" {
		t.Fatal(status, err)
	}
	req.BaseRef = "feature"
	list, err := s.List(ctx, req)
	if err != nil || list.BaseRef != "feature" {
		t.Fatal(list, err)
	}
	s.opts.Config.NavSync.BaseRef = "missing"
	_, err = s.Status(ctx)
	requireCode(t, err, "BASE_REF_UNAVAILABLE")
	s.opts.Config.NavSync.BaseRef = ""
	p, err = s.Plan(ctx, Request{Mode: Restore, Keys: []key{k}})
	if err != nil || !p.CanApply || p.BaseRef != "main" {
		t.Fatal(p, err)
	}
	applyOK(t, s, p)
	setDefault("master")
	status, err = s.Status(ctx)
	if err != nil || status.BaseRef != "master" || status.DBBranch != "main" {
		t.Fatal(status, err)
	}
	if _, deployed, err := DeploymentBranch(repo, s.opts.Config); err != nil || deployed != "main" {
		t.Fatalf("compileOnSave branch = %q, %v", deployed, err)
	}
}

func TestAutoBaseRefStackedBranches(t *testing.T) {
	s, db, fromA, _ := setupSync(t)
	repo := s.opts.Workspace
	navsyncGit(t, repo, "branch", "-m", "master", "main")
	navsyncGit(t, repo, "branch", "-m", "A")
	navsyncCommitAll(t, repo, "edit in A")
	navsyncGit(t, repo, "switch", "-c", "B")
	add := func(id int, name string) key {
		k := key{Type: "Codeunit", ID: id}
		path := s.opts.Config.FileNaming.FormatFilename(k.Type, k.ID, name)
		navsyncWriteFile(t, repo, path, navsyncObject(k.Type, k.ID, name, name))
		navsyncCommitAll(t, repo, "add "+name)
		return k
	}
	fromB := add(50001, "In B")
	navsyncGit(t, repo, "switch", "main")
	add(50002, "Only in main")
	navsyncGit(t, repo, "switch", "B")

	ctx := context.Background()
	for _, ref := range []string{"A", "", "main"} {
		p, err := s.Plan(ctx, Request{Mode: Import, AllEligible: true, BaseRef: ref})
		if err != nil || !p.CanApply || p.Branch != "B" {
			t.Fatal(p, err)
		}
		if ref == "A" {
			if p.BaseRef != "A" || len(p.Actions) != 1 || p.Actions[0].Key != fromB {
				t.Fatal(p)
			}
			continue
		}
		if p.BaseRef != "main" || len(p.Actions) != 2 || p.Actions[0].Key != fromA || p.Actions[1].Key != fromB {
			t.Fatal(p)
		}
		if ref == "main" {
			applyOK(t, s, p)
			if len(db.texts) != 2 || db.texts[fromA] == "" || db.texts[fromB] == "" {
				t.Fatal(db.texts)
			}
		}
	}
}

// restartService models a new process: same options and store, fresh Service.
func restartService(t *testing.T, s *Service, db *memDB) *Service {
	t.Helper()
	r, err := New(s.opts)
	if err != nil {
		t.Fatal(err)
	}
	r.db = db
	return r
}

func TestBaseSelectionOverProjectConfig(t *testing.T) {
	s, db, _, _ := setupSync(t)
	ctx := context.Background()
	repo := s.opts.Workspace
	s.opts.Config.NavSync.BaseRef = "refs/heads/missing"
	masterSHA := strings.TrimSpace(navsyncGit(t, repo, "rev-parse", "master"))
	before, err := s.store.load()
	if err != nil {
		t.Fatal(err)
	}

	// The unresolvable project base fails the default query and is never replaced.
	_, err = s.StatusWith(ctx, Base{})
	requireCode(t, err, "BASE_REF_UNAVAILABLE")
	_, err = s.Status(ctx)
	requireCode(t, err, "BASE_REF_UNAVAILABLE")

	auto, err := s.StatusWith(ctx, Base{Auto: true})
	if err != nil || auto.BaseRef != "master" || auto.BaseTipSHA != masterSHA {
		t.Fatal(auto, err)
	}
	explicit, err := s.StatusWith(ctx, Base{Ref: "refs/heads/master"})
	if err != nil || explicit.BaseRef != "refs/heads/master" || explicit.BaseTipSHA != masterSHA {
		t.Fatal(explicit, err)
	}
	_, err = s.StatusWith(ctx, Base{Ref: "refs/heads/nope"})
	requireCode(t, err, "BASE_REF_UNAVAILABLE")
	_, err = s.StatusWith(ctx, Base{Auto: true, Ref: "master"})
	requireCode(t, err, "INVALID_REQUEST")

	after, err := s.store.load()
	if err != nil || after.Revision != before.Revision || len(db.writes) != 0 {
		t.Fatalf("read-only queries changed state: revision %d -> %d, writes %v, %v", before.Revision, after.Revision, db.writes, err)
	}
	if s.opts.Config.NavSync.BaseRef != "refs/heads/missing" {
		t.Fatalf("project baseRef changed to %q", s.opts.Config.NavSync.BaseRef)
	}
}

func TestAutoBasePlanSurvivesRestartWithoutConfigChange(t *testing.T) {
	s, db, k, _ := setupSync(t)
	ctx := context.Background()
	s.opts.Config.NavSync.BaseRef = "refs/heads/missing"
	p, err := s.Plan(ctx, Request{Mode: Import, Keys: []key{k}, AutoBase: true})
	if err != nil || !p.CanApply || p.BaseRef != "master" || p.BaseFullRef != "refs/heads/master" || !p.Request.AutoBase || p.Request.BaseRef != "" {
		t.Fatal(p, err)
	}
	res := applyOK(t, restartService(t, s, db), p)
	if res.Status != "succeeded" || len(db.writes) == 0 {
		t.Fatal(res, db.writes)
	}
}

func TestAutoBasePlanStaleWhenDetectedBaseChanges(t *testing.T) {
	s, db, k, _ := setupSync(t)
	ctx := context.Background()
	repo := s.opts.Workspace
	p, err := s.Plan(ctx, Request{Mode: Import, Keys: []key{k}, AutoBase: true})
	if err != nil || !p.CanApply || p.BaseRef != "master" {
		t.Fatal(p, err)
	}
	// The same commit under a new name is a different reviewed base.
	navsyncGit(t, repo, "branch", "-m", "master", "main")
	_, err = restartService(t, s, db).Apply(ctx, p.PlanID)
	requireCode(t, err, "PLAN_STALE")
	if len(db.writes) != 0 {
		t.Fatal(db.writes)
	}
}

func TestExplicitBasePlanStaleWhenRefDeleted(t *testing.T) {
	s, db, k, _ := setupSync(t)
	ctx := context.Background()
	repo := s.opts.Workspace
	p, err := s.Plan(ctx, Request{Mode: Import, Keys: []key{k}, BaseRef: "refs/heads/master"})
	if err != nil || !p.CanApply || p.BaseRef != "refs/heads/master" || p.Request.BaseRef != "refs/heads/master" {
		t.Fatal(p, err)
	}
	navsyncGit(t, repo, "update-ref", "-d", "refs/heads/master")
	_, err = restartService(t, s, db).Apply(ctx, p.PlanID)
	requireCode(t, err, "PLAN_STALE")
	if len(db.writes) != 0 {
		t.Fatal(db.writes)
	}
}

func TestRestoreRecordsKeepRemoteAndLocalBaseApart(t *testing.T) {
	s, _, k, _ := setupSync(t)
	ctx := context.Background()
	repo := s.opts.Workspace
	navsyncGit(t, repo, "update-ref", "refs/remotes/origin/master", "master")
	p, err := s.Plan(ctx, Request{Mode: Restore, Keys: []key{k}, BaseRef: "refs/remotes/origin/master"})
	if err != nil || !p.CanApply || p.BaseRef != "refs/remotes/origin/master" || p.BaseFullRef != "refs/remotes/origin/master" {
		t.Fatal(p, err)
	}
	applyOK(t, s, p)
	branch, dbBranch, err := DeploymentBranch(repo, s.opts.Config)
	if err != nil || branch != "feature" || dbBranch != "refs/remotes/origin/master" {
		t.Fatalf("after remote restore: branch %q, dbBranch %q, %v", branch, dbBranch, err)
	}
	// A local branch with the same short name must not inherit the remote base.
	navsyncGit(t, repo, "branch", "origin/master", "HEAD")
	navsyncGit(t, repo, "switch", "origin/master")
	branch, dbBranch, err = DeploymentBranch(repo, s.opts.Config)
	if err != nil || branch != "origin/master" || dbBranch == branch {
		t.Fatalf("local origin/master matched the remote restore: branch %q, dbBranch %q, %v", branch, dbBranch, err)
	}
}

func TestRestoreFromLocalBaseGuardsCompileOnSave(t *testing.T) {
	s, _, k, _ := setupSync(t)
	ctx := context.Background()
	repo := s.opts.Workspace
	p, err := s.Plan(ctx, Request{Mode: Restore, Keys: []key{k}, BaseRef: "refs/heads/master"})
	if err != nil || !p.CanApply || p.BaseRef != "refs/heads/master" || p.BaseFullRef != "refs/heads/master" {
		t.Fatal(p, err)
	}
	applyOK(t, s, p)
	branch, dbBranch, err := DeploymentBranch(repo, s.opts.Config)
	if err != nil || branch != "feature" || dbBranch != "master" {
		t.Fatalf("on feature after local restore: branch %q, dbBranch %q, %v", branch, dbBranch, err)
	}
	navsyncGit(t, repo, "switch", "master")
	// A tag must not change the local branch label to "heads/master".
	navsyncGit(t, repo, "tag", "master")
	identity, err := ReadIdentity(ctx, repo, "")
	if err != nil || identity.Branch != "master" || identity.BaseFullRef != "refs/heads/master" {
		t.Fatal(identity, err)
	}
	branch, dbBranch, err = DeploymentBranch(repo, s.opts.Config)
	if err != nil || branch != "master" || dbBranch != "master" {
		t.Fatalf("on master after local restore: branch %q, dbBranch %q, %v", branch, dbBranch, err)
	}
}

func TestListBaseRefsServiceCatalog(t *testing.T) {
	s, _, _, _ := setupSync(t)
	repo := s.opts.Workspace
	navsyncGit(t, repo, "branch", "A", "master")
	navsyncGit(t, repo, "update-ref", "refs/remotes/origin/master", "master")
	navsyncGit(t, repo, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/master")
	got, err := ListBaseRefs(context.Background(), repo, "refs/heads/gone")
	want := BaseRefs{ConfiguredRef: "refs/heads/gone", AutoRef: "master", Branches: []BaseRefOption{
		{Ref: "refs/heads/A", Name: "A"},
		{Ref: "refs/heads/feature", Name: "feature"},
		{Ref: "refs/heads/master", Name: "master"},
		{Ref: "refs/remotes/origin/master", Name: "origin/master", Remote: true},
	}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("ListBaseRefs = %+v, %v; want %+v", got, err, want)
	}
	if _, err := ListBaseRefs(context.Background(), t.TempDir(), ""); err == nil {
		t.Fatal("ListBaseRefs succeeded outside a repository")
	}
}
