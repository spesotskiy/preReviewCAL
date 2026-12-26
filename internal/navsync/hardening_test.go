package navsync

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"prereviewcal/internal/config"
	"prereviewcal/internal/finsql"
	"prereviewcal/internal/navlock"
)

// faultDB wraps memDB and lets a test inject failures or cancellation at the
// exact database boundary. statuses honors ctx like the real query does.
type faultDB struct {
	*memDB
	statuses    func(context.Context) error
	validate    func(key) error
	importHook  func(context.Context, key) error
	afterImport func(key)
	compileHook func(context.Context, key) error
}

func (f *faultDB) Statuses(ctx context.Context) (map[key]finsql.ObjectStatus, error) {
	if f.statuses != nil {
		if err := f.statuses(ctx); err != nil {
			return nil, err
		}
	}
	return f.memDB.Statuses(ctx)
}

func (f *faultDB) ValidateSnapshot(text string, k key, modified bool) error {
	if f.validate != nil {
		return f.validate(k)
	}
	return nil
}

func (f *faultDB) ImportSnapshot(ctx context.Context, k key, text string, modified bool) (finsql.Result, error) {
	if f.importHook != nil {
		if err := f.importHook(ctx, k); err != nil {
			return finsql.Result{}, err
		}
	}
	res, err := f.memDB.ImportSnapshot(ctx, k, text, modified)
	if f.afterImport != nil {
		f.afterImport(k)
	}
	return res, err
}

func (f *faultDB) CompileExisting(ctx context.Context, k key) (finsql.Result, error) {
	if f.compileHook != nil {
		if err := f.compileHook(ctx, k); err != nil {
			return finsql.Result{}, err
		}
	}
	return f.memDB.CompileExisting(ctx, k)
}

func setupFault(t *testing.T) (*Service, *faultDB, key, string) {
	t.Helper()
	s, d, k, path := setupSync(t)
	fd := &faultDB{memDB: d}
	s.db = fd
	return s, fd, k, path
}

func requireCode(t *testing.T, err error, code string) {
	t.Helper()
	e, ok := err.(*Error)
	if !ok || e.Code != code {
		t.Fatalf("error = %v, want code %s", err, code)
	}
}

func actionFor(t *testing.T, p Plan, k key) Action {
	t.Helper()
	for _, a := range p.Actions {
		if a.Key == k {
			return a
		}
	}
	t.Fatalf("no action for %v in %+v", k, p.Actions)
	return Action{}
}

func applyOK(t *testing.T, s *Service, p Plan) Result {
	t.Helper()
	if !p.CanApply {
		t.Fatalf("plan not applicable: %+v", p)
	}
	res, err := s.Apply(context.Background(), p.PlanID)
	if err != nil {
		t.Fatal(res, err)
	}
	return res
}

func branchOf(t *testing.T, s *Service) string {
	t.Helper()
	st, err := s.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return st.DBBranch
}

func TestSafePathRejectsWindowsAliasesAndLinks(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "objects", "codeunits"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "plain.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"objects/codeunits/COD50000.txt", ".github/workflows/ci.txt", "c50000 - Demo.txt", "objects/new/COD1.txt"} {
		if !safePath(root, rel) {
			t.Errorf("safePath(%q) rejected a valid path", rel)
		}
	}
	for _, rel := range []string{
		".git/config", ".git./config", ".git /config", "objects/.GIT./x.txt",
		"CON", "objects/NUL.txt", "objects/com1", "lpt9.log",
		"trailing./x.txt", "trailing /x.txt", "a*b.txt", "a?b.txt", "a:stream.txt",
		"./x.txt", "../x.txt", "plain.txt/child.txt", "objects",
	} {
		if safePath(root, rel) {
			t.Errorf("safePath(%q) accepted an unsafe path", rel)
		}
	}
	outside := t.TempDir()
	if err := makeDirLink(filepath.Join(root, "linked"), outside); err != nil {
		t.Skipf("directory links unavailable: %v", err)
	}
	if safePath(root, "linked/x.txt") {
		t.Fatal("linked directory accepted")
	}
}

func TestWriteExportRefusesLinkedDirectoryBeforeCreatingFolders(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	if err := makeDirLink(filepath.Join(root, "linked"), outside); err != nil {
		t.Skipf("directory links unavailable: %v", err)
	}
	s := &Service{opts: Options{Config: config.Default()}}
	k := key{Type: "Codeunit", ID: 1}
	p := &prepared{Plan: Plan{Status: Status{Workspace: root}}, source: map[key]string{k: "x"}}
	err := s.writeExport(p, Action{Key: k, Path: "linked/newdir/c1.txt", Action: "export", SourceHash: digest("x")})
	requireCode(t, err, "ACCESS_DENIED")
	if _, statErr := os.Stat(filepath.Join(outside, "newdir")); !os.IsNotExist(statErr) {
		t.Fatalf("directory created through a link: %v", statErr)
	}
}

func TestCompileOfChangedCSideTextIsNotClaimedByBranch(t *testing.T) {
	s, d, k, _ := setupSync(t)
	ctx := context.Background()
	p, err := s.Plan(ctx, Request{Mode: Import, Keys: []key{k}})
	if err != nil {
		t.Fatal(err)
	}
	applyOK(t, s, p)
	_, _ = d.ImportSnapshot(ctx, k, navsyncObject(k.Type, k.ID, "Demo", "C/SIDE"), true)
	p, err = s.Plan(ctx, Request{Mode: Compile, Keys: []key{k}})
	if err != nil {
		t.Fatal(err)
	}
	applyOK(t, s, p)

	st, err := s.store.load()
	if err != nil {
		t.Fatal(err)
	}
	if rec := st.Objects[objectID(k)]; rec.Source != "uncertain" || rec.Branch != "feature" {
		t.Fatalf("record after compile = %+v, want uncertain and branch preserved", rec)
	}
	p, err = s.Plan(ctx, Request{Mode: Import, AllEligible: true})
	if err != nil {
		t.Fatal(err)
	}
	if p.CanApply {
		t.Fatalf("import must not overwrite C/SIDE text: %+v", p)
	}
	if a := actionFor(t, p, k); a.Selected || a.Code != "DB_CHANGED" {
		t.Fatalf("action = %+v, want unselected DB_CHANGED", a)
	}
	if d.texts[k] != navsyncObject(k.Type, k.ID, "Demo", "C/SIDE") {
		t.Fatal("planning changed NAV text")
	}
}

func TestCompileKeepsTrackingForUnchangedObject(t *testing.T) {
	s, _, k, _ := setupSync(t)
	ctx := context.Background()
	p, err := s.Plan(ctx, Request{Mode: Import, Keys: []key{k}})
	if err != nil {
		t.Fatal(err)
	}
	applyOK(t, s, p)
	p, err = s.Plan(ctx, Request{Mode: Compile, Keys: []key{k}})
	if err != nil {
		t.Fatal(err)
	}
	applyOK(t, s, p)
	st, _ := s.store.load()
	if rec := st.Objects[objectID(k)]; rec.Source != "import" || rec.Branch != "feature" || rec.Repository == "" {
		t.Fatalf("record = %+v, want unchanged import tracking", rec)
	}
	if got := branchOf(t, s); got != "feature" {
		t.Fatalf("DBBranch = %q, want feature", got)
	}
}

func TestCompilingUntrackedObjectKeepsDBBranchUnknown(t *testing.T) {
	s, d, _, _ := setupSync(t)
	ctx := context.Background()
	other := key{Type: "Codeunit", ID: 50002}
	d.meta[other] = finsql.ObjectStatus{Name: "Other", Type: other.Type, ID: other.ID, RowVersion: "7"}
	d.texts[other] = navsyncObject(other.Type, other.ID, "Other", "db")
	p, err := s.Plan(ctx, Request{Mode: Compile, Keys: []key{other}})
	if err != nil {
		t.Fatal(err)
	}
	applyOK(t, s, p)
	st, _ := s.store.load()
	if _, ok := st.Objects[objectID(other)]; ok || len(st.Objects) != 0 {
		t.Fatalf("compile created ownership: %+v", st.Objects)
	}
	if got := branchOf(t, s); got != "unknown" {
		t.Fatalf("DBBranch = %q, want unknown", got)
	}
}

func TestRecoverSettlesInterruptedOperation(t *testing.T) {
	s, _, k, _ := setupSync(t)
	ctx := context.Background()
	p, err := s.Plan(ctx, Request{Mode: Import, Keys: []key{k}})
	if err != nil {
		t.Fatal(err)
	}
	applyOK(t, s, p)
	st, _ := s.store.load()
	common := st.Objects[objectID(k)].Repository
	if common == "" {
		t.Fatal("no repository recorded for the imported object")
	}
	exported := key{Type: "Codeunit", ID: 50010}
	token := id()
	journal := archive{Owner: s.opts.Owner, Workspace: s.opts.Workspace, CommonDir: common, Result: Result{
		OperationID: token, PlanID: token, Status: "running",
		Steps: []Step{{Key: k, Action: "import"}, {Key: exported, Action: "export"}},
	}}
	if err := saveJSON(s.store.path("operations", token), journal); err != nil {
		t.Fatal(err)
	}
	st.Active = token
	if err := s.store.save(&st); err != nil {
		t.Fatal(err)
	}

	if _, err := s.Plan(ctx, Request{Mode: Import, Keys: []key{k}}); err != nil {
		t.Fatal(err)
	}
	st, _ = s.store.load()
	if st.Active != "" {
		t.Fatalf("Active = %q after Plan, want cleared", st.Active)
	}
	rec := st.Objects[objectID(k)]
	if rec.Source != "uncertain" || rec.Repository != common {
		t.Fatalf("record = %+v, want uncertain with repository %q", rec, common)
	}
	if _, ok := st.Objects[objectID(exported)]; ok {
		t.Fatal("export step marked a NAV object uncertain")
	}
	var a archive
	if err := loadJSON(s.store.path("operations", token), &a); err != nil || a.Result.Status != "needsReview" {
		t.Fatalf("journal = %+v, %v; want needsReview", a.Result, err)
	}
}

func TestApplyReplayPersistsNeedsReview(t *testing.T) {
	s, _, k, _ := setupSync(t)
	ctx := context.Background()
	p, err := s.Plan(ctx, Request{Mode: Import, Keys: []key{k}})
	if err != nil || !p.CanApply {
		t.Fatal(p, err)
	}
	token := p.PlanID
	journal := archive{Owner: s.opts.Owner, Workspace: s.opts.Workspace, Result: Result{OperationID: token, PlanID: token, Status: "running", Steps: []Step{{Key: k, Action: "import"}}}}
	if err := saveJSON(s.store.path("operations", token), journal); err != nil {
		t.Fatal(err)
	}
	st, _ := s.store.load()
	st.Active = token
	if err := s.store.save(&st); err != nil {
		t.Fatal(err)
	}
	res, err := s.Apply(ctx, token)
	if err != nil || res.Status != "needsReview" {
		t.Fatalf("replay = %+v, %v; want needsReview", res, err)
	}
	var a archive
	if err := loadJSON(s.store.path("operations", token), &a); err != nil || a.Result.Status != "needsReview" {
		t.Fatalf("journal on disk = %+v, %v; want needsReview", a.Result, err)
	}
	st, _ = s.store.load()
	if st.Active != "" {
		t.Fatalf("Active = %q on disk, want cleared", st.Active)
	}
}

func TestSwitchUntracksObjectDeletedFromNAV(t *testing.T) {
	s, d, _, _ := setupSync(t)
	ctx := context.Background()
	newKey := key{Type: "Codeunit", ID: 50099}
	navsyncWriteFile(t, s.opts.Workspace, "c50099 - Second.txt", navsyncObject(newKey.Type, newKey.ID, "Second", "feature"))
	navsyncCommitAll(t, s.opts.Workspace, "orders")
	p, err := s.Plan(ctx, Request{Mode: Import, AllEligible: true})
	if err != nil {
		t.Fatal(err)
	}
	applyOK(t, s, p)
	delete(d.meta, newKey)
	delete(d.texts, newKey)

	other := filepath.Join(t.TempDir(), "other")
	navsyncGit(t, s.opts.Workspace, "worktree", "add", "-b", "payments", other, "master")
	opt := s.opts
	opt.Workspace = other
	target, err := New(opt)
	if err != nil {
		t.Fatal(err)
	}
	target.db = d

	p, err = target.Plan(ctx, Request{Mode: Switch, AllEligible: true})
	if err != nil {
		t.Fatal(err)
	}
	if a := actionFor(t, p, newKey); a.Action != "untrack" || !a.Selected || !p.CanApply {
		t.Fatalf("action = %+v, canApply=%v; want selected untrack", a, p.CanApply)
	}
	result := applyOK(t, target, p)
	if result.Failed != 0 {
		t.Fatalf("result = %+v", result)
	}
	st, _ := target.store.load()
	if _, ok := st.Objects[objectID(newKey)]; ok {
		t.Fatal("record of the deleted object survived the switch")
	}
}

func TestSwitchStaysBlockedWhileNewObjectExists(t *testing.T) {
	s, d, _, _ := setupSync(t)
	ctx := context.Background()
	newKey := key{Type: "Codeunit", ID: 50099}
	navsyncWriteFile(t, s.opts.Workspace, "c50099 - Second.txt", navsyncObject(newKey.Type, newKey.ID, "Second", "feature"))
	navsyncCommitAll(t, s.opts.Workspace, "orders")
	p, err := s.Plan(ctx, Request{Mode: Import, AllEligible: true})
	if err != nil {
		t.Fatal(err)
	}
	applyOK(t, s, p)

	other := filepath.Join(t.TempDir(), "other")
	navsyncGit(t, s.opts.Workspace, "worktree", "add", "-b", "payments", other, "master")
	opt := s.opts
	opt.Workspace = other
	target, err := New(opt)
	if err != nil {
		t.Fatal(err)
	}
	target.db = d
	p, err = target.Plan(ctx, Request{Mode: Switch, AllEligible: true})
	if err != nil {
		t.Fatal(err)
	}
	if p.CanApply {
		t.Fatalf("switch must stay blocked: %+v", p)
	}
	if a := actionFor(t, p, newKey); a.Code != "NO_BASE_OBJECT" || a.Selected {
		t.Fatalf("action = %+v, want unselected NO_BASE_OBJECT", a)
	}
}

func TestExportOfUntrackedObjectKeepsDeploymentUnknown(t *testing.T) {
	s, d, _, _ := setupSync(t)
	ctx := context.Background()
	obj := key{Type: "Codeunit", ID: 50020}
	d.meta[obj] = finsql.ObjectStatus{Name: "Demo", Type: obj.Type, ID: obj.ID, Modified: true, Compiled: true, RowVersion: "5"}
	d.texts[obj] = navsyncObject(obj.Type, obj.ID, "Demo", "db")
	p, err := s.Plan(ctx, Request{Mode: Export, Keys: []key{obj}})
	if err != nil {
		t.Fatal(err)
	}
	applyOK(t, s, p)
	st, _ := s.store.load()
	if len(st.Objects) != 0 {
		t.Fatalf("export claimed an untracked object: %+v", st.Objects)
	}
	if got := branchOf(t, s); got != "unknown" {
		t.Fatalf("DBBranch = %q, want unknown", got)
	}
	p, err = s.Plan(ctx, Request{Mode: Switch, AllEligible: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range p.Actions {
		if a.Key == obj && a.Action == "restore" {
			t.Fatalf("switch schedules restore for an object never deployed: %+v", a)
		}
	}
}

// exportThenBackup imports a tracked object, edits NAV, and exports over the
// local file. It returns the text the local file had before the export and the
// export's operation ID. mutate then changes NAV state before the restore.
func exportThenBackup(t *testing.T, mutate func(d *memDB, k key)) (s *Service, d *memDB, k key, path, original, backupID string) {
	t.Helper()
	var svc *Service
	svc, d, k, path = setupSync(t)
	ctx := context.Background()
	original = navsyncObject(k.Type, k.ID, "Demo", "branch")
	p, err := svc.Plan(ctx, Request{Mode: Import, Keys: []key{k}})
	if err != nil {
		t.Fatal(err)
	}
	applyOK(t, svc, p)
	_, _ = d.ImportSnapshot(ctx, k, navsyncObject(k.Type, k.ID, "Demo", "db-edit"), true)
	p, err = svc.Plan(ctx, Request{Mode: Export, Keys: []key{k}})
	if err != nil {
		t.Fatal(err)
	}
	exported := applyOK(t, svc, p)
	if !exported.Steps[0].BackedUp {
		t.Fatal("export did not back up the local file")
	}
	st, _ := svc.store.load()
	if rec := st.Objects[objectID(k)]; rec.Source != "import" || rec.Branch != "feature" {
		t.Fatalf("export changed deployment ownership: %+v", rec)
	}
	mutate(d, k)
	return svc, d, k, path, original, exported.OperationID
}

func TestRestoreExportBackupIgnoresNAVState(t *testing.T) {
	cases := map[string]func(d *memDB, k key){
		"deleted": func(d *memDB, k key) {
			delete(d.meta, k)
			delete(d.texts, k)
		},
		"locked": func(d *memDB, k key) {
			m := d.meta[k]
			m.Locked = true
			m.LockedBy = "someone"
			d.meta[k] = m
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			s, d, k, path, original, backupID := exportThenBackup(t, mutate)
			ctx := context.Background()
			before := branchOf(t, s)
			p, err := s.Plan(ctx, Request{Mode: Backup, BackupID: backupID, Keys: []key{k}, Resolve: []key{k}})
			if err != nil || !p.CanApply {
				t.Fatal(p, err)
			}
			res := applyOK(t, s, p)
			if res.Succeeded != 1 || res.Failed != 0 {
				t.Fatalf("result = %+v", res)
			}
			local, err := os.ReadFile(filepath.Join(s.opts.Workspace, path))
			if err != nil || string(local) != original {
				t.Fatalf("local file = %q, %v; want %q", local, err, original)
			}
			if after := branchOf(t, s); after != before {
				t.Fatalf("DBBranch changed %q -> %q", before, after)
			}
			if _, ok := d.meta[k]; ok && name == "deleted" {
				t.Fatal("backup recreated a deleted NAV object")
			}
		})
	}
}

func TestRestoreExportBackupRecreatesDeletedLocalFile(t *testing.T) {
	s, _, k, path, original, backupID := exportThenBackup(t, func(*memDB, key) {})
	ctx := context.Background()
	if err := os.Remove(filepath.Join(s.opts.Workspace, path)); err != nil {
		t.Fatal(err)
	}
	p, err := s.Plan(ctx, Request{Mode: Backup, BackupID: backupID, Keys: []key{k}, Resolve: []key{k}})
	if err != nil {
		t.Fatal(err)
	}
	if got := actionFor(t, p, k).Path; got != path {
		t.Fatalf("restore path = %q, want the path recorded by the export %q", got, path)
	}
	applyOK(t, s, p)
	if local, err := os.ReadFile(filepath.Join(s.opts.Workspace, path)); err != nil || string(local) != original {
		t.Fatalf("local file = %q, %v; want %q", local, err, original)
	}
}

func TestClearModifiedPreservesTrackedOwnership(t *testing.T) {
	s, d, k, _ := setupSync(t)
	ctx := context.Background()
	p, err := s.Plan(ctx, Request{Mode: Import, Keys: []key{k}})
	if err != nil {
		t.Fatal(err)
	}
	applyOK(t, s, p)
	before, _ := s.store.load()
	rec := before.Objects[objectID(k)]
	// NAV text now equals the branch text, but the flag is still set.
	_, _ = d.ImportSnapshot(ctx, k, navsyncObject(k.Type, k.ID, "Demo", "branch"), true)
	p, err = s.Plan(ctx, Request{Mode: ClearModified, Keys: []key{k}, Resolve: []key{k}})
	if err != nil || !p.CanApply {
		t.Fatal(p, err)
	}
	applyOK(t, s, p)
	after, _ := s.store.load()
	got := after.Objects[objectID(k)]
	if got.Source != rec.Source || got.Branch != rec.Branch || got.Repository != rec.Repository || got.Worktree != rec.Worktree || got.Commit != rec.Commit {
		t.Fatalf("ownership changed: before %+v, after %+v", rec, got)
	}
	if got.Modified || !got.Compiled {
		t.Fatalf("clear-modified facts = modified %v compiled %v", got.Modified, got.Compiled)
	}
}

func TestPartialClearsAfterAllChangedObjectsImport(t *testing.T) {
	s, _, k, _ := setupSync(t)
	ctx := context.Background()
	second := key{Type: "Codeunit", ID: 50001}
	navsyncWriteFile(t, s.opts.Workspace, "c50001 - Second.txt", navsyncObject(second.Type, second.ID, "Second", "next"))
	p, err := s.Plan(ctx, Request{Mode: Import, Keys: []key{k}})
	if err != nil {
		t.Fatal(err)
	}
	applyOK(t, s, p)
	if got := branchOf(t, s); got != "mixed" {
		t.Fatalf("DBBranch after partial import = %q, want mixed", got)
	}
	p, err = s.Plan(ctx, Request{Mode: Import, Keys: []key{second}})
	if err != nil {
		t.Fatal(err)
	}
	applyOK(t, s, p)
	if got := branchOf(t, s); got != "feature" {
		t.Fatalf("DBBranch after completing import = %q, want feature", got)
	}
}

func TestCompileStillRunsWhenPostImportVerificationFails(t *testing.T) {
	s, fd, k, _ := setupFault(t)
	ctx := context.Background()
	other := key{Type: "Codeunit", ID: 50001}
	navsyncWriteFile(t, s.opts.Workspace, "c50001 - Second.txt", navsyncObject(other.Type, other.ID, "Second", "next"))
	fd.afterImport = func(got key) {
		if got == k {
			m := fd.meta[k]
			m.RowVersion = ""
			fd.meta[k] = m
		}
	}
	p, err := s.Plan(ctx, Request{Mode: Import, AllEligible: true})
	if err != nil || !p.CanApply {
		t.Fatal(p, err)
	}
	res, err := s.Apply(ctx, p.PlanID)
	if err != nil {
		t.Fatal(res, err)
	}
	first := res.Steps[0]
	if first.Key != k || first.Import != "ok" || first.Code != "VERIFY_FAILED" || first.Compile != "ok" {
		t.Fatalf("step = %+v, want imported, VERIFY_FAILED and still compiled", first)
	}
	if !reflect.DeepEqual(fd.writes, []string{"import Codeunit-50000", "compile Codeunit-50000"}) {
		t.Fatalf("writes = %v", fd.writes)
	}
	if res.Status != "needsReview" {
		t.Fatalf("status = %q, want needsReview", res.Status)
	}
}

func TestCancellationKeepsVerifiedStepsAndNamesCancelledOnes(t *testing.T) {
	s, fd, k, _ := setupFault(t)
	other := key{Type: "Codeunit", ID: 50001}
	navsyncWriteFile(t, s.opts.Workspace, "c50001 - Second.txt", navsyncObject(other.Type, other.ID, "Second", "next"))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	fd.statuses = func(c context.Context) error { return c.Err() }
	fd.compileHook = func(_ context.Context, got key) error {
		if got == other {
			cancel()
			return context.Canceled
		}
		return nil
	}
	p, err := s.Plan(context.Background(), Request{Mode: Import, AllEligible: true})
	if err != nil || !p.CanApply {
		t.Fatal(p, err)
	}
	res, err := s.Apply(ctx, p.PlanID)
	if err != nil {
		t.Fatal(res, err)
	}
	if res.Status != "cancelled" || res.Succeeded != 1 || res.Failed != 1 {
		t.Fatalf("result = %+v", res)
	}
	if res.Steps[0].Key != k || res.Steps[0].Code != "" || res.Steps[0].Import != "ok" || res.Steps[0].Compile != "ok" {
		t.Fatalf("verified step = %+v", res.Steps[0])
	}
	if res.Steps[1].Code != "CANCELLED" {
		t.Fatalf("cancelled step = %+v, want CANCELLED", res.Steps[1])
	}
}

func TestCancellationDuringImportIsNotImportFailed(t *testing.T) {
	s, fd, _, _ := setupFault(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	fd.importHook = func(context.Context, key) error {
		cancel()
		return context.Canceled
	}
	p, err := s.Plan(context.Background(), Request{Mode: Import, AllEligible: true})
	if err != nil || !p.CanApply {
		t.Fatal(p, err)
	}
	res, err := s.Apply(ctx, p.PlanID)
	if err != nil {
		t.Fatal(res, err)
	}
	if res.Status != "cancelled" || res.Steps[0].Code != "CANCELLED" || res.Steps[0].Import != "failed" {
		t.Fatalf("result = %+v", res)
	}
}

func TestPlanValidatesSnapshotBeforeApply(t *testing.T) {
	s, fd, k, _ := setupFault(t)
	ctx := context.Background()
	fd.validate = func(got key) error {
		if got == k {
			return errors.New("not importable")
		}
		return nil
	}
	p, err := s.Plan(ctx, Request{Mode: Import, Keys: []key{k}})
	if err != nil {
		t.Fatal(err)
	}
	if p.CanApply || actionFor(t, p, k).Code != "IMPORT_FAILED" {
		t.Fatalf("plan = %+v, want IMPORT_FAILED and not applicable", p)
	}
	if len(fd.writes) != 0 {
		t.Fatal("planning wrote to NAV")
	}
}

func TestPlanRefusesExportOverPreexistingIgnoredFile(t *testing.T) {
	s, d, _, _ := setupSync(t)
	ctx := context.Background()
	obj := key{Type: "Codeunit", ID: 50004}
	navsyncWriteFile(t, s.opts.Workspace, ".gitignore", "c50004 - Demo.txt\n")
	navsyncWriteFile(t, s.opts.Workspace, "c50004 - Demo.txt", "not tracked")
	d.meta[obj] = finsql.ObjectStatus{Name: "Demo", Type: obj.Type, ID: obj.ID, Modified: true, Compiled: true, RowVersion: "3"}
	d.texts[obj] = navsyncObject(obj.Type, obj.ID, "Demo", "db")
	p, err := s.Plan(ctx, Request{Mode: Export, Keys: []key{obj}})
	if err != nil {
		t.Fatal(err)
	}
	if p.CanApply || actionFor(t, p, obj).Code != "CONFLICT" {
		t.Fatalf("plan = %+v, want CONFLICT before apply", p)
	}
}

func TestPlanRefusesCaseOnlyExportCollision(t *testing.T) {
	t.Setenv("PREREVIEWCAL_NAV_DATA_DIR", t.TempDir())
	dir := navsyncInitRepo(t)
	navsyncWriteFile(t, dir, "readme.txt", "base")
	navsyncCommitAll(t, dir, "base")
	cfg := config.Default()
	cfg.Finsql.ServerName = "db"
	cfg.Finsql.Database = "test"
	// Without {id} the template falls back to the default. With the ID before
	// the name, Codeunit 1 "2X" and Codeunit 12 "x" export to c12X.txt and c12x.txt.
	cfg.FileNaming.Template = "{prefix}{id}{name}.txt"
	s, err := New(Options{Workspace: dir, Config: cfg, Owner: "test", Access: Full, Authorize: func(Plan) bool { return true }})
	if err != nil {
		t.Fatal(err)
	}
	d := &memDB{meta: map[key]finsql.ObjectStatus{}, texts: map[key]string{}}
	s.db = d
	first := key{Type: "Codeunit", ID: 1}
	second := key{Type: "Codeunit", ID: 12}
	d.meta[first] = finsql.ObjectStatus{Name: "2X", Type: first.Type, ID: first.ID, Modified: true, Compiled: true, RowVersion: "1"}
	d.texts[first] = navsyncObject(first.Type, first.ID, "2X", "a")
	d.meta[second] = finsql.ObjectStatus{Name: "x", Type: second.Type, ID: second.ID, Modified: true, Compiled: true, RowVersion: "2"}
	d.texts[second] = navsyncObject(second.Type, second.ID, "x", "b")
	p, err := s.Plan(context.Background(), Request{Mode: Export, Keys: []key{first, second}})
	if err != nil {
		t.Fatal(err)
	}
	if p.CanApply || actionFor(t, p, second).Code != "CONFLICT" || actionFor(t, p, first).Code == "CONFLICT" {
		t.Fatalf("plan = %+v, want CONFLICT only for the case-only duplicate", p)
	}
}

func TestApplyKeepsDatabaseFailureCode(t *testing.T) {
	s, fd, k, _ := setupFault(t)
	ctx := context.Background()
	p, err := s.Plan(ctx, Request{Mode: Import, Keys: []key{k}})
	if err != nil || !p.CanApply {
		t.Fatal(p, err)
	}
	fd.statuses = func(context.Context) error { return errors.New("server down") }
	_, err = s.Apply(ctx, p.PlanID)
	requireCode(t, err, "DB_UNAVAILABLE")
	if len(fd.writes) != 0 {
		t.Fatal("apply wrote after the database failed")
	}
}

func TestLockErrorsAreClassified(t *testing.T) {
	s, _, _, _ := setupSync(t)
	ctx := context.Background()
	s.lockConfig.TimeoutSeconds = 1
	held, err := navlock.Acquire(ctx, s.lockConfig, s.opts.Workspace)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.lock(ctx)
	held()
	requireCode(t, err, "DB_BUSY")

	file := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PREREVIEWCAL_NAV_DATA_DIR", file)
	_, err = s.lock(ctx)
	requireCode(t, err, "STORAGE_ERROR")
}

func TestBranchLabelTreatsExternalAsMixed(t *testing.T) {
	common := "/repo/.git"
	st := state{Objects: map[string]record{"Codeunit-1": {Repository: common, Branch: "feature", Source: "external"}}}
	if got := branchLabel(common, st, "master"); got != "mixed" {
		t.Fatalf("external record label = %q, want mixed", got)
	}
	st.Objects["Codeunit-1"] = record{Repository: common, Branch: "feature", Source: "import"}
	if got := branchLabel(common, st, "master"); got != "feature" {
		t.Fatalf("import record label = %q, want feature", got)
	}
}

func TestDeploymentBranchDetachedHeadIsEmpty(t *testing.T) {
	s, _, k, _ := setupSync(t)
	ctx := context.Background()
	p, err := s.Plan(ctx, Request{Mode: Import, Keys: []key{k}})
	if err != nil {
		t.Fatal(err)
	}
	applyOK(t, s, p)
	navsyncGit(t, s.opts.Workspace, "checkout", "--detach")
	branch, dbBranch, err := DeploymentBranch(s.opts.Workspace, s.opts.Config)
	if err != nil || branch != "" || dbBranch != "feature" {
		t.Fatalf("DeploymentBranch = %q, %q, %v; want empty branch and feature", branch, dbBranch, err)
	}
}

func TestHistorySkipsCorruptEntries(t *testing.T) {
	s := store{t.TempDir()}
	good := id()
	if err := saveJSON(s.path("operations", good), archive{Owner: "me", Workspace: "a", Result: Result{OperationID: good, Started: time.Now()}}); err != nil {
		t.Fatal(err)
	}
	bad := id()
	if err := privateWrite(s.path("operations", bad), []byte("{not json")); err != nil {
		t.Fatal(err)
	}
	results, err := s.history("me", "a", 0)
	if err != nil || len(results) != 1 || results[0].OperationID != good {
		t.Fatalf("history = %+v, %v; want only the valid entry", results, err)
	}
}

func TestReplaceOverReadOnlyTarget(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o444); err != nil {
		t.Fatal(err)
	}
	if err := replace(path, []byte("new"), 0o600); err != nil {
		t.Fatalf("replace: %v", err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "new" {
		t.Fatalf("content = %q, %v", data, err)
	}
}

func TestSafePathRejectsIrregularEntries(t *testing.T) {
	root := t.TempDir()
	fifo := filepath.Join(root, "pipe.txt")
	if err := makeFIFO(fifo); err != nil {
		t.Skipf("named pipes unavailable: %v", err)
	}
	if safePath(root, "pipe.txt") {
		t.Fatal("named pipe accepted as a regular file")
	}
}
