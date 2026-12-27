package navsync

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"prereviewcal/internal/config"
	"prereviewcal/internal/finsql"
	"prereviewcal/internal/gitdiff"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/navlock"
	"prereviewcal/internal/objectfile"
)

type liveDB struct{ *finsql.Runner }

func (d liveDB) Statuses(ctx context.Context) (map[finsql.ObjectKey]finsql.ObjectStatus, error) {
	return finsql.QueryObjectStatuses(ctx, d.Config())
}

func (s *Service) one(ctx context.Context, k key) (finsql.ObjectStatus, bool, error) {
	if live, ok := s.db.(liveDB); ok {
		return finsql.QueryOneStatus(ctx, live.Config(), k)
	}
	db, err := s.db.Statuses(ctx)
	meta, ok := db[k]
	return meta, ok, err
}

type Service struct {
	opts       Options
	db         database
	store      store
	now        func() time.Time
	lockConfig config.FinsqlConfig
}

func New(opts Options) (*Service, error) {
	if opts.Config == nil || opts.Workspace == "" || opts.Owner == "" {
		return nil, &Error{"INVALID_REQUEST", i18n.NavSyncMessage("", "INVALID_REQUEST")}
	}
	s := &Service{opts: opts, now: time.Now}
	cfg := opts.Config
	f := cfg.Finsql
	if cfg.NavSync.Validate() != nil || f.Validate() != nil || strings.TrimSpace(f.ServerName) == "" || strings.TrimSpace(f.Database) == "" {
		return nil, s.fail("INVALID_CONFIG")
	}
	root, err := gitdiff.RepoRoot(opts.Workspace)
	if err != nil {
		return nil, s.fail("INVALID_GIT")
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return nil, s.fail("INVALID_GIT")
	}
	wd, err := filepath.Abs(opts.Workspace)
	if err != nil {
		return nil, s.fail("INVALID_GIT")
	}
	wd, err = filepath.EvalSymlinks(wd)
	if err != nil || wd != root {
		return nil, s.fail("INVALID_GIT")
	}
	s.opts.Workspace = root
	s.store, err = deploymentStore(cfg)
	if err != nil {
		return nil, s.fail("STORAGE_ERROR")
	}
	s.lockConfig = navlock.Profile(f, cfg.NavSync)
	// Keep finsql's transient navcommandresult.txt out of the worktree.
	if err = os.MkdirAll(s.store.dir, 0700); err != nil {
		return nil, s.fail("STORAGE_ERROR")
	}
	s.db = liveDB{finsql.NewRunner(f, finsql.WithLanguage(cfg.Language), finsql.WithWorkingDir(s.store.dir))}
	return s, nil
}

func (s *Service) fail(code string) error { return &Error{code, s.message(code)} }
func (s *Service) message(code string) string {
	return i18n.NavSyncMessage(s.opts.Config.Language, code)
}
func (s *Service) lock(ctx context.Context) (func(), error) {
	unlock, err := navlock.Acquire(ctx, s.lockConfig, s.opts.Workspace)
	if err != nil {
		if ctx.Err() != nil {
			return nil, s.fail("CANCELLED")
		}
		if errors.Is(err, navlock.ErrTimeout) {
			return nil, s.fail("DB_BUSY")
		}
		return nil, s.fail("STORAGE_ERROR")
	}
	return unlock, nil
}
func (s *Service) progress(i, n int, k finsql.ObjectKey, step string) {
	if fn := s.opts.Progress; fn != nil {
		fn(i, n, k, step)
	}
}

func validKey(key finsql.ObjectKey) bool {
	t, ok := finsql.NAVIntFromObjectType(key.Type)
	name, _ := finsql.ObjectTypeFromNAVInt(t)
	return ok && name == key.Type && key.ID > 0
}

// baseSettings applies a base selection to the project settings. Auto ignores
// navSync.baseRef, an explicit ref replaces it, and asking for both is invalid.
func (s *Service) baseSettings(b Base) (config.NavSyncConfig, error) {
	if b.Auto && b.Ref != "" {
		return config.NavSyncConfig{}, s.fail("INVALID_REQUEST")
	}
	settings := s.opts.Config.NavSync
	switch {
	case b.Auto:
		settings.BaseRef = ""
	case b.Ref != "":
		settings.BaseRef = b.Ref
	}
	if settings.Validate() != nil {
		return config.NavSyncConfig{}, s.fail("INVALID_REQUEST")
	}
	return settings, nil
}

// snapshot reads the Git state for base b and returns the full name of the
// base ref it resolved to.
func (s *Service) snapshot(ctx context.Context, b Base, extra []key) (GitSnapshot, string, error) {
	settings, err := s.baseSettings(b)
	if err != nil {
		return GitSnapshot{}, "", err
	}
	g, err := ReadSelection(ctx, s.opts.Workspace, settings.EffectiveBaseRef(), s.opts.Config.FileNaming, extra)
	if err != nil {
		return GitSnapshot{}, "", s.gitError(err)
	}
	full, err := gitdiff.NavBaseFullRef(ctx, g.Root, settings.EffectiveBaseRef())
	if err != nil {
		return GitSnapshot{}, "", s.gitError(err)
	}
	return g, full, nil
}

func (s *Service) gitError(err error) error {
	if errors.Is(err, gitdiff.ErrNavBaseRef) {
		return s.fail(i18n.NavSyncCodeBaseRef)
	}
	return s.fail("INVALID_GIT")
}

func (s *Service) status(g GitSnapshot, st state) Status {
	branch := branchLabel(g.CommonDir, st)
	f := s.opts.Config.Finsql
	return Status{SchemaVersion: format, Workspace: g.Root, Server: f.ServerName, Database: f.Database, Branch: g.Branch, DBBranch: branch, BaseRef: g.BaseRef, BaseTipSHA: g.BaseTipSHA, HeadSHA: g.HeadSHA, Revision: st.Revision}
}

// ListBaseRefs reads the selectable bases of the repository at root. It never
// opens the NAV database, creates the NAV Sync store or writes to Git.
func ListBaseRefs(ctx context.Context, root, configured string) (BaseRefs, error) {
	list, err := gitdiff.ListNavBaseRefs(ctx, root)
	if err != nil {
		return BaseRefs{}, err
	}
	out := BaseRefs{ConfiguredRef: configured, AutoRef: list.AutoRef, Branches: make([]BaseRefOption, 0, len(list.Branches))}
	for _, b := range list.Branches {
		out.Branches = append(out.Branches, BaseRefOption{Ref: b.Ref, Name: b.Name, Remote: b.Remote})
	}
	return out, nil
}

func branchLabel(common string, st state) string {
	branch, restored := "", ""
	if st.Active != "" || st.Partial {
		branch = "mixed"
	}
	for _, r := range st.Objects {
		if r.Repository != common || r.Branch == "" || r.Source == "uncertain" || r.Source == "external" {
			branch = "mixed"
			break
		}
		if r.Source == "restore" {
			// A later change of remote HEAD must not relabel an earlier Restore.
			if restored != "" && restored != r.Branch {
				restored = "mixed"
			} else {
				restored = r.Branch
			}
			continue
		}
		if branch == "" {
			branch = r.Branch
		}
		if branch != r.Branch {
			branch = "mixed"
			break
		}
	}
	if branch == "" {
		if len(st.Objects) == 0 {
			branch = "unknown"
		} else {
			branch = restored
		}
	}
	return branch
}

func (s *Service) Status(ctx context.Context) (Status, error) {
	return s.StatusWith(ctx, Base{})
}

// StatusWith reports the NAV Sync status for base b, reading only Git identity.
func (s *Service) StatusWith(ctx context.Context, b Base) (Status, error) {
	settings, err := s.baseSettings(b)
	if err != nil {
		return Status{}, err
	}
	g, err := ReadIdentity(ctx, s.opts.Workspace, settings.EffectiveBaseRef())
	if err != nil {
		return Status{}, s.gitError(err)
	}
	st, err := s.store.load()
	if err != nil {
		return Status{}, s.fail("STORAGE_ERROR")
	}
	return s.status(g, st), nil
}

func (s *Service) Operation(token string) (Result, error) {
	var a archive
	if err := loadJSON(s.store.path("operations", token), &a); err != nil {
		if !validID(token) || errors.Is(err, os.ErrNotExist) {
			return Result{}, s.fail("NOT_FOUND")
		}
		return Result{}, s.fail("STORAGE_ERROR")
	}
	if a.Owner != s.opts.Owner || a.Workspace != s.opts.Workspace {
		return Result{}, s.fail("ACCESS_DENIED")
	}
	return a.Result, nil
}
func (s *Service) History(limit int) ([]Result, error) {
	results, err := s.store.history(s.opts.Owner, s.opts.Workspace, limit)
	if err != nil {
		return nil, s.fail("STORAGE_ERROR")
	}
	return results, nil
}

func (s *Service) export(ctx context.Context, k finsql.ObjectKey) (string, error) {
	text, err := s.db.ExportObject(ctx, k.Type, k.ID)
	if err != nil {
		return "", s.fail("EXPORT_FAILED")
	}
	obj, err := objectfile.Parse([]byte(text))
	if err != nil || obj.ObjectType != k.Type || obj.ObjectID != k.ID {
		return "", s.fail("VERIFY_FAILED")
	}
	return text, nil
}

func (s *Service) DiffObject(ctx context.Context, k finsql.ObjectKey, ref string) (Diff, error) {
	return s.DiffObjectWith(ctx, k, Base{Ref: ref})
}

// DiffObjectWith compares one object against the base b.
func (s *Service) DiffObjectWith(ctx context.Context, k finsql.ObjectKey, b Base) (Diff, error) {
	if !validKey(k) {
		return Diff{}, s.fail("INVALID_REQUEST")
	}
	unlock, err := s.lock(ctx)
	if err != nil {
		return Diff{}, err
	}
	defer unlock()
	g, _, err := s.snapshot(ctx, b, []key{k})
	if err != nil {
		return Diff{}, err
	}
	_, exists, err := s.one(ctx, k)
	if err != nil {
		return Diff{}, s.fail("DB_UNAVAILABLE")
	}
	d := Diff{Key: k, Path: g.Current[k].Path, File: g.Current[k].Text, Base: g.Base[k].Text}
	if exists {
		d.DB, err = s.export(ctx, k)
	} else if d.File == "" && d.Base == "" {
		err = s.fail("NOT_FOUND")
	}
	return d, err
}

func (s *Service) GetPlan(token string) (Plan, error) {
	sp, err := s.saved(token)
	return sp.Plan, err
}
func (s *Service) saved(token string) (savedPlan, error) {
	var sp savedPlan
	if !validID(token) || loadJSON(s.store.path("plans", token), &sp) != nil || sp.Plan.PlanID != token || sp.Plan.SchemaVersion != format {
		return savedPlan{}, s.fail("NOT_FOUND")
	}
	if sp.Owner != s.opts.Owner || sp.Plan.Workspace != s.opts.Workspace {
		return savedPlan{}, s.fail("ACCESS_DENIED")
	}
	return sp, nil
}
