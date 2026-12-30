package navtest

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"ripside/internal/config"
)

type fakeClientCall struct {
	clientPath string
	args       []string
}

type fakeClientExecutor struct {
	mu      sync.Mutex
	out     ClientRunOutput
	err     error
	runFunc func(ctx context.Context, clientPath string, args []string) (ClientRunOutput, error)
	calls   []fakeClientCall
}

func (f *fakeClientExecutor) Run(ctx context.Context, clientPath string, args []string) (ClientRunOutput, error) {
	f.mu.Lock()
	f.calls = append(f.calls, fakeClientCall{clientPath: clientPath, args: append([]string(nil), args...)})
	runFunc := f.runFunc
	out := f.out
	err := f.err
	f.mu.Unlock()
	if runFunc != nil {
		return runFunc(ctx, clientPath, args)
	}
	return out, err
}

func (f *fakeClientExecutor) callList() []fakeClientCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]fakeClientCall, len(f.calls))
	copy(out, f.calls)
	return out
}

type fakeRestoreCall struct {
	company     string
	backup      []int
	ctxErr      error
	hasDeadline bool
}

type fakeSQLStore struct {
	mu sync.Mutex

	resolveCompany string
	resolveErr     error
	resolveCalls   int

	prevRunNo    int
	backup       []int
	prepareErr   error
	prepareIDs   [][]int
	prepareComps []string

	restoreErr   error
	restoreCalls []fakeRestoreCall

	readResults  []RawTestResult
	readErr      error
	readAfterRun []int
}

func (s *fakeSQLStore) ResolveCompany(ctx context.Context, cfg config.FinsqlConfig) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.resolveCalls++
	return s.resolveCompany, s.resolveErr
}

func (s *fakeSQLStore) PrepareEnabledCodeunits(ctx context.Context, cfg config.FinsqlConfig, company string, codeunitIDs []int) (int, []int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.prepareIDs = append(s.prepareIDs, append([]int(nil), codeunitIDs...))
	s.prepareComps = append(s.prepareComps, company)
	return s.prevRunNo, append([]int(nil), s.backup...), s.prepareErr
}

func (s *fakeSQLStore) RestoreEnabledCodeunits(ctx context.Context, cfg config.FinsqlConfig, company string, backup []int) error {
	_, hasDeadline := ctx.Deadline()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.restoreCalls = append(s.restoreCalls, fakeRestoreCall{
		company:     company,
		backup:      append([]int(nil), backup...),
		ctxErr:      ctx.Err(),
		hasDeadline: hasDeadline,
	})
	return s.restoreErr
}

func (s *fakeSQLStore) ReadTestResults(ctx context.Context, cfg config.FinsqlConfig, company string, afterRunNo int) ([]RawTestResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.readAfterRun = append(s.readAfterRun, afterRunNo)
	return append([]RawTestResult(nil), s.readResults...), s.readErr
}

func (s *fakeSQLStore) restoreCallList() []fakeRestoreCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]fakeRestoreCall, len(s.restoreCalls))
	copy(out, s.restoreCalls)
	return out
}

func testBaseConfig(t *testing.T) config.FinsqlConfig {
	t.Helper()
	t.Setenv(config.NavClientPathEnv, "")
	cfg := config.DefaultFinsql()
	cfg.ServerName = `.\NAVDEMO`
	cfg.Database = "Demo Database NAV (10-0)"
	cfg.NavServerName = "navhost"
	cfg.NavServerInstance = "DynamicsNAV100"
	cfg.NavServerClientServicesPort = 7046
	cfg.ClientPath = `C:\NAV\Microsoft.Dynamics.Nav.Client.exe`
	cfg.Company = "CRONUS Test"
	return cfg
}

func TestRunnerRunSuccessWithExtraResults(t *testing.T) {
	store := &fakeSQLStore{
		resolveCompany: "CRONUS Россия ЗАО",
		prevRunNo:      5,
		backup:         []int{134000, 130402},
		readResults: []RawTestResult{
			{No: 1, TestRunNo: 6, CodeunitID: 134000, CodeunitName: "Test Codeunit A", FunctionName: "TestA", ResultCode: 0, DurationMs: 120},
			{No: 2, TestRunNo: 6, CodeunitID: 134000, CodeunitName: "Test Codeunit A", FunctionName: "TestB", ResultCode: 0, DurationMs: 80},
			{No: 3, TestRunNo: 6, CodeunitID: 137082, CodeunitName: "Test Codeunit C", FunctionName: "TestC", ResultCode: 0, DurationMs: 150},
			{No: 4, TestRunNo: 6, CodeunitID: 134000, CodeunitName: "Test Codeunit A", FunctionName: "TestNeighbor", ResultCode: 0, DurationMs: 10},
		},
	}
	exec := &fakeClientExecutor{out: ClientRunOutput{ExitCode: 0, Stdout: "Test run finished"}}
	runner := NewRunner(store, exec)
	cfg := testBaseConfig(t)
	cfg.Company = "" // resolve company through SQLStore

	req := RunRequest{
		Config: cfg,
		Targets: []TestTarget{
			{CodeunitID: 134000, CodeunitName: "Test Codeunit A", MethodName: "TestA", Path: "a.cal", MethodLine: 10, ScenarioID: "S1", ScenarioTitle: "Scenario 1"},
			{CodeunitID: 137082, CodeunitName: "Test Codeunit C", MethodName: "TestC"},
			{CodeunitID: 134000, CodeunitName: "Test Codeunit A", MethodName: "TestB"},
			{CodeunitID: 134000, CodeunitName: "Test Codeunit A", MethodName: "testa"},
		},
	}
	res, err := runner.Run(context.Background(), req)
	if err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	if !res.OK {
		t.Fatalf("expected OK result, got %+v", res)
	}
	if res.Error != "" {
		t.Fatalf("unexpected error: %q", res.Error)
	}
	if res.TestRunNo != 6 {
		t.Fatalf("TestRunNo = %d, want 6", res.TestRunNo)
	}
	if res.Company != "CRONUS Россия ЗАО" || res.Database != "Demo Database NAV (10-0)" ||
		res.ServerInstance != "DynamicsNAV100" || res.RunnerCodeunit != 130402 {
		t.Fatalf("unexpected metadata: %+v", res)
	}
	if res.CodeunitFilter != "134000|137082" {
		t.Fatalf("CodeunitFilter = %q", res.CodeunitFilter)
	}
	if !reflect.DeepEqual(res.CodeunitIDs, []int{134000, 137082}) {
		t.Fatalf("CodeunitIDs = %v", res.CodeunitIDs)
	}
	if len(res.Results) != 3 {
		t.Fatalf("Results len = %d, want 3: %+v", len(res.Results), res.Results)
	}
	first := res.Results[0]
	if first.CodeunitID != 134000 || first.MethodName != "TestA" || first.Status != StatusPassed ||
		!first.Requested || first.DurationMs != 120 || first.CodeunitName != "Test Codeunit A" ||
		first.Path != "a.cal" || first.MethodLine != 10 || first.ScenarioID != "S1" || first.ScenarioTitle != "Scenario 1" {
		t.Fatalf("unexpected result 0: %+v", first)
	}
	if res.Results[1].CodeunitID != 137082 || res.Results[1].MethodName != "TestC" || res.Results[1].Status != StatusPassed {
		t.Fatalf("unexpected result 1: %+v", res.Results[1])
	}
	if res.Results[2].CodeunitID != 134000 || res.Results[2].MethodName != "TestB" || res.Results[2].Status != StatusPassed || res.Results[2].DurationMs != 80 {
		t.Fatalf("unexpected result 2: %+v", res.Results[2])
	}

	if len(res.ExtraResults) != 1 {
		t.Fatalf("ExtraResults len = %d, want 1: %+v", len(res.ExtraResults), res.ExtraResults)
	}
	extra := res.ExtraResults[0]
	if extra.CodeunitID != 134000 || extra.MethodName != "TestNeighbor" || extra.Status != StatusPassed || extra.Requested {
		t.Fatalf("unexpected extra result: %+v", extra)
	}
	wantSummary := RunSummary{Total: 3, Passed: 3, Failed: 0, Inconclusive: 0, Incomplete: 0, NotRun: 0, ExtraExecuted: 1, ExtraFailed: 0, DurationMs: 350}
	if res.Summary != wantSummary {
		t.Fatalf("Summary = %+v, want %+v", res.Summary, wantSummary)
	}

	store.mu.Lock()
	resolveCalls := store.resolveCalls
	prepareIDs := store.prepareIDs
	prepareComps := store.prepareComps
	readAfterRun := store.readAfterRun
	store.mu.Unlock()
	if resolveCalls != 1 {
		t.Fatalf("ResolveCompany calls = %d, want 1", resolveCalls)
	}
	if len(prepareIDs) != 1 || !reflect.DeepEqual(prepareIDs[0], []int{134000, 137082}) {
		t.Fatalf("PrepareEnabledCodeunits IDs = %v, want [[134000 137082]]", prepareIDs)
	}
	if len(prepareComps) != 1 || prepareComps[0] != "CRONUS Россия ЗАО" {
		t.Fatalf("PrepareEnabledCodeunits companies = %v", prepareComps)
	}
	if !reflect.DeepEqual(readAfterRun, []int{5}) {
		t.Fatalf("ReadTestResults afterRunNo = %v, want [5]", readAfterRun)
	}
	restores := store.restoreCallList()
	if len(restores) != 1 {
		t.Fatalf("RestoreEnabledCodeunits calls = %d, want 1", len(restores))
	}
	if !reflect.DeepEqual(restores[0].backup, []int{134000, 130402}) || restores[0].company != "CRONUS Россия ЗАО" {
		t.Fatalf("unexpected restore call: %+v", restores[0])
	}
	if restores[0].ctxErr != nil || !restores[0].hasDeadline {
		t.Fatalf("restore context must be independent with deadline: %+v", restores[0])
	}

	calls := exec.callList()
	if len(calls) != 1 {
		t.Fatalf("client executor calls = %d, want 1", len(calls))
	}
	if calls[0].clientPath != cfg.ClientPath {
		t.Fatalf("clientPath = %q, want %q", calls[0].clientPath, cfg.ClientPath)
	}
	wantURL := "dynamicsnav://navhost:7046/DynamicsNAV100/" + url.PathEscape("CRONUS Россия ЗАО") + "/runcodeunit?codeunit=130402"
	wantArgs := []string{"-consolemode", "-language:1033", wantURL}
	if !reflect.DeepEqual(calls[0].args, wantArgs) {
		t.Fatalf("client args = %v, want %v", calls[0].args, wantArgs)
	}
}

func TestRunnerRunPartialFailure(t *testing.T) {
	callStackRaw := []byte("\"Codeunit Name\"(Codeunit 134000).TestFail line 42\r\n\"Sales-Post\"(Codeunit 80).OnRun(Trigger) line 123")
	store := &fakeSQLStore{
		prevRunNo: 6,
		backup:    []int{134000},
		readResults: []RawTestResult{
			{No: 10, TestRunNo: 7, CodeunitID: 134000, CodeunitName: "Test Codeunit", FunctionName: "TestPass", ResultCode: 0, DurationMs: 50, StartTime: "2026-12-30T10:00:00", FinishTime: "2026-12-30T10:00:01"},
			{No: 11, TestRunNo: 7, CodeunitID: 134000, CodeunitName: "Test Codeunit", FunctionName: "TestFail", ResultCode: 1, DurationMs: 70, ErrorCode: "CALTestFailed", ErrorMessage: "Expected true", CallStackRaw: callStackRaw},
			{No: 12, TestRunNo: 7, CodeunitID: 134000, CodeunitName: "Test Codeunit", FunctionName: "TestInconclusive", ResultCode: 2, DurationMs: 30},
		},
	}
	exec := &fakeClientExecutor{out: ClientRunOutput{ExitCode: 0, Stdout: "done"}}
	runner := NewRunner(store, exec)
	cfg := testBaseConfig(t)
	req := RunRequest{
		Config: cfg,
		Targets: []TestTarget{
			{CodeunitID: 134000, MethodName: "TestPass"},
			{CodeunitID: 134000, MethodName: "TestFail"},
			{CodeunitID: 134000, MethodName: "TestInconclusive"},
			{CodeunitID: 134000, MethodName: "TestNotRun"},
		},
	}
	res, err := runner.Run(context.Background(), req)
	if err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	if res.OK {
		t.Fatalf("expected OK=false for partial failure: %+v", res)
	}
	if res.Error != "" {
		t.Fatalf("client did not fail, Error = %q, want empty", res.Error)
	}
	if res.TestRunNo != 7 {
		t.Fatalf("TestRunNo = %d, want 7", res.TestRunNo)
	}
	if len(res.Results) != 4 {
		t.Fatalf("Results len = %d, want 4", len(res.Results))
	}
	statuses := []string{StatusPassed, StatusFailed, StatusInconclusive, StatusNotRun}
	for i, want := range statuses {
		if res.Results[i].Status != want {
			t.Fatalf("Results[%d].Status = %q, want %q", i, res.Results[i].Status, want)
		}
	}
	failed := res.Results[1]
	if failed.ErrorCode != "CALTestFailed" || failed.ErrorMessage != "Expected true" {
		t.Fatalf("failed result error fields: %+v", failed)
	}
	if !strings.Contains(failed.CallStack, "\n") {
		t.Fatalf("CallStack not normalized: %q", failed.CallStack)
	}
	if len(failed.CallStackFrames) != 2 {
		t.Fatalf("CallStackFrames len = %d, want 2: %+v", len(failed.CallStackFrames), failed.CallStackFrames)
	}
	if failed.CallStackFrames[0].ObjectType != "Codeunit" || failed.CallStackFrames[0].ObjectID != 134000 ||
		failed.CallStackFrames[0].ObjectName != "Codeunit Name" || failed.CallStackFrames[0].Procedure != "TestFail" ||
		failed.CallStackFrames[0].Line != 42 {
		t.Fatalf("unexpected frame 0: %+v", failed.CallStackFrames[0])
	}
	if failed.CallStackFrames[1].ObjectType != "Codeunit" || failed.CallStackFrames[1].ObjectID != 80 ||
		failed.CallStackFrames[1].ObjectName != "Sales-Post" || failed.CallStackFrames[1].Procedure != "OnRun(Trigger)" ||
		failed.CallStackFrames[1].Line != 123 {
		t.Fatalf("unexpected frame 1: %+v", failed.CallStackFrames[1])
	}
	if res.Results[0].StartTime != "2026-12-30T10:00:00" || res.Results[0].FinishTime != "2026-12-30T10:00:01" {
		t.Fatalf("timestamps not copied: %+v", res.Results[0])
	}
	wantSummary := RunSummary{Total: 4, Passed: 1, Failed: 1, Inconclusive: 1, Incomplete: 0, NotRun: 1, ExtraExecuted: 0, ExtraFailed: 0, DurationMs: 150}
	if res.Summary != wantSummary {
		t.Fatalf("Summary = %+v, want %+v", res.Summary, wantSummary)
	}
	if len(res.ExtraResults) != 0 {
		t.Fatalf("ExtraResults = %+v, want none", res.ExtraResults)
	}
	restores := store.restoreCallList()
	if len(restores) != 1 || !reflect.DeepEqual(restores[0].backup, []int{134000}) {
		t.Fatalf("unexpected restore calls: %+v", restores)
	}
}

func TestRunnerRunPermissionErrorStillRestores(t *testing.T) {
	permissionOutput := "Microsoft.Dynamics.Nav.Client.exe\n" +
		"Error : \n" +
		"Microsoft.Dynamics.Nav.Types.NavPermissionException: You do not have the following permissions on Table CAL Test Result: Execute ---> Microsoft.Dynamics.Nav.Types.NavPermissionException: inner\n" +
		"   at Microsoft.Dynamics.Nav.Types.NavPermissionException.Throw()"
	store := &fakeSQLStore{
		prevRunNo: 10,
		backup:    []int{130402, 134000},
	}
	exec := &fakeClientExecutor{out: ClientRunOutput{ExitCode: 1, Stdout: "some client log", Stderr: permissionOutput}}
	runner := NewRunner(store, exec)
	cfg := testBaseConfig(t)
	req := RunRequest{
		Config: cfg,
		Targets: []TestTarget{
			{CodeunitID: 134000, MethodName: "TestA"},
			{CodeunitID: 134000, MethodName: "TestB"},
		},
	}
	res, err := runner.Run(context.Background(), req)
	if err != nil {
		t.Fatalf("Run returned error for client failure: %v", err)
	}
	if res.OK {
		t.Fatalf("expected OK=false: %+v", res)
	}
	if !strings.Contains(res.Error, "You do not have the following permissions on Table CAL Test Result: Execute") {
		t.Fatalf("Error = %q", res.Error)
	}
	if res.Error != "You do not have the following permissions on Table CAL Test Result: Execute" {
		t.Fatalf("Error should be cleaned from stack trace, got %q", res.Error)
	}
	if res.ClientExitCode != 1 {
		t.Fatalf("ClientExitCode = %d, want 1", res.ClientExitCode)
	}
	if res.Summary.Total != 2 || res.Summary.NotRun != 2 {
		t.Fatalf("Summary = %+v, want Total=2 NotRun=2", res.Summary)
	}
	for _, r := range res.Results {
		if r.Status != StatusNotRun || !r.Requested {
			t.Fatalf("expected not_run outcome: %+v", r)
		}
	}
	if !strings.Contains(res.ClientOutput, "some client log") || !strings.Contains(res.ClientOutput, "NavPermissionException") {
		t.Fatalf("ClientOutput = %q", res.ClientOutput)
	}
	restores := store.restoreCallList()
	if len(restores) != 1 || !reflect.DeepEqual(restores[0].backup, []int{130402, 134000}) || restores[0].ctxErr != nil {
		t.Fatalf("permission failure must still restore backup, got %+v", restores)
	}
}

func TestRunnerRunUsesLatestResultRow(t *testing.T) {
	store := &fakeSQLStore{
		prevRunNo: 5,
		backup:    []int{134000},
		readResults: []RawTestResult{
			{No: 1, TestRunNo: 5, CodeunitID: 134000, CodeunitName: "CU", FunctionName: "TestA", ResultCode: 1, DurationMs: 10},
			{No: 2, TestRunNo: 6, CodeunitID: 134000, CodeunitName: "CU", FunctionName: "TestA", ResultCode: 1, DurationMs: 20},
			{No: 3, TestRunNo: 6, CodeunitID: 134000, CodeunitName: "CU", FunctionName: "TestA", ResultCode: 0, DurationMs: 30},
		},
	}
	exec := &fakeClientExecutor{out: ClientRunOutput{ExitCode: 0}}
	runner := NewRunner(store, exec)
	cfg := testBaseConfig(t)
	res, err := runner.Run(context.Background(), RunRequest{
		Config:  cfg,
		Targets: []TestTarget{{CodeunitID: 134000, MethodName: "TestA"}},
	})
	if err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	if !res.OK || res.TestRunNo != 6 {
		t.Fatalf("unexpected result: %+v", res)
	}
	if len(res.Results) != 1 || res.Results[0].Status != StatusPassed || res.Results[0].DurationMs != 30 {
		t.Fatalf("latest row must win: %+v", res.Results)
	}
	if len(res.ExtraResults) != 0 {
		t.Fatalf("duplicate rows for requested target must not become extra results: %+v", res.ExtraResults)
	}
}

func TestRunnerRunNegativeCases(t *testing.T) {
	t.Run("empty targets", func(t *testing.T) {
		runner := NewRunner(&fakeSQLStore{}, &fakeClientExecutor{})
		_, err := runner.Run(context.Background(), RunRequest{Config: testBaseConfig(t)})
		if err == nil || !strings.Contains(err.Error(), "at least one test target") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("invalid codeunit id", func(t *testing.T) {
		runner := NewRunner(&fakeSQLStore{}, &fakeClientExecutor{})
		_, err := runner.Run(context.Background(), RunRequest{
			Config:  testBaseConfig(t),
			Targets: []TestTarget{{CodeunitID: 0, MethodName: "TestA"}},
		})
		if err == nil || !strings.Contains(err.Error(), "codeunitId") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("empty method name", func(t *testing.T) {
		runner := NewRunner(&fakeSQLStore{}, &fakeClientExecutor{})
		_, err := runner.Run(context.Background(), RunRequest{
			Config:  testBaseConfig(t),
			Targets: []TestTarget{{CodeunitID: 134000, MethodName: "   "}},
		})
		if err == nil || !strings.Contains(err.Error(), "methodName") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("missing server name", func(t *testing.T) {
		cfg := testBaseConfig(t)
		cfg.ServerName = ""
		runner := NewRunner(&fakeSQLStore{}, &fakeClientExecutor{})
		_, err := runner.Run(context.Background(), RunRequest{
			Config:  cfg,
			Targets: []TestTarget{{CodeunitID: 134000, MethodName: "TestA"}},
		})
		if err == nil || !strings.Contains(err.Error(), "finsql.servername") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("missing database", func(t *testing.T) {
		cfg := testBaseConfig(t)
		cfg.Database = ""
		runner := NewRunner(&fakeSQLStore{}, &fakeClientExecutor{})
		_, err := runner.Run(context.Background(), RunRequest{
			Config:  cfg,
			Targets: []TestTarget{{CodeunitID: 134000, MethodName: "TestA"}},
		})
		if err == nil || !strings.Contains(err.Error(), "finsql.database") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("missing server instance with empty settings", func(t *testing.T) {
		settingsPath := filepath.Join(t.TempDir(), "ClientUserSettings.config")
		if err := os.WriteFile(settingsPath, []byte(`<configuration><appSettings></appSettings></configuration>`), 0o644); err != nil {
			t.Fatalf("write settings: %v", err)
		}
		store := &fakeSQLStore{}
		exec := &fakeClientExecutor{}
		cfg := testBaseConfig(t)
		cfg.NavServerName = ""
		cfg.NavServerInstance = ""
		cfg.NavServerClientServicesPort = 0
		runner := NewRunner(store, exec)
		_, err := runner.Run(context.Background(), RunRequest{
			Config:             cfg,
			Targets:            []TestTarget{{CodeunitID: 134000, MethodName: "TestA"}},
			ClientSettingsPath: settingsPath,
		})
		if err == nil || !strings.Contains(err.Error(), "finsql.navserverinstance is required") {
			t.Fatalf("err = %v", err)
		}
		if len(store.prepareIDs) != 0 || len(exec.callList()) != 0 {
			t.Fatal("must not prepare or execute when instance is missing")
		}
	})
	t.Run("missing client path", func(t *testing.T) {
		cfg := testBaseConfig(t)
		cfg.ClientPath = ""
		cfg.Path = ""
		runner := NewRunner(&fakeSQLStore{}, &fakeClientExecutor{})
		_, err := runner.Run(context.Background(), RunRequest{
			Config:  cfg,
			Targets: []TestTarget{{CodeunitID: 134000, MethodName: "TestA"}},
		})
		if err == nil || !strings.Contains(err.Error(), "Microsoft.Dynamics.Nav.Client.exe") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("missing client executable with default executor", func(t *testing.T) {
		cfg := testBaseConfig(t)
		cfg.ClientPath = filepath.Join(t.TempDir(), "missing-client.exe")
		runner := NewRunner(&fakeSQLStore{}, nil)
		_, err := runner.Run(context.Background(), RunRequest{
			Config:  cfg,
			Targets: []TestTarget{{CodeunitID: 134000, MethodName: "TestA"}},
		})
		if err == nil || !strings.Contains(err.Error(), "not accessible") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("invalid config values", func(t *testing.T) {
		cfg := testBaseConfig(t)
		cfg.TestLanguage = -1
		runner := NewRunner(&fakeSQLStore{}, &fakeClientExecutor{})
		_, err := runner.Run(context.Background(), RunRequest{
			Config:  cfg,
			Targets: []TestTarget{{CodeunitID: 134000, MethodName: "TestA"}},
		})
		if err == nil || !strings.Contains(err.Error(), "testLanguage") {
			t.Fatalf("err = %v", err)
		}
	})
}

func TestRunnerRestoresOnContextCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	started := make(chan struct{})
	store := &fakeSQLStore{prevRunNo: 1, backup: []int{111, 222}}
	exec := &fakeClientExecutor{
		runFunc: func(runCtx context.Context, clientPath string, args []string) (ClientRunOutput, error) {
			close(started)
			<-runCtx.Done()
			return ClientRunOutput{}, runCtx.Err()
		},
	}
	runner := NewRunner(store, exec)
	cfg := testBaseConfig(t)

	done := make(chan struct{})
	var res RunResult
	var err error
	go func() {
		defer close(done)
		res, err = runner.Run(ctx, RunRequest{
			Config:  cfg,
			Targets: []TestTarget{{CodeunitID: 134000, MethodName: "TestA"}},
		})
	}()
	<-started
	cancel()
	<-done

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Run error = %v, want context.Canceled", err)
	}
	if res.OK {
		t.Fatalf("canceled run must not be OK: %+v", res)
	}
	restores := store.restoreCallList()
	if len(restores) != 1 {
		t.Fatalf("RestoreEnabledCodeunits calls = %d, want 1", len(restores))
	}
	if !reflect.DeepEqual(restores[0].backup, []int{111, 222}) || restores[0].company != "CRONUS Test" {
		t.Fatalf("unexpected restore call: %+v", restores[0])
	}
	if restores[0].ctxErr != nil {
		t.Fatalf("restore context must not be canceled: %v", restores[0].ctxErr)
	}
	if !restores[0].hasDeadline {
		t.Fatal("restore context must have its own deadline")
	}
	store.mu.Lock()
	readCalls := len(store.readAfterRun)
	store.mu.Unlock()
	if readCalls != 0 {
		t.Fatalf("ReadTestResults should not be called after cancellation, calls = %d", readCalls)
	}
}

func TestRunnerRestoreFailureReported(t *testing.T) {
	store := &fakeSQLStore{
		prevRunNo:  1,
		backup:     []int{1},
		restoreErr: errors.New("db down"),
		readResults: []RawTestResult{
			{No: 1, TestRunNo: 2, CodeunitID: 134000, CodeunitName: "CU", FunctionName: "TestA", ResultCode: 0},
		},
	}
	exec := &fakeClientExecutor{out: ClientRunOutput{ExitCode: 0}}
	runner := NewRunner(store, exec)
	res, err := runner.Run(context.Background(), RunRequest{
		Config:  testBaseConfig(t),
		Targets: []TestTarget{{CodeunitID: 134000, MethodName: "TestA"}},
	})
	if err != nil {
		t.Fatalf("restore failure without primary error should be reported in result, got err=%v", err)
	}
	if res.OK {
		t.Fatalf("result must not be OK when restore fails: %+v", res)
	}
	if !strings.Contains(res.Error, "failed to restore") || !strings.Contains(res.Error, "db down") {
		t.Fatalf("restore failure not reported in Error: %q", res.Error)
	}
}

type concurrentFakeStore struct {
	mu           sync.Mutex
	counter      int
	runs         map[int][]int
	restoreCount int
}

func (s *concurrentFakeStore) ResolveCompany(ctx context.Context, cfg config.FinsqlConfig) (string, error) {
	return "CRONUS", nil
}

func (s *concurrentFakeStore) PrepareEnabledCodeunits(ctx context.Context, cfg config.FinsqlConfig, company string, codeunitIDs []int) (int, []int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.counter++
	runNo := s.counter
	if s.runs == nil {
		s.runs = make(map[int][]int)
	}
	s.runs[runNo] = append([]int(nil), codeunitIDs...)
	return runNo - 1, []int{130402}, nil
}

func (s *concurrentFakeStore) RestoreEnabledCodeunits(ctx context.Context, cfg config.FinsqlConfig, company string, backup []int) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	s.mu.Lock()
	s.restoreCount++
	s.mu.Unlock()
	return nil
}

func (s *concurrentFakeStore) ReadTestResults(ctx context.Context, cfg config.FinsqlConfig, company string, afterRunNo int) ([]RawTestResult, error) {
	runNo := afterRunNo + 1
	s.mu.Lock()
	ids := append([]int(nil), s.runs[runNo]...)
	s.mu.Unlock()
	if len(ids) == 0 {
		return nil, fmt.Errorf("no prepared run for %d", runNo)
	}
	return []RawTestResult{{
		No:           1,
		TestRunNo:    runNo,
		CodeunitID:   ids[0],
		CodeunitName: "Concurrent CU",
		FunctionName: "TestConcurrent",
		ResultCode:   0,
		DurationMs:   1,
	}}, nil
}

func TestRunnerConcurrentRuns(t *testing.T) {
	store := &concurrentFakeStore{}
	exec := &fakeClientExecutor{out: ClientRunOutput{ExitCode: 0}}
	runner := NewRunner(store, exec)
	cfg := testBaseConfig(t)

	const workers = 16
	var wg sync.WaitGroup
	results := make([]RunResult, workers)
	errs := make([]error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			codeunitID := 1000 + i
			results[i], errs[i] = runner.Run(context.Background(), RunRequest{
				Config:  cfg,
				Targets: []TestTarget{{CodeunitID: codeunitID, CodeunitName: "Concurrent CU", MethodName: "TestConcurrent"}},
			})
		}(i)
	}
	wg.Wait()

	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			t.Fatalf("worker %d error: %v", i, errs[i])
		}
		res := results[i]
		if !res.OK {
			t.Fatalf("worker %d result not OK: %+v", i, res)
		}
		if len(res.Results) != 1 || res.Results[0].CodeunitID != 1000+i || res.Results[0].Status != StatusPassed {
			t.Fatalf("worker %d unexpected results: %+v", i, res.Results)
		}
	}
	store.mu.Lock()
	restoreCount := store.restoreCount
	store.mu.Unlock()
	if restoreCount != workers {
		t.Fatalf("restore count = %d, want %d", restoreCount, workers)
	}
}
