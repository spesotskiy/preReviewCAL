package lsp

import (
	"strings"
	"testing"

	"prereviewcal/internal/config"
)

func TestSaveScopeThenElse(t *testing.T) {
	const uri = "untitled:ThenElse"
	const doc = `OBJECT Codeunit 50100 ThenElse
{
  CODE
  {
    VAR
      Товар@1 : Record 27;

    PROCEDURE ЛинияГТД@17(NoL@1000000000 : Code[20]) : Integer;
    BEGIN
      IF (Товар."No." <> NoL) THEN Товар.GET(NoL);
      IF (Товар."Категория для Склада" = Товар."Категория для Склада"::Device) THEN EXIT(0)
      ELSE EXIT (1);
    END;
  }
}
`
	baseline := strings.ReplaceAll(doc, "\n", "\r\n")
	changed := strings.NewReplacer("IF (", "IF ", ") THEN", " THEN").Replace(baseline)
	want := strings.NewReplacer("THEN Товар", "THEN\r\n        Товар", "THEN EXIT", "THEN\r\n        EXIT", "ELSE EXIT (1)", "ELSE\r\n        EXIT(1)").Replace(changed)
	for _, show := range []bool{false, true} {
		cfg := config.Default()
		cfg.LSP.ShowFormatDiagnostics = show
		s := diffScopeTestServer(t, uri, baseline, lspConfigLoaderFor(cfg))
		changeDiffScopeDoc(t, s, uri, changed, 2)
		snap, _ := s.DocumentSnapshot(uri)
		var found int
		keywords := map[int]string{9: "THEN", 10: "THEN", 11: "ELSE"}
		for _, d := range s.computeDiagnostics(snap, s.resolveLoadedConfig(snap), PositionEncodingUTF16) {
			if d.Code != config.RuleBeginPlacement {
				continue
			}
			keyword := keywords[d.Range.Start.Line]
			if !show || keyword == "" || !strings.Contains(d.Message, keyword) {
				t.Fatalf("show=%v: unexpected CAL031: %+v", show, d)
			}
			delete(keywords, d.Range.Start.Line)
			found++
		}
		if show && found != 3 {
			t.Fatalf("missing CAL031 for lines %v", keywords)
		}
		actions := diffScopeCodeActions(t, s, uri, diffScopeFullRange(), []string{CodeActionKindSourceFixAllPreReviewCAL})
		if len(actions) != 0 {
			t.Fatalf("unexpected Fix All: %+v", actions)
		}
		got := formattingApply(t, changed, formattingEdits(t, s, uri, nil), PositionEncodingUTF16)
		if got != want {
			t.Fatalf("show=%v: got %q, want %q", show, got, want)
		}
		changeDiffScopeDoc(t, s, uri, got, 3)
		if edits := formattingEdits(t, s, uri, nil); len(edits) != 0 {
			t.Fatalf("formatting twice: %+v", edits)
		}
	}
}
