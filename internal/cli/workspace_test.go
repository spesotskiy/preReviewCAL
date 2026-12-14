package cli

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/report"
)

const snapshotCaller = `OBJECT Codeunit 50100 Snapshot Caller
{
  CODE
  {
    PROCEDURE Run@1();
    VAR
      EntryL@1000 : Record 50123;
      TotalL@1001 : Decimal;
    BEGIN
      WITH EntryL DO
        TotalL := Quantity;
    END;
    BEGIN
    END.
  }
}
`

func snapshotTable(field string) string {
	return fmt.Sprintf("OBJECT Table 50123 Snapshot Table\n{\n  FIELDS\n  {\n    { 1 ; ; %s ; Decimal }\n  }\n}\n", field)
}

func TestCLICheckUsesSnapshotSchemas(t *testing.T) {
	repo := initTestRepo(t)
	writeFile(t, filepath.Join(repo, ".prereviewcal.json"), `{}`)
	symbols := filepath.Join(repo, "symbols")
	if err := os.Mkdir(symbols, 0o755); err != nil {
		t.Fatal(err)
	}
	const tableName = "t50123 - Snapshot Table.txt"
	const callerName = "c50100 - Snapshot Caller.txt"
	tablePath := filepath.Join(symbols, tableName)
	callerPath := filepath.Join(repo, callerName)
	writeFile(t, tablePath, snapshotTable("Quantity"))
	writeFile(t, callerPath, snapshotCaller)
	runGitCmd(t, repo, "add", callerName)
	runGitCmd(t, repo, "switch", "-c", "candidate")

	run := func(expectedFixable bool, reason string, modeAndPaths ...string) {
		t.Helper()
		args := []string{
			"check", "--repo", repo, "--only", "CAL005", "--symbols-dir", symbols,
			"--format", "json", "--language", "enu",
		}
		var stdout, stderr bytes.Buffer
		code := Run(append(args, modeAndPaths...), &stdout, &stderr)
		if code != 1 {
			t.Fatalf("check (want %s) exit=%d stdout=%s stderr=%s", reason, code, &stdout, &stderr)
		}
		rep, err := report.ParseJSON(stdout.Bytes())
		if err != nil {
			t.Fatal(err)
		}
		if len(rep.Findings) != 1 {
			t.Fatalf("want one CAL005 diagnostic (%s), got %+v", reason, rep.Findings)
		}
		f := rep.Findings[0]
		if f.Rule != "CAL005" || f.Line != 10 || f.Fixable != expectedFixable || !strings.Contains(f.Message, reason) {
			t.Fatalf("unexpected diagnostic (want %s, fixable=%v): %+v", reason, expectedFixable, f)
		}
	}

	emptySymbols := t.TempDir()
	run(false, "not found in --symbols-dir", "--symbols-dir", emptySymbols, callerPath)
	run(true, "WITH", "--symbols-dir", emptySymbols, callerPath, tablePath)

	// A symbol present only on disk must not leak into staged analysis.
	run(false, "not found in --symbols-dir", "--staged", callerPath)
	runGitCmd(t, repo, "add", "symbols/"+tableName)
	writeFile(t, tablePath, snapshotTable("DiskOnly"))
	// The table is outside the explicit target list and is resolved from
	// the saved index. Selecting it explicitly produces the same diagnostic.
	run(true, "WITH", "--staged", callerPath)
	run(true, "WITH", "--staged", tablePath, callerPath)
	runGitCmd(t, repo, "commit", "-m", "snapshot")
	if err := os.Remove(tablePath); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(symbols); err != nil {
		t.Fatal(err)
	}
	run(true, "WITH", "--git-base", "main", "--git-head", "candidate", callerPath)
}

func TestCLICheckTextAndJSONUseSameFindings(t *testing.T) {
	repo := initTestRepo(t)
	copyFixture(t, filepath.Join("cal001_unused_local", "input"), repo)
	const name = "c50001 - Unused Local Var.txt"
	path := filepath.Join(repo, name)
	runGitCmd(t, repo, "add", name)

	for _, tc := range []struct {
		name string
		opts []string
	}{
		{"full", nil},
		{"staged", []string{"--staged"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var textOut, jsonOut, stderr bytes.Buffer
			args := append([]string{"check", "--repo", repo, "--only", "CAL001", "--language", "enu"}, tc.opts...)
			if code := Run(append(append([]string{}, args...), path), &textOut, &stderr); code != 1 {
				t.Fatalf("text exit=%d stdout=%s stderr=%s", code, &textOut, &stderr)
			}
			if code := Run(append(args, "--format", "json", path), &jsonOut, &stderr); code != 1 {
				t.Fatalf("JSON exit=%d stdout=%s stderr=%s", code, &jsonOut, &stderr)
			}
			rep, err := report.ParseJSON(jsonOut.Bytes())
			if err != nil {
				t.Fatal(err)
			}
			if len(rep.Findings) == 0 || strings.Count(textOut.String(), "[CAL001]") != len(rep.Findings) {
				t.Fatalf("findings differ: text=%s JSON=%s", &textOut, &jsonOut)
			}
			for _, f := range rep.Findings {
				want := fmt.Sprintf("line %d: [%s]", f.Line, f.Rule)
				if !f.Fixable || !strings.Contains(textOut.String(), want) {
					t.Fatalf("text check missing fixable finding %s: %s", want, &textOut)
				}
			}
		})
	}
}

func TestPrepareDiskWorkspaceIsLazy(t *testing.T) {
	symbols := t.TempDir()
	usedPath := filepath.Join(symbols, "t50123 - Used Table.txt")
	unusedPath := filepath.Join(symbols, "t50124 - Unused Table.txt")
	writeFile(t, usedPath, snapshotTable("Quantity"))
	writeFile(t, unusedPath, "OBJECT Table 50124 Unused Table\n{\n  FIELDS\n  {\n    { 1 ; ; Amount ; Decimal }\n  }\n}\n")

	ws, err := prepareDiskWorkspace(config.Default().FileNaming, symbols, nil)
	if err != nil {
		t.Fatalf("prepareDiskWorkspace: %v", err)
	}

	// Remove the unreferenced table BEFORE any lookup: an eager workspace would
	// have already read and parsed it; a lazy workspace must not have touched it.
	if err := os.Remove(unusedPath); err != nil {
		t.Fatal(err)
	}
	if got := ws.LookupTable(50124); got != nil {
		t.Fatalf("unreferenced table was eagerly parsed during prepareDiskWorkspace: %+v", got)
	}

	// Referenced table is parsed lazily on first lookup and cached thereafter.
	used := ws.LookupTable(50123)
	if used == nil || !used.HasField("Quantity") {
		t.Fatalf("referenced table failed lazy lookup: %+v", used)
	}
	if err := os.Remove(usedPath); err != nil {
		t.Fatal(err)
	}
	if cached := ws.LookupTable(50123); cached != used {
		t.Fatalf("expected cached schema after first lookup, got %+v", cached)
	}
}
