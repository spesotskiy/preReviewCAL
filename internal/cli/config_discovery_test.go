package cli

import (
	"os"
	"path/filepath"
	"testing"

	"ripside/internal/config"
)

func TestCLIConfigAutoDiscovery(t *testing.T) {
	cases := []struct {
		name      string
		primary   string
		legacy    string
		wantFile  string
		wantLang  string
		wantLabel string
	}{
		{
			name:      "finds primary",
			primary:   `{"language":"enu"}`,
			wantFile:  config.ProjectFileName,
			wantLang:  config.LanguageENU,
			wantLabel: "primary only",
		},
		{
			name:      "falls back to legacy",
			legacy:    `{"language":"rus"}`,
			wantFile:  config.LegacyProjectFileName,
			wantLang:  config.LanguageRUS,
			wantLabel: "legacy only",
		},
		{
			name:      "prefers primary over legacy",
			primary:   `{"language":"enu"}`,
			legacy:    `{"language":"rus"}`,
			wantFile:  config.ProjectFileName,
			wantLang:  config.LanguageENU,
			wantLabel: "both present",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			if tc.primary != "" {
				writeFile(t, filepath.Join(root, config.ProjectFileName), tc.primary)
			}
			if tc.legacy != "" {
				writeFile(t, filepath.Join(root, config.LegacyProjectFileName), tc.legacy)
			}
			nested := filepath.Join(root, "nested", "project")
			if err := os.MkdirAll(nested, 0o755); err != nil {
				t.Fatal(err)
			}
			wantPath := filepath.Join(root, tc.wantFile)

			if got := projectConfigPath(nested); got != wantPath {
				t.Fatalf("projectConfigPath(%q) = %q, want %q", nested, got, wantPath)
			}
			if got := discoverConfigFile(nested); got != wantPath {
				t.Fatalf("discoverConfigFile(%q) = %q, want %q", nested, got, wantPath)
			}

			cfg, configDir, configFile, err := loadConfigFile("", nested)
			if err != nil {
				t.Fatalf("loadConfigFile: %v", err)
			}
			if configFile != wantPath || configDir != root || cfg.Language != tc.wantLang {
				t.Fatalf("loadConfigFile = file=%q dir=%q lang=%q, want file=%q dir=%q lang=%q",
					configFile, configDir, cfg.Language, wantPath, root, tc.wantLang)
			}

			loaded, dir, err := loadConfig("", nested)
			if err != nil {
				t.Fatalf("loadConfig: %v", err)
			}
			if loaded.Language != tc.wantLang || dir != root {
				t.Fatalf("loadConfig = lang=%q dir=%q, want lang=%q dir=%q", loaded.Language, dir, tc.wantLang, root)
			}

			navCfg, err := loadNavConfig(nested, "")
			if err != nil {
				t.Fatalf("loadNavConfig: %v", err)
			}
			if navCfg.Language != tc.wantLang {
				t.Fatalf("loadNavConfig language = %q, want %q", navCfg.Language, tc.wantLang)
			}

			rootCfg, _, baseDir, err := loadFinsqlCLIConfig("", nested)
			if err != nil {
				t.Fatalf("loadFinsqlCLIConfig: %v", err)
			}
			if rootCfg.Language != tc.wantLang || baseDir != root {
				t.Fatalf("loadFinsqlCLIConfig = lang=%q baseDir=%q, want lang=%q baseDir=%q",
					rootCfg.Language, baseDir, tc.wantLang, root)
			}
		})
	}
}

func TestCLIConfigAutoDiscoveryEmptyDirectory(t *testing.T) {
	root := t.TempDir()
	nested := filepath.Join(root, "nested")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := projectConfigPath(nested); got != "" {
		t.Fatalf("projectConfigPath in empty tree = %q, want empty", got)
	}
	if got := discoverConfigFile(nested); got != "" {
		t.Fatalf("discoverConfigFile in empty tree = %q, want empty", got)
	}

	// Make the working directory empty as well so the CWD fallback cannot find
	// the repository configuration.
	t.Chdir(root)
	cfg, dir, file, err := loadConfigFile("", nested)
	if err != nil {
		t.Fatalf("loadConfigFile: %v", err)
	}
	if cfg == nil || cfg.Language != config.DefaultLanguage || dir != "" || file != "" {
		t.Fatalf("loadConfigFile empty = cfg=%+v dir=%q file=%q, want defaults with no file", cfg, dir, file)
	}
	navCfg, err := loadNavConfig(nested, "")
	if err != nil {
		t.Fatalf("loadNavConfig: %v", err)
	}
	if navCfg.Language != config.DefaultLanguage {
		t.Fatalf("loadNavConfig empty language = %q, want %q", navCfg.Language, config.DefaultLanguage)
	}
	rootCfg, _, _, err := loadFinsqlCLIConfig("", nested)
	if err != nil {
		t.Fatalf("loadFinsqlCLIConfig: %v", err)
	}
	if rootCfg.Language != config.DefaultLanguage {
		t.Fatalf("loadFinsqlCLIConfig empty language = %q, want %q", rootCfg.Language, config.DefaultLanguage)
	}
}
