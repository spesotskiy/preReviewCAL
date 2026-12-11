package rules

import (
	"path/filepath"
	"strings"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/objectfile"
)

// suffixExcludeObject is a dirty NAV 2017 codeunit exercising four independent
// rules: CAL001 (removes Unused), CAL033 (keyword casing), CAL010 (Total ->
// TotalL) and CAL011 (ItemNo/Qty -> ItemNoP/QtyP plus a warning-only
// [EventSubscriber] parameter).
const suffixExcludeObject = `OBJECT Codeunit 50100 Suffix Exclude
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
    procedure Process@1(ItemNo@1000 : Code[20];Qty@1001 : Decimal);
    var
      Total@1002 : Decimal;
      Unused@1003 : Integer;
    begin
      total := qty;
      message('%1 %2', itemno, total);
    end;

    [EventSubscriber(Codeunit,80,OnAfterPostSalesDoc,'',false,false)]
    LOCAL PROCEDURE OnAfterPost@2(VAR SalesHeader@1000 : Record 36);
    BEGIN
      SalesHeader.TESTFIELD("No.");
    END;

    BEGIN
    END.
  }
}
`

// Diff-mode fixtures: Current adds a brand-new dirty procedure to Base, so the
// procedure is fully in scope for every rule in diff mode.
const suffixExcludeBase = `OBJECT Codeunit 50101 Suffix Exclude Diff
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
    PROCEDURE Existing@1(CodeP@1000 : Code[10]);
    BEGIN
      MESSAGE('%1', CodeP);
    END;

    BEGIN
    END.
  }
}
`

const suffixExcludeCurrent = `OBJECT Codeunit 50101 Suffix Exclude Diff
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
    PROCEDURE Existing@1(CodeP@1000 : Code[10]);
    BEGIN
      MESSAGE('%1', CodeP);
    END;

    procedure Added@2(DocNo@1000 : Code[20]);
    var
      Counter@1001 : Integer;
    begin
      counter := 1;
      message('%1 %2', docno, counter);
    end;

    BEGIN
    END.
  }
}
`

func suffixExcludeWorkspace(t *testing.T, cfg *config.Config) *objectfile.WorkspaceIndex {
	t.Helper()
	return objectfile.NewWorkspaceIndex(filepath.Join(repoRoot(t), "testdata", "symbols"), cfg.FileNaming)
}

func countDiagnostics(res *Result, rule string) int {
	n := 0
	for _, d := range res.Diagnostics {
		if d.Rule == rule {
			n++
		}
	}
	return n
}

func TestSuffixExcludeSkipsTestFolder(t *testing.T) {
	cfg := config.Default()
	ws := suffixExcludeWorkspace(t, cfg)

	res, err := ProcessWithOptions([]byte(suffixExcludeObject), cfg, ws,
		ProcessOptions{FilePath: "TEST/c50100 - Test Obj.txt"})
	if err != nil {
		t.Fatalf("ProcessWithOptions failed: %v", err)
	}
	out := string(res.Output)

	// CAL010 / CAL011 fully skipped: no suffixes, no diagnostics at all.
	if strings.Contains(out, "TotalL") || strings.Contains(out, "ItemNoP") || strings.Contains(out, "QtyP") {
		t.Errorf("TEST/ object must not get L/P suffixes:\n%s", out)
	}
	if !strings.Contains(out, "Total@1002") || !strings.Contains(out, "ItemNo@1000") || !strings.Contains(out, "Qty@1001") {
		t.Errorf("declarations must stay unchanged:\n%s", out)
	}
	if n := countDiagnostics(res, config.RuleLocalVarSuffix); n != 0 {
		t.Errorf("CAL010 must be excluded for TEST/, got %d diagnostics", n)
	}
	if n := countDiagnostics(res, config.RuleParamSuffix); n != 0 {
		t.Errorf("CAL011 (incl. EventSubscriber warning) must be excluded for TEST/, got %d diagnostics", n)
	}

	// All other enabled rules still run on the same file.
	if strings.Contains(out, "Unused@1003") {
		t.Errorf("CAL001 must still remove the unused local:\n%s", out)
	}
	if !strings.Contains(out, "PROCEDURE Process@1") || !strings.Contains(out, "MESSAGE('%1 %2'") {
		t.Errorf("CAL033 keyword casing must still run:\n%s", out)
	}
}

func TestSuffixExcludeAppliesToNavFolder(t *testing.T) {
	cfg := config.Default()
	ws := suffixExcludeWorkspace(t, cfg)

	res, err := ProcessWithOptions([]byte(suffixExcludeObject), cfg, ws,
		ProcessOptions{FilePath: "NAV/c50100 - Prod Obj.txt"})
	if err != nil {
		t.Fatalf("ProcessWithOptions failed: %v", err)
	}
	out := string(res.Output)

	if !strings.Contains(out, "ItemNoP@1000") || !strings.Contains(out, "QtyP@1001") {
		t.Errorf("CAL011 must rename parameters in NAV/:\n%s", out)
	}
	if !strings.Contains(out, "TotalL@1002") || !strings.Contains(out, "TotalL := QtyP;") {
		t.Errorf("CAL010 must rename local variables in NAV/:\n%s", out)
	}
	if !hasUnfixedDiagnostic(res.Diagnostics, config.RuleParamSuffix) {
		t.Errorf("CAL011 must still warn on the [EventSubscriber] parameter in NAV/: %+v", res.Diagnostics)
	}
	if countDiagnostics(res, config.RuleLocalVarSuffix) == 0 {
		t.Errorf("CAL010 must report its renames in NAV/")
	}
}

// Backwards compatibility: the legacy entry points know nothing about paths and
// must keep enforcing CAL010 / CAL011 everywhere, including TEST/ files.
func TestSuffixExcludeLegacySignaturesUnaffected(t *testing.T) {
	cfg := config.Default()
	ws := suffixExcludeWorkspace(t, cfg)

	res, err := Process([]byte(suffixExcludeObject), cfg, ws)
	if err != nil {
		t.Fatalf("Process failed: %v", err)
	}
	if !strings.Contains(string(res.Output), "TotalL@1002") || !strings.Contains(string(res.Output), "ItemNoP@1000") {
		t.Errorf("Process() must keep applying CAL010/CAL011:\n%s", string(res.Output))
	}
	if countDiagnostics(res, config.RuleParamSuffix) == 0 {
		t.Errorf("Process() must keep the CAL011 EventSubscriber warning")
	}
}

func TestSuffixExcludeRulesIndependently(t *testing.T) {
	t.Run("only CAL010 excluded", func(t *testing.T) {
		// Clearing CAL011's pattern leaves CAL010 with the default TEST/ exclusion.
		cfg, err := config.Parse([]byte(`{"rules":{"CAL011":{"excludePattern":""}}}`))
		if err != nil {
			t.Fatal(err)
		}
		res, err := ProcessWithOptions([]byte(suffixExcludeObject), cfg, suffixExcludeWorkspace(t, cfg),
			ProcessOptions{FilePath: "TEST/c50100 - Test Obj.txt"})
		if err != nil {
			t.Fatal(err)
		}
		out := string(res.Output)
		if strings.Contains(out, "TotalL") {
			t.Errorf("CAL010 keeps the TEST/ default -> Total must stay:\n%s", out)
		}
		if !strings.Contains(out, "ItemNoP@1000") || !strings.Contains(out, "QtyP@1001") {
			t.Errorf("CAL011 exclusion cleared -> params must be renamed:\n%s", out)
		}
		if countDiagnostics(res, config.RuleLocalVarSuffix) != 0 {
			t.Errorf("no CAL010 diagnostics expected when CAL010 is excluded: %+v", res.Diagnostics)
		}
		if countDiagnostics(res, config.RuleParamSuffix) == 0 {
			t.Errorf("CAL011 diagnostics expected when only CAL010 is excluded")
		}
	})

	t.Run("only CAL011 excluded", func(t *testing.T) {
		cfg, err := config.Parse([]byte(`{"rules":{"CAL010":{"excludePattern":""}}}`))
		if err != nil {
			t.Fatal(err)
		}
		res, err := ProcessWithOptions([]byte(suffixExcludeObject), cfg, suffixExcludeWorkspace(t, cfg),
			ProcessOptions{FilePath: "TEST/c50100 - Test Obj.txt"})
		if err != nil {
			t.Fatal(err)
		}
		out := string(res.Output)
		if !strings.Contains(out, "TotalL@1002") {
			t.Errorf("CAL010 exclusion cleared -> locals must be renamed:\n%s", out)
		}
		if strings.Contains(out, "ItemNoP") || strings.Contains(out, "QtyP") {
			t.Errorf("CAL011 keeps the TEST/ default -> params must stay:\n%s", out)
		}
		if countDiagnostics(res, config.RuleLocalVarSuffix) == 0 {
			t.Errorf("CAL010 diagnostics expected when only CAL011 is excluded")
		}
		// Including the [EventSubscriber] parameter warning.
		if countDiagnostics(res, config.RuleParamSuffix) != 0 {
			t.Errorf("no CAL011 diagnostics expected when CAL011 is excluded: %+v", res.Diagnostics)
		}
	})
}

func TestSuffixExcludeClearedPatternReEnables(t *testing.T) {
	cfg, err := config.Parse([]byte(`{"rules":{
		"CAL010":{"excludePattern":""},
		"CAL011":{"excludePattern":""}
	}}`))
	if err != nil {
		t.Fatal(err)
	}
	ws := suffixExcludeWorkspace(t, cfg)

	res, err := ProcessWithOptions([]byte(suffixExcludeObject), cfg, ws,
		ProcessOptions{FilePath: "TEST/c50100 - Test Obj.txt"})
	if err != nil {
		t.Fatal(err)
	}
	out := string(res.Output)
	if !strings.Contains(out, "TotalL@1002") || !strings.Contains(out, "ItemNoP@1000") || !strings.Contains(out, "QtyP@1001") {
		t.Errorf("clearing excludePattern must re-enable CAL010/CAL011 for TEST/:\n%s", out)
	}
	if !hasUnfixedDiagnostic(res.Diagnostics, config.RuleParamSuffix) {
		t.Errorf("clearing excludePattern must restore the CAL011 EventSubscriber warning: %+v", res.Diagnostics)
	}
}

func TestSuffixExcludeCustomPattern(t *testing.T) {
	cfg, err := config.Parse([]byte(`{"rules":{
		"CAL010":{"excludePattern":"(^|/)Nav/"},
		"CAL011":{"excludePattern":"(^|/)Nav/"}
	}}`))
	if err != nil {
		t.Fatal(err)
	}
	ws := suffixExcludeWorkspace(t, cfg)

	// Default TEST/ exclusion is gone: TEST/ files are enforced again.
	testRes, err := ProcessWithOptions([]byte(suffixExcludeObject), cfg, ws,
		ProcessOptions{FilePath: "TEST/c50100 - Test Obj.txt"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(testRes.Output), "TotalL@1002") {
		t.Errorf("custom pattern must replace the TEST/ default:\n%s", string(testRes.Output))
	}

	// Nav/ is now excluded (case-insensitive custom pattern).
	navRes, err := ProcessWithOptions([]byte(suffixExcludeObject), cfg, ws,
		ProcessOptions{FilePath: "Nav/c50100 - Prod Obj.txt"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(navRes.Output), "TotalL") || strings.Contains(string(navRes.Output), "ItemNoP") {
		t.Errorf("custom pattern must exclude Nav/:\n%s", string(navRes.Output))
	}
}

// CAL010 also owns the task 1.5 builtin renames (global WorkDate -> WorkDateG,
// Return Value Time -> TimeL): the path exclusion must skip those too.
func TestSuffixExcludeSkipsBuiltinRenames(t *testing.T) {
	src := `OBJECT Codeunit 50105 Builtin Suffix Exclude
{
  OBJECT-PROPERTIES
  {
    Date=28.11.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    VAR
      WorkDate@1000 : Date;

    PROCEDURE TouchGlobal@1(Value@1000 : Code[10]) Time : Time;
    BEGIN
      WorkDate := TODAY();
      Time := DT2TIME(WorkDate);
      MESSAGE('%1 %2', Time, Value);
    END;

    BEGIN
    END.
  }
}
`
	cfg := config.Default()
	ws := suffixExcludeWorkspace(t, cfg)

	t.Run("NAV", func(t *testing.T) {
		res, err := ProcessWithOptions([]byte(src), cfg, ws,
			ProcessOptions{FilePath: "NAV/c50105 - Prod Builtin.txt"})
		if err != nil {
			t.Fatal(err)
		}
		out := string(res.Output)
		if !strings.Contains(out, "WorkDateG@1000 : Date;") || !strings.Contains(out, ") TimeL : Time;") {
			t.Errorf("expected builtin renames in NAV/:\n%s", out)
		}
		if !strings.Contains(out, "ValueP@1000") {
			t.Errorf("expected CAL011 param rename in NAV/:\n%s", out)
		}
	})

	t.Run("TEST", func(t *testing.T) {
		res, err := ProcessWithOptions([]byte(src), cfg, ws,
			ProcessOptions{FilePath: "TEST/c50105 - Test Builtin.txt"})
		if err != nil {
			t.Fatal(err)
		}
		out := string(res.Output)
		if !strings.Contains(out, "WorkDate@1000 : Date;") || strings.Contains(out, "WorkDateG") || strings.Contains(out, "TimeL") {
			t.Errorf("CAL010 builtin renames must be skipped for TEST/:\n%s", out)
		}
		if strings.Contains(out, "ValueP") {
			t.Errorf("CAL011 param rename must be skipped for TEST/:\n%s", out)
		}
		if countDiagnostics(res, config.RuleLocalVarSuffix)+countDiagnostics(res, config.RuleParamSuffix) != 0 {
			t.Errorf("no suffix diagnostics expected for TEST/: %+v", res.Diagnostics)
		}
	})
}

func TestSuffixExcludeDiffMode(t *testing.T) {
	cfg := config.Default()
	ws := suffixExcludeWorkspace(t, cfg)

	t.Run("TEST", func(t *testing.T) {
		res, err := ProcessDiffWithOptions([]byte(suffixExcludeBase), []byte(suffixExcludeCurrent), cfg, ws,
			ProcessOptions{FilePath: "TEST/c50101 - Test Diff.txt"})
		if err != nil {
			t.Fatal(err)
		}
		out := string(res.Output)
		if strings.Contains(out, "CounterL") || strings.Contains(out, "DocNoP") {
			t.Errorf("diff mode must skip CAL010/CAL011 for TEST/:\n%s", out)
		}
		// Other rules still run on the added procedure.
		if !strings.Contains(out, "PROCEDURE Added@2") {
			t.Errorf("CAL033 must still run in diff mode:\n%s", out)
		}
	})

	t.Run("NAV", func(t *testing.T) {
		res, err := ProcessDiffWithOptions([]byte(suffixExcludeBase), []byte(suffixExcludeCurrent), cfg, ws,
			ProcessOptions{FilePath: "NAV/c50101 - Prod Diff.txt"})
		if err != nil {
			t.Fatal(err)
		}
		out := string(res.Output)
		if !strings.Contains(out, "DocNoP@1000") || !strings.Contains(out, "CounterL@1001") {
			t.Errorf("diff mode must apply CAL010/CAL011 in NAV/:\n%s", out)
		}
	})
}

// Windows-style and absolute paths must be normalized before matching.
func TestSuffixExcludePathForms(t *testing.T) {
	cfg := config.Default()
	ws := suffixExcludeWorkspace(t, cfg)

	for _, path := range []string{
		`TEST\c50100 - Test Obj.txt`,
		"./TEST/c50100 - Test Obj.txt",
		"src/TEST/sub/c50100 - Test Obj.txt",
	} {
		res, err := ProcessWithOptions([]byte(suffixExcludeObject), cfg, ws, ProcessOptions{FilePath: path})
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(res.Output), "TotalL") {
			t.Errorf("CAL010 must be skipped for path %q", path)
		}
	}

	for _, path := range []string{
		`NAV\c50100 - Prod Obj.txt`,
		"NAV/TESTDATA/c50100 - Prod Obj.txt",
		"NAV/c50100 - Test Helper.txt",
	} {
		res, err := ProcessWithOptions([]byte(suffixExcludeObject), cfg, ws, ProcessOptions{FilePath: path})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(res.Output), "TotalL") {
			t.Errorf("CAL010 must run for path %q", path)
		}
	}
}
