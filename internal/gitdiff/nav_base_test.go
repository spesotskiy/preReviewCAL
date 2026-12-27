package gitdiff

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func navBaseGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

func navBaseRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	navBaseGit(t, dir, "init", "-b", "master")
	navBaseGit(t, dir, "config", "user.name", "NAV Base Test")
	navBaseGit(t, dir, "config", "user.email", "navbase@example.com")
	navBaseGit(t, dir, "config", "core.autocrlf", "false")
	navBaseGit(t, dir, "config", "commit.gpgsign", "false")
	if err := os.WriteFile(filepath.Join(dir, "README"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	navBaseGit(t, dir, "add", "-A")
	navBaseGit(t, dir, "commit", "-m", "base")
	return dir
}

func TestListNavBaseRefsCatalogOrderAndFilter(t *testing.T) {
	ctx := context.Background()
	repo := navBaseRepo(t)
	navBaseGit(t, repo, "branch", "zeta")
	navBaseGit(t, repo, "branch", "A")
	// A local branch whose short name equals a remote-tracking name.
	navBaseGit(t, repo, "branch", "origin/main")
	navBaseGit(t, repo, "tag", "main")
	navBaseGit(t, repo, "tag", "v1")
	navBaseGit(t, repo, "update-ref", "refs/remotes/origin/main", "HEAD")
	navBaseGit(t, repo, "update-ref", "refs/remotes/origin/feature", "HEAD")
	navBaseGit(t, repo, "update-ref", "refs/remotes/upstream/main", "HEAD")
	navBaseGit(t, repo, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")

	got, err := ListNavBaseRefs(ctx, repo)
	if err != nil {
		t.Fatal(err)
	}
	want := []NavBaseRef{
		{Ref: "refs/heads/A", Name: "A"},
		{Ref: "refs/heads/master", Name: "master"},
		{Ref: "refs/heads/origin/main", Name: "origin/main"},
		{Ref: "refs/heads/zeta", Name: "zeta"},
		{Ref: "refs/remotes/origin/feature", Name: "origin/feature", Remote: true},
		{Ref: "refs/remotes/origin/main", Name: "origin/main", Remote: true},
		{Ref: "refs/remotes/upstream/main", Name: "upstream/main", Remote: true},
	}
	if !reflect.DeepEqual(got.Branches, want) {
		t.Fatalf("branches = %+v\nwant %+v", got.Branches, want)
	}
	if got.AutoRef != "origin/main" {
		t.Fatalf("AutoRef = %q, want origin/main", got.AutoRef)
	}
}

func TestListNavBaseRefsAutoRefMatchesDetector(t *testing.T) {
	ctx := context.Background()
	repo := navBaseRepo(t)
	navBaseGit(t, repo, "branch", "master-copy")

	check := func(wantAuto string) {
		t.Helper()
		list, err := ListNavBaseRefs(ctx, repo)
		if err != nil {
			t.Fatal(err)
		}
		name, _, detectErr := detectNavBaseRef(ctx, repo)
		if list.AutoRef != wantAuto {
			t.Fatalf("AutoRef = %q, want %q", list.AutoRef, wantAuto)
		}
		if wantAuto == "" && detectErr == nil {
			t.Fatalf("detector accepted an ambiguous base as %q", name)
		}
		if wantAuto != "" && (detectErr != nil || name != wantAuto) {
			t.Fatalf("detector = %q, %v; want %q", name, detectErr, wantAuto)
		}
	}
	check("master")
	// Without remote metadata, main and master are both candidates and nothing is chosen.
	navBaseGit(t, repo, "branch", "main")
	check("")
	navBaseGit(t, repo, "update-ref", "-d", "refs/heads/main")
	navBaseGit(t, repo, "update-ref", "refs/remotes/origin/main", "HEAD")
	navBaseGit(t, repo, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	check("origin/main")
}

func TestNavBaseFullRefResolvesLikeGit(t *testing.T) {
	ctx := context.Background()
	repo := navBaseRepo(t)
	sha := navBaseGit(t, repo, "rev-parse", "HEAD")
	navBaseGit(t, repo, "branch", "A")
	navBaseGit(t, repo, "tag", "main")
	navBaseGit(t, repo, "update-ref", "refs/remotes/origin/release", "HEAD")
	navBaseGit(t, repo, "update-ref", "refs/remotes/origin/main", "HEAD")
	navBaseGit(t, repo, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")

	cases := []struct{ ref, want string }{
		{"A", "refs/heads/A"},
		{"refs/heads/A", "refs/heads/A"},
		{"origin/release", "refs/remotes/origin/release"},
		{"refs/remotes/origin/release", "refs/remotes/origin/release"},
		// Git resolves a bare "main" to the tag before the branch, and so does NAV Sync.
		{"main", "refs/tags/main"},
		{sha, ""},
		{"", "refs/remotes/origin/main"},
	}
	for _, tc := range cases {
		_, got, err := resolveNavBase(ctx, repo, tc.ref)
		if err != nil || got != tc.want {
			t.Fatalf("resolveNavBase(%q) = %q, %v; want %q", tc.ref, got, err, tc.want)
		}
	}
	if _, _, err := resolveNavBase(ctx, repo, "no-such-branch"); !errors.Is(err, ErrNavBaseRef) {
		t.Fatalf("missing explicit ref: %v, want ErrNavBaseRef", err)
	}
	if _, _, err := resolveNavBase(ctx, repo, "-A"); err == nil || errors.Is(err, ErrNavBaseRef) {
		t.Fatalf("option-like ref: %v, want a validation error", err)
	}
}

func TestListNavBaseRefsIsReadOnly(t *testing.T) {
	ctx := context.Background()
	repo := navBaseRepo(t)
	navBaseGit(t, repo, "branch", "A")
	navBaseGit(t, repo, "update-ref", "refs/remotes/origin/main", "HEAD")
	navBaseGit(t, repo, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	gitDir := filepath.Join(repo, ".git")
	snapshot := func() string {
		t.Helper()
		var b bytes.Buffer
		for _, name := range []string{"index", "HEAD", "config", "packed-refs"} {
			data, err := os.ReadFile(filepath.Join(gitDir, name))
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				t.Fatal(err)
			}
			b.WriteString(name + "=")
			b.Write(data)
			b.WriteByte(0)
		}
		b.WriteString(navBaseGit(t, repo, "for-each-ref"))
		return b.String()
	}
	before := snapshot()
	if _, err := ListNavBaseRefs(ctx, repo); err != nil {
		t.Fatal(err)
	}
	if _, _, err := resolveNavBase(ctx, repo, "A"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := resolveNavBase(ctx, repo, ""); err != nil {
		t.Fatal(err)
	}
	if after := snapshot(); after != before {
		t.Fatalf("read-only catalog changed repository state:\nbefore %q\nafter  %q", before, after)
	}
}

func TestListNavBaseRefsRejectsNonRepository(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	got, err := ListNavBaseRefs(context.Background(), dir)
	if err == nil {
		t.Fatalf("ListNavBaseRefs(non-repository) = %+v, want an error", got)
	}
	if got.Branches != nil || got.AutoRef != "" {
		t.Fatalf("partial catalog on error: %+v", got)
	}
}
