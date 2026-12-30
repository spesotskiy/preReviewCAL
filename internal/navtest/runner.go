package navtest

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"ripside/internal/config"
	"ripside/internal/testscenarios"
)

const (
	defaultRunnerRestoreTimeout = 15 * time.Second
	defaultRunnerReadTimeout    = 15 * time.Second
	maxClientOutputBytes        = 32 * 1024
)

// Runner orchestrates a NAV client test run: it prepares the enabled codeunit
// table, launches Microsoft.Dynamics.Nav.Client.exe in console mode, reads the
// result rows and restores the enabled table to its previous state.
type Runner struct {
	store            SQLStore
	exec             ClientExecutor
	statFile         func(string) error
	verifyClientFile bool
}

func defaultStatFile(path string) error {
	_, err := os.Stat(path)
	return err
}

// NewRunner creates a Runner. Nil store/executor fall back to the platform
// defaults (Windows PowerShell SQL access and NAV client process execution).
func NewRunner(store SQLStore, exec ClientExecutor) *Runner {
	r := &Runner{statFile: defaultStatFile}
	if store == nil {
		r.store = defaultSQLStore()
	} else {
		r.store = store
	}
	if exec == nil {
		r.exec = defaultClientExecutor()
		r.verifyClientFile = true
	} else {
		r.exec = exec
	}
	return r
}

type targetKey struct {
	codeunitID int
	method     string
}

// Run executes the requested C/AL test targets through the standard NAV Test
// Toolkit runner codeunit and returns a structured report. A non-nil error is
// returned only for configuration/validation errors, SQL access failures or
// context cancellation; client execution failures are reported in RunResult.
func (r *Runner) Run(ctx context.Context, req RunRequest) (res RunResult, retErr error) {
	if len(req.Targets) == 0 {
		return res, fmt.Errorf("navtest: at least one test target is required")
	}
	for i, t := range req.Targets {
		if t.CodeunitID <= 0 {
			return res, fmt.Errorf("navtest: target %d (codeunit %d): codeunitId must be greater than 0", i, t.CodeunitID)
		}
		if strings.TrimSpace(t.MethodName) == "" {
			return res, fmt.Errorf("navtest: target %d (codeunit %d): methodName is required", i, t.CodeunitID)
		}
	}
	if err := req.Config.Validate(); err != nil {
		return res, fmt.Errorf("navtest: %w", err)
	}
	if strings.TrimSpace(req.Config.ServerName) == "" {
		return res, fmt.Errorf("navtest: finsql.servername is required")
	}
	if strings.TrimSpace(req.Config.Database) == "" {
		return res, fmt.Errorf("navtest: finsql.database is required")
	}

	// Deduplicate targets preserving request order.
	seenTargets := make(map[targetKey]bool, len(req.Targets))
	targets := make([]TestTarget, 0, len(req.Targets))
	for _, t := range req.Targets {
		t.MethodName = strings.TrimSpace(t.MethodName)
		key := targetKey{codeunitID: t.CodeunitID, method: strings.ToLower(t.MethodName)}
		if seenTargets[key] {
			continue
		}
		seenTargets[key] = true
		targets = append(targets, t)
	}

	// Collect sorted unique codeunit IDs.
	idSet := make(map[int]bool, len(targets))
	for _, t := range targets {
		idSet[t.CodeunitID] = true
	}
	codeunitIDs := make([]int, 0, len(idSet))
	for id := range idSet {
		codeunitIDs = append(codeunitIDs, id)
	}
	sort.Ints(codeunitIDs)

	store := r.store
	if store == nil {
		store = defaultSQLStore()
	}
	executor := r.exec
	verifyClientFile := r.verifyClientFile
	if executor == nil {
		executor = defaultClientExecutor()
		verifyClientFile = true
	}
	statFile := r.statFile
	if statFile == nil {
		statFile = defaultStatFile
	}

	clientPath := req.Config.EffectiveClientPath()
	if clientPath == "" {
		return res, fmt.Errorf("navtest: Microsoft.Dynamics.Nav.Client.exe path is not configured (set finsql.clientPath or %s)", config.NavClientPathEnv)
	}
	if verifyClientFile {
		if err := statFile(clientPath); err != nil {
			return res, fmt.Errorf("navtest: NAV client executable %q is not accessible: %w", clientPath, err)
		}
	}

	host, port, instance, err := resolveClientEndpoint(req.Config, req.ClientSettingsPath)
	if err != nil {
		return res, err
	}

	company := strings.TrimSpace(req.Config.Company)
	if company == "" {
		resolved, err := store.ResolveCompany(ctx, req.Config)
		if err != nil {
			return res, fmt.Errorf("navtest: resolve NAV company: %w", err)
		}
		company = strings.TrimSpace(resolved)
		if company == "" {
			return res, fmt.Errorf("navtest: failed to resolve NAV company: no companies found")
		}
	}

	prevRunNo, backup, err := store.PrepareEnabledCodeunits(ctx, req.Config, company, codeunitIDs)
	if err != nil {
		return res, fmt.Errorf("navtest: prepare enabled codeunits: %w", err)
	}

	// Restore the enabled codeunits table unconditionally, using an
	// independent context so cancellation/timeouts cannot skip it.
	defer func() {
		restoreCtx, cancel := context.WithTimeout(context.Background(), defaultRunnerRestoreTimeout)
		defer cancel()
		if err := store.RestoreEnabledCodeunits(restoreCtx, req.Config, company, backup); err != nil {
			if retErr != nil {
				retErr = fmt.Errorf("%w; additionally failed to restore CAL Test Enabled Codeunit: %v", retErr, err)
				return
			}
			msg := fmt.Sprintf("navtest: failed to restore CAL Test Enabled Codeunit: %v", err)
			if res.Error == "" {
				res.Error = msg
			} else {
				res.Error += "; " + msg
			}
			res.OK = false
		}
	}()

	runnerCodeunit := req.Config.EffectiveTestRunnerCodeunit()
	clientURL := BuildClientURL(host, port, instance, company, runnerCodeunit)
	args := BuildClientArgs(clientURL, req.Config.EffectiveTestLanguage())

	timeout := req.Timeout
	if timeout <= 0 {
		timeout = req.Config.EffectiveTimeout()
	}
	runCtx, cancelRun := context.WithTimeout(ctx, timeout)
	execOut, execErr := executor.Run(runCtx, clientPath, args)
	runTimedOut := runCtx.Err() == context.DeadlineExceeded
	cancelRun()

	if err := ctx.Err(); err != nil {
		return res, err
	}

	readCtx, cancelRead := context.WithTimeout(ctx, defaultRunnerReadTimeout)
	rawResults, readErr := store.ReadTestResults(readCtx, req.Config, company, prevRunNo)
	cancelRead()
	if readErr != nil {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		return res, fmt.Errorf("navtest: read test results: %w", readErr)
	}

	maxRunNo := 0
	for _, row := range rawResults {
		if row.TestRunNo > maxRunNo {
			maxRunNo = row.TestRunNo
		}
	}

	latest := make(map[targetKey]int, len(targets))
	for i, row := range rawResults {
		if maxRunNo > 0 && row.TestRunNo != maxRunNo {
			continue
		}
		key := targetKey{codeunitID: row.CodeunitID, method: strings.ToLower(strings.TrimSpace(row.FunctionName))}
		if cur, ok := latest[key]; !ok || row.No >= rawResults[cur].No {
			latest[key] = i
		}
	}

	consumed := make(map[int]bool, len(latest))
	results := make([]TestOutcome, 0, len(targets))
	var summary RunSummary
	for _, t := range targets {
		outcome := TestOutcome{
			CodeunitID:    t.CodeunitID,
			CodeunitName:  t.CodeunitName,
			MethodName:    t.MethodName,
			Status:        StatusNotRun,
			Requested:     true,
			Path:          t.Path,
			MethodLine:    t.MethodLine,
			ScenarioID:    t.ScenarioID,
			ScenarioTitle: t.ScenarioTitle,
		}
		key := targetKey{codeunitID: t.CodeunitID, method: strings.ToLower(t.MethodName)}
		if idx, ok := latest[key]; ok {
			consumed[idx] = true
			outcome = applyRawRow(outcome, rawResults[idx])
			outcome.Requested = true
		}
		results = append(results, outcome)
		summary.Total++
		summary.DurationMs += outcome.DurationMs
		switch outcome.Status {
		case StatusPassed:
			summary.Passed++
		case StatusFailed:
			summary.Failed++
		case StatusInconclusive:
			summary.Inconclusive++
		case StatusIncomplete:
			summary.Incomplete++
		case StatusNotRun:
			summary.NotRun++
		}
	}

	var extras []TestOutcome
	for i, row := range rawResults {
		if maxRunNo > 0 && row.TestRunNo != maxRunNo {
			continue
		}
		key := targetKey{codeunitID: row.CodeunitID, method: strings.ToLower(strings.TrimSpace(row.FunctionName))}
		if consumed[i] || seenTargets[key] {
			continue
		}
		outcome := TestOutcome{
			CodeunitID:   row.CodeunitID,
			CodeunitName: row.CodeunitName,
			MethodName:   row.FunctionName,
			Requested:    false,
		}
		outcome = applyRawRow(outcome, row)
		outcome.Requested = false
		extras = append(extras, outcome)
	}
	sort.SliceStable(extras, func(i, j int) bool {
		if extras[i].CodeunitID != extras[j].CodeunitID {
			return extras[i].CodeunitID < extras[j].CodeunitID
		}
		mi, mj := strings.ToLower(extras[i].MethodName), strings.ToLower(extras[j].MethodName)
		if mi != mj {
			return mi < mj
		}
		return extras[i].MethodName < extras[j].MethodName
	})
	summary.ExtraExecuted = len(extras)
	for _, extra := range extras {
		if extra.Status == StatusFailed {
			summary.ExtraFailed++
		}
	}

	clientOutput := combineClientOutput(execOut)

	processError := ""
	if runTimedOut {
		processError = fmt.Sprintf("NAV client timed out after %s", timeout)
	} else if execErr != nil {
		processError = fmt.Sprintf("NAV client execution failed: %v", execErr)
	} else if execOut.ExitCode != 0 {
		processError = fmt.Sprintf("NAV client exited with code %d", execOut.ExitCode)
	}
	res = RunResult{
		TestRunNo:      maxRunNo,
		Company:        company,
		Database:       strings.TrimSpace(req.Config.Database),
		ServerInstance: instance,
		RunnerCodeunit: runnerCodeunit,
		CodeunitIDs:    codeunitIDs,
		CodeunitFilter: testscenarios.FormatIDFilter(codeunitIDs),
		Summary:        summary,
		Results:        results,
		ExtraResults:   extras,
		ClientExitCode: execOut.ExitCode,
		ClientOutput:   clientOutput,
	}
	if parsed := ParseClientError(clientOutput); parsed != "" {
		res.Error = parsed
	} else {
		res.Error = processError
	}
	res.OK = res.Error == "" && execErr == nil && res.ClientExitCode == 0 &&
		summary.Failed == 0 && summary.Incomplete == 0 && summary.NotRun == 0 &&
		summary.Total > 0
	return res, nil
}

func resolveClientEndpoint(cfg config.FinsqlConfig, settingsPath string) (host string, port int, instance string, err error) {
	host = strings.TrimSpace(cfg.NavServerName)
	port = cfg.NavServerClientServicesPort
	instance = strings.TrimSpace(cfg.NavServerInstance)
	if host == "" || port <= 0 || instance == "" {
		path := strings.TrimSpace(settingsPath)
		if path == "" {
			path = DefaultClientUserSettingsPath()
		}
		if path != "" {
			if settings, readErr := ReadClientUserSettings(path); readErr == nil {
				if host == "" {
					host = strings.TrimSpace(settings.Server)
				}
				if port <= 0 {
					port = settings.ClientServicesPort
				}
				if instance == "" {
					instance = strings.TrimSpace(settings.ServerInstance)
				}
			}
		}
	}
	if instance == "" {
		return "", 0, "", fmt.Errorf("navtest: finsql.navserverinstance is required")
	}
	if host == "" {
		host = "localhost"
	}
	if port <= 0 {
		port = 7046
	}
	return host, port, instance, nil
}

func applyRawRow(outcome TestOutcome, row RawTestResult) TestOutcome {
	if strings.TrimSpace(row.CodeunitName) != "" {
		outcome.CodeunitName = row.CodeunitName
	}
	outcome.Status = statusFromResultCode(row.ResultCode)
	outcome.DurationMs = row.DurationMs
	outcome.ErrorCode = row.ErrorCode
	outcome.ErrorMessage = row.ErrorMessage
	if len(row.CallStackRaw) > 0 {
		outcome.CallStack = DecodeCallStackBLOB(row.CallStackRaw)
		outcome.CallStackFrames = ParseCallStack(outcome.CallStack)
	}
	outcome.StartTime = row.StartTime
	outcome.FinishTime = row.FinishTime
	return outcome
}

func statusFromResultCode(code int) string {
	switch code {
	case 0:
		return StatusPassed
	case 1:
		return StatusFailed
	case 2:
		return StatusInconclusive
	case 3:
		return StatusIncomplete
	default:
		return StatusIncomplete
	}
}

func combineClientOutput(out ClientRunOutput) string {
	stdout := strings.TrimSpace(out.Stdout)
	stderr := strings.TrimSpace(out.Stderr)
	var combined string
	switch {
	case stdout != "" && stderr != "":
		combined = stdout + "\n" + stderr
	case stdout != "":
		combined = stdout
	default:
		combined = stderr
	}
	if len(combined) > maxClientOutputBytes {
		combined = combined[:maxClientOutputBytes]
		for len(combined) > 0 && !utf8.ValidString(combined) {
			combined = combined[:len(combined)-1]
		}
	}
	return combined
}
