package syntax

import (
	"strings"
	"testing"
)

func TestLargeLayoutTokenCapacityIsBounded(t *testing.T) {
	for _, names := range [][]string{{"RDLDATA"}, {"wordlayout"}, {"rDlDaTa", "WoRdLaYoUt"}} {
		t.Run(strings.Join(names, "+"), func(t *testing.T) {
			src := "\xef\xbb\xbfOBJECT  Report 50200 Demo\r\n{\r\n"
			var spans [][2]int
			for _, name := range names {
				src += "\t" + name + "\r\n\t{"
				start := len(src)
				src += "\r\n" + strings.Repeat("x", 1<<20) + "\r\n\tEND_OF_" + strings.ToUpper(name) + "\r\n"
				spans = append(spans, [2]int{start, len(src)})
				src += "\t}\r\n"
			}
			src += "}\r\n"
			tree := Parse([]byte(src))
			assertTreeInvariants(t, src, tree)
			if !tree.HadBOM || len(tree.Diagnostics) != 0 {
				t.Fatalf("BOM %v, diagnostics %+v", tree.HadBOM, tree.Diagnostics)
			}
			if got := cap(tree.Root.Tokens); got > 512 {
				t.Fatalf("reserved %d tokens for %d bytes of mostly opaque data", got, len(src))
			}
			nodes := tree.Root.FindAll(KindRawLayout)
			if len(nodes) != len(names) {
				t.Fatalf("got %d layouts, want %d", len(nodes), len(names))
			}
			for i, node := range nodes {
				if node.Start != spans[i][0] || node.End != spans[i][1] || node.Name != strings.ToUpper(names[i]) ||
					len(node.Tokens) != 1 || node.Tokens[0].Kind != TokRaw {
					t.Fatalf("unexpected %s layout [%d,%d), want %s %v", node.Name, node.Start, node.End, names[i], spans[i])
				}
				if tr := node.Tokens[0].Trailing; len(tr) != 1 || tr[0].Text != "\t" {
					t.Fatalf("unexpected trailing trivia %v", tr)
				}
			}
		})
	}
}

func TestLayoutLikeTextDoesNotReduceReserve(t *testing.T) {
	for _, line := range []string{"// RDLDATA", "WORDLAYOUTExtra", "MESSAGE('RDLDATA {');"} {
		src := "OBJECT Report 50201 Demo\n{\n  CODE\n  {\n    BEGIN\n      " + line + "\n      {" + strings.Repeat("x", 4096) + "}\n    END.\n  }\n}\n"
		if got := initialTokenCapacity(src); got != len(src)/3+16 {
			t.Errorf("%q reduced reserve to %d", line, got)
		}
	}
}

func TestLayoutMissingSentinelExactDiagnostics(t *testing.T) {
	cases := []struct {
		name     string
		header   string
		sentinel string
	}{
		{name: "RDLDATA", header: "RDLDATA", sentinel: "END_OF_RDLDATA"},
		{name: "WORDLAYOUT", header: "wordlayout", sentinel: "END_OF_WORDLAYOUT"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := "OBJECT Report 50203 Missing Sentinel\r\n" +
				"{\r\n" +
				"  " + tc.header + "\r\n" +
				"  {\r\n" +
				"    <Report>unterminated\r\n" +
				"  }\r\n" +
				"}\r\n"
			rawStart := strings.Index(src, "{\r\n    <Report>") + 1
			tree := Parse([]byte(src))
			assertTreeInvariants(t, src, tree)

			n := len(src)
			wantDiags := []struct {
				start, end int
				line       int
				msg        string
			}{
				{n - 1, n, 7, "missing " + tc.sentinel},
				{n - 1, n, 7, "missing '}' to close section " + strings.ToUpper(tc.header)},
				{n - 1, n, 7, "missing '}' to close object"},
			}
			if len(tree.Diagnostics) != len(wantDiags) {
				t.Fatalf("diagnostics = %+v, want %d entries", tree.Diagnostics, len(wantDiags))
			}
			for i, want := range wantDiags {
				got := tree.Diagnostics[i]
				if got.Start != want.start || got.End != want.end || got.Line != want.line || got.Message != want.msg || got.Code != DiagCodeSyntax {
					t.Fatalf("diagnostic[%d] = %+v, want [%d,%d) line %d %q", i, got, want.start, want.end, want.line, want.msg)
				}
			}

			rawNodes := tree.Root.FindAll(KindRawLayout)
			if len(rawNodes) != 1 {
				t.Fatalf("RawLayout nodes = %d, want 1", len(rawNodes))
			}
			raw := rawNodes[0]
			if raw.Start != rawStart || raw.End != n {
				t.Fatalf("RawLayout span = [%d,%d), want [%d,%d)", raw.Start, raw.End, rawStart, n)
			}
			if raw.Name != strings.ToUpper(tc.header) {
				t.Fatalf("RawLayout Name = %q, want %q", raw.Name, strings.ToUpper(tc.header))
			}
			if raw.Text != src[rawStart:n] {
				t.Fatal("RawLayout Text mismatch")
			}
			if len(raw.Tokens) != 1 {
				t.Fatalf("RawLayout Tokens = %d, want 1", len(raw.Tokens))
			}
			if tok := raw.Tokens[0]; tok.Kind != TokRaw || tok.Start != rawStart || tok.End != n || tok.Text != raw.Text {
				t.Fatalf("RawLayout token = %+v", tok)
			}
		})
	}
}
