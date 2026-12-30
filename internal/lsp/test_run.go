package lsp

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"ripside/internal/config"
	"ripside/internal/navtest"
	"ripside/internal/workspace"
)

// RequestTestRun runs the selected C/AL test methods through the standard NAV
// Test Toolkit objects and Microsoft.Dynamics.Nav.Client.exe in console mode.
const RequestTestRun = "ripside/testRun"

const testRunProgressTitle = "ripSide: Running NAV Tests"

// TestRunParams are the parameters of RequestTestRun.
type TestRunParams struct {
	WorkspaceURI   string               `json:"workspaceUri,omitempty"`
	Targets        []navtest.TestTarget `json:"targets"`
	TimeoutSeconds int                  `json:"timeoutSeconds,omitempty"`
}

// TestRunOutcome is one executed test method with the file:// URI of its
// codeunit.
type TestRunOutcome struct {
	navtest.TestOutcome
	URI string `json:"uri,omitempty"`
}

// TestRunResult is the result of RequestTestRun. Failures of the NAV client
// run (for example a permission error) are reported here with OK false, not as
// JSON-RPC errors.
type TestRunResult struct {
	OK             bool               `json:"ok"`
	TestRunNo      int                `json:"testRunNo,omitempty"`
	Company        string             `json:"company"`
	Database       string             `json:"database"`
	ServerInstance string             `json:"serverInstance"`
	RunnerCodeunit int                `json:"runnerCodeunit"`
	CodeunitIDs    []int              `json:"codeunitIds"`
	CodeunitFilter string             `json:"codeunitFilter"`
	Summary        navtest.RunSummary `json:"summary"`
	Results        []TestRunOutcome   `json:"results"`
	ExtraResults   []TestRunOutcome   `json:"extraResults,omitempty"`
	ClientExitCode int                `json:"clientExitCode"`
	ClientOutput   string             `json:"clientOutput,omitempty"`
	Error          string             `json:"error,omitempty"`
	Workspace      string             `json:"workspace"`
	WorkspaceURI   string             `json:"workspaceUri"`
}

// navTestRunner runs C/AL test targets. *navtest.Runner implements it.
type navTestRunner interface {
	Run(ctx context.Context, req navtest.RunRequest) (navtest.RunResult, error)
}

// navTestRunnerFactory builds the runner of one request. Server.testRunnerFactory
// overrides it in tests; nil selects navtest.NewRunner(nil, nil).
type navTestRunnerFactory func() navTestRunner

func (s *Server) registerTestRun() {
	s.HandleRequest(RequestTestRun, s.handleTestRun)
}

func (s *Server) handleTestRun(ctx context.Context, params json.RawMessage) (any, error) {
	var p TestRunParams
	if err := decodeNavSyncParams(params, &p); err != nil {
		return nil, err
	}
	if err := validateTestRunParams(p); err != nil {
		return nil, err
	}
	root, cfg, err := s.navSyncWorkspace(p.WorkspaceURI)
	if err != nil {
		return nil, err
	}
	fin := cfg.Finsql
	if strings.TrimSpace(fin.ServerName) == "" || strings.TrimSpace(fin.Database) == "" {
		return nil, &ResponseError{Code: CodeInvalidParams, Message: "finsql.servername and finsql.database must be set in .ripside.local.json to run NAV tests"}
	}

	// Runs against one database share the CAL Test Enabled Codeunit table,
	// so they are serialized. A waiting request can be cancelled.
	lock := s.testRunLock(testRunDBKey(fin))
	select {
	case lock <- struct{}{}:
		defer func() { <-lock }()
	case <-ctx.Done():
		return nil, &ResponseError{Code: CodeRequestCancelled, Message: ctx.Err().Error()}
	}

	progress := s.BeginProgress(s.finsql.nextProgressToken(), testRunProgressTitle, fin.Database)
	defer progress.End("")

	runner := s.newTestRunner()
	res, err := runner.Run(ctx, navtest.RunRequest{
		Config:  fin,
		Targets: p.Targets,
		Timeout: time.Duration(p.TimeoutSeconds) * time.Second,
	})
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, &ResponseError{Code: CodeRequestCancelled, Message: ctxErr.Error()}
	}
	if err != nil {
		return nil, &ResponseError{Code: CodeInternalError, Message: err.Error()}
	}

	objects := s.collectTestRunObjects(root)
	codeunitIDs := res.CodeunitIDs
	if codeunitIDs == nil {
		codeunitIDs = []int{}
	}
	return TestRunResult{
		OK:             res.OK,
		TestRunNo:      res.TestRunNo,
		Company:        res.Company,
		Database:       res.Database,
		ServerInstance: res.ServerInstance,
		RunnerCodeunit: res.RunnerCodeunit,
		CodeunitIDs:    codeunitIDs,
		CodeunitFilter: res.CodeunitFilter,
		Summary:        res.Summary,
		Results:        enrichTestRunOutcomes(root, objects, res.Results),
		ExtraResults:   enrichTestRunOutcomes(root, objects, res.ExtraResults),
		ClientExitCode: res.ClientExitCode,
		ClientOutput:   res.ClientOutput,
		Error:          res.Error,
		Workspace:      root,
		WorkspaceURI:   PathToFileURI(root),
	}, nil
}

func validateTestRunParams(p TestRunParams) error {
	if len(p.Targets) == 0 {
		return &ResponseError{Code: CodeInvalidParams, Message: "targets must not be empty"}
	}
	if p.TimeoutSeconds < 0 {
		return &ResponseError{Code: CodeInvalidParams, Message: "timeoutSeconds must be >= 0"}
	}
	for i, t := range p.Targets {
		if t.CodeunitID <= 0 {
			return &ResponseError{Code: CodeInvalidParams, Message: fmt.Sprintf("targets[%d]: codeunitId must be greater than 0", i)}
		}
		if strings.TrimSpace(t.MethodName) == "" {
			return &ResponseError{Code: CodeInvalidParams, Message: fmt.Sprintf("targets[%d]: methodName is required", i)}
		}
	}
	return nil
}

func (s *Server) newTestRunner() navTestRunner {
	if s.testRunnerFactory != nil {
		return s.testRunnerFactory()
	}
	return navtest.NewRunner(nil, nil)
}

// testRunDBKey identifies the NAV database of a run. Server and database
// names are case-insensitive.
func testRunDBKey(cfg config.FinsqlConfig) string {
	return strings.ToLower(strings.TrimSpace(cfg.ServerName)) + "\x00" + strings.ToLower(strings.TrimSpace(cfg.Database))
}

// testRunLock returns the channel lock of one NAV database. A buffered channel
// of capacity 1 is used so that waiting can be interrupted by ctx.Done.
func (s *Server) testRunLock(key string) chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	lock := s.testRunLocks[key]
	if lock == nil {
		lock = make(chan struct{}, 1)
		s.testRunLocks[key] = lock
	}
	return lock
}

// testRunObjectKey identifies a NAV object by its canonical type and ID.
type testRunObjectKey struct {
	objectType string
	id         int
}

// testRunObjectRef locates an object of the workspace. path is workspace
// relative (slash separated) when the file lies inside the workspace root and
// absolute otherwise.
type testRunObjectRef struct {
	path string
	uri  string
}

type testRunObjects map[testRunObjectKey]testRunObjectRef

func testRunKey(objectType string, id int) testRunObjectKey {
	return testRunObjectKey{objectType: workspace.CanonicalObjectType(objectType), id: id}
}

// collectTestRunObjects maps the objects of the workspace and of the
// test-scenario index of root to their locations. The workspace snapshot wins over the
// test index for the same object.
func (s *Server) collectTestRunObjects(root string) testRunObjects {
	out := make(testRunObjects)
	if st := s.workspaceStoreForPath(root); st != nil {
		for _, entry := range st.Snapshot().Entries() {
			if entry.Path == "" {
				continue
			}
			addTestRunObject(out, root, entry.Key.Type, entry.Key.ID, entry.Path)
		}
	}
	scenarios := s.testScenarios.entry(root)
	scenarios.mu.Lock()
	if scenarios.index != nil {
		for _, ts := range scenarios.index.Tests() {
			addTestRunObject(out, root, "Codeunit", ts.CodeunitID, ts.AbsPath)
		}
	}
	scenarios.mu.Unlock()
	return out
}

func addTestRunObject(out testRunObjects, root, objectType string, id int, absPath string) {
	if id <= 0 || absPath == "" {
		return
	}
	key := testRunKey(objectType, id)
	if _, ok := out[key]; ok {
		return
	}
	out[key] = testRunObjectRef{
		path: testRunDisplayPath(root, absPath),
		uri:  PathToFileURI(absPath),
	}
}

func testRunDisplayPath(root, absPath string) string {
	if pathWithinDir(root, absPath) {
		if rel, err := filepath.Rel(root, absPath); err == nil {
			return filepath.ToSlash(rel)
		}
	}
	return filepath.ToSlash(absPath)
}

// enrichTestRunOutcomes adds file:// URIs to outcomes and their call stack
// frames. An outcome without a path takes the path of its codeunit.
func enrichTestRunOutcomes(root string, objects testRunObjects, outcomes []navtest.TestOutcome) []TestRunOutcome {
	out := make([]TestRunOutcome, 0, len(outcomes))
	for _, o := range outcomes {
		item := TestRunOutcome{TestOutcome: o}
		if item.Path != "" {
			abs := item.Path
			if !filepath.IsAbs(abs) {
				abs = filepath.Join(root, filepath.FromSlash(item.Path))
			}
			item.URI = PathToFileURI(abs)
		} else if ref, ok := objects[testRunKey("Codeunit", item.CodeunitID)]; ok {
			item.Path = ref.path
			item.URI = ref.uri
		}
		for i := range item.CallStackFrames {
			frame := &item.CallStackFrames[i]
			if frame.ObjectType == "" || frame.ObjectID <= 0 {
				continue
			}
			if ref, ok := objects[testRunKey(frame.ObjectType, frame.ObjectID)]; ok {
				frame.Path = ref.path
				frame.URI = ref.uri
			}
		}
		out = append(out, item)
	}
	return out
}
