package workspace

import (
	"sort"
	"strconv"
	"strings"
)

// SymbolMatch is one result of a workspace symbol search. For objects Name is
// the display form "<Type> <ID> <ObjectName>", ContainerName is empty, and
// Line/Start/End locate the OBJECT header line. For public procedures Name is
// "<ObjectName>.<ProcName>", ContainerName is the owning object's display
// form, and Line/Start/End come from the procedure signature.
type SymbolMatch struct {
	Name          string
	ContainerName string
	Kind          string // "object" or "procedure"
	ObjectType    string
	ObjectID      int
	ObjectName    string
	Path          string
	URI           string
	Line          int // 1-based
	Start         int // byte offset in file
	End           int // byte offset in file, exclusive
	Score         int
}

// DefaultSymbolSearchLimit is the result cap used when SearchSymbols is
// called with a non-positive limit.
const DefaultSymbolSearchLimit = 200

// Ranking tiers, higher is better. Exact shortcut / type+ID and pure-ID
// matches outrank exact names, which outrank prefix matches, which outrank
// substring matches.
const (
	symbolScoreExactID   = 1000
	symbolScoreExactName = 800
	symbolScorePrefix    = 700
	symbolScoreSubstring = 600
)

// SearchSymbols searches the winning entries of the snapshot (so open buffer
// overlays are reflected automatically) for objects and public procedures
// matching query (case-insensitive). Supported forms include Object Designer
// shorthands ("t36", "cu80", "c80", "p42", "x50000"), type+ID ("table 36"),
// pure numeric IDs ("36"), object name substrings ("Sales Header"), public
// procedure names ("Post", "CalcAmount"), and "<ObjectName>.<ProcName>".
// An empty query returns the top objects in deterministic (type, ID) order.
func (s *Snapshot) SearchSymbols(query string, limit int) []SymbolMatch {
	if limit <= 0 {
		limit = DefaultSymbolSearchLimit
	}
	out := make([]SymbolMatch, 0)
	if s == nil || len(s.entries) == 0 {
		return out
	}

	eq := normalizeSearchText(query)
	if eq == "" {
		for _, entry := range s.sortedEntries() {
			out = append(out, objectSymbolMatch(entry, 0))
		}
		if len(out) > limit {
			out = out[:limit]
		}
		return out
	}

	shortcutKey, hasShortcut := parseShorthandSymbolQuery(eq, s.naming)
	typeIDKey, hasTypeID := parseTypeIDSymbolQuery(eq, s.naming)
	pureID, hasPureID := parsePureIDSymbolQuery(eq)
	dottedObj, dottedProc, hasDotted := splitDottedSymbolQuery(eq)

	for _, entry := range s.entries {
		if entry == nil || entry.Symbols == nil {
			continue
		}
		syms := entry.Symbols
		objType := CanonicalObjectType(syms.ObjectType)
		if entry.Key.Type != "" {
			objType = entry.Key.Type
		}
		objID := syms.ObjectID
		if entry.Key.ID > 0 {
			objID = entry.Key.ID
		}
		objName := syms.ObjectName
		display := objectDisplayName(objType, objID, objName)
		key := ObjectKey{Type: objType, ID: objID}

		// Object match.
		objScore := 0
		switch {
		case hasShortcut && key == shortcutKey, hasTypeID && key == typeIDKey, hasPureID && objID == pureID:
			objScore = symbolScoreExactID
		case hasDotted:
			objScore = symbolTierScore(dottedObj, normalizeSearchText(objName))
			if objScore == 0 {
				objScore = symbolTierScore(dottedObj, normalizeSearchText(display))
			}
		default:
			objScore = bestSymbolTier(eq, objName, display)
		}
		if objScore > 0 {
			out = append(out, objectSymbolMatch(entry, objScore))
		}

		// Public procedure matches.
		container := display
		for _, proc := range syms.PublicProcs {
			procScore := 0
			if hasDotted {
				procTier := symbolTierScore(dottedProc, normalizeSearchText(proc.Name))
				objTier := symbolTierScore(dottedObj, normalizeSearchText(objName))
				if objTier == 0 {
					objTier = symbolTierScore(dottedObj, normalizeSearchText(display))
				}
				if procTier > 0 && objTier > 0 {
					procScore = procTier + objTier - symbolScoreSubstring
				}
			} else {
				procScore = symbolTierScore(eq, normalizeSearchText(proc.Name))
			}
			if procScore == 0 {
				continue
			}
			name := proc.Name
			if objName != "" {
				name = objName + "." + proc.Name
			}
			line := proc.Line
			if line <= 0 {
				line = 1
			}
			out = append(out, SymbolMatch{
				Name:          name,
				ContainerName: container,
				Kind:          "procedure",
				ObjectType:    objType,
				ObjectID:      objID,
				ObjectName:    objName,
				Path:          entry.Path,
				URI:           entry.URI,
				Line:          line,
				Start:         proc.Start,
				End:           proc.End,
				Score:         procScore,
			})
		}
	}

	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Score != b.Score {
			return a.Score > b.Score
		}
		if a.ObjectType != b.ObjectType {
			return a.ObjectType < b.ObjectType
		}
		if a.ObjectID != b.ObjectID {
			return a.ObjectID < b.ObjectID
		}
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		if a.ContainerName != b.ContainerName {
			return a.ContainerName < b.ContainerName
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		return a.Start < b.Start
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

func (s *Snapshot) sortedEntries() []*Entry {
	keys := make([]ObjectKey, 0, len(s.entries))
	for k := range s.entries {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return compareObjectKeys(keys[i], keys[j]) < 0 })
	out := make([]*Entry, 0, len(keys))
	for _, k := range keys {
		if e := s.entries[k]; e != nil {
			out = append(out, e)
		}
	}
	return out
}

func objectDisplayName(objectType string, id int, name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return strings.TrimSpace(objectType + " " + strconv.Itoa(id))
	}
	return objectType + " " + strconv.Itoa(id) + " " + name
}

func objectSymbolMatch(entry *Entry, score int) SymbolMatch {
	syms := entry.Symbols
	objType := syms.ObjectType
	if entry.Key.Type != "" {
		objType = entry.Key.Type
	} else {
		objType = CanonicalObjectType(objType)
	}
	objID := syms.ObjectID
	if entry.Key.ID > 0 {
		objID = entry.Key.ID
	}
	line, start, end := objectHeaderRange(entry.Raw)
	return SymbolMatch{
		Name:          objectDisplayName(objType, objID, syms.ObjectName),
		ContainerName: "",
		Kind:          "object",
		ObjectType:    objType,
		ObjectID:      objID,
		ObjectName:    syms.ObjectName,
		Path:          entry.Path,
		URI:           entry.URI,
		Line:          line,
		Start:         start,
		End:           end,
		Score:         score,
	}
}

// objectHeaderRange returns the 1-based line and byte range of the first
// non-empty line (the OBJECT header in practice). Raw may be empty (defensive
// fallback), in which case the range is line 1, [0, 0).
func objectHeaderRange(raw []byte) (line, start, end int) {
	line = 1
	pos := 0
	for pos < len(raw) {
		lineEnd := pos
		for lineEnd < len(raw) && raw[lineEnd] != '\n' {
			lineEnd++
		}
		contentEnd := lineEnd
		for contentEnd > pos && (raw[contentEnd-1] == '\r' || raw[contentEnd-1] == '\n') {
			contentEnd--
		}
		text := strings.TrimSpace(string(raw[pos:contentEnd]))
		if text != "" {
			return line, pos, contentEnd
		}
		pos = lineEnd + 1
		line++
	}
	return 1, 0, 0
}

func normalizeSearchText(s string) string {
	return strings.Join(strings.Fields(strings.ToLower(strings.TrimSpace(s))), " ")
}

func symbolTierScore(queryLower, candidateLower string) int {
	if queryLower == "" || candidateLower == "" {
		return 0
	}
	switch {
	case candidateLower == queryLower:
		return symbolScoreExactName
	case strings.HasPrefix(candidateLower, queryLower):
		return symbolScorePrefix
	case strings.Contains(candidateLower, queryLower):
		return symbolScoreSubstring
	default:
		return 0
	}
}

func bestSymbolTier(queryLower string, candidates ...string) int {
	best := 0
	for _, c := range candidates {
		if score := symbolTierScore(queryLower, normalizeSearchText(c)); score > best {
			best = score
		}
	}
	return best
}

// parseShorthandSymbolQuery parses "<letters><digits>" queries such as
// "t36", "cu80", "p42" or "x50000". The letter prefix is resolved through
// the snapshot naming configuration first (custom prefixes win), then through
// full type names and built-in Object Designer aliases.
func parseShorthandSymbolQuery(eq string, naming symbolNaming) (ObjectKey, bool) {
	i := 0
	for i < len(eq) && isASCIILetter(eq[i]) {
		i++
	}
	if i == 0 || i >= len(eq) {
		return ObjectKey{}, false
	}
	for j := i; j < len(eq); j++ {
		if eq[j] < '0' || eq[j] > '9' {
			return ObjectKey{}, false
		}
	}
	id, err := strconv.Atoi(eq[i:])
	if err != nil || id <= 0 {
		return ObjectKey{}, false
	}
	typ, ok := resolveObjectPrefix(eq[:i], naming)
	if !ok {
		return ObjectKey{}, false
	}
	return ObjectKey{Type: typ, ID: id}, true
}

func parseTypeIDSymbolQuery(eq string, naming symbolNaming) (ObjectKey, bool) {
	fields := strings.Fields(eq)
	if len(fields) != 2 {
		return ObjectKey{}, false
	}
	id, err := strconv.Atoi(fields[1])
	if err != nil || id <= 0 {
		return ObjectKey{}, false
	}
	typ, ok := resolveObjectTypeWord(fields[0], naming)
	if !ok {
		return ObjectKey{}, false
	}
	return ObjectKey{Type: typ, ID: id}, true
}

func parsePureIDSymbolQuery(eq string) (int, bool) {
	if eq == "" {
		return 0, false
	}
	for i := 0; i < len(eq); i++ {
		if eq[i] < '0' || eq[i] > '9' {
			return 0, false
		}
	}
	id, err := strconv.Atoi(eq)
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}

// splitDottedSymbolQuery splits "<object>.<procedure>" queries at the last
// dot. Both sides must be non-empty after normalization.
func splitDottedSymbolQuery(eq string) (objectPart, procPart string, ok bool) {
	idx := strings.LastIndex(eq, ".")
	if idx <= 0 || idx >= len(eq)-1 {
		return "", "", false
	}
	objectPart = normalizeSearchText(eq[:idx])
	procPart = normalizeSearchText(eq[idx+1:])
	if objectPart == "" || procPart == "" || strings.Contains(procPart, " ") {
		return "", "", false
	}
	return objectPart, procPart, true
}

type symbolNaming interface {
	TypeForPrefix(string) (string, bool)
}

func isASCIILetter(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

var builtinObjectPrefixes = map[string]string{
	"t":  "Table",
	"p":  "Page",
	"r":  "Report",
	"c":  "Codeunit",
	"cu": "Codeunit",
	"x":  "XMLport",
	"q":  "Query",
	"f":  "Form",
	"d":  "Dataport",
	"m":  "MenuSuite",
}

var knownObjectTypeWords = map[string]string{
	"table":     "Table",
	"record":    "Table",
	"page":      "Page",
	"report":    "Report",
	"codeunit":  "Codeunit",
	"xmlport":   "XMLport",
	"port":      "XMLport",
	"query":     "Query",
	"menusuite": "MenuSuite",
	"form":      "Form",
	"dataport":  "Dataport",
}

func resolveObjectPrefix(prefix string, naming symbolNaming) (string, bool) {
	if naming != nil {
		if typ, ok := naming.TypeForPrefix(prefix); ok && strings.TrimSpace(typ) != "" {
			return CanonicalObjectType(typ), true
		}
	}
	if typ, ok := builtinObjectPrefixes[strings.ToLower(prefix)]; ok {
		return typ, true
	}
	if typ, ok := knownObjectTypeWords[strings.ToLower(prefix)]; ok {
		return typ, true
	}
	return "", false
}

func resolveObjectTypeWord(word string, naming symbolNaming) (string, bool) {
	if typ, ok := knownObjectTypeWords[strings.ToLower(word)]; ok {
		return typ, true
	}
	return resolveObjectPrefix(word, naming)
}
