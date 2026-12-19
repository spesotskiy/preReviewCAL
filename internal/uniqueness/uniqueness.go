// Package uniqueness implements the shared foundation for rules that enforce
// uniqueness of numeric IDs introduced by git merges (CAL040 and successors).
//
// A "priority source" is a git ref whose object tree is authoritative: numeric
// object IDs present there are immutable. Duplicates among the diff-changed
// (incoming) objects are auto-renumbered upward from the maximum used ID inside
// the configured per-type range (default 50000-99999).
//
// When the priority ref is absent, the baseline consists of the current repo
// files (git ls-files) excluding the diff-changed ones.
package uniqueness

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"prereviewcal/internal/config"
	"prereviewcal/internal/gitdiff"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/objectfile"
)

// BaselineObject is one (type, id) claim from the priority baseline tree.
type BaselineObject struct {
	ObjectType string
	ID         int
	Path       string // repo-relative slash path
}

// Incoming is one diff-changed object file participating in renumbering.
type Incoming struct {
	RelPath    string
	ObjectType string
	ID         int
	ObjectName string
	IsNew      bool // file did not exist in the git base (added by the merge)
	HeaderLine int  // line of the OBJECT header (for diagnostics)
}

// Conflict is an unresolvable duplicate: renumbering would silently corrupt an
// already-shipped object, so it must be resolved manually.
type Conflict struct {
	RelPath string
	Line    int
	Message string
	// MessageKey / MessageArgs carry the internal/i18n catalog key and format
	// arguments; Message remains the canonical English rendering (asserted by
	// tests and report output).
	MessageKey  string
	MessageArgs []any
}

// LocalizedMessage returns the conflict text in the requested language
// ("rus" or "enu"), falling back to the canonical English Message when no
// catalog key is attached.
func (c Conflict) LocalizedMessage(lang string) string {
	return i18n.Message(lang, c.MessageKey, c.MessageArgs, c.Message)
}

// Action tells the engine to renumber one incoming object.
type Action struct {
	RelPath     string
	ObjectType  string
	OldID       int
	NewID       int
	ObjectName  string
	NewFileName string // according to config.FileNaming template
}

// Plan is the result of analyzing baseline + incoming claims.
type Plan struct {
	Actions   map[string]*Action // by RelPath
	Conflicts []Conflict
}

// ActionFor returns the renumber action for a path (nil if none).
func (p *Plan) ActionFor(relPath string) *Action {
	if p == nil {
		return nil
	}
	return p.Actions[relPath]
}

// BaselineFromGitRef builds the baseline ID set from the tree of a git ref:
// object files with the configured extension, identified by filename or header.
func BaselineFromGitRef(repoDir, ref string, naming config.FileNamingConfig) ([]BaselineObject, error) {
	return BaselineFromGitRefExcluding(repoDir, ref, naming, nil)
}

// BaselineFromGitRefExcluding builds a baseline from a pinned tree while
// excluding paths whose claims are supplied by the incoming side.
func BaselineFromGitRefExcluding(repoDir, ref string, naming config.FileNamingConfig, excludeRel map[string]bool) ([]BaselineObject, error) {
	paths, err := gitdiff.LsTreeObjects(repoDir, ref, naming)
	if err != nil {
		return nil, fmt.Errorf("git ls-tree %s: %w", ref, err)
	}
	return baselineFromPaths(repoDir, ref, paths, naming, excludeRel), nil
}

// BaselineFromWorktree builds the baseline from current repo files (git ls-files),
// excluding the diff-changed paths (their claims come from the incoming side).
func BaselineFromWorktree(repoDir string, naming config.FileNamingConfig, excludeRel map[string]bool) ([]BaselineObject, error) {
	paths, err := gitdiff.LsTrackedObjects(repoDir, naming)
	if err != nil {
		return nil, err
	}
	return baselineFromPaths(repoDir, "", paths, naming, excludeRel), nil
}

func baselineFromPaths(repoDir, ref string, paths []string, naming config.FileNamingConfig, exclude map[string]bool) []BaselineObject {
	var out []BaselineObject
	reader := gitdiff.NewBlobReader(repoDir)
	defer reader.Close()
	for _, p := range paths {
		slashPath := filepath.ToSlash(p)
		if exclude != nil && exclude[strings.ToLower(slashPath)] {
			continue
		}
		if !naming.IsObjectFile(slashPath) {
			continue
		}
		objType, id, _, ok := naming.ParseFilename(p)
		if !ok || objType == "" {
			// Non-standard filenames are still object files: their header
			// carries the object type and ID.
			if ref == "" {
				objType, id, _, ok, _ = objectfile.ReadHeader(filepath.Join(repoDir, filepath.FromSlash(slashPath)))
			} else {
				data, err := reader.Read(ref + ":" + slashPath)
				if err != nil {
					continue
				}
				objType, id, _, ok = objectfile.ParseHeader(data)
			}
			if !ok || objType == "" || id <= 0 {
				continue
			}
		}
		out = append(out, BaselineObject{ObjectType: objType, ID: id, Path: slashPath})
	}
	return out
}

// BaselineFromIndex converts an already scanned WorkspaceIndex (symbols dir)
// into baseline claims, excluding paths present in excludeRel.
func BaselineFromIndex(ws *objectfile.WorkspaceIndex, excludeRel map[string]bool) []BaselineObject {
	var out []BaselineObject
	for _, o := range ws.ListObjects() {
		key := strings.ToLower(filepath.ToSlash(o.Path))
		if excludeRel != nil && excludeRel[key] {
			continue
		}
		out = append(out, BaselineObject{ObjectType: o.ObjectType, ID: o.ID, Path: o.Path})
	}
	return out
}

// BuildPlan computes object-ID renumbering for incoming changed files.
//
// Determinism: every source ID (baseline and incoming) is reserved per object
// type before any new ID is allocated, so a renumbered object never takes an ID
// that another incoming file still uses. Among claimants of the same ID,
// the baseline wins, then existing (non-new) incoming files, then new ones;
// within a group the path-sorted order decides. IDs claimed by the priority
// baseline are never changed. A duplicate involving an incoming file that
// already existed in the git base (a modified shipped object) is reported as a
// conflict unless uniqueness.onConflict = "renumber".
func BuildPlan(cfg *config.Config, baseline []BaselineObject, incoming []Incoming) *Plan {
	plan := &Plan{Actions: make(map[string]*Action)}

	claims := make(map[string]map[int]string)
	maxID := make(map[string]int)
	addClaim := func(objType string, id int, path string) {
		t := canonical(objType)
		if claims[t] == nil {
			claims[t] = make(map[int]string)
		}
		claims[t][id] = path
		if id > maxID[t] {
			maxID[t] = id
		}
	}
	lookup := func(objType string, id int) (string, bool) {
		c, ok := claims[canonical(objType)][id]
		return c, ok
	}

	for _, b := range baseline {
		addClaim(b.ObjectType, b.ID, b.Path)
	}

	inc := make([]Incoming, 0, len(incoming))
	for _, f := range incoming {
		if cfg.FileNaming.IsObjectFile(f.RelPath) {
			inc = append(inc, f)
		}
	}
	sort.SliceStable(inc, func(i, j int) bool {
		if inc[i].IsNew != inc[j].IsNew {
			return !inc[i].IsNew
		}
		return strings.ToLower(inc[i].RelPath) < strings.ToLower(inc[j].RelPath)
	})

	conflictMode := cfg.Uniqueness.ConflictMode()

	// Reserve pass: every source ID is claimed before any new ID is allocated.
	// Same-file claims are edits of an existing object and are skipped.
	var contenders []Incoming
	for _, f := range inc {
		if other, taken := lookup(f.ObjectType, f.ID); taken {
			if !strings.EqualFold(other, f.RelPath) {
				contenders = append(contenders, f)
			}
			continue
		}
		addClaim(f.ObjectType, f.ID, f.RelPath)
	}

	for _, f := range contenders {
		if !f.IsNew && conflictMode == "error" {
			other, _ := lookup(f.ObjectType, f.ID)
			args := []any{canonical(f.ObjectType), f.ID, f.RelPath, f.HeaderLine, other}
			plan.Conflicts = append(plan.Conflicts, Conflict{
				RelPath:     f.RelPath,
				Line:        f.HeaderLine,
				Message:     i18n.FormatENU(i18n.MsgCAL040ConflictClaimed, args...),
				MessageKey:  i18n.MsgCAL040ConflictClaimed,
				MessageArgs: args,
			})
			continue
		}
		lo, hi := cfg.Uniqueness.RangeFor(f.ObjectType)
		newID := maxID[canonical(f.ObjectType)] + 1
		if newID < lo {
			newID = lo
		}
		if hi > 0 && newID > hi {
			args := []any{canonical(f.ObjectType), f.ID, f.RelPath, f.HeaderLine, lo, hi}
			plan.Conflicts = append(plan.Conflicts, Conflict{
				RelPath:     f.RelPath,
				Line:        f.HeaderLine,
				Message:     i18n.FormatENU(i18n.MsgCAL040ConflictNoFreeID, args...),
				MessageKey:  i18n.MsgCAL040ConflictNoFreeID,
				MessageArgs: args,
			})
			continue
		}
		addClaim(f.ObjectType, newID, f.RelPath)
		filename := cfg.FileNaming.FormatFilename(canonical(f.ObjectType), newID, f.ObjectName)
		// Keep the spelling of the matching suffix on case-sensitive filesystems.
		filename = strings.TrimSuffix(filename, filepath.Ext(filename)) + filepath.Ext(f.RelPath)

		plan.Actions[f.RelPath] = &Action{
			RelPath:     f.RelPath,
			ObjectType:  canonical(f.ObjectType),
			OldID:       f.ID,
			NewID:       newID,
			ObjectName:  f.ObjectName,
			NewFileName: filename,
		}
	}

	return plan
}

func canonical(objectType string) string {
	// objectfile.CanonicalType equivalent kept local to avoid import cycles noise.
	switch strings.ToLower(objectType) {
	case "table":
		return "Table"
	case "page":
		return "Page"
	case "report":
		return "Report"
	case "codeunit":
		return "Codeunit"
	case "xmlport", "port":
		return "XMLport"
	case "query":
		return "Query"
	case "menusuite":
		return "MenuSuite"
	case "form":
		return "Form"
	case "dataport":
		return "Dataport"
	}
	return objectType
}
