package navsync

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"prereviewcal/internal/config"
	"prereviewcal/internal/finsql"
)

type key = finsql.ObjectKey

func permission(mode string) Access {
	switch mode {
	case Export, Changed, ExportByID:
		return ExportAccess
	case Import, Compile:
		return WriteAccess
	default:
		return Full
	}
}

type prepared struct {
	Plan
	git    GitSnapshot
	state  state
	dbText map[key]string
	source map[key]string
}

// List returns metadata without starting a finsql export per row.
func (s *Service) List(ctx context.Context, r Request) (Plan, error) {
	p, err := s.prepare(ctx, r, true)
	return p.Plan, err
}

func (s *Service) Plan(ctx context.Context, r Request) (Plan, error) {
	release, err := s.lock(ctx)
	if err != nil {
		return Plan{}, err
	}
	defer release()
	// A crashed operation leaves Active set. Settle it first, so the plan is not
	// built from facts that the interrupted writes may have changed.
	if st, err := s.store.load(); err == nil && st.Active != "" {
		if err := s.recover(&st, st.Active); err != nil {
			return Plan{}, err
		}
	}
	p, err := s.prepare(ctx, r, false)
	if err != nil {
		return Plan{}, err
	}
	if r.Mode != Compare && p.CanApply {
		p.PlanID = id()
		p.Expires = s.now().UTC().Add(15 * time.Minute)
		sp := savedPlan{p.Plan, s.opts.Owner, fingerprint(s.opts.Config), p.git.CommonDir}
		if err := saveJSON(s.store.path("plans", p.PlanID), sp); err != nil {
			return Plan{}, s.fail("STORAGE_ERROR")
		}
	}
	return p.Plan, nil
}

func (s *Service) prepare(ctx context.Context, r Request, list bool) (prepared, error) {
	var p prepared
	if !list && (r.AllEligible == (len(r.Keys) > 0)) {
		return p, s.fail("INVALID_REQUEST")
	}
	if r.Mode == ExportByID && len(r.Keys) == 0 {
		return p, s.fail("INVALID_REQUEST")
	}
	if (r.Mode == Backup) != validID(r.BackupID) || (r.Mode != Backup && r.BackupID != "") {
		return p, s.fail("INVALID_REQUEST")
	}
	for _, keys := range [][]key{r.Keys, r.Resolve} {
		seen := map[key]bool{}
		for _, k := range keys {
			if !validKey(k) || seen[k] {
				return p, s.fail("INVALID_REQUEST")
			}
			seen[k] = true
		}
	}
	if !slices.Contains([]string{Import, Restore, Switch, Export, Changed, Compare, ExportByID, Compile, Backup, ClearModified}, r.Mode) {
		return p, s.fail("INVALID_REQUEST")
	}
	if r.Mode != Compare && permission(r.Mode) >= WriteAccess && s.opts.Config.Finsql.EffectiveSynchronizeSchemaChanges() != "yes" && !list {
		return p, s.fail("INVALID_CONFIG")
	}
	st, err := s.store.load()
	if err != nil {
		return p, s.fail("STORAGE_ERROR")
	}
	db, err := s.db.Statuses(ctx)
	if err != nil {
		return p, s.fail("DB_UNAVAILABLE")
	}
	// Capture metadata before writes. This is persisted only during Apply,
	// and never advances for objects the user left out of the operation.
	hasBaseline := st.Baseline != nil
	if !hasBaseline {
		st.Baseline = make(map[string]string, len(db))
		for k, meta := range db {
			st.Baseline[objectID(k)] = meta.RowVersion
		}
	}
	candidates := map[key]string{}
	// Where each backed-up export was written; a restore must use that path
	// even when the object's file has since been moved or removed.
	backupPaths := map[key]string{}
	switch r.Mode {
	case Export, Changed, Compile, ClearModified:
		for k, meta := range db {
			switch r.Mode {
			case ClearModified:
				if meta.Modified {
					candidates[k] = "import"
				}
			case Export:
				if meta.Modified {
					candidates[k] = "export"
				}
			case Changed:
				version := st.Baseline[objectID(k)]
				prev, known := st.Objects[objectID(k)]
				if known {
					version = prev.RowVersion
				}
				if (!hasBaseline && !known) || version != meta.RowVersion || meta.RowVersion == "" {
					candidates[k] = "export"
				}
			case Compile:
				if !meta.Compiled || slices.Contains(r.Keys, k) {
					candidates[k] = "compile"
				}
			}
		}
	case ExportByID:
		for _, k := range r.Keys {
			if _, ok := db[k]; ok {
				candidates[k] = "export"
			}
		}
	case Backup:
		op, err := s.Operation(r.BackupID)
		if err != nil {
			return p, err
		}
		for _, step := range op.Steps {
			if step.BackedUp {
				if step.Action == "export" {
					candidates[step.Key] = "export"
					backupPaths[step.Key] = step.Path
				} else {
					candidates[step.Key] = "restore"
				}
			}
		}
	}
	extra := slices.Clone(r.Keys)
	// Without any baseline, untracked objects of a blind scan are refused as
	// UNKNOWN_HISTORY and never need their text, so they are not read.
	blindScan := r.Mode == Changed && !hasBaseline && (list || r.AllEligible && len(r.Resolve) == 0)
	if len(extra) == 0 {
		for k := range candidates {
			if _, known := st.Objects[objectID(k)]; blindScan && !known {
				continue
			}
			extra = append(extra, k)
		}
		if r.Mode == Switch {
			for _, rec := range st.Objects {
				if rec.Source != "restore" {
					extra = append(extra, rec.Key)
				}
			}
		}
	}
	g, err := s.snapshot(ctx, r.base(), extra)
	if err != nil {
		return p, err
	}
	p = prepared{Plan: Plan{Status: s.status(g, st), BaseFullRef: g.BaseFullRef, Request: r, Actions: []Action{}}, git: g, state: st, source: map[key]string{}, dbText: map[key]string{}}
	switch r.Mode {
	case Import, Compare, Restore, Switch:
		if r.Mode == Switch {
			for _, rec := range st.Objects {
				if rec.Source != "restore" && rec.Repository == g.CommonDir {
					candidates[rec.Key] = "restore"
				}
			}
		}
		for _, k := range g.Changed {
			candidates[k] = "import"
			if r.Mode == Restore {
				candidates[k] = "restore"
			}
		}
	}
	keys := slices.Clone(r.Keys)
	if len(keys) == 0 {
		for k := range candidates {
			keys = append(keys, k)
		}
	}
	for _, k := range r.Resolve {
		if !slices.Contains(keys, k) {
			return p, s.fail("INVALID_REQUEST")
		}
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].Type == keys[j].Type {
			return keys[i].ID < keys[j].ID
		}
		return keys[i].Type < keys[j].Type
	})
	blocked := false
	exportPaths := map[string]bool{}
	// Report when the selected disk snapshot differs from the staged text.
	unstaged := map[string]bool{}
	if r.Mode == Import || r.Mode == Switch || r.Mode == Compare {
		diff, err := gitCommand(ctx, g.Root, "diff", "--no-ext-diff", "--no-renames", "--name-only", "-z", "--").Output()
		if err != nil {
			return p, s.fail("INVALID_GIT")
		}
		for _, name := range strings.Split(string(diff), "\x00") {
			if name != "" {
				unstaged[name] = true
			}
		}
	}
	branchKeys := make(map[key]bool, len(g.Changed))
	for _, k := range g.Changed {
		branchKeys[k] = true
	}
	for i, k := range keys {
		if ctx.Err() != nil {
			return p, s.fail("CANCELLED")
		}
		action, ok := candidates[k]
		if !ok {
			return p, s.fail("INVALID_REQUEST")
		}
		if !list {
			s.progress(i, len(keys), k, "plan")
		}
		meta, exists := db[k]
		_, hasRecord := st.Objects[objectID(k)]
		file := g.Current[k]
		a := Action{Key: k, Name: file.Name, Path: file.Path, Action: action, Compiled: meta.Compiled, DBModified: meta.Modified, RowVersion: meta.RowVersion, LockedBy: meta.LockedBy}
		a.OutsideBranch = action == "export" && !branchKeys[k]
		if a.Name == "" {
			a.Name = meta.Name
		}
		if a.Name == "" {
			a.Name = g.Base[k].Name
		}
		if file.Path != "" {
			a.FileHash = digest(file.Text)
			a.IndexDiff = unstaged[file.Path]
		}
		// Restoring a local export never writes to NAV, so it needs neither a
		// current DB object nor an unlocked one.
		backupExport := r.Mode == Backup && action == "export"
		if action == "export" && a.Path == "" {
			if backupExport && backupPaths[k] != "" {
				a.Path = backupPaths[k]
			} else {
				filename := s.opts.Config.FileNaming.FormatFilename(k.Type, k.ID, a.Name)
				if filename != filepath.Base(filename) || strings.ContainsAny(filename, "/\\:") {
					return p, s.fail("INVALID_CONFIG")
				}
				a.Path = filepath.ToSlash(filepath.Join(s.opts.Config.NavSync.EffectiveExportDir(), filename))
			}
		}
		switch {
		case meta.Locked && r.Mode != Compare && !backupExport:
			a.Code = "OBJECT_LOCKED"
		case r.Mode == Switch && action == "restore" && g.Base[k].Path == "" && !exists:
			// The object was deleted from NAV by hand after this branch imported
			// it. Drop the stale record so the switch is not blocked forever.
			a.Action, a.Code, a.Selected, a.Compile, a.SchemaSync = "untrack", "DELETED", true, false, ""
			a.Modified, a.Path, a.FileHash = nil, "", ""
		case action == "restore" && g.Base[k].Path == "" && r.Mode != Backup:
			a.Code = "NO_BASE_OBJECT"
		case action == "import" && file.Path == "":
			a.Code = "DELETED"
		case a.Path != "" && !safePath(g.Root, a.Path):
			a.Code = "ACCESS_DENIED"
		case a.Path != "" && s.opts.Guard != nil && s.opts.Guard(filepath.Join(g.Root, a.Path)) != nil:
			a.Code = "UNSAVED_DOCUMENT"
		case r.Mode == Changed && !hasBaseline && !hasRecord && (list || r.AllEligible && !slices.Contains(r.Resolve, k)):
			// A first blind scan must not start thousands of finsql processes.
			a.Code = "UNKNOWN_HISTORY"
			a.Resolvable = !list
		default:
			if list {
				a.Selected = true
				if !exists || file.Path == "" {
					a.Code = "NEW_OBJECT"
				} else if !meta.Compiled {
					a.Code = "UNCOMPILED"
				}
			} else if err := s.inspect(ctx, &p, &a, exists); err != nil {
				return p, err
			}
		}
		// Catch problems Apply would only report late as PLAN_STALE or CONFLICT.
		if !list && a.Selected && a.Action == "export" && a.Path != "" {
			lower := strings.ToLower(a.Path)
			_, statErr := os.Lstat(filepath.Join(g.Root, a.Path))
			if exportPaths[lower] || (a.FileHash == "" && statErr == nil) {
				a.Code, a.Selected, blocked = "CONFLICT", false, true
			}
			exportPaths[lower] = true
		}
		if !list && a.Selected && r.Mode != Compare && (a.Action == "import" || a.Action == "restore") && a.Modified != nil {
			if s.db.ValidateSnapshot(p.source[k], k, *a.Modified) != nil {
				a.Code, a.Selected, blocked = "IMPORT_FAILED", false, true
			}
		}
		if a.Code != "" {
			a.Message = s.message(a.Code)
		}
		if !a.Selected && (a.Code != "MATCH" || a.Resolvable) && (r.Mode == Switch || len(r.Keys) > 0) {
			blocked = true
		}
		p.Actions = append(p.Actions, a)
		p.CanApply = p.CanApply || a.Selected
	}
	p.CanApply = p.CanApply && !blocked && !list && r.Mode != Compare && g.Branch != "" && s.opts.Access >= permission(r.Mode)
	return p, nil
}

// safePath reports whether rel can be read or created inside root. Every
// segment must be a plain name that Windows also resolves literally (no
// ".git" alias, trailing dot or space, reserved device name). Existing
// components must be real directories, and the final existing entry a regular
// file. Symlinks and irregular entries such as NTFS junctions are refused, and
// the deepest existing ancestor must still resolve inside the real root.
func safePath(root, rel string) bool {
	if !filepath.IsLocal(rel) || strings.Contains(rel, ":") {
		return false
	}
	parts := strings.Split(filepath.ToSlash(rel), "/")
	for _, part := range parts {
		if part == "." || part == ".." || !config.ValidNavSyncPathSegment(part) {
			return false
		}
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return false
	}
	path, deepest := root, root
	for i, part := range parts {
		path = filepath.Join(path, part)
		st, err := os.Lstat(path)
		if os.IsNotExist(err) {
			break
		}
		if err != nil || st.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 {
			return false
		}
		if i < len(parts)-1 {
			if !st.IsDir() {
				return false
			}
		} else if !st.Mode().IsRegular() {
			return false
		}
		deepest = path
	}
	realDeepest, err := filepath.EvalSymlinks(deepest)
	if err != nil {
		return false
	}
	inside, err := filepath.Rel(realRoot, realDeepest)
	return err == nil && filepath.IsLocal(inside)
}

func pairID(g GitSnapshot, k key) string {
	return fingerprint([]string{g.CommonDir, g.Root, g.Branch, objectID(k)})
}

func normalized(text string) string {
	if text == "" {
		return ""
	}
	hash, _ := finsql.NormalizedObjectHash(text)
	return hash
}

func classify(local, remote string, prev pair) string {
	switch {
	case local == remote:
		return "MATCH"
	case prev.File == "" || prev.DB == "":
		return "UNKNOWN_HISTORY"
	case prev.File == local && prev.DB == remote:
		return "NEEDS_REVIEW"
	case prev.File == local:
		return "DB_CHANGED"
	case prev.DB == remote:
		return "FILE_CHANGED"
	default:
		return "CONFLICT"
	}
}

func (s *Service) inspect(ctx context.Context, p *prepared, a *Action, exists bool) error {
	k := a.Key
	g, r := p.git, p.Request
	file := g.Current[k]
	if exists {
		if a.RowVersion == "" {
			return s.fail("DB_UNAVAILABLE")
		}
		text, err := s.export(ctx, k)
		if err != nil {
			return err
		}
		p.dbText[k] = text
		a.DBHash = normalized(text)
	}
	if a.Action == "compile" {
		a.Selected = true
		a.Compile = true
		a.SchemaSync = "yes"
		a.Code = "UNCOMPILED"
		return nil
	}
	src := file.Text
	modified := true
	if r.Mode == ClearModified {
		// The only allowed source is the just-exported, matching DB object.
		// There is no overwrite resolution for this operation.
		if !exists || file.Path == "" || normalized(file.Text) != a.DBHash {
			a.Code = "CONFLICT"
			return nil
		}
		src = p.dbText[k]
		modified = false
	}
	switch a.Action {
	case "export":
		src = p.dbText[k]
	case "restore":
		src = g.Base[k].Text
		modified = r.RestoreModified != nil && *r.RestoreModified
	default:
		if r.Modified != nil && r.Mode != ClearModified {
			modified = *r.Modified
		}
	}
	if r.Mode == Backup {
		data, err := os.ReadFile(s.store.snapshot(r.BackupID, k))
		if err != nil {
			return s.fail("NOT_FOUND")
		}
		src = string(data)
	}
	p.source[k] = src
	a.SourceHash = digest(src)
	if a.Action != "export" {
		a.Modified = &modified
		a.Compile = true
		a.SchemaSync = "yes"
	}
	local := normalized(file.Text)
	prev := p.state.Pairs[pairID(g, k)]
	rec, known := p.state.Objects[objectID(k)]
	a.Code = classify(local, a.DBHash, prev)
	if r.Mode == Compare {
		if !exists || file.Path == "" {
			a.Code = "NEW_OBJECT"
		}
		return nil
	}
	if a.Action == "export" {
		if normalized(src) == local {
			a.Code = "MATCH"
			return nil
		}
		if file.Path == "" && prev.File == "" && g.Base[k].Path == "" {
			a.Code = "NEW_OBJECT"
			a.Selected = true
		}
		if a.Code == "DB_CHANGED" && file.Path != "" && rec.Source != "restore" && rec.Worktree == g.Root && rec.Branch == g.Branch {
			a.Selected = true
		}
		if r.Mode == Changed && !known {
			a.Code = "UNKNOWN_HISTORY"
			a.Selected = false
		}
		if r.Mode == Changed && known && rec.DBHash == a.DBHash {
			a.Code = "MATCH"
			a.Selected = false
			return nil
		}
	} else {
		switch {
		case normalized(src) == a.DBHash:
			a.Code = "MATCH"
			if a.DBModified == modified && a.Compiled {
				// Bind an already matching deployment on explicit branch switch.
				// No import, compilation or backup is necessary for this key.
				if r.Mode == Switch {
					if a.Action == "restore" {
						a.Action = "trackBase"
					} else {
						a.Action = "track"
					}
					a.Selected = true
					a.Compile = false
					a.SchemaSync = ""
					a.Modified = nil
				}
				return nil
			}
			a.Selected = true
		case a.Code == "NEEDS_REVIEW" && a.Action == "import" && a.DBModified == modified && a.Compiled:
			// A prior successful round-trip normalized the text in NAV.
			// Preserve the pair unless the user specifically requests a retry.
		case !exists && !known && prev.DB == "":
			a.Code = "NEW_OBJECT"
			a.Selected = true
		case exists && known && rec.DBHash == a.DBHash && rec.Repository == g.CommonDir && rec.Source != "uncertain":
			a.Code = "FILE_CHANGED"
			a.Selected = true
		case exists && a.Code == "MATCH":
			a.Selected = true
		case !exists:
			a.Code = "DELETED"
		}
	}
	if r.Mode == Backup {
		a.Selected = false
		a.Code = "NEEDS_REVIEW"
	}
	if !a.Selected {
		a.Resolvable = true
		a.Selected = slices.Contains(r.Resolve, k)
	}
	return nil
}
