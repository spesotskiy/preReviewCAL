package cal

import (
	"fmt"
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
				return tokens[i].End, true
			}
		}
	}
	return 0, false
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
