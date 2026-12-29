package navsync

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"prereviewcal/internal/finsql"
	"prereviewcal/internal/gitdiff"
	"prereviewcal/internal/i18n"
)

// Run executes one NAV Sync mode directly without saved plans or backups.
func (s *Service) Run(ctx context.Context, req RunRequest) (RunResult, error) {
	ctx = normalizeContext(ctx)
	if !validMode(req.Mode) {
		return RunResult{}, s.fail(i18n.NavSyncCodeInvalidRequest)
	}
	if req.All == (len(req.Keys) > 0) {
		return RunResult{}, s.fail(i18n.NavSyncCodeInvalidRequest)
	}
	if req.Mode == ModeExportByID && (req.All || len(req.Keys) == 0) {
		return RunResult{}, s.fail(i18n.NavSyncCodeInvalidRequest)
	}
	if !validKeys(req.Keys) {
		return RunResult{}, s.fail(i18n.NavSyncCodeInvalidRequest)
	}
	writeMode := req.Mode == ModeImport || req.Mode == ModeRestore || req.Mode == ModeCompile
	schemaSync := s.opts.Config.Finsql.EffectiveSynchronizeSchemaChanges()
	if writeMode {
		if schemaSync == "force" {
			return RunResult{}, s.fail(i18n.NavSyncCodeInvalidConfig)
		}
		if schemaSync != "yes" && hasTableKey(req.Keys) {
			return RunResult{}, s.fail(i18n.NavSyncCodeSchemaSyncRequired)
		}
	}

	ref, err := s.resolveBase(req.Base)
	if err != nil {
		return RunResult{}, err
	}
	release, err := s.lock(ctx, s.opts.Workspace)
	if err != nil {
		return RunResult{}, err
	}
	defer release()
	id, err := s.readIdentity(ctx, ref)
	if err != nil {
		return RunResult{}, err
	}
	db, err := s.loadStatuses(ctx)
	if err != nil {
		return RunResult{}, err
	}
	ic := s.newItemContext(ctx, id, db)
	candidates, err := ic.build(req.Mode, req.Keys, true)
	if err != nil {
		return RunResult{}, err
	}
	selected := sortedResolved(candidates)
	if writeMode && schemaSync != "yes" && hasTableResolved(selected) {
		return RunResult{}, s.fail(i18n.NavSyncCodeSchemaSyncRequired)
	}

	var result RunResult
	switch req.Mode {
	case ModeImport, ModeRestore:
		result, err = s.runImportRestore(ctx, ic, selected, req)
	case ModeExport, ModeExportByID:
		result = s.runExport(ctx, ic, selected)
	case ModeCompile:
		result = s.runCompile(ctx, ic, selected)
	}
	if err != nil {
		return RunResult{}, err
	}
	result.Mode = req.Mode
	result.Branch = id.Branch
	if result.Steps == nil {
		result.Steps = []Step{}
	}
	for _, step := range result.Steps {
		if step.OK {
			result.Succeeded++
		} else {
			result.Failed++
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
	return result, nil
}

func isContextDone(ctx context.Context, err error) bool {
	return ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

func hasTableKey(keys []finsql.ObjectKey) bool {
	for _, k := range keys {
		if strings.EqualFold(k.Type, "Table") {
			return true
		}
	}
	return false
}

func hasTableResolved(items []*resolvedItem) bool {
	for _, it := range items {
		if it != nil && strings.EqualFold(it.Item.Key.Type, "Table") {
			return true
		}
	}
	return false
}

func (s *Service) runImportRestore(ctx context.Context, ic *itemContext, selected []*resolvedItem, req RunRequest) (RunResult, error) {
	action := actionForMode(req.Mode)
	modified := req.Mode == ModeImport
	if req.Modified != nil {
		modified = *req.Modified
	}
	doCompile := true
	if req.Compile != nil {
		doCompile = *req.Compile
	}

	type record struct {
		it       *resolvedItem
		done     bool
		imported bool
		diags    []finsql.Diagnostic
		step     Step
	}
	records := make([]*record, len(selected))
	for i, it := range selected {
		records[i] = &record{it: it}
	}
	failRecord := func(r *record, code string) {
		r.step = Step{
			Key:         r.it.Item.Key,
			Path:        r.it.Item.Path,
			Action:      action,
			OK:          false,
			Code:        code,
			Message:     s.message(code),
			Diagnostics: r.diags,
		}
		r.done = true
	}
	finishOK := func(r *record) {
		r.step = Step{
			Key:         r.it.Item.Key,
			Path:        r.it.Item.Path,
			Action:      action,
			OK:          true,
			Diagnostics: r.diags,
		}
		r.done = true
	}

	var readyIdx []int
	for i, r := range records {
		it := r.it
		k := it.Item.Key
		meta, exists := ic.db[k]
		code := ""
		switch {
		case req.Mode == ModeImport && it.missing:
			code = i18n.NavSyncCodeDeleted
		case exists && meta.Locked:
			code = i18n.NavSyncCodeObjectLocked
		case req.Mode == ModeRestore && !it.baseExists:
			code = i18n.NavSyncCodeNoBaseObject
		case req.Mode == ModeImport && !it.fileExists:
			code = i18n.NavSyncCodeDeleted
		case it.Item.Path != "" && !s.paths.safePath(it.Item.Path):
			code = i18n.NavSyncCodeAccessDenied
		case it.Item.Path != "" && s.opts.Guard != nil && s.opts.Guard(filepath.Join(s.root, filepath.FromSlash(it.Item.Path))) != nil:
			code = i18n.NavSyncCodeUnsavedDocument
		}
		if code != "" {
			failRecord(r, code)
			continue
		}
		readyIdx = append(readyIdx, i)
	}

	texts := make(map[finsql.ObjectKey]string, len(readyIdx))
	if req.Mode == ModeImport {
		for _, idx := range readyIdx {
			r := records[idx]
			data, err := os.ReadFile(filepath.Join(s.root, filepath.FromSlash(r.it.Item.Path)))
			if err != nil {
				failRecord(r, i18n.NavSyncCodeDeleted)
				continue
			}
			texts[r.it.Item.Key] = string(data)
		}
	} else {
		var paths []string
		seenPaths := make(map[string]bool)
		for _, idx := range readyIdx {
			r := records[idx]
			if r.it.basePath != "" && !seenPaths[r.it.basePath] {
				seenPaths[r.it.basePath] = true
				paths = append(paths, r.it.basePath)
			}
		}
		var blobs map[string][]byte
		if len(paths) > 0 {
			var err error
			blobs, err = gitdiff.ReadNavBaseBlobs(ctx, s.root, ic.id.BaseTipSHA, paths)
			if err != nil {
				if ctx.Err() != nil {
					return RunResult{}, nil
				}
				return RunResult{}, s.gitFailure(ctx, err)
			}
		}
		for _, idx := range readyIdx {
			r := records[idx]
			data, ok := blobs[r.it.basePath]
			if !ok {
				failRecord(r, i18n.NavSyncCodeNoBaseObject)
				continue
			}
			texts[r.it.Item.Key] = string(data)
		}
	}

	var ready []int
	for _, idx := range readyIdx {
		r := records[idx]
		if r.done {
			continue
		}
		if err := s.db.ValidateSnapshot(texts[r.it.Item.Key], r.it.Item.Key, modified); err != nil {
			failRecord(r, i18n.NavSyncCodeImportFailed)
			continue
		}
		ready = append(ready, idx)
	}

	cancelled := false
	for pos, idx := range ready {
		r := records[idx]
		if ctx.Err() != nil {
			failRecord(r, i18n.NavSyncCodeCancelled)
			cancelled = true
			break
		}
		s.progress(pos, len(ready), r.it.Item.Key, action)
		res, err := s.db.ImportSnapshot(ctx, r.it.Item.Key, texts[r.it.Item.Key], modified)
		if isContextDone(ctx, err) {
			failRecord(r, i18n.NavSyncCodeCancelled)
			cancelled = true
			break
		}
		r.diags = append(r.diags, res.Diagnostics...)
		if err != nil || !res.OK {
			failRecord(r, i18n.NavSyncCodeImportFailed)
			continue
		}
		r.imported = true
		if !doCompile {
			finishOK(r)
		}
	}

	if !cancelled && doCompile {
		for _, idx := range ready {
			r := records[idx]
			if !r.imported || r.done {
				continue
			}
			if ctx.Err() != nil {
				failRecord(r, i18n.NavSyncCodeCancelled)
				cancelled = true
				break
			}
			res, err := s.db.CompileExisting(ctx, r.it.Item.Key)
			if isContextDone(ctx, err) {
				failRecord(r, i18n.NavSyncCodeCancelled)
				cancelled = true
				break
			}
			r.diags = append(r.diags, res.Diagnostics...)
			if err != nil || !res.OK {
				failRecord(r, i18n.NavSyncCodeCompileFailed)
				continue
			}
			finishOK(r)
		}
	}
	if cancelled {
		for _, r := range records {
			if r.imported && !r.done {
				failRecord(r, i18n.NavSyncCodeCancelled)
			}
		}
	}

	steps := make([]Step, 0, len(records))
	for _, r := range records {
		if r.done {
			steps = append(steps, r.step)
		}
	}
	return RunResult{Steps: steps}, nil
}

func (s *Service) runExport(ctx context.Context, ic *itemContext, selected []*resolvedItem) RunResult {
	action := "export"
	type record struct {
		it   *resolvedItem
		done bool
		step Step
	}
	records := make([]*record, len(selected))
	for i, it := range selected {
		records[i] = &record{it: it}
	}
	failRecord := func(r *record, code string) {
		r.step = Step{
			Key:     r.it.Item.Key,
			Path:    r.it.Item.Path,
			Action:  action,
			OK:      false,
			Code:    code,
			Message: s.message(code),
		}
		r.done = true
	}

	var readyIdx []int
	seenPaths := make(map[string]bool)
	for i, r := range records {
		it := r.it
		_, exists := ic.db[it.Item.Key]
		code := ""
		switch {
		case ctx.Err() != nil:
			code = i18n.NavSyncCodeCancelled
		case it.missing || !exists:
			code = i18n.NavSyncCodeNotFound
		case it.Item.Path == "" || !s.paths.safePath(it.Item.Path):
			code = i18n.NavSyncCodeAccessDenied
		case s.opts.Guard != nil && s.opts.Guard(filepath.Join(s.root, filepath.FromSlash(it.Item.Path))) != nil:
			code = i18n.NavSyncCodeUnsavedDocument
		default:
			lower := strings.ToLower(it.Item.Path)
			if seenPaths[lower] {
				code = i18n.NavSyncCodeInvalidRequest
			} else {
				seenPaths[lower] = true
			}
		}
		if code != "" {
			failRecord(r, code)
			continue
		}
		readyIdx = append(readyIdx, i)
	}

	if len(readyIdx) > 0 {
		keys := make([]finsql.ObjectKey, len(readyIdx))
		for i, idx := range readyIdx {
			keys[i] = records[idx].it.Item.Key
		}
		exported, batchErr := s.db.ExportObjectsBatch(ctx, keys)
		if isContextDone(ctx, batchErr) {
			for _, idx := range readyIdx {
				r := records[idx]
				if !r.done {
					failRecord(r, i18n.NavSyncCodeCancelled)
				}
			}
		} else {
			for pos, idx := range readyIdx {
				r := records[idx]
				if ctx.Err() != nil {
					failRecord(r, i18n.NavSyncCodeCancelled)
					break
				}
				text, ok := exported[r.it.Item.Key]
				if !ok {
					failRecord(r, i18n.NavSyncCodeExportFailed)
					continue
				}
				target := filepath.Join(s.root, filepath.FromSlash(r.it.Item.Path))
				if err := atomicWrite(target, []byte(text), exportFileMode(target)); err != nil {
					failRecord(r, i18n.NavSyncCodeExportFailed)
					continue
				}
				r.step = Step{
					Key:    r.it.Item.Key,
					Path:   r.it.Item.Path,
					Action: action,
					OK:     true,
				}
				r.done = true
				s.progress(pos, len(readyIdx), r.it.Item.Key, action)
			}
		}
	}

	steps := make([]Step, 0, len(records))
	for _, r := range records {
		if r.done {
			steps = append(steps, r.step)
		}
	}
	return RunResult{Steps: steps}
}

func (s *Service) runCompile(ctx context.Context, ic *itemContext, selected []*resolvedItem) RunResult {
	action := "compile"
	steps := make([]Step, 0, len(selected))
	fail := func(it *resolvedItem, code string, diags []finsql.Diagnostic) {
		steps = append(steps, Step{
			Key:         it.Item.Key,
			Path:        it.Item.Path,
			Action:      action,
			OK:          false,
			Code:        code,
			Message:     s.message(code),
			Diagnostics: diags,
		})
	}
	for pos, it := range selected {
		k := it.Item.Key
		if ctx.Err() != nil {
			fail(it, i18n.NavSyncCodeCancelled, nil)
			break
		}
		meta, exists := ic.db[k]
		if it.missing || !exists {
			fail(it, i18n.NavSyncCodeNotFound, nil)
			continue
		}
		if meta.Locked {
			fail(it, i18n.NavSyncCodeObjectLocked, nil)
			continue
		}
		s.progress(pos, len(selected), k, action)
		res, err := s.db.CompileExisting(ctx, k)
		if isContextDone(ctx, err) {
			fail(it, i18n.NavSyncCodeCancelled, nil)
			break
		}
		if err != nil || !res.OK {
			fail(it, i18n.NavSyncCodeCompileFailed, res.Diagnostics)
			continue
		}
		steps = append(steps, Step{
			Key:         k,
			Path:        it.Item.Path,
			Action:      action,
			OK:          true,
			Diagnostics: res.Diagnostics,
		})
	}
	return RunResult{Steps: steps}
}
