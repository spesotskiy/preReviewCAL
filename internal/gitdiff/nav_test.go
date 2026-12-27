package gitdiff

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"prereviewcal/internal/config"
)

func TestReadNavIdentityAndBranchFiles(t *testing.T) {
	ctx := context.Background()
	repo := navBaseRepo(t)
	naming := config.Default().FileNaming

	// Base commit has COD50000.txt and PAG50001.txt.
	if err := os.WriteFile(filepath.Join(repo, "COD50000.txt"), []byte("OBJECT Codeunit 50000 BaseCU\n{\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "PAG50001.txt"), []byte("OBJECT Page 50001 BasePage\n{\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	navBaseGit(t, repo, "add", "-A")
	navBaseGit(t, repo, "commit", "-m", "add objects")

	// Feature branch modifies COD50000, adds untracked TAB50002, and leaves PAG50001 untouched.
	navBaseGit(t, repo, "checkout", "-b", "feat/sync")
	if err := os.WriteFile(filepath.Join(repo, "COD50000.txt"), []byte("OBJECT Codeunit 50000 ChangedCU\n{\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	navBaseGit(t, repo, "add", "COD50000.txt")
	navBaseGit(t, repo, "commit", "-m", "modify cod50000")

	if err := os.WriteFile(filepath.Join(repo, "TAB50002.txt"), []byte("OBJECT Table 50002 NewTab\n{\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "notes.md"), []byte("ignored non-object\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	id, err := ReadNavIdentity(ctx, repo, "")
	if err != nil {
		t.Fatalf("ReadNavIdentity: %v", err)
	}
	if id.Branch != "feat/sync" {
		t.Fatalf("Branch = %q, want feat/sync", id.Branch)
	}
	if id.BaseRef != "master" || id.BaseFullRef != "refs/heads/master" {
		t.Fatalf("BaseRef = %q (%q), want master (refs/heads/master)", id.BaseRef, id.BaseFullRef)
	}
	if id.HeadSHA == "" || id.BaseTipSHA == "" || id.MergeBaseSHA != id.BaseTipSHA {
		t.Fatalf("unexpected SHAs: %+v", id)
	}

	changed, err := ListNavBranchFiles(ctx, id.Root, id.MergeBaseSHA, naming)
	if err != nil {
		t.Fatalf("ListNavBranchFiles: %v", err)
	}
	wantChanged := []string{"COD50000.txt", "TAB50002.txt"}
	if !reflect.DeepEqual(changed, wantChanged) {
		t.Fatalf("changed = %v, want %v", changed, wantChanged)
	}

	wtFiles, err := ListNavWorktreeFiles(ctx, id.Root, naming)
	if err != nil {
		t.Fatalf("ListNavWorktreeFiles: %v", err)
	}
	wantWT := []string{"COD50000.txt", "PAG50001.txt", "TAB50002.txt"}
	if !reflect.DeepEqual(wtFiles, wantWT) {
		t.Fatalf("worktree files = %v, want %v", wtFiles, wantWT)
	}

	blobs, err := ReadNavBaseBlobs(ctx, id.Root, id.BaseTipSHA, []string{"COD50000.txt", "TAB50002.txt"})
	if err != nil {
		t.Fatalf("ReadNavBaseBlobs: %v", err)
	}
	if string(blobs["COD50000.txt"]) != "OBJECT Codeunit 50000 BaseCU\n{\n}\n" {
		t.Fatalf("base blob COD50000 = %q", string(blobs["COD50000.txt"]))
	}
	if _, exists := blobs["TAB50002.txt"]; exists {
		t.Fatalf("expected TAB50002.txt absent from base blobs")
	}
}

func TestReadNavIdentityMissingBaseReturnsErrNavBaseRef(t *testing.T) {
	repo := navBaseRepo(t)
	_, err := ReadNavIdentity(context.Background(), repo, "refs/heads/missing")
	if !errors.Is(err, ErrNavBaseRef) {
		t.Fatalf("err = %v, want ErrNavBaseRef", err)
	}
}
