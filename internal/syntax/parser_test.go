package syntax

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/objectfile"
)

func corpusFiles(t *testing.T) []string {
	t.Helper()
	var files []string
	roots := []string{
		filepath.Join("..", "..", "testdata", "cases"),
		filepath.Join("..", "..", "testdata", "symbols"),
	}
	for _, root := range roots {
		err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				return nil
			}
			if strings.EqualFold(filepath.Ext(path), ".txt") {
				files = append(files, path)
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", root, err)
		}
	}
	if len(files) < 50 {
		t.Fatalf("expected at least 50 corpus files, got %d", len(files))
	}
	return files
}

func assertTreeInvariants(t *testing.T, src string, tree *Tree) {
	t.Helper()
	if tree == nil {
		t.Fatal("Parse returned nil tree")
	}
	if got := tree.Render(); got != src {
		t.Fatalf("Render mismatch:\n got=%q\nwant=%q", got, src)
	}
	if got := string(tree.RenderBytes()); got != src {
		t.Fatalf("RenderBytes mismatch")
	}
	if tree.Root == nil {
		t.Fatal("nil root")
	}
	// Root flat tokens must cover the input exactly.
	var b strings.Builder
	for _, tok := range tree.Root.Tokens {
		b.WriteString(tok.Text)
	}
	if b.String() != src {
		t.Fatalf("root tokens do not cover input exactly")
	}
	// Every node span must be within the input and its tokens must render its
	// source slice.
	tree.Root.Walk(func(n *Node) bool {
		if n.Start < 0 || n.End < n.Start || n.End > len(src) {
			t.Fatalf("invalid node span [%d,%d) for %s (len %d)", n.Start, n.End, n.Kind, len(src))
		}
		if n.Start != n.End && n.Text != src[n.Start:n.End] {
			t.Fatalf("node Text mismatch for %s: %q vs %q", n.Kind, n.Text, src[n.Start:n.End])
		}
		if len(n.Tokens) > 0 {
			var nb strings.Builder
			for _, tok := range n.Tokens {
				nb.WriteString(tok.Text)
			}
			if nb.String() != src[n.Start:n.End] {
				// Missing/error leaf nodes may intentionally hold only a token;
				// non-token nodes should still match.
				if n.Kind != KindError {
					t.Fatalf("node %s tokens render %q, want %q", n.Kind, nb.String(), src[n.Start:n.End])
				}
			}
		}
		return true
	})
	for _, d := range tree.Diagnostics {
		if d.Code != DiagCodeSyntax {
			t.Fatalf("unexpected diagnostic code %q", d.Code)
		}
		if d.Message == "" {
			t.Fatalf("empty diagnostic message")
		}
		if d.Start < 0 || d.End > len(src) || d.Start > d.End {
			t.Fatalf("invalid diagnostic range [%d,%d) len=%d", d.Start, d.End, len(src))
		}
		if len(src) > 0 && d.Start == d.End {
			t.Fatalf("empty diagnostic range [%d,%d) on non-empty input", d.Start, d.End)
		}
		line := 1
		for i := 0; i < d.Start && i < len(src); i++ {
			if src[i] == '\n' {
				line++
			}
		}
		if d.Line != line {
			t.Fatalf("diagnostic line %d, want %d for offset %d", d.Line, line, d.Start)
		}
	}
}

func TestCorpusRoundTripAndZeroDiagnostics(t *testing.T) {
	files := corpusFiles(t)
	for _, path := range files {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		tree := Parse(data)
		rel, _ := filepath.Rel(filepath.Join("..", ".."), path)
		if tree.Render() != string(data) {
			t.Errorf("%s: render mismatch", rel)
			continue
		}
		if len(tree.Diagnostics) != 0 {
			t.Errorf("%s: expected zero diagnostics, got %d: %+v", rel, len(tree.Diagnostics), tree.Diagnostics[:min(3, len(tree.Diagnostics))])
		}
		assertTreeInvariants(t, string(data), tree)
	}
	t.Logf("parsed %d corpus files", len(files))
}

func hasKind(root *Node, kind Kind) bool {
	return root.Find(kind) != nil
}

func findProcs(root *Node) []*Node {
	var procs []*Node
	root.Walk(func(n *Node) bool {
		if n.Kind == KindProcDecl {
			procs = append(procs, n)
		}
		return true
	})
	return procs
}

func TestErrorRecovery(t *testing.T) {
	cases := []struct {
		name     string
		src      string
		wantProc []string
	}{
		{
			name: "fields missing entry close",
			src:  "OBJECT Table 50100 Broken Fields\r\n{\r\n  OBJECT-PROPERTIES\r\n  {\r\n    Date=21.11.26;\r\n    Time=12:00:00;\r\n    Modified=Yes;\r\n    Version List=TEST;\r\n  }\r\n  PROPERTIES\r\n  {\r\n  }\r\n  FIELDS\r\n  {\r\n    { 1   ;   ;Entry No.           ;Integer\r\n    { 2   ;   ;Name               ;Text50         }\r\n  }\r\n  CODE\r\n  {\r\n    BEGIN\r\n    END.\r\n  }\r\n}\r\n",
		},
		{
			name: "fields missing semicolon",
			src:  "OBJECT Table 50100 Broken Field Columns\r\n{\r\n  OBJECT-PROPERTIES\r\n  {\r\n    Date=21.11.26;\r\n    Time=12:00:00;\r\n    Modified=Yes;\r\n    Version List=TEST;\r\n  }\r\n  PROPERTIES\r\n  {\r\n  }\r\n  FIELDS\r\n  {\r\n    { 1   ;   ;Entry No. Integer }\r\n  }\r\n  CODE\r\n  {\r\n    BEGIN\r\n    END.\r\n  }\r\n}\r\n",
		},
		{
			name:     "unclosed begin proc1 then proc2",
			src:      "OBJECT Codeunit 50100 Broken Begin\r\n{\r\n  PROPERTIES\r\n  {\r\n  }\r\n  CODE\r\n  {\r\n    PROCEDURE Proc1@1();\r\n    BEGIN\r\n      X := 1;\r\n    PROCEDURE Proc2@2();\r\n    BEGIN\r\n      Y := 2;\r\n    END;\r\n    BEGIN\r\n    END.\r\n  }\r\n}\r\n",
			wantProc: []string{"Proc1", "Proc2"},
		},
		{
			name:     "unclosed string in body",
			src:      "OBJECT Codeunit 50100 Broken String\r\n{\r\n  PROPERTIES\r\n  {\r\n  }\r\n  CODE\r\n  {\r\n    PROCEDURE Proc1@1();\r\n    BEGIN\r\n      X := 'abc\r\n      Y := 1;\r\n    END;\r\n  }\r\n}\r\n",
			wantProc: []string{"Proc1"},
		},
		{
			name:     "unclosed quoted identifier",
			src:      "OBJECT Codeunit 50100 Broken Quoted\r\n{\r\n  PROPERTIES\r\n  {\r\n  }\r\n  CODE\r\n  {\r\n    PROCEDURE Proc1@1();\r\n    BEGIN\r\n      \"foo := 1;\r\n      Y := 1;\r\n    END;\r\n  }\r\n}\r\n",
			wantProc: []string{"Proc1"},
		},
		{
			name:     "unclosed block comment",
			src:      "OBJECT Codeunit 50100 Broken Comment\r\n{\r\n  PROPERTIES\r\n  {\r\n  }\r\n  CODE\r\n  {\r\n    PROCEDURE Proc1@1();\r\n    BEGIN\r\n      X := 1;\r\n      { unclosed comment\r\n    END;\r\n  }\r\n}\r\n",
			wantProc: []string{"Proc1"},
		},
		{
			name:     "incomplete member access",
			src:      "OBJECT Codeunit 50100 Broken Member\r\n{\r\n  PROPERTIES\r\n  {\r\n  }\r\n  CODE\r\n  {\r\n    PROCEDURE Proc1@1();\r\n    BEGIN\r\n      Rec.;\r\n      Y := 1;\r\n    END;\r\n  }\r\n}\r\n",
			wantProc: []string{"Proc1"},
		},
		{
			name:     "incomplete assignment before semi",
			src:      "OBJECT Codeunit 50100 Broken Assign\r\n{\r\n  PROPERTIES\r\n  {\r\n  }\r\n  CODE\r\n  {\r\n    PROCEDURE Proc1@1();\r\n    BEGIN\r\n      X := ;\r\n      Y := 1;\r\n    END;\r\n  }\r\n}\r\n",
			wantProc: []string{"Proc1"},
		},
		{
			name:     "incomplete assignment before end",
			src:      "OBJECT Codeunit 50100 Broken Assign End\r\n{\r\n  PROPERTIES\r\n  {\r\n  }\r\n  CODE\r\n  {\r\n    PROCEDURE Proc1@1();\r\n    BEGIN\r\n      X :=\r\n    END;\r\n  }\r\n}\r\n",
			wantProc: []string{"Proc1"},
		},
		{
			name:     "missing semicolon in var",
			src:      "OBJECT Codeunit 50100 Broken Var\r\n{\r\n  PROPERTIES\r\n  {\r\n  }\r\n  CODE\r\n  {\r\n    VAR\r\n      A : Integer\r\n      B : Integer;\r\n    BEGIN\r\n    END.\r\n  }\r\n}\r\n",
			wantProc: nil,
		},
		{
			name:     "unclosed repeat then proc",
			src:      "OBJECT Codeunit 50100 Broken Repeat\r\n{\r\n  PROPERTIES\r\n  {\r\n  }\r\n  CODE\r\n  {\r\n    PROCEDURE Proc1@1();\r\n    BEGIN\r\n      REPEAT\r\n        X := 1;\r\n    PROCEDURE Proc2@2();\r\n    BEGIN\r\n      Y := 2;\r\n    END;\r\n  }\r\n}\r\n",
			wantProc: []string{"Proc1", "Proc2"},
		},
		{
			name:     "unclosed case then proc",
			src:      "OBJECT Codeunit 50100 Broken Case\r\n{\r\n  PROPERTIES\r\n  {\r\n  }\r\n  CODE\r\n  {\r\n    PROCEDURE Proc1@1();\r\n    BEGIN\r\n      CASE X OF\r\n        1: Y := 1;\r\n    PROCEDURE Proc2@2();\r\n    BEGIN\r\n      Y := 2;\r\n    END;\r\n  }\r\n}\r\n",
			wantProc: []string{"Proc1", "Proc2"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tree := Parse([]byte(tc.src))
			if tree.Render() != tc.src {
				t.Fatalf("render mismatch")
			}
			assertTreeInvariants(t, tc.src, tree)
			if len(tree.Diagnostics) == 0 {
				t.Fatalf("expected syntax diagnostics for broken input")
			}
			if !hasKind(tree.Root, KindError) && !hasKind(tree.Root, KindMissing) {
				t.Fatalf("expected an Error or Missing node")
			}
			if tc.wantProc != nil {
				procs := findProcs(tree.Root)
				got := make(map[string]bool)
				for _, p := range procs {
					got[p.Name] = true
				}
				for _, want := range tc.wantProc {
					if !got[want] {
						var names []string
						for _, p := range procs {
							names = append(names, p.Name)
						}
						t.Fatalf("procedure %q not recovered; got %v", want, names)
					}
				}
			}
		})
	}
}

func TestValidAdvancedConstructs(t *testing.T) {
	src := "OBJECT Codeunit 50200 Advanced\r\n{\r\n  CODE\r\n  {\r\n    VAR\r\n      " +
		"Matrix@1000 : ARRAY [10] OF Integer;\r\n      " +
		"Msg@1001 : TextConst 'ENU=Line one\r\n        CONTINUED ''quoted'' text; RUS=Продолжение';\r\n\r\n" +
		"    [Integration]\r\n    PROCEDURE Multi@1(\r\n      A@1000 : Integer;\r\n      B@1001 : Code[20]\r\n    ) Result : Boolean;\r\n" +
		"    VAR\r\n      I@1002 : Integer;\r\n    BEGIN\r\n" +
		"      IF A > 0 THEN\r\n        Result := TRUE;\r\n" +
		"      FOR I := 1 TO 10 DO\r\n        A := A + I;\r\n" +
		"      WHILE A > 0 DO\r\n        A := A - 1;\r\n" +
		"      MESSAGE('A=%1, B=%2',\r\n        A, B);\r\n" +
		"      IF A IN [1, 2, 3] THEN\r\n        B := 'x';\r\n" +
		"    END;\r\n\r\n" +
		"    EVENT OnX@1000::Fired@1001();\r\n    BEGIN\r\n    END;\r\n\r\n" +
		"    PROCEDURE WithLooseEnd@2();\r\n    BEGIN\r\n      A := 1\r\n    END;\r\n" +
		"  }\r\n}\r\n"
	// A := 1 without ';' is intentionally not valid C/AL, so use a valid snippet
	// for the zero-diagnostic check.
	src = strings.Replace(src, "      A := 1\r\n", "      A := 1;\r\n", 1)
	tree := Parse([]byte(src))
	if tree.Render() != src {
		t.Fatal("render mismatch")
	}
	assertTreeInvariants(t, src, tree)
	if len(tree.Diagnostics) != 0 {
		t.Fatalf("unexpected diagnostics: %+v", tree.Diagnostics)
	}
}

func TestEmptyAndInvalidUTF8(t *testing.T) {
	for _, src := range [][]byte{
		nil,
		{},
		[]byte("\xef\xbb\xbf"),
		[]byte("OBJECT Table 1 X\r\n{\r\n\xff\xfe\x00\x01"),
	} {
		tree := Parse(src)
		if tree.Render() != string(src) {
			t.Fatalf("render mismatch for %q", src)
		}
		assertTreeInvariants(t, string(src), tree)
	}
}

func TestBOMCRLFMultiObjectRoundTrip(t *testing.T) {
	src := "\xef\xbb\xbf// leading comment\r\nOBJECT Codeunit 50100 First\r\n{\r\n  CODE\r\n  {\r\n    PROCEDURE P@1();\r\n    BEGIN\r\n      MESSAGE('привет');\r\n    END;\r\n  }\r\n}\r\nOBJECT Table 50101 Second\r\n{\r\n  FIELDS\r\n  {\r\n    { 1 ; ; A ; Integer }\r\n  }\r\n}\r\n"
	tree := Parse([]byte(src))
	if !tree.HadBOM {
		t.Fatal("expected HadBOM")
	}
	if tree.Render() != src {
		t.Fatalf("round trip mismatch")
	}
	if len(tree.Diagnostics) != 0 {
		t.Fatalf("unexpected diagnostics: %+v", tree.Diagnostics)
	}
	objs := tree.Root.FindAll(KindObject)
	if len(objs) != 2 {
		t.Fatalf("expected 2 objects, got %d", len(objs))
	}
}

func TestViewParity(t *testing.T) {
	for _, path := range corpusFiles(t) {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		rel, _ := filepath.Rel(filepath.Join("..", ".."), path)
		tree := Parse(data)
		if len(tree.Diagnostics) != 0 {
			t.Fatalf("%s: unexpected diagnostics: %+v", rel, tree.Diagnostics)
		}

		refObj, refErr := objectfile.Parse(data)
		gotObj, gotErr := tree.ObjectFile()
		if (refErr == nil) != (gotErr == nil) {
			t.Fatalf("%s: ObjectFile error mismatch: got %v want %v", rel, gotErr, refErr)
		}
		if refErr == nil {
			if gotObj.Raw != refObj.Raw || gotObj.ObjectType != refObj.ObjectType ||
				gotObj.ObjectID != refObj.ObjectID || gotObj.ObjectName != refObj.ObjectName ||
				gotObj.SourceTable != refObj.SourceTable || gotObj.ObjectSubtype != refObj.ObjectSubtype ||
				gotObj.HadBOM != refObj.HadBOM || gotObj.LineEnding != refObj.LineEnding ||
				gotObj.HasRDLData != refObj.HasRDLData {
				t.Fatalf("%s: ObjectFile metadata mismatch", rel)
			}
			if len(gotObj.Sections) != len(refObj.Sections) {
				t.Fatalf("%s: sections count %d != %d", rel, len(gotObj.Sections), len(refObj.Sections))
			}
			for i := range refObj.Sections {
				if gotObj.Sections[i] != refObj.Sections[i] {
					t.Fatalf("%s: section %d mismatch: %+v vs %+v", rel, i, gotObj.Sections[i], refObj.Sections[i])
				}
			}
			if len(gotObj.Triggers) != len(refObj.Triggers) {
				t.Fatalf("%s: triggers count mismatch", rel)
			}
			if len(gotObj.TableFields) != len(refObj.TableFields) || len(gotObj.ElementIDs) != len(refObj.ElementIDs) {
				t.Fatalf("%s: metadata counts mismatch", rel)
			}
		}

		// CodeSection parity.
		var refCS *cal.CodeSection
		if refObj.Code != nil {
			refCS = cal.ParseCodeSection(refObj.Code.Raw)
		}
		gotCS := tree.CodeSection()
		if (refCS == nil) != (gotCS == nil) {
			t.Fatalf("%s: CodeSection presence mismatch: got nil=%v want nil=%v", rel, gotCS == nil, refCS == nil)
		}
		if refCS == nil {
			continue
		}
		raw, ok := tree.CodeSectionRaw()
		if !ok || raw != refObj.Code.Raw {
			t.Fatalf("%s: CodeSectionRaw mismatch (ok=%v)\ngot:\n%q\nwant:\n%q", rel, ok, raw, refObj.Code.Raw)
		}
		if gotCS.Raw != refCS.Raw || gotCS.DocStart != refCS.DocStart || gotCS.DocEnd != refCS.DocEnd {
			t.Fatalf("%s: CodeSection header fields mismatch: got doc [%d,%d] want [%d,%d]", rel, gotCS.DocStart, gotCS.DocEnd, refCS.DocStart, refCS.DocEnd)
		}
		if len(gotCS.Procedures) != len(refCS.Procedures) {
			t.Fatalf("%s: procedure count %d != %d", rel, len(gotCS.Procedures), len(refCS.Procedures))
		}
		for i := range refCS.Procedures {
			rp, gp := refCS.Procedures[i], gotCS.Procedures[i]
			if gp.Name != rp.Name || gp.RawName != rp.RawName || gp.ID != rp.ID ||
				gp.IsLocal != rp.IsLocal || gp.IsEvent != rp.IsEvent ||
				gp.NameStart != rp.NameStart || gp.NameEnd != rp.NameEnd ||
				gp.HeaderStart != rp.HeaderStart || gp.HeaderEnd != rp.HeaderEnd ||
				gp.BodyStart != rp.BodyStart || gp.BodyEnd != rp.BodyEnd ||
				gp.StartOffset != rp.StartOffset || gp.EndOffset != rp.EndOffset {
				t.Fatalf("%s: procedure %d mismatch: got %+v want %+v", rel, i, *gp, *rp)
			}
			if len(gp.Params) != len(rp.Params) || len(gp.Attributes) != len(rp.Attributes) {
				t.Fatalf("%s: procedure %s params/attrs count mismatch", rel, rp.Name)
			}
		}
		if (gotCS.GlobalVars == nil) != (refCS.GlobalVars == nil) {
			t.Fatalf("%s: GlobalVars presence mismatch", rel)
		}
		if refCS.GlobalVars != nil {
			if len(gotCS.GlobalVars.Decls) != len(refCS.GlobalVars.Decls) {
				t.Fatalf("%s: global var count mismatch", rel)
			}
			for i := range refCS.GlobalVars.Decls {
				if gotCS.GlobalVars.Decls[i].Name != refCS.GlobalVars.Decls[i].Name {
					t.Fatalf("%s: global var %d name mismatch", rel, i)
				}
			}
		}

		// FastProcHeaders parity.
		fout := tree.FastOutline()
		bomLen := 0
		if tree.HadBOM {
			bomLen = 3
		}
		baseAbs := bomLen + refObj.Code.StartOffset
		if len(fout.Procs) != len(refCS.Procedures) {
			t.Fatalf("%s: FastProcHeaders count %d != %d", rel, len(fout.Procs), len(refCS.Procedures))
		}
		for i, po := range fout.Procs {
			rp := refCS.Procedures[i]
			if po.Name != rp.Name || po.RawName != rp.RawName || po.ID != rp.ID ||
				po.IsLocal != rp.IsLocal || po.IsEvent != rp.IsEvent {
				t.Fatalf("%s: outline %d mismatch: got %+v want name=%s raw=%s id=%s local=%v event=%v", rel, i, po, rp.Name, rp.RawName, rp.ID, rp.IsLocal, rp.IsEvent)
			}
			if po.HeaderStart != baseAbs+rp.HeaderStart || po.HeaderEnd != baseAbs+rp.HeaderEnd ||
				po.BodyStart != baseAbs+rp.BodyStart || po.BodyEnd != baseAbs+rp.BodyEnd {
				t.Fatalf("%s: outline %s spans mismatch: got h[%d,%d] b[%d,%d], want h[%d,%d] b[%d,%d] (base %d)", rel, rp.Name,
					po.HeaderStart, po.HeaderEnd, po.BodyStart, po.BodyEnd,
					baseAbs+rp.HeaderStart, baseAbs+rp.HeaderEnd, baseAbs+rp.BodyStart, baseAbs+rp.BodyEnd, baseAbs)
			}
			if len(po.Params) != len(rp.Params) {
				t.Fatalf("%s: outline %s params %d != %d", rel, rp.Name, len(po.Params), len(rp.Params))
			}
			for j := range rp.Params {
				want := rp.Params[j]
				got := po.Params[j]
				if got.Name != want.Name || got.ID != want.ID || got.IsVarParam != want.IsVarParam ||
					got.NameStart != baseAbs+want.NameStart || got.NameEnd != baseAbs+want.NameEnd {
					t.Fatalf("%s: outline %s param %d mismatch: got %+v want name=%s id=%s var=%v span[%d,%d]", rel, rp.Name, j, got, want.Name, want.ID, want.IsVarParam, baseAbs+want.NameStart, baseAbs+want.NameEnd)
				}
			}
			if rp.LocalVars == nil {
				if len(po.LocalVars) != 0 {
					t.Fatalf("%s: outline %s unexpected local vars", rel, rp.Name)
				}
			} else {
				if len(po.LocalVars) != len(rp.LocalVars.Decls) {
					t.Fatalf("%s: outline %s local vars %d != %d", rel, rp.Name, len(po.LocalVars), len(rp.LocalVars.Decls))
				}
				for j := range rp.LocalVars.Decls {
					want := rp.LocalVars.Decls[j]
					got := po.LocalVars[j]
					if got.Name != want.Name || got.ID != want.ID || got.TypeText != want.TypeText {
						t.Fatalf("%s: outline %s local var %d mismatch: got %+v want name=%s id=%s type=%q", rel, rp.Name, j, got, want.Name, want.ID, want.TypeText)
					}
				}
			}
		}
		if refCS.GlobalVars != nil {
			if len(fout.Globals) != len(refCS.GlobalVars.Decls) {
				t.Fatalf("%s: outline globals %d != %d", rel, len(fout.Globals), len(refCS.GlobalVars.Decls))
			}
			for i := range refCS.GlobalVars.Decls {
				want := refCS.GlobalVars.Decls[i]
				got := fout.Globals[i]
				if got.Name != want.Name || got.ID != want.ID || got.TypeText != want.TypeText {
					t.Fatalf("%s: outline global %d mismatch: got %+v want name=%s id=%s type=%q", rel, i, got, want.Name, want.ID, want.TypeText)
				}
			}
		}
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// buildBenchCodeunit builds a ~388 KB valid NAV 2017 codeunit with 400
// procedures, modeled on internal/rules/scale_bench_test.go.
func buildBenchCodeunit(numProcs int) []byte {
	var sb strings.Builder
	writeln := func(line string) {
		sb.WriteString(line)
		sb.WriteString("\r\n")
	}
	writeln("OBJECT Codeunit 50991 Syntax Bench Codeunit")
	writeln("{")
	writeln("  OBJECT-PROPERTIES")
	writeln("  {")
	writeln("    Date=21.11.26;")
	writeln("    Time=12:00:00;")
	writeln("    Modified=Yes;")
	writeln("    Version List=SCALE;")
	writeln("  }")
	writeln("  PROPERTIES")
	writeln("  {")
	writeln("    OnRun=VAR")
	writeln("            UnusedRunVar@1000 : Integer;")
	writeln("            RunDate@1001 : Date;")
	writeln("          BEGIN")
	writeln("            rundate:=today;")
	writeln("            Process1('ITEM-01',rundate,false);")
	writeln("          END;")
	writeln("  }")
	writeln("  CODE")
	writeln("  {")
	writeln("    VAR")
	writeln("      UsedGlobal@1001 : Integer;")
	writeln("")
	for proc := 1; proc <= numProcs; proc++ {
		writeln(fmt.Sprintf("    procedure Process%d@%d(ItemNo%d@1000 : Code[20];PostingDate%d@1001 : Date;UnusedParam%d@1002 : Boolean) Result : Decimal;", proc, proc, proc, proc, proc))
		writeln("    var")
		writeln(fmt.Sprintf("      ItemLedgEntry%d@1003 : Record 32;", proc))
		writeln(fmt.Sprintf("      UnusedLocal%d@1004 : Integer;", proc))
		writeln(fmt.Sprintf("      ConfirmMsg%d@1005 : TextConst 'ENU=Proceed with %%1 for item %d?;RUS=?????????? ?? ???????? %%1 ??? ??????? %d?';", proc, proc, proc))
		writeln(fmt.Sprintf("      TotalQty%d@1006 : Decimal;", proc))
		writeln("    begin")
		writeln("      usedglobal:=1;;")
		writeln("")
		writeln("")
		writeln(fmt.Sprintf("      if (itemno%d='') then", proc))
		writeln("        exit();")
		writeln("")
		writeln(fmt.Sprintf("      with itemledgentry%d do begin", proc))
		writeln(fmt.Sprintf("        setrange(\"Item No.\",itemno%d);", proc))
		writeln(fmt.Sprintf("        setrange(\"Posting Date\",postingdate%d);", proc))
		writeln("        if findset then")
		writeln("        begin")
		writeln("            repeat")
		writeln(fmt.Sprintf("              totalqty%d:=totalqty%d+Quantity;", proc, proc))
		writeln("            until next=0;")
		writeln("        end;")
		writeln("      end;")
		writeln("")
		writeln(fmt.Sprintf("      if ((totalqty%d>0) and", proc))
		writeln("         (usedglobal>0)) then begin")
		writeln(fmt.Sprintf("        if confirm(confirmmsg%d,false,companyname) then", proc))
		writeln(fmt.Sprintf("          result:=(totalqty%d);", proc))
		writeln("      end;")
		writeln("    end;")
		writeln("")
	}
	writeln("    BEGIN")
	writeln("    {")
	writeln("      Documentation must never be modified by rules:")
	writeln("      if a=b then begin end;")
	writeln("    }")
	writeln("    END.")
	writeln("  }")
	writeln("}")
	return []byte(sb.String())
}

var benchSink *Tree

func BenchmarkSyntaxParseLargeCodeunit(b *testing.B) {
	src := buildBenchCodeunit(400)
	b.SetBytes(int64(len(src)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tree := Parse(src)
		if len(tree.Diagnostics) != 0 {
			b.Fatalf("unexpected diagnostics: %d", len(tree.Diagnostics))
		}
		benchSink = tree
	}
}

const (
	emptyStmtPrefix = "OBJECT Codeunit 50600 EmptyStmt {\r\n  CODE\r\n  {\r\n    PROCEDURE P@1();\r\n    BEGIN\r\n"
	emptyStmtSuffix = "\r\n    END;\r\n  }\r\n}\r\n"
)

func TestEmptyStatementAfterControlKeywords(t *testing.T) {
	semiOffset := func(t *testing.T, body, context string) int {
		t.Helper()
		if !strings.HasSuffix(context, ";") {
			t.Fatalf("test context %q must end with ';'", context)
		}
		idx := strings.Index(body, context)
		if idx < 0 {
			t.Fatalf("test context %q not found in %q", context, body)
		}
		return idx + len(context) - 1
	}

	cases := []struct {
		name    string
		body    string
		context string
	}{
		{"if then attached", "IF PrinterSelection.GET('',0) THEN;", "THEN;"},
		{"if then space", "IF RecRef.FINDSET THEN ;", "THEN ;"},
		{"if then comment", "IF RecRef.FINDSET THEN { empty } ;", "} ;"},
		{"if else empty", "IF Cond THEN DoA() ELSE;", "ELSE;"},
		{"if assignment else empty", "IF Cond THEN A := 1 ELSE;", "ELSE;"},
		{"if block else empty", "IF Cond THEN BEGIN DoA(); END ELSE;", "ELSE;"},
		{"while do empty", "WHILE Rec.NEXT <> 0 DO;", "DO;"},
		{"for do empty", "FOR I := 1 TO 10 DO;", "DO;"},
		{"with do empty", "WITH Rec DO;", "DO;"},
		{"case arm if then empty", "CASE X OF 1: IF A THEN; 2: B := 1; END;", "IF A THEN;"},
		{"if then empty next statement", "IF A THEN; B := 1;", "THEN;"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := emptyStmtPrefix + tc.body + emptyStmtSuffix
			tree := Parse([]byte(src))
			if tree.Render() != src {
				t.Fatalf("render mismatch:\n got=%q\nwant=%q", tree.Render(), src)
			}
			assertTreeInvariants(t, src, tree)
			if len(tree.Diagnostics) != 0 {
				t.Fatalf("unexpected diagnostics: %+v", tree.Diagnostics)
			}
			if len(tree.Root.FindAll(KindMissing)) != 0 {
				t.Fatalf("unexpected Missing nodes: %+v", tree.Root.FindAll(KindMissing))
			}
			if len(tree.Root.FindAll(KindError)) != 0 {
				t.Fatalf("unexpected Error nodes: %+v", tree.Root.FindAll(KindError))
			}
			if !hasKind(tree.Root, KindEmptyStmt) {
				t.Fatalf("AST has no KindEmptyStmt node")
			}
			empties := tree.Root.FindAll(KindEmptyStmt)
			if len(empties) != 1 {
				t.Fatalf("expected 1 KindEmptyStmt, got %d", len(empties))
			}
			empty := empties[0]
			wantStart := len(emptyStmtPrefix) + semiOffset(t, tc.body, tc.context)
			if empty.Start != wantStart || empty.End != wantStart+1 {
				t.Fatalf("empty stmt range = [%d,%d), want [%d,%d)", empty.Start, empty.End, wantStart, wantStart+1)
			}
			if empty.Text != ";" || empty.Render() != ";" {
				t.Fatalf("empty stmt text = %q, render = %q, want %q", empty.Text, empty.Render(), ";")
			}
		})
	}
}

func TestEmptyStatementNestedIfChain(t *testing.T) {
	body := "IF NOT PrinterSelection.GET(USERID,ReportID) THEN\r\n" +
		"  IF NOT PrinterSelection.GET('',ReportID) THEN\r\n" +
		"    IF NOT PrinterSelection.GET(USERID,0) THEN\r\n" +
		"      IF PrinterSelection.GET('',0) THEN;\r\n" +
		"PrinterName := PrinterSelection.\"Printer Name\";"
	src := emptyStmtPrefix + body + emptyStmtSuffix
	tree := Parse([]byte(src))
	if tree.Render() != src {
		t.Fatalf("render mismatch:\n got=%q\nwant=%q", tree.Render(), src)
	}
	assertTreeInvariants(t, src, tree)
	if len(tree.Diagnostics) != 0 {
		t.Fatalf("unexpected diagnostics: %+v", tree.Diagnostics)
	}
	if len(tree.Root.FindAll(KindMissing)) != 0 || len(tree.Root.FindAll(KindError)) != 0 {
		t.Fatalf("unexpected Missing/Error nodes")
	}

	emptyOffset := strings.Index(body, "THEN;") + len("THEN")
	emptyStart := len(emptyStmtPrefix) + emptyOffset
	emptyEnd := emptyStart + 1

	empties := tree.Root.FindAll(KindEmptyStmt)
	if len(empties) != 1 {
		t.Fatalf("expected 1 KindEmptyStmt, got %d", len(empties))
	}
	if empties[0].Start != emptyStart || empties[0].End != emptyEnd || empties[0].Text != ";" {
		t.Fatalf("empty stmt = [%d,%d) %q, want [%d,%d) %q", empties[0].Start, empties[0].End, empties[0].Text, emptyStart, emptyEnd, ";")
	}

	ifs := tree.Root.FindAll(KindIfStmt)
	if len(ifs) != 4 {
		t.Fatalf("expected 4 nested KindIfStmt nodes, got %d", len(ifs))
	}
	ifNeedles := []string{
		"IF NOT PrinterSelection.GET(USERID,ReportID) THEN",
		"IF NOT PrinterSelection.GET('',ReportID) THEN",
		"IF NOT PrinterSelection.GET(USERID,0) THEN",
		"IF PrinterSelection.GET('',0) THEN;",
	}
	searchFrom := 0
	for i, needle := range ifNeedles {
		idx := strings.Index(body[searchFrom:], needle)
		if idx < 0 {
			t.Fatalf("needle %q not found", needle)
		}
		idx += searchFrom
		searchFrom = idx + len(needle)
		wantStart := len(emptyStmtPrefix) + idx
		if ifs[i].Start != wantStart || ifs[i].End != emptyEnd {
			t.Fatalf("if[%d] range = [%d,%d), want [%d,%d)", i, ifs[i].Start, ifs[i].End, wantStart, emptyEnd)
		}
	}

	assignText := "PrinterName := PrinterSelection.\"Printer Name\";"
	assignOffset := strings.Index(body, assignText)
	assignStart := len(emptyStmtPrefix) + assignOffset
	// The terminating ';' belongs to the statement terminator consumption,
	// not to the KindAssignStmt node's own span.
	assignEnd := assignStart + len(assignText) - 1
	assigns := tree.Root.FindAll(KindAssignStmt)
	if len(assigns) != 1 {
		t.Fatalf("expected 1 KindAssignStmt, got %d", len(assigns))
	}
	if assigns[0].Start != assignStart || assigns[0].End != assignEnd {
		t.Fatalf("assign range = [%d,%d), want [%d,%d)", assigns[0].Start, assigns[0].End, assignStart, assignEnd)
	}
	if assigns[0].Text != assignText[:len(assignText)-1] {
		t.Fatalf("assign text = %q, want %q", assigns[0].Text, assignText[:len(assignText)-1])
	}
	if !(assignStart >= emptyEnd) {
		t.Fatalf("assignment was nested inside the IF chain")
	}

	blocks := tree.Root.FindAll(KindBlock)
	if len(blocks) != 1 {
		t.Fatalf("expected 1 KindBlock, got %d", len(blocks))
	}
	if len(blocks[0].Children) != 2 || blocks[0].Children[0].Kind != KindIfStmt || blocks[0].Children[1].Kind != KindAssignStmt {
		t.Fatalf("expected procedure block children [IfStmt, AssignStmt], got %+v", blocks[0].Children)
	}
}

func TestImplicitEmptyStatementBeforeBlockClosers(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{
			name: "if then followed by commented line before END",
			body: "      _DFNStageList.LOOKUPMODE(TRUE);\r\n" +
				"      IF _DFNStageList.RUNMODAL = ACTION::LookupOK THEN\r\n" +
				"        //\"Stage Delete App. Payment\" := _DFNStageList.ReturnMarked; вернуть",
		},
		{
			name: "if codeunit run then before END without semicolon",
			body: "      IF Codeunit.RUN() THEN",
		},
		{
			name: "if then empty before ELSE",
			body: "      IF Cond THEN\r\n      ELSE\r\n        DoFallback();",
		},
		{
			name: "if else empty before END",
			body: "      IF Cond THEN\r\n        DoWork()\r\n      ELSE",
		},
		{
			name: "if then empty before UNTIL in REPEAT",
			body: "      REPEAT\r\n        IF Codeunit.RUN() THEN\r\n      UNTIL Done;",
		},
		{
			name: "nested if then empty before ELSE",
			body: "      IF A THEN\r\n        IF B THEN\r\n        ELSE\r\n          C();",
		},
		{
			name: "while do empty before END",
			body: "      WHILE Rec.NEXT <> 0 DO",
		},
		{
			name: "for do empty before END",
			body: "      FOR I := 1 TO 10 DO",
		},
		{
			name: "foreach do empty before END",
			body: "      FOREACH Item IN List DO",
		},
		{
			name: "with do empty before END",
			body: "      WITH Rec DO",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := emptyStmtPrefix + tc.body + emptyStmtSuffix
			tree := Parse([]byte(src))
			if tree.Render() != src {
				t.Fatalf("render mismatch:\n got=%q\nwant=%q", tree.Render(), src)
			}
			assertTreeInvariants(t, src, tree)
			if len(tree.Diagnostics) != 0 {
				t.Fatalf("expected zero diagnostics, got %+v", tree.Diagnostics)
			}
			if len(tree.Root.FindAll(KindMissing)) != 0 || len(tree.Root.FindAll(KindError)) != 0 {
				t.Fatalf("unexpected Missing/Error nodes")
			}
			if len(tree.Root.FindAll(KindEmptyStmt)) == 0 {
				t.Fatalf("expected at least one KindEmptyStmt node")
			}
		})
	}
}

func TestEmptyStatementNegativeCases(t *testing.T) {
	cases := []struct {
		name    string
		src     string
		wantMsg string
	}{
		{
			name:    "if then unclosed block before brace",
			src:     emptyStmtPrefix + "IF Cond THEN\r\n  }\r\n}\r\n",
			wantMsg: "expected statement after THEN",
		},
		{
			name:    "if then invalid token",
			src:     emptyStmtPrefix + "IF Cond THEN ) ;" + emptyStmtSuffix,
			wantMsg: "expected statement after THEN",
		},
		{
			name:    "if else invalid token",
			src:     emptyStmtPrefix + "IF Cond THEN A := 1 ELSE ) ;" + emptyStmtSuffix,
			wantMsg: "expected statement after ELSE",
		},
		{
			name:    "if assignment missing expression",
			src:     emptyStmtPrefix + "IF Cond THEN A := ;" + emptyStmtSuffix,
			wantMsg: "expected expression after assignment operator",
		},
		{
			name:    "while do invalid token",
			src:     emptyStmtPrefix + "WHILE Cond DO ) ;" + emptyStmtSuffix,
			wantMsg: "expected statement after DO",
		},
		{
			name:    "for do unclosed block before next procedure",
			src:     emptyStmtPrefix + "FOR I := 1 TO 10 DO\r\n    PROCEDURE Next@2();\r\n    BEGIN\r\n    END;\r\n  }\r\n}\r\n",
			wantMsg: "expected statement after DO",
		},
		{
			name:    "missing semicolon between statements",
			src:     emptyStmtPrefix + "IF Cond THEN A := 1 B := 2;" + emptyStmtSuffix,
			wantMsg: "missing ';' after statement",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tree := Parse([]byte(tc.src))
			if tree.Render() != tc.src {
				t.Fatalf("render mismatch:\n got=%q\nwant=%q", tree.Render(), tc.src)
			}
			assertTreeInvariants(t, tc.src, tree)
			if len(tree.Diagnostics) == 0 {
				t.Fatalf("expected syntax diagnostics, got none")
			}
			found := false
			for _, d := range tree.Diagnostics {
				if d.Code != DiagCodeSyntax {
					t.Fatalf("unexpected diagnostic code %q in %+v", d.Code, tree.Diagnostics)
				}
				if d.Message == tc.wantMsg {
					found = true
				}
			}
			if !found {
				t.Fatalf("diagnostics %+v do not contain %q", tree.Diagnostics, tc.wantMsg)
			}
		})
	}
}

func TestStatementRecoveryAtDelimiters(t *testing.T) {
	for _, bad := range []string{"CustL.DELETE( , );", "DoIt(1,,2);", ",", ")", "]", ":", ".", "::", "REPEAT , UNTIL TRUE;", "IF TRUE THEN ) ;"} {
		t.Run(bad, func(t *testing.T) {
			src := "OBJECT Codeunit 50501 X { CODE { PROCEDURE P@1(); BEGIN " + bad + " END; PROCEDURE NextProc@2(); BEGIN EXIT; END; BEGIN END. } }"
			tree := Parse([]byte(src))
			assertTreeInvariants(t, src, tree)
			if len(tree.Diagnostics) == 0 || len(tree.Diagnostics) > 8 {
				t.Fatalf("expected bounded recovery, got %+v", tree.Diagnostics)
			}
			procs := tree.FastProcHeaders()
			if len(procs) != 2 || procs[1].Name != "NextProc" {
				t.Fatalf("lost next procedure: %+v", procs)
			}
		})
	}
}

func TestAssertErrorStatement(t *testing.T) {
	const prefix = "OBJECT Codeunit 50502 AssertError Test\r\n{\r\n  CODE\r\n  {\r\n    PROCEDURE P@1();\r\n    BEGIN\r\n      "
	const suffix = "\r\n    END;\r\n  }\r\n}\r\n"

	valid := []struct {
		name string
		body string
	}{
		{"call without parens", "ASSERTERROR PayrollLedgerEntry.MODIFY;"},
		{"call without trailing semi before end", "ASSERTERROR PayrollLedgerEntry.MODIFY"},
		{"call with args", "ASSERTERROR DoSomething(1, 2);"},
		{"compound block", "ASSERTERROR BEGIN\r\n        PayrollLedgerEntry.MODIFY;\r\n      END;"},
		{"nested if statement", "ASSERTERROR IF Cond THEN ERROR('boom');"},
		{"inside if branch", "IF Cond THEN ASSERTERROR PayrollLedgerEntry.MODIFY;"},
		{"inside if else branch", "IF Cond THEN\r\n        ASSERTERROR PayrollLedgerEntry.MODIFY\r\n      ELSE\r\n        PayrollLedgerEntry.INSERT;"},
		{"exit statement", "ASSERTERROR EXIT;"},
		{"lowercase keyword", "asserterror PayrollLedgerEntry.MODIFY;"},
	}
	for _, tc := range valid {
		t.Run("valid/"+tc.name, func(t *testing.T) {
			src := prefix + tc.body + suffix
			tree := Parse([]byte(src))
			if tree.Render() != src {
				t.Fatalf("render mismatch:\n got=%q\nwant=%q", tree.Render(), src)
			}
			assertTreeInvariants(t, src, tree)
			if len(tree.Diagnostics) != 0 {
				t.Fatalf("expected 0 diagnostics, got %+v", tree.Diagnostics)
			}
		})
	}

	invalid := []struct {
		name    string
		body    string
		wantMsg string
	}{
		{"missing statement before end", "ASSERTERROR", "expected statement after ASSERTERROR"},
		{"invalid delimiter after asserterror", "ASSERTERROR ) ;", "expected statement after ASSERTERROR"},
		{"missing semicolon after asserterror call", "ASSERTERROR PayrollLedgerEntry.MODIFY Foo();", "missing ';' after statement"},
	}
	for _, tc := range invalid {
		t.Run("invalid/"+tc.name, func(t *testing.T) {
			src := prefix + tc.body + suffix
			tree := Parse([]byte(src))
			if tree.Render() != src {
				t.Fatalf("render mismatch:\n got=%q\nwant=%q", tree.Render(), src)
			}
			assertTreeInvariants(t, src, tree)
			found := false
			for _, d := range tree.Diagnostics {
				if d.Code != DiagCodeSyntax {
					t.Fatalf("unexpected diagnostic code %q in %+v", d.Code, tree.Diagnostics)
				}
				if d.Message == tc.wantMsg {
					found = true
				}
			}
			if !found {
				t.Fatalf("diagnostics %+v do not contain %q", tree.Diagnostics, tc.wantMsg)
			}
		})
	}
}

func TestParseObjectPropertiesVersionListPlainText(t *testing.T) {
	cases := []struct {
		name string
		line string
	}{
		{"brackets and braces", "    Version List=[{NAVW110.00.00.30699}];"},
		{"unmatched closing brace", "    Version List=NAVW1;A}B;"},
		{"unmatched opening brace and comment", "    Version List=A{B//comment'quote;"},
		{"only closing brackets", "    Version List=}}]];"},
		{"empty value", "    Version List=;"},
		{"without semicolon", "    Version List=[{NAVW1}]"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := "OBJECT Codeunit 50100 VersionListTest\r\n" +
				"{\r\n" +
				"  OBJECT-PROPERTIES\r\n" +
				"  {\r\n" +
				"    Date=25.12.26;\r\n" +
				"    Time=12:00:00;\r\n" +
				"    Modified=Yes;\r\n" +
				tc.line + "\r\n" +
				"  }\r\n" +
				"  PROPERTIES\r\n" +
				"  {\r\n" +
				"  }\r\n" +
				"  CODE\r\n" +
				"  {\r\n" +
				"    PROCEDURE Run@1();\r\n" +
				"    BEGIN\r\n" +
				"      EXIT;\r\n" +
				"    END;\r\n" +
				"    BEGIN\r\n" +
				"    END.\r\n" +
				"  }\r\n" +
				"}\r\n"
			tree := Parse([]byte(src))
			if tree.Render() != src {
				t.Fatalf("render mismatch:\n got=%q\nwant=%q", tree.Render(), src)
			}
			assertTreeInvariants(t, src, tree)
			if len(tree.Diagnostics) != 0 {
				t.Fatalf("expected 0 diagnostics, got %+v", tree.Diagnostics)
			}
		})
	}

	t.Run("single-line OBJECT-PROPERTIES", func(t *testing.T) {
		src := "OBJECT Codeunit 50101 SingleLine\r\n{\r\n  OBJECT-PROPERTIES { Date=25.12.26; Version List=[{NAVW1}]; }\r\n  PROPERTIES {}\r\n  CODE\r\n  {\r\n    BEGIN\r\n    END.\r\n  }\r\n}\r\n"
		tree := Parse([]byte(src))
		if tree.Render() != src {
			t.Fatalf("render mismatch")
		}
		assertTreeInvariants(t, src, tree)
		if len(tree.Diagnostics) != 0 {
			t.Fatalf("expected 0 diagnostics, got %+v", tree.Diagnostics)
		}
	})
}

func TestMissingBlockCloseAnchorsInsideUnclosedBlock(t *testing.T) {
	t.Run("unclosed ASSERTERROR BEGIN anchors on procedure closing END;", func(t *testing.T) {
		src := "OBJECT Codeunit 50510 Missing End Anchor\r\n" +
			"{\r\n" +
			"  CODE\r\n" +
			"  {\r\n" +
			"    PROCEDURE PostFuturePeriodVacation@1210012(GenJnlLine@1170000000 : Record 81);\r\n" +
			"    VAR\r\n" +
			"      PayrollLedgerEntry@1210000 : Record 17418;\r\n" +
			"    BEGIN\r\n" +
			"      IF GenJnlLine.\"Payroll Ledger Entry No.\" <> 0 THEN BEGIN\r\n" +
			"        PayrollLedgerEntry.GET(GenJnlLine.\"Payroll Ledger Entry No.\");\r\n" +
			"        IF PayrollLedgerEntry.\"Action Start Date\" < PayrollLedgerEntry.\"Period End Date\" THEN BEGIN\r\n" +
			"          PayrollLedgerEntry.\"Future Period Vacation Posted\" := TRUE;\r\n" +
			"          ASSERTERROR BEGIN\r\n" +
			"            PayrollLedgerEntry.MODIFY;\r\n" +
			"        END\r\n" +
			"      END;\r\n" +
			"    END;\r\n" +
			"\r\n" +
			"    PROCEDURE SetPreviewMode@1210017(NewPreviewMode@1210000 : Boolean);\r\n" +
			"    BEGIN\r\n" +
			"    END;\r\n" +
			"\r\n" +
			"    BEGIN\r\n" +
			"    END.\r\n" +
			"  }\r\n" +
			"}\r\n"

		tree := Parse([]byte(src))
		assertTreeInvariants(t, src, tree)
		if len(tree.Diagnostics) != 1 {
			t.Fatalf("expected 1 diagnostic, got %+v", tree.Diagnostics)
		}
		d := tree.Diagnostics[0]
		if d.Message != "missing 'END'" {
			t.Fatalf("message = %q, want %q", d.Message, "missing 'END'")
		}
		wantStart := strings.Index(src, "    END;\r\n\r\n    PROCEDURE SetPreviewMode") + len("    ")
		wantEnd := wantStart + len("END;")
		if d.Start != wantStart || d.End != wantEnd {
			t.Fatalf("span = [%d,%d) (%q), want [%d,%d) (%q)", d.Start, d.End, src[d.Start:d.End], wantStart, wantEnd, src[wantStart:wantEnd])
		}
	})

	t.Run("unclosed BEGIN without any END anchors on last token of procedure", func(t *testing.T) {
		src := "OBJECT Codeunit 50511 Missing End No Inner End\r\n" +
			"{\r\n" +
			"  CODE\r\n" +
			"  {\r\n" +
			"    PROCEDURE First@1();\r\n" +
			"    BEGIN\r\n" +
			"      DoWork();\r\n" +
			"\r\n" +
			"    PROCEDURE Second@2();\r\n" +
			"    BEGIN\r\n" +
			"    END;\r\n" +
			"  }\r\n" +
			"}\r\n"

		tree := Parse([]byte(src))
		assertTreeInvariants(t, src, tree)
		if len(tree.Diagnostics) != 1 {
			t.Fatalf("expected 1 diagnostic, got %+v", tree.Diagnostics)
		}
		d := tree.Diagnostics[0]
		if d.Message != "missing 'END'" {
			t.Fatalf("message = %q, want %q", d.Message, "missing 'END'")
		}
		wantStart := strings.Index(src, "DoWork();") + len("DoWork()")
		wantEnd := wantStart + 1
		if d.Start != wantStart || d.End != wantEnd {
			t.Fatalf("span = [%d,%d) (%q), want [%d,%d) (%q)", d.Start, d.End, src[d.Start:d.End], wantStart, wantEnd, src[wantStart:wantEnd])
		}
	})

	t.Run("unclosed CASE before next PROCEDURE anchors inside broken procedure", func(t *testing.T) {
		src := "OBJECT Codeunit 50512 Missing Case End\r\n" +
			"{\r\n" +
			"  CODE\r\n" +
			"  {\r\n" +
			"    PROCEDURE First@1();\r\n" +
			"    BEGIN\r\n" +
			"      CASE X OF\r\n" +
			"        1:\r\n" +
			"          DoOne();\r\n" +
			"    END;\r\n" +
			"\r\n" +
			"    PROCEDURE Second@2();\r\n" +
			"    BEGIN\r\n" +
			"    END;\r\n" +
			"  }\r\n" +
			"}\r\n"

		tree := Parse([]byte(src))
		assertTreeInvariants(t, src, tree)
		nextProcStart := strings.Index(src, "    PROCEDURE Second@2()")
		if len(tree.Diagnostics) == 0 {
			t.Fatal("expected missing 'END' diagnostic")
		}
		for _, d := range tree.Diagnostics {
			if d.Start >= nextProcStart {
				t.Fatalf("diagnostic %+v anchored on or after next PROCEDURE (offset %d)", d, nextProcStart)
			}
		}
	})

	t.Run("unclosed REPEAT before next PROCEDURE anchors inside broken procedure", func(t *testing.T) {
		src := "OBJECT Codeunit 50513 Missing Repeat Until\r\n" +
			"{\r\n" +
			"  CODE\r\n" +
			"  {\r\n" +
			"    PROCEDURE First@1();\r\n" +
			"    BEGIN\r\n" +
			"      REPEAT\r\n" +
			"        DoStep();\r\n" +
			"\r\n" +
			"    PROCEDURE Second@2();\r\n" +
			"    BEGIN\r\n" +
			"    END;\r\n" +
			"  }\r\n" +
			"}\r\n"

		tree := Parse([]byte(src))
		assertTreeInvariants(t, src, tree)
		nextProcStart := strings.Index(src, "    PROCEDURE Second@2()")
		found := false
		for _, d := range tree.Diagnostics {
			if d.Message == "missing 'UNTIL' in REPEAT statement" {
				found = true
				if d.Start >= nextProcStart {
					t.Fatalf("missing UNTIL diagnostic %+v anchored on next PROCEDURE (offset %d)", d, nextProcStart)
				}
			}
		}
		if !found {
			t.Fatalf("missing 'UNTIL' diagnostic not found in %+v", tree.Diagnostics)
		}
	})

	t.Run("balanced nested ASSERTERROR BEGIN has no syntax diagnostics", func(t *testing.T) {
		src := "OBJECT Codeunit 50514 Balanced AssertError\r\n" +
			"{\r\n" +
			"  CODE\r\n" +
			"  {\r\n" +
			"    PROCEDURE PostFuturePeriodVacation@1210012(GenJnlLine@1170000000 : Record 81);\r\n" +
			"    VAR\r\n" +
			"      PayrollLedgerEntry@1210000 : Record 17418;\r\n" +
			"    BEGIN\r\n" +
			"      IF GenJnlLine.\"Payroll Ledger Entry No.\" <> 0 THEN BEGIN\r\n" +
			"        PayrollLedgerEntry.GET(GenJnlLine.\"Payroll Ledger Entry No.\");\r\n" +
			"        IF PayrollLedgerEntry.\"Action Start Date\" < PayrollLedgerEntry.\"Period End Date\" THEN BEGIN\r\n" +
			"          PayrollLedgerEntry.\"Future Period Vacation Posted\" := TRUE;\r\n" +
			"          ASSERTERROR BEGIN\r\n" +
			"            PayrollLedgerEntry.MODIFY;\r\n" +
			"          END\r\n" +
			"        END;\r\n" +
			"      END;\r\n" +
			"    END;\r\n" +
			"\r\n" +
			"    PROCEDURE SetPreviewMode@1210017(NewPreviewMode@1210000 : Boolean);\r\n" +
			"    BEGIN\r\n" +
			"    END;\r\n" +
			"\r\n" +
			"    BEGIN\r\n" +
			"    END.\r\n" +
			"  }\r\n" +
			"}\r\n"

		tree := Parse([]byte(src))
		assertTreeInvariants(t, src, tree)
		if len(tree.Diagnostics) != 0 {
			t.Fatalf("expected 0 diagnostics, got %+v", tree.Diagnostics)
		}
	})
}
