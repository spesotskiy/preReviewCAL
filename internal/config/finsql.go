package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"ripside/internal/codec"
)

// FinsqlPasswordEnv is the primary environment variable that holds the NAV
// database password for finsql.exe. Passwords are never stored in .ripside.json.
const FinsqlPasswordEnv = "RIPSIDE_FINSQL_PASSWORD"

// NavClientPathEnv overrides the path to Microsoft.Dynamics.Nav.Client.exe.
const NavClientPathEnv = "RIPSIDE_NAV_CLIENT"

// LegacyFinsqlPasswordEnv is the deprecated password environment variable name
// kept as a fallback during the PreReviewCAL -> ripSide transition.
const LegacyFinsqlPasswordEnv = "PREREVIEWCAL_FINSQL_PASSWORD"

// FinsqlConfig configures the Microsoft Dynamics NAV 2017 finsql.exe adapter.
//
// Note that Encoding is intentionally separate from the root Config.Encoding:
// the root encoding describes repository/editor files (currently
// "utf-8-nobom"), while FinsqlConfig.Encoding describes the single-byte OEM
// encoding finsql.exe reads and writes on the boundary (default "cp866").
type FinsqlConfig struct {
	// Path is the path to finsql.exe. It can be overridden by the
	// RIPSIDE_FINSQL (or legacy PREREVIEWCAL_FINSQL) environment variable.
	Path string `json:"path"`
	// ServerName is the SQL Server / NAV database server (servername=...).
	ServerName string `json:"servername"`
	// Database is the NAV database name (database=...).
	Database string `json:"database"`
	// NTAuthentication selects Windows authentication (ntauthentication=yes)
	// vs. SQL authentication (ntauthentication=no). Defaults to true.
	NTAuthentication *bool `json:"ntauthentication"`
	// Username is used only when NTAuthentication is false. The matching
	// password is read from the RIPSIDE_FINSQL_PASSWORD (or legacy
	// PREREVIEWCAL_FINSQL_PASSWORD) environment variable and is never stored in
	// configuration files.
	Username string `json:"username"`
	// NavServerName / NavServerInstance / NavServerManagementPort are passed
	// to finsql.exe as navservername / navserverinstance / navservermanagementport.
	NavServerName           string `json:"navservername"`
	NavServerInstance       string `json:"navserverinstance"`
	NavServerManagementPort int    `json:"navservermanagementport"`
	// SynchronizeSchemaChanges is passed as synchronizeschemachanges=...
	// Allowed values: "yes", "no", "force" (case-insensitive).
	SynchronizeSchemaChanges string `json:"synchronizeschemachanges"`
	// Encoding is the encoding used for temporary files passed to and from
	// finsql.exe. Default "cp866"; "cp1251" and "utf-8" are supported too.
	// This is not the repository encoding (see Config.Encoding).
	Encoding string `json:"encoding"`
	// DateFormat overrides the NAV date format used for the Date= line in
	// OBJECT-PROPERTIES during import (for example "dd.MM.yy" or
	// "MM/dd/yy"). When empty, EffectiveDateFormat picks "dd.MM.yy" for
	// "rus" and "MM/dd/yy" for "enu".
	DateFormat string `json:"dateFormat"`
	// CompileOnSave requests compilation after saving in editor integrations.
	CompileOnSave bool `json:"compileOnSave"`
	// TimeoutSeconds caps one finsql operation (startup, compile, cancel).
	// 0 means the default (300 seconds).
	TimeoutSeconds int `json:"timeoutSeconds"`
	// ClientPath is the path to Microsoft.Dynamics.Nav.Client.exe used to run
	// NAV C/AL tests in console mode. It can be overridden by the
	// RIPSIDE_NAV_CLIENT environment variable.
	ClientPath string `json:"clientPath"`
	// NavServerClientServicesPort is the Client Services port used in the
	// dynamicsnav:// URL (0 means the default 7046).
	NavServerClientServicesPort int `json:"navserverclientservicesport"`
	// Company is the NAV company name. When empty the first company from
	// [dbo].[Company] is used.
	Company string `json:"company"`
	// TestLanguage is the LCID passed to the NAV client (0 or negative means
	// the default 1033).
	TestLanguage int `json:"testLanguage"`
	// TestRunnerCodeunit is the codeunit ID of the CAL test runner (0 or
	// negative means the default 130402).
	TestRunnerCodeunit int `json:"testRunnerCodeunit"`
}

// DefaultFinsql returns the default adapter configuration.
func DefaultFinsql() FinsqlConfig {
	return FinsqlConfig{
		NTAuthentication:         boolPtr(true),
		SynchronizeSchemaChanges: "yes",
		Encoding:                 "cp866",
		TimeoutSeconds:           300,
	}
}

// EffectiveEncoding returns the configured finsql encoding, defaulting to
// "cp866" when empty.
func (c FinsqlConfig) EffectiveEncoding() string {
	enc := strings.TrimSpace(c.Encoding)
	if enc == "" {
		return "cp866"
	}
	return enc
}

// EffectiveDateFormat returns the NAV date format for OBJECT-PROPERTIES.
// An explicit DateFormat wins; otherwise the format depends on the output
// language: "dd.MM.yy" for "rus" and "MM/dd/yy" for "enu".
func (c FinsqlConfig) EffectiveDateFormat(lang string) string {
	if f := strings.TrimSpace(c.DateFormat); f != "" {
		return f
	}
	if norm, ok := NormalizeLanguage(lang); ok && norm == LanguageENU {
		return "MM/dd/yy"
	}
	return "dd.MM.yy"
}

// EffectivePasswordEnv returns the name of the environment variable that
// holds the finsql password.
func (c FinsqlConfig) EffectivePasswordEnv() string {
	return FinsqlPasswordEnv
}

// PasswordFromEnv reads the NAV password from the environment, checking
// RIPSIDE_FINSQL_PASSWORD first and falling back to PREREVIEWCAL_FINSQL_PASSWORD.
// The password is never taken from JSON configuration.
func (c FinsqlConfig) PasswordFromEnv() string {
	if v := os.Getenv(c.EffectivePasswordEnv()); v != "" {
		return v
	}
	return os.Getenv(LegacyFinsqlPasswordEnv)
}

// NTAuthenticationEnabled reports whether Windows authentication is used.
// A nil pointer means the default (true).
func (c FinsqlConfig) NTAuthenticationEnabled() bool {
	return c.NTAuthentication == nil || *c.NTAuthentication
}

// EffectiveSynchronizeSchemaChanges returns the normalized
// synchronizeschemachanges value, defaulting to "yes".
func (c FinsqlConfig) EffectiveSynchronizeSchemaChanges() string {
	v := strings.ToLower(strings.TrimSpace(c.SynchronizeSchemaChanges))
	switch v {
	case "":
		return "yes"
	case "1":
		return "yes"
	case "0":
		return "no"
	default:
		return v
	}
}

// EffectiveTestLanguage returns the configured NAV client language LCID,
// defaulting to 1033 when unset or non-positive.
func (c FinsqlConfig) EffectiveTestLanguage() int {
	if c.TestLanguage <= 0 {
		return 1033
	}
	return c.TestLanguage
}

// EffectiveTestRunnerCodeunit returns the configured CAL test runner
// codeunit ID, defaulting to 130402 when unset or non-positive.
func (c FinsqlConfig) EffectiveTestRunnerCodeunit() int {
	if c.TestRunnerCodeunit <= 0 {
		return 130402
	}
	return c.TestRunnerCodeunit
}

// EffectiveClientPath resolves the path to Microsoft.Dynamics.Nav.Client.exe.
// Precedence: RIPSIDE_NAV_CLIENT env var, then ClientPath, then a client next
// to finsql.exe (Path), otherwise an empty string.
func (c FinsqlConfig) EffectiveClientPath() string {
	if v := strings.TrimSpace(os.Getenv(NavClientPathEnv)); v != "" {
		return v
	}
	if v := strings.TrimSpace(c.ClientPath); v != "" {
		return v
	}
	if v := strings.TrimSpace(c.Path); v != "" {
		return filepath.Join(filepath.Dir(v), "Microsoft.Dynamics.Nav.Client.exe")
	}
	return ""
}

// EffectiveTimeout returns the operation timeout, defaulting to 300 seconds.
func (c FinsqlConfig) EffectiveTimeout() time.Duration {
	sec := c.TimeoutSeconds
	if sec <= 0 {
		sec = 300
	}
	return time.Duration(sec) * time.Second
}

// DateFormatToGoLayout translates a NAV date format (dd, d, MM, M, yy, yyyy)
// into a Go time layout suitable for Time.Format.
func DateFormatToGoLayout(format string) (string, error) {
	f := strings.TrimSpace(format)
	if f == "" {
		return "", fmt.Errorf("finsql.dateFormat: empty date format")
	}
	var b strings.Builder
	sawDay, sawMonth, sawYear := false, false, false
	for i := 0; i < len(f); {
		ch := f[i]
		switch ch {
		case 'd', 'M', 'y':
			j := i
			for j < len(f) && f[j] == ch {
				j++
			}
			n := j - i
			switch ch {
			case 'd':
				switch n {
				case 1:
					b.WriteString("2")
				case 2:
					b.WriteString("02")
				default:
					return "", fmt.Errorf("finsql.dateFormat %q: unsupported day token %q", format, f[i:j])
				}
				sawDay = true
			case 'M':
				switch n {
				case 1:
					b.WriteString("1")
				case 2:
					b.WriteString("01")
				default:
					return "", fmt.Errorf("finsql.dateFormat %q: unsupported month token %q", format, f[i:j])
				}
				sawMonth = true
			case 'y':
				switch n {
				case 2:
					b.WriteString("06")
				case 4:
					b.WriteString("2006")
				default:
					return "", fmt.Errorf("finsql.dateFormat %q: unsupported year token %q", format, f[i:j])
				}
				sawYear = true
			}
			i = j
		default:
			if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') {
				return "", fmt.Errorf("finsql.dateFormat %q: unsupported token %q", format, string(ch))
			}
			b.WriteByte(ch)
			i++
		}
	}
	if !sawDay || !sawMonth || !sawYear {
		return "", fmt.Errorf("finsql.dateFormat %q: format must contain day, month and year tokens", format)
	}
	return b.String(), nil
}

// Validate checks FinsqlConfig values and returns a descriptive error.
func (c FinsqlConfig) Validate() error {
	if _, err := codec.NormalizeEncoding(c.EffectiveEncoding()); err != nil {
		return fmt.Errorf("finsql.encoding: %w", err)
	}
	if c.TimeoutSeconds < 0 {
		return fmt.Errorf("finsql.timeoutSeconds must be >= 0, got %d", c.TimeoutSeconds)
	}
	if c.NavServerManagementPort < 0 || c.NavServerManagementPort > 65535 {
		return fmt.Errorf("finsql.navservermanagementport must be between 0 and 65535, got %d", c.NavServerManagementPort)
	}
	if c.NavServerClientServicesPort < 0 || c.NavServerClientServicesPort > 65535 {
		return fmt.Errorf("finsql.navserverclientservicesport must be between 0 and 65535, got %d", c.NavServerClientServicesPort)
	}
	if c.TestLanguage < 0 {
		return fmt.Errorf("finsql.testLanguage must be >= 0, got %d", c.TestLanguage)
	}
	if c.TestRunnerCodeunit < 0 {
		return fmt.Errorf("finsql.testRunnerCodeunit must be >= 0, got %d", c.TestRunnerCodeunit)
	}
	if strings.TrimSpace(c.DateFormat) != "" {
		if _, err := DateFormatToGoLayout(c.DateFormat); err != nil {
			return err
		}
	}
	switch strings.ToLower(strings.TrimSpace(c.SynchronizeSchemaChanges)) {
	case "", "yes", "no", "force", "1", "0":
	default:
		return fmt.Errorf("finsql.synchronizeschemachanges must be \"yes\", \"no\", or \"force\", got %q", c.SynchronizeSchemaChanges)
	}
	if !c.NTAuthenticationEnabled() && strings.TrimSpace(c.Username) == "" {
		return fmt.Errorf("finsql.username is required when finsql.ntauthentication is false")
	}
	return nil
}

// MergeFinsql merges a partial JSON finsql configuration on top of base.
// Omitted JSON fields keep their base values; an explicit empty string or
// false value overrides the base because each field is decoded via a pointer.
func MergeFinsql(base FinsqlConfig, data []byte) (FinsqlConfig, error) {
	cfg := base
	if trimmed := bytes.TrimSpace(data); len(trimmed) > 0 && string(trimmed) != "null" {
		var raw struct {
			Path                        *string `json:"path"`
			ServerName                  *string `json:"servername"`
			Database                    *string `json:"database"`
			NTAuthentication            *bool   `json:"ntauthentication"`
			Username                    *string `json:"username"`
			NavServerName               *string `json:"navservername"`
			NavServerInstance           *string `json:"navserverinstance"`
			NavServerManagementPort     *int    `json:"navservermanagementport"`
			SynchronizeSchemaChanges    *string `json:"synchronizeschemachanges"`
			Encoding                    *string `json:"encoding"`
			DateFormat                  *string `json:"dateFormat"`
			CompileOnSave               *bool   `json:"compileOnSave"`
			TimeoutSeconds              *int    `json:"timeoutSeconds"`
			ClientPath                  *string `json:"clientPath"`
			NavServerClientServicesPort *int    `json:"navserverclientservicesport"`
			Company                     *string `json:"company"`
			TestLanguage                *int    `json:"testLanguage"`
			TestRunnerCodeunit          *int    `json:"testRunnerCodeunit"`
		}
		if err := json.Unmarshal(trimmed, &raw); err != nil {
			return FinsqlConfig{}, fmt.Errorf("parse finsql config: %w", err)
		}
		if raw.Path != nil {
			cfg.Path = *raw.Path
		}
		if raw.ServerName != nil {
			cfg.ServerName = *raw.ServerName
		}
		if raw.Database != nil {
			cfg.Database = *raw.Database
		}
		if raw.NTAuthentication != nil {
			cfg.NTAuthentication = boolPtr(*raw.NTAuthentication)
		}
		if raw.Username != nil {
			cfg.Username = *raw.Username
		}
		if raw.NavServerName != nil {
			cfg.NavServerName = *raw.NavServerName
		}
		if raw.NavServerInstance != nil {
			cfg.NavServerInstance = *raw.NavServerInstance
		}
		if raw.NavServerManagementPort != nil {
			cfg.NavServerManagementPort = *raw.NavServerManagementPort
		}
		if raw.SynchronizeSchemaChanges != nil {
			cfg.SynchronizeSchemaChanges = *raw.SynchronizeSchemaChanges
		}
		if raw.Encoding != nil {
			cfg.Encoding = *raw.Encoding
		}
		if raw.DateFormat != nil {
			cfg.DateFormat = *raw.DateFormat
		}
		if raw.CompileOnSave != nil {
			cfg.CompileOnSave = *raw.CompileOnSave
		}
		if raw.TimeoutSeconds != nil {
			cfg.TimeoutSeconds = *raw.TimeoutSeconds
		}
		if raw.ClientPath != nil {
			cfg.ClientPath = *raw.ClientPath
		}
		if raw.NavServerClientServicesPort != nil {
			cfg.NavServerClientServicesPort = *raw.NavServerClientServicesPort
		}
		if raw.Company != nil {
			cfg.Company = *raw.Company
		}
		if raw.TestLanguage != nil {
			cfg.TestLanguage = *raw.TestLanguage
		}
		if raw.TestRunnerCodeunit != nil {
			cfg.TestRunnerCodeunit = *raw.TestRunnerCodeunit
		}
	}
	if err := cfg.Validate(); err != nil {
		return FinsqlConfig{}, err
	}
	return cfg, nil
}

// ParseFinsql parses a standalone finsql JSON object on top of DefaultFinsql().
func ParseFinsql(data []byte) (FinsqlConfig, error) {
	return MergeFinsql(DefaultFinsql(), data)
}

// Merge applies a partial JSON override to the receiver.
func (c FinsqlConfig) MergeJSON(data []byte) (FinsqlConfig, error) {
	return MergeFinsql(c, data)
}
