package syntax

import "strings"

// Render reconstructs the original input byte-for-byte from the flat lossless
// token stream stored on Tree.Root.
func (t *Tree) Render() string {
	if t == nil {
		return ""
	}
	if t.Root == nil {
		return t.Raw
	}
	var b strings.Builder
	total := 0
	for _, tok := range t.Root.Tokens {
		total += len(tok.Text)
	}
	b.Grow(total)
	for _, tok := range t.Root.Tokens {
		b.WriteString(tok.Text)
	}
	return b.String()
}

// RenderBytes returns the reconstructed input as bytes.
func (t *Tree) RenderBytes() []byte {
	return []byte(t.Render())
}
