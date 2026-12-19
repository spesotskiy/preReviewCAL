package syntax

import (
	"strings"
	"sync"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/objectfile"
)

type treeViews struct {
	mu sync.Mutex

	objDone bool
	obj     *objectfile.ObjectFile
	objErr  error

	codeDone bool
	code     *cal.CodeSection
}

// ObjectFile returns an *objectfile.ObjectFile view of the tree. The view uses
// the existing objectfile parser for section/metadata extraction so rules keep
// working unchanged while the CST becomes the source of structural information.
func (t *Tree) ObjectFile() (*objectfile.ObjectFile, error) {
	if t == nil {
		return objectfile.Parse(nil)
	}
	if t.views == nil {
		t.views = &treeViews{}
	}
	t.views.mu.Lock()
	defer t.views.mu.Unlock()
	if !t.views.objDone {
		t.views.obj, t.views.objErr = objectfile.Parse([]byte(t.Raw))
		t.views.objDone = true
	}
	return t.views.obj, t.views.objErr
}

// CodeSection returns a *cal.CodeSection view for the first CODE section in
// the tree, or nil when the file has no CODE section. The raw slice is taken
// from the CST section bounds and parsed with cal.ParseCodeSection so all
// offsets and declarations match the historical representation exactly.
func (t *Tree) CodeSection() *cal.CodeSection {
	if t == nil || t.Root == nil {
		return nil
	}
	if t.views == nil {
		t.views = &treeViews{}
	}
	t.views.mu.Lock()
	defer t.views.mu.Unlock()
	if !t.views.codeDone {
		if raw, ok := t.codeSectionRaw(); ok {
			t.views.code = cal.ParseCodeSection(raw)
		}
		t.views.codeDone = true
	}
	return t.views.code
}

// CodeSectionRaw returns the raw CODE section body slice and true when the
// tree contains a CODE section. The slice boundaries follow the NAV layout
// (the body starts after the section's opening "{" line and ends at the start
// of the closing "}" line).
func (t *Tree) CodeSectionRaw() (string, bool) {
	if t == nil {
		return "", false
	}
	return t.codeSectionRaw()
}

func (t *Tree) codeSectionRaw() (string, bool) {
	if t.Root == nil {
		return "", false
	}
	var sec *Node
	t.Root.Walk(func(n *Node) bool {
		if sec != nil {
			return false
		}
		if n.Kind == KindSection && n.Name == "CODE" {
			sec = n
			return false
		}
		return true
	})
	if sec == nil {
		return "", false
	}
	var open, closeTok *Token
	for i := range sec.Tokens {
		tok := &sec.Tokens[i]
		if tok.Kind == TokLBrace && open == nil {
			open = tok
		}
		if tok.Kind == TokRBrace && open != nil {
			closeTok = tok
		}
	}
	if open == nil {
		return "", false
	}
	raw := t.Raw
	bodyStart := nextLineEndRaw(raw, lineStartOfRaw(raw, open.Start))
	bodyEnd := len(raw)
	if closeTok != nil {
		bodyEnd = lineStartOfRaw(raw, closeTok.Start)
	}
	if bodyStart < 0 || bodyStart > len(raw) {
		bodyStart = len(raw)
	}
	if bodyEnd < bodyStart || bodyEnd > len(raw) {
		bodyEnd = bodyStart
	}
	return raw[bodyStart:bodyEnd], true
}

// VarOutline describes one variable, parameter or return declaration found in
// a procedure/trigger outline. All offsets are absolute byte offsets in
// Tree.Raw.
type VarOutline struct {
	Name       string
	RawName    string
	ID         string
	IsQuoted   bool
	IsVarParam bool
	IsParam    bool
	TypeText   string
	DeclText   string
	NameStart  int
	NameEnd    int
	Start      int
	End        int
}

// ProcOutline is a fast structural outline of one CODE procedure/event.
// All offsets are absolute byte offsets in Tree.Raw.
type ProcOutline struct {
	Name        string
	RawName     string
	ID          string
	IsLocal     bool
	IsEvent     bool
	Attributes  []string
	Start       int
	End         int
	HeaderStart int
	HeaderEnd   int
	BodyStart   int
	BodyEnd     int
	Params      []VarOutline
	LocalVars   []VarOutline
}

// CodeOutline groups global declarations and procedure outlines of the CODE
// section.
type CodeOutline struct {
	Globals []VarOutline
	Procs   []ProcOutline
}

// FastProcHeaders returns a fast structural list of the CODE procedures from
// the CST (names, IDs, attributes, parameters, local variables and spans). It
// is intended to replace manual header/body elision scanners such as the
// historical CAL041 fast path.
func (t *Tree) FastProcHeaders() []ProcOutline {
	return t.FastOutline().Procs
}

// FastGlobalVars returns the global VAR declarations of the CODE section.
func (t *Tree) FastGlobalVars() []VarOutline {
	return t.FastOutline().Globals
}

// FastOutline returns global variables and procedure outlines for CODE.
func (t *Tree) FastOutline() CodeOutline {
	var out CodeOutline
	if t == nil || t.Root == nil {
		return out
	}
	sec := findFirstSection(t.Root, "CODE")
	if sec == nil {
		return out
	}
	for _, ch := range sec.Children {
		if ch == nil {
			continue
		}
		switch ch.Kind {
		case KindVarSection:
			for _, vd := range ch.Children {
				if vd != nil && vd.Kind == KindVarDecl {
					out.Globals = append(out.Globals, buildVarOutline(t.Raw, vd, false))
				}
			}
		case KindProcDecl:
			out.Procs = append(out.Procs, buildProcOutline(t.Raw, ch))
		}
	}
	return out
}

func findFirstSection(root *Node, name string) *Node {
	var sec *Node
	root.Walk(func(n *Node) bool {
		if sec != nil {
			return false
		}
		if n.Kind == KindSection && n.Name == name {
			sec = n
			return false
		}
		return true
	})
	return sec
}

func significantTokens(toks []Token) []Token {
	out := make([]Token, 0, len(toks))
	for _, tok := range toks {
		if tok.Kind == TokEOF || tok.IsTrivia() {
			continue
		}
		out = append(out, tok)
	}
	return out
}

func buildVarOutline(raw string, n *Node, isParam bool) VarOutline {
	vo := VarOutline{Name: n.Name, IsParam: isParam, Start: n.Start, End: n.End}
	if n.Start >= 0 && n.End >= n.Start && n.End <= len(raw) {
		vo.DeclText = strings.TrimSpace(raw[n.Start:n.End])
	}
	toks := significantTokens(n.Tokens)
	i := 0
	if isParam && i < len(toks) && toks[i].IsWord("VAR") {
		vo.IsVarParam = true
		i++
	}
	if i < len(toks) {
		nameTok := toks[i]
		if nameTok.Kind == TokIdent || nameTok.Kind == TokQuotedIdent {
			vo.RawName = nameTok.Text
			vo.IsQuoted = nameTok.Kind == TokQuotedIdent
			vo.NameStart = nameTok.Start
			vo.NameEnd = nameTok.End
			i++
		}
	}
	if i < len(toks) && toks[i].Kind == TokAt {
		i++
		if i < len(toks) && toks[i].Kind == TokNumber {
			vo.ID = toks[i].Text
			i++
		}
	}
	colonIdx := -1
	for j := i; j < len(toks); j++ {
		if toks[j].Kind == TokColon {
			colonIdx = j
			break
		}
	}
	semiIdx := -1
	for j := len(toks) - 1; j >= 0; j-- {
		if toks[j].Kind == TokSemi {
			semiIdx = j
			break
		}
	}
	typeEnd := n.End
	if semiIdx >= 0 && toks[semiIdx].Start >= n.Start {
		typeEnd = toks[semiIdx].Start
	}
	if colonIdx >= 0 && colonIdx+1 < len(toks) {
		typeStart := toks[colonIdx].End
		if typeEnd > typeStart && typeEnd <= len(raw) && typeStart >= 0 {
			vo.TypeText = strings.TrimSpace(raw[typeStart:typeEnd])
		}
	}
	return vo
}

func buildProcOutline(raw string, n *Node) ProcOutline {
	po := ProcOutline{
		Name:        n.Name,
		Start:       n.Start,
		End:         n.End,
		HeaderStart: n.Start,
		BodyStart:   -1,
		BodyEnd:     -1,
	}
	toks := significantTokens(n.Tokens)
	for _, ch := range n.Children {
		if ch == nil {
			continue
		}
		switch ch.Kind {
		case KindAttribute:
			if ch.Name != "" {
				po.Attributes = append(po.Attributes, ch.Name)
			}
		case KindParamList:
			for _, p := range ch.Children {
				if p != nil && p.Kind == KindParam {
					po.Params = append(po.Params, buildVarOutline(raw, p, true))
				}
			}
		case KindVarSection:
			for _, vd := range ch.Children {
				if vd != nil && vd.Kind == KindVarDecl {
					po.LocalVars = append(po.LocalVars, buildVarOutline(raw, vd, false))
				}
			}
		case KindBlock:
			if po.BodyStart < 0 {
				po.BodyStart = ch.Start
				po.BodyEnd = ch.End
			}
		}
	}

	// Determine LOCAL/EVENT keywords before the procedure name.
	depth := 0
	kwIdx := -1
	headerTokenStart := -1
	for i, tok := range toks {
		switch tok.Kind {
		case TokLBracket:
			depth++
			continue
		case TokRBracket:
			if depth > 0 {
				depth--
			}
			continue
		}
		if depth > 0 {
			continue
		}
		if headerTokenStart < 0 {
			headerTokenStart = tok.Start
		}
		if tok.IsWord("LOCAL") {
			po.IsLocal = true
		}
		if tok.IsWord("EVENT") {
			po.IsEvent = true
			kwIdx = i
			break
		}
		if tok.IsWord("PROCEDURE") {
			kwIdx = i
			break
		}
	}
	if headerTokenStart >= 0 {
		po.HeaderStart = headerTokenStart
	}
	if kwIdx >= 0 && kwIdx+1 < len(toks) {
		if po.IsEvent {
			first := toks[kwIdx+1]
			last := first
			for j := kwIdx + 1; j < len(toks); j++ {
				t := toks[j]
				if t.Kind == TokLParen || t.Kind == TokSemi {
					break
				}
				last = t
			}
			if last.End >= first.Start && last.End <= len(raw) {
				po.RawName = strings.TrimSpace(raw[first.Start:last.End])
			}
		} else {
			nameTok := toks[kwIdx+1]
			po.RawName = nameTok.Text
			if kwIdx+2 < len(toks) && toks[kwIdx+2].Kind == TokAt && kwIdx+3 < len(toks) && toks[kwIdx+3].Kind == TokNumber {
				po.ID = toks[kwIdx+3].Text
			}
		}
	}

	// Header ends right before the first local VAR section or body block.
	firstAfterHeader := -1
	for _, ch := range n.Children {
		if ch == nil {
			continue
		}
		if ch.Kind == KindVarSection || ch.Kind == KindBlock {
			if firstAfterHeader < 0 || ch.Start < firstAfterHeader {
				firstAfterHeader = ch.Start
			}
		}
	}
	if firstAfterHeader >= 0 {
		po.HeaderEnd = n.Start
		for _, tok := range toks {
			if tok.Start >= firstAfterHeader {
				break
			}
			if tok.End > po.HeaderEnd {
				po.HeaderEnd = tok.End
			}
		}
	} else {
		po.HeaderEnd = n.End
	}

	// BodyEnd includes a trailing semicolon after END when present.
	if po.BodyStart >= 0 {
		for _, tok := range toks {
			if tok.Start >= po.BodyEnd {
				if tok.Kind == TokSemi {
					po.BodyEnd = tok.End
				}
				break
			}
		}
	}
	return po
}
