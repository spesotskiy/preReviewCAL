package gitdiff

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"prereviewcal/internal/config"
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
	BaseRef string                  // e.g. "HEAD", "origin/main", or commit SHA
	HeadRef string                  // used in ModeCommitRange (e.g. "HEAD" or CI_COMMIT_SHA)
	Naming  config.FileNamingConfig // effective file naming; filters object files by its extension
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

// canonicalPath resolves symlinks and Windows 8.3 short paths (e.g. RUNNER~1)
// so filepath.Rel matches Git's canonical --show-toplevel output.
func canonicalPath(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		return resolved, nil
	}
	// If the leaf does not exist yet (e.g. deleted file in a commit-range check),
	// resolve the nearest existing ancestor directory and rejoin the tail.
	tail := ""
	cur := abs
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			return abs, nil
		}
		if tail == "" {
			tail = filepath.Base(cur)
		} else {
			tail = filepath.Join(filepath.Base(cur), tail)
		}
		cur = parent
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			return filepath.Join(resolved, tail), nil
		}
	}
}

// ReadHeadBlob returns the contents of filePath as stored in Git HEAD. It
// reports ok=false without an error when filePath is empty, its directory does
// not exist or is outside a Git repository, the path is outside the repository
// root, HEAD has no commits yet, or the file is untracked / absent from HEAD.
func ReadHeadBlob(filePath string) (base []byte, ok bool, err error) {
	if filePath == "" {
		return nil, false, nil
	}
	dir := filepath.Dir(filePath)
	info, statErr := os.Stat(dir)
	if statErr != nil || !info.IsDir() {
		return nil, false, nil
	}
	root, repoErr := RepoRoot(dir)
	if repoErr != nil {
		return nil, false, nil
	}
	canonRoot, canonErr := canonicalPath(root)
	if canonErr != nil {
		canonRoot = root
	}
	canonFile, canonErr := canonicalPath(filePath)
	if canonErr != nil {
		return nil, false, canonErr
	}
	rel, relErr := filepath.Rel(canonRoot, canonFile)
	if relErr != nil {
		return nil, false, nil
	}
	if rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return nil, false, nil
	}
	blob, showErr := gitShowBlob(root, "HEAD:"+filepath.ToSlash(rel))
	if showErr != nil {
		return nil, false, nil
	}
	return blob, true, nil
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

// CollectTargets discovers changed object files (or filters explicitPaths) and loads Base and Current bytes.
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
		relPaths, err = listChangedObjectFiles(root, opts, baseCommit, headRef)
		if err != nil {
			return nil, root, Snapshot{}, err
		}
	}

	var targets []TargetFile
	reader := NewBlobReader(root)
	defer reader.Close()
	stagedOIDs := map[string]string{}
	if opts.Mode == ModeStaged && len(relPaths) > 0 {
		stagedOIDs, err = stagedObjectIDs(root, relPaths)
		if err != nil {
			return nil, root, Snapshot{}, err
		}
	}
	for _, rel := range relPaths {
		if !opts.Naming.IsObjectFile(rel) {
			continue
		}
		diskPath := filepath.Join(root, filepath.FromSlash(rel))

		var baseBytes []byte
		if baseCommit != "" {
			if b, err := reader.Read(baseCommit + ":" + rel); err == nil {
				baseBytes = b
			}
		}

		var currBytes []byte
		var worktreeBytes []byte
		var indexOID string
		switch opts.Mode {
		case ModeCommitRange:
			currBytes, err = reader.Read(headRef + ":" + rel)
			if err != nil {
				return nil, root, Snapshot{}, fmt.Errorf("read %s at %s: %w", rel, headRef, err)
			}
		case ModeStaged:
			indexOID = stagedOIDs[rel]
			if indexOID == "" {
				return nil, root, Snapshot{}, fmt.Errorf("read staged object ID for %s: path is missing or has unmerged index stages", rel)
			}
			currBytes, err = reader.Read(indexOID)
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
	oids, err := stagedObjectIDs(repoRoot, []string{relPath})
	if err != nil {
		return "", err
	}
	if oids[relPath] == "" {
		return "", fmt.Errorf("read staged object ID for %s: path is missing or has unmerged index stages", relPath)
	}
	return oids[relPath], nil
}

func stagedObjectIDs(repoRoot string, paths []string) (map[string]string, error) {
	result := make(map[string]string, len(paths))
	if len(paths) == 0 {
		return result, nil
	}
	args := []string{"--literal-pathspecs", "ls-files", "--stage", "-z", "--"}
	args = append(args, paths...)
	out, err := runGit(repoRoot, args...)
	if err != nil {
		return nil, fmt.Errorf("read staged object IDs: %w", err)
	}
	for _, record := range strings.Split(string(out), "\x00") {
		meta, path, ok := strings.Cut(record, "\t")
		if !ok {
			continue
		}
		fields := strings.Fields(meta)
		if len(fields) == 3 && fields[2] == "0" {
			result[path] = fields[1]
		}
	}
	return result, nil
}

// ValidateStagedWorktree ensures every selected path still corresponds to its
// staged blob using Git's configured clean filters, and matches the raw
// worktree snapshot captured by CollectTargets. This accepts normal checkout
// EOL conversion (core.autocrlf/.gitattributes) but rejects edits Git considers
// different from the index, including edits made since collection.
func ValidateStagedWorktree(repoRoot string, targets []TargetFile) error {
	paths := make([]string, len(targets))
	for i := range targets {
		paths[i] = targets[i].RelPath
	}
	stagedOIDs, err := stagedObjectIDs(repoRoot, paths)
	if err != nil {
		return err
	}
	for _, tf := range targets {
		staged := stagedOIDs[tf.RelPath]
		if staged == "" {
			return fmt.Errorf("read staged object ID for %s: path is missing or has unmerged index stages", tf.RelPath)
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

func listChangedObjectFiles(root string, opts Options, baseCommit, headRef string) ([]string, error) {
	var args []string
	switch opts.Mode {
	case ModeStaged:
		args = []string{"diff", "--cached", "--name-only", "-z", "--diff-filter=ACMR"}
		if baseCommit != "" {
			args = append(args, baseCommit)
		}
	case ModeWorktree:
		if baseCommit == "" {
			args = []string{"ls-files", "-z", "--others", "--cached", "--exclude-standard"}
		} else {
			args = []string{"diff", "--name-only", "-z", "--diff-filter=ACMR", baseCommit, "--"}
		}
	case ModeCommitRange:
		args = []string{"diff", "--name-only", "-z", "--diff-filter=ACMR", baseCommit, headRef, "--"}
	}

	out, err := runGit(root, args...)
	if err != nil {
		return nil, fmt.Errorf("git diff file list: %w", err)
	}
	seen := make(map[string]bool)
	var files []string
	addLines := func(raw []byte) {
		for _, p := range objectPaths(raw, opts.Naming) {
			if !seen[p] {
				seen[p] = true
				files = append(files, p)
			}
		}
	}
	addLines(out)

	// In ModeWorktree also include untracked object files in the working tree.
	if opts.Mode == ModeWorktree && baseCommit != "" {
		untracked, err := runGit(root, "ls-files", "-z", "--others", "--exclude-standard")
		if err != nil {
			return nil, fmt.Errorf("git untracked file list: %w", err)
		}
		addLines(untracked)
	}

	return files, nil
}

func expandExplicitPaths(root string, explicitPaths []string, opts Options, baseCommit, headRef string) ([]string, error) {
	var changed []string
	listed := false
	seen := make(map[string]bool)
	var out []string
	addRel := func(rel string) {
		rel = filepath.ToSlash(rel)
		if !opts.Naming.IsObjectFile(rel) {
			return
		}
		if !seen[rel] {
			seen[rel] = true
			out = append(out, rel)
		}
	}

	canonRoot, err := canonicalPath(root)
	if err != nil {
		canonRoot = root
	}
	for _, p := range explicitPaths {
		abs, err := canonicalPath(p)
		if err != nil {
			return nil, err
		}
		rel, err := filepath.Rel(canonRoot, abs)
		if err != nil {
			return nil, err
		}
		if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return nil, fmt.Errorf("path %q is outside Git repository %q", p, root)
		}
		info, statErr := os.Stat(abs)
		if statErr == nil && info.IsDir() {
			if !listed {
				changed, err = listChangedObjectFiles(root, opts, baseCommit, headRef)
				if err != nil {
					return nil, err
				}
				listed = true
			}
			prefix := filepath.ToSlash(rel)
			if prefix == "." {
				prefix = ""
			} else {
				prefix += "/"
			}
			for _, c := range changed {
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

func gitShowBlob(repoRoot, spec string) ([]byte, error) {
	return runGit(repoRoot, "show", spec)
}

// LsTreeObjects lists repo-relative paths of object files matching the configured
// source extension in a Git tree.
func LsTreeObjects(repoDir, ref string, naming config.FileNamingConfig) ([]string, error) {
	out, err := runGit(repoDir, "ls-tree", "-r", "--name-only", "-z", ref)
	if err != nil {
		return nil, err
	}
	return objectPaths(out, naming), nil
}

// LsTrackedObjects lists tracked object files matching the configured source
// extension in the repository index/worktree.
func LsTrackedObjects(repoDir string, naming config.FileNamingConfig) ([]string, error) {
	out, err := runGit(repoDir, "ls-files", "-z", "--cached")
	if err != nil {
		return nil, err
	}
	return objectPaths(out, naming), nil
}

func objectPaths(raw []byte, naming config.FileNamingConfig) []string {
	var files []string
	for _, p := range strings.Split(string(raw), "\x00") {
		if !naming.IsObjectFile(p) {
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
