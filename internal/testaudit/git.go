package testaudit

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

type diffEntry struct {
	Path   string
	Status string
}

func runGit(ctx context.Context, repoDir string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	if repoDir != "" {
		cmd.Dir = repoDir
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

func resolveCommit(ctx context.Context, repoDir, ref string) (string, error) {
	out, err := runGit(ctx, repoDir, "rev-parse", "--verify", ref+"^{commit}")
	if err != nil {
		return "", fmt.Errorf("testaudit: git reference %q not found: %w", ref, err)
	}
	sha := strings.TrimSpace(string(out))
	if sha == "" {
		return "", fmt.Errorf("testaudit: git reference %q resolved to an empty commit", ref)
	}
	return sha, nil
}

func diffFiles(ctx context.Context, repoDir, masterRef, testRef string, paths []string) ([]diffEntry, error) {
	args := []string{
		"-c", "core.quotePath=false",
		"diff", "-z", "--name-status", "--no-renames",
		masterRef, testRef,
	}
	if len(paths) > 0 {
		args = append(args, "--")
		args = append(args, paths...)
	}
	out, err := runGit(ctx, repoDir, args...)
	if err != nil {
		return nil, fmt.Errorf("testaudit: git diff %s %s: %w", masterRef, testRef, err)
	}
	records := bytes.Split(out, []byte{0})
	entries := make([]diffEntry, 0, len(records)/2)
	for i := 0; i+1 < len(records); i += 2 {
		status := strings.TrimSpace(string(records[i]))
		if status == "" {
			continue
		}
		path := filepath.ToSlash(string(records[i+1]))
		if path == "" {
			continue
		}
		entries = append(entries, diffEntry{Path: path, Status: status})
	}
	return entries, nil
}

func treeBlobs(ctx context.Context, repoDir, ref string, paths []string) (map[string]string, error) {
	args := []string{"-c", "core.quotePath=false", "ls-tree", "-r", "-z", ref}
	if len(paths) > 0 {
		args = append(args, "--")
		args = append(args, paths...)
	}
	out, err := runGit(ctx, repoDir, args...)
	if err != nil {
		return nil, fmt.Errorf("testaudit: git ls-tree %s: %w", ref, err)
	}
	blobs := make(map[string]string)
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
		blobs[path] = meta[2]
	}
	return blobs, nil
}

func isZeroOID(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" {
		return true
	}
	for i := 0; i < len(s); i++ {
		if s[i] != '0' {
			return false
		}
	}
	return true
}

func normalizeOID(s string) string {
	s = strings.TrimSpace(s)
	if isZeroOID(s) {
		return ""
	}
	return s
}

const logFormat = "%x1e%H%x1f%h%x1f%an%x1f%aI%x1f%P%x1f%B%x1f"

// pathHistory walks the first-parent history of path in masterRef..testRef,
// stopping at the last commit whose blob (before or after the commit) equals
// masterBlob.
func pathHistory(ctx context.Context, repoDir, masterRef, testRef, path, masterBlob string, extract KeyExtractor) ([]CommitInfo, string, error) {
	args := []string{
		"-c", "core.quotePath=false",
		"log", "--first-parent", "-m", "--raw", "--no-abbrev", "--no-renames",
		"--format=" + logFormat,
		masterRef + ".." + testRef,
		"--", path,
	}
	out, err := runGit(ctx, repoDir, args...)
	if err != nil {
		return nil, "", fmt.Errorf("testaudit: git log for %q: %w", path, err)
	}

	var commits []CommitInfo
	matched := ""
	for _, chunk := range bytes.Split(out, []byte{0x1e}) {
		if len(bytes.TrimSpace(chunk)) == 0 {
			continue
		}
		parts := strings.SplitN(string(chunk), "\x1f", 7)
		if len(parts) < 7 {
			return nil, "", fmt.Errorf("testaudit: unexpected git log output for %q", path)
		}
		hash := strings.TrimSpace(parts[0])
		if hash == "" {
			continue
		}
		shortHash := strings.TrimSpace(parts[1])
		author := strings.TrimSpace(parts[2])
		date := strings.TrimSpace(parts[3])
		parents := strings.Fields(parts[4])
		body := parts[5]
		diffText := parts[6]

		oldBlob, newBlob, ok := findRawDiffForPath(diffText, path)
		if !ok {
			continue
		}

		if newBlob == masterBlob {
			matched = hash
			break
		}

		keys := normalizeKeys(extract(body))
		isMerge := len(parents) >= 2
		if isMerge {
			mergedKeys, err := mergedBranchKeys(ctx, repoDir, parents[0], hash, path, extract)
			if err != nil {
				return nil, "", err
			}
			keys = appendKeys(keys, mergedKeys)
		}
		if keys == nil {
			keys = []string{}
		}
		commits = append(commits, CommitInfo{
			Hash:      hash,
			ShortHash: shortHash,
			Author:    author,
			Date:      date,
			Subject:   subjectFromBody(body),
			IsMerge:   isMerge,
			IssueKeys: keys,
		})

		if oldBlob == masterBlob {
			if len(parents) > 0 {
				matched = parents[0]
			}
			break
		}
	}
	return commits, matched, nil
}

func mergedBranchKeys(ctx context.Context, repoDir, firstParent, commitHash, path string, extract KeyExtractor) ([]string, error) {
	args := []string{
		"-c", "core.quotePath=false",
		"log", "--no-merges", "--format=%B%x1e",
		firstParent + ".." + commitHash,
		"--", path,
	}
	out, err := runGit(ctx, repoDir, args...)
	if err != nil {
		return nil, fmt.Errorf("testaudit: git log merged branch for %q at %s: %w", path, commitHash, err)
	}
	var keys []string
	for _, record := range bytes.Split(out, []byte{0x1e}) {
		text := string(record)
		if strings.TrimSpace(text) == "" {
			continue
		}
		keys = appendKeys(keys, normalizeKeys(extract(text)))
	}
	return keys, nil
}

func findRawDiffForPath(diffText, targetPath string) (oldBlob, newBlob string, ok bool) {
	for _, line := range strings.Split(diffText, "\n") {
		line = strings.TrimRight(line, "\r")
		if !strings.HasPrefix(line, ":") {
			continue
		}
		tab := strings.IndexByte(line, '\t')
		if tab < 0 {
			continue
		}
		meta := strings.Fields(line[1:tab])
		if len(meta) < 5 {
			continue
		}
		rawPath := line[tab+1:]
		if strings.HasPrefix(rawPath, `"`) {
			if unquoted, ok := unquoteGitPath(rawPath); ok {
				rawPath = unquoted
			}
		}
		rawPath = filepath.ToSlash(rawPath)
		if rawPath != targetPath {
			continue
		}
		return normalizeOID(meta[2]), normalizeOID(meta[3]), true
	}
	return "", "", false
}

func unquoteGitPath(s string) (string, bool) {
	if len(s) < 2 || s[0] != '"' || s[len(s)-1] != '"' {
		return s, false
	}
	body := s[1 : len(s)-1]
	out := make([]byte, 0, len(body))
	for i := 0; i < len(body); i++ {
		c := body[i]
		if c != '\\' {
			out = append(out, c)
			continue
		}
		i++
		if i >= len(body) {
			return "", false
		}
		switch body[i] {
		case 'a':
			out = append(out, '\a')
		case 'b':
			out = append(out, '\b')
		case 'f':
			out = append(out, '\f')
		case 'n':
			out = append(out, '\n')
		case 'r':
			out = append(out, '\r')
		case 't':
			out = append(out, '\t')
		case 'v':
			out = append(out, '\v')
		case '\\', '"':
			out = append(out, body[i])
		case '0', '1', '2', '3', '4', '5', '6', '7':
			if i+2 >= len(body) {
				return "", false
			}
			v, err := strconv.ParseUint(body[i:i+3], 8, 8)
			if err != nil {
				return "", false
			}
			out = append(out, byte(v))
			i += 2
		default:
			out = append(out, body[i])
		}
	}
	return filepath.ToSlash(string(out)), true
}

func subjectFromBody(body string) string {
	trimmed := strings.TrimSpace(body)
	if trimmed == "" {
		return ""
	}
	line, _, _ := strings.Cut(trimmed, "\n")
	return strings.TrimSpace(line)
}
