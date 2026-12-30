package testaudit

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"ripside/internal/config"
	"ripside/internal/impact"
	"ripside/internal/objectfile"
	"ripside/internal/rules"
	"ripside/internal/semantic"
	"ripside/internal/workspace"
)

// DepCheckOptions configures C/AL reverse-dependency verification for cleanup candidates.
type DepCheckOptions struct {
	RepoDir      string
	MasterCommit string
	TestCommit   string
	ResetPaths   []string       // safe candidates to restore from MasterCommit
	DeletePaths  []string       // safe candidates to delete from TestCommit
	Config       *config.Config // optional; config.Default() is used when nil
}

// BlockedFile describes a safe candidate excluded because resetting/deleting it
// would introduce new C/AL precompile errors (CAL080-CAL085) in remaining objects.
type BlockedFile struct {
	Path       string   `json:"path"`
	Dependents []string `json:"dependents"` // sorted unique paths of broken remaining objects
	Reasons    []string `json:"reasons"`    // deterministic "<depPath>:<line> [<CODE>] <message>"
}

// DepCheckResult contains the verified safe sets and any candidates blocked by dependencies.
type DepCheckResult struct {
	SafeReset         []string      `json:"safeReset"`
	SafeDelete        []string      `json:"safeDelete"`
	Blocked           []BlockedFile `json:"blocked,omitempty"`
	CheckedDependents int           `json:"checkedDependents"`
}

// depPrecompileRules are the read-only pre-compiler rules whose new errors make
// a cleanup candidate unsafe.
var depPrecompileRules = []string{
	config.RuleUnresolvedIdent,
	config.RuleCallSignature,
	config.RuleTypeMismatch,
	config.RuleDeclIntegrity,
	config.RuleMetadataRefs,
	config.RuleSyntaxErrors,
}

// depCandidate is a safe cleanup candidate with its TEST and master content.
type depCandidate struct {
	path    string
	reset   bool   // restored from master; otherwise deleted from TEST
	before  []byte // TEST content, nil when absent
	after   []byte // master content of a reset candidate, nil when absent
	changed bool   // the public C/AL interface differs between before and after
	// removes is set when the whole C/AL object leaves the TEST state.
	removes   bool
	removedID workspace.ObjectKey
}

// depFinding is one new pre-compile error in a remaining object.
type depFinding struct {
	dependent string
	reason    string
}

// depWorld holds every parseable C/AL object of the TEST commit.
type depWorld struct {
	naming     config.FileNamingConfig
	precompile *config.Config
	objects    []*workspace.Entry // sorted by path
	checked    map[string]bool    // dependents analyzed so far
}

// CheckCandidateDependencies verifies that resetting or deleting the safe
// candidates keeps every remaining C/AL object of the TEST commit free of new
// pre-compile errors (CAL080-CAL085). A candidate that breaks a remaining object
// is excluded and reported in Blocked. Errors that already exist in TEST are
// not attributed to any candidate.
func CheckCandidateDependencies(ctx context.Context, opts DepCheckOptions) (*DepCheckResult, error) {
	resetPaths, deletePaths, err := depCandidatePaths(opts.ResetPaths, opts.DeletePaths)
	if err != nil {
		return nil, err
	}
	if len(resetPaths) == 0 && len(deletePaths) == 0 {
		return depFinish(nil, nil, 0), nil
	}
	if strings.TrimSpace(opts.MasterCommit) == "" || strings.TrimSpace(opts.TestCommit) == "" {
		return nil, fmt.Errorf("testaudit: master and test commits are required for the dependency check")
	}
	cfg := opts.Config
	if cfg == nil {
		cfg = config.Default()
	}

	candidates, err := depLoadCandidates(ctx, opts.RepoDir, opts.MasterCommit, opts.TestCommit, resetPaths, deletePaths)
	if err != nil {
		return nil, err
	}
	for _, c := range candidates {
		c.changed = len(impact.Changed(depSymbolsOf(c.before), depSymbolsOf(c.after))) > 0
		c.removedID, c.removes = depRemovedKey(c.before, c.after)
	}
	if !depHasChanged(candidates) {
		return depFinish(candidates, nil, 0), nil
	}

	world, err := depLoadWorld(ctx, opts.RepoDir, opts.TestCommit, cfg)
	if err != nil {
		return nil, err
	}
	var blocked []BlockedFile
	active := candidates
	for depHasChanged(active) {
		findings, err := world.evaluate(ctx, active, active)
		if err != nil {
			return nil, err
		}
		if len(findings) == 0 {
			break
		}
		culprits := make(map[*depCandidate][]depFinding)
		for _, c := range active {
			if !c.changed {
				continue
			}
			single, err := world.evaluate(ctx, active, []*depCandidate{c})
			if err != nil {
				return nil, err
			}
			if len(single) > 0 {
				culprits[c] = single
			}
		}
		if len(culprits) == 0 {
			// The breakage needs several candidates together, so no single one is
			// blamed. Exclude every changed candidate to stay on the safe side.
			for _, c := range active {
				if c.changed {
					culprits[c] = findings
				}
			}
		}
		var remaining []*depCandidate
		for _, c := range active {
			f, ok := culprits[c]
			if !ok {
				remaining = append(remaining, c)
				continue
			}
			blocked = append(blocked, depBlockedFile(c.path, f))
		}
		active = remaining
	}
	return depFinish(candidates, blocked, len(world.checked)), nil
}

// evaluate returns the new pre-compile errors that the changed candidates cause
// in the remaining objects. Every excluded candidate is taken out of the
// remaining set on both sides, so only the changed candidates differ between
// the before and after indexes.
func (w *depWorld) evaluate(ctx context.Context, excluded, changed []*depCandidate) ([]depFinding, error) {
	skip := make(map[string]bool, len(excluded))
	for _, c := range excluded {
		skip[c.path] = true
	}
	remaining := make([]*workspace.Entry, 0, len(w.objects))
	byPath := make(map[string]*workspace.Entry, len(w.objects))
	for _, e := range w.objects {
		if !skip[e.Path] {
			remaining = append(remaining, e)
			byPath[e.Path] = e
		}
	}
	before := make(map[string][]byte, len(changed))
	after := make(map[string][]byte, len(changed))
	removed := make(map[workspace.ObjectKey]bool)
	for _, c := range changed {
		if c.before != nil {
			before[c.path] = c.before
		}
		if c.after != nil {
			after[c.path] = c.after
		}
		if c.removes {
			removed[c.removedID] = true
		}
	}
	sel, err := impact.Versions{Before: before, After: after}.Select(ctx, w.naming, remaining)
	if err != nil {
		return nil, fmt.Errorf("testaudit: index candidate versions: %w", err)
	}
	if len(sel.Dependents) == 0 {
		return nil, nil
	}
	base, err := impact.Versions{Before: before, After: before}.Select(ctx, w.naming, remaining)
	if err != nil {
		return nil, fmt.Errorf("testaudit: index test versions: %w", err)
	}
	var findings []depFinding
	for _, dep := range sel.Dependents {
		entry := byPath[dep]
		w.checked[dep] = true
		current, err := depPrecompileErrors(entry, sel.Index, w.precompile)
		if err != nil {
			return nil, err
		}
		if len(current) > 0 {
			baseline, err := depPrecompileErrors(entry, base.Index, w.precompile)
			if err != nil {
				return nil, err
			}
			seen := make(map[string]int, len(baseline))
			for _, d := range baseline {
				seen[depDiagKey(d)]++
			}
			for _, d := range current {
				if key := depDiagKey(d); seen[key] > 0 {
					seen[key]--
					continue
				}
				findings = append(findings, depFinding{
					dependent: dep,
					reason:    fmt.Sprintf("%s:%d [%s] %s", dep, d.SourceLine(), d.Rule, d.Message),
				})
			}
		}
		if obj, ok := depParseObject(entry.Raw); ok && len(removed) > 0 {
			findings = append(findings, depRemovedObjectFindings(dep, obj, base.Index, sel.Index, removed)...)
		}
	}
	return findings, nil
}

// depRemovedKey reports the key of the object that disappears when a candidate
// is reset or deleted: it exists in TEST and has no object with the same type
// and ID after the change.
func depRemovedKey(before, after []byte) (workspace.ObjectKey, bool) {
	obj, ok := depParseObject(before)
	if !ok {
		return workspace.ObjectKey{}, false
	}
	key := workspace.ObjectKey{Type: workspace.CanonicalObjectType(obj.ObjectType), ID: obj.ObjectID}
	next, ok := depParseObject(after)
	if !ok {
		return key, true
	}
	if workspace.CanonicalObjectType(next.ObjectType) == key.Type && next.ObjectID == key.ID {
		return workspace.ObjectKey{}, false
	}
	return key, true
}

// depRemovedObjectFindings reports the references of a remaining object that
// resolved to a removed object in TEST and resolve to nothing after the removal.
// The pre-compile rules never flag these: an object missing from the workspace
// may be external, so its members are not checked.
func depRemovedObjectFindings(dep string, obj *objectfile.ObjectFile, before, after *objectfile.WorkspaceIndex, removed map[workspace.ObjectKey]bool) []depFinding {
	beforeModel := semantic.Bind(obj, before)
	afterModel := semantic.Bind(obj, after)
	stillBound := make(map[int]bool)
	for _, ref := range afterModel.References {
		if ref.Symbol != nil && !depOwnedByRemoved(ref.Symbol, removed) {
			stillBound[ref.Start] = true
		}
	}
	var out []depFinding
	for _, ref := range beforeModel.References {
		if ref.Symbol == nil || !depOwnedByRemoved(ref.Symbol, removed) || stillBound[ref.Start] {
			continue
		}
		owner := ref.Symbol.Owner
		out = append(out, depFinding{
			dependent: dep,
			reason: fmt.Sprintf("%s:%d [%s] %s %d was removed by the cleanup, so reference %q cannot be resolved",
				dep, obj.LineOfOffset(ref.Start), config.RuleUnresolvedIdent, owner.ObjectType, owner.TableID, ref.Name),
		})
	}
	return out
}

func depOwnedByRemoved(sym *semantic.Symbol, removed map[workspace.ObjectKey]bool) bool {
	if !sym.IsExternal || sym.Owner == nil {
		return false
	}
	return removed[workspace.ObjectKey{Type: workspace.CanonicalObjectType(sym.Owner.ObjectType), ID: sym.Owner.TableID}]
}

// depCandidatePaths normalizes both candidate lists. Each list is sorted and
// free of duplicates. A path listed as both reset and delete candidate is an error.
func depCandidatePaths(resetPaths, deletePaths []string) ([]string, []string, error) {
	isReset := make(map[string]bool)
	add := func(list []string, reset bool) error {
		for _, raw := range list {
			p := strings.TrimSpace(filepath.ToSlash(raw))
			if p == "" {
				continue
			}
			if prev, ok := isReset[p]; ok && prev != reset {
				return fmt.Errorf("testaudit: path %q is listed as both reset and delete candidate", p)
			}
			isReset[p] = reset
		}
		return nil
	}
	if err := add(resetPaths, true); err != nil {
		return nil, nil, err
	}
	if err := add(deletePaths, false); err != nil {
		return nil, nil, err
	}
	resets := []string{}
	deletes := []string{}
	for p, reset := range isReset {
		if reset {
			resets = append(resets, p)
		} else {
			deletes = append(deletes, p)
		}
	}
	sort.Strings(resets)
	sort.Strings(deletes)
	return resets, deletes, nil
}

// depLoadCandidates reads the TEST and master content of the candidates with a
// single git cat-file batch. Reset candidates come first, then delete candidates.
func depLoadCandidates(ctx context.Context, repoDir, masterCommit, testCommit string, resetPaths, deletePaths []string) ([]*depCandidate, error) {
	specs := make([]string, 0, 2*len(resetPaths)+len(deletePaths))
	for _, p := range resetPaths {
		specs = append(specs, testCommit+":"+p, masterCommit+":"+p)
	}
	for _, p := range deletePaths {
		specs = append(specs, testCommit+":"+p)
	}
	blobs, err := depCatFile(ctx, repoDir, specs)
	if err != nil {
		return nil, err
	}
	candidates := make([]*depCandidate, 0, len(resetPaths)+len(deletePaths))
	i := 0
	for _, p := range resetPaths {
		candidates = append(candidates, &depCandidate{path: p, reset: true, before: blobs[i], after: blobs[i+1]})
		i += 2
	}
	for _, p := range deletePaths {
		candidates = append(candidates, &depCandidate{path: p, before: blobs[i]})
		i++
	}
	return candidates, nil
}

// depLoadWorld loads every C/AL object of the TEST commit for the full check.
func depLoadWorld(ctx context.Context, repoDir, testCommit string, cfg *config.Config) (*depWorld, error) {
	blobs, err := treeBlobs(ctx, repoDir, testCommit, nil)
	if err != nil {
		return nil, err
	}
	files := make([]string, 0, len(blobs))
	for p := range blobs {
		if depIsObjectFile(cfg.FileNaming, p) {
			files = append(files, p)
		}
	}
	sort.Strings(files)
	shas := make([]string, len(files))
	for i, p := range files {
		shas[i] = blobs[p]
	}
	raws, err := depCatFile(ctx, repoDir, shas)
	if err != nil {
		return nil, err
	}
	objects := make([]*workspace.Entry, 0, len(files))
	for i, p := range files {
		obj, ok := depParseObject(raws[i])
		if !ok {
			continue
		}
		syms := objectfile.ExtractObjectSymbols(obj)
		if syms == nil {
			continue
		}
		objects = append(objects, &workspace.Entry{
			Key:     workspace.ObjectKey{Type: workspace.CanonicalObjectType(obj.ObjectType), ID: obj.ObjectID},
			Path:    p,
			Symbols: syms,
			Raw:     raws[i],
		})
	}
	return &depWorld{
		naming:     cfg.FileNaming,
		precompile: depPrecompileConfig(cfg),
		objects:    objects,
		checked:    make(map[string]bool),
	}, nil
}

// depIsObjectFile matches the object files of the workspace: the configured
// source extension outside hidden directories.
func depIsObjectFile(naming config.FileNamingConfig, p string) bool {
	dirs := strings.Split(p, "/")
	for _, seg := range dirs[:len(dirs)-1] {
		if len(seg) > 1 && seg[0] == '.' && seg != ".." {
			return false
		}
	}
	return naming.IsObjectFile(path.Base(p))
}

// depParseObject parses the header of an object file. It reports false for
// content that is not a C/AL object with a positive ID.
func depParseObject(raw []byte) (*objectfile.ObjectFile, bool) {
	if len(raw) == 0 {
		return nil, false
	}
	head, _ := objectfile.SplitRawLayoutTail(raw)
	obj, err := objectfile.Parse(head)
	if err != nil || obj == nil || obj.ObjectID <= 0 || strings.TrimSpace(obj.ObjectType) == "" {
		return nil, false
	}
	return obj, true
}

// depSymbolsOf returns the public symbols of a candidate version, or nil when
// the content has no C/AL public elements.
func depSymbolsOf(raw []byte) *objectfile.ObjectSymbols {
	obj, ok := depParseObject(raw)
	if !ok {
		return nil
	}
	return objectfile.ExtractObjectSymbols(obj)
}

// depPrecompileConfig returns a copy of cfg in which only the pre-compile rules
// are enabled. A rule missing from the map counts as enabled, so every known
// rule code is switched off explicitly.
func depPrecompileConfig(cfg *config.Config) *config.Config {
	out := *cfg
	out.Language = cfg.LanguageValue()
	off := false
	out.Rules = make(map[string]config.RuleConfig, len(config.AllRuleCodes)+len(cfg.Rules))
	for _, code := range config.AllRuleCodes {
		out.Rules[code] = config.RuleConfig{Enabled: &off}
	}
	for code := range cfg.Rules {
		out.Rules[code] = config.RuleConfig{Enabled: &off}
	}
	on := true
	for _, code := range depPrecompileRules {
		rc := cfg.Rules[code]
		rc.Enabled = &on
		out.Rules[code] = rc
	}
	return &out
}

// depPrecompileErrors runs the pre-compile rules on one object and returns the
// error-level diagnostics. The input is never modified.
func depPrecompileErrors(entry *workspace.Entry, idx *objectfile.WorkspaceIndex, cfg *config.Config) ([]rules.Diagnostic, error) {
	res, err := rules.ProcessWithOptions(entry.Raw, cfg, idx, rules.ProcessOptions{Mode: rules.ModeAnalyze, FilePath: entry.Path})
	if err != nil {
		return nil, fmt.Errorf("testaudit: pre-compile check %s: %w", entry.Path, err)
	}
	var out []rules.Diagnostic
	for _, d := range res.Diagnostics {
		if d.Severity == rules.SeverityError && slices.Contains(depPrecompileRules, d.Rule) {
			out = append(out, d)
		}
	}
	return out, nil
}

func depDiagKey(d rules.Diagnostic) string {
	return d.Rule + "\x00" + strconv.Itoa(d.SourceLine()) + "\x00" + d.Message
}

func depHasChanged(candidates []*depCandidate) bool {
	for _, c := range candidates {
		if c.changed {
			return true
		}
	}
	return false
}

// depBlockedFile builds the report of a candidate with its unique, sorted
// dependents and reasons.
func depBlockedFile(p string, findings []depFinding) BlockedFile {
	seenDep := make(map[string]bool, len(findings))
	seenReason := make(map[string]bool, len(findings))
	dependents := []string{}
	reasons := []string{}
	for _, f := range findings {
		if !seenDep[f.dependent] {
			seenDep[f.dependent] = true
			dependents = append(dependents, f.dependent)
		}
		if !seenReason[f.reason] {
			seenReason[f.reason] = true
			reasons = append(reasons, f.reason)
		}
	}
	sort.Strings(dependents)
	sort.Strings(reasons)
	return BlockedFile{Path: p, Dependents: dependents, Reasons: reasons}
}

// depFinish assembles the result. Candidates missing from blocked are safe.
func depFinish(candidates []*depCandidate, blocked []BlockedFile, checked int) *DepCheckResult {
	out := &DepCheckResult{
		SafeReset:         []string{},
		SafeDelete:        []string{},
		Blocked:           blocked,
		CheckedDependents: checked,
	}
	isBlocked := make(map[string]bool, len(blocked))
	for _, b := range blocked {
		isBlocked[b.Path] = true
	}
	for _, c := range candidates {
		if isBlocked[c.path] {
			continue
		}
		if c.reset {
			out.SafeReset = append(out.SafeReset, c.path)
		} else {
			out.SafeDelete = append(out.SafeDelete, c.path)
		}
	}
	sort.Strings(out.SafeReset)
	sort.Strings(out.SafeDelete)
	sort.Slice(out.Blocked, func(i, j int) bool {
		return out.Blocked[i].Path < out.Blocked[j].Path
	})
	return out
}

// depCatFile reads the content of every object spec with one git cat-file
// --batch process. A spec that does not resolve to a blob yields nil.
func depCatFile(ctx context.Context, repoDir string, specs []string) ([][]byte, error) {
	out := make([][]byte, len(specs))
	if len(specs) == 0 {
		return out, nil
	}
	var input bytes.Buffer
	for _, spec := range specs {
		input.WriteString(spec)
		input.WriteByte('\n')
	}
	cmd := exec.CommandContext(ctx, "git", "cat-file", "--batch")
	if repoDir != "" {
		cmd.Dir = repoDir
	}
	cmd.Stdin = &input
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return nil, fmt.Errorf("testaudit: git cat-file --batch: %w: %s", err, msg)
		}
		return nil, fmt.Errorf("testaudit: git cat-file --batch: %w", err)
	}
	data := stdout.Bytes()
	pos := 0
	for i, spec := range specs {
		end := bytes.IndexByte(data[pos:], '\n')
		if end < 0 {
			return nil, fmt.Errorf("testaudit: git cat-file --batch: truncated output for %q", spec)
		}
		header := string(data[pos : pos+end])
		pos += end + 1
		fields := strings.Fields(header)
		if len(fields) == 0 {
			return nil, fmt.Errorf("testaudit: git cat-file --batch: empty header for %q", spec)
		}
		if last := fields[len(fields)-1]; last == "missing" || last == "ambiguous" {
			continue
		}
		if len(fields) != 3 {
			return nil, fmt.Errorf("testaudit: unexpected git cat-file header %q", header)
		}
		size, err := strconv.Atoi(fields[2])
		if err != nil || size < 0 || pos+size+1 > len(data) {
			return nil, fmt.Errorf("testaudit: invalid git cat-file size in header %q", header)
		}
		if fields[1] == "blob" {
			out[i] = data[pos : pos+size : pos+size]
		}
		pos += size + 1
	}
	return out, nil
}
