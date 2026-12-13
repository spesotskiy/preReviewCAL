package gitdiff

import (
	"fmt"
	"strings"
)

// Snapshot describes the commits used for a comparison. HeadSHA is only
// populated when the current files are read from a commit.
type Snapshot struct {
	BaseSHA string
	HeadSHA string
}

// resolveCommitRange pins both refs before computing their merge base. The
// caller must use the returned SHAs for file discovery and blob reads too.
func resolveCommitRange(root, baseRef, headRef string) (Snapshot, error) {
	base, err := resolveCommit(root, baseRef)
	if err != nil {
		return Snapshot{}, err
	}
	head, err := resolveCommit(root, headRef)
	if err != nil {
		return Snapshot{}, err
	}
	mergeBase, err := ResolveBaseCommit(root, base, head)
	if err != nil {
		return Snapshot{}, err
	}
	return Snapshot{BaseSHA: mergeBase, HeadSHA: head}, nil
}

func resolveCommit(root, ref string) (string, error) {
	out, err := runGit(root, "rev-parse", "--verify", "--end-of-options", ref+"^{commit}")
	if err != nil {
		return "", fmt.Errorf("cannot resolve git commit %q: %w", ref, err)
	}
	return strings.TrimSpace(string(out)), nil
}
