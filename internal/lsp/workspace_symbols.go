package lsp

import (
	"context"
	"encoding/json"
	"sort"
	"strings"

	"prereviewcal/internal/workspace"
)

// WorkspaceSymbolParams is the params of the workspace/symbol request.
type WorkspaceSymbolParams struct {
	Query string `json:"query"`
}

// Location is an LSP location: a document URI plus a range.
type Location struct {
	URI   string `json:"uri"`
	Range Range  `json:"range"`
}

// SymbolInformation is one workspace symbol result (LSP SymbolInformation).
type SymbolInformation struct {
	Name          string     `json:"name"`
	Kind          SymbolKind `json:"kind"`
	Location      Location   `json:"location"`
	ContainerName string     `json:"containerName,omitempty"`
}

// registerWorkspaceSymbols wires the workspace/symbol handler.
func (s *Server) registerWorkspaceSymbols() {
	s.HandleRequest("workspace/symbol", s.handleWorkspaceSymbol)
}

const maxWorkspaceSymbolResults = 200

type workspaceSymbolHit struct {
	match workspace.SymbolMatch
	snap  *workspace.Snapshot
}

func workspaceSymbolURI(m workspace.SymbolMatch) string {
	if m.URI != "" {
		return m.URI
	}
	if m.Path != "" {
		return PathToFileURI(m.Path)
	}
	return ""
}

func workspaceSymbolKind(m workspace.SymbolMatch) SymbolKind {
	if m.Kind == "procedure" {
		return SymbolKindMethod
	}
	return SymbolKindClass
}

func (s *Server) handleWorkspaceSymbol(ctx context.Context, params json.RawMessage) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var p WorkspaceSymbolParams
	if trimmed := strings.TrimSpace(string(params)); trimmed != "" && trimmed != "null" {
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, &ResponseError{Code: CodeInvalidParams, Message: "invalid workspaceSymbol params: " + err.Error()}
		}
	}
	stores := s.allWorkspaceStores()
	if len(stores) == 0 {
		return []SymbolInformation{}, nil
	}

	type dedupeKey struct {
		uri        string
		kind       SymbolKind
		objectType string
		objectID   int
		name       string
		line       int
	}
	seen := make(map[dedupeKey]bool)
	hits := make([]workspaceSymbolHit, 0)
	for _, st := range stores {
		if st == nil {
			continue
		}
		snap := st.Snapshot()
		if snap == nil {
			continue
		}
		for _, m := range snap.SearchSymbols(p.Query, maxWorkspaceSymbolResults) {
			key := dedupeKey{
				uri:        workspaceSymbolURI(m),
				kind:       workspaceSymbolKind(m),
				objectType: m.ObjectType,
				objectID:   m.ObjectID,
				name:       m.Name,
				line:       m.Line,
			}
			if seen[key] {
				continue
			}
			seen[key] = true
			hits = append(hits, workspaceSymbolHit{match: m, snap: snap})
		}
	}
	sort.Slice(hits, func(i, j int) bool {
		a, b := hits[i].match, hits[j].match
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
		return workspaceSymbolURI(a) < workspaceSymbolURI(b)
	})
	if len(hits) > maxWorkspaceSymbolResults {
		hits = hits[:maxWorkspaceSymbolResults]
	}

	enc := s.PositionEncoding()
	out := make([]SymbolInformation, 0, len(hits))
	converters := make(map[*workspace.Entry]*Converter)
	convertFor := func(entry *workspace.Entry, raw []byte) *Converter {
		if conv, ok := converters[entry]; ok {
			return conv
		}
		conv := NewConverter(string(raw), enc)
		converters[entry] = conv
		return conv
	}
	for _, hit := range hits {
		m := hit.match
		uri := workspaceSymbolURI(m)
		kind := workspaceSymbolKind(m)
		rng := workspaceSymbolRange(m.Line, m.Start, m.End)
		if entry := hit.snap.Entry(m.ObjectType, m.ObjectID); entry != nil && len(entry.Raw) > 0 {
			conv := convertFor(entry, entry.Raw)
			bom := 0
			if len(entry.Raw) >= 3 && entry.Raw[0] == 0xEF && entry.Raw[1] == 0xBB && entry.Raw[2] == 0xBF {
				bom = 3
			}
			start := m.Start + bom
			end := m.End + bom
			if start < 0 {
				start = 0
			}
			if end < start {
				end = start
			}
			if start > len(entry.Raw) {
				start = len(entry.Raw)
			}
			if end > len(entry.Raw) {
				end = len(entry.Raw)
			}
			rng = Range{Start: conv.OffsetToPosition(start), End: conv.OffsetToPosition(end)}
		}
		if posLess(rng.End, rng.Start) {
			rng.End = rng.Start
		}
		out = append(out, SymbolInformation{
			Name:          m.Name,
			Kind:          kind,
			Location:      Location{URI: uri, Range: rng},
			ContainerName: m.ContainerName,
		})
	}
	return out, nil
}

// workspaceSymbolRange is the fallback range used when no raw bytes are
// available for offset conversion: the match line (1-based in, 0-based out).
func workspaceSymbolRange(line, start, end int) Range {
	l := line - 1
	if l < 0 {
		l = 0
	}
	length := end - start
	if length < 0 {
		length = 0
	}
	return Range{
		Start: Position{Line: l, Character: 0},
		End:   Position{Line: l, Character: length},
	}
}
