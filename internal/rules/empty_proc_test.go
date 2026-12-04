package rules

import (
	"strings"
	"testing"

	"prereviewcal/internal/config"
)

// Task 7: a comment-only trigger in PROPERTIES is kept but warned about.
func TestCommentOnlyTriggerWarnedKept(t *testing.T) {
	src := `OBJECT Table 50051 Comment Trig Table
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
    OnRename=BEGIN
               // LCG PO 240117 STR5810
               // LCG PO 050417 STR5999 rename guard removed
             END;

    OnDelete=BEGIN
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
	res, out := processTestObject(t, src)
	if !strings.Contains(out, "OnRename=BEGIN") || !strings.Contains(out, "LCG PO 240117 STR5810") {
		t.Errorf("comment-only trigger must be kept:\n%s", out)
	}
	if !hasWarningMentioning(res.Diagnostics, "trigger 'OnRename' in PROPERTIES section contains only comments and no executable code") {
		t.Errorf("expected comment-only trigger warning, got %v", res.Diagnostics)
	}
	// Truly empty trigger is still removed without a warning.
	if strings.Contains(out, "OnDelete=") {
		t.Errorf("empty OnDelete must still be removed:\n%s", out)
	}
	if hasWarningMentioning(res.Diagnostics, "trigger 'OnDelete'") {
		t.Errorf("removed empty trigger must not also warn:\n%v", res.Diagnostics)
	}
}

// Task 7: empty and comment-only global procedures are kept with a warning.
func TestEmptyGlobalProceduresWarnedKept(t *testing.T) {
	src := `OBJECT Codeunit 50052 Empty Global Procs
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
    PROCEDURE Noop@1();
    BEGIN
    END;

    PROCEDURE Commented@2();
    BEGIN
      // legacy behaviour intentionally removed
    END;

    PROCEDURE Real@3(XP@1000 : Integer);
    BEGIN
      IF XP > 0 THEN
        MESSAGE('%1', XP);
    END;

    BEGIN
    END.
  }
}
`
	res, out := processTestObject(t, src)
	if !strings.Contains(out, "PROCEDURE Noop@1") || !strings.Contains(out, "PROCEDURE Commented@2") {
		t.Errorf("global procedures must never be deleted:\n%s", out)
	}
	if !hasWarningMentioning(res.Diagnostics, "global procedure 'Noop' contains no executable code") {
		t.Errorf("expected empty global procedure warning, got %v", res.Diagnostics)
	}
	if !hasWarningMentioning(res.Diagnostics, "global procedure 'Commented' contains only comments and no executable code") {
		t.Errorf("expected comment-only global procedure warning, got %v", res.Diagnostics)
	}
	if hasWarningMentioning(res.Diagnostics, "'Real'") {
		t.Errorf("contentful procedure must not warn:\n%v", res.Diagnostics)
	}
}

// Task 7: an unreferenced comment-only LOCAL PROCEDURE (with local VAR) is
// deleted cleanly, one blank separator line included, and the run is idempotent.
func TestUnreferencedCommentOnlyLocalProcedureRemoved(t *testing.T) {
	src := `OBJECT Codeunit 50053 Dead Comment Local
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
    PROCEDURE Main@1();
    BEGIN
      MESSAGE('hello');
    END;

    LOCAL PROCEDURE DeadComment@2();
    VAR
      OldCounter@1000 : Integer;
    BEGIN
      // LCG PO 240117 STR5810 disabled for performance
    END;

    PROCEDURE After@3();
    BEGIN
      MESSAGE('bye');
    END;

    BEGIN
    END.
  }
}
`
	res1, out1 := processTestObject(t, src)
	if strings.Contains(out1, "DeadComment") || strings.Contains(out1, "OldCounter") {
		t.Errorf("unreferenced comment-only local procedure must be removed:\n%s", out1)
	}
	if !strings.Contains(out1, "PROCEDURE After@3") {
		t.Errorf("neighbouring procedures must stay:\n%s", out1)
	}
	if strings.Contains(out1, "END;\r\n\r\n\r\n\r\n    PROCEDURE After") || strings.Contains(out1, "END;\n\n\n\n    PROCEDURE After") {
		t.Errorf("double blank lines left after removal:\n%q", out1)
	}
	if !hasWarningMentioning(res1.Diagnostics, "Main") && !hasWarningMentioning(res1.Diagnostics, "After") {
		// fine: contentful procedures produce no warnings here
	}
	if hasWarningMentioning(res1.Diagnostics, "DeadComment") {
		t.Errorf("removed procedure must not also warn:\n%v", res1.Diagnostics)
	}
	res2, err := Process(res1.Output, config.Default(), testWorkspace(t))
	if err != nil {
		t.Fatal(err)
	}
	if res2.Changed {
		t.Errorf("second pass must be idempotent, got:\n%s", string(res2.Output))
	}
}

// Task 7: a LOCAL PROCEDURE emptied by CAL035 (commented-out code) is removed
// in one pass, cascading through a chain of empties, and the global variable
// used only by the removed procedure (via an emptied-by-CAL034 CASE) is
// cleaned up by CAL002 on the very same first run.
func TestCascadingEmptyLocalsAndCAL002OnePass(t *testing.T) {
	src := `OBJECT Codeunit 50054 Cascade Dead Locals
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
      HelperRun@1000 : Boolean;
      KeptGlobal@1001 : Integer;

    PROCEDURE Main@1();
    BEGIN
      KeptGlobal := 1;
    END;

    LOCAL PROCEDURE Wrapper@2(HelperP@1000 : Integer);
    BEGIN
    END;

    LOCAL PROCEDURE HelperP@3();
    BEGIN
      CASE HelperRun OF
        1: ;
      END;
    END;

    BEGIN
    END.
  }
}
`
	res1, out1 := processTestObject(t, src)
	if strings.Contains(out1, "Wrapper") || strings.Contains(out1, "HelperP") {
		t.Errorf("cascading unreferenced empty local procedures must be removed:\n%s", out1)
	}
	if strings.Contains(out1, "HelperRun") {
		t.Errorf("global used only by a removed local procedure must be cleaned by CAL002 on the first run:\n%s", out1)
	}
	if !strings.Contains(out1, "KeptGlobal") || !strings.Contains(out1, "PROCEDURE Main@1") {
		t.Errorf("unrelated symbols must stay:\n%s", out1)
	}
	res2, err := Process(res1.Output, config.Default(), testWorkspace(t))
	if err != nil {
		t.Fatal(err)
	}
	if res2.Changed {
		t.Errorf("second pass must be idempotent, got:\n%s", string(res2.Output))
	}
}

// Task 7: empty LOCAL procedures that are still referenced are kept with a
// warning (unqualified call in CODE, qualified Rec.-call in a trigger).
func TestReferencedEmptyLocalProceduresKeptWarned(t *testing.T) {
	src := `OBJECT Table 50055 Referenced Dead Locals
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
  FIELDS
  {
    { 1   ;   ;Entry No.           ;Integer        ;OnValidate=BEGIN
                                                       Rec.QualHelper;
                                                     END;
                                     }
  }
  CODE
  {
    PROCEDURE Main@1();
    BEGIN
      CommentHelper();
    END;

    LOCAL PROCEDURE CommentHelper@2();
    BEGIN
      // kept on purpose
    END;

    LOCAL PROCEDURE QualHelper@3();
    BEGIN
    END;

    BEGIN
    END.
  }
}
`
	res, out := processTestObject(t, src)
	if !strings.Contains(out, "LOCAL PROCEDURE CommentHelper@2") {
		t.Errorf("referenced comment-only local procedure must be kept:\n%s", out)
	}
	if !strings.Contains(out, "LOCAL PROCEDURE QualHelper@3") {
		t.Errorf("qualified-referenced empty local procedure must be kept:\n%s", out)
	}
	if !hasWarningMentioning(res.Diagnostics, "local procedure 'CommentHelper' contains no executable code but is still referenced") {
		t.Errorf("expected referenced-local warning for CommentHelper, got %v", res.Diagnostics)
	}
	if !hasWarningMentioning(res.Diagnostics, "local procedure 'QualHelper' contains no executable code but is still referenced") {
		t.Errorf("expected referenced-local warning for QualHelper, got %v", res.Diagnostics)
	}
}

// Task 7 exclusions: event publishers/subscribers, [Test]/*Handler attributes,
// EVENT declarations, OnLookup and Codeunit OnRun are never deleted nor warned.
func TestEmptyProcExclusionsKeptSilent(t *testing.T) {
	src := `OBJECT Codeunit 50056 Proc Exclusions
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
    [Integration]
    LOCAL PROCEDURE OnEmptyIntegration@10(XP@1000 : Integer);
    BEGIN
    END;

    [Business]
    LOCAL PROCEDURE OnEmptyBusiness@11(YP@1000 : Integer);
    BEGIN
    END;

    [EventSubscriber(Codeunit,50056,OnAfterInit)]
    LOCAL PROCEDURE HandleEmpty@12(ZP@1000 : Integer);
    BEGIN
    END;

    [Test]
    LOCAL PROCEDURE TestEmptyThing@13();
    BEGIN
    END;

    [MessageHandler]
    LOCAL PROCEDURE ConfirmEmptyHandler@14(VAR Msg@1000 : Text[1024]);
    BEGIN
    END;

    EVENT MyEvent@1002();

    BEGIN
    END.
  }
}
`
	res, out := processTestObject(t, src)
	for _, name := range []string{"OnEmptyIntegration", "OnEmptyBusiness", "HandleEmpty", "TestEmptyThing", "ConfirmEmptyHandler", "MyEvent"} {
		if !strings.Contains(out, name) {
			t.Errorf("excluded procedure '%s' must be kept:\n%s", name, out)
		}
		for _, frag := range []string{
			"contains no executable code",
			"contains only comments",
			"but is still referenced",
		} {
			for _, d := range res.Diagnostics {
				if d.Severity == SeverityWarning && strings.Contains(d.Message, "'"+name+"'") && strings.Contains(d.Message, frag) {
					t.Errorf("excluded procedure '%s' must not warn: %v", name, d)
				}
			}
		}
	}

	lookupSrc := `OBJECT Page 50057 Lookup Exclusion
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
    OnLookup=BEGIN
             END;
  }
  CONTENT
  {
  }
  CODE
  {
    BEGIN
    END.
  }
}
`
	res2, out2 := processTestObject(t, lookupSrc)
	if !strings.Contains(out2, "OnLookup=BEGIN") {
		t.Errorf("empty OnLookup must be kept:\n%s", out2)
	}
	if hasWarningMentioning(res2.Diagnostics, "OnLookup") {
		t.Errorf("empty OnLookup must not warn:\n%v", res2.Diagnostics)
	}
}

// Task 7 diff mode: untouched (ModeSkip / ModePartial) empty procedures and
// comment-only triggers are neither deleted nor warned.
func TestEmptyProcDiffModeKeepsUntouched(t *testing.T) {
	src := `OBJECT Codeunit 50058 Diff Dead Locals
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
    OnInsert=BEGIN
               // legacy note stays
             END;
  }
  CODE
  {
    PROCEDURE Main@1();
    BEGIN
      MESSAGE('v2');
    END;

    LOCAL PROCEDURE DeadOld@2();
    BEGIN
      // old disabled logic
    END;

    BEGIN
    END.
  }
}
`
	base := strings.Replace(src, "MESSAGE('v2')", "MESSAGE('v1')", 1)
	res, err := ProcessDiff([]byte(base), []byte(src), config.Default(), testWorkspace(t))
	if err != nil {
		t.Fatal(err)
	}
	out := string(res.Output)
	if !strings.Contains(out, "LOCAL PROCEDURE DeadOld@2") {
		t.Errorf("untouched empty local procedure must not be deleted in diff mode:\n%s", out)
	}
	if !strings.Contains(out, "OnInsert=BEGIN") {
		t.Errorf("untouched comment-only trigger must not be removed in diff mode:\n%s", out)
	}
	if hasWarningMentioning(res.Diagnostics, "DeadOld") {
		t.Errorf("untouched local procedure must not warn in diff mode:\n%v", res.Diagnostics)
	}
	if hasWarningMentioning(res.Diagnostics, "OnInsert") {
		t.Errorf("untouched trigger must not warn in diff mode:\n%v", res.Diagnostics)
	}
	if hasWarningMentioning(res.Diagnostics, "'Main'") {
		t.Errorf("contentful procedure must not warn:\n%v", res.Diagnostics)
	}
}
