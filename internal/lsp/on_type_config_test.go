package lsp

import (
	"errors"
	"io"
	"path/filepath"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/workspace"
)

// countingOnTypeConfigLoader counts how many times the server loads the
// configuration and returns a settable result, simulating a settings change
// between requests.
type countingOnTypeConfigLoader struct {
	calls  int
	loaded LoadedConfig
	err    error
}

func (l *countingOnTypeConfigLoader) load(_, _ string) (LoadedConfig, error) {
	l.calls++
	if l.err != nil {
		return LoadedConfig{}, l.err
	}
	return l.loaded, nil
}

// newOnTypeConfigServer returns a server with one open document whose
// configuration is served by loader. The document directory is the workspace
// root and the loader's config directory, as the file-based loader reports.
func newOnTypeConfigServer(t *testing.T, uri, text string, loader *countingOnTypeConfigLoader) *Server {
	t.Helper()
	path, ok := FileURIToPath(uri)
	if !ok || path == "" {
		t.Fatalf("FileURIToPath(%q) = %q, %v, want a file path", uri, path, ok)
	}
	s := NewServer(io.Discard, nil)
	s.encoding = PositionEncodingUTF16
	s.SetConfigLoader(loader.load)
	s.SetWorkspaceRoot(filepath.Dir(path))
	s.Documents().Open(uri, "cal", 1, text)
	if loader.calls != 0 {
		t.Fatalf("server setup loaded the configuration %d times, want 0", loader.calls)
	}
	return s
}

func onTypeConfigLoaderFor(t *testing.T, uri string, cfg *config.Config, lsp config.LSPConfig) *countingOnTypeConfigLoader {
	t.Helper()
	path, ok := FileURIToPath(uri)
	if !ok || path == "" {
		t.Fatalf("FileURIToPath(%q) = %q, %v, want a file path", uri, path, ok)
	}
	return &countingOnTypeConfigLoader{
		loaded: LoadedConfig{Config: cfg, ConfigDir: filepath.Dir(path), LSP: lsp},
	}
}

func assertOnTypeConfigCalls(t *testing.T, loader *countingOnTypeConfigLoader, want int) {
	t.Helper()
	if loader.calls != want {
		t.Fatalf("config loader calls = %d, want exactly %d", loader.calls, want)
	}
}

func TestOnTypeFormattingLoadsConfigOncePerRequest(t *testing.T) {
	cases := []struct {
		name     string
		line     string
		needle   string
		ch       string
		want     []FormattingTextEdit
		wantLine string
	}{
		{
			name:     "keyword edit",
			line:     "      if ",
			needle:   "      if ",
			ch:       " ",
			want:     []FormattingTextEdit{onTypeEdit(onTypeBodyLine, 6, 8, "IF")},
			wantLine: "      IF ",
		},
		{
			name:     "already formatted keyword",
			line:     "      IF ",
			needle:   "      IF ",
			ch:       " ",
			want:     []FormattingTextEdit{},
			wantLine: "      IF ",
		},
		{
			name:     "trigger inside string literal",
			line:     "      Msg := 'if ';",
			needle:   "      Msg := 'if ",
			ch:       " ",
			want:     []FormattingTextEdit{},
			wantLine: "      Msg := 'if ';",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			uri := PathToFileURI(filepath.Join(t.TempDir(), "c50600 - OnType.txt"))
			text := onTypeDoc(onTypeBody(tc.line), "\n")
			loader := onTypeConfigLoaderFor(t, uri, config.Default(), config.DefaultLSP())
			s := newOnTypeConfigServer(t, uri, text, loader)
			pos := onTypeCursor(t, text, tc.needle, PositionEncodingUTF16)
			wantText := onTypeDoc(onTypeBody(tc.wantLine), "\n")
			onTypeCheck(t, s, uri, text, PositionEncodingUTF16, pos, tc.ch, tc.want, wantText)
			assertOnTypeConfigCalls(t, loader, 1)
		})
	}
}

func TestOnTypeFormattingReloadsConfigBetweenRequests(t *testing.T) {
	dir := t.TempDir()
	uri := PathToFileURI(filepath.Join(dir, "c50600 - OnType.txt"))
	text := onTypeDoc(onTypeBody("      if "), "\n")
	loader := onTypeConfigLoaderFor(t, uri, config.Default(), config.DefaultLSP())
	s := newOnTypeConfigServer(t, uri, text, loader)
	pos := onTypeCursor(t, text, "      if ", PositionEncodingUTF16)
	wantEdits := []FormattingTextEdit{onTypeEdit(onTypeBodyLine, 6, 8, "IF")}
	wantText := onTypeDoc(onTypeBody("      IF "), "\n")

	onTypeCheck(t, s, uri, text, PositionEncodingUTF16, pos, " ", wantEdits, wantText)
	assertOnTypeConfigCalls(t, loader, 1)

	disabled := config.Default()
	disabled.SetRuleEnabled(config.RuleKeywordCasing, false)
	loader.loaded = LoadedConfig{Config: disabled, ConfigDir: dir, LSP: config.DefaultLSP()}
	onTypeCheck(t, s, uri, text, PositionEncodingUTF16, pos, " ", []FormattingTextEdit{}, text)
	assertOnTypeConfigCalls(t, loader, 2)

	loader.loaded = LoadedConfig{Config: config.Default(), ConfigDir: dir, LSP: config.DefaultLSP()}
	onTypeCheck(t, s, uri, text, PositionEncodingUTF16, pos, " ", wantEdits, wantText)
	assertOnTypeConfigCalls(t, loader, 3)
}

func TestOnTypeFormattingDisabledLoadsConfigOnce(t *testing.T) {
	uri := PathToFileURI(filepath.Join(t.TempDir(), "c50600 - OnType.txt"))
	text := onTypeDoc(onTypeBody("      if "), "\n")
	off := false
	lsp := config.DefaultLSP()
	lsp.FormatOnType = &off
	loader := onTypeConfigLoaderFor(t, uri, config.Default(), lsp)
	s := newOnTypeConfigServer(t, uri, text, loader)
	pos := onTypeCursor(t, text, "      if ", PositionEncodingUTF16)
	onTypeCheck(t, s, uri, text, PositionEncodingUTF16, pos, " ", []FormattingTextEdit{}, text)
	assertOnTypeConfigCalls(t, loader, 1)
}

func TestOnTypeFormattingConfigErrorLoadsConfigOnce(t *testing.T) {
	uri := PathToFileURI(filepath.Join(t.TempDir(), "c50600 - OnType.txt"))
	text := onTypeDoc(onTypeBody("      if "), "\n")
	loader := onTypeConfigLoaderFor(t, uri, config.Default(), config.DefaultLSP())
	loader.err = errors.New("config boom")
	s := newOnTypeConfigServer(t, uri, text, loader)
	pos := onTypeCursor(t, text, "      if ", PositionEncodingUTF16)
	want := []FormattingTextEdit{onTypeEdit(onTypeBodyLine, 6, 8, "IF")}
	wantText := onTypeDoc(onTypeBody("      IF "), "\n")
	onTypeCheck(t, s, uri, text, PositionEncodingUTF16, pos, " ", want, wantText)
	assertOnTypeConfigCalls(t, loader, 1)
}

func TestOnTypeFormattingExplicitStoreLoadsConfigOnce(t *testing.T) {
	uri := PathToFileURI(filepath.Join(t.TempDir(), "c50600 - OnType.txt"))
	text := onTypeDoc(onTypeBody("      if "), "\n")
	loader := onTypeConfigLoaderFor(t, uri, config.Default(), config.DefaultLSP())
	s := newOnTypeConfigServer(t, uri, text, loader)
	store := workspace.NewStore(config.Default().FileNaming)
	s.SetWorkspaceStore(store)

	pos := onTypeCursor(t, text, "      if ", PositionEncodingUTF16)
	want := []FormattingTextEdit{onTypeEdit(onTypeBodyLine, 6, 8, "IF")}
	wantText := onTypeDoc(onTypeBody("      IF "), "\n")
	onTypeCheck(t, s, uri, text, PositionEncodingUTF16, pos, " ", want, wantText)
	assertOnTypeConfigCalls(t, loader, 1)

	docPath, ok := FileURIToPath(uri)
	if !ok || docPath == "" {
		t.Fatalf("FileURIToPath(%q) = %q, %v, want a file path", uri, docPath, ok)
	}
	if got := s.workspaceStoreForPath(docPath); got != store {
		t.Fatalf("workspaceStoreForPath = %p, want the explicit store %p", got, store)
	}
	assertOnTypeConfigCalls(t, loader, 1)
}
