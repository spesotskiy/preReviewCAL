package navsync

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"prereviewcal/internal/config"
	"prereviewcal/internal/finsql"
	"prereviewcal/internal/gitdiff"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/navlock"
)

type database interface {
	Statuses(ctx context.Context) (map[finsql.ObjectKey]finsql.ObjectStatus, error)
	OneStatus(ctx context.Context, key finsql.ObjectKey) (finsql.ObjectStatus, bool, error)
	ExportObject(ctx context.Context, objType string, objID int) (string, error)
	ExportObjectsBatch(ctx context.Context, keys []finsql.ObjectKey) (map[finsql.ObjectKey]string, error)
	ValidateSnapshot(text string, key finsql.ObjectKey, modified bool) error
	ImportSnapshot(ctx context.Context, key finsql.ObjectKey, text string, modified bool) (finsql.Result, error)
	CompileExisting(ctx context.Context, key finsql.ObjectKey) (finsql.Result, error)
}

type liveDB struct {
	cfg    config.FinsqlConfig
	runner *finsql.Runner
}

func (d liveDB) Statuses(ctx context.Context) (map[finsql.ObjectKey]finsql.ObjectStatus, error) {
	return finsql.QueryObjectStatuses(ctx, d.cfg)
}

func (d liveDB) OneStatus(ctx context.Context, key finsql.ObjectKey) (finsql.ObjectStatus, bool, error) {
	return finsql.QueryOneStatus(ctx, d.cfg, key)
}

func (d liveDB) ExportObject(ctx context.Context, objType string, objID int) (string, error) {
	return d.runner.ExportObject(ctx, objType, objID)
}

func (d liveDB) ExportObjectsBatch(ctx context.Context, keys []finsql.ObjectKey) (map[finsql.ObjectKey]string, error) {
	return d.runner.ExportObjectsBatch(ctx, keys)
}

func (d liveDB) ValidateSnapshot(text string, key finsql.ObjectKey, modified bool) error {
	return d.runner.ValidateSnapshot(text, key, modified)
}

func (d liveDB) ImportSnapshot(ctx context.Context, key finsql.ObjectKey, text string, modified bool) (finsql.Result, error) {
	return d.runner.ImportSnapshot(ctx, key, text, modified)
}

func (d liveDB) CompileExisting(ctx context.Context, key finsql.ObjectKey) (finsql.Result, error) {
	return d.runner.CompileExisting(ctx, key)
}

// Service executes NAV Sync operations for one workspace and configuration.
type Service struct {
	opts       Options
	lang       string
	db         database
	root       string
	naming     config.FileNamingConfig
	paths      *pathChecker
	lockConfig config.FinsqlConfig
}

func codedError(lang, code string) *Error {
	return &Error{Code: code, Message: i18n.NavSyncMessage(lang, code)}
}

func (s *Service) fail(code string) *Error { return codedError(s.lang, code) }
func (s *Service) message(code string) string {
	return i18n.NavSyncMessage(s.lang, code)
}

func normalizeContext(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

func resolveWorkspaceRoot(workspace, lang string) (string, error) {
	root, err := gitdiff.RepoRoot(workspace)
	if err != nil {
		return "", codedError(lang, i18n.NavSyncCodeInvalidGit)
	}
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return "", codedError(lang, i18n.NavSyncCodeInvalidGit)
	}
	rootCanon, err := filepath.EvalSymlinks(rootAbs)
	if err != nil {
		return "", codedError(lang, i18n.NavSyncCodeInvalidGit)
	}
	wdAbs, err := filepath.Abs(workspace)
	if err != nil {
		return "", codedError(lang, i18n.NavSyncCodeInvalidGit)
	}
	wdCanon, err := filepath.EvalSymlinks(wdAbs)
	if err != nil {
		return "", codedError(lang, i18n.NavSyncCodeInvalidGit)
	}
	rootCanon = filepath.Clean(rootCanon)
	wdCanon = filepath.Clean(wdCanon)
	if wdCanon != rootCanon {
		return "", codedError(lang, i18n.NavSyncCodeInvalidGit)
	}
	return rootCanon, nil
}

// New validates opts and resolves the workspace repository root.
func New(opts Options) (*Service, error) {
	if opts.Config == nil || opts.Workspace == "" {
		return nil, codedError(i18n.DefaultLang, i18n.NavSyncCodeInvalidRequest)
	}
	cfg := opts.Config
	s := &Service{opts: opts, lang: cfg.LanguageValue()}
	f := cfg.Finsql
	if cfg.NavSync.Validate() != nil || f.Validate() != nil ||
		strings.TrimSpace(f.ServerName) == "" || strings.TrimSpace(f.Database) == "" {
		return nil, s.fail(i18n.NavSyncCodeInvalidConfig)
	}
	root, err := resolveWorkspaceRoot(opts.Workspace, s.lang)
	if err != nil {
		return nil, err
	}

	dataDir, err := navlock.DataDir()
	if err != nil {
		return nil, s.fail(i18n.NavSyncCodeDBUnavailable)
	}
	workDir := filepath.Join(dataDir, "work")
	if err := os.MkdirAll(workDir, 0o700); err != nil {
		return nil, s.fail(i18n.NavSyncCodeDBUnavailable)
	}

	s.opts.Workspace = root
	s.root = root
	s.naming = cfg.FileNaming
	s.paths = newPathChecker(root)
	s.lockConfig = navlock.Profile(f, cfg.NavSync)
	runner := finsql.NewRunner(f, finsql.WithLanguage(s.lang), finsql.WithWorkingDir(workDir))
	s.db = liveDB{cfg: f, runner: runner}
	return s, nil
}

// ListBaseRefs lists the selectable base branches of the repository at root.
func ListBaseRefs(ctx context.Context, root, configured string) (BaseRefs, error) {
	ctx = normalizeContext(ctx)
	list, err := gitdiff.ListNavBaseRefs(ctx, root)
	if err != nil {
		return BaseRefs{}, err
	}
	out := BaseRefs{
		ConfiguredRef: configured,
		AutoRef:       list.AutoRef,
		Branches:      make([]BaseRefOption, 0, len(list.Branches)),
	}
	for _, b := range list.Branches {
		out.Branches = append(out.Branches, BaseRefOption{Ref: b.Ref, Name: b.Name, Remote: b.Remote})
	}
	return out, nil
}

func (s *Service) resolveBase(base Base) (string, error) {
	if base.Auto && base.Ref != "" {
		return "", s.fail(i18n.NavSyncCodeInvalidRequest)
	}
	ref := ""
	switch {
	case base.Auto:
		ref = ""
	case base.Ref != "":
		ref = base.Ref
	default:
		ref = s.opts.Config.NavSync.EffectiveBaseRef()
	}
	settings := config.NavSyncConfig{BaseRef: ref}
	if settings.Validate() != nil {
		return "", s.fail(i18n.NavSyncCodeInvalidRequest)
	}
	return settings.EffectiveBaseRef(), nil
}

func (s *Service) gitFailure(ctx context.Context, err error) error {
	if ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return s.fail(i18n.NavSyncCodeCancelled)
	}
	if errors.Is(err, gitdiff.ErrNavBaseRef) {
		return s.fail(i18n.NavSyncCodeBaseRef)
	}
	return s.fail(i18n.NavSyncCodeInvalidGit)
}

func (s *Service) readIdentity(ctx context.Context, ref string) (gitdiff.NavGitIdentity, error) {
	id, err := gitdiff.ReadNavIdentity(ctx, s.root, ref)
	if err != nil {
		return gitdiff.NavGitIdentity{}, s.gitFailure(ctx, err)
	}
	return id, nil
}

func (s *Service) identity(ctx context.Context, base Base) (gitdiff.NavGitIdentity, error) {
	ref, err := s.resolveBase(base)
	if err != nil {
		return gitdiff.NavGitIdentity{}, err
	}
	return s.readIdentity(ctx, ref)
}

func (s *Service) statusFrom(id gitdiff.NavGitIdentity) Status {
	f := s.opts.Config.Finsql
	return Status{
		Workspace:  id.Root,
		Server:     f.ServerName,
		Database:   f.Database,
		Branch:     id.Branch,
		BaseRef:    id.BaseRef,
		BaseTipSHA: id.BaseTipSHA,
		HeadSHA:    id.HeadSHA,
	}
}

func (s *Service) loadStatuses(ctx context.Context) (map[finsql.ObjectKey]finsql.ObjectStatus, error) {
	db, err := s.db.Statuses(ctx)
	if err != nil {
		if ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, s.fail(i18n.NavSyncCodeCancelled)
		}
		return nil, s.fail(i18n.NavSyncCodeDBUnavailable)
	}
	return db, nil
}

func (s *Service) lock(ctx context.Context, worktree string) (func(), error) {
	release, err := navlock.Acquire(ctx, s.lockConfig, worktree)
	if err != nil {
		if ctx.Err() != nil {
			return nil, s.fail(i18n.NavSyncCodeCancelled)
		}
		if errors.Is(err, navlock.ErrTimeout) {
			return nil, s.fail(i18n.NavSyncCodeDBBusy)
		}
		return nil, s.fail(i18n.NavSyncCodeDBUnavailable)
	}
	return release, nil
}

func (s *Service) progress(done, total int, key finsql.ObjectKey, step string) {
	if fn := s.opts.Progress; fn != nil {
		fn(done, total, key, step)
	}
}

// dbCacheKey returns a canonical cache key for the configured NAV database.
func (s *Service) dbCacheKey() string {
	server, database := "", ""
	if s.opts.Config != nil {
		server = s.opts.Config.Finsql.ServerName
		database = s.opts.Config.Finsql.Database
	}
	if strings.TrimSpace(s.lockConfig.ServerName) != "" {
		server = s.lockConfig.ServerName
	}
	if strings.TrimSpace(s.lockConfig.Database) != "" {
		database = s.lockConfig.Database
	}
	alias := ""
	if s.opts.Config != nil {
		alias = s.opts.Config.NavSync.DatabaseAlias
	}
	return strings.ToLower(strings.TrimSpace(server)) + "\x00" +
		strings.ToLower(strings.TrimSpace(database)) + "\x00" +
		strings.ToLower(strings.TrimSpace(alias))
}

func validKeys(keys []finsql.ObjectKey) bool {
	seen := make(map[finsql.ObjectKey]bool, len(keys))
	for _, k := range keys {
		if !ValidKey(k) || seen[k] {
			return false
		}
		seen[k] = true
	}
	return true
}

// Status reads only the Git identity of the workspace. It never queries the
// NAV database or starts finsql.
func (s *Service) Status(ctx context.Context, base Base) (Status, error) {
	ctx = normalizeContext(ctx)
	id, err := s.identity(ctx, base)
	if err != nil {
		return Status{}, err
	}
	return s.statusFrom(id), nil
}

// List returns metadata for every candidate object of req.Mode without
// starting finsql.
func (s *Service) List(ctx context.Context, req ListRequest) (ListResult, error) {
	ctx = normalizeContext(ctx)
	if !validMode(req.Mode) || !validKeys(req.Keys) {
		return ListResult{}, s.fail(i18n.NavSyncCodeInvalidRequest)
	}
	if req.Mode == ModeExportByID && len(req.Keys) == 0 {
		return ListResult{}, s.fail(i18n.NavSyncCodeInvalidRequest)
	}
	id, err := s.identity(ctx, req.Base)
	if err != nil {
		return ListResult{}, err
	}
	db, err := s.loadStatuses(ctx)
	if err != nil {
		return ListResult{}, err
	}
	ic := s.newItemContext(ctx, id, db)
	candidates, err := ic.build(req.Mode, req.Keys, false)
	if err != nil {
		return ListResult{}, err
	}
	return ListResult{
		Status: s.statusFrom(id),
		Mode:   req.Mode,
		Items:  sortedItems(candidates),
	}, nil
}

// Summary builds branch changes, modified objects and uncompiled objects from
// one shared status, branch and worktree snapshot.
func (s *Service) Summary(ctx context.Context, base Base) (SummaryResult, error) {
	ctx = normalizeContext(ctx)
	id, err := s.identity(ctx, base)
	if err != nil {
		return SummaryResult{}, err
	}
	db, err := s.loadStatuses(ctx)
	if err != nil {
		return SummaryResult{}, err
	}
	ic := s.newItemContext(ctx, id, db)
	branch, err := ic.build(ModeImport, nil, false)
	if err != nil {
		return SummaryResult{}, err
	}
	if err := s.populateBranchChangedLines(ctx, id, branch); err != nil {
		return SummaryResult{}, err
	}
	modified, err := ic.build(ModeExport, nil, false)
	if err != nil {
		return SummaryResult{}, err
	}
	s.populateModifiedChangedLines(modified, db)
	uncompiled, err := ic.build(ModeCompile, nil, false)
	if err != nil {
		return SummaryResult{}, err
	}
	return SummaryResult{
		Status:        s.statusFrom(id),
		BranchChanges: sortedItems(branch),
		Modified:      sortedItems(modified),
		Uncompiled:    sortedItems(uncompiled),
	}, nil
}

// DiffObject returns the worktree, base and database text of one object.
func (s *Service) DiffObject(ctx context.Context, key finsql.ObjectKey, base Base) (Diff, error) {
	ctx = normalizeContext(ctx)
	k, ok := CanonicalKey(key)
	if !ok {
		return Diff{}, s.fail(i18n.NavSyncCodeInvalidRequest)
	}
	id, err := s.identity(ctx, base)
	if err != nil {
		return Diff{}, err
	}
	d := Diff{Key: k}
	hasFile, hasBase, hasDB := false, false, false

	wt, err := loadWorktreeIndex(ctx, s.root, s.naming, false)
	if err != nil {
		return Diff{}, s.gitFailure(ctx, err)
	}
	if fe, ok := wt[k]; ok {
		d.Path = fe.path
		if data, readErr := os.ReadFile(filepath.Join(s.root, filepath.FromSlash(fe.path))); readErr == nil {
			d.File = string(data)
			hasFile = true
		}
	}

	if d.Path != "" {
		blobs, err := gitdiff.ReadNavBaseBlobs(ctx, s.root, id.BaseTipSHA, []string{d.Path})
		if err != nil {
			return Diff{}, s.gitFailure(ctx, err)
		}
		if data, ok := blobs[d.Path]; ok {
			d.Base = string(data)
			hasBase = true
		}
	}
	if !hasBase {
		baseIdx, err := loadBaseIndex(ctx, s.root, id.BaseTipSHA, s.naming)
		if err != nil {
			return Diff{}, s.gitFailure(ctx, err)
		}
		if fe, ok := baseIdx[k]; ok {
			blobs, err := gitdiff.ReadNavBaseBlobs(ctx, s.root, id.BaseTipSHA, []string{fe.path})
			if err != nil {
				return Diff{}, s.gitFailure(ctx, err)
			}
			if data, ok := blobs[fe.path]; ok {
				d.Base = string(data)
				hasBase = true
			}
		}
	}

	meta, exists, err := s.db.OneStatus(ctx, k)
	if err != nil {
		if ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return Diff{}, s.fail(i18n.NavSyncCodeCancelled)
		}
		return Diff{}, s.fail(i18n.NavSyncCodeDBUnavailable)
	}
	if exists {
		cacheKey := s.dbCacheKey()
		cached := false
		if s.opts.Cache != nil && meta.RowVersion != "" {
			if text, ok := s.opts.Cache.Get(cacheKey, k, meta.RowVersion); ok {
				d.DB = text
				hasDB = true
				cached = true
			}
		}
		if !cached {
			release, err := s.lock(ctx, "")
			if err != nil {
				return Diff{}, err
			}
			text, exportErr := s.db.ExportObject(ctx, k.Type, k.ID)
			release()
			if exportErr != nil {
				if ctx.Err() != nil || errors.Is(exportErr, context.Canceled) || errors.Is(exportErr, context.DeadlineExceeded) {
					return Diff{}, s.fail(i18n.NavSyncCodeCancelled)
				}
				return Diff{}, s.fail(i18n.NavSyncCodeExportFailed)
			}
			d.DB = text
			hasDB = true
			if s.opts.Cache != nil && meta.RowVersion != "" {
				s.opts.Cache.Put(cacheKey, k, meta.RowVersion, text)
			}
		}
	}
	if !hasFile && !hasBase && !hasDB {
		return Diff{}, s.fail(i18n.NavSyncCodeNotFound)
	}
	return d, nil
}

// WarmModifiedCache exports modified NAV objects whose RowVersion is missing
// from the configured cache in one batched call. It is a no-op when the cache
// is disabled or when more than maxObjects entries need warming.
func (s *Service) WarmModifiedCache(ctx context.Context, base Base, maxObjects int) (int, error) {
	ctx = normalizeContext(ctx)
	if s.opts.Cache == nil || maxObjects <= 0 {
		return 0, nil
	}
	db, err := s.loadStatuses(ctx)
	if err != nil {
		return 0, err
	}
	cacheKey := s.dbCacheKey()
	var missing []finsql.ObjectKey
	for k, meta := range db {
		if !meta.Modified || meta.RowVersion == "" {
			continue
		}
		if _, cached := s.opts.Cache.Get(cacheKey, k, meta.RowVersion); cached {
			continue
		}
		missing = append(missing, k)
	}
	sort.SliceStable(missing, func(i, j int) bool {
		if missing[i].Type != missing[j].Type {
			return missing[i].Type < missing[j].Type
		}
		return missing[i].ID < missing[j].ID
	})
	if len(missing) == 0 || len(missing) > maxObjects {
		return 0, nil
	}
	release, err := s.lock(ctx, "")
	if err != nil {
		return 0, err
	}
	defer release()
	exported, err := s.db.ExportObjectsBatch(ctx, missing)
	stored := 0
	for k, text := range exported {
		meta, ok := db[k]
		if !ok || meta.RowVersion == "" {
			continue
		}
		s.opts.Cache.Put(cacheKey, k, meta.RowVersion, text)
		stored++
	}
	if err != nil {
		if ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return stored, s.fail(i18n.NavSyncCodeCancelled)
		}
		if stored == 0 {
			return 0, s.fail(i18n.NavSyncCodeExportFailed)
		}
	}
	return stored, nil
}

func (s *Service) populateBranchChangedLines(ctx context.Context, id gitdiff.NavGitIdentity, items map[finsql.ObjectKey]*resolvedItem) error {
	paths := make([]string, 0, len(items))
	seen := make(map[string]bool, len(items))
	for _, it := range items {
		if !it.fileExists || it.Item.Path == "" {
			continue
		}
		rel := it.Item.Path
		if it.basePath != "" {
			rel = it.basePath
		}
		if rel == "" || seen[rel] {
			continue
		}
		seen[rel] = true
		paths = append(paths, rel)
	}
	if len(paths) == 0 {
		return nil
	}
	blobs, err := gitdiff.ReadNavBaseBlobs(ctx, s.root, id.BaseTipSHA, paths)
	if err != nil {
		return s.gitFailure(ctx, err)
	}
	for _, it := range items {
		if !it.fileExists || it.Item.Path == "" {
			continue
		}
		rel := it.Item.Path
		if it.basePath != "" {
			rel = it.basePath
		}
		baseBlob, ok := blobs[rel]
		if !ok {
			continue
		}
		data, err := os.ReadFile(filepath.Join(s.root, filepath.FromSlash(it.Item.Path)))
		if err != nil {
			continue
		}
		n := CountChangedLines(string(baseBlob), string(data))
		it.Item.ChangedLines = &n
	}
	return nil
}

func (s *Service) populateModifiedChangedLines(items map[finsql.ObjectKey]*resolvedItem, db map[finsql.ObjectKey]finsql.ObjectStatus) {
	if s.opts.Cache == nil {
		return
	}
	cacheKey := s.dbCacheKey()
	for k, it := range items {
		if !it.existingFile || it.Item.Path == "" {
			continue
		}
		meta, ok := db[k]
		if !ok {
			continue
		}
		dbText, ok := s.opts.Cache.Get(cacheKey, k, meta.RowVersion)
		if !ok {
			continue
		}
		data, err := os.ReadFile(filepath.Join(s.root, filepath.FromSlash(it.Item.Path)))
		if err != nil {
			continue
		}
		n := CountChangedLines(dbText, string(data))
		it.Item.ChangedLines = &n
	}
}

type resolvedItem struct {
	Item
	fileExists   bool
	basePath     string
	baseExists   bool
	existingFile bool
	missing      bool
}

type itemContext struct {
	s            *Service
	ctx          context.Context
	root         string
	id           gitdiff.NavGitIdentity
	db           map[finsql.ObjectKey]finsql.ObjectStatus
	naming       config.FileNamingConfig
	branchLoaded bool
	branch       map[finsql.ObjectKey]*resolvedItem
	baseLoaded   bool
	base         map[finsql.ObjectKey]fileEntry
	wtLoaded     bool
	wt           map[finsql.ObjectKey]fileEntry
}

func (s *Service) newItemContext(ctx context.Context, id gitdiff.NavGitIdentity, db map[finsql.ObjectKey]finsql.ObjectStatus) *itemContext {
	return &itemContext{s: s, ctx: ctx, root: s.root, id: id, db: db, naming: s.naming}
}

func (ic *itemContext) loadBranch() error {
	if ic.branchLoaded {
		return nil
	}
	files, err := gitdiff.ListNavBranchFiles(ic.ctx, ic.root, ic.id.MergeBaseSHA, ic.naming)
	if err != nil {
		return ic.s.gitFailure(ic.ctx, err)
	}
	m := make(map[finsql.ObjectKey]*resolvedItem, len(files))
	for _, rel := range files {
		if ic.ctx.Err() != nil {
			return ic.s.fail(i18n.NavSyncCodeCancelled)
		}
		k, name, ok, err := identifyBranchFile(ic.ctx, ic.root, ic.id, rel, ic.naming)
		if err != nil {
			return ic.s.gitFailure(ic.ctx, err)
		}
		if !ok {
			continue
		}
		info, statErr := os.Stat(filepath.Join(ic.root, filepath.FromSlash(rel)))
		exists := statErr == nil && info.Mode().IsRegular()
		if existing, dup := m[k]; dup {
			if !existing.fileExists && exists {
				m[k] = &resolvedItem{Item: Item{Key: k, Name: name, Path: rel}, fileExists: true}
			}
			continue
		}
		m[k] = &resolvedItem{Item: Item{Key: k, Name: name, Path: rel}, fileExists: exists}
	}
	ic.branch = m
	ic.branchLoaded = true
	return nil
}

func (ic *itemContext) loadBase() error {
	if ic.baseLoaded {
		return nil
	}
	idx, err := loadBaseIndex(ic.ctx, ic.root, ic.id.BaseTipSHA, ic.naming)
	if err != nil {
		return ic.s.gitFailure(ic.ctx, err)
	}
	ic.base = idx
	ic.baseLoaded = true
	return nil
}

func (ic *itemContext) loadWorktree() error {
	if ic.wtLoaded {
		return nil
	}
	idx, err := loadWorktreeIndex(ic.ctx, ic.root, ic.naming, true)
	if err != nil {
		return ic.s.gitFailure(ic.ctx, err)
	}
	ic.wt = idx
	ic.wtLoaded = true
	return nil
}

func (ic *itemContext) applyExportPath(it *resolvedItem) {
	if it.missing {
		return
	}
	if fe, ok := ic.wt[it.Item.Key]; ok {
		it.Item.Path = fe.path
		it.existingFile = true
		if it.Item.Name == "" {
			it.Item.Name = fe.name
		}
		return
	}
	filename := ic.naming.FormatFilename(it.Item.Key.Type, it.Item.Key.ID, it.Item.Name)
	it.Item.Path = filepath.ToSlash(filepath.Join(ic.s.opts.Config.NavSync.EffectiveExportDir(), filename))
	it.existingFile = false
}

func (ic *itemContext) build(mode string, keys []finsql.ObjectKey, includeMissing bool) (map[finsql.ObjectKey]*resolvedItem, error) {
	action := actionForMode(mode)
	requested := make(map[finsql.ObjectKey]bool, len(keys))
	for _, k := range keys {
		requested[k] = true
	}
	result := make(map[finsql.ObjectKey]*resolvedItem)

	switch mode {
	case ModeImport:
		if err := ic.loadBranch(); err != nil {
			return nil, err
		}
		if len(keys) == 0 {
			for k, v := range ic.branch {
				clone := *v
				clone.Item.Action = action
				result[k] = &clone
			}
		} else {
			for _, k := range keys {
				if v, ok := ic.branch[k]; ok {
					clone := *v
					clone.Item.Action = action
					result[k] = &clone
				} else if includeMissing {
					result[k] = &resolvedItem{Item: Item{Key: k, Action: action}, missing: true}
				}
			}
		}

	case ModeRestore:
		if err := ic.loadBranch(); err != nil {
			return nil, err
		}
		if err := ic.loadBase(); err != nil {
			return nil, err
		}
		addRestore := func(k finsql.ObjectKey, fromBranch *resolvedItem) {
			it := &resolvedItem{Item: Item{Key: k, Action: action}}
			if fromBranch != nil {
				it.Item.Path = fromBranch.Item.Path
				it.Item.Name = fromBranch.Item.Name
				it.fileExists = fromBranch.fileExists
			}
			if be, ok := ic.base[k]; ok {
				it.basePath = be.path
				it.baseExists = true
				if it.Item.Name == "" {
					it.Item.Name = be.name
				}
				if it.Item.Path == "" {
					it.Item.Path = be.path
				}
			}
			result[k] = it
		}
		if len(keys) == 0 {
			for k, v := range ic.branch {
				addRestore(k, v)
			}
			for k, meta := range ic.db {
				if !meta.Modified {
					continue
				}
				if _, already := result[k]; already {
					continue
				}
				if _, inBase := ic.base[k]; inBase {
					addRestore(k, nil)
				}
			}
		} else {
			for _, k := range keys {
				from := ic.branch[k]
				if from != nil {
					addRestore(k, from)
					continue
				}
				if _, ok := ic.base[k]; ok || includeMissing {
					addRestore(k, nil)
				}
			}
		}

	case ModeExport:
		for k, meta := range ic.db {
			if meta.Modified {
				result[k] = &resolvedItem{Item: Item{Key: k, Name: meta.Name, Action: action}}
			}
		}
		if len(keys) > 0 {
			for k := range result {
				if !requested[k] {
					delete(result, k)
				}
			}
			if includeMissing {
				for _, k := range keys {
					if _, ok := result[k]; !ok {
						it := &resolvedItem{Item: Item{Key: k, Action: action}, missing: true}
						if meta, exists := ic.db[k]; exists {
							it.Item.Name = meta.Name
						}
						result[k] = it
					}
				}
			}
		}
		if len(result) > 0 {
			if err := ic.loadWorktree(); err != nil {
				return nil, err
			}
			for _, it := range result {
				ic.applyExportPath(it)
			}
		}

	case ModeExportByID:
		hasReal := false
		for _, k := range keys {
			if meta, ok := ic.db[k]; ok {
				result[k] = &resolvedItem{Item: Item{Key: k, Name: meta.Name, Action: action}}
				hasReal = true
			} else if includeMissing {
				result[k] = &resolvedItem{Item: Item{Key: k, Action: action}, missing: true}
			}
		}
		if hasReal {
			if err := ic.loadWorktree(); err != nil {
				return nil, err
			}
			for _, it := range result {
				ic.applyExportPath(it)
			}
		}

	case ModeCompile:
		if len(keys) == 0 {
			for k, meta := range ic.db {
				if !meta.Compiled {
					result[k] = &resolvedItem{Item: Item{Key: k, Name: meta.Name, Action: action}}
				}
			}
		} else {
			for _, k := range keys {
				if meta, ok := ic.db[k]; ok {
					result[k] = &resolvedItem{Item: Item{Key: k, Name: meta.Name, Action: action}}
				} else if includeMissing {
					result[k] = &resolvedItem{Item: Item{Key: k, Action: action}, missing: true}
				}
			}
		}
	}

	for k, it := range result {
		it.Item.Key = k
		ic.finalize(mode, it)
	}
	return result, nil
}

func (ic *itemContext) finalize(mode string, it *resolvedItem) {
	k := it.Item.Key
	meta, exists := ic.db[k]
	if it.Item.Name == "" && exists {
		it.Item.Name = meta.Name
	}
	it.Item.Action = actionForMode(mode)
	it.Item.ExistsInDB = exists
	it.Item.Compiled = meta.Compiled
	it.Item.DBModified = meta.Modified
	it.Item.Locked = meta.Locked
	it.Item.LockedBy = meta.LockedBy

	code := ""
	hard := false
	if meta.Locked && (mode == ModeImport || mode == ModeRestore || mode == ModeCompile) {
		code, hard = i18n.NavSyncCodeObjectLocked, true
	}
	if code == "" && mode == ModeRestore && !it.baseExists {
		code, hard = i18n.NavSyncCodeNoBaseObject, true
	}
	if code == "" && mode == ModeImport && (!it.fileExists || it.missing) {
		code, hard = i18n.NavSyncCodeDeleted, true
	}
	if code == "" && (mode == ModeExport || mode == ModeExportByID || mode == ModeCompile) && it.missing {
		code, hard = i18n.NavSyncCodeNotFound, true
	}
	if code == "" && it.Item.Path != "" && !ic.s.paths.safePath(it.Item.Path) {
		code, hard = i18n.NavSyncCodeAccessDenied, true
	}
	if code == "" && it.Item.Path != "" && ic.s.opts.Guard != nil {
		if ic.s.opts.Guard(filepath.Join(ic.root, filepath.FromSlash(it.Item.Path))) != nil {
			code, hard = i18n.NavSyncCodeUnsavedDocument, true
		}
	}
	if code == "" {
		switch {
		case (mode == ModeImport || mode == ModeRestore) && exists && meta.Modified:
			code = i18n.NavSyncCodeDBModified
		case mode == ModeImport && !exists:
			code = i18n.NavSyncCodeNewObject
		case (mode == ModeExport || mode == ModeExportByID) && !it.existingFile && !it.missing:
			code = i18n.NavSyncCodeNewObject
		case mode == ModeCompile || (exists && !meta.Compiled):
			code = i18n.NavSyncCodeUncompiled
		}
	}
	it.Item.Selectable = !hard
	if code != "" {
		it.Item.Warning = code
		it.Item.Message = ic.s.message(code)
	}
}

func sortedResolved(m map[finsql.ObjectKey]*resolvedItem) []*resolvedItem {
	out := make([]*resolvedItem, 0, len(m))
	for _, it := range m {
		out = append(out, it)
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i].Item.Key, out[j].Item.Key
		if a.Type != b.Type {
			return a.Type < b.Type
		}
		return a.ID < b.ID
	})
	return out
}

func sortedItems(m map[finsql.ObjectKey]*resolvedItem) []Item {
	resolved := sortedResolved(m)
	items := make([]Item, 0, len(resolved))
	for _, it := range resolved {
		items = append(items, it.Item)
	}
	return items
}
