package lsp

import (
	"context"
	"encoding/json"
	"strings"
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
	st := s.WorkspaceStore()
	if st == nil {
		return []SymbolInformation{}, nil
	}
	snap := st.Snapshot()
	if snap == nil {
		return []SymbolInformation{}, nil
	}
	matches := snap.SearchSymbols(p.Query, 200)
	enc := s.PositionEncoding()
	out := make([]SymbolInformation, 0, len(matches))

	// Converters are built at most once per entry (keyed by entry pointer).
	type convKey struct {
		objectType string
		id         int
	}
	converters := make(map[convKey]*Converter)
	convertFor := func(objectType string, id int, raw []byte) *Converter {
		key := convKey{objectType: objectType, id: id}
		if conv, ok := converters[key]; ok {
			return conv
		}
		conv := NewConverter(string(raw), enc)
		converters[key] = conv
		return conv
	}

	for _, m := range matches {
		uri := m.URI
		if uri == "" && m.Path != "" {
			uri = PathToFileURI(m.Path)
		}
		kind := SymbolKindClass
		if m.Kind == "procedure" {
			kind = SymbolKindMethod
		}
		rng := workspaceSymbolRange(m.Line, m.Start, m.End)
		if entry := snap.Entry(m.ObjectType, m.ObjectID); entry != nil && len(entry.Raw) > 0 {
			conv := convertFor(m.ObjectType, m.ObjectID, entry.Raw)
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
