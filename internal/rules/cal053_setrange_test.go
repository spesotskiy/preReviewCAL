package rules

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/objectfile"
)

func cal053Config() *config.Config {
	cfg := config.AllDisabled()
	cfg.SetRuleEnabled(config.RuleSetRangeFilter, true)
	return cfg
}

func processCAL053Only(t *testing.T, src string) *Result {
	t.Helper()
	root := repoRoot(t)
	cfg := cal053Config()
	ws := objectfile.NewWorkspaceIndex(filepath.Join(root, "testdata", "symbols"), cfg.FileNaming)
	res, err := Process([]byte(src), cfg, ws)
	if err != nil {
		t.Fatalf("Process failed: %v", err)
	}
	return res
}

func cal053Diags(diags []Diagnostic) []Diagnostic {
	var out []Diagnostic
	for _, d := range diags {
		if d.Rule == config.RuleSetRangeFilter {
			out = append(out, d)
		}
	}
	return out
}

func mustLineOf(t *testing.T, src, substr string) int {
	t.Helper()
	for i, line := range strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n") {
		if strings.Contains(line, substr) {
			return i + 1
		}
	}
	t.Fatalf("line containing %q not found", substr)
	return 0
}

func expectCAL053At(t *testing.T, res *Result, line int, op string) {
	t.Helper()
	want := fmt.Sprintf("filter operator '%s' in SETRANGE argument; use SETFILTER instead (LC0008)", op)
	for _, d := range cal053Diags(res.Diagnostics) {
		if d.Line == line && d.Message == want {
			if d.Severity != SeverityWarning || d.Fixed {
				t.Errorf("diagnostic at line %d must be SeverityWarning with Fixed=false, got %+v", line, d)
			}
			return
		}
	}
	t.Errorf("expected CAL053 warning %q at line %d, got %+v", want, line, cal053Diags(res.Diagnostics))
}

const cal053PositiveObject = `OBJECT Codeunit 50053 SETRANGE Filter Ops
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
    PROCEDURE FilterViolations@1(SearchTextP@1000 : Text[50]);
    VAR
      ItemL@1001 : Record 27;
    BEGIN
      ItemL.SETRANGE("No.", '<>0');
      ItemL.SETRANGE("Unit Price", '>0');
      ItemL.SETRANGE("Vendor No.", 'V1|V2');
      ItemL.SETRANGE("No.", 'A..Z');
      ItemL.SETRANGE("Name", '*TEST*');
      ItemL.SETRANGE("Vendor No.", '@abc');
      ItemL.SETRANGE("Vendor No.", 'A&B');
      ItemL.SETRANGE("No.", '1000', 'A..Z');
      ItemL.SETRANGE("Name", '*' + SearchTextP + '*');
      ItemL.SETRANGE("No.", 'PLAIN' + '<>');
      SETRANGE("No.", 'X*');
    END;

    BEGIN
    END.
  }
}
`

func TestCAL053PositiveCases(t *testing.T) {
	res := processCAL053Only(t, cal053PositiveObject)
	diags := cal053Diags(res.Diagnostics)
	if len(diags) != 11 {
		t.Fatalf("expected 11 CAL053 diagnostics, got %d: %+v", len(diags), diags)
	}
	expectCAL053At(t, res, mustLineOf(t, cal053PositiveObject, `ItemL.SETRANGE("No.", '<>0');`), "<>")
	expectCAL053At(t, res, mustLineOf(t, cal053PositiveObject, `ItemL.SETRANGE("Unit Price", '>0');`), ">")
	expectCAL053At(t, res, mustLineOf(t, cal053PositiveObject, `ItemL.SETRANGE("Vendor No.", 'V1|V2');`), "|")
	expectCAL053At(t, res, mustLineOf(t, cal053PositiveObject, `ItemL.SETRANGE("No.", 'A..Z');`), "..")
	expectCAL053At(t, res, mustLineOf(t, cal053PositiveObject, `ItemL.SETRANGE("Name", '*TEST*');`), "*")
	expectCAL053At(t, res, mustLineOf(t, cal053PositiveObject, `ItemL.SETRANGE("Vendor No.", '@abc');`), "@")
	expectCAL053At(t, res, mustLineOf(t, cal053PositiveObject, `ItemL.SETRANGE("Vendor No.", 'A&B');`), "&")
	expectCAL053At(t, res, mustLineOf(t, cal053PositiveObject, `ItemL.SETRANGE("No.", '1000', 'A..Z');`), "..")
	expectCAL053At(t, res, mustLineOf(t, cal053PositiveObject, `ItemL.SETRANGE("Name", '*' + SearchTextP + '*');`), "*")
	expectCAL053At(t, res, mustLineOf(t, cal053PositiveObject, `ItemL.SETRANGE("No.", 'PLAIN' + '<>');`), "<>")
	expectCAL053At(t, res, mustLineOf(t, cal053PositiveObject, `SETRANGE("No.", 'X*');`), "*")

	if res.Changed {
		t.Errorf("CAL053 is check-only, output bytes must not change")
	}
}

func TestCAL053NegativeCases(t *testing.T) {
	src := `OBJECT Codeunit 50053 Clean SETRANGE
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
    VAR
      RegexHelper@1002 : DotNet "System.Text.RegularExpressions.Regex";
      AutoObj@1003 : Automation "{00020430-0000-0000-C000-000000000046}";

    PROCEDURE CleanCalls@1(SearchTextP@1000 : Text[50]);
    VAR
      ItemL@1001 : Record 27;
      MyOcx@1004 : OCX "Some.Control";
      FilterRefL@1005 : FieldRef;
      DateL@1006 : Date;
    BEGIN
      ItemL.SETRANGE("No.", 'ITEM-001');
      ItemL.SETRANGE("E-Mail", 'user@company.com');
      ItemL.SETRANGE("E-Mail", 'a@b.com');
      ItemL.SETRANGE("Blocked");
      ItemL.SETRANGE("Blocked", TRUE);
      ItemL.SETRANGE("Vendor No.", 'V-1');
      ItemL.SETRANGE("Last Date Filter", DateL);
      ItemL.SETFILTER("No.", '<>''''');
      ItemL.SETFILTER("Name", '*TEST*|@abc');
      ItemL.SETRANGE("No.", '' + SearchTextP + '');
      RegexHelper.SetRange('*', 'x');
      AutoObj.SetRange('A..Z');
      MyOcx.SetRange('A&B');
      FilterRefL.SETRANGE('<>', 'ZZ');
      // SETRANGE("No.", 'A..Z'); in a comment must not be flagged
      ItemL.SETRANGE("No.", '1234');
    END;

    BEGIN
    END.
  }
}
`
	res := processCAL053Only(t, src)
	if diags := cal053Diags(res.Diagnostics); len(diags) != 0 {
		t.Errorf("expected no CAL053 diagnostics, got %+v", diags)
	}
	if res.Changed {
		t.Errorf("CAL053 is check-only, output bytes must not change")
	}
}

const cal053TableObject = `OBJECT Table 50053 SETRANGE Triggers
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
    OnInsert=BEGIN
               ItemL.SETRANGE("No.", 'A..Z');
             END;

  }
  FIELDS
  {
    { 1   ;   ;No.               ;Code20         ;OnValidate=BEGIN
                                                    ItemL.SetRange("No.", 'X*');
                                                  END; }
  }
  CODE
  {
    VAR
      ItemL@1000 : Record 27;

    BEGIN
    END.
  }
}
`

func TestCAL053EmbeddedTriggers(t *testing.T) {
	res := processCAL053Only(t, cal053TableObject)
	diags := cal053Diags(res.Diagnostics)
	if len(diags) != 2 {
		t.Fatalf("expected 2 CAL053 diagnostics in embedded triggers, got %+v", diags)
	}
	expectCAL053At(t, res, mustLineOf(t, cal053TableObject, `ItemL.SETRANGE("No.", 'A..Z');`), "..")
	expectCAL053At(t, res, mustLineOf(t, cal053TableObject, `ItemL.SetRange("No.", 'X*');`), "*")
	if res.Changed {
		t.Errorf("CAL053 is check-only, output bytes must not change")
	}
}

func TestCAL053ConfigDisabled(t *testing.T) {
	root := repoRoot(t)
	cfg := config.Default()
	cfg.SetRuleEnabled(config.RuleSetRangeFilter, false)
	ws := objectfile.NewWorkspaceIndex(root+"/testdata/symbols", cfg.FileNaming)
	res, err := Process([]byte(cal053PositiveObject), cfg, ws)
	if err != nil {
		t.Fatalf("Process failed: %v", err)
	}
	if diags := cal053Diags(res.Diagnostics); len(diags) != 0 {
		t.Errorf("disabled CAL053 must not report, got %+v", diags)
	}
}

func TestCAL053DefaultPipelineCheckOnly(t *testing.T) {
	src := `OBJECT Codeunit 50055 CAL053 Pipeline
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
    VAR
      ItemL@1000 : Record 27;

    PROCEDURE ApplyFilters@1(SearchTextP@1000 : Text[50]);
    BEGIN
      ItemL.SETRANGE("Name", '*' + SearchTextP + '*');
      ItemL.SETRANGE("No.");
      ItemL.SETFILTER("No.", '<>''''');
    END;

    BEGIN
    END.
  }
}
`
	res, out := processTestObject(t, src)
	diags := cal053Diags(res.Diagnostics)
	if len(diags) != 1 {
		t.Fatalf("expected 1 CAL053 diagnostic through the default pipeline, got %+v", diags)
	}
	if diags[0].Fixed || diags[0].Severity != SeverityWarning {
		t.Errorf("CAL053 diagnostic must be an unfixed warning: %+v", diags[0])
	}
	if res.Changed {
		t.Errorf("already clean file must stay byte-identical, got:\n%s", out)
	}
}

func TestCAL053DiffModes(t *testing.T) {
	filler := strings.Repeat("      CounterL := CounterL + 1;\n", 52)

	base := `OBJECT Codeunit 50054 CAL053 Diff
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
    OnInsert=BEGIN
               ItemL.SETRANGE("No.", 'A..Z');
             END;

  }
  CODE
  {
    VAR
      ItemL@1000 : Record 27;

    PROCEDURE UntouchedProc@1;
    BEGIN
      ItemL.SETRANGE("No.", '*X*');
    END;

    PROCEDURE ChangedSmallProc@2(ValueP@1000 : Integer);
    VAR
      CounterL@1001 : Integer;
    BEGIN
      CounterL := ValueP;
      ItemL.SETRANGE("Vendor No.", 'A&B');
    END;

    PROCEDURE LargeOldProc@3(ValueP@1000 : Integer);
    VAR
      CounterL@1001 : Integer;
    BEGIN
      CounterL := ValueP;
` + filler + `      ItemL.SETRANGE("No.", 'OLD..RANGE');
    END;

    BEGIN
    END.
  }
}
`

	modified := strings.Replace(base, `      CounterL := ValueP;
      ItemL.SETRANGE("Vendor No.", 'A&B');`,
		`      CounterL := ValueP + 1;
      ItemL.SETRANGE("Vendor No.", 'A&B');`, 1)
	modified = strings.Replace(modified, `      ItemL.SETRANGE("No.", 'OLD..RANGE');`,
		`      ItemL.SETRANGE("No.", 'NEW*');
      ItemL.SETRANGE("No.", 'OLD..RANGE');`, 1)

	root := repoRoot(t)
	cfg := cal053Config()
	ws := objectfile.NewWorkspaceIndex(root+"/testdata/symbols", cfg.FileNaming)
	res, err := ProcessDiff([]byte(base), []byte(modified), cfg, ws)
	if err != nil {
		t.Fatalf("ProcessDiff failed: %v", err)
	}

	diags := cal053Diags(res.Diagnostics)
	if len(diags) != 2 {
		t.Fatalf("expected 2 CAL053 diagnostics in diff mode, got %+v", diags)
	}
	// ModeSkip: untouched proc and unchanged PROPERTIES trigger are not scanned.
	if line := mustLineOf(t, modified, `ItemL.SETRANGE("No.", '*X*');`); containsLine(diags, line) {
		t.Errorf("ModeSkip unit (UntouchedProc) must not be reported at line %d", line)
	}
	if line := mustLineOf(t, modified, `ItemL.SETRANGE("No.", 'A..Z');`); containsLine(diags, line) {
		t.Errorf("ModeSkip trigger must not be reported at line %d", line)
	}
	// ModeFull: the whole changed small procedure is scanned, incl. unchanged lines.
	expectCAL053At(t, res, mustLineOf(t, modified, `ItemL.SETRANGE("Vendor No.", 'A&B');`), "&")
	// ModePartial: only the changed large-proc line is reported; the untouched
	// 'OLD..RANGE' line is not.
	expectCAL053At(t, res, mustLineOf(t, modified, `ItemL.SETRANGE("No.", 'NEW*');`), "*")
	if containsLine(diags, mustLineOf(t, modified, `ItemL.SETRANGE("No.", 'OLD..RANGE');`)) {
		t.Errorf("ModePartial must not report unchanged 'OLD..RANGE' line")
	}
	if res.Changed {
		t.Errorf("CAL053 is check-only, output bytes must not change in diff mode")
	}

	// Full-file mode (no diff): everything, including the skipped units, is scanned.
	fullRes := processCAL053Only(t, base)
	if n := len(cal053Diags(fullRes.Diagnostics)); n != 4 {
		t.Errorf("expected 4 CAL053 diagnostics in full-file mode, got %d: %+v", n, cal053Diags(fullRes.Diagnostics))
	}
}

func containsLine(diags []Diagnostic, line int) bool {
	for _, d := range diags {
		if d.Line == line {
			return true
		}
	}
	return false
}
