package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path"
	"path/filepath"
	"strings"
	"unicode"
)

// DefaultNavSyncBaseRef is the git ref NAV Sync restores objects from when
// navSync.baseRef is not configured.
const DefaultNavSyncBaseRef = "master"

// DefaultNavSyncExportDir is the project-relative directory new exported
// objects are written to when navSync.exportDir is not configured.
const DefaultNavSyncExportDir = "."

// NavSyncConfig configures the optional NAV Sync integration (see
// docs/NAV_SYNC_PLAN.md). It only describes configuration; the sync
// operations themselves live outside this package.
type NavSyncConfig struct {
	// BaseRef is the git ref Restore reads base object versions from
	// (for example "master" or "origin/master"). Defaults to "master".
	BaseRef string `json:"baseRef"`
	// ExportDir is the directory, relative to the project root, where
	// newly exported objects are created. It must stay inside the
	// project: absolute and traversing ("..") values are rejected.
	// Defaults to "." (the project root).
	ExportDir string `json:"exportDir"`
	// DatabaseAlias is an optional shared identity that groups several
	// server aliases of the same NAV database under one common key.
	// Empty means no alias mapping is configured.
	DatabaseAlias string `json:"databaseAlias,omitempty"`
}

// DefaultNavSync returns the default NAV Sync configuration.
func DefaultNavSync() NavSyncConfig {
	return NavSyncConfig{
		BaseRef:   DefaultNavSyncBaseRef,
		ExportDir: DefaultNavSyncExportDir,
	}
}

// EffectiveBaseRef returns the configured base ref, or the default when the
// value is empty or invalid. It is independent of ExportDir and DatabaseAlias.
func (c NavSyncConfig) EffectiveBaseRef() string {
	if ref, err := normalizeNavSyncBaseRef(c.BaseRef); err == nil {
		return ref
	}
	return DefaultNavSyncBaseRef
}

// EffectiveExportDir returns the normalized project-relative export
// directory, or the default when the value is empty or invalid. It is
// independent of BaseRef and DatabaseAlias.
func (c NavSyncConfig) EffectiveExportDir() string {
	if dir, err := normalizeNavSyncExportDir(c.ExportDir); err == nil {
		return dir
	}
	return DefaultNavSyncExportDir
}

// windowsReservedNames are device names that Windows resolves to devices in
// every directory, with or without an extension.
var windowsReservedNames = map[string]bool{
	"CON": true, "PRN": true, "AUX": true, "NUL": true,
	"COM1": true, "COM2": true, "COM3": true, "COM4": true, "COM5": true,
	"COM6": true, "COM7": true, "COM8": true, "COM9": true,
	"LPT1": true, "LPT2": true, "LPT3": true, "LPT4": true, "LPT5": true,
	"LPT6": true, "LPT7": true, "LPT8": true, "LPT9": true,
}

// ValidNavSyncPathSegment reports whether one path element is safe to create
// or follow on every platform. It rejects ".git" (also as ".git." or ".git "
// which Windows resolves to .git), trailing dots and spaces, characters that
// Windows forbids in names, control characters and reserved device names.
// "." and ".." are not handled here; callers reject or clean them.
func ValidNavSyncPathSegment(part string) bool {
	if part == "" || strings.EqualFold(strings.TrimRight(part, ". "), ".git") {
		return false
	}
	if strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") {
		return false
	}
	for _, r := range part {
		if r < 0x20 || r == 0x7f || strings.ContainsRune(`*?"<>|:\`, r) {
			return false
		}
	}
	base := strings.ToUpper(part)
	if i := strings.IndexByte(base, '.'); i >= 0 {
		base = base[:i]
	}
	return !windowsReservedNames[strings.TrimRight(base, " ")]
}

// Validate checks the NAV Sync configuration. Empty BaseRef/ExportDir are
// valid and stand for their defaults; DatabaseAlias is optional.
func (c NavSyncConfig) Validate() error {
	_, err := c.normalized()
	return err
}

// normalized returns a copy with defaults applied, values trimmed and the
// export directory cleaned to slash-separated form, after validation.
func (c NavSyncConfig) normalized() (NavSyncConfig, error) {
	baseRef, err := normalizeNavSyncBaseRef(c.BaseRef)
	if err != nil {
		return NavSyncConfig{}, err
	}
	exportDir, err := normalizeNavSyncExportDir(c.ExportDir)
	if err != nil {
		return NavSyncConfig{}, err
	}
	alias, err := normalizeNavSyncDatabaseAlias(c.DatabaseAlias)
	if err != nil {
		return NavSyncConfig{}, err
	}
	return NavSyncConfig{
		BaseRef:       baseRef,
		ExportDir:     exportDir,
		DatabaseAlias: alias,
	}, nil
}

// normalizeNavSyncBaseRef validates a git ref using the git check-ref-format
// rules (plus a leading-dash ban, so the value can never be mistaken for a
// command-line option). An empty value yields the default ref.
func normalizeNavSyncBaseRef(v string) (string, error) {
	ref := strings.TrimSpace(v)
	if ref == "" {
		return DefaultNavSyncBaseRef, nil
	}
	fail := func(reason string) (string, error) {
		return "", fmt.Errorf("navSync.baseRef %q: %s", v, reason)
	}
	if len(ref) > 1024 {
		return fail("ref is too long")
	}
	if strings.HasPrefix(ref, "-") {
		return fail("ref must not start with \"-\"")
	}
	if ref == "@" {
		return fail("ref must not be \"@\"")
	}
	if strings.Contains(ref, "@{") {
		return fail("ref must not contain \"@{\"")
	}
	if strings.Contains(ref, "..") {
		return fail("ref must not contain \"..\"")
	}
	if strings.HasPrefix(ref, "/") || strings.HasSuffix(ref, "/") {
		return fail("ref must not start or end with \"/\"")
	}
	for _, r := range ref {
		if r < 0x20 || r == 0x7f || unicode.IsSpace(r) {
			return fail("ref must not contain whitespace or control characters")
		}
		switch r {
		case '~', '^', ':', '?', '*', '[', '\\':
			return fail(fmt.Sprintf("ref must not contain %q", r))
		}
	}
	for _, component := range strings.Split(ref, "/") {
		if component == "" {
			return fail("ref must not contain empty path components")
		}
		if strings.HasPrefix(component, ".") {
			return fail("ref components must not start with \".\"")
		}
		if strings.HasSuffix(component, ".") {
			return fail("ref components must not end with \".\"")
		}
		if strings.HasSuffix(strings.ToLower(component), ".lock") {
			return fail("ref components must not end with \".lock\"")
		}
	}
	return ref, nil
}

// normalizeNavSyncExportDir validates that the export directory is a
// relative path inside the project. Both '/' and '\\' separators are treated
// alike, so Windows forms ("C:\\...", "C:...", UNC "\\\\server\\share",
// rooted "\\dir") are rejected on every platform. Any ".." component is
// rejected as traversal. The result is cleaned and slash-separated; an empty
// value yields the default directory.
func normalizeNavSyncExportDir(v string) (string, error) {
	dir := strings.TrimSpace(v)
	if dir == "" {
		return DefaultNavSyncExportDir, nil
	}
	fail := func(reason string) (string, error) {
		return "", fmt.Errorf("navSync.exportDir %q: %s", v, reason)
	}
	for _, r := range dir {
		if r < 0x20 || r == 0x7f {
			return fail("path must not contain control characters")
		}
	}
	slash := strings.ReplaceAll(dir, "\\", "/")
	if strings.HasPrefix(slash, "/") {
		return fail("path must be relative, not absolute or rooted")
	}
	if len(slash) >= 2 && slash[1] == ':' && isASCIILetter(slash[0]) {
		return fail("path must be relative, not a Windows drive path")
	}
	if strings.Contains(slash, ":") {
		return fail("path must not contain \":\" (drive or alternate-stream syntax)")
	}
	if filepath.IsAbs(dir) || filepath.IsAbs(slash) || filepath.VolumeName(dir) != "" {
		return fail("path must be relative, not absolute")
	}
	for _, component := range strings.Split(slash, "/") {
		if component == ".." {
			return fail("path must not contain \"..\" traversal")
		}
	}
	cleaned := path.Clean(slash)
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") || path.IsAbs(cleaned) {
		return fail("path must stay inside the project")
	}
	if cleaned != "." {
		for _, component := range strings.Split(cleaned, "/") {
			if !ValidNavSyncPathSegment(component) {
				return fail("path contains a component that is not allowed (.git, trailing dot or space, reserved or illegal name)")
			}
		}
	}
	return cleaned, nil
}

func isASCIILetter(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// normalizeNavSyncDatabaseAlias validates the optional shared database
// identity. It is a single token of letters, digits and '-', '_' or '.'
// (starting and ending with a letter, digit or '_'); separators, whitespace
// and traversal fragments are rejected. An empty value stays empty.
func normalizeNavSyncDatabaseAlias(v string) (string, error) {
	alias := strings.TrimSpace(v)
	if alias == "" {
		return "", nil
	}
	fail := func(reason string) (string, error) {
		return "", fmt.Errorf("navSync.databaseAlias %q: %s", v, reason)
	}
	runes := []rune(alias)
	if len(runes) > 128 {
		return fail("alias is too long")
	}
	if strings.Contains(alias, "..") {
		return fail("alias must not contain \"..\"")
	}
	for i, r := range runes {
		isWord := unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_'
		isSep := r == '-' || r == '.'
		if !isWord && !isSep {
			return fail("alias may only contain letters, digits, '-', '_' and '.'")
		}
		if (i == 0 || i == len(runes)-1) && !isWord {
			return fail("alias must start and end with a letter, digit or '_'")
		}
	}
	return alias, nil
}

// MergeNavSync merges a partial JSON navSync configuration on top of base.
// Omitted fields keep their base values; explicit empty strings fall back to
// the defaults (BaseRef, ExportDir) or clear the value (DatabaseAlias). An
// empty or JSON null payload returns the normalized base. The result is
// validated and normalized (exportDir cleaned to slash separators).
func MergeNavSync(base NavSyncConfig, data []byte) (NavSyncConfig, error) {
	cfg := base
	if trimmed := bytes.TrimSpace(data); len(trimmed) > 0 && string(trimmed) != "null" {
		var raw struct {
			BaseRef       *string `json:"baseRef"`
			ExportDir     *string `json:"exportDir"`
			DatabaseAlias *string `json:"databaseAlias"`
		}
		if err := json.Unmarshal(trimmed, &raw); err != nil {
			return NavSyncConfig{}, fmt.Errorf("parse navSync config: %w", err)
		}
		if raw.BaseRef != nil {
			cfg.BaseRef = *raw.BaseRef
		}
		if raw.ExportDir != nil {
			cfg.ExportDir = *raw.ExportDir
		}
		if raw.DatabaseAlias != nil {
			cfg.DatabaseAlias = *raw.DatabaseAlias
		}
	}
	normalized, err := cfg.normalized()
	if err != nil {
		return NavSyncConfig{}, err
	}
	return normalized, nil
}

// ParseNavSync parses a standalone navSync JSON object on top of
// DefaultNavSync().
func ParseNavSync(data []byte) (NavSyncConfig, error) {
	return MergeNavSync(DefaultNavSync(), data)
}

// MergeJSON merges a partial JSON override on top of the receiver.
func (c NavSyncConfig) MergeJSON(data []byte) (NavSyncConfig, error) {
	return MergeNavSync(c, data)
}
