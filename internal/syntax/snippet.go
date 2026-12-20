package syntax

// newSnippetParser returns a parser over a standalone C/AL code fragment, with
// the scanner already in code mode (no OBJECT/CODE structure around it).
func newSnippetParser(src string) *parser {
	return &parser{raw: src, mode: modeCode, toks: make([]Token, 0, len(src)/3+16)}
}

// ParseCodeSnippet parses src as a sequence of C/AL statements up to the end of
// input, the same way a BEGIN..END body is parsed (including the missing ';'
// check between statements). Every problem, including unclosed strings and
// comments, is reported in diags, so len(diags) == 0 means that src is a
// complete run of statements. It never panics.
func ParseCodeSnippet(src string) ([]*Node, []SyntaxDiagnostic) {
	p := newSnippetParser(src)
	var stmts []*Node
	for {
		p.flushTrivia()
		tok := p.peek()
		if tok.Kind == TokEOF {
			break
		}
		before := len(p.toks)
		if tok.Kind == TokSemi {
			m := p.markNode()
			p.consume()
			stmts = append(stmts, p.finishNode(KindEmptyStmt, m, ""))
			continue
		}
		stmt, consumedSemi := p.parseStatement()
		if stmt == nil || len(p.toks) == before {
			p.addDiag(tok.Start, tok.End, "unexpected token in code snippet")
			p.consume()
			continue
		}
		stmts = append(stmts, stmt)
		if !consumedSemi {
			if nxt := p.peek(); nxt.Kind != TokEOF {
				p.addDiag(nxt.Start, nxt.End, "missing ';' after statement")
			}
		}
	}
	p.flushTrivia()
	ensureSnippetDiag(p, stmts)
	return stmts, p.diags
}

// ParseExprSnippet parses src as a single C/AL expression. Input left over after
// the expression is reported as a diagnostic, as is any unclosed token or
// error node. It never panics.
func ParseExprSnippet(src string) (*Node, []SyntaxDiagnostic) {
	p := newSnippetParser(src)
	expr := p.parseExpr()
	p.flushTrivia()
	if tok := p.peek(); tok.Kind != TokEOF {
		p.addDiag(tok.Start, tok.End, "unexpected token after expression")
	}
	p.flushTrivia()
	ensureSnippetDiag(p, []*Node{expr})
	return expr, p.diags
}

// ensureSnippetDiag guarantees that an incomplete snippet never reports zero
// diagnostics: unclosed tokens or error/missing nodes always add one.
func ensureSnippetDiag(p *parser, nodes []*Node) {
	if len(p.diags) > 0 {
		return
	}
	if len(p.unclosed) > 0 || snippetHasErrorNode(nodes) {
		p.addDiag(0, 0, "incomplete code snippet")
	}
}

func snippetHasErrorNode(nodes []*Node) bool {
	for _, n := range nodes {
		if n == nil {
			continue
		}
		if n.Kind == KindError || n.Kind == KindMissing || snippetHasErrorNode(n.Children) {
			return true
		}
	}
	return false
}
