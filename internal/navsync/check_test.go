package navsync

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"prereviewcal/internal/config"
	"prereviewcal/internal/i18n"
)

func requireCheckError(t *testing.T, err error, lang, code string, forbidden ...string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error code %s, got nil", code)
	}
	var navErr *Error
	if !errors.As(err, &navErr) {
		t.Fatalf("error %v is not *navsync.Error", err)
	}
	if navErr.Code != code {
		t.Fatalf("error code = %q (%v), want %q", navErr.Code, err, code)
	}
	wantMsg := i18n.NavSyncMessage(lang, code)
	if navErr.Message != wantMsg {
		t.Fatalf("error message = %q, want %q", navErr.Message, wantMsg)
	}
	for _, s := range forbidden {
		if s != "" && strings.Contains(navErr.Message, s) {
			t.Fatalf("error message %q leaks %q", navErr.Message, s)
		}
	}
}

func TestCheckPathsChangedAndNewObjectsNoDB(t *testing.T) {
	repo := newRepo(t)
	cfg := testConfig()
	cfg.Finsql = config.FinsqlConfig{}
	naming := cfg.FileNaming
	modPath := "objects/" + naming.FormatFilename("Codeunit", 61000, "Modified")
	delPath := "objects/" + naming.FormatFilename("Codeunit", 61001, "Deleted")
	keepPath := "objects/" + naming.FormatFilename("Page", 61002, "Unchanged")
	newPath := "objects/" + naming.FormatFilename("Table", 61003, "NewTable")

	writeRepoFile(t, repo, modPath, objectText("Codeunit", 61000, "Modified", "base"))
	writeRepoFile(t, repo, delPath, objectText("Codeunit", 61001, "Deleted", "base"))
	writeRepoFile(t, repo, keepPath, objectText("Page", 61002, "Unchanged", "base"))
	commitAll(t, repo, "base objects")

	runGit(t, repo, "checkout", "-b", "feature")
	writeRepoFile(t, repo, modPath, objectText("Codeunit", 61000, "Modified", "feature"))
	if err := os.Remove(filepath.Join(repo, filepath.FromSlash(delPath))); err != nil {
		t.Fatal(err)
	}
	writeRepoFile(t, repo, "notes.txt", "unrelated\n")
	writeRepoFile(t, repo, "README.md", "changed unrelated\n")
	commitAll(t, repo, "feature changes")
	writeRepoFile(t, repo, newPath, objectText("Table", 61003, "NewTable", "untracked"))
	// A second changed file with the same object ID needs its own diagnostics.
	otherPath := "other/" + naming.FormatFilename("Codeunit", 61000, "Other")
	writeRepoFile(t, repo, otherPath, objectText("Codeunit", 61000, "Other", "independent"))

	dataDir := filepath.Join(t.TempDir(), "navdata")
	t.Setenv("PREREVIEWCAL_NAV_DATA_DIR", dataDir)

	paths, err := CheckPaths(context.Background(), repo, cfg, Base{})
	if err != nil {
		t.Fatalf("CheckPaths: %v", err)
	}
	want := []string{newPath, modPath, otherPath}
	sort.Strings(want)
	if !reflect.DeepEqual(paths, want) {
		t.Fatalf("paths = %v, want %v", paths, want)
	}
	if _, err := os.Stat(dataDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("CheckPaths created NAV data dir: %v", err)
	}
}

func TestCheckPathsEmptySelection(t *testing.T) {
	repo := newRepo(t)
	cfg := testConfig()
	runGit(t, repo, "checkout", "-b", "feature")
	writeRepoFile(t, repo, "README.md", "only non-object change\n")
	commitAll(t, repo, "unrelated change")

	paths, err := CheckPaths(context.Background(), repo, cfg, Base{})
	if err != nil {
		t.Fatalf("CheckPaths: %v", err)
	}
	if paths == nil {
		t.Fatalf("paths = nil, want empty slice")
	}
	if len(paths) != 0 {
		t.Fatalf("paths = %v, want empty", paths)
	}
}

func TestCheckPathsRenameKeepsCurrentVersion(t *testing.T) {
	repo := newRepo(t)
	cfg := testConfig()
	oldPath := "a/legacy-old.txt"
	newPath := "z/legacy-new.txt"
	writeRepoFile(t, repo, oldPath, objectText("Codeunit", 62000, "RenamedObj", "old body"))
	commitAll(t, repo, "base legacy object")

	runGit(t, repo, "checkout", "-b", "feature")
	if err := os.Remove(filepath.Join(repo, filepath.FromSlash(oldPath))); err != nil {
		t.Fatal(err)
	}
	writeRepoFile(t, repo, newPath, objectText("Codeunit", 62000, "RenamedObj", "new body"))
	commitAll(t, repo, "rename object file")

	paths, err := CheckPaths(context.Background(), repo, cfg, Base{})
	if err != nil {
		t.Fatalf("CheckPaths: %v", err)
	}
	if want := []string{newPath}; !reflect.DeepEqual(paths, want) {
		t.Fatalf("paths = %v, want %v", paths, want)
	}
}

func TestCheckPathsBaseSelection(t *testing.T) {
	repo := newRepo(t)
	cfg := testConfig()
	naming := cfg.FileNaming
	runGit(t, repo, "branch", "other")

	path := "nested/" + naming.FormatFilename("Codeunit", 63000, "BaseOnly")
	writeRepoFile(t, repo, path, objectText("Codeunit", 63000, "BaseOnly", "body"))
	commitAll(t, repo, "add object after other branch")
	runGit(t, repo, "checkout", "-b", "feature")

	ctx := context.Background()
	paths, err := CheckPaths(ctx, repo, cfg, Base{Ref: "other"})
	if err != nil {
		t.Fatalf("CheckPaths explicit base: %v", err)
	}
	if want := []string{path}; !reflect.DeepEqual(paths, want) {
		t.Fatalf("explicit base paths = %v, want %v", paths, want)
	}

	cfgConfigured := testConfig()
	cfgConfigured.NavSync.BaseRef = "other"
	paths, err = CheckPaths(ctx, repo, cfgConfigured, Base{})
	if err != nil {
		t.Fatalf("CheckPaths configured base: %v", err)
	}
	if want := []string{path}; !reflect.DeepEqual(paths, want) {
		t.Fatalf("configured base paths = %v, want %v", paths, want)
	}

	paths, err = CheckPaths(ctx, repo, cfg, Base{Auto: true})
	if err != nil {
		t.Fatalf("CheckPaths auto base: %v", err)
	}
	if len(paths) != 0 {
		t.Fatalf("auto base paths = %v, want empty", paths)
	}

	paths, err = CheckPaths(ctx, repo, cfg, Base{Ref: "master"})
	if err != nil {
		t.Fatalf("CheckPaths master base: %v", err)
	}
	if len(paths) != 0 {
		t.Fatalf("master base paths = %v, want empty", paths)
	}

	_, err = CheckPaths(ctx, repo, cfg, Base{Auto: true, Ref: "other"})
	requireCheckError(t, err, config.LanguageENU, i18n.NavSyncCodeInvalidRequest, repo)

	_, err = CheckPaths(ctx, repo, cfg, Base{Ref: "bad ref"})
	requireCheckError(t, err, config.LanguageENU, i18n.NavSyncCodeInvalidRequest, repo)

	_, err = CheckPaths(ctx, repo, cfg, Base{Ref: "refs/heads/missing"})
	requireCheckError(t, err, config.LanguageENU, i18n.NavSyncCodeBaseRef, repo)
}

func TestCheckPathsValidationAndCancellation(t *testing.T) {
	repo := newRepo(t)
	ctx := context.Background()

	_, err := CheckPaths(ctx, repo, nil, Base{})
	requireCheckError(t, err, i18n.DefaultLang, i18n.NavSyncCodeInvalidRequest, repo)

	_, err = CheckPaths(ctx, "", testConfig(), Base{})
	requireCheckError(t, err, i18n.DefaultLang, i18n.NavSyncCodeInvalidRequest, repo)

	badCfg := testConfig()
	badCfg.NavSync.ExportDir = "../escape"
	_, err = CheckPaths(ctx, repo, badCfg, Base{})
	requireCheckError(t, err, config.LanguageENU, i18n.NavSyncCodeInvalidConfig, repo)

	notGit := t.TempDir()
	_, err = CheckPaths(ctx, notGit, testConfig(), Base{})
	requireCheckError(t, err, config.LanguageENU, i18n.NavSyncCodeInvalidGit, notGit, repo)

	sub := filepath.Join(repo, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	_, err = CheckPaths(ctx, sub, testConfig(), Base{})
	requireCheckError(t, err, config.LanguageENU, i18n.NavSyncCodeInvalidGit, sub, repo)

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = CheckPaths(canceled, repo, testConfig(), Base{})
	requireCheckError(t, err, config.LanguageENU, i18n.NavSyncCodeCancelled, repo)

	expired, stop := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer stop()
	_, err = CheckPaths(expired, repo, testConfig(), Base{})
	requireCheckError(t, err, config.LanguageENU, i18n.NavSyncCodeCancelled, repo)
}

func TestCheckPathsSkipsSymlinkOutsideRoot(t *testing.T) {
	repo := newRepo(t)
	cfg := testConfig()
	naming := cfg.FileNaming
	outsideDir := t.TempDir()
	outside := filepath.Join(outsideDir, "outside.txt")
	if err := os.WriteFile(outside, []byte(objectText("Codeunit", 64000, "Outside", "secret")), 0o644); err != nil {
		t.Fatal(err)
	}
	linkRel := "a/" + naming.FormatFilename("Codeunit", 64000, "Outside")
	linkFull := filepath.Join(repo, filepath.FromSlash(linkRel))
	if err := os.MkdirAll(filepath.Dir(linkFull), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, linkFull); err != nil {
		t.Skipf("symlink not supported: %v", err)
	}
	legitRel := "z/" + naming.FormatFilename("Codeunit", 64001, "Legit")
	writeRepoFile(t, repo, legitRel, objectText("Codeunit", 64001, "Legit", "body"))

	paths, err := CheckPaths(context.Background(), repo, cfg, Base{})
	if err != nil {
		t.Fatalf("CheckPaths: %v", err)
	}
	if want := []string{legitRel}; !reflect.DeepEqual(paths, want) {
		t.Fatalf("paths = %v, want %v", paths, want)
	}
}
