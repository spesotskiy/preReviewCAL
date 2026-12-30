package navtest

import (
	"context"
	"errors"
	"time"

	"ripside/internal/config"
)

// ErrUnsupportedPlatform is returned when NAV client test execution is
// attempted on a non-Windows platform.
var ErrUnsupportedPlatform = errors.New("navtest: running NAV client tests is supported only on Windows")

// Test outcome statuses.
const (
	StatusPassed       = "passed"
	StatusFailed       = "failed"
	StatusInconclusive = "inconclusive"
	StatusIncomplete   = "incomplete"
	StatusNotRun       = "not_run"
)

// TestTarget describes a single C/AL test method requested for execution.
type TestTarget struct {
	CodeunitID    int    `json:"codeunitId"`
	CodeunitName  string `json:"codeunitName,omitempty"`
	MethodName    string `json:"methodName"`
	Path          string `json:"path,omitempty"`
	MethodLine    int    `json:"methodLine,omitempty"`
	ScenarioID    string `json:"scenarioId,omitempty"`
	ScenarioTitle string `json:"scenarioTitle,omitempty"`
}

// RunRequest describes a NAV client test run.
type RunRequest struct {
	Config             config.FinsqlConfig
	Targets            []TestTarget
	Timeout            time.Duration // <= 0 uses Config.EffectiveTimeout()
	ClientSettingsPath string        // optional override for ClientUserSettings.config (for tests)
}

// CallStackFrame is one parsed line of a NAV GETLASTERRORCALLSTACK dump.
type CallStackFrame struct {
	ObjectType string `json:"objectType,omitempty"`
	ObjectID   int    `json:"objectId,omitempty"`
	ObjectName string `json:"objectName,omitempty"`
	Procedure  string `json:"procedure,omitempty"`
	Line       int    `json:"line,omitempty"`
	URI        string `json:"uri,omitempty"`
	Path       string `json:"path,omitempty"`
	Raw        string `json:"raw"`
}

// TestOutcome is the result of one requested (or extra executed) test method.
type TestOutcome struct {
	CodeunitID      int              `json:"codeunitId"`
	CodeunitName    string           `json:"codeunitName"`
	MethodName      string           `json:"methodName"`
	Status          string           `json:"status"`
	Requested       bool             `json:"requested"`
	DurationMs      int64            `json:"durationMs"`
	ErrorCode       string           `json:"errorCode,omitempty"`
	ErrorMessage    string           `json:"errorMessage,omitempty"`
	CallStack       string           `json:"callStack,omitempty"`
	CallStackFrames []CallStackFrame `json:"callStackFrames,omitempty"`
	StartTime       string           `json:"startTime,omitempty"`
	FinishTime      string           `json:"finishTime,omitempty"`
	Path            string           `json:"path,omitempty"`
	MethodLine      int              `json:"methodLine,omitempty"`
	ScenarioID      string           `json:"scenarioId,omitempty"`
	ScenarioTitle   string           `json:"scenarioTitle,omitempty"`
}

// RunSummary aggregates counts for a NAV client test run.
type RunSummary struct {
	Total         int   `json:"total"`
	Passed        int   `json:"passed"`
	Failed        int   `json:"failed"`
	Inconclusive  int   `json:"inconclusive"`
	Incomplete    int   `json:"incomplete"`
	NotRun        int   `json:"notRun"`
	ExtraExecuted int   `json:"extraExecuted"`
	ExtraFailed   int   `json:"extraFailed"`
	DurationMs    int64 `json:"durationMs"`
}

// RunResult is the structured result of a NAV client test run.
type RunResult struct {
	OK             bool          `json:"ok"`
	TestRunNo      int           `json:"testRunNo,omitempty"`
	Company        string        `json:"company"`
	Database       string        `json:"database"`
	ServerInstance string        `json:"serverInstance"`
	RunnerCodeunit int           `json:"runnerCodeunit"`
	CodeunitIDs    []int         `json:"codeunitIds"`
	CodeunitFilter string        `json:"codeunitFilter"`
	Summary        RunSummary    `json:"summary"`
	Results        []TestOutcome `json:"results"`
	ExtraResults   []TestOutcome `json:"extraResults,omitempty"`
	ClientExitCode int           `json:"clientExitCode"`
	ClientOutput   string        `json:"clientOutput,omitempty"`
	Error          string        `json:"error,omitempty"`
}

// RawTestResult is one raw row from the NAV [CAL Test Result] table (130405).
type RawTestResult struct {
	No           int
	TestRunNo    int
	CodeunitID   int
	CodeunitName string
	FunctionName string
	ResultCode   int
	DurationMs   int64
	ErrorCode    string
	ErrorMessage string
	CallStackRaw []byte
	StartTime    string
	FinishTime   string
}

// ClientRunOutput captures the result of launching the NAV client process.
type ClientRunOutput struct {
	ExitCode int
	Stdout   string
	Stderr   string
}

// SQLStore abstracts SQL Server access to the standard NAV Test Toolkit tables.
type SQLStore interface {
	ResolveCompany(ctx context.Context, cfg config.FinsqlConfig) (string, error)
	PrepareEnabledCodeunits(ctx context.Context, cfg config.FinsqlConfig, company string, codeunitIDs []int) (prevRunNo int, backup []int, err error)
	RestoreEnabledCodeunits(ctx context.Context, cfg config.FinsqlConfig, company string, backup []int) error
	ReadTestResults(ctx context.Context, cfg config.FinsqlConfig, company string, afterRunNo int) ([]RawTestResult, error)
}

// ClientExecutor abstracts launching Microsoft.Dynamics.Nav.Client.exe.
type ClientExecutor interface {
	Run(ctx context.Context, clientPath string, args []string) (ClientRunOutput, error)
}
