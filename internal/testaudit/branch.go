package testaudit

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
)

// BranchOptions configures creation of a cleanup branch from Report.TestCommit.
type BranchOptions struct {
	RepoDir       string
	BranchName    string   // required local branch name (e.g. "cleanup/test-2026-12-30")
	Force         bool     // allow updating an existing local branch ref
	CommitMessage string   // optional; auto-generated when empty
	ExcludePaths  []string // optional paths excluded from safe candidates (e.g. blocked by deps)
}

// MergeRequestResult describes a GitLab Merge Request created or updated for
// the prepared cleanup branch.
type MergeRequestResult struct {
	IID          int    `json:"iid"`
	Title        string `json:"title"`
	WebURL       string `json:"webUrl,omitempty"`
	TargetBranch string `json:"targetBranch"`
	Updated      bool   `json:"updated,omitempty"`
}

// BranchResult describes the prepared cleanup branch.
type BranchResult struct {
	BranchName        string              `json:"branchName"`
	BaseCommit        string              `json:"baseCommit"`
	CommitHash        string              `json:"commitHash,omitempty"`
	Created           bool                `json:"created"`
	Updated           bool                `json:"updated,omitempty"`
	Pushed            bool                `json:"pushed,omitempty"`
	ResetFiles        []string            `json:"resetFiles"`
	DeletedFiles      []string            `json:"deletedFiles"`
	BlockedFiles      []BlockedFile       `json:"blockedFiles,omitempty"`
	CheckedDependents int                 `json:"checkedDependents,omitempty"`
	MergeRequest      *MergeRequestResult `json:"mergeRequest,omitempty"`
}

// SelectSafeCandidates returns paths that can be safely reset to master or
// deleted from the test branch according to the report. Both returned slices
// are non-nil, normalized to slash separators, sorted and deduplicated.
func SelectSafeCandidates(r *Report) (resetPaths, deletePaths []string) {
	if r == nil {
		return []string{}, []string{}
	}
	resetSet := make(map[string]struct{})
	deleteSet := make(map[string]struct{})
	for _, f := range r.Files {
		path := filepath.ToSlash(f.Path)
		if path == "" {
			continue
		}
		if r.IssueFilter != "" {
			if f.IssueRole != "clean" {
				continue
			}
			if f.DiffStatus == "A" || f.MasterBlob == "" {
				deleteSet[path] = struct{}{}
			} else {
				resetSet[path] = struct{}{}
			}
			continue
		}
		if f.Bucket != BucketBehindMaster && f.Bucket != BucketSafeToReset {
			continue
		}
		if f.Action == ActionDeleteFromTest || f.DiffStatus == "A" {
			deleteSet[path] = struct{}{}
		} else {
			resetSet[path] = struct{}{}
		}
	}
	return sortedStringSet(resetSet), sortedStringSet(deleteSet)
}

func sortedStringSet(set map[string]struct{}) []string {
	out := make([]string, 0, len(set))
	for p := range set {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

// DefaultBranchCommitMessage builds the commit message for a cleanup branch.
func DefaultBranchCommitMessage(r *Report, resetPaths, deletePaths []string) string {
	total := len(resetPaths) + len(deletePaths)
	masterLabel := reportMasterLabel(r)
	testLabel := reportTestLabel(r)

	var subject string
	if r != nil && r.IssueFilter != "" {
		subject = fmt.Sprintf("chore(test): cleanup %s (%d clean files to %s)", r.IssueFilter, total, masterLabel)
	} else {
		subject = fmt.Sprintf("chore(test): cleanup %d safe files to %s", total, masterLabel)
	}

	var b strings.Builder
	b.WriteString(subject)
	b.WriteString("\n")

	const maxListedPaths = 50
	budget := maxListedPaths
	writeSection := func(title string, paths []string) {
		if len(paths) == 0 {
			return
		}
		b.WriteString("\n")
		b.WriteString(title)
		b.WriteString("\n")
		if budget <= 0 {
			fmt.Fprintf(&b, "... and %d more\n", len(paths))
			return
		}
		limit := len(paths)
		if limit > budget {
			limit = budget
		}
		for _, p := range paths[:limit] {
			fmt.Fprintf(&b, "  %s\n", p)
		}
		budget -= limit
		if len(paths) > limit {
			fmt.Fprintf(&b, "... and %d more\n", len(paths)-limit)
		}
	}
	writeSection(fmt.Sprintf("Reset to %s (%d):", masterLabel, len(resetPaths)), resetPaths)
	writeSection(fmt.Sprintf("Deleted from %s (%d):", testLabel, len(deletePaths)), deletePaths)

	issues := collectInactiveIssues(r, resetPaths, deletePaths)
	if len(issues) > 0 {
		b.WriteString("\nInactive Jira issues:\n")
		for _, key := range issues {
			fmt.Fprintf(&b, "  %s\n", key)
		}
	}
	return b.String()
}

func reportMasterLabel(r *Report) string {
	if r != nil && strings.TrimSpace(r.MasterRef) != "" {
		return strings.TrimSpace(r.MasterRef)
	}
	return "master"
}

func reportTestLabel(r *Report) string {
	if r != nil && strings.TrimSpace(r.TestRef) != "" {
		return strings.TrimSpace(r.TestRef)
	}
	return "TEST"
}

func collectInactiveIssues(r *Report, resetPaths, deletePaths []string) []string {
	if r == nil || len(r.Files) == 0 {
		return nil
	}
	selected := make(map[string]struct{}, len(resetPaths)+len(deletePaths))
	for _, p := range resetPaths {
		selected[filepath.ToSlash(p)] = struct{}{}
	}
	for _, p := range deletePaths {
		selected[filepath.ToSlash(p)] = struct{}{}
	}
	issues := make(map[string]struct{})
	for _, f := range r.Files {
		if _, ok := selected[filepath.ToSlash(f.Path)]; !ok {
			continue
		}
		for _, k := range f.InactiveIssues {
			k = strings.TrimSpace(k)
			if k != "" {
				issues[k] = struct{}{}
			}
		}
	}
	return sortedStringSet(issues)
}

type treeEntry struct {
	Mode string
	Blob string
}

// CreateCleanupBranch prepares a local branch containing safe cleanup changes
// applied to Report.TestCommit. It uses a temporary Git index and never touches
// HEAD, the current branch, the main index, or the working tree.
func CreateCleanupBranch(ctx context.Context, r *Report, opts BranchOptions) (*BranchResult, error) {
	if r == nil {
		return nil, fmt.Errorf("testaudit: report is required")
	}
	testCommit := strings.TrimSpace(r.TestCommit)
	if testCommit == "" {
		return nil, fmt.Errorf("testaudit: report test commit is required")
	}
	masterCommit := strings.TrimSpace(r.MasterCommit)
	if masterCommit == "" {
		return nil, fmt.Errorf("testaudit: report master commit is required")
	}
	branchName := strings.TrimSpace(opts.BranchName)
	if branchName == "" {
		return nil, fmt.Errorf("testaudit: branch name is required")
	}

	if _, err := runGit(ctx, opts.RepoDir, "check-ref-format", "--branch", branchName); err != nil {
		return nil, fmt.Errorf("testaudit: invalid branch name %q: %w", branchName, err)
	}

	existingSHA, existed, err := localBranchRef(ctx, opts.RepoDir, branchName)
	if err != nil {
		return nil, err
	}
	if existed && !opts.Force {
		return nil, fmt.Errorf("testaudit: local branch %q already exists; use force to update it", branchName)
	}

	resetPaths, deletePaths := SelectSafeCandidates(r)
	if len(opts.ExcludePaths) > 0 {
		excluded := make(map[string]struct{}, len(opts.ExcludePaths))
		for _, p := range opts.ExcludePaths {
			normalized := filepath.ToSlash(p)
			if normalized == "" {
				continue
			}
			excluded[normalized] = struct{}{}
		}
		resetPaths = filterExcludedPaths(resetPaths, excluded)
		deletePaths = filterExcludedPaths(deletePaths, excluded)
	}

	if len(resetPaths) == 0 && len(deletePaths) == 0 {
		return &BranchResult{
			BranchName:   branchName,
			BaseCommit:   testCommit,
			Created:      false,
			ResetFiles:   []string{},
			DeletedFiles: []string{},
		}, nil
	}

	entries, err := masterTreeEntries(ctx, opts.RepoDir, masterCommit, resetPaths)
	if err != nil {
		return nil, err
	}
	for _, p := range resetPaths {
		if _, ok := entries[p]; !ok {
			return nil, fmt.Errorf("testaudit: path %q not found in master commit %s", p, masterCommit)
		}
	}

	tmpDir, err := os.MkdirTemp("", "testaudit-index-*")
	if err != nil {
		return nil, fmt.Errorf("testaudit: create temporary index dir: %w", err)
	}
	defer os.RemoveAll(tmpDir)
	indexFile := filepath.Join(tmpDir, "index")
	env := withEnvValue(os.Environ(), "GIT_INDEX_FILE", indexFile)

	if _, err := runGitWithEnv(ctx, opts.RepoDir, env, nil, "read-tree", testCommit); err != nil {
		return nil, fmt.Errorf("testaudit: read test tree: %w", err)
	}

	if len(resetPaths) > 0 {
		var input bytes.Buffer
		for _, p := range resetPaths {
			e := entries[p]
			fmt.Fprintf(&input, "%s %s\t%s\x00", e.Mode, e.Blob, p)
		}
		if _, err := runGitWithEnv(ctx, opts.RepoDir, env, input.Bytes(), "update-index", "-z", "--index-info"); err != nil {
			return nil, fmt.Errorf("testaudit: apply reset paths to temporary index: %w", err)
		}
	}

	if len(deletePaths) > 0 {
		var input bytes.Buffer
		for _, p := range deletePaths {
			input.WriteString(p)
			input.WriteByte(0)
		}
		if _, err := runGitWithEnv(ctx, opts.RepoDir, env, input.Bytes(), "update-index", "--force-remove", "-z", "--stdin"); err != nil {
			return nil, fmt.Errorf("testaudit: apply delete paths to temporary index: %w", err)
		}
	}

	treeOut, err := runGitWithEnv(ctx, opts.RepoDir, env, nil, "write-tree")
	if err != nil {
		return nil, fmt.Errorf("testaudit: write cleanup tree: %w", err)
	}
	newTree := strings.TrimSpace(string(treeOut))
	if newTree == "" {
		return nil, fmt.Errorf("testaudit: git write-tree returned an empty tree")
	}

	testTreeOut, err := runGit(ctx, opts.RepoDir, "rev-parse", testCommit+"^{tree}")
	if err != nil {
		return nil, fmt.Errorf("testaudit: resolve test tree: %w", err)
	}
	if newTree == strings.TrimSpace(string(testTreeOut)) {
		return &BranchResult{
			BranchName:   branchName,
			BaseCommit:   testCommit,
			Created:      false,
			ResetFiles:   resetPaths,
			DeletedFiles: deletePaths,
		}, nil
	}

	message := opts.CommitMessage
	if strings.TrimSpace(message) == "" {
		message = DefaultBranchCommitMessage(r, resetPaths, deletePaths)
	}
	commitEnv := commitIdentEnv(ctx, opts.RepoDir)
	commitOut, err := runGitWithEnv(ctx, opts.RepoDir, commitEnv, []byte(message), "commit-tree", newTree, "-p", testCommit, "-F", "-")
	if err != nil {
		return nil, fmt.Errorf("testaudit: create cleanup commit: %w", err)
	}
	newCommit := strings.TrimSpace(string(commitOut))
	if newCommit == "" {
		return nil, fmt.Errorf("testaudit: git commit-tree returned an empty commit")
	}

	oldValue := ""
	if existed {
		oldValue = existingSHA
	}
	if _, err := runGit(ctx, opts.RepoDir, "update-ref", "refs/heads/"+branchName, newCommit, oldValue); err != nil {
		return nil, fmt.Errorf("testaudit: update branch %q: %w", branchName, err)
	}

	return &BranchResult{
		BranchName:   branchName,
		BaseCommit:   testCommit,
		CommitHash:   newCommit,
		Created:      !existed,
		Updated:      existed,
		ResetFiles:   resetPaths,
		DeletedFiles: deletePaths,
	}, nil
}

// PushBranch pushes a local cleanup branch to remote without switching HEAD or
// modifying the working tree. When force is true, --force-with-lease is used.
func PushBranch(ctx context.Context, repoDir, remote, branchName string, force bool) error {
	remote = strings.TrimSpace(remote)
	if remote == "" {
		remote = "origin"
	}
	branchName = strings.TrimSpace(branchName)
	if branchName == "" {
		return fmt.Errorf("testaudit: branch name is required for push")
	}
	args := []string{"push", "-u"}
	if force {
		args = append(args, "--force-with-lease")
	}
	refspec := "refs/heads/" + branchName + ":refs/heads/" + branchName
	args = append(args, remote, refspec)
	if _, err := runGit(ctx, repoDir, args...); err != nil {
		return fmt.Errorf("testaudit: push branch %q to %s: %w", branchName, remote, err)
	}
	return nil
}

func filterExcludedPaths(paths []string, excluded map[string]struct{}) []string {
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		if _, ok := excluded[filepath.ToSlash(p)]; ok {
			continue
		}
		out = append(out, p)
	}
	return out
}

func localBranchRef(ctx context.Context, repoDir, branchName string) (string, bool, error) {
	ref := "refs/heads/" + branchName
	cmd := exec.CommandContext(ctx, "git", "rev-parse", "--verify", "--quiet", ref)
	if repoDir != "" {
		cmd.Dir = repoDir
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
			return "", false, nil
		}
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return "", false, fmt.Errorf("testaudit: git rev-parse --verify --quiet %s: %w: %s", ref, err, msg)
		}
		return "", false, fmt.Errorf("testaudit: git rev-parse --verify --quiet %s: %w", ref, err)
	}
	sha := strings.TrimSpace(stdout.String())
	if sha == "" {
		return "", false, nil
	}
	return sha, true, nil
}

func masterTreeEntries(ctx context.Context, repoDir, commit string, paths []string) (map[string]treeEntry, error) {
	args := []string{"-c", "core.quotePath=false", "ls-tree", "-r", "-z", commit, "--"}
	args = append(args, paths...)
	out, err := runGit(ctx, repoDir, args...)
	if err != nil {
		return nil, fmt.Errorf("testaudit: list master tree entries: %w", err)
	}
	entries := make(map[string]treeEntry, len(paths))
	for _, record := range bytes.Split(out, []byte{0}) {
		if len(record) == 0 {
			continue
		}
		tab := bytes.IndexByte(record, '\t')
		if tab < 0 {
			continue
		}
		meta := strings.Fields(string(record[:tab]))
		if len(meta) < 3 || meta[1] != "blob" {
			continue
		}
		path := filepath.ToSlash(string(record[tab+1:]))
		entries[path] = treeEntry{Mode: meta[0], Blob: meta[2]}
	}
	return entries, nil
}

func commitIdentEnv(ctx context.Context, repoDir string) []string {
	hasName := strings.TrimSpace(os.Getenv("GIT_AUTHOR_NAME")) != "" && strings.TrimSpace(os.Getenv("GIT_COMMITTER_NAME")) != ""
	hasEmail := strings.TrimSpace(os.Getenv("GIT_AUTHOR_EMAIL")) != "" && strings.TrimSpace(os.Getenv("GIT_COMMITTER_EMAIL")) != ""
	if !hasName {
		if out, err := runGit(ctx, repoDir, "config", "--get", "user.name"); err == nil && strings.TrimSpace(string(out)) != "" {
			hasName = true
		}
	}
	if !hasEmail {
		if out, err := runGit(ctx, repoDir, "config", "--get", "user.email"); err == nil && strings.TrimSpace(string(out)) != "" {
			hasEmail = true
		}
	}
	if hasName && hasEmail {
		return nil
	}
	env := os.Environ()
	if !hasName {
		if strings.TrimSpace(os.Getenv("GIT_AUTHOR_NAME")) == "" {
			env = withEnvValue(env, "GIT_AUTHOR_NAME", "ripSide")
		}
		if strings.TrimSpace(os.Getenv("GIT_COMMITTER_NAME")) == "" {
			env = withEnvValue(env, "GIT_COMMITTER_NAME", "ripSide")
		}
	}
	if !hasEmail {
		if strings.TrimSpace(os.Getenv("GIT_AUTHOR_EMAIL")) == "" {
			env = withEnvValue(env, "GIT_AUTHOR_EMAIL", "ripside@localhost")
		}
		if strings.TrimSpace(os.Getenv("GIT_COMMITTER_EMAIL")) == "" {
			env = withEnvValue(env, "GIT_COMMITTER_EMAIL", "ripside@localhost")
		}
	}
	return env
}

func withEnvValue(env []string, key, value string) []string {
	prefix := key + "="
	out := make([]string, 0, len(env)+1)
	replaced := false
	for _, kv := range env {
		if len(kv) >= len(prefix) && strings.EqualFold(kv[:len(prefix)], prefix) {
			if !replaced {
				out = append(out, prefix+value)
				replaced = true
			}
			continue
		}
		out = append(out, kv)
	}
	if !replaced {
		out = append(out, prefix+value)
	}
	return out
}

func runGitWithEnv(ctx context.Context, repoDir string, env []string, stdin []byte, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	if repoDir != "" {
		cmd.Dir = repoDir
	}
	if env != nil {
		cmd.Env = env
	}
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return nil, fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, msg)
		}
		return nil, fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
	}
	return stdout.Bytes(), nil
}
