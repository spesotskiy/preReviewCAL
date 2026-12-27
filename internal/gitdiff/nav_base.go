package gitdiff

import (
	"context"
	"errors"
	"strings"
)

var ErrNavBaseRef = errors.New("cannot determine NAV Sync base ref")

// detectNavBaseRef returns a display name and an unambiguous revision for
// rev-parse. A tag named main must never shadow the detected branch. Read
// local refs only, including the remote HEAD cached by Git at clone time.
func detectNavBaseRef(ctx context.Context, root string) (string, string, error) {
	out, err := runNavGit(ctx, root, "for-each-ref", "--format=%(refname)%09%(symref)", "refs/heads", "refs/remotes")
	if err != nil {
		return "", "", err
	}
	refs := make(map[string]string)
	remotes := make(map[string]bool)
	for _, line := range strings.Split(string(out), "\n") {
		ref, target, ok := strings.Cut(strings.TrimSuffix(line, "\r"), "\t")
		if !ok {
			continue
		}
		refs[ref] = target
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
