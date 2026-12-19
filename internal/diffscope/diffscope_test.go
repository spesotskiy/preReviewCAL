package diffscope

import (
	"reflect"
	"strings"
	"sync"
	"testing"
)

func TestChangedLineNumbers(t *testing.T) {
	base := "BEGIN\n  A := 1;\n  B := 2;\n  C := 3;\nEND;"
	curr := "BEGIN\n  A := 1;\n  NewLine := 99;\n  B := 2;\n  C := 4;\nEND;"

	got := ChangedLineNumbers(base, curr)
	if !got[3] || !got[5] {
		t.Fatalf("expected lines 3 and 5 changed, got %+v", got)
	}
	if got[1] || got[2] || got[4] || got[6] {
		t.Fatalf("unexpected unchanged lines marked changed: %+v", got)
	}
}

// lazyBaseCodeunit has two same-named procedures (differing only in name
// case) plus a uniquely named one. Note: a local variable must not be named
// "Local" — cal's VAR-section parser stops at the LOCAL keyword.
const lazyBaseCodeunit = `OBJECT Codeunit 50000 Diff Scope Test
{
  CODE
  {
    PROCEDURE MyProc@1(Input@10 : Integer);
    VAR
      LocalVar@11 : Integer;
      Msg@12 : Text[20];
    BEGIN
      // a comment with UPPERCASE
      LocalVar := Input + 1;
      Msg := 'HELLO WORLD';
    END;

    PROCEDURE MYPROC@2();
    VAR
      Other@13 : Decimal;
    BEGIN
      Other := 2.5;
    END;

    PROCEDURE OtherProc@3();
    BEGIN
      EXIT(3);
    END;

    BEGIN
    END.
  }
}
`

var lazyMyProcTexts = []string{
	"procedure myproc ( input : integer ) ; var localvar : integer ; msg : text [ 20 ] ; begin localvar := input + 1 ; msg := 'hello world' ; end ;",
	"procedure myproc ( ) ; var other : decimal ; begin other := 2.5 ; end ;",
}

var lazyOtherProcTexts = []string{
	"procedure otherproc ( ) ; begin exit ( 3 ) ; end ;",
}

func buildLazyScope(t *testing.T) *FileScope {
	t.Helper()
	fs, err := Build([]byte(lazyBaseCodeunit), []byte(lazyBaseCodeunit), 0)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if fs == nil {
		t.Fatal("Build returned nil FileScope")
	}
	return fs
}

func TestOldProcTextsLazyExact(t *testing.T) {
	fs := buildLazyScope(t)

	// Laziness: Build must not have normalized anything yet; only the raw
	// texts (in declaration order) are stashed.
	if len(fs.oldProcs) != 0 {
		t.Fatalf("oldProcs pre-populated by Build: %v", fs.oldProcs)
	}
	if raws := fs.oldProcRaws["myproc"]; len(raws) != 2 {
		t.Fatalf("oldProcRaws[myproc] = %d entries, want 2", len(raws))
	}
	if raws := fs.oldProcRaws["otherproc"]; len(raws) != 1 {
		t.Fatalf("oldProcRaws[otherproc] = %d entries, want 1", len(raws))
	}

	// Exact normalized texts for both duplicates, in declaration order,
	// regardless of the case used by the caller. Comments are dropped,
	// @IDs stripped, identifiers/string literals lowercased.
	if got := fs.OldProcTexts("MyProc"); !reflect.DeepEqual(got, lazyMyProcTexts) {
		t.Fatalf("OldProcTexts(MyProc) = %q, want %q", got, lazyMyProcTexts)
	}
	if got := fs.OldProcTexts("MYPROC"); !reflect.DeepEqual(got, lazyMyProcTexts) {
		t.Fatalf("OldProcTexts(MYPROC) = %q, want %q", got, lazyMyProcTexts)
	}
	if got := fs.OldProcTexts("myproc"); !reflect.DeepEqual(got, lazyMyProcTexts) {
		t.Fatalf("OldProcTexts(myproc) = %q, want %q", got, lazyMyProcTexts)
	}
	if got := fs.OldProcTexts("OtherProc"); !reflect.DeepEqual(got, lazyOtherProcTexts) {
		t.Fatalf("OldProcTexts(OtherProc) = %q, want %q", got, lazyOtherProcTexts)
	}

	// Unknown procedure and nil receiver return nil, not an empty slice.
	if got := fs.OldProcTexts("Missing"); got != nil {
		t.Fatalf("OldProcTexts(Missing) = %q, want nil", got)
	}
	var nilScope *FileScope
	if got := nilScope.OldProcTexts("MyProc"); got != nil {
		t.Fatalf("nil receiver OldProcTexts = %q, want nil", got)
	}

	// Results are cached after first computation.
	if got := fs.oldProcs["myproc"]; !reflect.DeepEqual(got, lazyMyProcTexts) {
		t.Fatalf("cached oldProcs[myproc] = %q, want %q", got, lazyMyProcTexts)
	}
}

func TestOldProcTextsConcurrent(t *testing.T) {
	fs := buildLazyScope(t)

	const goroutines = 16
	names := []string{"MyProc", "MYPROC", "myproc", "OtherProc", "Missing"}
	results := make([][]string, goroutines)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for g := 0; g < goroutines; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			<-start
			// Several rounds to force contention on the lazy cache fill.
			for r := 0; r < 8; r++ {
				results[g] = fs.OldProcTexts(names[(g+r)%len(names)])
			}
			results[g] = fs.OldProcTexts(names[g%len(names)])
		}(g)
	}
	close(start)
	wg.Wait()

	for g := 0; g < goroutines; g++ {
		name := names[g%len(names)]
		var want []string
		switch name {
		case "OtherProc":
			want = lazyOtherProcTexts
		case "Missing":
			want = nil
		default:
			want = lazyMyProcTexts
		}
		if !reflect.DeepEqual(results[g], want) {
			t.Fatalf("goroutine %d OldProcTexts(%q) = %q, want %q", g, name, results[g], want)
		}
	}
}

func alphaCodeunit(body string) string {
	return "OBJECT Codeunit 50001 Alpha Test\n" +
		"{\n" +
		"  CODE\n" +
		"  {\n" +
		"    PROCEDURE Alpha@1();\n" +
		"    VAR\n" +
		"      Value@1000 : Integer;\n" +
		"    BEGIN\n" +
		body +
		"    END;\n" +
		"\n" +
		"    BEGIN\n" +
		"    END.\n" +
		"  }\n" +
		"}\n"
}

func procMode(t *testing.T, fs *FileScope, key string) Mode {
	t.Helper()
	scope, ok := fs.procScopes[key]
	if !ok || scope == nil {
		t.Fatalf("no proc scope for key %q (have %v)", key, fs.procScopes)
	}
	return scope.Mode
}

func TestBuildCRLFIdenticalProcModeSkip(t *testing.T) {
	base := alphaCodeunit("      Value := 1;\n")
	crflCurr := strings.ReplaceAll(base, "\n", "\r\n")

	fs, err := Build([]byte(base), []byte(crflCurr), 0)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if got := procMode(t, fs, "alpha#1"); got != ModeSkip {
		t.Fatalf("CRLF-vs-LF identical proc mode = %v, want ModeSkip", got)
	}

	// Byte-identical input also skips (fast equality path).
	fsSame, err := Build([]byte(base), []byte(base), 0)
	if err != nil {
		t.Fatalf("Build identical: %v", err)
	}
	if got := procMode(t, fsSame, "alpha#1"); got != ModeSkip {
		t.Fatalf("identical proc mode = %v, want ModeSkip", got)
	}
}

func TestBuildChangedProcModes(t *testing.T) {
	smallBase := alphaCodeunit("      Value := 1;\n")
	smallCurr := alphaCodeunit("      Value := 2;\n")

	// Changed procedure, unlimited size: ModeFull.
	fs, err := Build([]byte(smallBase), []byte(smallCurr), 0)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if got := procMode(t, fs, "alpha#1"); got != ModeFull {
		t.Fatalf("changed small proc mode = %v, want ModeFull", got)
	}

	// Changed procedure whose old body exceeds the limit: ModePartial.
	largeBase := alphaCodeunit("      Value := 1;\n      Value := Value + 1;\n      Value := Value + 1;\n")
	largeCurr := alphaCodeunit("      Value := 9;\n      Value := Value + 1;\n      Value := Value + 1;\n")
	fsPartial, err := Build([]byte(largeBase), []byte(largeCurr), 1)
	if err != nil {
		t.Fatalf("Build partial: %v", err)
	}
	if got := procMode(t, fsPartial, "alpha#1"); got != ModePartial {
		t.Fatalf("changed large proc mode = %v, want ModePartial", got)
	}

	// Same change with a generous limit stays ModeFull.
	fsFull, err := Build([]byte(largeBase), []byte(largeCurr), 100)
	if err != nil {
		t.Fatalf("Build full: %v", err)
	}
	if got := procMode(t, fsFull, "alpha#1"); got != ModeFull {
		t.Fatalf("changed large proc under limit mode = %v, want ModeFull", got)
	}
}

const lazyTableWithTrigger = `OBJECT Table 50201 Legacy Table
{
  OBJECT-PROPERTIES
  {
    Date=21.11.26;
  }
  PROPERTIES
  {
    OnInsert=VAR
               UntouchedVar@1000 : Integer;
             BEGIN
               untouchedvar:=1;;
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

func TestBuildCRLFIdenticalTriggerModeSkip(t *testing.T) {
	crflCurr := strings.ReplaceAll(lazyTableWithTrigger, "\n", "\r\n")
	fs, err := Build([]byte(lazyTableWithTrigger), []byte(crflCurr), 0)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(fs.triggerScopes) != 1 {
		t.Fatalf("triggerScopes = %d entries, want 1: %v", len(fs.triggerScopes), fs.triggerScopes)
	}
	for key, scope := range fs.triggerScopes {
		if scope.Mode != ModeSkip {
			t.Fatalf("CRLF-vs-LF identical trigger %q mode = %v, want ModeSkip", key, scope.Mode)
		}
	}

	changed := strings.Replace(lazyTableWithTrigger, "untouchedvar:=1;;", "untouchedvar:=2;;", 1)
	fsChanged, err := Build([]byte(lazyTableWithTrigger), []byte(changed), 0)
	if err != nil {
		t.Fatalf("Build changed trigger: %v", err)
	}
	if len(fsChanged.triggerScopes) != 1 {
		t.Fatalf("changed triggerScopes = %d entries, want 1", len(fsChanged.triggerScopes))
	}
	for key, scope := range fsChanged.triggerScopes {
		if scope.Mode != ModeFull {
			t.Fatalf("changed trigger %q mode = %v, want ModeFull", key, scope.Mode)
		}
	}
}

func TestBuildBrandNewFileNoBaseline(t *testing.T) {
	curr := alphaCodeunit("      Value := 1;\n")
	fs, err := Build(nil, []byte(curr), 0)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if fs == nil {
		t.Fatal("Build returned nil FileScope")
	}
	if !fs.NoBaseline {
		t.Fatalf("brand-new file NoBaseline = false, want true (scope %+v)", fs)
	}
	if fs.Enabled {
		t.Fatalf("brand-new file Enabled = true, want false")
	}
	if got := fs.OldProcTexts("Alpha"); got != nil {
		t.Fatalf("brand-new OldProcTexts(Alpha) = %q, want nil", got)
	}
	if !fs.HasDiff() {
		t.Fatalf("brand-new HasDiff = false, want true")
	}
}

func TestNormalizeEOL(t *testing.T) {
	cases := []struct{ in, want string }{
		{"", ""},
		{"no newline at all", "no newline at all"},
		{"a\nb\nc", "a\nb\nc"},
		{"a\r\nb\r\nc", "a\nb\nc"},
		{"a\rb", "a\rb"},
		{"\r\n", "\n"},
	}
	for _, tc := range cases {
		if got := normalizeEOL(tc.in); got != tc.want {
			t.Errorf("normalizeEOL(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
