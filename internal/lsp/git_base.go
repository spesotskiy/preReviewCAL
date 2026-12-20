package lsp

import (
	"prereviewcal/internal/codec"
	"prereviewcal/internal/config"
	"prereviewcal/internal/gitdiff"
)

// SetGitBaseLoader installs the loader used to obtain the Git HEAD baseline
// for an open document. A nil loader restores the default gitdiff.ReadHeadBlob
// implementation. It is safe for concurrent use.
func (s *Server) SetGitBaseLoader(fn func(docPath string) ([]byte, bool)) {
	s.mu.Lock()
	s.gitBaseLoader = fn
	s.mu.Unlock()
}

func defaultGitBase(docPath string) ([]byte, bool) {
	base, ok, err := gitdiff.ReadHeadBlob(docPath)
	if err != nil || !ok {
		return nil, false
	}
	return base, true
}

// gitBaseForSnapshot returns the Git HEAD contents of the snapshot's file,
// decoded to UTF-8 when cfg selects one of the 8-bit NAV encodings so it is
// comparable with the editor's UTF-8 buffer. ok is false for untitled buffers
// (empty snap.Path), files outside Git, untracked files, and repos without a
// HEAD commit.
func (s *Server) gitBaseForSnapshot(snap DocumentSnapshot, cfg *config.Config) ([]byte, bool) {
	if snap.Path == "" {
		return nil, false
	}
	s.mu.Lock()
	loader := s.gitBaseLoader
	s.mu.Unlock()
	var base []byte
	var ok bool
	if loader != nil {
		base, ok = loader(snap.Path)
	} else {
		base, ok = defaultGitBase(snap.Path)
	}
	if !ok {
		return nil, false
	}
	if cfg == nil {
		cfg = config.Default()
	}
	enc, err := codec.NormalizeEncoding(cfg.Encoding)
	if err != nil || (enc != "cp866" && enc != "cp1251") {
		return base, true
	}
	decoded, decErr := codec.Decode(base, enc)
	if decErr != nil {
		return base, true
	}
	return []byte(decoded), true
}
