package workspace

import (
	"fmt"
	"sort"
	"strings"
)

// ObjectKey identifies an object by its canonical NAV type and numeric ID.
type ObjectKey struct {
	Type string
	ID   int
}

// CanonicalObjectType normalizes a NAV object type case-insensitively and maps
// schema aliases ("Record" -> "Table", "Port" -> "XMLport") to their canonical
// names.
func CanonicalObjectType(objectType string) string {
	switch strings.ToLower(strings.TrimSpace(objectType)) {
	case "table", "record":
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
	default:
		return strings.TrimSpace(objectType)
	}
}

func canonicalObjectKey(k ObjectKey) ObjectKey {
	return ObjectKey{Type: CanonicalObjectType(k.Type), ID: k.ID}
}

func compareObjectKeys(a, b ObjectKey) int {
	if a.Type < b.Type {
		return -1
	}
	if a.Type > b.Type {
		return 1
	}
	if a.ID < b.ID {
		return -1
	}
	if a.ID > b.ID {
		return 1
	}
	return 0
}

func (k ObjectKey) String() string {
	return fmt.Sprintf("%s %d", k.Type, k.ID)
}

// DependentOpenURIs returns the sorted URIs of open overlay buffers that depend
// on at least one changed key. A buffer depends on a changed Table key when the
// table is its SourceTable or appears in ReferencedTables; a buffer also
// depends on a change to its own object key.
func (s *Snapshot) DependentOpenURIs(changedKeys ...ObjectKey) []string {
	if s == nil || len(changedKeys) == 0 || len(s.openOverlayEntries) == 0 {
		return nil
	}
	changedAll := make(map[ObjectKey]bool, len(changedKeys))
	changedTables := make(map[int]bool)
	for _, k := range changedKeys {
		k = canonicalObjectKey(k)
		if k.Type == "" || k.ID <= 0 {
			continue
		}
		changedAll[k] = true
		if k.Type == "Table" {
			changedTables[k.ID] = true
		}
	}
	if len(changedAll) == 0 {
		return nil
	}

	seen := make(map[string]bool)
	var out []string
	for _, entry := range s.openOverlayEntries {
		if entry == nil || entry.Symbols == nil {
			continue
		}
		if seen[entry.URI] {
			continue
		}
		dep := changedAll[entry.Key]
		if !dep && len(changedTables) > 0 {
			syms := entry.Symbols
			if syms.SourceTable > 0 && changedTables[syms.SourceTable] {
				dep = true
			}
			if !dep {
				for _, id := range syms.ReferencedTables {
					if changedTables[id] {
						dep = true
						break
					}
				}
			}
		}
		if dep {
			seen[entry.URI] = true
			out = append(out, entry.URI)
		}
	}
	sort.Strings(out)
	return out
}
