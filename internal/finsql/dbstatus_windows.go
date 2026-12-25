//go:build windows

package finsql

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"prereviewcal/internal/config"
)

const defaultSQLStatusTimeout = 15 * time.Second

// sqlStatusScript executes a strictly read-only SELECT against dbo.[Object]
// using SqlConnectionStringBuilder and environment variables so user-supplied
// connection parameters are never interpolated into script text or argv.
const sqlStatusScript = `
$ErrorActionPreference = 'Stop'
[Console]::OutputEncoding = [System.Text.Encoding]::UTF8

function Append-JsonString([System.Text.StringBuilder]$sb, [string]$s) {
  [void]$sb.Append('"')
  if ($null -ne $s) {
    for ($i = 0; $i -lt $s.Length; $i++) {
      $ch = $s[$i]
      switch ([int][char]$ch) {
        0x22 { [void]$sb.Append('\"') }
        0x5C { [void]$sb.Append('\\') }
        0x08 { [void]$sb.Append('\b') }
        0x0C { [void]$sb.Append('\f') }
        0x0A { [void]$sb.Append('\n') }
        0x0D { [void]$sb.Append('\r') }
        0x09 { [void]$sb.Append('\t') }
        default {
          $code = [int][char]$ch
          if ($code -lt 0x20) {
            [void]$sb.AppendFormat('\u{0:x4}', $code)
          } else {
            [void]$sb.Append($ch)
          }
        }
      }
    }
  }
  [void]$sb.Append('"')
}

$builder = New-Object System.Data.SqlClient.SqlConnectionStringBuilder
$builder.DataSource = $env:PREREVIEWCAL_SQL_SERVER
$builder.InitialCatalog = $env:PREREVIEWCAL_SQL_DATABASE
$builder.ConnectTimeout = 5
$builder.ApplicationIntent = [System.Data.SqlClient.ApplicationIntent]::ReadOnly
$builder.TrustServerCertificate = $true
if ($env:PREREVIEWCAL_SQL_NTAUTH -eq '1') {
  $builder.IntegratedSecurity = $true
} else {
  $builder.IntegratedSecurity = $false
  $builder.UserID = $env:PREREVIEWCAL_SQL_USER
  $builder.Password = $env:PREREVIEWCAL_SQL_PASSWORD
}

$conn = New-Object System.Data.SqlClient.SqlConnection($builder.ConnectionString)
$cmd = $null
$reader = $null
try {
  $conn.Open()
  $cmd = $conn.CreateCommand()
  $cmd.CommandText = 'SELECT [Type], [ID], [Name], [Compiled], [Modified], [Date], [Time], [Version List], [Locked], [Locked By], CONVERT(varchar(16), CONVERT(varbinary(8), [timestamp]), 2) AS RowVersion FROM [dbo].[Object] WITH (NOLOCK) WHERE [Type] > 0'
  $reader = $cmd.ExecuteReader()
  $sb = New-Object System.Text.StringBuilder 65536
  [void]$sb.Append('[')
  $first = $true
  while ($reader.Read()) {
    if (-not $first) { [void]$sb.Append(',') }
    $first = $false
    $typeVal = [int]$reader.GetValue(0)
    $idVal = [int]$reader.GetValue(1)
    $nameVal = if ($reader.IsDBNull(2)) { '' } else { [string]$reader.GetValue(2) }
    $compiledVal = if ($reader.IsDBNull(3)) { $false } else { [bool]$reader.GetValue(3) }
    $modifiedVal = if ($reader.IsDBNull(4)) { $false } else { [bool]$reader.GetValue(4) }
    $dateVal = if ($reader.IsDBNull(5)) { '' } else { ([datetime]$reader.GetValue(5)).ToString('yyyy-MM-dd') }
    $timeVal = if ($reader.IsDBNull(6)) { '' } else { ([datetime]$reader.GetValue(6)).ToString('HH:mm:ss') }
    $verVal = if ($reader.IsDBNull(7)) { '' } else { [string]$reader.GetValue(7) }
    $lockedVal = if ($reader.IsDBNull(8)) { $false } else { [bool]$reader.GetValue(8) }
    $lockedByVal = if ($reader.IsDBNull(9)) { '' } else { [string]$reader.GetValue(9) }
    $rvVal = if ($reader.IsDBNull(10)) { '' } else { [string]$reader.GetValue(10) }

    [void]$sb.Append('{"type":')
    [void]$sb.Append($typeVal)
    [void]$sb.Append(',"id":')
    [void]$sb.Append($idVal)
    [void]$sb.Append(',"name":')
    Append-JsonString $sb $nameVal
    [void]$sb.Append(',"compiled":')
    [void]$sb.Append($(if ($compiledVal) { 'true' } else { 'false' }))
    [void]$sb.Append(',"modified":')
    [void]$sb.Append($(if ($modifiedVal) { 'true' } else { 'false' }))
    [void]$sb.Append(',"date":')
    Append-JsonString $sb $dateVal
    [void]$sb.Append(',"time":')
    Append-JsonString $sb $timeVal
    [void]$sb.Append(',"versionList":')
    Append-JsonString $sb $verVal
    [void]$sb.Append(',"locked":')
    [void]$sb.Append($(if ($lockedVal) { 'true' } else { 'false' }))
    [void]$sb.Append(',"lockedBy":')
    Append-JsonString $sb $lockedByVal
    [void]$sb.Append(',"rowVersion":')
    Append-JsonString $sb $rvVal
    [void]$sb.Append('}')
  }
  [void]$sb.Append(']')
  [Console]::Out.Write($sb.ToString())
} finally {
  if ($null -ne $reader) { $reader.Dispose() }
  if ($null -ne $cmd) { $cmd.Dispose() }
  if ($null -ne $conn) { $conn.Dispose() }
}
`

func queryObjectStatusesPlatform(ctx context.Context, cfg config.FinsqlConfig) (map[ObjectKey]ObjectStatus, error) {
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, defaultSQLStatusTimeout)
		defer cancel()
	}

	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", "-")
	cmd.Stdin = strings.NewReader(sqlStatusScript)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}

	ntAuth := "0"
	user := cfg.Username
	password := cfg.PasswordFromEnv()
	if cfg.NTAuthenticationEnabled() {
		ntAuth = "1"
		user = ""
		password = ""
	}
	cmd.Env = append(os.Environ(),
		"PREREVIEWCAL_SQL_SERVER="+cfg.ServerName,
		"PREREVIEWCAL_SQL_DATABASE="+cfg.Database,
		"PREREVIEWCAL_SQL_NTAUTH="+ntAuth,
		"PREREVIEWCAL_SQL_USER="+user,
		"PREREVIEWCAL_SQL_PASSWORD="+password,
	)

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		errMsg := strings.TrimSpace(stderr.String())
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && errMsg != "" {
			return nil, fmt.Errorf("finsql: SQL object status query failed (exit %d): %s", exitErr.ExitCode(), errMsg)
		}
		if errMsg != "" {
			return nil, fmt.Errorf("finsql: SQL object status query failed: %w: %s", err, errMsg)
		}
		return nil, fmt.Errorf("finsql: SQL object status query failed: %w", err)
	}

	return ParseObjectStatusJSON(stdout.Bytes())
}
