package finsql

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"prereviewcal/internal/config"
)

// ErrSQLStatusUnsupported is returned on non-Windows platforms where the
// built-in Windows .NET SqlClient query helper is unavailable.
var ErrSQLStatusUnsupported = errors.New("finsql: SQL object status query is supported only on Windows")

// ObjectKey identifies a NAV object by canonical type name (e.g. "Codeunit") and numeric ID.
type ObjectKey struct {
	Type string `json:"type"`
	ID   int    `json:"id"`
}

// ObjectStatus holds read-only metadata for one object from NAV dbo.[Object].
type ObjectStatus struct {
	Type        string `json:"type"` // canonical: "Table", "Form", "Report", "Dataport", "Codeunit", "XMLport", "MenuSuite", "Page", "Query"
	ID          int    `json:"id"`
	Name        string `json:"name"`
	Compiled    bool   `json:"compiled"`
	Modified    bool   `json:"modified"`
	Date        string `json:"date,omitempty"` // "YYYY-MM-DD" or ""
	Time        string `json:"time,omitempty"` // "HH:MM:SS" or ""
	VersionList string `json:"versionList,omitempty"`
	Locked      bool   `json:"locked"`
	LockedBy    string `json:"lockedBy,omitempty"`
	RowVersion  string `json:"rowVersion"` // 16-char uppercase hex of SQL timestamp/rowversion
}

var navIntToObjectType = map[int]string{
	1: "Table",
	2: "Form",
	3: "Report",
	4: "Dataport",
	5: "Codeunit",
	6: "XMLport",
	7: "MenuSuite",
	8: "Page",
	9: "Query",
}

var objectTypeToNAVInt = map[string]int{
	"table":     1,
	"form":      2,
	"report":    3,
	"dataport":  4,
	"codeunit":  5,
	"xmlport":   6,
	"menusuite": 7,
	"page":      8,
	"query":     9,
}

// ObjectTypeFromNAVInt converts a NAV 2017 dbo.[Object].[Type] integer to its
// canonical object type name.
func ObjectTypeFromNAVInt(t int) (string, bool) {
	name, ok := navIntToObjectType[t]
	return name, ok
}

// NAVIntFromObjectType converts a NAV object type name (case-insensitive) to
// its NAV 2017 dbo.[Object].[Type] integer value. TableData (0) is not
// accepted.
func NAVIntFromObjectType(name string) (int, bool) {
	id, ok := objectTypeToNAVInt[strings.ToLower(strings.TrimSpace(name))]
	return id, ok
}

// NormalizedObjectHash cleans volatile OBJECT-PROPERTIES (Date, Time, Modified),
// strips BOM, normalizes line endings via CleanForExport, collapses trailing
// blank lines to a single CRLF (matching splitExportObjects vs raw finsql.exe
// exportobjects EOF), and returns the lowercase hex SHA-256 hash.
func NormalizedObjectHash(text string) (string, error) {
	cleaned, err := CleanForExport(text)
	if err != nil {
		return "", err
	}
	cleaned = strings.TrimLeft(cleaned, "\r\n")
	if strings.TrimSpace(cleaned) != "" {
		cleaned = strings.TrimRight(cleaned, " \t\r\n") + "\r\n"
	}
	sum := sha256.Sum256([]byte(cleaned))
	return hex.EncodeToString(sum[:]), nil
}

type rawObjectStatus struct {
	Type        json.RawMessage `json:"type"`
	ID          int             `json:"id"`
	Name        *string         `json:"name"`
	Compiled    bool            `json:"compiled"`
	Modified    bool            `json:"modified"`
	Date        *string         `json:"date"`
	Time        *string         `json:"time"`
	VersionList *string         `json:"versionList"`
	Locked      bool            `json:"locked"`
	LockedBy    *string         `json:"lockedBy"`
	RowVersion  *string         `json:"rowVersion"`
}

func decodeRawObjectType(raw json.RawMessage) (string, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return "", false
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return "", false
		}
		if id, ok := NAVIntFromObjectType(s); ok {
			return ObjectTypeFromNAVInt(id)
		}
		return "", false
	}
	n, err := strconv.Atoi(string(trimmed))
	if err != nil {
		return "", false
	}
	return ObjectTypeFromNAVInt(n)
}

func trimPtr(p *string) string {
	if p == nil {
		return ""
	}
	return strings.TrimSpace(*p)
}

// ParseObjectStatusJSON parses JSON output from the SQL status query into a map
// keyed by ObjectKey. It handles empty input, null, a single JSON object (as
// PowerShell ConvertTo-Json emits for 1 row), and a JSON array. Unknown object
// types (including TableData / 0) are skipped.
func ParseObjectStatusJSON(data []byte) (map[ObjectKey]ObjectStatus, error) {
	result := make(map[ObjectKey]ObjectStatus)
	trimmed := bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	trimmed = bytes.TrimSpace(trimmed)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return result, nil
	}

	var items []rawObjectStatus
	switch trimmed[0] {
	case '[':
		if err := json.Unmarshal(trimmed, &items); err != nil {
			return nil, fmt.Errorf("finsql: parse object status JSON array: %w", err)
		}
	case '{':
		var single rawObjectStatus
		if err := json.Unmarshal(trimmed, &single); err != nil {
			return nil, fmt.Errorf("finsql: parse object status JSON object: %w", err)
		}
		items = []rawObjectStatus{single}
	default:
		return nil, fmt.Errorf("finsql: parse object status JSON: unexpected token %q", trimmed[0])
	}

	for _, item := range items {
		canonType, ok := decodeRawObjectType(item.Type)
		if !ok {
			continue
		}
		st := ObjectStatus{
			Type:        canonType,
			ID:          item.ID,
			Name:        trimPtr(item.Name),
			Compiled:    item.Compiled,
			Modified:    item.Modified,
			Date:        trimPtr(item.Date),
			Time:        trimPtr(item.Time),
			VersionList: trimPtr(item.VersionList),
			Locked:      item.Locked,
			LockedBy:    trimPtr(item.LockedBy),
			RowVersion:  strings.ToUpper(trimPtr(item.RowVersion)),
		}
		result[ObjectKey{Type: canonType, ID: item.ID}] = st
	}
	return result, nil
}

// QueryObjectStatuses runs a read-only SELECT against dbo.[Object] in the
// configured NAV SQL Server database and returns all object statuses keyed by
// ObjectKey.
func QueryObjectStatuses(ctx context.Context, cfg config.FinsqlConfig) (map[ObjectKey]ObjectStatus, error) {
	return queryStatuses(ctx, cfg, nil)
}

// QueryOneStatus avoids fetching the entire NAV catalog for a write guard.
func QueryOneStatus(ctx context.Context, cfg config.FinsqlConfig, key ObjectKey) (ObjectStatus, bool, error) {
	k, err := canonicalObjectKey(key)
	if err != nil {
		return ObjectStatus{}, false, err
	}
	rows, err := queryStatuses(ctx, cfg, &k)
	st, ok := rows[k]
	return st, ok, err
}

func queryStatuses(ctx context.Context, cfg config.FinsqlConfig, key *ObjectKey) (map[ObjectKey]ObjectStatus, error) {
	if strings.TrimSpace(cfg.ServerName) == "" {
		return nil, fmt.Errorf("finsql: servername is required for SQL object status query")
	}
	if strings.TrimSpace(cfg.Database) == "" {
		return nil, fmt.Errorf("finsql: database is required for SQL object status query")
	}
	if !cfg.NTAuthenticationEnabled() && cfg.PasswordFromEnv() == "" {
		return nil, fmt.Errorf("finsql: %s is not set (required for SQL authentication)", cfg.EffectivePasswordEnv())
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return queryObjectStatusesPlatform(ctx, cfg, key)
}
