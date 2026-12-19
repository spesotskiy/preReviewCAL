package rules

import (
	"bytes"
	"reflect"
	"sync"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/objectfile"
)

const symbolCacheCodeunit = `OBJECT Codeunit 50300 Symbol Cache
{
  CODE
  {
    VAR
      GlobalCount@1000 : Integer;

    PROCEDURE Alpha@1(Input@1001 : Integer) : Integer;
    VAR
      Local@1002 : Integer;
    BEGIN
      Local := Input + GlobalCount;
      EXIT(Local);
    END;

    PROCEDURE Beta@2();
    BEGIN
      GlobalCount := 0;
    END;

    BEGIN
    END.
  }
}
`

func parseSymbolCacheObject(t *testing.T) *objectfile.ObjectFile {
	t.Helper()
	obj, err := objectfile.Parse([]byte(symbolCacheCodeunit))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return obj
}

func TestBuildObjectSymbolsCachedPerObjectAndCodeSection(t *testing.T) {
	obj := parseSymbolCacheObject(t)
	cs := obj.CodeSection()

	first := buildObjectSymbols(obj, cs)
	if len(first.globals) != 1 || len(first.procs) != 2 {
		t.Fatalf("globals=%d procs=%d, want 1 and 2", len(first.globals), len(first.procs))
	}
	if again := buildObjectSymbols(obj, cs); again != first {
		t.Fatal("repeated buildObjectSymbols(obj, cs) returned a new value")
	}

	withoutCS := buildObjectSymbols(obj, nil)
	if withoutCS == first {
		t.Fatal("buildObjectSymbols(obj, nil) returned the cs-keyed value")
	}
	if len(withoutCS.globals) != 0 || len(withoutCS.procs) != 0 {
		t.Fatalf("nil cs globals=%d procs=%d, want none", len(withoutCS.globals), len(withoutCS.procs))
	}

	rebuilt := buildObjectSymbols(obj, cs)
	if len(rebuilt.globals) != 1 || len(rebuilt.procs) != 2 {
		t.Fatalf("rebuilt globals=%d procs=%d, want 1 and 2", len(rebuilt.globals), len(rebuilt.procs))
	}
	if again := buildObjectSymbols(obj, cs); again != rebuilt {
		t.Fatal("repeated buildObjectSymbols(obj, cs) after a cs switch returned a new value")
	}
	if len(first.globals) != 1 || len(first.procs) != 2 {
		t.Fatal("previously returned symbols changed after the cache was refreshed")
	}

	if nilObj := buildObjectSymbols(nil, nil); nilObj == nil || len(nilObj.globals) != 0 {
		t.Fatalf("buildObjectSymbols(nil, nil) = %+v, want empty non-nil symbols", nilObj)
	}
}

func TestBuildObjectSymbolsConcurrentSingleResult(t *testing.T) {
	obj := parseSymbolCacheObject(t)
	cs := obj.CodeSection()

	const goroutines = 16
	results := make([]*objectSymbols, goroutines)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for g := 0; g < goroutines; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			<-start
			results[g] = buildObjectSymbols(obj, cs)
		}(g)
	}
	close(start)
	wg.Wait()

	for g, got := range results {
		if got != results[0] {
			t.Fatalf("goroutine %d got a different symbol table than goroutine 0", g)
		}
	}
	if len(results[0].globals) != 1 || len(results[0].procs) != 2 {
		t.Fatalf("globals=%d procs=%d, want 1 and 2", len(results[0].globals), len(results[0].procs))
	}
}

const reuseBaseCodeunit = `OBJECT Codeunit 50301 Reuse Parity
{
  CODE
  {
    PROCEDURE Work@1(Amount@1000 : Integer);
    VAR
      Unused@1001 : Integer;
      Total@1002 : Integer;
    BEGIN
      Total := Amount;
    END;

    BEGIN
    END.
  }
}
`

const reuseCurrentCodeunit = `OBJECT Codeunit 50301 Reuse Parity
{
  CODE
  {
    PROCEDURE Work@1(Amount@1000 : Integer);
    VAR
      Unused@1001 : Integer;
      Total@1002 : Integer;
    BEGIN
      Total := Amount + 1;
      Total := Total * 2;
    END;

    PROCEDURE Extra@2();
    VAR
      Scratch@1003 : Integer;
    BEGIN
    END;

    BEGIN
    END.
  }
}
`

func reuseReport(body string) string {
	return "OBJECT Report 50302 Reuse Parity Report\n" +
		"{\n" +
		"  PROPERTIES\n" +
		"  {\n" +
		"  }\n" +
		"  CODE\n" +
		"  {\n" +
		"    PROCEDURE Work@1(Amount@1000 : Integer);\n" +
		"    VAR\n" +
		"      Unused@1001 : Integer;\n" +
		"      Total@1002 : Integer;\n" +
		"    BEGIN\n" +
		body +
		"    END;\n" +
		"\n" +
		"    BEGIN\n" +
		"    END.\n" +
		"  }\n" +
		"  RDLDATA\n" +
		"  {\n" +
		"<?xml version=\"1.0\" encoding=\"utf-8\"?>\n" +
		"END_OF_RDLDATA\n" +
		"  }\n" +
		"}\n"
}

type reuseParityCase struct {
	name       string
	base, curr []byte
}

func reuseParityCases() []reuseParityCase {
	bom := []byte{0xEF, 0xBB, 0xBF}
	withBOM := func(b []byte) []byte {
		return append(append([]byte{}, bom...), b...)
	}
	base := []byte(reuseBaseCodeunit)
	curr := []byte(reuseCurrentCodeunit)
	reportBase := []byte(reuseReport("      Total := Amount;\n"))
	reportCurr := []byte(reuseReport("      Total := Amount + 1;\n"))
	return []reuseParityCase{
		{"plain", base, curr},
		{"bom", withBOM(base), withBOM(curr)},
		{"bom current only", base, withBOM(curr)},
		{"rdldata tail", reportBase, reportCurr},
		{"rdldata tail bom", withBOM(reportBase), withBOM(reportCurr)},
	}
}

func requireSameResult(t *testing.T, label string, got, want *Result) {
	t.Helper()
	if !bytes.Equal(got.Output, want.Output) || got.Changed != want.Changed {
		t.Fatalf("%s: output differs (changed %v, want %v)", label, got.Changed, want.Changed)
	}
	if !reflect.DeepEqual(got.Diagnostics, want.Diagnostics) {
		t.Fatalf("%s: diagnostics differ\n got: %+v\nwant: %+v", label, got.Diagnostics, want.Diagnostics)
	}
}

func TestProcessDiffReusedCurrentObjectMatchesFreshParse(t *testing.T) {
	cfg := config.Default()
	ws := scaleWorkspace(t)
	for _, tc := range reuseParityCases() {
		t.Run(tc.name, func(t *testing.T) {
			scope, err := diffscope.Build(tc.base, tc.curr, cfg.Diff.MaxOldFunctionLines)
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			head, _ := objectfile.SplitRawLayoutTail(tc.curr)
			if reusableCurrentObject(scope.CurrentObject(), head) == nil {
				t.Fatal("current object is not reusable for its own input; parity check would not exercise reuse")
			}

			plain, err := ProcessDiff(tc.base, tc.curr, cfg, ws)
			if err != nil {
				t.Fatalf("ProcessDiff: %v", err)
			}
			if len(plain.Diagnostics) == 0 {
				t.Fatal("no diagnostics produced; parity check would be vacuous")
			}

			for _, run := range []struct {
				name string
				mode ProcessMode
			}{{"fix", ModeFix}, {"analyze", ModeAnalyze}} {
				reused, err := ProcessDiffWithOptions(tc.base, tc.curr, cfg, ws, ProcessOptions{Mode: run.mode})
				if err != nil {
					t.Fatalf("%s reused: %v", run.name, err)
				}
				freshScope, err := diffscope.Build(tc.base, tc.curr, cfg.Diff.MaxOldFunctionLines)
				if err != nil {
					t.Fatalf("Build fresh: %v", err)
				}
				fresh, err := ProcessDiffWithOptions(tc.base, tc.curr, cfg, ws, ProcessOptions{Mode: run.mode, Scope: freshScope})
				if err != nil {
					t.Fatalf("%s fresh: %v", run.name, err)
				}
				requireSameResult(t, run.name+" reused vs fresh", reused, fresh)
				if run.mode == ModeFix {
					requireSameResult(t, "ProcessDiff vs fresh", plain, fresh)
				}
			}
		})
	}
}

func TestReusableCurrentObjectRejectsMismatchedHead(t *testing.T) {
	base := []byte(reuseBaseCodeunit)
	curr := []byte(reuseCurrentCodeunit)
	scope, err := diffscope.Build(base, curr, 0)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	cur := scope.CurrentObject()
	if cur == nil {
		t.Fatal("CurrentObject() = nil")
	}
	if reusableCurrentObject(cur, curr) != cur {
		t.Fatal("matching head was not reused")
	}
	if reusableCurrentObject(nil, curr) != nil {
		t.Fatal("nil object reused")
	}
	if reusableCurrentObject(cur, base) != nil {
		t.Fatal("different content reused")
	}
	bomHead := append([]byte{0xEF, 0xBB, 0xBF}, curr...)
	if reusableCurrentObject(cur, bomHead) != nil {
		t.Fatal("BOM mismatch reused")
	}
}
