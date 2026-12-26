package gitdiff

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"prereviewcal/internal/config"
)

// NavGitFile is one raw NAV object file read from a Git tree or worktree.
// Path is relative to the repository root and always uses forward slashes.
type NavGitFile struct {
	Path string
	Data []byte
}

// NavGitSnapshot is the raw Git state needed to build a NAV Sync snapshot.
// Current includes tracked, untracked and ignored-by-nothing worktree files;
// Base is read from the pinned base tip and MergeBase from the merge-base.
type NavGitSnapshot struct {
	Root         string
	CommonDir    string
	Branch       string
	HeadSHA      string
	BaseTipSHA   string
	MergeBaseSHA string
	Current      []NavGitFile
	Base         []NavGitFile
	MergeBase    []NavGitFile
}

type navTreeEntry struct {
	Path string
	OID  string
}

// ReadNavGit reads a read-only snapshot of the worktree and Git object store.
// It never runs checkout, fetch, reset, add or any other index-mutating
// command and pins refs to commit SHAs before reading trees.
func ReadNavGit(ctx context.Context, workspace, baseRef string, naming config.FileNamingConfig) (NavGitSnapshot, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return NavGitSnapshot{}, err
	}
	if workspace == "" {
		return NavGitSnapshot{}, fmt.Errorf("nav git: workspace is required")
	}
	if baseRef == "" {
		baseRef = "master"
	} else if err := validateNavBaseRef(baseRef); err != nil {
		return NavGitSnapshot{}, err
	}

	rootRaw, err := runNavGit(ctx, workspace, "rev-parse", "--show-toplevel")
	if err != nil {
		return NavGitSnapshot{}, fmt.Errorf("nav git root: %w", err)
	}
	root, err := canonicalNavPath(strings.TrimRight(string(rootRaw), "\r\n"))
	if err != nil {
		return NavGitSnapshot{}, fmt.Errorf("canonical git root: %w", err)
	}

	commonRaw, err := runNavGit(ctx, root, "rev-parse", "--git-common-dir")
	if err != nil {
		return NavGitSnapshot{}, fmt.Errorf("nav git common dir: %w", err)
	}
	commonPath := strings.TrimRight(string(commonRaw), "\r\n")
	if commonPath == "" {
		return NavGitSnapshot{}, fmt.Errorf("nav git common dir is empty")
	}
	if !filepath.IsAbs(commonPath) {
		commonPath = filepath.Join(root, commonPath)
	}
	commonDir, err := canonicalNavPath(commonPath)
	if err != nil {
		return NavGitSnapshot{}, fmt.Errorf("canonical git common dir: %w", err)
	}

	if err := checkNoUnmergedIndex(ctx, root); err != nil {
		return NavGitSnapshot{}, err
	}

	branch, err := readNavBranch(ctx, root)
	if err != nil {
		return NavGitSnapshot{}, err
	}
	headSHA, err := resolveNavCommit(ctx, root, "HEAD")
	if err != nil {
		return NavGitSnapshot{}, fmt.Errorf("resolve HEAD: %w", err)
	}
	baseTipSHA, err := resolveNavCommit(ctx, root, baseRef)
	if err != nil {
		return NavGitSnapshot{}, fmt.Errorf("resolve base ref %q: %w", baseRef, err)
	}
	mergeBaseSHA, err := resolveNavMergeBase(ctx, root, headSHA, baseTipSHA)
	if err != nil {
		return NavGitSnapshot{}, err
	}

	current, err := readNavWorktreeFiles(ctx, root, naming)
	if err != nil {
		return NavGitSnapshot{}, err
	}

	snap := NavGitSnapshot{
		Root:         root,
		CommonDir:    commonDir,
		Branch:       branch,
		HeadSHA:      headSHA,
		BaseTipSHA:   baseTipSHA,
		MergeBaseSHA: mergeBaseSHA,
		Current:      current,
	}

	batch := &navBlobBatch{ctx: ctx, dir: root}
	defer batch.Close()
	if snap.Base, err = readNavTreeFiles(ctx, root, baseTipSHA, naming, batch); err != nil {
		return NavGitSnapshot{}, fmt.Errorf("read base tree %s: %w", baseTipSHA, err)
	}
	if snap.MergeBase, err = readNavTreeFiles(ctx, root, mergeBaseSHA, naming, batch); err != nil {
		return NavGitSnapshot{}, fmt.Errorf("read merge-base tree %s: %w", mergeBaseSHA, err)
	}
	return snap, nil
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
	cmd := navGitCommand(ctx, root, "symbolic-ref", "--quiet", "--short", "HEAD")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err == nil {
		return strings.TrimRight(stdout.String(), "\r\n"), nil
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return "", ctxErr
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 && strings.TrimSpace(stderr.String()) == "" {
		// Detached HEAD: symbolic-ref reports no current branch.
		return "", nil
	}
	msg := strings.TrimSpace(stderr.String())
	if msg == "" {
		return "", fmt.Errorf("read git branch: %w", err)
	}
	return "", fmt.Errorf("read git branch: %w (%s)", err, msg)
}

func resolveNavCommit(ctx context.Context, root, ref string) (string, error) {
	out, err := runNavGit(ctx, root, "rev-parse", "--verify", "--end-of-options", ref+"^{commit}")
	if err != nil {
		return "", err
	}
	sha := strings.TrimRight(string(out), "\r\n")
	if !isNavHexSHA(sha) {
		return "", fmt.Errorf("git rev-parse %q returned invalid commit id %q", ref, sha)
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

func checkNoUnmergedIndex(ctx context.Context, root string) error {
	out, err := runNavGit(ctx, root, "ls-files", "-z", "--unmerged")
	if err != nil {
		return fmt.Errorf("check git index: %w", err)
	}
	if len(out) != 0 {
		return fmt.Errorf("unresolved merge entries in git index")
	}
	return nil
}

func validateNavBaseRef(ref string) error {
	if ref == "" {
		return fmt.Errorf("base ref is empty")
	}
	if len(ref) > 1024 {
		return fmt.Errorf("base ref %q is too long", ref)
	}
	if ref == "@" || strings.HasPrefix(ref, "-") || strings.HasPrefix(ref, "/") || strings.HasSuffix(ref, "/") {
		return fmt.Errorf("invalid base ref %q", ref)
	}
	if strings.HasSuffix(ref, ".") || strings.Contains(ref, "//") || strings.Contains(ref, "..") || strings.Contains(ref, "@{") {
		return fmt.Errorf("invalid base ref %q", ref)
	}
	if strings.ContainsAny(ref, "~^:?*[\\") {
		return fmt.Errorf("invalid base ref %q", ref)
	}
	for _, r := range ref {
		if r <= 0x20 || r == 0x7f {
			return fmt.Errorf("invalid base ref %q", ref)
		}
	}
	for _, part := range strings.Split(ref, "/") {
		if part == "" || strings.HasPrefix(part, ".") || strings.HasSuffix(part, ".lock") {
			return fmt.Errorf("invalid base ref %q", ref)
		}
	}
	return nil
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
	if p == "" {
		return "", fmt.Errorf("empty path")
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", err
	}
	return filepath.Clean(resolved), nil
}

func validateNavGitPath(p string) error {
	if p == "" || strings.ContainsRune(p, '\x00') {
		return fmt.Errorf("invalid git path %q", p)
	}
	if strings.ContainsAny(p, "\\:") || strings.HasPrefix(p, "/") {
		return fmt.Errorf("unsafe git path %q", p)
	}
	native := filepath.FromSlash(p)
	if filepath.IsAbs(native) || filepath.VolumeName(native) != "" {
		return fmt.Errorf("unsafe git path %q", p)
	}
	for _, r := range p {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("unsafe git path %q", p)
		}
	}
	for _, part := range strings.Split(p, "/") {
		if part == "" || part == "." || part == ".." || strings.EqualFold(part, ".git") {
			return fmt.Errorf("unsafe git path %q", p)
		}
	}
	return nil
}

func readNavWorktreeFiles(ctx context.Context, root string, naming config.FileNamingConfig) ([]NavGitFile, error) {
	out, err := runNavGit(ctx, root, "ls-files", "-z", "--cached", "--others", "--exclude-standard")
	if err != nil {
		return nil, fmt.Errorf("list worktree files: %w", err)
	}
	seen := make(map[string]bool)
	var paths []string
	for _, rawPath := range strings.Split(string(out), "\x00") {
		if rawPath == "" {
			continue
		}
		if err := validateNavGitPath(rawPath); err != nil {
			return nil, err
		}
		if !naming.IsObjectFile(rawPath) {
			continue
		}
		if seen[rawPath] {
			continue
		}
		seen[rawPath] = true
		paths = append(paths, rawPath)
	}
	sortNavStrings(paths)

	safeDirs := make(map[string]bool)
	files := make([]NavGitFile, 0, len(paths))
	for _, rel := range paths {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		data, ok, err := readNavWorktreeFile(root, rel, safeDirs)
		if err != nil {
			return nil, err
		}
		if !ok {
			// Tracked file deleted from the worktree, or a path replaced by a directory.
			continue
		}
		files = append(files, NavGitFile{Path: rel, Data: data})
	}
	return files, nil
}

func readNavWorktreeFile(root, rel string, safeDirs map[string]bool) ([]byte, bool, error) {
	parts := strings.Split(rel, "/")
	cur := root
	for i, part := range parts {
		cur = filepath.Join(cur, part)
		if i < len(parts)-1 {
			if safeDirs[cur] {
				continue
			}
			info, err := os.Lstat(cur)
			if err != nil {
				if errors.Is(err, os.ErrNotExist) {
					return nil, false, nil
				}
				return nil, false, fmt.Errorf("stat %s: %w", rel, err)
			}
			if info.Mode()&os.ModeSymlink != 0 {
				return nil, false, fmt.Errorf("%s: symlink is not allowed in git snapshot", rel)
			}
			if !info.IsDir() {
				return nil, false, nil
			}
			safeDirs[cur] = true
			continue
		}
		info, err := os.Lstat(cur)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil, false, nil
			}
			return nil, false, fmt.Errorf("stat %s: %w", rel, err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil, false, fmt.Errorf("%s: symlink is not allowed in git snapshot", rel)
		}
		if info.IsDir() {
			return nil, false, nil
		}
		if !info.Mode().IsRegular() {
			return nil, false, fmt.Errorf("%s: not a regular file", rel)
		}
		data, err := os.ReadFile(cur)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil, false, nil
			}
			return nil, false, fmt.Errorf("read %s: %w", rel, err)
		}
		return data, true, nil
	}
	return nil, false, nil
}

func readNavTreeFiles(ctx context.Context, root, commit string, naming config.FileNamingConfig, batch *navBlobBatch) ([]NavGitFile, error) {
	entries, err := listNavTree(ctx, root, commit, naming)
	if err != nil {
		return nil, err
	}
	cache := make(map[string][]byte)
	files := make([]NavGitFile, 0, len(entries))
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		data, ok := cache[entry.OID]
		if !ok {
			data, err = batch.Read(entry.OID)
			if err != nil {
				return nil, fmt.Errorf("read blob %s for %s: %w", entry.OID, entry.Path, err)
			}
			cache[entry.OID] = data
		}
		files = append(files, NavGitFile{Path: entry.Path, Data: data})
	}
	sortNavFiles(files)
	return files, nil
}

func listNavTree(ctx context.Context, root, commit string, naming config.FileNamingConfig) ([]navTreeEntry, error) {
	out, err := runNavGit(ctx, root, "ls-tree", "-r", "-z", commit)
	if err != nil {
		return nil, fmt.Errorf("git ls-tree: %w", err)
	}
	seen := make(map[string]bool)
	var entries []navTreeEntry
	for _, record := range strings.Split(string(out), "\x00") {
		if record == "" {
			continue
		}
		meta, rel, ok := strings.Cut(record, "\t")
		if !ok {
			return nil, fmt.Errorf("unexpected git ls-tree record %q", record)
		}
		fields := strings.Fields(meta)
		if len(fields) != 3 {
			return nil, fmt.Errorf("unexpected git ls-tree metadata %q", meta)
		}
		mode, objType, oid := fields[0], fields[1], fields[2]
		if err := validateNavGitPath(rel); err != nil {
			return nil, err
		}
		if !naming.IsObjectFile(rel) {
			continue
		}
		if seen[rel] {
			return nil, fmt.Errorf("duplicate git tree path %q", rel)
		}
		seen[rel] = true
		if mode == "120000" || (mode != "100644" && mode != "100755") || objType != "blob" {
			return nil, fmt.Errorf("%s: unsupported git tree entry mode %s type %s", rel, mode, objType)
		}
		if !isNavHexSHA(oid) {
			return nil, fmt.Errorf("%s: invalid git blob id %q", rel, oid)
		}
		entries = append(entries, navTreeEntry{Path: rel, OID: oid})
	}
	return entries, nil
}

func sortNavStrings(values []string) {
	sort.Strings(values)
}

func sortNavFiles(files []NavGitFile) {
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
}

// navBlobBatch keeps one `git cat-file --batch` process for all blob reads.
type navBlobBatch struct {
	ctx    context.Context
	dir    string
	cmd    *exec.Cmd
	in     io.WriteCloser
	out    *bufio.Reader
	errOut bytes.Buffer
	closed bool
}

func (b *navBlobBatch) start() error {
	cmd := navGitCommand(b.ctx, b.dir, "cat-file", "--batch")
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = in.Close()
		return err
	}
	cmd.Stderr = &b.errOut
	if err := cmd.Start(); err != nil {
		_ = in.Close()
		return err
	}
	b.cmd = cmd
	b.in = in
	b.out = bufio.NewReader(stdout)
	return nil
}

func (b *navBlobBatch) Read(oid string) ([]byte, error) {
	if b.closed {
		return nil, fmt.Errorf("git blob batch is closed")
	}
	if !isNavHexSHA(oid) {
		return nil, fmt.Errorf("invalid git object id %q", oid)
	}
	if b.cmd == nil {
		if err := b.start(); err != nil {
			if ctxErr := b.ctx.Err(); ctxErr != nil {
				return nil, ctxErr
			}
			return nil, err
		}
	}
	if _, err := io.WriteString(b.in, oid+"\n"); err != nil {
		return nil, b.fail(err)
	}
	line, err := b.out.ReadString('\n')
	if err != nil {
		return nil, b.fail(err)
	}
	line = strings.TrimSuffix(line, "\n")
	if strings.HasSuffix(line, " missing") || strings.HasSuffix(line, " ambiguous") {
		return nil, fmt.Errorf("git cat-file %s", line)
	}
	fields := strings.Fields(line)
	if len(fields) != 3 {
		return nil, b.fail(fmt.Errorf("unexpected cat-file response %q", line))
	}
	if fields[1] != "blob" {
		return nil, fmt.Errorf("git cat-file %s: expected blob, got %s", oid, fields[1])
	}
	size, err := strconv.ParseInt(fields[2], 10, 64)
	if err != nil || size < 0 {
		return nil, b.fail(fmt.Errorf("invalid cat-file blob size %q", fields[2]))
	}
	data := make([]byte, size)
	if _, err := io.ReadFull(b.out, data); err != nil {
		return nil, b.fail(err)
	}
	end, err := b.out.ReadByte()
	if err != nil || end != '\n' {
		return nil, b.fail(fmt.Errorf("invalid cat-file blob terminator"))
	}
	return data, nil
}

func (b *navBlobBatch) fail(err error) error {
	b.closed = true
	if b.in != nil {
		_ = b.in.Close()
	}
	if b.cmd != nil {
		_ = b.cmd.Wait()
	}
	if ctxErr := b.ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	msg := strings.TrimSpace(b.errOut.String())
	if msg != "" {
		return fmt.Errorf("git cat-file --batch: %w (%s)", err, msg)
	}
	return fmt.Errorf("git cat-file --batch: %w", err)
}

func (b *navBlobBatch) Close() error {
	if b.closed {
		return nil
	}
	b.closed = true
	if b.cmd == nil {
		return nil
	}
	_ = b.in.Close()
	err := b.cmd.Wait()
	if err != nil {
		if ctxErr := b.ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		msg := strings.TrimSpace(b.errOut.String())
		if msg != "" {
			return fmt.Errorf("git cat-file --batch: %w (%s)", err, msg)
		}
		return fmt.Errorf("git cat-file --batch: %w", err)
	}
	return nil
}
