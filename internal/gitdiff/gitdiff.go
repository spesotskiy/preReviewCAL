package gitdiff

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Mode represents one of the Git comparison workflows.
type Mode int

const (
	// ModeStaged compares staged index changes against HEAD (pre-commit / development).
	ModeStaged Mode = iota
	// ModeWorktree compares working tree (including commits on branch + local changes) against BaseRef (pre-review).
	ModeWorktree
	// ModeCommitRange compares HeadRef against BaseRef purely from Git objects (CI/CD MR check).
	ModeCommitRange
)

// Options configures how Git base and target contents are resolved.
type Options struct {
	RepoDir string // directory inside git repo (defaults to CWD)
	Mode    Mode
	BaseRef string // e.g. "HEAD", "origin/main", or commit SHA
	HeadRef string // used in ModeCommitRange (e.g. "HEAD" or CI_COMMIT_SHA)
}

// TargetFile holds a file to be processed in Git diff mode along with its base and current bytes.
type TargetFile struct {
	DiskPath string // absolute path on disk (for writing in fix mode / display)
	RelPath  string // repo-relative slash path
	Base     []byte // nil if newly added file
	Current  []byte
	Worktree []byte // raw snapshot captured alongside staged Current; nil outside staged mode
	IndexOID string // staged blob object ID; empty outside staged mode
}

// RepoRoot returns the absolute root directory of the Git repository containing dir.
func RepoRoot(dir string) (string, error) {
	out, err := runGit(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", fmt.Errorf("not a git repository: %w", err)
	}
	return filepath.Clean(strings.TrimSpace(string(out))), nil
}

// ResolveBaseCommit computes the merge-base between baseRef and headRef (falling back to baseRef).
func ResolveBaseCommit(repoRoot, baseRef, headRef string) (string, error) {
	if baseRef == "" {
		baseRef = "HEAD"
	}
	if headRef == "" {
		headRef = "HEAD"
	}
	if baseRef == "HEAD" && headRef == "HEAD" {
		out, err := runGit(repoRoot, "rev-parse", "--verify", "HEAD")
		if err != nil {
			// Initial repo with no commits yet.
			return "", nil
		}
		return strings.TrimSpace(string(out)), nil
	}
	// Try merge-base first (ideal for comparing feature branch vs main/origin/main).
	if out, err := runGit(repoRoot, "merge-base", baseRef, headRef); err == nil {
		return strings.TrimSpace(string(out)), nil
	}
	// Fallback to resolving baseRef directly.
	out, err := runGit(repoRoot, "rev-parse", "--verify", baseRef)
	if err != nil {
		return "", fmt.Errorf("cannot resolve git base %q: %w", baseRef, err)
	}
	return strings.TrimSpace(string(out)), nil
}

// CollectTargets discovers changed .txt files (or filters explicitPaths) and loads Base and Current bytes.
// In ModeStaged, Current is always read from the Git index. The staged
// worktree is only read separately for operations preparing to write it.
func CollectTargets(opts Options, explicitPaths []string, captureWorktree bool) ([]TargetFile, string, Snapshot, error) {
	startDir := opts.RepoDir
	if startDir == "" {
		if len(explicitPaths) > 0 {
			if info, err := os.Stat(explicitPaths[0]); err == nil && info.IsDir() {
				startDir = explicitPaths[0]
			} else {
				startDir = filepath.Dir(explicitPaths[0])
			}
		} else {
			wd, err := os.Getwd()
			if err != nil {
				return nil, "", Snapshot{}, err
			}
			startDir = wd
		}
	}

	root, err := RepoRoot(startDir)
	if err != nil {
		return nil, "", Snapshot{}, err
	}

	baseRef := opts.BaseRef
	if baseRef == "" {
		baseRef = "HEAD"
	}
	headRef := opts.HeadRef
	if headRef == "" {
		headRef = "HEAD"
	}

	var snapshot Snapshot
	switch opts.Mode {
	case ModeStaged:
		snapshot.BaseSHA, err = ResolveBaseCommit(root, "HEAD", "HEAD")
	case ModeWorktree:
		snapshot.BaseSHA, err = ResolveBaseCommit(root, baseRef, "HEAD")
	case ModeCommitRange:
		snapshot, err = resolveCommitRange(root, baseRef, headRef)
		headRef = snapshot.HeadSHA
	}
	if err != nil {
		return nil, root, Snapshot{}, err
	}
	baseCommit := snapshot.BaseSHA

	var relPaths []string
	if len(explicitPaths) > 0 {
		relPaths, err = expandExplicitPaths(root, explicitPaths, opts, baseCommit, headRef)
		if err != nil {
			return nil, root, Snapshot{}, err
		}
	} else {
		relPaths, err = listChangedTxtFiles(root, opts, baseCommit, headRef)
		if err != nil {
			return nil, root, Snapshot{}, err
		}
	}

	var targets []TargetFile
	for _, rel := range relPaths {
		if !strings.EqualFold(filepath.Ext(rel), ".txt") {
			continue
		}
		diskPath := filepath.Join(root, filepath.FromSlash(rel))

		var baseBytes []byte
		if baseCommit != "" {
			if b, err := gitShowBlob(root, baseCommit+":"+rel); err == nil {
				baseBytes = b
			}
		}

		var currBytes []byte
		var worktreeBytes []byte
		var indexOID string
		switch opts.Mode {
		case ModeCommitRange:
			currBytes, err = gitShowBlob(root, headRef+":"+rel)
			if err != nil {
				return nil, root, Snapshot{}, fmt.Errorf("read %s at %s: %w", rel, headRef, err)
			}
		case ModeStaged:
			indexOID, err = stagedObjectID(root, rel)
			if err != nil {
				return nil, root, Snapshot{}, err
			}
			currBytes, err = runGit(root, "cat-file", "blob", indexOID)
			if err != nil {
				return nil, root, Snapshot{}, fmt.Errorf("read staged %s: %w", rel, err)
			}
			if captureWorktree {
				worktreeBytes, err = os.ReadFile(diskPath)
				if err != nil {
					return nil, root, Snapshot{}, fmt.Errorf("read worktree %s: %w", rel, err)
				}
			}
		case ModeWorktree:
			currBytes, err = os.ReadFile(diskPath)
			if err != nil {
				return nil, root, Snapshot{}, err
			}
		}

		targets = append(targets, TargetFile{
			DiskPath: diskPath,
			RelPath:  rel,
			Base:     baseBytes,
			Current:  currBytes,
			Worktree: worktreeBytes,
			IndexOID: indexOID,
		})
	}

	return targets, root, snapshot, nil
}

func stagedObjectID(repoRoot, relPath string) (string, error) {
	oid, err := runGit(repoRoot, "rev-parse", "--verify", ":"+relPath)
	if err != nil {
		return "", fmt.Errorf("read staged object ID for %s: %w", relPath, err)
	}
	return strings.TrimSpace(string(oid)), nil
}

// ValidateStagedWorktree ensures every selected path still corresponds to its
// staged blob using Git's configured clean filters, and matches the raw
// worktree snapshot captured by CollectTargets. This accepts normal checkout
// EOL conversion (core.autocrlf/.gitattributes) but rejects edits Git considers
// different from the index, including edits made since collection.
func ValidateStagedWorktree(repoRoot string, targets []TargetFile) error {
	for _, tf := range targets {
		staged, err := stagedObjectID(repoRoot, tf.RelPath)
		if err != nil {
			return err
		}
		if staged != tf.IndexOID {
			return fmt.Errorf("%s: Git index changed while preparing staged fix; no files were written", tf.RelPath)
		}
		now, err := os.ReadFile(tf.DiskPath)
		if err != nil {
			return fmt.Errorf("%s: cannot verify worktree: %w", tf.RelPath, err)
		}
		if !bytes.Equal(now, tf.Worktree) {
			return fmt.Errorf("%s: working file changed while preparing staged fix; no files were written", tf.RelPath)
		}
		cleanOID, err := runGitInput(repoRoot, now, "hash-object", "--path="+tf.RelPath, "--stdin")
		if err != nil {
			return fmt.Errorf("%s: cannot compare working file with index: %w", tf.RelPath, err)
		}
		if strings.TrimSpace(string(cleanOID)) != tf.IndexOID {
			return fmt.Errorf("%s: working file differs from staged contents; stage or discard the unstaged edits before running fix --staged (no files were written; clean object %s, staged object %s)", tf.RelPath, strings.TrimSpace(string(cleanOID)), tf.IndexOID)
		}
		if !bytes.Equal(now, tf.Current) && !bytes.Equal(tf.Current, bytes.ReplaceAll(now, []byte("\r\n"), []byte("\n"))) {
			return fmt.Errorf("%s: checkout conversion is not limited to CRLF; use fix without --staged (no files were written)", tf.RelPath)
		}
	}
	return nil
}

func listChangedTxtFiles(root string, opts Options, baseCommit, headRef string) ([]string, error) {
	var args []string
	switch opts.Mode {
	case ModeStaged:
		args = []string{"-c", "core.quotepath=false", "diff", "--cached", "--name-only", "--diff-filter=ACMR"}
	case ModeWorktree:
		if baseCommit == "" {
			args = []string{"-c", "core.quotepath=false", "ls-files", "--others", "--cached", "--exclude-standard"}
		} else {
			args = []string{"-c", "core.quotepath=false", "diff", "--name-only", "--diff-filter=ACMR", baseCommit}
		}
	case ModeCommitRange:
		if baseCommit == "" {
			args = []string{"-c", "core.quotepath=false", "ls-tree", "-r", "--name-only", headRef}
		} else {
			args = []string{"-c", "core.quotepath=false", "diff", "--name-only", "--diff-filter=ACMR", baseCommit, headRef}
		}
	}

	out, err := runGit(root, args...)
	if err != nil {
		return nil, fmt.Errorf("git diff file list: %w", err)
	}
	seen := make(map[string]bool)
	var files []string
	addLines := func(raw []byte) {
		for _, line := range strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n") {
			p := strings.TrimSpace(line)
			if p == "" || !strings.EqualFold(filepath.Ext(p), ".txt") {
				continue
			}
			if !seen[p] {
				seen[p] = true
				files = append(files, p)
			}
		}
	}
	addLines(out)

	// In ModeWorktree also include untracked new .txt files in the working tree.
	if opts.Mode == ModeWorktree && baseCommit != "" {
		if untracked, err := runGit(root, "-c", "core.quotepath=false", "ls-files", "--others", "--exclude-standard"); err == nil {
			addLines(untracked)
		}
	}

	return files, nil
}

func expandExplicitPaths(root string, explicitPaths []string, opts Options, baseCommit, headRef string) ([]string, error) {
	changedSet := make(map[string]bool)
	if changed, err := listChangedTxtFiles(root, opts, baseCommit, headRef); err == nil {
		for _, c := range changed {
			changedSet[strings.ToLower(c)] = true
		}
	}

	seen := make(map[string]bool)
	var out []string
	addRel := func(rel string) {
		rel = filepath.ToSlash(rel)
		if !strings.EqualFold(filepath.Ext(rel), ".txt") {
			return
		}
		if !seen[rel] {
			seen[rel] = true
			out = append(out, rel)
		}
	}

	for _, p := range explicitPaths {
		abs, err := filepath.Abs(p)
		if err != nil {
			return nil, err
		}
		rel, err := filepath.Rel(root, abs)
		if err != nil {
			return nil, err
		}
		info, statErr := os.Stat(abs)
		if statErr == nil && info.IsDir() {
			prefix := filepath.ToSlash(rel)
			if prefix == "." {
				prefix = ""
			} else {
				prefix += "/"
			}
			for _, c := range mustSortedKeys(changedSet, root, opts, baseCommit, headRef) {
				if prefix == "" || strings.HasPrefix(c, prefix) {
					addRel(c)
				}
			}
		} else {
			addRel(rel)
		}
	}
	return out, nil
}

func mustSortedKeys(_ map[string]bool, root string, opts Options, baseCommit, headRef string) []string {
	files, _ := listChangedTxtFiles(root, opts, baseCommit, headRef)
	return files
}

func gitShowBlob(repoRoot, spec string) ([]byte, error) {
	return runGit(repoRoot, "show", spec)
}

// LsTreeTxt lists repo-relative paths of all .txt files in the tree of a git ref.
func LsTreeTxt(repoDir, ref string) ([]string, error) {
	out, err := runGit(repoDir, "-c", "core.quotepath=false", "ls-tree", "-r", "--name-only", ref)
	if err != nil {
		return nil, err
	}
	return txtLines(out), nil
}

// LsFilesTxt lists tracked .txt files in the repository index/worktree.
func LsFilesTxt(repoDir string) ([]string, error) {
	out, err := runGit(repoDir, "-c", "core.quotepath=false", "ls-files", "--cached")
	if err != nil {
		return nil, err
	}
	return txtLines(out), nil
}

func txtLines(raw []byte) []string {
	var files []string
	for _, line := range strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n") {
		p := strings.TrimSpace(line)
		if p == "" || !strings.EqualFold(filepath.Ext(p), ".txt") {
			continue
		}
		files = append(files, p)
	}
	return files
}

func runGit(dir string, args ...string) ([]byte, error) {
	return runGitInput(dir, nil, args...)
}

func runGitInput(dir string, input []byte, args ...string) ([]byte, error) {
	cmd := exec.Command("git", args...)
	if dir != "" {
		cmd.Dir = dir
	}
	cmd.Stdin = bytes.NewReader(input)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("git %s: %v (%s)", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return stdout.Bytes(), nil
}
