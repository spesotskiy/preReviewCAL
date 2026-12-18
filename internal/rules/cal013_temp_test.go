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
      TmpL@1000 : TEMPORARY Record 18;
    BEGIN
      TmpL.INIT;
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
      TempTmpL@1000 : TEMPORARY Record 18;
    BEGIN
      TempTmpL.INIT;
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
		t13WantDiag(t, diags[1], SeverityInfo, t13Line(current, "TmpL@1000"), true, i18n.MsgCAL013Renamed)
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
      TempTmpL@1000 : TEMPORARY Record 18;
    BEGIN
      TempTmpL.INIT;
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

func TestCAL013NegativeWithBlockIsAmbiguous(t *testing.T) {
	src := t13Codeunit(`    PROCEDURE WithBlock@1();
    VAR
      CustL@1000 : TEMPORARY Record 18;
    BEGIN
      WITH CustL DO BEGIN
        INIT;
      END;
    END;

`)
	got, diags := t13Run(t, src, config.Default(), diffscope.FullFileScope())
	t13WantText(t, got, src)
	if len(diags) != 1 {
		t.Fatalf("want exactly 1 WITH warning, got %+v", diags)
	}
	t13WantDiag(t, diags[0], SeverityWarning, t13Line(src, "CustL@1000"), false, i18n.MsgCAL013WithBlock)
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

// The implicit Rec of a Page's SourceTable may already own a field with the
// target name, which this pass cannot check, so the rename is warning-only.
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
