//go:build windows

package finsql

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"

	"prereviewcal/internal/config"
)

const defaultSQLStatusTimeout = 15 * time.Second

// sqlStatusScript executes a strictly read-only SELECT against dbo.[Object]
// using SqlConnectionStringBuilder dictionary keys and environment variables so
// connection parameters are never interpolated into script text or argv.
// It is passed via -EncodedCommand so PowerShell runs it as one atomic script
// and always returns a non-zero exit code on failure.
const sqlStatusScript = `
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

try {
  $builder = New-Object System.Data.SqlClient.SqlConnectionStringBuilder
  $builder['Data Source'] = $env:PREREVIEWCAL_SQL_SERVER
  $builder['Initial Catalog'] = $env:PREREVIEWCAL_SQL_DATABASE
  $builder['Connect Timeout'] = 5
  $builder['ApplicationIntent'] = 'ReadOnly'
  $builder['TrustServerCertificate'] = $true
  if ($env:PREREVIEWCAL_SQL_NTAUTH -eq '1') {
    $builder['Integrated Security'] = $true
  } else {
    $builder['Integrated Security'] = $false
    $builder['User ID'] = $env:PREREVIEWCAL_SQL_USER
    $builder['Password'] = $env:PREREVIEWCAL_SQL_PASSWORD
  }

  $conn = New-Object System.Data.SqlClient.SqlConnection($builder.ConnectionString)
  $cmd = $null
  $reader = $null
  try {
    $conn.Open()
    $cmd = $conn.CreateCommand()
    $cmd.CommandText = 'SELECT [Type], [ID], [Name], [Compiled], [Modified], [Date], [Time], [Version List], [Locked], [Locked By], CONVERT(varchar(16), CONVERT(varbinary(8), [timestamp]), 2) AS RowVersion FROM [dbo].[Object] WHERE [Type] > 0'
    if ($env:PREREVIEWCAL_SQL_OBJECT_ID) {
      $cmd.CommandText += ' AND [Type] = @type AND [ID] = @id'
      $cmd.Parameters.Add('@type', [System.Data.SqlDbType]::Int).Value = [int]$env:PREREVIEWCAL_SQL_OBJECT_TYPE
      $cmd.Parameters.Add('@id', [System.Data.SqlDbType]::Int).Value = [int]$env:PREREVIEWCAL_SQL_OBJECT_ID
    }
    $reader = $cmd.ExecuteReader()
    $sb = New-Object System.Text.StringBuilder 262144
    [void]$sb.Append('[')
    $first = $true
    while ($reader.Read()) {
      if ($first) { $first = $false } else { [void]$sb.Append(',') }
      $typeVal = [int]$reader.GetValue(0)
      $idVal = [int]$reader.GetValue(1)
      $nameVal = if ($reader.IsDBNull(2)) { '' } else { [string]$reader.GetValue(2) }
      $compiledVal = (-not $reader.IsDBNull(3)) -and ([bool]$reader.GetValue(3))
      $modifiedVal = (-not $reader.IsDBNull(4)) -and ([bool]$reader.GetValue(4))
      $dateVal = if ($reader.IsDBNull(5)) { '' } else { ([datetime]$reader.GetValue(5)).ToString('yyyy-MM-dd', [System.Globalization.CultureInfo]::InvariantCulture) }
      $timeVal = if ($reader.IsDBNull(6)) { '' } else { ([datetime]$reader.GetValue(6)).ToString('HH:mm:ss', [System.Globalization.CultureInfo]::InvariantCulture) }
      $verVal = if ($reader.IsDBNull(7)) { '' } else { [string]$reader.GetValue(7) }
      $lockedVal = (-not $reader.IsDBNull(8)) -and ([bool]$reader.GetValue(8))
      $lockedByVal = if ($reader.IsDBNull(9)) { '' } else { [string]$reader.GetValue(9) }
      $rvVal = if ($reader.IsDBNull(10)) { '' } else { [string]$reader.GetValue(10) }

      [void]$sb.Append('{"type":').Append($typeVal).Append(',"id":').Append($idVal).Append(',"name":')
      Append-JsonString $sb $nameVal
      [void]$sb.Append(',"compiled":').Append($(if ($compiledVal) { 'true' } else { 'false' }))
      [void]$sb.Append(',"modified":').Append($(if ($modifiedVal) { 'true' } else { 'false' }))
      [void]$sb.Append(',"date":"').Append($dateVal).Append('","time":"').Append($timeVal).Append('","versionList":')
      Append-JsonString $sb $verVal
      [void]$sb.Append(',"locked":').Append($(if ($lockedVal) { 'true' } else { 'false' }))
      [void]$sb.Append(',"lockedBy":')
      Append-JsonString $sb $lockedByVal
      [void]$sb.Append(',"rowVersion":"').Append($rvVal).Append('"}')
    }
    [void]$sb.Append(']')
    [Console]::Out.Write($sb.ToString())
  } finally {
    if ($null -ne $reader) { $reader.Dispose() }
    if ($null -ne $cmd) { $cmd.Dispose() }
    if ($null -ne $conn) { $conn.Dispose() }
  }
} catch {
  $msg = if ($null -ne $_.Exception) { $_.Exception.Message } else { $_.ToString() }
  [Console]::Error.WriteLine($msg)
  exit 1
}
`

var encodedSQLStatusScript = encodePowerShellUTF16LE(sqlStatusScript)

func encodePowerShellUTF16LE(script string) string {
	units := utf16.Encode([]rune(script))
	raw := make([]byte, len(units)*2)
	for i, u := range units {
		binary.LittleEndian.PutUint16(raw[i*2:], u)
	}
	return base64.StdEncoding.EncodeToString(raw)
}

func queryObjectStatusesPlatform(ctx context.Context, cfg config.FinsqlConfig, key *ObjectKey) (map[ObjectKey]ObjectStatus, error) {
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, defaultSQLStatusTimeout)
		defer cancel()
	}

	cmd := exec.CommandContext(ctx, "powershell.exe",
		"-NoProfile",
		"-NonInteractive",
		"-ExecutionPolicy", "Bypass",
		"-EncodedCommand", encodedSQLStatusScript,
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
	var objectType, objectID string
	if key != nil {
		typ, _ := NAVIntFromObjectType(key.Type)
		objectType, objectID = strconv.Itoa(typ), strconv.Itoa(key.ID)
	}
	cmd.Env = append(os.Environ(),
		"PREREVIEWCAL_SQL_OBJECT_TYPE="+objectType,
		"PREREVIEWCAL_SQL_OBJECT_ID="+objectID,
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

	if len(bytes.TrimSpace(stdout.Bytes())) == 0 {
		if errMsg := strings.TrimSpace(stderr.String()); errMsg != "" {
			return nil, fmt.Errorf("finsql: SQL object status query produced no output: %s", errMsg)
		}
		return nil, fmt.Errorf("finsql: SQL object status query produced empty output")
	}

	return ParseObjectStatusJSON(stdout.Bytes())
}
