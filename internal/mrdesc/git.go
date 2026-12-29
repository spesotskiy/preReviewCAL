package mrdesc

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"prereviewcal/internal/codec"
	"prereviewcal/internal/config"
)

// CollectGitChanges inspects the Git commit diff between baseRef and headRef
// (using their merge-base so changes on target branch are excluded) and loads
// before/after contents for matching C/AL object files.
func CollectGitChanges(ctx context.Context, repoDir, baseRef, headRef string, naming config.FileNamingConfig) ([]ChangeEntry, error) {
	if strings.TrimSpace(headRef) == "" {
		headRef = "HEAD"
	}
	if strings.TrimSpace(baseRef) == "" {
		return nil, fmt.Errorf("base ref is required")
	}

	compareBase := baseRef
	if mb, err := runGit(ctx, repoDir, "merge-base", baseRef, headRef); err == nil {
		if trimmed := strings.TrimSpace(string(mb)); trimmed != "" {
			compareBase = trimmed
		}
	}

	raw, err := runGit(ctx, repoDir, "diff", "--name-status", "-M", "-z", compareBase, headRef)
	if err != nil {
		return nil, fmt.Errorf("git diff %s..%s: %w", baseRef, headRef, err)
	}

	tokens := splitNullTerminated(raw)
	var entries []ChangeEntry
	for i := 0; i < len(tokens); {
		statusToken := tokens[i]
		i++
		if statusToken == "" {
			continue
		}
		code := statusToken[0]
		switch code {
		case 'R', 'C':
			if i+1 >= len(tokens) {
				break
			}
			oldPath := filepath.ToSlash(tokens[i])
			newPath := filepath.ToSlash(tokens[i+1])
			i += 2
			st := StatusRenamed
			if code == 'C' {
				st = StatusAdded
			}
			e := ChangeEntry{Status: st, OldPath: oldPath, NewPath: newPath}
			if isCALPath(oldPath, naming) || isCALPath(newPath, naming) {
				if code == 'R' {
					e.Before = readGitBlobUTF8(ctx, repoDir, compareBase+":"+oldPath)
				}
				e.After = readGitBlobUTF8(ctx, repoDir, headRef+":"+newPath)
			}
			entries = append(entries, e)
		default:
			if i >= len(tokens) {
				break
			}
			p := filepath.ToSlash(tokens[i])
			i++
			e := ChangeEntry{NewPath: p}
			switch code {
			case 'A':
				e.Status = StatusAdded
				if isCALPath(p, naming) {
					e.After = readGitBlobUTF8(ctx, repoDir, headRef+":"+p)
				}
			case 'D':
				e.Status = StatusDeleted
				e.OldPath = p
				e.NewPath = ""
				if isCALPath(p, naming) {
					e.Before = readGitBlobUTF8(ctx, repoDir, compareBase+":"+p)
				}
			default:
				e.Status = StatusModified
				e.OldPath = p
				if isCALPath(p, naming) {
					e.Before = readGitBlobUTF8(ctx, repoDir, compareBase+":"+p)
					e.After = readGitBlobUTF8(ctx, repoDir, headRef+":"+p)
				}
			}
			entries = append(entries, e)
		}
	}
	return entries, nil
}

func isCALPath(relPath string, naming config.FileNamingConfig) bool {
	ext := strings.ToLower(strings.TrimSpace(naming.Extension()))
	if ext == "" {
		ext = ".txt"
	}
	return strings.EqualFold(filepath.Ext(relPath), ext)
}

func readGitBlobUTF8(ctx context.Context, repoDir, spec string) []byte {
	data, err := runGit(ctx, repoDir, "show", spec)
	if err != nil {
		return nil
	}
	if utf8.Valid(data) {
		return data
	}
	if decoded, err := codec.Decode(data, "cp1251"); err == nil {
		return []byte(decoded)
	}
	return data
}

func splitNullTerminated(raw []byte) []string {
	if len(raw) == 0 {
		return nil
	}
	parts := bytes.Split(raw, []byte{0})
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if len(p) > 0 {
			out = append(out, string(p))
		}
	}
	return out
}

func runGit(ctx context.Context, dir string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	if dir != "" {
		cmd.Dir = dir
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return stdout.Bytes(), nil
}
