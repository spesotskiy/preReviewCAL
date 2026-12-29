package testaudit

import (
	"context"
	"reflect"
	"strings"
	"testing"
)

func TestBehindMaster(t *testing.T) {
	r := newTestRepo(t)
	r.write("f.txt", "base\n")
	baseHash := r.commit("base")
	r.git("branch", "TEST")

	r.write("f.txt", "master only\n")
	masterHash := r.commit("master change")

	report, err := Audit(context.Background(), Options{
		RepoDir:   r.dir,
		MasterRef: "master",
		TestRef:   "TEST",
	})
	if err != nil {
		t.Fatalf("Audit failed: %v", err)
	}
	if report.MasterCommit != masterHash {
		t.Errorf("MasterCommit = %q, want %q", report.MasterCommit, masterHash)
	}
	if report.TestCommit != baseHash {
		t.Errorf("TestCommit = %q, want %q", report.TestCommit, baseHash)
	}
	if len(report.Files) != 1 {
		t.Fatalf("expected 1 file, got %d", len(report.Files))
	}
	f := findFile(t, report, "f.txt")
	if len(f.Commits) != 0 {
		t.Errorf("Commits = %v, want empty", commitHashes(f.Commits))
	}
	if f.Bucket != BucketBehindMaster {
		t.Errorf("Bucket = %q, want %q", f.Bucket, BucketBehindMaster)
	}
	if f.Action != ActionResetToMaster {
		t.Errorf("Action = %q, want %q", f.Action, ActionResetToMaster)
	}
	if f.DiffStatus != "M" {
		t.Errorf("DiffStatus = %q, want M", f.DiffStatus)
	}
	if f.MasterBlob == "" || f.TestBlob == "" || f.MasterBlob == f.TestBlob {
		t.Errorf("unexpected blobs: master=%q test=%q", f.MasterBlob, f.TestBlob)
	}
	if f.MatchedMasterCommit != "" {
		t.Errorf("MatchedMasterCommit = %q, want empty", f.MatchedMasterCommit)
	}
	if report.Counts.BehindMaster != 1 || report.Counts.SafeToReset != 0 || report.Counts.InProgress != 0 || report.Counts.Mixed != 0 || report.Counts.Unknown != 0 {
		t.Errorf("unexpected counts: %+v", report.Counts)
	}
	if len(report.Issues) != 0 {
		t.Errorf("Issues = %v, want empty", report.Issues)
	}
}

func TestSafeToResetModifiedDeletedAndAdded(t *testing.T) {
	r := newTestRepo(t)
	r.write("mod.txt", "base\n")
	r.write("del.txt", "base\n")
	baseHash := r.commit("base")
	r.git("branch", "TEST")
	r.git("checkout", "TEST")

	r.write("mod.txt", "changed\n")
	c10 := r.commit("NAV-10: change mod")
	r.remove("del.txt")
	c11 := r.commit("NAV-11: delete del")
	r.write("add.txt", "new\n")
	c12 := r.commit("NAV-12: add add")

	report, err := Audit(context.Background(), Options{
		RepoDir:   r.dir,
		MasterRef: "master",
		TestRef:   "TEST",
		Fetcher: newFakeFetcher(
			foundIssue("NAV-10", "closed", "Change mod"),
			foundIssue("NAV-11", "CANCELLED", "Delete del"),
			foundIssue("NAV-12", "  Done  ", "Add add"),
		),
	})
	if err != nil {
		t.Fatalf("Audit failed: %v", err)
	}
	if len(report.Files) != 3 {
		t.Fatalf("expected 3 files, got %d", len(report.Files))
	}
	if report.Files[0].Path != "add.txt" || report.Files[1].Path != "del.txt" || report.Files[2].Path != "mod.txt" {
		t.Errorf("files not sorted by path: %q, %q, %q", report.Files[0].Path, report.Files[1].Path, report.Files[2].Path)
	}

	mod := findFile(t, report, "mod.txt")
	if mod.DiffStatus != "M" || mod.Bucket != BucketSafeToReset || mod.Action != ActionResetToMaster {
		t.Errorf("mod: status=%s bucket=%s action=%s", mod.DiffStatus, mod.Bucket, mod.Action)
	}
	if got := commitHashes(mod.Commits); !reflect.DeepEqual(got, []string{c10}) {
		t.Errorf("mod Commits = %v, want [%s]", got, c10)
	}
	if !reflect.DeepEqual(mod.InactiveIssues, []string{"NAV-10"}) {
		t.Errorf("mod InactiveIssues = %v, want [NAV-10]", mod.InactiveIssues)
	}
	if mod.MatchedMasterCommit != baseHash {
		t.Errorf("mod MatchedMasterCommit = %q, want %q", mod.MatchedMasterCommit, baseHash)
	}
	if mod.MasterBlob == "" || mod.TestBlob == "" {
		t.Errorf("mod blobs must be non-empty: master=%q test=%q", mod.MasterBlob, mod.TestBlob)
	}

	del := findFile(t, report, "del.txt")
	if del.DiffStatus != "D" || del.Bucket != BucketSafeToReset || del.Action != ActionResetToMaster {
		t.Errorf("del: status=%s bucket=%s action=%s", del.DiffStatus, del.Bucket, del.Action)
	}
	if got := commitHashes(del.Commits); !reflect.DeepEqual(got, []string{c11}) {
		t.Errorf("del Commits = %v, want [%s]", got, c11)
	}
	if del.MasterBlob == "" || del.TestBlob != "" {
		t.Errorf("del blobs: master=%q test=%q", del.MasterBlob, del.TestBlob)
	}
	if del.MatchedMasterCommit != c10 {
		t.Errorf("del MatchedMasterCommit = %q, want %q", del.MatchedMasterCommit, c10)
	}
	if !reflect.DeepEqual(del.InactiveIssues, []string{"NAV-11"}) {
		t.Errorf("del InactiveIssues = %v, want [NAV-11]", del.InactiveIssues)
	}

	add := findFile(t, report, "add.txt")
	if add.DiffStatus != "A" || add.Bucket != BucketSafeToReset || add.Action != ActionDeleteFromTest {
		t.Errorf("add: status=%s bucket=%s action=%s", add.DiffStatus, add.Bucket, add.Action)
	}
	if got := commitHashes(add.Commits); !reflect.DeepEqual(got, []string{c12}) {
		t.Errorf("add Commits = %v, want [%s]", got, c12)
	}
	if add.MasterBlob != "" || add.TestBlob == "" {
		t.Errorf("add blobs: master=%q test=%q", add.MasterBlob, add.TestBlob)
	}
	if add.MatchedMasterCommit != c11 {
		t.Errorf("add MatchedMasterCommit = %q, want %q", add.MatchedMasterCommit, c11)
	}
	if !reflect.DeepEqual(add.InactiveIssues, []string{"NAV-12"}) {
		t.Errorf("add InactiveIssues = %v, want [NAV-12]", add.InactiveIssues)
	}
	if report.Counts.SafeToReset != 3 {
		t.Errorf("SafeToReset count = %d, want 3", report.Counts.SafeToReset)
	}
}

func TestInProgress(t *testing.T) {
	r := newTestRepo(t)
	r.write("f.txt", "base\n")
	baseHash := r.commit("base")
	r.git("branch", "TEST")
	r.git("checkout", "TEST")

	r.write("f.txt", "v2\n")
	c20 := r.commit("NAV-20: first")
	r.write("f.txt", "v3\n")
	c21 := r.commit("NAV-21: second")

	report, err := Audit(context.Background(), Options{
		RepoDir:   r.dir,
		MasterRef: "master",
		TestRef:   "TEST",
		Fetcher: newFakeFetcher(
			foundIssue("NAV-20", "In Progress", "First"),
			foundIssue("NAV-21", "Open", "Second"),
		),
	})
	if err != nil {
		t.Fatalf("Audit failed: %v", err)
	}
	f := findFile(t, report, "f.txt")
	if f.Bucket != BucketInProgress {
		t.Errorf("Bucket = %q, want %q", f.Bucket, BucketInProgress)
	}
	if f.Action != ActionKeep {
		t.Errorf("Action = %q, want %q", f.Action, ActionKeep)
	}
	if got := commitHashes(f.Commits); !reflect.DeepEqual(got, []string{c21, c20}) {
		t.Errorf("Commits = %v, want newest-first [%s %s]", got, c21, c20)
	}
	if !reflect.DeepEqual(f.Commits[0].IssueKeys, []string{"NAV-21"}) || !reflect.DeepEqual(f.Commits[1].IssueKeys, []string{"NAV-20"}) {
		t.Errorf("unexpected commit issue keys: %+v", f.Commits)
	}
	if !reflect.DeepEqual(f.ActiveIssues, []string{"NAV-20", "NAV-21"}) {
		t.Errorf("ActiveIssues = %v, want [NAV-20 NAV-21]", f.ActiveIssues)
	}
	if len(f.InactiveIssues) != 0 || len(f.MissingIssues) != 0 || len(f.UnattributedCommits) != 0 {
		t.Errorf("unexpected inactive/missing/unattributed: inactive=%v missing=%v unattributed=%v", f.InactiveIssues, f.MissingIssues, f.UnattributedCommits)
	}
	if f.MatchedMasterCommit != baseHash {
		t.Errorf("MatchedMasterCommit = %q, want %q", f.MatchedMasterCommit, baseHash)
	}
}

func TestMixed(t *testing.T) {
	r := newTestRepo(t)
	r.write("f.txt", "base\n")
	baseHash := r.commit("base")
	r.git("branch", "TEST")
	r.git("checkout", "TEST")

	r.write("f.txt", "v2\n")
	c30 := r.commit("NAV-30: done work")
	r.write("f.txt", "v3\n")
	c31 := r.commit("NAV-31: active work")

	report, err := Audit(context.Background(), Options{
		RepoDir:   r.dir,
		MasterRef: "master",
		TestRef:   "TEST",
		Fetcher: newFakeFetcher(
			foundIssue("NAV-30", "Closed", "Done work"),
			foundIssue("NAV-31", "In Progress", "Active work"),
		),
	})
	if err != nil {
		t.Fatalf("Audit failed: %v", err)
	}
	f := findFile(t, report, "f.txt")
	if f.Bucket != BucketMixed {
		t.Errorf("Bucket = %q, want %q", f.Bucket, BucketMixed)
	}
	if f.Action != ActionKeep {
		t.Errorf("Action = %q, want %q", f.Action, ActionKeep)
	}
	if !reflect.DeepEqual(f.ActiveIssues, []string{"NAV-31"}) {
		t.Errorf("ActiveIssues = %v, want [NAV-31]", f.ActiveIssues)
	}
	if !reflect.DeepEqual(f.InactiveIssues, []string{"NAV-30"}) {
		t.Errorf("InactiveIssues = %v, want [NAV-30]", f.InactiveIssues)
	}
	if got := commitHashes(f.Commits); !reflect.DeepEqual(got, []string{c31, c30}) {
		t.Errorf("Commits = %v, want [%s %s]", got, c31, c30)
	}
	if f.MatchedMasterCommit != baseHash {
		t.Errorf("MatchedMasterCommit = %q, want %q", f.MatchedMasterCommit, baseHash)
	}
}

func TestUnknown(t *testing.T) {
	t.Run("unattributed commit", func(t *testing.T) {
		r := newTestRepo(t)
		r.write("f.txt", "base\n")
		r.commit("base")
		r.git("branch", "TEST")
		r.git("checkout", "TEST")
		r.write("f.txt", "dirty\n")
		dirtyHash := r.commit("dirty hack without key")

		report, err := Audit(context.Background(), Options{
			RepoDir:   r.dir,
			MasterRef: "master",
			TestRef:   "TEST",
			Fetcher:   newFakeFetcher(),
		})
		if err != nil {
			t.Fatalf("Audit failed: %v", err)
		}
		f := findFile(t, report, "f.txt")
		if f.Bucket != BucketUnknown || f.Action != ActionReview {
			t.Errorf("bucket=%s action=%s, want unknown/review", f.Bucket, f.Action)
		}
		if len(f.UnattributedCommits) != 1 {
			t.Fatalf("UnattributedCommits len = %d, want 1", len(f.UnattributedCommits))
		}
		u := f.UnattributedCommits[0]
		if u.Hash != dirtyHash {
			t.Errorf("Unattributed hash = %q, want %q", u.Hash, dirtyHash)
		}
		if u.Author != "Test Author" {
			t.Errorf("Unattributed author = %q, want Test Author", u.Author)
		}
		if u.Subject != "dirty hack without key" {
			t.Errorf("Unattributed subject = %q, want dirty hack without key", u.Subject)
		}
		if u.Date == "" {
			t.Errorf("Unattributed date must not be empty")
		}
		if len(f.ActiveIssues) != 0 || len(f.InactiveIssues) != 0 || len(f.MissingIssues) != 0 {
			t.Errorf("unexpected issue lists: active=%v inactive=%v missing=%v", f.ActiveIssues, f.InactiveIssues, f.MissingIssues)
		}
	})

	t.Run("missing jira key", func(t *testing.T) {
		r := newTestRepo(t)
		r.write("f.txt", "base\n")
		r.commit("base")
		r.git("branch", "TEST")
		r.git("checkout", "TEST")
		r.write("f.txt", "v2\n")
		c := r.commit("NAV-99: typo key")

		report, err := Audit(context.Background(), Options{
			RepoDir:   r.dir,
			MasterRef: "master",
			TestRef:   "TEST",
			Fetcher:   newFakeFetcher(),
		})
		if err != nil {
			t.Fatalf("Audit failed: %v", err)
		}
		f := findFile(t, report, "f.txt")
		if f.Bucket != BucketUnknown || f.Action != ActionReview {
			t.Errorf("bucket=%s action=%s, want unknown/review", f.Bucket, f.Action)
		}
		if !reflect.DeepEqual(f.MissingIssues, []string{"NAV-99"}) {
			t.Errorf("MissingIssues = %v, want [NAV-99]", f.MissingIssues)
		}
		if len(f.UnattributedCommits) != 0 {
			t.Errorf("UnattributedCommits = %v, want empty", f.UnattributedCommits)
		}
		if got := commitHashes(f.Commits); !reflect.DeepEqual(got, []string{c}) {
			t.Errorf("Commits = %v, want [%s]", got, c)
		}
		if info, ok := report.Issues["NAV-99"]; !ok || info.Found || info.Key != "NAV-99" {
			t.Errorf("Issues[NAV-99] = %+v (ok=%v), want missing info", info, ok)
		}
	})

	t.Run("active issue plus unattributed commit stays unknown", func(t *testing.T) {
		r := newTestRepo(t)
		r.write("f.txt", "base\n")
		baseHash := r.commit("base")
		r.git("branch", "TEST")
		r.git("checkout", "TEST")
		r.write("f.txt", "v2\n")
		c40 := r.commit("NAV-40: active work")
		r.write("f.txt", "v3\n")
		dirty := r.commit("dirty change")

		report, err := Audit(context.Background(), Options{
			RepoDir:   r.dir,
			MasterRef: "master",
			TestRef:   "TEST",
			Fetcher:   newFakeFetcher(foundIssue("NAV-40", "In Progress", "Active")),
		})
		if err != nil {
			t.Fatalf("Audit failed: %v", err)
		}
		f := findFile(t, report, "f.txt")
		if f.Bucket != BucketUnknown {
			t.Errorf("Bucket = %q, want %q", f.Bucket, BucketUnknown)
		}
		if f.Action != ActionReview {
			t.Errorf("Action = %q, want %q", f.Action, ActionReview)
		}
		if !reflect.DeepEqual(f.ActiveIssues, []string{"NAV-40"}) {
			t.Errorf("ActiveIssues = %v, want [NAV-40]", f.ActiveIssues)
		}
		if got := commitHashes(f.Commits); !reflect.DeepEqual(got, []string{dirty, c40}) {
			t.Errorf("Commits = %v, want [%s %s]", got, dirty, c40)
		}
		if len(f.UnattributedCommits) != 1 || f.UnattributedCommits[0].Hash != dirty {
			t.Errorf("UnattributedCommits = %+v, want [%s]", f.UnattributedCommits, dirty)
		}
		if f.MatchedMasterCommit != baseHash {
			t.Errorf("MatchedMasterCommit = %q, want %q", f.MatchedMasterCommit, baseHash)
		}
	})

	t.Run("found issue with empty status", func(t *testing.T) {
		r := newTestRepo(t)
		r.write("f.txt", "base\n")
		r.commit("base")
		r.git("branch", "TEST")
		r.git("checkout", "TEST")
		r.write("f.txt", "v2\n")
		r.commit("NAV-41: empty status")

		report, err := Audit(context.Background(), Options{
			RepoDir:   r.dir,
			MasterRef: "master",
			TestRef:   "TEST",
			Fetcher:   newFakeFetcher(foundIssue("NAV-41", "", "No status")),
		})
		if err != nil {
			t.Fatalf("Audit failed: %v", err)
		}
		f := findFile(t, report, "f.txt")
		if f.Bucket != BucketUnknown || f.Action != ActionReview {
			t.Errorf("bucket=%s action=%s, want unknown/review", f.Bucket, f.Action)
		}
		if !reflect.DeepEqual(f.MissingIssues, []string{"NAV-41"}) {
			t.Errorf("MissingIssues = %v, want [NAV-41]", f.MissingIssues)
		}
		if len(f.ActiveIssues) != 0 || len(f.InactiveIssues) != 0 {
			t.Errorf("active=%v inactive=%v, want both empty", f.ActiveIssues, f.InactiveIssues)
		}
	})
}

func TestIssueFilter(t *testing.T) {
	r := newTestRepo(t)
	r.write("f_clean.txt", "c0\n")
	r.write("f_shared.txt", "s0\n")
	r.write("f_unknown.txt", "u0\n")
	r.write("f_other.txt", "o0\n")
	r.commit("base")
	r.git("branch", "TEST")
	r.git("checkout", "TEST")

	r.write("f_clean.txt", "c1\n")
	r.commit("NAV-999: legacy done")
	r.write("f_clean.txt", "c2\n")
	cClean := r.commit("NAV-123: clean change")
	r.write("f_shared.txt", "s1\n")
	cShared := r.commit("NAV-123: shared change")
	r.write("f_shared.txt", "s2\n")
	r.commit("NAV-124: active other")
	r.write("f_unknown.txt", "u1\n")
	cUnknown := r.commit("NAV-123: unknown change")
	r.write("f_unknown.txt", "u2\n")
	dirtyHash := r.commit("dirty no key")
	r.write("f_other.txt", "o1\n")
	r.commit("NAV-125: unrelated")

	report, err := Audit(context.Background(), Options{
		RepoDir:     r.dir,
		MasterRef:   "master",
		TestRef:     "TEST",
		IssueFilter: "nav-123",
		Fetcher: newFakeFetcher(
			foundIssue("NAV-123", "In Progress", "Filtered task"),
			foundIssue("NAV-999", "Done", "Legacy"),
			foundIssue("NAV-124", "Open", "Other active"),
			foundIssue("NAV-125", "Closed", "Unrelated"),
		),
	})
	if err != nil {
		t.Fatalf("Audit failed: %v", err)
	}
	if report.IssueFilter != "NAV-123" {
		t.Errorf("IssueFilter = %q, want NAV-123", report.IssueFilter)
	}
	if len(report.Files) != 3 || report.TotalFiles != 3 {
		paths := make([]string, 0, len(report.Files))
		for _, f := range report.Files {
			paths = append(paths, f.Path)
		}
		t.Fatalf("expected 3 filtered files, got len=%d total=%d paths=%v", len(report.Files), report.TotalFiles, paths)
	}
	if report.Files[0].Path != "f_clean.txt" || report.Files[1].Path != "f_shared.txt" || report.Files[2].Path != "f_unknown.txt" {
		t.Errorf("unexpected filtered file order: %q, %q, %q", report.Files[0].Path, report.Files[1].Path, report.Files[2].Path)
	}
	for _, key := range []string{"NAV-123", "NAV-999", "NAV-124", "NAV-125"} {
		if _, ok := report.Issues[key]; !ok {
			t.Errorf("Issues missing %s", key)
		}
	}

	clean := findFile(t, report, "f_clean.txt")
	if clean.IssueRole != "clean" {
		t.Errorf("f_clean IssueRole = %q, want clean", clean.IssueRole)
	}
	if got := commitHashes(clean.IssueCommits); !reflect.DeepEqual(got, []string{cClean}) {
		t.Errorf("f_clean IssueCommits = %v, want [%s]", got, cClean)
	}
	if !reflect.DeepEqual(clean.ActiveIssues, []string{"NAV-123"}) {
		t.Errorf("f_clean ActiveIssues = %v, want [NAV-123]", clean.ActiveIssues)
	}
	if !reflect.DeepEqual(clean.InactiveIssues, []string{"NAV-999"}) {
		t.Errorf("f_clean InactiveIssues = %v, want [NAV-999]", clean.InactiveIssues)
	}
	if clean.Bucket != BucketMixed || clean.Action != ActionKeep {
		t.Errorf("f_clean bucket=%s action=%s, want mixed/keep", clean.Bucket, clean.Action)
	}

	shared := findFile(t, report, "f_shared.txt")
	if shared.IssueRole != "shared" {
		t.Errorf("f_shared IssueRole = %q, want shared", shared.IssueRole)
	}
	if got := commitHashes(shared.IssueCommits); !reflect.DeepEqual(got, []string{cShared}) {
		t.Errorf("f_shared IssueCommits = %v, want [%s]", got, cShared)
	}
	if !reflect.DeepEqual(shared.ActiveIssues, []string{"NAV-123", "NAV-124"}) {
		t.Errorf("f_shared ActiveIssues = %v, want [NAV-123 NAV-124]", shared.ActiveIssues)
	}
	if shared.Bucket != BucketInProgress || shared.Action != ActionKeep {
		t.Errorf("f_shared bucket=%s action=%s, want in_progress/keep", shared.Bucket, shared.Action)
	}

	unknown := findFile(t, report, "f_unknown.txt")
	if unknown.IssueRole != "shared" {
		t.Errorf("f_unknown IssueRole = %q, want shared", unknown.IssueRole)
	}
	if got := commitHashes(unknown.IssueCommits); !reflect.DeepEqual(got, []string{cUnknown}) {
		t.Errorf("f_unknown IssueCommits = %v, want [%s]", got, cUnknown)
	}
	if got := commitHashes(unknown.UnattributedCommits); !reflect.DeepEqual(got, []string{dirtyHash}) {
		t.Errorf("f_unknown UnattributedCommits = %v, want [%s]", got, dirtyHash)
	}
	if unknown.Bucket != BucketUnknown || unknown.Action != ActionReview {
		t.Errorf("f_unknown bucket=%s action=%s, want unknown/review", unknown.Bucket, unknown.Action)
	}

	if report.Counts != (SummaryCounts{BehindMaster: 0, SafeToReset: 0, InProgress: 1, Mixed: 1, Unknown: 1}) {
		t.Errorf("unexpected counts: %+v", report.Counts)
	}
}

func TestAuditDefaultsErrorsAndInactiveOverride(t *testing.T) {
	r := newTestRepo(t)
	r.write("f.txt", "base\n")
	r.commit("base")
	r.git("branch", "TEST")
	r.git("checkout", "TEST")
	r.write("f.txt", "v2\n")
	r.commit("NAV-60: custom status")
	r.git("update-ref", "refs/remotes/origin/master", "master")
	r.git("update-ref", "refs/remotes/origin/TEST", "TEST")

	t.Run("default refs and custom inactive statuses", func(t *testing.T) {
		report, err := Audit(context.Background(), Options{
			RepoDir:          r.dir,
			InactiveStatuses: []string{"On Hold"},
			Fetcher:          newFakeFetcher(foundIssue("NAV-60", "on hold", "Custom")),
		})
		if err != nil {
			t.Fatalf("Audit failed: %v", err)
		}
		if report.MasterRef != "origin/master" || report.TestRef != "origin/TEST" {
			t.Errorf("refs = %q %q, want origin/master origin/TEST", report.MasterRef, report.TestRef)
		}
		f := findFile(t, report, "f.txt")
		if f.Bucket != BucketSafeToReset {
			t.Errorf("Bucket = %q, want safe_to_reset with custom inactive status", f.Bucket)
		}
		if !reflect.DeepEqual(f.InactiveIssues, []string{"NAV-60"}) {
			t.Errorf("InactiveIssues = %v, want [NAV-60]", f.InactiveIssues)
		}
	})

	t.Run("override replaces defaults", func(t *testing.T) {
		report, err := Audit(context.Background(), Options{
			RepoDir:          r.dir,
			InactiveStatuses: []string{"On Hold"},
			Fetcher:          newFakeFetcher(foundIssue("NAV-60", "Closed", "Default inactive")),
		})
		if err != nil {
			t.Fatalf("Audit failed: %v", err)
		}
		f := findFile(t, report, "f.txt")
		if f.Bucket != BucketInProgress {
			t.Errorf("Bucket = %q, want in_progress because override replaces defaults", f.Bucket)
		}
	})

	t.Run("fetcher is required when keys exist", func(t *testing.T) {
		_, err := Audit(context.Background(), Options{
			RepoDir:   r.dir,
			MasterRef: "master",
			TestRef:   "TEST",
		})
		if err == nil {
			t.Fatalf("expected error when Fetcher is nil and commits reference keys")
		}
		if !strings.Contains(err.Error(), "fetcher is required") {
			t.Errorf("unexpected error: %v", err)
		}
	})

	t.Run("missing ref reports clear error", func(t *testing.T) {
		_, err := Audit(context.Background(), Options{
			RepoDir:   r.dir,
			MasterRef: "origin/does-not-exist",
			TestRef:   "origin/TEST",
		})
		if err == nil {
			t.Fatalf("expected error for missing ref")
		}
		if !strings.Contains(err.Error(), "origin/does-not-exist") || !strings.Contains(err.Error(), "not found") {
			t.Errorf("unexpected error: %v", err)
		}
	})
}
