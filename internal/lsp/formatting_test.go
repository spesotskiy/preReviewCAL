package lsp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/rules"
)

var formattingEncodings = []PositionEncoding{PositionEncodingUTF16, PositionEncodingUTF8}

// formattingRangeDoc has a messy trigger and three messy procedures, one of
// which (ProcB) is used by the range tests.
const formattingRangeDoc = `OBJECT Codeunit 50300 Range Sample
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
            RunL@1000 : Integer;
          BEGIN
        RunL:=1;
          END;

  }
  CODE
  {
    PROCEDURE ProcA@1();
    VAR
        LocA@1000 : Integer;
    BEGIN
    LocA:=1;
          IF LocA>0 THEN
    LocA:=2;
    END;

    PROCEDURE ProcB@2();
    BEGIN
        ProcA;
          ProcA;
    END;

    PROCEDURE ProcC@3();
    BEGIN
      ProcB;
    END;

    BEGIN
    {
      Documentation
    }
    END.
  }
}
`

// formattingCommentedDoc contains commented-out code that CAL035 removes and
// that formatting must keep.
const formattingCommentedDoc = `OBJECT Codeunit 50200 Commented Code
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
    PROCEDURE Demo@1();
    VAR
        TotalL@1000 : Integer;
    BEGIN
        TotalL:=1;
        // DeadCode();
        {
        TotalL:=TotalL+1;
        }
    END;

    BEGIN
    END.
  }
}
`

func formattingTestServer(t *testing.T, uri, text string, enc PositionEncoding, cfg *config.Config) *Server {
	t.Helper()
	s := NewServer(io.Discard, nil)
	s.registerFormatting()
	s.encoding = enc
	s.SetConfigLoader(func(string, string) (LoadedConfig, error) {
		lspCfg := config.DefaultLSP()
		if cfg != nil {
			lspCfg = cfg.LSP
		}
		return LoadedConfig{Config: cfg, LSP: lspCfg}, nil
	})
	s.Documents().Open(uri, "cal", 1, text)
	return s
}

func fullFileFormattingServer(t *testing.T, uri, text string, enc PositionEncoding) *Server {
	t.Helper()
	cfg := config.Default()
	cfg.LSP.FixScope = config.LSPFixScopeFile
	return formattingTestServer(t, uri, text, enc, cfg)
}

// formattingEdits sends a formatting request (whole document when rng is nil)
// through the request handler and returns the edits.
func formattingEdits(t *testing.T, s *Server, uri string, rng *Range) []FormattingTextEdit {
	t.Helper()
	var res any
	var err error
	options := FormattingOptions{TabSize: 4, InsertSpaces: true}
	if rng == nil {
		params, _ := json.Marshal(DocumentFormattingParams{TextDocument: TextDocumentIdentifier{URI: uri}, Options: options})
		res, err = s.handleFormatting(context.Background(), params)
	} else {
		params, _ := json.Marshal(DocumentRangeFormattingParams{TextDocument: TextDocumentIdentifier{URI: uri}, Range: *rng, Options: options})
		res, err = s.handleRangeFormatting(context.Background(), params)
	}
	if err != nil {
		t.Fatalf("formatting request: %v", err)
	}
	edits, ok := res.([]FormattingTextEdit)
	if !ok || edits == nil {
		t.Fatalf("formatting result = %T, want non-nil []FormattingTextEdit", res)
	}
	return edits
}

// formattingApply applies LSP edits to text. Ranges refer to the original text
// and the edits must be in ascending order without overlaps.
func formattingApply(t *testing.T, text string, edits []FormattingTextEdit, enc PositionEncoding) string {
	t.Helper()
	conv := NewConverter(text, enc)
	var b strings.Builder
	prev := 0
	for _, e := range edits {
		start := conv.PositionToOffset(e.Range.Start)
		end := conv.PositionToOffset(e.Range.End)
		if start < prev || end < start {
			t.Fatalf("edit %d..%d overlaps previous end %d or is inverted", start, end, prev)
		}
		b.WriteString(text[prev:start])
		b.WriteString(e.NewText)
		prev = end
	}
	b.WriteString(text[prev:])
	return b.String()
}

// formattingReferenceWithout runs the rule pipeline with only the format rules
// of the registry enabled (the selection of `fix --only <format codes>`),
// except the rule drop.
func formattingReferenceWithout(t *testing.T, text, drop string) string {
	t.Helper()
	var codes []string
	for _, meta := range config.AllRuleMeta() {
		if meta.Category == config.CategoryFormat && meta.ID != drop {
			codes = append(codes, meta.ID)
		}
	}
	cfg := config.Default()
	if err := cfg.ApplyRuleFilter(codes, nil); err != nil {
		t.Fatalf("apply rule filter: %v", err)
	}
	res, err := rules.Process([]byte(text), cfg, nil)
	if err != nil {
		t.Fatalf("reference process: %v", err)
	}
	return string(res.Output)
}

func formattingReference(t *testing.T, text string) string {
	t.Helper()
	return formattingReferenceWithout(t, text, "")
}

// formattingBlock returns the line containing marker and the first later line
// whose trimmed text is "END;" (both inclusive, 0-based).
func formattingBlock(t *testing.T, lines []string, marker string) (int, int) {
	t.Helper()
	start := -1
	for i, l := range lines {
		if start < 0 {
			if strings.Contains(l, marker) {
				start = i
			}
			continue
		}
		if strings.TrimSpace(l) == "END;" {
			return start, i
		}
	}
	t.Fatalf("block %q not found", marker)
	return 0, 0
}

// formattingManyProcedures builds a codeunit with n procedures, each with a
// local variable and two statements that use the unique name TotalNN.
func formattingManyProcedures(n int) string {
	var b strings.Builder
	b.WriteString("OBJECT Codeunit 50400 Many Procedures\n{\n  OBJECT-PROPERTIES\n  {\n    Date=21.11.26;\n    Time=12:00:00;\n    Modified=Yes;\n    Version List=TEST;\n  }\n  PROPERTIES\n  {\n  }\n  CODE\n  {\n")
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "    PROCEDURE Proc%02d@%d();\n    VAR\n        Total%02d@1000 : Integer;\n    BEGIN\n    Total%02d:=%d;\n          Total%02d:=Total%02d+1;\n    END;\n\n", i, i, i, i, i, i, i)
	}
	b.WriteString("    BEGIN\n    END.\n  }\n}\n")
	return b.String()
}

func formattingWire(t *testing.T, c *testClient) []FormattingTextEdit {
	t.Helper()
	m := c.recv()
	if m.Error != nil {
		t.Fatalf("formatting response error: %+v", m.Error)
	}
	if string(m.Result) == "null" {
		t.Fatalf("formatting result is JSON null, want an array")
	}
	var edits []FormattingTextEdit
	if err := json.Unmarshal(m.Result, &edits); err != nil {
		t.Fatalf("decode formatting result %s: %v", m.Result, err)
	}
	return edits
}

func TestFormattingMatchesFormatOnlyRules(t *testing.T) {
	cal030 := filepath.Join(repoRoot(t), "testdata", "cases", "cal030_034_formatting", "input", "c50030 - Formatting Guidelines.txt")
	fixtures := []struct {
		name, path string
	}{
		{"cal030_034", cal030},
		{"all_rules", fixturePath(t)},
	}
	for _, fx := range fixtures {
		data, err := os.ReadFile(fx.path)
		if err != nil {
			t.Fatalf("read %s: %v", fx.name, err)
		}
		lf := strings.ReplaceAll(string(data), "\r\n", "\n")
		variants := []struct {
			name, text string
		}{
			{"lf", lf},
			{"crlf", strings.ReplaceAll(lf, "\n", "\r\n")},
			{"bom", "\uFEFF" + lf},
		}
		for _, v := range variants {
			for _, enc := range formattingEncodings {
				t.Run(fx.name+"/"+v.name+"/"+string(enc), func(t *testing.T) {
					uri := PathToFileURI(fx.path)
					s := fullFileFormattingServer(t, uri, v.text, enc)
					got := formattingApply(t, v.text, formattingEdits(t, s, uri, nil), enc)
					want := formattingReference(t, v.text)
					if got != want {
						t.Fatalf("formatting differs from format-only rules\n got: %q\nwant: %q", got, want)
					}
					if got == v.text {
						t.Fatal("fixture was not changed by formatting")
					}
					s.Documents().Open(uri, "cal", 2, got)
					if n := len(formattingEdits(t, s, uri, nil)); n != 0 {
						t.Fatalf("formatted text still gets %d edits", n)
					}
				})
			}
		}
	}
}

func TestFormattingProcedureSeparators(t *testing.T) {
	const uri = "untitled:GetSome"
	const before = "OBJECT Codeunit 50100 Sample\n{\n  CODE\n  {\n    PROCEDURE First@1();\n    BEGIN\n    END;\n"
	const header = "    PROCEDURE GetSome@1470001(VAR Flag@1000 : Boolean) : Boolean;\n"
	const body = "    BEGIN\n    END;\n"
	const after = "    PROCEDURE CheckVendAgrmt@1210000(GenJnlLine2@1210001 : Record 81;VendNo@1210003 : Code[20]);\n" + body + "  }\n}\n"
	const enc = PositionEncodingUTF16
	for _, tc := range []struct {
		name, left, right, decl, inputBody, next string
	}{
		{"missing both", "", "", header, body, after},
		{"existing both", "\n", "\n", header, "    BEGIN\n      \n    END;\n", after},
		{"missing after", "\n", "", header, body, "    [Test]\n" + after},
		{"missing before", "", "\n", "    [TryFunction]\n" + header, body, after},
	} {
		for _, eol := range onTypeEOLs {
			t.Run(tc.name+"/"+eol.name, func(t *testing.T) {
				convert := func(s string) string { return strings.ReplaceAll(s, "\n", eol.eol) }
				src := convert(before + tc.left + tc.decl + tc.inputBody + tc.right + tc.next)
				want := convert(before + "\n" + tc.decl + body + "\n" + tc.next)
				s := fullFileFormattingServer(t, uri, src, enc)
				got := formattingApply(t, src, formattingEdits(t, s, uri, nil), enc)
				if got != want {
					t.Fatalf("got %q\nwant %q", got, want)
				}
				s.Documents().Open(uri, "cal", 2, got)
				if edits := formattingEdits(t, s, uri, nil); len(edits) != 0 {
					t.Fatalf("second formatting produced edits: %+v", edits)
				}
			})
		}
	}

	comment := strings.TrimSuffix(before, "\n") + " { comment\n    } " + after
	if edits := formattingEdits(t, fullFileFormattingServer(t, uri, comment, enc), uri, nil); len(edits) != 0 {
		t.Errorf("unexpected edits inside a block comment: %+v", edits)
	}

	// In diff mode both neighbours are unchanged. Keep another old pair intact.
	const old = "    PROCEDURE Legacy@2();\n" + body
	const base = before + old + "\n" + after
	const src = before + old + header + body + after
	const want = before + old + "\n" + header + body + "\n" + after
	cfg := config.Default()
	s := formattingTestServer(t, uri, base, enc, cfg)
	changeDiffScopeDoc(t, s, uri, src, 2)
	if got := formattingApply(t, src, formattingEdits(t, s, uri, nil), enc); got != want {
		t.Errorf("diff formatting got %q\nwant %q", got, want)
	}
	cfg.SetRuleEnabled(config.RuleBlankLinesAndSemicols, false)
	if edits := formattingEdits(t, s, uri, nil); len(edits) != 0 {
		t.Errorf("CAL034 disabled: %+v", edits)
	}
}

func TestFormattingKeepsCommentedOutCode(t *testing.T) {
	ref, err := rules.Process([]byte(formattingCommentedDoc), config.Default(), nil)
	if err != nil {
		t.Fatalf("default process: %v", err)
	}
	if strings.Contains(string(ref.Output), "// DeadCode();") {
		t.Fatal("premise: default rules should remove the commented-out code")
	}

	uri := PathToFileURI(filepath.Join(t.TempDir(), "c50200 - Commented Code.txt"))
	for _, enc := range formattingEncodings {
		t.Run(string(enc), func(t *testing.T) {
			s := fullFileFormattingServer(t, uri, formattingCommentedDoc, enc)
			got := formattingApply(t, formattingCommentedDoc, formattingEdits(t, s, uri, nil), enc)
			if got == formattingCommentedDoc {
				t.Fatal("formatting should change the indentation of the procedure")
			}
			for _, keep := range []string{"// DeadCode();", "TotalL:=TotalL+1;"} {
				if !strings.Contains(got, keep) {
					t.Fatalf("formatting removed %q:\n%s", keep, got)
				}
			}
			if want := formattingReference(t, formattingCommentedDoc); got != want {
				t.Fatalf("formatting differs from format-only rules\n got: %q\nwant: %q", got, want)
			}
		})
	}
}

func TestFormattingEditsAreMinimal(t *testing.T) {
	uri := PathToFileURI(filepath.Join(t.TempDir(), "c50400 - Many Procedures.txt"))
	messy := formattingManyProcedures(10)
	enc := PositionEncodingUTF8
	s := fullFileFormattingServer(t, uri, messy, enc)
	formatted := formattingApply(t, messy, formattingEdits(t, s, uri, nil), enc)
	if formatted == messy {
		t.Fatal("generated codeunit was not changed by formatting")
	}

	s.Documents().Open(uri, "cal", 2, formatted)
	if n := len(formattingEdits(t, s, uri, nil)); n != 0 {
		t.Fatalf("already formatted codeunit gets %d edits", n)
	}

	lines := strings.Split(formatted, "\n")
	target := -1
	for i, l := range lines {
		if strings.Contains(l, "Total05") && strings.Contains(l, ":=") {
			target = i
			break
		}
	}
	if target < 0 {
		t.Fatal("statement for Total05 not found")
	}
	perturbed := append([]string(nil), lines...)
	perturbed[target] = "  " + perturbed[target]
	text := strings.Join(perturbed, "\n")

	s.Documents().Open(uri, "cal", 3, text)
	edits := formattingEdits(t, s, uri, nil)
	if len(edits) != 1 {
		t.Fatalf("got %d edits, want 1: %+v", len(edits), edits)
	}
	want := FormattingTextEdit{
		Range:   Range{Start: Position{Line: target}, End: Position{Line: target + 1}},
		NewText: lines[target] + "\n",
	}
	if edits[0] != want {
		t.Fatalf("edit = %+v, want %+v", edits[0], want)
	}
	if got := formattingApply(t, text, edits, enc); got != formatted {
		t.Fatal("applying the single edit does not restore the formatted text")
	}
}

func TestRangeFormattingTouchesOnlyIntersectingUnits(t *testing.T) {
	uri := PathToFileURI(filepath.Join(t.TempDir(), "c50300 - Range Sample.txt"))
	variants := []struct {
		name, text string
	}{
		{"lf", formattingRangeDoc},
		{"crlf", strings.ReplaceAll(formattingRangeDoc, "\n", "\r\n")},
		{"bom", "\uFEFF" + formattingRangeDoc},
	}
	units := []struct {
		name, marker string
		caret        bool
	}{
		{"ProcB", "PROCEDURE ProcB@2", false},
		{"ProcB caret", "PROCEDURE ProcB@2", true},
		{"OnRun", "OnRun=VAR", false},
	}
	for _, v := range variants {
		for _, enc := range formattingEncodings {
			s := fullFileFormattingServer(t, uri, v.text, enc)
			whole := formattingApply(t, v.text, formattingEdits(t, s, uri, nil), enc)
			wholeLines := strings.Split(whole, "\n")
			lines := strings.Split(v.text, "\n")

			for _, u := range units {
				t.Run(v.name+"/"+string(enc)+"/"+u.name, func(t *testing.T) {
					start, end := formattingBlock(t, lines, u.marker)
					rng := Range{Start: Position{Line: start}, End: Position{Line: end + 1}}
					if u.caret {
						rng = Range{Start: Position{Line: start, Character: 2}, End: Position{Line: start, Character: 2}}
					}
					edits := formattingEdits(t, s, uri, &rng)
					if len(edits) == 0 {
						t.Fatal("no edits inside the requested unit")
					}
					for _, e := range edits {
						if e.Range.Start.Line < start || e.Range.End.Line > end+1 {
							t.Fatalf("edit %+v lies outside the unit lines %d..%d", e.Range, start, end)
						}
					}
					got := formattingApply(t, v.text, edits, enc)
					gotLines := strings.Split(got, "\n")
					suffix := len(lines) - end - 1
					if len(gotLines) < start+suffix {
						t.Fatalf("result has %d lines, too short for the unchanged text", len(gotLines))
					}
					if strings.Join(gotLines[:start], "\n") != strings.Join(lines[:start], "\n") {
						t.Fatal("text before the unit changed")
					}
					if strings.Join(gotLines[len(gotLines)-suffix:], "\n") != strings.Join(lines[end+1:], "\n") {
						t.Fatal("text after the unit changed")
					}
					if u.caret {
						return
					}
					ws, we := formattingBlock(t, wholeLines, u.marker)
					gotMid := strings.Join(gotLines[start:len(gotLines)-suffix], "\n")
					wantMid := strings.Join(wholeLines[ws:we+1], "\n")
					if gotMid != wantMid {
						t.Fatalf("unit differs from whole-document formatting\n got: %q\nwant: %q", gotMid, wantMid)
					}
				})
			}

			t.Run(v.name+"/"+string(enc)+"/outside code", func(t *testing.T) {
				rng := Range{Start: Position{Line: 0}, End: Position{Line: 3}}
				if edits := formattingEdits(t, s, uri, &rng); len(edits) != 0 {
					t.Fatalf("range outside code got %d edits", len(edits))
				}
			})
		}
	}
}

func TestFormattingNoOpCases(t *testing.T) {
	uri := PathToFileURI(filepath.Join(t.TempDir(), "c50300 - Range Sample.txt"))
	enc := PositionEncodingUTF16

	s := fullFileFormattingServer(t, uri, formattingRangeDoc, enc)
	formatted := formattingApply(t, formattingRangeDoc, formattingEdits(t, s, uri, nil), enc)
	s.Documents().Open(uri, "cal", 2, formatted)
	if edits := formattingEdits(t, s, uri, nil); len(edits) != 0 {
		t.Fatalf("already formatted document got %d edits", len(edits))
	}
	lines := strings.Split(formatted, "\n")
	start, end := formattingBlock(t, lines, "PROCEDURE ProcB@2")
	rng := Range{Start: Position{Line: start}, End: Position{Line: end + 1}}
	if edits := formattingEdits(t, s, uri, &rng); len(edits) != 0 {
		t.Fatalf("already formatted unit got %d edits", len(edits))
	}

	for _, text := range []string{"", "this is not a C/AL object\n", "OBJECT Codeunit 50001\n{\n  CODE\n  {\n"} {
		s.Documents().Open(uri, "cal", 3, text)
		if edits := formattingEdits(t, s, uri, nil); len(edits) != 0 {
			t.Fatalf("unparseable %q got %d edits", text, len(edits))
		}
		full := Range{Start: Position{}, End: Position{Line: 100}}
		if edits := formattingEdits(t, s, uri, &full); len(edits) != 0 {
			t.Fatalf("unparseable %q range got %d edits", text, len(edits))
		}
	}

	other := PathToFileURI(filepath.Join(t.TempDir(), "not-open.txt"))
	if edits := formattingEdits(t, s, other, nil); len(edits) != 0 {
		t.Fatalf("document that is not open got %d edits", len(edits))
	}
}

func TestFormattingRespectsDisabledFormatRule(t *testing.T) {
	uri := PathToFileURI(filepath.Join(t.TempDir(), "c50300 - Range Sample.txt"))
	enc := PositionEncodingUTF8
	cfg := config.Default()
	cfg.SetRuleEnabled(config.RuleIndentation, false)
	cfg.LSP.FixScope = config.LSPFixScopeFile
	s := formattingTestServer(t, uri, formattingRangeDoc, enc, cfg)

	got := formattingApply(t, formattingRangeDoc, formattingEdits(t, s, uri, nil), enc)
	want := formattingReferenceWithout(t, formattingRangeDoc, config.RuleIndentation)
	if got != want {
		t.Fatalf("result with CAL030 disabled differs from format rules without CAL030\n got: %q\nwant: %q", got, want)
	}
	if got == formattingReference(t, formattingRangeDoc) {
		t.Fatal("disabling CAL030 should change the result")
	}
}

func TestFormattingEndToEndOverPipe(t *testing.T) {
	uri := PathToFileURI(filepath.Join(t.TempDir(), "c50300 - Range Sample.txt"))
	text := formattingRangeDoc
	c := startServer(t, func(s *Server) {
		s.registerFormatting()
		s.SetConfigLoader(func(string, string) (LoadedConfig, error) {
			return LoadedConfig{Config: config.Default(), LSP: config.DefaultLSP()}, nil
		})
	})
	res := initializeServer(t, c, []string{"utf-8", "utf-16"}, "", map[string]any{"fixScope": "file"})
	if res.Capabilities.PositionEncoding != PositionEncodingUTF8 {
		t.Fatalf("positionEncoding = %q, want utf-8", res.Capabilities.PositionEncoding)
	}
	c.notify("textDocument/didOpen", map[string]any{
		"textDocument": map[string]any{"uri": uri, "languageId": "cal", "version": 1, "text": text},
	})
	recvPublish(t, c)

	options := map[string]any{"tabSize": 4, "insertSpaces": true}
	c.request(2, "textDocument/formatting", map[string]any{
		"textDocument": map[string]any{"uri": uri},
		"options":      options,
	})
	edits := formattingWire(t, c)
	if got := formattingApply(t, text, edits, PositionEncodingUTF8); got != formattingReference(t, text) {
		t.Fatalf("formatting over the pipe differs from format-only rules\n got: %q", got)
	}

	lines := strings.Split(text, "\n")
	start, end := formattingBlock(t, lines, "PROCEDURE ProcB@2")
	c.request(3, "textDocument/rangeFormatting", map[string]any{
		"textDocument": map[string]any{"uri": uri},
		"range": map[string]any{
			"start": map[string]int{"line": start, "character": 0},
			"end":   map[string]int{"line": end + 1, "character": 0},
		},
		"options": options,
	})
	rangeEdits := formattingWire(t, c)
	if len(rangeEdits) == 0 {
		t.Fatal("range formatting returned no edits for ProcB")
	}
	for _, e := range rangeEdits {
		if e.Range.Start.Line < start || e.Range.End.Line > end+1 {
			t.Fatalf("range edit %+v lies outside ProcB", e.Range)
		}
	}

	c.shutdown(4)
	c.notify("exit", nil)
	if code := c.waitExit(); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
}

func TestFormattingAssertErrorInlineBeginEnd(t *testing.T) {
	uri := "file:///tmp/asserterror_fmt.txt"
	text := "OBJECT Codeunit 50210 AssertError Format\r\n" +
		"{\r\n" +
		"  OBJECT-PROPERTIES\r\n" +
		"  {\r\n" +
		"    Date=25.12.26;\r\n" +
		"    Time=12:00:00;\r\n" +
		"    Modified=Yes;\r\n" +
		"    Version List=TEST;\r\n" +
		"  }\r\n" +
		"  PROPERTIES\r\n" +
		"  {\r\n" +
		"  }\r\n" +
		"  CODE\r\n" +
		"  {\r\n" +
		"    PROCEDURE TestAssert@1();\r\n" +
		"    VAR\r\n" +
		"      GenJnlLine@1000 : Record 81;\r\n" +
		"      PayrollLedgerEntry@1001 : Record 50000;\r\n" +
		"    BEGIN\r\n" +
		"      IF GenJnlLine.\"Payroll Ledger Entry No.\" <> 0 THEN BEGIN\r\n" +
		"        PayrollLedgerEntry.GET(GenJnlLine.\"Payroll Ledger Entry No.\");\r\n" +
		"        IF PayrollLedgerEntry.\"Action Start Date\" < PayrollLedgerEntry.\"Period End Date\" THEN BEGIN\r\n" +
		"          PayrollLedgerEntry.\"Future Period Vacation Posted\" := TRUE;\r\n" +
		"          ASSERTERROR BEGIN PayrollLedgerEntry.MODIFY; END\r\n" +
		"        END;\r\n" +
		"      END;\r\n" +
		"    END;\r\n" +
		"\r\n" +
		"    BEGIN\r\n" +
		"    END.\r\n" +
		"  }\r\n" +
		"}\r\n"

	srv := fullFileFormattingServer(t, uri, text, PositionEncodingUTF16)
	edits := formattingEdits(t, srv, uri, nil)
	if len(edits) == 0 {
		t.Fatal("expected formatting edits for inline ASSERTERROR BEGIN ... END")
	}
	got := formattingApply(t, text, edits, PositionEncodingUTF16)
	want := strings.Replace(text,
		"          ASSERTERROR BEGIN PayrollLedgerEntry.MODIFY; END\r\n",
		"          ASSERTERROR BEGIN\r\n            PayrollLedgerEntry.MODIFY;\r\n          END\r\n",
		1,
	)
	if got != want {
		t.Fatalf("formatted document mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", got, want)
	}

	// Second pass must be a no-op (idempotent).
	srv.Documents().Open(uri, "cal", 2, got)
	if edits2 := formattingEdits(t, srv, uri, nil); len(edits2) != 0 {
		t.Fatalf("expected 0 edits on second formatting pass, got %+v", edits2)
	}
}

// Three BEGIN and four END (the ASSERTERROR BEGIN was removed): Shift+Alt+F must
// not touch the procedure, so no END escapes it and the document is left as is.
func TestFormattingStrayEndProcedureIsNoOp(t *testing.T) {
	uri := "file:///tmp/stray_end_fmt.txt"
	text := "OBJECT Codeunit 50220 Stray End Format\r\n" +
		"{\r\n" +
		"  OBJECT-PROPERTIES\r\n" +
		"  {\r\n" +
		"    Date=25.12.26;\r\n" +
		"    Time=12:00:00;\r\n" +
		"    Modified=Yes;\r\n" +
		"    Version List=TEST;\r\n" +
		"  }\r\n" +
		"  PROPERTIES\r\n" +
		"  {\r\n" +
		"  }\r\n" +
		"  CODE\r\n" +
		"  {\r\n" +
		"    PROCEDURE Test@1();\r\n" +
		"    BEGIN\r\n" +
		"      IF GenJnlLine.\"Payroll Ledger Entry No.\" <> 0 THEN BEGIN\r\n" +
		"        PayrollLedgerEntry.GET(GenJnlLine.\"Payroll Ledger Entry No.\");\r\n" +
		"        IF PayrollLedgerEntry.\"Action Start Date\" < PayrollLedgerEntry.\"Period End Date\" THEN BEGIN\r\n" +
		"          PayrollLedgerEntry.\"Future Period Vacation Posted\" := TRUE;\r\n" +
		"          ASSERTERROR\r\n" +
		"            PayrollLedgerEntry.MODIFY;\r\n" +
		"          END\r\n" +
		"        END;\r\n" +
		"      END;\r\n" +
		"    END;\r\n" +
		"\r\n" +
		"    BEGIN\r\n" +
		"    END.\r\n" +
		"  }\r\n" +
		"}\r\n"

	srv := fullFileFormattingServer(t, uri, text, PositionEncodingUTF16)
	edits := formattingEdits(t, srv, uri, nil)
	if len(edits) != 0 {
		t.Fatalf("expected 0 edits for a procedure with a stray END, got %+v\n--- TEXT ---\n%s", edits, formattingApply(t, text, edits, PositionEncodingUTF16))
	}
}

// After the stray END is paired (three BEGIN and three END), formatting must indent
// every statement of the procedure at BEGIN + indentSize (column 6) or deeper and be
// idempotent.
func TestFormattingPairedAssertErrorBlockIndentFloor(t *testing.T) {
	uri := "file:///tmp/paired_assert_fmt.txt"
	text := "OBJECT Codeunit 50221 Paired Assert Format\r\n" +
		"{\r\n" +
		"  OBJECT-PROPERTIES\r\n" +
		"  {\r\n" +
		"    Date=25.12.26;\r\n" +
		"    Time=12:00:00;\r\n" +
		"    Modified=Yes;\r\n" +
		"    Version List=TEST;\r\n" +
		"  }\r\n" +
		"  PROPERTIES\r\n" +
		"  {\r\n" +
		"  }\r\n" +
		"  CODE\r\n" +
		"  {\r\n" +
		"    PROCEDURE TestAssert@1();\r\n" +
		"    BEGIN\r\n" +
		"    IF GenJnlLine.\"Payroll Ledger Entry No.\" <> 0 THEN BEGIN\r\n" +
		"    PayrollLedgerEntry.GET(GenJnlLine.\"Payroll Ledger Entry No.\");\r\n" +
		"          IF PayrollLedgerEntry.\"Action Start Date\" < PayrollLedgerEntry.\"Period End Date\" THEN BEGIN\r\n" +
		"    PayrollLedgerEntry.\"Future Period Vacation Posted\" := TRUE;\r\n" +
		"          ASSERTERROR\r\n" +
		"            PayrollLedgerEntry.MODIFY;\r\n" +
		"      END;\r\n" +
		"        END;\r\n" +
		"    END;\r\n" +
		"\r\n" +
		"    BEGIN\r\n" +
		"    END.\r\n" +
		"  }\r\n" +
		"}\r\n"

	srv := fullFileFormattingServer(t, uri, text, PositionEncodingUTF16)
	edits := formattingEdits(t, srv, uri, nil)
	if len(edits) == 0 {
		t.Fatal("expected formatting edits for misindented paired ASSERTERROR block")
	}
	got := formattingApply(t, text, edits, PositionEncodingUTF16)

	lines := strings.Split(got, "\r\n")
	beginIdx := -1
	for i, l := range lines {
		if l == "    PROCEDURE TestAssert@1();" {
			beginIdx = i + 2
			break
		}
	}
	if beginIdx < 0 || beginIdx >= len(lines) || lines[beginIdx-1] != "    BEGIN" {
		t.Fatalf("procedure BEGIN not found in formatted document:\n%s", got)
	}
	for i := beginIdx; i < len(lines) && lines[i] != "    END;"; i++ {
		trimmed := strings.TrimSpace(lines[i])
		if trimmed == "" {
			continue
		}
		if indent := len(lines[i]) - len(strings.TrimLeft(lines[i], " ")); indent < 6 {
			t.Fatalf("line %d left of BEGIN + indentSize (%d < 6): %q\n--- GOT ---\n%s", i+1, indent, lines[i], got)
		}
	}

	srv.Documents().Open(uri, "cal", 2, got)
	if edits2 := formattingEdits(t, srv, uri, nil); len(edits2) != 0 {
		t.Fatalf("expected 0 edits on second formatting pass, got %+v", edits2)
	}
}
