package cli

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestUnifiedDiffApplyExact(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not installed")
	}
	tests := []struct {
		name, path    string
		before, after []byte
	}{
		{"insert-start", "a.txt", []byte("a\nb\n"), []byte("x\na\nb\n")},
		{"insert-end", "a.txt", []byte("a\n"), []byte("a\nx\n")},
		{"replace-delete", "a.txt", []byte("a\nb\nc\n"), []byte("a\nc\n")},
		{"separate", "folder/space café.txt", []byte("1\n2\n3\n4\n5\n6\n7\n8\n9\n10\n"), []byte("x\n2\n3\n4\n5\n6\n7\n8\n9\ny\n")},
		{"empty", "empty.txt", nil, []byte("x\n")},
		{"no-final-newline", "a.txt", []byte("old"), []byte("new")},
		{"crlf", "a.txt", []byte("one\r\ntwo\r\nthree\r\n"), []byte("one\r\nchanged\r\nthree\r\n")},
		{"final-newline", "a.txt", []byte("old\n"), []byte("old")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			runGit := func(args ...string) {
				t.Helper()
				cmd := exec.Command(git, args...)
				cmd.Dir = dir
				if b, e := cmd.CombinedOutput(); e != nil {
					t.Fatalf("git %v: %v\n%s", args, e, b)
				}
			}
			runGit("init", "-q")
			target := filepath.Join(dir, filepath.FromSlash(tt.path))
			if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(target, tt.before, 0644); err != nil {
				t.Fatal(err)
			}
			patch := UnifiedDiff(tt.path, tt.before, tt.after)
			if patch == "" {
				t.Fatal("expected patch")
			}
			if strings.Contains(patch, "@@ ...") {
				t.Fatal("fake hunk header")
			}
			if tt.name == "separate" && strings.Count(patch, "\n@@ ") != 2 {
				t.Fatalf("expected two separate hunks:\n%s", patch)
			}
			p := filepath.Join(dir, "change.patch")
			if err := os.WriteFile(p, []byte(patch), 0644); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(git, "-c", "core.autocrlf=false", "apply", "--check", p)
			cmd.Dir = dir
			if b, e := cmd.CombinedOutput(); e != nil {
				t.Fatalf("apply --check: %v\n%s\n%s", e, b, patch)
			}
			runGit("-c", "core.autocrlf=false", "apply", p)
			got, err := os.ReadFile(target)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, tt.after) {
				t.Fatalf("got %q, want %q\n%s", got, tt.after, patch)
			}
		})
	}
}

func TestUnifiedDiffNoopAndSparseLarge(t *testing.T) {
	if got := UnifiedDiff("a.txt", []byte("same\r\n"), []byte("same\r\n")); got != "" {
		t.Fatalf("noop = %q", got)
	}
	var before, after strings.Builder
	for i := 0; i < 100000; i++ {
		before.WriteString("line\n")
		after.WriteString("line\n")
	}
	after.WriteString("extra\n")
	got := UnifiedDiff("large.txt", []byte(before.String()), []byte(after.String()))
	if !strings.Contains(got, "@@ ") || strings.Contains(got, "@@ ...") {
		t.Fatal("invalid hunk")
	}
}

func TestFullFilePreviewUsesRepositoryRelativePaths(t *testing.T) {
	repo := initTestRepo(t)
	sub := filepath.Join(repo, "objects")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(sub, "rules.json")
	writeFile(t, cfg, "{}")
	copyFixture(t, filepath.Join("cal001_unused_local", "input"), sub)
	const name = "c50001 - Unused Local Var.txt"
	var stdout, stderr bytes.Buffer
	args := []string{"fix", "--diff", "--config", cfg, "--only", "CAL001", filepath.Join(sub, name)}
	if code := Run(args, &stdout, &stderr); code != 0 {
		t.Fatalf("preview exit=%d stdout=%s stderr=%s", code, &stdout, &stderr)
	}
	p := filepath.Join(t.TempDir(), "full.patch")
	writeFile(t, p, stdout.String())
	runGitCmd(t, repo, "apply", "--check", p)
	runGitCmd(t, repo, "apply", p)
	var checkOut bytes.Buffer
	if code := Run([]string{"check", "--config", cfg, "--only", "CAL001", filepath.Join(sub, name)}, &checkOut, &stderr); code != 0 {
		t.Fatalf("patch didn't apply the fix: exit=%d stdout=%s stderr=%s", code, &checkOut, &stderr)
	}
}
