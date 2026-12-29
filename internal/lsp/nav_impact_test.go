package lsp

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"prereviewcal/internal/config"
)

const impactService = `OBJECT Codeunit 51000 Posting Service
{
  CODE
  {
    PROCEDURE PostEntry@1(Amount@1 : Integer);
    BEGIN
    END;

    PROCEDURE GetBalance@2();
    BEGIN
    END;

    BEGIN
    END.
  }
}
`

func impactCaller(id, service int, body string) string {
	return fmt.Sprintf(`OBJECT Codeunit %d Consumer
{
  CODE
  {
    PROCEDURE Check@1();
    VAR
      Svc@1 : Codeunit %d;
    BEGIN
      %s
    END;
    BEGIN
    END.
  }
}
`, id, service, body)
}

func impactRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	root := initNavSyncRepo(t)
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0644); err != nil {
			t.Fatal(err)
		}
	}
	runGitInDir(t, root, "add", ".")
	runGitInDir(t, root, "commit", "-qm", "original public interface and callers")
	runGitInDir(t, root, "checkout", "-qb", "TEST")
	return root
}

func TestNavCheckSelectsOnlyActualCallersOfChangedProcedure(t *testing.T) {
	const service = "c51000 - Posting Service.txt"
	const caller = "c51001 - Consumer.txt"
	root := impactRepo(t, map[string]string{
		service:                      impactService,
		caller:                       impactCaller(51001, 51000, "Svc.PostEntry(1);"),
		"c51002 - Consumer.txt":      impactCaller(51002, 51000, "Svc.GetBalance;"),
		"c51003 - Consumer.txt":      impactCaller(51003, 51000, "// Svc.PostEntry(1);"),
		"c51004 - Consumer.txt":      impactCaller(51004, 51000, "MESSAGE('Svc.PostEntry(1)');"),
		"c51005 - Consumer.txt":      impactCaller(51005, 51006, "Svc.PostEntry(1);"),
		"c51006 - Other Service.txt": strings.Replace(impactService, "51000 Posting", "51006 Other", 1),
		"c51007 - Consumer.txt":      impactCaller(51007, 51000, "Svc.PostEntry(2); Svc.PostEntry(3);"),
	})
	path := filepath.Join(root, service)
	write := func(text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0644); err != nil {
			t.Fatal(err)
		}
	}
	added := strings.Replace(impactService, "Integer);", "Integer;Force@2 : Boolean);", 1)
	write(added)
	runGitInDir(t, root, "commit", "-qam", "extend PostEntry")
	dev := impactRepo(t, map[string]string{service: impactService, caller: impactCaller(51001, 51000, "Svc.PostEntry(1);")})
	var srv *Server
	c := startServer(t, func(s *Server) {
		srv = s
		s.SetConfigLoader(onlyRulesConfigLoader(config.RuleCallSignature, config.RuleUnresolvedIdent))
	})
	initializeMultiRootServer(t, c, nil, dev, []string{dev, root})
	params := NavSyncStatusParams{WorkspaceURI: PathToFileURI(root), BaseRef: "main"}
	check := func(id, elements, dependents, errors int) []clientMessage {
		t.Helper()
		raw, side, rerr := navSyncCall(t, c, id, RequestNavSyncCheck, params)
		if rerr != nil {
			t.Fatal(rerr)
		}
		var got navCheckResult
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatal(err)
		}
		if got.Changed != 1 || got.Elements != elements || got.Dependents != dependents || got.Checked != 1+dependents || got.Diagnostics != errors || got.Errors != errors {
			t.Fatalf("request %d: unexpected result: %s", id, raw)
		}
		if len(navSyncPublishes(t, side, PathToFileURI(filepath.Join(dev, caller)))) != 0 {
			t.Fatal("crossed workspace boundary")
		}
		return side
	}
	uri := PathToFileURI(filepath.Join(root, caller))
	expect := func(side []clientMessage, code string) {
		t.Helper()
		pubs := navSyncPublishes(t, side, uri)
		if len(pubs) != 1 || pubs[0].Version != nil || len(pubs[0].Diagnostics) != 1 {
			t.Fatalf("expected one closed caller diagnostic: %+v", pubs)
		}
		d := pubs[0].Diagnostics[0]
		if d.Code != code || d.Range.Start.Line != 8 || !strings.Contains(d.Message, "PostEntry") {
			t.Fatalf("wrong call diagnostic: %+v", d)
		}
	}
	expect(check(2, 1, 2, 3), "CAL081")
	// No file watcher: a second check must use fresh source for the service.
	write(strings.Replace(impactService, "PostEntry", "PostItem", 1))
	expect(check(3, 2, 2, 3), "CAL080")
	write(strings.Replace(impactService, "    END;", "      MESSAGE('body only');\n    END;", 1))
	side := check(4, 0, 0, 0)
	if pubs := navSyncPublishes(t, side, uri); len(pubs) != 1 || len(pubs[0].Diagnostics) != 0 {
		t.Fatalf("stale caller not cleared: %+v", pubs)
	}
	// Only the unsaved service buffer has a signature change.
	srv.documents.Open(PathToFileURI(path), "cal", 1, added)
	expect(check(5, 1, 2, 3), "CAL081")
	if data, err := os.ReadFile(path); err != nil || !strings.Contains(string(data), "body only") {
		t.Fatal("overwrote the service")
	}
	if _, ok := srv.documents.Get(uri); ok {
		t.Fatal("opened the closed caller")
	}
	shutdownNavTestClient(t, c)
}

func TestNavCheckDependentFieldAndSubscriber(t *testing.T) {
	const table = `OBJECT Table 51100 Balance
{
  FIELDS
  {
    { 1   ;   ;Total               ;Decimal        }
    { 2   ;   ;Remaining           ;Decimal        }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`
	const relation = `OBJECT Table 51101 Related
{
  FIELDS
  {
    { 1   ;   ;Amount              ;Decimal        ;TableRelation=Balance.Total }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`
	pub := strings.Replace(impactService, "    PROCEDURE PostEntry", "    [Integration]\n    LOCAL PROCEDURE OnBeforePost", 1)
	const subscriber = `OBJECT Codeunit 51001 Consumer
{
  CODE
  {
    [EventSubscriber(Codeunit,51000,OnBeforePost)]
    LOCAL PROCEDURE HandlePost@1(Amount@1 : Integer);
    BEGIN
    END;
    BEGIN
    END.
  }
}
`
	root := impactRepo(t, map[string]string{
		"t51100 - Balance.txt":         table,
		"t51101 - Related.txt":         relation,
		"t51102 - Unaffected.txt":      strings.NewReplacer("51101 Related", "51102 Unaffected", "Balance.Total", "Balance.Remaining").Replace(relation),
		"c51000 - Posting Service.txt": pub,
		"c51001 - Consumer.txt":        subscriber,
	})
	for file, text := range map[string]string{
		"t51100 - Balance.txt":         strings.Replace(table, "Total", "SumValue", 1),
		"c51000 - Posting Service.txt": strings.Replace(pub, "Integer", "Date", 1),
	} {
		if err := os.WriteFile(filepath.Join(root, file), []byte(text), 0644); err != nil {
			t.Fatal(err)
		}
	}
	c := startServer(t, func(s *Server) {
		s.SetConfigLoader(onlyRulesConfigLoader(config.RuleMetadataRefs, config.RuleEventContract))
	})
	initNavTestClient(t, c, root, false)
	raw, side, rerr := navSyncCall(t, c, 2, RequestNavSyncCheck, NavSyncStatusParams{BaseRef: "main"})
	if rerr != nil {
		t.Fatal(rerr)
	}
	var result navCheckResult
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatal(err)
	}
	if result.Changed != 2 || result.Elements != 3 || result.Dependents != 2 || result.Checked != 4 || result.Errors != 2 || result.Diagnostics != 2 {
		t.Fatalf("unexpected result: %s, %+v", raw, side)
	}
	for _, want := range []struct {
		path, code string
		line       int
	}{
		{"t51101 - Related.txt", "CAL084", 4},
		{"c51001 - Consumer.txt", "CAL072", 5},
	} {
		pubs := navSyncPublishes(t, side, PathToFileURI(filepath.Join(root, want.path)))
		if len(pubs) != 1 || len(pubs[0].Diagnostics) != 1 {
			t.Fatalf("%s: %+v", want.path, pubs)
		}
		if _, ok := findDiagnosticOnLine(pubs[0].Diagnostics, want.code, want.line); !ok {
			t.Fatalf("%s: %+v", want.path, pubs)
		}
	}
	shutdownNavTestClient(t, c)
}

// A FieldClass change alone changes the field's interface: a closed caller that
// writes the field directly must be selected and report CAL062.
func TestNavCheckFieldClassChangeSelectsFlowFilterAssigner(t *testing.T) {
	balance := func(fieldClass string) string {
		return fmt.Sprintf(`OBJECT Table 51100 Balance
{
  FIELDS
  {
    { 1   ;   ;Total               ;Decimal        %s}
    { 2   ;   ;Remaining           ;Decimal        }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`, fieldClass)
	}
	const reader = `OBJECT Codeunit 51001 Reader
{
  CODE
  {
    PROCEDURE Assign@1();
    VAR
      Bal@1000 : Record 51100;
    BEGIN
      Bal.Total := 1;
    END;

    BEGIN
    END.
  }
}
`
	root := impactRepo(t, map[string]string{
		"t51100 - Balance.txt":   balance(""),
		"c51001 - Reader.txt":    reader,
		"c51002 - Unrelated.txt": strings.NewReplacer("51001 Reader", "51002 Unrelated", "Bal.Total", "Bal.Remaining").Replace(reader),
	})
	if err := os.WriteFile(filepath.Join(root, "t51100 - Balance.txt"), []byte(balance(";FieldClass=FlowFilter ")), 0644); err != nil {
		t.Fatal(err)
	}
	c := startServer(t, func(s *Server) {
		s.SetConfigLoader(onlyRulesConfigLoader(config.RuleFlowFilterAssign))
	})
	initNavTestClient(t, c, root, false)
	raw, side, rerr := navSyncCall(t, c, 2, RequestNavSyncCheck, NavSyncStatusParams{BaseRef: "main"})
	if rerr != nil {
		t.Fatal(rerr)
	}
	var result navCheckResult
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatal(err)
	}
	if result.Changed != 1 || result.Elements != 1 || result.Dependents != 1 || result.Checked != 2 || result.Diagnostics != 1 || result.Errors != 0 {
		t.Fatalf("unexpected result: %s", raw)
	}
	pubs := navSyncPublishes(t, side, PathToFileURI(filepath.Join(root, "c51001 - Reader.txt")))
	if len(pubs) != 1 || len(pubs[0].Diagnostics) != 1 {
		t.Fatalf("reader publications: %+v", pubs)
	}
	if _, ok := findDiagnosticOnLine(pubs[0].Diagnostics, "CAL062", 8); !ok {
		t.Fatalf("missing CAL062 on the assignment: %+v", pubs)
	}
	if pubs := navSyncPublishes(t, side, PathToFileURI(filepath.Join(root, "c51002 - Unrelated.txt"))); len(pubs) != 0 {
		t.Fatalf("unrelated caller published: %+v", pubs)
	}
	shutdownNavTestClient(t, c)
}
