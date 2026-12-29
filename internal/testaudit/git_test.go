package testaudit

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

type testRepo struct {
	t   *testing.T
	dir string
}

func newTestRepo(t *testing.T) *testRepo {
	t.Helper()
	dir := t.TempDir()
	r := &testRepo{t: t, dir: dir}
	r.git("init", "-b", "master")
	r.git("config", "user.name", "Test Author")
	r.git("config", "user.email", "test@example.com")
	r.git("config", "commit.gpgsign", "false")
	r.git("config", "core.autocrlf", "false")
	return r
}

func (r *testRepo) git(args ...string) string {
	r.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = r.dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v failed: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (r *testRepo) write(path, content string) {
	r.t.Helper()
	full := filepath.Join(r.dir, filepath.FromSlash(path))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		r.t.Fatalf("mkdir %s: %v", path, err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		r.t.Fatalf("write %s: %v", path, err)
	}
}

func (r *testRepo) remove(path string) {
	r.t.Helper()
	full := filepath.Join(r.dir, filepath.FromSlash(path))
	if err := os.Remove(full); err != nil {
		r.t.Fatalf("remove %s: %v", path, err)
	}
}

func (r *testRepo) commit(msg string) string {
	r.t.Helper()
	r.git("add", "-A")
	r.git("commit", "-m", msg)
	return r.git("rev-parse", "HEAD")
}

func (r *testRepo) sha(ref string) string {
	r.t.Helper()
	return r.git("rev-parse", ref)
}

type fakeFetcher struct {
	issues    map[string]IssueInfo
	err       error
	requested []string
}

func newFakeFetcher(issues ...IssueInfo) *fakeFetcher {
	m := make(map[string]IssueInfo, len(issues))
	for _, info := range issues {
		m[strings.ToUpper(info.Key)] = info
	}
	return &fakeFetcher{issues: m}
}

func (f *fakeFetcher) GetIssueStatuses(_ context.Context, keys []string) (map[string]IssueInfo, error) {
	f.requested = append([]string(nil), keys...)
	if f.err != nil {
		return nil, f.err
	}
	out := make(map[string]IssueInfo, len(keys))
	for _, key := range keys {
		if info, ok := f.issues[strings.ToUpper(key)]; ok {
			info.Key = key
			out[key] = info
		} else {
			out[key] = IssueInfo{Key: key, Found: false}
		}
	}
	return out, nil
}

func foundIssue(key, status, summary string) IssueInfo {
	return IssueInfo{Key: key, Status: status, Summary: summary, Found: true}
}

func findFile(t *testing.T, r *Report, path string) FileReport {
	t.Helper()
	for _, f := range r.Files {
		if f.Path == path {
			return f
		}
	}
	paths := make([]string, 0, len(r.Files))
	for _, f := range r.Files {
		paths = append(paths, f.Path)
	}
	t.Fatalf("file %q not found in report; files: %v", path, paths)
	return FileReport{}
}

func commitHashes(commits []CommitInfo) []string {
	out := make([]string, 0, len(commits))
	for _, c := range commits {
		out = append(out, c.Hash)
	}
	return out
}

func TestStopAtMasterBlobResetScenario(t *testing.T) {
	r := newTestRepo(t)
	r.write("f.txt", "master-v1\n")
	r.commit("base")
	r.git("branch", "TEST")
	r.git("checkout", "TEST")

	r.write("f.txt", "dirty hack\n")
	dirtyHash := r.commit("dirty hack")

	r.write("f.txt", "master-v1\n")
	restoreHash := r.commit("restore master content")

	r.write("f.txt", "feature\n")
	navHash := r.commit("NAV-200: feature")

	report, err := Audit(context.Background(), Options{
		RepoDir:   r.dir,
		MasterRef: "master",
		TestRef:   "TEST",
		Fetcher:   newFakeFetcher(foundIssue("NAV-200", "Closed", "Feature")),
	})
	if err != nil {
		t.Fatalf("Audit failed: %v", err)
	}
	if len(report.Files) != 1 {
		t.Fatalf("expected 1 file, got %d", len(report.Files))
	}
	f := findFile(t, report, "f.txt")
	if f.DiffStatus != "M" {
		t.Errorf("DiffStatus = %q, want M", f.DiffStatus)
	}
	if f.Bucket != BucketSafeToReset {
		t.Errorf("Bucket = %q, want %q", f.Bucket, BucketSafeToReset)
	}
	if f.Action != ActionResetToMaster {
		t.Errorf("Action = %q, want %q", f.Action, ActionResetToMaster)
	}
	if got := commitHashes(f.Commits); !reflect.DeepEqual(got, []string{navHash}) {
		t.Errorf("Commits = %v, want only [%s]", got, navHash)
	}
	if got := commitHashes(f.UnattributedCommits); len(got) != 0 {
		t.Errorf("UnattributedCommits = %v, want empty", got)
	}
	if f.MatchedMasterCommit != restoreHash {
		t.Errorf("MatchedMasterCommit = %q, want %q", f.MatchedMasterCommit, restoreHash)
	}
	for _, c := range f.Commits {
		if c.Hash == dirtyHash {
			t.Errorf("dirty commit %s must be excluded from Commits", dirtyHash)
		}
	}
	if len(f.Commits) != 1 || !reflect.DeepEqual(f.Commits[0].IssueKeys, []string{"NAV-200"}) {
		t.Errorf("unexpected commit issue keys: %+v", f.Commits)
	}
	if !reflect.DeepEqual(f.InactiveIssues, []string{"NAV-200"}) {
		t.Errorf("InactiveIssues = %v, want [NAV-200]", f.InactiveIssues)
	}
	if len(f.ActiveIssues) != 0 || len(f.MissingIssues) != 0 {
		t.Errorf("unexpected active/missing issues: active=%v missing=%v", f.ActiveIssues, f.MissingIssues)
	}
}

func TestStopAtMasterBlobDeleteReaddNewFile(t *testing.T) {
	r := newTestRepo(t)
	r.write("README.txt", "repo\n")
	r.commit("base")
	r.git("branch", "TEST")
	r.git("checkout", "TEST")

	r.write("new.txt", "first add\n")
	firstAddHash := r.commit("no key add")

	r.remove("new.txt")
	removeHash := r.commit("remove new file")

	r.write("new.txt", "second add\n")
	readdHash := r.commit("NAV-201: re-add")

	report, err := Audit(context.Background(), Options{
		RepoDir:   r.dir,
		MasterRef: "master",
		TestRef:   "TEST",
		Fetcher:   newFakeFetcher(foundIssue("NAV-201", "Done", "Re-add")),
	})
	if err != nil {
		t.Fatalf("Audit failed: %v", err)
	}
	f := findFile(t, report, "new.txt")
	if f.DiffStatus != "A" {
		t.Errorf("DiffStatus = %q, want A", f.DiffStatus)
	}
	if f.MasterBlob != "" {
		t.Errorf("MasterBlob = %q, want empty", f.MasterBlob)
	}
	if f.TestBlob == "" {
		t.Errorf("TestBlob must not be empty")
	}
	if f.Bucket != BucketSafeToReset {
		t.Errorf("Bucket = %q, want %q", f.Bucket, BucketSafeToReset)
	}
	if f.Action != ActionDeleteFromTest {
		t.Errorf("Action = %q, want %q", f.Action, ActionDeleteFromTest)
	}
	if got := commitHashes(f.Commits); !reflect.DeepEqual(got, []string{readdHash}) {
		t.Errorf("Commits = %v, want only [%s]", got, readdHash)
	}
	if f.MatchedMasterCommit != removeHash {
		t.Errorf("MatchedMasterCommit = %q, want %q", f.MatchedMasterCommit, removeHash)
	}
	for _, c := range f.Commits {
		if c.Hash == firstAddHash {
			t.Errorf("first add commit %s must be excluded", firstAddHash)
		}
	}
	if !reflect.DeepEqual(f.InactiveIssues, []string{"NAV-201"}) {
		t.Errorf("InactiveIssues = %v, want [NAV-201]", f.InactiveIssues)
	}
}

func TestMergeCommitAttribution(t *testing.T) {
	t.Run("key from merge message", func(t *testing.T) {
		r := newTestRepo(t)
		r.write("f.txt", "base\n")
		r.commit("base")
		r.git("branch", "TEST")
		r.git("checkout", "TEST")
		r.write("other.txt", "other\n")
		r.commit("other work")
		r.git("checkout", "-b", "feature/NAV-300")

		r.write("f.txt", "wip fix\n")
		r.commit("wip fix")

		r.git("checkout", "TEST")
		r.git("merge", "--no-ff", "feature/NAV-300", "-m", "Merge branch 'feature/NAV-300' into TEST")
		mergeHash := r.sha("HEAD")

		report, err := Audit(context.Background(), Options{
			RepoDir:   r.dir,
			MasterRef: "master",
			TestRef:   "TEST",
			Paths:     []string{"f.txt"},
			Fetcher:   newFakeFetcher(foundIssue("NAV-300", "Closed", "Merged work")),
		})
		if err != nil {
			t.Fatalf("Audit failed: %v", err)
		}
		f := findFile(t, report, "f.txt")
		if got := commitHashes(f.Commits); !reflect.DeepEqual(got, []string{mergeHash}) {
			t.Fatalf("Commits = %v, want [%s]", got, mergeHash)
		}
		c := f.Commits[0]
		if !c.IsMerge {
			t.Errorf("IsMerge = false, want true")
		}
		if !reflect.DeepEqual(c.IssueKeys, []string{"NAV-300"}) {
			t.Errorf("IssueKeys = %v, want [NAV-300]", c.IssueKeys)
		}
		if f.Bucket != BucketSafeToReset {
			t.Errorf("Bucket = %q, want %q; unattributed=%v", f.Bucket, BucketSafeToReset, f.UnattributedCommits)
		}
		if f.Action != ActionResetToMaster {
			t.Errorf("Action = %q, want %q", f.Action, ActionResetToMaster)
		}
	})

	t.Run("key from merged branch commit", func(t *testing.T) {
		r := newTestRepo(t)
		r.write("f.txt", "base\n")
		r.commit("base")
		r.git("branch", "TEST")
		r.git("checkout", "TEST")
		r.write("other.txt", "other\n")
		r.commit("other work")
		r.git("checkout", "-b", "my-branch")

		r.write("f.txt", "impl\n")
		r.commit("NAV-301: impl")

		r.git("checkout", "TEST")
		r.git("merge", "--no-ff", "my-branch", "-m", "Merge branch 'my-branch' into TEST")
		mergeHash := r.sha("HEAD")

		report, err := Audit(context.Background(), Options{
			RepoDir:   r.dir,
			MasterRef: "master",
			TestRef:   "TEST",
			Paths:     []string{"f.txt"},
			Fetcher:   newFakeFetcher(foundIssue("NAV-301", "Done", "Impl")),
		})
		if err != nil {
			t.Fatalf("Audit failed: %v", err)
		}
		f := findFile(t, report, "f.txt")
		if got := commitHashes(f.Commits); !reflect.DeepEqual(got, []string{mergeHash}) {
			t.Fatalf("Commits = %v, want [%s]", got, mergeHash)
		}
		c := f.Commits[0]
		if !c.IsMerge {
			t.Errorf("IsMerge = false, want true")
		}
		if !reflect.DeepEqual(c.IssueKeys, []string{"NAV-301"}) {
			t.Errorf("IssueKeys = %v, want [NAV-301]", c.IssueKeys)
		}
		if f.Bucket != BucketSafeToReset {
			t.Errorf("Bucket = %q, want %q; unattributed=%v missing=%v", f.Bucket, BucketSafeToReset, f.UnattributedCommits, f.MissingIssues)
		}
		if len(f.UnattributedCommits) != 0 {
			t.Errorf("UnattributedCommits = %v, want empty", f.UnattributedCommits)
		}
	})
}

func TestSpecialFileNamesAndPathspec(t *testing.T) {
	r := newTestRepo(t)
	statsPath := "objects/c1008 - Job Calculate Statistics.txt"
	cyrPath := "objects/Тест 1.txt"
	r.write(statsPath, "v1\n")
	r.commit("base")
	r.git("branch", "TEST")
	r.git("checkout", "TEST")

	r.write(statsPath, "v2\n")
	statsHash := r.commit("NAV-50: update stats")
	r.write(cyrPath, "new\n")
	cyrHash := r.commit("NAV-51: add cyrillic file")
	r.write("other/ignored.txt", "ignored\n")
	r.commit("NAV-52: unrelated")

	report, err := Audit(context.Background(), Options{
		RepoDir:   r.dir,
		MasterRef: "master",
		TestRef:   "TEST",
		Paths:     []string{"objects"},
		Fetcher: newFakeFetcher(
			foundIssue("NAV-50", "Closed", "Stats"),
			foundIssue("NAV-51", "Done", "Cyr"),
			foundIssue("NAV-52", "Closed", "Unrelated"),
		),
	})
	if err != nil {
		t.Fatalf("Audit failed: %v", err)
	}
	if len(report.Files) != 2 {
		paths := make([]string, 0, len(report.Files))
		for _, f := range report.Files {
			paths = append(paths, f.Path)
		}
		t.Fatalf("expected 2 files under objects, got %d: %v", len(report.Files), paths)
	}
	if report.Files[0].Path != statsPath || report.Files[1].Path != cyrPath {
		t.Fatalf("unexpected sorted paths: %q, %q", report.Files[0].Path, report.Files[1].Path)
	}

	stats := findFile(t, report, statsPath)
	if stats.DiffStatus != "M" || stats.Bucket != BucketSafeToReset || stats.Action != ActionResetToMaster {
		t.Errorf("unexpected stats file: status=%s bucket=%s action=%s", stats.DiffStatus, stats.Bucket, stats.Action)
	}
	if got := commitHashes(stats.Commits); !reflect.DeepEqual(got, []string{statsHash}) {
		t.Errorf("stats Commits = %v, want [%s]", got, statsHash)
	}
	if !reflect.DeepEqual(stats.Commits[0].IssueKeys, []string{"NAV-50"}) {
		t.Errorf("stats IssueKeys = %v, want [NAV-50]", stats.Commits[0].IssueKeys)
	}

	cyr := findFile(t, report, cyrPath)
	if cyr.DiffStatus != "A" || cyr.Bucket != BucketSafeToReset || cyr.Action != ActionDeleteFromTest {
		t.Errorf("unexpected cyr file: status=%s bucket=%s action=%s", cyr.DiffStatus, cyr.Bucket, cyr.Action)
	}
	if got := commitHashes(cyr.Commits); !reflect.DeepEqual(got, []string{cyrHash}) {
		t.Errorf("cyr Commits = %v, want [%s]", got, cyrHash)
	}
	if !reflect.DeepEqual(cyr.Commits[0].IssueKeys, []string{"NAV-51"}) {
		t.Errorf("cyr IssueKeys = %v, want [NAV-51]", cyr.Commits[0].IssueKeys)
	}
	if _, ok := report.Issues["NAV-52"]; ok {
		t.Errorf("unrelated file outside pathspec should not contribute NAV-52, got %+v", report.Issues["NAV-52"])
	}
}
