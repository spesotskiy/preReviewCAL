package lsp

import (
	"context"
	"encoding/json"
	"strings"

	"prereviewcal/internal/config"
	"prereviewcal/internal/objectfile"
	"prereviewcal/internal/rules"
	"prereviewcal/internal/workspace"
)

const utf8BOM = "\xef\xbb\xbf"

// onTypeTriggerCharacters are the characters advertised in the
// documentOnTypeFormattingProvider capability and handled by rules.FormatOnType.
var onTypeTriggerCharacters = map[string]bool{
	"\n": true, ";": true, " ": true, "(": true, ")": true, ".": true, ",": true, ":": true,
}

// registerOnTypeFormatting wires textDocument/onTypeFormatting.
func (s *Server) registerOnTypeFormatting() {
	s.HandleRequest("textDocument/onTypeFormatting", s.handleOnTypeFormatting)
}

// handleOnTypeFormatting returns the edits that the character ch just typed at
// params.position requires. The snapshot already contains ch. Documents that
// are not open, unsupported characters, positions where nothing changes and
// disabled formatting yield an empty, non-nil slice.
func (s *Server) handleOnTypeFormatting(ctx context.Context, params json.RawMessage) (any, error) {
	var p DocumentOnTypeFormattingParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, invalidOnTypeFormattingParams(err)
	}
	if p.TextDocument.URI == "" {
		return nil, &ResponseError{Code: CodeInvalidParams, Message: "invalid onTypeFormatting params: missing textDocument.uri"}
	}
	edits := []FormattingTextEdit{}
	if !onTypeTriggerCharacters[p.Ch] {
		return edits, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	snap, ok := s.DocumentSnapshot(p.TextDocument.URI)
	if !ok {
		return edits, nil
	}
	loaded, err := s.ResolveConfig(snap.Path)
	if err != nil {
		s.log.Debug("lsp on-type formatting config load failed, using defaults", "uri", snap.URI, "err", err)
		loaded = LoadedConfig{Config: config.Default(), LSP: config.DefaultLSP()}
	}
	if !loaded.LSP.EffectiveFormatOnType() {
		return edits, nil
	}

	bom := 0
	if strings.HasPrefix(snap.Text, utf8BOM) {
		bom = len(utf8BOM)
	}
	raw := snap.Text[bom:]
	conv := snap.Converter(s.PositionEncoding())
	rawOffset := conv.PositionToOffset(p.Position) - bom
	if rawOffset < 0 || rawOffset > len(raw) {
		return edits, nil
	}
	obj, ok := s.onTypeObjectFile(snap, raw)
	if !ok || rawOffset > len(obj.Raw) {
		return edits, nil
	}

	matchPath := MatchPathForFile(snap.Path, loaded.ConfigDir)
	store := s.workspaceStoreForPathWithConfig(snap.Path, &loaded)
	rawEdits := rules.FormatOnType(obj, rawOffset, p.Ch, loaded.Config.ForFile(matchPath), onTypeWorkspaceIndex(store))
	if len(rawEdits) == 0 {
		return edits, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	cur, exists := s.DocumentSnapshot(p.TextDocument.URI)
	if !exists || !cur.sameRevision(snap) {
		return edits, nil
	}

	edits = make([]FormattingTextEdit, 0, len(rawEdits))
	prevEnd := 0
	for _, ed := range rawEdits {
		if ed.Start < prevEnd || ed.End < ed.Start || ed.End > len(obj.Raw) {
			s.log.Error("lsp on-type formatting edits out of range", "uri", snap.URI)
			return []FormattingTextEdit{}, nil
		}
		edits = append(edits, FormattingTextEdit{
			Range: Range{
				Start: conv.OffsetToPosition(ed.Start + bom),
				End:   conv.OffsetToPosition(ed.End + bom),
			},
			NewText: ed.NewText,
		})
		prevEnd = ed.End
	}
	return edits, nil
}

// onTypeObjectFile returns the parsed object for the snapshot text raw (BOM
// stripped). It reuses the semantic cache only when that entry was built from
// the same text, and never writes to the cache, so that a keystroke does not
// trigger the full semantic.Bind.
func (s *Server) onTypeObjectFile(snap DocumentSnapshot, raw string) (*objectfile.ObjectFile, bool) {
	s.semMu.Lock()
	cached := s.semCache[CanonicalURI(snap.URI)]
	s.semMu.Unlock()
	if cached != nil && cached.Version == snap.Version && cached.Text == snap.Text && cached.Obj != nil {
		return cached.Obj, true
	}
	head, _ := objectfile.SplitRawLayoutTail([]byte(raw))
	obj, err := objectfile.Parse(head)
	if err != nil || obj == nil {
		return nil, false
	}
	return obj, true
}

// onTypeWorkspaceIndex returns the workspace symbol index of st, or nil when
// there is no store or no snapshot yet.
func onTypeWorkspaceIndex(st *workspace.Store) *objectfile.WorkspaceIndex {
	if st == nil {
		return nil
	}
	snap := st.Snapshot()
	if snap == nil {
		return nil
	}
	return snap.WorkspaceIndex()
}

func invalidOnTypeFormattingParams(err error) *ResponseError {
	return &ResponseError{Code: CodeInvalidParams, Message: "invalid onTypeFormatting params: " + err.Error()}
}
