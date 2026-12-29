package lsp

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/i18n"
)

const navCheckSample = `OBJECT Codeunit 50990 Merge Probe
{
  CODE
  {
    VAR
      FirstCount@1008 : Integer;
      OtherCount@1008 : Integer;

    PROCEDURE ImportBatch@8();
    BEGIN
      FirstCount := MissingCount;
    END;

    PROCEDURE ApplyLimit@8();
    BEGIN
    END;

    PROCEDURE ApplyLimit@9();
    BEGIN
    END;

    BEGIN
    END.
  }
}
`

func navCheckRepo(t *testing.T, text string) (string, string) {
	t.Helper()
	root := initNavSyncRepo(t)
	path := filepath.Join(root, "c50990 - Merge Probe.txt")
	runGitInDir(t, root, "checkout", "-q", "feature")
	if err := os.WriteFile(path, []byte(text), 0644); err != nil {
		t.Fatal(err)
	}
	runGitInDir(t, root, "add", "--", filepath.Base(path))
	runGitInDir(t, root, "commit", "-qm", "add probe")
	return root, path
}

func TestNavCheckClosedFilesMultiRootAndBaseChange(t *testing.T) {
	dev, devPath := navCheckRepo(t, navCheckSample)
	root, path := navCheckRepo(t, navCheckSample)
	uri := PathToFileURI(path)
	var srv *Server
	c := startServer(t, func(s *Server) {
		srv = s
		s.SetConfigLoader(onlyRulesConfigLoader(config.RuleDeclIntegrity, config.RuleUnresolvedIdent))
	})
	initializeMultiRootServer(t, c, nil, dev, []string{dev, root})
	params := NavSyncStatusParams{WorkspaceURI: PathToFileURI(root), BaseRef: "main"}
	for id := 2; id <= 3; id++ {
		raw, side, rerr := navSyncCall(t, c, id, RequestNavSyncCheck, params)
		if rerr != nil {
			t.Fatal(rerr)
		}
		requireNavSyncResult(t, raw, navCheckResult{Changed: 1, Elements: 2, Checked: 1, Diagnostics: 4, Errors: 4, Message: "Изменено объектов: 1. Изменено элементов: 2. Зависимых объектов: 0. Проверено объектов: 1. Сообщений: 4. Ошибок: 4."})
		pubs := navSyncPublishes(t, side, uri)
		if len(pubs) != 1 || pubs[0].Version != nil || len(pubs[0].Diagnostics) != 4 || len(navSyncPublishes(t, side, PathToFileURI(devPath))) != 0 {
			t.Fatalf("unexpected publications: %+v", pubs)
		}
		for line, want := range map[int]string{6: "@1008", 10: "MissingCount", 13: "@8", 17: "ApplyLimit"} {
			code := "CAL083"
			if line == 10 {
				code = "CAL080"
			}
			d, ok := findDiagnosticOnLine(pubs[0].Diagnostics, code, line)
			if !ok || d.Source != "prereviewcal" || !strings.Contains(d.Message, want) {
				t.Fatalf("missing %s %s at %d: %+v", code, want, line, pubs)
			}
		}
	}
	if _, ok := srv.documents.Get(uri); ok {
		t.Fatal("check opened a disk document")
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != navCheckSample {
		t.Fatalf("file changed: %q, %v", got, err)
	}
	params.BaseRef = "missing"
	_, side, rerr := navSyncCall(t, c, 4, RequestNavSyncCheck, params)
	requireNavSyncError(t, rerr, CodeInternalError, i18n.NavSyncCodeBaseRef)
	if len(side) != 0 {
		t.Fatalf("failed check published: %+v", side)
	}
	params.BaseRef = "feature"
	raw, side, rerr := navSyncCall(t, c, 5, RequestNavSyncCheck, params)
	if rerr != nil {
		t.Fatal(rerr)
	}
	requireNavSyncResult(t, raw, navCheckResult{Message: "Нет изменённых объектов для проверки."})
	pubs := navSyncPublishes(t, side, uri)
	if len(pubs) != 1 || pubs[0].Diagnostics == nil || len(pubs[0].Diagnostics) != 0 {
		t.Fatalf("missing cleanup: %+v", pubs)
	}
	shutdownNavTestClient(t, c)
}

// TestNavCheckUnparseableObjectFileDoesNotAbortBatch runs a branch that adds an
// object with errors together with a file matching the naming template that is
// not an object yet. The check must complete and publish only the object's findings.
func TestNavCheckUnparseableObjectFileDoesNotAbortBatch(t *testing.T) {
	const probe = "c50990 - Merge Probe.txt"
	for _, tc := range []struct{ name, file, text string }{
		{"empty new file", "c50999 - Empty.txt", ""},
		{"comment only", "c50998 - Notes.txt", "// Placeholder for the next object\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := initNavSyncRepo(t)
			runGitInDir(t, root, "checkout", "-q", "feature")
			for name, text := range map[string]string{probe: navCheckSample, tc.file: tc.text} {
				if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0644); err != nil {
					t.Fatal(err)
				}
			}
			runGitInDir(t, root, "add", ".")
			runGitInDir(t, root, "commit", "-qm", "add probe and unparseable file")
			c := startServer(t, func(s *Server) {
				s.SetConfigLoader(onlyRulesConfigLoader(config.RuleDeclIntegrity, config.RuleUnresolvedIdent))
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
			if result.Changed != 2 || result.Elements != 2 || result.Checked != 2 || result.Diagnostics != 4 || result.Errors != 4 {
				t.Fatalf("unexpected result: %s", raw)
			}
			pubs := navSyncPublishes(t, side, PathToFileURI(filepath.Join(root, probe)))
			if len(pubs) != 1 || len(pubs[0].Diagnostics) != 4 {
				t.Fatalf("probe publications: %+v", pubs)
			}
			if d, ok := findDiagnosticOnLine(pubs[0].Diagnostics, "CAL080", 10); !ok || !strings.Contains(d.Message, "MissingCount") {
				t.Fatalf("missing CAL080 for MissingCount: %+v", pubs[0].Diagnostics)
			}
			if pubs := navSyncPublishes(t, side, PathToFileURI(filepath.Join(root, tc.file))); len(pubs) != 0 {
				t.Fatalf("unparseable file published: %+v", pubs)
			}
			shutdownNavTestClient(t, c)
		})
	}
}

func findDiagnosticOnLine(diags []LSPDiagnostic, code string, line int) (LSPDiagnostic, bool) {
	for _, d := range diags {
		if d.Code == code && d.Range.Start.Line == line {
			return d, true
		}
	}
	return LSPDiagnostic{}, false
}

func TestNavCheckUnsavedBufferPreservesCompilerDiagnostics(t *testing.T) {
	root, path := navCheckRepo(t, navCheckSample)
	uri := PathToFileURI(path)
	var srv *Server
	c := startServer(t, func(s *Server) {
		srv = s
		s.SetConfigLoader(onlyRulesConfigLoader(config.RuleUnresolvedIdent))
	})
	initNavTestClient(t, c, root, false)
	srv.documents.Open(uri, "cal", 1, navCheckSample)
	if _, err := srv.documents.Change(uri, 2, []TextDocumentContentChangeEvent{{Text: strings.ReplaceAll(navCheckSample, "MissingCount", "OtherCount")}}, PositionEncodingUTF16); err != nil {
		t.Fatal(err)
	}
	srv.finsql.PublishDiagnostics(uri, []LSPDiagnostic{{Source: finsqlSource, Message: "compiler error"}})
	recvPublish(t, c)
	raw, side, rerr := navSyncCall(t, c, 2, RequestNavSyncCheck, NavSyncStatusParams{AutoBase: true})
	if rerr != nil {
		t.Fatal(rerr)
	}
	requireNavSyncResult(t, raw, navCheckResult{Changed: 1, Elements: 2, Checked: 1, Message: "Изменено объектов: 1. Изменено элементов: 2. Зависимых объектов: 0. Проверено объектов: 1. Сообщений: 0. Ошибок: 0."})
	pubs := navSyncPublishes(t, side, uri)
	if len(pubs) != 1 || pubs[0].Version == nil || *pubs[0].Version != 2 || len(pubs[0].Diagnostics) != 1 || pubs[0].Diagnostics[0].Source != finsqlSource {
		t.Fatalf("unexpected published diagnostics: %+v", pubs)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != navCheckSample {
		t.Fatal("unsaved buffer written to disk")
	}
	shutdownNavTestClient(t, c)
}

func TestNavCheckRejectsStaleAndCancelledBatches(t *testing.T) {
	var buf bytes.Buffer
	s := NewServer(&buf, nil)
	uri := "file:///work/probe.txt"
	run := &navCheckState{closed: map[string]bool{uri: true}}
	s.navChecks["root"] = run
	files := []navCheckFile{{uri: uri}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, tc := range []struct {
		ctx   context.Context
		batch *navCheckState
	}{{ctx, run}, {context.Background(), &navCheckState{}}} {
		if _, err := s.publishNavCheck(tc.ctx, "root", tc.batch, "enu", files, nil, navCheckResult{}); err == nil {
			t.Fatal("expected cancelled check")
		}
	}
	s.documents.Open(uri, "cal", 1, navCheckSample)
	if _, err := s.publishNavCheck(context.Background(), "root", run, "enu", files, nil, navCheckResult{}); err == nil || !strings.Contains(err.Error(), "workspace changed") {
		t.Fatalf("stale result: %v", err)
	}
	if buf.Len() != 0 || !run.closed[uri] {
		t.Fatalf("stale publish: %q", buf.String())
	}
}

func TestNavCheckWatchedFileClearsOnlyClosedFindings(t *testing.T) {
	var buf bytes.Buffer
	s := NewServer(&buf, nil)
	uri := "file:///work/closed.txt"
	open := "file:///work/open.txt"
	s.documents.Open(open, "cal", 1, navCheckSample)
	s.navChecks["root"] = &navCheckState{closed: map[string]bool{uri: true, open: true}}
	s.forgetNavChecks(nil, []FileEvent{{URI: uri, Type: FileChangeTypeDeleted}})
	s.forgetNavChecks(map[string]bool{"root": true}, nil)
	r := NewMessageReader(&buf)
	body, err := r.ReadMessage()
	if err != nil {
		t.Fatal(err)
	}
	var msg clientMessage
	if err := json.Unmarshal(body, &msg); err != nil {
		t.Fatal(err)
	}
	pubs := navSyncPublishes(t, []clientMessage{msg}, uri)
	if len(pubs) != 1 || len(pubs[0].Diagnostics) != 0 || len(s.navChecks) != 0 {
		t.Fatalf("cleanup: %+v", pubs)
	}
	if _, err := r.ReadMessage(); err == nil {
		t.Fatal("unexpected cleanup of open document")
	}
}

func TestNavCheckClosedCallerUsesWorkspaceAndClearsFixedFile(t *testing.T) {
	const service = `OBJECT Codeunit 50992 Merge Service
{
  CODE
  {
    PROCEDURE PostEntry@1(EntryNo@1000 : Integer;ForcePost@1001 : Boolean);
    BEGIN
    END;

    BEGIN
    END.
  }
}
`
	const caller = `OBJECT Codeunit 50990 Merge Probe
{
  CODE
  {
    PROCEDURE ImportBatch@8();
    VAR
      Service@1000 : Codeunit 50992;
      Amount@1001 : Integer;
    BEGIN
      Service.PostEntry(Amount);
      Amount := TRUE;
    END;
    BEGIN
    END.
  }
}
`
	root, path := navCheckRepo(t, caller)
	if err := os.WriteFile(filepath.Join(root, "c50992 - Merge Service.txt"), []byte(service), 0o644); err != nil {
		t.Fatal(err)
	}
	loader := onlyRulesConfigLoader(config.RuleCallSignature, config.RuleTypeMismatch)
	loaded, err := loader(root, path)
	if err != nil {
		t.Fatal(err)
	}
	cfg := loaded.Config
	cfg.Language = config.LanguageENU
	rc := cfg.Rules[config.RuleTypeMismatch]
	rc.Severity = config.RuleSeverityWarning
	cfg.Rules[config.RuleTypeMismatch] = rc
	c := startServer(t, func(s *Server) { s.SetConfigLoader(lspConfigLoaderFor(cfg)) })
	initNavTestClient(t, c, root, false)
	raw, side, rerr := navSyncCall(t, c, 2, RequestNavSyncCheck, NavSyncStatusParams{BaseRef: "main"})
	if rerr != nil {
		t.Fatal(rerr)
	}
	requireNavSyncResult(t, raw, navCheckResult{Changed: 2, Elements: 2, Checked: 2, Diagnostics: 2, Errors: 1, Message: "Changed objects: 2. Changed members: 2. Dependents: 0. Objects checked: 2. Diagnostics: 2. Errors: 1."})
	pubs := navSyncPublishes(t, side, PathToFileURI(path))
	if len(pubs) != 1 || len(pubs[0].Diagnostics) != 2 {
		t.Fatalf("unexpected publications: %+v", pubs)
	}
	a, ok := findDiagnosticOnLine(pubs[0].Diagnostics, "CAL081", 9)
	if !ok || a.Severity != DiagnosticSeverityError || !strings.Contains(a.Message, "PostEntry") {
		t.Fatalf("missing call error: %+v", pubs)
	}
	b, ok := findDiagnosticOnLine(pubs[0].Diagnostics, "CAL082", 10)
	if !ok || b.Severity != DiagnosticSeverityWarning || !strings.Contains(b.Message, "Boolean") {
		t.Fatalf("missing type warning: %+v", pubs)
	}

	fixed := strings.NewReplacer("PostEntry(Amount)", "PostEntry(Amount,TRUE)", "Amount := TRUE", "Amount := 1").Replace(caller)
	if err := os.WriteFile(path, []byte(fixed), 0o644); err != nil {
		t.Fatal(err)
	}
	raw, side, rerr = navSyncCall(t, c, 3, RequestNavSyncCheck, NavSyncStatusParams{BaseRef: "main"})
	if rerr != nil {
		t.Fatal(rerr)
	}
	requireNavSyncResult(t, raw, navCheckResult{Changed: 2, Elements: 2, Checked: 2, Message: "Changed objects: 2. Changed members: 2. Dependents: 0. Objects checked: 2. Diagnostics: 0. Errors: 0."})
	pubs = navSyncPublishes(t, side, PathToFileURI(path))
	if len(pubs) != 1 || len(pubs[0].Diagnostics) != 0 {
		t.Fatalf("fixed file retained diagnostics: %+v", pubs)
	}
	shutdownNavTestClient(t, c)
}
