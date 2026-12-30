package testscenarios

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

type idRange struct {
	lo, hi int
}

// IDFilter matches object IDs against a parsed NAV ID filter expression.
type IDFilter struct {
	ranges []idRange
}

func parseNonNegativeInt(s string) (int, error) {
	if s == "" {
		return 0, fmt.Errorf("empty number")
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, fmt.Errorf("invalid number %q", s)
		}
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0, fmt.Errorf("invalid number %q: %w", s, err)
	}
	return n, nil
}

// ParseIDFilter parses expressions like "134000", "134000|134074,137082",
// "134000..134100", "134000..", "..134100" and combinations thereof.
// An empty/whitespace-only expression returns nil, nil.
func ParseIDFilter(expr string) (*IDFilter, error) {
	trimmed := strings.TrimSpace(expr)
	if trimmed == "" {
		return nil, nil
	}
	// Split on '|' or ','.
	var parts []string
	start := 0
	for i := 0; i <= len(trimmed); i++ {
		if i == len(trimmed) || trimmed[i] == '|' || trimmed[i] == ',' {
			parts = append(parts, trimmed[start:i])
			start = i + 1
		}
	}
	f := &IDFilter{}
	for _, rawPart := range parts {
		part := strings.TrimSpace(rawPart)
		if part == "" {
			return nil, fmt.Errorf("invalid ID filter %q: empty item", expr)
		}
		if idx := strings.Index(part, ".."); idx >= 0 {
			loStr := strings.TrimSpace(part[:idx])
			hiStr := strings.TrimSpace(part[idx+2:])
			if strings.Contains(hiStr, "..") {
				return nil, fmt.Errorf("invalid ID filter %q: too many ranges in %q", expr, part)
			}
			lo := 0
			hi := int(^uint(0) >> 1)
			var err error
			if loStr != "" {
				lo, err = parseNonNegativeInt(loStr)
				if err != nil {
					return nil, fmt.Errorf("invalid ID filter %q: %v", expr, err)
				}
			}
			if hiStr != "" {
				hi, err = parseNonNegativeInt(hiStr)
				if err != nil {
					return nil, fmt.Errorf("invalid ID filter %q: %v", expr, err)
				}
			}
			if loStr == "" && hiStr == "" {
				return nil, fmt.Errorf("invalid ID filter %q: empty range", expr)
			}
			if lo > hi {
				return nil, fmt.Errorf("invalid ID filter %q: range %d..%d is reversed", expr, lo, hi)
			}
			f.ranges = append(f.ranges, idRange{lo: lo, hi: hi})
			continue
		}
		if strings.Contains(part, ".") {
			return nil, fmt.Errorf("invalid ID filter %q: invalid range %q", expr, part)
		}
		id, err := parseNonNegativeInt(part)
		if err != nil {
			return nil, fmt.Errorf("invalid ID filter %q: %v", expr, err)
		}
		f.ranges = append(f.ranges, idRange{lo: id, hi: id})
	}
	return f, nil
}

// Matches reports whether id satisfies the filter.
func (f *IDFilter) Matches(id int) bool {
	if f == nil {
		return false
	}
	for _, r := range f.ranges {
		if id >= r.lo && id <= r.hi {
			return true
		}
	}
	return false
}

// FormatIDFilter formats unique positive IDs sorted and joined with '|'.
func FormatIDFilter(ids []int) string {
	seen := make(map[int]bool, len(ids))
	unique := make([]int, 0, len(ids))
	for _, id := range ids {
		if id <= 0 || seen[id] {
			continue
		}
		seen[id] = true
		unique = append(unique, id)
	}
	sort.Ints(unique)
	parts := make([]string, len(unique))
	for i, id := range unique {
		parts[i] = strconv.Itoa(id)
	}
	return strings.Join(parts, "|")
}
