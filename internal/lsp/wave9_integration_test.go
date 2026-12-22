package lsp

import (
	"strings"
	"testing"
)

func TestWave9QuickFixAndRecovery(t *testing.T) {
	const doc = `OBJECT Codeunit 50014 Test
{
  CODE
  {
    VAR
      Text001@1 : TextConst 'ENU=Missing;RUS=Отсутствует';

    PROCEDURE Demo@1();
    BEGIN
      ERROR(Text001);
      IF CALCDATE('1M',TODAY()) = TODAY() THEN
        ERROR(Text001);
    END;

    BEGIN
    END.
  }
}
`
	c := startServer(t, func(s *Server) {
		s.SetDebounce(0)
		s.SetConfigLoader(func(dir, path string) (LoadedConfig, error) {
			loaded, err := onlyRulesConfigLoader("CAL014", "CAL051")(dir, path)
			on := true
			for _, id := range []string{"CAL014", "CAL051"} {
				rc := loaded.Config.Rules[id]
				rc.AutoFix = &on
				if id == "CAL051" {
					rc.SourceLocale = "ENU"
					rc.VerifiedFormulas = []string{"1M"}
				}
				loaded.Config.Rules[id] = rc
			}
			return loaded, err
		})
	})
	initializeServer(t, c, []string{"utf-16"}, "", nil)
	uri := "file:///C:/work/wave9.txt"
	p := editCodeActionDoc(t, c, uri, doc, "'1M'", "'2M'")
	if len(p.Diagnostics) != 2 || !hasCode(p.Diagnostics, "CAL014") || !hasCode(p.Diagnostics, "CAL051") {
		t.Fatalf("unexpected diagnostics: %+v", p.Diagnostics)
	}
	actions := requestCodeAction(t, c, 2, uri, Range{End: Position{Line: 18}}, nil)
	rename, ok := findQuickFixByCode(actions, "CAL014")
	if !ok || rename.Edit == nil || len(rename.Edit.Changes[uri]) != 3 || applyLSPEdits(t, doc, rename.Edit.Changes[uri], PositionEncodingUTF16) != strings.ReplaceAll(doc, "Text001", "Text001Err") {
		t.Fatalf("rename action: %+v", rename)
	}
	fixAll, ok := findActionByKind(actions, CodeActionKindSourceFixAllPreReviewCAL)
	if !ok || fixAll.Edit == nil || len(fixAll.Edit.Changes[uri]) != 1 || applyLSPEdits(t, doc, fixAll.Edit.Changes[uri], PositionEncodingUTF16) != strings.Replace(doc, "'1M'", "'<1M>'", 1) {
		t.Fatalf("fixAll: %+v", fixAll)
	}
	broken := strings.Replace(doc, "ERROR(Text001);", "CustL.DELETE( , );", 1)
	for i, src := range []string{broken, doc} {
		c.notify("textDocument/didChange", map[string]any{"textDocument": map[string]any{"uri": uri, "version": i + 2}, "contentChanges": []map[string]any{{"text": src}}})
		p = recvPublish(t, c)
		if p.Version == nil || *p.Version != i+2 || hasCode(p.Diagnostics, "SYNTAX") != (i == 0) || !hasCode(p.Diagnostics, "CAL051") {
			t.Fatalf("version %d: %+v", i+2, p)
		}
	}
	c.shutdown(3)
	c.notify("exit", nil)
	if code := c.waitExit(); code != 0 {
		t.Fatalf("server exit %d", code)
	}
}
