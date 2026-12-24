package rules

import (
	"fmt"
	"strings"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/objectfile"
)

// t13Codeunit wraps CODE-section declarations in a minimal Codeunit whose
// trailing BEGIN END. block is appended here.
func t13Codeunit(code string) string {
	return fmt.Sprintf(`OBJECT Codeunit 50130 CAL013 Temp Prefix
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
%s    BEGIN
    END.
  }
}
`, code)
}

func t13Parse(t *testing.T, src string) *objectfile.ObjectFile {
	t.Helper()
	obj, err := objectfile.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	return obj
}

// t13Run applies runTempPrefixRule to src and returns the edited text together
// with the diagnostics. SpanEdits are validated before they are applied.
func t13Run(t *testing.T, src string, cfg *config.Config, fs *diffscope.FileScope) (string, []Diagnostic) {
	t.Helper()
	obj := t13Parse(t, src)
	edits, diags := runTempPrefixRule(obj, cfg, fs)
	assertValidSpanEdits(t, obj.Raw, edits)
	return string(obj.ApplyEdits(edits)), diags
}

func t13Cfg(t *testing.T, json string) *config.Config {
	t.Helper()
	cfg, err := config.Parse([]byte(json))
	if err != nil {
		t.Fatalf("config.Parse(%s): %v", json, err)
	}
	return cfg
}

func t13Line(src, marker string) int {
	idx := strings.Index(src, marker)
	if idx < 0 {
		panic("marker not found: " + marker)
	}
	return strings.Count(src[:idx], "\n") + 1
}

func t13WantDiag(t *testing.T, d Diagnostic, sev Severity, line int, fixed bool, key string) {
	t.Helper()
	if d.Rule != config.RuleTempPrefix || d.Severity != sev || d.Line != line || d.Fixed != fixed || d.MessageKey != key {
		t.Fatalf("diag = %+v, want rule CAL013 severity %s line %d fixed %t key %s", d, sev, line, fixed, key)
	}
}

func t13WantText(t *testing.T, got, want string) {
	t.Helper()
	if got != want {
		t.Fatalf("output mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", got, want)
	}
}

const t13LocalIn = `    PROCEDURE Calc@1();
    VAR
      CustL@1000 : TEMPORARY Record 18;
      Cnt@1001 : Integer;
    BEGIN
      CustL.INIT;
      CustL.Name := 'CustL';
      // CustL stays in comments
      Cnt := CustL.Balance;
    END;

`

const t13LocalOut = `    PROCEDURE Calc@1();
    VAR
      TempCustL@1000 : TEMPORARY Record 18;
      Cnt@1001 : Integer;
    BEGIN
      TempCustL.INIT;
      TempCustL.Name := 'CustL';
      // CustL stays in comments
      Cnt := TempCustL.Balance;
    END;

`

const t13TriggerIn = `OBJECT Codeunit 50131 CAL013 Trigger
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
    OnRun=VAR
            RecL@1000 : TEMPORARY Record 18;
          BEGIN
            RecL.INIT;
            RecL.INSERT;
          END;

  }
  CODE
  {
    BEGIN
    END.
  }
}
`

const t13TriggerOut = `OBJECT Codeunit 50131 CAL013 Trigger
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
    OnRun=VAR
            TempRecL@1000 : TEMPORARY Record 18;
          BEGIN
            TempRecL.INIT;
            TempRecL.INSERT;
          END;

  }
  CODE
  {
    BEGIN
    END.
  }
}
`

func TestCAL013RenamesTemporaryLocalPreservingSuffixAndID(t *testing.T) {
	src := t13Codeunit(t13LocalIn)
	got, diags := t13Run(t, src, config.Default(), diffscope.FullFileScope())
	t13WantText(t, got, t13Codeunit(t13LocalOut))

	if len(diags) != 1 {
		t.Fatalf("want exactly 1 diagnostic, got %d: %+v", len(diags), diags)
	}
	line := t13Line(src, "CustL@1000")
	t13WantDiag(t, diags[0], SeverityInfo, line, true, i18n.MsgCAL013Renamed)
	if want := "renamed temporary record 'CustL' to 'TempCustL' (Temp prefix)"; diags[0].Message != want {
		t.Errorf("Message = %q, want %q", diags[0].Message, want)
	}
	if want := "temporary record 'CustL' should be renamed to 'TempCustL' (Temp prefix)"; diags[0].ProblemMessage(i18n.LangENU) != want {
		t.Errorf("ProblemMessage(enu) = %q, want %q", diags[0].ProblemMessage(i18n.LangENU), want)
	}
}

func TestCAL013RenamesEmbeddedTriggerLocal(t *testing.T) {
	got, diags := t13Run(t, t13TriggerIn, config.Default(), diffscope.FullFileScope())
	t13WantText(t, got, t13TriggerOut)

	if len(diags) != 1 {
		t.Fatalf("want exactly 1 diagnostic, got %d: %+v", len(diags), diags)
	}
	t13WantDiag(t, diags[0], SeverityInfo, t13Line(t13TriggerIn, "RecL@1000"), true, i18n.MsgCAL013Renamed)
}

func TestCAL013IdempotentAfterRename(t *testing.T) {
	for name, src := range map[string]string{
		"procedure": t13Codeunit(t13LocalIn),
		"trigger":   t13TriggerIn,
	} {
		t.Run(name, func(t *testing.T) {
			first, _ := t13Run(t, src, config.Default(), diffscope.FullFileScope())
			second, diags := t13Run(t, first, config.Default(), diffscope.FullFileScope())
			t13WantText(t, second, first)
			if len(diags) != 0 {
				t.Fatalf("second run must be silent, got %+v", diags)
			}
		})
	}
}

func TestCAL013DisabledRuleDoesNothing(t *testing.T) {
	src := t13Codeunit(t13LocalIn)
	got, diags := t13Run(t, src, t13Cfg(t, `{"rules":{"CAL013":{"enabled":false}}}`), diffscope.FullFileScope())
	t13WantText(t, got, src)
	if len(diags) != 0 {
		t.Fatalf("disabled rule must emit nothing, got %+v", diags)
	}
}

func TestCAL013AutoFixDisabledWarnsWithoutEdits(t *testing.T) {
	src := t13Codeunit(t13LocalIn)
	got, diags := t13Run(t, src, t13Cfg(t, `{"rules":{"CAL013":{"autoFix":false}}}`), diffscope.FullFileScope())
	t13WantText(t, got, src)
	if len(diags) != 1 {
		t.Fatalf("want exactly 1 warning, got %d: %+v", len(diags), diags)
	}
	t13WantDiag(t, diags[0], SeverityWarning, t13Line(src, "CustL@1000"), false, i18n.MsgCAL013Suggest)
	if want := "temporary record 'CustL' should be renamed to 'TempCustL' (Temp prefix)"; diags[0].Message != want {
		t.Errorf("Message = %q, want %q", diags[0].Message, want)
	}
}

func TestCAL013EmptyObjectsProduceNothing(t *testing.T) {
	for name, src := range map[string]string{
		"empty code":      t13Codeunit(""),
		"no temp records": t13Codeunit("    PROCEDURE Nothing@1();\n    BEGIN\n    END;\n\n"),
	} {
		t.Run(name, func(t *testing.T) {
			got, diags := t13Run(t, src, config.Default(), diffscope.FullFileScope())
			t13WantText(t, got, src)
			if len(diags) != 0 {
				t.Fatalf("want no diagnostics, got %+v", diags)
			}
		})
	}
}

func TestCAL013DiffModeRespectsPartialAndSkip(t *testing.T) {
	base := t13Codeunit(`    PROCEDURE OldProc@1();
    VAR
      RecL@1000 : TEMPORARY Record 18;
    BEGIN
      RecL.INIT;
      RecL.INSERT;
      RecL.MODIFY;
      RecL.INIT;
      RecL.INSERT;
      RecL.MODIFY;
      RecL.INIT;
      RecL.INSERT;
    END;

    PROCEDURE Untouched@2();
    VAR
      UntouchedL@1000 : TEMPORARY Record 18;
    BEGIN
      UntouchedL.INIT;
    END;

`)
	current := t13Codeunit(`    PROCEDURE OldProc@1();
    VAR
      RecL@1000 : TEMPORARY Record 18;
      NewRecL@1001 : TEMPORARY Record 18;
    BEGIN
      RecL.INIT;
      RecL.INSERT;
      RecL.MODIFY;
      RecL.INIT;
      RecL.INSERT;
      RecL.MODIFY;
      RecL.INIT;
      RecL.INSERT;
      RecL.DELETE;
    END;

    PROCEDURE Untouched@2();
    VAR
      UntouchedL@1000 : TEMPORARY Record 18;
    BEGIN
      UntouchedL.INIT;
    END;

    PROCEDURE Fresh@3();
    VAR
      ItemL@1000 : TEMPORARY Record 18;
    BEGIN
      ItemL.INIT;
    END;

`)
	wantPartial := t13Codeunit(`    PROCEDURE OldProc@1();
    VAR
      RecL@1000 : TEMPORARY Record 18;
      NewRecL@1001 : TEMPORARY Record 18;
    BEGIN
      RecL.INIT;
      RecL.INSERT;
      RecL.MODIFY;
      RecL.INIT;
      RecL.INSERT;
      RecL.MODIFY;
      RecL.INIT;
      RecL.INSERT;
      RecL.DELETE;
    END;

    PROCEDURE Untouched@2();
    VAR
      UntouchedL@1000 : TEMPORARY Record 18;
    BEGIN
      UntouchedL.INIT;
    END;

    PROCEDURE Fresh@3();
    VAR
      TempItemL@1000 : TEMPORARY Record 18;
    BEGIN
      TempItemL.INIT;
    END;

`)

	t.Run("partial old procedure is warning-only", func(t *testing.T) {
		fs, err := diffscope.Build([]byte(base), []byte(current), 5)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		got, diags := t13Run(t, current, config.Default(), fs)
		t13WantText(t, got, wantPartial)
		if len(diags) != 2 {
			t.Fatalf("want 2 diagnostics (partial warning + fresh rename), got %d: %+v", len(diags), diags)
		}
		t13WantDiag(t, diags[0], SeverityWarning, t13Line(current, "NewRecL@1001"), false, i18n.MsgCAL013PartialDiff)
		t13WantDiag(t, diags[1], SeverityInfo, t13Line(current, "ItemL@1000"), true, i18n.MsgCAL013Renamed)
	})

	t.Run("unlimited maxOldFunctionLines transforms old procedure", func(t *testing.T) {
		fs, err := diffscope.Build([]byte(base), []byte(current), 0)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		got, diags := t13Run(t, current, config.Default(), fs)
		want := t13Codeunit(`    PROCEDURE OldProc@1();
    VAR
      TempRecL@1000 : TEMPORARY Record 18;
      TempNewRecL@1001 : TEMPORARY Record 18;
    BEGIN
      TempRecL.INIT;
      TempRecL.INSERT;
      TempRecL.MODIFY;
      TempRecL.INIT;
      TempRecL.INSERT;
      TempRecL.MODIFY;
      TempRecL.INIT;
      TempRecL.INSERT;
      TempRecL.DELETE;
    END;

    PROCEDURE Untouched@2();
    VAR
      UntouchedL@1000 : TEMPORARY Record 18;
    BEGIN
      UntouchedL.INIT;
    END;

    PROCEDURE Fresh@3();
    VAR
      TempItemL@1000 : TEMPORARY Record 18;
    BEGIN
      TempItemL.INIT;
    END;

`)
		t13WantText(t, got, want)
		if len(diags) != 3 {
			t.Fatalf("want 3 renames, got %d: %+v", len(diags), diags)
		}
	})
}

// Strong negatives: each case must leave the bytes untouched and emit the
// exact warning, so a silent no-op cannot pass.

func TestCAL013NegativeAlreadyPrefixedAndNonTemporary(t *testing.T) {
	src := t13Codeunit(`    PROCEDURE Prefixed@1();
    VAR
      TempCustL@1000 : TEMPORARY Record 18;
      TempRecL@1001 : Record 18;
    BEGIN
      TempCustL.INIT;
      TempRecL.INIT;
    END;

`)
	got, diags := t13Run(t, src, config.Default(), diffscope.FullFileScope())
	t13WantText(t, got, src)
	if len(diags) != 1 {
		t.Fatalf("want only the non-temporary Temp-prefix warning, got %+v", diags)
	}
	t13WantDiag(t, diags[0], SeverityWarning, t13Line(src, "TempRecL@1001"), false, i18n.MsgCAL013NonTempPrefix)
}

func TestCAL013NegativeCollisionWithGlobalIsWarningOnly(t *testing.T) {
	src := t13Codeunit(`    VAR
      TempCustL@1000 : Integer;

    PROCEDURE Calc@1();
    VAR
      CustL@1001 : TEMPORARY Record 18;
    BEGIN
      CustL.INIT;
    END;

`)
	got, diags := t13Run(t, src, config.Default(), diffscope.FullFileScope())
	t13WantText(t, got, src)
	if len(diags) != 1 {
		t.Fatalf("want exactly 1 collision warning, got %+v", diags)
	}
	t13WantDiag(t, diags[0], SeverityWarning, t13Line(src, "CustL@1001"), false, i18n.MsgCAL013Collision)
}

func TestCAL013NegativeLocalNameCollisionIsWarningOnly(t *testing.T) {
	src := t13Codeunit(`    PROCEDURE Calc@1();
    VAR
      CustL@1000 : TEMPORARY Record 18;
      TempCustL@1001 : Integer;
    BEGIN
      CustL.INIT;
      TempCustL := 1;
    END;

`)
	got, diags := t13Run(t, src, config.Default(), diffscope.FullFileScope())
	t13WantText(t, got, src)
	if len(diags) != 1 {
		t.Fatalf("want exactly 1 collision warning, got %+v", diags)
	}
	t13WantDiag(t, diags[0], SeverityWarning, t13Line(src, "CustL@1000"), false, i18n.MsgCAL013Collision)
}

// An event procedure is not renamed, but its name still occupies the object
// namespace: a rename that would shadow it must be warning-only.
func TestCAL013NegativeEventProcedureNameCollisionIsWarningOnly(t *testing.T) {
	src := t13Codeunit(`    EVENT MyCodeunit@1000::TempCustL@2();

    PROCEDURE Calc@1();
    VAR
      CustL@1000 : TEMPORARY Record 18;
    BEGIN
      CustL.INIT;
      TempCustL;
    END;

`)
	got, diags := t13Run(t, src, config.Default(), diffscope.FullFileScope())
	t13WantText(t, got, src)
	if len(diags) != 1 {
		t.Fatalf("want exactly 1 collision warning, got %+v", diags)
	}
	t13WantDiag(t, diags[0], SeverityWarning, t13Line(src, "CustL@1000"), false, i18n.MsgCAL013Collision)
}

func TestCAL013NegativeNameLengthBoundary(t *testing.T) {
	q := strings.Repeat("Q", 26)
	r := strings.Repeat("R", 27)
	src := t13Codeunit(fmt.Sprintf(`    PROCEDURE Limit@1();
    VAR
      %s@1000 : TEMPORARY Record 18;
      %s@1001 : TEMPORARY Record 18;
    BEGIN
      %s.INIT;
      %s.INIT;
    END;

`, q, r, q, r))
	want := t13Codeunit(fmt.Sprintf(`    PROCEDURE Limit@1();
    VAR
      Temp%s@1000 : TEMPORARY Record 18;
      %s@1001 : TEMPORARY Record 18;
    BEGIN
      Temp%s.INIT;
      %s.INIT;
    END;

`, q, r, q, r))
	got, diags := t13Run(t, src, config.Default(), diffscope.FullFileScope())
	t13WantText(t, got, want)
	if len(diags) != 2 {
		t.Fatalf("want rename of the 26-char name plus TooLong warning for the 27-char one, got %+v", diags)
	}
	t13WantDiag(t, diags[0], SeverityInfo, t13Line(src, q+"@1000"), true, i18n.MsgCAL013Renamed)
	t13WantDiag(t, diags[1], SeverityWarning, t13Line(src, r+"@1001"), false, i18n.MsgCAL013TooLong)
}

// ReverseVATRU uses two temporary records before an unrelated WITH.
const t13ReverseVAT = `    LOCAL PROCEDURE ReverseVATRU@1210000();
    VAR
      VATEntry2@1210002 : TEMPORARY Record 254;
      DtldCustLedgEntry2@1210001 : TEMPORARY Record 379;
      NewVATEntry@1001 : Record 254;
    BEGIN
      VATEntry2.RESET;
      VATEntry2.DELETEALL;
      DtldCustLedgEntry2.RESET;
      DtldCustLedgEntry2.DELETEALL;
      WITH NewVATEntry DO BEGIN
        Base := -Base;
      END;
    END;

`

func t13Table(t *testing.T, id int, field string) *objectfile.WorkspaceIndex {
	t.Helper()
	src := fmt.Sprintf(`OBJECT Table %d Test
{
  FIELDS
  {
    { 1 ; ; %s ; Integer }
  }
}
`, id, field)
	ws := objectfile.NewWorkspaceIndex(t.TempDir(), config.Default().FileNaming)
	ws.RegisterObject(t13Parse(t, src))
	return ws
}

func TestCAL013WithReverseVATRU(t *testing.T) {
	src := t13Codeunit(t13ReverseVAT)
	// Codeunit 17 also has TableNo=81. Only the implicit record needs a
	// schema here, since neither variable occurs inside WITH NewVATEntry.
	withTable := strings.Replace(src, "  PROPERTIES\n  {", "  PROPERTIES\n  {\n    TableNo=81;", 1)
	for _, tc := range []struct {
		name, src string
		ws        *objectfile.WorkspaceIndex
	}{
		{"standalone", src, nil},
		{"TableNo", withTable, t13Table(t, 81, "Line No.")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := onlyRuleConfig(config.RuleTempPrefix)
			got, err := Process([]byte(tc.src), cfg, tc.ws)
			if err != nil {
				t.Fatal(err)
			}
			res := analyzeMode(t, []byte(tc.src), cfg, tc.ws)
			if len(got.Diagnostics) != 2 || len(res.Diagnostics) != 2 {
				t.Fatalf("want two CAL013 diagnostics in each mode, got %+v / %+v", got.Diagnostics, res.Diagnostics)
			}
			var all []TextEdit
			want := tc.src
			for i, name := range []string{"VATEntry2", "DtldCustLedgEntry2"} {
				t13WantDiag(t, got.Diagnostics[i], SeverityInfo, t13Line(tc.src, name+"@"), true, i18n.MsgCAL013Renamed)
				d := res.Diagnostics[i]
				if d.MessageKey != i18n.MsgCAL013Renamed || tc.src[d.Start:d.End] != name || len(d.Fixes) != 1 || len(d.Fixes[0].Edits) != 3 {
					t.Fatalf("want declaration and two uses of %s, got %+v", name, d)
				}
				edits := d.Fixes[0].Edits
				t13WantText(t, string(ApplyTextEditsBytes([]byte(tc.src), edits)), strings.ReplaceAll(tc.src, name, "Temp"+name))
				all = append(all, edits...)
				want = strings.ReplaceAll(want, name, "Temp"+name)
			}
			t13WantText(t, string(got.Output), want)
			t13WantText(t, string(ApplyTextEditsBytes([]byte(tc.src), all)), want)
			again, err := Process(got.Output, cfg, tc.ws)
			if err != nil || again.Changed || len(again.Diagnostics) != 0 {
				t.Fatalf("second run: %+v, %v", again, err)
			}
		})
	}
}

func TestCAL013WithImplicitRecordGuard(t *testing.T) {
	src := strings.Replace(t13Codeunit(t13ReverseVAT), "  PROPERTIES\n  {", "  PROPERTIES\n  {\n    TableNo=81;", 1)
	for _, ws := range []*objectfile.WorkspaceIndex{nil, t13Table(t, 81, "TempVATEntry2"), t13Table(t, 81, "VATEntry2")} {
		res := analyzeMode(t, []byte(src), onlyRuleConfig(config.RuleTempPrefix), ws)
		if len(res.Diagnostics) != 2 || len(res.Diagnostics[0].Fixes) != 0 {
			t.Fatalf("unsafe implicit record rename: %+v", res.Diagnostics)
		}
		t13WantDiag(t, res.Diagnostics[0], SeverityWarning, t13Line(src, "VATEntry2@"), false, i18n.MsgCAL013ImplicitRec)
	}
}

func TestCAL013WithMixedSafeAndAmbiguous(t *testing.T) {
	src := t13Codeunit(strings.Replace(t13ReverseVAT, "-Base", "DtldCustLedgEntry2.Amount", 1))
	want := strings.ReplaceAll(src, "VATEntry2", "TempVATEntry2")
	got, ds := t13Run(t, src, config.Default(), diffscope.FullFileScope())
	t13WantText(t, got, want)
	res := analyzeMode(t, []byte(src), onlyRuleConfig(config.RuleTempPrefix), nil)
	if len(ds) != 2 || len(res.Diagnostics) != 2 || len(res.Diagnostics[0].Fixes) != 1 || len(res.Diagnostics[1].Fixes) != 0 {
		t.Fatalf("want fix only for VATEntry2, got %+v / %+v", ds, res.Diagnostics)
	}
	t13WantDiag(t, ds[0], SeverityInfo, t13Line(src, "VATEntry2@"), true, i18n.MsgCAL013Renamed)
	t13WantDiag(t, ds[1], SeverityWarning, t13Line(src, "DtldCustLedgEntry2@"), false, i18n.MsgCAL013WithBlock)
	t13WantText(t, string(ApplyTextEditsBytes([]byte(src), res.Diagnostics[0].Fixes[0].Edits)), want)
}

func TestCAL013WithScopes(t *testing.T) {
	cfg := onlyRuleConfig(config.RuleTempPrefix)
	known := t13Table(t, 254, "Base")
	duplicate := t13Table(t, 254, "Base")
	duplicate.RegisterObject(t13Parse(t, "OBJECT Table 254 Another\n{\n  FIELDS\n  {\n    { 1 ; ; Base ; Integer }\n  }\n}\n"))
	method := objectfile.NewWorkspaceIndex(t.TempDir(), cfg.FileNaming)
	method.RegisterObject(t13Parse(t, `OBJECT Table 254 Test
{
  CODE
  {
    PROCEDURE TempCustL@1();
    BEGIN
    END;
  }
}
`))
	for _, tc := range []struct {
		name, stmt string
		ws         *objectfile.WorkspaceIndex
		safe       bool
	}{
		{"receiver", "WITH CustL DO BEGIN INIT; END;", nil, true},
		{"after single statement", "WITH Other DO Base := 1; CustL.INIT;", nil, true},
		{"nested unrelated", "WITH Other DO BEGIN WITH Outer DO Base := 1; END;", nil, true},
		{"known", "WITH Other DO Base := CustL.Base;", known, true},
		{"unrelated field", "WITH Other DO INIT;", t13Table(t, 254, "TempCustL"), true},
		{"unknown", "WITH Other DO Base := CustL.Base;", nil, false},
		{"unknown outer", "WITH Outer DO WITH Other DO CustL.INIT;", known, false},
		{"duplicate table ID", "WITH Other DO CustL.INIT;", duplicate, false},
		{"method", "WITH Other DO CustL.INIT;", method, false},
		{"old field", "WITH Other DO CustL.INIT;", t13Table(t, 254, "CUSTL"), false},
		{"new field", "WITH Other DO CustL.INIT;", t13Table(t, 254, "tempcustl"), false},
		{"capture", "WITH Other DO Base := TempCustL;", known, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := t13Codeunit(fmt.Sprintf(`    PROCEDURE Check@1();
    VAR
      CustL@1000 : TEMPORARY Record 18;
      Other@1001 : Record 254;
      Outer@1002 : Record 379;
    BEGIN
      CustL.RESET;
      %s
    END;
`, tc.stmt))
			got, err := Process([]byte(src), cfg, tc.ws)
			if err != nil {
				t.Fatal(err)
			}
			if len(got.Diagnostics) != 1 {
				t.Fatalf("want one CAL013, got %+v", got.Diagnostics)
			}
			line := t13Line(src, "CustL@")
			if tc.safe {
				t13WantText(t, string(got.Output), strings.ReplaceAll(src, "CustL", "TempCustL"))
				t13WantDiag(t, got.Diagnostics[0], SeverityInfo, line, true, i18n.MsgCAL013Renamed)
			} else {
				t13WantText(t, string(got.Output), src)
				t13WantDiag(t, got.Diagnostics[0], SeverityWarning, line, false, i18n.MsgCAL013WithBlock)
			}
		})
	}
}

func TestCAL013WithTriggerExcludesFieldArgumentsAndMembers(t *testing.T) {
	src := strings.Replace(t13TriggerIn, "RecL@1000", "Other@1001 : Record 254;\n            RecL@1000", 1)
	src = strings.Replace(src, "RecL.INSERT;", `WITH Other DO BEGIN
              // RecL stays in comments
              MESSAGE('RecL');
              SETRANGE(RecL, 1);
              Other.SETRANGE(RecL, 1);
              Other.RecL := 1;
            END;
            WITH RecL DO BEGIN
              INIT;
            END;`, 1)
	want := strings.NewReplacer("RecL@", "TempRecL@", "RecL.", "TempRecL.", "WITH RecL DO", "WITH TempRecL DO").Replace(src)
	got, err := Process([]byte(src), onlyRuleConfig(config.RuleTempPrefix), t13Table(t, 254, "RecL"))
	if err != nil {
		t.Fatal(err)
	}
	t13WantText(t, string(got.Output), want)
}

func TestCAL013WithUserProcedureArgumentIsNotAField(t *testing.T) {
	src := t13Codeunit(`    PROCEDURE Check@1();
    VAR
      Buffer@1000 : TEMPORARY Record 18;
      Other@1001 : Record 254;
    BEGIN
      WITH Other DO SetRange(Buffer);
    END;

    LOCAL PROCEDURE SetRange@2(VAR Input@1 : Record 18);
    BEGIN
    END;
`)
	got, err := Process([]byte(src), onlyRuleConfig(config.RuleTempPrefix), t13Table(t, 254, "Base"))
	if err != nil {
		t.Fatal(err)
	}
	t13WantText(t, string(got.Output), strings.ReplaceAll(src, "Buffer", "TempBuffer"))
}

func TestCAL013WithQuotedLocalQuickFix(t *testing.T) {
	src := t13Codeunit(`    PROCEDURE Check@1();
    VAR
      "VAT ""Entry"""@1000 : TEMPORARY Record 254;
      Other@1001 : Record 254;
    BEGIN
      WITH Other DO SETRANGE(Base, "VAT ""Entry""".Base);
    END;
`)
	res := analyzeMode(t, []byte(src), onlyRuleConfig(config.RuleTempPrefix), t13Table(t, 254, "Base"))
	if len(res.Diagnostics) != 1 || len(res.Diagnostics[0].Fixes) != 1 {
		t.Fatalf("want one CAL013 fix, got %+v", res.Diagnostics)
	}
	got := ApplyTextEditsBytes([]byte(src), res.Diagnostics[0].Fixes[0].Edits)
	t13WantText(t, string(got), strings.ReplaceAll(src, `"VAT `, `"TempVAT `))
}

// Member names and field arguments are never bound to the local record, while
// the declaration and the bare references are renamed.
func TestCAL013NegativeMembersAndFieldArgumentsAreNotBound(t *testing.T) {
	src := t13Codeunit(`    PROCEDURE Bound@1();
    VAR
      CustL@1000 : TEMPORARY Record 18;
      Other@1001 : Record 18;
    BEGIN
      Other.CustL := 1;
      CustL.INIT;
      CustL.SETRANGE(CustL, 1);
    END;

`)
	want := t13Codeunit(`    PROCEDURE Bound@1();
    VAR
      TempCustL@1000 : TEMPORARY Record 18;
      Other@1001 : Record 18;
    BEGIN
      Other.CustL := 1;
      TempCustL.INIT;
      TempCustL.SETRANGE(CustL, 1);
    END;

`)
	got, diags := t13Run(t, src, config.Default(), diffscope.FullFileScope())
	t13WantText(t, got, want)
	if len(diags) != 1 {
		t.Fatalf("want exactly 1 rename, got %+v", diags)
	}
}

func TestCAL013NegativeEventsAreProtected(t *testing.T) {
	src := t13Codeunit(`    [Integration]
    PROCEDURE OnPublish@1();
    VAR
      CustL@1000 : TEMPORARY Record 18;
    BEGIN
      CustL.INIT;
    END;

    [EventSubscriber(Codeunit,50000,OnPublish)]
    PROCEDURE OnSubscribe@2();
    VAR
      CustL@1000 : TEMPORARY Record 18;
    BEGIN
      CustL.INIT;
    END;

`)
	got, diags := t13Run(t, src, config.Default(), diffscope.FullFileScope())
	t13WantText(t, got, src)
	if len(diags) != 0 {
		t.Fatalf("event procedures must be protected, got %+v", diags)
	}
}

func TestCAL013ParamsAndGlobalsAreWarningOnly(t *testing.T) {
	src := t13Codeunit(`    VAR
      GlobRec@1000 : TEMPORARY Record 18;

    PROCEDURE Param@1(VAR CustP@1000 : TEMPORARY Record 18);
    BEGIN
      CustP.INIT;
      GlobRec.INIT;
    END;

`)
	got, diags := t13Run(t, src, config.Default(), diffscope.FullFileScope())
	t13WantText(t, got, src)
	if len(diags) != 2 {
		t.Fatalf("want param and global warnings, got %+v", diags)
	}
	t13WantDiag(t, diags[0], SeverityWarning, t13Line(src, "CustP@1000"), false, i18n.MsgCAL013ParamNotRenamed)
	t13WantDiag(t, diags[1], SeverityWarning, t13Line(src, "GlobRec@1000"), false, i18n.MsgCAL013GlobalNotRenamed)
	if want := "temporary global record 'GlobRec' should be named 'TempGlobRec'; globals are never renamed automatically"; diags[1].Message != want {
		t.Errorf("global Message = %q, want %q", diags[1].Message, want)
	}
}

// "Template" is not a Temp prefix, so a temporary TemplateRec is renamed; plain
// records and arrays of temporary records stay silent.
func TestCAL013NegativePrefixDetectionAndArrays(t *testing.T) {
	src := t13Codeunit(`    PROCEDURE Names@1();
    VAR
      TemplateRec@1000 : TEMPORARY Record 18;
      CustRec@1001 : Record 18;
      ArrL@1002 : ARRAY [2] OF TEMPORARY Record 18;
    BEGIN
      TemplateRec.INIT;
      CustRec.INIT;
      ArrL[1].INIT;
    END;

`)
	want := t13Codeunit(`    PROCEDURE Names@1();
    VAR
      TempTemplateRec@1000 : TEMPORARY Record 18;
      CustRec@1001 : Record 18;
      ArrL@1002 : ARRAY [2] OF TEMPORARY Record 18;
    BEGIN
      TempTemplateRec.INIT;
      CustRec.INIT;
      ArrL[1].INIT;
    END;

`)
	got, diags := t13Run(t, src, config.Default(), diffscope.FullFileScope())
	t13WantText(t, got, want)
	if len(diags) != 1 {
		t.Fatalf("want only the TemplateRec rename, got %+v", diags)
	}
	t13WantDiag(t, diags[0], SeverityInfo, t13Line(src, "TemplateRec@1000"), true, i18n.MsgCAL013Renamed)
}

// Without the SourceTable schema an implicit Rec field cannot be ruled out.
func TestCAL013NegativeImplicitSourceTableIsAmbiguous(t *testing.T) {
	src := `OBJECT Page 50132 CAL013 Implicit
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
    SourceTable=Table18;
  }
  CONTROLS
  {
  }
  CODE
  {
    PROCEDURE Calc@1();
    VAR
      CustL@1000 : TEMPORARY Record 18;
    BEGIN
      CustL.INIT;
    END;

    BEGIN
    END.
  }
}
`
	got, diags := t13Run(t, src, config.Default(), diffscope.FullFileScope())
	t13WantText(t, got, src)
	if len(diags) != 1 {
		t.Fatalf("want exactly 1 implicit-Rec warning, got %+v", diags)
	}
	t13WantDiag(t, diags[0], SeverityWarning, t13Line(src, "CustL@1000"), false, i18n.MsgCAL013ImplicitRec)
}

func TestCAL013NegativeOwnTableFieldCollisionIsWarningOnly(t *testing.T) {
	src := `OBJECT Table 50133 CAL013 Own Field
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
    { 2   ;   ;TempCustL           ;Integer        }
  }
  KEYS
  {
    {    ;PK                                      ;Clustered=Yes }
  }
  CODE
  {
    PROCEDURE Calc@1();
    VAR
      CustL@1000 : TEMPORARY Record 18;
    BEGIN
      CustL.INIT;
    END;

    BEGIN
    END.
  }
}
`
	got, diags := t13Run(t, src, config.Default(), diffscope.FullFileScope())
	t13WantText(t, got, src)
	if len(diags) != 1 {
		t.Fatalf("want exactly 1 collision warning with the own field, got %+v", diags)
	}
	t13WantDiag(t, diags[0], SeverityWarning, t13Line(src, "CustL@1000"), false, i18n.MsgCAL013Collision)
}

func TestCAL013LowerCaseName(t *testing.T) {
	src := t13Codeunit(`    PROCEDURE Test@1();
    VAR
      itemL@1 : TEMPORARY Record 27;
    BEGIN
      itemL.INIT();
    END;
`)
	cfg := config.Default()
	got, ds := t13Run(t, src, cfg, nil)
	if got != strings.ReplaceAll(src, "itemL", "TempItemL") || len(ds) != 1 || !ds[0].Fixed {
		t.Fatalf("%s %+v", got, ds)
	}
	if again, ds := t13Run(t, got, cfg, nil); again != got || len(ds) != 0 {
		t.Fatalf("second run: %s %+v", again, ds)
	}
}

// A Temp or Tmp marker is a whole word at the start or at the end of the name,
// including the position before the L and P suffixes. None of these TEMPORARY
// records is renamed or reported.
func TestCAL013MarkerAtStartOrEndIsAccepted(t *testing.T) {
	src := t13Codeunit(`    VAR
      TmpGlob@1100 : TEMPORARY Record 18;

    PROCEDURE Markers@1(VAR RecTempP@1000 : TEMPORARY Record 18; VAR RecTmpP@1001 : TEMPORARY Record 18);
    VAR
      RecTemp@1002 : TEMPORARY Record 18;
      RecTempL@1003 : TEMPORARY Record 18;
      RecTmp@1004 : TEMPORARY Record 18;
      RecTmpL@1005 : TEMPORARY Record 18;
      TmpRec@1006 : TEMPORARY Record 18;
      TmpBlob@1007 : TEMPORARY Record 18;
      Temp_Rec@1008 : TEMPORARY Record 18;
      Rec_Tmp@1009 : TEMPORARY Record 18;
      CUSTTEMP@1010 : TEMPORARY Record 18;
      CUSTTMP@1011 : TEMPORARY Record 18;
    BEGIN
    END;

`)
	got, diags := t13Run(t, src, config.Default(), diffscope.FullFileScope())
	t13WantText(t, got, src)
	if len(diags) != 0 {
		t.Fatalf("want no diagnostics, got %+v", diags)
	}
	res := analyzeMode(t, []byte(src), onlyRuleConfig(config.RuleTempPrefix), nil)
	if len(res.Diagnostics) != 0 {
		t.Fatalf("ModeAnalyze: want no diagnostics, got %+v", res.Diagnostics)
	}
}

// Words that only resemble the marker are not markers: a TEMPORARY record with
// such a name is renamed exactly like an unmarked temporary record.
func TestCAL013LookalikeNamesAreNotMarkers(t *testing.T) {
	names := []string{"Attempt", "AttemptL", "ContempL", "Template", "Temporary", "Tmpl", "Tmplate"}
	var in, out strings.Builder
	for i, name := range names {
		fmt.Fprintf(&in, "      %s@%d : TEMPORARY Record 18;\n", name, 1000+i)
		fmt.Fprintf(&out, "      Temp%s@%d : TEMPORARY Record 18;\n", name, 1000+i)
	}
	head := "    PROCEDURE Lookalikes@1();\n    VAR\n"
	tail := "    BEGIN\n    END;\n\n"
	src := t13Codeunit(head + in.String() + tail)
	want := t13Codeunit(head + out.String() + tail)

	got, diags := t13Run(t, src, config.Default(), diffscope.FullFileScope())
	t13WantText(t, got, want)
	if len(diags) != len(names) {
		t.Fatalf("want one rename per lookalike, got %+v", diags)
	}
	res := analyzeMode(t, []byte(src), onlyRuleConfig(config.RuleTempPrefix), nil)
	if len(res.Diagnostics) != len(names) {
		t.Fatalf("ModeAnalyze: want one rename per lookalike, got %+v", res.Diagnostics)
	}
	for i, name := range names {
		t13WantDiag(t, diags[i], SeverityInfo, t13Line(src, name+"@"), true, i18n.MsgCAL013Renamed)
		d := res.Diagnostics[i]
		if d.MessageKey != i18n.MsgCAL013Renamed || len(d.Fixes) != 1 || len(d.Fixes[0].Edits) != 1 || d.Fixes[0].ManualOnly {
			t.Fatalf("ModeAnalyze %s: want one automatic rename fix, got %+v", name, d)
		}
		t13WantText(t, string(ApplyTextEditsBytes([]byte(src), d.Fixes[0].Edits)), strings.Replace(src, name+"@", "Temp"+name+"@", 1))
	}
}

// Non-TEMPORARY records with a Temp/Tmp marker: the warning is kept, the CLI
// fix never changes the text, and the analysis offers the TEMPORARY modifier as
// a manual Quick Fix with an exact insertion point.
var t13NonTempDecls = []string{
	"TempParamP@1000 : Record 18",
	"TempBlob@1001 : Record 99008535",
	"RecTemp@1002 : Record 18",
	"RecTmpL@1003 : Record 18",
	"TempGlob@1004 : Record 18",
}

const t13NonTempBody = `    VAR
      TempGlob@1004 : Record 18;

    PROCEDURE Calc@1(VAR TempParamP@1000 : Record 18);
    VAR
      TempBlob@1001 : Record 99008535;
      RecTemp@1002 : Record 18;
      RecTmpL@1003 : Record 18;
    BEGIN
    END;

`

func TestCAL013NonTempMarkerOffersManualTemporaryFix(t *testing.T) {
	const bom = "\xef\xbb\xbf"
	titles := map[string]string{
		"rus": "Добавить модификатор TEMPORARY",
		"enu": "Add TEMPORARY modifier",
	}
	var pairs []string
	for _, decl := range t13NonTempDecls {
		pairs = append(pairs, decl, strings.Replace(decl, "Record", "TEMPORARY Record", 1))
	}
	wantBody := strings.NewReplacer(pairs...).Replace(t13Codeunit(t13NonTempBody))

	for _, lang := range []string{"rus", "enu"} {
		for _, prefix := range []string{"", bom} {
			t.Run(fmt.Sprintf("%s/bom=%t", lang, prefix != ""), func(t *testing.T) {
				cfg := onlyRuleConfig(config.RuleTempPrefix)
				cfg.Language = lang
				src := prefix + t13Codeunit(t13NonTempBody)

				res := analyzeMode(t, []byte(src), cfg, nil)
				if len(res.Diagnostics) != len(t13NonTempDecls) {
					t.Fatalf("want %d warnings, got %+v", len(t13NonTempDecls), res.Diagnostics)
				}
				var all []TextEdit
				for i, decl := range t13NonTempDecls {
					d := res.Diagnostics[i]
					t13WantDiag(t, d, SeverityWarning, t13Line(src, decl), false, i18n.MsgCAL013NonTempPrefix)
					if len(d.Fixes) != 1 || !d.Fixes[0].ManualOnly || d.Fixes[0].Title != titles[lang] || len(d.Fixes[0].Edits) != 1 {
						t.Fatalf("%s: want one manual fix %q, got %+v", decl, titles[lang], d.Fixes)
					}
					pos := strings.Index(src, decl) + strings.Index(decl, "Record")
					if ed := d.Fixes[0].Edits[0]; ed != (TextEdit{Start: pos, End: pos, NewText: "TEMPORARY "}) {
						t.Fatalf("%s: edit = %+v, want insertion at %d", decl, ed, pos)
					}
					all = append(all, d.Fixes[0].Edits[0])
				}
				t13WantText(t, string(ApplyTextEditsBytes([]byte(src), all)), prefix+wantBody)

				if fixAll := CollectFixAllEdits(len(src), res.Diagnostics); len(fixAll) != 0 {
					t.Fatalf("source.fixAll must not apply manual fixes: %+v", fixAll)
				}
				if again := analyzeMode(t, ApplyTextEditsBytes([]byte(src), all), cfg, nil); len(again.Diagnostics) != 0 {
					t.Fatalf("after the Quick Fix CAL013 must be silent, got %+v", again.Diagnostics)
				}

				fixRes, err := Process([]byte(src), cfg, nil)
				if err != nil {
					t.Fatal(err)
				}
				if prefix == "" && fixRes.Changed {
					t.Fatal("CLI fix must not add TEMPORARY")
				}
				t13WantText(t, string(fixRes.Output), strings.TrimPrefix(src, bom))
				if len(fixRes.Diagnostics) != len(t13NonTempDecls) {
					t.Fatalf("CLI fix: want %d warnings, got %+v", len(t13NonTempDecls), fixRes.Diagnostics)
				}
				for i, d := range fixRes.Diagnostics {
					t13WantDiag(t, d, SeverityWarning, t13Line(src, t13NonTempDecls[i]), false, i18n.MsgCAL013NonTempPrefix)
					if len(d.Fixes) != 0 {
						t.Fatalf("CLI fix diagnostics must carry no fixes, got %+v", d.Fixes)
					}
				}
			})
		}
	}
}

func TestCAL013ManualFixOfferedWithAutoFixDisabled(t *testing.T) {
	off := false
	cfg := ruleConfigWithAutoFix(config.RuleTempPrefix, &off)
	res := analyzeMode(t, []byte(t13Codeunit(t13NonTempBody)), cfg, nil)
	if len(res.Diagnostics) != len(t13NonTempDecls) {
		t.Fatalf("want %d warnings, got %+v", len(t13NonTempDecls), res.Diagnostics)
	}
	for _, d := range res.Diagnostics {
		if len(d.Fixes) != 1 || !d.Fixes[0].ManualOnly {
			t.Fatalf("autoFix=false must still offer the manual fix: %+v", d)
		}
	}
}

const t13TriggerTempIn = `OBJECT Codeunit 50134 CAL013 Trigger Marker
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
    OnRun=VAR
            TempRecL@1000 : Record 18;
          BEGIN
            TempRecL.INIT;
          END;

  }
  CODE
  {
    BEGIN
    END.
  }
}
`

func TestCAL013NonTempTriggerLocalOffersManualFix(t *testing.T) {
	cfg := onlyRuleConfig(config.RuleTempPrefix)
	res := analyzeMode(t, []byte(t13TriggerTempIn), cfg, nil)
	if len(res.Diagnostics) != 1 {
		t.Fatalf("want one warning, got %+v", res.Diagnostics)
	}
	d := res.Diagnostics[0]
	t13WantDiag(t, d, SeverityWarning, t13Line(t13TriggerTempIn, "TempRecL@1000"), false, i18n.MsgCAL013NonTempPrefix)
	if len(d.Fixes) != 1 || !d.Fixes[0].ManualOnly {
		t.Fatalf("want one manual fix, got %+v", d.Fixes)
	}
	applied := ApplyTextEditsBytes([]byte(t13TriggerTempIn), d.Fixes[0].Edits)
	t13WantText(t, string(applied), strings.Replace(t13TriggerTempIn, "TempRecL@1000 : Record 18;", "TempRecL@1000 : TEMPORARY Record 18;", 1))
	if fixAll := CollectFixAllEdits(len(t13TriggerTempIn), res.Diagnostics); len(fixAll) != 0 {
		t.Fatalf("source.fixAll must not apply the trigger fix: %+v", fixAll)
	}
	if again := analyzeMode(t, applied, cfg, nil); len(again.Diagnostics) != 0 {
		t.Fatalf("after the Quick Fix trigger must be silent, got %+v", again.Diagnostics)
	}
}

// The incremental analysis cache rebuilds diagnostics for units it reuses; the
// manual flag must survive that path, or source.fixAll would apply it.
func TestCAL013ManualFixSurvivesAnalyzeCache(t *testing.T) {
	cfg := onlyRuleConfig(config.RuleTempPrefix)
	cache := NewAnalyzeCache()
	base := t13Codeunit(t13NonTempBody)
	requireAnalyzeParity(t, "cold", base, cfg, nil, cache, 1)

	shifted := strings.Replace(base, "    PROCEDURE Calc@1", "    // moved\n    PROCEDURE Calc@1", 1)
	res := requireAnalyzeParity(t, "shifted", shifted, cfg, nil, cache, 1)
	if len(res.Diagnostics) != len(t13NonTempDecls) {
		t.Fatalf("want %d warnings, got %+v", len(t13NonTempDecls), res.Diagnostics)
	}
	for _, d := range res.Diagnostics {
		if len(d.Fixes) != 1 || !d.Fixes[0].ManualOnly {
			t.Fatalf("cached diagnostic lost ManualOnly: %+v", d.Fixes)
		}
	}
	if fixAll := CollectFixAllEdits(len(shifted), res.Diagnostics); len(fixAll) != 0 {
		t.Fatalf("source.fixAll must not apply cached manual fixes: %+v", fixAll)
	}
}

func TestCollectFixAllEditsSkipsManualOnlyFix(t *testing.T) {
	src := "abcdef"
	manual := Diagnostic{Rule: config.RuleTempPrefix, Fixes: []Fix{{
		Title: "manual", ManualOnly: true, Edits: []TextEdit{{Start: 0, End: 0, NewText: "X"}},
	}}}
	auto := Diagnostic{Rule: config.RuleTempPrefix, Fixes: []Fix{{
		Title: "auto", Edits: []TextEdit{{Start: 2, End: 3, NewText: "Y"}},
	}}}
	if got := CollectFixAllEdits(len(src), []Diagnostic{manual}); len(got) != 0 {
		t.Fatalf("manual-only fix must not be collected: %+v", got)
	}
	want := TextEdit{Start: 2, End: 3, NewText: "Y"}
	got := CollectFixAllEdits(len(src), []Diagnostic{manual, auto})
	if len(got) != 1 || got[0] != want {
		t.Fatalf("CollectFixAllEdits = %+v, want [%+v]", got, want)
	}
}
