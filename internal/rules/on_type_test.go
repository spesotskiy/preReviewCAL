package rules

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/config"
	"prereviewcal/internal/objectfile"
)

func onTypeConfig() *config.Config {
	cfg := config.Default()
	for _, code := range []string{
		config.RuleKeywordCasing,
		config.RuleIdentifierCasing,
		config.RuleSpacing,
		config.RuleIndentation,
		config.RuleBlankLinesAndSemicols,
	} {
		cfg.SetRuleEnabled(code, true)
	}
	return cfg
}

func onTypeWorkspace(t *testing.T, cfg *config.Config) *objectfile.WorkspaceIndex {
	t.Helper()
	return objectfile.NewWorkspaceIndex(filepath.Join(repoRoot(t), "testdata", "symbols"), cfg.FileNaming)
}

func normalizeOnTypeEOL(s, eol string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.ReplaceAll(s, "\n", eol)
}

const onTypeObjectPrefix = `OBJECT Codeunit 50001 OnType Test
{
  OBJECT-PROPERTIES
  {
    Date=21.11.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
`

func onTypeFullObject(bodyWithMarker, eol string) string {
	return normalizeOnTypeEOL(onTypeObjectPrefix+bodyWithMarker+"  }\n}\n", eol)
}

const onTypeDefaultLocals = `      ItemNo@1000 : Code[20];
      Cust@1001 : Record 18;
      Rec@1002 : Record 32;
      Status@1003 : Integer;
      A@1004 : Integer;
      B@1005 : Integer;
      C@1006 : Integer;
      X@1007 : Integer;
      Y@1008 : Integer;
      Next@1009 : Integer;
`

func onTypeDefaultProc(lines ...string) string {
	var b strings.Builder
	b.WriteString("    PROCEDURE MyProc@1001();\n")
	b.WriteString("    BEGIN\n")
	b.WriteString("    END;\n\n")
	b.WriteString("    PROCEDURE TestProc@1000();\n")
	b.WriteString("    VAR\n")
	b.WriteString(onTypeDefaultLocals)
	b.WriteString("    BEGIN\n")
	for _, l := range lines {
		b.WriteString(l)
		b.WriteString("\n")
	}
	b.WriteString("    END;\n")
	return b.String()
}

func insertOnTypeMarker(s, insert string) string {
	idx := strings.Index(s, "|")
	if idx < 0 {
		panic("marker missing")
	}
	return s[:idx] + insert + s[idx+1:]
}

func adjustOnTypeCursor(offset int, edits []TextEdit) int {
	cur := offset
	shift := 0
	for _, ed := range edits {
		if ed.Start <= offset && offset <= ed.End {
			cur = ed.Start + shift + len(ed.NewText)
		} else if ed.End < offset {
			shift += len(ed.NewText) - (ed.End - ed.Start)
			cur = offset + shift
		}
	}
	return cur
}

func validateOnTypeEdits(t *testing.T, raw string, edits []TextEdit) {
	t.Helper()
	prevEnd := 0
	for i, ed := range edits {
		if ed.Start < 0 || ed.End < ed.Start || ed.End > len(raw) {
			t.Fatalf("edit %d has invalid range [%d,%d) for len %d", i, ed.Start, ed.End, len(raw))
		}
		if i > 0 && ed.Start < prevEnd {
			t.Fatalf("edits overlap/unsorted: edit %d starts %d before previous end %d", i, ed.Start, prevEnd)
		}
		if ed.NewText == raw[ed.Start:ed.End] {
			t.Fatalf("edit %d is a no-op for range [%d,%d)", i, ed.Start, ed.End)
		}
		prevEnd = ed.End
	}
}

func runOnTypeBodyCase(t *testing.T, cfg *config.Config, ws *objectfile.WorkspaceIndex, eol, bodyWithMarker, ch, wantBody string) []TextEdit {
	t.Helper()
	fullWithMarker := onTypeFullObject(bodyWithMarker, eol)
	markerIdx := strings.Index(fullWithMarker, "|")
	if markerIdx < 0 {
		t.Fatal("marker missing")
	}
	insert := ch
	if ch == "\n" {
		insert = eol
	}
	raw := fullWithMarker[:markerIdx] + insert + fullWithMarker[markerIdx+1:]
	want := onTypeFullObject(wantBody, eol)
	obj, err := objectfile.Parse([]byte(raw))
	if err != nil {
		t.Fatalf("Parse raw: %v", err)
	}
	offset := markerIdx + len(insert)
	edits := FormatOnType(obj, offset, ch, cfg, ws)
	validateOnTypeEdits(t, raw, edits)
	out := string(ApplyTextEditsBytes([]byte(raw), edits))
	if out != want {
		t.Fatalf("FormatOnType output mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", out, want)
	}
	if len(edits) > 0 {
		newOffset := adjustOnTypeCursor(offset, edits)
		obj2, err := objectfile.Parse([]byte(out))
		if err != nil {
			t.Fatalf("Parse output: %v", err)
		}
		edits2 := FormatOnType(obj2, newOffset, ch, cfg, ws)
		if len(edits2) != 0 {
			t.Fatalf("not idempotent: second call returned %+v (offset %d)", edits2, newOffset)
		}
		out2 := string(ApplyTextEditsBytes([]byte(out), edits2))
		if out2 != out {
			t.Fatalf("second call changed output")
		}
	}
	return edits
}

func TestFormatOnTypeTokenKeywordsAndBuiltins(t *testing.T) {
	cfg := onTypeConfig()
	ws := onTypeWorkspace(t, cfg)
	cases := []struct {
		name string
		line string
		ch   string
		want string
	}{
		{"if space", "      if|", " ", "      IF "},
		{"if lparen", "      if|", "(", "      IF("},
		{"while lparen", "      while|", "(", "      WHILE("},
		{"not lparen", "      not|", "(", "      NOT("},
		{"exit lparen", "      exit|", "(", "      EXIT("},
		{"true comma", "      x := true|", ",", "      x := TRUE,"},
		{"false rparen", "      x := false|", ")", "      x := FALSE)"},
		{"else colon", "      if x then else|", ":", "      if x then ELSE:"},
		{"message lparen", "      message|", "(", "      MESSAGE("},
		{"strsubstno lparen", "      strsubstno|", "(", "      STRSUBSTNO("},
		{"today space", "      x := today|", " ", "      x := TODAY "},
		{"workdate rparen", "      x := workdate|", ")", "      x := WORKDATE)"},
		{"Rec.setrange lparen", "      Rec.setrange|", "(", "      Rec.SETRANGE("},
		{"Cust.findfirst lparen", "      Cust.findfirst|", "(", "      Cust.FINDFIRST("},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := onTypeDefaultProc(tc.line)
			wantBody := onTypeDefaultProc(tc.want)
			fullMarker := onTypeFullObject(body, "\n")
			markerIdx := strings.Index(fullMarker, "|")
			edits := runOnTypeBodyCase(t, cfg, ws, "\n", body, tc.ch, wantBody)
			if len(edits) != 1 {
				t.Fatalf("got %d edits, want 1: %+v", len(edits), edits)
			}
			if edits[0].End != markerIdx {
				t.Fatalf("edit end = %d, want trigger start %d (only the preceding token must be replaced)", edits[0].End, markerIdx)
			}
		})
	}
}

func TestFormatOnTypeTokenHeaderAndVar(t *testing.T) {
	cfg := onTypeConfig()
	ws := onTypeWorkspace(t, cfg)
	cases := []struct {
		name string
		body string
		ch   string
		want string
	}{
		{
			name: "header local",
			body: "    local|PROCEDURE Foo@1000();\n    BEGIN\n    END;\n",
			ch:   " ",
			want: "    LOCAL PROCEDURE Foo@1000();\n    BEGIN\n    END;\n",
		},
		{
			name: "header procedure",
			body: "    local procedure|Foo@1000();\n    BEGIN\n    END;\n",
			ch:   " ",
			want: "    local PROCEDURE Foo@1000();\n    BEGIN\n    END;\n",
		},
		{
			name: "header procedure name protected",
			body: "    PROCEDURE local|@1000();\n    BEGIN\n    END;\n",
			ch:   " ",
			want: "    PROCEDURE local @1000();\n    BEGIN\n    END;\n",
		},
		{
			name: "header parameter name protected",
			body: "    PROCEDURE Foo@1000(local|: Integer);\n    BEGIN\n    END;\n",
			ch:   " ",
			want: "    PROCEDURE Foo@1000(local : Integer);\n    BEGIN\n    END;\n",
		},
		{
			name: "header array type",
			body: "    PROCEDURE Foo@1000(x : array|of Integer);\n    BEGIN\n    END;\n",
			ch:   " ",
			want: "    PROCEDURE Foo@1000(x : ARRAY of Integer);\n    BEGIN\n    END;\n",
		},
		{
			name: "header temporary",
			body: "    PROCEDURE Foo@1000(x : temporary|);\n    BEGIN\n    END;\n",
			ch:   " ",
			want: "    PROCEDURE Foo@1000(x : TEMPORARY );\n    BEGIN\n    END;\n",
		},
		{
			name: "var header standalone",
			body: "    var|\n      x : Integer;\n",
			ch:   " ",
			want: "    VAR \n      x : Integer;\n",
		},
		{
			name: "var decl array after colon",
			body: "    VAR\n      MyArr : array|of Integer;\n",
			ch:   " ",
			want: "    VAR\n      MyArr : ARRAY of Integer;\n",
		},
		{
			name: "var name before colon untouched",
			body: "    VAR\n      Code|: Integer;\n",
			ch:   " ",
			want: "    VAR\n      Code : Integer;\n",
		},
		{
			name: "var record is not a DeclKeyword",
			body: "    VAR\n      CustomerL : record|32;\n",
			ch:   " ",
			want: "    VAR\n      CustomerL : record 32;\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wantEdits := 1
			if strings.Contains(tc.name, "name protected") || strings.Contains(tc.name, "untouched") || strings.Contains(tc.name, "not a DeclKeyword") {
				wantEdits = 0
			}
			edits := runOnTypeBodyCase(t, cfg, ws, "\n", tc.body, tc.ch, tc.want)
			if len(edits) != wantEdits {
				t.Fatalf("got %d edits, want %d: %+v", len(edits), wantEdits, edits)
			}
		})
	}
}

func TestFormatOnTypeTokenIdentifiers(t *testing.T) {
	cfg := onTypeConfig()
	ws := onTypeWorkspace(t, cfg)
	cases := []struct {
		name string
		line string
		ch   string
		want string
	}{
		{"cust dot", "      cust|", ".", "      Cust."},
		{"itemno space", "      x := itemno|", " ", "      x := ItemNo "},
		{"myproc lparen", "      myproc|", "(", "      MyProc("},
		{"arg comma", "      Foo(itemno|", ",", "      Foo(ItemNo,"},
		{"arg rparen", "      Foo(itemno|", ")", "      Foo(ItemNo)"},
		{"itemno colon", "      itemno|", ":", "      ItemNo:"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := onTypeDefaultProc(tc.line)
			wantBody := onTypeDefaultProc(tc.want)
			markerIdx := strings.Index(onTypeFullObject(body, "\n"), "|")
			edits := runOnTypeBodyCase(t, cfg, ws, "\n", body, tc.ch, wantBody)
			if len(edits) != 1 {
				t.Fatalf("got %d edits, want 1: %+v", len(edits), edits)
			}
			if edits[0].End != markerIdx {
				t.Fatalf("edit end = %d, want trigger start %d", edits[0].End, markerIdx)
			}
		})
	}
}

func TestFormatOnTypeFirstTokenColumnZero(t *testing.T) {
	cfg := onTypeConfig()
	ws := onTypeWorkspace(t, cfg)
	nested := func(line string) string {
		return onTypeDefaultProc("      IF X THEN BEGIN", "        X := 1;", line, "      END;")
	}
	cases := []struct {
		name      string
		line      string
		ch        string
		wantLine  string
		wantEdits int
	}{
		{"if space", "if|", " ", "        IF ", 1},
		{"if lparen", "if|", "(", "        IF(", 1},
		{"while lparen", "while|", "(", "        WHILE(", 1},
		{"for space", "for|", " ", "        FOR ", 1},
		{"repeat space", "repeat|", " ", "        REPEAT ", 1},
		{"IF already uppercase inserts indent only", "IF|", " ", "        IF ", 1},
		{"message lparen", "message|", "(", "        MESSAGE(", 1},
		{"cust dot combines casing and indent", "cust|", ".", "        Cust.", 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := nested(tc.line)
			wantBody := nested(tc.wantLine)
			edits := runOnTypeBodyCase(t, cfg, ws, "\n", body, tc.ch, wantBody)
			if len(edits) != tc.wantEdits {
				t.Fatalf("got %d edits, want %d: %+v", len(edits), tc.wantEdits, edits)
			}
		})
	}

	t.Run("IF already uppercase is a pure insertion", func(t *testing.T) {
		edits := runOnTypeBodyCase(t, cfg, ws, "\n", nested("IF|"), " ", nested("        IF "))
		if len(edits) != 1 || edits[0].Start != edits[0].End || edits[0].NewText != "        " {
			t.Fatalf("want one insertion of 8 spaces, got %+v", edits)
		}
	})

	t.Run("else aligns under if", func(t *testing.T) {
		body := onTypeDefaultProc("      IF X THEN", "        X := 1;", "else|")
		want := onTypeDefaultProc("      IF X THEN", "        X := 1;", "      ELSE ")
		if edits := runOnTypeBodyCase(t, cfg, ws, "\n", body, " ", want); len(edits) != 1 {
			t.Fatalf("got %d edits, want 1: %+v", len(edits), edits)
		}
	})

	t.Run("begin indented as single statement of if", func(t *testing.T) {
		body := onTypeDefaultProc("      IF X THEN", "begin|")
		want := onTypeDefaultProc("      IF X THEN", "        BEGIN ")
		if edits := runOnTypeBodyCase(t, cfg, ws, "\n", body, " ", want); len(edits) != 1 {
			t.Fatalf("got %d edits, want 1: %+v", len(edits), edits)
		}
	})

	t.Run("var header at column zero", func(t *testing.T) {
		body := "var|\n      x : Integer;\n"
		want := "    VAR \n      x : Integer;\n"
		if edits := runOnTypeBodyCase(t, cfg, ws, "\n", body, " ", want); len(edits) != 1 {
			t.Fatalf("got %d edits, want 1: %+v", len(edits), edits)
		}
	})

	t.Run("var indent without keyword casing is a pure insertion", func(t *testing.T) {
		noCasing := onTypeConfig()
		noCasing.SetRuleEnabled(config.RuleKeywordCasing, false)
		edits := runOnTypeBodyCase(t, noCasing, ws, "\n", "var|\n      x : Integer;\n", " ", "    var \n      x : Integer;\n")
		if len(edits) != 1 || edits[0].Start != edits[0].End || edits[0].NewText != "    " {
			t.Fatalf("want one insertion of 4 spaces, got %+v", edits)
		}
	})

	t.Run("CAL030 disabled keeps column zero", func(t *testing.T) {
		noIndent := onTypeConfig()
		noIndent.SetRuleEnabled(config.RuleIndentation, false)
		edits := runOnTypeBodyCase(t, noIndent, ws, "\n", nested("if|"), " ", nested("IF "))
		if len(edits) != 1 || edits[0].NewText != "IF" {
			t.Fatalf("want casing-only edit, got %+v", edits)
		}
	})

	t.Run("first trigger line without VAR keeps no indent", func(t *testing.T) {
		tpl := `OBJECT Codeunit 50001 OnType Trigger
{
  OBJECT-PROPERTIES
  {
    Date=21.11.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
    OnRun=BEGIN if|
    END;
  }
  CODE
  {
  }
}
`
		markerIdx := strings.Index(tpl, "|")
		raw := tpl[:markerIdx] + " " + tpl[markerIdx+1:]
		want := strings.Replace(tpl, "OnRun=BEGIN if|", "OnRun=BEGIN IF ", 1)
		obj, err := objectfile.Parse([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		edits := FormatOnType(obj, markerIdx+1, " ", cfg, ws)
		validateOnTypeEdits(t, raw, edits)
		if len(edits) != 1 {
			t.Fatalf("got %d edits, want 1: %+v", len(edits), edits)
		}
		if out := string(ApplyTextEditsBytes([]byte(raw), edits)); out != want {
			t.Fatalf("output mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", out, want)
		}
	})

	negatives := []struct {
		name      string
		body      string
		ch        string
		want      string
		wantEdits int
	}{
		{"leading spaces keep current indent", nested("  if|"), " ", nested("  IF "), 1},
		{"second token on line is not indented", nested("X := 1; if|"), " ", nested("X := 1; IF "), 1},
		{"line comment at column zero", nested("// if|"), " ", nested("// if "), 0},
		{"block comment at column zero", nested("{ if| }"), " ", nested("{ if  }"), 0},
	}
	for _, tc := range negatives {
		t.Run(tc.name, func(t *testing.T) {
			edits := runOnTypeBodyCase(t, cfg, ws, "\n", tc.body, tc.ch, tc.want)
			if len(edits) != tc.wantEdits {
				t.Fatalf("got %d edits, want %d: %+v", len(edits), tc.wantEdits, edits)
			}
		})
	}
}

func TestFormatOnTypeSemicolonBody(t *testing.T) {
	cfg := onTypeConfig()
	ws := onTypeWorkspace(t, cfg)
	cases := []struct {
		name string
		body string
		want string
	}{
		{
			name: "assignment formatting",
			body: onTypeDefaultProc("      a:=b+c|"),
			want: onTypeDefaultProc("      A := B + C;"),
		},
		{
			name: "if then assignment",
			body: onTypeDefaultProc("      if(x) then y:=1|"),
			want: onTypeDefaultProc("      IF (X) THEN Y := 1;"),
		},
		{
			name: "call args spacing and casing",
			body: onTypeDefaultProc("      Foo(a,b)|"),
			want: onTypeDefaultProc("      Foo(A, B);"),
		},
		{
			name: "duplicate semicolon collapse preserves blank lines",
			body: onTypeDefaultProc("", "", "      x:=1;|", "", ""),
			want: onTypeDefaultProc("", "", "      X := 1;", "", ""),
		},
		{
			name: "end aligned under begin",
			body: `    PROCEDURE TestProc@1000();
    VAR
      X@1000 : Integer;
    BEGIN
      IF X THEN BEGIN
        X := 1;
          end|
    END;
`,
			want: `    PROCEDURE TestProc@1000();
    VAR
      X@1000 : Integer;
    BEGIN
      IF X THEN BEGIN
        X := 1;
      END;
    END;
`,
		},
		{
			name: "until aligned under repeat",
			body: `    PROCEDURE TestProc@1000();
    VAR
      NEXT@1000 : Integer;
    BEGIN
      REPEAT
        Next := 1;
      until next=0|
    END;
`,
			want: `    PROCEDURE TestProc@1000();
    VAR
      NEXT@1000 : Integer;
    BEGIN
      REPEAT
        Next := 1;
      UNTIL NEXT = 0;
    END;
`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			edits := runOnTypeBodyCase(t, cfg, ws, "\n", tc.body, ";", tc.want)
			if len(edits) != 1 {
				t.Fatalf("got %d edits, want 1: %+v", len(edits), edits)
			}
			markerIdx := strings.Index(onTypeFullObject(tc.body, "\n"), "|")
			lineStartIdx := strings.LastIndex(onTypeFullObject(tc.body, "\n")[:markerIdx], "\n") + 1
			lineEndIdx := lineStartIdx + strings.Index(onTypeFullObject(tc.body, "\n")[lineStartIdx:], "\n")
			if edits[0].Start < lineStartIdx || edits[0].End > lineEndIdx {
				t.Fatalf("edit [%d,%d) escapes trigger line [%d,%d)", edits[0].Start, edits[0].End, lineStartIdx, lineEndIdx)
			}
		})
	}
}

func TestFormatOnTypeSemicolonVar(t *testing.T) {
	cfg := onTypeConfig()
	ws := onTypeWorkspace(t, cfg)
	body := "    VAR\n      MyArr : array of Integer|\n"
	want := "    VAR\n      MyArr : ARRAY OF Integer;\n"
	edits := runOnTypeBodyCase(t, cfg, ws, "\n", body, ";", want)
	if len(edits) != 1 {
		t.Fatalf("got %d edits, want 1: %+v", len(edits), edits)
	}
	markerIdx := strings.Index(onTypeFullObject(body, "\n"), "|")
	lineStartIdx := strings.LastIndex(onTypeFullObject(body, "\n")[:markerIdx], "\n") + 1
	lineEndIdx := lineStartIdx + strings.Index(onTypeFullObject(body, "\n")[lineStartIdx:], "\n")
	if edits[0].Start < lineStartIdx || edits[0].End > lineEndIdx {
		t.Fatalf("edit [%d,%d) escapes VAR line [%d,%d)", edits[0].Start, edits[0].End, lineStartIdx, lineEndIdx)
	}
}

func TestFormatOnTypeNewlineBody(t *testing.T) {
	cfg := onTypeConfig()
	ws := onTypeWorkspace(t, cfg)
	cases := []struct {
		name string
		body string
		want string
	}{
		{
			name: "if then",
			body: `    PROCEDURE TestProc@1000();
    VAR
      X@1000 : Integer;
    BEGIN
      if x then|
    END;
`,
			want: `    PROCEDURE TestProc@1000();
    VAR
      X@1000 : Integer;
    BEGIN
      IF X THEN
        
    END;
`,
		},
		{
			name: "if then begin",
			body: `    PROCEDURE TestProc@1000();
    VAR
      X@1000 : Integer;
    BEGIN
      if x then begin|
    END;
`,
			want: `    PROCEDURE TestProc@1000();
    VAR
      X@1000 : Integer;
    BEGIN
      IF X THEN BEGIN
        
    END;
`,
		},
		{
			name: "after single statement returns to if indent",
			body: `    PROCEDURE TestProc@1000();
    VAR
      X@1000 : Integer;
    BEGIN
      IF X THEN
        x:=1;|
    END;
`,
			want: `    PROCEDURE TestProc@1000();
    VAR
      X@1000 : Integer;
    BEGIN
      IF X THEN
        X := 1;
      
    END;
`,
		},
		{
			name: "else aligns under if",
			body: `    PROCEDURE TestProc@1000();
    VAR
      X@1000 : Integer;
    BEGIN
      IF X THEN
        X := 1;
        else|
    END;
`,
			want: `    PROCEDURE TestProc@1000();
    VAR
      X@1000 : Integer;
    BEGIN
      IF X THEN
        X := 1;
      ELSE
        
    END;
`,
		},
		{
			name: "enter mid line",
			body: `    PROCEDURE TestProc@1000();
    VAR
      A@1000 : Integer;
      B@1001 : Integer;
    BEGIN
      a:=1;|  b:=2;
    END;
`,
			want: `    PROCEDURE TestProc@1000();
    VAR
      A@1000 : Integer;
      B@1001 : Integer;
    BEGIN
      A := 1;
      b:=2;
    END;
`,
		},
		{
			name: "if then with trailing line comment",
			body: `    PROCEDURE TestProc@1000();
    VAR
      X@1000 : Boolean;
    BEGIN
      if x then // check|
    END;
`,
			want: `    PROCEDURE TestProc@1000();
    VAR
      X@1000 : Boolean;
    BEGIN
      IF X THEN // check
        
    END;
`,
		},
	}
	for _, eol := range []string{"\n", "\r\n"} {
		for _, tc := range cases {
			t.Run("eol="+map[string]string{"\n": "LF", "\r\n": "CRLF"}[eol]+"/"+tc.name, func(t *testing.T) {
				edits := runOnTypeBodyCase(t, cfg, ws, eol, tc.body, "\n", tc.want)
				if len(edits) != 2 {
					t.Fatalf("got %d edits, want 2: %+v", len(edits), edits)
				}
			})
		}
	}
}

func TestFormatOnTypeNewlineVar(t *testing.T) {
	cfg := onTypeConfig()
	ws := onTypeWorkspace(t, cfg)
	cases := []struct {
		name      string
		body      string
		want      string
		wantEdits int
	}{
		{
			name: "var header",
			body: `    PROCEDURE TestProc@1000();
    var|
    begin
    end;
`,
			want: `    PROCEDURE TestProc@1000();
    VAR
      
    begin
    end;
`,
		},
		{
			name: "var declaration",
			body: `    PROCEDURE TestProc@1000();
    VAR
      MyArr : array of Integer;|
    begin
    end;
`,
			want: `    PROCEDURE TestProc@1000();
    VAR
      MyArr : ARRAY OF Integer;
      
    begin
    end;
`,
			wantEdits: 2,
		},
		{
			name: "textconst plus continuation",
			body: `    PROCEDURE TestProc@1000();
    VAR
      MyText@1000 : TextConst 'ENU=Hello ' +|
        'RUS=Привет';
    BEGIN
    END;
`,
			want: `    PROCEDURE TestProc@1000();
    VAR
      MyText@1000 : TextConst 'ENU=Hello ' +
        
        'RUS=Привет';
    BEGIN
    END;
`,
			wantEdits: 1,
		},
		{
			name: "textconst quote continuation",
			body: `    PROCEDURE TestProc@1000();
    VAR
      MyText@1000 : TextConst 'ENU=Hello '|
        'RUS=Привет';
    BEGIN
    END;
`,
			want: `    PROCEDURE TestProc@1000();
    VAR
      MyText@1000 : TextConst 'ENU=Hello '
        
        'RUS=Привет';
    BEGIN
    END;
`,
			wantEdits: 1,
		},
	}
	// var header changes both VAR and the empty curLine.
	cases[0].wantEdits = 2
	for _, eol := range []string{"\n", "\r\n"} {
		for _, tc := range cases {
			t.Run("eol="+map[string]string{"\n": "LF", "\r\n": "CRLF"}[eol]+"/"+tc.name, func(t *testing.T) {
				edits := runOnTypeBodyCase(t, cfg, ws, eol, tc.body, "\n", tc.want)
				if len(edits) != tc.wantEdits {
					t.Fatalf("got %d edits, want %d: %+v", len(edits), tc.wantEdits, edits)
				}
			})
		}
	}
}

// runOnTypeProcNewline types Enter at the | marker of a CODE section. The text
// already holds the line break, so the cursor sits right after it. It returns
// the raw text and the edits, and requires the exact resulting object.
func runOnTypeProcNewline(t *testing.T, cfg *config.Config, ws *objectfile.WorkspaceIndex, eol, bodyWithMarker, wantBody string) (string, []TextEdit) {
	t.Helper()
	fullWithMarker := onTypeFullObject(bodyWithMarker, eol)
	markerIdx := strings.Index(fullWithMarker, "|")
	if markerIdx < 0 {
		t.Fatal("marker missing")
	}
	raw := fullWithMarker[:markerIdx] + fullWithMarker[markerIdx+1:]
	obj, err := objectfile.Parse([]byte(raw))
	if err != nil {
		t.Fatalf("Parse raw: %v", err)
	}
	edits := FormatOnType(obj, markerIdx, "\n", cfg, ws)
	validateOnTypeEdits(t, raw, edits)
	out := string(ApplyTextEditsBytes([]byte(raw), edits))
	if want := onTypeFullObject(wantBody, eol); out != want {
		t.Fatalf("FormatOnType output mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", out, want)
	}
	return raw, edits
}

func TestFormatOnTypeNewlineInsertsProcVar(t *testing.T) {
	cfg := onTypeConfig()
	ws := onTypeWorkspace(t, cfg)
	const varBody = "    PROCEDURE X@1();\n    VAR\n      \n    BEGIN\n    END;\n"
	cases := []struct {
		name     string
		body     string
		wantBody string
		wantOld  string
		wantNew  string
	}{
		{
			name:     "header enter with auto indent",
			body:     "    PROCEDURE X@1();\n    |\n    BEGIN\n    END;\n",
			wantBody: varBody,
			wantOld:  "    ",
			wantNew:  "    VAR\n      ",
		},
		{
			name:     "header enter without auto indent",
			body:     "    PROCEDURE X@1();\n|\n    BEGIN\n    END;\n",
			wantBody: varBody,
			wantOld:  "",
			wantNew:  "    VAR\n      ",
		},
		{
			name:     "begin line enter before keyword",
			body:     "    PROCEDURE X@1();\n    \n    |BEGIN\n    END;\n",
			wantBody: varBody,
			wantOld:  "    ",
			wantNew:  "    VAR\n      ",
		},
		{
			name:     "begin line at column zero",
			body:     "    PROCEDURE X@1();\n    \n|BEGIN\n    END;\n",
			wantBody: "    PROCEDURE X@1();\n    VAR\n      \nBEGIN\n    END;\n",
			wantOld:  "    ",
			wantNew:  "    VAR\n      ",
		},
		{
			name:     "local procedure with attribute parameters return value and header comment",
			body:     "    [TryFunction]\n    LOCAL PROCEDURE X@1(Amount@1000 : Decimal;\n      Name@1001 : Text[50]) Result : Boolean; // header comment\n    |\n    BEGIN\n    END;\n",
			wantBody: "    [TryFunction]\n    LOCAL PROCEDURE X@1(Amount@1000 : Decimal;\n      Name@1001 : Text[50]) Result : Boolean; // header comment\n    VAR\n      \n    BEGIN\n    END;\n",
			wantOld:  "    ",
			wantNew:  "    VAR\n      ",
		},
		{
			name:     "event subscriber attribute",
			body:     "    [EventSubscriber(Codeunit,80,OnAfterPostSalesDoc)]\n    LOCAL PROCEDURE OnPost@1(Post@1000 : Boolean);\n|\n    BEGIN\n    END;\n",
			wantBody: "    [EventSubscriber(Codeunit,80,OnAfterPostSalesDoc)]\n    LOCAL PROCEDURE OnPost@1(Post@1000 : Boolean);\n    VAR\n      \n    BEGIN\n    END;\n",
			wantOld:  "",
			wantNew:  "    VAR\n      ",
		},
		{
			name:     "integration attribute with var parameter",
			body:     "    [Integration]\n    PROCEDURE OnBefore@1(VAR Item@1000 : Record 27);\n    |\n    BEGIN\n    END;\n",
			wantBody: "    [Integration]\n    PROCEDURE OnBefore@1(VAR Item@1000 : Record 27);\n    VAR\n      \n    BEGIN\n    END;\n",
			wantOld:  "    ",
			wantNew:  "    VAR\n      ",
		},
		{
			name:     "event keyword",
			body:     "    EVENT Publisher@3::OnSomething@4(VAR Item@1005 : Record 27);\n|\n    BEGIN\n    END;\n",
			wantBody: "    EVENT Publisher@3::OnSomething@4(VAR Item@1005 : Record 27);\n    VAR\n      \n    BEGIN\n    END;\n",
			wantOld:  "",
			wantNew:  "    VAR\n      ",
		},
	}
	for _, eol := range []string{"\n", "\r\n"} {
		for _, tc := range cases {
			t.Run("eol="+map[string]string{"\n": "LF", "\r\n": "CRLF"}[eol]+"/"+tc.name, func(t *testing.T) {
				raw, edits := runOnTypeProcNewline(t, cfg, ws, eol, tc.body, tc.wantBody)
				if len(edits) != 1 {
					t.Fatalf("got %d edits, want 1: %+v", len(edits), edits)
				}
				if got := raw[edits[0].Start:edits[0].End]; got != normalizeOnTypeEOL(tc.wantOld, eol) {
					t.Fatalf("replaced text = %q, want %q", got, normalizeOnTypeEOL(tc.wantOld, eol))
				}
				if want := normalizeOnTypeEOL(tc.wantNew, eol); edits[0].NewText != want {
					t.Fatalf("NewText = %q, want %q", edits[0].NewText, want)
				}
			})
		}
	}
}

func TestFormatOnTypeProcVarIndentConfig(t *testing.T) {
	ws := onTypeWorkspace(t, onTypeConfig())
	body := "    PROCEDURE X@1();\n    |\n    BEGIN\n    END;\n"
	t.Run("indent size 4", func(t *testing.T) {
		cfg := onTypeConfig()
		rc := cfg.Rules[config.RuleIndentation]
		rc.IndentSize = 4
		cfg.Rules[config.RuleIndentation] = rc
		want := "    PROCEDURE X@1();\n    VAR\n        \n    BEGIN\n    END;\n"
		_, edits := runOnTypeProcNewline(t, cfg, ws, "\n", body, want)
		if len(edits) != 1 || edits[0].NewText != "    VAR\n        " {
			t.Fatalf("edits = %+v, want one NewText %q", edits, "    VAR\n        ")
		}
	})
	t.Run("indentation rule disabled", func(t *testing.T) {
		cfg := onTypeConfig()
		cfg.SetRuleEnabled(config.RuleIndentation, false)
		want := "    PROCEDURE X@1();\n    VAR\n      \n    BEGIN\n    END;\n"
		_, edits := runOnTypeProcNewline(t, cfg, ws, "\n", body, want)
		if len(edits) != 1 || edits[0].NewText != "    VAR\n      " {
			t.Fatalf("edits = %+v, want one NewText %q", edits, "    VAR\n      ")
		}
	})
}

func TestFormatOnTypeProcVarIdempotentEnter(t *testing.T) {
	cfg := onTypeConfig()
	ws := onTypeWorkspace(t, cfg)
	body := "    PROCEDURE X@1();\n    VAR\n      \n|\n    BEGIN\n    END;\n"
	want := "    PROCEDURE X@1();\n    VAR\n      \n\n    BEGIN\n    END;\n"
	for _, eol := range []string{"\n", "\r\n"} {
		_, edits := runOnTypeProcNewline(t, cfg, ws, eol, body, want)
		if len(edits) != 0 {
			t.Fatalf("second Enter after VAR returned %+v, want no edits", edits)
		}
	}
}

func TestFormatOnTypeProcVarNegative(t *testing.T) {
	cfg := onTypeConfig()
	ws := onTypeWorkspace(t, cfg)
	cases := []struct {
		name     string
		body     string
		wantBody string
	}{
		{
			name:     "procedure already has variables",
			body:     "    PROCEDURE X@1();\n    VAR\n      A@1000 : Integer;\n|\n    BEGIN\n    END;\n",
			wantBody: "    PROCEDURE X@1();\n    VAR\n      A@1000 : Integer;\n      \n    BEGIN\n    END;\n",
		},
		{
			name:     "enter above existing variables",
			body:     "    PROCEDURE X@1();\n|\n    VAR\n      A@1000 : Integer;\n    BEGIN\n    END;\n",
			wantBody: "    PROCEDURE X@1();\n\n    VAR\n      A@1000 : Integer;\n    BEGIN\n    END;\n",
		},
		{
			name:     "procedure already has empty VAR",
			body:     "    PROCEDURE X@1();\n    VAR\n|\n    BEGIN\n    END;\n",
			wantBody: "    PROCEDURE X@1();\n    VAR\n      \n    BEGIN\n    END;\n",
		},
		{
			name:     "enter inside multi-line parameter list",
			body:     "    PROCEDURE X@1(\n      a@1000 : Integer;\n|\n    );\n    BEGIN\n    END;\n",
			wantBody: "    PROCEDURE X@1(\n      a@1000 : Integer;\n\n    );\n    BEGIN\n    END;\n",
		},
		{
			name:     "enter right after BEGIN inside body",
			body:     "    PROCEDURE X@1();\n    BEGIN\n|\n    END;\n",
			wantBody: "    PROCEDURE X@1();\n    BEGIN\n      \n    END;\n",
		},
		{
			name:     "enter between END and next procedure",
			body:     "    PROCEDURE X@1();\n    BEGIN\n    END;\n|\n    PROCEDURE Y@2();\n    BEGIN\n    END;\n",
			wantBody: "    PROCEDURE X@1();\n    BEGIN\n    END;\n\n    PROCEDURE Y@2();\n    BEGIN\n    END;\n",
		},
		{
			name:     "procedure without BEGIN",
			body:     "    PROCEDURE X@1();\n|\n    PROCEDURE Y@2();\n    BEGIN\n    END;\n",
			wantBody: "    PROCEDURE X@1();\n    BEGIN\n      \n    END;\n\n    PROCEDURE Y@2();\n    BEGIN\n    END;\n",
		},
		{
			name:     "comment line between header and BEGIN",
			body:     "    PROCEDURE X@1();\n    // note\n|\n    BEGIN\n    END;\n",
			wantBody: "    PROCEDURE X@1();\n    // note\n\n    BEGIN\n    END;\n",
		},
	}
	for _, eol := range []string{"\n", "\r\n"} {
		for _, tc := range cases {
			t.Run("eol="+map[string]string{"\n": "LF", "\r\n": "CRLF"}[eol]+"/"+tc.name, func(t *testing.T) {
				_, edits := runOnTypeProcNewline(t, cfg, ws, eol, tc.body, tc.wantBody)
				for _, ed := range edits {
					if strings.Contains(ed.NewText, "VAR") {
						t.Fatalf("unexpected VAR insertion: %+v", ed)
					}
				}
			})
		}
	}
}

func TestFormatOnTypeProcVarOtherCharacters(t *testing.T) {
	cfg := onTypeConfig()
	ws := onTypeWorkspace(t, cfg)
	cases := []struct {
		name, ch, body string
	}{
		{name: "semicolon", ch: ";", body: "    PROCEDURE X@1();\n    ;|\n    BEGIN\n    END;\n"},
		{name: "space", ch: " ", body: "    PROCEDURE X@1();\n     |\n    BEGIN\n    END;\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fullWithMarker := onTypeFullObject(tc.body, "\n")
			markerIdx := strings.Index(fullWithMarker, "|")
			raw := fullWithMarker[:markerIdx] + fullWithMarker[markerIdx+1:]
			obj, err := objectfile.Parse([]byte(raw))
			if err != nil {
				t.Fatalf("Parse raw: %v", err)
			}
			edits := FormatOnType(obj, markerIdx, tc.ch, cfg, ws)
			if len(edits) != 0 {
				t.Fatalf("ch %q returned %+v, want no edits", tc.ch, edits)
			}
		})
	}
}

func TestFormatOnTypeNewlineProcedureHeader(t *testing.T) {
	cfg := onTypeConfig()
	ws := onTypeWorkspace(t, cfg)
	beginEnd := "    BEGIN\n      \n    END;\n"
	cases := []struct {
		name      string
		body      string
		want      string
		wantEdits int
	}{
		{
			name:      "simple header",
			body:      "    PROCEDURE Foo@1();|\n",
			want:      "    PROCEDURE Foo@1();\n" + beginEnd,
			wantEdits: 2,
		},
		{
			name:      "local procedure with params and return",
			body:      "    LOCAL PROCEDURE Calc@2(Qty@1000 : Decimal) : Boolean;|\n",
			want:      "    LOCAL PROCEDURE Calc@2(Qty@1000 : Decimal) : Boolean;\n" + beginEnd,
			wantEdits: 2,
		},
		{
			name:      "event header",
			body:      "    EVENT Customer@1000::OnValidate@1001(Rec@1000 : Record 18);|\n",
			want:      "    EVENT Customer@1000::OnValidate@1001(Rec@1000 : Record 18);\n" + beginEnd,
			wantEdits: 2,
		},
		{
			name:      "header without semicolon after params",
			body:      "    LOCAL PROCEDURE Foo@1()|\n",
			want:      "    LOCAL PROCEDURE Foo@1();\n" + beginEnd,
			wantEdits: 3,
		},
		{
			name:      "header without semicolon after return type",
			body:      "    PROCEDURE Bar@2() : Integer|\n",
			want:      "    PROCEDURE Bar@2() : Integer;\n" + beginEnd,
			wantEdits: 3,
		},
		{
			name:      "header without semicolon before trailing comment",
			body:      "    PROCEDURE Baz@3() Result : Code[20] // note|\n",
			want:      "    PROCEDURE Baz@3() Result : Code[20]; // note\n" + beginEnd,
			wantEdits: 3,
		},
		{
			name:      "multi-line parameter list",
			body:      "    PROCEDURE Multi@4(\n      A@1000 : Integer;\n      B@1001 : Integer);|\n",
			want:      "    PROCEDURE Multi@4(\n      A@1000 : Integer;\n      B@1001 : Integer);\n" + beginEnd,
			wantEdits: 2,
		},
		{
			name:      "procedure above documentation trigger",
			body:      "    PROCEDURE Top@5();|\n    BEGIN\n    END.\n",
			want:      "    PROCEDURE Top@5();\n" + beginEnd + "    BEGIN\n    END.\n",
			wantEdits: 2,
		},
		{
			name:      "procedure between existing procedures",
			body:      "    PROCEDURE First@1();\n    BEGIN\n    END;\n\n    PROCEDURE Middle@2();|\n    PROCEDURE Last@3();\n    BEGIN\n    END;\n",
			want:      "    PROCEDURE First@1();\n    BEGIN\n    END;\n\n    PROCEDURE Middle@2();\n" + beginEnd + "\n    PROCEDURE Last@3();\n    BEGIN\n    END;\n",
			wantEdits: 2,
		},
		{
			name:      "procedure missing semicolon between existing procedures",
			body:      "    PROCEDURE First@1();\n    BEGIN\n    END;\n\n    LOCAL PROCEDURE Middle@2()|\n    PROCEDURE Last@3();\n    BEGIN\n    END;\n",
			want:      "    PROCEDURE First@1();\n    BEGIN\n    END;\n\n    LOCAL PROCEDURE Middle@2();\n" + beginEnd + "\n    PROCEDURE Last@3();\n    BEGIN\n    END;\n",
			wantEdits: 3,
		},
		{
			name:      "header occupies the only blank line between procedures",
			body:      "    PROCEDURE First@1();\n    BEGIN\n    END;\n    PROCEDURE GetSome@1470001(VAR Flag@1000 : Boolean) : Boolean;|\n    [Test]\n    PROCEDURE Last@3();\n    BEGIN\n    END;\n",
			want:      "    PROCEDURE First@1();\n    BEGIN\n    END;\n\n    PROCEDURE GetSome@1470001(VAR Flag@1000 : Boolean) : Boolean;\n" + beginEnd + "\n    [Test]\n    PROCEDURE Last@3();\n    BEGIN\n    END;\n",
			wantEdits: 3,
		},
		{
			name:      "separate before attributes and keep existing trailing blank",
			body:      "    PROCEDURE First@1();\n    BEGIN\n    END;\n    [Test]\n    PROCEDURE Middle@2();|\n\n    LOCAL PROCEDURE Last@3();\n    BEGIN\n    END;\n",
			want:      "    PROCEDURE First@1();\n    BEGIN\n    END;\n\n    [Test]\n    PROCEDURE Middle@2();\n" + beginEnd + "\n    LOCAL PROCEDURE Last@3();\n    BEGIN\n    END;\n",
			wantEdits: 3,
		},
		{
			name:      "procedure with attribute",
			body:      "    [Test]\n    PROCEDURE TestFoo@1();|\n",
			want:      "    [Test]\n    PROCEDURE TestFoo@1();\n" + beginEnd,
			wantEdits: 2,
		},
		{
			name:      "lowercase header at column zero",
			body:      "local procedure Foo@1();|\n",
			want:      "    LOCAL PROCEDURE Foo@1();\n" + beginEnd,
			wantEdits: 3,
		},
		{
			name:      "lowercase header keywords with params and return",
			body:      "local procedure Foo@1(var Qty@1000 : array of Integer) : temporary;|\n",
			want:      "    LOCAL PROCEDURE Foo@1(VAR Qty@1000 : ARRAY OF Integer) : TEMPORARY;\n" + beginEnd,
			wantEdits: 3,
		},
	}
	for _, eol := range []string{"\n", "\r\n"} {
		for _, tc := range cases {
			t.Run("eol="+map[string]string{"\n": "LF", "\r\n": "CRLF"}[eol]+"/"+tc.name, func(t *testing.T) {
				edits := runOnTypeBodyCase(t, cfg, ws, eol, tc.body, "\n", tc.want)
				if len(edits) != tc.wantEdits {
					t.Fatalf("got %d edits, want %d: %+v", len(edits), tc.wantEdits, edits)
				}
			})
		}
	}
}

func TestFormatOnTypeProcedureSeparatorsDisabled(t *testing.T) {
	cfg := onTypeConfig()
	cfg.SetRuleEnabled(config.RuleBlankLinesAndSemicols, false)
	const first = "    PROCEDURE First@1();\n    BEGIN\n    END;\n"
	const last = "    PROCEDURE Last@3();\n    BEGIN\n    END;\n"
	runOnTypeBodyCase(t, cfg, onTypeWorkspace(t, cfg), "\n",
		first+"    PROCEDURE Middle@2();|\n"+last, "\n",
		first+"    PROCEDURE Middle@2();\n    BEGIN\n      \n    END;\n"+last)
}

func TestFormatOnTypeNewlineProcedureHeaderCursorPreserving(t *testing.T) {
	cfg := onTypeConfig()
	ws := onTypeWorkspace(t, cfg)
	for _, eol := range []string{"\n", "\r\n"} {
		for _, autoIndent := range []string{"", "    "} {
			name := map[string]string{"\n": "LF", "\r\n": "CRLF"}[eol]
			if autoIndent != "" {
				name += "/auto-indent"
			}
			t.Run(name, func(t *testing.T) {
				raw := onTypeFullObject("    PROCEDURE Foo@1();\n"+autoIndent+"\n", eol)
				headerEnd := strings.Index(raw, "PROCEDURE Foo@1();") + len("PROCEDURE Foo@1();")
				curLineStart := headerEnd + len(eol)
				curLineTextEnd := curLineStart + len(autoIndent)
				curLineEnd := curLineTextEnd + len(eol)
				offset := curLineTextEnd
				obj, err := objectfile.Parse([]byte(raw))
				if err != nil {
					t.Fatalf("Parse raw: %v", err)
				}
				edits := FormatOnType(obj, offset, "\n", cfg, ws)
				validateOnTypeEdits(t, raw, edits)
				if len(edits) != 2 {
					t.Fatalf("got %d edits, want 2: %+v", len(edits), edits)
				}
				if edits[0].Start != curLineStart || edits[0].End != curLineTextEnd {
					t.Fatalf("edit 0 range = [%d,%d), want [%d,%d)", edits[0].Start, edits[0].End, curLineStart, curLineTextEnd)
				}
				if edits[0].NewText != "    BEGIN"+eol+"      " {
					t.Fatalf("edit 0 NewText = %q, want %q", edits[0].NewText, "    BEGIN"+eol+"      ")
				}
				if edits[1].Start != curLineEnd || edits[1].End != curLineEnd {
					t.Fatalf("edit 1 range = [%d,%d), want insertion at %d", edits[1].Start, edits[1].End, curLineEnd)
				}
				if edits[1].NewText != "    END;"+eol {
					t.Fatalf("edit 1 NewText = %q, want %q", edits[1].NewText, "    END;"+eol)
				}
				if !(edits[0].End < edits[1].Start) {
					t.Fatalf("edits are not separated by the untouched EOL: edit0.End=%d edit1.Start=%d", edits[0].End, edits[1].Start)
				}
				want := onTypeFullObject("    PROCEDURE Foo@1();\n    BEGIN\n      \n    END;\n", eol)
				out := string(ApplyTextEditsBytes([]byte(raw), edits))
				if out != want {
					t.Fatalf("output mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", out, want)
				}
				newOffset := curLineStart + len("    BEGIN"+eol+"      ")
				obj2, err := objectfile.Parse([]byte(out))
				if err != nil {
					t.Fatalf("Parse output: %v", err)
				}
				if edits2 := FormatOnType(obj2, newOffset, "\n", cfg, ws); len(edits2) != 0 {
					t.Fatalf("not idempotent: second call returned %+v", edits2)
				}
			})
		}
	}
}

func TestFormatOnTypeNewlineProcedureHeaderNegative(t *testing.T) {
	cfg := onTypeConfig()
	ws := onTypeWorkspace(t, cfg)
	cases := []struct {
		name string
		body string
	}{
		{
			name: "enter inside multi-line parameter list",
			body: "    PROCEDURE Foo@1(\n      Qty@1000 : Decimal;|\n    );\n    BEGIN\n    END;\n",
		},
		{
			name: "enter after header without parens",
			body: "    PROCEDURE Foo|\n",
		},
		{
			name: "enter after header with incomplete return type",
			body: "    PROCEDURE Foo@1() :|\n",
		},
		{
			name: "enter after header with local VAR",
			body: "    PROCEDURE Foo@1();|\n    VAR\n      X@1000 : Integer;\n    BEGIN\n    END;\n",
		},
		{
			name: "enter inside line comment",
			body: "    // PROCEDURE Foo@1();|\n",
		},
		{
			name: "enter inside block comment",
			body: "    { PROCEDURE Foo@1();| }\n",
		},
		{
			name: "enter inside string",
			body: "    PROCEDURE TestProc@1000();\n    BEGIN\n      x := 'PROCEDURE Foo@1();|';\n    END;\n",
		},
		{
			name: "enter inside documentation trigger",
			body: "    PROCEDURE TestProc@1000();\n    BEGIN\n    END;\n\n    BEGIN\n    PROCEDURE Foo@1();|\n    END.\n",
		},
	}
	for _, eol := range []string{"\n", "\r\n"} {
		for _, tc := range cases {
			t.Run("eol="+map[string]string{"\n": "LF", "\r\n": "CRLF"}[eol]+"/"+tc.name, func(t *testing.T) {
				want := insertOnTypeMarker(tc.body, "\n")
				edits := runOnTypeBodyCase(t, cfg, ws, eol, tc.body, "\n", want)
				if len(edits) != 0 {
					t.Fatalf("got %d edits, want 0: %+v", len(edits), edits)
				}
			})
		}
	}

	t.Run("enter inside embedded trigger OnRun", func(t *testing.T) {
		tpl := `OBJECT Codeunit 50001 OnType Proc Trigger
{
  OBJECT-PROPERTIES
  {
    Date=21.11.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
    OnRun=BEGIN
            PROCEDURE Foo@1();|
          END;
  }
  CODE
  {
  }
}
`
		markerIdx := strings.Index(tpl, "|")
		raw := tpl[:markerIdx] + "\n" + tpl[markerIdx+1:]
		obj, err := objectfile.Parse([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		edits := FormatOnType(obj, markerIdx+1, "\n", cfg, ws)
		validateOnTypeEdits(t, raw, edits)
		for _, ed := range edits {
			if strings.Contains(ed.NewText, "BEGIN") || strings.Contains(ed.NewText, "END;") {
				t.Fatalf("trigger newline inserted BEGIN/END: %+v", edits)
			}
		}
	})
}

func TestFormatOnTypeIncompleteHeaderToken(t *testing.T) {
	cfg := onTypeConfig()
	ws := onTypeWorkspace(t, cfg)
	cases := []struct {
		name string
		body string
		want string
	}{
		{
			name: "local at column zero",
			body: "local|\n",
			want: "    LOCAL \n",
		},
		{
			name: "procedure at column zero",
			body: "procedure|\n",
			want: "    PROCEDURE \n",
		},
		{
			name: "local already indented",
			body: "    local|\n",
			want: "    LOCAL \n",
		},
		{
			name: "procedure already indented",
			body: "    procedure|\n",
			want: "    PROCEDURE \n",
		},
		{
			name: "local procedure at column zero",
			body: "local procedure|\n",
			want: "    LOCAL PROCEDURE \n",
		},
		{
			name: "local procedure already indented",
			body: "    local procedure|\n",
			want: "    LOCAL PROCEDURE \n",
		},
		{
			name: "uppercase local at column zero gets indent",
			body: "LOCAL|\n",
			want: "    LOCAL \n",
		},
		{
			name: "local after global VAR block",
			body: "    VAR\n      X@1000 : Integer;\nlocal|\n",
			want: "    VAR\n      X@1000 : Integer;\n    LOCAL \n",
		},
	}
	for _, eol := range []string{"\n", "\r\n"} {
		for _, tc := range cases {
			t.Run("eol="+map[string]string{"\n": "LF", "\r\n": "CRLF"}[eol]+"/"+tc.name, func(t *testing.T) {
				edits := runOnTypeBodyCase(t, cfg, ws, eol, tc.body, " ", tc.want)
				if len(edits) != 1 {
					t.Fatalf("got %d edits, want 1: %+v", len(edits), edits)
				}
			})
		}
	}

	t.Run("keyword casing disabled keeps lowercase", func(t *testing.T) {
		noCasing := onTypeConfig()
		noCasing.SetRuleEnabled(config.RuleKeywordCasing, false)
		edits := runOnTypeBodyCase(t, noCasing, ws, "\n", "local|\n", " ", "    local \n")
		if len(edits) != 1 || edits[0].Start != edits[0].End || edits[0].NewText != "    " {
			t.Fatalf("want one indent insertion of 4 spaces, got %+v", edits)
		}
	})

	t.Run("indentation disabled keeps column zero", func(t *testing.T) {
		noIndent := onTypeConfig()
		noIndent.SetRuleEnabled(config.RuleIndentation, false)
		edits := runOnTypeBodyCase(t, noIndent, ws, "\n", "local|\n", " ", "LOCAL \n")
		if len(edits) != 1 || edits[0].NewText != "LOCAL" {
			t.Fatalf("want one casing edit, got %+v", edits)
		}
	})

	negatives := []struct {
		name string
		body string
	}{
		{
			name: "inside procedure body",
			body: onTypeDefaultProc("      local|"),
		},
		{
			name: "inside line comment",
			body: "    // local|\n",
		},
		{
			name: "inside block comment",
			body: "    { local| }\n",
		},
		{
			name: "inside global VAR",
			body: "    VAR\n      local|\n",
		},
		{
			name: "inside local VAR",
			body: "    PROCEDURE Foo@1();\n    VAR\n      local|\n    BEGIN\n    END;\n",
		},
		{
			name: "inside documentation trigger",
			body: "    PROCEDURE TestProc@1000();\n    BEGIN\n    END;\n\n    BEGIN\n    local|\n    END.\n",
		},
		{
			name: "inside string",
			body: "    PROCEDURE TestProc@1000();\n    BEGIN\n      x := 'local|';\n    END;\n",
		},
		{
			name: "parameter name in incomplete header",
			body: "    PROCEDURE Foo@1(\n      local|\n",
		},
	}
	for _, tc := range negatives {
		t.Run("negative/"+tc.name, func(t *testing.T) {
			want := insertOnTypeMarker(tc.body, " ")
			edits := runOnTypeBodyCase(t, cfg, ws, "\n", tc.body, " ", want)
			if len(edits) != 0 {
				t.Fatalf("got %d edits, want 0: %+v", len(edits), edits)
			}
		})
	}
}

func TestFormatOnTypeNewlineProcedureHeaderHandsOffExistingBodyToProcVar(t *testing.T) {
	cfg := onTypeConfig()
	ws := onTypeWorkspace(t, cfg)
	cases := []struct {
		name string
		body string
		want string
	}{
		{
			name: "existing body inserts VAR instead of duplicate BEGIN/END",
			body: "    PROCEDURE Foo@1();|\n    BEGIN\n    END;\n",
			want: "    PROCEDURE Foo@1();\n    VAR\n      \n    BEGIN\n    END;\n",
		},
		{
			name: "existing body above documentation inserts VAR instead of duplicate BEGIN/END",
			body: "    PROCEDURE Foo@1();|\n    BEGIN\n    END;\n\n    BEGIN\n    END.\n",
			want: "    PROCEDURE Foo@1();\n    VAR\n      \n    BEGIN\n    END;\n\n    BEGIN\n    END.\n",
		},
	}
	for _, eol := range []string{"\n", "\r\n"} {
		for _, tc := range cases {
			t.Run("eol="+map[string]string{"\n": "LF", "\r\n": "CRLF"}[eol]+"/"+tc.name, func(t *testing.T) {
				edits := runOnTypeBodyCase(t, cfg, ws, eol, tc.body, "\n", tc.want)
				if len(edits) != 1 {
					t.Fatalf("got %d edits, want 1 VAR edit: %+v", len(edits), edits)
				}
				if strings.Contains(edits[0].NewText, "BEGIN") || strings.Contains(edits[0].NewText, "END;") {
					t.Fatalf("unexpected duplicate BEGIN/END edit: %+v", edits[0])
				}
			})
		}
	}
}

func TestFormatOnTypeTriggerContexts(t *testing.T) {
	cfg := onTypeConfig()
	ws := onTypeWorkspace(t, cfg)
	cases := []struct {
		name      string
		tpl       string
		ch        string
		insert    string
		wantTpl   string
		wantEdits int
	}{
		{
			name: "space after if in trigger body",
			tpl: `OBJECT Codeunit 50001 OnType Trigger
{
  OBJECT-PROPERTIES
  {
    Date=21.11.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
    OnRun=VAR
            X@1000 : Integer;
          BEGIN
            if|
          END;
  }
  CODE
  {
  }
}
`,
			ch:        " ",
			insert:    " ",
			wantTpl:   "            IF ",
			wantEdits: 1,
		},
		{
			name: "semicolon in trigger body",
			tpl: `OBJECT Codeunit 50001 OnType Trigger
{
  OBJECT-PROPERTIES
  {
    Date=21.11.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
    OnRun=VAR
            X@1000 : Integer;
          BEGIN
            x:=1|
          END;
  }
  CODE
  {
  }
}
`,
			ch:        ";",
			insert:    ";",
			wantTpl:   "            X := 1;",
			wantEdits: 1,
		},
		{
			name: "newline in trigger body",
			tpl: `OBJECT Codeunit 50001 OnType Trigger
{
  OBJECT-PROPERTIES
  {
    Date=21.11.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
    OnRun=VAR
            X@1000 : Integer;
          BEGIN
            if x then|
          END;
  }
  CODE
  {
  }
}
`,
			ch:     "\n",
			insert: "\n",
			wantTpl: "            IF X THEN\n" +
				"              \n",
			wantEdits: 2,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			markerIdx := strings.Index(tc.tpl, "|")
			if markerIdx < 0 {
				t.Fatal("marker missing")
			}
			raw := tc.tpl[:markerIdx] + tc.insert + tc.tpl[markerIdx+1:]
			// Replace the marker line inside wantTpl.
			want := tc.tpl
			if tc.name == "newline in trigger body" {
				// tpl has marker at end of if-line; build expected by editing the line.
				lineStart := strings.LastIndex(want[:markerIdx], "\n") + 1
				lineEnd := strings.Index(want[markerIdx:], "\n") + markerIdx
				want = want[:lineStart] + tc.wantTpl + want[lineEnd+1:]
			} else {
				lineStart := strings.LastIndex(want[:markerIdx], "\n") + 1
				lineEnd := strings.Index(want[markerIdx:], "\n") + markerIdx
				want = want[:lineStart] + tc.wantTpl + want[lineEnd:]
			}
			obj, err := objectfile.Parse([]byte(raw))
			if err != nil {
				t.Fatal(err)
			}
			edits := FormatOnType(obj, markerIdx+len(tc.insert), tc.ch, cfg, ws)
			validateOnTypeEdits(t, raw, edits)
			if len(edits) != tc.wantEdits {
				t.Fatalf("got %d edits, want %d: %+v", len(edits), tc.wantEdits, edits)
			}
			out := string(ApplyTextEditsBytes([]byte(raw), edits))
			if out != want {
				t.Fatalf("trigger output mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", out, want)
			}
		})
	}
}

func TestFormatOnTypeNegativeContexts(t *testing.T) {
	cfg := onTypeConfig()
	ws := onTypeWorkspace(t, cfg)

	// String literal contexts.
	stringBodies := []struct {
		name string
		body string
		ch   string
	}{
		{"space in string", onTypeDefaultProc("      x := 'if|message( a:=b;';"), " "},
		{"lparen in string", onTypeDefaultProc("      x := 'if message|a:=b;';"), "("},
		{"semi in string", onTypeDefaultProc("      x := 'if message( a:=b|';"), ";"},
		{"newline in string", onTypeDefaultProc("      x := 'if message( a:=b|';"), "\n"},
	}
	for _, tc := range stringBodies {
		t.Run(tc.name, func(t *testing.T) {
			insert := tc.ch
			if tc.ch == "\n" {
				insert = "\n"
			}
			want := insertOnTypeMarker(tc.body, insert)
			edits := runOnTypeBodyCase(t, cfg, ws, "\n", tc.body, tc.ch, want)
			if len(edits) != 0 {
				t.Fatalf("got %d edits inside string, want 0: %+v", len(edits), edits)
			}
		})
	}

	// Line comment contexts.
	lineCommentBodies := []struct {
		name string
		body string
		ch   string
	}{
		{"space in line comment", onTypeDefaultProc("      // if| a:=b;"), " "},
		{"lparen in line comment", onTypeDefaultProc("      // if message|(a:=b;"), "("},
		{"semi in line comment", onTypeDefaultProc("      // if a:=b|;"), ";"},
		{"newline in line comment", onTypeDefaultProc("      // if a:=|b;"), "\n"},
	}
	for _, tc := range lineCommentBodies {
		t.Run(tc.name, func(t *testing.T) {
			insert := tc.ch
			if tc.ch == "\n" {
				insert = "\n"
			}
			want := insertOnTypeMarker(tc.body, insert)
			edits := runOnTypeBodyCase(t, cfg, ws, "\n", tc.body, tc.ch, want)
			if len(edits) != 0 {
				t.Fatalf("got %d edits inside line comment, want 0: %+v", len(edits), edits)
			}
		})
	}

	// Single-line block comment contexts.
	blockCommentBodies := []struct {
		name string
		body string
		ch   string
	}{
		{"space in block comment", onTypeDefaultProc("      { if| a:=b; }"), " "},
		{"lparen in block comment", onTypeDefaultProc("      { if message|(a:=b; }"), "("},
		{"semi in block comment", onTypeDefaultProc("      { if a:=b|; }"), ";"},
		{"newline in block comment", onTypeDefaultProc("      { if a:=b|; }"), "\n"},
	}
	for _, tc := range blockCommentBodies {
		t.Run(tc.name, func(t *testing.T) {
			insert := tc.ch
			if tc.ch == "\n" {
				insert = "\n"
			}
			want := insertOnTypeMarker(tc.body, insert)
			edits := runOnTypeBodyCase(t, cfg, ws, "\n", tc.body, tc.ch, want)
			if len(edits) != 0 {
				t.Fatalf("got %d edits inside block comment, want 0: %+v", len(edits), edits)
			}
		})
	}

	// Multi-line block comment contexts.
	multiBlock := `    PROCEDURE TestProc@1000();
    VAR
      X@1000 : Integer;
    BEGIN
      {
        if| a:=b;
      }
    END;
`
	for _, tc := range []struct {
		name string
		body string
		ch   string
	}{
		{"space in multiline comment", multiBlock, " "},
		{"newline in multiline comment", strings.Replace(multiBlock, "if| a:=b;", "if a:=b|;", 1), "\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			insert := tc.ch
			if tc.ch == "\n" {
				insert = "\n"
			}
			want := insertOnTypeMarker(tc.body, insert)
			edits := runOnTypeBodyCase(t, cfg, ws, "\n", tc.body, tc.ch, want)
			if len(edits) != 0 {
				t.Fatalf("got %d edits inside multiline comment, want 0: %+v", len(edits), edits)
			}
		})
	}

	// Documentation block at the end of CODE.
	docBody := `    PROCEDURE TestProc@1000();
    BEGIN
    END;

    BEGIN
    {
      if| a:=b;
    }
    END.
`
	for _, tc := range []struct {
		name string
		ch   string
	}{
		{"space in documentation", " "},
		{"lparen in documentation", "("},
		{"semi in documentation", ";"},
		{"newline in documentation", "\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := docBody
			if tc.ch == "(" {
				body = strings.Replace(body, "if| a:=b;", "if|(a:=b;", 1)
			}
			if tc.ch == ";" {
				body = strings.Replace(body, "if| a:=b;", "if a:=b|;", 1)
			}
			insert := tc.ch
			if tc.ch == "\n" {
				insert = "\n"
			}
			want := insertOnTypeMarker(body, insert)
			edits := runOnTypeBodyCase(t, cfg, ws, "\n", body, tc.ch, want)
			if len(edits) != 0 {
				t.Fatalf("got %d edits inside documentation, want 0: %+v", len(edits), edits)
			}
		})
	}

	// PROPERTIES outside embedded triggers.
	propertyObj := normalizeOnTypeEOL(`OBJECT Codeunit 50001 OnType Test
{
  OBJECT-PROPERTIES
  {
    Date=21.11.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
    Caption=if| a:=b;
  }
  CODE
  {
  }
}
`, "\n")
	for _, ch := range []string{" ", "(", ";", "\n"} {
		t.Run("property "+map[string]string{" ": "space", "(": "lparen", ";": "semi", "\n": "newline"}[ch], func(t *testing.T) {
			markerIdx := strings.Index(propertyObj, "|")
			insert := ch
			if ch == "\n" {
				insert = "\n"
			}
			raw := propertyObj[:markerIdx] + insert + propertyObj[markerIdx+1:]
			obj, err := objectfile.Parse([]byte(raw))
			if err != nil {
				t.Fatal(err)
			}
			edits := FormatOnType(obj, markerIdx+len(insert), ch, cfg, ws)
			if len(edits) != 0 {
				t.Fatalf("got %d edits in PROPERTIES, want 0: %+v", len(edits), edits)
			}
		})
	}
}

func TestFormatOnTypeNegativeMemberAccessAndBuiltins(t *testing.T) {
	cfg := onTypeConfig()
	ws := onTypeWorkspace(t, cfg)

	// Rec.if / Rec.time / Rec.date. / Option::if.
	cases := []struct {
		name string
		line string
		ch   string
		want string
	}{
		{"Rec.if space", "      Rec.if|", " ", "      Rec.if "},
		{"Rec.time space", "      Rec.time|", " ", "      Rec.time "},
		{"Rec.date dot", "      Rec.date|", ".", "      Rec.date."},
		{"Option::if space", "      x := Option::if|", " ", "      x := Option::if "},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := onTypeDefaultProc(tc.line)
			wantBody := onTypeDefaultProc(tc.want)
			edits := runOnTypeBodyCase(t, cfg, ws, "\n", body, tc.ch, wantBody)
			if len(edits) != 0 {
				t.Fatalf("got %d edits, want 0: %+v", len(edits), edits)
			}
		})
	}

	// DotNet member calls are case-sensitive.
	dotnetBody := `    PROCEDURE TestProc@1000();
    VAR
      DotNetVar@1000 : DotNet;
    BEGIN
      DotNetVar.count|
    END;
`
	dotnetWant := strings.Replace(dotnetBody, "DotNetVar.count|", "DotNetVar.count(", 1)
	if edits := runOnTypeBodyCase(t, cfg, ws, "\n", dotnetBody, "(", dotnetWant); len(edits) != 0 {
		t.Fatalf("DotNet member changed: %+v", edits)
	}

	// Custom public table procedure named Update must not be uppercased.
	tmp := t.TempDir()
	fileName := cfg.FileNaming.FormatFilename("Table", 50001, "OnType Custom Proc") + ".txt"
	tableSrc := normalizeOnTypeEOL(`OBJECT Table 50001 OnType Custom Proc
{
  OBJECT-PROPERTIES
  {
    Date=21.11.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  FIELDS
  {
    { 1   ;   ;Code        ;Code20         }
  }
  KEYS
  {
    {    ;Code                                ;Clustered=Yes }
  }
  CODE
  {
    PROCEDURE Update@1000();
    BEGIN
    END;

    BEGIN
    END.
  }
}
`, "\r\n")
	if err := os.WriteFile(filepath.Join(tmp, fileName), []byte(tableSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	customWS := objectfile.NewWorkspaceIndex(tmp, cfg.FileNaming)
	customBody := `    PROCEDURE TestProc@1000();
    VAR
      Item@1000 : Record 50001;
    BEGIN
      Item.update|
    END;
`
	customWant := strings.Replace(customBody, "Item.update|", "Item.update(", 1)
	if edits := runOnTypeBodyCase(t, cfg, customWS, "\n", customBody, "(", customWant); len(edits) != 0 {
		t.Fatalf("custom table procedure changed: %+v", edits)
	}
}

func TestFormatOnTypeDeclaredVariablesAndFields(t *testing.T) {
	cfg := onTypeConfig()
	ws := onTypeWorkspace(t, cfg)

	// Local variable Time (declared) must align to declaration casing, not TIME.
	timeBody := `    PROCEDURE TestProc@1000();
    VAR
      Time@1000 : Time;
    BEGIN
      if time|
    END;
`
	timeWant := strings.Replace(timeBody, "if time|", "if Time ", 1)
	if edits := runOnTypeBodyCase(t, cfg, ws, "\n", timeBody, " ", timeWant); len(edits) != 1 {
		t.Fatalf("declared Time casing: got %d edits, want 1", len(edits))
	}
	timeExactBody := `    PROCEDURE TestProc@1000();
    VAR
      Time@1000 : Time;
    BEGIN
      if Time|
    END;
`
	timeExactWant := strings.Replace(timeExactBody, "if Time|", "if Time ", 1)
	if edits := runOnTypeBodyCase(t, cfg, ws, "\n", timeExactBody, " ", timeExactWant); len(edits) != 0 {
		t.Fatalf("declared Time already exact: got %d edits, want 0: %+v", len(edits), edits)
	}

	// Own table field Date must stay untouched (not DATE).
	tableSrc := normalizeOnTypeEOL(`OBJECT Table 50002 OnType Date Field
{
  OBJECT-PROPERTIES
  {
    Date=21.11.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  FIELDS
  {
    { 1   ;   ;Date        ;Date           }
  }
  KEYS
  {
    {    ;Date                                ;Clustered=Yes }
  }
  CODE
  {
    PROCEDURE TestProc@1000();
    BEGIN
      if date|
    END;

    BEGIN
    END.
  }
}
`, "\n")
	markerIdx := strings.Index(tableSrc, "|")
	raw := tableSrc[:markerIdx] + " " + tableSrc[markerIdx+1:]
	obj, err := objectfile.Parse([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if edits := FormatOnType(obj, markerIdx+1, " ", cfg, ws); len(edits) != 0 {
		t.Fatalf("own table field Date changed: %+v", edits)
	}
}

func TestFormatOnTypeRecordFieldArgumentProtected(t *testing.T) {
	cfg := onTypeConfig()
	ws := onTypeWorkspace(t, cfg)
	body := onTypeDefaultProc("      Rec.SETRANGE(status|")
	want := strings.Replace(body, "status|", "status,", 1)
	edits := runOnTypeBodyCase(t, cfg, ws, "\n", body, ",", want)
	if len(edits) != 0 {
		t.Fatalf("got %d edits for record field argument, want 0: %+v", len(edits), edits)
	}
}

func TestFormatOnTypeNoUnwantedRules(t *testing.T) {
	cfg := onTypeConfig()
	ws := onTypeWorkspace(t, cfg)

	t.Run("CAL031 begin end preserved", func(t *testing.T) {
		body := `    PROCEDURE TestProc@1000();
    VAR
      X@1000 : Integer;
    BEGIN
      x:=1|
    END;
`
		want := `    PROCEDURE TestProc@1000();
    VAR
      X@1000 : Integer;
    BEGIN
      X := 1;
    END;
`
		edits := runOnTypeBodyCase(t, cfg, ws, "\n", body, ";", want)
		if len(edits) != 1 {
			t.Fatalf("got %d edits, want 1", len(edits))
		}
		out := onTypeFullObject(want, "\n")
		if !strings.Contains(out, "    BEGIN\n") || !strings.Contains(out, "    END;\n") {
			t.Fatalf("BEGIN/END changed")
		}
	})

	t.Run("CAL035 commented code preserved", func(t *testing.T) {
		body := onTypeDefaultProc("      // X := 1;", "      y := 2|")
		want := onTypeDefaultProc("      // X := 1;", "      Y := 2;")
		edits := runOnTypeBodyCase(t, cfg, ws, "\n", body, ";", want)
		if len(edits) != 1 {
			t.Fatalf("got %d edits, want 1", len(edits))
		}
	})

	t.Run("no line wrap over 132", func(t *testing.T) {
		long := strings.Repeat("a", 150)
		body := onTypeDefaultProc("      x := '" + long + "'|")
		want := onTypeDefaultProc("      X := '" + long + "';")
		edits := runOnTypeBodyCase(t, cfg, ws, "\n", body, ";", want)
		if len(edits) != 1 {
			t.Fatalf("got %d edits, want 1", len(edits))
		}
	})

	t.Run("CAL034 blank lines preserved", func(t *testing.T) {
		body := onTypeDefaultProc("      X := 1;", "", "", "      x:=1|")
		want := onTypeDefaultProc("      X := 1;", "", "", "      X := 1;")
		edits := runOnTypeBodyCase(t, cfg, ws, "\n", body, ";", want)
		if len(edits) != 1 {
			t.Fatalf("got %d edits, want 1", len(edits))
		}
	})
}

func TestFormatOnTypeRuleToggles(t *testing.T) {
	baseCfg := onTypeConfig()
	ws := onTypeWorkspace(t, baseCfg)

	t.Run("CAL033 disabled", func(t *testing.T) {
		cfg := onTypeConfig()
		cfg.SetRuleEnabled(config.RuleKeywordCasing, false)
		body := onTypeDefaultProc("      if|")
		want := onTypeDefaultProc("      if ")
		edits := runOnTypeBodyCase(t, cfg, ws, "\n", body, " ", want)
		if len(edits) != 0 {
			t.Fatalf("CAL033=false: got %d edits, want 0", len(edits))
		}
	})

	t.Run("CAL012 disabled", func(t *testing.T) {
		cfg := onTypeConfig()
		cfg.SetRuleEnabled(config.RuleIdentifierCasing, false)
		body := onTypeDefaultProc("      cust|")
		want := onTypeDefaultProc("      cust.")
		edits := runOnTypeBodyCase(t, cfg, ws, "\n", body, ".", want)
		if len(edits) != 0 {
			t.Fatalf("CAL012=false: got %d edits, want 0", len(edits))
		}
		// Also check semicolon path does not apply identifier casing.
		body2 := onTypeDefaultProc("      a:=b|")
		want2 := onTypeDefaultProc("      a := b;")
		cfg12Off := onTypeConfig()
		cfg12Off.SetRuleEnabled(config.RuleKeywordCasing, false)
		cfg12Off.SetRuleEnabled(config.RuleIdentifierCasing, false)
		edits2 := runOnTypeBodyCase(t, cfg12Off, ws, "\n", body2, ";", want2)
		if len(edits2) == 0 {
			t.Fatal("expected spacing/indent edit with CAL012/CAL033 off")
		}
	})

	t.Run("CAL032 disabled", func(t *testing.T) {
		cfg := onTypeConfig()
		cfg.SetRuleEnabled(config.RuleSpacing, false)
		cfg.SetRuleEnabled(config.RuleKeywordCasing, false)
		cfg.SetRuleEnabled(config.RuleIdentifierCasing, false)
		cfg.SetRuleEnabled(config.RuleIndentation, false)
		body := onTypeDefaultProc("      foo(a,b|")
		want := onTypeDefaultProc("      foo(a,b;")
		edits := runOnTypeBodyCase(t, cfg, ws, "\n", body, ";", want)
		if len(edits) != 0 {
			t.Fatalf("CAL032=false: got %d edits, want 0", len(edits))
		}
	})

	t.Run("CAL030 disabled", func(t *testing.T) {
		cfg := onTypeConfig()
		cfg.SetRuleEnabled(config.RuleIndentation, false)
		body := `    PROCEDURE TestProc@1000();
    BEGIN
      IF X THEN BEGIN
        X := 1;
          end|
    END;
`
		want := `    PROCEDURE TestProc@1000();
    BEGIN
      IF X THEN BEGIN
        X := 1;
          END;
    END;
`
		edits := runOnTypeBodyCase(t, cfg, ws, "\n", body, ";", want)
		if len(edits) != 1 {
			t.Fatalf("CAL030=false: got %d edits, want 1", len(edits))
		}
	})

	t.Run("CAL034 disabled", func(t *testing.T) {
		cfg := onTypeConfig()
		cfg.SetRuleEnabled(config.RuleBlankLinesAndSemicols, false)
		body := onTypeDefaultProc("      x:=1;|")
		want := onTypeDefaultProc("      X := 1;;")
		edits := runOnTypeBodyCase(t, cfg, ws, "\n", body, ";", want)
		if len(edits) != 1 {
			t.Fatalf("CAL034=false: got %d edits, want 1", len(edits))
		}
	})

	// Ensure expected default-enabled output for the same fixtures.
	t.Run("all enabled baseline", func(t *testing.T) {
		body := onTypeDefaultProc("      x:=1;|")
		want := onTypeDefaultProc("      X := 1;")
		if edits := runOnTypeBodyCase(t, baseCfg, ws, "\n", body, ";", want); len(edits) != 1 {
			t.Fatalf("all enabled: got %d edits, want 1", len(edits))
		}
	})
}

func TestFormatOnTypeBoundsAndNil(t *testing.T) {
	cfg := onTypeConfig()
	obj, err := objectfile.Parse([]byte(onTypeFullObject(onTypeDefaultProc("      if"), "\n")))
	if err != nil {
		t.Fatal(err)
	}
	if edits := FormatOnType(nil, 0, " ", cfg, nil); edits != nil {
		t.Fatalf("nil obj returned %+v", edits)
	}
	for _, off := range []int{-1, len(obj.Raw) + 1} {
		if edits := FormatOnType(obj, off, " ", cfg, nil); edits != nil {
			t.Fatalf("offset %d returned %+v", off, edits)
		}
	}
	if edits := FormatOnType(obj, 10, "", cfg, nil); edits != nil {
		t.Fatalf("empty ch returned %+v", edits)
	}
	if edits := FormatOnType(obj, 10, "x", cfg, nil); edits != nil {
		t.Fatalf("unsupported ch returned %+v", edits)
	}
	// Nil cfg uses config.Default().
	markerIdx := strings.Index(onTypeFullObject(onTypeDefaultProc("      if|"), "\n"), "|")
	rawWithoutMarker := strings.Replace(onTypeFullObject(onTypeDefaultProc("      if|"), "\n"), "|", " ", 1)
	obj2, err := objectfile.Parse([]byte(rawWithoutMarker))
	if err != nil {
		t.Fatal(err)
	}
	if edits := FormatOnType(obj2, markerIdx+1, " ", nil, nil); len(edits) != 1 {
		t.Fatalf("nil cfg: got %d edits, want 1", len(edits))
	}
}

func onTypeLargeProcRange(t *testing.T, raw []byte) (*objectfile.ObjectFile, *cal.ProcDecl, int, int) {
	t.Helper()
	obj, err := objectfile.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	cs := obj.CodeSection()
	if len(cs.Procedures) < 50 {
		t.Fatalf("expected 50+ procedures, got %d", len(cs.Procedures))
	}
	proc := cs.Procedures[49]
	bodyStart := obj.Code.StartOffset + lineStartPos(obj.Code.Raw, proc.BodyStart)
	bodyEnd := obj.Code.StartOffset + proc.BodyEnd
	return obj, proc, bodyStart, bodyEnd
}

func TestFormatOnTypeLargeCodeunitStaysInsideProcedure(t *testing.T) {
	cfg := onTypeConfig()
	ws := onTypeWorkspace(t, cfg)
	base := buildLargeCodeunit(100, nil)

	// Locate line inside procedure 50 first (without marker).
	baseObj, err := objectfile.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	cs := baseObj.CodeSection()
	proc := cs.Procedures[49]
	bodyStart := baseObj.Code.StartOffset + lineStartPos(baseObj.Code.Raw, proc.BodyStart)
	bodyEnd := baseObj.Code.StartOffset + proc.BodyEnd
	body := baseObj.Raw[bodyStart:bodyEnd]
	insertPos := strings.Index(body, "usedglobal:=1;;")
	if insertPos < 0 {
		t.Fatal("marker statement not found in procedure 50")
	}
	absInsert := bodyStart + insertPos + len("usedglobal")

	type largeCase struct {
		name   string
		ch     string
		insert string
	}
	cases := []largeCase{
		{"space", " ", " "},
		{"semicolon", ";", ";"},
		{"newline", "\n", "\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var pos int
			var insert string
			switch tc.name {
			case "space":
				pos = absInsert
				insert = " "
			case "semicolon":
				// Insert a semicolon right after the existing ";;" in procedure 50.
				lineEnd := strings.Index(baseObj.Raw[absInsert:], "\r\n")
				if lineEnd < 0 {
					t.Fatal("line end not found")
				}
				pos = absInsert + lineEnd
				insert = ";"
			case "newline":
				lineEnd := strings.Index(baseObj.Raw[absInsert:], "\r\n")
				if lineEnd < 0 {
					t.Fatal("line end not found")
				}
				pos = absInsert + lineEnd
				insert = "\r\n"
			}
			modified := make([]byte, 0, len(base)+len(insert))
			modified = append(modified, base[:pos]...)
			modified = append(modified, insert...)
			modified = append(modified, base[pos:]...)
			obj, _, pStart, pEnd := onTypeLargeProcRange(t, modified)
			offset := pos + len(insert)
			edits := FormatOnType(obj, offset, tc.ch, cfg, ws)
			if len(edits) == 0 {
				t.Fatal("expected at least one edit")
			}
			validateOnTypeEdits(t, string(modified), edits)
			for _, ed := range edits {
				if ed.Start < pStart || ed.End > pEnd {
					t.Fatalf("edit [%d,%d) escapes procedure 50 body [%d,%d)", ed.Start, ed.End, pStart, pEnd)
				}
			}
			out := ApplyTextEditsBytes(modified, edits)
			if string(out[:pStart]) != string(modified[:pStart]) {
				t.Fatal("bytes before procedure 50 changed")
			}
			if string(out[len(out)-(len(modified)-pEnd):]) != string(modified[pEnd:]) {
				t.Fatal("bytes after procedure 50 changed")
			}
		})
	}
}

func BenchmarkFormatOnTypeSpaceLargeCodeunit(b *testing.B) {
	benchmarkFormatOnTypeLarge(b, " ", func(base []byte, bodyStart int, absInsert int) ([]byte, int) {
		modified := make([]byte, 0, len(base)+1)
		modified = append(modified, base[:absInsert]...)
		modified = append(modified, ' ')
		modified = append(modified, base[absInsert:]...)
		return modified, absInsert + 1
	})
}

func BenchmarkFormatOnTypeSemicolonLargeCodeunit(b *testing.B) {
	benchmarkFormatOnTypeLarge(b, ";", func(base []byte, bodyStart int, absInsert int) ([]byte, int) {
		lineEnd := strings.Index(string(base[absInsert:]), "\r\n")
		if lineEnd < 0 {
			b.Fatal("CRLF not found")
		}
		pos := absInsert + lineEnd
		modified := make([]byte, 0, len(base)+1)
		modified = append(modified, base[:pos]...)
		modified = append(modified, ';')
		modified = append(modified, base[pos:]...)
		return modified, pos + 1
	})
}

func BenchmarkFormatOnTypeNewlineLargeCodeunit(b *testing.B) {
	benchmarkFormatOnTypeLarge(b, "\n", func(base []byte, bodyStart int, absInsert int) ([]byte, int) {
		lineEnd := strings.Index(string(base[absInsert:]), "\r\n")
		if lineEnd < 0 {
			b.Fatal("CRLF not found")
		}
		pos := absInsert + lineEnd + 2
		modified := make([]byte, 0, len(base)+2)
		modified = append(modified, base[:pos]...)
		modified = append(modified, "\r\n"...)
		modified = append(modified, base[pos:]...)
		return modified, pos + 2
	})
}

func benchmarkFormatOnTypeLarge(b *testing.B, ch string, build func(base []byte, bodyStart, absInsert int) ([]byte, int)) {
	b.Helper()
	cfg := onTypeConfig()
	root := filepath.Clean(filepath.Join(".", "..", ".."))
	ws := objectfile.NewWorkspaceIndex(filepath.Join(root, "testdata", "symbols"), cfg.FileNaming)
	base := buildLargeCodeunit(100, nil)
	baseObj, err := objectfile.Parse(base)
	if err != nil {
		b.Fatal(err)
	}
	cs := baseObj.CodeSection()
	proc := cs.Procedures[49]
	bodyStart := baseObj.Code.StartOffset + lineStartPos(baseObj.Code.Raw, proc.BodyStart)
	bodyEnd := baseObj.Code.StartOffset + proc.BodyEnd
	body := baseObj.Raw[bodyStart:bodyEnd]
	insertPos := strings.Index(body, "usedglobal:=1;;")
	if insertPos < 0 {
		b.Fatal("marker statement not found in procedure 50")
	}
	absInsert := bodyStart + insertPos + len("usedglobal")
	modified, offset := build(base, bodyStart, absInsert)
	obj, err := objectfile.Parse(modified)
	if err != nil {
		b.Fatal(err)
	}
	if cs2 := obj.CodeSection(); len(cs2.Procedures) < 50 {
		b.Fatal("procedure 50 missing")
	}
	// Warm caches used by lazy parsing/symbol building.
	_ = FormatOnType(obj, offset, ch, cfg, ws)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		edits := FormatOnType(obj, offset, ch, cfg, ws)
		if len(edits) == 0 {
			b.Fatal("expected edits")
		}
	}
}

func TestFormatOnTypeZeroArgDotMethods(t *testing.T) {
	cfg := onTypeConfig()
	ws := onTypeWorkspace(t, cfg)

	t.Run("positive cases", func(t *testing.T) {
		rrBody := `    PROCEDURE TestProc@1000();
    VAR
      rr@1000 : RecordRef;
    BEGIN
      dest.GET(rr.recordid|
    END;
`
		rrWant := strings.Replace(rrBody, "rr.recordid|", "rr.RECORDID)", 1)
		cases := []struct {
			name string
			body string
			ch   string
			want string
		}{
			{
				name: "space findfirst",
				body: onTypeDefaultProc("      IF cust.findfirst|"),
				ch:   " ",
				want: onTypeDefaultProc("      IF cust.FINDFIRST "),
			},
			{
				name: "space isempty",
				body: onTypeDefaultProc("      IF cust.isempty|"),
				ch:   " ",
				want: onTypeDefaultProc("      IF cust.ISEMPTY "),
			},
			{
				name: "rparen recordid record",
				body: onTypeDefaultProc("      dest.GET(cust.recordid|"),
				ch:   ")",
				want: onTypeDefaultProc("      dest.GET(cust.RECORDID)"),
			},
			{
				name: "rparen recordid recordref",
				body: rrBody,
				ch:   ")",
				want: rrWant,
			},
			{
				name: "comma count",
				body: onTypeDefaultProc("      Foo(cust.count|"),
				ch:   ",",
				want: onTypeDefaultProc("      Foo(cust.COUNT,"),
			},
			{
				name: "semicolon findfirst",
				body: onTypeDefaultProc("      Cust.findfirst|"),
				ch:   ";",
				want: onTypeDefaultProc("      Cust.FINDFIRST;"),
			},
			{
				name: "newline isempty",
				body: onTypeDefaultProc("      IF Cust.isempty THEN|"),
				ch:   "\n",
				want: onTypeDefaultProc("      IF Cust.ISEMPTY THEN", "        "),
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				edits := runOnTypeBodyCase(t, cfg, ws, "\n", tc.body, tc.ch, tc.want)
				if len(edits) == 0 {
					t.Fatalf("expected edits, got none")
				}
			})
		}
	})

	t.Run("negative cases", func(t *testing.T) {
		tmp := t.TempDir()
		writeObj := func(objectType string, id int, name, src string) {
			t.Helper()
			fileName := cfg.FileNaming.FormatFilename(objectType, id, name) + ".txt"
			if err := os.WriteFile(filepath.Join(tmp, fileName), []byte(normalizeOnTypeEOL(src, "\r\n")), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		writeObj("Table", 50001, "OnType Field Count", `OBJECT Table 50001 OnType Field Count
{
  OBJECT-PROPERTIES
  {
    Date=21.11.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  FIELDS
  {
    { 1   ;   ;Count       ;Integer        }
    { 2   ;   ;Next        ;Integer        }
  }
  KEYS
  {
    {    ;Count                               ;Clustered=Yes }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`)
		writeObj("Table", 50002, "OnType Proc Count", `OBJECT Table 50002 OnType Proc Count
{
  OBJECT-PROPERTIES
  {
    Date=21.11.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  FIELDS
  {
    { 1   ;   ;No.         ;Code20         }
  }
  KEYS
  {
    {    ;No.                                 ;Clustered=Yes }
  }
  CODE
  {
    PROCEDURE Count@1000();
    BEGIN
    END;

    BEGIN
    END.
  }
}
`)
		writeObj("Codeunit", 50003, "OnType Proc Run", `OBJECT Codeunit 50003 OnType Proc Run
{
  OBJECT-PROPERTIES
  {
    Date=21.11.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE Run@1000();
    BEGIN
    END;

    BEGIN
    END.
  }
}
`)
		customWS := objectfile.NewWorkspaceIndex(tmp, cfg.FileNaming)
		customBody := func(line string) string {
			return `    PROCEDURE TestProc@1000();
    VAR
      CustField@1000 : Record 50001;
      CustProc@1001 : Record 50002;
      Cu@1002 : Codeunit 50003;
      Dn@1003 : DotNet;
    BEGIN
` + line + "\n    END;\n"
		}
		cases := []struct {
			name string
			body string
			ws   *objectfile.WorkspaceIndex
			ch   string
			want string
		}{
			{"field count space", customBody("      CustField.count|"), customWS, " ", customBody("      CustField.count ")},
			{"field count semicolon", customBody("      CustField.count|"), customWS, ";", customBody("      CustField.count;")},
			{"field next space", customBody("      CustField.next|"), customWS, " ", customBody("      CustField.next ")},
			{"dotnet count", customBody("      Dn.count|"), customWS, " ", customBody("      Dn.count ")},
			{"dotnet findfirst", customBody("      Dn.findfirst|"), customWS, " ", customBody("      Dn.findfirst ")},
			{"custom table proc count", customBody("      CustProc.count|"), customWS, " ", customBody("      CustProc.count ")},
			{"custom table proc Count", customBody("      CustProc.Count|"), customWS, " ", customBody("      CustProc.Count ")},
			{"custom codeunit proc run", customBody("      Cu.run|"), customWS, " ", customBody("      Cu.run ")},
			{"required arg setrange", onTypeDefaultProc("      Cust.setrange|"), ws, " ", onTypeDefaultProc("      Cust.setrange ")},
			{"required arg get", onTypeDefaultProc("      Cust.get|"), ws, " ", onTypeDefaultProc("      Cust.get ")},
			{"assignment colon", onTypeDefaultProc("      Cust.count|"), ws, ":", onTypeDefaultProc("      Cust.count:")},
			{"assignment space before assign", onTypeDefaultProc("      Cust.count|:= 1"), ws, " ", onTypeDefaultProc("      Cust.count := 1")},
			{"assignment semicolon", onTypeDefaultProc("      Cust.count := 1|"), ws, ";", onTypeDefaultProc("      Cust.count := 1;")},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				edits := runOnTypeBodyCase(t, cfg, tc.ws, "\n", tc.body, tc.ch, tc.want)
				if len(edits) != 0 {
					t.Fatalf("got %d edits, want 0: %+v", len(edits), edits)
				}
			})
		}
	})
}

func TestFormatOnTypeUnclosedTrigger(t *testing.T) {
	cfg := onTypeConfig()
	ws := onTypeWorkspace(t, cfg)

	run := func(t *testing.T, tpl, ch, insert, want string) []TextEdit {
		t.Helper()
		markerIdx := strings.Index(tpl, "|")
		if markerIdx < 0 {
			t.Fatal("marker missing")
		}
		raw := tpl[:markerIdx] + insert + tpl[markerIdx+1:]
		obj, err := objectfile.Parse([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		edits := FormatOnType(obj, markerIdx+len(insert), ch, cfg, ws)
		validateOnTypeEdits(t, raw, edits)
		out := string(ApplyTextEditsBytes([]byte(raw), edits))
		if out != want {
			t.Fatalf("output mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", out, want)
		}
		return edits
	}

	propertiesHeader := `OBJECT Codeunit 50001 OnType Unclosed Trigger
{
  OBJECT-PROPERTIES
  {
    Date=21.11.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
`
	codeTail := `  }
  CODE
  {
  }
}
`
	t.Run("properties newline on unclosed begin", func(t *testing.T) {
		tpl := propertiesHeader + `    OnRun=BEGIN
            IF TRUE THEN
              begin|
` + codeTail
		want := propertiesHeader + `    OnRun=BEGIN
            IF TRUE THEN
              BEGIN
                
` + codeTail
		edits := run(t, tpl, "\n", "\n", want)
		if len(edits) != 2 {
			t.Fatalf("got %d edits, want 2: %+v", len(edits), edits)
		}
	})

	t.Run("properties token inside unclosed begin", func(t *testing.T) {
		tpl := propertiesHeader + `    OnRun=BEGIN
            IF TRUE THEN
              BEGIN
                if|
  }
  CODE
  {
  }
}
`
		want := propertiesHeader + `    OnRun=BEGIN
            IF TRUE THEN
              BEGIN
                IF 
  }
  CODE
  {
  }
}
`
		edits := run(t, tpl, " ", " ", want)
		if len(edits) != 1 {
			t.Fatalf("got %d edits, want 1: %+v", len(edits), edits)
		}
	})

	fieldsHeader := `OBJECT Table 50001 OnType Unclosed Field Trigger
{
  OBJECT-PROPERTIES
  {
    Date=21.11.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  FIELDS
  {
`
	fieldsTail := `  }
  KEYS
  {
    {    ;No.                                 ;Clustered=Yes }
  }
  CODE
  {
  }
}
`
	t.Run("fields newline on unclosed begin", func(t *testing.T) {
		tpl := fieldsHeader + `    { 1   ;   ;No. ;Code20 ;
      OnValidate=BEGIN
        IF TRUE THEN
          begin|
    }
` + fieldsTail
		want := fieldsHeader + `    { 1   ;   ;No. ;Code20 ;
      OnValidate=BEGIN
        IF TRUE THEN
          BEGIN
            
    }
` + fieldsTail
		edits := run(t, tpl, "\n", "\n", want)
		if len(edits) != 2 {
			t.Fatalf("got %d edits, want 2: %+v", len(edits), edits)
		}
	})

	t.Run("fields inline trigger token", func(t *testing.T) {
		tpl := fieldsHeader + `    { 1   ;   ;No. ;Code20 ;OnValidate=BEGIN
      IF TRUE THEN
        if|
    }
` + fieldsTail
		want := fieldsHeader + `    { 1   ;   ;No. ;Code20 ;OnValidate=BEGIN
      IF TRUE THEN
        IF 
    }
` + fieldsTail
		edits := run(t, tpl, " ", " ", want)
		if len(edits) != 1 {
			t.Fatalf("got %d edits, want 1: %+v", len(edits), edits)
		}
	})

	t.Run("fields var begin unclosed token", func(t *testing.T) {
		tpl := fieldsHeader + `    { 1   ;   ;No. ;Code20 ;
      OnValidate=VAR
            X@1000 : Integer;
          BEGIN
            IF TRUE THEN
              if|
    }
` + fieldsTail
		want := fieldsHeader + `    { 1   ;   ;No. ;Code20 ;
      OnValidate=VAR
            X@1000 : Integer;
          BEGIN
            IF TRUE THEN
              IF 
    }
` + fieldsTail
		edits := run(t, tpl, " ", " ", want)
		if len(edits) != 1 {
			t.Fatalf("got %d edits, want 1: %+v", len(edits), edits)
		}
	})

	controlsHeader := `OBJECT Page 50002 OnType Unclosed Action
{
  OBJECT-PROPERTIES
  {
    Date=21.11.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CONTROLS
  {
`
	controlsTail := `  }
  CODE
  {
  }
}
`
	t.Run("controls unclosed begin token", func(t *testing.T) {
		tpl := controlsHeader + `    { 1   ;Container ;0 ;0 ;0 ;0 ;OnAction=BEGIN
            IF TRUE THEN
              if|
    }
` + controlsTail
		want := controlsHeader + `    { 1   ;Container ;0 ;0 ;0 ;0 ;OnAction=BEGIN
            IF TRUE THEN
              IF 
    }
` + controlsTail
		edits := run(t, tpl, " ", " ", want)
		if len(edits) != 1 {
			t.Fatalf("got %d edits, want 1: %+v", len(edits), edits)
		}
	})

	t.Run("controls unclosed begin newline", func(t *testing.T) {
		tpl := controlsHeader + `    { 1   ;Container ;0 ;0 ;0 ;0 ;OnAction=BEGIN
            IF TRUE THEN
              begin|
    }
` + controlsTail
		want := controlsHeader + `    { 1   ;Container ;0 ;0 ;0 ;0 ;OnAction=BEGIN
            IF TRUE THEN
              BEGIN
                
    }
` + controlsTail
		edits := run(t, tpl, "\n", "\n", want)
		if len(edits) != 2 {
			t.Fatalf("got %d edits, want 2: %+v", len(edits), edits)
		}
	})

	t.Run("negative property after closed trigger", func(t *testing.T) {
		tpl := propertiesHeader + `    OnRun=BEGIN
      x := 1;
    END;
    Description=if begin|
  }
  CODE
  {
  }
}
`
		want := tpl[:strings.Index(tpl, "|")] + " " + tpl[strings.Index(tpl, "|")+1:]
		edits := run(t, tpl, " ", " ", want)
		if len(edits) != 0 {
			t.Fatalf("got %d edits, want 0: %+v", len(edits), edits)
		}
	})

	t.Run("negative field property after closed trigger", func(t *testing.T) {
		tpl := fieldsHeader + `    { 1   ;   ;No. ;Code20 ;OnValidate=BEGIN
            x := 1;
          END; Description=if|
    }
` + fieldsTail
		want := tpl[:strings.Index(tpl, "|")] + " " + tpl[strings.Index(tpl, "|")+1:]
		edits := run(t, tpl, " ", " ", want)
		if len(edits) != 0 {
			t.Fatalf("got %d edits, want 0: %+v", len(edits), edits)
		}
	})

	t.Run("negative bracket value with trigger-like text", func(t *testing.T) {
		tpl := propertiesHeader + `    CaptionML=[ENU=OnRun=BEGIN if true|]
` + codeTail
		want := tpl[:strings.Index(tpl, "|")] + " " + tpl[strings.Index(tpl, "|")+1:]
		edits := run(t, tpl, " ", " ", want)
		if len(edits) != 0 {
			t.Fatalf("got %d edits, want 0: %+v", len(edits), edits)
		}
	})

	t.Run("negative plain properties", func(t *testing.T) {
		tpl := propertiesHeader + `    Permissions=if|;
` + codeTail
		want := tpl[:strings.Index(tpl, "|")] + " " + tpl[strings.Index(tpl, "|")+1:]
		edits := run(t, tpl, " ", " ", want)
		if len(edits) != 0 {
			t.Fatalf("got %d edits, want 0: %+v", len(edits), edits)
		}
	})
}
