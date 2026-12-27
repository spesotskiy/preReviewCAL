package gitdiff

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"prereviewcal/internal/config"
)

// NavGitIdentity pins the repository metadata and revisions for a NAV Sync call.
type NavGitIdentity struct {
	Root         string
	Branch       string
	HeadSHA      string
	BaseRef      string
	BaseFullRef  string
	BaseTipSHA   string
	MergeBaseSHA string
}

// ReadNavIdentity resolves the repository root, current branch, HEAD, base ref,
// base tip commit, and merge-base without traversing repository trees.
// It uses read-only git queries with GIT_OPTIONAL_LOCKS=0.
func ReadNavIdentity(ctx context.Context, workspace, baseRef string) (NavGitIdentity, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return NavGitIdentity{}, err
	}
	if strings.TrimSpace(workspace) == "" {
		return NavGitIdentity{}, fmt.Errorf("nav git: workspace is required")
	}

	// Resolve repository root and HEAD commit in a single git invocation.
	out, err := runNavGit(ctx, workspace, "rev-parse", "--show-toplevel", "--verify", "HEAD^{commit}")
	if err != nil {
		return NavGitIdentity{}, fmt.Errorf("nav git identity: %w", err)
	}
	lines := splitNonEmptyLines(string(out))
	if len(lines) < 2 {
		return NavGitIdentity{}, fmt.Errorf("nav git identity: unexpected rev-parse output")
	}
	root, err := canonicalNavPath(lines[0])
	if err != nil {
		return NavGitIdentity{}, fmt.Errorf("canonical git root: %w", err)
	}
	headSHA := lines[1]
	if !isNavHexSHA(headSHA) {
		return NavGitIdentity{}, fmt.Errorf("nav git identity: invalid HEAD commit %q", headSHA)
	}

	branch, err := readNavBranch(ctx, root)
	if err != nil {
		return NavGitIdentity{}, err
	}

	displayBase, fullBase, err := resolveNavBase(ctx, root, baseRef)
	if err != nil {
		return NavGitIdentity{}, err
	}
	lookup := fullBase
	if lookup == "" {
		lookup = displayBase
	}
	baseTipSHA, err := resolveNavCommit(ctx, root, lookup)
	if err != nil {
		return NavGitIdentity{}, fmt.Errorf("%w %q: %w", ErrNavBaseRef, displayBase, err)
	}
	mergeBaseSHA, err := resolveNavMergeBase(ctx, root, headSHA, baseTipSHA)
	if err != nil {
		return NavGitIdentity{}, err
	}

	return NavGitIdentity{
		Root:         root,
		Branch:       branch,
		HeadSHA:      headSHA,
		BaseRef:      displayBase,
		BaseFullRef:  fullBase,
		BaseTipSHA:   baseTipSHA,
		MergeBaseSHA: mergeBaseSHA,
	}, nil
}

// ListNavBranchFiles returns sorted relative slash paths of NAV object files
// changed relative to mergeBaseSHA (committed, staged, or unstaged) plus
// non-ignored untracked object files. It runs two read-only git commands.
func ListNavBranchFiles(ctx context.Context, root, mergeBaseSHA string, naming config.FileNamingConfig) ([]string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !isNavHexSHA(mergeBaseSHA) {
		return nil, fmt.Errorf("invalid merge-base commit id %q", mergeBaseSHA)
	}
	diffOut, err := runNavGit(ctx, root, "diff", "-z", "--no-ext-diff", "--no-renames", "--name-only", mergeBaseSHA, "--")
	if err != nil {
		return nil, fmt.Errorf("list branch changes: %w", err)
	}
	untrackedOut, err := runNavGit(ctx, root, "ls-files", "-z", "--others", "--exclude-standard")
	if err != nil {
		return nil, fmt.Errorf("list untracked files: %w", err)
	}

	seen := make(map[string]bool)
	var paths []string
	collect := func(raw []byte) error {
		for _, p := range strings.Split(string(raw), "\x00") {
			if p == "" || seen[p] {
				continue
			}
			if err := validateNavGitPath(p); err != nil {
				return err
			}
			if !naming.IsObjectFile(p) {
				continue
			}
			seen[p] = true
			paths = append(paths, p)
		}
		return nil
	}
	if err := collect(diffOut); err != nil {
		return nil, err
	}
	if err := collect(untrackedOut); err != nil {
		return nil, err
	}
	sort.Strings(paths)
	return paths, nil
}

// ListNavWorktreeFiles returns sorted relative slash paths of tracked and
// non-ignored untracked NAV object files in root.
func ListNavWorktreeFiles(ctx context.Context, root string, naming config.FileNamingConfig) ([]string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	out, err := runNavGit(ctx, root, "ls-files", "-z", "--cached", "--others", "--exclude-standard")
	if err != nil {
		return nil, fmt.Errorf("list worktree files: %w", err)
	}
	seen := make(map[string]bool)
	var paths []string
	for _, p := range strings.Split(string(out), "\x00") {
		if p == "" || seen[p] {
			continue
		}
		if err := validateNavGitPath(p); err != nil {
			return nil, err
		}
		if !naming.IsObjectFile(p) {
			continue
		}
		seen[p] = true
		paths = append(paths, p)
	}
	sort.Strings(paths)
	return paths, nil
}

// ListNavTreePaths returns sorted relative slash paths of NAV object files in
// the tree of commit.
func ListNavTreePaths(ctx context.Context, root, commit string, naming config.FileNamingConfig) ([]string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !isNavHexSHA(commit) {
		return nil, fmt.Errorf("invalid commit id %q", commit)
	}
	out, err := runNavGit(ctx, root, "ls-tree", "-r", "-z", "--name-only", commit)
	if err != nil {
		return nil, fmt.Errorf("list tree files: %w", err)
	}
	var paths []string
	for _, p := range strings.Split(string(out), "\x00") {
		if p == "" {
			continue
		}
		if err := validateNavGitPath(p); err != nil {
			return nil, err
		}
		if !naming.IsObjectFile(p) {
			continue
		}
		paths = append(paths, p)
	}
	sort.Strings(paths)
	return paths, nil
}

// ReadNavBaseBlobs reads the blob contents at commit for each relative path
// using a single persistent `git cat-file --batch` process. Paths absent from
// commit are omitted from the returned map without error.
func ReadNavBaseBlobs(ctx context.Context, root, commit string, paths []string) (map[string][]byte, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	out := make(map[string][]byte, len(paths))
	if len(paths) == 0 {
		return out, nil
	}
	if !isNavHexSHA(commit) {
		return nil, fmt.Errorf("invalid commit id %q", commit)
	}
	reader := &BlobReader{ctx: ctx, dir: root}
	defer reader.Close()
	for _, rel := range paths {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := validateNavGitPath(rel); err != nil {
			return nil, err
		}
		data, err := reader.Read(commit + ":" + rel)
		if err != nil {
			if errors.Is(err, ErrBlobMissing) {
				continue
			}
			return nil, fmt.Errorf("read base blob %s: %w", rel, err)
		}
		out[rel] = data
	}
	return out, nil
}

func navGitEnv() []string {
	env := os.Environ()
	out := make([]string, 0, len(env)+2)
	for _, kv := range env {
		key := kv
		if i := strings.IndexByte(kv, '='); i >= 0 {
			key = kv[:i]
		}
		if strings.EqualFold(key, "GIT_OPTIONAL_LOCKS") || strings.EqualFold(key, "GIT_TERMINAL_PROMPT") {
			continue
		}
		out = append(out, kv)
	}
	return append(out, "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0")
}

func navGitCommand(ctx context.Context, dir string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Env = navGitEnv()
	return cmd
}

func runNavGit(ctx context.Context, dir string, args ...string) ([]byte, error) {
	cmd := navGitCommand(ctx, dir, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			return nil, fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
		}
		return nil, fmt.Errorf("git %s: %w (%s)", strings.Join(args, " "), err, msg)
	}
	return stdout.Bytes(), nil
}

func readNavBranch(ctx context.Context, root string) (string, error) {
	cmd := navGitCommand(ctx, root, "symbolic-ref", "--quiet", "HEAD")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err == nil {
		return strings.TrimPrefix(strings.TrimRight(stdout.String(), "\r\n"), "refs/heads/"), nil
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return "", ctxErr
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 && strings.TrimSpace(stderr.String()) == "" {
		return "", nil
	}
	msg := strings.TrimSpace(stderr.String())
	if msg == "" {
		return "", fmt.Errorf("read git branch: %w", err)
	}
	return "", fmt.Errorf("read git branch: %w (%s)", err, msg)
}

func resolveNavCommit(ctx context.Context, root, ref string) (string, error) {
	args := []string{"rev-parse", "--verify", "--end-of-options", ref + "^{commit}"}
	if strings.HasPrefix(ref, "refs/heads/") || strings.HasPrefix(ref, "refs/remotes/") {
		// Exact branch verification prevents a tag from shadowing a deleted branch.
		args = []string{"show-ref", "--verify", "--hash", ref}
	}
	out, err := runNavGit(ctx, root, args...)
	if err != nil {
		return "", err
	}
	sha := strings.TrimRight(string(out), "\r\n")
	if !isNavHexSHA(sha) {
		return "", fmt.Errorf("git %s %q returned invalid commit id %q", args[0], ref, sha)
	}
	return sha, nil
}

func resolveNavMergeBase(ctx context.Context, root, headSHA, baseSHA string) (string, error) {
	out, err := runNavGit(ctx, root, "merge-base", headSHA, baseSHA)
	if err != nil {
		return "", fmt.Errorf("no common ancestor between HEAD %s and base %s: %w", headSHA, baseSHA, err)
	}
	sha := strings.TrimRight(string(out), "\r\n")
	if !isNavHexSHA(sha) {
		return "", fmt.Errorf("git merge-base returned invalid commit id %q", sha)
	}
	return sha, nil
}

func validateNavBaseRef(ref string) error {
	if ref == "" || strings.TrimSpace(ref) != ref {
		return fmt.Errorf("invalid base ref %q", ref)
	}
	return (config.NavSyncConfig{BaseRef: ref}).Validate()
}

func isNavHexSHA(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func canonicalNavPath(p string) (string, error) {
	abs, err := filepath.Abs(filepath.FromSlash(p))
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		return filepath.Clean(resolved), nil
	}
	return filepath.Clean(abs), nil
}

func validateNavGitPath(p string) error {
	if p == "" || strings.HasPrefix(p, "/") || strings.Contains(p, "\\") || strings.Contains(p, "\x00") {
		return fmt.Errorf("invalid git path %q", p)
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "" || seg == "." || seg == ".." || strings.EqualFold(seg, ".git") {
			return fmt.Errorf("invalid git path %q", p)
		}
	}
	return nil
}

func splitNonEmptyLines(s string) []string {
	var out []string
	for _, line := range strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
		if line != "" {
			out = append(out, line)
		}
	}
	return out
}
