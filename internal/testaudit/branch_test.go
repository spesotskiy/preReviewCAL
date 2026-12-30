package testaudit

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func cleanupGitRaw(t *testing.T, dir string, args ...string) ([]byte, error) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("git %v: %w: %s", args, err, strings.TrimSpace(stderr.String()))
	}
	return stdout.Bytes(), nil
}

func cleanupMustGit(t *testing.T, dir string, args ...string) []byte {
	t.Helper()
	out, err := cleanupGitRaw(t, dir, args...)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func cleanupBlobAt(t *testing.T, dir, rev, path string) ([]byte, bool) {
	t.Helper()
	cmd := exec.Command("git", "cat-file", "blob", rev+":"+path)
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, false
	}
	return stdout.Bytes(), true
}

func cleanupAssertBlob(t *testing.T, dir, rev, path, want string) {
	t.Helper()
	got, ok := cleanupBlobAt(t, dir, rev, path)
	if !ok {
		t.Fatalf("%s:%s not found", rev, path)
	}
	if string(got) != want {
		t.Fatalf("%s:%s = %q, want %q", rev, path, got, want)
	}
}

func newCleanupFixture(t *testing.T) (*testRepo, *Report) {
	t.Helper()
	repo := newTestRepo(t)
	repo.write("a.txt", "master a\n")
	repo.write("b.txt", "master b\n")
	repo.write("dirty.txt", "base dirty\n")
	repo.write("staged.txt", "base staged\n")
	repo.commit("master base")

	repo.git("checkout", "-b", "TEST")
	repo.write("a.txt", "test a\n")
	repo.commit("NAV-1 change a")
	repo.write("new.txt", "new in test\n")
	repo.commit("NAV-1 add new")

	fetcher := newFakeFetcher(foundIssue("NAV-1", "Closed", "done"))
	report, err := Audit(context.Background(), Options{
		RepoDir:   repo.dir,
		MasterRef: "master",
		TestRef:   "TEST",
		Fetcher:   fetcher,
	})
	if err != nil {
		t.Fatalf("Audit: %v", err)
	}
	reset, del := SelectSafeCandidates(report)
	if !reflect.DeepEqual(reset, []string{"a.txt"}) || !reflect.DeepEqual(del, []string{"new.txt"}) {
		t.Fatalf("unexpected fixture candidates: reset=%v delete=%v", reset, del)
	}
	return repo, report
}

func TestCreateCleanupBranchFullBuckets(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()

	const (
		headerPath   = "objects/c1409 - Sales Inv. Header - Edit.txt"
		cyrPath      = "objects/Новый объект.txt"
		behindPath   = "objects/behind.txt"
		progressPath = "objects/keep-progress.txt"
		mixedPath    = "objects/mixed.txt"
		unknownPath  = "objects/unknown.txt"
		addedPath    = "objects/added-new.txt"
	)

	repo.write(headerPath, "master header\n")
	repo.write(cyrPath, "master new object\n")
	repo.write(behindPath, "master behind v1\n")
	repo.write(progressPath, "base progress\n")
	repo.write(mixedPath, "base mixed\n")
	repo.write(unknownPath, "base unknown\n")
	repo.commit("initial master")

	repo.git("checkout", "-b", "TEST")
	repo.write(headerPath, "test header\n")
	repo.commit("NAV-1 edit header")
	repo.remove(cyrPath)
	repo.commit("NAV-1 remove new object")
	repo.write(progressPath, "test progress\n")
	repo.commit("NAV-2 active progress")
	repo.write(mixedPath, "inactive mixed\n")
	repo.commit("NAV-1 mixed inactive")
	repo.write(mixedPath, "active mixed\n")
	repo.commit("NAV-3 mixed active")
	repo.write(unknownPath, "unknown tweak\n")
	repo.commit("local tweak without issue")
	repo.write(addedPath, "new in test\n")
	repo.commit("NAV-1 add new file")

	repo.git("checkout", "master")
	repo.write(behindPath, "master behind v2\n")
	repo.commit("master update behind")

	fetcher := newFakeFetcher(
		foundIssue("NAV-1", "Closed", "old work"),
		foundIssue("NAV-2", "In Progress", "active work"),
		foundIssue("NAV-3", "Open", "active work 2"),
	)
	report, err := Audit(ctx, Options{
		RepoDir:   repo.dir,
		MasterRef: "master",
		TestRef:   "TEST",
		Fetcher:   fetcher,
	})
	if err != nil {
		t.Fatalf("Audit: %v", err)
	}

	checks := map[string]struct {
		bucket Bucket
		action Action
	}{
		behindPath:   {BucketBehindMaster, ActionResetToMaster},
		headerPath:   {BucketSafeToReset, ActionResetToMaster},
		cyrPath:      {BucketSafeToReset, ActionResetToMaster},
		addedPath:    {BucketSafeToReset, ActionDeleteFromTest},
		progressPath: {BucketInProgress, ActionKeep},
		mixedPath:    {BucketMixed, ActionKeep},
		unknownPath:  {BucketUnknown, ActionReview},
	}
	for path, want := range checks {
		f := findFile(t, report, path)
		if f.Bucket != want.bucket || f.Action != want.action {
			t.Errorf("%s: bucket/action = %s/%s, want %s/%s", path, f.Bucket, f.Action, want.bucket, want.action)
		}
	}

	const branch = "cleanup/test-2026-12-30"
	res, err := CreateCleanupBranch(ctx, report, BranchOptions{
		RepoDir:    repo.dir,
		BranchName: branch,
	})
	if err != nil {
		t.Fatalf("CreateCleanupBranch: %v", err)
	}

	wantReset := []string{behindPath, headerPath, cyrPath}
	wantDelete := []string{addedPath}
	if res.BranchName != branch {
		t.Errorf("BranchName = %q, want %q", res.BranchName, branch)
	}
	if res.BaseCommit != report.TestCommit {
		t.Errorf("BaseCommit = %q, want %q", res.BaseCommit, report.TestCommit)
	}
	if res.CommitHash == "" {
		t.Errorf("CommitHash is empty")
	}
	if !res.Created || res.Updated {
		t.Errorf("Created/Updated = %v/%v, want true/false", res.Created, res.Updated)
	}
	if !reflect.DeepEqual(res.ResetFiles, wantReset) {
		t.Errorf("ResetFiles = %v, want %v", res.ResetFiles, wantReset)
	}
	if !reflect.DeepEqual(res.DeletedFiles, wantDelete) {
		t.Errorf("DeletedFiles = %v, want %v", res.DeletedFiles, wantDelete)
	}

	parent := strings.TrimSpace(string(cleanupMustGit(t, repo.dir, "rev-parse", branch+"^1")))
	if parent != report.TestCommit {
		t.Errorf("branch parent = %q, want test commit %q", parent, report.TestCommit)
	}
	if got := repo.sha("refs/heads/" + branch); got != res.CommitHash {
		t.Errorf("ref points to %q, want commit %q", got, res.CommitHash)
	}
	if cur := strings.TrimSpace(string(cleanupMustGit(t, repo.dir, "symbolic-ref", "--short", "HEAD"))); cur != "master" {
		t.Errorf("current branch changed to %q, want master", cur)
	}

	// Reset files must match master byte for byte.
	cleanupAssertBlob(t, repo.dir, branch, behindPath, "master behind v2\n")
	cleanupAssertBlob(t, repo.dir, branch, headerPath, "master header\n")
	cleanupAssertBlob(t, repo.dir, branch, cyrPath, "master new object\n")

	// Deleted file must be absent from the cleanup branch.
	if _, ok := cleanupBlobAt(t, repo.dir, branch, addedPath); ok {
		t.Errorf("%s must be deleted from %s", addedPath, branch)
	}

	// Non-cleanup buckets must keep the TEST content byte for byte.
	cleanupAssertBlob(t, repo.dir, branch, progressPath, "test progress\n")
	cleanupAssertBlob(t, repo.dir, branch, mixedPath, "active mixed\n")
	cleanupAssertBlob(t, repo.dir, branch, unknownPath, "unknown tweak\n")

	msg := string(cleanupMustGit(t, repo.dir, "log", "-1", "--format=%B", branch))
	for _, part := range []string{
		"chore(test): cleanup 4 safe files to master",
		"Reset to master (3):",
		"  " + behindPath,
		"  " + headerPath,
		"  " + cyrPath,
		"Deleted from TEST (1):",
		"  " + addedPath,
		"Inactive Jira issues:",
		"  NAV-1",
	} {
		if !strings.Contains(msg, part) {
			t.Errorf("commit message missing %q:\n%s", part, msg)
		}
	}
}

func TestCreateCleanupBranchDoesNotTouchWorktreeOrIndex(t *testing.T) {
	repo, report := newCleanupFixture(t)
	ctx := context.Background()

	repo.write("dirty.txt", "uncommitted dirty edit\n")
	repo.write("staged.txt", "staged edit\n")
	repo.git("add", "staged.txt")

	headBefore := repo.sha("HEAD")
	branchBefore := strings.TrimSpace(string(cleanupMustGit(t, repo.dir, "symbolic-ref", "--short", "HEAD")))
	worktreeDiffBefore := cleanupMustGit(t, repo.dir, "--no-pager", "diff")
	stagedDiffBefore := cleanupMustGit(t, repo.dir, "--no-pager", "diff", "--cached")
	statusBefore := cleanupMustGit(t, repo.dir, "status", "--porcelain=v1", "-z")
	if len(worktreeDiffBefore) == 0 {
		t.Fatalf("test setup requires non-empty working tree diff")
	}
	if len(stagedDiffBefore) == 0 {
		t.Fatalf("test setup requires non-empty staged diff")
	}
	indexPath := filepath.Join(repo.dir, ".git", "index")
	indexBefore, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatalf("read index before: %v", err)
	}

	res, err := CreateCleanupBranch(ctx, report, BranchOptions{
		RepoDir:    repo.dir,
		BranchName: "cleanup/invariant",
	})
	if err != nil {
		t.Fatalf("CreateCleanupBranch: %v", err)
	}
	if !res.Created {
		t.Fatalf("Created = false, want true")
	}

	// Read the main index before invoking any further git command so a stat
	// refresh cannot mask a change made by the implementation.
	indexAfter, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatalf("read index after: %v", err)
	}
	if !bytes.Equal(indexAfter, indexBefore) {
		t.Fatalf("main .git/index changed after CreateCleanupBranch")
	}

	if headAfter := repo.sha("HEAD"); headAfter != headBefore {
		t.Errorf("HEAD changed: %q -> %q", headBefore, headAfter)
	}
	branchAfter := strings.TrimSpace(string(cleanupMustGit(t, repo.dir, "symbolic-ref", "--short", "HEAD")))
	if branchAfter != branchBefore {
		t.Errorf("current branch changed: %q -> %q", branchBefore, branchAfter)
	}
	worktreeDiffAfter := cleanupMustGit(t, repo.dir, "--no-pager", "diff")
	if !bytes.Equal(worktreeDiffAfter, worktreeDiffBefore) {
		t.Errorf("working tree diff changed:\nbefore:\n%s\nafter:\n%s", worktreeDiffBefore, worktreeDiffAfter)
	}
	stagedDiffAfter := cleanupMustGit(t, repo.dir, "--no-pager", "diff", "--cached")
	if !bytes.Equal(stagedDiffAfter, stagedDiffBefore) {
		t.Errorf("staged diff changed:\nbefore:\n%s\nafter:\n%s", stagedDiffBefore, stagedDiffAfter)
	}
	statusAfter := cleanupMustGit(t, repo.dir, "status", "--porcelain=v1", "-z")
	if !bytes.Equal(statusAfter, statusBefore) {
		t.Errorf("git status changed:\nbefore:\n%s\nafter:\n%s", statusBefore, statusAfter)
	}

	for path, want := range map[string]string{
		"dirty.txt":  "uncommitted dirty edit\n",
		"staged.txt": "staged edit\n",
		"a.txt":      "test a\n",
	} {
		got, err := os.ReadFile(filepath.Join(repo.dir, filepath.FromSlash(path)))
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		if string(got) != want {
			t.Errorf("%s on disk = %q, want %q", path, got, want)
		}
	}

	cleanupAssertBlob(t, repo.dir, "cleanup/invariant", "a.txt", "master a\n")
}

func TestCreateCleanupBranchExistingBranch(t *testing.T) {
	repo, report := newCleanupFixture(t)
	ctx := context.Background()
	const branch = "cleanup/existing"

	first, err := CreateCleanupBranch(ctx, report, BranchOptions{
		RepoDir:       repo.dir,
		BranchName:    branch,
		CommitMessage: "first cleanup\n",
	})
	if err != nil {
		t.Fatalf("first CreateCleanupBranch: %v", err)
	}
	if !first.Created || first.Updated {
		t.Fatalf("first Created/Updated = %v/%v, want true/false", first.Created, first.Updated)
	}
	firstRef := repo.sha("refs/heads/" + branch)
	if first.CommitHash != firstRef {
		t.Fatalf("first CommitHash = %q, ref = %q", first.CommitHash, firstRef)
	}

	second, err := CreateCleanupBranch(ctx, report, BranchOptions{
		RepoDir:       repo.dir,
		BranchName:    branch,
		CommitMessage: "second cleanup\n",
	})
	if err == nil {
		t.Fatalf("expected error for existing branch without force, got %+v", second)
	}
	if !strings.Contains(strings.ToLower(err.Error()), "already exists") {
		t.Errorf("error %q does not mention existing branch", err)
	}
	if second != nil {
		t.Errorf("result = %+v, want nil on error", second)
	}
	if got := repo.sha("refs/heads/" + branch); got != firstRef {
		t.Errorf("existing branch changed without force: %q -> %q", firstRef, got)
	}

	forced, err := CreateCleanupBranch(ctx, report, BranchOptions{
		RepoDir:       repo.dir,
		BranchName:    branch,
		Force:         true,
		CommitMessage: "second cleanup\n",
	})
	if err != nil {
		t.Fatalf("forced CreateCleanupBranch: %v", err)
	}
	if forced.Created || !forced.Updated {
		t.Errorf("forced Created/Updated = %v/%v, want false/true", forced.Created, forced.Updated)
	}
	if forced.CommitHash == "" || forced.CommitHash == firstRef {
		t.Errorf("forced CommitHash = %q, want new commit different from %q", forced.CommitHash, firstRef)
	}
	if got := repo.sha("refs/heads/" + branch); got != forced.CommitHash {
		t.Errorf("ref = %q, want forced commit %q", got, forced.CommitHash)
	}
	parent := strings.TrimSpace(string(cleanupMustGit(t, repo.dir, "rev-parse", branch+"^1")))
	if parent != report.TestCommit {
		t.Errorf("forced commit parent = %q, want %q", parent, report.TestCommit)
	}
}

func TestCreateCleanupBranchExcludePaths(t *testing.T) {
	ctx := context.Background()

	t.Run("exclude reset path", func(t *testing.T) {
		repo, report := newCleanupFixture(t)
		const branch = "cleanup/exclude-reset"
		res, err := CreateCleanupBranch(ctx, report, BranchOptions{
			RepoDir:      repo.dir,
			BranchName:   branch,
			ExcludePaths: []string{"a.txt"},
		})
		if err != nil {
			t.Fatalf("CreateCleanupBranch: %v", err)
		}
		if !res.Created {
			t.Errorf("Created = false, want true")
		}
		if res.ResetFiles == nil || len(res.ResetFiles) != 0 {
			t.Errorf("ResetFiles = %#v, want empty non-nil slice", res.ResetFiles)
		}
		if !reflect.DeepEqual(res.DeletedFiles, []string{"new.txt"}) {
			t.Errorf("DeletedFiles = %v, want [new.txt]", res.DeletedFiles)
		}
		cleanupAssertBlob(t, repo.dir, branch, "a.txt", "test a\n")
		if _, ok := cleanupBlobAt(t, repo.dir, branch, "new.txt"); ok {
			t.Errorf("new.txt must be deleted from %s", branch)
		}
	})

	t.Run("exclude delete path", func(t *testing.T) {
		repo, report := newCleanupFixture(t)
		const branch = "cleanup/exclude-delete"
		res, err := CreateCleanupBranch(ctx, report, BranchOptions{
			RepoDir:      repo.dir,
			BranchName:   branch,
			ExcludePaths: []string{"new.txt"},
		})
		if err != nil {
			t.Fatalf("CreateCleanupBranch: %v", err)
		}
		if !res.Created {
			t.Errorf("Created = false, want true")
		}
		if !reflect.DeepEqual(res.ResetFiles, []string{"a.txt"}) {
			t.Errorf("ResetFiles = %v, want [a.txt]", res.ResetFiles)
		}
		if res.DeletedFiles == nil || len(res.DeletedFiles) != 0 {
			t.Errorf("DeletedFiles = %#v, want empty non-nil slice", res.DeletedFiles)
		}
		cleanupAssertBlob(t, repo.dir, branch, "a.txt", "master a\n")
		cleanupAssertBlob(t, repo.dir, branch, "new.txt", "new in test\n")
	})

	t.Run("exclude all candidates", func(t *testing.T) {
		repo, report := newCleanupFixture(t)
		const branch = "cleanup/exclude-all"
		res, err := CreateCleanupBranch(ctx, report, BranchOptions{
			RepoDir:      repo.dir,
			BranchName:   branch,
			ExcludePaths: []string{"a.txt", "new.txt"},
		})
		if err != nil {
			t.Fatalf("CreateCleanupBranch: %v", err)
		}
		if res.Created || res.Updated {
			t.Errorf("Created/Updated = %v/%v, want false/false", res.Created, res.Updated)
		}
		if res.CommitHash != "" {
			t.Errorf("CommitHash = %q, want empty", res.CommitHash)
		}
		if res.BranchName != branch {
			t.Errorf("BranchName = %q, want %q", res.BranchName, branch)
		}
		if res.BaseCommit != report.TestCommit {
			t.Errorf("BaseCommit = %q, want %q", res.BaseCommit, report.TestCommit)
		}
		if res.ResetFiles == nil || len(res.ResetFiles) != 0 {
			t.Errorf("ResetFiles = %#v, want empty non-nil slice", res.ResetFiles)
		}
		if res.DeletedFiles == nil || len(res.DeletedFiles) != 0 {
			t.Errorf("DeletedFiles = %#v, want empty non-nil slice", res.DeletedFiles)
		}
		if _, err := cleanupGitRaw(t, repo.dir, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch); err == nil {
			t.Errorf("ref refs/heads/%s must not be created", branch)
		}
	})
}

func TestCreateCleanupBranchIssueFilter(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()

	repo.write("clean-reset.txt", "master clean reset\n")
	repo.write("shared.txt", "master shared\n")
	repo.commit("master base")

	repo.git("checkout", "-b", "TEST")
	repo.write("clean-reset.txt", "test clean reset\n")
	repo.commit("NAV-1 clean reset")
	repo.write("clean-new.txt", "clean new\n")
	repo.commit("NAV-1 clean new")
	repo.write("shared.txt", "test shared\n")
	repo.commit("NAV-1 shared change")
	repo.write("shared.txt", "test shared active\n")
	repo.commit("NAV-9 active change")

	fetcher := newFakeFetcher(
		foundIssue("NAV-1", "Closed", "done"),
		foundIssue("NAV-9", "In Progress", "active"),
	)
	report, err := Audit(ctx, Options{
		RepoDir:     repo.dir,
		MasterRef:   "master",
		TestRef:     "TEST",
		IssueFilter: "NAV-1",
		Fetcher:     fetcher,
	})
	if err != nil {
		t.Fatalf("Audit: %v", err)
	}
	if report.IssueFilter != "NAV-1" {
		t.Fatalf("IssueFilter = %q, want NAV-1", report.IssueFilter)
	}
	if role := findFile(t, report, "clean-reset.txt").IssueRole; role != "clean" {
		t.Errorf("clean-reset.txt IssueRole = %q, want clean", role)
	}
	if role := findFile(t, report, "clean-new.txt").IssueRole; role != "clean" {
		t.Errorf("clean-new.txt IssueRole = %q, want clean", role)
	}
	shared := findFile(t, report, "shared.txt")
	if shared.IssueRole != "shared" {
		t.Errorf("shared.txt IssueRole = %q, want shared", shared.IssueRole)
	}
	if shared.Bucket != BucketMixed {
		t.Errorf("shared.txt Bucket = %q, want %q", shared.Bucket, BucketMixed)
	}

	const branch = "cleanup/filter"
	res, err := CreateCleanupBranch(ctx, report, BranchOptions{
		RepoDir:    repo.dir,
		BranchName: branch,
	})
	if err != nil {
		t.Fatalf("CreateCleanupBranch: %v", err)
	}
	if !res.Created {
		t.Errorf("Created = false, want true")
	}
	if !reflect.DeepEqual(res.ResetFiles, []string{"clean-reset.txt"}) {
		t.Errorf("ResetFiles = %v, want [clean-reset.txt]", res.ResetFiles)
	}
	if !reflect.DeepEqual(res.DeletedFiles, []string{"clean-new.txt"}) {
		t.Errorf("DeletedFiles = %v, want [clean-new.txt]", res.DeletedFiles)
	}
	cleanupAssertBlob(t, repo.dir, branch, "clean-reset.txt", "master clean reset\n")
	if _, ok := cleanupBlobAt(t, repo.dir, branch, "clean-new.txt"); ok {
		t.Errorf("clean-new.txt must be deleted from %s", branch)
	}
	cleanupAssertBlob(t, repo.dir, branch, "shared.txt", "test shared active\n")

	msg := string(cleanupMustGit(t, repo.dir, "log", "-1", "--format=%B", branch))
	for _, part := range []string{
		"chore(test): cleanup NAV-1 (2 clean files to master)",
		"Reset to master (1):",
		"Deleted from TEST (1):",
		"Inactive Jira issues:",
		"  NAV-1",
	} {
		if !strings.Contains(msg, part) {
			t.Errorf("commit message missing %q:\n%s", part, msg)
		}
	}
}

func TestCreateCleanupBranchValidation(t *testing.T) {
	repo, report := newCleanupFixture(t)
	ctx := context.Background()

	refsBefore := cleanupMustGit(t, repo.dir, "for-each-ref")
	headBefore := repo.sha("HEAD")

	for _, name := range []string{"", "   ", "bad..name", "bad name"} {
		res, err := CreateCleanupBranch(ctx, report, BranchOptions{
			RepoDir:    repo.dir,
			BranchName: name,
		})
		if err == nil {
			t.Errorf("branch name %q: expected error, got %+v", name, res)
		}
		if res != nil {
			t.Errorf("branch name %q: result = %+v, want nil", name, res)
		}
	}

	valid := BranchOptions{RepoDir: repo.dir, BranchName: "cleanup/ok"}
	if res, err := CreateCleanupBranch(ctx, nil, valid); err == nil || res != nil {
		t.Errorf("nil report: res=%+v err=%v, want nil result and error", res, err)
	}
	if res, err := CreateCleanupBranch(ctx, &Report{MasterCommit: report.MasterCommit}, valid); err == nil || res != nil {
		t.Errorf("missing test commit: res=%+v err=%v, want nil result and error", res, err)
	}
	if res, err := CreateCleanupBranch(ctx, &Report{TestCommit: report.TestCommit}, valid); err == nil || res != nil {
		t.Errorf("missing master commit: res=%+v err=%v, want nil result and error", res, err)
	}

	refsAfter := cleanupMustGit(t, repo.dir, "for-each-ref")
	if !bytes.Equal(refsBefore, refsAfter) {
		t.Errorf("refs changed on validation errors:\nbefore:\n%s\nafter:\n%s", refsBefore, refsAfter)
	}
	if headAfter := repo.sha("HEAD"); headAfter != headBefore {
		t.Errorf("HEAD changed on validation errors: %q -> %q", headBefore, headAfter)
	}
}

func TestSelectSafeCandidatesNilReport(t *testing.T) {
	reset, del := SelectSafeCandidates(nil)
	if reset == nil || del == nil {
		t.Fatalf("expected non-nil slices, got reset=%#v delete=%#v", reset, del)
	}
	if len(reset) != 0 || len(del) != 0 {
		t.Fatalf("expected empty slices, got reset=%v delete=%v", reset, del)
	}
}

func TestDefaultBranchCommitMessageLimitsAndIssues(t *testing.T) {
	paths := make([]string, 0, 60)
	for i := 0; i < 60; i++ {
		paths = append(paths, fmt.Sprintf("objects/file-%02d.txt", i))
	}
	report := &Report{MasterRef: "origin/master", TestRef: "origin/TEST"}
	msg := DefaultBranchCommitMessage(report, paths, nil)
	if !strings.Contains(msg, "chore(test): cleanup 60 safe files to origin/master") {
		t.Errorf("unexpected subject:\n%s", msg)
	}
	if !strings.Contains(msg, "... and 10 more") {
		t.Errorf("missing truncation marker:\n%s", msg)
	}
	if strings.Contains(msg, "objects/file-50.txt") {
		t.Errorf("path beyond limit must not be listed:\n%s", msg)
	}

	issuesReport := &Report{
		MasterRef: "origin/master",
		TestRef:   "origin/TEST",
		Files: []FileReport{
			{Path: "b.txt", InactiveIssues: []string{"NAV-2"}},
			{Path: "a.txt", InactiveIssues: []string{"NAV-1", "NAV-2"}},
			{Path: "c.txt", InactiveIssues: []string{"NAV-9"}},
		},
	}
	msg = DefaultBranchCommitMessage(issuesReport, []string{"a.txt", "b.txt"}, nil)
	if !strings.Contains(msg, "Reset to origin/master (2):") {
		t.Errorf("missing reset section:\n%s", msg)
	}
	if !strings.Contains(msg, "Inactive Jira issues:\n  NAV-1\n  NAV-2\n") {
		t.Errorf("inactive issues section not sorted/unique/limited to selected files:\n%s", msg)
	}
	if strings.Contains(msg, "NAV-9") {
		t.Errorf("unselected file issue must not be listed:\n%s", msg)
	}
}
