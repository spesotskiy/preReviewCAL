package rules

import (
	"strings"
	"testing"

	"prereviewcal/internal/config"
)

// Task 2.1 (real fragment NAV-46641): an outer ELSE before nested "IF ... THEN BEGIN"
// blocks must NOT leak across BEGIN..END and pull a changed hunk back to the outer ELSE indent.
func TestAnchoredIndentationNAV46641(t *testing.T) {
	body := strings.Join([]string{
		"          BEGIN",
		"            IF (DFDocument.\"Trg Section\" = DFDocument.\"Trg Section\"::Purchase) AND (PurchHead.\"Document Type\" = PurchHead.\"Document Type\"::Quote) THEN",
		"            // LCG LEB STR25081 14.02.2022 >>",
		"              ExtVendorProcessL.OnPurchQuoteDFApproved(PurchHead,PurchLine)",
		"            ELSE",
		"            // LCG LEB STR20989 26.07.2021 >>",
		"",
		"            // LCG IR STR14758 20.08.2020 <<",
		"            IF PurchHead.\"Document Type\" = PurchHead.\"Document Type\"::\"Return Order\" THEN BEGIN",
		"              // LCG VIA STR32619 26.08.2022 <<",
		"              IF PurchHead.\"Document SubType\" = PurchHead.\"Document SubType\"::External THEN BEGIN",
		"                // LCG PSY NAV-46640 20.10.2026 <<",
		"                // Подбор ГТД в МС для возврата ДО создания транзита",
		"                IF FA.CheckTaskActivity('NAV-46640', PurchHead.CL_Company) THEN",
		"                  GTDFunctionsL.SendAPIBySignReturnOrder(PurchHead);",
		"                // LCG PSY NAV-46640 20.10.2026 >>",
		"",
		"            // LCG PSY NAV-46641 23.11.2026 <<",
		"            IF FA.CheckTaskActivity('NAV-46641', PurchHead.CL_Company) THEN",
		"              GTDLoadingBufferMgt.SendGTDCorrectionAPI(PurchHead);",
		"            // LCG PSY NAV-46641 23.11.2026 >>",
		"                IF FunctionalActivityL.CheckTaskActivity('STR32619', PurchHead.CL_Company) THEN BEGIN",
		"                  DoWork();",
		"                END;",
		"              END;",
		"              // LCG VIA STR32619 26.08.2022 >>",
		"            END ELSE BEGIN",
		"              DoOther();",
		"            END;",
		"          END;",
	}, "\r\n") + "\r\n"

	// Lines 18-21 are the changed NAV-46641 hunk (1-based).
	changed := map[int]bool{18: true, 19: true, 20: true, 21: true}
	got, didChange := applyAnchoredIndentation(body, 10, 2, false, changed)
	if !didChange {
		t.Fatalf("expected NAV-46641 hunk to be re-indented")
	}

	wantLines := []string{
		"                // LCG PSY NAV-46641 23.11.2026 <<",
		"                IF FA.CheckTaskActivity('NAV-46641', PurchHead.CL_Company) THEN",
		"                  GTDLoadingBufferMgt.SendGTDCorrectionAPI(PurchHead);",
		"                // LCG PSY NAV-46641 23.11.2026 >>",
	}
	wantBlock := strings.Join(wantLines, "\r\n")
	if !strings.Contains(got, wantBlock) {
		t.Fatalf("NAV-46641 hunk not aligned to indent 16:\n--- GOT ---\n%s\n--- WANT SUBSTRING ---\n%s", got, wantBlock)
	}
}

// Task 2.1 (real fragment NAV-46638): after a chain of nested single-statement
// "IF ... THEN ... ERROR(...);", the following block must return cleanly to the
// outermost IF's indent in both partial (anchored) and full modes.
func TestAnchoredAndFullIndentationNAV46638(t *testing.T) {
	body := strings.Join([]string{
		"      BEGIN",
		"        // LCG LEB STR26165 02.02.2022 <<",
		"        IF (_Set) AND (ПодписьНо IN [1,2]) THEN",
		"          IF \"Document Type\" = \"Document Type\"::\"Return Order\" THEN",
		"            IF \"Document Kind\" = \"Document Kind\"::\"EKTP Credit Memo\" THEN",
		"              IF NOT PurchPostSimpleL.CheckEKTPCreditMemoLines(Rec, LineL, ItemNoL) THEN",
		"                ERROR(EKTPCrMemoNotEqualQty, ItemNoL, LineL);",
		"",
		"        // LCG LEB STR26165 02.02.2022 >>",
		"            // LCG PSY NAV-46638 27.10.2026 <<",
		"            IF (ПодписьНо = 1) AND (\"Document Type\" = \"Document Type\"::\"Return Order\") AND",
		"               ((\"Document SubType\" = \"Document SubType\"::External) OR (Функциональность = Функциональность::МежОфис))",
		"            THEN",
		"              IF _Set THEN",
		"                GTDFuncs.CheckPurchReturnGTDUsage(Rec)",
		"              ELSE",
		"                IF GTDFuncs.RevertReturnOrderGtdApi(Rec) THEN",
		"                  УдалитьГТД();",
		"            // LCG PSY NAV-46638 27.10.2026 >>",
		"      END;",
	}, "\r\n") + "\r\n"

	wantBlock := strings.Join([]string{
		"        // LCG PSY NAV-46638 27.10.2026 <<",
		"        IF (ПодписьНо = 1) AND (\"Document Type\" = \"Document Type\"::\"Return Order\") AND",
		"           ((\"Document SubType\" = \"Document SubType\"::External) OR (Функциональность = Функциональность::МежОфис))",
		"        THEN",
		"          IF _Set THEN",
		"            GTDFuncs.CheckPurchReturnGTDUsage(Rec)",
		"          ELSE",
		"            IF GTDFuncs.RevertReturnOrderGtdApi(Rec) THEN",
		"              УдалитьГТД();",
		"        // LCG PSY NAV-46638 27.10.2026 >>",
	}, "\r\n")

	// Partial mode: lines 10-19 are changed.
	changed := map[int]bool{}
	for ln := 10; ln <= 19; ln++ {
		changed[ln] = true
	}
	gotPartial, ok := applyAnchoredIndentation(body, 6, 2, false, changed)
	if !ok || !strings.Contains(gotPartial, wantBlock) {
		t.Fatalf("partial mode NAV-46638 wrong shift:\n--- GOT ---\n%s\n--- WANT SUBSTRING ---\n%s", gotPartial, wantBlock)
	}

	// Full mode must produce the exact same alignment.
	gotFull, ok := applyIndentation(body, 6, 2, false)
	if !ok || !strings.Contains(gotFull, wantBlock) {
		t.Fatalf("full mode NAV-46638 wrong shift:\n--- GOT ---\n%s\n--- WANT SUBSTRING ---\n%s", gotFull, wantBlock)
	}
}

// Task 2.2 (real CASE 200/400/500 fragment): a legacy misindented END; inside
// a CASE arm must NOT shift the following CASE label (400:) right by +2.
func TestCaseArmIndentationAfterMisindentedEndPartialMode(t *testing.T) {
	body := strings.Join([]string{
		"      BEGIN",
		"        CASE TempWebRequestQueueL.\"Request HTTP Status Code\" OF",
		"          200: BEGIN",
		"            GTDLoadingBufferL.MODIFYALL(\"Send Status\", GTDLoadingBufferL.\"Send Status\"::Completed);",
		"            COMMIT;",
		"            END;",
		"            400: MESSAGE(MicroserviceErr2, TempFishDocsL.Код, TempFishL.Текст1);",
		"          500: BEGIN",
		"            IF NOT ReSendP THEN BEGIN",
		"              DoErr();",
		"            END;",
		"          END;",
		"        END;",
		"      END;",
	}, "\r\n") + "\r\n"

	// Line 7 ("400: ...") is changed; legacy "END;" on line 6 is unchanged at indent 12.
	changed := map[int]bool{7: true}
	got, ok := applyAnchoredIndentation(body, 6, 2, false, changed)
	if !ok {
		t.Fatalf("expected changed 400: line to be fixed to CASE + 2")
	}
	wantLine := "          400: MESSAGE(MicroserviceErr2, TempFishDocsL.Код, TempFishL.Текст1);"
	if !strings.Contains(got, "\r\n"+wantLine+"\r\n") {
		t.Fatalf("CASE arm 400: must align at CASE + 2 (10 spaces), got:\n%s", got)
	}
	// Legacy untouched END; on line 6 stays verbatim in partial mode.
	if !strings.Contains(got, "\r\n            END;\r\n") {
		t.Fatalf("untouched legacy END; must stay verbatim in partial mode, got:\n%s", got)
	}
}

// Task 2.2 (full mode): all CASE arms align strictly at CASE + 2 after BEGIN..END;,
// single-line arms, IF..THEN..ELSE arms, and nested CASE arms.
func TestCaseArmIndentationFullMode(t *testing.T) {
	in := strings.Join([]string{
		"    BEGIN",
		"      CASE Status OF",
		"        200: BEGIN",
		"          Do200();",
		"          END;",
		"          400: MESSAGE('Bad');",
		"        404:",
		"          IF Cond THEN",
		"            DoA()",
		"          ELSE",
		"            DoB();",
		"          500:",
		"            BEGIN",
		"              Do500();",
		"            END;",
		"        600: CASE SubStatus OF",
		"          1: DoSub1();",
		"          2: DoSub2();",
		"        END;",
		"      END;",
		"    END;",
	}, "\r\n") + "\r\n"

	want := strings.Join([]string{
		"    BEGIN",
		"      CASE Status OF",
		"        200: BEGIN",
		"          Do200();",
		"        END;",
		"        400: MESSAGE('Bad');",
		"        404:",
		"          IF Cond THEN",
		"            DoA()",
		"          ELSE",
		"            DoB();",
		"        500:",
		"          BEGIN",
		"            Do500();",
		"          END;",
		"        600: CASE SubStatus OF",
		"          1: DoSub1();",
		"          2: DoSub2();",
		"        END;",
		"      END;",
		"    END;",
	}, "\r\n") + "\r\n"

	got, _ := applyIndentation(in, 4, 2, false)
	if got != want {
		t.Fatalf("full mode CASE arm indentation mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", got, want)
	}
}

// Task 2.3 (real fragments LCG NEO STR29268 & LCG KVA STR35458 + overlapping markers):
// closing ">>" code marker must align strictly with its opening "<<" marker, even when
// placed right after "IF ... THEN" or "IF ... THEN BEGIN".
func TestCodeMarkerPairAlignmentFullMode(t *testing.T) {
	in := strings.Join([]string{
		"    BEGIN",
		"      // LCG NEO STR29268 23.05.2022 <<",
		"      LineSkipL := FALSE;",
		"      IF ReservationExcludeP THEN",
		"        LineSkipL := ReservationExists(SalesLineL.\"Document No.\");",
		"      IF NOT LineSkipL THEN",
		"        // LCG NEO STR29268 23.05.2022 >>",
		"        DoNext();",
		"",
		"      // LCG KVA STR35458 15.12.2022 <<",
		"      IF PurchLineL.FINDFIRST() THEN BEGIN",
		"        // LCG KVA STR35458 15.12.2022 >>",
		"        ReleasePurchaseDocumentL.RUN(PurchHead);",
		"      END;",
		"",
		"      // LCG LEB STR20989 26.07.2021 <<",
		"      // LCG LEB STR25081 14.02.2022 <<",
		"      IF CondA THEN",
		"        // LCG LEB STR25081 14.02.2022 >>",
		"        DoA()",
		"      ELSE",
		"        // LCG LEB STR20989 26.07.2021 >>",
		"        DoB();",
		"    END;",
	}, "\r\n") + "\r\n"

	want := strings.Join([]string{
		"    BEGIN",
		"      // LCG NEO STR29268 23.05.2022 <<",
		"      LineSkipL := FALSE;",
		"      IF ReservationExcludeP THEN",
		"        LineSkipL := ReservationExists(SalesLineL.\"Document No.\");",
		"      IF NOT LineSkipL THEN",
		"      // LCG NEO STR29268 23.05.2022 >>",
		"        DoNext();",
		"",
		"      // LCG KVA STR35458 15.12.2022 <<",
		"      IF PurchLineL.FINDFIRST() THEN BEGIN",
		"      // LCG KVA STR35458 15.12.2022 >>",
		"        ReleasePurchaseDocumentL.RUN(PurchHead);",
		"      END;",
		"",
		"      // LCG LEB STR20989 26.07.2021 <<",
		"      // LCG LEB STR25081 14.02.2022 <<",
		"      IF CondA THEN",
		"      // LCG LEB STR25081 14.02.2022 >>",
		"        DoA()",
		"      ELSE",
		"      // LCG LEB STR20989 26.07.2021 >>",
		"        DoB();",
		"    END;",
	}, "\r\n") + "\r\n"

	got, ok := applyIndentation(in, 4, 2, false)
	if !ok || got != want {
		t.Fatalf("paired code marker alignment mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", got, want)
	}
}

// Task 2.3 (partial/diff mode): when the opening "<<" marker is untouched and
// the closing ">>" marker is on a changed line right after "IF ... THEN", the
// closing marker still aligns with the untouched opening marker.
func TestCodeMarkerPairAlignmentPartialMode(t *testing.T) {
	body := strings.Join([]string{
		"    BEGIN",
		"        // LCG NEO STR29268 23.05.2022 <<",
		"        LineSkipL := FALSE;",
		"        IF NOT LineSkipL THEN",
		"          // LCG NEO STR29268 23.05.2022 >>",
		"          DoNext();",
		"    END;",
	}, "\r\n") + "\r\n"

	changed := map[int]bool{5: true, 6: true}
	got, ok := applyAnchoredIndentation(body, 4, 2, false, changed)
	if !ok {
		t.Fatalf("expected closing marker on line 5 to align with opening marker at 8 spaces")
	}
	want := strings.Join([]string{
		"    BEGIN",
		"        // LCG NEO STR29268 23.05.2022 <<",
		"        LineSkipL := FALSE;",
		"        IF NOT LineSkipL THEN",
		"        // LCG NEO STR29268 23.05.2022 >>",
		"          DoNext();",
		"    END;",
	}, "\r\n") + "\r\n"
	if got != want {
		t.Fatalf("partial mode marker alignment mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", got, want)
	}
}

// Task 2.3 (end-to-end with custom codeMarkerPattern in config).
func TestCodeMarkerCustomPatternAlignmentEndToEnd(t *testing.T) {
	src := `OBJECT Codeunit 50044 Custom Marker Align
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
    PROCEDURE Run@1(FlagP@1000 : Boolean);
    BEGIN
      // MOD-123 <<
      IF FlagP THEN
        // MOD-123 >>
        MESSAGE('ok');
    END;

    BEGIN
    END.
  }
}
`
	cfg, err := config.Parse([]byte(`{"comments":{"codeMarkerPattern":"^\\s*//\\s*MOD-\\d+(?:\\s*(?:<<|>>).*)?$"}}`))
	if err != nil {
		t.Fatal(err)
	}
	res, err := Process([]byte(src), cfg, testWorkspace(t))
	if err != nil {
		t.Fatal(err)
	}
	wantSub := "      // MOD-123 <<\n      IF FlagP THEN\n      // MOD-123 >>\n        MESSAGE('ok');"
	if !strings.Contains(string(res.Output), wantSub) {
		t.Fatalf("custom marker >> must align with <<:\n%s", string(res.Output))
	}
	// Verify idempotency.
	res2, err := Process(res.Output, cfg, testWorkspace(t))
	if err != nil {
		t.Fatal(err)
	}
	if res2.Changed {
		t.Fatalf("custom marker alignment not idempotent:\n%s", string(res2.Output))
	}
}

func crlfLines(lines ...string) string {
	return strings.Join(lines, "\r\n") + "\r\n"
}

func assertAnchoredExact(t *testing.T, body string, baseIndent int, changed map[int]bool, want string, wantChanged bool) {
	t.Helper()
	got, didChange := applyAnchoredIndentation(body, baseIndent, 2, false, changed)
	if didChange != wantChanged {
		t.Fatalf("applyAnchoredIndentation changed=%v, want %v\n--- GOT ---\n%s\n--- WANT ---\n%s", didChange, wantChanged, got, want)
	}
	if got != want {
		t.Fatalf("applyAnchoredIndentation mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", got, want)
	}
	got2, didChange2 := applyAnchoredIndentation(got, baseIndent, 2, false, changed)
	if didChange2 || got2 != got {
		t.Fatalf("applyAnchoredIndentation not idempotent (changed=%v):\n--- FIRST ---\n%s\n--- SECOND ---\n%s", didChange2, got, got2)
	}
}

// Partial mode: inserting a new single-statement IF ... THEN above an existing
// nested IF block must shift the three untouched wrapped lines by +2 and leave
// everything before/after the wrapper byte-for-byte verbatim.
func TestAnchoredIndentationPartialWrapperSingleIf(t *testing.T) {
	body := crlfLines(
		"    BEGIN",
		"      IF Something THEN BEGIN",
		"        DoBefore();",
		"        IF \"Account No.\" <> '' THEN",
		"        IF \"IC Partner G/L Acc. No.\" <> '' THEN",
		"          IF ICGLAcount.GET(\"IC Partner G/L Acc. No.\") THEN",
		"            ICGLAcount.TESTFIELD(Blocked,FALSE);",
		"        DoAfter();",
		"      END;",
		"    END;",
	)
	want := crlfLines(
		"    BEGIN",
		"      IF Something THEN BEGIN",
		"        DoBefore();",
		"        IF \"Account No.\" <> '' THEN",
		"          IF \"IC Partner G/L Acc. No.\" <> '' THEN",
		"            IF ICGLAcount.GET(\"IC Partner G/L Acc. No.\") THEN",
		"              ICGLAcount.TESTFIELD(Blocked,FALSE);",
		"        DoAfter();",
		"      END;",
		"    END;",
	)
	assertAnchoredExact(t, body, 4, map[int]bool{4: true}, want, true)

	fullBody := crlfLines(
		"    BEGIN",
		"        DoBeforeFiller();",
		"        DoBeforeFiller2();",
		"        IF \"Account No.\" <> '' THEN",
		"        IF \"IC Partner G/L Acc. No.\" <> '' THEN",
		"          IF ICGLAcount.GET(\"IC Partner G/L Acc. No.\") THEN",
		"            ICGLAcount.TESTFIELD(Blocked,FALSE);",
		"        DoAfter();",
		"    END;",
	)
	fullWant := crlfLines(
		"    BEGIN",
		"        DoBeforeFiller();",
		"        DoBeforeFiller2();",
		"        IF \"Account No.\" <> '' THEN",
		"          IF \"IC Partner G/L Acc. No.\" <> '' THEN",
		"            IF ICGLAcount.GET(\"IC Partner G/L Acc. No.\") THEN",
		"              ICGLAcount.TESTFIELD(Blocked,FALSE);",
		"        DoAfter();",
		"    END;",
	)
	// Same check with a single-line IF...THEN wrapper in a parent BEGIN at indent 4.
	assertAnchoredExact(t, fullBody, 4, map[int]bool{4: true}, fullWant, true)
}

// End-to-end ProcessDiff (ModePartial): the only changed line is the new
// IF ... THEN wrapper; untouched wrapped lines must shift while CAL032 must not
// touch spacing inside them and surrounding lines must stay verbatim.
func TestProcessDiffPartialWrapperSingleIf(t *testing.T) {
	base := `OBJECT Codeunit 50100 Wrapper Test
{
  OBJECT-PROPERTIES
  {
    Date=25.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE RunCheck@1();
    BEGIN
      IF Something THEN BEGIN
        DoBefore();
        IF "IC Partner G/L Acc. No." <> '' THEN
          IF ICGLAcount.GET("IC Partner G/L Acc. No.") THEN
            ICGLAcount.TESTFIELD(Blocked,FALSE);
        DoAfter();
      END;
    END;

    BEGIN
    END.
  }
}
`
	modified := strings.Replace(base,
		"        IF \"IC Partner G/L Acc. No.\" <> '' THEN",
		"        IF \"Account No.\" <> '' THEN\n        IF \"IC Partner G/L Acc. No.\" <> '' THEN", 1)
	want := strings.Replace(modified,
		"        IF \"IC Partner G/L Acc. No.\" <> '' THEN\n          IF ICGLAcount.GET(\"IC Partner G/L Acc. No.\") THEN\n            ICGLAcount.TESTFIELD(Blocked,FALSE);",
		"          IF \"IC Partner G/L Acc. No.\" <> '' THEN\n            IF ICGLAcount.GET(\"IC Partner G/L Acc. No.\") THEN\n              ICGLAcount.TESTFIELD(Blocked,FALSE);", 1)

	cfg := config.Default()
	cfg.Diff.MaxOldFunctionLines = 3
	res, err := ProcessDiff([]byte(base), []byte(modified), cfg, testWorkspace(t))
	if err != nil {
		t.Fatalf("ProcessDiff: %v", err)
	}
	if string(res.Output) != want {
		t.Fatalf("ProcessDiff partial wrapper mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", string(res.Output), want)
	}
	if !strings.Contains(string(res.Output), "ICGLAcount.TESTFIELD(Blocked,FALSE);") {
		t.Fatalf("CAL032 must not touch spacing inside untouched wrapped line:\n%s", string(res.Output))
	}
}

// Partial mode: a new IF ... THEN BEGIN ... END; wrapper around several
// untouched statements (nested IF, comment, empty line) shifts every line
// inside BEGIN..END; by +2 and keeps outside lines verbatim.
func TestAnchoredIndentationPartialWrapperBeginEndBlock(t *testing.T) {
	body := crlfLines(
		"    BEGIN",
		"      DoBefore();",
		"      IF Wrap THEN BEGIN",
		"      DoStep1();",
		"      // keep comment",
		"",
		"      IF OldCond THEN",
		"        DoOld();",
		"      DoStep2();",
		"      END;",
		"      DoAfter();",
		"    END;",
	)
	want := crlfLines(
		"    BEGIN",
		"      DoBefore();",
		"      IF Wrap THEN BEGIN",
		"        DoStep1();",
		"        // keep comment",
		"",
		"        IF OldCond THEN",
		"          DoOld();",
		"        DoStep2();",
		"      END;",
		"      DoAfter();",
		"    END;",
	)
	assertAnchoredExact(t, body, 4, map[int]bool{3: true, 10: true}, want, true)
}

// Partial mode: a new single-statement IF ... THEN wrapper above an untouched
// BEGIN ... END; block shifts BEGIN, its body and END; by +2; following code
// stays verbatim.
func TestAnchoredIndentationPartialWrapperOverExistingBeginEnd(t *testing.T) {
	body := crlfLines(
		"    BEGIN",
		"      DoBefore();",
		"      IF Wrap THEN",
		"      BEGIN",
		"        DoInner();",
		"        IF Old THEN",
		"          DoOld();",
		"      END;",
		"      DoAfter();",
		"    END;",
	)
	want := crlfLines(
		"    BEGIN",
		"      DoBefore();",
		"      IF Wrap THEN",
		"        BEGIN",
		"          DoInner();",
		"          IF Old THEN",
		"            DoOld();",
		"        END;",
		"      DoAfter();",
		"    END;",
	)
	assertAnchoredExact(t, body, 4, map[int]bool{3: true}, want, true)
}

// Partial mode: REPEAT ... UNTIL wrapper shifts its untouched body by +2 while
// UNTIL and following code stay outside the active wrapper.
func TestAnchoredIndentationPartialWrapperRepeatUntil(t *testing.T) {
	body := crlfLines(
		"    BEGIN",
		"      DoBefore();",
		"      REPEAT",
		"      DoStep1();",
		"      IF OldCond THEN",
		"        DoOld();",
		"      DoStep2();",
		"      UNTIL Done;",
		"      DoAfter();",
		"    END;",
	)
	want := crlfLines(
		"    BEGIN",
		"      DoBefore();",
		"      REPEAT",
		"        DoStep1();",
		"        IF OldCond THEN",
		"          DoOld();",
		"        DoStep2();",
		"      UNTIL Done;",
		"      DoAfter();",
		"    END;",
	)
	assertAnchoredExact(t, body, 4, map[int]bool{3: true}, want, true)
}

// Partial mode: WITH ... DO BEGIN ... END; wrapper shifts its untouched body
// by +2 and leaves following code untouched.
func TestAnchoredIndentationPartialWrapperWithDoBegin(t *testing.T) {
	body := crlfLines(
		"    BEGIN",
		"      DoBefore();",
		"      WITH Rec DO BEGIN",
		"      DoStep1();",
		"      IF OldCond THEN",
		"        DoOld();",
		"      END;",
		"      DoAfter();",
		"    END;",
	)
	want := crlfLines(
		"    BEGIN",
		"      DoBefore();",
		"      WITH Rec DO BEGIN",
		"        DoStep1();",
		"        IF OldCond THEN",
		"          DoOld();",
		"      END;",
		"      DoAfter();",
		"    END;",
	)
	assertAnchoredExact(t, body, 4, map[int]bool{3: true, 7: true}, want, true)
}

// Partial mode: FOR ... DO wrapper shifts its untouched single-statement body
// by +2 and leaves following code untouched.
func TestAnchoredIndentationPartialWrapperForDo(t *testing.T) {
	body := crlfLines(
		"    BEGIN",
		"      DoBefore();",
		"      FOR I := 1 TO 10 DO",
		"      DoStep1();",
		"      DoAfter();",
		"    END;",
	)
	want := crlfLines(
		"    BEGIN",
		"      DoBefore();",
		"      FOR I := 1 TO 10 DO",
		"        DoStep1();",
		"      DoAfter();",
		"    END;",
	)
	assertAnchoredExact(t, body, 4, map[int]bool{3: true}, want, true)
}

// Partial mode negative: editing the condition of an existing IF ... THEN BEGIN
// must NOT reformat its untouched body, even if legacy lines inside are
// misaligned.
func TestAnchoredIndentationPartialNoReindentEditedIfBegin(t *testing.T) {
	body := crlfLines(
		"    BEGIN",
		"      IF A AND B THEN BEGIN",
		"        DoFirst();",
		"          LegacyMisaligned();",
		"        DoLast();",
		"      END;",
		"      DoAfter();",
		"    END;",
	)
	assertAnchoredExact(t, body, 4, map[int]bool{2: true}, body, false)
}

// Partial mode negative: editing the condition of an existing single-statement
// IF must NOT touch an already indented (or more indented) untouched body line.
func TestAnchoredIndentationPartialNoReindentEditedSingleIf(t *testing.T) {
	body := crlfLines(
		"    BEGIN",
		"      IF A AND B THEN",
		"          DoWork();",
		"      DoAfter();",
		"    END;",
	)
	assertAnchoredExact(t, body, 4, map[int]bool{2: true}, body, false)
}

// Partial mode negative: adding a regular statement ending with ';' before an
// existing block must not touch the existing block.
func TestAnchoredIndentationPartialNoReindentPlainStatement(t *testing.T) {
	body := crlfLines(
		"    BEGIN",
		"      DoBefore();",
		"        NewStmt();",
		"      IF Old THEN",
		"        DoOld();",
		"      DoAfter();",
		"    END;",
	)
	want := crlfLines(
		"    BEGIN",
		"      DoBefore();",
		"      NewStmt();",
		"      IF Old THEN",
		"        DoOld();",
		"      DoAfter();",
		"    END;",
	)
	assertAnchoredExact(t, body, 4, map[int]bool{3: true}, want, true)
}

// Partial mode: {...} block comments inside a newly wrapped body are never
// modified, while regular comments and code inside the wrapper shift by +2.
func TestAnchoredIndentationPartialWrapperPreservesBlockComment(t *testing.T) {
	body := crlfLines(
		"    BEGIN",
		"      DoBefore();",
		"      IF Wrap THEN BEGIN",
		"      // old comment",
		"      {",
		"          block line one;",
		"        block line two;",
		"      }",
		"      DoWork();",
		"      END;",
		"      DoAfter();",
		"    END;",
	)
	want := crlfLines(
		"    BEGIN",
		"      DoBefore();",
		"      IF Wrap THEN BEGIN",
		"        // old comment",
		"      {",
		"          block line one;",
		"        block line two;",
		"      }",
		"        DoWork();",
		"      END;",
		"      DoAfter();",
		"    END;",
	)
	assertAnchoredExact(t, body, 4, map[int]bool{3: true, 10: true}, want, true)
}

// Partial mode: a new changed multiline IF condition propagates its changed
// opener through the THEN line and shifts the untouched body by +2.
func TestAnchoredIndentationPartialWrapperMultilineIf(t *testing.T) {
	body := crlfLines(
		"    BEGIN",
		"      IF A AND",
		"        B THEN",
		"      DoOld();",
		"      DoAfter();",
		"    END;",
	)
	want := crlfLines(
		"    BEGIN",
		"      IF A AND",
		"         B THEN",
		"        DoOld();",
		"      DoAfter();",
		"    END;",
	)
	assertAnchoredExact(t, body, 4, map[int]bool{2: true, 3: true}, want, true)
}

// Partial mode: a changed END ELSE BEGIN line opens a new body frame whose
// untouched content shifts by +2, and following code stays verbatim.
func TestAnchoredIndentationPartialWrapperEndElseBegin(t *testing.T) {
	body := crlfLines(
		"    BEGIN",
		"      IF A THEN BEGIN",
		"        DoA();",
		"      END ELSE BEGIN",
		"      DoOld();",
		"      END;",
		"      DoAfter();",
		"    END;",
	)
	want := crlfLines(
		"    BEGIN",
		"      IF A THEN BEGIN",
		"        DoA();",
		"      END ELSE BEGIN",
		"        DoOld();",
		"      END;",
		"      DoAfter();",
		"    END;",
	)
	assertAnchoredExact(t, body, 4, map[int]bool{4: true}, want, true)
}

// Partial mode: two changed single-statement wrappers inserted in a row both
// activate so the untouched body shifts by +4 and the rest stays verbatim.
func TestAnchoredIndentationPartialTwoChangedWrappers(t *testing.T) {
	body := crlfLines(
		"    BEGIN",
		"      IF Outer THEN",
		"      IF Inner THEN",
		"      DoOld();",
		"      DoAfter();",
		"    END;",
	)
	want := crlfLines(
		"    BEGIN",
		"      IF Outer THEN",
		"        IF Inner THEN",
		"          DoOld();",
		"      DoAfter();",
		"    END;",
	)
	assertAnchoredExact(t, body, 4, map[int]bool{2: true, 3: true}, want, true)
}

// Partial mode: an untouched outer misindented END; closing an outer BEGIN
// after a newly wrapped single statement without trailing ';' must stay verbatim.
func TestAnchoredIndentationPartialOuterEndAfterNoSemiChild(t *testing.T) {
	body := crlfLines(
		"    BEGIN",
		"      IF Outer THEN BEGIN",
		"        IF Guard THEN",
		"        DoOld()",
		"          END;",
		"    END;",
	)
	want := crlfLines(
		"    BEGIN",
		"      IF Outer THEN BEGIN",
		"        IF Guard THEN",
		"          DoOld()",
		"          END;",
		"    END;",
	)
	assertAnchoredExact(t, body, 4, map[int]bool{3: true}, want, true)
}

// Continuation-line IN [...] inside a multiline IF must align '[' at the IN
// line's indent + indentSize (matching formatInLists) so CAL030 and CAL031 do
// not fight each other and full formatting is idempotent with 0 diagnostics.
func TestMultilineIfContinuationInListAlignsWithFormatInLists(t *testing.T) {
	src := crlfLines(
		"OBJECT Codeunit 50120 In Continuation Test",
		"{",
		"  OBJECT-PROPERTIES",
		"  {",
		"    Date=25.12.26;",
		"    Time=00:00:00;",
		"    Modified=Yes;",
		"    Version List=TEST;",
		"  }",
		"  PROPERTIES",
		"  {",
		"  }",
		"  CODE",
		"  {",
		"    PROCEDURE Check@1000();",
		"    BEGIN",
		"      IF TRUE THEN BEGIN",
		"        IF TRUE THEN BEGIN",
		"          IF (\"Bal. Account No.\" <> '') AND",
		"             (NOT \"System-Created Entry\") AND",
		"             (\"Account Type\" IN",
		"              [\"Account Type\"::Customer,",
		"               \"Account Type\"::Vendor,",
		"               \"Account Type\"::\"Fixed Asset\"])",
		"          THEN BEGIN",
		"            MESSAGE('1');",
		"            EXIT;",
		"          END;",
		"        END;",
		"      END;",
		"    END;",
		"",
		"    BEGIN",
		"    END.",
		"  }",
		"}",
	)
	cfg := config.Default()
	res, err := ProcessWithOptions([]byte(src), cfg, nil, ProcessOptions{Mode: ModeFix})
	if err != nil {
		t.Fatalf("Process Fix: %v", err)
	}
	wantBlock := crlfLines(
		"          IF (\"Bal. Account No.\" <> '') AND",
		"             (NOT \"System-Created Entry\") AND",
		"             (\"Account Type\" IN",
		"               [\"Account Type\"::Customer,",
		"                \"Account Type\"::Vendor,",
		"                \"Account Type\"::\"Fixed Asset\"])",
		"          THEN BEGIN",
	)
	if !strings.Contains(string(res.Output), wantBlock) {
		t.Fatalf("unexpected formatted IN block:\n--- GOT ---\n%s\n--- WANT SUBSTRING ---\n%s", string(res.Output), wantBlock)
	}

	// Second pass must be idempotent and ModeAnalyze must emit 0 CAL030/CAL031 diagnostics.
	res2, err := ProcessWithOptions(res.Output, cfg, nil, ProcessOptions{Mode: ModeFix})
	if err != nil {
		t.Fatalf("Process Fix 2nd pass: %v", err)
	}
	if res2.Changed {
		t.Fatalf("second pass not idempotent:\n%s", string(res2.Output))
	}
	an, err := ProcessWithOptions(res.Output, cfg, nil, ProcessOptions{Mode: ModeAnalyze})
	if err != nil {
		t.Fatalf("Process Analyze: %v", err)
	}
	for _, d := range an.Diagnostics {
		if d.Rule == config.RuleIndentation || d.Rule == config.RuleBeginPlacement {
			t.Fatalf("unexpected formatting diagnostic after fix: %+v", d)
		}
	}
}

// Partial mode: shifting only the '[' line of an under-indented continuation
// IN [...] list aligns '[' to IN-line + 2 and shifts subsequent bracket items
// to '[' + 1 instead of pulling '[' left of '(' or leaving items staggered.
func TestAnchoredIndentationPartialContinuationInList(t *testing.T) {
	body := crlfLines(
		"    BEGIN",
		"      IF TRUE THEN BEGIN",
		"        IF TRUE THEN BEGIN",
		"          IF (\"Bal. Account No.\" <> '') AND",
		"             (NOT \"System-Created Entry\") AND",
		"             (\"Account Type\" IN",
		"            [\"Account Type\"::Customer,",
		"               \"Account Type\"::Vendor,",
		"               \"Account Type\"::\"Fixed Asset\"])",
		"          THEN BEGIN",
		"            MESSAGE('1');",
		"            EXIT;",
		"          END;",
		"        END;",
		"      END;",
		"    END;",
	)
	want := crlfLines(
		"    BEGIN",
		"      IF TRUE THEN BEGIN",
		"        IF TRUE THEN BEGIN",
		"          IF (\"Bal. Account No.\" <> '') AND",
		"             (NOT \"System-Created Entry\") AND",
		"             (\"Account Type\" IN",
		"               [\"Account Type\"::Customer,",
		"                \"Account Type\"::Vendor,",
		"                \"Account Type\"::\"Fixed Asset\"])",
		"          THEN BEGIN",
		"            MESSAGE('1');",
		"            EXIT;",
		"          END;",
		"        END;",
		"      END;",
		"    END;",
	)
	assertAnchoredExact(t, body, 4, map[int]bool{7: true}, want, true)
}

// Multiline assignment with continuation-line IN [...] must also keep CAL030
// and formatInLists in exact agreement (idempotent, 0 CAL030/CAL031 warnings).
func TestMultilineAssignmentContinuationInList(t *testing.T) {
	body := crlfLines(
		"    BEGIN",
		"      Result :=",
		"        (\"Account Type\" IN",
		"          [\"Account Type\"::Customer,",
		"           \"Account Type\"::Vendor]);",
		"    END;",
	)
	got, changed := applyIndentation(body, 4, 2, false)
	if changed || got != body {
		t.Fatalf("already-aligned assignment continuation IN list must not change:\n--- GOT ---\n%s\n--- WANT ---\n%s", got, body)
	}
}

// Partial mode negative case: editing '[' line of an already-aligned IN list
// must not disturb untouched subsequent items.
func TestAnchoredIndentationPartialAlreadyAlignedInListUntouched(t *testing.T) {
	body := crlfLines(
		"    BEGIN",
		"      IF (\"Bal. Account No.\" <> '') AND",
		"         (\"Account Type\" IN",
		"           [\"Account Type\"::Customer,",
		"            \"Account Type\"::Vendor,",
		"             \"Account Type\"::\"Fixed Asset\"])",
		"      THEN",
		"        EXIT;",
		"    END;",
	)
	assertAnchoredExact(t, body, 4, map[int]bool{4: true}, body, false)
}

func TestIndentationInlineBeginAndEndWithoutPlacement(t *testing.T) {
	t.Run("balanced inline ASSERTERROR BEGIN ... END", func(t *testing.T) {
		body := crlfLines(
			"    BEGIN",
			"      IF A THEN BEGIN",
			"        IF B THEN BEGIN",
			"          ASSERTERROR BEGIN PayrollLedgerEntry.MODIFY; END",
			"        END;",
			"      END;",
			"    END;",
		)
		got, changed := applyIndentation(body, 4, 2, false)
		if changed || got != body {
			t.Fatalf("balanced inline BEGIN..END must not shift outer ENDs:\n--- GOT ---\n%s\n--- WANT ---\n%s", got, body)
		}
	})

	t.Run("unsplit inline BEGIN pushes frameBegin", func(t *testing.T) {
		body := crlfLines(
			"    BEGIN",
			"      IF A THEN BEGIN",
			"        IF B THEN BEGIN",
			"          ASSERTERROR BEGIN PayrollLedgerEntry.MODIFY;",
			"        END",
			"      END;",
			"    END;",
			"    END;",
		)
		want := crlfLines(
			"    BEGIN",
			"      IF A THEN BEGIN",
			"        IF B THEN BEGIN",
			"          ASSERTERROR BEGIN PayrollLedgerEntry.MODIFY;",
			"          END",
			"        END;",
			"      END;",
			"    END;",
		)
		got, changed := applyIndentation(body, 4, 2, false)
		if !changed || got != want {
			t.Fatalf("unsplit inline BEGIN mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", got, want)
		}
	})

	t.Run("inline closing END pops frameBegin in partial mode", func(t *testing.T) {
		body := crlfLines(
			"    BEGIN",
			"      ASSERTERROR BEGIN",
			"        PayrollLedgerEntry.MODIFY; END",
			"        NextStmt();",
			"    END;",
		)
		want := crlfLines(
			"    BEGIN",
			"      ASSERTERROR BEGIN",
			"        PayrollLedgerEntry.MODIFY; END",
			"      NextStmt();",
			"    END;",
		)
		assertAnchoredExact(t, body, 4, map[int]bool{4: true}, want, true)
	})

	t.Run("ASSERTERROR standalone opener indents next statement", func(t *testing.T) {
		body := crlfLines(
			"    BEGIN",
			"      ASSERTERROR",
			"      PayrollLedgerEntry.MODIFY;",
			"      NextStmt();",
			"    END;",
		)
		want := crlfLines(
			"    BEGIN",
			"      ASSERTERROR",
			"        PayrollLedgerEntry.MODIFY;",
			"      NextStmt();",
			"    END;",
		)
		got, changed := applyIndentation(body, 4, 2, false)
		if !changed || got != want {
			t.Fatalf("standalone ASSERTERROR opener mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", got, want)
		}
	})

	t.Run("inline empty BEGIN END followed by ELSE", func(t *testing.T) {
		body := crlfLines(
			"    BEGIN",
			"      IF Cond THEN BEGIN END ELSE",
			"      DoB();",
			"      After();",
			"    END;",
		)
		want := crlfLines(
			"    BEGIN",
			"      IF Cond THEN BEGIN END ELSE",
			"        DoB();",
			"      After();",
			"    END;",
		)
		got, changed := applyIndentation(body, 4, 2, false)
		if !changed || got != want {
			t.Fatalf("inline BEGIN END ELSE mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", got, want)
		}
	})
}

// A stray END in the middle of a body must not close the root BEGIN: it is
// indented to BEGIN + indentSize and only the final END returns to BEGIN.
func TestIndentationStrayEndInBodyKeepsRootBlock(t *testing.T) {
	body := crlfLines(
		"    BEGIN",
		"      IF A THEN BEGIN",
		"      DoA();",
		"        END;",
		"  END;",
		"      DoB();",
		"    END;",
	)
	want := crlfLines(
		"    BEGIN",
		"      IF A THEN BEGIN",
		"        DoA();",
		"      END;",
		"      END;",
		"      DoB();",
		"    END;",
	)
	got, changed := applyIndentation(body, 4, 2, false)
	if !changed || got != want {
		t.Fatalf("stray END must not close root BEGIN:\n--- GOT ---\n%s\n--- WANT ---\n%s", got, want)
	}
	if got2, changed2 := applyIndentation(got, 4, 2, false); changed2 || got2 != got {
		t.Fatalf("stray END body not idempotent:\n--- GOT ---\n%s", got2)
	}
}

// Real fragment: three BEGIN and four END (the ASSERTERROR BEGIN was removed).
// No inner END or statement may be left of BEGIN + indentSize (column 6), and
// the final END; returns to column 4.
func TestIndentationThreeBeginFourEndNoLeftOverflow(t *testing.T) {
	body := crlfLines(
		"    BEGIN",
		"      IF GenJnlLine.\"Payroll Ledger Entry No.\" <> 0 THEN BEGIN",
		"        PayrollLedgerEntry.GET(GenJnlLine.\"Payroll Ledger Entry No.\");",
		"        IF PayrollLedgerEntry.\"Action Start Date\" < PayrollLedgerEntry.\"Period End Date\" THEN BEGIN",
		"          PayrollLedgerEntry.\"Future Period Vacation Posted\" := TRUE;",
		"          ASSERTERROR",
		"            PayrollLedgerEntry.MODIFY;",
		"          END",
		"        END;",
		"      END;",
		"    END;",
	)
	got, _ := applyIndentation(body, 4, 2, false)
	for i, line := range strings.Split(strings.TrimSuffix(got, "\r\n"), "\r\n") {
		if strings.TrimSpace(line) == "" || i == 0 {
			continue
		}
		indent := countLeadingSpaces(line)
		if strings.TrimSpace(line) == "END;" && indent == 4 {
			continue
		}
		if indent < 6 {
			t.Fatalf("line %d left of BEGIN + indentSize (%d < 6):\n%s", i+1, indent, got)
		}
	}
	lines := strings.Split(strings.TrimSuffix(got, "\r\n"), "\r\n")
	if last := lines[len(lines)-1]; last != "    END;" {
		t.Fatalf("final END must stay at column 4, got %q:\n%s", last, got)
	}
}

// ModePartial: an untouched legacy statement at column 2 must not drag the
// changed statement after it left of BEGIN + indentSize.
func TestAnchoredIndentationLegacyLineBelowBeginFloor(t *testing.T) {
	t.Run("changed sibling after untouched legacy statement", func(t *testing.T) {
		body := crlfLines(
			"    BEGIN",
			"  DoLegacy();",
			"    DoChanged();",
			"    END;",
		)
		want := crlfLines(
			"    BEGIN",
			"  DoLegacy();",
			"      DoChanged();",
			"    END;",
		)
		assertAnchoredExact(t, body, 4, map[int]bool{3: true}, want, true)
	})

	t.Run("changed statement after untouched legacy IF at column 2", func(t *testing.T) {
		body := crlfLines(
			"    BEGIN",
			"  IF Legacy THEN",
			"    DoLegacy();",
			"    DoChanged();",
			"    END;",
		)
		want := crlfLines(
			"    BEGIN",
			"  IF Legacy THEN",
			"    DoLegacy();",
			"      DoChanged();",
			"    END;",
		)
		assertAnchoredExact(t, body, 4, map[int]bool{4: true}, want, true)
	})

	t.Run("changed statement inside untouched legacy IF at column 2", func(t *testing.T) {
		body := crlfLines(
			"    BEGIN",
			"  IF Legacy THEN",
			"    DoChanged();",
			"    END;",
		)
		want := crlfLines(
			"    BEGIN",
			"  IF Legacy THEN",
			"      DoChanged();",
			"    END;",
		)
		assertAnchoredExact(t, body, 4, map[int]bool{3: true}, want, true)
	})
}

// Negative: a valid procedure with three BEGIN and three END; (ASSERTERROR in both
// the split and single-line form) must be left exactly as it is, and stay idempotent.
func TestIndentationValidNestedAssertErrorUnchanged(t *testing.T) {
	t.Run("ASSERTERROR split over two lines", func(t *testing.T) {
		body := crlfLines(
			"    BEGIN",
			"      IF GenJnlLine.\"Payroll Ledger Entry No.\" <> 0 THEN BEGIN",
			"        PayrollLedgerEntry.GET(GenJnlLine.\"Payroll Ledger Entry No.\");",
			"        IF PayrollLedgerEntry.\"Action Start Date\" < PayrollLedgerEntry.\"Period End Date\" THEN BEGIN",
			"          PayrollLedgerEntry.\"Future Period Vacation Posted\" := TRUE;",
			"          ASSERTERROR",
			"            PayrollLedgerEntry.MODIFY;",
			"        END;",
			"      END;",
			"    END;",
		)
		got, changed := applyIndentation(body, 4, 2, false)
		if changed || got != body {
			t.Fatalf("valid split ASSERTERROR must not be re-indented:\n--- GOT ---\n%s\n--- WANT ---\n%s", got, body)
		}
	})

	t.Run("ASSERTERROR on one line", func(t *testing.T) {
		body := crlfLines(
			"    BEGIN",
			"      IF GenJnlLine.\"Payroll Ledger Entry No.\" <> 0 THEN BEGIN",
			"        PayrollLedgerEntry.GET(GenJnlLine.\"Payroll Ledger Entry No.\");",
			"        IF PayrollLedgerEntry.\"Action Start Date\" < PayrollLedgerEntry.\"Period End Date\" THEN BEGIN",
			"          PayrollLedgerEntry.\"Future Period Vacation Posted\" := TRUE;",
			"          ASSERTERROR PayrollLedgerEntry.MODIFY;",
			"        END;",
			"      END;",
			"    END;",
		)
		got, changed := applyIndentation(body, 4, 2, false)
		if changed || got != body {
			t.Fatalf("valid single-line ASSERTERROR must not be re-indented:\n--- GOT ---\n%s\n--- WANT ---\n%s", got, body)
		}
		if got2, changed2 := applyIndentation(got, 4, 2, false); changed2 || got2 != got {
			t.Fatalf("valid single-line ASSERTERROR not idempotent:\n%s", got2)
		}
	})
}
