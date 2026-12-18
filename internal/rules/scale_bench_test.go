package rules

import (
	"bytes"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/objectfile"
)

// This file provides permanent synthetic scale benchmarks (task E0.1). The
// object files under testdata/cases are about 1 KB, while real NAV 2017
// objects (e.g. Table 36/37, Codeunit 80) are hundreds of KB, so the small
// fixtures cannot reveal super-linear growth of Process / ProcessDiff. The
// generators below emit deterministic NAV 2017 .txt objects (CRLF line
// endings, no randomness) modeled on testdata/cases/all_rules_codeunit and
// testdata/cases/all_rules_table: every procedure/trigger contains local
// variables (including an unused one), a WITH ... DO block, a local
// TextConst with a Cyrillic RUS entry, redundant parentheses, ";;", extra
// blank lines and keyword/identifier casing violations.

func scaleWriteln(sb *strings.Builder, line string) {
	sb.WriteString(line)
	sb.WriteString("\r\n")
}

// mutatedScaleIndices returns the deterministic set of 1-based procedure /
// field indices changed by the mutated generators: procedure 2 and the last
// one (collapsing to a single index for tiny N).
func mutatedScaleIndices(n int) map[int]bool {
	mutated := map[int]bool{}
	if n >= 2 {
		mutated[2] = true
	} else if n == 1 {
		mutated[1] = true
	}
	if n >= 3 {
		mutated[n] = true
	}
	return mutated
}

func buildLargeCodeunit(numProcs int, mutated map[int]bool) []byte {
	var sb strings.Builder
	scaleWriteln(&sb, "OBJECT Codeunit 50991 Scale Bench Codeunit")
	scaleWriteln(&sb, "{")
	scaleWriteln(&sb, "  OBJECT-PROPERTIES")
	scaleWriteln(&sb, "  {")
	scaleWriteln(&sb, "    Date=21.11.26;")
	scaleWriteln(&sb, "    Time=12:00:00;")
	scaleWriteln(&sb, "    Modified=Yes;")
	scaleWriteln(&sb, "    Version List=SCALE;")
	scaleWriteln(&sb, "  }")
	scaleWriteln(&sb, "  PROPERTIES")
	scaleWriteln(&sb, "  {")
	scaleWriteln(&sb, "    OnRun=VAR")
	scaleWriteln(&sb, "            UnusedRunVar@1000 : Integer;")
	scaleWriteln(&sb, "            RunDate@1001 : Date;")
	scaleWriteln(&sb, "          BEGIN")
	scaleWriteln(&sb, "            rundate:=today;")
	scaleWriteln(&sb, "            Process1('ITEM-01',rundate,false);")
	scaleWriteln(&sb, "          END;")
	scaleWriteln(&sb, "  }")
	scaleWriteln(&sb, "  CODE")
	scaleWriteln(&sb, "  {")
	scaleWriteln(&sb, "    VAR")
	scaleWriteln(&sb, "      UsedGlobal@1001 : Integer;")
	scaleWriteln(&sb, "")
	for proc := 1; proc <= numProcs; proc++ {
		assign := "usedglobal:=1;;"
		if mutated[proc] {
			assign = fmt.Sprintf("usedglobal:=%d;;", proc)
		}
		scaleWriteln(&sb, fmt.Sprintf("    procedure Process%d@%d(ItemNo%d@1000 : Code[20];PostingDate%d@1001 : Date;UnusedParam%d@1002 : Boolean) Result : Decimal;", proc, proc, proc, proc, proc))
		scaleWriteln(&sb, "    var")
		scaleWriteln(&sb, fmt.Sprintf("      ItemLedgEntry%d@1003 : Record 32;", proc))
		scaleWriteln(&sb, fmt.Sprintf("      UnusedLocal%d@1004 : Integer;", proc))
		scaleWriteln(&sb, fmt.Sprintf("      ConfirmMsg%d@1005 : TextConst 'ENU=Proceed with %%1 for item %d?;RUS=Продолжить ли операцию %%1 для позиции %d?';", proc, proc, proc))
		scaleWriteln(&sb, fmt.Sprintf("      TotalQty%d@1006 : Decimal;", proc))
		scaleWriteln(&sb, "    begin")
		scaleWriteln(&sb, "      "+assign)
		scaleWriteln(&sb, "")
		scaleWriteln(&sb, "")
		scaleWriteln(&sb, fmt.Sprintf("      if (itemno%d='') then", proc))
		scaleWriteln(&sb, "        exit();")
		scaleWriteln(&sb, "")
		scaleWriteln(&sb, fmt.Sprintf("      with itemledgentry%d do begin", proc))
		scaleWriteln(&sb, fmt.Sprintf("        setrange(\"Item No.\",itemno%d);", proc))
		scaleWriteln(&sb, fmt.Sprintf("        setrange(\"Posting Date\",postingdate%d);", proc))
		scaleWriteln(&sb, "        if findset then")
		scaleWriteln(&sb, "        begin")
		scaleWriteln(&sb, "            repeat")
		scaleWriteln(&sb, fmt.Sprintf("              totalqty%d:=totalqty%d+Quantity;", proc, proc))
		scaleWriteln(&sb, "            until next=0;")
		scaleWriteln(&sb, "        end;")
		scaleWriteln(&sb, "      end;")
		scaleWriteln(&sb, "")
		scaleWriteln(&sb, fmt.Sprintf("      if ((totalqty%d>0) and", proc))
		scaleWriteln(&sb, "         (usedglobal>0)) then begin")
		scaleWriteln(&sb, fmt.Sprintf("        if confirm(confirmmsg%d,false,companyname) then", proc))
		scaleWriteln(&sb, fmt.Sprintf("          result:=(totalqty%d);", proc))
		scaleWriteln(&sb, "      end;")
		scaleWriteln(&sb, "    end;")
		scaleWriteln(&sb, "")
	}
	scaleWriteln(&sb, "    BEGIN")
	scaleWriteln(&sb, "    {")
	scaleWriteln(&sb, "      Documentation must never be modified by rules:")
	scaleWriteln(&sb, "      if a=b then begin end;")
	scaleWriteln(&sb, "    }")
	scaleWriteln(&sb, "    END.")
	scaleWriteln(&sb, "  }")
	scaleWriteln(&sb, "}")
	return []byte(sb.String())
}

// generateLargeCodeunit returns a valid NAV 2017 Codeunit 50991 with
// numProcs procedures, each carrying the rule violations described at the
// top of this file.
func generateLargeCodeunit(numProcs int) []byte {
	return buildLargeCodeunit(numProcs, nil)
}

// generateMutatedLargeCodeunit returns the same Codeunit as
// generateLargeCodeunit except for two procedures (see mutatedScaleIndices)
// whose first statement assigns a different constant to UsedGlobal. That
// models a GitLab MR touching only 2 procedures of a large object, which is
// the ProcessDiff scenario.
func generateMutatedLargeCodeunit(numProcs int) []byte {
	return buildLargeCodeunit(numProcs, mutatedScaleIndices(numProcs))
}

var scaleFieldTypes = []string{"Integer", "Decimal", "Code20", "Date"}

func scaleFieldName(field int) string {
	switch field {
	case 1:
		return "Entry No."
	case 2:
		return "Item No."
	case 3:
		return "Posting Date"
	default:
		return fmt.Sprintf("Field %d", field)
	}
}

func buildLargeTable(numFields int, mutated map[int]bool) []byte {
	var sb strings.Builder
	scaleWriteln(&sb, "OBJECT Table 50992 Scale Bench Table")
	scaleWriteln(&sb, "{")
	scaleWriteln(&sb, "  OBJECT-PROPERTIES")
	scaleWriteln(&sb, "  {")
	scaleWriteln(&sb, "    Date=21.11.26;")
	scaleWriteln(&sb, "    Time=12:00:00;")
	scaleWriteln(&sb, "    Modified=Yes;")
	scaleWriteln(&sb, "    Version List=SCALE;")
	scaleWriteln(&sb, "  }")
	scaleWriteln(&sb, "  PROPERTIES")
	scaleWriteln(&sb, "  {")
	scaleWriteln(&sb, "    OnInsert=VAR")
	scaleWriteln(&sb, "               UnusedIns@1000 : Integer;")
	scaleWriteln(&sb, "             BEGIN")
	scaleWriteln(&sb, "               \"Posting Date\":=today;")
	scaleWriteln(&sb, "             END;")
	scaleWriteln(&sb, "  }")
	scaleWriteln(&sb, "  FIELDS")
	scaleWriteln(&sb, "  {")
	for field := 1; field <= numFields; field++ {
		name := scaleFieldName(field)
		if field == 1 {
			scaleWriteln(&sb, "    { 1   ;   ;Entry No.           ;Integer        }")
			continue
		}
		fieldType := scaleFieldTypes[(field-2)%len(scaleFieldTypes)]
		if field == 2 {
			fieldType = "Code20"
		} else if field == 3 {
			fieldType = "Date"
		}
		todayLine := fmt.Sprintf("trigdate%d:=today;;", field)
		if mutated[field] {
			todayLine = fmt.Sprintf("trigdate%d:=today+1;;", field)
		}
		scaleWriteln(&sb, fmt.Sprintf("    { %d   ;   ;%s            ;%s         ;OnValidate=VAR", field, name, fieldType))
		scaleWriteln(&sb, fmt.Sprintf("                                                                 ItemLedg%d@1000 : Record 32;", field))
		scaleWriteln(&sb, fmt.Sprintf("                                                                 UnusedTrig%d@1001 : Integer;", field))
		scaleWriteln(&sb, fmt.Sprintf("                                                                 TrigTotal%d@1002 : Decimal;", field))
		scaleWriteln(&sb, fmt.Sprintf("                                                                 TrigDate%d@1003 : Date;", field))
		scaleWriteln(&sb, "                                                               BEGIN")
		scaleWriteln(&sb, fmt.Sprintf("                                                                 with itemledg%d do begin", field))
		scaleWriteln(&sb, "                                                                     setrange(\"Item No.\",Rec.\"Item No.\");")
		scaleWriteln(&sb, "                                                                     if findfirst then")
		scaleWriteln(&sb, "                                                                       Rec.Quantity:=Quantity;")
		scaleWriteln(&sb, "                                                                 end;")
		scaleWriteln(&sb, "                                                                 "+todayLine)
		scaleWriteln(&sb, fmt.Sprintf("                                                                 trigtotal%d:=(trigtotal%d+1);;", field, field))
		scaleWriteln(&sb, fmt.Sprintf("                                                                 if ((trigdate%d<>0D)) then", field))
		scaleWriteln(&sb, fmt.Sprintf("                                                                   trigtotal%d:=trigtotal%d+1;", field, field))
		scaleWriteln(&sb, "                                                               END;")
		scaleWriteln(&sb, fmt.Sprintf("                                                    CaptionML=ENU=%s }", name))
	}
	scaleWriteln(&sb, "  }")
	scaleWriteln(&sb, "  KEYS")
	scaleWriteln(&sb, "  {")
	scaleWriteln(&sb, "    {    ;Entry No.                               ;Clustered=Yes }")
	scaleWriteln(&sb, "    {    ;Item No.                                }")
	scaleWriteln(&sb, "  }")
	scaleWriteln(&sb, "  CODE")
	scaleWriteln(&sb, "  {")
	for proc := 1; proc <= numFields; proc++ {
		scaleWriteln(&sb, fmt.Sprintf("    procedure TableProc%d@%d(Value%d@1000 : Integer);", proc, proc, proc))
		scaleWriteln(&sb, "    var")
		scaleWriteln(&sb, fmt.Sprintf("      LocalRec%d@1001 : Record 32;", proc))
		scaleWriteln(&sb, fmt.Sprintf("      UnusedTableLocal%d@1002 : Text[30];", proc))
		scaleWriteln(&sb, fmt.Sprintf("      LocalTotal%d@1003 : Decimal;", proc))
		scaleWriteln(&sb, "    begin")
		scaleWriteln(&sb, fmt.Sprintf("      localtotal%d:=value%d;;", proc, proc))
		scaleWriteln(&sb, "")
		scaleWriteln(&sb, fmt.Sprintf("      with localrec%d do begin", proc))
		scaleWriteln(&sb, "        setrange(\"Item No.\",'ITEM');")
		scaleWriteln(&sb, "        if findfirst then")
		scaleWriteln(&sb, fmt.Sprintf("          localtotal%d:=localtotal%d+Quantity;", proc, proc))
		scaleWriteln(&sb, "      end;")
		scaleWriteln(&sb, "    end;")
		scaleWriteln(&sb, "")
	}
	scaleWriteln(&sb, "    BEGIN")
	scaleWriteln(&sb, "    END.")
	scaleWriteln(&sb, "  }")
	scaleWriteln(&sb, "}")
	return []byte(sb.String())
}

// generateLargeTable returns a valid NAV 2017 Table 50992 with numFields
// fields (fields 2..numFields carry OnValidate triggers with the rule
// violations described at the top of this file), two KEYS and a CODE
// section with numFields procedures.
func generateLargeTable(numFields int) []byte {
	return buildLargeTable(numFields, nil)
}

// generateMutatedLargeTable returns the same Table as generateLargeTable
// except for two OnValidate triggers (see mutatedScaleIndices) whose
// TrigDate assignment gains "+1". That models a GitLab MR touching only 2
// triggers of a large object, which is the ProcessDiff scenario.
func generateMutatedLargeTable(numFields int) []byte {
	return buildLargeTable(numFields, mutatedScaleIndices(numFields))
}

func scaleWorkspace(b testing.TB) *objectfile.WorkspaceIndex {
	b.Helper()
	cfg := config.Default()
	return objectfile.NewWorkspaceIndex(filepath.Join("..", "..", "testdata", "symbols"), cfg.FileNaming)
}

func BenchmarkProcessLargeCodeunit(b *testing.B) {
	cfg := config.Default()
	ws := scaleWorkspace(b)
	for _, n := range []int{50, 100, 200, 400} {
		b.Run(fmt.Sprintf("N=%d", n), func(b *testing.B) {
			data := generateLargeCodeunit(n)
			b.Logf("codeunit N=%d: %d bytes", n, len(data))
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if _, err := Process(data, cfg, ws); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkProcessDiffLargeCodeunit(b *testing.B) {
	cfg := config.Default()
	ws := scaleWorkspace(b)
	for _, n := range []int{50, 100, 200, 400} {
		b.Run(fmt.Sprintf("N=%d", n), func(b *testing.B) {
			base := generateLargeCodeunit(n)
			current := generateMutatedLargeCodeunit(n)
			b.Logf("codeunit N=%d: %d bytes (base), %d bytes (current)", n, len(base), len(current))
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if _, err := ProcessDiff(base, current, cfg, ws); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkAnalyzeLargeCodeunit(b *testing.B) {
	cfg := config.Default()
	ws := scaleWorkspace(b)
	for _, n := range []int{400} {
		b.Run(fmt.Sprintf("N=%d", n), func(b *testing.B) {
			data := generateLargeCodeunit(n)
			b.Logf("codeunit N=%d: %d bytes", n, len(data))
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				res, err := ProcessWithOptions(data, cfg, ws, ProcessOptions{Mode: ModeAnalyze})
				if err != nil {
					b.Fatal(err)
				}
				if res.Changed || len(res.Output) != len(data) {
					b.Fatal("ModeAnalyze must keep the immutable input")
				}
			}
		})
	}
}

func BenchmarkProcessLargeTable(b *testing.B) {
	cfg := config.Default()
	ws := scaleWorkspace(b)
	for _, n := range []int{50, 200} {
		b.Run(fmt.Sprintf("N=%d", n), func(b *testing.B) {
			data := generateLargeTable(n)
			b.Logf("table N=%d: %d bytes", n, len(data))
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if _, err := Process(data, cfg, ws); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkProcessDiffLargeTable(b *testing.B) {
	cfg := config.Default()
	ws := scaleWorkspace(b)
	for _, n := range []int{50, 200} {
		b.Run(fmt.Sprintf("N=%d", n), func(b *testing.B) {
			base := generateLargeTable(n)
			current := generateMutatedLargeTable(n)
			b.Logf("table N=%d: %d bytes (base), %d bytes (current)", n, len(base), len(current))
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if _, err := ProcessDiff(base, current, cfg, ws); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func countScaleRule(res *Result, rule string) int {
	n := 0
	for _, d := range res.Diagnostics {
		if d.Rule == rule {
			n++
		}
	}
	return n
}

func requireScaleRules(t *testing.T, res *Result, rules ...string) {
	t.Helper()
	for _, rule := range rules {
		if countScaleRule(res, rule) == 0 {
			t.Errorf("expected at least one %s diagnostic, got rules %v", rule, scaleRuleIDs(res))
		}
	}
}

func scaleRuleIDs(res *Result) map[string]int {
	ids := map[string]int{}
	for _, d := range res.Diagnostics {
		ids[d.Rule]++
	}
	return ids
}

// TestScaleBenchGeneratorsValid is the fast correctness gate for the scale
// generators: the generated objects must parse and be cleaned exactly like
// the all_rules_* fixtures (changed, expected rule diagnostics, idempotent
// on a second full pass), diff mode must clean only the mutated
// procedures/triggers, and an empty diff must produce no changes at all.
func TestScaleBenchGeneratorsValid(t *testing.T) {
	root := repoRoot(t)
	cfg := config.Default()
	ws := objectfile.NewWorkspaceIndex(filepath.Join(root, "testdata", "symbols"), cfg.FileNaming)

	// --- Large Codeunit, full-file mode ---
	cuBase := generateLargeCodeunit(5)
	cuRes, err := Process(cuBase, cfg, ws)
	if err != nil {
		t.Fatalf("Process(large codeunit) failed: %v", err)
	}
	if !cuRes.Changed {
		t.Fatalf("Process(large codeunit) reported Changed=false, diagnostics=%v", scaleRuleIDs(cuRes))
	}
	requireScaleRules(t, cuRes,
		config.RuleUnusedLocalVar,        // CAL001: UnusedLocal{i} / UnusedRunVar removed
		config.RuleLocalTextConst,        // CAL004: local ConfirmMsg{i} lifted to global VAR
		config.RuleRedundantParens,       // CAL021: (totalqty{i}), ((... ) and ...)
		config.RuleKeywordCasing,         // CAL033: lowercase begin/var/if/with/...
		config.RuleNoWith,                // CAL005: WITH blocks rewritten
		config.RuleBlankLinesAndSemicols, // CAL034: ";;" and extra blank lines
	)
	cuRes2, err := Process(cuRes.Output, cfg, ws)
	if err != nil {
		t.Fatalf("second Process(large codeunit output) failed: %v", err)
	}
	if cuRes2.Changed || !bytes.Equal(cuRes.Output, cuRes2.Output) {
		t.Fatalf("Process(large codeunit) is not idempotent on second pass")
	}

	// --- Large Codeunit, diff mode: only procedures 2 and 5 changed ---
	cuCurrent := generateMutatedLargeCodeunit(5)
	cuDiffRes, err := ProcessDiff(cuBase, cuCurrent, cfg, ws)
	if err != nil {
		t.Fatalf("ProcessDiff(large codeunit) failed: %v", err)
	}
	if !cuDiffRes.Changed {
		t.Fatalf("ProcessDiff(large codeunit) reported Changed=false, diagnostics=%v", scaleRuleIDs(cuDiffRes))
	}
	requireScaleRules(t, cuDiffRes,
		config.RuleUnusedLocalVar,  // CAL001 inside the mutated procedures
		config.RuleRedundantParens, // CAL021 inside the mutated procedures
		config.RuleKeywordCasing,   // CAL033 inside the mutated procedures
	)
	cuDiffOut := string(cuDiffRes.Output)
	// Mutated procedures (2 and 5) are cleaned and keep their new constants.
	for _, want := range []string{"UsedGlobal := 2;", "UsedGlobal := 5;"} {
		if !strings.Contains(cuDiffOut, want) {
			t.Errorf("diff output missing cleaned mutated statement %q", want)
		}
	}
	// Untouched procedure 3 stays byte-for-byte dirty.
	if !strings.Contains(cuDiffOut, "usedglobal:=1;;") {
		t.Errorf("untouched procedure 3 was rewritten in diff mode:\n%s", cuDiffOut)
	}
	if !strings.Contains(cuDiffOut, "if (itemno3='') then") {
		t.Errorf("untouched procedure 3 header/body was rewritten in diff mode:\n%s", cuDiffOut)
	}

	// --- Large Codeunit, empty diff: no changes, no diagnostics ---
	cuNoDiffRes, err := ProcessDiff(cuBase, cuBase, cfg, ws)
	if err != nil {
		t.Fatalf("ProcessDiff(base, base) codeunit failed: %v", err)
	}
	if cuNoDiffRes.Changed || len(cuNoDiffRes.Diagnostics) != 0 || !bytes.Equal(cuBase, cuNoDiffRes.Output) {
		t.Fatalf("ProcessDiff(base, base) codeunit: Changed=%v diagnostics=%v equal=%v",
			cuNoDiffRes.Changed, scaleRuleIDs(cuNoDiffRes), bytes.Equal(cuBase, cuNoDiffRes.Output))
	}

	// --- Large Table, full-file mode ---
	tblBase := generateLargeTable(5)
	tblRes, err := Process(tblBase, cfg, ws)
	if err != nil {
		t.Fatalf("Process(large table) failed: %v", err)
	}
	if !tblRes.Changed {
		t.Fatalf("Process(large table) reported Changed=false, diagnostics=%v", scaleRuleIDs(tblRes))
	}
	requireScaleRules(t, tblRes,
		config.RuleUnusedLocalVar,  // CAL001: UnusedTrig{i} / UnusedIns removed
		config.RuleNoWith,          // CAL005: WITH in OnValidate triggers rewritten
		config.RuleKeywordCasing,   // CAL033: lowercase with/if/...
		config.RuleCallParens,      // CAL020: findfirst -> FINDFIRST(), today -> TODAY()
		config.RuleRedundantParens, // CAL021: (trigtotal{i}+1), ((trigdate{i}<>0D))
	)
	tblRes2, err := Process(tblRes.Output, cfg, ws)
	if err != nil {
		t.Fatalf("second Process(large table output) failed: %v", err)
	}
	if tblRes2.Changed || !bytes.Equal(tblRes.Output, tblRes2.Output) {
		t.Fatalf("Process(large table) is not idempotent on second pass")
	}

	// --- Large Table, diff mode: only triggers of fields 2 and 5 changed ---
	tblCurrent := generateMutatedLargeTable(5)
	tblDiffRes, err := ProcessDiff(tblBase, tblCurrent, cfg, ws)
	if err != nil {
		t.Fatalf("ProcessDiff(large table) failed: %v", err)
	}
	if !tblDiffRes.Changed {
		t.Fatalf("ProcessDiff(large table) reported Changed=false, diagnostics=%v", scaleRuleIDs(tblDiffRes))
	}
	requireScaleRules(t, tblDiffRes,
		config.RuleUnusedLocalVar,  // CAL001 inside the mutated triggers
		config.RuleKeywordCasing,   // CAL033 inside the mutated triggers
		config.RuleRedundantParens, // CAL021 inside the mutated triggers
	)
	tblDiffOut := string(tblDiffRes.Output)
	for _, want := range []string{"TrigDate2L := TODAY() + 1;", "TrigDate5L := TODAY() + 1;"} {
		if !strings.Contains(tblDiffOut, want) {
			t.Errorf("diff output missing cleaned mutated trigger statement %q", want)
		}
	}
	// Untouched trigger of field 3 (Posting Date) stays byte-for-byte dirty.
	if !strings.Contains(tblDiffOut, "trigdate3:=today;;") {
		t.Errorf("untouched field 3 trigger was rewritten in diff mode:\n%s", tblDiffOut)
	}
	if !strings.Contains(tblDiffOut, "with itemledg3 do begin") {
		t.Errorf("untouched field 3 trigger WITH was rewritten in diff mode:\n%s", tblDiffOut)
	}

	// --- Large Table, empty diff: no changes, no diagnostics ---
	tblNoDiffRes, err := ProcessDiff(tblBase, tblBase, cfg, ws)
	if err != nil {
		t.Fatalf("ProcessDiff(base, base) table failed: %v", err)
	}
	if tblNoDiffRes.Changed || len(tblNoDiffRes.Diagnostics) != 0 || !bytes.Equal(tblBase, tblNoDiffRes.Output) {
		t.Fatalf("ProcessDiff(base, base) table: Changed=%v diagnostics=%v equal=%v",
			tblNoDiffRes.Changed, scaleRuleIDs(tblNoDiffRes), bytes.Equal(tblBase, tblNoDiffRes.Output))
	}
}
