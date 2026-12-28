package navsync

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
	"time"

	"prereviewcal/internal/config"
	"prereviewcal/internal/i18n"
)

func TestSelectForCheckReturnsAffectedMergeBaseSnapshots(t *testing.T) {
	repo := newRepo(t)
	cfg := testConfig()
	cfg.Finsql = config.FinsqlConfig{}
	naming := cfg.FileNaming
	modPath := "objects/" + naming.FormatFilename("Codeunit", 65000, "Modified")
	delPath := "objects/" + naming.FormatFilename("Codeunit", 65001, "Deleted")
	renOldPath := "a/" + naming.FormatFilename("Page", 65002, "Renamed")
	renNewPath := "z/" + naming.FormatFilename("Page", 65002, "Renamed")
	keepPath := "objects/" + naming.FormatFilename("Table", 65003, "Unchanged")
	nonObjPath := "notes.md"

	modBase := objectText("Codeunit", 65000, "Modified", "base body")
	delBase := objectText("Codeunit", 65001, "Deleted", "base body")
	renBase := objectText("Page", 65002, "Renamed", "base body")
	writeRepoFile(t, repo, modPath, modBase)
	writeRepoFile(t, repo, delPath, delBase)
	writeRepoFile(t, repo, renOldPath, renBase)
	writeRepoFile(t, repo, keepPath, objectText("Table", 65003, "Unchanged", "base body"))
	writeRepoFile(t, repo, nonObjPath, "base notes\n")
	commitAll(t, repo, "base objects")

	runGit(t, repo, "checkout", "-b", "feature")
	writeRepoFile(t, repo, modPath, objectText("Codeunit", 65000, "Modified", "feature body"))
	if err := os.Remove(filepath.Join(repo, filepath.FromSlash(delPath))); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(repo, filepath.FromSlash(renOldPath))); err != nil {
		t.Fatal(err)
	}
	writeRepoFile(t, repo, renNewPath, objectText("Page", 65002, "Renamed", "feature body"))
	writeRepoFile(t, repo, nonObjPath, "feature notes\n")
	commitAll(t, repo, "feature changes")
	untrackedPath := "objects/" + naming.FormatFilename("Table", 65004, "Untracked")
	writeRepoFile(t, repo, untrackedPath, objectText("Table", 65004, "Untracked", "untracked"))

	dataDir := filepath.Join(t.TempDir(), "navdata")
	t.Setenv("PREREVIEWCAL_NAV_DATA_DIR", dataDir)

	selection, err := SelectForCheck(context.Background(), repo, cfg, Base{})
	if err != nil {
		t.Fatalf("SelectForCheck: %v", err)
	}
	wantPaths := []string{modPath, renNewPath, untrackedPath}
	sort.Strings(wantPaths)
	if !reflect.DeepEqual(selection.Paths, wantPaths) {
		t.Fatalf("paths = %v, want %v", selection.Paths, wantPaths)
	}
	wantBefore := map[string][]byte{
		modPath:    []byte(modBase),
		delPath:    []byte(delBase),
		renOldPath: []byte(renBase),
	}
	if !reflect.DeepEqual(selection.Before, wantBefore) {
		t.Fatalf("Before = %#v, want %#v", selection.Before, wantBefore)
	}

	paths, err := CheckPaths(context.Background(), repo, cfg, Base{})
	if err != nil {
		t.Fatalf("CheckPaths: %v", err)
	}
	if !reflect.DeepEqual(paths, wantPaths) {
		t.Fatalf("CheckPaths = %v, want %v", paths, wantPaths)
	}
	if _, err := os.Stat(dataDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("selection created NAV data dir: %v", err)
	}
}

func TestSelectForCheckUsesMergeBaseSnapshotNotBaseTip(t *testing.T) {
	repo := newRepo(t)
	cfg := testConfig()
	cfg.Finsql = config.FinsqlConfig{}
	naming := cfg.FileNaming
	sharedPath := "objects/" + naming.FormatFilename("Codeunit", 65100, "Diverged")
	tipOnlyPath := "objects/" + naming.FormatFilename("Table", 65101, "TipOnly")
	commonText := objectText("Codeunit", 65100, "Diverged", "common ancestor")
	baseTipText := objectText("Codeunit", 65100, "Diverged", "base tip")

	writeRepoFile(t, repo, sharedPath, commonText)
	commitAll(t, repo, "common ancestor object")
	runGit(t, repo, "checkout", "-b", "feature")

	runGit(t, repo, "checkout", "master")
	writeRepoFile(t, repo, sharedPath, baseTipText)
	writeRepoFile(t, repo, tipOnlyPath, objectText("Table", 65101, "TipOnly", "base tip only"))
	commitAll(t, repo, "advance base branch")

	runGit(t, repo, "checkout", "feature")
	writeRepoFile(t, repo, sharedPath, objectText("Codeunit", 65100, "Diverged", "feature"))
	commitAll(t, repo, "feature change")

	selection, err := SelectForCheck(context.Background(), repo, cfg, Base{})
	if err != nil {
		t.Fatalf("SelectForCheck: %v", err)
	}
	wantPaths := []string{sharedPath}
	if !reflect.DeepEqual(selection.Paths, wantPaths) {
		t.Fatalf("paths = %v, want %v", selection.Paths, wantPaths)
	}
	wantBefore := map[string][]byte{sharedPath: []byte(commonText)}
	if !reflect.DeepEqual(selection.Before, wantBefore) {
		t.Fatalf("Before = %#v, want merge-base snapshot %#v", selection.Before, wantBefore)
	}
}

func TestSelectForCheckValidationErrorsAndCancellation(t *testing.T) {
	repo := newRepo(t)
	ctx := context.Background()
	dataDir := filepath.Join(t.TempDir(), "navdata")
	t.Setenv("PREREVIEWCAL_NAV_DATA_DIR", dataDir)

	_, err := SelectForCheck(ctx, repo, nil, Base{})
	requireCheckError(t, err, i18n.DefaultLang, i18n.NavSyncCodeInvalidRequest, repo)

	_, err = SelectForCheck(ctx, "", testConfig(), Base{})
	requireCheckError(t, err, i18n.DefaultLang, i18n.NavSyncCodeInvalidRequest, repo)

	badCfg := testConfig()
	badCfg.NavSync.ExportDir = "../escape"
	_, err = SelectForCheck(ctx, repo, badCfg, Base{})
	requireCheckError(t, err, config.LanguageENU, i18n.NavSyncCodeInvalidConfig, repo)

	_, err = SelectForCheck(ctx, repo, testConfig(), Base{Auto: true, Ref: "master"})
	requireCheckError(t, err, config.LanguageENU, i18n.NavSyncCodeInvalidRequest, repo)

	_, err = SelectForCheck(ctx, repo, testConfig(), Base{Ref: "refs/heads/missing"})
	requireCheckError(t, err, config.LanguageENU, i18n.NavSyncCodeBaseRef, repo)

	notGit := t.TempDir()
	_, err = SelectForCheck(ctx, notGit, testConfig(), Base{})
	requireCheckError(t, err, config.LanguageENU, i18n.NavSyncCodeInvalidGit, notGit, repo)

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = SelectForCheck(canceled, repo, testConfig(), Base{})
	requireCheckError(t, err, config.LanguageENU, i18n.NavSyncCodeCancelled, repo)

	expired, stop := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer stop()
	_, err = SelectForCheck(expired, repo, testConfig(), Base{})
	requireCheckError(t, err, config.LanguageENU, i18n.NavSyncCodeCancelled, repo)

	if _, err := os.Stat(dataDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("failed selections created NAV data dir: %v", err)
	}
}

func TestSelectForCheckSkipsSymlinkOutsideRoot(t *testing.T) {
	repo := newRepo(t)
	cfg := testConfig()
	cfg.Finsql = config.FinsqlConfig{}
	naming := cfg.FileNaming
	outsideDir := t.TempDir()
	outside := filepath.Join(outsideDir, "outside.txt")
	if err := os.WriteFile(outside, []byte(objectText("Codeunit", 65200, "Outside", "secret")), 0o644); err != nil {
		t.Fatal(err)
	}
	legitRel := "z/" + naming.FormatFilename("Codeunit", 65201, "Legit")
	legitText := objectText("Codeunit", 65201, "Legit", "body")
	writeRepoFile(t, repo, legitRel, legitText)
	commitAll(t, repo, "legit base object")
	runGit(t, repo, "checkout", "-b", "feature")
	writeRepoFile(t, repo, legitRel, objectText("Codeunit", 65201, "Legit", "feature body"))
	linkRel := "a/" + naming.FormatFilename("Codeunit", 65200, "Outside")
	linkFull := filepath.Join(repo, filepath.FromSlash(linkRel))
	if err := os.MkdirAll(filepath.Dir(linkFull), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, linkFull); err != nil {
		t.Skipf("symlink not supported: %v", err)
	}

	selection, err := SelectForCheck(context.Background(), repo, cfg, Base{})
	if err != nil {
		t.Fatalf("SelectForCheck: %v", err)
	}
	wantPaths := []string{legitRel}
	if !reflect.DeepEqual(selection.Paths, wantPaths) {
		t.Fatalf("paths = %v, want %v", selection.Paths, wantPaths)
	}
	wantBefore := map[string][]byte{legitRel: []byte(legitText)}
	if !reflect.DeepEqual(selection.Before, wantBefore) {
		t.Fatalf("Before = %#v, want %#v", selection.Before, wantBefore)
	}
}
