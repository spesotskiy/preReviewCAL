package config

import (
	"strings"
	"testing"
	"time"
)

func TestDefaultFinsql(t *testing.T) {
	cfg := DefaultFinsql()
	if !cfg.NTAuthenticationEnabled() {
		t.Fatalf("default ntauthentication must be true")
	}
	if cfg.EffectiveEncoding() != "cp866" {
		t.Fatalf("default encoding = %q, want cp866", cfg.EffectiveEncoding())
	}
	if cfg.EffectiveSynchronizeSchemaChanges() != "yes" {
		t.Fatalf("default synchronizeschemachanges = %q, want yes", cfg.EffectiveSynchronizeSchemaChanges())
	}
	if cfg.TimeoutSeconds != 300 || cfg.EffectiveTimeout() != 300*time.Second {
		t.Fatalf("default timeout = %d (%s), want 300s", cfg.TimeoutSeconds, cfg.EffectiveTimeout())
	}
	if cfg.CompileOnSave {
		t.Fatalf("default compileOnSave must be false")
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("default config must validate: %v", err)
	}
	if got := cfg.EffectiveDateFormat("rus"); got != "dd.MM.yy" {
		t.Fatalf("EffectiveDateFormat(rus) = %q, want dd.MM.yy", got)
	}
	if got := cfg.EffectiveDateFormat("enu"); got != "MM/dd/yy" {
		t.Fatalf("EffectiveDateFormat(enu) = %q, want MM/dd/yy", got)
	}
	if got := cfg.EffectiveDateFormat(""); got != "dd.MM.yy" {
		t.Fatalf("EffectiveDateFormat(\"\") = %q, want dd.MM.yy", got)
	}
	if cfg.EffectivePasswordEnv() != FinsqlPasswordEnv {
		t.Fatalf("EffectivePasswordEnv = %q, want %q", cfg.EffectivePasswordEnv(), FinsqlPasswordEnv)
	}
}

func TestDateFormatToGoLayout(t *testing.T) {
	cases := []struct {
		format string
		layout string
		date   time.Time
		want   string
	}{
		{"dd.MM.yy", "02.01.06", time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC), "19.12.26"},
		{"MM/dd/yy", "01/02/06", time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC), "12/19/26"},
		{"dd.MM.yyyy", "02.01.2006", time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC), "05.01.2026"},
		{"d.M.yy", "2.1.06", time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC), "5.1.26"},
		{"dd-MM-yyyy", "02-01-2006", time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC), "19-12-2026"},
		{"yyyy-MM-dd", "2006-01-02", time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC), "2026-12-19"},
	}
	for _, tc := range cases {
		layout, err := DateFormatToGoLayout(tc.format)
		if err != nil {
			t.Fatalf("DateFormatToGoLayout(%q): %v", tc.format, err)
		}
		if layout != tc.layout {
			t.Fatalf("DateFormatToGoLayout(%q) = %q, want %q", tc.format, layout, tc.layout)
		}
		if got := tc.date.Format(layout); got != tc.want {
			t.Fatalf("Format(%q) = %q, want %q", tc.format, got, tc.want)
		}
	}

	invalid := []string{"", "dd.MM", "dd.mm.yy", "dd.MMM.yy", "dd.MM.y", "dd.MM.yyy"}
	for _, f := range invalid {
		if _, err := DateFormatToGoLayout(f); err == nil {
			t.Fatalf("DateFormatToGoLayout(%q) must fail", f)
		}
	}
}

func TestParseFinsqlMergePartial(t *testing.T) {
	cfg, err := ParseFinsql([]byte(`{
		"path": "C:\\NAV\\finsql.exe",
		"servername": ".\\NAVDEMO",
		"database": "Demo Database NAV (10-0)",
		"ntauthentication": false,
		"username": "dbadmin",
		"navservername": "NAVSERVER",
		"navserverinstance": "DynamicsNAV100",
		"navservermanagementport": 7045,
		"synchronizeschemachanges": "force",
		"encoding": "cp1251",
		"dateFormat": "dd.MM.yyyy",
		"compileOnSave": true,
		"timeoutSeconds": 45
	}`))
	if err != nil {
		t.Fatalf("ParseFinsql failed: %v", err)
	}
	if cfg.Path != `C:\NAV\finsql.exe` || cfg.ServerName != `.\NAVDEMO` || cfg.Database != "Demo Database NAV (10-0)" {
		t.Fatalf("unexpected connection fields: %+v", cfg)
	}
	if cfg.NTAuthenticationEnabled() {
		t.Fatalf("explicit ntauthentication=false must override default")
	}
	if cfg.Username != "dbadmin" {
		t.Fatalf("username = %q", cfg.Username)
	}
	if cfg.NavServerName != "NAVSERVER" || cfg.NavServerInstance != "DynamicsNAV100" || cfg.NavServerManagementPort != 7045 {
		t.Fatalf("unexpected nav server fields: %+v", cfg)
	}
	if cfg.EffectiveSynchronizeSchemaChanges() != "force" {
		t.Fatalf("sync = %q, want force", cfg.EffectiveSynchronizeSchemaChanges())
	}
	if cfg.EffectiveEncoding() != "cp1251" {
		t.Fatalf("encoding = %q, want cp1251", cfg.EffectiveEncoding())
	}
	if cfg.EffectiveDateFormat("enu") != "dd.MM.yyyy" {
		t.Fatalf("dateFormat override must win: %q", cfg.EffectiveDateFormat("enu"))
	}
	if !cfg.CompileOnSave || cfg.TimeoutSeconds != 45 || cfg.EffectiveTimeout() != 45*time.Second {
		t.Fatalf("unexpected flags/timeout: %+v", cfg)
	}
}

func TestMergeFinsqlPreservesDefaults(t *testing.T) {
	base := DefaultFinsql()
	base.Path = "/opt/nav/finsql"
	base.Database = "Demo"
	cfg, err := MergeFinsql(base, []byte(`{"dateFormat":"MM/dd/yyyy","ntauthentication":true}`))
	if err != nil {
		t.Fatalf("MergeFinsql failed: %v", err)
	}
	if cfg.Path != "/opt/nav/finsql" || cfg.Database != "Demo" {
		t.Fatalf("omitted fields must preserve base: %+v", cfg)
	}
	if cfg.EffectiveDateFormat("rus") != "MM/dd/yyyy" {
		t.Fatalf("explicit dateFormat override = %q", cfg.EffectiveDateFormat("rus"))
	}
	if cfg.EffectiveEncoding() != "cp866" {
		t.Fatalf("default encoding must be preserved, got %q", cfg.EffectiveEncoding())
	}
	if cfg.TimeoutSeconds != 300 {
		t.Fatalf("default timeout must be preserved, got %d", cfg.TimeoutSeconds)
	}
}

func TestFinsqlConfigValidation(t *testing.T) {
	cases := []struct {
		name    string
		json    string
		wantErr string
	}{
		{"bad encoding", `{"encoding":"latin1"}`, "unsupported encoding"},
		{"negative timeout", `{"timeoutSeconds":-1}`, "timeoutSeconds"},
		{"bad date format", `{"dateFormat":"dd.mm.yy"}`, "dateFormat"},
		{"bad sync", `{"synchronizeschemachanges":"maybe"}`, "synchronizeschemachanges"},
		{"negative port", `{"navservermanagementport":-1}`, "navservermanagementport"},
		{"port too large", `{"navservermanagementport":70000}`, "navservermanagementport"},
		{"sql auth without username", `{"ntauthentication":false}`, "username"},
	}
	for _, tc := range cases {
		_, err := ParseFinsql([]byte(tc.json))
		if err == nil {
			t.Fatalf("%s: ParseFinsql must fail", tc.name)
		}
		if !strings.Contains(err.Error(), tc.wantErr) {
			t.Fatalf("%s: error %q does not contain %q", tc.name, err.Error(), tc.wantErr)
		}
	}

	// SQL auth with username validates even without password in config.
	cfg, err := ParseFinsql([]byte(`{"ntauthentication":false,"username":"dbadmin"}`))
	if err != nil {
		t.Fatalf("valid SQL auth config failed: %v", err)
	}
	t.Setenv(FinsqlPasswordEnv, "secret")
	if cfg.PasswordFromEnv() != "secret" {
		t.Fatalf("PasswordFromEnv = %q, want secret", cfg.PasswordFromEnv())
	}
	if strings.Contains(cfg.PasswordFromEnv(), "ntauthentication") {
		t.Fatalf("unexpected password value")
	}
}
