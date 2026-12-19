package lsp

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/objectfile"
	"prereviewcal/internal/syntax"
	"prereviewcal/internal/workspace"
)

type csideDeclTestFixture struct {
	srv  *Server
	uri  string
	text string
	enc  PositionEncoding
	doc  *docSemantic
}

func csideDeclTestWorkspace(t *testing.T, files map[string]string) *workspace.Store {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	st := workspace.NewStore(config.Default().FileNaming)
	if _, err := st.LoadDirs(dir); err != nil {
		t.Fatal(err)
	}
	return st
}

func csideDeclTestOpen(t *testing.T, text string, enc PositionEncoding, st *workspace.Store) *csideDeclTestFixture {
	t.Helper()
	srv := NewServer(io.Discard, nil)
	if st != nil {
		srv.SetWorkspaceStore(st)
	}
	srv.mu.Lock()
	srv.encoding = enc
	srv.mu.Unlock()
	uri := "file:///C:/work/cside_decl_test.txt"
	srv.Documents().Open(uri, "cal", 1, text)
	doc, ok := srv.semanticForURI(uri)
	if !ok || doc == nil || doc.Obj == nil || doc.Model == nil {
		t.Fatalf("semanticForURI failed for test document\n%s", text)
	}
	return &csideDeclTestFixture{srv: srv, uri: uri, text: text, enc: enc, doc: doc}
}

func csideDeclTestPosIn(t *testing.T, text, sub string, subOff int, enc PositionEncoding) Position {
	t.Helper()
	idx := strings.Index(text, sub)
	if idx < 0 {
		t.Fatalf("substring %q not found in text:\n%s", sub, text)
	}
	if subOff < 0 || subOff > len(sub) {
		t.Fatalf("bad subOff %d for %q", subOff, sub)
	}
	return NewConverter(text, enc).OffsetToPosition(idx + subOff)
}

func csideDeclTestFindAction(t *testing.T, actions []CodeAction, title string) CodeAction {
	t.Helper()
	var found []CodeAction
	for _, a := range actions {
		if a.Title == title {
			found = append(found, a)
		}
	}
	if len(found) != 1 {
		t.Fatalf("actions = %+v; want exactly one with title %q", actions, title)
	}
	return found[0]
}

func csideDeclTestTitles(actions []CodeAction) []string {
	out := make([]string, 0, len(actions))
	for _, a := range actions {
		out = append(out, a.Title)
	}
	return out
}

// csideDeclTestApplyEdits verifies that edits are sorted and non-overlapping,
// applies them to text, and returns the resulting text.
func csideDeclTestApplyEdits(t *testing.T, text string, edits []TextEdit, enc PositionEncoding) string {
	t.Helper()
	conv := NewConverter(text, enc)
	type span struct {
		start, end int
		newText    string
	}
	spans := make([]span, 0, len(edits))
	prevStart, prevEnd := -1, -1
	for i, ed := range edits {
		start := conv.PositionToOffset(ed.Range.Start)
		end := conv.PositionToOffset(ed.Range.End)
		if start < 0 || end < start || end > len(text) {
			t.Fatalf("LSP edit out of range: %+v (text len %d)", ed, len(text))
		}
		if i > 0 {
			if start < prevEnd {
				t.Fatalf("edits are overlapping or unsorted: %+v", edits)
			}
			if start == prevStart && end == prevEnd {
				t.Fatalf("duplicate edit ranges: %+v", edits)
			}
		}
		spans = append(spans, span{start: start, end: end, newText: ed.NewText})
		prevStart, prevEnd = start, end
	}
	out := text
	for i := len(spans) - 1; i >= 0; i-- {
		s := spans[i]
		out = out[:s.start] + s.newText + out[s.end:]
	}
	return out
}

func csideDeclTestValidate(t *testing.T, text string) *objectfile.ObjectFile {
	t.Helper()
	raw := strings.TrimPrefix(text, "\ufeff")
	obj, err := objectfile.Parse([]byte(raw))
	if err != nil {
		t.Fatalf("objectfile.Parse error: %v\ntext:\n%s", err, text)
	}
	head, _ := objectfile.SplitRawLayoutTail([]byte(raw))
	tree := syntax.Parse(head)
	if len(tree.Diagnostics) != 0 {
		t.Fatalf("syntax diagnostics: %+v\ntext:\n%s", tree.Diagnostics, text)
	}

	ids := map[string]string{}
	addID := func(scope, name, id string) {
		if id == "" {
			return
		}
		key := scope + "#" + id
		if prev, ok := ids[key]; ok {
			t.Fatalf("duplicate @ID %s in %s: %s and %s\ntext:\n%s", id, scope, prev, name, text)
		}
		ids[key] = name
	}
	if cs := obj.CodeSection(); cs != nil {
		if cs.GlobalVars != nil {
			for _, vd := range cs.GlobalVars.Decls {
				if vd != nil {
					addID("global", vd.Name, vd.ID)
				}
			}
		}
		for _, proc := range cs.Procedures {
			if proc == nil {
				continue
			}
			scope := "proc:" + proc.Name
			for _, vd := range proc.Params {
				if vd != nil {
					addID(scope, vd.Name, vd.ID)
				}
			}
			if proc.ReturnVar != nil {
				addID(scope, proc.ReturnVar.Name, proc.ReturnVar.ID)
			}
			if proc.LocalVars != nil {
				for _, vd := range proc.LocalVars.Decls {
					if vd != nil {
						addID(scope, vd.Name, vd.ID)
					}
				}
			}
		}
	}
	for _, tr := range obj.Triggers {
		td := obj.ParseTrigger(tr)
		if td == nil || td.LocalVars == nil {
			continue
		}
		scope := "trigger:" + tr.OwnerKey + ":" + tr.Name
		for _, vd := range td.LocalVars.Decls {
			if vd != nil {
				addID(scope, vd.Name, vd.ID)
			}
		}
	}
	return obj
}

func csideDeclTestApplyAction(t *testing.T, fx *csideDeclTestFixture, action CodeAction) string {
	t.Helper()
	if action.Edit == nil {
		t.Fatalf("action %q has no WorkspaceEdit", action.Title)
	}
	if len(action.Edit.Changes) != 1 {
		t.Fatalf("action %q changes files = %+v, want only %s", action.Title, action.Edit.Changes, fx.uri)
	}
	edits := action.Edit.Changes[fx.uri]
	if len(edits) == 0 {
		t.Fatalf("action %q has no edits for %s", action.Title, fx.uri)
	}
	out := csideDeclTestApplyEdits(t, fx.text, edits, fx.enc)
	csideDeclTestValidate(t, out)
	return out
}

func csideDeclTestExpectNoActions(t *testing.T, text, ctx string, delta int, enc PositionEncoding, cfg *config.Config, st *workspace.Store) {
	t.Helper()
	fx := csideDeclTestOpen(t, text, enc, st)
	pos := csideDeclTestPosIn(t, text, ctx, delta, enc)
	actions := csideDeclareAndExtractActions(fx.doc, Range{Start: pos, End: pos}, cfg)
	if len(actions) != 0 {
		t.Fatalf("expected 0 actions at %q, got %+v", ctx, csideDeclTestTitles(actions))
	}
}

func csideDeclTestENUConfig() *config.Config {
	cfg := config.Default()
	cfg.Language = config.LanguageENU
	return cfg
}

const csideDeclTestTable18Src = `OBJECT Table 18 Customer
{
  FIELDS
  {
    { 1 ; ; "No." ; Code20 }
  }
}
`

const csideDeclTestExtCU50190Src = `OBJECT Codeunit 50190 Ext Helper
{
  CODE
  {
    PROCEDURE ExtCall@1(Val@1000 : Decimal);
    BEGIN
      MESSAGE(FORMAT(Val));
    END;

    BEGIN
    END.
  }
}
`

func TestCSideDeclareTypeInferenceWithExistingVar(t *testing.T) {
	st := csideDeclTestWorkspace(t, map[string]string{
		"t18 - Customer.txt":      csideDeclTestTable18Src,
		"c50190 - Ext Helper.txt": csideDeclTestExtCU50190Src,
	})
	const src = `OBJECT Codeunit 50300 Type Inference
{
  CODE
  {
    VAR
      CustL@1000 : Record 18;
      ExtCUL@1001 : Codeunit 50190;
      ExistingG@1002 : Integer;

    PROCEDURE Work@1(ExistingP@1000 : Integer);
    VAR
      ExistingL@1001 : Integer;
    BEGIN
      TextL := 'hello';
      DecL := 1.5;
      CodeL := CustL."No.";
      BoolL := TRUE;
      IF FlagL THEN
        MESSAGE('x');
      WHILE LoopL DO
        MESSAGE('y');
      ExistingL := RhsL;
      OwnArg(OwnArgL);
      ExtCUL.ExtCall(ExtArgL);
      DateL := TODAY;
      DateLitL := 20240101D;
      TimeL := TIME;
      TimeLitL := 120000T;
      DtL := CURRENTDATETIME;
      IntL := 42;
      NotL := NOT FlagNotL;
      FallbackL := MESSAGE('z');
    END;

    PROCEDURE OwnArg@2(P@1000 : Text[30]);
    BEGIN
      MESSAGE(P);
    END;

    BEGIN
    END.
  }
}
`
	cfg := csideDeclTestENUConfig()
	localAnchor := "      ExistingL@1001 : Integer;\n"
	globalAnchor := "      ExistingG@1002 : Integer;\n"

	cases := []struct {
		name string
		ctx  string
		typ  string
	}{
		{"TextL", "TextL := 'hello'", "Text[250]"},
		{"DecL", "DecL := 1.5", "Decimal"},
		{"CodeL", `CodeL := CustL."No."`, "Code[20]"},
		{"BoolL", "BoolL := TRUE", "Boolean"},
		{"FlagL", "IF FlagL THEN", "Boolean"},
		{"LoopL", "WHILE LoopL DO", "Boolean"},
		{"RhsL", "ExistingL := RhsL", "Integer"},
		{"OwnArgL", "OwnArg(OwnArgL)", "Text[30]"},
		{"ExtArgL", "ExtCUL.ExtCall(ExtArgL)", "Decimal"},
		{"DateL", "DateL := TODAY", "Date"},
		{"DateLitL", "DateLitL := 20240101D", "Date"},
		{"TimeL", "TimeL := TIME", "Time"},
		{"TimeLitL", "TimeLitL := 120000T", "Time"},
		{"DtL", "DtL := CURRENTDATETIME", "DateTime"},
		{"IntL", "IntL := 42", "Integer"},
		{"FlagNotL", "NotL := NOT FlagNotL", "Boolean"},
		{"FallbackL", "FallbackL := MESSAGE('z')", "Integer"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fx := csideDeclTestOpen(t, src, PositionEncodingUTF16, st)
			delta := strings.Index(tc.ctx, tc.name)
			if delta < 0 {
				t.Fatalf("context %q does not contain %q", tc.ctx, tc.name)
			}
			pos := csideDeclTestPosIn(t, src, tc.ctx, delta, PositionEncodingUTF16)
			actions := csideDeclareAndExtractActions(fx.doc, Range{Start: pos, End: pos}, cfg)
			if len(actions) != 2 {
				t.Fatalf("actions = %v, want local + global declare", csideDeclTestTitles(actions))
			}
			localTitle := fmt.Sprintf("Declare local variable '%s' (%s)", tc.name, tc.typ)
			globalTitle := fmt.Sprintf("Declare global variable '%s' (%s)", tc.name, tc.typ)
			localAction := csideDeclTestFindAction(t, actions, localTitle)
			globalAction := csideDeclTestFindAction(t, actions, globalTitle)
			if localAction.Kind != CodeActionKindQuickFix || globalAction.Kind != CodeActionKindQuickFix {
				t.Fatalf("declare action kinds = %q, %q; want %q", localAction.Kind, globalAction.Kind, CodeActionKindQuickFix)
			}

			wantLocal := strings.Replace(src, localAnchor, localAnchor+fmt.Sprintf("      %s@1002 : %s;\n", tc.name, tc.typ), 1)
			gotLocal := csideDeclTestApplyAction(t, fx, localAction)
			if gotLocal != wantLocal {
				t.Fatalf("local declaration result mismatch:\n--- got ---\n%s\n--- want ---\n%s", gotLocal, wantLocal)
			}
			csideDeclTestExpectNoActions(t, gotLocal, tc.ctx, delta, PositionEncodingUTF16, cfg, st)

			wantGlobal := strings.Replace(src, globalAnchor, globalAnchor+fmt.Sprintf("      %s@1003 : %s;\n", tc.name, tc.typ), 1)
			gotGlobal := csideDeclTestApplyAction(t, fx, globalAction)
			if gotGlobal != wantGlobal {
				t.Fatalf("global declaration result mismatch:\n--- got ---\n%s\n--- want ---\n%s", gotGlobal, wantGlobal)
			}
			csideDeclTestExpectNoActions(t, gotGlobal, tc.ctx, delta, PositionEncodingUTF16, cfg, st)
		})
	}
}

func TestCSideDeclareCreatesMissingVarBlocks(t *testing.T) {
	const src = `OBJECT Codeunit 50302 No Blocks
{
  CODE
  {
    PROCEDURE Run@1();
    BEGIN
      NeedLocal := 'abc';
    END;
  }
}
`
	cfg := csideDeclTestENUConfig()
	fx := csideDeclTestOpen(t, src, PositionEncodingUTF16, nil)
	pos := csideDeclTestPosIn(t, src, "NeedLocal := 'abc'", 0, PositionEncodingUTF16)
	actions := csideDeclareAndExtractActions(fx.doc, Range{Start: pos, End: pos}, cfg)
	localAction := csideDeclTestFindAction(t, actions, "Declare local variable 'NeedLocal' (Text[250])")
	globalAction := csideDeclTestFindAction(t, actions, "Declare global variable 'NeedLocal' (Text[250])")

	wantLocal := `OBJECT Codeunit 50302 No Blocks
{
  CODE
  {
    PROCEDURE Run@1();
    VAR
      NeedLocal@1000 : Text[250];
    BEGIN
      NeedLocal := 'abc';
    END;
  }
}
`
	gotLocal := csideDeclTestApplyAction(t, fx, localAction)
	if gotLocal != wantLocal {
		t.Fatalf("local declaration mismatch:\n--- got ---\n%s\n--- want ---\n%s", gotLocal, wantLocal)
	}
	csideDeclTestExpectNoActions(t, gotLocal, "NeedLocal := 'abc'", 0, PositionEncodingUTF16, cfg, nil)

	wantGlobal := `OBJECT Codeunit 50302 No Blocks
{
  CODE
  {
    VAR
      NeedLocal@1000 : Text[250];

    PROCEDURE Run@1();
    BEGIN
      NeedLocal := 'abc';
    END;
  }
}
`
	gotGlobal := csideDeclTestApplyAction(t, fx, globalAction)
	if gotGlobal != wantGlobal {
		t.Fatalf("global declaration mismatch:\n--- got ---\n%s\n--- want ---\n%s", gotGlobal, wantGlobal)
	}
	csideDeclTestExpectNoActions(t, gotGlobal, "NeedLocal := 'abc'", 0, PositionEncodingUTF16, cfg, nil)
}

func TestCSideDeclareInEmbeddedTrigger(t *testing.T) {
	t.Run("without VAR block", func(t *testing.T) {
		const src = `OBJECT Codeunit 50303 Trigger No Var
{
  PROPERTIES
  {
    OnRun=BEGIN
            NeedTrig := TRUE;
          END;
  }
  CODE
  {
    BEGIN
    END.
  }
}
`
		cfg := csideDeclTestENUConfig()
		fx := csideDeclTestOpen(t, src, PositionEncodingUTF16, nil)
		pos := csideDeclTestPosIn(t, src, "NeedTrig := TRUE", 0, PositionEncodingUTF16)
		actions := csideDeclareAndExtractActions(fx.doc, Range{Start: pos, End: pos}, cfg)
		localAction := csideDeclTestFindAction(t, actions, "Declare local variable 'NeedTrig' (Boolean)")
		want := strings.Replace(src,
			"    OnRun=BEGIN\n",
			"    OnRun=VAR\n            NeedTrig@1000 : Boolean;\n          BEGIN\n", 1)
		got := csideDeclTestApplyAction(t, fx, localAction)
		if got != want {
			t.Fatalf("trigger local declaration mismatch:\n--- got ---\n%s\n--- want ---\n%s", got, want)
		}
		csideDeclTestExpectNoActions(t, got, "NeedTrig := TRUE", 0, PositionEncodingUTF16, cfg, nil)
	})

	t.Run("with VAR block", func(t *testing.T) {
		const src = `OBJECT Codeunit 50304 Trigger With Var
{
  PROPERTIES
  {
    OnRun=VAR
            ExistingTrigL@1000 : Integer;
          BEGIN
            NeedTrigL := TRUE;
          END;
  }
  CODE
  {
    BEGIN
    END.
  }
}
`
		cfg := csideDeclTestENUConfig()
		fx := csideDeclTestOpen(t, src, PositionEncodingUTF16, nil)
		pos := csideDeclTestPosIn(t, src, "NeedTrigL := TRUE", 0, PositionEncodingUTF16)
		actions := csideDeclareAndExtractActions(fx.doc, Range{Start: pos, End: pos}, cfg)
		localAction := csideDeclTestFindAction(t, actions, "Declare local variable 'NeedTrigL' (Boolean)")
		want := strings.Replace(src,
			"            ExistingTrigL@1000 : Integer;\n",
			"            ExistingTrigL@1000 : Integer;\n            NeedTrigL@1001 : Boolean;\n", 1)
		got := csideDeclTestApplyAction(t, fx, localAction)
		if got != want {
			t.Fatalf("trigger local declaration mismatch:\n--- got ---\n%s\n--- want ---\n%s", got, want)
		}
		csideDeclTestExpectNoActions(t, got, "NeedTrigL := TRUE", 0, PositionEncodingUTF16, cfg, nil)
	})
}

func TestCSideExtractStringsToGlobalTextConst(t *testing.T) {
	const src = `OBJECT Codeunit 50310 Extract Strings
{
  CODE
  {
    PROCEDURE Run@1();
    BEGIN
      ERROR('Item not found');
      IF CONFIRM('Proceed?') THEN
        MESSAGE('Done');
      MESSAGE('It''s O''Key');
      MESSAGE('Привет мир');
      MESSAGE('A;B=C');
      MESSAGE(STRSUBSTNO('Count %1', 1));
    END;
  }
}
`
	cfg := csideDeclTestENUConfig()
	cases := []struct {
		name    string
		ctx     string
		literal string
		value   string
		tcName  string
		body    string
		newCtx  string
	}{
		{
			name:    "error",
			ctx:     "ERROR('Item not found')",
			literal: "'Item not found'",
			value:   "Item not found",
			tcName:  "TextConst1Err",
			body:    "ENU=Item not found;RUS=Item not found",
			newCtx:  "ERROR(TextConst1Err)",
		},
		{
			name:    "confirm",
			ctx:     "CONFIRM('Proceed?')",
			literal: "'Proceed?'",
			value:   "Proceed?",
			tcName:  "TextConst1Qst",
			body:    "ENU=Proceed?;RUS=Proceed?",
			newCtx:  "CONFIRM(TextConst1Qst)",
		},
		{
			name:    "message",
			ctx:     "MESSAGE('Done')",
			literal: "'Done'",
			value:   "Done",
			tcName:  "TextConst1Msg",
			body:    "ENU=Done;RUS=Done",
			newCtx:  "MESSAGE(TextConst1Msg)",
		},
		{
			name:    "escaped quotes",
			ctx:     "MESSAGE('It''s O''Key')",
			literal: "'It''s O''Key'",
			value:   "It's O'Key",
			tcName:  "TextConst1Msg",
			body:    "ENU=It''s O''Key;RUS=It''s O''Key",
			newCtx:  "MESSAGE(TextConst1Msg)",
		},
		{
			name:    "cyrillic",
			ctx:     "MESSAGE('Привет мир')",
			literal: "'Привет мир'",
			value:   "Привет мир",
			tcName:  "TextConst1Msg",
			body:    "ENU=Привет мир;RUS=Привет мир",
			newCtx:  "MESSAGE(TextConst1Msg)",
		},
		{
			name:    "quoted value",
			ctx:     "MESSAGE('A;B=C')",
			literal: "'A;B=C'",
			value:   "A;B=C",
			tcName:  "TextConst1Msg",
			body:    `ENU="A;B=C";RUS="A;B=C"`,
			newCtx:  "MESSAGE(TextConst1Msg)",
		},
		{
			name:    "strsubstno",
			ctx:     "STRSUBSTNO('Count %1', 1)",
			literal: "'Count %1'",
			value:   "Count %1",
			tcName:  "TextConst1Msg",
			body:    "ENU=Count %1;RUS=Count %1",
			newCtx:  "STRSUBSTNO(TextConst1Msg, 1)",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fx := csideDeclTestOpen(t, src, PositionEncodingUTF16, nil)
			ctxOff := strings.Index(tc.ctx, tc.literal)
			if ctxOff < 0 {
				t.Fatalf("context %q does not contain literal %q", tc.ctx, tc.literal)
			}
			// Cursor inside the literal content, after the opening quote.
			delta := ctxOff + 1
			pos := csideDeclTestPosIn(t, src, tc.ctx, delta, PositionEncodingUTF16)
			actions := csideDeclareAndExtractActions(fx.doc, Range{Start: pos, End: pos}, cfg)
			if len(actions) != 1 {
				t.Fatalf("actions = %v, want exactly one extract action", csideDeclTestTitles(actions))
			}
			action := csideDeclTestFindAction(t, actions, fmt.Sprintf("Extract string to global TextConst '%s'", tc.tcName))
			if action.Kind != csideDeclKindExtract {
				t.Fatalf("extract kind = %q, want %q", action.Kind, csideDeclKindExtract)
			}
			if action.Edit != nil && len(action.Edit.Changes[fx.uri]) != 2 {
				t.Fatalf("extract create edits = %d, want 2", len(action.Edit.Changes[fx.uri]))
			}
			want := strings.Replace(src,
				"    PROCEDURE Run@1();",
				fmt.Sprintf("    VAR\n      %s@1000 : TextConst '%s';\n\n    PROCEDURE Run@1();", tc.tcName, tc.body), 1)
			want = strings.Replace(want, tc.literal, tc.tcName, 1)
			got := csideDeclTestApplyAction(t, fx, action)
			if got != want {
				t.Fatalf("extract result mismatch:\n--- got ---\n%s\n--- want ---\n%s", got, want)
			}
			// Idempotent at the replaced identifier.
			newDelta := strings.Index(tc.newCtx, tc.tcName)
			csideDeclTestExpectNoActions(t, got, tc.newCtx, newDelta, PositionEncodingUTF16, cfg, nil)
		})
	}
}

func TestCSideExtractStringFromEmbeddedTrigger(t *testing.T) {
	const src = `OBJECT Codeunit 50312 Trigger Extract
{
  PROPERTIES
  {
    OnRun=BEGIN
            ERROR('Trigger failed');
          END;
  }
  CODE
  {
    BEGIN
    END.
  }
}
`
	cfg := csideDeclTestENUConfig()
	fx := csideDeclTestOpen(t, src, PositionEncodingUTF16, nil)
	pos := csideDeclTestPosIn(t, src, "'Trigger failed'", 1, PositionEncodingUTF16)
	actions := csideDeclareAndExtractActions(fx.doc, Range{Start: pos, End: pos}, cfg)
	if len(actions) != 1 {
		t.Fatalf("actions = %v, want one extract action", csideDeclTestTitles(actions))
	}
	action := csideDeclTestFindAction(t, actions, "Extract string to global TextConst 'TextConst1Err'")
	want := strings.Replace(src,
		"  CODE\n  {\n",
		"  CODE\n  {\n    VAR\n      TextConst1Err@1000 : TextConst 'ENU=Trigger failed;RUS=Trigger failed';\n\n", 1)
	want = strings.Replace(want, "'Trigger failed'", "TextConst1Err", 1)
	got := csideDeclTestApplyAction(t, fx, action)
	if got != want {
		t.Fatalf("trigger extract mismatch:\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
	csideDeclTestExpectNoActions(t, got, "ERROR(TextConst1Err)", len("ERROR("), PositionEncodingUTF16, cfg, nil)
}

func TestCSideDeclareCursorAtIdentifierEnd(t *testing.T) {
	const src = `OBJECT Codeunit 50351 Cursor End
{
  CODE
  {
    PROCEDURE Run@1();
    BEGIN
      EndCursor := 42;
    END;
  }
}
`
	cfg := csideDeclTestENUConfig()
	fx := csideDeclTestOpen(t, src, PositionEncodingUTF16, nil)
	pos := csideDeclTestPosIn(t, src, "EndCursor := 42", len("EndCursor"), PositionEncodingUTF16)
	actions := csideDeclareAndExtractActions(fx.doc, Range{Start: pos, End: pos}, cfg)
	if len(actions) != 2 {
		t.Fatalf("actions = %v, want local + global declare", csideDeclTestTitles(actions))
	}
	action := csideDeclTestFindAction(t, actions, "Declare local variable 'EndCursor' (Integer)")
	want := strings.Replace(src,
		"    PROCEDURE Run@1();\n    BEGIN\n",
		"    PROCEDURE Run@1();\n    VAR\n      EndCursor@1000 : Integer;\n    BEGIN\n", 1)
	got := csideDeclTestApplyAction(t, fx, action)
	if got != want {
		t.Fatalf("cursor-end declare mismatch:\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
	csideDeclTestExpectNoActions(t, got, "EndCursor := 42", 0, PositionEncodingUTF16, cfg, nil)
}

func TestCSideExtractReusesExistingTextConst(t *testing.T) {
	const src = `OBJECT Codeunit 50311 Existing TextConst
{
  CODE
  {
    VAR
      TextConst1Msg@1000 : TextConst 'ENU=Done;RUS=Done';
      ConfirmMsg@1001 : TextConst 'ENU=Proceed?;RUS=Proceed?';
      EscapedMsg@1002 : TextConst 'ENU=It''s O''Key;RUS=It''s O''Key';

    PROCEDURE Run@1();
    BEGIN
      MESSAGE('Done');
      IF CONFIRM('Proceed?') THEN
        MESSAGE('Done');
      MESSAGE('It''s O''Key');
    END;
  }
}
`
	cfg := csideDeclTestENUConfig()
	cases := []struct {
		name     string
		ctx      string
		literal  string
		existing string
		newCtx   string
	}{
		{"message reuse", "MESSAGE('Done')", "'Done'", "TextConst1Msg", "MESSAGE(TextConst1Msg)"},
		{"confirm reuse fallback suffix", "CONFIRM('Proceed?')", "'Proceed?'", "ConfirmMsg", "CONFIRM(ConfirmMsg)"},
		{"escaped reuse", "MESSAGE('It''s O''Key')", "'It''s O''Key'", "EscapedMsg", "MESSAGE(EscapedMsg)"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fx := csideDeclTestOpen(t, src, PositionEncodingUTF16, nil)
			ctxOff := strings.Index(tc.ctx, tc.literal)
			pos := csideDeclTestPosIn(t, src, tc.ctx, ctxOff+1, PositionEncodingUTF16)
			actions := csideDeclareAndExtractActions(fx.doc, Range{Start: pos, End: pos}, cfg)
			if len(actions) != 1 {
				t.Fatalf("actions = %v, want one reuse action", csideDeclTestTitles(actions))
			}
			action := csideDeclTestFindAction(t, actions, fmt.Sprintf("Replace string with existing TextConst '%s'", tc.existing))
			if action.Edit == nil || len(action.Edit.Changes[fx.uri]) != 1 {
				t.Fatalf("reuse must be a single edit, got %+v", action.Edit)
			}
			want := strings.Replace(src, tc.literal, tc.existing, 1)
			got := csideDeclTestApplyAction(t, fx, action)
			if got != want {
				t.Fatalf("reuse result mismatch:\n--- got ---\n%s\n--- want ---\n%s", got, want)
			}
			newDelta := strings.Index(tc.newCtx, tc.existing)
			csideDeclTestExpectNoActions(t, got, tc.newCtx, newDelta, PositionEncodingUTF16, cfg, nil)
		})
	}
}

func TestCSideUnicodeEncodingsBOMAndLocalizedTitles(t *testing.T) {
	encs := []PositionEncoding{PositionEncodingUTF16, PositionEncodingUTF8}
	langs := []string{config.LanguageENU, config.LanguageRUS}

	const extractDoc = "\ufeff" + "OBJECT Codeunit 50320 Unicode Test\r\n{\r\n  CODE\r\n  {\r\n    PROCEDURE Run@1();\r\n    BEGIN\r\n      MESSAGE('Привет мир');\r\n    END;\r\n  }\r\n}\r\n"

	for _, enc := range encs {
		for _, lang := range langs {
			t.Run("extract/"+string(enc)+"/"+lang, func(t *testing.T) {
				cfg := config.Default()
				cfg.Language = lang
				fx := csideDeclTestOpen(t, extractDoc, enc, nil)
				pos := csideDeclTestPosIn(t, extractDoc, "'Привет мир'", 1, enc)
				actions := csideDeclareAndExtractActions(fx.doc, Range{Start: pos, End: pos}, cfg)
				if len(actions) != 1 {
					t.Fatalf("actions = %v, want one extract action", csideDeclTestTitles(actions))
				}
				wantTitle := "Вынести строку в глобальный TextConst 'TextConst1Msg'"
				if lang == config.LanguageENU {
					wantTitle = "Extract string to global TextConst 'TextConst1Msg'"
				}
				action := csideDeclTestFindAction(t, actions, wantTitle)
				want := strings.Replace(extractDoc,
					"    PROCEDURE Run@1();\r\n",
					"    VAR\r\n      TextConst1Msg@1000 : TextConst 'ENU=Привет мир;RUS=Привет мир';\r\n\r\n    PROCEDURE Run@1();\r\n", 1)
				want = strings.Replace(want, "'Привет мир'", "TextConst1Msg", 1)
				got := csideDeclTestApplyAction(t, fx, action)
				if got != want {
					t.Fatalf("extract mismatch:\n--- got ---\n%q\n--- want ---\n%q", got, want)
				}
				csideDeclTestExpectNoActions(t, got, "MESSAGE(TextConst1Msg)", len("MESSAGE("), enc, cfg, nil)
			})
		}
	}

	const declareDoc = "\ufeff" + "OBJECT Codeunit 50321 Unicode Declare\r\n{\r\n  CODE\r\n  {\r\n    PROCEDURE Run@1();\r\n    BEGIN\r\n      IF ФлагL THEN\r\n        MESSAGE('x');\r\n    END;\r\n  }\r\n}\r\n"

	for _, enc := range encs {
		for _, lang := range langs {
			t.Run("declare/"+string(enc)+"/"+lang, func(t *testing.T) {
				cfg := config.Default()
				cfg.Language = lang
				fx := csideDeclTestOpen(t, declareDoc, enc, nil)
				pos := csideDeclTestPosIn(t, declareDoc, "IF ФлагL THEN", len("IF "), enc)
				actions := csideDeclareAndExtractActions(fx.doc, Range{Start: pos, End: pos}, cfg)
				if len(actions) != 2 {
					t.Fatalf("actions = %v, want local + global declare", csideDeclTestTitles(actions))
				}
				localTitle := "Объявить локальную переменную 'ФлагL' (Boolean)"
				globalTitle := "Объявить глобальную переменную 'ФлагL' (Boolean)"
				if lang == config.LanguageENU {
					localTitle = "Declare local variable 'ФлагL' (Boolean)"
					globalTitle = "Declare global variable 'ФлагL' (Boolean)"
				}
				localAction := csideDeclTestFindAction(t, actions, localTitle)
				csideDeclTestFindAction(t, actions, globalTitle)

				want := strings.Replace(declareDoc,
					"    PROCEDURE Run@1();\r\n    BEGIN\r\n",
					"    PROCEDURE Run@1();\r\n    VAR\r\n      ФлагL@1000 : Boolean;\r\n    BEGIN\r\n", 1)
				got := csideDeclTestApplyAction(t, fx, localAction)
				if got != want {
					t.Fatalf("declare mismatch:\n--- got ---\n%q\n--- want ---\n%q", got, want)
				}
				csideDeclTestExpectNoActions(t, got, "IF ФлагL THEN", len("IF "), enc, cfg, nil)
			})
		}
	}
}

func TestCSideDeclareNegativeCases(t *testing.T) {
	cfg := csideDeclTestENUConfig()
	utf16 := PositionEncodingUTF16

	cases := []struct {
		name string
		src  string
		ctx  string
		off  int
	}{
		{
			name: "already declared variable",
			src: `OBJECT Codeunit 50330 Neg Declared
{
  CODE
  {
    PROCEDURE Run@1();
    VAR
      KnownL@1000 : Integer;
    BEGIN
      KnownL := 1;
    END;
  }
}
`,
			ctx: "KnownL := 1",
			off: 0,
		},
		{
			name: "builtin MESSAGE",
			src: `OBJECT Codeunit 50331 Neg Builtin
{
  CODE
  {
    PROCEDURE Run@1();
    BEGIN
      MESSAGE('x');
    END;
  }
}
`,
			ctx: "MESSAGE('x')",
			off: 0,
		},
		{
			name: "builtin TODAY",
			src: `OBJECT Codeunit 50332 Neg Today
{
  CODE
  {
    PROCEDURE Run@1();
    BEGIN
      TodayL := TODAY;
    END;
  }
}
`,
			ctx: "TODAY",
			off: 0,
		},
		{
			name: "keyword BEGIN",
			src: `OBJECT Codeunit 50333 Neg Keyword
{
  CODE
  {
    PROCEDURE Run@1();
    BEGIN
      MESSAGE('x');
    END;
  }
}
`,
			ctx: "BEGIN",
			off: 0,
		},
		{
			name: "member access",
			src: `OBJECT Table 50334 Neg Member
{
  CODE
  {
    PROCEDURE Run@1();
    BEGIN
      Rec.UnknownField := 1;
    END;
  }
}
`,
			ctx: "UnknownField",
			off: 0,
		},
		{
			name: "unresolved call",
			src: `OBJECT Codeunit 50335 Neg Call
{
  CODE
  {
    PROCEDURE Run@1();
    BEGIN
      UnknownFunc(1);
    END;
  }
}
`,
			ctx: "UnknownFunc",
			off: 0,
		},
		{
			name: "unknown WITH scope",
			src: `OBJECT Codeunit 50336 Neg With
{
  CODE
  {
    PROCEDURE Run@1();
    BEGIN
      WITH UnknownRecL DO
        UnknownFieldL := 1;
    END;
  }
}
`,
			ctx: "UnknownFieldL",
			off: 0,
		},
		{
			name: "identifier over 30 runes",
			src: `OBJECT Codeunit 50337 Neg Long
{
  CODE
  {
    PROCEDURE Run@1();
    BEGIN
      IdentifierNameThatIsDefinitelyTooLongL := 1;
    END;
  }
}
`,
			ctx: "IdentifierNameThatIsDefinitelyTooLongL",
			off: 0,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fx := csideDeclTestOpen(t, tc.src, utf16, nil)
			pos := csideDeclTestPosIn(t, tc.src, tc.ctx, tc.off, utf16)
			actions := csideDeclareAndExtractActions(fx.doc, Range{Start: pos, End: pos}, cfg)
			if len(actions) != 0 {
				t.Fatalf("expected 0 actions, got %+v", csideDeclTestTitles(actions))
			}
		})
	}
}

func TestCSideExtractNegativeCases(t *testing.T) {
	cfg := csideDeclTestENUConfig()
	utf16 := PositionEncodingUTF16

	cases := []struct {
		name string
		src  string
		ctx  string
		off  int
	}{
		{
			name: "empty string",
			src: `OBJECT Codeunit 50340 Neg Empty
{
  CODE
  {
    PROCEDURE Run@1();
    BEGIN
      MESSAGE('');
    END;
  }
}
`,
			ctx: "''",
			off: 1,
		},
		{
			name: "TextConst declaration in VAR",
			src: `OBJECT Codeunit 50341 Neg Var TextConst
{
  CODE
  {
    VAR
      MsgG@1000 : TextConst 'ENU=Done;RUS=Done';

    PROCEDURE Run@1();
    BEGIN
      MESSAGE(MsgG);
    END;
  }
}
`,
			ctx: "'ENU=Done;RUS=Done'",
			off: 5,
		},
		{
			name: "comment containing string",
			src: `OBJECT Codeunit 50342 Neg Comment
{
  CODE
  {
    PROCEDURE Run@1();
    BEGIN
      // 'Done'
      MESSAGE('x');
    END;
  }
}
`,
			ctx: "// 'Done'",
			off: len("// '"),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fx := csideDeclTestOpen(t, tc.src, utf16, nil)
			pos := csideDeclTestPosIn(t, tc.src, tc.ctx, tc.off, utf16)
			actions := csideDeclareAndExtractActions(fx.doc, Range{Start: pos, End: pos}, cfg)
			if len(actions) != 0 {
				t.Fatalf("expected 0 actions, got %+v", csideDeclTestTitles(actions))
			}
		})
	}
}

func TestCSideDeclareAndExtractNilSafetyAndDefaults(t *testing.T) {
	if got := csideDeclareAndExtractActions(nil, Range{}, nil); got != nil {
		t.Fatalf("nil doc actions = %+v, want nil", got)
	}
	if got := csideDeclareAndExtractActions(&docSemantic{Obj: &objectfile.ObjectFile{}}, Range{}, nil); got != nil {
		t.Fatalf("nil model actions = %+v, want nil", got)
	}
	if got := csideDeclareAndExtractActions(&docSemantic{}, Range{}, nil); got != nil {
		t.Fatalf("empty doc actions = %+v, want nil", got)
	}

	const src = `OBJECT Codeunit 50350 Nil Config
{
  CODE
  {
    PROCEDURE Run@1();
    BEGIN
      MESSAGE('Hi');
    END;
  }
}
`
	fx := csideDeclTestOpen(t, src, PositionEncodingUTF16, nil)
	pos := csideDeclTestPosIn(t, src, "'Hi'", 1, PositionEncodingUTF16)
	actions := csideDeclareAndExtractActions(fx.doc, Range{Start: pos, End: pos}, nil)
	if len(actions) != 1 {
		t.Fatalf("actions = %v, want one extract action with default config", csideDeclTestTitles(actions))
	}
	action := csideDeclTestFindAction(t, actions, "Вынести строку в глобальный TextConst 'TextConst1Msg'")
	want := strings.Replace(src,
		"    PROCEDURE Run@1();",
		"    VAR\n      TextConst1Msg@1000 : TextConst 'ENU=Hi;RUS=Hi';\n\n    PROCEDURE Run@1();", 1)
	want = strings.Replace(want, "'Hi'", "TextConst1Msg", 1)
	got := csideDeclTestApplyAction(t, fx, action)
	if got != want {
		t.Fatalf("default config extract mismatch:\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
}
