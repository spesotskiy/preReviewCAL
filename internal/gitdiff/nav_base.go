package gitdiff

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
)

var ErrNavBaseRef = errors.New("cannot determine NAV Sync base ref")

// NavBaseRef is one local or remote-tracking branch that NAV Sync can use as a base.
type NavBaseRef struct {
	// Ref is the full name, refs/heads/... or refs/remotes/...
	Ref string
	// Name is the short name shown to the user, such as "A" or "origin/main".
	Name   string
	Remote bool
}

// NavBaseRefs is the catalog of bases a user can choose from. AutoRef is the
// short name that auto-detection picks, or "" when it is ambiguous or missing.
type NavBaseRefs struct {
	AutoRef  string
	Branches []NavBaseRef
}

// readNavRefs maps every local and remote-tracking ref to its symbolic target,
// or to "" for a direct ref. A single for-each-ref call serves both the
// detector and the catalog.
func readNavRefs(ctx context.Context, root string) (map[string]string, error) {
	out, err := runNavGit(ctx, root, "for-each-ref", "--format=%(refname)%09%(symref)", "refs/heads", "refs/remotes")
	if err != nil {
		return nil, err
	}
	refs := make(map[string]string)
	for _, line := range strings.Split(string(out), "\n") {
		ref, target, ok := strings.Cut(strings.TrimSuffix(line, "\r"), "\t")
		if !ok {
			continue
		}
		refs[ref] = target
	}
	return refs, nil
}

// detectNavBaseRef returns a display name and an unambiguous revision for
// rev-parse. A tag named main must never shadow the detected branch. Read
// local refs only, including the remote HEAD cached by Git at clone time.
func detectNavBaseRef(ctx context.Context, root string) (string, string, error) {
	refs, err := readNavRefs(ctx, root)
	if err != nil {
		return "", "", err
	}
	return detectNavBaseFromRefs(refs)
}

func detectNavBaseFromRefs(refs map[string]string) (string, string, error) {
	remotes := make(map[string]bool)
	for ref := range refs {
		if tail, ok := strings.CutPrefix(ref, "refs/remotes/"); ok {
			remote, _, _ := strings.Cut(tail, "/")
			remotes[remote] = true
		}
	}
	remote := "origin"
	if len(remotes) == 1 {
		for name := range remotes {
			remote = name
		}
	}
	prefix := "refs/remotes/" + remote + "/"
	var name string
	if target, ok := refs[prefix+"HEAD"]; ok {
		name, ok = strings.CutPrefix(target, prefix)
		if !ok || validateNavBaseRef(name) != nil {
			return "", "", ErrNavBaseRef
		}
	} else {
		// With no default branch metadata, don't infer the base from the
		// active feature branch, or guess between main and master.
		for _, candidate := range []string{"main", "master"} {
			_, local := refs["refs/heads/"+candidate]
			_, tracked := refs[prefix+candidate]
			if local || tracked {
				if name != "" {
					return "", "", ErrNavBaseRef
				}
				name = candidate
			}
		}
	}
	if name != "" {
		if _, ok := refs["refs/heads/"+name]; ok {
			return name, "refs/heads/" + name, nil
		}
		if _, ok := refs[prefix+name]; ok {
			return remote + "/" + name, prefix + name, nil
		}
	}
	return "", "", ErrNavBaseRef
}

// ListNavBaseRefs lists the local and remote-tracking branches of the
// repository at root, together with the auto-detected base. It only reads
// refs: no fetch, checkout, index or config write, and no optional locks.
// Symbolic refs such as refs/remotes/origin/HEAD are left out, and the
// branches are sorted local first, then remote, each by full ref name.
func ListNavBaseRefs(ctx context.Context, root string) (NavBaseRefs, error) {
	refs, err := readNavRefs(ctx, root)
	if err != nil {
		return NavBaseRefs{}, err
	}
	out := NavBaseRefs{Branches: []NavBaseRef{}}
	if name, _, err := detectNavBaseFromRefs(refs); err == nil {
		out.AutoRef = name
	}
	for ref, target := range refs {
		if target != "" {
			continue
		}
		switch {
		case strings.HasPrefix(ref, "refs/heads/"):
			out.Branches = append(out.Branches, NavBaseRef{Ref: ref, Name: strings.TrimPrefix(ref, "refs/heads/")})
		case strings.HasPrefix(ref, "refs/remotes/") && !strings.HasSuffix(ref, "/HEAD"):
			out.Branches = append(out.Branches, NavBaseRef{Ref: ref, Name: strings.TrimPrefix(ref, "refs/remotes/"), Remote: true})
		}
	}
	sort.Slice(out.Branches, func(i, j int) bool {
		a, b := out.Branches[i], out.Branches[j]
		if a.Remote != b.Remote {
			return !a.Remote
		}
		return a.Ref < b.Ref
	})
	return out, nil
}

// resolveNavBase returns the display name and the exact ref to read. A bare
// commit has no full ref. The picker supplies a full name, bypassing Git's
// shorthand resolution and any matching tag.
func resolveNavBase(ctx context.Context, root, baseRef string) (string, string, error) {
	if baseRef == "" {
		return detectNavBaseRef(ctx, root)
	}
	if err := validateNavBaseRef(baseRef); err != nil {
		return "", "", err
	}
	if strings.HasPrefix(baseRef, "refs/") {
		// resolveNavCommit verifies the branch by exact name.
		return baseRef, baseRef, nil
	}
	out, err := runNavGit(ctx, root, "rev-parse", "--verify", "--symbolic-full-name", "--end-of-options", baseRef)
	if err != nil {
		return "", "", fmt.Errorf("%w %q: %w", ErrNavBaseRef, baseRef, err)
	}
	full := strings.TrimRight(string(out), "\r\n")
	if !strings.HasPrefix(full, "refs/") {
		return baseRef, "", nil
	}
	return baseRef, full, nil
}
