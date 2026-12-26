package lsp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"prereviewcal/internal/config"
	"prereviewcal/internal/rules"
	"prereviewcal/internal/workspace"
)

func incScaleWriteln(sb *strings.Builder, line string) {
	sb.WriteString(line)
	sb.WriteString("\r\n")
}

func incBuildLargeCodeunit(numProcs int, mutated map[int]bool) []byte {
	var sb strings.Builder
	incScaleWriteln(&sb, "OBJECT Codeunit 50991 Scale Bench Codeunit")
	incScaleWriteln(&sb, "{")
	incScaleWriteln(&sb, "  OBJECT-PROPERTIES")
	incScaleWriteln(&sb, "  {")
	incScaleWriteln(&sb, "    Date=21.11.26;")
	incScaleWriteln(&sb, "    Time=12:00:00;")
	incScaleWriteln(&sb, "    Modified=Yes;")
	incScaleWriteln(&sb, "    Version List=SCALE;")
	incScaleWriteln(&sb, "  }")
	incScaleWriteln(&sb, "  PROPERTIES")
	incScaleWriteln(&sb, "  {")
	incScaleWriteln(&sb, "    OnRun=VAR")
	incScaleWriteln(&sb, "            UnusedRunVar@1000 : Integer;")
	incScaleWriteln(&sb, "            RunDate@1001 : Date;")
	incScaleWriteln(&sb, "          BEGIN")
	incScaleWriteln(&sb, "            rundate:=today;")
	incScaleWriteln(&sb, "            Process1('ITEM-01',rundate,false);")
	incScaleWriteln(&sb, "          END;")
	incScaleWriteln(&sb, "  }")
	incScaleWriteln(&sb, "  CODE")
	incScaleWriteln(&sb, "  {")
	incScaleWriteln(&sb, "    VAR")
	incScaleWriteln(&sb, "      UsedGlobal@1001 : Integer;")
	incScaleWriteln(&sb, "")
	for proc := 1; proc <= numProcs; proc++ {
		assign := "usedglobal:=1;;"
		if mutated[proc] {
			assign = fmt.Sprintf("usedglobal:=%d;;", proc)
		}
		incScaleWriteln(&sb, fmt.Sprintf("    procedure Process%d@%d(ItemNo%d@1000 : Code[20];PostingDate%d@1001 : Date;UnusedParam%d@1002 : Boolean) Result : Decimal;", proc, proc, proc, proc, proc))
		incScaleWriteln(&sb, "    var")
		incScaleWriteln(&sb, fmt.Sprintf("      ItemLedgEntry%d@1003 : Record 32;", proc))
		incScaleWriteln(&sb, fmt.Sprintf("      UnusedLocal%d@1004 : Integer;", proc))
		incScaleWriteln(&sb, fmt.Sprintf("      ConfirmMsg%d@1005 : TextConst 'ENU=Proceed with %%1 for item %d?;RUS=Продолжить ли операцию %%1 для позиции %d?';", proc, proc, proc))
		incScaleWriteln(&sb, fmt.Sprintf("      TotalQty%d@1006 : Decimal;", proc))
		incScaleWriteln(&sb, "    begin")
		incScaleWriteln(&sb, "      "+assign)
		incScaleWriteln(&sb, "")
		incScaleWriteln(&sb, "")
		incScaleWriteln(&sb, fmt.Sprintf("      if (itemno%d='') then", proc))
		incScaleWriteln(&sb, "        exit();")
		incScaleWriteln(&sb, "")
		incScaleWriteln(&sb, fmt.Sprintf("      with itemledgentry%d do begin", proc))
		incScaleWriteln(&sb, fmt.Sprintf("        setrange(\"Item No.\",itemno%d);", proc))
		incScaleWriteln(&sb, fmt.Sprintf("        setrange(\"Posting Date\",postingdate%d);", proc))
		incScaleWriteln(&sb, "        if findset then")
		incScaleWriteln(&sb, "        begin")
		incScaleWriteln(&sb, "            repeat")
		incScaleWriteln(&sb, fmt.Sprintf("              totalqty%d:=totalqty%d+Quantity;", proc, proc))
		incScaleWriteln(&sb, "            until next=0;")
		incScaleWriteln(&sb, "        end;")
		incScaleWriteln(&sb, "      end;")
		incScaleWriteln(&sb, "")
		incScaleWriteln(&sb, fmt.Sprintf("      if ((totalqty%d>0) and", proc))
		incScaleWriteln(&sb, "         (usedglobal>0)) then begin")
		incScaleWriteln(&sb, fmt.Sprintf("        if confirm(confirmmsg%d,false,companyname) then", proc))
		incScaleWriteln(&sb, fmt.Sprintf("          result:=(totalqty%d);", proc))
		incScaleWriteln(&sb, "      end;")
		incScaleWriteln(&sb, "    end;")
		incScaleWriteln(&sb, "")
	}
	incScaleWriteln(&sb, "    BEGIN")
	incScaleWriteln(&sb, "    {")
	incScaleWriteln(&sb, "      Documentation must never be modified by rules:")
	incScaleWriteln(&sb, "      if a=b then begin end;")
	incScaleWriteln(&sb, "    }")
	incScaleWriteln(&sb, "    END.")
	incScaleWriteln(&sb, "  }")
	incScaleWriteln(&sb, "}")
	return []byte(sb.String())
}

func incMutateProcess200(text string, oldDigit, newDigit byte) string {
	procIdx := strings.Index(text, "procedure Process200@")
	if procIdx < 0 {
		panic("Process200 not found")
	}
	assignIdx := strings.Index(text[procIdx:], "usedglobal:="+string(oldDigit)+";;")
	if assignIdx < 0 {
		panic("Process200 assignment not found")
	}
	pos := procIdx + assignIdx + len("usedglobal:=")
	return text[:pos] + string(newDigit) + text[pos+1:]
}

func incTestServer(b *testing.B) *Server {
	b.Helper()
	s := NewServer(io.Discard, slog.New(slog.NewTextHandler(io.Discard, nil)))
	s.SetDebounce(0)
	s.SetConfigLoader(func(_, _ string) (LoadedConfig, error) {
		return LoadedConfig{Config: config.Default(), LSP: config.DefaultLSP()}, nil
	})
	s.state = stateActive
	s.encoding = PositionEncodingUTF16
	return s
}

func incNotify(tb testing.TB, s *Server, method string, params any) {
	tb.Helper()
	raw, err := json.Marshal(params)
	if err != nil {
		tb.Fatal(err)
	}
	s.handleNotification(context.Background(), incomingMessage{Method: method, Params: raw})
}

func incLSPStart(t *testing.T) (*testClient, *Server, string, string) {
	t.Helper()
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, ".prereviewcal.json"), `{}`)
	var srv *Server
	c := startServer(t, func(s *Server) {
		srv = s
		s.SetDebounce(0)
	})
	initializeServer(t, c, []string{"utf-16"}, root, nil)
	uri := PathToFileURI(filepath.Join(root, "c50991 - Scale Bench Codeunit.txt"))
	return c, srv, root, uri
}

func incLSPDidOpen(t *testing.T, c *testClient, uri, text string) PublishDiagnosticsParams {
	t.Helper()
	c.notify("textDocument/didOpen", map[string]any{
		"textDocument": map[string]any{
			"uri": uri, "languageId": "cal", "version": 1, "text": text,
		},
	})
	return recvPublish(t, c)
}

func incLSPDidChange(t *testing.T, c *testClient, uri string, version int, text string) PublishDiagnosticsParams {
	t.Helper()
	c.notify("textDocument/didChange", map[string]any{
		"textDocument":   map[string]any{"uri": uri, "version": version},
		"contentChanges": []map[string]any{{"text": text}},
	})
	p := recvPublish(t, c)
	if p.Version == nil || *p.Version != version {
		t.Fatalf("publish version = %v, want %d", p.Version, version)
	}
	return p
}

func incLSPColdAnalysis(t *testing.T, root, uri, text string, enc PositionEncoding, cfg *config.Config) documentAnalysis {
	t.Helper()
	if cfg == nil {
		cfg = config.Default()
	}
	s := NewServer(io.Discard, slog.New(slog.NewTextHandler(io.Discard, nil)))
	s.SetConfigLoader(func(_, _ string) (LoadedConfig, error) {
		return LoadedConfig{Config: cfg, LSP: config.DefaultLSP()}, nil
	})
	if root != "" {
		s.SetWorkspaceRoot(root)
	}
	docPath, _ := FileURIToPath(uri)
	snap := DocumentSnapshot{URI: uri, Path: docPath, LanguageID: "cal", Version: 1, Text: text}
	loaded, err := s.ResolveConfig(docPath)
	if err != nil {
		t.Fatal(err)
	}
	return s.analyzeSnapshot(snap, loaded, enc)
}

func incRequireLSPParity(t *testing.T, label string, srv *Server, root, uri, text string, enc PositionEncoding, published PublishDiagnosticsParams) {
	t.Helper()
	incRequireLSPParityCfg(t, label, srv, root, uri, text, enc, published, nil)
}

func incRequireLSPParityCfg(t *testing.T, label string, srv *Server, root, uri, text string, enc PositionEncoding, published PublishDiagnosticsParams, cfg *config.Config) {
	t.Helper()
	cold := incLSPColdAnalysis(t, root, uri, text, enc, cfg)
	if !reflect.DeepEqual(published.Diagnostics, cold.lsp) {
		t.Fatalf("%s: published LSP diagnostics differ from cold analysis (got %d want %d)", label, len(published.Diagnostics), len(cold.lsp))
	}
	snap, ok := srv.DocumentSnapshot(uri)
	if !ok {
		t.Fatalf("%s: document snapshot missing", label)
	}
	raw, _, _, ok := srv.cachedAnalysisFor(snap)
	if !ok {
		t.Fatalf("%s: server analysis cache missing", label)
	}
	if !reflect.DeepEqual(raw, cold.raw) {
		t.Fatalf("%s: raw diagnostics/Fixes differ from cold ModeAnalyze (got %d want %d)", label, len(raw), len(cold.raw))
	}
}

func TestLSPIncrementalCacheDidChangeParityAndCacheHit(t *testing.T) {
	c, srv, root, uri := incLSPStart(t)
	base := string(incBuildLargeCodeunit(30, nil))
	p := incLSPDidOpen(t, c, uri, base)
	incRequireLSPParity(t, "didOpen", srv, root, uri, base, PositionEncodingUTF16, p)

	// Same line count edit to Process15.
	edited := mutateTextProc(base, "Process15", "usedglobal:=1;;", "usedglobal:=3;;")
	p = incLSPDidChange(t, c, uri, 2, edited)
	incRequireLSPParity(t, "same-line edit", srv, root, uri, edited, PositionEncodingUTF16, p)

	entry := incCacheFor(srv, CanonicalURI(uri))
	entry.mu.Lock()
	st := entry.rules.Stats()
	info := entry.rules.LastFastPathInfo()
	entry.mu.Unlock()
	if st.FullAnalyses != 1 || st.FastPathHits != 1 || !info.Used ||
		info.ChangedUnits != 1 || !info.SingleChangedProcedure {
		t.Fatalf("expected one cold analysis and one single-procedure fast path: stats=%+v info=%+v", st, info)
	}

	// Add multiple lines inside Process8: downstream diagnostics/Fixes shift.
	shifted := mutateTextProc(edited, "Process8", "      usedglobal:=1;;\r\n",
		"      usedglobal:=1;;\r\n      // added one\r\n      // added two\r\n")
	p = incLSPDidChange(t, c, uri, 3, shifted)
	incRequireLSPParity(t, "line add edit", srv, root, uri, shifted, PositionEncodingUTF16, p)

	// Delete those lines again.
	deleted := mutateTextProc(shifted, "Process8", "\r\n      // added one\r\n      // added two\r\n", "\r\n")
	p = incLSPDidChange(t, c, uri, 4, deleted)
	incRequireLSPParity(t, "line delete edit", srv, root, uri, deleted, PositionEncodingUTF16, p)

	entry.mu.Lock()
	st = entry.rules.Stats()
	entry.mu.Unlock()
	if st.FullAnalyses != 1 || st.FastPathHits != 3 {
		t.Fatalf("expected three fast path hits and one cold analysis: %+v", st)
	}

	c.shutdown(100)
	c.notify("exit", nil)
	if code := c.waitExit(); code != 0 {
		t.Fatalf("exit code %d", code)
	}
}

func mutateTextProc(text, procName, old, new string) string {
	idx := strings.Index(text, "procedure "+procName+"@")
	if idx < 0 {
		panic("procedure not found: " + procName)
	}
	rel := strings.Index(text[idx:], old)
	if rel < 0 {
		panic("fragment not found: " + procName)
	}
	start := idx + rel
	return text[:start] + new + text[start+len(old):]
}

func TestLSPIncrementalCacheSyntaxErrorsAndRecovery(t *testing.T) {
	c, srv, root, uri := incLSPStart(t)
	base := string(incBuildLargeCodeunit(8, nil))
	p := incLSPDidOpen(t, c, uri, base)
	incRequireLSPParity(t, "open", srv, root, uri, base, PositionEncodingUTF16, p)
	if hasCode(p.Diagnostics, "SYNTAX") {
		t.Fatal("valid document must not contain SYNTAX")
	}

	// Break one procedure body with an unclosed BEGIN (missing END).
	brokenBegin := base
	// Remove the procedure's closing END; by replacing its `    end;` with `    // no end`.
	procIdx := strings.Index(brokenBegin, "procedure Process4@")
	if procIdx < 0 {
		t.Fatal("Process4 not found")
	}
	endRel := strings.Index(brokenBegin[procIdx:], "    end;\r\n")
	if endRel < 0 {
		t.Fatal("Process4 END not found")
	}
	brokenBegin = brokenBegin[:procIdx+endRel] + "    // missing end\r\n" + brokenBegin[procIdx+endRel+len("    end;\r\n"):]
	p = incLSPDidChange(t, c, uri, 2, brokenBegin)
	if !hasCode(p.Diagnostics, "SYNTAX") {
		t.Fatalf("unclosed BEGIN must publish SYNTAX immediately: %+v", p.Diagnostics)
	}
	incRequireLSPParity(t, "unclosed BEGIN", srv, root, uri, brokenBegin, PositionEncodingUTF16, p)

	// Fix it: SYNTAX must disappear and parity restored.
	p = incLSPDidChange(t, c, uri, 3, base)
	if hasCode(p.Diagnostics, "SYNTAX") {
		t.Fatalf("SYNTAX must clear after fix: %+v", p.Diagnostics)
	}
	incRequireLSPParity(t, "recovered", srv, root, uri, base, PositionEncodingUTF16, p)

	// Break a statement inside an otherwise structurally intact body: the
	// incremental small-procedure syntax check must reject it and fall back to
	// the full parser so SYNTAX is still published with exact coordinates.
	brokenStmt := mutateTextProc(base, "Process2", "usedglobal:=1;;", "usedglobal:=;")
	p = incLSPDidChange(t, c, uri, 4, brokenStmt)
	if !hasCode(p.Diagnostics, "SYNTAX") {
		t.Fatalf("broken expression must publish SYNTAX immediately: %+v", p.Diagnostics)
	}
	incRequireLSPParity(t, "broken statement", srv, root, uri, brokenStmt, PositionEncodingUTF16, p)

	p = incLSPDidChange(t, c, uri, 5, base)
	if hasCode(p.Diagnostics, "SYNTAX") {
		t.Fatalf("SYNTAX must clear after second fix: %+v", p.Diagnostics)
	}

	// A clean single-procedure body edit after recovery uses the incremental
	// syntax fast path and still matches cold analysis byte-for-byte.
	clean := mutateTextProc(base, "Process6", "usedglobal:=1;;", "usedglobal:=5;;")
	p = incLSPDidChange(t, c, uri, 6, clean)
	incRequireLSPParity(t, "clean after recovery", srv, root, uri, clean, PositionEncodingUTF16, p)
	if hasCode(p.Diagnostics, "SYNTAX") {
		t.Fatalf("clean edit must not produce SYNTAX: %+v", p.Diagnostics)
	}
	entry := incCacheFor(srv, CanonicalURI(uri))
	entry.mu.Lock()
	syntaxClean := entry.hasPrev && !entry.hadSyntaxDiags
	entry.mu.Unlock()
	if !syntaxClean {
		t.Fatal("expected incremental syntax state to remain clean")
	}

	// Broken FIELDS line in a Table object: structural edit falls back to full
	// parse and publishes SYNTAX; fixing it clears the diagnostic.
	tableDoc := `OBJECT Table 50992 Broken Fields
{
  FIELDS
  {
    { 1   ;   ;Code No             ;Code10         }
    { 2   ;   ;Name                ;Text30         }
  }
  CODE
  {
    PROCEDURE Foo@1();
    BEGIN
      MESSAGE('x');
    END;
  }
}
`
	tableURI := PathToFileURI(filepath.Join(root, "t50992 - Broken Fields.txt"))
	tp := incLSPDidOpen(t, c, tableURI, tableDoc)
	incRequireLSPParity(t, "table open", srv, root, tableURI, tableDoc, PositionEncodingUTF16, tp)
	brokenTable := strings.Replace(tableDoc, "{ 2   ;   ;Name                ;Text30         }",
		"{ 2   ;   ;Name                Text30         }", 1)
	tp = incLSPDidChange(t, c, tableURI, 2, brokenTable)
	if !hasCode(tp.Diagnostics, "SYNTAX") {
		t.Fatalf("broken FIELDS row must publish SYNTAX: %+v", tp.Diagnostics)
	}
	incRequireLSPParity(t, "table broken", srv, root, tableURI, brokenTable, PositionEncodingUTF16, tp)
	tp = incLSPDidChange(t, c, tableURI, 3, tableDoc)
	if hasCode(tp.Diagnostics, "SYNTAX") {
		t.Fatalf("table SYNTAX must clear after fix: %+v", tp.Diagnostics)
	}
	incRequireLSPParity(t, "table fixed", srv, root, tableURI, tableDoc, PositionEncodingUTF16, tp)

	c.shutdown(100)
	c.notify("exit", nil)
	if code := c.waitExit(); code != 0 {
		t.Fatalf("exit code %d", code)
	}
}

func TestLSPIncrementalCacheBOMCRLFAndLF(t *testing.T) {
	crlf := string(incBuildLargeCodeunit(12, nil))
	cases := []struct {
		name string
		text string
		old  string
		new  string
	}{
		{"crlf", crlf, "usedglobal:=1;;", "usedglobal:=4;;\r\n      // extra"},
		{"bom+crlf", "\xef\xbb\xbf" + crlf, "usedglobal:=1;;", "usedglobal:=4;;\r\n      // extra"},
		{"lf", strings.ReplaceAll(crlf, "\r\n", "\n"), "usedglobal:=1;;", "usedglobal:=4;;\n      // extra"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, srv, root, uri := incLSPStart(t)
			p := incLSPDidOpen(t, c, uri, tc.text)
			incRequireLSPParity(t, tc.name+" open", srv, root, uri, tc.text, PositionEncodingUTF16, p)
			edited := mutateTextProc(tc.text, "Process6", tc.old, tc.new)
			p = incLSPDidChange(t, c, uri, 2, edited)
			incRequireLSPParity(t, tc.name+" edit", srv, root, uri, edited, PositionEncodingUTF16, p)
			entry := incCacheFor(srv, CanonicalURI(uri))
			entry.mu.Lock()
			hits := entry.rules.Stats().FastPathHits
			entry.mu.Unlock()
			if hits != 1 {
				t.Fatalf("%s: expected fast path hit, got %d", tc.name, hits)
			}
			c.shutdown(100)
			c.notify("exit", nil)
			if code := c.waitExit(); code != 0 {
				t.Fatalf("exit code %d", code)
			}
		})
	}
}

func TestLSPIncrementalCacheGlobalVarTriggerConfigAndClose(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, ".prereviewcal.json"), `{}`)
	activeCfg := config.Default()
	var srv *Server
	c := startServer(t, func(s *Server) {
		srv = s
		s.SetDebounce(0)
		s.SetConfigLoader(func(_, _ string) (LoadedConfig, error) {
			return LoadedConfig{Config: activeCfg, LSP: config.DefaultLSP()}, nil
		})
	})
	initializeServer(t, c, []string{"utf-16"}, root, nil)
	uri := PathToFileURI(filepath.Join(root, "c50991 - Scale Bench Codeunit.txt"))
	base := string(incBuildLargeCodeunit(10, nil))
	p := incLSPDidOpen(t, c, uri, base)
	incRequireLSPParityCfg(t, "open", srv, root, uri, base, PositionEncodingUTF16, p, activeCfg)

	// Embedded OnRun trigger edit.
	trigEdited := strings.Replace(base,
		"            rundate:=today;\r\n",
		"            rundate:=today;\r\n            unusedrunvar:=0;\r\n", 1)
	p = incLSPDidChange(t, c, uri, 2, trigEdited)
	incRequireLSPParityCfg(t, "OnRun trigger", srv, root, uri, trigEdited, PositionEncodingUTF16, p, activeCfg)

	// Global VAR edit forces a full recompute and matches cold analysis.
	withGlobal := strings.Replace(trigEdited,
		"      UsedGlobal@1001 : Integer;\r\n",
		"      UsedGlobal@1001 : Integer;\r\n      ExtraGlobal@1002 : Integer;\r\n", 1)
	p = incLSPDidChange(t, c, uri, 3, withGlobal)
	incRequireLSPParityCfg(t, "global VAR edit", srv, root, uri, withGlobal, PositionEncodingUTF16, p, activeCfg)

	// Config change through the loader invalidates the cache and matches cold
	// analysis under the new effective config.
	disabled := config.Default()
	disabled.SetRuleEnabled(config.RuleUnusedLocalVar, false)
	activeCfg = disabled
	edited := mutateTextProc(withGlobal, "Process4", "usedglobal:=1;;", "usedglobal:=6;;")
	p = incLSPDidChange(t, c, uri, 4, edited)
	incRequireLSPParityCfg(t, "config change", srv, root, uri, edited, PositionEncodingUTF16, p, disabled)
	if hasCode(p.Diagnostics, "CAL001") {
		t.Fatalf("CAL001 must be disabled after config change: %+v", p.Diagnostics)
	}

	// didClose evicts the per-server cache entry when the last URI closes.
	if _, ok := srv.DocumentSnapshot(uri); !ok {
		t.Fatal("document missing before close")
	}
	c.notify("textDocument/didClose", map[string]any{
		"textDocument": map[string]any{"uri": uri},
	})
	closeMsg := c.recv()
	if closeMsg.Method != "textDocument/publishDiagnostics" {
		t.Fatalf("close publish method = %q", closeMsg.Method)
	}
	still := true
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		srv.docCache.docMu.Lock()
		still = len(srv.docCache.inc) > 0 || len(srv.docCache.tier2) > 0 || len(srv.docCache.parsed) > 0
		srv.docCache.docMu.Unlock()
		if !still {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if still {
		t.Fatal("per-server document cache was not evicted after closing the last URI")
	}

	// Reopening and editing still works and matches cold.
	activeCfg = config.Default()
	p = incLSPDidOpen(t, c, uri, base)
	incRequireLSPParity(t, "reopen", srv, root, uri, base, PositionEncodingUTF16, p)
	reopened := mutateTextProc(base, "Process3", "usedglobal:=1;;", "usedglobal:=8;;")
	p = incLSPDidChange(t, c, uri, 2, reopened)
	incRequireLSPParity(t, "reopen edit", srv, root, uri, reopened, PositionEncodingUTF16, p)

	c.shutdown(100)
	c.notify("exit", nil)
	if code := c.waitExit(); code != 0 {
		t.Fatalf("exit code %d", code)
	}
}

func TestLSPIncrementalCacheUnparseableDocumentFallback(t *testing.T) {
	c, srv, root, uri := incLSPStart(t)
	base := string(incBuildLargeCodeunit(6, nil))
	p := incLSPDidOpen(t, c, uri, base)
	incRequireLSPParity(t, "open", srv, root, uri, base, PositionEncodingUTF16, p)

	broken := "OBJECT Codeunit 1 Broken\n{\n  CODE\n  {\n    PROCEDURE Foo@1();\n    BEGIN\n      IF"
	p = incLSPDidChange(t, c, uri, 2, broken)
	if !hasCode(p.Diagnostics, "SYNTAX") {
		t.Fatalf("expected SYNTAX for incomplete buffer: %+v", p.Diagnostics)
	}
	// Cache must not be poisoned; fixing the document restores exact parity.
	p = incLSPDidChange(t, c, uri, 3, base)
	if hasCode(p.Diagnostics, "SYNTAX") {
		t.Fatalf("SYNTAX did not clear: %+v", p.Diagnostics)
	}
	incRequireLSPParity(t, "recovered", srv, root, uri, base, PositionEncodingUTF16, p)

	// Nil cache behavior is identical to cold ModeAnalyze (rules-level).
	if _, err := os.Stat(filepath.Join(root, ".prereviewcal.json")); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cold, err := rules.ProcessWithOptions([]byte(base), cfg, nil, rules.ProcessOptions{Mode: rules.ModeAnalyze})
	if err != nil {
		t.Fatal(err)
	}
	got, err := rules.ProcessWithOptions([]byte(base), cfg, nil, rules.ProcessOptions{Mode: rules.ModeAnalyze, AnalyzeCache: nil})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Diagnostics, cold.Diagnostics) {
		t.Fatal("nil cache diagnostics differ from cold")
	}

	c.shutdown(100)
	c.notify("exit", nil)
	if code := c.waitExit(); code != 0 {
		t.Fatalf("exit code %d", code)
	}
}

func BenchmarkLSPDidChangeLargeCodeunit(b *testing.B) {
	benchmarkDidChangeLargeCodeunit(b, nil)
}

// Include synchronous workspace updates on every edit. Tier-2 runs after
// typing stops, so exclude its idle timer from this measurement.
func BenchmarkLSPDidChangeWorkspace5000(b *testing.B) {
	dir := b.TempDir()
	for id := 1; id <= 5000; id++ {
		name := fmt.Sprintf("t%d - Bench.txt", id)
		src := fmt.Sprintf("OBJECT Table %d Bench%d\r\n{\r\n  FIELDS\r\n  {\r\n    { 1 ; ;Code ;Code20 }\r\n  }\r\n}\r\n", id, id)
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
			b.Fatal(err)
		}
	}
	st := workspace.NewStore(config.Default().FileNaming)
	snap, err := st.LoadDirsCached("", dir)
	if err != nil {
		b.Fatal(err)
	}
	if got := len(snap.Entries()); got != 5000 {
		b.Fatalf("indexed %d objects, want 5000", got)
	}
	benchmarkDidChangeLargeCodeunit(b, st)
}

func benchmarkDidChangeLargeCodeunit(b *testing.B, st *workspace.Store) {
	base := string(incBuildLargeCodeunit(400, nil))
	if len(base) != 387612 {
		b.Fatalf("synthetic codeunit size = %d, want 387612", len(base))
	}
	s := incTestServer(b)
	s.SetWorkspaceStore(st)
	s.SetTier2Debounce(time.Hour)
	b.Cleanup(func() {
		s.scheduler.stop()
		s.tier2Scheduler.stop()
		s.finsql.Stop()
		s.clearIncrementalCaches()
	})
	uri := "file:///C:/work/c50991 - Scale Bench Codeunit.txt"
	incNotify(b, s, "textDocument/didOpen", map[string]any{
		"textDocument": map[string]any{
			"uri": uri, "languageId": "cal", "version": 1, "text": base,
		},
	})
	done := make(chan int, 1)
	s.SetOnTier1Complete(func(snap DocumentSnapshot) {
		done <- snap.Version
	})
	version := 1
	text := base
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var next string
		if i%2 == 0 {
			next = incMutateProcess200(text, '1', '2')
		} else {
			next = incMutateProcess200(text, '2', '1')
		}
		text = next
		version++
		incNotify(b, s, "textDocument/didChange", map[string]any{
			"textDocument":   map[string]any{"uri": uri, "version": version},
			"contentChanges": []map[string]any{{"text": text}},
		})
		select {
		case got := <-done:
			if got != version {
				b.Fatalf("completed version %d, want %d", got, version)
			}
		case <-time.After(10 * time.Second):
			b.Fatalf("timed out waiting for version %d", version)
		}
	}
	b.StopTimer()
}
