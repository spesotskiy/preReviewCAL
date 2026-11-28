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
