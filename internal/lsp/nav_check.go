package lsp

import (
	"context"
	"encoding/json"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"prereviewcal/internal/config"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/impact"
	"prereviewcal/internal/navsync"
	"prereviewcal/internal/objectfile"
	"prereviewcal/internal/rules"
	"prereviewcal/internal/workspace"
)

type navCheckResult struct {
	Changed     int    `json:"changed"`
	Elements    int    `json:"elements"`
	Dependents  int    `json:"dependents"`
	Checked     int    `json:"checked"`
	Diagnostics int    `json:"diagnostics"`
	Errors      int    `json:"errors"`
	Message     string `json:"message"`
}

// Only the last successful batch owns diagnostics for closed files. Open
// documents always belong to the live LSP pipeline.
type navCheckState struct {
	closed map[string]bool
}

type navCheckFile struct {
	uri   string
	open  *DocumentSnapshot
	diags []LSPDiagnostic
}

func (s *Server) handleNavSyncCheck(ctx context.Context, params json.RawMessage) (any, error) {
	var p NavSyncStatusParams
	if err := decodeNavSyncParams(params, &p); err != nil {
		return nil, err
	}
	root, cfg, err := s.navSyncWorkspace(p.WorkspaceURI)
	if err != nil {
		return nil, err
	}
	key := normalizedPathKey(root)
	lang := cfg.LanguageValue()
	s.analysisMu.Lock()
	run := &navCheckState{}
	if prev := s.navChecks[key]; prev != nil {
		run.closed = prev.closed
	}
	s.navChecks[key] = run
	s.analysisMu.Unlock()

	selection, err := navsync.SelectForCheck(ctx, root, cfg, navsync.Base{Ref: p.BaseRef, Auto: p.AutoBase})
	if err != nil {
		return nil, navSyncResponseError(err)
	}
	dir, err := os.OpenRoot(root)
	if err != nil {
		return nil, navSyncFail(lang, i18n.NavSyncCodeAccessDenied)
	}
	defer dir.Close()
	projects, err := s.navCheckProjects(ctx, dir, lang, selection)
	if err != nil {
		return nil, err
	}
	var files []navCheckFile
	var counts navCheckResult
	enc := s.PositionEncoding()
	for store, project := range projects {
		common := project.snapshot.Entries()
		common = slices.DeleteFunc(common, func(e *workspace.Entry) bool { return project.touched[normalizedPathKey(e.Path)] })
		plan, err := project.versions.Select(ctx, project.naming, common)
		if err != nil {
			return nil, navSyncResponseError(err)
		}
		counts.Changed += len(project.inputs)
		counts.Elements += plan.Elements
		if err := s.addNavDependents(ctx, dir, lang, project, store, plan.Dependents); err != nil {
			return nil, err
		}
		for _, input := range project.inputs {
			if err := ctx.Err(); err != nil {
				return nil, navSyncResponseError(err)
			}
			file, err := input.analyze(plan.Index, enc)
			if err != nil {
				s.log.Debug("navSync check failed", "path", input.snap.Path, "err", err)
				return nil, &ResponseError{Code: CodeInternalError, Message: i18n.Format(lang, "navsync.check.failed", input.rel)}
			}
			files = append(files, file)
		}
	}
	counts.Dependents = len(files) - counts.Changed
	return s.publishNavCheck(ctx, key, run, lang, files, projects, counts)
}

func (s *Server) navCheckProjects(ctx context.Context, dir *os.Root, lang string, selection navsync.CheckSelection) (map[*workspace.Store]*navCheckProject, error) {
	root := dir.Name()
	key := normalizedPathKey(root)
	// Group both sides by project, including paths that exist only in Git.
	projects := make(map[*workspace.Store]*navCheckProject)
	paths := make(map[string]bool)
	for rel := range selection.Before {
		paths[rel] = false
	}
	for _, rel := range selection.Paths {
		paths[rel] = true
	}
	for _, rel := range slices.Sorted(maps.Keys(paths)) {
		if err := ctx.Err(); err != nil {
			return nil, navSyncResponseError(err)
		}
		path := filepath.Join(root, filepath.FromSlash(rel))
		if owner := s.workspaceFolderForPath(path); owner != "" && normalizedPathKey(owner) != key {
			continue
		}
		loaded, err := s.ResolveConfig(path)
		if err != nil {
			return nil, navSyncFail(lang, i18n.NavSyncCodeInvalidConfig)
		}
		store := s.workspaceStoreForPathWithConfig(path, &loaded)
		if store == nil {
			return nil, navSyncFail(lang, i18n.NavSyncCodeInvalidConfig)
		}
		project := projects[store]
		if project == nil {
			project = &navCheckProject{
				snapshot: store.Snapshot(),
				naming:   loaded.Config.FileNaming,
				touched:  make(map[string]bool),
				versions: impact.Versions{Before: map[string][]byte{}, After: map[string][]byte{}},
			}
			projects[store] = project
		}
		project.touched[normalizedPathKey(path)] = true
		if data, ok := selection.Before[rel]; ok {
			project.versions.Before[path] = data
		}
		if paths[rel] {
			input, err := s.readNavCheckInput(dir, rel, path, loaded, lang)
			if err != nil {
				return nil, err
			}
			project.inputs = append(project.inputs, input)
			project.versions.After[path] = []byte(input.snap.Text)
		}
	}
	return projects, nil
}

func (s *Server) addNavDependents(ctx context.Context, dir *os.Root, lang string, project *navCheckProject, store *workspace.Store, paths []string) error {
	root := dir.Name()
	key := normalizedPathKey(root)
	for _, path := range paths {
		if err := ctx.Err(); err != nil {
			return navSyncResponseError(err)
		}
		// External symbol directories and nested workspace roots are lookup-only.
		if !pathWithinDir(root, path) {
			continue
		}
		if owner := s.workspaceFolderForPath(path); owner != "" && normalizedPathKey(owner) != key {
			continue
		}
		loaded, err := s.ResolveConfig(path)
		if err != nil {
			return navSyncFail(lang, i18n.NavSyncCodeInvalidConfig)
		}
		if s.workspaceStoreForPathWithConfig(path, &loaded) != store {
			continue
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return navSyncFail(lang, i18n.NavSyncCodeAccessDenied)
		}
		input, err := s.readNavCheckInput(dir, filepath.ToSlash(rel), path, loaded, lang)
		if err != nil {
			return err
		}
		project.inputs = append(project.inputs, input)
	}
	return nil
}

type navCheckProject struct {
	snapshot *workspace.Snapshot
	naming   config.FileNamingConfig
	touched  map[string]bool
	versions impact.Versions
	inputs   []navCheckInput
}

type navCheckInput struct {
	snap   DocumentSnapshot
	open   bool
	rel    string
	loaded LoadedConfig
}

// Pin the same revision for the interface comparison and the diagnostic pass.
func (s *Server) readNavCheckInput(dir *os.Root, rel, path string, loaded LoadedConfig, lang string) (navCheckInput, error) {
	uri := PathToFileURI(path)
	snap, open := s.documents.Get(uri)
	if !open {
		data, err := fs.ReadFile(dir.FS(), rel)
		if err != nil {
			s.log.Debug("navSync read failed", "path", path, "err", err)
			return navCheckInput{}, &ResponseError{Code: CodeInternalError, Message: i18n.Format(lang, "navsync.check.failed", rel)}
		}
		snap = DocumentSnapshot{URI: uri, Path: path, Text: strings.TrimPrefix(string(data), "\uFEFF")}
	}
	return navCheckInput{snap: snap, open: open, rel: rel, loaded: loaded}, nil
}

func (s *Server) publishNavCheck(ctx context.Context, key string, run *navCheckState, lang string,
	files []navCheckFile, projects map[*workspace.Store]*navCheckProject, result navCheckResult,
) (navCheckResult, error) {
	// Validate before publishing anything. A cancelled or superseded check
	// must not clear results from another run or overwrite newer edits.
	s.analysisMu.Lock()
	defer s.analysisMu.Unlock()
	if ctx.Err() != nil || s.navChecks[key] != run {
		return navCheckResult{}, navSyncResponseError(context.Canceled)
	}
	for store, project := range projects {
		if store.Snapshot() != project.snapshot {
			return navCheckResult{}, &ResponseError{Code: CodeInternalError, Message: i18n.Format(lang, "navsync.check.stale")}
		}
	}
	for _, f := range files {
		cur, open := s.documents.Get(f.uri)
		if open != (f.open != nil) || (open && !cur.sameRevision(*f.open)) {
			return navCheckResult{}, &ResponseError{Code: CodeInternalError, Message: i18n.Format(lang, "navsync.check.stale")}
		}
	}

	result.Checked = len(files)
	next := make(map[string]bool)
	for _, f := range files {
		result.Diagnostics += len(f.diags)
		for _, d := range f.diags {
			if d.Severity == DiagnosticSeverityError {
				result.Errors++
			}
		}
		if f.open != nil {
			s.publishDiagnosticsNow(f.uri, &f.open.Version, combineLSPDiagnostics(f.diags, s.finsqlDiagnosticsFor(f.uri)))
		} else if len(f.diags) > 0 {
			s.publishDiagnosticsNow(f.uri, nil, f.diags)
			next[f.uri] = true
		}
	}
	for uri := range run.closed {
		if !next[uri] {
			s.clearClosedNavDiagnostic(uri)
		}
	}
	run.closed = next
	result.Message = i18n.Format(lang, "navsync.check.summary", result.Changed, result.Elements, result.Dependents, result.Checked, result.Diagnostics, result.Errors)
	if result.Checked == 0 && result.Elements == 0 {
		result.Message = i18n.Format(lang, "navsync.check.empty")
	}
	return result, nil
}

// Caller holds analysisMu. didOpen transfers ownership to live diagnostics.
func (s *Server) clearClosedNavDiagnostic(uri string) {
	if _, open := s.documents.Get(uri); !open {
		s.publishDiagnosticsNow(uri, nil, nil)
	}
}

// Drop obsolete disk findings without erasing diagnostics owned by an editor.
func (s *Server) forgetNavChecks(removed map[string]bool, changes []FileEvent) {
	s.analysisMu.Lock()
	defer s.analysisMu.Unlock()
	for key, run := range s.navChecks {
		if removed[key] {
			for uri := range run.closed {
				s.clearClosedNavDiagnostic(uri)
			}
			delete(s.navChecks, key)
			continue
		}
		for _, change := range changes {
			uri := CanonicalURI(change.URI)
			if run.closed[uri] {
				delete(run.closed, uri)
				s.clearClosedNavDiagnostic(uri)
			}
		}
	}
}

// Run all enabled rules in one read-only pass. Never insert disk documents
// into the editor's incremental caches or trigger save/compile handlers.
func (input navCheckInput) analyze(ws *objectfile.WorkspaceIndex, enc PositionEncoding) (navCheckFile, error) {
	snap, loaded := input.snap, input.loaded
	f := navCheckFile{uri: snap.URI}
	if input.open {
		f.open = &snap
	}
	f.diags = syntaxDiagnosticsForSnapshot(snap, enc)
	cfg := *loaded.Config
	cfg.Rules = maps.Clone(cfg.Rules)
	configureDiagnosticRules(&cfg, loaded.LSP.ShowFormatDiagnostics)
	res, err := rules.ProcessWithOptions([]byte(snap.Text), &cfg, ws, rules.ProcessOptions{
		Mode: rules.ModeAnalyze, FilePath: MatchPathForFile(snap.Path, loaded.ConfigDir),
	})
	if err != nil {
		if len(f.diags) > 0 {
			return f, nil
		}
		return f, err
	}
	diags := convertDiagnosticsForURI(f.uri, snap.Text, res.Diagnostics, &cfg, enc,
		loaded.LSP.ShowFormatDiagnostics, loaded.LSP.EffectiveFormatGroupThreshold(), true)
	f.diags = append(f.diags, diags...)
	return f, nil
}
