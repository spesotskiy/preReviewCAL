package lsp

import (
	"context"
	"encoding/json"
	"path/filepath"
	"reflect"
	"sync"

	"ripside/internal/config"
	"ripside/internal/gitdiff"
	"ripside/internal/navsync"
	"ripside/internal/testscenarios"
)

// RequestTestScenarios is the facet search over test codeunits: the matched
// tests, the tag cloud of the matched subset and index statistics.
const RequestTestScenarios = "ripside/testScenarios"

// TestScenariosParams are the parameters of RequestTestScenarios.
type TestScenariosParams struct {
	WorkspaceURI    string   `json:"workspaceUri,omitempty"`
	BaseRef         string   `json:"baseRef,omitempty"`
	AutoBase        bool     `json:"autoBase,omitempty"`
	SelectedTags    []string `json:"selectedTags,omitempty"`
	CodeunitFilter  string   `json:"codeunitFilter,omitempty"`
	TextQuery       string   `json:"textQuery,omitempty"`
	ChangedOnly     bool     `json:"changedOnly,omitempty"`
	Format          string   `json:"format,omitempty"`
	IncludeUntagged bool     `json:"includeUntagged,omitempty"`
}

// TestScenarioItem is one matched test with the file:// URI of its codeunit.
type TestScenarioItem struct {
	testscenarios.TestScenario
	URI string `json:"uri"`
}

// TestScenariosResult is the result of RequestTestScenarios.
type TestScenariosResult struct {
	Workspace    string                   `json:"workspace"`
	WorkspaceURI string                   `json:"workspaceUri"`
	Branch       string                   `json:"branch,omitempty"`
	BaseRef      string                   `json:"baseRef,omitempty"`
	Tests        []TestScenarioItem       `json:"tests"`
	TagCloud     []testscenarios.TagCount `json:"tagCloud"`
	Formats      []string                 `json:"formats"`
	Stats        testscenarios.Stats      `json:"stats"`
}

// testScenarioCache keeps one test-scenario index per workspace root.
type testScenarioCache struct {
	mu      sync.Mutex
	entries map[string]*testScenarioCacheEntry
}

// testScenarioCacheEntry is the index of one workspace root. Its mutex makes
// each request see a consistent set of open-buffer overlays.
type testScenarioCacheEntry struct {
	mu             sync.Mutex
	naming         config.FileNamingConfig
	index          *testscenarios.Index
	activeOverlays map[string]bool
}

func newTestScenarioCache() *testScenarioCache {
	return &testScenarioCache{entries: make(map[string]*testScenarioCacheEntry)}
}

func (c *testScenarioCache) entry(root string) *testScenarioCacheEntry {
	key := normalizedPathKey(root)
	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.entries[key]
	if e == nil {
		e = &testScenarioCacheEntry{}
		c.entries[key] = e
	}
	return e
}

func (s *Server) registerTestScenarios() {
	s.HandleRequest(RequestTestScenarios, s.handleTestScenarios)
}

func (s *Server) handleTestScenarios(ctx context.Context, params json.RawMessage) (any, error) {
	var p TestScenariosParams
	if err := decodeNavSyncParams(params, &p); err != nil {
		return nil, err
	}
	if _, err := testscenarios.ParseIDFilter(p.CodeunitFilter); err != nil {
		return nil, &ResponseError{Code: CodeInvalidParams, Message: err.Error()}
	}
	root, cfg, err := s.navSyncWorkspace(p.WorkspaceURI)
	if err != nil {
		return nil, err
	}

	base := navsync.Base{Ref: p.BaseRef, Auto: p.AutoBase}
	changed, branch, baseRef, err := testScenarioGit(ctx, root, cfg, base, p.ChangedOnly)
	if err != nil {
		return nil, navSyncResponseError(err)
	}

	entry := s.testScenarios.entry(root)
	entry.mu.Lock()
	defer entry.mu.Unlock()
	if entry.index == nil || !reflect.DeepEqual(entry.naming, cfg.FileNaming) {
		entry.naming = cfg.FileNaming
		entry.index = testscenarios.NewIndex(nil, cfg.FileNaming)
		entry.activeOverlays = make(map[string]bool)
	}
	if err := entry.index.ScanDir(ctx, root); err != nil {
		return nil, navSyncResponseError(err)
	}
	s.syncTestScenarioOverlays(entry, root, cfg.FileNaming)

	res, err := entry.index.Query(testscenarios.Query{
		SelectedTags:    p.SelectedTags,
		CodeunitFilter:  p.CodeunitFilter,
		TextQuery:       p.TextQuery,
		ChangedOnly:     p.ChangedOnly,
		ChangedPaths:    changed,
		Format:          p.Format,
		IncludeUntagged: p.IncludeUntagged,
	})
	if err != nil {
		return nil, &ResponseError{Code: CodeInternalError, Message: err.Error()}
	}

	tests := make([]TestScenarioItem, 0, len(res.Tests))
	for _, ts := range res.Tests {
		item := TestScenarioItem{TestScenario: ts}
		if ts.AbsPath != "" {
			item.URI = PathToFileURI(ts.AbsPath)
		}
		tests = append(tests, item)
	}
	tagCloud := res.TagCloud
	if tagCloud == nil {
		tagCloud = []testscenarios.TagCount{}
	}
	formats := res.Formats
	if formats == nil {
		formats = []string{}
	}
	return TestScenariosResult{
		Workspace:    root,
		WorkspaceURI: PathToFileURI(root),
		Branch:       branch,
		BaseRef:      baseRef,
		Tests:        tests,
		TagCloud:     tagCloud,
		Formats:      formats,
		Stats:        res.Stats,
	}, nil
}

// testScenarioGit returns the object paths changed on the branch relative to
// base, together with the branch and base names. Without changedOnly, a root
// that is not a usable Git repository only yields an empty change set.
func testScenarioGit(ctx context.Context, root string, cfg *config.Config, base navsync.Base, changedOnly bool) (map[string]bool, string, string, error) {
	sel, err := navsync.SelectForCheck(ctx, root, cfg, base)
	if err != nil {
		if ctx.Err() != nil || changedOnly {
			return nil, "", "", err
		}
		return nil, "", "", nil
	}
	var branch, baseRef string
	repoRoot := root
	if id, err := gitdiff.ReadNavIdentity(ctx, root, testScenarioBaseRef(base, cfg)); err == nil {
		branch, baseRef = id.Branch, id.BaseRef
		if id.Root != "" {
			repoRoot = id.Root
		}
	}
	changed := make(map[string]bool, len(sel.Paths)*2)
	for _, rel := range sel.Paths {
		slash := filepath.ToSlash(rel)
		changed[slash] = true
		changed[filepath.ToSlash(filepath.Join(repoRoot, filepath.FromSlash(slash)))] = true
	}
	return changed, branch, baseRef, nil
}

// testScenarioBaseRef selects the ref the way navsync does for base.
func testScenarioBaseRef(base navsync.Base, cfg *config.Config) string {
	switch {
	case base.Auto:
		return ""
	case base.Ref != "":
		return base.Ref
	default:
		return cfg.NavSync.EffectiveBaseRef()
	}
}

// syncTestScenarioOverlays makes open editor buffers under root take
// precedence over their disk state and drops overlays of buffers that are no
// longer open. A buffer that fails to parse falls back to the disk state.
func (s *Server) syncTestScenarioOverlays(entry *testScenarioCacheEntry, root string, naming config.FileNamingConfig) {
	active := make(map[string]bool)
	for _, snap := range s.documents.snapshots() {
		if snap.Path == "" || !pathWithinDir(root, snap.Path) || !naming.IsObjectFile(snap.Path) {
			continue
		}
		if err := entry.index.SetOverlay(root, snap.Path, []byte(snap.Text)); err != nil {
			entry.index.ClearOverlay(snap.Path)
			continue
		}
		active[normalizedPathKey(snap.Path)] = true
	}
	for key := range entry.activeOverlays {
		if !active[key] {
			entry.index.ClearOverlay(key)
		}
	}
	entry.activeOverlays = active
}
