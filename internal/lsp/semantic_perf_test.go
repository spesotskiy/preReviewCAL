package lsp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/objectfile"
	"prereviewcal/internal/semantic"
	"prereviewcal/internal/syntax"
	"prereviewcal/internal/workspace"
)

const semPerfExtSrc = `OBJECT Table 50910 Perf Ext
{
  FIELDS
  {
    { 1 ; ; ItemNo ; Code[20] }
    { 2 ; ; Amount ; Decimal }
  }
  KEYS
  {
    { ;ItemNo ;Clustered=Yes }
  }
  CODE
  {
    PROCEDURE CalcTotal@1() : Decimal;
    BEGIN
    END;

    BEGIN
    END.
  }
}
`

const semPerfMainSrc = `OBJECT Table 50911 Perf Main
{
  FIELDS
  {
    { 1   ;   ;Ref                 ;Code[20]      ;OnValidate=VAR
                                                                Ext@1000 : Record 50910;
                                                              BEGIN
                                                                WITH Ext DO BEGIN
                                                                  Amount := Amount + 1;
                                                                END;
                                                              END;
                                                                }
    { 2   ;   ;Total               ;Decimal       }
  }
  KEYS
  {
    {    ;Ref                                     ;Clustered=Yes }
  }
  CODE
  {
    PROCEDURE Sum@1(Amount@1000 : Decimal;VAR Flag@1001 : Boolean) Result@1002 : Decimal;
    VAR
      Local@1003 : Integer;
    BEGIN
      Result := Amount + Total;
      Flag := TRUE;
    END;

    LOCAL PROCEDURE Helper@2() Res@1004 : Code[20];
    BEGIN
      Res := 'X';
    END;

    PROCEDURE Run@3();
    VAR
      Ext@1000 : Record 50910;
      Ok@1001 : Boolean;
    BEGIN
      WITH Ext DO BEGIN
        Amount := Amount + 1;
        Ref := Helper();
      END;
      Total := Total + Ext.Amount;
      Total := Sum(Total, Ok);
    END;

    BEGIN
    END.
  }
}
`

const semPerfPubBaseSrc = `OBJECT Codeunit 50020 Perf Pub Base
{
  CODE
  {
    PROCEDURE PubOld@1();
    BEGIN
    END;

    BEGIN
    END.
  }
}
`

const semPerfPubCallerSrc = `OBJECT Codeunit 50021 Perf Pub Caller
{
  CODE
  {
    PROCEDURE Run@1();
    VAR
      Base@1000 : Codeunit 50020;
    BEGIN
      Base.PubOld();
    END;

    BEGIN
    END.
  }
}
`

const semPerfPubOtherSrc = `OBJECT Codeunit 50022 Perf Pub Other
{
  CODE
  {
    PROCEDURE PubOld@1();
    BEGIN
    END;

    PROCEDURE Work@2();
    BEGIN
      PubOld();
    END;

    BEGIN
    END.
  }
}
`

func semPerfStore(t *testing.T, files map[string]string) (*workspace.Store, string) {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	st := workspace.NewStore(config.Default().FileNaming)
	if _, err := st.LoadDirs(dir); err != nil {
		t.Fatalf("LoadDirs: %v", err)
	}
	return st, dir
}

func semPerfServer(t *testing.T, st *workspace.Store, uri, text string) *Server {
	t.Helper()
	s := NewServer(&discardWriter{}, nil)
	if st != nil {
		s.SetWorkspaceStore(st)
	}
	s.mu.Lock()
	s.encoding = PositionEncodingUTF16
	s.mu.Unlock()
	s.Documents().Open(uri, "cal", 1, text)
	return s
}

// semPerfHead mirrors semanticForURI: strip the UTF-8 BOM and the layout tail.
func semPerfHead(text string) ([]byte, *objectfile.ObjectFile) {
	raw := strings.TrimPrefix(text, "\xef\xbb\xbf")
	head, _ := objectfile.SplitRawLayoutTail([]byte(raw))
	obj, _ := objectfile.Parse(head)
	return head, obj
}

func semPerfDefinition(t *testing.T, s *Server, uri string, pos Position) Location {
	t.Helper()
	params, err := json.Marshal(DefinitionParams{TextDocumentPositionParams: TextDocumentPositionParams{
		TextDocument: TextDocumentIdentifier{URI: uri}, Position: pos,
	}})
	if err != nil {
		t.Fatal(err)
	}
	res, err := s.handleDefinition(context.Background(), params)
	if err != nil {
		t.Fatalf("handleDefinition: %v", err)
	}
	loc, ok := res.(Location)
	if !ok {
		t.Fatalf("definition result = %#v, want Location", res)
	}
	return loc
}

func semPerfReferences(t *testing.T, s *Server, uri string, pos Position) []Location {
	t.Helper()
	params, err := json.Marshal(ReferenceParams{
		TextDocumentPositionParams: TextDocumentPositionParams{TextDocument: TextDocumentIdentifier{URI: uri}, Position: pos},
		Context:                    ReferenceContext{IncludeDeclaration: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err := s.handleReferences(context.Background(), params)
	if err != nil {
		t.Fatalf("handleReferences: %v", err)
	}
	locs, ok := res.([]Location)
	if !ok {
		t.Fatalf("references result type %T, want []Location", res)
	}
	sort.Slice(locs, func(i, j int) bool {
		a, b := locs[i].Range.Start, locs[j].Range.Start
		return a.Line < b.Line || (a.Line == b.Line && a.Character < b.Character)
	})
	return locs
}

func semPerfEqualLocs(t *testing.T, what string, got, want []Location) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s: got %d locations %+v, want %d %+v", what, len(got), got, len(want), want)
	}
	for i := range got {
		if got[i] != want[i] {
			t.Fatalf("%s[%d] = %+v, want %+v", what, i, got[i], want[i])
		}
	}
}

// BenchmarkSemanticPerfForURI rebinds the 387 KB synthetic codeunit on every
// iteration by bumping the document version, so each call misses the cache.
func BenchmarkSemanticPerfForURI(b *testing.B) {
	text := string(incBuildLargeCodeunit(400, nil))
	const uri = "file:///C:/work/semantic-perf-large.txt"
	s := NewServer(&discardWriter{}, nil)
	s.mu.Lock()
	s.encoding = PositionEncodingUTF16
	s.mu.Unlock()
	s.Documents().Open(uri, "cal", 1, text)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s.Documents().Open(uri, "cal", i+2, text)
		if doc, ok := s.semanticForURI(uri); !ok || doc.Model == nil {
			b.Fatal("semanticForURI did not bind the document")
		}
	}
}

func TestSemanticPerfBindMatchesBindTree(t *testing.T) {
	for _, tc := range []struct {
		name string
		text string
	}{
		{"plain", semPerfMainSrc},
		{"bom", "\xef\xbb\xbf" + semPerfMainSrc},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st, _ := semPerfStore(t, map[string]string{"t50910 - Perf Ext.txt": semPerfExtSrc})
			wsIdx := st.Snapshot().WorkspaceIndex()
			head, obj := semPerfHead(tc.text)
			if obj == nil {
				t.Fatal("object did not parse")
			}
			plain := semantic.Bind(obj, wsIdx)
			viaTree := semantic.BindTree(syntax.Parse(head), obj, wsIdx)

			if len(plain.Units) != len(viaTree.Units) {
				t.Fatalf("units: Bind=%d BindTree=%d", len(plain.Units), len(viaTree.Units))
			}
			for i := range plain.Units {
				a, b := plain.Units[i], viaTree.Units[i]
				if a.Kind != b.Kind || a.Name != b.Name || a.Start != b.Start || a.End != b.End ||
					a.BodyStart != b.BodyStart || a.BodyEnd != b.BodyEnd ||
					a.ReturnType.BaseType != b.ReturnType.BaseType || len(a.Decls) != len(b.Decls) ||
					len(a.Tokens) != len(b.Tokens) || len(a.Significant) != len(b.Significant) {
					t.Fatalf("unit[%d] %q differs: Bind=%+v BindTree=%+v", i, a.Name, a, b)
				}
				for j := range a.Tokens {
					x, y := a.Tokens[j], b.Tokens[j]
					if x.Kind != y.Kind || x.Start != y.Start || x.End != y.End || x.Text != y.Text {
						t.Fatalf("unit %q token[%d] differs: Bind=%+v BindTree=%+v", a.Name, j, x, y)
					}
				}
			}

			if len(plain.References) != len(viaTree.References) {
				t.Fatalf("references: Bind=%d BindTree=%d", len(plain.References), len(viaTree.References))
			}
			for i := range plain.References {
				a, b := plain.References[i], viaTree.References[i]
				if a.Start != b.Start || a.End != b.End || a.Role != b.Role || a.Name != b.Name || a.Builtin != b.Builtin ||
					a.Type.BaseType != b.Type.BaseType || a.Type.FieldName != b.Type.FieldName ||
					(a.With == nil) != (b.With == nil) || (a.Symbol == nil) != (b.Symbol == nil) {
					t.Fatalf("ref[%d] %q differs: Bind=%+v BindTree=%+v", i, a.Name, a, b)
				}
				if a.Symbol != nil && (a.Symbol.Kind != b.Symbol.Kind || a.Symbol.Name != b.Symbol.Name ||
					a.Symbol.IsExternal != b.Symbol.IsExternal || a.Symbol.Type.BaseType != b.Symbol.Type.BaseType) {
					t.Fatalf("ref[%d] %q symbol differs: Bind=%+v BindTree=%+v", i, a.Name, a.Symbol, b.Symbol)
				}
			}

			if len(plain.Symbols.ProcSignatures) != len(viaTree.Symbols.ProcSignatures) {
				t.Fatalf("ProcSignatures size: Bind=%d BindTree=%d", len(plain.Symbols.ProcSignatures), len(viaTree.Symbols.ProcSignatures))
			}
			for key, a := range plain.Symbols.ProcSignatures {
				b := viaTree.Symbols.ProcSignatures[key]
				if b == nil || a.Name != b.Name || a.IsLocal != b.IsLocal || a.IsEvent != b.IsEvent ||
					a.ReturnText != b.ReturnText || a.ReturnType.BaseType != b.ReturnType.BaseType ||
					a.ReturnType.SubtypeID != b.ReturnType.SubtypeID || len(a.Params) != len(b.Params) {
					t.Fatalf("ProcSignatures[%q] differs: Bind=%+v BindTree=%+v", key, a, b)
				}
				for p := range a.Params {
					if a.Params[p].Name != b.Params[p].Name || a.Params[p].TypeText != b.Params[p].TypeText ||
						a.Params[p].IsVar != b.Params[p].IsVar || a.Params[p].Type.BaseType != b.Params[p].Type.BaseType {
						t.Fatalf("ProcSignatures[%q].Params[%d] differs: Bind=%+v BindTree=%+v", key, p, a.Params[p], b.Params[p])
					}
				}
			}

			// Guard against a vacuous pass: the fixture must exercise the
			// features the equivalence is meant to cover.
			sum := plain.Symbols.ProcSignatures["sum"]
			if sum == nil || len(sum.Params) != 2 || !sum.Params[1].IsVar || sum.ReturnType.BaseType != "Decimal" {
				t.Fatalf("fixture lost Sum signature: %+v", sum)
			}
			if len(plain.Units) < 3 || len(plain.Scopes) < 4 {
				t.Fatalf("fixture units=%d scopes=%d, want procedures, triggers and WITH scopes", len(plain.Units), len(plain.Scopes))
			}
			var extField, withRef bool
			for _, r := range plain.References {
				if r.Symbol != nil && r.Symbol.IsExternal && r.Symbol.Kind == semantic.SymField && r.Symbol.Name == "Amount" {
					extField = true
				}
				if r.With != nil {
					withRef = true
				}
			}
			if !extField || !withRef {
				t.Fatalf("fixture lost external WITH field binding (extField=%v withRef=%v)", extField, withRef)
			}
		})
	}
}

func TestSemanticPerfSemanticForURIEndToEnd(t *testing.T) {
	enc := PositionEncodingUTF16
	for _, bom := range []bool{false, true} {
		name := "no-bom"
		if bom {
			name = "bom"
		}
		t.Run(name, func(t *testing.T) {
			text := semPerfMainSrc
			if bom {
				text = "\xef\xbb\xbf" + text
			}
			st, dir := semPerfStore(t, map[string]string{"t50910 - Perf Ext.txt": semPerfExtSrc})
			uri := PathToFileURI(filepath.Join(dir, "t50911 - Perf Main.txt"))
			s := semPerfServer(t, st, uri, text)

			doc, ok := s.semanticForURI(uri)
			if !ok || doc.Model == nil || doc.Obj == nil {
				t.Fatal("semanticForURI did not bind the open document")
			}
			wantBOM := 0
			if bom {
				wantBOM = 3
			}
			if doc.BOM != wantBOM {
				t.Fatalf("doc.BOM = %d, want %d", doc.BOM, wantBOM)
			}

			// Procedure declaration and call site.
			decl := hoverNthIndex(t, text, "Sum", 0)
			call := hoverNthIndex(t, text, "Sum(Total", 0)
			hoverAssert(t, hoverRequest(t, s, uri, hoverPosAt(text, enc, decl+1)), text, enc, decl, decl+3, "Sum")
			hoverAssert(t, hoverRequest(t, s, uri, hoverPosAt(text, enc, call+1)), text, enc, call, call+3, "Sum")

			// External field through WITH Ext DO (second "Amount := Amount + 1;" is in Run).
			withField := hoverNthIndex(t, text, "Amount := Amount + 1;", 1)
			hoverAssert(t, hoverRequest(t, s, uri, hoverPosAt(text, enc, withField+2)), text, enc, withField, withField+6,
				"Amount", "Decimal")

			// Definition of the call resolves to the declaration name in the same document.
			wantDecl := Location{URI: uri, Range: hoverExpectedRange(text, enc, decl, decl+3)}
			semPerfEqualLocs(t, "definition(Sum call)", []Location{semPerfDefinition(t, s, uri, hoverPosAt(text, enc, call+1))}, []Location{wantDecl})

			// References with the declaration included: declaration plus call.
			wantRefs := []Location{
				wantDecl,
				{URI: uri, Range: hoverExpectedRange(text, enc, call, call+3)},
			}
			semPerfEqualLocs(t, "references(Sum)", semPerfReferences(t, s, uri, hoverPosAt(text, enc, decl+1)), wantRefs)

			// Semantic tokens: procedure declaration (function+declaration) and call (function).
			_, toks := semTokFull(t, s, uri)
			semTokExpectToken(t, toks, text, "Sum", 0, semTokTypeFunction, semTokModDeclaration)
			p := semTokPosOf(t, text, "Sum(Total", 0)
			if got := semTokTupleAt(t, toks, p.Line, p.Character); got.typ != semTokTypeFunction || got.mods != 0 || got.length != 3 {
				t.Fatalf("call token = %+v, want function length 3 without modifiers", got)
			}

			// Inlay hints: parameter names for Sum(Total, Ok).
			hints := inlayHints(t, s, uri, inlayFullRange(text))
			want := []InlayHint{
				inlayParamHint(inlayPos(t, text, "Total, Ok", 0), "Amount:"),
				inlayParamHint(inlayPos(t, text, "Ok);", 0), "VAR Flag:"),
			}
			if len(hints) != len(want) {
				t.Fatalf("inlay hints = %+v, want %+v", hints, want)
			}
			for i := range want {
				if hints[i] != want[i] {
					t.Fatalf("inlay hint[%d] = %+v, want %+v", i, hints[i], want[i])
				}
			}
		})
	}
}

func TestSemanticPerfBrokenDocumentsDoNotPanic(t *testing.T) {
	enc := PositionEncodingUTF16
	const uri = "file:///C:/work/perf-broken.txt"

	t.Run("no-object-header", func(t *testing.T) {
		text := "this is not an object {{{"
		s := semPerfServer(t, nil, uri, text)
		doc, ok := s.semanticForURI(uri)
		if !ok {
			t.Fatal("open document not found")
		}
		if doc.Obj != nil || doc.Model != nil {
			t.Fatalf("Obj=%v Model=%v, want both nil without a valid OBJECT header", doc.Obj != nil, doc.Model != nil)
		}
		hoverAssertNil(t, hoverRequest(t, s, uri, hoverPosAt(text, enc, 3)), "invalid header")
		if locs := semPerfReferences(t, s, uri, hoverPosAt(text, enc, 3)); len(locs) != 0 {
			t.Fatalf("references on invalid document = %+v, want none", locs)
		}
		if _, toks := semTokFull(t, s, uri); len(toks) != 0 {
			t.Fatalf("semantic tokens on invalid document = %+v, want none", toks)
		}
	})

	t.Run("truncated-body", func(t *testing.T) {
		text := "OBJECT Codeunit 50930 Perf Broken\n{\n  CODE\n  {\n    PROCEDURE Half@1(Amount@1000 : Decimal;\n    BEGIN\n      Amount := "
		s := semPerfServer(t, nil, uri, text)
		doc, ok := s.semanticForURI(uri)
		if !ok {
			t.Fatal("open document not found")
		}
		if (doc.Obj == nil) != (doc.Model == nil) {
			t.Fatalf("Obj/Model disagree: Obj nil=%v Model nil=%v", doc.Obj == nil, doc.Model == nil)
		}
		_ = hoverRequest(t, s, uri, hoverPosAt(text, enc, strings.Index(text, "Half")+1))
		_ = semPerfReferences(t, s, uri, hoverPosAt(text, enc, strings.Index(text, "Half")+1))
		_, _ = semTokFull(t, s, uri)
	})
}

func TestSemanticPerfConcurrentModelReads(t *testing.T) {
	const uri = "file:///C:/work/perf-concurrent.txt"
	st, _ := semPerfStore(t, map[string]string{"t50910 - Perf Ext.txt": semPerfExtSrc})
	s := semPerfServer(t, st, uri, semPerfMainSrc)
	doc, ok := s.semanticForURI(uri)
	if !ok || doc.Model == nil {
		t.Fatal("semanticForURI did not bind the open document")
	}
	m := doc.Model
	text := semPerfMainSrc
	withAt := hoverNthIndex(t, text, "Amount := Amount + 1;", 1)
	memberAt := hoverNthIndex(t, text, "Ext.Amount;", 0)

	ref := m.ReferenceAt(withAt)
	if ref == nil || ref.Symbol == nil || ref.Symbol.Name != "Amount" || !ref.Symbol.IsExternal {
		t.Fatalf("baseline WITH reference = %+v", ref)
	}
	if got := m.TypeOfExpression(nil, memberAt, memberAt+len("Ext.Amount")); got.BaseType != "Decimal" {
		t.Fatalf("baseline member type = %+v, want Decimal", got)
	}

	const goroutines = 16
	const iterations = 200
	errs := make(chan string, goroutines)
	var wg sync.WaitGroup
	for g := 0; g < goroutines; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < iterations; i++ {
				r := m.ReferenceAt(withAt)
				if r == nil || r.Symbol == nil || r.Symbol.Name != "Amount" || !r.Symbol.IsExternal || r.Type.BaseType != "Decimal" {
					errs <- "concurrent ReferenceAt(WITH field) mismatch"
					return
				}
				if typ := m.TypeOfExpression(nil, memberAt, memberAt+len("Ext.Amount")); typ.BaseType != "Decimal" || typ.FieldName != "Amount" {
					errs <- "concurrent member TypeOfExpression mismatch"
					return
				}
				if typ := m.TypeAt(withAt); typ.BaseType != "Decimal" {
					errs <- "concurrent TypeAt mismatch"
					return
				}
				if sig := m.Symbols.ProcSignatures["sum"]; sig == nil || len(sig.Params) != 2 {
					errs <- "concurrent ProcSignatures read mismatch"
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for msg := range errs {
		t.Fatal(msg)
	}
}

func TestSemanticPerfCrossFileRenamePublicProcedure(t *testing.T) {
	enc := PositionEncodingUTF16
	st, dir := semPerfStore(t, map[string]string{
		"c50020 - Perf Pub Base.txt":   semPerfPubBaseSrc,
		"c50021 - Perf Pub Caller.txt": semPerfPubCallerSrc,
		"c50022 - Perf Pub Other.txt":  semPerfPubOtherSrc,
	})
	baseURI := PathToFileURI(filepath.Join(dir, "c50020 - Perf Pub Base.txt"))
	callerURI := PathToFileURI(filepath.Join(dir, "c50021 - Perf Pub Caller.txt"))
	otherURI := PathToFileURI(filepath.Join(dir, "c50022 - Perf Pub Other.txt"))

	s := renameTestServer(t, enc, baseURI, semPerfPubBaseSrc)
	s.SetWorkspaceStore(st)

	edit, rerr := renameRequest(t, s, baseURI, renameAt(t, semPerfPubBaseSrc, "PubOld@1", 0, 0, enc), "PubNew")
	if rerr != nil {
		t.Fatalf("rename public procedure failed: %+v", rerr)
	}
	if got := renameApplyEdits(t, semPerfPubBaseSrc, renameChangesFor(edit, baseURI), enc); !strings.Contains(got, "PROCEDURE PubNew@1();") {
		t.Fatalf("base declaration not renamed:\n%s", got)
	}
	callerEdits := renameChangesFor(edit, callerURI)
	if len(callerEdits) != 1 {
		t.Fatalf("caller edits = %+v, want exactly the Base.PubOld() call", callerEdits)
	}
	if got := renameApplyEdits(t, semPerfPubCallerSrc, callerEdits, enc); !strings.Contains(got, "Base.PubNew();") {
		t.Fatalf("cross-file call not renamed:\n%s", got)
	}
	for key := range edit.Changes {
		if CanonicalURI(key) == CanonicalURI(otherURI) {
			t.Fatalf("same-named procedure of another object was renamed: %+v", edit.Changes[key])
		}
	}

	otherRaw, err := os.ReadFile(filepath.Join(dir, "c50022 - Perf Pub Other.txt"))
	if err != nil {
		t.Fatal(err)
	}
	wsIdx := st.Snapshot().WorkspaceIndex()
	other := renameBindRaw(otherRaw, wsIdx)
	if other == nil {
		t.Fatal("renameBindRaw returned nil for the other object")
	}
	var localCalls int
	for _, r := range other.References {
		if strings.EqualFold(r.Name, "PubOld") {
			localCalls++
			if renameExternalProcRef(r.Symbol, "Codeunit", 50020, "pubold") {
				t.Fatalf("local PubOld call in the other object bound to Codeunit 50020: %+v", r.Symbol)
			}
		}
	}
	if localCalls != 1 {
		t.Fatalf("local PubOld references in the other object = %d, want 1", localCalls)
	}

	callerRaw, err := os.ReadFile(filepath.Join(dir, "c50021 - Perf Pub Caller.txt"))
	if err != nil {
		t.Fatal(err)
	}
	caller := renameBindRaw(callerRaw, wsIdx)
	if caller == nil {
		t.Fatal("renameBindRaw returned nil for the caller object")
	}
	var crossRefs int
	for _, r := range caller.References {
		if renameExternalProcRef(r.Symbol, "Codeunit", 50020, "pubold") {
			crossRefs++
		}
	}
	if crossRefs != 1 {
		t.Fatalf("cross-object PubOld references in the caller = %d, want 1", crossRefs)
	}
}
