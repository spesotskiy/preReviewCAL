package gitdiff

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"prereviewcal/internal/config"
)

func gitdiffNavobjNaming() config.FileNamingConfig {
	naming := config.Default().FileNaming
	naming.Template = "{prefix}{id} - {name}.navobj"
	return naming
}

func gitdiffWrite(t *testing.T, root, rel, content string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func gitdiffTableSource(id int, name string) string {
	return fmt.Sprintf("OBJECT Table %d %s\n{\n  FIELDS\n  {\n    { 1 ; ; Code ; Code10 }\n  }\n}\n", id, name)
}

func TestCollectTargetsUsesConfiguredExtensionAcrossModes(t *testing.T) {
	repo := initTestGitRepo(t)
	gitdiffWrite(t, repo, "t50050 - Base.navobj", "base-navobj\n")
	gitdiffWrite(t, repo, "t50050 - Base.txt", "base-txt\n")
	gitdiffWrite(t, repo, "t50050 - Base.cal", "base-cal\n")
	gitdiffWrite(t, repo, "t50050 - Backup.navobj.bak", "base-backup\n")
	if _, err := runGit(repo, "add", "."); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(repo, "commit", "-m", "base"); err != nil {
		t.Fatal(err)
	}

	// Worktree mode: modified tracked plus untracked object files of the
	// configured extension, including a non-standard filename.
	gitdiffWrite(t, repo, "t50050 - Base.navobj", "changed-navobj\n")
	gitdiffWrite(t, repo, "t50050 - Base.txt", "changed-txt\n")
	gitdiffWrite(t, repo, "t50050 - Base.cal", "changed-cal\n")
	gitdiffWrite(t, repo, "nonstandard object.navobj", "untracked-navobj\n")
	gitdiffWrite(t, repo, "t50051 - New.cal", "untracked-cal\n")
	gitdiffWrite(t, repo, "t50052 - Backup.txt.bak", "untracked-bak\n")

	naming := gitdiffNavobjNaming()
	targets, root, _, err := CollectTargets(Options{RepoDir: repo, Mode: ModeWorktree, BaseRef: "HEAD", Naming: naming}, nil, false)
	if err != nil {
		t.Fatalf("CollectTargets worktree: %v", err)
	}
	want := []string{"nonstandard object.navobj", "t50050 - Base.navobj"}
	if got := targetRelPaths(targets); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("worktree targets = %v, want %v (root=%s)", got, want, root)
	}
	_ = root

	// Explicit paths are filtered by the same extension rule.
	explicit, _, _, err := CollectTargets(Options{RepoDir: repo, Mode: ModeWorktree, BaseRef: "HEAD", Naming: naming}, []string{
		filepath.Join(repo, "t50050 - Base.txt"),
		filepath.Join(repo, "t50051 - New.cal"),
		filepath.Join(repo, "nonstandard object.navobj"),
	}, false)
	if err != nil {
		t.Fatalf("CollectTargets explicit: %v", err)
	}
	if got := targetRelPaths(explicit); strings.Join(got, "|") != "nonstandard object.navobj" {
		t.Fatalf("explicit targets = %v, want only nonstandard .navobj", got)
	}

	// Staged mode selects only staged files with the configured extension.
	if _, err := runGit(repo, "add", "t50050 - Base.navobj", "t50050 - Base.txt", "t50050 - Base.cal"); err != nil {
		t.Fatal(err)
	}
	staged, _, _, err := CollectTargets(Options{RepoDir: repo, Mode: ModeStaged, BaseRef: "HEAD", Naming: naming}, nil, false)
	if err != nil {
		t.Fatalf("CollectTargets staged: %v", err)
	}
	if got := targetRelPaths(staged); strings.Join(got, "|") != "t50050 - Base.navobj" {
		t.Fatalf("staged targets = %v, want only .navobj", got)
	}

	// Commit range mode filters both sides of the diff by extension.
	if _, err := runGit(repo, "add", "."); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(repo, "commit", "-m", "changes"); err != nil {
		t.Fatal(err)
	}
	ranged, _, _, err := CollectTargets(Options{RepoDir: repo, Mode: ModeCommitRange, BaseRef: "HEAD~1", HeadRef: "HEAD", Naming: naming}, nil, false)
	if err != nil {
		t.Fatalf("CollectTargets commit range: %v", err)
	}
	if got := targetRelPaths(ranged); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("range targets = %v, want %v", got, want)
	}
}

func targetRelPaths(targets []TargetFile) []string {
	out := make([]string, 0, len(targets))
	for _, tf := range targets {
		out = append(out, tf.RelPath)
	}
	sort.Strings(out)
	return out
}

func TestLsObjectFilesUseConfiguredExtension(t *testing.T) {
	repo := initTestGitRepo(t)
	gitdiffWrite(t, repo, "t1 - One.navobj", "1")
	gitdiffWrite(t, repo, "copy.navobj", "2")
	gitdiffWrite(t, repo, "t2 - Two.txt", "3")
	gitdiffWrite(t, repo, "t3 - Three.cal", "4")
	gitdiffWrite(t, repo, "t4 - Backup.navobj.bak", "5")
	if _, err := runGit(repo, "add", "."); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(repo, "commit", "-m", "objects"); err != nil {
		t.Fatal(err)
	}

	naming := gitdiffNavobjNaming()
	for name, list := range map[string]func() ([]string, error){
		"files": func() ([]string, error) { return LsTrackedObjects(repo, naming) },
		"tree":  func() ([]string, error) { return LsTreeObjects(repo, "HEAD", naming) },
	} {
		got, err := list()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		want := []string{"copy.navobj", "t1 - One.navobj"}
		if strings.Join(got, "|") != strings.Join(want, "|") {
			t.Fatalf("%s with .navobj naming = %v, want %v", name, got, want)
		}
	}

	defaultNaming := config.Default().FileNaming
	got, err := LsTrackedObjects(repo, defaultNaming)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, "|") != "t2 - Two.txt" {
		t.Fatalf("default naming files = %v, want only .txt (not .cal/.navobj/.bak)", got)
	}
	gotTree, err := LsTreeObjects(repo, "HEAD", defaultNaming)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(gotTree, "|") != "t2 - Two.txt" {
		t.Fatalf("default naming tree = %v, want only .txt", gotTree)
	}
}

func TestSymbolsDirSourcesUsesConfiguredExtensionAndHeaderFallback(t *testing.T) {
	repo := initTestGitRepo(t)
	dir := filepath.Join(repo, "symbols")
	standardContent := gitdiffTableSource(50123, "Snapshot Table")
	nonstandardContent := gitdiffTableSource(50124, "Custom Named Table")
	gitdiffWrite(t, repo, "symbols/t50123 - Snapshot Table.navobj", standardContent)
	gitdiffWrite(t, repo, "symbols/custom schema.navobj", nonstandardContent)
	gitdiffWrite(t, repo, "symbols/t50123 - Snapshot Table.cal", gitdiffTableSource(50125, "CAL Leak"))
	gitdiffWrite(t, repo, "symbols/t50123 - Snapshot Table.txt", gitdiffTableSource(50126, "TXT Leak"))
	gitdiffWrite(t, repo, "symbols/t50124 - Backup.navobj.bak", gitdiffTableSource(50127, "Backup Leak"))
	if _, err := runGit(repo, "add", "."); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(repo, "commit", "-m", "symbols"); err != nil {
		t.Fatal(err)
	}
	head, err := runGit(repo, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	// Worktree edits and untracked files must not leak into a pinned snapshot.
	gitdiffWrite(t, repo, "symbols/t50123 - Snapshot Table.navobj", "worktree edit\n")
	gitdiffWrite(t, repo, "symbols/t50128 - Untracked.navobj", gitdiffTableSource(50128, "Untracked"))

	naming := gitdiffNavobjNaming()
	snapshot := Snapshot{HeadSHA: strings.TrimSpace(string(head))}
	sources, inRepo, err := SymbolsDirSources(repo, dir, ModeCommitRange, snapshot, naming)
	if err != nil {
		t.Fatal(err)
	}
	if !inRepo {
		t.Fatal("symbols dir inside repo was treated as external")
	}
	if len(sources) != 2 {
		t.Fatalf("got %d sources, want 2: %+v", len(sources), sources)
	}
	byID := make(map[int]string)
	for _, source := range sources {
		byID[source.ID] = source.Path
	}
	if byID[50123] != "symbols/t50123 - Snapshot Table.navobj" || byID[50124] != "symbols/custom schema.navobj" {
		t.Fatalf("unexpected sources: %+v", sources)
	}
	for _, source := range sources {
		data, err := source.Read()
		if err != nil {
			t.Fatal(err)
		}
		want := standardContent
		if source.ID == 50124 {
			want = nonstandardContent
		}
		if string(data) != want {
			t.Fatalf("%s: read %q, want pinned commit content", source.Path, data)
		}
	}
}
