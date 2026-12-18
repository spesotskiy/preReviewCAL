package cal

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func TestLexRoundTrip(t *testing.T) {
	src := "    BEGIN\r\n" +
		"      // line comment\r\n" +
		"      { block { nested } comment }\r\n" +
		"      \"Item No.\" := 'ABC''DEF';\r\n" +
		"      IF (Qty >= 10.5) AND (PostingDate <> 0D) THEN\r\n" +
		"        EXIT;\r\n" +
		"    END;\r\n"

	toks := Lex(src)
	if got := Render(toks); got != src {
		t.Fatalf("lex round-trip mismatch:\ngot:\n%q\nwant:\n%q", got, src)
	}
}

func TestParseCodeSection(t *testing.T) {
	code := "    VAR\r\n" +
		"      GlobalRec@1000 : TEMPORARY Record 32;\r\n" +
		"      ConfirmMsg@1001 : TextConst 'ENU=Are you sure?;RUS=Вы уверены?';\r\n" +
		"\r\n" +
		"    [EventSubscriber(Codeunit,80,OnBeforePostSalesDoc,'',false,false)]\r\n" +
		"    LOCAL PROCEDURE HandleBeforePost@1(VAR SalesHeader@1000 : Record 36;CommitIsSuppressed@1001 : Boolean) Result : Boolean;\r\n" +
		"    VAR\r\n" +
		"      LocalInt@1002 : Integer;\r\n" +
		"    BEGIN\r\n" +
		"      LocalInt := 1;\r\n" +
		"      Result := TRUE;\r\n" +
		"    END;\r\n" +
		"\r\n" +
		"    BEGIN\r\n" +
		"    {\r\n" +
		"      Docs\r\n" +
		"    }\r\n" +
		"    END.\r\n"

	cs := ParseCodeSection(code)
	if cs.GlobalVars == nil || len(cs.GlobalVars.Decls) != 2 {
		t.Fatalf("expected 2 global vars, got %+v", cs.GlobalVars)
	}
	if !cs.GlobalVars.Decls[0].IsTemporary || cs.GlobalVars.Decls[0].SubtypeID != 32 {
		t.Fatalf("unexpected GlobalRec: %+v", cs.GlobalVars.Decls[0])
	}
	if !cs.GlobalVars.Decls[1].IsTextConst {
		t.Fatalf("expected ConfirmMsg IsTextConst=true")
	}
	if len(cs.Procedures) != 1 {
		t.Fatalf("expected 1 procedure, got %d", len(cs.Procedures))
	}
	p := cs.Procedures[0]
	if !p.HasAttribute("EventSubscriber") || !p.IsLocal || p.Name != "HandleBeforePost" {
		t.Fatalf("unexpected proc: %+v", p)
	}
	if len(p.Params) != 2 || !p.Params[0].IsVarParam || p.Params[0].SubtypeID != 36 {
		t.Fatalf("unexpected params: %+v", p.Params)
	}
	if p.ReturnVar == nil || p.ReturnVar.Name != "Result" {
		t.Fatalf("expected ReturnVar Result, got %+v", p.ReturnVar)
	}
	if p.LocalVars == nil || len(p.LocalVars.Decls) != 1 || p.LocalVars.Decls[0].Name != "LocalInt" {
		t.Fatalf("unexpected local vars: %+v", p.LocalVars)
	}
	if cs.DocStart == -1 || cs.DocEnd == -1 {
		t.Fatalf("expected documentation block")
	}
}

func TestParseCodeSectionTrickyBodiesAndStreamingOffsets(t *testing.T) {
	lines := []string{
		"    VAR",
		"      GlobalBeginText@1000 : TextConst 'ENU=BEGIN;END';",
		"      GlobalCaseStatus@1001 : Integer;",
		"",
		"    [EventSubscriber(Codeunit,80,OnBeforePost,'',false,false)]",
		"    LOCAL PROCEDURE Tricky@1(VAR A@1000 : Integer) Result : Boolean;",
		"    VAR",
		"      Txt@1002 : TextConst 'ENU=A ''BEGIN'' / END;",
		"        RUS=Строка { END } BEGIN'",
		"        ;",
		"      LocalBeginDate@1003 : Integer;",
		"    BEGIN",
		"      // BEGIN CASE END",
		"      Msg := 'BEGIN CASE END ''END''';",
		"      \"END\" := 'it''s // END;';",
		"      \"BEGIN\" := \"END\"\"BEGIN\";",
		"      { outer { END; } BEGIN }",
		"      // END;",
		"      BeginDate := EndPos + CaseStatus + PreEnd;",
		"      IF A > 0 THEN",
		"      BEGIN",
		"        REPEAT",
		"          A := A - 1;",
		"        UNTIL A = 0;",
		"      END;",
		"      CASE Status OF",
		"        0: Result := TRUE;",
		"      ELSE",
		"        BEGIN",
		"          Result := FALSE;",
		"        END;",
		"      END;",
		"    END;",
		"",
		"    BEGIN",
		"    {",
		"      if a then begin end;",
		"      { nested BEGIN }",
		"    }",
		"    END.",
	}
	code := strings.Join(lines, "\r\n") + "\r\n"

	cs := ParseCodeSection(code)
	if cs.Raw != code {
		t.Fatalf("Raw not preserved")
	}
	if cs.GlobalVars == nil || len(cs.GlobalVars.Decls) != 2 {
		t.Fatalf("expected 2 global vars, got %+v", cs.GlobalVars)
	}
	gv := cs.GlobalVars
	if gv.VarWordPos != strings.Index(code, "VAR") {
		t.Errorf("GlobalVars.VarWordPos = %d, want %d", gv.VarWordPos, strings.Index(code, "VAR"))
	}
	if gv.StartOffset != lineStartOf(code, gv.VarWordPos) {
		t.Errorf("GlobalVars StartOffset = %d, want %d", gv.StartOffset, lineStartOf(code, gv.VarWordPos))
	}
	if gv.EndOffset != gv.Decls[1].EndOffset || gv.Decls[1].EndOffset <= gv.Decls[1].NameEnd {
		t.Errorf("unexpected GlobalVars EndOffset: %+v", gv)
	}
	if !gv.Decls[0].IsTextConst || gv.Decls[0].BaseType != "TextConst" {
		t.Errorf("unexpected GlobalBeginText: %+v", gv.Decls[0])
	}
	if gv.Decls[0].NameStart != strings.Index(code, "GlobalBeginText") {
		t.Errorf("GlobalBeginText NameStart = %d, want %d", gv.Decls[0].NameStart, strings.Index(code, "GlobalBeginText"))
	}
	if gv.Decls[0].DeclText != "GlobalBeginText@1000 : TextConst 'ENU=BEGIN;END';" {
		t.Errorf("GlobalBeginText DeclText = %q", gv.Decls[0].DeclText)
	}
	if gv.Decls[1].Name != "GlobalCaseStatus" || gv.Decls[1].IsTextConst || gv.Decls[1].BaseType != "Integer" {
		t.Errorf("unexpected GlobalCaseStatus: %+v", gv.Decls[1])
	}

	if len(cs.Procedures) != 1 {
		t.Fatalf("expected 1 procedure, got %d", len(cs.Procedures))
	}
	p := cs.Procedures[0]
	if !p.IsLocal || p.IsEvent || p.Name != "Tricky" || p.RawName != "Tricky" || p.ID != "1" {
		t.Fatalf("unexpected proc header: %+v", p)
	}
	if p.HeaderStart != strings.Index(code, "LOCAL PROCEDURE Tricky") {
		t.Errorf("HeaderStart = %d, want %d", p.HeaderStart, strings.Index(code, "LOCAL PROCEDURE Tricky"))
	}
	// StartOffset spans from the first attribute line, matching the legacy parser.
	wantProcStart := lineStartOf(code, strings.Index(code, "[EventSubscriber"))
	if p.StartOffset != wantProcStart {
		t.Errorf("StartOffset = %d, want %d", p.StartOffset, wantProcStart)
	}
	if len(p.Attributes) != 1 || p.Attributes[0].Name != "EventSubscriber" {
		t.Fatalf("unexpected attributes: %+v", p.Attributes)
	}
	if p.Attributes[0].Raw != "[EventSubscriber(Codeunit,80,OnBeforePost,'',false,false)]" {
		t.Errorf("unexpected attribute Raw: %q", p.Attributes[0].Raw)
	}
	if len(p.Params) != 1 || p.Params[0].Name != "A" || !p.Params[0].IsVarParam || p.Params[0].ID != "1000" || p.Params[0].BaseType != "Integer" {
		t.Fatalf("unexpected params: %+v", p.Params)
	}
	if p.ReturnVar == nil || p.ReturnVar.Name != "Result" || p.ReturnVar.BaseType != "Boolean" || p.ReturnVar.TypeText != "Boolean" {
		t.Fatalf("unexpected return var: %+v", p.ReturnVar)
	}
	if p.LocalVars == nil || len(p.LocalVars.Decls) != 2 {
		t.Fatalf("expected 2 local vars, got %+v", p.LocalVars)
	}
	txt := p.LocalVars.Decls[0]
	if txt.Name != "Txt" || !txt.IsTextConst || txt.BaseType != "TextConst" {
		t.Fatalf("unexpected TextConst local: %+v", txt)
	}
	if !strings.Contains(txt.TypeText, "RUS=Строка { END } BEGIN") {
		t.Errorf("multiline TextConst TypeText truncated: %q", txt.TypeText)
	}
	lbd := p.LocalVars.Decls[1]
	if lbd.Name != "LocalBeginDate" || lbd.NameStart != strings.Index(code, "LocalBeginDate@1003") || lbd.DeclText != "LocalBeginDate@1003 : Integer;" {
		t.Errorf("unexpected LocalBeginDate: %+v", lbd)
	}
	if p.LocalVars.VarWordPos != strings.Index(code, "    VAR\r\n      Txt")+4 {
		t.Errorf("local VAR VarWordPos = %d, want %d", p.LocalVars.VarWordPos, strings.Index(code, "    VAR\r\n      Txt")+4)
	}

	// The real body END; is followed by the blank line and documentation BEGIN.
	docMarker := "\r\n\r\n    BEGIN\r\n    {"
	docIdx := strings.Index(code, docMarker)
	if docIdx < 0 {
		t.Fatal("doc marker not found")
	}
	if p.BodyStart != strings.Index(code, "BEGIN\r\n      // BEGIN CASE END") {
		t.Errorf("BodyStart = %d, want %d", p.BodyStart, strings.Index(code, "BEGIN\r\n      // BEGIN CASE END"))
	}
	if p.BodyEnd != docIdx {
		t.Errorf("BodyEnd = %d, want %d (real matching END; / lineEndAfter mismatch)", p.BodyEnd, docIdx)
	}
	if p.EndOffset != lineEndAfter(code, p.BodyEnd) {
		t.Errorf("EndOffset = %d, want %d", p.EndOffset, lineEndAfter(code, p.BodyEnd))
	}
	if code[p.BodyEnd-4:p.BodyEnd] != "END;" {
		t.Errorf("BodyEnd does not end at END;: %q", code[p.BodyEnd-4:p.BodyEnd])
	}

	docStart := strings.Index(code, "BEGIN\r\n    {\r\n      if a then begin end;")
	docEnd := strings.Index(code, "    END.") + len("    END.")
	if cs.DocStart != docStart || cs.DocEnd != docEnd {
		t.Errorf("doc span = [%d,%d), want [%d,%d)", cs.DocStart, cs.DocEnd, docStart, docEnd)
	}
}

func TestParseCodeSectionAttributesEventsForwardAndEmpty(t *testing.T) {
	code := "    [EventSubscriber(Codeunit,80,OnBeforePost,'',false,false)]\r\n" +
		"    [TryFunction]\r\n" +
		"    LOCAL PROCEDURE Handle@1();\r\n" +
		"    BEGIN\r\n" +
		"    END;\r\n" +
		"\r\n" +
		"    PROCEDURE Forward@2();\r\n" +
		"\r\n" +
		"    EVENT MyCodeunit@1000::OnEvent@1001(Arg@1000 : Integer);\r\n" +
		"    EVENT MyCodeunit@1000::OnEvent2@1002();\r\n" +
		"\r\n" +
		"    [Integration]\r\n" +
		"    EVENT ProcWithBody@3();\r\n" +
		"    BEGIN\r\n" +
		"    END;\r\n"

	cs := ParseCodeSection(code)
	if len(cs.Procedures) != 5 {
		t.Fatalf("expected 5 procedures/events, got %d", len(cs.Procedures))
	}

	handle := cs.Procedures[0]
	if !handle.IsLocal || handle.IsEvent || handle.Name != "Handle" || handle.ID != "1" {
		t.Fatalf("unexpected Handle: %+v", handle)
	}
	if len(handle.Attributes) != 2 || !handle.HasAttribute("EventSubscriber") || !handle.HasAttribute("TryFunction") {
		t.Fatalf("unexpected Handle attributes: %+v", handle.Attributes)
	}
	bodyStart := strings.Index(code, "BEGIN\r\n    END;")
	if handle.BodyStart != bodyStart {
		t.Errorf("Handle BodyStart = %d, want %d", handle.BodyStart, bodyStart)
	}
	if handle.BodyEnd != bodyStart+len("BEGIN\r\n    END;") {
		t.Errorf("Handle BodyEnd = %d, want %d", handle.BodyEnd, bodyStart+len("BEGIN\r\n    END;"))
	}

	forward := cs.Procedures[1]
	if forward.Name != "Forward" || forward.ID != "2" || forward.BodyStart != -1 || forward.BodyEnd != -1 || forward.HeaderEnd == 0 || forward.EndOffset != forward.HeaderEnd {
		t.Fatalf("unexpected forward declaration: %+v", forward)
	}

	onEvent := cs.Procedures[2]
	if !onEvent.IsEvent || onEvent.Name != "MyCodeunit@1000::OnEvent@1001" || onEvent.RawName != onEvent.Name {
		t.Fatalf("unexpected event declaration: %+v", onEvent)
	}
	if onEvent.NameStart != strings.Index(code, "MyCodeunit@1000::OnEvent@1001") || onEvent.NameEnd != onEvent.NameStart+len("MyCodeunit@1000::OnEvent@1001") {
		t.Errorf("unexpected event name span: [%d,%d)", onEvent.NameStart, onEvent.NameEnd)
	}
	if len(onEvent.Params) != 1 || onEvent.Params[0].Name != "Arg" || onEvent.Params[0].ID != "1000" {
		t.Fatalf("unexpected event params: %+v", onEvent.Params)
	}

	onEvent2 := cs.Procedures[3]
	if !onEvent2.IsEvent || onEvent2.Name != "MyCodeunit@1000::OnEvent2@1002" || len(onEvent2.Params) != 0 || onEvent2.BodyStart != -1 {
		t.Fatalf("unexpected second event declaration: %+v", onEvent2)
	}

	withBody := cs.Procedures[4]
	if !withBody.IsEvent || !withBody.IsEventPublisher() || withBody.Name != "ProcWithBody@3" {
		t.Fatalf("unexpected event with body: %+v", withBody)
	}
	if withBody.BodyStart == -1 || withBody.BodyEnd == -1 || withBody.BodyEnd <= withBody.BodyStart {
		t.Errorf("expected parsed body for EVENT with body: %+v", withBody)
	}
}

func TestParseCodeSectionMalformedTerminates(t *testing.T) {
	cases := []struct {
		name string
		raw  string
	}{
		{"empty", ""},
		{"comments only", "// comment\r\n{ block { nested } }\r\n"},
		{"unclosed begin", "PROCEDURE Foo@1();\r\nBEGIN\r\n  IF X THEN\r\n"},
		{"unclosed block comment in body", "PROCEDURE Foo@1();\r\nBEGIN\r\n{ unclosed comment\r\n  BEGIN\r\n"},
		{"unclosed string in body", "PROCEDURE Foo@1();\r\nBEGIN\r\n  X := 'BEGIN END\r\n  Y := 1;\r\nEND;\r\n"},
		{"only var at eof", "VAR\r\n  X@1000 : Integer;\r\n"},
		{"procedure header at eof", "PROCEDURE Foo@1();"},
		{"unclosed attribute", "[TryFunction\r\nPROCEDURE Foo@1();\r\nBEGIN END;"},
		{"unclosed params", "PROCEDURE Foo@1(A@1000 : Integer;\r\nBEGIN END;"},
		{"unexpected tokens", "END ; [ ] } PROCEDURE PROCEDURE"},
		{"lone cr", "\rPROCEDURE Foo@1();\r\nBEGIN\r\nEND;\r\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cs := ParseCodeSection(tc.raw)
			if cs == nil || cs.Raw != tc.raw {
				t.Fatalf("ParseCodeSection returned %+v", cs)
			}
			td := ParseTrigger(tc.raw)
			if td == nil || td.Raw != tc.raw {
				t.Fatalf("ParseTrigger returned %+v", td)
			}
		})
	}
}

func TestParseTriggerStreamingTrickyBody(t *testing.T) {
	raw := "VAR\r\n" +
		"  TriggerRec@1000 : TEMPORARY Record 32;\r\n" +
		"  TriggerText@1001 : TextConst 'ENU=BEGIN;END';\r\n" +
		"BEGIN\r\n" +
		"  // END;\r\n" +
		"  IF X = 'BEGIN CASE END' THEN\r\n" +
		"  BEGIN\r\n" +
		"    { nested { END; } BEGIN }\r\n" +
		"    Y := \"END\" + BeginDate + EndPos + CaseStatus + PreEnd;\r\n" +
		"    REPEAT\r\n" +
		"      Y := Y - 1;\r\n" +
		"    UNTIL Y = 0;\r\n" +
		"  END;\r\n" +
		"  CASE Type OF\r\n" +
		"    0: MESSAGE('''END''');\r\n" +
		"  END;\r\n" +
		"END;\r\n"

	td := ParseTrigger(raw)
	if td.LocalVars == nil || len(td.LocalVars.Decls) != 2 {
		t.Fatalf("expected 2 trigger vars, got %+v", td.LocalVars)
	}
	if !td.LocalVars.Decls[0].IsTemporary || td.LocalVars.Decls[0].SubtypeID != 32 {
		t.Errorf("unexpected TriggerRec: %+v", td.LocalVars.Decls[0])
	}
	if !td.LocalVars.Decls[1].IsTextConst || td.LocalVars.Decls[1].DeclText != "TriggerText@1001 : TextConst 'ENU=BEGIN;END';" {
		t.Errorf("unexpected TriggerText: %+v", td.LocalVars.Decls[1])
	}
	wantStart := strings.Index(raw, "BEGIN\r\n  // END;")
	if td.BodyStart != wantStart {
		t.Errorf("BodyStart = %d, want %d", td.BodyStart, wantStart)
	}
	wantEnd := strings.LastIndex(raw, "END;") + len("END;")
	if td.BodyEnd != wantEnd {
		t.Errorf("BodyEnd = %d, want %d", td.BodyEnd, wantEnd)
	}

	// Trigger with only VAR and no body.
	varOnly := "VAR\r\n  X@1000 : Integer;\r\n"
	td2 := ParseTrigger(varOnly)
	if td2.LocalVars == nil || len(td2.LocalVars.Decls) != 1 || td2.BodyStart != -1 || td2.BodyEnd != -1 {
		t.Errorf("unexpected VAR-only trigger: %+v", td2)
	}

	// Unclosed trigger body must terminate with BodyEnd at EOF.
	unclosed := "BEGIN\r\n  X := 1;\r\n"
	td3 := ParseTrigger(unclosed)
	if td3.BodyStart != 0 || td3.BodyEnd != len(unclosed) {
		t.Errorf("unexpected unclosed trigger: %+v", td3)
	}
}

// extractTestCodeSections returns the raw body of every top-level CODE section
// in a NAV object file, mirroring internal/objectfile's CODE block extraction.
func extractTestCodeSections(raw string) []string {
	var out []string
	pos := 0
	for pos < len(raw) {
		lineEnd := testNextLineEnd(raw, pos)
		if strings.TrimSpace(raw[pos:lineEnd]) == "CODE" {
			openEnd := testNextLineEnd(raw, lineEnd)
			if lineEnd < len(raw) && strings.TrimSpace(raw[lineEnd:openEnd]) == "{" {
				bodyStart := openEnd
				bodyEnd, secEnd := testScanCodeSectionEnd(raw, bodyStart)
				out = append(out, raw[bodyStart:bodyEnd])
				pos = testNextLineEnd(raw, secEnd)
				continue
			}
		}
		pos = lineEnd
	}
	return out
}

func testNextLineEnd(s string, pos int) int {
	if pos >= len(s) {
		return len(s)
	}
	idx := strings.IndexByte(s[pos:], '\n')
	if idx == -1 {
		return len(s)
	}
	return pos + idx + 1
}

func testScanCodeSectionEnd(raw string, bodyStart int) (int, int) {
	depth := 1
	i := bodyStart
	for i < len(raw) {
		ch := raw[i]
		if ch == '\'' {
			i++
			for i < len(raw) {
				if raw[i] == '\'' {
					if i+1 < len(raw) && raw[i+1] == '\'' {
						i += 2
						continue
					}
					i++
					break
				}
				if raw[i] == '\n' {
					break
				}
				i++
			}
			continue
		}
		if ch == '/' && i+1 < len(raw) && raw[i+1] == '/' {
			for i < len(raw) && raw[i] != '\n' {
				i++
			}
			continue
		}
		if ch == '{' {
			depth++
			i++
			continue
		}
		if ch == '}' {
			depth--
			if depth == 0 {
				return lineStartOf(raw, i), i + 1
			}
			i++
			continue
		}
		i++
	}
	return len(raw), len(raw)
}

func TestParseCodeSectionMatchesLexReferenceOnTestdata(t *testing.T) {
	root := filepath.Join("..", "..", "testdata")
	fileCount := 0
	sectionCount := 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(strings.ToLower(path), ".txt") {
			return nil
		}
		fileCount++
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for idx, codeRaw := range extractTestCodeSections(string(data)) {
			sectionCount++
			got := ParseCodeSection(codeRaw)
			want := parseCodeSectionViaLex(codeRaw)
			if !reflect.DeepEqual(got, want) {
				t.Errorf("ParseCodeSection mismatch for %s CODE[%d] (len=%d)", path, idx, len(codeRaw))
				if !reflect.DeepEqual(got.GlobalVars, want.GlobalVars) {
					t.Errorf("  GlobalVars mismatch: got %+v want %+v", got.GlobalVars, want.GlobalVars)
				}
				if len(got.Procedures) != len(want.Procedures) {
					t.Errorf("  procedure count got %d want %d", len(got.Procedures), len(want.Procedures))
				} else {
					for i := range got.Procedures {
						if !reflect.DeepEqual(got.Procedures[i], want.Procedures[i]) {
							t.Errorf("  first differing procedure[%d]: got %+v want %+v", i, got.Procedures[i], want.Procedures[i])
							break
						}
					}
				}
			}
			gotTrigger := ParseTrigger(codeRaw)
			wantTrigger := parseTriggerViaLex(codeRaw)
			if !reflect.DeepEqual(gotTrigger, wantTrigger) {
				t.Errorf("ParseTrigger mismatch for %s CODE[%d]: got %+v want %+v", path, idx, gotTrigger, wantTrigger)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walking testdata: %v", err)
	}
	if fileCount == 0 {
		t.Fatal("no testdata .txt files found")
	}
	if sectionCount < 50 {
		t.Fatalf("expected at least 50 CODE sections in testdata, checked %d", sectionCount)
	}
	t.Logf("verified %d CODE sections across %d testdata files", sectionCount, fileCount)
}

func TestParseCodeSectionAndLexEdgeParity(t *testing.T) {
	lexInputs := []string{
		"'abc\nBEGIN",
		"\"foo\nEND",
		"{ { comment",
		"'unterminated",
		"\"unterminated",
		"{ nested { comment",
	}
	for i, in := range lexInputs {
		toks := Lex(in)
		if got := Render(toks); got != in {
			t.Errorf("lex input %d not lossless: got %q want %q", i, got, in)
		}
		if len(toks) == 0 {
			t.Errorf("lex input %d produced no tokens", i)
			continue
		}
		if toks[len(toks)-1].End != len(in) {
			t.Errorf("lex input %d last token end = %d, want %d", i, toks[len(toks)-1].End, len(in))
		}
	}

	codeCases := []struct {
		name string
		raw  string
	}{
		{"unterminated string in body", "PROCEDURE Foo@1();\r\nBEGIN\r\n  X := 'abc\nBEGIN\r\nEND;\r\n"},
		{"unterminated quoted ident in body", "PROCEDURE Foo@1();\r\nBEGIN\r\n  \"foo\nEND\r\nEND;\r\n"},
		{"unclosed nested block comment", "PROCEDURE Foo@1();\r\nBEGIN\r\n  { { comment"},
		{"unterminated string in var decl", "VAR\r\n  X@1000 : TextConst 'abc\r\nBEGIN\r\nEND;"},
		{"unterminated quoted ident in header", "PROCEDURE \"foo\r\nBEGIN\r\nEND;"},
		{"unclosed comment at top", "VAR\r\n  X@1000 : Integer;\r\n{ { comment at eof"},
		{"empty string at eof", "PROCEDURE Foo@1(); BEGIN X := '"},
		{"lone cr before procedure", "\rPROCEDURE Foo@1();\r\nBEGIN\r\nEND;\r\n"},
	}
	for _, tc := range codeCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Render(Lex(tc.raw)); got != tc.raw {
				t.Fatalf("Lex not lossless: got %q want %q", got, tc.raw)
			}
			got := ParseCodeSection(tc.raw)
			want := parseCodeSectionViaLex(tc.raw)
			if !reflect.DeepEqual(got, want) {
				t.Errorf("ParseCodeSection mismatch:\ngot:  %+v\nwant: %+v", got, want)
			}
			gotTrigger := ParseTrigger(tc.raw)
			wantTrigger := parseTriggerViaLex(tc.raw)
			if !reflect.DeepEqual(gotTrigger, wantTrigger) {
				t.Errorf("ParseTrigger mismatch:\ngot:  %+v\nwant: %+v", gotTrigger, wantTrigger)
			}
		})
	}
}

func TestParseCodeSectionUnicodeParity(t *testing.T) {
	code := "    VAR\r\n" +
		"      Сообщение@1000 : TextConst 'RUS=Начало BEGIN END CASE';\r\n" +
		"\r\n" +
		"    PROCEDURE Обработка@1(Значение@1000 : Integer) Результат : Boolean;\r\n" +
		"    VAR\r\n" +
		"      Счётчик@1001 : Integer;\r\n" +
		"    BEGIN\r\n" +
		"      // комментарий BEGIN CASE END\r\n" +
		"      Счётчик := Значение + 1;\r\n" +
		"    END;\r\n" +
		"\r\n" +
		"    BEGIN\r\n" +
		"    { Документация BEGIN END }\r\n" +
		"    END.\r\n"

	got := ParseCodeSection(code)
	want := parseCodeSectionViaLex(code)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ParseCodeSection mismatch:\ngot:  %+v\nwant: %+v", got, want)
	}
	if got.GlobalVars == nil || len(got.GlobalVars.Decls) != 1 {
		t.Fatalf("expected 1 global var, got %+v", got.GlobalVars)
	}
	gv := got.GlobalVars.Decls[0]
	if gv.Name != "Сообщение" || gv.NameStart != strings.Index(code, "Сообщение@1000") {
		t.Errorf("unexpected global var name/offset: %+v", gv)
	}
	if !gv.IsTextConst || gv.BaseType != "TextConst" || gv.TypeText != "TextConst 'RUS=Начало BEGIN END CASE'" {
		t.Errorf("unexpected Cyrillic TextConst: %+v", gv)
	}
	if len(got.Procedures) != 1 {
		t.Fatalf("expected 1 procedure, got %d", len(got.Procedures))
	}
	p := got.Procedures[0]
	if p.Name != "Обработка" || p.RawName != "Обработка" || p.ID != "1" {
		t.Errorf("unexpected procedure name: %+v", p)
	}
	if p.NameStart != strings.Index(code, "Обработка@1") {
		t.Errorf("procedure NameStart = %d, want %d", p.NameStart, strings.Index(code, "Обработка@1"))
	}
	if len(p.Params) != 1 || p.Params[0].Name != "Значение" || p.Params[0].BaseType != "Integer" {
		t.Errorf("unexpected params: %+v", p.Params)
	}
	if p.ReturnVar == nil || p.ReturnVar.Name != "Результат" || p.ReturnVar.BaseType != "Boolean" {
		t.Errorf("unexpected return var: %+v", p.ReturnVar)
	}
	if p.LocalVars == nil || len(p.LocalVars.Decls) != 1 || p.LocalVars.Decls[0].Name != "Счётчик" {
		t.Errorf("unexpected local vars: %+v", p.LocalVars)
	}
	if got.DocStart < 0 || got.DocEnd < 0 {
		t.Errorf("expected documentation block span, got [%d,%d)", got.DocStart, got.DocEnd)
	}

	triggerRaw := "VAR\r\n" +
		"  Текст@1000 : TextConst 'RUS=Начало BEGIN END CASE';\r\n" +
		"  Счётчик@1001 : Integer;\r\n" +
		"BEGIN\r\n" +
		"  // комментарий BEGIN CASE END\r\n" +
		"  Счётчик := Счётчик + 1;\r\n" +
		"END;\r\n"
	gotTrigger := ParseTrigger(triggerRaw)
	wantTrigger := parseTriggerViaLex(triggerRaw)
	if !reflect.DeepEqual(gotTrigger, wantTrigger) {
		t.Fatalf("ParseTrigger mismatch:\ngot:  %+v\nwant: %+v", gotTrigger, wantTrigger)
	}
	if gotTrigger.LocalVars == nil || len(gotTrigger.LocalVars.Decls) != 2 {
		t.Fatalf("unexpected trigger vars: %+v", gotTrigger.LocalVars)
	}
	if gotTrigger.LocalVars.Decls[0].Name != "Текст" || gotTrigger.LocalVars.Decls[1].Name != "Счётчик" {
		t.Errorf("unexpected trigger var names: %+v", gotTrigger.LocalVars.Decls)
	}
	if gotTrigger.BodyStart != strings.Index(triggerRaw, "BEGIN\r\n  // комментарий") {
		t.Errorf("trigger BodyStart = %d, want %d", gotTrigger.BodyStart, strings.Index(triggerRaw, "BEGIN\r\n  // комментарий"))
	}
	if wantEnd := len(triggerRaw) - len("\r\n"); gotTrigger.BodyEnd != wantEnd {
		t.Errorf("trigger BodyEnd = %d, want %d", gotTrigger.BodyEnd, wantEnd)
	}
}

func TestLexLosslessAndLineColTracking(t *testing.T) {
	src := "VAR\r\n" +
		"  'ABC''DEF' // коммент\r\n" +
		"  { outer { x }\n" +
		"     y } 1..10 1.5 010126D 120000T 0DT 100L\r\n" +
		"  END"
	toks := Lex(src)
	if got := Render(toks); got != src {
		t.Fatalf("lex round-trip mismatch:\ngot:  %q\nwant: %q", got, src)
	}

	type wantTok struct {
		kind TokenKind
		text string
		line int
		col  int
	}
	want := []wantTok{
		{TokIdent, "VAR", 1, 1},
		{TokNewline, "\r\n", 1, 4},
		{TokWhitespace, "  ", 2, 1},
		{TokString, "'ABC''DEF'", 2, 3},
		{TokWhitespace, " ", 2, 13},
		{TokLineComment, "// коммент", 2, 14},
		{TokNewline, "\r\n", 2, 24},
		{TokWhitespace, "  ", 3, 1},
		{TokBlockComment, "{ outer { x }\n     y }", 3, 3},
		{TokWhitespace, " ", 4, 9},
		{TokNumber, "1", 4, 10},
		{TokRange, "..", 4, 11},
		{TokNumber, "10", 4, 13},
		{TokWhitespace, " ", 4, 15},
		{TokNumber, "1.5", 4, 16},
		{TokWhitespace, " ", 4, 19},
		{TokNumber, "010126D", 4, 20},
		{TokWhitespace, " ", 4, 27},
		{TokNumber, "120000T", 4, 28},
		{TokWhitespace, " ", 4, 35},
		{TokNumber, "0DT", 4, 36},
		{TokWhitespace, " ", 4, 39},
		{TokNumber, "100L", 4, 40},
		{TokNewline, "\r\n", 4, 44},
		{TokWhitespace, "  ", 5, 1},
		{TokIdent, "END", 5, 3},
	}
	if len(toks) != len(want) {
		t.Fatalf("token count = %d, want %d", len(toks), len(want))
	}
	for i, w := range want {
		got := toks[i]
		if got.Kind != w.kind || got.Text != w.text || got.Line != w.line || got.Col != w.col {
			t.Errorf("token[%d] = {kind:%d text:%q line:%d col:%d}, want {kind:%d text:%q line:%d col:%d}",
				i, got.Kind, got.Text, got.Line, got.Col, w.kind, w.text, w.line, w.col)
		}
	}

	lf := "BEGIN\n  // x\n  X := 1;\n  END"
	if got := Render(Lex(lf)); got != lf {
		t.Errorf("LF round-trip mismatch: got %q want %q", got, lf)
	}
	lfToks := Lex(lf)
	last := lfToks[len(lfToks)-1]
	if last.Kind != TokIdent || last.Text != "END" || last.Line != 4 || last.Col != 3 {
		t.Errorf("LF last token = {kind:%d text:%q line:%d col:%d}, want END at 4:3", last.Kind, last.Text, last.Line, last.Col)
	}

	crlf := strings.ReplaceAll(lf, "\n", "\r\n")
	if got := Render(Lex(crlf)); got != crlf {
		t.Errorf("CRLF round-trip mismatch: got %q want %q", got, crlf)
	}
	crlfToks := Lex(crlf)
	last = crlfToks[len(crlfToks)-1]
	if last.Kind != TokIdent || last.Text != "END" || last.Line != 4 || last.Col != 3 {
		t.Errorf("CRLF last token = {kind:%d text:%q line:%d col:%d}, want END at 4:3", last.Kind, last.Text, last.Line, last.Col)
	}
}

// scanMatchingEndTokens is the token-based reference depth matcher.
func scanMatchingEndTokens(tokens []Token, beginIdx int) int {
	if beginIdx < 0 || beginIdx >= len(tokens) {
		return -1
	}
	depth := 0
	for i := beginIdx; i < len(tokens); i++ {
		if tokens[i].IsTrivia() {
			continue
		}
		if tokens[i].IsWord("BEGIN") || tokens[i].IsWord("CASE") {
			depth++
		} else if tokens[i].IsWord("END") {
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

// scanMatchingEndLex is the token-based reference implementation of
// scanMatchingEnd used before the raw streaming scanner was introduced.
func scanMatchingEndLex(raw string, beginStart int) (int, bool) {
	tokens := Lex(raw)
	beginIdx := -1
	for i, tok := range tokens {
		if tok.Start == beginStart && tok.IsWord("BEGIN") {
			beginIdx = i
			break
		}
	}
	if beginIdx == -1 {
		return 0, false
	}
	endIdx := scanMatchingEndTokens(tokens, beginIdx)
	if endIdx == -1 {
		return 0, false
	}
	return tokens[endIdx].End, true
}

func TestScanMatchingEndRawMatchesTokenScan(t *testing.T) {
	cases := []string{
		"BEGIN END;",
		"BEGIN\r\n  X := 'BEGIN CASE END ''END''';\r\n  Y := \"BEGIN\" + \"END\"\"BEGIN\";\r\nEND;",
		"BEGIN\r\n  // BEGIN\r\n  // END;\r\n  { outer { END; } BEGIN }\r\nEND;",
		"BEGIN Case x OF 1: BEGIN END; ELSE BEGIN END; END; END;",
		"BEGIN CaseStart := BeginDate + EndPos + CaseStatus + PreEnd; END;",
		"BEGIN Rec.END; END;",
		"BEGIN\r\n  X := 'unclosed string END;\r\n  Y := 1;\r\nEND;",
		"BEGIN\r\n  { unclosed comment BEGIN END;\r\n",
		"BEGIN\r\n  IF X THEN BEGIN BEGIN END; END;\r\nEND;",
		"BEGIN REPEAT X := X - 1; UNTIL X = 0; END;",
		"BEGIN\r\n  X := 0D;\r\n  Y := 010126D;\r\n  Z := 12.34;\r\nEND;",
		"BEGIN /* not a comment */ END;",
		"BEGIN\r\n  CASE Type OF\r\n    0: MESSAGE('''END''');\r\n  END;\r\nEND.",
	}
	for i, raw := range cases {
		beginStart := strings.Index(raw, "BEGIN")
		if beginStart < 0 {
			t.Fatalf("case %d has no BEGIN", i)
		}
		gotEnd, gotOK := scanMatchingEndRaw(raw, beginStart)
		wantEnd, wantOK := scanMatchingEndLex(raw, beginStart)
		if gotOK != wantOK || (gotOK && gotEnd != wantEnd) {
			t.Errorf("case %d mismatch: got (%d,%v), want (%d,%v)\nraw: %q", i, gotEnd, gotOK, wantEnd, wantOK, raw)
		}
	}
}

// The functions below are the test-only reference implementation of the
// Lex-based parser used before streaming was introduced. They tokenize the
// entire raw section with Lex and mirror the legacy token-driven parsing logic.

// nextCodeLex is a bounds-safe NextCode for the reference parser.
func nextCodeLex(tokens []Token, idx int) int {
	if idx < 0 || idx >= len(tokens) {
		return -1
	}
	return NextCode(tokens, idx)
}

func parseCodeSectionViaLex(raw string) *CodeSection {
	cs := &CodeSection{
		Raw:      raw,
		DocStart: -1,
		DocEnd:   -1,
	}
	tokens := Lex(raw)
	i := nextCodeLex(tokens, 0)
	if i == -1 {
		return cs
	}

	// Optional global VAR section at top of CODE.
	if tokens[i].IsWord("VAR") {
		vs, nextIdx := parseVarSectionLex(raw, tokens, i)
		cs.GlobalVars = vs
		i = nextCodeLex(tokens, nextIdx)
	}

	// Parse attributes, procedures/events, and trailing Documentation BEGIN ... END.
	for i != -1 && i < len(tokens) {
		var attrs []AttrDecl
		procStart := lineStartOf(raw, tokens[i].Start)

		// Collect attributes: [AttrName] or [AttrName(...)]
		for i != -1 && tokens[i].Kind == TokLBracket {
			attr, nextIdx := parseAttributeLex(raw, tokens, i)
			attrs = append(attrs, attr)
			i = nextCodeLex(tokens, nextIdx)
		}
		if i == -1 {
			break
		}

		// Documentation trigger: BEGIN ... END.
		if tokens[i].IsWord("BEGIN") {
			docEndIdx := scanMatchingEndTokens(tokens, i)
			cs.DocStart = tokens[i].Start
			if docEndIdx >= 0 {
				endOff := tokens[docEndIdx].End
				// Include trailing '.' (or ';')
				nextAfter := nextCodeLex(tokens, docEndIdx+1)
				if nextAfter != -1 && (tokens[nextAfter].Kind == TokDot || tokens[nextAfter].Kind == TokSemi) {
					endOff = tokens[nextAfter].End
				}
				cs.DocEnd = endOff
			} else {
				cs.DocEnd = len(raw)
			}
			break
		}

		// Procedure / LOCAL PROCEDURE / EVENT
		if tokens[i].IsWord("LOCAL") || tokens[i].IsWord("PROCEDURE") || tokens[i].IsWord("EVENT") {
			proc, nextIdx := parseProcedureLex(raw, tokens, i, attrs, procStart)
			if proc != nil {
				cs.Procedures = append(cs.Procedures, proc)
			}
			i = nextCodeLex(tokens, nextIdx)
			continue
		}

		// Unexpected token: advance safely to avoid infinite loop.
		i = nextCodeLex(tokens, i+1)
	}

	return cs
}

func parseTriggerViaLex(raw string) *TriggerDecl {
	td := &TriggerDecl{
		Raw:       raw,
		BodyStart: -1,
		BodyEnd:   -1,
	}
	tokens := Lex(raw)
	i := nextCodeLex(tokens, 0)
	if i == -1 {
		return td
	}

	if tokens[i].IsWord("VAR") {
		vs, nextIdx := parseVarSectionLex(raw, tokens, i)
		td.LocalVars = vs
		i = nextCodeLex(tokens, nextIdx)
	}

	if i != -1 && tokens[i].IsWord("BEGIN") {
		td.BodyStart = tokens[i].Start
		endIdx := scanMatchingEndTokens(tokens, i)
		if endIdx >= 0 {
			endOff := tokens[endIdx].End
			nextAfter := nextCodeLex(tokens, endIdx+1)
			if nextAfter != -1 && tokens[nextAfter].Kind == TokSemi {
				endOff = tokens[nextAfter].End
			}
			td.BodyEnd = endOff
		} else {
			td.BodyEnd = len(raw)
		}
	}

	return td
}

func parseAttributeLex(raw string, tokens []Token, lbracketIdx int) (AttrDecl, int) {
	start := tokens[lbracketIdx].Start
	depth := 0
	name := ""
	i := lbracketIdx
	for i < len(tokens) {
		if tokens[i].Kind == TokLBracket {
			depth++
			if depth == 1 {
				nIdx := nextCodeLex(tokens, i+1)
				if nIdx != -1 && (tokens[nIdx].Kind == TokIdent || tokens[nIdx].Kind == TokQuotedIdent) {
					name = tokens[nIdx].IdentName()
				}
			}
		} else if tokens[i].Kind == TokRBracket {
			depth--
			if depth == 0 {
				end := tokens[i].End
				return AttrDecl{
					Name:        name,
					Raw:         raw[start:end],
					StartOffset: start,
					EndOffset:   end,
				}, i + 1
			}
		}
		i++
	}
	return AttrDecl{Name: name, Raw: raw[start:], StartOffset: start, EndOffset: len(raw)}, len(tokens)
}

func parseProcedureLex(raw string, tokens []Token, idx int, attrs []AttrDecl, procStart int) (*ProcDecl, int) {
	p := &ProcDecl{
		Attributes:  attrs,
		HeaderStart: tokens[idx].Start,
		StartOffset: procStart,
		BodyStart:   -1,
		BodyEnd:     -1,
	}

	i := idx
	if tokens[i].IsWord("LOCAL") {
		p.IsLocal = true
		i = nextCodeLex(tokens, i+1)
	}
	if i == -1 {
		return p, len(tokens)
	}
	if tokens[i].IsWord("EVENT") {
		p.IsEvent = true
		i = nextCodeLex(tokens, i+1)
	} else if tokens[i].IsWord("PROCEDURE") {
		i = nextCodeLex(tokens, i+1)
	}
	if i == -1 {
		return p, len(tokens)
	}

	// Procedure name (for EVENT it can be Var@ID::EventName@ID)
	if p.IsEvent {
		// Scan until '('
		nameStart := tokens[i].Start
		lastEnd := tokens[i].End
		for i != -1 && tokens[i].Kind != TokLParen && tokens[i].Kind != TokSemi {
			lastEnd = tokens[i].End
			i = nextCodeLex(tokens, i+1)
		}
		p.RawName = strings.TrimSpace(raw[nameStart:lastEnd])
		p.Name = p.RawName
		p.NameStart = nameStart
		p.NameEnd = lastEnd
	} else if tokens[i].Kind == TokIdent || tokens[i].Kind == TokQuotedIdent {
		p.RawName = tokens[i].Text
		p.Name = tokens[i].IdentName()
		p.NameStart = tokens[i].Start
		p.NameEnd = tokens[i].End
		i = nextCodeLex(tokens, i+1)
		if i != -1 && tokens[i].Kind == TokAt {
			idIdx := nextCodeLex(tokens, i+1)
			if idIdx != -1 && tokens[idIdx].Kind == TokNumber {
				p.ID = tokens[idIdx].Text
				i = nextCodeLex(tokens, idIdx+1)
			}
		}
	}

	// Parameter list (...)
	if i != -1 && tokens[i].Kind == TokLParen {
		rpIdx := findMatchingParenTokens(tokens, i)
		if rpIdx > i {
			p.Params = parseParamListLex(raw, tokens, i+1, rpIdx)
			i = nextCodeLex(tokens, rpIdx+1)
		} else {
			i = nextCodeLex(tokens, i+1)
		}
	}

	// Optional return value: [ReturnName] : ReturnType;
	if i != -1 && tokens[i].Kind != TokSemi {
		if tokens[i].Kind == TokColon {
			// Unnamed return type: ": Boolean;"
			i = scanUntilSemiTokens(tokens, i)
		} else if tokens[i].Kind == TokIdent || tokens[i].Kind == TokQuotedIdent {
			// Named return variable: "Result : Boolean;"
			rv := &VarDecl{
				Name:        tokens[i].IdentName(),
				RawName:     tokens[i].Text,
				IsQuoted:    tokens[i].Kind == TokQuotedIdent,
				NameStart:   tokens[i].Start,
				NameEnd:     tokens[i].End,
				StartOffset: tokens[i].Start,
			}
			next := nextCodeLex(tokens, i+1)
			if next != -1 && tokens[next].Kind == TokAt {
				idIdx := nextCodeLex(tokens, next+1)
				if idIdx != -1 && tokens[idIdx].Kind == TokNumber {
					rv.ID = tokens[idIdx].Text
					next = nextCodeLex(tokens, idIdx+1)
				}
			}
			if next != -1 && tokens[next].Kind == TokColon {
				semiIdx := scanUntilSemiTokens(tokens, next)
				if semiIdx > next {
					typeText := strings.TrimSpace(raw[tokens[next].End:tokens[semiIdx].Start])
					populateVarTypeLex(rv, typeText)
					rv.EndOffset = tokens[semiIdx].Start
					rv.DeclText = strings.TrimSpace(raw[rv.StartOffset:rv.EndOffset])
				}
				p.ReturnVar = rv
				i = semiIdx
			} else {
				i = scanUntilSemiTokens(tokens, i)
			}
		} else {
			i = scanUntilSemiTokens(tokens, i)
		}
	}

	if i != -1 && i < len(tokens) && tokens[i].Kind == TokSemi {
		p.HeaderEnd = tokens[i].End
		i = nextCodeLex(tokens, i+1)
	}

	// Optional local VAR section
	if i != -1 && tokens[i].IsWord("VAR") {
		vs, nextIdx := parseVarSectionLex(raw, tokens, i)
		p.LocalVars = vs
		i = nextCodeLex(tokens, nextIdx)
	}

	// Procedure body BEGIN ... END;
	if i != -1 && tokens[i].IsWord("BEGIN") {
		p.BodyStart = tokens[i].Start
		endIdx := scanMatchingEndTokens(tokens, i)
		if endIdx >= 0 {
			endOff := tokens[endIdx].End
			nextIdx := endIdx + 1
			nextCode := nextCodeLex(tokens, endIdx+1)
			if nextCode != -1 && tokens[nextCode].Kind == TokSemi {
				endOff = tokens[nextCode].End
				nextIdx = nextCode + 1
			}
			p.BodyEnd = endOff
			p.EndOffset = lineEndAfter(raw, endOff)
			return p, nextIdx
		}
		p.BodyEnd = len(raw)
		p.EndOffset = len(raw)
		return p, len(tokens)
	}

	p.EndOffset = p.HeaderEnd
	return p, i
}

func parseParamListLex(raw string, tokens []Token, startIdx, rpIdx int) []*VarDecl {
	var params []*VarDecl
	i := nextCodeLex(tokens, startIdx)
	for i != -1 && i < rpIdx {
		paramStart := tokens[i].Start
		isVar := false
		if tokens[i].IsWord("VAR") {
			isVar = true
			i = nextCodeLex(tokens, i+1)
			if i == -1 || i >= rpIdx {
				break
			}
		}

		if tokens[i].Kind != TokIdent && tokens[i].Kind != TokQuotedIdent {
			// Skip to next ';'
			for i < rpIdx && tokens[i].Kind != TokSemi {
				i++
			}
			i = nextCodeLex(tokens, i+1)
			continue
		}

		vd := &VarDecl{
			Name:        tokens[i].IdentName(),
			RawName:     tokens[i].Text,
			IsQuoted:    tokens[i].Kind == TokQuotedIdent,
			IsVarParam:  isVar,
			NameStart:   tokens[i].Start,
			NameEnd:     tokens[i].End,
			StartOffset: paramStart,
		}
		i = nextCodeLex(tokens, i+1)
		if i != -1 && i < rpIdx && tokens[i].Kind == TokAt {
			idIdx := nextCodeLex(tokens, i+1)
			if idIdx != -1 && idIdx < rpIdx && tokens[idIdx].Kind == TokNumber {
				vd.ID = tokens[idIdx].Text
				i = nextCodeLex(tokens, idIdx+1)
			}
		}

		if i != -1 && i < rpIdx && tokens[i].Kind == TokColon {
			typeStart := tokens[i].End
			semiIdx := findSemiBeforeTokens(tokens, i+1, rpIdx)
			typeEnd := tokens[rpIdx].Start
			if semiIdx != -1 {
				typeEnd = tokens[semiIdx].Start
			}
			typeText := strings.TrimSpace(raw[typeStart:typeEnd])
			populateVarTypeLex(vd, typeText)
			vd.EndOffset = typeEnd
			vd.DeclText = strings.TrimSpace(raw[paramStart:typeEnd])
			params = append(params, vd)

			if semiIdx != -1 {
				i = nextCodeLex(tokens, semiIdx+1)
			} else {
				break
			}
		} else {
			break
		}
	}
	return params
}

func parseVarSectionLex(raw string, tokens []Token, varIdx int) (*VarSection, int) {
	vs := &VarSection{
		StartOffset: lineStartOf(raw, tokens[varIdx].Start),
		VarWordPos:  tokens[varIdx].Start,
		EndOffset:   lineEndAfter(raw, tokens[varIdx].End),
	}

	i := nextCodeLex(tokens, varIdx+1)
	for i != -1 && i < len(tokens) {
		tok := tokens[i]
		// Stop when we reach BEGIN, PROCEDURE, LOCAL, EVENT, or an attribute '['.
		if tok.IsWord("BEGIN") || tok.IsWord("PROCEDURE") || tok.IsWord("LOCAL") || tok.IsWord("EVENT") || tok.Kind == TokLBracket {
			break
		}
		if tok.Kind != TokIdent && tok.Kind != TokQuotedIdent {
			break
		}

		declLineStart := lineStartOf(raw, tok.Start)
		vd := &VarDecl{
			Name:        tok.IdentName(),
			RawName:     tok.Text,
			IsQuoted:    tok.Kind == TokQuotedIdent,
			NameStart:   tok.Start,
			NameEnd:     tok.End,
			StartOffset: declLineStart,
		}

		j := nextCodeLex(tokens, i+1)
		if j != -1 && tokens[j].Kind == TokAt {
			idIdx := nextCodeLex(tokens, j+1)
			if idIdx != -1 && tokens[idIdx].Kind == TokNumber {
				vd.ID = tokens[idIdx].Text
				j = nextCodeLex(tokens, idIdx+1)
			}
		}
		if j == -1 || tokens[j].Kind != TokColon {
			break
		}

		typeStart := tokens[j].End
		// Scan until ';' at paren/bracket depth 0.
		// Special handling for TextConst that may wrap quotes across lines.
		semiIdx := scanVarDeclSemiLex(raw, tokens, j+1)
		if semiIdx == -1 {
			break
		}

		typeText := strings.TrimSpace(raw[typeStart:tokens[semiIdx].Start])
		populateVarTypeLex(vd, typeText)
		vd.DeclText = strings.TrimSpace(raw[tok.Start:tokens[semiIdx].End])
		vd.EndOffset = lineEndAfter(raw, tokens[semiIdx].End)
		vs.Decls = append(vs.Decls, vd)
		vs.EndOffset = vd.EndOffset

		i = nextCodeLex(tokens, semiIdx+1)
	}

	return vs, i
}

// scanVarDeclSemiLex finds the terminating ';' of a VAR declaration using
// Lex tokens.
func scanVarDeclSemiLex(raw string, tokens []Token, startIdx int) int {
	// Check if this is a TextConst declaration (could have multi-line wrapped string).
	firstType := nextCodeLex(tokens, startIdx)
	if firstType != -1 && tokens[firstType].IsWord("TextConst") {
		// Scan raw bytes from after TextConst tracking single-quoted strings across newlines!
		pos := tokens[firstType].End
		inStr := false
		for pos < len(raw) {
			ch := raw[pos]
			if ch == '\'' {
				if inStr {
					if pos+1 < len(raw) && raw[pos+1] == '\'' {
						pos += 2
						continue
					}
					inStr = false
				} else {
					inStr = true
				}
				pos++
				continue
			}
			if !inStr && ch == ';' {
				// Find the token starting at pos.
				for k := firstType + 1; k < len(tokens); k++ {
					if tokens[k].Start == pos && tokens[k].Kind == TokSemi {
						return k
					}
					if tokens[k].Start > pos {
						break
					}
				}
				break
			}
			pos++
		}
	}

	pDepth := 0
	bDepth := 0
	for k := startIdx; k < len(tokens); k++ {
		switch tokens[k].Kind {
		case TokLParen:
			pDepth++
		case TokRParen:
			if pDepth > 0 {
				pDepth--
			}
		case TokLBracket:
			bDepth++
		case TokRBracket:
			if bDepth > 0 {
				bDepth--
			}
		case TokSemi:
			if pDepth == 0 && bDepth == 0 {
				return k
			}
		}
	}
	return -1
}

func populateVarTypeLex(vd *VarDecl, typeText string) {
	vd.TypeText = typeText
	tTokens := Lex(typeText)
	var words []string
	for _, t := range tTokens {
		if t.IsTrivia() {
			continue
		}
		if t.Kind == TokIdent {
			upper := strings.ToUpper(t.Text)
			switch upper {
			case "TEMPORARY":
				vd.IsTemporary = true
			case "WITHEVENTS":
				vd.IsWithEvents = true
			case "INDATASET":
				vd.IsInDataSet = true
			case "TEXTCONST":
				vd.IsTextConst = true
			}
			words = append(words, t.Text)
		} else if t.Kind == TokNumber {
			words = append(words, t.Text)
		}
	}

	// Determine BaseType and optional SubtypeID (e.g. "TEMPORARY Record 32", "ARRAY [10] OF Codeunit 80").
	idx := 0
	// Skip ARRAY ... OF
	for idx < len(words) {
		if strings.EqualFold(words[idx], "ARRAY") {
			for idx < len(words) && !strings.EqualFold(words[idx], "OF") {
				idx++
			}
			if idx < len(words) && strings.EqualFold(words[idx], "OF") {
				idx++
			}
			continue
		}
		if strings.EqualFold(words[idx], "TEMPORARY") {
			idx++
			continue
		}
		break
	}
	if idx < len(words) {
		vd.BaseType = words[idx]
		if idx+1 < len(words) {
			if id, err := strconv.Atoi(words[idx+1]); err == nil {
				vd.SubtypeID = id
			}
		}
	}
}

func findMatchingParenTokens(tokens []Token, lpIdx int) int {
	depth := 0
	for i := lpIdx; i < len(tokens); i++ {
		if tokens[i].Kind == TokLParen {
			depth++
		} else if tokens[i].Kind == TokRParen {
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

func findSemiBeforeTokens(tokens []Token, startIdx, endIdx int) int {
	pDepth := 0
	bDepth := 0
	for i := startIdx; i < endIdx; i++ {
		switch tokens[i].Kind {
		case TokLParen:
			pDepth++
		case TokRParen:
			if pDepth > 0 {
				pDepth--
			}
		case TokLBracket:
			bDepth++
		case TokRBracket:
			if bDepth > 0 {
				bDepth--
			}
		case TokSemi:
			if pDepth == 0 && bDepth == 0 {
				return i
			}
		}
	}
	return -1
}

func scanUntilSemiTokens(tokens []Token, startIdx int) int {
	for i := startIdx; i < len(tokens); i++ {
		if tokens[i].Kind == TokSemi {
			return i
		}
	}
	return len(tokens) - 1
}

func BenchmarkParseCodeSectionLarge(b *testing.B) {
	var sb strings.Builder
	sb.WriteString("    VAR\r\n")
	sb.WriteString("      UsedGlobal@1001 : Integer;\r\n")
	sb.WriteString("\r\n")
	for proc := 1; proc <= 400; proc++ {
		fmt.Fprintf(&sb, "    procedure Process%d@%d(ItemNo%d@1000 : Code[20];PostingDate%d@1001 : Date;UnusedParam%d@1002 : Boolean) Result : Decimal;\r\n", proc, proc, proc, proc, proc)
		sb.WriteString("    var\r\n")
		fmt.Fprintf(&sb, "      ItemLedgEntry%d@1003 : Record 32;\r\n", proc)
		fmt.Fprintf(&sb, "      UnusedLocal%d@1004 : Integer;\r\n", proc)
		fmt.Fprintf(&sb, "      ConfirmMsg%d@1005 : TextConst 'ENU=Proceed with %%1 for item %d?;RUS=Продолжить ли операцию %%1 для позиции %d?';\r\n", proc, proc, proc)
		fmt.Fprintf(&sb, "      TotalQty%d@1006 : Decimal;\r\n", proc)
		sb.WriteString("    begin\r\n")
		sb.WriteString("      usedglobal:=1;;\r\n")
		sb.WriteString("\r\n")
		sb.WriteString("\r\n")
		fmt.Fprintf(&sb, "      if (itemno%d='') then\r\n", proc)
		sb.WriteString("        exit();\r\n")
		sb.WriteString("\r\n")
		fmt.Fprintf(&sb, "      with itemledgentry%d do begin\r\n", proc)
		fmt.Fprintf(&sb, "        setrange(\"Item No.\",itemno%d);\r\n", proc)
		fmt.Fprintf(&sb, "        setrange(\"Posting Date\",postingdate%d);\r\n", proc)
		sb.WriteString("        if findset then\r\n")
		sb.WriteString("        begin\r\n")
		sb.WriteString("            repeat\r\n")
		fmt.Fprintf(&sb, "              totalqty%d:=totalqty%d+Quantity;\r\n", proc, proc)
		sb.WriteString("            until next=0;\r\n")
		sb.WriteString("        end;\r\n")
		sb.WriteString("      end;\r\n")
		sb.WriteString("\r\n")
		fmt.Fprintf(&sb, "      if ((totalqty%d>0) and\r\n", proc)
		sb.WriteString("         (usedglobal>0)) then begin\r\n")
		fmt.Fprintf(&sb, "        if confirm(confirmmsg%d,false,companyname) then\r\n", proc)
		fmt.Fprintf(&sb, "          result:=(totalqty%d);\r\n", proc)
		sb.WriteString("      end;\r\n")
		sb.WriteString("    end;\r\n")
		sb.WriteString("\r\n")
	}
	sb.WriteString("    BEGIN\r\n")
	sb.WriteString("    {\r\n")
	sb.WriteString("      Documentation must never be modified by rules:\r\n")
	sb.WriteString("      if a=b then begin end;\r\n")
	sb.WriteString("    }\r\n")
	sb.WriteString("    END.\r\n")
	raw := sb.String()

	b.ReportAllocs()
	b.SetBytes(int64(len(raw)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		cs := ParseCodeSection(raw)
		if len(cs.Procedures) != 400 {
			b.Fatalf("expected 400 procedures, got %d", len(cs.Procedures))
		}
	}
}
