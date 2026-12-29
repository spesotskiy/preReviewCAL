package navsync

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/finsql"
	"prereviewcal/internal/i18n"
)

type validateCall struct {
	text     string
	key      finsql.ObjectKey
	modified bool
}

type importCall struct {
	key      finsql.ObjectKey
	text     string
	modified bool
}

type fakeDB struct {
	statuses     map[finsql.ObjectKey]finsql.ObjectStatus
	statusesErr  error
	oneStatusErr error

	statusCalls int
	oneCalls    int
	exportCalls int
	batchCalls  int
	batchKeys   [][]finsql.ObjectKey

	exportObjects map[finsql.ObjectKey]string
	exportErr     error
	exportFunc    func(ctx context.Context, typ string, id int) (string, error)
	batchResult   map[finsql.ObjectKey]string
	batchErr      error
	batchFunc     func(ctx context.Context, keys []finsql.ObjectKey) (map[finsql.ObjectKey]string, error)

	validateCalls []validateCall
	validateFunc  func(text string, key finsql.ObjectKey, modified bool) error
	importCalls   []importCall
	importFunc    func(ctx context.Context, key finsql.ObjectKey, text string, modified bool) (finsql.Result, error)
	compileCalls  []finsql.ObjectKey
	compileFunc   func(ctx context.Context, key finsql.ObjectKey) (finsql.Result, error)

	callLog []string
}

func newFakeDB(statuses map[finsql.ObjectKey]finsql.ObjectStatus) *fakeDB {
	if statuses == nil {
		statuses = map[finsql.ObjectKey]finsql.ObjectStatus{}
	}
	return &fakeDB{
		statuses:      statuses,
		exportObjects: map[finsql.ObjectKey]string{},
	}
}

func (f *fakeDB) Statuses(ctx context.Context) (map[finsql.ObjectKey]finsql.ObjectStatus, error) {
	f.statusCalls++
	if f.statusesErr != nil {
		return nil, f.statusesErr
	}
	return f.statuses, nil
}

func (f *fakeDB) OneStatus(ctx context.Context, key finsql.ObjectKey) (finsql.ObjectStatus, bool, error) {
	f.oneCalls++
	if f.oneStatusErr != nil {
		return finsql.ObjectStatus{}, false, f.oneStatusErr
	}
	meta, ok := f.statuses[key]
	return meta, ok, nil
}

func (f *fakeDB) ExportObject(ctx context.Context, objType string, objID int) (string, error) {
	f.exportCalls++
	key := finsql.ObjectKey{Type: objType, ID: objID}
	f.callLog = append(f.callLog, fmt.Sprintf("export:%s:%d", objType, objID))
	if f.exportFunc != nil {
		return f.exportFunc(ctx, objType, objID)
	}
	if f.exportErr != nil {
		return "", f.exportErr
	}
	text, ok := f.exportObjects[key]
	if !ok {
		return "", fmt.Errorf("missing export object %s %d", objType, objID)
	}
	return text, nil
}

func (f *fakeDB) ExportObjectsBatch(ctx context.Context, keys []finsql.ObjectKey) (map[finsql.ObjectKey]string, error) {
	f.batchCalls++
	copied := append([]finsql.ObjectKey(nil), keys...)
	f.batchKeys = append(f.batchKeys, copied)
	f.callLog = append(f.callLog, "batch")
	if f.batchFunc != nil {
		return f.batchFunc(ctx, keys)
	}
	out := make(map[finsql.ObjectKey]string, len(keys))
	if f.batchResult != nil {
		for k, v := range f.batchResult {
			out[k] = v
		}
	} else {
		for _, k := range keys {
			if text, ok := f.exportObjects[k]; ok {
				out[k] = text
			}
		}
	}
	return out, f.batchErr
}

func (f *fakeDB) ValidateSnapshot(text string, key finsql.ObjectKey, modified bool) error {
	f.validateCalls = append(f.validateCalls, validateCall{text: text, key: key, modified: modified})
	f.callLog = append(f.callLog, fmt.Sprintf("validate:%s:%d", key.Type, key.ID))
	if f.validateFunc != nil {
		return f.validateFunc(text, key, modified)
	}
	return nil
}

func (f *fakeDB) ImportSnapshot(ctx context.Context, key finsql.ObjectKey, text string, modified bool) (finsql.Result, error) {
	f.importCalls = append(f.importCalls, importCall{key: key, text: text, modified: modified})
	f.callLog = append(f.callLog, fmt.Sprintf("import:%s:%d", key.Type, key.ID))
	if f.importFunc != nil {
		return f.importFunc(ctx, key, text, modified)
	}
	return finsql.Result{ObjectType: key.Type, ObjectID: key.ID, OK: true}, nil
}

func (f *fakeDB) CompileExisting(ctx context.Context, key finsql.ObjectKey) (finsql.Result, error) {
	f.compileCalls = append(f.compileCalls, key)
	f.callLog = append(f.callLog, fmt.Sprintf("compile:%s:%d", key.Type, key.ID))
	if f.compileFunc != nil {
		return f.compileFunc(ctx, key)
	}
	return finsql.Result{ObjectType: key.Type, ObjectID: key.ID, OK: true}, nil
}

func testConfig() *config.Config {
	cfg := config.Default()
	cfg.Language = config.LanguageENU
	cfg.Finsql.ServerName = "SQLSERVER"
	cfg.Finsql.Database = "NAVDB"
	cfg.Finsql.SynchronizeSchemaChanges = "yes"
	cfg.NavSync.ExportDir = "export"
	return cfg
}

func newService(t *testing.T, repo string, cfg *config.Config, tweak func(*Options)) (*Service, *fakeDB) {
	t.Helper()
	t.Setenv("PREREVIEWCAL_NAV_DATA_DIR", filepath.Join(t.TempDir(), "navdata"))
	if cfg == nil {
		cfg = testConfig()
	}
	opts := Options{Workspace: repo, Config: cfg}
	if tweak != nil {
		tweak(&opts)
	}
	svc, err := New(opts)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	db := newFakeDB(nil)
	svc.db = db
	return svc, db
}

func objectText(typ string, id int, name, body string) string {
	return fmt.Sprintf("OBJECT %s %d %s\r\n{\r\n  %s\r\n}\r\n", typ, id, name, body)
}

func writeRepoFile(t *testing.T, repo, rel, content string) {
	t.Helper()
	full := filepath.Join(repo, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

func newRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	runGit(t, dir, "init", "-b", "master")
	runGit(t, dir, "config", "user.name", "NAV Sync Test")
	runGit(t, dir, "config", "user.email", "navsync@example.com")
	runGit(t, dir, "config", "core.autocrlf", "false")
	runGit(t, dir, "config", "commit.gpgsign", "false")
	writeRepoFile(t, dir, "README.md", "base\n")
	runGit(t, dir, "add", "-A")
	runGit(t, dir, "commit", "-m", "initial")
	return dir
}

func commitAll(t *testing.T, repo, message string) string {
	t.Helper()
	runGit(t, repo, "add", "-A")
	runGit(t, repo, "commit", "-m", message)
	return runGit(t, repo, "rev-parse", "HEAD")
}

func requireCode(t *testing.T, err error, code string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error code %s, got nil", code)
	}
	var navErr *Error
	if !errors.As(err, &navErr) {
		t.Fatalf("error %v is not *navsync.Error", err)
	}
	if navErr.Code != code {
		t.Fatalf("error code = %q (%v), want %q", navErr.Code, err, code)
	}
}

func statusOf(k finsql.ObjectKey, name string, compiled, modified, locked bool, lockedBy string) finsql.ObjectStatus {
	return finsql.ObjectStatus{
		Type: k.Type, ID: k.ID, Name: name,
		Compiled: compiled, Modified: modified, Locked: locked, LockedBy: lockedBy,
	}
}

type comprehensiveFixture struct {
	svc     *Service
	db      *fakeDB
	repo    string
	cfg     *config.Config
	naming  config.FileNamingConfig
	baseSHA string
	headSHA string

	cod50000 string
	pag50001 string
	cod50003 string
	cod50004 string
	tab50002 string
}

func setupComprehensive(t *testing.T) *comprehensiveFixture {
	t.Helper()
	repo := newRepo(t)
	cfg := testConfig()
	naming := cfg.FileNaming
	f := &comprehensiveFixture{repo: repo, cfg: cfg, naming: naming}
	f.cod50000 = naming.FormatFilename("Codeunit", 50000, "BaseCU")
	f.pag50001 = naming.FormatFilename("Page", 50001, "BasePage")
	f.cod50003 = naming.FormatFilename("Codeunit", 50003, "DeletedCU")
	f.cod50004 = naming.FormatFilename("Codeunit", 50004, "LockedCU")
	f.tab50002 = naming.FormatFilename("Table", 50002, "NewTab")

	writeRepoFile(t, repo, f.cod50000, objectText("Codeunit", 50000, "BaseCU", "base body"))
	writeRepoFile(t, repo, f.pag50001, objectText("Page", 50001, "BasePage", "base page"))
	writeRepoFile(t, repo, f.cod50003, objectText("Codeunit", 50003, "DeletedCU", "base deleted"))
	writeRepoFile(t, repo, f.cod50004, objectText("Codeunit", 50004, "LockedCU", "base locked"))
	runGit(t, repo, "add", "-A")
	runGit(t, repo, "commit", "-m", "base objects")
	f.baseSHA = runGit(t, repo, "rev-parse", "HEAD")

	runGit(t, repo, "checkout", "-b", "feature")
	writeRepoFile(t, repo, f.cod50000, objectText("Codeunit", 50000, "BaseCU", "feature body"))
	writeRepoFile(t, repo, f.cod50004, objectText("Codeunit", 50004, "LockedCU", "feature locked"))
	if err := os.Remove(filepath.Join(repo, f.cod50003)); err != nil {
		t.Fatal(err)
	}
	f.headSHA = commitAll(t, repo, "feature changes")
	writeRepoFile(t, repo, f.tab50002, objectText("Table", 50002, "NewTab", "new table"))

	f.svc, f.db = newService(t, repo, cfg, nil)
	f.db.statuses = map[finsql.ObjectKey]finsql.ObjectStatus{
		{Type: "Codeunit", ID: 50000}: statusOf(finsql.ObjectKey{Type: "Codeunit", ID: 50000}, "BaseCU", true, true, false, ""),
		{Type: "Page", ID: 50001}:     statusOf(finsql.ObjectKey{Type: "Page", ID: 50001}, "BasePage", true, false, false, ""),
		{Type: "Codeunit", ID: 50003}: statusOf(finsql.ObjectKey{Type: "Codeunit", ID: 50003}, "DeletedCU", true, false, false, ""),
		{Type: "Codeunit", ID: 50004}: statusOf(finsql.ObjectKey{Type: "Codeunit", ID: 50004}, "LockedCU", true, false, true, "ADMIN"),
		{Type: "Codeunit", ID: 50010}: statusOf(finsql.ObjectKey{Type: "Codeunit", ID: 50010}, "NewModified", true, true, false, ""),
		{Type: "Codeunit", ID: 50011}: statusOf(finsql.ObjectKey{Type: "Codeunit", ID: 50011}, "Uncompiled", false, false, false, ""),
		{Type: "Codeunit", ID: 50012}: statusOf(finsql.ObjectKey{Type: "Codeunit", ID: 50012}, "LockedCompile", false, false, true, "OTHER"),
	}
	return f
}

func requireItem(t *testing.T, got Item, key finsql.ObjectKey, action, path, name, warning string, selectable, existsInDB, compiled, modified bool) {
	t.Helper()
	if got.Key != key || got.Action != action || got.Path != path || got.Name != name ||
		got.Warning != warning || got.Selectable != selectable ||
		got.ExistsInDB != existsInDB || got.Compiled != compiled || got.DBModified != modified {
		t.Fatalf("item = %+v, want key=%v action=%s path=%q name=%q warning=%q selectable=%v exists=%v compiled=%v modified=%v",
			got, key, action, path, name, warning, selectable, existsInDB, compiled, modified)
	}
	if warning != "" && got.Message != i18n.NavSyncMessage(config.LanguageENU, warning) {
		t.Fatalf("message = %q, want %q", got.Message, i18n.NavSyncMessage(config.LanguageENU, warning))
	}
	if warning == "" && got.Message != "" {
		t.Fatalf("unexpected message %q", got.Message)
	}
}

func TestStatusReadsGitIdentityWithoutDB(t *testing.T) {
	f := setupComprehensive(t)
	status, err := f.svc.Status(context.Background(), Base{})
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	wantWorkspace, err := filepath.EvalSymlinks(f.repo)
	if err != nil {
		t.Fatal(err)
	}
	if status.Workspace != filepath.Clean(wantWorkspace) ||
		status.Server != "SQLSERVER" || status.Database != "NAVDB" ||
		status.Branch != "feature" || status.BaseRef != "master" ||
		status.BaseTipSHA != f.baseSHA || status.HeadSHA != f.headSHA {
		t.Fatalf("unexpected status: %+v", status)
	}
	if f.db.statusCalls != 0 || f.db.oneCalls != 0 || f.db.exportCalls != 0 || f.db.batchCalls != 0 {
		t.Fatalf("Status must not touch the database: %+v", f.db)
	}
}

func TestListAllModes(t *testing.T) {
	f := setupComprehensive(t)
	ctx := context.Background()

	t.Run("importBranch", func(t *testing.T) {
		f.db.statusCalls = 0
		res, err := f.svc.List(ctx, ListRequest{Mode: ModeImport})
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		if res.Mode != ModeImport || res.Status.Branch != "feature" || f.db.statusCalls != 1 {
			t.Fatalf("unexpected result header: %+v statusCalls=%d", res, f.db.statusCalls)
		}
		if len(res.Items) != 4 {
			t.Fatalf("items = %d, want 4: %+v", len(res.Items), res.Items)
		}
		requireItem(t, res.Items[0], finsql.ObjectKey{Type: "Codeunit", ID: 50000}, "import", f.cod50000, "BaseCU", i18n.NavSyncCodeDBModified, true, true, true, true)
		requireItem(t, res.Items[1], finsql.ObjectKey{Type: "Codeunit", ID: 50003}, "import", f.cod50003, "DeletedCU", i18n.NavSyncCodeDeleted, false, true, true, false)
		requireItem(t, res.Items[2], finsql.ObjectKey{Type: "Codeunit", ID: 50004}, "import", f.cod50004, "LockedCU", i18n.NavSyncCodeObjectLocked, false, true, true, false)
		requireItem(t, res.Items[3], finsql.ObjectKey{Type: "Table", ID: 50002}, "import", f.tab50002, "NewTab", i18n.NavSyncCodeNewObject, true, false, false, false)
		if !res.Items[2].Locked || res.Items[2].LockedBy != "ADMIN" {
			t.Fatalf("locked metadata = %+v", res.Items[2])
		}
	})

	t.Run("restoreBase", func(t *testing.T) {
		f.db.statusCalls = 0
		res, err := f.svc.List(ctx, ListRequest{Mode: ModeRestore})
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		if f.db.statusCalls != 1 || len(res.Items) != 4 {
			t.Fatalf("items = %d statusCalls=%d: %+v", len(res.Items), f.db.statusCalls, res.Items)
		}
		requireItem(t, res.Items[0], finsql.ObjectKey{Type: "Codeunit", ID: 50000}, "restore", f.cod50000, "BaseCU", i18n.NavSyncCodeDBModified, true, true, true, true)
		requireItem(t, res.Items[1], finsql.ObjectKey{Type: "Codeunit", ID: 50003}, "restore", f.cod50003, "DeletedCU", "", true, true, true, false)
		requireItem(t, res.Items[2], finsql.ObjectKey{Type: "Codeunit", ID: 50004}, "restore", f.cod50004, "LockedCU", i18n.NavSyncCodeObjectLocked, false, true, true, false)
		requireItem(t, res.Items[3], finsql.ObjectKey{Type: "Table", ID: 50002}, "restore", f.tab50002, "NewTab", i18n.NavSyncCodeNoBaseObject, false, false, false, false)

		explicit, err := f.svc.List(ctx, ListRequest{
			Mode: ModeRestore,
			Keys: []finsql.ObjectKey{{Type: "Page", ID: 50001}},
		})
		if err != nil {
			t.Fatalf("List explicit restore: %v", err)
		}
		if len(explicit.Items) != 1 {
			t.Fatalf("explicit items = %d: %+v", len(explicit.Items), explicit.Items)
		}
		requireItem(t, explicit.Items[0], finsql.ObjectKey{Type: "Page", ID: 50001}, "restore", f.pag50001, "BasePage", "", true, true, true, false)
	})

	t.Run("exportModified", func(t *testing.T) {
		f.db.statusCalls = 0
		res, err := f.svc.List(ctx, ListRequest{Mode: ModeExport})
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		if f.db.statusCalls != 1 || len(res.Items) != 2 {
			t.Fatalf("items = %d statusCalls=%d: %+v", len(res.Items), f.db.statusCalls, res.Items)
		}
		newPath := filepath.ToSlash(filepath.Join("export", "c50010 - NewModified.txt"))
		requireItem(t, res.Items[0], finsql.ObjectKey{Type: "Codeunit", ID: 50000}, "export", f.cod50000, "BaseCU", "", true, true, true, true)
		requireItem(t, res.Items[1], finsql.ObjectKey{Type: "Codeunit", ID: 50010}, "export", newPath, "NewModified", i18n.NavSyncCodeNewObject, true, true, true, true)
	})

	t.Run("exportById", func(t *testing.T) {
		f.db.statusCalls = 0
		res, err := f.svc.List(ctx, ListRequest{
			Mode: ModeExportByID,
			Keys: []finsql.ObjectKey{{Type: "Page", ID: 50001}, {Type: "Codeunit", ID: 99999}},
		})
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		if len(res.Items) != 1 {
			t.Fatalf("items = %d, want 1 (missing key omitted): %+v", len(res.Items), res.Items)
		}
		requireItem(t, res.Items[0], finsql.ObjectKey{Type: "Page", ID: 50001}, "export", f.pag50001, "BasePage", "", true, true, true, false)
	})

	t.Run("compileExisting", func(t *testing.T) {
		f.db.statusCalls = 0
		res, err := f.svc.List(ctx, ListRequest{Mode: ModeCompile})
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		if f.db.statusCalls != 1 || len(res.Items) != 2 {
			t.Fatalf("items = %d statusCalls=%d: %+v", len(res.Items), f.db.statusCalls, res.Items)
		}
		requireItem(t, res.Items[0], finsql.ObjectKey{Type: "Codeunit", ID: 50011}, "compile", "", "Uncompiled", i18n.NavSyncCodeUncompiled, true, true, false, false)
		requireItem(t, res.Items[1], finsql.ObjectKey{Type: "Codeunit", ID: 50012}, "compile", "", "LockedCompile", i18n.NavSyncCodeObjectLocked, false, true, false, false)
	})

	if f.db.exportCalls != 0 || f.db.batchCalls != 0 || len(f.db.importCalls) != 0 || len(f.db.compileCalls) != 0 || len(f.db.validateCalls) != 0 {
		t.Fatalf("List must not call finsql or write: %+v", f.db)
	}
}

func TestSummarySingleStatusCall(t *testing.T) {
	f := setupComprehensive(t)
	res, err := f.svc.Summary(context.Background(), Base{})
	if err != nil {
		t.Fatalf("Summary: %v", err)
	}
	if f.db.statusCalls != 1 || f.db.oneCalls != 0 || f.db.exportCalls != 0 || f.db.batchCalls != 0 {
		t.Fatalf("Summary calls = %+v", f.db)
	}
	if res.Status.Branch != "feature" || len(res.BranchChanges) != 4 || len(res.Modified) != 2 || len(res.Uncompiled) != 2 {
		t.Fatalf("unexpected summary: %+v", res)
	}
	if res.BranchChanges[0].Key != (finsql.ObjectKey{Type: "Codeunit", ID: 50000}) || res.BranchChanges[0].Warning != i18n.NavSyncCodeDBModified {
		t.Fatalf("branch change 0 = %+v", res.BranchChanges[0])
	}
	if res.BranchChanges[1].Warning != i18n.NavSyncCodeDeleted || res.BranchChanges[2].Warning != i18n.NavSyncCodeObjectLocked || res.BranchChanges[3].Warning != i18n.NavSyncCodeNewObject {
		t.Fatalf("branch changes = %+v", res.BranchChanges)
	}
	if res.Modified[0].Key != (finsql.ObjectKey{Type: "Codeunit", ID: 50000}) || res.Modified[0].Path != f.cod50000 || res.Modified[0].Warning != "" {
		t.Fatalf("modified 0 = %+v", res.Modified[0])
	}
	if res.Modified[1].Key != (finsql.ObjectKey{Type: "Codeunit", ID: 50010}) || res.Modified[1].Warning != i18n.NavSyncCodeNewObject {
		t.Fatalf("modified 1 = %+v", res.Modified[1])
	}
	if res.Uncompiled[0].Key != (finsql.ObjectKey{Type: "Codeunit", ID: 50011}) || res.Uncompiled[0].Warning != i18n.NavSyncCodeUncompiled {
		t.Fatalf("uncompiled 0 = %+v", res.Uncompiled[0])
	}
	if res.Uncompiled[1].Key != (finsql.ObjectKey{Type: "Codeunit", ID: 50012}) || res.Uncompiled[1].Warning != i18n.NavSyncCodeObjectLocked {
		t.Fatalf("uncompiled 1 = %+v", res.Uncompiled[1])
	}
}

func TestDiffObject(t *testing.T) {
	f := setupComprehensive(t)
	ctx := context.Background()
	k50000 := finsql.ObjectKey{Type: "Codeunit", ID: 50000}
	k50003 := finsql.ObjectKey{Type: "Codeunit", ID: 50003}
	k50010 := finsql.ObjectKey{Type: "Codeunit", ID: 50010}
	k50002 := finsql.ObjectKey{Type: "Table", ID: 50002}
	f.db.exportObjects = map[finsql.ObjectKey]string{
		k50000: objectText("Codeunit", 50000, "BaseCU", "db body"),
		k50003: objectText("Codeunit", 50003, "DeletedCU", "db deleted"),
		k50010: objectText("Codeunit", 50010, "NewModified", "db only"),
	}

	d, err := f.svc.DiffObject(ctx, k50000, Base{})
	if err != nil {
		t.Fatalf("DiffObject all sides: %v", err)
	}
	if d.Key != k50000 || d.Path != f.cod50000 ||
		!strings.Contains(d.File, "feature body") ||
		!strings.Contains(d.Base, "base body") ||
		!strings.Contains(d.DB, "db body") {
		t.Fatalf("unexpected diff: %+v", d)
	}
	if f.db.oneCalls != 1 || f.db.exportCalls != 1 || f.db.statusCalls != 0 {
		t.Fatalf("diff calls = %+v", f.db)
	}

	// File missing from the worktree (deleted in branch); base found via tree
	// paths and DB present.
	d, err = f.svc.DiffObject(ctx, k50003, Base{})
	if err != nil {
		t.Fatalf("DiffObject missing file: %v", err)
	}
	if d.Path != "" || d.File != "" || !strings.Contains(d.Base, "base deleted") || !strings.Contains(d.DB, "db deleted") {
		t.Fatalf("unexpected missing-file diff: %+v", d)
	}

	// Only the worktree file exists (new untracked object).
	d, err = f.svc.DiffObject(ctx, k50002, Base{})
	if err != nil {
		t.Fatalf("DiffObject file only: %v", err)
	}
	if d.Path != f.tab50002 || !strings.Contains(d.File, "new table") || d.Base != "" || d.DB != "" {
		t.Fatalf("unexpected file-only diff: %+v", d)
	}

	// Only the DB exists (no file, no base).
	d, err = f.svc.DiffObject(ctx, k50010, Base{})
	if err != nil {
		t.Fatalf("DiffObject DB only: %v", err)
	}
	if d.Path != "" || d.File != "" || d.Base != "" || !strings.Contains(d.DB, "db only") {
		t.Fatalf("unexpected DB-only diff: %+v", d)
	}

	// Lowercase type is canonicalized.
	d, err = f.svc.DiffObject(ctx, finsql.ObjectKey{Type: "codeunit", ID: 50000}, Base{})
	if err != nil || d.Key != k50000 || d.Key.Type != "Codeunit" {
		t.Fatalf("canonicalized diff = %+v, %v", d, err)
	}

	f.db.exportCalls = 0
	_, err = f.svc.DiffObject(ctx, finsql.ObjectKey{Type: "Codeunit", ID: 59999}, Base{})
	requireCode(t, err, i18n.NavSyncCodeNotFound)
	if f.db.exportCalls != 0 {
		t.Fatalf("missing diff must not export, exportCalls=%d", f.db.exportCalls)
	}
	_, err = f.svc.DiffObject(ctx, finsql.ObjectKey{Type: "Bogus", ID: 1}, Base{})
	requireCode(t, err, i18n.NavSyncCodeInvalidRequest)
}

func setupImportRepo(t *testing.T) (repo string, naming config.FileNamingConfig, keys []finsql.ObjectKey, paths []string, texts []string) {
	t.Helper()
	repo = newRepo(t)
	naming = testConfig().FileNaming
	keys = []finsql.ObjectKey{{Type: "Codeunit", ID: 50100}, {Type: "Codeunit", ID: 50101}}
	paths = []string{
		naming.FormatFilename("Codeunit", 50100, "First"),
		naming.FormatFilename("Codeunit", 50101, "Second"),
	}
	runGit(t, repo, "checkout", "-b", "feature")
	texts = []string{
		objectText("Codeunit", 50100, "First", "first import"),
		objectText("Codeunit", 50101, "Second", "second import"),
	}
	writeRepoFile(t, repo, paths[0], texts[0])
	writeRepoFile(t, repo, paths[1], texts[1])
	commitAll(t, repo, "add two objects")
	return repo, naming, keys, paths, texts
}

func TestRunImportBranchAndPassOrder(t *testing.T) {
	repo, _, keys, paths, texts := setupImportRepo(t)
	svc, db := newService(t, repo, nil, nil)
	statuses := map[finsql.ObjectKey]finsql.ObjectStatus{}
	for i, k := range keys {
		statuses[k] = statusOf(k, []string{"First", "Second"}[i], true, false, false, "")
	}
	db.statuses = statuses
	var progress []string
	svc.opts.Progress = func(done, total int, key finsql.ObjectKey, step string) {
		progress = append(progress, fmt.Sprintf("%d/%d:%s:%d:%s", done, total, key.Type, key.ID, step))
	}
	db.importFunc = func(ctx context.Context, key finsql.ObjectKey, text string, modified bool) (finsql.Result, error) {
		res := finsql.Result{ObjectType: key.Type, ObjectID: key.ID, OK: true}
		if key.ID == 50100 {
			res.Diagnostics = []finsql.Diagnostic{{Message: "import warning", Severity: "warning", Line: 1}}
		}
		return res, nil
	}
	db.compileFunc = func(ctx context.Context, key finsql.ObjectKey) (finsql.Result, error) {
		res := finsql.Result{ObjectType: key.Type, ObjectID: key.ID, OK: true}
		if key.ID == 50100 {
			res.Diagnostics = []finsql.Diagnostic{{Message: "compile warning", Severity: "warning", Line: 2}}
		}
		return res, nil
	}

	res, err := svc.Run(context.Background(), RunRequest{Mode: ModeImport, All: true})
	if err != nil {
		t.Fatalf("Run import: %v", err)
	}
	if res.Status != "succeeded" || res.Mode != ModeImport || res.Branch != "feature" || res.Succeeded != 2 || res.Failed != 0 || len(res.Steps) != 2 {
		t.Fatalf("unexpected run result: %+v", res)
	}
	wantLog := []string{
		"validate:Codeunit:50100", "validate:Codeunit:50101",
		"import:Codeunit:50100", "import:Codeunit:50101",
		"compile:Codeunit:50100", "compile:Codeunit:50101",
	}
	if !reflect.DeepEqual(db.callLog, wantLog) {
		t.Fatalf("call order = %v, want %v", db.callLog, wantLog)
	}
	if len(db.validateCalls) != 2 || len(db.importCalls) != 2 || len(db.compileCalls) != 2 {
		t.Fatalf("calls = validate:%d import:%d compile:%d", len(db.validateCalls), len(db.importCalls), len(db.compileCalls))
	}
	for i, call := range db.importCalls {
		if call.key != keys[i] || call.text != texts[i] || !call.modified {
			t.Fatalf("import call %d = %+v", i, call)
		}
	}
	for i, call := range db.validateCalls {
		if call.key != keys[i] || call.text != texts[i] || !call.modified {
			t.Fatalf("validate call %d = %+v", i, call)
		}
	}
	for i, step := range res.Steps {
		if step.Key != keys[i] || !step.OK || step.Action != "import" || step.Path != paths[i] || step.Code != "" {
			t.Fatalf("step %d = %+v", i, step)
		}
	}
	if len(res.Steps[0].Diagnostics) != 2 || res.Steps[0].Diagnostics[0].Message != "import warning" || res.Steps[0].Diagnostics[1].Message != "compile warning" {
		t.Fatalf("forwarded diagnostics = %+v", res.Steps[0].Diagnostics)
	}
	wantProgress := []string{"0/2:Codeunit:50100:import", "1/2:Codeunit:50101:import"}
	if !reflect.DeepEqual(progress, wantProgress) {
		t.Fatalf("progress = %v, want %v", progress, wantProgress)
	}

	// Explicit Modified=false and Compile=false overrides.
	db2 := newFakeDB(statuses)
	svc.db = db2
	modified := false
	compile := false
	res, err = svc.Run(context.Background(), RunRequest{
		Mode:     ModeImport,
		Keys:     []finsql.ObjectKey{keys[0]},
		Modified: &modified,
		Compile:  &compile,
	})
	if err != nil {
		t.Fatalf("Run explicit settings: %v", err)
	}
	if res.Status != "succeeded" || res.Succeeded != 1 || res.Failed != 0 || len(res.Steps) != 1 || !res.Steps[0].OK {
		t.Fatalf("unexpected explicit run: %+v", res)
	}
	if len(db2.validateCalls) != 1 || db2.validateCalls[0].modified || len(db2.importCalls) != 1 || db2.importCalls[0].modified {
		t.Fatalf("explicit modified=false not applied: validate=%+v import=%+v", db2.validateCalls, db2.importCalls)
	}
	if len(db2.compileCalls) != 0 {
		t.Fatalf("compile=false must skip compilation: %+v", db2.compileCalls)
	}
}

func setupRestoreRepo(t *testing.T) (repo string, naming config.FileNamingConfig, baseText, pageText, featureText string, codPath, pagPath, tabPath string) {
	t.Helper()
	repo = newRepo(t)
	naming = testConfig().FileNaming
	codPath = naming.FormatFilename("Codeunit", 51000, "BaseCU")
	pagPath = naming.FormatFilename("Page", 51001, "BasePage")
	tabPath = naming.FormatFilename("Table", 51002, "NewTab")
	baseText = objectText("Codeunit", 51000, "BaseCU", "base version")
	pageText = objectText("Page", 51001, "BasePage", "base page")
	featureText = objectText("Codeunit", 51000, "BaseCU", "feature version")
	writeRepoFile(t, repo, codPath, baseText)
	writeRepoFile(t, repo, pagPath, pageText)
	runGit(t, repo, "add", "-A")
	runGit(t, repo, "commit", "-m", "base restore objects")
	runGit(t, repo, "checkout", "-b", "feature")
	writeRepoFile(t, repo, codPath, featureText)
	commitAll(t, repo, "feature edit")
	writeRepoFile(t, repo, tabPath, objectText("Table", 51002, "NewTab", "feature new"))
	return repo, naming, baseText, pageText, featureText, codPath, pagPath, tabPath
}

func TestRunRestoreBase(t *testing.T) {
	repo, _, baseText, pageText, _, codPath, pagPath, _ := setupRestoreRepo(t)
	svc, db := newService(t, repo, nil, nil)
	statuses := map[finsql.ObjectKey]finsql.ObjectStatus{
		{Type: "Codeunit", ID: 51000}: statusOf(finsql.ObjectKey{Type: "Codeunit", ID: 51000}, "BaseCU", true, true, false, ""),
		{Type: "Page", ID: 51001}:     statusOf(finsql.ObjectKey{Type: "Page", ID: 51001}, "BasePage", true, false, false, ""),
	}
	db.statuses = statuses

	res, err := svc.Run(context.Background(), RunRequest{Mode: ModeRestore, All: true})
	if err != nil {
		t.Fatalf("Run restore: %v", err)
	}
	if res.Status != "partial" || res.Succeeded != 1 || res.Failed != 1 || len(res.Steps) != 2 {
		t.Fatalf("unexpected restore result: %+v", res)
	}
	k51000 := finsql.ObjectKey{Type: "Codeunit", ID: 51000}
	k51002 := finsql.ObjectKey{Type: "Table", ID: 51002}
	if res.Steps[0].Key != k51000 || !res.Steps[0].OK || res.Steps[0].Action != "restore" || res.Steps[0].Path != codPath {
		t.Fatalf("restore step 0 = %+v", res.Steps[0])
	}
	if res.Steps[1].Key != k51002 || res.Steps[1].OK || res.Steps[1].Code != i18n.NavSyncCodeNoBaseObject ||
		res.Steps[1].Message != i18n.NavSyncMessage(config.LanguageENU, i18n.NavSyncCodeNoBaseObject) {
		t.Fatalf("restore step 1 = %+v", res.Steps[1])
	}
	if len(db.importCalls) != 1 || db.importCalls[0].key != k51000 || db.importCalls[0].text != baseText || db.importCalls[0].modified {
		t.Fatalf("restore import = %+v", db.importCalls)
	}
	if len(db.validateCalls) != 1 || db.validateCalls[0].modified {
		t.Fatalf("restore validate = %+v", db.validateCalls)
	}
	if len(db.compileCalls) != 1 || db.compileCalls[0] != k51000 {
		t.Fatalf("restore compile = %+v", db.compileCalls)
	}

	// Explicit key outside branch changes, compile skipped.
	db2 := newFakeDB(statuses)
	svc.db = db2
	compile := false
	res, err = svc.Run(context.Background(), RunRequest{
		Mode:    ModeRestore,
		Keys:    []finsql.ObjectKey{{Type: "Page", ID: 51001}},
		Compile: &compile,
	})
	if err != nil {
		t.Fatalf("Run explicit restore: %v", err)
	}
	if res.Status != "succeeded" || res.Succeeded != 1 || res.Failed != 0 || len(res.Steps) != 1 ||
		!res.Steps[0].OK || res.Steps[0].Key != (finsql.ObjectKey{Type: "Page", ID: 51001}) ||
		res.Steps[0].Path != pagPath || res.Steps[0].Action != "restore" {
		t.Fatalf("unexpected explicit restore: %+v", res)
	}
	if len(db2.importCalls) != 1 || db2.importCalls[0].text != pageText || db2.importCalls[0].modified || len(db2.compileCalls) != 0 {
		t.Fatalf("explicit restore calls: import=%+v compile=%+v", db2.importCalls, db2.compileCalls)
	}

	// Explicit missing base key fails with NO_BASE_OBJECT and no import.
	db3 := newFakeDB(statuses)
	svc.db = db3
	res, err = svc.Run(context.Background(), RunRequest{
		Mode: ModeRestore,
		Keys: []finsql.ObjectKey{{Type: "Codeunit", ID: 51999}},
	})
	if err != nil {
		t.Fatalf("Run missing restore: %v", err)
	}
	if res.Status != "failed" || res.Failed != 1 || len(res.Steps) != 1 || res.Steps[0].Code != i18n.NavSyncCodeNoBaseObject {
		t.Fatalf("missing restore result = %+v", res)
	}
	if len(db3.importCalls) != 0 || len(db3.compileCalls) != 0 {
		t.Fatalf("missing restore must not write: import=%d compile=%d", len(db3.importCalls), len(db3.compileCalls))
	}
}

func TestRunExportModifiedAndById(t *testing.T) {
	repo := newRepo(t)
	cfg := testConfig()
	naming := cfg.FileNaming
	existingPath := naming.FormatFilename("Codeunit", 52000, "ExistingModified")
	writeRepoFile(t, repo, existingPath, "OLD FILE\r\n")
	commitAll(t, repo, "add existing object")
	svc, db := newService(t, repo, cfg, nil)
	k52000 := finsql.ObjectKey{Type: "Codeunit", ID: 52000}
	k52001 := finsql.ObjectKey{Type: "Codeunit", ID: 52001}
	k52002 := finsql.ObjectKey{Type: "Page", ID: 52002}
	db.statuses = map[finsql.ObjectKey]finsql.ObjectStatus{
		k52000: statusOf(k52000, "ExistingModified", true, true, false, ""),
		k52001: statusOf(k52001, "NewModified", true, true, false, ""),
		k52002: statusOf(k52002, "ByID", true, false, false, ""),
	}
	db.exportObjects = map[finsql.ObjectKey]string{
		k52000: "NEW EXISTING\r\n",
		k52001: "NEW FILE\r\n",
		k52002: "BY ID TEXT\r\n",
	}

	res, err := svc.Run(context.Background(), RunRequest{Mode: ModeExport, All: true})
	if err != nil {
		t.Fatalf("Run exportModified: %v", err)
	}
	if res.Status != "succeeded" || res.Succeeded != 2 || res.Failed != 0 || len(res.Steps) != 2 {
		t.Fatalf("unexpected export result: %+v", res)
	}
	if db.batchCalls != 1 || db.exportCalls != 0 {
		t.Fatalf("batchCalls=%d exportCalls=%d, want 1 and 0", db.batchCalls, db.exportCalls)
	}
	wantBatch := [][]finsql.ObjectKey{{k52000, k52001}}
	if !reflect.DeepEqual(db.batchKeys, wantBatch) {
		t.Fatalf("batch keys = %v, want %v", db.batchKeys, wantBatch)
	}
	newPath := filepath.ToSlash(filepath.Join("export", "c52001 - NewModified.txt"))
	if res.Steps[0].Path != existingPath || res.Steps[1].Path != newPath ||
		res.Steps[0].Action != "export" || !res.Steps[0].OK || !res.Steps[1].OK {
		t.Fatalf("export steps = %+v", res.Steps)
	}
	if got := readFile(t, filepath.Join(repo, filepath.FromSlash(existingPath))); got != "NEW EXISTING\r\n" {
		t.Fatalf("existing content = %q", got)
	}
	if got := readFile(t, filepath.Join(repo, filepath.FromSlash(newPath))); got != "NEW FILE\r\n" {
		t.Fatalf("new content = %q", got)
	}

	// exportById exports even objects with Modified=No.
	db2 := newFakeDB(db.statuses)
	db2.exportObjects = db.exportObjects
	svc.db = db2
	res, err = svc.Run(context.Background(), RunRequest{
		Mode: ModeExportByID,
		Keys: []finsql.ObjectKey{k52000, k52002},
	})
	if err != nil {
		t.Fatalf("Run exportById: %v", err)
	}
	if res.Status != "succeeded" || res.Succeeded != 2 || res.Failed != 0 || db2.batchCalls != 1 || db2.exportCalls != 0 {
		t.Fatalf("exportById result=%+v batch=%d single=%d", res, db2.batchCalls, db2.exportCalls)
	}
	byIDPath := filepath.ToSlash(filepath.Join("export", "p52002 - ByID.txt"))
	if !reflect.DeepEqual(db2.batchKeys, [][]finsql.ObjectKey{{k52000, k52002}}) {
		t.Fatalf("exportById batch keys = %v", db2.batchKeys)
	}
	if res.Steps[0].Path != existingPath || res.Steps[1].Path != byIDPath {
		t.Fatalf("exportById paths = %+v", res.Steps)
	}
	if got := readFile(t, filepath.Join(repo, filepath.FromSlash(byIDPath))); got != "BY ID TEXT\r\n" {
		t.Fatalf("by-id content = %q", got)
	}

	// Missing key fails with NOT_FOUND and never calls batch export.
	db3 := newFakeDB(db.statuses)
	db3.exportObjects = db.exportObjects
	svc.db = db3
	res, err = svc.Run(context.Background(), RunRequest{
		Mode: ModeExportByID,
		Keys: []finsql.ObjectKey{{Type: "Codeunit", ID: 59999}},
	})
	if err != nil {
		t.Fatalf("Run missing exportById: %v", err)
	}
	if res.Status != "failed" || res.Failed != 1 || len(res.Steps) != 1 ||
		res.Steps[0].Code != i18n.NavSyncCodeNotFound || db3.batchCalls != 0 {
		t.Fatalf("missing exportById result=%+v batch=%d", res, db3.batchCalls)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}

func TestRunCompileExisting(t *testing.T) {
	repo := newRepo(t)
	svc, db := newService(t, repo, nil, nil)
	k1 := finsql.ObjectKey{Type: "Codeunit", ID: 53000}
	k2 := finsql.ObjectKey{Type: "Codeunit", ID: 53001}
	db.statuses = map[finsql.ObjectKey]finsql.ObjectStatus{
		k1: statusOf(k1, "Alpha", false, false, false, ""),
		k2: statusOf(k2, "Beta", false, true, false, ""),
	}
	var progress []string
	svc.opts.Progress = func(done, total int, key finsql.ObjectKey, step string) {
		progress = append(progress, fmt.Sprintf("%d/%d:%s:%d:%s", done, total, key.Type, key.ID, step))
	}
	res, err := svc.Run(context.Background(), RunRequest{Mode: ModeCompile, All: true})
	if err != nil {
		t.Fatalf("Run compile: %v", err)
	}
	if res.Status != "succeeded" || res.Succeeded != 2 || res.Failed != 0 || len(res.Steps) != 2 {
		t.Fatalf("compile result = %+v", res)
	}
	if !reflect.DeepEqual(db.compileCalls, []finsql.ObjectKey{k1, k2}) {
		t.Fatalf("compile calls = %v", db.compileCalls)
	}
	if len(db.importCalls) != 0 || len(db.validateCalls) != 0 || db.batchCalls != 0 || db.exportCalls != 0 {
		t.Fatalf("compile called unrelated DB methods: %+v", db)
	}
	for i, step := range res.Steps {
		if step.Key != []finsql.ObjectKey{k1, k2}[i] || step.Action != "compile" || !step.OK || step.Path != "" {
			t.Fatalf("compile step %d = %+v", i, step)
		}
	}
	wantProgress := []string{"0/2:Codeunit:53000:compile", "1/2:Codeunit:53001:compile"}
	if !reflect.DeepEqual(progress, wantProgress) {
		t.Fatalf("progress = %v, want %v", progress, wantProgress)
	}
}

func TestBaseResolutionErrors(t *testing.T) {
	repo := newRepo(t)
	svc, db := newService(t, repo, nil, nil)
	ctx := context.Background()

	badBase := Base{Auto: true, Ref: "master"}
	_, err := svc.Status(ctx, badBase)
	requireCode(t, err, i18n.NavSyncCodeInvalidRequest)
	_, err = svc.List(ctx, ListRequest{Mode: ModeImport, Base: badBase})
	requireCode(t, err, i18n.NavSyncCodeInvalidRequest)
	_, err = svc.DiffObject(ctx, finsql.ObjectKey{Type: "Codeunit", ID: 1}, badBase)
	requireCode(t, err, i18n.NavSyncCodeInvalidRequest)
	_, err = svc.Run(ctx, RunRequest{Mode: ModeImport, All: true, Base: badBase})
	requireCode(t, err, i18n.NavSyncCodeInvalidRequest)
	if db.statusCalls != 0 || db.oneCalls != 0 || len(db.importCalls) != 0 {
		t.Fatalf("invalid base touched DB: %+v", db)
	}

	missing := Base{Ref: "refs/heads/missing"}
	_, err = svc.Status(ctx, missing)
	requireCode(t, err, i18n.NavSyncCodeBaseRef)
	_, err = svc.List(ctx, ListRequest{Mode: ModeImport, Base: missing})
	requireCode(t, err, i18n.NavSyncCodeBaseRef)
	_, err = svc.DiffObject(ctx, finsql.ObjectKey{Type: "Codeunit", ID: 1}, missing)
	requireCode(t, err, i18n.NavSyncCodeBaseRef)
	_, err = svc.Run(ctx, RunRequest{Mode: ModeImport, All: true, Base: missing})
	requireCode(t, err, i18n.NavSyncCodeBaseRef)
	if db.statusCalls != 0 || len(db.importCalls) != 0 {
		t.Fatalf("missing base touched DB: %+v", db)
	}

	_, err = svc.Status(ctx, Base{Ref: "bad ref"})
	requireCode(t, err, i18n.NavSyncCodeInvalidRequest)
}

func TestRunSelectionValidationZeroWrites(t *testing.T) {
	repo := newRepo(t)
	svc, db := newService(t, repo, nil, nil)
	k := finsql.ObjectKey{Type: "Codeunit", ID: 54000}
	db.statuses = map[finsql.ObjectKey]finsql.ObjectStatus{
		k: statusOf(k, "Obj", true, true, false, ""),
	}
	ctx := context.Background()
	cases := []RunRequest{
		{Mode: ModeImport, All: true, Keys: []finsql.ObjectKey{k}},
		{Mode: ModeImport},
		{Mode: ModeExportByID, All: true},
		{Mode: ModeExportByID, All: false, Keys: nil},
		{Mode: ModeImport, Keys: []finsql.ObjectKey{k, k}},
		{Mode: ModeImport, Keys: []finsql.ObjectKey{{Type: "codeunit", ID: 54000}}},
		{Mode: ModeImport, Keys: []finsql.ObjectKey{{Type: "Codeunit", ID: 0}}},
		{Mode: "unknown"},
	}
	for i, req := range cases {
		_, err := svc.Run(ctx, req)
		requireCode(t, err, i18n.NavSyncCodeInvalidRequest)
		if db.statusCalls != 0 {
			t.Fatalf("case %d called Statuses", i)
		}
	}
	if db.statusCalls != 0 || len(db.importCalls) != 0 || len(db.compileCalls) != 0 || db.batchCalls != 0 || db.exportCalls != 0 {
		t.Fatalf("validation failure caused writes/calls: %+v", db)
	}
}

func TestSchemaSyncRequirementOnlyForWrites(t *testing.T) {
	repo := newRepo(t)
	cfg := testConfig()
	cfg.Finsql.SynchronizeSchemaChanges = "no"
	naming := cfg.FileNaming

	cuPath := naming.FormatFilename("Codeunit", 55000, "NonTableObj")
	tblPath := naming.FormatFilename("Table", 55001, "SchemaTable")
	writeRepoFile(t, repo, cuPath, objectText("Codeunit", 55000, "NonTableObj", "base"))
	writeRepoFile(t, repo, tblPath, objectText("Table", 55001, "SchemaTable", "base"))
	commitAll(t, repo, "add base objects")

	runGit(t, repo, "checkout", "-b", "feature")
	writeRepoFile(t, repo, cuPath, objectText("Codeunit", 55000, "NonTableObj", "branch"))
	commitAll(t, repo, "modify codeunit only")

	cuKey := finsql.ObjectKey{Type: "Codeunit", ID: 55000}
	tblKey := finsql.ObjectKey{Type: "Table", ID: 55001}
	ctx := context.Background()

	// 1. With synchronizeschemachanges="no", non-Table objects (Codeunit) are
	// allowed in Import, Restore, Compile, and Export.
	svc, db := newService(t, repo, cfg, nil)
	db.statuses = map[finsql.ObjectKey]finsql.ObjectStatus{
		cuKey:  statusOf(cuKey, "NonTableObj", false, true, false, ""),
		tblKey: statusOf(tblKey, "SchemaTable", true, true, false, ""),
	}
	db.exportObjects = map[finsql.ObjectKey]string{
		cuKey:  "UPDATED_CU\r\n",
		tblKey: "UPDATED_TBL\r\n",
	}

	for _, req := range []RunRequest{
		{Mode: ModeImport, Keys: []finsql.ObjectKey{cuKey}},
		{Mode: ModeRestore, Keys: []finsql.ObjectKey{cuKey}},
		{Mode: ModeCompile, Keys: []finsql.ObjectKey{cuKey}},
	} {
		res, err := svc.Run(ctx, req)
		if err != nil {
			t.Fatalf("non-table %s with schemaSync=no failed: %v", req.Mode, err)
		}
		if res.Status != "succeeded" || res.Succeeded != 1 {
			t.Fatalf("non-table %s result = %+v", req.Mode, res)
		}
	}

	// 2. Explicit Table key fails fast with SCHEMA_SYNC_REQUIRED without touching DB.
	svcTbl, dbTbl := newService(t, repo, cfg, nil)
	dbTbl.statuses = map[finsql.ObjectKey]finsql.ObjectStatus{
		tblKey: statusOf(tblKey, "SchemaTable", false, true, false, ""),
	}
	for _, req := range []RunRequest{
		{Mode: ModeImport, Keys: []finsql.ObjectKey{tblKey}},
		{Mode: ModeRestore, Keys: []finsql.ObjectKey{tblKey}},
		{Mode: ModeCompile, Keys: []finsql.ObjectKey{tblKey}},
	} {
		_, err := svcTbl.Run(ctx, req)
		requireCode(t, err, i18n.NavSyncCodeSchemaSyncRequired)
		if !strings.Contains(err.Error(), "synchronizeschemachanges") {
			t.Fatalf("expected actionable message mentioning synchronizeschemachanges, got %q", err.Error())
		}
	}
	if dbTbl.statusCalls != 0 || len(dbTbl.importCalls) != 0 || len(dbTbl.compileCalls) != 0 || dbTbl.batchCalls != 0 {
		t.Fatalf("explicit table key with schemaSync=no touched DB: %+v", dbTbl)
	}

	// 3. Export still works for Table objects even when schemaSync=no.
	dbTbl.exportObjects = map[finsql.ObjectKey]string{tblKey: "UPDATED_TBL\r\n"}
	resExp, err := svcTbl.Run(ctx, RunRequest{Mode: ModeExport, Keys: []finsql.ObjectKey{tblKey}})
	if err != nil || resExp.Status != "succeeded" || resExp.Succeeded != 1 {
		t.Fatalf("export Table with schemaSync=no: res=%+v err=%v", resExp, err)
	}

	// 4. All=true rejects when resolved candidates include a Table, before any writes.
	writeRepoFile(t, repo, tblPath, objectText("Table", 55001, "SchemaTable", "branch"))
	commitAll(t, repo, "modify table")
	svcAll, dbAll := newService(t, repo, cfg, nil)
	dbAll.statuses = map[finsql.ObjectKey]finsql.ObjectStatus{
		cuKey:  statusOf(cuKey, "NonTableObj", false, false, false, ""),
		tblKey: statusOf(tblKey, "SchemaTable", false, false, false, ""),
	}
	for _, req := range []RunRequest{
		{Mode: ModeImport, All: true},
		{Mode: ModeRestore, All: true},
		{Mode: ModeCompile, All: true},
	} {
		_, err := svcAll.Run(ctx, req)
		requireCode(t, err, i18n.NavSyncCodeSchemaSyncRequired)
	}
	if len(dbAll.importCalls) != 0 || len(dbAll.compileCalls) != 0 {
		t.Fatalf("All=true with Table and schemaSync=no wrote to DB: %+v", dbAll)
	}

	// 5. synchronizeschemachanges="force" is always rejected with INVALID_CONFIG even for Codeunit.
	forceCfg := testConfig()
	forceCfg.Finsql.SynchronizeSchemaChanges = "force"
	svcForce, dbForce := newService(t, repo, forceCfg, nil)
	_, err = svcForce.Run(ctx, RunRequest{Mode: ModeRestore, Keys: []finsql.ObjectKey{cuKey}})
	requireCode(t, err, i18n.NavSyncCodeInvalidConfig)
	if dbForce.statusCalls != 0 || len(dbForce.importCalls) != 0 || len(dbForce.compileCalls) != 0 {
		t.Fatalf("schemaSync=force touched DB: %+v", dbForce)
	}
}

func TestLockedObjectBlocksImportAndCompile(t *testing.T) {
	repo := newRepo(t)
	naming := testConfig().FileNaming
	path := naming.FormatFilename("Codeunit", 56000, "LockedObj")
	runGit(t, repo, "checkout", "-b", "feature")
	writeRepoFile(t, repo, path, objectText("Codeunit", 56000, "LockedObj", "worktree"))
	commitAll(t, repo, "add locked object")
	svc, db := newService(t, repo, nil, nil)
	k := finsql.ObjectKey{Type: "Codeunit", ID: 56000}
	db.statuses = map[finsql.ObjectKey]finsql.ObjectStatus{
		k: statusOf(k, "LockedObj", true, false, true, "ADMIN"),
	}
	res, err := svc.Run(context.Background(), RunRequest{Mode: ModeImport, All: true})
	if err != nil {
		t.Fatalf("Run locked import: %v", err)
	}
	if res.Status != "failed" || res.Failed != 1 || len(res.Steps) != 1 || res.Steps[0].Code != i18n.NavSyncCodeObjectLocked || res.Steps[0].OK {
		t.Fatalf("locked import result = %+v", res)
	}
	if len(db.validateCalls) != 0 || len(db.importCalls) != 0 || len(db.compileCalls) != 0 {
		t.Fatalf("locked object was written: validate=%d import=%d compile=%d", len(db.validateCalls), len(db.importCalls), len(db.compileCalls))
	}

	db2 := newFakeDB(map[finsql.ObjectKey]finsql.ObjectStatus{
		k: statusOf(k, "LockedObj", false, false, true, "ADMIN"),
	})
	svc.db = db2
	res, err = svc.Run(context.Background(), RunRequest{Mode: ModeCompile, All: true})
	if err != nil {
		t.Fatalf("Run locked compile: %v", err)
	}
	if res.Status != "failed" || res.Failed != 1 || len(res.Steps) != 1 || res.Steps[0].Code != i18n.NavSyncCodeObjectLocked {
		t.Fatalf("locked compile result = %+v", res)
	}
	if len(db2.compileCalls) != 0 {
		t.Fatalf("locked object compiled: %+v", db2.compileCalls)
	}
}

func TestGuardBlocksImportAndExport(t *testing.T) {
	repo := newRepo(t)
	naming := testConfig().FileNaming
	path := naming.FormatFilename("Codeunit", 57000, "Guarded")
	writeRepoFile(t, repo, path, "BASE\r\n")
	runGit(t, repo, "add", "-A")
	runGit(t, repo, "commit", "-m", "base guarded")
	runGit(t, repo, "checkout", "-b", "feature")
	worktreeText := objectText("Codeunit", 57000, "Guarded", "worktree text")
	writeRepoFile(t, repo, path, worktreeText)
	commitAll(t, repo, "feature guarded")
	k := finsql.ObjectKey{Type: "Codeunit", ID: 57000}
	var guardedPaths []string
	guard := func(p string) error {
		guardedPaths = append(guardedPaths, p)
		return errors.New("unsaved buffer")
	}
	svc, db := newService(t, repo, nil, func(o *Options) { o.Guard = guard })
	db.statuses = map[finsql.ObjectKey]finsql.ObjectStatus{
		k: statusOf(k, "Guarded", true, true, false, ""),
	}
	db.exportObjects = map[finsql.ObjectKey]string{k: "DB TEXT\r\n"}
	ctx := context.Background()

	list, err := svc.List(ctx, ListRequest{Mode: ModeImport})
	if err != nil || len(list.Items) != 1 || list.Items[0].Warning != i18n.NavSyncCodeUnsavedDocument || list.Items[0].Selectable {
		t.Fatalf("guarded import list = %+v, %v", list, err)
	}
	list, err = svc.List(ctx, ListRequest{Mode: ModeExport})
	if err != nil || len(list.Items) != 1 || list.Items[0].Warning != i18n.NavSyncCodeUnsavedDocument || list.Items[0].Selectable {
		t.Fatalf("guarded export list = %+v, %v", list, err)
	}

	res, err := svc.Run(ctx, RunRequest{Mode: ModeImport, All: true})
	if err != nil {
		t.Fatalf("Run guarded import: %v", err)
	}
	if res.Status != "failed" || len(res.Steps) != 1 || res.Steps[0].Code != i18n.NavSyncCodeUnsavedDocument ||
		len(db.importCalls) != 0 || len(db.validateCalls) != 0 || len(db.compileCalls) != 0 {
		t.Fatalf("guarded import result=%+v calls=%+v", res, db)
	}

	db2 := newFakeDB(db.statuses)
	db2.exportObjects = db.exportObjects
	svc.db = db2
	res, err = svc.Run(ctx, RunRequest{Mode: ModeExport, All: true})
	if err != nil {
		t.Fatalf("Run guarded export: %v", err)
	}
	if res.Status != "failed" || len(res.Steps) != 1 || res.Steps[0].Code != i18n.NavSyncCodeUnsavedDocument || db2.batchCalls != 0 {
		t.Fatalf("guarded export result=%+v batch=%d", res, db2.batchCalls)
	}
	if got := readFile(t, filepath.Join(repo, path)); got != worktreeText {
		t.Fatalf("guarded file overwritten: %q", got)
	}
	wantAbs, err := filepath.EvalSymlinks(filepath.Join(repo, filepath.FromSlash(path)))
	if err != nil {
		t.Fatal(err)
	}
	wantAbs = filepath.Clean(wantAbs)
	found := false
	for _, p := range guardedPaths {
		if p == wantAbs {
			found = true
		}
	}
	if !found {
		t.Fatalf("Guard paths %v did not include %q", guardedPaths, wantAbs)
	}
}

func TestPathSafetyAndAccessDenied(t *testing.T) {
	repo := newRepo(t)
	for _, rel := range []string{"ok.txt", "sub/ok.txt"} {
		if !safePath(repo, rel) {
			t.Fatalf("safePath(%q) rejected valid path", rel)
		}
	}
	for _, rel := range []string{"../evil.txt", ".git/config", "CON.txt", "sub/CON.txt", "a/../../evil.txt", "C:/abs.txt", "/abs.txt", "a:b.txt"} {
		if safePath(repo, rel) {
			t.Fatalf("safePath(%q) accepted unsafe path", rel)
		}
	}

	cfg := testConfig()
	cfg.NavSync.ExportDir = "."
	cfg.FileNaming.Template = "../{prefix}{id}.txt"
	svc, db := newService(t, repo, cfg, nil)
	k := finsql.ObjectKey{Type: "Codeunit", ID: 58000}
	db.statuses = map[finsql.ObjectKey]finsql.ObjectStatus{
		k: statusOf(k, "Unsafe", true, true, false, ""),
	}
	db.exportObjects = map[finsql.ObjectKey]string{k: "SHOULD NOT WRITE\r\n"}
	list, err := svc.List(context.Background(), ListRequest{Mode: ModeExport})
	if err != nil {
		t.Fatalf("List unsafe export: %v", err)
	}
	if len(list.Items) != 1 || list.Items[0].Warning != i18n.NavSyncCodeAccessDenied || list.Items[0].Selectable {
		t.Fatalf("unsafe export list = %+v", list.Items)
	}
	if list.Items[0].Path != "../c58000.txt" {
		t.Fatalf("unsafe computed path = %q", list.Items[0].Path)
	}
	res, err := svc.Run(context.Background(), RunRequest{Mode: ModeExport, All: true})
	if err != nil {
		t.Fatalf("Run unsafe export: %v", err)
	}
	if res.Status != "failed" || len(res.Steps) != 1 || res.Steps[0].Code != i18n.NavSyncCodeAccessDenied || db.batchCalls != 0 {
		t.Fatalf("unsafe export result=%+v batch=%d", res, db.batchCalls)
	}
}

func TestContextCancellationStopsRun(t *testing.T) {
	repo := newRepo(t)
	svc, db := newService(t, repo, nil, nil)
	keys := []finsql.ObjectKey{
		{Type: "Codeunit", ID: 59000},
		{Type: "Codeunit", ID: 59001},
		{Type: "Codeunit", ID: 59002},
	}
	statuses := map[finsql.ObjectKey]finsql.ObjectStatus{}
	for _, k := range keys {
		statuses[k] = statusOf(k, fmt.Sprintf("Obj%d", k.ID), false, false, false, "")
	}
	db.statuses = statuses
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	db.compileFunc = func(c context.Context, key finsql.ObjectKey) (finsql.Result, error) {
		if len(db.compileCalls) == 2 {
			cancel()
		}
		return finsql.Result{ObjectType: key.Type, ObjectID: key.ID, OK: true}, nil
	}
	res, err := svc.Run(ctx, RunRequest{Mode: ModeCompile, All: true})
	if err != nil {
		t.Fatalf("Run cancelled: %v", err)
	}
	if !reflect.DeepEqual(db.compileCalls, keys[:2]) {
		t.Fatalf("compile calls = %v, want %v", db.compileCalls, keys[:2])
	}
	if res.Status != "cancelled" || res.Succeeded != 1 || res.Failed != 1 || len(res.Steps) != 2 {
		t.Fatalf("cancelled result = %+v", res)
	}
	if !res.Steps[0].OK || res.Steps[1].OK || res.Steps[1].Code != i18n.NavSyncCodeCancelled ||
		res.Steps[1].Message != i18n.NavSyncMessage(config.LanguageENU, i18n.NavSyncCodeCancelled) {
		t.Fatalf("cancelled steps = %+v", res.Steps)
	}
}

func TestPartialCompileFailureWithDiagnostics(t *testing.T) {
	repo := newRepo(t)
	naming := testConfig().FileNaming
	runGit(t, repo, "checkout", "-b", "feature")
	k1 := finsql.ObjectKey{Type: "Codeunit", ID: 60000}
	k2 := finsql.ObjectKey{Type: "Codeunit", ID: 60001}
	p1 := naming.FormatFilename("Codeunit", 60000, "BadCompile")
	p2 := naming.FormatFilename("Codeunit", 60001, "GoodCompile")
	writeRepoFile(t, repo, p1, objectText("Codeunit", 60000, "BadCompile", "one"))
	writeRepoFile(t, repo, p2, objectText("Codeunit", 60001, "GoodCompile", "two"))
	commitAll(t, repo, "add two objects")
	svc, db := newService(t, repo, nil, nil)
	db.statuses = map[finsql.ObjectKey]finsql.ObjectStatus{
		k1: statusOf(k1, "BadCompile", true, false, false, ""),
		k2: statusOf(k2, "GoodCompile", true, false, false, ""),
	}
	wantDiags := []finsql.Diagnostic{{Message: "compile error", Severity: "error", Line: 3, Start: 10, End: 20}}
	db.compileFunc = func(ctx context.Context, key finsql.ObjectKey) (finsql.Result, error) {
		if key == k1 {
			return finsql.Result{ObjectType: key.Type, ObjectID: key.ID, OK: false, Diagnostics: wantDiags}, nil
		}
		return finsql.Result{ObjectType: key.Type, ObjectID: key.ID, OK: true}, nil
	}
	res, err := svc.Run(context.Background(), RunRequest{Mode: ModeImport, All: true})
	if err != nil {
		t.Fatalf("Run partial: %v", err)
	}
	if res.Status != "partial" || res.Succeeded != 1 || res.Failed != 1 || len(res.Steps) != 2 {
		t.Fatalf("partial result = %+v", res)
	}
	wantLog := []string{
		"validate:Codeunit:60000", "validate:Codeunit:60001",
		"import:Codeunit:60000", "import:Codeunit:60001",
		"compile:Codeunit:60000", "compile:Codeunit:60001",
	}
	if !reflect.DeepEqual(db.callLog, wantLog) {
		t.Fatalf("partial call order = %v, want %v", db.callLog, wantLog)
	}
	if res.Steps[0].Key != k1 || res.Steps[0].OK || res.Steps[0].Code != i18n.NavSyncCodeCompileFailed ||
		res.Steps[0].Message != i18n.NavSyncMessage(config.LanguageENU, i18n.NavSyncCodeCompileFailed) ||
		!reflect.DeepEqual(res.Steps[0].Diagnostics, wantDiags) {
		t.Fatalf("partial failed step = %+v", res.Steps[0])
	}
	if res.Steps[1].Key != k2 || !res.Steps[1].OK || res.Steps[1].Code != "" {
		t.Fatalf("partial succeeded step = %+v", res.Steps[1])
	}
}

func TestBranchRenameExistingFileWins(t *testing.T) {
	cases := []struct {
		name    string
		typ     string
		id      int
		oldName string
		newName string
		oldDir  string
		newDir  string
	}{
		{
			name:    "moved_between_dirs",
			typ:     "Codeunit",
			id:      50000,
			oldName: "Old",
			newName: "New",
			oldDir:  "A_Old",
			newDir:  "Z_New",
		},
		{
			name:    "renamed_same_dir",
			typ:     "Table",
			id:      50000,
			oldName: "Alpha",
			newName: "Beta",
			oldDir:  ".",
			newDir:  ".",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := newRepo(t)
			naming := testConfig().FileNaming
			oldBase := naming.FormatFilename(tc.typ, tc.id, tc.oldName)
			newBase := naming.FormatFilename(tc.typ, tc.id, tc.newName)
			oldRel := filepath.ToSlash(filepath.Join(tc.oldDir, oldBase))
			newRel := filepath.ToSlash(filepath.Join(tc.newDir, newBase))
			writeRepoFile(t, repo, oldRel, objectText(tc.typ, tc.id, tc.oldName, "base body"))
			runGit(t, repo, "add", "-A")
			runGit(t, repo, "commit", "-m", "add old object")
			runGit(t, repo, "checkout", "-b", "feature")
			if err := os.Remove(filepath.Join(repo, filepath.FromSlash(oldRel))); err != nil {
				t.Fatal(err)
			}
			featureText := objectText(tc.typ, tc.id, tc.newName, "feature body")
			writeRepoFile(t, repo, newRel, featureText)
			commitAll(t, repo, "rename object")

			svc, db := newService(t, repo, nil, nil)
			key := finsql.ObjectKey{Type: tc.typ, ID: tc.id}
			db.statuses = map[finsql.ObjectKey]finsql.ObjectStatus{
				key: statusOf(key, tc.newName, true, false, false, ""),
			}
			ctx := context.Background()

			summary, err := svc.Summary(ctx, Base{})
			if err != nil {
				t.Fatalf("Summary: %v", err)
			}
			if len(summary.BranchChanges) != 1 {
				t.Fatalf("branch changes = %+v, want one", summary.BranchChanges)
			}
			branchItem := summary.BranchChanges[0]
			if branchItem.Key != key || branchItem.Path != newRel || branchItem.Name != tc.newName ||
				!branchItem.Selectable || branchItem.Warning == i18n.NavSyncCodeDeleted || branchItem.Warning != "" {
				t.Fatalf("branch item = %+v, want path %q selectable without warning", branchItem, newRel)
			}

			list, err := svc.List(ctx, ListRequest{Mode: ModeImport})
			if err != nil {
				t.Fatalf("List: %v", err)
			}
			if len(list.Items) != 1 {
				t.Fatalf("list items = %+v, want one", list.Items)
			}
			item := list.Items[0]
			if item.Key != key || item.Path != newRel || item.Name != tc.newName ||
				!item.Selectable || item.Warning != "" || item.Warning == i18n.NavSyncCodeDeleted {
				t.Fatalf("list item = %+v, want path %q selectable without DELETED", item, newRel)
			}

			run, err := svc.Run(ctx, RunRequest{Mode: ModeImport, All: true})
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			if run.Status != "succeeded" || run.Succeeded != 1 || run.Failed != 0 || len(run.Steps) != 1 {
				t.Fatalf("run result = %+v", run)
			}
			if !run.Steps[0].OK || run.Steps[0].Key != key || run.Steps[0].Path != newRel {
				t.Fatalf("run step = %+v, want OK with path %q", run.Steps[0], newRel)
			}
			if len(db.importCalls) != 1 || db.importCalls[0].key != key || db.importCalls[0].text != featureText {
				t.Fatalf("import calls = %+v, want one import of %q", db.importCalls, newRel)
			}
		})
	}
}

func TestDiffObjectRenamedFallsBackToBaseIndex(t *testing.T) {
	repo := newRepo(t)
	naming := testConfig().FileNaming
	oldRel := "A_Old/" + naming.FormatFilename("Codeunit", 50100, "Old")
	newRel := "Z_New/" + naming.FormatFilename("Codeunit", 50100, "New")
	baseText := objectText("Codeunit", 50100, "Old", "base body")
	featureText := objectText("Codeunit", 50100, "New", "feature body")
	writeRepoFile(t, repo, oldRel, baseText)
	runGit(t, repo, "add", "-A")
	runGit(t, repo, "commit", "-m", "add base object")
	runGit(t, repo, "checkout", "-b", "feature")
	if err := os.Remove(filepath.Join(repo, filepath.FromSlash(oldRel))); err != nil {
		t.Fatal(err)
	}
	writeRepoFile(t, repo, newRel, featureText)
	commitAll(t, repo, "rename object")

	svc, db := newService(t, repo, nil, nil)
	diff, err := svc.DiffObject(context.Background(), finsql.ObjectKey{Type: "Codeunit", ID: 50100}, Base{})
	if err != nil {
		t.Fatalf("DiffObject: %v", err)
	}
	if diff.Path != newRel || diff.File != featureText || diff.Base != baseText || diff.DB != "" {
		t.Fatalf("diff = %+v, want path=%q file=new base=old", diff, newRel)
	}
	if db.oneCalls != 1 || db.exportCalls != 0 {
		t.Fatalf("diff DB calls = %+v", db)
	}
}

func TestExportFindsWorktreeFileWithNonTemplateName(t *testing.T) {
	repo := newRepo(t)
	cfg := testConfig()
	naming := cfg.FileNaming
	customRel := "custom_name.txt"
	worktreeText := objectText("Codeunit", 50200, "CustomName", "custom worktree body")
	writeRepoFile(t, repo, customRel, worktreeText)
	commitAll(t, repo, "add custom named object")

	ctx := context.Background()
	idx, err := loadWorktreeIndex(ctx, repo, naming, true)
	if err != nil {
		t.Fatalf("loadWorktreeIndex: %v", err)
	}
	key := finsql.ObjectKey{Type: "Codeunit", ID: 50200}
	entry, ok := idx[key]
	if !ok || entry.path != customRel || entry.name != "CustomName" || len(idx) != 1 {
		t.Fatalf("worktree index = %+v (entry %+v ok=%v), want %q", idx, entry, ok, customRel)
	}

	svc, db := newService(t, repo, cfg, nil)
	db.statuses = map[finsql.ObjectKey]finsql.ObjectStatus{
		key: statusOf(key, "CustomName", true, true, false, ""),
	}
	exportText := objectText("Codeunit", 50200, "CustomName", "db export body")
	db.exportObjects = map[finsql.ObjectKey]string{key: exportText}

	list, err := svc.List(ctx, ListRequest{Mode: ModeExport})
	if err != nil {
		t.Fatalf("List export: %v", err)
	}
	if len(list.Items) != 1 {
		t.Fatalf("list items = %+v, want one", list.Items)
	}
	item := list.Items[0]
	if item.Key != key || item.Path != customRel || !item.Selectable || item.Warning != "" || item.Warning == i18n.NavSyncCodeNewObject {
		t.Fatalf("export list item = %+v, want existing %q without NEW_OBJECT", item, customRel)
	}

	svc.db = newFakeDB(nil)
	diff, err := svc.DiffObject(ctx, key, Base{})
	if err != nil {
		t.Fatalf("DiffObject custom file: %v", err)
	}
	if diff.Path != customRel || diff.File != worktreeText || diff.DB != "" {
		t.Fatalf("diff = %+v, want worktree file %q", diff, customRel)
	}
	svc.db = db

	run, err := svc.Run(ctx, RunRequest{Mode: ModeExport, All: true})
	if err != nil {
		t.Fatalf("Run export: %v", err)
	}
	if run.Status != "succeeded" || run.Succeeded != 1 || run.Failed != 0 || len(run.Steps) != 1 {
		t.Fatalf("export result = %+v", run)
	}
	if !run.Steps[0].OK || run.Steps[0].Path != customRel || run.Steps[0].Key != key {
		t.Fatalf("export step = %+v, want in-place update of %q", run.Steps[0], customRel)
	}
	if got := readFile(t, filepath.Join(repo, filepath.FromSlash(customRel))); got != exportText {
		t.Fatalf("custom file content = %q, want %q", got, exportText)
	}
	duplicate := filepath.Join(repo, "export", naming.FormatFilename("Codeunit", 50200, "CustomName"))
	if _, err := os.Stat(duplicate); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("duplicate export file %q must not be created (stat err = %v)", duplicate, err)
	}
}

func TestGenuineDeletedObjectRemainsDeleted(t *testing.T) {
	repo := newRepo(t)
	naming := testConfig().FileNaming
	oldRel := naming.FormatFilename("Codeunit", 50300, "Gone")
	writeRepoFile(t, repo, oldRel, objectText("Codeunit", 50300, "Gone", "base body"))
	runGit(t, repo, "add", "-A")
	runGit(t, repo, "commit", "-m", "add base object")
	runGit(t, repo, "checkout", "-b", "feature")
	if err := os.Remove(filepath.Join(repo, filepath.FromSlash(oldRel))); err != nil {
		t.Fatal(err)
	}
	commitAll(t, repo, "delete object")

	svc, db := newService(t, repo, nil, nil)
	key := finsql.ObjectKey{Type: "Codeunit", ID: 50300}
	db.statuses = map[finsql.ObjectKey]finsql.ObjectStatus{
		key: statusOf(key, "Gone", true, false, false, ""),
	}
	ctx := context.Background()
	list, err := svc.List(ctx, ListRequest{Mode: ModeImport})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(list.Items) != 1 {
		t.Fatalf("list items = %+v, want one", list.Items)
	}
	item := list.Items[0]
	if item.Path != oldRel || item.Warning != i18n.NavSyncCodeDeleted || item.Selectable {
		t.Fatalf("deleted item = %+v, want DELETED and not selectable", item)
	}
	run, err := svc.Run(ctx, RunRequest{Mode: ModeImport, All: true})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if run.Status != "failed" || len(run.Steps) != 1 || run.Steps[0].OK || run.Steps[0].Code != i18n.NavSyncCodeDeleted {
		t.Fatalf("deleted run = %+v", run)
	}
	if len(db.importCalls) != 0 {
		t.Fatalf("deleted object must not be imported: %+v", db.importCalls)
	}
}

func TestLoadWorktreeIndexIgnoresNonNavTxt(t *testing.T) {
	repo := newRepo(t)
	writeRepoFile(t, repo, "notes.txt", "plain notes without an object header\r\n")
	commitAll(t, repo, "add notes")
	writeRepoFile(t, repo, "untracked_notes.txt", "more plain notes\r\n")

	idx, err := loadWorktreeIndex(context.Background(), repo, testConfig().FileNaming, true)
	if err != nil {
		t.Fatalf("loadWorktreeIndex: %v", err)
	}
	if len(idx) != 0 {
		t.Fatalf("non-NAV txt files must be ignored, got %+v", idx)
	}
}

func TestDiffObjectNewBranchObjectHasEmptyBase(t *testing.T) {
	repo := newRepo(t)
	naming := testConfig().FileNaming
	rel := naming.FormatFilename("Codeunit", 50400, "BrandNew")
	branchText := objectText("Codeunit", 50400, "BrandNew", "branch new body")
	runGit(t, repo, "checkout", "-b", "feature")
	writeRepoFile(t, repo, rel, branchText)
	commitAll(t, repo, "add new object")

	svc, db := newService(t, repo, nil, nil)
	diff, err := svc.DiffObject(context.Background(), finsql.ObjectKey{Type: "Codeunit", ID: 50400}, Base{})
	if err != nil {
		t.Fatalf("DiffObject: %v", err)
	}
	if diff.Path != rel || diff.File != branchText || diff.Base != "" || diff.DB != "" {
		t.Fatalf("diff = %+v, want new file without base", diff)
	}
	if db.oneCalls != 1 || db.exportCalls != 0 {
		t.Fatalf("diff DB calls = %+v", db)
	}
}

func TestListBaseRefs(t *testing.T) {
	repo := newRepo(t)
	runGit(t, repo, "branch", "alpha")
	runGit(t, repo, "update-ref", "refs/remotes/origin/main", "HEAD")
	runGit(t, repo, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	refs, err := ListBaseRefs(context.Background(), repo, "alpha")
	if err != nil {
		t.Fatalf("ListBaseRefs: %v", err)
	}
	if refs.ConfiguredRef != "alpha" || refs.AutoRef != "origin/main" || len(refs.Branches) != 3 {
		t.Fatalf("refs = %+v", refs)
	}
	// Local branches come first, sorted by full ref name.
	wantRefs := []string{"refs/heads/alpha", "refs/heads/master", "refs/remotes/origin/main"}
	for i, want := range wantRefs {
		if refs.Branches[i].Ref != want {
			t.Fatalf("branch %d = %+v, want ref %s", i, refs.Branches[i], want)
		}
	}
	if !refs.Branches[2].Remote || refs.Branches[2].Name != "origin/main" {
		t.Fatalf("remote branch = %+v", refs.Branches[2])
	}
}

func TestCountChangedLines(t *testing.T) {
	cases := []struct {
		name string
		a    string
		b    string
		want int
	}{
		{"identical", "a\nb\nc\n", "a\nb\nc\n", 0},
		{"crlf vs lf", "a\r\nb\r\nc\r\n", "a\nb\nc\n", 0},
		{"cr vs lf", "a\rb\rc\r", "a\nb\nc\n", 0},
		{"modify one line", "a\nb\nc\n", "a\nB\nc\n", 1},
		{"insert five lines", "a\nb\n", "a\n1\n2\n3\n4\n5\nb\n", 5},
		{"delete three lines", "a\nb\nc\nd\n", "a\n", 3},
		{"replace two with four", "a\nb\nc\nd\n", "a\nB\nC\nD\nE\nd\n", 4},
		{"multi hunk sum", "a\nb\nc\nd\ne\nf\ng\n", "a\nB\nc\nd\ne\nF\nG\nH\n", 4},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := CountChangedLines(tc.a, tc.b); got != tc.want {
				t.Fatalf("CountChangedLines(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
			}
			if got := CountChangedLines(tc.b, tc.a); got != tc.want {
				t.Fatalf("CountChangedLines reverse(%q, %q) = %d, want %d", tc.b, tc.a, got, tc.want)
			}
		})
	}
}

func TestExportCache(t *testing.T) {
	key := finsql.ObjectKey{Type: "Codeunit", ID: 100}
	const dbKey = "db1"
	cache := NewExportCache(2)
	if text, ok := cache.Get(dbKey, key, "RV1"); ok || text != "" {
		t.Fatalf("initial Get = %q, %v; want miss", text, ok)
	}
	cache.Put(dbKey, key, "RV1", "first")
	if text, ok := cache.Get(dbKey, key, "RV1"); !ok || text != "first" {
		t.Fatalf("Get after Put = %q, %v; want hit", text, ok)
	}
	cache.Put(dbKey, key, "RV1", "updated")
	if text, ok := cache.Get(dbKey, key, "RV1"); !ok || text != "updated" {
		t.Fatalf("Get after update = %q, %v; want updated", text, ok)
	}
	if text, ok := cache.Get(dbKey, key, "RV2"); ok || text != "" {
		t.Fatalf("different rowVersion = %q, %v; want miss", text, ok)
	}
	if text, ok := cache.Get("otherdb", key, "RV1"); ok || text != "" {
		t.Fatalf("different database = %q, %v; want miss", text, ok)
	}
	cache.Put(dbKey, key, "", "ignored")
	if _, ok := cache.Get(dbKey, key, ""); ok {
		t.Fatal("empty rowVersion must never be cached")
	}

	k2 := finsql.ObjectKey{Type: "Codeunit", ID: 101}
	cache.Put(dbKey, k2, "RV1", "second")
	if text, ok := cache.Get(dbKey, k2, "RV1"); !ok || text != "second" {
		t.Fatalf("second entry = %q, %v; want hit", text, ok)
	}
	k3 := finsql.ObjectKey{Type: "Codeunit", ID: 102}
	cache.Put(dbKey, k3, "RV1", "third")
	if _, ok := cache.Get(dbKey, key, "RV1"); ok {
		t.Fatal("oldest entry should have been evicted at capacity")
	}
	if text, ok := cache.Get(dbKey, k2, "RV1"); !ok || text != "second" {
		t.Fatalf("second entry after eviction = %q, %v; want hit", text, ok)
	}
	if text, ok := cache.Get(dbKey, k3, "RV1"); !ok || text != "third" {
		t.Fatalf("third entry = %q, %v; want hit", text, ok)
	}

	var nilCache *ExportCache
	if _, ok := nilCache.Get(dbKey, key, "RV1"); ok {
		t.Fatal("nil cache Get should miss")
	}
	nilCache.Put(dbKey, key, "RV1", "ignored")
	if c := NewExportCache(0); c.max != defaultExportCacheEntries {
		t.Fatalf("default capacity = %d, want %d", c.max, defaultExportCacheEntries)
	}
}

func TestRestoreFromBaseIncludesModifiedObjectsOnMain(t *testing.T) {
	repo := newRepo(t)
	naming := testConfig().FileNaming
	k1 := finsql.ObjectKey{Type: "Codeunit", ID: 53000}
	k2 := finsql.ObjectKey{Type: "Codeunit", ID: 53001}
	k3 := finsql.ObjectKey{Type: "Codeunit", ID: 53002}
	k4 := finsql.ObjectKey{Type: "Codeunit", ID: 53003}
	p1 := naming.FormatFilename("Codeunit", 53000, "BaseModified")
	p2 := naming.FormatFilename("Codeunit", 53001, "BaseModified2")
	p4 := naming.FormatFilename("Codeunit", 53003, "Clean")
	text1 := objectText("Codeunit", 53000, "BaseModified", "base one")
	text2 := objectText("Codeunit", 53001, "BaseModified2", "base two")
	text4 := objectText("Codeunit", 53003, "Clean", "base four")
	writeRepoFile(t, repo, p1, text1)
	writeRepoFile(t, repo, p2, text2)
	writeRepoFile(t, repo, p4, text4)
	commitAll(t, repo, "base objects")

	svc, db := newService(t, repo, nil, nil)
	withRV := func(k finsql.ObjectKey, name string, modified bool, rv string) finsql.ObjectStatus {
		st := statusOf(k, name, true, modified, false, "")
		st.RowVersion = rv
		return st
	}
	db.statuses = map[finsql.ObjectKey]finsql.ObjectStatus{
		k1: withRV(k1, "BaseModified", true, "RV-1"),
		k2: withRV(k2, "BaseModified2", true, "RV-2"),
		k3: withRV(k3, "NotInBase", true, "RV-3"),
		k4: withRV(k4, "Clean", false, "RV-4"),
	}

	ctx := context.Background()
	list, err := svc.List(ctx, ListRequest{Mode: ModeRestore})
	if err != nil {
		t.Fatalf("List restore: %v", err)
	}
	if len(list.Items) != 2 {
		t.Fatalf("restore items = %d, want 2: %+v", len(list.Items), list.Items)
	}
	if list.Items[0].Key != k1 || list.Items[1].Key != k2 ||
		list.Items[0].Action != "restore" || list.Items[1].Action != "restore" ||
		list.Items[0].Path != p1 || list.Items[1].Path != p2 {
		t.Fatalf("restore items = %+v, want base modified objects %v and %v", list.Items, k1, k2)
	}

	run, err := svc.Run(ctx, RunRequest{Mode: ModeRestore, All: true})
	if err != nil {
		t.Fatalf("Run restore: %v", err)
	}
	if run.Status != "succeeded" || run.Succeeded != 2 || run.Failed != 0 || len(run.Steps) != 2 {
		t.Fatalf("restore result = %+v", run)
	}
	if len(db.importCalls) != 2 || len(db.validateCalls) != 2 || len(db.compileCalls) != 2 {
		t.Fatalf("restore calls: import=%d validate=%d compile=%d", len(db.importCalls), len(db.validateCalls), len(db.compileCalls))
	}
	wantKeys := []finsql.ObjectKey{k1, k2}
	wantTexts := []string{text1, text2}
	for i, call := range db.importCalls {
		if call.key != wantKeys[i] || call.text != wantTexts[i] || call.modified {
			t.Fatalf("import call %d = %+v, want key=%v modified=false", i, call, wantKeys[i])
		}
	}
	for i, call := range db.validateCalls {
		if call.key != wantKeys[i] || call.modified {
			t.Fatalf("validate call %d = %+v, want key=%v modified=false", i, call, wantKeys[i])
		}
	}
}

func findItemByKey(t *testing.T, items []Item, key finsql.ObjectKey) Item {
	t.Helper()
	for _, it := range items {
		if it.Key == key {
			return it
		}
	}
	t.Fatalf("item %v not found in %+v", key, items)
	return Item{}
}

func TestSummaryChangedLines(t *testing.T) {
	repo := newRepo(t)
	cfg := testConfig()
	naming := cfg.FileNaming
	k1 := finsql.ObjectKey{Type: "Codeunit", ID: 51000}
	k2 := finsql.ObjectKey{Type: "Codeunit", ID: 51001}
	k3 := finsql.ObjectKey{Type: "Codeunit", ID: 51002}
	k4 := finsql.ObjectKey{Type: "Table", ID: 51004}
	p1 := naming.FormatFilename("Codeunit", 51000, "Same")
	p2 := naming.FormatFilename("Codeunit", 51001, "Diff")
	p3 := naming.FormatFilename("Codeunit", 51002, "Deleted")
	p4 := naming.FormatFilename("Table", 51004, "New")

	base1 := objectText("Codeunit", 51000, "Same", "base line")
	work1 := objectText("Codeunit", 51000, "Same", "worktree body")
	base2 := "OBJECT Codeunit 51001 Diff\r\n{\r\n  line1\r\n  line2\r\n  line3\r\n  line4\r\n}\r\n"
	work2 := "OBJECT Codeunit 51001 Diff\r\n{\r\n  line1\r\n  line2\r\n  line3\r\n  line4\r\n  line5\r\n  line6\r\n}\r\n"
	base3 := objectText("Codeunit", 51002, "Deleted", "base line")
	new4 := objectText("Table", 51004, "New", "new table")
	writeRepoFile(t, repo, p1, base1)
	writeRepoFile(t, repo, p2, base2)
	writeRepoFile(t, repo, p3, base3)
	commitAll(t, repo, "base objects")

	runGit(t, repo, "checkout", "-b", "feature")
	writeRepoFile(t, repo, p1, work1)
	writeRepoFile(t, repo, p2, work2)
	if err := os.Remove(filepath.Join(repo, filepath.FromSlash(p3))); err != nil {
		t.Fatal(err)
	}
	commitAll(t, repo, "feature changes")
	writeRepoFile(t, repo, p4, new4)

	cache := NewExportCache(16)
	svc, db := newService(t, repo, cfg, func(o *Options) { o.Cache = cache })
	status1 := statusOf(k1, "Same", true, true, false, "")
	status1.RowVersion = "RV-1"
	status2 := statusOf(k2, "Diff", true, true, false, "")
	status2.RowVersion = "RV-2"
	status3 := statusOf(k3, "Deleted", true, false, false, "")
	status3.RowVersion = "RV-3"
	db.statuses = map[finsql.ObjectKey]finsql.ObjectStatus{
		k1: status1,
		k2: status2,
		k3: status3,
	}
	dbText2 := "OBJECT Codeunit 51001 Diff\r\n{\r\n  line1\r\n  line2\r\n  line3\r\n  line4\r\n  line5\r\n  line6\r\n  line7\r\n  line8\r\n  line9\r\n}\r\n"
	db.exportObjects = map[finsql.ObjectKey]string{
		k1: work1,
		k2: dbText2,
	}

	ctx := context.Background()
	summary, err := svc.Summary(ctx, Base{})
	if err != nil {
		t.Fatalf("Summary: %v", err)
	}
	changed1 := findItemByKey(t, summary.BranchChanges, k1)
	if changed1.ChangedLines == nil || *changed1.ChangedLines != 1 {
		t.Fatalf("branch k1 ChangedLines = %v, want 1", changed1.ChangedLines)
	}
	changed2 := findItemByKey(t, summary.BranchChanges, k2)
	if changed2.ChangedLines == nil || *changed2.ChangedLines != 2 {
		t.Fatalf("branch k2 ChangedLines = %v, want 2", changed2.ChangedLines)
	}
	deleted3 := findItemByKey(t, summary.BranchChanges, k3)
	if deleted3.ChangedLines != nil {
		t.Fatalf("deleted item ChangedLines = %d, want nil", *deleted3.ChangedLines)
	}
	newFile4 := findItemByKey(t, summary.BranchChanges, k4)
	if newFile4.ChangedLines != nil {
		t.Fatalf("new untracked item ChangedLines = %d, want nil", *newFile4.ChangedLines)
	}
	for _, k := range []finsql.ObjectKey{k1, k2} {
		it := findItemByKey(t, summary.Modified, k)
		if it.ChangedLines != nil {
			t.Fatalf("modified %v before warm ChangedLines = %d, want nil", k, *it.ChangedLines)
		}
	}
	if db.exportCalls != 0 || db.batchCalls != 0 {
		t.Fatalf("Summary before warm called exports: exportCalls=%d batchCalls=%d", db.exportCalls, db.batchCalls)
	}

	warmed, err := svc.WarmModifiedCache(ctx, Base{}, 30)
	if err != nil {
		t.Fatalf("WarmModifiedCache: %v", err)
	}
	if warmed != 2 || db.batchCalls != 1 || db.exportCalls != 0 {
		t.Fatalf("warm result=%d batchCalls=%d exportCalls=%d, want 2, 1, 0", warmed, db.batchCalls, db.exportCalls)
	}
	if want := [][]finsql.ObjectKey{{k1, k2}}; !reflect.DeepEqual(db.batchKeys, want) {
		t.Fatalf("batch keys = %v, want %v", db.batchKeys, want)
	}

	summary, err = svc.Summary(ctx, Base{})
	if err != nil {
		t.Fatalf("Summary after warm: %v", err)
	}
	mod1 := findItemByKey(t, summary.Modified, k1)
	if mod1.ChangedLines == nil || *mod1.ChangedLines != 0 {
		t.Fatalf("modified k1 ChangedLines = %v, want 0", mod1.ChangedLines)
	}
	mod2 := findItemByKey(t, summary.Modified, k2)
	if mod2.ChangedLines == nil || *mod2.ChangedLines != 3 {
		t.Fatalf("modified k2 ChangedLines = %v, want 3", mod2.ChangedLines)
	}
	if db.batchCalls != 1 || db.exportCalls != 0 {
		t.Fatalf("Summary after warm called exports: batchCalls=%d exportCalls=%d", db.batchCalls, db.exportCalls)
	}

	// Changing one object's RowVersion invalidates only that cached entry.
	status2.RowVersion = "RV-2B"
	db.statuses[k2] = status2
	summary, err = svc.Summary(ctx, Base{})
	if err != nil {
		t.Fatalf("Summary after RowVersion change: %v", err)
	}
	mod1 = findItemByKey(t, summary.Modified, k1)
	if mod1.ChangedLines == nil || *mod1.ChangedLines != 0 {
		t.Fatalf("modified k1 ChangedLines after k2 change = %v, want 0", mod1.ChangedLines)
	}
	mod2 = findItemByKey(t, summary.Modified, k2)
	if mod2.ChangedLines != nil {
		t.Fatalf("modified k2 ChangedLines after RowVersion change = %d, want nil", *mod2.ChangedLines)
	}
	warmed, err = svc.WarmModifiedCache(ctx, Base{}, 30)
	if err != nil {
		t.Fatalf("WarmModifiedCache after RowVersion change: %v", err)
	}
	if warmed != 1 || db.batchCalls != 2 {
		t.Fatalf("re-warm result=%d batchCalls=%d, want 1 and 2", warmed, db.batchCalls)
	}
	if want := [][]finsql.ObjectKey{{k1, k2}, {k2}}; !reflect.DeepEqual(db.batchKeys, want) {
		t.Fatalf("batch keys = %v, want %v", db.batchKeys, want)
	}
	summary, err = svc.Summary(ctx, Base{})
	if err != nil {
		t.Fatalf("Summary after re-warm: %v", err)
	}
	mod2 = findItemByKey(t, summary.Modified, k2)
	if mod2.ChangedLines == nil || *mod2.ChangedLines != 3 {
		t.Fatalf("modified k2 ChangedLines after re-warm = %v, want 3", mod2.ChangedLines)
	}
	if db.batchCalls != 2 || db.exportCalls != 0 {
		t.Fatalf("Summary after re-warm called exports: batchCalls=%d exportCalls=%d", db.batchCalls, db.exportCalls)
	}
}

func TestWarmModifiedCacheSafetyCap(t *testing.T) {
	repo := newRepo(t)
	k1 := finsql.ObjectKey{Type: "Codeunit", ID: 51400}
	k2 := finsql.ObjectKey{Type: "Codeunit", ID: 51401}
	cache := NewExportCache(8)
	svc, db := newService(t, repo, nil, func(o *Options) { o.Cache = cache })
	s1 := statusOf(k1, "One", true, true, false, "")
	s1.RowVersion = "RV1"
	s2 := statusOf(k2, "Two", true, true, false, "")
	s2.RowVersion = "RV2"
	db.statuses = map[finsql.ObjectKey]finsql.ObjectStatus{k1: s1, k2: s2}
	db.exportObjects = map[finsql.ObjectKey]string{k1: "one", k2: "two"}
	ctx := context.Background()

	warmed, err := svc.WarmModifiedCache(ctx, Base{}, 1)
	if err != nil || warmed != 0 || db.batchCalls != 0 || db.exportCalls != 0 {
		t.Fatalf("capped warm = %d, %v, batchCalls=%d exportCalls=%d", warmed, err, db.batchCalls, db.exportCalls)
	}
	warmed, err = svc.WarmModifiedCache(ctx, Base{}, 0)
	if err != nil || warmed != 0 || db.batchCalls != 0 {
		t.Fatalf("zero cap warm = %d, %v, batchCalls=%d", warmed, err, db.batchCalls)
	}

	svcNoCache, dbNoCache := newService(t, repo, nil, nil)
	warmed, err = svcNoCache.WarmModifiedCache(ctx, Base{}, 10)
	if err != nil || warmed != 0 || dbNoCache.batchCalls != 0 || dbNoCache.statusCalls != 0 {
		t.Fatalf("disabled cache warm = %d, %v, batchCalls=%d statusCalls=%d", warmed, err, dbNoCache.batchCalls, dbNoCache.statusCalls)
	}

	warmed, err = svc.WarmModifiedCache(ctx, Base{}, 2)
	if err != nil || warmed != 2 || db.batchCalls != 1 {
		t.Fatalf("full warm = %d, %v, batchCalls=%d", warmed, err, db.batchCalls)
	}
	warmed, err = svc.WarmModifiedCache(ctx, Base{}, 2)
	if err != nil || warmed != 0 || db.batchCalls != 1 {
		t.Fatalf("already warm = %d, %v, batchCalls=%d", warmed, err, db.batchCalls)
	}
}

func TestDiffObjectExportCache(t *testing.T) {
	repo := newRepo(t)
	cfg := testConfig()
	naming := cfg.FileNaming
	key := finsql.ObjectKey{Type: "Codeunit", ID: 52000}
	rel := naming.FormatFilename("Codeunit", 52000, "Cached")
	writeRepoFile(t, repo, rel, "worktree text\r\n")
	commitAll(t, repo, "add cached object")

	cache := NewExportCache(8)
	svc, db := newService(t, repo, cfg, func(o *Options) { o.Cache = cache })
	st := statusOf(key, "Cached", true, true, false, "")
	st.RowVersion = "RV-A"
	db.statuses = map[finsql.ObjectKey]finsql.ObjectStatus{key: st}
	db.exportObjects = map[finsql.ObjectKey]string{key: "DB TEXT A\r\n"}
	ctx := context.Background()

	d, err := svc.DiffObject(ctx, key, Base{})
	if err != nil {
		t.Fatalf("DiffObject first: %v", err)
	}
	if d.DB != "DB TEXT A\r\n" || db.exportCalls != 1 || db.oneCalls != 1 {
		t.Fatalf("first diff = %+v exportCalls=%d oneCalls=%d", d, db.exportCalls, db.oneCalls)
	}
	if text, ok := cache.Get(svc.dbCacheKey(), key, "RV-A"); !ok || text != "DB TEXT A\r\n" {
		t.Fatalf("cache after first diff = %q, %v", text, ok)
	}

	d, err = svc.DiffObject(ctx, key, Base{})
	if err != nil {
		t.Fatalf("DiffObject second: %v", err)
	}
	if d.DB != "DB TEXT A\r\n" || db.exportCalls != 1 || db.oneCalls != 2 {
		t.Fatalf("second diff = %+v exportCalls=%d oneCalls=%d", d, db.exportCalls, db.oneCalls)
	}

	st.RowVersion = "RV-B"
	db.statuses[key] = st
	db.exportObjects[key] = "DB TEXT B\r\n"
	d, err = svc.DiffObject(ctx, key, Base{})
	if err != nil {
		t.Fatalf("DiffObject third: %v", err)
	}
	if d.DB != "DB TEXT B\r\n" || db.exportCalls != 2 || db.oneCalls != 3 {
		t.Fatalf("third diff = %+v exportCalls=%d oneCalls=%d", d, db.exportCalls, db.oneCalls)
	}
}
