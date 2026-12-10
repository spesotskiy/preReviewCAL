package gitlab

import (
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// DiffLinePos describes how a 1-based line in the new version of a file
// appears inside a GitLab Merge Request diff hunk.
type DiffLinePos struct {
	OldPath string
	NewPath string
	OldLine int  // > 0 for unchanged context lines; 0 for newly added '+' lines
	NewLine int  // 1-based line in the MR head file
	Added   bool // true for '+' lines, false for ' ' context lines
}

// DiffMap indexes all commentable lines present in an MR diff by slash-normalized new path.
type DiffMap struct {
	files map[string]map[int]DiffLinePos
}

var hunkHeaderRE = regexp.MustCompile(`^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@`)

// BuildDiffMap parses GitLab MR diff entries into a lookup table of valid inline positions.
func BuildDiffMap(diffs []MRDiff) *DiffMap {
	dm := &DiffMap{
		files: make(map[string]map[int]DiffLinePos, len(diffs)),
	}
	for _, d := range diffs {
		if d.DeletedFile || d.NewPath == "" || d.Diff == "" {
			continue
		}
		newPath := filepath.ToSlash(d.NewPath)
		oldPath := filepath.ToSlash(d.OldPath)
		if oldPath == "" {
			oldPath = newPath
		}
		lineMap := parseUnifiedDiffHunks(oldPath, newPath, d.Diff)
		if len(lineMap) > 0 {
			dm.files[newPath] = lineMap
		}
	}
	return dm
}

// Lookup returns the diff position metadata for (newPath, newLine) if that line
// appears in the MR diff (either as an added line or a hunk context line).
func (dm *DiffMap) Lookup(newPath string, newLine int) (DiffLinePos, bool) {
	if dm == nil || newLine <= 0 {
		return DiffLinePos{}, false
	}
	lines, ok := dm.files[filepath.ToSlash(newPath)]
	if !ok {
		return DiffLinePos{}, false
	}
	pos, ok := lines[newLine]
	return pos, ok
}

func parseUnifiedDiffHunks(oldPath, newPath, diffText string) map[int]DiffLinePos {
	res := make(map[int]DiffLinePos)
	oldLine := 0
	newLine := 0
	inHunk := false

	rawLines := strings.Split(strings.ReplaceAll(diffText, "\r\n", "\n"), "\n")
	for _, raw := range rawLines {
		if m := hunkHeaderRE.FindStringSubmatch(raw); m != nil {
			oldStart, err1 := strconv.Atoi(m[1])
			newStart, err2 := strconv.Atoi(m[2])
			if err1 == nil && err2 == nil {
				oldLine = oldStart
				newLine = newStart
				inHunk = true
			}
			continue
		}
		if !inHunk || raw == "" {
			continue
		}
		switch raw[0] {
		case '+':
			res[newLine] = DiffLinePos{
				OldPath: oldPath,
				NewPath: newPath,
				OldLine: 0,
				NewLine: newLine,
				Added:   true,
			}
			newLine++
		case '-':
			oldLine++
		case ' ':
			res[newLine] = DiffLinePos{
				OldPath: oldPath,
				NewPath: newPath,
				OldLine: oldLine,
				NewLine: newLine,
				Added:   false,
			}
			oldLine++
			newLine++
		case '\\':
			// "\ No newline at end of file" - does not advance counters.
		}
	}
	return res
}
