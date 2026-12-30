//go:build windows

package navtest

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"

	"ripside/internal/config"
)

const defaultNavTestSQLTimeout = 15 * time.Second

const navTestSQLScript = `
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
[Console]::OutputEncoding = [System.Text.Encoding]::UTF8

$escChars = [char[]]@(0x22, 0x5C, 0x00, 0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08, 0x09, 0x0A, 0x0B, 0x0C, 0x0D, 0x0E, 0x0F, 0x10, 0x11, 0x12, 0x13, 0x14, 0x15, 0x16, 0x17, 0x18, 0x19, 0x1A, 0x1B, 0x1C, 0x1D, 0x1E, 0x1F)

function Append-JsonString([System.Text.StringBuilder]$sb, [string]$s) {
  [void]$sb.Append('"')
  if ($null -ne $s -and $s.Length -gt 0) {
    if ($s.IndexOfAny($escChars) -lt 0) {
      [void]$sb.Append($s)
    } else {
      for ($i = 0; $i -lt $s.Length; $i++) {
        $ch = $s[$i]
        $code = [int][char]$ch
        switch ($code) {
          0x22 { [void]$sb.Append('\"') }
          0x5C { [void]$sb.Append('\\') }
          0x08 { [void]$sb.Append('\b') }
          0x0C { [void]$sb.Append('\f') }
          0x0A { [void]$sb.Append('\n') }
          0x0D { [void]$sb.Append('\r') }
          0x09 { [void]$sb.Append('\t') }
          default {
            if ($code -lt 0x20) {
              [void]$sb.AppendFormat('\u{0:x4}', $code)
            } else {
              [void]$sb.Append($ch)
            }
          }
        }
      }
    }
  }
  [void]$sb.Append('"')
}

function Open-SqlConnection {
  $builder = New-Object System.Data.SqlClient.SqlConnectionStringBuilder
  $builder['Data Source'] = $env:RIPSIDE_SQL_SERVER
  $builder['Initial Catalog'] = $env:RIPSIDE_SQL_DATABASE
  $builder['Connect Timeout'] = 5
  $builder['TrustServerCertificate'] = $true
  if ($env:RIPSIDE_SQL_NTAUTH -eq '1') {
    $builder['Integrated Security'] = $true
  } else {
    $builder['Integrated Security'] = $false
    $builder['User ID'] = $env:RIPSIDE_SQL_USER
    $builder['Password'] = $env:RIPSIDE_SQL_PASSWORD
  }
  $conn = New-Object System.Data.SqlClient.SqlConnection($builder.ConnectionString)
  $conn.Open()
  return $conn
}

function Assert-TableExists([System.Data.SqlClient.SqlConnection]$conn, [System.Data.SqlClient.SqlTransaction]$tran, [string]$tableName) {
  $cmd = $conn.CreateCommand()
  if ($null -ne $tran) { $cmd.Transaction = $tran }
  $cmd.CommandText = 'SELECT COUNT(*) FROM INFORMATION_SCHEMA.TABLES WHERE TABLE_SCHEMA = ''dbo'' AND TABLE_NAME = @tableName'
  $cmd.Parameters.Add('@tableName', [System.Data.SqlDbType]::NVarChar).Value = $tableName
  $count = [int]$cmd.ExecuteScalar()
  $cmd.Dispose()
  if ($count -le 0) {
    throw ("Required NAV test table not found: [dbo].[{0}]" -f $tableName)
  }
}

function Escape-SqlName([string]$name) {
  return $name.Replace(']', ']]')
}

$conn = $null
try {
  $conn = Open-SqlConnection
  $op = $env:RIPSIDE_TEST_OP

  if ($op -eq 'company') {
    $cmd = $conn.CreateCommand()
    $cmd.CommandText = 'SELECT TOP 1 [Name] FROM [dbo].[Company] ORDER BY [Name]'
    $value = $cmd.ExecuteScalar()
    $cmd.Dispose()
    if ($null -eq $value -or $value -is [System.DBNull]) {
      throw 'No companies found in [dbo].[Company]'
    }
    $sb = New-Object System.Text.StringBuilder
    Append-JsonString $sb ([string]$value)
    [Console]::Out.Write($sb.ToString())
  }
  elseif ($op -eq 'prepare') {
    $tblEnabled = $env:RIPSIDE_TEST_ENABLED_TABLE
    $tblResult = $env:RIPSIDE_TEST_RESULT_TABLE
    $enabledSql = '[dbo].[' + (Escape-SqlName $tblEnabled) + ']'
    $resultSql = '[dbo].[' + (Escape-SqlName $tblResult) + ']'
    $ids = @()
    if ($env:RIPSIDE_TEST_CODEUNITS) {
      foreach ($part in $env:RIPSIDE_TEST_CODEUNITS.Split(',')) {
        $trimmed = $part.Trim()
        if ($trimmed.Length -gt 0) { $ids += [int]$trimmed }
      }
    }
    $tran = $conn.BeginTransaction()
    try {
      Assert-TableExists $conn $tran $tblResult
      Assert-TableExists $conn $tran $tblEnabled

      $cmd = $conn.CreateCommand()
      $cmd.Transaction = $tran
      $cmd.CommandText = 'SELECT ISNULL(MAX([Test Run No_]), 0) FROM ' + $resultSql
      $prevRunNo = [int]$cmd.ExecuteScalar()
      $cmd.Dispose()

      $cmd = $conn.CreateCommand()
      $cmd.Transaction = $tran
      $cmd.CommandText = 'SELECT [Test Codeunit ID] FROM ' + $enabledSql + ' ORDER BY [No_]'
      $reader = $cmd.ExecuteReader()
      $backup = New-Object System.Collections.Generic.List[int]
      try {
        while ($reader.Read()) {
          $backup.Add([int]$reader.GetValue(0))
        }
      } finally {
        $reader.Dispose()
        $cmd.Dispose()
      }

      $cmd = $conn.CreateCommand()
      $cmd.Transaction = $tran
      $cmd.CommandText = 'DELETE FROM ' + $enabledSql
      [void]$cmd.ExecuteNonQuery()
      $cmd.Dispose()

      if ($ids.Count -gt 0) {
        $ins = $conn.CreateCommand()
        $ins.Transaction = $tran
        $ins.CommandText = 'INSERT INTO ' + $enabledSql + ' ([Test Codeunit ID]) VALUES (@id)'
        $p = $ins.Parameters.Add('@id', [System.Data.SqlDbType]::Int)
        foreach ($id in $ids) {
          $p.Value = $id
          [void]$ins.ExecuteNonQuery()
        }
        $ins.Dispose()
      }
      $tran.Commit()

      $sb = New-Object System.Text.StringBuilder
      [void]$sb.Append('{"prevRunNo":').Append($prevRunNo).Append(',"backup":[')
      for ($i = 0; $i -lt $backup.Count; $i++) {
        if ($i -gt 0) { [void]$sb.Append(',') }
        [void]$sb.Append($backup[$i])
      }
      [void]$sb.Append(']}')
      [Console]::Out.Write($sb.ToString())
    } catch {
      try { $tran.Rollback() } catch { }
      throw
    }
  }
  elseif ($op -eq 'restore') {
    $tblEnabled = $env:RIPSIDE_TEST_ENABLED_TABLE
    $enabledSql = '[dbo].[' + (Escape-SqlName $tblEnabled) + ']'
    $ids = @()
    if ($env:RIPSIDE_TEST_CODEUNITS) {
      foreach ($part in $env:RIPSIDE_TEST_CODEUNITS.Split(',')) {
        $trimmed = $part.Trim()
        if ($trimmed.Length -gt 0) { $ids += [int]$trimmed }
      }
    }
    $tran = $conn.BeginTransaction()
    try {
      Assert-TableExists $conn $tran $tblEnabled

      $cmd = $conn.CreateCommand()
      $cmd.Transaction = $tran
      $cmd.CommandText = 'DELETE FROM ' + $enabledSql
      [void]$cmd.ExecuteNonQuery()
      $cmd.Dispose()

      if ($ids.Count -gt 0) {
        $ins = $conn.CreateCommand()
        $ins.Transaction = $tran
        $ins.CommandText = 'INSERT INTO ' + $enabledSql + ' ([Test Codeunit ID]) VALUES (@id)'
        $p = $ins.Parameters.Add('@id', [System.Data.SqlDbType]::Int)
        foreach ($id in $ids) {
          $p.Value = $id
          [void]$ins.ExecuteNonQuery()
        }
        $ins.Dispose()
      }
      $tran.Commit()
      [Console]::Out.Write('{}')
    } catch {
      try { $tran.Rollback() } catch { }
      throw
    }
  }
  elseif ($op -eq 'results') {
    $tblResult = $env:RIPSIDE_TEST_RESULT_TABLE
    $resultSql = '[dbo].[' + (Escape-SqlName $tblResult) + ']'
    Assert-TableExists $conn $null $tblResult

    $cmd = $conn.CreateCommand()
    $cmd.CommandText = 'SELECT [No_], [Test Run No_], [Codeunit ID], [Codeunit Name], [Function Name], [Result], [Execution Time], [Error Code], [Error Message], [Call Stack], [Start Time], [Finish Time] FROM ' + $resultSql + ' WHERE [Test Run No_] > @afterRun ORDER BY [No_]'
    $cmd.Parameters.Add('@afterRun', [System.Data.SqlDbType]::Int).Value = [int]$env:RIPSIDE_TEST_AFTER_RUN_NO
    $reader = $cmd.ExecuteReader()
    try {
      $sb = New-Object System.Text.StringBuilder 262144
      [void]$sb.Append('[')
      $first = $true
      while ($reader.Read()) {
        if ($first) { $first = $false } else { [void]$sb.Append(',') }
        $noVal = [int]$reader.GetValue(0)
        $runVal = [int]$reader.GetValue(1)
        $cuVal = [int]$reader.GetValue(2)
        $cuName = if ($reader.IsDBNull(3)) { '' } else { [string]$reader.GetValue(3) }
        $fnName = if ($reader.IsDBNull(4)) { '' } else { [string]$reader.GetValue(4) }
        $resVal = if ($reader.IsDBNull(5)) { 3 } else { [int]$reader.GetValue(5) }
        $durVal = if ($reader.IsDBNull(6)) { [int64]0 } else { [int64]$reader.GetValue(6) }
        $errCode = if ($reader.IsDBNull(7)) { '' } else { [string]$reader.GetValue(7) }
        $errMsg = if ($reader.IsDBNull(8)) { '' } else { [string]$reader.GetValue(8) }
        $csB64 = ''
        if (-not $reader.IsDBNull(9)) {
          $csBytes = [byte[]]$reader.GetValue(9)
          $csB64 = [Convert]::ToBase64String($csBytes)
        }
        $startVal = ''
        if (-not $reader.IsDBNull(10)) {
          $startVal = ([datetime]$reader.GetValue(10)).ToString('yyyy-MM-ddTHH:mm:ss', [System.Globalization.CultureInfo]::InvariantCulture)
        }
        $finishVal = ''
        if (-not $reader.IsDBNull(11)) {
          $finishVal = ([datetime]$reader.GetValue(11)).ToString('yyyy-MM-ddTHH:mm:ss', [System.Globalization.CultureInfo]::InvariantCulture)
        }

        [void]$sb.Append('{"no":').Append($noVal)
        [void]$sb.Append(',"testRunNo":').Append($runVal)
        [void]$sb.Append(',"codeunitId":').Append($cuVal)
        [void]$sb.Append(',"codeunitName":')
        Append-JsonString $sb $cuName
        [void]$sb.Append(',"functionName":')
        Append-JsonString $sb $fnName
        [void]$sb.Append(',"resultCode":').Append($resVal)
        [void]$sb.Append(',"durationMs":').Append($durVal)
        [void]$sb.Append(',"errorCode":')
        Append-JsonString $sb $errCode
        [void]$sb.Append(',"errorMessage":')
        Append-JsonString $sb $errMsg
        [void]$sb.Append(',"callStackBase64":')
        Append-JsonString $sb $csB64
        [void]$sb.Append(',"startTime":')
        Append-JsonString $sb $startVal
        [void]$sb.Append(',"finishTime":')
        Append-JsonString $sb $finishVal
        [void]$sb.Append('}')
      }
      [void]$sb.Append(']')
      [Console]::Out.Write($sb.ToString())
    } finally {
      $reader.Dispose()
      $cmd.Dispose()
    }
  }
  else {
    throw ('Unknown SQL operation: ' + $op)
  }
} catch {
  $msg = if ($null -ne $_.Exception) { $_.Exception.Message } else { $_.ToString() }
  [Console]::Error.WriteLine($msg)
  exit 1
} finally {
  if ($null -ne $conn) { $conn.Dispose() }
}
`

var encodedNavTestSQLScript = encodePowerShellUTF16LE(navTestSQLScript)

func encodePowerShellUTF16LE(script string) string {
	units := utf16.Encode([]rune(script))
	raw := make([]byte, len(units)*2)
	for i, u := range units {
		binary.LittleEndian.PutUint16(raw[i*2:], u)
	}
	return base64.StdEncoding.EncodeToString(raw)
}

func navTestTableName(company, tableSuffix string) string {
	name := SanitizeNAVSQLCompanyName(company) + "$" + tableSuffix
	return strings.ReplaceAll(name, "]", "]]")
}

func idsToEnv(ids []int) string {
	if len(ids) == 0 {
		return ""
	}
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = strconv.Itoa(id)
	}
	return strings.Join(parts, ",")
}

func runNavTestSQLScript(ctx context.Context, cfg config.FinsqlConfig, op string, extraEnv ...string) (string, error) {
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, defaultNavTestSQLTimeout)
		defer cancel()
	}

	cmd := exec.CommandContext(ctx, "powershell.exe",
		"-NoProfile",
		"-NonInteractive",
		"-ExecutionPolicy", "Bypass",
		"-EncodedCommand", encodedNavTestSQLScript,
	)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}

	ntAuth := "0"
	user := cfg.Username
	password := cfg.PasswordFromEnv()
	if cfg.NTAuthenticationEnabled() {
		ntAuth = "1"
		user = ""
		password = ""
	}
	env := append(os.Environ(),
		"RIPSIDE_SQL_SERVER="+cfg.ServerName,
		"RIPSIDE_SQL_DATABASE="+cfg.Database,
		"RIPSIDE_SQL_NTAUTH="+ntAuth,
		"RIPSIDE_SQL_USER="+user,
		"RIPSIDE_SQL_PASSWORD="+password,
		"RIPSIDE_TEST_OP="+op,
	)
	env = append(env, extraEnv...)
	cmd.Env = env

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		errMsg := strings.TrimSpace(stderr.String())
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && errMsg != "" {
			return "", fmt.Errorf("navtest: SQL %s failed (exit %d): %s", op, exitErr.ExitCode(), errMsg)
		}
		if errMsg != "" {
			return "", fmt.Errorf("navtest: SQL %s failed: %w: %s", op, err, errMsg)
		}
		return "", fmt.Errorf("navtest: SQL %s failed: %w", op, err)
	}

	if len(bytes.TrimSpace(stdout.Bytes())) == 0 {
		if errMsg := strings.TrimSpace(stderr.String()); errMsg != "" {
			return "", fmt.Errorf("navtest: SQL %s produced no output: %s", op, errMsg)
		}
		return "", fmt.Errorf("navtest: SQL %s produced empty output", op)
	}
	return stdout.String(), nil
}

type windowsSQLStore struct{}

func defaultSQLStore() SQLStore {
	return windowsSQLStore{}
}

func (windowsSQLStore) ResolveCompany(ctx context.Context, cfg config.FinsqlConfig) (string, error) {
	out, err := runNavTestSQLScript(ctx, cfg, "company")
	if err != nil {
		return "", err
	}
	var company string
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &company); err != nil {
		return "", fmt.Errorf("navtest: decode NAV company response: %w", err)
	}
	company = strings.TrimSpace(company)
	if company == "" {
		return "", fmt.Errorf("navtest: no NAV company found in [dbo].[Company]")
	}
	return company, nil
}

type prepareEnabledResponse struct {
	PrevRunNo int   `json:"prevRunNo"`
	Backup    []int `json:"backup"`
}

func (windowsSQLStore) PrepareEnabledCodeunits(ctx context.Context, cfg config.FinsqlConfig, company string, codeunitIDs []int) (int, []int, error) {
	out, err := runNavTestSQLScript(ctx, cfg, "prepare",
		"RIPSIDE_TEST_ENABLED_TABLE="+navTestTableName(company, "CAL Test Enabled Codeunit"),
		"RIPSIDE_TEST_RESULT_TABLE="+navTestTableName(company, "CAL Test Result"),
		"RIPSIDE_TEST_CODEUNITS="+idsToEnv(codeunitIDs),
	)
	if err != nil {
		return 0, nil, err
	}
	var resp prepareEnabledResponse
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &resp); err != nil {
		return 0, nil, fmt.Errorf("navtest: decode prepare response: %w", err)
	}
	if resp.Backup == nil {
		resp.Backup = []int{}
	}
	return resp.PrevRunNo, resp.Backup, nil
}

func (windowsSQLStore) RestoreEnabledCodeunits(ctx context.Context, cfg config.FinsqlConfig, company string, backup []int) error {
	_, err := runNavTestSQLScript(ctx, cfg, "restore",
		"RIPSIDE_TEST_ENABLED_TABLE="+navTestTableName(company, "CAL Test Enabled Codeunit"),
		"RIPSIDE_TEST_CODEUNITS="+idsToEnv(backup),
	)
	return err
}

type rawTestResultJSON struct {
	No              int    `json:"no"`
	TestRunNo       int    `json:"testRunNo"`
	CodeunitID      int    `json:"codeunitId"`
	CodeunitName    string `json:"codeunitName"`
	FunctionName    string `json:"functionName"`
	ResultCode      int    `json:"resultCode"`
	DurationMs      int64  `json:"durationMs"`
	ErrorCode       string `json:"errorCode"`
	ErrorMessage    string `json:"errorMessage"`
	CallStackBase64 string `json:"callStackBase64"`
	StartTime       string `json:"startTime"`
	FinishTime      string `json:"finishTime"`
}

func (windowsSQLStore) ReadTestResults(ctx context.Context, cfg config.FinsqlConfig, company string, afterRunNo int) ([]RawTestResult, error) {
	out, err := runNavTestSQLScript(ctx, cfg, "results",
		"RIPSIDE_TEST_RESULT_TABLE="+navTestTableName(company, "CAL Test Result"),
		"RIPSIDE_TEST_AFTER_RUN_NO="+strconv.Itoa(afterRunNo),
	)
	if err != nil {
		return nil, err
	}
	var rows []rawTestResultJSON
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &rows); err != nil {
		return nil, fmt.Errorf("navtest: decode test results response: %w", err)
	}
	results := make([]RawTestResult, 0, len(rows))
	for _, row := range rows {
		var callStack []byte
		if row.CallStackBase64 != "" {
			decoded, err := base64.StdEncoding.DecodeString(row.CallStackBase64)
			if err != nil {
				return nil, fmt.Errorf("navtest: decode call stack for result row %d: %w", row.No, err)
			}
			callStack = decoded
		}
		results = append(results, RawTestResult{
			No:           row.No,
			TestRunNo:    row.TestRunNo,
			CodeunitID:   row.CodeunitID,
			CodeunitName: row.CodeunitName,
			FunctionName: row.FunctionName,
			ResultCode:   row.ResultCode,
			DurationMs:   row.DurationMs,
			ErrorCode:    row.ErrorCode,
			ErrorMessage: row.ErrorMessage,
			CallStackRaw: callStack,
			StartTime:    row.StartTime,
			FinishTime:   row.FinishTime,
		})
	}
	return results, nil
}
