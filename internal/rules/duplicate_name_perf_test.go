package rules

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/objectfile"
)

// dupPerfFixture builds the inputs runDuplicateNameRule receives from
// processFile in diff mode: the parsed current object head and the diff scope.
func dupPerfFixture(tb testing.TB, base, curr []byte) (*objectfile.ObjectFile, *diffscope.FileScope) {
	tb.Helper()
	cfg := config.Default()
	fscope, err := diffscope.Build(base, curr, cfg.Diff.MaxOldFunctionLines)
	if err != nil {
		tb.Fatalf("diffscope.Build: %v", err)
	}
	head, _ := objectfile.SplitRawLayoutTail(curr)
	obj, err := objectfile.Parse(head)
	if err != nil {
		tb.Fatalf("objectfile.Parse: %v", err)
	}
	return obj, fscope
}

// dupReplaceOnce replaces the only occurrence of old in text.
func dupReplaceOnce(t *testing.T, text, old, repl string) string {
	t.Helper()
	if n := strings.Count(text, old); n != 1 {
		t.Fatalf("expected exactly one occurrence of %q, got %d", old, n)
	}
	return strings.Replace(text, old, repl, 1)
}

// dupLineOf returns the 1-based line holding byte offset off of text.
func dupLineOf(text string, off int) int {
	return strings.Count(text[:off], "\n") + 1
}

func dupCountSeverity(diags []Diagnostic, rule string, sev Severity) int {
	n := 0
	for _, d := range diags {
		if d.Rule == rule && d.Severity == sev {
			n++
		}
	}
	return n
}

func BenchmarkRunDuplicateNameRuleDiffClean(b *testing.B) {
	cfg := config.Default()
	base := generateLargeCodeunit(400)
	curr := generateMutatedLargeCodeunit(400)
	obj, fscope := dupPerfFixture(b, base, curr)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		runDuplicateNameRule(obj, cfg, fscope)
	}
}

// Positive: a touched procedure of a 100-procedure codeunit carries a pure
// duplicate local (removed) and a conflicting duplicate local (renamed with the
// configured suffix, body references rewritten). The other 99 procedures stay
// byte-for-byte identical.
func TestDupPerfLocalConflictAndPureDuplicateInLargeCodeunit(t *testing.T) {
	base := generateLargeCodeunit(100)
	curr := string(generateLargeCodeunit(100))
	curr = dupReplaceOnce(t, curr, "      UnusedLocal50@1004 : Integer;\r\n",
		"      UnusedLocal50@1004 : Integer;\r\n      UnusedLocal50@1004 : Integer;\r\n")
	curr = dupReplaceOnce(t, curr, "      TotalQty50@1006 : Decimal;\r\n",
		"      TotalQty50@1006 : Decimal;\r\n      TotalQty50@1009 : Text[30];\r\n")

	res, err := ProcessDiff(base, []byte(curr), cal041Config(t, "P"), nil)
	if err != nil {
		t.Fatalf("ProcessDiff: %v", err)
	}

	start := strings.Index(curr, "procedure Process50@50(")
	end := strings.Index(curr, "procedure Process51@51(")
	if start < 0 || end < start {
		t.Fatalf("procedure 50 not found")
	}
	proc := curr[start:end]
	proc = strings.Replace(proc, "      UnusedLocal50@1004 : Integer;\r\n      UnusedLocal50@1004 : Integer;\r\n",
		"      UnusedLocal50@1004 : Integer;\r\n", 1)
	proc = strings.Replace(proc, "      TotalQty50@1009 : Text[30];\r\n", "      TotalQty50P@1009 : Text[30];\r\n", 1)
	proc = strings.ReplaceAll(proc, "totalqty50", "TotalQty50P")
	expected := curr[:start] + proc + curr[end:]
	if string(res.Output) != expected {
		t.Fatalf("CAL041 local conflict output mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", res.Output, expected)
	}

	if n := countDiag(res.Diagnostics, config.RuleDuplicateName); n != 2 {
		t.Fatalf("expected 2 CAL041 diagnostics, got %d: %+v", n, res.Diagnostics)
	}
	removedLine := dupLineOf(curr, strings.LastIndex(curr[:end], "      UnusedLocal50@1004 : Integer;\r\n"))
	// The rename is numbered after the pass-A removal above it (existing
	// behavior, kept byte-for-byte), so its line is one less than in curr.
	renamedLine := dupLineOf(curr, strings.Index(curr, "      TotalQty50@1009 : Text[30];\r\n")) - 1
	if d := findDiag(res.Diagnostics, config.RuleDuplicateName, "UnusedLocal50"); d == nil || d.Line != removedLine || !d.Fixed {
		t.Fatalf("expected fixed removal diagnostic at line %d, got %+v", removedLine, res.Diagnostics)
	}
	if d := findDiag(res.Diagnostics, config.RuleDuplicateName, "TotalQty50P"); d == nil || d.Line != renamedLine || !d.Fixed {
		t.Fatalf("expected fixed rename diagnostic at line %d, got %+v", renamedLine, res.Diagnostics)
	}
}

// Positive: a conflicting duplicate global (new, incoming) is renamed; the
// references inside the changed procedures are rewritten and references in
// untouched procedures are left alone with a warning.
func TestDupPerfGlobalConflictReferencesInLargeCodeunit(t *testing.T) {
	base := generateLargeCodeunit(100)
	curr := string(buildLargeCodeunit(100, mutatedScaleIndices(100)))
	curr = dupReplaceOnce(t, curr, "      UsedGlobal@1001 : Integer;\r\n",
		"      UsedGlobal@1001 : Integer;\r\n      UsedGlobal@1002 : Text[30];\r\n")

	res, err := ProcessDiff(base, []byte(curr), cal041Config(t, "P"), nil)
	if err != nil {
		t.Fatalf("ProcessDiff: %v", err)
	}
	out := string(res.Output)

	if !strings.Contains(out, "      UsedGlobalP@1002 : Text[30];\r\n") {
		t.Fatalf("incoming global was not renamed:\n%s", out[:strings.Index(out, "PROCEDURE")])
	}
	if !strings.Contains(out, "      UsedGlobal@1001 : Integer;\r\n") {
		t.Fatalf("baseline global was touched")
	}

	// Changed procedures 2 and 100 hold their references rewritten.
	for _, want := range []string{"UsedGlobalP:=2;;", "UsedGlobalP:=100;;"} {
		if !strings.Contains(out, want) {
			t.Errorf("changed procedure reference %q not rewritten", want)
		}
	}
	// Untouched procedure 3 keeps the baseline reference and gets a warning.
	if !strings.Contains(out, "usedglobal:=1;;") && !strings.Contains(out, "usedglobal:=3;;") {
		t.Errorf("untouched procedure references were rewritten")
	}
	if n := dupCountSeverity(res.Diagnostics, config.RuleDuplicateName, SeverityInfo); n != 1 {
		t.Errorf("expected one info rename diagnostic, got %d: %+v", n, res.Diagnostics)
	}
	if n := dupCountSeverity(res.Diagnostics, config.RuleDuplicateName, SeverityWarning); n != 1 {
		t.Errorf("expected one out-of-scope reference warning, got %d: %+v", n, res.Diagnostics)
	}
}

// Positive: a new procedure whose name collides with a baseline procedure is
// renamed with the suffix; the baseline procedure is untouched.
func TestDupPerfProcNameConflictInLargeCodeunit(t *testing.T) {
	base := generateLargeCodeunit(100)
	curr := string(generateLargeCodeunit(100))
	newProc := "    procedure Process7@9001(Extra@9002 : Integer);\r\n    begin\r\n      usedglobal:=7;;\r\n    end;\r\n\r\n"
	curr = dupReplaceOnce(t, curr, "    BEGIN\r\n    {\r\n", newProc+"    BEGIN\r\n    {\r\n")

	res, err := ProcessDiff(base, []byte(curr), cal041Config(t, "P"), nil)
	if err != nil {
		t.Fatalf("ProcessDiff: %v", err)
	}
	want := dupReplaceOnce(t, curr, "procedure Process7@9001(", "procedure Process7P@9001(")
	if string(res.Output) != want {
		t.Fatalf("procedure rename output mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", res.Output, want)
	}
	if n := countDiag(res.Diagnostics, config.RuleDuplicateName); n != 1 {
		t.Fatalf("expected 1 CAL041 diagnostic, got %d: %+v", n, res.Diagnostics)
	}
}

// Negative: a clean 200-procedure codeunit with two touched procedures has no
// duplicates, so the rule returns no edits and no diagnostics.
func TestDupPerfCleanLargeCodeunitNoOutput(t *testing.T) {
	obj, fscope := dupPerfFixture(t, generateLargeCodeunit(200), generateMutatedLargeCodeunit(200))
	edits, diags := runDuplicateNameRule(obj, config.Default(), fscope)
	if len(edits) != 0 || len(diags) != 0 {
		t.Fatalf("clean diff: got %d edits and %d diagnostics: %+v", len(edits), len(diags), diags)
	}
}

// Negative: an untouched (ModeSkip) procedure with a pre-existing duplicate
// local is baseline code. Neither the edit nor the diagnostic may touch it.
func TestDupPerfUntouchedProcedureDuplicateImmutable(t *testing.T) {
	inject := func(text string) string {
		return dupReplaceOnce(t, text, "      UnusedLocal5@1004 : Integer;\r\n",
			"      UnusedLocal5@1004 : Integer;\r\n      UnusedLocal5@1004 : Integer;\r\n")
	}
	base := inject(string(generateLargeCodeunit(50)))
	curr := inject(string(buildLargeCodeunit(50, map[int]bool{9: true})))
	obj, fscope := dupPerfFixture(t, []byte(base), []byte(curr))
	edits, diags := runDuplicateNameRule(obj, config.Default(), fscope)
	if len(edits) != 0 || len(diags) != 0 {
		t.Fatalf("untouched duplicate: got %d edits and %d diagnostics: %+v", len(edits), len(diags), diags)
	}
	res, err := ProcessDiff([]byte(base), []byte(curr), cal041Config(t, "P"), nil)
	if err != nil {
		t.Fatalf("ProcessDiff: %v", err)
	}
	if string(res.Output) != curr || countDiag(res.Diagnostics, config.RuleDuplicateName) != 0 {
		t.Fatalf("untouched duplicate was modified: diags=%+v", res.Diagnostics)
	}
}

// Negative: distinct locals with the same name in different procedures are
// valid C/AL and produce no CAL041 diagnostic.
func TestDupPerfSameLocalNameDifferentProceduresValid(t *testing.T) {
	base := generateLargeCodeunit(50)
	curr := string(generateLargeCodeunit(50))
	curr = dupReplaceOnce(t, curr, "      UnusedLocal3@1004 : Integer;\r\n",
		"      UnusedLocal3@1004 : Integer;\r\n      SharedName@1100 : Integer;\r\n")
	curr = dupReplaceOnce(t, curr, "      UnusedLocal4@1004 : Integer;\r\n",
		"      UnusedLocal4@1004 : Integer;\r\n      SharedName@1100 : Integer;\r\n")

	res, err := ProcessDiff(base, []byte(curr), cal041Config(t, "P"), nil)
	if err != nil {
		t.Fatalf("ProcessDiff: %v", err)
	}
	if countDiag(res.Diagnostics, config.RuleDuplicateName) != 0 {
		t.Fatalf("same local name in different procedures reported: %+v", res.Diagnostics)
	}
	if string(res.Output) != curr {
		t.Fatalf("same local name in different procedures was edited")
	}
}

// corpusCase is one (base, current) pair of the differential checks; base nil
// means a brand-new file (diff scope without baseline).
type corpusCase struct {
	name string
	base []byte
	curr []byte
}

// dupCorpus returns the testdata objects, the generated scale codeunits and
// pairs of them, covering clean and dirty CAL041 inputs.
func dupCorpus(t *testing.T) []corpusCase {
	t.Helper()
	root := repoRoot(t)
	var files []string
	for _, pat := range []string{"input", "expected"} {
		m, err := filepath.Glob(filepath.Join(root, "testdata", "cases", "*", pat, "*.txt"))
		if err != nil {
			t.Fatalf("glob: %v", err)
		}
		files = append(files, m...)
	}
	sort.Strings(files)
	var texts [][]byte
	var names []string
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("read %s: %v", f, err)
		}
		texts = append(texts, data)
		names = append(names, filepath.Base(filepath.Dir(filepath.Dir(f)))+"/"+filepath.Base(f))
	}
	texts = append(texts, generateLargeCodeunit(30), generateMutatedLargeCodeunit(30))
	names = append(names, "scale/codeunit30", "scale/codeunit30-mutated")

	var cases []corpusCase
	for i, text := range texts {
		cases = append(cases,
			corpusCase{name: names[i] + " [new]", base: nil, curr: text},
			corpusCase{name: names[i] + " [self]", base: text, curr: text},
		)
		other := texts[(i+1)%len(texts)]
		cases = append(cases, corpusCase{name: names[i] + " [vs next]", base: text, curr: other})
		if dup, conflict, ok := dupDeclVariants(text); ok {
			cases = append(cases,
				corpusCase{name: names[i] + " [dup decl]", base: nil, curr: dup},
				corpusCase{name: names[i] + " [dup decl vs base]", base: text, curr: dup},
				corpusCase{name: names[i] + " [conflict decl vs base]", base: text, curr: conflict},
			)
		}
	}
	return cases
}

// dupDeclLine matches one VAR declaration line ("      Name@1000 : Type;").
var dupDeclLine = regexp.MustCompile(`(?m)^[ \t]+[A-Za-z_][A-Za-z0-9_]*@\d+[ \t]*:[^\r\n]*(\r?\n)`)

// dupDeclTypeLine matches the name part of a VAR declaration line.
var dupDeclTypeLine = regexp.MustCompile(`^([ \t]+[A-Za-z_][A-Za-z0-9_]*@\d+)[ \t]*:[^\r\n]*(\r?\n)`)

// dupDeclVariants returns text with its first VAR declaration line repeated
// (a pure duplicate) and with that line's type replaced (a conflict).
func dupDeclVariants(text []byte) (dup, conflict []byte, ok bool) {
	loc := dupDeclLine.FindIndex(text)
	if loc == nil {
		return nil, nil, false
	}
	line := text[loc[0]:loc[1]]
	dup = append(append(append([]byte{}, text[:loc[1]]...), line...), text[loc[1]:]...)
	conflictLine := dupDeclTypeLine.ReplaceAll(line, []byte("$1 : Text[30];$2"))
	conflict = append(append(append([]byte{}, text[:loc[0]]...), conflictLine...), text[loc[1]:]...)
	return dup, conflict, true
}

// TestDupCandidatesSoundOnCorpus checks the fast-path verdict: whenever the
// verdict says no CAL041 action is possible, the full pass must emit nothing.
func TestDupCandidatesSoundOnCorpus(t *testing.T) {
	fast, full := 0, 0
	for _, suffix := range []string{"", "P"} {
		cfg := cal041Config(t, suffix)
		for _, tc := range dupCorpus(t) {
			fscope, err := diffscope.Build(tc.base, tc.curr, cfg.Diff.MaxOldFunctionLines)
			if err != nil {
				continue
			}
			head, _ := objectfile.SplitRawLayoutTail(tc.curr)
			obj, err := objectfile.Parse(head)
			if err != nil {
				continue
			}
			c := &dupCtx{obj: obj, cfg: cfg, fscope: fscope, suffix: cfg.DuplicateRenameSuffix()}
			candidates := c.dupCandidatesPossible()
			if !candidates {
				fast++
			}
			ctxFull := &dupCtx{obj: obj, cfg: cfg, fscope: fscope, suffix: cfg.DuplicateRenameSuffix()}
			edits, diags := ctxFull.runFull()
			if len(edits) > 0 || len(diags) > 0 {
				full++
				if !candidates {
					t.Errorf("%s (suffix %q): fast verdict clean but full pass emitted %d edits, %d diagnostics: %+v",
						tc.name, suffix, len(edits), len(diags), diags)
				}
			}
		}
	}
	t.Logf("fast-path clean verdicts: %d; full passes with output: %d", fast, full)
	if fast == 0 || full == 0 {
		t.Fatalf("corpus does not exercise both paths (clean=%d dirty=%d)", fast, full)
	}
}

// TestElidedDeclarationsMatchFullParse checks that the body-elided declaration
// parse agrees with cal.ParseCodeSection / cal.ParseTrigger on every corpus
// object: same procedures (name, ID, kind), same declarations for every unit
// that CAL041 inspects, and the same trigger local declarations.
func TestElidedDeclarationsMatchFullParse(t *testing.T) {
	checked, fallback := 0, 0
	for _, tc := range dupCorpus(t) {
		fscope, err := diffscope.Build(tc.base, tc.curr, config.Default().Diff.MaxOldFunctionLines)
		if err != nil {
			continue
		}
		head, _ := objectfile.SplitRawLayoutTail(tc.curr)
		obj, err := objectfile.Parse(head)
		if err != nil {
			continue
		}
		if obj.Code != nil {
			if !assertElidedCodeMatches(t, tc.name, obj.Code.Raw, fscope) {
				fallback++
			} else {
				checked++
			}
		}
		for ti, tr := range obj.Triggers {
			if fscope.TriggerScope(tr).Mode == diffscope.ModeSkip {
				continue
			}
			assertElidedTriggerMatches(t, fmt.Sprintf("%s trigger %d", tc.name, ti), tr.Raw)
		}
	}
	t.Logf("elided CODE sections verified: %d; fallbacks to full parse: %d", checked, fallback)
	if checked == 0 {
		t.Fatalf("no CODE section went through the elided parse")
	}
}

// TestElidedDeclarationsLexicalEdgeCases covers literals and comments that the
// body scanner must read exactly like the lexer: quoted names with doubled
// quotes, keywords in strings and comments, CASE blocks, date literals and
// unit keywords in comments.
func TestElidedDeclarationsLexicalEdgeCases(t *testing.T) {
	body := `    PROCEDURE "Odd ""Name"""@1();
    VAR
      Txt@1000 : TextConst 'ENU=END BEGIN;RUS=Конец';
      Dt@1001 : Date;
    BEGIN
      { END } // BEGIN
      Txt := 'END;';
      Dt := 0D;
      Dt := 010126D;
      CASE TRUE OF
        TRUE: BEGIN Dt := 1.5DT; END;
      END;
      "END" := 2;
    END;

    [EventSubscriber(Table,18,OnAfterInsertEvent,,,,)]
    LOCAL PROCEDURE Other@2(Param@1002 : Integer);
    VAR
      Other2@1003 : Integer;
    BEGIN
      IF Param > 0 THEN BEGIN Other2 := Param; END ELSE Other2 := 0;
    END;

    EVENT Publisher@3::OnSomething@4(VAR Item@1005 : Record 27);
    BEGIN
    END;

    BEGIN
    {
      documentation BEGIN END
    }
    END.`
	base := cal041Header + body + "\n  }\n}\n"
	curr := dupReplaceOnce(t, base, "      IF Param > 0 THEN", "      IF Param > 1 THEN")
	fscope, err := diffscope.Build([]byte(base), []byte(curr), config.Default().Diff.MaxOldFunctionLines)
	if err != nil {
		t.Fatalf("diffscope.Build: %v", err)
	}
	head, _ := objectfile.SplitRawLayoutTail([]byte(curr))
	obj, err := objectfile.Parse(head)
	if err != nil {
		t.Fatalf("objectfile.Parse: %v", err)
	}
	if !assertElidedCodeMatches(t, "lexical edge cases", obj.Code.Raw, fscope) {
		t.Fatalf("lexical edge cases fell back to the full parse")
	}
}

// assertElidedCodeMatches reports false when the elided parse declined the
// input (the caller then uses the full pass).
func assertElidedCodeMatches(t *testing.T, name, code string, fscope *diffscope.FileScope) bool {
	t.Helper()
	el, ok := elidedCodeSection(code, fscope)
	if !ok {
		return false
	}
	full := cal.ParseCodeSection(code)

	keys := func(ps []*cal.ProcDecl) []string {
		out := make([]string, 0, len(ps))
		for _, p := range ps {
			out = append(out, fmt.Sprintf("%s#%s#%t", p.Name, p.ID, p.IsEvent))
		}
		sort.Strings(out)
		return out
	}
	if fk, ek := keys(full.Procedures), keys(el.Procedures); strings.Join(fk, "\n") != strings.Join(ek, "\n") {
		t.Fatalf("%s: procedure inventory differs:\nfull %v\nelided %v", name, fk, ek)
	}
	var fullKept, elidedKept []*cal.ProcDecl
	for _, p := range full.Procedures {
		if fscope.ProcScope(p).Mode != diffscope.ModeSkip {
			fullKept = append(fullKept, p)
		}
	}
	for _, p := range el.Procedures {
		if fscope.ProcScope(p).Mode != diffscope.ModeSkip {
			elidedKept = append(elidedKept, p)
		}
	}
	if len(fullKept) != len(elidedKept) {
		t.Fatalf("%s: %d inspected procedures in full parse, %d elided", name, len(fullKept), len(elidedKept))
	}
	for i := range fullKept {
		if a, b := dumpProcDecl(fullKept[i]), dumpProcDecl(elidedKept[i]); a != b {
			t.Fatalf("%s: procedure %q declarations differ:\nfull   %s\nelided %s", name, fullKept[i].Name, a, b)
		}
	}
	if a, b := dumpVarSection(full.GlobalVars), dumpVarSection(el.GlobalVars); a != b {
		t.Fatalf("%s: global declarations differ:\nfull   %s\nelided %s", name, a, b)
	}
	return true
}

func assertElidedTriggerMatches(t *testing.T, name, raw string) {
	t.Helper()
	td, ok := elidedTrigger(raw)
	if !ok {
		return
	}
	full := cal.ParseTrigger(raw)
	if a, b := dumpVarSection(full.LocalVars), dumpVarSection(td.LocalVars); a != b {
		t.Fatalf("%s: trigger local declarations differ:\nfull   %s\nelided %s", name, a, b)
	}
}

func dumpProcDecl(p *cal.ProcDecl) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s|%s|%t|", p.Name, p.ID, p.IsEvent)
	for _, vd := range p.Params {
		b.WriteString("P[" + dumpVarDecl(vd) + "]")
	}
	if p.ReturnVar != nil {
		b.WriteString("R[" + dumpVarDecl(p.ReturnVar) + "]")
	}
	b.WriteString(dumpVarSection(p.LocalVars))
	return b.String()
}

func dumpVarSection(vs *cal.VarSection) string {
	if vs == nil {
		return "V-"
	}
	var b strings.Builder
	b.WriteString("V+")
	for _, vd := range vs.Decls {
		b.WriteString("[" + dumpVarDecl(vd) + "]")
	}
	return b.String()
}

func dumpVarDecl(vd *cal.VarDecl) string {
	return fmt.Sprintf("%s|%s|%s|%t|%s", vd.Name, vd.ID, vd.DeclText, vd.IsVarParam, vd.BaseType)
}
