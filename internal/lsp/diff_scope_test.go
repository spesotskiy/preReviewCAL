package lsp

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"prereviewcal/internal/codec"
	"prereviewcal/internal/config"
)

func initDiffScopeGitRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	repo := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=test",
			"GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=test",
			"GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init", "-q")
	run("config", "core.autocrlf", "false")
	return repo
}

func commitDiffScopeFile(t *testing.T, repo, rel string, data []byte) string {
	t.Helper()
	full := filepath.Join(repo, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, data, 0o644); err != nil {
		t.Fatal(err)
	}
	runGitInDir(t, repo, "add", "--", rel)
	runGitInDir(t, repo, "commit", "-qm", "base")
	return full
}

func runGitInDir(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=test",
		"GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=test",
		"GIT_COMMITTER_EMAIL=test@example.com",
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func lspConfigLoaderFor(cfg *config.Config) ConfigLoader {
	return func(string, string) (LoadedConfig, error) {
		if cfg == nil {
			return LoadedConfig{Config: config.Default(), LSP: config.DefaultLSP()}, nil
		}
		return LoadedConfig{Config: cfg, LSP: cfg.LSP}, nil
	}
}

func diffScopeTestServer(t *testing.T, uri, text string, loader ConfigLoader) *Server {
	t.Helper()
	s := NewServer(io.Discard, nil)
	if loader != nil {
		s.SetConfigLoader(loader)
	}
	s.Documents().Open(uri, "cal", 1, text)
	return s
}

func diffScopeCodeActions(t *testing.T, s *Server, uri string, rng Range, only []string) []CodeAction {
	t.Helper()
	data, err := json.Marshal(CodeActionParams{
		TextDocument: TextDocumentIdentifier{URI: uri},
		Range:        rng,
		Context:      CodeActionContext{Only: only},
	})
	if err != nil {
		t.Fatalf("marshal codeAction params: %v", err)
	}
	res, err := s.handleCodeAction(context.Background(), data)
	if err != nil {
		t.Fatalf("handleCodeAction: %v", err)
	}
	actions, ok := res.([]CodeAction)
	if !ok {
		t.Fatalf("codeAction result = %T, want []CodeAction", res)
	}
	return actions
}

func diffScopeFullRange() Range {
	return Range{Start: Position{Line: 0, Character: 0}, End: Position{Line: 1000, Character: 0}}
}

func blockRangeFor(t *testing.T, text, marker string) Range {
	t.Helper()
	lines := strings.Split(text, "\n")
	start := -1
	for i, line := range lines {
		if strings.Contains(line, marker) {
			start = i
			break
		}
	}
	if start < 0 {
		t.Fatalf("marker %q not found", marker)
	}
	for i := start + 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "END;" {
			return Range{Start: Position{Line: start}, End: Position{Line: i + 1}}
		}
	}
	t.Fatalf("END; for %q not found", marker)
	return Range{}
}

const diffScopeUnusedBaseDoc = `OBJECT Codeunit 50310 Diff FixAll
{
  CODE
  {
    PROCEDURE ProcA@1();
    VAR
      UsedA@1000 : Text[50];
      UnusedA@1001 : Text[50];
    BEGIN
      UsedA := 'A';
    END;

    PROCEDURE ProcB@2();
    VAR
      UsedB@1000 : Text[50];
      UnusedB@1001 : Text[50];
    BEGIN
      UsedB := 'B';
    END;
  }
}
`

const diffScopeUnusedLineA = "      UnusedA@1001 : Text[50];\n"
const diffScopeUnusedLineB = "      UnusedB@1001 : Text[50];\n"

func diffScopeUnusedModifiedDoc() string {
	return strings.Replace(diffScopeUnusedBaseDoc,
		"      UsedB := 'B';",
		"      UsedB := 'B';\n      MESSAGE('B2');", 1)
}

func changeDiffScopeDoc(t *testing.T, s *Server, uri, text string, version int) {
	t.Helper()
	if _, err := s.Documents().Change(uri, version, []TextDocumentContentChangeEvent{{Text: text}}, PositionEncodingUTF16); err != nil {
		t.Fatalf("change document: %v", err)
	}
}

func diffScopeAssertFixAll(t *testing.T, s *Server, uri, text, want string) {
	t.Helper()
	actions := diffScopeCodeActions(t, s, uri, diffScopeFullRange(), []string{CodeActionKindSourceFixAllPreReviewCAL})
	if len(actions) != 1 || actions[0].Edit == nil {
		t.Fatalf("fixAll actions = %+v, want 1 with edits", actions)
	}
	got := applyLSPEdits(t, text, actions[0].Edit.Changes[uri], PositionEncodingUTF16)
	if got != want {
		t.Fatalf("fixAll applied result mismatch:\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
}

func assertNoSaveEdits(t *testing.T, s *Server, uri string) {
	t.Helper()
	if actions := diffScopeCodeActions(t, s, uri, diffScopeFullRange(), []string{CodeActionKindSourceFixAllPreReviewCAL}); len(actions) != 0 {
		t.Fatalf("unexpected Fix All: %+v", actions)
	}
	if edits := formattingEdits(t, s, uri, nil); len(edits) != 0 {
		t.Fatalf("unexpected formatting: %+v", edits)
	}
}

func TestFixAllDiffScopeLimitsToChangedProcedureAndKeepsQuickFix(t *testing.T) {
	repo := initDiffScopeGitRepo(t)
	rel := "c50310 - Diff FixAll.txt"
	path := commitDiffScopeFile(t, repo, rel, []byte(diffScopeUnusedBaseDoc))
	uri := PathToFileURI(path)
	modified := diffScopeUnusedModifiedDoc()
	if !strings.Contains(modified, diffScopeUnusedLineA) || !strings.Contains(modified, diffScopeUnusedLineB) {
		t.Fatal("test setup: missing unused local lines")
	}

	s := diffScopeTestServer(t, uri, diffScopeUnusedBaseDoc, lspConfigLoaderFor(config.Default()))
	changeDiffScopeDoc(t, s, uri, modified, 2)
	actions := diffScopeCodeActions(t, s, uri, diffScopeFullRange(), []string{CodeActionKindSourceFixAllPreReviewCAL})
	if len(actions) != 1 {
		t.Fatalf("fixAll actions = %+v, want 1", actions)
	}
	action := actions[0]
	if action.Kind != CodeActionKindSourceFixAllPreReviewCAL || action.Edit == nil {
		t.Fatalf("fixAll action = %+v", action)
	}
	edits := action.Edit.Changes[uri]
	got := applyLSPEdits(t, modified, edits, PositionEncodingUTF16)
	want := strings.Replace(modified, diffScopeUnusedLineB, "", 1)
	if got != want {
		t.Fatalf("fixAll applied result mismatch:\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
	if strings.Contains(got, "UnusedB@1001") || !strings.Contains(got, diffScopeUnusedLineA) {
		t.Fatalf("fixAll did not preserve untouched ProcA:\n%s", got)
	}

	// Ctrl+. (quickfix) must still work in the untouched procedure A.
	quickRange := blockRangeFor(t, modified, "PROCEDURE ProcA@1")
	quickActions := diffScopeCodeActions(t, s, uri, quickRange, []string{CodeActionKindQuickFix})
	quickAction, ok := findQuickFixByCode(quickActions, config.RuleUnusedLocalVar)
	if !ok || quickAction.Edit == nil {
		t.Fatalf("quickfix in untouched ProcA missing: %+v", quickActions)
	}
	quickGot := applyLSPEdits(t, modified, quickAction.Edit.Changes[uri], PositionEncodingUTF16)
	quickWant := strings.Replace(modified, diffScopeUnusedLineA, "", 1)
	if quickGot != quickWant {
		t.Fatalf("quickfix applied result mismatch:\n--- got ---\n%s\n--- want ---\n%s", quickGot, quickWant)
	}
	if !strings.Contains(quickGot, diffScopeUnusedLineB) {
		t.Fatalf("quickfix in ProcA unexpectedly touched ProcB:\n%s", quickGot)
	}
}

func TestFixAllDiffScopeCAL013RenamesOnlyInChangedProcedure(t *testing.T) {
	const body = `    VAR
      CustL@1000 : TEMPORARY Record 18;
    BEGIN
      CustL.INIT();
      CustL.Name := 'CustL';
    END;
`
	const prefix = "OBJECT Codeunit 50313 Temp Prefix\n{\n  CODE\n  {\n" +
		"    PROCEDURE Unchanged@1();\n" + body + "\n    PROCEDURE Changed@2();\n"
	const suffix = "  }\n}\n"
	repo := initDiffScopeGitRepo(t)
	baseText := prefix + body + suffix
	uri := PathToFileURI(commitDiffScopeFile(t, repo, "c50313 - Temp Prefix.txt", []byte(baseText)))
	// Only the body changed. The existing declaration still needs the prefix.
	changed := strings.Replace(body, "CustL.INIT();", "CustL.RESET();", 1)
	modified := prefix + changed + suffix
	cfg := config.AllDisabled()
	cfg.SetRuleEnabled(config.RuleTempPrefix, true)
	fixAll := func(text string, autoFix bool) []CodeAction {
		t.Helper()
		rc := cfg.Rules[config.RuleTempPrefix]
		rc.AutoFix = &autoFix
		cfg.Rules[config.RuleTempPrefix] = rc
		s := diffScopeTestServer(t, uri, baseText, lspConfigLoaderFor(cfg))
		changeDiffScopeDoc(t, s, uri, text, 2)
		return diffScopeCodeActions(t, s, uri, diffScopeFullRange(), []string{CodeActionKindSourceFixAllPreReviewCAL})
	}
	if actions := fixAll(modified, false); len(actions) != 0 {
		t.Fatalf("autoFix=false produced edits: %+v", actions)
	}
	actions := fixAll(modified, true)
	if len(actions) != 1 || actions[0].Edit == nil {
		t.Fatalf("expected one CAL013 Fix All action, got %+v", actions)
	}
	got := applyLSPEdits(t, modified, actions[0].Edit.Changes[uri], PositionEncodingUTF16)
	want := prefix + strings.NewReplacer("CustL@", "TempCustL@", "CustL.", "TempCustL.").Replace(changed) + suffix
	if got != want {
		t.Fatalf("CAL013 Fix All mismatch:\n%s\nwant:\n%s", got, want)
	}
	if actions := fixAll(got, true); len(actions) != 0 {
		t.Fatalf("second save produced edits: %+v", actions)
	}
}

func TestFixAllDiffScopePartialLargeOldProcedure(t *testing.T) {
	const baseDoc = `OBJECT Codeunit 50311 Partial Scope
{
  CODE
  {
    PROCEDURE Big@1();
    VAR
      TotalL@1000 : Integer;
    BEGIN
      TotalL := 1;
      TotalL := TotalL + 1;
      TotalL := TotalL + 2;
      TotalL := TotalL + 3;
      // OldDead();
      TotalL := TotalL + 4;
      TotalL := TotalL + 5;
      TotalL := TotalL + 6;
      MESSAGE('%1', TotalL);
    END;
  }
}
`
	const oldLine = "      // OldDead();\n"
	const newLine = "      // NewDead();\n"
	repo := initDiffScopeGitRepo(t)
	rel := "c50311 - Partial Scope.txt"
	path := commitDiffScopeFile(t, repo, rel, []byte(baseDoc))
	uri := PathToFileURI(path)
	modified := strings.Replace(baseDoc,
		"      // OldDead();\n",
		"      // OldDead();\n      // NewDead();\n", 1)
	if !strings.Contains(modified, oldLine) || !strings.Contains(modified, newLine) {
		t.Fatal("test setup: missing commented code lines")
	}

	cfg := config.AllDisabled()
	cfg.SetRuleEnabled(config.RuleCommentedCode, true)
	cfg.Diff.MaxOldFunctionLines = 5
	s := diffScopeTestServer(t, uri, baseDoc, lspConfigLoaderFor(cfg))
	changeDiffScopeDoc(t, s, uri, modified, 2)
	actions := diffScopeCodeActions(t, s, uri, diffScopeFullRange(), []string{CodeActionKindSourceFixAllPreReviewCAL})
	if len(actions) != 1 || actions[0].Edit == nil {
		t.Fatalf("fixAll actions = %+v, want 1", actions)
	}
	got := applyLSPEdits(t, modified, actions[0].Edit.Changes[uri], PositionEncodingUTF16)
	want := strings.Replace(modified, newLine, "", 1)
	if got != want {
		t.Fatalf("ModePartial fixAll result mismatch:\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
	if !strings.Contains(got, oldLine) || strings.Contains(got, "NewDead") {
		t.Fatalf("ModePartial fixAll must keep old lines and remove only the new one:\n%s", got)
	}
}

// Both procedures need cleanup and formatting, even before the first change.
var saveScopeDoc = strings.ReplaceAll(diffScopeUnusedBaseDoc, " := ", ":=")

func checkOnlyProcBChanged(t *testing.T, s *Server, uri, before string, version int) {
	t.Helper()
	modified := strings.Replace(before, "UsedB:='B';", "UsedB:='B2';", 1)
	changeDiffScopeDoc(t, s, uri, modified, version)
	diffScopeAssertFixAll(t, s, uri, modified, strings.Replace(modified, diffScopeUnusedLineB, "", 1))
	want := strings.Replace(modified, "UsedB:='B2';", "UsedB := 'B2';", 1)
	got := formattingApply(t, modified, formattingEdits(t, s, uri, nil), PositionEncodingUTF16)
	if got != want || got == modified {
		t.Fatalf("formatting must change only ProcB:\n%s\nwant:\n%s", got, want)
	}
}

func TestFixAllAndFormatDiffScopeUsesOpenText(t *testing.T) {
	repo := initDiffScopeGitRepo(t)
	// Both procedures already differ from HEAD when the editor opens the file.
	tracked := commitDiffScopeFile(t, repo, "c50310 - Diff FixAll.txt", []byte(diffScopeUnusedBaseDoc))
	untracked := filepath.Join(repo, "untracked.txt")
	outside := filepath.Join(t.TempDir(), "outside.txt")
	for _, path := range []string{untracked, outside} {
		if err := os.WriteFile(path, []byte(saveScopeDoc), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for name, uri := range map[string]string{
		"tracked": PathToFileURI(tracked), "untracked": PathToFileURI(untracked),
		"outside git": PathToFileURI(outside), "untitled": "untitled:Untitled-1",
	} {
		t.Run(name, func(t *testing.T) {
			s := diffScopeTestServer(t, uri, saveScopeDoc, lspConfigLoaderFor(config.Default()))
			assertNoSaveEdits(t, s, uri)
			checkOnlyProcBChanged(t, s, uri, saveScopeDoc, 2)
			s.Documents().Close(uri)
			s.Documents().Open(uri, "cal", 1, diffScopeUnusedBaseDoc)
			assertNoSaveEdits(t, s, uri)
		})
	}
}

func TestFixAllAndFormatDiffScopeAfterSave(t *testing.T) {
	const uri = "untitled:Save"
	for _, withText := range []bool{false, true} {
		name := "without text"
		if withText {
			name = "with text"
		}
		t.Run(name, func(t *testing.T) {
			s := diffScopeTestServer(t, uri, saveScopeDoc, lspConfigLoaderFor(config.Default()))
			saved := strings.Replace(saveScopeDoc, "'A'", "'A2'", 1)
			changeDiffScopeDoc(t, s, uri, saved, 2)
			diffScopeAssertFixAll(t, s, uri, saved, strings.Replace(saved, diffScopeUnusedLineA, "", 1))
			var text *string
			if withText {
				// The editor may have applied other edits while saving.
				saved = strings.Replace(saved, "'A2'", "'A3'", 1)
				text = &saved
			}
			snap, ok := s.Documents().Save(uri, text)
			if !ok || snap.Text != saved {
				t.Fatalf("unexpected saved document: %+v", snap)
			}
			assertNoSaveEdits(t, s, uri)
			checkOnlyProcBChanged(t, s, uri, saved, 3)
		})
	}
}

func TestFixAllAndFormatDiffScopeSkipsUnparseableBase(t *testing.T) {
	const uri = "untitled:BrokenBase"
	for _, base := range []string{"", "not a NAV object\n{\n}\n", "OBJECT Codeunit 50310 Broken\n{\n  CODE\n  {\n    PROCEDURE Broken@1();\n    BEGIN\n      MESSAGE('unterminated"} {
		s := diffScopeTestServer(t, uri, base, lspConfigLoaderFor(config.Default()))
		changeDiffScopeDoc(t, s, uri, saveScopeDoc, 2)
		assertNoSaveEdits(t, s, uri)
	}
}

func TestFixScopeFileViaConfigAndInitializationOptions(t *testing.T) {
	cases := []struct {
		name        string
		configJSON  string
		initOptions any
	}{
		{"config file", `{"lsp":{"fixScope":"file"}}`, nil},
		{"init top level", `{"lsp":{"fixScope":"diff"}}`, map[string]any{"fixScope": "file"}},
		{"init nested lsp", `{}`, map[string]any{"lsp": map[string]any{"fixScope": "file"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := initDiffScopeGitRepo(t)
			rel := "c50314 - File Scope.txt"
			path := commitDiffScopeFile(t, repo, rel, []byte(diffScopeUnusedBaseDoc))
			if err := os.WriteFile(filepath.Join(repo, ".prereviewcal.json"), []byte(tc.configJSON), 0o644); err != nil {
				t.Fatal(err)
			}
			modified := diffScopeUnusedModifiedDoc()
			c := startServer(t, nil)
			initializeServer(t, c, []string{"utf-16"}, repo, tc.initOptions)
			uri := PathToFileURI(path)
			openCodeActionDoc(t, c, uri, modified)
			actions := requestCodeAction(t, c, 2, uri, diffScopeFullRange(), []string{CodeActionKindSourceFixAllPreReviewCAL})
			if len(actions) != 1 || actions[0].Edit == nil {
				t.Fatalf("fixAll actions = %+v, want 1", actions)
			}
			got := applyLSPEdits(t, modified, actions[0].Edit.Changes[uri], PositionEncodingUTF16)
			want := strings.Replace(strings.Replace(modified, diffScopeUnusedLineA, "", 1), diffScopeUnusedLineB, "", 1)
			if got != want {
				t.Fatalf("file-scope fixAll mismatch:\n--- got ---\n%s\n--- want ---\n%s", got, want)
			}
			c.shutdown(3)
			c.notify("exit", nil)
			if code := c.waitExit(); code != 0 {
				t.Fatalf("exit code = %d, want 0", code)
			}
		})
	}
}

func TestFormattingDiffScopeAndRangeFormattingInGitRepo(t *testing.T) {
	const baseDoc = `OBJECT Codeunit 50315 Format Diff Scope
{
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE LegacyA@1();
    VAR
        TotalA@1000 : Integer;
    BEGIN
        TotalA:=1;;
    END;

    PROCEDURE ChangedB@2();
    BEGIN
      MESSAGE('%1',1);
    END;

    PROCEDURE LargeC@3();
    VAR
      TotalC@1000 : Integer;
    BEGIN
      TotalC:=1;
      TotalC:=TotalC+1;
      TotalC:=TotalC+1;
      TotalC:=TotalC+1;
      TotalC:=TotalC+2;
      TotalC:=TotalC+3;
      MESSAGE('%1',TotalC);
    END;
  }
}
`
	repo := initDiffScopeGitRepo(t)
	rel := "c50315 - Format Diff Scope.txt"
	path := commitDiffScopeFile(t, repo, rel, []byte(baseDoc))
	uri := PathToFileURI(path)
	modified := strings.Replace(baseDoc, "      MESSAGE('%1',1);", "      MESSAGE('%1',2);", 1)
	modified = strings.Replace(modified,
		"      MESSAGE('%1',TotalC);",
		"      MESSAGE('%1',TotalC);\n      MESSAGE('%1',TotalC+1);", 1)

	cfg := config.Default()
	cfg.Diff.MaxOldFunctionLines = 5
	s := diffScopeTestServer(t, uri, baseDoc, lspConfigLoaderFor(cfg))
	changeDiffScopeDoc(t, s, uri, modified, 2)
	got := formattingApply(t, modified, formattingEdits(t, s, uri, nil), PositionEncodingUTF16)
	want := strings.Replace(modified, "      MESSAGE('%1',2);", "      MESSAGE('%1', 2);", 1)
	want = strings.Replace(want, "      MESSAGE('%1',TotalC+1);", "      MESSAGE('%1', TotalC + 1);", 1)
	if got != want {
		t.Fatalf("diff-scope formatting mismatch:\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
	if !strings.Contains(got, "        TotalA:=1;;") || !strings.Contains(got, "      TotalC:=1;") {
		t.Fatalf("diff-scope formatting touched untouched legacy procedures/lines:\n%s", got)
	}

	// Explicit Format Selection over the untouched legacy procedure must still
	// format it, without touching the rest of the document.
	const legacyRaw = `    PROCEDURE LegacyA@1();
    VAR
        TotalA@1000 : Integer;
    BEGIN
        TotalA:=1;;
    END;`
	const legacyFormatted = `    PROCEDURE LegacyA@1();
    VAR
      TotalA@1000 : Integer;
    BEGIN
      TotalA := 1;
    END;`
	rangeEdits := formattingEdits(t, s, uri, ptrRange(blockRangeFor(t, modified, "PROCEDURE LegacyA@1")))
	rangeGot := formattingApply(t, modified, rangeEdits, PositionEncodingUTF16)
	rangeWant := strings.Replace(modified, legacyRaw, legacyFormatted, 1)
	if rangeGot != rangeWant {
		t.Fatalf("range formatting mismatch:\n--- got ---\n%s\n--- want ---\n%s", rangeGot, rangeWant)
	}
}

func ptrRange(r Range) *Range { return &r }

func TestFixAllDiffScopeWorkspaceRule(t *testing.T) {
	const pageSrc = `OBJECT Page 21 Customer Card
{
  PROPERTIES
  {
  }
  CODE
  {
    BEGIN
    END.
  }
}
`
	const baseDoc = `OBJECT Codeunit 50316 Workspace Fix Scope
{
  CODE
  {
    PROCEDURE ProcA@1();
    BEGIN
      PAGE.RUNMODAL(21);
    END;

    PROCEDURE ProcB@2();
    BEGIN
      PAGE.RUNMODAL(21);
    END;
  }
}
`
	repo := initDiffScopeGitRepo(t)
	rel := "c50316 - Workspace Fix Scope.txt"
	path := commitDiffScopeFile(t, repo, rel, []byte(baseDoc))
	uri := PathToFileURI(path)
	modified := strings.Replace(baseDoc,
		"      PAGE.RUNMODAL(21);\n    END;\n  }\n}\n",
		"      PAGE.RUNMODAL(21);\n      MESSAGE('B');\n    END;\n  }\n}\n", 1)
	if modified == baseDoc {
		t.Fatal("test setup: ProcB was not modified")
	}

	cfg := config.AllDisabled()
	cfg.SetRuleEnabled(config.RuleObjectID, true)
	loader := lspConfigLoaderFor(cfg)

	// Without a WorkspaceStore, workspace-scoped CAL024 is disabled and there
	// is no fixAll action.
	noWS := diffScopeTestServer(t, uri, baseDoc, loader)
	changeDiffScopeDoc(t, noWS, uri, modified, 2)
	if actions := diffScopeCodeActions(t, noWS, uri, diffScopeFullRange(), []string{CodeActionKindSourceFixAllPreReviewCAL}); len(actions) != 0 {
		t.Fatalf("without WorkspaceStore fixAll actions = %+v, want 0", actions)
	}

	st := inlayStore(t, map[string]string{"p21 - Customer Card.txt": pageSrc})
	withWS := diffScopeTestServer(t, uri, baseDoc, loader)
	changeDiffScopeDoc(t, withWS, uri, modified, 2)
	withWS.SetWorkspaceStore(st)
	actions := diffScopeCodeActions(t, withWS, uri, diffScopeFullRange(), []string{CodeActionKindSourceFixAllPreReviewCAL})
	if len(actions) != 1 || actions[0].Edit == nil {
		t.Fatalf("fixAll actions with WorkspaceStore = %+v, want 1", actions)
	}
	got := applyLSPEdits(t, modified, actions[0].Edit.Changes[uri], PositionEncodingUTF16)
	want := strings.Replace(modified,
		"    PROCEDURE ProcB@2();\n    BEGIN\n      PAGE.RUNMODAL(21);",
		"    PROCEDURE ProcB@2();\n    BEGIN\n      PAGE.RUNMODAL(PAGE::\"Customer Card\");", 1)
	if got != want {
		t.Fatalf("workspace fixAll mismatch:\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
	if !strings.Contains(got, "    PROCEDURE ProcA@1();\n    BEGIN\n      PAGE.RUNMODAL(21);") {
		t.Fatalf("workspace fixAll touched untouched ProcA:\n%s", got)
	}
}

func TestFixAllDiffScopeCP866Baseline(t *testing.T) {
	const baseDoc = `OBJECT Codeunit 50340 Encoding Base
{
  CODE
  {
    PROCEDURE ProcA@1();
    VAR
      UsedA@1000 : Text[50];
      UnusedA@1001 : Text[50];
    BEGIN
      UsedA := 'Привет';
    END;

    PROCEDURE ProcB@2();
    VAR
      UsedB@1000 : Text[50];
      UnusedB@1001 : Text[50];
    BEGIN
      UsedB := 'Пока';
    END;
  }
}
`
	encoded, unrep, err := codec.Encode(baseDoc, "cp866")
	if err != nil || len(unrep) > 0 {
		t.Fatalf("encode cp866: %v %+v", err, unrep)
	}
	repo := initDiffScopeGitRepo(t)
	rel := "c50340 - Encoding Base.txt"
	path := commitDiffScopeFile(t, repo, rel, encoded)
	if err := os.WriteFile(filepath.Join(repo, ".prereviewcal.json"), []byte(`{"encoding":"cp866"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	uri := PathToFileURI(path)
	modified := strings.Replace(baseDoc, "      UsedB := 'Пока';", "      UsedB := 'Пока';\n      MESSAGE('Изменено');", 1)

	s := NewServer(io.Discard, nil)
	s.SetWorkspaceRoot(repo)
	s.Documents().Open(uri, "cal", 1, baseDoc)
	changeDiffScopeDoc(t, s, uri, modified, 2)
	actions := diffScopeCodeActions(t, s, uri, diffScopeFullRange(), []string{CodeActionKindSourceFixAllPreReviewCAL})
	if len(actions) != 1 || actions[0].Edit == nil {
		t.Fatalf("fixAll actions = %+v, want 1", actions)
	}
	got := applyLSPEdits(t, modified, actions[0].Edit.Changes[uri], PositionEncodingUTF16)
	want := strings.Replace(modified, diffScopeUnusedLineB, "", 1)
	if got != want {
		t.Fatalf("cp866 baseline fixAll mismatch:\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
	if !strings.Contains(got, "      UsedA := 'Привет';") || !strings.Contains(got, diffScopeUnusedLineA) {
		t.Fatalf("cp866 baseline ProcA was rewritten instead of ModeSkip:\n%s", got)
	}
}
