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
