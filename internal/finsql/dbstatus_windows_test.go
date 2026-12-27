//go:build windows

package finsql

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"prereviewcal/internal/config"
)

func TestEncodePowerShellUTF16LE(t *testing.T) {
	src := "Write-Output 'Привет'"
	b64 := encodePowerShellUTF16LE(src)
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		t.Fatalf("decode base64: %v", err)
	}
	if len(raw)%2 != 0 {
		t.Fatalf("UTF-16LE length must be even, got %d", len(raw))
	}
	units := make([]uint16, len(raw)/2)
	for i := range units {
		units[i] = binary.LittleEndian.Uint16(raw[i*2:])
	}
	if got := string(utf16.Decode(units)); got != src {
		t.Fatalf("round-trip = %q, want %q", got, src)
	}
}

func TestSQLStatusScriptReadsCommittedRows(t *testing.T) {
	if strings.Contains(strings.ToUpper(sqlStatusScript), "NOLOCK") {
		t.Fatal("object status query must not use NOLOCK: dirty reads would make the pre-write check inconsistent")
	}
}

func TestQueryObjectStatusesUnreachableServerReturnsError(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cfg := config.DefaultFinsql()
	cfg.ServerName = `.\PREREVIEWCAL_NONEXISTENT_SQL_INSTANCE_99999`
	cfg.Database = "NoSuchDatabase"

	// Must return an actual connection error (never a silent empty map due to
	// PowerShell -Command - exit-code swallowing or DataSource keyword errors).
	_, err := QueryObjectStatuses(ctx, cfg)
	if err == nil {
		t.Fatal("expected error for unreachable SQL Server, got nil")
	}
	if strings.Contains(err.Error(), "Keyword not supported") {
		t.Fatalf("SqlConnectionStringBuilder keyword error must not occur: %v", err)
	}
}
