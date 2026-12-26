package navsync

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"prereviewcal/internal/finsql"
)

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
			prior.Status = "needsReview"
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
		return Result{}, s.fail("PLAN_STALE")
	}
	p.PlanID, p.Expires = token, old.Expires
	if sp.CommonDir != p.git.CommonDir || fingerprint(p.Plan) != fingerprint(old) {
		return Result{}, s.fail("PLAN_STALE")
	}
	if p.state.Active != "" {
		if err := s.recover(&p.state); err != nil {
			return Result{}, err
		}
		return Result{}, s.fail("PLAN_STALE")
	}
	return s.execute(ctx, &p)
}

func (s *Service) recover(st *state) error {
	path := s.store.path("operations", st.Active)
	var a archive
	if loadJSON(path, &a) != nil {
		return s.fail("STORAGE_ERROR")
	}
	if a.Result.Status == "running" {
		a.Result.Status = "needsReview"
		for _, step := range a.Result.Steps {
			st.Objects[objectID(step.Key)] = record{Key: step.Key, Source: "uncertain"}
		}
		if saveJSON(path, a) != nil {
			return s.fail("STORAGE_ERROR")
		}
	}
	st.Active = ""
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

func (s *Service) execute(ctx context.Context, p *prepared) (Result, error) {
	result := Result{SchemaVersion: format, OperationID: p.PlanID, PlanID: p.PlanID, Started: s.now().UTC(), Owner: s.opts.Owner, Branch: p.Branch, Mode: p.Request.Mode, Status: "running"}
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
	journal := func() error {
		if saveJSON(s.store.path("operations", p.PlanID), archive{s.opts.Owner, p.Workspace, result}) != nil {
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
	// Stop starting new imports on error. Still compile successfully imported objects.
	for i, a := range actions {
		if ctx.Err() != nil {
			break
		}
		step := &result.Steps[i]
		s.progress(i, len(actions), a.Key, a.Action)
		if err := s.checkFile(p, a); err != nil {
			s.reject(step, err)
			break
		}
		if err := s.checkDB(ctx, a); err != nil {
			s.reject(step, err)
			break
		}
		switch a.Action {
		case "track", "trackBase":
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
				s.reject(step, s.fail("IMPORT_FAILED"))
			} else {
				step.Import = "ok"
				meta, _, err := s.one(ctx, a.Key)
				if err != nil || meta.RowVersion == "" {
					s.reject(step, s.fail("VERIFY_FAILED"))
				} else {
					actions[i].RowVersion = meta.RowVersion
				}
			}
		}
		if err := journal(); err != nil {
			return result, err
		}
		if step.Code != "" {
			break
		}
	}
	for i, a := range actions {
		step := &result.Steps[i]
		if !a.Compile || step.Code != "" || (a.Action != "compile" && step.Import != "ok") || ctx.Err() != nil {
			continue
		}
		s.progress(i, len(actions), a.Key, "compile")
		if err := s.checkDB(ctx, a); err != nil {
			s.reject(step, err)
			continue
		}
		res, err := s.db.CompileExisting(ctx, a.Key)
		step.Diagnostics = append(step.Diagnostics, res.Diagnostics...)
		if err != nil || !res.OK {
			step.Compile = "failed"
			step.SchemaSync = "unknown"
			s.reject(step, s.fail("COMPILE_FAILED"))
		} else {
			step.Compile = "ok"
			step.SchemaSync = "ok"
		}
		if err := journal(); err != nil {
			return result, err
		}
	}
	db, dbErr := s.db.Statuses(ctx)
	for i, a := range actions {
		step := &result.Steps[i]
		if step.Code == "" && step.Verify != "ok" && step.Export != "ok" && step.Compile != "ok" {
			s.reject(step, s.fail("CANCELLED"))
		}
		if step.Code == "" {
			meta := db[a.Key]
			hash := a.DBHash
			if dbErr != nil || meta.RowVersion == "" || meta.Locked {
				s.reject(step, s.fail("VERIFY_FAILED"))
			} else if a.Action == "export" || a.Action == "track" || a.Action == "trackBase" {
				if meta.RowVersion != a.RowVersion {
					s.reject(step, s.fail("VERIFY_FAILED"))
				}
			} else {
				text, err := s.export(ctx, a.Key)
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
				p.state.Objects[objectID(a.Key)] = record{Key: a.Key, Repository: p.git.CommonDir, Source: "uncertain"}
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
		p.state.Partial = result.Failed != 0 || len(p.Actions) < len(p.git.Changed)
		for _, action := range p.Actions {
			if !action.Selected && action.Code != "MATCH" {
				p.state.Partial = true
			}
		}
	}
	// Persist facts first. A crash before the final journal entry leaves Active set.
	if s.store.save(&p.state) != nil {
		return result, s.fail("STORAGE_ERROR")
	}
	if err := journal(); err != nil {
		return result, err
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
	path := filepath.Join(p.Workspace, a.Path)
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return s.fail("EXPORT_FAILED")
	}
	if err := s.checkFile(p, a); err != nil {
		return err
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

func (s *Service) record(p *prepared, a Action, meta finsql.ObjectStatus, hash string) {
	g := p.git
	k := a.Key
	entry := record{Key: k, Repository: g.CommonDir, Worktree: g.Root, Branch: g.Branch, Commit: g.HeadSHA, Source: a.Action}
	if a.Action == "compile" {
		entry = p.state.Objects[objectID(k)]
		entry.Key = k
	} else if a.Action == "restore" || a.Action == "trackBase" {
		entry.Source = "restore"
		entry.Branch = p.BaseRef
		entry.Commit = p.BaseTipSHA
	} else if p.Request.Mode != Backup {
		p.state.Pairs[pairID(g, k)] = pair{normalized(p.source[k]), hash}
	}
	if p.Request.Mode == Backup {
		entry.Source = "uncertain"
	}
	entry.Modified = meta.Modified
	entry.Compiled = meta.Compiled
	entry.DBHash = hash
	entry.RowVersion = meta.RowVersion
	p.state.Objects[objectID(k)] = entry
}
