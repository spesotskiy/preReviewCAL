package rules

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/i18n"
)

type cal074IncExpect struct {
	name  string
	entry string
}

// cal074IncRequireFast runs the incremental path, requires it to be used and
// checks it against cold ModeAnalyze diagnostic-by-diagnostic.
func cal074IncRequireFast(t *testing.T, label, src string, cfg *config.Config, cache *AnalyzeCache) []Diagnostic {
	t.Helper()
	got := requireAnalyzeParity(t, label, src, cfg, nil, cache, 0)
	if info := cache.LastFastPathInfo(); !info.Used {
		t.Fatalf("%s: expected incremental fast path, got %+v", label, info)
	}
	return got.Diagnostics
}

// cal074IncRequireEntries asserts the exact CAL074 list in order: byte span
// equal to the entry text, line of the entry name, unfixed warning and message
// arguments.
func cal074IncRequireEntries(t *testing.T, label, src string, diags []Diagnostic, want ...cal074IncExpect) {
	t.Helper()
	got := cal074Diags(diags)
	if len(got) != len(want) {
		t.Fatalf("%s: CAL074 count = %d, want %d: %+v", label, len(got), len(want), got)
	}
	for i, w := range want {
		d := got[i]
		if d.Start < 0 || d.End > len(src) || d.End < d.Start || src[d.Start:d.End] != w.entry {
			t.Fatalf("%s: CAL074[%d] span [%d,%d) = %q, want %q", label, i, d.Start, d.End, safeSlice(src, d.Start, d.End), w.entry)
		}
		if wantStart := strings.Index(src, w.entry); d.Start != wantStart {
			t.Fatalf("%s: CAL074[%d] Start = %d, want %d", label, i, d.Start, wantStart)
		}
		if wantLine := mustLineOf(t, src, "Name="+w.name); d.Line != wantLine || d.OriginalLine != wantLine {
			t.Fatalf("%s: CAL074[%d] line = %d/%d, want %d", label, i, d.Line, d.OriginalLine, wantLine)
		}
		if d.Severity != SeverityWarning || d.Fixed || d.MessageKey != i18n.MsgCAL074EmptyAction ||
			len(d.MessageArgs) != 1 || d.MessageArgs[0] != w.name {
			t.Fatalf("%s: CAL074[%d] = %+v, want unfixed warning for %q", label, i, d, w.name)
		}
	}
}

const (
	cal074IncRunEntry      = `{ 1;0;Action;Name=RunAct;OnAction=BEGIN EXIT; END; }`
	cal074IncRunEmptyEntry = `{ 1;0;Action;Name=RunAct;OnAction=BEGIN END; }`
)

func TestCAL074IncrementalOnActionEmptyTransitions(t *testing.T) {
	cfg := config.Default()
	for _, bom := range []string{"", "\xef\xbb\xbf"} {
		name := "noBOM"
		if bom != "" {
			name = "BOM"
		}
		t.Run(name, func(t *testing.T) {
			withCode := bom + cal074Page("      "+cal074IncRunEntry+"\n")
			empty := bom + cal074Page("      "+cal074IncRunEmptyEntry+"\n")
			cache := NewAnalyzeCache()

			got := requireAnalyzeParity(t, "base with EXIT", withCode, cfg, nil, cache, 0)
			cal074IncRequireEntries(t, "base with EXIT", withCode, got.Diagnostics)

			// Remove EXIT: the action becomes empty and must gain CAL074.
			for round := 0; round < 2; round++ {
				ds := cal074IncRequireFast(t, "EXIT removed", empty, cfg, cache)
				cal074IncRequireEntries(t, "EXIT removed", empty, ds,
					cal074IncExpect{name: "RunAct", entry: cal074IncRunEmptyEntry})

				// Restore EXIT: CAL074 must disappear.
				ds = cal074IncRequireFast(t, "EXIT restored", withCode, cfg, cache)
				cal074IncRequireEntries(t, "EXIT restored", withCode, ds)
			}
		})
	}
}

const (
	cal074IncFirstWithCode = "      { 1;0;Action;Name=First;\n        OnAction=BEGIN\n                   EXIT;\n                 END;\n      }\n"
	cal074IncFirstShifted  = "      { 1;0;Action;Name=First;\n        OnAction=BEGIN\n                   EXIT;\n                   // added one\n                   // added two\n                 END;\n      }\n"
	cal074IncFirstEmpty    = "      { 1;0;Action;Name=First;\n        OnAction=BEGIN\n                 END;\n      }\n"
	cal074IncSecond        = "      { 2;0;Action;Name=Second;CaptionML=ENU=Second; }\n"

	cal074IncFirstEntryEmpty = "{ 1;0;Action;Name=First;\n        OnAction=BEGIN\n                 END;\n      }"
	cal074IncSecondEntry     = "{ 2;0;Action;Name=Second;CaptionML=ENU=Second; }"
)

func TestCAL074IncrementalSecondActionSurvivesLineShifts(t *testing.T) {
	cfg := config.Default()
	for _, bom := range []string{"", "\xef\xbb\xbf"} {
		name := "noBOM"
		if bom != "" {
			name = "BOM"
		}
		t.Run(name, func(t *testing.T) {
			base := bom + cal074Page(cal074IncFirstWithCode+cal074IncSecond)
			shifted := bom + cal074Page(cal074IncFirstShifted+cal074IncSecond)
			empty := bom + cal074Page(cal074IncFirstEmpty+cal074IncSecond)
			cache := NewAnalyzeCache()

			got := requireAnalyzeParity(t, "base", base, cfg, nil, cache, 0)
			cal074IncRequireEntries(t, "base", base, got.Diagnostics,
				cal074IncExpect{name: "Second", entry: cal074IncSecondEntry})

			// Insert lines above Second inside First's OnAction body: Second's
			// line and byte offsets must move with the edit.
			ds := cal074IncRequireFast(t, "lines added above", shifted, cfg, cache)
			cal074IncRequireEntries(t, "lines added above", shifted, ds,
				cal074IncExpect{name: "Second", entry: cal074IncSecondEntry})

			ds = cal074IncRequireFast(t, "lines removed above", base, cfg, cache)
			cal074IncRequireEntries(t, "lines removed above", base, ds,
				cal074IncExpect{name: "Second", entry: cal074IncSecondEntry})

			// Empty First as well: both neighbours now carry CAL074 in order.
			ds = cal074IncRequireFast(t, "First emptied", empty, cfg, cache)
			cal074IncRequireEntries(t, "First emptied", empty, ds,
				cal074IncExpect{name: "First", entry: cal074IncFirstEntryEmpty},
				cal074IncExpect{name: "Second", entry: cal074IncSecondEntry})

			ds = cal074IncRequireFast(t, "First restored", base, cfg, cache)
			cal074IncRequireEntries(t, "First restored", base, ds,
				cal074IncExpect{name: "Second", entry: cal074IncSecondEntry})
		})
	}
}

const (
	cal074IncRunObjectEntry  = "      { 1;0;Action;Name=RunAct;RunObject=Page 21; }\n"
	cal074IncEmptyEntry      = "      { 2;0;Action;Name=EmptyAct;CaptionML=ENU=Empty; }\n"
	cal074IncEmptyActEntry   = "{ 2;0;Action;Name=EmptyAct;CaptionML=ENU=Empty; }"
	cal074IncHandlerWithCode = "      { 3;0;Action;Name=HandlerAct;OnAction=BEGIN EXIT; END; }\n"
	cal074IncHandlerEmpty    = "      { 3;0;Action;Name=HandlerAct;OnAction=BEGIN END; }\n"
	cal074IncHandlerEmptyEnt = "{ 3;0;Action;Name=HandlerAct;OnAction=BEGIN END; }"
	cal074IncProcCode        = `    VAR
      Counter@1000 : Integer;

    PROCEDURE Calc@1();
    BEGIN
      Counter := 1;
    END;

    BEGIN
    END.
`
)

// cal074IncPage builds a Page with the given ACTIONS entries and CODE section.
func cal074IncPage(actions, code string) string {
	return cal074PageHeader + actions + "    }\n  }\n  CODE\n  {\n" + code + "  }\n}\n"
}

func TestCAL074IncrementalNeighbourEditsNoFalsePositives(t *testing.T) {
	cfg := config.Default()
	actions := func(handler string) string {
		return cal074IncRunObjectEntry + cal074IncEmptyEntry + handler
	}
	withCode := cal074IncPage(actions(cal074IncHandlerWithCode), cal074IncProcCode)
	handlerEmpty := cal074IncPage(actions(cal074IncHandlerEmpty), cal074IncProcCode)
	procEdited := strings.Replace(handlerEmpty, "Counter := 1;", "Counter := 2;", 1)
	if procEdited == handlerEmpty {
		t.Fatal("test setup: procedure fragment not found")
	}
	cache := NewAnalyzeCache()

	// RunObject action never gets CAL074, the empty action always does.
	got := requireAnalyzeParity(t, "base", withCode, cfg, nil, cache, 0)
	cal074IncRequireEntries(t, "base", withCode, got.Diagnostics,
		cal074IncExpect{name: "EmptyAct", entry: cal074IncEmptyActEntry})

	ds := cal074IncRequireFast(t, "neighbour trigger emptied", handlerEmpty, cfg, cache)
	cal074IncRequireEntries(t, "neighbour trigger emptied", handlerEmpty, ds,
		cal074IncExpect{name: "EmptyAct", entry: cal074IncEmptyActEntry},
		cal074IncExpect{name: "HandlerAct", entry: cal074IncHandlerEmptyEnt})

	// Procedure edit in CODE must not duplicate or reset the untouched empty
	// action's CAL074.
	ds = cal074IncRequireFast(t, "procedure body edit", procEdited, cfg, cache)
	cal074IncRequireEntries(t, "procedure body edit", procEdited, ds,
		cal074IncExpect{name: "EmptyAct", entry: cal074IncEmptyActEntry},
		cal074IncExpect{name: "HandlerAct", entry: cal074IncHandlerEmptyEnt})

	ds = cal074IncRequireFast(t, "handler restored", withCode, cfg, cache)
	cal074IncRequireEntries(t, "handler restored", withCode, ds,
		cal074IncExpect{name: "EmptyAct", entry: cal074IncEmptyActEntry})
}

func TestCAL074IncrementalCodeunitBodyEditNoFalsePositive(t *testing.T) {
	cfg := config.Default()
	base := string(generateLargeCodeunit(8))
	cache := NewAnalyzeCache()
	requireAnalyzeParity(t, "base", base, cfg, nil, cache, 0)

	edited := mutateProc(base, "Process4", "usedglobal:=1;;", "usedglobal:=9;;")
	ds := cal074IncRequireFast(t, "procedure edit", edited, cfg, cache)
	if got := cal074Diags(ds); len(got) != 0 {
		t.Fatalf("codeunit must not produce CAL074: %+v", got)
	}

	onRun := strings.Replace(edited, "            rundate:=today;\r\n", "            rundate:=today;\r\n            // extra line\r\n", 1)
	ds = cal074IncRequireFast(t, "OnRun edit", onRun, cfg, cache)
	if got := cal074Diags(ds); len(got) != 0 {
		t.Fatalf("codeunit trigger edit must not produce CAL074: %+v", got)
	}
}

// TestAnalyzeCacheBodyEditSweepParity applies single-unit body edits to every
// testdata fixture and to synthetic Page documents with OnAction triggers, and
// compares each incremental result with cold ModeAnalyze. Line insertions and
// inner-body rewrites keep BEGIN/END; intact, so the fast path stays in use.
func TestAnalyzeCacheBodyEditSweepParity(t *testing.T) {
	cfg := config.Default()
	bom := "\xef\xbb\xbf"

	files, err := filepath.Glob(filepath.Join("..", "..", "testdata", "cases", "*", "input", "*"))
	if err != nil || len(files) == 0 {
		t.Fatalf("testdata fixtures not found: %v", err)
	}
	type sweepInput struct {
		name string
		data string
	}
	var inputs []sweepInput
	for _, path := range files {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		inputs = append(inputs, sweepInput{filepath.Base(filepath.Dir(filepath.Dir(path))) + "/" + filepath.Base(path), string(data)})
	}
	pageSrc := cal074IncPage(
		"      { 1;0;Action;Name=First;\n        OnAction=BEGIN\n                   EXIT;\n                   MESSAGE('x');\n                 END;\n      }\n"+
			"      { 2;0;Action;Name=Second;OnAction=BEGIN EXIT; END; }\n"+
			"      { 3;0;Action;Name=Third;OnAction=BEGIN END; }\n"+
			"      { 4;0;Action;Name=Fourth;RunObject=Page 21; }\n"+
			"      { 5;0;Action;Name=Fifth;CaptionML=ENU=Five; }\n"+
			"      { 6;0;Action;Name=Sixth;OnAction=BEGIN\n                   Counter := 1;\n                 END;\n      }\n",
		cal074IncProcCode)
	inputs = append(inputs,
		sweepInput{"synthetic/page", pageSrc},
		sweepInput{"synthetic/page-bom", bom + pageSrc},
		sweepInput{"synthetic/page-lf", strings.ReplaceAll(pageSrc, "\r\n", "\n")})

	steps, fastHits, parseErrs := 0, 0, 0
	check := func(label string, cache *AnalyzeCache, src string) {
		t.Helper()
		got, err := ProcessWithOptions([]byte(src), cfg, nil, ProcessOptions{Mode: ModeAnalyze, AnalyzeCache: cache})
		if err != nil {
			parseErrs++
			return
		}
		want, err := ProcessWithOptions([]byte(src), cfg, nil, ProcessOptions{Mode: ModeAnalyze})
		if err != nil {
			t.Fatalf("%s: cold ModeAnalyze: %v", label, err)
		}
		if !reflect.DeepEqual(got.Diagnostics, want.Diagnostics) {
			t.Errorf("%s: diagnostics parity mismatch: %s", label, firstDiagDiff(got.Diagnostics, want.Diagnostics))
		}
		steps++
		if cache.LastFastPathInfo().Used {
			fastHits++
		}
	}

	type lineEdit struct{ name, text string }
	for _, in := range inputs {
		prefix, raw := "", in.data
		if strings.HasPrefix(raw, bom) {
			prefix, raw = bom, raw[len(bom):]
		}
		np, err := parseAnalyzeInput([]byte(raw))
		if err != nil {
			t.Fatalf("%s: parse: %v", in.name, err)
		}
		eol := "\n"
		if strings.Contains(np.obj.Raw, "\r\n") {
			eol = "\r\n"
		}
		body := np.obj.Raw
		for ui, u := range buildUnitMeta(np.obj, np.cs).units {
			if u.bodyStart < 0 || u.bodyEnd < u.bodyStart {
				continue
			}
			label := in.name + " unit" + cacheUnitIndex(ui) + " " + u.key
			for p := u.bodyStart + 1; p < u.bodyEnd; p++ {
				if body[p-1] != '\n' {
					continue
				}
				for _, ed := range []lineEdit{
					{"comment", "      // sweep" + eol},
					{"exit", "      EXIT;" + eol},
					{"hardcoded", "      MESSAGE('Hello sweep world');" + eol},
					{"unresolved", "      zzsweepundecl := 1;" + eol},
				} {
					cache := NewAnalyzeCache()
					check(label+" base", cache, prefix+body)
					check(label+" "+ed.name+"@"+cacheUnitIndex(p), cache, prefix+body[:p]+ed.text+body[p:])
					check(label+" "+ed.name+" restore", cache, prefix+body)
				}
			}
			s, e := u.bodyStart, u.bodyEnd
			if e-s < 9 || !strings.EqualFold(body[s:s+5], "BEGIN") || !strings.EqualFold(body[e-4:e], "END;") {
				continue
			}
			for _, rep := range []lineEdit{
				{"inner-empty", ""},
				{"inner-exit", " EXIT; "},
				{"inner-msg", " MESSAGE('single'); "},
			} {
				cache := NewAnalyzeCache()
				check(label+" base", cache, prefix+body)
				check(label+" "+rep.name, cache, prefix+body[:s+5]+rep.text+body[e-4:])
				check(label+" "+rep.name+" restore", cache, prefix+body)
			}
		}
	}
	if parseErrs != 0 {
		t.Fatalf("sweep generated %d unparseable documents; edits must stay structurally valid", parseErrs)
	}
	if fastHits == 0 {
		t.Fatalf("sweep never used the incremental fast path (steps=%d)", steps)
	}
}
