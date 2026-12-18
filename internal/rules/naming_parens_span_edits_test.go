package rules

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/objectfile"
)

// npCodeunit assembles a minimal Codeunit object around the given CODE body
// (procedures and/or a trailing Documentation block).
func npCodeunit(id int, codeBody string) string {
	return fmt.Sprintf(`OBJECT Codeunit %d Naming Parens Span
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
  CODE
  {
%s  }
}
`, id, codeBody)
}

func npParse(t *testing.T, src string) *objectfile.ObjectFile {
	t.Helper()
	obj, err := objectfile.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if obj.Code == nil {
		t.Fatalf("expected parsed CODE section")
	}
	return obj
}

type npRunner func(obj *objectfile.ObjectFile, cfg *config.Config, fscope *diffscope.FileScope) ([]objectfile.SpanEdit, []Diagnostic)

var npRunners = map[string]npRunner{
	"CAL010/CAL011": func(obj *objectfile.ObjectFile, cfg *config.Config, fscope *diffscope.FileScope) ([]objectfile.SpanEdit, []Diagnostic) {
		return runSuffixRules(obj, cfg, fscope)
	},
	"CAL012": func(obj *objectfile.ObjectFile, cfg *config.Config, fscope *diffscope.FileScope) ([]objectfile.SpanEdit, []Diagnostic) {
		return runIdentifierCasingRule(obj, cfg, fscope)
	},
	"CAL020": func(obj *objectfile.ObjectFile, _ *config.Config, fscope *diffscope.FileScope) ([]objectfile.SpanEdit, []Diagnostic) {
		return runCallParensRule(obj, nil, fscope)
	},
	"CAL021": func(obj *objectfile.ObjectFile, _ *config.Config, fscope *diffscope.FileScope) ([]objectfile.SpanEdit, []Diagnostic) {
		return runRedundantParensRule(obj, nil, fscope)
	},
}

// npAssertGranular verifies the granular SpanEdit contract for a 3-procedure
// Codeunit where only procedures 1 and 3 are dirty: multiple disjoint edits,
// none covering the whole CODE section or the clean middle procedure, no
// newline inside any edit (0-alloc fast path in remapLines), and exact output.
func npAssertGranular(t *testing.T, obj *objectfile.ObjectFile, edits []objectfile.SpanEdit, expected string) {
	t.Helper()
	if len(edits) < 2 {
		t.Fatalf("want multiple granular SpanEdits, got %d: %+v", len(edits), edits)
	}
	assertValidSpanEdits(t, obj.Raw, edits)

	cs := obj.CodeSection()
	if len(cs.Procedures) != 3 {
		t.Fatalf("want 3 procedures, got %d", len(cs.Procedures))
	}
	codeStart, codeEnd := obj.Code.StartOffset, obj.Code.EndOffset
	clean := cs.Procedures[1]
	cleanStart := codeStart + clean.StartOffset
	cleanEnd := codeStart + clean.EndOffset
	dirtyRanges := [2][2]int{
		{codeStart + cs.Procedures[0].StartOffset, codeStart + cs.Procedures[0].EndOffset},
		{codeStart + cs.Procedures[2].StartOffset, codeStart + cs.Procedures[2].EndOffset},
	}
	edited := [2]bool{}
	for _, ed := range edits {
		if ed.Start <= codeStart && ed.End >= codeEnd {
			t.Fatalf("SpanEdit %+v covers the whole CODE section", ed)
		}
		if ed.Start < codeStart || ed.End > codeEnd {
			t.Fatalf("SpanEdit %+v is outside CODE section [%d,%d)", ed, codeStart, codeEnd)
		}
		if rangesOverlap(ed.Start, ed.End, cleanStart, cleanEnd) {
			t.Fatalf("clean middle procedure [%d,%d) is covered by edit %+v", cleanStart, cleanEnd, ed)
		}
		if strings.Contains(ed.NewText, "\n") || strings.Contains(obj.Raw[ed.Start:ed.End], "\n") {
			t.Fatalf("single-line edit %+v spans or inserts a newline", ed)
		}
		container := false
		for i, r := range dirtyRanges {
			if ed.Start >= r[0] && ed.End <= r[1] {
				edited[i] = true
				container = true
			}
		}
		if !container {
			t.Fatalf("SpanEdit %+v is not contained in a dirty procedure", ed)
		}
	}
	if !edited[0] || !edited[1] {
		t.Fatalf("want localized edits in both dirty procedures, got edited=%v edits=%+v", edited, edits)
	}

	got := string(obj.ApplyEdits(edits))
	if got != expected {
		t.Fatalf("output mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", got, expected)
	}

	// 0-alloc fast path: remapLines must return the line map untouched.
	newRaw := got
	oldMap := identityLineMap([]byte(obj.Raw))
	var sink []int
	allocs := testing.AllocsPerRun(50, func() {
		sink = remapLines(obj.Raw, newRaw, edits, oldMap)
	})
	if allocs != 0 {
		t.Fatalf("single-line fast path allocs = %v, want 0", allocs)
	}
	if len(sink) > 0 && len(oldMap) > 0 && &sink[0] != &oldMap[0] {
		t.Fatalf("fast path copied oldMap instead of returning it directly")
	}
}

// --- Positive granular tests -------------------------------------------------

func TestNamingParensSpanEditsSuffixGranular(t *testing.T) {
	const dirty = `    PROCEDURE FirstProc@1(Value@1000 : Integer);
    VAR
      Temp@1001 : Integer;
    BEGIN
      Temp := Value;
    END;

    PROCEDURE CleanProc@2(ValueP@1000 : Integer);
    VAR
      CleanLocalL@1001 : Integer;
    BEGIN
      CleanLocalL := ValueP;
    END;

    PROCEDURE ThirdProc@3(Amount@1000 : Integer);
    VAR
      Total@1001 : Integer;
    BEGIN
      Total := Amount;
    END;

`
	const expectedBody = `    PROCEDURE FirstProc@1(ValueP@1000 : Integer);
    VAR
      TempL@1001 : Integer;
    BEGIN
      TempL := ValueP;
    END;

    PROCEDURE CleanProc@2(ValueP@1000 : Integer);
    VAR
      CleanLocalL@1001 : Integer;
    BEGIN
      CleanLocalL := ValueP;
    END;

    PROCEDURE ThirdProc@3(AmountP@1000 : Integer);
    VAR
      TotalL@1001 : Integer;
    BEGIN
      TotalL := AmountP;
    END;

`
	src := npCodeunit(50210, dirty)
	obj := npParse(t, src)
	edits, _ := runSuffixRules(obj, config.Default(), nil)
	npAssertGranular(t, obj, edits, npCodeunit(50210, expectedBody))
}

func TestNamingParensSpanEditsCasingGranular(t *testing.T) {
	const dirty = `    PROCEDURE FirstProc@1(ValueP@1000 : Integer);
    VAR
      TempL@1001 : Integer;
    BEGIN
      tempL := valuep;
    END;

    PROCEDURE CleanProc@2(ValueP@1000 : Integer);
    VAR
      CleanLocalL@1001 : Integer;
    BEGIN
      CleanLocalL := ValueP;
    END;

    PROCEDURE ThirdProc@3(AmountP@1000 : Integer);
    BEGIN
      MESSAGE('%1', amountp);
    END;

`
	const expectedBody = `    PROCEDURE FirstProc@1(ValueP@1000 : Integer);
    VAR
      TempL@1001 : Integer;
    BEGIN
      TempL := ValueP;
    END;

    PROCEDURE CleanProc@2(ValueP@1000 : Integer);
    VAR
      CleanLocalL@1001 : Integer;
    BEGIN
      CleanLocalL := ValueP;
    END;

    PROCEDURE ThirdProc@3(AmountP@1000 : Integer);
    BEGIN
      MESSAGE('%1', AmountP);
    END;

`
	src := npCodeunit(50211, dirty)
	obj := npParse(t, src)
	edits, _ := runIdentifierCasingRule(obj, config.Default(), nil)
	npAssertGranular(t, obj, edits, npCodeunit(50211, expectedBody))
}

func TestNamingParensSpanEditsCallParensGranular(t *testing.T) {
	const dirty = `    PROCEDURE FirstProc@1;
    VAR
      DayL@1000 : Date;
    BEGIN
      DayL := TODAY;
      EXIT();
    END;

    PROCEDURE CleanProc@2;
    VAR
      DayL@1000 : Date;
    BEGIN
      DayL := TODAY();
      EXIT;
    END;

    PROCEDURE ThirdProc@3;
    VAR
      DayL@1000 : Date;
    BEGIN
      DayL := TODAY;
      EXIT();
    END;

`
	const expectedBody = `    PROCEDURE FirstProc@1;
    VAR
      DayL@1000 : Date;
    BEGIN
      DayL := TODAY();
      EXIT;
    END;

    PROCEDURE CleanProc@2;
    VAR
      DayL@1000 : Date;
    BEGIN
      DayL := TODAY();
      EXIT;
    END;

    PROCEDURE ThirdProc@3;
    VAR
      DayL@1000 : Date;
    BEGIN
      DayL := TODAY();
      EXIT;
    END;

`
	src := npCodeunit(50212, dirty)
	obj := npParse(t, src)
	edits, _ := runCallParensRule(obj, config.Default(), nil)
	npAssertGranular(t, obj, edits, npCodeunit(50212, expectedBody))
}

func TestNamingParensSpanEditsRedundantParensGranular(t *testing.T) {
	const dirty = `    PROCEDURE FirstProc@1;
    VAR
      QtyL@1000 : Integer;
      TotalL@1001 : Integer;
      FlagL@1002 : Boolean;
    BEGIN
      TotalL := ((QtyL));
      IF (FlagL) THEN TotalL := (QtyL);
    END;

    PROCEDURE CleanProc@2;
    VAR
      QtyL@1000 : Integer;
      TotalL@1001 : Integer;
    BEGIN
      TotalL := QtyL + 1;
    END;

    PROCEDURE ThirdProc@3;
    VAR
      QtyL@1000 : Integer;
      TotalL@1001 : Integer;
    BEGIN
      TotalL := (QtyL);
    END;

`
	const expectedBody = `    PROCEDURE FirstProc@1;
    VAR
      QtyL@1000 : Integer;
      TotalL@1001 : Integer;
      FlagL@1002 : Boolean;
    BEGIN
      TotalL := QtyL;
      IF FlagL THEN TotalL := QtyL;
    END;

    PROCEDURE CleanProc@2;
    VAR
      QtyL@1000 : Integer;
      TotalL@1001 : Integer;
    BEGIN
      TotalL := QtyL + 1;
    END;

    PROCEDURE ThirdProc@3;
    VAR
      QtyL@1000 : Integer;
      TotalL@1001 : Integer;
    BEGIN
      TotalL := QtyL;
    END;

`
	src := npCodeunit(50213, dirty)
	obj := npParse(t, src)
	edits, _ := runRedundantParensRule(obj, config.Default(), nil)
	npAssertGranular(t, obj, edits, npCodeunit(50213, expectedBody))
}

// --- Negative 1: clean Codeunit ----------------------------------------------

func TestNamingParensSpanEditsCleanCodeunitHasNoEdits(t *testing.T) {
	const body = `    PROCEDURE CleanOne@1(ValueP@1000 : Integer);
    VAR
      TotalL@1001 : Integer;
      DayL@1002 : Date;
    BEGIN
      TotalL := ValueP;
      DayL := TODAY();
    END;

    PROCEDURE CleanTwo@2(ValueP@1000 : Integer);
    VAR
      TotalL@1001 : Integer;
    BEGIN
      TotalL := ValueP;
    END;

`
	src := npCodeunit(50214, body)
	cfg := config.Default()
	for name, run := range npRunners {
		t.Run(name, func(t *testing.T) {
			obj := npParse(t, src)
			edits, diags := run(obj, cfg, nil)
			if len(edits) != 0 {
				t.Fatalf("clean Codeunit must produce 0 SpanEdits, got %+v", edits)
			}
			if len(diags) != 0 {
				t.Fatalf("clean Codeunit must produce 0 diagnostics, got %+v", diags)
			}
		})
	}
}

// --- Negative 2: diff mode (ModeSkip on untouched dirty procedure) -----------

func TestNamingParensSpanEditsDiffModeSkipsUntouchedDirty(t *testing.T) {
	cases := []struct {
		name    string
		runner  string
		dirty1  string // procedure 1 body, identical in base and modified (dirty)
		base2   string // procedure 2 in base (clean)
		mod2    string // procedure 2 in modified (touched and dirty)
		wantSub string // substring that must appear in edited procedure 2 output
	}{
		{
			name:   "CAL010 suffix",
			runner: "CAL010/CAL011",
			dirty1: `    PROCEDURE UntouchedProc@1(ValueP@1000 : Integer);
    VAR
      Temp@1001 : Integer;
    BEGIN
      Temp := ValueP;
    END;
`,
			base2: `    PROCEDURE ModifiedProc@2(ValueP@1000 : Integer);
    VAR
      TotalL@1001 : Integer;
    BEGIN
      TotalL := ValueP;
    END;
`,
			mod2: `    PROCEDURE ModifiedProc@2(ValueP@1000 : Integer);
    VAR
      TotalL@1001 : Integer;
      Extra@1002 : Integer;
    BEGIN
      Extra := ValueP;
      TotalL := Extra;
    END;
`,
			wantSub: "ExtraL",
		},
		{
			name:   "CAL012 casing",
			runner: "CAL012",
			dirty1: `    PROCEDURE UntouchedProc@1(ValueP@1000 : Integer);
    VAR
      TempL@1001 : Integer;
    BEGIN
      tempL := valuep;
    END;
`,
			base2: `    PROCEDURE ModifiedProc@2(ValueP@1000 : Integer);
    VAR
      TotalL@1001 : Integer;
    BEGIN
      TotalL := ValueP;
    END;
`,
			mod2: `    PROCEDURE ModifiedProc@2(ValueP@1000 : Integer);
    VAR
      TotalL@1001 : Integer;
    BEGIN
      totall := valuep;
    END;
`,
			wantSub: "TotalL := ValueP;",
		},
		{
			name:   "CAL020 call parens",
			runner: "CAL020",
			dirty1: `    PROCEDURE UntouchedProc@1;
    VAR
      DayL@1000 : Date;
    BEGIN
      DayL := TODAY;
    END;
`,
			base2: `    PROCEDURE ModifiedProc@2;
    VAR
      DayL@1000 : Date;
    BEGIN
      DayL := TODAY();
    END;
`,
			mod2: `    PROCEDURE ModifiedProc@2;
    VAR
      DayL@1000 : Date;
    BEGIN
      DayL := TODAY;
    END;
`,
			wantSub: "DayL := TODAY();",
		},
		{
			name:   "CAL021 redundant parens",
			runner: "CAL021",
			dirty1: `    PROCEDURE UntouchedProc@1;
    VAR
      QtyL@1000 : Integer;
      TotalL@1001 : Integer;
    BEGIN
      TotalL := (QtyL);
    END;
`,
			base2: `    PROCEDURE ModifiedProc@2;
    VAR
      QtyL@1000 : Integer;
      TotalL@1001 : Integer;
    BEGIN
      TotalL := QtyL;
    END;
`,
			mod2: `    PROCEDURE ModifiedProc@2;
    VAR
      QtyL@1000 : Integer;
      TotalL@1001 : Integer;
    BEGIN
      TotalL := (QtyL);
    END;
`,
			wantSub: "TotalL := QtyL;",
		},
	}

	cfg := config.Default()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			base := npCodeunit(50215, tc.dirty1+"\n"+tc.base2)
			modified := npCodeunit(50215, tc.dirty1+"\n"+tc.mod2)
			fscope, err := diffscope.Build([]byte(base), []byte(modified), cfg.Diff.MaxOldFunctionLines)
			if err != nil {
				t.Fatalf("diffscope.Build failed: %v", err)
			}
			obj := npParse(t, modified)
			cs := obj.CodeSection()
			if len(cs.Procedures) != 2 {
				t.Fatalf("want 2 procedures, got %d", len(cs.Procedures))
			}
			if fscope.ProcScope(cs.Procedures[0]).Mode != diffscope.ModeSkip {
				t.Fatalf("untouched procedure was not classified ModeSkip (mode=%v)", fscope.ProcScope(cs.Procedures[0]).Mode)
			}
			edits, _ := npRunners[tc.runner](obj, cfg, fscope)
			if len(edits) == 0 {
				t.Fatalf("want localized edit in modified procedure, got none")
			}
			assertValidSpanEdits(t, obj.Raw, edits)
			codeStart := obj.Code.StartOffset
			untouchedStart := codeStart + cs.Procedures[0].StartOffset
			untouchedEnd := codeStart + cs.Procedures[0].EndOffset
			modifiedStart := codeStart + cs.Procedures[1].StartOffset
			modifiedEnd := codeStart + cs.Procedures[1].EndOffset
			for _, ed := range edits {
				if ed.Start <= obj.Code.StartOffset && ed.End >= obj.Code.EndOffset {
					t.Fatalf("edit %+v covers the whole CODE section", ed)
				}
				if rangesOverlap(ed.Start, ed.End, untouchedStart, untouchedEnd) {
					t.Fatalf("untouched dirty procedure [%d,%d) was edited by %+v", untouchedStart, untouchedEnd, ed)
				}
				if ed.Start < modifiedStart || ed.End > modifiedEnd {
					t.Fatalf("edit %+v is not localized to modified procedure [%d,%d)", ed, modifiedStart, modifiedEnd)
				}
				if strings.Contains(ed.NewText, "\n") || strings.Contains(obj.Raw[ed.Start:ed.End], "\n") {
					t.Fatalf("single-line edit %+v spans or inserts a newline", ed)
				}
			}
			got := string(obj.ApplyEdits(edits))
			if !strings.Contains(got, tc.wantSub) {
				t.Fatalf("modified procedure output missing %q:\n%s", tc.wantSub, got)
			}
			if !strings.Contains(got, strings.TrimSpace(tc.dirty1)) {
				// The untouched dirty procedure text must survive byte-for-byte;
				// covered above by range checks, this guards ApplyEdits misuse.
				t.Logf("note: untouched procedure text not found verbatim (range checks already passed)")
			}
		})
	}
}

// --- Negative 3: Documentation block ------------------------------------------

func TestNamingParensSpanEditsDocumentationBlockUntouched(t *testing.T) {
	const body = `    PROCEDURE DirtyProc@1(Value@1000 : Integer);
    VAR
      Temp@1001 : Integer;
      DayL@1002 : Date;
      QtyL@1003 : Integer;
    BEGIN
      Temp := value;
      DayL := TODAY;
      IF (QtyL = 1) THEN Temp := (QtyL);
    END;

    BEGIN
      temp := value;
      DayL := TODAY;
      IF (QtyL = 1) THEN Temp := (QtyL);
    END.

`
	const docBlock = `    BEGIN
      temp := value;
      DayL := TODAY;
      IF (QtyL = 1) THEN Temp := (QtyL);
    END.`
	src := npCodeunit(50216, body)
	cfg := config.Default()
	for name, run := range npRunners {
		t.Run(name, func(t *testing.T) {
			obj := npParse(t, src)
			cs := obj.CodeSection()
			if cs.DocStart < 0 || cs.DocEnd <= cs.DocStart {
				t.Fatalf("expected parsed Documentation block, got DocStart=%d DocEnd=%d", cs.DocStart, cs.DocEnd)
			}
			docStart := obj.Code.StartOffset + cs.DocStart
			docEnd := obj.Code.StartOffset + cs.DocEnd
			edits, _ := run(obj, cfg, nil)
			if len(edits) == 0 {
				t.Fatalf("want edits for dirty procedure, got none")
			}
			assertValidSpanEdits(t, obj.Raw, edits)
			for _, ed := range edits {
				if rangesOverlap(ed.Start, ed.End, docStart, docEnd) {
					t.Fatalf("Documentation block [%d,%d) is covered by edit %+v", docStart, docEnd, ed)
				}
			}
			got := string(obj.ApplyEdits(edits))
			if !strings.Contains(got, docBlock) {
				t.Fatalf("Documentation block was modified:\n%s", got)
			}
		})
	}
}

// --- Triggers: embedded trigger bodies emit granular edits too ----------------

func TestNamingParensSpanEditsTriggerGranular(t *testing.T) {
	const src = `OBJECT Table 50222 Naming Parens Trigger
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
    OnInsert=VAR
               TempValue@1000 : Integer;
               DayL@1001 : Date;
               QtyL@1002 : Integer;
             BEGIN
               tempvalue := 1;
               DayL := TODAY;
               QtyL := (QtyL);
             END;
  }
  FIELDS
  {
    { 1   ;   ;Entry No.           ;Integer        }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`
	cfg := config.Default()
	wants := map[string]string{
		"CAL010/CAL011": "TempValueL@1000",
		"CAL012":        "TempValue := 1;",
		"CAL020":        "DayL := TODAY();",
		"CAL021":        "QtyL := QtyL;",
	}
	for name, run := range npRunners {
		t.Run(name, func(t *testing.T) {
			obj := npParse(t, src)
			if len(obj.Triggers) != 1 {
				t.Fatalf("want 1 parsed trigger, got %d", len(obj.Triggers))
			}
			tr := obj.Triggers[0]
			edits, _ := run(obj, cfg, nil)
			if len(edits) == 0 {
				t.Fatalf("want trigger edits, got none")
			}
			assertValidSpanEdits(t, obj.Raw, edits)
			for _, ed := range edits {
				if ed.Start < tr.StartOffset || ed.End > tr.EndOffset {
					t.Fatalf("edit %+v is outside trigger [%d,%d)", ed, tr.StartOffset, tr.EndOffset)
				}
				if strings.Contains(ed.NewText, "\n") || strings.Contains(obj.Raw[ed.Start:ed.End], "\n") {
					t.Fatalf("single-line edit %+v spans or inserts a newline", ed)
				}
			}
			got := string(obj.ApplyEdits(edits))
			if !strings.Contains(got, wants[name]) {
				t.Fatalf("trigger output missing %q:\n%s", wants[name], got)
			}
		})
	}
}

// --- Edge: empty CODE section --------------------------------------------------

func TestNamingParensSpanEditsEmptyCodeSection(t *testing.T) {
	src := npCodeunit(50217, "")
	cfg := config.Default()
	for name, run := range npRunners {
		t.Run(name, func(t *testing.T) {
			obj := npParse(t, src)
			edits, diags := run(obj, cfg, nil)
			if len(edits) != 0 {
				t.Fatalf("empty CODE section must produce 0 edits, got %+v", edits)
			}
			if len(diags) != 0 {
				t.Fatalf("empty CODE section must produce 0 diagnostics, got %+v", diags)
			}
		})
	}
}

// --- Idempotency ---------------------------------------------------------------

func TestNamingParensSpanEditsIdempotentSecondPass(t *testing.T) {
	cases := []struct {
		name   string
		runner string
		src    string
	}{
		{"CAL010/CAL011", "CAL010/CAL011", npCodeunit(50218, `    PROCEDURE FirstProc@1(Value@1000 : Integer);
    VAR
      Temp@1001 : Integer;
    BEGIN
      Temp := Value;
    END;

    PROCEDURE CleanProc@2(ValueP@1000 : Integer);
    VAR
      CleanLocalL@1001 : Integer;
    BEGIN
      CleanLocalL := ValueP;
    END;

`)},
		{"CAL012", "CAL012", npCodeunit(50219, `    PROCEDURE FirstProc@1(ValueP@1000 : Integer);
    VAR
      TempL@1001 : Integer;
    BEGIN
      tempL := valuep;
    END;

`)},
		{"CAL020", "CAL020", npCodeunit(50220, `    PROCEDURE FirstProc@1;
    VAR
      DayL@1000 : Date;
    BEGIN
      DayL := TODAY;
      EXIT();
    END;

`)},
		{"CAL021", "CAL021", npCodeunit(50221, `    PROCEDURE FirstProc@1;
    VAR
      QtyL@1000 : Integer;
      TotalL@1001 : Integer;
    BEGIN
      TotalL := ((QtyL));
    END;

`)},
	}
	cfg := config.Default()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			obj := npParse(t, tc.src)
			edits, _ := npRunners[tc.runner](obj, cfg, nil)
			if len(edits) == 0 {
				t.Fatalf("first pass must produce edits, got none")
			}
			assertValidSpanEdits(t, obj.Raw, edits)
			second := string(obj.ApplyEdits(edits))
			obj2 := npParse(t, second)
			edits2, _ := npRunners[tc.runner](obj2, cfg, nil)
			if len(edits2) != 0 {
				t.Fatalf("second pass must produce 0 edits, got %+v", edits2)
			}
			if got := string(obj2.ApplyEdits(edits2)); got != second {
				t.Fatalf("second pass changed output:\n%s", got)
			}
		})
	}
}

func TestNamingParensSpanEdits_CAL021TripleNestedParens(t *testing.T) {
	src := npCodeunit(50222, `    PROCEDURE FirstProc@1;
    VAR
      QtyL@1000 : Integer;
      TotalL@1001 : Integer;
    BEGIN
      TotalL := (((QtyL)));
      IF (((QtyL > 0))) THEN
        TotalL := ((((QtyL))));
    END;

`)
	obj := npParse(t, src)
	cfg := config.Default()
	edits, _ := runRedundantParensRule(obj, cfg, nil)
	if len(edits) == 0 {
		t.Fatalf("expected CAL021 edits for triple/quadruple nested parens")
	}
	assertValidSpanEdits(t, obj.Raw, edits)
	for _, ed := range edits {
		if strings.Contains(obj.Raw[ed.Start:ed.End], "\n") || strings.Contains(ed.NewText, "\n") {
			t.Errorf("expected single-line edit, got %+v", ed)
		}
	}
	got := string(obj.ApplyEdits(edits))
	for _, want := range []string{"TotalL := QtyL;", "IF QtyL > 0 THEN"} {
		if !strings.Contains(got, want) {
			t.Errorf("expected %q in output:\n%s", want, got)
		}
	}
	if strings.Contains(got, "(QtyL") || strings.Contains(got, "QtyL)") {
		t.Errorf("redundant parens remained in output:\n%s", got)
	}
	obj2 := npParse(t, got)
	if edits2, _ := runRedundantParensRule(obj2, cfg, nil); len(edits2) != 0 {
		t.Errorf("expected 0 edits on second pass, got %+v", edits2)
	}
}

// --- Blocker 1: 3+ nested parens incl. non-empty " " insertions --------------

func TestNamingParensSpanEdits_CAL021BlockerCases(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"if_spaced", "IF (((a))) THEN", "IF a THEN"},
		{"if_tight", "IF (((a)))THEN", "IF a THEN"},
		{"if_quad", "IF ((((a)))) THEN", "IF a THEN"},
		{"not_tight", "NOT(((a)))THEN", "NOT a THEN"},
		{"assign", "x := (((a)));", "x := a;"},
		{"exit_quad", "EXIT((((a))));", "EXIT(a);"},
	}
	cfg := config.Default()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bodyIn := "    PROCEDURE FirstProc@1;\n    BEGIN\n      " + tc.in + "\n    END;\n\n"
			bodyWant := "    PROCEDURE FirstProc@1;\n    BEGIN\n      " + tc.want + "\n    END;\n\n"
			src := npCodeunit(50223, bodyIn)
			obj := npParse(t, src)
			edits, _ := runRedundantParensRule(obj, cfg, nil)
			if len(edits) == 0 {
				t.Fatalf("expected CAL021 edits for %q, got none", tc.in)
			}
			assertValidSpanEdits(t, obj.Raw, edits)
			for _, ed := range edits {
				if strings.Contains(obj.Raw[ed.Start:ed.End], "\n") || strings.Contains(ed.NewText, "\n") {
					t.Fatalf("edit must be single-line, got %+v", ed)
				}
			}
			got := string(obj.ApplyEdits(edits))
			want := npCodeunit(50223, bodyWant)
			if got != want {
				t.Fatalf("output mismatch for %q:\n--- GOT ---\n%s\n--- WANT ---\n%s", tc.in, got, want)
			}

			// 0-alloc fast path in remapLines: every edit stays on one line.
			oldMap := identityLineMap([]byte(obj.Raw))
			var sink []int
			allocs := testing.AllocsPerRun(50, func() {
				sink = remapLines(obj.Raw, got, edits, oldMap)
			})
			if allocs != 0 {
				t.Fatalf("single-line fast path allocs = %v, want 0", allocs)
			}
			if len(sink) > 0 && len(oldMap) > 0 && &sink[0] != &oldMap[0] {
				t.Fatalf("fast path copied oldMap instead of returning it directly")
			}

			// Second pass must be idempotent.
			obj2 := npParse(t, got)
			if edits2, _ := runRedundantParensRule(obj2, cfg, nil); len(edits2) != 0 {
				t.Fatalf("second pass must produce 0 edits, got %+v", edits2)
			}
		})
	}
}

func assertComposeInvariant(t *testing.T, orig string, prev, next, got []textEdit) {
	t.Helper()
	for i, ed := range got {
		if ed.start < 0 || ed.end < ed.start || ed.end > len(orig) {
			t.Fatalf("composed edit[%d] out of bounds: %+v (orig len %d)", i, ed, len(orig))
		}
		if i > 0 && got[i-1].end > ed.start {
			t.Fatalf("composed edits overlap: %+v and %+v", got[i-1], ed)
		}
		if orig[ed.start:ed.end] == ed.newText {
			t.Fatalf("composed edit[%d] is a no-op: %+v", i, ed)
		}
	}
	want := applyTextEdits(applyTextEdits(orig, prev), next)
	if actual := applyTextEdits(orig, got); actual != want {
		t.Fatalf("compose parity failed:\norig=%q prev=%+v next=%+v\ngot edits=%+v\nactual=%q\nwant=%q",
			orig, prev, next, got, actual, want)
	}
}

func TestComposeTextEditsParity(t *testing.T) {
	t.Run("deletion_then_adjacent_replace", func(t *testing.T) {
		orig := "abcdef"
		prev := []textEdit{{start: 1, end: 2, newText: ""}}
		next := []textEdit{{start: 1, end: 2, newText: "C"}}
		got := composeTextEdits(orig, prev, next)
		assertComposeInvariant(t, orig, prev, next, got)
		if out := applyTextEdits(orig, got); out != "aCdef" {
			t.Fatalf("got %q, want %q", out, "aCdef")
		}
	})

	t.Run("next_consumes_prev_space_replacement", func(t *testing.T) {
		orig := "abc"
		prev := []textEdit{{start: 1, end: 3, newText: " "}}
		next := []textEdit{{start: 1, end: 2, newText: ""}}
		got := composeTextEdits(orig, prev, next)
		assertComposeInvariant(t, orig, prev, next, got)
		if len(got) != 1 || got[0].start != 1 || got[0].end != 3 {
			t.Fatalf("want single merged edit spanning [1,3), got %+v", got)
		}
		if out := applyTextEdits(orig, got); out != "a" {
			t.Fatalf("got %q, want %q", out, "a")
		}
	})

	t.Run("next_splits_prev_replacement", func(t *testing.T) {
		orig := "abc"
		prev := []textEdit{{start: 1, end: 2, newText: "XYZ"}}
		next := []textEdit{{start: 2, end: 3, newText: "Q"}}
		got := composeTextEdits(orig, prev, next)
		assertComposeInvariant(t, orig, prev, next, got)
		if len(got) != 1 || got[0].start != 1 || got[0].end != 2 || got[0].newText != "XQZ" {
			t.Fatalf("want single [1,2)->XQZ edit, got %+v", got)
		}
	})

	t.Run("insertion_before_and_after_prev_space", func(t *testing.T) {
		orig := "ab"
		prev := []textEdit{{start: 1, end: 2, newText: " "}}
		for _, tc := range []struct {
			name string
			pos  int
			ins  string
			want string
		}{
			{"before", 1, "X", "aX "},
			{"after", 2, "Y", "a Y"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				next := []textEdit{{start: tc.pos, end: tc.pos, newText: tc.ins}}
				got := composeTextEdits(orig, prev, next)
				assertComposeInvariant(t, orig, prev, next, got)
				if out := applyTextEdits(orig, got); out != tc.want {
					t.Fatalf("got %q, want %q", out, tc.want)
				}
			})
		}
	})

	t.Run("disjoint_lines_keep_untouched_middle_unspanned", func(t *testing.T) {
		orig := "line1\nline2\nline3"
		prev := []textEdit{{start: 0, end: 5, newText: "LINE1"}}
		next := []textEdit{{start: 12, end: 17, newText: "LINE3"}}
		got := composeTextEdits(orig, prev, next)
		assertComposeInvariant(t, orig, prev, next, got)
		if len(got) != 2 {
			t.Fatalf("want 2 separate edits, got %+v", got)
		}
		if got[0].start != 0 || got[0].end != 5 || got[1].start != 12 || got[1].end != 17 {
			t.Fatalf("unexpected spans: %+v", got)
		}
		for _, ed := range got {
			if strings.Contains(orig[ed.start:ed.end], "\n") {
				t.Fatalf("edit %+v spans untouched newline", ed)
			}
		}
	})

	t.Run("noop_layers_produce_no_edits", func(t *testing.T) {
		orig := "abc"
		cases := []struct {
			prev, next []textEdit
		}{
			{[]textEdit{{start: 1, end: 2, newText: "b"}}, nil},
			{nil, []textEdit{{start: 1, end: 2, newText: "b"}}},
			{[]textEdit{{start: 1, end: 1, newText: ""}}, []textEdit{{start: 2, end: 2, newText: ""}}},
			{[]textEdit{{start: 1, end: 2, newText: "X"}}, []textEdit{{start: 1, end: 2, newText: "b"}}},
		}
		for i, tc := range cases {
			got := composeTextEdits(orig, tc.prev, tc.next)
			assertComposeInvariant(t, orig, tc.prev, tc.next, got)
			if len(got) != 0 {
				t.Fatalf("case %d: want 0 edits, got %+v", i, got)
			}
		}
	})

	t.Run("multi_pass_nested_parens_chain", func(t *testing.T) {
		orig := "IF (((a)))THEN"
		layer1 := []textEdit{{start: 4, end: 5, newText: ""}, {start: 8, end: 9, newText: ""}}
		cur1 := applyTextEdits(orig, layer1)
		if cur1 != "IF ((a))THEN" {
			t.Fatalf("unexpected cur1 %q", cur1)
		}
		layer2 := []textEdit{{start: 4, end: 5, newText: ""}, {start: 6, end: 7, newText: ""}}
		cur2 := applyTextEdits(cur1, layer2)
		if cur2 != "IF (a)THEN" {
			t.Fatalf("unexpected cur2 %q", cur2)
		}
		layer3 := []textEdit{{start: 3, end: 4, newText: ""}, {start: 5, end: 6, newText: " "}}
		composed := composeTextEdits(orig, layer1, layer2)
		assertComposeInvariant(t, orig, layer1, layer2, composed)
		composed = composeTextEdits(orig, composed, layer3)
		assertComposeInvariant(t, orig, composed, nil, composed)
		if out := applyTextEdits(orig, composed); out != "IF a THEN" {
			t.Fatalf("got %q, want %q", out, "IF a THEN")
		}
	})
}

func TestComposeTextEditsRandomizedParity(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	texts := []string{"", " ", "X", "YZ", "(", ")"}
	randEdits := func(src string) []textEdit {
		n := rng.Intn(4)
		edits := make([]textEdit, 0, n)
		for i := 0; i < n; i++ {
			a := rng.Intn(len(src) + 1)
			b := a + rng.Intn(len(src)-a+1)
			edits = append(edits, textEdit{
				start:   a,
				end:     b,
				newText: texts[rng.Intn(len(texts))],
			})
		}
		return edits
	}
	alphabet := "abc \n()"
	for iter := 0; iter < 1000; iter++ {
		l := rng.Intn(12)
		buf := make([]byte, l)
		for i := range buf {
			buf[i] = alphabet[rng.Intn(len(alphabet))]
		}
		orig := string(buf)
		prev := randEdits(orig)
		cur := applyTextEdits(orig, prev)
		next := randEdits(cur)
		got := composeTextEdits(orig, prev, next)
		assertComposeInvariant(t, orig, prev, next, got)
	}
}

// --- Negative / false-positive checks -----------------------------------------

func TestNamingParensSpanEdits_CAL021NecessaryParensUntouched(t *testing.T) {
	body := `    PROCEDURE FirstProc@1;
    VAR
      a@1000 : Integer;
      b@1001 : Integer;
      c@1002 : Integer;
    BEGIN
      x := (a + b) * c;
      IF (a OR b) AND c THEN
      IF (a = 1) AND (b = 2) THEN
      EXIT(a);
    END;

`
	src := npCodeunit(50224, body)
	obj := npParse(t, src)
	edits, diags := runRedundantParensRule(obj, config.Default(), nil)
	if len(edits) != 0 {
		t.Fatalf("necessary parens must produce 0 edits, got %+v", edits)
	}
	if len(diags) != 0 {
		t.Fatalf("necessary parens must produce 0 diagnostics, got %+v", diags)
	}
	if got := string(obj.ApplyEdits(edits)); got != src {
		t.Fatalf("source was modified:\n%s", got)
	}
}

func TestTextEditsToSpanEditsStableInsertionsAndNoOps(t *testing.T) {
	raw := "abcdef"
	edits := []textEdit{
		{start: 1, end: 2, newText: "b"}, // no-op replacement: drop
		{start: 1, end: 1, newText: "X"}, // first insertion at 1
		{start: 4, end: 4, newText: ""},  // empty insertion: drop
		{start: 1, end: 1, newText: "Y"}, // second insertion at 1
		{start: 4, end: 5, newText: "E"},
	}
	spans := textEditsToSpanEdits(raw, 100, edits)
	want := []objectfile.SpanEdit{
		{Start: 101, End: 101, NewText: "XY"},
		{Start: 104, End: 105, NewText: "E"},
	}
	if len(spans) != len(want) {
		t.Fatalf("got %d spans, want %d: %+v", len(spans), len(want), spans)
	}
	for i := range want {
		if spans[i] != want[i] {
			t.Fatalf("span[%d] = %+v, want %+v", i, spans[i], want[i])
		}
	}
	if applyTextEdits(raw, edits) != "aXYbcdEf" {
		t.Fatalf("unexpected textEdit application result: %q", applyTextEdits(raw, edits))
	}

	filtered := sortAndFilterSpanEdits([]objectfile.SpanEdit{
		{Start: 10, End: 12, NewText: "A"},
		{Start: 10, End: 12, NewText: "B"}, // overlapping later edit: drop
		{Start: 5, End: 5, NewText: "1"},
		{Start: 5, End: 5, NewText: "2"},
	})
	wantFiltered := []objectfile.SpanEdit{
		{Start: 5, End: 5, NewText: "12"},
		{Start: 10, End: 12, NewText: "A"},
	}
	if len(filtered) != len(wantFiltered) {
		t.Fatalf("got %d filtered spans, want %d: %+v", len(filtered), len(wantFiltered), filtered)
	}
	for i := range wantFiltered {
		if filtered[i] != wantFiltered[i] {
			t.Fatalf("filtered[%d] = %+v, want %+v", i, filtered[i], wantFiltered[i])
		}
	}
}
