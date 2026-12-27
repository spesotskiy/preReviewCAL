package lsp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/finsql"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/navsync"
)

// navSyncBaseState captures everything a read-only base-ref query must leave
// untouched: the index, HEAD, the project config and every ref.
func navSyncBaseState(t *testing.T, root string) string {
	t.Helper()
	var b strings.Builder
	for _, name := range []string{"index", "HEAD", "packed-refs"} {
		data, err := os.ReadFile(filepath.Join(root, ".git", name))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		fmt.Fprintf(&b, "%s=%x\n", name, data)
	}
	cfg, err := os.ReadFile(filepath.Join(root, ".prereviewcal.json"))
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintf(&b, "config=%s\n", cfg)
	b.WriteString(navSyncGit(t, root, "for-each-ref"))
	return b.String()
}

func navSyncJSONKeys(t *testing.T, raw []byte) []string {
	t.Helper()
	var v map[string]any
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	keys := make([]string, 0, len(v))
	for k := range v {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func TestNavSyncBaseRefsCatalogIsReadOnlyAndNeedsNoService(t *testing.T) {
	dataDir := t.TempDir()
	t.Setenv("PREREVIEWCAL_NAV_DATA_DIR", dataDir)
	root := navSyncRepo(t, "enu")
	navSyncGit(t, root, "branch", "A", "master")
	navSyncGit(t, root, "update-ref", "refs/remotes/origin/master", "master")
	navSyncGit(t, root, "update-ref", "refs/remotes/origin/feature", "feature")
	navSyncGit(t, root, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/master")
	navSyncGit(t, root, "tag", "v1")
	// An unresolvable project base must not break the catalog.
	cfg := `{"language":"enu","navSync":{"baseRef":"refs/heads/gone"},"finsql":{"servername":"nav-sql.local","database":"NAV_TEST"}}`
	if err := os.WriteFile(filepath.Join(root, ".prereviewcal.json"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	before := navSyncBaseState(t, root)

	ff := &navSyncFakeFactory{}
	c := startServer(t, func(s *Server) { s.navSync.factory = ff.factory })
	initNavSyncClient(t, c, root, false)
	m, _ := navSyncCall(t, c, 10, RequestNavSyncBaseRefs, map[string]any{"workspaceUri": PathToFileURI(root)})
	got := navSyncDecode[navsync.BaseRefs](t, m)
	want := navsync.BaseRefs{
		ConfiguredRef: "refs/heads/gone",
		AutoRef:       "master",
		Branches: []navsync.BaseRefOption{
			{Ref: "refs/heads/A", Name: "A"},
			{Ref: "refs/heads/feature", Name: "feature"},
			{Ref: "refs/heads/master", Name: "master"},
			{Ref: "refs/remotes/origin/feature", Name: "origin/feature", Remote: true},
			{Ref: "refs/remotes/origin/master", Name: "origin/master", Remote: true},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("baseRefs = %+v\nwant %+v", got, want)
	}
	if keys := navSyncJSONKeys(t, m.Result); !reflect.DeepEqual(keys, []string{"autoRef", "branches", "configuredRef"}) {
		t.Fatalf("result keys = %v", keys)
	}
	var raw struct {
		Branches []map[string]any `json:"branches"`
	}
	if err := json.Unmarshal(m.Result, &raw); err != nil {
		t.Fatal(err)
	}
	if keys := navSyncJSONKeys(t, mustJSON(t, raw.Branches[0])); !reflect.DeepEqual(keys, []string{"name", "ref", "remote"}) {
		t.Fatalf("branch keys = %v", keys)
	}
	if ff.count() != 0 {
		t.Fatalf("baseRefs created %d navsync services, want 0", ff.count())
	}
	if entries, err := os.ReadDir(dataDir); err != nil || len(entries) != 0 {
		t.Fatalf("baseRefs wrote to the NAV Sync data dir: %v, %v", entries, err)
	}
	if after := navSyncBaseState(t, root); after != before {
		t.Fatalf("baseRefs changed repository state:\nbefore:\n%s\nafter:\n%s", before, after)
	}
	shutdownNavTestClient(t, c)
}

func TestNavSyncBaseRefsRejectsForeignAndNonRepositoryRoots(t *testing.T) {
	root := navSyncRepo(t, "enu")
	other := navSyncRepo(t, "enu")
	sub := filepath.Join(root, "sub")
	navSyncWriteFile(t, filepath.Join(sub, "x.txt"), "x")
	plain := t.TempDir()
	ff := &navSyncFakeFactory{}
	c := startServer(t, func(s *Server) { s.navSync.factory = ff.factory })
	initNavSyncClient(t, c, root, false)

	m, _ := navSyncCall(t, c, 20, RequestNavSyncBaseRefs, map[string]any{"workspaceUri": PathToFileURI(other)})
	expectNavSyncError(t, m, i18n.NavSyncCodeAccessDenied, "enu")
	m, _ = navSyncCall(t, c, 21, RequestNavSyncBaseRefs, map[string]any{"workspaceUri": PathToFileURI(sub)})
	expectNavSyncError(t, m, i18n.NavSyncCodeAccessDenied, "enu")
	m, _ = navSyncCall(t, c, 22, RequestNavSyncBaseRefs, map[string]any{})
	expectNavSyncError(t, m, i18n.NavSyncCodeInvalidRequest, "enu")
	if ff.count() != 0 {
		t.Fatalf("rejected baseRefs created %d services, want 0", ff.count())
	}
	shutdownNavTestClient(t, c)

	c = startServer(t, func(s *Server) { s.navSync.factory = ff.factory })
	initNavSyncClient(t, c, plain, false)
	m, _ = navSyncCall(t, c, 23, RequestNavSyncBaseRefs, map[string]any{"workspaceUri": PathToFileURI(plain)})
	// A folder without .prereviewcal.json reports messages in the default language.
	expectNavSyncError(t, m, i18n.NavSyncCodeInvalidGit, config.DefaultLanguage)
	shutdownNavTestClient(t, c)
}

func TestNavSyncBaseRefsHandlerHonoursCancellation(t *testing.T) {
	root := navSyncRepo(t, "enu")
	s := NewServer(io.Discard, nil)
	s.SetWorkspaceRoot(root)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	params := mustJSON(t, map[string]any{"workspaceUri": PathToFileURI(root)})
	if _, err := s.navSync.handleBaseRefs(ctx, params); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled baseRefs error = %v, want context.Canceled", err)
	}
	if _, ok := s.requests[RequestNavSyncBaseRefs]; !ok {
		t.Fatal("prereviewcal/navSync/baseRefs is not registered")
	}
}

func TestNavSyncBaseSelectionRoutesOnlyValidCombinations(t *testing.T) {
	root := navSyncRepo(t, "enu")
	ff := &navSyncFakeFactory{make: func() *navSyncFake { return &navSyncFake{} }}
	c := startServer(t, func(s *Server) { s.navSync.factory = ff.factory })
	initNavSyncClient(t, c, root, false)
	ws := PathToFileURI(root)
	key := finsql.ObjectKey{Type: "Codeunit", ID: 50000}

	m, _ := navSyncCall(t, c, 10, RequestNavSyncStatus, map[string]any{"workspaceUri": ws})
	navSyncDecode[navsync.Status](t, m)
	if got := ff.last(t).baseCopy(); got != (navsync.Base{}) {
		t.Fatalf("status without fields selected %+v, want project default", got)
	}
	m, _ = navSyncCall(t, c, 11, RequestNavSyncStatus, map[string]any{"workspaceUri": ws, "baseRef": "refs/remotes/origin/main"})
	navSyncDecode[navsync.Status](t, m)
	if got := ff.last(t).baseCopy(); got != (navsync.Base{Ref: "refs/remotes/origin/main"}) {
		t.Fatalf("status explicit base = %+v", got)
	}
	m, _ = navSyncCall(t, c, 12, RequestNavSyncStatus, map[string]any{"workspaceUri": ws, "autoBase": true})
	navSyncDecode[navsync.Status](t, m)
	if got := ff.last(t).baseCopy(); got != (navsync.Base{Auto: true}) {
		t.Fatalf("status autoBase = %+v", got)
	}
	m, _ = navSyncCall(t, c, 13, RequestNavSyncDiff, map[string]any{"workspaceUri": ws, "key": key, "autoBase": true})
	navSyncDecode[navsync.Diff](t, m)
	if got := ff.last(t).baseCopy(); got != (navsync.Base{Auto: true}) {
		t.Fatalf("diff autoBase = %+v", got)
	}
	m, _ = navSyncCall(t, c, 14, RequestNavSyncDiff, map[string]any{"workspaceUri": ws, "key": key, "baseRef": "refs/heads/A"})
	navSyncDecode[navsync.Diff](t, m)
	if f := ff.last(t); f.baseCopy() != (navsync.Base{Ref: "refs/heads/A"}) {
		t.Fatalf("diff explicit base = %+v", f.baseCopy())
	}

	m, _ = navSyncCall(t, c, 15, RequestNavSyncList, map[string]any{"workspaceUri": ws, "baseRef": "refs/heads/B", "request": navsync.Request{Mode: navsync.Import, AllEligible: true}})
	navSyncDecode[navsync.Plan](t, m)
	if got := ff.last(t).requestCopy(); got.BaseRef != "refs/heads/B" || got.AutoBase {
		t.Fatalf("list top-level baseRef request = %+v", got)
	}
	m, _ = navSyncCall(t, c, 16, RequestNavSyncList, map[string]any{"workspaceUri": ws, "autoBase": true, "request": navsync.Request{Mode: navsync.Import, AllEligible: true}})
	navSyncDecode[navsync.Plan](t, m)
	if got := ff.last(t).requestCopy(); got.BaseRef != "" || !got.AutoBase {
		t.Fatalf("list autoBase request = %+v", got)
	}
	m, _ = navSyncCall(t, c, 17, RequestNavSyncPlan, map[string]any{"workspaceUri": ws, "request": navsync.Request{Mode: navsync.Import, AllEligible: true, BaseRef: "refs/heads/A"}, "baseRef": "refs/heads/B"})
	navSyncDecode[navsync.Plan](t, m)
	if got := ff.last(t).requestCopy(); got.BaseRef != "refs/heads/A" {
		t.Fatalf("request.baseRef must win over top-level baseRef: %+v", got)
	}
	m, _ = navSyncCall(t, c, 18, RequestNavSyncPlan, map[string]any{"workspaceUri": ws, "request": navsync.Request{Mode: navsync.Import, AllEligible: true}, "autoBase": true})
	navSyncDecode[navsync.Plan](t, m)
	if got := ff.last(t).requestCopy(); got.BaseRef != "" || !got.AutoBase {
		t.Fatalf("plan autoBase request = %+v", got)
	}
	shutdownNavTestClient(t, c)
}

func TestNavSyncBaseSelectionConflictsAreRejectedBeforeService(t *testing.T) {
	root := navSyncRepo(t, "enu")
	ff := &navSyncFakeFactory{make: func() *navSyncFake { return &navSyncFake{} }}
	c := startServer(t, func(s *Server) { s.navSync.factory = ff.factory })
	initNavSyncClient(t, c, root, false)
	ws := PathToFileURI(root)
	key := finsql.ObjectKey{Type: "Codeunit", ID: 50000}
	req := navsync.Request{Mode: navsync.Import, AllEligible: true}

	cases := []struct {
		id     int
		method string
		params map[string]any
	}{
		{30, RequestNavSyncStatus, map[string]any{"workspaceUri": ws, "autoBase": true, "baseRef": "refs/heads/A"}},
		{31, RequestNavSyncList, map[string]any{"workspaceUri": ws, "autoBase": true, "baseRef": "refs/heads/A", "request": req}},
		{32, RequestNavSyncPlan, map[string]any{"workspaceUri": ws, "baseRef": "refs/heads/A", "request": navsync.Request{Mode: navsync.Import, AllEligible: true, AutoBase: true}}},
		{33, RequestNavSyncDiff, map[string]any{"workspaceUri": ws, "key": key, "autoBase": true, "baseRef": "refs/heads/A"}},
	}
	for _, tc := range cases {
		m, _ := navSyncCall(t, c, tc.id, tc.method, tc.params)
		expectNavSyncError(t, m, i18n.NavSyncCodeInvalidRequest, "enu")
	}
	if ff.count() != 0 {
		t.Fatalf("conflicting base options created %d services, want 0", ff.count())
	}
	shutdownNavTestClient(t, c)
}

func TestNavSyncBaseSelectionWithRealServiceReportsUnavailableRef(t *testing.T) {
	t.Setenv("PREREVIEWCAL_NAV_DATA_DIR", t.TempDir())
	root := navSyncRepo(t, "enu")
	navSyncGit(t, root, "branch", "A", "master")
	c := startServer(t, nil)
	initNavSyncClient(t, c, root, false)
	ws := PathToFileURI(root)

	m, _ := navSyncCall(t, c, 10, RequestNavSyncStatus, map[string]any{"workspaceUri": ws, "baseRef": "refs/heads/missing"})
	expectNavSyncError(t, m, i18n.NavSyncCodeBaseRef, "enu")

	m, _ = navSyncCall(t, c, 11, RequestNavSyncStatus, map[string]any{"workspaceUri": ws, "autoBase": true})
	st := navSyncDecode[navsync.Status](t, m)
	if st.BaseRef != "master" || st.BaseTipSHA != strings.TrimSpace(navSyncGit(t, root, "rev-parse", "master")) {
		t.Fatalf("auto status = %+v", st)
	}
	m, _ = navSyncCall(t, c, 12, RequestNavSyncStatus, map[string]any{"workspaceUri": ws, "baseRef": "refs/heads/A"})
	st = navSyncDecode[navsync.Status](t, m)
	if st.BaseRef != "refs/heads/A" {
		t.Fatalf("explicit status = %+v", st)
	}
	m, _ = navSyncCall(t, c, 13, RequestNavSyncStatus, map[string]any{"workspaceUri": ws, "autoBase": true, "baseRef": "refs/heads/A"})
	expectNavSyncError(t, m, i18n.NavSyncCodeInvalidRequest, "enu")
	shutdownNavTestClient(t, c)
}
