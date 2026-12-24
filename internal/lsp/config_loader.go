package lsp

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"prereviewcal/internal/config"
)

// pathWithinDir reports whether target is base itself or lies inside it.
// Both paths are made absolute and cleaned; comparison is case-insensitive on
// Windows so sibling folders such as STR and STR2 never match each other.
func pathWithinDir(base, target string) bool {
	if base == "" || target == "" {
		return false
	}
	b, err := filepath.Abs(base)
	if err != nil {
		return false
	}
	t, err := filepath.Abs(target)
	if err != nil {
		return false
	}
	b = filepath.Clean(b)
	t = filepath.Clean(t)
	if runtime.GOOS == "windows" {
		b = strings.ToLower(b)
		t = strings.ToLower(t)
	}
	rel, err := filepath.Rel(b, t)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

// normalizedPathKey returns a map key for a workspace path. It is cleaned and
// case-folded on Windows so duplicate folders collapse regardless of casing.
func normalizedPathKey(p string) string {
	if p == "" {
		return ""
	}
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	p = filepath.Clean(p)
	if runtime.GOOS == "windows" {
		p = strings.ToLower(p)
	}
	return p
}

// LoadedConfig is the configuration resolved for a document, together with
// the LSP-specific section and the directory of the config file.
type LoadedConfig struct {
	Config    *config.Config
	ConfigDir string
	LSP       config.LSPConfig
}

// ConfigLoader loads the PreReviewCAL configuration for a document. workspaceRoot
// is the directory advertised by the client in initialize (may be empty);
// docPath is the filesystem path of the document being analyzed.
type ConfigLoader func(workspaceRoot, docPath string) (LoadedConfig, error)

// LoadConfigFile is the default ConfigLoader. It searches for
// .prereviewcal.json upward from workspaceRoot first and then upward from the
// document's directory. Relative symbolsDir is resolved against the config
// directory, matching the CLI.
func LoadConfigFile(workspaceRoot, docPath string) (LoadedConfig, error) {
	configPath := findConfigFile(workspaceRoot, docPath)
	if configPath == "" {
		return LoadedConfig{Config: config.Default(), LSP: config.DefaultLSP()}, nil
	}
	data, err := os.ReadFile(configPath)
	if err != nil {
		return LoadedConfig{}, err
	}
	cfg, err := config.Parse(data)
	if err != nil {
		return LoadedConfig{}, err
	}
	dir := filepath.Dir(configPath)
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	resolveSymbolsDir(cfg, dir)
	return LoadedConfig{Config: cfg, ConfigDir: dir, LSP: cfg.LSP}, nil
}

func findConfigFile(workspaceRoot, docPath string) string {
	workspaceRoot = filePathFromURI(workspaceRoot)
	docPath = filePathFromURI(docPath)
	// When the document lives inside the workspace root, a nested project's
	// own .prereviewcal.json must win over a config at the workspace root.
	if workspaceRoot != "" && docPath != "" && pathWithinDir(workspaceRoot, docPath) {
		if p := findConfigUpward(docPath, true); p != "" {
			return p
		}
		if p := findConfigUpward(workspaceRoot, false); p != "" {
			return p
		}
		return ""
	}
	if workspaceRoot != "" {
		if p := findConfigUpward(workspaceRoot, false); p != "" {
			return p
		}
	}
	if docPath != "" {
		if p := findConfigUpward(docPath, true); p != "" {
			return p
		}
	}
	return ""
}

// filePathFromURI accepts either a filesystem path or a file:// URI.
func filePathFromURI(p string) string {
	if len(p) >= 5 && strings.EqualFold(p[:5], "file:") {
		if decoded, ok := FileURIToPath(p); ok {
			return decoded
		}
	}
	return p
}

func findConfigUpward(start string, isDocument bool) string {
	dir := start
	if info, err := os.Stat(start); err == nil {
		if info.IsDir() {
			dir = start
		} else if isDocument || !info.IsDir() {
			dir = filepath.Dir(start)
		}
	} else if isDocument {
		dir = filepath.Dir(start)
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return ""
	}
	for {
		candidate := filepath.Join(abs, ".prereviewcal.json")
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate
		}
		parent := filepath.Dir(abs)
		if parent == abs {
			return ""
		}
		abs = parent
	}
}

func resolveSymbolsDir(cfg *config.Config, baseDir string) {
	if cfg == nil || cfg.SymbolsDir == "" || filepath.IsAbs(cfg.SymbolsDir) {
		return
	}
	if abs, err := filepath.Abs(filepath.Join(baseDir, cfg.SymbolsDir)); err == nil {
		cfg.SymbolsDir = abs
	}
}

// MatchPathForFile maps a document path to the path used for per-file rule
// exclusions. When the config was loaded from a file, paths inside the config
// directory are made relative to it (so patterns like "(?i)(^|/)TEST/" work);
// paths outside fall back to a cleaned slash path. It mirrors the CLI logic.
func MatchPathForFile(filePath, configDir string) string {
	if filePath == "" {
		return ""
	}
	if configDir != "" {
		if abs, err := filepath.Abs(filePath); err == nil {
			if rel, ok := relWithin(configDir, abs); ok {
				return rel
			}
			// Retry after resolving symlinks and Windows 8.3 short paths.
			if canonBase, err := filepath.EvalSymlinks(configDir); err == nil {
				if canonTarget, err := filepath.EvalSymlinks(abs); err == nil {
					if rel, ok := relWithin(canonBase, canonTarget); ok {
						return rel
					}
				}
			}
		}
	}
	return filepath.ToSlash(filepath.Clean(filePath))
}

func relWithin(base, target string) (string, bool) {
	rel, err := filepath.Rel(base, target)
	if err != nil || rel == "" || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return filepath.ToSlash(rel), true
}
