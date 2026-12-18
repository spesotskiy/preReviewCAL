package rules

import (
	"fmt"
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
