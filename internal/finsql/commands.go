package finsql

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"ripside/internal/codec"
	"ripside/internal/config"
	"ripside/internal/i18n"
)

// Microsoft Dynamics NAV 2017 Development Environment command line:
// https://learn.microsoft.com/en-us/dynamics-nav/development-environment-commands
//
// finsql.exe uses comma-separated key=value arguments in a single command-line
// string. Relevant commands used by this adapter:
//
//	command=importobjects, file=..., importaction=overwrite, servername=...,
//	  database=..., synchronizeschemachanges=..., ntauthentication=...,
//	  logfile=..., navservername=..., navserverinstance=...,
//	  navservermanagementport=...
//	command=compileobjects, filter=Type=...;ID=..., logfile=..., ...
//	command=exportobjects, file=..., filter=..., logfile=..., ...
const FinsqlDocsURL = "https://learn.microsoft.com/en-us/dynamics-nav/development-environment-commands"

// BuildCommandLine builds the comma-separated argument string passed to
// finsql.exe. The password, when SQL authentication is used, is read from
// RIPSIDE_FINSQL_PASSWORD (or legacy PREREVIEWCAL_FINSQL_PASSWORD) and never from configuration.
func BuildCommandLine(cfg config.FinsqlConfig, command, file, filter, logfile string) (string, error) {
	parts := []string{"command=" + command}
	if file != "" {
		parts = append(parts, "file="+formatCommandValue(file))
	}
	if filter != "" {
		parts = append(parts, "filter="+formatCommandValue(filter))
	}
	if cfg.ServerName != "" {
		parts = append(parts, "servername="+formatCommandValue(cfg.ServerName))
	}
	if cfg.Database != "" {
		parts = append(parts, "database="+formatCommandValue(cfg.Database))
	}
	if command == "importobjects" {
		parts = append(parts, "importaction=overwrite")
	}
	ntAuth := cfg.NTAuthenticationEnabled()
	if ntAuth {
		parts = append(parts, "ntauthentication=yes")
	} else {
		parts = append(parts, "ntauthentication=no")
		if cfg.Username != "" {
			parts = append(parts, "username="+formatCommandValue(cfg.Username))
		}
		password := cfg.PasswordFromEnv()
		if password == "" {
			return "", fmt.Errorf("finsql: %s is not set (required for ntauthentication=no)", cfg.EffectivePasswordEnv())
		}
		parts = append(parts, "password="+formatCommandValue(password))
	}
	if command == "importobjects" || command == "compileobjects" {
		sync := cfg.EffectiveSynchronizeSchemaChanges()
		if sync != "" {
			parts = append(parts, "synchronizeschemachanges="+sync)
		}
	}
	if logfile != "" {
		parts = append(parts, "logfile="+formatCommandValue(logfile))
	}
	if cfg.NavServerName != "" {
		parts = append(parts, "navservername="+formatCommandValue(cfg.NavServerName))
	}
	if cfg.NavServerInstance != "" {
		parts = append(parts, "navserverinstance="+formatCommandValue(cfg.NavServerInstance))
	}
	if cfg.NavServerManagementPort > 0 {
		parts = append(parts, fmt.Sprintf("navservermanagementport=%d", cfg.NavServerManagementPort))
	}
	return strings.Join(parts, ","), nil
}

func formatCommandValue(v string) string {
	if v == "" {
		return v
	}
	if strings.ContainsAny(v, " ,\t\r\n\"") {
		return `"` + strings.ReplaceAll(v, `"`, `\"`) + `"`
	}
	return v
}

type processOutcome struct {
	OK            bool
	ExitCode      int
	ProcessOutput string
	CommandResult CommandResult
	HadResultFile bool
	Issues        []LogIssue
	HadLog        bool
	LogText       string
}

// executeFinsql removes stale logfile/navcommandresult.txt artifacts, runs
// finsql.exe and evaluates the outcome strictly from navcommandresult.txt and
// the logfile (the process exit code is recorded but not trusted).
func (r *Runner) executeFinsql(ctx context.Context, command, file, filter, logfile string) (processOutcome, error) {
	var outcome processOutcome
	if err := r.cfg.Validate(); err != nil {
		return outcome, err
	}
	// Never let an executable override select an implicit database.
	if strings.TrimSpace(r.cfg.ServerName) == "" || strings.TrimSpace(r.cfg.Database) == "" {
		return outcome, errors.New(i18n.Format(r.lang, "finsql.connectionRequired"))
	}
	exe, err := r.resolveFinsqlPath()
	if err != nil {
		return outcome, err
	}
	argString, err := BuildCommandLine(r.cfg, command, file, filter, logfile)
	if err != nil {
		return outcome, err
	}

	workDir := r.commandWorkingDir()
	logDir := filepath.Dir(logfile)
	artifacts := []string{
		logfile,
		filepath.Join(logDir, "navcommandresult.txt"),
	}
	if workDir != "" {
		artifacts = append(artifacts, filepath.Join(workDir, "navcommandresult.txt"))
	}
	for _, p := range artifacts {
		if p == "" {
			continue
		}
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			return outcome, fmt.Errorf("remove old finsql artifact %s: %w", p, err)
		}
	}

	cmd := exec.CommandContext(ctx, exe, argString)
	applyRawCommandLine(cmd, exe, argString)
	if workDir != "" {
		cmd.Dir = workDir
	}
	var outBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &outBuf
	runErr := cmd.Run()
	outcome.ProcessOutput = strings.TrimSpace(outBuf.String())
	if runErr != nil {
		if ctx.Err() != nil {
			return outcome, ctx.Err()
		}
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) {
			outcome.ExitCode = exitErr.ExitCode()
		} else {
			return outcome, fmt.Errorf("start finsql %q: %w", exe, runErr)
		}
	} else {
		outcome.ExitCode = 0
	}

	// Read the log file (NAV writes no logfile when there are no errors, but
	// real or fake runs might still leave an informational file).
	logText := ""
	logFound := false
	if data, err := os.ReadFile(logfile); err == nil {
		logFound = true
		logText = decodeFlexibleText(data)
	}
	outcome.LogText = logText
	outcome.HadLog = logFound && strings.TrimSpace(logText) != ""
	if outcome.HadLog {
		outcome.Issues = ParseLog(logText)
	}

	// navcommandresult.txt is created in the logfile folder (or sometimes in
	// the process working directory); search both locations.
	resultText := ""
	resultFound := false
	candidates := []string{filepath.Join(logDir, "navcommandresult.txt")}
	if workDir != "" {
		candidates = append(candidates, filepath.Join(workDir, "navcommandresult.txt"))
	}
	for _, cand := range candidates {
		if data, err := os.ReadFile(cand); err == nil {
			resultFound = true
			resultText = decodeFlexibleText(data)
			break
		}
	}
	outcome.HadResultFile = resultFound
	if resultFound {
		outcome.CommandResult = ParseCommandResult(resultText)
	}

	outcome.OK = evaluateOutcome(resultFound, outcome.CommandResult, outcome.Issues)
	return outcome, nil
}

func evaluateOutcome(resultFound bool, cmdRes CommandResult, issues []LogIssue) bool {
	if !resultFound || !cmdRes.Success {
		return false
	}
	for _, issue := range issues {
		if defaultSeverity(issue.Severity) == "error" {
			return false
		}
	}
	return true
}

func (r *Runner) commandWorkingDir() string {
	if r.workDir != "" {
		return r.workDir
	}
	wd, err := os.Getwd()
	if err != nil {
		return ""
	}
	return wd
}

// decodeFlexibleText decodes finsql log / result files. Real NAV installations
// may write UTF-8, UTF-16 with BOM or ANSI (cp1251) depending on the locale.
func decodeFlexibleText(data []byte) string {
	if bytes.HasPrefix(data, []byte{0xEF, 0xBB, 0xBF}) {
		data = data[3:]
	}
	if len(data) >= 2 {
		if data[0] == 0xFF && data[1] == 0xFE {
			return decodeUTF16(data[2:], binary.LittleEndian)
		}
		if data[0] == 0xFE && data[1] == 0xFF {
			return decodeUTF16(data[2:], binary.BigEndian)
		}
	}
	if utf8.Valid(data) {
		return string(data)
	}
	if s, err := codec.Decode(data, "cp1251"); err == nil {
		return s
	}
	return string(data)
}

func decodeUTF16(data []byte, order binary.ByteOrder) string {
	n := len(data) / 2
	u := make([]uint16, 0, n)
	for i := 0; i+1 < len(data); i += 2 {
		u = append(u, order.Uint16(data[i:i+2]))
	}
	return string(utf16.Decode(u))
}
