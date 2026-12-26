package navmcp

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A data directory reached through a link into the workspace must be refused
// before navlock creates it, so nothing is written into the repository.
func TestDataDirLinkedIntoWorkspaceIsRefused(t *testing.T) {
	base := isolateState(t)
	repo := gitRepo(t)
	cfg := trustedConfig(t, t.TempDir(), fakeFinsql(t))
	store := filepath.Join(repo, "store")
	if err := os.Mkdir(store, 0o700); err != nil {
		t.Fatal(err)
	}
	linkDir(t, store, filepath.Join(base, "prereviewcal"))
	var out, errb bytes.Buffer
	if code := Run(context.Background(), []string{"--workspace", repo, "--config", cfg}, strings.NewReader(""), &out, &errb); code != ExitUsage {
		t.Fatalf("exit %d, want %d; stderr %q", code, ExitUsage, errb.String())
	}
	if out.Len() != 0 {
		t.Fatalf("refused launch wrote protocol output: %q", out.String())
	}
	if _, err := os.Stat(filepath.Join(store, "navsync")); !os.IsNotExist(err) {
		t.Fatalf("data directory was created inside the workspace (stat err %v)", err)
	}
}

// The same link to a directory outside the workspace is an ordinary data directory.
func TestDataDirLinkedOutsideWorkspaceIsAccepted(t *testing.T) {
	base := isolateState(t)
	repo := gitRepo(t)
	cfg := trustedConfig(t, t.TempDir(), fakeFinsql(t))
	external := t.TempDir()
	linkDir(t, external, filepath.Join(base, "prereviewcal"))
	var out, errb bytes.Buffer
	in := strings.NewReader(initReq + "\n" + initDone + "\n")
	if code := Run(context.Background(), []string{"--workspace", repo, "--config", cfg}, in, &out, &errb); code != ExitOK {
		t.Fatalf("exit %d, want %d; stderr %q", code, ExitOK, errb.String())
	}
}
