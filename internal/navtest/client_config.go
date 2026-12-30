package navtest

import (
	"encoding/xml"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// ClientUserSettings holds the subset of Microsoft.Dynamics.Nav.Client
// ClientUserSettings.config values needed to build a dynamicsnav:// URL.
type ClientUserSettings struct {
	Server             string
	ServerInstance     string
	ClientServicesPort int
}

type clientUserSettingsXML struct {
	AppSettings struct {
		Adds []struct {
			Key   string `xml:"key,attr"`
			Value string `xml:"value,attr"`
		} `xml:"add"`
	} `xml:"appSettings"`
}

// ReadClientUserSettings parses a NAV ClientUserSettings.config file.
func ReadClientUserSettings(path string) (ClientUserSettings, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return ClientUserSettings{}, fmt.Errorf("navtest: read client user settings %q: %w", path, err)
	}
	var doc clientUserSettingsXML
	if err := xml.Unmarshal(data, &doc); err != nil {
		return ClientUserSettings{}, fmt.Errorf("navtest: parse client user settings %q: %w", path, err)
	}
	var settings ClientUserSettings
	for _, add := range doc.AppSettings.Adds {
		value := strings.TrimSpace(add.Value)
		switch {
		case strings.EqualFold(add.Key, "Server"):
			settings.Server = value
		case strings.EqualFold(add.Key, "ServerInstance"):
			settings.ServerInstance = value
		case strings.EqualFold(add.Key, "ClientServicesPort"):
			if value == "" {
				continue
			}
			port, err := strconv.Atoi(value)
			if err != nil {
				return ClientUserSettings{}, fmt.Errorf("navtest: parse ClientServicesPort %q in %q: %w", value, path, err)
			}
			settings.ClientServicesPort = port
		}
	}
	return settings, nil
}

// DefaultClientUserSettingsPath returns the default NAV 2017 client settings
// path on Windows and an empty string on other platforms.
func DefaultClientUserSettingsPath() string {
	if runtime.GOOS != "windows" {
		return ""
	}
	appData := strings.TrimSpace(os.Getenv("APPDATA"))
	if appData == "" {
		return ""
	}
	return filepath.Join(appData, "Microsoft", "Microsoft Dynamics NAV", "100", "ClientUserSettings.config")
}

// SanitizeNAVSQLCompanyName applies the standard NAV rule for company table
// name prefixes: characters not allowed in SQL identifiers are replaced by '_'.
// Cyrillic characters and spaces are preserved.
func SanitizeNAVSQLCompanyName(company string) string {
	var b strings.Builder
	b.Grow(len(company))
	for _, r := range company {
		switch r {
		case '.', '"', '\\', '/', '\'', '%', '[', ']':
			b.WriteByte('_')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// BuildClientURL builds the dynamicsnav:// URL that runs the runner codeunit.
func BuildClientURL(host string, port int, instance, company string, runnerCodeunit int) string {
	if strings.TrimSpace(host) == "" {
		host = "localhost"
	}
	if port <= 0 {
		port = 7046
	}
	return fmt.Sprintf("dynamicsnav://%s:%d/%s/%s/runcodeunit?codeunit=%d",
		host, port, instance, url.PathEscape(company), runnerCodeunit)
}

// BuildClientArgs builds the argument list for Microsoft.Dynamics.Nav.Client.exe.
func BuildClientArgs(clientURL string, language int) []string {
	if language <= 0 {
		language = 1033
	}
	return []string{"-consolemode", fmt.Sprintf("-language:%d", language), clientURL}
}
