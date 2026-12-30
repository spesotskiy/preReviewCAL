package navtest

import (
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestSanitizeNAVSQLCompanyName(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"CRONUS Россия ЗАО", "CRONUS Россия ЗАО"},
		{"CRONUS Int. Ltd.", "CRONUS Int_ Ltd_"},
		{`A[B]/C%D'E"F\G`, "A_B__C_D_E_F_G"},
		{"CRONUS", "CRONUS"},
		{"", ""},
	}
	for _, tc := range cases {
		if got := SanitizeNAVSQLCompanyName(tc.in); got != tc.want {
			t.Fatalf("SanitizeNAVSQLCompanyName(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestBuildClientURL(t *testing.T) {
	company := "CRONUS Россия ЗАО"
	got := BuildClientURL("navhost", 7046, "DynamicsNAV100", company, 130402)
	want := "dynamicsnav://navhost:7046/DynamicsNAV100/" + url.PathEscape(company) + "/runcodeunit?codeunit=130402"
	if got != want {
		t.Fatalf("BuildClientURL = %q, want %q", got, want)
	}
	if strings.Contains(got, "Россия") {
		t.Fatalf("cyrillic company must be percent-encoded: %q", got)
	}
	if !strings.Contains(got, "%D0%A0") {
		t.Fatalf("expected percent-encoded cyrillic bytes in %q", got)
	}

	gotDefault := BuildClientURL("", 0, "Instance", "My Company", 130402)
	wantDefault := "dynamicsnav://localhost:7046/Instance/My%20Company/runcodeunit?codeunit=130402"
	if gotDefault != wantDefault {
		t.Fatalf("BuildClientURL defaults = %q, want %q", gotDefault, wantDefault)
	}
}

func TestBuildClientArgs(t *testing.T) {
	got := BuildClientArgs("dynamicsnav://host:7046/inst/comp/runcodeunit?codeunit=130402", 0)
	want := []string{"-consolemode", "-language:1033", "dynamicsnav://host:7046/inst/comp/runcodeunit?codeunit=130402"}
	if len(got) != len(want) {
		t.Fatalf("BuildClientArgs len = %d, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("BuildClientArgs[%d] = %q, want %q", i, got[i], want[i])
		}
	}

	gotCustom := BuildClientArgs("u", 1049)
	if gotCustom[1] != "-language:1049" {
		t.Fatalf("BuildClientArgs custom language = %q", gotCustom[1])
	}
}

func TestReadClientUserSettings(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "ClientUserSettings.config")
	content := `<?xml version="1.0" encoding="utf-8"?>
<configuration>
  <appSettings>
    <add key="Server" value="navhost.local" />
    <add key="ServerInstance" value="DynamicsNAV100" />
    <add key="ClientServicesPort" value="7046" />
    <add key="SomethingElse" value="ignored" />
  </appSettings>
</configuration>`
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write settings: %v", err)
	}
	settings, err := ReadClientUserSettings(path)
	if err != nil {
		t.Fatalf("ReadClientUserSettings: %v", err)
	}
	if settings.Server != "navhost.local" || settings.ServerInstance != "DynamicsNAV100" || settings.ClientServicesPort != 7046 {
		t.Fatalf("unexpected settings: %+v", settings)
	}

	if _, err := ReadClientUserSettings(filepath.Join(dir, "missing.config")); err == nil {
		t.Fatal("missing settings file must return an error")
	}

	broken := filepath.Join(dir, "broken.config")
	if err := os.WriteFile(broken, []byte(`<configuration><appSettings>`), 0o644); err != nil {
		t.Fatalf("write broken settings: %v", err)
	}
	if _, err := ReadClientUserSettings(broken); err == nil {
		t.Fatal("malformed XML must return an error")
	}

	badPort := filepath.Join(dir, "badport.config")
	if err := os.WriteFile(badPort, []byte(`<configuration><appSettings><add key="ClientServicesPort" value="abc"/></appSettings></configuration>`), 0o644); err != nil {
		t.Fatalf("write bad port settings: %v", err)
	}
	if _, err := ReadClientUserSettings(badPort); err == nil {
		t.Fatal("invalid ClientServicesPort must return an error")
	}
}

func TestDefaultClientUserSettingsPath(t *testing.T) {
	if runtime.GOOS != "windows" {
		if got := DefaultClientUserSettingsPath(); got != "" {
			t.Fatalf("DefaultClientUserSettingsPath on non-Windows = %q, want empty", got)
		}
		return
	}
	appData := t.TempDir()
	t.Setenv("APPDATA", appData)
	want := filepath.Join(appData, "Microsoft", "Microsoft Dynamics NAV", "100", "ClientUserSettings.config")
	if got := DefaultClientUserSettingsPath(); got != want {
		t.Fatalf("DefaultClientUserSettingsPath = %q, want %q", got, want)
	}
}
