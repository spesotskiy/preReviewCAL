package rules

import (
	"bytes"
	"fmt"
	"strings"
	"sync"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/objectfile"
)

const cal070Header = `OBJECT Table 50991 CAL070 Own FlowFields
{
  OBJECT-PROPERTIES
  {
    Date=18.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  FIELDS
  {
    { 1   ;   ;PK                  ;Code20         }
    { 2   ;   ;Item No.            ;Code20         }
    { 11  ;   ;Date Filter         ;Date           ;FieldClass=FlowFilter }
    { 20  ;   ;Balance             ;Decimal        ;FieldClass=FlowField;SumByField=PK }
    { 21  ;   ;Balance (LCY)       ;Decimal        ;FieldClass=FlowField;SumByField=PK }
  }
  KEYS
  {
    {    ;PK                                      ;Clustered=Yes }
  }
  CODE
  {
    VAR
      CustomerL@1000 : Record 50991;
      UnknownL@1001 : Record 99999;
      TotalL@1002 : Decimal;
      TextL@1003 : Code[20];

`

const cal070Footer = `    BEGIN
    END.
  }
}
`

func cal070Config() *config.Config {
	return config.Default()
}

// cal070Run parses src as a Table object and runs CAL070 directly over the
// record bodies (full-file scope), returning only CAL070 diagnostics.
func cal070Run(t *testing.T, src string, ws *objectfile.WorkspaceIndex) []Diagnostic {
	t.Helper()
	obj, err := objectfile.Parse([]byte(src))
	if err != nil {
		t.Fatalf("objectfile.Parse: %v", err)
	}
	return cal070Diags(runFlowFieldAssignCheck(obj, cal070Config(), ws, diffscope.FullFileScope()))
}

func cal070Diags(diags []Diagnostic) []Diagnostic {
	var out []Diagnostic
	for _, d := range diags {
		if d.Rule == config.RuleFlowFieldAssign {
			out = append(out, d)
		}
	}
	return out
}

func cal070Src(body string) string {
	return cal070Header + body + cal070Footer
}

// expectOneCAL070 asserts exactly one CAL070 warning for the assignment on the
// line containing needle, with the exact byte span over wantSpan (the field
// token text as written in src), SeverityWarning and Fixed=false.
func expectOneCAL070(t *testing.T, src string, diags []Diagnostic, needle, wantSpan string) {
	t.Helper()
	if len(diags) != 1 {
		t.Fatalf("expected exactly 1 CAL070 diagnostic, got %d: %+v", len(diags), diags)
	}
	d := diags[0]
	if want := mustLineOf(t, src, needle); d.Line != want {
		t.Errorf("CAL070 line = %d, want %d (line of %q)", d.Line, want, needle)
	}
	if d.Severity != SeverityWarning || d.Fixed {
		t.Errorf("CAL070 must be an unfixed warning, got %+v", d)
	}
	if d.Start < 0 || d.End < d.Start || d.End > len(src) {
		t.Fatalf("CAL070 span [%d,%d) out of range for %+v", d.Start, d.End, d)
	}
	if got := src[d.Start:d.End]; got != wantSpan {
		t.Errorf("CAL070 span text = %q, want %q (span [%d,%d))", got, wantSpan, d.Start, d.End)
	}
	if d.MessageKey != i18n.MsgCAL070FlowFieldAssign {
		t.Errorf("CAL070 MessageKey = %q, want %q", d.MessageKey, i18n.MsgCAL070FlowFieldAssign)
	}
}

func expectNoCAL070(t *testing.T, diags []Diagnostic) {
	t.Helper()
	if len(diags) != 0 {
		t.Errorf("expected 0 CAL070 diagnostics, got %+v", diags)
	}
}

func TestCAL070DirectAssign(t *testing.T) {
	src := cal070Src(`    PROCEDURE Direct@1();
    BEGIN
      CustomerL.Balance := 0;
    END;

`)
	expectOneCAL070(t, src, cal070Run(t, src, nil), `CustomerL.Balance := 0;`, "Balance")
}

func TestCAL070CompoundAssigns(t *testing.T) {
	for _, stmt := range []string{
		`CustomerL.Balance += 10;`,
		`CustomerL.Balance -= 5;`,
		`CustomerL.Balance *= 2;`,
		`CustomerL.Balance /= 2;`,
	} {
		src := cal070Src("    PROCEDURE Compound@1();\n    BEGIN\n      " + stmt + "\n    END;\n\n")
		expectOneCAL070(t, src, cal070Run(t, src, nil), stmt, "Balance")
	}
}

func TestCAL070QuotedFieldAssign(t *testing.T) {
	src := cal070Src(`    PROCEDURE Quoted@1();
    BEGIN
      CustomerL."Balance (LCY)" := 100;
    END;

`)
	expectOneCAL070(t, src, cal070Run(t, src, nil), `CustomerL."Balance (LCY)" := 100;`, `"Balance (LCY)"`)
}

func TestCAL070WithAndOwnTableAssign(t *testing.T) {
	src := cal070Src(`    PROCEDURE ViaWith@1();
    BEGIN
      WITH CustomerL DO BEGIN
        Balance := 0;
      END;
    END;

    PROCEDURE Own@2();
    BEGIN
      Balance := 42;
      Rec.Balance := 43;
    END;

`)
	diags := cal070Run(t, src, nil)
	if len(diags) != 3 {
		t.Fatalf("expected 3 CAL070 diagnostics, got %+v", diags)
	}
	if diags[0].Line != mustLineOf(t, src, "        Balance := 0;") {
		t.Errorf("WITH write line = %d", diags[0].Line)
	}
	if got := src[diags[0].Start:diags[0].End]; got != "Balance" {
		t.Errorf("WITH write span = %q", got)
	}
	if diags[1].Line != mustLineOf(t, src, "      Balance := 42;") {
		t.Errorf("own-table write line = %d", diags[1].Line)
	}
	if got := src[diags[1].Start:diags[1].End]; got != "Balance" {
		t.Errorf("own-table write span = %q", got)
	}
	if diags[2].Line != mustLineOf(t, src, "      Rec.Balance := 43;") {
		t.Errorf("Rec write line = %d", diags[2].Line)
	}
	if got := src[diags[2].Start:diags[2].End]; got != "Balance" {
		t.Errorf("Rec write span = %q", got)
	}
}

func TestCAL070MarkerDoesNotSuppress(t *testing.T) {
	for _, stmt := range []string{
		`CustomerL.Balance := 0; // LCG PSY NAV-12345 18.12.26 <<`,
		`CustomerL.Balance := 0; // LCG PSY NAV-12345 01.01.2026 <<`,
		`CustomerL.Balance := 0; // LCG PSY NAV-12345 <<`,
		`CustomerL.Balance := 0; //`,
	} {
		src := cal070Src("    PROCEDURE Marked@1();\n    BEGIN\n      " + stmt + "\n    END;\n\n")
		expectOneCAL070(t, src, cal070Run(t, src, nil), stmt, "Balance")
	}

	// Marker on the preceding line alone does not justify the write either.
	src := cal070Src(`    PROCEDURE MarkedAbove@2();
    BEGIN
      // LCG PSY NAV-12345 18.12.26 <<
      CustomerL.Balance := 0;
    END;

`)
	expectOneCAL070(t, src, cal070Run(t, src, nil), `CustomerL.Balance := 0;`, "Balance")
}

func TestCAL070CyrillicByteSpan(t *testing.T) {
	src := cal070Src(`    PROCEDURE Cyrillic@1();
    BEGIN
      TotalL := 0; // итого за отчётный период, сумма с НДС
      CustomerL.Balance := 0;
    END;

`)
	diags := cal070Run(t, src, nil)
	expectOneCAL070(t, src, diags, `CustomerL.Balance := 0;`, "Balance")
	// Exact UTF-8 byte offset of the field token.
	wantStart := strings.Index(src, "Balance :=")
	if diags[0].Start != wantStart {
		t.Errorf("CAL070 Start = %d, want byte offset %d", diags[0].Start, wantStart)
	}
	if diags[0].End != wantStart+len("Balance") {
		t.Errorf("CAL070 End = %d, want %d", diags[0].End, wantStart+len("Balance"))
	}
}

func TestCAL070ExplanatoryCommentSuppresses(t *testing.T) {
	src := cal070Src(`    PROCEDURE Trailing@1();
    BEGIN
      CustomerL.Balance := 0; // cached for display
    END;

    PROCEDURE Leading@2();
    BEGIN
      // temporary in-memory total for report
      CustomerL.Balance := 0;
    END;

    PROCEDURE LeadingBlock@3();
    BEGIN
      { temporary in-memory total for report }
      CustomerL.Balance := 0;
    END;

`)
	expectNoCAL070(t, cal070Run(t, src, nil))
}

func TestCAL070ReadsAndCalcFieldsIgnored(t *testing.T) {
	src := cal070Src(`    PROCEDURE Reads@1();
    BEGIN
      TotalL := CustomerL.Balance;
      IF CustomerL.Balance <> 0 THEN
        TotalL := CustomerL.Balance + 1;
      CustomerL.CALCFIELDS(Balance);
      CALCFIELDS(Balance);
      TextL := FORMAT(CustomerL.Balance);
    END;

    PROCEDURE OwnReads@2();
    BEGIN
      TotalL := Balance;
      CALCFIELDS("Balance (LCY)");
    END;

`)
	expectNoCAL070(t, cal070Run(t, src, nil))
}

func TestCAL070NormalAndFlowFilterIgnored(t *testing.T) {
	src := cal070Src(`    PROCEDURE Others@1();
    BEGIN
      CustomerL."Item No." := 'X';
      CustomerL."Date Filter" := TODAY();
      "Item No." := 'Y';
      "Date Filter" := TODAY();
    END;

`)
	expectNoCAL070(t, cal070Run(t, src, nil))
}

func TestCAL070UnknownTableIgnored(t *testing.T) {
	src := cal070Src(`    PROCEDURE Unknown@1();
    BEGIN
      UnknownL.Balance := 0;
    END;

`)
	expectNoCAL070(t, cal070Run(t, src, cal062SymbolsWS(t)))
	expectNoCAL070(t, cal070Run(t, src, nil))
}

func TestCAL070ViaWorkspaceSchema(t *testing.T) {
	// Amount is a FlowField on symbol table 50990 (testdata/symbols).
	src := strings.Replace(cal070Src(`    PROCEDURE ViaWS@1();
    BEGIN
      LedgerL.Amount := 5;
    END;

`), "Record 50991;", "Record 50990;", 1)
	src = strings.Replace(src, "CustomerL@1000", "LedgerL@1000", 1)
	diags := cal070Run(t, src, cal062SymbolsWS(t))
	expectOneCAL070(t, src, diags, `LedgerL.Amount := 5;`, "Amount")
	want := fmt.Sprintf("do not assign directly to FlowField field 'Amount' on table 'CAL062 FlowFilter Base' without an explanatory comment (LC0017)")
	if diags[0].Message != want {
		t.Errorf("CAL070 message = %q, want %q", diags[0].Message, want)
	}
	if rus := diags[0].LocalizedMessage("rus"); !strings.Contains(rus, "FlowField") || !strings.Contains(rus, "Amount") {
		t.Errorf("CAL070 RUS message = %q", rus)
	}
}

func TestCAL070ReadOnly(t *testing.T) {
	src := cal070Src(`    PROCEDURE Direct@1();
    BEGIN
      CustomerL.Balance := 0;
    END;

`)
	obj, err := objectfile.Parse([]byte(src))
	if err != nil {
		t.Fatalf("objectfile.Parse: %v", err)
	}
	diags := runFlowFieldAssignCheck(obj, cal070Config(), nil, diffscope.FullFileScope())
	for _, d := range diags {
		if d.Fixed {
			t.Errorf("CAL070 must never fix, got %+v", d)
		}
	}
	if !bytes.Equal([]byte(obj.Raw), []byte(src)) {
		t.Errorf("CAL070 must not modify parsed source bytes")
	}
}

func TestCAL070DiffModes(t *testing.T) {
	var filler strings.Builder
	for i := 0; i < 55; i++ {
		fmt.Fprintf(&filler, "      TotalL := TotalL + %d;\n", i)
	}
	base := cal070Src("    PROCEDURE Big@1();\n    BEGIN\n      CustomerL.Balance := 0;\n" + filler.String() + "    END;\n\n")
	curr := strings.Replace(base, "      TotalL := TotalL + 54;\n",
		"      CustomerL.Balance := 5;\n", 1)

	cfg := cal070Config()
	obj, err := objectfile.Parse([]byte(curr))
	if err != nil {
		t.Fatalf("objectfile.Parse: %v", err)
	}
	fscope, err := diffscope.Build([]byte(base), []byte(curr), cfg.Diff.MaxOldFunctionLines)
	if err != nil {
		t.Fatalf("diffscope.Build: %v", err)
	}
	us := fscope.ProcScope(procDeclOf(t, curr, "Big"))
	if us.Mode != diffscope.ModePartial {
		t.Fatalf("expected ModePartial for the big procedure, got %v", us.Mode)
	}
	diags := cal070Diags(runFlowFieldAssignCheck(obj, cfg, nil, fscope))
	if len(diags) != 1 {
		t.Fatalf("ModePartial: expected exactly 1 CAL070 (changed line only), got %+v", diags)
	}
	expectOneCAL070(t, curr, diags, "CustomerL.Balance := 5;", "Balance")

	// ModeSkip: identical base/current — untouched procedure is not scanned.
	skipScope, err := diffscope.Build([]byte(base), []byte(base), cfg.Diff.MaxOldFunctionLines)
	if err != nil {
		t.Fatalf("diffscope.Build: %v", err)
	}
	objBase, err := objectfile.Parse([]byte(base))
	if err != nil {
		t.Fatalf("objectfile.Parse: %v", err)
	}
	expectNoCAL070(t, cal070Diags(runFlowFieldAssignCheck(objBase, cfg, nil, skipScope)))
}

func TestCAL070NilSafety(t *testing.T) {
	if diags := runFlowFieldAssignCheck(nil, nil, nil, nil); len(diags) != 0 {
		t.Errorf("nil object must yield no diagnostics, got %+v", diags)
	}
	if diags := checkFlowFieldAssignBody(nil, nil); len(diags) != 0 {
		t.Errorf("nil body must yield no diagnostics, got %+v", diags)
	}
	src := cal070Src(`    PROCEDURE Direct@1();
    BEGIN
      CustomerL.Balance := 0;
    END;

`)
	obj, err := objectfile.Parse([]byte(src))
	if err != nil {
		t.Fatalf("objectfile.Parse: %v", err)
	}
	// nil cfg (default marker pattern) and nil fscope must not panic.
	diags := runFlowFieldAssignCheck(obj, nil, nil, nil)
	if len(cal070Diags(diags)) != 1 {
		t.Errorf("nil cfg/fscope: expected 1 CAL070, got %+v", diags)
	}
}

// Several FlowField writes in one body: each is judged by its own neighbourhood
// (comment above, marker-only above, trailing comment), with exact spans.
func TestCAL070MultipleWritesPerBody(t *testing.T) {
	src := cal070Src(`    PROCEDURE Mixed@1();
    BEGIN
      // temporary in-memory total for report
      CustomerL.Balance := 0;
      CustomerL.Balance := 1;
      // LCG PSY NAV-12345 18.12.26 <<
      CustomerL.Balance := 2;
      CustomerL.Balance := 3; // cached for display
    END;

`)
	diags := cal070Run(t, src, nil)
	if len(diags) != 2 {
		t.Fatalf("expected 2 CAL070 diagnostics (unexplained and marker-only writes), got %+v", diags)
	}
	for i, stmt := range []string{"CustomerL.Balance := 1;", "CustomerL.Balance := 2;"} {
		d := diags[i]
		if d.Rule != config.RuleFlowFieldAssign {
			t.Errorf("diag %d rule = %q, want %q", i, d.Rule, config.RuleFlowFieldAssign)
		}
		if want := mustLineOf(t, src, stmt); d.Line != want {
			t.Errorf("diag %d line = %d, want %d (line of %q)", i, d.Line, want, stmt)
		}
		wantStart := strings.Index(src, stmt) + len("CustomerL.")
		if d.Start != wantStart || d.End != wantStart+len("Balance") {
			t.Errorf("diag %d span = [%d,%d), want [%d,%d)", i, d.Start, d.End, wantStart, wantStart+len("Balance"))
		}
		if got := src[d.Start:d.End]; got != "Balance" {
			t.Errorf("diag %d span text = %q, want %q", i, got, "Balance")
		}
	}
}

// A comment above the body's first line, or a write on the first body line
// itself, is judged exactly as before (trailing comment only).
func TestCAL070FirstBodyLine(t *testing.T) {
	src := cal070Src(`    PROCEDURE FirstLineOK@1();
    BEGIN CustomerL.Balance := 0; // cached for display
    END;

    PROCEDURE FirstLineFlagged@2();
    BEGIN CustomerL.Balance := 1;
    END;

`)
	expectOneCAL070(t, src, cal070Run(t, src, nil), `CustomerL.Balance := 1;`, "Balance")
}

// A marker-free explanation above a marker line justifies the write; a blank
// line between the explanation and the write breaks the justification.
func TestCAL070ExplanationAboveMarker(t *testing.T) {
	src := cal070Src(`    PROCEDURE Explained@1();
    BEGIN
      // temporary in-memory total for report
      // LCG PSY NAV-12345 18.12.26 <<
      CustomerL.Balance := 0;
    END;

`)
	expectNoCAL070(t, cal070Run(t, src, nil))

	src = cal070Src(`    PROCEDURE Separated@1();
    BEGIN
      // temporary in-memory total for report

      CustomerL.Balance := 0;
    END;

`)
	expectOneCAL070(t, src, cal070Run(t, src, nil), `CustomerL.Balance := 0;`, "Balance")
}

// Comments after the body end (and everything in a long tail after it) never
// justify or add diagnostics for a write inside the body.
func TestCAL070TailAfterBodyIgnored(t *testing.T) {
	var tail strings.Builder
	tail.WriteString("    PROCEDURE Tail@2();\n    BEGIN\n")
	for i := 0; i < 2000; i++ {
		fmt.Fprintf(&tail, "      TotalL := TotalL + %d;\n", i)
	}
	tail.WriteString("    END;\n\n")
	src := cal070Src(`    PROCEDURE Target@1();
    BEGIN
      CustomerL.Balance := 0;
    END;
    // Explanation placed after the Target body must not justify its write.

` + tail.String())
	expectOneCAL070(t, src, cal070Run(t, src, nil), `CustomerL.Balance := 0;`, "Balance")
}

// A body without FlowField writes must not pay for the text after it: the
// same body followed by a long tail allocates no more than without the tail.
func TestCAL070NoWriteBodyIgnoresTailCost(t *testing.T) {
	const body = "    PROCEDURE Target@1();\n    BEGIN\n      TotalL := 0;\n    END;\n\n"
	var tail strings.Builder
	tail.WriteString("    PROCEDURE Tail@2();\n    BEGIN\n")
	for i := 0; i < 2000; i++ {
		fmt.Fprintf(&tail, "      TotalL := TotalL + %d;\n", i)
	}
	tail.WriteString("    END;\n\n")

	cfg := cal070Config()
	measure := func(src string) float64 {
		obj, err := objectfile.Parse([]byte(cal070Src(src)))
		if err != nil {
			t.Fatalf("objectfile.Parse: %v", err)
		}
		bodies := analyzeRecordBodies(obj, nil, diffscope.FullFileScope())
		if len(bodies) == 0 {
			t.Fatal("expected at least one analyzed body")
		}
		if n := len(checkFlowFieldAssignBody(&bodies[0], cfg)); n != 0 {
			t.Fatalf("write-free body must yield no diagnostics, got %d", n)
		}
		return testing.AllocsPerRun(50, func() {
			checkFlowFieldAssignBody(&bodies[0], cfg)
		})
	}
	short := measure(body)
	long := measure(body + tail.String())
	if long > short {
		t.Errorf("allocations for a write-free body grew with trailing text: %v with tail vs %v without", long, short)
	}
}

// Hand-built analyses without endOffset (or with an end before the offset) fall
// back to the last token's end and must yield the same diagnostics.
func TestCAL070BodyEndFallback(t *testing.T) {
	src := cal070Src(`    PROCEDURE Justified@1();
    BEGIN
      // temporary in-memory total for report
      CustomerL.Balance := 0;
      CustomerL.Balance := 1;
    END;

    PROCEDURE Other@2();
    BEGIN
      // another justified write
      CustomerL.Balance := 2;
    END;

`)
	obj, err := objectfile.Parse([]byte(src))
	if err != nil {
		t.Fatalf("objectfile.Parse: %v", err)
	}
	cfg := cal070Config()
	bodies := analyzeRecordBodies(obj, nil, diffscope.FullFileScope())
	if len(bodies) != 2 {
		t.Fatalf("expected 2 analyzed bodies, got %d", len(bodies))
	}
	for i := range bodies {
		want := checkFlowFieldAssignBody(&bodies[i], cfg)
		if i == 0 {
			expectOneCAL070(t, src, want, `CustomerL.Balance := 1;`, "Balance")
		}
		for _, end := range []int{0, bodies[i].offset - 1} {
			u := bodies[i]
			u.endOffset = end
			if got := checkFlowFieldAssignBody(&u, cfg); !sameCAL070(got, want) {
				t.Errorf("body %d with endOffset=%d: got %+v, want %+v", i, end, got, want)
			}
		}
	}
}

func sameCAL070(a, b []Diagnostic) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Line != b[i].Line || a[i].Start != b[i].Start || a[i].End != b[i].End || a[i].Rule != b[i].Rule {
			return false
		}
	}
	return true
}

// Explicit marker pattern is cached per pattern; default and custom patterns
// stay independent, and concurrent use is race-free.
func TestCAL070MarkerRECache(t *testing.T) {
	def := cal070MarkerRE(nil)
	if def == nil {
		t.Fatal("default marker regexp must compile")
	}
	if got := cal070MarkerRE(config.Default()); got != def {
		t.Errorf("default config must reuse the cached default regexp")
	}

	cfg := config.Default()
	cfg.Comments.CodeMarkerPattern = `^\s*//\s*TICKET-\d+`
	custom := cal070MarkerRE(cfg)
	if custom == nil || custom == def {
		t.Fatalf("custom pattern must compile to its own regexp (got %p, default %p)", custom, def)
	}
	if cal070MarkerRE(cfg) != custom {
		t.Errorf("custom pattern must reuse the cached regexp")
	}
	if !custom.MatchString("// TICKET-42") {
		t.Errorf("custom marker pattern must match its own marker")
	}
	if custom.MatchString("// temporary in-memory total") {
		t.Errorf("custom marker pattern must not match ordinary explanations")
	}
	if def.MatchString("// TICKET-42") {
		t.Errorf("default marker regexp must not pick up the custom pattern")
	}
	for _, m := range []string{"// LCG PSY NAV-12345 18.12.26 <<", "// LCG PSY NAV-12345 <<"} {
		if !custom.MatchString(m) || !def.MatchString(m) {
			t.Errorf("extended LCG marker %q must match with both patterns", m)
		}
	}

	var wg sync.WaitGroup
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			if g%2 == 0 {
				if cal070MarkerRE(cfg) != custom {
					t.Errorf("concurrent custom lookup returned a different regexp")
				}
				return
			}
			if cal070MarkerRE(nil) != def {
				t.Errorf("concurrent default lookup returned a different regexp")
			}
		}(g)
	}
	wg.Wait()
}
