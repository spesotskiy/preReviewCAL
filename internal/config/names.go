package config

import (
	"os"
	"path/filepath"
	"strings"
)

const (
	// ProjectFileName is the primary project configuration file name.
	ProjectFileName = ".ripside.json"
	// LegacyProjectFileName is the deprecated project configuration file name
	// kept as a fallback during the PreReviewCAL -> ripSide transition.
	LegacyProjectFileName = ".prereviewcal.json"

	// LocalFileName is the primary developer-local configuration file name.
	LocalFileName = ".ripside.local.json"
	// LegacyLocalFileName is the deprecated developer-local configuration file
	// name kept as a fallback during the PreReviewCAL -> ripSide transition.
	LegacyLocalFileName = ".prereviewcal.local.json"

	// RuntimeDirName is the primary hidden runtime/cache directory inside a repo.
	RuntimeDirName = ".ripside"
	// LegacyRuntimeDirName is the deprecated hidden runtime/cache directory name.
	LegacyRuntimeDirName = ".prereviewcal"
)

// FindProjectConfigInDir looks for ProjectFileName in dir, falling back to
// LegacyProjectFileName when the primary file does not exist.
func FindProjectConfigInDir(dir string) (string, bool) {
	primary := filepath.Join(dir, ProjectFileName)
	if info, err := os.Stat(primary); err == nil && !info.IsDir() {
		return primary, true
	}
	legacy := filepath.Join(dir, LegacyProjectFileName)
	if info, err := os.Stat(legacy); err == nil && !info.IsDir() {
		return legacy, true
	}
	return "", false
}

// IsProjectConfigFile reports whether filename has the base name of either the
// current or legacy project configuration file (case-insensitive).
func IsProjectConfigFile(filename string) bool {
	base := filepath.Base(filename)
	return strings.EqualFold(base, ProjectFileName) || strings.EqualFold(base, LegacyProjectFileName)
}

// IsLocalConfigFile reports whether filename has the base name of either the
// current or legacy local configuration file (case-insensitive).
func IsLocalConfigFile(filename string) bool {
	base := filepath.Base(filename)
	return strings.EqualFold(base, LocalFileName) || strings.EqualFold(base, LegacyLocalFileName)
}

// IsConfigFile reports whether filename is any supported project or local
// configuration file (current or legacy).
func IsConfigFile(filename string) bool {
	return IsProjectConfigFile(filename) || IsLocalConfigFile(filename)
}

// LookupEnv reads primary first; if unset or blank, it falls back to legacy.
func LookupEnv(primary, legacy string) (string, bool) {
	if v := strings.TrimSpace(os.Getenv(primary)); v != "" {
		return v, true
	}
	if legacy != "" {
		if v := strings.TrimSpace(os.Getenv(legacy)); v != "" {
			return v, true
		}
	}
	return "", false
}

// Getenv returns the trimmed value of primary, falling back to legacy when
// primary is unset or blank.
func Getenv(primary, legacy string) string {
	v, _ := LookupEnv(primary, legacy)
	return v
}
