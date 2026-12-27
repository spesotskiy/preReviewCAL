package navsync

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"prereviewcal/internal/finsql"
)

// verifyTimeout bounds the post-write verification that must still run after
// the caller cancelled, so that steps which already succeeded keep their status.
const verifyTimeout = 15 * time.Second

// Apply replays neither instructions from the client nor a completed operation.
// The plan ID is also the operation ID, including across process restarts.
func (s *Service) Apply(ctx context.Context, token string) (Result, error) {
	release, err := s.lock(ctx)
	if err != nil {
		return Result{}, err
	}
	defer release()
	sp, err := s.saved(token)
	if err != nil {
		return Result{}, err
	}
	old := sp.Plan
	if s.opts.Access < permission(old.Request.Mode) || !old.CanApply {
		return Result{}, s.fail("ACCESS_DENIED")
	}
	if prior, err := s.Operation(token); err == nil {
		if prior.Status == "running" {
			// The interrupted run is settled on disk, so that later plans and
			// replays see the same needsReview state.
			st, err := s.store.load()
			if err != nil {
				return Result{}, s.fail("STORAGE_ERROR")
			}
			if err := s.recover(&st, token); err != nil {
				return Result{}, err
			}
			return s.Operation(token)
		}
		return prior, nil
	} else if e, ok := err.(*Error); !ok || e.Code != "NOT_FOUND" {
		return Result{}, err
	}
	if s.opts.Authorize == nil || !s.opts.Authorize(old) {
		return Result{}, s.fail("APPROVAL_REQUIRED")
	}
	if !s.now().Before(old.Expires) || sp.ConfigHash != fingerprint(s.opts.Config) {
		return Result{}, s.fail("PLAN_STALE")
	}
	p, err := s.prepare(ctx, old.Request, false)
	if err != nil {
		if ctx.Err() != nil {
			return Result{}, s.fail("CANCELLED")
		}
		// Infrastructure failures keep their own code. Only a changed world is "stale".
		var nav *Error
		if errors.As(err, &nav) {
			switch nav.Code {
			case "DB_UNAVAILABLE", "STORAGE_ERROR", "EXPORT_FAILED", "CANCELLED":
				return Result{}, err
			}
		}
		return Result{}, s.fail("PLAN_STALE")
	}
	p.PlanID, p.Expires = token, old.Expires
	if sp.CommonDir != p.git.CommonDir || fingerprint(p.Plan) != fingerprint(old) {
		return Result{}, s.fail("PLAN_STALE")
	}
	if p.state.Active != "" {
		if err := s.recover(&p.state, p.state.Active); err != nil {
			return Result{}, err
		}
		return Result{}, s.fail("PLAN_STALE")
	}
	return s.execute(ctx, &p)
}

// dbWritingAction reports whether a journaled step could have changed NAV.
func dbWritingAction(action string) bool {
	switch action {
	case "import", "restore", "compile":
		return true
	}
	return false
}

// recover settles an interrupted operation. A journal still marked running
// becomes needsReview, and the objects it could have written become uncertain.
// The active marker is cleared only when it names this operation.
func (s *Service) recover(st *state, token string) error {
	path := s.store.path("operations", token)
	var a archive
	if loadJSON(path, &a) != nil {
		return s.fail("STORAGE_ERROR")
	}
	if a.Result.Status == "running" {
		a.Result.Status = "needsReview"
		for _, step := range a.Result.Steps {
			if !dbWritingAction(step.Action) {
				continue
			}
			id := objectID(step.Key)
			entry := st.Objects[id]
			entry.Key = step.Key
			if a.CommonDir != "" {
				entry.Repository = a.CommonDir
			}
			entry.Source = "uncertain"
			st.Objects[id] = entry
		}
		if saveJSON(path, a) != nil {
			return s.fail("STORAGE_ERROR")
		}
	}
	if st.Active == token {
		st.Active = ""
	}
	if s.store.save(st) != nil {
		return s.fail("STORAGE_ERROR")
	}
	return nil
}

func (s *Service) checkFile(p *prepared, a Action) error {
	if a.Path == "" {
		return nil
	}
	if !safePath(p.Workspace, a.Path) {
		return s.fail("ACCESS_DENIED")
	}
	path := filepath.Join(p.Workspace, a.Path)
	if s.opts.Guard != nil && s.opts.Guard(path) != nil {
		return s.fail("UNSAVED_DOCUMENT")
	}
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) && a.FileHash == "" {
		return nil
	}
	if err != nil || digest(string(b)) != a.FileHash {
		return s.fail("PLAN_STALE")
	}
	return nil
}

func (s *Service) checkDB(ctx context.Context, a Action) error {
	meta, ok, err := s.one(ctx, a.Key)
	if err != nil {
		return s.fail("DB_UNAVAILABLE")
	}
	if ok != (a.RowVersion != "") || meta.RowVersion != a.RowVersion || meta.Locked {
		return s.fail("PLAN_STALE")
	}
	return nil
}

// localOnlyExport reports whether a step only rewrites a local file from a
// backup. Such a step needs neither a current nor an unlocked NAV object.
func localOnlyExport(p *prepared, a Action) bool {
	return p.Request.Mode == Backup && a.Action == "export"
}

// unsyncedChanges reports whether a branch object that exists in the worktree
// is still not recorded as deployed from this branch. Objects whose planned
// action was MATCH already agree with NAV and need no record.
func (p *prepared) unsyncedChanges() bool {
	matched := make(map[key]bool, len(p.Actions))
	for _, a := range p.Actions {
		if !a.Selected && a.Code == "MATCH" {
			matched[a.Key] = true
		}
	}
	for _, k := range p.git.Changed {
		if p.git.Current[k].Path == "" || matched[k] {
			continue
		}
		if p.Request.Mode == Restore && p.git.Base[k].Path == "" {
			continue
		}
		rec, ok := p.state.Objects[objectID(k)]
		if !ok || rec.Repository != p.git.CommonDir || rec.Source == "uncertain" {
			return true
		}
		if p.Request.Mode == Restore {
			if rec.Source != "restore" {
				return true
			}
		} else if rec.Branch != p.git.Branch || rec.Source == "restore" {
			return true
		}
	}
	return false
}

func (s *Service) execute(ctx context.Context, p *prepared) (Result, error) {
	result := Result{SchemaVersion: format, OperationID: p.PlanID, PlanID: p.PlanID, Started: s.now().UTC(), Owner: s.opts.Owner, Branch: p.Branch, Mode: p.Request.Mode, Status: "running", Steps: []Step{}}
	var actions []Action
	paths := map[string]bool{}
	for _, a := range p.Actions {
		if !a.Selected {
			continue
		}
		if err := s.checkFile(p, a); err != nil {
			return Result{}, err
		}
		if a.Modified != nil && s.db.ValidateSnapshot(p.source[a.Key], a.Key, *a.Modified) != nil {
			return Result{}, s.fail("IMPORT_FAILED")
		}
		if a.Action == "export" {
			name := strings.ToLower(a.Path)
			if paths[name] {
				return Result{}, s.fail("CONFLICT")
			}
			paths[name] = true
		}
		actions = append(actions, a)
		result.Steps = append(result.Steps, Step{Key: a.Key, Path: a.Path, Action: a.Action})
	}
	for i, a := range actions {
		text := p.dbText[a.Key]
		if a.Action == "export" {
			text = p.git.Current[a.Key].Text
		}
		if text != "" && (a.Action == "export" || a.Modified != nil) {
			if privateWrite(s.store.snapshot(p.PlanID, a.Key), []byte(text)) != nil {
				return Result{}, s.fail("STORAGE_ERROR")
			}
			result.Steps[i].BackedUp = true
		}
	}
	if ctx.Err() != nil {
		return Result{}, s.fail("CANCELLED")
	}
	verifyCtx, cancelVerify := context.WithTimeout(context.WithoutCancel(ctx), verifyTimeout)
	defer cancelVerify()
	var journalErr error
	journal := func() error {
		if saveJSON(s.store.path("operations", p.PlanID), archive{Owner: s.opts.Owner, Workspace: p.Workspace, Result: result, CommonDir: p.git.CommonDir}) != nil {
			return s.fail("STORAGE_ERROR")
		}
		return nil
	}
	if err := journal(); err != nil {
		return Result{}, err
	}
	p.state.Active = p.PlanID
	if s.store.save(&p.state) != nil {
		return result, s.fail("STORAGE_ERROR")
	}
	// Stop starting new writes on error. Objects already imported are still compiled below.
	for i, a := range actions {
		if ctx.Err() != nil || journalErr != nil {
			break
		}
		step := &result.Steps[i]
		s.progress(i, len(actions), a.Key, a.Action)
		if err := s.checkFile(p, a); err != nil {
			s.reject(step, err)
			break
		}
		if !localOnlyExport(p, a) {
			if err := s.checkDB(ctx, a); err != nil {
				s.reject(step, err)
				break
			}
		}
		switch a.Action {
		case "track", "trackBase":
			step.Verify = "ok"
		case "untrack":
			// The NAV object was deleted by hand; only the stale record is dropped.
			delete(p.state.Objects, objectID(a.Key))
			step.Verify = "ok"
		case "export":
			step.Export = "failed"
			if err := s.writeExport(p, a); err != nil {
				s.reject(step, err)
			} else {
				step.Export = "ok"
				step.Verify = "ok"
			}
		case "import", "restore":
			res, err := s.db.ImportSnapshot(ctx, a.Key, p.source[a.Key], *a.Modified)
			step.Diagnostics = res.Diagnostics
			if err != nil || !res.OK {
				step.Import = "failed"
				if ctx.Err() != nil {
					s.reject(step, s.fail("CANCELLED"))
				} else {
					s.reject(step, s.fail("IMPORT_FAILED"))
				}
			} else {
				step.Import = "ok"
				meta, _, err := s.one(verifyCtx, a.Key)
				if err != nil || meta.RowVersion == "" {
					s.reject(step, s.fail("VERIFY_FAILED"))
				} else {
					actions[i].RowVersion = meta.RowVersion
				}
			}
		}
		if err := journal(); err != nil {
			journalErr = err
			break
		}
		if step.Code != "" {
			break
		}
	}
	for i, a := range actions {
		step := &result.Steps[i]
		imported := step.Import == "ok"
		if !a.Compile || ctx.Err() != nil || (a.Action != "compile" && !imported) || (a.Action == "compile" && step.Code != "") {
			continue
		}
		// An object imported in this run but failed verification has an unknown
		// RowVersion, so its stale check is skipped and it is still compiled.
		if !(imported && step.Code != "") {
			if err := s.checkDB(ctx, a); err != nil {
				s.reject(step, err)
				continue
			}
		}
		s.progress(i, len(actions), a.Key, "compile")
		res, err := s.db.CompileExisting(ctx, a.Key)
		step.Diagnostics = append(step.Diagnostics, res.Diagnostics...)
		if err != nil || !res.OK {
			step.Compile = "failed"
			step.SchemaSync = "unknown"
			if ctx.Err() != nil {
				s.reject(step, s.fail("CANCELLED"))
			} else {
				s.reject(step, s.fail("COMPILE_FAILED"))
			}
		} else {
			step.Compile = "ok"
			step.SchemaSync = "ok"
		}
		if err := journal(); err != nil && journalErr == nil {
			journalErr = err
		}
	}
	db, dbErr := s.db.Statuses(verifyCtx)
	for i, a := range actions {
		step := &result.Steps[i]
		if step.Code == "" && step.Verify != "ok" && step.Export != "ok" && step.Compile != "ok" {
			s.reject(step, s.fail("CANCELLED"))
		}
		// Restoring a local export and dropping a record do not depend on NAV's current state.
		if step.Code == "" && !localOnlyExport(p, a) && a.Action != "untrack" {
			meta := db[a.Key]
			hash := a.DBHash
			if dbErr != nil || meta.RowVersion == "" || meta.Locked {
				s.reject(step, s.fail("VERIFY_FAILED"))
			} else if a.Action == "export" || a.Action == "track" || a.Action == "trackBase" {
				if meta.RowVersion != a.RowVersion {
					s.reject(step, s.fail("VERIFY_FAILED"))
				}
			} else {
				text, err := s.export(verifyCtx, a.Key)
				hash = normalized(text)
				if err != nil || !meta.Compiled || a.Modified != nil && meta.Modified != *a.Modified || a.Action == "compile" && hash != a.DBHash {
					s.reject(step, s.fail("VERIFY_FAILED"))
				}
			}
			if step.Code == "" {
				s.record(p, a, meta, hash)
				step.Verify = "ok"
				if a.Modified != nil && normalized(p.source[a.Key]) != hash {
					s.reject(step, s.fail("NEEDS_REVIEW"))
				}
			} else {
				step.Verify = "failed"
			}
		}
		if step.Code == "" {
			result.Succeeded++
		} else {
			result.Failed++
			if step.Verify != "ok" && (step.Import != "" || step.Compile != "") {
				entry := p.state.Objects[objectID(a.Key)]
				entry.Key = a.Key
				entry.Repository = p.git.CommonDir
				entry.Source = "uncertain"
				p.state.Objects[objectID(a.Key)] = entry
			}
		}
	}
	switch {
	case ctx.Err() != nil:
		result.Status = "cancelled"
	case result.Failed == 0:
		result.Status = "succeeded"
	case result.Succeeded > 0:
		result.Status = "partial"
	default:
		result.Status = "failed"
	}
	for _, step := range result.Steps {
		if step.Code == "NEEDS_REVIEW" || step.Code == "VERIFY_FAILED" {
			result.Status = "needsReview"
		}
	}
	t := s.now().UTC()
	result.Finished = &t
	switch p.Request.Mode {
	case Import, Restore, Switch:
		p.state.Partial = result.Failed != 0 || p.unsyncedChanges()
	}
	// Persist facts first. A crash before the final journal entry leaves Active set.
	if s.store.save(&p.state) != nil {
		return result, s.fail("STORAGE_ERROR")
	}
	if err := journal(); err != nil {
		return result, err
	}
	if journalErr != nil {
		// Active stays set, so the next Plan or Apply reviews this operation.
		return result, journalErr
	}
	p.state.Active = ""
	if s.store.save(&p.state) != nil {
		return result, s.fail("STORAGE_ERROR")
	}
	s.store.prune(t, "")
	return result, nil
}

func (s *Service) reject(step *Step, err error) {
	var nav *Error
	if errors.As(err, &nav) {
		step.Code, step.Message = nav.Code, nav.Message
	} else {
		step.Code = "UNKNOWN"
		step.Message = s.message(step.Code)
	}
}

func (s *Service) writeExport(p *prepared, a Action) error {
	// Check the destination before creating any directory for it.
	if err := s.checkFile(p, a); err != nil {
		return err
	}
	path := filepath.Join(p.Workspace, a.Path)
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return s.fail("EXPORT_FAILED")
	}
	mode := os.FileMode(0644)
	if st, err := os.Stat(path); err == nil {
		mode = st.Mode().Perm()
	}
	if err := replace(path, []byte(p.source[a.Key]), mode); err != nil {
		return s.fail("EXPORT_FAILED")
	}
	b, err := os.ReadFile(path)
	if err != nil || digest(string(b)) != a.SourceHash {
		return s.fail("VERIFY_FAILED")
	}
	return nil
}

// restoreLabel names the base a Restore read from, as stored in the deployment
// record. A local branch keeps its short name, which compileOnSave compares
// with the checked-out branch. Remote-tracking and other refs keep their full
// name, so refs/remotes/origin/A never looks like a local branch A.
func restoreLabel(full, display string) string {
	if full == "" {
		return display
	}
	if short, ok := strings.CutPrefix(full, "refs/heads/"); ok {
		return short
	}
	return full
}

// record updates deployment ownership after a verified step. Only steps that
// bring an object into the deployment claim it for the branch. Export, compile
// and clear-modified steps refresh facts of objects that are already tracked
// and never make an untracked object look like a branch deployment.
func (s *Service) record(p *prepared, a Action, meta finsql.ObjectStatus, hash string) {
	g := p.git
	k := a.Key
	id := objectID(k)
	prev, tracked := p.state.Objects[id]
	refresh := func(entry record) record {
		entry.Key = k
		entry.Modified = meta.Modified
		entry.Compiled = meta.Compiled
		entry.DBHash = hash
		entry.RowVersion = meta.RowVersion
		return entry
	}
	switch {
	case a.Action == "export" && p.Request.Mode == Backup:
		// Restoring a local file neither changes NAV nor the deployment record.
	case a.Action == "compile":
		if !tracked {
			return
		}
		entry := prev
		// Compilation normally keeps text. A changed text means the file-side
		// record can no longer be trusted until the next comparison.
		if entry.DBHash != hash {
			entry.Source = "uncertain"
		}
		p.state.Objects[id] = refresh(entry)
	case a.Action == "export":
		p.state.Pairs[pairID(g, k)] = pair{normalized(p.source[k]), hash}
		if tracked {
			p.state.Objects[id] = refresh(prev)
		}
	case p.Request.Mode == ClearModified:
		p.state.Pairs[pairID(g, k)] = pair{normalized(p.source[k]), hash}
		if tracked {
			p.state.Objects[id] = refresh(prev)
		}
	default:
		entry := record{Key: k, Repository: g.CommonDir, Worktree: g.Root, Branch: g.Branch, Commit: g.HeadSHA, Source: a.Action}
		if a.Action == "restore" || a.Action == "trackBase" {
			entry.Source = "restore"
			entry.Branch = restoreLabel(p.BaseFullRef, p.BaseRef)
			entry.Commit = p.BaseTipSHA
		} else if p.Request.Mode != Backup {
			p.state.Pairs[pairID(g, k)] = pair{normalized(p.source[k]), hash}
		}
		if p.Request.Mode == Backup {
			entry.Source = "uncertain"
		}
		p.state.Objects[id] = refresh(entry)
	}
}
